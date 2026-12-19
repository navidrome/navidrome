package persistence

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/navidrome/navidrome/conf"
	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/log"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/model/request"
	"github.com/navidrome/navidrome/utils/slice"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Smart playlist criteria SQL", func() {
	BeforeEach(func() {
		criteria.AddRoles([]string{"artist", "composer", "producer"})
		criteria.AddTagNames([]string{"genre", "mood", "releasetype", "recordingdate", "replaygain_album_gain"})
		criteria.AddNumericTags([]string{"rate"})
	})

	DescribeTable("expressions",
		func(expr criteria.Expression, expectedSQL string, expectedArgs ...any) {
			sqlizer, err := newSmartPlaylistCriteria(criteria.Criteria{Expression: expr}).where()
			Expect(err).ToNot(HaveOccurred())

			sql, args, err := sqlizer.ToSQL()
			Expect(err).ToNot(HaveOccurred())
			Expect(sql).To(BeEquivalentTo(expectedSQL))
			Expect(args).To(HaveExactElements(expectedArgs...))
		},
		Entry("is bool", criteria.Is{"loved": true}, "annotation.starred = ?", true),
		Entry("is codec in any case", criteria.Is{"codec": "MP3"}, "media_file.codec = ?", "mp3"),
		Entry("isNot codec list in any case", criteria.IsNot{"codec": []string{"MP3", "Flac"}}, "media_file.codec NOT IN (?,?)", "mp3", "flac"),
		Entry("is codec JSON list in any case", criteria.Is{"codec": []any{"AAC", "alac"}}, "media_file.codec IN (?,?)", "aac", "alac"),
		Entry("is numeric list", criteria.Is{"library_id": []int{1, 2}}, "media_file.library_id IN (?,?)", 1, 2),
		Entry("in playlist [path]", criteria.InPlaylist{"path": "lacuslacus.nsp"}, "media_file.id IN (SELECT media_file_id FROM playlist_tracks pl LEFT JOIN playlist on pl.playlist_id = playlist.id WHERE (playlist.path IN (?) AND playlist.public = ?))", "lacuslacus.nsp", 1),
		Entry("in playlist [id]", criteria.InPlaylist{"id": "deadbeef-dead-beef"}, "media_file.id IN (SELECT media_file_id FROM playlist_tracks pl LEFT JOIN playlist on pl.playlist_id = playlist.id WHERE (pl.playlist_id = ? AND playlist.public = ?))", "deadbeef-dead-beef", 1),
		Entry("in playlist [empty id falls back to path]", criteria.InPlaylist{"id": "", "path": "/music/x.nsp"}, "media_file.id IN (SELECT media_file_id FROM playlist_tracks pl LEFT JOIN playlist on pl.playlist_id = playlist.id WHERE (playlist.path IN (?) AND playlist.public = ?))", "/music/x.nsp", 1),
		Entry("in playlist [decomposed unicode path]", criteria.InPlaylist{"path": "/m\u00fasica/x.nsp"}, "media_file.id IN (SELECT media_file_id FROM playlist_tracks pl LEFT JOIN playlist on pl.playlist_id = playlist.id WHERE (playlist.path IN (?,?) AND playlist.public = ?))", "/m\u00fasica/x.nsp", "/mu\u0301sica/x.nsp", 1),
		Entry("not in playlist", criteria.NotInPlaylist{"id": "deadbeef-dead-beef"}, "media_file.id NOT IN (SELECT media_file_id FROM playlist_tracks pl LEFT JOIN playlist on pl.playlist_id = playlist.id WHERE (pl.playlist_id = ? AND playlist.public = ?))", "deadbeef-dead-beef", 1),
		// Annotation fields use a COALESCE default (0 for numeric, false for bool) so that tracks
		// with no annotation row behave as that default. To keep the annotation index usable, the
		// COALESCE is dropped when the compared value cannot match the default (the missing-row
		// case is then naturally excluded); otherwise an explicit `OR col IS NULL` preserves it.
		Entry("is safe (value != default)", criteria.Is{"playCount": 3}, "annotation.play_count = ?", 3),
		Entry("is unsafe (value == default)", criteria.Is{"playCount": 0},
			"(annotation.play_count = ? OR annotation.play_count IS NULL)", 0),
		Entry("is bool false (value == default)", criteria.Is{"loved": false},
			"(annotation.starred = ? OR annotation.starred IS NULL)", false),
		Entry("gt safe (value >= default)", criteria.Gt{"playCount": 0}, "annotation.play_count > ?", 0),
		Entry("gt unsafe (value < default)", criteria.Gt{"playCount": -1},
			"(annotation.play_count > ? OR annotation.play_count IS NULL)", -1),
		Entry("lt safe (value <= default)", criteria.Lt{"playCount": 0}, "annotation.play_count < ?", 0),
		Entry("lt unsafe (value > default)", criteria.Lt{"playCount": 5},
			"(annotation.play_count < ? OR annotation.play_count IS NULL)", 5),
		Entry("isNot annotation keeps null match", criteria.IsNot{"playCount": 3},
			"(annotation.play_count <> ? OR annotation.play_count IS NULL)", 3),
		Entry("isNot annotation value == default", criteria.IsNot{"playCount": 0},
			"annotation.play_count <> ?", 0),
		Entry("in range spanning default", criteria.InTheRange{"playCount": []int{-1, 5}},
			"((annotation.play_count >= ? OR annotation.play_count IS NULL) AND (annotation.play_count <= ? OR annotation.play_count IS NULL))", -1, 5),
		Entry("in range above default", criteria.InTheRange{"playCount": []int{1, 5}},
			"(annotation.play_count >= ? AND (annotation.play_count <= ? OR annotation.play_count IS NULL))", 1, 5),
		// A list value can't drive the index and a default-inclusive list has per-element NULL
		// semantics, so the COALESCE form is kept to stay equivalent to the original.
		Entry("is list keeps coalesce", criteria.Is{"playCount": []int{0, 3}},
			"COALESCE(annotation.play_count, 0) IN (?,?)", 0, 3),
		// LIKE operators can't use the column index, so annotation fields keep the COALESCE form to
		// match missing-annotation rows exactly as before (a NULL column never matches LIKE).
		Entry("contains annotation keeps coalesce", criteria.Contains{"playCount": 0},
			"COALESCE(annotation.play_count, 0) LIKE ? ESCAPE '\\'", "%0%"),
		Entry("starts with annotation keeps coalesce", criteria.StartsWith{"rating": 5},
			"COALESCE(annotation.rating, 0) LIKE ? ESCAPE '\\'", "5%"),
		Entry("not contains annotation keeps coalesce", criteria.NotContains{"playCount": 0},
			"COALESCE(annotation.play_count, 0) NOT LIKE ? ESCAPE '\\'", "%0%"),
		// Bool annotation fields only have a clean index-friendly form for equality; ordering
		// comparators keep the COALESCE form so the missing-row default is honored exactly.
		Entry("gt bool keeps coalesce", criteria.Gt{"loved": false},
			"COALESCE(annotation.starred, false) > ?", false),
		// A list value on a bool field is non-scalar, so it keeps the COALESCE form too (same as the
		// numeric list case) — otherwise a NULL column would diverge from the original.
		Entry("is bool list keeps coalesce", criteria.Is{"loved": []any{true}},
			"COALESCE(annotation.starred, false) IN (?)", true),
		Entry("contains matches % and _ literally", criteria.Contains{"title": `50%_off\`},
			"media_file.title LIKE ? ESCAPE '\\'", `%50\%\_off\\%`),
		Entry("tag not contains", criteria.NotContains{"genre": "Rock"}, "not exists (select 1 from json_tree(media_file.tags, '$.genre') where key='value' and value LIKE ? ESCAPE '\\')", "%Rock%"),
		Entry("numeric tag", criteria.Lt{"rate": 6}, "exists (select 1 from json_tree(media_file.tags, '$.rate') where key='value' and CAST(value AS REAL) < ?)", 6),
		Entry("numeric tag range, one value within both bounds", criteria.InTheRange{"rate": []int{1, 5}},
			"exists (select 1 from json_tree(media_file.tags, '$.rate') where key='value' and (CAST(value AS REAL) >= ? AND CAST(value AS REAL) <= ?))", 1, 5),
		Entry("tag id", criteria.Is{"mood_id": "x1"}, "exists (select 1 from json_tree(media_file.tags, '$.mood') where key='id' and value = ?)", "x1"),
		Entry("tag id not", criteria.IsNot{"mood_id": "x1"}, "not exists (select 1 from json_tree(media_file.tags, '$.mood') where key='id' and value = ?)", "x1"),
		Entry("tag alias", criteria.Is{"albumtype": "album"}, "exists (select 1 from json_tree(media_file.tags, '$.releasetype') where key='value' and value = ?)", "album"),
		Entry("role not contains", criteria.NotContains{"artist": "u2"}, "not exists (select 1 from media_file_artists mfa join artist on artist.id = mfa.artist_id where mfa.media_file_id = media_file.id and mfa.role = ? and artist.name LIKE ? ESCAPE '\\')", "artist", "%u2%"),
		// isMissing — roles
		Entry("isMissing role [true]", criteria.IsMissing{"artist": true},
			"not exists (select 1 from media_file_artists mfa where mfa.media_file_id = media_file.id and mfa.role = ?)", "artist"),
		// isMissing/isPresent — string column fields (empty string means missing)
		Entry("isMissing mbz_recording_id [true]", criteria.IsMissing{"mbz_recording_id": true},
			"(media_file.mbz_recording_id IS NULL OR media_file.mbz_recording_id = ?)", ""),
		Entry("isMissing mbz_recording_id [false]", criteria.IsMissing{"mbz_recording_id": false},
			"(media_file.mbz_recording_id IS NOT NULL AND media_file.mbz_recording_id <> ?)", ""),
		Entry("isMissing catalognumber [true]", criteria.IsMissing{"catalognumber": true},
			"(media_file.catalog_num IS NULL OR media_file.catalog_num = ?)", ""),
		Entry("isMissing albumcomment [true]", criteria.IsMissing{"albumcomment": true},
			"(media_file.mbz_album_comment IS NULL OR media_file.mbz_album_comment = ?)", ""),
		// lyrics: absence is encoded as '' or '[]' (empty serialized LyricList)
		Entry("isMissing lyrics [true]", criteria.IsMissing{"lyrics": true},
			"(media_file.lyrics IS NULL OR media_file.lyrics = ? OR media_file.lyrics = ?)", "", "[]"),
		Entry("isPresent lyrics [true]", criteria.IsPresent{"lyrics": true},
			"(media_file.lyrics IS NOT NULL AND media_file.lyrics <> ? AND media_file.lyrics <> ?)", "", "[]"),
		// isMissing/isPresent — nullable numeric columns
		Entry("isMissing bitdepth [true]", criteria.IsMissing{"bitdepth": true},
			"(media_file.bit_depth IS NULL)"),
		// Timestamps are compared as instants: a date is its local midnight
		Entry("before a date", criteria.Before{"dateloved": "2024-01-01"},
			"annotation.starred_at < ?", BeTemporally("==", time.Date(2024, 1, 1, 0, 0, 0, 0, time.Local))),
		Entry("after an RFC 3339 time", criteria.After{"albumdatemodified": "2024-01-01T10:00:00-03:00"},
			"album.updated_at > ?", BeTemporally("==", time.Date(2024, 1, 1, 13, 0, 0, 0, time.UTC))),
		Entry("in the range of two dates", criteria.InTheRange{"lastplayed": []string{"2024-01-01", "2024-02-01"}},
			"(annotation.play_date >= ? AND annotation.play_date <= ?)",
			BeTemporally("==", time.Date(2024, 1, 1, 0, 0, 0, 0, time.Local)), BeTemporally("==", time.Date(2024, 2, 1, 0, 0, 0, 0, time.Local))),
		Entry("after a local date and time", criteria.After{"lastplayed": "2024-01-01 12:00:00"},
			"annotation.play_date > ?", BeTemporally("==", time.Date(2024, 1, 1, 12, 0, 0, 0, time.Local))),
		Entry("before a local date and time with a T", criteria.Before{"lastplayed": "2024-01-01T12:00:00"},
			"annotation.play_date < ?", BeTemporally("==", time.Date(2024, 1, 1, 12, 0, 0, 0, time.Local))),
		Entry("before a year", criteria.Before{"dateadded": "2024"},
			"media_file.created_at < ?", BeTemporally("==", time.Date(2024, 1, 1, 0, 0, 0, 0, time.Local))),
		Entry("after a year and month", criteria.After{"lastplayed": "2024-03"},
			"annotation.play_date > ?", BeTemporally("==", time.Date(2024, 3, 1, 0, 0, 0, 0, time.Local))),
		Entry("is one of a list of dates", criteria.Is{"dateadded": []any{"2024-01-01", "2024-02"}},
			"media_file.created_at IN (?,?)",
			BeTemporally("==", time.Date(2024, 1, 1, 0, 0, 0, 0, time.Local)), BeTemporally("==", time.Date(2024, 2, 1, 0, 0, 0, 0, time.Local))),
		Entry("a date on a field that is not a timestamp", criteria.Before{"date": "2024-01-01"}, "media_file.date < ?", "2024-01-01"),
		Entry("in the last days", criteria.InTheLast{"lastplayed": 30}, "annotation.play_date >= ?", BeAssignableToTypeOf(time.Time{})),
		Entry("in the last days given as text", criteria.InTheLast{"lastplayed": "30"}, "annotation.play_date >= ?", BeAssignableToTypeOf(time.Time{})),
		Entry("not in the last days", criteria.NotInTheLast{"lastplayed": 30},
			"(annotation.play_date < ? OR annotation.play_date IS NULL)", BeAssignableToTypeOf(time.Time{})),
		Entry("in the last days on a text date field", criteria.InTheLast{"releasedate": 30},
			"media_file.release_date >= ?", MatchRegexp(`^\d{4}-\d{2}-\d{2}$`)),
		Entry("not in the last days on a text date field", criteria.NotInTheLast{"originaldate": 30},
			"(media_file.original_date < ? OR media_file.original_date IS NULL)", MatchRegexp(`^\d{4}-\d{2}-\d{2}$`)),
	)

	Describe("startOfPeriod", func() {
		It("goes back calendar days to local midnight, across a DST change", func() {
			ny, err := time.LoadLocation("America/New_York")
			Expect(err).ToNot(HaveOccurred())
			from := time.Date(2026, 11, 10, 23, 30, 0, 0, ny) // ten days after DST ended, near midnight
			Expect(startOfPeriod(10, from)).To(Equal(time.Date(2026, 10, 31, 0, 0, 0, 0, ny)))
		})
	})

	Describe("playlist permissions", func() {
		It("allows public or same-owner playlist references for regular users", func() {
			sqlizer, err := newSmartPlaylistCriteria(
				criteria.Criteria{Expression: criteria.InPlaylist{"id": "deadbeef-dead-beef"}},
				withSmartPlaylistOwner(model.User{ID: "owner-id", IsAdmin: false}),
			).where()
			Expect(err).ToNot(HaveOccurred())

			sql, args, err := sqlizer.ToSQL()
			Expect(err).ToNot(HaveOccurred())
			Expect(sql).To(BeEquivalentTo("media_file.id IN (SELECT media_file_id FROM playlist_tracks pl LEFT JOIN playlist on pl.playlist_id = playlist.id WHERE (pl.playlist_id = ? AND (playlist.public = ? OR playlist.owner_id = ?)))"))
			Expect(args).To(HaveExactElements("deadbeef-dead-beef", 1, "owner-id"))
		})

		It("allows all playlist references for admins", func() {
			sqlizer, err := newSmartPlaylistCriteria(
				criteria.Criteria{Expression: criteria.InPlaylist{"id": "deadbeef-dead-beef"}},
				withSmartPlaylistOwner(model.User{ID: "admin-id", IsAdmin: true}),
			).where()
			Expect(err).ToNot(HaveOccurred())

			sql, args, err := sqlizer.ToSQL()
			Expect(err).ToNot(HaveOccurred())
			Expect(sql).To(BeEquivalentTo("media_file.id IN (SELECT media_file_id FROM playlist_tracks pl LEFT JOIN playlist on pl.playlist_id = playlist.id WHERE (pl.playlist_id = ?))"))
			Expect(args).To(HaveExactElements("deadbeef-dead-beef"))
		})
	})

	It("returns an error for unknown fields", func() {
		_, err := newSmartPlaylistCriteria(criteria.Criteria{Expression: criteria.EndsWith{"unknown": "value"}}).where()

		Expect(err).To(MatchError("invalid field in criteria: unknown"))
	})

	DescribeTable("keeps participant list filters out of smart playlists",
		func(field string) {
			_, err := newSmartPlaylistCriteria(criteria.Criteria{Expression: criteria.Is{field: "value"}}).where()
			Expect(err).To(MatchError("invalid field in criteria: " + field))
		},
		Entry("sub-roles", "performer.subrole"),
		Entry("artist MusicBrainz IDs", "mbz.artist_ids"),
	)

	It("keeps the release sorts of track lists out of smart playlists", func() {
		_, err := newSmartPlaylistCriteria(criteria.Criteria{Expression: criteria.Is{"albumyear": 1969}}).where()
		Expect(err).To(MatchError("invalid field in criteria: albumyear"))
		byTitle := newSmartPlaylistCriteria(criteria.Criteria{Sort: "title"}).orderBy()
		Expect(newSmartPlaylistCriteria(criteria.Criteria{Sort: "albumyear,albumadded,title"}).orderBy()).To(Equal(byTitle))
	})

	It("returns an error when isMissing is used with a regular field", func() {
		_, err := newSmartPlaylistCriteria(criteria.Criteria{Expression: criteria.IsMissing{"year": true}}).where()
		Expect(err).To(MatchError(ContainSubstring("isMissing/isPresent operator is not supported for field")))
	})

	It("returns an error when isMissing has a non-boolean value", func() {
		_, err := newSmartPlaylistCriteria(criteria.Criteria{Expression: criteria.IsMissing{"genre": "hello"}}).where()
		Expect(err).To(MatchError(ContainSubstring("invalid boolean value for 'missing' expression")))
	})

	It("returns an error when inPlaylist has empty path", func() {
		_, err := newSmartPlaylistCriteria(
			criteria.Criteria{Expression: criteria.InPlaylist{"path": ""}},
			withSmartPlaylistOwner(model.User{ID: "owner-id", IsAdmin: false})).where()
		Expect(err).To(MatchError(ContainSubstring("playlist id or path not given")))
	})

	DescribeTable("returns an error for a date in no known form, which would match every row or none",
		func(expr criteria.Expression) {
			_, err := newSmartPlaylistCriteria(criteria.Criteria{Expression: expr}).where()
			Expect(err).To(MatchError(ContainSubstring(`invalid date "01/02/2024"`)))
		},
		Entry("before", criteria.Before{"dateadded": "01/02/2024"}),
		Entry("a range bound", criteria.InTheRange{"lastplayed": []string{"2024-01-01", "01/02/2024"}}),
	)

	It("returns an error for text matching on a date field, which holds a number", func() {
		_, err := newSmartPlaylistCriteria(criteria.Criteria{Expression: criteria.StartsWith{"dateadded": "2025-03"}}).where()
		Expect(err).To(MatchError("text matching is not supported for date field: dateadded"))
	})

	It("returns a clear error for a malformed range value", func() {
		_, err := newSmartPlaylistCriteria(criteria.Criteria{Expression: criteria.InTheRange{"playCount": []int{1, 2, 3}}}).where()
		Expect(err).To(MatchError(ContainSubstring("must be a [min, max] pair")))
	})

	Context("with a configured tag name that is not a valid JSON path key", func() {
		BeforeEach(func() {
			criteria.AddTagNames([]string{"bad')tag"})
		})

		It("returns an error instead of rendering the name into the query", func() {
			sqlizer, err := newSmartPlaylistCriteria(criteria.Criteria{Expression: criteria.Is{"bad')tag": "x"}}).where()
			Expect(err).ToNot(HaveOccurred())
			_, _, err = sqlizer.ToSQL()
			Expect(err).To(MatchError(ContainSubstring("not a valid JSON path key")))
		})

		It("drops the field from the sort", func() {
			Expect(newSmartPlaylistCriteria(criteria.Criteria{Sort: "bad')tag,filepath"}).orderBy()).To(BeEquivalentTo("media_file.path asc"))
		})

		It("sorts by title when it was the only sort field", func() {
			Expect(newSmartPlaylistCriteria(criteria.Criteria{Sort: "bad')tag"}).orderBy()).To(BeEquivalentTo("media_file.title asc"))
		})
	})

	Context("with a configured tag name that has a hyphen", func() {
		BeforeEach(func() {
			criteria.AddTagNames([]string{"custom-tag"})
		})

		It("renders the name into the JSON path", func() {
			sqlizer, err := newSmartPlaylistCriteria(criteria.Criteria{Expression: criteria.Is{"custom-tag": "x"}}).where()
			Expect(err).ToNot(HaveOccurred())
			sql, args, err := sqlizer.ToSQL()
			Expect(err).ToNot(HaveOccurred())
			Expect(sql).To(ContainSubstring("json_tree(media_file.tags, '$.custom-tag')"))
			Expect(args).To(ContainElement("x"))
		})
	})

	Describe("sort", func() {
		It("sorts by tag fields", func() {
			Expect(newSmartPlaylistCriteria(criteria.Criteria{Sort: "genre"}).orderBy()).To(BeEquivalentTo("COALESCE(json_extract(media_file.tags, '$.genre[0].value'), '') asc"))
		})

		It("sorts by role fields", func() {
			Expect(newSmartPlaylistCriteria(criteria.Criteria{Sort: "composer"}).orderBy()).To(BeEquivalentTo("COALESCE(json_extract(media_file.participants, '$.composer[0].name'), '') asc"))
		})

		It("casts numeric tags when sorting", func() {
			Expect(newSmartPlaylistCriteria(criteria.Criteria{Sort: "rate"}).orderBy()).To(BeEquivalentTo("CAST(COALESCE(json_extract(media_file.tags, '$.rate[0].value'), '') AS REAL) asc"))
		})

		It("sorts by albumtype alias", func() {
			Expect(newSmartPlaylistCriteria(criteria.Criteria{Sort: "albumtype"}).orderBy()).To(BeEquivalentTo("COALESCE(json_extract(media_file.tags, '$.releasetype[0].value'), '') asc"))
		})

		It("sorts by random", func() {
			Expect(newSmartPlaylistCriteria(criteria.Criteria{Sort: "random"}).orderBy()).To(BeEquivalentTo("random() asc"))
		})

		It("sorts by album columns bare, with no COALESCE default", func() {
			Expect(newSmartPlaylistCriteria(criteria.Criteria{Sort: "-albumDateAdded,trackNumber"}).orderBy()).
				To(BeEquivalentTo("album.created_at desc, media_file.track_number asc"))
		})

		It("sorts by multiple fields", func() {
			Expect(newSmartPlaylistCriteria(criteria.Criteria{Sort: "filepath,-rating"}).orderBy()).To(BeEquivalentTo("media_file.path asc, COALESCE(annotation.rating, 0) desc"))
		})

		It("reverts order when order is desc", func() {
			Expect(newSmartPlaylistCriteria(criteria.Criteria{Sort: "-date,composer", Order: "desc"}).orderBy()).To(BeEquivalentTo("media_file.date asc, COALESCE(json_extract(media_file.participants, '$.composer[0].name'), '') desc"))
		})

		It("ignores invalid sort fields", func() {
			Expect(newSmartPlaylistCriteria(criteria.Criteria{Sort: "bogus,filepath"}).orderBy()).To(BeEquivalentTo("media_file.path asc"))
		})
	})

	DescribeTable("knows the fields each entity can filter and sort by",
		func(known func(string) bool, name string, want bool) { Expect(known(name)).To(Equal(want)) },
		Entry("track column", TrackCriteriaField, "title", true),
		Entry("unknown", TrackCriteriaField, "nosuch", false),
		Entry("release sort of a track list", TrackCriteriaField, "albumyear", true),
		Entry("album column", AlbumCriteriaField, "album", true),
		Entry("track column on albums", AlbumCriteriaField, "title", false),
		Entry("album join table", AlbumCriteriaField, "composer_id", true),
		Entry("album tag", AlbumCriteriaField, "mood", true),
		Entry("album role", AlbumCriteriaField, "composer", true),
		Entry("artist column", ArtistCriteriaField, "artistname", true),
		Entry("mapped tag on artists", ArtistCriteriaField, "mood", false),
		Entry("role on artists", ArtistCriteriaField, "composer", false),
	)

	It("has SQL mappings for all non-tag/non-role criteria fields", func() {
		for _, name := range criteria.AllFieldNames() {
			info, ok := criteria.LookupField(name)
			Expect(ok).To(BeTrue(), "field %q registered but LookupField fails", name)
			if info.IsTag || info.IsRole {
				continue
			}
			_, hasSQLField := smartPlaylistFields[info.Name()]
			Expect(hasSQLField).To(BeTrue(), "criteria field %q (name=%q) has no entry in smartPlaylistFields", name, info.Name())
		}
	})

	It("declares a joinType matching the table each field selects from", func() {
		// Omitting the joinType still compiles, so without this the field would only fail at
		// refresh time with "no such column".
		joinByTable := map[string]smartPlaylistJoinType{
			"media_file":        smartPlaylistJoinNone,
			"annotation":        smartPlaylistJoinNone,
			"album":             smartPlaylistJoinAlbum,
			"album_annotation":  smartPlaylistJoinAlbumAnnotation,
			"artist_annotation": smartPlaylistJoinArtistAnnotation,
		}
		for name, field := range smartPlaylistFields {
			if field.expr == "" {
				continue
			}
			table, _, ok := strings.Cut(string(field.expr), ".")
			Expect(ok).To(BeTrue(), "field %q has expr %q with no table prefix", name, field.expr)
			want, known := joinByTable[table]
			Expect(known).To(BeTrue(), "field %q selects from unknown table %q", name, table)
			Expect(field.joinType).To(Equal(want), "field %q selects from %q but declares the wrong joinType", name, table)
		}
	})

	Describe("JSON condition merging", func() {
		It("merges multiple role conditions in an OR group into a single EXISTS", func() {
			expr := criteria.Any{
				criteria.Contains{"artist": "Beatles"},
				criteria.Contains{"artist": "Kraftwerk"},
				criteria.Contains{"artist": "Pink Floyd"},
			}
			sqlizer, err := newSmartPlaylistCriteria(criteria.Criteria{Expression: expr}).where()
			Expect(err).ToNot(HaveOccurred())

			sql, args, err := sqlizer.ToSQL()
			Expect(err).ToNot(HaveOccurred())
			Expect(sql).To(BeEquivalentTo("(exists (select 1 from media_file_artists mfa join artist on artist.id = mfa.artist_id where mfa.media_file_id = media_file.id and mfa.role = ? and (artist.name LIKE ? ESCAPE '\\' OR artist.name LIKE ? ESCAPE '\\' OR artist.name LIKE ? ESCAPE '\\')))"))
			Expect(args).To(HaveExactElements("artist", "%Beatles%", "%Kraftwerk%", "%Pink Floyd%"))
		})

		It("does not merge role conditions from different roles", func() {
			expr := criteria.Any{
				criteria.Contains{"artist": "Beatles"},
				criteria.Contains{"composer": "Lennon"},
			}
			sqlizer, err := newSmartPlaylistCriteria(criteria.Criteria{Expression: expr}).where()
			Expect(err).ToNot(HaveOccurred())

			sql, _, err := sqlizer.ToSQL()
			Expect(err).ToNot(HaveOccurred())
			Expect(sql).To(ContainSubstring("mfa.role = ?"))
			// Two separate EXISTS since roles differ
			Expect(strings.Count(string(sql), "exists")).To(Equal(2))
		})

		It("does not merge negated role conditions", func() {
			expr := criteria.Any{
				criteria.NotContains{"artist": "Beatles"},
				criteria.NotContains{"artist": "Kraftwerk"},
			}
			sqlizer, err := newSmartPlaylistCriteria(criteria.Criteria{Expression: expr}).where()
			Expect(err).ToNot(HaveOccurred())

			sql, _, err := sqlizer.ToSQL()
			Expect(err).ToNot(HaveOccurred())
			// Two separate "not exists" since they are negated
			Expect(strings.Count(string(sql), "not exists")).To(Equal(2))
		})

		It("batches large groups to avoid SQLite expression tree depth limit", func() {
			// Create jsonCondBatchSize + 1 conditions to trigger batching into 2 groups
			anyExprs := make(criteria.Any, jsonCondBatchSize+1)
			for i := range anyExprs {
				anyExprs[i] = criteria.Contains{"artist": fmt.Sprintf("Artist%d", i)}
			}
			sqlizer, err := newSmartPlaylistCriteria(criteria.Criteria{Expression: anyExprs}).where()
			Expect(err).ToNot(HaveOccurred())

			sql, args, err := sqlizer.ToSQL()
			Expect(err).ToNot(HaveOccurred())
			// Should produce 2 EXISTS subqueries (one batch of jsonCondBatchSize, one of 1)
			Expect(strings.Count(string(sql), "exists")).To(Equal(2))
			// First batch has jsonCondBatchSize patterns, second has 1 => total args:
			// 2 roles + (jsonCondBatchSize + 1) patterns
			Expect(args).To(HaveLen(2 + jsonCondBatchSize + 1))
		})

		It("merges role conditions while preserving non-role conditions", func() {
			expr := criteria.Any{
				criteria.Contains{"title": "Love"},
				criteria.Contains{"artist": "Beatles"},
				criteria.Contains{"artist": "Kraftwerk"},
			}
			sqlizer, err := newSmartPlaylistCriteria(criteria.Criteria{Expression: expr}).where()
			Expect(err).ToNot(HaveOccurred())

			sql, args, err := sqlizer.ToSQL()
			Expect(err).ToNot(HaveOccurred())
			Expect(sql).To(ContainSubstring("media_file.title LIKE ? ESCAPE '\\'"))
			Expect(sql).To(ContainSubstring("artist.name LIKE ? ESCAPE '\\' OR artist.name LIKE ? ESCAPE '\\'"))
			Expect(args).To(HaveExactElements("%Love%", "artist", "%Beatles%", "%Kraftwerk%"))
		})

		It("merges multiple tag conditions in an OR group into a single EXISTS", func() {
			expr := criteria.Any{
				criteria.Contains{"genre": "Rock"},
				criteria.Contains{"genre": "Metal"},
				criteria.Contains{"genre": "Punk"},
			}
			sqlizer, err := newSmartPlaylistCriteria(criteria.Criteria{Expression: expr}).where()
			Expect(err).ToNot(HaveOccurred())

			sql, args, err := sqlizer.ToSQL()
			Expect(err).ToNot(HaveOccurred())
			Expect(sql).To(BeEquivalentTo("(exists (select 1 from json_tree(media_file.tags, '$.genre') where key='value' and (value LIKE ? ESCAPE '\\' OR value LIKE ? ESCAPE '\\' OR value LIKE ? ESCAPE '\\')))"))
			Expect(args).To(HaveExactElements("%Rock%", "%Metal%", "%Punk%"))
		})

		It("keeps conditions on a tag's ids apart from conditions on its values", func() {
			expr := criteria.Any{
				criteria.Is{"mood_id": "x1"},
				criteria.Is{"mood_id": "x2"},
				criteria.Is{"mood": "calm"},
				criteria.Is{"mood": "dark"},
			}
			sqlizer, err := newSmartPlaylistCriteria(criteria.Criteria{Expression: expr}).where()
			Expect(err).ToNot(HaveOccurred())

			sql, args, err := sqlizer.ToSQL()
			Expect(err).ToNot(HaveOccurred())
			Expect(sql).To(BeEquivalentTo("(exists (select 1 from json_tree(media_file.tags, '$.mood') where key='id' and (value = ? OR value = ?)) OR " +
				"exists (select 1 from json_tree(media_file.tags, '$.mood') where key='value' and (value = ? OR value = ?)))"))
			Expect(args).To(HaveExactElements("x1", "x2", "calm", "dark"))
		})

		It("merges role and tag conditions independently", func() {
			expr := criteria.Any{
				criteria.Contains{"artist": "Beatles"},
				criteria.Contains{"artist": "Kraftwerk"},
				criteria.Contains{"genre": "Rock"},
				criteria.Contains{"genre": "Metal"},
			}
			sqlizer, err := newSmartPlaylistCriteria(criteria.Criteria{Expression: expr}).where()
			Expect(err).ToNot(HaveOccurred())

			sql, args, err := sqlizer.ToSQL()
			Expect(err).ToNot(HaveOccurred())
			// Two merged EXISTS: one for roles, one for tags
			Expect(strings.Count(string(sql), "exists")).To(Equal(2))
			Expect(sql).To(ContainSubstring("artist.name LIKE ? ESCAPE '\\' OR artist.name LIKE ? ESCAPE '\\'"))
			Expect(sql).To(ContainSubstring("value LIKE ? ESCAPE '\\' OR value LIKE ? ESCAPE '\\'"))
			Expect(args).To(HaveLen(2 + 2 + 1)) // 2 tag patterns + 2 role patterns + 1 role name
		})

		It("merges negated role conditions in an AND group into a single NOT EXISTS", func() {
			expr := criteria.All{
				criteria.IsNot{"artist": "Beatles"},
				criteria.IsNot{"artist": "Kraftwerk"},
			}
			sqlizer, err := newSmartPlaylistCriteria(criteria.Criteria{Expression: expr}).where()
			Expect(err).ToNot(HaveOccurred())

			sql, args, err := sqlizer.ToSQL()
			Expect(err).ToNot(HaveOccurred())
			// A single NOT EXISTS with both names ORed inside (De Morgan)
			Expect(strings.Count(string(sql), "not exists")).To(Equal(1))
			Expect(sql).To(ContainSubstring("artist.name = ? OR artist.name = ?"))
			Expect(args).To(HaveExactElements("artist", "Beatles", "Kraftwerk"))
		})

		It("merges negated tag conditions in an AND group into a single NOT EXISTS", func() {
			expr := criteria.All{
				criteria.NotContains{"genre": "Rock"},
				criteria.NotContains{"genre": "Metal"},
			}
			sqlizer, err := newSmartPlaylistCriteria(criteria.Criteria{Expression: expr}).where()
			Expect(err).ToNot(HaveOccurred())

			sql, args, err := sqlizer.ToSQL()
			Expect(err).ToNot(HaveOccurred())
			Expect(strings.Count(string(sql), "not exists")).To(Equal(1))
			Expect(sql).To(ContainSubstring("value LIKE ? ESCAPE '\\' OR value LIKE ? ESCAPE '\\'"))
			Expect(args).To(HaveExactElements("%Rock%", "%Metal%"))
		})

		It("does not merge a single negated condition with a positive one of the same role in AND", func() {
			// AND of mixed polarity must not be collapsed: NOT EXISTS(a) AND EXISTS(b)
			// is not equivalent to any single merged subquery.
			expr := criteria.All{
				criteria.Contains{"artist": "Beatles"},
				criteria.IsNot{"artist": "Kraftwerk"},
			}
			sqlizer, err := newSmartPlaylistCriteria(criteria.Criteria{Expression: expr}).where()
			Expect(err).ToNot(HaveOccurred())

			sql, _, err := sqlizer.ToSQL()
			Expect(err).ToNot(HaveOccurred())
			// One positive EXISTS and one negated NOT EXISTS, kept separate
			Expect(strings.Count(string(sql), "not exists")).To(Equal(1))
			Expect(strings.Count(string(sql), "exists")).To(Equal(2)) // "not exists" contains "exists"
		})

		It("does not merge negated conditions of different roles in AND", func() {
			expr := criteria.All{
				criteria.IsNot{"artist": "Beatles"},
				criteria.IsNot{"composer": "Lennon"},
			}
			sqlizer, err := newSmartPlaylistCriteria(criteria.Criteria{Expression: expr}).where()
			Expect(err).ToNot(HaveOccurred())

			sql, _, err := sqlizer.ToSQL()
			Expect(err).ToNot(HaveOccurred())
			Expect(strings.Count(string(sql), "not exists")).To(Equal(2))
		})
	})

	Describe("joins", func() {
		It("excludes sort-only joins from expression joins", func() {
			c := criteria.Criteria{Expression: criteria.All{criteria.Contains{"title": "love"}}, Sort: "albumRating"}
			cSQL := newSmartPlaylistCriteria(c)

			Expect(cSQL.expressionJoins()).To(Equal(smartPlaylistJoinNone))
			Expect(cSQL.requiredJoins().has(smartPlaylistJoinAlbumAnnotation)).To(BeTrue())
		})

		It("detects nested album and artist joins", func() {
			c := criteria.Criteria{Expression: criteria.All{
				criteria.Any{criteria.All{criteria.Is{"albumLoved": true}}},
				criteria.Any{criteria.Gt{"artistPlayCount": 10}},
			}}

			joins := newSmartPlaylistCriteria(c).requiredJoins()
			Expect(joins.has(smartPlaylistJoinAlbumAnnotation)).To(BeTrue())
			Expect(joins.has(smartPlaylistJoinArtistAnnotation)).To(BeTrue())
		})

		It("detects join types from sort fields with direction prefixes", func() {
			c := criteria.Criteria{Expression: criteria.All{criteria.Contains{"title": "love"}}, Sort: "-artistRating"}

			Expect(newSmartPlaylistCriteria(c).requiredJoins().has(smartPlaylistJoinArtistAnnotation)).To(BeTrue())
		})

		It("keeps a sort-only album join out of the expression joins", func() {
			c := criteria.Criteria{Expression: criteria.All{criteria.Contains{"title": "love"}}, Sort: "-albumDateAdded"}
			cSQL := newSmartPlaylistCriteria(c)

			Expect(cSQL.expressionJoins()).To(Equal(smartPlaylistJoinNone))
			Expect(cSQL.requiredJoins().has(smartPlaylistJoinAlbum)).To(BeTrue())
		})

		It("distinguishes the album join from the album annotation join", func() {
			c := criteria.Criteria{Expression: criteria.All{criteria.Gt{"albumRating": 3}}}
			joins := newSmartPlaylistCriteria(c).requiredJoins()

			Expect(joins.has(smartPlaylistJoinAlbumAnnotation)).To(BeTrue())
			Expect(joins.has(smartPlaylistJoinAlbum)).To(BeFalse())
		})
	})
})

var _ = Describe("Smart playlist sort order", func() {
	const marker = "criteria-sort-spec"
	var ctx context.Context
	var mfRepo model.MediaFileRepository
	var plsRepo model.PlaylistRepository

	BeforeEach(func() {
		ctx = request.WithUser(log.NewContext(GinkgoT().Context()), model.User{ID: "userid", UserName: "userid", IsAdmin: true})
		criteria.AddRoles([]string{"artist", "albumartist"})
		mfRepo = newSQLStore(testDB()).MediaFile()
		plsRepo = newSQLStore(testDB()).Playlist()
	})

	put := func(tracks ...model.MediaFile) {
		for _, t := range tracks {
			t = mf(t)
			t.Comment = marker
			t.Path = "criteria-sort/" + t.ID + ".mp3"
			Expect(mfRepo.Put(ctx, &t)).To(Succeed())
			DeferCleanup(func() { _ = mfRepo.Delete(ctx, t.ID) })
		}
	}

	refresh := func(sort string, extra ...criteria.Expression) model.PlaylistTracks {
		rules := &criteria.Criteria{Expression: append(criteria.All{criteria.Is{"comment": marker}}, extra...), Sort: sort}
		pls := model.Playlist{Name: "Sort spec", OwnerID: "userid", Rules: rules}
		Expect(plsRepo.Put(ctx, &pls)).To(Succeed())
		DeferCleanup(func() { _ = plsRepo.Delete(ctx, pls.ID) })
		loaded, err := plsRepo.GetWithTracks(ctx, pls.ID, true, false)
		Expect(err).ToNot(HaveOccurred())
		return loaded.Tracks
	}

	titlesOf := func(tracks model.PlaylistTracks) []string {
		return slice.Map(tracks, func(t model.PlaylistTrack) string { return t.Title })
	}
	idsOf := func(tracks model.PlaylistTracks) []string {
		return slice.Map(tracks, func(t model.PlaylistTrack) string { return t.MediaFileID })
	}
	albumTrackOf := func(tracks model.PlaylistTracks) []string {
		return slice.Map(tracks, func(t model.PlaylistTrack) string { return fmt.Sprintf("%s/%d", t.Album, t.TrackNumber) })
	}

	It("sorts by title using the order title", func() {
		put(model.MediaFile{ID: "sort-apple", Title: "apple", OrderTitle: "apple"},
			model.MediaFile{ID: "sort-banana", Title: "banana", OrderTitle: "aardvark"})
		Expect(titlesOf(refresh("title"))).To(Equal([]string{"banana", "apple"}))
	})

	It("reverses every column of an album sort", func() {
		put(model.MediaFile{ID: "sort-a1", Title: "a1", Album: "A", OrderAlbumName: "a", AlbumID: "sort-al-a", TrackNumber: 1},
			model.MediaFile{ID: "sort-a2", Title: "a2", Album: "A", OrderAlbumName: "a", AlbumID: "sort-al-a", TrackNumber: 2},
			model.MediaFile{ID: "sort-b1", Title: "b1", Album: "B", OrderAlbumName: "b", AlbumID: "sort-al-b", TrackNumber: 1},
			model.MediaFile{ID: "sort-b2", Title: "b2", Album: "B", OrderAlbumName: "b", AlbumID: "sort-al-b", TrackNumber: 2})
		Expect(albumTrackOf(refresh("-album"))).To(Equal([]string{"B/2", "B/1", "A/2", "A/1"}))
	})

	It("lets a later key break the ties of a multi-column key", func() {
		now := time.Now()
		put(model.MediaFile{ID: "sort-z", Title: "a", OrderTitle: "a", Album: "A", OrderAlbumName: "a", AlbumID: "sort-al", TrackNumber: 1, CreatedAt: now},
			model.MediaFile{ID: "sort-b", Title: "b", OrderTitle: "b", Album: "A", OrderAlbumName: "a", AlbumID: "sort-al", TrackNumber: 2, CreatedAt: now})
		Expect(titlesOf(refresh("album,-title"))).To(Equal([]string{"b", "a"}))
		Expect(titlesOf(refresh("dateadded,title"))).To(Equal([]string{"a", "b"}))
	})

	It("sorts dateadded by RecentlyAddedBy", func() {
		conf.Update(func(c *conf.Options) { c.RecentlyAddedBy = consts.RecentlyAddedByModTime })
		now := time.Now()
		put(model.MediaFile{ID: "t1", Title: "t1", CreatedAt: now, UpdatedAt: now.Add(-2 * time.Hour)},
			model.MediaFile{ID: "t2", Title: "t2", CreatedAt: now.Add(-time.Hour), UpdatedAt: now.Add(-time.Hour)})
		Expect(idsOf(refresh("dateadded"))).To(Equal([]string{"t1", "t2"}))
	})

	It("follows sort tags when PreferSortTags is on", func() {
		conf.Update(func(c *conf.Options) { c.PreferSortTags = true })
		put(model.MediaFile{ID: "sort-apple", Title: "apple", OrderTitle: "apple"},
			model.MediaFile{ID: "sort-banana", Title: "banana", OrderTitle: "banana", SortTitle: "aardvark"})
		Expect(titlesOf(refresh("title"))).To(Equal([]string{"banana", "apple"}))
	})

	It("sorts by album artist when the album table is joined too", func() {
		put(model.MediaFile{ID: "sort-x", Title: "x", OrderAlbumArtistName: "zed"},
			model.MediaFile{ID: "sort-y", Title: "y", OrderAlbumArtistName: "abe"})
		Expect(titlesOf(refresh("albumartist,albumdateadded"))).To(Equal([]string{"y", "x"}))
	})
})
