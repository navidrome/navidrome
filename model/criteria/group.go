package criteria

import "iter"

type GroupField struct {
	Name     string
	Multi    bool
	NullZero bool
	Order    []SortField
}

// Grouping projects up to two levels in list order, or summarizes a single field.
type Grouping struct {
	Fields []GroupField
	Counts bool
	Stats  bool
}

type GroupRow struct {
	ID               string
	Key, Label       string
	SubKey, SubLabel string
	Count            int
	Variants         bool
	Min, Max         string
	Sum              float64
}

type GroupCursor = iter.Seq2[GroupRow, error]
