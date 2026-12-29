//go:build !wasip1

package nethttp

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/navidrome/navidrome/plugins/pdk/go/host"
	"github.com/navidrome/navidrome/plugins/pdk/go/stream"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// expectExecute makes the host mock return resp, and returns the request it receives.
func expectExecute(t *testing.T, resp *host.HTTPStreamResponse, err error) *host.HTTPStreamRequest {
	t.Helper()
	host.HTTPMock.ExpectedCalls, host.HTTPMock.Calls = nil, nil
	t.Cleanup(func() { host.HTTPMock.ExpectedCalls, host.HTTPMock.Calls = nil, nil })
	got := &host.HTTPStreamRequest{}
	host.HTTPMock.On("Execute", mock.Anything).Run(func(args mock.Arguments) {
		*got = args.Get(0).(host.HTTPStreamRequest)
	}).Return(resp, err)
	return got
}

type trackingBody struct {
	io.Reader
	closed bool
}

func (b *trackingBody) Close() error { b.closed = true; return nil }

func TestRoundTripMapsRequestAndResponse(t *testing.T) {
	body := stream.New(7)
	got := expectExecute(t, &host.HTTPStreamResponse{
		StatusCode: 201,
		Headers:    map[string][]string{"Content-Length": {"12"}, "Set-Cookie": {"a=1", "b=2"}},
		Body:       body,
	}, nil)
	req, err := http.NewRequest("", "http://example.com/x?q=1", nil)
	require.NoError(t, err)
	req.Header.Add("Accept", "a")
	req.Header.Add("Accept", "b")

	resp, err := Transport{}.RoundTrip(req)
	require.NoError(t, err)

	assert.Equal(t, host.HTTPStreamRequest{
		Method:            "GET",
		URL:               "http://example.com/x?q=1",
		Headers:           map[string][]string{"Accept": {"a", "b"}},
		NoFollowRedirects: true,
	}, *got)
	assert.Equal(t, "201 Created", resp.Status)
	assert.Equal(t, 201, resp.StatusCode)
	assert.Equal(t, "HTTP/1.1", resp.Proto)
	assert.True(t, resp.ProtoAtLeast(1, 1))
	assert.Equal(t, []string{"a=1", "b=2"}, resp.Header.Values("Set-Cookie"))
	assert.Equal(t, int64(12), resp.ContentLength)
	assert.Same(t, body, resp.Body)
	assert.Same(t, req, resp.Request)
}

func TestRoundTripResponseWithoutBodyOrLength(t *testing.T) {
	expectExecute(t, &host.HTTPStreamResponse{StatusCode: 204}, nil)
	req, err := http.NewRequest("DELETE", "http://example.com/", http.NoBody)
	require.NoError(t, err)

	resp, err := Transport{}.RoundTrip(req)
	require.NoError(t, err)
	assert.Equal(t, http.NoBody, resp.Body)
	assert.NotNil(t, resp.Header)
	assert.Equal(t, int64(-1), resp.ContentLength)
}

func TestRoundTripPassesAHostStreamAsIs(t *testing.T) {
	got := expectExecute(t, &host.HTTPStreamResponse{StatusCode: 200}, nil)
	body := stream.New(3)
	req, err := http.NewRequest("PUT", "http://example.com/", body)
	require.NoError(t, err)
	req.ContentLength = 5
	req.Header.Set("X-Keep", "yes")

	_, err = Transport{}.RoundTrip(req)
	require.NoError(t, err)
	assert.Same(t, body, got.Body)
	assert.Equal(t, []string{"5"}, got.Headers["Content-Length"])
	assert.Empty(t, req.Header.Values("Content-Length"), "the caller's headers are not changed")
}

func TestRoundTripDropsAContentLengthHeaderWhenTheLengthIsUnknown(t *testing.T) {
	got := expectExecute(t, &host.HTTPStreamResponse{StatusCode: 200}, nil)
	req, err := http.NewRequest("PUT", "http://example.com/", stream.New(3))
	require.NoError(t, err)
	req.Header.Set("Content-Length", "99")

	_, err = Transport{}.RoundTrip(req)
	require.NoError(t, err)
	assert.NotContains(t, got.Headers, "Content-Length")
}

func TestRoundTripFindsTheStreamBehindAWrappedResponseBody(t *testing.T) {
	body := stream.New(9)
	expectExecute(t, &host.HTTPStreamResponse{StatusCode: 200, Body: body}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	get, err := http.NewRequestWithContext(ctx, "GET", "http://example.com/src", nil)
	require.NoError(t, err)
	resp, err := Transport{}.RoundTrip(get)
	require.NoError(t, err)
	// as http.Client does when it has a Timeout, which also gives the request a deadline
	resp.Body = &trackingBody{Reader: resp.Body}

	got := expectExecute(t, &host.HTTPStreamResponse{StatusCode: 200}, nil)
	post, err := http.NewRequest("POST", "http://example.com/dst", resp.Body)
	require.NoError(t, err)
	_, err = Transport{}.RoundTrip(post)
	require.NoError(t, err)
	assert.Same(t, body, got.Body)
}

func TestRoundTripSendsTheTimeLeftAsTheHeaderTimeout(t *testing.T) {
	got := expectExecute(t, &host.HTTPStreamResponse{StatusCode: 200}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", "http://example.com/", nil)
	require.NoError(t, err)

	_, err = Transport{}.RoundTrip(req)
	require.NoError(t, err)
	assert.InDelta(t, 5000, got.TimeoutMs, 1000)
}

func TestRoundTripNeverSendsANearDeadlineAsNoTimeout(t *testing.T) {
	got := expectExecute(t, &host.HTTPStreamResponse{StatusCode: 200}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Microsecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", "http://example.com/", nil)
	require.NoError(t, err)

	if _, err := (Transport{}).RoundTrip(req); err != nil {
		t.Skip("the deadline passed before the request was sent")
	}
	assert.Positive(t, got.TimeoutMs, "0 means the host's 10 s default")
}

func TestRoundTripReportsAPassedDeadlineAsTheCtxError(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	expectExecute(t, nil, errors.New("timed out waiting for the response headers"))
	host.HTTPMock.ExpectedCalls[0].Run(func(mock.Arguments) { time.Sleep(50 * time.Millisecond) })
	req, err := http.NewRequestWithContext(ctx, "GET", "http://example.com/", nil)
	require.NoError(t, err)

	_, err = Transport{}.RoundTrip(req)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestRoundTripDoesNotCallTheHostWithAnExpiredCtx(t *testing.T) {
	expectExecute(t, nil, errors.New("must not be called"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	body := &trackingBody{Reader: strings.NewReader("x")}
	req, err := http.NewRequestWithContext(ctx, "POST", "http://example.com/", body)
	require.NoError(t, err)

	_, err = Transport{}.RoundTrip(req)
	assert.ErrorIs(t, err, context.Canceled)
	assert.True(t, body.closed)
	host.HTTPMock.AssertNotCalled(t, "Execute", mock.Anything)
}

func TestRoundTripClosesABodyItCannotBuffer(t *testing.T) {
	expectExecute(t, nil, errors.New("must not be called"))
	body := &trackingBody{Reader: strings.NewReader("x")}
	req, err := http.NewRequest("POST", "http://example.com/", body)
	require.NoError(t, err)

	_, err = Transport{}.RoundTrip(req)
	assert.Error(t, err, "streams fail outside WASM")
	assert.True(t, body.closed)
	host.HTTPMock.AssertNotCalled(t, "Execute", mock.Anything)
}
