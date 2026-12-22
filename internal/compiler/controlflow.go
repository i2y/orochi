// Translated from CPython 3.15.3 Python/codegen.c: frame blocks and their
// unwinding (codegen_unwind_fblock and codegen_unwind_fblock_stack).
//
// orochi: the value stack preservation done there with SWAP/POP_TOP has no
// effect here (stackOps), and is not in the finished code. A value being returned already owns a temporary register, and
// temporaries allocated while the inlined finally/with cleanup is compiled are
// distinct registers. POP_BLOCK likewise has no runtime form because orochi's
// handler table, rather than a runtime block stack, selects handlers: an
// unwinding path pops a block by leaving the block's protected ranges
// (instrSequence.popBlock) from that point to the end of the statement. The
// remaining runtime effects are translated exactly: inline finally bodies,
// calls of __exit__(None, None, None), restoration of the handled exception,
// and deletion of an exception-handler `as` name.

package compiler

import (
	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/pyerr"
)

// pushFBlock is _PyCompile_PushFBlock. ranges are the protected ranges that
// the block's POP_BLOCK ends (fblockinfo.ranges).
func (c *compiler) pushFBlock(loc location, typ fblocktype, block, exit label, datum any, ranges ...int) *pyerr.Exception {
	if len(c.u.fblocks) >= CO_MAXBLOCKS {
		return c.error(loc, "too many statically nested blocks")
	}
	c.u.fblocks = append(c.u.fblocks, fblockinfo{typ: typ, block: block, loc: loc, exit: exit, datum: datum, ranges: ranges})
	if typ == fblockFinallyEnd {
		// The body of a finally is compiled twice: warnings are issued
		// for the first copy only.
		c.disableWarning++
	}
	return nil
}

func (c *compiler) popFBlock(typ fblocktype, block label) {
	n := len(c.u.fblocks)
	if n == 0 {
		return
	}
	c.u.fblocks = c.u.fblocks[:n-1]
	if typ == fblockFinallyEnd {
		c.disableWarning--
	}
}

func (c *compiler) currentFBlock() *fblockinfo {
	if len(c.u.fblocks) == 0 {
		return nil
	}
	return &c.u.fblocks[len(c.u.fblocks)-1]
}

// emitExitWithNones is codegen_call_exit_with_nones for a LOAD_SPECIAL pair in
// fb.exitReg. exitReg was allocated as a run of five registers: callable,
// self-or-NULL, and space for the three None arguments.
func (c *compiler) emitExitWithNones(loc location, exitbase int32, async bool, dst int32) *pyerr.Exception {
	for i := 0; i < 3; i++ {
		c.emitLoadNone(loc, exitbase+2+int32(i))
	}
	c.u.seq.emit(loc, bytecode.OpCall, 0, dst, exitbase, 3)
	if async {
		c.u.seq.emit(loc, bytecode.OpGetAwaitable, 0, dst, dst, 2)
		if ex := c.emitYieldFromReady(loc, dst, dst, true); ex != nil {
			return ex
		}
	}
	return nil
}

// emitNop emits a NOP at loc. It stands for a POP_BLOCK too, which
// label_exception_targets makes a NOP.
func (c *compiler) emitNop(loc location) {
	c.u.seq.emit(loc, bytecode.OpNop, 0, 0, 0, 0)
}

// stackOps stands for n operations of C that only move or drop stack entries
// (POP_TOP, SWAP, END_FOR, POP_ITER).
func (c *compiler) stackOps(loc location, n int) {
	for range n {
		c.u.seq.emit(loc, bytecode.OpNop, nopStackOp, 0, 0, 0)
	}
}

// codegenUnwindFblock is codegen_unwind_fblock. The SWAPs of preserve_tos
// (preserve) move nothing, as described at the top of this file, but its
// POP_VALUE block counts toward the limit of nested blocks. end labels
// the end of the unwinding statement, after its return or jump: the block's
// POP_BLOCK takes the instructions up to there out of its ranges.
func (c *compiler) codegenUnwindFblock(loc *location, fb fblockinfo, preserve bool, end label) *pyerr.Exception {
	if len(fb.ranges) != 0 {
		at := c.u.seq.newLabel()
		c.u.seq.useLabel(at)
		for _, r := range fb.ranges {
			c.u.seq.popBlock(r, at, end) // POP_BLOCK
		}
	}
	swap := boolInt(preserve) // SWAP
	switch fb.typ {
	case fblockWhileLoop, fblockExceptionHandler, fblockExceptionGroupHandler,
		fblockAsyncComprehensionGenerator, fblockInlinedComprehension, fblockStopIteration:
		return nil
	case fblockForLoop:
		/* Pop the iterator */
		iter, always := fb.iterReg, int32(0)
		if iter != 0 {
			c.stackOps(*loc, 1) // the index or NULL of COMPILE_FBLOCK_FOR_LOOP
		} else {
			iter, always = fb.asyncIterReg, 1
		}
		c.stackOps(*loc, swap)
		c.u.seq.emit(*loc, bytecode.OpNop, nopStackOp, iter, always, 0) // see removeStackOps
		return nil
	case fblockTryExcept:
		c.emitNop(*loc) // POP_BLOCK
		return nil
	case fblockPopValue:
		c.stackOps(*loc, swap+1)
		return nil
	case fblockFinallyTry:
		/* This POP_BLOCK gets the line number of the unwinding statement */
		c.emitNop(*loc)
		body, _ := fb.datum.([]ast.StmtTy)
		// The block that holds the value being returned counts against the
		// limit of nested blocks while the finally body is compiled.
		if preserve {
			if ex := c.pushFBlock(*loc, fblockPopValue, noLabel, noLabel, nil); ex != nil {
				return ex
			}
		}
		if ex := c.codegenStmtSeq(body); ex != nil {
			return ex
		}
		if preserve {
			c.popFBlock(fblockPopValue, noLabel)
		}
		// The finally block should appear to execute after the statement
		// causing the unwinding, so make the unwinding instruction
		// artificial.
		*loc = noLocation
		return nil
	case fblockFinallyEnd:
		c.stackOps(*loc, swap+1+swap) // POP_TOP: exc_value
		c.emitNop(*loc)               // POP_BLOCK
		if fb.saveReg >= 0 {
			c.u.seq.emit(*loc, bytecode.OpPopExcept, 0, fb.saveReg, 0, 0)
		}
		return nil
	case fblockWith, fblockAsyncWith:
		*loc = fb.loc
		c.emitNop(*loc) // POP_BLOCK
		c.stackOps(*loc, 2*swap)
		dst := c.u.regs.alloc()
		if ex := c.emitExitWithNones(*loc, fb.exitReg, fb.typ == fblockAsyncWith, dst); ex != nil {
			return ex
		}
		c.stackOps(*loc, 1) // POP_TOP
		// The exit block should appear to execute after the statement
		// causing the unwinding, so make the unwinding instruction
		// artificial.
		*loc = noLocation
		return nil
	case fblockHandlerCleanup:
		name, ok := fb.datum.(string)
		if ok && name != "" {
			c.emitNop(*loc) // POP_BLOCK
		}
		c.stackOps(*loc, swap)
		c.emitNop(*loc) // POP_BLOCK
		if fb.saveReg >= 0 {
			c.u.seq.emit(*loc, bytecode.OpPopExcept, 0, fb.saveReg, 0, 0)
		}
		if ok && name != "" {
			r := c.u.regs.alloc()
			c.emitLoadNone(*loc, r)
			c.storeName(*loc, name, r)
			c.deleteName(*loc, name)
		}
		return nil
	}
	return c.systemError("bad frame block type %d", fb.typ)
}

// codegenUnwindFblockStack is codegen_unwind_fblock_stack. When loop is
// non-nil, unwinding stops before the nearest loop and returns that block.
// end is as in codegenUnwindFblock.
func (c *compiler) codegenUnwindFblockStack(loc *location, preserve bool, loop **fblockinfo, end label) *pyerr.Exception {
	top := c.currentFBlock()
	if top == nil {
		return nil
	}
	if top.typ == fblockExceptionGroupHandler {
		return c.error(*loc, "'break', 'continue' and 'return' cannot appear in an except* block")
	}
	if loop != nil && (top.typ == fblockWhileLoop || top.typ == fblockForLoop) {
		*loop = top
		return nil
	}
	copyfb := *top
	c.popFBlock(top.typ, top.block)
	if ex := c.codegenUnwindFblock(loc, copyfb, preserve, end); ex != nil {
		return ex
	}
	if ex := c.codegenUnwindFblockStack(loc, preserve, loop, end); ex != nil {
		return ex
	}
	c.u.fblocks = append(c.u.fblocks, copyfb)
	if copyfb.typ == fblockFinallyEnd {
		c.disableWarning++
	}
	return nil
}
