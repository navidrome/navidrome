package sqlrun_test

import (
	"database/sql"
	"errors"
	"time"

	"github.com/navidrome/navidrome/db/sqlrun"
	"github.com/navidrome/navidrome/log"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/sirupsen/logrus"
	"github.com/sirupsen/logrus/hooks/test"
)

var _ = Describe("logSQL", func() {
	var hook *test.Hook
	transient := errors.New("transient")
	BeforeEach(func() {
		var l *logrus.Logger
		l, hook = test.NewNullLogger()
		prevLogger := log.SetDefaultLogger(l)
		prevLevel := log.CurrentLevel()
		log.SetLevel(log.LevelTrace)
		sqlrun.SetErrorClassifier(func(err error) ([]any, bool) {
			return []any{"code", 5}, errors.Is(err, transient)
		})
		DeferCleanup(func() {
			log.SetDefaultLogger(prevLogger)
			log.SetLevel(prevLevel)
			sqlrun.SetErrorClassifier(nil)
		})
	})

	It("logs a failed statement as an error, with the classifier's fields", func() {
		sqlrun.LogSQL(GinkgoT().Context(), "SELECT 1", nil, transient, 0, time.Now())
		Expect(hook.LastEntry().Level).To(Equal(logrus.ErrorLevel))
		Expect(hook.LastEntry().Data).To(HaveKeyWithValue("code", 5))
	})

	It("logs a transient error as a warning when the caller will retry", func() {
		sqlrun.LogSQL(sqlrun.WithRetry(GinkgoT().Context()), "SELECT 1", nil, transient, 0, time.Now())
		Expect(hook.LastEntry().Level).To(Equal(logrus.WarnLevel))
	})

	It("logs other errors as errors even when the caller will retry", func() {
		sqlrun.LogSQL(sqlrun.WithRetry(GinkgoT().Context()), "SELECT 1", nil, errors.New("boom"), 0, time.Now())
		Expect(hook.LastEntry().Level).To(Equal(logrus.ErrorLevel))
	})

	It("logs without extra fields when no classifier is set", func() {
		sqlrun.SetErrorClassifier(nil)
		sqlrun.LogSQL(sqlrun.WithRetry(GinkgoT().Context()), "SELECT 1", nil, transient, 0, time.Now())
		Expect(hook.LastEntry().Level).To(Equal(logrus.ErrorLevel))
		Expect(hook.LastEntry().Data).ToNot(HaveKey("code"))
	})

	It("logs a query that matched no rows as a success", func() {
		sqlrun.LogSQL(GinkgoT().Context(), "SELECT 1", nil, sql.ErrNoRows, 5, time.Now())
		Expect(hook.LastEntry().Level).To(Equal(logrus.TraceLevel))
		Expect(hook.LastEntry().Data).To(HaveKeyWithValue("rowsAffected", int64(0)))
	})
})
