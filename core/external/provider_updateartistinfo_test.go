package external_test

import (
	"context"
	"errors"
	"time"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/core/agents"
	"github.com/navidrome/navidrome/core/external"
	"github.com/navidrome/navidrome/core/matcher"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/persistence"
	"github.com/navidrome/navidrome/persistence/persistencetest"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/stretchr/testify/mock"
)

func init() {
	log.SetLevel(log.LevelDebug)
}

var _ = Describe("Provider - UpdateArtistInfo", func() {
	var (
		ctx context.Context
		p   external.Provider
		ds  model.DataStore
		ag  *mockAgents
	)

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		conf.Update(func(c *conf.Options) { c.DevArtistInfoTimeToLive = 1 * time.Hour })
		ds = persistence.New(db.Db())
		ag = new(mockAgents)
		p = external.NewProvider(ctx, ds, ag, matcher.New(ds), &fakeBroker{})
	})

	It("returns error when artist is not found", func() {
		artist, err := p.UpdateArtistInfo(ctx, "ar-not-found", 10, false)

		Expect(err).To(MatchError(model.ErrNotFound))
		Expect(artist).To(BeNil())
	})

	It("populates info when artist exists but has no external info", func() {
		originalArtist := &model.Artist{
			ID:   "ar-existing",
			Name: "Test Artist",
		}

		expectedMBID := "mbid-artist-123"
		expectedBio := "Artist Bio"
		expectedURL := "http://artist.url"
		expectedImages := []agents.ExternalImage{
			{URL: "http://large.jpg", Size: 300},
			{URL: "http://medium.jpg", Size: 200},
			{URL: "http://small.jpg", Size: 100},
		}
		rawSimilar := []agents.Artist{
			{Name: "Similar Artist 1", MBID: "mbid-similar-1"},
			{Name: "Similar Artist 2", MBID: "mbid-similar-2"},
			{Name: "Similar Artist 3", MBID: "mbid-similar-3"},
		}
		similarInDS := model.Artist{ID: "ar-similar-2", Name: "Similar Artist 2"}

		ag.On("GetArtistMBID", ctx, "ar-existing", "Test Artist").Return(expectedMBID, nil).Once()
		ag.On("GetArtistImages", ctx, "ar-existing", "Test Artist", expectedMBID).Return(expectedImages, nil).Once()
		ag.On("GetArtistBiography", ctx, "ar-existing", "Test Artist", expectedMBID).Return(expectedBio, nil).Once()
		ag.On("GetArtistURL", ctx, "ar-existing", "Test Artist", expectedMBID).Return(expectedURL, nil).Once()
		ag.On("GetSimilarArtists", ctx, "ar-existing", "Test Artist", expectedMBID, 100).Return(rawSimilar, nil).Once()

		persistencetest.PutArtists(ctx, ds, model.DefaultLibraryID, *originalArtist, similarInDS)

		updatedArtist, err := p.UpdateArtistInfo(ctx, "ar-existing", 10, false)

		Expect(err).NotTo(HaveOccurred())
		Expect(updatedArtist).NotTo(BeNil())
		Expect(updatedArtist.ID).To(Equal("ar-existing"))
		Expect(updatedArtist.MbzArtistID).To(Equal(expectedMBID))
		Expect(updatedArtist.Biography).To(Equal("Artist Bio"))
		Expect(updatedArtist.ExternalUrl).To(Equal(expectedURL))
		Expect(updatedArtist.LargeImageUrl).To(Equal("http://large.jpg"))
		Expect(updatedArtist.MediumImageUrl).To(Equal("http://medium.jpg"))
		Expect(updatedArtist.SmallImageUrl).To(Equal("http://small.jpg"))
		Expect(updatedArtist.ExternalInfoUpdatedAt).NotTo(BeNil())
		Expect(*updatedArtist.ExternalInfoUpdatedAt).To(BeTemporally("~", time.Now(), time.Second))

		Expect(updatedArtist.SimilarArtists).To(HaveLen(1))
		Expect(updatedArtist.SimilarArtists[0].ID).To(Equal("ar-similar-2"))
		Expect(updatedArtist.SimilarArtists[0].Name).To(Equal("Similar Artist 2"))

		stored, err := ds.Artist().Get(ctx, "ar-existing")
		Expect(err).NotTo(HaveOccurred())
		Expect(stored.Biography).To(Equal("Artist Bio"))
		Expect(stored.LargeImageUrl).To(Equal("http://large.jpg"))
		Expect(stored.ExternalInfoUpdatedAt).NotTo(BeNil())
		Expect(stored.SimilarArtists).To(HaveLen(3), "the stored list keeps similar artists missing from the library")
		Expect(stored.SimilarArtists[0].ID).To(Equal("ar-similar-2"))
		Expect(external.QueuedArtistRefreshes(p)).To(BeZero(), "freshly fetched info must not be refreshed again")

		ag.AssertExpectations(GinkgoT())
	})

	// Stamping a throttled round would cache the empty result for the whole TTL.
	It("does not stamp ExternalInfoUpdatedAt when the agents are throttled", func() {
		originalArtist := &model.Artist{ID: "ar-throttled", Name: "Throttled Artist"}
		persistencetest.PutArtists(ctx, ds, model.DefaultLibraryID, *originalArtist)

		ag.On("GetArtistMBID", ctx, "ar-throttled", "Throttled Artist").Return("", agents.ErrRetryLater).Once()
		ag.On("GetArtistImages", ctx, "ar-throttled", "Throttled Artist", "").Return(nil, agents.ErrRetryLater).Once()
		ag.On("GetArtistBiography", ctx, "ar-throttled", "Throttled Artist", "").Return("", agents.ErrRetryLater).Once()
		ag.On("GetArtistURL", ctx, "ar-throttled", "Throttled Artist", "").Return("", agents.ErrRetryLater).Once()
		ag.On("GetSimilarArtists", ctx, "ar-throttled", "Throttled Artist", "", 100).Return(nil, agents.ErrRetryLater).Once()

		updatedArtist, err := p.UpdateArtistInfo(ctx, "ar-throttled", 10, false)

		Expect(err).ToNot(HaveOccurred())
		Expect(updatedArtist).NotTo(BeNil())
		Expect(updatedArtist.ExternalInfoUpdatedAt).To(BeNil())
		ag.AssertExpectations(GinkgoT())
	})

	It("preserves decoded plain text in biography storage", func() {
		originalArtist := &model.Artist{
			ID:   "ar-encoded-bio",
			Name: "Encoded Bio Artist",
		}
		persistencetest.PutArtists(ctx, ds, model.DefaultLibraryID, *originalArtist)

		expectedMBID := "mbid-encoded-bio"
		expectedBio := "R&amp;B"

		ag.On("GetArtistMBID", ctx, "ar-encoded-bio", "Encoded Bio Artist").Return(expectedMBID, nil).Once()
		ag.On("GetArtistImages", ctx, "ar-encoded-bio", "Encoded Bio Artist", expectedMBID).Return(nil, nil).Maybe()
		ag.On("GetArtistBiography", ctx, "ar-encoded-bio", "Encoded Bio Artist", expectedMBID).Return(expectedBio, nil).Once()
		ag.On("GetArtistURL", ctx, "ar-encoded-bio", "Encoded Bio Artist", expectedMBID).Return("", nil).Maybe()
		ag.On("GetSimilarArtists", ctx, "ar-encoded-bio", "Encoded Bio Artist", expectedMBID, 100).Return(nil, nil).Maybe()

		updatedArtist, err := p.UpdateArtistInfo(ctx, "ar-encoded-bio", 10, false)

		Expect(err).NotTo(HaveOccurred())
		Expect(updatedArtist).NotTo(BeNil())
		Expect(updatedArtist.Biography).To(Equal("R&B"))
	})

	It("keeps the line breaks of the biography", func() {
		persistencetest.PutArtists(ctx, ds, model.DefaultLibraryID, model.Artist{ID: "ar-paragraphs", Name: "Paragraphs Artist"})

		ag.On("GetArtistMBID", ctx, "ar-paragraphs", "Paragraphs Artist").Return("", nil).Maybe()
		ag.On("GetArtistImages", ctx, "ar-paragraphs", "Paragraphs Artist", "").Return(nil, nil).Maybe()
		ag.On("GetArtistBiography", ctx, "ar-paragraphs", "Paragraphs Artist", "").Return("One.\n\nTwo.", nil).Once()
		ag.On("GetArtistURL", ctx, "ar-paragraphs", "Paragraphs Artist", "").Return("", nil).Maybe()
		ag.On("GetSimilarArtists", ctx, "ar-paragraphs", "Paragraphs Artist", "", 100).Return(nil, nil).Maybe()

		updatedArtist, err := p.UpdateArtistInfo(ctx, "ar-paragraphs", 10, false)

		Expect(err).NotTo(HaveOccurred())
		Expect(updatedArtist.Biography).To(Equal("One.\n\nTwo."))
	})

	It("returns cached info when artist exists and info is not expired", func() {
		now := time.Now().Truncate(time.Millisecond) // as stored
		originalArtist := &model.Artist{
			ID:                    "ar-cached",
			Name:                  "Cached Artist",
			MbzArtistID:           "mbid-cached",
			ExternalUrl:           "http://cached.url",
			Biography:             "Cached Bio",
			LargeImageUrl:         "http://cached_large.jpg",
			ExternalInfoUpdatedAt: new(now.Add(-conf.Server().DevArtistInfoTimeToLive / 2)),
			SimilarArtists: model.Artists{
				{ID: "ar-similar-present", Name: "Similar Present"},
				{ID: "ar-similar-absent", Name: "Similar Absent"},
			},
		}
		similarInDS := model.Artist{ID: "ar-similar-present", Name: "Similar Present Updated"}
		persistencetest.PutArtists(ctx, ds, model.DefaultLibraryID, *originalArtist, similarInDS)

		updatedArtist, err := p.UpdateArtistInfo(ctx, "ar-cached", 5, false)

		Expect(err).NotTo(HaveOccurred())
		Expect(updatedArtist).NotTo(BeNil())
		Expect(updatedArtist.ID).To(Equal(originalArtist.ID))
		Expect(updatedArtist.Name).To(Equal(originalArtist.Name))
		Expect(updatedArtist.MbzArtistID).To(Equal(originalArtist.MbzArtistID))
		Expect(updatedArtist.ExternalUrl).To(Equal(originalArtist.ExternalUrl))
		Expect(updatedArtist.Biography).To(Equal(originalArtist.Biography))
		Expect(updatedArtist.LargeImageUrl).To(Equal(originalArtist.LargeImageUrl))
		Expect(*updatedArtist.ExternalInfoUpdatedAt).To(BeTemporally("==", *originalArtist.ExternalInfoUpdatedAt))

		Expect(updatedArtist.SimilarArtists).To(HaveLen(1))
		Expect(updatedArtist.SimilarArtists[0].ID).To(Equal(similarInDS.ID))
		Expect(updatedArtist.SimilarArtists[0].Name).To(Equal(similarInDS.Name))
	})

	It("returns cached info and triggers background refresh when info is expired", func() {
		now := time.Now().Truncate(time.Millisecond) // as stored
		expiredTime := now.Add(-conf.Server().DevArtistInfoTimeToLive * 2)
		originalArtist := &model.Artist{
			ID:                    "ar-expired",
			Name:                  "Expired Artist",
			ExternalInfoUpdatedAt: new(expiredTime),
			SimilarArtists: model.Artists{
				{ID: "ar-exp-similar", Name: "Expired Similar"},
			},
		}
		similarInDS := model.Artist{ID: "ar-exp-similar", Name: "Expired Similar Updated"}
		persistencetest.PutArtists(ctx, ds, model.DefaultLibraryID, *originalArtist, similarInDS)

		updatedArtist, err := p.UpdateArtistInfo(ctx, "ar-expired", 5, false)

		Expect(err).NotTo(HaveOccurred())
		Expect(external.QueuedArtistRefreshes(p)).To(Equal(1))
		Expect(updatedArtist).NotTo(BeNil())
		Expect(updatedArtist.ID).To(Equal(originalArtist.ID))
		Expect(updatedArtist.Name).To(Equal(originalArtist.Name))
		Expect(*updatedArtist.ExternalInfoUpdatedAt).To(BeTemporally("==", *originalArtist.ExternalInfoUpdatedAt))

		Expect(updatedArtist.SimilarArtists).To(HaveLen(1))
		Expect(updatedArtist.SimilarArtists[0].ID).To(Equal(similarInDS.ID))
		Expect(updatedArtist.SimilarArtists[0].Name).To(Equal(similarInDS.Name))
	})

	It("includes non-present similar artists when includeNotPresent is true", func() {
		now := time.Now()
		originalArtist := &model.Artist{
			ID:                    "ar-similar-test",
			Name:                  "Similar Test Artist",
			ExternalInfoUpdatedAt: new(now.Add(-conf.Server().DevArtistInfoTimeToLive / 2)),
			SimilarArtists: model.Artists{
				{ID: "ar-sim-present", Name: "Similar Present"},
				{ID: "", Name: "Similar Absent Raw"},
				{ID: "ar-sim-absent-lookup", Name: "Similar Absent Lookup"},
			},
		}
		similarInDS := model.Artist{ID: "ar-sim-present", Name: "Similar Present Updated"}
		persistencetest.PutArtists(ctx, ds, model.DefaultLibraryID, *originalArtist, similarInDS)

		updatedArtist, err := p.UpdateArtistInfo(ctx, "ar-similar-test", 5, true)

		Expect(err).NotTo(HaveOccurred())
		Expect(updatedArtist).NotTo(BeNil())

		Expect(updatedArtist.SimilarArtists).To(HaveLen(3))
		Expect(updatedArtist.SimilarArtists[0].ID).To(Equal(similarInDS.ID))
		Expect(updatedArtist.SimilarArtists[0].Name).To(Equal(similarInDS.Name))
		Expect(updatedArtist.SimilarArtists[1].ID).To(BeEmpty())
		Expect(updatedArtist.SimilarArtists[1].Name).To(Equal("Similar Absent Raw"))
		Expect(updatedArtist.SimilarArtists[2].ID).To(BeEmpty())
		Expect(updatedArtist.SimilarArtists[2].Name).To(Equal("Similar Absent Lookup"))
	})

	It("updates ArtistInfo even if an optional agent call fails", func() {
		originalArtist := &model.Artist{
			ID:   "ar-agent-fail",
			Name: "Agent Fail Artist",
		}
		persistencetest.PutArtists(ctx, ds, model.DefaultLibraryID, *originalArtist)

		expectedErr := errors.New("agent MBID failed")
		ag.On("GetArtistMBID", ctx, "ar-agent-fail", "Agent Fail Artist").Return("", expectedErr).Once()
		ag.On("GetArtistImages", ctx, "ar-agent-fail", "Agent Fail Artist", mock.Anything).Return(nil, nil).Maybe()
		ag.On("GetArtistBiography", ctx, "ar-agent-fail", "Agent Fail Artist", mock.Anything).Return("", nil).Maybe()
		ag.On("GetArtistURL", ctx, "ar-agent-fail", "Agent Fail Artist", mock.Anything).Return("", nil).Maybe()
		ag.On("GetSimilarArtists", ctx, "ar-agent-fail", "Agent Fail Artist", mock.Anything, 100).Return(nil, nil).Maybe()

		updatedArtist, err := p.UpdateArtistInfo(ctx, "ar-agent-fail", 10, false)

		Expect(err).NotTo(HaveOccurred())
		Expect(updatedArtist).NotTo(BeNil())
		Expect(updatedArtist.ID).To(Equal("ar-agent-fail"))
		ag.AssertExpectations(GinkgoT())
	})

	DescribeTable("matches similar artists by ID, then MBID, then name",
		func(stored model.Artist, raw agents.Artist) {
			persistencetest.PutArtists(ctx, ds, model.DefaultLibraryID, model.Artist{ID: "ar-match", Name: "Match Artist"}, stored)
			ag.On("GetArtistMBID", ctx, "ar-match", "Match Artist").Return("", nil).Once()
			ag.On("GetArtistImages", ctx, "ar-match", "Match Artist", mock.Anything).Return(nil, nil).Maybe()
			ag.On("GetArtistBiography", ctx, "ar-match", "Match Artist", mock.Anything).Return("", nil).Maybe()
			ag.On("GetArtistURL", ctx, "ar-match", "Match Artist", mock.Anything).Return("", nil).Maybe()
			ag.On("GetSimilarArtists", ctx, "ar-match", "Match Artist", mock.Anything, 100).Return([]agents.Artist{raw}, nil).Once()

			updatedArtist, err := p.UpdateArtistInfo(ctx, "ar-match", 10, false)

			Expect(err).NotTo(HaveOccurred())
			Expect(updatedArtist.SimilarArtists).To(HaveLen(1))
			Expect(updatedArtist.SimilarArtists[0].ID).To(Equal(stored.ID))
			Expect(updatedArtist.SimilarArtists[0].Name).To(Equal(stored.Name))
		},
		Entry("by ID, ignoring a different name and MBID",
			model.Artist{ID: "ar-similar-by-id", Name: "Similar By ID", MbzArtistID: "mbid-similar"},
			agents.Artist{ID: "ar-similar-by-id", Name: "Different Name", MBID: "different-mbid"}),
		Entry("by MBID when ID is empty",
			model.Artist{ID: "ar-similar-by-mbid", Name: "Similar By MBID", MbzArtistID: "mbid-similar"},
			agents.Artist{Name: "Different Name", MBID: "mbid-similar"}),
		Entry("by name when ID and MBID don't match",
			model.Artist{ID: "ar-similar-by-name", Name: "Similar By Name"},
			agents.Artist{ID: "non-existent-id", Name: "Similar By Name", MBID: "non-existent-mbid"}),
	)
})
