package nativeapi

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"time"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/core/auth"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/persistence"
	"github.com/navidrome/navidrome/server"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("PUT with only some fields", func() {
	var ctx context.Context
	var router http.Handler
	var token, regularToken string
	libraryPath := filepath.Clean(os.TempDir())
	// The API returns local times
	expiration := time.Date(2030, 1, 1, 0, 0, 0, 0, time.Local).Format(time.RFC3339)

	send := func(method, path, body, token string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, createAuthenticatedRequest(method, path, bytes.NewBufferString(body), token))
		return w
	}

	do := func(method, path, body string) map[string]any {
		GinkgoHelper()
		w := send(method, path, body, token)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		var item map[string]any
		Expect(json.Unmarshal(w.Body.Bytes(), &item)).To(Succeed())
		return item
	}

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		conf.Update(func(c *conf.Options) {
			c.EnableSharing = true
			c.EnableTranscodingConfig = true
		})
		ds := persistence.New(db.Db())
		auth.Init(ctx, ds)
		router = server.JWTVerifier(newTestRouter(ds, nil, nil, nil))

		admin := model.User{ID: "admin-1", UserName: "admin", IsAdmin: true, NewPassword: "pw"}
		regular := model.User{ID: "regular-1", UserName: "regular", NewPassword: "pw"}
		putUsers(ctx, ds, &admin, &regular, &model.User{ID: "item", UserName: "target", Name: "Target", Email: "t@example.com", IsAdmin: true, NewPassword: "pw"})
		var err error
		token, err = auth.CreateToken(&admin)
		Expect(err).ToNot(HaveOccurred())
		regularToken, err = auth.CreateToken(&regular)
		Expect(err).ToNot(HaveOccurred())

		ctx = request.WithUser(ctx, admin)
		Expect(ds.Library().Put(ctx, &model.Library{ID: 2, Name: "Library", Path: libraryPath, RemotePath: "/remote", PIDAlbum: "folder", DefaultNewUsers: true})).To(Succeed())
		Expect(ds.Radio().Put(ctx, &model.Radio{ID: "item", Name: "Radio", StreamUrl: "https://example.com/stream", HomePageUrl: "https://example.com"})).To(Succeed())
		Expect(ds.Transcoding().Put(ctx, &model.Transcoding{ID: "item", Name: "test", TargetFormat: "test", Command: "ffmpeg", DefaultBitRate: 128})).To(Succeed())
		Expect(ds.Player().Put(ctx, &model.Player{ID: "item", Name: "Player", Client: "client", UserId: admin.ID, MaxBitRate: 128, ScrobbleEnabled: true})).To(Succeed())
		Expect(ds.Playlist().Put(ctx, &model.Playlist{ID: "item", Name: "Playlist", Comment: "Comment", OwnerID: admin.ID, Public: true})).To(Succeed())
		_, err = ds.Share().Save(ctx, &model.Share{ID: "item", UserID: admin.ID, Description: "Share", Downloadable: true, ResourceType: "playlist", ResourceIDs: "item"})
		Expect(err).ToNot(HaveOccurred())
	})

	DescribeTable("changes nothing when the body has no known field",
		func(path, columnNameBody string) {
			before := do(http.MethodGet, path, "")
			for _, body := range []string{`{}`, columnNameBody} {
				do(http.MethodPut, path, body)
				Expect(do(http.MethodGet, path, "")).To(Equal(before), "body: "+body)
			}
		},
		Entry("user", "/user/item", `{"user_name":"x"}`),
		Entry("radio", "/radio/item", `{"stream_url":"x"}`),
		Entry("transcoding", "/transcoding/item", `{"target_format":"x"}`),
		Entry("player", "/player/item", `{"max_bit_rate":64}`),
		Entry("playlist", "/playlist/item", `{"owner_id":"x"}`),
		Entry("share", "/share/item", `{"resource_ids":"x"}`),
	)

	DescribeTable("checks the update even when the body has no known field",
		func(path string, asAdmin bool, status int) {
			sender := regularToken
			if asAdmin {
				sender = token
			}
			for _, body := range []string{`{}`, `{"unknown":"x"}`} {
				Expect(send(http.MethodPut, path, body, sender).Code).To(Equal(status), "body: "+body)
			}
		},
		Entry("radio, not an admin", "/radio/item", false, http.StatusForbidden),
		Entry("transcoding, not an admin", "/transcoding/item", false, http.StatusForbidden),
		Entry("player, not the owner", "/player/item", false, http.StatusForbidden),
		Entry("playlist, not the owner", "/playlist/item", false, http.StatusForbidden),
		Entry("library, without the required name and path", "/library/2", true, http.StatusBadRequest),
	)

	DescribeTable("changes only the known fields in the body, in any case",
		func(path string, sent, changed map[string]any) {
			expected := do(http.MethodGet, path, "")
			body, err := json.Marshal(sent)
			Expect(err).ToNot(HaveOccurred())

			do(http.MethodPut, path, string(body))

			actual := do(http.MethodGet, path, "")
			maps.Copy(expected, changed)
			delete(expected, "updatedAt")
			delete(actual, "updatedAt")
			Expect(actual).To(Equal(expected))
		},
		Entry("user", "/user/item", map[string]any{"NAME": "New", "user_name": "x"}, map[string]any{"name": "New"}),
		Entry("library", "/library/2", map[string]any{"NAME": "New", "path": libraryPath, "remote_path": "x", "pid_album": "x"}, map[string]any{"name": "New"}),
		Entry("radio", "/radio/item", map[string]any{"NAME": "New", "stream_url": "x"}, map[string]any{"name": "New"}),
		Entry("transcoding", "/transcoding/item", map[string]any{"NAME": "New", "target_format": "x"}, map[string]any{"name": "New"}),
		Entry("player", "/player/item", map[string]any{"NAME": "New", "max_bit_rate": 64}, map[string]any{"name": "New"}),
		Entry("playlist", "/playlist/item", map[string]any{"NAME": "New", "owner_id": "x"}, map[string]any{"name": "New"}),
		Entry("share description", "/share/item", map[string]any{"DESCRIPTION": "New"}, map[string]any{"description": "New"}),
		Entry("share downloadable", "/share/item", map[string]any{"downloadable": false}, map[string]any{"downloadable": false}),
		Entry("share expiration", "/share/item", map[string]any{"expiresAt": expiration}, map[string]any{"expiresAt": expiration}),
	)
})
