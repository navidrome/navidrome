package plugins

import (
	"context"
	"database/sql"
	"path/filepath"

	_ "github.com/mattn/go-sqlite3"
	"github.com/navidrome/navidrome/db/sqlb"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("migrateDB", func() {
	var ctx context.Context
	var db *sql.DB

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		var err error
		db, err = sql.Open("sqlite3", ":memory:")
		Expect(err).ToNot(HaveOccurred())
	})

	AfterEach(func() {
		if db != nil {
			db.Close()
		}
	})

	getUserVersion := func() int {
		var version int
		Expect(db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version)).To(Succeed())
		return version
	}

	It("applies all migrations on a fresh database", func() {
		migrations := []sqlb.SQL{
			`CREATE TABLE test (id INTEGER PRIMARY KEY, name TEXT)`,
			`ALTER TABLE test ADD COLUMN email TEXT`,
		}

		Expect(migrateDB(ctx, db, migrations, nil)).To(Succeed())
		Expect(getUserVersion()).To(Equal(2))

		// Verify schema
		_, err := db.ExecContext(ctx, `INSERT INTO test (id, name, email) VALUES (1, 'Alice', 'alice@test.com')`)
		Expect(err).ToNot(HaveOccurred())
	})

	It("skips already applied migrations", func() {
		migrations1 := []sqlb.SQL{
			`CREATE TABLE test (id INTEGER PRIMARY KEY, name TEXT)`,
		}
		Expect(migrateDB(ctx, db, migrations1, nil)).To(Succeed())
		Expect(getUserVersion()).To(Equal(1))

		// Add a new migration
		migrations2 := []sqlb.SQL{
			`CREATE TABLE test (id INTEGER PRIMARY KEY, name TEXT)`,
			`ALTER TABLE test ADD COLUMN email TEXT`,
		}
		Expect(migrateDB(ctx, db, migrations2, nil)).To(Succeed())
		Expect(getUserVersion()).To(Equal(2))

		// Verify the new column exists
		_, err := db.ExecContext(ctx, `INSERT INTO test (id, name, email) VALUES (1, 'Alice', 'alice@test.com')`)
		Expect(err).ToNot(HaveOccurred())
	})

	It("is a no-op with empty migrations slice", func() {
		Expect(migrateDB(ctx, db, nil, nil)).To(Succeed())
		Expect(getUserVersion()).To(Equal(0))
	})

	It("fails, applying nothing, when the schema version is negative", func() {
		_, err := db.ExecContext(ctx, `PRAGMA user_version = -1`)
		Expect(err).ToNot(HaveOccurred())
		Expect(migrateDB(ctx, db, []sqlb.SQL{`CREATE TABLE test (id INTEGER PRIMARY KEY)`}, nil)).To(MatchError(ContainSubstring("invalid schema version -1")))
		Expect(getUserVersion()).To(Equal(-1))
	})

	It("rolls back on failure", func() {
		migrations := []sqlb.SQL{
			`CREATE TABLE test (id INTEGER PRIMARY KEY)`,
			`INVALID SQL STATEMENT`,
		}

		err := migrateDB(ctx, db, migrations, nil)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("migration 2 failed"))

		// Version should remain 0 (rolled back)
		Expect(getUserVersion()).To(Equal(0))

		// Table should not exist (rolled back)
		_, err = db.ExecContext(ctx, `INSERT INTO test (id) VALUES (1)`)
		Expect(err).To(HaveOccurred())
	})

	Describe("with foreign keys on", func() {
		const schema = `CREATE TABLE parent (id INTEGER PRIMARY KEY);
CREATE TABLE child (id INTEGER PRIMARY KEY, parent_id INTEGER REFERENCES parent(id) ON DELETE CASCADE)`

		BeforeEach(func() {
			db.Close()
			var err error
			db, err = sql.Open("sqlite3", filepath.Join(GinkgoT().TempDir(), "fk.db")+"?_foreign_keys=1")
			Expect(err).ToNot(HaveOccurred())
			db.SetMaxOpenConns(1)
		})

		count := func(table string) int {
			GinkgoHelper()
			var n int
			Expect(db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&n)).To(Succeed())
			return n
		}

		It("rebuilds a parent table without deleting the rows of its children", func() {
			Expect(migrateDB(ctx, db, []sqlb.SQL{
				schema + `; INSERT INTO parent VALUES (1); INSERT INTO child VALUES (1, 1)`,
				`CREATE TABLE parent_new (id INTEGER PRIMARY KEY, name TEXT);
INSERT INTO parent_new (id) SELECT id FROM parent;
DROP TABLE parent;
ALTER TABLE parent_new RENAME TO parent`,
			}, nil)).To(Succeed())
			Expect(count("child")).To(Equal(1))
		})

		It("fails, applying nothing, when the migrations leave a child without its parent", func() {
			err := migrateDB(ctx, db, []sqlb.SQL{schema + `; INSERT INTO child VALUES (1, 99)`}, nil)
			Expect(err).To(MatchError(ContainSubstring(`foreign key violations in table "child"`)))
			Expect(getUserVersion()).To(Equal(0))
		})

		It("turns foreign keys back on after migrating", func() {
			Expect(migrateDB(ctx, db, []sqlb.SQL{schema}, nil)).To(Succeed())
			var on bool
			Expect(db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&on)).To(Succeed())
			Expect(on).To(BeTrue())
		})
	})
})
