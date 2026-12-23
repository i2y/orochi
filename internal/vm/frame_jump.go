// What the registers of a frame must hold where a trace function jumps to with
// frame.f_lineno.
//
// orochi: CPython compares the kinds of the entries on the evaluation stack
// (mark_stacks), and leaves it to the debugger that they are the values that the
// code expects. Here the instructions read registers, and the memory safety of
// the interpreter loop rests on what the verification of a code object proves of
// each register at each instruction (marshalVerifier). A jump is a path that the
// verification has not seen, so the setter of f_lineno compares the registers
// with what it says of the target: when they fit, all that the verification says
// of the instructions from there on holds. When they do not, the code is verified
// once more with this path into it, as the instructions may need less than what
// the other paths give them.

package vm

import (
	"slices"

	"github.com/i2y/orochi/internal/bytecode"
)

// jumpUnprovenMessage is the error of a jump that CPython's comparison of the
// stacks allows and jumpProof does not. The usual one leaves a comprehension
// whose variable is a cell in the function around it: the cell is put back at
// the end of the comprehension only, and CPython takes the value for a cell.
const jumpUnprovenMessage = "can't jump to a line whose code expects other values in the frame"

// jumpProof has what the verification of the code of a frame says of the
// instructions that a jump can go to.
type jumpProof struct {
	v     *marshalVerifier
	ready bool
	valid bool
}

// newJumpProof returns a jumpProof for code without targets.
func newJumpProof(ts *ThreadState, code *PyCodeObject) *jumpProof {
	p := &jumpProof{}
	p.v = &marshalVerifier{
		instrs:      bytecode.Generalize(monitoringBaseInstructions(code)),
		handlers:    code.coExceptiontable,
		consts:      code.coConsts.ObItem,
		kinds:       code.coLocalspluskinds,
		flags:       code.coFlags,
		nlocalsplus: code.coNlocalsplus,
		nregs:       code.coFramesize,
		nargs: code.coArgcount + code.coKwonlyargcount +
			boolToInt(code.coFlags&CO_VARARGS != 0) + boolToInt(code.coFlags&CO_VARKEYWORDS != 0),
		nnames:  PyTuple_GET_SIZE(code.coNames),
		ncommon: len(ts.interp.commonConsts),
	}
	return p
}

// addTarget adds the instruction at pc to the targets.
func (p *jumpProof) addTarget(pc int) {
	if pc < len(p.v.instrs) {
		p.v.targets = append(p.v.targets, pc)
	}
}

// verified runs the verification, once. It is false for code that is too large
// for it.
func (p *jumpProof) verified() bool {
	if !p.ready {
		p.ready = true
		p.valid = p.v.checkLocalsplus() == nil && p.v.precheck() == nil && p.v.verify() == nil
	}
	return p.valid
}

// registers returns the registers of frame for a jump to pc, one of the targets,
// that puts moves into them: None is in the unbound locals, as the compiler may
// have proven that they are bound, and nothing in the temporary registers that
// the code there does not read. It returns nil when the code there could read a
// register that holds another kind of value than it expects.
func (p *jumpProof) registers(frame *_PyInterpreterFrame, moves []jumpMove, pc int) []Value {
	v := p.v
	if !slices.Contains(v.targets, pc) || !p.verified() || len(frame.localsplus) < v.nregs {
		return nil
	}
	regs := slices.Clone(frame.localsplus)
	for r := range v.nlocalsplus {
		if regs[r].IsNULL() {
			regs[r] = Py_None
		}
	}
	for _, move := range moves {
		regs[move.reg] = move.val
	}
	// What other code than the instructions reads as a cell at any time.
	for r, k := range v.kinds {
		if k == CO_FAST_FREE && (regs[r].IsNULL() || !PyCell_Check(regs[r])) {
			return nil
		}
	}
	read := make([]bool, len(regs))
	fits := true
	reached := v.stateAt(pc, func(r int32, a aval) {
		read[r] = true
		fits = fits && v.mayHold(a, regs[r])
	})
	if !reached {
		return nil
	}
	for r := v.nlocalsplus; r < len(regs); r++ {
		if !read[r] {
			regs[r] = NULL
		}
	}
	if !fits && !p.verifiedFrom(regs, pc) {
		return nil
	}
	return regs
}

// verifiedFrom verifies the code with a frame that goes on at pc with regs.
func (p *jumpProof) verifiedFrom(regs []Value, pc int) bool {
	v := &marshalVerifier{
		instrs:      p.v.instrs,
		handlers:    p.v.handlers,
		consts:      p.v.consts,
		kinds:       p.v.kinds,
		flags:       p.v.flags,
		nlocalsplus: p.v.nlocalsplus,
		nregs:       p.v.nregs,
		nargs:       p.v.nargs,
		nnames:      p.v.nnames,
		ncommon:     p.v.ncommon,
		targets:     p.v.targets,
		from:        regs,
		fromPC:      pc,
	}
	return v.checkLocalsplus() == nil && v.precheck() == nil && v.verify() == nil
}

// mayHold reports whether x is one of the values of a.
func (v *marshalVerifier) mayHold(a aval, x Value) bool {
	if x.IsNULL() {
		return a.k&mkNull != 0
	}
	k := valueKind(x)
	if k == mkOther && v.isLasti(x) {
		k |= mkLasti
	}
	if a.k&k == 0 {
		return false
	}
	if k != mkTuple {
		// A list may be any list: _PyExc_PrepReraiseStar looks at what is in it.
		return true
	}
	items := asTuple(x).ObItem
	if a.tlen >= 0 && int(a.tlen) != len(items) {
		return false
	}
	for i, item := range items {
		k := valueKind(item)
		if a.elems&k == 0 || i < len(a.pos) && a.pos[i]&k == 0 {
			return false
		}
	}
	return true
}

// isLasti reports whether x is an int that is the index of an instruction.
func (v *marshalVerifier) isLasti(x Value) bool {
	if !PyLong_CheckExact(x) {
		return false
	}
	i, overflow := PyLong_AsLongAndOverflow(x)
	return overflow == 0 && i >= 0 && i < int64(len(v.instrs))
}

// valueAval returns the aval of a register that holds x.
func (v *marshalVerifier) valueAval(x Value) aval {
	if x.IsNULL() {
		return avNull
	}
	k := valueKind(x)
	if k == mkOther && v.isLasti(x) {
		k = mkLasti
	}
	a := avOf(k)
	if k != mkTuple {
		return a
	}
	items := asTuple(x).ObItem
	a.tlen = int32(len(items))
	if int(a.tlen) != len(items) {
		a.tlen = -1
	}
	a.elems, a.pos = 0, [3]uint16{}
	for i, item := range items {
		k := valueKind(item)
		a.elems |= k
		if i < len(a.pos) {
			a.pos[i] = k
		}
	}
	return a
}

// valueKind returns the kind of x, which is not NULL.
func valueKind(x Value) uint16 {
	switch {
	case PyCell_Check(x):
		return mkCell
	case PyExceptionInstance_Check(x):
		return mkExc
	case PyFunction_Check(x):
		return mkFunc
	case _PyInterpolation_CheckExact(x):
		return mkInterp
	}
	return constKind(x)
}
