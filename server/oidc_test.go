package server

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/lestrrat-go/jwx/v3/jwa"
	"github.com/lestrrat-go/jwx/v3/jwk"
	"github.com/lestrrat-go/jwx/v3/jwt"
	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/core/auth"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/persistence"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// fakeIdP is a minimal provider whose next ID token each spec can tamper with.
type fakeIdP struct {
	*httptest.Server
	key, signingKey jwk.Key
	claims          map[string]any
	challenge       string
	tokenCalls      int
}

func newRSAKey() jwk.Key {
	raw, err := rsa.GenerateKey(rand.Reader, 2048)
	Expect(err).ToNot(HaveOccurred())
	key, err := jwk.Import(raw)
	Expect(err).ToNot(HaveOccurred())
	Expect(key.Set(jwk.KeyIDKey, "test-key")).To(Succeed())
	return key
}

func newFakeIdP() *fakeIdP {
	idp := &fakeIdP{key: newRSAKey()}
	idp.signingKey = idp.key
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, body any) {
		w.Header().Set("Content-Type", "application/json")
		Expect(json.NewEncoder(w).Encode(body)).To(Succeed())
	}
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]any{
			"issuer":                                idp.URL,
			"authorization_endpoint":                idp.URL + "/authorize",
			"token_endpoint":                        idp.URL + "/token",
			"jwks_uri":                              idp.URL + "/jwks",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		public, err := idp.key.PublicKey()
		Expect(err).ToNot(HaveOccurred())
		reply(w, map[string]any{"keys": []jwk.Key{public}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		idp.tokenCalls++
		sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		if base64.RawURLEncoding.EncodeToString(sum[:]) != idp.challenge {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		token := jwt.New()
		for k, v := range idp.claims {
			Expect(token.Set(k, v)).To(Succeed())
		}
		signed, err := jwt.Sign(token, jwt.WithKey(jwa.RS256(), idp.signingKey))
		Expect(err).ToNot(HaveOccurred())
		reply(w, map[string]any{"access_token": "at", "token_type": "Bearer", "id_token": string(signed)})
	})
	idp.Server = httptest.NewServer(mux)
	return idp
}

var _ = Describe("OIDC login", func() {
	var (
		ctx    context.Context
		ds     model.DataStore
		idp    *fakeIdP
		router chi.Router
	)

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		ds = persistence.New(db.Db())
		auth.Init(ctx, ds)
		idp = newFakeIdP()
		DeferCleanup(idp.Close)

		conf.Update(func(c *conf.Options) {
			c.SessionTimeout = time.Hour
			c.AuthRequestLimit = 0
			c.BaseScheme, c.BaseHost, c.BasePath = "https", "music.example.com", ""
			c.OIDC.Enabled = true
			c.OIDC.IssuerURL = idp.URL
			c.OIDC.ClientID = "navidrome"
			c.OIDC.ClientSecret = "s3cret"
			c.OIDC.Scopes = "openid profile email"
			c.OIDC.AutoCreateUsers = false
			c.OIDC.UserClaim = "preferred_username"
		})

		Expect(ds.User().Put(ctx, &model.User{UserName: "alice", Name: "Alice", NewPassword: "pw", IsAdmin: true})).To(Succeed())
		router = chi.NewRouter()
		mountOIDCRoutes(router, ds)
	})

	get := func(target string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, target, nil)
		for _, c := range cookies {
			req.AddCookie(c)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	cookieNamed := func(w *httptest.ResponseRecorder, name string) *http.Cookie {
		for _, c := range w.Result().Cookies() {
			if c.Name == name && c.MaxAge > 0 {
				return c
			}
		}
		return nil
	}

	// start runs the first leg and primes the provider with a token that would be accepted.
	start := func() (*http.Cookie, url.Values) {
		w := get("/oidc/login")
		Expect(w.Code).To(Equal(http.StatusFound))
		location, err := url.Parse(w.Header().Get("Location"))
		Expect(err).ToNot(HaveOccurred())
		q := location.Query()
		idp.challenge = q.Get("code_challenge")
		idp.claims = map[string]any{
			"iss": idp.URL, "sub": "uuid-1", "aud": "navidrome", "nonce": q.Get("nonce"),
			"iat": time.Now().Unix(), "exp": time.Now().Add(time.Minute).Unix(),
			"preferred_username": "alice",
		}
		return cookieNamed(w, oidcFlowCookie), q
	}

	finish := func(flow *http.Cookie, q url.Values) *httptest.ResponseRecorder {
		return get("/oidc/callback?code=abc&state="+url.QueryEscape(q.Get("state")), flow)
	}

	userCount := func() int64 {
		n, err := ds.User().CountAll(ctx)
		Expect(err).ToNot(HaveOccurred())
		return n
	}

	expectRejected := func(w *httptest.ResponseRecorder, status int) {
		Expect(w.Code).To(Equal(status))
		Expect(cookieNamed(w, oidcSessionCookie)).To(BeNil())
	}

	It("is not mounted when disabled", func() {
		conf.Update(func(c *conf.Options) { c.OIDC.Enabled = false })
		router = chi.NewRouter()
		mountOIDCRoutes(router, ds)
		Expect(get("/oidc/login").Code).To(Equal(http.StatusNotFound))
	})

	It("starts a code flow with PKCE, state, nonce and a locked-down cookie", func() {
		flow, q := start()
		Expect(q.Get("response_type")).To(Equal("code"))
		Expect(q.Get("code_challenge_method")).To(Equal("S256"))
		Expect(q.Get("state")).ToNot(BeEmpty())
		Expect(q.Get("nonce")).ToNot(BeEmpty())
		Expect(q.Get("scope")).To(Equal("openid profile email"))
		Expect(q.Get("redirect_uri")).To(Equal("https://music.example.com/auth/oidc/callback"))
		Expect(flow.HttpOnly).To(BeTrue())
		Expect(flow.Secure).To(BeTrue())
		Expect(flow.SameSite).To(Equal(http.SameSiteLaxMode))
		Expect(flow.MaxAge).To(BeNumerically("<=", 600))
	})

	It("logs in an existing user and hands the session to the UI once", func() {
		flow, q := start()
		w := get("/oidc/callback?code=abc&next=https://evil.example&state="+q.Get("state"), flow)
		Expect(w.Code).To(Equal(http.StatusSeeOther))
		Expect(w.Header().Get("Location")).To(Equal("/app/"))
		session := cookieNamed(w, oidcSessionCookie)
		Expect(session).ToNot(BeNil())

		req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/app/", nil)
		req.AddCookie(session)
		page := httptest.NewRecorder()
		payload := handleLoginFromOIDC(ds, page, req)
		Expect(payload).To(HaveKeyWithValue("username", "alice"))
		claims, err := auth.Validate(payload["token"].(string))
		Expect(err).ToNot(HaveOccurred())
		Expect(claims.Subject).To(Equal("alice"))
		Expect(page.Result().Cookies()).To(ContainElement(And(
			HaveField("Name", oidcSessionCookie), HaveField("MaxAge", -1))))
	})

	It("injects the session into the index page after the redirect", func() {
		flow, q := start()
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/app/", nil)
		req.AddCookie(cookieNamed(finish(flow, q), oidcSessionCookie))
		page := httptest.NewRecorder()
		Index(ds, os.DirFS("tests/fixtures"))(page, req)
		config := extractAppConfig(page.Body.String())
		Expect(config).To(HaveKeyWithValue("oidcEnabled", true))
		Expect(config).To(HaveKeyWithValue("auth", HaveKeyWithValue("token", Not(BeEmpty()))))
	})

	It("rejects a mismatched state without redeeming the code", func() {
		flow, _ := start()
		expectRejected(get("/oidc/callback?code=abc&state=forged", flow), http.StatusBadRequest)
		Expect(idp.tokenCalls).To(BeZero())
	})

	It("rejects a callback with no flow cookie", func() {
		_, q := start()
		expectRejected(get("/oidc/callback?code=abc&state="+q.Get("state")), http.StatusBadRequest)
		Expect(idp.tokenCalls).To(BeZero())
	})

	It("rejects a session token posing as a flow cookie", func() {
		user, err := ds.User().FindByUsername(ctx, "alice")
		Expect(err).ToNot(HaveOccurred())
		token, err := auth.CreateToken(user)
		Expect(err).ToNot(HaveOccurred())
		expectRejected(get("/oidc/callback?code=abc&state=x", &http.Cookie{Name: oidcFlowCookie, Value: token}), http.StatusBadRequest)
	})

	It("reports a refusal from the provider", func() {
		flow, q := start()
		w := get("/oidc/callback?error=access_denied&state="+q.Get("state"), flow)
		expectRejected(w, http.StatusUnauthorized)
		Expect(idp.tokenCalls).To(BeZero())
	})

	It("fails when the PKCE verifier does not match the challenge", func() {
		flow, q := start()
		idp.challenge = "something-else"
		expectRejected(finish(flow, q), http.StatusUnauthorized)
	})

	DescribeTable("rejects an ID token that does not verify",
		func(tamper func()) {
			flow, q := start()
			tamper()
			expectRejected(finish(flow, q), http.StatusUnauthorized)
			Expect(idp.tokenCalls).To(BeNumerically(">", 0))
		},
		Entry("bad nonce", func() { idp.claims["nonce"] = "replayed" }),
		Entry("missing nonce", func() { delete(idp.claims, "nonce") }),
		Entry("wrong audience", func() { idp.claims["aud"] = "another-app" }),
		Entry("extra audience without azp", func() { idp.claims["aud"] = []string{"navidrome", "another-app"} }),
		Entry("azp naming another client", func() { idp.claims["azp"] = "another-app" }),
		Entry("expired", func() { idp.claims["exp"] = time.Now().Add(-time.Hour).Unix() }),
		Entry("wrong issuer", func() { idp.claims["iss"] = "https://evil.example" }),
		Entry("signed by another key", func() { idp.signingKey = newRSAKey() }),
	)

	Context("unknown user", func() {
		login := func() *httptest.ResponseRecorder {
			flow, q := start()
			idp.claims["preferred_username"] = "bob"
			idp.claims["name"] = "alice"
			idp.claims["email"] = "bob@example.com"
			return finish(flow, q)
		}

		It("is refused with a clear message when auto-create is off, ignoring the display name", func() {
			w := login()
			expectRejected(w, http.StatusForbidden)
			Expect(w.Body.String()).To(ContainSubstring(`no Navidrome user named "bob"`))
			Expect(userCount()).To(Equal(int64(1)))
		})

		It("is created as a regular user when auto-create is on", func() {
			conf.Update(func(c *conf.Options) { c.OIDC.AutoCreateUsers = true })
			w := login()
			Expect(w.Code).To(Equal(http.StatusSeeOther))
			Expect(cookieNamed(w, oidcSessionCookie)).ToNot(BeNil())
			u, err := ds.User().FindByUsernameWithPassword(ctx, "bob")
			Expect(err).ToNot(HaveOccurred())
			Expect(u.IsAdmin).To(BeFalse())
			Expect(u.Email).To(Equal("bob@example.com"))
			Expect(u.Password).To(HavePrefix(consts.PasswordAutogenPrefix))
		})

		It("is never created as the very first user", func() {
			conf.Update(func(c *conf.Options) { c.OIDC.AutoCreateUsers = true })
			alice, err := ds.User().FindByUsername(ctx, "alice")
			Expect(err).ToNot(HaveOccurred())
			Expect(ds.User().Delete(request.WithUser(ctx, *alice), alice.ID)).To(Succeed())
			expectRejected(login(), http.StatusForbidden)
			Expect(userCount()).To(BeZero())
		})
	})

	It("refuses a token without the configured claim", func() {
		flow, q := start()
		delete(idp.claims, "preferred_username")
		expectRejected(finish(flow, q), http.StatusForbidden)
	})

	DescribeTable("matching on email",
		func(verified bool, status int) {
			conf.Update(func(c *conf.Options) { c.OIDC.UserClaim = "email" })
			flow, q := start()
			idp.claims["email"] = "alice"
			idp.claims["email_verified"] = verified
			Expect(finish(flow, q).Code).To(Equal(status))
		},
		Entry("accepts a verified address", true, http.StatusSeeOther),
		Entry("refuses an unverified address", false, http.StatusForbidden),
	)

	It("ignores a session cookie issued before a password change", func() {
		flow, q := start()
		session := cookieNamed(finish(flow, q), oidcSessionCookie)
		alice, err := ds.User().FindByUsername(ctx, "alice")
		Expect(err).ToNot(HaveOccurred())
		alice.NewPassword = "changed"
		Expect(ds.User().Put(ctx, alice)).To(Succeed())

		req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/app/", nil)
		req.AddCookie(session)
		Expect(handleLoginFromOIDC(ds, httptest.NewRecorder(), req)).To(BeNil())
	})
})
