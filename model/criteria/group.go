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

type GroupMode int

const (
	GroupRows GroupMode = iota
	GroupCounts
	GroupStats
	GroupIndex
	GroupDistinctCount
)

// Grouping projects up to two levels in list order, or summarizes fields.
type Grouping struct {
	Fields []GroupField
	Mode   GroupMode
	Order  string
	// RefSort orders buckets by the fields of the album or artist they name, and replaces Order.
	RefSort string
	Keys    []string
	Limit   int
	Offset  int
}

type GroupRow struct {
	ID               string
	Key, Label       string
	SubKey, SubLabel string
	Count            int
	Total            int
	Variants         bool
	Min, Max         string
	Sum              float64
}

type GroupCursor = iter.Seq2[GroupRow, error]
