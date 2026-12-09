// Pattern matching. codegen_match is the largest remaining piece; for now the
// statement compiles to the runtime SystemError required by the design.

package compiler

import (
	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/pyerr"
)

func (c *compiler) codegenMatch(x *ast.Match) *pyerr.Exception {
	loc := LOC(x)
	// Evaluate the subject first: even the fallback preserves that part of
	// Python's evaluation order.
	if ex := c.visitExpr(x.Subject, c.u.regs.alloc()); ex != nil {
		return ex
	}
	err := c.u.regs.alloc()
	ni := c.addName("SystemError")
	// SystemError is a builtin, so load it as a global/name depending on scope.
	c.u.seq.emit(loc, bytecode.OpLoadGlobal, 0, err, int32(ni), 0)
	base := c.u.regs.allocRun(3)
	c.u.seq.emit(loc, bytecode.OpMove, 0, base, err, 0)
	c.u.seq.emit(loc, bytecode.OpLoadNull, 0, base+1, 0, 0)
	msg := c.addConst(bytecode.Const{Kind: bytecode.ConstStr, Str: "orochi: match statements are not compiled yet"})
	c.u.seq.emit(loc, bytecode.OpLoadConst, 0, base+2, int32(msg), 0)
	c.u.seq.emit(loc, bytecode.OpCall, 0, base, base, 1)
	c.u.seq.emit(loc, bytecode.OpRaise, 0, base, -1, 0)
	return nil
}
