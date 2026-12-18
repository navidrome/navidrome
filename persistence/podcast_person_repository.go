package persistence

import (
	"context"
	"time"

	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/id"
)

type podcastPersonRepository struct {
	sqlRepository
}

func newPodcastPersonRepository(db DBTX) model.PodcastPersonRepository {
	return &podcastPersonRepository{newRepository[model.PodcastPerson](db, "podcast_person", tableConfig{})}
}

func (r *podcastPersonRepository) GetByChannel(ctx context.Context, channelID string) (model.PodcastPersons, error) {
	sel := r.newSelect(ctx).Columns("*").Where(Eq{"channel_id": channelID})
	return r.queryAll[model.PodcastPersons](ctx, sel)
}

func (r *podcastPersonRepository) GetByEpisode(ctx context.Context, episodeID string) (model.PodcastPersons, error) {
	sel := r.newSelect(ctx).Columns("*").Where(Eq{"episode_id": episodeID})
	return r.queryAll[model.PodcastPersons](ctx, sel)
}

func (r *podcastPersonRepository) GetByEpisodes(ctx context.Context, episodeIDs []string) (model.PodcastPersons, error) {
	if len(episodeIDs) == 0 {
		return nil, nil
	}
	sel := r.newSelect(ctx).Columns("*").Where(Eq{"episode_id": episodeIDs})
	return r.queryAll[model.PodcastPersons](ctx, sel)
}

func (r *podcastPersonRepository) SaveForChannel(ctx context.Context, channelID string, persons []model.PodcastPerson) error {
	if err := r.delete(ctx, Eq{"channel_id": channelID}); err != nil {
		return err
	}
	now := time.Now()
	for i := range persons {
		persons[i].ID = id.NewRandom()
		persons[i].ChannelID = channelID
		persons[i].EpisodeID = ""
		persons[i].CreatedAt = now
		if _, err := r.put(ctx, persons[i].ID, &persons[i]); err != nil {
			return err
		}
	}
	return nil
}

func (r *podcastPersonRepository) SaveForEpisode(ctx context.Context, episodeID string, persons []model.PodcastPerson) error {
	if err := r.delete(ctx, Eq{"episode_id": episodeID}); err != nil {
		return err
	}
	now := time.Now()
	for i := range persons {
		persons[i].ID = id.NewRandom()
		persons[i].EpisodeID = episodeID
		persons[i].ChannelID = ""
		persons[i].CreatedAt = now
		if _, err := r.put(ctx, persons[i].ID, &persons[i]); err != nil {
			return err
		}
	}
	return nil
}

var _ model.PodcastPersonRepository = (*podcastPersonRepository)(nil)
