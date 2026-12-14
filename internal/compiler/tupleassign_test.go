package compiler

import (
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// TestTupleAssignElimination locks in the register form of flowgraph.c's
// small BUILD_TUPLE + UNPACK_SEQUENCE transformation: exact one-to-three
// element unpackings of a tuple display have no transient tuple operation.
func TestTupleAssignElimination(t *testing.T) {
	mod := parseWithCPython(t, "def f(x):\n    a, b = 1, x\n    a, b = b, a\n    return a, b\n", "exec")
	co, ex := Compile(mod, "<test>", "exec", nil, 0, nil, nil)
	if ex != nil {
		t.Fatalf("%s: %s", ex.Type, ex.Msg)
	}
	var fn *bytecode.Code
	for _, c := range co.Consts {
		if c.Kind == bytecode.ConstCode && c.Code != nil && c.Code.Name == "f" {
			fn = c.Code
		}
	}
	if fn == nil {
		t.Fatal("f's code object not found")
	}
	for pc, in := range fn.Instrs {
		line := fn.Positions[pc].Line
		if (in.Op == bytecode.OpBuildTuple || in.Op == bytecode.OpUnpackSequence) && (line == 2 || line == 3) {
			t.Errorf("instruction %d still builds or unpacks the transient tuple:\n%s", pc, fn.Disassemble())
		}
	}
	if err := bytecode.Validate(fn); err != nil {
		t.Fatal(err)
	}
}
