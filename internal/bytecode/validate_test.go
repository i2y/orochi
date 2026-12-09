package bytecode

import "testing"

func validTestCode() *Code {
	return &Code{Name: "x", QualName: "x", Filename: "x", NRegs: 1,
		Consts: []Const{{Kind: ConstInt, Int: 1}}, Names: []string{"x"},
		Instrs:    []Instr{{Op: OpLoadConst, A: 0, B: 0}, {Op: OpReturn, A: 0}},
		Positions: []Position{{Line: 1}, {Line: 1}}}
}

func TestValidateAcceptsValidCode(t *testing.T) {
	if err := Validate(validTestCode()); err != nil {
		t.Fatal(err)
	}
}

func TestValidateRejectsBadOperands(t *testing.T) {
	co := validTestCode()
	co.Instrs[0].A = 99
	if err := Validate(co); err == nil {
		t.Fatal("bad register accepted")
	}
	co = validTestCode()
	co.Instrs = append(co.Instrs, Instr{Op: OpNop})
	if err := Validate(co); err == nil {
		t.Fatal("missing position accepted")
	}
	co = validTestCode()
	co.Handlers = []Handler{{Start: 0, End: 1, Target: 99, Reg: 0}}
	if err := Validate(co); err == nil {
		t.Fatal("bad handler accepted")
	}
}
