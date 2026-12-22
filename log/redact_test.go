package log_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"

	"github.com/kr/pretty"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/log/logtest"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

type namedString string

var _ = Describe("Redact", func() {
	It("redacts the Subsonic API password", func() {
		msg := "getLyrics.view?v=1.2.0&c=iSub&u=user_name&p=first%20and%20other%20words&title=Title"
		Expect(log.Redact(msg)).To(Equal("getLyrics.view?v=1.2.0&c=iSub&u=user_name&p=[REDACTED]&title=Title"))
	})

	It("redacts a whole JWT in api_key, not just up to its first dot", func() {
		msg := "/jellyfin/Audio/abc/universal?static=true&api_key=eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJhZG1pbiJ9.c2ln-X_1&other=1"
		Expect(log.Redact(msg)).To(Equal("/jellyfin/Audio/abc/universal?static=true&api_key=[REDACTED]&other=1"))
	})

	DescribeTable("redacts every api_key spelling the Jellyfin API accepts",
		func(param string) {
			msg := "/jellyfin/Audio/abc/File?" + param + "=SECRET&other=1"
			Expect(log.Redact(msg)).To(Equal("/jellyfin/Audio/abc/File?" + param + "=[REDACTED]&other=1"))
		},
		Entry("api_key", "api_key"),
		Entry("apikey", "apikey"),
		Entry("ApiKey", "ApiKey"),
		Entry("APIKEY", "APIKEY"),
	)

	It("redacts sensitive request headers in a logged header blob", func() {
		h := http.Header{
			"Authorization":        {`MediaBrowser Client="Finamp", Token="jwt-secret"`},
			"X-Emby-Token":         {"emby-secret"},
			"X-Mediabrowser-Token": {"mb-secret"},
			"X-Nd-Authorization":   {"Bearer nd-secret"},
			"Cookie":               {`prefs=["a"]; nd_login_handoff=cookie-secret`, "other=second-secret"},
			"User-Agent":           {"Finamp/1.0"},
		}
		blob, err := json.Marshal(h)
		Expect(err).ToNot(HaveOccurred())
		got := log.Redact(string(blob))
		Expect(got).ToNot(ContainSubstring("secret"))
		Expect(got).To(ContainSubstring(`"User-Agent":["Finamp/1.0"]`))
	})

	DescribeTable("redacts a sensitive header whose value also matches another pattern",
		func(name, value string) {
			blob, err := json.Marshal(http.Header{name: {value}, "X-Other": {"kept"}})
			Expect(err).ToNot(HaveOccurred())
			Expect(log.Redact(string(blob))).To(Equal(`{"` + name + `":["[REDACTED]"],"X-Other":["kept"]}`))
		},
		Entry("authorization code", "Cookie", "nd_login_handoff=secret; returnTo=/callback?code=abc"),
		Entry("Subsonic query param", "Cookie", "nd_login_handoff=secret; s=abc"),
		Entry("config key", "Authorization", "Bearer secret ApiKey:"),
		Entry("Jellyfin credentials", "X-Emby-Authorization", `MediaBrowser Token="secret", Path="/?code=abc"`),
	)

	It("redacts an authorization code up to the end of the parameter", func() {
		msg := "GET http://h/auth/plugin/oidc/dex/callback?state=xyz&code=a.b-c&iss=x then ?code=d.e-f more"
		Expect(log.Redact(msg)).To(Equal(
			"GET http://h/auth/plugin/oidc/dex/callback?state=xyz&code=[REDACTED]&iss=x then ?code=[REDACTED] more"))
	})

	It("redacts the credentials in the web UI config logged as JSON", func() {
		config := `{"session":{"subsonicSalt":"a1b2c3","subsonicToken":"0123abcd","token":"abc.def.g-_","username":"jane"}}`
		Expect(log.Redact(config)).To(Equal(
			`{"session":{"subsonicSalt":"[REDACTED]","subsonicToken":"[REDACTED]","token":"[REDACTED]","username":"jane"}}`))
	})

	// https://github.com/navidrome/navidrome/discussions/6232
	DescribeTable("redacts config keys in the startup Configuration dump",
		func(line, expected string) {
			Expect(log.Redact(line)).To(Equal(expected))
		},
		Entry("unpadded ApiKey", `ApiKey:"0123456789abcdef0123456789abcdef"`, `ApiKey:"[REDACTED]"`),
		Entry("unpadded Secret", `Secret:"fedcba9876543210fedcba9876543210"`, `Secret:"[REDACTED]"`),
		Entry("padded ApiKey", `        ApiKey:                  "0123456789abcdef0123456789abcdef",`,
			`        ApiKey:                  "[REDACTED]",`),
		Entry("padded Secret", `        Secret:                  "fedcba9876543210fedcba9876543210",`,
			`        Secret:                  "[REDACTED]",`),
		Entry("unpadded Prometheus Password", `Password:"p@ss w0rd!"`, `Password:"[REDACTED]"`),
		Entry("padded Prometheus Password", `        Password:    "p@ss w0rd!",`, `        Password:    "[REDACTED]",`),
		Entry("Prometheus Password with escaped quotes", `        Password:    "a\"b\\\"c",`,
			`        Password:    "[REDACTED]",`),
	)

	It("redacts secrets in a pretty-printed config struct", func() {
		// Mirrors conf.lastfmOptions and conf.prometheusOptions (conf imports log, so it can't be
		// used here). pretty only breaks a struct into padded lines when it is long enough, so
		// keep all the fields.
		type lastfmOptions struct {
			Enabled                 bool
			ApiKey                  string
			Secret                  string
			Language                string
			ScrobbleFirstArtistOnly bool
			Languages               []string
		}
		type prometheusOptions struct {
			Enabled     bool
			MetricsPath string
			Password    string
		}
		type configOptions struct {
			Address    string
			LastFM     lastfmOptions
			Prometheus prometheusOptions
		}
		cfg := configOptions{
			Address: "0.0.0.0",
			LastFM: lastfmOptions{
				Enabled:   true,
				ApiKey:    "0123456789abcdef0123456789abcdef",
				Secret:    "fedcba9876543210fedcba9876543210",
				Language:  "en",
				Languages: []string{"en"},
			},
			Prometheus: prometheusOptions{
				Enabled:     true,
				MetricsPath: "/metrics",
				Password:    `prom"pass-tail`,
			},
		}
		dump := pretty.Sprintf("Configuration: %# v", cfg)
		Expect(dump).To(MatchRegexp(`ApiKey:\s{2,}"`), "the dump must use the padded layout")

		got := log.Redact(dump)
		Expect(got).ToNot(ContainSubstring(cfg.LastFM.ApiKey))
		Expect(got).ToNot(ContainSubstring(cfg.LastFM.Secret))
		Expect(got).ToNot(ContainSubstring("pass-tail"))
		Expect(got).To(ContainSubstring(`"en"`))
	})

	DescribeTable("redacts every other kind of credential",
		func(msg, expected string) {
			Expect(log.Redact(msg)).To(Equal(expected))
		},
		Entry("PasswordEncryptionKey", `PasswordEncryptionKey: "a b-c"`, `PasswordEncryptionKey: "[REDACTED]"`),
		Entry("ExtAuth.UserHeader", `UserHeader: "Remote-User"`, `UserHeader: "[REDACTED]"`),
		Entry("ExtAuth.TrustedSources", `TrustedSources: "10.0.0.0/8"`, `TrustedSources: "[REDACTED]"`),
		Entry("Prometheus.MetricsPath", `MetricsPath: "/secret-path"`, `MetricsPath: "[REDACTED]"`),
		Entry("DevAutoCreateAdminPassword", `DevAutoCreateAdminPassword: "a b"`, `DevAutoCreateAdminPassword: "[REDACTED]"`),
		Entry("DevAutoLoginUsername", `DevAutoLoginUsername: "jane doe"`, `DevAutoLoginUsername: "[REDACTED]"`),
		Entry("web UI config logged as a map", "map[subsonicSalt:a1b2c3 subsonicToken:0123abcd token:abc.def.g-_ username:jane]",
			"map[subsonicSalt:[REDACTED] subsonicToken:[REDACTED] token:[REDACTED] username:jane]"),
		Entry("Subsonic token and salt", "/rest/ping?u=jane&t=0123abcd&s=a1-b2&v=1.16", "/rest/ping?u=jane&t=[REDACTED]&s=[REDACTED]&v=1.16"),
		Entry("Subsonic JWT", "/rest/ping?u=jane&jwt=abc.def.g-_&v=1.16", "/rest/ping?u=jane&jwt=[REDACTED]&v=1.16"),
	)
})

var _ = Describe("Redacting log entries", func() {
	var ctx context.Context
	var entries *logtest.Entries

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		entries = logtest.Capture(slog.LevelInfo)
		log.SetRedacting(true)
		DeferCleanup(log.SetRedacting, false)
	})

	logged := func(ctx context.Context, value any) any {
		slog.InfoContext(ctx, "msg", "key", value)
		return entries.Last().Attrs["key"]
	}

	DescribeTable("redacts credentials in any type of value",
		func(value any, expected string) {
			Expect(logged(ctx, value)).To(Equal(expected))
		},
		Entry("string", "/x?jwt=abc", "/x?jwt=[REDACTED]"),
		Entry("named string", namedString("/x?jwt=abc"), "/x?jwt=[REDACTED]"),
		Entry("bytes", []byte("/x?jwt=abc"), "/x?jwt=[REDACTED]"),
		Entry("error", errors.New("GET /x?jwt=abc"), "GET /x?jwt=[REDACTED]"),
		Entry("map", map[string]string{"url": "/x?jwt=abc"}, "map[url:/x?jwt=[REDACTED]"),
		Entry("list", []string{"/x?jwt=abc&v=1", "/y"}, "[`/x?jwt=[REDACTED]&v=1`,`/y`]"),
		Entry("struct", struct{ URL string }{"/x?jwt=abc&v=1"}, "{URL:/x?jwt=[REDACTED]&v=1}"),
	)

	It("redacts the message, the context's attributes, groups and slog.With attributes", func() {
		ctx = log.NewContext(ctx, "fromCtx", "/a?jwt=abc")
		slog.With("with", "/b?jwt=abc").InfoContext(ctx, "GET /c?jwt=abc", slog.Group("group", "url", "/d?jwt=abc"))

		Expect(entries.Last().Message).To(Equal("GET /c?jwt=[REDACTED]"))
		Expect(entries.Last().Attrs).To(HaveKeyWithValue("fromCtx", "/a?jwt=[REDACTED]"))
		Expect(entries.Last().Attrs).To(HaveKeyWithValue("with", "/b?jwt=[REDACTED]"))
		Expect(entries.Last().Attrs).To(HaveKeyWithValue("group", []slog.Attr{slog.String("url", "/d?jwt=[REDACTED]")}))
	})

	It("logs everything when redacting is off", func() {
		log.SetRedacting(false)
		slog.InfoContext(log.WithSecrets(ctx, "s3cr3t-value"), "GET /x?jwt=abc", "key", "s3cr3t-value")
		Expect(entries.Last().Message).To(Equal("GET /x?jwt=abc"))
		Expect(entries.Last().Attrs).To(HaveKeyWithValue("key", "s3cr3t-value"))
	})

	Describe("WithSecrets", func() {
		BeforeEach(func() {
			ctx = log.WithSecrets(ctx, "s3cr3t-value")
			ctx = log.WithSecrets(ctx, "", "other-secret", "12345678")
		})

		It("hides the secrets in the message", func() {
			slog.InfoContext(ctx, "value s3cr3t-value in message")
			Expect(entries.Last().Message).To(Equal("value [REDACTED] in message"))
		})

		DescribeTable("hides the secrets in any type of value",
			func(value any, expected any) {
				Expect(logged(ctx, value)).To(Equal(expected))
			},
			Entry("string", "has s3cr3t-value", "has [REDACTED]"),
			Entry("named string", namedString("named other-secret"), "named [REDACTED]"),
			Entry("map", map[string]any{"p0": "s3cr3t-value", "p1": "plain"}, "map[p0:[REDACTED] p1:plain]"),
			Entry("error", errors.New("failed with other-secret"), "failed with [REDACTED]"),
			Entry("slice", []any{"s3cr3t-value", 1}, "[[REDACTED] 1]"),
			Entry("struct", struct{ A string }{"s3cr3t-value"}, "{A:[REDACTED]}"),
			Entry("bytes", []byte("has s3cr3t-value"), "has [REDACTED]"),
			Entry("number", 12345678, "[REDACTED]"),
			Entry("other number", 42, int64(42)),
			Entry("clean string", "untouched", "untouched"),
			// A value receiver panics on a nil pointer without triggering a Windows access violation.
			Entry("nil error pointer", (*url.EscapeError)(nil), "<nil>"),
		)

		It("hides a longer secret before one that it contains", func() {
			slog.InfoContext(log.WithSecrets(ctx, "abcdefgh", "abcdefghijkl"), "abcdefghijkl")
			Expect(entries.Last().Message).To(Equal("[REDACTED]"))
		})

		It("ignores short secrets", func() {
			slog.InfoContext(log.WithSecrets(ctx, "abc"), "abc in UPDATE ... abc")
			Expect(entries.Last().Message).To(Equal("abc in UPDATE ... abc"))
		})
	})
})
