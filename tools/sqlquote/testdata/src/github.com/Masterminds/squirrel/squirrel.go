package squirrel

type Sqlizer interface {
	ToSql() (string, []any, error)
}

type SelectBuilder struct{}

func Select(columns ...string) SelectBuilder { return SelectBuilder{} }

func (b SelectBuilder) LeftJoin(join string, rest ...any) SelectBuilder { return b }

func (b SelectBuilder) ToSql() (string, []any, error) { return "", nil, nil }

func Expr(sql string, args ...any) Sqlizer { return nil }
