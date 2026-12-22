package aot

import (
	"bytes"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file has the emitters of rules_core.go: the operations on numbers,
// lists and tuples, and the calls.

func emitNop(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error { return nil }

func emitMove(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	fg.move(pc, int(in.A), int(in.B))
	return nil
}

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
	ti := &fg.fn.Instrs[pc]
	switch g := ti.Global; {
	case g == nil:
		return fmt.Errorf("a global with no resolution")
	case g.Kind != GlobalFunc && g.Kind != GlobalMath && g.Kind != GlobalModule && g.Kind != GlobalBuiltin:
		return fmt.Errorf("the global %s of kind %s", g.Name, g.Kind)
	case g.Kind == GlobalModule && (g.Module == nil || ti.Result.Kind != KindModule):
		return fmt.Errorf("the global %s of a module with no module", g.Name)
	}
	// The value is checked where it is used: a module's attribute at
	// the LoadMethod, a callable at the Call.
	fg.line("%s, %s = aotrt.LoadGlobal(ts, f, %d, %d)", fg.scratch("v"), fg.scratch("ok"), pc, in.B)
	fg.stopIf(StopGlobal, "!ok", pc)
	fg.assign(int(in.A), ti.Result.Kind, "v")
	return nil
}

func emitLoadMethod(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	A, B, C := int(in.A), int(in.B), int(in.C)
	switch k := fg.kind(pc, B); k {
	case KindMathModule:
		fg.line("%s, %s = aotrt.LoadModuleAttr(ts, f, %d, %d, %s)", fg.scratch("v"), fg.scratch("ok"), pc, C, fg.regVar(B, KindMathModule))
		fg.stopIf(StopMathAttr, "!ok", pc)
		fg.assign(A, KindMathFunc, "v")
		return nil
	case KindModule:
		return fg.moduleAttr(pc, A, B, C)
	default:
		return fmt.Errorf("an attribute of %s", k)
	}
}

func emitNot(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	B := int(in.B)
	var e string
	switch fg.kind(pc, B) {
	case KindNone:
		e = "true"
	case KindBool:
		e = "!" + fg.data(pc, B)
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
	case lk.mayBeNone() || rk.mayBeNone():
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
	fg.pendingWork(pc, pc, int(in.A), fmt.Sprintf("r%d", pc))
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
	case k.mayBeNone():
		cond := "aotrt.IsNone(" + fg.box(pc, A) + ")"
		if in.Op == bytecode.OpJumpIfNotNone {
			cond = "!" + cond
		}
		fg.line("if %s {\n%s\n}", cond, fg.goTo(pc, B))
	case (k == KindNone) == (in.Op == bytecode.OpJumpIfNone):
		fg.line("%s", fg.goTo(pc, B))
	}
	return nil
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

func emitGetItem(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	A, B, C := int(in.A), int(in.B), int(in.C)
	k := fg.kind(pc, B)
	elem := fg.slot(pc, B).Type.Elem.Kind
	fg.line("%s, %s = aotrt.%sItem(%s, %s)", fg.scratch("v"), fg.scratch("ok"), seqName(k), fg.regVar(B, k), fg.data(pc, C))
	fg.stopIf(StopIndex, "!ok", pc)
	fg.assign(A, elem, fg.asItem(pc, elem, "v", itemScratch(elem)))
	return nil
}

func emitStoreItem(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	A, B, C := int(in.A), int(in.B), int(in.C)
	fg.line("%s = aotrt.ListSetItem(%s, %s, %s)", fg.scratch("ok"), fg.regVar(A, KindList), fg.data(pc, B), fg.box(pc, C))
	fg.stopIf(StopIndex, "!ok", pc)
	return nil
}

func emitUnpack(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	fg.unpack(pc, int(in.A), int(in.B), int(in.C))
	return nil
}

func emitBuild(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	items := make([]string, in.C)
	for i := range items {
		items[i] = fg.box(pc, int(in.B)+i)
	}
	name := "BuildTuple"
	if in.Op == bytecode.OpBuildList {
		name = "BuildList"
	}
	fg.assign(int(in.A), fg.fn.Instrs[pc].Result.Kind, fmt.Sprintf("aotrt.%s(%s)", name, strings.Join(items, ", ")))
	return nil
}

func emitReturn(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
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
	elem := fg.slot(pc, B).Type.Elem.Kind
	fg.line("%s, %s = aotrt.%sNext(%s, %s)", fg.scratch("v"), fg.scratch("ok"), seqName(k), seq, index)
	fg.line("if !ok {\n%s = -1\n%s\n}", index, fg.goTo(pc, C))
	x := fg.asItem(pc, elem, "v", itemScratch(elem))
	fg.line("%s++", index)
	fg.assign(A, elem, x)
}

// unpack writes the UnpackSequence A..A+C-1 = the items of B, a list or a
// tuple: the test of the length (StopUnpackLength) and of each item
// (StopItemType), all before the targets are written, since B may be one of
// them and the stop writes the state before the instruction.
func (fg *funcGen) unpack(pc, A, B, C int) {
	k := fg.kind(pc, B)
	elem := fg.slot(pc, B).Type.Elem.Kind
	seq := fg.regVar(B, k)
	fg.stopIf(StopUnpackLength, fmt.Sprintf("aotrt.%sLen(%s) != %d", seqName(k), seq, C), pc)
	xs := make([]string, C)
	for i := range xs {
		xs[i] = fg.asItem(pc, elem, fmt.Sprintf("aotrt.%sAt(%s, %d)", seqName(k), seq, i), fmt.Sprintf("u%d%s", i, itemScratch(elem)[1:]))
	}
	for i, x := range xs {
		fg.assign(A+i, elem, x)
	}
}

// moduleAttr writes the LoadMethod A = B.<name C> of a module of the
// program (StopModuleAttr): the attribute through the instruction's cache
// when B is exactly a module that has it in its dict, and then only when it
// is a function whose code is compiled to the accepted function that the
// picker resolved the attribute to (Global.AttrFuncs). The interpreter
// otherwise loads whatever the attribute is.
func (fg *funcGen) moduleAttr(pc, A, B, C int) error {
	ti := &fg.fn.Instrs[pc]
	attr, owner := ti.Attr, fg.slot(pc, B).Type
	if attr == "" || attr != fg.co.Names[C] {
		return fmt.Errorf("the attribute %q of %s is not the instruction's name %q", attr, owner, fg.co.Names[C])
	}
	target, err := fg.moduleAttrFunc(owner, attr)
	if err != nil {
		return err
	}
	callee := fg.g.byFunc[target]
	if callee == nil {
		return fmt.Errorf("%s.%s is not a function of the program", owner.Name, attr)
	}
	if ti.Result.Kind != KindFunc {
		return fmt.Errorf("%s.%s gives %s", owner.Name, attr, ti.Result)
	}
	fg.line("%s, %s = aotrt.LoadModuleAttr(ts, f, %d, %d, %s)", fg.scratch("v"), fg.scratch("ok"), pc, C, fg.regVar(B, KindModule))
	fg.stopIf(StopModuleAttr, "!ok", pc)
	fg.stopIf(StopModuleAttr, fmt.Sprintf("aotrt.Callee(v, &%s) == nil", callee.funcVar()), pc)
	fg.assign(A, KindFunc, "v")
	return nil
}

// moduleAttrFunc returns the typed form of the attribute attr of the module
// owner (a KindModule) that the function reads: the one of the globals of
// that module, which all have the same Attrs and AttrFuncs. The module is
// known by the name of its Type, the first name of Global.Module other than
// __main__.
func (fg *funcGen) moduleAttrFunc(owner Type, attr string) (*Function, error) {
	var found *Function
	for i := range fg.fn.Globals {
		g := &fg.fn.Globals[i]
		if g.Kind != GlobalModule || g.Module == nil || moduleDisplayName(g.Module.Names) != owner.Name {
			continue
		}
		if len(g.AttrFuncs) != len(g.Attrs) {
			return nil, fmt.Errorf("the global %s has %d attributes and %d functions", g.Name, len(g.Attrs), len(g.AttrFuncs))
		}
		for j, a := range g.Attrs {
			if a != attr {
				continue
			}
			fn := g.AttrFuncs[j]
			switch {
			case fn == nil:
				return nil, fmt.Errorf("%s.%s has no typed form", owner.Name, attr)
			case found != nil && found != fn:
				return nil, fmt.Errorf("%s.%s resolves to two functions", owner.Name, attr)
			}
			found = fn
		}
	}
	if found == nil {
		return nil, fmt.Errorf("no global of %s has the attribute %s", owner, attr)
	}
	return found, nil
}

// move writes Move A = B.
func (fg *funcGen) move(pc, A, B int) {
	if A == B {
		return
	}
	k := fg.kind(pc, B)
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
	floats := lk == KindFloat && rk == KindFloat
	switch res {
	case KindFloat:
		if op == bytecode.OpTrueDivide && lk != KindFloat && rk != KindFloat {
			// int / int: the quotient of the doubles, where both convert
			// exactly (long_true_divide's fast path).
			a, b := fg.intOf(pc, B), fg.intOf(pc, C)
			fg.stopIf(StopZeroDivisor, fg.isZero(pc, C), pc)
			var wide []string
			if lk == KindInt {
				wide = append(wide, "!aotrt.Exact53("+a+")")
			}
			if rk == KindInt {
				wide = append(wide, "!aotrt.Exact53("+b+")")
			}
			if len(wide) > 0 {
				fg.stopIf(StopWideDivide, strings.Join(wide, " || "), pc)
			}
			fg.assign(A, KindFloat, fmt.Sprintf("float64(%s) / float64(%s)", a, b))
			return nil
		}
		a, b := fg.floatOf(pc, B), fg.floatOf(pc, C)
		nan2 := fmt.Sprintf("%s != %s && %s != %s", a, a, b, b)
		// Two NaN operands: the result is the one that the machine code
		// puts first, which may not be the interpreter's. One register
		// twice is one NaN.
		floats = floats && B != C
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
				fg.line("%s = %s / %s", xf, a, b)
			}
			if floats {
				fg.stopIf(StopNaNOperands, fmt.Sprintf("%s != %s && %s", xf, xf, nan2), pc)
			}
		case bytecode.OpFloorDivide, bytecode.OpRemainder:
			fg.stopIf(StopZeroDivisor, fg.isZero(pc, C), pc)
			if floats {
				fg.stopIf(StopNaNOperands, nan2, pc)
			}
			name := "FloatFloorDiv"
			if op == bytecode.OpRemainder {
				name = "FloatRem"
			}
			fg.line("%s, _ = aotrt.%s(%s, %s)", xf, name, a, b)
		case bytecode.OpPower:
			if floats {
				fg.stopIf(StopNaNOperands, nan2, pc)
			}
			fg.line("%s, %s = aotrt.FloatPow(%s, %s)", xf, fg.scratch("ok"), a, b)
			fg.stopIf(StopFloatPow, "!ok", pc)
		default:
			return fmt.Errorf("%s of %s and %s", op, lk, rk)
		}
		fg.assign(A, KindFloat, "xf")
	case KindInt:
		a, b := fg.intOf(pc, B), fg.intOf(pc, C)
		xi := fg.scratch("xi")
		switch op {
		case bytecode.OpAdd, bytecode.OpSubtract, bytecode.OpMultiply:
			name := map[bytecode.Op]string{bytecode.OpAdd: "AddInt", bytecode.OpSubtract: "SubInt", bytecode.OpMultiply: "MulInt"}[op]
			fg.line("%s, %s = aotrt.%s(%s, %s)", xi, fg.scratch("ok"), name, a, b)
			fg.stopIf(StopIntOverflow, "!ok", pc)
		case bytecode.OpFloorDivide:
			fg.stopIf(StopZeroDivisor, fg.isZero(pc, C), pc)
			fg.line("%s, %s = aotrt.FloorDivInt(%s, %s)", xi, fg.scratch("ok"), a, b)
			fg.stopIf(StopIntOverflow, "!ok", pc)
		case bytecode.OpRemainder:
			fg.stopIf(StopZeroDivisor, fg.isZero(pc, C), pc)
			fg.line("%s = aotrt.ModInt(%s, %s)", xi, a, b)
		case bytecode.OpPower:
			fg.stopIf(StopNegativeExponent, b+" < 0", pc)
			fg.line("%s, %s = aotrt.PowInt(%s, %s)", xi, fg.scratch("ok"), a, b)
			fg.stopIf(StopIntOverflow, "!ok", pc)
		case bytecode.OpLshift:
			fg.stopIf(StopNegativeShift, b+" < 0", pc)
			fg.line("%s, %s = aotrt.LshiftInt(%s, %s)", xi, fg.scratch("ok"), a, b)
			fg.stopIf(StopIntOverflow, "!ok", pc)
		case bytecode.OpRshift:
			fg.stopIf(StopNegativeShift, b+" < 0", pc)
			fg.line("%s = aotrt.RshiftInt(%s, %s)", xi, a, b)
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
		fg.stopIf(StopCRecursion, "!aotrt.CompareRoom(ts)", pc)
		fg.assign(A, KindBool, strconv.FormatBool((lk == rk) == (op == bytecode.OpEq)))
	case lk == KindBool || rk == KindBool:
		// PyObject_RichCompare too (a bool is not an exact int):
		// long_richcompare, or float_richcompare of a float and 0 or 1.
		fg.stopIf(StopCRecursion, "!aotrt.CompareRoom(ts)", pc)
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
		xb := fg.scratch("xb")
		fg.line("if aotrt.Small48(%s) || !aotrt.Finite(%s) {\n%s = %s\n} else if %s, %s = aotrt.CompareFloatInt(ts, %s, %s, aotrt.%s); !ok {\n%s\n}",
			i, x, xb, e, xb, fg.scratch("ok"), x, i, compareOps[fop].cmp, fg.gotoStop(StopCRecursion, pc, fmt.Sprintf("s%d", pc)))
		fg.stops[pc] = true
		fg.assign(A, KindBool, "xb")
	}
	return nil
}

// callOf returns the target of the Call in at pc and the registers of its
// arguments.
func (fg *funcGen) callOf(pc int, in bytecode.Instr) (*Call, []int, error) {
	call := fg.fn.Instrs[pc].Call
	if call == nil || len(call.Args) != int(in.C) {
		return nil, nil, fmt.Errorf("no call target")
	}
	args := make([]int, in.C)
	for i := range args {
		args[i] = int(in.B) + 2 + i
	}
	return call, args, nil
}

// emitCallFunc writes the call of an accepted function.
func emitCallFunc(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	call, args, err := fg.callOf(pc, in)
	if err != nil {
		return err
	}
	A, B := int(in.A), int(in.B)
	callee := fg.g.byFunc[call.Func]
	if callee == nil {
		return fmt.Errorf("the callee %s is not a function of the program", call.Name)
	}
	if len(args) != len(callee.fn.Params) {
		return fmt.Errorf("%d arguments for %d parameters", len(args), len(callee.fn.Params))
	}
	// StopCallee: the callable is not the function that the code was
	// compiled for, or the Python recursion has no room: the interpreter
	// makes the call, from the state before it.
	fg.line("%s = aotrt.Callee(%s, &%s)", fg.scratch("callee"), fg.regVar(B, KindFunc), callee.funcVar())
	fg.stopIf(StopCallee, "callee == nil || !aotrt.CanCall(ts)", pc)
	argExprs := []string{"ts", "callee"}
	for i, r := range args {
		if fg.kind(pc, r) != callee.fn.Params[i].Kind {
			return fmt.Errorf("argument %d is %s for a parameter %s", i, fg.kind(pc, r), callee.fn.Params[i])
		}
		argExprs = append(argExprs, fg.data(pc, r))
	}
	// The code that the callee runs can read the frame's locals and its
	// line (a frame object, a traceback): the frame gets them. The
	// temporaries are written only when the frame goes on in the
	// interpreter after the call: those live after it, and the result.
	fg.writeLocals(&fg.body, pc, fg.dirty[pc])
	fg.line("aotrt.SetPC(f, %d)", pc)
	fg.line("%s = %s(%s)", fg.scratch("r"), callee.body(), strings.Join(argExprs, ", "))
	var live bytes.Buffer
	for _, r := range fg.fn.Instrs[pc].LiveAfter {
		fg.setReg(&live, int(r), fg.slot(pc, int(r)).Type)
	}
	res := call.Result.Kind
	// StopCallError and StopCallResult.
	failed := fmt.Sprintf("if r.IsNULL() {\n%sreturn %s\n}\n%s%saotrt.SetValue(f, %d, r)\nreturn %s",
		fg.countKind(StopCallError, pc), fg.unwind(pc), fg.countKind(StopCallResult, pc), live.String(), A, fg.after(pc))
	var x string
	switch res {
	case KindNever:
		fg.line("%s", failed)
		return nil
	case KindInt:
		x = fg.scratch("xi")
		fg.line("%s, %s = aotrt.AsInt(r)", x, fg.scratch("ok"))
		fg.line("if !ok {\n%s\n}", failed)
	case KindFloat:
		x = fg.scratch("xf")
		fg.line("%s, %s = aotrt.AsFloat(r)", x, fg.scratch("ok"))
		fg.line("if !ok {\n%s\n}", failed)
	case KindBool:
		x = fg.scratch("xb")
		fg.line("%s, %s = aotrt.AsBool(r)", x, fg.scratch("ok"))
		fg.line("if !ok {\n%s\n}", failed)
	case KindNone:
		fg.line("if !aotrt.IsNone(r) {\n%s\n}", failed)
	case KindList, KindTuple:
		x = fg.scratch("xl")
		fg.line("%s, %s = aotrt.As%s(r)", x, fg.scratch("ok"), seqName(res))
		fg.line("if !ok {\n%s\n}", failed)
	default:
		return fmt.Errorf("a call that returns %s", res)
	}
	// The block of the stops after the call.
	fmt.Fprintf(&fg.tail, "c%d:\n%s", pc, live.String())
	switch res {
	case KindNone:
		fmt.Fprintf(&fg.tail, "aotrt.SetNone(f, %d)\n", A)
	case KindInt:
		fmt.Fprintf(&fg.tail, "aotrt.SetInt(f, %d, xi)\n", A)
	case KindFloat:
		fmt.Fprintf(&fg.tail, "aotrt.SetFloat(f, %d, xf)\n", A)
	case KindBool:
		fmt.Fprintf(&fg.tail, "aotrt.SetBool(f, %d, xb)\n", A)
	case KindList, KindTuple:
		fmt.Fprintf(&fg.tail, "aotrt.SetValue(f, %d, xl)\n", A)
	}
	fmt.Fprintf(&fg.tail, "return %s\n", fg.after(pc))
	// StopCallLocals: the locals of the frame, which code that ran
	// during the call may have written through a frame object's f_locals.
	if reload := fg.reloadLocals(pc, A); reload != "" {
		fg.line("if aotrt.HasFrameObject(f) {\n%s}", reload)
	}
	// StopCallBreaker: monitoring or a step budget, which the callee may
	// have turned on.
	fg.line("if aotrt.NoEntry(ts) {\n%s\n}", fg.gotoStop(StopCallBreaker, pc, fmt.Sprintf("c%d", pc)))
	if res == KindNone {
		fg.assign(A, KindNone, "")
	} else {
		fg.assign(A, res, x)
	}
	return nil
}

// mathConst is the aotrt constant of the math function name.
func mathConst(name string) string {
	return "aotrt.Math" + strings.ToUpper(name[:1]) + name[1:]
}

// fillCall writes the test of cache, the cache condition of the hit of the
// Call at pc of a builtin function (a math function, abs, min, max or len) whose
// callable is in register B and whose arguments are in args, and the first
// run of the Call where it does not hold. The interpreter's first run of a
// Call whose cache is empty fills the cache and then makes the call on its
// generic path, which counts the C recursion n times, one inside the other:
// the code stops before the fill where that would raise RecursionError
// (StopCRecursion, aotrt.FillRoom); otherwise it writes the call's
// registers (the callable, the NULL of the self slot and the arguments: the
// fill and its dry run read them, as the interpreter's do), fills the cache
// with the interpreter's own code (fill), and stops where the cache is not
// the hit after all (StopCallCache). Then the hit's tests that follow hold,
// and the code computes the call as at the hit, or, where first is not nil,
// what first writes at the end of the block of the first run: the first run
// of len computes the length and checks the eval breaker there, which its
// hit does not. fillCall reports whether it wrote that block. Nothing else of the frame
// is written: no Python code runs in the fill. The registers are
// temporaries, which the code writes to the frame only here and where it
// stops; the interpreter's run of the Call has the same values there. (A
// Call whose registers were locals would stop at its first run.)
func (fg *funcGen) fillCall(pc, B int, args []int, cache, fill string, n int, first func()) bool {
	regs := append([]int{B, B + 1}, args...)
	for _, r := range regs {
		if r < fg.nloc {
			fg.stopIf(StopCallCache, "!"+cache, pc)
			return false
		}
	}
	fg.line("if !%s {", cache)
	fg.stopIf(StopCRecursion, fmt.Sprintf("!aotrt.FillRoom(ts, %d)", n), pc)
	for _, r := range regs {
		fg.setReg(&fg.body, r, fg.slot(pc, r).Type)
	}
	fg.stopIf(StopCallCache, "!"+fill, pc)
	if first != nil {
		first()
	}
	fg.line("}")
	return true
}

// emitCallMath writes the call of a function of the math module.
func emitCallMath(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	call, args, err := fg.callOf(pc, in)
	if err != nil {
		return err
	}
	if err := fg.callMath(pc, int(in.A), int(in.B), args, call); err != nil {
		return err
	}
	fg.pendingAfter(pc)
	return nil
}

func (fg *funcGen) callMath(pc, A, B int, args []int, call *Call) error {
	m := mathConst(call.Name)
	// The callable (StopMathAttr: the attribute was math's function when it
	// was loaded, but the call tests what the register holds), the cache
	// of the CALL, or its first run, and the C recursion of its hit (and of
	// int.__floor__ and int.__ceil__, which the generic call of the first
	// run counts after the call's own count). The runtime's functions below
	// test the hit again.
	fg.stopIf(StopMathAttr, fmt.Sprintf("!aotrt.IsMath(%s, %s)", fg.regVar(B, KindMathFunc), m), pc)
	intFloor := (call.Name == "floor" || call.Name == "ceil") && fg.kind(pc, args[0]) != KindFloat
	depth := 1
	if intFloor {
		depth = 2
	}
	fg.fillCall(pc, B, args, fmt.Sprintf("aotrt.MathCache(f, %d, %s)", pc, m), fmt.Sprintf("aotrt.MathFill(ts, f, %d, %s)", pc, m), depth, nil)
	if intFloor {
		// int.__floor__ and int.__ceil__ count the C recursion as a
		// comparison does, after the call's own count.
		fg.stopIf(StopCRecursion, "!aotrt.CompareRoom(ts)", pc)
	} else {
		fg.stopIf(StopCRecursion, fmt.Sprintf("!aotrt.MathRoom(ts, %s)", m), pc)
	}
	switch call.Name {
	case "floor", "ceil":
		if !intFloor {
			fg.line("%s, %s = aotrt.MathToInt(ts, f, %d, %s, %s)", fg.scratch("xi"), fg.scratch("ok"), pc, m, fg.data(pc, args[0]))
			fg.stopIf(StopIntConversion, "!ok", pc)
			fg.assign(A, KindInt, "xi")
			return nil
		}
		// int.__floor__ and int.__ceil__ return the int (aotrt.MathOfInt's
		// conditions, tested above one by one).
		fg.assign(A, KindInt, fg.intOf(pc, args[0]))
		return nil
	case "isfinite", "isinf", "isnan":
		fg.line("%s, %s = aotrt.MathTest(ts, f, %d, %s, %s)", fg.scratch("xb"), fg.scratch("ok"), pc, m, fg.floatOf(pc, args[0]))
		fg.stopIf(StopCallCache, "!ok", pc)
		fg.assign(A, KindBool, "xb")
		return nil
	case "atan2", "copysign", "fmod", "pow":
		if len(args) != 2 {
			return fmt.Errorf("math.%s of %d arguments", call.Name, len(args))
		}
		fg.line("%s, %s = aotrt.Math2(ts, f, %d, %s, %s, %s)", fg.scratch("xf"), fg.scratch("ok"), pc, m, fg.floatOf(pc, args[0]), fg.floatOf(pc, args[1]))
	case "sqrt":
		fg.line("%s, %s = aotrt.Sqrt(ts, f, %d, %s)", fg.scratch("xf"), fg.scratch("ok"), pc, fg.floatOf(pc, args[0]))
	case "log", "log2", "log10":
		if k := fg.kind(pc, args[0]); k == KindInt || k == KindBool {
			// loghelper's int path.
			fg.line("%s, %s = aotrt.MathLogInt(ts, f, %d, %s, %s)", fg.scratch("xf"), fg.scratch("ok"), pc, m, fg.intOf(pc, args[0]))
			break
		}
		fallthrough
	default:
		if mathFuncs[call.Name] == nil || len(args) != 1 {
			return fmt.Errorf("math.%s of %d arguments", call.Name, len(args))
		}
		fg.line("%s, %s = aotrt.Math1(ts, f, %d, %s, %s)", fg.scratch("xf"), fg.scratch("ok"), pc, m, fg.floatOf(pc, args[0]))
	}
	kind := StopMathError
	if mathFuncs[call.Name] != nil && mathFuncs[call.Name].Stop == 0 {
		// copysign and fabs cannot fail: ok is false only where the hit,
		// tested above, is not.
		kind = StopCallCache
	}
	fg.stopIf(kind, "!ok", pc)
	fg.assign(A, KindFloat, "xf")
	return nil
}

// callStyle is how the interpreter calls a builtin, and so what it does
// before the builtin's own work.
type callStyle uint8

const (
	// callType: the vectorcall of a type (int, float, bool, range, str).
	callType callStyle = iota
	// callO: a function of one argument (METH_O), at whose cache hit
	// (CALL_BUILTIN_O) the interpreter calls it itself and counts the C
	// recursion once.
	callO
	// callFastKw: a function that takes its arguments as an array and
	// keywords (METH_FASTCALL | METH_KEYWORDS), and compares or iterates in
	// C code (min, max), so that the first run counts the C recursion twice.
	callFastKw
)

// styleStops are the stops of what builtinCall writes before a call of style.
func styleStops(style callStyle) []StopKind {
	if style == callType {
		return nil
	}
	return []StopKind{StopCallCache, StopCRecursion}
}

// builtinCall writes the Call in at pc of the builtin aotrt.Builtin<name>,
// which the interpreter calls in the given style. compute writes the
// builtin's own work: it stops where the builtin would raise, and assigns the
// result to register A. builtinCall writes what is around that: the test
// that the callable is the builtin, the call's cache and the C recursion
// (styleStops), and the check of the eval breaker that ends the
// interpreter's call.
func (fg *funcGen) builtinCall(pc int, in bytecode.Instr, name string, style callStyle, compute func()) {
	args := make([]int, in.C)
	for i := range args {
		args[i] = int(in.B) + 2 + i
	}
	// The call tests what the global's register holds.
	fg.stopIf(StopGlobal, fmt.Sprintf("!aotrt.IsBuiltin(%s, aotrt.Builtin%s)", fg.regVar(int(in.B), KindBuiltin), name), pc)
	switch style {
	case callO:
		// CALL_BUILTIN_O's cache, or the first run of the call, and the C
		// recursion of its hit.
		fg.fillCall(pc, int(in.B), args, fmt.Sprintf("aotrt.CacheO(f, %d)", pc), fmt.Sprintf("aotrt.FillO(ts, f, %d)", pc), 1, nil)
		fg.stopIf(StopCRecursion, "!aotrt.CallRoom(ts)", pc)
	case callFastKw:
		fg.fillCall(pc, int(in.B), args, fmt.Sprintf("aotrt.HitFastKw(f, %d)", pc), fmt.Sprintf("aotrt.FillFastKw(ts, f, %d)", pc), 2, nil)
	}
	compute()
	fg.pendingAfter(pc)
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
		fg.builtinCall(pc, in, "Range", callType, func() {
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
		fg.builtinCall(pc, in, "Int", callType, func() {
			if fg.kind(pc, args[0]) == KindFloat {
				fg.line("%s, %s = aotrt.FloatToInt(%s)", fg.scratch("xi"), fg.scratch("ok"), fg.data(pc, args[0]))
				fg.stopIf(StopIntConversion, "!ok", pc)
				fg.assign(A, KindInt, "xi")
				return
			}
			fg.assign(A, KindInt, fg.intOf(pc, args[0]))
		})
	case "float":
		fg.builtinCall(pc, in, "Float", callType, func() { fg.assign(A, KindFloat, fg.floatOf(pc, args[0])) })
	case "bool":
		fg.builtinCall(pc, in, "Bool", callType, func() {
			if fg.kind(pc, args[0]) == KindNone {
				fg.assign(A, KindBool, "false")
			} else {
				fg.assign(A, KindBool, fg.truth(pc, args[0]))
			}
		})
	case "abs":
		fg.builtinCall(pc, in, "Abs", callO, func() {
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
		fg.builtinCall(pc, in, name, callFastKw, func() {
			// min_max: the second argument when it compares less (greater)
			// than the first, through PyObject_RichCompareBool, which counts
			// the C recursion.
			fg.stopIf(StopCRecursion, "!aotrt.CompareRoom(ts)", pc)
			k := fg.kind(pc, args[0])
			a, b := fg.data(pc, args[0]), fg.data(pc, args[1])
			ca, cb := a, b
			if k == KindBool {
				ca, cb = fg.intOf(pc, args[0]), fg.intOf(pc, args[1])
			}
			x := itemScratch(k)
			fg.line("%s = %s\nif %s %s %s {\n%s = %s\n}", fg.scratch(x), a, cb, goOp, ca, x, b)
			fg.assign(A, k, x)
		})
	case "len":
		fg.callLen(pc, A, int(in.B), args)
	default:
		return fmt.Errorf("the builtin %s", call.Name)
	}
	return nil
}

// callLen writes the call of len of a list or a tuple: CALL_LEN's cache,
// which compiled code refills where the frame sweep dropped it, as the
// interpreter does (RefillLen), or the first run of the call, whose generic
// call counts the C recursion once and ends with CALL's _CHECK_PERIODIC: the
// block of the first run computes the length, makes that check and goes on
// after the call, at q<pc>. The hit counts no recursion and has no such check
// (bytecodes.c), so it goes on without one.
func (fg *funcGen) callLen(pc, A, B int, args []int) {
	callable := fg.regVar(B, KindBuiltin)
	fg.stopIf(StopGlobal, fmt.Sprintf("!aotrt.IsBuiltin(%s, aotrt.BuiltinLen)", callable), pc)
	k := fg.kind(pc, args[0])
	length := func() {
		fg.assign(A, KindInt, fmt.Sprintf("aotrt.%sLen(%s)", seqName(k), fg.regVar(args[0], k)))
	}
	hit := fmt.Sprintf("(aotrt.HitLen(f, %d, %s) || aotrt.RefillLen(ts, f, %d, %s))", pc, callable, pc, callable)
	first := fg.fillCall(pc, B, args, hit, fmt.Sprintf("aotrt.FillLen(ts, f, %d)", pc), 1, func() {
		length()
		fg.line("if aotrt.Pending(ts) {\ngoto p%d\n}\ngoto q%d", pc, pc)
	})
	length()
	if first {
		fg.line("q%d:", pc)
		fmt.Fprintf(&fg.tail, "p%d:\n", pc)
		fg.pendingWork(pc, pc+1, pc+1, fmt.Sprintf("q%d", pc))
	}
}

// ret writes Return A.
func (fg *funcGen) ret(pc, A int) {
	var dirty bytes.Buffer
	fg.writeLocals(&dirty, pc, fg.dirty[pc])
	if dirty.Len() > 0 {
		// A frame object of the frame takes the locals.
		fg.line("if aotrt.HasFrameObject(f) {\n%s}", dirty.String())
	}
	fg.line("aotrt.Pop(ts, f, %d)", pc)
	switch k := fg.kind(pc, A); k {
	case KindInt:
		fg.line("return aotrt.Int(%s)", fg.data(pc, A))
	case KindFloat:
		fg.line("return aotrt.Float(%s)", fg.data(pc, A))
	case KindBool:
		fg.line("return aotrt.Bool(%s)", fg.data(pc, A))
	case KindList, KindTuple:
		fg.line("return %s", fg.data(pc, A))
	default:
		fg.line("return aotrt.None()")
	}
}
