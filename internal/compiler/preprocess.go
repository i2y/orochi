// Translates Python/ast_preprocess.c of CPython 3.15.3: the preprocessing of
// the tree before the symbol table is built. It removes docstrings at
// optimization level 2, folds __debug__ and the numbers of patterns into
// constants, turns simple %-formats of str into f-strings and warns about
// return, break and continue that leave a finally block (PEP 765).
//
// orochi: the folding of constant expressions that CPython does later, in
// flowgraph.c, is done during emission (see expr.go).

package compiler

import (
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/pyerr"
	"github.com/i2y/orochi/internal/symtable"
)

/* See PEP 765 */
type controlFlowInFinallyContext struct {
	inFinally bool
	inFuncdef bool
	inLoop    bool
}

// pyASTPreprocessState is _PyASTPreprocessState.
//
// orochi: cfFinally is a stack whose top is its last element (C's
// cf_finally_used is its length); err holds the exception that C leaves set
// when a function returns 0; warn and src take the place of the warnings
// module and of PyErr_ProgramTextObject, as for codegen's warnings (warnAt).
type pyASTPreprocessState struct {
	filename        string
	optimize        int
	ffFeatures      int
	syntaxCheckOnly bool
	enableWarnings  bool

	cfFinally []controlFlowInFinallyContext /* context for PEP 765 check */

	warn   pyerr.WarnExplicitFunc
	module any
	src    []byte
	err    *pyerr.Exception

	// depth is the depth of the recursion of astfold_expr, astfold_stmt
	// and astfold_pattern (enterRecursive).
	depth int
}

// enterRecursive is C's ENTER_RECURSIVE (Py_EnterRecursiveCall(" during
// compilation")) in astfold_expr, astfold_stmt and astfold_pattern: it
// counts a level of their recursion, or returns false with RecursionError
// at pyerr.CompileRecursionLimit, where Go's stack stands in for C's.
// leaveRecursive is LEAVE_RECURSIVE.
func (state *pyASTPreprocessState) enterRecursive() bool {
	if state.depth >= pyerr.CompileRecursionLimit {
		if state.err == nil {
			state.err = pyerr.CompileRecursionError()
		}
		return false
	}
	state.depth++
	return true
}

func (state *pyASTPreprocessState) leaveRecursive() { state.depth-- }

func getCfFinallyTop(state *pyASTPreprocessState) *controlFlowInFinallyContext {
	return &state.cfFinally[len(state.cfFinally)-1]
}

func pushCfContext(state *pyASTPreprocessState, node ast.StmtTy, finally, funcdef, loop bool) bool {
	state.cfFinally = append(state.cfFinally, controlFlowInFinallyContext{
		inFinally: finally,
		inFuncdef: funcdef,
		inLoop:    loop,
	})
	return true
}

func popCfContext(state *pyASTPreprocessState) {
	// assert(state->cf_finally_used > 0);
	state.cfFinally = state.cfFinally[:len(state.cfFinally)-1]
}

func controlFlowInFinallyWarning(kw string, n ast.StmtTy, state *pyASTPreprocessState) bool {
	msg := "'" + kw + "' in a 'finally' block"
	loc := n.GetLoc()
	return emitSyntaxWarning(state, msg, loc.Lineno, loc.ColOffset+1, loc.EndLineno, loc.EndColOffset+1)
}

// emitSyntaxWarning is _PyErr_EmitSyntaxWarning (Python/errors.c): it
// issues the SyntaxWarning msg and returns true, or stores the exception
// raised instead in state.err and returns false. A SyntaxWarning that a
// filter turns into an error becomes a SyntaxError at the location, as
// _PyErr_RaiseSyntaxError makes it.
//
// orochi: a nil warn function drops the warning, as for Compile's callers
// that give none. The text of the SyntaxError is the line of the source
// that Compile was given, where C reads the file named filename.
func emitSyntaxWarning(state *pyASTPreprocessState, msg string, lineno, colOffset, endLineno, endColOffset int) bool {
	if state.warn == nil {
		return true
	}
	ex := state.warn("SyntaxWarning", msg, state.filename, lineno, state.module)
	if ex == nil {
		return true
	}
	if ex.Type == "SyntaxWarning" {
		/* Replace the SyntaxWarning exception with a SyntaxError
		   to get a more accurate error report */
		e := &pyerr.Exception{Type: "SyntaxError", Msg: msg, Located: true, Filename: state.filename,
			Lineno: lineno, Offset: colOffset, EndLineno: endLineno, EndOffset: endColOffset,
			EndLinenoSet: true, EndOffsetSet: true}
		if line, ok := sourceLine(state.src, lineno); ok {
			e.Text = &line
		}
		ex = e
	}
	state.err = ex
	return false
}

func beforeReturn(state *pyASTPreprocessState, node ast.StmtTy) bool {
	if state.enableWarnings && len(state.cfFinally) > 0 {
		ctx := getCfFinallyTop(state)
		if ctx.inFinally && !ctx.inFuncdef {
			if !controlFlowInFinallyWarning("return", node, state) {
				return false
			}
		}
	}
	return true
}

func beforeLoopExit(state *pyASTPreprocessState, node ast.StmtTy, kw string) bool {
	if state.enableWarnings && len(state.cfFinally) > 0 {
		ctx := getCfFinallyTop(state)
		if ctx.inFinally && !ctx.inLoop {
			if !controlFlowInFinallyWarning(kw, node, state) {
				return false
			}
		}
	}
	return true
}

// BEFORE_FINALLY, BEFORE_FUNC_BODY and BEFORE_LOOP_BODY push the contexts
// that AFTER_FINALLY, AFTER_FUNC_BODY and AFTER_LOOP_BODY (popCfContext)
// pop.
func beforeFinally(state *pyASTPreprocessState, node ast.StmtTy) bool {
	return pushCfContext(state, node, true, false, false)
}

func beforeFuncBody(state *pyASTPreprocessState, node ast.StmtTy) bool {
	return pushCfContext(state, node, false, true, false)
}

func beforeLoopBody(state *pyASTPreprocessState, node ast.StmtTy) bool {
	return pushCfContext(state, node, false, false, true)
}

// noLocationLoc is the location -1, -1, -1, -1 that the nodes made by the
// rewrite of %-formats get.
var noLocationLoc = ast.Loc{Lineno: -1, ColOffset: -1, EndLineno: -1, EndColOffset: -1}

// makeConst is make_const: C changes the node into a Constant of val in
// place, keeping its location, with no kind. The Go tree has no such
// change, so the Constant replaces the node in the field node points to.
// Where C has no value (val NULL: the operation raised, and make_const
// clears the error), ok is false and the node stays as it is.
func makeConst(node *ast.ExprTy, val ast.ConstantValue, ok bool) bool {
	// Even if no new value was calculated, make_const may still
	// need to clear an error (e.g. for division by zero)
	if !ok {
		return true
	}
	*node = &ast.Constant{Loc: *(*node).GetLoc(), Value: val}
	return true
}

// parseLiteral is parse_literal: the Constant of the text of format from
// *ppos to the next format unit, with %% made %, or nil when the text is
// empty.
//
// orochi: format is generalized UTF-8, where C's indices count code
// points. The characters looked for are ASCII, which no byte of a
// multi-byte sequence is, so scanning the bytes finds the same units and
// the same text.
func parseLiteral(format ast.Str, ppos *int) ast.ExprTy {
	size := len(format)
	start, pos := *ppos, *ppos
	hasPercents := false
	for pos < size {
		if format[pos] != '%' {
			pos++
		} else if pos+1 < size && format[pos+1] == '%' {
			hasPercents = true
			pos += 2
		} else {
			break
		}
	}
	*ppos = pos
	if pos == start {
		return nil
	}
	str := format[start:pos]
	/* str = str.replace('%%', '%') */
	if hasPercents {
		str = ast.Str(strings.ReplaceAll(string(str), "%%", "%"))
	}
	return &ast.Constant{Loc: noLocationLoc, Value: str}
}

const MAXDIGITS = 3

// The flags of a format unit, from Include/internal/pycore_format.h.
const (
	F_LJUST = 1 << 0
	F_SIGN  = 1 << 1
	F_BLANK = 1 << 2
	F_ALT   = 1 << 3
	F_ZERO  = 1 << 4
)

// simpleFormatArgParse is simple_format_arg_parse. orochi: *spec is the
// byte after the unit's flags, width and precision; for a non-ASCII
// character C's spec is its code point, which no caller accepts either (see
// parseLiteral).
func simpleFormatArgParse(format ast.Str, ppos *int, spec, flags, width, prec *int) bool {
	pos, n := *ppos, len(format)
	var ch byte

	// NEXTC
	nextc := func() bool {
		if pos >= n {
			return false
		}
		ch = format[pos]
		pos++
		return true
	}

	*flags = 0
	for {
		if !nextc() {
			return false
		}
		switch ch {
		case '-':
			*flags |= F_LJUST
			continue
		case '+':
			*flags |= F_SIGN
			continue
		case ' ':
			*flags |= F_BLANK
			continue
		case '#':
			*flags |= F_ALT
			continue
		case '0':
			*flags |= F_ZERO
			continue
		}
		break
	}
	if '0' <= ch && ch <= '9' {
		*width = 0
		digits := 0
		for '0' <= ch && ch <= '9' {
			*width = *width*10 + int(ch-'0')
			if !nextc() {
				return false
			}
			digits++
			if digits >= MAXDIGITS {
				return false
			}
		}
	}

	if ch == '.' {
		if !nextc() {
			return false
		}
		*prec = 0
		if '0' <= ch && ch <= '9' {
			digits := 0
			for '0' <= ch && ch <= '9' {
				*prec = *prec*10 + int(ch-'0')
				if !nextc() {
					return false
				}
				digits++
				if digits >= MAXDIGITS {
					return false
				}
			}
		}
	}
	*spec = int(ch)
	*ppos = pos
	return true
}

// parseFormat is parse_format: the FormattedValue of arg for the format
// unit at *ppos (after its %), or nil for a unit it does not rewrite.
func parseFormat(format ast.Str, ppos *int, arg ast.ExprTy) ast.ExprTy {
	var spec, flags int
	width, prec := -1, -1
	if !simpleFormatArgParse(format, ppos, &spec, &flags, &width, &prec) {
		// Unsupported format.
		return nil
	}
	if spec == 's' || spec == 'r' || spec == 'a' {
		var buf strings.Builder
		if flags&F_LJUST == 0 && width > 0 {
			buf.WriteByte('>')
		}
		if width >= 0 {
			buf.WriteString(strconv.Itoa(width))
		}
		if prec >= 0 {
			buf.WriteString("." + strconv.Itoa(prec))
		}
		var formatSpec ast.ExprTy
		if buf.Len() != 0 {
			formatSpec = &ast.Constant{Loc: noLocationLoc, Value: ast.Str(buf.String())}
		}
		return &ast.FormattedValue{Loc: *arg.GetLoc(), Value: arg, Conversion: spec, FormatSpec: formatSpec}
	}
	// Unsupported format.
	return nil
}

// optimizeFormat is optimize_format: it turns the node *node, format % a
// tuple of elts, into the JoinedStr of the same location (C's COPY_NODE
// copies it over the node), or leaves it as it is when a format unit is
// not one parseFormat rewrites or the units and the items differ in
// number.
func optimizeFormat(node *ast.ExprTy, format ast.Str, elts []ast.ExprTy) bool {
	pos := 0
	cnt := 0
	seq := make([]ast.ExprTy, 0, len(elts)*2+1)

	for {
		if lit := parseLiteral(format, &pos); lit != nil {
			seq = append(seq, lit)
		}

		if pos >= len(format) {
			break
		}
		if cnt >= len(elts) {
			// More format units than items.
			return true
		}
		// assert(PyUnicode_READ_CHAR(fmt, pos) == '%');
		pos++
		expr := parseFormat(format, &pos, elts[cnt])
		cnt++
		if expr == nil {
			return true
		}
		seq = append(seq, expr)
	}
	if cnt < len(elts) {
		// More items than format units.
		return true
	}
	*node = &ast.JoinedStr{Loc: *(*node).GetLoc(), Values: seq}
	return true
}

// foldBinop is fold_binop. orochi: has_starred is codegen's hasStarred
// (expr_more.go), the same function.
func foldBinop(node *ast.ExprTy, state *pyASTPreprocessState) bool {
	if state.syntaxCheckOnly {
		return true
	}
	x := (*node).(*ast.BinOp)
	lhs, ok := x.Left.(*ast.Constant)
	if !ok {
		return true
	}
	lv := lhs.Value

	if x.Op == ast.Mod {
		if rhs, ok := x.Right.(*ast.Tuple); ok {
			if str, ok := lv.(ast.Str); ok && !hasStarred(rhs.Elts) {
				return optimizeFormat(node, str, rhs.Elts)
			}
		}
	}

	return true
}

// The C macros CALL, CALL_OPT and CALL_SEQ are the ifs that return false
// when a call returns false; the CALL_SEQs of expressions, statements and
// patterns are these functions, which skip NULL (nil) items as C does.

func astfoldExprSeq(seq []ast.ExprTy, state *pyASTPreprocessState) bool {
	for i := range seq {
		if seq[i] != nil && !astfoldExpr(&seq[i], state) {
			return false
		}
	}
	return true
}

func astfoldExprOpt(node *ast.ExprTy, state *pyASTPreprocessState) bool {
	return *node == nil || astfoldExpr(node, state)
}

func astfoldStmtSeq(seq []ast.StmtTy, state *pyASTPreprocessState) bool {
	for _, elt := range seq {
		if elt != nil && !astfoldStmt(elt, state) {
			return false
		}
	}
	return true
}

func astfoldPatternSeq(seq []ast.PatternTy, state *pyASTPreprocessState) bool {
	for _, elt := range seq {
		if elt != nil && !astfoldPattern(elt, state) {
			return false
		}
	}
	return true
}

func astfoldTypeParamSeq(seq []ast.TypeParamTy, state *pyASTPreprocessState) bool {
	for _, elt := range seq {
		if elt != nil && !astfoldTypeParam(elt, state) {
			return false
		}
	}
	return true
}

func astfoldKeywordSeq(seq []ast.KeywordTy, state *pyASTPreprocessState) bool {
	for _, elt := range seq {
		if elt != nil && !astfoldKeyword(elt, state) {
			return false
		}
	}
	return true
}

func astfoldArgSeq(seq []ast.ArgTy, state *pyASTPreprocessState) bool {
	for _, elt := range seq {
		if elt != nil && !astfoldArg(elt, state) {
			return false
		}
	}
	return true
}

func stmtSeqRemoveItem(stmts *[]ast.StmtTy, idx int) bool {
	if idx >= len(*stmts) {
		return false
	}
	// orochi: C moves the items after idx down in place; the Go sequence
	// gets a new array instead, so that no other slice of the old one sees
	// the change.
	*stmts = append((*stmts)[:idx:idx], (*stmts)[idx+1:]...)
	return true
}

func removeDocstring(stmts *[]ast.StmtTy, idx int) bool {
	// assert(_PyAST_GetDocString(stmts) != NULL);
	// In case there's just the docstring in the body, replace it with `pass`
	// keyword, so body won't be empty.
	if len(*stmts) == 1 {
		docstring := (*stmts)[0].GetLoc()
		pass := &ast.Pass{Loc: ast.Loc{
			Lineno: docstring.Lineno, ColOffset: docstring.ColOffset,
			// we know that `pass` always takes 4 chars and a single line,
			// while docstring can span on multiple lines
			EndLineno: docstring.Lineno, EndColOffset: docstring.ColOffset + 4,
		}}
		*stmts = []ast.StmtTy{pass}
		return true
	}
	// In case there are more than 1 body items, just remove the docstring.
	return stmtSeqRemoveItem(stmts, idx)
}

func astfoldBody(stmts *[]ast.StmtTy, state *pyASTPreprocessState) bool {
	_, docstring := getDocString(*stmts)
	if docstring && state.optimize >= 2 {
		/* remove the docstring */
		if !removeDocstring(stmts, 0) {
			return false
		}
		docstring = false
	}
	if !astfoldStmtSeq(*stmts, state) {
		return false
	}
	if _, ok := getDocString(*stmts); !docstring && ok {
		st := (*stmts)[0].(*ast.Expr)
		values := []ast.ExprTy{st.Value}
		st.Value = &ast.JoinedStr{Loc: st.Loc, Values: values}
	}
	return true
}

func astfoldMod(node ast.ModTy, state *pyASTPreprocessState) bool {
	switch x := node.(type) {
	case *ast.Module:
		if !astfoldBody(&x.Body, state) {
			return false
		}
	case *ast.Interactive:
		if !astfoldStmtSeq(x.Body, state) {
			return false
		}
	case *ast.Expression:
		if !astfoldExpr(&x.Body, state) {
			return false
		}
	// The following top level nodes don't participate in constant folding
	case *ast.FunctionType:
	}
	return true
}

// astfoldExpr is astfold_expr for the expression *node, which make_const
// and optimize_format may replace.
func astfoldExpr(node *ast.ExprTy, state *pyASTPreprocessState) bool {
	if !state.enterRecursive() {
		return false
	}
	defer state.leaveRecursive()
	switch x := (*node).(type) {
	case *ast.BoolOp:
		if !astfoldExprSeq(x.Values, state) {
			return false
		}
	case *ast.BinOp:
		if !astfoldExpr(&x.Left, state) {
			return false
		}
		if !astfoldExpr(&x.Right, state) {
			return false
		}
		if !foldBinop(node, state) {
			return false
		}
	case *ast.UnaryOp:
		if !astfoldExpr(&x.Operand, state) {
			return false
		}
	case *ast.Lambda:
		if !astfoldArguments(x.Args, state) {
			return false
		}
		if !astfoldExpr(&x.Body, state) {
			return false
		}
	case *ast.IfExp:
		if !astfoldExpr(&x.Test, state) {
			return false
		}
		if !astfoldExpr(&x.Body, state) {
			return false
		}
		if !astfoldExpr(&x.Orelse, state) {
			return false
		}
	case *ast.Dict:
		if !astfoldExprSeq(x.Keys, state) {
			return false
		}
		if !astfoldExprSeq(x.Values, state) {
			return false
		}
	case *ast.Set:
		if !astfoldExprSeq(x.Elts, state) {
			return false
		}
	case *ast.ListComp:
		if !astfoldExpr(&x.Elt, state) {
			return false
		}
		if !astfoldComprehensionSeq(x.Generators, state) {
			return false
		}
	case *ast.SetComp:
		if !astfoldExpr(&x.Elt, state) {
			return false
		}
		if !astfoldComprehensionSeq(x.Generators, state) {
			return false
		}
	case *ast.DictComp:
		if !astfoldExpr(&x.Key, state) {
			return false
		}
		if x.Value != nil && !astfoldExpr(&x.Value, state) {
			return false
		}
		if !astfoldComprehensionSeq(x.Generators, state) {
			return false
		}
	case *ast.GeneratorExp:
		if !astfoldExpr(&x.Elt, state) {
			return false
		}
		if !astfoldComprehensionSeq(x.Generators, state) {
			return false
		}
	case *ast.Await:
		if !astfoldExpr(&x.Value, state) {
			return false
		}
	case *ast.Yield:
		if !astfoldExprOpt(&x.Value, state) {
			return false
		}
	case *ast.YieldFrom:
		if !astfoldExpr(&x.Value, state) {
			return false
		}
	case *ast.Compare:
		if !astfoldExpr(&x.Left, state) {
			return false
		}
		if !astfoldExprSeq(x.Comparators, state) {
			return false
		}
	case *ast.Call:
		if !astfoldExpr(&x.Func, state) {
			return false
		}
		if !astfoldExprSeq(x.Args, state) {
			return false
		}
		if !astfoldKeywordSeq(x.Keywords, state) {
			return false
		}
	case *ast.FormattedValue:
		if !astfoldExpr(&x.Value, state) {
			return false
		}
		if !astfoldExprOpt(&x.FormatSpec, state) {
			return false
		}
	case *ast.Interpolation:
		if !astfoldExpr(&x.Value, state) {
			return false
		}
		if !astfoldExprOpt(&x.FormatSpec, state) {
			return false
		}
	case *ast.JoinedStr:
		if !astfoldExprSeq(x.Values, state) {
			return false
		}
	case *ast.TemplateStr:
		if !astfoldExprSeq(x.Values, state) {
			return false
		}
	case *ast.Attribute:
		if !astfoldExpr(&x.Value, state) {
			return false
		}
	case *ast.Subscript:
		if !astfoldExpr(&x.Value, state) {
			return false
		}
		if !astfoldExpr(&x.Slice, state) {
			return false
		}
	case *ast.Starred:
		if !astfoldExpr(&x.Value, state) {
			return false
		}
	case *ast.Slice:
		if !astfoldExprOpt(&x.Lower, state) {
			return false
		}
		if !astfoldExprOpt(&x.Upper, state) {
			return false
		}
		if !astfoldExprOpt(&x.Step, state) {
			return false
		}
	case *ast.List:
		if !astfoldExprSeq(x.Elts, state) {
			return false
		}
	case *ast.Tuple:
		if !astfoldExprSeq(x.Elts, state) {
			return false
		}
	case *ast.Name:
		if state.syntaxCheckOnly {
			break
		}
		if x.Ctx == ast.Load && x.Id == "__debug__" {
			return makeConst(node, state.optimize == 0, true)
		}
	case *ast.NamedExpr:
		if !astfoldExpr(&x.Value, state) {
			return false
		}
	case *ast.Constant:
		// Already a constant, nothing further to do
	}
	return true
}

func astfoldKeyword(node ast.KeywordTy, state *pyASTPreprocessState) bool {
	return astfoldExpr(&node.Value, state)
}

func astfoldComprehension(node ast.ComprehensionTy, state *pyASTPreprocessState) bool {
	if !astfoldExpr(&node.Target, state) {
		return false
	}
	if !astfoldExpr(&node.Iter, state) {
		return false
	}
	return astfoldExprSeq(node.Ifs, state)
}

func astfoldComprehensionSeq(seq []ast.ComprehensionTy, state *pyASTPreprocessState) bool {
	for _, elt := range seq {
		if elt != nil && !astfoldComprehension(elt, state) {
			return false
		}
	}
	return true
}

func astfoldArguments(node ast.ArgumentsTy, state *pyASTPreprocessState) bool {
	if !astfoldArgSeq(node.Posonlyargs, state) {
		return false
	}
	if !astfoldArgSeq(node.Args, state) {
		return false
	}
	if node.Vararg != nil && !astfoldArg(node.Vararg, state) {
		return false
	}
	if !astfoldArgSeq(node.Kwonlyargs, state) {
		return false
	}
	if !astfoldExprSeq(node.KwDefaults, state) {
		return false
	}
	if node.Kwarg != nil && !astfoldArg(node.Kwarg, state) {
		return false
	}
	return astfoldExprSeq(node.Defaults, state)
}

func astfoldArg(node ast.ArgTy, state *pyASTPreprocessState) bool {
	if state.ffFeatures&symtable.CO_FUTURE_ANNOTATIONS == 0 {
		if !astfoldExprOpt(&node.Annotation, state) {
			return false
		}
	}
	return true
}

func astfoldStmt(node ast.StmtTy, state *pyASTPreprocessState) bool {
	if !state.enterRecursive() {
		return false
	}
	defer state.leaveRecursive()
	switch x := node.(type) {
	case *ast.FunctionDef:
		if !astfoldTypeParamSeq(x.TypeParams, state) {
			return false
		}
		if !astfoldArguments(x.Args, state) {
			return false
		}
		if !beforeFuncBody(state, node) {
			return false
		}
		if !astfoldBody(&x.Body, state) {
			return false
		}
		popCfContext(state)
		if !astfoldExprSeq(x.DecoratorList, state) {
			return false
		}
		if state.ffFeatures&symtable.CO_FUTURE_ANNOTATIONS == 0 {
			if !astfoldExprOpt(&x.Returns, state) {
				return false
			}
		}
	case *ast.AsyncFunctionDef:
		if !astfoldTypeParamSeq(x.TypeParams, state) {
			return false
		}
		if !astfoldArguments(x.Args, state) {
			return false
		}
		if !beforeFuncBody(state, node) {
			return false
		}
		if !astfoldBody(&x.Body, state) {
			return false
		}
		popCfContext(state)
		if !astfoldExprSeq(x.DecoratorList, state) {
			return false
		}
		if state.ffFeatures&symtable.CO_FUTURE_ANNOTATIONS == 0 {
			if !astfoldExprOpt(&x.Returns, state) {
				return false
			}
		}
	case *ast.ClassDef:
		if !astfoldTypeParamSeq(x.TypeParams, state) {
			return false
		}
		if !astfoldExprSeq(x.Bases, state) {
			return false
		}
		if !astfoldKeywordSeq(x.Keywords, state) {
			return false
		}
		if !astfoldBody(&x.Body, state) {
			return false
		}
		if !astfoldExprSeq(x.DecoratorList, state) {
			return false
		}
	case *ast.Return:
		if !beforeReturn(state, node) {
			return false
		}
		if !astfoldExprOpt(&x.Value, state) {
			return false
		}
	case *ast.Delete:
		if !astfoldExprSeq(x.Targets, state) {
			return false
		}
	case *ast.Assign:
		if !astfoldExprSeq(x.Targets, state) {
			return false
		}
		if !astfoldExpr(&x.Value, state) {
			return false
		}
	case *ast.AugAssign:
		if !astfoldExpr(&x.Target, state) {
			return false
		}
		if !astfoldExpr(&x.Value, state) {
			return false
		}
	case *ast.AnnAssign:
		if !astfoldExpr(&x.Target, state) {
			return false
		}
		if state.ffFeatures&symtable.CO_FUTURE_ANNOTATIONS == 0 {
			if !astfoldExpr(&x.Annotation, state) {
				return false
			}
		}
		if !astfoldExprOpt(&x.Value, state) {
			return false
		}
	case *ast.TypeAlias:
		if !astfoldExpr(&x.Name, state) {
			return false
		}
		if !astfoldTypeParamSeq(x.TypeParams, state) {
			return false
		}
		if !astfoldExpr(&x.Value, state) {
			return false
		}
	case *ast.For:
		if !astfoldExpr(&x.Target, state) {
			return false
		}
		if !astfoldExpr(&x.Iter, state) {
			return false
		}
		if !beforeLoopBody(state, node) {
			return false
		}
		if !astfoldStmtSeq(x.Body, state) {
			return false
		}
		popCfContext(state)
		if !astfoldStmtSeq(x.Orelse, state) {
			return false
		}
	case *ast.AsyncFor:
		if !astfoldExpr(&x.Target, state) {
			return false
		}
		if !astfoldExpr(&x.Iter, state) {
			return false
		}
		if !beforeLoopBody(state, node) {
			return false
		}
		if !astfoldStmtSeq(x.Body, state) {
			return false
		}
		popCfContext(state)
		if !astfoldStmtSeq(x.Orelse, state) {
			return false
		}
	case *ast.While:
		if !astfoldExpr(&x.Test, state) {
			return false
		}
		if !beforeLoopBody(state, node) {
			return false
		}
		if !astfoldStmtSeq(x.Body, state) {
			return false
		}
		popCfContext(state)
		if !astfoldStmtSeq(x.Orelse, state) {
			return false
		}
	case *ast.If:
		if !astfoldExpr(&x.Test, state) {
			return false
		}
		if !astfoldStmtSeq(x.Body, state) {
			return false
		}
		if !astfoldStmtSeq(x.Orelse, state) {
			return false
		}
	case *ast.With:
		if !astfoldWithitemSeq(x.Items, state) {
			return false
		}
		if !astfoldStmtSeq(x.Body, state) {
			return false
		}
	case *ast.AsyncWith:
		if !astfoldWithitemSeq(x.Items, state) {
			return false
		}
		if !astfoldStmtSeq(x.Body, state) {
			return false
		}
	case *ast.Raise:
		if !astfoldExprOpt(&x.Exc, state) {
			return false
		}
		if !astfoldExprOpt(&x.Cause, state) {
			return false
		}
	case *ast.Try:
		if !astfoldStmtSeq(x.Body, state) {
			return false
		}
		if !astfoldExcepthandlerSeq(x.Handlers, state) {
			return false
		}
		if !astfoldStmtSeq(x.Orelse, state) {
			return false
		}
		if !beforeFinally(state, node) {
			return false
		}
		if !astfoldStmtSeq(x.Finalbody, state) {
			return false
		}
		popCfContext(state)
	case *ast.TryStar:
		if !astfoldStmtSeq(x.Body, state) {
			return false
		}
		if !astfoldExcepthandlerSeq(x.Handlers, state) {
			return false
		}
		if !astfoldStmtSeq(x.Orelse, state) {
			return false
		}
		if !beforeFinally(state, node) {
			return false
		}
		if !astfoldStmtSeq(x.Finalbody, state) {
			return false
		}
		popCfContext(state)
	case *ast.Assert:
		if !astfoldExpr(&x.Test, state) {
			return false
		}
		if !astfoldExprOpt(&x.Msg, state) {
			return false
		}
	case *ast.Expr:
		if !astfoldExpr(&x.Value, state) {
			return false
		}
	case *ast.Match:
		if !astfoldExpr(&x.Subject, state) {
			return false
		}
		for _, elt := range x.Cases {
			if elt != nil && !astfoldMatchCase(elt, state) {
				return false
			}
		}
	case *ast.Break:
		if !beforeLoopExit(state, node, "break") {
			return false
		}
	case *ast.Continue:
		if !beforeLoopExit(state, node, "continue") {
			return false
		}
	// The following statements don't contain any subexpressions to be folded
	case *ast.Import, *ast.ImportFrom, *ast.Global, *ast.Nonlocal, *ast.Pass:
	}
	return true
}

func astfoldExcepthandler(node ast.ExcepthandlerTy, state *pyASTPreprocessState) bool {
	switch x := node.(type) {
	case *ast.ExceptHandler:
		if !astfoldExprOpt(&x.Type, state) {
			return false
		}
		if !astfoldStmtSeq(x.Body, state) {
			return false
		}
	}
	return true
}

func astfoldExcepthandlerSeq(seq []ast.ExcepthandlerTy, state *pyASTPreprocessState) bool {
	for _, elt := range seq {
		if elt != nil && !astfoldExcepthandler(elt, state) {
			return false
		}
	}
	return true
}

func astfoldWithitem(node ast.WithitemTy, state *pyASTPreprocessState) bool {
	if !astfoldExpr(&node.ContextExpr, state) {
		return false
	}
	return astfoldExprOpt(&node.OptionalVars, state)
}

func astfoldWithitemSeq(seq []ast.WithitemTy, state *pyASTPreprocessState) bool {
	for _, elt := range seq {
		if elt != nil && !astfoldWithitem(elt, state) {
			return false
		}
	}
	return true
}

// foldConstMatchPatterns is fold_const_match_patterns for the value *node
// of a MatchValue or a key of a MatchMapping: a negated constant and the
// sum or difference of a constant and a constant (the right one) become
// constants, as PyNumber_Negative, PyNumber_Add and PyNumber_Subtract
// compute them.
func foldConstMatchPatterns(node *ast.ExprTy, state *pyASTPreprocessState) bool {
	if state.syntaxCheckOnly {
		return true
	}
	switch x := (*node).(type) {
	case *ast.UnaryOp:
		if operand, ok := x.Operand.(*ast.Constant); ok && (x.Op == ast.USub || x.Op == ast.UAdd) {
			var folded ast.ConstantValue
			var ok bool
			if x.Op == ast.USub {
				folded, ok = numberNegative(operand.Value)
			} else {
				folded, ok = numberPositive(operand.Value)
			}
			return makeConst(node, folded, ok)
		}
	case *ast.BinOp:
		op := x.Op
		if right, ok := x.Right.(*ast.Constant); ok && (op == ast.Add || op == ast.Sub) {
			if !foldConstMatchPatterns(&x.Left, state) {
				return false
			}
			if left, ok := x.Left.(*ast.Constant); ok {
				folded, ok := numberAddSub(left.Value, right.Value, op == ast.Sub)
				return makeConst(node, folded, ok)
			}
		}
	}
	return true
}

func astfoldPattern(node ast.PatternTy, state *pyASTPreprocessState) bool {
	if !state.enterRecursive() {
		return false
	}
	defer state.leaveRecursive()
	// Currently, this is really only used to form complex/negative numeric
	// constants in MatchValue and MatchMapping nodes
	// We still recurse into all subexpressions and subpatterns anyway
	switch x := node.(type) {
	case *ast.MatchValue:
		if !foldConstMatchPatterns(&x.Value, state) {
			return false
		}
	case *ast.MatchSingleton:
	case *ast.MatchSequence:
		if !astfoldPatternSeq(x.Patterns, state) {
			return false
		}
	case *ast.MatchMapping:
		for i := range x.Keys {
			if x.Keys[i] != nil && !foldConstMatchPatterns(&x.Keys[i], state) {
				return false
			}
		}
		if !astfoldPatternSeq(x.Patterns, state) {
			return false
		}
	case *ast.MatchClass:
		if !astfoldExpr(&x.Cls, state) {
			return false
		}
		if !astfoldPatternSeq(x.Patterns, state) {
			return false
		}
		if !astfoldPatternSeq(x.KwdPatterns, state) {
			return false
		}
	case *ast.MatchStar:
	case *ast.MatchAs:
		if x.Pattern != nil {
			if !astfoldPattern(x.Pattern, state) {
				return false
			}
		}
	case *ast.MatchOr:
		if !astfoldPatternSeq(x.Patterns, state) {
			return false
		}
	}
	return true
}

func astfoldMatchCase(node ast.MatchCaseTy, state *pyASTPreprocessState) bool {
	if !astfoldPattern(node.Pattern, state) {
		return false
	}
	if !astfoldExprOpt(&node.Guard, state) {
		return false
	}
	return astfoldStmtSeq(node.Body, state)
}

func astfoldTypeParam(node ast.TypeParamTy, state *pyASTPreprocessState) bool {
	switch x := node.(type) {
	case *ast.TypeVar:
		if !astfoldExprOpt(&x.Bound, state) {
			return false
		}
		if !astfoldExprOpt(&x.DefaultValue, state) {
			return false
		}
	case *ast.ParamSpec:
		if !astfoldExprOpt(&x.DefaultValue, state) {
			return false
		}
	case *ast.TypeVarTuple:
		if !astfoldExprOpt(&x.DefaultValue, state) {
			return false
		}
	}
	return true
}

// pyASTPreprocess is _PyAST_Preprocess: it preprocesses mod, the tree of
// the file filename, at the optimization level optimize with the future
// features and compiler flags ffFeatures. syntaxCheckOnly leaves the
// expressions as they are (the tree of compile() with PyCF_ONLY_AST but
// not PyCF_OPTIMIZED_AST); enableWarnings issues the warnings of PEP 765.
// It returns nil, or the exception raised.
//
// orochi: the arena disappears; src and warn are those of Compile (see
// pyASTPreprocessState).
func pyASTPreprocess(mod ast.ModTy, filename string, optimize, ffFeatures int, syntaxCheckOnly, enableWarnings bool,
	src []byte, warn pyerr.WarnExplicitFunc, module any) *pyerr.Exception {
	state := &pyASTPreprocessState{
		filename:        filename,
		optimize:        optimize,
		ffFeatures:      ffFeatures,
		syntaxCheckOnly: syntaxCheckOnly,
		enableWarnings:  enableWarnings,
		cfFinally:       make([]controlFlowInFinallyContext, 0, 20),
		warn:            warn,
		module:          module,
		src:             src,
	}
	if !astfoldMod(mod, state) {
		// assert(ret || PyErr_Occurred());
		return state.err
	}
	return nil
}

// preprocess is the call of _PyAST_Preprocess in compiler_setup
// (compile.c), which compiles: syntax_check_only 0 and enable_warnings 1.
func preprocess(mod ast.ModTy, filename string, optimize, features int, src []byte, warn pyerr.WarnExplicitFunc, module any) *pyerr.Exception {
	return pyASTPreprocess(mod, filename, optimize, features, false, true, src, warn, module)
}

// numberPositive is PyNumber_Positive of the constant v when v is a
// number (bool, int, float or complex): the value and true. For any other
// constant C raises TypeError, which make_const clears: false.
func numberPositive(v ast.ConstantValue) (ast.ConstantValue, bool) {
	switch x := v.(type) {
	case bool:
		// bool's nb_positive is int's.
		if x {
			return big.NewInt(1), true
		}
		return new(big.Int), true
	case *big.Int:
		return new(big.Int).Set(x), true
	case float64, complex128:
		return x, true
	}
	return nil, false
}

// numberNegative is PyNumber_Negative of the constant v when v is a number
// (bool, int, float or complex): the value and true. For any other
// constant C raises TypeError, which make_const clears: false.
func numberNegative(v ast.ConstantValue) (ast.ConstantValue, bool) {
	switch x := v.(type) {
	case bool:
		// bool's nb_negative is int's.
		if x {
			return big.NewInt(-1), true
		}
		return new(big.Int), true
	case *big.Int:
		return new(big.Int).Neg(x), true
	case float64:
		return -x, true
	case complex128:
		// complex_neg
		return complex(-real(x), -imag(x)), true
	}
	return nil, false
}

// numberAddSub is PyNumber_Add (sub false) or PyNumber_Subtract (sub true)
// of the constants v and w when both are numbers (bool, int, float or
// complex): the value and true. With a complex operand it follows
// complexobject.c's mixed-mode rules (C11 Annex G): a real operand is not
// made a complex first, so the imaginary part keeps its sign. It returns
// false where C raises, which make_const clears: for an int too large for a
// float (OverflowError) and for constants that are no numbers.
//
// orochi: C would also concatenate str, bytes and tuple constants, which
// neither the parser nor the validator puts in a pattern (only real and
// imaginary numbers).
func numberAddSub(v, w ast.ConstantValue, sub bool) (ast.ConstantValue, bool) {
	vc, vIsComplex := v.(complex128)
	wc, wIsComplex := w.(complex128)
	switch {
	case vIsComplex && wIsComplex:
		if sub {
			// _Py_c_diff
			return complex(real(vc)-real(wc), imag(vc)-imag(wc)), true
		}
		// _Py_c_sum
		return complex(real(vc)+real(wc), imag(vc)+imag(wc)), true
	case wIsComplex:
		a, ok := realToDouble(v)
		if !ok {
			return nil, false
		}
		if sub {
			// _Py_rc_diff
			return complex(a-real(wc), -imag(wc)), true
		}
		// _Py_rc_sum
		return complex(real(wc)+a, imag(wc)), true
	case vIsComplex:
		b, ok := realToDouble(w)
		if !ok {
			return nil, false
		}
		if sub {
			// _Py_cr_diff
			return complex(real(vc)-b, imag(vc)), true
		}
		// _Py_cr_sum
		return complex(real(vc)+b, imag(vc)), true
	}
	vi, vIsInt := constantInt(v)
	wi, wIsInt := constantInt(w)
	if vIsInt && wIsInt {
		// long_add, long_sub
		if sub {
			return new(big.Int).Sub(vi, wi), true
		}
		return new(big.Int).Add(vi, wi), true
	}
	// float_add, float_sub (CONVERT_TO_DOUBLE of both operands)
	a, ok := realToDouble(v)
	if !ok {
		return nil, false
	}
	b, ok := realToDouble(w)
	if !ok {
		return nil, false
	}
	if sub {
		return a - b, true
	}
	return a + b, true
}

// constantInt returns the int of the constant v, a bool or an int.
func constantInt(v ast.ConstantValue) (*big.Int, bool) {
	switch x := v.(type) {
	case bool:
		if x {
			return big.NewInt(1), true
		}
		return new(big.Int), true
	case *big.Int:
		return x, true
	}
	return nil, false
}

// realToDouble is complexobject.c's real_to_double (and floatobject.c's
// CONVERT_TO_DOUBLE): the float of the constant v, a float or an int
// (PyLong_AsDouble, rounding half to even). It returns false for an int
// too large for a float, where C raises OverflowError, and for a constant
// that is neither.
func realToDouble(v ast.ConstantValue) (float64, bool) {
	if x, ok := v.(float64); ok {
		return x, true
	}
	i, ok := constantInt(v)
	if !ok {
		return 0, false
	}
	f, _ := new(big.Float).SetInt(i).Float64()
	if math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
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
