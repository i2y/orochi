package aot

import (
	"bytes"
	"fmt"
	"slices"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file writes the operations of ints that leave the int64s and come back:
//
//	x = x * a % m
//	h = (h * 31 + c) & mask
//
// The product need not fit in an int64 for the code to go on. Where it does not,
// the code goes to a second form of these instructions at its end, which has
// the values between them in two words (aotrt.Wide), and from there to the
// instruction after the last one. The values of the others are as before, so that
// the second form can stop too: before the first instruction.

// widest is the most instructions that are joined.
const widest = 12

// findWide finds the instructions that are joined. The ranges of the ints depend
// on them.
func (fg *funcGen) findWide() {
	fg.wides, fg.wideEnds = map[int]int{}, map[int]int32{}
	for pc := range fg.co.Instrs {
		if !fg.reach[pc] {
			continue
		}
		switch binaryBase(fg.co.Instrs[pc].Op) {
		case bytecode.OpAdd, bytecode.OpSubtract, bytecode.OpMultiply, bytecode.OpLshift:
			if last, value := fg.wideFrom(pc); last > 0 {
				fg.wides[pc], fg.wideEnds[last] = last, value
			}
		}
	}
}

// intsAt reports whether the instruction pc makes an int of two ints or bools.
func (fg *funcGen) intsAt(pc int) bool {
	ti, in := fg.fn.Instrs[pc], fg.co.Instrs[pc]
	isInt := func(r int32) bool { k := ti.In[r].Type.Kind; return k == KindInt || k == KindBool }
	return ti.info.Class == opTyped && ti.Result.Kind == KindInt && isInt(in.B) && isInt(in.C)
}

// wideFrom returns the last of the instructions that take on the int that pc
// makes, whose result is an int64 again, and the register with the int before
// it. The first result is 0 if there is none.
func (fg *funcGen) wideFrom(pc int) (last int, value int32) {
	if !fg.intsAt(pc) {
		return 0, 0
	}
	cur := fg.co.Instrs[pc].A // the register with the int
	written := []int32{cur}   // the registers that have other values than before pc
	for q := pc + 1; q < len(fg.co.Instrs) && q < pc+widest && !fg.labels[q] && fg.reach[q]; q++ {
		in, ti := fg.co.Instrs[q], fg.fn.Instrs[q]
		if ti.info.Class != opTyped {
			return 0, 0
		}
		if fg.wideLoad(q) != nil {
			if in.A == cur {
				return 0, 0
			}
			written = append(written, in.A)
			continue
		}
		if in.Op == bytecode.OpMove {
			if in.B != cur || ti.Result.Kind != KindInt {
				return 0, 0
			}
			cur = in.A
			written = append(written, cur)
			continue
		}
		op := binaryBase(in.Op)
		if op < bytecode.OpAdd || op > bytecode.OpXor || !fg.intsAt(q) {
			return 0, 0
		}
		other := in.C
		if in.B != cur {
			if op != bytecode.OpAdd && op != bytecode.OpSubtract && op != bytecode.OpAnd && op != bytecode.OpOr && op != bytecode.OpXor {
				return 0, 0
			}
			other = in.B
		}
		if other == cur || slices.Contains(written, other) && fg.wideConst(pc, q, other) == nil {
			return 0, 0
		}
		value, cur = cur, in.A
		switch op {
		case bytecode.OpAdd, bytecode.OpSubtract, bytecode.OpOr, bytecode.OpXor, bytecode.OpRshift:
			written = append(written, cur)
		case bytecode.OpAnd, bytecode.OpRemainder:
			// What the instructions between have written is of no use later.
			for _, r := range written {
				if r != cur && (!fg.temporary(int(r)) || q+1 >= len(fg.co.Instrs) || slices.Contains(fg.fn.Instrs[q+1].Live, r)) {
					return 0, 0
				}
			}
			return q, value
		default:
			return 0, 0
		}
	}
	return 0, 0
}

// temporary reports whether register r is no local, nor a variable of the module.
func (fg *funcGen) temporary(r int) bool {
	return r >= fg.nloc && (fg.loop == nil || !fg.loop.isName(r))
}

// wideLoad returns the int that the instruction q loads, or nil if it is none
// that loads an int which the code knows.
func (fg *funcGen) wideLoad(q int) *bytecode.Const {
	in := fg.co.Instrs[q]
	if in.Op == bytecode.OpLoadGlobal || in.Op == bytecode.OpLoadAttr {
		if c := fg.knownVariable(q); c != nil && c.Kind == bytecode.ConstInt && c.Big == nil {
			return c
		}
		return nil
	}
	if c, ok := loadedConst(fg.co, in); ok && c.Kind == bytecode.ConstInt && c.Big == nil {
		return &c
	}
	return nil
}

// wideConst returns the int that an instruction between pc and q loads into
// register r, or nil.
func (fg *funcGen) wideConst(pc, q int, r int32) *bytecode.Const {
	for at := q - 1; at > pc; at-- {
		if c := fg.wideLoad(at); c != nil && fg.co.Instrs[at].A == r {
			return c
		}
		if slices.ContainsFunc(fg.fn.Instrs[at].info.Writes, func(w regType) bool { return w.Reg == r }) {
			return nil
		}
	}
	return nil
}

// tooWide writes what the code does where cond says that the result of the
// instruction pc is outside the int64s.
func (fg *funcGen) tooWide(cond string, pc int) {
	last, ok := fg.wides[pc]
	if !ok {
		fg.stopIf(StopIntOverflow, cond, pc)
		return
	}
	if fg.g.opts.ForceStops {
		cond = "aotForced() || " + cond
	}
	fg.line("if %s {\ngoto w%d\n}", cond, pc)
	hot := fg.body
	fg.body = bytes.Buffer{}
	fg.line("w%d:", pc)
	fg.writeWide(pc, last)
	fg.line("goto e%d", last)
	fg.tail.Write(fg.body.Bytes())
	fg.body = hot
	fg.joined[last] = true
}

// writeWide writes the second form of the instructions from pc to last.
func (fg *funcGen) writeWide(pc, last int) {
	w, xi := fg.use("w", "aotrt.Wide"), fg.scratch("xi")
	in := fg.co.Instrs[pc]
	a, b := fg.intOf(pc, int(in.B)), fg.intOf(pc, int(in.C))
	switch binaryBase(in.Op) {
	case bytecode.OpAdd:
		fg.line("%s = aotrt.WideInt(%s).Add(%s)", w, a, b)
	case bytecode.OpSubtract:
		fg.line("%s = aotrt.WideInt(%s).Sub(%s)", w, a, b)
	case bytecode.OpMultiply:
		fg.line("%s = aotrt.WideMul(%s, %s)", w, a, b)
	case bytecode.OpLshift:
		// The first form has stopped for a count that is negative.
		fg.stopIf(StopIntOverflow, b+" > 63", pc)
		fg.line("%s = aotrt.WideInt(%s).Lsh(%s)", w, a, b)
	}
	cur := in.A
	for q := pc + 1; q <= last; q++ {
		in := fg.co.Instrs[q]
		if fg.wideLoad(q) != nil {
			continue
		}
		if in.Op == bytecode.OpMove {
			cur = in.A
			continue
		}
		r, reversed := in.C, in.B != cur
		if reversed {
			r = in.B
		}
		other := ""
		if c := fg.wideConst(pc, q, r); c != nil {
			other = fmt.Sprint(c.Int)
		} else {
			other = fg.intOf(q, int(r))
		}
		cur = in.A
		switch op := binaryBase(in.Op); op {
		case bytecode.OpAdd:
			fg.line("%s = %s.Add(%s)", w, w, other)
		case bytecode.OpSubtract:
			fg.line("%s = %s.Sub(%s)", w, w, other)
			if reversed {
				fg.line("%s = %s.Neg()", w, w)
			}
		case bytecode.OpOr:
			fg.line("%s = %s.Or(%s)", w, w, other)
		case bytecode.OpXor:
			fg.line("%s = %s.Xor(%s)", w, w, other)
		case bytecode.OpRshift:
			fg.stopIf(StopIntOverflow, "uint64("+other+") > 63", pc)
			fg.line("%s = %s.Rsh(%s)", w, w, other)
		case bytecode.OpAnd:
			fg.stopIf(StopIntOverflow, other+" < 0", pc)
			fg.line("%s = int64(%s.Lo) & %s", xi, w, other)
		case bytecode.OpRemainder:
			fg.stopIf(StopIntOverflow, other+" == 0", pc)
			fg.line("%s = %s.Mod(%s)", xi, w, other)
		}
	}
	fg.assign(int(cur), KindInt, xi)
	fg.movesOn(last)
}
