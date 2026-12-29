// Package imghttp holds the HTTP caching contract and body writer shared by the subsonic, public,
// and jellyfin image handlers, so they behave identically without importing each other.
package imghttp

import (
	"bytes"
	"io"
	"io/fs"
	"net/http"
	"strconv"
	"strings"

	"github.com/navidrome/navidrome/core/artwork"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/utils/cache"
	"github.com/navidrome/navidrome/utils/req"
)

const (
	maxBufferedImage = 4 << 20
	sniffLen         = 512
)

// Visibility is the Cache-Control directive that says whether a shared cache may store the response.
type Visibility string

const (
	Public Visibility = "public"
	// Private keeps a shared cache from serving one user's image to another request.
	Private Visibility = "private"
)

// WriteImageHeaders applies the artwork caching contract and reports whether a 304 was written
// (the caller must then not write a body). requestedHash is the hash the client asserted, or "".
func WriteImageHeaders(w http.ResponseWriter, r *http.Request, img *artwork.Image, requestedHash string, vis Visibility) (wrote304 bool) {
	h := w.Header()
	// Placeholders are transient stand-ins for unresolved art: never cached, no validators.
	if img.Placeholder {
		h.Set("Cache-Control", "no-store")
		return false
	}

	// The ETag versions the served representation, so a re-encoding config change invalidates a
	// revalidating client's cache; full-size originals are their own pixel hash.
	etag := img.ETag
	if etag == "" {
		etag = img.Hash
	}
	// An empty validator would be shared by every such response, 304ing clients that echo it back.
	if etag != "" {
		h.Set("ETag", `"`+etag+`"`)
	}
	if !img.LastUpdated.IsZero() {
		h.Set("Last-Modified", img.LastUpdated.UTC().Format(http.TimeFormat))
	}
	// Immutable only when the client asked for the current pixel hash; anything else revalidates,
	// so art that gets re-resolved is never pinned.
	if requestedHash != "" && requestedHash == img.Hash {
		h.Set("Cache-Control", string(vis)+", max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", string(vis)+", no-cache")
	}

	if etag != "" && req.IfNoneMatch(r, etag) {
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	return false
}

// WriteImage writes the body after WriteImageHeaders, typed by its sniffed bytes, with a Content-Length when
// the size is known or small enough to buffer. It errors only before any byte is sent, and aborts after that.
func WriteImage(w http.ResponseWriter, r *http.Request, img *artwork.Image) error {
	size := knownSize(img.ReadCloser)
	headLen := int64(sniffLen)
	if size < 0 {
		headLen = maxBufferedImage + 1
	}
	head, err := io.ReadAll(io.LimitReader(img, headLen))
	if err != nil {
		withdrawCaching(w)
		return err
	}
	complete := int64(len(head)) < headLen
	if complete {
		size = int64(len(head))
	}
	h := w.Header()
	h.Set("Content-Type", imageContentType(head))
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	if size >= 0 {
		h.Set("Content-Length", strconv.FormatInt(size, 10))
	}
	written, err := w.Write(head)
	n := int64(written)
	if err == nil && !complete {
		var rest int64
		rest, err = io.Copy(w, img)
		n += rest
	}
	if err == nil {
		return nil
	}
	if n == 0 {
		withdrawCaching(w)
		return err
	}
	log.Warn(r, "Aborting truncated image response", "written", n, err)
	// The 200 is already sent, and a cut-off chunked body ends cleanly: only dropping the connection says "truncated".
	panic(http.ErrAbortHandler)
}

// isoImageBrands maps the ftyp major brands of the cover formats DetectContentType does not know.
var isoImageBrands = map[string]string{
	"avif": "image/avif", "avis": "image/avif",
	"heic": "image/heic", "heix": "image/heic",
	"mif1": "image/heif", "msf1": "image/heif",
}

var (
	jxlCodestream = []byte{0xFF, 0x0A}
	jxlContainer  = []byte("\x00\x00\x00\x0cJXL \r\n\x87\n")
)

// imageContentType never returns a type a browser renders as a document: library files are
// untrusted, and an HTML or SVG "cover" would otherwise run script in the app's origin.
func imageContentType(head []byte) string {
	if ct := http.DetectContentType(head); strings.HasPrefix(ct, "image/") {
		return ct
	}
	if len(head) >= 12 && string(head[4:8]) == "ftyp" {
		if ct, ok := isoImageBrands[string(head[8:12])]; ok {
			return ct
		}
	}
	if bytes.HasPrefix(head, jxlCodestream) || bytes.HasPrefix(head, jxlContainer) {
		return "image/jxl"
	}
	return "application/octet-stream"
}

func knownSize(r io.Reader) int64 {
	switch v := r.(type) {
	case *cache.CachedStream:
		return v.Size()
	case interface{ Stat() (fs.FileInfo, error) }:
		if fi, err := v.Stat(); err == nil && fi.Mode().IsRegular() {
			return fi.Size()
		}
	}
	return -1
}

func withdrawCaching(w http.ResponseWriter) {
	h := w.Header()
	h.Del("Content-Length")
	h.Del("ETag")
	h.Del("Last-Modified")
	h.Set("Cache-Control", "no-store")
}
