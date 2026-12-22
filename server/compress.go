package server

import (
	"bufio"
	"compress/gzip"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
)

// maxGzipWriters bounds memory: each gzip writer in use holds about 1 MB.
const maxGzipWriters = 32

// compressibleTypes omits text/event-stream: an SSE stream stays open for hours and would hold a slot all that time.
var compressibleTypes = map[string]bool{
	"application/xml":        true,
	"application/json":       true,
	"application/javascript": true,
	"text/html":              true,
	"text/plain":             true,
	"text/css":               true,
	"text/javascript":        true,
}

func compressMiddleware() func(http.Handler) http.Handler {
	return gzipMiddleware(maxGzipWriters)
}

// gzipMiddleware compresses responses with at most maxWriters gzip writers in use at once,
// sending the response uncompressed when none is free.
func gzipMiddleware(maxWriters int) func(http.Handler) http.Handler {
	slots := make(chan struct{}, maxWriters)
	pool := &sync.Pool{New: func() any {
		gz, _ := gzip.NewWriterLevel(io.Discard, 5)
		return gz
	}}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodHead || !acceptsGzip(r) {
				next.ServeHTTP(w, r)
				return
			}
			gw := &gzipResponseWriter{ResponseWriter: w, slots: slots, pool: pool}
			defer gw.release()
			next.ServeHTTP(gw, r)
		})
	}
}

func acceptsGzip(r *http.Request) bool {
	for part := range strings.SplitSeq(r.Header.Get("Accept-Encoding"), ",") {
		coding, _, _ := strings.Cut(part, ";")
		if strings.EqualFold(strings.TrimSpace(coding), "gzip") {
			return true
		}
	}
	return false
}

type gzipResponseWriter struct {
	http.ResponseWriter
	slots       chan struct{}
	pool        *sync.Pool
	gz          *gzip.Writer
	wroteHeader bool
}

func (w *gzipResponseWriter) WriteHeader(code int) {
	if w.wroteHeader {
		w.ResponseWriter.WriteHeader(code)
		return
	}
	w.wroteHeader = true
	w.startGzip(code)
	w.ResponseWriter.WriteHeader(code)
}

func (w *gzipResponseWriter) startGzip(code int) {
	h := w.Header()
	contentType, _, _ := strings.Cut(h.Get("Content-Type"), ";")
	if h.Get("Content-Encoding") != "" || !compressibleTypes[strings.TrimSpace(contentType)] {
		return
	}
	h.Add("Vary", "Accept-Encoding")
	if code == http.StatusNoContent || code == http.StatusNotModified {
		return
	}
	select {
	case w.slots <- struct{}{}:
	default:
		return
	}
	w.gz = w.pool.Get().(*gzip.Writer)
	w.gz.Reset(w.ResponseWriter)
	h.Set("Content-Encoding", "gzip")
	h.Del("Content-Length")
}

func (w *gzipResponseWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if w.gz != nil {
		return w.gz.Write(b)
	}
	return w.ResponseWriter.Write(b)
}

func (w *gzipResponseWriter) Flush() {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if w.gz != nil {
		_ = w.gz.Flush()
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

// Hijack is needed by WebSocket upgraders, which assert http.Hijacker directly instead of using Unwrap.
func (w *gzipResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return http.NewResponseController(w.ResponseWriter).Hijack()
}

func (w *gzipResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *gzipResponseWriter) release() {
	if w.gz == nil {
		return
	}
	_ = w.gz.Close()
	w.gz.Reset(io.Discard)
	w.pool.Put(w.gz)
	w.gz = nil
	<-w.slots
}
