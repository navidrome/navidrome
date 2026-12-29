package nativeapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/core/auth"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/persistence"
	"github.com/navidrome/navidrome/server"
	"github.com/navidrome/navidrome/tests"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Plugin API", func() {
	var ctx context.Context
	var ds model.DataStore
	var mockManager *tests.MockPluginManager
	var router http.Handler
	var adminUser, regularUser model.User
	var testPlugin1, testPlugin2 model.Plugin

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		conf.Update(func(c *conf.Options) {
			c.EnableSharing = false
			c.Plugins.Enabled = true
		})
		ds = persistence.New(db.Db())
		mockManager = &tests.MockPluginManager{}
		auth.Init(ctx, ds)
		nativeRouter := newTestRouter(ds, nil, mockManager, nil)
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

		// Create test plugins
		testPlugin1 = model.Plugin{
			ID:             "test-plugin-1",
			Path:           "/plugins/test1.wasm",
			Manifest:       `{"name":"Test Plugin 1","version":"1.0.0"}`,
			Users:          `["stored"]`,
			LinkByUsername: true,
			AllowedHosts:   `["stored.com"]`,
			RestrictHosts:  true,
			SHA256:         "abc123",
			Enabled:        false,
		}
		testPlugin2 = model.Plugin{
			ID:       "test-plugin-2",
			Path:     "/plugins/test2.wasm",
			Manifest: `{"name":"Test Plugin 2","version":"2.0.0"}`,
			Config:   `{"setting":"value"}`,
			SHA256:   "def456",
			Enabled:  true,
		}

		putUsers(ctx, ds, &adminUser, &regularUser)
	})

	send := func(method, path, body, token string) *httptest.ResponseRecorder {
		req := createAuthenticatedRequest(method, path, bytes.NewBufferString(body), token)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	Context("when plugins are disabled", func() {
		BeforeEach(func() {
			conf.Update(func(c *conf.Options) { c.Plugins.Enabled = false })
		})

		It("returns 404 for all plugin endpoints", func() {
			adminToken, err := auth.CreateToken(&adminUser)
			Expect(err).ToNot(HaveOccurred())

			Expect(send(http.MethodGet, "/plugin", "", adminToken).Code).To(Equal(http.StatusNotFound))
		})
	})

	Context("when plugins are enabled", func() {
		Describe("as admin user", func() {
			var adminToken string

			BeforeEach(func() {
				var err error
				adminToken, err = auth.CreateToken(&adminUser)
				Expect(err).ToNot(HaveOccurred())

				adminCtx := request.WithUser(ctx, adminUser)
				Expect(ds.Plugin().Put(adminCtx, &testPlugin1)).To(Succeed())
				Expect(ds.Plugin().Put(adminCtx, &testPlugin2)).To(Succeed())
			})

			It("returns all plugins", func() {
				w := send(http.MethodGet, "/plugin", "", adminToken)

				Expect(w.Code).To(Equal(http.StatusOK))
				var plugins []model.Plugin
				Expect(json.Unmarshal(w.Body.Bytes(), &plugins)).To(Succeed())
				Expect(plugins).To(HaveLen(2))
			})

			Describe("GET /api/plugin/{id}", func() {
				It("returns a specific plugin", func() {
					w := send(http.MethodGet, "/plugin/test-plugin-1", "", adminToken)

					Expect(w.Code).To(Equal(http.StatusOK))
					var plugin model.Plugin
					Expect(json.Unmarshal(w.Body.Bytes(), &plugin)).To(Succeed())
					Expect(plugin.ID).To(Equal("test-plugin-1"))
					Expect(plugin.Path).To(Equal("/plugins/test1.wasm"))
				})

				It("returns 404 for non-existent plugin", func() {
					Expect(send(http.MethodGet, "/plugin/non-existent", "", adminToken).Code).To(Equal(http.StatusNotFound))
				})
			})

			Describe("PUT /api/plugin/{id}", func() {
				put := func(body string) *httptest.ResponseRecorder {
					return send(http.MethodPut, "/plugin/test-plugin-1", body, adminToken)
				}

				It("rejects a body over the size limit with 413 without updating", func() {
					w := put(`{"enabled":true,"pad":"` + strings.Repeat("x", maxPluginUpdateBody) + `"}`)

					Expect(w.Code).To(Equal(http.StatusRequestEntityTooLarge))
					Expect(mockManager.EnablePluginCalls).To(BeEmpty())
				})

				It("enables the plugin and returns its refreshed state", func() {
					mockManager.EnablePluginFn = func(ctx context.Context, id string) error {
						adminCtx := request.WithUser(ctx, adminUser)
						p, _ := ds.Plugin().Get(adminCtx, id)
						p.Enabled = true
						return ds.Plugin().Put(adminCtx, p)
					}

					w := put(`{"enabled":true}`)

					Expect(w.Code).To(Equal(http.StatusOK))
					var plugin model.Plugin
					Expect(json.Unmarshal(w.Body.Bytes(), &plugin)).To(Succeed())
					Expect(plugin.Enabled).To(BeTrue())
					Expect(mockManager.EnablePluginCalls).To(ConsistOf("test-plugin-1"))
				})

				DescribeTable("forwards the config",
					func(body, expected string) {
						Expect(put(body).Code).To(Equal(http.StatusOK))
						Expect(mockManager.UpdatePluginConfigCalls).To(HaveLen(1))
						Expect(mockManager.UpdatePluginConfigCalls[0].ConfigJSON).To(Equal(expected))
					},
					Entry("valid JSON", `{"config":"{\"key\":\"value\"}"}`, `{"key":"value"}`),
					Entry("empty config", `{"config":""}`, ""),
				)

				DescribeTable("forwards users, keeping the stored value for an omitted field",
					func(body, expectedUsers string, expectedAllUsers bool) {
						Expect(put(body).Code).To(Equal(http.StatusOK))
						Expect(mockManager.UpdatePluginUsersCalls).To(HaveLen(1))
						Expect(mockManager.UpdatePluginUsersCalls[0].UsersJSON).To(Equal(expectedUsers))
						Expect(mockManager.UpdatePluginUsersCalls[0].AllUsers).To(Equal(expectedAllUsers))
					},
					Entry("users only", `{"users":"[\"user1\",\"user2\"]"}`, `["user1","user2"]`, false),
					Entry("allUsers only", `{"allUsers":true}`, `["stored"]`, true),
					Entry("users and allUsers", `{"users":"[\"user1\"]","allUsers":false}`, `["user1"]`, false),
					Entry("empty users", `{"users":""}`, "", false),
				)

				DescribeTable("forwards the login settings, keeping the stored value for an omitted field",
					func(body string, linkByUsername, createUsers bool) {
						Expect(put(body).Code).To(Equal(http.StatusOK))
						Expect(mockManager.UpdatePluginAuthCalls).To(HaveLen(1))
						Expect(mockManager.UpdatePluginAuthCalls[0].LinkByUsername).To(Equal(linkByUsername))
						Expect(mockManager.UpdatePluginAuthCalls[0].CreateUsers).To(Equal(createUsers))
					},
					Entry("createUsers only", `{"createUsers":true}`, true, true),
					Entry("linkByUsername only", `{"linkByUsername":false}`, false, false),
				)

				DescribeTable("forwards the allowed hosts, keeping the stored value for an omitted field",
					func(body, hosts string, restrict bool) {
						Expect(put(body).Code).To(Equal(http.StatusOK))
						Expect(mockManager.UpdatePluginHostsCalls).To(HaveLen(1))
						Expect(mockManager.UpdatePluginHostsCalls[0].HostsJSON).To(Equal(hosts))
						Expect(mockManager.UpdatePluginHostsCalls[0].Restrict).To(Equal(restrict))
					},
					Entry("allowedHosts only", `{"allowedHosts":"[\"new.com\"]"}`, `["new.com"]`, true),
					Entry("restrictHosts only", `{"restrictHosts":false}`, `["stored.com"]`, false),
				)

				It("returns 400 and saves nothing else when an allowed host is invalid", func() {
					mockManager.HostsError = fmt.Errorf("%w: invalid allowed host", model.ErrValidation)

					w := put(`{"allowedHosts":"[\"*\"]","config":"{}","allUsers":true,"allLibraries":true,"createUsers":true,"enabled":true}`)

					Expect(w.Code).To(Equal(http.StatusBadRequest))
					Expect(w.Body.String()).To(MatchJSON(`{"message":"validation error: invalid allowed host"}`))
					Expect(mockManager.UpdatePluginConfigCalls).To(BeEmpty())
					Expect(mockManager.UpdatePluginUsersCalls).To(BeEmpty())
					Expect(mockManager.UpdatePluginLibrariesCalls).To(BeEmpty())
					Expect(mockManager.UpdatePluginAuthCalls).To(BeEmpty())
					Expect(mockManager.EnablePluginCalls).To(BeEmpty())
				})

				DescribeTable("parses the SQLite max size into bytes",
					func(body string, expected int64) {
						Expect(put(body).Code).To(Equal(http.StatusOK))
						Expect(mockManager.UpdatePluginSQLiteMaxSizeCalls).To(HaveLen(1))
						Expect(mockManager.UpdatePluginSQLiteMaxSizeCalls[0].MaxSize).To(Equal(expected))
					},
					Entry("a size with a unit", `{"sqliteMaxSize":"1MB"}`, int64(1000*1000)),
					Entry("an empty value removes the cap", `{"sqliteMaxSize":""}`, int64(0)),
				)

				It("does not touch the SQLite max size when the field is omitted", func() {
					Expect(put(`{"config":"{}"}`).Code).To(Equal(http.StatusOK))
					Expect(mockManager.UpdatePluginSQLiteMaxSizeCalls).To(BeEmpty())
				})

				It("returns 400 and saves nothing when the SQLite max size is invalid", func() {
					w := put(`{"sqliteMaxSize":"lots","allowedHosts":"[]","config":"{}","allUsers":true,"enabled":true}`)

					Expect(w.Code).To(Equal(http.StatusBadRequest))
					Expect(w.Body.String()).To(ContainSubstring(`SQLite max size: invalid size \"lots\"`))
					Expect(mockManager.UpdatePluginSQLiteMaxSizeCalls).To(BeEmpty())
					Expect(mockManager.UpdatePluginHostsCalls).To(BeEmpty())
					Expect(mockManager.UpdatePluginConfigCalls).To(BeEmpty())
					Expect(mockManager.UpdatePluginUsersCalls).To(BeEmpty())
					Expect(mockManager.EnablePluginCalls).To(BeEmpty())
				})

				DescribeTable("rejects invalid JSON",
					func(body string) {
						w := put(body)
						Expect(w.Code).To(Equal(http.StatusBadRequest))
						Expect(w.Body.String()).To(ContainSubstring("Invalid JSON"))
					},
					Entry("in the config field", `{"config":"not valid json"}`),
					Entry("in the users field", `{"users":"not valid json"}`),
				)

				It("returns 404 for non-existent plugin", func() {
					Expect(send(http.MethodPut, "/plugin/non-existent", `{"enabled":true}`, adminToken).Code).To(Equal(http.StatusNotFound))
				})

				It("returns 400 for invalid request body", func() {
					Expect(put(`not json`).Code).To(Equal(http.StatusBadRequest))
				})
			})

			Describe("POST /api/plugin/rescan", func() {
				It("triggers plugin rescan", func() {
					Expect(send(http.MethodPost, "/plugin/rescan", "", adminToken).Code).To(Equal(http.StatusOK))
					Expect(mockManager.RescanPluginsCalls).To(Equal(1))
				})

				It("returns error when rescan fails", func() {
					mockManager.RescanError = errors.New("folder not configured")

					w := send(http.MethodPost, "/plugin/rescan", "", adminToken)

					Expect(w.Code).To(Equal(http.StatusInternalServerError))
					Expect(w.Body.String()).To(ContainSubstring("folder not configured"))
				})
			})
		})

		DescribeTable("denies access to regular users",
			func(method, path, body string) {
				userToken, err := auth.CreateToken(&regularUser)
				Expect(err).ToNot(HaveOccurred())
				Expect(send(method, path, body, userToken).Code).To(Equal(http.StatusForbidden))
			},
			Entry("GET /api/plugin", http.MethodGet, "/plugin", ""),
			Entry("GET /api/plugin/{id}", http.MethodGet, "/plugin/test-plugin-1", ""),
			Entry("PUT /api/plugin/{id}", http.MethodPut, "/plugin/test-plugin-1", `{"enabled":true}`),
			Entry("POST /api/plugin/rescan", http.MethodPost, "/plugin/rescan", ""),
		)

		It("denies access without authentication", func() {
			req := createUnauthenticatedRequest(http.MethodGet, "/plugin", nil)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			Expect(w.Code).To(Equal(http.StatusUnauthorized))
		})
	})
})
