//go:build testcapi

// Translates Modules/_testbuffer.c of CPython 3.15.3: the module
// _testbuffer, with ndarray, an exporter that answers every kind of buffer
// request, staticarray, and functions that call the buffer API.
//
// orochi: how this differs from CPython:
//   - Memory (see buffer.go): the data of a base buffer is a Go []byte, and
//     base.Buf starts where C's buf points and goes on to the end of the
//     data. ND_PIL's array of pointers, which C puts before the data in one
//     block, is a []unsafe.Pointer of its own (ndbuf.ptrs), so that the
//     collector sees the pointers; base.Buf is then a view of it.
//   - Where C would read or write outside of the memory, or leave a pointer
//     there, this file does not: the arithmetic of verify_structure and of
//     ndbuf_new is checked for overflow; init_structure raises
//     verify_structure's ValueError for a shape whose product overflows; an
//     array without items (a 0 in its shape), whose strides nothing checks,
//     never moves its start; ptr_from_index raises IndexError for an item
//     past the end of a re-exporter that has no shape and an itemsize over
//     1 (C takes the index for one of bytes); ndarray_as_list takes
//     len / itemsize items when there is no shape; ndarray_subscript raises
//     its TypeError for a tuple with more slices than dimensions.
//   - A huge size fails with MemoryError (allocTooLarge) before it is
//     allocated.
//   - Deallocation: there are no reference counts. ndarray_dealloc runs
//     where C's Py_DECREF frees an ndarray that only the calling function
//     refers to. An export whose consumer the program just drops, without a
//     release, is not given back, so pop() and push() still raise
//     BufferError. ndbuf_free is gone.
//   - ND_GETBUF_UNDEFINED does not set view.Obj to an invalid pointer: it
//     stays NULL.
//   - memoryview_from_buffer makes new memory and arrays for each view, not
//     one static set, and it takes the base buffer that the view comes from
//     (base.internal) where C takes the current one of the exporter, which
//     push() may have replaced.
//   - copy_rec is that of buffer.go, which is the same function.
//   - The types are readied with the other static types, not by
//     _testbuffer_exec, and have the flag _Py_TPFLAGS_STATIC_BUILTIN as
//     they do.
//
// No function is left out.

package vm

import (
	"bytes"
	"math"
	"math/bits"
	"unsafe"
)

/* C Extension module to test all aspects of PEP-3118.
   Written by Stefan Krah. */

/* struct module */
var (
	testbuffer_structmodule Value
	testbuffer_Struct       Value
	testbuffer_calcsize     Value
)

/* cache simple format string */
const testbuffer_simple_fmt = "B"

var testbuffer_simple_format Value

func testbuffer_FIX_FORMAT(fmt string) string {
	if fmt == "" {
		return "B"
	}
	return fmt
}

/**************************************************************************/
/*                             NDArray Object                             */
/**************************************************************************/

var testbuffer_NDArray_Type TypeObject

func testbuffer_NDArray_Check(v Value) bool { return Py_IS_TYPE(v, &testbuffer_NDArray_Type) }

/* Maximum number of dimensions. */
const ND_MAX_NDIM = 2 * PyBUF_MAX_NDIM

const (
	/* Default: NumPy style (strides), read-only, no var-export, C-style layout */
	ND_DEFAULT = 0x000
	/* User configurable flags for the ndarray */
	ND_VAREXPORT = 0x001 /* change layout while buffers are exported */
	/* User configurable flags for each base buffer */
	ND_WRITABLE         = 0x002 /* mark base buffer as writable */
	ND_FORTRAN          = 0x004 /* Fortran contiguous layout */
	ND_SCALAR           = 0x008 /* scalar: ndim = 0 */
	ND_PIL              = 0x010 /* convert to PIL-style array (suboffsets) */
	ND_REDIRECT         = 0x020 /* redirect buffer requests */
	ND_GETBUF_FAIL      = 0x040 /* trigger getbuffer failure */
	ND_GETBUF_UNDEFINED = 0x080 /* undefined view.obj */
	/* Internal flags for the base buffer */
	ND_C          = 0x100 /* C contiguous layout (default) */
	ND_OWN_ARRAYS = 0x200 /* consumer owns arrays */
)

/* ndarray properties */
func ND_IS_CONSUMER(nd *testbuffer_NDArrayObject) bool { return nd.head == &nd.staticbuf }

/* ndbuf->flags properties */
func ND_C_CONTIGUOUS(flags int) bool       { return flags&(ND_SCALAR|ND_C) != 0 }
func ND_FORTRAN_CONTIGUOUS(flags int) bool { return flags&(ND_SCALAR|ND_FORTRAN) != 0 }
func ND_ANY_CONTIGUOUS(flags int) bool     { return flags&(ND_SCALAR|ND_C|ND_FORTRAN) != 0 }

/* The macros for getbuffer() requests are those of memoryobject.go. */

/* Single node of a list of base buffers. The list is needed to implement
   changes in memory layout while exported buffers are active. */

type testbuffer_ndbuf struct {
	next    *testbuffer_ndbuf
	prev    *testbuffer_ndbuf
	offset  int              /* start of the array relative to data */
	data    []byte           /* raw data */
	ptrs    []unsafe.Pointer /* orochi: the pointers of ND_PIL */
	flags   int              /* capabilities of the base buffer */
	exports int              /* number of exports */
	base    Py_buffer        /* base buffer */
}

type testbuffer_NDArrayObject struct {
	Object
	flags     int               /* ndarray flags */
	staticbuf testbuffer_ndbuf  /* static buffer for re-exporting mode */
	head      *testbuffer_ndbuf /* currently active base buffer */
}

func testbuffer_NDArrayObject_CAST(op Value) *testbuffer_NDArrayObject {
	return cast[testbuffer_NDArrayObject](op.O)
}

// testbuffer_mul returns a * b for a and b >= 0, and whether it fits.
func testbuffer_mul(a, b int) (int, bool) {
	hi, lo := bits.Mul64(uint64(a), uint64(b))
	return int(lo), hi == 0 && lo <= math.MaxInt
}

func testbuffer_ndbuf_new(ts *ThreadState, nitems, itemsize, offset, flags int) *testbuffer_ndbuf {
	len_, ok := testbuffer_mul(nitems, itemsize)
	if offset%itemsize != 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"offset must be a multiple of itemsize")
		return nil
	}
	if !ok {
		PyErr_NoMemory(ts)
		return nil
	}
	if offset < 0 || offset > len_-itemsize {
		PyErr_SetString(ts, PyExc_ValueError, "offset out of bounds")
		return nil
	}

	if allocTooLarge(len_) {
		PyErr_NoMemory(ts)
		return nil
	}
	ndbuf := &testbuffer_ndbuf{}
	ndbuf.offset = offset
	ndbuf.data = make([]byte, len_)
	ndbuf.flags = flags
	ndbuf.exports = 0

	base := &ndbuf.base
	base.Obj = NULL
	base.Buf = ndbuf.data
	base.Len = len_
	base.Itemsize = 1
	base.Readonly = 0
	base.Format = ""
	base.Ndim = 1
	base.Shape = nil
	base.Strides = nil
	base.Suboffsets = nil
	base.Internal = ndbuf

	return ndbuf
}

func testbuffer_ndbuf_push(nd *testbuffer_NDArrayObject, elt *testbuffer_ndbuf) {
	elt.next = nd.head
	if nd.head != nil {
		nd.head.prev = elt
	}
	nd.head = elt
	elt.prev = nil
}

func testbuffer_ndbuf_delete(nd *testbuffer_NDArrayObject, elt *testbuffer_ndbuf) {
	if elt.prev != nil {
		elt.prev.next = elt.next
	} else {
		nd.head = elt.next
	}

	if elt.next != nil {
		elt.next.prev = elt.prev
	}
}

func testbuffer_ndbuf_pop(nd *testbuffer_NDArrayObject) {
	testbuffer_ndbuf_delete(nd, nd.head)
}

func testbuffer_ndarray_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	nd := &testbuffer_NDArrayObject{Object: Object{ObType: &testbuffer_NDArray_Type}}
	nd.flags = 0
	nd.head = nil
	return valueOf(nd)
}

// testbuffer_ndarray_dealloc is the deallocation of an ndarray (see the top
// of the file).
func testbuffer_ndarray_dealloc(ts *ThreadState, self *testbuffer_NDArrayObject) {
	if self.head != nil {
		if ND_IS_CONSUMER(self) {
			PyBuffer_Release(ts, &self.head.base)
		} else {
			for self.head != nil {
				testbuffer_ndbuf_pop(self)
			}
		}
	}
}

func testbuffer_ndarray_init_staticbuf(ts *ThreadState, exporter Value, nd *testbuffer_NDArrayObject, flags int) int {
	base := &nd.staticbuf.base

	if PyObject_GetBuffer(ts, exporter, base, flags) < 0 {
		return -1
	}

	nd.head = &nd.staticbuf

	nd.head.next = nil
	nd.head.prev = nil
	nd.head.offset = -1
	nd.head.data = nil
	nd.head.ptrs = nil

	nd.head.flags = ND_WRITABLE
	if base.Readonly != 0 {
		nd.head.flags = 0
	}
	nd.head.exports = 0

	return 0
}

func testbuffer_init_flags(ndbuf *testbuffer_ndbuf) {
	if ndbuf.base.Ndim == 0 {
		ndbuf.flags |= ND_SCALAR
	}
	if ndbuf.base.Suboffsets != nil {
		ndbuf.flags |= ND_PIL
	}
	if PyBuffer_IsContiguous(&ndbuf.base, 'C') {
		ndbuf.flags |= ND_C
	}
	if PyBuffer_IsContiguous(&ndbuf.base, 'F') {
		ndbuf.flags |= ND_FORTRAN
	}
}

/****************************************************************************/
/*                          Buffer/List conversions                         */
/****************************************************************************/

/* Get number of members in a struct: see issue #12740 */
func testbuffer_get_nmemb(s Value) int {
	return cast[PyStructObject](s.O).s_len
}

// testbuffer_item_args fills args[2:] with the members of item, as
// pack_from_list and pack_single do.
func testbuffer_item_args(ts *ThreadState, args *TupleObject, item Value, nmemb int) bool {
	if (PyBytes_Check(item) || PyLong_Check(item) ||
		PyFloat_Check(item) || PyComplex_Check(item)) && nmemb == 1 {
		PyTuple_SET_ITEM(args, 2, item)
		return true
	}
	if PyList_Check(item) || PyTuple_Check(item) {
		n := PySequence_Length(ts, item)
		if members := PySequence_Fast_ITEMS(item); n == nmemb && len(members) >= n {
			for j := 0; j < nmemb; j++ {
				PyTuple_SET_ITEM(args, 2+j, members[j])
			}
			return true
		}
	}
	PyErr_SetString(ts, PyExc_ValueError,
		"mismatch between initializer element and format string")
	return false
}

/*
Pack all items into the buffer of 'obj'. The 'format' parameter must be

	in struct module syntax. For standard C types, a single item is an integer.
	For compound types, a single item is a tuple of integers.
*/
func testbuffer_pack_from_list(ts *ThreadState, obj Value, items []Value, format Value,
	itemsize int) int {
	structobj := PyObject_CallFunctionObjArgs(ts, testbuffer_Struct, format)
	if structobj.IsNULL() {
		return -1
	}

	nitems := len(items)
	nmemb := testbuffer_get_nmemb(structobj)

	pack_into := PyObject_GetAttrString(ts, structobj, "pack_into")
	if pack_into.IsNULL() {
		return -1
	}

	for i := 0; i < nitems; i++ {
		// orochi: a new tuple for each call, where C reuses one.
		args := PyTuple_New(2 + nmemb)
		PyTuple_SET_ITEM(args, 0, obj)
		PyTuple_SET_ITEM(args, 1, PyLong_FromSsize_t(i*itemsize))

		if !testbuffer_item_args(ts, args, items[i], nmemb) {
			return -1
		}

		if PyObject_CallObject(ts, pack_into, args.value()).IsNULL() {
			return -1
		}
	}

	return 0
}

/* Pack single element */
func testbuffer_pack_single(ts *ThreadState, ptr unsafe.Pointer, item Value, fmt string, itemsize int) int {
	if fmt == "" {
		fmt = "B"
	}

	format := PyUnicode_FromString(fmt)

	structobj := PyObject_CallFunctionObjArgs(ts, testbuffer_Struct, format)
	if structobj.IsNULL() {
		return -1
	}

	nmemb := testbuffer_get_nmemb(structobj)

	mview := PyMemoryView_FromMemory(ts, memSlice(ptr, itemsize), PyBUF_WRITE)
	if mview.IsNULL() {
		return -1
	}

	zero := PyLong_FromLong(0)

	pack_into := PyObject_GetAttrString(ts, structobj, "pack_into")
	if pack_into.IsNULL() {
		return -1
	}

	args := PyTuple_New(2 + nmemb)

	PyTuple_SET_ITEM(args, 0, mview)
	PyTuple_SET_ITEM(args, 1, zero)

	if !testbuffer_item_args(ts, args, item, nmemb) {
		return -1
	}

	if PyObject_CallObject(ts, pack_into, args.value()).IsNULL() {
		return -1
	}
	return 0
}

func testbuffer_cmp_structure(dest, src *Py_buffer) int {
	if testbuffer_FIX_FORMAT(dest.Format) != testbuffer_FIX_FORMAT(src.Format) ||
		dest.Itemsize != src.Itemsize ||
		dest.Ndim != src.Ndim {
		return -1
	}

	for i := 0; i < dest.Ndim; i++ {
		if dest.Shape[i] != src.Shape[i] {
			return -1
		}
		if dest.Shape[i] == 0 {
			break
		}
	}

	return 0
}

/*
Copy src to dest. Both buffers must have the same format, itemsize,

	ndim and shape. Copying is atomic, the function never fails with
	a partial copy.
*/
func testbuffer_copy_buffer(ts *ThreadState, dest, src *Py_buffer) int {
	var mem []byte

	if testbuffer_cmp_structure(dest, src) < 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"ndarray assignment: lvalue and rvalue have different structures")
		return -1
	}

	// orochi: nothing to copy (see the top of the file).
	if testbuffer_zero_in_shape(dest) {
		return 0
	}

	if (dest.Suboffsets != nil && dest.Suboffsets[dest.Ndim-1] >= 0) ||
		(src.Suboffsets != nil && src.Suboffsets[src.Ndim-1] >= 0) ||
		dest.Strides[dest.Ndim-1] != dest.Itemsize ||
		src.Strides[src.Ndim-1] != src.Itemsize {
		n, ok := testbuffer_mul(dest.Shape[dest.Ndim-1], dest.Itemsize)
		if !ok || allocTooLarge(n) {
			PyErr_NoMemory(ts)
			return -1
		}
		mem = make([]byte, n)
	}

	copy_rec(dest.Shape, dest.Ndim, dest.Itemsize,
		bufStart(dest), dest.Strides, dest.Suboffsets,
		bufStart(src), src.Strides, src.Suboffsets,
		mem)

	return 0
}

// testbuffer_zero_in_shape reports whether the array of view has no items.
func testbuffer_zero_in_shape(view *Py_buffer) bool {
	for _, n := range view.Shape {
		if n == 0 {
			return true
		}
	}
	return false
}

/* Unpack single element */
func testbuffer_unpack_single(ts *ThreadState, ptr unsafe.Pointer, fmt string, itemsize int) Value {
	if fmt == "" {
		fmt = "B"
		itemsize = 1
	}

	unpack_from := PyObject_GetAttrString(ts, testbuffer_structmodule, "unpack_from")
	if unpack_from.IsNULL() {
		return NULL
	}

	mview := PyMemoryView_FromMemory(ts, memSlice(ptr, itemsize), PyBUF_READ)
	if mview.IsNULL() {
		return NULL
	}

	x := PyObject_CallFunctionObjArgs(ts, unpack_from, PyUnicode_FromString(fmt), mview)
	if x.IsNULL() {
		return NULL
	}

	if PyTuple_GET_SIZE(asTuple(x)) == 1 {
		return PyTuple_GET_ITEM(asTuple(x), 0)
	}

	return x
}

/*
Unpack a multi-dimensional matrix into a nested list. Return a scalar

	for ndim = 0.
*/
func testbuffer_unpack_rec(ts *ThreadState, unpack_from Value, ptr unsafe.Pointer, mview Value, item []byte,
	shape, strides, suboffsets []int, ndim, itemsize int, empty bool) Value {
	if ndim == 0 {
		copy(item, memSlice(ptr, itemsize))
		x := PyObject_CallFunctionObjArgs(ts, unpack_from, mview)
		if x.IsNULL() {
			return NULL
		}
		if PyTuple_GET_SIZE(asTuple(x)) == 1 {
			return PyTuple_GET_ITEM(asTuple(x), 0)
		}
		return x
	}

	if shape[0] > math.MaxInt/16 || allocTooLarge(shape[0]*16) {
		return PyErr_NoMemory(ts)
	}
	lst := PyList_New(shape[0])

	var subsub []int
	if suboffsets != nil {
		subsub = suboffsets[1:]
	}
	for i := 0; i < shape[0]; i++ {
		// orochi: each pointer comes from the first one, so that none
		// points past the memory, and stays there in an array without
		// items.
		nextptr := ptr
		if !empty {
			nextptr = ADJUST_PTR(unsafe.Add(ptr, i*strides[0]), suboffsets, 0)
		}

		x := testbuffer_unpack_rec(ts, unpack_from, nextptr, mview, item,
			shape[1:], strides[1:], subsub,
			ndim-1, itemsize, empty)
		if x.IsNULL() {
			return NULL
		}

		PyList_SET_ITEM(lst, i, x)
	}

	return lst.value()
}

func testbuffer_ndarray_as_list(ts *ThreadState, nd *testbuffer_NDArrayObject) Value {
	base := &nd.head.base
	shape := base.Shape
	strides := base.Strides
	fmt := base.Format

	if fmt == "" {
		PyErr_SetString(ts, PyExc_ValueError,
			"ndarray: tolist() does not support format=NULL, use "+
				"tobytes()")
		return NULL
	}
	if shape == nil && base.Ndim == 1 {
		// orochi: C's shape is len, the number of bytes.
		n := base.Len
		if base.Itemsize > 1 {
			n /= base.Itemsize
		}
		shape = []int{n}
		strides = []int{base.Itemsize}
	} else if strides == nil && base.Ndim > 0 {
		strides = testbuffer_strides_from_shape(nd.head, 0)
	}

	format := PyUnicode_FromString(fmt)

	structobj := PyObject_CallFunctionObjArgs(ts, testbuffer_Struct, format)
	if structobj.IsNULL() {
		return NULL
	}

	unpack_from := PyObject_GetAttrString(ts, structobj, "unpack_from")
	if unpack_from.IsNULL() {
		return NULL
	}

	item := make([]byte, base.Itemsize)

	mview := PyMemoryView_FromMemory(ts, item, PyBUF_WRITE)
	if mview.IsNULL() {
		return NULL
	}

	return testbuffer_unpack_rec(ts, unpack_from, bufStart(base), mview, item,
		shape, strides, base.Suboffsets,
		base.Ndim, base.Itemsize, testbuffer_zero_in_shape(base))
}

/****************************************************************************/
/*                            Initialize ndbuf                              */
/****************************************************************************/

/*
   State of a new ndbuf during initialization. 'OK' means that initialization
   is complete. 'PTR' means that a pointer has been initialized, but the
   state of the memory is still undefined and ndbuf->offset is disregarded.

  +-----------------+-----------+-------------+----------------+
  |                 | ndbuf_new | init_simple | init_structure |
  +-----------------+-----------+-------------+----------------+
  | next            | OK (NULL) |     OK      |       OK       |
  +-----------------+-----------+-------------+----------------+
  | prev            | OK (NULL) |     OK      |       OK       |
  +-----------------+-----------+-------------+----------------+
  | len             |    OK     |     OK      |       OK       |
  +-----------------+-----------+-------------+----------------+
  | offset          |    OK     |     OK      |       OK       |
  +-----------------+-----------+-------------+----------------+
  | data            |    PTR    |     OK      |       OK       |
  +-----------------+-----------+-------------+----------------+
  | flags           |    user   |    user     |       OK       |
  +-----------------+-----------+-------------+----------------+
  | exports         |   OK (0)  |     OK      |       OK       |
  +-----------------+-----------+-------------+----------------+
  | base.obj        | OK (NULL) |     OK      |       OK       |
  +-----------------+-----------+-------------+----------------+
  | base.buf        |    PTR    |     PTR     |       OK       |
  +-----------------+-----------+-------------+----------------+
  | base.len        | len(data) |  len(data)  |       OK       |
  +-----------------+-----------+-------------+----------------+
  | base.itemsize   |     1     |     OK      |       OK       |
  +-----------------+-----------+-------------+----------------+
  | base.readonly   |     0     |     OK      |       OK       |
  +-----------------+-----------+-------------+----------------+
  | base.format     |    NULL   |     OK      |       OK       |
  +-----------------+-----------+-------------+----------------+
  | base.ndim       |     1     |      1      |       OK       |
  +-----------------+-----------+-------------+----------------+
  | base.shape      |    NULL   |    NULL     |       OK       |
  +-----------------+-----------+-------------+----------------+
  | base.strides    |    NULL   |    NULL     |       OK       |
  +-----------------+-----------+-------------+----------------+
  | base.suboffsets |    NULL   |    NULL     |       OK       |
  +-----------------+-----------+-------------+----------------+
  | base.internal   |    OK     |    OK       |       OK       |
  +-----------------+-----------+-------------+----------------+

*/

func testbuffer_get_itemsize(ts *ThreadState, format Value) int {
	tmp := PyObject_CallFunctionObjArgs(ts, testbuffer_calcsize, format)
	if tmp.IsNULL() {
		return -1
	}
	return PyLong_AsSsize_t(ts, tmp)
}

func testbuffer_get_format(ts *ThreadState, format Value) (string, bool) {
	tmp := PyUnicode_AsASCIIString(ts, format)
	if tmp.IsNULL() {
		return "", false
	}
	// strcpy stops at a NUL.
	fmt := PyBytes_AS_STRING(tmp)
	for i := 0; i < len(fmt); i++ {
		if fmt[i] == 0 {
			fmt = fmt[:i]
			break
		}
	}
	return fmt, true
}

func testbuffer_init_simple(ts *ThreadState, ndbuf *testbuffer_ndbuf, items []Value, format Value,
	itemsize int) int {
	base := &ndbuf.base

	mview := PyMemoryView_FromBuffer(ts, base)
	if mview.IsNULL() {
		return -1
	}

	if testbuffer_pack_from_list(ts, mview, items, format, itemsize) < 0 {
		return -1
	}

	base.Readonly = 1
	if ndbuf.flags&ND_WRITABLE != 0 {
		base.Readonly = 0
	}
	base.Itemsize = itemsize
	fmt, ok := testbuffer_get_format(ts, format)
	if !ok {
		return -1
	}
	base.Format = fmt

	return 0
}

func testbuffer_seq_as_ssize_array(ts *ThreadState, seq []Value, is_shape bool) []int {
	/* ndim = len <= ND_MAX_NDIM, so PyMem_New() is actually not needed. */
	dest := make([]int, len(seq))

	for i, tmp := range seq {
		if !PyLong_Check(tmp) {
			name := "strides"
			if is_shape {
				name = "shape"
			}
			PyErr_Format(ts, PyExc_ValueError,
				"elements of %s must be integers",
				name)
			return nil
		}
		x := PyLong_AsSsize_t(ts, tmp)
		if PyErr_Occurred(ts) != nil {
			return nil
		}
		if is_shape && x < 0 {
			PyErr_Format(ts, PyExc_ValueError,
				"elements of shape must be integers >= 0")
			return nil
		}
		dest[i] = x
	}

	return dest
}

func testbuffer_strides_from_shape(ndbuf *testbuffer_ndbuf, flags int) []int {
	base := &ndbuf.base

	s := make([]int, base.Ndim)

	if flags&ND_FORTRAN != 0 {
		s[0] = base.Itemsize
		for i := 1; i < base.Ndim; i++ {
			s[i] = s[i-1] * base.Shape[i-1]
		}
	} else {
		s[base.Ndim-1] = base.Itemsize
		for i := base.Ndim - 2; i >= 0; i-- {
			s[i] = s[i+1] * base.Shape[i+1]
		}
	}

	return s
}

/* Bounds check:

   len := complete length of allocated memory
   offset := start of the array

   A single array element is indexed by:

     i = indices[0] * strides[0] + indices[1] * strides[1] + ...

   imin is reached when all indices[n] combined with positive strides are 0
   and all indices combined with negative strides are shape[n]-1, which is
   the maximum index for the nth dimension.

   imax is reached when all indices[n] combined with negative strides are 0
   and all indices combined with positive strides are shape[n]-1.
*/

// orochi: the sums cannot overflow: below is what imin may still take away
// from offset, and above what imax may still add to it.
func testbuffer_verify_structure(ts *ThreadState, len_, itemsize, offset int,
	shape, strides []int, ndim int) int {
	invalid_combination := func() int {
		PyErr_SetString(ts, PyExc_ValueError,
			"invalid combination of buffer, shape and strides")
		return -1
	}

	if ndim == 0 && (offset < 0 || offset > len_-itemsize) {
		return invalid_combination()
	}

	for n := 0; n < ndim; n++ {
		if strides[n]%itemsize != 0 {
			PyErr_SetString(ts, PyExc_ValueError,
				"strides must be a multiple of itemsize")
			return -1
		}
	}

	for n := 0; n < ndim; n++ {
		if shape[n] == 0 {
			return 0
		}
	}

	below := offset
	above := len_ - itemsize - offset
	if below < 0 || above < 0 {
		return invalid_combination()
	}
	for n := 0; n < ndim; n++ {
		if strides[n] == math.MinInt && shape[n] > 1 {
			return invalid_combination()
		}
		if strides[n] <= 0 {
			x, ok := testbuffer_mul(shape[n]-1, max(-strides[n], 0))
			if !ok || x > below {
				return invalid_combination()
			}
			below -= x
		} else {
			x, ok := testbuffer_mul(shape[n]-1, strides[n])
			if !ok || x > above {
				return invalid_combination()
			}
			above -= x
		}
	}

	return 0
}

/*
   Convert a NumPy-style array to an array using suboffsets to stride in
   the first dimension. Requirements: ndim > 0.

   Contiguous example
   ==================

     Input:
     ------
       shape      = {2, 2, 3};
       strides    = {6, 3, 1};
       suboffsets = NULL;
       data       = {0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11};
       buf        = &data[0]

     Output:
     -------
       shape      = {2, 2, 3};
       strides    = {sizeof(char *), 3, 1};
       suboffsets = {0, -1, -1};
       data       = {p1, p2, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11};
                     |   |   ^                 ^
                     `---'---'                 |
                         |                     |
                         `---------------------'
       buf        = &data[0]

     So, in the example the input resembles the three-dimensional array
     char v[2][2][3], while the output resembles an array of two pointers
     to two-dimensional arrays: char (*v[2])[2][3].


   Non-contiguous example:
   =======================

     Input (with offset and negative strides):
     -----------------------------------------
       shape      = {2, 2, 3};
       strides    = {-6, 3, -1};
       offset     = 8
       suboffsets = NULL;
       data       = {0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11};

     Output:
     -------
       shape      = {2, 2, 3};
       strides    = {-sizeof(char *), 3, -1};
       suboffsets = {2, -1, -1};
       newdata    = {p1, p2, 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11};
                     |   |   ^     ^           ^     ^
                     `---'---'     |           |     `- p2+suboffsets[0]
                         |         `-----------|--- p1+suboffsets[0]
                         `---------------------'
       buf        = &newdata[1]  # striding backwards over the pointers.

     suboffsets[0] is the same as the offset that one would specify if
     the two {2, 3} subarrays were created directly, hence the name.
*/

// orochi: the pointers are in memory of their own (see the top of the file).
func testbuffer_init_suboffsets(ts *ThreadState, ndbuf *testbuffer_ndbuf) int {
	const sizeof_char_p = int(unsafe.Sizeof(unsafe.Pointer(nil)))
	base := &ndbuf.base

	/* Allocate new data with additional space for shape[0] pointers. */
	addsize, ok := testbuffer_mul(base.Shape[0], sizeof_char_p)
	if !ok || allocTooLarge(addsize) {
		PyErr_NoMemory(ts)
		return -1
	}
	ndbuf.ptrs = make([]unsafe.Pointer, base.Shape[0])
	if len(ndbuf.ptrs) == 0 {
		base.Buf = ndbuf.data
	} else {
		base.Buf = memSlice(unsafe.Pointer(&ndbuf.ptrs[0]), addsize)
	}

	/* imin: minimum index of the input array relative to ndbuf->offset.
	   suboffset0: offset for each sub-array of the output. This is the
	               same as calculating -imin' for a sub-array of ndim-1. */
	imin, suboffset0 := 0, 0
	for n := 0; n < base.Ndim; n++ {
		if base.Shape[n] == 0 {
			break
		}
		if base.Strides[n] <= 0 {
			x := (base.Shape[n] - 1) * base.Strides[n]
			imin += x
			if n >= 1 {
				suboffset0 += -x
			}
		}
	}

	/* Initialize the array of pointers to the sub-arrays. */
	start := ndbuf.offset + imin
	step := base.Strides[0]
	if step < 0 {
		step = -step
	}

	empty := testbuffer_zero_in_shape(base)
	for n := range ndbuf.ptrs {
		if empty {
			ndbuf.ptrs[n] = unsafe.Pointer(&ndbuf.data[0])
		} else {
			ndbuf.ptrs[n] = unsafe.Pointer(&ndbuf.data[start+n*step])
		}
	}

	/* Initialize suboffsets. */
	base.Suboffsets = make([]int, base.Ndim)
	base.Suboffsets[0] = suboffset0
	for n := 1; n < base.Ndim; n++ {
		base.Suboffsets[n] = -1
	}

	/* Adjust strides for the first (zeroth) dimension. */
	if base.Strides[0] >= 0 {
		base.Strides[0] = sizeof_char_p
	} else {
		/* Striding backwards. */
		base.Strides[0] = -sizeof_char_p
		if base.Shape[0] > 0 {
			base.Buf = base.Buf[(base.Shape[0]-1)*sizeof_char_p:]
		}
	}

	ndbuf.flags &^= (ND_C | ND_FORTRAN)
	ndbuf.offset = 0
	return 0
}

// testbuffer_init_len sets the length of base. orochi: it reports whether
// the product fits.
func testbuffer_init_len(base *Py_buffer) bool {
	if testbuffer_zero_in_shape(base) {
		base.Len = 0
		return true
	}
	ok := true
	base.Len = 1
	for i := 0; i < base.Ndim && ok; i++ {
		base.Len, ok = testbuffer_mul(base.Len, base.Shape[i])
	}
	if ok {
		base.Len, ok = testbuffer_mul(base.Len, base.Itemsize)
	}
	return ok
}

func testbuffer_init_structure(ts *ThreadState, ndbuf *testbuffer_ndbuf, shape, strides []Value,
	ndim int) int {
	base := &ndbuf.base

	base.Ndim = ndim
	if ndim == 0 {
		if ndbuf.flags&ND_PIL != 0 {
			PyErr_SetString(ts, PyExc_TypeError,
				"ndim = 0 cannot be used in conjunction with ND_PIL")
			return -1
		}
		ndbuf.flags |= (ND_SCALAR | ND_C | ND_FORTRAN)
		return 0
	}

	/* shape */
	base.Shape = testbuffer_seq_as_ssize_array(ts, shape, true)
	if base.Shape == nil {
		return -1
	}

	/* strides */
	if strides != nil {
		base.Strides = testbuffer_seq_as_ssize_array(ts, strides, false)
	} else {
		base.Strides = testbuffer_strides_from_shape(ndbuf, ndbuf.flags)
	}
	if base.Strides == nil {
		return -1
	}
	if testbuffer_verify_structure(ts, base.Len, base.Itemsize, ndbuf.offset,
		base.Shape, base.Strides, ndim) < 0 {
		return -1
	}

	/* buf */
	base.Buf = ndbuf.data[ndbuf.offset:]

	/* len */
	if !testbuffer_init_len(base) {
		PyErr_SetString(ts, PyExc_ValueError,
			"invalid combination of buffer, shape and strides")
		return -1
	}

	/* ndbuf->flags */
	if PyBuffer_IsContiguous(base, 'C') {
		ndbuf.flags |= ND_C
	}
	if PyBuffer_IsContiguous(base, 'F') {
		ndbuf.flags |= ND_FORTRAN
	}

	/* convert numpy array to suboffset representation */
	if ndbuf.flags&ND_PIL != 0 {
		/* modifies base->buf, base->strides and base->suboffsets **/
		return testbuffer_init_suboffsets(ts, ndbuf)
	}

	return 0
}

func testbuffer_init_ndbuf(ts *ThreadState, items, shape, strides Value,
	offset int, format Value, flags int) *testbuffer_ndbuf {
	/* ndim = len(shape) */
	if CHECK_LIST_OR_TUPLE(ts, shape, "shape") {
		return nil
	}
	shape_items := PySequence_Fast_ITEMS(shape)
	ndim := len(shape_items)
	if ndim > ND_MAX_NDIM {
		PyErr_Format(ts, PyExc_ValueError,
			"ndim must not exceed %d", ND_MAX_NDIM)
		return nil
	}

	/* len(strides) = len(shape) */
	var strides_items []Value
	if !strides.IsNULL() {
		if CHECK_LIST_OR_TUPLE(ts, strides, "strides") {
			return nil
		}
		strides_items = PySequence_Fast_ITEMS(strides)
		if len(strides_items) == 0 {
			strides_items = nil
		} else if flags&ND_FORTRAN != 0 {
			PyErr_SetString(ts, PyExc_TypeError,
				"ND_FORTRAN cannot be used together with strides")
			return nil
		} else if len(strides_items) != ndim {
			PyErr_SetString(ts, PyExc_ValueError,
				"len(shape) != len(strides)")
			return nil
		}
	}

	/* itemsize */
	itemsize := testbuffer_get_itemsize(ts, format)
	if itemsize <= 0 {
		if itemsize == 0 {
			PyErr_SetString(ts, PyExc_ValueError,
				"itemsize must not be zero")
		}
		return nil
	}

	/* convert scalar to list */
	if ndim == 0 {
		items = PyTuple_Pack(items)
	} else {
		if CHECK_LIST_OR_TUPLE(ts, items, "items") {
			return nil
		}
	}

	/* number of items */
	items_items := PySequence_Fast_ITEMS(items)
	nitems := len(items_items)
	if nitems == 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"initializer list or tuple must not be empty")
		return nil
	}

	ndbuf := testbuffer_ndbuf_new(ts, nitems, itemsize, offset, flags)
	if ndbuf == nil {
		return nil
	}

	if testbuffer_init_simple(ts, ndbuf, items_items, format, itemsize) < 0 {
		return nil
	}
	if testbuffer_init_structure(ts, ndbuf, shape_items, strides_items, ndim) < 0 {
		return nil
	}

	return ndbuf
}

/* initialize and push a new base onto the linked list */
func testbuffer_ndarray_push_base(ts *ThreadState, nd *testbuffer_NDArrayObject, items,
	shape, strides Value,
	offset int, format Value, flags int) int {
	ndbuf := testbuffer_init_ndbuf(ts, items, shape, strides, offset, format, flags)
	if ndbuf == nil {
		return -1
	}

	testbuffer_ndbuf_push(nd, ndbuf)
	return 0
}

const testbuffer_PyBUF_UNUSED = 0x10000

var testbuffer_ndarray_init_kwlist = []string{
	"obj", "shape", "strides", "offset", "format", "flags", "getbuf",
}

func testbuffer_ndarray_init(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) int {
	nd := testbuffer_NDArrayObject_CAST(self)
	var v Value                        /* initializer: scalar, list, tuple or base object */
	var shape Value                    /* size of each dimension */
	var strides Value                  /* number of bytes to the next elt in each dim */
	offset := 0                        /* buffer offset */
	format := testbuffer_simple_format /* struct module specifier: "B" */
	flags := ND_DEFAULT                /* base buffer and ndarray flags */

	getbuf := testbuffer_PyBUF_UNUSED /* re-exporter: getbuffer request flags */

	if !PyArg_ParseTupleAndKeywords(ts, args, kwds, "O|OOnOii", testbuffer_ndarray_init_kwlist,
		&v, &shape, &strides, &offset, &format, &flags, &getbuf) {
		return -1
	}

	/* NDArrayObject is re-exporter */
	if PyObject_CheckBuffer(v) && shape.IsNULL() {
		if !strides.IsNULL() || offset != 0 || !Is(format, testbuffer_simple_format) ||
			!(flags == ND_DEFAULT || flags == ND_REDIRECT) {
			PyErr_SetString(ts, PyExc_TypeError,
				"construction from exporter object only takes 'obj', 'getbuf' "+
					"and 'flags' arguments")
			return -1
		}

		if getbuf == testbuffer_PyBUF_UNUSED {
			getbuf = PyBUF_FULL_RO
		}

		if testbuffer_ndarray_init_staticbuf(ts, v, nd, getbuf) < 0 {
			return -1
		}

		testbuffer_init_flags(nd.head)
		nd.head.flags |= flags

		return 0
	}

	/* NDArrayObject is the original base object. */
	if getbuf != testbuffer_PyBUF_UNUSED {
		PyErr_SetString(ts, PyExc_TypeError,
			"getbuf argument only valid for construction from exporter "+
				"object")
		return -1
	}
	if shape.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError,
			"shape is a required argument when constructing from "+
				"list, tuple or scalar")
		return -1
	}

	if flags&ND_VAREXPORT != 0 {
		nd.flags |= ND_VAREXPORT
		flags &^= ND_VAREXPORT
	}

	/* Initialize and push the first base buffer onto the linked list. */
	return testbuffer_ndarray_push_base(ts, nd, v, shape, strides, offset, format, flags)
}

var testbuffer_ndarray_push_kwlist = []string{
	"items", "shape", "strides", "offset", "format", "flags",
}

// testbuffer_cannot_change raises the BufferError of push and pop for an
// ndarray with exports.
func testbuffer_cannot_change(ts *ThreadState, nd *testbuffer_NDArrayObject) Value {
	s := "s"
	if nd.head.exports == 1 {
		s = ""
	}
	return PyErr_Format(ts, PyExc_BufferError,
		"cannot change structure: %zd exported buffer%s",
		nd.head.exports, s)
}

/* Push an additional base onto the linked list. */
func testbuffer_ndarray_push(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	nd := testbuffer_NDArrayObject_CAST(self)
	var items Value                    /* initializer: scalar, list or tuple */
	var shape Value                    /* size of each dimension */
	var strides Value                  /* number of bytes to the next elt in each dim */
	format := testbuffer_simple_format /* struct module specifier: "B" */
	offset := 0                        /* buffer offset */
	flags := ND_DEFAULT                /* base buffer flags */

	if !PyArg_ParseTupleAndKeywords(ts, args, kwds, "OO|OnOi", testbuffer_ndarray_push_kwlist,
		&items, &shape, &strides, &offset, &format, &flags) {
		return NULL
	}

	if flags&ND_VAREXPORT != 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"ND_VAREXPORT flag can only be used during object creation")
		return NULL
	}
	if ND_IS_CONSUMER(nd) {
		PyErr_SetString(ts, PyExc_BufferError,
			"structure of re-exporting object is immutable")
		return NULL
	}
	if nd.flags&ND_VAREXPORT == 0 && nd.head.exports > 0 {
		return testbuffer_cannot_change(ts, nd)
	}

	if testbuffer_ndarray_push_base(ts, nd, items, shape, strides,
		offset, format, flags) < 0 {
		return NULL
	}
	return Py_None
}

/* Pop a base from the linked list (if possible). */
func testbuffer_ndarray_pop(ts *ThreadState, self Value) Value {
	nd := testbuffer_NDArrayObject_CAST(self)
	if ND_IS_CONSUMER(nd) {
		PyErr_SetString(ts, PyExc_BufferError,
			"structure of re-exporting object is immutable")
		return NULL
	}
	if nd.head.exports > 0 {
		return testbuffer_cannot_change(ts, nd)
	}
	if nd.head.next == nil {
		PyErr_SetString(ts, PyExc_BufferError,
			"list only has a single base")
		return NULL
	}

	testbuffer_ndbuf_pop(nd)
	return Py_None
}

/**************************************************************************/
/*                               getbuffer                                */
/**************************************************************************/

func testbuffer_ndarray_getbuf(ts *ThreadState, op Value, view *Py_buffer, flags int) int {
	self := testbuffer_NDArrayObject_CAST(op)
	ndbuf := self.head
	base := &ndbuf.base
	baseflags := ndbuf.flags

	/* redirect mode */
	if !base.Obj.IsNULL() && baseflags&ND_REDIRECT != 0 {
		return PyObject_GetBuffer(ts, base.Obj, view, flags)
	}

	/* start with complete information */
	*view = *base
	view.Obj = NULL

	/* reconstruct format */
	if view.Format == "" {
		view.Format = "B"
	}

	if base.Ndim != 0 &&
		((REQ_SHAPE(flags) && base.Shape == nil) ||
			(REQ_STRIDES(flags) && base.Strides == nil)) {
		/* The ndarray is a re-exporter that has been created without full
		   information for testing purposes. In this particular case the
		   ndarray is not a PEP-3118 compliant buffer provider. */
		PyErr_SetString(ts, PyExc_BufferError,
			"re-exporter does not provide format, shape or strides")
		return -1
	}

	if baseflags&ND_GETBUF_FAIL != 0 {
		PyErr_SetString(ts, PyExc_BufferError,
			"ND_GETBUF_FAIL: forced test exception")
		// orochi: ND_GETBUF_UNDEFINED leaves view.Obj NULL (see the top
		// of the file).
		return -1
	}

	if REQ_WRITABLE(flags) && base.Readonly != 0 {
		PyErr_SetString(ts, PyExc_BufferError,
			"ndarray is not writable")
		return -1
	}
	if !REQ_FORMAT(flags) {
		/* NULL indicates that the buffer's data type has been cast to 'B'.
		   view->itemsize is the _previous_ itemsize. If shape is present,
		   the equality product(shape) * itemsize = len still holds at this
		   point. The equality calcsize(format) = itemsize does _not_ hold
		   from here on! */
		view.Format = ""
	}

	if REQ_C_CONTIGUOUS(flags) && !ND_C_CONTIGUOUS(baseflags) {
		PyErr_SetString(ts, PyExc_BufferError,
			"ndarray is not C-contiguous")
		return -1
	}
	if REQ_F_CONTIGUOUS(flags) && !ND_FORTRAN_CONTIGUOUS(baseflags) {
		PyErr_SetString(ts, PyExc_BufferError,
			"ndarray is not Fortran contiguous")
		return -1
	}
	if REQ_ANY_CONTIGUOUS(flags) && !ND_ANY_CONTIGUOUS(baseflags) {
		PyErr_SetString(ts, PyExc_BufferError,
			"ndarray is not contiguous")
		return -1
	}
	if !REQ_INDIRECT(flags) && baseflags&ND_PIL != 0 {
		PyErr_SetString(ts, PyExc_BufferError,
			"ndarray cannot be represented without suboffsets")
		return -1
	}
	if !REQ_STRIDES(flags) {
		if !ND_C_CONTIGUOUS(baseflags) {
			PyErr_SetString(ts, PyExc_BufferError,
				"ndarray is not C-contiguous")
			return -1
		}
		view.Strides = nil
	}
	if !REQ_SHAPE(flags) {
		/* PyBUF_SIMPLE or PyBUF_WRITABLE: at this point buf is C-contiguous,
		   so base->buf = ndbuf->data. */
		if view.Format != "" {
			/* PyBUF_SIMPLE|PyBUF_FORMAT and PyBUF_WRITABLE|PyBUF_FORMAT do
			   not make sense. */
			PyErr_Format(ts, PyExc_BufferError,
				"ndarray: cannot cast to unsigned bytes if the format flag "+
					"is present")
			return -1
		}
		/* product(shape) * itemsize = len and calcsize(format) = itemsize
		   do _not_ hold from here on! */
		view.Ndim = 1
		view.Shape = nil
	}

	/* Ascertain that the new buffer has the same contiguity as the exporter */
	if ND_C_CONTIGUOUS(baseflags) != PyBuffer_IsContiguous(view, 'C') ||
		/* skip cast to 1-d */
		(view.Format != "" && view.Shape != nil &&
			ND_FORTRAN_CONTIGUOUS(baseflags) != PyBuffer_IsContiguous(view, 'F')) ||
		/* cast to 1-d */
		(view.Format == "" && view.Shape == nil &&
			!PyBuffer_IsContiguous(view, 'F')) {
		PyErr_SetString(ts, PyExc_BufferError,
			"ndarray: contiguity mismatch in getbuf()")
		return -1
	}

	view.Obj = op
	self.head.exports++

	return 0
}

func testbuffer_ndarray_releasebuf(ts *ThreadState, op Value, view *Py_buffer) {
	self := testbuffer_NDArrayObject_CAST(op)
	if !ND_IS_CONSUMER(self) {
		ndbuf := view.Internal.(*testbuffer_ndbuf)
		ndbuf.exports--
		if ndbuf.exports == 0 && ndbuf != self.head {
			testbuffer_ndbuf_delete(self, ndbuf)
		}
	}
}

/**************************************************************************/
/*                           indexing/slicing                             */
/**************************************************************************/

func testbuffer_ptr_from_index(ts *ThreadState, base *Py_buffer, index int) unsafe.Pointer {
	var nitems int /* items in the first dimension */

	if base.Shape != nil {
		nitems = base.Shape[0]
	} else {
		nitems = base.Len
	}

	if index < 0 {
		index += nitems
	}
	if index < 0 || index >= nitems ||
		// orochi: see the top of the file.
		(base.Shape == nil && base.Itemsize > 1 && index >= base.Len/base.Itemsize) {
		PyErr_SetString(ts, PyExc_IndexError, "index out of bounds")
		return nil
	}

	ptr := bufStart(base)

	// orochi: an array without items keeps its start.
	if testbuffer_zero_in_shape(base) {
		return ptr
	}

	if base.Strides == nil {
		ptr = unsafe.Add(ptr, base.Itemsize*index)
	} else {
		ptr = unsafe.Add(ptr, base.Strides[0]*index)
	}

	ptr = ADJUST_PTR(ptr, base.Suboffsets, 0)

	return ptr
}

// testbuffer_reach returns the number of bytes from the start of base, an
// array with items, to the end of its last item in memory: base.Buf goes at
// least so far.
func testbuffer_reach(base *Py_buffer) int {
	n := base.Itemsize
	strides := base.Strides
	if strides == nil {
		return base.Len
	}
	for i := 0; i < base.Ndim; i++ {
		if strides[i] > 0 {
			n += (base.Shape[i] - 1) * strides[i]
		}
	}
	return n
}

func testbuffer_ndarray_item(ts *ThreadState, op Value, index int) Value {
	self := testbuffer_NDArrayObject_CAST(op)
	ndbuf := self.head
	base := &ndbuf.base

	if base.Ndim == 0 {
		PyErr_SetString(ts, PyExc_TypeError, "invalid indexing of scalar")
		return NULL
	}

	ptr := testbuffer_ptr_from_index(ts, base, index)
	if ptr == nil {
		return NULL
	}

	if base.Ndim == 1 {
		return testbuffer_unpack_single(ts, ptr, base.Format, base.Itemsize)
	}

	ndv := testbuffer_ndarray_new(ts, &testbuffer_NDArray_Type, nil, nil)
	nd := testbuffer_NDArrayObject_CAST(ndv)

	if testbuffer_ndarray_init_staticbuf(ts, op, nd, PyBUF_FULL_RO) < 0 {
		return NULL
	}

	subview := &nd.staticbuf.base

	empty := testbuffer_zero_in_shape(subview)
	subview.Len /= subview.Shape[0]

	subview.Ndim--
	subview.Shape = subview.Shape[1:]
	if subview.Strides != nil {
		subview.Strides = subview.Strides[1:]
	}
	if subview.Suboffsets != nil {
		subview.Suboffsets = subview.Suboffsets[1:]
	}
	if !empty {
		subview.Buf = memSlice(ptr, testbuffer_reach(subview))
	}

	testbuffer_init_flags(&nd.staticbuf)

	return ndv
}

/*
  For each dimension, we get valid (start, stop, step, slicelength) quadruples
  from PySlice_GetIndicesEx().

  Slicing NumPy arrays
  ====================

    A pointer to an element in a NumPy array is defined by:

      ptr = (char *)buf + indices[0] * strides[0] +
                          ... +
                          indices[ndim-1] * strides[ndim-1]

    Adjust buf:
    -----------
      Adding start[n] for each dimension effectively adds the constant:

        c = start[0] * strides[0] + ... + start[ndim-1] * strides[ndim-1]

      Therefore init_slice() adds all start[n] directly to buf.

    Adjust shape:
    -------------
      Obviously shape[n] = slicelength[n]

    Adjust strides:
    ---------------
      In the original array, the next element in a dimension is reached
      by adding strides[n] to the pointer. In the sliced array, elements
      may be skipped, so the next element is reached by adding:

        strides[n] * step[n]

  Slicing PIL arrays
  ==================

    Layout:
    -------
      In the first (zeroth) dimension, PIL arrays have an array of pointers
      to sub-arrays of ndim-1. Striding in the first dimension is done by
      getting the index of the nth pointer, dereference it and then add a
      suboffset to it. The arrays pointed to can best be seen a regular
      NumPy arrays.

    Adjust buf:
    -----------
      In the original array, buf points to a location (usually the start)
      in the array of pointers. For the sliced array, start[0] can be
      added to buf in the same manner as for NumPy arrays.

    Adjust suboffsets:
    ------------------
      Due to the dereferencing step in the addressing scheme, it is not
      possible to adjust buf for higher dimensions. Recall that the
      sub-arrays pointed to are regular NumPy arrays, so for each of
      those arrays adding start[n] effectively adds the constant:

        c = start[1] * strides[1] + ... + start[ndim-1] * strides[ndim-1]

      This constant is added to suboffsets[0]. suboffsets[0] in turn is
      added to each pointer right after dereferencing.

    Adjust shape and strides:
    -------------------------
      Shape and strides are not influenced by the dereferencing step, so
      they are adjusted in the same manner as for NumPy arrays.

  Multiple levels of suboffsets
  =============================

      For a construct like an array of pointers to array of pointers to
      sub-arrays of ndim-2:

        suboffsets[0] = start[1] * strides[1]
        suboffsets[1] = start[2] * strides[2] + ...
*/

func testbuffer_init_slice(ts *ThreadState, base *Py_buffer, key Value, dim int) int {
	var start, stop, step int

	if PySlice_Unpack(ts, key, &start, &stop, &step) < 0 {
		return -1
	}
	slicelength := PySlice_AdjustIndices(base.Shape[dim], &start, &stop, step)

	// orochi: C jumps to the label adjust_buf in the first branch.
	n := -1
	if base.Suboffsets != nil && dim != 0 {
		n = dim - 1
		for n >= 0 && base.Suboffsets[n] < 0 {
			n--
		}
	}
	if n < 0 { /* all suboffsets are negative */
		// orochi: only for a slice with items (see the top of the file).
		if slicelength > 0 && !testbuffer_zero_in_shape(base) {
			base.Buf = bufAdd(base.Buf, base.Strides[dim]*start)
		}
	} else {
		base.Suboffsets[n] = base.Suboffsets[n] + base.Strides[dim]*start
	}
	base.Shape[dim] = slicelength
	base.Strides[dim] = base.Strides[dim] * step

	return 0
}

func testbuffer_copy_structure(base *Py_buffer) {
	shape := make([]int, base.Ndim)
	strides := make([]int, base.Ndim)

	var suboffsets []int
	if base.Suboffsets != nil {
		suboffsets = make([]int, base.Ndim)
	}

	for i := 0; i < base.Ndim; i++ {
		shape[i] = base.Shape[i]
		strides[i] = base.Strides[i]
		if suboffsets != nil {
			suboffsets[i] = base.Suboffsets[i]
		}
	}

	base.Shape = shape
	base.Strides = strides
	base.Suboffsets = suboffsets
}

func testbuffer_ndarray_subscript(ts *ThreadState, op, key Value) Value {
	self := testbuffer_NDArrayObject_CAST(op)
	base := &self.head.base

	if base.Ndim == 0 {
		if PyTuple_Check(key) && PyTuple_GET_SIZE(asTuple(key)) == 0 {
			return testbuffer_unpack_single(ts, bufStart(base), base.Format, base.Itemsize)
		} else if Is(key, Py_Ellipsis) {
			return op
		} else {
			PyErr_SetString(ts, PyExc_TypeError, "invalid indexing of scalar")
			return NULL
		}
	}
	if PyIndex_Check(key) {
		index := PyLong_AsSsize_t(ts, key)
		if index == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		return testbuffer_ndarray_item(ts, op, index)
	}

	ndv := testbuffer_ndarray_new(ts, &testbuffer_NDArray_Type, nil, nil)
	nd := testbuffer_NDArrayObject_CAST(ndv)

	/* new ndarray is a consumer */
	if testbuffer_ndarray_init_staticbuf(ts, op, nd, PyBUF_FULL_RO) < 0 {
		return NULL
	}

	/* copy shape, strides and suboffsets */
	ndbuf := nd.head
	base = &ndbuf.base
	testbuffer_copy_structure(base)
	ndbuf.flags |= ND_OWN_ARRAYS

	type_error := func() Value {
		PyErr_Format(ts, PyExc_TypeError,
			"cannot index memory using \"%T\"", key)
		testbuffer_ndarray_dealloc(ts, nd)
		return NULL
	}

	if PySlice_Check(key) {
		/* one-dimensional slice */
		if testbuffer_init_slice(ts, base, key, 0) < 0 {
			testbuffer_ndarray_dealloc(ts, nd)
			return NULL
		}
	} else if PyTuple_Check(key) {
		/* multi-dimensional slice */
		tuple := asTuple(key)

		n := PyTuple_GET_SIZE(tuple)
		for i := 0; i < n; i++ {
			key = PyTuple_GET_ITEM(tuple, i)
			if !PySlice_Check(key) ||
				// orochi: see the top of the file.
				i >= base.Ndim {
				return type_error()
			}
			if testbuffer_init_slice(ts, base, key, i) < 0 {
				testbuffer_ndarray_dealloc(ts, nd)
				return NULL
			}
		}
	} else {
		return type_error()
	}

	testbuffer_init_len(base)
	testbuffer_init_flags(ndbuf)

	return ndv
}

func testbuffer_ndarray_ass_subscript(ts *ThreadState, op, key, value Value) int {
	self := testbuffer_NDArrayObject_CAST(op)
	dest := &self.head.base
	var src Py_buffer
	ret := -1

	if dest.Readonly != 0 {
		PyErr_SetString(ts, PyExc_TypeError, "ndarray is not writable")
		return -1
	}
	if value.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError, "ndarray data cannot be deleted")
		return -1
	}
	if dest.Ndim == 0 {
		if Is(key, Py_Ellipsis) ||
			(PyTuple_Check(key) && PyTuple_GET_SIZE(asTuple(key)) == 0) {
			ptr := bufStart(dest)
			return testbuffer_pack_single(ts, ptr, value, dest.Format, dest.Itemsize)
		} else {
			PyErr_SetString(ts, PyExc_TypeError, "invalid indexing of scalar")
			return -1
		}
	}
	if dest.Ndim == 1 && PyIndex_Check(key) {
		/* rvalue must be a single item */
		index := PyLong_AsSsize_t(ts, key)
		if index == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}
		ptr := testbuffer_ptr_from_index(ts, dest, index)
		if ptr == nil {
			return -1
		}
		return testbuffer_pack_single(ts, ptr, value, dest.Format, dest.Itemsize)
	}

	/* rvalue must be an exporter */
	if PyObject_GetBuffer(ts, value, &src, PyBUF_FULL_RO) == -1 {
		return -1
	}

	ndv := testbuffer_ndarray_subscript(ts, op, key)
	if !ndv.IsNULL() {
		nd := testbuffer_NDArrayObject_CAST(ndv)
		dest = &nd.head.base
		ret = testbuffer_copy_buffer(ts, dest, &src)
		testbuffer_ndarray_dealloc(ts, nd)
	}

	PyBuffer_Release(ts, &src)
	return ret
}

func testbuffer_slice_indices(ts *ThreadState, self Value, args *TupleObject) Value {
	var key Value
	var s [4]int /* start, stop, step, slicelength */
	var len_ int

	if !PyArg_ParseTuple(ts, args, "On", &key, &len_) {
		return NULL
	}
	if !PySlice_Check(key) {
		PyErr_SetString(ts, PyExc_TypeError,
			"first argument must be a slice object")
		return NULL
	}
	if PySlice_Unpack(ts, key, &s[0], &s[1], &s[2]) < 0 {
		return NULL
	}
	s[3] = PySlice_AdjustIndices(len_, &s[0], &s[1], s[2])

	ret := PyTuple_New(4)

	for i := 0; i < 4; i++ {
		PyTuple_SET_ITEM(ret, i, PyLong_FromSsize_t(s[i]))
	}

	return ret.value()
}

/**************************************************************************/
/*                                 getters                                */
/**************************************************************************/

func testbuffer_ssize_array_as_tuple(array []int, len_ int) Value {
	if array == nil {
		return PyTuple_New(0).value()
	}

	tuple := PyTuple_New(len_)

	for i := 0; i < len_; i++ {
		PyTuple_SET_ITEM(tuple, i, PyLong_FromSsize_t(array[i]))
	}

	return tuple.value()
}

func testbuffer_ndarray_get_flags(ts *ThreadState, op Value, closure any) Value {
	self := testbuffer_NDArrayObject_CAST(op)
	return PyLong_FromLong(int64(self.head.flags))
}

func testbuffer_ndarray_get_offset(ts *ThreadState, op Value, closure any) Value {
	self := testbuffer_NDArrayObject_CAST(op)
	ndbuf := self.head
	return PyLong_FromSsize_t(ndbuf.offset)
}

func testbuffer_ndarray_get_obj(ts *ThreadState, op Value, closure any) Value {
	self := testbuffer_NDArrayObject_CAST(op)
	base := &self.head.base

	if base.Obj.IsNULL() {
		return Py_None
	}
	return base.Obj
}

func testbuffer_ndarray_get_nbytes(ts *ThreadState, op Value, closure any) Value {
	self := testbuffer_NDArrayObject_CAST(op)
	base := &self.head.base
	return PyLong_FromSsize_t(base.Len)
}

func testbuffer_ndarray_get_readonly(ts *ThreadState, op Value, closure any) Value {
	self := testbuffer_NDArrayObject_CAST(op)
	base := &self.head.base
	return PyBool_FromLong(base.Readonly != 0)
}

func testbuffer_ndarray_get_itemsize(ts *ThreadState, op Value, closure any) Value {
	self := testbuffer_NDArrayObject_CAST(op)
	base := &self.head.base
	return PyLong_FromSsize_t(base.Itemsize)
}

func testbuffer_ndarray_get_format(ts *ThreadState, op Value, closure any) Value {
	self := testbuffer_NDArrayObject_CAST(op)
	base := &self.head.base
	return PyUnicode_FromString(base.Format)
}

func testbuffer_ndarray_get_ndim(ts *ThreadState, op Value, closure any) Value {
	self := testbuffer_NDArrayObject_CAST(op)
	base := &self.head.base
	return PyLong_FromSsize_t(base.Ndim)
}

func testbuffer_ndarray_get_shape(ts *ThreadState, op Value, closure any) Value {
	self := testbuffer_NDArrayObject_CAST(op)
	base := &self.head.base
	return testbuffer_ssize_array_as_tuple(base.Shape, base.Ndim)
}

func testbuffer_ndarray_get_strides(ts *ThreadState, op Value, closure any) Value {
	self := testbuffer_NDArrayObject_CAST(op)
	base := &self.head.base
	return testbuffer_ssize_array_as_tuple(base.Strides, base.Ndim)
}

func testbuffer_ndarray_get_suboffsets(ts *ThreadState, op Value, closure any) Value {
	self := testbuffer_NDArrayObject_CAST(op)
	base := &self.head.base
	return testbuffer_ssize_array_as_tuple(base.Suboffsets, base.Ndim)
}

func testbuffer_ndarray_c_contig(ts *ThreadState, self Value, dummy any) Value {
	nd := testbuffer_NDArrayObject_CAST(self)
	ret := PyBuffer_IsContiguous(&nd.head.base, 'C')

	if ret != ND_C_CONTIGUOUS(nd.head.flags) {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"results from PyBuffer_IsContiguous() and flags differ")
		return NULL
	}
	return PyBool_FromLong(ret)
}

func testbuffer_ndarray_fortran_contig(ts *ThreadState, self Value, dummy any) Value {
	nd := testbuffer_NDArrayObject_CAST(self)
	ret := PyBuffer_IsContiguous(&nd.head.base, 'F')

	if ret != ND_FORTRAN_CONTIGUOUS(nd.head.flags) {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"results from PyBuffer_IsContiguous() and flags differ")
		return NULL
	}
	return PyBool_FromLong(ret)
}

func testbuffer_ndarray_contig(ts *ThreadState, self Value, dummy any) Value {
	nd := testbuffer_NDArrayObject_CAST(self)
	ret := PyBuffer_IsContiguous(&nd.head.base, 'A')

	if ret != ND_ANY_CONTIGUOUS(nd.head.flags) {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"results from PyBuffer_IsContiguous() and flags differ")
		return NULL
	}
	return PyBool_FromLong(ret)
}

var testbuffer_ndarray_getset = []PyGetSetDef{
	/* ndbuf */
	{Name: "flags", Get: testbuffer_ndarray_get_flags},
	{Name: "offset", Get: testbuffer_ndarray_get_offset},
	/* ndbuf.base */
	{Name: "obj", Get: testbuffer_ndarray_get_obj},
	{Name: "nbytes", Get: testbuffer_ndarray_get_nbytes},
	{Name: "readonly", Get: testbuffer_ndarray_get_readonly},
	{Name: "itemsize", Get: testbuffer_ndarray_get_itemsize},
	{Name: "format", Get: testbuffer_ndarray_get_format},
	{Name: "ndim", Get: testbuffer_ndarray_get_ndim},
	{Name: "shape", Get: testbuffer_ndarray_get_shape},
	{Name: "strides", Get: testbuffer_ndarray_get_strides},
	{Name: "suboffsets", Get: testbuffer_ndarray_get_suboffsets},
	{Name: "c_contiguous", Get: testbuffer_ndarray_c_contig},
	{Name: "f_contiguous", Get: testbuffer_ndarray_fortran_contig},
	{Name: "contiguous", Get: testbuffer_ndarray_contig},
}

func testbuffer_ndarray_tolist(ts *ThreadState, self Value) Value {
	return testbuffer_ndarray_as_list(ts, testbuffer_NDArrayObject_CAST(self))
}

func testbuffer_ndarray_tobytes(ts *ThreadState, self Value) Value {
	ndbuf := testbuffer_NDArrayObject_CAST(self).head
	src := &ndbuf.base

	if allocTooLarge(src.Len) {
		return PyErr_NoMemory(ts)
	}
	if ND_C_CONTIGUOUS(ndbuf.flags) {
		return PyBytes_FromStringAndSize(string(memSlice(bufStart(src), src.Len)))
	}

	mem := make([]byte, src.Len)

	dest := *src
	dest.Buf = mem
	dest.Suboffsets = nil
	dest.Strides = testbuffer_strides_from_shape(ndbuf, 0)
	if testbuffer_copy_buffer(ts, &dest, src) < 0 {
		return NULL
	}

	return PyBytes_FromStringAndSize(string(mem))
}

/* add redundant (negative) suboffsets for testing */
func testbuffer_ndarray_add_suboffsets(ts *ThreadState, self Value) Value {
	nd := testbuffer_NDArrayObject_CAST(self)
	base := &nd.head.base

	if base.Suboffsets != nil {
		PyErr_SetString(ts, PyExc_TypeError,
			"cannot add suboffsets to PIL-style array")
		return NULL
	}
	if base.Strides == nil {
		PyErr_SetString(ts, PyExc_TypeError,
			"cannot add suboffsets to array without strides")
		return NULL
	}

	base.Suboffsets = make([]int, base.Ndim)

	for i := 0; i < base.Ndim; i++ {
		base.Suboffsets[i] = -1
	}

	nd.head.flags &^= (ND_C | ND_FORTRAN)

	return Py_None
}

/* Test PyMemoryView_FromBuffer(): return a memoryview from a static buffer.
   Obviously this is fragile and only one such view may be active at any
   time. Never use anything like this in real code! */

// orochi: it is not fragile here: see the top of the file.
func testbuffer_ndarray_memoryview_from_buffer(ts *ThreadState, self Value) Value {
	nd := testbuffer_NDArrayObject_CAST(self)
	view := &nd.head.base
	var ndbuf *testbuffer_ndbuf

	if !ND_IS_CONSUMER(nd) {
		ndbuf = nd.head /* self is ndarray/original exporter */
	} else if !view.Obj.IsNULL() && testbuffer_NDArray_Check(view.Obj) &&
		!ND_IS_CONSUMER(testbuffer_NDArrayObject_CAST(view.Obj)) {
		/* self is ndarray and consumer from ndarray/original exporter */
		ndbuf = view.Internal.(*testbuffer_ndbuf)
	} else {
		PyErr_SetString(ts, PyExc_TypeError,
			"memoryview_from_buffer(): ndarray must be original exporter or "+
				"consumer from ndarray/original exporter")
		return NULL
	}

	info := *view
	/* copy the complete raw data */
	buf := uintptr(bufStart(view))
	if n := uintptr(len(ndbuf.ptrs)) * unsafe.Sizeof(unsafe.Pointer(nil)); n > 0 &&
		buf-uintptr(unsafe.Pointer(&ndbuf.ptrs[0])) < n {
		// orochi: buf points at one of the pointers, which go on
		// pointing into the data of the ndarray, as C's copies do.
		ptrs := append([]unsafe.Pointer(nil), ndbuf.ptrs...)
		info.Buf = memSlice(unsafe.Pointer(&ptrs[0]), int(n))[buf-uintptr(unsafe.Pointer(&ndbuf.ptrs[0])):]
	} else {
		if allocTooLarge(len(ndbuf.data)) {
			return PyErr_NoMemory(ts)
		}
		infobuf := bytes.Clone(ndbuf.data)
		info.Buf = infobuf[buf-uintptr(unsafe.Pointer(&ndbuf.data[0])):]
	}

	if view.Format != "" {
		if len(view.Format) > ND_MAX_NDIM {
			PyErr_Format(ts, PyExc_TypeError,
				"memoryview_from_buffer: format is limited to %d characters",
				ND_MAX_NDIM)
			return NULL
		}
	}
	if view.Ndim > ND_MAX_NDIM {
		PyErr_Format(ts, PyExc_TypeError,
			"memoryview_from_buffer: ndim is limited to %d", ND_MAX_NDIM)
		return NULL
	}
	if view.Shape != nil {
		info.Shape = append([]int{}, view.Shape[:view.Ndim]...)
	}
	if view.Strides != nil {
		info.Strides = append([]int{}, view.Strides[:view.Ndim]...)
	}
	if view.Suboffsets != nil {
		info.Suboffsets = append([]int{}, view.Suboffsets[:view.Ndim]...)
	}

	return PyMemoryView_FromBuffer(ts, &info)
}

/*
Get a single item from bufobj at the location specified by seq.

	seq is a list or tuple of indices. The purpose of this function
	is to check other functions against PyBuffer_GetPointer().
*/
func testbuffer_get_pointer(ts *ThreadState, self Value, args *TupleObject) Value {
	var bufobj, seq Value
	var view Py_buffer
	var indices [ND_MAX_NDIM]int

	if !PyArg_ParseTuple(ts, args, "OO", &bufobj, &seq) {
		return NULL
	}

	if CHECK_LIST_OR_TUPLE(ts, seq, "seq") {
		return NULL
	}
	if PyObject_GetBuffer(ts, bufobj, &view, PyBUF_FULL_RO) < 0 {
		return NULL
	}
	defer PyBuffer_Release(ts, &view)

	if view.Ndim > ND_MAX_NDIM {
		PyErr_Format(ts, PyExc_ValueError,
			"get_pointer(): ndim > %d", ND_MAX_NDIM)
		return NULL
	}
	items := PySequence_Fast_ITEMS(seq)
	if len(items) != view.Ndim {
		PyErr_SetString(ts, PyExc_ValueError,
			"get_pointer(): len(indices) != ndim")
		return NULL
	}

	for i := 0; i < view.Ndim; i++ {
		indices[i] = PyLong_AsSsize_t(ts, items[i])
		if PyErr_Occurred(ts) != nil {
			return NULL
		}
		if indices[i] < 0 || indices[i] >= view.Shape[i] {
			PyErr_Format(ts, PyExc_ValueError,
				"get_pointer(): invalid index %zd at position %zd",
				indices[i], i)
			return NULL
		}
	}

	ptr := PyBuffer_GetPointer(&view, indices[:view.Ndim])
	return testbuffer_unpack_single(ts, ptr, view.Format, view.Itemsize)
}

func testbuffer_get_sizeof_void_p(ts *ThreadState, self Value) Value {
	return PyLong_FromSsize_t(int(unsafe.Sizeof(unsafe.Pointer(nil))))
}

const testbuffer_CHAR_MAX = 127

func testbuffer_get_ascii_order(ts *ThreadState, order Value) byte {
	if !PyUnicode_Check(order) {
		PyErr_SetString(ts, PyExc_TypeError,
			"order must be a string")
		return testbuffer_CHAR_MAX
	}

	ascii_order := PyUnicode_AsASCIIString(ts, order)
	if ascii_order.IsNULL() {
		return testbuffer_CHAR_MAX
	}

	ord := cstrAt(PyBytes_AS_STRING(ascii_order), 0)

	if ord != 'C' && ord != 'F' && ord != 'A' {
		PyErr_SetString(ts, PyExc_ValueError,
			"invalid order, must be C, F or A")
		return testbuffer_CHAR_MAX
	}

	return ord
}

/* Get a contiguous memoryview. */
func testbuffer_get_contiguous(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj, buffertype, order Value

	if !PyArg_ParseTuple(ts, args, "OOO", &obj, &buffertype, &order) {
		return NULL
	}

	if !PyLong_Check(buffertype) {
		PyErr_SetString(ts, PyExc_TypeError,
			"buffertype must be PyBUF_READ or PyBUF_WRITE")
		return NULL
	}

	type_ := PyLong_AsLong(ts, buffertype)
	if type_ == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if type_ != PyBUF_READ && type_ != PyBUF_WRITE {
		PyErr_SetString(ts, PyExc_ValueError,
			"invalid buffer type")
		return NULL
	}

	ord := testbuffer_get_ascii_order(ts, order)
	if ord == testbuffer_CHAR_MAX {
		return NULL
	}

	return PyMemoryView_GetContiguous(ts, obj, int(type_), ord)
}

/* PyBuffer_ToContiguous() */
func testbuffer_py_buffer_to_contiguous(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj, order Value
	var flags int
	var view Py_buffer

	if !PyArg_ParseTuple(ts, args, "OOi", &obj, &order, &flags) {
		return NULL
	}

	if PyObject_GetBuffer(ts, obj, &view, flags) < 0 {
		return NULL
	}
	defer PyBuffer_Release(ts, &view)

	ord := testbuffer_get_ascii_order(ts, order)
	if ord == testbuffer_CHAR_MAX {
		return NULL
	}

	if allocTooLarge(view.Len) {
		return PyErr_NoMemory(ts)
	}
	buf := make([]byte, view.Len)

	if PyBuffer_ToContiguous(ts, buf, &view, view.Len, ord) < 0 {
		return NULL
	}

	return PyBytes_FromStringAndSize(string(buf))
}

func testbuffer_fmtcmp(fmt1, fmt2 string) bool {
	return testbuffer_FIX_FORMAT(fmt1) == testbuffer_FIX_FORMAT(fmt2)
}

func testbuffer_arraycmp(a1, a2, shape []int, ndim int) bool {
	for i := 0; i < ndim; i++ {
		if shape != nil && shape[i] <= 1 {
			/* strides can differ if the dimension is less than 2 */
			continue
		}
		if a1[i] != a2[i] {
			return false
		}
	}

	return true
}

/* Compare two contiguous buffers for physical equality. */
func testbuffer_cmp_contig(ts *ThreadState, self Value, args *TupleObject) Value {
	var b1, b2 Value /* buffer objects */
	var v1, v2 Py_buffer

	if !PyArg_ParseTuple(ts, args, "OO", &b1, &b2) {
		return NULL
	}

	if PyObject_GetBuffer(ts, b1, &v1, PyBUF_FULL_RO) < 0 {
		PyErr_SetString(ts, PyExc_TypeError,
			"cmp_contig: first argument does not implement the buffer "+
				"protocol")
		return NULL
	}
	if PyObject_GetBuffer(ts, b2, &v2, PyBUF_FULL_RO) < 0 {
		PyErr_SetString(ts, PyExc_TypeError,
			"cmp_contig: second argument does not implement the buffer "+
				"protocol")
		PyBuffer_Release(ts, &v1)
		return NULL
	}

	equal := testbuffer_cmp_contig_views(&v1, &v2)

	PyBuffer_Release(ts, &v1)
	PyBuffer_Release(ts, &v2)

	return PyBool_FromLong(equal)
}

// testbuffer_cmp_contig_views is the part of cmp_contig that C leaves with
// goto result.
func testbuffer_cmp_contig_views(v1, v2 *Py_buffer) bool {
	if !(PyBuffer_IsContiguous(v1, 'C') && PyBuffer_IsContiguous(v2, 'C')) &&
		!(PyBuffer_IsContiguous(v1, 'F') && PyBuffer_IsContiguous(v2, 'F')) {
		return false
	}

	/* readonly may differ if created from non-contiguous */
	if v1.Len != v2.Len ||
		v1.Itemsize != v2.Itemsize ||
		v1.Ndim != v2.Ndim ||
		!testbuffer_fmtcmp(v1.Format, v2.Format) ||
		(v1.Shape != nil) != (v2.Shape != nil) ||
		(v1.Strides != nil) != (v2.Strides != nil) ||
		(v1.Suboffsets != nil) != (v2.Suboffsets != nil) {
		return false
	}

	if (v1.Shape != nil && !testbuffer_arraycmp(v1.Shape, v2.Shape, nil, v1.Ndim)) ||
		(v1.Strides != nil && !testbuffer_arraycmp(v1.Strides, v2.Strides, v1.Shape, v1.Ndim)) ||
		(v1.Suboffsets != nil && !testbuffer_arraycmp(v1.Suboffsets, v2.Suboffsets, nil,
			v1.Ndim)) {
		return false
	}

	return bytes.Equal(memSlice(bufStart(v1), v1.Len), memSlice(bufStart(v2), v2.Len))
}

func testbuffer_is_contiguous(ts *ThreadState, self Value, args *TupleObject) Value {
	var obj, order Value
	var view Py_buffer
	var ret bool

	if !PyArg_ParseTuple(ts, args, "OO", &obj, &order) {
		return NULL
	}

	ord := testbuffer_get_ascii_order(ts, order)
	if ord == testbuffer_CHAR_MAX {
		return NULL
	}

	if testbuffer_NDArray_Check(obj) {
		/* Skip the buffer protocol to check simple etc. buffers directly. */
		base := &testbuffer_NDArrayObject_CAST(obj).head.base
		ret = PyBuffer_IsContiguous(base, ord)
	} else {
		if PyObject_GetBuffer(ts, obj, &view, PyBUF_FULL_RO) < 0 {
			PyErr_SetString(ts, PyExc_TypeError,
				"is_contiguous: object does not implement the buffer "+
					"protocol")
			return NULL
		}
		ret = PyBuffer_IsContiguous(&view, ord)
		PyBuffer_Release(ts, &view)
	}

	return PyBool_FromLong(ret)
}

func testbuffer_ndarray_hash(ts *ThreadState, self Value) Py_hash_t {
	nd := testbuffer_NDArrayObject_CAST(self)
	view := &nd.head.base

	if view.Readonly == 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"cannot hash writable ndarray object")
		return -1
	}
	if !view.Obj.IsNULL() && PyObject_Hash(ts, view.Obj) == -1 {
		return -1
	}

	bytes := testbuffer_ndarray_tobytes(ts, self)
	if bytes.IsNULL() {
		return -1
	}

	return PyObject_Hash(ts, bytes)
}

var testbuffer_ndarray_methods = []PyMethodDef{
	{MlName: "tolist", MlMeth: methNoargs(testbuffer_ndarray_tolist), MlFlags: METH_NOARGS},
	{MlName: "tobytes", MlMeth: methNoargs(testbuffer_ndarray_tobytes), MlFlags: METH_NOARGS},
	{MlName: "push", MlMeth: methVarargsKw(testbuffer_ndarray_push), MlFlags: METH_VARARGS | METH_KEYWORDS},
	{MlName: "pop", MlMeth: methNoargs(testbuffer_ndarray_pop), MlFlags: METH_NOARGS},
	{MlName: "add_suboffsets", MlMeth: methNoargs(testbuffer_ndarray_add_suboffsets), MlFlags: METH_NOARGS},
	{MlName: "memoryview_from_buffer", MlMeth: methNoargs(testbuffer_ndarray_memoryview_from_buffer), MlFlags: METH_NOARGS},
}

/**************************************************************************/
/*                          StaticArray Object                            */
/**************************************************************************/

var testbuffer_StaticArray_Type TypeObject

type testbuffer_StaticArrayObject struct {
	Object
	legacy_mode bool /* if true, use the view.obj==NULL hack */
}

var testbuffer_static_buffer = Py_buffer{
	Buf:      []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11},
	Len:      12,
	Itemsize: 1,
	Readonly: 1,
	Ndim:     1,
	Format:   "B",
	Shape:    []int{12},
	Strides:  []int{1},
}

func testbuffer_staticarray_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	return valueOf(&testbuffer_StaticArrayObject{Object: Object{ObType: &testbuffer_StaticArray_Type}})
}

var testbuffer_staticarray_init_kwlist = []string{
	"legacy_mode",
}

func testbuffer_staticarray_init(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) int {
	a := cast[testbuffer_StaticArrayObject](self.O)
	legacy_mode := Py_False

	if !PyArg_ParseTupleAndKeywords(ts, args, kwds, "|O", testbuffer_staticarray_init_kwlist, &legacy_mode) {
		return -1
	}

	a.legacy_mode = !Is(legacy_mode, Py_False)
	return 0
}

/*
Return a buffer for a PyBUF_FULL_RO request. Flags are not checked,

	which makes this object a non-compliant exporter!
*/
func testbuffer_staticarray_getbuf(ts *ThreadState, op Value, view *Py_buffer, flags int) int {
	self := cast[testbuffer_StaticArrayObject](op.O)
	*view = testbuffer_static_buffer

	if self.legacy_mode {
		view.Obj = NULL /* Don't use this in new code. */
	} else {
		view.Obj = op
	}

	return 0
}

var testbuffer_functions = []PyMethodDef{
	{MlName: "slice_indices", MlMeth: methVarargs(testbuffer_slice_indices), MlFlags: METH_VARARGS},
	{MlName: "get_pointer", MlMeth: methVarargs(testbuffer_get_pointer), MlFlags: METH_VARARGS},
	{MlName: "get_sizeof_void_p", MlMeth: methNoargs(testbuffer_get_sizeof_void_p), MlFlags: METH_NOARGS},
	{MlName: "get_contiguous", MlMeth: methVarargs(testbuffer_get_contiguous), MlFlags: METH_VARARGS},
	{MlName: "py_buffer_to_contiguous", MlMeth: methVarargs(testbuffer_py_buffer_to_contiguous), MlFlags: METH_VARARGS},
	{MlName: "is_contiguous", MlMeth: methVarargs(testbuffer_is_contiguous), MlFlags: METH_VARARGS},
	{MlName: "cmp_contig", MlMeth: methVarargs(testbuffer_cmp_contig), MlFlags: METH_VARARGS},
}

var _testbuffermodule = PyModuleDef{
	MName:    "_testbuffer",
	MSize:    -1,
	MMethods: testbuffer_functions,
}

func _testbuffer_exec(ts *ThreadState, mod Value) int {
	if PyModule_AddType(ts, mod, &testbuffer_NDArray_Type) < 0 {
		return -1
	}

	if PyModule_AddType(ts, mod, &testbuffer_StaticArray_Type) < 0 {
		return -1
	}

	testbuffer_structmodule = PyImport_ImportModule(ts, "struct")
	if testbuffer_structmodule.IsNULL() {
		return -1
	}

	testbuffer_Struct = PyObject_GetAttrString(ts, testbuffer_structmodule, "Struct")
	if testbuffer_Struct.IsNULL() {
		return -1
	}
	testbuffer_calcsize = PyObject_GetAttrString(ts, testbuffer_structmodule, "calcsize")
	if testbuffer_calcsize.IsNULL() {
		return -1
	}

	testbuffer_simple_format = PyUnicode_FromString(testbuffer_simple_fmt)

	for _, c := range []struct {
		name  string
		value int64
	}{
		{"ND_MAX_NDIM", ND_MAX_NDIM},
		{"ND_VAREXPORT", ND_VAREXPORT},
		{"ND_WRITABLE", ND_WRITABLE},
		{"ND_FORTRAN", ND_FORTRAN},
		{"ND_SCALAR", ND_SCALAR},
		{"ND_PIL", ND_PIL},
		{"ND_GETBUF_FAIL", ND_GETBUF_FAIL},
		{"ND_GETBUF_UNDEFINED", ND_GETBUF_UNDEFINED},
		{"ND_REDIRECT", ND_REDIRECT},

		{"PyBUF_SIMPLE", PyBUF_SIMPLE},
		{"PyBUF_WRITABLE", PyBUF_WRITABLE},
		{"PyBUF_FORMAT", PyBUF_FORMAT},
		{"PyBUF_ND", PyBUF_ND},
		{"PyBUF_STRIDES", PyBUF_STRIDES},
		{"PyBUF_INDIRECT", PyBUF_INDIRECT},
		{"PyBUF_C_CONTIGUOUS", PyBUF_C_CONTIGUOUS},
		{"PyBUF_F_CONTIGUOUS", PyBUF_F_CONTIGUOUS},
		{"PyBUF_ANY_CONTIGUOUS", PyBUF_ANY_CONTIGUOUS},
		{"PyBUF_FULL", PyBUF_FULL},
		{"PyBUF_FULL_RO", PyBUF_FULL_RO},
		{"PyBUF_RECORDS", PyBUF_RECORDS},
		{"PyBUF_RECORDS_RO", PyBUF_RECORDS_RO},
		{"PyBUF_STRIDED", PyBUF_STRIDED},
		{"PyBUF_STRIDED_RO", PyBUF_STRIDED_RO},
		{"PyBUF_CONTIG", PyBUF_CONTIG},
		{"PyBUF_CONTIG_RO", PyBUF_CONTIG_RO},

		{"PyBUF_READ", PyBUF_READ},
		{"PyBUF_WRITE", PyBUF_WRITE},
	} {
		if PyModule_AddIntConstant(ts, mod, c.name, c.value) < 0 {
			return -1
		}
	}

	return 0
}

func PyInit__testbuffer(ts *ThreadState) Value {
	mod := PyModule_Create(ts, &_testbuffermodule)
	if mod.IsNULL() {
		return NULL
	}
	if _testbuffer_exec(ts, mod) < 0 {
		return NULL
	}
	return mod
}

var testbuffer_NDArray_slots = TypeSlots{
	PySequenceMethods: PySequenceMethods{SqItem: testbuffer_ndarray_item},
	PyMappingMethods: PyMappingMethods{
		MpSubscript:    testbuffer_ndarray_subscript,
		MpAssSubscript: testbuffer_ndarray_ass_subscript,
	},
	PyBufferProcs: PyBufferProcs{
		BfGetbuffer:     testbuffer_ndarray_getbuf,
		BfReleasebuffer: testbuffer_ndarray_releasebuf,
	},
}

var testbuffer_StaticArray_slots = TypeSlots{
	PyBufferProcs: PyBufferProcs{BfGetbuffer: testbuffer_staticarray_getbuf},
}

func init() {
	testbuffer_NDArray_Type = TypeObject{
		TpName:      "ndarray", /* Name of this type */
		TpBasicsize: 168,       /* Basic object size: sizeof(NDArrayObject) */
		TypeSlots:   &testbuffer_NDArray_slots,
		TpHash:      testbuffer_ndarray_hash,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT,
		TpMethods:   testbuffer_ndarray_methods,
		TpGetset:    testbuffer_ndarray_getset,
		TpInit:      testbuffer_ndarray_init,
		TpNew:       testbuffer_ndarray_new,
		layout:      layoutOf[testbuffer_NDArrayObject](0),
	}
	testbuffer_StaticArray_Type = TypeObject{
		TpName:      "staticarray", /* Name of this type */
		TpBasicsize: 24,            /* Basic object size: sizeof(StaticArrayObject) */
		TypeSlots:   &testbuffer_StaticArray_slots,
		TpFlags:     Py_TPFLAGS_DEFAULT,
		TpInit:      testbuffer_staticarray_init,
		TpNew:       testbuffer_staticarray_new,
		layout:      layoutOf[testbuffer_StaticArrayObject](0),
	}
	registerStaticType(&testbuffer_NDArray_Type)
	registerStaticType(&testbuffer_StaticArray_Type)
	testcapiLibrary("_testbuffer", map[string]any{
		"PyInit__testbuffer": PyInit__testbuffer,
	})
}
