package db_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/navidrome/navidrome/db"
	"github.com/pressly/goose/v3"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var migratedTemplate string

var _ = BeforeSuite(func() {
	ctx := GinkgoT().Context()
	dir, err := os.MkdirTemp("", "navidrome_db_template")
	Expect(err).ToNot(HaveOccurred())
	DeferCleanup(func() { _ = os.RemoveAll(dir) })
	migratedTemplate = filepath.Join(dir, "migrated.db")
	d := migrate(ctx, migratedTemplate, 0)
	Expect(d.Close()).To(Succeed())
})

func migrate(ctx context.Context, dsn string, upTo int64) *sql.DB {
	GinkgoHelper()
	d, err := sql.Open(db.Dialect, dsn)
	Expect(err).ToNot(HaveOccurred())
	d.SetMaxOpenConns(1) // non-shared :memory:, a second conn would be an empty DB

	_, err = d.ExecContext(ctx, "PRAGMA foreign_keys=off")
	Expect(err).ToNot(HaveOccurred())
	goose.SetBaseFS(db.EmbedMigrations)
	goose.SetLogger(goose.NopLogger())
	DeferCleanup(func() { goose.SetBaseFS(nil) })
	Expect(goose.SetDialect(db.Dialect)).To(Succeed())
	if upTo == 0 {
		Expect(goose.UpContext(ctx, d, "migrations")).To(Succeed())
	} else {
		Expect(goose.UpToContext(ctx, d, "migrations", upTo)).To(Succeed())
	}
	return d
}

// newDB returns a database migrated up to the given goose version (0 = fully
// migrated, copied from the suite's template).
func newDB(ctx context.Context, upTo int64) *sql.DB {
	GinkgoHelper()
	var d *sql.DB
	if upTo == 0 {
		data, err := os.ReadFile(migratedTemplate)
		Expect(err).ToNot(HaveOccurred())
		path := filepath.Join(GinkgoT().TempDir(), "migrated.db")
		Expect(os.WriteFile(path, data, 0600)).To(Succeed())
		d, err = sql.Open(db.Dialect, path)
		Expect(err).ToNot(HaveOccurred())
		d.SetMaxOpenConns(1)
		_, err = d.ExecContext(ctx, "PRAGMA foreign_keys=off")
		Expect(err).ToNot(HaveOccurred())
	} else {
		d = migrate(ctx, "file::memory:", upTo)
	}
	DeferCleanup(func() { _ = d.Close() })
	return d
}

// writeMismatchedIndex adds an index declared over a different column than the one it
// was populated from, so integrity_check reports one issue per row and quick_check none.
func writeMismatchedIndex(ctx context.Context, path string, rows int) {
	GinkgoHelper()
	d, err := sql.Open(db.Dialect, path)
	Expect(err).ToNot(HaveOccurred())
	d.SetMaxOpenConns(1)
	for _, stmt := range []string{
		`create table t(a, b)`,
		fmt.Sprintf(`with recursive s(x) as (select 1 union all select x+1 from s where x < %d)
		 insert into t select x, x + 10000 from s`, rows),
		`create index i on t(a)`,
		`pragma writable_schema=on`,
		`update sqlite_master set sql = 'CREATE INDEX i ON t(b)' where name = 'i'`,
	} {
		_, err := d.ExecContext(ctx, stmt)
		Expect(err).ToNot(HaveOccurred())
	}
	Expect(d.Close()).To(Succeed()) // reopen so SQLite reparses the doctored schema
}

func openMismatchedIndexDB(ctx context.Context, rows int) *sql.DB {
	GinkgoHelper()
	path := filepath.Join(GinkgoT().TempDir(), "mismatched.db")
	writeMismatchedIndex(ctx, path, rows)

	d, err := sql.Open(db.Dialect, path)
	Expect(err).ToNot(HaveOccurred())
	d.SetMaxOpenConns(1)
	DeferCleanup(func() { _ = d.Close() })
	return d
}

var _ = Describe("IsFTSCorruptionOnly", func() {
	It("is true when every issue mentions an FTS search table", func() {
		Expect(db.IsFTSCorruptionOnly([]string{
			`fts5: corruption found reading blob 42 from table "media_file_fts"`,
			`malformed inverted index for FTS5 table main.album_fts`,
			`fts5: corruption in "artist_fts"`,
		})).To(BeTrue())
	})

	It("is false when any issue is outside the FTS search tables", func() {
		Expect(db.IsFTSCorruptionOnly([]string{
			`fts5: corruption found reading blob 42 from table "media_file_fts"`,
			`*** in database main ***`,
		})).To(BeFalse())
	})

	It("is false when there are no issues", func() {
		Expect(db.IsFTSCorruptionOnly(nil)).To(BeFalse())
	})
})

var _ = Describe("RebuildFTS schema guard", func() {
	var ctx context.Context

	BeforeEach(func() {
		ctx = GinkgoT().Context()
	})

	It("refuses to run on a schema older than the FTS migration", func() {
		old := newDB(ctx, db.FTSSearchMigration-1)

		err := db.RebuildFTS(ctx, old)
		Expect(err).To(MatchError(ContainSubstring("migration")))
	})

	It("refuses to run on a database that was never migrated", func() {
		empty, err := sql.Open(db.Dialect, "file::memory:")
		Expect(err).ToNot(HaveOccurred())
		empty.SetMaxOpenConns(1)
		DeferCleanup(func() { _ = empty.Close() })

		Expect(db.RebuildFTS(ctx, empty)).To(MatchError(ContainSubstring("start Navidrome once")))
	})

	It("runs on a post-FTS schema even when newer migrations are pending", func() {
		behind := newDB(ctx, 20260702152457)

		Expect(db.RebuildFTS(ctx, behind)).To(Succeed())
	})
})

var _ = Describe("Repair", func() {
	var (
		ctx      context.Context
		database *sql.DB
	)

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		database = newDB(ctx, 0)

		for _, stmt := range []string{
			`insert into artist(id, name, search_normalized) values ('ar-1', 'Ramones', 'ramones')`,
			`insert into album(id, name, search_normalized) values ('al-1', 'Rocket to Russia', 'rocket to russia')`,
			`insert into media_file(id, title, search_normalized) values ('mf-1', 'Teenage Lobotomy', 'teenage lobotomy')`,
			`insert into media_file(id, title, search_normalized) values ('mf-2', 'Rockaway Beach', 'rockaway beach')`,
		} {
			_, err := database.ExecContext(ctx, stmt)
			Expect(err).ToNot(HaveOccurred())
		}
	})

	corruptFTS := func(table string) {
		// 8+ bytes of garbage: a 4-byte blob still parses as a valid empty structure record
		_, err := database.ExecContext(ctx, `update `+table+`_data set block = x'deadbeefdeadbeef' where id > 1`) //nolint:gosec
		Expect(err).ToNot(HaveOccurred())
	}

	searchFTS := func(table, term string) int {
		var count int
		err := database.QueryRowContext(ctx, `select count(*) from `+table+` where `+table+` match ?`, term).Scan(&count)
		Expect(err).ToNot(HaveOccurred())
		return count
	}

	// ftsSchema returns name -> whitespace-normalized DDL for the FTS tables,
	// their shadow tables, and their triggers.
	ftsSchema := func() map[string]string {
		rows, err := database.QueryContext(ctx,
			`select name, sql from sqlite_master where name like '%_fts%' and sql is not null`)
		Expect(err).ToNot(HaveOccurred())
		defer rows.Close()
		ws := regexp.MustCompile(`\s+`)
		schema := map[string]string{}
		for rows.Next() {
			var name, ddl string
			Expect(rows.Scan(&name, &ddl)).To(Succeed())
			schema[name] = ws.ReplaceAllString(ddl, " ")
		}
		Expect(rows.Err()).To(Succeed())
		return schema
	}

	Describe("IntegrityCheck", func() {
		It("reports corruption in an FTS index", func() {
			corruptFTS("media_file_fts")
			issues, truncated, err := db.IntegrityCheck(ctx, database)
			Expect(err).ToNot(HaveOccurred())
			Expect(issues).ToNot(BeEmpty())
			Expect(strings.Join(issues, "\n")).To(ContainSubstring("media_file_fts"))
			Expect(truncated).To(BeFalse())
		})

		It("flags the issue list as truncated when there are more issues than the limit", func() {
			broken := openMismatchedIndexDB(ctx, 300)

			issues, truncated, err := db.IntegrityCheck(ctx, broken)
			Expect(err).ToNot(HaveOccurred())
			Expect(issues).To(HaveLen(100))
			Expect(truncated).To(BeTrue())
		})

		It("does not flag truncation when the issues exactly fill the limit", func() {
			broken := openMismatchedIndexDB(ctx, 100)

			issues, truncated, err := db.IntegrityCheck(ctx, broken)
			Expect(err).ToNot(HaveOccurred())
			Expect(issues).To(HaveLen(100))
			Expect(truncated).To(BeFalse())
		})
	})

	Describe("ForeignKeyCheck", func() {
		It("reports rows referencing missing parents", func() {
			_, err := database.ExecContext(ctx,
				`insert into media_file(id, title, library_id) values ('mf-bad', 'Orphan', 999)`)
			Expect(err).ToNot(HaveOccurred())

			violations, err := db.ForeignKeyCheck(ctx, database)
			Expect(err).ToNot(HaveOccurred())
			Expect(violations).To(HaveLen(1))
			Expect(violations[0].Table).To(Equal("media_file"))
			Expect(violations[0].Parent).To(Equal("library"))
			Expect(violations[0].Count).To(BeNumerically("==", 1))
		})
	})

	Describe("VerifyFTS", func() {
		It("fails on a corrupted index, naming the table", func() {
			corruptFTS("album_fts")
			Expect(db.VerifyFTS(ctx, database)).To(MatchError(ContainSubstring("album_fts")))
		})
	})

	Describe("RebuildFTS", func() {
		It("repairs a corrupted FTS index", func() {
			corruptFTS("media_file_fts")

			Expect(db.RebuildFTS(ctx, database)).To(Succeed())

			issues, _, err := db.IntegrityCheck(ctx, database)
			Expect(err).ToNot(HaveOccurred())
			Expect(issues).To(BeEmpty())
			Expect(db.VerifyFTS(ctx, database)).To(Succeed())
			Expect(searchFTS("media_file_fts", "lobotomy")).To(Equal(1))
			Expect(searchFTS("album_fts", "russia")).To(Equal(1))
			Expect(searchFTS("artist_fts", "ramones")).To(Equal(1))
		})

		It("recreates tables and triggers dropped by hand", func() {
			for _, table := range db.FTSTables {
				for _, suffix := range db.FTSTriggerSuffixes {
					_, err := database.ExecContext(ctx, string("drop trigger "+table+suffix))
					Expect(err).ToNot(HaveOccurred())
				}
				_, err := database.ExecContext(ctx, string("drop table "+table))
				Expect(err).ToNot(HaveOccurred())
			}

			Expect(db.RebuildFTS(ctx, database)).To(Succeed())

			Expect(searchFTS("media_file_fts", "rockaway")).To(Equal(1))
		})

		It("rolls back and keeps the old index when the rebuild fails", func() {
			// Triggers go first: SQLite refuses to drop a column they reference.
			for _, suffix := range db.FTSTriggerSuffixes {
				_, err := database.ExecContext(ctx, string("drop trigger media_file_fts"+suffix))
				Expect(err).ToNot(HaveOccurred())
			}
			_, err := database.ExecContext(ctx, `alter table media_file drop column disc_subtitle`)
			Expect(err).ToNot(HaveOccurred())

			Expect(db.RebuildFTS(ctx, database)).ToNot(Succeed())

			Expect(searchFTS("media_file_fts", "lobotomy")).To(Equal(1))
			Expect(searchFTS("album_fts", "russia")).To(Equal(1))
		})

		It("produces the same schema as the migration", func() {
			migrated := ftsSchema()
			Expect(migrated).ToNot(BeEmpty())

			Expect(db.RebuildFTS(ctx, database)).To(Succeed())

			Expect(ftsSchema()).To(Equal(migrated))
		})

		It("leaves working triggers behind", func() {
			Expect(db.RebuildFTS(ctx, database)).To(Succeed())

			_, err := database.ExecContext(ctx,
				`insert into artist(id, name, search_normalized) values ('ar-2', 'Blondie', 'blondie')`)
			Expect(err).ToNot(HaveOccurred())
			Expect(searchFTS("artist_fts", "blondie")).To(Equal(1))

			_, err = database.ExecContext(ctx, `delete from artist where id = 'ar-2'`)
			Expect(err).ToNot(HaveOccurred())
			Expect(searchFTS("artist_fts", "blondie")).To(BeZero())
		})
	})
})
