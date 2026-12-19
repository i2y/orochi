package coremath

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestProductsRound checks two rules of the translation (doc.go) in the
// package's files: every floating-point product is rounded, float64(x*y), so
// that Go cannot fuse it into an addition, unless it is an argument of
// math.FMA, an operand of a multiplication, a division or a comparison, or the
// argument of a conversion; and no floating-point arithmetic is an expression of
// constants, which Go evaluates exactly and C at run time.
func TestProductsRound(t *testing.T) {
	fset := token.NewFileSet()
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var files []*ast.File
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(fset, name, src, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	info := &types.Info{Types: map[ast.Expr]types.TypeAndValue{}, Uses: map[*ast.Ident]types.Object{}}
	conf := types.Config{Importer: importer.ForCompiler(fset, "source", nil)}
	if _, err := conf.Check("coremath", fset, files, info); err != nil {
		t.Fatal(err)
	}
	isFloat := func(e ast.Expr) bool {
		tv, ok := info.Types[e]
		if !ok || tv.Type == nil {
			return false
		}
		b, ok := tv.Type.Underlying().(*types.Basic)
		return ok && b.Info()&types.IsFloat != 0
	}
	isConst := func(e ast.Expr) bool { tv, ok := info.Types[e]; return ok && tv.Value != nil }
	isFMA := func(call *ast.CallExpr) bool {
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return false
		}
		obj := info.Uses[sel.Sel]
		return obj != nil && obj.Pkg() != nil && obj.Pkg().Path() == "math" && obj.Name() == "FMA"
	}
	for _, f := range files {
		var stack []ast.Node
		ast.Inspect(f, func(n ast.Node) bool {
			if n == nil {
				stack = stack[:len(stack)-1]
				return true
			}
			defer func() { stack = append(stack, n) }()
			switch n := n.(type) {
			case *ast.AssignStmt:
				if n.Tok == token.MUL_ASSIGN && isFloat(n.Lhs[0]) {
					t.Errorf("%s: x *= y leaves the product unrounded; write x = float64(x * y)", fset.Position(n.Pos()))
				}
			case *ast.BinaryExpr:
				if !isFloat(n) {
					return true
				}
				if isConst(n) {
					switch n.Op {
					case token.ADD, token.SUB, token.MUL, token.QUO:
						t.Errorf("%s: an expression of constants, which Go evaluates exactly: write its rounded value", fset.Position(n.Pos()))
					}
					return true
				}
				if n.Op != token.MUL {
					return true
				}
				// The nearest ancestor that is not a parenthesis.
				var parent ast.Node
				for i := len(stack) - 1; i >= 0; i-- {
					if _, ok := stack[i].(*ast.ParenExpr); !ok {
						parent = stack[i]
						break
					}
				}
				ok := false
				switch p := parent.(type) {
				case *ast.CallExpr:
					if tv, isType := info.Types[p.Fun]; isType && tv.IsType() {
						ok = true // a conversion
					} else if isFMA(p) {
						ok = true
					}
				case *ast.BinaryExpr:
					switch p.Op {
					case token.MUL, token.QUO, token.EQL, token.NEQ, token.LSS, token.LEQ, token.GTR, token.GEQ:
						ok = true
					}
				}
				if !ok {
					t.Errorf("%s: a product that Go may fuse: write float64(...) or float32(...) around it", fset.Position(n.Pos()))
				}
			}
			return true
		})
	}
}
