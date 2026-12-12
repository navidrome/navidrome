package conf_test

import (
	"os"
	"path/filepath"

	"github.com/navidrome/navidrome/conf"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/spf13/viper"
)

var _ = Describe("Plugin HTTP host restrictions", func() {
	BeforeEach(func() {
		viper.Reset()
		conf.SetViperDefaults()
		viper.SetDefault("datafolder", GinkgoT().TempDir())
		conf.ResetConf()
		DeferCleanup(conf.PanicOnLogFatal())
	})

	load := func(config string) {
		GinkgoHelper()
		path := filepath.Join(GinkgoT().TempDir(), "navidrome.toml")
		Expect(os.WriteFile(path, []byte(config), 0600)).To(Succeed())
		conf.LoadFromFile(path)
	}

	It("preserves plugin IDs and distinguishes deny-all from an absent rule", func() {
		load(`
[[Plugins.HTTPHostRestrictions]]
PluginID = "AudioMuse.local"
AllowedHosts = ["127.0.0.1", "API.Example.org", "*.internal.example", "10.0.0.0/8", "::1"]

[[Plugins.HTTPHostRestrictions]]
PluginID = "offline"
AllowedHosts = []
`)
		options := conf.Server().Plugins
		Expect(options.HTTPHostsFor("AudioMuse.local")).To(Equal(
			[]string{"127.0.0.1", "api.example.org", "*.internal.example", "10.0.0.0/8", "::1"},
		))
		Expect(options.HTTPHostsFor("offline")).To(Equal([]string{}))
		Expect(options.HTTPHostsFor("audiomuse.local")).To(BeNil())
	})

	DescribeTable("rejects invalid restrictions during startup",
		func(config, message string) {
			Expect(func() { load(config) }).To(PanicWith(ContainSubstring(message)))
		},
		Entry("omitted host list", `
[[Plugins.HTTPHostRestrictions]]
PluginID = "audiomuseai"
`, "AllowedHosts is required"),
		Entry("duplicate plugin ID", `
[[Plugins.HTTPHostRestrictions]]
PluginID = "audiomuseai"
AllowedHosts = []
[[Plugins.HTTPHostRestrictions]]
PluginID = "audiomuseai"
AllowedHosts = ["127.0.0.1"]
`, "duplicate PluginID"),
		Entry("a wildcard for every host", `
[[Plugins.HTTPHostRestrictions]]
PluginID = "audiomuseai"
AllowedHosts = ["*"]
`, `invalid host "*"`),
		Entry("a URL", `
[[Plugins.HTTPHostRestrictions]]
PluginID = "audiomuseai"
AllowedHosts = ["http://127.0.0.1:8000"]
`, "invalid host"),
	)
})
