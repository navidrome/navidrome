package log

import (
	"errors"
	"maps"
	"net/url"
	"testing"

	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
)

var h = &Hook{}

type levelsTest struct {
	name           string
	acceptedLevels []logrus.Level
	expected       []logrus.Level
	description    string
}

func TestLevels(t *testing.T) {
	tests := []levelsTest{
		{
			name:           "undefinedAcceptedLevels",
			acceptedLevels: []logrus.Level{},
			expected:       logrus.AllLevels,
			description:    "All logrus levels expected, but did not receive them",
		},
		{
			name:           "definedAcceptedLevels",
			acceptedLevels: []logrus.Level{logrus.InfoLevel},
			expected:       []logrus.Level{logrus.InfoLevel},
			description:    "Logrus Info level expected, but did not receive that.",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			h.AcceptedLevels = test.acceptedLevels
			levels := h.Levels()
			assert.Equal(t, test.expected, levels, test.description)
		})
	}
}

func TestInvalidRegex(t *testing.T) {
	e := &logrus.Entry{}
	h = &Hook{RedactionList: []string{"\\"}}
	err := h.Fire(e)

	assert.NotNil(t, err)
}

type EntryDataValuesTest struct {
	name          string
	redactionList []string
	logFields     logrus.Fields
	expected      logrus.Fields
	description   string
}

// Test that any occurrence of a redaction pattern
// in the values of the entry's data fields is redacted.
func TestEntryDataValues(t *testing.T) {
	tests := []EntryDataValuesTest{
		{
			name:          "match on key",
			redactionList: []string{"Password"},
			logFields:     logrus.Fields{"Password": "password123!"},
			expected:      logrus.Fields{"Password": "[REDACTED]"},
			description:   "Password value should have been redacted, but was not.",
		},
		{
			name:          "string value",
			redactionList: []string{"William"},
			logFields:     logrus.Fields{"Description": "His name is William"},
			expected:      logrus.Fields{"Description": "His name is [REDACTED]"},
			description:   "William should have been redacted, but was not.",
		},
		{
			name:          "map value",
			redactionList: []string{"William"},
			logFields:     logrus.Fields{"Description": map[string]string{"name": "His name is William"}},
			expected:      logrus.Fields{"Description": "map[name:His name is [REDACTED]]"},
			description:   "William should have been redacted, but was not.",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			logEntry := &logrus.Entry{
				Data: test.logFields,
			}
			h = &Hook{RedactionList: test.redactionList}
			err := h.Fire(logEntry)

			assert.Nil(t, err)
			assert.Equal(t, test.expected, logEntry.Data)
		})
	}
}

// Test that any occurrence of a redaction pattern
// in the entry's Message field is redacted.
func TestEntryMessage(t *testing.T) {
	logEntry := &logrus.Entry{
		Message: "Secret Password: password123!",
	}
	h = &Hook{RedactionList: []string{`(Password: ).*`}}
	err := h.Fire(logEntry)

	assert.Nil(t, err)
	assert.Equal(t, "Secret Password: [REDACTED]", logEntry.Message)
}

type namedString string

func TestFireRedactsNamedStringTypes(t *testing.T) {
	hook := &Hook{RedactionList: []string{"(secret=)[^&]+"}}
	e := &logrus.Entry{Data: logrus.Fields{"code": namedString("not_found"), "url": namedString("/x?secret=abc")}}

	assert.NotPanics(t, func() { _ = hook.Fire(e) })
	assert.Equal(t, "not_found", e.Data["code"])
	assert.Equal(t, "/x?secret=[REDACTED]", e.Data["url"])
}

func TestFireRedactsContextSecrets(t *testing.T) {
	ctx := WithSecrets(t.Context(), "s3cr3t-value")
	ctx = WithSecrets(ctx, "", "other-secret")
	e := &logrus.Entry{
		Context: ctx,
		Message: "value s3cr3t-value in message",
		Data: logrus.Fields{
			"str":   "has s3cr3t-value",
			"named": namedString("named other-secret"),
			"args":  map[string]any{"p0": "s3cr3t-value", "p1": "plain"},
			"error": errors.New("failed with other-secret"),
			"num":   42,
			"clean": namedString("untouched"),
		},
	}

	assert.Nil(t, (&Hook{}).Fire(e))
	assert.Equal(t, "value [REDACTED] in message", e.Message)
	assert.Equal(t, "has [REDACTED]", e.Data["str"])
	assert.Equal(t, "named [REDACTED]", e.Data["named"])
	assert.Equal(t, "map[p0:[REDACTED] p1:plain]", e.Data["args"])
	assert.Equal(t, "failed with [REDACTED]", e.Data["error"])
	assert.Equal(t, 42, e.Data["num"])
	assert.Equal(t, namedString("untouched"), e.Data["clean"])
}

func TestFireRedactsContextSecretsInAnyValueType(t *testing.T) {
	ctx := WithSecrets(t.Context(), "s3cr3t-value")
	// A value receiver panics on a nil pointer without triggering a Windows access violation.
	var nilErr *url.EscapeError
	e := &logrus.Entry{
		Context: ctx,
		Data: logrus.Fields{
			"slice":  []any{"s3cr3t-value", 1},
			"struct": struct{ A string }{"s3cr3t-value"},
			"bytes":  []byte("has s3cr3t-value"),
			"nilErr": nilErr,
		},
	}

	assert.NotPanics(t, func() { _ = (&Hook{}).Fire(e) })
	assert.Equal(t, "[[REDACTED] 1]", e.Data["slice"])
	assert.Equal(t, "{[REDACTED]}", e.Data["struct"])
	assert.Equal(t, "has [REDACTED]", e.Data["bytes"])
	assert.Equal(t, nilErr, e.Data["nilErr"])
}

func TestFireWithoutContextSecretsLeavesEntryUnchanged(t *testing.T) {
	args := map[string]any{"p0": "value"}
	e := &logrus.Entry{Context: t.Context(), Message: "value", Data: logrus.Fields{"str": "value", "args": args}}

	assert.Nil(t, (&Hook{}).Fire(e))
	assert.Equal(t, "value", e.Message)
	assert.Equal(t, logrus.Fields{"str": "value", "args": args}, e.Data)
}

func TestFireRedactsLongerSecretsFirst(t *testing.T) {
	ctx := WithSecrets(t.Context(), "abcdefgh", "abcdefghijkl")
	e := &logrus.Entry{Context: ctx, Message: "abcdefghijkl"}

	assert.Nil(t, (&Hook{}).Fire(e))
	assert.Equal(t, "[REDACTED]", e.Message)
}

func TestFireIgnoresShortSecrets(t *testing.T) {
	ctx := WithSecrets(t.Context(), "abc")
	e := &logrus.Entry{Context: ctx, Message: "abc in UPDATE ... abc"}

	assert.Nil(t, (&Hook{}).Fire(e))
	assert.Equal(t, "abc in UPDATE ... abc", e.Message)
}

func BenchmarkFire(b *testing.B) {
	loginFields := logrus.Fields{
		"requestId": "host/x7Kp2mQ9aB-000042", "auth": "subsonic", "username": "johndoe",
		"remoteAddr": "192.168.1.50:51234", "error": "data not found",
	}
	benchmarks := []struct {
		name    string
		secrets []string
		message string
		data    logrus.Fields
	}{
		{
			name:    "invalid login",
			message: "API: Invalid login",
			data:    loginFields,
		},
		{
			name:    "request with credentials",
			message: "HTTP: GET http://music.example.com/rest/ping.view?u=johndoe&t=26719a1196d2a940705a59634eb18eab&s=c19b2d&v=1.16.1&c=app&f=json",
			data: logrus.Fields{
				"requestId": "host/x7Kp2mQ9aB-000042", "remoteAddr": "192.168.1.50:51234", "elapsedTime": "1.2ms",
				"httpStatus": 200, "responseSize": 173, "userAgent": "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36",
			},
		},
		{
			name:    "map field",
			message: "SQL: `SELECT * FROM user WHERE user_name = {:p0} LIMIT 1`",
			data: logrus.Fields{
				"requestId": "host/x7Kp2mQ9aB-000042", "args": map[string]any{"p0": "johndoe", "p1": 1},
				"rowsAffected": int64(1), "elapsedTime": "120µs",
			},
		},
		{
			name:    "context secrets",
			secrets: []string{"s3cr3t-value"},
			message: "API: Invalid login",
			data:    loginFields,
		},
	}
	for _, bm := range benchmarks {
		b.Run(bm.name, func(b *testing.B) {
			e := &logrus.Entry{Context: WithSecrets(b.Context(), bm.secrets...), Data: logrus.Fields{}}
			b.ReportAllocs()
			for b.Loop() {
				// Fire changes the entry in place, so restore it for each iteration.
				e.Message = bm.message
				maps.Copy(e.Data, bm.data)
				_ = redacted.Fire(e)
			}
		})
	}
}
