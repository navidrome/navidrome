package nativeapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"

	"github.com/navidrome/navidrome/conf"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Image upload handlers", func() {
	var ctx context.Context
	failure := errors.New("writing image file: open /data/artwork/playlist/pl-1.png: permission denied")

	BeforeEach(func() {
		ctx = GinkgoT().Context()
	})

	It("does not send the error of a failed save", func() {
		conf.Update(func(c *conf.Options) { c.EnableArtworkUpload = true })
		body, contentType := pngUploadBody()
		r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/image", body)
		r.Header.Set("Content-Type", contentType)
		w := httptest.NewRecorder()

		handleImageUpload(func(context.Context, io.Reader, string) error { return failure })(w, r)

		Expect(w.Code).To(Equal(http.StatusInternalServerError))
		Expect(w.Body.String()).ToNot(ContainSubstring("/data"))
	})

	It("does not send the error of a failed delete", func() {
		w := httptest.NewRecorder()

		handleImageDelete(func(context.Context) error { return failure })(w, httptest.NewRequestWithContext(ctx, http.MethodDelete, "/image", nil))

		Expect(w.Code).To(Equal(http.StatusInternalServerError))
		Expect(w.Body.String()).ToNot(ContainSubstring("/data"))
	})
})
