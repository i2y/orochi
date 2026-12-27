package aot

import (
	"fmt"

	"github.com/i2y/orochi/internal/bytecode"
)

// operator is the operator whose method the code calls: the Go of its constant
// and of its operands (calledFunc.op).
type operator struct {
	op, left, right string
}

// enter is the Go statement before the call of a method that can run Python
// code, and result the Go of the result for r, that of the method.
func (o *operator) enter() string { return fmt.Sprintf("aotrt.EnterOperator(ts, %s)", o.op) }

func (o *operator) result(r string) string {
	return fmt.Sprintf("aotrt.OperatorResult(ts, %s, %s, %s, %s)", o.op, o.left, o.right, r)
}

// emitOperator writes the call of the method of an operator: the question for the
// method, as a LoadMethod asks it, the tests that an operator has besides those of
// a call, and the call.
func emitOperator(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	o := info.Data.(*operatorCall)
	self, fns := int(o.self), fg.g.callFuncs(o.method)
	op := &operator{op: "aotrt.Op" + in.Op.String(), left: fg.box(pc, int(in.B)), right: "aotrt.None()"}
	if o.other >= 0 {
		op.right = fg.box(pc, int(in.C))
	}
	kind := "Operator"
	if o.self != in.B {
		kind = "Reflected"
	}
	v, k := fg.member(pc, self, fmt.Sprintf("{Kind: aotrt.Member%s, Name: %q, Funcs: %s}", kind, o.method.name, funcList(fns)))
	fg.gf.asks = true
	m := methodChoice{fns: fns, op: op, regs: []int{self, int(o.other)}}
	fg.choose(pc, v, k, &m)
	if o.other >= 0 && fg.kind(pc, int(o.other)).IsAny() {
		fg.stopIf(StopOperator, fmt.Sprintf("!aotrt.PlainRight(%s, %s)", op.left, op.right), pc)
	}
	if fg.framed() {
		fg.stopIf(StopCRecursion, "!aotrt.MayOperate(ts, aotrt.Room(ts))", pc)
	}
	return fg.callChoice(pc, in, fg.fn.Instrs[pc].Call, m)
}

// emitNotImplemented leaves the return of NotImplemented to the interpreter.
func emitNotImplemented(fg *funcGen, pc int, in bytecode.Instr, info opInfo) error {
	fg.stopNow(StopRaise, pc)
	return nil
}

// choose writes the test that the member k of the view v is one of the functions
// that m chooses between, and where m finds which.
func (fg *funcGen) choose(pc int, v *objectView, k int, m *methodChoice) {
	if fg.framed() {
		m.value = fg.temp("aotrt.Value")
		fg.line("%s = %s.Method(%d)", m.value, v.view(), k)
		fg.stopIf(StopMethod, m.value+".IsNULL()", pc)
		return
	}
	if len(m.fns) > 1 {
		m.index = fg.scratch("which")
	}
	fg.stopUnless(m.index, fmt.Sprintf("%s.Which(%d)", v.view(), k), len(m.fns), pc)
}
