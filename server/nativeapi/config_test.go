package nativeapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/core/auth"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/persistence"
	"github.com/navidrome/navidrome/server"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Config API", func() {
	var ctx context.Context
	var ds model.DataStore
	var router http.Handler
	var adminUser, regularUser model.User

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		conf.Update(func(c *conf.Options) {
			c.EnableSharing = false
			c.DevUIShowConfig = true
		}) // Enable config endpoint for tests
		ds = persistence.New(db.Db())
		auth.Init(ctx, ds)
		nativeRouter := newTestRouter(ds, nil, nil, nil)
		router = server.JWTVerifier(nativeRouter)

		// Create test users
		adminUser = model.User{
			ID:          "admin-1",
			UserName:    "admin",
			Name:        "Admin User",
			IsAdmin:     true,
			NewPassword: "adminpass",
		}
		regularUser = model.User{
			ID:          "user-1",
			UserName:    "regular",
			Name:        "Regular User",
			IsAdmin:     false,
			NewPassword: "userpass",
		}

		putUsers(ctx, ds, &adminUser, &regularUser)
	})

	Describe("GET /api/config", func() {
		Context("as admin user", func() {
			var adminToken string

			BeforeEach(func() {
				var err error
				adminToken, err = auth.CreateToken(&adminUser)
				Expect(err).ToNot(HaveOccurred())
			})

			It("returns config successfully", func() {
				req := createAuthenticatedConfigRequest(adminToken)
				w := httptest.NewRecorder()

				router.ServeHTTP(w, req)

				Expect(w.Code).To(Equal(http.StatusOK))
				var resp configResponse
				Expect(json.Unmarshal(w.Body.Bytes(), &resp)).To(Succeed())
				Expect(resp.ID).To(Equal("config"))
				Expect(resp.ConfigFile).To(Equal(conf.Server().ConfigFile))
				Expect(resp.Config).ToNot(BeEmpty())
			})

			It("redacts sensitive fields", func() {
				conf.Update(func(c *conf.Options) {
					c.LastFM.ApiKey = "secretapikey123"
					c.PasswordEncryptionKey = "encryptionkey789"
					c.DevAutoCreateAdminPassword = "adminpassword123"
					c.Prometheus.Password = "prometheuspass"
				})

				req := createAuthenticatedConfigRequest(adminToken)
				w := httptest.NewRecorder()

				router.ServeHTTP(w, req)

				Expect(w.Code).To(Equal(http.StatusOK))
				var resp configResponse
				Expect(json.Unmarshal(w.Body.Bytes(), &resp)).To(Succeed())

				// Check LastFM.ApiKey (partially masked)
				lastfm, ok := resp.Config["LastFM"].(map[string]any)
				Expect(ok).To(BeTrue())
				Expect(lastfm["ApiKey"]).To(Equal("s*************3"))

				// Check PasswordEncryptionKey (fully masked)
				Expect(resp.Config["PasswordEncryptionKey"]).To(Equal("****"))

				// Check DevAutoCreateAdminPassword (fully masked)
				Expect(resp.Config["DevAutoCreateAdminPassword"]).To(Equal("****"))

				// Check Prometheus.Password (fully masked)
				prometheus, ok := resp.Config["Prometheus"].(map[string]any)
				Expect(ok).To(BeTrue())
				Expect(prometheus["Password"]).To(Equal("****"))
			})

			It("handles empty sensitive values", func() {
				conf.Update(func(c *conf.Options) {
					c.LastFM.ApiKey = ""
					c.PasswordEncryptionKey = ""
				})

				req := createAuthenticatedConfigRequest(adminToken)
				w := httptest.NewRecorder()

				router.ServeHTTP(w, req)

				Expect(w.Code).To(Equal(http.StatusOK))
				var resp configResponse
				Expect(json.Unmarshal(w.Body.Bytes(), &resp)).To(Succeed())

				// Check LastFM.ApiKey - should be preserved because it's empty
				lastfm, ok := resp.Config["LastFM"].(map[string]any)
				Expect(ok).To(BeTrue())
				Expect(lastfm["ApiKey"]).To(Equal(""))

				// Empty sensitive values should remain empty
				Expect(resp.Config["PasswordEncryptionKey"]).To(Equal(""))
			})
		})

		Context("as regular user", func() {
			var userToken string

			BeforeEach(func() {
				var err error
				userToken, err = auth.CreateToken(&regularUser)
				Expect(err).ToNot(HaveOccurred())
			})

			It("denies access with forbidden status", func() {
				req := createAuthenticatedConfigRequest(userToken)
				w := httptest.NewRecorder()

				router.ServeHTTP(w, req)

				Expect(w.Code).To(Equal(http.StatusForbidden))
			})
		})

		Context("without authentication", func() {
			It("denies access with unauthorized status", func() {
				req := createUnauthenticatedConfigRequest("GET", "/config/", nil)
				w := httptest.NewRecorder()

				router.ServeHTTP(w, req)

				Expect(w.Code).To(Equal(http.StatusUnauthorized))
			})
		})
	})
})

var _ = DescribeTable("redactValue",
	func(key, value, expected string) {
		Expect(redactValue(key, value)).To(Equal(expected))
	},
	Entry("partially masks a long sensitive value", "LastFM.ApiKey", "ba46f0e84a", "b********a"),
	Entry("partially masks at the 7-char boundary", "LastFM.ApiKey", "abcdefg", "a*****g"),
	Entry("fully masks a short partial-mask value", "LastFM.ApiKey", "ab", "****"),
	Entry("fully masks a 1-char partial-mask value", "LastFM.ApiKey", "a", "****"),
	Entry("fully masks LastFM.Secret", "LastFM.Secret", "short", "****"),
	Entry("fully masks PasswordEncryptionKey", "PasswordEncryptionKey", "1234567890", "****"),
	Entry("fully masks a short PasswordEncryptionKey", "PasswordEncryptionKey", "12345", "****"),
	Entry("fully masks DevAutoCreateAdminPassword", "DevAutoCreateAdminPassword", "1234567890", "****"),
	Entry("fully masks a short DevAutoCreateAdminPassword", "DevAutoCreateAdminPassword", "short", "****"),
	Entry("fully masks Prometheus.Password", "Prometheus.Password", "short", "****"),
	Entry("fully masks a long Prometheus.Password", "Prometheus.Password", "1234567890", "****"),
	Entry("keeps non-sensitive values", "SomeOtherField", "secretvalue", "secretvalue"),
	Entry("keeps MusicFolder", "MusicFolder", "/path/to/music", "/path/to/music"),
	Entry("keeps Port", "Port", "4533", "4533"),
	Entry("keeps empty sensitive values", "LastFM.ApiKey", "", ""),
	Entry("keeps empty fully-masked values", "PasswordEncryptionKey", "", ""),
	Entry("keeps empty non-sensitive values", "NonSensitive", "", ""),
)

// Helper functions

func createAuthenticatedConfigRequest(token string) *http.Request {
	req := httptest.NewRequestWithContext(GinkgoT().Context(), http.MethodGet, "/config/config", nil)
	req.Header.Set(consts.UIAuthorizationHeader, "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	return req
}

func createUnauthenticatedConfigRequest(method, path string, body *bytes.Buffer) *http.Request {
	if body == nil {
		body = &bytes.Buffer{}
	}
	req := httptest.NewRequestWithContext(GinkgoT().Context(), method, path, body)
	req.Header.Set("Content-Type", "application/json")
	return req
}
