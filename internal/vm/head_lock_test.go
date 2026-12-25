package vm

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"strings"
	"testing"
)

// TestHeadLocksUnlockDeferred reads the source of the package: each HEAD_LOCK is
// followed at once by a deferred HEAD_UNLOCK of the same list, and no other call
// unlocks one. A panic in between ends the run, not the process, and the end of the
// run, which takes the locks, would otherwise wait for ever in the goroutine of the
// host. An unlock before the deferred one would be a second one of an unlocked
// mutex, which no recover stops.
func TestHeadLocksUnlockDeferred(t *testing.T) {
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, ".", func(f fs.FileInfo) bool { return !strings.HasSuffix(f.Name(), "_test.go") }, 0)
	if err != nil {
		t.Fatal(err)
	}
	// call returns the argument of a call of the function name, or "".
	call := func(e ast.Expr, name string) string {
		if c, ok := e.(*ast.CallExpr); ok {
			if f, ok := c.Fun.(*ast.Ident); ok && f.Name == name && len(c.Args) == 1 {
				return types.ExprString(c.Args[0])
			}
		}
		return ""
	}
	sections, mutexes := 0, 0
	for _, pkg := range pkgs {
		for _, file := range pkg.Files {
			good := map[ast.Node]bool{} // the calls that are where they have to be
			block := func(list []ast.Stmt) {
				for i, s := range list {
					lock, ok := s.(*ast.ExprStmt)
					if !ok || i+1 == len(list) {
						continue
					}
					unlock, ok := list[i+1].(*ast.DeferStmt)
					if x := call(lock.X, "HEAD_LOCK"); ok && x != "" && call(unlock.Call, "HEAD_UNLOCK") == x {
						good[lock.X], good[unlock.Call] = true, true
						sections++
					}
				}
			}
			ast.Inspect(file, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.FuncDecl:
					switch n.Name.Name {
					case "HEAD_LOCK", "HEAD_UNLOCK", "with_head_trylock":
						return false
					}
				case *ast.BlockStmt:
					block(n.List)
				case *ast.CaseClause:
					block(n.Body)
				case *ast.CommClause:
					block(n.Body)
				case *ast.CallExpr:
					if (call(n, "HEAD_LOCK") != "" || call(n, "HEAD_UNLOCK") != "") && !good[n] {
						t.Errorf("%v: %s, want HEAD_LOCK(x) and right after it defer HEAD_UNLOCK(x), or with_head_lock", fset.Position(n.Pos()), types.ExprString(n))
					}
				case *ast.SelectorExpr:
					if n.Sel.Name == "headMutex" {
						mutexes++
					}
				}
				return true
			})
		}
	}
	if sections == 0 || mutexes != 0 {
		t.Errorf("%d sections, and %d uses of headMutex besides HEAD_LOCK, HEAD_UNLOCK and with_head_trylock", sections, mutexes)
	}
}
