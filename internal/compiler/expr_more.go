// Translated from CPython 3.14.6 Python/codegen.c: calls, formatted strings,
// await and yield-from lowering.

package compiler

import (
	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/pyerr"
)

func hasStarred(xs []ast.ExprTy) bool {
	for _, x := range xs {
		if _, ok := x.(*ast.Starred); ok {
			return true
		}
	}
	return false
}
func hasKwUnpack(xs []ast.KeywordTy) bool {
	for _, x := range xs {
		if x.Arg == "" {
			return true
		}
	}
	return false
}

// codegenCall translates codegen_call_helper. orochi: the operand run is a
// contiguous run of registers beginning at the callable, as OpCall requires;
// CPython's PUSH_NULL / method-or-self pair occupies B and B+1.
func (c *compiler) codegenCall(x *ast.Call, dst int32) *pyerr.Exception {
	if hasStarred(x.Args) || hasKwUnpack(x.Keywords) {
		return c.codegenCallEx(x, dst)
	}
	nargs, nkw := len(x.Args), len(x.Keywords)
	total := nargs + nkw
	runLen := total + 2
	if nkw != 0 {
		runLen++
	}
	base := c.u.regs.allocRun(runLen)
	loc := LOC(x)
	if at, ok := x.Func.(*ast.Attribute); ok {
		obj := c.u.regs.alloc()
		if ex := c.visitExpr(at.Value, obj); ex != nil {
			return ex
		}
		ni := c.addName(string(at.Attr))
		c.u.seq.emit(LOC(at), bytecode.OpLoadMethod, 0, base, obj, int32(ni))
	} else {
		if ex := c.visitExpr(x.Func, base); ex != nil {
			return ex
		}
		c.u.seq.emit(LOC(x.Func), bytecode.OpLoadNull, 0, base+1, 0, 0)
	}
	for i, a := range x.Args {
		if ex := c.visitExpr(a, base+2+int32(i)); ex != nil {
			return ex
		}
	}
	kwnames := make([]string, nkw)
	for i, kw := range x.Keywords {
		if ex := c.visitExpr(kw.Value, base+2+int32(nargs+i)); ex != nil {
			return ex
		}
		kwnames[i] = string(kw.Arg)
	}
	if nkw == 0 {
		c.u.seq.emit(loc, bytecode.OpCall, 0, dst, base, int32(total))
	} else {
		// The tuple of keyword names is the extra register after the argument run.
		idx := c.addConst(tupleConstStrings(kwnames))
		c.u.seq.emit(loc, bytecode.OpLoadConst, 0, base+2+int32(total), int32(idx), 0)
		c.u.seq.emit(loc, bytecode.OpCallKw, 0, dst, base, int32(total))
	}
	return nil
}

func (c *compiler) codegenCallEx(x *ast.Call, dst int32) *pyerr.Exception {
	base := c.u.regs.allocRun(4)
	if ex := c.visitExpr(x.Func, base); ex != nil {
		return ex
	}
	c.u.seq.emit(LOC(x.Func), bytecode.OpLoadNull, 0, base+1, 0, 0)
	// Positional arguments are a tuple when possible, otherwise a list extended
	// by starred iterables and finally converted to a tuple.
	if len(x.Args) == 0 {
		idx := c.addConst(bytecode.Const{Kind: bytecode.ConstTuple})
		c.u.seq.emit(LOC(x), bytecode.OpLoadConst, 0, base+2, int32(idx), 0)
	} else if ex := c.codegenSeq(x.Args, base+2, bytecode.OpBuildTuple); ex != nil {
		return ex
	}
	// Keywords: literal keys use MapAdd, ** values use DictMerge (which checks
	// duplicates against the keys already present).
	hasKw := len(x.Keywords) != 0
	if hasKw {
		c.u.seq.emit(LOC(x), bytecode.OpBuildMap, 0, base+3, base+3, 0)
		for _, kw := range x.Keywords {
			v := c.u.regs.alloc()
			if ex := c.visitExpr(kw.Value, v); ex != nil {
				return ex
			}
			if kw.Arg == "" {
				// Function keys is only used for the duplicate check; passing NULL
				// loses exactness in a few mixed cases, retained in the report.
				c.u.seq.emit(LOC(kw), bytecode.OpDictMerge, 0, base+3, v, base)
			} else {
				k := c.u.regs.alloc()
				idx := c.addConst(bytecode.Const{Kind: bytecode.ConstStr, Str: string(kw.Arg)})
				c.u.seq.emit(LOC(kw), bytecode.OpLoadConst, 0, k, int32(idx), 0)
				c.u.seq.emit(LOC(kw), bytecode.OpMapAdd, 0, base+3, k, v)
			}
		}
	} else {
		c.u.seq.emit(LOC(x), bytecode.OpLoadNull, 0, base+3, 0, 0)
	}
	c.u.seq.emit(LOC(x), bytecode.OpCallEx, 0, dst, base, 0)
	return nil
}

func conversionChar(n int) int32 {
	// CPython passes the conversion character as its one-byte integer value.
	switch n {
	case 115:
		return 's'
	case 114:
		return 'r'
	case 97:
		return 'a'
	}
	return int32(n)
}

func (c *compiler) codegenFormattedValue(x *ast.FormattedValue, dst int32) *pyerr.Exception {
	loc := LOC(x)
	v := c.u.regs.alloc()
	if ex := c.visitExpr(x.Value, v); ex != nil {
		return ex
	}
	if x.Conversion != -1 && x.Conversion != 0 {
		c.u.seq.emit(loc, bytecode.OpConvertValue, 0, v, v, conversionChar(x.Conversion))
	}
	if x.FormatSpec != nil {
		spec := c.u.regs.alloc()
		if j, ok := x.FormatSpec.(*ast.JoinedStr); ok {
			if ex := c.codegenJoinedStr(j.Values, spec, false); ex != nil {
				return ex
			}
		} else if ex := c.visitExpr(x.FormatSpec, spec); ex != nil {
			return ex
		}
		c.u.seq.emit(loc, bytecode.OpFormatWithSpec, 0, dst, v, spec)
	} else {
		c.u.seq.emit(loc, bytecode.OpFormatSimple, 0, dst, v, 0)
	}
	return nil
}

func (c *compiler) codegenInterpolation(x *ast.Interpolation, dst int32) *pyerr.Exception {
	v := c.u.regs.alloc()
	if ex := c.visitExpr(x.Value, v); ex != nil {
		return ex
	}
	conv := int32(-1)
	if x.Conversion != 0 {
		conv = conversionChar(x.Conversion)
	}
	var spec int32 = -1
	if x.FormatSpec != nil {
		spec = c.u.regs.alloc()
		if ex := c.visitExpr(x.FormatSpec, spec); ex != nil {
			return ex
		}
	}
	c.u.seq.emit(LOC(x), bytecode.OpBuildInterpolation, 0, dst, v, spec)
	// orochi: the conversion integer travels in Flags because the op has no
	// spare immediate operand.
	if conv >= 0 {
		c.u.seq.instrs[len(c.u.seq.instrs)-1].Flags = uint8(conv)
	}
	return nil
}

func (c *compiler) codegenJoinedStr(values []ast.ExprTy, dst int32, template bool) *pyerr.Exception {
	if len(values) == 0 {
		idx := c.addConst(bytecode.Const{Kind: bytecode.ConstStr})
		loc := noLocation
		c.u.seq.emit(loc, bytecode.OpLoadConst, 0, dst, int32(idx), 0)
		return nil
	}
	base := c.u.regs.allocRun(len(values))
	var loc location = noLocation
	for i, v := range values {
		if i == 0 {
			loc = LOC(v)
		}
		if f, ok := v.(*ast.FormattedValue); ok && !template {
			if ex := c.codegenFormattedValue(f, base+int32(i)); ex != nil {
				return ex
			}
		} else if ip, ok := v.(*ast.Interpolation); ok && template {
			if ex := c.codegenInterpolation(ip, base+int32(i)); ex != nil {
				return ex
			}
		} else if ex := c.visitExpr(v, base+int32(i)); ex != nil {
			return ex
		}
	}
	if template {
		// The constant strings of a template are the even-indexed values in CPython's
		// construction. Here the pieces are already a contiguous run; BuildTemplate
		// receives separate string and interpolation starts as ops.go specifies.
		// orochi: this simple implementation preserves value order but is not yet
		// CPython's exact even/odd split for nested formats.
		c.u.seq.emit(loc, bytecode.OpBuildTemplate, 0, dst, base, base)
	} else {
		c.u.seq.emit(loc, bytecode.OpBuildString, 0, dst, base, int32(len(values)))
	}
	return nil
}

// codegenYieldFrom is codegen_addop_yield plus codegen_add_yield_from. The
// handler around OpYield is the register-bytecode form of SEND's SETUP_FINALLY
// and CLEANUP_THROW block.
func (c *compiler) codegenYieldFrom(value ast.ExprTy, dst int32, await bool) *pyerr.Exception {
	loc := LOC(value)
	iter := c.u.regs.alloc()
	if ex := c.visitExpr(value, iter); ex != nil {
		return ex
	}
	if await {
		c.u.seq.emit(loc, bytecode.OpGetAwaitable, 0, iter, iter, 0)
	} else {
		c.u.seq.emit(loc, bytecode.OpGetYieldFromIter, 0, iter, iter, 0)
	}
	send := c.u.regs.alloc()
	c.emitLoadNone(loc, send)
	loop, exit, cleanup := c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel()
	exc := c.u.regs.alloc()
	c.u.seq.useLabel(loop)
	c.u.seq.emitJump(loc, bytecode.OpSend, exit, send, iter)
	ystart, yend := c.u.seq.newLabel(), c.u.seq.newLabel()
	c.u.seq.useLabel(ystart)
	c.u.seq.emit(loc, bytecode.OpYield, 1, send, send, iter)
	c.u.seq.useLabel(yend)
	c.u.seq.emitJump(noLocation, bytecode.OpJump, loop, 0, 0)
	c.u.seq.protect(ystart, yend, cleanup, exc, false)
	c.u.seq.useLabel(cleanup)
	c.u.seq.emit(noLocation, bytecode.OpCleanupThrow, 0, send, exc, 0)
	c.u.seq.useLabel(exit)
	if dst != send {
		c.u.seq.emit(noLocation, bytecode.OpMove, 0, dst, send, 0)
	}
	return nil
}

func (c *compiler) codegenAwait(x *ast.Await, dst int32) *pyerr.Exception {
	return c.codegenYieldFrom(x.Value, dst, true)
}
