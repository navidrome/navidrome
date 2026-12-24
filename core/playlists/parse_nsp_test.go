package playlists

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("parseNSP", func() {
	var s *playlists
	var ctx context.Context

	BeforeEach(func() {
		ctx = GinkgoT().Context()
		s = &playlists{}
	})

	It("parses a well-formed NSP with all fields", func() {
		nsp := `{
			"name": "My Smart Playlist",
			"comment": "A test playlist",
			"public": true,
			"all": [{"is": {"loved": true}}],
			"sort": "title",
			"order": "asc",
			"limit": 50
		}`
		pls := &model.Playlist{Name: "default-name"}
		err := s.parseNSP(ctx, pls, strings.NewReader(nsp))
		Expect(err).ToNot(HaveOccurred())
		Expect(pls.Name).To(Equal("My Smart Playlist"))
		Expect(pls.Comment).To(Equal("A test playlist"))
		Expect(pls.Public).To(BeTrue())
		Expect(pls.Rules).ToNot(BeNil())
		Expect(pls.Rules.Sort).To(Equal("title"))
		Expect(pls.Rules.Order).To(Equal("asc"))
		Expect(pls.Rules.Limit).To(Equal(50))
		Expect(pls.Rules.Expression).To(BeAssignableToTypeOf(criteria.All{}))
	})

	It("keeps existing name and comment when NSP has no such fields", func() {
		nsp := `{"all": [{"is": {"loved": true}}]}`
		pls := &model.Playlist{Name: "Original Name", Comment: "Original Comment"}
		err := s.parseNSP(ctx, pls, strings.NewReader(nsp))
		Expect(err).ToNot(HaveOccurred())
		Expect(pls.Name).To(Equal("Original Name"))
		Expect(pls.Comment).To(Equal("Original Comment"))
	})

	It("strips JSON comments before parsing", func() {
		nsp := `{
			// Line comment
			"name": "Commented Playlist",
			/* Block comment */
			"all": [{"is": {"loved": true}}]
		}`
		pls := &model.Playlist{}
		err := s.parseNSP(ctx, pls, strings.NewReader(nsp))
		Expect(err).ToNot(HaveOccurred())
		Expect(pls.Name).To(Equal("Commented Playlist"))
	})

	It("uses server default when public field is absent", func() {
		conf.Update(func(c *conf.Options) { c.DefaultPlaylistPublicVisibility = true })

		nsp := `{"all": [{"is": {"loved": true}}]}`
		pls := &model.Playlist{}
		err := s.parseNSP(ctx, pls, strings.NewReader(nsp))
		Expect(err).ToNot(HaveOccurred())
		Expect(pls.Public).To(BeTrue())
	})

	It("honors explicit public: false over server default", func() {
		conf.Update(func(c *conf.Options) { c.DefaultPlaylistPublicVisibility = true })

		nsp := `{"public": false, "all": [{"is": {"loved": true}}]}`
		pls := &model.Playlist{}
		err := s.parseNSP(ctx, pls, strings.NewReader(nsp))
		Expect(err).ToNot(HaveOccurred())
		Expect(pls.Public).To(BeFalse())
	})

	It("returns a syntax error with line and column info", func() {
		nsp := "{\n  \"name\": \"Bad\",\n  \"all\": [INVALID]\n}"
		pls := &model.Playlist{}
		err := s.parseNSP(ctx, pls, strings.NewReader(nsp))
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("JSON syntax error in SmartPlaylist"))
		Expect(err.Error()).To(MatchRegexp(`line \d+, column \d+`))
	})

	It("returns a parsing error for completely invalid JSON", func() {
		nsp := `not json at all`
		pls := &model.Playlist{}
		err := s.parseNSP(ctx, pls, strings.NewReader(nsp))
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("SmartPlaylist"))
	})

	It("rejects a NSP that mixes top-level 'any' and 'all' instead of silently dropping a group", func() {
		nsp := `{
			"name": "Overplayed Favorites",
			"any": [{"inPlaylist": {"path": "most-played-favorites.nsp"}}],
			"all": [{"notInPlaylist": {"path": "favorites-not-played-in-4-yrs.nsp"}}],
			"sort": "playCount, lastPlayed"
		}`
		pls := &model.Playlist{}
		err := s.parseNSP(ctx, pls, strings.NewReader(nsp))
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("SmartPlaylist"))
		Expect(err.Error()).To(And(ContainSubstring("all"), ContainSubstring("any")))
	})

	It("gracefully handles non-string name field", func() {
		nsp := `{"name": 123, "all": [{"is": {"loved": true}}]}`
		pls := &model.Playlist{Name: "Original"}
		err := s.parseNSP(ctx, pls, strings.NewReader(nsp))
		Expect(err).ToNot(HaveOccurred())
		// Type assertion in UnmarshalJSON fails silently; name stays as original
		Expect(pls.Name).To(Equal("Original"))
	})

	It("parses limitPercent from NSP", func() {
		nsp := `{
			"all": [{"is": {"loved": true}}],
			"sort": "playCount",
			"order": "desc",
			"limitPercent": 25
		}`
		pls := &model.Playlist{}
		err := s.parseNSP(ctx, pls, strings.NewReader(nsp))
		Expect(err).ToNot(HaveOccurred())
		Expect(pls.Rules).ToNot(BeNil())
		Expect(pls.Rules.LimitPercent).To(Equal(25))
		Expect(pls.Rules.Limit).To(Equal(0))
	})
})

var _ = DescribeTable("getPositionFromOffset",
	func(data string, offset int64, expectedLine, expectedCol int) {
		line, col := getPositionFromOffset([]byte(data), offset)
		Expect(line).To(Equal(expectedLine))
		Expect(col).To(Equal(expectedCol))
	},
	Entry("first line", "hello world", int64(5), 1, 5),
	Entry("after newlines", "line1\nline2\nline3", int64(8), 2, 3),
	Entry("start of a new line", "line1\nline2", int64(6), 2, 1),
	Entry("multiple newlines", "a\nb\nc\nd", int64(6), 4, 1),
)

var _ = Describe("newSyncedPlaylist", func() {
	var s *playlists

	BeforeEach(func() {
		s = &playlists{}
	})

	It("creates a synced playlist with correct attributes", func() {
		tmpDir := GinkgoT().TempDir()
		Expect(os.WriteFile(filepath.Join(tmpDir, "test.m3u"), []byte("content"), 0600)).To(Succeed())

		pls, err := s.newSyncedPlaylist(tmpDir, "test.m3u")
		Expect(err).ToNot(HaveOccurred())
		Expect(pls.Name).To(Equal("test"))
		Expect(pls.Comment).To(Equal("Auto-imported from 'test.m3u'"))
		Expect(pls.Public).To(BeFalse())
		Expect(pls.Path).To(Equal(filepath.Join(tmpDir, "test.m3u")))
		Expect(pls.Sync).To(BeTrue())
		Expect(pls.UpdatedAt).ToNot(BeZero())
	})

	It("returns error for non-existent file", func() {
		tmpDir := GinkgoT().TempDir()
		_, err := s.newSyncedPlaylist(tmpDir, "nonexistent.m3u")
		Expect(err).To(HaveOccurred())
	})
})
