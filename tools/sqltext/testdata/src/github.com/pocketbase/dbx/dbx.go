package dbx

type Query struct{}

type Builder interface {
	NewQuery(string) *Query
}

type DB struct{}

func (*DB) NewQuery(string) *Query { return nil }
