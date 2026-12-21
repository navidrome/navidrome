//go:build tinygo

package nethttp

// hostFollowsRedirects is set because TinyGo's http.Client calls the Transport once and never follows redirects.
const hostFollowsRedirects = true
