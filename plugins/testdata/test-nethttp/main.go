// Test plugin for the Go PDK's net/http transport. It lives apart from test-streams because net/http more than
// doubles the module size, and so its compile time.
package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/nethttp"
	"github.com/navidrome/navidrome/plugins/pdk/go/pdk"
)

func init() {
	http.DefaultTransport = nethttp.Transport{}
}

type input struct {
	Method     string      `json:"method"`
	URL        string      `json:"url"`
	To         string      `json:"to"`
	Header     http.Header `json:"header"`
	Body       string      `json:"body"`
	Opaque     bool        `json:"opaque"`
	TimeoutMs  int         `json:"timeoutMs"`
	DeadlineMs int         `json:"deadlineMs"`
}

type output struct {
	Status        string      `json:"status"`
	StatusCode    int         `json:"statusCode"`
	Header        http.Header `json:"header"`
	Body          string      `json:"body"`
	ContentLength int64       `json:"contentLength"`
	Error         string      `json:"error"`
	Deadline      bool        `json:"deadline"`
}

func run(fn func(in input) output) int32 {
	var in input
	if err := pdk.InputJSON(&in); err != nil {
		pdk.SetError(err)
		return 1
	}
	if err := pdk.OutputJSON(fn(in)); err != nil {
		pdk.SetError(err)
		return 1
	}
	return 0
}

func client(in input) *http.Client {
	return &http.Client{Transport: nethttp.Transport{}, Timeout: time.Duration(in.TimeoutMs) * time.Millisecond}
}

func requestCtx(in input) (context.Context, context.CancelFunc) {
	if in.DeadlineMs > 0 {
		return context.WithTimeout(context.Background(), time.Duration(in.DeadlineMs)*time.Millisecond)
	}
	return context.WithCancel(context.Background())
}

func result(resp *http.Response, err error) output {
	if err != nil {
		return output{Error: err.Error(), Deadline: errors.Is(err, context.DeadlineExceeded)}
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	out := output{Status: resp.Status, StatusCode: resp.StatusCode, Header: resp.Header, Body: string(data),
		ContentLength: resp.ContentLength}
	if err != nil {
		out.Error = err.Error()
	}
	return out
}

// do sends one request through an http.Client; a body from a strings.Reader can be re-sent on a 307. An Opaque
// body hides its type, so its length is unknown.
//
//go:wasmexport do
func do() int32 {
	return run(func(in input) output {
		ctx, cancel := requestCtx(in)
		defer cancel()
		var body io.Reader
		switch {
		case in.Opaque:
			body = io.MultiReader(strings.NewReader(in.Body))
		case in.Body != "":
			body = strings.NewReader(in.Body)
		}
		req, err := http.NewRequestWithContext(ctx, in.Method, in.URL, body)
		if err != nil {
			return output{Error: err.Error()}
		}
		for k, v := range in.Header {
			req.Header[k] = v
		}
		return result(client(in).Do(req))
	})
}

// post_json uses http.Post, so the request goes through http.DefaultTransport.
//
//go:wasmexport post_json
func postJSON() int32 {
	return run(func(in input) output {
		return result(http.Post(in.URL, "application/json", bytes.NewReader([]byte(in.Body))))
	})
}

// relay sends the body of a GET from URL as the body of a POST to To.
//
//go:wasmexport relay
func relay() int32 {
	return run(func(in input) output {
		ctx, cancel := requestCtx(in)
		defer cancel()
		c := client(in)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, in.URL, nil)
		if err != nil {
			return output{Error: err.Error()}
		}
		src, err := c.Do(req)
		if err != nil {
			return result(nil, err)
		}
		post, err := http.NewRequestWithContext(ctx, http.MethodPost, in.To, src.Body)
		if err != nil {
			return output{Error: err.Error()}
		}
		post.ContentLength = src.ContentLength
		return result(c.Do(post))
	})
}

// relay_raw does what relay does with host.HTTPExecute.
//
//go:wasmexport relay_raw
func relayRaw() int32 {
	return run(func(in input) output {
		src, err := host.HTTPExecute(host.HTTPStreamRequest{Method: http.MethodGet, URL: in.URL})
		if err != nil {
			return result(nil, err)
		}
		header := http.Header{}
		if cl := http.Header(src.Headers).Get("Content-Length"); cl != "" {
			header.Set("Content-Length", cl)
		}
		resp, err := host.HTTPExecute(host.HTTPStreamRequest{Method: http.MethodPost, URL: in.To, Headers: header,
			Body: src.Body})
		if err != nil {
			return result(nil, err)
		}
		return result(&http.Response{StatusCode: int(resp.StatusCode), Header: resp.Headers, Body: resp.Body}, nil)
	})
}

func main() {}
