// Package sqlquote reports non-constant values concatenated or formatted between SQL quotes,
// in files that import a SQL package: such a value can close the quote and inject SQL.
package sqlquote

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strconv"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
	"golang.org/x/tools/go/types/typeutil"
)

var Analyzer = &analysis.Analyzer{
	Name:     "sqlquote",
	Doc:      "reports non-constant values concatenated or formatted inside a quoted SQL string literal; bind them as ? arguments instead",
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
	for file := range insp.Root().Children() {
		if !importsSQL(file.Node().(*ast.File)) {
			continue
		}
		inner := map[ast.Expr]bool{}
		for cur := range file.Preorder((*ast.BinaryExpr)(nil), (*ast.CallExpr)(nil)) {
			switch n := cur.Node().(type) {
			case *ast.BinaryExpr:
				if !inner[n] && isStringConcat(pass, n) {
					var operands []ast.Expr
					flatten(pass, n, inner, &operands)
					checkConcat(pass, operands)
				}
			case *ast.CallExpr:
				checkSprintf(pass, n)
			}
		}
	}
	return nil, nil
}

func importsSQL(file *ast.File) bool {
	for _, imp := range file.Imports {
		if path, err := strconv.Unquote(imp.Path.Value); err == nil && sqlPackages[path] {
			return true
		}
	}
	return false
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

// quoteState returns the open quote (' or ", or 0) after scanning s; a doubled quote escape toggles twice.
func quoteState(open byte, s string) byte {
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case open == 0 && (c == '\'' || c == '"'):
			open = c
		case c == open:
			open = 0
		}
	}
	return open
}

func checkConcat(pass *analysis.Pass, operands []ast.Expr) {
	var open byte
	for _, op := range operands {
		if s, ok := constString(pass, op); ok {
			open = quoteState(open, s)
			continue
		}
		if open != 0 {
			report(pass, op)
		}
	}
}

func checkSprintf(pass *analysis.Pass, call *ast.CallExpr) {
	fn, ok := typeutil.Callee(pass.TypesInfo, call).(*types.Func)
	if !ok || fn.FullName() != "fmt.Sprintf" || len(call.Args) == 0 {
		return
	}
	format, ok := constString(pass, call.Args[0])
	if !ok {
		return
	}
	args := call.Args[1:]
	argIdx := 0
	var open byte
	for i := 0; i < len(format); i++ {
		switch format[i] {
		case '\'', '"':
			open = quoteState(open, format[i:i+1])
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
				return // explicit argument indexes are not worth tracking
			}
			if open != 0 && argIdx < len(args) && pass.TypesInfo.Types[args[argIdx]].Value == nil {
				report(pass, args[argIdx])
			}
			argIdx++
		}
	}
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
