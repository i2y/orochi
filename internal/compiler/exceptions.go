// Translated from CPython 3.14.6 Python/codegen.c: exception statements and
// context managers. The control-flow shape follows SETUP_FINALLY/SETUP_WITH;
// orochi turns the protected intervals directly into Handler entries.

package compiler

import (
	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/pyerr"
)

func (c *compiler) codegenTry(x *ast.Try) *pyerr.Exception {
	c.u.seq.emit(LOC(x), bytecode.OpNop, 0, 0, 0, 0)
	if len(x.Finalbody) != 0 {
		return c.codegenTryFinally(x)
	}
	bodyStart, bodyEnd, handler := c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel()
	end := c.u.seq.newLabel()
	exc := c.u.regs.alloc()
	c.u.seq.useLabel(bodyStart)
	c.u.seq.protect(bodyStart, bodyEnd, handler, exc, false)
	if ex := c.codegenBody(x.Body); ex != nil {
		return ex
	}
	c.u.seq.useLabel(bodyEnd)
	// codegen.c places the else suite on the normal fallthrough path before the
	// exception-handler code, which also determines co_names's first-use order.
	if ex := c.codegenBody(x.Orelse); ex != nil {
		return ex
	}
	c.u.seq.emitJump(noLocation, bytecode.OpJump, end, 0, 0)
	c.u.seq.useLabel(handler)
	save := c.u.regs.alloc()
	c.u.seq.emit(noLocation, bytecode.OpPushExcInfo, 0, save, exc, 0)
	endHandlers := c.u.seq.newLabel()
	for i, h0 := range x.Handlers {
		h := h0.(*ast.ExceptHandler)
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
		if h.Name != "" {
			c.storeName(LOC(h), string(h.Name), exc)
		}
		if ex := c.codegenBody(h.Body); ex != nil {
			return ex
		}
		if h.Name != "" {
			c.deleteName(LOC(h), string(h.Name))
		}
		c.u.seq.emit(noLocation, bytecode.OpPopExcept, 0, save, 0, 0)
		c.u.seq.emitJump(noLocation, bytecode.OpJump, endHandlers, 0, 0)
		c.u.seq.useLabel(next)
		if i == len(x.Handlers)-1 {
			c.u.seq.emit(noLocation, bytecode.OpPopExcept, 0, save, 0, 0)
			c.u.seq.emit(noLocation, bytecode.OpReraise, 0, exc, -1, 0)
		}
	}
	c.u.seq.useLabel(endHandlers)
	c.u.seq.useLabel(end)
	return nil
}

func (c *compiler) codegenTryFinally(x *ast.Try) *pyerr.Exception {
	// The finally region protects the whole try/except/else part. Its handler
	// reruns finalbody and reraises; the normal path falls through finalbody.
	bodyStart, bodyEnd, handler, end := c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel()
	exc := c.u.regs.alloc()
	c.u.seq.useLabel(bodyStart)
	c.u.seq.protect(bodyStart, bodyEnd, handler, exc, true)
	if len(x.Handlers) != 0 {
		tx := &ast.Try{Loc: x.Loc, Body: x.Body, Handlers: x.Handlers, Orelse: x.Orelse}
		if ex := c.codegenTry(tx); ex != nil {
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
	c.u.seq.useLabel(bodyEnd)
	if ex := c.codegenBody(x.Finalbody); ex != nil {
		return ex
	}
	c.u.seq.emitJump(noLocation, bytecode.OpJump, end, 0, 0)
	c.u.seq.useLabel(handler)
	if ex := c.codegenBody(x.Finalbody); ex != nil {
		return ex
	}
	c.u.seq.emit(noLocation, bytecode.OpReraise, 0, exc, exc+1, 0)
	c.u.seq.useLabel(end)
	return nil
}

func (c *compiler) codegenTryStar(x *ast.TryStar) *pyerr.Exception {
	// orochi: except* compiles through the same handler shape, using
	// CHECK_EG_MATCH and retaining the non-matching rest for reraise.
	bodyStart, bodyEnd, handler := c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel()
	normal, endHandlers := c.u.seq.newLabel(), c.u.seq.newLabel()
	exc := c.u.regs.alloc()
	c.u.seq.useLabel(bodyStart)
	c.u.seq.protect(bodyStart, bodyEnd, handler, exc, false)
	if ex := c.codegenBody(x.Body); ex != nil {
		return ex
	}
	c.u.seq.useLabel(bodyEnd)
	c.u.seq.emitJump(noLocation, bytecode.OpJump, normal, 0, 0)
	c.u.seq.useLabel(handler)
	save := c.u.regs.alloc()
	c.u.seq.emit(noLocation, bytecode.OpPushExcInfo, 0, save, exc, 0)
	current := exc
	matchedAny := false
	for _, h0 := range x.Handlers {
		h := h0.(*ast.ExceptHandler)
		next := c.u.seq.newLabel()
		if h.Type != nil {
			t := c.u.regs.alloc()
			if ex := c.visitExpr(h.Type, t); ex != nil {
				return ex
			}
			out := c.u.regs.allocRun(2)
			c.u.seq.emit(LOC(h), bytecode.OpCheckEgMatch, 0, out, current, t)
			c.u.seq.emitJump(LOC(h), bytecode.OpJumpIfNone, next, out, 0)
			current = out
		}
		matchedAny = true
		if h.Name != "" {
			c.storeName(LOC(h), string(h.Name), current)
		}
		if ex := c.codegenBody(h.Body); ex != nil {
			return ex
		}
		if h.Name != "" {
			c.deleteName(LOC(h), string(h.Name))
		}
		c.u.seq.emit(noLocation, bytecode.OpPopExcept, 0, save, 0, 0)
		c.u.seq.emitJump(noLocation, bytecode.OpJump, endHandlers, 0, 0)
		c.u.seq.useLabel(next)
	}
	_ = matchedAny
	c.u.seq.emit(noLocation, bytecode.OpPopExcept, 0, save, 0, 0)
	c.u.seq.emit(noLocation, bytecode.OpReraise, 0, exc, -1, 0)
	c.u.seq.useLabel(endHandlers)
	c.u.seq.useLabel(normal)
	if ex := c.codegenBody(x.Orelse); ex != nil {
		return ex
	}
	return nil
}

func (c *compiler) codegenWith(x *ast.With) *pyerr.Exception {
	return c.codegenWithItems(x.Items, x.Body, false)
}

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
		// orochi: await lowering of __aenter__/__aexit__ is not complete; the
		// awaitable is still converted so VMs can report a useful runtime error.
		c.u.seq.emit(loc, bytecode.OpGetAwaitable, 0, entered, entered, 1)
	}
	if item.OptionalVars != nil {
		if ex := c.codegenStoreTarget(item.OptionalVars, entered); ex != nil {
			return ex
		}
	}
	start, endp, handler, done := c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel(), c.u.seq.newLabel()
	exc := c.u.regs.alloc()
	c.u.seq.useLabel(start)
	c.u.seq.protect(start, endp, handler, exc, true)
	if ex := c.codegenWithItems(items[1:], body, async); ex != nil {
		return ex
	}
	c.u.seq.useLabel(endp)
	// Normal exit: __exit__(None, None, None).
	for i := 0; i < 3; i++ {
		c.emitLoadNone(noLocation, exitbase+2+int32(i))
	}
	r := c.u.regs.alloc()
	c.u.seq.emit(noLocation, bytecode.OpCall, 0, r, exitbase, 3)
	c.u.seq.emitJump(noLocation, bytecode.OpJump, done, 0, 0)
	// Exceptional exit: WITH_EXCEPT_START gives the suppression truth value.
	c.u.seq.useLabel(handler)
	res := c.u.regs.alloc()
	reraise := c.u.seq.newLabel()
	c.u.seq.emit(noLocation, bytecode.OpWithExceptStart, 0, res, exitbase, exc)
	c.u.seq.emitJump(noLocation, bytecode.OpJumpIfFalse, reraise, res, 0)
	c.u.seq.emitJump(noLocation, bytecode.OpJump, done, 0, 0)
	c.u.seq.useLabel(reraise)
	c.u.seq.emit(noLocation, bytecode.OpReraise, 0, exc, exc+1, 0)
	c.u.seq.useLabel(done)
	return nil
}

func (c *compiler) codegenAsyncWith(x *ast.AsyncWith) *pyerr.Exception {
	return c.codegenWithItems(x.Items, x.Body, true)
}

func (c *compiler) codegenAsyncFor(x *ast.AsyncFor) *pyerr.Exception {
	// Async iteration has a distinct exception protocol. Until that lowering is
	// finished, execute the ordinary iterator protocol shape with GetAIter and
	// GetANext so simple async-for structures still have real operations.
	loc := LOC(x)
	iter := c.u.regs.alloc()
	if ex := c.visitExpr(x.Iter, iter); ex != nil {
		return ex
	}
	c.u.seq.emit(loc, bytecode.OpGetAIter, 0, iter, iter, 0)
	loop, end := c.u.seq.newLabel(), c.u.seq.newLabel()
	c.u.fblocks = append(c.u.fblocks, fblockinfo{typ: fblockForLoop, block: loop, exit: end, loc: loc, iterReg: iter})
	c.u.seq.useLabel(loop)
	awaitable := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpGetANext, 0, awaitable, iter, 0)
	// Await it through the standard SEND/YIELD shape.
	val := c.u.regs.alloc()
	c.u.seq.emit(loc, bytecode.OpGetAwaitable, 0, awaitable, awaitable, 0)
	c.u.seq.emit(noLocation, bytecode.OpMove, 0, val, awaitable, 0)
	if ex := c.codegenStoreTarget(x.Target, val); ex != nil {
		return ex
	}
	if ex := c.codegenBody(x.Body); ex != nil {
		return ex
	}
	c.u.seq.emitJump(noLocation, bytecode.OpJump, loop, 0, 0)
	c.u.seq.useLabel(end)
	if ex := c.codegenBody(x.Orelse); ex != nil {
		return ex
	}
	c.u.fblocks = c.u.fblocks[:len(c.u.fblocks)-1]
	return nil
}
