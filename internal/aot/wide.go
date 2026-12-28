package aot

import (
	"slices"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file finds the ints of a loop that can outgrow an int64.
//
// The Go of a loop has its ints in int64s, and leaves the loop to the
// interpreter where one gets larger. For a sum that hardly ever happens. A
// variable that is multiplied by something in every turn, or that is the sum of
// two that grow with it, is there after some dozens of turns, and from then on
// the loop refuses it at every entry. For such a loop there is a second Go, the
// wide one (Loop.Wide), which the first calls where it refuses: these variables
// are objects there, of which nothing is known, and the runtime adds and
// multiplies ints of any size (aotrt.QuickBinary). So it is with a variable that
// gets a value past the int64s by itself, as a hash of 64 bits.

// maxGrowing is the most registers of which growing looks at the flow.
const maxGrowing = 64

// flowsFrom says of which registers a value is made, with true for those that
// were multiplied on the way. pastInt64 stands for a constant that is no int64.
type flowsFrom map[int32]bool

const pastInt64 int32 = -1

func (d flowsFrom) join(o flowsFrom, multiplied bool) flowsFrom {
	if len(o) == 0 {
		return d
	}
	if d == nil {
		d = flowsFrom{}
	}
	for r, grown := range o {
		d[r] = d[r] || grown || multiplied
	}
	return d
}

// growing returns the registers, with an int at the entry of the loop, whose
// values grow by a factor in its turns.
func (l *Loop) growing() []int32 {
	f := l.Func
	temps := map[int32]flowsFrom{}
	type assignment struct {
		to   int32
		from flowsFrom
	}
	var all []assignment
	var regs []int32
	var large uint64 // the registers that get an int past the int64s
	index := func(r int32) int {
		i := slices.Index(regs, r)
		if i < 0 {
			i = len(regs)
			regs = append(regs, r)
		}
		return i
	}
	for pc := range f.Instrs {
		ti := f.Instrs[pc]
		if !ti.Reachable || ti.info.Class == opLeave || len(ti.info.Writes) == 0 {
			continue
		}
		in, w := f.Code.Instrs[pc], ti.info.Writes[0]
		of := func(r int32) flowsFrom {
			if l.temporary(int(r)) {
				return temps[r]
			}
			return flowsFrom{r: false}
		}
		// factor reports whether a product with the int in register r can be
		// larger than its other factor.
		factor := func(r int32) bool {
			x, ok := intConstant(f, pc, r)
			return !ok || x < -1 || x > 1
		}
		var from flowsFrom
		if w.Type.Kind == KindInt || w.Type.Kind == KindObject {
			if c, ok := loadedConst(f.Code, in); ok && c.Kind == bytecode.ConstInt && c.Big != nil {
				from = flowsFrom{pastInt64: true}
			}
			switch binaryBase(in.Op) {
			case bytecode.OpMove, bytecode.OpNegative:
				from = from.join(of(in.B), false)
			case bytecode.OpAdd, bytecode.OpSubtract:
				b, c := of(in.B), of(in.C)
				from = from.join(b, false).join(c, false)
				for r := range b {
					if _, both := c[r]; both {
						from[r] = true
					}
				}
			case bytecode.OpMultiply:
				from = from.join(of(in.B), factor(in.C)).join(of(in.C), factor(in.B))
			case bytecode.OpLshift, bytecode.OpPower:
				from = from.join(of(in.B), true)
			case bytecode.OpAnd, bytecode.OpOr, bytecode.OpXor, bytecode.OpRemainder:
				if of(in.B)[pastInt64] || of(in.C)[pastInt64] {
					from = flowsFrom{pastInt64: true}
				}
			}
		}
		if l.temporary(int(w.Reg)) {
			temps[w.Reg] = from
			continue
		}
		if len(from) == 0 {
			continue
		}
		if i := index(w.Reg); from[pastInt64] {
			large |= 1 << i
		}
		delete(from, pastInt64)
		all = append(all, assignment{w.Reg, from})
		for r := range from {
			index(r)
		}
		if len(regs) > maxGrowing {
			return nil
		}
	}
	// reach[i] has the registers whose values come to regs[i].
	reach := make([]uint64, len(regs))
	for _, a := range all {
		for r := range a.from {
			reach[index(a.to)] |= 1 << index(r)
		}
	}
	for k := range reach {
		for i := range reach {
			if reach[i]>>k&1 != 0 {
				reach[i] |= reach[k]
			}
		}
	}
	var grown uint64
	for _, a := range all {
		to := index(a.to)
		around, some := 0, false
		for r, multiplied := range a.from {
			if i := index(r); reach[i]>>to&1 != 0 {
				around, some = around+1, some || multiplied
			}
		}
		if some || around > 1 {
			grown |= 1 << to
		}
	}
	var out []int32
	for _, h := range l.hold {
		i := slices.Index(regs, int32(h.reg))
		if h.typ.Kind != KindInt || i < 0 {
			continue
		}
		if large>>i&1 != 0 {
			out = append(out, int32(h.reg))
			continue
		}
		for k := range regs {
			if grown>>k&1 != 0 && reach[i]>>k&1 != 0 && reach[k]>>i&1 != 0 {
				out = append(out, int32(h.reg))
				break
			}
		}
	}
	return out
}

// intConstant returns the int that register r has before the instruction pc,
// when the instruction before it in the code loads it.
func intConstant(f *Function, pc int, r int32) (int64, bool) {
	for at := pc - 1; at >= 0 && at >= pc-4; at-- {
		in := f.Code.Instrs[at]
		if target, _ := bytecode.ControlFlow(&in); target >= 0 {
			break
		}
		if _, writes := bytecode.RegEffects(f.Code, in); !slices.Contains(writes, r) {
			continue
		}
		switch in.Op {
		case bytecode.OpLoadInt:
			return int64(in.B), true
		case bytecode.OpLoadConst:
			if c := f.Code.Consts[in.B]; c.Kind == bytecode.ConstInt && c.Big == nil {
				return c.Int, true
			}
		}
		break
	}
	return 0, false
}
