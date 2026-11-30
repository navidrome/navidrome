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

type DB struct{}

func (*DB) NewQuery(string) *Query { return nil }

type Params map[string]any

type HashExp map[string]any

type Expression interface{}

func NewExp(e string, params ...Params) Expression { return nil }
