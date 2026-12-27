package aot

import (
	"bytes"
	"fmt"
	"math"
	"math/bits"
	"slices"
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file has the emitters of rules_core.go: the operations on numbers,
// iteration, and the calls.

func emitNop(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error { return nil }

func emitConst(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	c, ok := loadedConst(fg.co, in)
	if !ok {
		return fmt.Errorf("the common constant %d", in.B)
	}
	if c.Kind == bytecode.ConstInt && c.Big != nil {
		// The condition keeps the code after the stop reachable for vet.
		fg.stopIf(StopIntOverflow, "true", pc)
		fg.assign(int(in.A), KindInt, "0")
		return nil
	}
	return fg.loadConst(int(in.A), c)
}

func emitCheckFast(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	switch fg.slot(pc, int(in.A)).Binding {
	case MaybeSet:
		fg.stopIf(StopUnbound, "!"+fg.use(fg.flagName(int(in.A)), "bool"), pc)
	case Unset:
		fg.stopNow(StopUnbound, pc)
	}
	return nil
}

func emitLoadGlobal(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	// A kind that a newer picker resolves is an error, not wrong code.
	ti := fg.fn.Instrs[pc]
	switch g := ti.Global; {
	case g == nil:
		return fmt.Errorf("a global with no resolution")
	case g.Kind != GlobalFunc && g.Kind != GlobalMath && g.Kind != GlobalMathFunc && g.Kind != GlobalModule && g.Kind != GlobalBuiltin && g.Kind != GlobalClass:
		return fmt.Errorf("the global %s of kind %s", g.Name, g.Kind)
	case g.Kind == GlobalModule && (g.Module == nil || ti.Result.Kind != KindModule):
		return fmt.Errorf("the global %s of a module with no module", g.Name)
	case g.interpreted():
		// The code only hands it on, whatever the name holds.
		fg.line("%s, %s = aotrt.LoadGlobal(ts, f, %d, %d)", fg.scratch("v"), fg.scratch("ok"), pc, in.B)
		fg.stopIf(StopGlobal, "!ok", pc)
		fg.assign(int(in.A), KindFunc, "v")
		return nil
	}
	return fg.loadName(pc, int(in.A), StopGlobal)
}

func emitLoadMethod(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	if k := fg.kind(pc, int(in.B)); k != KindMathModule && k != KindModule {
		return fmt.Errorf("an attribute of %s", k)
	}
	return fg.loadName(pc, int(in.A), StopGlobal)
}

func emitNot(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	B := int(in.B)
	var e string
	switch k := fg.kind(pc, B); {
	case k == KindNone:
		e = "true"
	case k == KindBool:
		e = "!" + fg.data(pc, B)
	case isSized(k):
		e = fg.lenOf(pc, B) + " == 0"
	default:
		e = fg.data(pc, B) + " == 0"
	}
	fg.assign(int(in.A), KindBool, e)
	return nil
}

func emitIs(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	B, C := int(in.B), int(in.C)
	lk, rk := fg.kind(pc, B), fg.kind(pc, C)
	var e string
	switch {
	case lk.IsAny() || rk.IsAny():
		if in.Op == bytecode.OpIsNot {
			e = "!"
		}
		switch {
		case rk == KindNone:
			e += "aotrt.IsNone(" + fg.box(pc, B) + ")"
		case lk == KindNone:
			e += "aotrt.IsNone(" + fg.box(pc, C) + ")"
		default:
			e += "aotrt.Is(" + fg.box(pc, B) + ", " + fg.box(pc, C) + ")"
		}
	case lk == KindNone || rk == KindNone:
		e = strconv.FormatBool((lk == rk) == (in.Op == bytecode.OpIs))
	case lk == KindBool && rk == KindBool:
		goOp := "=="
		if in.Op == bytecode.OpIsNot {
			goOp = "!="
		}
		e = fg.data(pc, B) + " " + goOp + " " + fg.data(pc, C)
	default:
		return fmt.Errorf("an identity of %s and %s", lk, rk)
	}
	fg.assign(int(in.A), KindBool, e)
	return nil
}

func emitJump(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	fg.line("%s", fg.goTo(pc, int(in.A)))
	return nil
}

func emitJumpBackward(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	if !fg.framed() {
		fg.stopIf(StopLoopPending, "aotrt.Breaker(ts)", pc)
		fg.line("%s", fg.goTo(pc, int(in.A)))
		return nil
	}
	// The check of the eval breaker of JumpBackward, whose pending
	// work the compiled code does, then jumps. There is no step budget
	// to count the step of (StopPendingBreaker). The work goes on at
	// r<pc>, the jump, so that the loop's header has one back edge,
	// the form in which the Go compiler finds the loop's induction
	// variables (their bounds take overflow and sign tests out of the
	// loop).
	fg.line("if aotrt.Breaker(ts) {\ngoto p%d\n}\nr%d:", pc, pc)
	fg.line("%s", fg.goTo(pc, int(in.A)))
	fmt.Fprintf(&fg.tail, "p%d:\n", pc)
	fg.pendingWork(pc, pc, int(in.A), fmt.Sprintf("r%d", pc), nil)
	return nil
}

func emitJumpIf(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	A, B := int(in.A), int(in.B)
	if B == pc+1 {
		// A jump to the next instruction.
		return nil
	}
	if fg.kind(pc, A) == KindNone {
		if in.Op == bytecode.OpJumpIfFalse {
			fg.line("%s", fg.goTo(pc, B))
		}
		return nil
	}
	cond := fg.truth(pc, A)
	if in.Op == bytecode.OpJumpIfFalse {
		cond = "!(" + cond + ")"
	}
	fg.line("if %s {\n%s\n}", cond, fg.goTo(pc, B))
	return nil
}

func emitJumpIfNone(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	A, B := int(in.A), int(in.B)
	k := fg.kind(pc, A)
	switch {
	case B == pc+1:
	case k.IsAny() && in.Op == bytecode.OpJumpIfNone:
		fg.line("if aotrt.IsNone(%s) {\n%s\n}", fg.box(pc, A), fg.goTo(pc, B))
		fg.narrow(pc, info.NextIs)
	case k.IsAny():
		fg.line("if !aotrt.IsNone(%s) {", fg.box(pc, A))
		fg.narrow(pc, info.TakenIs)
		fg.line("%s\n}", fg.goTo(pc, B))
	case (k == KindNone) == (in.Op == bytecode.OpJumpIfNone):
		fg.line("%s", fg.goTo(pc, B))
	}
	return nil
}

// narrow tests that the objects in the registers of is have the types there,
// which the instruction pc expects them to have where the code goes on, and
// holds them as these types are held.
func (fg *funcGen) narrow(pc int, is []regType) {
	for _, w := range is {
		if r := int(w.Reg); fg.kind(pc, r).IsAny() && !w.Type.Kind.IsAny() && w.Type.Kind != KindNone {
			fg.assign(r, w.Type.Kind, fg.unbox(StopOperand, pc, w.Type, fg.box(pc, r)))
		}
	}
}

func emitGetIter(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	A, B := int(in.A), int(in.B)
	if k := fg.kind(pc, B); k == KindList || k == KindTuple {
		// list_iter, tuple_iter: the iterator at the first item.
		it := fg.fn.Instrs[pc].Result.Kind
		fg.line("%s, %s = %s, 0", fg.declare(tempName(A, it, "sq"), "aotrt.Value"), fg.declare(tempName(A, it, "ix"), "int64"), fg.regVar(B, k))
		return nil
	}
	lo, hi, st := fg.use(tempName(B, KindRange, "lo"), "int64"), fg.use(tempName(B, KindRange, "hi"), "int64"), fg.use(tempName(B, KindRange, "st"), "int64")
	fg.line("%s, %s = aotrt.RangeIterLength(%s, %s, %s)", fg.scratch("xi"), fg.scratch("ok"), lo, hi, st)
	fg.stopIf(StopLongRange, "!ok", pc)
	fg.line("%s, %s, %s = %s, %s, xi", fg.declare(tempName(A, KindRangeIter, "nx"), "int64"), fg.declare(tempName(A, KindRangeIter, "sp"), "int64"),
		fg.declare(tempName(A, KindRangeIter, "ln"), "int64"), lo, st)
	return nil
}

func emitForIter(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	A, B, C := int(in.A), int(in.B), int(in.C)
	if k := fg.kind(pc, B); k == KindListIter || k == KindTupleIter {
		fg.forIterSeq(pc, A, B, C, k)
		return nil
	}
	nx, sp, ln := fg.use(tempName(B, KindRangeIter, "nx"), "int64"), fg.use(tempName(B, KindRangeIter, "sp"), "int64"), fg.use(tempName(B, KindRangeIter, "ln"), "int64")
	fg.line("if %s <= 0 {\n%s\n}", ln, fg.goTo(pc, C))
	fg.assign(A, KindInt, nx)
	fg.line("%s += %s", nx, sp)
	fg.line("%s--", ln)
	return nil
}

func emitReturn(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	if !fg.framed() && slices.Contains(info.Stops, StopOperator) {
		// The caller takes the result of a frameless method for that of the
		// operator.
		fg.stopIf(StopOperator, fmt.Sprintf("aotrt.IsNotImplemented(%s)", fg.box(pc, int(in.A))), pc)
	}
	fg.ret(pc, int(in.A))
	return nil
}

// forIterSeq writes the ForIter A = next(B) of a list or tuple iterator
// (of kind k) that jumps to C at its end: the interpreter's step of
// list_iterator and tuple_iterator (the list's length is read at each
// item, as the list may have changed), and the test of the item
// (StopItemType, before the step: the iterator is written back at the
// item, which the interpreter's ForIter then takes). At the end the
// iterator is exhausted (index -1), as the interpreter's step leaves it.
func (fg *funcGen) forIterSeq(pc, A, B, C int, k Kind) {
	seq, index := fg.iterVars(B, k)
	t := fg.fn.Instrs[pc].Result
	v, items := fg.temp("aotrt.Value"), fg.temp("[]aotrt.Value")
	fg.line("%s = aotrt.%sItems(%s)", items, seqName(k), seq)
	fg.line("if uint64(%s) >= uint64(len(%s)) {\n%s = -1\n%s\n}", index, items, index, fg.goTo(pc, C))
	fg.line("%s = %s[%s]", v, items, index)
	x := fg.unbox(StopItemType, pc, t, v)
	fg.line("%s++", index)
	fg.assign(A, t.Kind, x)
}

// move writes Move A = B.
func (fg *funcGen) move(pc, A, B int) {
	k := fg.kind(pc, B)
	switch {
	case A == B || k.isStatic() && !fg.kept[A]:
		return
	case k.isStatic():
		fg.assign(A, k, fg.object(pc, B, k))
		return
	}
	if vars := layouts[k].vars; len(vars) > 1 {
		for _, v := range vars {
			fg.line("%s = %s", fg.declare(tempName(A, k, v.suffix), v.typ), fg.partVar(B, k, v.suffix))
		}
		return
	}
	expr := ""
	if len(layouts[k].vars) == 1 {
		expr = fg.regVar(B, k)
	}
	fg.assign(A, k, expr)
}

// loadConst writes LoadConst A = c.
func (fg *funcGen) loadConst(A int, c bytecode.Const) error {
	switch c.Kind {
	case bytecode.ConstNone:
		fg.assign(A, KindNone, "")
	case bytecode.ConstBool:
		fg.assign(A, KindBool, strconv.FormatBool(c.Bool))
	case bytecode.ConstInt:
		if c.Big != nil {
			return fmt.Errorf("an int constant past int64")
		}
		fg.assign(A, KindInt, strconv.FormatInt(c.Int, 10))
	case bytecode.ConstFloat:
		fg.assign(A, KindFloat, fg.floatLit(c.Float))
	default:
		return fmt.Errorf("a constant of kind %d", c.Kind)
	}
	return nil
}

// floatLit returns the Go expression of the float x, with its bits: a
// decimal literal that converts to x for a positive zero and a normal
// number, math.Float64frombits otherwise.
func (fg *funcGen) floatLit(x float64) string {
	if x == 0 && !math.Signbit(x) || !math.IsInf(x, 0) && !math.IsNaN(x) && math.Abs(x) >= 0x1p-1022 {
		s := strconv.FormatFloat(x, 'g', -1, 64)
		if !strings.ContainsAny(s, ".e") {
			s += ".0"
		}
		return s
	}
	fg.g.useMath = true
	return fmt.Sprintf("math.Float64frombits(0x%016x)", math.Float64bits(x))
}

// emitUnary writes Negative, Intrinsic1 (+x) and Invert.
func emitUnary(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	op, A, B, res := in.Op, int(in.A), int(in.B), fg.fn.Instrs[pc].Result.Kind
	k := fg.kind(pc, B)
	switch {
	case op == bytecode.OpInvert && k == KindInt:
		fg.assign(A, KindInt, "^"+fg.data(pc, B))
	case k == KindFloat && op == bytecode.OpNegative:
		fg.assign(A, KindFloat, "-"+fg.data(pc, B))
	case k == KindFloat && op == bytecode.OpIntrinsic1:
		fg.assign(A, KindFloat, fg.data(pc, B))
	case k == KindInt && op == bytecode.OpNegative && fg.rangeOf(pc, B).lo > math.MinInt64:
		fg.assign(A, KindInt, "-"+fg.data(pc, B))
	case k == KindInt && op == bytecode.OpNegative:
		fg.line("%s, %s = aotrt.NegInt(%s)", fg.scratch("xi"), fg.scratch("ok"), fg.data(pc, B))
		fg.stopIf(StopIntOverflow, "!ok", pc)
		fg.assign(A, KindInt, "xi")
	case k == KindInt && op == bytecode.OpIntrinsic1:
		fg.assign(A, KindInt, fg.data(pc, B))
	case k == KindBool && op == bytecode.OpNegative:
		fg.assign(A, KindInt, "-"+fg.intOf(pc, B))
	case k == KindBool && op == bytecode.OpIntrinsic1:
		fg.assign(A, KindInt, fg.intOf(pc, B))
	default:
		return fmt.Errorf("%s of %s", op, k)
	}
	if res != KindInt && res != KindFloat {
		return fmt.Errorf("%s of %s gives %s", op, k, res)
	}
	return nil
}

// emitBinary writes the binary operations, and the in-place ones, which are
// the same for numbers.
func emitBinary(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	op, A, B, C, res := binaryBase(in.Op), int(in.A), int(in.B), int(in.C), fg.fn.Instrs[pc].Result.Kind
	lk, rk := fg.kind(pc, B), fg.kind(pc, C)
	switch res {
	case KindFloat:
		if op == bytecode.OpTrueDivide && lk != KindFloat && rk != KindFloat {
			// int / int: the quotient of the doubles, where both convert
			// exactly (long_true_divide's fast path).
			a, b := fg.intOf(pc, B), fg.intOf(pc, C)
			fg.zeroDivisor(pc, C)
			var wide []string
			exact := intRange{-1 << 53, 1 << 53}
			if !fg.rangeOf(pc, B).within(exact) {
				wide = append(wide, "!aotrt.Exact53("+a+")")
			}
			if !fg.rangeOf(pc, C).within(exact) {
				wide = append(wide, "!aotrt.Exact53("+b+")")
			}
			if len(wide) > 0 {
				fg.stopIf(StopWideDivide, strings.Join(wide, " || "), pc)
			}
			fg.assign(A, KindFloat, fmt.Sprintf("float64(float64(%s) / float64(%s))", a, b))
			return nil
		}
		a, b := fg.floatOf(pc, B), fg.floatOf(pc, C)
		nans := slices.Contains(info.Stops, StopNaN)
		nan2 := fmt.Sprintf("%s != %s && %s != %s", a, a, b, b)
		xf := fg.scratch("xf")
		switch op {
		case bytecode.OpAdd, bytecode.OpSubtract, bytecode.OpMultiply, bytecode.OpTrueDivide:
			if op == bytecode.OpTrueDivide {
				fg.stopIf(StopZeroDivisor, fg.isZero(pc, C), pc)
			}
			switch op {
			case bytecode.OpAdd:
				fg.line("%s = %s + %s", xf, a, b)
			case bytecode.OpSubtract:
				fg.line("%s = %s - %s", xf, a, b)
			case bytecode.OpMultiply:
				// Converted, so that Go fuses it with no addition.
				fg.line("%s = float64(%s * %s)", xf, a, b)
			case bytecode.OpTrueDivide:
				// A quotient by a power of two is a product to Go.
				fg.line("%s = float64(%s / %s)", xf, a, b)
			}
			if cond := xf + " != " + xf; nans {
				if op == bytecode.OpAdd || op == bytecode.OpSubtract {
					cond += " && " + nan2
				}
				fg.stopIf(StopNaN, cond, pc)
			}
		case bytecode.OpFloorDivide, bytecode.OpRemainder:
			fg.stopIf(StopZeroDivisor, fg.isZero(pc, C), pc)
			if nans {
				fg.stopIf(StopNaN, nan2, pc)
			}
			name := "FloatFloorDiv"
			if op == bytecode.OpRemainder {
				name = "FloatRem"
			}
			fg.line("%s, _ = aotrt.%s(%s, %s)", xf, name, a, b)
		case bytecode.OpPower:
			if nans {
				fg.stopIf(StopNaN, nan2, pc)
			}
			fg.line("%s, %s = aotrt.FloatPow(%s, %s)", xf, fg.scratch("ok"), a, b)
			fg.stopIf(StopFloatPow, "!ok", pc)
		default:
			return fmt.Errorf("%s of %s and %s", op, lk, rk)
		}
		fg.assign(A, KindFloat, "xf")
	case KindInt:
		a, b := fg.intOf(pc, B), fg.intOf(pc, C)
		x, y, xi := fg.rangeOf(pc, B), fg.rangeOf(pc, C), fg.scratch("xi")
		switch op {
		case bytecode.OpAdd, bytecode.OpSubtract:
			fg.addInts(pc, op, a, b, x, y)
		case bytecode.OpMultiply:
			fg.mulInts(pc, a, b, x, y)
		case bytecode.OpFloorDivide:
			fg.zeroDivisor(pc, C)
			switch {
			case y.isPowerOf2():
				fg.line("%s = %s >> %d", xi, a, bits.TrailingZeros64(uint64(y.lo)))
			case x.lo >= 0 && y.lo > 0:
				fg.line("%s = int64(uint64(%s) / uint64(%s))", xi, a, b)
			default:
				fg.line("%s, %s = aotrt.FloorDivInt(%s, %s)", xi, fg.scratch("ok"), a, b)
				fg.stopIf(StopIntOverflow, "!ok", pc)
			}
		case bytecode.OpRemainder:
			fg.zeroDivisor(pc, C)
			switch {
			case y.isPowerOf2():
				fg.line("%s = %s & %d", xi, a, y.lo-1)
			case x.lo >= 0 && y.lo > 0:
				fg.line("%s = int64(uint64(%s) %% uint64(%s))", xi, a, b)
			case y.lo > 0:
				fg.line("%s = aotrt.ModPositive(%s, %s)", xi, a, b)
			default:
				fg.line("%s = aotrt.ModInt(%s, %s)", xi, a, b)
			}
		case bytecode.OpPower:
			fg.stopIf(StopNegativeExponent, b+" < 0", pc)
			fg.line("%s, %s = aotrt.PowInt(%s, %s)", xi, fg.scratch("ok"), a, b)
			fg.stopIf(StopIntOverflow, "!ok", pc)
		case bytecode.OpLshift:
			fg.negativeShift(pc, b, y)
			_, wide := x.shiftedLeft(y)
			switch {
			case y.hi <= 62 && !wide.any():
				fg.line("%s = %s << (uint64(%s) & 63)", xi, a, b)
			case x.constant() && x.lo > 0:
				fg.stopIf(StopIntOverflow, fmt.Sprintf("%s >= %d", b, 64-bits.Len64(uint64(x.lo))), pc)
				fg.line("%s = %s << (uint64(%s) & 63)", xi, a, b)
			default:
				fg.line("%s, %s = aotrt.LshiftInt(%s, %s)", xi, fg.scratch("ok"), a, b)
				fg.stopIf(StopIntOverflow, "!ok", pc)
			}
		case bytecode.OpRshift:
			fg.negativeShift(pc, b, y)
			if y.hi <= 63 {
				fg.line("%s = %s >> (uint64(%s) & 63)", xi, a, b)
			} else {
				fg.line("%s = aotrt.RshiftInt(%s, %s)", xi, a, b)
			}
		case bytecode.OpAnd:
			fg.line("%s = %s & %s", xi, a, b)
		case bytecode.OpOr:
			fg.line("%s = %s | %s", xi, a, b)
		case bytecode.OpXor:
			fg.line("%s = %s ^ %s", xi, a, b)
		default:
			return fmt.Errorf("%s of %s and %s", op, lk, rk)
		}
		fg.assign(A, KindInt, "xi")
	case KindBool:
		a, b := fg.data(pc, B), fg.data(pc, C)
		var e string
		switch op {
		case bytecode.OpAnd:
			e = a + " && " + b
		case bytecode.OpOr:
			e = a + " || " + b
		case bytecode.OpXor:
			e = a + " != " + b
		default:
			return fmt.Errorf("%s of %s and %s", op, lk, rk)
		}
		fg.assign(A, KindBool, e)
	default:
		return fmt.Errorf("%s gives %s", op, res)
	}
	return nil
}

// isPowerOf2 reports whether the range has one int, which is a power of 2.
func (a intRange) isPowerOf2() bool { return a.constant() && a.lo > 0 && a.lo&(a.lo-1) == 0 }

// zeroDivisor writes the stop before the division at pc by a zero in register C.
func (fg *funcGen) zeroDivisor(pc, C int) {
	if y := fg.rangeOf(pc, C); fg.kind(pc, C) != KindInt || y.lo <= 0 && y.hi >= 0 {
		fg.stopIf(StopZeroDivisor, fg.isZero(pc, C), pc)
	}
}

// negativeShift writes the stop before the shift at pc by b, whose range is y.
func (fg *funcGen) negativeShift(pc int, b string, y intRange) {
	if y.lo < 0 {
		fg.stopIf(StopNegativeShift, b+" < 0", pc)
	}
}

// addInts writes the sum or the difference xi of the ints a and b, whose ranges
// are x and y.
func (fg *funcGen) addInts(pc int, op bytecode.Op, a, b string, x, y intRange) {
	xi, goOp, name := fg.scratch("xi"), "+", "AddInt"
	_, wide := x.plus(y)
	// A result that is too wide is on the wrong side: of a when it is known
	// which one it has to be on, and of b for a sum.
	up, down := y.lo >= 0, y.hi <= 0
	if op == bytecode.OpSubtract {
		goOp, name = "-", "SubInt"
		_, wide = x.minus(y)
		up, down = down, up
	}
	wrong := ""
	switch {
	case !wide.any():
	case x.lo >= 0 && up:
		wrong = xi + " < 0"
	case up:
		wrong = xi + " < " + a
	case down:
		wrong = xi + " > " + a
	case op == bytecode.OpAdd && x.lo >= 0:
		wrong = xi + " < " + b
	case op == bytecode.OpAdd && x.hi <= 0:
		wrong = xi + " > " + b
	default:
		fg.line("%s, %s = aotrt.%s(%s, %s)", xi, fg.scratch("ok"), name, a, b)
		fg.stopIf(StopIntOverflow, "!ok", pc)
		return
	}
	fg.line("%s = %s %s %s", xi, a, goOp, b)
	if wrong != "" {
		fg.stopIf(StopIntOverflow, wrong, pc)
	}
}

// mulInts writes the product xi of the ints a and b, whose ranges are x and y.
func (fg *funcGen) mulInts(pc int, a, b string, x, y intRange) {
	xi := fg.scratch("xi")
	_, wide := x.times(y)
	other, ox, c := a, x, y
	if x.constant() {
		other, ox, c = b, y, x
	}
	switch {
	case !wide.any():
		fg.line("%s = %s * %s", xi, a, b)
	case c.constant() && c.lo > 1 && ox.lo >= 0:
		fg.line("%s = %s * %s", xi, a, b)
		fg.stopIf(StopIntOverflow, fmt.Sprintf("%s > %d", other, math.MaxInt64/c.lo), pc)
	case c.constant() && c.lo > 1 && c.lo < 1<<16:
		// One test of the other operand: that it is no wider than the constant
		// allows. A limit of few bits is one instruction less, and the interpreter
		// does the products that are only just past it.
		limit := math.MaxInt64 / c.lo
		limit &^= 1<<(bits.Len64(uint64(limit))-14) - 1
		fg.line("%s = %s * %s", xi, a, b)
		fg.stopIf(StopIntOverflow, fmt.Sprintf("uint64(%s+%d) > %d", other, limit, 2*limit), pc)
	default:
		name := "MulInt"
		if x.lo >= 0 && y.lo >= 0 {
			name = "MulPositive"
		}
		fg.line("%s, %s = aotrt.%s(%s, %s)", xi, fg.scratch("ok"), name, a, b)
		fg.stopIf(StopIntOverflow, "!ok", pc)
	}
}

// compareOps are the Go operators and the aotrt constants of the
// comparisons, and the reflection of each.
var compareOps = map[bytecode.Op]struct {
	goOp, cmp string
	reflected bytecode.Op
}{
	bytecode.OpLt: {"<", "CmpLt", bytecode.OpGt},
	bytecode.OpLe: {"<=", "CmpLe", bytecode.OpGe},
	bytecode.OpGt: {">", "CmpGt", bytecode.OpLt},
	bytecode.OpGe: {">=", "CmpGe", bytecode.OpLe},
	bytecode.OpEq: {"==", "CmpEq", bytecode.OpEq},
	bytecode.OpNe: {"!=", "CmpNe", bytecode.OpNe},
}

// emitCompare writes the comparisons.
func emitCompare(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	op, A, B, C := in.Op, int(in.A), int(in.B), int(in.C)
	lk, rk := fg.kind(pc, B), fg.kind(pc, C)
	cop := compareOps[op]
	switch {
	case lk == KindNone || rk == KindNone:
		if op != bytecode.OpEq && op != bytecode.OpNe {
			return fmt.Errorf("%s of %s and %s", op, lk, rk)
		}
		// PyObject_RichCompare, which counts the C recursion; None equals
		// only None (object's identity).
		fg.compareRoom(pc)
		fg.assign(A, KindBool, strconv.FormatBool((lk == rk) == (op == bytecode.OpEq)))
	case lk == KindBool || rk == KindBool:
		// PyObject_RichCompare too (a bool is not an exact int):
		// long_richcompare, or float_richcompare of a float and 0 or 1.
		fg.compareRoom(pc)
		if lk == KindFloat || rk == KindFloat {
			fg.assign(A, KindBool, fg.floatOf(pc, B)+" "+cop.goOp+" "+fg.floatOf(pc, C))
		} else {
			fg.assign(A, KindBool, fg.intOf(pc, B)+" "+cop.goOp+" "+fg.intOf(pc, C))
		}
	case lk == rk:
		fg.assign(A, KindBool, fg.data(pc, B)+" "+cop.goOp+" "+fg.data(pc, C))
	default:
		// A float and an int: float_richcompare, of the float and the int
		// with the operator reflected when the int is on the left. Its
		// comparison of the doubles is exact for an int of at most 48
		// bits or a float that is not finite; otherwise the runtime calls
		// it.
		x, i := fg.data(pc, B), fg.data(pc, C)
		e := x + " " + cop.goOp + " float64(" + i + ")"
		fop := op
		if lk == KindInt {
			x, i = i, x
			e = "float64(" + i + ") " + cop.goOp + " " + x
			fop = cop.reflected
		}
		if r := fg.rangeOf(pc, B); lk == KindInt && r.within(intRange{-1<<48 + 1, 1<<48 - 1}) {
			fg.assign(A, KindBool, e)
			return nil
		} else if r := fg.rangeOf(pc, C); rk == KindInt && r.within(intRange{-1<<48 + 1, 1<<48 - 1}) {
			fg.assign(A, KindBool, e)
			return nil
		}
		xb := fg.scratch("xb")
		fg.line("if aotrt.Small48(%s) || !aotrt.Finite(%s) {\n%s = %s\n} else {\n%s = aotrt.CompareFloatInt(ts, %s, %s, aotrt.%s)\n}",
			i, x, xb, e, xb, x, i, compareOps[fop].cmp)
		fg.assign(A, KindBool, "xb")
	}
	return nil
}

// compareRoom writes the stop before the comparison at pc where the C
// recursion has no room for it.
func (fg *funcGen) compareRoom(pc int) {
	fg.stopIf(StopCRecursion, "!aotrt.CompareRoom(ts)", pc)
}

// callOf returns the target of the Call in at pc and the registers of its
// arguments.
func (fg *funcGen) callOf(pc int, in bytecode.Instr) (*Call, []int, error) {
	call := fg.fn.Instrs[pc].Call
	if call == nil || call.explicit() != int(in.C) {
		return nil, nil, fmt.Errorf("no call target")
	}
	args := make([]int, in.C)
	for i := range args {
		args[i] = int(in.B) + 2 + i
	}
	return call, args, nil
}

// mathConst is the aotrt constant of the math function name.
func mathConst(name string) string {
	return "aotrt.Math" + strings.ToUpper(name[:1]) + name[1:]
}

// emitCallMath writes the call of a function of the math module.
func emitCallMath(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	call, args, err := fg.callOf(pc, in)
	if err != nil {
		return err
	}
	fg.resultWaits(in)
	if err := fg.callMath(pc, int(in.A), args, call); err != nil {
		return err
	}
	if fg.framed() {
		fg.pendingAfter(pc)
	}
	return nil
}

func (fg *funcGen) callMath(pc, A int, args []int, call *Call) error {
	m, mf := mathConst(call.Name), mathFuncs[call.Name]
	if mf == nil || len(args) != mf.NArgs {
		return fmt.Errorf("math.%s of %d arguments", call.Name, len(args))
	}
	// compute writes the call of the function name of aotrt, whose first result
	// goes to the scratch variable x. The second says that the function does not
	// raise; those without a stop never do.
	compute := func(x, name string, args ...string) {
		ok := "_"
		if mf.Stop != 0 {
			ok = fg.scratch("ok")
		}
		fg.line("%s, %s = aotrt.%s(%s)", fg.scratch(x), ok, name, strings.Join(args, ", "))
		if mf.Stop != 0 {
			fg.stopIf(mf.Stop, "!ok", pc)
		}
		fg.assign(A, mf.Result, x)
	}
	k := fg.kind(pc, args[0])
	switch call.Name {
	case "floor", "ceil":
		if k != KindFloat {
			// int.__floor__ and int.__ceil__ return the int. They count the C
			// recursion as a comparison does, after the call's own count.
			fg.compareRoom(pc)
			fg.assign(A, KindInt, fg.intOf(pc, args[0]))
			return nil
		}
		compute("xi", "FastMathToInt", m, fg.data(pc, args[0]))
	case "isfinite", "isinf", "isnan":
		compute("xb", "FastMathTest", m, fg.floatOf(pc, args[0]))
	case "atan2", "copysign", "fmod", "pow":
		compute("xf", "FastMath2", "ts", m, fg.floatOf(pc, args[0]), fg.floatOf(pc, args[1]))
	case "sqrt":
		compute("xf", "FastSqrt", fg.floatOf(pc, args[0]))
	case "log", "log2", "log10":
		if k != KindFloat {
			// loghelper's int path.
			compute("xf", "FastMathLogInt", "ts", m, fg.intOf(pc, args[0]))
			break
		}
		fallthrough
	default:
		compute("xf", "FastMath1", "ts", m, fg.floatOf(pc, args[0]))
	}
	return nil
}

// builtinCall writes the Call in at pc of the builtin aotrt.Builtin<name>.
// compute writes the builtin's own work: it stops where the builtin would
// raise, and assigns the result to register A. builtinCall adds, in code with a
// frame, the check of the eval breaker that ends the interpreter's call. The
// callable is the builtin: it was when the code loaded it, whatever ran after
// that.
//
// The interpreter counts the C recursion in a call of a function of one
// argument (METH_O), once in a call that its inline cache knows and once more in
// the first run of the call, whose cache is empty. The running frame has room
// for the first. Compiled code does as the interpreter does with the cache
// filled, and leaves the caches as they are. A builtin that compares, or
// calls a method of a type, counts once more, and compute tests the room for
// that (compareRoom).
func (fg *funcGen) builtinCall(pc int, in bytecode.Instr, name string, compute func()) {
	fg.isBuiltin(pc, int(in.B), name)
	fg.resultWaits(in)
	compute()
	if fg.framed() {
		fg.pendingAfter(pc)
	}
}

// isBuiltin panics unless the typed form says that register r holds the builtin
// aotrt.Builtin<name> before the instruction pc.
func (fg *funcGen) isBuiltin(pc, r int, name string) {
	if t := fg.slot(pc, r).Type; t.Kind != KindBuiltin || builtinConst(t.Name) != "aotrt.Builtin"+name {
		panic(fmt.Sprintf("aot: r%d is %s, not the builtin %s, at %d", r, t, name, pc))
	}
}

// emitCallBuiltin writes the call of a builtin.
func emitCallBuiltin(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	call, args, err := fg.callOf(pc, in)
	if err != nil {
		return err
	}
	A := int(in.A)
	switch call.Name {
	case "range":
		if len(args) < 1 || len(args) > 3 {
			return fmt.Errorf("range of %d arguments", len(args))
		}
		if A < fg.nloc {
			return fmt.Errorf("a range in a local")
		}
		fg.builtinCall(pc, in, "Range", func() {
			lo, hi, st := "0", fg.intOf(pc, args[0]), "1"
			if len(args) > 1 {
				lo, hi = hi, fg.intOf(pc, args[1])
			}
			if len(args) > 2 {
				st = fg.intOf(pc, args[2])
				fg.stopIf(StopRangeZeroStep, st+" == 0", pc)
			}
			fg.line("%s, %s, %s = %s, %s, %s", fg.declare(tempName(A, KindRange, "lo"), "int64"), fg.declare(tempName(A, KindRange, "hi"), "int64"),
				fg.declare(tempName(A, KindRange, "st"), "int64"), lo, hi, st)
		})
	case "int":
		fg.builtinCall(pc, in, "Int", func() {
			if fg.kind(pc, args[0]) == KindFloat {
				fg.line("%s, %s = aotrt.FloatToInt(%s)", fg.scratch("xi"), fg.scratch("ok"), fg.data(pc, args[0]))
				fg.stopIf(StopIntConversion, "!ok", pc)
				fg.assign(A, KindInt, "xi")
				return
			}
			fg.assign(A, KindInt, fg.intOf(pc, args[0]))
		})
	case "float":
		fg.builtinCall(pc, in, "Float", func() { fg.assign(A, KindFloat, fg.floatOf(pc, args[0])) })
	case "bool":
		fg.builtinCall(pc, in, "Bool", func() {
			if fg.kind(pc, args[0]) == KindNone {
				fg.assign(A, KindBool, "false")
			} else {
				fg.assign(A, KindBool, fg.truth(pc, args[0]))
			}
		})
	case "abs":
		fg.builtinCall(pc, in, "Abs", func() {
			switch fg.kind(pc, args[0]) {
			case KindInt:
				fg.line("%s, %s = aotrt.AbsInt(%s)", fg.scratch("xi"), fg.scratch("ok"), fg.data(pc, args[0]))
				fg.stopIf(StopIntOverflow, "!ok", pc)
				fg.assign(A, KindInt, "xi")
			case KindBool:
				fg.assign(A, KindInt, fg.intOf(pc, args[0]))
			case KindFloat:
				fg.g.useMath = true
				fg.assign(A, KindFloat, "math.Abs("+fg.data(pc, args[0])+")")
			}
		})
	case "min", "max":
		name, goOp := "Min", "<"
		if call.Name == "max" {
			name, goOp = "Max", ">"
		}
		fg.builtinCall(pc, in, name, func() {
			// min_max: the second argument when it compares less (greater)
			// than the first, through PyObject_RichCompareBool, which counts
			// the C recursion for other values than two ints.
			k := fg.kind(pc, args[0])
			if k != KindInt {
				fg.compareRoom(pc)
			}
			a, b := fg.data(pc, args[0]), fg.data(pc, args[1])
			ca, cb := a, b
			if k == KindBool {
				ca, cb = fg.intOf(pc, args[0]), fg.intOf(pc, args[1])
			}
			x := fg.temp(goType(k))
			fg.line("%s = %s\nif %s %s %s {\n%s = %s\n}", x, a, cb, goOp, ca, x, b)
			for _, r := range args[2:] {
				b := fg.data(pc, r)
				fg.line("if %s %s %s {\n%s = %s\n}", b, goOp, x, x, b)
			}
			fg.assign(A, k, x)
		})
	case "len":
		fg.callLen(pc, in, args[0])
	default:
		return fmt.Errorf("the builtin %s", call.Name)
	}
	return nil
}

// callLen writes the call of len of the container in the register arg. The
// interpreter has an instruction for it (CALL_LEN), which does not check the
// eval breaker after the call.
func (fg *funcGen) callLen(pc int, in bytecode.Instr, arg int) {
	fg.isBuiltin(pc, int(in.B), "Len")
	fg.assign(int(in.A), KindInt, fg.lenOf(pc, arg))
}

// ret writes Return A.
func (fg *funcGen) ret(pc, A int) {
	if !fg.framed() {
		x := ""
		switch goType(fg.fn.Return.Kind) {
		case "aotrt.Value":
			if len(layouts[fg.fn.Return.Kind].vars) != 0 {
				x = fg.box(pc, A)
			}
		default:
			x = fg.data(pc, A)
		}
		fg.line("%s", fg.fastReturn(x, "Returned"))
		return
	}
	var dirty bytes.Buffer
	fg.writeLocals(&dirty, pc, fg.dirty[pc])
	if dirty.Len() > 0 {
		// A frame object of the frame takes the locals.
		fg.line("if aotrt.HasFrameObject(f) {\n%s}", dirty.String())
	}
	fg.line("aotrt.Pop(ts, f, %d)", pc)
	fg.line("return %s", fg.box(pc, A))
}
