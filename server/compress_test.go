package server

import (
	"bufio"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("gzipMiddleware", func() {
	var ctx context.Context
	BeforeEach(func() {
		ctx = GinkgoT().Context()
	})

	const body = `{"status":"ok","message":"hello hello hello hello hello"}`

	serve := func(h http.Handler, method, acceptEncoding string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(ctx, method, "/", nil)
		if acceptEncoding != "" {
			req.Header.Set("Accept-Encoding", acceptEncoding)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	gunzip := func(rec *httptest.ResponseRecorder) string {
		zr, err := gzip.NewReader(rec.Body)
		Expect(err).ToNot(HaveOccurred())
		b, err := io.ReadAll(zr)
		Expect(err).ToNot(HaveOccurred())
		return string(b)
	}

	writing := func(contentType string, status int) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", contentType)
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		})
	}

	It("gzips a compressible response when the client accepts gzip", func() {
		rec := serve(gzipMiddleware(1)(writing("application/json; charset=utf-8", http.StatusOK)), http.MethodGet, "deflate, gzip;q=0.9")

		Expect(rec.Header().Get("Content-Encoding")).To(Equal("gzip"))
		Expect(rec.Header().Get("Vary")).To(Equal("Accept-Encoding"))
		Expect(rec.Header().Get("Content-Length")).To(BeEmpty())
		Expect(gunzip(rec)).To(Equal(body))
	})

	DescribeTable("sends the response uncompressed",
		func(contentType string, status int, method, acceptEncoding string) {
			rec := serve(gzipMiddleware(1)(writing(contentType, status)), method, acceptEncoding)

			Expect(rec.Header().Get("Content-Encoding")).To(BeEmpty())
			Expect(rec.Header().Get("Content-Length")).To(Equal(strconv.Itoa(len(body))))
			Expect(rec.Body.String()).To(Equal(body))
		},
		Entry("for a non-compressible type", "audio/mpeg", http.StatusOK, http.MethodGet, "gzip"),
		Entry("when the client does not accept gzip", "application/json", http.StatusOK, http.MethodGet, ""),
		Entry("for a HEAD request", "application/json", http.StatusOK, http.MethodHead, "gzip"),
		Entry("for a 304 response", "application/json", http.StatusNotModified, http.MethodGet, "gzip"),
	)

	It("does not re-encode a response that already has a Content-Encoding", func() {
		h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain")
			w.Header().Set("Content-Encoding", "br")
			_, _ = w.Write([]byte(body))
		})
		rec := serve(gzipMiddleware(1)(h), http.MethodGet, "gzip, br")

		Expect(rec.Header().Get("Content-Encoding")).To(Equal("br"))
		Expect(rec.Body.String()).To(Equal(body))
	})

	It("sends responses uncompressed while every gzip writer is in use, and gzips again once one is free", func() {
		holding := make(chan struct{})
		release := make(chan struct{})
		first := true
		h := gzipMiddleware(1)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(body))
			if first {
				first = false
				close(holding)
				<-release
			}
		}))

		firstDone := make(chan *httptest.ResponseRecorder)
		go func() {
			defer GinkgoRecover()
			firstDone <- serve(h, http.MethodGet, "gzip")
		}()
		<-holding

		second := serve(h, http.MethodGet, "gzip")
		Expect(second.Header().Get("Content-Encoding")).To(BeEmpty())
		Expect(second.Header().Get("Vary")).To(Equal("Accept-Encoding"))
		Expect(second.Body.String()).To(Equal(body))

		close(release)
		Expect(gunzip(<-firstDone)).To(Equal(body))

		third := serve(h, http.MethodGet, "gzip")
		Expect(third.Header().Get("Content-Encoding")).To(Equal("gzip"))
		Expect(gunzip(third)).To(Equal(body))
	})

	It("sends the gzip header when the handler flushes before writing", func() {
		srv := httptest.NewServer(gzipMiddleware(1)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			w.(http.Flusher).Flush()
			_, _ = w.Write([]byte(body))
		})))
		DeferCleanup(srv.Close)

		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
		req.Header.Set("Accept-Encoding", "gzip")
		resp, err := http.DefaultClient.Do(req)
		Expect(err).ToNot(HaveOccurred())
		defer resp.Body.Close()

		Expect(resp.Header.Get("Content-Encoding")).To(Equal("gzip"))
		zr, err := gzip.NewReader(resp.Body)
		Expect(err).ToNot(HaveOccurred())
		Expect(io.ReadAll(zr)).To(BeEquivalentTo(body))
	})

	It("lets the handler hijack the connection, as WebSocket upgrades do", func() {
		srv := httptest.NewServer(gzipMiddleware(1)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			hj, ok := w.(http.Hijacker)
			if !ok {
				http.Error(w, "not a Hijacker", http.StatusInternalServerError)
				return
			}
			conn, rw, err := hj.Hijack()
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			defer conn.Close()
			_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: close\r\n\r\n")
			_ = rw.Flush()
		})))
		DeferCleanup(srv.Close)

		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
		req.Header.Set("Accept-Encoding", "gzip")
		resp, err := http.DefaultClient.Do(req)
		Expect(err).ToNot(HaveOccurred())
		defer resp.Body.Close()

		Expect(resp.StatusCode).To(Equal(http.StatusSwitchingProtocols))
	})

	type streamed struct{ encoding, firstLine string }

	DescribeTable("flushes each write to the client before the handler returns",
		func(contentType, encoding string) {
			release := make(chan struct{})
			srv := httptest.NewServer(gzipMiddleware(1)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", contentType)
				_, _ = w.Write([]byte("data: hello\n\n"))
				w.(http.Flusher).Flush()
				<-release
			})))
			DeferCleanup(srv.Close)
			DeferCleanup(func() { close(release) })

			got := make(chan streamed, 1)
			go func() {
				req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
				req.Header.Set("Accept-Encoding", "gzip")
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					return
				}
				defer resp.Body.Close()
				var body io.Reader = resp.Body
				if resp.Header.Get("Content-Encoding") == "gzip" {
					if body, err = gzip.NewReader(resp.Body); err != nil {
						return
					}
				}
				line, _ := bufio.NewReader(body).ReadString('\n')
				got <- streamed{resp.Header.Get("Content-Encoding"), line}
			}()
			Eventually(got).Should(Receive(Equal(streamed{encoding, "data: hello\n"})))
		},
		Entry("gzipped for a compressible type", "text/plain", "gzip"),
		Entry("uncompressed for an event stream", "text/event-stream", ""),
	)
})
