// Translates Modules/arraymodule.c of CPython 3.15.3 with
// Modules/clinic/arraymodule.c.h (where arraymodule.c includes it): the
// built-in module array (the array type with every type code, its buffer
// protocol, its iterator, _array_reconstructor, ArrayType and typecodes),
// and the wchar_t functions of Objects/unicodeobject.c that the module
// calls (at the end of the file).
//
// orochi: how this differs from CPython:
//   - CPython makes array.array and array.arrayiterator per module with
//     PyType_FromModuleAndSpec (array_spec, arrayiter_spec), where they are
//     static types here (Arraytype and PyArrayIter_Type, their names before
//     CPython 3.10) with the specs' names, slots, flags, sizes and
//     docstrings, as iomodule.go does. They stand for those heap types (see
//     specSlots of TypeObject): Python code sees the __flags__ and the
//     __module__ of heap types. The member __weaklistoffset__ of
//     array_members, which PyType_FromSpec turns into tp_weaklistoffset, is
//     TpWeaklistoffset; the Py_tp_alloc slot (PyType_GenericAlloc), which
//     TypeObject does not have, is the tp_alloc that newarrayobject calls.
//     The deallocators and traverse functions (array_dealloc,
//     array_tp_traverse, arrayiter_dealloc, arrayiter_traverse) are dropped,
//     and so are array_traverse, array_clear and array_free, which release
//     the references of the module state.
//   - The module state (array_state) is the interpreter's, as in
//     zlibmodule.go: the static types are reachable without the module
//     (object.__subclasses__()), so array_get_state makes it the first
//     time it is needed, with the interned strings and the types that
//     array_modexec makes in C, and stands for PyType_GetModuleByDef and
//     PyType_GetModule (find_array_state_by_type,
//     get_array_state_by_class). array_modexec gives it to the module
//     object and resets array_reconstructor, as C does for the state of a
//     new module object. The Py_SET_TYPE of the iterator type in
//     array_modexec, which C does to the heap type that
//     PyType_FromModuleAndSpec made, is a no-op for a static type.
//   - The items: C's char *ob_item is a []byte over the memory of the
//     items (nil for NULL), whose length is the size of that memory:
//     allocated items, or one more for the copies of a str that array_new
//     takes over (PyUnicode_AsUCS4Copy, array_PyUnicode_AsWideCharString).
//     The memory is allocated as []uint64 (array_PyMem_Malloc), so that
//     every C type of the items is aligned, and array_items views it as a
//     []T of that type; memcpy and memmove are copy. An allocation past
//     allocTooLarge's bound fails with MemoryError, as C's malloc does
//     (Go would end the process); the memory that C leaves uninitialized
//     is zeroed. Py_SIZE and Py_SET_SIZE of an array are its field
//     ob_size.
//   - C types: Go has no type for C's long, which is 32 bits wide on
//     Windows (LLP64) and as wide as a pointer elsewhere (LP64):
//     array_SIZEOF_LONG says which, the items of 'l' and 'L' are int32 and
//     uint32 or int64 and uint64, and l_setitem and LL_setitem raise
//     PyLong_AsLong's and PyLong_AsUnsignedLong's OverflowError for a
//     value that does not fit a 32-bit long (longobject.go's functions and
//     getargs.go's 'l' unit take a long of 64 bits), as structmodule.go
//     does. wchar_t is 16 bits wide and unsigned on Windows, and 32 bits
//     wide elsewhere (array_SIZEOF_WCHAR_T), where it is signed but on
//     ARM's Linux, Android and FreeBSD, whose ABIs make it unsigned
//     (array_WCHAR_T_SIGNED, which only u_compareitems reads). The
//     preprocessor conditions on SIZEOF_WCHAR_T and Py_UNICODE_WIDE are
//     conditions on array_SIZEOF_WCHAR_T. A wchar_t string is the []byte
//     of its memory, read and written with array_wchar_get and
//     array_wchar_set.
//   - PyLong_FromVoidPtr is inlined into buffer_info; Py_BuildValue is
//     PyTuple_Pack, with the format in a comment; PyObject_CallMethod and
//     _PyObject_CallMethod, whose formats here give one argument, are
//     PyObject_CallMethodOneArg; _PyObject_SIZE(type) is
//     type->tp_basicsize; PyObject_GC_New is a Go allocation of the
//     iterator.
//   - The wchar_t functions of unicodeobject.c (find_maxchar_surrogates,
//     unicode_write_widechar, PyUnicode_FromWideChar,
//     unicode_get_widechar_size, unicode_copy_as_widechar,
//     PyUnicode_AsWideChar, PyUnicode_AsWideCharString) are translated at
//     the end of the file with the prefix array_, for the wchar_t strings
//     above;
//     HAVE_NON_UNICODE_WCHAR_T_REPRESENTATION (Solaris) is left out.
//     unicode_copy_as_widechar reads the NUL after the code units of a str
//     where C copies its terminator, which a Go string does not store.

package vm

import (
	"math"
	"runtime"
	"strings"
	"sync/atomic"
	"unsafe"
)

/*[clinic input]
module array
[clinic start generated code]*/
/*[clinic end generated code: output=da39a3ee5e6b4b0d input=7d1b8d7f5958fd83]*/

// arraydescr describes an item type.
//
// All possible arraydescr values are defined in the vector "descriptors"
// below.  That's defined later because the appropriate get and set
// functions aren't visible yet.
type arraydescr struct {
	typecode string // big enough to store "Zd"
	itemsize int
	getitem  func(ts *ThreadState, ap *arrayobject, i int) Value
	setitem  func(ts *ThreadState, ap *arrayobject, i int, v Value) int
	// compareitems compares the length items of the memory lhs and rhs.
	compareitems    func(lhs, rhs []byte, length int) int
	is_integer_type int
	is_signed       int
}

// arrayobject is an array.
type arrayobject struct {
	Object
	ob_size     int // PyObject_VAR_HEAD's ob_size
	ob_item     []byte
	allocated   int
	ob_descr    *arraydescr
	weakreflist *weakrefList /* List of weak references */
	ob_exports  int64        /* Number of exported buffers */
	// orochi: ob_exports is atomic, because the Go cleanup of a collected
	// memoryview gives its export back off the interpreter thread, and views
	// are the memoryviews that hold exports (memoryview_exports.go).
	views memoryview_exports
	// orochi: scanCounts is the scan-mode bookkeeping of the exports
	// (memoryview_exports.go).
	scanCounts memoryview_counters
}

// arrayiterobject is an iterator over an array.
type arrayiterobject struct {
	Object
	index   int
	ao      *arrayobject
	getitem func(ts *ThreadState, ap *arrayobject, i int) Value
}

// array_state is the state of the array module.
type array_state struct {
	ArrayType     *TypeObject
	ArrayIterType *TypeObject

	array_reconstructor Value

	str_read     Value
	str_write    Value
	str___dict__ Value
	str_iter     Value
}

// get_array_state returns the state of the module object module (C's
// _PyModule_GetState).
func get_array_state(module Value) *array_state {
	return asModule(module).mdState.(*array_state)
}

// arrayStates holds the state of each interpreter's array module
// (orochi: see the header).
var arrayStates = NewInterpSlot[array_state]()

// array_get_state returns the state of the array module of the
// interpreter of ts, making it the first time with the interned strings
// (C's ADD_INTERNED in array_modexec) and the types (CREATE_TYPE).
// orochi: this stands for PyType_GetModuleByDef and PyType_GetModule
// (see the header).
func array_get_state(ts *ThreadState) *array_state {
	if state := arrayStates.Get(ts); state != nil {
		return state
	}
	state := &array_state{
		ArrayType:     &Arraytype,
		ArrayIterType: &PyArrayIter_Type,
	}
	/* Add interned strings */
	state.str_read = PyUnicode_InternFromString(ts, "read").value()
	state.str_write = PyUnicode_InternFromString(ts, "write").value()
	state.str___dict__ = PyUnicode_InternFromString(ts, "__dict__").value()
	state.str_iter = PyUnicode_InternFromString(ts, "iter").value()

	if prev := arrayStates.Get(ts); prev != nil {
		// Another thread made the state first.
		return prev
	}
	arrayStates.Set(ts, state)
	return state
}

// find_array_state_by_type returns the state of the module of the type tp
// (C's macro; orochi: the interpreter's, see the header).
func find_array_state_by_type(ts *ThreadState, tp *TypeObject) *array_state {
	return array_get_state(ts)
}

// get_array_state_by_class returns the state of the module of the class
// cls (C's macro; orochi: the interpreter's, see the header).
func get_array_state_by_class(ts *ThreadState, cls *TypeObject) *array_state {
	return array_get_state(ts)
}

func arrayobject_CAST(op Value) *arrayobject { return cast[arrayobject](op.O) }

func arrayiterobject_CAST(op Value) *arrayiterobject { return cast[arrayiterobject](op.O) }

// machine_format_code identifies the machine format of the items of an
// array in its pickles.
type machine_format_code = int

const (
	UNKNOWN_FORMAT machine_format_code = -1
	/* UNKNOWN_FORMAT is used to indicate that the machine format for an
	 * array type code cannot be interpreted. When this occurs, a list of
	 * Python objects is used to represent the content of the array
	 * instead of using the memory content of the array directly. In that
	 * case, the array_reconstructor mechanism is bypassed completely, and
	 * the standard array constructor is used instead.
	 *
	 * This is will most likely occur when the machine doesn't use IEEE
	 * floating-point numbers.
	 */

	UNSIGNED_INT8      machine_format_code = 0
	SIGNED_INT8        machine_format_code = 1
	UNSIGNED_INT16_LE  machine_format_code = 2
	UNSIGNED_INT16_BE  machine_format_code = 3
	SIGNED_INT16_LE    machine_format_code = 4
	SIGNED_INT16_BE    machine_format_code = 5
	UNSIGNED_INT32_LE  machine_format_code = 6
	UNSIGNED_INT32_BE  machine_format_code = 7
	SIGNED_INT32_LE    machine_format_code = 8
	SIGNED_INT32_BE    machine_format_code = 9
	UNSIGNED_INT64_LE  machine_format_code = 10
	UNSIGNED_INT64_BE  machine_format_code = 11
	SIGNED_INT64_LE    machine_format_code = 12
	SIGNED_INT64_BE    machine_format_code = 13
	IEEE_754_FLOAT_LE  machine_format_code = 14
	IEEE_754_FLOAT_BE  machine_format_code = 15
	IEEE_754_DOUBLE_LE machine_format_code = 16
	IEEE_754_DOUBLE_BE machine_format_code = 17
	UTF16_LE           machine_format_code = 18
	UTF16_BE           machine_format_code = 19
	UTF32_LE           machine_format_code = 20
	UTF32_BE           machine_format_code = 21

	IEEE_754_FLOAT_COMPLEX_LE  machine_format_code = 22
	IEEE_754_FLOAT_COMPLEX_BE  machine_format_code = 23
	IEEE_754_DOUBLE_COMPLEX_LE machine_format_code = 24
	IEEE_754_DOUBLE_COMPLEX_BE machine_format_code = 25
	IEEE_754_FLOAT16_LE        machine_format_code = 26
	IEEE_754_FLOAT16_BE        machine_format_code = 27
)

const (
	MACHINE_FORMAT_CODE_MIN = 0
	MACHINE_FORMAT_CODE_MAX = 27
)

// array_SIZEOF_LONG is sizeof(long) (orochi: see the header).
var array_SIZEOF_LONG = func() int {
	if runtime.GOOS == "windows" {
		return int(unsafe.Sizeof(int32(0)))
	}
	return int(unsafe.Sizeof(uintptr(0)))
}()

// array_SIZEOF_WCHAR_T is sizeof(wchar_t) (orochi: see the header).
var array_SIZEOF_WCHAR_T = func() int {
	if runtime.GOOS == "windows" {
		return int(unsafe.Sizeof(uint16(0)))
	}
	return int(unsafe.Sizeof(int32(0)))
}()

// array_WCHAR_T_SIGNED reports whether wchar_t is a signed type (orochi:
// see the header).
var array_WCHAR_T_SIGNED = func() bool {
	switch runtime.GOOS {
	case "windows":
		return false
	case "linux", "android", "freebsd":
		return runtime.GOARCH != "arm" && runtime.GOARCH != "arm64"
	}
	return true
}()

// array_items views the memory p as a []T: C's cast of ob_item to a
// pointer to the items' type (orochi: see the header). The view has
// len(p)/sizeof(T) items, none (nil) when p holds less than one.
func array_items[T any](p []byte) []T {
	var x T
	n := len(p) / int(unsafe.Sizeof(x))
	if n == 0 {
		return nil
	}
	return unsafe.Slice((*T)(unsafe.Pointer(unsafe.SliceData(p))), n)
}

// array_bytes views the memory of s as a []byte (C's cast of a pointer to
// char *).
func array_bytes[T any](s []T) []byte {
	if s == nil {
		return nil
	}
	var x T
	return unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(s))), len(s)*int(unsafe.Sizeof(x)))
}

// array_PyMem_Malloc is PyMem_Malloc(nbytes) for the memory of the items
// of an array, aligned for every item type (orochi: see the header). It
// returns nil where C's malloc fails.
func array_PyMem_Malloc(nbytes uint) []byte {
	if nbytes > uint(maxSsize) || allocTooLarge(int(nbytes)) {
		return nil
	}
	if nbytes == 0 {
		return []byte{}
	}
	words := make([]uint64, (nbytes+7)/8)
	return unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(words))), nbytes)
}

// array_PyMem_New is PyMem_NEW(char, n).
func array_PyMem_New(n uint) []byte {
	if n > uint(maxSsize) {
		return nil
	}
	return array_PyMem_Malloc(n)
}

// array_PyMem_Resize is PyMem_RESIZE(p, char, n): the new memory, with
// the bytes of p that fit, or nil where C's realloc fails (p is then
// unchanged).
func array_PyMem_Resize(p []byte, n uint) []byte {
	if n > uint(maxSsize) {
		return nil
	}
	q := array_PyMem_Malloc(n)
	if q == nil {
		return nil
	}
	copy(q, p)
	return q
}

/*
 * Must come after arrayobject, arrayiterobject,
 * and enum machine_code_type definitions.
 */

/* --- Modules/clinic/arraymodule.c.h ------------------------------------ */

const array_array_clear__doc__ = "clear($self, /)\n" +
	"--\n" +
	"\n" +
	"Remove all items from the array."

func array_array_clear(ts *ThreadState, self Value) Value {
	return array_array_clear_impl(ts, arrayobject_CAST(self))
}

const array_array___copy____doc__ = "__copy__($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a copy of the array."

func array_array___copy__(ts *ThreadState, self Value) Value {
	return array_array___copy___impl(ts, arrayobject_CAST(self))
}

const array_array___deepcopy____doc__ = "__deepcopy__($self, unused, /)\n" +
	"--\n" +
	"\n" +
	"Return a copy of the array."

func array_array___deepcopy__(ts *ThreadState, self, unused Value) Value {
	return_value := NULL

	return_value = array_array___deepcopy___impl(ts, arrayobject_CAST(self), unused)

	return return_value
}

const array_array_count__doc__ = "count($self, v, /)\n" +
	"--\n" +
	"\n" +
	"Return number of occurrences of v in the array."

func array_array_count(ts *ThreadState, self, v Value) Value {
	return_value := NULL

	return_value = array_array_count_impl(ts, arrayobject_CAST(self), v)

	return return_value
}

const array_array_index__doc__ = "index($self, v, start=0, stop=sys.maxsize, /)\n" +
	"--\n" +
	"\n" +
	"Return index of first occurrence of v in the array.\n" +
	"\n" +
	"Raise ValueError if the value is not present."

func array_array_index(ts *ThreadState, self Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var v Value
	start := 0
	stop := maxSsize // PY_SSIZE_T_MAX

	if !_PyArg_CheckPositional(ts, "index", nargs, 1, 3) {
		goto exit
	}
	v = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	if !_PyEval_SliceIndexNotNone(ts, args[1], &start) {
		goto exit
	}
	if nargs < 3 {
		goto skip_optional
	}
	if !_PyEval_SliceIndexNotNone(ts, args[2], &stop) {
		goto exit
	}
skip_optional:
	return_value = array_array_index_impl(ts, arrayobject_CAST(self), v, start, stop)

exit:
	return return_value
}

const array_array_remove__doc__ = "remove($self, v, /)\n" +
	"--\n" +
	"\n" +
	"Remove the first occurrence of v in the array."

func array_array_remove(ts *ThreadState, self, v Value) Value {
	return_value := NULL

	return_value = array_array_remove_impl(ts, arrayobject_CAST(self), v)

	return return_value
}

const array_array_pop__doc__ = "pop($self, i=-1, /)\n" +
	"--\n" +
	"\n" +
	"Return the i-th element and delete it from the array.\n" +
	"\n" +
	"i defaults to -1."

func array_array_pop(ts *ThreadState, self Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	i := -1

	if !_PyArg_CheckPositional(ts, "pop", nargs, 0, 1) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[0])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		i = ival
	}
skip_optional:
	return_value = array_array_pop_impl(ts, arrayobject_CAST(self), i)

exit:
	return return_value
}

const array_array_extend__doc__ = "extend($self, bb, /)\n" +
	"--\n" +
	"\n" +
	"Append items to the end of the array."

// array_array_extend_parser describes the parameters of array.array.extend.
var array_array_extend_parser = _PyArg_Parser{
	keywords: []string{""},
	fname:    "extend",
}

func array_array_extend(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var bb Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &array_array_extend_parser,
		1, 1, 0, false, argsbuf[:]) // minpos, maxpos, minkw, varpos
	if args == nil {
		goto exit
	}
	bb = args[0]
	return_value = array_array_extend_impl(ts, arrayobject_CAST(self), cls, bb)

exit:
	return return_value
}

const array_array_insert__doc__ = "insert($self, i, v, /)\n" +
	"--\n" +
	"\n" +
	"Insert a new item v into the array before position i."

func array_array_insert(ts *ThreadState, self Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var i int
	var v Value

	if !_PyArg_CheckPositional(ts, "insert", nargs, 2, 2) {
		goto exit
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[0])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		i = ival
	}
	v = args[1]
	return_value = array_array_insert_impl(ts, arrayobject_CAST(self), i, v)

exit:
	return return_value
}

const array_array_buffer_info__doc__ = "buffer_info($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a tuple (address, length) giving the current memory address and the length in items of the buffer used to hold array's contents.\n" +
	"\n" +
	"The length should be multiplied by the itemsize attribute to\n" +
	"calculate the buffer length in bytes."

func array_array_buffer_info(ts *ThreadState, self Value) Value {
	return array_array_buffer_info_impl(ts, arrayobject_CAST(self))
}

const array_array_append__doc__ = "append($self, v, /)\n" +
	"--\n" +
	"\n" +
	"Append new value v to the end of the array."

func array_array_append(ts *ThreadState, self, v Value) Value {
	return_value := NULL

	return_value = array_array_append_impl(ts, arrayobject_CAST(self), v)

	return return_value
}

const array_array_byteswap__doc__ = "byteswap($self, /)\n" +
	"--\n" +
	"\n" +
	"Byteswap all items of the array.\n" +
	"\n" +
	"If the items in the array are not 1, 2, 4, 8 or 16 bytes in size,\n" +
	"RuntimeError is raised.  Note, that for complex types the order of\n" +
	"components (the real part, followed by imaginary part) is preserved."

func array_array_byteswap(ts *ThreadState, self Value) Value {
	return array_array_byteswap_impl(ts, arrayobject_CAST(self))
}

const array_array_reverse__doc__ = "reverse($self, /)\n" +
	"--\n" +
	"\n" +
	"Reverse the order of the items in the array."

func array_array_reverse(ts *ThreadState, self Value) Value {
	return array_array_reverse_impl(ts, arrayobject_CAST(self))
}

const array_array_fromfile__doc__ = "fromfile($self, f, n, /)\n" +
	"--\n" +
	"\n" +
	"Read n objects from the file object f and append them to the end of the array."

// array_array_fromfile_parser describes the parameters of
// array.array.fromfile.
var array_array_fromfile_parser = _PyArg_Parser{
	keywords: []string{"", ""},
	fname:    "fromfile",
}

func array_array_fromfile(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	var f Value
	var n int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &array_array_fromfile_parser,
		2, 2, 0, false, argsbuf[:]) // minpos, maxpos, minkw, varpos
	if args == nil {
		goto exit
	}
	f = args[0]
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[1])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		if ival < 0 {
			PyErr_SetString(ts, PyExc_ValueError,
				"n cannot be negative")
			goto exit
		}
		n = ival
	}
	return_value = array_array_fromfile_impl(ts, arrayobject_CAST(self), cls, f, n)

exit:
	return return_value
}

const array_array_tofile__doc__ = "tofile($self, f, /)\n" +
	"--\n" +
	"\n" +
	"Write all items (as machine values) to the file object f."

// array_array_tofile_parser describes the parameters of
// array.array.tofile.
var array_array_tofile_parser = _PyArg_Parser{
	keywords: []string{""},
	fname:    "tofile",
}

func array_array_tofile(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var f Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &array_array_tofile_parser,
		1, 1, 0, false, argsbuf[:]) // minpos, maxpos, minkw, varpos
	if args == nil {
		goto exit
	}
	f = args[0]
	return_value = array_array_tofile_impl(ts, arrayobject_CAST(self), cls, f)

exit:
	return return_value
}

const array_array_fromlist__doc__ = "fromlist($self, list, /)\n" +
	"--\n" +
	"\n" +
	"Append items to array from list."

func array_array_fromlist(ts *ThreadState, self, list Value) Value {
	return_value := NULL

	return_value = array_array_fromlist_impl(ts, arrayobject_CAST(self), list)

	return return_value
}

const array_array_tolist__doc__ = "tolist($self, /)\n" +
	"--\n" +
	"\n" +
	"Convert array to an ordinary list with the same items."

func array_array_tolist(ts *ThreadState, self Value) Value {
	return array_array_tolist_impl(ts, arrayobject_CAST(self))
}

const array_array_frombytes__doc__ = "frombytes($self, buffer, /)\n" +
	"--\n" +
	"\n" +
	"Appends items from the string, interpreting it as an array of machine values, as if it had been read from a file using the fromfile() method."

func array_array_frombytes(ts *ThreadState, self, arg Value) Value {
	return_value := NULL
	var buffer Py_buffer // {NULL, NULL}

	if PyObject_GetBuffer(ts, arg, &buffer, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	return_value = array_array_frombytes_impl(ts, arrayobject_CAST(self), &buffer)

exit:
	/* Cleanup for buffer */
	if !buffer.Obj.IsNULL() {
		PyBuffer_Release(ts, &buffer)
	}

	return return_value
}

const array_array_tobytes__doc__ = "tobytes($self, /)\n" +
	"--\n" +
	"\n" +
	"Convert the array to an array of machine values and return the bytes representation."

func array_array_tobytes(ts *ThreadState, self Value) Value {
	return array_array_tobytes_impl(ts, arrayobject_CAST(self))
}

const array_array_fromunicode__doc__ = "fromunicode($self, ustr, /)\n" +
	"--\n" +
	"\n" +
	"Extends this array with data from the unicode string ustr.\n" +
	"\n" +
	"The array must be a unicode type array; otherwise a ValueError is\n" +
	"raised.  Use array.frombytes(ustr.encode(...)) to append Unicode\n" +
	"data to an array of some other type."

func array_array_fromunicode(ts *ThreadState, self, arg Value) Value {
	return_value := NULL
	var ustr Value

	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "fromunicode", "argument", "str", arg)
		goto exit
	}
	ustr = arg
	return_value = array_array_fromunicode_impl(ts, arrayobject_CAST(self), ustr)

exit:
	return return_value
}

const array_array_tounicode__doc__ = "tounicode($self, /)\n" +
	"--\n" +
	"\n" +
	"Extends this array with data from the unicode string ustr.\n" +
	"\n" +
	"Convert the array to a unicode string.  The array must be a unicode\n" +
	"type array; otherwise a ValueError is raised.  Use\n" +
	"array.tobytes().decode() to obtain a unicode string from an array of\n" +
	"some other type."

func array_array_tounicode(ts *ThreadState, self Value) Value {
	return array_array_tounicode_impl(ts, arrayobject_CAST(self))
}

const array_array___sizeof____doc__ = "__sizeof__($self, /)\n" +
	"--\n" +
	"\n" +
	"Size of the array in memory, in bytes."

func array_array___sizeof__(ts *ThreadState, self Value) Value {
	return array_array___sizeof___impl(ts, arrayobject_CAST(self))
}

const array__array_reconstructor__doc__ = "_array_reconstructor($module, arraytype, typecode, mformat_code, items,\n" +
	"                     /)\n" +
	"--\n" +
	"\n" +
	"Internal. Used for pickling support."

func array__array_reconstructor(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var arraytype Value // PyTypeObject *
	var typecode string
	var mformat_code machine_format_code
	var items Value

	if !_PyArg_CheckPositional(ts, "_array_reconstructor", nargs, 4, 4) {
		goto exit
	}
	arraytype = args[0] // (PyTypeObject *)args[0]
	if !PyUnicode_Check(args[1]) {
		_PyArg_BadArgument(ts, "_array_reconstructor", "argument 2", "str", args[1])
		goto exit
	}
	{
		var ok bool
		typecode, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[1])) // PyUnicode_AsUTF8AndSize
		if !ok {
			goto exit
		}
	}
	if strings.IndexByte(typecode, 0) >= 0 { // strlen(typecode) != (size_t)typecode_length
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		goto exit
	}
	mformat_code = PyLong_AsInt(ts, args[2])
	if mformat_code == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	items = args[3]
	return_value = array__array_reconstructor_impl(ts, module, arraytype, typecode, mformat_code, items)

exit:
	return return_value
}

const array_array___reduce_ex____doc__ = "__reduce_ex__($self, value, /)\n" +
	"--\n" +
	"\n" +
	"Return state information for pickling."

// array_array___reduce_ex___parser describes the parameters of
// array.array.__reduce_ex__.
var array_array___reduce_ex___parser = _PyArg_Parser{
	keywords: []string{""},
	fname:    "__reduce_ex__",
}

func array_array___reduce_ex__(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var value Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &array_array___reduce_ex___parser,
		1, 1, 0, false, argsbuf[:]) // minpos, maxpos, minkw, varpos
	if args == nil {
		goto exit
	}
	value = args[0]
	return_value = array_array___reduce_ex___impl(ts, arrayobject_CAST(self), cls, value)

exit:
	return return_value
}

const array_arrayiterator___reduce____doc__ = "__reduce__($self, /)\n" +
	"--\n" +
	"\n" +
	"Return state information for pickling."

func array_arrayiterator___reduce__(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	if nargs != 0 || (kwnames != nil && PyTuple_GET_SIZE(kwnames) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "__reduce__() takes no arguments")
		return NULL
	}
	return array_arrayiterator___reduce___impl(ts, arrayiterobject_CAST(self), cls)
}

const array_arrayiterator___setstate____doc__ = "__setstate__($self, state, /)\n" +
	"--\n" +
	"\n" +
	"Set state information for unpickling."

func array_arrayiterator___setstate__(ts *ThreadState, self, state Value) Value {
	return_value := NULL

	return_value = array_arrayiterator___setstate___impl(ts, arrayiterobject_CAST(self), state)

	return return_value
}

/*[clinic end generated code: output=bdd96ce6f32596b1 input=a9049054013a1b77]*/

/* --- end of Modules/clinic/arraymodule.c.h ----------------------------- */

// array_Check reports whether op is an array (C's macro).
func array_Check(op Value, state *array_state) bool {
	return PyObject_TypeCheck(op, state.ArrayType)
}

// array_exporting reports whether the array still exports buffers once the
// exports the running code does not hold are given back. orochi: CPython's
// reference counts have released a temporary memoryview by the time a
// resize checks ob_exports; memoryview_settle_exports scans the running
// frames and releases the exports they do not hold, synchronously, so that
// only those of held views remain, as in CPython.
func array_exporting(ts *ThreadState, self *arrayobject) bool {
	if atomic.LoadInt64(&self.ob_exports) == 0 {
		return false
	}
	memoryview_settle_exports(ts, &self.scanCounts, &self.views, "array")
	return atomic.LoadInt64(&self.ob_exports) > 0
}

func array_resize(ts *ThreadState, self *arrayobject, newsize int) int {
	var items []byte
	var _new_size uint

	if newsize != self.ob_size && array_exporting(ts, self) {
		PyErr_SetString(ts, PyExc_BufferError,
			"cannot resize an array that is exporting buffers")
		return -1
	}

	/* Bypass realloc() when a previous overallocation is large enough
	   to accommodate the newsize.  If the newsize is 16 smaller than the
	   current size, then proceed with the realloc() to shrink the array.
	*/

	if self.allocated >= newsize &&
		self.ob_size < newsize+16 &&
		self.ob_item != nil {
		self.ob_size = newsize // Py_SET_SIZE
		return 0
	}

	if newsize == 0 {
		self.ob_item = nil // PyMem_Free(self->ob_item)
		self.ob_size = 0
		self.allocated = 0
		return 0
	}

	/* This over-allocates proportional to the array size, making room
	 * for additional growth.  The over-allocation is mild, but is
	 * enough to give linear-time amortized behavior over a long
	 * sequence of appends() in the presence of a poorly-performing
	 * system realloc().
	 * The growth pattern is:  0, 4, 8, 16, 25, 34, 46, 56, 67, 79, ...
	 * Note, the pattern starts out the same as for lists but then
	 * grows at a smaller rate so that larger arrays only overallocate
	 * by about 1/16th -- this is done because arrays are presumed to be more
	 * memory critical.
	 */

	extra := 7
	if self.ob_size < 8 {
		extra = 3
	}
	_new_size = uint((newsize >> 4) + extra + newsize)
	items = self.ob_item
	/* XXX The following multiplication and division does not optimize away
	   like it does for lists since the size is not known at compile time */
	if _new_size <= ((^uint(0)) / uint(self.ob_descr.itemsize)) {
		items = array_PyMem_Resize(items, _new_size*uint(self.ob_descr.itemsize))
	} else {
		items = nil
	}
	if items == nil {
		PyErr_NoMemory(ts)
		return -1
	}
	self.ob_item = items
	self.ob_size = newsize
	self.allocated = int(_new_size)
	return 0
}

/****************************************************************************
Get and Set functions for each type.
A Get function takes an arrayobject* and an integer index, returning the
array value at that index wrapped in an appropriate PyObject*.
A Set function takes an arrayobject, integer index, and PyObject*; sets
the array value at that index to the raw C data extracted from the PyObject*,
and returns 0 if successful, else nonzero on failure (PyObject* not of an
appropriate type or value).
Note that the basic Get and Set functions do NOT check that the index is
in bounds; that's the responsibility of the caller.
****************************************************************************/

// CHECK_ARRAY_BOUNDS checks the array buffer validity and bounds after
// calling user-defined methods (like __index__ or __float__) that might
// modify the array during the call: when IDX is out of them, it raises
// IndexError and reports true, and the caller returns -1 (C's macro
// returns from the caller).
func CHECK_ARRAY_BOUNDS(ts *ThreadState, OP *arrayobject, IDX int) bool {
	if IDX >= 0 && (OP.ob_item == nil ||
		IDX >= OP.ob_size) {
		PyErr_SetString(ts, PyExc_IndexError,
			"array assignment index out of range")
		return true
	}
	return false
}

// CHECK_ARRAY_BOUNDS_WITH_CLEANUP is CHECK_ARRAY_BOUNDS: its cleanup, a
// Py_DECREF, is dropped.
func CHECK_ARRAY_BOUNDS_WITH_CLEANUP(ts *ThreadState, OP *arrayobject, IDX int) bool {
	return CHECK_ARRAY_BOUNDS(ts, OP, IDX)
}

func b_getitem(ts *ThreadState, ap *arrayobject, i int) Value {
	x := int64(array_items[int8](ap.ob_item)[i]) // long x = ((signed char *)ap->ob_item)[i]
	return PyLong_FromLong(x)
}

// array_item_int is PyArg_Parse of v with format, one of the formats of a signed
// integer or 'b', whose values are lo to hi. orochi: an int in this range is
// read here, without the variable that a call through any puts on the heap.
func array_item_int(ts *ThreadState, v Value, format string, lo, hi int64) (int64, bool) {
	if n := v.smallInt(); v.isSmallInt() && lo <= n && n <= hi {
		return n, true
	}
	return array_item_int_slow(ts, v, format)
}

func array_item_int_slow(ts *ThreadState, v Value, format string) (int64, bool) {
	switch format[0] {
	case 'b':
		var x uint8
		ok := PyArg_Parse(ts, v, format, &x)
		return int64(x), ok
	case 'h':
		var x int16
		ok := PyArg_Parse(ts, v, format, &x)
		return int64(x), ok
	case 'i':
		var x int
		ok := PyArg_Parse(ts, v, format, &x)
		return int64(x), ok
	}
	var x int64
	ok := PyArg_Parse(ts, v, format, &x)
	return x, ok
}

// array_item_float is PyArg_Parse of v with format, which is that of a float or
// a double: the caller converts to float.
func array_item_float(ts *ThreadState, v Value, format string) (float64, bool) {
	if v.isInlineFloat() {
		return math.Float64frombits(v.N), true
	}
	return array_item_float_slow(ts, v, format)
}

func array_item_float_slow(ts *ThreadState, v Value, format string) (float64, bool) {
	if format[0] == 'f' {
		var x float32
		ok := PyArg_Parse(ts, v, format, &x)
		return float64(x), ok
	}
	var x float64
	ok := PyArg_Parse(ts, v, format, &x)
	return x, ok
}

func b_setitem(ts *ThreadState, ap *arrayobject, i int, v Value) int {
	/* PyArg_Parse's 'b' formatter is for an unsigned char, therefore
	   must use the next size up that is signed ('h') and manually do
	   the overflow checking */
	n, ok := array_item_int(ts, v, "h;array item must be integer", math.MinInt16, math.MaxInt16)
	if !ok {
		return -1
	}
	x := int16(n) // short

	if CHECK_ARRAY_BOUNDS(ts, ap, i) {
		return -1
	}

	if x < -128 {
		PyErr_SetString(ts, PyExc_OverflowError,
			"signed char is less than minimum")
		return -1
	} else if x > 127 {
		PyErr_SetString(ts, PyExc_OverflowError,
			"signed char is greater than maximum")
		return -1
	}
	if i >= 0 {
		array_items[int8](ap.ob_item)[i] = int8(x)
	}
	return 0
}

func BB_getitem(ts *ThreadState, ap *arrayobject, i int) Value {
	x := int64(array_items[uint8](ap.ob_item)[i]) // long x = ((unsigned char *)ap->ob_item)[i]
	return PyLong_FromLong(x)
}

func BB_setitem(ts *ThreadState, ap *arrayobject, i int, v Value) int {
	/* 'B' == unsigned char, maps to PyArg_Parse's 'b' formatter */
	n, ok := array_item_int(ts, v, "b;array item must be integer", 0, math.MaxUint8)
	if !ok {
		return -1
	}
	x := uint8(n) // unsigned char

	if CHECK_ARRAY_BOUNDS(ts, ap, i) {
		return -1
	}

	if i >= 0 {
		array_items[uint8](ap.ob_item)[i] = x
	}
	return 0
}

func u_getitem(ts *ThreadState, ap *arrayobject, i int) Value {
	// ((wchar_t *) ap->ob_item)[i]; orochi: see the header for wchar_t.
	return PyUnicode_FromOrdinal(ts, rune(array_wchar_get(ap.ob_item, i)))
}

func u_setitem(ts *ThreadState, ap *arrayobject, i int, v Value) int {
	if !PyUnicode_Check(v) {
		PyErr_Format(ts, PyExc_TypeError,
			"array item must be a unicode character, not %T",
			v)
		return -1
	}

	len_ := array_PyUnicode_AsWideChar(ts, v, nil, 0)
	if len_ != 2 {
		if PyUnicode_GET_LENGTH(asStr(v)) != 1 {
			PyErr_Format(ts, PyExc_TypeError,
				"array item must be a unicode character, "+
					"not a string of length %zd",
				PyUnicode_GET_LENGTH(asStr(v)))
		} else {
			PyErr_Format(ts, PyExc_TypeError,
				"string %A cannot be converted to "+
					"a single wchar_t character",
				v)
		}
		return -1
	}

	var w [1]uint32 // wchar_t w; orochi: room for a wchar_t of either size
	len_ = array_PyUnicode_AsWideChar(ts, v, array_bytes(w[:]), 1)
	_ = len_ // assert(len == 1);

	if i >= 0 {
		array_wchar_set(ap.ob_item, i, array_wchar_get(array_bytes(w[:]), 0))
	}
	return 0
}

func w_getitem(ts *ThreadState, ap *arrayobject, i int) Value {
	// PyUnicode_FromOrdinal takes an int: a Py_UCS4 past INT_MAX is a
	// negative ordinal.
	return PyUnicode_FromOrdinal(ts, rune(array_items[uint32](ap.ob_item)[i]))
}

func w_setitem(ts *ThreadState, ap *arrayobject, i int, v Value) int {
	if !PyUnicode_Check(v) {
		PyErr_Format(ts, PyExc_TypeError,
			"array item must be a unicode character, not %T",
			v)
		return -1
	}

	if PyUnicode_GET_LENGTH(asStr(v)) != 1 {
		PyErr_Format(ts, PyExc_TypeError,
			"array item must be a unicode character, "+
				"not a string of length %zd",
			PyUnicode_GET_LENGTH(asStr(v)))
		return -1
	}

	if i >= 0 {
		array_items[uint32](ap.ob_item)[i] = uint32(PyUnicode_READ_CHAR(asStr(v), 0))
	}
	return 0
}

func h_getitem(ts *ThreadState, ap *arrayobject, i int) Value {
	return PyLong_FromLong(int64(array_items[int16](ap.ob_item)[i]))
}

func h_setitem(ts *ThreadState, ap *arrayobject, i int, v Value) int {
	/* 'h' == signed short, maps to PyArg_Parse's 'h' formatter */
	n, ok := array_item_int(ts, v, "h;array item must be integer", math.MinInt16, math.MaxInt16)
	if !ok {
		return -1
	}
	x := int16(n) // short

	if CHECK_ARRAY_BOUNDS(ts, ap, i) {
		return -1
	}

	if i >= 0 {
		array_items[int16](ap.ob_item)[i] = x
	}
	return 0
}

func HH_getitem(ts *ThreadState, ap *arrayobject, i int) Value {
	return PyLong_FromLong(int64(array_items[uint16](ap.ob_item)[i]))
}

func HH_setitem(ts *ThreadState, ap *arrayobject, i int, v Value) int {
	/* PyArg_Parse's 'h' formatter is for a signed short, therefore
	   must use the next size up and manually do the overflow checking */
	x, ok := array_item_int(ts, v, "i;array item must be integer", math.MinInt32, math.MaxInt32)
	if !ok {
		return -1
	} else if x < 0 {
		PyErr_SetString(ts, PyExc_OverflowError,
			"unsigned short is less than minimum")
		return -1
	} else if x > math.MaxUint16 { // USHRT_MAX
		PyErr_SetString(ts, PyExc_OverflowError,
			"unsigned short is greater than maximum")
		return -1
	}

	if CHECK_ARRAY_BOUNDS(ts, ap, i) {
		return -1
	}

	if i >= 0 {
		array_items[int16](ap.ob_item)[i] = int16(x)
	}
	return 0
}

func i_getitem(ts *ThreadState, ap *arrayobject, i int) Value {
	return PyLong_FromLong(int64(array_items[int32](ap.ob_item)[i]))
}

func i_setitem(ts *ThreadState, ap *arrayobject, i int, v Value) int {
	/* 'i' == signed int, maps to PyArg_Parse's 'i' formatter */
	x, ok := array_item_int(ts, v, "i;array item must be integer", math.MinInt32, math.MaxInt32)
	if !ok {
		return -1
	}

	if CHECK_ARRAY_BOUNDS(ts, ap, i) {
		return -1
	}

	if i >= 0 {
		array_items[int32](ap.ob_item)[i] = int32(x)
	}
	return 0
}

func II_getitem(ts *ThreadState, ap *arrayobject, i int) Value {
	return PyLong_FromUnsignedLong(
		uint64(array_items[uint32](ap.ob_item)[i]))
}

// II_setitem sets an item of an 'I' array. orochi: C's do_decref, which
// says whether to Py_DECREF the result of _PyNumber_Index, is dropped.
func II_setitem(ts *ThreadState, ap *arrayobject, i int, v Value) int {
	var x uint64 // unsigned long

	if !PyLong_Check(v) {
		v = _PyNumber_Index(ts, v)
		if v.IsNULL() {
			return -1
		}
	}
	x = PyLong_AsUnsignedLong(ts, v)
	if x == math.MaxUint64 && PyErr_Occurred(ts) != nil { // (unsigned long)-1
		return -1
	}
	// orochi: PyLong_AsUnsignedLong's OverflowError for a 32-bit long
	// (see the header).
	if array_SIZEOF_LONG == 4 && x > math.MaxUint32 {
		PyErr_SetString(ts, PyExc_OverflowError,
			"Python int too large to convert to C unsigned long")
		return -1
	}
	if x > math.MaxUint32 { // UINT_MAX
		PyErr_SetString(ts, PyExc_OverflowError,
			"unsigned int is greater than maximum")
		return -1
	}

	if CHECK_ARRAY_BOUNDS_WITH_CLEANUP(ts, ap, i) {
		return -1
	}

	if i >= 0 {
		array_items[uint32](ap.ob_item)[i] = uint32(x)
	}

	return 0
}

func l_getitem(ts *ThreadState, ap *arrayobject, i int) Value {
	// orochi: a long of array_SIZEOF_LONG bytes (see the header).
	if array_SIZEOF_LONG == 4 {
		return PyLong_FromLong(int64(array_items[int32](ap.ob_item)[i]))
	}
	return PyLong_FromLong(array_items[int64](ap.ob_item)[i])
}

func l_setitem(ts *ThreadState, ap *arrayobject, i int, v Value) int {
	x, ok := array_item_int(ts, v, "l;array item must be integer", math.MinInt64, math.MaxInt64) // long
	if !ok {
		return -1
	}
	// orochi: PyLong_AsLong's OverflowError for a 32-bit long (see the
	// header).
	if array_SIZEOF_LONG == 4 && (x < math.MinInt32 || x > math.MaxInt32) {
		PyErr_SetString(ts, PyExc_OverflowError,
			"Python int too large to convert to C long")
		return -1
	}

	if CHECK_ARRAY_BOUNDS(ts, ap, i) {
		return -1
	}

	if i >= 0 {
		// orochi: a long of array_SIZEOF_LONG bytes (see the header).
		if array_SIZEOF_LONG == 4 {
			array_items[int32](ap.ob_item)[i] = int32(x)
		} else {
			array_items[int64](ap.ob_item)[i] = x
		}
	}
	return 0
}

func LL_getitem(ts *ThreadState, ap *arrayobject, i int) Value {
	// orochi: a long of array_SIZEOF_LONG bytes (see the header).
	if array_SIZEOF_LONG == 4 {
		return PyLong_FromUnsignedLong(uint64(array_items[uint32](ap.ob_item)[i]))
	}
	return PyLong_FromUnsignedLong(array_items[uint64](ap.ob_item)[i])
}

// LL_setitem sets an item of an 'L' array. orochi: C's do_decref is
// dropped (see II_setitem).
func LL_setitem(ts *ThreadState, ap *arrayobject, i int, v Value) int {
	var x uint64 // unsigned long

	if !PyLong_Check(v) {
		v = _PyNumber_Index(ts, v)
		if v.IsNULL() {
			return -1
		}
	}
	x = PyLong_AsUnsignedLong(ts, v)
	if x == math.MaxUint64 && PyErr_Occurred(ts) != nil { // (unsigned long)-1
		return -1
	}
	// orochi: PyLong_AsUnsignedLong's OverflowError for a 32-bit long
	// (see the header).
	if array_SIZEOF_LONG == 4 && x > math.MaxUint32 {
		PyErr_SetString(ts, PyExc_OverflowError,
			"Python int too large to convert to C unsigned long")
		return -1
	}

	if CHECK_ARRAY_BOUNDS_WITH_CLEANUP(ts, ap, i) {
		return -1
	}

	if i >= 0 {
		// orochi: a long of array_SIZEOF_LONG bytes (see the header).
		if array_SIZEOF_LONG == 4 {
			array_items[uint32](ap.ob_item)[i] = uint32(x)
		} else {
			array_items[uint64](ap.ob_item)[i] = x
		}
	}

	return 0
}

func q_getitem(ts *ThreadState, ap *arrayobject, i int) Value {
	return PyLong_FromLongLong(array_items[int64](ap.ob_item)[i])
}

func q_setitem(ts *ThreadState, ap *arrayobject, i int, v Value) int {
	x, ok := array_item_int(ts, v, "L;array item must be integer", math.MinInt64, math.MaxInt64) // long long
	if !ok {
		return -1
	}

	if CHECK_ARRAY_BOUNDS(ts, ap, i) {
		return -1
	}

	if i >= 0 {
		array_items[int64](ap.ob_item)[i] = x
	}
	return 0
}

func QQ_getitem(ts *ThreadState, ap *arrayobject, i int) Value {
	return PyLong_FromUnsignedLongLong(
		array_items[uint64](ap.ob_item)[i])
}

// QQ_setitem sets an item of a 'Q' array. orochi: C's do_decref is
// dropped (see II_setitem).
func QQ_setitem(ts *ThreadState, ap *arrayobject, i int, v Value) int {
	var x uint64 // unsigned long long

	if !PyLong_Check(v) {
		v = _PyNumber_Index(ts, v)
		if v.IsNULL() {
			return -1
		}
	}
	x = PyLong_AsUnsignedLongLong(ts, v)
	if x == math.MaxUint64 && PyErr_Occurred(ts) != nil { // (unsigned long long)-1
		return -1
	}

	if CHECK_ARRAY_BOUNDS_WITH_CLEANUP(ts, ap, i) {
		return -1
	}

	if i >= 0 {
		array_items[uint64](ap.ob_item)[i] = x
	}

	return 0
}

func e_getitem(ts *ThreadState, ap *arrayobject, i int) Value {
	x := PyFloat_Unpack2(ap.ob_item[2*i:], PY_LITTLE_ENDIAN)

	return PyFloat_FromDouble(x)
}

func e_setitem(ts *ThreadState, ap *arrayobject, i int, v Value) int {
	d, ok := array_item_float(ts, v, "f;array item must be float")
	if !ok {
		return -1
	}
	x := float32(d)

	if CHECK_ARRAY_BOUNDS(ts, ap, i) {
		return -1
	}

	if i >= 0 {
		return PyFloat_Pack2(ts, float64(x), ap.ob_item[2*i:], PY_LITTLE_ENDIAN)
	}
	return 0
}

func f_getitem(ts *ThreadState, ap *arrayobject, i int) Value {
	return PyFloat_FromDouble(float64(array_items[float32](ap.ob_item)[i]))
}

func f_setitem(ts *ThreadState, ap *arrayobject, i int, v Value) int {
	d, ok := array_item_float(ts, v, "f;array item must be float")
	if !ok {
		return -1
	}
	x := float32(d)

	if CHECK_ARRAY_BOUNDS(ts, ap, i) {
		return -1
	}

	if i >= 0 {
		array_items[float32](ap.ob_item)[i] = x
	}
	return 0
}

func d_getitem(ts *ThreadState, ap *arrayobject, i int) Value {
	return PyFloat_FromDouble(array_items[float64](ap.ob_item)[i])
}

func d_setitem(ts *ThreadState, ap *arrayobject, i int, v Value) int {
	x, ok := array_item_float(ts, v, "d;array item must be float")
	if !ok {
		return -1
	}

	if CHECK_ARRAY_BOUNDS(ts, ap, i) {
		return -1
	}

	if i >= 0 {
		array_items[float64](ap.ob_item)[i] = x
	}
	return 0
}

func cf_getitem(ts *ThreadState, ap *arrayobject, i int) Value {
	f := array_items[float32](ap.ob_item)[2*i:]

	return PyComplex_FromDoubles(float64(f[0]), float64(f[1]))
}

func cf_setitem(ts *ThreadState, ap *arrayobject, i int, v Value) int {
	var x Py_complex

	if !PyArg_Parse(ts, v, "D;array item must be complex", &x) {
		return -1
	}

	if CHECK_ARRAY_BOUNDS(ts, ap, i) {
		return -1
	}

	if i >= 0 {
		f := array_items[float32](ap.ob_item)[2*i:]
		f[0] = float32(x.real)
		f[1] = float32(x.imag)
	}
	return 0
}

func cd_getitem(ts *ThreadState, ap *arrayobject, i int) Value {
	f := array_items[float64](ap.ob_item)[2*i:]

	return PyComplex_FromDoubles(f[0], f[1])
}

func cd_setitem(ts *ThreadState, ap *arrayobject, i int, v Value) int {
	var x Py_complex

	if !PyArg_Parse(ts, v, "D;array item must be complex", &x) {
		return -1
	}

	if CHECK_ARRAY_BOUNDS(ts, ap, i) {
		return -1
	}

	if i >= 0 {
		f := array_items[float64](ap.ob_item)[2*i:]
		f[0] = x.real
		f[1] = x.imag
	}
	return 0
}

// DEFINE_COMPAREITEMS is C's macro: the compareitems function of items of
// the type T (C's code##_compareitems).
func DEFINE_COMPAREITEMS[T int8 | uint8 | int16 | uint16 | int32 | uint32 | int64 | uint64](lhs, rhs []byte, length int) int {
	a, b := array_items[T](lhs), array_items[T](rhs)
	for i := 0; i < length; i++ {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

var (
	b_compareitems  = DEFINE_COMPAREITEMS[int8]   // DEFINE_COMPAREITEMS(b, signed char)
	BB_compareitems = DEFINE_COMPAREITEMS[uint8]  // DEFINE_COMPAREITEMS(BB, unsigned char)
	w_compareitems  = DEFINE_COMPAREITEMS[uint32] // DEFINE_COMPAREITEMS(w, Py_UCS4)
	h_compareitems  = DEFINE_COMPAREITEMS[int16]  // DEFINE_COMPAREITEMS(h, short)
	HH_compareitems = DEFINE_COMPAREITEMS[uint16] // DEFINE_COMPAREITEMS(HH, unsigned short)
	i_compareitems  = DEFINE_COMPAREITEMS[int32]  // DEFINE_COMPAREITEMS(i, int)
	II_compareitems = DEFINE_COMPAREITEMS[uint32] // DEFINE_COMPAREITEMS(II, unsigned int)
	q_compareitems  = DEFINE_COMPAREITEMS[int64]  // DEFINE_COMPAREITEMS(q, long long)
	QQ_compareitems = DEFINE_COMPAREITEMS[uint64] // DEFINE_COMPAREITEMS(QQ, unsigned long long)
)

// u_compareitems is DEFINE_COMPAREITEMS(u, wchar_t) (orochi: see the
// header for wchar_t).
func u_compareitems(lhs, rhs []byte, length int) int {
	switch {
	case array_SIZEOF_WCHAR_T == 2:
		return DEFINE_COMPAREITEMS[uint16](lhs, rhs, length)
	case array_WCHAR_T_SIGNED:
		return DEFINE_COMPAREITEMS[int32](lhs, rhs, length)
	}
	return DEFINE_COMPAREITEMS[uint32](lhs, rhs, length)
}

// l_compareitems is DEFINE_COMPAREITEMS(l, long) (orochi: see the header
// for long).
func l_compareitems(lhs, rhs []byte, length int) int {
	if array_SIZEOF_LONG == 4 {
		return DEFINE_COMPAREITEMS[int32](lhs, rhs, length)
	}
	return DEFINE_COMPAREITEMS[int64](lhs, rhs, length)
}

// LL_compareitems is DEFINE_COMPAREITEMS(LL, unsigned long) (orochi: see
// the header for long).
func LL_compareitems(lhs, rhs []byte, length int) int {
	if array_SIZEOF_LONG == 4 {
		return DEFINE_COMPAREITEMS[uint32](lhs, rhs, length)
	}
	return DEFINE_COMPAREITEMS[uint64](lhs, rhs, length)
}

// descriptors is the Description of types.
//
// Don't forget to update typecode_to_mformat_code() if you add a new
// typecode.
var descriptors = [...]arraydescr{
	{"b", 1, b_getitem, b_setitem, b_compareitems, 1, 1},
	{"B", 1, BB_getitem, BB_setitem, BB_compareitems, 1, 0},
	{"u", array_SIZEOF_WCHAR_T, u_getitem, u_setitem, u_compareitems, 0, 0},
	{"w", 4 /* sizeof(Py_UCS4) */, w_getitem, w_setitem, w_compareitems, 0, 0},
	{"h", 2 /* sizeof(short) */, h_getitem, h_setitem, h_compareitems, 1, 1},
	{"H", 2 /* sizeof(short) */, HH_getitem, HH_setitem, HH_compareitems, 1, 0},
	{"i", 4 /* sizeof(int) */, i_getitem, i_setitem, i_compareitems, 1, 1},
	{"I", 4 /* sizeof(int) */, II_getitem, II_setitem, II_compareitems, 1, 0},
	{"l", array_SIZEOF_LONG, l_getitem, l_setitem, l_compareitems, 1, 1},
	{"L", array_SIZEOF_LONG, LL_getitem, LL_setitem, LL_compareitems, 1, 0},
	{"q", 8 /* sizeof(long long) */, q_getitem, q_setitem, q_compareitems, 1, 1},
	{"Q", 8 /* sizeof(long long) */, QQ_getitem, QQ_setitem, QQ_compareitems, 1, 0},
	{"e", 2 /* sizeof(short) */, e_getitem, e_setitem, nil, 0, 0},
	{"f", 4 /* sizeof(float) */, f_getitem, f_setitem, nil, 0, 0},
	{"d", 8 /* sizeof(double) */, d_getitem, d_setitem, nil, 0, 0},
	{"Zf", 2 * 4 /* 2*sizeof(float) */, cf_getitem, cf_setitem, nil, 0, 0},
	{"Zd", 2 * 8 /* 2*sizeof(double) */, cd_getitem, cd_setitem, nil, 0, 0},
	{"", 0, nil, nil, nil, 0, 0}, /* Sentinel */
}

/****************************************************************************
Implementations of array object methods.
****************************************************************************/
/*[clinic input]
class array.array "arrayobject *" "ArrayType"
[clinic start generated code]*/
/*[clinic end generated code: output=da39a3ee5e6b4b0d input=a5c29edf59f176a3]*/

func newarrayobject(ts *ThreadState, type_ *TypeObject, size int, descr *arraydescr) Value {
	var op *arrayobject
	var nbytes uint

	if size < 0 {
		PyErr_BadInternalCall(ts)
		return NULL
	}

	/* Check for overflow */
	if size > maxSsize/descr.itemsize {
		return PyErr_NoMemory(ts)
	}
	nbytes = uint(size * descr.itemsize)
	// type->tp_alloc(type, 0); orochi: see the header.
	obj := PyType_GenericAlloc(ts, type_, 0)
	if obj.IsNULL() {
		return NULL
	}
	op = arrayobject_CAST(obj)
	op.ob_descr = descr
	op.allocated = size
	op.weakreflist = nil
	op.ob_size = size // Py_SET_SIZE
	if size <= 0 {
		op.ob_item = nil
	} else {
		op.ob_item = array_PyMem_New(nbytes) // PyMem_NEW(char, nbytes)
		if op.ob_item == nil {
			return PyErr_NoMemory(ts)
		}
	}
	op.ob_exports = 0
	return obj
}

func getarrayitem(ts *ThreadState, op Value, i int) Value {
	var ap *arrayobject
	ap = arrayobject_CAST(op)
	return ap.ob_descr.getitem(ts, ap, i)
}

// array_ins1 inserts v at where (C's ins1).
func array_ins1(ts *ThreadState, self *arrayobject, where int, v Value) int {
	var items []byte
	n := self.ob_size
	if v.IsNULL() {
		PyErr_BadInternalCall(ts)
		return -1
	}
	if self.ob_descr.setitem(ts, self, -1, v) < 0 {
		return -1
	}

	if array_resize(ts, self, n+1) == -1 {
		return -1
	}
	items = self.ob_item
	if where < 0 {
		where += n
		if where < 0 {
			where = 0
		}
	}
	if where > n {
		where = n
	}
	/* appends don't need to call memmove() */
	if where != n {
		itemsize := self.ob_descr.itemsize
		copy(items[(where+1)*itemsize:],
			items[where*itemsize:n*itemsize])
	}
	return self.ob_descr.setitem(ts, self, where, v)
}

/* Methods */

func array_richcompare(ts *ThreadState, v, w Value, op int) Value {
	state := find_array_state_by_type(ts, Py_TYPE(v))
	var va, wa *arrayobject
	vi := NULL
	wi := NULL
	var i, k int
	var res Value
	var vs, ws int
	var cmp bool

	if !array_Check(v, state) || !array_Check(w, state) {
		return Py_NotImplemented
	}

	va = arrayobject_CAST(v)
	wa = arrayobject_CAST(w)

	if va.ob_size != wa.ob_size && (op == Py_EQ || op == Py_NE) {
		/* Shortcut: if the lengths differ, the arrays differ */
		if op == Py_EQ {
			res = Py_False
		} else {
			res = Py_True
		}
		return res
	}

	if va.ob_descr == wa.ob_descr && va.ob_descr.compareitems != nil {
		/* Fast path:
		   arrays with same types can have their buffers compared directly */
		common_length := min(va.ob_size, wa.ob_size)
		result := va.ob_descr.compareitems(va.ob_item, wa.ob_item,
			common_length)
		if result == 0 {
			goto compare_sizes
		}

		switch op {
		case Py_LT:
			cmp = result < 0
		case Py_LE:
			cmp = result <= 0
		case Py_EQ:
			cmp = result == 0
		case Py_NE:
			cmp = result != 0
		case Py_GT:
			cmp = result > 0
		case Py_GE:
			cmp = result >= 0
		default:
			return NULL /* cannot happen */
		}
		return PyBool_FromLong(cmp)
	}

	/* Search for the first index where items are different */
	k = 1
	for i = 0; i < va.ob_size && i < wa.ob_size; i++ {
		vi = getarrayitem(ts, v, i)
		if vi.IsNULL() {
			return NULL
		}
		wi = getarrayitem(ts, w, i)
		if wi.IsNULL() {
			return NULL
		}
		k = richCompareNewItem(ts, vi, wi)
		if k == 0 {
			break /* Keeping vi and wi alive! */
		}
		if k < 0 {
			return NULL
		}
	}

	// orochi: C's label compare_sizes is inside the block of if (k),
	// where Go cannot jump: the block follows the label.
	if k != 0 {
		goto compare_sizes
	}

	/* We have an item that differs.  First, shortcuts for EQ/NE */
	if op == Py_EQ {
		res = Py_False
	} else if op == Py_NE {
		res = Py_True
	} else {
		/* Compare the final item again using the proper operator */
		res = PyObject_RichCompare(ts, vi, wi, op)
	}
	return res

compare_sizes:
	/* No more items to compare -- compare sizes */
	vs = va.ob_size
	ws = wa.ob_size
	switch op {
	case Py_LT:
		cmp = vs < ws
	case Py_LE:
		cmp = vs <= ws
	/* If the lengths were not equal,
	   the earlier fast-path check would have caught that. */
	case Py_EQ:
		cmp = true
	case Py_NE:
		cmp = false
	case Py_GT:
		cmp = vs > ws
	case Py_GE:
		cmp = vs >= ws
	default:
		return NULL /* cannot happen */
	}
	if cmp {
		res = Py_True
	} else {
		res = Py_False
	}
	return res
}

func array_length(ts *ThreadState, op Value) int {
	return arrayobject_CAST(op).ob_size
}

func array_item(ts *ThreadState, op Value, i int) Value {
	if i < 0 || i >= arrayobject_CAST(op).ob_size {
		PyErr_SetString(ts, PyExc_IndexError, "array index out of range")
		return NULL
	}
	return getarrayitem(ts, op, i)
}

func array_slice(ts *ThreadState, a *arrayobject, ilow, ihigh int) Value {
	state := find_array_state_by_type(ts, a.ObType)
	var np *arrayobject

	if ilow < 0 {
		ilow = 0
	} else if ilow > a.ob_size {
		ilow = a.ob_size
	}
	if ihigh < 0 {
		ihigh = 0
	}
	if ihigh < ilow {
		ihigh = ilow
	} else if ihigh > a.ob_size {
		ihigh = a.ob_size
	}
	result := newarrayobject(ts, state.ArrayType, ihigh-ilow, a.ob_descr)
	if result.IsNULL() {
		return NULL
	}
	np = arrayobject_CAST(result)
	if ihigh > ilow {
		itemsize := a.ob_descr.itemsize
		copy(np.ob_item, a.ob_item[ilow*itemsize:ihigh*itemsize])
	}
	return result
}

/*[clinic input]
array.array.clear

Remove all items from the array.
[clinic start generated code]*/

func array_array_clear_impl(ts *ThreadState, self *arrayobject) Value {
	if array_resize(ts, self, 0) == -1 {
		return NULL
	}
	return Py_None
}

/*[clinic input]
array.array.__copy__

Return a copy of the array.
[clinic start generated code]*/

func array_array___copy___impl(ts *ThreadState, self *arrayobject) Value {
	return array_slice(ts, self, 0, self.ob_size)
}

/*[clinic input]
array.array.__deepcopy__

    unused: object
    /

Return a copy of the array.
[clinic start generated code]*/

func array_array___deepcopy___impl(ts *ThreadState, self *arrayobject, unused Value) Value {
	return array_array___copy___impl(ts, self)
}

func array_concat(ts *ThreadState, op, bb Value) Value {
	a := arrayobject_CAST(op)
	state := find_array_state_by_type(ts, a.ObType)
	var size int
	var np *arrayobject
	if !array_Check(bb, state) {
		PyErr_Format(ts, PyExc_TypeError,
			"can only append array (not \"%.200s\") to array",
			Py_TYPE(bb).TpName)
		return NULL
	}
	b := arrayobject_CAST(bb) // #define b ((arrayobject *)bb)
	if a.ob_descr != b.ob_descr {
		PyErr_BadArgument(ts)
		return NULL
	}
	if a.ob_size > maxSsize-b.ob_size {
		return PyErr_NoMemory(ts)
	}
	size = a.ob_size + b.ob_size
	result := newarrayobject(ts, state.ArrayType, size, a.ob_descr)
	if result.IsNULL() {
		return NULL
	}
	np = arrayobject_CAST(result)
	if a.ob_size > 0 {
		copy(np.ob_item, a.ob_item[:a.ob_size*a.ob_descr.itemsize])
	}
	if b.ob_size > 0 {
		copy(np.ob_item[a.ob_size*a.ob_descr.itemsize:],
			b.ob_item[:b.ob_size*b.ob_descr.itemsize])
	}
	return result
}

func array_repeat(ts *ThreadState, op Value, n int) Value {
	a := arrayobject_CAST(op)
	state := find_array_state_by_type(ts, a.ObType)

	if n < 0 {
		n = 0
	}
	array_length := a.ob_size
	if (array_length != 0) && (n > maxSsize/array_length) {
		return PyErr_NoMemory(ts)
	}
	size := array_length * n
	result := newarrayobject(ts, state.ArrayType, size, a.ob_descr)
	if result.IsNULL() {
		return NULL
	}
	np := arrayobject_CAST(result)
	if size == 0 {
		return result
	}

	oldbytes := array_length * a.ob_descr.itemsize
	newbytes := oldbytes * n
	_PyBytes_Repeat(np.ob_item, newbytes, a.ob_item, oldbytes)

	return result
}

func array_del_slice(ts *ThreadState, a *arrayobject, ilow, ihigh int) int {
	var item []byte
	var d int /* Change in size */
	if ilow < 0 {
		ilow = 0
	} else if ilow > a.ob_size {
		ilow = a.ob_size
	}
	if ihigh < 0 {
		ihigh = 0
	}
	if ihigh < ilow {
		ihigh = ilow
	} else if ihigh > a.ob_size {
		ihigh = a.ob_size
	}
	item = a.ob_item
	d = ihigh - ilow
	/* Issue #4509: If the array has exported buffers and the slice
	   assignment would change the size of the array, fail early to make
	   sure we don't modify it. */
	if d != 0 && array_exporting(ts, a) {
		PyErr_SetString(ts, PyExc_BufferError,
			"cannot resize an array that is exporting buffers")
		return -1
	}
	if d > 0 { /* Delete d items */
		itemsize := a.ob_descr.itemsize
		copy(item[(ihigh-d)*itemsize:],
			item[ihigh*itemsize:a.ob_size*itemsize])
		if array_resize(ts, a, a.ob_size-d) == -1 {
			return -1
		}
	}
	return 0
}

func array_ass_item(ts *ThreadState, op Value, i int, v Value) int {
	a := arrayobject_CAST(op)
	if i < 0 || i >= a.ob_size {
		PyErr_SetString(ts, PyExc_IndexError,
			"array assignment index out of range")
		return -1
	}
	if v.IsNULL() {
		return array_del_slice(ts, a, i, i+1)
	}
	return a.ob_descr.setitem(ts, a, i, v)
}

func setarrayitem(ts *ThreadState, a Value, i int, v Value) int {
	return array_ass_item(ts, a, i, v)
}

func array_iter_extend(ts *ThreadState, self *arrayobject, bb Value) int {
	var it, v Value

	it = PyObject_GetIter(ts, bb)
	if it.IsNULL() {
		return -1
	}

	for v = PyIter_Next(ts, it); !v.IsNULL(); v = PyIter_Next(ts, it) {
		if self.ob_size&1023 == 0 && container_check_growth(ts, self.ob_size) != 0 {
			return -1
		}
		if array_ins1(ts, self, self.ob_size, v) != 0 {
			return -1
		}
	}
	if PyErr_Occurred(ts) != nil {
		return -1
	}
	return 0
}

func array_do_extend(ts *ThreadState, state *array_state, self *arrayobject, bb Value) int {
	if self.ob_size >= growthCheckSize && _PyIter_CheckBounds(ts, 0) != 0 {
		return -1
	}
	var size, oldsize, bbsize int

	if !array_Check(bb, state) {
		return array_iter_extend(ts, self, bb)
	}
	b := arrayobject_CAST(bb) // #define b ((arrayobject *)bb)
	if self.ob_descr != b.ob_descr {
		PyErr_SetString(ts, PyExc_TypeError,
			"can only extend with array of same kind")
		return -1
	}
	if (self.ob_size > maxSsize-b.ob_size) ||
		((self.ob_size + b.ob_size) > maxSsize/self.ob_descr.itemsize) {
		PyErr_NoMemory(ts)
		return -1
	}
	oldsize = self.ob_size
	/* Get the size of bb before resizing the array since bb could be self. */
	bbsize = b.ob_size
	size = oldsize + b.ob_size
	if array_resize(ts, self, size) == -1 {
		return -1
	}
	if bbsize > 0 {
		copy(self.ob_item[oldsize*self.ob_descr.itemsize:],
			b.ob_item[:bbsize*b.ob_descr.itemsize])
	}

	return 0
}

func array_inplace_concat(ts *ThreadState, op, bb Value) Value {
	self := arrayobject_CAST(op)
	state := find_array_state_by_type(ts, self.ObType)

	if !array_Check(bb, state) {
		PyErr_Format(ts, PyExc_TypeError,
			"can only extend array with array (not \"%.200s\")",
			Py_TYPE(bb).TpName)
		return NULL
	}
	if array_do_extend(ts, state, self, bb) == -1 {
		return NULL
	}
	return op // Py_NewRef(self)
}

func array_inplace_repeat(ts *ThreadState, op Value, n int) Value {
	self := arrayobject_CAST(op)
	array_size := self.ob_size

	if array_size > 0 && n != 1 {
		if n < 0 {
			n = 0
		}
		if (self.ob_descr.itemsize != 0) &&
			(array_size > maxSsize/self.ob_descr.itemsize) {
			return PyErr_NoMemory(ts)
		}
		size := array_size * self.ob_descr.itemsize
		if n > 0 && size > maxSsize/n {
			return PyErr_NoMemory(ts)
		}
		if array_resize(ts, self, n*array_size) == -1 {
			return NULL
		}

		_PyBytes_Repeat(self.ob_item, n*size, self.ob_item, size)
	}
	return op // Py_NewRef(self)
}

func ins(ts *ThreadState, self *arrayobject, where int, v Value) Value {
	if array_ins1(ts, self, where, v) != 0 {
		return NULL
	}
	return Py_None
}

/*[clinic input]
array.array.count

    v: object
    /

Return number of occurrences of v in the array.
[clinic start generated code]*/

func array_array_count_impl(ts *ThreadState, self *arrayobject, v Value) Value {
	count := 0
	var i int

	for i = 0; i < self.ob_size; i++ {
		var selfi Value
		var cmp int

		selfi = getarrayitem(ts, valueOf(self), i)
		if selfi.IsNULL() {
			return NULL
		}
		cmp = richCompareNewItem(ts, selfi, v)
		if cmp > 0 {
			count++
		} else if cmp < 0 {
			return NULL
		}
	}
	return PyLong_FromSsize_t(count)
}

/*[clinic input]
array.array.index

    v: object
    start: slice_index(accept={int}) = 0
    stop: slice_index(accept={int}, c_default="PY_SSIZE_T_MAX") = sys.maxsize
    /

Return index of first occurrence of v in the array.

Raise ValueError if the value is not present.
[clinic start generated code]*/

func array_array_index_impl(ts *ThreadState, self *arrayobject, v Value, start, stop int) Value {
	if start < 0 {
		start += self.ob_size
		if start < 0 {
			start = 0
		}
	}
	if stop < 0 {
		stop += self.ob_size
	}
	// Use Py_SIZE() for every iteration in case the array is mutated
	// during PyObject_RichCompareBool()
	for i := start; i < stop && i < self.ob_size; i++ {
		var selfi Value
		var cmp int

		selfi = getarrayitem(ts, valueOf(self), i)
		if selfi.IsNULL() {
			return NULL
		}
		cmp = richCompareNewItem(ts, selfi, v)
		if cmp > 0 {
			return PyLong_FromSsize_t(i)
		} else if cmp < 0 {
			return NULL
		}
	}
	PyErr_SetString(ts, PyExc_ValueError, "array.index(x): x not in array")
	return NULL
}

func array_contains(ts *ThreadState, self, v Value) int {
	var i int
	var cmp int

	for i, cmp = 0, 0; cmp == 0 && i < arrayobject_CAST(self).ob_size; i++ {
		selfi := getarrayitem(ts, self, i)
		if selfi.IsNULL() {
			return -1
		}
		cmp = richCompareNewItem(ts, selfi, v)
	}
	return cmp
}

/*[clinic input]
array.array.remove

    v: object
    /

Remove the first occurrence of v in the array.
[clinic start generated code]*/

func array_array_remove_impl(ts *ThreadState, self *arrayobject, v Value) Value {
	var i int

	for i = 0; i < self.ob_size; i++ {
		var selfi Value
		var cmp int

		selfi = getarrayitem(ts, valueOf(self), i)
		if selfi.IsNULL() {
			return NULL
		}
		cmp = richCompareNewItem(ts, selfi, v)
		if cmp > 0 {
			if array_del_slice(ts, self, i, i+1) != 0 {
				return NULL
			}
			return Py_None
		} else if cmp < 0 {
			return NULL
		}
	}
	PyErr_SetString(ts, PyExc_ValueError, "array.remove(x): x not in array")
	return NULL
}

/*[clinic input]
array.array.pop

    i: Py_ssize_t = -1
    /

Return the i-th element and delete it from the array.

i defaults to -1.
[clinic start generated code]*/

func array_array_pop_impl(ts *ThreadState, self *arrayobject, i int) Value {
	var v Value

	if self.ob_size == 0 {
		/* Special-case most common failure cause */
		PyErr_SetString(ts, PyExc_IndexError, "pop from empty array")
		return NULL
	}
	if i < 0 {
		i += self.ob_size
	}
	if i < 0 || i >= self.ob_size {
		PyErr_SetString(ts, PyExc_IndexError, "pop index out of range")
		return NULL
	}
	v = getarrayitem(ts, valueOf(self), i)
	if v.IsNULL() {
		return NULL
	}
	if array_del_slice(ts, self, i, i+1) != 0 {
		return NULL
	}
	return v
}

/*[clinic input]
array.array.extend

    cls: defining_class
    bb: object
    /

Append items to the end of the array.
[clinic start generated code]*/

func array_array_extend_impl(ts *ThreadState, self *arrayobject, cls *TypeObject, bb Value) Value {
	state := get_array_state_by_class(ts, cls)

	if array_do_extend(ts, state, self, bb) == -1 {
		return NULL
	}
	return Py_None
}

/*[clinic input]
array.array.insert

    i: Py_ssize_t
    v: object
    /

Insert a new item v into the array before position i.
[clinic start generated code]*/

func array_array_insert_impl(ts *ThreadState, self *arrayobject, i int, v Value) Value {
	if container_check_growth(ts, self.ob_size) != 0 {
		return NULL
	}
	return ins(ts, self, i, v)
}

/*[clinic input]
array.array.buffer_info

Return a tuple (address, length) giving the current memory address and the length in items of the buffer used to hold array's contents.

The length should be multiplied by the itemsize attribute to
calculate the buffer length in bytes.
[clinic start generated code]*/

func array_array_buffer_info_impl(ts *ThreadState, self *arrayobject) Value {
	var retval *TupleObject
	var v Value

	retval = PyTuple_New(2)

	// PyLong_FromVoidPtr(self->ob_item); orochi: see the header.
	v = PyLong_FromUnsignedLong(uint64(uintptr(unsafe.Pointer(unsafe.SliceData(self.ob_item)))))
	retval.ObItem[0] = v // PyTuple_SET_ITEM

	v = PyLong_FromSsize_t(self.ob_size)
	retval.ObItem[1] = v // PyTuple_SET_ITEM

	return retval.value()
}

/*[clinic input]
array.array.append

    v: object
    /

Append new value v to the end of the array.
[clinic start generated code]*/

func array_array_append_impl(ts *ThreadState, self *arrayobject, v Value) Value {
	if self.ob_size&1023 == 0 && container_check_growth(ts, self.ob_size) != 0 {
		return NULL
	}
	return ins(ts, self, self.ob_size, v)
}

/*[clinic input]
array.array.byteswap

Byteswap all items of the array.

If the items in the array are not 1, 2, 4, 8 or 16 bytes in size,
RuntimeError is raised.  Note, that for complex types the order of
components (the real part, followed by imaginary part) is preserved.
[clinic start generated code]*/

// array_array_byteswap_impl byteswaps the items. orochi: C's pointer p
// is the slice p, which the loops advance by an item; their condition
// --i >= 0 counts i down from Py_SIZE(self) - 1.
func array_array_byteswap_impl(ts *ThreadState, self *arrayobject) Value {
	var p []byte
	var i int

	switch self.ob_descr.itemsize {
	case 1:
	case 2:
		for p, i = self.ob_item, self.ob_size-1; i >= 0; p, i = p[2:], i-1 {
			p0 := p[0]
			p[0] = p[1]
			p[1] = p0
		}
	case 4:
		for p, i = self.ob_item, self.ob_size-1; i >= 0; p, i = p[4:], i-1 {
			p0 := p[0]
			p1 := p[1]
			p[0] = p[3]
			p[1] = p[2]
			p[2] = p1
			p[3] = p0
		}
	case 8:
		if self.ob_descr.typecode != "Zf" {
			for p, i = self.ob_item, self.ob_size-1; i >= 0; p, i = p[8:], i-1 {
				p0 := p[0]
				p1 := p[1]
				p2 := p[2]
				p3 := p[3]
				p[0] = p[7]
				p[1] = p[6]
				p[2] = p[5]
				p[3] = p[4]
				p[4] = p3
				p[5] = p2
				p[6] = p1
				p[7] = p0
			}
		} else {
			for p, i = self.ob_item, self.ob_size-1; i >= 0; p, i = p[8:], i-1 {
				t0 := p[0]
				t1 := p[1]
				p[0] = p[3]
				p[1] = p[2]
				p[2] = t1
				p[3] = t0
				t0 = p[4]
				t1 = p[5]
				p[4] = p[7]
				p[5] = p[6]
				p[6] = t1
				p[7] = t0
			}
		}
	case 16:
		// assert: the typecode is "Zd"
		for p, i = self.ob_item, self.ob_size-1; i >= 0; p, i = p[16:], i-1 {
			t0 := p[0]
			t1 := p[1]
			t2 := p[2]
			t3 := p[3]
			p[0] = p[7]
			p[1] = p[6]
			p[2] = p[5]
			p[3] = p[4]
			p[4] = t3
			p[5] = t2
			p[6] = t1
			p[7] = t0
			t0 = p[8]
			t1 = p[9]
			t2 = p[10]
			t3 = p[11]
			p[8] = p[15]
			p[9] = p[14]
			p[10] = p[13]
			p[11] = p[12]
			p[12] = t3
			p[13] = t2
			p[14] = t1
			p[15] = t0
		}
	default:
		PyErr_SetString(ts, PyExc_RuntimeError,
			"don't know how to byteswap this array type")
		return NULL
	}
	return Py_None
}

/*[clinic input]
array.array.reverse

Reverse the order of the items in the array.
[clinic start generated code]*/

// array_array_reverse_impl reverses the items. orochi: C's pointers p
// and q are offsets in ob_item.
func array_array_reverse_impl(ts *ThreadState, self *arrayobject) Value {
	itemsize := self.ob_descr.itemsize
	var p, q int
	/* little buffer to hold items while swapping */
	var tmp [256]byte /* 8 is probably enough -- but why skimp */

	if self.ob_size > 1 {
		for p, q = 0, (self.ob_size-1)*itemsize; p < q; p, q = p+itemsize, q-itemsize {
			/* memory areas guaranteed disjoint, so memcpy
			 * is safe (& memmove may be slower).
			 */
			copy(tmp[:itemsize], self.ob_item[p:p+itemsize])
			copy(self.ob_item[p:p+itemsize], self.ob_item[q:q+itemsize])
			copy(self.ob_item[q:q+itemsize], tmp[:itemsize])
		}
	}

	return Py_None
}

/*[clinic input]
array.array.fromfile

    cls: defining_class
    f: object
    n: Py_ssize_t
    /

Read n objects from the file object f and append them to the end of the array.
[clinic start generated code]*/

func array_array_fromfile_impl(ts *ThreadState, self *arrayobject, cls *TypeObject, f Value,
	n int) Value {
	var b, res Value
	itemsize := self.ob_descr.itemsize
	var nbytes int
	var not_enough_bytes bool

	if n > maxSsize/itemsize {
		PyErr_NoMemory(ts)
		return NULL
	}

	state := get_array_state_by_class(ts, cls)

	nbytes = n * itemsize

	b = PyObject_CallMethodOneArg(ts, f, state.str_read, PyLong_FromSsize_t(nbytes)) // _PyObject_CallMethod(f, state->str_read, "n", nbytes)
	if b.IsNULL() {
		return NULL
	}

	if !PyBytes_Check(b) {
		PyErr_SetString(ts, PyExc_TypeError,
			"read() didn't return bytes")
		return NULL
	}

	not_enough_bytes = (PyBytes_GET_SIZE(b) != nbytes)

	res = array_array_frombytes(ts, valueOf(self), b)
	if res.IsNULL() {
		return NULL
	}

	if not_enough_bytes {
		PyErr_SetString(ts, PyExc_EOFError,
			"read() didn't return enough bytes")
		return NULL
	}

	return res
}

/*[clinic input]
array.array.tofile

    cls: defining_class
    f: object
    /

Write all items (as machine values) to the file object f.
[clinic start generated code]*/

// array_array_tofile_impl writes the items to f. orochi: C reads
// self->ob_item again for each block, which a write() that resizes the
// array frees (undefined behavior); the blocks are read from the memory
// the items had when tofile began, which Go keeps alive.
func array_array_tofile_impl(ts *ThreadState, self *arrayobject, cls *TypeObject, f Value) Value {
	nbytes := self.ob_size * self.ob_descr.itemsize
	/* Write 64K blocks at a time */
	/* XXX Make the block size settable */
	BLOCKSIZE := 64 * 1024
	nblocks := (nbytes + BLOCKSIZE - 1) / BLOCKSIZE
	var i int
	var state *array_state
	items := self.ob_item

	if self.ob_size == 0 {
		goto done
	}

	state = get_array_state_by_class(ts, cls)

	for i = 0; i < nblocks; i++ {
		ptr := i * BLOCKSIZE // self->ob_item + i*BLOCKSIZE
		size := BLOCKSIZE
		var bytes, res Value

		if i*BLOCKSIZE+size > nbytes {
			size = nbytes - i*BLOCKSIZE
		}
		bytes = bytesCopy(items[ptr : ptr+size]) // PyBytes_FromStringAndSize(ptr, size)
		res = PyObject_CallMethodOneArg(ts, f, state.str_write, bytes)
		if res.IsNULL() {
			return NULL
		}
	}

done:
	return Py_None
}

/*[clinic input]
array.array.fromlist

    list: object
    /

Append items to array from list.
[clinic start generated code]*/

func array_array_fromlist_impl(ts *ThreadState, self *arrayobject, list Value) Value {
	if container_check_growth(ts, self.ob_size) != 0 {
		return NULL
	}
	var n int

	if !PyList_Check(list) {
		PyErr_SetString(ts, PyExc_TypeError, "arg must be list")
		return NULL
	}
	n = PyList_Size(ts, list)
	if n > 0 {
		var i, old_size int
		old_size = self.ob_size
		if array_resize(ts, self, old_size+n) == -1 {
			return NULL
		}
		for i = 0; i < n; i++ {
			v := PyList_GET_ITEM(asList(list), i)
			if self.ob_descr.setitem(ts, self,
				self.ob_size-n+i, v) != 0 {
				array_resize(ts, self, old_size)
				return NULL
			}
			if n != PyList_GET_SIZE(asList(list)) {
				PyErr_SetString(ts, PyExc_RuntimeError,
					"list changed size during iteration")
				array_resize(ts, self, old_size)
				return NULL
			}
		}
	}
	return Py_None
}

/*[clinic input]
array.array.tolist

Convert array to an ordinary list with the same items.
[clinic start generated code]*/

func array_array_tolist_impl(ts *ThreadState, self *arrayobject) Value {
	list := PyList_New(self.ob_size)
	var i int

	if list == nil {
		return NULL
	}
	for i = 0; i < self.ob_size; i++ {
		v := getarrayitem(ts, valueOf(self), i)
		if v.IsNULL() {
			goto error
		}
		PyList_SET_ITEM(list, i, v)
	}
	return list.value()

error:
	return NULL
}

func frombytes(ts *ThreadState, self *arrayobject, buffer *Py_buffer) Value {
	if self.ob_size >= growthCheckSize && _PyIter_CheckBounds(ts, 0) != 0 {
		PyBuffer_Release(ts, buffer)
		return NULL
	}
	itemsize := self.ob_descr.itemsize
	var n int
	if buffer.Itemsize != 1 {
		PyBuffer_Release(ts, buffer)
		PyErr_SetString(ts, PyExc_TypeError, "a bytes-like object is required")
		return NULL
	}
	n = buffer.Len
	if n%itemsize != 0 {
		PyBuffer_Release(ts, buffer)
		PyErr_SetString(ts, PyExc_ValueError,
			"bytes length not a multiple of item size")
		return NULL
	}
	n = n / itemsize
	if n > 0 {
		old_size := self.ob_size
		if (n > maxSsize-old_size) ||
			((old_size + n) > maxSsize/itemsize) {
			PyBuffer_Release(ts, buffer)
			return PyErr_NoMemory(ts)
		}
		if array_resize(ts, self, old_size+n) == -1 {
			PyBuffer_Release(ts, buffer)
			return NULL
		}
		copy(self.ob_item[old_size*itemsize:],
			buffer.Buf[:n*itemsize])
	}
	PyBuffer_Release(ts, buffer)
	return Py_None
}

/*[clinic input]
array.array.frombytes

    buffer: Py_buffer
    /

Appends items from the string, interpreting it as an array of machine values, as if it had been read from a file using the fromfile() method.
[clinic start generated code]*/

func array_array_frombytes_impl(ts *ThreadState, self *arrayobject, buffer *Py_buffer) Value {
	return frombytes(ts, self, buffer)
}

/*[clinic input]
array.array.tobytes

Convert the array to an array of machine values and return the bytes representation.
[clinic start generated code]*/

func array_array_tobytes_impl(ts *ThreadState, self *arrayobject) Value {
	if self.ob_size <= maxSsize/self.ob_descr.itemsize {
		return bytesCopy(self.ob_item[:self.ob_size*self.ob_descr.itemsize]) // PyBytes_FromStringAndSize
	} else {
		return PyErr_NoMemory(ts)
	}
}

/*[clinic input]
array.array.fromunicode

    ustr: unicode
    /

Extends this array with data from the unicode string ustr.

The array must be a unicode type array; otherwise a ValueError is
raised.  Use array.frombytes(ustr.encode(...)) to append Unicode
data to an array of some other type.
[clinic start generated code]*/

func array_array_fromunicode_impl(ts *ThreadState, self *arrayobject, ustr Value) Value {
	if container_check_growth(ts, self.ob_size) != 0 {
		return NULL
	}
	typecode := self.ob_descr.typecode
	if typecode != "u" && typecode != "w" {
		PyErr_SetString(ts, PyExc_ValueError,
			"fromunicode() may only be called on "+
				"unicode type arrays ('u' or 'w')")
		return NULL
	}

	if typecode == "u" {
		ustr_length := array_PyUnicode_AsWideChar(ts, ustr, nil, 0)
		// assert(ustr_length > 0);
		if ustr_length > 1 {
			ustr_length-- /* trim trailing NUL character */
			old_size := self.ob_size
			if array_resize(ts, self, old_size+ustr_length) == -1 {
				return NULL
			}

			// must not fail
			array_PyUnicode_AsWideChar(
				ts, ustr, self.ob_item[old_size*array_SIZEOF_WCHAR_T:], ustr_length)
		}
	} else { // typecode == 'w'
		ustr_length := PyUnicode_GET_LENGTH(asStr(ustr)) // PyUnicode_GetLength(ustr)
		old_size := self.ob_size
		new_size := old_size + ustr_length

		if new_size < 0 || uint(new_size) > uint(maxSsize)/4 { // sizeof(Py_UCS4)
			return PyErr_NoMemory(ts)
		}
		if array_resize(ts, self, new_size) == -1 {
			return NULL
		}

		// must not fail
		var target []uint32 // ((Py_UCS4*)self->ob_item) + old_size
		if self.ob_item != nil {
			target = array_items[uint32](self.ob_item)[old_size:new_size]
		}
		u := PyUnicode_AsUCS4(ts, ustr, target, 0)
		_ = u // assert(u != NULL); (void)u; // Suppress unused_variable warning.
	}

	return Py_None
}

/*[clinic input]
array.array.tounicode

Extends this array with data from the unicode string ustr.

Convert the array to a unicode string.  The array must be a unicode
type array; otherwise a ValueError is raised.  Use
array.tobytes().decode() to obtain a unicode string from an array of
some other type.
[clinic start generated code]*/

func array_array_tounicode_impl(ts *ThreadState, self *arrayobject) Value {
	typecode := self.ob_descr.typecode
	if typecode != "u" && typecode != "w" {
		PyErr_SetString(ts, PyExc_ValueError,
			"tounicode() may only be called on unicode type arrays ('u' or 'w')")
		return NULL
	}
	if typecode == "u" {
		return array_PyUnicode_FromWideChar(ts, self.ob_item, self.ob_size)
	} else { // typecode == 'w'
		byteorder := 0 // native byteorder
		return PyUnicode_DecodeUTF32(ts, string(self.ob_item[:self.ob_size*4]),
			cstring{}, &byteorder)
	}
}

/*[clinic input]
array.array.__sizeof__

Size of the array in memory, in bytes.
[clinic start generated code]*/

func array_array___sizeof___impl(ts *ThreadState, self *arrayobject) Value {
	res := uint(self.ObType.TpBasicsize) // _PyObject_SIZE(Py_TYPE(self))
	res += uint(self.allocated) * uint(self.ob_descr.itemsize)
	return PyLong_FromSize_t(res)
}

/*********************** Pickling support ************************/

type mformatdescr struct {
	size          uint
	is_signed     int
	is_big_endian int
}

var mformat_descriptors = [...]mformatdescr{
	{1, 0, 0},  /* 0: UNSIGNED_INT8 */
	{1, 1, 0},  /* 1: SIGNED_INT8 */
	{2, 0, 0},  /* 2: UNSIGNED_INT16_LE */
	{2, 0, 1},  /* 3: UNSIGNED_INT16_BE */
	{2, 1, 0},  /* 4: SIGNED_INT16_LE */
	{2, 1, 1},  /* 5: SIGNED_INT16_BE */
	{4, 0, 0},  /* 6: UNSIGNED_INT32_LE */
	{4, 0, 1},  /* 7: UNSIGNED_INT32_BE */
	{4, 1, 0},  /* 8: SIGNED_INT32_LE */
	{4, 1, 1},  /* 9: SIGNED_INT32_BE */
	{8, 0, 0},  /* 10: UNSIGNED_INT64_LE */
	{8, 0, 1},  /* 11: UNSIGNED_INT64_BE */
	{8, 1, 0},  /* 12: SIGNED_INT64_LE */
	{8, 1, 1},  /* 13: SIGNED_INT64_BE */
	{4, 0, 0},  /* 14: IEEE_754_FLOAT_LE */
	{4, 0, 1},  /* 15: IEEE_754_FLOAT_BE */
	{8, 0, 0},  /* 16: IEEE_754_DOUBLE_LE */
	{8, 0, 1},  /* 17: IEEE_754_DOUBLE_BE */
	{4, 0, 0},  /* 18: UTF16_LE */
	{4, 0, 1},  /* 19: UTF16_BE */
	{8, 0, 0},  /* 20: UTF32_LE */
	{8, 0, 1},  /* 21: UTF32_BE */
	{8, 0, 0},  /* 22: IEEE_754_FLOAT_COMPLEX_LE */
	{8, 0, 1},  /* 23: IEEE_754_FLOAT_COMPLEX_BE */
	{16, 0, 0}, /* 24: IEEE_754_DOUBLE_COMPLEX_LE */
	{16, 0, 1}, /* 25: IEEE_754_DOUBLE_COMPLEX_BE */
	{2, 0, 0},  /* 26: IEEE_754_FLOAT16_LE */
	{2, 0, 1},  /* 27: IEEE_754_FLOAT16_BE */
}

// typecode_to_mformat_code is used to find the machine format of a given
// array type code (Internal). This returns UNKNOWN_FORMAT when the
// machine format cannot be found.
func typecode_to_mformat_code(typecode string) machine_format_code {
	is_big_endian := 1 - PY_LITTLE_ENDIAN // PY_BIG_ENDIAN
	_PY_FLOAT_BIG_ENDIAN := is_big_endian // orochi: Go's floats are IEEE 754

	var intsize uint
	var is_signed int

	switch typecode[0] {
	case 'b':
		return SIGNED_INT8
	case 'B':
		return UNSIGNED_INT8

	case 'u':
		if array_SIZEOF_WCHAR_T == 2 {
			return UTF16_LE + is_big_endian
		}
		if array_SIZEOF_WCHAR_T == 4 {
			return UTF32_LE + is_big_endian
		}
		return UNKNOWN_FORMAT

	case 'w':
		return UTF32_LE + is_big_endian

	case 'e':
		if _PY_FLOAT_BIG_ENDIAN != 0 {
			return IEEE_754_FLOAT16_BE
		}
		return IEEE_754_FLOAT16_LE

	case 'f':
		if _PY_FLOAT_BIG_ENDIAN != 0 {
			return IEEE_754_FLOAT_BE
		}
		return IEEE_754_FLOAT_LE

	case 'd':
		if _PY_FLOAT_BIG_ENDIAN != 0 {
			return IEEE_754_DOUBLE_BE
		}
		return IEEE_754_DOUBLE_LE

	case 'Z':
		switch typecode[1] {
		case 'f':
			if _PY_FLOAT_BIG_ENDIAN != 0 {
				return IEEE_754_FLOAT_COMPLEX_BE
			}
			return IEEE_754_FLOAT_COMPLEX_LE

		case 'd':
			if _PY_FLOAT_BIG_ENDIAN != 0 {
				return IEEE_754_DOUBLE_COMPLEX_BE
			}
			return IEEE_754_DOUBLE_COMPLEX_LE

		default:
			return UNKNOWN_FORMAT
		}

	/* Integers */
	case 'h':
		intsize = 2 // sizeof(short)
		is_signed = 1
	case 'H':
		intsize = 2 // sizeof(short)
		is_signed = 0
	case 'i':
		intsize = 4 // sizeof(int)
		is_signed = 1
	case 'I':
		intsize = 4 // sizeof(int)
		is_signed = 0
	case 'l':
		intsize = uint(array_SIZEOF_LONG) // sizeof(long)
		is_signed = 1
	case 'L':
		intsize = uint(array_SIZEOF_LONG) // sizeof(long)
		is_signed = 0
	case 'q':
		intsize = 8 // sizeof(long long)
		is_signed = 1
	case 'Q':
		intsize = 8 // sizeof(long long)
		is_signed = 0
	default:
		return UNKNOWN_FORMAT
	}
	switch intsize {
	case 2:
		return UNSIGNED_INT16_LE + is_big_endian + (2 * is_signed)
	case 4:
		return UNSIGNED_INT32_LE + is_big_endian + (2 * is_signed)
	case 8:
		return UNSIGNED_INT64_LE + is_big_endian + (2 * is_signed)
	default:
		return UNKNOWN_FORMAT
	}
}

// make_array wraps the array constructor--i.e., array_new()--to allow the
// creation of array objects from C code without having to deal directly
// the tuple argument of array_new() (Internal). The typecode argument is
// a string, like "i" or "f" for example, representing
// an array type code. The items argument is a bytes or a list object from
// which contains the initial value of the array.
//
// On success, this functions returns the array object created. Otherwise,
// NULL is returned to indicate a failure.
func make_array(ts *ThreadState, arraytype *TypeObject, typecode string, items Value) Value {
	var new_args *TupleObject
	var array_obj Value
	var typecode_obj Value

	typecode_obj = PyUnicode_FromString(typecode)
	if typecode_obj.IsNULL() {
		return NULL
	}

	new_args = PyTuple_New(2)
	new_args.ObItem[0] = typecode_obj // PyTuple_SET_ITEM
	new_args.ObItem[1] = items        // PyTuple_SET_ITEM(new_args, 1, Py_NewRef(items))

	array_obj = array_new(ts, arraytype, new_args, nil)
	if array_obj.IsNULL() {
		return NULL
	}

	return array_obj
}

/*
 * This functions is a special constructor used when unpickling an array. It
 * provides a portable way to rebuild an array from its memory representation.
 */
/*[clinic input]
array._array_reconstructor

    arraytype: object(type="PyTypeObject *")
    typecode: str
    mformat_code: int(type="enum machine_format_code")
    items: object
    /

Internal. Used for pickling support.
[clinic start generated code]*/

// array__array_reconstructor_impl rebuilds an array. orochi: arraytype is
// the object that C casts to PyTypeObject *, which may be anything.
func array__array_reconstructor_impl(ts *ThreadState, module Value, arraytype Value,
	typecode string,
	mformat_code machine_format_code,
	items Value) Value {
	state := get_array_state(module)
	var converted_items Value
	var result Value
	var descr *arraydescr

	if !PyType_Check(arraytype) {
		PyErr_Format(ts, PyExc_TypeError,
			"first argument must be a type object, not %.200s",
			Py_TYPE(arraytype).TpName)
		return NULL
	}
	if !PyType_IsSubtype(asType(arraytype), state.ArrayType) {
		PyErr_Format(ts, PyExc_TypeError,
			"%.200s is not a subtype of %.200s",
			asType(arraytype).TpName, state.ArrayType.TpName)
		return NULL
	}
	for descr = &descriptors[0]; descr.typecode != ""; descr = array_next_descr(descr) {
		if descr.typecode == typecode {
			break
		}
	}
	if descr.typecode == "" {
		PyErr_SetString(ts, PyExc_ValueError,
			"second argument must be a valid type code")
		return NULL
	}
	if mformat_code < MACHINE_FORMAT_CODE_MIN ||
		mformat_code > MACHINE_FORMAT_CODE_MAX {
		PyErr_SetString(ts, PyExc_ValueError,
			"third argument must be a valid machine format code.")
		return NULL
	}
	if !PyBytes_Check(items) {
		PyErr_Format(ts, PyExc_TypeError,
			"fourth argument should be bytes, not %.200s",
			Py_TYPE(items).TpName)
		return NULL
	}

	/* Fast path: No decoding has to be done. */
	if mformat_code == typecode_to_mformat_code(typecode) ||
		mformat_code == UNKNOWN_FORMAT {
		return make_array(ts, asType(arraytype), typecode, items)
	}

	/* Slow path: Decode the byte string according to the given machine
	 * format code. This occurs when the computer unpickling the array
	 * object is architecturally different from the one that pickled the
	 * array.
	 */
	if uint(PyBytes_GET_SIZE(items))%mformat_descriptors[mformat_code].size != 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"string length not a multiple of item size")
		return NULL
	}
	switch mformat_code {
	case IEEE_754_FLOAT16_LE, IEEE_754_FLOAT16_BE:
		var i int
		le := 0
		if mformat_code == IEEE_754_FLOAT16_LE {
			le = 1
		}
		itemcount := PyBytes_GET_SIZE(items) / 2
		memstr := PyBytes_AS_STRING(items)

		list := PyList_New(itemcount)
		if list == nil {
			return NULL
		}
		for i = 0; i < itemcount; i++ {
			pyfloat := PyFloat_FromDouble(
				PyFloat_Unpack2([]byte(memstr[i*2:i*2+2]), le))
			if pyfloat.IsNULL() {
				return NULL
			}
			PyList_SET_ITEM(list, i, pyfloat)
		}
		converted_items = list.value()
	case IEEE_754_FLOAT_LE, IEEE_754_FLOAT_BE:
		var i int
		le := 0
		if mformat_code == IEEE_754_FLOAT_LE {
			le = 1
		}
		itemcount := PyBytes_GET_SIZE(items) / 4
		memstr := PyBytes_AS_STRING(items)

		list := PyList_New(itemcount)
		if list == nil {
			return NULL
		}
		for i = 0; i < itemcount; i++ {
			pyfloat := PyFloat_FromDouble(
				PyFloat_Unpack4([]byte(memstr[i*4:i*4+4]), le))
			PyList_SET_ITEM(list, i, pyfloat)
		}
		converted_items = list.value()
	case IEEE_754_DOUBLE_LE, IEEE_754_DOUBLE_BE:
		var i int
		le := 0
		if mformat_code == IEEE_754_DOUBLE_LE {
			le = 1
		}
		itemcount := PyBytes_GET_SIZE(items) / 8
		memstr := PyBytes_AS_STRING(items)

		list := PyList_New(itemcount)
		if list == nil {
			return NULL
		}
		for i = 0; i < itemcount; i++ {
			pyfloat := PyFloat_FromDouble(
				PyFloat_Unpack8([]byte(memstr[i*8:i*8+8]), le))
			PyList_SET_ITEM(list, i, pyfloat)
		}
		converted_items = list.value()
	case IEEE_754_FLOAT_COMPLEX_LE, IEEE_754_FLOAT_COMPLEX_BE:
		var i int
		le := 0
		if mformat_code == IEEE_754_FLOAT_COMPLEX_LE {
			le = 1
		}
		itemcount := PyBytes_GET_SIZE(items) / 8
		memstr := PyBytes_AS_STRING(items)

		list := PyList_New(itemcount)
		if list == nil {
			return NULL
		}
		for i = 0; i < itemcount; i++ {
			pycomplex := PyComplex_FromDoubles(
				PyFloat_Unpack4([]byte(memstr[i*8:i*8+4]), le),
				PyFloat_Unpack4([]byte(memstr[i*8+4:i*8+8]), le))
			if pycomplex.IsNULL() {
				return NULL
			}
			PyList_SET_ITEM(list, i, pycomplex)
		}
		converted_items = list.value()
	case IEEE_754_DOUBLE_COMPLEX_LE, IEEE_754_DOUBLE_COMPLEX_BE:
		var i int
		le := 0
		if mformat_code == IEEE_754_DOUBLE_COMPLEX_LE {
			le = 1
		}
		itemcount := PyBytes_GET_SIZE(items) / 16
		memstr := PyBytes_AS_STRING(items)

		list := PyList_New(itemcount)
		if list == nil {
			return NULL
		}
		for i = 0; i < itemcount; i++ {
			pycomplex := PyComplex_FromDoubles(
				PyFloat_Unpack8([]byte(memstr[i*16:i*16+8]), le),
				PyFloat_Unpack8([]byte(memstr[i*16+8:i*16+16]), le))
			if pycomplex.IsNULL() {
				return NULL
			}
			PyList_SET_ITEM(list, i, pycomplex)
		}
		converted_items = list.value()
	case UTF16_LE, UTF16_BE:
		byteorder := 1
		if mformat_code == UTF16_LE {
			byteorder = -1
		}
		converted_items = PyUnicode_DecodeUTF16(ts,
			PyBytes_AS_STRING(items),
			cstr("strict"), &byteorder)
		if converted_items.IsNULL() {
			return NULL
		}
	case UTF32_LE, UTF32_BE:
		byteorder := 1
		if mformat_code == UTF32_LE {
			byteorder = -1
		}
		converted_items = PyUnicode_DecodeUTF32(ts,
			PyBytes_AS_STRING(items),
			cstr("strict"), &byteorder)
		if converted_items.IsNULL() {
			return NULL
		}

	case UNSIGNED_INT8,
		SIGNED_INT8,
		UNSIGNED_INT16_LE,
		UNSIGNED_INT16_BE,
		SIGNED_INT16_LE,
		SIGNED_INT16_BE,
		UNSIGNED_INT32_LE,
		UNSIGNED_INT32_BE,
		SIGNED_INT32_LE,
		SIGNED_INT32_BE,
		UNSIGNED_INT64_LE,
		UNSIGNED_INT64_BE,
		SIGNED_INT64_LE,
		SIGNED_INT64_BE:
		var i int
		mf_descr := mformat_descriptors[mformat_code]
		itemcount := uint(PyBytes_GET_SIZE(items)) / mf_descr.size
		memstr := PyBytes_AS_STRING(items)
		var descr *arraydescr

		/* If possible, try to pack array's items using a data type
		 * that fits better. This may result in an array with narrower
		 * or wider elements.
		 *
		 * For example, if a 32-bit machine pickles an L-code array of
		 * unsigned longs, then the array will be unpickled by 64-bit
		 * machine as an I-code array of unsigned ints.
		 *
		 * XXX: Is it possible to write a unit test for this?
		 */
		for descr = &descriptors[0]; descr.typecode != ""; descr = array_next_descr(descr) {
			if descr.is_integer_type != 0 &&
				uint(descr.itemsize) == mf_descr.size &&
				descr.is_signed == mf_descr.is_signed {
				typecode = descr.typecode
			}
		}

		list := PyList_New(int(itemcount))
		if list == nil {
			return NULL
		}
		for i = 0; i < int(itemcount); i++ {
			var pylong Value

			size := int(mf_descr.size)
			pylong = _PyLong_FromByteArray(ts,
				[]byte(memstr[i*size:(i+1)*size]),
				mf_descr.is_big_endian == 0,
				mf_descr.is_signed != 0)
			if pylong.IsNULL() {
				return NULL
			}
			PyList_SET_ITEM(list, i, pylong)
		}
		converted_items = list.value()
	case UNKNOWN_FORMAT:
		/* Impossible, but needed to shut up GCC about the unhandled
		 * enumeration value.
		 */
		fallthrough
	default:
		PyErr_BadArgument(ts)
		return NULL
	}

	result = make_array(ts, asType(arraytype), typecode, converted_items)
	return result
}

// array_next_descr is descr + 1, the next entry of descriptors (C's
// descr++).
func array_next_descr(descr *arraydescr) *arraydescr {
	return (*arraydescr)(unsafe.Add(unsafe.Pointer(descr), unsafe.Sizeof(arraydescr{})))
}

/*[clinic input]
array.array.__reduce_ex__

    cls: defining_class
    value: object
    /

Return state information for pickling.
[clinic start generated code]*/

func array_array___reduce_ex___impl(ts *ThreadState, self *arrayobject, cls *TypeObject,
	value Value) Value {
	var dict Value
	var result Value
	var array_str Value
	typecode := self.ob_descr.typecode
	var mformat_code machine_format_code
	var protocol int64 // long

	state := get_array_state_by_class(ts, cls)

	if state.array_reconstructor.IsNULL() {
		state.array_reconstructor = PyImport_ImportModuleAttrString(ts,
			"array", "_array_reconstructor")
		if state.array_reconstructor.IsNULL() {
			return NULL
		}
	}

	if !PyLong_Check(value) {
		PyErr_SetString(ts, PyExc_TypeError,
			"__reduce_ex__ argument should be an integer")
		return NULL
	}
	protocol = PyLong_AsLong(ts, value)
	if protocol == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	// orochi: PyLong_AsLong's OverflowError for a 32-bit long (see the
	// header).
	if array_SIZEOF_LONG == 4 && (protocol < math.MinInt32 || protocol > math.MaxInt32) {
		PyErr_SetString(ts, PyExc_OverflowError,
			"Python int too large to convert to C long")
		return NULL
	}

	if PyObject_GetOptionalAttr(ts, valueOf(self), state.str___dict__, &dict) < 0 {
		return NULL
	}
	if dict.IsNULL() {
		dict = Py_None
	}

	mformat_code = typecode_to_mformat_code(typecode)
	if mformat_code == UNKNOWN_FORMAT || protocol < 3 {
		/* Convert the array to a list if we got something weird
		 * (e.g., non-IEEE floats), or we are pickling the array using
		 * a Python 2.x compatible protocol.
		 *
		 * It is necessary to use a list representation for Python 2.x
		 * compatible pickle protocol, since Python 2's str objects
		 * are unpickled as unicode by Python 3. Thus it is impossible
		 * to make arrays unpicklable by Python 3 by using their memory
		 * representation, unless we resort to ugly hacks such as
		 * coercing unicode objects to bytes in array_reconstructor.
		 */
		var list Value
		list = array_array_tolist_impl(ts, self)
		if list.IsNULL() {
			return NULL
		}
		// Py_BuildValue("O(sO)O", Py_TYPE(self), typecode, list, dict)
		result = PyTuple_Pack(
			typeValue(self.ObType),
			PyTuple_Pack(PyUnicode_FromString(typecode), list),
			dict)
		return result
	}

	array_str = array_array_tobytes_impl(ts, self)
	if array_str.IsNULL() {
		return NULL
	}

	// Py_BuildValue("O(OsiN)O", state->array_reconstructor, Py_TYPE(self),
	//     typecode, mformat_code, array_str, dict)
	result = PyTuple_Pack(
		state.array_reconstructor,
		PyTuple_Pack(typeValue(self.ObType), PyUnicode_FromString(typecode),
			PyLong_FromLong(int64(mformat_code)), array_str),
		dict)
	return result
}

func array_get_typecode(ts *ThreadState, op Value, closure any) Value {
	a := arrayobject_CAST(op)
	typecode := a.ob_descr.typecode
	return PyUnicode_FromString(typecode)
}

func array_get_itemsize(ts *ThreadState, op Value, closure any) Value {
	a := arrayobject_CAST(op)
	return PyLong_FromLong(int64(a.ob_descr.itemsize))
}

var array_getsets = []PyGetSetDef{
	{Name: "typecode", Get: array_get_typecode,
		Doc: "the typecode character used to create the array"},
	{Name: "itemsize", Get: array_get_itemsize,
		Doc: "the size, in bytes, of one array item"},
}

var array_methods = []PyMethodDef{
	{MlName: "append", MlMeth: methO(array_array_append), MlFlags: METH_O, MlDoc: array_array_append__doc__},
	{MlName: "buffer_info", MlMeth: methNoargs(array_array_buffer_info), MlFlags: METH_NOARGS, MlDoc: array_array_buffer_info__doc__},
	{MlName: "byteswap", MlMeth: methNoargs(array_array_byteswap), MlFlags: METH_NOARGS, MlDoc: array_array_byteswap__doc__},
	{MlName: "clear", MlMeth: methNoargs(array_array_clear), MlFlags: METH_NOARGS, MlDoc: array_array_clear__doc__},
	{MlName: "__copy__", MlMeth: methNoargs(array_array___copy__), MlFlags: METH_NOARGS, MlDoc: array_array___copy____doc__},
	{MlName: "count", MlMeth: methO(array_array_count), MlFlags: METH_O, MlDoc: array_array_count__doc__},
	{MlName: "__deepcopy__", MlMeth: methO(array_array___deepcopy__), MlFlags: METH_O, MlDoc: array_array___deepcopy____doc__},
	{MlName: "extend", MlMeth: methMethod(array_array_extend), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: array_array_extend__doc__},
	{MlName: "fromfile", MlMeth: methMethod(array_array_fromfile), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: array_array_fromfile__doc__},
	{MlName: "fromlist", MlMeth: methO(array_array_fromlist), MlFlags: METH_O, MlDoc: array_array_fromlist__doc__},
	{MlName: "frombytes", MlMeth: methO(array_array_frombytes), MlFlags: METH_O, MlDoc: array_array_frombytes__doc__},
	{MlName: "fromunicode", MlMeth: methO(array_array_fromunicode), MlFlags: METH_O, MlDoc: array_array_fromunicode__doc__},
	{MlName: "index", MlMeth: methFastcall(array_array_index), MlFlags: METH_FASTCALL, MlDoc: array_array_index__doc__},
	{MlName: "insert", MlMeth: methFastcall(array_array_insert), MlFlags: METH_FASTCALL, MlDoc: array_array_insert__doc__},
	{MlName: "pop", MlMeth: methFastcall(array_array_pop), MlFlags: METH_FASTCALL, MlDoc: array_array_pop__doc__},
	{MlName: "__reduce_ex__", MlMeth: methMethod(array_array___reduce_ex__), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: array_array___reduce_ex____doc__},
	{MlName: "remove", MlMeth: methO(array_array_remove), MlFlags: METH_O, MlDoc: array_array_remove__doc__},
	{MlName: "reverse", MlMeth: methNoargs(array_array_reverse), MlFlags: METH_NOARGS, MlDoc: array_array_reverse__doc__},
	{MlName: "tofile", MlMeth: methMethod(array_array_tofile), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: array_array_tofile__doc__},
	{MlName: "tolist", MlMeth: methNoargs(array_array_tolist), MlFlags: METH_NOARGS, MlDoc: array_array_tolist__doc__},
	{MlName: "tobytes", MlMeth: methNoargs(array_array_tobytes), MlFlags: METH_NOARGS, MlDoc: array_array_tobytes__doc__},
	{MlName: "tounicode", MlMeth: methNoargs(array_array_tounicode), MlFlags: METH_NOARGS, MlDoc: array_array_tounicode__doc__},
	{MlName: "__sizeof__", MlMeth: methNoargs(array_array___sizeof__), MlFlags: METH_NOARGS, MlDoc: array_array___sizeof____doc__},
	{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias), MlFlags: METH_O | METH_CLASS,
		MlDoc: "Arrays are generic over the type of their elements"},
}

func array_repr(ts *ThreadState, op Value) Value {
	var typecode string
	var s, v Value
	var len_ int
	a := arrayobject_CAST(op)

	len_ = a.ob_size
	typecode = a.ob_descr.typecode
	if len_ == 0 {
		return PyUnicode_FromFormat(ts, "%s('%s')",
			_PyType_Name(a.ObType), typecode)
	}
	if typecode == "u" || typecode == "w" {
		v = array_array_tounicode_impl(ts, a)
	} else {
		v = array_array_tolist_impl(ts, a)
	}
	if v.IsNULL() {
		return NULL
	}

	s = PyUnicode_FromFormat(ts, "%s('%s', %R)",
		_PyType_Name(a.ObType), typecode, v)
	return s
}

func array_subscr(ts *ThreadState, op, item Value) Value {
	self := arrayobject_CAST(op)

	if item.isSmallInt() {
		// orochi: the common index, without the calls of the general way.
		i := int(item.smallInt())
		if i < 0 {
			i += self.ob_size
		}
		if uint(i) < uint(self.ob_size) {
			return self.ob_descr.getitem(ts, self, i)
		}
	}
	if PyIndex_Check(item) {
		i := PyNumber_AsSsize_t(ts, item, PyExc_IndexError)
		if i == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		if i < 0 {
			i += self.ob_size
		}
		return array_item(ts, op, i)
	} else if PySlice_Check(item) {
		// orochi: the state takes a lookup in a map, which an item does not
		// need; C reads it first.
		state := find_array_state_by_type(ts, self.ObType)
		var start, stop, step, slicelength, i int
		var cur uint // size_t
		var result Value
		var ar *arrayobject
		itemsize := self.ob_descr.itemsize

		if PySlice_Unpack(ts, item, &start, &stop, &step) < 0 {
			return NULL
		}
		slicelength = PySlice_AdjustIndices(self.ob_size, &start, &stop,
			step)

		if slicelength <= 0 {
			return newarrayobject(ts, state.ArrayType, 0, self.ob_descr)
		} else if step == 1 {
			result = newarrayobject(ts, state.ArrayType,
				slicelength, self.ob_descr)
			if result.IsNULL() {
				return NULL
			}
			copy(arrayobject_CAST(result).ob_item,
				self.ob_item[start*itemsize:(start+slicelength)*itemsize])
			return result
		} else {
			result = newarrayobject(ts, state.ArrayType, slicelength, self.ob_descr)
			if result.IsNULL() {
				return NULL
			}

			ar = arrayobject_CAST(result)

			for cur, i = uint(start), 0; i < slicelength; cur, i = cur+uint(step), i+1 {
				copy(ar.ob_item[i*itemsize:(i+1)*itemsize],
					self.ob_item[cur*uint(itemsize):(cur+1)*uint(itemsize)])
			}

			return result
		}
	} else {
		PyErr_SetString(ts, PyExc_TypeError,
			"array indices must be integers")
		return NULL
	}
}

func array_ass_subscr(ts *ThreadState, op, item, value Value) int {
	var start, stop, step, slicelength, needed int
	self := arrayobject_CAST(op)
	if item.isSmallInt() && !value.IsNULL() {
		i := int(item.smallInt())
		if i < 0 {
			i += self.ob_size
		}
		if uint(i) < uint(self.ob_size) {
			return self.ob_descr.setitem(ts, self, i, value)
		}
	}
	if PySlice_Check(item) && container_check_growth(ts, self.ob_size) != 0 {
		return -1
	}
	var other *arrayobject
	var itemsize int

	if PyIndex_Check(item) {
		i := PyNumber_AsSsize_t(ts, item, PyExc_IndexError)

		if i == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}
		if i < 0 {
			i += self.ob_size
		}
		if i < 0 || i >= self.ob_size {
			PyErr_SetString(ts, PyExc_IndexError,
				"array assignment index out of range")
			return -1
		}
		if value.IsNULL() {
			/* Fall through to slice assignment */
			start = i
			stop = i + 1
			step = 1
			slicelength = 1
		} else {
			return self.ob_descr.setitem(ts, self, i, value)
		}
	} else if PySlice_Check(item) {
		if PySlice_Unpack(ts, item, &start, &stop, &step) < 0 {
			return -1
		}
		slicelength = PySlice_AdjustIndices(self.ob_size, &start, &stop,
			step)
	} else {
		PyErr_SetString(ts, PyExc_TypeError,
			"array indices must be integers")
		return -1
	}
	// orochi: the state is looked up here, as in array_subscr.
	if value.IsNULL() {
		other = nil
		needed = 0
	} else if array_Check(value, find_array_state_by_type(ts, self.ObType)) {
		other = arrayobject_CAST(value)
		needed = other.ob_size
		if self == other {
			/* Special case "self[i:j] = self" -- copy self first */
			var ret int
			value = array_slice(ts, other, 0, needed)
			if value.IsNULL() {
				return -1
			}
			ret = array_ass_subscr(ts, op, item, value)
			return ret
		}
		if other.ob_descr != self.ob_descr {
			PyErr_BadArgument(ts)
			return -1
		}
	} else {
		PyErr_Format(ts, PyExc_TypeError,
			"can only assign array (not \"%.200s\") to array slice",
			Py_TYPE(value).TpName)
		return -1
	}
	itemsize = self.ob_descr.itemsize
	/* for 'a[2:1] = ...', the insertion point is 'start', not 'stop' */
	if (step > 0 && stop < start) ||
		(step < 0 && stop > start) {
		stop = start
	}

	/* Issue #4509: If the array has exported buffers and the slice
	   assignment would change the size of the array, fail early to make
	   sure we don't modify it. */
	if (needed == 0 || slicelength != needed) && array_exporting(ts, self) {
		PyErr_SetString(ts, PyExc_BufferError,
			"cannot resize an array that is exporting buffers")
		return -1
	}

	if step == 1 {
		if slicelength > needed {
			copy(self.ob_item[(start+needed)*itemsize:],
				self.ob_item[stop*itemsize:self.ob_size*itemsize])
			if array_resize(ts, self, self.ob_size+
				needed-slicelength) < 0 {
				return -1
			}
		} else if slicelength < needed {
			if array_resize(ts, self, self.ob_size+
				needed-slicelength) < 0 {
				return -1
			}
			n := self.ob_size - start - needed
			copy(self.ob_item[(start+needed)*itemsize:],
				self.ob_item[stop*itemsize:(stop+n)*itemsize])
		}
		if needed > 0 {
			copy(self.ob_item[start*itemsize:],
				other.ob_item[:needed*itemsize])
		}
		return 0
	} else if needed == 0 {
		/* Delete slice */
		var cur uint // size_t
		var i int

		if step < 0 {
			stop = start + 1
			start = stop + step*(slicelength-1) - 1
			step = -step
		}
		for cur, i = uint(start), 0; i < slicelength; cur, i = cur+uint(step), i+1 {
			lim := step - 1

			if cur+uint(step) >= uint(self.ob_size) {
				lim = self.ob_size - int(cur) - 1
			}
			copy(self.ob_item[(int(cur)-i)*itemsize:],
				self.ob_item[(int(cur)+1)*itemsize:(int(cur)+1+lim)*itemsize])
		}
		cur = uint(start) + uint(slicelength)*uint(step)
		if cur < uint(self.ob_size) {
			copy(self.ob_item[(int(cur)-slicelength)*itemsize:],
				self.ob_item[int(cur)*itemsize:self.ob_size*itemsize])
		}
		if array_resize(ts, self, self.ob_size-slicelength) < 0 {
			return -1
		}
		return 0
	} else {
		var cur uint // size_t
		var i int

		if needed != slicelength {
			PyErr_Format(ts, PyExc_ValueError,
				"attempt to assign array of size %zd "+
					"to extended slice of size %zd",
				needed, slicelength)
			return -1
		}
		for cur, i = uint(start), 0; i < slicelength; cur, i = cur+uint(step), i+1 {
			copy(self.ob_item[cur*uint(itemsize):(cur+1)*uint(itemsize)],
				other.ob_item[i*itemsize:(i+1)*itemsize])
		}
		return 0
	}
}

// emptybuf is the memory of the buffer of an empty array: C's "", which
// is not NULL (orochi: an empty []byte that is not nil).
var emptybuf = new(alignedByte).b[:0]

func array_buffer_getbuf(ts *ThreadState, op Value, view *Py_buffer, flags int) int {
	if view == nil {
		PyErr_SetString(ts, PyExc_BufferError,
			"array_buffer_getbuf: view==NULL argument is obsolete")
		return -1
	}

	self := arrayobject_CAST(op)
	view.Buf = self.ob_item
	view.Obj = op // Py_NewRef(self)
	if view.Buf == nil {
		view.Buf = emptybuf
	}
	view.Len = self.ob_size * self.ob_descr.itemsize
	view.Readonly = 0
	view.Ndim = 1
	view.Itemsize = self.ob_descr.itemsize
	view.Suboffsets = nil
	view.Shape = nil
	if (flags & PyBUF_ND) == PyBUF_ND {
		view.Shape = unsafe.Slice(&self.ob_size, 1) // &((PyVarObject*)self)->ob_size
	}
	view.Strides = nil
	if (flags & PyBUF_STRIDES) == PyBUF_STRIDES {
		view.Strides = unsafe.Slice(&view.Itemsize, 1)
	}
	view.Format = "" // NULL
	view.Internal = nil
	if (flags & PyBUF_FORMAT) == PyBUF_FORMAT {
		view.Format = self.ob_descr.typecode
		if array_SIZEOF_WCHAR_T >= 4 { // sizeof(wchar_t) >= 4
			if self.ob_descr.typecode == "u" {
				view.Format = "w"
			}
		}
	}

	atomic.AddInt64(&self.ob_exports, 1)
	return 0
}

func array_buffer_relbuf(ts *ThreadState, op Value, view *Py_buffer) {
	self := arrayobject_CAST(op)
	atomic.AddInt64(&self.ob_exports, -1)
}

// array_Py_SIZE is Py_SIZE(op) of a tuple or an array (orochi: their
// sizes are fields of their Go structs).
func array_Py_SIZE(op Value) int {
	if PyTuple_Check(op) {
		return PyTuple_GET_SIZE(asTuple(op))
	}
	return arrayobject_CAST(op).ob_size
}

func array_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	state := find_array_state_by_type(ts, type_)
	var c string
	initial := NULL
	it := NULL
	var descr *arraydescr

	if (type_ == state.ArrayType ||
		isFunc(type_.TpInit, state.ArrayType.TpInit)) &&
		!_PyArg_NoKeywords(ts, "array.array", kwds) {
		return NULL
	}

	if !PyArg_ParseTuple(ts, args, "s|O:array", &c, &initial) {
		return NULL
	}

	// PySys_Audit("array.__new__", "sO", s, initial ? initial : Py_None)
	// orochi: the arguments are made only for a hook, as Py_BuildValue makes
	// them in C.
	if should_audit(ts.interp) != 0 {
		auditInitial := initial
		if auditInitial.IsNULL() {
			auditInitial = Py_None
		}
		if PySys_Audit(ts, "array.__new__",
			PyUnicode_FromString(c), auditInitial) < 0 {
			return NULL
		}
	}

	if c == "u" {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
			"The 'u' type code is deprecated and "+
				"will be removed in Python 3.16",
			1) != 0 {
			return NULL
		}
	}

	is_unicode := c == "u" || c == "w"

	if !initial.IsNULL() && !is_unicode {
		if PyUnicode_Check(initial) {
			PyErr_Format(ts, PyExc_TypeError, "cannot use a str to initialize "+
				"an array with typecode '%s'", c)
			return NULL
		} else if array_Check(initial, state) {
			ic := arrayobject_CAST(initial).ob_descr.typecode
			if ic == "u" || ic == "w" {
				PyErr_Format(ts, PyExc_TypeError, "cannot use a unicode array to "+
					"initialize an array with typecode '%s'", c)
				return NULL
			}
		}
	}

	if !(initial.IsNULL() || PyList_Check(initial) ||
		PyByteArray_Check(initial) ||
		PyBytes_Check(initial) ||
		PyTuple_Check(initial) ||
		(is_unicode && PyUnicode_Check(initial)) ||
		(array_Check(initial, state) &&
			c == arrayobject_CAST(initial).ob_descr.typecode)) {
		it = PyObject_GetIter(ts, initial)
		if it.IsNULL() {
			return NULL
		}
		/* We set initial to NULL so that the subsequent code
		   will create an empty array of the appropriate type
		   and afterwards we can use array_iter_extend to populate
		   the array.
		*/
		initial = NULL
	}
	for descr = &descriptors[0]; descr.typecode != ""; descr = array_next_descr(descr) {
		if descr.typecode == c {
			var a Value
			var len_ int

			if initial.IsNULL() {
				len_ = 0
			} else if PyList_Check(initial) {
				len_ = PyList_GET_SIZE(asList(initial))
			} else if PyTuple_Check(initial) || array_Check(initial, state) {
				len_ = array_Py_SIZE(initial)
			} else {
				len_ = 0
			}

			a = newarrayobject(ts, type_, len_, descr)
			if a.IsNULL() {
				return NULL
			}

			if len_ > 0 && !array_Check(initial, state) {
				var i int
				for i = 0; i < len_; i++ {
					v := PySequence_GetItem(ts, initial, i)
					if v.IsNULL() {
						return NULL
					}
					if setarrayitem(ts, a, i, v) != 0 {
						return NULL
					}
				}
			} else if !initial.IsNULL() && (PyByteArray_Check(initial) ||
				PyBytes_Check(initial)) {
				var v Value
				v = array_array_frombytes(ts, a, initial)
				if v.IsNULL() {
					return NULL
				}
			} else if !initial.IsNULL() && PyUnicode_Check(initial) {
				if c == "u" {
					var n int
					ustr := array_PyUnicode_AsWideCharString(ts, initial, &n)
					if ustr == nil {
						return NULL
					}

					if n > 0 {
						self := arrayobject_CAST(a)
						// self->ob_item may be NULL but it is safe.
						// PyMem_Free(self->ob_item);
						self.ob_item = ustr
						self.ob_size = n // Py_SET_SIZE
						self.allocated = n
					}
					// else PyMem_Free(ustr);
				} else { // c == 'w'
					n := PyUnicode_GET_LENGTH(asStr(initial))
					ustr := PyUnicode_AsUCS4Copy(ts, initial)
					if ustr == nil {
						return NULL
					}

					self := arrayobject_CAST(a)
					// self->ob_item may be NULL but it is safe.
					// PyMem_Free(self->ob_item);
					self.ob_item = array_bytes(ustr)
					self.ob_size = n // Py_SET_SIZE
					self.allocated = n
				}
			} else if !initial.IsNULL() && array_Check(initial, state) && len_ > 0 {
				self := arrayobject_CAST(a)
				other := arrayobject_CAST(initial)
				copy(self.ob_item, other.ob_item[:len_*other.ob_descr.itemsize])
			}
			if !it.IsNULL() {
				if array_iter_extend(ts, arrayobject_CAST(a), it) == -1 {
					return NULL
				}
			}
			return a
		}
	}
	PyErr_SetString(ts, PyExc_ValueError,
		"bad typecode (must be b, B, u, w, h, H, i, I, l, L, q, Q, e, f, d, Zf or Zd)")
	return NULL
}

// array_module_doc is C's module_doc.
const array_module_doc = "This module defines an object type which can efficiently represent\n" +
	"an array of basic values: characters, integers, floating-point\n" +
	"numbers, complex numbers.  Arrays are sequence types and behave very much like lists,\n" +
	"except that the type of objects stored in them is constrained.\n"
const arraytype_doc = "array(typecode [, initializer]) -> array\n" +
	"\n" +
	"Return a new array whose items are restricted by typecode, and\n" +
	"initialized from the optional initializer value, which must be a list,\n" +
	"string or iterable over elements of the appropriate type.\n" +
	"\n" +
	"Arrays represent basic values and behave very much like lists, except\n" +
	"the type of objects stored in them is constrained. The type is specified\n" +
	"at object creation time by using a type code, which is a string.\n" +
	"The following type codes are defined:\n" +
	"\n" +
	"    Type code   C Type             Minimum size in bytes\n" +
	"    'b'         signed integer     1\n" +
	"    'B'         unsigned integer   1\n" +
	"    'u'         Unicode character  2 (see note)\n" +
	"    'w'         Py_UCS4            4\n" +
	"    'h'         signed integer     2\n" +
	"    'H'         unsigned integer   2\n" +
	"    'i'         signed integer     2\n" +
	"    'I'         unsigned integer   2\n" +
	"    'l'         signed integer     4\n" +
	"    'L'         unsigned integer   4\n" +
	"    'q'         signed integer     8 (see note)\n" +
	"    'Q'         unsigned integer   8 (see note)\n" +
	"    'e'         16-bit IEEE floats 2\n" +
	"    'f'         floating-point     4\n" +
	"    'd'         floating-point     8\n" +
	"    'Zf'        float complex      8\n" +
	"    'Zd'        double complex     16\n" +
	"\n" +
	"NOTE: The 'u' typecode corresponds to Python's unicode character. On\n" +
	"narrow builds this is 2-bytes on wide builds this is 4-bytes.\n" +
	"\n" +
	"NOTE: The 'q' and 'Q' type codes are only available if the platform\n" +
	"C compiler used to build Python supports 'long long', or, on Windows,\n" +
	"'__int64'.\n" +
	"\n" +
	"Methods:\n" +
	"\n" +
	"append() -- append a new item to the end of the array\n" +
	"buffer_info() -- return information giving the current memory info\n" +
	"byteswap() -- byteswap all the items of the array\n" +
	"count() -- return number of occurrences of an object\n" +
	"extend() -- extend array by appending multiple elements from an iterable\n" +
	"fromfile() -- read items from a file object\n" +
	"fromlist() -- append items from the list\n" +
	"frombytes() -- append items from the string\n" +
	"index() -- return index of first occurrence of an object\n" +
	"insert() -- insert a new item into the array at a provided position\n" +
	"pop() -- remove and return item (default last)\n" +
	"remove() -- remove first occurrence of an object\n" +
	"reverse() -- reverse the order of the items in the array\n" +
	"tofile() -- write all items to a file object\n" +
	"tolist() -- return the array converted to an ordinary list\n" +
	"tobytes() -- return the array converted to a string\n" +
	"\n" +
	"Attributes:\n" +
	"\n" +
	"typecode -- the typecode character used to create the array\n" +
	"itemsize -- the length in bytes of one array item\n"

/*********************** Array Iterator **************************/

/*[clinic input]
class array.arrayiterator "arrayiterobject *" "find_array_state_by_type(type)->ArrayIterType"
[clinic start generated code]*/
/*[clinic end generated code: output=da39a3ee5e6b4b0d input=fb46d5ef98dd95ff]*/

func array_iter(ts *ThreadState, op Value) Value {
	ao := arrayobject_CAST(op)
	state := find_array_state_by_type(ts, ao.ObType)
	var it *arrayiterobject

	if !array_Check(op, state) {
		PyErr_BadInternalCall(ts)
		return NULL
	}

	// PyObject_GC_New(arrayiterobject, state->ArrayIterType)
	it = &arrayiterobject{Object: Object{ObType: state.ArrayIterType}}

	it.ao = ao // Py_NewRef(ao)
	it.index = 0
	it.getitem = ao.ob_descr.getitem
	return valueOf(it)
}

func arrayiter_next(ts *ThreadState, op Value) Value {
	it := arrayiterobject_CAST(op)
	ao := it.ao
	if ao == nil {
		return NULL
	}
	if it.index < ao.ob_size {
		i := it.index // it->index++
		it.index++
		return it.getitem(ts, ao, i)
	}
	it.ao = nil
	return NULL
}

/*[clinic input]
array.arrayiterator.__reduce__

    cls: defining_class
    /

Return state information for pickling.
[clinic start generated code]*/

func array_arrayiterator___reduce___impl(ts *ThreadState, self *arrayiterobject, cls *TypeObject) Value {
	state := get_array_state_by_class(ts, cls)
	func_ := _PyEval_GetBuiltin(ts, asStr(state.str_iter))
	if func_.IsNULL() {
		return NULL // Py_BuildValue fails with the NULL of "N"
	}
	if self.ao == nil {
		return PyTuple_Pack(func_, PyTuple_Pack(PyTuple_New(0).value())) // Py_BuildValue("N(())", func)
	}
	// Py_BuildValue("N(O)n", func, self->ao, self->index)
	return PyTuple_Pack(func_, PyTuple_Pack(valueOf(self.ao)), PyLong_FromSsize_t(self.index))
}

/*[clinic input]
array.arrayiterator.__setstate__

    state: object
    /

Set state information for unpickling.
[clinic start generated code]*/

func array_arrayiterator___setstate___impl(ts *ThreadState, self *arrayiterobject, state Value) Value {
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return NULL
	}
	index := PyLong_AsSsize_t(ts, state)
	if index == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	ao := self.ao
	if ao != nil {
		if index < 0 {
			index = 0
		} else if index > ao.ob_size {
			index = ao.ob_size /* iterator exhausted */
		}
		self.index = index
	}
	return Py_None
}

var arrayiter_methods = []PyMethodDef{
	{MlName: "__reduce__", MlMeth: methMethod(array_arrayiterator___reduce__), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS, MlDoc: array_arrayiterator___reduce____doc__},
	{MlName: "__setstate__", MlMeth: methO(array_arrayiterator___setstate__), MlFlags: METH_O, MlDoc: array_arrayiterator___setstate____doc__},
}

/*********************** Install Module **************************/

/* No functions in array module. */
var a_methods = []PyMethodDef{
	{MlName: "_array_reconstructor", MlMeth: methFastcall(array__array_reconstructor), MlFlags: METH_FASTCALL, MlDoc: array__array_reconstructor__doc__},
}

func array_modexec(ts *ThreadState, m Value) int {
	// orochi: the state is the interpreter's, which array_get_state makes
	// the first time with the interned strings and the types (C's
	// ADD_INTERNED and CREATE_TYPE here); see the header.
	state := array_get_state(ts)
	PyModule_SetState(m, state)
	var typecodes Value
	var descr *arraydescr

	state.array_reconstructor = NULL

	// Py_SET_TYPE(state->ArrayIterType, &PyType_Type): see the header.

	if PyModule_AddObjectRef(ts, m, "ArrayType",
		typeValue(state.ArrayType)) < 0 {
		return -1
	}

	mutablesequence := PyImport_ImportModuleAttrString(ts,
		"collections.abc", "MutableSequence")
	if mutablesequence.IsNULL() {
		return -1
	}
	// PyObject_CallMethod(mutablesequence, "register", "O", ...)
	res := PyObject_CallMethodOneArg(ts, mutablesequence, PyUnicode_FromString("register"),
		typeValue(state.ArrayType))
	if res.IsNULL() {
		return -1
	}

	if PyModule_AddType(ts, m, state.ArrayType) < 0 {
		return -1
	}

	list := PyList_New(0)
	if list == nil {
		return -1
	}
	for descr = &descriptors[0]; descr.typecode != ""; descr = array_next_descr(descr) {
		typecode := PyUnicode_DecodeASCII(ts, descr.typecode, cstring{})
		if typecode.IsNULL() {
			return -1
		}
		if PyList_Append(ts, list.value(), typecode) < 0 {
			return -1
		}
	}
	typecodes = PyList_AsTuple(ts, list.value())
	if typecodes.IsNULL() {
		return -1
	}
	if PyModule_Add(ts, m, "typecodes", typecodes) < 0 {
		return -1
	}

	return 0
}

// arraymodule is the definition of the array module (C's arrayslots go
// with it: Py_mod_exec is MExec; see the header for the other two).
var arraymodule = PyModuleDef{
	MName:    "array",
	MDoc:     array_module_doc,
	MMethods: a_methods,
	MExec:    array_modexec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit_array makes the array module.
func PyInit_array(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &arraymodule)
}

// Arraytype is array.array (C's array_slots and array_spec; orochi: a
// static type, see the header).
var Arraytype TypeObject

// PyArrayIter_Type is array.arrayiterator (C's arrayiter_slots and
// arrayiter_spec; orochi: a static type, see the header).
var PyArrayIter_Type TypeObject

var array_slots = TypeSlots{
	PySequenceMethods: PySequenceMethods{
		SqLength:        array_length,
		SqConcat:        array_concat,
		SqRepeat:        array_repeat,
		SqItem:          array_item,
		SqAssItem:       array_ass_item,
		SqContains:      array_contains,
		SqInplaceConcat: array_inplace_concat,
		SqInplaceRepeat: array_inplace_repeat,
	},
	PyMappingMethods: PyMappingMethods{
		MpLength:       array_length,
		MpSubscript:    array_subscr,
		MpAssSubscript: array_ass_subscr,
	},
	PyBufferProcs: PyBufferProcs{
		BfGetbuffer:     array_buffer_getbuf,
		BfReleasebuffer: array_buffer_relbuf,
	},
}

func init() {
	memoryview_register_exporter(array_buffer_relbuf, func(obj *Object) *memoryview_exports {
		return &cast[arrayobject](obj).views
	}, func(obj *Object) *memoryview_counters {
		self := cast[arrayobject](obj)
		self.scanCounts.total = &self.ob_exports
		return &self.scanCounts
	})
	Arraytype = TypeObject{
		TpName:      "array.array",
		specSlots:   true,
		TpBasicsize: 64, // sizeof(arrayobject)
		// Py_tp_dealloc and Py_tp_traverse: see the header.
		TpRepr:        array_repr,
		TpGetattro:    PyObject_GenericGetAttr,
		TpDoc:         arraytype_doc,
		TpRichcompare: array_richcompare,
		TpIter:        array_iter,
		TpMethods:     array_methods,
		// Py_tp_members (array_members): the member __weaklistoffset__
		// is TpWeaklistoffset.
		TpWeaklistoffset: 48, // offsetof(arrayobject, weakreflist)
		TpGetset:         array_getsets,
		// Py_tp_alloc: see the header.
		TpNew: array_new,

		/* as sequence */
		TypeSlots: &array_slots,

		/* as mapping */

		/* as buffer */

		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_SEQUENCE,
		layout: layoutOfWeak(0, func(o *arrayobject) **weakrefList { return &o.weakreflist }),
	}

	PyArrayIter_Type = TypeObject{
		TpName:      "array.arrayiterator",
		specSlots:   true,
		TpBasicsize: 40, // sizeof(arrayiterobject)
		// Py_tp_dealloc and Py_tp_traverse: see the header.
		TpGetattro: PyObject_GenericGetAttr,
		TpIter:     PyObject_SelfIter,
		TpIternext: arrayiter_next,
		TpMethods:  arrayiter_methods,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_DISALLOW_INSTANTIATION | Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOf[arrayiterobject](0),
	}

	registerStaticType(&Arraytype)
	registerStaticType(&PyArrayIter_Type)

	PyImport_AppendInittab("array", PyInit_array)
}

/* --- Objects/unicodeobject.c: the wchar_t functions -------------------- */

// array_wchar_get returns the wchar_t at index i of the wchar_t string w
// as a Py_UCS4 ((Py_UCS4)w[i]; orochi: see the header).
func array_wchar_get(w []byte, i int) uint32 {
	if array_SIZEOF_WCHAR_T == 2 {
		return uint32(array_items[uint16](w)[i])
	}
	return array_items[uint32](w)[i]
}

// array_wchar_set stores ch at index i of the wchar_t string w (w[i] =
// ch; orochi: see the header).
func array_wchar_set(w []byte, i int, ch uint32) {
	if array_SIZEOF_WCHAR_T == 2 {
		array_items[uint16](w)[i] = uint16(ch)
		return
	}
	array_items[uint32](w)[i] = ch
}

// array_find_maxchar_surrogates finds the maximum code point and counts
// the number of surrogate pairs of the size wchar_t of u so a correct
// string length can be computed before converting a string to UCS4 (C's
// find_maxchar_surrogates of the wchar_t from begin to end). This function
// counts single surrogates as a character and not as a pair.
//
// Return 0 on success, or -1 on error.
func array_find_maxchar_surrogates(ts *ThreadState, u []byte, size int,
	maxchar *rune, num_surrogates *int) int {
	var iter int
	var ch uint32 // Py_UCS4

	*num_surrogates = 0
	*maxchar = 0

	for iter = 0; iter < size; {
		if array_SIZEOF_WCHAR_T == 2 && // #if SIZEOF_WCHAR_T == 2
			Py_UNICODE_IS_HIGH_SURROGATE(rune(array_wchar_get(u, iter))) &&
			(iter+1) < size &&
			Py_UNICODE_IS_LOW_SURROGATE(rune(array_wchar_get(u, iter+1))) {
			ch = uint32(Py_UNICODE_JOIN_SURROGATES(rune(array_wchar_get(u, iter)),
				rune(array_wchar_get(u, iter+1))))
			*num_surrogates++
			iter += 2
		} else {
			ch = array_wchar_get(u, iter)
			iter++
		}
		if ch > uint32(*maxchar) {
			*maxchar = rune(ch)
			if ch > MAX_UNICODE { // *maxchar > MAX_UNICODE
				PyErr_Format(ts, PyExc_ValueError,
					"character U+%x is not in range [U+0000; U+%x]",
					ch, MAX_UNICODE)
				return -1
			}
		}
	}
	return 0
}

// array_unicode_write_widechar writes the size wchar_t of u into data, of
// the kind kind (C's unicode_write_widechar).
func array_unicode_write_widechar(kind int, data []byte,
	u []byte, size int,
	num_surrogates int) {
	switch kind {
	case PyUnicode_1BYTE_KIND:
		for i := 0; i < size; i++ { // _PyUnicode_CONVERT_BYTES(wchar_t, unsigned char, ...)
			data[i] = byte(array_wchar_get(u, i))
		}

	case PyUnicode_2BYTE_KIND:
		if array_SIZEOF_WCHAR_T == 2 { // #if SIZEOF_WCHAR_T == 2
			copy(data, u[:size*2])
		} else {
			out := array_items[uint16](data)
			for i := 0; i < size; i++ { // _PyUnicode_CONVERT_BYTES(wchar_t, Py_UCS2, ...)
				out[i] = uint16(array_wchar_get(u, i))
			}
		}

	case PyUnicode_4BYTE_KIND:
		if array_SIZEOF_WCHAR_T == 2 { // #if SIZEOF_WCHAR_T == 2
			// Convert a 16-bits wchar_t representation to UCS4, this will decode
			// surrogate pairs.
			end := size
			ucs4_out := array_items[uint32](data)
			o := 0
			for iter := 0; iter < end; {
				if Py_UNICODE_IS_HIGH_SURROGATE(rune(array_wchar_get(u, iter))) &&
					(iter+1) < end &&
					Py_UNICODE_IS_LOW_SURROGATE(rune(array_wchar_get(u, iter+1))) {
					ucs4_out[o] = uint32(Py_UNICODE_JOIN_SURROGATES(rune(array_wchar_get(u, iter)),
						rune(array_wchar_get(u, iter+1))))
					o++
					iter += 2
				} else {
					ucs4_out[o] = array_wchar_get(u, iter)
					o++
					iter++
				}
			}
		} else {
			// assert(num_surrogates == 0);
			copy(data, u[:size*4])
		}
	default:
		panic("Py_UNREACHABLE")
	}
}

// array_PyUnicode_FromWideChar returns the str of the size wchar_t of u
// (C's PyUnicode_FromWideChar; orochi: u is nil for NULL, and the size
// -1 of a NUL-terminated u is left out: the array module passes sizes).
func array_PyUnicode_FromWideChar(ts *ThreadState, u []byte, size int) Value {
	var unicode *StrObject
	var maxchar rune
	var num_surrogates int

	if u == nil && size != 0 {
		PyErr_BadInternalCall(ts)
		return NULL
	}

	/* If the Unicode data is known at construction time, we can apply
	   some optimizations which share commonly used objects. */

	/* Optimization for empty strings */
	if size == 0 {
		return unicode_empty.value() // _Py_RETURN_UNICODE_EMPTY()
	}

	/* Single character Unicode objects in the Latin-1 range are
	   shared when using this constructor */
	if size == 1 && array_wchar_get(u, 0) < 256 {
		return latin1[array_wchar_get(u, 0)].value() // get_latin1_char
	}

	/* If not empty and not single character, copy the Unicode data
	   into the new object */
	if array_find_maxchar_surrogates(ts, u, size,
		&maxchar, &num_surrogates) == -1 {
		return NULL
	}

	unicode = PyUnicode_New(ts, size-num_surrogates, maxchar)
	if unicode == nil {
		return NULL
	}

	array_unicode_write_widechar(PyUnicode_KIND(unicode), PyUnicode_DATA(unicode),
		u, size, num_surrogates)

	return unicode_result(unicode).value()
}

// array_unicode_get_widechar_size returns the number of wchar_t of the
// str unicode (C's unicode_get_widechar_size).
func array_unicode_get_widechar_size(unicode Value) int {
	var res int

	res = PyUnicode_GET_LENGTH(asStr(unicode)) // _PyUnicode_LENGTH
	if array_SIZEOF_WCHAR_T == 2 {             // #if SIZEOF_WCHAR_T == 2
		if PyUnicode_KIND(asStr(unicode)) == PyUnicode_4BYTE_KIND {
			for _, s := range PyUnicode_4BYTE_DATA(asStr(unicode))[:res] {
				if s > 0xFFFF {
					res++
				}
			}
		}
	}
	return res
}

// array_unicode_copy_as_widechar copies size wchar_t of the str unicode
// into w (C's unicode_copy_as_widechar). orochi: C copies the
// terminating NUL of the str when size is its length + 1; a Go string has
// no terminator, so the code unit past the end reads as 0.
func array_unicode_copy_as_widechar(unicode Value, w []byte, size int) {
	s := asStr(unicode)
	length := PyUnicode_GET_LENGTH(s)
	at := func(i int) uint32 { // the code unit i, or the NUL terminator
		if i >= length {
			return 0
		}
		return uint32(PyUnicode_READ_CHAR(s, i))
	}

	if PyUnicode_KIND(s) == array_SIZEOF_WCHAR_T {
		for i := 0; i < size; i++ { // memcpy(w, PyUnicode_DATA(unicode), size * sizeof(wchar_t))
			array_wchar_set(w, i, at(i))
		}
		return
	}

	if PyUnicode_KIND(s) == PyUnicode_1BYTE_KIND {
		for i := 0; i < size; i++ {
			array_wchar_set(w, i, at(i))
		}
	} else {
		if array_SIZEOF_WCHAR_T == 4 { // #if SIZEOF_WCHAR_T == 4
			// assert(PyUnicode_KIND(unicode) == PyUnicode_2BYTE_KIND);
			for i := 0; i < size; i++ {
				array_wchar_set(w, i, at(i))
			}
		} else {
			// assert(PyUnicode_KIND(unicode) == PyUnicode_4BYTE_KIND);
			o := 0
			for i := 0; size > 0; i++ { // for (; size--; ++s, ++w)
				size--
				ch := at(i)
				if ch > 0xFFFF {
					// assert(ch <= MAX_UNICODE);
					/* encode surrogate pair in this case */
					array_wchar_set(w, o, uint32(Py_UNICODE_HIGH_SURROGATE(rune(ch))))
					o++
					if size == 0 { // if (!size--) break;
						break
					}
					size--
					array_wchar_set(w, o, uint32(Py_UNICODE_LOW_SURROGATE(rune(ch))))
				} else {
					array_wchar_set(w, o, ch)
				}
				o++
			}
		}
	}
}

// array_PyUnicode_AsWideChar converts a Unicode object to a wide
// character string (C's PyUnicode_AsWideChar; orochi: w is the memory of
// the wchar_t, nil for NULL).
//
//   - If w is NULL: return the number of wide characters (including the null
//     character) required to convert the unicode object. Ignore size argument.
//
//   - Otherwise: return the number of wide characters (excluding the null
//     character) written into w. Write at most size wide characters (including
//     the null character).
func array_PyUnicode_AsWideChar(ts *ThreadState, unicode Value,
	w []byte,
	size int) int {
	var res int

	if unicode.IsNULL() {
		PyErr_BadInternalCall(ts)
		return -1
	}
	if !PyUnicode_Check(unicode) {
		PyErr_BadArgument(ts)
		return -1
	}

	res = array_unicode_get_widechar_size(unicode)
	if w == nil {
		return res + 1
	}

	if size > res {
		size = res + 1
	} else {
		res = size
	}
	array_unicode_copy_as_widechar(unicode, w, size)

	return res
}

// array_PyUnicode_AsWideCharString returns the wchar_t of unicode with a
// NUL after them, in new memory (C's PyUnicode_AsWideCharString;
// orochi: the memory of the wchar_t, nil with an exception set on
// failure).
func array_PyUnicode_AsWideCharString(ts *ThreadState, unicode Value,
	size *int) []byte {
	var buffer []byte
	var buflen int

	if unicode.IsNULL() {
		PyErr_BadInternalCall(ts)
		return nil
	}
	if !PyUnicode_Check(unicode) {
		PyErr_BadArgument(ts)
		return nil
	}

	buflen = array_unicode_get_widechar_size(unicode)
	// PyMem_New(wchar_t, (buflen + 1))
	if uint(buflen+1) > uint(maxSsize)/uint(array_SIZEOF_WCHAR_T) {
		buffer = nil
	} else {
		buffer = array_PyMem_Malloc(uint((buflen + 1) * array_SIZEOF_WCHAR_T))
	}
	if buffer == nil {
		PyErr_NoMemory(ts)
		return nil
	}
	array_unicode_copy_as_widechar(unicode, buffer, buflen+1)

	if size != nil {
		*size = buflen
	} else {
		// wcslen(buffer) != (size_t)buflen
		wcslen := 0
		for array_wchar_get(buffer, wcslen) != 0 {
			wcslen++
		}
		if wcslen != buflen {
			PyErr_SetString(ts, PyExc_ValueError,
				"embedded null character")
			return nil
		}
	}
	return buffer
}
