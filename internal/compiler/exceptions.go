// Translated from CPython 3.14.6 Python/codegen.c: try/except/finally, with,
// async with and async for.
//
// orochi: SETUP_FINALLY/SETUP_CLEANUP/SETUP_WITH and POP_BLOCK have no
// runtime instructions in the register machine. Each is represented directly
// by the Handler interval that the vm searches when an instruction raises.
// Runtime block-stack operations are therefore absent, but PUSH_EXC_INFO,
// POP_EXCEPT, RERAISE and the lasti register have the same meanings as in
// CPython. Explicit registers also remove the COPY/SWAP/POP_TOP stack repair
// in the C shapes.

package compiler

import (
	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/pyerr"
)

// codegenTryFinally is codegen_try_finally. The first handler implements the
// exceptional entry to finally; the nested cleanup handler implements
// SETUP_CLEANUP around that exceptional finalbody.
func (c *compiler) codegenTryFinally(x *ast.Try) *pyerr.Exception {
	loc := LOC(x)
	c.u.seq.emit(loc, bytecode.OpNop, 0, 0, 0, 0)
	bodyStart, bodyEnd, finalHandler := c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel()
	finalStart, finalEnd, cleanup := c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel()
	exit := c.u.seq.newLabel()
	exc, cleanupExc := c.u.regs.alloc(), c.u.regs.allocRun(2)

	c.u.seq.useLabel(bodyStart)
	c.u.seq.protect(bodyStart, bodyEnd, finalHandler, exc, false)
	c.pushFBlock(loc, fblockFinallyTry, bodyStart, finalHandler, x.Finalbody)
	if len(x.Handlers) != 0 {
		inner := &ast.Try{Loc: x.Loc, Body: x.Body, Handlers: x.Handlers, Orelse: x.Orelse}
		if ex := c.codegenTry(inner); ex != nil {
			return ex
		}
	} else {
		if ex := c.codegenBody(x.Body); ex != nil {
			return ex
		}
		if ex := c.codegenBody(x.Orelse); ex != nil {
			return ex
		}
	}
	c.popFBlock(fblockFinallyTry, bodyStart)
	c.u.seq.useLabel(bodyEnd)
	if ex := c.codegenBody(x.Finalbody); ex != nil {
		return ex
	}
	c.u.seq.emitJump(noLocation, bytecode.OpJump, exit, 0, 0)

	// Exceptional entry: preserve the previously handled exception, run the
	// finalbody, then reraise the original exception.
	c.u.seq.useLabel(finalHandler)
	save := c.u.regs.alloc()
	c.u.seq.emit(noLocation, bytecode.OpPushExcInfo, 0, save, exc, 0)
	c.u.seq.useLabel(finalStart)
	c.u.seq.protect(finalStart, finalEnd, cleanup, cleanupExc, true)
	fb := fblockinfo{typ: fblockFinallyEnd, block: finalHandler, loc: noLocation, datum: nil, saveReg: save}
	c.u.fblocks = append(c.u.fblocks, fb)
	if ex := c.codegenBody(x.Finalbody); ex != nil {
		return ex
	}
	c.u.fblocks = c.u.fblocks[:len(c.u.fblocks)-1]
	c.u.seq.useLabel(finalEnd)
	c.u.seq.emit(noLocation, bytecode.OpReraise, 0, exc, -1, 0)

	// An exception inside the exceptional finalbody restores the previous
	// handled exception and propagates the new one with its raising instruction.
	c.u.seq.useLabel(cleanup)
	c.u.seq.emit(noLocation, bytecode.OpPopExcept, 0, save, 0, 0)
	c.u.seq.emit(noLocation, bytecode.OpReraise, 0, cleanupExc, cleanupExc+1, 0)
	c.u.seq.useLabel(exit)
	return nil
}

// codegenTry is codegen_try_except. The outer cleanup range corresponds to
// SETUP_CLEANUP after exception entry. Named handlers get a second cleanup
// range so that `name = None; del name` happens on exceptional exits too.
func (c *compiler) codegenTry(x *ast.Try) *pyerr.Exception {
	if len(x.Finalbody) != 0 {
		return c.codegenTryFinally(x)
	}
	loc := LOC(x)
	c.u.seq.emit(loc, bytecode.OpNop, 0, 0, 0, 0)
	bodyStart, bodyEnd, handler := c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel()
	outerStart, outerEnd, outerCleanup := c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel()
	end := c.u.seq.newLabel()
	exc, outerExc := c.u.regs.alloc(), c.u.regs.allocRun(2)

	c.u.seq.useLabel(bodyStart)
	c.u.seq.protect(bodyStart, bodyEnd, handler, exc, false)
	c.pushFBlock(loc, fblockTryExcept, bodyStart, noLabel, nil)
	if ex := c.codegenBody(x.Body); ex != nil {
		return ex
	}
	c.popFBlock(fblockTryExcept, bodyStart)
	c.u.seq.useLabel(bodyEnd)
	if ex := c.codegenBody(x.Orelse); ex != nil {
		return ex
	}
	c.u.seq.emitJump(noLocation, bytecode.OpJump, end, 0, 0)

	c.u.seq.useLabel(handler)
	save := c.u.regs.alloc()
	c.u.seq.useLabel(outerStart)
	c.u.seq.protect(outerStart, outerEnd, outerCleanup, outerExc, true)
	c.u.seq.emit(noLocation, bytecode.OpPushExcInfo, 0, save, exc, 0)
	c.u.fblocks = append(c.u.fblocks, fblockinfo{typ: fblockExceptionHandler, block: noLabel, loc: loc})

	for i, h0 := range x.Handlers {
		h := h0.(*ast.ExceptHandler)
		if h.Type == nil && i != len(x.Handlers)-1 {
			return c.error(LOC(h), "default 'except:' must be last")
		}
		c.u.seq.emit(LOC(h), bytecode.OpNop, 0, 0, 0, 0)
		next := c.u.seq.newLabel()
		if h.Type != nil {
			t := c.u.regs.alloc()
			if ex := c.visitExpr(h.Type, t); ex != nil {
				return ex
			}
			m := c.u.regs.alloc()
			c.u.seq.emit(LOC(h), bytecode.OpCheckExcMatch, 0, m, exc, t)
			c.u.seq.emitJump(LOC(h), bytecode.OpJumpIfFalse, next, m, 0)
		}
		name := string(h.Name)
		if name != "" {
			c.storeName(LOC(h), name, exc)
		}

		var innerStart, innerEnd, innerCleanup label
		var innerExc int32 = -1
		if name != "" {
			innerStart, innerEnd, innerCleanup = c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel()
			innerExc = c.u.regs.allocRun(2)
			c.u.seq.useLabel(innerStart)
			c.u.seq.protect(innerStart, innerEnd, innerCleanup, innerExc, true)
		}
		c.u.fblocks = append(c.u.fblocks, fblockinfo{typ: fblockHandlerCleanup, block: noLabel, loc: LOC(h), datum: name, saveReg: save})
		if ex := c.codegenBody(h.Body); ex != nil {
			return ex
		}
		c.u.fblocks = c.u.fblocks[:len(c.u.fblocks)-1]
		if name != "" {
			c.u.seq.useLabel(innerEnd)
		}
		// Normal completion of the handler restores the previously handled
		// exception and clears the `as` target.
		c.u.seq.emit(noLocation, bytecode.OpPopExcept, 0, save, 0, 0)
		if name != "" {
			r := c.u.regs.alloc()
			c.emitLoadNone(noLocation, r)
			c.storeName(noLocation, name, r)
			c.deleteName(noLocation, name)
		}
		c.u.seq.emitJump(noLocation, bytecode.OpJump, end, 0, 0)
		if name != "" {
			// An exception in a named handler clears the name and reraises. That
			// reraise is intentionally inside the outer cleanup range, restoring
			// the previous handled exception before propagation.
			c.u.seq.useLabel(innerCleanup)
			r := c.u.regs.alloc()
			c.emitLoadNone(noLocation, r)
			c.storeName(noLocation, name, r)
			c.deleteName(noLocation, name)
			c.u.seq.emit(noLocation, bytecode.OpReraise, 0, innerExc, innerExc+1, 0)
		}
		c.u.seq.useLabel(next)
	}
	c.u.fblocks = c.u.fblocks[:len(c.u.fblocks)-1]
	c.u.seq.useLabel(outerEnd)
	// No exception type matched: propagate the original exception outside this try.
	c.u.seq.emit(noLocation, bytecode.OpReraise, 0, exc, -1, 0)

	c.u.seq.useLabel(outerCleanup)
	c.u.seq.emit(noLocation, bytecode.OpPopExcept, 0, save, 0, 0)
	c.u.seq.emit(noLocation, bytecode.OpReraise, 0, outerExc, outerExc+1, 0)
	c.u.seq.useLabel(end)
	return nil
}

func (c *compiler) codegenTryStar(x *ast.TryStar) *pyerr.Exception {
	// Translate the exception-group control flow in its register form. The list
	// of exceptions to reraise is kept in result; current is the unmatched rest.
	if len(x.Finalbody) != 0 {
		// try* finally has the same outer finally shape as try/finally.
		tx := &ast.Try{Loc: x.Loc, Body: x.Body, Handlers: x.Handlers, Orelse: x.Orelse, Finalbody: x.Finalbody}
		return c.codegenTryFinally(tx)
	}
	loc := LOC(x)
	c.u.seq.emit(loc, bytecode.OpNop, 0, 0, 0, 0)
	bodyStart, bodyEnd, handler := c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel()
	outerStart, outerEnd, outerCleanup := c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel()
	end, reraiseStar := c.u.seq.newLabel(), c.u.seq.newLabel()
	exc, outerExc := c.u.regs.alloc(), c.u.regs.allocRun(2)

	c.u.seq.useLabel(bodyStart)
	c.u.seq.protect(bodyStart, bodyEnd, handler, exc, false)
	c.pushFBlock(loc, fblockTryExcept, bodyStart, noLabel, nil)
	if ex := c.codegenBody(x.Body); ex != nil {
		return ex
	}
	c.popFBlock(fblockTryExcept, bodyStart)
	c.u.seq.useLabel(bodyEnd)
	if ex := c.codegenBody(x.Orelse); ex != nil {
		return ex
	}
	c.u.seq.emitJump(noLocation, bytecode.OpJump, end, 0, 0)

	c.u.seq.useLabel(handler)
	save := c.u.regs.alloc()
	c.u.seq.useLabel(outerStart)
	c.u.seq.protect(outerStart, outerEnd, outerCleanup, outerExc, true)
	c.u.seq.emit(noLocation, bytecode.OpPushExcInfo, 0, save, exc, 0)
	result := c.u.regs.alloc()
	c.u.seq.emit(noLocation, bytecode.OpBuildList, 0, result, result, 0)
	current := exc
	c.u.fblocks = append(c.u.fblocks, fblockinfo{typ: fblockExceptionGroupHandler, block: noLabel, loc: loc, datum: "except handler"})
	for _, h0 := range x.Handlers {
		h := h0.(*ast.ExceptHandler)
		next, noMatch := c.u.seq.newLabel(), c.u.seq.newLabel()
		c.u.seq.emit(LOC(h), bytecode.OpNop, 0, 0, 0, 0)
		if h.Type != nil {
			t := c.u.regs.alloc()
			if ex := c.visitExpr(h.Type, t); ex != nil {
				return ex
			}
			pair := c.u.regs.allocRun(2)
			c.u.seq.emit(LOC(h), bytecode.OpCheckEgMatch, 0, pair, current, t)
			c.u.seq.emitJump(LOC(h), bytecode.OpJumpIfNone, noMatch, pair, 0)
			current = pair + 1 // rest
			matched := pair
			name := string(h.Name)
			if name != "" {
				c.storeName(LOC(h), name, matched)
			}
			c.u.fblocks = append(c.u.fblocks, fblockinfo{typ: fblockHandlerCleanup, block: noLabel, loc: LOC(h), datum: name, saveReg: save})
			if ex := c.codegenBody(h.Body); ex != nil {
				return ex
			}
			c.u.fblocks = c.u.fblocks[:len(c.u.fblocks)-1]
			if name != "" {
				r := c.u.regs.alloc()
				c.emitLoadNone(noLocation, r)
				c.storeName(noLocation, name, r)
				c.deleteName(noLocation, name)
			}
			c.u.seq.emitJump(noLocation, bytecode.OpJump, next, 0, 0)
		}
		c.u.seq.useLabel(noMatch)
		c.u.seq.useLabel(next)
	}
	c.u.fblocks = c.u.fblocks[:len(c.u.fblocks)-1]
	// Append the unhandled rest and ask INTRINSIC_PREP_RERAISE_STAR whether
	// anything must propagate. OpIntrinsic2 reads B and B+1.
	pair := c.u.regs.allocRun(2)
	c.u.seq.emit(noLocation, bytecode.OpMove, 0, pair, result, 0)
	c.u.seq.emit(noLocation, bytecode.OpMove, 0, pair+1, current, 0)
	combined := c.u.regs.alloc()
	c.u.seq.emit(noLocation, bytecode.OpIntrinsic2, 0, combined, pair, INTRINSIC_PREP_RERAISE_STAR)
	c.u.seq.useLabel(outerEnd)
	c.u.seq.emitJump(noLocation, bytecode.OpJumpIfNone, end, combined, 0)
	c.u.seq.useLabel(reraiseStar)
	c.u.seq.emit(noLocation, bytecode.OpPopExcept, 0, save, 0, 0)
	c.u.seq.emit(noLocation, bytecode.OpReraise, 0, combined, -1, 0)
	c.u.seq.useLabel(outerCleanup)
	c.u.seq.emit(noLocation, bytecode.OpPopExcept, 0, save, 0, 0)
	c.u.seq.emit(noLocation, bytecode.OpReraise, 0, outerExc, outerExc+1, 0)
	c.u.seq.useLabel(end)
	return nil
}

// codegenWithItems is codegen_with_inner/codegen_async_with_inner. Nested
// items recurse so their fblocks nest in source order.
func (c *compiler) codegenWithItems(items []ast.WithitemTy, body []ast.StmtTy, async bool) *pyerr.Exception {
	if len(items) == 0 {
		return c.codegenBody(body)
	}
	item := items[0]
	loc := LOC(item.ContextExpr)
	mgr := c.u.regs.alloc()
	if ex := c.visitExpr(item.ContextExpr, mgr); ex != nil {
		return ex
	}
	exitbase := c.u.regs.allocRun(5)
	enterbase := c.u.regs.allocRun(2)
	if async {
		c.u.seq.emit(loc, bytecode.OpLoadSpecial, 0, exitbase, mgr, 3)
		c.u.seq.emit(loc, bytecode.OpLoadSpecial, 0, enterbase, mgr, 2)
	} else {
		c.u.seq.emit(loc, bytecode.OpLoadSpecial, 0, exitbase, mgr, 1)
		c.u.seq.emit(loc, bytecode.OpLoadSpecial, 0, enterbase, mgr, 0)
	}
	entered := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpCall, 0, entered, enterbase, 0)
	if async {
		c.u.seq.emit(loc, bytecode.OpGetAwaitable, 0, entered, entered, 1)
		if ex := c.emitYieldFromReady(loc, entered, entered, true); ex != nil {
			return ex
		}
	}

	start, endp, final := c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel()
	exitStart, exitEnd, cleanup := c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel()
	done := c.u.seq.newLabel()
	exc, cleanupExc := c.u.regs.allocRun(2), c.u.regs.allocRun(2)
	c.u.seq.useLabel(start)
	c.u.seq.protect(start, endp, final, exc, true)
	typ := fblockWith
	if async {
		typ = fblockAsyncWith
	}
	c.u.fblocks = append(c.u.fblocks, fblockinfo{typ: typ, block: start, loc: loc, exit: final, exitReg: exitbase})
	if item.OptionalVars != nil {
		if ex := c.codegenStoreTarget(item.OptionalVars, entered); ex != nil {
			return ex
		}
	}
	if ex := c.codegenWithItems(items[1:], body, async); ex != nil {
		return ex
	}
	c.u.fblocks = c.u.fblocks[:len(c.u.fblocks)-1]
	c.u.seq.useLabel(endp)
	// Successful outcome: __exit__(None, None, None), awaiting it for async with.
	exitres := c.u.regs.alloc()
	if ex := c.emitExitWithNones(loc, exitbase, async, exitres); ex != nil {
		return ex
	}
	c.u.seq.emitJump(noLocation, bytecode.OpJump, done, 0, 0)

	// Exceptional outcome: preserve the old handled exception, call __exit__
	// with the active exception and suppress only when its result is true.
	c.u.seq.useLabel(final)
	save := c.u.regs.alloc()
	c.u.seq.emit(noLocation, bytecode.OpPushExcInfo, 0, save, exc, 0)
	res := c.u.regs.alloc()
	c.u.seq.useLabel(exitStart)
	c.u.seq.protect(exitStart, exitEnd, cleanup, cleanupExc, true)
	c.u.seq.emit(noLocation, bytecode.OpWithExceptStart, 0, res, exitbase, exc)
	if async {
		c.u.seq.emit(noLocation, bytecode.OpGetAwaitable, 0, res, res, 2)
		if ex := c.emitYieldFromReady(noLocation, res, res, true); ex != nil {
			return ex
		}
	}
	c.u.seq.useLabel(exitEnd)
	boolres := c.u.regs.alloc()
	c.u.seq.emit(noLocation, bytecode.OpToBool, 0, boolres, res, 0)
	suppress := c.u.seq.newLabel()
	c.u.seq.emitJump(noLocation, bytecode.OpJumpIfTrue, suppress, boolres, 0)
	c.u.seq.emit(noLocation, bytecode.OpReraise, 0, exc, exc+1, 0)
	c.u.seq.useLabel(suppress)
	c.u.seq.emit(noLocation, bytecode.OpPopExcept, 0, save, 0, 0)
	c.u.seq.emitJump(noLocation, bytecode.OpJump, done, 0, 0)
	c.u.seq.useLabel(cleanup)
	c.u.seq.emit(noLocation, bytecode.OpPopExcept, 0, save, 0, 0)
	c.u.seq.emit(noLocation, bytecode.OpReraise, 0, cleanupExc, cleanupExc+1, 0)
	c.u.seq.useLabel(done)
	return nil
}

func (c *compiler) codegenWith(x *ast.With) *pyerr.Exception {
	return c.codegenWithItems(x.Items, x.Body, false)
}
func (c *compiler) codegenAsyncWith(x *ast.AsyncWith) *pyerr.Exception {
	return c.codegenWithItems(x.Items, x.Body, true)
}

// codegenAsyncFor is codegen_async_for. The handler around GET_ANEXT and its
// await corresponds to the SETUP_FINALLY whose handler is END_ASYNC_FOR.
func (c *compiler) codegenAsyncFor(x *ast.AsyncFor) *pyerr.Exception {
	loc := LOC(x)
	iter := c.u.regs.alloc()
	if ex := c.visitExpr(x.Iter, iter); ex != nil {
		return ex
	}
	c.u.seq.emit(loc, bytecode.OpGetAIter, 0, iter, iter, 0)
	start, end, except := c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel()
	anextStart, anextEnd := c.u.seq.newLabel(), c.u.seq.newLabel()
	exc := c.u.regs.alloc()
	c.u.seq.useLabel(start)
	c.pushFBlock(loc, fblockForLoop, start, end, nil)
	c.u.seq.useLabel(anextStart)
	c.u.seq.protect(anextStart, anextEnd, except, exc, false)
	awaitable := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpGetANext, 0, awaitable, iter, 0)
	if ex := c.emitYieldFromReady(loc, awaitable, awaitable, true); ex != nil {
		return ex
	}
	c.u.seq.useLabel(anextEnd)
	if ex := c.codegenStoreTarget(x.Target, awaitable); ex != nil {
		return ex
	}
	if ex := c.codegenBody(x.Body); ex != nil {
		return ex
	}
	c.u.seq.emitJump(noLocation, bytecode.OpJump, start, 0, 0)
	c.popFBlock(fblockForLoop, start)
	c.u.seq.useLabel(except)
	eloc := LOC(x.Iter)
	c.u.seq.emit(eloc, bytecode.OpEndAsyncFor, 0, exc, iter, 0)
	if ex := c.codegenBody(x.Orelse); ex != nil {
		return ex
	}
	c.u.seq.useLabel(end)
	return nil
}
