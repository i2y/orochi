// Command regcheckgen makes the sources of the regcheck build
// (internal/vm/regcheck_on.go), in which each access of the evaluation loops to the
// registers of a frame is checked: copies of the files of internal/vm where regs[i],
// regLoad and the others are calls of the checker, and overlay.json, which makes
// go build -overlay read the copies in place of the files. tools/regcheck.sh runs it:
//
//	go run ./tools/regcheckgen <dir>
//
// The copies have the lines of the files, so that panics and reports name those. It
// fails where a function that has a thread state uses regs in a way that it does not
// know: that access would not be checked.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// notChecked are the functions with uses of regs that stay as they are, and how many.
var notChecked = map[string]int{
	"evalFast":        4, // the arguments of a call, from the place that the instruction names on
	"gen_clear_frame": 2, // a frame that has ended
	// Their regs are not the registers of a frame.
	"AOTMaterialize":        2,
	"aotPushRecord":         2,
	"frame_lineno_set_impl": 1,
}

// skipped are the files without a loop: the accessors and the checker's own.
func skipped(name string) bool {
	return strings.HasSuffix(name, "_test.go") || strings.HasPrefix(name, "regcheck_") ||
		strings.HasPrefix(name, "framestress_") || name == "frame.go" || name == "evalentry.go"
}

// A rewriter rewrites one file.
type rewriter struct {
	fset    *token.FileSet
	src     []byte
	written map[ast.Node]bool // the operands on the left of an assignment
	calls   int
	left    int // uses that the checker does not see
}

func isRegs(e ast.Expr) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == "regs"
}

func (w *rewriter) offset(p token.Pos) int { return w.fset.Position(p).Offset }

// text returns the source of n with the accesses in it rewritten.
func (w *rewriter) text(n ast.Node) string {
	type edit struct {
		from, to int
		text     string
	}
	var edits []edit
	replace := func(n ast.Node, format string, args ...any) bool {
		edits = append(edits, edit{w.offset(n.Pos()), w.offset(n.End()), fmt.Sprintf(format, args...)})
		w.calls++
		return false // text has done what is in n
	}
	mode := func(n ast.Node, other string) string {
		if w.written[n] {
			return "regcheckWrite"
		}
		return other
	}
	ast.Inspect(n, func(m ast.Node) bool {
		switch e := m.(type) {
		case *ast.AssignStmt:
			if e.Tok == token.DEFINE {
				break
			}
			for _, l := range e.Lhs {
				for { // regs[i].O = v writes to regs[i], and so does *registerOf(regs, i) = v
					if s, ok := l.(*ast.SelectorExpr); ok {
						l = s.X
					} else if s, ok := l.(*ast.StarExpr); ok {
						l = s.X
					} else {
						break
					}
				}
				w.written[l] = true
			}
		case *ast.IndexExpr:
			if isRegs(e.X) {
				return replace(e, "(*regcheckAt(ts, regs, int(%s), %s))", w.text(e.Index), mode(e, "regcheckRead"))
			}
		case *ast.UnaryExpr:
			if x, ok := e.X.(*ast.IndexExpr); ok && e.Op == token.AND && isRegs(x.X) {
				return replace(e, "regcheckAt(ts, regs, int(%s), regcheckAny)", w.text(x.Index))
			}
		case *ast.SliceExpr:
			if isRegs(e.X) {
				if e.Low == nil || e.High == nil {
					w.left++
					break
				}
				limit := "cap(regs)"
				if e.Max != nil {
					limit = "int(" + w.text(e.Max) + ")"
				}
				return replace(e, "regcheckRun(ts, regs, int(%s), int(%s), %s)", w.text(e.Low), w.text(e.High), limit)
			}
		case *ast.RangeStmt:
			if isRegs(e.X) {
				w.left++
			}
		case *ast.CallExpr:
			name := ""
			switch f := e.Fun.(type) {
			case *ast.Ident:
				name = f.Name
			case *ast.SelectorExpr:
				name = f.Sel.Name
			}
			if len(e.Args) == 0 || !isRegs(e.Args[0]) {
				break
			}
			switch name {
			case "regLoad":
				return replace(e, "(*regcheckAt(ts, regs, int(%s), regcheckRead))", w.text(e.Args[1]))
			case "regStore":
				return replace(e, "regcheckStore(ts, regs, int(%s), %s)", w.text(e.Args[1]), w.text(e.Args[2]))
			case "registerOf":
				return replace(e, "regcheckAt(ts, regs, int(%s), %s)", w.text(e.Args[1]), mode(e, "regcheckAny"))
			case "SliceData", "copy", "clear":
				w.left++
			}
		}
		return true
	})
	sort.Slice(edits, func(i, j int) bool { return edits[i].from < edits[j].from })
	var b strings.Builder
	at := w.offset(n.Pos())
	for _, e := range edits {
		b.Write(w.src[at:e.from])
		b.WriteString(e.text)
		at = e.to
	}
	b.Write(w.src[at:w.offset(n.End())])
	return b.String()
}

// names reports whether f has the identifier name.
func names(f *ast.FuncDecl, name string) bool {
	found := false
	ast.Inspect(f, func(n ast.Node) bool {
		id, ok := n.(*ast.Ident)
		found = found || ok && id.Name == name
		return !found
	})
	return found
}

// rewrite returns the source of the file name with the accesses rewritten, and how many
// there are.
func rewrite(name string) (string, int, error) {
	src, err := os.ReadFile(name)
	if err != nil {
		return "", 0, err
	}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, src, parser.SkipObjectResolution)
	if err != nil {
		return "", 0, err
	}
	var b strings.Builder
	at, calls := 0, 0
	for _, d := range file.Decls {
		f, ok := d.(*ast.FuncDecl)
		if !ok || f.Body == nil || !names(f, "regs") || !names(f, "ts") {
			continue
		}
		w := &rewriter{fset: fset, src: src, written: map[ast.Node]bool{}}
		text := w.text(f.Body)
		if w.left != notChecked[f.Name.Name] {
			err = errors.Join(err, fmt.Errorf("%s: %s has %d uses of regs that regcheckgen does not know, want %d (notChecked)",
				fset.Position(f.Pos()), f.Name.Name, w.left, notChecked[f.Name.Name]))
		}
		b.Write(src[at:w.offset(f.Body.Pos())])
		b.WriteString(text)
		at = w.offset(f.Body.End())
		calls += w.calls
	}
	b.Write(src[at:])
	return b.String(), calls, err
}

func run(dir string) error {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	pkg, err := filepath.Abs(filepath.Join("internal", "vm"))
	if err != nil {
		return err
	}
	files, err := filepath.Glob(filepath.Join(pkg, "*.go"))
	if err != nil {
		return err
	}
	copies := map[string]string{}
	loops := 0
	var unknown error
	for _, name := range files {
		base := filepath.Base(name)
		if skipped(base) {
			continue
		}
		text, calls, err := rewrite(name)
		if err != nil {
			unknown = errors.Join(unknown, err)
			continue
		}
		if calls == 0 {
			continue
		}
		if base == "ceval_fast.go" || base == "ceval_loop.go" {
			loops++
		}
		copies[name] = filepath.Join(dir, base)
		if err := os.WriteFile(copies[name], []byte(text), 0o644); err != nil {
			return err
		}
	}
	if unknown != nil {
		return unknown
	}
	if loops != 2 {
		return fmt.Errorf("the evaluation loops are not in %s: run regcheckgen from the root of the repository", pkg)
	}
	overlay, err := json.MarshalIndent(map[string]any{"Replace": copies}, "", "\t")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "overlay.json"), overlay, 0o644)
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: go run ./tools/regcheckgen <dir>")
		os.Exit(2)
	}
	if err := run(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "regcheckgen:", err)
		os.Exit(1)
	}
}
