package stream

import (
	"context"
	"time"

	"github.com/go-chi/jwtauth/v5"
	"github.com/navidrome/navidrome/core/auth"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/persistence"
	"github.com/navidrome/navidrome/tests"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Token", func() {
	var (
		ds  model.DataStore
		ff  *tests.MockFFmpeg
		svc TranscodeDecider
		ctx context.Context
	)

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		ds = persistence.New(db.Db())
		ff = tests.NewMockFFmpeg("")
		auth.Init(ctx, ds)
		svc = NewTranscodeDecider(ds, ff)
	})

	Describe("Token round-trip", func() {
		var (
			sourceTime time.Time
			impl       *deciderService
		)

		BeforeEach(func() {
			sourceTime = time.Date(2025, 6, 15, 10, 30, 0, 0, time.UTC)
			impl = svc.(*deciderService)
		})

		It("creates and parses a direct play token", func() {
			decision := &TranscodeDecision{
				MediaID:         "media-123",
				CanDirectPlay:   true,
				SourceUpdatedAt: sourceTime,
			}
			token, err := svc.CreateTranscodeParams(decision)
			Expect(err).ToNot(HaveOccurred())
			Expect(token).ToNot(BeEmpty())

			params, err := impl.parseTranscodeParams(token)
			Expect(err).ToNot(HaveOccurred())
			Expect(params.MediaID).To(Equal("media-123"))
			Expect(params.DirectPlay).To(BeTrue())
			Expect(params.TargetFormat).To(BeEmpty())
			Expect(params.SourceUpdatedAt.Unix()).To(Equal(sourceTime.Unix()))
		})

		It("rejects an invalid token", func() {
			_, err := impl.parseTranscodeParams("invalid-token")
			Expect(err).To(HaveOccurred())
		})
	})

	Describe("ResolveRequestFromToken", func() {
		var sourceTime time.Time

		BeforeEach(func() {
			sourceTime = time.Date(2025, 6, 15, 10, 30, 0, 0, time.UTC)
		})

		createTokenForMedia := func(mediaID string, updatedAt time.Time) string {
			decision := &TranscodeDecision{
				MediaID:         mediaID,
				CanDirectPlay:   true,
				SourceUpdatedAt: updatedAt,
			}
			token, err := svc.CreateTranscodeParams(decision)
			Expect(err).ToNot(HaveOccurred())
			return token
		}

		It("returns stream request for valid token, ignoring sub-second UpdatedAt", func() {
			withNanos := sourceTime.Add(123456789 * time.Nanosecond)
			mf := &model.MediaFile{ID: "song-1", UpdatedAt: withNanos}
			token := createTokenForMedia("song-1", withNanos)

			req, err := svc.ResolveRequestFromToken(ctx, token, mf, 0)
			Expect(err).ToNot(HaveOccurred())
			Expect(req.Format).To(BeEmpty()) // direct play has no target format
		})

		It("accepts a token for a file modified at the Unix epoch", func() {
			mf := &model.MediaFile{ID: "song-1", UpdatedAt: time.Unix(0, 0)}
			token := createTokenForMedia("song-1", mf.UpdatedAt)

			_, err := svc.ResolveRequestFromToken(ctx, token, mf, 0)
			Expect(err).ToNot(HaveOccurred())
		})

		It("returns the transcode parameters from a transcode token", func() {
			mf := &model.MediaFile{ID: "song-1", UpdatedAt: sourceTime}
			token, err := svc.CreateTranscodeParams(&TranscodeDecision{
				MediaID: "song-1", CanTranscode: true, TargetFormat: "flac", TargetBitrate: 256,
				TargetChannels: 2, TargetSampleRate: 48000, TargetBitDepth: 24, SourceUpdatedAt: sourceTime,
			})
			Expect(err).ToNot(HaveOccurred())

			req, err := svc.ResolveRequestFromToken(ctx, token, mf, 30)
			Expect(err).ToNot(HaveOccurred())
			Expect(req).To(Equal(Request{Format: "flac", BitRate: 256, SampleRate: 48000, BitDepth: 24, Channels: 2, Offset: 30}))
		})

		It("returns ErrTokenInvalid for invalid token", func() {
			mf := &model.MediaFile{ID: "song-1", UpdatedAt: sourceTime}
			_, err := svc.ResolveRequestFromToken(ctx, "bad-token", mf, 0)
			Expect(err).To(MatchError(ContainSubstring(ErrTokenInvalid.Error())))
		})

		It("returns ErrTokenInvalid when mediaID does not match token", func() {
			mf := &model.MediaFile{ID: "song-2", UpdatedAt: sourceTime}
			token := createTokenForMedia("song-1", sourceTime)

			_, err := svc.ResolveRequestFromToken(ctx, token, mf, 0)
			Expect(err).To(MatchError(ContainSubstring(ErrTokenInvalid.Error())))
		})

		It("returns ErrTokenStale when media file has changed", func() {
			newTime := sourceTime.Add(1 * time.Hour)
			mf := &model.MediaFile{ID: "song-1", UpdatedAt: newTime}
			token := createTokenForMedia("song-1", sourceTime)

			_, err := svc.ResolveRequestFromToken(ctx, token, mf, 0)
			Expect(err).To(MatchError(ErrTokenStale))
		})

		It("rejects a Jellyfin access token", func() {
			mf := &model.MediaFile{ID: "song-1", UpdatedAt: sourceTime}
			usr := &model.User{ID: "u1", UserName: "johndoe"}
			tokenStr, err := auth.CreateAPIToken(usr, auth.AudienceJellyfin)
			Expect(err).ToNot(HaveOccurred())

			_, err = svc.ResolveRequestFromToken(ctx, tokenStr, mf, 0)
			Expect(err).To(MatchError(ErrTokenInvalid))
		})
	})

	Describe("paramsFromToken", func() {
		It("returns error when media ID is missing", func() {
			tokenAuth := jwtauth.New("HS256", []byte("test-secret"), nil)
			token, _, err := tokenAuth.Encode(map[string]any{"ua": int64(1700000000)})
			Expect(err).NotTo(HaveOccurred())

			_, err = paramsFromToken(token)
			Expect(err).To(MatchError(ContainSubstring("missing media ID")))
		})

		It("returns error when source timestamp is missing", func() {
			tokenAuth := jwtauth.New("HS256", []byte("test-secret"), nil)
			token, _, err := tokenAuth.Encode(map[string]any{"mid": "song-5"})
			Expect(err).NotTo(HaveOccurred())

			_, err = paramsFromToken(token)
			Expect(err).To(MatchError(ContainSubstring("missing source timestamp")))
		})
	})
})
