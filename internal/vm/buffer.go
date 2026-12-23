// Translates the buffer protocol of CPython 3.15.3: Include/pybuffer.h
// (Py_buffer, getbufferproc, releasebufferproc and the PyBUF_* flags), the
// buffer functions of Objects/abstract.c (PyObject_CheckBuffer through
// PyBuffer_Release, in their order) and PyBuffer_ToContiguous of
// Objects/memoryobject.c with the static functions of memoryobject.c it
// uses (last_dim_is_contiguous, equiv_format, equiv_shape,
// equiv_structure, copy_base, copy_rec, copy_buffer,
// init_strides_from_shape, init_fortran_strides_from_shape,
// buffer_to_contiguous, init_shared_values, init_shape_strides,
// init_suboffsets); the rest of memoryobject.c comes with memoryview and
// reuses these.
//
// orochi: C's void *buf is a []byte that starts where buf points, in the
// memory of the exporting object. The bytes of a contiguous view are
// Buf[:Len]. The items of a strided view lie at the offsets its strides
// give from the start of Buf (before it for negative strides), inside the
// exporter's memory, which Buf keeps alive; they are reached through
// PyBuffer_GetPointer and unsafe.Add, as C's pointer arithmetic reaches
// them. A NULL format is the empty string, and NULL shape, strides and
// suboffsets are nil slices. The checks of PyMem_Malloc's result
// (PyErr_NoMemory) are gone: a Go allocation does not fail. Left out: the
// old buffer API that abstract.c keeps for the stable ABI only
// (PyObject_CheckReadBuffer, PyObject_AsCharBuffer, PyObject_AsReadBuffer,
// PyObject_AsWriteBuffer; no header declares them).
// _PyBuffer_ReleaseInInterpreter and _PyBuffer_ReleaseInInterpreterAndRawFree
// take the thread state of the caller, whose interpreter is C's current
// one (crossinterp.go).

package vm

import (
	"sync/atomic"
	"unsafe"
)

// Py_buffer is a view of the memory of an object (Include/pybuffer.h).
type Py_buffer struct {
	Buf      []byte
	Obj      Value // owned reference
	Len      int
	Itemsize int // This is Py_ssize_t so it can be pointed to by strides in simple case.
	Readonly int
	Ndim     int
	Format   string
	Shape    []int
	Strides  []int
	// Suboffsets are the suboffsets of PIL-style arrays, nil for none.
	Suboffsets []int
	Internal   any
}

// getbufferproc and releasebufferproc are the slot functions of
// PyBufferProcs (object_h.go).
type (
	getbufferproc     func(ts *ThreadState, obj Value, view *Py_buffer, flags int) int
	releasebufferproc func(ts *ThreadState, obj Value, view *Py_buffer)
)

// The offsets of the buffer slots in TypeObject, for inherit_slots's
// COPYBUF (typeready.go).
var (
	offBfGetbuffer     = unsafe.Offsetof(TypeObject{}.BfGetbuffer)
	offBfReleasebuffer = unsafe.Offsetof(TypeObject{}.BfReleasebuffer)
)

// Maximum number of dimensions
const PyBUF_MAX_NDIM = 64

// Flags for getting buffers. Keep these in sync with inspect.BufferFlags.
const (
	PyBUF_SIMPLE   = 0
	PyBUF_WRITABLE = 0x0001
	// we used to include an E, backwards compatible alias
	PyBUF_WRITEABLE = PyBUF_WRITABLE

	PyBUF_FORMAT         = 0x0004
	PyBUF_ND             = 0x0008
	PyBUF_STRIDES        = 0x0010 | PyBUF_ND
	PyBUF_C_CONTIGUOUS   = 0x0020 | PyBUF_STRIDES
	PyBUF_F_CONTIGUOUS   = 0x0040 | PyBUF_STRIDES
	PyBUF_ANY_CONTIGUOUS = 0x0080 | PyBUF_STRIDES
	PyBUF_INDIRECT       = 0x0100 | PyBUF_STRIDES

	PyBUF_CONTIG    = PyBUF_ND | PyBUF_WRITABLE
	PyBUF_CONTIG_RO = PyBUF_ND

	PyBUF_STRIDED    = PyBUF_STRIDES | PyBUF_WRITABLE
	PyBUF_STRIDED_RO = PyBUF_STRIDES

	PyBUF_RECORDS    = PyBUF_STRIDES | PyBUF_WRITABLE | PyBUF_FORMAT
	PyBUF_RECORDS_RO = PyBUF_STRIDES | PyBUF_FORMAT

	PyBUF_FULL    = PyBUF_INDIRECT | PyBUF_WRITABLE | PyBUF_FORMAT
	PyBUF_FULL_RO = PyBUF_INDIRECT | PyBUF_FORMAT

	PyBUF_READ  = 0x100
	PyBUF_WRITE = 0x200
)

// bufStart is C's view->buf as a pointer.
func bufStart(view *Py_buffer) unsafe.Pointer {
	return unsafe.Pointer(unsafe.SliceData(view.Buf))
}

// memSlice is the n bytes at p (C's char pointer and a length, for
// memcpy).
func memSlice(p unsafe.Pointer, n int) []byte {
	return unsafe.Slice((*byte)(p), n)
}

/* Return 1 if the getbuffer function is available, otherwise return 0. */

// PyObject_CheckBuffer reports whether obj supports the buffer protocol.
func PyObject_CheckBuffer(obj Value) bool {
	tp_as_buffer := Py_TYPE(obj)
	return tp_as_buffer.BfGetbuffer != nil
}

/* Buffer C-API for Python 3.0 */

// PyObject_GetBuffer fills view with a view of the memory of obj, as flags
// request. It returns 0, or -1 with an exception set.
func PyObject_GetBuffer(ts *ThreadState, obj Value, view *Py_buffer, flags int) int {
	if flags != PyBUF_SIMPLE { // fast path
		if flags == PyBUF_READ || flags == PyBUF_WRITE {
			PyErr_BadInternalCall(ts)
			return -1
		}
	}
	pb := Py_TYPE(obj)

	if pb.BfGetbuffer == nil {
		PyErr_Format(ts, PyExc_TypeError,
			"a bytes-like object is required, not '%.100s'",
			Py_TYPE(obj).TpName)
		return -1
	}
	res := pb.BfGetbuffer(ts, obj, view, flags)
	return res
}

// getSimpleBuffer is PyObject_GetBuffer for PyBUF_SIMPLE. orochi: Go cannot
// see that the function of a slot does not keep view, so a Py_buffer passed to
// PyObject_GetBuffer is allocated, and one passed to this function is not. It
// fills in the views of bytes and bytearray as their bf_getbuffer does.
// Another type fills in a copy, which is the same: such a view has no shape,
// and so no pointer to its own fields (PyBuffer_FillInfo).
func getSimpleBuffer(ts *ThreadState, obj Value, view *Py_buffer) int {
	switch Py_TYPE(obj) {
	case &PyBytes_Type:
		s := asBytes(obj).obSval
		*view = Py_buffer{Buf: unsafe.Slice(unsafe.StringData(s), len(s)), Obj: obj, Len: len(s), Itemsize: 1, Readonly: 1, Ndim: 1}
		return 0
	case &PyByteArray_Type:
		o := _PyByteArray_CAST(obj)
		data, ok := o.own()
		if !ok {
			data = PyByteArray_AS_STRING(obj)
		}
		*view = Py_buffer{Buf: data, Obj: obj, Len: o.ob_size, Itemsize: 1, Ndim: 1}
		atomic.AddInt64(&o.ob_exports, 1)
		return 0
	case &PyMemoryView_Type:
		return memory_getbuf(ts, obj, view, PyBUF_SIMPLE)
	}
	other := new(Py_buffer)
	*other = *view
	res := PyObject_GetBuffer(ts, obj, other, PyBUF_SIMPLE)
	*view = *other
	return res
}

func _IsFortranContiguous(view *Py_buffer) bool {
	var sd, dim int

	/* 1) len = product(shape) * itemsize
	   2) itemsize > 0
	   3) len = 0 <==> exists i: shape[i] = 0 */
	if view.Len == 0 {
		return true
	}
	if view.Strides == nil { // C-contiguous by definition
		// Trivially F-contiguous
		if view.Ndim <= 1 {
			return true
		}

		// ndim > 1 implies shape != NULL

		// Effectively 1-d
		sd = 0
		for i := 0; i < view.Ndim; i++ {
			if view.Shape[i] > 1 {
				sd += 1
			}
		}
		return sd <= 1
	}

	// strides != NULL implies both of these

	sd = view.Itemsize
	for i := 0; i < view.Ndim; i++ {
		dim = view.Shape[i]
		if dim > 1 && view.Strides[i] != sd {
			return false
		}
		sd *= dim
	}
	return true
}

func _IsCContiguous(view *Py_buffer) bool {
	var sd, dim int

	/* 1) len = product(shape) * itemsize
	   2) itemsize > 0
	   3) len = 0 <==> exists i: shape[i] = 0 */
	if view.Len == 0 {
		return true
	}
	if view.Strides == nil {
		return true // C-contiguous by definition
	}

	// strides != NULL implies both of these

	sd = view.Itemsize
	for i := view.Ndim - 1; i >= 0; i-- {
		dim = view.Shape[i]
		if dim > 1 && view.Strides[i] != sd {
			return false
		}
		sd *= dim
	}
	return true
}

// PyBuffer_IsContiguous reports whether view is C-contiguous (order 'C'),
// Fortran-contiguous ('F') or either ('A').
func PyBuffer_IsContiguous(view *Py_buffer, order byte) bool {

	if view.Suboffsets != nil {
		return false
	}

	if order == 'C' {
		return _IsCContiguous(view)
	} else if order == 'F' {
		return _IsFortranContiguous(view)
	} else if order == 'A' {
		return _IsCContiguous(view) || _IsFortranContiguous(view)
	}
	return false
}

// PyBuffer_GetPointer returns the address of the item of view at indices
// (view.Ndim of them).
//
// orochi: the address is an unsafe.Pointer into the exporter's memory
// (see the file header); a suboffset follows the pointer stored at the
// address, as in C.
func PyBuffer_GetPointer(view *Py_buffer, indices []int) unsafe.Pointer {
	var pointer unsafe.Pointer
	pointer = bufStart(view)
	for i := 0; i < view.Ndim; i++ {
		pointer = unsafe.Add(pointer, view.Strides[i]*indices[i])
		if view.Suboffsets != nil && view.Suboffsets[i] >= 0 {
			pointer = unsafe.Add(*(*unsafe.Pointer)(pointer), view.Suboffsets[i])
		}
	}
	return pointer
}

func _Py_add_one_to_index_F(nd int, index []int, shape []int) {
	for k := 0; k < nd; k++ {
		if index[k] < shape[k]-1 {
			index[k]++
			break
		} else {
			index[k] = 0
		}
	}
}

func _Py_add_one_to_index_C(nd int, index []int, shape []int) {
	for k := nd - 1; k >= 0; k-- {
		if index[k] < shape[k]-1 {
			index[k]++
			break
		} else {
			index[k] = 0
		}
	}
}

// PyBuffer_SizeFromFormat returns the implied itemsize of the data-format
// area from a struct-style description (struct.calcsize(format)), or -1
// with an exception set.
func PyBuffer_SizeFromFormat(ts *ThreadState, format string) int {
	var calcsize, res, fmt Value
	itemsize := -1

	calcsize = PyImport_ImportModuleAttrString(ts, "struct", "calcsize")
	if calcsize.IsNULL() {
		goto done
	}

	// orochi: C's PyUnicode_FromString decodes strict UTF-8
	// (PyUnicode_DecodeUTF8Stateful with NULL errors), as
	// PyUnicode_DecodeUTF8 with NULL errors does here; orochi's
	// PyUnicode_FromString takes generalized UTF-8 and cannot fail.
	fmt = PyUnicode_DecodeUTF8(ts, format, cstring{})
	if fmt.IsNULL() {
		goto done
	}

	res = PyObject_CallFunctionObjArgs(ts, calcsize, fmt)
	if res.IsNULL() {
		goto done
	}

	itemsize = PyLong_AsSsize_t(ts, res)
	if itemsize < 0 {
		goto done
	}

done:
	return itemsize
}

// PyBuffer_FromContiguous copies len bytes (at most view.Len) of the
// contiguous buf into the memory of view, in C order (fort 'C') or
// Fortran order ('F').
func PyBuffer_FromContiguous(ts *ThreadState, view *Py_buffer, buf []byte, len int, fort byte) int {
	var addone func(int, []int, []int)
	var indices []int
	var elements int
	var ptr unsafe.Pointer
	var src []byte

	if len > view.Len {
		len = view.Len
	}

	if PyBuffer_IsContiguous(view, fort) {
		// simplest copy is all that is needed
		copy(memSlice(bufStart(view), len), buf[:len])
		return 0
	}

	// Otherwise a more elaborate scheme is needed

	// view->ndim <= 64
	indices = make([]int, view.Ndim)
	for k := 0; k < view.Ndim; k++ {
		indices[k] = 0
	}

	if fort == 'F' {
		addone = _Py_add_one_to_index_F
	} else {
		addone = _Py_add_one_to_index_C
	}
	src = buf
	/* XXX : This is not going to be the fastest code in the world
	   several optimizations are possible.
	*/
	elements = len / view.Itemsize
	for ; elements > 0; elements-- {
		ptr = PyBuffer_GetPointer(view, indices)
		copy(memSlice(ptr, view.Itemsize), src[:view.Itemsize])
		src = src[view.Itemsize:]
		addone(view.Ndim, indices, view.Shape)
	}

	return 0
}

// PyObject_CopyData copies the data of the buffer of src into the buffer
// of dest.
func PyObject_CopyData(ts *ThreadState, dest, src Value) int {
	var view_dest, view_src Py_buffer
	var indices []int
	var elements int
	var dptr, sptr unsafe.Pointer

	if !PyObject_CheckBuffer(dest) ||
		!PyObject_CheckBuffer(src) {
		PyErr_SetString(ts, PyExc_TypeError,
			"both destination and source must be "+
				"bytes-like objects")
		return -1
	}

	if PyObject_GetBuffer(ts, dest, &view_dest, PyBUF_FULL) != 0 {
		return -1
	}
	if PyObject_GetBuffer(ts, src, &view_src, PyBUF_FULL_RO) != 0 {
		PyBuffer_Release(ts, &view_dest)
		return -1
	}

	if view_dest.Len < view_src.Len {
		PyErr_SetString(ts, PyExc_BufferError,
			"destination is too small to receive data from source")
		PyBuffer_Release(ts, &view_dest)
		PyBuffer_Release(ts, &view_src)
		return -1
	}

	if (PyBuffer_IsContiguous(&view_dest, 'C') &&
		PyBuffer_IsContiguous(&view_src, 'C')) ||
		(PyBuffer_IsContiguous(&view_dest, 'F') &&
			PyBuffer_IsContiguous(&view_src, 'F')) {
		// simplest copy is all that is needed
		copy(memSlice(bufStart(&view_dest), view_src.Len), memSlice(bufStart(&view_src), view_src.Len))
		PyBuffer_Release(ts, &view_dest)
		PyBuffer_Release(ts, &view_src)
		return 0
	}

	// Otherwise a more elaborate copy scheme is needed

	// XXX(nnorwitz): need to check for overflow!
	indices = make([]int, view_src.Ndim)
	for k := 0; k < view_src.Ndim; k++ {
		indices[k] = 0
	}
	elements = 1
	for k := 0; k < view_src.Ndim; k++ {
		// XXX(nnorwitz): can this overflow?
		elements *= view_src.Shape[k]
	}
	for ; elements > 0; elements-- {
		_Py_add_one_to_index_C(view_src.Ndim, indices, view_src.Shape)
		dptr = PyBuffer_GetPointer(&view_dest, indices)
		sptr = PyBuffer_GetPointer(&view_src, indices)
		copy(memSlice(dptr, view_src.Itemsize), memSlice(sptr, view_src.Itemsize))
	}
	PyBuffer_Release(ts, &view_dest)
	PyBuffer_Release(ts, &view_src)
	return 0
}

// PyBuffer_FillContiguousStrides fills the strides array with byte-strides
// of a contiguous (Fortran-style if fort is 'F' or C-style otherwise) array
// of the given shape with the given number of bytes per element.
func PyBuffer_FillContiguousStrides(nd int, shape []int, strides []int, itemsize int, fort byte) {
	var sd int

	sd = itemsize
	if fort == 'F' {
		for k := 0; k < nd; k++ {
			strides[k] = sd
			sd *= shape[k]
		}
	} else {
		for k := nd - 1; k >= 0; k-- {
			strides[k] = sd
			sd *= shape[k]
		}
	}
	return
}

// PyBuffer_FillInfo fills in a buffer-info structure correctly for an
// exporter that can only share a contiguous chunk of memory of "unsigned
// bytes" of the given length. It returns 0 on success and -1 (with
// raising an error) on error.
//
// orochi: buf is the memory, so C's len is len(buf).
func PyBuffer_FillInfo(ts *ThreadState, view *Py_buffer, obj Value, buf []byte, readonly, flags int) int {
	if view == nil {
		PyErr_SetString(ts, PyExc_BufferError,
			"PyBuffer_FillInfo: view==NULL argument is obsolete")
		return -1
	}

	if flags != PyBUF_SIMPLE { // fast path
		if flags == PyBUF_READ || flags == PyBUF_WRITE {
			PyErr_BadInternalCall(ts)
			return -1
		}
		if ((flags & PyBUF_WRITABLE) == PyBUF_WRITABLE) &&
			(readonly == 1) {
			PyErr_SetString(ts, PyExc_BufferError,
				"Object is not writable.")
			return -1
		}
	}

	view.Obj = obj
	view.Buf = buf
	view.Len = len(buf)
	view.Readonly = readonly
	view.Itemsize = 1
	view.Format = ""
	if (flags & PyBUF_FORMAT) == PyBUF_FORMAT {
		view.Format = "B"
	}
	view.Ndim = 1
	view.Shape = nil
	if (flags & PyBUF_ND) == PyBUF_ND {
		view.Shape = unsafe.Slice(&view.Len, 1)
	}
	view.Strides = nil
	if (flags & PyBUF_STRIDES) == PyBUF_STRIDES {
		view.Strides = unsafe.Slice(&view.Itemsize, 1)
	}
	view.Suboffsets = nil
	view.Internal = nil
	return 0
}

// PyBuffer_Release releases a Py_buffer obtained from getbuffer
// ParseTuple's "s*".
func PyBuffer_Release(ts *ThreadState, view *Py_buffer) {
	obj := view.Obj
	if obj.IsNULL() {
		return
	}
	pb := Py_TYPE(obj)
	if pb.BfReleasebuffer != nil {
		pb.BfReleasebuffer(ts, obj, view)
	}
	view.Obj = NULL
}

// releaseSimpleBuffer is PyBuffer_Release for a view of getSimpleBuffer. The
// bf_releasebuffer of a type that is not built in here gets a copy, as its
// bf_getbuffer does. This is not for other views: that of a Python class
// clears the shape of the view it gets before it looks for memoryviews that
// are not used any more (bufferwrapper_releasebuf).
func releaseSimpleBuffer(ts *ThreadState, view *Py_buffer) {
	obj := view.Obj
	if obj.IsNULL() {
		return
	}
	switch pb := Py_TYPE(obj); {
	case pb.BfReleasebuffer == nil:
	case pb == &PyByteArray_Type:
		bytearray_releasebuffer(ts, obj, view)
	case pb == &PyMemoryView_Type:
		memory_releasebuf(ts, obj, view)
	default:
		other := new(Py_buffer)
		*other = *view
		pb.BfReleasebuffer(ts, obj, other)
	}
	view.Obj = NULL
}

// _buffer_release_call releases the buffer arg, a *Py_buffer, in the
// interpreter of tstate.
func _buffer_release_call(tstate *ThreadState, arg any) int {
	PyBuffer_Release(tstate, arg.(*Py_buffer))
	return 0
}

// _PyBuffer_ReleaseInInterpreter releases view in interp, the interpreter
// that exported it: at once when it is the interpreter of ts, the thread
// state of the caller, else in a pending call of interp.
func _PyBuffer_ReleaseInInterpreter(ts *ThreadState, interp *Interpreter,
	view *Py_buffer) int {
	return _Py_CallInInterpreter(ts, interp, _buffer_release_call, view)
}

// _PyBuffer_ReleaseInInterpreterAndRawFree is
// _PyBuffer_ReleaseInInterpreter for a view that C then frees. orochi: Go's
// collector frees it.
func _PyBuffer_ReleaseInInterpreterAndRawFree(ts *ThreadState, interp *Interpreter,
	view *Py_buffer) int {
	return _Py_CallInInterpreterAndRawFree(ts, interp, _buffer_release_call, view)
}

// --- Objects/memoryobject.c ---------------------------------------------

/* Check for the presence of suboffsets in the first dimension. */

// HAVE_PTR reports whether suboffsets has one for dimension dim.
func HAVE_PTR(suboffsets []int, dim int) bool {
	return suboffsets != nil && suboffsets[dim] >= 0
}

/* Adjust ptr if suboffsets are present. */

// ADJUST_PTR follows the pointer at ptr if suboffsets has one for
// dimension dim.
func ADJUST_PTR(ptr unsafe.Pointer, suboffsets []int, dim int) unsafe.Pointer {
	if HAVE_PTR(suboffsets, dim) {
		return unsafe.Add(*(*unsafe.Pointer)(ptr), suboffsets[dim])
	}
	return ptr
}

/**************************************************************************/
/*                       Copy memoryview buffers                          */
/**************************************************************************/

/* The functions in this section take a source and a destination buffer
   with the same logical structure: format, itemsize, ndim and shape
   are identical, with ndim > 0.

   NOTE: All buffers are assumed to have PyBUF_FULL information, which
   is the case for memoryviews! */

/* Assumptions: ndim >= 1. The macro tests for a corner case that should
   perhaps be explicitly forbidden in the PEP. */

// HAVE_SUBOFFSETS_IN_LAST_DIM reports whether view has a suboffset in its
// last dimension.
func HAVE_SUBOFFSETS_IN_LAST_DIM(view *Py_buffer) bool {
	return view.Suboffsets != nil && view.Suboffsets[view.Ndim-1] >= 0
}

func last_dim_is_contiguous(dest, src *Py_buffer) bool {
	return !HAVE_SUBOFFSETS_IN_LAST_DIM(dest) &&
		!HAVE_SUBOFFSETS_IN_LAST_DIM(src) &&
		dest.Strides[dest.Ndim-1] == dest.Itemsize &&
		src.Strides[src.Ndim-1] == src.Itemsize
}

// This is not a general function for determining format equivalence.
// It is used in copy_single() and copy_buffer() to weed out non-matching
// formats. Skipping the '@' character is specifically used in slice
// assignments, where the lvalue is already known to have a single character
// format. This is a performance hack that could be rewritten (if properly
// benchmarked).
func equiv_format(dest, src *Py_buffer) bool {
	var dfmt, sfmt string

	dfmt = dest.Format
	if len(dfmt) > 0 && dfmt[0] == '@' {
		dfmt = dfmt[1:]
	}
	sfmt = src.Format
	if len(sfmt) > 0 && sfmt[0] == '@' {
		sfmt = sfmt[1:]
	}

	if dfmt != sfmt ||
		dest.Itemsize != src.Itemsize {
		return false
	}

	return true
}

// Two shapes are equivalent if they are either equal or identical up
// to a zero element at the same position. For example, in NumPy arrays
// the shapes [1, 0, 5] and [1, 0, 7] are equivalent.
func equiv_shape(dest, src *Py_buffer) bool {
	if dest.Ndim != src.Ndim {
		return false
	}

	for i := 0; i < dest.Ndim; i++ {
		if dest.Shape[i] != src.Shape[i] {
			return false
		}
		if dest.Shape[i] == 0 {
			break
		}
	}

	return true
}

// Check that the logical structure of the destination and source buffers
// is identical.
func equiv_structure(ts *ThreadState, dest, src *Py_buffer) bool {
	if !equiv_format(dest, src) ||
		!equiv_shape(dest, src) {
		PyErr_SetString(ts, PyExc_ValueError,
			"memoryview assignment: lvalue and rvalue have different "+
				"structures")
		return false
	}

	return true
}

/* Base case for recursive multi-dimensional copying. Contiguous arrays are
   copied with very little overhead. Assumptions: ndim == 1, mem == NULL or
   sizeof(mem) == shape[0] * itemsize. */

// orochi: Go's copy is memmove, so the test for overlapping memory that
// chooses between memcpy and memmove is gone. The pointers of the items
// are computed from the start for each item, so that none points past the
// exporter's memory after the last one (Go's unsafe rules do not allow
// such a pointer, which C's loops leave behind).
func copy_base(shape []int, itemsize int,
	dptr unsafe.Pointer, dstrides []int, dsuboffsets []int,
	sptr unsafe.Pointer, sstrides []int, ssuboffsets []int,
	mem []byte) {
	if mem == nil { // contiguous
		size := shape[0] * itemsize
		copy(memSlice(dptr, size), memSlice(sptr, size))
	} else {
		var p []byte
		var i int
		for i, p = 0, mem; i < shape[0]; i, p = i+1, p[itemsize:] {
			xsptr := ADJUST_PTR(unsafe.Add(sptr, i*sstrides[0]), ssuboffsets, 0)
			copy(p[:itemsize], memSlice(xsptr, itemsize))
		}
		for i, p = 0, mem; i < shape[0]; i, p = i+1, p[itemsize:] {
			xdptr := ADJUST_PTR(unsafe.Add(dptr, i*dstrides[0]), dsuboffsets, 0)
			copy(memSlice(xdptr, itemsize), p[:itemsize])
		}
	}

}

// Recursively copy a source buffer to a destination buffer. The two buffers
// have the same ndim, shape and itemsize.
func copy_rec(shape []int, ndim int, itemsize int,
	dptr unsafe.Pointer, dstrides []int, dsuboffsets []int,
	sptr unsafe.Pointer, sstrides []int, ssuboffsets []int,
	mem []byte) {

	if ndim == 1 {
		copy_base(shape, itemsize,
			dptr, dstrides, dsuboffsets,
			sptr, sstrides, ssuboffsets,
			mem)
		return
	}

	var dsub, ssub []int
	if dsuboffsets != nil {
		dsub = dsuboffsets[1:]
	}
	if ssuboffsets != nil {
		ssub = ssuboffsets[1:]
	}
	for i := 0; i < shape[0]; i++ {
		xdptr := ADJUST_PTR(unsafe.Add(dptr, i*dstrides[0]), dsuboffsets, 0)
		xsptr := ADJUST_PTR(unsafe.Add(sptr, i*sstrides[0]), ssuboffsets, 0)

		copy_rec(shape[1:], ndim-1, itemsize,
			xdptr, dstrides[1:], dsub,
			xsptr, sstrides[1:], ssub,
			mem)
	}
}

// Recursively copy src to dest. Both buffers must have the same basic
// structure. Copying is atomic, the function never fails with a partial
// copy.
func copy_buffer(ts *ThreadState, dest, src *Py_buffer) int {
	var mem []byte

	if !equiv_structure(ts, dest, src) {
		return -1
	}

	if !last_dim_is_contiguous(dest, src) {
		mem = make([]byte, dest.Shape[dest.Ndim-1]*dest.Itemsize)
	}

	copy_rec(dest.Shape, dest.Ndim, dest.Itemsize,
		bufStart(dest), dest.Strides, dest.Suboffsets,
		bufStart(src), src.Strides, src.Suboffsets,
		mem)

	return 0
}

// Initialize strides for a C-contiguous array.
func init_strides_from_shape(view *Py_buffer) {
	view.Strides[view.Ndim-1] = view.Itemsize
	for i := view.Ndim - 2; i >= 0; i-- {
		view.Strides[i] = view.Strides[i+1] * view.Shape[i+1]
	}
}

// Initialize strides for a Fortran-contiguous array.
func init_fortran_strides_from_shape(view *Py_buffer) {
	view.Strides[0] = view.Itemsize
	for i := 1; i < view.Ndim; i++ {
		view.Strides[i] = view.Strides[i-1] * view.Shape[i-1]
	}
}

// Copy src to a contiguous representation. order is one of 'C', 'F' (Fortran)
// or 'A' (Any). Assumptions: src has PyBUF_FULL information, src->ndim >= 1,
// len(mem) == src->len.
func buffer_to_contiguous(ts *ThreadState, mem []byte, src *Py_buffer, order byte) int {
	var dest Py_buffer
	var strides []int
	var ret int

	strides = make([]int, src.Ndim)

	// initialize dest
	dest = *src
	dest.Buf = mem
	/* shape is constant and shared: the logical representation of the
	   array is unaltered. */

	/* The physical representation determined by strides (and possibly
	   suboffsets) may change. */
	dest.Strides = strides
	if order == 'C' || order == 'A' {
		init_strides_from_shape(&dest)
	} else {
		init_fortran_strides_from_shape(&dest)
	}

	dest.Suboffsets = nil

	ret = copy_buffer(ts, &dest, src)

	return ret
}

// Initialize values that are shared with the managed buffer.
func init_shared_values(dest, src *Py_buffer) {
	dest.Obj = src.Obj
	dest.Buf = src.Buf
	dest.Len = src.Len
	dest.Itemsize = src.Itemsize
	dest.Readonly = src.Readonly
	if src.Format != "" {
		dest.Format = src.Format
	} else {
		dest.Format = "B"
	}
	dest.Internal = src.Internal
}

// Copy shape and strides. Reconstruct missing values.
func init_shape_strides(dest, src *Py_buffer) {
	if src.Ndim == 0 {
		dest.Shape = nil
		dest.Strides = nil
		return
	}
	if src.Ndim == 1 {
		if src.Shape != nil {
			dest.Shape[0] = src.Shape[0]
		} else {
			dest.Shape[0] = src.Len / src.Itemsize
		}
		if src.Strides != nil {
			dest.Strides[0] = src.Strides[0]
		} else {
			dest.Strides[0] = src.Itemsize
		}
		return
	}

	for i := 0; i < src.Ndim; i++ {
		dest.Shape[i] = src.Shape[i]
	}
	if src.Strides != nil {
		for i := 0; i < src.Ndim; i++ {
			dest.Strides[i] = src.Strides[i]
		}
	} else {
		init_strides_from_shape(dest)
	}
}

func init_suboffsets(dest, src *Py_buffer) {
	if src.Suboffsets == nil {
		dest.Suboffsets = nil
		return
	}
	for i := 0; i < src.Ndim; i++ {
		dest.Suboffsets[i] = src.Suboffsets[i]
	}
}

/****************************************************************************/
/*                         Previously in abstract.c                         */
/****************************************************************************/

// PyBuffer_ToContiguous copies the len bytes of the memory of src into the
// contiguous buf, in C order (order 'C'), Fortran order ('F') or either
// ('A').
//
// orochi: C's Py_buffer_full, a Py_buffer followed by the arrays of its
// shape, strides and suboffsets, is a Py_buffer whose slices share one
// array.
func PyBuffer_ToContiguous(ts *ThreadState, buf []byte, src *Py_buffer, len int, order byte) int {
	var ret int

	if len != src.Len {
		PyErr_SetString(ts, PyExc_ValueError,
			"PyBuffer_ToContiguous: len != view->len")
		return -1
	}

	if PyBuffer_IsContiguous(src, order) {
		copy(buf[:len], memSlice(bufStart(src), len))
		return 0
	}

	// buffer_to_contiguous() assumes PyBUF_FULL
	var fb Py_buffer
	array := make([]int, 3*src.Ndim)
	fb.Ndim = src.Ndim
	fb.Shape = array[:src.Ndim:src.Ndim]
	fb.Strides = array[src.Ndim : 2*src.Ndim : 2*src.Ndim]
	fb.Suboffsets = array[2*src.Ndim:]

	init_shared_values(&fb, src)
	init_shape_strides(&fb, src)
	init_suboffsets(&fb, src)

	src = &fb

	ret = buffer_to_contiguous(ts, buf, src, order)
	return ret
}
