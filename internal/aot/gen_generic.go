package aot

import (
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

// emitGeneric writes the instruction pc of a loop in its generic form.
func (fg *funcGen) emitGeneric(pc int) error {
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
		if fg.flags[r] {
			fg.line("%s = true", fg.declare(fg.loopFlag(r), "bool"))
		}
	}
	return nil
}
