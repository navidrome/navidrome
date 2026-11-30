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
	_ = d.NewQuery("select " + raw) // want `pass dbx.DB.NewQuery SQL text`
	_, _ = db.ExecContext(ctx, "delete from t where id = ?", raw)
	_, _ = db.ExecContext(ctx, raw) // want `pass sql.DB.ExecContext SQL text`
	_, _ = db.Query(raw)            // want `pass sql.DB.Query SQL text`
	_ = tx.QueryRowContext(ctx, string(q))
	_, _ = conn.ExecContext(ctx, "ANALYZE "+raw) // want `pass sql.Conn.ExecContext SQL text`
}

func dbxBuilding(b dbx.Builder, id string, v any) {
	_ = b.NewQuery("select 1").Execute()
	_ = dbx.Params{"id": id}
	_ = b.Select("id")           // want `build SQL with sqlb, not dbx's Select`
	_ = b.Model(v).Insert()      // want `build SQL with sqlb, not dbx's Model` `build SQL with sqlb, not dbx's Insert`
	_ = dbx.HashExp{"id": id}    // want `build SQL with sqlb, not dbx's HashExp`
	_ = dbx.NewExp("id = {:id}") // want `build SQL with sqlb, not dbx's NewExp`
}
