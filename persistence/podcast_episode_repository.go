package persistence

import (
	"context"
	"time"

	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/id"
)

type podcastEpisodeRepository struct {
	sqlRepository
}

func newPodcastEpisodeRepository(db DBTX) model.PodcastEpisodeRepository {
	return &podcastEpisodeRepository{newRepository[model.PodcastEpisode](db, "podcast_episode", tableConfig{})}
}

func (r *podcastEpisodeRepository) Get(ctx context.Context, epID string) (*model.PodcastEpisode, error) {
	sel := r.newSelect(ctx).Columns("*").Where(Eq{"id": epID})
	res, err := r.queryOne[model.PodcastEpisode](ctx, sel)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

func (r *podcastEpisodeRepository) GetNewest(ctx context.Context, count int) (model.PodcastEpisodes, error) {
	sel := r.newSelect(ctx).Columns("*").OrderBy("publish_date DESC").Limit(uint64(count))
	return r.queryAll[model.PodcastEpisodes](ctx, sel)
}

func (r *podcastEpisodeRepository) GetByChannel(ctx context.Context, channelID string) (model.PodcastEpisodes, error) {
	sel := r.newSelect(ctx).Columns("*").Where(Eq{"channel_id": channelID}).OrderBy("publish_date DESC")
	return r.queryAll[model.PodcastEpisodes](ctx, sel)
}

func (r *podcastEpisodeRepository) GetByChannels(ctx context.Context, channelIDs []string) (model.PodcastEpisodes, error) {
	if len(channelIDs) == 0 {
		return nil, nil
	}
	sel := r.newSelect(ctx).Columns("*").Where(Eq{"channel_id": channelIDs}).OrderBy("channel_id, publish_date DESC")
	return r.queryAll[model.PodcastEpisodes](ctx, sel)
}

func (r *podcastEpisodeRepository) GetByGUID(ctx context.Context, channelID, guid string) (*model.PodcastEpisode, error) {
	sel := r.newSelect(ctx).Columns("*").Where(Eq{"channel_id": channelID, "guid": guid})
	res, err := r.queryOne[model.PodcastEpisode](ctx, sel)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

func (r *podcastEpisodeRepository) Create(ctx context.Context, ep *model.PodcastEpisode) error {
	now := time.Now()
	ep.CreatedAt = now
	ep.UpdatedAt = now
	if ep.ID == "" {
		ep.ID = id.NewRandom()
	}
	_, err := r.put(ctx, ep.ID, ep)
	return err
}

func (r *podcastEpisodeRepository) Update(ctx context.Context, ep *model.PodcastEpisode) error {
	ep.UpdatedAt = time.Now()
	_, err := r.put(ctx, ep.ID, ep)
	return err
}

func (r *podcastEpisodeRepository) Delete(ctx context.Context, epID string) error {
	return r.delete(ctx, Eq{"id": epID})
}

var _ model.PodcastEpisodeRepository = (*podcastEpisodeRepository)(nil)
