package conf_test

import (
	"github.com/navidrome/navidrome/conf"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/spf13/viper"
)

var _ = Describe("OIDC options", func() {
	BeforeEach(func() {
		viper.Reset()
		conf.SetViperDefaults()
		viper.SetDefault("datafolder", GinkgoT().TempDir())
		viper.SetDefault("loglevel", "error")
		conf.ResetConf()
		DeferCleanup(conf.PanicOnLogFatal())
	})

	enable := func() {
		viper.Set("oidc.enabled", true)
		viper.Set("oidc.issuerurl", "https://id.example.com")
		viper.Set("oidc.clientid", "navidrome")
		viper.Set("oidc.clientsecret", "secret")
		viper.Set("baseurl", "https://music.example.com")
	}

	It("is off by default", func() {
		conf.Load(true)

		Expect(conf.Server().OIDC.Enabled).To(BeFalse())
		Expect(conf.Server().OIDC.AutoCreateUsers).To(BeFalse())
		Expect(conf.Server().OIDC.DisablePasswordLogin).To(BeFalse())
		Expect(conf.Server().OIDC.ButtonText).To(BeEmpty())
		Expect(conf.Server().OIDC.Scopes).To(Equal("openid profile email"))
		Expect(conf.Server().OIDC.UserClaim).To(Equal("preferred_username"))
	})

	It("accepts a complete configuration", func() {
		enable()

		Expect(func() { conf.Load(true) }).ToNot(Panic())
	})

	DescribeTable("refuses to start with a bad value",
		func(key, value, message string) {
			enable()
			viper.Set(key, value)

			Expect(func() { conf.Load(true) }).To(PanicWith(ContainSubstring(message)))
		},
		Entry("no issuer", "oidc.issuerurl", "", "OIDC.IssuerURL"),
		Entry("no client ID", "oidc.clientid", "", "OIDC.ClientID"),
		Entry("no client secret", "oidc.clientsecret", "", "OIDC.ClientSecret"),
		Entry("no user claim", "oidc.userclaim", "", "OIDC.UserClaim"),
		Entry("no base URL", "baseurl", "", "BaseURL"),
		Entry("an issuer without a scheme", "oidc.issuerurl", "id.example.com", "OIDC.IssuerURL"),
	)

	DescribeTable("disabling password login",
		func(enabled, disable, expected bool) {
			if enabled {
				enable()
			}
			viper.Set("oidc.disablepasswordlogin", disable)
			conf.Load(true)

			Expect(conf.Server().OIDC.PasswordLoginDisabled()).To(Equal(expected))
		},
		Entry("applies when OIDC is enabled", true, true, true),
		Entry("is ignored when OIDC is disabled", false, true, false),
		Entry("is off unless asked for", true, false, false),
	)
})
