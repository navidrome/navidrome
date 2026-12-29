package apiv1

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/navidrome/navidrome/core/artwork"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/persistence/persistencetest"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

const coverHash = "0123456789abcdef"

func pngBytes() []byte {
	var buf bytes.Buffer
	Expect(png.Encode(&buf, image.NewGray(image.Rect(0, 0, 2, 2)))).To(Succeed())
	return buf.Bytes()
}

// fakeArtwork serves PNG bytes under coverHash for every id, recording the last call. GetOrPlaceholder serves
// placeholder bytes, so a handler that falls back to it would show in the response.
type fakeArtwork struct {
	err       error
	gotID     model.ArtworkID
	gotSize   int
	gotSquare bool
	calls     int
}

func (f *fakeArtwork) Get(_ context.Context, artID model.ArtworkID, size int, square bool) (*artwork.Image, error) {
	f.gotID, f.gotSize, f.gotSquare = artID, size, square
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return &artwork.Image{ReadCloser: io.NopCloser(bytes.NewReader(pngBytes())), Hash: coverHash,
		LastUpdated: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}, nil
}

func (f *fakeArtwork) GetOrPlaceholder(context.Context, string, int, bool) (*artwork.Image, error) {
	return &artwork.Image{ReadCloser: io.NopCloser(bytes.NewReader([]byte("placeholder"))), Placeholder: true}, nil
}

var _ = Describe("Images", func() {
	var ctx context.Context
	var api testClient
	var fa *fakeArtwork
	var grant string

	putImage := func(kind model.Kind, id, hash string) {
		GinkgoHelper()
		if hash != "" {
			Expect(realDS.Artwork().PutImage(ctx, &model.Artwork{Hash: hash, Mime: "image/png", Width: 600, Height: 400,
				ThumbHash: "1QcSHQRnh493V4dIh4eXh1h4kJUI", DominantColor: "#2b4a6f"})).To(Succeed())
		}
		Expect(realDS.Artwork().PutItemArtwork(ctx, &model.ItemArtwork{ItemKind: kind.Prefix(), ItemID: id,
			ImageType: model.ImageTypePrimary, Hash: hash})).To(Succeed())
	}
	item := func(path string) map[string]any {
		GinkgoHelper()
		w := api.call(http.MethodGet, "/api/v1/"+path, grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		return bodyMap(w)["item"].(map[string]any)
	}
	getImage := func(path, bearer string, header ...string) *http.Response {
		GinkgoHelper()
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/images/"+path, nil)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		for i := 0; i+1 < len(header); i += 2 {
			req.Header.Set(header[i], header[i+1])
		}
		return serve(api.router, req).Result()
	}

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		fa = &fakeArtwork{}
		api = testClient{ctx: ctx, router: New(realDS, fa)}
		grant = api.setup().Secret
		persistencetest.SetLibraries(ctx, realDS, GinkgoT().TempDir(), GinkgoT().TempDir())
		persistencetest.PutAlbums(ctx, realDS,
			model.Album{ID: "r1", Name: "Blue"},
			model.Album{ID: "r2", Name: "Bare"},
			model.Album{ID: "r3", Name: "Elsewhere", LibraryID: 2},
		)
		persistencetest.PutArtists(ctx, realDS, 1, model.Artist{ID: "ann", Name: "Ann", OrderArtistName: "ann"})
		persistencetest.PutMediaFiles(ctx, realDS,
			model.MediaFile{ID: "t1", Title: "One", AlbumID: "r1", Album: "Blue"},
			model.MediaFile{ID: "t2", Title: "Two", AlbumID: "r1", Album: "Blue", DiscNumber: 2},
		)
	})

	Describe("Image objects", func() {
		It("sends a resolved image with its versioned id, size and placeholders", func() {
			putImage(model.KindAlbumArtwork, "r1", coverHash)
			Expect(item("releases/r1")["image"]).To(Equal(map[string]any{
				"id": "al-r1_" + coverHash, "type": "front", "disc": nil, "width": 600.0, "height": 400.0,
				"dominantColor": "#2b4a6f", "thumbHash": "1QcSHQRnh493V4dIh4eXh1h4kJUI",
			}))
		})

		It("sends null when the server knows the item has no image", func() {
			putImage(model.KindAlbumArtwork, "r2", "")
			Expect(item("releases/r2")).To(HaveKeyWithValue("image", BeNil()))
			Expect(item("releases/r2?include=images")).To(HaveKeyWithValue("images", BeEmpty()))
		})

		It("lists the primary image under images when asked", func() {
			putImage(model.KindAlbumArtwork, "r1", coverHash)
			b := item("releases/r1?include=images")
			Expect(b["images"]).To(Equal([]any{b["image"]}))
		})

		It("gives a track its release cover, and its disc art on a later disc", func() {
			putImage(model.KindAlbumArtwork, "r1", coverHash)
			Expect(item("tracks/t1")["image"]).To(HaveKeyWithValue("id", "al-r1_"+coverHash))
			Expect(item("tracks/t2")["image"]).To(SatisfyAll(
				HaveKeyWithValue("id", "dc-r1:2"), HaveKeyWithValue("type", "disc"), HaveKeyWithValue("disc", 2.0)))
		})

		It("gives artists their portrait, in lists too", func() {
			putImage(model.KindArtistArtwork, "ann", coverHash)
			Expect(item("artists/ann")["image"]).To(SatisfyAll(
				HaveKeyWithValue("id", "ar-ann_"+coverHash), HaveKeyWithValue("type", "portrait")))
			w := api.call(http.MethodGet, "/api/v1/artists?include=images", grant, nil)
			Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
			var page ArtistList
			decodeJSON(w, &page)
			Expect(page.Items).To(HaveLen(1))
			Expect(page.Items[0].Image.Id).To(Equal("ar-ann_" + coverHash))
			Expect(*page.Items[0].Images).To(Equal([]Image{*page.Items[0].Image}))
		})
	})

	Describe("GET /images/{id}", func() {
		It("serves the bytes, private and immutable for the current versioned id", func() {
			res := getImage("al-r1_"+coverHash, grant)
			Expect(res.StatusCode).To(Equal(http.StatusOK))
			Expect(res.Header.Get("Content-Type")).To(Equal("image/png"))
			Expect(res.Header.Get("Cache-Control")).To(Equal("private, max-age=31536000, immutable"))
			Expect(res.Header.Get("ETag")).To(Equal(`"` + coverHash + `"`))
			Expect(res.Header.Get("X-Content-Type-Options")).To(Equal("nosniff"))
			Expect(res.Header.Get("Content-Security-Policy")).To(HavePrefix("sandbox"))
			Expect(io.ReadAll(res.Body)).To(Equal(pngBytes()))
			Expect(fa.gotID).To(Equal(model.ArtworkID{Kind: model.KindAlbumArtwork, ID: "r1", Hash: coverHash}))
		})

		It("serves the current bytes with no-cache for a stale or unversioned id", func() {
			for _, id := range []string{"al-r1_ffffffffffffffff", "al-r1"} {
				res := getImage(id, grant)
				Expect(res.StatusCode).To(Equal(http.StatusOK), id)
				Expect(res.Header.Get("Cache-Control")).To(Equal("private, no-cache"), id)
				Expect(io.ReadAll(res.Body)).To(Equal(pngBytes()))
			}
		})

		It("answers 304 to a matching If-None-Match", func() {
			res := getImage("al-r1", grant, "If-None-Match", `"`+coverHash+`"`)
			Expect(res.StatusCode).To(Equal(http.StatusNotModified))
			Expect(io.ReadAll(res.Body)).To(BeEmpty())
		})

		DescribeTable("passes size and fit to the artwork service",
			func(query string, size int, square bool) {
				Expect(getImage("al-r1"+query, grant).StatusCode).To(Equal(http.StatusOK))
				Expect([]any{fa.gotSize, fa.gotSquare}).To(Equal([]any{size, square}))
			},
			Entry("original", "", 0, false),
			Entry("contain by default", "?size=100", 100, false),
			Entry("cover crops to a square", "?size=100&fit=cover", 100, true),
			Entry("cover without size is ignored", "?fit=cover", 0, false),
		)

		It("rejects an unknown fit", func() {
			Expect(getImage("al-r1?size=100&fit=stretch", grant).StatusCode).To(Equal(http.StatusBadRequest))
		})

		It("answers 404, never placeholder bytes, when the item has no image", func() {
			fa.err = artwork.ErrUnavailable
			res := getImage("al-r1", grant)
			Expect(res.StatusCode).To(Equal(http.StatusNotFound))
			Expect(res.Header.Get("Content-Type")).To(Equal(problemContentType))
		})

		It("answers 404 for an item in a library the caller cannot access, without reading its image", func() {
			userGrant := defaultLibraryUserGrant(ctx, api)
			Expect(getImage("al-r3", userGrant).StatusCode).To(Equal(http.StatusNotFound))
			Expect(getImage("dc-r3:1", userGrant).StatusCode).To(Equal(http.StatusNotFound))
			Expect(fa.calls).To(BeZero())
			Expect(getImage("al-r1", userGrant).StatusCode).To(Equal(http.StatusOK))
			Expect(getImage("al-r3", grant).StatusCode).To(Equal(http.StatusOK))
		})

		DescribeTable("answers 404 for an id API v1 does not serve",
			func(id string) {
				Expect(getImage(id, grant).StatusCode).To(Equal(http.StatusNotFound))
				Expect(fa.calls).To(BeZero())
			},
			Entry("unknown item", "al-nosuch"),
			Entry("unknown kind", "zz-r1"),
			Entry("not an artwork id", "r1"),
			Entry("a playlist", "pl-r1"),
			Entry("a malformed disc id", "dc-r1"),
		)

		Describe("with a media token", func() {
			var token string
			BeforeEach(func() {
				w := api.call(http.MethodPost, "/api/v1/auth/media-tokens", grant, nil)
				Expect(w.Code).To(Equal(http.StatusCreated), w.Body.String())
				var mt MediaTokenCreated
				decodeJSON(w, &mt)
				token = mt.Token
			})

			It("serves the image to access_token, with no Authorization header", func() {
				res := getImage("al-r1?size=100&access_token="+token, "")
				Expect(res.StatusCode).To(Equal(http.StatusOK))
				Expect(res.Header.Get("Cache-Control")).To(HavePrefix("private,"))
				Expect(io.ReadAll(res.Body)).To(Equal(pngBytes()))
			})

			It("is refused by any other operation, even in the Authorization header", func() {
				Expect(api.call(http.MethodGet, "/api/v1/releases/r1?access_token="+token, "", nil).Code).To(Equal(http.StatusUnauthorized))
				Expect(api.call(http.MethodGet, "/api/v1/releases/r1", token, nil).Code).To(Equal(http.StatusUnauthorized))
				Expect(api.call(http.MethodPost, "/api/v1/auth/media-tokens", token, nil).Code).To(Equal(http.StatusUnauthorized))
			})

			It("dies when its grant is revoked", func() {
				Expect(api.call(http.MethodPost, "/api/v1/auth/logout", grant, nil).Code).To(Equal(http.StatusOK))
				Expect(getImage("al-r1?access_token="+token, "").StatusCode).To(Equal(http.StatusUnauthorized))
			})

			It("is never confused with a grant secret in the query", func() {
				Expect(getImage("al-r1?access_token="+grant, "").StatusCode).To(Equal(http.StatusUnauthorized))
			})
		})

		It("requires the artwork scope", func() {
			readOnly := api.login([]string{"read"}).Secret
			res := getImage("al-r1", readOnly)
			Expect(res.StatusCode).To(Equal(http.StatusForbidden))
			Expect(res.Header.Get("WWW-Authenticate")).To(ContainSubstring(`scope="artwork"`))
		})
	})
})
