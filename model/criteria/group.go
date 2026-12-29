package criteria

import "iter"

type GroupField struct {
	Name        string
	Granularity string
	Multi       bool
	NullZero    bool
	Timestamp   bool
	Order       []SortField
}

// Positions covers the requested page, optionally including earlier rows in list order.
// Before and After count omitted rows in the first and last sections.
type Positions struct {
	Rows   iter.Seq2[Position, error]
	Offset int
	Before int
	After  int
}

type Position struct {
	ID               string
	Key, Label       string
	SubKey, SubLabel string
}

type GroupMode int

const (
	GroupCounts GroupMode = iota
	GroupIndex
	GroupDistinctCount
)

// Grouping counts values independently of the list's page.
type Grouping struct {
	Field GroupField
	Mode  GroupMode
	Order string
	// RefSort orders buckets by the fields of the album or artist they name, and replaces Order.
	RefSort string
	Limit   int
	Offset  int
}

type GroupRow struct {
	Key, Label string
	Count      int
	Total      int
	Variants   bool
}

type GroupCursor = iter.Seq2[GroupRow, error]
