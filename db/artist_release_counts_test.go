package db_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/pressly/goose/v3"
)

var _ = Describe("Artist release count migration", func() {
	It("backfills distinct named releases per library and role without changing existing counters", func() {
		ctx := GinkgoT().Context()
		d := newDB(ctx, 20261213180922)
		const original = `{"artist":{"a":2,"m":3,"s":42},"albumartist":{"a":1},"composer":{"a":2},"maincredit":{"a":2},"total":{"a":3}}`
		_, err := d.ExecContext(ctx, `
			INSERT INTO album (id, name) VALUES ('u1', '[Unknown Album]'), ('u2', '[Unknown Album]');
			INSERT INTO media_file (id, album_id, library_id) VALUES ('t1','u1',1), ('t2','u1',1), ('t3','u2',1);
			INSERT INTO media_file_artists (media_file_id, artist_id, role) VALUES
				('t1','ann','artist'), ('t2','ann','artist'), ('t1','ann','albumartist'), ('t3','ann','composer');
			INSERT INTO library_artist (library_id, artist_id, stats) VALUES
				(1,'ann',?), (2,'ann','{"total":{"a":2}}'), (1,'zoe','{"total":{"a":1}}')`, original)
		Expect(err).NotTo(HaveOccurred())

		stats := func(library int, artist string) string {
			GinkgoHelper()
			var s string
			err := d.QueryRowContext(ctx, "SELECT stats FROM library_artist WHERE library_id=? AND artist_id=?", library, artist).Scan(&s)
			Expect(err).NotTo(HaveOccurred())
			return s
		}
		Expect(goose.UpToContext(ctx, d, "migrations", 20261213182555)).To(Succeed())
		Expect(stats(1, "ann")).To(MatchJSON(`{
			"artist":{"a":2,"m":3,"s":42,"r":1}, "albumartist":{"a":1,"r":0},
			"composer":{"a":2,"r":1}, "maincredit":{"a":2,"r":1}, "total":{"a":3,"r":1}
		}`))
		Expect(stats(2, "ann")).To(MatchJSON(`{"total":{"a":2,"r":2}}`))
		Expect(stats(1, "zoe")).To(MatchJSON(`{"total":{"a":1,"r":1}}`))

		Expect(goose.DownContext(ctx, d, "migrations")).To(Succeed())
		Expect(stats(1, "ann")).To(MatchJSON(original))
	})
})
