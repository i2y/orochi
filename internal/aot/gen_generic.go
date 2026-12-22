package aot

import (
	"bytes"
	"fmt"
	"slices"

	"github.com/i2y/orochi/internal/bytecode"
)

// This file writes the instructions of a loop that no rule compiles: the
// interpreter's own code does them (aotrt/ops.go), on the registers of the
// frame.
//
// Before such an instruction the frame gets all that the Go holds and the frame
// has not: the instruction, and the Python code that it runs, find there what
// the interpreter would have. After it the names and the iterators are taken
// again (loopAgain), and the results out of their registers, with a test
// of their types where these are only expected.

// genericIn reports whether the Go of a loop has a generic form of the
// instruction in, whose form is info.
func genericIn(in bytecode.Instr, info *opInfo) bool {
	if info.Class != opGeneric || info.NoNext {
		return false
	}
	switch in.Op {
	case bytecode.OpReturn, bytecode.OpDeleteFast, bytecode.OpLoadNull, bytecode.OpMakeCell:
		return false
	}
	for _, ws := range [][]regType{info.Writes, info.Next, info.Taken} {
		for _, w := range ws {
			if w.Type.Kind == KindNever || w.Type.Kind.isStatic() && w.Type.Kind != KindSelf {
				return false
			}
		}
	}
	return true
}

// quickOp reports whether the generic form of the operation op has a part that
// runs no Python code (Function.quick), for operands of which nothing is known.
func quickOp(op bytecode.Op) bool {
	switch op {
	case bytecode.OpGetItem, bytecode.OpStoreItem, bytecode.OpIn, bytecode.OpNotIn, bytecode.OpNot, bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse:
		return true
	}
	return compareOps[op].cmp != "" || op >= bytecode.OpAdd && op <= bytecode.OpInplaceXor && op != bytecode.OpMatrixMultiply
}

// quick reports whether the generic instruction pc of a loop first tries the
// part of it that runs no Python code (aotrt/quick.go), on the values that the
// Go holds, with nothing written to the frame.
func (f *Function) quick(pc int) bool {
	in, ti := f.Code.Instrs[pc], &f.Instrs[pc]
	if f.loop == nil || ti.info.Class != opGeneric || ti.rule != nil {
		return false
	}
	// The operands have to be objects that the Go can make.
	boxes := func(regs ...int32) bool {
		return !slices.ContainsFunc(regs, func(r int32) bool {
			t := ti.In[r].Type
			return t.Kind == KindNever || layouts[t.Kind].box == ""
		})
	}
	// takes reports whether the values of register r can be of a kind that the
	// quick form of the operation has.
	takes := func(r int32, kinds ...Kind) bool {
		k := ti.In[r].Type.Kind
		return k.IsAny() || slices.Contains(kinds, k)
	}
	number := func(r int32) bool { return takes(r, KindInt, KindFloat) }
	switch op := in.Op; {
	case op >= bytecode.OpAdd && op <= bytecode.OpInplaceXor && op != bytecode.OpMatrixMultiply:
		return boxes(in.B, in.C) && number(in.B) && number(in.C)
	case compareOps[op].cmp != "":
		return boxes(in.B, in.C) && takes(in.B, KindInt, KindFloat, KindStr) && takes(in.C, KindInt, KindFloat, KindStr)
	case op == bytecode.OpGetItem:
		return boxes(in.B, in.C) && takes(in.B, KindList, KindTuple, KindDict)
	case op == bytecode.OpStoreItem:
		return boxes(in.A, in.B, in.C) && takes(in.A, KindList, KindDict)
	case op == bytecode.OpIn || op == bytecode.OpNotIn:
		return boxes(in.B, in.C) && takes(in.C, KindList, KindTuple, KindDict, KindSet, KindStr) && ti.info.Writes[0].Type.Kind == KindBool
	case op == bytecode.OpNot:
		return boxes(in.B) && ti.info.Writes[0].Type.Kind == KindBool
	case op == bytecode.OpJumpIfTrue || op == bytecode.OpJumpIfFalse:
		return boxes(in.A)
	case op == bytecode.OpForIter:
		return boxes(in.B) && ti.info.Next[0].Type.Kind.IsAny()
	case op == bytecode.OpLoadAttr:
		return boxes(in.B)
	case op == bytecode.OpLoadMethod:
		return boxes(in.B) && ti.info.Writes[0].Type.Kind.IsAny()
	case op == bytecode.OpLoadGlobal:
		return true
	case op == bytecode.OpListAppend:
		return boxes(in.A, in.B) && takes(in.A, KindList)
	case op == bytecode.OpSetAdd:
		return boxes(in.A, in.B) && takes(in.A, KindSet)
	}
	return false
}

// emitQuick writes the quick form of the generic instruction pc. Where it does
// not take the operands, the code goes on at u<pc> with the whole instruction,
// after which it comes back at v<pc>.
func (fg *funcGen) emitQuick(pc int) {
	in, info := fg.co.Instrs[pc], &fg.fn.Instrs[pc].info
	slow := fmt.Sprintf("goto u%d", pc)
	box := func(r int32) string { return fg.boxed(int(r), fg.slot(pc, int(r)).Type) }
	// result assigns the Value x, whose test is in ok, to register A.
	result := func(call string) {
		x, ok := fg.scratch("xv"), fg.scratch("ok")
		fg.line("%s, %s = %s\nif !%s {\n%s\n}", x, ok, call, ok, slow)
		r, k := int(in.A), info.Writes[0].Type.Kind
		switch lay := &layouts[k]; {
		case k == KindNone:
			fg.line("if !aotrt.IsNone(%s) {\n%s\n}", x, slow)
		case lay.as != "":
			// The register can be an operand of the whole instruction as well.
			y := fg.scratch(resultScratch(k))
			fg.line("%s, %s = aotrt.%s(%s)\nif !%s {\n%s\n}\n%s = %s", y, ok, lay.as, x, ok, slow, fg.target(r, k), y)
		default:
			fg.line("%s = %s", fg.target(r, k), x)
		}
		fg.setFlag(r)
	}
	if len(fg.loop.goodNames()) > 0 {
		for _, r := range dictsOf(fg.fn, pc) {
			fg.line("if aotrt.IsGlobals(f, %s) {\n%s\n}", box(r), slow)
		}
	}
	switch op := in.Op; {
	case op == bytecode.OpForIter:
		x, state := fg.scratch("xv"), fg.use("step", "int")
		fg.line("%s, %s = aotrt.QuickNext(ts, f, %s)\nif %s != aotrt.IterItem {\nif %s != aotrt.IterEnd {\n%s\n}\n%s\n}",
			x, state, box(in.B), state, state, slow, fg.goTo(pc, int(in.C)))
		fg.line("%s = %s", fg.target(int(in.A), info.Next[0].Type.Kind), x)
		fg.setFlag(int(in.A))
	case op == bytecode.OpJumpIfTrue || op == bytecode.OpJumpIfFalse:
		x, ok := fg.scratch("xb"), fg.scratch("ok")
		cond := x
		if op == bytecode.OpJumpIfFalse {
			cond = "!" + x
		}
		fg.line("%s, %s = aotrt.QuickTruth(%s)\nif !%s {\n%s\n}\nif %s {\n%s\n}", x, ok, box(in.A), ok, slow, cond, fg.goTo(pc, int(in.B)))
	case compareOps[op].cmp != "":
		x, ok := fg.scratch("xb"), fg.scratch("ok")
		fg.line("%s, %s = aotrt.QuickCompare(aotrt.%s, %s, %s)\nif !%s {\n%s\n}", x, ok, compareOps[op].cmp, box(in.B), box(in.C), ok, slow)
		if r, k := int(in.A), info.Writes[0].Type.Kind; k == KindBool {
			fg.line("%s = %s", fg.target(r, k), x)
		} else {
			fg.line("%s = aotrt.Bool(%s)", fg.target(r, k), x)
		}
		fg.setFlag(int(in.A))
	case op == bytecode.OpGetItem:
		result(fmt.Sprintf("aotrt.QuickItem(ts, %s, %s)", box(in.B), box(in.C)))
	case op == bytecode.OpStoreItem:
		fg.line("if !aotrt.QuickStore(ts, %s, %s, %s) {\n%s\n}", box(in.A), box(in.B), box(in.C), slow)
	case op == bytecode.OpIn || op == bytecode.OpNotIn:
		x, ok := fg.scratch("xb"), fg.scratch("ok")
		fg.line("%s, %s = aotrt.QuickHas(ts, %s, %s)\nif !%s {\n%s\n}", x, ok, box(in.C), box(in.B), ok, slow)
		if op == bytecode.OpNotIn {
			x = "!" + x
		}
		fg.line("%s = %s", fg.target(int(in.A), KindBool), x)
		fg.setFlag(int(in.A))
	case op == bytecode.OpNot:
		x, ok := fg.scratch("xb"), fg.scratch("ok")
		fg.line("%s, %s = aotrt.QuickTruth(%s)\nif !%s {\n%s\n}\n%s = !%s", x, ok, box(in.B), ok, slow, fg.target(int(in.A), KindBool), x)
		fg.setFlag(int(in.A))
	case op == bytecode.OpListAppend:
		fg.line("if !aotrt.ListAppend(ts, %s, %s) {\n%s\n}", box(in.A), box(in.B), slow)
	case op == bytecode.OpSetAdd:
		fg.line("if !aotrt.QuickSetAdd(ts, %s, %s) {\n%s\n}", box(in.A), box(in.B), slow)
	case op == bytecode.OpLoadAttr:
		result(fmt.Sprintf("aotrt.QuickAttr(f, %d, %s)", pc, box(in.B)))
	case op == bytecode.OpLoadMethod:
		self := box(in.B)
		if in.A == in.B {
			self = fg.scratch("v")
			fg.line("v = %s", box(in.B))
		}
		result(fmt.Sprintf("aotrt.QuickMethod(f, %d, %s)", pc, self))
		fg.line("%s = %s", fg.target(int(in.A)+1, info.Writes[1].Type.Kind), self)
	case op == bytecode.OpLoadGlobal:
		result(fmt.Sprintf("aotrt.LoadGlobal(ts, f, %d, %d)", pc, in.B))
	default:
		result(fmt.Sprintf("aotrt.QuickBinary(aotrt.Op%s, %s, %s)", op, box(in.B), box(in.C)))
	}
}

// setFlag writes that the Go has given register r a value, where a flag says
// so.
func (fg *funcGen) setFlag(r int) {
	if fg.flags[r] {
		fg.line("%s = true", fg.declare(fg.loopFlag(r), "bool"))
	}
}

// emitGeneric writes the instruction pc of a loop in its generic form.
func (fg *funcGen) emitGeneric(pc int) error {
	if !fg.fn.quick(pc) {
		return fg.emitWhole(pc)
	}
	fg.emitQuick(pc)
	fg.line("v%d:", pc)
	body := fg.body
	fg.body = bytes.Buffer{}
	err := fg.emitWhole(pc)
	fg.body, body = body, fg.body
	fmt.Fprintf(&fg.tail, "u%d:\n%sgoto v%d\n", pc, body.Bytes(), pc)
	return err
}

// emitWhole writes the whole instruction pc, which the interpreter's code does.
func (fg *funcGen) emitWhole(pc int) error {
	in, info := fg.co.Instrs[pc], &fg.fn.Instrs[pc].info
	fg.loopState(&fg.body, -1, pc, fg.fn.Instrs[pc].Live)
	fg.line("aotrt.SetPC(f, %d)", pc)
	raised := fmt.Sprintf("return %s", fg.unwind(pc))
	switch in.Op {
	case bytecode.OpForIter:
		x, r := fg.scratch("xv"), fg.scratch("ok")
		fg.line("%s, %s = aotrt.IterNext(ts, f, %d, aotrt.Local(f, %d))", x, r, pc, in.B)
		fg.line("if %s {\n%s\n}", r, raised)
		fg.line("if %s.IsNULL() {", x)
		fg.genericAgain(pc, int(in.C), "e")
		fg.line("%s\n}", fg.goTo(pc, int(in.C)))
		fg.line("aotrt.SetValue(f, %d, %s)", in.A, x)
		fg.genericAgain(pc, pc+1, "g")
		return fg.takeResults(pc, info.Next)
	case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse:
		x := fg.use("truth", "int")
		fg.line("%s = aotrt.Truth(ts, f, %d, aotrt.Local(f, %d))", x, pc, in.A)
		fg.line("if %s < 0 {\n%s\n}", x, raised)
		op := "=="
		if in.Op == bytecode.OpJumpIfTrue {
			op = "!="
		}
		fg.line("if %s %s 0 {", x, op)
		fg.genericAgain(pc, int(in.B), "e")
		fg.line("%s\n}", fg.goTo(pc, int(in.B)))
		fg.genericAgain(pc, pc+1, "g")
		return nil
	}
	if target, _ := bytecode.ControlFlow(&in); target >= 0 {
		return fmt.Errorf("no generic form of %s", in.Op)
	}
	fg.line("if !aotrt.Exec(ts, f, %d) {\n%s\n}", pc, raised)
	fg.genericAgain(pc, pc+1, "g")
	return fg.takeResults(pc, info.Writes)
}

// genericAgain writes the code after the generic instruction pc on its way to
// the instruction next: what other code may have changed is taken again, and
// where the Go cannot go on, it returns next.
func (fg *funcGen) genericAgain(pc, next int, label string) {
	stop := fmt.Sprintf("%s%d", label, pc)
	fg.body.WriteString(fg.ranPython())
	fg.loopAgain(pc, stop)
	fmt.Fprintf(&fg.tail, "%s:\nreturn %s\n", stop, fg.leaves("aotLoopAfter", pc, next))
}

// takeResults writes the code that takes the results of the generic
// instruction pc, whose types are ws, out of the frame.
func (fg *funcGen) takeResults(pc int, ws []regType) error {
	for _, w := range ws {
		r, k := int(w.Reg), w.Type.Kind
		if fg.loop.temporary(r) && !slices.Contains(fg.liveTemps(pc+1), r) {
			continue
		}
		value := fmt.Sprintf("aotrt.Local(f, %d)", r)
		lay := &layouts[k]
		switch {
		case k == KindNull:
		case k == KindNone:
			fg.line("if !aotrt.IsNone(%s) {\n%s\n}", value, fg.gotoStop(StopCallResult, pc, fmt.Sprintf("g%d", pc)))
		case lay.as != "":
			fg.line("%s, %s = aotrt.%s(%s)", fg.target(r, k), fg.scratch("ok"), lay.as, value)
			fg.line("if !ok {\n%s\n}", fg.gotoStop(StopCallResult, pc, fmt.Sprintf("g%d", pc)))
		case len(lay.vars) == 1 && lay.vars[0].typ == "aotrt.Value":
			fg.line("%s = %s", fg.target(r, k), value)
		default:
			return fmt.Errorf("a generic %s gives %s", fg.co.Instrs[pc].Op, w.Type)
		}
		fg.setFlag(r)
	}
	return nil
}
