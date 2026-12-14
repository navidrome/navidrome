package persistence

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/deluan/rest"
	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/utils/slice"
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

// UpdateCounts refreshes genre statistics and stores ids for newly encountered custom tag values.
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
	_, err := r.executeSQL(ctx, Expr("UPDATE browse_tag_value SET id = TAGVALUEID(tag_name, tag_value) WHERE id IS NULL"))
	return err
}

func (r *tagRepository) SyncBrowsableTags(ctx context.Context) error {
	var names []model.TagName
	for name, c := range model.TagMappings() {
		if c.Browsable && !slices.Contains(indexedTagNames, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	current, err := Select("name").From("browse_tag").Column[model.TagName](ctx, r.db)
	if err != nil {
		return err
	}
	added := slice.Filter(names, func(name model.TagName) bool { return !slices.Contains(current, name) })
	removed := slice.Filter(current, func(name model.TagName) bool { return !slices.Contains(names, name) })
	if len(added) == 0 && len(removed) == 0 {
		return nil
	}

	start := time.Now()
	log.Info(ctx, "Updating browsable tags", "added", added, "removed", removed)
	// One transaction per tag keeps each write lock short, so a scan running at the same time waits less.
	var errs []error
	var indexed int64
	for _, name := range removed {
		err := InTx(ctx, r.db, func(tx DBTX) error {
			if _, err := Delete("browse_tag_value").Where(Eq{"tag_name": name}).Exec(ctx, tx); err != nil {
				return err
			}
			_, err := Delete("browse_tag").Where(Eq{"name": name}).Exec(ctx, tx)
			return err
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("removing tag %s: %w", name, err))
		}
	}
	for _, name := range added {
		err := InTx(ctx, r.db, func(tx DBTX) error {
			n, err := backfillBrowsableTag(ctx, tx, name)
			indexed += n
			return err
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("indexing tag %s: %w", name, err))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	log.Info(ctx, "Updated browsable tags", "valuesAdded", indexed, "elapsed", time.Since(start))
	return nil
}

func backfillBrowsableTag(ctx context.Context, tx DBTX, name model.TagName) (int64, error) {
	if _, err := Insert("browse_tag").Columns("name").Values(name).Exec(ctx, tx); err != nil {
		return 0, err
	}
	result, err := Expr(`
		INSERT INTO browse_tag_value (tag_name, tag_value, library_id, track_count, id)
		SELECT t.key, v.value ->> '$.value' AS tag_value, mf.library_id,
		       count(DISTINCT mf.rowid), TAGVALUEID(t.key, v.value ->> '$.value')
		FROM media_file mf
		JOIN json_each(mf.tags) t
		JOIN json_each(t.value) v
		WHERE mf.missing = 0 AND t.key = ?
		GROUP BY t.key, tag_value, mf.library_id`, name).Exec(ctx, tx)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (r *tagRepository) GetAll(ctx context.Context, name model.TagName, options ...model.QueryOptions) (model.TagList, error) {
	sq := r.newSelect(ctx, options...).Where(Eq{"tag.tag_name": name})
	return r.queryAll[model.TagList](ctx, sq)
}

func (r *tagRepository) ListValues(ctx context.Context, name model.TagName, opts model.TagValueOptions) (model.TagList, int64, error) {
	var values SelectBuilder
	if slices.Contains(indexedTagNames, name) {
		tracks := Select("1").From("media_file").Where(Eq{"media_file.missing": false}).
			Join("media_file_tags mt ON mt.media_file_id = media_file.id AND mt.tag_id = tag.id")
		tracks = r.applyLibraryFilter(ctx, tracks, "media_file")
		values = Select("tag.id", "tag.tag_value").From("tag").Where(Eq{"tag.tag_name": name}).Where(Expr("EXISTS (?)", tracks))
	} else {
		// A new value can be browsed before the scanner has stored its id.
		values = Select("coalesce(id, TAGVALUEID(tag_name, tag_value)) AS id", "tag_value").
			From("browse_tag_value").Where(Eq{"tag_name": name}).GroupBy("tag_value")
		values = r.applyLibraryFilter(ctx, values, "browse_tag_value")
	}
	sq := Select("id", "tag_value", "count(*) over () as total").ColumnExpr("? AS tag_name", name).
		With("tag_values AS (?)", values).From("tag_values")
	if len(opts.IDs) > 0 {
		sq = sq.Where(Eq{"id": opts.IDs})
	}
	if opts.Contains != "" {
		sq = sq.Where(likeCond("tag_value", "%"+likeEscaper.Replace(opts.Contains)+"%", false))
	}

	var order SQL = "tag_value COLLATE NOCASE"
	if opts.Descending {
		order += " DESC"
	}
	page := r.applyOptions(ctx, sq.OrderBy(order, "id"), model.QueryOptions{Offset: opts.Offset, Max: opts.Limit})
	type row struct {
		model.Tag
		Total int64
	}
	rows, err := r.queryAll[[]row](ctx, page)
	if err != nil {
		return nil, 0, err
	}
	if len(rows) == 0 {
		if opts.Offset > 0 {
			total, err := r.queryValue[int64](ctx, sq.RemoveColumns().Columns("count(*)"))
			return nil, total, err
		}
		return nil, 0, nil
	}
	return slice.Map(rows, func(v row) model.Tag { return v.Tag }), rows[0].Total, nil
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
