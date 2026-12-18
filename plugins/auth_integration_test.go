package plugins_test

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/core/auth"
	"github.com/navidrome/navidrome/core/pluginauth"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/persistence"
	"github.com/navidrome/navidrome/plugins"
	"github.com/navidrome/navidrome/server"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var appConfigRe = regexp.MustCompile(`window.__APP_CONFIG__=(.*);</script>`)

// browser drives a server like a browser that does not follow redirects, keeping its cookies.
type browser struct {
	handler http.Handler
	jar     *cookiejar.Jar
	header  http.Header
}

func (b *browser) get(rawURL string) *http.Response {
	GinkgoHelper()
	u, err := url.Parse(rawURL)
	Expect(err).ToNot(HaveOccurred())
	if u.Host == "" {
		u = (&url.URL{Scheme: "http", Host: "nd.local"}).ResolveReference(u)
	}
	req := httptest.NewRequestWithContext(GinkgoT().Context(), http.MethodGet, u.String(), nil)
	maps.Copy(req.Header, b.header)
	for _, c := range b.jar.Cookies(u) {
		req.AddCookie(c)
	}
	w := httptest.NewRecorder()
	b.handler.ServeHTTP(w, req)
	resp := w.Result()
	b.jar.SetCookies(u, resp.Cookies())
	return resp
}

func (b *browser) appConfig() map[string]any {
	GinkgoHelper()
	resp := b.get("/app/")
	defer resp.Body.Close()
	Expect(resp.StatusCode).To(Equal(http.StatusOK))
	return parseAppConfig(readBody(resp))
}

func readBody(resp *http.Response) string {
	GinkgoHelper()
	body, err := io.ReadAll(resp.Body)
	Expect(err).ToNot(HaveOccurred())
	return string(body)
}

func parseAppConfig(body string) map[string]any {
	GinkgoHelper()
	m := appConfigRe.FindStringSubmatch(body)
	Expect(m).ToNot(BeNil(), body)
	raw, err := strconv.Unquote(m[1])
	Expect(err).ToNot(HaveOccurred())
	config := map[string]any{}
	Expect(json.Unmarshal([]byte(raw), &config)).To(Succeed())
	return config
}

func cookieNamed(resp *http.Response, name string) *http.Cookie {
	for _, c := range resp.Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

var _ = Describe("Plugin login over HTTP", func() {
	var ds model.DataStore
	var b *browser
	var manager *plugins.Manager

	start := func(pluginConfig map[string]string) {
		GinkgoHelper()
		manager, _ = plugins.CreateTestManagerWithPlugins(
			map[string]map[string]string{"test-auth": pluginConfig}, "test-auth"+plugins.PackageExtension)
		Expect(manager.UpdatePluginAuth(GinkgoT().Context(), "test-auth", false, true)).To(Succeed())
		ds = persistence.New(db.Db())
		Expect(ds.User().Put(GinkgoT().Context(), &model.User{UserName: "admin", IsAdmin: true, NewPassword: "pw"})).To(Succeed())
		logins := pluginauth.New(ds, manager)
		srv := server.New(ds, nil, nil, logins)
		srv.MountRouter("WebUI", consts.URLPathUI, server.Index(ds, os.DirFS("tests/fixtures"), logins))
		jar, err := cookiejar.New(nil)
		Expect(err).ToNot(HaveOccurred())
		b = &browser{handler: srv, jar: jar, header: http.Header{}}
	}

	// login clicks the plugin's button and returns the identity provider URL the browser is sent to.
	login := func() *url.URL {
		GinkgoHelper()
		buttons := b.appConfig()["pluginLogins"].([]any)
		Expect(buttons).To(HaveLen(1))
		resp := b.get(buttons[0].(map[string]any)["url"].(string))
		Expect(resp.StatusCode).To(Equal(http.StatusFound))
		idp, err := url.Parse(resp.Header.Get("Location"))
		Expect(err).ToNot(HaveOccurred())
		return idp
	}

	// callback plays the identity provider sending the browser back with the given identity.
	callback := func(idp *url.URL, sub, username string) *http.Response {
		GinkgoHelper()
		q := url.Values{"state": {idp.Query().Get("state")}, "sub": {sub}, "username": {username}, "code": {"abc"}}
		resp := b.get(idp.Query().Get("redirect_uri") + "?" + q.Encode())
		Expect(resp.StatusCode).To(Equal(http.StatusFound))
		Expect(resp.Header.Get("Location")).To(Equal(path.Join(conf.Server().BasePath, consts.URLPathUI) + "/"))
		return resp
	}

	It("logs a new user in through the plugin and hands the session to the web UI once", func() {
		start(nil)
		config := b.appConfig()
		Expect(config).ToNot(HaveKey("session"))
		Expect(config["pluginLogins"]).To(Equal([]any{
			map[string]any{"label": "Sign in with Test", "url": "http://nd.local/auth/plugin/test-auth/test/login"},
		}))

		idp := login()
		Expect(idp.Host).To(Equal("idp.example.com"))
		Expect(idp.Query().Get("redirect_uri")).To(Equal("http://nd.local/auth/plugin/test-auth/test/callback"))

		callback(idp, "iss|42", "jane")

		config = b.appConfig()
		Expect(config).ToNot(HaveKey("loginError"))
		Expect(config).ToNot(HaveKey("auth"))
		Expect(config["pluginLogins"]).To(HaveLen(1), "the login page after a logout needs the buttons")
		Expect(config["session"]).To(HaveKeyWithValue("username", "jane"))
		Expect(config["session"]).To(HaveKeyWithValue("isAdmin", false))
		claims, err := auth.Validate(config["session"].(map[string]any)["token"].(string))
		Expect(err).ToNot(HaveOccurred())
		Expect(claims.Subject).To(Equal("jane"))

		user, err := ds.User().FindByUsername(GinkgoT().Context(), "jane")
		Expect(err).ToNot(HaveOccurred())
		Expect(user.IsAdmin).To(BeFalse())
		Expect(user.LastLoginAt).ToNot(BeNil())

		Expect(b.appConfig()).ToNot(HaveKey("session"))
	})

	It("links to the existing user with the same username only when the admin allows it", func() {
		start(nil)
		callback(login(), "iss|1", "admin")
		Expect(b.appConfig()).To(HaveKeyWithValue("loginError", pluginauth.ErrorKeyNotAllowed))

		Expect(manager.UpdatePluginAuth(GinkgoT().Context(), "test-auth", true, false)).To(Succeed())
		callback(login(), "iss|1", "admin")
		Expect(b.appConfig()["session"]).To(HaveKeyWithValue("username", "admin"))
	})

	It("clears the handoff cookie when the web UI takes the session", func() {
		start(nil)
		idp := login()
		callback(idp, "iss|42", "jane")
		resp := b.get("/app/")
		Expect(cookieNamed(resp, "nd_login_handoff").MaxAge).To(BeNumerically("<", 0))
	})

	It("does not offer plugin logins to a user logged in by the reverse proxy", func() {
		conf.Update(func(c *conf.Options) {
			c.ExtAuth.TrustedSources = "192.0.2.0/24"
			c.ExtAuth.UserHeader = "Remote-User"
		})
		start(nil)
		b.header.Set("Remote-User", "proxied")
		config := b.appConfig()
		Expect(config["auth"]).To(HaveKeyWithValue("username", "proxied"))
		Expect(config).ToNot(HaveKey("pluginLogins"))
	})

	It("logs a returning subject into the same user, whatever username the provider sends now", func() {
		start(nil)
		idp := login()
		callback(idp, "iss|42", "jane")
		first := b.appConfig()["session"].(map[string]any)["id"]

		idp = login()
		callback(idp, "iss|42", "jane-renamed")
		Expect(b.appConfig()["session"]).To(HaveKeyWithValue("id", first))
	})

	It("sets login cookies that only their routes read, and that scripts cannot", func() {
		start(nil)
		resp := b.get("/auth/plugin/test-auth/test/login")
		c := cookieNamed(resp, "nd_plugin_login")
		Expect(c).ToNot(BeNil())
		Expect(c.Path).To(Equal("/auth/plugin/"))
		Expect(c.MaxAge).To(Equal(600))
		Expect(c.HttpOnly).To(BeTrue())
		Expect(c.SameSite).To(Equal(http.SameSiteLaxMode))
		Expect(c.Secure).To(BeFalse())

		idp, _ := url.Parse(resp.Header.Get("Location"))
		resp = callback(idp, "iss|42", "jane")
		Expect(cookieNamed(resp, "nd_plugin_login").MaxAge).To(BeNumerically("<", 0))
		h := cookieNamed(resp, "nd_login_handoff")
		Expect(h.Path).To(Equal("/app"))
		Expect(h.MaxAge).To(Equal(60))
		Expect(h.HttpOnly).To(BeTrue())
		Expect(h.SameSite).To(Equal(http.SameSiteLaxMode))
	})

	It("marks login cookies Secure when the request came over HTTPS", func() {
		start(nil)
		b.header.Set("X-Forwarded-Proto", "https")
		resp := b.get("/auth/plugin/test-auth/test/login")
		Expect(cookieNamed(resp, "nd_plugin_login").Secure).To(BeTrue())
	})

	It("puts the base path in the button, the callback URL and the cookie paths", func() {
		conf.Update(func(c *conf.Options) { c.BasePath = "/music" })
		start(nil)
		resp := b.get("/music/app/")
		Expect(parseAppConfig(readBody(resp))["pluginLogins"]).To(ContainElement(HaveKeyWithValue("url", "http://nd.local/music/auth/plugin/test-auth/test/login")))

		resp = b.get("/music/auth/plugin/test-auth/test/login")
		Expect(cookieNamed(resp, "nd_plugin_login").Path).To(Equal("/music/auth/plugin/"))
		idp, _ := url.Parse(resp.Header.Get("Location"))
		Expect(idp.Query().Get("redirect_uri")).To(Equal("http://nd.local/music/auth/plugin/test-auth/test/callback"))

		resp = callback(idp, "s", "jane")
		Expect(resp.Header.Get("Location")).To(Equal("/music/app/"))
		Expect(cookieNamed(resp, "nd_login_handoff").Path).To(Equal("/music/app"))
		Expect(parseAppConfig(readBody(b.get("/music/app/")))["session"]).To(HaveKeyWithValue("username", "jane"))
	})

	It("completes a login started on an address other than BaseURL", func() {
		conf.Update(func(c *conf.Options) {
			c.BaseScheme = "https"
			c.BaseHost = "music.example.com"
		})
		start(nil)
		idp := login()
		callback(idp, "iss|42", "jane")

		config := parseAppConfig(readBody(b.get("https://music.example.com/app/")))
		Expect(config).ToNot(HaveKey("loginError"))
		Expect(config["session"]).To(HaveKeyWithValue("username", "jane"))
	})

	It("rate limits the plugin routes together with the password login", func() {
		conf.Update(func(c *conf.Options) { c.AuthRequestLimit = 2 })
		start(nil)
		req := httptest.NewRequestWithContext(GinkgoT().Context(), http.MethodPost, "/auth/login",
			strings.NewReader(`{"username":"nobody","password":"wrong"}`))
		w := httptest.NewRecorder()
		b.handler.ServeHTTP(w, req)
		Expect(w.Code).To(Equal(http.StatusUnauthorized))

		Expect(b.get("/auth/plugin/test-auth/test/login").StatusCode).To(Equal(http.StatusFound))
		Expect(b.get("/auth/plugin/test-auth/test/login").StatusCode).To(Equal(http.StatusTooManyRequests))
	})

	Describe("refused logins", func() {
		expectLoginError := func(key string) {
			GinkgoHelper()
			config := b.appConfig()
			Expect(config).ToNot(HaveKey("session"))
			Expect(config).To(HaveKeyWithValue("loginError", key))
			Expect(config).To(HaveKey("pluginLogins"))
		}

		It("returns 404 for an unknown login or plugin", func() {
			start(nil)
			Expect(b.get("/auth/plugin/test-auth/nope/login").StatusCode).To(Equal(http.StatusNotFound))
			Expect(b.get("/auth/plugin/nope/test/login").StatusCode).To(Equal(http.StatusNotFound))
		})

		It("refuses a callback with the wrong state", func() {
			start(map[string]string{"ignore_keep": "true"}) // so only Navidrome's own check can refuse it
			idp := login()
			q := idp.Query()
			q.Set("state", q.Get("state")+"x")
			idp.RawQuery = q.Encode()
			callback(idp, "iss|42", "jane")
			expectLoginError(pluginauth.ErrorKeyFailed)
		})

		It("refuses a callback without the login cookie", func() {
			start(nil)
			idp := login()
			b.jar, _ = cookiejar.New(nil)
			callback(idp, "iss|42", "jane")
			expectLoginError(pluginauth.ErrorKeyFailed)
		})

		It("refuses a replayed callback", func() {
			start(nil)
			idp := login()
			cookieURL, _ := url.Parse("http://nd.local/auth/plugin/")
			loginCookies := b.jar.Cookies(cookieURL)
			callback(idp, "iss|42", "jane")
			Expect(b.appConfig()).To(HaveKey("session"))

			b.jar.SetCookies(cookieURL, loginCookies)
			callback(idp, "iss|42", "jane")
			expectLoginError(pluginauth.ErrorKeyFailed)
		})

		It("never sends the browser to a redirect URL that is not http or https", func() {
			start(map[string]string{"idp_url": "javascript:alert(1)//"})
			resp := b.get("/auth/plugin/test-auth/test/login")
			Expect(resp.StatusCode).To(Equal(http.StatusFound))
			Expect(resp.Header.Get("Location")).To(Equal("/app/"))
			Expect(cookieNamed(resp, "nd_plugin_login")).To(BeNil())
			expectLoginError(pluginauth.ErrorKeyFailed)
		})

		It("reports not_allowed when the admin stops the plugin from creating users, whatever the plugin asks", func() {
			start(map[string]string{"logins": `[{"id":"test","label":"Sign in with Test","createUsers":true}]`})
			Expect(manager.UpdatePluginAuth(GinkgoT().Context(), "test-auth", false, false)).To(Succeed())
			idp := login()
			callback(idp, "iss|42", "jane")
			expectLoginError(pluginauth.ErrorKeyNotAllowed)
			_, err := ds.User().FindByUsername(GinkgoT().Context(), "jane")
			Expect(err).To(MatchError(model.ErrNotFound))
		})

		It("never shows the plugin's error text to the browser", func() {
			start(map[string]string{"callback_error": "secret-idp-detail"})
			idp := login()
			resp := callback(idp, "iss|42", "jane")
			Expect(readBody(resp)).ToNot(ContainSubstring("secret-idp-detail"))

			resp = b.get("/app/")
			body := readBody(resp)
			Expect(body).ToNot(ContainSubstring("secret-idp-detail"))
			Expect(parseAppConfig(body)).To(HaveKeyWithValue("loginError", pluginauth.ErrorKeyFailed))
		})
	})
})
