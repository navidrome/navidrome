package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/core/publicurl"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/persistence"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("middlewares", func() {
	var ctx context.Context
	BeforeEach(func() {
		ctx = GinkgoT().Context()
	})

	Describe("robotsTXT", func() {
		var nextCalled bool
		next := func(w http.ResponseWriter, r *http.Request) {
			nextCalled = true
		}
		BeforeEach(func() {
			nextCalled = false
		})

		It("returns the robot.txt when requested from root", func() {
			r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/robots.txt", nil)
			w := httptest.NewRecorder()

			robotsTXT(os.DirFS("tests/fixtures"))(http.HandlerFunc(next)).ServeHTTP(w, r)

			Expect(nextCalled).To(BeFalse())
			Expect(w.Body.String()).To(HavePrefix("User-agent:"))
		})

		It("allows prefixes", func() {
			r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/app/robots.txt", nil)
			w := httptest.NewRecorder()

			robotsTXT(os.DirFS("tests/fixtures"))(http.HandlerFunc(next)).ServeHTTP(w, r)

			Expect(nextCalled).To(BeFalse())
			Expect(w.Body.String()).To(HavePrefix("User-agent:"))
		})

		It("passes through requests for other files", func() {
			r := httptest.NewRequestWithContext(ctx, http.MethodGet, "/this_is_not_a_robots.txt_file", nil)
			w := httptest.NewRecorder()

			robotsTXT(os.DirFS("tests/fixtures"))(http.HandlerFunc(next)).ServeHTTP(w, r)

			Expect(nextCalled).To(BeTrue())
		})
	})

	Describe("serverAddressMiddleware", func() {
		var gotScheme, gotHost string
		var gotOK bool
		var req *http.Request
		next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotScheme, gotHost, gotOK = request.ServerAddressFrom(r.Context())
		})

		newRequest := func(headers map[string]string) *http.Request {
			r, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://example.com", nil)
			for k, v := range headers {
				r.Header.Set(k, v)
			}
			return r
		}

		DescribeTable("uses the X-Forwarded headers for the request and the context",
			func(headers map[string]string, expectedHost, expectedScheme string) {
				gotScheme, gotHost, gotOK = "", "", false
				req = newRequest(headers)
				serverAddressMiddleware(next).ServeHTTP(httptest.NewRecorder(), req)
				Expect(req.Host).To(Equal(expectedHost))
				Expect(req.URL.Scheme).To(Equal(expectedScheme))
				Expect(gotOK).To(BeTrue())
				Expect(gotHost).To(Equal(expectedHost))
				Expect(gotScheme).To(Equal(expectedScheme))
			},
			Entry("no X-Forwarded headers", nil, "example.com", "http"),
			Entry("X-Forwarded-Host", map[string]string{"X-Forwarded-Host": "forwarded.example.com"}, "forwarded.example.com", "http"),
			Entry("X-Forwarded-Proto", map[string]string{"X-Forwarded-Proto": "https"}, "example.com", "https"),
			Entry("X-Forwarded-Scheme", map[string]string{"X-Forwarded-Scheme": "https"}, "example.com", "https"),
			Entry("multiple headers, first non-empty wins", map[string]string{
				"X-Forwarded-Host": "forwarded.example.com", "X-Forwarded-Proto": "https", "X-Forwarded-Scheme": "http",
			}, "forwarded.example.com", "https"),
			Entry("multiple values in X-Forwarded-Host", map[string]string{
				"X-Forwarded-Host": "forwarded1.example.com, forwarded2.example.com",
			}, "forwarded1.example.com", "http"),
		)

		It("lets a handler build a public URL on the forwarded address", func() {
			var got string
			req = newRequest(map[string]string{"X-Forwarded-Host": "forwarded.example.com", "X-Forwarded-Proto": "https"})
			serverAddressMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = publicurl.AbsoluteURL(r.Context(), "/share/img/token", nil)
			})).ServeHTTP(httptest.NewRecorder(), req)

			Expect(got).To(Equal("https://forwarded.example.com/share/img/token"))
		})
	})

	Describe("clientUniqueIDMiddleware", func() {
		var (
			nextHandler http.Handler
			middleware  http.Handler
			req         *http.Request
			nextReq     *http.Request
			rec         *httptest.ResponseRecorder
		)

		BeforeEach(func() {
			nextHandler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				nextReq = r
			})
			middleware = clientUniqueIDMiddleware(nextHandler)
			req, _ = http.NewRequestWithContext(ctx, http.MethodGet, "/", nil)
			rec = httptest.NewRecorder()
		})

		Context("when the request header has the unique client ID", func() {
			BeforeEach(func() {
				req.Header.Set(consts.UIClientUniqueIDHeader, "123456")
				conf.Update(func(c *conf.Options) { c.BasePath = "/music" })
			})

			It("sets the unique client ID as a cookie and adds it to the request context", func() {
				middleware.ServeHTTP(rec, req)

				Expect(rec.Result().Cookies()).To(HaveLen(1))
				Expect(rec.Result().Cookies()[0].Name).To(Equal(consts.UIClientUniqueIDHeader))
				Expect(rec.Result().Cookies()[0].Value).To(Equal("123456"))
				Expect(rec.Result().Cookies()[0].MaxAge).To(Equal(consts.CookieExpiry))
				Expect(rec.Result().Cookies()[0].HttpOnly).To(BeTrue())
				Expect(rec.Result().Cookies()[0].Secure).To(BeTrue())
				Expect(rec.Result().Cookies()[0].SameSite).To(Equal(http.SameSiteStrictMode))
				Expect(rec.Result().Cookies()[0].Path).To(Equal("/music"))
				clientUniqueId, _ := request.ClientUniqueIdFrom(nextReq.Context())
				Expect(clientUniqueId).To(Equal("123456"))
			})
		})

		Context("when the request header does not have the unique client ID", func() {
			Context("when the request has the unique client ID in a cookie", func() {
				BeforeEach(func() {
					req.AddCookie(&http.Cookie{
						Name:  consts.UIClientUniqueIDHeader,
						Value: "123456",
					})
				})

				It("adds the unique client ID to the request context", func() {
					middleware.ServeHTTP(rec, req)

					Expect(rec.Result().Cookies()).To(BeEmpty())

					clientUniqueId, _ := request.ClientUniqueIdFrom(nextReq.Context())
					Expect(clientUniqueId).To(Equal("123456"))
				})
			})

			Context("when the request does not have the unique client ID in a cookie", func() {
				It("does not add the unique client ID to the request context", func() {
					middleware.ServeHTTP(rec, req)

					Expect(rec.Result().Cookies()).To(BeEmpty())

					clientUniqueId, _ := request.ClientUniqueIdFrom(nextReq.Context())
					Expect(clientUniqueId).To(BeEmpty())
				})
			})
		})
	})

	Describe("URLParamsMiddleware", func() {
		var (
			router      *chi.Mux
			middleware  http.Handler
			recorder    *httptest.ResponseRecorder
			testHandler http.HandlerFunc
		)

		BeforeEach(func() {
			router = chi.NewRouter()
			recorder = httptest.NewRecorder()
			testHandler = func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte("OK"))
			}
		})

		Context("when request has no query parameters", func() {
			It("adds URL parameters to the request", func() {
				middleware = URLParamsMiddleware(testHandler)
				router.Mount("/", middleware)

				req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "/?user=1", nil)
				router.ServeHTTP(recorder, req)

				Expect(recorder.Code).To(Equal(http.StatusOK))
				Expect(recorder.Body.String()).To(Equal("OK"))
				Expect(req.URL.RawQuery).To(ContainSubstring("user=1"))
			})
		})

		Context("when URL parameter has wildcard key", func() {
			It("does not include wildcard key in query parameters", func() {
				router.Route("/{t*}", func(r chi.Router) {
					r.Use(URLParamsMiddleware)
					r.Get("/", testHandler)
				})

				req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "/test?key=value", nil)
				router.ServeHTTP(recorder, req)

				Expect(recorder.Code).To(Equal(http.StatusOK))
				Expect(recorder.Body.String()).To(Equal("OK"))
				Expect(req.URL.RawQuery).To(ContainSubstring("key=value"))
			})
		})

		Context("when URL parameters require encoding", func() {
			It("encodes URL parameters correctly", func() {
				router.Route("/{key}", func(r chi.Router) {
					r.Use(URLParamsMiddleware)
					r.Get("/", testHandler)
				})

				req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "/test with space?key=another value", nil)
				router.ServeHTTP(recorder, req)

				Expect(recorder.Code).To(Equal(http.StatusOK))
				Expect(recorder.Body.String()).To(Equal("OK"))
				queryValues, _ := url.ParseQuery(req.URL.RawQuery)
				Expect(queryValues.Get(":key")).To(Equal("test with space"))
				Expect(queryValues.Get("key")).To(Equal("another value"))
			})
		})

		Context("when there are multiple URL parameters", func() {
			It("includes all URL parameters in the query string", func() {
				router.Route("/{key}/{value}", func(r chi.Router) {
					r.Use(URLParamsMiddleware)
					r.Get("/", testHandler)
				})

				req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "/test/value?key=other_value", nil)
				router.ServeHTTP(recorder, req)

				Expect(recorder.Code).To(Equal(http.StatusOK))
				Expect(recorder.Body.String()).To(Equal("OK"))

				queryValues, _ := url.ParseQuery(req.URL.RawQuery)
				Expect(queryValues.Get(":key")).To(Equal("test"))
				Expect(queryValues.Get(":value")).To(Equal("value"))
				Expect(queryValues.Get("key")).To(Equal("other_value"))
			})
		})
	})

	Describe("UpdateLastAccessMiddleware", func() {
		var (
			middleware     func(next http.Handler) http.Handler
			req            *http.Request
			ctx            context.Context
			ds             model.DataStore
			id             string
			lastAccessTime time.Time
		)

		callMiddleware := func(req *http.Request) {
			middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {})).ServeHTTP(nil, req)
		}

		BeforeEach(func() {
			ctx = GinkgoT().Context()
			id = uuid.NewString()
			ds = persistence.New(db.Db())
			lastAccessTime = time.Now().Add(-time.Hour).Truncate(time.Millisecond) // as stored
			Expect(ds.User().Put(ctx, &model.User{ID: id, UserName: "johndoe", LastAccessAt: &lastAccessTime})).
				To(Succeed())

			middleware = UpdateLastAccessMiddleware(ds)
			req, _ = http.NewRequestWithContext(ctx, http.MethodGet, "/", nil)
			req = req.WithContext(request.WithUser(ctx, model.User{ID: id, UserName: "johndoe"}))
		})

		Context("when the request has a user", func() {
			It("updates the last access time", func() {
				time.Sleep(3 * time.Millisecond)

				callMiddleware(req)

				user, _ := ds.User().FindByUsername(ctx, "johndoe")
				Expect(*user.LastAccessAt).To(BeTemporally(">", lastAccessTime, time.Second))
			})

			It("skip fast successive requests", func() {
				// First request
				callMiddleware(req)
				user, _ := ds.User().FindByUsername(ctx, "johndoe")
				lastAccessTime = *user.LastAccessAt // Store the last access time

				// Second request
				time.Sleep(3 * time.Millisecond)
				callMiddleware(req)

				// The second request should not have changed the last access time
				user, _ = ds.User().FindByUsername(ctx, "johndoe")
				Expect(*user.LastAccessAt).To(BeTemporally("==", lastAccessTime))
			})
		})
		Context("when the request has no user", func() {
			It("does not update the last access time", func() {
				req = req.WithContext(ctx)
				callMiddleware(req)

				usr, _ := ds.User().FindByUsername(ctx, "johndoe")
				Expect(*usr.LastAccessAt).To(BeTemporally("==", lastAccessTime))
			})
		})
		Context("when the request is an internal call (e.g. from a plugin)", func() {
			BeforeEach(func() {
				req = req.WithContext(request.WithInternalAuth(req.Context(), "johndoe"))
			})

			It("calls the next handler", func() {
				called := false
				middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					called = true
				})).ServeHTTP(nil, req)
				Expect(called).To(BeTrue())
			})

			It("does not update the last access time", func() {
				time.Sleep(3 * time.Millisecond)

				callMiddleware(req)

				usr, _ := ds.User().FindByUsername(ctx, "johndoe")
				Expect(*usr.LastAccessAt).To(BeTemporally("==", lastAccessTime))
			})
		})
	})
	Describe("realIPMiddleware", func() {
		var resolved, remoteAddr string
		var proxyIP any
		next := func(w http.ResponseWriter, r *http.Request) {
			resolved = middleware.GetClientIP(r.Context())
			remoteAddr = r.RemoteAddr
			proxyIP = r.Context().Value(request.ReverseProxyIp)
		}
		call := func(peer string, headers map[string]string) {
			resolved, remoteAddr, proxyIP = "", "", nil
			r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/auth/login", nil)
			r.RemoteAddr = peer
			for k, v := range headers {
				r.Header.Set(k, v)
			}
			realIPMiddleware(http.HandlerFunc(next)).ServeHTTP(httptest.NewRecorder(), r)
		}

		Context("without a trusted proxy", func() {
			It("ignores client-supplied forwarding headers", func() {
				call("10.0.0.1:1234", map[string]string{
					"X-Forwarded-For": "203.0.113.5",
					"X-Real-IP":       "203.0.113.6",
					"True-Client-IP":  "203.0.113.7",
				})
				Expect(resolved).To(Equal("10.0.0.1"))
			})
			It("leaves RemoteAddr untouched", func() {
				call("10.0.0.1:1234", map[string]string{"X-Forwarded-For": "203.0.113.5"})
				Expect(remoteAddr).To(Equal("10.0.0.1:1234"))
			})
		})

		Context("with a trusted proxy", func() {
			BeforeEach(func() {
				conf.Update(func(c *conf.Options) { c.ExtAuth.TrustedSources = "10.0.0.0/8" })
			})
			It("uses the forwarded client IP when the peer is a trusted proxy", func() {
				call("10.0.0.1:1234", map[string]string{"X-Forwarded-For": "203.0.113.5, 10.0.0.1"})
				Expect(resolved).To(Equal("203.0.113.5"))
				Expect(remoteAddr).To(Equal("203.0.113.5"))
			})
			It("honours X-Real-IP from a trusted proxy", func() {
				call("10.0.0.1:1234", map[string]string{"X-Real-IP": "203.0.113.6"})
				Expect(resolved).To(Equal("203.0.113.6"))
			})
			It("honours True-Client-IP from a trusted proxy", func() {
				call("10.0.0.1:1234", map[string]string{"True-Client-IP": "203.0.113.7"})
				Expect(resolved).To(Equal("203.0.113.7"))
			})
			It("prefers X-Real-IP over True-Client-IP when there is no X-Forwarded-For", func() {
				call("10.0.0.1:1234", map[string]string{
					"X-Real-IP":      "203.0.113.6",
					"True-Client-IP": "203.0.113.7",
				})
				Expect(resolved).To(Equal("203.0.113.6"))
			})
			It("prefers X-Forwarded-For over X-Real-IP and True-Client-IP", func() {
				call("10.0.0.1:1234", map[string]string{
					"X-Forwarded-For": "203.0.113.5",
					"X-Real-IP":       "203.0.113.6",
					"True-Client-IP":  "203.0.113.7",
				})
				Expect(resolved).To(Equal("203.0.113.5"))
			})
			It("ignores forwarding headers when the peer is not a trusted proxy", func() {
				call("198.51.100.9:1234", map[string]string{"X-Forwarded-For": "203.0.113.5"})
				Expect(resolved).To(Equal("198.51.100.9"))
				Expect(remoteAddr).To(Equal("198.51.100.9:1234"))
			})
			It("keeps the peer address in the context for external auth", func() {
				call("10.0.0.1:1234", map[string]string{"X-Forwarded-For": "203.0.113.5"})
				Expect(proxyIP).To(Equal("10.0.0.1:1234"))
			})
		})

		Context("with a pinned ClientIPHeader", func() {
			pin := func(header string) {
				conf.Update(func(c *conf.Options) {
					c.ExtAuth.TrustedSources = "10.0.0.0/8"
					c.ClientIPHeader = header
				})
			}
			allHeaders := map[string]string{
				"X-Forwarded-For":  "203.0.113.5",
				"X-Real-IP":        "203.0.113.6",
				"True-Client-IP":   "203.0.113.7",
				"CF-Connecting-IP": "203.0.113.8",
			}

			DescribeTable("reads only the pinned header",
				func(header, expected string) {
					pin(header)
					call("10.0.0.1:1234", allHeaders)
					Expect(resolved).To(Equal(expected))
				},
				Entry("True-Client-IP", "True-Client-IP", "203.0.113.7"),
				Entry("X-Real-IP", "X-Real-IP", "203.0.113.6"),
				Entry("a custom header", "CF-Connecting-IP", "203.0.113.8"),
				Entry("X-Forwarded-For", "X-Forwarded-For", "203.0.113.5"),
			)
			DescribeTable("uses the peer address, not another header, when the pinned header is unusable",
				func(headers map[string]string) {
					pin("True-Client-IP")
					call("10.0.0.1:1234", headers)
					Expect(resolved).To(Equal("10.0.0.1"))
				},
				Entry("missing", map[string]string{"X-Real-IP": "198.51.100.1", "X-Forwarded-For": "198.51.100.2"}),
				Entry("not an IP", map[string]string{"True-Client-IP": "bogus", "X-Real-IP": "198.51.100.1"}),
			)
			It("walks a pinned X-Forwarded-For chain, named in any case, to the rightmost untrusted hop", func() {
				pin("x-forwarded-for")
				call("10.0.0.1:1234", map[string]string{"X-Forwarded-For": "198.51.100.66, 203.0.113.5, 10.0.0.2"})
				Expect(resolved).To(Equal("203.0.113.5"))
			})
			It("ignores the pinned header when the peer is not a trusted proxy", func() {
				pin("True-Client-IP")
				call("198.51.100.9:1234", map[string]string{"True-Client-IP": "203.0.113.7"})
				Expect(resolved).To(Equal("198.51.100.9"))
			})
			It("ignores the pinned header when no trusted sources are set", func() {
				conf.Update(func(c *conf.Options) { c.ClientIPHeader = "True-Client-IP" })
				call("10.0.0.1:1234", map[string]string{"True-Client-IP": "203.0.113.7"})
				Expect(resolved).To(Equal("10.0.0.1"))
			})
		})

		Context("with a trusted proxy on a unix socket", func() {
			DescribeTable("uses the forwarded client IP when the peer is the socket",
				func(trusted string) {
					conf.Update(func(c *conf.Options) {
						c.Address = "unix:/tmp/navidrome-test"
						c.ExtAuth.TrustedSources = trusted
					})
					call("@", map[string]string{"X-Forwarded-For": "203.0.113.5"})
					Expect(resolved).To(Equal("203.0.113.5"))
					Expect(remoteAddr).To(Equal("203.0.113.5"))
				},
				Entry("socket only", "@"),
				Entry("socket and a CIDR", "@,10.0.0.0/8"),
			)
		})
	})

	Describe("ClientAddr", func() {
		var ctx context.Context
		var addr, ip string
		BeforeEach(func() {
			ctx = GinkgoT().Context()
			conf.Update(func(c *conf.Options) { c.ExtAuth.TrustedSources = "10.0.0.0/8" })
		})
		call := func(h http.Handler, peer, xff string) {
			r := httptest.NewRequestWithContext(ctx, "POST", "/auth/login", nil)
			r.RemoteAddr = peer
			r.Header.Set("X-Forwarded-For", xff)
			h.ServeHTTP(httptest.NewRecorder(), r)
		}
		capture := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			addr, ip = ClientAddr(r), ClientIP(r)
		})

		It("returns the full resolved IPv6 address, while ClientIP keeps the /64 for rate limiting", func() {
			call(realIPMiddleware(capture), "10.0.0.1:1234", "2001:db8:1:2:3:4:5:6")
			Expect(addr).To(Equal("2001:db8:1:2:3:4:5:6"))
			Expect(ip).To(Equal("2001:db8:1:2::"))
		})

		It("falls back to the peer host without the middleware", func() {
			call(capture, "[2001:db8:1:2:3:4:5:6]:1234", "")
			Expect(addr).To(Equal("2001:db8:1:2:3:4:5:6"))
		})
	})

	Describe("ClientIPRateLimiter", func() {
		var handler http.Handler
		JustBeforeEach(func() {
			handler = realIPMiddleware(ClientIPRateLimiter(2, time.Minute)(
				http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })))
		})
		attempt := func(peer string, headerPairs ...string) int {
			r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/auth/login", nil)
			r.RemoteAddr = peer
			for i := 0; i+1 < len(headerPairs); i += 2 {
				r.Header.Set(headerPairs[i], headerPairs[i+1])
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			return w.Code
		}

		DescribeTable("keeps one bucket per peer when the forwarding header is rotated",
			func(header string) {
				Expect(attempt("198.51.100.9:1", header, "203.0.113.1")).To(Equal(http.StatusOK))
				Expect(attempt("198.51.100.9:2", header, "203.0.113.2")).To(Equal(http.StatusOK))
				Expect(attempt("198.51.100.9:3", header, "203.0.113.3")).To(Equal(http.StatusTooManyRequests))
			},
			Entry("X-Forwarded-For", "X-Forwarded-For"),
			Entry("X-Real-IP", "X-Real-IP"),
			Entry("True-Client-IP", "True-Client-IP"),
		)

		It("sends the X-RateLimit headers by default", func() {
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequestWithContext(GinkgoT().Context(), "POST", "/auth/login", nil))
			Expect(w.Header().Get("X-RateLimit-Limit")).To(Equal("2"))
		})

		Context("behind a trusted proxy", func() {
			BeforeEach(func() {
				conf.Update(func(c *conf.Options) { c.ExtAuth.TrustedSources = "10.0.0.0/8" })
			})
			It("gives each real client its own bucket", func() {
				Expect(attempt("10.0.0.1:1", "X-Forwarded-For", "203.0.113.1")).To(Equal(http.StatusOK))
				Expect(attempt("10.0.0.1:2", "X-Forwarded-For", "203.0.113.1")).To(Equal(http.StatusOK))
				Expect(attempt("10.0.0.1:3", "X-Forwarded-For", "203.0.113.1")).To(Equal(http.StatusTooManyRequests))
				Expect(attempt("10.0.0.1:4", "X-Forwarded-For", "203.0.113.2")).To(Equal(http.StatusOK))
			})

			DescribeTable("keeps one bucket per client when a lower-precedence header is rotated",
				func(proxySet, rotated string) {
					Expect(attempt("10.0.0.1:1", proxySet, "203.0.113.1", rotated, "198.51.100.1")).To(Equal(http.StatusOK))
					Expect(attempt("10.0.0.1:2", proxySet, "203.0.113.1", rotated, "198.51.100.2")).To(Equal(http.StatusOK))
					Expect(attempt("10.0.0.1:3", proxySet, "203.0.113.1", rotated, "198.51.100.3")).To(Equal(http.StatusTooManyRequests))
				},
				Entry("X-Real-IP behind X-Forwarded-For", "X-Forwarded-For", "X-Real-IP"),
				Entry("True-Client-IP behind X-Forwarded-For", "X-Forwarded-For", "True-Client-IP"),
				Entry("True-Client-IP behind X-Real-IP", "X-Real-IP", "True-Client-IP"),
			)
		})
	})
})

var _ = Describe("DecodeJSONBody", func() {
	var ctx context.Context
	BeforeEach(func() {
		ctx = GinkgoT().Context()
	})

	type payload struct {
		Name string `json:"name"`
	}
	decode := func(body string, limit int64) (*httptest.ResponseRecorder, payload, bool) {
		w := httptest.NewRecorder()
		r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/", strings.NewReader(body))
		var v payload
		ok := DecodeJSONBody(w, r, limit, &v)
		return w, v, ok
	}

	It("decodes one JSON value, allowing trailing whitespace", func() {
		_, v, ok := decode("{\"name\":\"Mix\"}\r\n\t ", 1024)
		Expect(ok).To(BeTrue())
		Expect(v.Name).To(Equal("Mix"))
	})

	DescribeTable("answers 400 with the reason for a body that is not exactly one JSON value",
		func(body, reason string) {
			w, _, ok := decode(body, 1024)
			Expect(ok).To(BeFalse())
			Expect(w.Code).To(Equal(http.StatusBadRequest))
			Expect(w.Body.String()).To(Equal(reason + "\n"))
		},
		Entry("empty body", "", "Request body must not be empty"),
		Entry("truncated JSON", `{"name":`, "Request body contains badly-formed JSON"),
		Entry("a syntax error", `{"name":"Mix",}`, "Request body contains badly-formed JSON (at position 15)"),
		Entry("a wrong field type", `{"name":1}`, `Request body contains an invalid value for the "name" field (at position 9)`),
		Entry("trailing garbage", `{"name":"Mix"} x`, "Request body must only contain a single JSON value"),
		Entry("a second JSON value", `{"name":"Mix"}{"name":"Other"}`, "Request body must only contain a single JSON value"),
	)

	It("answers 413 with the limit for a body over it", func() {
		w, _, ok := decode(`{"name":"`+strings.Repeat("x", 64)+`"}`, 32)
		Expect(ok).To(BeFalse())
		Expect(w.Code).To(Equal(http.StatusRequestEntityTooLarge))
		Expect(w.Body.String()).To(Equal("Request body must not be larger than 32 bytes\n"))
	})
})
