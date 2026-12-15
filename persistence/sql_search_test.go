package persistence

import (
	"context"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/utils/slice"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("sqlRepository", func() {
	Describe("formatFullText", func() {
		It("prefixes with a space", func() {
			Expect(formatFullText("legiao urbana")).To(Equal(" legiao urbana"))
		})
	})

	DescribeTable("getSearchStrategy",
		func(backend string, fullString bool, query, expected string) {
			conf.Update(func(c *conf.Options) {
				c.Search.Backend = backend
				c.Search.FullString = fullString
			})

			sql, _, err := getSearchStrategy("media_file", query).ToSQL()
			Expect(err).ToNot(HaveOccurred())
			Expect(sql).To(ContainSubstring(expected))
		},
		Entry("uses FTS by default", "fts", false, "test", "MATCH"),
		Entry("uses legacy LIKE when the backend is legacy", "legacy", false, "test", "media_file.full_text LIKE"),
		Entry("falls back to legacy LIKE when FullString is enabled", "fts", true, "test", "media_file.full_text LIKE"),
		Entry("routes CJK queries to the column LIKE search", "fts", false, "周杰伦", "media_file.title LIKE"),
		Entry("uses legacy for CJK when the backend is legacy", "legacy", false, "周杰伦", "media_file.full_text LIKE"),
	)
})

var _ = Describe("Criteria search", func() {
	var ctx context.Context

	BeforeEach(func() {
		ctx = request.WithUser(log.NewContext(GinkgoT().Context()), adminUser)
	})

	Describe("tracks", func() {
		const mbid = "6a1f0e2b-8c4d-4e5f-9a0b-1c2d3e4f5a6b"
		var mr model.MediaFileRepository
		var ids []string

		put := func(ctx context.Context, mfs ...model.MediaFile) {
			GinkgoHelper()
			for _, mf := range mfs {
				mf.LibraryID = max(mf.LibraryID, 1)
				mf.Path = "criteria-search/" + mf.ID + ".mp3"
				Expect(mr.Put(ctx, &mf)).To(Succeed())
				ids = append(ids, mf.ID)
			}
		}
		list := func(ctx context.Context, c criteria.Criteria) []string {
			GinkgoHelper()
			mfs, err := mr.GetAllByCriteria(ctx, c)
			Expect(err).ToNot(HaveOccurred())
			return slice.Map(mfs, func(mf model.MediaFile) string { return mf.ID })
		}

		BeforeEach(func() {
			mr = newSQLStore(testDB()).MediaFile()
			ids = nil
			DeferCleanup(func() {
				_, _ = sqlb.Delete("media_file").Where(sqlb.Eq{"id": ids}).Exec(ctx, testDB())
			})
			// The prefix-only match comes first by title and by insertion.
			put(ctx,
				model.MediaFile{ID: "zs1", Title: "A Zorblaxian Dawn", AlbumID: albumAbbeyRoad.ID},
				model.MediaFile{ID: "zs2", Title: "Zorblax", AlbumID: albumSgtPeppers.ID, MbzRecordingID: mbid},
				model.MediaFile{ID: "zs3", Title: "東京ゾルブラックス"},
			)
		})

		It("ranks an exact word above a prefix, on every page", func() {
			c := criteria.Criteria{Search: "zorblax", Sort: "relevance"}
			Expect(list(ctx, c)).To(Equal([]string{"zs2", "zs1"}))
			c.Limit, c.Offset = 1, 1
			Expect(list(ctx, c)).To(Equal([]string{"zs1"}))
			Expect(mr.CountByCriteria(ctx, c)).To(Equal(int64(2)))
		})

		It("finds CJK text inside a word", func() {
			c := criteria.Criteria{Search: "京ゾ", Sort: "relevance", Limit: 10}
			Expect(list(ctx, c)).To(Equal([]string{"zs3"}))
			Expect(mr.CountByCriteria(ctx, c)).To(Equal(int64(1)))
		})

		It("matches the track with a MusicBrainz id", func() {
			c := criteria.Criteria{Search: "6A1F0E2B-8C4D-4E5F-9A0B-1C2D3E4F5A6B", Sort: "relevance", Limit: 10}
			Expect(list(ctx, c)).To(Equal([]string{"zs2"}))
		})

		It("matches only tracks that also pass a filter on a joined field", func() {
			alr := newSQLStore(testDB()).Album()
			Expect(alr.SetRating(ctx, 4, albumSgtPeppers.ID)).To(Succeed())
			DeferCleanup(func() {
				_ = alr.SetRating(ctx, 0, albumSgtPeppers.ID)
				_, _ = sqlb.Delete("annotation").Where(sqlb.Eq{"item_id": albumSgtPeppers.ID}).Exec(ctx, testDB())
			})
			c := criteria.Criteria{Search: "zorblax", Expression: criteria.Gt{"albumrating": 3}, Sort: "title", Limit: 10}
			Expect(list(ctx, c)).To(Equal([]string{"zs2"}))
			Expect(mr.CountByCriteria(ctx, c)).To(Equal(int64(1)))
		})

		It("leaves out tracks in libraries the user cannot access", func() {
			adminCtx, lib, user := restrictedFixture("criteria-search")
			put(adminCtx, model.MediaFile{ID: "zs4", Title: "Zorblax Hidden", LibraryID: lib.ID})
			userCtx := request.WithUser(ctx, user)
			c := criteria.Criteria{Search: "zorblax", Sort: "relevance", Limit: 10}
			Expect(list(userCtx, c)).To(ConsistOf("zs1", "zs2"))
			Expect(mr.CountByCriteria(userCtx, c)).To(Equal(int64(2)))
			Expect(list(adminCtx, c)).To(ConsistOf("zs1", "zs2", "zs4"))
		})

		It("leaves out missing tracks", func() {
			Expect(mr.MarkMissing(ctx, true, &model.MediaFile{ID: "zs2"})).To(Succeed())
			c := criteria.Criteria{Search: "zorblax", Sort: "relevance", Limit: 10}
			Expect(list(ctx, c)).To(Equal([]string{"zs1"}))
			Expect(mr.CountByCriteria(ctx, c)).To(Equal(int64(1)))
		})

		It("fails to sort by relevance without a search", func() {
			_, err := mr.GetAllByCriteria(ctx, criteria.Criteria{Sort: "relevance", Limit: 10})
			Expect(err).To(HaveOccurred())
		})
	})

	It("ranks releases by an exact word above a prefix", func() {
		alr := newSQLStore(testDB()).Album()
		for _, al := range []model.Album{{ID: "za1", Name: "A Zorblaxian Dawn"}, {ID: "za2", Name: "Zorblax"}} {
			al.LibraryID = 1
			Expect(alr.Put(ctx, &al)).To(Succeed())
		}
		DeferCleanup(func() {
			_, _ = sqlb.Delete("album").Where(sqlb.Eq{"id": []string{"za1", "za2"}}).Exec(ctx, testDB())
		})
		c := criteria.Criteria{Search: "zorblax", Sort: "relevance", Limit: 10}
		albums, err := alr.GetAllByCriteria(ctx, c)
		Expect(err).ToNot(HaveOccurred())
		Expect(slice.Map(albums, func(al model.Album) string { return al.ID })).To(Equal([]string{"za2", "za1"}))
		Expect(alr.CountByCriteria(ctx, c)).To(Equal(int64(2)))
	})

	DescribeTable("ranks artists by an exact word above a prefix",
		func(filter criteria.Expression) {
			ds := newSQLStore(testDB())
			ar := ds.Artist()
			for _, a := range []model.Artist{{ID: "zr1", Name: "A Zorblaxian Dawn"}, {ID: "zr2", Name: "Zorblax"}} {
				Expect(ar.Put(ctx, &a)).To(Succeed())
				Expect(ds.Library().AddArtist(ctx, 1, a.ID)).To(Succeed())
			}
			DeferCleanup(func() {
				_, _ = sqlb.Delete("artist").Where(sqlb.Eq{"id": []string{"zr1", "zr2"}}).Exec(ctx, testDB())
			})
			c := criteria.Criteria{Search: "zorblax", Expression: filter, Sort: "relevance", Limit: 10}
			artists, err := ar.GetAllByCriteria(ctx, c, model.ArtistFields{SongCount: true})
			Expect(err).ToNot(HaveOccurred())
			Expect(slice.Map(artists, func(a model.Artist) string { return a.ID })).To(Equal([]string{"zr2", "zr1"}))
			Expect(ar.CountByCriteria(ctx, c)).To(Equal(int64(2)))
		},
		Entry("with no filter", nil),
		Entry("with a filter on a grouped total", criteria.Lt{"artistsongcount": 1}),
	)
})
