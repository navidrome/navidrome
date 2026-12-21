package plugins

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/navidrome/navidrome/plugins/host"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("httpServiceImpl", func() {
	var (
		ctx context.Context
		svc *httpServiceImpl
		ts  *httptest.Server
	)

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		stubLocalhostDNS()
	})

	AfterEach(func() {
		if ts != nil {
			ts.Close()
		}
	})

	Context("without host restrictions (default SSRF protection)", func() {
		BeforeEach(func() {
			svc = newHTTPService("test-plugin", nil, hostLimit{})
		})

		It("should block requests to loopback IPs", func() {
			ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
			}))
			_, err := svc.Send(ctx, host.HTTPRequest{
				Method:    "GET",
				URL:       ts.URL,
				TimeoutMs: 1000,
			})
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("private/loopback"))
		})

		It("should block a symbolic hostname that resolves to loopback (SSRF)", func() {
			ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
			}))
			// The trailing dot passes the pre-flight string check; only the dial-time guard catches it.
			_, port, _ := net.SplitHostPort(strings.TrimPrefix(ts.URL, "http://"))
			_, err := svc.Send(ctx, host.HTTPRequest{
				Method:    "GET",
				URL:       "http://localhost.:" + port + "/test",
				TimeoutMs: 1000,
			})
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("private/loopback"))
		})

		DescribeTable("should block requests to private and loopback targets",
			func(url string) {
				_, err := svc.Send(ctx, host.HTTPRequest{
					Method:    "GET",
					URL:       url,
					TimeoutMs: 1000,
				})
				Expect(err).To(MatchError(ContainSubstring("private/loopback")))
			},
			Entry("localhost by name", "http://localhost:12345/test"),
			Entry("private 10.x", "http://10.0.0.1/test"),
			Entry("private 192.168.x", "http://192.168.1.1/test"),
			Entry("private 172.16.x", "http://172.16.0.1/test"),
			Entry("link-local 169.254.x", "http://169.254.169.254/latest/meta-data/"),
			Entry("IPv6 loopback with port", "http://[::1]:8080/test"),
			Entry("IPv6 loopback without port", "http://[::1]/test"),
		)

		DescribeTable("should block loopback and link-local IPs that carry an IPv6 zone",
			func(hostname string) {
				_, err := svc.Send(ctx, host.HTTPRequest{Method: "GET", URL: "http://" + hostname + ":12345", TimeoutMs: 1000})
				Expect(err).To(MatchError(ContainSubstring("private/loopback")))
			},
			Entry("IPv4-mapped loopback", "[::ffff:127.0.0.1%25lo]"),
			Entry("IPv6 loopback", "[::1%25lo]"),
			Entry("IPv4-mapped link-local", "[::ffff:169.254.169.254%250]"),
		)

		It("should allow requests to public hostnames", func() {
			// This will fail at the network level (connection refused or timeout),
			// but it should NOT fail with a "private/loopback" error
			_, err := svc.Send(ctx, host.HTTPRequest{
				Method:    "GET",
				URL:       "http://203.0.113.1:1/test", // TEST-NET-3, non-routable but not private
				TimeoutMs: 100,
			})
			// Should get a network error, not a permission error
			if err != nil {
				Expect(err.Error()).ToNot(ContainSubstring("private/loopback"))
			}
		})

		It("should return error for invalid URL", func() {
			_, err := svc.Send(ctx, host.HTTPRequest{
				Method: "GET",
				URL:    "://bad-url",
			})
			Expect(err).To(HaveOccurred())
		})

		It("should reject non-http/https URL schemes", func() {
			_, err := svc.Send(ctx, host.HTTPRequest{
				Method: "GET",
				URL:    "ftp://example.com/file",
			})
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("must be http or https"))
		})
	})

	Context("with explicit requiredHosts allowing loopback", func() {
		BeforeEach(func() {
			svc = newHTTPService("test-plugin", &HTTPPermission{
				RequiredHosts: []string{"127.0.0.1"},
			}, hostLimit{})
		})

		It("should handle GET requests", func() {
			ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				Expect(r.Method).To(Equal("GET"))
				w.Header().Set("X-Test", "ok")
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte("hello"))
			}))
			resp, err := svc.Send(ctx, host.HTTPRequest{
				Method:    "GET",
				URL:       ts.URL,
				Headers:   map[string]string{"Accept": "text/plain"},
				TimeoutMs: 1000,
			})
			Expect(err).ToNot(HaveOccurred())
			Expect(resp.StatusCode).To(Equal(int32(201)))
			Expect(string(resp.Body)).To(Equal("hello"))
			Expect(resp.Headers["X-Test"]).To(Equal("ok"))
		})

		DescribeTable("should send the method and body",
			func(method string) {
				ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					b, _ := io.ReadAll(r.Body)
					_, _ = w.Write([]byte(r.Method + ":" + string(b)))
				}))
				resp, err := svc.Send(ctx, host.HTTPRequest{
					Method:    method,
					URL:       ts.URL,
					Body:      []byte(`{"id":"123"}`),
					TimeoutMs: 1000,
				})
				Expect(err).ToNot(HaveOccurred())
				Expect(string(resp.Body)).To(Equal(method + `:{"id":"123"}`))
			},
			Entry("POST", "POST"),
			Entry("PUT", "PUT"),
			Entry("DELETE", "DELETE"),
			Entry("PATCH", "PATCH"),
		)

		It("should handle HEAD requests", func() {
			ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				Expect(r.Method).To(Equal("HEAD"))
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
			}))
			resp, err := svc.Send(ctx, host.HTTPRequest{
				Method:    "HEAD",
				URL:       ts.URL,
				TimeoutMs: 1000,
			})
			Expect(err).ToNot(HaveOccurred())
			Expect(resp.StatusCode).To(Equal(int32(200)))
			Expect(resp.Headers["Content-Type"]).To(Equal("application/json"))
			Expect(resp.Body).To(BeEmpty())
		})

		It("should use default timeout when TimeoutMs is 0", func() {
			ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
			}))
			resp, err := svc.Send(ctx, host.HTTPRequest{
				Method: "GET",
				URL:    ts.URL,
			})
			Expect(err).ToNot(HaveOccurred())
			Expect(resp.StatusCode).To(Equal(int32(200)))
		})

		It("should return error on timeout", func() {
			ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				time.Sleep(50 * time.Millisecond)
			}))
			_, err := svc.Send(ctx, host.HTTPRequest{
				Method:    "GET",
				URL:       ts.URL,
				TimeoutMs: 1,
			})
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("deadline exceeded"))
		})

		It("should return error on context cancellation", func() {
			ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				time.Sleep(50 * time.Millisecond)
			}))
			ctx, cancel := context.WithCancel(ctx)
			go func() {
				time.Sleep(1 * time.Millisecond)
				cancel()
			}()
			_, err := svc.Send(ctx, host.HTTPRequest{
				Method:    "GET",
				URL:       ts.URL,
				TimeoutMs: 5000,
			})
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("context canceled"))
		})

		It("should not follow redirects when NoFollowRedirects is true", func() {
			dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte("final"))
			}))
			defer dest.Close()
			ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, dest.URL, http.StatusFound)
			}))
			resp, err := svc.Send(ctx, host.HTTPRequest{
				Method:            "GET",
				URL:               ts.URL,
				TimeoutMs:         1000,
				NoFollowRedirects: true,
			})
			Expect(err).ToNot(HaveOccurred())
			Expect(resp.StatusCode).To(Equal(int32(302)))
			Expect(resp.Headers["Location"]).To(Equal(dest.URL))
			Expect(string(resp.Body)).ToNot(Equal("final"))
		})

		It("should send request headers", func() {
			ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(r.Header.Get("X-Custom")))
			}))
			resp, err := svc.Send(ctx, host.HTTPRequest{
				Method:    "GET",
				URL:       ts.URL,
				Headers:   map[string]string{"X-Custom": "myvalue"},
				TimeoutMs: 1000,
			})
			Expect(err).ToNot(HaveOccurred())
			Expect(string(resp.Body)).To(Equal("myvalue"))
		})
	})

	Context("with host restrictions", func() {
		BeforeEach(func() {
			svc = newHTTPService("test-plugin", &HTTPPermission{
				RequiredHosts: []string{"allowed.example.com", "*.allowed.org"},
			}, hostLimit{})
		})

		It("should block requests to non-allowed hosts", func() {
			ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
			}))
			// httptest server is on 127.0.0.1 which is not in requiredHosts
			_, err := svc.Send(ctx, host.HTTPRequest{
				Method:    "GET",
				URL:       ts.URL,
				TimeoutMs: 1000,
			})
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("not allowed"))
		})

		It("should follow redirects to allowed hosts", func() {
			// Create a destination server
			dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte("final"))
			}))
			defer dest.Close()
			// Create a redirect server
			ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, dest.URL, http.StatusFound)
			}))
			// Allow both servers (both on 127.0.0.1)
			svc.requiredHosts = []string{"127.0.0.1"}
			resp, err := svc.Send(ctx, host.HTTPRequest{
				Method:    "GET",
				URL:       ts.URL,
				TimeoutMs: 1000,
			})
			Expect(err).ToNot(HaveOccurred())
			Expect(resp.StatusCode).To(Equal(int32(200)))
			Expect(string(resp.Body)).To(Equal("final"))
		})

		It("should block redirects to non-allowed hosts", func() {
			// Server that redirects to a disallowed host
			ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "http://evil.example.com/steal", http.StatusFound)
			}))
			// Override requiredHosts to allow the test server
			svc.requiredHosts = []string{"127.0.0.1"}
			_, err := svc.Send(ctx, host.HTTPRequest{
				Method:    "GET",
				URL:       ts.URL,
				TimeoutMs: 1000,
			})
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("not allowed"))
		})

		It("should block redirects to private IPs when allowlist is set", func() {
			// Server that redirects to a private IP
			ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "http://10.0.0.1/internal", http.StatusFound)
			}))
			// Allow the test server; redirect to 10.0.0.1 is blocked by allowlist
			svc.requiredHosts = []string{"127.0.0.1"}
			resp, err := svc.Send(ctx, host.HTTPRequest{
				Method:    "GET",
				URL:       ts.URL,
				TimeoutMs: 1000,
			})
			Expect(err).To(HaveOccurred())
			Expect(resp).To(BeNil())
		})

		It("blocks an IP whose zone matches a wildcard entry", func() {
			_, err := svc.Send(ctx, host.HTTPRequest{Method: "GET", URL: "http://[::ffff:127.0.0.1%25x.allowed.org]:12345", TimeoutMs: 1000})
			Expect(err).To(MatchError(ContainSubstring("not allowed")))
		})

		It("blocks a private IP reached via a hostname allowlist entry (rebinding protection)", func() {
			// Allowlisting a name authorizes the external service, not whatever private
			// IP it may resolve or rebind to. Only literal IP/CIDR entries do that.
			svc.requiredHosts = []string{"api.example.com"}
			err := svc.dialControl("tcp", "10.0.0.1:80", nil)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("private/loopback"))
		})

		It("allows a private IP that an explicit CIDR allowlist entry authorizes", func() {
			svc.requiredHosts = []string{"10.0.0.0/8"}
			Expect(svc.dialControl("tcp", "10.0.0.1:80", nil)).To(Succeed())
		})

		It("allows private IPs when the allowlist is the bare '*' wildcard", func() {
			svc.requiredHosts = []string{"*"}
			Expect(svc.dialControl("tcp", "192.168.1.10:8000", nil)).To(Succeed())
			Expect(svc.dialControl("tcp", "127.0.0.1:8000", nil)).To(Succeed())
		})

		It("still blocks private IPs for a subdomain wildcard entry", func() {
			svc.requiredHosts = []string{"*.example.com"}
			Expect(svc.dialControl("tcp", "10.0.0.1:80", nil)).To(MatchError(ContainSubstring("private/loopback")))
		})

		It("closes idle pooled connections on Close", func() {
			closed := make(chan struct{})
			ts = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
			ts.Config.ConnState = func(_ net.Conn, state http.ConnState) {
				if state == http.StateClosed {
					close(closed)
				}
			}
			ts.Start()
			svc.requiredHosts = []string{"127.0.0.1"}
			_, err := svc.Send(ctx, host.HTTPRequest{Method: "GET", URL: ts.URL, TimeoutMs: 1000})
			Expect(err).ToNot(HaveOccurred())
			Expect(svc.Close()).To(Succeed())
			Eventually(closed).Should(BeClosed())
		})

		It("should allow wildcard host patterns", func() {
			ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte("wildcard"))
			}))
			// The literal IP is what authorizes the loopback dial under the private-IP guard.
			svc.requiredHosts = []string{"*.0.0.1", "127.0.0.1"}
			resp, err := svc.Send(ctx, host.HTTPRequest{
				Method:    "GET",
				URL:       ts.URL,
				TimeoutMs: 1000,
			})
			Expect(err).ToNot(HaveOccurred())
			Expect(string(resp.Body)).To(Equal("wildcard"))
		})

		It("should reject hosts not matching wildcard patterns", func() {
			svc.requiredHosts = []string{"*.example.com"}
			_, err := svc.Send(ctx, host.HTTPRequest{
				Method:    "GET",
				URL:       "http://evil.other.com/test",
				TimeoutMs: 1000,
			})
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("not allowed"))
		})
	})

	Context("with a host limit set by the admin", func() {
		var port string

		BeforeEach(func() {
			ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, "local service")
			}))
			port = ts.URL[strings.LastIndex(ts.URL, ":"):]
		})

		DescribeTable("allows",
			func(hostname string, limit hostLimit) {
				svc = newHTTPService("test-plugin", &HTTPPermission{RequiredHosts: []string{"*"}}, limit)
				DeferCleanup(svc.Close)

				resp, err := svc.Send(ctx, host.HTTPRequest{Method: "GET", URL: "http://" + hostname + port, TimeoutMs: 1000})
				Expect(err).ToNot(HaveOccurred())
				Expect(string(resp.Body)).To(Equal("local service"))
			},
			Entry("a listed IP address", "127.0.0.1", hostLimit{true, []string{"127.0.0.1"}}),
			Entry("a listed name that resolves to a private address", "localhost.", hostLimit{true, []string{"localhost."}}),
			Entry("every manifest host when the limit is off", "127.0.0.1", hostLimit{false, []string{"example.com"}}),
		)

		DescribeTable("blocks",
			func(hostname string, requiredHosts []string, limit hostLimit, message string) {
				svc = newHTTPService("test-plugin", &HTTPPermission{RequiredHosts: requiredHosts}, limit)
				DeferCleanup(svc.Close)

				_, err := svc.Send(ctx, host.HTTPRequest{Method: "GET", URL: "http://" + hostname + port, TimeoutMs: 1000})
				Expect(err).To(MatchError(ContainSubstring(message)))
			},
			Entry("a name that resolves to a listed IP address", "localhost.", []string{"*"}, hostLimit{true, []string{"127.0.0.1"}}, notInAllowedHosts),
			Entry("every host when the list is empty", "127.0.0.1", []string{"*"}, hostLimit{true, nil}, notInAllowedHosts),
			Entry("a listed host that is not in the manifest", "127.0.0.1", []string{"127.0.0.2"}, hostLimit{true, []string{"127.0.0.1"}}, "is not allowed"),
			Entry("a listed name that resolves to a private address, without requiredHosts", "localhost.", nil, hostLimit{true, []string{"localhost."}}, "private/loopback"),
		)

		It("applies to redirect targets", func() {
			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "http://localhost."+port, http.StatusFound)
			}))
			DeferCleanup(origin.Close)
			svc = newHTTPService("test-plugin", &HTTPPermission{RequiredHosts: []string{"*"}}, hostLimit{true, []string{"127.0.0.1"}})
			DeferCleanup(svc.Close)

			_, err := svc.Send(ctx, host.HTTPRequest{Method: "GET", URL: origin.URL})
			Expect(err).To(MatchError(ContainSubstring(notInAllowedHosts)))
		})
	})

	Context("response body size limit", func() {
		BeforeEach(func() {
			svc = newHTTPService("test-plugin", &HTTPPermission{
				RequiredHosts: []string{"127.0.0.1"},
			}, hostLimit{})
		})

		It("should truncate response body at the size limit", func() {
			// Serve a body larger than the limit
			oversizedBody := strings.Repeat("x", httpClientMaxResponseBodyLen+1024)
			ts = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(oversizedBody))
			}))
			resp, err := svc.Send(ctx, host.HTTPRequest{
				Method:    "GET",
				URL:       ts.URL,
				TimeoutMs: 5000,
			})
			Expect(err).ToNot(HaveOccurred())
			Expect(resp.Body).To(HaveLen(httpClientMaxResponseBodyLen))
		})
	})
})

var _ = DescribeTable("extractHostname",
	func(hostport, expected string) {
		Expect(extractHostname(hostport)).To(Equal(expected))
	},
	Entry("host:port", "example.com:8080", "example.com"),
	Entry("hostname without port", "example.com", "example.com"),
	Entry("IPv6 with port", "[::1]:8080", "::1"),
	Entry("IPv6 without port", "::1", "::1"),
	Entry("bracketed IPv6 without port", "[::1]", "::1"),
	Entry("IPv4 with port", "127.0.0.1:9090", "127.0.0.1"),
	Entry("IPv4 without port", "127.0.0.1", "127.0.0.1"),
)

var _ = DescribeTable("isPrivateOrLoopback",
	func(host string, expected bool) {
		Expect(isPrivateOrLoopback(host)).To(Equal(expected))
	},
	Entry("IPv4 loopback", "127.0.0.1", true),
	Entry("IPv4 loopback range", "127.0.0.2", true),
	Entry("IPv6 loopback", "::1", true),
	Entry("localhost", "localhost", true),
	Entry("LOCALHOST", "LOCALHOST", true),
	Entry("10.x start", "10.0.0.1", true),
	Entry("10.x end", "10.255.255.255", true),
	Entry("172.16.x start", "172.16.0.1", true),
	Entry("172.16.x end", "172.31.255.255", true),
	Entry("192.168.x start", "192.168.0.1", true),
	Entry("192.168.x end", "192.168.255.255", true),
	Entry("link-local metadata", "169.254.169.254", true),
	Entry("link-local", "169.254.0.1", true),
	Entry("IPv6 private fc00::/7", "fd00::1", true),
	Entry("IPv6 link-local fe80::/10", "fe80::1", true),
	Entry("IPv4 unspecified, which dials the local host", "0.0.0.0", true),
	Entry("IPv6 unspecified", "::", true),
	Entry("public IPv4", "8.8.8.8", false),
	Entry("TEST-NET-3", "203.0.113.1", false),
	Entry("public IPv6", "2001:db8::1", false),
	Entry("DNS name", "example.com", false),
	Entry("DNS subdomain", "api.example.com", false),
	Entry("172.32.x is outside 172.16/12", "172.32.0.1", false),
)

var _ = Describe("pendingRequest", func() {
	var (
		cancels *atomic.Int32
		body    *trackingReader
		p       *pendingRequest
	)

	newPending := func() (*atomic.Int32, *trackingReader, *pendingRequest) {
		cancels, body := &atomic.Int32{}, &trackingReader{Reader: strings.NewReader("")}
		return cancels, body, &pendingRequest{cancel: func() { cancels.Add(1) }, body: body}
	}

	BeforeEach(func() {
		cancels, body, p = newPending()
	})

	It("cancels the request and closes its body on abort, once", func() {
		p.abort(errHeaderTimeout)
		p.abort(errCallEnded)
		Expect(cancels.Load()).To(Equal(int32(1)))
		Expect(body.closes.Load()).To(Equal(int32(1)))
		Expect(p.promote()).To(MatchError(errHeaderTimeout))
	})

	It("ignores an abort after promotion", func() {
		Expect(p.promote()).To(Succeed())
		p.abort(errHeaderTimeout)
		Expect(p.Close()).To(Succeed())
		Expect(cancels.Load()).To(BeZero())
		Expect(body.closed()).To(BeFalse())
	})

	It("aborts with errCallEnded when the call's scope closes it", func() {
		Expect(p.Close()).To(Succeed())
		Expect(p.promote()).To(MatchError(errCallEnded))
		Expect(body.closed()).To(BeTrue())
	})

	It("lets exactly one of promote and abort win a race", func() {
		for range 200 {
			cancels, body, p := newPending()
			var promoteErr error
			var wg sync.WaitGroup
			wg.Go(func() { promoteErr = p.promote() })
			wg.Go(func() { p.abort(errHeaderTimeout) })
			wg.Wait()
			if promoteErr == nil {
				Expect(cancels.Load()).To(BeZero())
				Expect(body.closed()).To(BeFalse())
			} else {
				Expect(promoteErr).To(MatchError(errHeaderTimeout))
				Expect(cancels.Load()).To(Equal(int32(1)))
				Expect(body.closed()).To(BeTrue())
			}
		}
	})
})

var _ = Describe("httpServiceImpl.Execute", func() {
	var (
		ctx   context.Context
		table *streamTable
		svc   *httpServiceImpl
		body  *trackingReader
	)

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		table = newStreamTable()
		svc = newHTTPService("test-plugin", &HTTPPermission{RequiredHosts: []string{"127.0.0.1"}}, hostLimit{})
		body = &trackingReader{Reader: strings.NewReader("body")}
	})

	It("closes the request body and frees its slot when the request fails before it is sent", func() {
		scope, err := table.newScope(ctx)
		Expect(err).ToNot(HaveOccurred())
		DeferCleanup(scope.close)

		_, err = svc.Execute(withCallScope(ctx, ctx, scope), host.HTTPStreamRequest{Method: "PUT", URL: "http://not-allowed.invalid/", Body: body})
		Expect(err).To(MatchError(`host "not-allowed.invalid" is not allowed`))
		Expect(body.closed()).To(BeTrue())
		Expect(table.open).To(BeZero())
	})

	It("closes the request body outside a plugin call", func() {
		_, err := svc.Execute(ctx, host.HTTPStreamRequest{Method: "PUT", URL: "http://127.0.0.1/", Body: body})
		Expect(err).To(MatchError("no plugin call in progress"))
		Expect(body.closed()).To(BeTrue())
	})
	It("sends a declared zero Content-Length instead of a chunked body", func() {
		scope, err := table.newScope(ctx)
		Expect(err).ToNot(HaveOccurred())
		DeferCleanup(scope.close)
		var gotLength int64
		var gotEncoding []string
		ts := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			gotLength, gotEncoding = r.ContentLength, r.TransferEncoding
		}))
		DeferCleanup(ts.Close)
		empty := &trackingReader{Reader: strings.NewReader("")}

		resp, err := svc.Execute(withCallScope(ctx, ctx, scope), host.HTTPStreamRequest{Method: "PUT", URL: ts.URL,
			Headers: map[string][]string{"Content-Length": {"0"}}, Body: empty})
		Expect(err).ToNot(HaveOccurred())
		Expect(resp.Body.Close()).To(Succeed())
		Expect(gotEncoding).To(BeEmpty())
		Expect(gotLength).To(BeZero())
		Expect(empty.closed()).To(BeTrue())
	})

	It("keeps every value of a repeated header, in both directions", func() {
		scope, err := table.newScope(ctx)
		Expect(err).ToNot(HaveOccurred())
		DeferCleanup(scope.close)
		var sent []string
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			sent = r.Header.Values("X-Multi")
			w.Header().Add("Set-Cookie", "a=1")
			w.Header().Add("Set-Cookie", "b=2")
		}))
		DeferCleanup(ts.Close)

		resp, err := svc.Execute(withCallScope(ctx, ctx, scope), host.HTTPStreamRequest{Method: "GET", URL: ts.URL,
			Headers: map[string][]string{"x-multi": {"one", "two"}}})
		Expect(err).ToNot(HaveOccurred())
		Expect(resp.Body.Close()).To(Succeed())
		Expect(sent).To(Equal([]string{"one", "two"}))
		Expect(resp.Headers["Set-Cookie"]).To(Equal([]string{"a=1", "b=2"}))
	})
})
