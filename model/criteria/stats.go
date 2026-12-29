package criteria

type StatField struct {
	Name     string
	NullZero bool
}

// Stats counts matching items once, even when a multi-valued field expands the list.
type Stats struct {
	Count  int
	Fields map[string]FieldStats
}

type FieldStats struct {
	Min, Max string
	Sum      float64
}
