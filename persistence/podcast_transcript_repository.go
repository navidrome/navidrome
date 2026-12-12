package persistence

import (
	"context"
	"time"

	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/id"
)

type podcastTranscriptRepository struct {
	sqlRepository
}

func newPodcastTranscriptRepository(db DBTX) model.PodcastTranscriptRepository {
	return &podcastTranscriptRepository{newRepository[model.PodcastTranscript](db, "podcast_transcript", tableConfig{})}
}

func (r *podcastTranscriptRepository) GetByEpisode(ctx context.Context, episodeID string) (model.PodcastTranscripts, error) {
	sel := r.newSelect(ctx).Columns("*").Where(Eq{"episode_id": episodeID})
	return r.queryAll[model.PodcastTranscripts](ctx, sel)
}

func (r *podcastTranscriptRepository) GetByEpisodes(ctx context.Context, episodeIDs []string) (model.PodcastTranscripts, error) {
	if len(episodeIDs) == 0 {
		return nil, nil
	}
	sel := r.newSelect(ctx).Columns("*").Where(Eq{"episode_id": episodeIDs})
	return r.queryAll[model.PodcastTranscripts](ctx, sel)
}

func (r *podcastTranscriptRepository) Save(ctx context.Context, transcripts []model.PodcastTranscript) error {
	for i := range transcripts {
		if transcripts[i].ID == "" {
			transcripts[i].ID = id.NewRandom()
		}
		transcripts[i].CreatedAt = time.Now()
		if _, err := r.put(ctx, transcripts[i].ID, &transcripts[i]); err != nil {
			return err
		}
	}
	return nil
}

func (r *podcastTranscriptRepository) DeleteByEpisode(ctx context.Context, episodeID string) error {
	return r.delete(ctx, Eq{"episode_id": episodeID})
}

var _ model.PodcastTranscriptRepository = (*podcastTranscriptRepository)(nil)
