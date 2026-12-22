// Translated from CPython 3.15.3 Python/codegen.c: name resolution and access.

package compiler

import (
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/symtable"
)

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
	return -1
}

// loadClassdictFreevar is the operand of codegen_load_classdict_freevar's
// LOAD_DEREF: the free variable __classdict__, which ADDOP_N adds to the
// free variables when the symbol table has no such name (a class body that
// assigns __classdict__ makes the name of its scopes global).
func (c *compiler) loadClassdictFreevar() int32 {
	return c.addFreevar("__classdict__")
}

// fastLocal reports whether the mangled name is a fast local, as
// _PyCompile_ResolveNameop decides it.
func (c *compiler) fastLocal(mangled string) bool {
	return symtable.PySTGetScope(c.u.ste, mangled) == symtable.LOCAL &&
		(symtable.PySTIsFunctionLike(c.u.ste) || c.u.metadata.fasthidden[mangled])
}

func (c *compiler) nameScope(name string) (optype int, arg int32) {
	mangled := c.maybeMangle(name)
	// codegen_nameop: the scope of the name in the symbol table. The
	// implicit cells of a class (__classdict__ and
	// __conditional_annotations__) are not names of its code: the class
	// body's own uses of those names are those of other names.
	scope := symtable.PySTGetScope(c.u.ste, mangled)
	switch scope {
	case symtable.FREE:
		// _PyCompile_ResolveNameop: the scope chooses the dict. A name can be
		// in both u_cellvars and u_freevars (an inlined comprehension's cell
		// over a name free in the function); a free name is its freevar.
		return 2, c.addFreevar(mangled)
	case symtable.CELL:
		return 2, c.addCellvar(mangled)
	case symtable.LOCAL:
		if c.fastLocal(mangled) {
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
		// checking every fast load is the conservative fallback. It is
		// semantically correct and costs one instruction.
		c.u.seq.emit(loc, bytecode.OpCheckFast, 0, arg, 0, 0)
		if dst != arg {
			c.u.seq.emit(loc, bytecode.OpMove, 0, dst, arg, 0)
		}
	case 1: // global
		if c.u.ste.SteCanSeeClassScope && symtable.PySTGetScope(c.u.ste, mangled) == symtable.GLOBAL_IMPLICIT {
			cd := c.loadClassdictFreevar()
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
			cd := c.loadClassdictFreevar()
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
