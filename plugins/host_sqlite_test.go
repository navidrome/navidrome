package plugins

import (
	"context"
	"encoding/binary"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/navidrome/navidrome/conf"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("SQLiteService", func() {
	var ctx context.Context
	var tmpDir string

	newService := func(manifestSize string, adminSize int64) *sqliteServiceImpl {
		GinkgoHelper()
		svc, err := newSQLiteService(ctx, "test_plugin", &SQLitePermission{MaxSize: new(manifestSize)}, adminSize)
		Expect(err).ToNot(HaveOccurred())
		DeferCleanup(svc.Close)
		return svc
	}

	count := func(svc *sqliteServiceImpl, table string) int64 {
		GinkgoHelper()
		_, rows, err := svc.Query(ctx, "SELECT count(*) FROM "+table, nil)
		Expect(err).ToNot(HaveOccurred())
		return rows[0][0].(int64)
	}

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		tmpDir = GinkgoT().TempDir()
		conf.Update(func(c *conf.Options) { c.DataFolder = conf.NewDir(tmpDir) })
	})

	It("stores the database in the plugin's data folder", func() {
		svc := newService("1MB", 0)
		_, _, err := svc.Exec(ctx, "CREATE TABLE t (x)", nil)
		Expect(err).ToNot(HaveOccurred())
		Expect(filepath.Join(tmpDir, "plugins", "test_plugin", "sqlite.db")).To(BeAnExistingFile())
	})

	It("fails to open with an invalid manifest size", func() {
		_, err := newSQLiteService(ctx, "test_plugin", &SQLitePermission{MaxSize: new("lots")}, 0)
		Expect(err).To(MatchError(ContainSubstring(`invalid maxSize: invalid size "lots"`)))
	})

	Describe("size cap", func() {
		// fill inserts 1KB rows until the database is full, and returns how many fit.
		fill := func(svc *sqliteServiceImpl) int {
			GinkgoHelper()
			_, _, err := svc.Exec(ctx, "CREATE TABLE IF NOT EXISTS blobs (id INTEGER PRIMARY KEY, v BLOB)", nil)
			Expect(err).ToNot(HaveOccurred())
			for n := range 2000 {
				if _, _, err = svc.Exec(ctx, "INSERT INTO blobs (v) VALUES (randomblob(1024))", nil); err != nil {
					Expect(err).To(MatchError(ContainSubstring("database or disk is full")))
					return n
				}
			}
			Fail("the database never filled up")
			return 0
		}

		It("fails writes at the limit, and still allows reads and deletes", func() {
			svc := newService("32KB", 0)
			inserted := fill(svc)
			Expect(inserted).To(BeNumerically(">", 0))

			Expect(count(svc, "blobs")).To(BeEquivalentTo(inserted))
			affected, _, err := svc.Exec(ctx, "DELETE FROM blobs WHERE id % 2 = 0", nil)
			Expect(err).ToNot(HaveOccurred())
			Expect(affected).To(BeEquivalentTo(inserted / 2))

			_, _, err = svc.Exec(ctx, "INSERT INTO blobs (v) VALUES (randomblob(1024))", nil)
			Expect(err).ToNot(HaveOccurred())
		})

		DescribeTable("uses the admin size when set, or else the manifest size",
			func(manifestSize string, adminSize int64, minRows, maxRows int) {
				Expect(fill(newService(manifestSize, adminSize))).To(And(
					BeNumerically(">=", minRows), BeNumerically("<", maxRows)))
			},
			Entry("manifest size without an admin cap", "64KB", int64(0), 32, 64),
			Entry("an admin size lower than the manifest's", "64KB", int64(32*1000), 1, 32),
			Entry("an admin size higher than the manifest's", "32KB", int64(64*1000), 32, 64),
		)

		It("keeps the data when reopened with a cap below its size, and blocks growth", func() {
			svc := newService("64KB", 0)
			inserted := fill(svc)
			Expect(svc.Close()).To(Succeed())

			svc = newService("64KB", 16*1000)
			Expect(count(svc, "blobs")).To(BeEquivalentTo(inserted))
			_, _, err := svc.Exec(ctx, "INSERT INTO blobs (v) VALUES (randomblob(1024))", nil)
			Expect(err).To(MatchError(ContainSubstring("database or disk is full")))
		})
	})

	Describe("WAL size", func() {
		const update = "UPDATE t SET v = v + 1 WHERE id = 1"
		var svc *sqliteServiceImpl

		walSize := func() int64 {
			GinkgoHelper()
			fi, err := os.Stat(filepath.Join(tmpDir, "plugins", "test_plugin", "sqlite.db-wal"))
			Expect(err).ToNot(HaveOccurred())
			return fi.Size()
		}

		BeforeEach(func() {
			svc = newService("32KB", 0)
			_, _, err := svc.Exec(ctx, `CREATE TABLE t (id INTEGER PRIMARY KEY, v INTEGER);
				INSERT INTO t WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c LIMIT 300) SELECT x, 0 FROM c`, nil)
			Expect(err).ToNot(HaveOccurred())
		})

		It("checkpoints often enough to keep the WAL well under the cap", func() {
			var peak int64
			for range 1000 {
				_, _, err := svc.Exec(ctx, update, nil)
				Expect(err).ToNot(HaveOccurred())
				peak = max(peak, walSize())
			}
			Expect(peak).To(BeNumerically("<", 16*1000))
		})

		It("refuses writes while an open cursor keeps the WAL over the cap, and allows them once it closes", func() {
			_, rows, err := svc.QueryRows(ctx, "SELECT id FROM t", nil)
			Expect(err).ToNot(HaveOccurred())
			_, err = rows.Read(make([]byte, 1))
			Expect(err).ToNot(HaveOccurred())

			for range 2000 {
				if _, _, err = svc.Exec(ctx, update, nil); err != nil {
					break
				}
			}
			Expect(err).To(MatchError(errSQLiteWALFull))
			Expect(walSize()).To(BeNumerically("<", 2*32*1000))
			_, returning, err := svc.QueryRows(ctx, "UPDATE t SET v = v + 1 WHERE id = 1 RETURNING v", nil)
			Expect(err).ToNot(HaveOccurred())
			_, err = io.ReadAll(returning)
			Expect(err).To(MatchError(errSQLiteWALFull))
			Expect(returning.Close()).To(Succeed())

			Expect(rows.Close()).To(Succeed())
			_, returning, err = svc.QueryRows(ctx, "UPDATE t SET v = v + 1 WHERE id = 1 RETURNING v", nil)
			Expect(err).ToNot(HaveOccurred())
			_, err = io.ReadAll(returning)
			Expect(err).ToNot(HaveOccurred())
			Expect(returning.Close()).To(Succeed())
			Expect(walSize()).To(BeNumerically("<=", 32*1000))
			_, _, err = svc.Exec(ctx, update, nil)
			Expect(err).ToNot(HaveOccurred())
		})
	})

	Describe("sandbox", func() {
		var svc *sqliteServiceImpl

		BeforeEach(func() {
			var err error
			svc, err = newSQLiteService(ctx, "test_plugin", &SQLitePermission{Migrations: []string{"CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT)"}}, 0)
			Expect(err).ToNot(HaveOccurred())
			DeferCleanup(svc.Close)
		})

		DescribeTable("refuses statements that escape the database or its cap",
			func(statement string) {
				_, _, err := svc.Exec(ctx, os.Expand(statement, func(string) string { return tmpDir }), nil)
				Expect(err).To(HaveOccurred())
			},
			Entry("ATTACH", "ATTACH DATABASE '${dir}/other.db' AS other"),
			Entry("VACUUM", "VACUUM"),
			Entry("VACUUM INTO", "VACUUM INTO '${dir}/copy.db'"),
			Entry("raising max_page_count", "PRAGMA max_page_count = 1000000"),
			Entry("writable_schema", "PRAGMA writable_schema = ON"),
			Entry("journal_mode", "PRAGMA journal_mode = DELETE"),
			Entry("setting page_size", "PRAGMA page_size = 65536"),
			Entry("setting user_version, which tracks the manifest migrations", "PRAGMA user_version = 0"),
			Entry("setting foreign_keys", "PRAGMA foreign_keys = OFF"),
			Entry("table_info", "PRAGMA table_info(t)"),
			Entry("load_extension", "SELECT load_extension('${dir}/ext')"),
			Entry("a temp table", "CREATE TEMP TABLE tt (x)"),
			Entry("a table in the temp schema", "CREATE TABLE temp.tt (x)"),
			Entry("a temp view", "CREATE TEMP VIEW tv AS SELECT 1"),
			Entry("a temp trigger", "CREATE TEMP TRIGGER tr AFTER INSERT ON t BEGIN SELECT 1; END"),
		)

		It("does not write the file of a refused VACUUM INTO", func() {
			_, _, _ = svc.Exec(ctx, "VACUUM INTO '"+filepath.Join(tmpDir, "copy.db")+"'", nil)
			Expect(filepath.Join(tmpDir, "copy.db")).ToNot(BeAnExistingFile())
		})

		DescribeTable("allows the PRAGMAs in the allow-list",
			func(statement string) {
				_, _, err := svc.Query(ctx, statement, nil)
				Expect(err).ToNot(HaveOccurred())
			},
			Entry("reading user_version", "PRAGMA user_version"),
			Entry("reading foreign_keys", "PRAGMA foreign_keys"),
			Entry("reading page_count", "PRAGMA page_count"),
			Entry("reading page_size", "PRAGMA page_size"),
			Entry("reading freelist_count", "PRAGMA freelist_count"),
			Entry("reading max_page_count", "PRAGMA max_page_count"),
			Entry("optimize", "PRAGMA optimize(0x10002)"),
			Entry("quick_check", "PRAGMA quick_check(1)"),
			Entry("integrity_check", "PRAGMA integrity_check(t)"),
			Entry("foreign_key_check", "SELECT * FROM pragma_foreign_key_check('t')"),
		)

		It("lets a plugin without manifest migrations keep its own schema version", func() {
			own := newService("1MB", 0)
			_, _, err := own.Exec(ctx, "PRAGMA user_version = 5", nil)
			Expect(err).ToNot(HaveOccurred())
			_, rows, err := own.Query(ctx, "PRAGMA user_version", nil)
			Expect(err).ToNot(HaveOccurred())
			Expect(rows).To(Equal([][]any{{int64(5)}}))
		})

		It("reopens a database whose own schema version is negative", func() {
			own := newService("1MB", 0)
			_, _, err := own.Exec(ctx, "PRAGMA user_version = -1", nil)
			Expect(err).ToNot(HaveOccurred())
			Expect(own.Close()).To(Succeed())

			_, rows, err := newService("1MB", 0).Query(ctx, "PRAGMA user_version", nil)
			Expect(err).ToNot(HaveOccurred())
			Expect(rows).To(Equal([][]any{{int64(-1)}}))
		})

		DescribeTable("caps a value at 256KB and a result at 64 columns, before building it",
			func(query, failure string) {
				_, _, err := svc.Query(ctx, query, nil)
				if failure == "" {
					Expect(err).ToNot(HaveOccurred())
				} else {
					Expect(err).To(MatchError(ContainSubstring(failure)))
				}
			},
			Entry("a 256KB value", "SELECT length(zeroblob(262144))", ""),
			Entry("a value over 256KB", "SELECT length(zeroblob(262145))", "string or blob too big"),
			Entry("64 columns", "SELECT "+strings.Repeat("1, ", 63)+"1", ""),
			Entry("65 columns", "SELECT "+strings.Repeat("1, ", 64)+"1", "too many columns"),
		)

		It("allows CTEs, which use temporary storage without temp tables", func() {
			_, rows, err := svc.Query(ctx, "WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c LIMIT 5) SELECT sum(x) FROM c", nil)
			Expect(err).ToNot(HaveOccurred())
			Expect(rows).To(Equal([][]any{{int64(15)}}))
		})
	})

	Describe("Exec and Query", func() {
		var svc *sqliteServiceImpl

		BeforeEach(func() {
			svc = newService("1MB", 0)
		})

		It("runs several statements in one Exec and reports the last insert", func() {
			affected, lastID, err := svc.Exec(ctx, `CREATE TABLE t (id INTEGER PRIMARY KEY, name TEXT);
				INSERT INTO t (name) VALUES (?), (?)`, []any{"a", "b"})
			Expect(err).ToNot(HaveOccurred())
			Expect(affected).To(BeEquivalentTo(2))
			Expect(lastID).To(BeEquivalentTo(2))
		})

		It("returns each storage class as its Go type, in column order", func() {
			columns, rows, err := svc.Query(ctx, "SELECT 1 AS i, 2.5 AS r, 'x' AS t, NULL AS n, x'0102' AS b", nil)
			Expect(err).ToNot(HaveOccurred())
			Expect(columns).To(Equal([]string{"i", "r", "t", "n", "b"}))
			Expect(rows).To(Equal([][]any{{int64(1), 2.5, "x", nil, []byte{1, 2}}}))
		})

		DescribeTable("refuses a result over 500 rows or 2MB",
			func(query string, limit int, tooLarge bool) {
				_, _, err := svc.Query(ctx, "WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c LIMIT ?) "+query, []any{float64(limit)})
				if tooLarge {
					Expect(err).To(MatchError(errSQLiteResultTooLarge))
				} else {
					Expect(err).ToNot(HaveOccurred())
				}
			},
			Entry("500 rows", "SELECT x FROM c", 500, false),
			Entry("501 rows", "SELECT x FROM c", 501, true),
			Entry("2MB", "SELECT zeroblob(262144) FROM c", 8, false),
			Entry("over 2MB", "SELECT zeroblob(262144), iif(x = 1, 'a', '') FROM c", 8, true),
			Entry("over 2MB of text", "SELECT CAST(zeroblob(262144) AS TEXT), iif(x = 1, 'a', '') FROM c", 8, true),
		)

		It("binds JSON values by kind, with whole numbers as integers", func() {
			_, rows, err := svc.Query(ctx, "SELECT typeof(?), typeof(?), typeof(?), typeof(?), typeof(?), typeof(?), ? + 0",
				[]any{float64(3), 3.5, "s", true, nil, math.Pow(2, 63), float64(-7)})
			Expect(err).ToNot(HaveOccurred())
			Expect(rows).To(Equal([][]any{{"integer", "real", "text", "integer", "null", "real", int64(-7)}}))
		})

		It("rolls back a transaction left open by a failed Exec", func() {
			_, _, err := svc.Exec(ctx, "CREATE TABLE t (id INTEGER)", nil)
			Expect(err).ToNot(HaveOccurred())
			_, _, err = svc.Exec(ctx, "BEGIN; INSERT INTO t VALUES (1); INSERT INTO missing VALUES (1); COMMIT", nil)
			Expect(err).To(HaveOccurred())

			_, rows, err := svc.Query(ctx, "SELECT count(*) FROM t", nil)
			Expect(err).ToNot(HaveOccurred())
			Expect(rows).To(Equal([][]any{{int64(0)}}))
		})

		It("rolls back a transaction left open by a successful call, and reports it", func() {
			_, _, err := svc.Exec(ctx, "CREATE TABLE t (id INTEGER)", nil)
			Expect(err).ToNot(HaveOccurred())
			_, _, err = svc.Exec(ctx, "BEGIN; INSERT INTO t VALUES (1)", nil)
			Expect(err).To(MatchError(errSQLiteOpenTx))
			_, _, err = svc.Query(ctx, "BEGIN", nil)
			Expect(err).To(MatchError(errSQLiteOpenTx))

			_, rows, err := svc.Query(ctx, "SELECT count(*) FROM t", nil)
			Expect(err).ToNot(HaveOccurred())
			Expect(rows).To(Equal([][]any{{int64(0)}}))
		})

		DescribeTable("refuses arrays and objects as arguments",
			func(arg any) {
				_, _, err := svc.Query(ctx, "SELECT ?", []any{arg})
				Expect(err).To(MatchError(ContainSubstring("arrays and objects cannot be bound")))
				_, _, err = svc.Exec(ctx, "SELECT ?", []any{arg})
				Expect(err).To(MatchError(ContainSubstring("arrays and objects cannot be bound")))
			},
			Entry("array", []any{float64(1)}),
			Entry("object", map[string]any{"a": float64(1)}),
		)
	})

	Describe("migrations", func() {
		const createT = "CREATE TABLE t (x INTEGER)"
		const insertT = "INSERT INTO t VALUES (1)"

		open := func(migrations ...string) (*sqliteServiceImpl, error) {
			svc, err := newSQLiteService(ctx, "test_plugin", &SQLitePermission{Migrations: migrations}, 0)
			if err == nil {
				DeferCleanup(svc.Close)
			}
			return svc, err
		}

		reopen := func(svc *sqliteServiceImpl, migrations ...string) *sqliteServiceImpl {
			GinkgoHelper()
			Expect(svc.Close()).To(Succeed())
			svc, err := open(migrations...)
			Expect(err).ToNot(HaveOccurred())
			return svc
		}

		userVersion := func(svc *sqliteServiceImpl) int64 {
			GinkgoHelper()
			_, rows, err := svc.Query(ctx, "PRAGMA user_version", nil)
			Expect(err).ToNot(HaveOccurred())
			return rows[0][0].(int64)
		}

		It("fails to open when the migrations run past their time limit", func() {
			DeferCleanup(func(d time.Duration) { sqliteMigrationTimeout = d }, sqliteMigrationTimeout)
			sqliteMigrationTimeout = 100 * time.Millisecond
			endless := "SELECT count(*) FROM (WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c) SELECT x FROM c)"

			done := make(chan error, 1)
			go func() { _, err := open(endless); done <- err }()
			Eventually(done).WithTimeout(5 * time.Second).Should(Receive(MatchError(context.DeadlineExceeded)))
		})

		It("fails to open, applying nothing, when an entry ends the migration transaction", func() {
			_, err := open(createT + "; COMMIT")
			Expect(err).To(MatchError(ContainSubstring("not authorized")))

			svc, err := open()
			Expect(err).ToNot(HaveOccurred())
			_, rows, err := svc.Query(ctx, "SELECT count(*) FROM sqlite_master WHERE name = 't'", nil)
			Expect(err).ToNot(HaveOccurred())
			Expect(rows).To(Equal([][]any{{int64(0)}}))
		})

		It("runs the entries when the database opens, each with possibly several statements", func() {
			svc, err := open(createT+"; "+insertT, insertT)
			Expect(err).ToNot(HaveOccurred())
			Expect(count(svc, "t")).To(BeEquivalentTo(2))
			Expect(userVersion(svc)).To(BeEquivalentTo(2))
		})

		It("runs only the new entries when reopened with a longer list", func() {
			svc, err := open(createT, insertT)
			Expect(err).ToNot(HaveOccurred())
			svc = reopen(svc, createT, insertT, insertT)
			Expect(count(svc, "t")).To(BeEquivalentTo(2))
			Expect(userVersion(svc)).To(BeEquivalentTo(3))
		})

		It("changes nothing when reopened with the same list", func() {
			svc, err := open(createT, insertT)
			Expect(err).ToNot(HaveOccurred())
			svc = reopen(svc, createT, insertT)
			Expect(count(svc, "t")).To(BeEquivalentTo(1))
		})

		It("keeps the schema version when reopened with a shorter list", func() {
			svc, err := open(createT, insertT)
			Expect(err).ToNot(HaveOccurred())
			svc = reopen(svc, createT)
			Expect(userVersion(svc)).To(BeEquivalentTo(2))
		})

		It("fails to open, applying none of the new entries, when one fails", func() {
			svc, err := open(createT)
			Expect(err).ToNot(HaveOccurred())
			Expect(svc.Close()).To(Succeed())

			_, err = open(createT, insertT, "CREATE TABLE u (y)", "INSERT INTO missing VALUES (1)")
			Expect(err).To(MatchError(ContainSubstring("migration 4 failed")))

			svc, err = open(createT)
			Expect(err).ToNot(HaveOccurred())
			Expect(userVersion(svc)).To(BeEquivalentTo(1))
			Expect(count(svc, "t")).To(BeZero())
			_, _, err = svc.Query(ctx, "SELECT * FROM u", nil)
			Expect(err).To(MatchError(ContainSubstring("no such table")))
		})
	})

	Describe("options", func() {
		const schema = `CREATE TABLE parent (id INTEGER PRIMARY KEY);
CREATE TABLE child (id INTEGER PRIMARY KEY, parent_id INTEGER REFERENCES parent(id));
CREATE TABLE n (v INTEGER);
CREATE TRIGGER next AFTER INSERT ON n WHEN new.v < 3 BEGIN INSERT INTO n VALUES (new.v + 1); END`

		open := func(options *SQLiteOptions) *sqliteServiceImpl {
			GinkgoHelper()
			svc, err := newSQLiteService(ctx, "test_plugin", &SQLitePermission{Migrations: []string{schema}, Options: options}, 0)
			Expect(err).ToNot(HaveOccurred())
			DeferCleanup(svc.Close)
			return svc
		}

		DescribeTable("enforces foreign keys unless the manifest turns them off",
			func(options *SQLiteOptions, enforced bool) {
				_, _, err := open(options).Exec(ctx, "INSERT INTO child VALUES (1, 99)", nil)
				if enforced {
					Expect(err).To(MatchError(ContainSubstring("FOREIGN KEY constraint failed")))
				} else {
					Expect(err).ToNot(HaveOccurred())
				}
			},
			Entry("by default", nil, true),
			Entry("when on", &SQLiteOptions{ForeignKeys: new(true)}, true),
			Entry("when off", &SQLiteOptions{ForeignKeys: new(false)}, false),
		)

		DescribeTable("fires triggers recursively only when the manifest turns it on",
			func(options *SQLiteOptions, rows int) {
				svc := open(options)
				_, _, err := svc.Exec(ctx, "INSERT INTO n VALUES (1)", nil)
				Expect(err).ToNot(HaveOccurred())
				Expect(count(svc, "n")).To(BeEquivalentTo(rows))
			},
			Entry("by default", nil, 2),
			Entry("when on", &SQLiteOptions{RecursiveTriggers: new(true)}, 3),
		)
	})

	Describe("QueryRows", func() {
		var svc *sqliteServiceImpl

		BeforeEach(func() {
			svc = newService("8MB", 0)
		})

		queryRows := func(query string, args ...any) io.ReadCloser {
			GinkgoHelper()
			_, rows, err := svc.QueryRows(ctx, query, args)
			Expect(err).ToNot(HaveOccurred())
			DeferCleanup(rows.Close)
			return rows
		}

		// firstRead is what a single large Read returns: at most one batch.
		firstRead := func(rows io.Reader) []byte {
			GinkgoHelper()
			buf := make([]byte, 8<<20)
			n, err := rows.Read(buf)
			Expect(err).ToNot(HaveOccurred())
			return buf[:n]
		}

		It("encodes each value as a type byte and a little-endian payload, times as RFC 3339 text", func() {
			_, _, err := svc.Exec(ctx, `CREATE TABLE typed (b BOOLEAN, d DATETIME);
				INSERT INTO typed VALUES (1, '2024-05-06 07:08:09')`, nil)
			Expect(err).ToNot(HaveOccurred())

			columns, rows, err := svc.QueryRows(ctx, "SELECT 1 AS i, 2.5 AS r, 'hé' AS t, NULL AS n, x'0102' AS bl, b, d FROM typed", nil)
			Expect(err).ToNot(HaveOccurred())
			DeferCleanup(rows.Close)
			Expect(columns).To(Equal([]string{"i", "r", "t", "n", "bl", "b", "d"}))
			Expect(io.ReadAll(rows)).To(Equal(slices.Concat(
				[]byte{1, 1, 0, 0, 0, 0, 0, 0, 0},
				[]byte{2, 0, 0, 0, 0, 0, 0, 4, 0x40},
				[]byte{3, 3, 0, 0, 0, 'h', 0xc3, 0xa9},
				[]byte{0},
				[]byte{4, 2, 0, 0, 0, 1, 2},
				[]byte{5, 1},
				[]byte{3, 20, 0, 0, 0}, []byte("2024-05-06T07:08:09Z"),
			)))
		})

		It("sends a large result in batches of 100 rows, complete and in order", func() {
			rows := queryRows("WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c LIMIT 250) SELECT x FROM c")
			var want []byte
			for i := range 250 {
				want = binary.LittleEndian.AppendUint64(append(want, 1), uint64(i+1))
			}

			first := firstRead(rows)
			Expect(first).To(HaveLen(100 * 9))
			rest, err := io.ReadAll(rows)
			Expect(err).ToNot(HaveOccurred())
			Expect(append(first, rest...)).To(Equal(want))
		})

		It("ends a batch once it passes 2MB", func() {
			rows := queryRows("WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c LIMIT 10) SELECT zeroblob(262144) FROM c")
			const rowSize = 1 + 4 + 262144
			Expect(firstRead(rows)).To(HaveLen(8 * rowSize))
			rest, err := io.ReadAll(rows)
			Expect(err).ToNot(HaveOccurred())
			Expect(rest).To(HaveLen(2 * rowSize))
		})

		It("allows 2 open cursors per plugin, and Close frees a slot", func() {
			first := queryRows("SELECT 1")
			queryRows("SELECT 2")
			_, _, err := svc.QueryRows(ctx, "SELECT 3", nil)
			Expect(err).To(MatchError(errSQLiteTooManyCursors))

			Expect(first.Close()).To(Succeed())
			queryRows("SELECT 3")
		})

		It("frees the slot only once when closed twice", func() {
			first := queryRows("SELECT 1")
			queryRows("SELECT 2")
			Expect(first.Close()).To(Succeed())
			Expect(first.Close()).To(Succeed())

			queryRows("SELECT 3")
			_, _, err := svc.QueryRows(ctx, "SELECT 4", nil)
			Expect(err).To(MatchError(errSQLiteTooManyCursors))
		})

		It("returns the connection to the pool on Close", func() {
			// A leaked connection would make the pool of 3 block the second round
			connCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			for range 3 {
				for range 2 {
					_, rows, err := svc.QueryRows(connCtx, "SELECT 1", nil)
					Expect(err).ToNot(HaveOccurred())
					Expect(io.ReadAll(rows)).ToNot(BeEmpty())
					Expect(rows.Close()).To(Succeed())
				}
			}
			_, _, err := svc.Exec(connCtx, "CREATE TABLE t (x)", nil)
			Expect(err).ToNot(HaveOccurred())
		})

		It("rolls back a transaction the cursor left open, and reports it on Close", func() {
			_, rows, err := svc.QueryRows(ctx, "BEGIN", nil)
			Expect(err).ToNot(HaveOccurred())
			Expect(io.ReadAll(rows)).To(BeEmpty())
			Expect(rows.Close()).To(MatchError(errSQLiteOpenTx))

			_, _, err = svc.Exec(ctx, "CREATE TABLE t (x)", nil)
			Expect(err).ToNot(HaveOccurred())
		})

		It("returns a query error itself, without holding a slot", func() {
			for range 3 {
				_, _, err := svc.QueryRows(ctx, "SELECT * FROM missing", nil)
				Expect(err).To(MatchError(ContainSubstring("no such table")))
			}
			queryRows("SELECT 1")
			queryRows("SELECT 2")
		})

		It("fails to read after Close", func() {
			_, rows, err := svc.QueryRows(ctx, "SELECT 1", nil)
			Expect(err).ToNot(HaveOccurred())
			Expect(rows.Close()).To(Succeed())
			_, err = rows.Read(make([]byte, 16))
			Expect(err).To(MatchError(errSQLiteCursorClosed))
		})
	})

	It("closes the database", func() {
		svc := newService("1MB", 0)
		Expect(svc.Close()).To(Succeed())
		_, _, err := svc.Exec(ctx, "CREATE TABLE t (x)", nil)
		Expect(err).To(MatchError(ContainSubstring("database is closed")))
	})
})

type sqliteCall struct {
	Operation string `json:"operation"`
	Query     string `json:"query,omitempty"`
	Args      []any  `json:"args,omitempty"`
	Count     int    `json:"count,omitempty"`
}

type sqliteResult struct {
	RowsAffected int64    `json:"rowsAffected"`
	LastInsertID int64    `json:"lastInsertId"`
	Columns      []string `json:"columns"`
	Rows         [][]any  `json:"rows"`
	Error        string   `json:"error"`
}

// callTestSQLite runs one SQLite host call through the test-sqlite plugin.
func callTestSQLite(ctx context.Context, manager *Manager, in sqliteCall) sqliteResult {
	GinkgoHelper()
	out, err := callPluginFunction[sqliteCall, sqliteResult](ctx, loadedTestPlugin(manager, "test-sqlite"), "nd_test_sqlite", in)
	Expect(err).ToNot(HaveOccurred())
	return out
}

// fillTestSQLite inserts 1KB rows through the test-sqlite plugin until its database is full, and returns how many fit.
func fillTestSQLite(ctx context.Context, manager *Manager) int {
	GinkgoHelper()
	Expect(callTestSQLite(ctx, manager, sqliteCall{Operation: "exec", Query: "CREATE TABLE blobs (v BLOB)"}).Error).To(BeEmpty())
	for n := range 200 {
		if res := callTestSQLite(ctx, manager, sqliteCall{Operation: "exec", Query: "INSERT INTO blobs VALUES (randomblob(1024))"}); res.Error != "" {
			Expect(res.Error).To(ContainSubstring("database or disk is full"))
			return n
		}
	}
	Fail("the database never filled up")
	return 0
}

var _ = Describe("SQLiteService Integration", Ordered, func() {
	var ctx context.Context
	var manager *Manager
	var dataDir string

	call := func(in sqliteCall) sqliteResult {
		GinkgoHelper()
		return callTestSQLite(ctx, manager, in)
	}

	BeforeAll(func() {
		dataDir = GinkgoT().TempDir()
		DeferCleanup(conf.SnapshotConfig())
		conf.Update(func(c *conf.Options) { c.DataFolder = conf.NewDir(dataDir) })
		manager, _ = createTestManagerWithPlugins(nil, "test-sqlite"+PackageExtension)
	})

	BeforeEach(func() {
		ctx = GinkgoT().Context()
	})

	It("creates the manifest's tables at load, then writes and reads through the plugin", func() {
		res := call(sqliteCall{Operation: "exec", Query: "INSERT INTO notes (body, score) VALUES (?, ?)", Args: []any{"hello", 42}})
		Expect(res.Error).To(BeEmpty())
		Expect(res.RowsAffected).To(BeEquivalentTo(1))
		Expect(res.LastInsertID).To(BeEquivalentTo(1))

		res = call(sqliteCall{Operation: "query", Query: "SELECT body, score, typeof(score) FROM notes WHERE id = ?", Args: []any{1}})
		Expect(res.Error).To(BeEmpty())
		Expect(res.Columns).To(Equal([]string{"body", "score", "typeof(score)"}))
		Expect(res.Rows).To(Equal([][]any{{"hello", float64(42), "integer"}}))

		Expect(filepath.Join(dataDir, "plugins", "test-sqlite", "sqlite.db")).To(BeAnExistingFile())
	})

	It("returns the error of a refused statement to the plugin", func() {
		res := call(sqliteCall{Operation: "exec", Query: "PRAGMA writable_schema = ON"})
		Expect(res.Error).To(ContainSubstring("not authorized"))
	})

	It("reads through QueryRows a result that Query refuses", func() {
		const sixHundred = "WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c LIMIT 600) SELECT x FROM c"
		Expect(call(sqliteCall{Operation: "query", Query: sixHundred}).Error).To(Equal(errSQLiteResultTooLarge.Error()))

		res := call(sqliteCall{Operation: "queryRows", Query: sixHundred})
		Expect(res.Error).To(BeEmpty())
		Expect(res.Columns).To(Equal([]string{"x"}))
		Expect(res.Rows).To(HaveLen(600))
		for i, row := range res.Rows {
			Expect(row).To(Equal([]any{float64(i + 1)}))
		}
	})

	It("returns the same values through QueryRows as through Query", func() {
		Expect(call(sqliteCall{Operation: "exec", Query: `CREATE TABLE typed (i INTEGER, r REAL, t TEXT, b BLOB, f BOOLEAN, d DATETIME, n);
			INSERT INTO typed VALUES (1, 2.5, 'hé', x'0102', 1, '2024-05-06 07:08:09.5', NULL)`}).Error).To(BeEmpty())

		query := call(sqliteCall{Operation: "query", Query: "SELECT * FROM typed"})
		Expect(query.Error).To(BeEmpty())
		Expect(query.Rows).To(Equal([][]any{{float64(1), 2.5, "hé", "AQI=", true, "2024-05-06T07:08:09.5Z", nil}}))
		Expect(call(sqliteCall{Operation: "queryRows", Query: "SELECT * FROM typed"})).To(Equal(query))
	})

	It("closes the cursors a plugin leaves open when its call ends", func() {
		Expect(call(sqliteCall{Operation: "openCursors", Query: "SELECT 1", Count: 2}).Error).To(BeEmpty())
		Expect(call(sqliteCall{Operation: "openCursors", Query: "SELECT 1", Count: 2}).Error).To(BeEmpty())
		Expect(call(sqliteCall{Operation: "openCursors", Query: "SELECT 1", Count: 3}).Error).To(Equal(errSQLiteTooManyCursors.Error()))
	})

	It("caps the database at the manifest size", func() {
		Expect(fillTestSQLite(ctx, manager)).To(And(BeNumerically(">=", 32), BeNumerically("<", 64)))
	})
})
