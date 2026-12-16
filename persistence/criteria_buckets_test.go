package persistence

import (
	"context"
	"fmt"
	"maps"
	"slices"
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
	"github.com/navidrome/navidrome/utils/gg"
	"github.com/navidrome/navidrome/utils/slice"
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
	rock, pop, calm := model.NewTag("genre", "Rock"), model.NewTag("genre", "Pop"), model.NewTag("mood", "calm")
	tagIDs := []string{rock.ID, pop.ID, calm.ID}
	artists := []model.Artist{
		{ID: "gb-the beatles", Name: "The Beatles", OrderArtistName: "beatles"},
		{ID: "gb-queen", Name: "Queen", OrderArtistName: "queen"},
		{ID: "gb-abba", Name: "ABBA", OrderArtistName: "abba"},
		{ID: "gb-prince", Name: "Prince", OrderArtistName: "prince"},
		{ID: "gb-c-john", Name: "John Lennon", OrderArtistName: "john lennon"},
		{ID: "gb-c-paul", Name: "Paul McCartney", OrderArtistName: "paul mccartney"},
		{ID: "gb-c-george", Name: "George Harrison", OrderArtistName: "george harrison"},
	}
	// The placeholder rows the [Unknown Album] test reads; the second has no tracks until a spec adds one.
	unknownAlbums := []string{"gb-al-unknown", "gb-al-unknown2"}
	artistIDs := make([]string, len(artists))
	for i := range artists {
		artistIDs[i] = artists[i].ID
	}
	participant := func(id string, subRole string) model.Participant {
		return model.Participant{ID: id, SubRole: subRole}
	}

	track := func(id, title, albumID, album, albumArtist string, year int, created time.Time) model.MediaFile {
		return model.MediaFile{
			ID: "gb-" + id, Path: "gb/" + id + ".mp3", LibraryID: 1, Title: title, OrderTitle: strings.ToLower(title),
			AlbumID: albumID, Album: album, OrderAlbumName: strings.ToLower(album), AlbumArtist: albumArtist,
			AlbumArtistID: "gb-" + albumArtist, OrderAlbumArtistName: strings.ToLower(albumArtist), Year: year, CreatedAt: created,
			Participants: model.Participants{model.RoleAlbumArtist: {participant("gb-"+albumArtist, "")}},
		}
	}

	BeforeEach(func() {
		ctx = request.WithUser(log.NewContext(GinkgoT().Context()), adminUser)
		_, lib, restricted = restrictedFixture("buckets")
		ds := newSQLStore(testDB())
		repo = ds.MediaFile()
		// Other specs leave these tags behind with another spelling.
		_, err := sqlb.Delete("tag").Where(sqlb.Eq{"id": tagIDs}).Exec(ctx, testDB())
		Expect(err).ToNot(HaveOccurred())
		Expect(ds.Tag().Add(ctx, 1, rock, pop, calm)).To(Succeed())
		for i := range artists {
			Expect(ds.Artist().Put(ctx, &artists[i])).To(Succeed())
		}
		for _, id := range unknownAlbums {
			Expect(ds.Album().Put(ctx, &model.Album{ID: id, Name: consts.UnknownAlbum, LibraryID: 1})).To(Succeed())
		}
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
		for i, d := range []float32{379.5, 165.25, 259, 182.75, 138.5, 125, 354, 230.5, 60} {
			tracks[i].Duration = d
		}
		tracks[7].LibraryID = lib.ID
		for _, i := range []int{1, 2, 3, 4, 6} {
			tracks[i].Tags = model.Tags{"genre": {"Rock"}}
		}
		tracks[4].Tags["genre"] = append(tracks[4].Tags["genre"], "Pop")
		tracks[5].Tags = model.Tags{"genre": {"Pop"}, "mood": {"CALM"}}
		tracks[7].Tags = model.Tags{"genre": {"Pop"}}
		tracks[1].Tags["mood"] = []string{"calm"}
		// John twice, with a sub-role, so his composer rows outnumber his tracks.
		tracks[5].Participants[model.RoleComposer] = model.ParticipantList{
			participant("gb-c-john", ""), participant("gb-c-john", "lyricist"), participant("gb-c-paul", "")}
		tracks[3].Participants[model.RoleComposer] = model.ParticipantList{participant("gb-c-george", "")}
		ids = nil
		for i := range tracks {
			Expect(repo.Put(ctx, &tracks[i])).To(Succeed())
			ids = append(ids, tracks[i].ID)
		}
		DeferCleanup(func() {
			_, _ = sqlb.Delete("media_file").Where(sqlb.Eq{"id": ids}).Exec(ctx, testDB())
			_, _ = sqlb.Delete("artist").Where(sqlb.Eq{"id": artistIDs}).Exec(ctx, testDB())
			_, _ = sqlb.Delete("tag").Where(sqlb.Eq{"id": tagIDs}).Exec(ctx, testDB())
			_, _ = sqlb.Delete("album").Where(sqlb.Eq{"id": unknownAlbums}).Exec(ctx, testDB())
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
		Expect(keys(page)).To(Equal([]string{"", "gb-al-ar", "gb-al-gh1", "gb-al-gh2", "gb-al-help"}))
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

	It("keeps each case of a value in a run of its own under a case-sensitive sort", func() {
		var codecIDs []string
		for i, codec := range []string{"MP3", "MP3", "flac", "mp3"} {
			mf := track("codec-"+strconv.Itoa(i), "Codec", "gb-al-codec", "Codecs", "abba", 1980, feb)
			mf.Codec = codec
			Expect(repo.Put(ctx, &mf)).To(Succeed())
			ids, codecIDs = append(ids, mf.ID), append(codecIDs, mf.ID)
		}
		c := criteria.Criteria{Expression: criteria.Is{"id": codecIDs}, Sort: "codec"}
		index := buckets(c, field("codec", model.GranularityValue))
		Expect(keys(index)).To(Equal([]string{"MP3", "flac", "mp3"}))
		Expect(offsets(index)).To(Equal([]int64{0, 2, 3}))

		c.Offset, c.Limit = 1, 2
		page, err := repo.SectionsByCriteria(ctx, c, []model.BucketField{{Field: "codec", Granularity: model.GranularityValue}})
		Expect(err).ToNot(HaveOccurred())
		Expect(slice.Map(page, func(s model.Section) model.Bucket { return model.Bucket{Key: s.Key, Count: s.Count, Offset: s.Offset} })).
			To(Equal([]model.Bucket{{Key: "MP3", Count: 2, Offset: 0}, {Key: "flac", Count: 1, Offset: 2}}))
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

	It("rejects list order on a multi-valued field", func() {
		_, err := repo.BucketsByCriteria(ctx, list("title"),
			model.BucketRequest{Field: model.BucketField{Field: "genre_id"}, Order: model.BucketOrderList})
		Expect(err).To(HaveOccurred())
	})

	Describe("facets", func() {
		facet := func(fieldName string, order model.BucketOrder) model.BucketRequest {
			return model.BucketRequest{Field: model.BucketField{Field: fieldName}, Order: order}
		}
		facets := func(req model.BucketRequest) model.BucketPage {
			GinkgoHelper()
			page, err := repo.BucketsByCriteria(ctx, list("title"), req)
			Expect(err).ToNot(HaveOccurred())
			return page
		}
		names := func(page model.BucketPage) []string {
			res := make([]string, len(page.Buckets))
			for i, b := range page.Buckets {
				res[i] = b.Name
			}
			return res
		}

		It("counts distinct tracks per genre, most first, ties by label", func() {
			page := facets(facet("genre_id", model.BucketOrderCountDesc))
			Expect(keys(page)).To(Equal([]string{rock.ID, pop.ID}))
			Expect(names(page)).To(Equal([]string{"Rock", "Pop"}))
			Expect(counts(page)).To(Equal([]int64{5, 3}))
		})

		It("counts a track once per composer", func() {
			page := facets(facet("composer_id", model.BucketOrderCountDesc))
			Expect(keys(page)).To(Equal([]string{"gb-c-george", "gb-c-john", "gb-c-paul"}))
			Expect(counts(page)).To(Equal([]int64{1, 1, 1}))
		})

		It("orders by count or label, either way", func() {
			Expect(names(facets(facet("genre_id", model.BucketOrderCount)))).To(Equal([]string{"Pop", "Rock"}))
			Expect(names(facets(facet("composer_id", model.BucketOrderLabel)))).To(
				Equal([]string{"George Harrison", "John Lennon", "Paul McCartney"}))
			Expect(names(facets(facet("composer_id", model.BucketOrderLabelDesc)))).To(
				Equal([]string{"Paul McCartney", "John Lennon", "George Harrison"}))
		})

		It("folds a JSON tag's case into one bucket", func() {
			criteria.AddTagNames([]string{"mood"})
			page := facets(facet("mood_id", model.BucketOrderCountDesc))
			Expect(page.Buckets).To(HaveLen(1))
			Expect(page.Buckets[0]).To(And(HaveField("Key", calm.ID), HaveField("Name", "calm"), HaveField("Count", int64(2))))
		})

		It("returns selected keys past the limit", func() {
			req := facet("genre_id", model.BucketOrderCountDesc)
			req.Limit, req.Selected = 1, []string{pop.ID}
			Expect(keys(facets(req))).To(Equal([]string{rock.ID, pop.ID}))
		})

		It("marks selected keys in place, returning only the page", func() {
			req := facet("genre_id", model.BucketOrderCountDesc)
			req.Limit, req.Selected, req.SelectedInPlace = 1, []string{pop.ID, "no-such-genre"}, true
			Expect(facets(req).Buckets).To(Equal([]model.Bucket{{Key: rock.ID, Name: "Rock", Count: 5}}))
			req.Offset = 1
			Expect(facets(req).Buckets).To(Equal([]model.Bucket{{Key: pop.ID, Name: "Pop", Count: 3, Selected: true}}))
		})

		It("returns a selected key no match has, with count 0 and its name", func() {
			req := facet("genre_id", model.BucketOrderCountDesc)
			req.Selected = []string{pop.ID}
			page, err := repo.BucketsByCriteria(ctx, criteria.Criteria{Expression: criteria.Is{"id": "gb-because"}}, req)
			Expect(err).ToNot(HaveOccurred())
			Expect(page.Buckets).To(Equal([]model.Bucket{
				{Key: rock.ID, Name: "Rock", Count: 1},
				{Key: pop.ID, Name: "Pop", Count: 0, Selected: true},
			}))
		})

		It("leaves out a selected key outside the user's libraries", func() {
			ctx = request.WithUser(ctx, restricted)
			req := facet("albumartist_id", model.BucketOrderCountDesc)
			req.Selected = []string{"gb-abba"}
			Expect(keys(facets(req))).ToNot(ContainElement("gb-abba"))
		})

		It("returns the buckets of selected names past the limit, ignoring case", func() {
			req := facet("albumartist_id", model.BucketOrderCountDesc)
			req.Limit, req.SelectedNames = 1, []string{"QUEEN"}
			page := facets(req)
			Expect(keys(page)).To(Equal([]string{"gb-the beatles", "gb-queen"}))
			Expect(page.Buckets[0].Selected).To(BeFalse())
			Expect(page.Buckets[1].Selected).To(BeTrue())
		})

		It("returns the buckets of selected values past the limit, keyed like their rows", func() {
			req := facet("title", model.BucketOrderCountDesc)
			req.Limit, req.SelectedValues = 1, []any{"Something", "Nothing at all"}
			page := facets(req)
			Expect(keys(page)).To(Equal([]string{"1999", "something"}))
			Expect(counts(page)).To(Equal([]int64{1, 1}))
			Expect(page.Buckets[1].Selected).To(BeTrue())
		})

		It("selects the codec bucket a value in another case picks, as the codec filter matches in any case", func() {
			mf := track("codec-flac", "Codec", "gb-al-codec", "Codecs", "abba", 1980, feb)
			mf.Codec = "flac"
			Expect(repo.Put(ctx, &mf)).To(Succeed())
			ids = append(ids, mf.ID)

			req := facet("codec", model.BucketOrderCountDesc)
			req.SelectedValues = []any{"FLAC"}
			page := facets(req)
			Expect(keys(page)).To(ContainElement("flac"))
			Expect(slice.Filter(page.Buckets, func(b model.Bucket) bool { return b.Selected })).
				To(ConsistOf(HaveField("Key", "flac")))

			unmatched, err := repo.BucketsByCriteria(ctx, criteria.Criteria{Expression: criteria.Is{"id": "gb-because"}}, req)
			Expect(err).ToNot(HaveOccurred())
			Expect(unmatched.Buckets).To(ConsistOf(And(HaveField("Key", "flac"), HaveField("Count", int64(0)),
				HaveField("Selected", true))))
		})

		It("returns a selected value no match has, with count 0", func() {
			req := facet("title", model.BucketOrderCountDesc)
			req.SelectedValues = []any{"Yesterday"}
			page, err := repo.BucketsByCriteria(ctx, criteria.Criteria{Expression: criteria.Is{"id": "gb-because"}}, req)
			Expect(err).ToNot(HaveOccurred())
			Expect(keys(page)).To(Equal([]string{"because", "yesterday"}))
			Expect(counts(page)).To(Equal([]int64{1, 0}))
			Expect(page.Buckets[1].Selected).To(BeTrue())
		})

		It("pages buckets and counts every value", func() {
			req := facet("composer_id", model.BucketOrderLabel)
			req.Offset, req.Limit, req.Total = 1, 1, true
			page := facets(req)
			Expect(keys(page)).To(Equal([]string{"gb-c-john"}))
			Expect(page.Total).To(Equal(int64(3)))

			req.Offset = 5
			page = facets(req)
			Expect(page.Buckets).To(BeEmpty())
			Expect(page.Total).To(Equal(int64(3)))
		})

		It("keeps buckets whose label has a word starting with the text", func() {
			search := func(text string) []string {
				req := facet("albumartist_id", model.BucketOrderLabel)
				req.Text = text
				return keys(facets(req))
			}
			Expect(search("bea")).To(Equal([]string{"gb-the beatles"}))
			Expect(search("THE")).To(Equal([]string{"gb-the beatles"}))
			Expect(search("eat")).To(BeEmpty())
			Expect(search("pri%")).To(BeEmpty())
		})

		It("matches the text against the sort form of an artist or release", func() {
			sakamoto := model.Artist{ID: "gb-sakamoto", Name: "坂本龍一", OrderArtistName: "sakamoto ryuichi"}
			Expect(newSQLStore(testDB()).Artist().Put(ctx, &sakamoto)).To(Succeed())
			release := model.Album{ID: "gb-al-merry", Name: "戦場のメリークリスマス", OrderAlbumName: "merry christmas mr lawrence", LibraryID: 1}
			Expect(newSQLStore(testDB()).Album().Put(ctx, &release)).To(Succeed())
			DeferCleanup(func() {
				_, _ = sqlb.Delete("artist").Where(sqlb.Eq{"id": sakamoto.ID}).Exec(ctx, testDB())
				_, _ = sqlb.Delete("album").Where(sqlb.Eq{"id": release.ID}).Exec(ctx, testDB())
			})
			mf := track("merry", "Merry Christmas Mr. Lawrence", release.ID, release.Name, "sakamoto", 1983, feb)
			Expect(repo.Put(ctx, &mf)).To(Succeed())
			ids = append(ids, mf.ID)

			search := func(field, text string) []string {
				req := facet(field, model.BucketOrderLabel)
				req.Text = text
				return keys(facets(req))
			}
			Expect(search("albumartist_id", "saka")).To(Equal([]string{sakamoto.ID}))
			Expect(search("album_id", "merry")).To(Equal([]string{release.ID}))
		})

		It("folds the accents of a tag's label", func() {
			electro := model.NewTag("genre", "Électro")
			Expect(newSQLStore(testDB()).Tag().Add(ctx, 1, electro)).To(Succeed())
			DeferCleanup(func() { _, _ = sqlb.Delete("tag").Where(sqlb.Eq{"id": electro.ID}).Exec(ctx, testDB()) })
			mf := track("robot", "Robot", "gb-al-machine", "Machine", "abba", 1978, feb)
			mf.Tags = model.Tags{"genre": {"Électro"}}
			Expect(repo.Put(ctx, &mf)).To(Succeed())
			ids = append(ids, mf.ID)

			req := facet("genre_id", model.BucketOrderLabel)
			req.Text = "elec"
			Expect(keys(facets(req))).To(Equal([]string{electro.ID}))
		})

		It("folds the accents of the text", func() {
			req := facet("genre_id", model.BucketOrderLabel)
			req.Text = "röck"
			Expect(keys(facets(req))).To(Equal([]string{rock.ID}))
		})

		It("orders releases by their own year", func() {
			alr := newSQLStore(testDB()).Album()
			years := map[string]int{"gb-al-ar": 1969, "gb-al-help": 1965, "gb-al-gh1": 1975, "gb-al-gh2": 1976}
			for id, year := range years {
				Expect(alr.Put(ctx, &model.Album{ID: id, Name: id, LibraryID: 1, MaxYear: year})).To(Succeed())
			}
			DeferCleanup(func() {
				_, _ = sqlb.Delete("album").Where(sqlb.Eq{"id": slices.Collect(maps.Keys(years))}).Exec(ctx, testDB())
			})
			req := facet("album_id", model.BucketOrderRef)
			req.RefSort = "-year"
			Expect(keys(facets(req))).To(Equal([]string{"gb-al-gh2", "gb-al-gh1", "gb-al-ar", "gb-al-help"}))
		})

		It("counts scalar values, leaving out the null ones", func() {
			req := facet("year", model.BucketOrderLabelDesc)
			req.Field.Granularity, req.Field.NullValues = model.GranularityDecade, []any{0}
			page := facets(req)
			Expect([]any{page.Buckets[0].Value, page.Buckets[1].Value}).To(Equal([]any{int64(1970), int64(1960)}))
			Expect(counts(page)).To(Equal([]int64{2, 5}))
		})

		It("counts every non-letter title in one # bucket", func() {
			req := facet("title", model.BucketOrderLabel)
			req.Field.Granularity = model.GranularityLetter
			page := facets(req)
			Expect(keys(page)).To(Equal([]string{"#", "B", "C", "D", "H", "S", "Y"}))
			Expect(counts(page)).To(Equal([]int64{2, 2, 1, 1, 1, 1, 1}))
		})

		It("never returns a null facet bucket", func() {
			page := facets(facet("album_id", model.BucketOrderCountDesc))
			Expect(keys(page)).To(Equal([]string{"gb-al-ar", "gb-al-help", "gb-al-gh1", "gb-al-gh2"}))
		})

		It("leaves out the [Unknown Artist] when the list hides it", func() {
			Expect(newSQLStore(testDB()).Artist().Put(ctx, &model.Artist{ID: consts.UnknownArtistID, Name: consts.UnknownArtist})).To(Succeed())
			DeferCleanup(func() {
				_, _ = sqlb.Delete("artist").Where(sqlb.Eq{"id": consts.UnknownArtistID}).Exec(ctx, testDB())
			})
			mf := track("nobody", "Nobody", "gb-al-nobody", "Nobody", "nobody", 2000, jan)
			mf.Participants = model.Participants{model.RoleAlbumArtist: {participant(consts.UnknownArtistID, "")}}
			Expect(repo.Put(ctx, &mf)).To(Succeed())
			ids = append(ids, mf.ID)

			c := list("title")
			c.HideUnknownArtist = true
			page, err := repo.BucketsByCriteria(ctx, c, facet("albumartist_id", model.BucketOrderCountDesc))
			Expect(err).ToNot(HaveOccurred())
			Expect(keys(page)).To(Equal([]string{"gb-the beatles", "gb-prince", "gb-abba", "gb-queen"}))
		})

		It("counts only libraries the user can access", func() {
			ctx = request.WithUser(ctx, restricted)
			page := facets(facet("genre_id", model.BucketOrderCountDesc))
			Expect(page.Buckets[1]).To(And(HaveField("Key", pop.ID), HaveField("Count", int64(2))))
		})

		It("counts the releases of each release artist", func() {
			alr := newSQLStore(testDB()).Album()
			albumIDs := []string{"gb-al-x", "gb-al-y", "gb-al-z"}
			for i, artistID := range []string{"gb-queen", "gb-the beatles", "gb-queen"} {
				al := model.Album{ID: albumIDs[i], Name: albumIDs[i], LibraryID: 1,
					Participants: model.Participants{model.RoleAlbumArtist: {participant(artistID, "")}}}
				Expect(alr.Put(ctx, &al)).To(Succeed())
			}
			DeferCleanup(func() {
				_, _ = sqlb.Delete("album").Where(sqlb.Eq{"id": albumIDs}).Exec(ctx, testDB())
			})
			page, err := alr.BucketsByCriteria(ctx, criteria.Criteria{Expression: criteria.Is{"id": albumIDs}},
				facet("albumartist_id", model.BucketOrderCountDesc))
			Expect(err).ToNot(HaveOccurred())
			Expect(keys(page)).To(Equal([]string{"gb-queen", "gb-the beatles"}))
			Expect(counts(page)).To(Equal([]int64{2, 1}))
		})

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

		It("keeps the whole count and first offset of a section that fills the page", func() {
			page := sections(releasePage(3, 1), release)
			Expect(page).To(HaveExactElements(And(HaveField("Key", "gb-al-ar"), HaveField("Count", int64(3)),
				HaveField("Offset", int64(2)))))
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
			Expect(sectionKeys(page)).To(Equal([]string{"", "gb-al-ar"}))
			Expect(page[0]).To(And(HaveField("Offset", BeZero()), HaveField("Count", int64(2)), HaveField("Null", true)))
			Expect(page[1].Offset).To(Equal(int64(2)))
		})

		It("puts the tracks of every [Unknown Album] row in one null section", func() {
			mystery := track("mystery", "Mystery", "gb-al-unknown2", consts.UnknownAlbum, "prince", 1980, feb)
			Expect(repo.Put(ctx, &mystery)).To(Succeed())
			ids = append(ids, mystery.ID)
			page := sections(releasePage(1, 3), release)
			Expect(page[0]).To(And(HaveField("Key", ""), HaveField("Null", true), HaveField("Count", int64(3)),
				HaveField("Offset", BeZero())))
			Expect(buckets(list("album,album_id,title"), field("album_id", model.GranularityValue)).Buckets[0]).
				To(And(HaveField("Key", ""), HaveField("Count", int64(3))))
		})

		It("finds the rows of a null release section on the release index", func() {
			src, err := trackListEntity.bucketSource(release)
			Expect(err).ToNot(HaveOccurred())
			query, args, err := sqlb.Select("media_file.id").From("media_file").Where(src.lookup([]string{"", "gb-al-ar"})).ToSQL()
			Expect(err).ToNot(HaveOccurred())
			plan, err := queryPlan(testDB(), string(query), args...)
			Expect(err).ToNot(HaveOccurred())
			Expect(plan).ToNot(ContainElement(HavePrefix("SCAN media_file")))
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

		Describe("two levels", func() {
			albumArtist := model.BucketField{Field: "albumartist_id", Granularity: model.GranularityValue}
			byArtist := func(offset, limit int) criteria.Criteria {
				c := releasePage(offset, limit)
				c.Sort, c.Expand = "albumartist_id,album,album_id,title", "albumartist_id"
				return c
			}
			inner := func(s model.Section) []model.Bucket {
				return slice.Map(s.Sections, func(in model.Section) model.Bucket {
					return model.Bucket{Key: in.Key, Count: in.Count, Offset: in.Offset}
				})
			}

			It("nests the second level under the first", func() {
				page := sections(byArtist(0, 0), albumArtist, release)
				Expect(sectionKeys(page)).To(Equal([]string{"gb-abba", "gb-the beatles", "gb-prince", "gb-queen"}))
				beatles := page[1]
				Expect(beatles).To(And(HaveField("Count", int64(5)), HaveField("Offset", int64(1))))
				Expect(inner(beatles)).To(Equal([]model.Bucket{
					{Key: "gb-al-ar", Count: 3, Offset: 1},
					{Key: "gb-al-help", Count: 2, Offset: 4},
				}))
				Expect(beatles.Sections[0].Name).To(Equal("Abbey Road"))
				Expect(page[2].Sections).To(HaveExactElements(And(HaveField("Null", true), HaveField("Count", int64(2)),
					HaveField("Offset", int64(6)))))
			})

			It("counts the second level's rows before a page that starts inside it", func() {
				page := sections(byArtist(3, 4), albumArtist, release)
				Expect(inner(page[0])).To(Equal([]model.Bucket{
					{Key: "gb-al-ar", Count: 3, Offset: 1},
					{Key: "gb-al-help", Count: 2, Offset: 4},
				}))
			})

			It("keeps the first level's whole count on a page that starts inside it", func() {
				page := sections(byArtist(5, 2), albumArtist, release)
				Expect(sectionKeys(page)).To(Equal([]string{"gb-the beatles", "gb-prince"}))
				Expect(page[0]).To(And(HaveField("Count", int64(5)), HaveField("Offset", int64(1))))
				Expect(inner(page[0])).To(Equal([]model.Bucket{{Key: "gb-al-help", Count: 2, Offset: 4}}))
				Expect(page[1].Offset).To(Equal(int64(6)))
				Expect(inner(page[1])).To(Equal([]model.Bucket{{Key: "", Count: 2, Offset: 6}}))
			})

			It("counts a second-level value apart under each first-level value", func() {
				mf, err := repo.Get(ctx, "gb-dancing")
				Expect(err).ToNot(HaveOccurred())
				mf.Participants[model.RoleAlbumArtist] = model.ParticipantList{participant("gb-abba", ""), participant("gb-queen", "")}
				Expect(repo.Put(ctx, mf)).To(Succeed())

				page := sections(byArtist(0, 0), albumArtist, release)
				queen := page[len(page)-1]
				Expect(queen).To(And(HaveField("Key", "gb-queen"), HaveField("Count", int64(2))))
				Expect(inner(page[0])).To(Equal([]model.Bucket{{Key: "gb-al-gh2", Count: 1, Offset: 0}}))
				Expect(inner(queen)).To(Equal([]model.Bucket{
					{Key: "gb-al-gh1", Count: 1, Offset: 8},
					{Key: "gb-al-gh2", Count: 1, Offset: 9},
				}))
			})
		})

		It("rejects anything but one or two levels", func() {
			_, err := repo.SectionsByCriteria(ctx, releasePage(0, 3), nil)
			Expect(err).To(HaveOccurred())
		})
	})

	Describe("expanded by composer", func() {
		composer := model.BucketField{Field: "composer_id", Granularity: model.GranularityValue}
		expanded := func(sort string, offset, limit int) criteria.Criteria {
			c := list(sort)
			c.Expand, c.Offset, c.Limit = "composer_id", offset, limit
			return c
		}
		titles := func(c criteria.Criteria) []string {
			GinkgoHelper()
			mfs, err := repo.GetAllByCriteria(ctx, c)
			Expect(err).ToNot(HaveOccurred())
			res := make([]string, len(mfs))
			for i := range mfs {
				res[i] = mfs[i].Title
			}
			return res
		}

		It("returns a track once per composer", func() {
			Expect(titles(expanded("composer_id,title", 0, 0))).To(Equal([]string{"1999", "Because", "Bohemian Rhapsody",
				"Come Together", "Dancing Queen", "Help!", "Ølsen", "Something", "Yesterday", "Yesterday"}))
			Expect(repo.CountByCriteria(ctx, expanded("title", 0, 0))).To(Equal(int64(10)))
			Expect(titles(expanded("title", 6, 3))).To(Equal([]string{"Ølsen", "Something", "Yesterday"}))
		})

		It("returns a whole expanded list in list order, whatever order its rows and ids are in", func() {
			var stored, want []string
			for i := 1; i <= 40; i++ {
				mf := track(fmt.Sprintf("order-%02d", i), fmt.Sprintf("Order %02d", 41-i), "gb-al-order", "Order", "abba", 1980, feb)
				Expect(repo.Put(ctx, &mf)).To(Succeed())
				ids, stored = append(ids, mf.ID), append(stored, mf.ID)
				want = append([]string{mf.Title}, want...)
			}
			c := criteria.Criteria{Expression: criteria.Is{"id": stored}, Sort: "title", Expand: "composer_id"}
			Expect(titles(c)).To(Equal(want))
		})

		It("orders the composers by the sort's direction, with tracks without one last", func() {
			Expect(titles(expanded("-composer_id,title", 0, 4))).To(Equal([]string{"Yesterday", "Yesterday", "Something", "1999"}))
		})

		It("gives expanded sections row counts and offsets", func() {
			all, err := repo.SectionsByCriteria(ctx, expanded("title", 0, 0), []model.BucketField{composer})
			Expect(err).ToNot(HaveOccurred())
			Expect(all).To(HaveLen(4))
			Expect(all[0]).To(And(HaveField("Key", ""), HaveField("Null", true), HaveField("Count", int64(7))))
			Expect(all[1:]).To(Equal([]model.Section{
				{Key: "gb-c-george", Name: "George Harrison", Count: 1, Offset: 7},
				{Key: "gb-c-john", Name: "John Lennon", Count: 1, Offset: 8},
				{Key: "gb-c-paul", Name: "Paul McCartney", Count: 1, Offset: 9},
			}))
			page, err := repo.SectionsByCriteria(ctx, expanded("title", 8, 2), []model.BucketField{composer})
			Expect(err).ToNot(HaveOccurred())
			Expect(page).To(Equal(all[2:]))
		})

		It("keeps same-name composers apart", func() {
			other := model.Artist{ID: "gb-c-john2", Name: "John Lennon", OrderArtistName: "john lennon"}
			Expect(newSQLStore(testDB()).Artist().Put(ctx, &other)).To(Succeed())
			DeferCleanup(func() { _, _ = sqlb.Delete("artist").Where(sqlb.Eq{"id": other.ID}).Exec(ctx, testDB()) })
			mfs, err := repo.GetAll(ctx, model.QueryOptions{Filters: sqlb.Eq{"media_file.id": []string{"gb-because", "gb-help", "gb-come-together"}}})
			Expect(err).ToNot(HaveOccurred())
			for i := range mfs {
				id := gg.If(mfs[i].ID == "gb-come-together", "gb-c-john", other.ID)
				mfs[i].Participants[model.RoleComposer] = model.ParticipantList{participant(id, "")}
				Expect(repo.Put(ctx, &mfs[i])).To(Succeed())
			}

			Expect(titles(expanded("composer_id,title", 4, 6))).To(Equal([]string{"Something", "Come Together", "Yesterday",
				"Because", "Help!", "Yesterday"}))
		})

		It("returns a release once per release artist", func() {
			alr := newSQLStore(testDB()).Album()
			duet := model.Album{ID: "gb-al-duet", Name: "Duet", LibraryID: 1, Participants: model.Participants{
				model.RoleAlbumArtist: {participant("gb-queen", ""), participant("gb-abba", "")}}}
			solo := model.Album{ID: "gb-al-solo", Name: "Solo", LibraryID: 1}
			Expect(alr.Put(ctx, &duet)).To(Succeed())
			Expect(alr.Put(ctx, &solo)).To(Succeed())
			DeferCleanup(func() {
				_, _ = sqlb.Delete("album").Where(sqlb.Eq{"id": []string{duet.ID, solo.ID}}).Exec(ctx, testDB())
			})
			albums, err := alr.GetAllByCriteria(ctx, criteria.Criteria{Expression: criteria.Is{"id": []string{duet.ID, solo.ID}},
				Sort: "-albumartist_id", Expand: "albumartist_id"})
			Expect(err).ToNot(HaveOccurred())
			Expect(albums).To(HaveExactElements(HaveField("ID", duet.ID), HaveField("ID", duet.ID), HaveField("ID", solo.ID)))
		})

		It("maps the expanded list in list order", func() {
			page := buckets(expanded("title", 0, 0), model.BucketRequest{Field: composer})
			Expect(keys(page)).To(Equal([]string{"", "gb-c-george", "gb-c-john", "gb-c-paul"}))
			Expect(offsets(page)).To(Equal([]int64{0, 7, 8, 9}))
		})

		It("counts distinct tracks in facets", func() {
			page, err := repo.BucketsByCriteria(ctx, expanded("-composer_id,title", 0, 0),
				model.BucketRequest{Field: model.BucketField{Field: "album_id"}, Order: model.BucketOrderCountDesc})
			Expect(err).ToNot(HaveOccurred())
			Expect(page.Buckets[1]).To(And(HaveField("Key", "gb-al-help"), HaveField("Count", int64(2))))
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

	Describe("stats", func() {
		fields := []model.StatField{{Field: "duration"}, {Field: "year", NullValues: []any{0}}}

		It("sums, and takes min and max without null values", func() {
			stats, err := repo.StatsByCriteria(ctx, list("title"), fields)
			Expect(err).ToNot(HaveOccurred())
			Expect(stats).To(Equal(map[string]model.FieldStats{
				"duration": {Sum: 1894.5, Min: float64(60), Max: 379.5},
				"year":     {Sum: 13788, Min: int64(1965), Max: int64(1976)},
			}))
		})

		It("ignores Expand", func() {
			plain, err := repo.StatsByCriteria(ctx, list("title"), fields)
			Expect(err).ToNot(HaveOccurred())
			c := list("title")
			c.Expand = "composer_id"
			expanded, err := repo.StatsByCriteria(ctx, c, fields)
			Expect(err).ToNot(HaveOccurred())
			Expect(expanded).To(Equal(plain))
		})

		It("leaves out min and max when every value is null", func() {
			stats, err := repo.StatsByCriteria(ctx, criteria.Criteria{Expression: criteria.Is{"id": "gb-1999"}}, fields)
			Expect(err).ToNot(HaveOccurred())
			Expect(stats["duration"]).To(Equal(model.FieldStats{Sum: 379.5, Min: 379.5, Max: 379.5}))
			Expect(stats["year"]).To(Equal(model.FieldStats{}))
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
