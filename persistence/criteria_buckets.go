package persistence

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/db"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/utils/gg"
	"github.com/navidrome/navidrome/utils/slice"
	"github.com/navidrome/navidrome/utils/str"
)

// bucketSet is what the engine groups: the matches of c in list order, before paging.
type bucketSet struct {
	// rows has the FROM, WHERE, library filter and the joins the WHERE reads; no columns, order or LIMIT. Counts
	// read it, since SQLite probes an unused LEFT JOIN for every row of an aggregate.
	rows   sqlb.SelectBuilder
	joined sqlb.SelectBuilder // the same matches, with the joins the list order reads
	// paged is the list page's own query, so page scans take the page's plan and whole-set scans don't.
	paged  sqlb.SelectBuilder
	order  []sortTerm // the list order, which reads the joins of joined
	item   sqlb.SQL   // the item's rowid, which count(DISTINCT) compares faster than its text id
	entity criteriaEntity
	expand string // the multi-valued field whose join every query of the set has, repeating each item per value
	// expanded is the source of expand, with no join of its own.
	expanded bucketSource
}

type sortTerm struct {
	expr sqlb.SQL
	desc bool
}

func (t sortTerm) sql() sqlb.SQL { return t.expr + gg.If[sqlb.SQL](t.desc, " desc", " asc") }

// listOrder is the list's order, which ends with the rowid so ties keep one order.
func (c smartPlaylistCriteria) listOrder(fields []criteria.SortField) ([]sortTerm, error) {
	terms, err := c.orderTerms(fields)
	if err != nil {
		return nil, err
	}
	return append(terms, sortTerm{expr: c.entity.table + ".rowid"}), nil
}

func orderBy(sq sqlb.SelectBuilder, terms []sortTerm) sqlb.SelectBuilder {
	for _, t := range terms {
		sq = sq.OrderBy(t.sql())
	}
	return sq
}

// carryOrder adds terms to sq as the columns o0, o1, ..., and returns the same order over those columns, prefixed with
// from, for an outer query that sorts sq's rows without the joins the terms read.
func carryOrder(sq sqlb.SelectBuilder, terms []sortTerm, from sqlb.SQL) (sqlb.SelectBuilder, []sortTerm) {
	carried := make([]sortTerm, len(terms))
	for i, t := range terms {
		col := "o" + sqlb.Int(i)
		sq, carried[i] = sq.Columns(t.expr+" AS "+col), sortTerm{expr: from + col, desc: t.desc}
	}
	return sq, carried
}

// itemSet is the bucket set of an entity whose rows are its items: tracks and albums.
func (r sqlRepository) itemSet(ctx context.Context, c smartPlaylistCriteria) (bucketSet, error) {
	fields := c.OrderByFields()
	terms, err := c.listOrder(fields)
	if err != nil {
		return bucketSet{}, err
	}
	from := r.applyLibraryFilter(ctx, sqlb.Select().From(r.tableName))
	var expanded bucketSource
	if c.Expand != "" {
		if expanded, err = c.entity.expansion(c.Expand); err != nil {
			return bucketSet{}, err
		}
		from = from.LeftJoin(expanded.join, expanded.args...)
		expanded.join, expanded.args = "", nil
	}
	base, err := whereCriteria(from, c, nil)
	if err != nil {
		return bucketSet{}, err
	}
	listed, err := whereCriteria(from, c, fields)
	if err != nil {
		return bucketSet{}, err
	}
	userID := loggedUser(ctx).ID
	return bucketSet{
		rows:   c.applyFilterJoins(base, c.expressionJoins(), userID),
		joined: c.applyFilterJoins(base, c.requiredJoins(), userID),
		paged:  c.applyRequiredJoins(orderBy(listed, terms), userID),
		order:  terms, item: c.entity.table + ".rowid", entity: c.entity, expand: c.Expand, expanded: expanded,
	}, nil
}

// grouping gives a repository the criteria queries that read its whole item set: counts, buckets, sections and stats.
type grouping struct {
	sqlRepository
	setOf func(context.Context, criteria.Criteria) (bucketSet, error) // the repository's items that a criteria matches
}

// CountByCriteria counts the items c matches.
func (g grouping) CountByCriteria(ctx context.Context, c criteria.Criteria) (int64, error) {
	set, err := g.setOf(ctx, c)
	if err != nil {
		return 0, err
	}
	return g.queryValue[int64](ctx, sqlb.Expr("SELECT count(*) FROM (?)", set.rows.Columns(set.item)))
}

// bucketKind is how the values of a field group, which decides its granularities and their SQL.
type bucketKind int

const (
	bucketText   bucketKind = iota + 1
	bucketNumber            // an integer, like a year
	bucketDate              // a partial date, "YYYY[-MM[-DD]]"
	bucketTime              // unix milliseconds
	bucketRef               // a single ref id
	bucketRefs              // a multi-valued ref id
)

var bucketGranularities = map[bucketKind][]model.Granularity{
	bucketText:   {model.GranularityValue, model.GranularityLetter},
	bucketNumber: {model.GranularityValue, model.GranularityDecade},
	bucketDate:   {model.GranularityValue, model.GranularityDecade, model.GranularityYear},
	bucketTime:   {model.GranularityYear, model.GranularityMonth, model.GranularityDay},
	bucketRef:    {model.GranularityValue},
	bucketRefs:   {model.GranularityValue},
}

var timeFormats = map[model.Granularity]sqlb.SQL{
	model.GranularityYear: "%Y", model.GranularityMonth: "%Y-%m", model.GranularityDay: "%Y-%m-%d",
}

// bucketColumn is a field an entity can group by.
type bucketColumn struct {
	kind     bucketKind
	spelling sqlb.SQL // the stored text of a field whose criteria entry has no expr
	name     sqlb.SQL // a ref's display name
	join     sqlb.SQL // the join name reads
	null     sqlb.SQL // a ref value the API sends as null
	ref      refTable
}

// refTable is the row a ref bucket's key points to, joined to each facet bucket after grouping.
type refTable struct {
	table  sqlb.SQL        // joined on its id
	name   sqlb.SQL        // the display name, for refs whose rows carry none
	words  sqlb.SQL        // the name in sort form, whose words a facet text matches
	entity *criteriaEntity // the ref's own list, which BucketOrderRef sorts by
}

var (
	artistRef = refTable{table: "artist", name: "artist.name", words: "artist.order_artist_name", entity: &artistEntity}
	tagRef    = refTable{table: "tag", name: "tag.tag_value"}
)

var (
	// unknownAlbum is the [Unknown Album] placeholder, which toTrack sends as no release. An index finds its rows.
	unknownAlbum = sqlb.SQL("media_file.album_id IN (SELECT id FROM album WHERE name = '" + consts.UnknownAlbum + "')")
	trackBuckets = map[string]bucketColumn{
		"title":          {kind: bucketText},
		"artist":         {kind: bucketText, spelling: "media_file.artist"},
		"albumartist":    {kind: bucketText, spelling: "media_file.album_artist"},
		"explicitstatus": {kind: bucketText},
		"codec":          {kind: bucketText},
		"filetype":       {kind: bucketText},
		"tracknumber":    {kind: bucketNumber},
		"discnumber":     {kind: bucketNumber},
		"year":           {kind: bucketNumber},
		"bitrate":        {kind: bucketNumber},
		"samplerate":     {kind: bucketNumber},
		"bitdepth":       {kind: bucketNumber},
		"channels":       {kind: bucketNumber},
		"date":           {kind: bucketDate},
		"originaldate":   {kind: bucketDate},
		"releasedate":    {kind: bucketDate},
		"dateadded":      {kind: bucketTime},
		"datemodified":   {kind: bucketTime},
		"album_id": {kind: bucketRef, name: "media_file.album", null: unknownAlbum,
			ref: refTable{table: "album", words: "album.order_album_name", entity: &albumEntity}},
		"library_id": {kind: bucketRef, name: "library.name", join: "library ON library.id = media_file.library_id"},
		"genre_id":   {kind: bucketRefs},
	}
	albumBuckets = map[string]bucketColumn{
		"album":          {kind: bucketText},
		"albumartist":    {kind: bucketText, spelling: "album.album_artist"},
		"explicitstatus": {kind: bucketText},
		"year":           {kind: bucketNumber},
		"date":           {kind: bucketDate},
		"originaldate":   {kind: bucketDate},
		"releasedate":    {kind: bucketDate},
		"dateadded":      {kind: bucketTime},
		"datemodified":   {kind: bucketTime},
		"library_id":     {kind: bucketRef, name: "library.name", join: "library ON library.id = album.library_id"},
		"genre_id":       {kind: bucketRefs},
	}
	artistBuckets = map[string]bucketColumn{
		"artistname":   {kind: bucketText},
		"dateadded":    {kind: bucketTime},
		"datemodified": {kind: bucketTime},
	}
)

func init() {
	for _, role := range model.AllRoles {
		trackBuckets[role.String()+"_id"] = bucketColumn{kind: bucketRefs}
		albumBuckets[role.String()+"_id"] = bucketColumn{kind: bucketRefs}
	}
}

// TrackBucketField reports whether tracks can be grouped by f.
func TrackBucketField(f model.BucketField) error {
	_, _, err := trackListEntity.bucketColumn(f)
	return err
}

// AlbumBucketField reports whether albums can be grouped by f.
func AlbumBucketField(f model.BucketField) error {
	_, _, err := albumEntity.bucketColumn(f)
	return err
}

// ArtistBucketField reports whether artists can be grouped by f.
func ArtistBucketField(f model.BucketField) error {
	_, _, err := artistEntity.bucketColumn(f)
	return err
}

// bucketColumn resolves f, with its granularity, failing on a field or granularity the entity cannot group by. A tag's
// id field groups like a multi-valued ref.
func (e criteriaEntity) bucketColumn(f model.BucketField) (bucketColumn, model.Granularity, error) {
	g := cmp.Or(f.Granularity, model.GranularityValue)
	col, ok := e.buckets[f.Field]
	if !ok && !e.columnsOnly {
		info, known := criteria.LookupField(f.Field)
		col, ok = bucketColumn{kind: bucketRefs}, known && info.IsTagID
	}
	if !ok {
		return col, g, fmt.Errorf("cannot group %s by %s", e.table, f.Field)
	}
	if !slices.Contains(bucketGranularities[col.kind], g) {
		return col, g, fmt.Errorf("cannot group %s by %s %s", e.table, f.Field, g)
	}
	return col, g, nil
}

// bucketSource is the SQL of a bucket field, per row.
type bucketSource struct {
	key   sqlb.SQL     // the bucket's key, as text and never NULL
	match sqlb.SQL     // the key's column, which an index can look up; "" for a computed key
	value sqlb.SQL     // the typed value
	name  sqlb.SQL     // a ref's name
	null  sqlb.Sqlizer // whether the API sends the row's value as null
	unset sqlb.Sqlizer // the null rows a key of "" misses, in a form the index of match can find
	join  sqlb.SQL
	args  []any
	multi bool // a row per item and value, so counts take distinct items
	ref   refTable
	order sqlb.SQL // an expansion's sort: its value's name in sort form, then its id
}

func (e criteriaEntity) bucketSource(f model.BucketField) (bucketSource, error) {
	col, g, err := e.bucketColumn(f)
	if err != nil {
		return bucketSource{}, err
	}
	if col.kind == bucketRefs {
		return e.refsSource(f.Field)
	}
	field, _ := e.fieldFor(f.Field)
	raw := cmp.Or(col.spelling, field.expr)
	src := bucketSource{value: "NULL", name: "NULL", join: col.join, ref: col.ref}
	nulls := sqlb.Or{sqlb.Eq{raw: nil}, sqlb.Eq{raw: ""}}
	if len(f.NullValues) > 0 {
		nulls = append(nulls, sqlb.Eq{raw: f.NullValues})
	}
	switch {
	case col.kind == bucketText:
		// The sort's own expression, collation included, so each bucket is exactly one run of the sort.
		sortForm, err := e.sortExpr(f.Field, false)
		if err != nil {
			return bucketSource{}, err
		}
		if g == model.GranularityLetter {
			src.key, nulls = letterKey(sortForm), sqlb.Or{}
		} else {
			src.key, src.value = "coalesce("+sortForm+", '')", raw
			// A NOCASE or NATSORT run holds every case of a value; a BINARY sort keeps each case in a run of its own.
			if folded := strings.ToLower(string(sortForm)); strings.Contains(folded, "collate nocase") ||
				strings.Contains(folded, "collate "+strings.ToLower(db.NaturalCollation)) {
				src.key = "lower(" + src.key + ")"
			}
		}
	case col.kind == bucketNumber && g == model.GranularityDecade:
		src.value = "(" + raw + " / 10) * 10"
	case col.kind == bucketNumber, g == model.GranularityValue && col.kind == bucketDate:
		src.value = raw
	case col.kind == bucketDate:
		digits := gg.If[sqlb.SQL](g == model.GranularityDecade, "3) || '0'", "4)")
		src.value = "CAST(substr(nullif(" + raw + ", ''), 1, " + digits + " AS INTEGER)"
	case col.kind == bucketTime:
		src.value = "strftime('" + timeFormats[g] + "', " + raw + " / 1000, 'unixepoch')"
		if g == model.GranularityYear {
			src.value = "CAST(" + src.value + " AS INTEGER)"
		}
	case col.kind == bucketRef:
		src.key, src.match, src.name, src.unset = "coalesce(CAST("+raw+" AS TEXT), '')", raw, col.name, sqlb.Eq{raw: nil}
		if col.null != "" {
			// Its null rows have ids of their own, but share the one null bucket. Ref columns are never NULL, and an
			// IS NULL arm would cost the lookup its index.
			src.key, src.unset = "CASE WHEN "+col.null+" THEN '' ELSE "+src.key+" END", sqlb.Expr(col.null)
			nulls = append(nulls, sqlb.Expr(col.null))
		}
	}
	src.key = cmp.Or(src.key, "coalesce(CAST("+src.value+" AS TEXT), '')")
	src.null = nulls
	return src, nil
}

// refsSource is the SQL of a multi-valued ref: a row per item and value, from a join table or the tags JSON, and one
// null row for an item with no value.
func (e criteriaEntity) refsSource(field string) (bucketSource, error) {
	t := e.table
	name := strings.TrimSuffix(field, "_id")
	src := bucketSource{value: "NULL", name: "NULL", multi: true, ref: tagRef}
	var key sqlb.SQL
	switch _, isRole := model.AllRoles[name]; {
	case isRole:
		src.join, src.args = t+"_artists ba ON ba."+t+"_id = "+t+".id AND ba.role = ?", []any{name}
		if e.hiddenArtist != "" {
			src.join, src.args = src.join+" AND ba.artist_id <> ?", append(src.args, e.hiddenArtist)
		}
		key, src.ref = "ba.artist_id", artistRef
	case slices.Contains(indexedTagNames, model.TagName(name)):
		src.join, key = t+"_tags bt ON bt."+t+"_id = "+t+".id", "bt.tag_id"
	default:
		info, _ := criteria.LookupField(field)
		path, err := sqlb.JSONPath(strings.TrimSuffix(info.Name(), "_id"))
		if err != nil {
			return bucketSource{}, err
		}
		src.join, key = "json_each("+t+".tags, "+path+") bt ON true", "json_extract(bt.value, '$.id')"
	}
	src.key, src.match, src.null = "coalesce("+key+", '')", key, sqlb.Eq{key: nil}
	src.unset = src.null
	return src, nil
}

// expansion is the source of a multi-valued field that a list expands by: a row per item and distinct value, with the
// value's name, and a null row for an item with none.
func (e criteriaEntity) expansion(field string) (bucketSource, error) {
	col, _, err := e.bucketColumn(model.BucketField{Field: field})
	if err == nil && col.kind != bucketRefs {
		err = fmt.Errorf("cannot expand %s by %s", e.table, field)
	}
	if err != nil {
		return bucketSource{}, err
	}
	src, err := e.refsSource(field)
	if err != nil {
		return bucketSource{}, err
	}
	t := e.table
	if src.ref.table == artistRef.table {
		// Each sub-role of a credit has its own row, which must not repeat the item.
		// No sub-role sorts before '', so most rows skip the probe.
		src.join += " AND (ba.sub_role = '' OR NOT EXISTS (SELECT 1 FROM " + t + "_artists d WHERE d.artist_id = ba.artist_id" +
			" AND d." + t + "_id = ba." + t + "_id AND d.role = ba.role AND d.sub_role < ba.sub_role))"
		src.join += " LEFT JOIN artist xv ON xv.id = " + src.match
		src.name, src.order = "xv.name", mapSortOrder("xv", "order_artist_name")
	} else {
		src.join += " LEFT JOIN tag xv ON xv.id = " + src.match
		src.name, src.order = "xv.tag_value", "(xv.tag_value collate nocase)"
	}
	src.order += ", " + src.match
	return src, nil
}

// letterKey is the letter of a sort form v: A to Z, or # with the last letter that sorts before v, so non-letters
// between two letters keep a run of their own under any collation.
func letterKey(v sqlb.SQL) sqlb.SQL {
	const lower, upper sqlb.SQL = "abcdefghijklmnopqrstuvwxyz", "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	first := "substr(" + v + ", 1, 1)"
	key := "CASE WHEN unicode(lower(" + first + ")) BETWEEN 97 AND 122 THEN upper(" + first + ")" +
		" WHEN " + v + " IS NULL OR " + v + " < 'a' THEN '#'"
	for i := len(lower) - 1; i > 0; i-- {
		key += " WHEN " + v + " >= '" + lower[i:i+1] + "' THEN '#" + upper[i:i+1] + "'"
	}
	return key + " ELSE '#A' END"
}

// BucketsByCriteria groups the matches of c by req.Field.
func (g grouping) BucketsByCriteria(ctx context.Context, c criteria.Criteria, req model.BucketRequest) (model.BucketPage, error) {
	if req.Order != model.BucketOrderList {
		// Facets count distinct items in their own order, so neither the list's expansion nor its sort apply.
		c.Expand, c.Sort = "", ""
	}
	set, err := g.setOf(ctx, c)
	if err != nil {
		return model.BucketPage{}, err
	}
	if req.Order != model.BucketOrderList {
		visible := func() (bucketSet, error) {
			return g.setOf(ctx, criteria.Criteria{HideUnknownArtist: c.HideUnknownArtist})
		}
		return g.facets(ctx, set, visible, req)
	}
	return g.listBuckets(ctx, set, req)
}

// StatsByCriteria aggregates fields over the distinct items c matches, with a row per field.
func (g grouping) StatsByCriteria(ctx context.Context, c criteria.Criteria, fields []model.StatField) (map[string]model.FieldStats, error) {
	res := make(map[string]model.FieldStats, len(fields))
	if len(fields) == 0 {
		return res, nil
	}
	c.Expand, c.Sort = "", ""
	set, err := g.setOf(ctx, c)
	if err != nil {
		return nil, err
	}
	// A subquery, since an artist's row groups its libraries and its counts are aggregates.
	values := set.rows
	arms := make([]any, len(fields))
	for i, f := range fields {
		field, ok := set.entity.fieldFor(f.Field)
		if !ok || field.expr == "" || field.joinType != smartPlaylistJoinNone {
			return nil, fmt.Errorf("cannot aggregate %s by %s", set.entity.table, f.Field)
		}
		v := "v" + sqlb.Int(i)
		values = values.Columns(field.expr + " AS " + v)
		nulls := sqlb.Or{sqlb.Eq{v: ""}}
		if len(f.NullValues) > 0 {
			nulls = append(nulls, sqlb.Eq{v: f.NullValues})
		}
		kept := sqlb.Expr("CASE WHEN ? THEN NULL ELSE "+v+" END", nulls)
		arms[i] = sqlb.Select(sqlb.Int(i)+" AS field", "total("+v+") AS sum").
			ColumnExpr("min(?) AS min", kept).ColumnExpr("max(?) AS max", kept).From("stat_rows")
	}
	q := sqlb.Expr("WITH stat_rows AS MATERIALIZED (?) "+sqlb.Join(slices.Repeat([]sqlb.SQL{"?"}, len(arms)), " UNION ALL "),
		append([]any{values}, arms...)...)
	rows, err := q.All[[]statRow](ctx, g.db)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		res[fields[row.Field].Field] = row.FieldStats
	}
	return res, nil
}

type statRow struct {
	Field int
	model.FieldStats
}

// listBuckets groups set by req.Field into runs of the list order, with the offset of each run's first row.
func (r sqlRepository) listBuckets(ctx context.Context, set bucketSet, req model.BucketRequest) (model.BucketPage, error) {
	if req.Text != "" || len(req.Selected) > 0 {
		return model.BucketPage{}, errors.New("list order takes no text or selected keys")
	}
	src, err := set.listSource(req.Field)
	if err != nil {
		return model.BucketPage{}, err
	}
	// Any row of a contiguous run orders it. Bare columns keep the sort's collation, which an aggregate would lose.
	rows, order := carryOrder(src.rows(set.joined), set.order, "")
	all, err := r.queryBuckets(ctx, orderBy(grouped(rows), order).OrderBy("k"))
	if err != nil {
		return model.BucketPage{}, err
	}
	var offset int64
	for i := range all {
		all[i].Offset, offset = offset, offset+all[i].Count
	}
	page := model.BucketPage{Buckets: pageOf(all, req.Offset, req.Limit)}
	if req.Total {
		page.Total = int64(len(all))
	}
	return page, nil
}

// rows adds the per-row bucket columns to sq: k, v, n and z.
func (src bucketSource) rows(sq sqlb.SelectBuilder) sqlb.SelectBuilder {
	sq = sq.Columns(src.key+" AS k", src.value+" AS v", src.name+" AS n").ColumnExpr("? AS z", src.null)
	if src.join != "" {
		sq = sq.LeftJoin(src.join, src.args...)
	}
	return sq
}

// grouped groups rows, built by bucketSource.rows, into buckets.
func grouped(rows sqlb.SelectBuilder) sqlb.SelectBuilder {
	return sqlb.Select("k AS key", "min(v) AS value", "coalesce(min(n), '') AS name", "count(*) AS count",
		`min(z) AS "null"`, "count(DISTINCT v) > 1 AS mixed").
		With("bucket_rows AS (?)", rows).From("bucket_rows").GroupBy("k")
}

// queryBuckets runs a grouped query, leaving out the value and name of null buckets.
func (r sqlRepository) queryBuckets(ctx context.Context, sq sqlb.SelectBuilder) ([]model.Bucket, error) {
	res, err := r.queryAll[[]model.Bucket](ctx, sq)
	for i := range res {
		res[i] = clearNull(res[i])
	}
	return res, err
}

func clearNull(b model.Bucket) model.Bucket {
	if b.Null {
		b.Value, b.Name = nil, ""
	}
	return b
}

// pageOf returns the window of s at offset, with every bucket after it when limit is 0.
func pageOf(s []model.Bucket, offset, limit int) []model.Bucket {
	start := min(max(offset, 0), len(s))
	end := len(s)
	if limit > 0 {
		end = min(start+limit, end)
	}
	return s[start:end]
}

// sectionPath is the section keys of a row, outer level first; K2 is "" for one level.
type sectionPath struct{ K1, K2 string }

// SectionsByCriteria returns the buckets of levels on page's rows, with whole counts, first-row offsets and the
// second level nested. Like list-order buckets, it trusts the list to sort by the levels first.
func (g grouping) SectionsByCriteria(ctx context.Context, page criteria.Criteria, levels []model.BucketField) ([]model.Section, error) {
	set, err := g.setOf(ctx, page)
	if err != nil {
		return nil, err
	}
	if len(levels) == 0 || len(levels) > 2 {
		return nil, fmt.Errorf("sections need one or two levels, got %d", len(levels))
	}
	srcs := make([]bucketSource, len(levels))
	for i, l := range levels {
		if srcs[i], err = set.listSource(l); err != nil {
			return nil, err
		}
	}
	nested, k2 := len(srcs) == 2, sqlb.SQL("''")
	if nested {
		k2 = srcs[1].key
	}
	keyed := set.paged.Columns(srcs[0].key+" AS k1", k2+" AS k2")
	listed, start := keyed, 0
	if page.Limit > 0 {
		listed, start = keyed.Limit(uint64(page.Limit)).Offset(uint64(page.Offset)), page.Offset
	}
	paths, err := g.queryAll[[]sectionPath](ctx, listed)
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return []model.Section{}, nil
	}
	first, run1, run2 := paths[0], 1, 1
	for run1 < len(paths) && paths[run1].K1 == first.K1 {
		run1++
	}
	for run2 < len(paths) && paths[run2] == first {
		run2++
	}
	// The first sections end on the page when a later section follows them there or the list ends there.
	firstEnd := run1 < len(paths) || len(paths) < page.Limit
	paths = slices.Compact(paths)

	outerKeys := slices.Compact(slice.Map(paths, func(p sectionPath) string { return p.K1 }))
	outer, err := g.queryBuckets(ctx, grouped(srcs[0].rows(set.rows).Where(srcs[0].lookup(outerKeys))).
		Where(sqlb.Eq{"k": outerKeys}))
	if err != nil {
		return nil, err
	}
	byKey := slice.ToMap(outer, func(b model.Bucket) (string, model.Bucket) { return b.Key, b })
	inner := map[sectionPath]model.Bucket{}
	if nested {
		innerKeys := slice.Map(paths, func(p sectionPath) string { return p.K2 })
		rows := srcs[1].rows(set.rows).Columns(srcs[0].key + " AS p").
			Where(srcs[0].lookup(outerKeys)).Where(srcs[1].lookup(innerKeys))
		groups, err := g.queryAll[[]sectionRow](ctx, grouped(rows).Columns("p AS parent").GroupBy("p").
			Where(sqlb.Eq{"p": outerKeys, "k": innerKeys}))
		if err != nil {
			return nil, err
		}
		for _, g := range groups {
			inner[sectionPath{g.Parent, g.Key}] = clearNull(g.Bucket)
		}
	}

	type skippedRows struct{ K1, K2 int64 }
	var before skippedRows
	switch {
	case start == 0:
	case firstEnd:
		// Their rows before the page are their whole counts less their rows on it.
		before = skippedRows{byKey[first.K1].Count - int64(run1), inner[first].Count - int64(run2)}
	default:
		// The first sections may start before the page: count their rows among the rows the page skips.
		before, err = g.queryOne[skippedRows](ctx, sqlb.Select().
			ColumnExpr("coalesce(sum(k1 = ?), 0) AS k1", first.K1).
			ColumnExpr("coalesce(sum(k1 = ? AND k2 = ?), 0) AS k2", first.K1, first.K2).
			With("skipped AS (?)", keyed.Limit(uint64(start))).From("skipped"))
		if err != nil {
			return nil, err
		}
	}

	res := make([]model.Section, 0, len(outerKeys))
	next := [2]int64{int64(start) - before.K1, int64(start) - before.K2}
	for i, p := range paths {
		if i == 0 || p.K1 != paths[i-1].K1 {
			s := model.Section{Bucket: byKey[p.K1]}
			s.Offset, next[0] = next[0], next[0]+s.Count
			res = append(res, s)
		}
		if nested {
			s := model.Section{Bucket: inner[p]}
			s.Offset, next[1] = next[1], next[1]+s.Count
			res[len(res)-1].Sections = append(res[len(res)-1].Sections, s)
		}
	}
	return res, nil
}

// lookup narrows rows to keys through the key's own column, so an index can find them instead of a scan of the set.
func (src bucketSource) lookup(keys []string) sqlb.Sqlizer {
	if src.match == "" {
		return sqlb.And{}
	}
	if slices.Contains(keys, "") {
		return sqlb.Or{sqlb.Eq{src.match: keys}, src.unset}
	}
	return sqlb.Eq{src.match: keys}
}

// sectionRow is a second-level section's bucket, with its first-level key.
type sectionRow struct {
	model.Bucket
	Parent string
}

// listSource is bucketSource for list order, which keeps the values of a multi-valued field together only when the
// set expands by it.
func (s bucketSet) listSource(f model.BucketField) (bucketSource, error) {
	src, err := s.entity.bucketSource(f)
	switch {
	case err != nil || !src.multi:
		return src, err
	case f.Field == s.expand:
		return s.expanded, nil
	}
	return src, fmt.Errorf("cannot group %s by %s in list order", s.entity.table, f.Field)
}

// facets counts the distinct items of each non-null value of req.Field, in req.Order, with the selected buckets
// wherever they rank. A selected bucket no match has comes last, with count 0, when the user can see it at all.
func (r sqlRepository) facets(ctx context.Context, set bucketSet, visible func() (bucketSet, error), req model.BucketRequest) (model.BucketPage, error) {
	src, err := set.entity.bucketSource(req.Field)
	if err != nil {
		return model.BucketPage{}, err
	}
	if req.Field.Granularity == model.GranularityLetter {
		// Only list order keeps the non-letters between two letters apart, so facets count every non-letter as #.
		src.key = "substr(" + src.key + ", 1, 1)"
	}
	if field, _ := set.entity.fieldFor(req.Field.Field); field.lowercase {
		req.SelectedValues = lowercaseOperand(req.SelectedValues).([]any)
	}
	selected, err := r.selectedKeys(ctx, src.ref, req)
	if err != nil {
		return model.BucketPage{}, err
	}
	ranked, err := src.ranked(set, req, selected)
	if err != nil {
		return model.BucketPage{}, err
	}
	page := sqlb.And{sqlb.Gt{"rn": req.Offset}}
	if req.Limit > 0 {
		page = append(page, sqlb.LtOrEq{"rn": req.Offset + req.Limit})
	}
	var where sqlb.Sqlizer = page
	if !req.SelectedInPlace {
		where = sqlb.Or{page, sqlb.Expr("selected")}
	}
	rows, err := r.queryAll[[]facetRow](ctx, sqlb.Select("*").With("ranked AS (?)", ranked).From("ranked").
		Where(where).OrderBy("rn"))
	if err != nil {
		return model.BucketPage{}, err
	}
	res := model.BucketPage{Buckets: make([]model.Bucket, len(rows))}
	for i := range rows {
		res.Buckets[i] = rows[i].Bucket
	}
	switch {
	case !req.Total:
	case len(rows) > 0:
		res.Total = rows[0].Total
	case req.Offset > 0:
		// A page past the last bucket still has buckets before it.
		if res.Total, err = r.queryValue[int64](ctx, sqlb.Expr("SELECT count(*) FROM (?)", ranked)); err != nil {
			return model.BucketPage{}, err
		}
	}
	if req.SelectedInPlace {
		return res, nil
	}
	unmatched, err := r.unmatchedFacets(ctx, src, visible, req, selected, res.Buckets)
	res.Buckets = append(res.Buckets, unmatched...)
	return res, err
}

// unmatchedFacets returns, with count 0, the selected buckets that the user can see but facets did not return.
func (r sqlRepository) unmatchedFacets(ctx context.Context, src bucketSource, visible func() (bucketSet, error),
	req model.BucketRequest, selected []string, returned []model.Bucket) ([]model.Bucket, error) {
	keys := slice.Map(returned, func(b model.Bucket) string { return b.Key })
	var lookups []sqlb.Sqlizer
	for _, k := range slices.DeleteFunc(slices.Clone(selected), func(k string) bool { return slices.Contains(keys, k) }) {
		lookups = append(lookups, sqlb.Eq{cmp.Or(src.match, src.key): k})
	}
	// Each value usually has its own bucket, so fewer value buckets than values means some value matched nothing.
	byValue := slice.Filter(returned, func(b model.Bucket) bool { return b.Selected && !slices.Contains(selected, b.Key) })
	if len(byValue) < len(req.SelectedValues) {
		for _, v := range req.SelectedValues {
			lookups = append(lookups, sqlb.Eq{src.value: v})
		}
	}
	if len(lookups) == 0 {
		return nil, nil
	}
	all, err := visible()
	if err != nil {
		return nil, err
	}
	var res []model.Bucket
	for _, lookup := range lookups {
		// One row proves the bucket exists, so the scan stops at the first match instead of counting them all.
		one := all
		one.rows = all.rows.Where(lookup).Limit(1)
		ranked, err := src.ranked(one, req, nil)
		if err != nil {
			return nil, err
		}
		rows, err := r.queryAll[[]facetRow](ctx, sqlb.Select("*").With("ranked AS (?)", ranked).From("ranked").
			Where(sqlb.NotEq{"key": keys}))
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			keys = append(keys, row.Key)
			row.Count, row.Selected = 0, true
			res = append(res, row.Bucket)
		}
	}
	return res, nil
}

// ranked numbers the facet buckets of set in req.Order, as rn, next to the number of buckets, as total, and whether
// selected or req.SelectedValues picks each.
func (src bucketSource) ranked(set bucketSet, req model.BucketRequest, selected []string) (sqlb.SelectBuilder, error) {
	count, rows := sqlb.SQL("count(*)"), set.rows
	if src.multi {
		// Facets skip null rows, so an inner join finds the same rows and lets SQLite start from the value's index.
		count, rows, src.join = "count(DISTINCT i)", rows.Join(src.join, src.args...), ""
	}
	groups := sqlb.Select("k", "min(v) AS v", "min(n) AS n", count+" AS c", "count(DISTINCT v) > 1 AS m").
		ColumnExpr("max(?) AS s", sqlb.Eq{"v": req.SelectedValues}).
		From("bucket_rows").Where(sqlb.Expr("NOT z")).GroupBy("k")
	label := "coalesce(" + gg.If(src.ref.name != "", src.ref.name+", ", "") + "facet.n, facet.v, facet.k)"
	order, err := facetOrder(req, src.ref, label)
	if err != nil {
		return sqlb.SelectBuilder{}, err
	}
	ranked := sqlb.Select("k AS key", "v AS value", "coalesce("+label+", '') AS name", "c AS count", "m AS mixed",
		"row_number() OVER (ORDER BY "+order+") AS rn", "count(*) OVER () AS total").
		ColumnExpr("(? OR facet.s) AS selected", sqlb.Eq{"facet.k": selected}).
		With("bucket_rows AS (?)", src.rows(rows).Columns(set.item+" AS i")).
		With("facet AS (?)", groups).From("facet").Where(facetText(req.Text, src.ref, label))
	if src.ref.table != "" {
		ranked = ranked.LeftJoin(src.ref.table + " ON " + src.ref.table + ".id = facet.k")
	}
	return ranked, nil
}

// selectedKeys returns req.Selected with the ids of the refs req.SelectedNames names.
func (r sqlRepository) selectedKeys(ctx context.Context, ref refTable, req model.BucketRequest) ([]string, error) {
	selected := slices.Clone(req.Selected)
	if len(req.SelectedNames) == 0 || ref.table == "" {
		return selected, nil
	}
	name := cmp.Or(ref.name, ref.table+".name")
	ids, err := sqlb.Select(ref.table + ".id").From(ref.table).
		Where(sqlb.Eq{name + " COLLATE NOCASE": req.SelectedNames}).Column[string](ctx, r.db)
	return append(selected, ids...), err
}

// facetRow is a facet bucket with the number of buckets of every page.
type facetRow struct {
	model.Bucket
	Total int64
}

// facetOrder is the ORDER BY of facet buckets, which ends with the key so ties keep one order.
func facetOrder(req model.BucketRequest, ref refTable, label sqlb.SQL) (sqlb.SQL, error) {
	byLabel := label + " COLLATE NOCASE"
	switch req.Order {
	case model.BucketOrderCountDesc:
		return "facet.c DESC, " + byLabel + ", facet.k", nil
	case model.BucketOrderCount:
		return "facet.c, " + byLabel + ", facet.k", nil
	case model.BucketOrderLabel:
		return byLabel + ", facet.k", nil
	case model.BucketOrderLabelDesc:
		return byLabel + " DESC, facet.k DESC", nil
	case model.BucketOrderRef:
		if ref.entity == nil {
			return "", fmt.Errorf("%s buckets have no ref order", req.Field.Field)
		}
		c := newSmartPlaylistCriteria(criteria.Criteria{Sort: req.RefSort}, withCriteriaEntity(*ref.entity))
		order, err := c.sortSQL(c.OrderByFields())
		if err != nil {
			return "", err
		}
		return order + ", facet.k", nil
	case model.BucketOrderList:
	}
	return "", fmt.Errorf("facets cannot take bucket order %q", req.Order)
}

// facetText keeps the buckets whose label, folded like a sort form, or whose ref's own sort form has a word starting
// with each word of text.
func facetText(text string, ref refTable, label sqlb.SQL) sqlb.And {
	var conds sqlb.And
	for w := range strings.FieldsSeq(str.SanitizeFieldForSorting(text)) {
		pattern := "% " + likeEscaper.Replace(w) + "%"
		match := sqlb.Or{likeCond("' ' || SORTFOLD(CAST("+label+" AS TEXT))", pattern, false)}
		if ref.words != "" {
			match = append(match, likeCond("' ' || "+ref.words, pattern, false))
		}
		conds = append(conds, match)
	}
	return conds
}
