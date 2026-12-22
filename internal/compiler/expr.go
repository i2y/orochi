// Translated from CPython 3.14.6 Python/codegen.c: expression code generation.
//
// orochi: CPython's visitors leave one value on the stack. Here every visitor
// is given the destination register for that value. Evaluation order is the
// same; operands that must survive a later evaluation are copied when read.

package compiler

import (
	"math/big"
	"unicode/utf8"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/pyerr"
	"github.com/i2y/orochi/internal/symtable"
)

// negateConstant returns -v for a numeric constant. orochi: this is
// flowgraph.c's unary-minus folding, done while the expression visitor still
// sees the AST.
func negateConstant(v ast.ConstantValue) (ast.ConstantValue, bool) {
	switch x := v.(type) {
	case *big.Int:
		return new(big.Int).Neg(new(big.Int).Set(x)), true
	case float64:
		return -x, true
	case complex128:
		return -x, true
	case bool:
		if x {
			return big.NewInt(-1), true
		}
		return big.NewInt(0), true
	}
	return nil, false
}

func (c *compiler) emitLoadConst(loc location, dst int32, v ast.ConstantValue) int32 {
	idx := c.addConst(constFromPython(v))
	c.u.seq.emit(loc, bytecode.OpLoadConst, 0, dst, int32(idx), 0)
	return dst
}

func (c *compiler) emitLoadNone(loc location, dst int32) {
	// codegen.c represents None as an ordinary constant. orochi's register
	// operation is specialized, but the constant still participates in co_consts
	// ordering and must survive remove_unused_consts while this operation does.
	c.addConst(bytecode.Const{Kind: bytecode.ConstNone})
	c.u.seq.emit(loc, bytecode.OpLoadNone, 0, dst, 0, 0)
}

func binop(op ast.OperatorTy) bytecode.Op {
	switch op {
	case ast.Add:
		return bytecode.OpAdd
	case ast.Sub:
		return bytecode.OpSubtract
	case ast.Mult:
		return bytecode.OpMultiply
	case ast.Div:
		return bytecode.OpTrueDivide
	case ast.FloorDiv:
		return bytecode.OpFloorDivide
	case ast.Mod:
		return bytecode.OpRemainder
	case ast.Pow:
		return bytecode.OpPower
	case ast.LShift:
		return bytecode.OpLshift
	case ast.RShift:
		return bytecode.OpRshift
	case ast.BitAnd:
		return bytecode.OpAnd
	case ast.BitOr:
		return bytecode.OpOr
	case ast.BitXor:
		return bytecode.OpXor
	case ast.MatMult:
		return bytecode.OpMatrixMultiply
	}
	return bytecode.OpAdd
}

func inplaceop(op ast.OperatorTy) bytecode.Op {
	switch op {
	case ast.Add:
		return bytecode.OpInplaceAdd
	case ast.Sub:
		return bytecode.OpInplaceSubtract
	case ast.Mult:
		return bytecode.OpInplaceMultiply
	case ast.Div:
		return bytecode.OpInplaceTrueDivide
	case ast.FloorDiv:
		return bytecode.OpInplaceFloorDivide
	case ast.Mod:
		return bytecode.OpInplaceRemainder
	case ast.Pow:
		return bytecode.OpInplacePower
	case ast.LShift:
		return bytecode.OpInplaceLshift
	case ast.RShift:
		return bytecode.OpInplaceRshift
	case ast.BitAnd:
		return bytecode.OpInplaceAnd
	case ast.BitOr:
		return bytecode.OpInplaceOr
	case ast.BitXor:
		return bytecode.OpInplaceXor
	case ast.MatMult:
		return bytecode.OpInplaceMatrixMultiply
	}
	return bytecode.OpInplaceAdd
}

func cmpop(op ast.CmpopTy) bytecode.Op {
	switch op {
	case ast.Lt:
		return bytecode.OpLt
	case ast.LtE:
		return bytecode.OpLe
	case ast.Eq:
		return bytecode.OpEq
	case ast.NotEq:
		return bytecode.OpNe
	case ast.Gt:
		return bytecode.OpGt
	case ast.GtE:
		return bytecode.OpGe
	case ast.Is:
		return bytecode.OpIs
	case ast.IsNot:
		return bytecode.OpIsNot
	case ast.In:
		return bytecode.OpIn
	case ast.NotIn:
		return bytecode.OpNotIn
	}
	return bytecode.OpEq
}

func constInt(i int64) ast.ConstantValue { return big.NewInt(i) }

// codegenExpression is compile.c's Expression case: evaluate the expression
// and return it.
func (c *compiler) codegenExpression(e ast.ExprTy) *pyerr.Exception {
	r := c.u.regs.alloc()
	if ex := c.visitExpr(e, r); ex != nil {
		return ex
	}
	c.u.seq.emit(LOC(e), bytecode.OpReturn, 0, r, 0, 0)
	return nil
}

func (c *compiler) visitExpr(e ast.ExprTy, dst int32) *pyerr.Exception {
	// C's Py_EnterRecursiveCall(" during compilation"), with a count of the
	// levels where Go's stack stands in for C's (pyerr.CompileRecursionLimit).
	if c.depth >= pyerr.CompileRecursionLimit {
		return pyerr.CompileRecursionError()
	}
	c.depth++
	defer func() { c.depth-- }()
	if e == nil {
		c.emitLoadNone(noLocation, dst)
		return nil
	}
	loc := LOC(e)
	switch x := e.(type) {
	case *ast.Constant:
		if _, isNone := x.Value.(ast.NoneType); isNone {
			c.emitLoadNone(loc, dst)
		} else {
			c.emitLoadConst(loc, dst, x.Value)
		}
		return nil
	case *ast.Name:
		if string(x.Id) == "__debug__" && x.Ctx == ast.Load {
			idx := c.addConst(bytecode.Const{Kind: bytecode.ConstBool, Bool: c.optimize == 0})
			c.u.seq.emit(loc, bytecode.OpLoadConst, 0, dst, int32(idx), 0)
			return nil
		}
		switch x.Ctx {
		case ast.Load:
			c.loadName(loc, string(x.Id), dst)
		case ast.Store:
			c.storeName(loc, string(x.Id), dst)
		case ast.Del:
			c.deleteName(loc, string(x.Id))
		}
		return nil
	case *ast.Attribute:
		return c.visitAttribute(x, dst)
	case *ast.Subscript:
		return c.visitSubscript(x, dst)
	case *ast.BinOp:
		// flowgraph.c's folding of unary minus is here in the visitor because
		// orochi has no separate peephole pass.
		l := c.u.regs.alloc()
		if ex := c.visitExpr(x.Left, l); ex != nil {
			return ex
		}
		r := c.u.regs.alloc()
		if ex := c.visitExpr(x.Right, r); ex != nil {
			return ex
		}
		c.u.seq.emit(loc, binop(x.Op), 0, dst, l, r)
		return nil
	case *ast.UnaryOp:
		if x.Op == ast.USub {
			if operand, ok := x.Operand.(*ast.Constant); ok {
				if folded, ok := negateConstant(operand.Value); ok {
					c.emitLoadConst(loc, dst, folded)
					return nil
				}
			}
		}
		v := c.u.regs.alloc()
		if ex := c.visitExpr(x.Operand, v); ex != nil {
			return ex
		}
		switch x.Op {
		case ast.UAdd:
			c.u.seq.emit(loc, bytecode.OpIntrinsic1, 0, dst, v, INTRINSIC_UNARY_POSITIVE)
		case ast.USub:
			c.u.seq.emit(loc, bytecode.OpNegative, 0, dst, v, 0)
		case ast.Invert:
			c.u.seq.emit(loc, bytecode.OpInvert, 0, dst, v, 0)
		case ast.Not:
			c.u.seq.emit(loc, bytecode.OpNot, 0, dst, v, 0)
		}
		return nil
	case *ast.BoolOp:
		return c.codegenBoolOp(x, dst)
	case *ast.Compare:
		return c.codegenCompare(x, dst)
	case *ast.IfExp:
		end := c.u.seq.newLabel()
		if ex := c.codegenIfExp(x, dst, end, nil); ex != nil {
			return ex
		}
		c.u.seq.useLabel(end)
		return nil
	case *ast.NamedExpr:
		if ex := c.visitExpr(x.Value, dst); ex != nil {
			return ex
		}
		return c.codegenStoreTarget(x.Target, dst)
	case *ast.Tuple:
		if allConstants(x.Elts) {
			vals := make([]bytecode.Const, len(x.Elts))
			for i, e := range x.Elts {
				vals[i], _ = constantValue(e)
			}
			idx := c.addConst(bytecode.Const{Kind: bytecode.ConstTuple, Items: vals})
			c.u.seq.emit(loc, bytecode.OpLoadConst, 0, dst, int32(idx), 0)
			return nil
		}
		return c.codegenSeqLoc(x.Elts, dst, bytecode.OpBuildTuple, loc)
	case *ast.List:
		return c.codegenSeqLoc(x.Elts, dst, bytecode.OpBuildList, loc)
	case *ast.Set:
		return c.codegenSeqLoc(x.Elts, dst, bytecode.OpBuildSet, loc)
	case *ast.Dict:
		return c.codegenDict(x, dst)
	case *ast.Slice:
		return c.codegenSlice(x, dst)
	case *ast.Call:
		return c.codegenCall(x, dst)
	case *ast.Lambda:
		return c.codegenLambda(x, dst)
	case *ast.Await:
		// The symbol table has checked that await may stand here.
		return c.codegenAwait(x, dst)
	case *ast.Yield:
		if !symtable.PySTIsFunctionLike(c.u.ste) {
			return c.error(loc, "'yield' outside function")
		}
		v := c.u.regs.alloc()
		if x.Value != nil {
			if ex := c.visitExpr(x.Value, v); ex != nil {
				return ex
			}
		} else {
			c.emitLoadNone(loc, v)
		}
		if c.u.ste.SteGenerator && c.u.ste.SteCoroutine {
			c.u.seq.emit(loc, bytecode.OpIntrinsic1, 0, v, v, INTRINSIC_ASYNC_GEN_WRAP)
		}
		c.u.seq.emit(loc, bytecode.OpYield, 0, dst, v, -1)
		return nil
	case *ast.YieldFrom:
		if !symtable.PySTIsFunctionLike(c.u.ste) {
			return c.error(loc, "'yield from' outside function")
		}
		if c.u.scopeType == COMPILE_SCOPE_ASYNC_FUNCTION {
			return c.error(loc, "'yield from' inside async function")
		}
		return c.codegenYieldFrom(x.Value, dst, false)
	case *ast.JoinedStr:
		return c.codegenJoinedStr(x, dst)
	case *ast.TemplateStr:
		return c.codegenTemplateStr(x, dst)
	case *ast.FormattedValue:
		return c.codegenFormattedValue(x, dst)
	case *ast.Interpolation:
		return c.codegenInterpolation(x, dst)
	case *ast.ListComp:
		return c.codegenComprehension(e, x.Elt, nil, x.Generators, 0, dst)
	case *ast.SetComp:
		return c.codegenComprehension(e, x.Elt, nil, x.Generators, 1, dst)
	case *ast.DictComp:
		return c.codegenComprehension(e, x.Key, x.Value, x.Generators, 2, dst)
	case *ast.GeneratorExp:
		return c.codegenComprehension(e, x.Elt, nil, x.Generators, 3, dst)
	case *ast.Starred:
		return c.error(loc, "can't use starred expression here")
	}
	return c.systemError("compiler: unhandled expression %T", e)
}

// constantValue is the constant that flowgraph.c's fold_tuple_of_constants
// makes of an expression: a constant, or a tuple of such constants, however
// deeply nested (each fold leaves the LOAD_CONST that the enclosing tuple's
// fold takes).
func constantValue(e ast.ExprTy) (bytecode.Const, bool) {
	switch x := e.(type) {
	case *ast.Constant:
		return constFromPython(x.Value), true
	case *ast.UnaryOp:
		// The negation of a number is folded where it is visited (a
		// LOAD_CONST that the enclosing tuple's fold takes).
		if x.Op == ast.USub {
			if operand, ok := x.Operand.(*ast.Constant); ok {
				if folded, ok := negateConstant(operand.Value); ok {
					return constFromPython(folded), true
				}
			}
		}
	case *ast.Tuple:
		if x.Ctx != ast.Load {
			return bytecode.Const{}, false
		}
		vals := make([]bytecode.Const, len(x.Elts))
		for i, elt := range x.Elts {
			v, ok := constantValue(elt)
			if !ok {
				return bytecode.Const{}, false
			}
			vals[i] = v
		}
		return bytecode.Const{Kind: bytecode.ConstTuple, Items: vals}, true
	}
	return bytecode.Const{}, false
}

func allConstants(xs []ast.ExprTy) bool {
	for _, x := range xs {
		if _, ok := constantValue(x); !ok {
			return false
		}
	}
	return len(xs) > 0
}

func (c *compiler) codegenBoolOp(x *ast.BoolOp, dst int32) *pyerr.Exception {
	end := c.u.seq.newLabel()
	if ex := c.codegenBoolOpTo(x, dst, end, nil); ex != nil {
		return ex
	}
	c.u.seq.useLabel(end)
	return nil
}

// boolTest is the test that a BoolOp makes of the value of one of its
// operands, right after the code of that operand.
//
// orochi: C's operands jump to the end of their own expression, and
// jump_thread of flowgraph.c leads a jump that arrives at such a test past
// it, as the truth is known there: (a or b) and c asks the truth of a once.
// Here the jump is made with its last target (emitBoolJump).
type boolTest struct {
	loc  location    // of the BoolOp
	op   bytecode.Op // the test: OpJumpIfFalse (and) or OpJumpIfTrue (or)
	end  label       // where it jumps to: the end of the BoolOp
	then *boolTest   // the test that is at end, or nil
	next label       // after the test, where the next operand starts
	line bool        // whether a jump from another line arrives at next
}

// emitBoolJump emits the test op of dst of a BoolOp at loc, which jumps to
// end, where the test then is (or no test, if it is nil). It returns the
// location that the test has in the end.
func (c *compiler) emitBoolJump(loc location, op bytecode.Op, dst int32, end label, then *boolTest) location {
	for ; then != nil; end, then = then.end, then.then {
		if then.op != op {
			if then.loc.Lineno != loc.Lineno {
				then.line = true
			}
			end = then.next
			break
		}
		// jump_thread makes the jump one of the target's line, and leaves
		// a NOP for the line of the jump that it replaces.
		if then.loc.Lineno != loc.Lineno {
			c.u.seq.emit(loc, bytecode.OpNop, 0, 0, 0, 0)
		}
		loc = then.loc
	}
	c.u.seq.emitJump(loc, op, end, dst, 0)
	return loc
}

// codegenBoolOpTo compiles x, whose value goes to dst. end is the label after
// x, which the caller places, and then the test that the caller makes there,
// or nil.
func (c *compiler) codegenBoolOpTo(x *ast.BoolOp, dst int32, end label, then *boolTest) *pyerr.Exception {
	loc := LOC(x)
	jumpOp := bytecode.OpJumpIfFalse
	if x.Op == ast.Or {
		jumpOp = bytecode.OpJumpIfTrue
	}
	last := len(x.Values) - 1
	for _, v := range x.Values[:last] {
		test := &boolTest{loc: loc, op: jumpOp, end: end, then: then, next: c.u.seq.newLabel()}
		after := c.u.seq.newLabel()
		if ex := c.visitBoolOperand(v, dst, after, test); ex != nil {
			return ex
		}
		c.u.seq.useLabel(after)
		at := then
		if _, ok := constantValue(v); ok {
			// The test of a constant is folded before jump_thread runs: it
			// goes, or becomes a JUMP, which does not pass a test.
			at = nil
		}
		testLoc := c.emitBoolJump(loc, jumpOp, dst, end, at)
		c.u.seq.useLabel(test.next)
		if test.line || testLoc.Lineno != loc.Lineno {
			// C has a POP_TOP of the line of x here, which begins it again
			// after a test or a jump on another line.
			c.u.seq.emit(loc, bytecode.OpNop, 0, 0, 0, 0)
		}
	}
	return c.visitBoolOperand(x.Values[last], dst, end, then)
}

// visitBoolOperand is visitExpr for an expression whose value is tested by
// then at the label end, which is right after it (see codegenBoolOpTo).
func (c *compiler) visitBoolOperand(e ast.ExprTy, dst int32, end label, then *boolTest) *pyerr.Exception {
	switch e.(type) {
	case *ast.BoolOp, *ast.IfExp:
	default:
		return c.visitExpr(e, dst)
	}
	if c.depth >= pyerr.CompileRecursionLimit {
		return pyerr.CompileRecursionError()
	}
	c.depth++
	defer func() { c.depth-- }()
	if x, ok := e.(*ast.IfExp); ok {
		return c.codegenIfExp(x, dst, end, then)
	}
	return c.codegenBoolOpTo(e.(*ast.BoolOp), dst, end, then)
}

// codegenIfExp compiles x, whose value goes to dst (see codegenBoolOpTo for
// end and then).
func (c *compiler) codegenIfExp(x *ast.IfExp, dst int32, end label, then *boolTest) *pyerr.Exception {
	orelse := c.u.seq.newLabel()
	if ex := c.codegenJumpIf(x.Test, orelse, false); ex != nil {
		return ex
	}
	// jump_thread does not follow the JUMP_NO_INTERRUPT after the body.
	if ex := c.visitExpr(x.Body, dst); ex != nil {
		return ex
	}
	c.u.seq.emitJumpNoInterrupt(noLocation, end)
	c.u.seq.useLabel(orelse)
	return c.visitBoolOperand(x.Orelse, dst, end, then)
}

// codegenJumpIf is codegen_jump_if. orochi: a conditional jump tests a
// register, as TO_BOOL and POP_JUMP_IF_TRUE or POP_JUMP_IF_FALSE do the top
// of the stack, and pops nothing.
func (c *compiler) codegenJumpIf(e ast.ExprTy, next label, cond bool) *pyerr.Exception {
	switch x := e.(type) {
	case *ast.UnaryOp:
		if x.Op == ast.Not {
			return c.codegenJumpIf(x.Operand, next, !cond)
		}
		/* fallback to general implementation */
	case *ast.BoolOp:
		s := x.Values
		n := len(s) - 1
		cond2 := x.Op == ast.Or
		next2 := next
		if cond2 != cond {
			next2 = c.u.seq.newLabel()
		}
		for i := 0; i < n; i++ {
			if ex := c.codegenJumpIf(s[i], next2, cond2); ex != nil {
				return ex
			}
		}
		if ex := c.codegenJumpIf(s[n], next, cond); ex != nil {
			return ex
		}
		if next2 != next {
			c.u.seq.useLabel(next2)
		}
		return nil
	case *ast.IfExp:
		end, next2 := c.u.seq.newLabel(), c.u.seq.newLabel()
		if ex := c.codegenJumpIf(x.Test, next2, false); ex != nil {
			return ex
		}
		if ex := c.codegenJumpIf(x.Body, next, cond); ex != nil {
			return ex
		}
		c.u.seq.emitJumpNoInterrupt(noLocation, end)

		c.u.seq.useLabel(next2)
		if ex := c.codegenJumpIf(x.Orelse, next, cond); ex != nil {
			return ex
		}

		c.u.seq.useLabel(end)
		return nil
	case *ast.Compare:
		n := len(x.Ops) - 1
		if n > 0 {
			if ex := c.codegenCheckCompare(x); ex != nil {
				return ex
			}
			loc := LOC(x)
			cleanup := c.u.seq.newLabel()
			// Two operands at a time, as in codegenCompare.
			left := c.u.regs.alloc()
			res := c.u.regs.alloc()
			right := c.u.regs.alloc()
			if ex := c.visitOperand(x.Left, left); ex != nil {
				return ex
			}
			for i := 0; i < n; i++ {
				if ex := c.visitOperand(x.Comparators[i], right); ex != nil {
					return ex
				}
				c.u.seq.emit(loc, cmpop(x.Ops[i]), 0, res, left, right)
				c.u.seq.emitJump(loc, bytecode.OpJumpIfFalse, cleanup, res, 0)
				left, right = right, left
			}
			if ex := c.visitOperand(x.Comparators[n], right); ex != nil {
				return ex
			}
			c.u.seq.emit(loc, cmpop(x.Ops[n]), 0, res, left, right)
			op := bytecode.OpJumpIfFalse
			if cond {
				op = bytecode.OpJumpIfTrue
			}
			c.u.seq.emitJump(loc, op, next, res, 0)
			end := c.u.seq.newLabel()
			c.u.seq.emitJumpNoInterrupt(noLocation, end)

			// orochi: the POP_TOP of the operand kept for the next
			// comparison is left out; registers are not popped.
			c.u.seq.useLabel(cleanup)
			if !cond {
				c.u.seq.emitJumpNoInterrupt(noLocation, next)
			}

			c.u.seq.useLabel(end)
			return nil
		}
		/* fallback to general implementation */
	}

	/* general implementation */
	r := c.u.regs.alloc()
	if ex := c.visitExpr(e, r); ex != nil {
		return ex
	}
	op := bytecode.OpJumpIfFalse
	if cond {
		op = bytecode.OpJumpIfTrue
	}
	c.u.seq.emitJump(LOC(e), op, next, r, 0)
	return nil
}

// isConstTuple is is_const_tuple.
func isConstTuple(elts []ast.ExprTy) bool {
	for _, e := range elts {
		if _, ok := e.(*ast.Constant); !ok {
			return false
		}
	}
	return true
}

// checkIsArg is check_is_arg: it returns false if the expression is a
// constant value except named singletons, true otherwise.
func checkIsArg(e ast.ExprTy) bool {
	if t, ok := e.(*ast.Tuple); ok {
		return !isConstTuple(t.Elts)
	}
	k, ok := e.(*ast.Constant)
	if !ok {
		return true
	}
	switch k.Value.(type) {
	case ast.NoneType, bool, ast.EllipsisType:
		return true
	}
	return false
}

// inferType is infer_type, as the tp_name of the type it returns; "" stands
// for NULL.
func inferType(e ast.ExprTy) string {
	switch x := e.(type) {
	case *ast.Tuple:
		return "tuple"
	case *ast.List, *ast.ListComp:
		return "list"
	case *ast.Dict, *ast.DictComp:
		return "dict"
	case *ast.Set, *ast.SetComp:
		return "set"
	case *ast.GeneratorExp:
		return "generator"
	case *ast.Lambda:
		return "function"
	case *ast.TemplateStr, *ast.Interpolation:
		return "string.templatelib.Template"
	case *ast.JoinedStr, *ast.FormattedValue:
		return "str"
	case *ast.Constant:
		return ast.ConstantTypeName(x.Value)
	}
	return ""
}

// checkCaller is check_caller: a call of a literal or of a display warns
// that the object is not callable.
func (c *compiler) checkCaller(e ast.ExprTy) *pyerr.Exception {
	switch e.(type) {
	case *ast.Constant, *ast.Tuple, *ast.List, *ast.ListComp, *ast.Dict, *ast.DictComp,
		*ast.Set, *ast.SetComp, *ast.GeneratorExp, *ast.JoinedStr, *ast.TemplateStr,
		*ast.FormattedValue, *ast.Interpolation:
		return c.warnAt(LOC(e), "'%.200s' object is not callable; perhaps you missed a comma?", inferType(e))
	}
	return nil
}

// checkSubscripter is check_subscripter: a subscript of an object that has
// no __getitem__ warns.
func (c *compiler) checkSubscripter(e ast.ExprTy) *pyerr.Exception {
	switch x := e.(type) {
	case *ast.Constant:
		// PyLong_Check and PyFloat_Check include bool, PyAnySet_Check a
		// frozenset.
		switch x.Value.(type) {
		case ast.NoneType, ast.EllipsisType, bool, *big.Int, float64, complex128, ast.ConstFrozenSet:
		default:
			return nil
		}
	case *ast.Set, *ast.SetComp, *ast.GeneratorExp, *ast.TemplateStr, *ast.Interpolation, *ast.Lambda:
	default:
		return nil
	}
	return c.warnAt(LOC(e), "'%.200s' object is not subscriptable; perhaps you missed a comma?", inferType(e))
}

// checkIndex is check_index: the subscript of a str, a bytes, a tuple, a list
// or an f-string with an index that is not an int or a slice warns.
func (c *compiler) checkIndex(e, s ast.ExprTy) *pyerr.Exception {
	// orochi: the kind of e is looked at first, as most subscripts have
	// none of the kinds that can warn; C infers the type of the index first,
	// which has no effect on the result.
	switch x := e.(type) {
	case *ast.Constant:
		switch x.Value.(type) {
		case ast.Str, ast.Bytes, ast.ConstTuple:
		default:
			return nil
		}
	case *ast.Tuple, *ast.List, *ast.ListComp, *ast.JoinedStr, *ast.FormattedValue:
	default:
		return nil
	}
	indexType := inferType(s)
	// PyType_FastSubclass(index_type, Py_TPFLAGS_LONG_SUBCLASS): int and
	// bool. A slice has no type of infer_type.
	if indexType == "" || indexType == "int" || indexType == "bool" {
		return nil
	}
	return c.warnAt(LOC(e), "%.200s indices must be integers or slices, not %.200s; perhaps you missed a comma?",
		inferType(e), indexType)
}

// codegenCheckCompare is codegen_check_compare: it checks the operands of
// identity checks ("is" and "is not") and warns if any operand is a constant
// except named singletons.
func (c *compiler) codegenCheckCompare(e *ast.Compare) *pyerr.Exception {
	left := checkIsArg(e.Left)
	leftExpr := e.Left
	for i, op := range e.Ops {
		rightExpr := e.Comparators[i]
		right := checkIsArg(rightExpr)
		if op == ast.Is || op == ast.IsNot {
			if !right || !left {
				msg := "\"is\" with '%.200s' literal. Did you mean \"==\"?"
				if op != ast.Is {
					msg = "\"is not\" with '%.200s' literal. Did you mean \"!=\"?"
				}
				literal := rightExpr
				if !left {
					literal = leftExpr
				}
				return c.warnAt(LOC(e), msg, inferType(literal))
			}
		}
		left = right
		leftExpr = rightExpr
	}
	return nil
}

// visitOperand evaluates an operand of a comparison into dst, and frees the
// temporaries that its expression took where C pops them from its stack.
func (c *compiler) visitOperand(e ast.ExprTy, dst int32) *pyerr.Exception {
	mark := c.u.regs.mark()
	defer c.u.regs.releaseOverflow(mark)
	return c.visitExpr(e, dst)
}

// codegenCompare is codegen_compare.
func (c *compiler) codegenCompare(x *ast.Compare, dst int32) *pyerr.Exception {
	loc := LOC(x)
	if ex := c.codegenCheckCompare(x); ex != nil {
		return ex
	}
	n := len(x.Ops) - 1
	if n == 0 {
		l := c.u.regs.alloc()
		if ex := c.visitExpr(x.Left, l); ex != nil {
			return ex
		}
		r := c.u.regs.alloc()
		if ex := c.visitExpr(x.Comparators[0], r); ex != nil {
			return ex
		}
		c.u.seq.emit(loc, cmpop(x.Ops[0]), 0, dst, l, r)
		return nil
	}
	// orochi: res is the comparison result C keeps on the stack. The value
	// of the chain is the first false one or the last; either way it ends in
	// res, so the JUMP_NO_INTERRUPT over the cleanup (SWAP 2, POP_TOP, which
	// registers do not need) is left out.
	cleanup := c.u.seq.newLabel()
	// The chain keeps two operands at a time, as C's stack does: the one
	// compared and the next. The temporaries of an operand's expression are
	// free once it is evaluated, and the register of the operand that has
	// been compared is the next one's.
	left := c.u.regs.alloc()
	res := c.u.regs.alloc()
	right := c.u.regs.alloc()
	if ex := c.visitOperand(x.Left, left); ex != nil {
		return ex
	}
	for i := 0; i < n; i++ {
		if ex := c.visitOperand(x.Comparators[i], right); ex != nil {
			return ex
		}
		c.u.seq.emit(loc, cmpop(x.Ops[i]), 0, res, left, right)
		// COPY 1, TO_BOOL, POP_JUMP_IF_FALSE
		c.u.seq.emitJump(loc, bytecode.OpJumpIfFalse, cleanup, res, 0)
		left, right = right, left
	}
	if ex := c.visitOperand(x.Comparators[n], right); ex != nil {
		return ex
	}
	c.u.seq.emit(loc, cmpop(x.Ops[n]), 0, res, left, right)

	c.u.seq.useLabel(cleanup)
	if dst != res {
		c.u.seq.emit(loc, bytecode.OpMove, 0, dst, res, 0)
	}
	return nil
}

// emitSuperAttr recognizes the super() call shapes for which codegen.c uses
// LOAD_SUPER_ATTR. B is the global super, B+1 the type and B+2 the object;
// Flags&2 selects the explicit two-argument form and Flags&1 the method form.
func (c *compiler) emitSuperAttr(x *ast.Attribute, dst int32, method bool) (bool, *pyerr.Exception) {
	call, ok := x.Value.(*ast.Call)
	if !ok || len(call.Keywords) != 0 || (len(call.Args) != 0 && len(call.Args) != 2) {
		return false, nil
	}
	fn, ok := call.Func.(*ast.Name)
	if !ok || string(fn.Id) != "super" || string(x.Attr) == "__class__" {
		return false, nil
	}
	for _, arg := range call.Args {
		if _, ok := arg.(*ast.Starred); ok {
			return false, nil
		}
	}
	loc := LOC(x)
	base := c.u.regs.allocRun(3)
	flags := uint8(0)
	if method {
		flags |= 1
	}
	two := len(call.Args) == 2
	if !two {
		cd := c.cellOperand("__class__")
		if cd < 0 || len(c.u.metadata.varnames.order) == 0 {
			return false, nil
		}
	}
	c.loadName(loc, "super", base)
	if two {
		flags |= 2
		if ex := c.visitExpr(call.Args[0], base+1); ex != nil {
			return true, ex
		}
		if ex := c.visitExpr(call.Args[1], base+2); ex != nil {
			return true, ex
		}
	} else {
		cd := c.cellOperand("__class__")
		c.u.seq.emit(loc, bytecode.OpLoadDeref, 0, base+1, cd, 0)
		// the first parameter, loaded as its name is (CPython's
		// load_args_for_super): a deleted one raises UnboundLocalError and a
		// cell is read through its cell
		c.loadName(loc, c.u.metadata.varnames.order[0], base+2)
	}
	c.u.seq.emit(loc, bytecode.OpLoadSuperAttr, flags, dst, base, c.addopName(string(x.Attr)))
	return true, nil
}

func (c *compiler) maybeAddStaticAttributeToClass(x *ast.Attribute) {
	if x.Ctx != ast.Store {
		return
	}
	n, ok := x.Value.(*ast.Name)
	if !ok || string(n.Id) != "self" {
		return
	}
	for i := len(c.stack) - 1; i >= 0; i-- {
		u := c.stack[i]
		if u.scopeType == COMPILE_SCOPE_CLASS {
			u.staticAttributes[string(x.Attr)] = true
			return
		}
	}
}

// updateStartLocationToMatchAttr translates update_start_location_to_match_attr:
// if an attribute access spans multiple lines, the start of the location
// moves to the attribute name.
func updateStartLocationToMatchAttr(loc location, attr *ast.Attribute) location {
	if loc.Lineno != int(attr.EndLineno) {
		loc.Lineno = int(attr.EndLineno)
		n := utf8.RuneCountInString(string(attr.Attr))
		if n <= int(attr.EndColOffset) {
			loc.ColOffset = int(attr.EndColOffset) - n
		} else {
			// GH-94694: somebody's compiling weird ASTs. Just drop the columns.
			loc.ColOffset = -1
			loc.EndColOffset = -1
		}
		// Make sure the end position still follows the start position, even
		// for weird ASTs.
		loc.EndLineno = max(loc.Lineno, loc.EndLineno)
		if loc.Lineno == loc.EndLineno {
			loc.EndColOffset = max(loc.ColOffset, loc.EndColOffset)
		}
	}
	return loc
}

func (c *compiler) visitAttribute(x *ast.Attribute, dst int32) *pyerr.Exception {
	loc := LOC(x)
	c.maybeAddStaticAttributeToClass(x)
	if x.Ctx == ast.Load {
		if ok, ex := c.emitSuperAttr(x, dst, false); ok || ex != nil {
			return ex
		}
	}
	v := c.u.regs.alloc()
	if ex := c.visitExpr(x.Value, v); ex != nil {
		return ex
	}
	ni := c.addopName(string(x.Attr))
	loc = updateStartLocationToMatchAttr(loc, x)
	switch x.Ctx {
	case ast.Load:
		c.u.seq.emit(loc, bytecode.OpLoadAttr, 0, dst, v, ni)
	case ast.Store:
		c.u.seq.emit(loc, bytecode.OpStoreAttr, 0, v, ni, dst)
	case ast.Del:
		c.u.seq.emit(loc, bytecode.OpDeleteAttr, 0, v, ni, 0)
	}
	return nil
}

// isConstantSlice translates is_constant_slice.
func isConstantSlice(s *ast.Slice) bool {
	isConst := func(e ast.ExprTy) bool {
		if e == nil {
			return true
		}
		_, ok := e.(*ast.Constant)
		return ok
	}
	return isConst(s.Lower) && isConst(s.Upper) && isConst(s.Step)
}

// twoElementSlice translates should_apply_two_element_slice_optimization: a
// slice without step that is not constant is subscripted with BINARY_SLICE
// and STORE_SLICE, which take the start and the stop and build no BUILD_SLICE.
func twoElementSlice(e ast.ExprTy) (*ast.Slice, bool) {
	s, ok := e.(*ast.Slice)
	if !ok || s.Step != nil || isConstantSlice(s) {
		return nil, false
	}
	return s, true
}

// codegenSliceTwoParts translates codegen_slice_two_parts: the start and the
// stop of s in a run of two registers, which it returns the first of.
func (c *compiler) codegenSliceTwoParts(s *ast.Slice) (int32, *pyerr.Exception) {
	loc := LOC(s)
	base := c.u.regs.allocRun(2)
	for i, e := range []ast.ExprTy{s.Lower, s.Upper} {
		if e != nil {
			if ex := c.visitExpr(e, base+int32(i)); ex != nil {
				return 0, ex
			}
		} else {
			c.emitLoadNone(loc, base+int32(i))
		}
	}
	return base, nil
}

func (c *compiler) visitSubscript(x *ast.Subscript, dst int32) *pyerr.Exception {
	loc := LOC(x)
	if x.Ctx == ast.Load {
		if ex := c.checkSubscripter(x.Value); ex != nil {
			return ex
		}
		if ex := c.checkIndex(x.Value, x.Slice); ex != nil {
			return ex
		}
	}
	obj := c.u.regs.alloc()
	if ex := c.visitExpr(x.Value, obj); ex != nil {
		return ex
	}
	if s, ok := twoElementSlice(x.Slice); ok && x.Ctx != ast.Del {
		base, ex := c.codegenSliceTwoParts(s)
		if ex != nil {
			return ex
		}
		if x.Ctx == ast.Load {
			c.u.seq.emit(loc, bytecode.OpBinarySlice, 0, dst, obj, base)
		} else {
			c.u.seq.emit(loc, bytecode.OpStoreSlice, 0, obj, base, dst)
		}
		return nil
	}
	sl := c.u.regs.alloc()
	if ex := c.visitExpr(x.Slice, sl); ex != nil {
		return ex
	}
	switch x.Ctx {
	case ast.Load:
		c.u.seq.emit(loc, bytecode.OpGetItem, 0, dst, obj, sl)
	case ast.Store:
		c.u.seq.emit(loc, bytecode.OpStoreItem, 0, obj, sl, dst)
	case ast.Del:
		c.u.seq.emit(loc, bytecode.OpDeleteItem, 0, obj, sl, 0)
	}
	return nil
}

func (c *compiler) codegenSeq(xs []ast.ExprTy, dst int32, op bytecode.Op) *pyerr.Exception {
	loc := noLocation
	if len(xs) != 0 {
		loc = LOC(xs[0])
	}
	return c.codegenSeqLoc(xs, dst, op, loc)
}

// _PY_STACK_USE_GUIDELINE is pycore_compile.h's bound on the stack a
// display or call may use before codegen builds it incrementally.
const _PY_STACK_USE_GUIDELINE = 30

// codegenSeqLoc translates starunpack_helper_impl for the displays (pushed 0,
// no injected argument). op is the display's BUILD_TUPLE, BUILD_LIST or
// BUILD_SET; a tuple is built as C builds it, with BUILD_LIST, LIST_APPEND
// and LIST_EXTEND, and INTRINSIC_LIST_TO_TUPLE at the end. orochi: the
// elements C pushes before it builds the sequence are a register run.
func (c *compiler) codegenSeqLoc(xs []ast.ExprTy, dst int32, op bytecode.Op, loc location) *pyerr.Exception {
	n := len(xs)
	big := n > _PY_STACK_USE_GUIDELINE
	seenStar := false
	for _, elt := range xs {
		if _, ok := elt.(*ast.Starred); ok {
			seenStar = true
			break
		}
	}
	if !seenStar && n >= 3 && !big && (op == bytecode.OpBuildList || op == bytecode.OpBuildSet) && allConstants(xs) {
		// flowgraph.c optimize_lists_and_sets: a constant list/set of at
		// least three elements is rebuilt from one constant tuple/frozenset.
		vals := make([]bytecode.Const, len(xs))
		for i, x := range xs {
			vals[i], _ = constantValue(x)
		}
		seed := bytecode.Const{Kind: bytecode.ConstTuple, Items: vals}
		if op == bytecode.OpBuildSet {
			seed.Kind = bytecode.ConstFrozenset
		}
		c.u.seq.emit(loc, op, 0, dst, dst, 0)
		v := c.u.regs.alloc()
		c.u.seq.emit(loc, bytecode.OpLoadConst, 0, v, int32(c.addConst(seed)), 0)
		if op == bytecode.OpBuildList {
			c.u.seq.emit(loc, bytecode.OpListExtend, 0, dst, v, 0)
		} else {
			c.u.seq.emit(loc, bytecode.OpSetUpdate, 0, dst, v, 0)
		}
		return nil
	}
	if !seenStar && !big {
		if n == 0 {
			// There are no operands, and a run of none has no register to
			// begin at that is certain to exist.
			c.u.seq.emit(loc, op, 0, dst, dst, 0)
			return nil
		}
		base := c.u.regs.allocRun(n)
		for i, elt := range xs {
			if ex := c.visitExpr(elt, base+int32(i)); ex != nil {
				return ex
			}
		}
		c.u.seq.emit(loc, op, 0, dst, base, int32(n))
		return nil
	}
	build, add, extend := bytecode.OpBuildList, bytecode.OpListAppend, bytecode.OpListExtend
	if op == bytecode.OpBuildSet {
		build, add, extend = bytecode.OpBuildSet, bytecode.OpSetAdd, bytecode.OpSetUpdate
	}
	sequenceBuilt := false
	if big {
		c.u.seq.emit(loc, build, 0, dst, dst, 0)
		sequenceBuilt = true
	}
	// The elements before the first starred one, which C leaves on the stack
	// for the build.
	pushed := 0
	if !sequenceBuilt {
		for _, elt := range xs {
			if _, ok := elt.(*ast.Starred); ok {
				break
			}
			pushed++
		}
	}
	base := c.u.regs.allocRun(pushed)
	for i, elt := range xs {
		if s, ok := elt.(*ast.Starred); ok {
			if !sequenceBuilt {
				if i == 0 {
					base = dst
				}
				c.u.seq.emit(loc, build, 0, dst, base, int32(i))
				sequenceBuilt = true
			}
			mark := c.u.regs.mark()
			v := c.u.regs.alloc()
			if ex := c.visitExpr(s.Value, v); ex != nil {
				return ex
			}
			c.u.seq.emit(loc, extend, 0, dst, v, 0)
			c.u.regs.release(mark)
		} else if sequenceBuilt {
			mark := c.u.regs.mark()
			v := c.u.regs.alloc()
			if ex := c.visitExpr(elt, v); ex != nil {
				return ex
			}
			c.u.seq.emit(loc, add, 0, dst, v, 0)
			c.u.regs.release(mark)
		} else if ex := c.visitExpr(elt, base+int32(i)); ex != nil {
			return ex
		}
	}
	if op == bytecode.OpBuildTuple {
		c.u.seq.emit(loc, bytecode.OpIntrinsic1, 0, dst, dst, INTRINSIC_LIST_TO_TUPLE)
	}
	return nil
}

// codegenSubdict is codegen_subdict: the items begin..end-1 of x, which have
// no **. A run of more than _PY_STACK_USE_GUIDELINE operands is built one
// item at a time with BUILD_MAP 0 and MAP_ADD, so that the temporaries of
// one item are free for the next, as C's stack is; a shorter one is a run of
// registers for one BUILD_MAP. The dict is made in dst.
func (c *compiler) codegenSubdict(x *ast.Dict, begin, end int, dst int32) *pyerr.Exception {
	loc := LOC(x)
	n := end - begin
	big := n*2 > _PY_STACK_USE_GUIDELINE
	if big {
		c.u.seq.emit(loc, bytecode.OpBuildMap, 0, dst, dst, 0)
		for i := begin; i < end; i++ {
			mark := c.u.regs.mark()
			k, v := c.u.regs.alloc(), c.u.regs.alloc()
			if ex := c.visitExpr(x.Keys[i], k); ex != nil {
				return ex
			}
			if ex := c.visitExpr(x.Values[i], v); ex != nil {
				return ex
			}
			c.u.seq.emit(loc, bytecode.OpMapAdd, 0, dst, k, v)
			c.u.regs.release(mark)
		}
		return nil
	}
	mark := c.u.regs.mark()
	base := c.u.regs.allocRun(2 * n)
	for i := begin; i < end; i++ {
		j := int32(2 * (i - begin))
		if ex := c.visitExpr(x.Keys[i], base+j); ex != nil {
			return ex
		}
		if ex := c.visitExpr(x.Values[i], base+j+1); ex != nil {
			return ex
		}
	}
	c.u.seq.emit(loc, bytecode.OpBuildMap, 0, dst, base, int32(n))
	c.u.regs.release(mark)
	return nil
}

// codegenDict is codegen_dict. The items between two ** are built a
// subdict at a time, and each is merged into the dict made so far with
// DICT_UPDATE, so that a dict display needs a bounded number of registers
// however many items it has.
func (c *compiler) codegenDict(x *ast.Dict, dst int32) *pyerr.Exception {
	loc := LOC(x)
	n := len(x.Values)
	haveDict := false
	elements := 0
	// subdict builds the items begin..end-1, into dst when the dict has not
	// been begun and else into a register of its own, to be merged.
	subdict := func(begin, end int) *pyerr.Exception {
		mark := c.u.regs.mark()
		defer c.u.regs.release(mark)
		if !haveDict {
			haveDict = true
			return c.codegenSubdict(x, begin, end, dst)
		}
		sub := c.u.regs.alloc()
		if ex := c.codegenSubdict(x, begin, end, sub); ex != nil {
			return ex
		}
		c.u.seq.emit(loc, bytecode.OpDictUpdate, 0, dst, sub, 0)
		return nil
	}
	for i := 0; i < n; i++ {
		if x.Keys[i] == nil {
			if elements != 0 {
				if ex := subdict(i-elements, i); ex != nil {
					return ex
				}
				elements = 0
			}
			if !haveDict {
				c.u.seq.emit(loc, bytecode.OpBuildMap, 0, dst, dst, 0)
				haveDict = true
			}
			mark := c.u.regs.mark()
			v := c.u.regs.alloc()
			if ex := c.visitExpr(x.Values[i], v); ex != nil {
				return ex
			}
			c.u.seq.emit(loc, bytecode.OpDictUpdate, 0, dst, v, 0)
			c.u.regs.release(mark)
		} else if elements*2 > _PY_STACK_USE_GUIDELINE {
			if ex := subdict(i-elements, i+1); ex != nil {
				return ex
			}
			elements = 0
		} else {
			elements++
		}
	}
	if elements != 0 {
		if ex := subdict(n-elements, n); ex != nil {
			return ex
		}
	}
	if !haveDict {
		c.u.seq.emit(loc, bytecode.OpBuildMap, 0, dst, dst, 0)
	}
	return nil
}

func (c *compiler) codegenSlice(x *ast.Slice, dst int32) *pyerr.Exception {
	loc := LOC(x)
	if isConstantSlice(x) {
		part := func(e ast.ExprTy) bytecode.Const {
			if e == nil {
				return bytecode.Const{Kind: bytecode.ConstNone}
			}
			return constFromPython(e.(*ast.Constant).Value)
		}
		idx := c.addConst(bytecode.Const{Kind: bytecode.ConstSlice,
			Items: []bytecode.Const{part(x.Lower), part(x.Upper), part(x.Step)}})
		c.u.seq.emit(loc, bytecode.OpLoadConst, 0, dst, int32(idx), 0)
		return nil
	}
	base := c.u.regs.allocRun(3)
	parts := []ast.ExprTy{x.Lower, x.Upper, x.Step}
	n := 3
	if x.Step == nil {
		n = 2
		parts = parts[:2]
	}
	for i, e := range parts {
		if e != nil {
			if ex := c.visitExpr(e, base+int32(i)); ex != nil {
				return ex
			}
		} else {
			c.emitLoadNone(loc, base+int32(i))
		}
	}
	c.u.seq.emit(loc, bytecode.OpBuildSlice, 0, dst, base, int32(n))
	return nil
}
