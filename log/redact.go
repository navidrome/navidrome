package log

import (
	"log/slog"
	"regexp"
	"strings"
	"sync"

	"github.com/navidrome/navidrome/utils/slice"
)

const redactedMark = "[REDACTED]"

// redaction is a pattern whose match is replaced by its first group, the mark and its second group.
type redaction struct {
	// needs is a text that every match contains. Looking for it first avoids most regexp runs.
	needs   string
	pattern string
}

// redactions must all match only text with a ':' or a '=', which Redact checks first.
var redactions = []redaction{
	// Sensitive request headers, logged as a JSON blob at trace level. Keep this first: the patterns
	// below can remove the closing quote it needs. Values may hold escaped quotes.
	{`":["`, `(?i)("(?:Authorization|X-Emby-Authorization|X-Emby-Token|X-MediaBrowser-Token|X-Nd-Authorization|Cookie)":\[")(?:[^"\\]|\\.|",")*("\])`},

	// Keys from the config
	{`ApiKey:`, `(ApiKey:[\s]*")[\w]*`},
	{`Secret:`, `(Secret:[\s]*")[\w]*`},
	{`PasswordEncryptionKey:`, `(PasswordEncryptionKey:[\s]*")[^"]*`},
	{`UserHeader:`, `(UserHeader:[\s]*")[^"]*`},
	{`TrustedSources:`, `(TrustedSources:[\s]*")[^"]*`},
	{`MetricsPath:`, `(MetricsPath:[\s]*")[^"]*`},
	{`DevAutoCreateAdminPassword:`, `(DevAutoCreateAdminPassword:[\s]*")[^"]*`},
	{`DevAutoLoginUsername:`, `(DevAutoLoginUsername:[\s]*")[^"]*`},
	// Prometheus.Password. Any character is allowed, so skip escaped quotes in the value
	{`Password:`, `(Password:[\s]*")(?:[^"\\]|\\.)*`},

	// UI appConfig
	{`subsonicToken:`, `(subsonicToken:)[\w]+(\s)`},
	{`subsonicSalt:`, `(subsonicSalt:)[\w]+(\s)`},
	{`token:`, `(token:)[^\s]+`},
	{`":"`, `("(?:subsonicToken|subsonicSalt|token)":")[^"]*`}, // the same keys, logged as JSON

	// Subsonic query params
	{`t=`, `([^\w]t=)[\w]+`},
	{`s=`, `([^\w]s=)[^&]+`},
	{`p=`, `([^\w]p=)[^&]+`},
	{`jwt=`, `([^\w]jwt=)[^&]+`},

	// Authorization codes of plugin logins, and Quick Connect codes
	{`code=`, `([?&]code=)[^&\s]+`},

	// External services query params. Values can be JWTs (dots, dashes), so match everything up
	// to the next query separator or whitespace, not just word chars. A [\w]+ class would stop
	// at a JWT's first '.' and leak its payload and signature. Case-insensitive with an
	// optional underscore: the API accepts api_key, apikey and ApiKey alike.
	// Listed twice because needs is case-sensitive.
	{`y=`, `(?i)([^\w]api_?key=)[^&\s]+`},
	{`Y=`, `(?i)([^\w]api_?key=)[^&\s]+`},
}

var redactionRegexps = sync.OnceValue(func() []*regexp.Regexp {
	return slice.Map(redactions, func(r redaction) *regexp.Regexp { return regexp.MustCompile(r.pattern) })
})

// Redact hides the credentials found in msg, even when redacting is disabled.
func Redact(msg string) string {
	if !strings.ContainsAny(msg, ":=") {
		return msg
	}
	for i, re := range redactionRegexps() {
		// ReplaceAllString copies the string even without a match.
		if strings.Contains(msg, redactions[i].needs) && re.MatchString(msg) {
			msg = re.ReplaceAllString(msg, "$1"+redactedMark+"$2")
		}
	}
	return msg
}

// cleaner turns attribute values into their log text, without credentials.
type cleaner struct {
	redact  bool
	secrets []string
}

func (c cleaner) text(s string) string {
	if !c.redact {
		return s
	}
	for _, secret := range c.secrets {
		s = strings.ReplaceAll(s, secret, redactedMark)
	}
	return Redact(s)
}

func (c cleaner) attr(a slog.Attr) slog.Attr {
	v := a.Value.Resolve()
	switch v.Kind() {
	case slog.KindString:
		v = slog.StringValue(c.text(v.String()))
	case slog.KindDuration:
		v = slog.StringValue(ShortDur(v.Duration()))
	case slog.KindAny:
		v = slog.StringValue(c.text(formatAny(v.Any())))
	case slog.KindGroup:
		v = slog.GroupValue(slice.Map(v.Group(), c.attr)...)
	default:
		// A number can also be a secret.
		if len(c.secrets) > 0 {
			if s := v.String(); c.text(s) != s {
				v = slog.StringValue(c.text(s))
			}
		}
	}
	return slog.Attr{Key: a.Key, Value: v}
}
