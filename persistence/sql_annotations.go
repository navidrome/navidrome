package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
)

const annotationTable = "annotation"

// annotatedRepository is for a table whose rows users can star, rate and play. The table needs an
// average_rating column.
type annotatedRepository struct {
	restfulRepository
}

// newAnnotatedRepository is newRestfulRepository for queries that join the annotations, with withAnnotation
// or their own join.
func newAnnotatedRepository[T any](db DBTX, tableName SQL, cfg tableConfig) annotatedRepository {
	r := newRestfulRepository[T](db, tableName, cfg)
	r.columns = func() []SQL { return slices.Concat(ColumnsOf[T](), ColumnsOf[model.Annotations]()) }
	return annotatedRepository{r}
}

// annotationColumns are the columns withAnnotation's LEFT JOIN contributes, derived from
// model.Annotations so the set tracks schema changes. average_rating is excluded: it lives on the
// base table, not the annotation join.
var annotationColumns = sync.OnceValue(func() map[string]struct{} {
	cols := map[string]struct{}{}
	for _, name := range ColumnsOf[model.Annotations]() {
		if name == "average_rating" {
			continue
		}
		cols[string(name)] = struct{}{}
	}
	return cols
})

// annotationColumnRE matches any annotation column as a whole word. The word boundaries keep the
// base-table column average_rating from matching the annotation column rating (Go's \b treats '_'
// as a word char). It is case-insensitive because SQLite column names are, so a raw filter using
// e.g. "RATING" must still be detected.
var annotationColumnRE = sync.OnceValue(func() *regexp.Regexp {
	cols := make([]string, 0, len(annotationColumns()))
	for col := range annotationColumns() {
		cols = append(cols, regexp.QuoteMeta(col))
	}
	sort.Strings(cols) // map iteration is random; sort for a stable pattern
	return regexp.MustCompile(`(?i)\b(?:` + strings.Join(cols, "|") + `)\b`)
})

// filtersNeedAnnotation reports whether the rendered query references an annotation column, i.e.
// whether the annotation LEFT JOIN must be kept. Scanning the rendered SQL catches every filter
// path. The placeholder column is needed because the builder won't render a column-less SELECT; on a
// render error, keep the join to be safe.
func filtersNeedAnnotation(query SelectBuilder) bool {
	sql, _, err := query.Columns("1").ToSQL()
	if err != nil {
		return true
	}
	return annotationColumnRE().MatchString(string(sql))
}

// withAnnotation adds the logged-in user's stars, rating and plays. idField is the item id in query.
func (r annotatedRepository) withAnnotation(ctx context.Context, query SelectBuilder, idField SQL) SelectBuilder {
	userID := loggedUser(ctx).ID
	if userID == invalidUserId {
		return query.Columns(r.tableName + ".average_rating")
	}
	query = query.
		LeftJoin("annotation on ("+
			"annotation.item_id = "+idField+
			" AND annotation.item_type = ?"+
			" AND annotation.user_id = ?)", r.tableName, userID).
		Columns(
			"coalesce(starred, 0) as starred",
			"coalesce(rating, 0) as rating",
			"starred_at",
			"play_date",
			"rated_at",
		)
	if conf.Server().AlbumPlayCountMode == consts.AlbumPlayCountModeNormalized && r.tableName == "album" {
		query = query.Columns(normalizedAlbumPlayCountExpr("play_count", r.tableName) + " as play_count")
	} else {
		query = query.Columns("coalesce(play_count, 0) as play_count")
	}

	query = query.Columns(r.tableName + ".average_rating")

	return query
}

// normalizedAlbumPlayCountExpr divides an album's play count by its song count, for
// AlbumPlayCountMode=normalized. The album list and smart playlist criteria share it.
func normalizedAlbumPlayCountExpr(playCountCol, albumTable SQL) SQL {
	return "round(coalesce(round(cast(" + playCountCol + " as float) / coalesce(" + albumTable + ".song_count, 1), 1), 0))"
}

func annotationBoolFilter(field SQL) filterFunc {
	return func(_ SQL, value any) Sqlizer {
		v, ok := value.(string)
		if !ok {
			return nil
		}
		if strings.ToLower(v) == "true" {
			return Expr("COALESCE(" + field + ", 0) > 0")
		}
		return Expr("COALESCE(" + field + ", 0) = 0")
	}
}

func (r annotatedRepository) annId(ctx context.Context, itemID ...string) And {
	userID := loggedUser(ctx).ID
	return And{
		Eq{annotationTable + ".user_id": userID},
		Eq{annotationTable + ".item_type": r.tableName},
		Eq{annotationTable + ".item_id": itemID},
	}
}

func (r annotatedRepository) annUpsert(ctx context.Context, values map[SQL]any, itemIDs ...string) error {
	upd := Update(annotationTable).Where(r.annId(ctx, itemIDs...))
	for f, v := range values {
		upd = upd.Set(f, v)
	}
	c, err := r.executeSQL(ctx, upd)
	if c == 0 || errors.Is(err, sql.ErrNoRows) {
		userID := loggedUser(ctx).ID
		for _, itemID := range itemIDs {
			values["user_id"] = userID
			values["item_type"] = r.tableName
			values["item_id"] = itemID
			ins := Insert(annotationTable).SetMap(values)
			_, err = r.executeSQL(ctx, ins)
			if err != nil {
				return err
			}
		}
	}
	return err
}

func (r annotatedRepository) SetStar(ctx context.Context, starred bool, ids ...string) error {
	starredAt := time.Now()
	return r.annUpsert(ctx, map[SQL]any{"starred": starred, "starred_at": starredAt}, ids...)
}

func (r annotatedRepository) SetRating(ctx context.Context, rating int, itemID string) error {
	ratedAt := time.Now()
	err := r.annUpsert(ctx, map[SQL]any{"rating": rating, "rated_at": ratedAt}, itemID)
	if err != nil {
		return err
	}
	return r.updateAvgRating(ctx, itemID)
}

func (r annotatedRepository) updateAvgRating(ctx context.Context, itemID string) error {
	upd := Update(r.tableName).
		Where(Eq{"id": itemID}).
		Set("average_rating", Expr(
			"coalesce((select round(avg(rating), 2) from annotation where item_id = ? and item_type = ? and rating > 0), 0)",
			itemID, r.tableName,
		))
	_, err := r.executeSQL(ctx, upd)
	return err
}

func (r annotatedRepository) IncPlayCount(ctx context.Context, itemID string, ts time.Time) error {
	upd := Update(annotationTable).Where(r.annId(ctx, itemID)).
		Set("play_count", Expr("play_count+1")).
		Set("play_date", Expr("max(ifnull(play_date,''),?)", ts))
	c, err := r.executeSQL(ctx, upd)

	if c == 0 || errors.Is(err, sql.ErrNoRows) {
		userID := loggedUser(ctx).ID
		values := map[SQL]any{}
		values["user_id"] = userID
		values["item_type"] = r.tableName
		values["item_id"] = itemID
		values["play_count"] = 1
		values["play_date"] = ts
		ins := Insert(annotationTable).SetMap(values)
		_, err = r.executeSQL(ctx, ins)
		if err != nil {
			return err
		}
	}
	return err
}

func (r annotatedRepository) ReassignAnnotation(ctx context.Context, prevID string, newID string) error {
	if prevID == newID || prevID == "" || newID == "" {
		return nil
	}
	// OR IGNORE keeps newID's own row where a user annotated both, instead of aborting the whole statement
	upd := Expr("update or ignore "+annotationTable+" set item_id = ? where item_type = ? and item_id = ?",
		newID, r.tableName, prevID)
	if _, err := r.executeSQL(ctx, upd); err != nil {
		return err
	}
	// The moved rows change newID's rating population, so its cached average no longer matches
	return r.updateAvgRating(ctx, newID)
}

func (r annotatedRepository) cleanAnnotations(ctx context.Context) error {
	del := Delete(annotationTable).Where(Eq{"item_type": r.tableName}).Where(Expr("item_id not in (select id from " + r.tableName + ")"))
	c, err := r.executeSQL(ctx, del)
	if err != nil {
		return fmt.Errorf("error cleaning up %s annotations: %w", r.tableName, err)
	}
	if c > 0 {
		log.Debug(ctx, "Clean-up annotations", "table", r.tableName, "totalDeleted", c)
	}
	return nil
}
