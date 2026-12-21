// Package nethttp lets plugins use net/http clients. Transport sends each request through Navidrome's HTTP host
// service, with the same host checks as host.HTTPExecute and streamed bodies:
//
//	client := &http.Client{Transport: nethttp.Transport{}}
//	resp, err := client.Get("https://api.example.com/data")
//
// With Go (not TinyGo), SDKs that use http.DefaultClient are covered by replacing the default transport once:
//
//	http.DefaultTransport = nethttp.Transport{}
//
// A ctx deadline or Client.Timeout bounds only the wait for the response headers, and cancelling a ctx cannot
// interrupt a request already waiting on Navidrome. The PDK README lists the TinyGo differences.
package nethttp

import (
	"cmp"
	"context"
	"io"
	"math"
	"net/http"
	"reflect"
	"strconv"
	"sync"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/stream"
)

// Transport is an http.RoundTripper over host.HTTPExecute. The zero value is ready to use.
type Transport struct{}

func (Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	timeoutMs, err := headerTimeout(req.Context())
	if err != nil {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return nil, err
	}
	body, length, err := requestBody(req)
	if err != nil {
		return nil, err
	}
	headers := req.Header.Clone()
	if headers == nil {
		headers = http.Header{}
	}
	// Like net/http, the request decides the length, not a header the caller set.
	headers.Del("Content-Length")
	if length > 0 {
		headers.Set("Content-Length", strconv.FormatInt(length, 10))
	}
	resp, err := host.HTTPExecute(host.HTTPStreamRequest{
		Method:            cmp.Or(req.Method, http.MethodGet),
		URL:               req.URL.String(),
		Headers:           headers,
		NoFollowRedirects: !hostFollowsRedirects,
		Body:              body,
		TimeoutMs:         timeoutMs,
	})
	if err != nil {
		// net/http reports a passed deadline as the ctx error, which callers check with errors.Is.
		if deadline, ok := req.Context().Deadline(); ok && untilWall(deadline) <= 0 {
			return nil, context.DeadlineExceeded
		}
		return nil, err
	}
	return newResponse(req, resp), nil
}

func headerTimeout(ctx context.Context) (int32, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		return 0, nil
	}
	left := untilWall(deadline)
	if left <= 0 {
		return 0, context.DeadlineExceeded
	}
	// Rounded up, so the host gives up at or after the deadline, never before it.
	ms := (left + time.Millisecond - 1) / time.Millisecond
	return int32(min(ms, math.MaxInt32)), nil
}

// untilWall reads the wall clock: Navidrome gives plugins a fake monotonic clock that does not follow real time.
func untilWall(t time.Time) time.Duration {
	return time.Until(t.Round(0))
}

// requestBody consumes req.Body and returns the body for the host, with its length, or 0 when unknown.
func requestBody(req *http.Request) (io.ReadCloser, int64, error) {
	if req.Body == nil || req.Body == http.NoBody {
		return nil, 0, nil
	}
	if s := hostStream(req.Body); s != nil {
		return s, max(req.ContentLength, 0), nil
	}
	defer req.Body.Close()
	buf, err := stream.NewBuffer()
	if err != nil {
		return nil, 0, err
	}
	n, err := io.Copy(buf, req.Body)
	if err != nil || n == 0 {
		_ = buf.Close()
		return nil, 0, err
	}
	if req.ContentLength > 0 {
		n = req.ContentLength
	}
	return buf, n, nil
}

// recent maps recent responses to their body streams: http.Client with a Timeout wraps resp.Body, and a relay that
// sends the wrapper on must still pass the stream, not buffer it whole. At most 64 streams are open at a time.
var recent struct {
	sync.Mutex
	ring [64]sentBody
	next int
}

type sentBody struct {
	resp *http.Response
	body *stream.Stream
}

func remember(resp *http.Response, body *stream.Stream) {
	recent.Lock()
	defer recent.Unlock()
	recent.ring[recent.next] = sentBody{resp, body}
	recent.next = (recent.next + 1) % len(recent.ring)
}

// hostStream returns the host stream behind body, or nil.
func hostStream(body io.ReadCloser) *stream.Stream {
	if s, ok := body.(*stream.Stream); ok {
		return s
	}
	// Comparing interfaces panics when both hold the same uncomparable type.
	if !reflect.TypeOf(body).Comparable() {
		return nil
	}
	recent.Lock()
	defer recent.Unlock()
	for i, r := range recent.ring {
		if r.resp != nil && r.resp.Body == body {
			recent.ring[i] = sentBody{}
			return r.body
		}
	}
	return nil
}

func newResponse(req *http.Request, r *host.HTTPStreamResponse) *http.Response {
	header := http.Header(r.Headers)
	if header == nil {
		header = http.Header{}
	}
	var body io.ReadCloser = http.NoBody
	if r.Body != nil {
		body = r.Body
	}
	length := int64(-1)
	if n, err := strconv.ParseInt(header.Get("Content-Length"), 10, 64); err == nil && n >= 0 {
		length = n
	}
	code := int(r.StatusCode)
	resp := &http.Response{
		Status:        strconv.Itoa(code) + " " + http.StatusText(code),
		StatusCode:    code,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        header,
		Body:          body,
		ContentLength: length,
		Request:       req,
	}
	if s, ok := body.(*stream.Stream); ok {
		remember(resp, s)
	}
	return resp
}
