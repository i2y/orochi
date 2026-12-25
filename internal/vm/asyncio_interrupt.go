// The interrupt of a Run and the memory limit in the code of asyncio.
//
// orochi: the KeyboardInterrupt of a cancellation (cancel.go) and the MemoryError of
// the memory limit (memlimit.go) are raised where the eval breaker is checked: at any
// call and any jump. In the code of asyncio that would come at places where its work
// is half done, and asyncio has to go on afterwards: asyncio.run() cancels the tasks
// that are left and waits until their handlers have run, and so does the event loop of
// an Execute with a top-level await. When the loop has taken a callback from its queue
// and has not called it yet, an exception loses it, and its task never goes on. When
// TaskGroup.create_task has put a task in its set and has not asked it to tell when it
// ends, the group waits for the task for ever. asyncio.run() handles SIGINT for this
// reason, instead of the KeyboardInterrupt.
//
// So both exceptions wait while asyncio works (in_asyncio). They are raised in the next
// function of the program or of another library, or by the event loop after a turn, when
// all its callbacks are in their places. This is soon, as a turn runs what was ready at
// its start, and the builtins that wait or run long are interrupted at once, whoever
// calls them: the loop's wait for events too. The interrupt waits until the end of the
// grace at most, when it is raised everywhere, and the MemoryError until another
// collection finds the memory over the limit (memory_waits), so that a function that
// gives itself out as one of asyncio gains nothing.

package vm

import (
	"slices"
	"strings"
)

// in_asyncio reports whether ts is in the middle of what asyncio does itself. The
// functions of the standard library that asyncio calls for it belong to that: they
// register a file, make a socket or start a thread. The callbacks and coroutines that
// the event loop runs for the program do not, whichever module has them.
func in_asyncio(ts *ThreadState) bool {
	top := _PyThreadState_GetFrame(ts)
	for frame := top; frame != nil; frame = _PyFrame_GetFirstComplete(frame.previous) {
		if frame.fGlobals == nil {
			continue
		}
		module, function := frame_module(frame), _PyFrame_GetCode(frame).coName.goString()
		if module == "orochi._await" || strings.HasPrefix(module, "asyncio.") {
			switch function {
			case "<module>": // its import
				return false
			case "run_forever": // between two turns of the loop
				return frame != top || ts.asyncioRunningLoop.IsNULL()
			case "_run": // of a Handle, which calls a callback
				return frame == top
			}
			return true
		}
		if !of_stdlib(module) {
			return false
		}
	}
	return false
}

// of_stdlib reports whether module is the __name__ of a module of the standard library,
// or that of the functions that collections.namedtuple makes.
func of_stdlib(module string) bool {
	name, _, _ := strings.Cut(module, ".")
	_, found := slices.BinarySearch(_Py_stdlib_module_names, name)
	return found || strings.HasPrefix(name, "namedtuple_")
}

// frame_module returns the __name__ in the globals of frame, or "". It runs no Python
// code.
func frame_module(frame *_PyInterpreterFrame) string {
	var hint dictEntryHint
	if !hint.find(frame.fGlobals, _Py_ID.__name__) || !PyUnicode_Check(hint.value) {
		return ""
	}
	name, _ := PyUnicode_AsGoString(hint.value)
	return name
}

// cancel_checked is _PyThreadState_CheckCancel for the eval breaker, at which the
// interrupt waits in the code of asyncio while the grace lasts.
func cancel_checked(ts *ThreadState) int {
	c := ts.cancel
	if c == nil || c.stage.Load() == cancelSoft && (cancel_handling(ts, c) || in_asyncio(ts)) {
		return 0
	}
	return _PyThreadState_CheckCancel(ts)
}

// memory_waits reports whether the memory limit's work of _PY_MEMORY_BIT waits, as ts
// runs the code of asyncio: until ts leaves it, or until a collection after the one
// that was the last when it began to wait finds the memory over the limit.
func memory_waits(ts *ThreadState) bool {
	if !in_asyncio(ts) {
		return false
	}
	found := memOverCycle.Load() + 1
	if ts.memoryWaits == 0 {
		ts.memoryWaits = found
	}
	return ts.memoryWaits == found
}

// PyThreadState_EndEventLoop makes ts, which runs no code now, forget the event loop
// that ran in it. Code that was cut off, by the end of the grace or by a panic of the
// host, leaves it: every asyncio.run() of the next code would find a running loop.
func PyThreadState_EndEventLoop(ts *ThreadState) {
	loop := ts.asyncioRunningLoop
	if loop.IsNULL() {
		return
	}
	// What _run_forever_cleanup() does: the loop itself can run again.
	d := PyObject_GenericGetDict(ts, loop, nil)
	if !d.IsNULL() && !PyDict_GetItemString(ts, d, "_thread_id").IsNULL() {
		PyDict_SetItemString(ts, d, "_thread_id", Py_None)
		PyDict_SetItemString(ts, d, "_stopping", Py_False)
		PyDict_SetItemString(ts, d, "_old_agen_hooks", Py_None)
	}
	PyErr_Clear(ts) // of a loop without a __dict__
	ts.asyncioRunningLoop, ts.asyncioRunningTask = NULL, NULL
	ts.asyncGenFirstiter, ts.asyncGenFinalizer = NULL, NULL
}
