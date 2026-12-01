package dbx

type Query struct{}

func (*Query) Execute() error { return nil }

type SelectQuery struct{}

type ModelQuery struct{}

func (*ModelQuery) Insert() error { return nil }

type Builder interface {
	NewQuery(string) *Query
	Select(...string) *SelectQuery
	Model(any) *ModelQuery
}

type DB struct {
	Builder
}

func (*DB) Transactional(func(*Tx) error) error { return nil }

func (*DB) QuoteTableName(string) string { return "" }

type Tx struct {
	Builder
}

type Params map[string]any

type NullStringMap map[string]any

type HashExp map[string]any

type Expression interface{}

func NewExp(e string, params ...Params) Expression { return nil }

func NewQuery(db *DB, executor any, sql string) *Query { return nil }
