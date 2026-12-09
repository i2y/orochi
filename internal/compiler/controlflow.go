// Translated from CPython 3.14.6 Python/codegen.c: frame blocks and their
// unwinding (codegen_unwind_fblock and codegen_unwind_fblock_stack).
//
// orochi: the value stack preservation done there with SWAP/POP_TOP is not
// needed here. A value being returned already owns a temporary register, and
// temporaries allocated while the inlined finally/with cleanup is compiled are
// distinct registers. POP_BLOCK likewise has no runtime form because orochi's
// handler table, rather than a runtime block stack, selects handlers. The
// remaining runtime effects are translated exactly: inline finally bodies,
// calls of __exit__(None, None, None), restoration of the handled exception,
// and deletion of an exception-handler `as` name.

package compiler

import (
	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/pyerr"
)

func (c *compiler) pushFBlock(loc location, typ fblocktype, block, exit label, datum any) *pyerr.Exception {
	if len(c.u.fblocks) >= 2048 {
		return c.error(loc, "too many statically nested blocks")
	}
	c.u.fblocks = append(c.u.fblocks, fblockinfo{typ: typ, block: block, loc: loc, exit: exit, datum: datum})
	return nil
}

func (c *compiler) popFBlock(typ fblocktype, block label) {
	n := len(c.u.fblocks)
	if n == 0 {
		return
	}
	c.u.fblocks = c.u.fblocks[:n-1]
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

// codegenUnwindFblock is codegen_unwind_fblock. preserve_tos is implicit in
// the register discipline, as described at the top of this file.
func (c *compiler) codegenUnwindFblock(loc location, fb fblockinfo, preserve bool) *pyerr.Exception {
	switch fb.typ {
	case fblockWhileLoop, fblockExceptionHandler, fblockExceptionGroupHandler,
		fblockAsyncComprehensionGenerator, fblockStopIteration, fblockForLoop,
		fblockTryExcept, fblockPopValue:
		return nil
	case fblockFinallyTry:
		body, _ := fb.datum.([]ast.StmtTy)
		return c.codegenStmtSeq(body)
	case fblockFinallyEnd:
		if fb.saveReg >= 0 {
			c.u.seq.emit(loc, bytecode.OpPopExcept, 0, fb.saveReg, 0, 0)
		}
		return nil
	case fblockWith, fblockAsyncWith:
		dst := c.u.regs.alloc()
		return c.emitExitWithNones(fb.loc, fb.exitReg, fb.typ == fblockAsyncWith, dst)
	case fblockHandlerCleanup:
		if fb.saveReg >= 0 {
			c.u.seq.emit(loc, bytecode.OpPopExcept, 0, fb.saveReg, 0, 0)
		}
		if name, ok := fb.datum.(string); ok && name != "" {
			r := c.u.regs.alloc()
			c.emitLoadNone(loc, r)
			c.storeName(loc, name, r)
			c.deleteName(loc, name)
		}
		return nil
	}
	return c.systemError("bad frame block type %d", fb.typ)
}

// codegenUnwindFblockStack is codegen_unwind_fblock_stack. When loop is
// non-nil, unwinding stops before the nearest loop and returns that block.
func (c *compiler) codegenUnwindFblockStack(loc location, preserve bool, loop **fblockinfo) *pyerr.Exception {
	top := c.currentFBlock()
	if top == nil {
		return nil
	}
	if top.typ == fblockExceptionGroupHandler {
		return c.error(loc, "'break', 'continue' and 'return' cannot appear in an except* block")
	}
	if loop != nil && (top.typ == fblockWhileLoop || top.typ == fblockForLoop) {
		*loop = top
		return nil
	}
	copyfb := *top
	c.u.fblocks = c.u.fblocks[:len(c.u.fblocks)-1]
	if ex := c.codegenUnwindFblock(loc, copyfb, preserve); ex != nil {
		return ex
	}
	if ex := c.codegenUnwindFblockStack(loc, preserve, loop); ex != nil {
		return ex
	}
	c.u.fblocks = append(c.u.fblocks, copyfb)
	return nil
}
