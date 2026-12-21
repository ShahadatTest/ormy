package main

import (
	"bytes"
	"go/ast"
	"go/types"
	"strings"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/inspect"
	"golang.org/x/tools/go/ast/inspector"
	"golang.org/x/tools/go/types/typeutil"
)

const ignoreDirective = "//ormyvet:ignore"

// Analyzer reports SQL strings that are not constant.
var Analyzer = &analysis.Analyzer{
	Name:     "ormyvet",
	Doc:      "report SQL built from non-constant strings in calls to ormy and gorm",
	Requires: []*analysis.Analyzer{inspect.Analyzer},
	Run:      run,
}

var packages = map[string]bool{
	"github.com/ormy-go/ormy": true,
	"gorm.io/gorm":            true,
}

// sqlArgs maps functions and methods to the index of the argument that reaches the database as SQL,
// not counting a leading context.Context. An argument that isn't a string is left alone, so one
// entry covers every type that has the method.
var sqlArgs = map[string]int{
	"Raw": 0, "Exec": 0, "Expr": 0,
	"Where": 0, "Not": 0, "Or": 0, "Having": 0,
	"Select": 0, "Distinct": 0, "Table": 0, "Joins": 0, "InnerJoins": 0,
	"Group": 0, "Order": 0, "Pluck": 0, "Count": 0,
	// Inline conditions: db.First(&user, id) runs a string id as SQL unless it is a number.
	"First": 1, "Take": 1, "Last": 1, "Find": 1, "FirstOrInit": 1, "FirstOrCreate": 1,
	"Delete": 1, "Preload": 1,
}

func run(pass *analysis.Pass) (interface{}, error) {
	ignored, err := ignoredLines(pass)
	if err != nil {
		return nil, err
	}

	insp := pass.ResultOf[inspect.Analyzer].(*inspector.Inspector)
	insp.Preorder([]ast.Node{(*ast.CallExpr)(nil)}, func(n ast.Node) {
		call := n.(*ast.CallExpr)
		name, arg := sqlArg(pass.TypesInfo, call)
		if arg == nil || !isNonConstantString(pass.TypesInfo.Types[arg]) {
			return
		}
		if pos := pass.Fset.Position(arg.Pos()); ignored[line{pos.Filename, pos.Line}] {
			return
		}
		pass.Reportf(arg.Pos(), "SQL passed to %s is not a constant string: pass values through ? placeholders, or add %s if it is safe", name, ignoreDirective)
	})
	return nil, nil
}

// sqlArg returns the name of the called ormy or gorm function and its SQL argument, nil if it has none.
func sqlArg(info *types.Info, call *ast.CallExpr) (string, ast.Expr) {
	fn, ok := typeutil.Callee(info, call).(*types.Func)
	if !ok || fn.Pkg() == nil || !packages[fn.Pkg().Path()] {
		return "", nil
	}
	index, ok := sqlArgs[fn.Name()]
	if !ok {
		return "", nil
	}
	if params := fn.Signature().Params(); params.Len() > 0 && params.At(0).Type().String() == "context.Context" {
		index++
	}
	if index >= len(call.Args) {
		return "", nil
	}
	return fn.Name(), call.Args[index]
}

func isNonConstantString(tv types.TypeAndValue) bool {
	if tv.Type == nil || tv.Value != nil {
		return false
	}
	basic, ok := tv.Type.Underlying().(*types.Basic)
	return ok && basic.Info()&types.IsString != 0
}

type line struct {
	file string
	line int
}

// ignoredLines returns the lines covered by an ignore comment: its own line, or the next one when
// the comment stands alone. A comment after code must not silence the call below it.
func ignoredLines(pass *analysis.Pass) (map[line]bool, error) {
	ignored := map[line]bool{}
	for _, file := range pass.Files {
		for _, group := range file.Comments {
			for _, comment := range group.List {
				rest, ok := strings.CutPrefix(comment.Text, ignoreDirective)
				if !ok || (rest != "" && rest[0] != ' ' && rest[0] != '\t') {
					continue
				}
				// PositionFor without //line adjustment: the offset is used to read the real file.
				pos := pass.Fset.PositionFor(comment.Pos(), false)
				src, err := pass.ReadFile(pos.Filename)
				if err != nil {
					return nil, err
				}
				before := src[pos.Offset-(pos.Column-1) : pos.Offset]
				at := pass.Fset.Position(comment.Pos())
				if len(bytes.TrimSpace(before)) == 0 {
					at.Line++
				}
				ignored[line{at.Filename, at.Line}] = true
			}
		}
	}
	return ignored, nil
}
