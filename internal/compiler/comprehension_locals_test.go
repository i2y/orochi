package compiler

import (
	"slices"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/parser"
)

// compileFunction compiles src as a module and returns the code object of
// the function name, found anywhere in it.
func compileFunction(t *testing.T, src, name string) *bytecode.Code {
	t.Helper()
	mod, exc := parser.ParseString([]byte(src), "<test>", parser.Py_file_input, nil, nil)
	if exc != nil {
		t.Fatalf("%s: %s", exc.Type, exc.Msg)
	}
	co, exc := Compile(mod, "<test>", "exec", nil, 0, []byte(src), nil)
	if exc != nil {
		t.Fatalf("%s: %s", exc.Type, exc.Msg)
	}
	var find func(c *bytecode.Code) *bytecode.Code
	find = func(c *bytecode.Code) *bytecode.Code {
		if c.Name == name {
			return c
		}
		for _, k := range c.Consts {
			if k.Kind == bytecode.ConstCode && k.Code != nil {
				if f := find(k.Code); f != nil {
					return f
				}
			}
		}
		return nil
	}
	fn := find(co)
	if fn == nil {
		t.Fatalf("function %s not found", name)
	}
	return fn
}

// checkedBefore reports whether the instruction at pc reads the local reg
// only after a CheckFast of it that no write to the local follows.
func checkedBefore(fn *bytecode.Code, pc int, reg int32) bool {
	for i := pc - 1; i >= 0; i-- {
		in := fn.Instrs[i]
		if in.Op == bytecode.OpCheckFast && in.A == reg {
			return true
		}
		if _, writes := bytecode.RegEffects(fn, in); len(writes) != 0 {
			for _, w := range writes {
				if w == reg {
					return false
				}
			}
		}
		if in.Op == bytecode.OpLoadNull && in.A == reg {
			return false
		}
		switch in.Op {
		case bytecode.OpJump, bytecode.OpJumpBackward, bytecode.OpReturn, bytecode.OpRaise, bytecode.OpReraise,
			bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone, bytecode.OpForIter:
			return false
		}
	}
	return false
}

// TestInlinedComprehensionLocalsStayChecked checks that a load of a local that
// an inlined comprehension saved and restored keeps its LOAD_FAST_CHECK where
// the local may be unbound: flowgraph.c's pass makes the restore
// (STORE_FAST_MAYBE_NULL) and the clearing (LOAD_FAST_AND_CLEAR) leave the
// local unsafe, and an argument of that name is no longer bound inside the
// comprehension. The interpreter loop reads registers without checking them.
func TestInlinedComprehensionLocalsStayChecked(t *testing.T) {
	tests := []struct {
		name, src, fn string
		local         string // the local whose load is checked
		op            bytecode.Op
		loads, bound  int // the loads of the local, and those that CPython 3.15.3 makes LOAD_FAST
	}{
		{"restored unbound", `
def f(c):
    if c:
        scale = 1
    else:
        pairs = [(scale, u) for u, scale in c.items()]
        for scale, u in pairs:
            break
    return 1 / scale, c, c
`, "f", "scale", bytecode.OpTrueDivide, 1, 0},
		// The return is short: each of the three paths to it has its own, and
		// the local may be unbound on that from the end of the for loop.
		{"restored unbound on one path", `
def f(c):
    if c:
        scale = 1
    else:
        pairs = [(scale, u) for u, scale in c.items()]
        for scale, u in pairs:
            break
    return 1 / scale
`, "f", "scale", bytecode.OpTrueDivide, 3, 2},
		{"argument cleared", `
def f(x, w, v):
    return [z for z in w for q in x + w for x in v]
`, "f", "x", bytecode.OpAdd, 1, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			fn := compileFunction(t, tc.src, tc.fn)
			reg := int32(-1)
			for i, n := range fn.LocalsPlusNames {
				if n == tc.local {
					reg = int32(i)
				}
			}
			if reg < 0 {
				t.Fatalf("local %s not found", tc.local)
			}
			loads, bound := 0, 0
			for pc, in := range fn.Instrs {
				reads, _ := bytecode.RegEffects(fn, in)
				if in.Op != tc.op || !slices.Contains(reads, reg) {
					continue
				}
				loads++
				if !checkedBefore(fn, pc, reg) {
					bound++
				}
			}
			if loads != tc.loads || bound != tc.bound {
				t.Errorf("%d instructions %s read %s, %d of them without a check, want %d and %d:\n%s", loads, tc.op, tc.local, bound, tc.loads, tc.bound, fn.Disassemble())
			}
			if err := bytecode.Validate(fn); err != nil {
				t.Fatal(err)
			}
		})
	}
}
