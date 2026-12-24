package deezer

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"time"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/core/agents"
	"github.com/navidrome/navidrome/model"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("deezerAgent", func() {
	var ctx context.Context

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		conf.Update(func(c *conf.Options) { c.Deezer.Enabled = true })
	})

	Describe("deezerConstructor", func() {
		It("probes images without following the CDN's redirect to the placeholder", func() {
			cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.Contains(r.URL.Path, emptyImagePath) {
					w.WriteHeader(http.StatusOK)
					return
				}
				http.Redirect(w, r, "/images/artist/d41d8cd98f00b204e9800998ecf8427e/1000x1000.jpg", http.StatusFound)
			}))
			DeferCleanup(cdn.Close)
			agent := deezerConstructor(struct{ model.DataStore }{}).(*deezerAgent)

			placeholder, err := agent.client.isPlaceholderImage(ctx, cdn.URL+"/images/artist/243a9b8bb06bcf8d2d3805f3c67be788/1000x1000.jpg")

			Expect(err).ToNot(HaveOccurred())
			Expect(placeholder).To(BeTrue())
		})
	})

	Describe("searchArtist", func() {
		var agent *deezerAgent
		var httpClient *fakeHttpClient

		BeforeEach(func() {
			httpClient = &fakeHttpClient{}
			agent = &deezerAgent{
				client: newClient(httpClient, httpClient),
			}
		})

		It("picks the exact-name match with the most fans when several share the name", func() {
			// Deezer RANKING order returns a low-popularity homonym first (see issue #5802)
			httpClient.mock("https://api.deezer.com/search/artist", http.Response{
				StatusCode: http.StatusOK,
				Body: io.NopCloser(bytes.NewBufferString(`{"data":[
					{"id":61045802,"name":"Queen","nb_fan":75},
					{"id":141954732,"name":"Queen","nb_fan":397},
					{"id":135041032,"name":"Queen(Ares)","nb_fan":133},
					{"id":183179807,"name":"Queen","nb_fan":53},
					{"id":412,"name":"Queen","nb_fan":12744378}
				],"total":5}`)),
			})

			artist, err := agent.searchArtist(ctx, "Queen")

			Expect(err).ToNot(HaveOccurred())
			Expect(artist.ID).To(Equal(412))
		})

		It("matches the name case-insensitively", func() {
			httpClient.mock("https://api.deezer.com/search/artist", http.Response{
				StatusCode: http.StatusOK,
				Body: io.NopCloser(bytes.NewBufferString(`{"data":[
					{"id":1,"name":"QUEEN","nb_fan":10},
					{"id":2,"name":"queen","nb_fan":20}
				],"total":2}`)),
			})

			artist, err := agent.searchArtist(ctx, "Queen")

			Expect(err).ToNot(HaveOccurred())
			Expect(artist.ID).To(Equal(2))
		})

		// The artwork worker settles an artist as "no image" on agents.ErrNotFound, so a throttled
		// lookup reaching that here would record a permanent absence.
		It("surfaces an exhausted quota instead of reporting the artist as not found", func() {
			httpClient.mock("https://api.deezer.com/search/artist", http.Response{
				StatusCode: http.StatusOK,
				Body: io.NopCloser(bytes.NewBufferString(
					`{"error":{"type":"Exception","message":"Quota limit exceeded","code":4}}`)),
			})

			_, err := agent.searchArtist(ctx, "Queen")

			Expect(err).To(HaveOccurred())
			Expect(err).ToNot(MatchError(agents.ErrNotFound))
			Expect(errors.Is(err, agents.ErrRetryLater)).To(BeTrue())
		})

		It("returns ErrNotFound when no result matches the name exactly", func() {
			httpClient.mock("https://api.deezer.com/search/artist", http.Response{
				StatusCode: http.StatusOK,
				Body: io.NopCloser(bytes.NewBufferString(`{"data":[
					{"id":1,"name":"Queens of the Stone Age","nb_fan":100}
				],"total":1}`)),
			})

			_, err := agent.searchArtist(ctx, "Queen")

			Expect(err).To(MatchError(agents.ErrNotFound))
		})
	})

	Describe("resolveArtist", func() {
		var agent *deezerAgent
		var httpClient *fakeHttpClient

		const eveMBID = "66bdd1c9-d1c5-40b7-a487-5061fffbd87d"

		BeforeEach(func() {
			httpClient = &fakeHttpClient{}
			agent = &deezerAgent{
				client: newClient(httpClient, httpClient),
			}
		})

		It("resolves via MusicBrainz Deezer link instead of the higher-fan homonym", func() {
			httpClient.mock("https://musicbrainz.org/ws/2/artist/"+eveMBID, http.Response{
				StatusCode: http.StatusOK,
				Body: io.NopCloser(bytes.NewBufferString(`{"relations":[
					{"url":{"resource":"https://open.spotify.com/artist/example"}},
					{"url":{"resource":"https://www.deezer.com/artist/69128312"}}
				]}`)),
			})
			httpClient.mock("https://api.deezer.com/artist/69128312", http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewBufferString(`{"id":69128312,"name":"Eve","nb_fan":70000}`)),
			})
			// Name search would have picked the US rapper (issue #6734).
			httpClient.mock("https://api.deezer.com/search/artist", http.Response{
				StatusCode: http.StatusOK,
				Body: io.NopCloser(bytes.NewBufferString(`{"data":[
					{"id":837,"name":"Eve","nb_fan":157000},
					{"id":69128312,"name":"Eve","nb_fan":70000}
				],"total":2}`)),
			})

			artist, err := agent.resolveArtist(ctx, "Eve", eveMBID)

			Expect(err).ToNot(HaveOccurred())
			Expect(artist.ID).To(Equal(69128312))
			Expect(httpClient.lastRequest.URL.Host).To(Equal("api.deezer.com"))
			Expect(httpClient.lastRequest.URL.Path).To(Equal("/artist/69128312"))
		})

		It("falls back to name search when the MBID has no Deezer relation", func() {
			httpClient.mock("https://musicbrainz.org/ws/2/artist/"+eveMBID, http.Response{
				StatusCode: http.StatusOK,
				Body: io.NopCloser(bytes.NewBufferString(`{"relations":[
					{"url":{"resource":"https://open.spotify.com/artist/example"}}
				]}`)),
			})
			httpClient.mock("https://api.deezer.com/search/artist", http.Response{
				StatusCode: http.StatusOK,
				Body: io.NopCloser(bytes.NewBufferString(`{"data":[
					{"id":412,"name":"Queen","nb_fan":12744378}
				],"total":1}`)),
			})

			artist, err := agent.resolveArtist(ctx, "Queen", eveMBID)

			Expect(err).ToNot(HaveOccurred())
			Expect(artist.ID).To(Equal(412))
			Expect(httpClient.lastRequest.URL.Path).To(Equal("/search/artist"))
		})

		It("falls back to name search when no MBID is provided", func() {
			httpClient.mock("https://api.deezer.com/search/artist", http.Response{
				StatusCode: http.StatusOK,
				Body: io.NopCloser(bytes.NewBufferString(`{"data":[
					{"id":412,"name":"Queen","nb_fan":12744378}
				],"total":1}`)),
			})

			artist, err := agent.resolveArtist(ctx, "Queen", "")

			Expect(err).ToNot(HaveOccurred())
			Expect(artist.ID).To(Equal(412))
		})
	})

	Describe("GetArtistImages", func() {
		var agent *deezerAgent
		var httpClient *fakeHttpClient

		BeforeEach(func() {
			httpClient = &fakeHttpClient{}
			agent = &deezerAgent{
				client: newClient(httpClient, httpClient),
			}
		})

		It("returns the real images when the artist has a picture", func() {
			httpClient.mock("https://api.deezer.com/search/artist", http.Response{
				StatusCode: http.StatusOK,
				Body: io.NopCloser(bytes.NewBufferString(`{"data":[
					{"id":412,"name":"Queen","nb_fan":12744378,
					 "picture_xl":"https://cdn-images.dzcdn.net/images/artist/abc/1000x1000-000000-80-0-0.jpg",
					 "picture_big":"https://cdn-images.dzcdn.net/images/artist/abc/500x500-000000-80-0-0.jpg"}
				],"total":1}`)),
			})
			httpClient.mock("https://cdn-images.dzcdn.net/images/artist/abc/1000x1000-000000-80-0-0.jpg",
				http.Response{StatusCode: http.StatusOK, Body: http.NoBody})

			images, err := agent.GetArtistImages(ctx, "", "Queen", "")

			Expect(err).ToNot(HaveOccurred())
			Expect(images).To(Equal([]agents.ExternalImage{
				{URL: "https://cdn-images.dzcdn.net/images/artist/abc/1000x1000-000000-80-0-0.jpg", Size: 1000},
				{URL: "https://cdn-images.dzcdn.net/images/artist/abc/500x500-000000-80-0-0.jpg", Size: 500},
			}))
		})

		It("returns ErrNotFound when the CDN redirects the picture to its placeholder", func() {
			// Deezer's real data for this artist: a non-empty image id that has no picture behind it.
			httpClient.mock("https://api.deezer.com/search/artist", http.Response{
				StatusCode: http.StatusOK,
				Body: io.NopCloser(bytes.NewBufferString(`{"data":[
					{"id":1,"name":"Adam Clayton","nb_fan":100,
					 "picture_xl":"https://cdn-images.dzcdn.net/images/artist/243a9b8bb06bcf8d2d3805f3c67be788/1000x1000-000000-80-0-0.jpg",
					 "picture_big":"https://cdn-images.dzcdn.net/images/artist/243a9b8bb06bcf8d2d3805f3c67be788/500x500-000000-80-0-0.jpg"}
				],"total":1}`)),
			})
			httpClient.mock("https://cdn-images.dzcdn.net/images/artist/243a9b8bb06bcf8d2d3805f3c67be788/1000x1000-000000-80-0-0.jpg",
				placeholderRedirect("artist"))

			images, err := agent.GetArtistImages(ctx, "", "Adam Clayton", "")

			Expect(err).To(MatchError(agents.ErrNotFound))
			Expect(images).To(BeEmpty())
		})

		It("returns ErrNotFound without probing when the picture has the empty image id", func() {
			httpClient.mock("https://api.deezer.com/search/artist", http.Response{
				StatusCode: http.StatusOK,
				Body: io.NopCloser(bytes.NewBufferString(`{"data":[
					{"id":1,"name":"Adam Clayton & Larry Mullen","nb_fan":100,
					 "picture_xl":"https://cdn-images.dzcdn.net/images/artist//1000x1000-000000-80-0-0.jpg",
					 "picture_big":"https://cdn-images.dzcdn.net/images/artist//500x500-000000-80-0-0.jpg"}
				],"total":1}`)),
			})

			_, err := agent.GetArtistImages(ctx, "", "Adam Clayton & Larry Mullen", "")

			Expect(err).To(MatchError(agents.ErrNotFound))
		})

		It("returns ErrNotFound without probing when the artist has no picture URLs", func() {
			httpClient.mock("https://api.deezer.com/search/artist", http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewBufferString(`{"data":[{"id":412,"name":"Queen","nb_fan":1}],"total":1}`)),
			})

			_, err := agent.GetArtistImages(ctx, "", "Queen", "")

			Expect(err).To(MatchError(agents.ErrNotFound))
		})
	})

	Describe("GetAlbumImages", func() {
		var agent *deezerAgent
		var httpClient *fakeHttpClient
		const coverID = "2f4a5ea6ffb6f1d6ee8b8c4b9cc0e6a5"
		cover := func(size string) string {
			return "https://cdn-images.dzcdn.net/images/cover/" + coverID + "/" + size + "-000000-80-0-0.jpg"
		}
		okComputer := `{"id":2,"title":"OK Computer","artist":{"id":399,"name":"Radiohead"},
			"cover_xl":"` + cover("1000x1000") + `","cover_big":"` + cover("500x500") + `",
			"cover_medium":"` + cover("250x250") + `","cover_small":"` + cover("56x56") + `"}`
		mockSearch := func(albums ...string) {
			httpClient.mock("https://api.deezer.com/search/album", http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewBufferString(`{"data":[` + strings.Join(albums, ",") + `]}`)),
			})
		}

		BeforeEach(func() {
			httpClient = &fakeHttpClient{}
			agent = &deezerAgent{
				client: newClient(httpClient, httpClient),
			}
		})

		It("returns every cover size of the album whose title and artist match exactly", func() {
			mockSearch(`{"id":1,"title":"OK Computer OKNOTOK 1997 2017","artist":{"id":399,"name":"Radiohead"},
				"cover_xl":"https://cdn-images.dzcdn.net/images/cover/oknotok/1000x1000-000000-80-0-0.jpg"}`, okComputer)
			httpClient.mock(cover("1000x1000"), http.Response{StatusCode: http.StatusOK, Body: http.NoBody})

			images, err := agent.GetAlbumImages(ctx, "ok computer", "RADIOHEAD", "")

			Expect(err).ToNot(HaveOccurred())
			Expect(images).To(Equal([]agents.ExternalImage{
				{URL: cover("1000x1000"), Size: 1000},
				{URL: cover("500x500"), Size: 500},
				{URL: cover("250x250"), Size: 250},
				{URL: cover("56x56"), Size: 56},
			}))
		})

		It("matches Deezer's typographic punctuation against the cleared names the caller sends", func() {
			mockSearch(`{"id":4,"title":"Don’t Stop","artist":{"id":6,"name":"Guns N’ Roses"},
				"cover_xl":"` + cover("1000x1000") + `"}`)
			httpClient.mock(cover("1000x1000"), http.Response{StatusCode: http.StatusOK, Body: http.NoBody})

			images, err := agent.GetAlbumImages(ctx, "Don't Stop", "Guns N' Roses", "")

			Expect(err).ToNot(HaveOccurred())
			Expect(images).To(Equal([]agents.ExternalImage{{URL: cover("1000x1000"), Size: 1000}}))
		})

		It("returns ErrNotFound when only another artist has an album with that title", func() {
			mockSearch(`{"id":3,"title":"OK Computer","artist":{"id":5,"name":"Radiohead Tribute Band"},
				"cover_xl":"https://cdn-images.dzcdn.net/images/cover/tribute/1000x1000-000000-80-0-0.jpg"}`)

			_, err := agent.GetAlbumImages(ctx, "OK Computer", "Radiohead", "")

			Expect(err).To(MatchError(agents.ErrNotFound))
		})

		It("returns ErrNotFound when the search finds nothing", func() {
			mockSearch()

			_, err := agent.GetAlbumImages(ctx, "OK Computer", "Radiohead", "")

			Expect(err).To(MatchError(agents.ErrNotFound))
		})

		It("returns ErrNotFound when the CDN redirects the cover to its placeholder", func() {
			mockSearch(okComputer)
			httpClient.mock(cover("1000x1000"), placeholderRedirect("cover"))

			images, err := agent.GetAlbumImages(ctx, "OK Computer", "Radiohead", "")

			Expect(err).To(MatchError(agents.ErrNotFound))
			Expect(images).To(BeEmpty())
		})

		It("surfaces an exhausted quota as retryable instead of reporting the album as not found", func() {
			httpClient.mock("https://api.deezer.com/search/album", http.Response{
				StatusCode: http.StatusOK,
				Body: io.NopCloser(bytes.NewBufferString(
					`{"error":{"type":"Exception","message":"Quota limit exceeded","code":4}}`)),
			})

			_, err := agent.GetAlbumImages(ctx, "OK Computer", "Radiohead", "")

			Expect(err).ToNot(MatchError(agents.ErrNotFound))
			Expect(errors.Is(err, agents.ErrRetryLater)).To(BeTrue())
		})
	})

	Describe("GetArtistBiography - Language Fallback", func() {
		var agent *deezerAgent
		var httpClient *langAwareHttpClient

		BeforeEach(func() {
			httpClient = newLangAwareHttpClient()

			// Mock search artist (returns Michael Jackson)
			fSearch, _ := os.Open("tests/fixtures/deezer.search.artist.json")
			httpClient.searchResponse = &http.Response{Body: fSearch, StatusCode: http.StatusOK}

			// Mock JWT token
			testJWT := createTestJWT(5 * time.Minute)
			httpClient.jwtResponse = &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewBufferString(fmt.Sprintf(`{"jwt":"%s","refresh_token":""}`, testJWT))),
			}
		})

		setupAgent := func(languages []string) {
			conf.Update(func(c *conf.Options) { c.Deezer.Languages = languages })
			agent = &deezerAgent{
				client:    newClient(httpClient, httpClient),
				languages: languages,
			}
		}

		It("returns content in first language when available (1 bio API call)", func() {
			setupAgent([]string{"fr", "en"})

			// French biography available
			fFr, _ := os.Open("tests/fixtures/deezer.artist.bio.fr.json")
			httpClient.bioResponses["fr"] = &http.Response{Body: fFr, StatusCode: http.StatusOK}

			bio, err := agent.GetArtistBiography(ctx, "", "Michael Jackson", "")

			Expect(err).ToNot(HaveOccurred())
			Expect(bio).To(ContainSubstring("Guy-Manuel de Homem Christo et Thomas Bangalter"))
			Expect(httpClient.bioRequestCount).To(Equal(1))
			Expect(httpClient.bioRequests[0].Header.Get("Accept-Language")).To(Equal("fr"))
		})

		It("falls back to second language when first returns empty (2 bio API calls)", func() {
			setupAgent([]string{"ja", "en"})

			// Japanese returns empty biography
			fJa, _ := os.Open("tests/fixtures/deezer.artist.bio.empty.json")
			httpClient.bioResponses["ja"] = &http.Response{Body: fJa, StatusCode: http.StatusOK}
			// English returns full biography
			fEn, _ := os.Open("tests/fixtures/deezer.artist.bio.en.json")
			httpClient.bioResponses["en"] = &http.Response{Body: fEn, StatusCode: http.StatusOK}

			bio, err := agent.GetArtistBiography(ctx, "", "Michael Jackson", "")

			Expect(err).ToNot(HaveOccurred())
			Expect(bio).To(ContainSubstring("Schoolmates Thomas and Guy-Manuel"))
			Expect(httpClient.bioRequestCount).To(Equal(2))
			Expect(httpClient.bioRequests[0].Header.Get("Accept-Language")).To(Equal("ja"))
			Expect(httpClient.bioRequests[1].Header.Get("Accept-Language")).To(Equal("en"))
		})

		It("returns ErrNotFound when all languages return empty", func() {
			setupAgent([]string{"ja", "xx"})

			// Both languages return empty biography
			fJa, _ := os.Open("tests/fixtures/deezer.artist.bio.empty.json")
			httpClient.bioResponses["ja"] = &http.Response{Body: fJa, StatusCode: http.StatusOK}
			fXx, _ := os.Open("tests/fixtures/deezer.artist.bio.empty.json")
			httpClient.bioResponses["xx"] = &http.Response{Body: fXx, StatusCode: http.StatusOK}

			_, err := agent.GetArtistBiography(ctx, "", "Michael Jackson", "")

			Expect(err).To(MatchError(agents.ErrNotFound))
			Expect(httpClient.bioRequestCount).To(Equal(2))
		})
	})
})

// langAwareHttpClient is a mock HTTP client that returns different responses based on the Accept-Language header
type langAwareHttpClient struct {
	searchResponse  *http.Response
	jwtResponse     *http.Response
	bioResponses    map[string]*http.Response
	bioRequests     []*http.Request
	bioRequestCount int
}

func newLangAwareHttpClient() *langAwareHttpClient {
	return &langAwareHttpClient{
		bioResponses: make(map[string]*http.Response),
		bioRequests:  make([]*http.Request, 0),
	}
}

func (c *langAwareHttpClient) Do(req *http.Request) (*http.Response, error) {
	// Handle search artist request
	if req.URL.Host == "api.deezer.com" && req.URL.Path == "/search/artist" {
		if c.searchResponse != nil {
			return c.searchResponse, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(bytes.NewBufferString(`{"data":[],"total":0}`)),
		}, nil
	}

	// Handle JWT token request
	if req.URL.Host == "auth.deezer.com" && req.URL.Path == "/login/anonymous" {
		if c.jwtResponse != nil {
			return c.jwtResponse, nil
		}
		return &http.Response{
			StatusCode: http.StatusInternalServerError,
			Body:       io.NopCloser(bytes.NewBufferString(`{"error":"no mock"}`)),
		}, nil
	}

	// Handle bio request (GraphQL API)
	if req.URL.Host == "pipe.deezer.com" && req.URL.Path == "/api" {
		c.bioRequestCount++
		c.bioRequests = append(c.bioRequests, req)
		lang := req.Header.Get("Accept-Language")
		if resp, ok := c.bioResponses[lang]; ok {
			return resp, nil
		}
		// Return empty bio by default
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(bytes.NewBufferString(`{"data":{"artist":{"bio":{"full":""}}}}`)),
		}, nil
	}

	Fail("URL not mocked: " + req.URL.String())
	return nil, nil
}
