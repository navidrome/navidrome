package model_test

import (
	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/model"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"golang.org/x/text/unicode/norm"
)

var _ = Describe("Lyrics timing", func() {
	Describe("LyricList.Timing", func() {
		plain := model.Lyrics{Line: []model.Line{{Value: "La la"}}}
		synced := model.Lyrics{Synced: true, Line: []model.Line{{Start: new(int64(1000)), Value: "La la"}}}
		karaoke := model.Lyrics{Synced: true, Line: []model.Line{
			{Start: new(int64(1000)), Value: "Intro"},
			{Start: new(int64(2000)), Value: "La", Cue: []model.Cue{{Start: new(int64(2000)), Value: "La"}}},
		}}

		DescribeTable("returns the most precise timing in the list",
			func(list model.LyricList, want string) {
				Expect(list.Timing()).To(BeEquivalentTo(want))
			},
			Entry("no lyrics", nil, ""),
			Entry("text only", model.LyricList{plain}, "plain"),
			Entry("a time per line", model.LyricList{synced}, "line"),
			Entry("a time per word in some lines", model.LyricList{karaoke}, "word"),
			Entry("synced after plain", model.LyricList{plain, synced}, "line"),
			Entry("synced before plain", model.LyricList{synced, plain}, "line"),
			Entry("word times before plain", model.LyricList{karaoke, plain}, "word"),
		)
	})

	DescribeTable("ResolveLyricsTiming",
		func(priority, mediaPath, lyricsFiles, embedded, want string) {
			conf.Update(func(c *conf.Options) { c.LyricsPriority = priority })
			Expect(model.ResolveLyricsTiming(mediaPath, lyricsFiles, embedded)).To(Equal(want))
		},
		Entry("sidecar before embedded", ".lrc,embedded", "A/01 - Song.flac", `{"01 - Song.lrc":"line"}`, "plain", "line"),
		Entry("embedded before sidecar", "Embedded,.lrc", "A/01 - Song.flac", `{"01 - Song.lrc":"line"}`, "plain", "plain"),
		Entry("no embedded lyrics", "embedded,.lrc", "A/01 - Song.flac", `{"01 - Song.lrc":"line"}`, "", "line"),
		Entry("skips a sidecar without lyrics", ".ttml,.lrc", "A/01 - Song.flac", `{"01 - Song.lrc":"line","01 - Song.ttml":""}`, "", "line"),
		Entry("embedded not in the priority", ".lrc", "A/01 - Song.flac", `{}`, "plain", ""),
		Entry("only a plugin in the priority", "my-plugin", "A/01 - Song.flac", `{"01 - Song.lrc":"line"}`, "plain", ""),
		Entry("language file", ".lrc", "A/01 - Song.flac", `{"01 - Song.en.lrc":"line"}`, "", ""),
		Entry("sidecar of another track", ".lrc", "A/01 - Song.flac", `{"02 - Other.lrc":"line"}`, "", ""),
		Entry("names that differ in case", ".LRC", "A/01 - Song.flac", `{"01 - SONG.lrc":"line"}`, "", "line"),
		Entry("track name with dots", ".lrc", "A/01. Mr. Song.flac", `{"01. Mr. Song.lrc":"word"}`, "", "word"),
		Entry("exact name before one that differs in case", ".lrc", "A/song.flac", `{"SONG.lrc":"word","Song.lrc":"line","song.lrc":"plain"}`, "", "plain"),
		Entry("exact name in upper case", ".LRC", "A/SONG.flac", `{"SONG.LRC":"plain","song.lrc":"line"}`, "", "plain"),
		Entry("NFC track with NFD sidecar", ".lrc", norm.NFC.String("A/Canção.flac"), norm.NFD.String(`{"Canção.lrc":"line"}`), "", "line"),
	)

	It("tells folders apart when their lists of files have the same size", func() {
		conf.Update(func(c *conf.Options) { c.LyricsPriority = ".lrc" })
		Expect(model.ResolveLyricsTiming("A/Song.flac", `{"Song.lrc":"line"}`, "")).To(Equal("line"))
		Expect(model.ResolveLyricsTiming("B/Song.flac", `{"Song.lrc":"word"}`, "")).To(Equal("word"))
	})
})
