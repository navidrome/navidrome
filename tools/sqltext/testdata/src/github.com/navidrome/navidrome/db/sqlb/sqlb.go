package sqlb

type SQL string

func Expr(sql SQL, args ...any) SQL { return SQL(string(sql)) }
