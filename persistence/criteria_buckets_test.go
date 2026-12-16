package persistence

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/model/request"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Criteria buckets", func() {
	var ctx context.Context
	var repo model.MediaFileRepository
	var lib model.Library
	var restricted model.User
	var ids []string

	jan := time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC)
	feb := time.Date(2026, 2, 3, 10, 0, 0, 0, time.UTC)
	track := func(id, title, albumID, album, albumArtist string, year int, created time.Time) model.MediaFile {
		return model.MediaFile{
			ID: "gb-" + id, Path: "gb/" + id + ".mp3", LibraryID: 1, Title: title, OrderTitle: strings.ToLower(title),
			AlbumID: albumID, Album: album, OrderAlbumName: strings.ToLower(album), AlbumArtist: albumArtist,
			AlbumArtistID: "gb-" + albumArtist, OrderAlbumArtistName: strings.ToLower(albumArtist), Year: year, CreatedAt: created,
		}
	}

	BeforeEach(func() {
		ctx = request.WithUser(log.NewContext(GinkgoT().Context()), adminUser)
		_, lib, restricted = restrictedFixture("buckets")
		repo = newSQLStore(testDB()).MediaFile()
		tracks := []model.MediaFile{
			track("1999", "1999", "gb-al-unknown", consts.UnknownAlbum, "prince", 0, jan),
			track("because", "Because", "gb-al-ar", "Abbey Road", "the beatles", 1969, jan),
			track("come-together", "Come Together", "gb-al-ar", "Abbey Road", "the beatles", 1969, jan),
			track("something", "Something", "gb-al-ar", "Abbey Road", "the beatles", 1969, jan),
			track("help", "Help!", "gb-al-help", "Help!", "the beatles", 1965, jan),
			track("yesterday", "Yesterday", "gb-al-help", "Help!", "the beatles", 1965, jan),
			track("bohemian", "Bohemian Rhapsody", "gb-al-gh1", "Greatest Hits", "queen", 1975, feb),
			track("dancing", "Dancing Queen", "gb-al-gh2", "Greatest Hits", "abba", 1976, feb),
			track("olsen", "Ølsen", "gb-al-unknown", consts.UnknownAlbum, "prince", 0, feb),
		}
		tracks[1].Date, tracks[4].Date = "1969-09-26", "1965-08-06"
		tracks[7].LibraryID = lib.ID
		ids = nil
		for i := range tracks {
			Expect(repo.Put(ctx, &tracks[i])).To(Succeed())
			ids = append(ids, tracks[i].ID)
		}
		DeferCleanup(func() {
			_, _ = sqlb.Delete("media_file").Where(sqlb.Eq{"id": ids}).Exec(ctx, testDB())
		})
	})

	list := func(sort string) criteria.Criteria {
		return criteria.Criteria{Expression: criteria.Is{"id": ids}, Sort: sort}
	}
	buckets := func(c criteria.Criteria, req model.BucketRequest) model.BucketPage {
		GinkgoHelper()
		req.Order = model.BucketOrderList
		page, err := repo.BucketsByCriteria(ctx, c, req)
		Expect(err).ToNot(HaveOccurred())
		return page
	}
	field := func(name string, g model.Granularity) model.BucketRequest {
		return model.BucketRequest{Field: model.BucketField{Field: name, Granularity: g}}
	}
	keys := func(page model.BucketPage) []string {
		res := make([]string, len(page.Buckets))
		for i, b := range page.Buckets {
			res[i] = b.Key
		}
		return res
	}
	counts := func(page model.BucketPage) []int64 {
		res := make([]int64, len(page.Buckets))
		for i, b := range page.Buckets {
			res[i] = b.Count
		}
		return res
	}
	offsets := func(page model.BucketPage) []int64 {
		res := make([]int64, len(page.Buckets))
		for i, b := range page.Buckets {
			res[i] = b.Offset
		}
		return res
	}
	sum := func(page model.BucketPage) int64 {
		var n int64
		for _, c := range counts(page) {
			n += c
		}
		return n
	}

	It("returns letter runs of the whole list with offsets in list order", func() {
		page := buckets(list("title"), field("title", model.GranularityLetter))
		Expect(keys(page)).To(Equal([]string{"#", "B", "C", "D", "H", "S", "Y", "#Z"}))
		Expect(counts(page)).To(Equal([]int64{1, 2, 1, 1, 1, 1, 1, 1}))
		Expect(offsets(page)).To(Equal([]int64{0, 1, 3, 4, 5, 6, 7, 8}))
	})

	It("returns letter runs in reverse for a descending sort", func() {
		page := buckets(list("-title"), field("title", model.GranularityLetter))
		Expect(page.Buckets[0]).To(And(HaveField("Key", "#Z"), HaveField("Offset", BeZero())))
		Expect(page.Buckets[len(page.Buckets)-1]).To(And(HaveField("Key", "#"), HaveField("Offset", int64(8))))
	})

	It("returns decades of the year, with year 0 in the null bucket", func() {
		req := field("year", model.GranularityDecade)
		req.Field.NullValues = []any{0}
		page := buckets(list("year"), req)
		Expect(keys(page)).To(Equal([]string{"0", "1960", "1970"}))
		Expect(counts(page)).To(Equal([]int64{2, 5, 2}))
		Expect(page.Buckets).To(HaveEach(HaveField("Mixed", BeFalse())))
		Expect([]any{page.Buckets[0].Null, page.Buckets[1].Null, page.Buckets[2].Null}).To(Equal([]any{true, false, false}))
		Expect([]any{page.Buckets[0].Value, page.Buckets[1].Value, page.Buckets[2].Value}).To(Equal([]any{nil, int64(1960), int64(1970)}))
	})

	It("keeps same-name releases apart and names them", func() {
		page := buckets(list("album,album_id,title"), field("album_id", model.GranularityValue))
		Expect(keys(page)).To(Equal([]string{"gb-al-unknown", "gb-al-ar", "gb-al-gh1", "gb-al-gh2", "gb-al-help"}))
		Expect(counts(page)).To(Equal([]int64{2, 3, 1, 1, 2}))
		Expect(page.Buckets[0]).To(And(HaveField("Null", true), HaveField("Name", "")))
		Expect(page.Buckets[1]).To(And(HaveField("Null", false), HaveField("Name", "Abbey Road")))
		Expect(page.Buckets[2].Name).To(Equal("Greatest Hits"))
		Expect(page.Buckets[3].Name).To(Equal("Greatest Hits"))
	})

	It("names library buckets", func() {
		page := buckets(list("library_id,title"), field("library_id", model.GranularityValue))
		Expect(keys(page)).To(Equal([]string{"1", strconv.Itoa(lib.ID)}))
		Expect(page.Buckets[1]).To(And(HaveField("Name", lib.Name), HaveField("Count", int64(1)), HaveField("Offset", int64(8))))
	})

	It("counts only libraries the user can access", func() {
		ctx = request.WithUser(ctx, restricted)
		page := buckets(list("album,album_id,title"), field("album_id", model.GranularityValue))
		Expect(keys(page)).ToNot(ContainElement("gb-al-gh2"))
		Expect(sum(page)).To(Equal(int64(8)))
		Expect(repo.CountByCriteria(ctx, list("title"))).To(Equal(int64(8)))
	})

	It("pages buckets and counts them", func() {
		req := field("title", model.GranularityLetter)
		req.Offset, req.Limit, req.Total = 2, 2, true
		page := buckets(list("title"), req)
		Expect(keys(page)).To(Equal([]string{"C", "D"}))
		Expect(offsets(page)).To(Equal([]int64{3, 4}))
		Expect(page.Total).To(Equal(int64(8)))
	})

	It("matches CountByCriteria for every filter", func() {
		matches := func(c criteria.Criteria, want int64) {
			GinkgoHelper()
			Expect(sum(buckets(c, field("title", model.GranularityLetter)))).To(Equal(want))
			Expect(repo.CountByCriteria(ctx, c)).To(Equal(want))
		}
		matches(criteria.Criteria{Expression: criteria.All{criteria.Is{"id": ids}, criteria.Is{"year": 1969}}, Sort: "title"}, 3)
		byText := list("title")
		byText.Text = "help"
		matches(byText, 2)
	})

	It("keys text values on their sort form and flags buckets with several spellings", func() {
		loud := track("loud", "COME TOGETHER", "gb-al-ar", "Abbey Road", "the beatles", 1969, jan)
		loud.OrderTitle = "come together"
		Expect(repo.Put(ctx, &loud)).To(Succeed())
		ids = append(ids, loud.ID)

		page := buckets(list("title"), field("title", model.GranularityValue))
		Expect(page.Buckets).To(HaveLen(9))
		Expect(page.Buckets[3]).To(And(HaveField("Count", int64(2)), HaveField("Offset", int64(3)),
			HaveField("Mixed", true), HaveField("Value", "COME TOGETHER")))
		Expect(page.Buckets[1]).To(And(HaveField("Count", int64(1)), HaveField("Mixed", false), HaveField("Value", "Because")))
	})

	It("groups timestamps by month and partial dates by year", func() {
		conf.Update(func(c *conf.Options) { c.RecentlyAddedBy = consts.RecentlyAddedByScan })
		months := buckets(list("dateadded"), field("dateadded", model.GranularityMonth))
		Expect(keys(months)).To(Equal([]string{"2026-01", "2026-02"}))
		Expect(counts(months)).To(Equal([]int64{6, 3}))
		Expect(months.Buckets[1].Value).To(Equal("2026-02"))

		years := buckets(list("date"), field("date", model.GranularityYear))
		Expect(keys(years)).To(Equal([]string{"", "1965", "1969"}))
		Expect(counts(years)).To(Equal([]int64{7, 1, 1}))
		Expect([]any{years.Buckets[0].Null, years.Buckets[1].Value}).To(Equal([]any{true, int64(1965)}))
	})

	It("groups releases and artists by the letter of their name", func() {
		ds := newSQLStore(testDB())
		releases, err := ds.Album().BucketsByCriteria(ctx,
			criteria.Criteria{Expression: criteria.Is{"id": []string{"101", "102", "106"}}, Sort: "album"},
			model.BucketRequest{Field: model.BucketField{Field: "album", Granularity: model.GranularityLetter}, Order: model.BucketOrderList})
		Expect(err).ToNot(HaveOccurred())
		Expect(keys(releases)).To(Equal([]string{"A", "S"}))
		Expect(counts(releases)).To(Equal([]int64{2, 1}))

		artists, err := ds.Artist().BucketsByCriteria(ctx,
			criteria.Criteria{Expression: criteria.Is{"id": []string{"2", "3", "5"}}, Sort: "-artistname"},
			model.BucketRequest{Field: model.BucketField{Field: "artistname", Granularity: model.GranularityLetter}, Order: model.BucketOrderList})
		Expect(err).ToNot(HaveOccurred())
		Expect(keys(artists)).To(Equal([]string{"R", "K", "B"}))
		Expect(offsets(artists)).To(Equal([]int64{0, 1, 2}))
	})

	It("groups by the ids of a tag, but not on artists", func() {
		criteria.AddTagNames([]string{"mood"})
		Expect(TrackBucketField(model.BucketField{Field: "mood_id"})).To(Succeed())
		Expect(ArtistBucketField(model.BucketField{Field: "mood_id"})).ToNot(Succeed())
	})

	It("rejects an order it cannot group in yet", func() {
		_, err := repo.BucketsByCriteria(ctx, list("title"),
			model.BucketRequest{Field: model.BucketField{Field: "title", Granularity: model.GranularityValue}, Order: model.BucketOrderCountDesc})
		Expect(err).To(HaveOccurred())
	})

	Describe("sections", func() {
		sections := func(c criteria.Criteria, levels ...model.BucketField) []model.Section {
			GinkgoHelper()
			res, err := repo.SectionsByCriteria(ctx, c, levels)
			Expect(err).ToNot(HaveOccurred())
			return res
		}
		releasePage := func(offset, limit int) criteria.Criteria {
			c := list("album,album_id,title")
			c.Offset, c.Limit = offset, limit
			return c
		}
		release := model.BucketField{Field: "album_id", Granularity: model.GranularityValue}
		sectionKeys := func(s []model.Section) []string {
			res := make([]string, len(s))
			for i := range s {
				res[i] = s[i].Key
			}
			return res
		}

		It("returns the page's sections with whole counts and first offsets", func() {
			page := sections(releasePage(4, 4), release)
			Expect(sectionKeys(page)).To(Equal([]string{"gb-al-ar", "gb-al-gh1", "gb-al-gh2", "gb-al-help"}))
			Expect([]int64{page[0].Count, page[1].Count, page[2].Count, page[3].Count}).To(Equal([]int64{3, 1, 1, 2}))
			Expect([]int64{page[0].Offset, page[1].Offset, page[2].Offset, page[3].Offset}).To(Equal([]int64{2, 5, 6, 7}))
			Expect(page[0].Name).To(Equal("Abbey Road"))
		})

		It("returns library sections, whose ids are integers", func() {
			c := list("library_id,title")
			c.Offset, c.Limit = 7, 2
			page := sections(c, model.BucketField{Field: "library_id", Granularity: model.GranularityValue})
			Expect(sectionKeys(page)).To(Equal([]string{"1", strconv.Itoa(lib.ID)}))
			Expect(page[1]).To(And(HaveField("Name", lib.Name), HaveField("Count", int64(1)), HaveField("Offset", int64(8))))
		})

		It("returns no sections past the end", func() {
			page := sections(releasePage(50, 10), release)
			Expect(page).ToNot(BeNil())
			Expect(page).To(BeEmpty())
		})

		It("starts at the first row when the page does", func() {
			page := sections(releasePage(0, 3), release)
			Expect(sectionKeys(page)).To(Equal([]string{"gb-al-unknown", "gb-al-ar"}))
			Expect(page[0]).To(And(HaveField("Offset", BeZero()), HaveField("Count", int64(2)), HaveField("Null", true)))
			Expect(page[1].Offset).To(Equal(int64(2)))
		})

		It("agrees with BucketsByCriteria in list order", func() {
			letter := model.BucketField{Field: "title", Granularity: model.GranularityLetter}
			all := buckets(list("title"), model.BucketRequest{Field: letter})
			byKey := map[string]model.Bucket{}
			for _, b := range all.Buckets {
				byKey[b.Key] = b
			}
			for _, offset := range []int{0, 3, 6} {
				c := list("title")
				c.Offset, c.Limit = offset, 3
				page := sections(c, letter)
				Expect(page).ToNot(BeEmpty())
				for _, s := range page {
					Expect(s.Bucket).To(Equal(byKey[s.Key]), "offset %d, key %q", offset, s.Key)
				}
			}
		})

		It("scans the page of a title list on the visible title index", func() {
			spy := &querySpy{DBTX: testDB()}
			c := criteria.Criteria{Sort: "title", Offset: 2, Limit: 2}
			_, err := newSQLStore(spy).MediaFile().SectionsByCriteria(ctx, c,
				[]model.BucketField{{Field: "title", Granularity: model.GranularityLetter}})
			Expect(err).ToNot(HaveOccurred())

			stmt := spy.statements[0]
			plan, err := queryPlan(testDB(), stmt.query, stmt.args...)
			Expect(err).ToNot(HaveOccurred())
			Expect(plan).To(ContainElement(ContainSubstring("media_file_visible_title")))
		})

		It("rejects anything but one level", func() {
			_, err := repo.SectionsByCriteria(ctx, releasePage(0, 3), nil)
			Expect(err).To(HaveOccurred())
		})
	})

	Describe("under the sort's collation", func() {
		add := func(id, title, sortTitle string) {
			GinkgoHelper()
			mf := track(id, title, "gb-al-coll", "Collated", "abba", 1980, feb)
			mf.SortTitle = sortTitle
			Expect(repo.Put(ctx, &mf)).To(Succeed())
			ids = append(ids, mf.ID)
		}
		// Each bucket's rows, read from the list at the bucket's offset, all carry the bucket's title.
		agreeWithList := func(bs []model.Bucket, wantLen int) {
			GinkgoHelper()
			songs, err := repo.GetAllByCriteria(ctx, list("title"))
			Expect(err).ToNot(HaveOccurred())
			Expect(bs).To(HaveLen(wantLen))
			for _, b := range bs {
				for _, mf := range songs[b.Offset : b.Offset+b.Count] {
					Expect(mf.Title).To(Equal(b.Value), "bucket %q at %d", b.Key, b.Offset)
				}
			}
		}
		titleBuckets := func() []model.Bucket {
			return buckets(list("title"), field("title", model.GranularityValue)).Buckets
		}
		titleSections := func() []model.Bucket {
			GinkgoHelper()
			c := list("title")
			c.Limit = 20
			res, err := repo.SectionsByCriteria(ctx, c, []model.BucketField{{Field: "title", Granularity: model.GranularityValue}})
			Expect(err).ToNot(HaveOccurred())
			bs := make([]model.Bucket, len(res))
			for i := range res {
				bs[i] = res[i].Bucket
			}
			return bs
		}

		It("keeps case variants of a sort tag in one run", func() {
			conf.Update(func(c *conf.Options) { c.PreferSortTags = true })
			add("same-1", "Same", "Same")
			add("same-2", "Same", "same")
			add("same-3", "Same", "Same")

			agreeWithList(titleBuckets(), 10)
			agreeWithList(titleSections(), 10)
			Expect(titleSections()).To(ContainElement(And(HaveField("Count", int64(3)), HaveField("Offset", int64(6)))))
		})

		It("orders runs by natural sort", func() {
			conf.Update(func(c *conf.Options) { c.EnableNaturalSorting = true })
			add("track-9", "Track 9", "")
			add("track-10", "Track 10", "")

			agreeWithList(titleBuckets(), 11)
			agreeWithList(titleSections(), 11)
		})
	})

	DescribeTable("checks the fields an entity can group by",
		func(check func(model.BucketField) error, f model.BucketField, ok bool) {
			if ok {
				Expect(check(f)).To(Succeed())
			} else {
				Expect(check(f)).ToNot(Succeed())
			}
		},
		Entry("track lyrics", TrackBucketField, model.BucketField{Field: "lyrics", Granularity: model.GranularityValue}, false),
		Entry("track compilation", TrackBucketField, model.BucketField{Field: "compilation", Granularity: model.GranularityValue}, false),
		Entry("track title by decade", TrackBucketField, model.BucketField{Field: "title", Granularity: model.GranularityDecade}, false),
		Entry("track composers", TrackBucketField, model.BucketField{Field: "composer_id", Granularity: model.GranularityValue}, true),
		Entry("release name by letter", AlbumBucketField, model.BucketField{Field: "album", Granularity: model.GranularityLetter}, true),
		Entry("artist name by letter", ArtistBucketField, model.BucketField{Field: "artistname", Granularity: model.GranularityLetter}, true),
		Entry("artist library", ArtistBucketField, model.BucketField{Field: "library_id", Granularity: model.GranularityValue}, false),
	)
})
