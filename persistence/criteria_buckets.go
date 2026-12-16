package persistence

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/navidrome/navidrome/consts"
	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/navidrome/navidrome/model"
	"github.com/navidrome/navidrome/model/criteria"
	"github.com/navidrome/navidrome/utils/gg"
)

// bucketSet is what the engine groups: the matches of c in list order, before paging.
type bucketSet struct {
	// rows has the FROM, WHERE, library filter and the joins the WHERE reads; no columns, order or LIMIT. Counts
	// read it, since SQLite probes an unused LEFT JOIN for every row of an aggregate.
	rows   sqlb.SelectBuilder
	sorted sqlb.SelectBuilder // the same matches, with the joins and ORDER BY of the list
	// paged is sorted with the list page's own WHERE, so page scans take the page's index and whole-set scans don't.
	paged  sqlb.SelectBuilder
	order  []sortTerm // the ORDER BY terms of sorted
	item   sqlb.SQL   // the item id column
	entity criteriaEntity
}

type sortTerm struct {
	expr sqlb.SQL
	desc bool
}

func (t sortTerm) sql() sqlb.SQL { return t.expr + gg.If[sqlb.SQL](t.desc, " desc", " asc") }

// sortTerms splits the list's ORDER BY into its terms, the rowid tie-break included.
func (c smartPlaylistCriteria) sortTerms(fields []criteria.SortField) ([]sortTerm, error) {
	order, err := c.sortSQL(fields)
	if err != nil {
		return nil, err
	}
	var terms []sortTerm
	for _, part := range sqlb.Split(order, ',') {
		f := sqlb.Split(part, ' ')
		terms = append(terms, sortTerm{expr: f[0], desc: len(f) > 1 && f[1] == "desc"})
	}
	return append(terms, sortTerm{expr: c.entity.table + ".rowid"}), nil
}

func orderBy(sq sqlb.SelectBuilder, terms []sortTerm) sqlb.SelectBuilder {
	for _, t := range terms {
		sq = sq.OrderBy(t.sql())
	}
	return sq
}

// itemSet is the bucket set of an entity whose rows are its items: tracks and albums.
func (r sqlRepository) itemSet(ctx context.Context, c smartPlaylistCriteria) (bucketSet, error) {
	fields := c.OrderByFields()
	terms, err := c.sortTerms(fields)
	if err != nil {
		return bucketSet{}, err
	}
	from := r.applyLibraryFilter(ctx, sqlb.Select().From(r.tableName))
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
		sorted: c.applyFilterJoins(orderBy(base, terms), c.requiredJoins(), userID),
		paged:  c.applyFilterJoins(orderBy(listed, terms), c.requiredJoins(), userID),
		order:  terms, item: c.entity.table + ".id", entity: c.entity,
	}, nil
}

func (r sqlRepository) countSet(ctx context.Context, set bucketSet) (int64, error) {
	return r.queryValue[int64](ctx, sqlb.Expr("SELECT count(*) FROM (?)", set.rows.Columns(set.item)))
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
}

var (
	unknownAlbum = sqlb.SQL("media_file.album = '" + consts.UnknownAlbum + "'")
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
		"album_id":       {kind: bucketRef, name: "media_file.album", null: unknownAlbum},
		"library_id":     {kind: bucketRef, name: "library.name", join: "library ON library.id = media_file.library_id"},
		"genre_id":       {kind: bucketRefs},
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
	_, _, err := trackEntity.bucketColumn(f)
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
	value sqlb.SQL     // the typed value
	name  sqlb.SQL     // a ref's name
	null  sqlb.Sqlizer // whether the API sends the row's value as null
	join  sqlb.SQL
}

func (e criteriaEntity) bucketSource(f model.BucketField) (bucketSource, error) {
	col, g, err := e.bucketColumn(f)
	if err != nil {
		return bucketSource{}, err
	}
	field, _ := e.fieldFor(f.Field)
	raw := cmp.Or(col.spelling, field.expr)
	src := bucketSource{value: "NULL", name: "NULL", join: col.join}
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
			// Folded like NOCASE and NATSORT equality, so keys compare as the sort does in Go and in SQL.
			src.key, src.value = "lower(coalesce("+sortForm+", ''))", raw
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
		src.key, src.name = "coalesce(CAST("+raw+" AS TEXT), '')", col.name
		if col.null != "" {
			nulls = append(nulls, sqlb.Expr(col.null))
		}
	default:
		return bucketSource{}, fmt.Errorf("grouping %s by %s is not supported yet", e.table, f.Field)
	}
	src.key = cmp.Or(src.key, "coalesce(CAST("+src.value+" AS TEXT), '')")
	src.null = nulls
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

// buckets groups set by req.Field into runs of the list order, with the offset of each run's first row.
func (r sqlRepository) buckets(ctx context.Context, set bucketSet, req model.BucketRequest) (model.BucketPage, error) {
	if req.Order != model.BucketOrderList || req.Text != "" || len(req.Selected) > 0 {
		return model.BucketPage{}, fmt.Errorf("unsupported bucket request: order %q, text %q, %d selected",
			req.Order, req.Text, len(req.Selected))
	}
	src, err := set.entity.bucketSource(req.Field)
	if err != nil {
		return model.BucketPage{}, err
	}
	rows := src.rows(set.sorted.RemoveOrderBy())
	// Any row of a contiguous run orders it. Bare columns keep the sort's collation, which an aggregate would lose.
	groupOrder := make([]sqlb.SQL, 0, len(set.order)+1)
	for i, t := range set.order {
		col := "o" + sqlb.Int(i)
		rows = rows.Columns(t.expr + " AS " + col)
		groupOrder = append(groupOrder, sortTerm{expr: col, desc: t.desc}.sql())
	}
	all, err := r.queryBuckets(ctx, grouped(rows).OrderBy(append(groupOrder, "k")...))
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
		sq = sq.LeftJoin(src.join)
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
		if res[i].Null {
			res[i].Value, res[i].Name = nil, ""
		}
	}
	return res, err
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

// sections returns the buckets of levels that overlap page's rows, each with its whole count and the offset of its
// first row. Like list-order buckets, it trusts the list to sort by the levels first.
func (r sqlRepository) sections(ctx context.Context, set bucketSet, page criteria.Criteria, levels []model.BucketField) ([]model.Section, error) {
	if len(levels) != 1 {
		return nil, fmt.Errorf("sections need one level, got %d", len(levels))
	}
	src, err := set.entity.bucketSource(levels[0])
	if err != nil {
		return nil, err
	}
	listed := set.paged.Columns(src.key + " AS k")
	start := 0
	if page.Limit > 0 {
		listed, start = listed.Limit(uint64(page.Limit)).Offset(uint64(page.Offset)), page.Offset
	}
	keys, err := listed.Column[string](ctx, r.db)
	if err != nil {
		return nil, err
	}
	keys = slices.Compact(keys)
	if len(keys) == 0 {
		return []model.Section{}, nil
	}

	offset := int64(start)
	if start > 0 {
		// The first section may start before the page: count its rows among the rows the page skips.
		skipped := set.paged.Columns(src.key + " AS k").Limit(uint64(start))
		before, err := r.queryValue[int64](ctx, sqlb.Expr("SELECT count(*) FROM (?) WHERE k = ?", skipped, keys[0]))
		if err != nil {
			return nil, err
		}
		offset -= before
	}
	groups, err := r.queryBuckets(ctx, grouped(src.rows(set.rows)).Where(sqlb.Eq{"k": keys}))
	if err != nil {
		return nil, err
	}
	byKey := make(map[string]model.Bucket, len(groups))
	for _, b := range groups {
		byKey[b.Key] = b
	}
	res := make([]model.Section, len(keys))
	for i, k := range keys {
		res[i].Bucket = byKey[k]
		res[i].Offset, offset = offset, offset+res[i].Count
	}
	return res, nil
}
