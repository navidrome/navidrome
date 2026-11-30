// Package sqlquote reports non-constant values concatenated or formatted into a single-quoted
// SQL value literal of a string that reaches SQL: such a value can close the quote and inject SQL.
package sqlquote

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/edge"
	"golang.org/x/tools/go/ast/inspector"
	"golang.org/x/tools/go/types/typeutil"
)

var Analyzer = &analysis.Analyzer{
	Name:     "sqlquote",
	Doc:      "reports non-constant values concatenated or formatted inside a single-quoted literal of a string that reaches SQL; bind them as ? arguments instead",
	Requires: []*analysis.Analyzer{inspect.Analyzer},
	Run:      run,
}

var sqlPackages = map[string]bool{
	"database/sql":                    true,
	"github.com/Masterminds/squirrel": true,
	"github.com/pocketbase/dbx":       true,
}

func run(pass *analysis.Pass) (any, error) {
	insp := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
	inner := map[ast.Expr]bool{}
	for cur := range insp.Root().Preorder((*ast.BinaryExpr)(nil), (*ast.CallExpr)(nil)) {
		var spliced []ast.Expr
		switch n := cur.Node().(type) {
		case *ast.BinaryExpr:
			if inner[n] || !isStringConcat(pass, n) {
				continue
			}
			var operands []ast.Expr
			flatten(pass, n, inner, &operands)
			spliced = splicedOperands(pass, operands)
		case *ast.CallExpr:
			spliced = splicedSprintfArgs(pass, n)
		}
		if len(spliced) > 0 && reachesSQL(pass, cur, map[*types.Var]bool{}) {
			for _, e := range spliced {
				report(pass, e)
			}
		}
	}
	return nil, nil
}

func isStringConcat(pass *analysis.Pass, e *ast.BinaryExpr) bool {
	if e.Op != token.ADD {
		return false
	}
	basic, ok := pass.TypesInfo.TypeOf(e).Underlying().(*types.Basic)
	return ok && basic.Info()&types.IsString != 0
}

// flatten appends the operands of a + chain in source order, marking the nested + nodes so they are not checked again.
func flatten(pass *analysis.Pass, e ast.Expr, inner map[ast.Expr]bool, operands *[]ast.Expr) {
	e = ast.Unparen(e)
	if be, ok := e.(*ast.BinaryExpr); ok && isStringConcat(pass, be) {
		inner[be] = true
		flatten(pass, be.X, inner, operands)
		flatten(pass, be.Y, inner, operands)
		return
	}
	*operands = append(*operands, e)
}

// literal is where a scan stands relative to a single-quoted SQL literal.
type literal int

const (
	outside literal = iota
	opened          // just after the opening quote, before the first character
	inValue
	inJSONPath // '$...' addresses JSON keys, which are names like columns, not data
)

func (l literal) holdsData() bool { return l == opened || l == inValue }

func (l literal) scan(s string) literal {
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case l == outside:
			if c == '\'' {
				l = opened
			}
		case c == '\'':
			l = outside
		case l == opened && c == '$':
			l = inJSONPath
		case l == opened:
			l = inValue
		}
	}
	return l
}

// spliced records e when it lands inside a data literal, unless it escapes quotes itself.
func (l literal) spliced(pass *analysis.Pass, e ast.Expr, out []ast.Expr) (literal, []ast.Expr) {
	if !l.holdsData() {
		return l, out
	}
	if !escapesQuote(pass, e) {
		out = append(out, e)
	}
	return inValue, out
}

func splicedOperands(pass *analysis.Pass, operands []ast.Expr) []ast.Expr {
	var spliced []ast.Expr
	var lit literal
	for _, op := range operands {
		if s, ok := constString(pass, op); ok {
			lit = lit.scan(s)
			continue
		}
		lit, spliced = lit.spliced(pass, op, spliced)
	}
	return spliced
}

func splicedSprintfArgs(pass *analysis.Pass, call *ast.CallExpr) []ast.Expr {
	fn, ok := typeutil.Callee(pass.TypesInfo, call).(*types.Func)
	if !ok || fn.FullName() != "fmt.Sprintf" || len(call.Args) == 0 {
		return nil
	}
	format, ok := constString(pass, call.Args[0])
	if !ok {
		return nil
	}
	args := call.Args[1:]
	var spliced []ast.Expr
	argIdx := 0
	var lit literal
	for i := 0; i < len(format); i++ {
		switch format[i] {
		default:
			lit = lit.scan(format[i : i+1])
		case '%':
			i++
			for i < len(format) && strings.IndexByte("+-# 0123456789.*", format[i]) >= 0 {
				if format[i] == '*' {
					argIdx++
				}
				i++
			}
			if i >= len(format) || format[i] == '%' {
				continue
			}
			if format[i] == '[' {
				return nil // explicit argument indexes are not worth tracking
			}
			if argIdx < len(args) && pass.TypesInfo.Types[args[argIdx]].Value == nil {
				lit, spliced = lit.spliced(pass, args[argIdx], spliced)
			}
			argIdx++
		}
	}
	return spliced
}

// escapesQuote reports whether e is strings.ReplaceAll(x, "'", "”"), which makes x safe inside the literal.
func escapesQuote(pass *analysis.Pass, e ast.Expr) bool {
	call, ok := ast.Unparen(e).(*ast.CallExpr)
	if !ok || len(call.Args) != 3 {
		return false
	}
	fn, ok := typeutil.Callee(pass.TypesInfo, call).(*types.Func)
	if !ok || fn.FullName() != "strings.ReplaceAll" {
		return false
	}
	const q = "'"
	old, ok1 := constString(pass, call.Args[1])
	repl, ok2 := constString(pass, call.Args[2])
	return ok1 && ok2 && old == q && repl == q+q
}

// reachesSQL follows the string at c up the expression and through local variables, and reports
// whether it ends up as an argument of a SQL call or as the result of a ToSql method.
func reachesSQL(pass *analysis.Pass, c inspector.Cursor, seen map[*types.Var]bool) bool {
	for {
		kind, idx := c.ParentEdge()
		parent := c.Parent()
		switch n := parent.Node().(type) {
		case *ast.ParenExpr:
		case *ast.BinaryExpr:
			if !isStringConcat(pass, n) {
				return false
			}
		case *ast.CallExpr:
			if kind != edge.CallExpr_Args {
				return false
			}
			if isSQLCall(pass, n) {
				return true
			}
		case *ast.ReturnStmt:
			return inToSqlMethod(parent)
		case *ast.AssignStmt:
			if kind != edge.AssignStmt_Rhs || len(n.Lhs) != len(n.Rhs) {
				return false
			}
			return varReachesSQL(pass, parent, n.Lhs[idx], seen)
		case *ast.ValueSpec:
			if kind != edge.ValueSpec_Values || len(n.Names) != len(n.Values) {
				return false
			}
			return varReachesSQL(pass, parent, n.Names[idx], seen)
		default:
			return false
		}
		c = parent
	}
}

func varReachesSQL(pass *analysis.Pass, at inspector.Cursor, lhs ast.Expr, seen map[*types.Var]bool) bool {
	id, ok := lhs.(*ast.Ident)
	if !ok {
		return false
	}
	v, ok := pass.TypesInfo.ObjectOf(id).(*types.Var)
	if !ok || seen[v] {
		return false
	}
	seen[v] = true
	for fn := range at.Enclosing((*ast.FuncDecl)(nil), (*ast.FuncLit)(nil)) {
		for use := range fn.Preorder((*ast.Ident)(nil)) {
			if pass.TypesInfo.Uses[use.Node().(*ast.Ident)] == v && reachesSQL(pass, use, seen) {
				return true
			}
		}
		break
	}
	return false
}

// isSQLCall reports whether call belongs to a SQL package, or builds a value with a ToSql method from its arguments.
func isSQLCall(pass *analysis.Pass, call *ast.CallExpr) bool {
	if fn, ok := typeutil.Callee(pass.TypesInfo, call).(*types.Func); ok && fn.Pkg() != nil && sqlPackages[fn.Pkg().Path()] {
		return true
	}
	t := pass.TypesInfo.TypeOf(call)
	return t != nil && hasToSql(t)
}

func hasToSql(t types.Type) bool {
	obj, _, _ := types.LookupFieldOrMethod(t, true, nil, "ToSql")
	fn, ok := obj.(*types.Func)
	if !ok {
		return false
	}
	res := fn.Signature().Results()
	return res.Len() == 3 && types.Identical(res.At(0).Type(), types.Typ[types.String])
}

func inToSqlMethod(c inspector.Cursor) bool {
	for fn := range c.Enclosing((*ast.FuncDecl)(nil), (*ast.FuncLit)(nil)) {
		decl, ok := fn.Node().(*ast.FuncDecl)
		return ok && decl.Recv != nil && decl.Name.Name == "ToSql"
	}
	return false
}

func constString(pass *analysis.Pass, e ast.Expr) (string, bool) {
	tv, ok := pass.TypesInfo.Types[e]
	if !ok || tv.Value == nil || tv.Value.Kind() != constant.String {
		return "", false
	}
	return constant.StringVal(tv.Value), true
}

func report(pass *analysis.Pass, e ast.Expr) {
	pass.Reportf(e.Pos(), "%s is spliced inside a quoted SQL literal: write ? in the SQL and pass the value as an argument, e.g. squirrel.Expr(\"col = ?\", v)", types.ExprString(e))
}
