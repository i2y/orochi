//go:build testcapi

// Translates Modules/_testcapi/buffer.c of CPython 3.15.3: the type testBuf
// and the function buffer_pointer_as_int of the module _testcapi (PEP 688,
// buffers).
//
// orochi: how this differs from CPython:
//   - testbuf_traverse, testbuf_clear and testbuf_dealloc are left out: the
//     Go collector finds the object of a testBuf by itself. An export whose
//     memoryview the program just drops, without a release, stays counted in
//     references.
//   - The type is readied with the other static types, and has the flag
//     _Py_TPFLAGS_STATIC_BUILTIN as they do.

package vm

import "unsafe"

/* Test PEP 688 - Buffers */

type testcapi_testBufObject struct {
	Object
	obj        Value
	references int
}

func testcapi_testBufObject_CAST(op Value) *testcapi_testBufObject {
	return cast[testcapi_testBufObject](op.O)
}

func testcapi_testbuf_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	obj := PyBytes_FromString("test")
	op := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	if op.IsNULL() {
		return NULL
	}
	self := testcapi_testBufObject_CAST(op)
	self.obj = obj
	self.references = 0
	return op
}

func testcapi_testbuf_getbuf(ts *ThreadState, op Value, view *Py_buffer, flags int) int {
	self := testcapi_testBufObject_CAST(op)
	buf := PyObject_GetBuffer(ts, self.obj, view, flags)
	if buf == 0 {
		view.Obj = op
		self.references++
	}
	return buf
}

func testcapi_testbuf_releasebuf(ts *ThreadState, op Value, view *Py_buffer) {
	self := testcapi_testBufObject_CAST(op)
	self.references--
	if self.references < 0 {
		panic("orochi: testBuf: references < 0") // assert(self->references >= 0)
	}
}

var testcapi_testbuf_members = []PyMemberDef{
	{Name: "references", Get: func(ts *ThreadState, obj Value) Value {
		return PyLong_FromSsize_t(testcapi_testBufObject_CAST(obj).references)
	}, Flags: Py_READONLY, ReadOnly: true},
}

var testcapi_testBufType TypeObject

/* Get the pointer from a buffer-supporting object as a PyLong.
 *
 * Used to test alignment properties. */
func testcapi_buffer_pointer_as_int(ts *ThreadState, module, obj Value) Value {
	var view Py_buffer
	if PyObject_GetBuffer(ts, obj, &view, PyBUF_SIMPLE) != 0 {
		return NULL
	}
	out := PyLong_FromUnsignedLong(uint64(uintptr(unsafe.Pointer(unsafe.SliceData(view.Buf))))) // PyLong_FromVoidPtr
	PyBuffer_Release(ts, &view)
	return out
}

var testcapi_buffer_methods = []PyMethodDef{
	{MlName: "buffer_pointer_as_int", MlMeth: methO(testcapi_buffer_pointer_as_int), MlFlags: METH_O},
}

func _PyTestCapi_Init_Buffer(ts *ThreadState, m Value) int {
	return PyModule_AddObjectRef(ts, m, "testBuf", typeValue(&testcapi_testBufType))
}

var testcapi_testBuf_slots = TypeSlots{
	PyBufferProcs: PyBufferProcs{
		BfGetbuffer:     testcapi_testbuf_getbuf,
		BfReleasebuffer: testcapi_testbuf_releasebuf,
	},
}

func init() {
	testcapi_testBufType = TypeObject{
		TpName:      "testBufType",
		TpBasicsize: 32, // sizeof(testBufObject)
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpNew:       testcapi_testbuf_new,
		TypeSlots:   &testcapi_testBuf_slots,
		TpMembers:   testcapi_testbuf_members,
		layout:      layoutOf[testcapi_testBufObject](0),
	}
	registerStaticType(&testcapi_testBufType)
	testcapi_module.add(testcapi_buffer_methods, _PyTestCapi_Init_Buffer)
}
