package apiv1

import (
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/core/apiauth"
	"github.com/navidrome/navidrome/model"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("toScopes", func() {
	It("only produces scopes the spec's Scope enum allows", func() {
		for _, s := range toScopes(append([]string{apiauth.ScopeAll}, apiauth.KnownScopes...)) {
			Expect(s.Valid()).To(BeTrue(), "scope %q is missing from the spec's Scope enum", s)
		}
	})
})

var _ = Describe("toTrack", func() {
	It("hides the scanner's placeholders for a missing album and artist", func() {
		unknown := model.Participant{ID: consts.UnknownArtistID, Name: consts.UnknownArtist}
		mf := model.MediaFile{
			ID: "t1", Title: "Song", Album: consts.UnknownAlbum, AlbumID: "al1",
			Artist: consts.UnknownArtist, AlbumArtist: consts.UnknownArtist,
			Participants: model.Participants{
				model.RoleArtist:      {unknown},
				model.RoleAlbumArtist: {unknown},
			},
		}
		t := toTrack(mf, includeSet{"releaseArtists": nil, "displayReleaseArtist": nil}, nil)
		Expect(t.Release).To(BeNil())
		Expect(t.Artists).To(BeEmpty())
		Expect(*t.ReleaseArtists).To(BeEmpty())
		Expect(t.DisplayArtist).To(BeNil())
		Expect(*t.DisplayReleaseArtist).To(BeNil())
	})

	It("keeps a real album and artists", func() {
		mf := model.MediaFile{
			ID: "t1", Album: "Album", AlbumID: "al1", Artist: "A feat. B",
			Participants: model.Participants{model.RoleArtist: {
				{ID: "a", Name: "A"}, {ID: "b", Name: "B"},
			}},
		}
		t := toTrack(mf, includeSet{}, nil)
		Expect(t.Release).To(Equal(&EntityRef{Id: "al1", Name: "Album"}))
		Expect(t.Artists).To(Equal([]EntityRef{{Id: "a", Name: "A"}, {Id: "b", Name: "B"}}))
		Expect(t.DisplayArtist).To(HaveValue(Equal("A feat. B")))
	})

	It("sends zero numbers as null", func() {
		t := toTrack(model.MediaFile{ID: "t1", TrackNumber: 0, DiscNumber: 0, Year: 0, BitRate: 0}, includeSet{"audio": nil}, nil)
		Expect(t.TrackNumber).To(BeNil())
		Expect(t.DiscNumber).To(BeNil())
		Expect(t.Year).To(BeNil())
		Expect(*t.Audio.BitRate).To(BeNil())
	})

	DescribeTable("maps the stored explicit status",
		func(stored string, expected *string) {
			t := toTrack(model.MediaFile{ExplicitStatus: stored}, includeSet{"explicitStatus": nil}, nil)
			Expect(*t.ExplicitStatus).To(Equal(expected))
		},
		Entry("explicit", "e", new("explicit")),
		Entry("clean", "c", new("clean")),
		Entry("none", "", nil),
	)

	It("sends no extras unless asked", func() {
		mf := model.MediaFile{ID: "t1", Path: "a/b.mp3", Suffix: "mp3", Tags: model.Tags{"mood": {"happy"}}}
		t := toTrack(mf, includeSet{}, nil)
		Expect(t.Tags).To(BeNil())
		Expect(t.File).To(BeNil())
		Expect(t.Participants).To(BeNil())
		Expect(t.Audio).To(BeNil())
		Expect(t.Genres).To(BeNil())
		Expect(t.DiscSubtitle).To(BeNil())
	})

	It("sends only the asked members of an object extra", func() {
		mf := model.MediaFile{Path: "a/b.mp3", Suffix: "mp3", Size: 1000, BitRate: 320, Codec: "mp3"}
		t := toTrack(mf, includeSet{"file": {"size": true}, "audio": {"bitRate": true}}, nil)
		Expect(*t.File).To(Equal(TrackFile{Size: new(int64(1000))}))
		Expect(**t.Audio.BitRate).To(Equal(320))
		Expect(t.Audio.Codec).To(BeNil())
	})

	It("drops the placeholder artist from participants", func() {
		unknown := model.Participant{ID: consts.UnknownArtistID, Name: consts.UnknownArtist}
		mf := model.MediaFile{Participants: model.Participants{
			model.RoleArtist:   {unknown},
			model.RoleComposer: {{ID: "c", Name: "C"}},
		}}
		t := toTrack(mf, includeSet{"participants": nil}, nil)
		Expect(*t.Participants).To(Equal(map[string][]TrackParticipant{"composer": {{Id: "c", Name: "C"}}}))
	})

	It("sends only the named roles, with [] for a role the track lacks", func() {
		mf := model.MediaFile{Participants: model.Participants{
			model.RoleArtist:   {{ID: "a", Name: "A"}},
			model.RoleComposer: {{ID: "c", Name: "C"}},
		}}
		t := toTrack(mf, includeSet{"participants": {"composer": true, "lyricist": true}}, nil)
		Expect(*t.Participants).To(HaveLen(2))
		Expect(*t.Participants).To(HaveKeyWithValue("composer", []TrackParticipant{{Id: "c", Name: "C"}}))
		Expect(*t.Participants).To(HaveKeyWithValue("lyricist", BeEmpty()))
	})

	It("names the album artist role releaseartist", func() {
		mf := model.MediaFile{Participants: model.Participants{model.RoleAlbumArtist: {{ID: "r", Name: "R"}}}}
		want := []TrackParticipant{{Id: "r", Name: "R"}}
		Expect(*toTrack(mf, includeSet{"participants": nil}, nil).Participants).To(Equal(map[string][]TrackParticipant{"releaseartist": want}))
		Expect(*toTrack(mf, includeSet{"participants": {"releaseartist": true}}, nil).Participants).To(Equal(map[string][]TrackParticipant{"releaseartist": want}))
	})

	It("maps only this track's participants to their MusicBrainz ids", func() {
		mf := model.MediaFile{Participants: model.Participants{
			model.RoleArtist:   {{ID: "a", Name: "A"}, {ID: "b", Name: "B"}},
			model.RoleComposer: {{ID: "a", Name: "A"}},
		}}
		mbids := map[string]string{"a": "mb-a", "other": "mb-other"}
		t := toTrack(mf, includeSet{"musicBrainz": nil}, mbids)
		Expect(t.MusicBrainz.ArtistIds).To(HaveValue(Equal(map[string]string{"a": "mb-a"})))
		// A nil map would encode as null, which the spec forbids.
		Expect(*toTrack(model.MediaFile{}, includeSet{"musicBrainz": nil}, nil).MusicBrainz.ArtistIds).ToNot(BeNil())
	})
})
