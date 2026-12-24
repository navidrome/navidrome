package persistence

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"regexp"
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
	"github.com/navidrome/navidrome/utils/gg"
	"golang.org/x/text/unicode/norm"
)

type smartPlaylistJoinType int

const (
	smartPlaylistJoinNone            smartPlaylistJoinType = 0
	smartPlaylistJoinAlbumAnnotation smartPlaylistJoinType = 1 << iota
	smartPlaylistJoinArtistAnnotation
	smartPlaylistJoinAlbum
)

func (j smartPlaylistJoinType) has(other smartPlaylistJoinType) bool {
	return j&other != 0
}

type smartPlaylistField struct {
	expr            sqlb.SQL
	order           sqlb.SQL
	sortKey         string // a key of the entity's sorts, so the field sorts like the entity's list
	joinType        smartPlaylistJoinType
	emptyValues     []string // additional values that encode "missing" for string columns (e.g. '[]' for lyrics)
	coalesceDefault any      // missing-row default for a nullable annotation column; nil = none. See annotationCond.
	lowercase       bool     // the column is stored lowercase, so string operands match in any case
	// members selects the ids of the tracks linked to any of ids, for a field kept in a join table.
	members func(ids []string) sqlb.SelectBuilder
	artists bool // members reads the <table>_artists table
}

// criteriaEntity is what the criteria SQL needs to know about the table it filters and sorts.
type criteriaEntity struct {
	table              sqlb.SQL // also the annotation item_type
	fields             map[string]smartPlaylistField
	sorts              func() map[string]sqlb.SQL // the table shared with the entity's repository
	defaultSort        string
	hiddenArtist       string // the artist id that role subqueries skip
	columnsOnly        bool   // resolves names only to its own columns, never to tags or roles
	participantFilters bool
}

var (
	trackEntity  = criteriaEntity{table: "media_file", fields: smartPlaylistFields, sorts: mediaFileSorts, defaultSort: "title"}
	albumEntity  = criteriaEntity{table: "album", fields: albumCriteriaFields, sorts: albumSorts, defaultSort: "album"}
	artistEntity = criteriaEntity{table: "artist", fields: artistCriteriaFields, defaultSort: "artistname", columnsOnly: true}
)

type smartPlaylistCriteria struct {
	criteria.Criteria
	owner  model.User
	entity criteriaEntity
}

func newSmartPlaylistCriteria(c criteria.Criteria, opts ...func(*smartPlaylistCriteria)) smartPlaylistCriteria {
	cSQL := smartPlaylistCriteria{Criteria: c, entity: trackEntity}
	for _, opt := range opts {
		opt(&cSQL)
	}
	if cSQL.Sort == "" {
		cSQL.Sort = cSQL.entity.defaultSort
	}
	if c.HideUnknownArtist {
		cSQL.entity.hiddenArtist = consts.UnknownArtistID
	}
	return cSQL
}

// repeatedStars matches a run of *, which FTS5 always rejects as a syntax error.
var repeatedStars = regexp.MustCompile(`\*{2,}`)

// withText keeps the rows that match Text as search3 matches it, but runs a one-letter text too. Text with no words
// keeps every row.
func (c smartPlaylistCriteria) withText(sq sqlb.SelectBuilder) sqlb.SelectBuilder {
	text := searchText(c.Text)
	if text == "" {
		return sq
	}
	switch match := getSearchStrategy(c.entity.table, text).(type) {
	case nil:
		return sq
	case *ftsSearch:
		// Collapse stars in the final expression, after quotes are paired: search3 still sends them as typed.
		fixed := *match
		fixed.matchExpr = repeatedStars.ReplaceAllString(match.matchExpr, "*")
		return sq.Where(&fixed)
	default:
		return sq.Where(match)
	}
}

// whereCriteria adds the criteria and text filter, and leaves out missing items unless the criteria name the missing
// field.
func whereCriteria(sq sqlb.SelectBuilder, cSQL smartPlaylistCriteria, sort []criteria.SortField) (sqlb.SelectBuilder, error) {
	sq = cSQL.withText(sq)
	cSQL.entity.participantFilters = true
	cond, err := cSQL.where()
	if err != nil {
		return sq, err
	}
	if cSQL.names("missing") {
		return sq.Where(cond), nil
	}
	// Match the partial index for visible tracks in title order.
	if cSQL.entity.table == "media_file" && len(sort) > 0 && sort[0].Field == "title" {
		return sq.Where(sqlb.Expr("media_file.missing IS 0")).Where(cond), nil
	}
	// The unary + stops SQLite from picking the (missing, library_id, ...) index, which can't return the sort order.
	return sq.Where(sqlb.And{sqlb.Eq{"+" + cSQL.entity.table + ".missing": false}, cond}), nil
}

func withSmartPlaylistOwner(owner model.User) func(*smartPlaylistCriteria) {
	return func(c *smartPlaylistCriteria) {
		c.owner = owner
	}
}

func (*mediaFileRepository) HasCriteriaField(name string) bool { return trackEntity.knows(name) }

func (*albumRepository) HasCriteriaField(name string) bool { return albumEntity.knows(name) }

func (*artistRepository) HasCriteriaField(name string) bool { return artistEntity.knows(name) }

func (e criteriaEntity) lookupField(name string) (criteria.FieldInfo, bool) {
	key := strings.ToLower(name)
	if e.columnsOnly || (e.table == "media_file" && (key == "albumyear" || key == "albumadded")) {
		_, ok := e.fields[key]
		return criteria.ColumnField(key), ok
	}
	if e.participantFilters {
		if key == "mbz.artist_ids" {
			return criteria.ColumnField(key), true
		}
		if role, ok := strings.CutSuffix(key, ".subrole"); ok {
			_, known := model.AllRoles[role]
			info := criteria.ColumnField(key)
			info.IsRole = true
			return info, known
		}
	}
	return criteria.LookupField(name)
}

func (e criteriaEntity) knows(name string) bool {
	e.participantFilters = true
	info, ok := e.lookupField(name)
	if !ok {
		return false
	}
	if info.IsTag {
		_, err := sqlb.JSONPath(info.Name())
		return err == nil
	}
	_, ok = e.fields[info.Name()]
	return ok || info.IsRole
}

func withCriteriaEntity(e criteriaEntity) func(*smartPlaylistCriteria) {
	return func(c *smartPlaylistCriteria) {
		c.entity = e
	}
}

var smartPlaylistFields = map[string]smartPlaylistField{
	"id":                   {expr: "media_file.id"},
	"title":                {expr: "media_file.title", sortKey: "title"},
	"album":                {expr: "media_file.album", sortKey: "album"},
	"artist":               {sortKey: "artist"},
	"albumartist":          {sortKey: "album_artist"},
	"hascoverart":          {expr: "media_file.has_cover_art"},
	"tracknumber":          {expr: "media_file.track_number"},
	"discnumber":           {expr: "media_file.disc_number"},
	"year":                 {expr: "media_file.year"},
	"date":                 {expr: "media_file.date"},
	"originalyear":         {expr: "media_file.original_year"},
	"originaldate":         {expr: "media_file.original_date"},
	"releaseyear":          {expr: "media_file.release_year"},
	"releasedate":          {expr: "media_file.release_date"},
	"size":                 {expr: "media_file.size"},
	"compilation":          {expr: "media_file.compilation"},
	"missing":              {expr: "media_file.missing"},
	"explicitstatus":       {expr: "media_file.explicit_status"},
	"dateadded":            {expr: "media_file.created_at", sortKey: "recently_added"},
	"datemodified":         {expr: "media_file.updated_at"},
	"discsubtitle":         {expr: "media_file.disc_subtitle"},
	"comment":              {expr: "media_file.comment"},
	"lyrics":               {expr: "media_file.lyrics", emptyValues: []string{"[]"}},
	"haslyrics":            {expr: "media_file.lyrics"},                  // replaced in fieldFor
	"lyricstiming":         {expr: "media_file.lyrics", lowercase: true}, // replaced in fieldFor
	"sorttitle":            {expr: "media_file.sort_title"},
	"sortalbum":            {expr: "media_file.sort_album_name"},
	"sortartist":           {expr: "media_file.sort_artist_name"},
	"sortalbumartist":      {expr: "media_file.sort_album_artist_name"},
	"albumcomment":         {expr: "media_file.mbz_album_comment"},
	"catalognumber":        {expr: "media_file.catalog_num"},
	"filepath":             {expr: "media_file.path"},
	"filetype":             {expr: "media_file.suffix"},
	"codec":                {expr: "media_file.codec", lowercase: true},
	"duration":             {expr: "media_file.duration"},
	"bitrate":              {expr: "media_file.bit_rate"},
	"bitdepth":             {expr: "media_file.bit_depth"},
	"samplerate":           {expr: "media_file.sample_rate"},
	"bpm":                  {expr: "media_file.bpm"},
	"channels":             {expr: "media_file.channels"},
	"loved":                {expr: "annotation.starred", coalesceDefault: false},
	"dateloved":            {expr: "annotation.starred_at"},
	"lastplayed":           {expr: "annotation.play_date"},
	"daterated":            {expr: "annotation.rated_at"},
	"playcount":            {expr: "annotation.play_count", coalesceDefault: 0},
	"rating":               {expr: "annotation.rating", coalesceDefault: 0},
	"averagerating":        {expr: "media_file.average_rating"},
	"albumrating":          {expr: "album_annotation.rating", coalesceDefault: 0, joinType: smartPlaylistJoinAlbumAnnotation},
	"albumloved":           {expr: "album_annotation.starred", coalesceDefault: false, joinType: smartPlaylistJoinAlbumAnnotation},
	"albumplaycount":       {expr: "album_annotation.play_count", coalesceDefault: 0, joinType: smartPlaylistJoinAlbumAnnotation},
	"albumlastplayed":      {expr: "album_annotation.play_date", joinType: smartPlaylistJoinAlbumAnnotation},
	"albumdateloved":       {expr: "album_annotation.starred_at", joinType: smartPlaylistJoinAlbumAnnotation},
	"albumdaterated":       {expr: "album_annotation.rated_at", joinType: smartPlaylistJoinAlbumAnnotation},
	"albumyear":            {expr: "album.max_year", joinType: smartPlaylistJoinAlbum},
	"albumadded":           {expr: "album.created_at", joinType: smartPlaylistJoinAlbum},
	"albumdateadded":       {expr: "album.created_at", joinType: smartPlaylistJoinAlbum},
	"albumdatemodified":    {expr: "album.updated_at", joinType: smartPlaylistJoinAlbum},
	"albumduration":        {expr: "album.duration", joinType: smartPlaylistJoinAlbum},
	"albumsongcount":       {expr: "album.song_count", joinType: smartPlaylistJoinAlbum},
	"albumsize":            {expr: "album.size", joinType: smartPlaylistJoinAlbum},
	"artistrating":         {expr: "artist_annotation.rating", coalesceDefault: 0, joinType: smartPlaylistJoinArtistAnnotation},
	"artistloved":          {expr: "artist_annotation.starred", coalesceDefault: false, joinType: smartPlaylistJoinArtistAnnotation},
	"artistplaycount":      {expr: "artist_annotation.play_count", coalesceDefault: 0, joinType: smartPlaylistJoinArtistAnnotation},
	"artistlastplayed":     {expr: "artist_annotation.play_date", joinType: smartPlaylistJoinArtistAnnotation},
	"artistdateloved":      {expr: "artist_annotation.starred_at", joinType: smartPlaylistJoinArtistAnnotation},
	"artistdaterated":      {expr: "artist_annotation.rated_at", joinType: smartPlaylistJoinArtistAnnotation},
	"mbz_album_id":         {expr: "media_file.mbz_album_id"},
	"mbz_album_artist_id":  {expr: "media_file.mbz_album_artist_id"},
	"mbz_artist_id":        {expr: "media_file.mbz_artist_id"},
	"mbz_recording_id":     {expr: "media_file.mbz_recording_id"},
	"mbz_release_track_id": {expr: "media_file.mbz_release_track_id"},
	"mbz_release_group_id": {expr: "media_file.mbz_release_group_id"},
	"rgalbumgain":          {expr: "media_file.rg_album_gain"},
	"rgalbumpeak":          {expr: "media_file.rg_album_peak"},
	"rgtrackgain":          {expr: "media_file.rg_track_gain"},
	"rgtrackpeak":          {expr: "media_file.rg_track_peak"},
	"library_id":           {expr: "media_file.library_id"},
	"album_id":             {expr: "media_file.album_id"},
	"genre_id":             {members: SongFilters.withGenres},
	"mbz.artist_ids":       {members: SongFilters.withArtistMBIDs, artists: true},
	"random":               {order: "random()"},
}

// albumCriteriaFields has no annotation fields yet. Tags and roles need no entry: they read album.tags and album_artists.
var albumCriteriaFields = map[string]smartPlaylistField{
	"id":    {expr: "album.id"},
	"album": {expr: "album.name", sortKey: "name"},
	// Not the album_artist sort, which puts compilations last and, before another key, sorts by nothing else.
	"albumartist":          {order: "order_album_artist_name, order_album_name"},
	"year":                 {expr: "album.max_year"},
	"date":                 {expr: "album.date"},
	"originaldate":         {expr: "album.original_date"},
	"releasedate":          {expr: "album.release_date"},
	"size":                 {expr: "album.size"},
	"compilation":          {expr: "album.compilation"},
	"missing":              {expr: "album.missing"},
	"explicitstatus":       {expr: "album.explicit_status"},
	"duration":             {expr: "album.duration"},
	"albumsongcount":       {expr: "album.song_count"},
	"dateadded":            {expr: "album.created_at", sortKey: "recently_added"},
	"datemodified":         {expr: "album.updated_at"},
	"mbz_album_id":         {expr: "album.mbz_album_id"},
	"mbz_release_group_id": {expr: "album.mbz_release_group_id"},
	"rgalbumgain":          {expr: "album.rg_album_gain"},
	"rgalbumpeak":          {expr: "album.rg_album_peak"},
	"library_id":           {expr: "album.library_id"},
	"genre_id":             {members: AlbumFilters.withGenres},
	"mbz.artist_ids":       {members: AlbumFilters.withArtistMBIDs, artists: true},
	"random":               {order: "random()"},
}

var artistCriteriaFields = map[string]smartPlaylistField{
	"id":               {expr: "artist.id"},
	"artistname":       {expr: "artist.name", order: "order_artist_name"},
	"artistrole":       {order: artistRoleOrder("")},
	"library_id":       {expr: "library_artist.library_id"},
	"artistsongcount":  {expr: artistCount("total", "m")},
	"artistalbumcount": {expr: artistCount("total", "r")},
	"dateadded":        {expr: "artist.created_at"},
	"datemodified":     {expr: "artist.updated_at"},
	"missing":          {expr: "artist.missing"},
	"mbz_artist_id":    {expr: "artist.mbz_artist_id"},
	"sortartist":       {expr: "artist.sort_artist_name"},
	"random":           {order: "random()"},
}

func init() {
	for _, role := range model.AllRoles {
		smartPlaylistFields[role.String()+"_id"] = smartPlaylistField{members: withArtistRole(SongFilters, role), artists: true}
		albumCriteriaFields[role.String()+"_id"] = smartPlaylistField{members: withArtistRole(AlbumFilters, role), artists: true}
	}
}

func withArtistRole(f itemFilters, role model.Role) func([]string) sqlb.SelectBuilder {
	return func(ids []string) sqlb.SelectBuilder { return f.withArtists(ids, []model.Role{role}) }
}

// normalizedAlbumPlayCount matches the count the album list reports. The CAST keeps INTEGER
// affinity, so a quoted threshold ("gt": {"albumPlayCount": "0"}) compares as a number, not TEXT.
var normalizedAlbumPlayCount sqlb.SQL = "cast(" + normalizedAlbumPlayCountExpr("album_annotation.play_count", "album") + " as integer)"

// namedAlbumValue keeps placeholder albums in the same null group regardless of their metadata.
func namedAlbumValue(expr sqlb.SQL) sqlb.SQL {
	return "(CASE WHEN media_file.album != '" + consts.UnknownAlbum + "' THEN " + expr + " END)"
}

// lyricsTiming is empty for a track without lyrics. The patterns can't match inside the lyrics text, where JSON
// escapes the quotes. A join with folder would make unqualified columns ambiguous.
const lyricsTiming sqlb.SQL = `LYRICS_TIMING(media_file.path,
	COALESCE((SELECT folder.lyrics_files FROM folder WHERE folder.id = media_file.folder_id), '{}'),
	CASE WHEN media_file.lyrics IN ('', '[]') THEN ''
		WHEN instr(media_file.lyrics, '"cue":[') > 0 THEN 'word'
		WHEN instr(media_file.lyrics, '"synced":true') > 0 THEN 'line'
		ELSE 'plain' END)`

// fieldFor resolves the fields whose SQL value is computed or depends on server configuration.
func (e criteriaEntity) fieldFor(name string) (smartPlaylistField, bool) {
	field, ok := e.fields[name]
	if ok && name == "albumplaycount" && conf.Server().AlbumPlayCountMode == consts.AlbumPlayCountModeNormalized {
		field.expr = normalizedAlbumPlayCount
		field.joinType |= smartPlaylistJoinAlbum
	}
	switch name {
	case "albumyear":
		field.expr = namedAlbumValue(field.expr)
	case "albumadded":
		field.expr = namedAlbumValue(recentlyAddedColumn("album"))
	case "lyricstiming":
		field.expr = lyricsTiming
	case "haslyrics":
		field.expr = "(" + lyricsTiming + " <> '')"
	}
	if field.sortKey == "recently_added" {
		field.expr = recentlyAddedColumn(e.table)
	}
	return field, ok
}

func (c smartPlaylistCriteria) where() (sqlb.Sqlizer, error) {
	if c.Expression == nil {
		return sqlb.Expr("1 = 1"), nil
	}
	return c.exprSQL(c.Expression)
}

func (c smartPlaylistCriteria) exprSQL(expr criteria.Expression) (sqlb.Sqlizer, error) {
	switch e := expr.(type) {
	case *criteria.Credit:
		return c.creditSQL(e)
	case criteria.All:
		and := sqlb.And{}
		for _, child := range e {
			cond, err := c.exprSQL(child)
			if err != nil {
				return nil, err
			}
			and = append(and, cond)
		}
		return mergeNegatedJsonConds(and), nil
	case criteria.Any:
		or := sqlb.Or{}
		for _, child := range e {
			cond, err := c.exprSQL(child)
			if err != nil {
				return nil, err
			}
			or = append(or, cond)
		}
		return mergeJsonConds(or), nil
	case criteria.Is:
		if expr, ok := c.memberExpr(e, false); ok {
			return expr, nil
		}
		return c.entity.comparisonExpr(e, cmpEq)
	case criteria.IsNot:
		if expr, ok := c.memberExpr(e, true); ok {
			return expr, nil
		}
		return c.entity.isNotExpr(e)
	case criteria.Gt:
		return c.entity.comparisonExpr(e, cmpGt)
	case criteria.Lt:
		return c.entity.comparisonExpr(e, cmpLt)
	case criteria.Before:
		return c.entity.comparisonExpr(e, cmpLt)
	case criteria.After:
		return c.entity.comparisonExpr(e, cmpGt)
	case criteria.Contains:
		return c.entity.likeExpr(e, "%%%v%%", false)
	case criteria.NotContains:
		return c.entity.likeExpr(e, "%%%v%%", true)
	case criteria.StartsWith:
		return c.entity.likeExpr(e, "%v%%", false)
	case criteria.EndsWith:
		return c.entity.likeExpr(e, "%%%v", false)
	case criteria.InTheRange:
		return c.entity.rangeExpr(e)
	case criteria.InTheLast:
		return c.entity.periodExpr(e, false)
	case criteria.NotInTheLast:
		return c.entity.periodExpr(e, true)
	case criteria.InPlaylist:
		return c.inList(e, false)
	case criteria.NotInPlaylist:
		return c.inList(e, true)
	case criteria.IsMissing:
		return c.entity.missingExpr(e, true)
	case criteria.IsPresent:
		return c.entity.missingExpr(e, false)
	default:
		return nil, fmt.Errorf("unknown criteria expression type %T", expr)
	}
}

func (c smartPlaylistCriteria) creditSQL(credit *criteria.Credit) (sqlb.Sqlizer, error) {
	if len(credit.Filters) == 1 {
		return c.exprSQL(credit.Filters[0])
	}
	role, table := credit.Role, c.entity.table
	row := smartPlaylistCriteria{entity: criteriaEntity{columnsOnly: true, fields: map[string]smartPlaylistField{
		role + "_id":      {expr: "credit.artist_id"},
		role:              {expr: "artist.name"},
		role + ".subrole": {expr: "nullif(credit.sub_role, '')"},
	}}}
	matches := sqlb.Select("credit." + table + "_id").From(table + "_artists credit").
		Join("artist ON artist.id = credit.artist_id").Where(sqlb.Eq{"credit.role": role})
	if c.entity.hiddenArtist != "" {
		matches = matches.Where(sqlb.NotEq{"credit.artist_id": c.entity.hiddenArtist, "artist.name": consts.UnknownArtist})
	}
	var withoutCredit sqlb.And
	for _, terms := range credit.Filters {
		anyMatch, exclusions, err := c.creditTerms(row, terms)
		if err != nil {
			return nil, err
		}
		matches = matches.Where(anyMatch)
		if len(exclusions) > 0 {
			withoutCredit = append(withoutCredit, exclusions)
		}
	}
	if len(withoutCredit) == 0 {
		return sqlb.Expr(table+".id IN (?)", matches), nil
	}
	// Exclusions refer to the outer item, so restrict the correlated lookup to its own credits.
	matches = matches.Where(sqlb.Expr("credit." + table + "_id = " + table + ".id"))
	exists := sqlb.Expr("EXISTS (?)", matches)
	// If every field has a satisfied negative alternative, even an uncredited item can match.
	if len(withoutCredit) == len(credit.Filters) {
		return sqlb.Or{withoutCredit, exists}, nil
	}
	return exists, nil
}

func (c smartPlaylistCriteria) creditTerms(row smartPlaylistCriteria, terms criteria.Any) (sqlb.Or, sqlb.Or, error) {
	var matches, exclusions sqlb.Or
	for _, term := range terms {
		// An exclusion rejects the whole item if any credit has the excluded value.
		_, negative := term.(criteria.IsNot)
		scope := row
		if negative {
			scope = c
		}
		cond, err := scope.exprSQL(term)
		if err != nil {
			return nil, nil, err
		}
		matches = append(matches, cond)
		if negative {
			exclusions = append(exclusions, cond)
		}
	}
	return matches, exclusions, nil
}

// memberExpr matches the items linked to any of the values of a field with members.
func (c smartPlaylistCriteria) memberExpr(values map[string]any, negate bool) (sqlb.Sqlizer, bool) {
	e := c.entity
	_, value, info, ok := e.singleField(values)
	if !ok {
		return nil, false
	}
	f, _ := e.fieldFor(info.Name())
	if f.members == nil {
		return nil, false
	}
	members := f.members(restValues(value))
	if info.Name() == "mbz.artist_ids" {
		members = applyArtistLibraryFilter(c.owner, members)
		if e.hiddenArtist != "" {
			members = members.Where(sqlb.NotEq{"artist.name": consts.UnknownArtist})
		}
	}
	if f.artists && e.hiddenArtist != "" {
		members = members.Where(sqlb.NotEq{e.table + "_artists.artist_id": e.hiddenArtist})
	}
	return sqlb.Expr(e.table+".id "+gg.If[sqlb.SQL](negate, "NOT IN", "IN")+" (?)", members), true
}

func (e criteriaEntity) isNotExpr(values map[string]any) (sqlb.Sqlizer, error) {
	if _, value, info, ok := e.singleField(values); ok && (info.IsTag || info.IsRole) {
		return e.jsonExpr(info, sqlb.Eq{"value": value}, true), nil
	}
	return e.comparisonExpr(values, cmpNe)
}

func (e criteriaEntity) missingExpr(values map[string]any, checkAbsence bool) (sqlb.Sqlizer, error) {
	field, value, info, ok := e.singleField(values)
	if !ok {
		if len(values) != 1 {
			return nil, errors.New("invalid field in criteria: isMissing/isPresent requires exactly one field")
		}
		return nil, fmt.Errorf("invalid field in criteria: %s", field)
	}
	b, ok := value.(bool)
	if !ok {
		return nil, fmt.Errorf("invalid boolean value for 'missing' expression: %s: %v", field, value)
	}
	negate := checkAbsence == b

	switch {
	case info.IsTag || info.IsRole:
		return e.jsonExpr(info, nil, negate), nil
	case info.Nullable:
		// Nullable column fields are stored in dedicated columns, not in the tags JSON, so
		// "missing" maps to a column check rather than a json_tree lookup. Numeric/boolean
		// columns (e.g. ReplayGain, BPM) encode absence as NULL only; string columns (e.g.
		// mbz_* IDs, lyrics) additionally treat empty string — and any field-specific empty
		// encodings (e.g. '[]' for lyrics) — as missing. The unified flow below handles both:
		// numeric/boolean fields simply have no empties, so the loops are no-ops.
		f, ok := e.fieldFor(info.Name())
		if !ok || f.expr == "" {
			return nil, fmt.Errorf("invalid field in criteria: %s", field)
		}
		col := f.expr
		var empties []string
		if !info.Numeric && !info.Boolean {
			empties = append([]string{""}, f.emptyValues...)
		}
		missing := sqlb.Or{sqlb.Eq{col: nil}}
		present := sqlb.And{sqlb.NotEq{col: nil}}
		for _, e := range empties {
			missing = append(missing, sqlb.Eq{col: e})
			present = append(present, sqlb.NotEq{col: e})
		}
		if negate {
			return missing, nil
		}
		return present, nil
	default:
		return nil, fmt.Errorf("isMissing/isPresent operator is not supported for field: %s", field)
	}
}

func (e criteriaEntity) likeExpr(values map[string]any, pattern string, negate bool) (sqlb.Sqlizer, error) {
	for field := range values {
		if info, ok := e.lookupField(field); ok && info.Timestamp {
			return nil, fmt.Errorf("text matching is not supported for date field: %s", field)
		}
	}
	like := func(v any) string { return fmt.Sprintf(pattern, likeEscaper.Replace(fmt.Sprint(v))) }
	if _, value, info, ok := e.singleField(values); ok {
		if info.IsTag || info.IsRole {
			return e.jsonExpr(info, likeCond("value", like(value), false), negate), nil
		}
		// LIKE can't use the column index, so annotation fields keep the COALESCE form: a NULL
		// column never matches LIKE, which would silently drop missing-annotation rows the original
		// COALESCE form included.
		if f, isAnnotation := e.annotationField(info); isAnnotation {
			return likeCond(f.coalesced(), like(value), negate), nil
		}
	}
	fields, err := e.sqlFields(values)
	if err != nil {
		return nil, err
	}
	conds := sqlb.And{}
	for _, field := range slices.Sorted(maps.Keys(fields)) {
		conds = append(conds, likeCond(field, like(fields[field]), negate))
	}
	if len(conds) == 1 {
		return conds[0], nil
	}
	return conds, nil
}

// likeEscaper makes a value's % and _ match literally, under likeCond's ESCAPE clause.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func likeCond(col sqlb.SQL, pattern string, negate bool) sqlb.Sqlizer {
	return sqlb.Expr(col+gg.If[sqlb.SQL](negate, " NOT LIKE", " LIKE")+` ? ESCAPE '\'`, pattern)
}

func (e criteriaEntity) rangeExpr(values map[string]any) (sqlb.Sqlizer, error) {
	field, value, info, ok := e.singleField(values)
	if !ok {
		return nil, fmt.Errorf("invalid field in criteria: %s", field)
	}
	s := reflect.ValueOf(value)
	if s.Kind() != reflect.Slice || s.Len() != 2 {
		return nil, fmt.Errorf("range criteria for %q must be a [min, max] pair, got: %v", field, value)
	}
	if info.IsTag || info.IsRole {
		// One EXISTS holds both bounds, so a single value of the multi-valued tag must satisfy both.
		return e.jsonExpr(info, sqlb.And{sqlb.GtOrEq{"value": s.Index(0).Interface()}, sqlb.LtOrEq{"value": s.Index(1).Interface()}}, false), nil
	}
	low, err := e.comparisonExpr(map[string]any{field: s.Index(0).Interface()}, cmpGe)
	if err != nil {
		return nil, err
	}
	high, err := e.comparisonExpr(map[string]any{field: s.Index(1).Interface()}, cmpLe)
	if err != nil {
		return nil, err
	}
	return sqlb.And{low, high}, nil
}

func (e criteriaEntity) periodExpr(values map[string]any, negate bool) (sqlb.Sqlizer, error) {
	fields, err := e.sqlFields(values)
	if err != nil {
		return nil, err
	}
	var field sqlb.SQL
	var value any
	for f, v := range fields {
		field, value = f, v
		break
	}
	days, err := strconv.ParseInt(fmt.Sprintf("%v", value), 10, 64)
	if err != nil {
		return nil, err
	}
	start := startOfPeriod(days, time.Now())
	var firstDate any = start
	for name := range values {
		if info, ok := e.lookupField(name); !ok || !info.Timestamp {
			firstDate = start.Format(time.DateOnly)
		}
	}
	if negate {
		return sqlb.Or{
			sqlb.Lt{field: firstDate},
			sqlb.Eq{field: nil},
		}, nil
	}
	return sqlb.GtOrEq{field: firstDate}, nil
}

// startOfPeriod is the local midnight numDays calendar days before from, so a period counts whole days.
func startOfPeriod(numDays int64, from time.Time) time.Time {
	y, m, d := from.AddDate(0, 0, -int(numDays)).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, from.Location())
}

// criteriaTimeLayouts are the forms a timestamp field's value can take. A form without a zone is local time,
// as when timestamps were stored as local text. A year or month is the start of its first day.
var criteriaTimeLayouts = []string{"2006", "2006-01", time.DateOnly, time.DateTime, "2006-01-02T15:04:05", time.RFC3339, "2006-01-02 15:04:05Z07:00"}

// criteriaTime reads a timestamp field's text value, or each one in a list, as the instant it names. Text in no
// known form is an error: compared with the stored number, it would match every row or none.
func criteriaTime(value any) (any, error) {
	var s string
	switch v := value.(type) {
	case []any:
		return criteriaTimes(v)
	case []string:
		return criteriaTimes(v)
	case string:
		s = v
	default:
		return value, nil
	}
	for _, layout := range criteriaTimeLayouts {
		if t, err := time.ParseInLocation(layout, s, time.Local); err == nil {
			return t, nil
		}
	}
	return nil, fmt.Errorf("invalid date %q: use YYYY, YYYY-MM, YYYY-MM-DD, YYYY-MM-DD HH:MM:SS or RFC 3339", s)
}

func criteriaTimes[T any](values []T) ([]any, error) {
	out := make([]any, len(values))
	for i, v := range values {
		t, err := criteriaTime(v)
		if err != nil {
			return nil, err
		}
		out[i] = t
	}
	return out, nil
}

// instantValues is values with each timestamp field's value read by criteriaTime.
func (e criteriaEntity) instantValues(values map[string]any) (map[string]any, error) {
	out := maps.Clone(values)
	for field, value := range values {
		if info, ok := e.lookupField(field); ok && info.Timestamp {
			t, err := criteriaTime(value)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", field, err)
			}
			out[field] = t
		}
	}
	return out, nil
}

func (c smartPlaylistCriteria) inList(values map[string]any, negate bool) (sqlb.Sqlizer, error) {
	if c.entity.table != trackEntity.table {
		return nil, fmt.Errorf("playlists hold tracks, so they cannot filter %s", c.entity.table)
	}
	var condition sqlb.Sqlizer
	if playlistId, ok := values["id"].(string); ok && playlistId != "" {
		condition = sqlb.Eq{"pl.playlist_id": playlistId}
	} else if playlistPath, ok := values["path"].(string); ok && playlistPath != "" {
		condition = sqlb.Eq{"playlist.path": pathVariants(playlistPath)}
	} else {
		return nil, errors.New("playlist id or path not given")
	}
	filters := sqlb.And{condition}
	if !c.owner.IsAdmin {
		if c.owner.ID == "" {
			filters = append(filters, sqlb.Eq{"playlist.public": 1})
		} else {
			filters = append(filters, sqlb.Or{
				sqlb.Eq{"playlist.public": 1},
				sqlb.Eq{"playlist.owner_id": c.owner.ID},
			})
		}
	}
	subQuery := sqlb.Select("media_file_id").
		From("playlist_tracks pl").
		LeftJoin("playlist on pl.playlist_id = playlist.id").
		Where(filters)
	if negate {
		return sqlb.Expr("media_file.id NOT IN (?)", subQuery), nil
	}
	return sqlb.Expr("media_file.id IN (?)", subQuery), nil
}

// pathVariants returns the path in NFC and NFD, because filesystems disagree on the Unicode form of a name.
func pathVariants(path string) []string {
	variants := []string{path}
	if alt := norm.NFC.String(path); alt != path {
		variants = append(variants, alt)
	}
	if alt := norm.NFD.String(path); alt != path {
		variants = append(variants, alt)
	}
	return variants
}

func (e criteriaEntity) jsonExpr(info criteria.FieldInfo, cond sqlb.Sqlizer, negate bool) sqlb.Sqlizer {
	if info.IsRole {
		return roleCond{table: e.table, role: info.Name(), hidden: e.hiddenArtist, cond: cond, not: negate}
	}
	if info.IsTagID {
		return tagCond{table: e.table, tag: strings.TrimSuffix(info.Name(), "_id"), key: "id", cond: cond, not: negate}
	}
	return tagCond{table: e.table, tag: info.Name(), key: "value", numeric: info.Numeric, cond: cond, not: negate}
}

type tagCond struct {
	table   sqlb.SQL
	tag     string
	key     sqlb.SQL // the member of each stored tag value the condition reads: value or id
	numeric bool
	cond    sqlb.Sqlizer
	not     bool
}

func (e tagCond) ToSQL() (sqlb.SQL, []any, error) {
	var inner sqlb.SQL
	var args []any
	if e.cond != nil {
		var err error
		if inner, args, err = e.cond.ToSQL(); err != nil {
			return "", nil, err
		}
		if e.numeric {
			inner = castTagValue(inner)
		}
	}
	cond, err := tagExistsSQL(e.table, e.tag, e.key, inner)
	if err != nil {
		return "", nil, err
	}
	if e.not {
		cond = "not " + cond
	}
	return cond, args, nil
}

func castTagValue(cond sqlb.SQL) sqlb.SQL {
	return sqlb.ReplaceAll(cond, "value", "CAST(value AS REAL)")
}

// tagExistsSQL wraps an optional condition fragment in the tag's json_tree EXISTS subquery, over the given member
// of each stored value.
func tagExistsSQL(table sqlb.SQL, tag string, key sqlb.SQL, innerCond sqlb.SQL) (sqlb.SQL, error) {
	path, err := sqlb.JSONPath(tag)
	if err != nil {
		return "", err
	}
	cond := "exists (select 1 from json_tree(" + table + ".tags, " + path + ") where key='" + key + "'"
	if innerCond != "" {
		cond += " and " + innerCond
	}
	return cond + ")", nil
}

type roleCond struct {
	table  sqlb.SQL
	role   string
	hidden string
	cond   sqlb.Sqlizer
	not    bool
}

func (e roleCond) ToSQL() (sqlb.SQL, []any, error) {
	var innerSQL sqlb.SQL
	var innerArgs []any
	if e.cond != nil {
		var err error
		if innerSQL, innerArgs, err = e.cond.ToSQL(); err != nil {
			return "", nil, err
		}
	}
	cond, args := roleExistsSQL(e.table, e.role, e.hidden, innerSQL, innerArgs)
	if e.not {
		cond = "not " + cond
	}
	return cond, args, nil
}

// roleExistsSQL wraps an optional condition fragment in the standard role EXISTS subquery, which skips the hidden
// artist when there is one.
func roleExistsSQL(table sqlb.SQL, field, hidden string, innerCond sqlb.SQL, innerArgs []any) (sqlb.SQL, []any) {
	role, subRole := strings.CutSuffix(field, ".subrole")
	cond := "exists (select 1 from " + table + "_artists mfa"
	if innerCond != "" || subRole {
		cond += " join artist on artist.id = mfa.artist_id"
		column := gg.If[sqlb.SQL](subRole, "mfa.sub_role", "artist.name")
		innerCond = sqlb.ReplaceAll(innerCond, "value", column)
	}
	cond += " where mfa." + table + "_id = " + table + ".id and mfa.role = ?"
	args := []any{role}
	if subRole {
		cond += " and mfa.sub_role <> ''"
	}
	if hidden != "" {
		cond += " and mfa.artist_id <> ?"
		args = append(args, hidden)
		if subRole {
			cond += " and artist.name <> ?"
			args = append(args, consts.UnknownArtist)
		}
	}
	if innerCond != "" {
		cond += " and " + innerCond
	}
	return cond + ")", append(args, innerArgs...)
}

// jsonCondBatchSize limits how many conditions are ORed inside a single EXISTS subquery
// to stay within SQLite's expression tree depth limit (max 1000). Each ORed condition adds
// 2 levels, so about 496 fit.
const jsonCondBatchSize = 350

// mergeJsonConds collapses multiple non-negated roleCond or tagCond entries for the same
// field within an OR group into batched EXISTS subqueries with the conditions ORed inside.
// This turns N separate correlated subqueries into ceil(N/batchSize), dramatically
// improving performance for smart playlists with many patterns.
func mergeJsonConds(or sqlb.Or) sqlb.Sqlizer {
	if merged, ok := mergeSameFieldConds(or, false); ok {
		return sqlb.Or(merged)
	}
	return or
}

// mergeNegatedJsonConds is the AND-group counterpart to mergeJsonConds, merging negated
// conditions. By De Morgan, "NOT EXISTS(X) AND NOT EXISTS(Y)" == "NOT EXISTS(X OR Y)".
func mergeNegatedJsonConds(and sqlb.And) sqlb.Sqlizer {
	if merged, ok := mergeSameFieldConds(and, true); ok {
		return sqlb.And(merged)
	}
	return and
}

// mergeSameFieldConds groups roleCond/tagCond entries that share a field and the requested
// polarity, replacing each group of 2+ with batched roleCondGroup/tagCondGroup subqueries.
// Returns the rewritten conditions and whether any merge happened.
func mergeSameFieldConds(conds []sqlb.Sqlizer, negated bool) ([]sqlb.Sqlizer, bool) {
	type condEntry struct {
		index int
		cond  sqlb.Sqlizer
	}
	type group struct {
		entries []condEntry
		table   sqlb.SQL
		hidden  string
		isRole  bool
		numeric bool
		tag     string
		key     sqlb.SQL
	}
	groups := make(map[string]*group)
	for i, s := range conds {
		switch c := s.(type) {
		case roleCond:
			if c.not != negated || c.cond == nil {
				continue
			}
			g, exists := groups["role:"+c.role]
			if !exists {
				g = &group{table: c.table, hidden: c.hidden, isRole: true}
				groups["role:"+c.role] = g
			}
			g.entries = append(g.entries, condEntry{index: i, cond: c.cond})
		case tagCond:
			if c.not != negated || c.cond == nil {
				continue
			}
			gk := "tag:" + c.tag + ":" + string(c.key)
			g, exists := groups[gk]
			if !exists {
				g = &group{table: c.table, tag: c.tag, key: c.key, numeric: c.numeric}
				groups[gk] = g
			}
			g.entries = append(g.entries, condEntry{index: i, cond: c.cond})
		}
	}

	remove := make(map[int]bool)
	var additions []sqlb.Sqlizer
	for _, key := range slices.Sorted(maps.Keys(groups)) {
		g := groups[key]
		if len(g.entries) < 2 {
			continue
		}
		batchConds := make([]sqlb.Sqlizer, len(g.entries))
		for i, e := range g.entries {
			remove[e.index] = true
			batchConds[i] = e.cond
		}
		if g.isRole {
			role := key[len("role:"):]
			for batch := range slices.Chunk(batchConds, jsonCondBatchSize) {
				additions = append(additions, roleCondGroup{table: g.table, role: role, hidden: g.hidden, conds: batch, not: negated})
			}
		} else {
			for batch := range slices.Chunk(batchConds, jsonCondBatchSize) {
				additions = append(additions, tagCondGroup{table: g.table, tag: g.tag, key: g.key, numeric: g.numeric, conds: batch, not: negated})
			}
		}
	}

	if len(remove) == 0 {
		return conds, false
	}

	result := make([]sqlb.Sqlizer, 0, len(conds)-len(remove)+len(additions))
	for i, s := range conds {
		if !remove[i] {
			result = append(result, s)
		}
	}
	return append(result, additions...), true
}

// roleCondGroup represents multiple role conditions for the same role, merged into a single
// (optionally negated) EXISTS subquery for performance.
type roleCondGroup struct {
	table  sqlb.SQL
	role   string
	hidden string
	conds  []sqlb.Sqlizer
	not    bool
}

func (g roleCondGroup) ToSQL() (sqlb.SQL, []any, error) {
	innerParts := make([]sqlb.SQL, 0, len(g.conds))
	var allArgs []any
	for _, c := range g.conds {
		part, args, err := c.ToSQL()
		if err != nil {
			return "", nil, err
		}
		innerParts = append(innerParts, part)
		allArgs = append(allArgs, args...)
	}
	cond, args := roleExistsSQL(g.table, g.role, g.hidden, "("+sqlb.Join(innerParts, " OR ")+")", allArgs)
	if g.not {
		cond = "not " + cond
	}
	return cond, args, nil
}

// tagCondGroup represents multiple tag conditions for the same tag, merged into a single
// (optionally negated) EXISTS subquery for performance.
type tagCondGroup struct {
	table   sqlb.SQL
	tag     string
	key     sqlb.SQL
	numeric bool
	conds   []sqlb.Sqlizer
	not     bool
}

func (g tagCondGroup) ToSQL() (sqlb.SQL, []any, error) {
	innerParts := make([]sqlb.SQL, 0, len(g.conds))
	var allArgs []any
	for _, c := range g.conds {
		part, args, err := c.ToSQL()
		if err != nil {
			return "", nil, err
		}
		if g.numeric {
			part = castTagValue(part)
		}
		innerParts = append(innerParts, part)
		allArgs = append(allArgs, args...)
	}
	cond, err := tagExistsSQL(g.table, g.tag, g.key, "("+sqlb.Join(innerParts, " OR ")+")")
	if err != nil {
		return "", nil, err
	}
	if g.not {
		cond = "not " + cond
	}
	return cond, allArgs, nil
}

func (e criteriaEntity) singleField(values map[string]any) (string, any, criteria.FieldInfo, bool) {
	if len(values) != 1 {
		return "", nil, criteria.FieldInfo{}, false
	}
	for field, value := range values {
		info, ok := e.lookupField(field)
		return field, value, info, ok
	}
	return "", nil, criteria.FieldInfo{}, false
}

func (e criteriaEntity) sqlFields(values map[string]any) (map[sqlb.SQL]any, error) {
	fields := make(map[sqlb.SQL]any, len(values))
	for field, value := range values {
		info, ok := e.lookupField(field)
		if !ok {
			return nil, fmt.Errorf("invalid field in criteria: %s", field)
		}
		if info.IsTag || info.IsRole {
			return nil, fmt.Errorf("tag and role criteria must contain exactly one field: %s", field)
		}
		f, ok := e.fieldFor(strings.ToLower(info.Name()))
		if !ok || f.expr == "" {
			return nil, fmt.Errorf("invalid field in criteria: %s", field)
		}
		if f.lowercase {
			value = lowercaseOperand(value)
		}
		fields[f.expr] = value
	}
	return fields, nil
}

func lowercaseOperand(value any) any {
	switch v := value.(type) {
	case string:
		return strings.ToLower(v)
	case []string:
		out := make([]string, len(v))
		for i, s := range v {
			out[i] = strings.ToLower(s)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = lowercaseOperand(item)
		}
		return out
	}
	return value
}

// comparator is a scalar SQL comparison operator used by smart playlist criteria.
type comparator struct {
	build   func(map[sqlb.SQL]any) sqlb.Sqlizer
	satisfy func(a, b float64) bool // the operator as a predicate, to reason about a column's COALESCE default
	// ordering is false only for = and <>, the only operators with a clean bare form over bool columns.
	ordering bool
}

var (
	cmpEq = comparator{build: func(f map[sqlb.SQL]any) sqlb.Sqlizer { return sqlb.Eq(f) }, satisfy: func(a, b float64) bool { return a == b }}
	cmpNe = comparator{build: func(f map[sqlb.SQL]any) sqlb.Sqlizer { return sqlb.NotEq(f) }, satisfy: func(a, b float64) bool { return a != b }}
	cmpGt = comparator{build: func(f map[sqlb.SQL]any) sqlb.Sqlizer { return sqlb.Gt(f) }, satisfy: func(a, b float64) bool { return a > b }, ordering: true}
	cmpGe = comparator{build: func(f map[sqlb.SQL]any) sqlb.Sqlizer { return sqlb.GtOrEq(f) }, satisfy: func(a, b float64) bool { return a >= b }, ordering: true}
	cmpLt = comparator{build: func(f map[sqlb.SQL]any) sqlb.Sqlizer { return sqlb.Lt(f) }, satisfy: func(a, b float64) bool { return a < b }, ordering: true}
	cmpLe = comparator{build: func(f map[sqlb.SQL]any) sqlb.Sqlizer { return sqlb.LtOrEq(f) }, satisfy: func(a, b float64) bool { return a <= b }, ordering: true}
)

// annotationField returns the field definition only for nullable annotation columns that have a
// COALESCE default (playcount, rating, loved). Date annotation columns (lastplayed, dateloved, ...)
// have no default and return ok=false.
func (e criteriaEntity) annotationField(info criteria.FieldInfo) (smartPlaylistField, bool) {
	f, ok := e.fieldFor(info.Name())
	if !ok || f.coalesceDefault == nil {
		return smartPlaylistField{}, false
	}
	return f, true
}

// coalesced wraps the field in COALESCE(col, default) (bare expression if it has no default). Used
// where index-friendliness does not apply (ORDER BY, list comparisons) and the missing-row-as-default
// semantics must be kept.
func (f smartPlaylistField) coalesced() sqlb.SQL {
	var def sqlb.SQL
	switch d := f.coalesceDefault.(type) {
	case int:
		def = sqlb.Int(d)
	case bool:
		def = "false"
		if d {
			def = "true"
		}
	default:
		return f.expr
	}
	return "COALESCE(" + f.expr + ", " + def + ")"
}

func (e criteriaEntity) comparisonExpr(values map[string]any, cmp comparator) (sqlb.Sqlizer, error) {
	values, err := e.instantValues(values)
	if err != nil {
		return nil, err
	}
	if _, value, info, ok := e.singleField(values); ok {
		if info.IsTag || info.IsRole {
			return e.jsonExpr(info, cmp.build(map[sqlb.SQL]any{"value": value}), false), nil
		}
		if f, isAnnotation := e.annotationField(info); isAnnotation {
			return annotationCond(f, cmp, value), nil
		}
	}
	fields, err := e.sqlFields(values)
	if err != nil {
		return nil, err
	}
	return cmp.build(fields), nil
}

// annotationCond builds a comparison against a nullable annotation column. When bareNullInclusion can
// reason about the comparison exactly it emits the
// index-friendly bare `col <cmp> ?`, adding `OR col IS NULL` only when the default would match;
// otherwise it falls back to the COALESCE form, which can't use the index but is always equivalent.
func annotationCond(f smartPlaylistField, cmp comparator, value any) sqlb.Sqlizer {
	wrapNull, ok := bareNullInclusion(f.coalesceDefault, cmp, value)
	if !ok {
		return cmp.build(map[sqlb.SQL]any{f.coalesced(): value})
	}
	base := cmp.build(map[sqlb.SQL]any{f.expr: value})
	if !wrapNull {
		return base
	}
	// The default satisfies the predicate, so missing rows (NULL) must be included. All comparators
	// (including <>) evaluate to false against NULL, so an explicit IS NULL restores them.
	return sqlb.Or{base, sqlb.Eq{f.expr: nil}}
}

// bareNullInclusion decides whether the index-friendly bare form is safe for this comparison and,
// if so, whether missing (NULL) rows must be re-included via `OR col IS NULL`. It returns ok=false
// when the bare form can't be proven equivalent to COALESCE(col, default) <cmp> ? — i.e. the value
// isn't a scalar the comparator can order exactly (lists, bool ordering, unparseable values) — in
// which case the caller keeps the COALESCE form. When ok=true, wrapNull is true iff the default
// value itself satisfies the predicate (so missing rows would match and must be preserved).
func bareNullInclusion(defaultVal any, cmp comparator, value any) (wrapNull, ok bool) {
	if b, isBool := defaultVal.(bool); isBool {
		// Bool columns have an exact bare form only for equality; ordering operators fall back to
		// COALESCE. Mapping both bools to 0/1 lets cmp.satisfy reuse the numeric eq/ne predicate.
		if cmp.ordering {
			return false, false
		}
		v, okV := criteria.ToBool(value)
		if !okV {
			return false, false
		}
		return cmp.satisfy(boolToFloat(b), boolToFloat(v)), true
	}
	d, okD := toFloat(defaultVal)
	v, okV := toFloat(value)
	if !okD || !okV {
		// Non-scalar or unparseable value: no exact bare form, keep COALESCE.
		return false, false
	}
	return cmp.satisfy(d, v), true
}

func boolToFloat(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

// toFloat coerces a scalar criteria value to float64. Criteria values come from JSON (float64,
// string) or are built in Go (int, int64, float64), so only those types are handled; anything else —
// including a slice or an unparseable string — reports ok=false so the caller keeps the COALESCE
// form instead of an index-friendly bare comparison.
func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case string:
		f, err := strconv.ParseFloat(n, 64)
		return f, err == nil
	default:
		return 0, false
	}
}

func (e criteriaEntity) fieldJoinType(name string) smartPlaylistJoinType {
	info, ok := e.lookupField(name)
	if !ok {
		return smartPlaylistJoinNone
	}
	field, ok := e.fieldFor(info.Name())
	if !ok {
		return smartPlaylistJoinNone
	}
	return field.joinType
}

func (c smartPlaylistCriteria) expressionJoins() smartPlaylistJoinType {
	var joins smartPlaylistJoinType
	_ = criteria.Walk(c.Expression, func(expr criteria.Expression) error {
		for field := range criteria.Fields(expr) {
			joins |= c.entity.fieldJoinType(field)
		}
		return nil
	})
	return joins
}

// names reports whether any expression of the criteria reads the field.
func (c smartPlaylistCriteria) names(field string) bool {
	var named bool
	_ = criteria.Walk(c.Expression, func(expr criteria.Expression) error {
		for name := range criteria.Fields(expr) {
			info, ok := c.entity.lookupField(name)
			named = named || ok && info.Name() == field
		}
		return nil
	})
	return named
}

func (c smartPlaylistCriteria) requiredJoins() smartPlaylistJoinType {
	joins := c.expressionJoins()
	for _, sf := range c.OrderByFields() {
		joins |= c.entity.fieldJoinType(sf.Field)
	}
	return joins
}

// applyExpressionJoins adds every join the criteria's WHERE clause resolves against.
func (c smartPlaylistCriteria) applyExpressionJoins(sq sqlb.SelectBuilder, userID string) sqlb.SelectBuilder {
	return c.applyJoins(sq, c.expressionJoins(), userID)
}

// applyRequiredJoins adds the WHERE joins plus any the ORDER BY resolves against.
func (c smartPlaylistCriteria) applyRequiredJoins(sq sqlb.SelectBuilder, userID string) sqlb.SelectBuilder {
	return c.applyJoins(sq, c.requiredJoins(), userID)
}

// applyFilterJoins skips unused annotations for counts and smart playlists. SQLite can otherwise
// miss a covering index. Call it after the query includes its filters and sort.
func (c smartPlaylistCriteria) applyFilterJoins(sq sqlb.SelectBuilder, joins smartPlaylistJoinType, userID string) sqlb.SelectBuilder {
	if filtersNeedAnnotation(sq) {
		return c.applyJoins(sq, joins, userID)
	}
	return applyRelatedJoins(sq, joins, userID)
}

// applyJoins joins the entity's annotation unconditionally — annotation fields
// COALESCE a missing row to a default, so the row has to be reachable to be absent.
func (c smartPlaylistCriteria) applyJoins(sq sqlb.SelectBuilder, joins smartPlaylistJoinType, userID string) sqlb.SelectBuilder {
	table := c.entity.table
	sq = sq.LeftJoin("annotation on ("+
		"annotation.item_id = "+table+".id"+
		" AND annotation.item_type = '"+table+"'"+
		" AND annotation.user_id = ?)", userID)
	return applyRelatedJoins(sq, joins, userID)
}

// applyRelatedJoins adds the album and artist joins, for a query that already joins the track's annotation.
func applyRelatedJoins(sq sqlb.SelectBuilder, joins smartPlaylistJoinType, userID string) sqlb.SelectBuilder {
	if joins.has(smartPlaylistJoinAlbumAnnotation) {
		sq = sq.LeftJoin("annotation AS album_annotation ON ("+
			"album_annotation.item_id = media_file.album_id"+
			" AND album_annotation.item_type = 'album'"+
			" AND album_annotation.user_id = ?)", userID)
	}
	if joins.has(smartPlaylistJoinArtistAnnotation) {
		sq = sq.LeftJoin("annotation AS artist_annotation ON ("+
			"artist_annotation.item_id = media_file.artist_id"+
			" AND artist_annotation.item_type = 'artist'"+
			" AND artist_annotation.user_id = ?)", userID)
	}
	if joins.has(smartPlaylistJoinAlbum) {
		sq = sq.LeftJoin("album ON album.id = media_file.album_id")
	}
	return sq
}

// OrderByFields resolves sort keys against the entity's fields.
func (c smartPlaylistCriteria) OrderByFields() []criteria.SortField {
	return c.OrderByFieldsWith(c.entity.lookupField)
}

// criteriaPage chooses rows within the user's libraries before adding the columns needed to load each model.
func (r sqlRepository) criteriaPage(ctx context.Context, c smartPlaylistCriteria) (sqlb.SelectBuilder, error) {
	sq := r.applyLibraryFilter(ctx, r.newSelect(ctx))
	fields := c.OrderByFields()
	sq, err := c.orderPage(sq, fields)
	if err != nil {
		return sq, err
	}
	rowID := c.entity.table + ".rowid"
	matches, err := whereCriteria(sq, c, fields)
	if err != nil || c.Limit <= 0 {
		return matches, err
	}

	// IN loses the page order, so the outer query uses the same sort and rowid tie-break.
	page := c.applyRequiredJoins(matches.Columns(rowID), loggedUser(ctx).ID).
		Limit(uint64(c.Limit)).Offset(uint64(c.Offset))
	return sq.Where(sqlb.Expr(rowID+" IN (?)", page)), nil
}

func (c smartPlaylistCriteria) orderPage(sq sqlb.SelectBuilder, fields []criteria.SortField) (sqlb.SelectBuilder, error) {
	table := c.entity.table
	if c.Seed != "" && len(fields) == 1 && fields[0].Field == "random" {
		sq = sq.OrderByClause("SEEDHASH(?, "+table+".id)", c.Seed)
	} else {
		order, err := c.sortSQL(fields)
		if err != nil {
			return sq, err
		}
		sq = sq.OrderBy(order)
	}
	return sq.OrderBy(table + ".rowid asc"), nil
}

// orderBy leaves out the sort fields it cannot map, as smart playlists always have.
func (c smartPlaylistCriteria) orderBy() sqlb.SQL {
	order, err := c.sortSQL(c.OrderByFields())
	if err != nil {
		log.Warn("Ignoring smart playlist sort fields", err)
	}
	if order != "" {
		return order
	}
	// An empty ORDER BY breaks the playlist query; this matches OrderByFields' own fallback.
	return "media_file.title asc"
}

// sortSQL applies each field's direction to every column its sort expression expands into, and fails on a field
// the entity cannot sort by, while still returning the order of the others.
func (c smartPlaylistCriteria) sortSQL(fields []criteria.SortField) (sqlb.SQL, error) {
	var parts []sqlb.SQL
	var errs []error
	for i, sf := range fields {
		mapped, err := c.entity.sortExpr(sf.Field, i == len(fields)-1)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		parts = append(parts, applySortDirection(mapped, gg.If(sf.Desc, "desc", "asc")))
	}
	return sqlb.Join(parts, ", "), errors.Join(errs...)
}

// sortExpr expands a list sort into all its columns only for the last key: the extra columns
// of an earlier key would decide every tie before the next key could.
func (e criteriaEntity) sortExpr(sortField string, last bool) (sqlb.SQL, error) {
	info, ok := e.lookupField(sortField)
	if !ok {
		return "", fmt.Errorf("invalid sort field: %s", sortField)
	}
	// Checked before the role branch: artist and albumartist are roles with a track list sort.
	if field, ok := e.fieldFor(info.Name()); ok {
		order := field.order
		if field.sortKey != "" {
			order = e.sorts()[field.sortKey]
		}
		if order != "" {
			if !last {
				order = sqlb.Split(order, ',')[0]
			}
			return mapSortOrder(e.table, order), nil
		}
	}
	var mapped sqlb.SQL
	switch {
	case info.IsTag || info.IsRole:
		column, key := e.table+".tags", "value"
		if info.IsRole {
			column, key = e.table+".participants", "name"
		}
		path, err := sqlb.JSONPath(info.Name(), "[0]", key)
		if err != nil {
			return "", fmt.Errorf("sort field %s: %w", sortField, err)
		}
		mapped = "COALESCE(json_extract(" + column + ", " + path + "), '')"
	default:
		field, ok := e.fieldFor(info.Name())
		if !ok || field.expr == "" {
			return "", fmt.Errorf("invalid sort field: %s", sortField)
		}
		// Sorting keeps the COALESCE default so missing-annotation rows sort as that default
		// (filtering drops COALESCE for index use, but ORDER BY has no index to preserve here).
		mapped = field.coalesced()
	}
	if info.Numeric {
		mapped = "CAST(" + mapped + " AS REAL)"
	}
	return mapped, nil
}
