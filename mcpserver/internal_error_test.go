package mcpserver

import (
	"fmt"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/vm"
)

// The binary of the tests has a built-in module _mistake, whose function makes a mistake
// in the code of internal/vm, with what it never gets from Python code.
func init() {
	def := &vm.PyModuleDef{MName: "_mistake",
		MMethods: []vm.PyMethodDef{{MlName: "pointer", MlFlags: vm.METH_FASTCALL,
			MlMeth: func(*vm.ThreadState, vm.Value, []vm.Value) vm.Value { vm.PyErr_Clear(nil); return vm.Py_None }}},
	}
	vm.PyImport_AppendInittab("_mistake", func(ts *vm.ThreadState) vm.Value { return vm.PyModule_FromDef(ts, def) })
}

// TestInternalError ends the session by a mistake of orochi's own: the result says that it
// is lost and why, without the stack, the log has the stack, and the server goes on.
func TestInternalError(t *testing.T) {
	logs := make(chan string, 10)
	c := initializedConn(t, Options{Logf: func(format string, args ...any) { logs <- fmt.Sprintf(format, args...) }}, "2025-06-18")
	callPython(t, c, 10, "x = 1")
	for id := 11; id < 14; id++ {
		r := callPython(t, c, id, "print('before', flush=True)\nimport _mistake; _mistake.pointer()")
		text := toolResultText(t, r)
		if !toolIsError(t, r) || !strings.Contains(text, "before") || !strings.Contains(text, "an internal error of the interpreter") ||
			!strings.Contains(text, "in a new session") || strings.Contains(text, "goroutine") {
			t.Errorf("the result is %q", text)
		}
		if s := structured(t, r); s["session_lost"] != true || s["stop"] != "crash" || strings.Contains(fmt.Sprint(s), "goroutine") {
			t.Errorf("structured: %v", s)
		}
		if got := <-logs; !strings.HasPrefix(got, "the session was lost: orochi: the interpreter has ended: an internal error in vm.") || !strings.Contains(got, "internal/vm.PyErr_Clear") {
			t.Errorf("log: %s", got)
		}
	}
	if text := toolResultText(t, callPython(t, c, 20, "'x' in globals(), 41 + 1")); !strings.Contains(text, "(False, 42)") {
		t.Errorf("afterwards: %q", text)
	}
}
