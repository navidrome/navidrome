package persistence

import (
	"context"
	"time"

	"github.com/deluan/rest"
	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/id"
)

type radioRepository struct {
	sqlRepository
	annotations
	artwork      model.ArtworkRepository
	artworkQueue model.ArtworkQueueRepository
}

func newRadioRepository(db DBTX, artwork model.ArtworkRepository, artworkQueue model.ArtworkQueueRepository) model.RadioRepository {
	r := newRepository[model.Radio](db, "radio", tableConfig{
		filters: map[string]filterFunc{
			"name":    containsFilter("name"),
			"starred": starredFilter,
		},
	})
	return &radioRepository{r, annotations{r}, artwork, artworkQueue}
}

func (r *radioRepository) isPermitted(ctx context.Context) bool {
	user := loggedUser(ctx)
	return user.IsAdmin
}

func (r *radioRepository) CountAll(ctx context.Context, options ...model.QueryOptions) (int64, error) {
	query := r.newSelect(ctx)
	if filtersNeedAnnotation(r.applyFilters(query, options...)) {
		query = r.withAnnotation(ctx, query, "radio.id")
	}
	return r.count(ctx, query, options...)
}

// Exists needs no library or ownership filter: radios are visible to every user.
func (r *radioRepository) Exists(ctx context.Context, id string) (bool, error) {
	return r.exists(ctx, Eq{"id": id})
}

func (r *radioRepository) Delete(ctx context.Context, ids ...string) error {
	if !r.isPermitted(ctx) {
		return rest.ErrPermissionDenied
	}

	for _, id := range ids {
		if err := r.deleteByID(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func (r *radioRepository) selectRadio(ctx context.Context, options ...model.QueryOptions) SelectBuilder {
	return r.withAnnotation(ctx, r.newSelect(ctx, options...).Columns("radio.*"), "radio.id")
}

func (r *radioRepository) Get(ctx context.Context, id string) (*model.Radio, error) {
	sel := r.selectRadio(ctx).Where(Eq{"radio.id": id})
	res, err := r.queryOne[model.Radio](ctx, sel)
	if err != nil {
		return &res, err
	}
	list := model.Radios{res}
	r.hydrateArtwork(ctx, list)
	return &list[0], nil
}

func (r *radioRepository) GetAll(ctx context.Context, options ...model.QueryOptions) (model.Radios, error) {
	sel := r.selectRadio(ctx, options...)
	res, err := r.queryAll[model.Radios](ctx, sel)
	if err != nil {
		return res, err
	}
	r.hydrateArtwork(ctx, res)
	return res, nil
}

// hydrateArtwork fills each radio's ImageHash/ImageAbsent from one batched item_artwork lookup.
func (r *radioRepository) hydrateArtwork(ctx context.Context, radios model.Radios) {
	hydrateItems(ctx, r.artwork, model.KindRadioArtwork, radios,
		func(rd *model.Radio) (string, *model.ItemImage) { return rd.ID, &rd.ItemImage })
}

func (r *radioRepository) Put(ctx context.Context, radio *model.Radio, colsToUpdate ...string) error {
	if !r.isPermitted(ctx) {
		return rest.ErrPermissionDenied
	}

	radio.UpdatedAt = time.Now()
	if radio.ID == "" {
		radio.CreatedAt = time.Now()
		radio.ID = id.NewRandom()
	}
	if len(colsToUpdate) > 0 {
		colsToUpdate = append(colsToUpdate, "UpdatedAt")
	}
	_, err := r.put(ctx, radio.ID, radio, colsToUpdate...)
	if err != nil {
		return err
	}
	// Enqueue artwork resolution for the created/updated radio at Bump priority so a new
	// radio's cover resolves proactively. Never fails the save.
	item := model.ArtworkQueueItem{ItemKind: model.KindRadioArtwork.Prefix(), ItemID: radio.ID, ImageType: model.ImageTypePrimary,
		Priority: model.ArtworkPriorityBump}
	if err := r.artworkQueue.Enqueue(ctx, item); err != nil {
		log.Warn(ctx, "could not enqueue radio artwork", "id", radio.ID, err)
	}
	return nil
}

func (r *radioRepository) Count(ctx context.Context, options ...rest.QueryOptions) (int64, error) {
	return r.CountAll(ctx, r.parseRestOptions(ctx, options...))
}

func (r *radioRepository) Read(ctx context.Context, id string) (*model.Radio, error) {
	return r.Get(ctx, id)
}

func (r *radioRepository) ReadAll(ctx context.Context, options ...rest.QueryOptions) ([]model.Radio, error) {
	return r.GetAll(ctx, r.parseRestOptions(ctx, options...))
}

// radioRESTFields are the only fields a REST client may write. The others are server-managed.
var radioRESTFields = []string{"name", "streamUrl", "homePageUrl"}

func (r *radioRepository) Save(ctx context.Context, t *model.Radio) (string, error) {
	if !r.isPermitted(ctx) {
		return "", rest.ErrPermissionDenied
	}
	t.ID, t.UploadedImage = "", ""
	err := r.Put(ctx, t)
	return t.ID, err
}

// Update clears the uploaded image too, in case the row is deleted after requireRow and put inserts the full row.
func (r *radioRepository) Update(ctx context.Context, id string, entity model.Radio, cols ...string) error {
	t := &entity
	t.ID = id
	t.UploadedImage = ""
	if !r.isPermitted(ctx) {
		return rest.ErrPermissionDenied
	}
	if err := r.requireRow(ctx, id); err != nil {
		return err
	}
	fields := sentFields(radioRESTFields, cols)
	if len(fields) == 0 {
		return nil
	}
	return r.Put(ctx, t, fields...)
}

var _ model.RadioRepository = (*radioRepository)(nil)
var _ rest.Repository[model.Radio] = (*radioRepository)(nil)
var _ rest.Persistable[model.Radio] = (*radioRepository)(nil)
