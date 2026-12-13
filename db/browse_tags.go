package db

import (
	"context"
	"database/sql"
	"slices"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
)

// syncBrowseTags backfills existing tracks on upgrade or a change to the enabled tags, even with scanning off.
func syncBrowseTags(ctx context.Context, database *sql.DB) error {
	var names []string
	if conf.Server().DevAPIv1 {
		for name, tag := range model.TagMappings() {
			if tag.Browsable && name != model.TagGenre {
				names = append(names, string(name))
			}
		}
		slices.Sort(names)
	}
	current, err := sqlb.Select("name").From("browse_tag").OrderBy("name").Column[string](ctx, database)
	if err != nil || slices.Equal(names, current) {
		return err
	}

	return sqlb.InTx(ctx, database, func(tx sqlb.DBTX) error {
		if _, err := sqlb.Delete("browse_tag_value").Exec(ctx, tx); err != nil {
			return err
		}
		if _, err := sqlb.Delete("browse_tag").Exec(ctx, tx); err != nil || len(names) == 0 {
			return err
		}
		insert := sqlb.Insert("browse_tag").Columns("name")
		for _, name := range names {
			insert = insert.Values(name)
		}
		if _, err := insert.Exec(ctx, tx); err != nil {
			return err
		}
		_, err := sqlb.Expr(`
			INSERT INTO browse_tag_value (tag_name, tag_value, library_id, track_count, id)
			SELECT tag_name, tag_value, library_id, count(DISTINCT track_rowid), TAGVALUEID(tag_name, tag_value)
			FROM media_file_browse_tag
			GROUP BY tag_name, tag_value, library_id`).Exec(ctx, tx)
		return err
	})
}
