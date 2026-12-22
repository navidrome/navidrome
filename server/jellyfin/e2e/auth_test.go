package e2e

import (
	"net/http"
	"net/http/httptest"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/core/auth"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/server/jellyfin/dto"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Authentication", func() {
	BeforeEach(func() { setupTestDB() })

	authenticate := func(username, pw string) *httptest.ResponseRecorder {
		body := `{"Username":"` + username + `","Pw":"` + pw + `"}`
		return rawReq("POST", "/Users/AuthenticateByName", body)
	}

	Describe("POST /Users/AuthenticateByName", func() {
		It("authenticates a valid user and returns a usable token", func() {
			w := authenticate("admin", "password")
			var res dto.AuthenticationResult
			parseInto(w, &res)
			Expect(res.AccessToken).ToNot(BeEmpty())
			Expect(res.User).ToNot(BeNil())
			Expect(res.User.Name).To(Equal("admin"))
			Expect(res.User.Id).To(Equal(enc(testID("admin-1"))))
			Expect(res.User.Policy.IsAdministrator).To(BeTrue())
			Expect(res.ServerId).To(MatchRegexp("^[0-9a-f]{32}$"))

			// The returned token must actually authenticate a protected request.
			r := httptest.NewRequestWithContext(GinkgoT().Context(), http.MethodGet, "/Users/Me", nil)
			r.Header.Set("X-Emby-Token", res.AccessToken)
			pw := httptest.NewRecorder()
			router.ServeHTTP(pw, r)
			Expect(pw.Code).To(Equal(http.StatusOK))
		})

		It("marks a non-admin user's policy as non-administrator", func() {
			w := authenticate("regular", "password")
			var res dto.AuthenticationResult
			parseInto(w, &res)
			Expect(res.User.Policy.IsAdministrator).To(BeFalse())
		})

		It("rejects a wrong password", func() {
			Expect(authenticate("admin", "wrong").Code).To(Equal(http.StatusUnauthorized))
		})

		It("rejects an empty password", func() {
			Expect(authenticate("admin", "").Code).To(Equal(http.StatusUnauthorized))
		})

		It("rejects an unknown user", func() {
			Expect(authenticate("nobody", "password").Code).To(Equal(http.StatusUnauthorized))
		})

		It("rejects a malformed body", func() {
			Expect(rawReq("POST", "/Users/AuthenticateByName", "not json").Code).To(Equal(http.StatusBadRequest))
		})

		It("mints a non-expiring token scoped to the Jellyfin audience", func() {
			w := authenticate("admin", "password")
			var res dto.AuthenticationResult
			parseInto(w, &res)

			claims, err := auth.Validate(res.AccessToken)
			Expect(err).ToNot(HaveOccurred())
			Expect(claims.ExpiresAt.IsZero()).To(BeTrue())
			Expect(claims.Audience).To(Equal([]string{"jellyfin"}))
			Expect(claims.Subject).To(Equal("admin"))
		})

		It("revokes an already-issued token when the user's epoch is bumped", func() {
			w := authenticate("admin", "password")
			var res dto.AuthenticationResult
			parseInto(w, &res)

			r := httptest.NewRequestWithContext(GinkgoT().Context(), http.MethodGet, "/Users/Me", nil)
			r.Header.Set("X-Emby-Token", res.AccessToken)
			pw := httptest.NewRecorder()
			router.ServeHTTP(pw, r)
			Expect(pw.Code).To(Equal(http.StatusOK))

			// A real password change through the repository, which is what revokes in production.
			admin, err := ds.User().Get(ctx, testID("admin-1"))
			Expect(err).ToNot(HaveOccurred())
			admin.NewPassword = "rotated"
			Expect(ds.User().Put(ctx, admin)).To(Succeed())

			r = httptest.NewRequestWithContext(GinkgoT().Context(), http.MethodGet, "/Users/Me", nil)
			r.Header.Set("X-Emby-Token", res.AccessToken)
			pw = httptest.NewRecorder()
			router.ServeHTTP(pw, r)
			Expect(pw.Code).To(Equal(http.StatusUnauthorized))
		})
	})

	Describe("API keys", func() {
		const key = "nds_0123456789abcdefghijkl"
		var playerID string

		BeforeEach(func() {
			playerID = testID("key-player")
			Expect(ds.Player().Put(ctx, &model.Player{
				ID: playerID, UserId: regularUser.ID, Name: "My phone", Client: "Finamp", UserAgent: "Pixel",
			})).To(Succeed())
			Expect(ds.Player().SetAPIKey(request.WithUser(ctx, regularUser), playerID, key)).To(Succeed())
		})

		meWith := func(token string) *httptest.ResponseRecorder {
			w := httptest.NewRecorder()
			r := httptest.NewRequestWithContext(GinkgoT().Context(), http.MethodGet, "/Users/Me", nil)
			r.Header.Set("Authorization", `MediaBrowser Client="Finamp", Device="Tablet", DeviceId="d1", Version="1.0", Token="`+token+`"`)
			router.ServeHTTP(w, r)
			return w
		}

		It("logs in with a key as the password, until the key is revoked", func() {
			var res dto.AuthenticationResult
			parseInto(authenticate("regular", key), &res)
			Expect(res.User.Name).To(Equal("regular"))

			var me dto.UserDto
			parseInto(meWith(res.AccessToken), &me)
			Expect(me.Name).To(Equal("regular"))

			Expect(ds.Player().SetAPIKey(request.WithUser(ctx, regularUser), playerID, "")).To(Succeed())
			Expect(meWith(res.AccessToken).Code).To(Equal(http.StatusUnauthorized))
			Expect(authenticate("regular", key).Code).To(Equal(http.StatusUnauthorized))
		})

		It("rejects the key of another user as the password", func() {
			Expect(authenticate("admin", key).Code).To(Equal(http.StatusUnauthorized))
		})

		It("rejects an unknown key, as the password or as a token", func() {
			const unknown = "nds_unknown6789abcdefghijk"
			Expect(authenticate("regular", unknown).Code).To(Equal(http.StatusUnauthorized))
			Expect(meWith(unknown).Code).To(Equal(http.StatusUnauthorized))
		})

		It("uses the player of the key instead of registering the device", func() {
			Expect(meWith(key).Code).To(Equal(http.StatusOK))

			players, err := ds.Player().ReadAll(ctx)
			Expect(err).ToNot(HaveOccurred())
			Expect(players).To(HaveLen(1))
			Expect(players[0].ID).To(Equal(playerID))
			Expect(players[0].Name).To(Equal("My phone"))
			Expect(players[0].UserAgent).To(Equal("Tablet"))
			Expect(players[0].HasAPIKey).To(BeTrue())
		})

		It("applies the player settings to a request that has only the key, and keeps its device", func() {
			plr, err := ds.Player().Get(ctx, playerID)
			Expect(err).ToNot(HaveOccurred())
			trc, err := ds.Transcoding().FindByFormat(ctx, "opus")
			Expect(err).ToNot(HaveOccurred())
			plr.TranscodingId = trc.ID
			Expect(ds.Player().Put(ctx, plr)).To(Succeed())

			w := rawReq("GET", "/Audio/"+enc(songID("Something"))+"/stream?ApiKey="+key, "")
			Expect(w.Code).To(Equal(http.StatusOK))
			Expect(streamerSpy.LastRequest.Format).To(Equal("opus"))

			plr, err = ds.Player().Get(ctx, playerID)
			Expect(err).ToNot(HaveOccurred())
			Expect(plr.UserAgent).To(Equal("Pixel"))
		})

		It("cannot approve a Quick Connect sign-in, which would outlive the key", func() {
			w := httptest.NewRecorder()
			r := httptest.NewRequestWithContext(GinkgoT().Context(), http.MethodPost, "/QuickConnect/Initiate", nil)
			r.Header.Set("Authorization", `MediaBrowser Client="Finamp", Device="Pixel", DeviceId="new", Version="1.0"`)
			router.ServeHTTP(w, r)
			var pending dto.QuickConnectResult
			parseInto(w, &pending)

			Expect(rawReq("POST", "/QuickConnect/Authorize?Code="+pending.Code+"&ApiKey="+key, "").Code).To(Equal(http.StatusForbidden))
			Expect(postAs(regularUser, "/QuickConnect/Authorize?Code="+pending.Code, "").Code).To(Equal(http.StatusOK))
		})
	})

	Describe("GET /Users/Public", func() {
		publicUsers := func() []dto.UserDto {
			w := rawReq("GET", "/Users/Public", "")
			Expect(w.Code).To(Equal(http.StatusOK))
			var users []dto.UserDto
			parseInto(w, &users)
			return users
		}

		It("returns an empty list when no users are exposed", func() {
			conf.Update(func(c *conf.Options) { c.Jellyfin.ExposedPublicUsers = "" })
			Expect(publicUsers()).To(BeEmpty())
		})

		It("lists the configured users to an unauthenticated caller, without policy", func() {
			conf.Update(func(c *conf.Options) { c.Jellyfin.ExposedPublicUsers = "regular" })
			users := publicUsers()
			Expect(users).To(HaveLen(1))
			Expect(users[0].Name).To(Equal("regular"))
			Expect(users[0].Id).To(Equal(enc(testID("regular-1"))))
			Expect(users[0].Policy).To(BeNil()) // must not leak admin status pre-login
		})
	})

	Describe("current user", func() {
		It("returns the caller from GET /Users/Me", func() {
			var u dto.UserDto
			parseInto(getAs(regularUser, "/Users/Me"), &u)
			Expect(u.Name).To(Equal("regular"))
			Expect(u.Id).To(Equal(enc(testID("regular-1"))))
		})

		It("returns the caller from GET /Users/{userId}", func() {
			var u dto.UserDto
			parseInto(get("/Users/admin-1"), &u)
			Expect(u.Name).To(Equal("admin"))
		})
	})

	Describe("auth enforcement", func() {
		It("rejects a protected request with no token", func() {
			Expect(rawReq("GET", "/Users/Me", "").Code).To(Equal(http.StatusUnauthorized))
		})

		It("rejects a protected request with a bogus token", func() {
			r := httptest.NewRequestWithContext(GinkgoT().Context(), http.MethodGet, "/Users/Me", nil)
			r.Header.Set("X-Emby-Token", "not-a-valid-jwt")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, r)
			Expect(w.Code).To(Equal(http.StatusUnauthorized))
		})
	})
})
