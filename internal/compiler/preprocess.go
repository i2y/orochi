// Translated from CPython 3.14.6 Python/ast_preprocess.c: the parts of AST
// preprocessing that are observable here. orochi: constant tuple and
// arithmetic folding are done during emission; the %-format-to-f-string rewrite
// is not yet implemented.

package compiler

import (
	"strings"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/pyerr"
)

type cfFinallyContext struct{ finally, funcdef, loop bool }

type preprocessState struct {
	filename string
	src      []byte
	warn     pyerr.WarnExplicitFunc
	err      *pyerr.Exception
	stack    []cfFinallyContext
	optimize int
}

func (s *preprocessState) warning(kw string, n ast.StmtTy) {
	if s.err != nil || s.warn == nil || len(s.stack) == 0 {
		return
	}
	top := s.stack[len(s.stack)-1]
	var bad bool
	if kw == "return" {
		bad = top.finally && !top.funcdef
	} else {
		bad = top.finally && !top.loop
	}
	if bad {
		loc := LOC(n)
		s.err = s.warn("SyntaxWarning", "'"+kw+"' in a 'finally' block", s.filename, loc.Lineno)
	}
}

func preprocess(mod ast.ModTy, filename string, optimize, features int, src []byte, warn pyerr.WarnExplicitFunc) *pyerr.Exception {
	s := &preprocessState{filename: filename, src: src, warn: warn, optimize: optimize}
	var body []ast.StmtTy
	switch m := mod.(type) {
	case *ast.Module:
		body = m.Body
	case *ast.Interactive:
		body = m.Body
	case *ast.Expression:
		// __debug__ is handled directly by codegen_visit_expr.
		return nil
	default:
		return nil
	}
	preprocessStmts(s, body, false)
	return s.err
}

func preprocessStmts(s *preprocessState, body []ast.StmtTy, finally bool) {
	for _, st := range body {
		if s.err != nil {
			return
		}
		preprocessStmt(s, st, finally)
	}
}

func preprocessStmt(s *preprocessState, st ast.StmtTy, finally bool) {
	switch x := st.(type) {
	case *ast.Return:
		s.stack = append(s.stack, cfFinallyContext{finally: finally})
		s.warning("return", st)
		s.stack = s.stack[:len(s.stack)-1]
	case *ast.Break:
		s.stack = append(s.stack, cfFinallyContext{finally: finally})
		s.warning("break", st)
		s.stack = s.stack[:len(s.stack)-1]
	case *ast.Continue:
		s.stack = append(s.stack, cfFinallyContext{finally: finally})
		s.warning("continue", st)
		s.stack = s.stack[:len(s.stack)-1]
	case *ast.FunctionDef:
		preprocessStmts(s, x.Body, false)
	case *ast.AsyncFunctionDef:
		preprocessStmts(s, x.Body, false)
	case *ast.ClassDef:
		preprocessStmts(s, x.Body, false)
	case *ast.For:
		preprocessStmts(s, x.Body, finally)
		preprocessStmts(s, x.Orelse, finally)
	case *ast.AsyncFor:
		preprocessStmts(s, x.Body, finally)
		preprocessStmts(s, x.Orelse, finally)
	case *ast.While:
		preprocessStmts(s, x.Body, finally)
		preprocessStmts(s, x.Orelse, finally)
	case *ast.If:
		preprocessStmts(s, x.Body, finally)
		preprocessStmts(s, x.Orelse, finally)
	case *ast.With:
		preprocessStmts(s, x.Body, finally)
	case *ast.AsyncWith:
		preprocessStmts(s, x.Body, finally)
	case *ast.Try:
		preprocessStmts(s, x.Body, finally)
		for _, h := range x.Handlers {
			preprocessStmts(s, h.(*ast.ExceptHandler).Body, finally)
		}
		preprocessStmts(s, x.Orelse, finally)
		preprocessStmts(s, x.Finalbody, true)
	case *ast.TryStar:
		preprocessStmts(s, x.Body, finally)
		for _, h := range x.Handlers {
			preprocessStmts(s, h.(*ast.ExceptHandler).Body, finally)
		}
		preprocessStmts(s, x.Orelse, finally)
		preprocessStmts(s, x.Finalbody, true)
	case *ast.Match:
		for _, cs := range x.Cases {
			preprocessStmts(s, cs.Body, finally)
		}
	}
}

func getDocString(body []ast.StmtTy) (ast.Str, bool) {
	if len(body) == 0 {
		return "", false
	}
	st, ok := body[0].(*ast.Expr)
	if !ok {
		return "", false
	}
	e, ok := st.Value.(*ast.Constant)
	if !ok {
		return "", false
	}
	s, ok := e.Value.(ast.Str)
	return s, ok
}

// cleanDoc translates _PyCompile_CleanDoc (compile.c). It is inspect.cleandoc
// except that leading and trailing blank lines are retained.
func cleanDoc(doc string) string {
	// str.expandtabs(), with tab stops every eight columns.
	var expanded strings.Builder
	col := 0
	for _, ch := range doc {
		if ch == '\t' {
			n := 8 - col%8
			for i := 0; i < n; i++ {
				expanded.WriteByte(' ')
			}
			col += n
		} else {
			expanded.WriteRune(ch)
			if ch == '\n' || ch == '\r' {
				col = 0
			} else {
				col++
			}
		}
	}
	doc = expanded.String()
	lines := strings.SplitAfter(doc, "\n")
	margin := -1
	for _, line := range lines[1:] {
		i := 0
		for i < len(line) && line[i] == ' ' {
			i++
		}
		if i < len(line) && line[i] != '\n' && line[i] != '\x00' {
			if margin < 0 || i < margin {
				margin = i
			}
		}
	}
	if margin < 0 {
		margin = 0
	}
	first := lines[0]
	for len(first) > 0 && first[0] == ' ' {
		first = first[1:]
	}
	if first == lines[0] && margin == 0 {
		return doc
	}
	var out strings.Builder
	out.WriteString(first)
	for _, line := range lines[1:] {
		i := 0
		for i < margin && i < len(line) && line[i] == ' ' {
			i++
		}
		out.WriteString(line[i:])
	}
	return out.String()
}
