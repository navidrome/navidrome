package persistence

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/deluan/rest"
	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
)

type tagRepository struct {
	*baseTagRepository
}

func newTagRepository(db DBTX) model.TagRepository {
	return &tagRepository{
		baseTagRepository: newBaseTagRepository(db, nil), // nil = no filter, works with all tags
	}
}

func (r *tagRepository) Add(ctx context.Context, libraryID int, tags ...model.Tag) error {
	for chunk := range slices.Chunk(tags, 200) {
		sq := Insert(r.tableName).Columns("id", "tag_name", "tag_value").
			Suffix("on conflict (id) do nothing")
		for _, t := range chunk {
			sq = sq.Values(t.ID, t.TagName, t.TagValue)
		}
		_, err := r.executeSQL(ctx, sq)
		if err != nil {
			return err
		}

		// Create library_tag entries for library filtering
		libSq := Insert("library_tag").Columns("tag_id", "library_id", "album_count", "media_file_count").
			Suffix("on conflict (tag_id, library_id) do nothing")
		for _, t := range chunk {
			libSq = libSq.Values(t.ID, libraryID, 0, 0)
		}
		_, err = r.executeSQL(ctx, libSq)
		if err != nil {
			return fmt.Errorf("adding library_tag entries: %w", err)
		}
	}
	return nil
}

// UpdateCounts updates the library_tag table with per-library statistics.
// Only genres are being updated for now.
func (r *tagRepository) UpdateCounts(ctx context.Context) error {
	const template SQL = `
INSERT INTO library_tag (tag_id, library_id, {table}_count)
SELECT jt.value as tag_id, {table}.library_id, count(distinct {table}.id) as {table}_count
FROM {table}
JOIN json_tree({table}.tags, '$.genre') as jt ON jt.atom IS NOT NULL AND jt.key = 'id'
JOIN tag ON tag.id = jt.value
GROUP BY jt.value, {table}.library_id
ON CONFLICT (tag_id, library_id) 
DO UPDATE SET {table}_count = excluded.{table}_count;
`

	for _, table := range []SQL{"album", "media_file"} {
		start := time.Now()
		query := Expr(ReplaceAll(template, "{table}", table))
		c, err := r.executeSQL(ctx, query)
		log.Debug(ctx, "Updated library tag counts", "table", table, "elapsed", time.Since(start), "updated", c)
		if err != nil {
			return fmt.Errorf("updating %s library tag counts: %w", table, err)
		}
	}
	return nil
}

func (r *tagRepository) GetAll(ctx context.Context, name model.TagName, options ...model.QueryOptions) (model.TagList, error) {
	sq := r.newSelect(ctx, options...).Where(Eq{"tag.tag_name": name})
	return r.queryAll[model.TagList](ctx, sq)
}

func (r *tagRepository) GetNames(ctx context.Context) ([]model.TagName, error) {
	sq := r.applyLibraryFiltering(ctx, Select("distinct tag.tag_name").From(r.tableName)).OrderBy("tag.tag_name")
	return sq.Column[model.TagName](ctx, r.db)
}

func (r *tagRepository) purgeUnused(ctx context.Context) error {
	del := Delete(r.tableName).Where(Expr(`
	id not in (select jt.value
	from album left join json_tree(album.tags, '$') as jt
	where atom is not null
	  and key = 'id'
	UNION
	select jt.value
	from media_file left join json_tree(media_file.tags, '$') as jt
	where atom is not null
	  and key = 'id')
`))
	c, err := r.executeSQL(ctx, del)
	if err != nil {
		return fmt.Errorf("error purging %s unused tags: %w", r.tableName, err)
	}
	if c > 0 {
		log.Debug(ctx, "Purged unused tags", "totalDeleted", c, "table", r.tableName)
	}
	return err
}

var _ rest.Repository[model.Tag] = &tagRepository{}
