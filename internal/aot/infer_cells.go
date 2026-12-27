package aot

import (
	"cmp"
	"slices"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file is about the variables of a function that the functions in it use
// too. Such a variable is in a cell. The register that the variable has in
// the function, and in each one that uses it, holds a cell (KindCell) from
// the start of the code to its end, and LoadDeref, StoreDeref and DeleteDeref
// read and write what is in the cell. A comprehension whose variable is in a
// cell has the register for a cell of its own, and puts the one of the function
// back (swapsCell). A function with a comprehension that uses the register for
// a variable that is in no cell is not compiled (cellWrite). The loops of a
// function that is not compiled are, unless they write such a register: the Go
// of a loop takes the cells at its entry.
//
// The type of the variable is the join of the types that all the code that
// names it gives it (cellVar). It is a guess, which each read tests: other
// code can write a cell too (cell_contents, f_locals), and the variable has no
// value before the first assignment. So nothing has to be known of the code
// that runs between two reads.

// cellVar is a variable that is in a cell.
type cellVar struct {
	name string
	// typ is the type of what the code gives it: KindNever as long as no code
	// has been seen that does.
	typ Type
}

// cellKey names a cellVar: the code object whose local it is, and its name.
type cellKey struct {
	owner *bytecode.Code
	name  string
}

// cellRules are the rules of the operations on cells.
var cellRules = []rule{
	{ops(bytecode.OpLoadDeref), inferLoadDeref, emitLoadDeref},
	{ops(bytecode.OpStoreDeref), inferStoreDeref, emitStoreDeref},
	{ops(bytecode.OpDeleteDeref), inferDeleteDeref, emitDeleteDeref},
	{ops(bytecode.OpMove, bytecode.OpLoadNull, bytecode.OpMakeCell), inferSwapCell, emitSwapCell},
}

// savesCell reports whether the instruction pc of code is the first of those
// that a comprehension has for a variable that is in a cell of its own, while
// one of the function that is in a cell has its name,
//
//	Move save, r; LoadNull r; MakeCell r
//
// where Move r, save puts the cell of the function back.
func savesCell(code *bytecode.Code, pc int) bool {
	if pc+2 >= len(code.Instrs) {
		return false
	}
	save, clear, made := code.Instrs[pc], code.Instrs[pc+1], code.Instrs[pc+2]
	r := save.B
	return save.Op == bytecode.OpMove && clear.Op == bytecode.OpLoadNull && made.Op == bytecode.OpMakeCell && clear.A == r && made.A == r &&
		int(r) < len(code.LocalsPlusKinds) && code.LocalsPlusKinds[r]&coFastCell != 0 && int(save.A) >= len(code.LocalsPlusKinds)
}

// swapsCell reports whether the instruction pc of code gives the register of a
// variable of the function that is in a cell the cell of a comprehension's
// variable, or can be one that puts its own cell back: only savesCell and the
// type of the register from which it comes say that (inferSwapCell).
func swapsCell(code *bytecode.Code, pc int) bool {
	switch in := code.Instrs[pc]; in.Op {
	case bytecode.OpLoadNull:
		return pc >= 1 && savesCell(code, pc-1)
	case bytecode.OpMakeCell:
		return pc >= 2 && savesCell(code, pc-2)
	case bytecode.OpMove:
		return int(in.A) < len(code.LocalsPlusKinds) && code.LocalsPlusKinds[in.A]&coFastCell != 0 && int(in.B) >= len(code.LocalsPlusKinds)
	}
	return false
}

// isCell reports whether the local r is in a cell, one of this code or of one
// around it.
func (a *analysis) isCell(r int) bool {
	return a.co.LocalsPlusKinds[r]&(coFastCell|coFastFree) != 0
}

// cellVar returns the variable whose cell the register r holds, or nil. The
// variables belong to the code object of the function, of which the analysis of
// a loop has a copy (nameRegisters).
func (a *analysis) cellVar(r int32) *cellVar { return a.mod.cellVar(a.cand.code, r) }

// cellVar returns the variable whose cell the register r of the code object co
// holds, or nil.
func (mi *moduleInfo) cellVar(co *bytecode.Code, r int32) *cellVar {
	if r < 0 || int(r) >= len(co.LocalsPlusKinds) {
		return nil
	}
	name, kind := co.LocalsPlusNames[r], co.LocalsPlusKinds[r]
	for kind&coFastFree != 0 {
		if co = mi.outer[co]; co == nil {
			return nil
		}
		kind = 0
		for i, k := range co.LocalsPlusKinds {
			if k&(coFastCell|coFastFree) != 0 && co.LocalsPlusNames[i] == name {
				kind = k
			}
		}
	}
	if kind&coFastCell == 0 {
		return nil
	}
	key := cellKey{co, name}
	v := mi.cells[key]
	if v == nil {
		v = &cellVar{name: name}
		mi.cells[key] = v
	}
	return v
}

// give joins t, the type of a value that code gives the variable v, into its
// type.
func (p *picker) give(v *cellVar, t Type) {
	if v == nil {
		return
	}
	v.learn(p, dataType(t).seen().bare())
}

// holds, learn and assume make it a place: the functions that share a
// container in the variable learn from each other what it holds.
func (v *cellVar) holds() Type { return v.typ }

func (v *cellVar) learn(p *picker, t Type) {
	if t := Join(v.typ, t).cut(maxTypeDepth); !t.Equal(v.typ) {
		v.typ = t
		p.changed(v)
	}
}

func (v *cellVar) assume(p *picker, t Type) { v.learn(p, t) }

// settleCells gives the variables in cells that no code gives a value the type
// of any object: the value comes from elsewhere, as that of __class__. It
// reports whether there are any.
func (p *picker) settleCells() bool {
	settled := false
	for _, unit := range p.units {
		var keys []cellKey
		for key, v := range unit.mi.cells {
			if v.typ.Kind == KindNever {
				keys = append(keys, key)
			}
		}
		slices.SortFunc(keys, func(x, y cellKey) int {
			return cmp.Or(cmp.Compare(x.owner.FirstLineNo, y.owner.FirstLineNo), cmp.Compare(x.owner.QualName, y.owner.QualName), cmp.Compare(x.name, y.name))
		})
		for _, key := range keys {
			settled = true
			p.give(unit.mi.cells[key], TypeObject)
		}
	}
	return settled
}

// cell returns the variable whose cell the register r holds.
func (st *state) cell(r int32) (*cellVar, bool) {
	v := st.a.cellVar(r)
	if v == nil {
		st.refuse(ReasonClosure, "the variable of %s is not known", st.a.regName(r))
		return nil, false
	}
	return v, true
}

func inferLoadDeref(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	v, ok := st.cell(in.B)
	if !ok {
		return opInfo{}, false
	}
	st.a.uses(v)
	if v.typ.Kind == KindNever {
		// Before the analysis has seen what the variable is given, nothing
		// goes on after the load.
		return opInfo{Stops: []StopKind{StopCell}, NoNext: true}, true
	}
	t, learns := st.a.items.shared(pc, v, v.typ)
	return opInfo{Writes: []regType{{in.A, t}}, Stops: []StopKind{StopCell}, Learns: learns}, true
}

func inferStoreDeref(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if _, ok := st.cell(in.B); !ok {
		return opInfo{}, false
	}
	_, ok := st.data(in.A)
	return opInfo{}, ok
}

// inferSwapCell is the rule of the instructions of swapsCell: the register holds
// a cell before them and after them.
func inferSwapCell(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	if int(in.A) >= len(st.a.co.LocalsPlusKinds) || !st.a.isCell(int(in.A)) {
		return opInfo{}, false
	}
	if !swapsCell(st.a.co, pc) || in.Op == bytecode.OpMove && st.in[in.B].typ.Kind != KindCell {
		return st.refuse(ReasonComp, "the register of %s, which is in a cell, gets something else", st.a.regName(in.A))
	}
	return opInfo{}, true
}

func inferDeleteDeref(st *state, pc int, in bytecode.Instr) (opInfo, bool) {
	_, ok := st.cell(in.A)
	return opInfo{Stops: []StopKind{StopCell}}, ok
}
