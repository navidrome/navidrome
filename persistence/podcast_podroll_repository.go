package persistence

import (
	"context"
	"time"

	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/id"
)

type podcastPodrollRepository struct {
	sqlRepository
}

func newPodcastPodrollRepository(db DBTX) model.PodcastPodrollRepository {
	return &podcastPodrollRepository{newRepository[model.PodcastPodrollItem](db, "podcast_podroll", tableConfig{})}
}

func (r *podcastPodrollRepository) GetByChannel(ctx context.Context, channelID string) (model.PodcastPodrollItems, error) {
	sel := r.newSelect(ctx).Columns("*").Where(Eq{"channel_id": channelID}).OrderBy("sort_order")
	return r.queryAll[model.PodcastPodrollItems](ctx, sel)
}

func (r *podcastPodrollRepository) GetByChannels(ctx context.Context, channelIDs []string) (model.PodcastPodrollItems, error) {
	if len(channelIDs) == 0 {
		return nil, nil
	}
	sel := r.newSelect(ctx).Columns("*").Where(Eq{"channel_id": channelIDs}).OrderBy("channel_id, sort_order")
	return r.queryAll[model.PodcastPodrollItems](ctx, sel)
}

func (r *podcastPodrollRepository) SaveForChannel(ctx context.Context, channelID string, items []model.PodcastPodrollItem) error {
	if err := r.delete(ctx, Eq{"channel_id": channelID}); err != nil {
		return err
	}
	now := time.Now()
	for i := range items {
		items[i].ID = id.NewRandom()
		items[i].ChannelID = channelID
		items[i].SortOrder = i
		items[i].CreatedAt = now
		if _, err := r.put(ctx, items[i].ID, &items[i]); err != nil {
			return err
		}
	}
	return nil
}

var _ model.PodcastPodrollRepository = (*podcastPodrollRepository)(nil)
