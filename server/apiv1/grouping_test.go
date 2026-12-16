package apiv1

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/persistence/persistencetest"
	"github.com/navidrome/navidrome/utils/gg"
	"github.com/navidrome/navidrome/utils/slice"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func groupingTrack(id, title, albumID, album string, year, disc, number int) model.MediaFile {
	return model.MediaFile{
		ID: id, Title: title, OrderTitle: strings.ToLower(title), AlbumID: albumID, Album: album, OrderAlbumName: strings.ToLower(album),
		Year: year, DiscNumber: disc, TrackNumber: number, CreatedAt: time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC),
	}
}

// putGroupingLibrary stores the grouping specs' two libraries, their releases and 8 tracks, which it returns.
func putGroupingLibrary(ctx context.Context) []model.MediaFile {
	GinkgoHelper()
	persistencetest.SetLibraries(ctx, realDS, GinkgoT().TempDir(), GinkgoT().TempDir())
	persistencetest.PutAlbums(ctx, realDS,
		model.Album{ID: "al-ar", Name: "Abbey Road", MaxYear: 1969},
		model.Album{ID: "al-help", Name: "Help!", MaxYear: 1965},
		model.Album{ID: "al-gh1", Name: "Greatest Hits", MaxYear: 1975},
		model.Album{ID: "al-gh2", Name: "Greatest Hits", MaxYear: 1976, LibraryID: 2},
		model.Album{ID: "al-unknown", Name: consts.UnknownAlbum},
	)
	track := groupingTrack
	tracks := []model.MediaFile{
		track("because", "Because", "al-ar", "Abbey Road", 1969, 1, 1),
		track("come-together", "Come Together", "al-ar", "Abbey Road", 1969, 1, 2),
		track("something", "Something", "al-ar", "Abbey Road", 1969, 1, 3),
		track("help", "Help!", "al-help", "Help!", 1965, 1, 1),
		track("yesterday", "Yesterday", "al-help", "Help!", 1965, 1, 2),
		track("bohemian", "Bohemian Rhapsody", "al-gh1", "Greatest Hits", 1975, 1, 1),
		track("dancing", "Dancing Queen", "al-gh2", "Greatest Hits", 1976, 1, 1),
		track("1999", "1999", "al-unknown", consts.UnknownAlbum, 0, 1, 1),
	}
	feb := time.Date(2026, 2, 3, 10, 0, 0, 0, time.UTC)
	tracks[0].ExplicitStatus, tracks[3].ExplicitStatus = "e", "c"
	tracks[0].ReleaseDate, tracks[3].ReleaseDate, tracks[5].ReleaseDate = "1969-09-26", "1965-08-06", "1975"
	tracks[5].CreatedAt, tracks[6].CreatedAt = feb, feb
	for i, d := range []float32{165.3, 259.9, 182.4, 138.5, 125, 354, 230.5, 379.5} {
		tracks[i].Duration = d
	}
	tracks[6].LibraryID = 2
	for _, i := range []int{0, 1, 2, 3, 5} {
		tracks[i].Tags = model.Tags{"genre": {"Rock"}}
	}
	tracks[3].Tags["genre"] = append(tracks[3].Tags["genre"], "Pop")
	tracks[4].Tags, tracks[6].Tags = model.Tags{"genre": {"Pop"}}, model.Tags{"genre": {"Pop"}}
	artists := map[string]string{"al-ar": "The Beatles", "al-help": "The Beatles", "al-gh1": "Queen", "al-gh2": "ABBA"}
	for i := range tracks {
		tracks[i].Artist = artists[tracks[i].AlbumID]
		tracks[i].OrderArtistName = strings.ToLower(tracks[i].Artist)
	}
	persistencetest.PutMediaFiles(ctx, realDS, tracks...)
	return tracks
}

var _ = Describe("GET /tracks grouping", func() {
	var ctx context.Context
	var api testClient
	var grant string
	var tracks []model.MediaFile
	track := groupingTrack

	list := func(query string) TrackList {
		GinkgoHelper()
		w := api.call(http.MethodGet, "/api/v1/tracks?"+query, grant, nil)
		Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
		var page TrackList
		decodeJSON(w, &page)
		return page
	}
	titles := func(page TrackList) []string {
		return slice.Map(page.Items, func(t Track) string { return t.Title })
	}
	sections := func(query string) []Section {
		GinkgoHelper()
		page := list(query)
		Expect(page.Sections).ToNot(BeNil())
		return *page.Sections
	}

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		api = testClient{ctx: ctx, router: New(realDS)}
		grant = api.setup().Secret
		tracks = putGroupingLibrary(ctx)
	})

	It("jumps to each letter's offset on a plain list request", func() {
		index := list("index=title:letter&sort=title&limit=0").Index
		Expect(index).ToNot(BeNil())
		Expect(index.Field).To(Equal("title"))
		Expect(index.Granularity).To(Equal(GranularityLetter))
		Expect(index.HasMore).To(BeFalse())
		keys := slice.Map(index.Buckets, func(b Bucket) string { return b.Key })
		Expect(keys).To(Equal([]string{"#", "B", "C", "D", "H", "S", "Y"}))
		next := 0
		for _, b := range index.Buckets {
			Expect(b.Filter).To(BeNil())
			Expect(b.Offset).To(HaveValue(Equal(next)), "bucket %s", b.Key)
			next += b.Count
			page := list(fmt.Sprintf("sort=title&offset=%d&limit=%d", *b.Offset, b.Count))
			for _, title := range titles(page) {
				letter := strings.ToUpper(title[:1])
				if !unicode.IsLetter(rune(title[0])) {
					letter = "#"
				}
				Expect(letter).To(Equal(b.Key), "%q in bucket %s", title, b.Key)
			}
		}
		Expect(next).To(Equal(8))
	})

	It("returns the album view's sections, newest release first", func() {
		page := list("sections=release&sort=-release.year,discNumber,trackNumber&limit=3&offset=1")
		Expect(titles(page)).To(Equal([]string{"Bohemian Rhapsody", "Because", "Come Together"}))
		Expect(page.Sections).To(HaveValue(Equal([]Section{
			{Key: "al-gh1", Label: new("Greatest Hits"), Ref: &EntityRef{Id: "al-gh1", Name: "Greatest Hits"}, Count: 1,
				Offset: new(1), Filter: new("release.id:al-gh1")},
			{Key: "al-ar", Label: new("Abbey Road"), Ref: &EntityRef{Id: "al-ar", Name: "Abbey Road"}, Count: 3,
				Offset: new(2), Filter: new("release.id:al-ar")},
		})))
	})

	It("keeps two same-name releases as two sections", func() {
		hits := slice.Filter(sections("sections=release&sort=release.name"), func(s Section) bool {
			return s.Ref != nil && s.Ref.Name == "Greatest Hits"
		})
		Expect(slice.Map(hits, func(s Section) string { return s.Key })).To(Equal([]string{"al-gh1", "al-gh2"}))
		Expect(slice.Map(hits, func(s Section) int { return s.Count })).To(Equal([]int{1, 1}))
	})

	It("puts the unknown album in a null section", func() {
		page := list("sections=release&sort=release.name")
		i := slices.Index(titles(page), "1999")
		unknown := slice.Filter(*page.Sections, func(s Section) bool { return *s.Offset <= i && i < *s.Offset+s.Count })
		Expect(unknown).To(HaveLen(1))
		Expect(unknown[0].Label).To(BeNil())
		Expect(unknown[0].Filter).To(BeNil())
		Expect(unknown[0].Ref).To(BeNil())
	})

	Describe("tracks without a release", func() {
		noRelease := func(s Section) bool { return s.Label == nil }

		BeforeEach(func() {
			// Two [Unknown Album] rows whose year and added time sort them apart from each other.
			persistencetest.PutAlbums(ctx, realDS,
				model.Album{ID: "al-unknown", Name: consts.UnknownAlbum, CreatedAt: time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)},
				model.Album{ID: "al-unknown2", Name: consts.UnknownAlbum, MaxYear: 1970, CreatedAt: time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)})
			persistencetest.PutMediaFiles(ctx, realDS, track("untitled", "Untitled", "al-unknown2", consts.UnknownAlbum, 1970, 1, 1))
		})

		DescribeTable("puts them in one null section, where the sort puts nulls", func(sort string, last bool) {
			all := sections("sections=release&sort=" + sort)
			Expect(all).To(HaveLen(5))
			Expect(slice.Filter(all, noRelease)).To(HaveExactElements(And(HaveField("Count", 2), HaveField("Filter", BeNil()))))
			Expect(noRelease(all[gg.If(last, len(all)-1, 0)])).To(BeTrue())
		},
			Entry("newest release first", "-release.year,trackNumber", true),
			Entry("oldest release first", "release.year,trackNumber", false),
			Entry("first added release first", "release.addedAt", false),
			Entry("last added release first", "-release.addedAt", true),
			Entry("by release name", "release.name", false),
		)

		It("maps them as one null bucket, which facets leave out", func() {
			page := list("index=release&sort=-release.year&facets=release&limit=0")
			Expect(page.Index).ToNot(BeNil())
			Expect(page.Index.Buckets).To(HaveLen(5))
			Expect(slice.Filter(page.Index.Buckets, func(b Bucket) bool { return b.Label == nil })).
				To(HaveExactElements(HaveField("Count", 2)))
			Expect((*page.Facets)["release"].TotalValues).To(Equal(4))
		})
	})

	It("orders library sections by library", func() {
		page := list("sections=library&sort=title")
		Expect(titles(page)).To(Equal([]string{"1999", "Because", "Bohemian Rhapsody", "Come Together", "Help!",
			"Something", "Yesterday", "Dancing Queen"}))
		Expect(slice.Map(*page.Sections, func(s Section) string { return s.Key })).To(Equal([]string{"1", "2"}))
		Expect((*page.Sections)[1]).To(And(HaveField("Count", 1), HaveField("Offset", HaveValue(Equal(7))),
			HaveField("Ref", &EntityRef{Id: "2", Name: "Library 2"}), HaveField("Filter", HaveValue(Equal("library.id:2")))))
	})

	It("puts a scalar section field first when the sort does not name it", func() {
		page := list("sections=year:decade&sort=title")
		Expect(titles(page)).To(Equal([]string{"1999", "Help!", "Yesterday", "Because", "Come Together", "Something",
			"Bohemian Rhapsody", "Dancing Queen"}))
		Expect(slice.Map(*page.Sections, func(s Section) *string { return s.Label })).To(Equal([]*string{nil, new("1960s"), new("1970s")}))
		Expect(slice.Map(*page.Sections, func(s Section) any { return s.Value })).To(Equal([]any{nil, 1960.0, 1970.0}))
		Expect(slice.Map(*page.Sections, func(s Section) *string { return s.Filter })).To(Equal([]*string{
			nil, new("year:between:1960,1969"), new("year:between:1970,1979")}))
	})

	It("sends explicit status buckets as the API values", func() {
		all := sections("sections=explicitStatus")
		Expect(all).To(HaveLen(3))
		Expect(all[0].Label).To(BeNil())
		Expect(all[1:]).To(Equal([]Section{
			{Key: "clean", Label: new("clean"), Value: "clean", Count: 1, Offset: new(6), Filter: new("explicitStatus:eq:clean")},
			{Key: "explicit", Label: new("explicit"), Value: "explicit", Count: 1, Offset: new(7), Filter: new("explicitStatus:eq:explicit")},
		}))
	})

	It("filters partial date periods from the year to the last day", func() {
		filters := slice.Map(sections("sections=dates.releaseDate:decade"), func(s Section) *string { return s.Filter })
		Expect(filters).To(Equal([]*string{nil, new("dates.releaseDate:between:1960,1969-12-31"),
			new("dates.releaseDate:between:1970,1979-12-31")}))
	})

	It("sends no filter for a text bucket spelled more than one way", func() {
		persistencetest.PutMediaFiles(ctx, realDS, track("help-loud", "HELP!", "al-help", "Help!", 1965, 1, 3))
		help := slice.Filter(sections("sections=title"), func(s Section) bool { return s.Key == "help!" })
		Expect(help).To(HaveLen(1))
		Expect(help[0].Count).To(Equal(2))
		Expect(help[0].Filter).To(BeNil())
	})

	It("sends the unknown artist placeholder as a null section", func() {
		unknown := track("unknown-artist", "Anonymous", "al-ar", "Abbey Road", 1969, 2, 1)
		unknown.Artist, unknown.OrderArtistName = consts.UnknownArtist, "[unknown artist]"
		persistencetest.PutMediaFiles(ctx, realDS, unknown)
		all := sections("sections=displayArtist")
		Expect(slice.Map(all, func(s Section) *string { return s.Label })).To(ConsistOf(
			BeNil(), BeNil(), HaveValue(Equal("ABBA")), HaveValue(Equal("Queen")), HaveValue(Equal("The Beatles"))))
		Expect(slice.Filter(all, func(s Section) bool { return s.Label == nil })).To(HaveEach(HaveField("Count", 1)))
	})

	It("sends no filter for a field the list cannot filter by", func() {
		all := sections("sections=displayArtist")
		Expect(slice.Filter(all, func(s Section) bool { return s.Label != nil })).To(HaveLen(3))
		Expect(all).To(HaveEach(HaveField("Filter", BeNil())))
	})

	DescribeTable("filters to a bucket with its filter", func(field string, filtered int) {
		n := 0
		for _, s := range sections("sections=" + field) {
			if s.Filter == nil {
				continue
			}
			n++
			total := list("total=true&filter=" + url.QueryEscape(*s.Filter)).Total
			Expect(total).To(HaveValue(Equal(s.Count)), "filter %s", *s.Filter)
		}
		Expect(n).To(Equal(filtered))
	},
		Entry("year", "year", 4),
		Entry("titles", "title", 8),
		Entry("explicit statuses", "explicitStatus", 2),
		Entry("libraries", "library", 2),
		Entry("display artists, which the list cannot filter by", "displayArtist", 0),
		Entry("decades of a year", "year:decade", 2),
		Entry("releases", "release", 4),
		Entry("decades of a partial date", "dates.releaseDate:decade", 2),
		Entry("years of a partial date", "dates.releaseDate:year", 3),
		Entry("years of a timestamp", "addedAt:year", 1),
		Entry("months of a timestamp", "addedAt:month", 2),
		Entry("days of a timestamp", "addedAt:day", 2),
	)

	It("returns empty sections past the end", func() {
		Expect(list("sections=release&offset=50").Sections).To(HaveValue(BeEmpty()))
	})

	It("returns only blocks with limit=0", func() {
		page := list("limit=0&index=title:letter")
		Expect(page.Items).To(BeEmpty())
		Expect(page.Limit).To(Equal(0))
		Expect(page.Total).To(HaveValue(Equal(8)))
		Expect(page.Index.Buckets).To(HaveLen(7))
		Expect(list("limit=0&sections=release").Sections).To(HaveValue(BeEmpty()))
		Expect(list("limit=0&total=false").Total).To(BeNil())
	})

	It("caps the index at 500 buckets", func() {
		many := make([]model.MediaFile, 500)
		for i := range many {
			many[i] = track(fmt.Sprintf("many-%03d", i), fmt.Sprintf("Many %03d", i), "al-ar", "Abbey Road", 1969, 2, i)
		}
		persistencetest.PutMediaFiles(ctx, realDS, many...)
		index := list("index=title&limit=0").Index
		Expect(index.Buckets).To(HaveLen(500))
		Expect(index.HasMore).To(BeTrue())
	})

	Describe("expanded sections", func() {
		label := func(s Section) string { return gg.V(s.Label) }

		BeforeEach(func() {
			persistencetest.PutArtists(ctx, realDS, 1,
				model.Artist{ID: "george", Name: "George Harrison", OrderArtistName: "george harrison"},
				model.Artist{ID: "john", Name: "John Lennon", OrderArtistName: "john lennon"},
				model.Artist{ID: "paul", Name: "Paul McCartney", OrderArtistName: "paul mccartney"})
			something, yesterday := tracks[2], tracks[4]
			something.Participants = model.Participants{model.RoleComposer: {{ID: "george"}}}
			yesterday.Participants = model.Participants{model.RoleComposer: {{ID: "john"}, {ID: "paul"}}}
			persistencetest.PutMediaFiles(ctx, realDS, something, yesterday)
		})

		It("shows a song with two composers under both", func() {
			page := list("sections=participants.composer&sort=title")
			Expect(page.ExpandedBy).To(HaveValue(Equal("participants.composer")))
			Expect(titles(page)).To(Equal([]string{"1999", "Because", "Bohemian Rhapsody", "Come Together", "Dancing Queen",
				"Help!", "Something", "Yesterday", "Yesterday"}))
			Expect(page.Total).To(HaveValue(Equal(9)))
			Expect(slice.Map(*page.Sections, label)).To(Equal([]string{"", "George Harrison", "John Lennon", "Paul McCartney"}))
			Expect(slice.Map(*page.Sections, func(s Section) int { return s.Count })).To(Equal([]int{6, 1, 1, 1}))
			Expect(slice.Map(*page.Sections, func(s Section) int { return *s.Offset })).To(Equal([]int{0, 6, 7, 8}))
			Expect(list("sort=title").ExpandedBy).To(BeNil())
		})

		It("sets the expanded sections' direction with a leading name key", func() {
			all := sections("sections=participants.composer&sort=-participants.composer.name,title")
			Expect(slice.Map(all, label)).To(Equal([]string{"Paul McCartney", "John Lennon", "George Harrison", ""}))
		})

		It("counts distinct tracks in facets of an expanded list", func() {
			releases := list("sections=participants.composer&facets=release").Facets
			help := slice.Filter((*releases)["release"].Buckets, func(b Bucket) bool { return b.Key == "al-help" })
			Expect(help).To(ConsistOf(HaveField("Count", 2)))
		})

		It("puts a track whose only release artist is unknown in the null section", func() {
			persistencetest.PutArtists(ctx, realDS, 1, model.Artist{ID: consts.UnknownArtistID, Name: consts.UnknownArtist})
			persistencetest.PutArtists(ctx, realDS, 1, model.Artist{ID: "queen", Name: "Queen", OrderArtistName: "queen"})
			because, bohemian := tracks[0], tracks[5]
			because.Participants = model.Participants{model.RoleAlbumArtist: {{ID: consts.UnknownArtistID}}}
			bohemian.Participants = model.Participants{model.RoleAlbumArtist: {{ID: "queen"}}}
			persistencetest.PutMediaFiles(ctx, realDS, because, bohemian)
			all := sections("sections=releaseArtists")
			Expect(slice.Map(all, label)).To(Equal([]string{"", "Queen"}))
			Expect(all[0]).To(And(HaveField("Count", 7), HaveField("Ref", BeNil())))
		})
	})

	Describe("two-level sections", func() {
		label := func(b Bucket) string { return gg.V(b.Label) }
		const artistBrowser = "sections=releaseArtists,release&sort=releaseArtists.name,release.year"

		BeforeEach(func() {
			persistencetest.PutArtists(ctx, realDS, 1,
				model.Artist{ID: "abba", Name: "ABBA", OrderArtistName: "abba"},
				model.Artist{ID: "beatles", Name: "The Beatles", OrderArtistName: "beatles"},
				model.Artist{ID: "queen", Name: "Queen", OrderArtistName: "queen"})
			byRelease := map[string]string{"al-ar": "beatles", "al-help": "beatles", "al-gh1": "queen", "al-gh2": "abba"}
			var credited []model.MediaFile
			for _, t := range tracks {
				if id, ok := byRelease[t.AlbumID]; ok {
					t.Participants = model.Participants{model.RoleAlbumArtist: {{ID: id}}}
					credited = append(credited, t)
				}
			}
			persistencetest.PutMediaFiles(ctx, realDS, credited...)
		})

		It("returns the artist browser's two levels", func() {
			page := list(artistBrowser)
			Expect(page.ExpandedBy).To(HaveValue(Equal("releaseArtists")))
			all := *page.Sections
			Expect(slice.Map(all, func(s Section) string { return gg.V(s.Label) })).To(Equal([]string{"", "ABBA", "The Beatles", "Queen"}))
			Expect(slice.Map(all, func(s Section) int { return *s.Offset })).To(Equal([]int{0, 1, 2, 7}))
			beatles := gg.V(all[2].Sections)
			Expect(slice.Map(beatles, label)).To(Equal([]string{"Help!", "Abbey Road"}))
			Expect(beatles).To(HaveExactElements(
				And(HaveField("Count", 2), HaveField("Offset", HaveValue(Equal(2))), HaveField("Filter", HaveValue(Equal("release.id:al-help")))),
				And(HaveField("Count", 3), HaveField("Offset", HaveValue(Equal(4))))))
			Expect(gg.V(all[0].Sections)).To(HaveExactElements(And(HaveField("Label", BeNil()), HaveField("Offset", HaveValue(Equal(0))))))
		})

		It("keeps the first level's whole count on a page that starts inside it", func() {
			page := list(artistBrowser + "&offset=3&limit=2")
			Expect(page.Items).To(HaveLen(2))
			Expect(*page.Sections).To(HaveExactElements(And(HaveField("Label", HaveValue(Equal("The Beatles"))),
				HaveField("Count", 5), HaveField("Offset", HaveValue(Equal(2))))))
			inner := gg.V((*page.Sections)[0].Sections)
			Expect(slice.Map(inner, label)).To(Equal([]string{"Help!", "Abbey Road"}))
			Expect(slice.Map(inner, func(b Bucket) int { return b.Count })).To(Equal([]int{2, 3}))
			Expect(slice.Map(inner, func(b Bucket) int { return *b.Offset })).To(Equal([]int{2, 4}))
		})

		It("leads the first level with every sort key through its ref", func() {
			all := sections("sections=release,discNumber&sort=-release.year,release.name,discNumber,trackNumber")
			Expect(slice.Map(all, func(s Section) string { return s.Key })).To(Equal([]string{"al-gh2", "al-gh1", "al-ar", "al-help", ""}))
			Expect(all[2].Sections).To(HaveValue(HaveExactElements(And(HaveField("Key", "1"), HaveField("Count", 3),
				HaveField("Offset", HaveValue(Equal(2)))))))
		})

		It("lets the second level expand the list", func() {
			page := list("sections=release,releaseArtists&sort=release.name")
			Expect(page.ExpandedBy).To(HaveValue(Equal("releaseArtists")))
			ar := slice.Filter(*page.Sections, func(s Section) bool { return s.Key == "al-ar" })
			Expect(ar).To(HaveExactElements(HaveField("Sections", HaveValue(HaveExactElements(
				And(HaveField("Label", HaveValue(Equal("The Beatles"))), HaveField("Count", 3)))))))
		})
	})

	Describe("facets", func() {
		rock, pop := model.NewTag("genre", "Rock").ID, model.NewTag("genre", "Pop").ID
		facet := func(query, field string) Facet {
			GinkgoHelper()
			facets := list(query).Facets
			Expect(facets).ToNot(BeNil())
			Expect(*facets).To(HaveKey(field))
			return (*facets)[field]
		}
		counts := func(f Facet) map[string]int {
			res := map[string]int{}
			for _, b := range f.Buckets {
				res[*b.Label] = b.Count
			}
			return res
		}
		selected := func(f Facet) []bool {
			return slice.Map(f.Buckets, func(b Bucket) bool { return *b.Selected })
		}

		It("returns top genres with counts and filters", func() {
			genres := facet("facets=genres&limit=0", "genres")
			Expect(genres.Buckets[0]).To(Equal(Bucket{Key: rock, Label: new("Rock"), Ref: &EntityRef{Id: rock, Name: "Rock"},
				Count: 5, Filter: new("genres.id:" + rock), Selected: new(false)}))
			Expect(genres.TotalValues).To(Equal(2))
			Expect(genres.HasMore).To(BeFalse())
		})

		It("counts each facet without its own filters", func() {
			page := list("filter=genres.name:Rock&facets=genres,year:decade")
			genres, decades := (*page.Facets)["genres"], (*page.Facets)["year:decade"]
			Expect(counts(genres)).To(Equal(map[string]int{"Rock": 5, "Pop": 3}))
			Expect(selected(genres)).To(Equal([]bool{true, false}))
			Expect(counts(decades)).To(Equal(map[string]int{"1960s": 4, "1970s": 1}))
		})

		It("counts within the filtered list in conjunctive mode", func() {
			genres := facet("filter=genres.name:Rock&facets=genres&facetMode=conjunctive", "genres")
			Expect(counts(genres)).To(Equal(map[string]int{"Rock": 5, "Pop": 1}))
		})

		It("returns a selected value outside the top N", func() {
			genres := facet("facetLimit=1&filter=genres.id:"+pop+"&facets=genres", "genres")
			Expect(slice.Map(genres.Buckets, func(b Bucket) string { return b.Key })).To(Equal([]string{rock, pop}))
			Expect(slice.Map(genres.Buckets, func(b Bucket) int { return b.Count })).To(Equal([]int{5, 3}))
			Expect(selected(genres)).To(Equal([]bool{false, true}))
			Expect(genres.TotalValues).To(Equal(2))
			Expect(genres.HasMore).To(BeFalse())
		})

		It("returns a selected value no item has, with count 0", func() {
			genres := facet("filter=genres.id:"+pop+"&filter=year:1969&facets=genres", "genres")
			Expect(genres.Buckets).To(Equal([]Bucket{
				{Key: rock, Label: new("Rock"), Ref: &EntityRef{Id: rock, Name: "Rock"}, Count: 3,
					Filter: new("genres.id:" + rock), Selected: new(false)},
				{Key: pop, Label: new("Pop"), Ref: &EntityRef{Id: pop, Name: "Pop"}, Count: 0,
					Filter: new("genres.id:" + pop), Selected: new(true)},
			}))
			Expect(genres.TotalValues).To(Equal(1))
		})

		It("leaves out a selected value no item in the user's libraries has", func() {
			years := facet("filter=year:2099&facets=year&limit=0", "year")
			Expect(years.Buckets).ToNot(BeEmpty())
			Expect(years.Buckets).ToNot(ContainElement(Or(HaveField("Key", "2099"), HaveField("Selected", HaveValue(BeTrue())))))
			Expect(facet("filter=year:1969&facets=year&limit=0", "year").Buckets).To(ContainElement(
				And(HaveField("Key", "1969"), HaveField("Selected", HaveValue(BeTrue())))))
		})

		It("has more when a selected value no item has stands in for a value", func() {
			jazz := model.NewTag("genre", "Jazz").ID
			dancing := track("dancing", "Dancing Queen", "al-gh2", "Greatest Hits", 1976, 1, 1)
			dancing.LibraryID, dancing.Tags = 2, model.Tags{"genre": {"Pop", "Jazz"}}
			persistencetest.PutMediaFiles(ctx, realDS, dancing)
			genres := facet("facetLimit=1&filter=genres.id:"+jazz+"&filter=year:1965&facets=genres", "genres")
			Expect(slice.Map(genres.Buckets, func(b Bucket) string { return b.Key })).To(Equal([]string{pop, jazz}))
			Expect(genres.TotalValues).To(Equal(2))
			Expect(genres.HasMore).To(BeTrue())
		})

		It("returns 10 values by default", func() {
			persistencetest.PutMediaFiles(ctx, realDS, track("x1", "X1", "al-ar", "Abbey Road", 1969, 2, 1),
				track("x2", "X2", "al-ar", "Abbey Road", 1969, 2, 2), track("x3", "X3", "al-ar", "Abbey Road", 1969, 2, 3))
			titles := facet("facets=title", "title")
			Expect(titles.Buckets).To(HaveLen(10))
			Expect(titles.TotalValues).To(Equal(11))
			Expect(titles.HasMore).To(BeTrue())
		})

		It("selects a filtered text value past the top N", func() {
			mp3 := track("mp3", "Mp3", "al-ar", "Abbey Road", 1969, 2, 1)
			mp3.Codec = "mp3"
			mp3b := track("mp3b", "Mp3b", "al-ar", "Abbey Road", 1969, 2, 2)
			mp3b.Codec = "mp3"
			flac := track("flac", "Flac", "al-ar", "Abbey Road", 1969, 2, 3)
			flac.Codec = "flac"
			persistencetest.PutMediaFiles(ctx, realDS, mp3, mp3b, flac)
			codecs := facet("facetLimit=1&filter=audio.codec:FLAC&facets=audio.codec", "audio.codec")
			Expect(slice.Map(codecs.Buckets, func(b Bucket) string { return *b.Label })).To(Equal([]string{"mp3", "flac"}))
			Expect(selected(codecs)).To(Equal([]bool{false, true}))
		})

		It("selects the refs a name filter picks, past the top N", func() {
			releases := facet("facetLimit=1&filter=release.name:greatest%20hits&facets=release", "release")
			Expect(slice.Map(releases.Buckets, func(b Bucket) string { return b.Key })).To(Equal([]string{"al-ar", "al-gh1", "al-gh2"}))
			Expect(selected(releases)).To(Equal([]bool{false, true, true}))
			Expect(releases.HasMore).To(BeTrue())
		})

		It("selects a stored value past the top N", func() {
			statuses := facet("facetLimit=1&filter=explicitStatus:explicit&facets=explicitStatus", "explicitStatus")
			Expect(slice.Map(statuses.Buckets, func(b Bucket) string { return b.Key })).To(Equal([]string{"clean", "explicit"}))
			Expect(selected(statuses)).To(Equal([]bool{false, true}))
		})

		It("returns the period bucket a filter equals past the top N", func() {
			decades := facet("facetLimit=1&filter=year:between:1970,1979&facets=year:decade", "year:decade")
			Expect(slice.Map(decades.Buckets, func(b Bucket) string { return *b.Label })).To(Equal([]string{"1960s", "1970s"}))
			Expect(selected(decades)).To(Equal([]bool{false, true}))

			months := facet("facetLimit=1&filter=addedAt:between:2026-02-01,2026-02-28T23:59:59.999Z&facets=addedAt:month", "addedAt:month")
			Expect(slice.Map(months.Buckets, func(b Bucket) string { return *b.Label })).To(Equal([]string{"2026-01", "2026-02"}))
			Expect(selected(months)).To(Equal([]bool{false, true}))

			wider := facet("filter=year:between:1960,1975&facets=year:decade", "year:decade")
			Expect(selected(wider)).To(Equal([]bool{false, false}))
		})

		It("selects no value a negated filter names", func() {
			statuses := facet("filter=explicitStatus:ne:explicit&facets=explicitStatus", "explicitStatus")
			Expect(statuses.Buckets).To(HaveLen(2))
			Expect(selected(statuses)).To(Equal([]bool{false, false}))
		})

		It("selects the period bucket a filter equals", func() {
			decades := facet("filter=year:between:1960,1969&facets=year:decade", "year:decade")
			Expect(slice.Map(decades.Buckets, func(b Bucket) string { return *b.Label })).To(Equal([]string{"1960s", "1970s"}))
			Expect(selected(decades)).To(Equal([]bool{true, false}))
		})

		It("keeps q and ids in every facet", func() {
			genres := facet("q=yesterday&facets=genres", "genres")
			Expect(counts(genres)).To(Equal(map[string]int{"Pop": 1}))
			Expect(genres.TotalValues).To(Equal(1))
			Expect(counts(facet("ids=because,help&facets=genres", "genres"))).To(Equal(map[string]int{"Rock": 2, "Pop": 1}))
		})

		It("works with a random sort", func() {
			Expect(counts(facet("sort=random&facets=genres", "genres"))).To(Equal(map[string]int{"Rock": 5, "Pop": 3}))
		})

		DescribeTable("rejects bad facets", func(query, field string) {
			expectValidationError(api.call(http.MethodGet, "/api/v1/tracks?"+query, grant, nil), field)
		},
			Entry("more than 10 facets", "facets=year,title,genres,release,library,artists,releaseArtists,explicitStatus,"+
				"addedAt:year,addedAt:month,addedAt:day", "facets"),
			Entry("a field that cannot group", "facets=lyrics", "facets"),
			Entry("no values", "facets=genres&facetLimit=0", "facetLimit"),
			Entry("more than 100 values", "facets=genres&facetLimit=101", "facetLimit"),
			Entry("an unknown mode", "facets=genres&facetMode=x", "facetMode"),
		)
	})

	Describe("stats", func() {
		stats := func(path, grant string) map[string]any {
			GinkgoHelper()
			w := api.call(http.MethodGet, path, grant, nil)
			Expect(w.Code).To(Equal(http.StatusOK), w.Body.String())
			Expect(bodyMap(w)).To(HaveKey("stats"))
			return bodyMap(w)["stats"].(map[string]any)
		}

		It("returns the totals of the filtered list", func() {
			Expect(stats("/api/v1/tracks?stats=duration,year,addedAt&filter=year:1969&limit=0", grant)).To(Equal(map[string]any{
				"duration": map[string]any{"sum": 607.6, "min": 165.3, "max": 259.9},
				"year":     map[string]any{"min": 1969.0, "max": 1969.0},
				"addedAt":  map[string]any{"min": "2026-01-15T10:00:00.000Z", "max": "2026-01-15T10:00:00.000Z"},
			}))
		})

		It("counts each track once in an expanded list", func() {
			persistencetest.PutArtists(ctx, realDS, 1, model.Artist{ID: "john", Name: "John Lennon"},
				model.Artist{ID: "paul", Name: "Paul McCartney"})
			yesterday := tracks[4]
			yesterday.Participants = model.Participants{model.RoleComposer: {{ID: "john"}, {ID: "paul"}}}
			persistencetest.PutMediaFiles(ctx, realDS, yesterday)
			all := stats("/api/v1/tracks?stats=duration&sections=participants.composer&filter=year:1965", grant)
			Expect(all["duration"]).To(HaveKeyWithValue("sum", 263.5))
		})

		It("leaves null values out of min and max", func() {
			Expect(stats("/api/v1/tracks?stats=year", grant)).To(Equal(map[string]any{
				"year": map[string]any{"min": 1965.0, "max": 1976.0}}))
		})

		It("never counts a library the user cannot access", func() {
			user := defaultLibraryUserGrant(ctx, api)
			Expect(stats("/api/v1/tracks?stats=duration", grant)["duration"]).To(HaveKeyWithValue("sum", 1835.1))
			Expect(stats("/api/v1/tracks?stats=duration", user)["duration"]).To(HaveKeyWithValue("sum", 1604.6))
		})

		It("returns stats on releases and artists", func() {
			Expect(stats("/api/v1/releases?stats=year", grant)).To(Equal(map[string]any{
				"year": map[string]any{"min": 1965.0, "max": 1976.0}}))
			persistencetest.PutArtists(ctx, realDS, 1, model.Artist{ID: "queen", Name: "Queen"})
			Expect(stats("/api/v1/artists?stats=addedAt", grant)["addedAt"]).To(HaveKeyWithValue("min", BeAssignableToTypeOf("")))
		})

		DescribeTable("rejects bad stats", func(query string) {
			expectValidationError(api.call(http.MethodGet, "/api/v1/tracks?"+query, grant, nil), "stats")
		},
			Entry("a field without aggregates", "stats=title"),
			Entry("an unknown field", "stats=nope"),
			Entry("more than 10 fields", "stats=duration,year,addedAt,updatedAt,audio.bitRate,file.size,duration,year,addedAt,updatedAt,file.size"),
		)
	})

	DescribeTable("rejects grouping that breaks a rule", func(query, field string) {
		expectValidationError(api.call(http.MethodGet, "/api/v1/tracks?"+query, grant, nil), field)
	},
		Entry("a section field after the first sort key", "sections=year&sort=title,year", "sections"),
		Entry("a field that cannot group", "sections=lyrics", "sections"),
		Entry("a granularity the field lacks", "sections=year:letter", "sections"),
		Entry("an unknown granularity", "sections=year:week", "sections"),
		Entry("a name key after the first sort key on an expanded section", "sections=genres&sort=title,genres.name", "sections"),
		Entry("two multi-valued levels", "sections=genres,releaseArtists", "sections"),
		Entry("another field under a decade", "sections=year:decade,release&sort=-year,title", "sections"),
		Entry("an expanded field under a decade", "sections=year:decade,genres", "sections"),
		Entry("another field under a letter", "sections=title:letter,release&sort=title", "sections"),
		Entry("a second level after another sort key", "sections=release,year&sort=release.name,title,year", "sections"),
		Entry("an index on another field than the first sort key", "index=year&sort=title", "index"),
		Entry("an index on another field than the first section", "index=title:letter&sections=release&sort=title", "index"),
		Entry("an index on a multi-valued field", "index=genres", "index"),
		Entry("an index with a random sort", "index=title:letter&sort=random", "index"),
		Entry("sections with a random sort", "sections=title&sort=random", "sections"),
		Entry("three levels", "sections=year,title,release", "sections"),
	)
})

var _ = Describe("bucketField.owns", func() {
	It("owns the filters on its ref, its members and the paths that name the same values", func() {
		f, err := newTrackFields(loadSpec())
		Expect(err).ToNot(HaveOccurred())
		artists, err := f.parseBucketField("artists", "facets")
		Expect(err).ToNot(HaveOccurred())
		paths := []string{"artists.id", "artists.name", "participants.artist.id", "participants.artist.subRole",
			"releaseArtists.id", "participants.composer.name", "artistsX.id", "release.id"}
		Expect(slices.DeleteFunc(paths, func(p string) bool { return !artists.owns(p) })).To(Equal(
			[]string{"artists.id", "artists.name", "participants.artist.id", "participants.artist.subRole"}))
	})

	It("owns the filters on a tag that holds the same values", func() {
		f, err := newTrackFields(loadSpec())
		Expect(err).ToNot(HaveOccurred())
		genres, err := f.parseBucketField("genres", "facets")
		Expect(err).ToNot(HaveOccurred())
		Expect(genres.owns("tags.genre")).To(BeTrue())
		Expect(genres.owns("tags.genre.id")).To(BeTrue())
		Expect(genres.owns("tags.mood")).To(BeFalse())
	})

	It("owns only its own path on a scalar field", func() {
		f, err := newTrackFields(loadSpec())
		Expect(err).ToNot(HaveOccurred())
		decades, err := f.parseBucketField("year:decade", "facets")
		Expect(err).ToNot(HaveOccurred())
		Expect(decades.owns("year")).To(BeTrue())
		Expect(decades.owns("release.year")).To(BeFalse())
	})
})

var _ = Describe("grouping sort keys", func() {
	It("sorts by a field once when two section levels group it", func() {
		f, err := newTrackFields(loadSpec())
		Expect(err).ToNot(HaveOccurred())
		q, err := f.listQuery(listParams{sections: &[]string{"year:decade", "year"}, sort: new("title")})
		Expect(err).ToNot(HaveOccurred())
		Expect(q.Sort).To(Equal("year,title"))
	})
})
