package plugins

import (
	"net/http"
	"net/http/httptest"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/model"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("plugin HTTP policy", func() {
	It("blocks HTTP.Execute for the configured plugin before sending a request", func() {
		conf.Update(func(c *conf.Options) {
			c.Plugins.HTTPHostRestrictions = []conf.PluginHTTPHostRestriction{
				{PluginID: "test-streams", AllowedHosts: []string{}},
			}
		})
		p, _ := loadStreamsPlugin("test-streams"+PackageExtension, 0)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		DeferCleanup(server.Close)

		out, err := callPluginFunction[streamsInput, streamsOutput](GinkgoT().Context(), p, "download",
			streamsInput{URL: server.URL, Path: "download.bin"})
		Expect(err).NotTo(HaveOccurred())
		Expect(out.Error).To(ContainSubstring("blocked by the server's plugin HTTP policy"))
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
