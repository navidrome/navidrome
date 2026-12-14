package persistence

import (
	. "github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/utils/slice"
)

// itemFilters builds filters for a table whose rows have artists and tags. Use AlbumFilters to
// query albums and SongFilters to query media files.
type itemFilters struct{ table SQL }

var (
	AlbumFilters = itemFilters{"album"}
	SongFilters  = itemFilters{"media_file"}
)

// ByArtistID matches items where the artist has any of the given roles (any role when empty).
func (f itemFilters) ByArtistID(artistID string, roles ...model.Role) Sqlizer {
	return f.ByArtistIDs([]string{artistID}, roles...)
}

// ByArtistIDs is ByArtistID for items with at least one of the artists.
func (f itemFilters) ByArtistIDs(artistIDs []string, roles ...model.Role) Sqlizer {
	return Expr(f.table+".id IN (?)", f.withArtists(artistIDs, roles))
}

// NotByArtistIDs is the negation of ByArtistIDs.
func (f itemFilters) NotByArtistIDs(artistIDs []string, roles ...model.Role) Sqlizer {
	return Expr(f.table+".id NOT IN (?)", f.withArtists(artistIDs, roles))
}

// withArtists reads <table>_artists, because json_tree over the participants JSON is far slower at scale.
func (f itemFilters) withArtists(artistIDs []string, roles []model.Role) SelectBuilder {
	sel := Select(f.table + "_id").From(f.table + "_artists").Where(Eq{"artist_id": artistIDs})
	if len(roles) > 0 {
		sel = sel.Where(Eq{"role": slice.Map(roles, model.Role.String)})
	}
	return sel
}

func (f itemFilters) withArtistMBIDs(ids []string) SelectBuilder {
	return Select(f.table + "_id").From(f.table + "_artists").
		Join("artist on artist.id = " + f.table + "_artists.artist_id").
		Where(Eq{"artist.mbz_artist_id collate nocase": ids})
}

// ByGenreIDs matches items tagged with any of the given genre tag ids.
func (f itemFilters) ByGenreIDs(tagIDs ...string) Sqlizer {
	return Expr(f.table+".id IN (?)", f.withGenres(tagIDs))
}

func (f itemFilters) withGenres(tagIDs []string) SelectBuilder {
	return Select(f.table + "_id").From(f.table + "_tags").Where(Eq{"tag_id": tagIDs})
}

// ByGenreName matches by genre name (Subsonic passes a name, not an id), resolved through the tag
// dictionary, which is uniquely indexed on (tag_name, tag_value).
func (f itemFilters) ByGenreName(genre string) Sqlizer {
	sub := Select("jt." + f.table + "_id").From(f.table + "_tags jt").
		Join("tag on tag.id = jt.tag_id").
		Where(And{Eq{"tag.tag_name": "genre"}, Like{"tag.tag_value": genre}})
	return Expr(f.table+".id IN (?)", sub)
}
