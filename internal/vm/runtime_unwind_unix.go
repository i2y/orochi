//go:build darwin || linux

package vm

import "syscall"

// The parts of runtime_unwind.go for modules that Windows does not have.

// sigint_handler returns the handler of SIGINT, or NULL.
func sigint_handler(ts *ThreadState) Value {
	if s := signal_state_or_finished(ts.interp); s != nil {
		return get_handler(s, int(syscall.SIGINT))
	}
	return NULL
}

// sigint_unwind puts handler back where asyncio.run(), which has not ended, has its own, a
// functools.partial.
func sigint_unwind(ts *ThreadState, handler Value) {
	if s := signal_state_or_finished(ts.interp); s != nil {
		if h := get_handler(s, int(syscall.SIGINT)); !handler.IsNULL() && !Is(h, handler) && !h.IsNULL() && Py_IS_TYPE(h, &partial_type) {
			set_handler(s, int(syscall.SIGINT), handler)
		}
	}
}

// files_unwind releases the locks of the buffered files that ts has taken since mark, and
// what the sandbox holds for the calls since then.
func files_unwind(ts *ThreadState, mark *HostMark) {
	interp := ts.interp
	sandboxUnpin(ts, mark.had().pins)
	for i := range interp.fin.registry {
		o := interp.fin.registry[i].wp.Value()
		if o == nil || !PyObject_TypeCheck(Value{O: o}, &PyBufferedReader_Type) && !PyObject_TypeCheck(Value{O: o}, &PyBufferedWriter_Type) &&
			!PyObject_TypeCheck(Value{O: o}, &PyBufferedRandom_Type) {
			continue
		}
		if b := buffered_CAST(Value{O: o}); b.lock != nil && b.owner == PyThread_get_thread_ident(ts) && int32(b.hostCall-mark.call) >= 0 {
			LEAVE_BUFFERED(b)
		}
	}
}
