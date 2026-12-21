// Translated from CPython 3.15.3 Python/codegen.c and Python/compile.c:
// comprehension code generation and PEP 709 inlined-comprehension scope
// state.
//
// orochi: CPython isolates the iteration variables on its value stack. This
// translation keeps each saved value in a temporary register for the duration
// of the comprehension. CPython's END_FOR/POP_ITER and the SWAPs that keep the
// stack in order have no register-machine runtime effect and are omitted.

package compiler

import (
	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/pyerr"
	"github.com/i2y/orochi/internal/symtable"
)

const (
	compListcomp = iota
	compSetcomp
	compDictcomp
	compGenexp
)

func compName(kind int) string {
	return []string{"<listcomp>", "<setcomp>", "<dictcomp>", "<genexpr>"}[kind]
}

// inlinedComprehensionState is CPython's
// _PyCompile_InlinedComprehensionState, plus the register-machine labels and
// saved-value registers needed to implement its cleanup handler.
type inlinedComprehensionState struct {
	tempSymbols  map[string]int64
	fastHidden   map[string]bool
	pushedLocals []string
	savedRegs    []int32 // orochi: parallel to pushedLocals; C uses the value stack
	cleanup      label
	bodyStart    label
	bodyEnd      label
	excReg       int32
}

// addCellvar is _PyCompile_DictAddObj(metadata.u_cellvars, name) for a
// dynamically inserted cell variable.
func (c *compiler) addCellvar(name string) int32 {
	md := c.u.metadata
	if i, ok := md.cellvars.get(name); ok {
		return cellReg(i)
	}
	return cellReg(md.cellvars.addAt(name, len(md.cellvars.order)))
}

// addFreevar is _PyCompile_DictAddObj(metadata.u_freevars, name) for a
// dynamically inserted free variable. Values in u_freevars count the cell
// variables present at insertion time; this is the ordering rule behind
// gh-128632.
func (c *compiler) addFreevar(name string) int32 {
	md := c.u.metadata
	if i, ok := md.freevars.get(name); ok {
		return freeReg(i)
	}
	logical := len(md.cellvars.order) + len(md.freevars.order)
	return freeReg(md.freevars.addAt(name, logical))
}

// tweakInlinedComprehensionScopes translates
// _PyCompile_TweakInlinedComprehensionScopes.
func (c *compiler) tweakInlinedComprehensionScopes(loc location, entry *symtable.PySTEntryObject, state *inlinedComprehensionState) *pyerr.Exception {
	_ = loc // C takes loc only for error reporting; Go's map operations cannot fail here.
	inClassBlock := c.u.ste.SteType == symtable.ClassBlock && c.u.inInlinedComp == 0
	c.u.inInlinedComp++

	entry.SteSymbols.Items(func(k string, v int64) bool {
		symbol := v
		scope := symtable.SYMBOL_TO_SCOPE(symbol)
		outsymbol, _ := c.u.ste.SteSymbols.Get(k)
		outsc := symtable.SYMBOL_TO_SCOPE(outsymbol)

		// If a name has different scope inside than outside the comprehension,
		// temporarily handle it with the right scope while compiling the
		// comprehension. Free-in-comprehension names need no special handling;
		// cell-in-comprehension and free-outside is also uniformly *_DEREF.
		if (scope != outsc && scope != symtable.FREE && !(scope == symtable.CELL && outsc == symtable.FREE)) || inClassBlock {
			if state.tempSymbols == nil {
				state.tempSymbols = make(map[string]int64)
			}
			c.u.ste.SteSymbols.Set(k, v)
			state.tempSymbols[k] = outsymbol
		}

		// locals handling for names bound in comprehension (DEF_LOCAL |
		// DEF_NONLOCAL occurs in assignment expression to nonlocal)
		if (symbol&symtable.DEF_LOCAL != 0 && symbol&symtable.DEF_NONLOCAL == 0) || inClassBlock {
			if !symtable.PySTIsFunctionLike(c.u.ste) {
				// non-function scope: override this name to use fast locals
				orig := c.u.metadata.fasthidden[k]
				if !orig {
					c.u.metadata.fasthidden[k] = true
					if state.fastHidden == nil {
						state.fastHidden = make(map[string]bool)
					}
					state.fastHidden[k] = true
				}
			}
		}
		return true
	})
	return nil
}

// revertInlinedComprehensionScopes translates
// _PyCompile_RevertInlinedComprehensionScopes.
func (c *compiler) revertInlinedComprehensionScopes(loc location, state *inlinedComprehensionState) *pyerr.Exception {
	_ = loc
	c.u.inInlinedComp--
	if state.tempSymbols != nil {
		for k, v := range state.tempSymbols {
			c.u.ste.SteSymbols.Set(k, v)
		}
		state.tempSymbols = nil
	}
	if state.fastHidden != nil {
		for k := range state.fastHidden {
			// Set to false instead of deleting: presence in u_fasthidden is
			// what makes the final local CO_FAST_HIDDEN, while the value says
			// whether the name is currently overridden to be a fast local.
			c.u.metadata.fasthidden[k] = false
		}
		state.fastHidden = nil
	}
	return nil
}

// codegenPushInlinedComprehensionLocals translates
// codegen_push_inlined_comprehension_locals. The old value (or the old cell)
// of every isolated variable is copied into a temporary register and the fast
// local is cleared with NULL, the register form of LOAD_FAST_AND_CLEAR.
func (c *compiler) codegenPushInlinedComprehensionLocals(loc location, comp *symtable.PySTEntryObject, state *inlinedComprehensionState) *pyerr.Exception {
	// CPython computes this after tweak_inlined_comprehension_scopes has
	// incremented u_in_inlined_comp, so it is false on the call made here. The
	// condition is retained because it is CPython's condition.
	inClassBlock := c.u.ste.SteType == symtable.ClassBlock && c.u.inInlinedComp == 0
	outer := c.u.ste
	comp.SteSymbols.Items(func(k string, v int64) bool {
		symbol := v
		scope := symtable.SYMBOL_TO_SCOPE(symbol)
		outsymbol, _ := outer.SteSymbols.Get(k)
		outsc := symtable.SYMBOL_TO_SCOPE(outsymbol)

		if (symbol&symtable.DEF_LOCAL != 0 && symbol&symtable.DEF_NONLOCAL == 0) || inClassBlock {
			// ADDOP_NAME(..., LOAD_FAST_AND_CLEAR, k, varnames): varnames is
			// used regardless of the name's lexical scope. In a cell this copies
			// the cell object itself, exactly as CPython's comment describes.
			fast := c.fastReg(k)
			save := c.u.regs.alloc()
			c.u.seq.emit(loc, bytecode.OpMove, 0, save, fast, 0)
			c.u.seq.emit(loc, bytecode.OpLoadNull, 0, fast, 0, 0)
			if scope == symtable.CELL {
				var cell int32
				if outsc == symtable.FREE {
					cell = c.addFreevar(k)
				} else {
					cell = c.addCellvar(k)
				}
				c.u.seq.emit(loc, bytecode.OpMakeCell, 0, cell, 0, 0) // MAKE_CELL
			}
			state.pushedLocals = append(state.pushedLocals, k)
			state.savedRegs = append(state.savedRegs, save)
		}
		return true
	})
	if len(state.pushedLocals) != 0 {
		// SETUP_FINALLY for the cleanup that restores the borrowed locals. In
		// the register machine the handler table entry itself is the runtime
		// effect; the protected interval starts at the comprehension proper.
		state.cleanup = c.u.seq.newLabel()
		state.bodyStart = c.u.seq.newLabel()
		state.bodyEnd = c.u.seq.newLabel()
		state.excReg = c.u.regs.alloc()
		// Count against CO_MAXBLOCKS: SETUP_FINALLY consumes an except-stack
		// slot even though return, continue and break cannot appear here.
		if ex := c.pushFBlock(loc, fblockInlinedComprehension, state.cleanup, noLabel, nil); ex != nil {
			return ex
		}
		c.u.seq.protect(state.bodyStart, state.bodyEnd, state.cleanup, state.excReg, false)
	}
	return nil
}

// pushInlinedComprehensionState translates push_inlined_comprehension_state.
func (c *compiler) pushInlinedComprehensionState(loc location, comp *symtable.PySTEntryObject, state *inlinedComprehensionState) *pyerr.Exception {
	if ex := c.tweakInlinedComprehensionScopes(loc, comp, state); ex != nil {
		return ex
	}
	return c.codegenPushInlinedComprehensionLocals(loc, comp, state)
}

// restoreInlinedComprehensionLocals translates
// restore_inlined_comprehension_locals. STORE_FAST_MAYBE_NULL is an ordinary
// register move because NULL is a first-class register value in orochi; the
// flag keeps C's pseudo-operation's meaning for the flow analysis that drops
// the checks of loads (the restored local may be unbound).
func (c *compiler) restoreInlinedComprehensionLocals(loc location, state *inlinedComprehensionState) *pyerr.Exception {
	for i := len(state.pushedLocals) - 1; i >= 0; i-- {
		k := state.pushedLocals[i]
		fast := c.fastReg(k)
		c.u.seq.emit(loc, bytecode.OpMove, storeFastMaybeNull, fast, state.savedRegs[i], 0)
	}
	return nil
}

// codegenPopInlinedComprehensionLocals translates
// codegen_pop_inlined_comprehension_locals. POP_BLOCK has no runtime form in
// orochi's handler-table model; the normal path jumps over the cleanup
// exactly as CPython's does.
func (c *compiler) codegenPopInlinedComprehensionLocals(loc location, state *inlinedComprehensionState) *pyerr.Exception {
	if len(state.pushedLocals) == 0 {
		return nil
	}
	c.u.seq.useLabel(state.bodyEnd)
	c.popFBlock(fblockInlinedComprehension, state.cleanup)
	end := c.u.seq.newLabel()
	c.u.seq.emitJumpNoInterrupt(noLocation, end)

	c.u.seq.useLabel(state.cleanup)
	// The incomplete comprehension result need not be discarded explicitly:
	// unlike a value stack, a register frame does not have values beneath the
	// exception that must be popped before control can continue.
	if ex := c.restoreInlinedComprehensionLocals(loc, state); ex != nil {
		return ex
	}
	c.u.seq.emit(noLocation, bytecode.OpReraise, 0, state.excReg, -1, 0)

	c.u.seq.useLabel(end)
	if ex := c.restoreInlinedComprehensionLocals(loc, state); ex != nil {
		return ex
	}
	state.pushedLocals = nil
	state.savedRegs = nil
	return nil
}

// popInlinedComprehensionState translates pop_inlined_comprehension_state.
func (c *compiler) popInlinedComprehensionState(loc location, state *inlinedComprehensionState) *pyerr.Exception {
	if ex := c.codegenPopInlinedComprehensionLocals(loc, state); ex != nil {
		return ex
	}
	return c.revertInlinedComprehensionScopes(loc, state)
}

// iterStackPosition is CPython's IterStackPosition: where the outermost
// iterable of a comprehension is when its generator starts.
//
// orochi: the registers of a frame play the value stack. A generator
// expression's iterator is made by its caller, since orochi's call of a
// generator function runs no code of the generator's frame (CPython's
// RETURN_GENERATOR prefix does), so its iterator is the argument .0.
const (
	iterableInLocal = iota // ITERABLE_IN_LOCAL: the iterable is the argument .0
	iterableOnStack        // ITERABLE_ON_STACK: an inlined comprehension's iterable register
	iteratorOnStack        // ITERATOR_ON_STACK: the iterator register
)

// codegenComprehensionIter translates codegen_comprehension_iter for the
// outermost iterable, which it only evaluates: its iterator is made where
// the comprehension's generator starts.
func (c *compiler) codegenComprehensionIter(g ast.ComprehensionTy, dst int32) *pyerr.Exception {
	return c.visitExpr(g.Iter, dst)
}

func singleComprehensionElement(e ast.ExprTy) ast.ExprTy {
	var elts []ast.ExprTy
	switch x := e.(type) {
	case *ast.List:
		elts = x.Elts
	case *ast.Tuple:
		elts = x.Elts
	default:
		return nil
	}
	if len(elts) != 1 {
		return nil
	}
	if _, starred := elts[0].(*ast.Starred); starred {
		return nil
	}
	return elts[0]
}

// codegenComprehensionOutput is the shared terminal switch of
// codegen_sync_comprehension_generator and
// codegen_async_comprehension_generator.
func (c *compiler) codegenComprehensionOutput(kind int, elt, val ast.ExprTy, container int32) *pyerr.Exception {
	eltLoc := LOC(elt)
	starred, isStarred := elt.(*ast.Starred)
	output := elt
	if isStarred {
		output = starred.Value
	}
	e := c.u.regs.alloc()
	if ex := c.visitExpr(output, e); ex != nil {
		return ex
	}
	switch kind {
	case compGenexp:
		yield := func(v int32) {
			if c.u.ste.SteGenerator && c.u.ste.SteCoroutine {
				c.u.seq.emit(eltLoc, bytecode.OpIntrinsic1, 0, v, v, INTRINSIC_ASYNC_GEN_WRAP)
			}
			c.u.seq.emit(eltLoc, bytecode.OpYield, 0, v, v, -1)
		}
		if isStarred {
			c.u.seq.emit(eltLoc, bytecode.OpGetIter, 0, e, e, 0)
			start, end := c.u.seq.newLabel(), c.u.seq.newLabel()
			item := c.u.regs.alloc()
			c.u.seq.useLabel(start)
			c.u.seq.emitJump(eltLoc, bytecode.OpForIter, end, item, e)
			yield(item)
			c.u.seq.emitJump(noLocation, bytecode.OpJump, start, 0, 0)
			c.u.seq.useLabel(end)
		} else {
			yield(e)
		}
	case compListcomp:
		if isStarred {
			c.u.seq.emit(eltLoc, bytecode.OpListExtend, 0, container, e, 0)
		} else {
			c.u.seq.emit(eltLoc, bytecode.OpListAppend, 0, container, e, 0)
		}
	case compSetcomp:
		if isStarred {
			c.u.seq.emit(eltLoc, bytecode.OpSetUpdate, 0, container, e, 0)
		} else {
			c.u.seq.emit(eltLoc, bytecode.OpSetAdd, 0, container, e, 0)
		}
	case compDictcomp:
		if val == nil {
			c.u.seq.emit(eltLoc, bytecode.OpDictUpdate, 0, container, e, 0)
			break
		}
		v := c.u.regs.alloc()
		if ex := c.visitExpr(val, v); ex != nil {
			return ex
		}
		vl := LOC(val)
		span := location{Lineno: eltLoc.Lineno, EndLineno: vl.EndLineno, ColOffset: eltLoc.ColOffset, EndColOffset: vl.EndColOffset}
		c.u.seq.emit(span, bytecode.OpMapAdd, 0, container, e, v)
	default:
		return c.systemError("unknown comprehension type %d", kind)
	}
	return nil
}

// codegenSyncComprehensionGenerator translates
// codegen_sync_comprehension_generator. iterReg is meaningful only when
// iterPos is not iterableInLocal: it is the register that already holds the
// outermost iterable, or its iterator.
func (c *compiler) codegenSyncComprehensionGenerator(loc location, gens []ast.ComprehensionTy, genIndex, depth int,
	elt, val ast.ExprTy, kind int, iterPos int, iterReg int32, container int32) *pyerr.Exception {
	g := gens[genIndex]
	start, anchor, ifCleanup := c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel()
	haveLoop := true
	iter := iterReg
	var item int32

	if iterPos == iterableInLocal {
		if genIndex == 0 {
			// The outermost iterable is the implicit positional argument .0.
			iter = c.u.regs.alloc()
			c.u.seq.emit(LOC(g.Iter), bytecode.OpGetIter, 0, iter, 0, 0)
		} else {
			if one := singleComprehensionElement(g.Iter); one != nil {
				// CPython's fast path for `for x in [expr]` and `for x in (expr,)`:
				// evaluate the single element and omit the loop entirely.
				item = c.u.regs.alloc()
				if ex := c.visitExpr(one, item); ex != nil {
					return ex
				}
				haveLoop = false
			} else {
				iter = c.u.regs.alloc()
				if ex := c.visitExpr(g.Iter, iter); ex != nil {
					return ex
				}
				c.u.seq.emit(LOC(g.Iter), bytecode.OpGetIter, 0, iter, iter, 0)
			}
		}
	}

	if haveLoop {
		if iterPos == iterableOnStack {
			// The inlined comprehension's outermost iterable is on the stack:
			// its iterator is made here, after the locals are isolated.
			c.u.seq.emit(LOC(g.Iter), bytecode.OpGetIter, 0, iterReg, iterReg, 0)
		}
		depth++
		c.u.seq.useLabel(start)
		item = c.u.regs.alloc()
		c.u.seq.emitJump(LOC(g.Iter), bytecode.OpForIter, anchor, item, iter)
	}
	if ex := c.codegenStoreTarget(g.Target, item); ex != nil {
		return ex
	}
	for _, cond := range g.Ifs {
		if ex := c.codegenJumpIf(cond, ifCleanup, false); ex != nil {
			return ex
		}
	}

	genIndex++
	if genIndex < len(gens) {
		if ex := c.codegenComprehensionGenerator(loc, gens, genIndex, depth, elt, val, kind, iterableInLocal, -1, container); ex != nil {
			return ex
		}
	}
	if genIndex >= len(gens) {
		if ex := c.codegenComprehensionOutput(kind, elt, val, container); ex != nil {
			return ex
		}
	}

	c.u.seq.useLabel(ifCleanup)
	if haveLoop {
		eltLoc := LOC(elt)
		c.u.seq.emitJump(eltLoc, bytecode.OpJump, start, 0, 0)
		c.u.seq.useLabel(anchor)
		// END_FOR and POP_ITER only balance CPython's value stack; abandoning
		// the iterator register has the same effect here.
	}
	return nil
}

// codegenAsyncComprehensionGenerator translates
// codegen_async_comprehension_generator, including its iterable on the stack
// for inlined asynchronous comprehensions.
func (c *compiler) codegenAsyncComprehensionGenerator(loc location, gens []ast.ComprehensionTy, genIndex, depth int,
	elt, val ast.ExprTy, kind int, iterPos int, iterReg int32, container int32) *pyerr.Exception {
	g := gens[genIndex]
	start, except, ifCleanup := c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel()
	iter := iterReg
	if iterPos == iterableInLocal {
		if genIndex == 0 {
			iter = c.u.regs.alloc()
			c.u.seq.emit(LOC(g.Iter), bytecode.OpGetAIter, 0, iter, 0, 0)
		} else {
			iter = c.u.regs.alloc()
			if ex := c.visitExpr(g.Iter, iter); ex != nil {
				return ex
			}
			c.u.seq.emit(LOC(g.Iter), bytecode.OpGetAIter, 0, iter, iter, 0)
		}
	} else if iterPos == iterableOnStack {
		c.u.seq.emit(LOC(g.Iter), bytecode.OpGetAIter, 0, iter, iter, 0)
	}

	c.u.seq.useLabel(start)
	if ex := c.pushFBlock(loc, fblockAsyncComprehensionGenerator, start, noLabel, nil); ex != nil {
		return ex
	}
	anextEnd := c.u.seq.newLabel()
	exc := c.u.regs.alloc()
	// SETUP_FINALLY except. The protected region is re-entered through the
	// backward jump on every iteration, as CPython's range around GET_ANEXT is.
	c.u.seq.protect(start, anextEnd, except, exc, false)
	awaitable := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpGetANext, 0, awaitable, iter, 0)
	if ex := c.emitYieldFromReady(loc, awaitable, awaitable, true); ex != nil {
		return ex
	}
	// POP_BLOCK: a StopAsyncIteration that the target, a condition or the
	// element raises does not end the loop.
	c.u.seq.useLabel(anextEnd)
	if ex := c.codegenStoreTarget(g.Target, awaitable); ex != nil {
		return ex
	}
	for _, cond := range g.Ifs {
		if ex := c.codegenJumpIf(cond, ifCleanup, false); ex != nil {
			return ex
		}
	}

	depth++
	genIndex++
	if genIndex < len(gens) {
		if ex := c.codegenComprehensionGenerator(loc, gens, genIndex, depth, elt, val, kind, iterableInLocal, -1, container); ex != nil {
			return ex
		}
	}
	if genIndex >= len(gens) {
		if ex := c.codegenComprehensionOutput(kind, elt, val, container); ex != nil {
			return ex
		}
	}

	c.u.seq.useLabel(ifCleanup)
	eltLoc := LOC(elt)
	c.u.seq.emitJump(eltLoc, bytecode.OpJump, start, 0, 0)
	c.popFBlock(fblockAsyncComprehensionGenerator, start)
	c.u.seq.useLabel(except)
	c.u.seq.emit(loc, bytecode.OpEndAsyncFor, 0, exc, iter, 0)
	return nil
}

// codegenComprehensionGenerator translates codegen_comprehension_generator.
func (c *compiler) codegenComprehensionGenerator(loc location, gens []ast.ComprehensionTy, genIndex, depth int,
	elt, val ast.ExprTy, kind int, iterPos int, iterReg int32, container int32) *pyerr.Exception {
	if gens[genIndex].IsAsync != 0 {
		return c.codegenAsyncComprehensionGenerator(loc, gens, genIndex, depth, elt, val, kind, iterPos, iterReg, container)
	}
	return c.codegenSyncComprehensionGenerator(loc, gens, genIndex, depth, elt, val, kind, iterPos, iterReg, container)
}

// codegenComprehension translates codegen_comprehension. Inlining is selected
// exclusively by ste_comp_inlined, including asynchronous list, set and dict
// comprehensions.
func (c *compiler) codegenComprehension(owner ast.ExprTy, elt, val ast.ExprTy, gens []ast.ComprehensionTy, kind int, dst int32) *pyerr.Exception {
	if len(gens) == 0 {
		return c.systemError("comprehension without generators")
	}
	entry := symtable.PySymtableLookup(c.st, owner)
	if entry == nil {
		return c.systemError("missing symtable entry for %s", compName(kind))
	}
	isInlined := entry.SteCompInlined
	isAsyncComprehension := entry.SteCoroutine
	loc := LOC(owner)
	outermost := gens[0]

	var inlineState inlinedComprehensionState
	outerIter := int32(-1)
	iterPos := iterableInLocal
	if isInlined {
		outerIter = c.u.regs.alloc()
		if ex := c.codegenComprehensionIter(outermost, outerIter); ex != nil {
			return ex
		}
		if ex := c.pushInlinedComprehensionState(loc, entry, &inlineState); ex != nil {
			return ex
		}
		iterPos = iterableOnStack
	} else {
		if !c.enterScope(compName(kind), COMPILE_SCOPE_COMPREHENSION, owner, loc.Lineno, "", 1, 0, 0) {
			return c.err
		}
		if kind == compGenexp {
			iterPos = iteratorOnStack
			outerIter = 0
		}
	}

	if len(inlineState.pushedLocals) != 0 {
		c.u.seq.useLabel(inlineState.bodyStart)
	}
	container := dst
	if !isInlined {
		container = c.u.regs.alloc()
	}
	if kind != compGenexp {
		switch kind {
		case compListcomp:
			c.u.seq.emit(loc, bytecode.OpBuildList, 0, container, container, 0)
		case compSetcomp:
			c.u.seq.emit(loc, bytecode.OpBuildSet, 0, container, container, 0)
		case compDictcomp:
			c.u.seq.emit(loc, bytecode.OpBuildMap, 0, container, container, 0)
		default:
			if !isInlined {
				c.exitScope()
			}
			return c.systemError("unknown comprehension type %d", kind)
		}
		// CPython's SWAP 2 keeps the iterator underneath the new container on
		// the value stack. The two already live in distinct registers here.
	}

	if ex := c.codegenComprehensionGenerator(loc, gens, 0, 0, elt, val, kind, iterPos, outerIter, container); ex != nil {
		if !isInlined {
			c.exitScope()
		}
		return ex
	}

	if isInlined {
		return c.popInlinedComprehensionState(loc, &inlineState)
	}

	if kind != compGenexp {
		c.u.seq.emit(LOC(owner), bytecode.OpReturn, 0, container, 0, 0)
	}
	if kind == compGenexp {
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
	}
	co, ex := c.optimizeAndAssemble(true)
	c.exitScope()
	if ex != nil {
		return ex
	}

	// codegen_make_closure.
	flags := 0
	closure := int32(-1)
	for _, k := range co.LocalsPlusKinds {
		if k&CO_FAST_FREE != 0 {
			closure = c.u.regs.alloc()
			flags = MAKE_FUNCTION_CLOSURE
			break
		}
	}
	if closure >= 0 {
		if ex := c.closureTupleFor(loc, co, closure); ex != nil {
			return ex
		}
	}
	ci := c.addConst(bytecode.Const{Kind: bytecode.ConstCode, Code: co})
	fn := c.u.regs.alloc()
	if closure >= 0 {
		run := c.u.regs.allocRun(1)
		c.u.seq.emit(loc, bytecode.OpMove, 0, run, closure, 0)
		c.u.seq.emit(loc, bytecode.OpMakeFunction, uint8(flags), fn, int32(ci), run)
	} else {
		c.u.seq.emit(loc, bytecode.OpMakeFunction, 0, fn, int32(ci), -1)
	}

	outer := c.u.regs.alloc()
	if ex := c.codegenComprehensionIter(outermost, outer); ex != nil {
		return ex
	}
	if kind == compGenexp {
		// CPython makes the iterator of a generator expression before
		// RETURN_GENERATOR, in the frame of the call that has not started
		// yet: an error of it is raised at the call, whose location is the
		// whole expression. orochi makes it here, at that location.
		if outermost.IsAsync != 0 {
			c.u.seq.emit(loc, bytecode.OpGetAIter, 0, outer, outer, 0)
		} else {
			c.u.seq.emit(loc, bytecode.OpGetIter, 0, outer, outer, 0)
		}
	}
	c.emitCallRun(loc, dst, fn, outer)
	if isAsyncComprehension && kind != compGenexp {
		c.u.seq.emit(loc, bytecode.OpGetAwaitable, 0, dst, dst, 0)
		if ex := c.emitYieldFromReady(loc, dst, dst, true); ex != nil {
			return ex
		}
	}
	return nil
}
