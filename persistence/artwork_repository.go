package persistence

import (
	"cmp"
	"context"
	"slices"
	"time"

	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/db/sqlrun"
	"github.com/navidrome/navidrome/model"
)

const (
	itemArtworkTable = "item_artwork"
	artworkBatchSize = 200
)

type artworkRepository struct {
	sqlRepository
	items sqlRepository
}

func NewArtworkRepository(db sqlrun.Runner) model.ArtworkRepository {
	r := &artworkRepository{}
	r.db = db
	r.tableName = "artwork"
	r.items.db = db
	r.items.tableName = itemArtworkTable
	return r
}

func (r *artworkRepository) GetImage(ctx context.Context, hash string) (*model.Artwork, error) {
	sel := Select("*").From(r.tableName).Where(Eq{"hash": hash})
	var res model.Artwork
	if err := r.queryOne(ctx, sel, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (r *artworkRepository) PutImage(ctx context.Context, a *model.Artwork) error {
	// created_at is the last-acquisition-write time the prune grace window keys on.
	a.CreatedAt = time.Now()
	values, err := sqlrun.Values(*a)
	if err != nil {
		return err
	}
	// created_at=excluded.created_at: reacquiring an orphan must reset the prune grace window.
	ins := Insert(r.tableName).SetMap(values).Suffix(`ON CONFLICT (hash) DO UPDATE SET mime=excluded.mime, width=excluded.width,
		height=excluded.height, size_bytes=excluded.size_bytes, blur_hash=excluded.blur_hash,
		thumb_hash=excluded.thumb_hash, dominant_color=excluded.dominant_color,
		created_at=excluded.created_at`)
	_, err = r.executeSQL(ctx, ins)
	return err
}

func (r *artworkRepository) GetMimeByHash(ctx context.Context) (map[string]string, error) {
	sel := Select("hash", "mime").From(r.tableName)
	var rows []struct {
		Hash string
		Mime string
	}
	if err := r.queryAll(ctx, sel, &rows); err != nil {
		return nil, err
	}
	res := make(map[string]string, len(rows))
	for _, row := range rows {
		res[row.Hash] = row.Mime
	}
	return res, nil
}

func (r *artworkRepository) PurgeOrphans(ctx context.Context, createdBefore time.Time) (int64, error) {
	del := Delete(r.tableName).Where(And{
		Lt{"created_at": createdBefore},
		Expr("hash NOT IN (SELECT hash FROM " + itemArtworkTable + " WHERE hash <> '')"),
	})
	return r.executeSQL(ctx, del)
}

// artworkOwnerTables maps an artwork kind to the table that owns the entity.
var artworkOwnerTables = map[model.Kind]SQL{
	model.KindAlbumArtwork:     "album",
	model.KindArtistArtwork:    "artist",
	model.KindPlaylistArtwork:  "playlist",
	model.KindRadioArtwork:     "radio",
	model.KindMediaFileArtwork: "media_file",
}

// purgeDangling deletes rows in r's table whose owning entity is gone, one statement per kind.
func purgeDangling(ctx context.Context, r sqlRepository) (int64, error) {
	var total int64
	for kind, entityTable := range artworkOwnerTables {
		del := Delete(r.tableName).Where(And{
			Eq{"item_kind": kind.Prefix()},
			Expr("item_id NOT IN (SELECT id FROM " + entityTable + ")"),
		})
		c, err := r.executeSQL(ctx, del)
		if err != nil {
			return total, err
		}
		total += c
	}
	return total, nil
}

func (r *artworkRepository) PurgeDanglingItems(ctx context.Context) (int64, error) {
	return purgeDangling(ctx, r.items)
}

func (r *artworkRepository) GetItemArtwork(ctx context.Context, kind model.Kind, id, imageType string) (*model.ItemArtwork, error) {
	sel := Select("*").From(itemArtworkTable).
		Where(Eq{"item_kind": kind.Prefix(), "item_id": id, "image_type": imageType})
	var res model.ItemArtwork
	if err := r.items.queryOne(ctx, sel, &res); err != nil {
		return nil, err
	}
	return &res, nil
}

func (r *artworkRepository) PutItemArtwork(ctx context.Context, ia *model.ItemArtwork) error {
	ia.ImageType = cmp.Or(ia.ImageType, model.ImageTypePrimary)
	ia.UpdatedAt = time.Now()
	// PutItemArtwork records the outcome of an attempt, so an unset attempted_at is now.
	if ia.AttemptedAt.IsZero() {
		ia.AttemptedAt = ia.UpdatedAt
	}
	values, err := sqlrun.Values(*ia)
	if err != nil {
		return err
	}
	ins := Insert(itemArtworkTable).SetMap(values).Suffix(`ON CONFLICT (item_kind, item_id, image_type) DO UPDATE SET
		hash=excluded.hash, source=excluded.source, source_path=excluded.source_path, ref_mtime=excluded.ref_mtime,
		trace=excluded.trace, last_failure=excluded.last_failure,
		attempted_at=excluded.attempted_at, updated_at=excluded.updated_at`)
	_, err = r.items.executeSQL(ctx, ins)
	return err
}

// PutLastFailure records why an item exhausted its retry budget. It only updates an existing row:
// inserting one would write an empty hash, which the rest of the system reads as a settled absent.
func (r *artworkRepository) PutLastFailure(ctx context.Context, kind model.Kind, id, imageType, trace string) error {
	upd := Update(itemArtworkTable).Set("last_failure", trace).
		Where(Eq{"item_kind": kind.Prefix(), "item_id": id, "image_type": imageType})
	_, err := r.items.executeSQL(ctx, upd)
	return err
}

func (r *artworkRepository) DeleteForItems(ctx context.Context, kind model.Kind, ids []string) error {
	for chunk := range slices.Chunk(ids, artworkBatchSize) {
		if err := r.items.delete(ctx, Eq{"item_kind": kind.Prefix(), "item_id": chunk}); err != nil {
			return err
		}
	}
	return nil
}

func (r *artworkRepository) GetInfoForItems(ctx context.Context, kind model.Kind, ids []string) (map[string]model.ItemArtworkInfo, error) {
	res := map[string]model.ItemArtworkInfo{}
	for chunk := range slices.Chunk(ids, artworkBatchSize) {
		sel := Select("ia.item_id", "ia.hash", "COALESCE(a.blur_hash, '') as blur_hash",
			"COALESCE(a.thumb_hash, '') as thumb_hash",
			"COALESCE(a.dominant_color, '') as dominant_color",
			"COALESCE(a.width, 0) as width", "COALESCE(a.height, 0) as height").
			From(itemArtworkTable + " ia").
			LeftJoin("artwork a ON a.hash = ia.hash").
			Where(And{
				Eq{"ia.item_kind": kind.Prefix()},
				Eq{"ia.image_type": model.ImageTypePrimary},
				Eq{"ia.item_id": chunk},
			})
		var rows []model.ItemArtworkInfo
		if err := r.items.queryAll(ctx, sel, &rows); err != nil {
			return nil, err
		}
		for _, row := range rows {
			res[row.ItemID] = row
		}
	}
	return res, nil
}

var _ model.ArtworkRepository = (*artworkRepository)(nil)
