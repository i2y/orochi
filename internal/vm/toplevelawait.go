// What the root package's Executor needs of the interpreter to run code with
// an await at its top level, on an event loop of its own (executor_await.go).
// orochi's own.

package vm

// PyCode_IsCoroutine reports whether evaluating code gives a coroutine: the
// code of a module or of an expression has an await at its top level
// (PyCF_ALLOW_TOP_LEVEL_AWAIT).
func PyCode_IsCoroutine(code Value) bool {
	return PyCode_Check(code) && asCode(code).coFlags&CO_COROUTINE != 0
}

// PyInterruptHelpers_New returns three functions for the Python code that runs
// the event loop, which goes on with the loop while it handles the interrupt of
// the Run (cancel.go):
//
//   - outside(f, *args) calls f as if the callers of outside handled no
//     exception. The loop runs below an except clause that handles the
//     interrupt, and the code of the main task does not: when a handler of that
//     code swallows the interrupt, it is raised again where the handler ends.
//   - handles(coro, exc) reports whether the suspended coroutine coro, or one
//     that it awaits, handles exc or an exception that was raised while exc was
//     handled.
//   - waiting(coro) returns the traceback of an exception that would be raised
//     where the suspended coroutine coro waits, or None.
func PyInterruptHelpers_New() (outside, handles, waiting Value) {
	return PyCFunction_NewEx(&interruptOutsideDef, NULL, NULL),
		PyCFunction_NewEx(&interruptHandlesDef, NULL, NULL),
		PyCFunction_NewEx(&coroWaitingDef, NULL, NULL)
}

// PyCoro_FirstIn reports whether v is a list or tuple whose first item is a
// coroutine.
func PyCoro_FirstIn(v Value) bool {
	var items []Value
	switch {
	case PyList_Check(v):
		items = asList(v).ObItem
	case PyTuple_Check(v):
		items = asTuple(v).ObItem
	}
	return len(items) != 0 && !items[0].IsNULL() && PyCoro_CheckExact(items[0])
}

var (
	interruptOutsideDef = PyMethodDef{MlName: "outside", MlMeth: methFastcall(interrupt_outside), MlFlags: METH_FASTCALL}
	interruptHandlesDef = PyMethodDef{MlName: "handles", MlMeth: methFastcall(interrupt_handles), MlFlags: METH_FASTCALL}
	coroWaitingDef      = PyMethodDef{MlName: "waiting", MlMeth: methO(coro_waiting), MlFlags: METH_O}
)

func interrupt_outside(ts *ThreadState, self Value, args []Value) Value {
	if len(args) == 0 {
		PyErr_SetString(ts, PyExc_TypeError, "outside() needs a function")
		return NULL
	}
	before := ts.handlersEnd
	ts.handlersEnd = ts.excInfo
	defer func() { ts.handlersEnd = before }()
	return PyObject_Vectorcall(ts, args[0], args[1:], nil)
}

func interrupt_handles(ts *ThreadState, self Value, args []Value) Value {
	if len(args) != 2 {
		PyErr_SetString(ts, PyExc_TypeError, "handles() takes a coroutine and an exception")
		return NULL
	}
	for _, gen := range awaitChain(args[0]) {
		if cancel_caused(objectValue(gen.giFrame.excState.excValue), args[1]) {
			return Py_True
		}
	}
	return Py_False
}

func coro_waiting(ts *ThreadState, self, coro Value) Value {
	if tb := PyCoro_Traceback(ts, coro); !tb.IsNULL() {
		return tb
	}
	return Py_None
}

// awaitChainMax bounds the coroutines of an awaitChain.
const awaitChainMax = 10000

// awaitChain returns the suspended coroutine (or generator) coro and those that
// it awaits, the outermost first: each has a frame.
func awaitChain(coro Value) []*PyGenObject {
	var chain []*PyGenObject
	for len(chain) < awaitChainMax && !coro.IsNULL() && (PyCoro_CheckExact(coro) || PyGen_CheckExact(coro) || PyAsyncGen_CheckExact(coro)) {
		gen := _PyGen_CAST(coro)
		if !FRAME_STATE_SUSPENDED(gen.giFrameState) {
			break
		}
		chain = append(chain, gen)
		coro = _PyGen_yf(gen)
	}
	return chain
}

// PyCoro_Traceback returns the traceback of an exception that would be raised
// where the suspended coroutine coro waits, or NULL, without an exception, when
// it is not suspended. It runs no Python code.
func PyCoro_Traceback(ts *ThreadState, coro Value) Value {
	chain := awaitChain(coro)
	tb := NULL
	for i := len(chain) - 1; i >= 0; i-- {
		gen := chain[i]
		frame := _PyFrame_GetFrameObject(gen.iframe())
		if frame == nil {
			continue
		}
		if gen.iframe().gen == nil {
			frame.setGenerator(gen)
		}
		tb = _PyTraceBack_FromFrame(ts, tb, frame)
	}
	return tb
}

// PyException_TrimTraceback takes the frames that are not of the program out of
// the traceback of exc and out of those of the exceptions that it shows (causes,
// contexts and the members of groups): the frames at the start whose module is
// one of leading, and the frames of the modules of everywhere. The module of a
// frame is the __name__ of its globals. It reports whether frames are left in
// the traceback of exc. The traceback of another exception that has frames of
// leading only, one that asyncio raised and caught itself, stays.
//
// It runs no Python code, which could change the tracebacks meanwhile, and so
// nothing interrupts it: it looks at trimMax exceptions and entries of
// tracebacks at most, from exc on, and leaves the others as they are.
func PyException_TrimTraceback(ts *ThreadState, exc Value, leading, everywhere func(module string) bool) bool {
	t := &tracebackTrim{leading: leading, everywhere: everywhere, left: trimMax, modules: map[*DictObject]string{}}
	todo := []Value{exc}
	seen := map[*Object]bool{exc.O: true}
	for len(todo) != 0 && t.left > 0 {
		v := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		t.trim(ts, v, v.O == exc.O)
		add := func(x Value) {
			t.left--
			if !x.IsNULL() && PyExceptionInstance_Check(x) && !seen[x.O] {
				seen[x.O] = true
				todo = append(todo, x)
			}
		}
		add(PyException_GetCause(v))
		add(PyException_GetContext(v))
		if _PyBaseExceptionGroup_Check(v) {
			if members := cast[PyBaseExceptionGroupObject](v.O).excs; PyTuple_Check(members) {
				for _, x := range asTuple(members).ObItem {
					if t.left <= 0 {
						break
					}
					add(x)
				}
			}
		}
	}
	tb := PyException_GetTraceback(exc)
	return !tb.IsNULL() && !Is(tb, Py_None)
}

// trimMax bounds the work of PyException_TrimTraceback to some tens of
// milliseconds. Python code can make tracebacks of any length, and have many
// exceptions share them.
const trimMax = 1 << 20

// tracebackTrim is the work of a PyException_TrimTraceback.
type tracebackTrim struct {
	leading, everywhere func(module string) bool
	// left is what is left of trimMax.
	left int
	// modules are the results of module, by the globals.
	modules map[*DictObject]string
}

func (t *tracebackTrim) trim(ts *ThreadState, exc Value, all bool) {
	v := PyException_GetTraceback(exc)
	if v.IsNULL() || !PyTraceBack_Check(v) {
		return
	}
	first := asTraceback(v)
	tb := first
	for tb != nil {
		if t.left <= 0 {
			return
		}
		if module := t.module(tb.tbFrame); !t.leading(module) && !t.everywhere(module) {
			break
		}
		tb = tb.tbNext
	}
	if tb == nil && !all && !t.everywhere(t.module(first.tbFrame)) {
		return
	}
	for e := tb; e != nil && t.left > 0; e = e.tbNext {
		for e.tbNext != nil && t.left > 0 && t.everywhere(t.module(e.tbNext.tbFrame)) {
			e.tbNext = e.tbNext.tbNext
		}
	}
	switch {
	case tb == nil:
		PyException_SetTraceback(ts, exc, Py_None)
	case tb != first:
		PyException_SetTraceback(ts, exc, valueOf(tb))
	}
}

// module returns the __name__ of the globals of frame, or "". It compares no
// keys but those that are exactly str, as another could run Python code.
func (t *tracebackTrim) module(frame *PyFrameObject) string {
	t.left--
	if frame == nil || frame.fFrame == nil || frame.fFrame.fGlobals == nil {
		return ""
	}
	globals := frame.fFrame.fGlobals
	name, ok := t.modules[globals]
	if !ok {
		var pos int
		var k, v Value
		for PyDict_Next(globals.value(), &pos, &k, &v) {
			if PyUnicode_CheckExact(k) && _PyUnicode_EqualToASCIIString(asStr(k), "__name__") {
				if PyUnicode_Check(v) {
					name, _ = PyUnicode_AsGoString(v)
				}
				break
			}
		}
		t.modules[globals] = name
	}
	return name
}
