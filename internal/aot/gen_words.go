package aot

import (
	"fmt"
	"math"
	"math/big"
	"math/bits"
	"slices"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file writes the arithmetic of hashes, random numbers and checksums, which
// is that of ints modulo a power of 2:
//
//	h ^= x & 255
//	h = (h * 0x100000001b3) & 0xFFFFFFFFFFFFFFFF
//
// One by one these are operations of ints of any size. Together they need only
// the low 64 bits of each: what a sum, a product or a shift to the left has
// above them has no part in the low bits of the next one, and the mask takes it
// away. So the code of such a run of instructions, a word block, has their
// values in uint64s, and has ints again after the last one, where all that is
// left is known exactly.
//
// An operand of which nothing is known is tested first. Where it is no int, the
// code goes on with the instructions one by one: a word block has no effects
// before its end.

// word is what is known of a value of a word block, whose low 64 bits the code
// has.
type word struct {
	width  int  // it is an int from 0 to 1<<width - 1, or -1
	signed bool // it is the int64 of these bits
}

func unsigned(width int) word { return word{width, width < 64} }

// exact reports whether the 64 bits say which int it is.
func (w word) exact() bool { return w.width >= 0 || w.signed }

// wordOp is an operation of a word block. Its value has the index of the
// operation in wordBlock.ops.
type wordOp struct {
	word
	// op is OpLoadConst for a constant, OpNop for a register at the start, reg
	// before the instruction b, and OpLoadGlobal for a variable of the module,
	// which the instruction b loads.
	op   bytecode.Op
	b, c int    // the operands, for an operation of two
	n    int64  // of a shift, how far
	bits uint64 // the constant
	reg  int32
}

// computed reports whether the value is the result of an operation.
func (op *wordOp) computed() bool {
	return op.op != bytecode.OpLoadConst && op.op != bytecode.OpNop && op.op != bytecode.OpLoadGlobal
}

// wordOut is a register that a word block gives a value: that of the operation
// value, of the type that the instruction at gives it.
type wordOut struct {
	reg       int32
	value, at int
}

// wordBlock is a run of instructions that is done with words.
type wordBlock struct {
	first, last int
	ops         []wordOp
	outs        []wordOut
	// whole is set when the code of the block does without the instructions: it
	// tests nothing.
	whole bool
}

// maxWordBlock is the most instructions of a word block.
const maxWordBlock = 48

// findWords finds the word blocks.
func (fg *funcGen) findWords() {
	fg.words, fg.wordEnds = map[int]*wordBlock{}, map[int]*wordBlock{}
	for pc := 0; pc < len(fg.co.Instrs); pc++ {
		if !fg.reach[pc] {
			continue
		}
		// An operand of any size is enough where the block only needs its low bits.
		b, exact := fg.wordBlock(pc, false), fg.wordBlock(pc, true)
		if b == nil || exact != nil && exact.last > b.last {
			b = exact
		}
		if b != nil {
			fg.words[pc], fg.wordEnds[b.last] = b, b
			pc = b.last
		}
	}
}

// wordBlock returns the longest word block that begins at pc, or nil. exact
// says that the operands of which nothing is known have to be ints from 0 to
// 1<<64 - 1.
func (fg *funcGen) wordBlock(pc int, exact bool) *wordBlock {
	b := &wordBlock{first: pc}
	regs := map[int32]int{}    // the value of each register
	globals := map[int32]int{} // and of each variable of the module, by its name
	written := map[int32]int{}
	var best *wordBlock
	arithmetic, masks, tests, spills := 0, 0, false, false
	add := func(op wordOp) int {
		b.ops = append(b.ops, op)
		return len(b.ops) - 1
	}
	// unknown is what is known of an object that is tested.
	unknown := func() word {
		tests = true
		if exact {
			return unsigned(64)
		}
		return word{-1, false}
	}
	// operand returns the value in register r before the instruction q.
	operand := func(q int, r int32) (int, bool) {
		if v, ok := regs[r]; ok {
			return v, true
		}
		w := word{-1, false}
		switch fg.fn.Instrs[q].In[r].Type.Kind {
		case KindInt:
			w.signed = true
		case KindBool:
			w = unsigned(1)
		case KindObject:
			w = unknown()
		default:
			return 0, false
		}
		v := add(wordOp{word: w, op: bytecode.OpNop, reg: r, b: q})
		regs[r] = v
		return v, true
	}
	for q := pc; q < len(fg.co.Instrs) && q < pc+maxWordBlock && fg.reach[q] && (q == pc || !fg.labels[q]); q++ {
		in, ti := fg.co.Instrs[q], fg.fn.Instrs[q]
		if ti.info.Class == opLeave || fg.loop == nil && ti.info.Class != opTyped {
			break
		}
		v, ok := 0, false
		op := binaryBase(in.Op)
		if w, bits, is := fg.wordConst(q); is {
			v, ok = add(wordOp{word: w, op: bytecode.OpLoadConst, bits: bits}), true
		} else if op == bytecode.OpMove {
			v, ok = operand(q, in.B)
		} else if op == bytecode.OpLoadGlobal && ti.Global != nil && ti.Global.Kind == GlobalVar && ti.Result.Kind == KindObject {
			if v, ok = globals[in.B]; !ok {
				v, ok = add(wordOp{word: unknown(), op: op, b: q}), true
				globals[in.B] = v
			}
		} else if op >= bytecode.OpAdd && op <= bytecode.OpXor {
			x, isInt := operand(q, in.B)
			y, too := operand(q, in.C)
			if isInt && too {
				if v, ok = b.apply(op, x, y); ok {
					arithmetic++
					if op != bytecode.OpAdd && op != bytecode.OpSubtract && op != bytecode.OpMultiply {
						masks++
					}
					spills = spills || !b.ops[v].exact()
				}
			}
		}
		if !ok || len(ti.info.Writes) != 1 || ti.info.Writes[0].Reg != in.A {
			break
		}
		regs[in.A], written[in.A] = v, q
		if arithmetic < 2 || masks == 0 || !tests && !spills || q+1 >= len(fg.co.Instrs) {
			continue
		}
		if outs, whole := fg.wordOuts(b, regs, written, q); outs != nil {
			best = &wordBlock{pc, q, slices.Clone(b.ops), outs, whole && !tests}
		}
	}
	return best
}

// wordOuts returns the registers with a value of b that the code after the
// instruction last needs, or nil when the words do not say which ints they
// have. whole reports whether they can have them without a test.
func (fg *funcGen) wordOuts(b *wordBlock, regs map[int32]int, written map[int32]int, last int) (outs []wordOut, whole bool) {
	live := fg.fn.Instrs[last+1].Live
	whole = true
	for r, at := range written {
		if fg.temporary(int(r)) && !slices.Contains(live, r) {
			continue
		}
		v := &b.ops[regs[r]]
		switch fg.fn.Instrs[at].info.Writes[0].Type.Kind {
		case KindInt:
			if !v.exact() {
				return nil, false
			}
			whole = whole && v.signed
		case KindObject:
			if !v.exact() {
				return nil, false
			}
		default:
			return nil, false
		}
		outs = append(outs, wordOut{r, regs[r], at})
	}
	slices.SortFunc(outs, func(a, b wordOut) int { return int(a.reg - b.reg) })
	return outs, whole
}

// wordConst returns the int that the instruction q loads.
func (fg *funcGen) wordConst(q int) (w word, bits uint64, ok bool) {
	c := fg.wideLoad(q)
	if c == nil {
		if k, loads := loadedConst(fg.co, fg.co.Instrs[q]); loads && k.Kind == bytecode.ConstInt && k.Big != nil {
			low := new(big.Int).And(k.Big, new(big.Int).SetUint64(math.MaxUint64)).Uint64()
			if k.Big.IsUint64() {
				return unsigned(64), low, true
			}
			return word{-1, false}, low, true
		}
		return word{}, 0, false
	}
	if c.Int < 0 {
		return word{-1, true}, uint64(c.Int), true
	}
	return unsigned(bitLen(c.Int)), uint64(c.Int), true
}

func bitLen(i int64) int { return bits.Len64(uint64(i)) }

// apply adds the operation op of the values x and y to b, and returns its value,
// and whether there is one.
func (b *wordBlock) apply(op bytecode.Op, x, y int) (int, bool) {
	p, q := &b.ops[x], &b.ops[y]
	r := wordOp{op: op, b: x, c: y, word: word{-1, false}}
	both := p.width >= 0 && q.width >= 0
	switch op {
	case bytecode.OpAdd:
		if w := max(p.width, q.width) + 1; both && w <= 64 {
			r.word = unsigned(w)
		}
	case bytecode.OpMultiply:
		if w := p.width + q.width; both && w <= 64 {
			r.word = unsigned(w)
		}
	case bytecode.OpSubtract:
		r.signed = both && max(p.width, q.width) < 64
	case bytecode.OpAnd:
		switch {
		case both:
			r.word = unsigned(min(p.width, q.width))
		case p.width >= 0:
			r.word = unsigned(p.width)
		case q.width >= 0:
			r.word = unsigned(q.width)
		default:
			r.signed = p.signed && q.signed
		}
	case bytecode.OpOr, bytecode.OpXor:
		if both {
			r.word = unsigned(max(p.width, q.width))
		} else {
			r.signed = p.signed && q.signed
		}
	case bytecode.OpLshift, bytecode.OpRshift:
		if q.op != bytecode.OpLoadConst || q.bits > 63 {
			return 0, false
		}
		r.n = int64(q.bits)
		if op == bytecode.OpLshift {
			if w := p.width + int(r.n); p.width >= 0 && w <= 64 {
				r.word = unsigned(w)
			}
			break
		}
		switch {
		case p.width >= 0:
			r.word = unsigned(max(p.width-int(r.n), 0))
		case p.signed:
			r.signed = true
		default:
			return 0, false // the bits above are needed
		}
	default:
		return 0, false
	}
	b.ops = append(b.ops, r)
	return len(b.ops) - 1, true
}

// wordResult returns the range of the int that b gives register r, and whether
// it gives it one.
func (b *wordBlock) wordResult(r int32) (intRange, bool) {
	for _, o := range b.outs {
		if o.reg != r {
			continue
		}
		if w := b.ops[o.value].width; w >= 0 && w < 63 {
			return intRange{0, 1<<w - 1}, true
		} else if w >= 0 {
			return intRange{0, math.MaxInt64}, true
		}
		return anyInt, true
	}
	return intRange{}, false
}

// writeWords writes the code of the word block b.
func (fg *funcGen) writeWords(b *wordBlock) {
	slow := fmt.Sprintf("goto n%d", b.first)
	if !b.whole && fg.g.opts.ForceStops {
		fg.line("if aotForced() {\n%s\n}", slow)
	}
	names := make([]string, len(b.ops))
	used := make([]bool, len(b.ops))
	// Go computes a constant expression exactly, and refuses one past the
	// type: the constants that are converted, or that meet no variable, are in
	// variables.
	held := make([]bool, len(b.ops))
	for _, o := range b.outs {
		used[o.value], held[o.value] = true, true
	}
	isConst := func(i int) bool { return b.ops[i].op == bytecode.OpLoadConst }
	for i := len(b.ops) - 1; i >= 0; i-- {
		if op := &b.ops[i]; used[i] && op.computed() {
			used[op.b], used[op.c] = true, true
			if isShift := op.op == bytecode.OpLshift || op.op == bytecode.OpRshift; isShift || isConst(int(op.c)) {
				held[op.b] = true
			}
		}
	}
	// The tests of the operands come first, and all of them are made: one that
	// has no part in the result has to be an int as well.
	for i := range b.ops {
		op := &b.ops[i]
		if op.op != bytecode.OpNop && op.op != bytecode.OpLoadGlobal {
			continue
		}
		q, r := op.b, int(op.reg)
		value := ""
		if op.op == bytecode.OpLoadGlobal {
			value = fg.globalOf(q, slow)
		} else if k := fg.kind(q, r); k == KindInt || k == KindBool {
			if used[i] {
				names[i] = "uint64(" + fg.intOf(q, r) + ")"
			}
			if slices.ContainsFunc(b.outs, func(o wordOut) bool { return o.value == i }) {
				// Another register gets it, maybe after this one has a new value.
				x := fg.temp("uint64")
				fg.line("%s = %s", x, names[i])
				names[i] = x
			}
			continue
		} else {
			value = fg.box(q, r)
		}
		names[i] = fg.temp("uint64")
		get := "Word"
		if op.width < 0 {
			get = "LowWord"
		}
		fg.line("%s, %s = aotrt.%s(%s)\nif !ok {\n%s\n}", names[i], fg.scratch("ok"), get, value, slow)
	}
	for i := range b.ops {
		op := &b.ops[i]
		if !used[i] || op.op != bytecode.OpLoadConst && !op.computed() {
			continue
		}
		if op.op == bytecode.OpLoadConst {
			names[i] = fmt.Sprintf("uint64(%#x)", op.bits)
			if held[i] {
				x := fg.temp("uint64")
				fg.line("%s = %s", x, names[i])
				names[i] = x
			}
			continue
		}
		x, y := names[op.b], names[op.c]
		e := ""
		switch op.op {
		case bytecode.OpAdd:
			e = x + " + " + y
		case bytecode.OpSubtract:
			e = x + " - " + y
		case bytecode.OpMultiply:
			e = x + " * " + y
		case bytecode.OpAnd:
			e = x + " & " + y
		case bytecode.OpOr:
			e = x + " | " + y
		case bytecode.OpXor:
			e = x + " ^ " + y
		case bytecode.OpLshift:
			e = fmt.Sprintf("%s << %d", x, op.n)
		case bytecode.OpRshift:
			if e = fmt.Sprintf("%s >> %d", x, op.n); b.ops[op.b].width < 0 {
				e = fmt.Sprintf("uint64(int64(%s) >> %d)", x, op.n)
			}
		}
		names[i] = fg.temp("uint64")
		fg.line("%s = %s", names[i], e)
	}
	for _, o := range b.outs {
		if v := &b.ops[o.value]; fg.fn.Instrs[o.at].info.Writes[0].Type.Kind == KindInt && !v.signed {
			fg.line("if int64(%s) < 0 {\n%s\n}", names[o.value], slow)
		}
	}
	for _, o := range b.outs {
		x := names[o.value]
		if fg.fn.Instrs[o.at].info.Writes[0].Type.Kind == KindInt {
			fg.assign(int(o.reg), KindInt, "int64("+x+")")
		} else if b.ops[o.value].signed {
			fg.assign(int(o.reg), KindObject, "aotrt.Int(int64("+x+"))")
		} else {
			fg.assign(int(o.reg), KindObject, "aotrt.Uint("+x+")")
		}
	}
	fg.movesOn(b.last)
	if !b.whole {
		fg.line("goto e%d\nn%d:", b.last, b.first)
		fg.joined[b.last] = true
	}
}

// movesOn writes the moves from the instruction pc to the next one.
func (fg *funcGen) movesOn(pc int) {
	if fg.loop != nil {
		fg.loopMoves(pc)
	} else if m := fg.moves(pc, pc+1); m != "" {
		fg.body.WriteString(m)
	}
}

// globalOf writes the load of the variable of the module at pc, and returns its
// value. Where the code has to do more for it, it goes to slow.
func (fg *funcGen) globalOf(pc int, slow string) string {
	in := fg.co.Instrs[pc]
	if !fg.framed() {
		return fg.variable(nil, fg.co.Names[in.B]).value()
	}
	v := fg.scratch("v")
	fg.line("%s, %s = aotrt.LoadGlobal(ts, f, %d, %d)\nif !ok {\n%s\n}", v, fg.scratch("ok"), pc, in.B, slow)
	return v
}
