package nativeapi

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/core"
	"github.com/navidrome/navidrome/core/auth"
	"github.com/navidrome/navidrome/core/playlists"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/persistence"
	"github.com/navidrome/navidrome/server"
	"github.com/navidrome/navidrome/server/events"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Radio Image Endpoints", func() {
	var (
		ctx      context.Context
		ds       model.DataStore
		router   http.Handler
		uploader *fakeUploader
		admin    = model.User{ID: "admin-1", UserName: "admin", IsAdmin: true, NewPassword: "pass"}
		regular  = model.User{ID: "user-1", UserName: "regular", IsAdmin: false, NewPassword: "pass"}
	)

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		conf.Update(func(c *conf.Options) {
			c.EnableArtworkUpload = true
			c.EnableSharing = false
			c.SessionTimeout = time.Minute
		})

		ds = persistence.New(db.Db())
		auth.Init(ctx, ds)
		putUsers(ctx, ds, &admin, &regular)
		adminCtx := request.WithUser(ctx, admin)
		Expect(ds.Radio().Put(adminCtx, &model.Radio{ID: "rd-1", Name: "Radio", StreamUrl: "http://radio", UploadedImage: "rd-1_Radio.png"})).To(Succeed())

		uploader = &fakeUploader{}
		libs := core.NewLibrary(ds, nil, nil, events.NoopBroker(), noopPluginUnloader{})
		users := core.NewUser(ds, noopPluginUnloader{})
		nativeRouter := New(ds, nil, playlists.NewPlaylists(ds, nil), nil, libs, users, nil, nil, uploader, nil, nil)
		router = server.JWTVerifier(nativeRouter)
	})

	uploadedImage := func() string {
		GinkgoHelper()
		radio, err := ds.Radio().Get(ctx, "rd-1")
		Expect(err).ToNot(HaveOccurred())
		return radio.UploadedImage
	}

	send := func(user model.User, method string) *httptest.ResponseRecorder {
		token, err := auth.CreateToken(&user)
		Expect(err).ToNot(HaveOccurred())
		body, contentType := pngUploadBody()
		req := createAuthenticatedRequest(method, "/radio/rd-1/image", body, token)
		req.Header.Set("Content-Type", contentType)
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	DescribeTable("refuses regular users before touching the image",
		func(method string) {
			w := send(regular, method)

			Expect(w.Code).To(Equal(http.StatusForbidden))
			Expect(uploader.calls).To(BeEmpty())
			Expect(uploadedImage()).To(Equal("rd-1_Radio.png"))
		},
		Entry("upload", http.MethodPost),
		Entry("delete", http.MethodDelete),
	)

	It("lets an admin upload a new image", func() {
		w := send(admin, http.MethodPost)

		Expect(w.Code).To(Equal(http.StatusOK))
		Expect(uploader.calls).To(Equal([]string{"SetImage", "EnqueueArtwork"}))
		Expect(uploadedImage()).To(Equal("new.png"))
	})

	It("lets an admin delete the image", func() {
		w := send(admin, http.MethodDelete)

		Expect(w.Code).To(Equal(http.StatusOK))
		Expect(uploader.calls).To(Equal([]string{"RemoveImage", "EnqueueArtwork"}))
		Expect(uploadedImage()).To(BeEmpty())
	})

	DescribeTable("rejects a body over the size limit with 413 without reading all of it",
		func(user model.User, method, path string) {
			expectOversizedRejected(router, user, method, path)
		},
		Entry("POST /radio as a regular user", regular, http.MethodPost, "/radio"),
		Entry("PUT /radio/{id} as a regular user", regular, http.MethodPut, "/radio/rd-1"),
		Entry("PUT /radio/{id} as an admin", admin, http.MethodPut, "/radio/rd-1"),
	)
})

type fakeUploader struct {
	calls []string
}

func (f *fakeUploader) SetImage(_ context.Context, _, _, _, _ string, _ io.Reader, _ string) (string, error) {
	f.calls = append(f.calls, "SetImage")
	return "new.png", nil
}

func (f *fakeUploader) RemoveImage(_ context.Context, _ string) error {
	f.calls = append(f.calls, "RemoveImage")
	return nil
}

func (f *fakeUploader) EnqueueArtwork(_ context.Context, _, _ string) {
	f.calls = append(f.calls, "EnqueueArtwork")
}

func pngUploadBody() (*bytes.Buffer, string) {
	var img bytes.Buffer
	Expect(png.Encode(&img, image.NewRGBA(image.Rect(0, 0, 1, 1)))).To(Succeed())

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	part, err := mw.CreateFormFile("image", "cover.png")
	Expect(err).ToNot(HaveOccurred())
	_, err = part.Write(img.Bytes())
	Expect(err).ToNot(HaveOccurred())
	Expect(mw.Close()).To(Succeed())
	return &body, mw.FormDataContentType()
}
