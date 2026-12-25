// Translates the traceback object of Python/traceback.c of CPython 3.15.3.
// The printing of tracebacks (PyTraceBack_Print) is in pythonrun_display.go,
// the dumps of faulthandler and of fatal errors are in traceback_dump.go.

package vm

// PyTracebackObject is a traceback entry.
type PyTracebackObject struct {
	Object
	tbNext  *PyTracebackObject
	tbFrame *PyFrameObject
	// tbLasti is tb_lasti when it was given to traceback(). orochi: in a
	// traceback that the interpreter made it is tbInstruction and the index of
	// orochi's instruction, whose offset is found when a program asks for it
	// (tb_lasti).
	tbLasti  int
	tbLineno int
}

// tbInstruction is past every value that a C int has.
const tbInstruction = 1 << 40

// tb_lasti returns the tb_lasti of tb.
func tb_lasti(tb *PyTracebackObject) int {
	if tb.tbLasti < tbInstruction {
		return tb.tbLasti
	}
	// throw() raises where the generator goes on.
	return suspendedOffset(_PyFrame_GetCode(tb.tbFrame.fFrame), tb.tbLasti-tbInstruction)
}

// PyTraceBack_Type is the type of tracebacks.
var PyTraceBack_Type TypeObject

// PyTraceBack_Check reports whether op is a traceback.
func PyTraceBack_Check(op Value) bool { return Py_IS_TYPE(op, &PyTraceBack_Type) }

// asTraceback returns the traceback op refers to.
func asTraceback(op Value) *PyTracebackObject { return cast[PyTracebackObject](op.O) }

// tb_create_raw returns a traceback entry for frame on top of next.
func tb_create_raw(ts *ThreadState, next *PyTracebackObject, frame *PyFrameObject, lasti, lineno int) Value {
	if frame == nil {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	return valueOf(&PyTracebackObject{Object: Object{ObType: &PyTraceBack_Type},
		tbNext: next, tbFrame: frame, tbLasti: lasti, tbLineno: lineno})
}

var tbNewParser = _PyArg_Parser{keywords: []string{"tb_next", "tb_frame", "tb_lasti", "tb_lineno"}, fname: "traceback"}

// tb_new is traceback(tb_next, tb_frame, tb_lasti, tb_lineno).
func tb_new(ts *ThreadState, t *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	var tbNext, tbFrame, tbLasti, tbLineno Value
	if !_PyArg_UnpackKeywordsTo(ts, &tbNewParser, args.ObItem, len(args.ObItem), kwargs, nil, 4, 4, 0,
		&tbNext, &tbFrame, &tbLasti, &tbLineno) {
		return NULL
	}
	if !PyObject_TypeCheck(tbFrame, &PyFrame_Type) {
		_PyArg_BadArgument(ts, "traceback", "argument 'tb_frame'", PyFrame_Type.TpName, tbFrame)
		return NULL
	}
	lasti := PyLong_AsInt(ts, tbLasti)
	if lasti == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	lineno := PyLong_AsInt(ts, tbLineno)
	if lineno == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	var next *PyTracebackObject
	if Is(tbNext, Py_None) {
		next = nil
	} else if !PyTraceBack_Check(tbNext) {
		return PyErr_Format(ts, PyExc_TypeError, "expected traceback object or None, got '%s'", Py_TYPE(tbNext).TpName)
	} else {
		next = asTraceback(tbNext)
	}
	return tb_create_raw(ts, next, asFrame(tbFrame), lasti, lineno)
}

// tb_dir is traceback.__dir__().
func tb_dir(ts *ThreadState, self Value) Value {
	return listFromSlice([]Value{PyUnicode_FromString("tb_frame"), PyUnicode_FromString("tb_next"),
		PyUnicode_FromString("tb_lasti"), PyUnicode_FromString("tb_lineno")}).value()
}

// traceback_tb_next_get is traceback.tb_next.
func traceback_tb_next_get(ts *ThreadState, self Value, closure any) Value {
	if next := asTraceback(self).tbNext; next != nil {
		return valueOf(next)
	}
	return Py_None
}

// tb_get_lineno returns the line of the traceback entry op.
func tb_get_lineno(op *PyTracebackObject) int {
	code := _PyFrame_GetCode(op.tbFrame.fFrame)
	if op.tbLasti >= tbInstruction {
		return codeLine(code, op.tbLasti-tbInstruction)
	}
	return PyCode_Addr2Line(code, op.tbLasti)
}

// tb_lineno_get is traceback.tb_lineno.
func tb_lineno_get(ts *ThreadState, op Value, closure any) Value {
	self := asTraceback(op)
	lineno := self.tbLineno
	if lineno == -1 {
		lineno = tb_get_lineno(self)
		if lineno < 0 {
			return Py_None
		}
	}
	return MakeInt(int64(lineno))
}

// traceback_tb_next_set sets traceback.tb_next, refusing loops.
func traceback_tb_next_set(ts *ThreadState, op, value Value, closure any) int {
	self := asTraceback(op)
	if value.IsNULL() {
		PyErr_Format(ts, PyExc_TypeError, "can't delete tb_next attribute")
		return -1
	}
	// We accept None or a traceback object, and map None -> NULL (inverse
	// of tb_next_get)
	var next *PyTracebackObject
	if Is(value, Py_None) {
		next = nil
	} else if !PyTraceBack_Check(value) {
		PyErr_Format(ts, PyExc_TypeError, "expected traceback object, got '%s'", Py_TYPE(value).TpName)
		return -1
	} else {
		next = asTraceback(value)
	}
	// Check for loops
	for cursor := next; cursor != nil; cursor = cursor.tbNext {
		if cursor == self {
			PyErr_Format(ts, PyExc_ValueError, "traceback loop detected")
			return -1
		}
	}
	self.tbNext = next
	return 0
}

// _PyTraceBack_FromFrame returns a traceback entry for frame on top of
// tbNext (NULL or a traceback).
func _PyTraceBack_FromFrame(ts *ThreadState, tbNext Value, frame *PyFrameObject) Value {
	addr := _PyInterpreterFrame_LASTI(frame.fFrame)
	if frame.fKeptAt == frameAtStore {
		addr = monitoringStoreIndex(_PyFrame_GetCode(frame.fFrame), addr)
	}
	if addr >= 0 {
		addr += tbInstruction
	}
	var next *PyTracebackObject
	if !tbNext.IsNULL() {
		next = asTraceback(tbNext)
	}
	return tb_create_raw(ts, next, frame, addr, -1)
}

// PyTraceBack_Here adds an entry for frame to the traceback of the
// exception being raised.
func PyTraceBack_Here(ts *ThreadState, frame *PyFrameObject) int {
	exc := PyErr_GetRaisedException(ts)
	tb := PyException_GetTraceback(exc)
	newtb := _PyTraceBack_FromFrame(ts, tb, frame)
	if newtb.IsNULL() {
		_PyErr_ChainExceptions1(ts, exc)
		return -1
	}
	PyException_SetTraceback(ts, exc, newtb)
	PyErr_SetRaisedException(ts, exc)
	return 0
}

// _PyTraceback_Add inserts a frame for (funcname, filename, lineno) into
// the traceback of the exception being raised: pyexpat's handlers use it
// to show the C function that called them. The frame is a new empty one
// (PyCode_NewEmpty) with its own globals.
func _PyTraceback_Add(ts *ThreadState, funcname, filename string, lineno int) {
	/* Save and clear the current exception. Python functions must not be
	   called with an exception set. Calling Python functions happens when
	   the codec of the filesystem encoding is implemented in pure Python. */
	exc := PyErr_GetRaisedException(ts)

	globals := PyDict_New()
	code := PyCode_NewEmpty(ts, filename, funcname, lineno)
	if code == nil {
		_PyErr_ChainExceptions1(ts, exc)
		return
	}
	frame := PyFrame_New(ts, code, asDict(globals), NULL)
	if frame == nil {
		_PyErr_ChainExceptions1(ts, exc)
		return
	}
	frame.fLineno = lineno

	PyErr_SetRaisedException(ts, exc)
	PyTraceBack_Here(ts, frame)
}

func init() {
	PyTraceBack_Type = TypeObject{
		TpName:      "traceback",
		TpBasicsize: 40,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpDoc:       "traceback(tb_next, tb_frame, tb_lasti, tb_lineno)\n--\n\nCreate a new traceback object.",
		TpMethods: []PyMethodDef{
			{MlName: "__dir__", MlMeth: methNoargs(tb_dir), MlFlags: METH_NOARGS},
		},
		TpMembers: []PyMemberDef{
			readonlyValueMember("tb_frame", func(tb *PyTracebackObject) Value { return valueOf(tb.tbFrame) }),
			readonlyIntMember("tb_lasti", tb_lasti),
		},
		TpGetset: []PyGetSetDef{
			{Name: "tb_next", Get: traceback_tb_next_get, Set: traceback_tb_next_set},
			{Name: "tb_lineno", Get: tb_lineno_get},
		},
		TpNew:  tb_new,
		layout: layoutOf[PyTracebackObject](0),
	}
	registerStaticType(&PyTraceBack_Type)
}
