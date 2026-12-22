// Translated from CPython 3.15.3 Python/codegen.c: try/except/finally, with,
// async with and async for.
//
// orochi: SETUP_FINALLY/SETUP_CLEANUP/SETUP_WITH and POP_BLOCK have no
// runtime instructions in the register machine. Each is represented directly
// by the Handler interval that the vm searches when an instruction raises.
// Runtime block-stack operations are therefore absent, but PUSH_EXC_INFO,
// POP_EXCEPT, RERAISE and the lasti register have the same meanings as in
// CPython. With explicit registers the COPY/SWAP/POP_TOP stack repair in the C
// shapes does nothing (stackOps).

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
	bodyRange := c.u.seq.protect(bodyStart, bodyEnd, finalHandler, exc, false)
	if ex := c.pushFBlock(loc, fblockFinallyTry, bodyStart, finalHandler, x.Finalbody, bodyRange); ex != nil {
		return ex
	}
	if len(x.Handlers) != 0 {
		inner := &ast.Try{Loc: x.Loc, Body: x.Body, Handlers: x.Handlers, Orelse: x.Orelse}
		if ex := c.codegenTry(inner); ex != nil {
			return ex
		}
	} else {
		if ex := c.codegenStmtSeq(x.Body); ex != nil {
			return ex
		}
		if ex := c.codegenStmtSeq(x.Orelse); ex != nil {
			return ex
		}
	}
	c.u.seq.useLabel(bodyEnd)
	c.emitNop(noLocation) // POP_BLOCK
	c.popFBlock(fblockFinallyTry, bodyStart)
	if ex := c.codegenStmtSeq(x.Finalbody); ex != nil {
		return ex
	}
	c.u.seq.emitJumpNoInterrupt(noLocation, exit)

	// Exceptional entry: preserve the previously handled exception, run the
	// finalbody, then reraise the original exception.
	c.u.seq.useLabel(finalHandler)
	save := c.u.regs.alloc()
	c.u.seq.emit(noLocation, bytecode.OpPushExcInfo, 0, save, exc, 0)
	c.u.seq.useLabel(finalStart)
	finalRange := c.u.seq.protect(finalStart, finalEnd, cleanup, cleanupExc, true)
	if ex := c.pushFBlock(noLocation, fblockFinallyEnd, finalHandler, noLabel, nil, finalRange); ex != nil {
		return ex
	}
	c.currentFBlock().saveReg = save
	if ex := c.codegenStmtSeq(x.Finalbody); ex != nil {
		return ex
	}
	c.popFBlock(fblockFinallyEnd, finalHandler)
	// RERAISE 0 is in the cleanup range, so POP_EXCEPT_AND_RERAISE restores
	// the handled exception before the exception propagates.
	c.u.seq.emit(noLocation, bytecode.OpReraise, 0, exc, -1, 0)
	c.u.seq.useLabel(finalEnd)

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
	bodyRange := c.u.seq.protect(bodyStart, bodyEnd, handler, exc, false)
	if ex := c.pushFBlock(loc, fblockTryExcept, bodyStart, noLabel, nil, bodyRange); ex != nil {
		return ex
	}
	if ex := c.codegenStmtSeq(x.Body); ex != nil {
		return ex
	}
	c.popFBlock(fblockTryExcept, bodyStart)
	c.u.seq.useLabel(bodyEnd)
	c.emitNop(noLocation) // POP_BLOCK
	if ex := c.codegenStmtSeq(x.Orelse); ex != nil {
		return ex
	}
	c.u.seq.emitJumpNoInterrupt(noLocation, end)

	c.u.seq.useLabel(handler)
	save := c.u.regs.alloc()
	c.u.seq.useLabel(outerStart)
	outerRange := c.u.seq.protect(outerStart, outerEnd, outerCleanup, outerExc, true)
	c.u.seq.emit(noLocation, bytecode.OpPushExcInfo, 0, save, exc, 0)
	if ex := c.pushFBlock(loc, fblockExceptionHandler, noLabel, noLabel, nil); ex != nil {
		return ex
	}

	for i, h0 := range x.Handlers {
		h := h0.(*ast.ExceptHandler)
		if h.Type == nil && i != len(x.Handlers)-1 {
			return c.error(LOC(h), "default 'except:' must be last")
		}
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
		} else if h.Type == nil {
			c.emitNop(LOC(h)) // POP_TOP: exc_value
		} else {
			// The jump before it has the line, too.
			c.stackOps(LOC(h), 1) // POP_TOP: exc_value
		}

		var innerStart, innerEnd, innerCleanup label
		var innerExc int32 = -1
		ranges := []int{outerRange}
		if name != "" {
			innerStart, innerEnd, innerCleanup = c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel()
			innerExc = c.u.regs.allocRun(2)
			c.u.seq.useLabel(innerStart)
			ranges = []int{c.u.seq.protect(innerStart, innerEnd, innerCleanup, innerExc, true), outerRange}
		}
		if ex := c.pushFBlock(LOC(h), fblockHandlerCleanup, noLabel, noLabel, name, ranges...); ex != nil {
			return ex
		}
		c.currentFBlock().saveReg = save
		if ex := c.codegenStmtSeq(h.Body); ex != nil {
			return ex
		}
		c.u.fblocks = c.u.fblocks[:len(c.u.fblocks)-1]
		if name != "" {
			c.u.seq.useLabel(innerEnd)
			c.emitNop(noLocation) // POP_BLOCK
		}
		// Normal completion of the handler leaves the cleanup range (POP_BLOCK),
		// restores the previously handled exception and clears the `as`
		// target.
		popped, done := c.u.seq.newLabel(), c.u.seq.newLabel()
		c.u.seq.useLabel(popped)
		c.u.seq.popBlock(outerRange, popped, done)
		c.emitNop(noLocation) // POP_BLOCK
		c.u.seq.emit(noLocation, bytecode.OpPopExcept, 0, save, 0, 0)
		if name != "" {
			r := c.u.regs.alloc()
			c.emitLoadNone(noLocation, r)
			c.storeName(noLocation, name, r)
			c.deleteName(noLocation, name)
		}
		c.u.seq.emitJumpNoInterrupt(noLocation, end)
		c.u.seq.useLabel(done)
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
	// No exception type matched: RERAISE 0, in the cleanup range, whose
	// handler restores the handled exception before the exception propagates.
	c.u.seq.emit(noLocation, bytecode.OpReraise, 0, exc, -1, 0)
	c.u.seq.useLabel(outerEnd)

	c.u.seq.useLabel(outerCleanup)
	c.u.seq.emit(noLocation, bytecode.OpPopExcept, 0, save, 0, 0)
	c.u.seq.emit(noLocation, bytecode.OpReraise, 0, outerExc, outerExc+1, 0)
	c.u.seq.useLabel(end)
	return nil
}

// codegenTryStar is codegen_try_star.
func (c *compiler) codegenTryStar(x *ast.TryStar) *pyerr.Exception {
	if len(x.Finalbody) != 0 {
		return c.codegenTryStarFinally(x)
	}
	return c.codegenTryStarExcept(x)
}

// codegenTryStarFinally is codegen_try_star_finally, in the register form
// of codegenTryFinally: the handler of the body's range is the exceptional
// entry to the finally block (SETUP_FINALLY end), and a nested cleanup range
// covers that finally block (SETUP_CLEANUP cleanup).
func (c *compiler) codegenTryStarFinally(x *ast.TryStar) *pyerr.Exception {
	loc := LOC(x)

	body, bodyEnd, end := c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel()
	exit, cleanup := c.u.seq.newLabel(), c.u.seq.newLabel()
	exc := c.u.regs.alloc()
	/* `try` block */
	c.u.seq.emit(loc, bytecode.OpNop, 0, 0, 0, 0) // SETUP_FINALLY end

	c.u.seq.useLabel(body)
	bodyRange := c.u.seq.protect(body, bodyEnd, end, exc, false)
	if ex := c.pushFBlock(loc, fblockFinallyTry, body, end, x.Finalbody, bodyRange); ex != nil {
		return ex
	}

	if len(x.Handlers) != 0 {
		if ex := c.codegenTryStarExcept(x); ex != nil {
			return ex
		}
	} else {
		if ex := c.codegenStmtSeq(x.Body); ex != nil {
			return ex
		}
	}
	c.u.seq.useLabel(bodyEnd)
	c.emitNop(noLocation) // POP_BLOCK
	c.popFBlock(fblockFinallyTry, body)
	if ex := c.codegenStmtSeq(x.Finalbody); ex != nil {
		return ex
	}

	c.u.seq.emitJumpNoInterrupt(noLocation, exit)

	/* `finally` block */
	c.u.seq.useLabel(end)

	// SETUP_CLEANUP cleanup; PUSH_EXC_INFO
	finalStart, finalEnd := c.u.seq.newLabel(), c.u.seq.newLabel()
	cleanupExc := c.u.regs.allocRun(2)
	save := c.u.regs.alloc()
	c.u.seq.useLabel(finalStart)
	finalRange := c.u.seq.protect(finalStart, finalEnd, cleanup, cleanupExc, true)
	c.u.seq.emit(noLocation, bytecode.OpPushExcInfo, 0, save, exc, 0)
	if ex := c.pushFBlock(noLocation, fblockFinallyEnd, end, noLabel, nil, finalRange); ex != nil {
		return ex
	}
	c.currentFBlock().saveReg = save

	if ex := c.codegenStmtSeq(x.Finalbody); ex != nil {
		return ex
	}

	c.popFBlock(fblockFinallyEnd, end)
	c.u.seq.emit(noLocation, bytecode.OpReraise, 0, exc, -1, 0) // RERAISE 0
	c.u.seq.useLabel(finalEnd)

	c.u.seq.useLabel(cleanup)
	// POP_EXCEPT_AND_RERAISE
	c.u.seq.emit(noLocation, bytecode.OpPopExcept, 0, save, 0, 0)
	c.u.seq.emit(noLocation, bytecode.OpReraise, 0, cleanupExc, cleanupExc+1, 0)

	c.u.seq.useLabel(exit)
	return nil
}

// codegenTryStarExcept is codegen_try_star_except. The registers stand for
// the value stack of the C comments: orig is the exception group the body
// raised, res the list of the exceptions raised and reraised in the except*
// blocks, rest the part of orig that no block has matched yet.
func (c *compiler) codegenTryStarExcept(x *ast.TryStar) *pyerr.Exception {
	loc := LOC(x)

	body, bodyEnd, except := c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel()
	orelse, end, cleanup := c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel()
	reraise_star := c.u.seq.newLabel()
	orig := c.u.regs.alloc()

	c.u.seq.emit(loc, bytecode.OpNop, 0, 0, 0, 0) // SETUP_FINALLY except

	c.u.seq.useLabel(body)
	bodyRange := c.u.seq.protect(body, bodyEnd, except, orig, false)
	if ex := c.pushFBlock(loc, fblockTryExcept, body, noLabel, nil, bodyRange); ex != nil {
		return ex
	}
	if ex := c.codegenStmtSeq(x.Body); ex != nil {
		return ex
	}
	c.popFBlock(fblockTryExcept, body)
	c.u.seq.useLabel(bodyEnd)
	c.emitNop(noLocation) // POP_BLOCK
	c.u.seq.emitJumpNoInterrupt(noLocation, orelse)
	n := len(x.Handlers)

	c.u.seq.useLabel(except)

	// SETUP_CLEANUP cleanup; PUSH_EXC_INFO
	cleanupStart, cleanupEnd := c.u.seq.newLabel(), c.u.seq.newLabel()
	cleanupExc := c.u.regs.allocRun(2)
	save := c.u.regs.alloc()
	c.u.seq.useLabel(cleanupStart)
	cleanupRange := c.u.seq.protect(cleanupStart, cleanupEnd, cleanup, cleanupExc, true)
	c.u.seq.emit(noLocation, bytecode.OpPushExcInfo, 0, save, orig, 0)

	/* Runtime will push a block here, so we need to account for that */
	if ex := c.pushFBlock(loc, fblockExceptionGroupHandler, noLabel, noLabel, "except handler"); ex != nil {
		return ex
	}

	res, rest := c.u.regs.alloc(), c.u.regs.alloc()
	for i, h0 := range x.Handlers {
		handler := h0.(*ast.ExceptHandler)
		loc := LOC(handler)
		next_except := c.u.seq.newLabel()
		except = next_except
		except_with_error := c.u.seq.newLabel()
		no_match := c.u.seq.newLabel()
		if i == 0 {
			/* create empty list for exceptions raised/reraise in the except* blocks */
			/*
			   [orig]       BUILD_LIST
			*/
			/* Create a copy of the original EG */
			/*
			   [orig, []]   COPY 2
			   [orig, [], exc]
			*/
			c.u.seq.emit(loc, bytecode.OpBuildList, 0, res, res, 0)
			c.u.seq.emit(loc, bytecode.OpMove, 0, rest, orig, 0)
		}
		if handler.Type == nil {
			// The parser makes no such handler, but a tree can have one. C
			// generates it, and calculate_stackdepth (Python/flowgraph.c)
			// then finds that nothing is there for the POP_TOP or the name.
			return pyerr.New("ValueError", "Invalid CFG, stack underflow at line -1")
		}
		t := c.u.regs.alloc()
		if ex := c.visitExpr(handler.Type, t); ex != nil {
			return ex
		}
		match := c.u.regs.allocRun(2)
		// CHECK_EG_MATCH: [orig, res, rest/exc, match?]
		c.u.seq.emit(loc, bytecode.OpCheckEgMatch, 0, match, rest, t)
		c.u.seq.emit(loc, bytecode.OpMove, 0, rest, match+1, 0)
		c.u.seq.emitJump(loc, bytecode.OpJumpIfNone, no_match, match, 0)

		cleanup_body, cleanup_bodyEnd := c.u.seq.newLabel(), c.u.seq.newLabel()
		cleanup_end := c.u.seq.newLabel()

		name := string(handler.Name)
		if name != "" {
			c.storeName(loc, name, match)
		} else {
			c.stackOps(loc, 1) // POP_TOP: match
		}

		/*
		  try:
		      # body
		  except type as name:
		      try:
		          # body
		      finally:
		          name = None # in case body contains "del name"
		          del name
		*/
		/* second try: */
		innerExc := c.u.regs.allocRun(2)
		c.u.seq.emit(loc, bytecode.OpNop, 0, 0, 0, 0) // SETUP_CLEANUP cleanup_end

		c.u.seq.useLabel(cleanup_body)
		// The block's POP_BLOCKs: C pops the dispatch's block too only for a
		// named handler. Unwinding stops with an error here in any case.
		ranges := []int{c.u.seq.protect(cleanup_body, cleanup_bodyEnd, cleanup_end, innerExc, true)}
		if name != "" {
			ranges = append(ranges, cleanupRange)
		}
		if ex := c.pushFBlock(loc, fblockHandlerCleanup, cleanup_body, noLabel, name, ranges...); ex != nil {
			return ex
		}
		c.currentFBlock().saveReg = save

		/* second # body */
		if ex := c.codegenStmtSeq(handler.Body); ex != nil {
			return ex
		}
		c.popFBlock(fblockHandlerCleanup, cleanup_body)
		/* name = None; del name; # artificial */
		c.u.seq.useLabel(cleanup_bodyEnd)
		c.emitNop(noLocation) // POP_BLOCK
		if name != "" {
			r := c.u.regs.alloc()
			c.emitLoadNone(noLocation, r)
			c.storeName(noLocation, name, r)
			c.deleteName(noLocation, name)
		}
		c.u.seq.emitJumpNoInterrupt(noLocation, except)

		/* except: */
		c.u.seq.useLabel(cleanup_end)

		/* name = None; del name; # artificial */
		if name != "" {
			r := c.u.regs.alloc()
			c.emitLoadNone(noLocation, r)
			c.storeName(noLocation, name, r)
			c.deleteName(noLocation, name)
		}

		/* add exception raised to the res list */
		c.u.seq.emit(noLocation, bytecode.OpListAppend, 0, res, innerExc, 0) // LIST_APPEND 3: exc
		c.stackOps(noLocation, 1)                                            // POP_TOP: lasti
		c.u.seq.emitJumpNoInterrupt(noLocation, except_with_error)

		c.u.seq.useLabel(except)
		c.u.seq.emit(noLocation, bytecode.OpNop, 0, 0, 0, 0) // to hold a propagated location info
		c.u.seq.emitJumpNoInterrupt(noLocation, except_with_error)

		c.u.seq.useLabel(no_match)
		c.stackOps(loc, 1) // POP_TOP: match (None)

		c.u.seq.useLabel(except_with_error)

		if i == n-1 {
			/* Add exc to the list (if not None it's the unhandled part of the EG) */
			c.u.seq.emit(noLocation, bytecode.OpListAppend, 0, res, rest, 0) // LIST_APPEND 1
			c.u.seq.emitJumpNoInterrupt(noLocation, reraise_star)
		}
	}
	/* artificial */
	c.popFBlock(fblockExceptionGroupHandler, noLabel)
	reraise := c.u.seq.newLabel()

	c.u.seq.useLabel(reraise_star)
	args := c.u.regs.allocRun(2)
	c.u.seq.emit(noLocation, bytecode.OpMove, 0, args, orig, 0)
	c.u.seq.emit(noLocation, bytecode.OpMove, 0, args+1, res, 0)
	exc := c.u.regs.alloc()
	c.u.seq.emit(noLocation, bytecode.OpIntrinsic2, 0, exc, args, INTRINSIC_PREP_RERAISE_STAR)
	// COPY 1; POP_JUMP_IF_NOT_NONE reraise
	c.u.seq.emitJump(noLocation, bytecode.OpJumpIfNotNone, reraise, exc, 0)
	c.u.seq.useLabel(cleanupEnd)

	/* Nothing to reraise */
	c.stackOps(noLocation, 1) // POP_TOP
	c.emitNop(noLocation)     // POP_BLOCK
	c.u.seq.emit(noLocation, bytecode.OpPopExcept, 0, save, 0, 0)
	c.u.seq.emitJumpNoInterrupt(noLocation, end)

	c.u.seq.useLabel(reraise)
	c.emitNop(noLocation)     // POP_BLOCK
	c.stackOps(noLocation, 1) // SWAP 2
	c.u.seq.emit(noLocation, bytecode.OpPopExcept, 0, save, 0, 0)
	c.u.seq.emit(noLocation, bytecode.OpReraise, 0, exc, -1, 0) // RERAISE 0

	c.u.seq.useLabel(cleanup)
	// POP_EXCEPT_AND_RERAISE
	c.u.seq.emit(noLocation, bytecode.OpPopExcept, 0, save, 0, 0)
	c.u.seq.emit(noLocation, bytecode.OpReraise, 0, cleanupExc, cleanupExc+1, 0)

	c.u.seq.useLabel(orelse)
	if ex := c.codegenStmtSeq(x.Orelse); ex != nil {
		return ex
	}

	c.u.seq.useLabel(end)
	return nil
}

// codegenWithItems is codegen_with_inner/codegen_async_with_inner. Nested
// items recurse so their fblocks nest in source order.
func (c *compiler) codegenWithItems(items []ast.WithitemTy, body []ast.StmtTy, async bool) *pyerr.Exception {
	if len(items) == 0 {
		return c.codegenStmtSeq(body)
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
	bodyRange := c.u.seq.protect(start, endp, final, exc, true)
	typ := fblockWith
	if async {
		typ = fblockAsyncWith
	}
	if ex := c.pushFBlock(loc, typ, start, final, nil, bodyRange); ex != nil {
		return ex
	}
	c.currentFBlock().exitReg = exitbase
	if item.OptionalVars != nil {
		if ex := c.codegenStoreTarget(item.OptionalVars, entered); ex != nil {
			return ex
		}
	} else {
		/* Discard result from context.__enter__() */
		c.stackOps(loc, 1) // POP_TOP
	}
	if ex := c.codegenWithItems(items[1:], body, async); ex != nil {
		return ex
	}
	c.u.seq.useLabel(endp)
	if async {
		c.emitNop(loc) // POP_BLOCK
	} else {
		c.emitNop(noLocation) // POP_BLOCK
	}
	c.u.fblocks = c.u.fblocks[:len(c.u.fblocks)-1]
	// Successful outcome: __exit__(None, None, None), awaiting it for async with.
	exitres := c.u.regs.alloc()
	if ex := c.emitExitWithNones(loc, exitbase, async, exitres); ex != nil {
		return ex
	}
	c.stackOps(loc, 1) // POP_TOP
	c.u.seq.emitJump(loc, bytecode.OpJump, done, 0, 0)

	// Exceptional outcome: preserve the old handled exception, call __exit__
	// with the active exception and suppress only when its result is true.
	// The cleanup range (SETUP_CLEANUP cleanup) covers PUSH_EXC_INFO through
	// RERAISE 2, as codegen_with_except_finish's POP_BLOCK ends it at suppress.
	c.u.seq.useLabel(final)
	save := c.u.regs.alloc()
	res := c.u.regs.alloc()
	c.u.seq.useLabel(exitStart)
	c.u.seq.protect(exitStart, exitEnd, cleanup, cleanupExc, true)
	c.u.seq.emit(loc, bytecode.OpPushExcInfo, 0, save, exc, 0)
	c.u.seq.emit(loc, bytecode.OpWithExceptStart, 0, res, exitbase, exc)
	if async {
		c.u.seq.emit(loc, bytecode.OpGetAwaitable, 0, res, res, 2)
		if ex := c.emitYieldFromReady(loc, res, res, true); ex != nil {
			return ex
		}
	}
	boolres := c.u.regs.alloc()
	c.u.seq.emit(noLocation, bytecode.OpToBool, 0, boolres, res, 0)
	suppress := c.u.seq.newLabel()
	c.u.seq.emitJump(noLocation, bytecode.OpJumpIfTrue, suppress, boolres, 0)
	c.u.seq.emit(noLocation, bytecode.OpReraise, 0, exc, exc+1, 0) // RERAISE 2
	c.u.seq.useLabel(exitEnd)
	c.u.seq.useLabel(suppress)
	c.stackOps(noLocation, 1) // POP_TOP: exc_value
	c.emitNop(noLocation)     // POP_BLOCK
	c.u.seq.emit(noLocation, bytecode.OpPopExcept, 0, save, 0, 0)
	c.stackOps(noLocation, 3) // POP_TOP
	c.u.seq.emitJumpNoInterrupt(noLocation, done)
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
	c.u.seq.emit(LOC(x.Iter), bytecode.OpGetAIter, 0, iter, iter, 0)
	start, end, except := c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel()
	anextStart, anextEnd := c.u.seq.newLabel(), c.u.seq.newLabel()
	exc := c.u.regs.alloc()
	c.u.seq.useLabel(start)
	if ex := c.pushFBlock(loc, fblockForLoop, start, end, nil); ex != nil {
		return ex
	}
	c.currentFBlock().asyncIterReg = iter
	c.u.seq.useLabel(anextStart)
	c.u.seq.protect(anextStart, anextEnd, except, exc, false)
	awaitable := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpGetANext, 0, awaitable, iter, 0)
	if ex := c.emitYieldFromReady(loc, awaitable, awaitable, true); ex != nil {
		return ex
	}
	c.u.seq.useLabel(anextEnd)
	c.emitNop(loc) // POP_BLOCK: for SETUP_FINALLY
	if ex := c.codegenStoreTarget(x.Target, awaitable); ex != nil {
		return ex
	}
	if ex := c.codegenStmtSeq(x.Body); ex != nil {
		return ex
	}
	c.u.seq.emitJump(noLocation, bytecode.OpJump, start, 0, 0)
	c.popFBlock(fblockForLoop, start)
	c.u.seq.useLabel(except)
	eloc := LOC(x.Iter)
	c.u.seq.emit(eloc, bytecode.OpEndAsyncFor, bytecode.InstrFlagNotTaken, exc, iter, 0)
	if ex := c.codegenStmtSeq(x.Orelse); ex != nil {
		return ex
	}
	c.u.seq.useLabel(end)
	return nil
}
