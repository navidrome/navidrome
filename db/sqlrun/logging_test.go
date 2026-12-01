package sqlrun_test

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/mattn/go-sqlite3"
	"github.com/navidrome/navidrome/db/sqlrun"
	"github.com/navidrome/navidrome/log"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/sirupsen/logrus"
	"github.com/sirupsen/logrus/hooks/test"
)

var _ = DescribeTable("IsBusy",
	func(err error, expected bool) {
		Expect(sqlrun.IsBusy(err)).To(Equal(expected))
	},
	Entry("SQLITE_BUSY", sqlite3.Error{Code: sqlite3.ErrBusy}, true),
	Entry("SQLITE_BUSY_SNAPSHOT", sqlite3.Error{Code: sqlite3.ErrBusy, ExtendedCode: sqlite3.ErrBusySnapshot}, true),
	Entry("a wrapped SQLITE_BUSY", fmt.Errorf("persisting: %w", sqlite3.Error{Code: sqlite3.ErrBusy}), true),
	Entry("another SQLite error", sqlite3.Error{Code: sqlite3.ErrConstraint}, false),
	Entry("a non-SQLite error", errors.New("database is locked"), false),
	Entry("nil", nil, false),
)

var _ = Describe("logSQL", func() {
	var hook *test.Hook
	BeforeEach(func() {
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

	busy := sqlite3.Error{Code: sqlite3.ErrBusy}

	It("logs a failed statement as an error, with its SQLite codes", func() {
		sqlrun.LogSQL(GinkgoT().Context(), "SELECT 1", nil, busy, 0, time.Now())
		Expect(hook.LastEntry().Level).To(Equal(logrus.ErrorLevel))
		Expect(hook.LastEntry().Data).To(HaveKeyWithValue("sqliteCode", int(sqlite3.ErrBusy)))
	})

	It("logs a busy error as a warning when the caller retries", func() {
		sqlrun.LogSQL(sqlrun.WithBusyRetry(GinkgoT().Context()), "SELECT 1", nil, busy, 0, time.Now())
		Expect(hook.LastEntry().Level).To(Equal(logrus.WarnLevel))
	})

	It("logs a query that matched no rows as a success", func() {
		sqlrun.LogSQL(GinkgoT().Context(), "SELECT 1", nil, sql.ErrNoRows, 5, time.Now())
		Expect(hook.LastEntry().Level).To(Equal(logrus.TraceLevel))
		Expect(hook.LastEntry().Data).To(HaveKeyWithValue("rowsAffected", int64(0)))
	})
})
