package matcher

import (
	"github.com/navidrome/navidrome/core/agents"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/persistence"
	"github.com/navidrome/navidrome/persistence/persistencetest"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("similarityRatio", func() {
	DescribeTable("scores string similarity",
		func(a, b string, matcher OmegaMatcher) {
			Expect(similarityRatio(a, b)).To(matcher)
		},
		Entry("identical strings", "hello", "hello", BeNumerically("==", 1.0)),
		Entry("empty first string", "", "test", BeNumerically("==", 0.0)),
		Entry("empty second string", "test", "", BeNumerically("==", 0.0)),
		Entry("remastered suffix", "paranoid android", "paranoid android remastered", BeNumerically(">=", 0.85)),
		Entry("(Live) suffix", "bohemian rhapsody", "bohemian rhapsody live", BeNumerically(">=", 0.90)),
		Entry("common prefix", "yesterday", "yesterday once more", BeNumerically(">=", 0.85)),
		Entry("same suffix, different title", "postman (live)", "taxman (live)", BeNumerically("<", 0.85)),
		Entry("punctuation differences", "dont stop believin", "don't stop believin'", BeNumerically(">=", 0.85)),
		Entry("completely different strings", "abc", "xyz", BeNumerically("<", 0.5)),
		Entry("transposed letters", "martha", "marhta", BeNumerically("~", 0.961, 0.001)),
		Entry("extra letters", "dixon", "dicksonx", BeNumerically("~", 0.813, 0.001)),
		Entry("dropped letters", "dwayne", "duane", BeNumerically("~", 0.840, 0.001)),
		Entry("(Live) suffix on a short multi-byte title", "夜曲", "夜曲 (live)", BeNumerically(">=", 0.85)),
		Entry("remastered suffix on a short multi-byte title", "さくら", "さくら (remastered)", BeNumerically(">=", 0.85)),
		Entry("different hiragana titles", "ひかり", "ひまわり", BeNumerically("<", 0.85)),
		Entry("different Cyrillic titles", "мама", "зима", BeNumerically("<", 0.85)),
		Entry("multi-byte titles with no letter in common", "さくら", "ひかり", BeNumerically("==", 0.0)),
	)

	It("is symmetric", func() {
		Expect(similarityRatio("hello world", "hello")).To(Equal(similarityRatio("hello", "hello world")))
	})
})

var _ = Describe("matcher internals", func() {
	It("computeSpecificityLevel uses the credited artists' MBIDs for artist-MBID levels", func() {
		q := songQuery{
			title:     "song",
			artists:   []queryArtist{{mbid: "artist-mbid-1"}},
			albumMBID: "album-mbid-1",
		}
		mf := model.MediaFile{Title: "Song", MbzAlbumID: "album-mbid-1", // note: mf.MbzArtistID intentionally empty
			Participants: artistParticipants(model.Artist{ID: "ar-1"})}
		owned := ownedArtists{ids: map[string]struct{}{"ar-1": {}}, mbids: map[string]string{"ar-1": "artist-mbid-1"}}
		Expect(computeSpecificityLevel(q, newSanitizedTrack(&mf), owned, 0.85)).To(Equal(5))
	})

	It("computeSpecificityLevel maximizes the level over all query artists", func() {
		// First artist does not match; second matches by name with a matching album → level 3.
		q := songQuery{
			title: "song",
			album: "violator",
			artists: []queryArtist{
				{name: "no match"},
				{name: "depeche mode"},
			},
		}
		mf := model.MediaFile{Title: "Song", Artist: "Depeche Mode", Album: "Violator"}
		Expect(computeSpecificityLevel(q, newSanitizedTrack(&mf), ownedArtists{}, 0.85)).To(Equal(3))
	})

	It("scores MBID specificity for any credited artist, not just the last", func() {
		q := songQuery{
			title: "song",
			artists: []queryArtist{
				{name: "drake", mbid: "mbz-drake"},
				{name: "future", mbid: "mbz-future"},
			},
			album: "wrong album", // force album mismatch so only MBID-level (2) is reachable, not 3+
		}
		// Track credits BOTH artists; with the old last-wins string this would only match one.
		t := sanitizedTrack{
			mf:       &model.MediaFile{},
			title:    "song",
			artist:   "drake",
			album:    "some other album",
			credited: []string{"ar-drake", "ar-future"},
		}
		owned := ownedArtists{
			ids:   map[string]struct{}{"ar-drake": {}, "ar-future": {}},
			mbids: map[string]string{"ar-drake": "mbz-drake", "ar-future": "mbz-future"},
		}
		// Either artist's MBID matching yields level 2 (MBID, no album match). The point: it is
		// reached via mbz-future too, which the old code would have dropped.
		Expect(computeSpecificityLevel(q, t, owned, 0.85)).To(Equal(2))
	})

	It("treats an ID-only artist (no name/MBID) as an identity match, unlocking album tiers", func() {
		// A plugin that supplies only a Navidrome artist ID: name and mbid are empty. The ID is the
		// strongest identity signal, so the track's album still elevates specificity above 0.
		q := songQuery{
			title:     "song",
			artists:   []queryArtist{{id: "artist-1"}},
			album:     "violator",
			albumMBID: "album-mbid-1",
		}
		// Track credits the owned artist ID; no MBID anywhere (untagged library / ID-only plugin).
		credits := artistParticipants(model.Artist{ID: "artist-1"})
		owned := ownedArtists{ids: map[string]struct{}{"artist-1": {}}}
		mf := model.MediaFile{Title: "Song", Album: "Violator", MbzAlbumID: "album-mbid-1", Participants: credits}
		// Album MBID matches → level 5 via the ID identity, where the old code scored 0.
		Expect(computeSpecificityLevel(q, newSanitizedTrack(&mf), owned, 0.85)).To(Equal(5))

		// Same artist, album name matches but no album MBID → level 4 via the ID identity.
		q.albumMBID = ""
		mf2 := model.MediaFile{Title: "Song", Album: "Violator", Participants: credits}
		Expect(computeSpecificityLevel(q, newSanitizedTrack(&mf2), owned, 0.85)).To(Equal(4))
	})
})

var _ = Describe("groupQueries", func() {
	It("builds one query per unmatched song carrying all artists", func() {
		songs := []agents.Song{
			{Name: "Song A", Artists: []agents.Artist{{Name: "Drake"}, {Name: "Future"}}},
		}
		queries := groupQueries(songs, map[int]model.MediaFile{})
		Expect(queries).To(HaveLen(1))
		Expect(queries[0].index).To(Equal(0))
		Expect(queries[0].query.title).To(Equal("song a"))
		Expect(queries[0].query.artists).To(HaveLen(2))
		Expect(queries[0].query.artists[0].name).To(Equal("drake"))
		Expect(queries[0].query.artists[1].name).To(Equal("future"))
	})

	It("strips leading articles from artist names", func() {
		songs := []agents.Song{
			{Name: "Song A", Artists: []agents.Artist{{Name: "The Drake"}}},
		}
		queries := groupQueries(songs, map[int]model.MediaFile{})
		Expect(queries).To(HaveLen(1))
		Expect(queries[0].query.artists).To(HaveLen(1))
		Expect(queries[0].query.artists[0].name).To(Equal("drake"))
	})

	It("keeps an artist that carries only an ID (empty name)", func() {
		songs := []agents.Song{
			{Name: "Song A", Artists: []agents.Artist{{ID: "ar-x"}}},
		}
		queries := groupQueries(songs, map[int]model.MediaFile{})
		Expect(queries).To(HaveLen(1))
		Expect(queries[0].query.artists).To(HaveLen(1))
		Expect(queries[0].query.artists[0].id).To(Equal("ar-x"))
		Expect(queries[0].query.artists[0].name).To(Equal(""))
	})

	It("keeps an artist that carries only an MBID (empty id and name)", func() {
		// ListenBrainz collaborators arrive as MBID-only when the API supplies a combined display
		// name; the MBID is a usable identity signal and must not be dropped.
		songs := []agents.Song{
			{Name: "Song A", Artists: []agents.Artist{{MBID: "mbz-future"}}},
		}
		queries := groupQueries(songs, map[int]model.MediaFile{})
		Expect(queries).To(HaveLen(1))
		Expect(queries[0].query.artists).To(HaveLen(1))
		Expect(queries[0].query.artists[0].id).To(Equal(""))
		Expect(queries[0].query.artists[0].name).To(Equal(""))
		Expect(queries[0].query.artists[0].mbid).To(Equal("mbz-future"))
	})

	It("drops a fully-empty artist (no id, name, or mbid) but keeps usable ones", func() {
		songs := []agents.Song{
			{Name: "Song A", Artists: []agents.Artist{{}, {Name: "Future"}}},
		}
		queries := groupQueries(songs, map[int]model.MediaFile{})
		Expect(queries).To(HaveLen(1))
		Expect(queries[0].query.artists).To(HaveLen(1))
		Expect(queries[0].query.artists[0].name).To(Equal("future"))
	})

	It("skips already-matched songs and songs with no usable artist", func() {
		songs := []agents.Song{
			{Name: "Already Matched", Artists: []agents.Artist{{Name: "Drake"}}},
			{Name: "No Artist"},
			{Name: "Song C", Artists: []agents.Artist{{Name: "Future"}}},
		}
		queries := groupQueries(songs, map[int]model.MediaFile{0: {ID: "done"}})
		Expect(queries).To(HaveLen(1))
		Expect(queries[0].index).To(Equal(2))
		Expect(queries[0].query.artists[0].name).To(Equal("future"))
	})
})

var _ = Describe("ownedArtists", func() {
	owned := ownedArtists{
		ids:   map[string]struct{}{"ar-1": {}, "ar-2": {}},
		mbids: map[string]string{"ar-1": "mbz-1", "ar-3": "mbz-3"},
	}

	It("counts how many of the query's artists a track credits (overlap)", func() {
		trackA := model.MediaFile{ID: "a", Title: "A",
			Participants: artistParticipants(
				model.Artist{ID: "ar-1", OrderArtistName: "one"},
				model.Artist{ID: "ar-2", OrderArtistName: "two"},
				model.Artist{ID: "ar-1", OrderArtistName: "one"},
			),
		}
		trackB := model.MediaFile{ID: "b", Title: "B",
			Participants: artistParticipants(model.Artist{ID: "ar-1", OrderArtistName: "one"}),
		}
		trackC := model.MediaFile{ID: "c", Title: "C",
			Participants: artistParticipants(model.Artist{ID: "ar-3", OrderArtistName: "three"}),
		}
		Expect(owned.overlap(newSanitizedTrack(&trackA))).To(Equal(2))
		Expect(owned.overlap(newSanitizedTrack(&trackB))).To(Equal(1))
		Expect(owned.overlap(newSanitizedTrack(&trackC))).To(Equal(0))
	})

	It("identifies a query artist only through the query's own credited artists", func() {
		track := model.MediaFile{ID: "a", Title: "A",
			Participants: artistParticipants(
				model.Artist{ID: "ar-1", OrderArtistName: "one"},
				model.Artist{ID: "ar-3", OrderArtistName: "three"},
			),
		}
		t := newSanitizedTrack(&track)
		Expect(owned.identifies(queryArtist{id: "ar-1"}, t)).To(BeTrue())
		Expect(owned.identifies(queryArtist{mbid: "mbz-1"}, t)).To(BeTrue())
		Expect(owned.identifies(queryArtist{id: "ar-2"}, t)).To(BeFalse())    // owned, not credited
		Expect(owned.identifies(queryArtist{mbid: "mbz-3"}, t)).To(BeFalse()) // credited, not owned
	})
})

var _ = Describe("resolveArtists ID fast-path", func() {
	It("owns an artist supplied by ID without a name match", func() {
		ctx := GinkgoT().Context()
		ds := persistence.New(db.Db())
		persistencetest.PutArtists(ctx, ds, model.DefaultLibraryID,
			model.Artist{ID: "ar-x", Name: "Some Artist", OrderArtistName: "some artist", MbzArtistID: "mbz-x"})
		m := New(ds)

		queries := []indexedQuery{
			{index: 0, query: songQuery{title: "song", artists: []queryArtist{{id: "ar-x"}}}},
		}
		res, err := m.resolveArtists(ctx, queries)
		Expect(err).ToNot(HaveOccurred())
		Expect(res.byQuery[0]).To(HaveKey("ar-x"))
		Expect(res.allIDs).To(ContainElement("ar-x"))
		Expect(res.mbid["ar-x"]).To(Equal("mbz-x"))
	})
})

// artistParticipants builds a Participants map crediting the given artists under RoleArtist.
func artistParticipants(artists ...model.Artist) model.Participants {
	list := make(model.ParticipantList, len(artists))
	for i, a := range artists {
		list[i] = model.Participant{Artist: a}
	}
	return model.Participants{model.RoleArtist: list}
}
