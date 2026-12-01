package a

import (
	"context"
	"database/sql"

	"github.com/navidrome/navidrome/db/sqlb"
	"github.com/pocketbase/dbx"
)

const table = "album"

type local string

func conversions(userID string, s sqlb.SQL) {
	_ = sqlb.SQL("select 1")
	_ = sqlb.SQL("select * from " + table)
	_ = sqlb.SQL(userID)                  // want `do not convert runtime text to sqlb.SQL`
	_ = sqlb.SQL("id = '" + userID + "'") // want `do not convert runtime text to sqlb.SQL`
	_ = sqlb.SQL(string(s))               // want `do not convert runtime text to sqlb.SQL`
	_ = sqlb.Expr("id = ?", userID)       // a bound value is fine
	_ = local(userID)                     // another string type is not SQL
	_ = string(s)
}

func queries(ctx context.Context, db *sql.DB, tx *sql.Tx, conn *sql.Conn, b dbx.Builder, d *dbx.DB, q sqlb.SQL, raw string) {
	_ = b.NewQuery("select 1")
	_ = b.NewQuery(string(q))
	_ = b.NewQuery(raw)             // want `pass dbx.Builder.NewQuery SQL text`
	_ = d.NewQuery("select " + raw) // want `pass dbx.Builder.NewQuery SQL text`
	_, _ = db.ExecContext(ctx, "delete from t where id = ?", raw)
	_, _ = db.ExecContext(ctx, raw) // want `pass sql.DB.ExecContext SQL text`
	_, _ = db.Query(raw)            // want `pass sql.DB.Query SQL text`
	_ = tx.QueryRowContext(ctx, string(q))
	_, _ = conn.ExecContext(ctx, "ANALYZE "+raw) // want `pass sql.Conn.ExecContext SQL text`
}

type execer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

type rowQueryer interface {
	QueryRow(query string, args ...any) *sql.Row
}

func interfaceQueries(ctx context.Context, e execer, r rowQueryer, q sqlb.SQL, raw string) {
	_, _ = e.ExecContext(ctx, "delete from t where id = ?", raw)
	_, _ = e.ExecContext(ctx, string(q))
	_, _ = e.ExecContext(ctx, "delete from "+raw) // want `pass a.execer.ExecContext SQL text`
	_ = r.QueryRow(raw)                           // want `pass a.rowQueryer.QueryRow SQL text`
}

type cache struct{}

func (cache) Query(key int) string                { return "" }
func (cache) Exec(name []string)                  {}
func (cache) PrepareContext(ctx context.Context)  {}
func (cache) QueryRow(q sqlb.SQL, args ...string) {}

func sameNameOtherShape(ctx context.Context, c cache, raw string) {
	_ = c.Query(len(raw))
	c.Exec([]string{raw})
	c.PrepareContext(ctx)
	c.QueryRow("select 1", raw)
}

func dbxBuilding(b dbx.Builder, d *dbx.DB, id string, v any) {
	_ = b.NewQuery("select 1").Execute()
	_ = dbx.Params{"id": id}
	var _ dbx.NullStringMap
	_ = d.Transactional(func(tx *dbx.Tx) error { return tx.NewQuery("select 1").Execute() })
	_ = b.Select("id")            // want `build SQL with sqlb, not dbx's Builder.Select`
	_ = b.Model(v).Insert()       // want `not dbx's Builder.Model` `not dbx's ModelQuery.Insert`
	_ = dbx.HashExp{"id": id}     // want `build SQL with sqlb, not dbx's HashExp`
	_ = dbx.NewExp("id = {:id}")  // want `build SQL with sqlb, not dbx's NewExp`
	_ = d.QuoteTableName(id)      // want `build SQL with sqlb, not dbx's DB.QuoteTableName`
	_ = dbx.NewQuery(d, nil, "x") // want `build SQL with sqlb, not dbx's NewQuery`
}

func methodExprs(ctx context.Context, db *sql.DB, raw string) {
	_, _ = (*sql.DB).Exec(db, "select 1")
	_, _ = (*sql.DB).Exec(db, raw) // want `pass sql.DB.Exec SQL text`
	_, _ = (*sql.DB).ExecContext(db, ctx, "select 1")
	_, _ = (*sql.DB).ExecContext(db, ctx, raw) // want `pass sql.DB.ExecContext SQL text`
}
