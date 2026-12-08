package deezer

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/navidrome/navidrome/core/agents"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("client", func() {
	var httpClient *fakeHttpClient
	var client *client

	BeforeEach(func() {
		httpClient = &fakeHttpClient{}
		client = newClient(httpClient, httpClient)
	})

	Describe("ArtistImages", func() {
		It("returns artist images from a successful request", func() {
			f, err := os.Open("tests/fixtures/deezer.search.artist.json")
			Expect(err).ToNot(HaveOccurred())
			httpClient.mock("https://api.deezer.com/search/artist", http.Response{Body: f, StatusCode: http.StatusOK})

			artists, err := client.searchArtists(GinkgoT().Context(), "Michael Jackson", 20)
			Expect(err).ToNot(HaveOccurred())
			Expect(artists).To(HaveLen(17))
			Expect(artists[0].Name).To(Equal("Michael Jackson"))
			Expect(artists[0].PictureXl).To(Equal("https://cdn-images.dzcdn.net/images/artist/97fae13b2b30e4aec2e8c9e0c7839d92/1000x1000-000000-80-0-0.jpg"))
		})

		It("fails if artist was not found", func() {
			httpClient.mock("https://api.deezer.com/search/artist", http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewBufferString(`{"data":[],"total":0}`)),
			})

			_, err := client.searchArtists(GinkgoT().Context(), "Michael Jackson", 20)
			Expect(err).To(MatchError(agents.ErrNotFound))
		})

		// Deezer answers 200 with no rate-limit headers when throttling, so this body is the only signal.
		It("reports an exhausted quota as a retryable error, not as a missing artist", func() {
			httpClient.mock("https://api.deezer.com/search/artist", http.Response{
				StatusCode: http.StatusOK,
				Body: io.NopCloser(bytes.NewBufferString(
					`{"error":{"type":"Exception","message":"Quota limit exceeded","code":4}}`)),
			})

			_, err := client.searchArtists(GinkgoT().Context(), "Michael Jackson", 20)
			Expect(err).To(HaveOccurred())
			Expect(err).ToNot(MatchError(agents.ErrNotFound),
				"a throttled lookup would otherwise settle the artist as having no image")
			Expect(errors.Is(err, agents.ErrRetryLater)).To(BeTrue())
			Expect(err.Error()).To(ContainSubstring("Quota limit exceeded"))
		})

		It("reports a non-quota body error as a plain error", func() {
			httpClient.mock("https://api.deezer.com/search/artist", http.Response{
				StatusCode: http.StatusOK,
				Body: io.NopCloser(bytes.NewBufferString(
					`{"error":{"type":"Exception","message":"Invalid query","code":100}}`)),
			})

			_, err := client.searchArtists(GinkgoT().Context(), "Michael Jackson", 20)
			Expect(err).To(HaveOccurred())
			Expect(err).ToNot(MatchError(agents.ErrNotFound))
			Expect(errors.Is(err, agents.ErrRetryLater)).To(BeFalse(),
				"only a throttle asks the caller to come back later")
		})
	})

	Describe("searchAlbums", func() {
		It("searches by artist and album with Deezer's field syntax", func() {
			var query url.Values
			client = newClient(httpDoerFunc(func(req *http.Request) (*http.Response, error) {
				query = req.URL.Query()
				return &http.Response{StatusCode: http.StatusOK,
					Body: io.NopCloser(bytes.NewBufferString(`{"data":[{"id":2,"title":"OK Computer","artist":{"name":"Radiohead"}}]}`))}, nil
			}), httpClient)

			albums, err := client.searchAlbums(GinkgoT().Context(), "Radiohead", "OK Computer", 25)

			Expect(err).ToNot(HaveOccurred())
			Expect(query.Get("q")).To(Equal(`artist:"Radiohead" album:"OK Computer"`))
			Expect(query.Get("limit")).To(Equal("25"))
			Expect(albums).To(HaveLen(1))
			Expect(albums[0].Artist.Name).To(Equal("Radiohead"))
		})
	})

	Describe("isPlaceholderImage", func() {
		const imageURL = "https://cdn-images.dzcdn.net/images/cover/243a9b8bb06bcf8d2d3805f3c67be788/1000x1000-000000-80-0-0.jpg"

		It("reports a redirect to the empty image id as a placeholder", func() {
			httpClient.mock(imageURL, placeholderRedirect("cover"))

			placeholder, err := client.isPlaceholderImage(GinkgoT().Context(), imageURL)

			Expect(err).ToNot(HaveOccurred())
			Expect(placeholder).To(BeTrue())
			Expect(httpClient.lastRequest.Method).To(Equal(http.MethodHead))
		})

		It("reports a directly served image as real", func() {
			httpClient.mock(imageURL, http.Response{StatusCode: http.StatusOK, Body: http.NoBody})

			placeholder, err := client.isPlaceholderImage(GinkgoT().Context(), imageURL)

			Expect(err).ToNot(HaveOccurred())
			Expect(placeholder).To(BeFalse())
			Expect(httpClient.lastRequest.Method).To(Equal(http.MethodHead))
		})

		It("fails on a redirect elsewhere, which proves neither a real image nor a placeholder", func() {
			httpClient.mock(imageURL, http.Response{
				StatusCode: http.StatusFound,
				Header:     http.Header{"Location": []string{"/images/cover/0123456789abcdef0123456789abcdef/1000x1000.jpg"}},
				Body:       http.NoBody,
			})

			_, err := client.isPlaceholderImage(GinkgoT().Context(), imageURL)

			Expect(err).To(HaveOccurred())
		})

		It("fails when the CDN answers with an error status", func() {
			httpClient.mock(imageURL, http.Response{StatusCode: http.StatusInternalServerError, Body: http.NoBody})

			_, err := client.isPlaceholderImage(GinkgoT().Context(), imageURL)

			Expect(err).To(HaveOccurred())
			Expect(err).ToNot(MatchError(agents.ErrRetryLater))
		})

		DescribeTable("asks to retry later when the CDN throttles or is unavailable",
			func(status int) {
				httpClient.mock(imageURL, http.Response{StatusCode: status, Body: http.NoBody})

				_, err := client.isPlaceholderImage(GinkgoT().Context(), imageURL)

				Expect(err).To(MatchError(agents.ErrRetryLater))
			},
			Entry("429", http.StatusTooManyRequests),
			Entry("503", http.StatusServiceUnavailable),
		)

		It("fails when the request cannot be sent", func() {
			client = newClient(httpClient, httpDoerFunc(func(*http.Request) (*http.Response, error) {
				return nil, errors.New("connection refused")
			}))

			_, err := client.isPlaceholderImage(GinkgoT().Context(), imageURL)

			Expect(err).To(MatchError(ContainSubstring("connection refused")))
		})
	})

	Describe("TopTracks", func() {
		It("returns top tracks with artist and album info from a successful request", func() {
			f, err := os.Open("tests/fixtures/deezer.artist.top.json")
			Expect(err).ToNot(HaveOccurred())
			httpClient.mock("https://api.deezer.com/artist/27/top", http.Response{Body: f, StatusCode: http.StatusOK})

			tracks, err := client.getTopTracks(GinkgoT().Context(), 27, 5)
			Expect(err).ToNot(HaveOccurred())
			Expect(tracks).To(HaveLen(5))

			// Verify first track has all expected fields
			Expect(tracks[0].Title).To(Equal("Instant Crush (feat. Julian Casablancas)"))
			Expect(tracks[0].Artist.Name).To(Equal("Daft Punk"))
			Expect(tracks[0].Album.Title).To(Equal("Random Access Memories"))

			// Verify second track
			Expect(tracks[1].Title).To(Equal("One More Time"))
			Expect(tracks[1].Artist.Name).To(Equal("Daft Punk"))
			Expect(tracks[1].Album.Title).To(Equal("Discovery"))
		})
	})

	Describe("ArtistBio", func() {
		BeforeEach(func() {
			// Mock the JWT token endpoint with a valid JWT that expires in 5 minutes
			testJWT := createTestJWT(5 * time.Minute)
			httpClient.mock("https://auth.deezer.com/login/anonymous", http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewBufferString(fmt.Sprintf(`{"jwt":"%s","refresh_token":""}`, testJWT))),
			})
		})

		It("returns artist bio from a successful request", func() {
			f, err := os.Open("tests/fixtures/deezer.artist.bio.en.json")
			Expect(err).ToNot(HaveOccurred())
			httpClient.mock("https://pipe.deezer.com/api", http.Response{Body: f, StatusCode: http.StatusOK})

			bio, err := client.getArtistBio(GinkgoT().Context(), 27, "en")
			Expect(err).ToNot(HaveOccurred())
			Expect(bio).To(ContainSubstring("Schoolmates Thomas and Guy-Manuel"))
			Expect(bio).ToNot(ContainSubstring("<p>"))
			Expect(bio).ToNot(ContainSubstring("</p>"))
		})

		It("uses the provided language", func() {
			f, err := os.Open("tests/fixtures/deezer.artist.bio.fr.json")
			Expect(err).ToNot(HaveOccurred())
			httpClient.mock("https://pipe.deezer.com/api", http.Response{Body: f, StatusCode: http.StatusOK})

			_, err = client.getArtistBio(GinkgoT().Context(), 27, "fr")
			Expect(err).ToNot(HaveOccurred())
			Expect(httpClient.lastRequest.Header.Get("Accept-Language")).To(Equal("fr"))
		})

		It("includes the JWT token in the request", func() {
			f, err := os.Open("tests/fixtures/deezer.artist.bio.en.json")
			Expect(err).ToNot(HaveOccurred())
			httpClient.mock("https://pipe.deezer.com/api", http.Response{Body: f, StatusCode: http.StatusOK})

			_, err = client.getArtistBio(GinkgoT().Context(), 27, "en")
			Expect(err).ToNot(HaveOccurred())
			// Verify that the Authorization header has the Bearer token format
			authHeader := httpClient.lastRequest.Header.Get("Authorization")
			Expect(authHeader).To(HavePrefix("Bearer "))
			Expect(len(authHeader)).To(BeNumerically(">", 20)) // JWT tokens are longer than 20 chars
		})

		It("handles GraphQL errors", func() {
			errorResponse := `{
				"data": {
					"artist": {
						"bio": {
							"full": ""
						}
					}
				},
				"errors": [
					{
						"message": "Artist not found"
					},
					{
						"message": "Invalid artist ID"
					}
				]
			}`
			httpClient.mock("https://pipe.deezer.com/api", http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewBufferString(errorResponse)),
			})

			_, err := client.getArtistBio(GinkgoT().Context(), 999, "en")
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("GraphQL error"))
			Expect(err.Error()).To(ContainSubstring("Artist not found"))
			Expect(err.Error()).To(ContainSubstring("Invalid artist ID"))
		})

		It("handles empty biography", func() {
			emptyBioResponse := `{
				"data": {
					"artist": {
						"bio": {
							"full": ""
						}
					}
				}
			}`
			httpClient.mock("https://pipe.deezer.com/api", http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewBufferString(emptyBioResponse)),
			})

			_, err := client.getArtistBio(GinkgoT().Context(), 27, "en")
			Expect(err).To(MatchError("deezer: biography not found"))
		})

		It("handles JWT token fetch failure", func() {
			httpClient.mock("https://auth.deezer.com/login/anonymous", http.Response{
				StatusCode: http.StatusInternalServerError,
				Body:       io.NopCloser(bytes.NewBufferString(`{"error":"Internal server error"}`)),
			})

			_, err := client.getArtistBio(GinkgoT().Context(), 27, "en")
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("failed to get JWT"))
		})

		It("handles JWT token that expires too soon", func() {
			// Create a JWT that expires in 30 seconds (less than the 1-minute buffer)
			expiredJWT := createTestJWT(30 * time.Second)
			httpClient.mock("https://auth.deezer.com/login/anonymous", http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(bytes.NewBufferString(fmt.Sprintf(`{"jwt":"%s","refresh_token":""}`, expiredJWT))),
			})

			_, err := client.getArtistBio(GinkgoT().Context(), 27, "en")
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("JWT token already expired or expires too soon"))
		})
	})
})

type httpDoerFunc func(*http.Request) (*http.Response, error)

func (f httpDoerFunc) Do(req *http.Request) (*http.Response, error) { return f(req) }

// placeholderRedirect is how Deezer's CDN answers for an image id that has no picture.
func placeholderRedirect(kind string) http.Response {
	return http.Response{
		StatusCode: http.StatusFound,
		Header:     http.Header{"Location": []string{"/images/" + kind + "/d41d8cd98f00b204e9800998ecf8427e/1000x1000-000000-80-0-0.jpg"}},
		Body:       http.NoBody,
	}
}

type fakeHttpClient struct {
	responses   map[string]*http.Response
	lastRequest *http.Request
}

func (c *fakeHttpClient) mock(url string, response http.Response) {
	if c.responses == nil {
		c.responses = make(map[string]*http.Response)
	}
	c.responses[url] = &response
}

func (c *fakeHttpClient) Do(req *http.Request) (*http.Response, error) {
	c.lastRequest = req
	u := req.URL
	u.RawQuery = ""
	if resp, ok := c.responses[u.String()]; ok {
		return resp, nil
	}
	Fail("URL not mocked: " + u.String())
	return nil, nil
}
