// Package sqltext keeps runtime text out of SQL. SQL text is typed as sqlb.SQL, and this
// analyzer closes the ways around that type: converting a runtime string to sqlb.SQL, handing a
// computed string straight to a query method (Exec, Query, QueryRow, Prepare, NewQuery), and
// building SQL with dbx.
package sqltext

import (
	"go/ast"
	"go/types"
	"slices"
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

// dbxRunAPI is the dbx API that runs SQL text; dbx's other API builds SQL. Keys are Name or Type.Name.
var dbxRunAPI = strings.Fields(`Builder DB Tx Query Rows Params NullStringMap NewFromDB
	Builder.NewQuery DB.Transactional Rows.ScanStruct
	Query.WithContext Query.Bind Query.Execute Query.One Query.All Query.Row Query.Rows Query.Column`)

var Analyzer = &analysis.Analyzer{
	Name:     "sqltext",
	Doc:      "reports conversions of non-constant strings to sqlb.SQL, query methods called with SQL text that is neither a constant nor a sqlb.SQL, and SQL built with dbx",
	Requires: []*analysis.Analyzer{inspect.Analyzer},
	Run:      run,
}

func run(pass *analysis.Pass) (any, error) {
	if pass.Pkg.Path() == sqlbPath {
		return nil, nil
	}
	for id, obj := range pass.TypesInfo.Uses {
		if name, ok := dbxName(obj); ok && !slices.Contains(dbxRunAPI, name) {
			pass.Reportf(id.Pos(), "build SQL with sqlb, not dbx's %s (sqltext allows only dbx's query-running API)", name)
		}
	}
	insp := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
	insp.Preorder([]ast.Node{(*ast.CallExpr)(nil)}, func(n ast.Node) {
		call := n.(*ast.CallExpr)
		if tv, ok := pass.TypesInfo.Types[call.Fun]; ok && tv.IsType() {
			if len(call.Args) == 1 && isNamed(tv.Type, sqlbPath, "SQL") && !isConstant(pass, call.Args[0]) {
				pass.Reportf(call.Pos(), "do not convert runtime text to sqlb.SQL: build it with sqlb, or bind the value as a ? argument")
			}
			return
		}
		fn, ok := typeutil.Callee(pass.TypesInfo, call).(*types.Func)
		if !ok {
			return
		}
		i := sqlParam(fn)
		// A method expression, (*sql.DB).Exec(db, q), passes the receiver as the first argument.
		if sel, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr); ok && i >= 0 {
			if s, ok := pass.TypesInfo.Selections[sel]; ok && s.Kind() == types.MethodExpr {
				i++
			}
		}
		if i < 0 || i >= len(call.Args) {
			return
		}
		if arg := call.Args[i]; !isConstant(pass, arg) && !isSQLText(pass, arg) {
			pass.Reportf(arg.Pos(), "pass %s SQL text as a constant or as string(x) with x a sqlb.SQL", shortName(fn))
		}
	})
	return nil, nil
}

// dbxName names a dbx type or function as dbxRunAPI does. Fields and constants build no SQL.
func dbxName(obj types.Object) (string, bool) {
	if obj.Pkg() == nil || obj.Pkg().Path() != dbxPath {
		return "", false
	}
	switch obj := obj.(type) {
	case *types.TypeName:
		return obj.Name(), true
	case *types.Func:
		return strings.TrimPrefix(shortName(obj), "dbx."), true
	}
	return "", false
}

// sqlParam returns the index of the SQL text parameter of a query method, or -1. Matching by
// name and shape, not receiver, also covers the small interfaces that wrap *sql.DB and *sql.Tx.
func sqlParam(fn *types.Func) int {
	sig := fn.Signature()
	if sig.Recv() == nil {
		return -1
	}
	switch strings.TrimSuffix(fn.Name(), "Context") {
	case "Exec", "Query", "QueryRow", "Prepare", "NewQuery":
	default:
		return -1
	}
	params, i := sig.Params(), 0
	if params.Len() > 0 && isNamed(params.At(0).Type(), "context", "Context") {
		i = 1
	}
	if i < params.Len() && types.Identical(params.At(i).Type(), types.Typ[types.String]) {
		return i
	}
	return -1
}

func isNamed(t types.Type, pkgPath, name string) bool {
	named, ok := types.Unalias(t).(*types.Named)
	return ok && named.Obj().Name() == name && named.Obj().Pkg() != nil && named.Obj().Pkg().Path() == pkgPath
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
	return isNamed(pass.TypesInfo.TypeOf(call.Args[0]), sqlbPath, "SQL")
}

func shortName(fn *types.Func) string {
	name := fn.FullName()
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	return strings.NewReplacer("(", "", ")", "").Replace(name)
}
