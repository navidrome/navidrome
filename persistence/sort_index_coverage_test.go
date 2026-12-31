package persistence

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"regexp"
	"slices"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/request"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

// These tests guard against sort options silently losing index support: adding or
// changing a sort mapping, or dropping/renaming an index in a migration, must not
// reintroduce full-table temp B-tree sorts on the large tables. Those are
// catastrophic on big libraries but invisible on dev-sized ones, which is how the
// unindexed album/artist song sorts went unnoticed for years.
//
// Every sort mapping is checked automatically: the real ORDER BY is built via
// buildSortOrder (both directions) and verified with EXPLAIN QUERY PLAN against
// the migrated test schema. The planner's choice is deterministic even on an
// empty table. A sort passes when the plan has no full "USE TEMP B-TREE FOR
// ORDER BY" step; an incremental sort of tie groups ("... FOR LAST TERM OF ORDER
// BY") is fine, as it only sorts rows with equal leading columns.
//
// A new sort mapping therefore fails this test until a matching index is created.
// The only escape hatch is exceptions, for sorts that cannot be served by a table index
// (random, annotation-join columns, JSON expressions) or are not worth one: declaring
// one requires writing down the reason, making the trade-off visible in review. The
// checks run with the default config: PreferSortTags=true rewrites
// mappings to coalesce expressions with no matching indexes (used by ~0.1% of
// installations, per insights), and is out of scope here.
var _ = Describe("Sort index coverage", func() {
	conn := db.Db()

	type repoCase struct {
		table   string
		newRepo func(ctx context.Context) *sqlRepository
		// sort mapping -> reason it cannot be served by an index
		exceptions map[string]string
	}

	cases := []repoCase{
		{
			table: "media_file",
			newRepo: func(ctx context.Context) *sqlRepository {
				return &newSQLStore(testDB()).MediaFile().(*mediaFileRepository).sqlRepository
			},
			exceptions: map[string]string{
				"random":     "not a column sort",
				"starred_at": "sorts on annotation join columns",
				"rated_at":   "sorts on annotation join columns",
				"play_count": "sorts on annotation join columns",
				"play_date":  "sorts on annotation join columns",
				"rating":     "sorts on annotation join columns",
				"comment":    "UI-sortable but rarely used; not worth an index",
			},
		},
		{
			table: "album",
			newRepo: func(ctx context.Context) *sqlRepository {
				return &newSQLStore(testDB()).Album().(*albumRepository).sqlRepository
			},
			exceptions: map[string]string{
				"random":       "not a column sort",
				"starred_at":   "sorts on annotation join columns",
				"rated_at":     "sorts on annotation join columns",
				"max_year":     "coalesce expression over original_date/max_year, no expression index",
				"release_date": "coalesce expression over release_date/date/max_year, no expression index",
			},
		},
		{
			table: "artist",
			newRepo: func(ctx context.Context) *sqlRepository {
				return &newSQLStore(testDB()).Artist().(*artistRepository).sqlRepository
			},
			exceptions: map[string]string{ //nolint:gosec // G101 false positive, same as the artist sortMappings
				"starred_at":             "sorts on annotation join columns",
				"rated_at":               "sorts on annotation join columns",
				"song_count":             "JSON expression over stats column",
				"album_count":            "JSON expression over stats column",
				"size":                   "JSON expression over stats column",
				"maincredit_song_count":  "aggregate over JSON stats",
				"maincredit_album_count": "aggregate over JSON stats",
				"maincredit_size":        "aggregate over JSON stats",
			},
		},
	}

	newCtx := func() context.Context {
		ctx := log.NewContext(GinkgoT().Context())
		return request.WithUser(ctx, model.User{ID: "userid"})
	}

	for _, c := range cases {
		It("uses an index for every sort mapping on "+c.table, func() {
			r := c.newRepo(newCtx())
			for _, sort := range slices.Sorted(maps.Keys(r.sortMappings)) {
				if _, ok := c.exceptions[sort]; ok {
					continue
				}
				for _, dir := range []string{"asc", "desc"} {
					orderBy := r.buildSortOrder(sort, dir)
					Expect(checkSortUsesIndex(conn, c.table, orderBy)).To(Succeed(),
						"sort %q (%s) on table %q needs an index. Create one matching its ORDER BY, or, if it cannot be served by an index, add it to exceptions with the reason",
						sort, dir, c.table)
				}
			}
		})

		It("has no stale exceptions entries for "+c.table, func() {
			r := c.newRepo(newCtx())
			for _, sort := range slices.Sorted(maps.Keys(c.exceptions)) {
				Expect(r.sortMappings).To(HaveKey(sort),
					"exceptions entry %q on table %q does not match any sort mapping - remove it", sort, c.table)
			}
		})
	}

	DescribeTable("uses an index for recently_added in every RecentlyAddedBy mode",
		func(mode string) {
			conf.Update(func(c *conf.Options) { c.RecentlyAddedBy = mode })
			for _, c := range cases[:2] { // media_file and album
				r := c.newRepo(newCtx())
				for _, dir := range []string{"asc", "desc"} {
					orderBy := r.buildSortOrder("recently_added", dir)
					Expect(checkSortUsesIndex(conn, c.table, orderBy)).To(Succeed(),
						"sort recently_added (%s) on table %q", dir, c.table)
				}
			}
		},
		Entry("scan", consts.RecentlyAddedByScan),
		Entry("modtime", consts.RecentlyAddedByModTime),
		Entry("birth", consts.RecentlyAddedByBirth),
	)

	// Clients can sort by any column, not just the sort mappings. Most columns have no index; these do, and
	// no other query uses them, so this keeps them from being dropped as unused.
	DescribeTable("uses an index for client column sorts that have one",
		func(table, column string) {
			repos := map[string]*sqlRepository{
				"album":      &newSQLStore(testDB()).Album().(*albumRepository).sqlRepository,
				"media_file": &newSQLStore(testDB()).MediaFile().(*mediaFileRepository).sqlRepository,
				"playlist":   &newSQLStore(testDB()).Playlist().(*playlistRepository).sqlRepository,
			}
			r := repos[table]
			Expect(r.isField(column)).To(BeTrue(), "%s.%s is no longer a client sort", table, column)
			for _, dir := range []string{"asc", "desc"} {
				Expect(checkSortUsesIndex(conn, table, r.buildSortOrder(column, dir))).To(Succeed())
			}
		},
		Entry(nil, "album", "genre"),
		Entry(nil, "album", "mbz_album_type"),
		Entry(nil, "album", "order_album_artist_name"),
		Entry(nil, "media_file", "codec"),
		Entry(nil, "media_file", "sample_rate"),
		Entry(nil, "playlist", "created_at"),
		Entry(nil, "playlist", "updated_at"),
		Entry(nil, "playlist", "evaluated_at"),
		Entry(nil, "playlist", "size"),
	)
})

// Matches the full-sort step only: incremental tie-group sorts are reported as
// "USE TEMP B-TREE FOR LAST TERM OF ORDER BY" (or "LAST N TERMS") and are allowed.
var fullTempBTreeSort = regexp.MustCompile(`USE TEMP B-TREE FOR ORDER BY`)

func queryPlan(conn interface {
	Query(string, ...any) (*sql.Rows, error)
}, query string, args ...any) ([]string, error) {
	rows, err := conn.Query("explain query plan "+query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var details []string
	for rows.Next() {
		var detail string
		if err := rows.Scan(new(int), new(int), new(int), &detail); err != nil {
			return nil, err
		}
		details = append(details, detail)
	}
	return details, rows.Err()
}

// querySpy records every statement run through it, so a test can check the plan of the SQL a repository
// method really builds.
type querySpy struct {
	sqlb.DBTX
	statements []spiedStatement
}

type spiedStatement struct {
	query string
	args  []any
}

func (s *querySpy) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	s.statements = append(s.statements, spiedStatement{query, args})
	return s.DBTX.QueryContext(ctx, query, args...)
}

func (s *querySpy) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	s.statements = append(s.statements, spiedStatement{query, args})
	return s.DBTX.ExecContext(ctx, query, args...)
}

func (s *querySpy) last() spiedStatement {
	GinkgoHelper()
	Expect(s.statements).ToNot(BeEmpty())
	return s.statements[len(s.statements)-1]
}

// plan returns the query plan of a recorded statement.
func (s *querySpy) plan(stmt spiedStatement) []string {
	GinkgoHelper()
	conn := s.DBTX.(interface {
		Query(string, ...any) (*sql.Rows, error)
	})
	plan, err := queryPlan(conn, stmt.query, stmt.args...)
	Expect(err).ToNot(HaveOccurred())
	return plan
}

func checkSortUsesIndex(conn *sql.DB, table string, orderBy sqlb.SQL) error {
	details, err := queryPlan(conn, fmt.Sprintf("select * from %s order by %s limit 15", table, orderBy))
	if err != nil {
		return fmt.Errorf("explain query plan failed for order by %q: %w", orderBy, err)
	}
	if slices.ContainsFunc(details, fullTempBTreeSort.MatchString) {
		return fmt.Errorf("no index satisfies ORDER BY %s - plan: %v", orderBy, details)
	}
	return nil
}
