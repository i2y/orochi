// Translated from CPython 3.14.6 Python/codegen.c: name resolution and access.

package compiler

import (
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/symtable"
)

func (c *compiler) refType(name string) int64 {
	if c.u.scopeType == COMPILE_SCOPE_CLASS && (name == "__classdict__" || name == "__conditional_annotations__") {
		return symtable.CELL
	}
	return symtable.PySTGetScope(c.u.ste, name)
}

func (c *compiler) fastReg(name string) int32 {
	i := c.u.metadata.varnames.add(name)
	return int32(i)
}

func (c *compiler) cellOperand(name string) int32 {
	if i, ok := c.u.metadata.cellvars.get(name); ok {
		return cellReg(i)
	}
	if i, ok := c.u.metadata.freevars.get(name); ok {
		return freeReg(i)
	}
	// symtable does not expose the compiler-created conditional-annotation
	// cell in every class shape. Once codegen has decided to emit that name it
	// is a required cell, so add it here rather than emitting a bad operand.
	if name == "__conditional_annotations__" && c.u.scopeType != COMPILE_SCOPE_MODULE {
		return cellReg(c.u.metadata.cellvars.add(name))
	}
	return -1
}

func (c *compiler) nameScope(name string) (optype int, arg int32) {
	mangled := c.maybeMangle(name)
	scope := c.refType(mangled)
	switch scope {
	case symtable.FREE:
		// _PyCompile_ResolveNameop: the scope chooses the dict. A name can be
		// in both u_cellvars and u_freevars (an inlined comprehension's cell
		// over a name free in the function); a free name is its freevar.
		return 2, c.addFreevar(mangled)
	case symtable.CELL:
		return 2, c.addCellvar(mangled)
	case symtable.LOCAL:
		if symtable.PySTIsFunctionLike(c.u.ste) || c.u.metadata.fasthidden[mangled] {
			return 0, c.fastReg(mangled)
		}
	case symtable.GLOBAL_IMPLICIT:
		if symtable.PySTIsFunctionLike(c.u.ste) {
			return 1, int32(c.addName(mangled))
		}
	case symtable.GLOBAL_EXPLICIT:
		return 1, int32(c.addName(mangled))
	}
	return 3, int32(c.addName(mangled))
}

// loadName emits a load of name into dst. It corresponds to codegen_nameop's
// Load case; stores and deletes are separate because orochi instructions name
// their value registers explicitly.
func (c *compiler) loadName(loc location, name string, dst int32) {
	mangled := c.maybeMangle(name)
	if c.inlineCompVar(mangled) {
		arg := c.hiddenFastReg(mangled)
		c.u.seq.emit(loc, bytecode.OpCheckFast, 0, arg, 0, 0)
		if dst != arg {
			c.u.seq.emit(loc, bytecode.OpMove, 0, dst, arg, 0)
		}
		return
	}
	optype, arg := c.nameScope(name)
	switch optype {
	case 0: // fast
		// orochi: the precise LOAD_FAST_CHECK flow analysis is not complete;
		// checking every fast load is the conservative fallback described in the
		// design. It is semantically correct and costs one instruction.
		c.u.seq.emit(loc, bytecode.OpCheckFast, 0, arg, 0, 0)
		if dst != arg {
			c.u.seq.emit(loc, bytecode.OpMove, 0, dst, arg, 0)
		}
	case 1: // global
		if c.u.ste.SteCanSeeClassScope && symtable.PySTGetScope(c.u.ste, mangled) == symtable.GLOBAL_IMPLICIT {
			cd := c.cellOperand("__classdict__")
			m := c.u.regs.alloc()
			c.u.seq.emit(loc, bytecode.OpLoadDeref, 0, m, cd, 0)
			c.u.seq.emit(loc, bytecode.OpLoadFromDictOrGlobals, 0, dst, m, arg)
		} else {
			c.u.seq.emit(loc, bytecode.OpLoadGlobal, 0, dst, arg, 0)
		}
	case 2: // deref
		if c.u.ste.SteType == symtable.ClassBlock && c.u.inInlinedComp == 0 {
			m := c.u.regs.alloc()
			c.u.seq.emit(loc, bytecode.OpLoadLocals, 0, m, 0, 0)
			c.u.seq.emit(loc, bytecode.OpLoadFromDictOrDeref, 0, dst, m, arg)
		} else if c.u.ste.SteCanSeeClassScope {
			cd := c.cellOperand("__classdict__")
			m := c.u.regs.alloc()
			c.u.seq.emit(loc, bytecode.OpLoadDeref, 0, m, cd, 0)
			c.u.seq.emit(loc, bytecode.OpLoadFromDictOrDeref, 0, dst, m, arg)
		} else {
			c.u.seq.emit(loc, bytecode.OpLoadDeref, 0, dst, arg, 0)
		}
	default:
		if c.u.ste.SteType == symtable.ClassBlock && c.u.inInlinedComp != 0 {
			c.u.seq.emit(loc, bytecode.OpLoadGlobal, 0, dst, arg, 0)
		} else {
			c.u.seq.emit(loc, bytecode.OpLoadName, 0, dst, arg, 0)
		}
	}
}

func (c *compiler) storeName(loc location, name string, src int32) {
	mangled := c.maybeMangle(name)
	if c.inlineCompVar(mangled) {
		arg := c.hiddenFastReg(mangled)
		if src != arg {
			c.u.seq.emit(loc, bytecode.OpMove, 0, arg, src, 0)
		}
		return
	}
	optype, arg := c.nameScope(name)
	switch optype {
	case 0:
		if src != arg {
			c.u.seq.emit(loc, bytecode.OpMove, 0, arg, src, 0)
		}
	case 1:
		c.u.seq.emit(loc, bytecode.OpStoreGlobal, 0, src, arg, 0)
	case 2:
		c.u.seq.emit(loc, bytecode.OpStoreDeref, 0, src, arg, 0)
	default:
		c.u.seq.emit(loc, bytecode.OpStoreName, 0, src, arg, 0)
	}
}

func (c *compiler) deleteName(loc location, name string) {
	optype, arg := c.nameScope(name)
	switch optype {
	case 0:
		c.u.seq.emit(loc, bytecode.OpDeleteFast, 0, arg, 0, 0)
	case 1:
		c.u.seq.emit(loc, bytecode.OpDeleteGlobal, 0, 0, arg, 0)
	case 2:
		c.u.seq.emit(loc, bytecode.OpDeleteDeref, 0, arg, 0, 0)
	default:
		c.u.seq.emit(loc, bytecode.OpDeleteName, 0, 0, arg, 0)
	}
}
