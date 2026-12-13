package db_test

import (
	"context"
	"database/sql"
	"path/filepath"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model/id"
	"github.com/navidrome/navidrome/utils/singleton"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Browsable tag index", func() {
	var ctx context.Context

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		path := filepath.Join(GinkgoT().TempDir(), "tags.db")
		conf.Update(func(c *conf.Options) {
			c.DbPath = path
			c.DevAPIv1 = false
		})
		singleton.DeleteInstance[*sql.DB]()
		DeferCleanup(singleton.DeleteInstance[*sql.DB])
		DeferCleanup(db.Init(ctx))
	})

	reopen := func() {
		db.Close(ctx)
		singleton.DeleteInstance[*sql.DB]()
		db.Init(ctx)
	}
	exec := func(query string) {
		GinkgoHelper()
		_, err := db.Db().ExecContext(ctx, query)
		Expect(err).ToNot(HaveOccurred())
	}
	values := func() []string {
		GinkgoHelper()
		rows, err := sqlb.Expr("SELECT tag_value FROM browse_tag_value").Column[string](ctx, db.Db())
		Expect(err).ToNot(HaveOccurred())
		return rows
	}

	It("keeps the server's index and continues indexing after a CLI opens the database with API v1 off", func() {
		Expect(db.SyncBrowseTags(ctx, db.Db(), []string{"mood"})).To(Succeed())
		exec(`INSERT INTO media_file (id, path, missing, tags) VALUES ('a', 'a', 0, '{"mood":[{"value":"calm"}]}')`)
		Expect(values()).To(ConsistOf("calm"))

		reopen()
		exec(`INSERT INTO media_file (id, path, missing, tags) VALUES ('b', 'b', 0, '{"mood":[{"value":"bright"}]}')`)
		Expect(values()).To(ConsistOf("calm", "bright"))
	})

	It("allows a migration to replace media_file without losing the copied tracks", func() {
		exec(`INSERT INTO media_file (id, path) VALUES ('a', 'a')`)
		exec(`PRAGMA foreign_keys = OFF;
			CREATE TABLE replacement AS SELECT * FROM media_file;
			DROP TABLE media_file;
			ALTER TABLE replacement RENAME TO media_file;`)
		ids, err := sqlb.Select("id").From("media_file").Column[string](ctx, db.Db())
		Expect(err).ToNot(HaveOccurred())
		Expect(ids).To(ConsistOf("a"))
	})

	It("backfills only newly enabled tags and removes disabled ones", func() {
		exec(`INSERT INTO media_file (id, path, missing, tags) VALUES
			('a', 'a', 0, '{"mood":[{"value":"calm"},{"value":"calm"}],"isrc":[{"value":"EX1"}]}'),
			('b', 'b', 0, '{"mood":[{"value":"CALM"}],"isrc":[{"value":"EX2"}]}'),
			('c', 'c', 1, '{"mood":[{"value":"missing"}]}')`)
		Expect(values()).To(BeEmpty())
		reopen()
		Expect(db.SyncBrowseTags(ctx, db.Db(), []string{"mood"})).To(Succeed())
		ids, err := sqlb.Select("id").From("browse_tag_value").Column[string](ctx, db.Db())
		Expect(err).ToNot(HaveOccurred())
		Expect(ids).To(ConsistOf(id.NewHash("mood", "calm"), id.NewHash("mood", "CALM")))
		exec("DELETE FROM media_file WHERE id = 'a'")
		Expect(values()).To(ConsistOf("CALM"))

		reopen()
		exec(`CREATE TRIGGER keep_mood BEFORE DELETE ON browse_tag_value WHEN OLD.tag_name = 'mood'
			BEGIN SELECT RAISE(ABORT, 'unchanged mood was deleted'); END`)
		Expect(db.SyncBrowseTags(ctx, db.Db(), []string{"isrc", "mood"})).To(Succeed())
		Expect(values()).To(ConsistOf("CALM", "EX2"))
		exec("DROP TRIGGER keep_mood")
		Expect(db.SyncBrowseTags(ctx, db.Db(), []string{"isrc"})).To(Succeed())
		exec(`INSERT INTO media_file (id, path, missing, tags) VALUES ('d', 'd', 0, '{"mood":[{"value":"bright"}]}')`)
		Expect(values()).To(ConsistOf("EX2"))
	})
})
