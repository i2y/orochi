// Translated from CPython 3.14.6 Python/codegen.c: comprehension scopes.
// orochi: PEP 709 inlining is a register approximation of
// push_inlined_comprehension_state; see codegenInlineComprehension.

package compiler

import (
	"fmt"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/pyerr"
)

func compName(kind int) string {
	return []string{"<listcomp>", "<setcomp>", "<dictcomp>", "<genexpr>"}[kind]
}

func (c *compiler) compileCompLevel(gens []ast.ComprehensionTy, i int, output func() *pyerr.Exception) *pyerr.Exception {
	g := gens[i]
	loc := LOC(g.Iter)
	iter := c.u.regs.alloc()
	if i == 0 {
		// The outermost iterable is the hidden first positional argument .0.
		c.u.seq.emit(loc, bytecode.OpCheckFast, 0, 0, 0, 0)
		c.u.seq.emit(loc, bytecode.OpMove, 0, iter, 0, 0)
	} else {
		if ex := c.visitExpr(g.Iter, iter); ex != nil {
			return ex
		}
	}
	if g.IsAsync != 0 {
		if i > 0 {
			// The caller made the outermost iterable's iterator
			// (codegen_comprehension_iter); a sub-iter is made here.
			c.u.seq.emit(loc, bytecode.OpGetAIter, 0, iter, iter, 0)
		}
		loop, end, except := c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel()
		astart, aend := c.u.seq.newLabel(), c.u.seq.newLabel()
		exc := c.u.regs.alloc()
		c.u.seq.useLabel(loop)
		c.u.fblocks = append(c.u.fblocks, fblockinfo{typ: fblockAsyncComprehensionGenerator, block: loop, exit: end, loc: loc})
		c.u.seq.useLabel(astart)
		c.u.seq.protect(astart, aend, except, exc, false)
		awaitable := c.u.regs.alloc()
		c.u.seq.emit(loc, bytecode.OpGetANext, 0, awaitable, iter, 0)
		if ex := c.emitYieldFromReady(loc, awaitable, awaitable, true); ex != nil {
			return ex
		}
		c.u.seq.useLabel(aend)
		if ex := c.codegenStoreTarget(g.Target, awaitable); ex != nil {
			return ex
		}
		for _, cond := range g.Ifs {
			if ex := c.codegenJumpIf(cond, loop, false); ex != nil {
				return ex
			}
		}
		if i+1 == len(gens) {
			if ex := output(); ex != nil {
				return ex
			}
		} else {
			if ex := c.compileCompLevel(gens, i+1, output); ex != nil {
				return ex
			}
		}
		c.u.seq.emitJump(noLocation, bytecode.OpJump, loop, 0, 0)
		c.u.fblocks = c.u.fblocks[:len(c.u.fblocks)-1]
		c.u.seq.useLabel(except)
		c.u.seq.emit(loc, bytecode.OpEndAsyncFor, 0, exc, iter, 0)
		c.u.seq.useLabel(end)
		return nil
	}
	if i > 0 {
		c.u.seq.emit(loc, bytecode.OpGetIter, 0, iter, iter, 0)
	}
	loop, end := c.u.seq.newLabel(), c.u.seq.newLabel()
	c.u.seq.useLabel(loop)
	val := c.u.regs.alloc()
	c.u.seq.emitJump(loc, bytecode.OpForIter, end, val, iter)
	if ex := c.codegenStoreTarget(g.Target, val); ex != nil {
		return ex
	}
	for _, cond := range g.Ifs {
		if ex := c.codegenJumpIf(cond, loop, false); ex != nil {
			return ex
		}
	}
	if i+1 == len(gens) {
		if ex := output(); ex != nil {
			return ex
		}
	} else {
		if ex := c.compileCompLevel(gens, i+1, output); ex != nil {
			return ex
		}
	}
	c.u.seq.emitJump(noLocation, bytecode.OpJump, loop, 0, 0)
	c.u.seq.useLabel(end)
	return nil
}

func targetNames(t ast.ExprTy, out map[string]bool) {
	switch x := t.(type) {
	case *ast.Name:
		out[string(x.Id)] = true
	case *ast.Tuple:
		for _, e := range x.Elts {
			targetNames(e, out)
		}
	case *ast.List:
		for _, e := range x.Elts {
			targetNames(e, out)
		}
	case *ast.Starred:
		targetNames(x.Value, out)
	}
}

func (c *compiler) compileInlineCompLevel(gens []ast.ComprehensionTy, i int, outer int32, output func() *pyerr.Exception) *pyerr.Exception {
	g := gens[i]
	loc := LOC(g.Iter)
	iter := outer
	if i > 0 {
		iter = c.u.regs.alloc()
		if ex := c.visitExpr(g.Iter, iter); ex != nil {
			return ex
		}
		c.u.seq.emit(loc, bytecode.OpGetIter, 0, iter, iter, 0)
	}
	loop, end := c.u.seq.newLabel(), c.u.seq.newLabel()
	c.u.seq.useLabel(loop)
	val := c.u.regs.alloc()
	c.u.seq.emitJump(loc, bytecode.OpForIter, end, val, iter)
	if ex := c.codegenStoreTarget(g.Target, val); ex != nil {
		return ex
	}
	for _, cond := range g.Ifs {
		if ex := c.codegenJumpIf(cond, loop, false); ex != nil {
			return ex
		}
	}
	if i+1 == len(gens) {
		if ex := output(); ex != nil {
			return ex
		}
	} else {
		if ex := c.compileInlineCompLevel(gens, i+1, -1, output); ex != nil {
			return ex
		}
	}
	c.u.seq.emitJump(noLocation, bytecode.OpJump, loop, 0, 0)
	c.u.seq.useLabel(end)
	return nil
}

// codegenInlineComprehension is the register form of PEP 709 inlining. The
// iteration variables become hidden fast variables of the containing scope;
// their previous values are saved and restored around the comprehension.
func (c *compiler) codegenInlineComprehension(owner ast.ExprTy, elt, val ast.ExprTy, gens []ast.ComprehensionTy, kind int, dst int32) *pyerr.Exception {
	loc := LOC(owner)
	vars := map[string]bool{}
	for _, g := range gens {
		targetNames(g.Target, vars)
	}
	// codegen_comprehension_iter: the outermost iterable is evaluated in
	// the enclosing scope, before the iteration variables are saved.
	outer := c.u.regs.alloc()
	if ex := c.visitExpr(gens[0].Iter, outer); ex != nil {
		return ex
	}
	c.u.seq.emit(LOC(gens[0].Iter), bytecode.OpGetIter, 0, outer, outer, 0)
	c.u.inlineCompVars = append(c.u.inlineCompVars, vars)
	defer func() { c.u.inlineCompVars = c.u.inlineCompVars[:len(c.u.inlineCompVars)-1] }()
	// Save all pre-existing iteration variables before building the result.
	saves := map[string]int32{}
	for name := range vars {
		fast := c.hiddenFastReg(c.maybeMangle(name))
		save := c.u.regs.alloc()
		c.u.seq.emit(loc, bytecode.OpMove, 0, save, fast, 0)
		saves[name] = save
	}
	container := dst
	switch kind {
	case 0:
		c.u.seq.emit(loc, bytecode.OpBuildList, 0, container, container, 0)
	case 1:
		c.u.seq.emit(loc, bytecode.OpBuildSet, 0, container, container, 0)
	case 2:
		c.u.seq.emit(loc, bytecode.OpBuildMap, 0, container, container, 0)
	}
	output := func() *pyerr.Exception {
		e := c.u.regs.alloc()
		if ex := c.visitExpr(elt, e); ex != nil {
			return ex
		}
		switch kind {
		case 0:
			c.u.seq.emit(LOC(elt), bytecode.OpListAppend, 0, container, e, 0)
		case 1:
			c.u.seq.emit(LOC(elt), bytecode.OpSetAdd, 0, container, e, 0)
		case 2:
			v := c.u.regs.alloc()
			if ex := c.visitExpr(val, v); ex != nil {
				return ex
			}
			c.u.seq.emit(LOC(elt), bytecode.OpMapAdd, 0, container, e, v)
		}
		return nil
	}
	if ex := c.compileInlineCompLevel(gens, 0, outer, output); ex != nil {
		return ex
	}
	// Restore the variables that the hidden comprehension machinery borrowed.
	for name, save := range saves {
		fast := c.hiddenFastReg(c.maybeMangle(name))
		c.u.seq.emit(noLocation, bytecode.OpMove, 0, fast, save, 0)
	}
	return nil
}

func (c *compiler) codegenComprehension(owner ast.ExprTy, elt, val ast.ExprTy, gens []ast.ComprehensionTy, kind int, dst int32) *pyerr.Exception {
	if len(gens) == 0 {
		return c.systemError("comprehension without generators")
	}
	if kind != 3 {
		async := false
		for _, g := range gens {
			if g.IsAsync != 0 {
				async = true
			}
		}
		if !async {
			return c.codegenInlineComprehension(owner, elt, val, gens, kind, dst)
		}
	}
	loc := LOC(owner)
	if !c.enterScope(compName(kind), COMPILE_SCOPE_COMPREHENSION, owner, loc.Lineno, "", 1, 0, 0) {
		return c.err
	}
	container := int32(-1)
	if kind != 3 {
		container = c.u.regs.alloc()
		switch kind {
		case 0:
			c.u.seq.emit(loc, bytecode.OpBuildList, 0, container, container, 0)
		case 1:
			c.u.seq.emit(loc, bytecode.OpBuildSet, 0, container, container, 0)
		case 2:
			c.u.seq.emit(loc, bytecode.OpBuildMap, 0, container, container, 0)
		}
	}
	output := func() *pyerr.Exception {
		e := c.u.regs.alloc()
		if ex := c.visitExpr(elt, e); ex != nil {
			return ex
		}
		switch kind {
		case 0:
			c.u.seq.emit(LOC(elt), bytecode.OpListAppend, 0, container, e, 0)
		case 1:
			c.u.seq.emit(LOC(elt), bytecode.OpSetAdd, 0, container, e, 0)
		case 2:
			v := c.u.regs.alloc()
			if ex := c.visitExpr(val, v); ex != nil {
				return ex
			}
			c.u.seq.emit(LOC(elt), bytecode.OpMapAdd, 0, container, e, v)
		case 3:
			if c.u.ste.SteGenerator && c.u.ste.SteCoroutine {
				c.u.seq.emit(LOC(elt), bytecode.OpIntrinsic1, 0, e, e, INTRINSIC_ASYNC_GEN_WRAP)
			}
			c.u.seq.emit(LOC(elt), bytecode.OpYield, 0, e, e, -1)
		}
		return nil
	}
	if ex := c.compileCompLevel(gens, 0, output); ex != nil {
		c.exitScope()
		return ex
	}
	if kind == 3 {
		// codegen_wrap_in_stopiteration_handler for generator expressions.
		start, end, handler := c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel()
		exc := c.u.regs.allocRun(2)
		c.u.seq.labels[start.id] = 0
		c.u.seq.protect(start, end, handler, exc, true)
		c.u.seq.useLabel(end)
		ret := c.u.regs.alloc()
		c.emitLoadNone(noLocation, ret)
		c.u.seq.emit(noLocation, bytecode.OpReturn, 0, ret, 0, 0)
		c.u.seq.useLabel(handler)
		out := c.u.regs.alloc()
		c.u.seq.emit(noLocation, bytecode.OpIntrinsic1, 0, out, exc, INTRINSIC_STOPITERATION_ERROR)
		c.u.seq.emit(noLocation, bytecode.OpReraise, 0, out, exc+1, 0)
	} else {
		ret := c.u.regs.alloc()
		c.u.seq.emit(noLocation, bytecode.OpMove, 0, ret, container, 0)
		c.u.seq.emit(noLocation, bytecode.OpReturn, 0, ret, 0, 0)
	}
	co, ex := c.optimizeAndAssemble(false)
	c.exitScope()
	if ex != nil {
		return ex
	}
	// Closure, when the comprehension uses outer variables.
	flags := 0
	var closure int32 = -1
	for _, k := range co.LocalsPlusKinds {
		if k&CO_FAST_FREE != 0 {
			closure = c.u.regs.alloc()
			flags = MAKE_FUNCTION_CLOSURE
			break
		}
	}
	if closure >= 0 {
		if ex := c.closureTupleFor(co, closure); ex != nil {
			return ex
		}
	}
	ci := c.addConst(bytecode.Const{Kind: bytecode.ConstCode, Code: co})
	fn := c.u.regs.alloc()
	if closure >= 0 {
		run := c.u.regs.allocRun(1)
		c.u.seq.emit(noLocation, bytecode.OpMove, 0, run, closure, 0)
		c.u.seq.emit(loc, bytecode.OpMakeFunction, uint8(flags), fn, int32(ci), run)
	} else {
		c.u.seq.emit(loc, bytecode.OpMakeFunction, 0, fn, int32(ci), -1)
	}
	// codegen_comprehension_iter: the function takes the outermost
	// iterable's iterator as .0.
	outer := c.u.regs.alloc()
	if ex := c.visitExpr(gens[0].Iter, outer); ex != nil {
		return ex
	}
	if gens[0].IsAsync != 0 {
		c.u.seq.emit(LOC(gens[0].Iter), bytecode.OpGetAIter, 0, outer, outer, 0)
	} else {
		c.u.seq.emit(LOC(gens[0].Iter), bytecode.OpGetIter, 0, outer, outer, 0)
	}
	c.emitCallRun(loc, dst, fn, outer)
	isAsync := false
	for _, g := range gens {
		if g.IsAsync != 0 {
			isAsync = true
		}
	}
	if isAsync && kind != 3 {
		c.u.seq.emit(loc, bytecode.OpGetAwaitable, 0, dst, dst, 0)
		if ex := c.emitYieldFromReady(loc, dst, dst, true); ex != nil {
			return ex
		}
	}
	return nil
}

func (c *compiler) codegenAsyncComprehensionFallback(owner ast.ExprTy, dst int32) *pyerr.Exception {
	// The async comprehension structure is translated in a later pass. A
	// compile-time SystemError is more useful than silently incorrect control flow.
	return c.systemError("orochi: async comprehensions are not compiled yet (%s)", fmt.Sprintf("%T", owner))
}
