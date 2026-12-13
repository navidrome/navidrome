package db_test

import (
	"database/sql"
	"path/filepath"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/id"
	"github.com/navidrome/navidrome/utils/singleton"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Browsable tag index", func() {
	It("backfills newly enabled tags from existing tracks and removes disabled ones on restart", func() {
		ctx := GinkgoT().Context()
		path := filepath.Join(GinkgoT().TempDir(), "tags.db")
		start := func(enabled bool) func() {
			GinkgoHelper()
			singleton.DeleteInstance[*sql.DB]()
			conf.Update(func(c *conf.Options) {
				c.DbPath = path
				c.DevAPIv1 = enabled
			})
			return db.Init(ctx)
		}
		DeferCleanup(singleton.DeleteInstance[*sql.DB])
		closeDB := start(false)
		_, err := db.Db().ExecContext(ctx, `INSERT INTO media_file (id, path, missing, tags) VALUES
			('a', 'a', 0, '{"mood":[{"value":"calm"},{"value":"calm"}],"isrc":[{"value":"EX1"}]}'),
			('b', 'b', 0, '{"mood":[{"value":"CALM"}],"isrc":[{"value":"EX2"}]}'),
			('c', 'c', 1, '{"mood":[{"value":"missing"}]}')`)
		Expect(err).ToNot(HaveOccurred())
		values := func() []string {
			GinkgoHelper()
			rows, err := sqlb.Expr("SELECT id FROM browse_tag_value").Column[string](ctx, db.Db())
			Expect(err).ToNot(HaveOccurred())
			return rows
		}
		Expect(values()).To(BeEmpty())
		closeDB()

		closeDB = start(true)
		Expect(values()).To(ConsistOf(id.NewHash("mood", "calm"), id.NewHash("mood", "CALM")))
		_, err = db.Db().ExecContext(ctx, "DELETE FROM media_file WHERE id = 'a'")
		Expect(err).ToNot(HaveOccurred())
		Expect(values()).To(ConsistOf(id.NewHash("mood", "CALM")))
		closeDB()

		mappings := model.TagMappings()
		mood, isrc := mappings["mood"], mappings["isrc"]
		DeferCleanup(func() { mappings["mood"], mappings["isrc"] = mood, isrc })
		mappings["mood"], mappings["isrc"] = model.TagConf{}, model.TagConf{Browsable: true}
		DeferCleanup(start(true))
		Expect(values()).To(ConsistOf(id.NewHash("isrc", "EX2")))
	})
})
