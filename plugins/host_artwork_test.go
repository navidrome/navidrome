package plugins

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"strings"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/core/auth"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("ArtworkService", Ordered, func() {
	var (
		manager *Manager
		tmpDir  string
	)

	BeforeAll(func() {
		var err error
		tmpDir, err = os.MkdirTemp("", "artwork-test-*")
		Expect(err).ToNot(HaveOccurred())

		// Setup config
		DeferCleanup(conf.SnapshotConfig())
		conf.Update(func(c *conf.Options) {
			c.Plugins.Enabled = true
			c.Plugins.Folder = conf.NewDir(tmpDir)
			c.Plugins.AutoReload = false
		})

		dataStore := newTestDataStore(installTestPlugins(tmpDir, "test-artwork"+PackageExtension)...)
		// Initialize auth (required for token generation)
		auth.Init(GinkgoT().Context(), dataStore)

		// Create and start manager
		manager = &Manager{
			plugins:        make(map[string]*plugin),
			ds:             dataStore,
			subsonicRouter: http.NotFoundHandler(),
		}
		err = manager.Start(GinkgoT().Context())
		Expect(err).ToNot(HaveOccurred())

		DeferCleanup(func(ctx SpecContext) {
			_ = manager.Stop(ctx)
			_ = os.RemoveAll(tmpDir)
		})
	})

	Describe("Artwork URL Generation", func() {
		type testArtworkInput struct {
			ArtworkType string `json:"artwork_type"`
			ID          string `json:"id"`
			Size        int32  `json:"size"`
		}
		type testArtworkOutput struct {
			URL   string  `json:"url,omitempty"`
			Error *string `json:"error,omitempty"`
		}

		callTestArtwork := func(ctx context.Context, artworkType, id string, size int32) (string, error) {
			manager.mu.RLock()
			p := manager.plugins["test-artwork"]
			manager.mu.RUnlock()

			instance, err := p.instance(ctx)
			if err != nil {
				return "", err
			}
			defer instance.Close(ctx)

			input := testArtworkInput{
				ArtworkType: artworkType,
				ID:          id,
				Size:        size,
			}
			inputBytes, err := json.Marshal(input)
			if err != nil {
				return "", err
			}
			_, outputBytes, err := instance.CallWithContext(ctx, "nd_test_artwork", inputBytes)
			if err != nil {
				return "", err
			}

			var output testArtworkOutput
			if err := json.Unmarshal(outputBytes, &output); err != nil {
				return "", err
			}
			if output.Error != nil {
				return "", Errorf(*output.Error)
			}
			return output.URL, nil
		}

		DescribeTable("should generate an artwork URL for each type",
			func(artworkType, id string, kind model.Kind) {
				url, err := callTestArtwork(GinkgoT().Context(), artworkType, id, 0)
				Expect(err).ToNot(HaveOccurred())
				Expect(url).To(ContainSubstring("/img/"))
				Expect(url).ToNot(ContainSubstring("size="))

				artID := decodeArtworkURL(url)
				Expect(artID.Kind).To(Equal(kind))
				Expect(artID.ID).To(Equal(id))
			},
			Entry("artist", "artist", "ar-123", model.KindArtistArtwork),
			Entry("album", "album", "al-456", model.KindAlbumArtwork),
			Entry("track", "track", "mf-789", model.KindMediaFileArtwork),
			Entry("playlist", "playlist", "pl-abc", model.KindPlaylistArtwork),
		)

		It("should include size parameter when specified", func() {
			url, err := callTestArtwork(GinkgoT().Context(), "album", "al-456", 300)
			Expect(err).ToNot(HaveOccurred())
			Expect(url).To(ContainSubstring("size=300"))

			artID := decodeArtworkURL(url)
			Expect(artID.Kind).To(Equal(model.KindAlbumArtwork))
			Expect(artID.ID).To(Equal("al-456"))
		})

		It("uses the address of the request that triggered the plugin", func() {
			ctx := request.WithServerAddress(GinkgoT().Context(), "https", "music.example.com")

			url, err := callTestArtwork(ctx, "track", "mf-789", 300)
			Expect(err).ToNot(HaveOccurred())
			Expect(url).To(HavePrefix("https://music.example.com/share/img/"))
		})

		It("should handle unknown artwork type", func() {
			_, err := callTestArtwork(GinkgoT().Context(), "unknown", "id-123", 0)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("unknown artwork type"))
		})
	})
})

// Errorf returns an error with format as its text. It ignores args.
func Errorf(format string, args ...any) error {
	return &errorString{s: format}
}

type errorString struct {
	s string
}

func (e *errorString) Error() string {
	return e.s
}

// decodeArtworkURL extracts and decodes the JWT token from an artwork URL,
// returning the parsed ArtworkID. Panics on error (test helper).
func decodeArtworkURL(artworkURL string) model.ArtworkID {
	// URL format: http://localhost/share/img/<token>?size=...
	// Extract token from path after /img/
	idx := strings.Index(artworkURL, "/img/")
	Expect(idx).To(BeNumerically(">=", 0), "URL should contain /img/")

	tokenPart := artworkURL[idx+5:] // skip "/img/"
	// Remove query string if present
	if qIdx := strings.Index(tokenPart, "?"); qIdx >= 0 {
		tokenPart = tokenPart[:qIdx]
	}

	// Decode JWT token
	token, err := auth.PublicTokenAuth.Decode(tokenPart)
	Expect(err).ToNot(HaveOccurred(), "Failed to decode JWT token")

	c := auth.ClaimsFromToken(token)

	id := c.ID
	Expect(id).ToNot(BeEmpty(), "Token should contain 'id' claim")

	artID, err := model.ParseArtworkID(id)
	Expect(err).ToNot(HaveOccurred(), "Failed to parse artwork ID from token")

	return artID
}
