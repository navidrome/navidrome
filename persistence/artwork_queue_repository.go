package persistence

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
)

// enqueueChunkSize keeps each multi-row insert under SQLite's bind-variable limit (at most 7 vars per row).
const enqueueChunkSize = 100

// enqueueColumns are written by every insert, in this order; the INSERT..SELECT forms must project them to
// match. DequeueBatch also selects exactly these, to leave the drain's rows free of the trace it never reads.
var enqueueColumns = []SQL{"item_kind", "item_id", "image_type", "priority", "attempts", "retry_at", "enqueued_at"}

type artworkQueueRepository struct {
	sqlRepository
}

func newArtworkQueueRepository(db DBTX) model.ArtworkQueueRepository {
	return &artworkQueueRepository{newRepository[model.ArtworkQueueItem](db, "artwork_queue", tableConfig{})}
}

func (r *artworkQueueRepository) Get(ctx context.Context, kind model.Kind, id, imageType string) (*model.ArtworkQueueItem, error) {
	res, err := r.queryOne[model.ArtworkQueueItem](ctx, Select("*").From(r.tableName).
		Where(Eq{"item_kind": kind.Prefix(), "item_id": id, "image_type": imageType}))
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// Enqueue starts a fresh lifecycle: it resets enqueued_at (so a fresh request does not inherit an old
// row's spent retry budget) and clears trace (so explain does not show a prior failure at attempts 0).
func (r *artworkQueueRepository) Enqueue(ctx context.Context, items ...model.ArtworkQueueItem) error {
	return r.enqueue(ctx, `ON CONFLICT (item_kind, item_id, image_type) DO UPDATE SET
		priority = MAX(priority, excluded.priority), retry_at = `+restartedRetryAt+`,
		attempts = 0, enqueued_at = excluded.enqueued_at, trace = '[]'`, items)
}

// RestartIfQueued's new retry_at fails an in-flight worker's DeleteIfUnchanged, so the row outlives a
// stale result. Keep the reset in step with Enqueue's conflict clause.
func (r *artworkQueueRepository) RestartIfQueued(ctx context.Context, kind model.Kind, ids ...string) error {
	now := time.Now()
	for chunk := range slices.Chunk(ids, artworkBatchSize) {
		upd := Update(r.tableName).
			Set("retry_at", Expr(restartedRetryAt)).
			Set("attempts", 0).Set("enqueued_at", now).Set("trace", "[]").
			Where(Eq{"item_kind": kind.Prefix(), "item_id": chunk})
		if _, err := r.executeSQL(ctx, upd); err != nil {
			return err
		}
	}
	return nil
}

// dbNowMillis is SQLite's clock in Unix milliseconds, read when the statement runs, not when Go built it.
const dbNowMillis SQL = "(CAST(strftime('%s', 'now') AS INTEGER) * 1000 + CAST(substr(strftime('%f', 'now'), 4) AS INTEGER))"

// restartedRetryAt is the time the reset runs, or 1 ms after it when retry_at is not yet in the past. A worker
// only holds a retry_at it dequeued before then, so the token changes even after a wait for the write lock.
const restartedRetryAt SQL = "CASE WHEN retry_at >= " + dbNowMillis + " THEN " + dbNowMillis + " + 1 ELSE " + dbNowMillis + " END"

func (r *artworkQueueRepository) EnqueuePreservingBackoff(ctx context.Context, items ...model.ArtworkQueueItem) error {
	return r.enqueue(ctx, `ON CONFLICT (item_kind, item_id, image_type) DO UPDATE SET
		priority = MAX(priority, excluded.priority)`, items)
}

func (r *artworkQueueRepository) EnqueueAllMissing(ctx context.Context, kind model.Kind, priority int) (int64, error) {
	entityTable, ok := artworkOwnerTables[kind]
	if !ok {
		return 0, fmt.Errorf("artwork queue: no entity table for kind %q", kind.Prefix())
	}
	now := time.Now()
	return r.insertIfNotQueued(ctx, "", `SELECT ?, id, ?, ?, 0, ?, ?
		FROM `+entityTable+`
		WHERE id NOT IN (SELECT item_id FROM `+itemArtworkTable+` WHERE item_kind = ?)`,
		kind.Prefix(), model.ImageTypePrimary, priority, now, now, kind.Prefix())
}

func (r *artworkQueueRepository) EnqueueIfMissing(ctx context.Context, items ...model.ArtworkQueueItem) error {
	now := time.Now()
	for chunk := range slices.Chunk(items, enqueueChunkSize) {
		rows := make([]SQL, 0, len(chunk))
		args := make([]any, 0, len(chunk)*4+2)
		for _, it := range chunk {
			rows = append(rows, "(?,?,?,?)")
			args = append(args, it.ItemKind, it.ItemID, cmp.Or(it.ImageType, model.ImageTypePrimary), it.Priority)
		}
		args = append(args, now, now)
		_, err := r.insertIfNotQueued(ctx,
			`WITH new_items(item_kind, item_id, image_type, priority) AS (VALUES `+Join(rows, ",")+`) `,
			`SELECT n.item_kind, n.item_id, n.image_type, n.priority, 0, ?, ?
			FROM new_items n
			WHERE NOT EXISTS (
				SELECT 1 FROM `+itemArtworkTable+` ia
				WHERE ia.item_kind = n.item_kind AND ia.item_id = n.item_id AND ia.image_type = n.image_type)`,
			args...)
		if err != nil {
			return err
		}
	}
	return nil
}

// skipIfQueued uses DO NOTHING on purpose: a recheck must not bump the priority or retry_at of an
// already-queued item.
const skipIfQueued SQL = ` ON CONFLICT (item_kind, item_id, image_type) DO NOTHING`

// insertIfNotQueued inserts the rows selected by the given SQL, optionally prefixed by a CTE.
func (r *artworkQueueRepository) insertIfNotQueued(ctx context.Context, with, sql SQL, args ...any) (int64, error) {
	return r.executeSQL(ctx, Expr(with+`INSERT INTO `+r.tableName+
		` (`+Join(enqueueColumns, ", ")+`) `+sql+skipIfQueued, args...))
}

// artworkSourceFilter selects item_artwork rows of a kind; no sources means every source, "" the
// absent state, and ArtworkSourceFailed the absent states that gave up. Several are a union, so
// asking for both absent and failed is just absent.
func artworkSourceFilter(kind model.Kind, sources []string) Sqlizer {
	f := And{Eq{"item_kind": kind.Prefix()}}
	if len(sources) == 0 {
		return f
	}
	stored := slices.DeleteFunc(slices.Clone(sources), func(s string) bool { return s == model.ArtworkSourceFailed })
	var match Or
	if len(stored) > 0 {
		match = append(match, Eq{"source": stored})
	}
	if len(stored) != len(sources) {
		match = append(match, And{Eq{"hash": ""}, NotEq{"last_failure": ""}})
	}
	return append(f, match)
}

func (r *artworkQueueRepository) CountBySource(ctx context.Context, kind model.Kind, sources []string) (int64, error) {
	return r.queryValue[int64](ctx, Select("count(*) as count").From(itemArtworkTable).
		Where(artworkSourceFilter(kind, sources)))
}

func (r *artworkQueueRepository) SourcesInUse(ctx context.Context, kind model.Kind) ([]string, error) {
	return Select("distinct source").From(itemArtworkTable).
		Where(Eq{"item_kind": kind.Prefix()}).Column[string](ctx, r.db)
}

// EnqueueBySource deliberately leaves item_artwork alone: clearing state in bulk would blank the
// library's artwork until every item is resolved again.
func (r *artworkQueueRepository) EnqueueBySource(ctx context.Context, kind model.Kind, sources []string, priority int) (int64, error) {
	now := time.Now()
	sel := Select("item_kind", "item_id", "image_type").
		ColumnExpr("?", priority).ColumnExpr("0").ColumnExpr("?", now).ColumnExpr("?", now).
		From(itemArtworkTable).Where(artworkSourceFilter(kind, sources))
	return r.executeSQL(ctx, Insert(r.tableName).Columns(enqueueColumns...).Select(sel).Suffix(skipIfQueued))
}

func (r *artworkQueueRepository) enqueue(ctx context.Context, conflict SQL, items []model.ArtworkQueueItem) error {
	now := time.Now()
	for chunk := range slices.Chunk(items, enqueueChunkSize) {
		ins := Insert(r.tableName).Columns(enqueueColumns...)
		for _, it := range chunk {
			ins = ins.Values(it.ItemKind, it.ItemID, cmp.Or(it.ImageType, model.ImageTypePrimary), it.Priority, 0, now, now)
		}
		ins = ins.Suffix(conflict)
		if _, err := r.executeSQL(ctx, ins); err != nil {
			return err
		}
	}
	return nil
}

func (r *artworkQueueRepository) DequeueBatch(ctx context.Context, n int, kinds ...string) ([]model.ArtworkQueueItem, error) {
	base := Select(enqueueColumns...).From(r.tableName).Where(LtOrEq{"retry_at": time.Now()})
	arms := []any{base}
	if len(kinds) > 0 {
		// One arm per kind reads ix_artwork_queue_drain in order and SQLite merges them. With item_kind IN (...),
		// it sorts every queued row of those kinds on each call instead.
		arms = arms[:0]
		for _, kind := range slices.Compact(slices.Sorted(slices.Values(kinds))) {
			arms = append(arms, base.Where(Eq{"item_kind": kind}))
		}
	}
	q := Expr(Join(slices.Repeat([]SQL{"?"}, len(arms)), " UNION ALL ")+" ORDER BY priority DESC, enqueued_at ASC LIMIT ?",
		append(arms, n)...)
	return q.All[[]model.ArtworkQueueItem](ctx, r.db)
}

func (r *artworkQueueRepository) MarkFailedIfUnchanged(ctx context.Context, kind, id, imageType string, seenRetryAt, retryAt time.Time, trace string) error {
	upd := Update(r.tableName).
		Set("attempts", Expr("attempts + 1")).
		Set("retry_at", retryAt).
		Set("trace", trace).
		Where(Eq{"item_kind": kind, "item_id": id, "image_type": imageType, "retry_at": seenRetryAt})
	_, err := r.executeSQL(ctx, upd)
	return err
}

func (r *artworkQueueRepository) DeleteIfUnchanged(ctx context.Context, kind, id, imageType string, retryAt time.Time) error {
	return r.delete(ctx, Eq{"item_kind": kind, "item_id": id, "image_type": imageType, "retry_at": retryAt})
}

func (r *artworkQueueRepository) PurgeDangling(ctx context.Context) (int64, error) {
	return purgeDangling(ctx, r.sqlRepository)
}

// artworkQueueFilter returns no conditions for an empty filter, so an unfiltered DELETE keeps
// SQLite's truncate path. It ignores retry_at: a backing-off row is pending work too.
func artworkQueueFilter(kinds []model.Kind, priorities []int) And {
	var f And
	if len(kinds) > 0 {
		f = append(f, Eq{"item_kind": model.KindPrefixes(kinds)})
	}
	if len(priorities) > 0 {
		f = append(f, Eq{"priority": priorities})
	}
	return f
}

// CountQueued shares its filter with PurgeQueued, so a preview cannot count rows the delete misses.
func (r *artworkQueueRepository) CountQueued(ctx context.Context, kinds []model.Kind, priorities []int) ([]model.ArtworkQueueStat, error) {
	sel := Select("item_kind", "priority", "count(*) as count").From(r.tableName).
		GroupBy("item_kind", "priority").OrderBy("item_kind", "priority desc")
	if f := artworkQueueFilter(kinds, priorities); len(f) > 0 {
		sel = sel.Where(f)
	}
	return r.queryAll[[]model.ArtworkQueueStat](ctx, sel)
}

func (r *artworkQueueRepository) PurgeQueued(ctx context.Context, kinds []model.Kind, priorities []int) (int64, error) {
	del := Delete(r.tableName)
	if f := artworkQueueFilter(kinds, priorities); len(f) > 0 {
		del = del.Where(f)
	}
	return r.executeSQL(ctx, del)
}

func (r *artworkQueueRepository) Count(ctx context.Context) (int64, error) {
	return r.queryValue[int64](ctx, Select("count(*) as count").From(r.tableName))
}

var _ model.ArtworkQueueRepository = (*artworkQueueRepository)(nil)
