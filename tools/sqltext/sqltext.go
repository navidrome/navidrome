// Package sqltext keeps runtime text out of SQL. SQL text is typed as sqlb.SQL, and this
// analyzer closes the ways around that type: converting a runtime string to sqlb.SQL, handing a
// computed string straight to a query method of database/sql or dbx, and building SQL with dbx.
package sqltext

import (
	"go/ast"
	"go/types"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
	"golang.org/x/tools/go/types/typeutil"
)

const (
	sqlbPath = "github.com/navidrome/navidrome/db/sqlb"
	dbxPath  = "github.com/pocketbase/dbx"
)

// dbxBuilders are the dbx functions, methods and types that build SQL. dbx still runs queries.
var dbxBuilders = map[string]bool{}

func init() {
	for name := range strings.FieldsSeq(`
		Select Model Insert Upsert Update Delete QueryBuilder GeneratePlaceholder
		Quote QuoteSimpleTableName QuoteSimpleColumnName
		CreateTable CreateIndex CreateUniqueIndex DropTable DropIndex TruncateTable RenameTable
		AddColumn AlterColumn DropColumn RenameColumn
		AddForeignKey DropForeignKey AddPrimaryKey DropPrimaryKey
		NewExp HashExp Not And Or In NotIn Like NotLike OrLike OrNotLike
		Exists NotExists Between NotBetween Enclose NewSelectQuery NewModelQuery`) {
		dbxBuilders[name] = true
	}
}

var Analyzer = &analysis.Analyzer{
	Name:     "sqltext",
	Doc:      "reports conversions of non-constant strings to sqlb.SQL, query methods called with SQL text that is neither a constant nor a sqlb.SQL, and SQL built with dbx",
	Requires: []*analysis.Analyzer{inspect.Analyzer},
	Run:      run,
}

// queryArg maps each query method to the index of its SQL text argument.
var queryArg = map[string]int{
	"(github.com/pocketbase/dbx.Builder).NewQuery": 0,
	"(*github.com/pocketbase/dbx.DB).NewQuery":     0,
	"(*github.com/pocketbase/dbx.Tx).NewQuery":     0,
}

func init() {
	for _, recv := range []string{"*database/sql.DB", "*database/sql.Tx", "*database/sql.Conn"} {
		for _, m := range []string{"Exec", "Query", "QueryRow", "Prepare"} {
			queryArg["("+recv+")."+m] = 0
			queryArg["("+recv+")."+m+"Context"] = 1
		}
	}
	// Conn has only the Context variants.
	for _, m := range []string{"Exec", "Query", "QueryRow", "Prepare"} {
		delete(queryArg, "(*database/sql.Conn)."+m)
	}
}

func run(pass *analysis.Pass) (any, error) {
	if pass.Pkg.Path() == sqlbPath {
		return nil, nil
	}
	for id, obj := range pass.TypesInfo.Uses {
		if obj.Pkg() != nil && obj.Pkg().Path() == dbxPath && dbxBuilders[obj.Name()] {
			pass.Reportf(id.Pos(), "build SQL with sqlb, not dbx's %s", obj.Name())
		}
	}
	insp := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
	insp.Preorder([]ast.Node{(*ast.CallExpr)(nil)}, func(n ast.Node) {
		call := n.(*ast.CallExpr)
		if tv, ok := pass.TypesInfo.Types[call.Fun]; ok && tv.IsType() {
			if len(call.Args) == 1 && isSQLType(tv.Type) && !isConstant(pass, call.Args[0]) {
				pass.Reportf(call.Pos(), "do not convert runtime text to sqlb.SQL: build it with sqlb, or bind the value as a ? argument")
			}
			return
		}
		fn, ok := typeutil.Callee(pass.TypesInfo, call).(*types.Func)
		if !ok {
			return
		}
		i, ok := queryArg[fn.FullName()]
		if !ok || i >= len(call.Args) {
			return
		}
		if arg := call.Args[i]; !isConstant(pass, arg) && !isSQLText(pass, arg) {
			pass.Reportf(arg.Pos(), "pass %s SQL text as a constant or as string(x) with x a sqlb.SQL", shortName(fn))
		}
	})
	return nil, nil
}

func isSQLType(t types.Type) bool {
	named, ok := types.Unalias(t).(*types.Named)
	if !ok {
		return false
	}
	obj := named.Obj()
	return obj.Name() == "SQL" && obj.Pkg() != nil && obj.Pkg().Path() == sqlbPath
}

func isConstant(pass *analysis.Pass, e ast.Expr) bool {
	tv, ok := pass.TypesInfo.Types[e]
	return ok && tv.Value != nil
}

// isSQLText matches string(x) where x is a sqlb.SQL.
func isSQLText(pass *analysis.Pass, e ast.Expr) bool {
	call, ok := ast.Unparen(e).(*ast.CallExpr)
	if !ok || len(call.Args) != 1 {
		return false
	}
	if tv, ok := pass.TypesInfo.Types[call.Fun]; !ok || !tv.IsType() {
		return false
	}
	return isSQLType(pass.TypesInfo.TypeOf(call.Args[0]))
}

func shortName(fn *types.Func) string {
	name := fn.FullName()
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	return strings.NewReplacer("(", "", ")", "").Replace(name)
}
