package db

import (
	"context"
	"slices"
	"time"

	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/utils/slice"
)

// SyncBrowseTags backfills newly enabled tags from stored metadata, even when scanning is disabled.
func SyncBrowseTags(ctx context.Context, database sqlb.DBTX, names []string) error {
	current, err := sqlb.Select("name").From("browse_tag").Column[string](ctx, database)
	if err != nil {
		return err
	}
	added := slice.Filter(names, func(name string) bool { return !slices.Contains(current, name) })
	removed := slice.Filter(current, func(name string) bool { return !slices.Contains(names, name) })
	if len(added) == 0 && len(removed) == 0 {
		return nil
	}

	start := time.Now()
	log.Info(ctx, "Updating browsable tags", "added", added, "removed", removed)
	var indexed int64
	err = sqlb.InTx(ctx, database, func(tx sqlb.DBTX) error {
		if len(removed) > 0 {
			if _, err := sqlb.Delete("browse_tag_value").Where(sqlb.Eq{"tag_name": removed}).Exec(ctx, tx); err != nil {
				return err
			}
			if _, err := sqlb.Delete("browse_tag").Where(sqlb.Eq{"name": removed}).Exec(ctx, tx); err != nil {
				return err
			}
		}
		if len(added) == 0 {
			return nil
		}
		var err error
		indexed, err = backfillBrowseTags(ctx, tx, added)
		return err
	})
	if err == nil {
		log.Info(ctx, "Updated browsable tags", "valuesAdded", indexed, "elapsed", time.Since(start))
	}
	return err
}

func backfillBrowseTags(ctx context.Context, tx sqlb.DBTX, added []string) (int64, error) {
	insert := sqlb.Insert("browse_tag").Columns("name")
	for _, name := range added {
		insert = insert.Values(name)
	}
	if _, err := insert.Exec(ctx, tx); err != nil {
		return 0, err
	}
	result, err := sqlb.Expr(`
		INSERT INTO browse_tag_value (tag_name, tag_value, library_id, track_count, id)
		SELECT t.key, v.value ->> '$.value' AS tag_value, mf.library_id,
		       count(DISTINCT mf.rowid), TAGVALUEID(t.key, v.value ->> '$.value')
		FROM media_file mf
		JOIN json_each(mf.tags) t
		JOIN json_each(t.value) v
		WHERE mf.missing = 0 AND ?
		GROUP BY t.key, tag_value, mf.library_id`, sqlb.Eq{"t.key": added}).Exec(ctx, tx)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}
