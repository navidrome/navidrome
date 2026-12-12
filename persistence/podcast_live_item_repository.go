package persistence

import (
	"context"
	"errors"
	"time"

	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/id"
)

type podcastLiveItemRepository struct {
	sqlRepository
}

func newPodcastLiveItemRepository(db DBTX) model.PodcastLiveItemRepository {
	return &podcastLiveItemRepository{newRepository[model.PodcastLiveItem](db, "podcast_live_item", tableConfig{})}
}

func (r *podcastLiveItemRepository) GetByChannel(ctx context.Context, channelID string) (*model.PodcastLiveItem, error) {
	sel := r.newSelect(ctx).Columns("*").Where(Eq{"channel_id": channelID})
	item, err := r.queryOne[model.PodcastLiveItem](ctx, sel)
	if err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *podcastLiveItemRepository) Upsert(ctx context.Context, item *model.PodcastLiveItem) error {
	existing, err := r.GetByChannel(ctx, item.ChannelID)
	if errors.Is(err, model.ErrNotFound) {
		item.ID = id.NewRandom()
		item.CreatedAt = time.Now()
		item.UpdatedAt = time.Now()
		_, err = r.put(ctx, item.ID, item)
		return err
	}
	if err != nil {
		return err
	}
	item.ID = existing.ID
	item.CreatedAt = existing.CreatedAt
	item.UpdatedAt = time.Now()
	_, err = r.put(ctx, item.ID, item)
	return err
}

func (r *podcastLiveItemRepository) DeleteByChannel(ctx context.Context, channelID string) error {
	return r.delete(ctx, Eq{"channel_id": channelID})
}

var _ model.PodcastLiveItemRepository = (*podcastLiveItemRepository)(nil)
