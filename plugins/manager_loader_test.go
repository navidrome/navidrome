package plugins

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/model"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("plugin allowed hosts", func() {
	var ctx context.Context

	BeforeEach(func() {
		ctx = GinkgoT().Context()
	})

	DescribeTable("limits HTTP.Execute of a loaded plugin to the stored hosts",
		func(allowedHosts string, restrict bool, expectedError OmegaMatcher) {
			manager, _ := createTestManagerWithPlugins(nil, "test-streams"+PackageExtension)
			server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
			DeferCleanup(server.Close)

			Expect(manager.UpdatePluginHosts(ctx, "test-streams", allowedHosts, restrict)).To(Succeed())

			out, err := callPluginFunction[streamsInput, streamsOutput](ctx, loadedTestPlugin(manager, "test-streams"), "download",
				streamsInput{URL: server.URL, Path: "download.bin"})
			Expect(err).ToNot(HaveOccurred())
			Expect(out.Error).To(expectedError)
		},
		Entry("allows a listed host", `["127.0.0.1"]`, true, BeEmpty()),
		Entry("blocks a host that is not listed", `["example.com"]`, true, ContainSubstring(notInAllowedHosts)),
		Entry("blocks every host when the list is empty", ``, true, ContainSubstring(notInAllowedHosts)),
		Entry("ignores the list when the restriction is off", `["example.com"]`, false, BeEmpty()),
	)

	It("limits WebSocket.Connect of a loaded plugin to the stored hosts", func() {
		stubLocalhostDNS()
		manager, _ := createTestManagerWithPlugins(nil, "test-websocket"+PackageExtension)

		Expect(manager.UpdatePluginHosts(ctx, "test-websocket", `["example.com"]`, true)).To(Succeed())

		_, err := findWebSocketService(manager, "test-websocket").Connect(ctx, "wss://echo.websocket.org", nil, "")
		Expect(err).To(MatchError(ContainSubstring(notInAllowedHosts)))
	})

	It("does not load a plugin whose stored hosts are not valid JSON", func() {
		manager, _ := createTestManagerWithPlugins(nil, "test-streams"+PackageExtension)
		Expect(manager.DisablePlugin(ctx, "test-streams")).To(Succeed())
		repo := manager.ds.Plugin()
		stored, err := repo.Get(adminContext(ctx), "test-streams")
		Expect(err).ToNot(HaveOccurred())
		stored.RestrictHosts, stored.AllowedHosts = true, `["127.0.0.1"`
		Expect(repo.Put(adminContext(ctx), stored)).To(Succeed())

		Expect(manager.EnablePlugin(ctx, "test-streams")).To(MatchError(ContainSubstring("parsing plugin allowed hosts")))
		Expect(manager.plugins).ToNot(HaveKey("test-streams"))
	})
})

var _ = Describe("plugin SQLite size cap", func() {
	DescribeTable("caps the database of a loaded plugin at the stored size, not the manifest's 64KB",
		func(storedSize int64, minRows, maxRows int) {
			ctx := GinkgoT().Context()
			conf.Update(func(c *conf.Options) { c.DataFolder = conf.NewDir(GinkgoT().TempDir()) })
			manager, _ := createTestManagerWithPlugins(nil, "test-sqlite"+PackageExtension)

			Expect(manager.UpdatePluginSQLiteMaxSize(ctx, "test-sqlite", storedSize)).To(Succeed())

			Expect(fillTestSQLite(ctx, manager)).To(And(BeNumerically(">=", minRows), BeNumerically("<", maxRows)))
		},
		Entry("a stored size lower than the manifest's", int64(16*1000), 1, 16),
		Entry("a stored size higher than the manifest's", int64(128*1000), 64, 128),
	)
})

var _ = Describe("plugin SQLite migrations", func() {
	It("does not load a plugin whose manifest migration fails, and stores the error", func() {
		ctx := GinkgoT().Context()
		tmpDir := GinkgoT().TempDir()
		conf.Update(func(c *conf.Options) {
			c.DataFolder = conf.NewDir(tmpDir)
			c.CacheFolder = conf.NewDir(tmpDir)
		})
		pkg, err := openPackage(filepath.Join(testdataDir, "test-sqlite"+PackageExtension))
		Expect(err).ToNot(HaveOccurred())
		pkg.Manifest.Permissions.Sqlite.Migrations = []string{"CREATE TABLE t (x)", "INSERT INTO missing VALUES (1)"}
		ndpPath := filepath.Join(tmpDir, "test-sqlite"+PackageExtension)
		Expect(createTestPackage(ndpPath, pkg.Manifest, pkg.WasmBytes)).To(Succeed())

		ds := newTestDataStore(model.Plugin{ID: "test-sqlite", Path: ndpPath, Enabled: true, AllUsers: true})
		m := &Manager{plugins: make(map[string]*plugin), ds: ds, metrics: noopMetricsRecorder{}}
		DeferCleanup(func() { _ = m.Stop(ctx) })
		Expect(m.loadEnabledPlugins(ctx)).To(Succeed())

		Expect(m.plugins).ToNot(HaveKey("test-sqlite"))
		stored, err := ds.Plugin().Get(adminContext(ctx), "test-sqlite")
		Expect(err).ToNot(HaveOccurred())
		Expect(stored.LastError).To(ContainSubstring("migration 2 failed"))
	})
})

var _ = Describe("buildExtismManifest", func() {
	var pkg *ndpPackage

	BeforeEach(func() {
		pkg = &ndpPackage{
			WasmBytes: []byte("wasm"),
			Manifest: &Manifest{Permissions: &Permissions{
				Library: &LibraryPermission{Reason: new("test"), Filesystem: true},
				Http:    &HTTPPermission{Reason: new("test"), RequiredHosts: []string{"example.com"}},
			}},
		}
	})

	It("never sets AllowedPaths, even with filesystem permission", func() {
		Expect(buildExtismManifest(pkg, nil).AllowedPaths).To(BeEmpty())
	})

	It("never sets AllowedHosts, so plugin HTTP can't bypass the host service's SSRF guard", func() {
		Expect(buildExtismManifest(pkg, nil).AllowedHosts).To(BeEmpty())
	})
})

var _ = Describe("loadPluginWithConfig", func() {
	// Discovery already rejects these, but a row predating that check, or one
	// left behind by a failed sync, must not reach the mount setup
	It("refuses a plugin whose ID is not usable as a directory name", func() {
		m := &Manager{plugins: make(map[string]*plugin)}

		err := m.loadPluginWithConfig(&model.Plugin{ID: "..", Path: "/does/not/matter.ndp"})

		Expect(err).To(MatchError(ContainSubstring("invalid plugin ID")))
	})
})

var _ = Describe("parsePluginConfig", func() {
	It("returns nil for empty string", func() {
		result, err := parsePluginConfig("")
		Expect(err).ToNot(HaveOccurred())
		Expect(result).To(BeNil())
	})

	It("handles mixed value types", func() {
		result, err := parsePluginConfig(`{"api_key": "secret", "timeout": 30, "rate": 1.5, "enabled": true, "tags": ["a", "b"]}`)
		Expect(err).ToNot(HaveOccurred())
		Expect(result).To(HaveLen(5))
		Expect(result["api_key"]).To(Equal("secret"))
		Expect(result["timeout"]).To(Equal("30"))
		Expect(result["rate"]).To(Equal("1.5"))
		Expect(result["enabled"]).To(Equal("true"))
		Expect(result["tags"]).To(Equal(`["a","b"]`))
	})

	It("returns error for invalid JSON", func() {
		_, err := parsePluginConfig(`{invalid json}`)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("parsing plugin config"))
	})

	It("handles null values", func() {
		result, err := parsePluginConfig(`{"key": null}`)
		Expect(err).ToNot(HaveOccurred())
		Expect(result).To(HaveLen(1))
		Expect(result["key"]).To(Equal("null"))
	})
})
