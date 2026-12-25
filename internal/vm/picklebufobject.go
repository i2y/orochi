// Translates Objects/picklebufobject.c of CPython 3.15.3: the PickleBuffer
// type (pickle.PickleBuffer), the wrapper for potentially out-of-band
// buffers of pickle protocol 5.
//
// orochi: how this differs from CPython:
//   - PickleBuffer is a static type, shared by all interpreters
//     (registerStaticType), as it is in CPython. The PyObject_GC_UnTrack,
//     FT_CLEAR_WEAKREFS, tp_free, traverse and clear functions disappear:
//     the collector finds the references and the weak references are
//     cleared in finalization. picklebuf_dealloc's release of the buffer is
//     that of a holder in memoryview_exports.go. The checks of the results
//     of tp_alloc are gone: a Go allocation does not fail.
package vm

/* PickleBuffer object implementation */

// PyPickleBufferObject is a PickleBuffer.
type PyPickleBufferObject struct {
	Object
	/* The view exported by the original object */
	view        Py_buffer
	weakreflist *weakrefList
	// orochi: exportState tracks the buffer until it is released
	// (memoryview_exports.go); that of a dropped PickleBuffer goes back
	// through the state's Go cleanup, as in C's dealloc.
	exportState *memoryview_export_state
}

// PyPickleBufferObject_CAST returns the PickleBuffer op refers to.
func PyPickleBufferObject_CAST(op Value) *PyPickleBufferObject {
	return cast[PyPickleBufferObject](op.O)
}

// PyPickleBuffer_Type is pickle.PickleBuffer.
var PyPickleBuffer_Type TypeObject

// PyPickleBuffer_Check reports whether op is a PickleBuffer.
func PyPickleBuffer_Check(op Value) bool {
	return PyType_IsSubtype(Py_TYPE(op), &PyPickleBuffer_Type)
}

/* C API */

// PyPickleBuffer_FromObject returns a new PickleBuffer of the buffer of
// base.
func PyPickleBuffer_FromObject(ts *ThreadState, base Value) Value {
	type_ := &PyPickleBuffer_Type

	selfv := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	if selfv.IsNULL() {
		return NULL
	}
	self := PyPickleBufferObject_CAST(selfv)
	if PyObject_GetBuffer(ts, base, &self.view, PyBUF_FULL_RO) < 0 {
		return NULL
	}
	memoryview_track_picklebuffer(ts, self)
	return selfv
}

// PyPickleBuffer_GetBuffer returns the buffer of the PickleBuffer obj, or
// nil with an exception set.
func PyPickleBuffer_GetBuffer(ts *ThreadState, obj Value) *Py_buffer {
	if !PyPickleBuffer_Check(obj) {
		PyErr_Format(ts, PyExc_TypeError,
			"expected PickleBuffer, %.200s found",
			Py_TYPE(obj).TpName)
		return nil
	}
	self := PyPickleBufferObject_CAST(obj)
	if self.view.Obj.IsNULL() {
		PyErr_SetString(ts, PyExc_ValueError,
			"operation forbidden on released PickleBuffer object")
		return nil
	}
	return &self.view
}

// PyPickleBuffer_Release releases the buffer of the PickleBuffer obj.
func PyPickleBuffer_Release(ts *ThreadState, obj Value) int {
	if !PyPickleBuffer_Check(obj) {
		PyErr_Format(ts, PyExc_TypeError,
			"expected PickleBuffer, %.200s found",
			Py_TYPE(obj).TpName)
		return -1
	}
	self := PyPickleBufferObject_CAST(obj)
	picklebuf_release_export(ts, self)
	return 0
}

// picklebuf_release_export is C's PyBuffer_Release(&self->view), exactly
// once across it, the Go cleanup of a dropped PickleBuffer and a scan
// release (memoryview_exports.go).
func picklebuf_release_export(ts *ThreadState, self *PyPickleBufferObject) {
	st := self.exportState
	if st == nil {
		PyBuffer_Release(ts, &self.view)
		return
	}
	self.view.Obj = NULL
	if memoryview_export_withdraw(st) {
		if buf := st.releaseBuffer(); buf != nil {
			PyBuffer_Release(ts, buf)
		}
	}
}

// picklebuf_new is PickleBuffer.__new__.
func picklebuf_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	var base Value

	keywords := []string{""}
	if !PyArg_ParseTupleAndKeywords(ts, args, kwds, "O:PickleBuffer",
		keywords, &base) {
		return NULL
	}

	selfv := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	if selfv.IsNULL() {
		return NULL
	}
	self := PyPickleBufferObject_CAST(selfv)
	if PyObject_GetBuffer(ts, base, &self.view, PyBUF_FULL_RO) < 0 {
		// orochi: the reference counting of C's Py_DECREF(self) is gone
		return NULL
	}
	memoryview_track_picklebuffer(ts, self)
	return selfv
}

/* Buffer API */

// picklebuf_getbuf is the bf_getbuffer slot of PickleBuffer.
func picklebuf_getbuf(ts *ThreadState, op Value, view *Py_buffer, flags int) int {
	self := PyPickleBufferObject_CAST(op)
	if self.view.Obj.IsNULL() {
		PyErr_SetString(ts, PyExc_ValueError,
			"operation forbidden on released PickleBuffer object")
		return -1
	}
	return PyObject_GetBuffer(ts, self.view.Obj, view, flags)
}

// picklebuf_releasebuf is the bf_releasebuffer slot of PickleBuffer.
func picklebuf_releasebuf(ts *ThreadState, self Value, view *Py_buffer) {
	/* Since our bf_getbuffer redirects to the original object, this
	 * implementation is never called.  It only exists to signal that
	 * buffers exported by PickleBuffer have non-trivial releasing
	 * behaviour (see check in Python/getargs.c).
	 */
}

/* Methods */

// picklebuf_raw is PickleBuffer.raw.
func picklebuf_raw(ts *ThreadState, op Value) Value {
	self := PyPickleBufferObject_CAST(op)
	if self.view.Obj.IsNULL() {
		PyErr_SetString(ts, PyExc_ValueError,
			"operation forbidden on released PickleBuffer object")
		return NULL
	}
	if self.view.Suboffsets != nil ||
		!PyBuffer_IsContiguous(&self.view, 'A') {
		PyErr_SetString(ts, PyExc_BufferError,
			"cannot extract raw buffer from non-contiguous buffer")
		return NULL
	}
	m := PyMemoryView_FromObject(ts, op)
	if m.IsNULL() {
		return NULL
	}
	mv := _PyMemoryView_CAST(m)
	// assert(mv->view.suboffsets == NULL)
	/* Mutate memoryview instance to make it a "raw" memoryview */
	mv.view.Format = "B"
	mv.view.Ndim = 1
	mv.view.Itemsize = 1
	/* shape = (length,) */
	if len(mv.obArray) < 2 {
		mv.obArray = mv.obArraySmall[:2]
	}
	mv.obArray[0] = mv.view.Len
	mv.obArray[1] = 1
	mv.view.Shape = mv.obArray[:1:1]
	/* strides = (1,) */
	mv.view.Strides = mv.obArray[1:2:2]
	/* Fix memoryview state flags */
	/* XXX Expose memoryobject.c's init_flags() instead? */
	mv.flags = _Py_MEMORYVIEW_C | _Py_MEMORYVIEW_FORTRAN
	return m
}

// picklebuf_raw_doc is C's picklebuf_raw_doc.
const picklebuf_raw_doc = "raw($self, /)\n--\n\nReturn a memoryview of the raw memory underlying this buffer.\nWill raise BufferError is the buffer isn't contiguous."

// picklebuf_release is PickleBuffer.release.
func picklebuf_release(ts *ThreadState, op Value) Value {
	self := PyPickleBufferObject_CAST(op)
	picklebuf_release_export(ts, self)
	return Py_None
}

// picklebuf_release_doc is C's picklebuf_release_doc.
const picklebuf_release_doc = "release($self, /)\n--\n\nRelease the underlying buffer exposed by the PickleBuffer object."

// picklebuf_methods is C's picklebuf_methods.
var picklebuf_methods = []PyMethodDef{
	{MlName: "raw", MlMeth: methNoargs(picklebuf_raw), MlFlags: METH_NOARGS, MlDoc: picklebuf_raw_doc},
	{MlName: "release", MlMeth: methNoargs(picklebuf_release), MlFlags: METH_NOARGS, MlDoc: picklebuf_release_doc},
}

var pickleBuffer_slots = TypeSlots{
	PyBufferProcs: PyBufferProcs{
		BfGetbuffer:     picklebuf_getbuf,
		BfReleasebuffer: picklebuf_releasebuf,
	},
}

func init() {
	// PyPickleBuffer_Type of picklebufobject.c.
	PyPickleBuffer_Type = TypeObject{
		holdsExport: true,
		TpName:      "pickle.PickleBuffer",
		TpDoc:       "Wrapper for potentially out-of-band buffers",
		TpBasicsize: 104, // sizeof(PyPickleBufferObject) of a 64-bit build
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpNew:       picklebuf_new,
		// Py_tp_dealloc, Py_tp_traverse and Py_tp_clear: see the header.
		TpWeaklistoffset: 96, // offsetof(PyPickleBufferObject, weakreflist)
		TypeSlots:        &pickleBuffer_slots,
		TpMethods:        picklebuf_methods,
		layout:           layoutOfWeak(0, func(s *PyPickleBufferObject) **weakrefList { return &s.weakreflist }),
	}

	registerStaticType(&PyPickleBuffer_Type)
}
