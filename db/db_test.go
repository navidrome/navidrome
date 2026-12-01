package db_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"testing"

	"github.com/mattn/go-sqlite3"
	"github.com/navidrome/navidrome/conf/configtest"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/db/sqlrun"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/tests"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/sirupsen/logrus"
	"github.com/sirupsen/logrus/hooks/test"
)

func TestDB(t *testing.T) {
	tests.Init(t, false)
	log.SetLevel(log.LevelFatal)
	RegisterFailHandler(Fail)
	RunSpecs(t, "DB Suite")
}

var _ = configtest.RestoreAfterEachSpec()

var _ = DescribeTable("FilePath",
	func(dsn, expected string) {
		Expect(db.FilePath(dsn)).To(Equal(expected))
	},
	Entry("plain path", "/data/navidrome.db", "/data/navidrome.db"),
	Entry("path with DSN options", "/data/navidrome.db?cache=shared&_journal_mode=WAL", "/data/navidrome.db"),
	Entry("file URI", "file:/data/navidrome.db?cache=shared", "/data/navidrome.db"),
	Entry("file URI with escapes", "file:/data/navidrome%20data.db?mode=rw", "/data/navidrome data.db"),
	Entry("file URI with a fragment", "file:/data/navidrome.db#frag", "/data/navidrome.db"),
	Entry("file URI with localhost authority", "file://localhost/data/navidrome.db?mode=ro", "/data/navidrome.db"),
	Entry("file URI with empty authority", "file:///data/navidrome.db", "/data/navidrome.db"),
	Entry("plain path with a percent sign", "/data/100%25/navidrome.db?cache=shared", "/data/100%25/navidrome.db"),
	Entry("in-memory", ":memory:", ""),
	Entry("in-memory URI", "file::memory:?cache=shared&_foreign_keys=on", ""),
)

var _ = DescribeTable("IsBusy",
	func(err error, expected bool) {
		Expect(db.IsBusy(err)).To(Equal(expected))
	},
	Entry("SQLITE_BUSY", sqlite3.Error{Code: sqlite3.ErrBusy}, true),
	Entry("SQLITE_BUSY_SNAPSHOT", sqlite3.Error{Code: sqlite3.ErrBusy, ExtendedCode: sqlite3.ErrBusySnapshot}, true),
	Entry("a wrapped SQLITE_BUSY", fmt.Errorf("persisting: %w", sqlite3.Error{Code: sqlite3.ErrBusy}), true),
	Entry("another SQLite error", sqlite3.Error{Code: sqlite3.ErrConstraint}, false),
	Entry("a non-SQLite error", errors.New("database is locked"), false),
	Entry("nil", nil, false),
)

var _ = Describe("IsSchemaEmpty", func() {
	var database *sql.DB
	var ctx context.Context
	BeforeEach(func() {
		ctx = GinkgoT().Context()
		path := "file::memory:"
		database, _ = sql.Open(db.Dialect, path)
	})

	It("returns false if the goose metadata table is found", func() {
		_, err := database.ExecContext(ctx, "create table goose_db_version (id primary key);")
		Expect(err).ToNot(HaveOccurred())
		Expect(db.IsSchemaEmpty(ctx, database)).To(BeFalse())
	})

	It("returns true if the schema is brand new", func() {
		Expect(db.IsSchemaEmpty(ctx, database)).To(BeTrue())
	})
})

type failingRunner struct{ err error }

func (f failingRunner) ExecContext(context.Context, string, ...any) (sql.Result, error) {
	return nil, f.err
}

func (f failingRunner) QueryContext(context.Context, string, ...any) (*sql.Rows, error) {
	return nil, f.err
}

var _ = Describe("SQLite error classification", func() {
	var hook *test.Hook
	BeforeEach(func() {
		db.Db()
		var l *logrus.Logger
		l, hook = test.NewNullLogger()
		prevLogger := log.SetDefaultLogger(l)
		prevLevel := log.CurrentLevel()
		log.SetLevel(log.LevelTrace)
		DeferCleanup(func() {
			log.SetDefaultLogger(prevLogger)
			log.SetLevel(prevLevel)
		})
	})

	run := func(ctx context.Context, err error) *logrus.Entry {
		_, _ = sqlrun.Exec(ctx, failingRunner{err: err}, sqlb.Expr("SELECT 1"))
		return hook.LastEntry()
	}

	It("logs a busy error as a warning, with its codes, when the caller will retry", func() {
		entry := run(sqlrun.WithRetry(GinkgoT().Context()), sqlite3.Error{Code: sqlite3.ErrBusy, ExtendedCode: sqlite3.ErrBusySnapshot})
		Expect(entry.Level).To(Equal(logrus.WarnLevel))
		Expect(entry.Data).To(HaveKeyWithValue("sqliteCode", int(sqlite3.ErrBusy)))
		Expect(entry.Data).To(HaveKeyWithValue("sqliteExtended", int(sqlite3.ErrBusySnapshot)))
	})

	It("logs other SQLite errors as errors", func() {
		entry := run(sqlrun.WithRetry(GinkgoT().Context()), sqlite3.Error{Code: sqlite3.ErrConstraint})
		Expect(entry.Level).To(Equal(logrus.ErrorLevel))
		Expect(entry.Data).To(HaveKeyWithValue("sqliteCode", int(sqlite3.ErrConstraint)))
	})
})
