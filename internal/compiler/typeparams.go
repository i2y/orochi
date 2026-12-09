// Translated from CPython 3.14.6 Python/codegen.c: PEP 695/696 type
// parameters, their lazy bounds and defaults, generic classes/functions and
// type aliases.

package compiler

import (
	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/pyerr"
	"github.com/i2y/orochi/internal/symtable"
)

// emitIntrinsic2 emits a binary intrinsic, whose inputs must be adjacent in
// orochi's register encoding.
func (c *compiler) emitIntrinsic2(loc location, dst, x, y int32, intrinsic int32) {
	run := c.u.regs.allocRun(2)
	c.u.seq.emit(loc, bytecode.OpMove, 0, run, x, 0)
	c.u.seq.emit(loc, bytecode.OpMove, 0, run+1, y, 0)
	c.u.seq.emit(loc, bytecode.OpIntrinsic2, 0, dst, run, intrinsic)
}

// emitMakeFunction is codegen_make_closure followed by MAKE_FUNCTION and its
// attribute registers in CPython's flag order.
func (c *compiler) emitMakeFunction(loc location, co *bytecode.Code, flags int, dst int32, defaults, kwdefaults, annotations, annotate int32) *pyerr.Exception {
	closure := int32(-1)
	for _, k := range co.LocalsPlusKinds {
		if k&CO_FAST_FREE != 0 {
			closure = c.u.regs.alloc()
			flags |= MAKE_FUNCTION_CLOSURE
			break
		}
	}
	if closure >= 0 {
		if ex := c.closureTupleFor(co, closure); ex != nil {
			return ex
		}
	}
	var attrs []int32
	if flags&MAKE_FUNCTION_DEFAULTS != 0 {
		attrs = append(attrs, defaults)
	}
	if flags&MAKE_FUNCTION_KWDEFAULTS != 0 {
		attrs = append(attrs, kwdefaults)
	}
	if flags&MAKE_FUNCTION_ANNOTATIONS != 0 {
		attrs = append(attrs, annotations)
	}
	if flags&MAKE_FUNCTION_CLOSURE != 0 {
		attrs = append(attrs, closure)
	}
	if flags&MAKE_FUNCTION_ANNOTATE != 0 {
		attrs = append(attrs, annotate)
	}
	ci := c.addConst(bytecode.Const{Kind: bytecode.ConstCode, Code: co})
	run := int32(-1)
	if len(attrs) != 0 {
		run = c.u.regs.allocRun(len(attrs))
		for i, r := range attrs {
			c.u.seq.emit(noLocation, bytecode.OpMove, 0, run+int32(i), r, 0)
		}
	}
	c.u.seq.emit(loc, bytecode.OpMakeFunction, uint8(flags), dst, int32(ci), run)
	return nil
}

func oneTupleReg(c *compiler, loc location) int32 {
	r := c.u.regs.alloc()
	one := bytecode.Const{Kind: bytecode.ConstTuple, Items: []bytecode.Const{{Kind: bytecode.ConstInt, Int: 1}}}
	c.u.seq.emit(loc, bytecode.OpLoadConst, 0, r, int32(c.addConst(one)), 0)
	return r
}

// findTypeVariableEntry finds the TypeVariableBlock symtable entry for a
// bound/default expression. CPython addresses these entries as typeparam and
// typeparam+1; orochi cannot form that second key outside package symtable,
// so it uses the entry's unique source span.
func (c *compiler) findTypeVariableEntry(e ast.ExprTy) *symtable.PySTEntryObject {
	want := LOC(e)
	for _, ste := range c.st.StBlocks {
		if ste.SteType == symtable.TypeVariableBlock && ste.SteLoc == want {
			return ste
		}
	}
	return nil
}

// codegenTypeParamBoundOrDefault translates
// codegen_type_param_bound_or_default. The returned register holds a function
// with the one-element defaults tuple (1,), exactly as CPython's lazy
// bound/default evaluator receives it.
func (c *compiler) codegenTypeParamBoundOrDefault(e ast.ExprTy, name string, allowStarred bool) (int32, *pyerr.Exception) {
	loc := LOC(e)
	defaults := oneTupleReg(c, loc)
	entry := c.findTypeVariableEntry(e)
	if entry == nil {
		return 0, c.systemError("missing type-variable scope for %s", name)
	}
	if !c.enterScope(name, COMPILE_SCOPE_ANNOTATIONS, entry, loc.Lineno, "", 0, 1, 0) {
		return 0, c.err
	}
	// codegen_setup_annotations_scope's format guard.
	format := int32(0)
	limit := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpLoadInt, 0, limit, 2, 0)
	cmp := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpGt, 0, cmp, format, limit)
	body := c.u.seq.newLabel()
	c.u.seq.emitJump(loc, bytecode.OpJumpIfFalse, body, cmp, 0)
	err := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpLoadCommonConstant, 0, err, 1, 0)
	c.u.seq.emit(loc, bytecode.OpRaise, 0, err, -1, 0)
	c.u.seq.useLabel(body)
	result := c.u.regs.alloc()
	if allowStarred {
		if st, ok := e.(*ast.Starred); ok {
			if ex := c.visitExpr(st.Value, result); ex != nil {
				c.exitScope()
				return 0, ex
			}
			out := c.u.regs.allocRun(1)
			c.u.seq.emit(loc, bytecode.OpUnpackSequence, 0, out, result, 1)
			result = out
		} else if ex := c.visitExpr(e, result); ex != nil {
			c.exitScope()
			return 0, ex
		}
	} else if ex := c.visitExpr(e, result); ex != nil {
		c.exitScope()
		return 0, ex
	}
	c.u.seq.emit(loc, bytecode.OpReturn, 0, result, 0, 0)
	co, ex := c.optimizeAndAssemble(false)
	c.exitScope()
	if ex != nil {
		return 0, ex
	}
	fn := c.u.regs.alloc()
	if ex := c.emitMakeFunction(loc, co, MAKE_FUNCTION_DEFAULTS, fn, defaults, -1, -1, -1); ex != nil {
		return 0, ex
	}
	return fn, nil
}

// codegenTypeParams translates codegen_type_params and returns the register
// of the type-parameter tuple.
func (c *compiler) codegenTypeParams(tps []ast.TypeParamTy) (int32, *pyerr.Exception) {
	if len(tps) == 0 {
		return -1, nil
	}
	seenDefault := false
	values := make([]int32, len(tps))
	for i, tp := range tps {
		loc := LOC(tp)
		var name string
		var bound, def ast.ExprTy
		kind := 0
		allowStarred := false
		switch x := tp.(type) {
		case *ast.TypeVar:
			name, bound, def, kind = string(x.Name), x.Bound, x.DefaultValue, 0
		case *ast.TypeVarTuple:
			name, def, kind, allowStarred = string(x.Name), x.DefaultValue, 1, true
		case *ast.ParamSpec:
			name, def, kind = string(x.Name), x.DefaultValue, 2
		}
		nr := c.u.regs.alloc()
		ni := c.addConst(bytecode.Const{Kind: bytecode.ConstStr, Str: name})
		c.u.seq.emit(loc, bytecode.OpLoadConst, 0, nr, int32(ni), 0)
		value := c.u.regs.alloc()
		if bound != nil {
			lazy, ex := c.codegenTypeParamBoundOrDefault(bound, name, false)
			if ex != nil {
				return 0, ex
			}
			intrinsic := int32(INTRINSIC_TYPEVAR_WITH_BOUND)
			if _, ok := bound.(*ast.Tuple); ok {
				intrinsic = INTRINSIC_TYPEVAR_WITH_CONSTRAINTS
			}
			c.emitIntrinsic2(loc, value, nr, lazy, intrinsic)
		} else {
			intrinsic := int32(INTRINSIC_TYPEVAR)
			if kind == 1 {
				intrinsic = INTRINSIC_TYPEVARTUPLE
			} else if kind == 2 {
				intrinsic = INTRINSIC_PARAMSPEC
			}
			c.u.seq.emit(loc, bytecode.OpIntrinsic1, 0, value, nr, intrinsic)
		}
		if def != nil {
			seenDefault = true
			lazy, ex := c.codegenTypeParamBoundOrDefault(def, name, allowStarred)
			if ex != nil {
				return 0, ex
			}
			c.emitIntrinsic2(loc, value, value, lazy, INTRINSIC_SET_TYPEPARAM_DEFAULT)
		} else if seenDefault {
			return 0, c.error(loc, "non-default type parameter '%s' follows default type parameter", name)
		}
		// COPY 1 is identity in a register machine: the same value is both
		// stored under the type parameter's name and collected in the tuple.
		c.storeName(loc, name, value)
		values[i] = value
	}
	base := c.u.regs.allocRun(len(values))
	for i, v := range values {
		c.u.seq.emit(noLocation, bytecode.OpMove, 0, base+int32(i), v, 0)
	}
	out := c.u.regs.alloc()
	c.u.seq.emit(LOC(tps[0]), bytecode.OpBuildTuple, 0, out, base, int32(len(values)))
	return out, nil
}

// enterTypeParametersScope is codegen_enter_scope for the generic-parameters
// wrapper of a function, class or type alias.
func (c *compiler) enterTypeParametersScope(owner ast.Node, ownerName string, firstlineno int, private string, argcount int) bool {
	return c.enterScope("<generic parameters of "+ownerName+">", COMPILE_SCOPE_ANNOTATIONS,
		symtable.TypeParamsSeqKey(owner), firstlineno, private, argcount, 0, 0)
}

// finishTypeParametersScope returns result from the wrapper, assembles it and
// emits the outer closure construction plus its zero-argument call. This is
// the common shape of generic classes and type aliases.
func (c *compiler) finishTypeParametersScopeCall(loc location, result int32, args ...int32) (int32, *pyerr.Exception) {
	c.u.seq.emit(noLocation, bytecode.OpReturn, 0, result, 0, 0)
	co, ex := c.optimizeAndAssemble(false)
	c.exitScope()
	if ex != nil {
		return 0, ex
	}
	fn := c.u.regs.alloc()
	if ex := c.emitMakeFunction(loc, co, 0, fn, -1, -1, -1, -1); ex != nil {
		return 0, ex
	}
	out := c.u.regs.alloc()
	c.emitCallRun(loc, out, fn, args...)
	return out, nil
}

// finishTypeParametersScope is the zero-argument form used by classes and
// type aliases.
func (c *compiler) finishTypeParametersScope(loc location, result int32) (int32, *pyerr.Exception) {
	return c.finishTypeParametersScopeCall(loc, result)
}
