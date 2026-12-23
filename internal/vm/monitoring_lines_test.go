package vm

import (
	"os"
	"slices"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// TestMonitoringPrograms compares the events of programs that begin, end, disable
// and restart them in the middle of what they are about.
func TestMonitoringPrograms(t *testing.T) {
	for _, name := range []string{"lines", "branches", "super", "generators", "warmup", "joined", "unstarted", "inside"} {
		t.Run(name, func(t *testing.T) {
			src, err := os.ReadFile("testdata/monitoring_" + name + ".py")
			if err != nil {
				t.Fatal(err)
			}
			wantOut, wantErr, wantStatus := runCPythonFull(t, string(src))
			gotOut, gotErr, gotStatus := runOrochi(string(src))
			if gotStatus != wantStatus || gotErr != wantErr {
				t.Errorf("exit status %d, want %d\n%s", gotStatus, wantStatus, lineDiff(gotErr, wantErr))
			}
			if gotOut != wantOut {
				t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
			}
		})
	}
}

// TestMonitoringWrappers checks which instructions have wrappers for the events of
// lines: the starts, and the instructions that lead to one in its rarer way. A
// callback that returns DISABLE takes them off again.
func TestMonitoringWrappers(t *testing.T) {
	ts := newInitializedThreadState(t)
	main := PyImport_AddModule(ts, "__main__")
	exec := func(src string) {
		t.Helper()
		dict := PyModule_GetDict(ts, main)
		if PyEval_EvalCode(ts, marshalTestCompile(t, ts, src, "<wrappers>").value(), asDict(dict), dict).IsNULL() {
			t.Fatalf("run: %s", formatExceptionForPanic(ts))
		}
	}
	exec(`
import sys
m = sys.monitoring
E = m.events
def loop(xs, f):
    n = 0
    for x in xs:
        n = n + x * 2
        f(n)
    return n
def off(code, *at):
    return m.DISABLE
m.use_tool_id(3, 'wrappers')
for event in E.LINE, E.CALL, E.BRANCH_LEFT, E.BRANCH_RIGHT, E.JUMP, E.PY_RETURN, E.INSTRUCTION:
    m.register_callback(3, event, lambda *args: None)
loop([1, 2, 3], abs)
`)
	co := asFunction(PyObject_GetAttrString(ts, main, "loop")).funcCode
	before := slices.Clone(co.code)
	wrapped := func(kind uint16) (ops []bytecode.Op) {
		for pc := range co.code {
			if co.code[pc].Op == opMonitoring && co.coMonitoring.wrappers[pc]&kind != 0 {
				ops = append(ops, co.coMonitoring.generic[pc].Op)
			}
		}
		return ops
	}

	exec("m.set_local_events(3, loop.__code__, E.LINE)\nloop([1, 2, 3], abs)\n")
	// Line 3 has two: the load of xs, and the ForIter, where the body jumps to.
	if lines := wrapped(monWrapLine); len(lines) != 6 {
		t.Errorf("the starts of lines are %v, not six", lines)
	}
	if edges := wrapped(monWrapEdge); !slices.Equal(edges, []bytecode.Op{bytecode.OpGetIter}) {
		t.Errorf("the instructions that mark their way are %v, not GetIter", edges)
	}
	if all := wrapped(0xffff); len(all) != 7 {
		t.Errorf("%v have wrappers", all)
	}

	for _, events := range []string{"E.LINE", "E.LINE | E.CALL | E.BRANCH_LEFT | E.BRANCH_RIGHT | E.JUMP | E.PY_RETURN | E.INSTRUCTION"} {
		exec("for event in E.LINE, E.CALL, E.BRANCH_LEFT, E.BRANCH_RIGHT, E.JUMP, E.PY_RETURN, E.INSTRUCTION:\n" +
			"    m.register_callback(3, event, off)\n" +
			"m.restart_events()\nm.set_local_events(3, loop.__code__, " + events + ")\n")
		if len(wrapped(0xffff)) < 7 {
			t.Errorf("%s: %v have wrappers", events, wrapped(0xffff))
		}
		exec("for _ in range(3): loop([1, 2, 3], abs)\n")
		if left := wrapped(0xffff); len(left) != 0 {
			t.Errorf("%s: %v have wrappers after DISABLE", events, left)
		}
		for pc := range before {
			if in := co.code[pc]; in.Op.Base() != before[pc].Op.Base() || in.Flags != before[pc].Flags {
				t.Errorf("%s: instruction %d is %v after DISABLE, not %v", events, pc, in, before[pc])
			}
		}
	}

	exec("m.set_local_events(3, loop.__code__, 0)\nm.free_tool_id(3)\n")
	for pc := range before {
		if co.code[pc].Op.Base() != before[pc].Op.Base() || co.code[pc].Flags != before[pc].Flags {
			t.Errorf("instruction %d is %v after the events, not %v", pc, co.code[pc], before[pc])
		}
	}
}
