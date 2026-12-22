//go:build testcapi

// Translates Modules/_testcapi/frame.c of CPython 3.15.3: the tests of the
// C API of frames.
//
// orochi: frame_new raises SystemError for globals that are not a dict, which
// PyFrame_New asserts.

package vm

// testcapi_frame returns the METH_O function name, which calls get with its
// argument, a frame.
func testcapi_frame(name string, get func(ts *ThreadState, frame *PyFrameObject) Value) PyMethodDef {
	return PyMethodDef{MlName: name, MlFlags: METH_O,
		MlMeth: methO(func(ts *ThreadState, self Value, frame Value) Value {
			f := testcapi_frame_check(ts, frame)
			if f == nil {
				return NULL
			}
			return get(ts, f)
		})}
}

func testcapi_frame_check(ts *ThreadState, frame Value) *PyFrameObject {
	if !PyFrame_Check(frame) {
		PyErr_SetString(ts, PyExc_TypeError, "argument must be a frame")
		return nil
	}
	return cast[PyFrameObject](frame.O)
}

func testcapi_frame_getlasti(ts *ThreadState, frame *PyFrameObject) Value {
	lasti := PyFrame_GetLasti(ts, frame)
	if lasti < 0 {
		return Py_None
	}
	return PyLong_FromLong(int64(lasti))
}

func testcapi_frame_new(ts *ThreadState, self Value, args *TupleObject) Value {
	var code, globals, locals Value
	if !PyArg_ParseTuple(ts, args, "OOO", &code, &globals, &locals) {
		return NULL
	}
	if !PyCode_Check(code) {
		PyErr_SetString(ts, PyExc_TypeError, "argument must be a code object")
		return NULL
	}
	if !PyDict_Check(globals) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	frame := PyFrame_New(ts, asCode(code), asDict(globals), locals)
	if frame == nil {
		return NULL
	}
	return valueOf(frame)
}

func testcapi_frame_getvar(ts *ThreadState, self Value, args *TupleObject) Value {
	var frame, name Value
	if !PyArg_ParseTuple(ts, args, "OO", &frame, &name) {
		return NULL
	}
	f := testcapi_frame_check(ts, frame)
	if f == nil {
		return NULL
	}
	return PyFrame_GetVar(ts, f, name)
}

func testcapi_frame_getvarstring(ts *ThreadState, self Value, args *TupleObject) Value {
	var frame Value
	var name string
	if !PyArg_ParseTuple(ts, args, "Oy", &frame, &name) {
		return NULL
	}
	f := testcapi_frame_check(ts, frame)
	if f == nil {
		return NULL
	}
	return PyFrame_GetVarString(ts, f, name)
}

func init() {
	testcapi_module.add([]PyMethodDef{
		testcapi_frame("frame_getlocals", PyFrame_GetLocals),
		testcapi_frame("frame_getglobals", PyFrame_GetGlobals),
		testcapi_frame("frame_getgenerator", PyFrame_GetGenerator),
		testcapi_frame("frame_getbuiltins", PyFrame_GetBuiltins),
		testcapi_frame("frame_getlasti", testcapi_frame_getlasti),
		{MlName: "frame_new", MlMeth: methVarargs(testcapi_frame_new), MlFlags: METH_VARARGS},
		{MlName: "frame_getvar", MlMeth: methVarargs(testcapi_frame_getvar), MlFlags: METH_VARARGS},
		{MlName: "frame_getvarstring", MlMeth: methVarargs(testcapi_frame_getvarstring), MlFlags: METH_VARARGS},
	}, nil)
}
