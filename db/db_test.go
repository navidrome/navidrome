package db_test

import (
	"context"
	"database/sql"
	"testing"

	"github.com/navidrome/navidrome/conf/configtest"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/tests"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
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
