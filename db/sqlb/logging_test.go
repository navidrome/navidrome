package sqlb_test

import (
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/log/logtest"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("logSQL", func() {
	var entries *logtest.Entries
	transient := errors.New("transient")
	BeforeEach(func() {
		entries = logtest.Capture(log.LevelTrace)
		sqlb.SetErrorClassifier(func(err error) ([]any, bool) {
			return []any{"code", 5}, errors.Is(err, transient)
		})
		DeferCleanup(func() {
			sqlb.SetErrorClassifier(nil)
		})
	})

	It("logs a failed statement as an error, with the classifier's fields", func() {
		sqlb.LogSQL(GinkgoT().Context(), "SELECT 1", nil, transient, 0, time.Now())
		Expect(entries.Last().Level).To(Equal(slog.LevelError))
		Expect(entries.Last().Attrs).To(HaveKeyWithValue("code", int64(5)))
	})

	It("logs a transient error as a warning when the caller will retry", func() {
		sqlb.LogSQL(sqlb.WithRetry(GinkgoT().Context()), "SELECT 1", nil, transient, 0, time.Now())
		Expect(entries.Last().Level).To(Equal(slog.LevelWarn))
	})

	It("logs other errors as errors even when the caller will retry", func() {
		sqlb.LogSQL(sqlb.WithRetry(GinkgoT().Context()), "SELECT 1", nil, errors.New("boom"), 0, time.Now())
		Expect(entries.Last().Level).To(Equal(slog.LevelError))
	})

	It("logs without extra fields when no classifier is set", func() {
		sqlb.SetErrorClassifier(nil)
		sqlb.LogSQL(sqlb.WithRetry(GinkgoT().Context()), "SELECT 1", nil, transient, 0, time.Now())
		Expect(entries.Last().Level).To(Equal(slog.LevelError))
		Expect(entries.Last().Attrs).ToNot(HaveKey("code"))
	})

	It("logs a query that matched no rows as a success", func() {
		sqlb.LogSQL(GinkgoT().Context(), "SELECT 1", nil, sql.ErrNoRows, 5, time.Now())
		Expect(entries.Last().Level).To(Equal(log.LevelTrace))
		Expect(entries.Last().Attrs).To(HaveKeyWithValue("rowsAffected", int64(0)))
	})
})
