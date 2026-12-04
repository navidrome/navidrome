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
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/core/auth"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/persistence"
	"github.com/navidrome/navidrome/plugins"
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
			ID:       "test-plugin-1",
			Path:     "/plugins/test1.wasm",
			Manifest: `{"name":"Test Plugin 1","version":"1.0.0"}`,
			SHA256:   "abc123",
			Enabled:  false,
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

	Context("when plugins are disabled", func() {
		BeforeEach(func() {
			conf.Update(func(c *conf.Options) { c.Plugins.Enabled = false })
		})

		It("returns 404 for all plugin endpoints", func() {
			adminToken, err := auth.CreateToken(&adminUser)
			Expect(err).ToNot(HaveOccurred())

			req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/plugin", nil)
			req.Header.Set(consts.UIAuthorizationHeader, "Bearer "+adminToken)
			w := httptest.NewRecorder()

			router.ServeHTTP(w, req)

			Expect(w.Code).To(Equal(http.StatusNotFound))
		})
	})

	Context("when plugins are enabled", func() {
		Describe("as admin user", func() {
			var adminToken string

			BeforeEach(func() {
				var err error
				adminToken, err = auth.CreateToken(&adminUser)
				Expect(err).ToNot(HaveOccurred())

				// Store test plugins as admin
				adminCtx := request.WithUser(ctx, adminUser)
				Expect(ds.Plugin().Put(adminCtx, &testPlugin1)).To(Succeed())
				Expect(ds.Plugin().Put(adminCtx, &testPlugin2)).To(Succeed())
			})

			Describe("GET /api/plugin", func() {
				It("returns all plugins", func() {
					req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/plugin", nil)
					req.Header.Set(consts.UIAuthorizationHeader, "Bearer "+adminToken)
					w := httptest.NewRecorder()

					router.ServeHTTP(w, req)

					Expect(w.Code).To(Equal(http.StatusOK))

					var plugins []model.Plugin
					err := json.Unmarshal(w.Body.Bytes(), &plugins)
					Expect(err).ToNot(HaveOccurred())
					Expect(plugins).To(HaveLen(2))
				})
			})

			Describe("GET /api/plugin/{id}", func() {
				It("returns a specific plugin", func() {
					req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/plugin/test-plugin-1", nil)
					req.Header.Set(consts.UIAuthorizationHeader, "Bearer "+adminToken)
					w := httptest.NewRecorder()

					router.ServeHTTP(w, req)

					Expect(w.Code).To(Equal(http.StatusOK))

					var plugin model.Plugin
					err := json.Unmarshal(w.Body.Bytes(), &plugin)
					Expect(err).ToNot(HaveOccurred())
					Expect(plugin.ID).To(Equal("test-plugin-1"))
					Expect(plugin.Path).To(Equal("/plugins/test1.wasm"))
				})

				It("returns 404 for non-existent plugin", func() {
					req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/plugin/non-existent", nil)
					req.Header.Set(consts.UIAuthorizationHeader, "Bearer "+adminToken)
					w := httptest.NewRecorder()

					router.ServeHTTP(w, req)

					Expect(w.Code).To(Equal(http.StatusNotFound))
				})
			})

			Describe("PUT /api/plugin/{id}", func() {
				It("rejects a body over the size limit with 413 without updating", func() {
					body := strings.NewReader(`{"enabled":true,"pad":"` + strings.Repeat("x", maxPluginUpdateBody) + `"}`)
					req := httptest.NewRequestWithContext(ctx, http.MethodPut, "/plugin/test-plugin-1", body)
					req.Header.Set(consts.UIAuthorizationHeader, "Bearer "+adminToken)
					req.Header.Set("Content-Type", "application/json")
					w := httptest.NewRecorder()

					router.ServeHTTP(w, req)

					Expect(w.Code).To(Equal(http.StatusRequestEntityTooLarge))
					Expect(mockManager.EnablePluginCalls).To(BeEmpty())
				})

				It("updates plugin enabled state", func() {
					// Configure mock to update the repo when EnablePlugin is called
					mockManager.EnablePluginFn = func(ctx context.Context, id string) error {
						adminCtx := request.WithUser(ctx, adminUser)
						p, _ := ds.Plugin().Get(adminCtx, id)
						p.Enabled = true
						return ds.Plugin().Put(adminCtx, p)
					}

					body := bytes.NewBufferString(`{"enabled":true}`)
					req := httptest.NewRequestWithContext(ctx, http.MethodPut, "/plugin/test-plugin-1", body)
					req.Header.Set(consts.UIAuthorizationHeader, "Bearer "+adminToken)
					req.Header.Set("Content-Type", "application/json")
					w := httptest.NewRecorder()

					router.ServeHTTP(w, req)

					Expect(w.Code).To(Equal(http.StatusOK))

					var plugin model.Plugin
					err := json.Unmarshal(w.Body.Bytes(), &plugin)
					Expect(err).ToNot(HaveOccurred())
					Expect(plugin.Enabled).To(BeTrue())
					Expect(mockManager.EnablePluginCalls).To(ContainElement("test-plugin-1"))
				})

				It("updates plugin config with valid JSON", func() {
					// Configure mock to update the repo when UpdatePluginConfig is called
					mockManager.UpdatePluginConfigFn = func(ctx context.Context, id, configJSON string) error {
						adminCtx := request.WithUser(ctx, adminUser)
						p, _ := ds.Plugin().Get(adminCtx, id)
						p.Config = configJSON
						return ds.Plugin().Put(adminCtx, p)
					}

					body := bytes.NewBufferString(`{"config":"{\"key\":\"value\"}"}`)
					req := httptest.NewRequestWithContext(ctx, http.MethodPut, "/plugin/test-plugin-1", body)
					req.Header.Set(consts.UIAuthorizationHeader, "Bearer "+adminToken)
					req.Header.Set("Content-Type", "application/json")
					w := httptest.NewRecorder()

					router.ServeHTTP(w, req)

					Expect(w.Code).To(Equal(http.StatusOK))

					var plugin model.Plugin
					err := json.Unmarshal(w.Body.Bytes(), &plugin)
					Expect(err).ToNot(HaveOccurred())
					Expect(plugin.Config).To(Equal(`{"key":"value"}`))
					Expect(mockManager.UpdatePluginConfigCalls).To(HaveLen(1))
					Expect(mockManager.UpdatePluginConfigCalls[0].ConfigJSON).To(Equal(`{"key":"value"}`))
				})

				It("rejects invalid JSON in config field", func() {
					body := bytes.NewBufferString(`{"config":"not valid json"}`)
					req := httptest.NewRequestWithContext(ctx, http.MethodPut, "/plugin/test-plugin-1", body)
					req.Header.Set(consts.UIAuthorizationHeader, "Bearer "+adminToken)
					req.Header.Set("Content-Type", "application/json")
					w := httptest.NewRecorder()

					router.ServeHTTP(w, req)

					Expect(w.Code).To(Equal(http.StatusBadRequest))
					Expect(w.Body.String()).To(ContainSubstring("Invalid JSON"))
				})

				It("allows empty config", func() {
					// Configure mock to update the repo when UpdatePluginConfig is called
					mockManager.UpdatePluginConfigFn = func(ctx context.Context, id, configJSON string) error {
						adminCtx := request.WithUser(ctx, adminUser)
						p, _ := ds.Plugin().Get(adminCtx, id)
						p.Config = configJSON
						return ds.Plugin().Put(adminCtx, p)
					}

					body := bytes.NewBufferString(`{"config":""}`)
					req := httptest.NewRequestWithContext(ctx, http.MethodPut, "/plugin/test-plugin-1", body)
					req.Header.Set(consts.UIAuthorizationHeader, "Bearer "+adminToken)
					req.Header.Set("Content-Type", "application/json")
					w := httptest.NewRecorder()

					router.ServeHTTP(w, req)

					Expect(w.Code).To(Equal(http.StatusOK))

					var plugin model.Plugin
					err := json.Unmarshal(w.Body.Bytes(), &plugin)
					Expect(err).ToNot(HaveOccurred())
					Expect(plugin.Config).To(Equal(""))
				})

				It("updates users field", func() {
					// Configure mock to update the repo when UpdatePluginUsers is called
					mockManager.UpdatePluginUsersFn = func(ctx context.Context, id, usersJSON string, allUsers bool) error {
						adminCtx := request.WithUser(ctx, adminUser)
						p, _ := ds.Plugin().Get(adminCtx, id)
						p.Users = usersJSON
						p.AllUsers = allUsers
						return ds.Plugin().Put(adminCtx, p)
					}

					body := bytes.NewBufferString(`{"users":"[\"user1\",\"user2\"]"}`)
					req := httptest.NewRequestWithContext(ctx, http.MethodPut, "/plugin/test-plugin-1", body)
					req.Header.Set(consts.UIAuthorizationHeader, "Bearer "+adminToken)
					req.Header.Set("Content-Type", "application/json")
					w := httptest.NewRecorder()

					router.ServeHTTP(w, req)

					Expect(w.Code).To(Equal(http.StatusOK))

					var plugin model.Plugin
					err := json.Unmarshal(w.Body.Bytes(), &plugin)
					Expect(err).ToNot(HaveOccurred())
					Expect(plugin.Users).To(Equal(`["user1","user2"]`))
					Expect(mockManager.UpdatePluginUsersCalls).To(HaveLen(1))
					Expect(mockManager.UpdatePluginUsersCalls[0].UsersJSON).To(Equal(`["user1","user2"]`))
				})

				It("updates allUsers field", func() {
					// Configure mock to update the repo when UpdatePluginUsers is called
					mockManager.UpdatePluginUsersFn = func(ctx context.Context, id, usersJSON string, allUsers bool) error {
						adminCtx := request.WithUser(ctx, adminUser)
						p, _ := ds.Plugin().Get(adminCtx, id)
						p.Users = usersJSON
						p.AllUsers = allUsers
						return ds.Plugin().Put(adminCtx, p)
					}

					body := bytes.NewBufferString(`{"allUsers":true}`)
					req := httptest.NewRequestWithContext(ctx, http.MethodPut, "/plugin/test-plugin-1", body)
					req.Header.Set(consts.UIAuthorizationHeader, "Bearer "+adminToken)
					req.Header.Set("Content-Type", "application/json")
					w := httptest.NewRecorder()

					router.ServeHTTP(w, req)

					Expect(w.Code).To(Equal(http.StatusOK))

					var plugin model.Plugin
					err := json.Unmarshal(w.Body.Bytes(), &plugin)
					Expect(err).ToNot(HaveOccurred())
					Expect(plugin.AllUsers).To(BeTrue())
					Expect(mockManager.UpdatePluginUsersCalls).To(HaveLen(1))
					Expect(mockManager.UpdatePluginUsersCalls[0].AllUsers).To(BeTrue())
				})

				It("updates both users and allUsers fields together", func() {
					// Configure mock to update the repo when UpdatePluginUsers is called
					mockManager.UpdatePluginUsersFn = func(ctx context.Context, id, usersJSON string, allUsers bool) error {
						adminCtx := request.WithUser(ctx, adminUser)
						p, _ := ds.Plugin().Get(adminCtx, id)
						p.Users = usersJSON
						p.AllUsers = allUsers
						return ds.Plugin().Put(adminCtx, p)
					}

					body := bytes.NewBufferString(`{"users":"[\"user1\"]","allUsers":false}`)
					req := httptest.NewRequestWithContext(ctx, http.MethodPut, "/plugin/test-plugin-1", body)
					req.Header.Set(consts.UIAuthorizationHeader, "Bearer "+adminToken)
					req.Header.Set("Content-Type", "application/json")
					w := httptest.NewRecorder()

					router.ServeHTTP(w, req)

					Expect(w.Code).To(Equal(http.StatusOK))

					var plugin model.Plugin
					err := json.Unmarshal(w.Body.Bytes(), &plugin)
					Expect(err).ToNot(HaveOccurred())
					Expect(plugin.Users).To(Equal(`["user1"]`))
					Expect(plugin.AllUsers).To(BeFalse())
					Expect(mockManager.UpdatePluginUsersCalls).To(HaveLen(1))
				})

				It("rejects invalid JSON in users field", func() {
					body := bytes.NewBufferString(`{"users":"not valid json"}`)
					req := httptest.NewRequestWithContext(ctx, http.MethodPut, "/plugin/test-plugin-1", body)
					req.Header.Set(consts.UIAuthorizationHeader, "Bearer "+adminToken)
					req.Header.Set("Content-Type", "application/json")
					w := httptest.NewRecorder()

					router.ServeHTTP(w, req)

					Expect(w.Code).To(Equal(http.StatusBadRequest))
					Expect(w.Body.String()).To(ContainSubstring("Invalid JSON"))
				})

				It("allows empty users", func() {
					// Configure mock to update the repo when UpdatePluginUsers is called
					mockManager.UpdatePluginUsersFn = func(ctx context.Context, id, usersJSON string, allUsers bool) error {
						adminCtx := request.WithUser(ctx, adminUser)
						p, _ := ds.Plugin().Get(adminCtx, id)
						p.Users = usersJSON
						p.AllUsers = allUsers
						return ds.Plugin().Put(adminCtx, p)
					}

					body := bytes.NewBufferString(`{"users":""}`)
					req := httptest.NewRequestWithContext(ctx, http.MethodPut, "/plugin/test-plugin-1", body)
					req.Header.Set(consts.UIAuthorizationHeader, "Bearer "+adminToken)
					req.Header.Set("Content-Type", "application/json")
					w := httptest.NewRecorder()

					router.ServeHTTP(w, req)

					Expect(w.Code).To(Equal(http.StatusOK))

					var plugin model.Plugin
					err := json.Unmarshal(w.Body.Bytes(), &plugin)
					Expect(err).ToNot(HaveOccurred())
					Expect(plugin.Users).To(Equal(""))
				})

				It("returns 404 for non-existent plugin", func() {
					body := bytes.NewBufferString(`{"enabled":true}`)
					req := httptest.NewRequestWithContext(ctx, http.MethodPut, "/plugin/non-existent", body)
					req.Header.Set(consts.UIAuthorizationHeader, "Bearer "+adminToken)
					req.Header.Set("Content-Type", "application/json")
					w := httptest.NewRecorder()

					router.ServeHTTP(w, req)

					Expect(w.Code).To(Equal(http.StatusNotFound))
				})

				It("returns 400 for invalid request body", func() {
					body := bytes.NewBufferString(`not json`)
					req := httptest.NewRequestWithContext(ctx, http.MethodPut, "/plugin/test-plugin-1", body)
					req.Header.Set(consts.UIAuthorizationHeader, "Bearer "+adminToken)
					req.Header.Set("Content-Type", "application/json")
					w := httptest.NewRecorder()

					router.ServeHTTP(w, req)

					Expect(w.Code).To(Equal(http.StatusBadRequest))
				})
			})

			Describe("DELETE /api/plugin/{id}/data", func() {
				deleteData := func(id string) *httptest.ResponseRecorder {
					req := httptest.NewRequestWithContext(ctx, http.MethodDelete, "/plugin/"+id+"/data", nil)
					req.Header.Set(consts.UIAuthorizationHeader, "Bearer "+adminToken)
					w := httptest.NewRecorder()
					router.ServeHTTP(w, req)
					return w
				}

				It("resets the data and returns the updated plugin", func() {
					adminCtx := request.WithUser(ctx, adminUser)
					testPlugin1.LeftoverData = true
					Expect(ds.Plugin().Put(adminCtx, &testPlugin1)).To(Succeed())
					mockManager.ResetPluginDataFn = func(_ context.Context, id string) error {
						p, err := ds.Plugin().Get(adminCtx, id)
						Expect(err).ToNot(HaveOccurred())
						p.LeftoverData = false
						return ds.Plugin().Put(adminCtx, p)
					}

					w := deleteData("test-plugin-1")

					Expect(w.Code).To(Equal(http.StatusOK))
					Expect(mockManager.ResetPluginDataCalls).To(ConsistOf("test-plugin-1"))
					var plugin model.Plugin
					Expect(json.Unmarshal(w.Body.Bytes(), &plugin)).To(Succeed())
					Expect(plugin.ID).To(Equal("test-plugin-1"))
					Expect(plugin.LeftoverData).To(BeFalse())
				})

				It("returns 404 for non-existent plugin", func() {
					mockManager.ResetDataError = fmt.Errorf("getting plugin: %w", model.ErrNotFound)

					Expect(deleteData("non-existent").Code).To(Equal(http.StatusNotFound))
				})

				It("returns 409 when the plugin is enabled", func() {
					mockManager.ResetDataError = fmt.Errorf("resetting: %w", plugins.ErrPluginEnabled)

					Expect(deleteData("test-plugin-2").Code).To(Equal(http.StatusConflict))
				})

				It("returns 500 when the data can't be deleted", func() {
					mockManager.ResetDataError = errors.New("disk error")

					w := deleteData("test-plugin-1")

					Expect(w.Code).To(Equal(http.StatusInternalServerError))
					Expect(w.Body.String()).To(ContainSubstring("disk error"))
				})
			})

			Describe("POST /api/plugin/rescan", func() {
				It("triggers plugin rescan", func() {
					req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/plugin/rescan", nil)
					req.Header.Set(consts.UIAuthorizationHeader, "Bearer "+adminToken)
					w := httptest.NewRecorder()

					router.ServeHTTP(w, req)

					Expect(w.Code).To(Equal(http.StatusOK))
					Expect(mockManager.RescanPluginsCalls).To(Equal(1))
				})

				It("returns error when rescan fails", func() {
					mockManager.RescanError = errors.New("folder not configured")

					req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/plugin/rescan", nil)
					req.Header.Set(consts.UIAuthorizationHeader, "Bearer "+adminToken)
					w := httptest.NewRecorder()

					router.ServeHTTP(w, req)

					Expect(w.Code).To(Equal(http.StatusInternalServerError))
					Expect(w.Body.String()).To(ContainSubstring("folder not configured"))
				})
			})
		})

		Describe("as regular user", func() {
			var userToken string

			BeforeEach(func() {
				var err error
				userToken, err = auth.CreateToken(&regularUser)
				Expect(err).ToNot(HaveOccurred())
			})

			It("denies access to GET /api/plugin", func() {
				req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/plugin", nil)
				req.Header.Set(consts.UIAuthorizationHeader, "Bearer "+userToken)
				w := httptest.NewRecorder()

				router.ServeHTTP(w, req)

				Expect(w.Code).To(Equal(http.StatusForbidden))
			})

			It("denies access to GET /api/plugin/{id}", func() {
				req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/plugin/test-plugin-1", nil)
				req.Header.Set(consts.UIAuthorizationHeader, "Bearer "+userToken)
				w := httptest.NewRecorder()

				router.ServeHTTP(w, req)

				Expect(w.Code).To(Equal(http.StatusForbidden))
			})

			It("denies access to PUT /api/plugin/{id}", func() {
				body := bytes.NewBufferString(`{"enabled":true}`)
				req := httptest.NewRequestWithContext(ctx, http.MethodPut, "/plugin/test-plugin-1", body)
				req.Header.Set(consts.UIAuthorizationHeader, "Bearer "+userToken)
				req.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()

				router.ServeHTTP(w, req)

				Expect(w.Code).To(Equal(http.StatusForbidden))
			})

			It("denies access to DELETE /api/plugin/{id}/data", func() {
				Expect(ds.Plugin().Put(request.WithUser(ctx, adminUser), &testPlugin1)).To(Succeed())
				req := httptest.NewRequestWithContext(ctx, http.MethodDelete, "/plugin/test-plugin-1/data", nil)
				req.Header.Set(consts.UIAuthorizationHeader, "Bearer "+userToken)
				w := httptest.NewRecorder()

				router.ServeHTTP(w, req)

				Expect(w.Code).To(Equal(http.StatusForbidden))
				Expect(mockManager.ResetPluginDataCalls).To(BeEmpty())
			})

			It("denies access to POST /api/plugin/rescan", func() {
				req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/plugin/rescan", nil)
				req.Header.Set(consts.UIAuthorizationHeader, "Bearer "+userToken)
				w := httptest.NewRecorder()

				router.ServeHTTP(w, req)

				Expect(w.Code).To(Equal(http.StatusForbidden))
			})
		})

		Describe("without authentication", func() {
			It("denies access to plugin endpoints", func() {
				req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/plugin", nil)
				w := httptest.NewRecorder()

				router.ServeHTTP(w, req)

				Expect(w.Code).To(Equal(http.StatusUnauthorized))
			})
		})
	})
})
