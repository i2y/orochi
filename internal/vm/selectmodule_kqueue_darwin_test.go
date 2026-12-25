package vm

import (
	"runtime"
	"testing"
	"weak"
)

// TestKqueueOfItsModule checks that the cleanup of a kqueue object does not refer to
// the module: one that the module, or anything that it leads to, refers to would never
// be collected, and neither would an interpreter that has ended without clearing its
// modules.
func TestKqueueOfItsModule(t *testing.T) {
	ts := newTestThreadState(t)
	kept := func() weak.Pointer[Object] {
		m := PyModule_New(ts, "select")
		if _select_exec(ts, m) < 0 {
			t.Fatal(formatExceptionForPanic(ts))
		}
		state := get_select_state(m)
		state.kqueue_tracking_initialized = true // the function of register_at_fork keeps the module
		kq := newKqueue_Object(ts, state.kqueue_queue_Type, -1)
		if kq.IsNULL() || PyObject_SetAttr(ts, m, PyUnicode_FromString("kept"), kq) < 0 {
			t.Fatal(formatExceptionForPanic(ts))
		}
		runtime.SetFinalizer(kq.O, nil) // as the end of an interpreter does
		return weak.Make(kq.O)
	}()
	for range 10 {
		runtime.GC()
	}
	if kept.Value() != nil {
		t.Error("the kqueue object is still in memory")
	}
}
