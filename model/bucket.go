package model

// Granularity is how coarsely a bucket field groups its values.
type Granularity string

const (
	GranularityValue  Granularity = "value"
	GranularityLetter Granularity = "letter"
	GranularityDecade Granularity = "decade"
	GranularityYear   Granularity = "year"
	GranularityMonth  Granularity = "month"
	GranularityDay    Granularity = "day"
)

// BucketField is what buckets group by.
type BucketField struct {
	// Field is a criteria field: a column ("year", "title", "dateadded"), a single ref id ("album_id", "library_id"),
	// or a multi-valued ref id ("genre_id", "<tag>_id", "<role>_id").
	Field       string
	Granularity Granularity // "" groups by value
	NullValues  []any       // values the API sends as null: their rows fall in a null bucket
}

// BucketOrder is the order of the buckets of a page.
type BucketOrder string

const (
	BucketOrderList      BucketOrder = "list" // contiguous runs in list order, with offsets
	BucketOrderCountDesc BucketOrder = "-count"
	BucketOrderCount     BucketOrder = "count"
	BucketOrderLabel     BucketOrder = "label"
	BucketOrderLabelDesc BucketOrder = "-label"
	BucketOrderRef       BucketOrder = "ref" // by RefSort
)

// BucketRequest asks for one page of the buckets of a field.
type BucketRequest struct {
	Field   BucketField
	Order   BucketOrder
	RefSort string // with BucketOrderRef: a criteria sort of the ref's entity ("-year", "album")
	Text    string // keeps buckets whose label has a word starting with each word of Text
	// Selected keys are always returned, even past Limit, and with Count 0 when no match has them, unless
	// SelectedInPlace; not with BucketOrderList.
	Selected      []string
	SelectedNames []string // ref names whose keys Selected gets, matched ignoring case
	// SelectedValues, with GranularityValue, selects the buckets of the rows whose stored value is one of them, like
	// Selected.
	SelectedValues []any
	// SelectedInPlace marks the selected buckets where they rank, so a page returns no others.
	SelectedInPlace bool
	Offset          int
	Limit           int  // 0 returns every bucket
	Total           bool // fills BucketPage.Total with the number of distinct keys
}

// Bucket is one group of the matches. In list order, rows Offset to Offset+Count-1 of the list are exactly its rows.
type Bucket struct {
	Key   string // ref id, text value's sort form lowercased, letter run or period; "" for SQL NULL and empty values
	Value any    // int64, float64 or string for scalar value, decade, year, month and day; nil otherwise
	Name  string // a ref's display name
	// Null: the API sends the bucket's value as null. In list order such runs keep their own keys, as they can sort apart.
	Null     bool
	Mixed    bool  // a text value bucket holds several spellings, so no single value selects exactly its rows
	Selected bool  // the request's Selected, SelectedNames or SelectedValues picks it
	Count    int64 // rows in list order and sections; distinct items otherwise
	Offset   int64 // first row of the bucket, in list order and sections
}

// BucketPage is a page of buckets.
type BucketPage struct {
	Buckets []Bucket
	Total   int64
}

// Section is a bucket that overlaps a list page, with its whole count and the offset of its first row.
type Section struct {
	Bucket
	Sections []Section // the second level, nested
}

// StatField is a field to aggregate.
type StatField struct {
	Field      string // a criteria column field
	NullValues []any  // values the API sends as null, left out of Min and Max
}

// FieldStats holds the aggregates of a field over distinct items.
type FieldStats struct {
	Sum      float64 // 0 when no item has a value
	Min, Max any     // int64, float64 or string; nil when every value is null
}
