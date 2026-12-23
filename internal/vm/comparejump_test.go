package vm

import (
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// TestIntJumpForms checks which comparisons run with their jump as one
// instruction for two ints (bytecode.OpLtIntJump): all with a jump behind them
// from the start, none after other operands, and none in code whose jumps have
// events, where that instruction would leave the events out.
func TestIntJumpForms(t *testing.T) {
	ts := newInitializedThreadState(t)
	co := marshalTestCompile(t, ts, `
import sys
def variable(a, b):
    if a < b: n = 1
    if a <= b: n = 1
    if a == b: n = 1
    if a != b: n = 1
    if a > b: n = 1
    if a >= b: n = 1
def constant(a, b):
    if a < 5: n = 1
    if a <= 5: n = 1
    if a == 5: n = 1
    if a != 5: n = 1
    if a > 5: n = 1
    if a >= 5: n = 1
def value(a, b):
    return a < b, a < 5
def constant_first(a, b):
    if 5 < a: return 1
def text(a, b):
    if a == "x": return 1
functions = variable, constant, value, constant_first, text
def run(a, b):
    for f in functions:
        try:
            f(a, b)
        except TypeError:
            pass
def events(names):
    m = sys.monitoring
    if names:
        m.use_tool_id(3, "test")
    for f in functions:
        m.set_local_events(3, f.__code__, sum(getattr(m.events, n) for n in names))
    if not names:
        m.free_tool_id(3)
`, "<comparisons>")
	globals := PyModule_GetDict(ts, PyImport_AddModule(ts, "__main__"))
	exec := func(co *PyCodeObject) {
		t.Helper()
		if PyEval_EvalCode(ts, co.value(), asDict(globals), globals).IsNULL() {
			t.Fatalf("run: %s", formatExceptionForPanic(ts))
		}
	}
	exec(co)
	check := func(when string, want map[string]int) {
		t.Helper()
		for _, name := range []string{"variable", "constant", "value", "constant_first", "text"} {
			got, code := 0, asFunction(PyDict_GetItemString(ts, globals, name)).funcCode
			for pc, in := range code.code {
				if !in.Op.RunsNext() {
					continue
				}
				got++
				if in.Flags&bytecode.InstrFlagFusedBranch == 0 {
					t.Errorf("%s: %s, instruction %d: %s without the flag of its jump", when, name, pc, in.Op)
				}
			}
			if got != want[name] {
				t.Errorf("%s: %s has %d comparisons that run their jump, want %d", when, name, got, want[name])
			}
		}
	}
	src := func(s string) { t.Helper(); exec(marshalTestCompile(t, ts, s, "<comparisons>")) }

	src("run(3, 2)\nrun(5, 5)\nrun(9, 9)\n")
	ints := map[string]int{"variable": 6, "constant": 6}
	check("after ints", ints)
	for _, event := range []string{"BRANCH_LEFT", "BRANCH_RIGHT", "JUMP", "LINE", "INSTRUCTION"} {
		src("events(['" + event + "'])\nrun(5, 5)\n")
		if event != "JUMP" { // no instruction of these functions has it
			check("with the events "+event, nil)
		}
		src("events([])\nrun(5, 5)\n")
		check("after the events "+event, ints)
	}
	src("variable.__code__ = variable.__code__.replace()\n")
	check("in a copy that has not run", map[string]int{"constant": 6})
	src("run(3.0, 2)\n")
	check("after floats", nil)
	src("for _ in range(100): run(3, 2); run(5, 5); run(7, 8)\n")
	check("after ints again", nil)
}
