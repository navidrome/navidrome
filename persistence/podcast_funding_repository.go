package persistence

import (
	"context"
	"time"

	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/id"
)

type podcastFundingRepository struct {
	sqlRepository
}

func newPodcastFundingRepository(db DBTX) model.PodcastFundingRepository {
	return &podcastFundingRepository{newRepository[model.PodcastFundingItem](db, "podcast_funding", tableConfig{})}
}

func (r *podcastFundingRepository) GetByChannel(ctx context.Context, channelID string) (model.PodcastFundingItems, error) {
	sel := r.newSelect(ctx).Columns("*").Where(Eq{"channel_id": channelID})
	return r.queryAll[model.PodcastFundingItems](ctx, sel)
}

func (r *podcastFundingRepository) GetByChannels(ctx context.Context, channelIDs []string) (model.PodcastFundingItems, error) {
	if len(channelIDs) == 0 {
		return nil, nil
	}
	sel := r.newSelect(ctx).Columns("*").Where(Eq{"channel_id": channelIDs})
	return r.queryAll[model.PodcastFundingItems](ctx, sel)
}

func (r *podcastFundingRepository) SaveForChannel(ctx context.Context, channelID string, items []model.PodcastFundingItem) error {
	if err := r.delete(ctx, Eq{"channel_id": channelID}); err != nil {
		return err
	}
	now := time.Now()
	for i := range items {
		items[i].ID = id.NewRandom()
		items[i].ChannelID = channelID
		items[i].CreatedAt = now
		if _, err := r.put(ctx, items[i].ID, &items[i]); err != nil {
			return err
		}
	}
	return nil
}

var _ model.PodcastFundingRepository = (*podcastFundingRepository)(nil)
