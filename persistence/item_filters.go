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

// ByArtistID matches items where the artist (an id or a slice of ids) has any of the given roles
// (any role when empty). Semi-joins <table>_artists; json_tree over the JSON is far slower at scale.
func (f itemFilters) ByArtistID(artistID any, roles ...model.Role) Sqlizer {
	return Expr(f.table+".id IN (?)", f.withArtist(artistID, roles))
}

// NotByArtistID is the negation of ByArtistID.
func (f itemFilters) NotByArtistID(artistID any, roles ...model.Role) Sqlizer {
	return Expr(f.table+".id NOT IN (?)", f.withArtist(artistID, roles))
}

func (f itemFilters) withArtist(artistID any, roles []model.Role) SelectBuilder {
	sel := Select(f.table + "_id").From(f.table + "_artists").Where(Eq{"artist_id": artistID})
	if len(roles) > 0 {
		sel = sel.Where(Eq{"role": slice.Map(roles, model.Role.String)})
	}
	return sel
}

// ByGenreID matches items tagged with any of the given genre tag ids (an id or a slice of ids).
func (f itemFilters) ByGenreID(tagIDs any) Sqlizer {
	return Expr(f.table+".id IN (?)", Select(f.table+"_id").From(f.table+"_tags").Where(Eq{"tag_id": tagIDs}))
}

// ByGenreName matches by genre name (Subsonic passes a name, not an id), resolved through the tag
// dictionary, which is uniquely indexed on (tag_name, tag_value).
func (f itemFilters) ByGenreName(genre string) Sqlizer {
	sub := Select("jt." + f.table + "_id").From(f.table + "_tags jt").
		Join("tag on tag.id = jt.tag_id").
		Where(And{Eq{"tag.tag_name": "genre"}, Like{"tag.tag_value": genre}})
	return Expr(f.table+".id IN (?)", sub)
}
