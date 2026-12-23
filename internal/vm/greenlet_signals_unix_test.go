//go:build darwin || linux

package vm

import "testing"

// TestUnwindLeavesSignals: a signal and an asynchronous exception that come while a
// greenlet is unwound are left for the next one. The Go code that is unwound does not
// wait any more.
func TestUnwindLeavesSignals(t *testing.T) {
	g := newGILTest(t)
	ts := g.ts
	if PyInit__greenlet(ts).IsNULL() {
		t.Fatal(formatExceptionForPanic(ts))
	}
	run := func(src string) {
		t.Helper()
		if err := g.run(ts, src); err != "" {
			t.Fatal(err)
		}
	}
	run(`
import _signal
got = []
old = _signal.signal(_signal.SIGINT, lambda signum, frame: got.append(signum))
`)
	defer run("_signal.signal(_signal.SIGINT, old or _signal.SIG_DFL)\n")
	unwind := func(on bool) {
		if ts.unwinds = on; on {
			_Py_set_eval_breaker_bit(ts, _PY_UNWIND_BIT)
		} else {
			_Py_unset_eval_breaker_bit(ts, _PY_UNWIND_BIT)
		}
	}

	ends := func() {
		t.Helper()
		if PyErr_CheckSignals(ts) != -1 || !PyErr_ExceptionMatches(ts, greenletModuleStateOf(ts).greenletExit) {
			t.Error("a wait would go on, or end with another exception")
		}
		PyErr_Clear(ts)
	}
	unwind(true)
	ends()
	PyErr_SetInterrupt(ts.interp)
	ends()
	unwind(false)
	if got := reprOf(t, ts, g.get("got")); got != "[]" {
		t.Errorf("the handler ran: %s", got)
	}
	run("for i in range(3): pass\n")
	if got := reprOf(t, ts, g.get("got")); got != "[2]" {
		t.Errorf("the signals that the handler got: %s, want [2]", got)
	}

	unwind(true)
	PyThreadState_SetAsyncExc(ts, PyThread_get_thread_ident(ts), typeValue(PyExc_ValueError))
	ends()
	unwind(false)
	if PyErr_CheckSignals(ts) != -1 || !PyErr_ExceptionMatches(ts, PyExc_ValueError) {
		t.Error("the asynchronous exception is lost")
	}
	PyErr_Clear(ts)
}
