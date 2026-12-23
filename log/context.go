package log

import (
	"cmp"
	"context"
	"log/slog"
	"slices"
)

type contextKey string

const (
	attrsCtxKey   = contextKey("attrs")
	secretsCtxKey = contextKey("secrets")
)

// NewContext returns a context whose log entries include the given key-value pairs.
func NewContext(ctx context.Context, keyValuePairs ...any) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	added := slog.Group("", keyValuePairs...).Value.Group()
	attrs := make([]slog.Attr, 0, len(added)+len(attrsFrom(ctx)))
	for _, a := range attrsFrom(ctx) {
		if !slices.ContainsFunc(added, func(n slog.Attr) bool { return n.Key == a.Key }) {
			attrs = append(attrs, a)
		}
	}
	return context.WithValue(ctx, attrsCtxKey, append(attrs, added...))
}

func attrsFrom(ctx context.Context) []slog.Attr {
	if ctx == nil {
		return nil
	}
	attrs, _ := ctx.Value(attrsCtxKey).([]slog.Attr)
	return attrs
}

// minSecretLen guards against shorter values matching unrelated log text, or the [REDACTED] marker itself.
const minSecretLen = 8

// WithSecrets returns a context whose log entries have every occurrence of values replaced by
// [REDACTED], when redacting is enabled. Values shorter than minSecretLen are ignored.
func WithSecrets(ctx context.Context, values ...string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	secrets := slices.Clone(secretsFrom(ctx))
	for _, v := range values {
		if len(v) >= minSecretLen {
			secrets = append(secrets, v)
		}
	}
	// Longest first, so a secret containing another is not left partly visible.
	slices.SortStableFunc(secrets, func(a, b string) int { return cmp.Compare(len(b), len(a)) })
	return context.WithValue(ctx, secretsCtxKey, secrets)
}

func secretsFrom(ctx context.Context) []string {
	if ctx == nil {
		return nil
	}
	secrets, _ := ctx.Value(secretsCtxKey).([]string)
	return secrets
}
