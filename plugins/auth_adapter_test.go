package plugins

import (
	"net/url"

	"github.com/navidrome/navidrome/core/auth"
	"github.com/navidrome/navidrome/core/pluginauth"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("AuthPlugin", Ordered, func() {
	var (
		authManager *Manager
		provider    pluginauth.Provider
	)

	BeforeAll(func() {
		authManager, _ = createTestManagerWithPlugins(nil,
			"test-auth"+PackageExtension,
			"test-lyrics"+PackageExtension,
		)
		var ok bool
		provider, ok = authManager.LoadAuth("test-auth")
		Expect(ok).To(BeTrue())
	})

	Describe("LoadAuth", func() {
		It("returns false for a plugin without the Auth capability", func() {
			_, ok := authManager.LoadAuth("test-lyrics")
			Expect(ok).To(BeFalse())
		})

		It("lists the plugin under the Auth capability", func() {
			Expect(authManager.PluginNames(pluginauth.CapabilityAuth)).To(ConsistOf("test-auth"))
		})
	})

	It("returns the plugin's logins", func() {
		logins, err := provider.GetLogins(GinkgoT().Context())
		Expect(err).ToNot(HaveOccurred())
		Expect(logins).To(Equal([]pluginauth.Login{{ID: "test", Label: "Sign in with Test"}}))
	})

	It("passes the start request to the plugin and returns its redirect and keep", func() {
		resp, err := provider.Start(GinkgoT().Context(), pluginauth.StartRequest{
			LoginID: "test", CallbackURL: "http://nd.local/cb", State: "st4te",
		})
		Expect(err).ToNot(HaveOccurred())
		u, err := url.Parse(resp.RedirectURL)
		Expect(err).ToNot(HaveOccurred())
		Expect(u.Query().Get("state")).To(Equal("st4te"))
		Expect(u.Query().Get("redirect_uri")).To(Equal("http://nd.local/cb"))
		Expect(u.Query().Get("login")).To(Equal("test"))
		Expect(resp.Keep).To(Equal("keep:st4te"))
	})

	It("passes the query and keep to the callback and returns the identity", func() {
		id, err := provider.Callback(GinkgoT().Context(), pluginauth.CallbackRequest{
			LoginID: "test",
			Query:   map[string]string{"state": "s", "sub": "iss|42", "username": "jane", "name": "Jane", "email": "j@x.org"},
			Keep:    "keep:s",
		})
		Expect(err).ToNot(HaveOccurred())
		Expect(id).To(Equal(auth.ExternalIdentity{Subject: "iss|42", Username: "jane", Name: "Jane", Email: "j@x.org"}))
	})

	It("returns the plugin's error", func() {
		_, err := provider.Callback(GinkgoT().Context(), pluginauth.CallbackRequest{
			Query: map[string]string{"state": "s"}, Keep: "other",
		})
		Expect(err).To(MatchError(ContainSubstring("keep does not match state")))
	})

	It("reads its logins from the plugin config", func() {
		m, _ := createTestManagerWithPlugins(map[string]map[string]string{
			"test-auth": {"logins": `[{"id":"a","label":"A"},{"id":"b","label":"B"}]`},
		}, "test-auth"+PackageExtension)
		p, ok := m.LoadAuth("test-auth")
		Expect(ok).To(BeTrue())

		logins, err := p.GetLogins(GinkgoT().Context())
		Expect(err).ToNot(HaveOccurred())
		Expect(logins).To(Equal([]pluginauth.Login{{ID: "a", Label: "A"}, {ID: "b", Label: "B"}}))
	})
})

var _ = Describe("AuthPlugin user access", func() {
	usersManifest := &Manifest{Permissions: &Permissions{Users: &UsersPermission{}, Auth: &AuthPermission{}}}

	DescribeTable("lets its logins link and create users only as far as the admin allows",
		func(linkByUsername, createUsers, allUsers, links, creates bool) {
			a := &AuthPlugin{plugin: &plugin{manifest: usersManifest, users: newUserAccess([]string{"u1"}, allUsers),
				linkByUsername: linkByUsername, createUsers: createUsers}}
			Expect(a.Accounts().LinkByUsername).To(Equal(links))
			Expect(a.Accounts().CreateUsers).To(Equal(creates))
			Expect(a.Accounts().FirstUserIsAdmin).To(BeFalse())
		},
		Entry("nothing by default", false, false, true, false, false),
		Entry("linking", true, false, false, true, false),
		Entry("creating, when allowed for all users", false, true, true, false, true),
		Entry("not creating, when allowed for some users", false, true, false, false, false),
	)

	It("allows only the listed users when the plugin is not allowed for all users", func() {
		a := &AuthPlugin{plugin: &plugin{manifest: usersManifest, users: newUserAccess([]string{"u1"}, false)}}
		Expect(a.Accounts().AllowsUser("u1")).To(BeTrue())
		Expect(a.Accounts().AllowsUser("u2")).To(BeFalse())
	})

	It("allows every user when the plugin is allowed for all users", func() {
		a := &AuthPlugin{plugin: &plugin{manifest: usersManifest, users: newUserAccess(nil, true)}}
		Expect(a.Accounts().AllowsUser("anyone")).To(BeTrue())
	})
})
