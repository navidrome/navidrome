// Package sqltext keeps runtime text out of SQL: it reports runtime strings converted to sqlb.SQL
// and computed strings passed to query methods.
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

const sqlbPath = "github.com/navidrome/navidrome/db/sqlb"

var Analyzer = &analysis.Analyzer{
	Name:     "sqltext",
	Doc:      "reports conversions of non-constant strings to sqlb.SQL and query methods called with SQL text that is neither a constant nor a sqlb.SQL",
	Requires: []*analysis.Analyzer{inspect.Analyzer},
	Run:      run,
}

func run(pass *analysis.Pass) (any, error) {
	if pass.Pkg.Path() == sqlbPath {
		return nil, nil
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

// sqlParam returns the index of the SQL text parameter of a query method, or -1. Matching by
// name and shape, not receiver, also covers the small interfaces that wrap *sql.DB and *sql.Tx.
func sqlParam(fn *types.Func) int {
	sig := fn.Signature()
	if sig.Recv() == nil {
		return -1
	}
	switch strings.TrimSuffix(fn.Name(), "Context") {
	case "Exec", "Query", "QueryRow", "Prepare":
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
