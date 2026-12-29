package persistence

import (
	"slices"

	. "github.com/navidrome/navidrome/db/sqlb"
)

// trackScope tells which tracks the base of a groupQuery lists, so visible can pick a condition that an index covers.
type trackScope int

const (
	// someTracks means that base has a filter, or does not list tracks.
	someTracks trackScope = iota
	// libraryTracks means that base has every visible track of the user's libraries.
	libraryTracks
	// allTracks means that base has every track, even the missing ones.
	allTracks
)

// statsFields are the fields in the media_file_stats index.
var statsFields = []string{"codec", "duration", "size", "year"}

// visible leaves out the missing tracks. It takes the fields to read, if the query reads nothing else.
func (q groupQuery) visible(fields ...string) SelectBuilder {
	uncovered := func(field string) bool { return !slices.Contains(statsFields, field) }
	switch {
	case q.scope != someTracks && len(fields) > 0 && !slices.ContainsFunc(fields, uncovered):
		// SQLite uses the media_file_stats index only for this exact condition.
		return q.base.Where(Expr("NOT media_file.missing"))
	case q.scope == allTracks:
		// Excluding missing rows by rowid lets SQLite scan single-column covering indexes (channels, bit rate, etc.).
		return q.base.Where(Expr("media_file.rowid NOT IN (SELECT rowid FROM media_file WHERE missing = 1)"))
	}
	return q.base
}

// narrow adds a filter, so visible stops picking conditions that suit a whole library.
func (q groupQuery) narrow(filter Sqlizer) groupQuery {
	q.base, q.scope = q.visible().Where(filter), someTracks
	return q
}
