// Translates Modules/_struct.c of CPython 3.15.3 with
// Modules/clinic/_struct.c.h: the built-in module _struct, which the
// struct module re-exports: the format parser and its native, big-endian
// and little-endian tables, the Struct type and its unpack iterator, the
// format cache, the module functions and struct.error.
//
// orochi: how this differs from CPython:
//   - The types of the module are static types, shared by all interpreters
//     (registerStaticType), with CPython's names, slots, flags, sizes and
//     docstrings. CPython makes them heap types per module object with
//     PyType_FromModuleAndSpec. They stand for those heap types (see
//     specSlots of TypeObject): Python code sees the __flags__ and the
//     __module__ of heap types, but every _struct module object of every
//     interpreter has the same types. The Go names of the types are those
//     that CPython gave its static types before they became heap types
//     (PyStructType, unpackiter_type). The member __weaklistoffset__ of
//     Struct (s_members), which PyType_FromMetaclass takes as
//     tp_weaklistoffset, is the TpWeaklistoffset of the static type (C's
//     offset; the layout has Go's).
//   - The module state (_structmodulestate: the format cache, the types and
//     struct.error) is one per interpreter, made when it is first needed
//     (_struct_get_state, by _structmodule_exec, which makes the cache and
//     the exception in C, or by a method of a type, whose static type
//     cannot lead to the module that C's PyType_GetModuleByDef and
//     PyType_GetModule find). So a second _struct module object of an
//     interpreter (after del sys.modules['_struct']) has the same cache and
//     the same struct.error, where CPython makes new ones.
//   - The sizes and alignments of the native table are Go's unsafe.Sizeof
//     and unsafe.Alignof of the Go types that match C's (int8 for char,
//     int16 for short, int32 for int, int64 for long long, uintptr for
//     size_t, bool for _Bool, float32, float64, unsafe.Pointer for void *),
//     which equal C's sizeof and _Alignof on the platforms orochi supports.
//     Go has no type for C's long, which is 32 bits wide on Windows (LLP64)
//     and as wide as a pointer elsewhere (LP64): struct_SIZEOF_LONG says
//     which (its alignment is its size on those platforms), the routines of
//     'l' and 'L' copy a long of that size, and get_long and get_ulong
//     raise PyLong_AsLong's and PyLong_AsUnsignedLong's OverflowError for a
//     value that does not fit a 32-bit long (longobject.go's functions take
//     a long of 64 bits). The preprocessor conditions on SIZEOF_LONG are
//     conditions on struct_SIZEOF_LONG.
//   - C's memcpy of a native value is struct_memcpy_from and
//     struct_memcpy_to (the bytes of a Go variable of the matching type, in
//     the machine's byte order). The conversions (float)x of a double that
//     is out of float's range (np_float_complex) give an infinity in Go as
//     on the hardware C compilers use.
//   - Pointers into the data are byte slices (and positions in the buffer
//     of the _PyBytesWriter of s_pack). The count byte of a Pascal string
//     of size 0 ('0p') lies after its field: C writes it there, past the
//     end of the packed data when the field is the last one (into the small
//     buffer of the writer of pack or the terminating NUL of its bytes
//     object, or past the end of the struct in the buffer of pack_into);
//     s_pack_internal gets the rest of the buffer from the offset on and
//     writes the byte only when it lies inside it, which leaves the same
//     bytes as CPython where it can be seen.
//   - PyLong_FromVoidPtr and PyLong_AsVoidPtr of Objects/longobject.c are
//     inlined into nu_void_p and np_void_p, the pointer being a uintptr.
//     PyUnicode_FromStringAndSize of the format's bytes is
//     PyUnicode_DecodeUTF8, which it calls in C.
//   - Reference counting, GC traversal and clearing, the deallocators and
//     the module's free function (s_clear, s_traverse, s_dealloc,
//     unpackiter_dealloc, unpackiter_traverse, _structmodule_traverse,
//     _structmodule_clear, _structmodule_free) disappear. unpackiter_dealloc
//     releases the buffer of an iterator that is dropped before it is
//     exhausted, which waits until Go's collector finds the iterator or
//     the exporter needs the buffer back (memoryview_exports.go);
//     Struct_iter_unpack_impl releases the buffer of the iterator it drops
//     on error, which C's Py_DECREF(iter) does through the deallocator.
//     PyType_GetSlot(type, Py_tp_alloc) in s_new is PyType_GenericAlloc,
//     the type's Py_tp_alloc slot.
//   - The module functions calcsize, iter_unpack, pack, pack_into, unpack
//     and unpack_from, their _impl functions, docstrings and parsers, and
//     module_doc and module_functions are prefixed with struct_ (C's names
//     in the doc comments): typevarobject.go has an unpack and timemodule.go
//     a module_doc, and the package is one namespace. The macros
//     RANGE_ERROR and ENSURE_STRUCT_IS_READY are the functions RANGE_ERROR
//     and ENSURE_STRUCT_IS_READY, whose callers return their results.
package vm

import (
	"math"
	"runtime"
	"strings"
	"sync/atomic"
	"unsafe"
)

/* struct module -- pack values into and (out of) bytes objects */

/* New version supporting byte order, alignment and size options,
   byte strings, and unsigned numbers */

/*[clinic input]
class Struct "PyStructObject *" "&PyStructType"
[clinic start generated code]*/

// _structmodulestate is the state of the _struct module (orochi: one per
// interpreter, see the header).
type _structmodulestate struct {
	cache           Value
	PyStructType    Value
	unpackiter_type Value
	StructError     Value
}

// structStates holds the state of each interpreter's _struct module
// (orochi: see the header).
var structStates = NewInterpSlot[_structmodulestate]()

// _struct_get_state returns the state of the _struct module of the
// interpreter of ts, making it the first time with the cache, the types
// and struct.error, which _structmodule_exec makes in C. orochi: see the
// header.
func _struct_get_state(ts *ThreadState) *_structmodulestate {
	if state := structStates.Get(ts); state != nil {
		return state
	}
	state := &_structmodulestate{
		PyStructType:    typeValue(&PyStructType),
		unpackiter_type: typeValue(&unpackiter_type),
	}

	state.cache = PyDict_New()

	/* Add some symbolic constants to the module */
	state.StructError = PyErr_NewException(ts, "struct.error", NULL, nil)
	if state.StructError.IsNULL() {
		// orochi: C makes the state when the module is imported; here a method
		// of a static type can be the first to need it. The caller fails with
		// the exception that making the class raised, and the next one tries
		// again.
		return nil
	}

	if prev := structStates.Get(ts); prev != nil {
		// Another thread made the state first.
		return prev
	}
	structStates.Set(ts, state)
	return state
}

// get_struct_state returns the state of the module object module (C's
// _PyModule_GetState).
func get_struct_state(module Value) *_structmodulestate {
	state := asModule(module).mdState
	return state.(*_structmodulestate)
}

// get_struct_state_structinst returns the state of the module of the type
// of the Struct self. orochi: C finds the module with
// PyType_GetModuleByDef; the type is static, so this is the state of the
// interpreter's module (see the header).
func get_struct_state_structinst(ts *ThreadState, self Value) *_structmodulestate {
	return _struct_get_state(ts)
}

// get_struct_state_iterinst returns the state of the module of the type of
// the unpack iterator self. orochi: C finds the module with
// PyType_GetModule; see get_struct_state_structinst.
func get_struct_state_iterinst(ts *ThreadState, self Value) *_structmodulestate {
	return _struct_get_state(ts)
}

/* The translation function for each format character is table driven */

// formatdef is the translation of a format character (C's struct
// _formatdef): its size, its alignment and its routines.
type formatdef struct {
	format    string
	size      int
	alignment int
	unpack    func(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value
	pack      func(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int
}

// formatcode is an item of a compiled format (C's struct _formatcode).
type formatcode struct {
	fmtdef *formatdef
	offset int
	size   int
	repeat int
}

// sizeofFormatcode is sizeof(formatcode) of a 64-bit build (orochi:
// CPython's size, which __sizeof__ reports).
const sizeofFormatcode = 32

/* Struct object interface */

// PyStructObject is a Struct. s_codes holds the codes of the format and,
// last, one whose fmtdef is nil (C's array and its terminator); it is nil
// until the Struct is initialized.
type PyStructObject struct {
	Object
	s_size      int
	s_len       int
	s_codes     []formatcode
	s_format    Value
	weakreflist *weakrefList /* List of weak references */
	init_called bool
}

// PyStructObject_CAST returns the Struct that op refers to.
func PyStructObject_CAST(op Value) *PyStructObject { return cast[PyStructObject](op.O) }

// PyStruct_Check reports whether op is a Struct of the module of state.
func PyStruct_Check(op Value, state *_structmodulestate) bool {
	return PyObject_TypeCheck(op, asType(state.PyStructType))
}

/*[python input]
class cache_struct_converter(CConverter):
    type = 'PyStructObject *'
    converter = 'cache_struct_converter'
    c_default = "NULL"
    broken_limited_capi = True

    def parse_arg(self, argname, displayname, *, limited_capi):
        assert not limited_capi
        return self.format_code("""
            if (!{converter}(module, {argname}, &{paramname})) {{{{
                goto exit;
            }}}}
            """,
            argname=argname,
            converter=self.converter)

    def cleanup(self):
        return "Py_XDECREF(%s);\n" % self.name
[python start generated code]*/

// The sizes of C's types that _struct.c's preprocessor conditions and
// _range_error use (pyconfig.h's SIZEOF_* macros). orochi: prefixed with
// struct_ as the package is one namespace; see the header for
// struct_SIZEOF_LONG.
const (
	struct_SIZEOF_INT    = int(unsafe.Sizeof(int32(0)))
	struct_SIZEOF_SIZE_T = int(unsafe.Sizeof(uintptr(0)))
	struct_SIZEOF_VOID_P = int(unsafe.Sizeof(unsafe.Pointer(nil)))
)

// struct_SIZEOF_LONG is sizeof(long), which is also _Alignof(long) on the
// platforms orochi supports (orochi: see the header).
var struct_SIZEOF_LONG = func() int {
	if runtime.GOOS == "windows" {
		return int(unsafe.Sizeof(int32(0)))
	}
	return int(unsafe.Sizeof(uintptr(0)))
}()

// struct_memcpy_from is memcpy(&x, p, sizeof x): it copies the bytes of a
// native value at p into *x.
func struct_memcpy_from[T any](x *T, p []byte) {
	copy(memSlice(unsafe.Pointer(x), int(unsafe.Sizeof(*x))), p)
}

// struct_memcpy_to is memcpy(p, &x, sizeof x): it copies the bytes of *x
// to p.
func struct_memcpy_to[T any](p []byte, x *T) {
	copy(p, memSlice(unsafe.Pointer(x), int(unsafe.Sizeof(*x))))
}

/* Helper for integer format codes: converts an arbitrary Python object to a
   PyLongObject if possible, otherwise fails.  Caller should decref. */

func get_pylong(ts *ThreadState, state *_structmodulestate, v Value) Value {
	if !PyLong_Check(v) {
		/* Not an integer;  try to use __index__ to convert. */
		if PyIndex_Check(v) {
			v = _PyNumber_Index(ts, v)
			if v.IsNULL() {
				return NULL
			}
		} else {
			PyErr_SetString(ts, asType(state.StructError),
				"required argument is not an integer")
			return NULL
		}
	}

	return v
}

/* Helper routine to get a C long and raise the appropriate error if it isn't
   one */

func get_long(ts *ThreadState, state *_structmodulestate, v Value, p *int64) int {
	var x int64

	v = get_pylong(ts, state, v)
	if v.IsNULL() {
		return -1
	}
	x = PyLong_AsLong(ts, v)
	if x == -1 && PyErr_Occurred(ts) != nil {
		return -1
	}
	// orochi: PyLong_AsLong's OverflowError for a 32-bit long (see the
	// header).
	if struct_SIZEOF_LONG == 4 && (x < math.MinInt32 || x > math.MaxInt32) {
		PyErr_SetString(ts, PyExc_OverflowError,
			"Python int too large to convert to C long")
		return -1
	}
	*p = x
	return 0
}

/* Same, but handling unsigned long */

func get_ulong(ts *ThreadState, state *_structmodulestate, v Value, p *uint64) int {
	var x uint64

	v = get_pylong(ts, state, v)
	if v.IsNULL() {
		return -1
	}
	x = PyLong_AsUnsignedLong(ts, v)
	if x == math.MaxUint64 && PyErr_Occurred(ts) != nil {
		return -1
	}
	// orochi: PyLong_AsUnsignedLong's OverflowError for a 32-bit long
	// (see the header).
	if struct_SIZEOF_LONG == 4 && x > math.MaxUint32 {
		PyErr_SetString(ts, PyExc_OverflowError,
			"Python int too large to convert to C unsigned long")
		return -1
	}
	*p = x
	return 0
}

/* Same, but handling native long long. */

func get_longlong(ts *ThreadState, state *_structmodulestate, v Value, p *int64) int {
	var x int64

	v = get_pylong(ts, state, v)
	if v.IsNULL() {
		return -1
	}
	x = PyLong_AsLongLong(ts, v)
	if x == -1 && PyErr_Occurred(ts) != nil {
		return -1
	}
	*p = x
	return 0
}

/* Same, but handling native unsigned long long. */

func get_ulonglong(ts *ThreadState, state *_structmodulestate, v Value, p *uint64) int {
	var x uint64

	v = get_pylong(ts, state, v)
	if v.IsNULL() {
		return -1
	}
	x = PyLong_AsUnsignedLongLong(ts, v)
	if x == math.MaxUint64 && PyErr_Occurred(ts) != nil {
		return -1
	}
	*p = x
	return 0
}

/* Same, but handling Py_ssize_t */

func get_ssize_t(ts *ThreadState, state *_structmodulestate, v Value, p *int) int {
	var x int

	v = get_pylong(ts, state, v)
	if v.IsNULL() {
		return -1
	}
	x = PyLong_AsSsize_t(ts, v)
	if x == -1 && PyErr_Occurred(ts) != nil {
		return -1
	}
	*p = x
	return 0
}

/* Same, but handling size_t */

func get_size_t(ts *ThreadState, state *_structmodulestate, v Value, p *uint) int {
	var x uint

	v = get_pylong(ts, state, v)
	if v.IsNULL() {
		return -1
	}
	x = PyLong_AsSize_t(ts, v)
	if x == math.MaxUint && PyErr_Occurred(ts) != nil {
		return -1
	}
	*p = x
	return 0
}

// RANGE_ERROR raises the range error of the format f (C's macro, whose
// return the callers make).
func RANGE_ERROR(ts *ThreadState, state *_structmodulestate, f *formatdef, flag int) int {
	return _range_error(ts, state, f, flag)
}

/* Floating-point helpers */

func unpack_halffloat(ts *ThreadState,
	p []byte, /* start of 2-byte string */
	le int) Value { /* true for little-endian, false for big-endian */
	x := PyFloat_Unpack2(p, le)
	if x == -1.0 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyFloat_FromDouble(x)
}

func pack_halffloat(ts *ThreadState, state *_structmodulestate,
	p []byte, /* start of 2-byte string */
	v Value, /* value to pack */
	le int) int { /* true for little-endian, false for big-endian */
	x := PyFloat_AsDouble(ts, v)
	if x == -1.0 && PyErr_Occurred(ts) != nil {
		PyErr_SetString(ts, asType(state.StructError),
			"required argument is not a float")
		return -1
	}
	return PyFloat_Pack2(ts, x, p, le)
}

func unpack_float(ts *ThreadState, p []byte, /* start of 4-byte string */
	le int) Value { /* true for little-endian, false for big-endian */
	var x float64

	x = PyFloat_Unpack4(p, le)
	if x == -1.0 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyFloat_FromDouble(x)
}

func unpack_double(ts *ThreadState, p []byte, /* start of 8-byte string */
	le int) Value { /* true for little-endian, false for big-endian */
	var x float64

	x = PyFloat_Unpack8(p, le)
	if x == -1.0 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyFloat_FromDouble(x)
}

/* Helper to format the range error exceptions */
func _range_error(ts *ThreadState, state *_structmodulestate, f *formatdef, is_unsigned int) int {
	/* ulargest is the largest unsigned value with f->size bytes.
	 * Note that the simpler:
	 *     ((size_t)1 << (f->size * 8)) - 1
	 * doesn't work when f->size == sizeof(size_t) because C doesn't
	 * define what happens when a left shift count is >= the number of
	 * bits in the integer being shifted; e.g., on some boxes it doesn't
	 * shift at all when they're equal.
	 */
	ulargest := ^uint(0) >> ((struct_SIZEOF_SIZE_T - f.size) * 8)
	if is_unsigned != 0 {
		PyErr_Format(ts, asType(state.StructError),
			"'%s' format requires 0 <= number <= %zu",
			f.format,
			ulargest)
	} else {
		largest := int(ulargest >> 1)
		PyErr_Format(ts, asType(state.StructError),
			"'%s' format requires %zd <= number <= %zd",
			f.format,
			^largest,
			largest)
	}

	return -1
}

/* A large number of small routines follow, with names of the form

   [bln][up]_TYPE

   [bln] distinguishes among big-endian, little-endian and native.
   [pu] distinguishes between pack (to struct) and unpack (from struct).
   TYPE is one of char, byte, ubyte, etc.
*/

/* Native mode routines. ****************************************************/
/* NOTE:
   In all n[up]_<type> routines handling types larger than 1 byte, there is
   *no* guarantee that the p pointer is properly aligned for each type,
   therefore memcpy is called.  An intermediate variable is used to
   compensate for big-endian architectures.
   Normally both the intermediate variable and the memcpy call will be
   skipped by C optimisation in little-endian architectures (gcc >= 2.91
   does this). */

func nu_char(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	return bytesCopy(p[:1])
}

func nu_byte(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	return PyLong_FromLong(int64(int8(p[0])))
}

func nu_ubyte(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	return PyLong_FromLong(int64(p[0]))
}

func nu_short(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	var x int16
	struct_memcpy_from(&x, p)
	return PyLong_FromLong(int64(x))
}

func nu_ushort(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	var x uint16
	struct_memcpy_from(&x, p)
	return PyLong_FromLong(int64(x))
}

func nu_int(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	var x int32
	struct_memcpy_from(&x, p)
	return PyLong_FromLong(int64(x))
}

func nu_uint(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	var x uint32
	struct_memcpy_from(&x, p)
	return PyLong_FromUnsignedLong(uint64(x))
}

func nu_long(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	var x int64
	// orochi: a long of struct_SIZEOF_LONG bytes (see the header).
	if struct_SIZEOF_LONG == 4 {
		var x32 int32
		struct_memcpy_from(&x32, p)
		x = int64(x32)
	} else {
		struct_memcpy_from(&x, p)
	}
	return PyLong_FromLong(x)
}

func nu_ulong(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	var x uint64
	// orochi: a long of struct_SIZEOF_LONG bytes (see the header).
	if struct_SIZEOF_LONG == 4 {
		var x32 uint32
		struct_memcpy_from(&x32, p)
		x = uint64(x32)
	} else {
		struct_memcpy_from(&x, p)
	}
	return PyLong_FromUnsignedLong(x)
}

func nu_ssize_t(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	var x int
	struct_memcpy_from(&x, p)
	return PyLong_FromSsize_t(x)
}

func nu_size_t(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	var x uint
	struct_memcpy_from(&x, p)
	return PyLong_FromSize_t(x)
}

func nu_longlong(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	var x int64
	struct_memcpy_from(&x, p)
	return PyLong_FromLongLong(x)
}

func nu_ulonglong(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	var x uint64
	struct_memcpy_from(&x, p)
	return PyLong_FromUnsignedLongLong(x)
}

func nu_bool(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	// memcmp(p, &bool_false, sizeof(_Bool)): the one byte of a _Bool.
	return PyBool_FromLong(p[0] != 0)
}

func nu_halffloat(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	// #if PY_LITTLE_ENDIAN: unpack_halffloat(p, 1), else unpack_halffloat(p, 0)
	return unpack_halffloat(ts, p, PY_LITTLE_ENDIAN)
}

func nu_float(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	var x float32
	struct_memcpy_from(&x, p)
	return PyFloat_FromDouble(float64(x))
}

func nu_double(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	var x float64
	struct_memcpy_from(&x, p)
	return PyFloat_FromDouble(x)
}

func nu_float_complex(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	var x [2]float32

	struct_memcpy_from(&x, p)
	return PyComplex_FromDoubles(float64(x[0]), float64(x[1]))
}

func nu_double_complex(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	var x [2]float64

	struct_memcpy_from(&x, p)
	return PyComplex_FromDoubles(x[0], x[1])
}

func nu_void_p(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	var x uintptr
	struct_memcpy_from(&x, p)
	// PyLong_FromVoidPtr(x), inlined (orochi: see the header): the
	// pointer as an unsigned long (SIZEOF_VOID_P <= SIZEOF_LONG), else as
	// an unsigned long long.
	if struct_SIZEOF_VOID_P <= struct_SIZEOF_LONG {
		return PyLong_FromUnsignedLong(uint64(x))
	}
	return PyLong_FromUnsignedLongLong(uint64(x))
}

func np_byte(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	var x int64
	if get_long(ts, state, v, &x) < 0 {
		if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			return RANGE_ERROR(ts, state, f, 0)
		}
		return -1
	}
	if x < -128 || x > 127 {
		return RANGE_ERROR(ts, state, f, 0)
	}
	p[0] = byte(x)
	return 0
}

func np_ubyte(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	var x int64
	if get_long(ts, state, v, &x) < 0 {
		if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			return RANGE_ERROR(ts, state, f, 1)
		}
		return -1
	}
	if x < 0 || x > 255 {
		return RANGE_ERROR(ts, state, f, 1)
	}
	p[0] = byte(x)
	return 0
}

func np_char(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	// PyBytes_Size(v) is PyBytes_GET_SIZE(v) for the bytes object v.
	if !PyBytes_Check(v) || PyBytes_GET_SIZE(v) != 1 {
		PyErr_SetString(ts, asType(state.StructError),
			"char format requires a bytes object of length 1")
		return -1
	}
	p[0] = PyBytes_AS_STRING(v)[0]
	return 0
}

func np_short(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	var x int64
	var y int16
	if get_long(ts, state, v, &x) < 0 {
		if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			return RANGE_ERROR(ts, state, f, 0)
		}
		return -1
	}
	if x < math.MinInt16 || x > math.MaxInt16 { // SHRT_MIN, SHRT_MAX
		return RANGE_ERROR(ts, state, f, 0)
	}
	y = int16(x)
	struct_memcpy_to(p, &y)
	return 0
}

func np_ushort(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	var x int64
	var y uint16
	if get_long(ts, state, v, &x) < 0 {
		if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			return RANGE_ERROR(ts, state, f, 1)
		}
		return -1
	}
	if x < 0 || x > math.MaxUint16 { // USHRT_MAX
		return RANGE_ERROR(ts, state, f, 1)
	}
	y = uint16(x)
	struct_memcpy_to(p, &y)
	return 0
}

func np_int(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	var x int64
	var y int32
	if get_long(ts, state, v, &x) < 0 {
		if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			return RANGE_ERROR(ts, state, f, 0)
		}
		return -1
	}
	if struct_SIZEOF_LONG > struct_SIZEOF_INT { // #if (SIZEOF_LONG > SIZEOF_INT)
		if (x < int64(INT_MIN)) || (x > int64(INT_MAX)) {
			return RANGE_ERROR(ts, state, f, 0)
		}
	}
	y = int32(x)
	struct_memcpy_to(p, &y)
	return 0
}

func np_uint(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	var x uint64
	var y uint32
	if get_ulong(ts, state, v, &x) < 0 {
		if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			return RANGE_ERROR(ts, state, f, 1)
		}
		return -1
	}
	y = uint32(x)
	if struct_SIZEOF_LONG > struct_SIZEOF_INT { // #if (SIZEOF_LONG > SIZEOF_INT)
		if x > uint64(math.MaxUint32) { // UINT_MAX
			return RANGE_ERROR(ts, state, f, 1)
		}
	}
	struct_memcpy_to(p, &y)
	return 0
}

func np_long(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	var x int64
	if get_long(ts, state, v, &x) < 0 {
		if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			return RANGE_ERROR(ts, state, f, 0)
		}
		return -1
	}
	// orochi: a long of struct_SIZEOF_LONG bytes (see the header).
	if struct_SIZEOF_LONG == 4 {
		x32 := int32(x)
		struct_memcpy_to(p, &x32)
	} else {
		struct_memcpy_to(p, &x)
	}
	return 0
}

func np_ulong(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	var x uint64
	if get_ulong(ts, state, v, &x) < 0 {
		if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			return RANGE_ERROR(ts, state, f, 1)
		}
		return -1
	}
	// orochi: a long of struct_SIZEOF_LONG bytes (see the header).
	if struct_SIZEOF_LONG == 4 {
		x32 := uint32(x)
		struct_memcpy_to(p, &x32)
	} else {
		struct_memcpy_to(p, &x)
	}
	return 0
}

func np_ssize_t(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	var x int
	if get_ssize_t(ts, state, v, &x) < 0 {
		if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			return RANGE_ERROR(ts, state, f, 0)
		}
		return -1
	}
	struct_memcpy_to(p, &x)
	return 0
}

func np_size_t(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	var x uint
	if get_size_t(ts, state, v, &x) < 0 {
		if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			return RANGE_ERROR(ts, state, f, 1)
		}
		return -1
	}
	struct_memcpy_to(p, &x)
	return 0
}

func np_longlong(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	var x int64
	if get_longlong(ts, state, v, &x) < 0 {
		if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			PyErr_Format(ts, asType(state.StructError),
				"'%s' format requires %lld <= number <= %lld",
				f.format,
				int64(math.MinInt64), // LLONG_MIN
				int64(math.MaxInt64)) // LLONG_MAX
		}
		return -1
	}
	struct_memcpy_to(p, &x)
	return 0
}

func np_ulonglong(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	var x uint64
	if get_ulonglong(ts, state, v, &x) < 0 {
		if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			PyErr_Format(ts, asType(state.StructError),
				"'%s' format requires 0 <= number <= %llu",
				f.format,
				uint64(math.MaxUint64)) // ULLONG_MAX
		}
		return -1
	}
	struct_memcpy_to(p, &x)
	return 0
}

func np_bool(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	var y int
	var x bool
	y = PyObject_IsTrue(ts, v)
	if y < 0 {
		return -1
	}
	x = y != 0
	struct_memcpy_to(p, &x)
	return 0
}

func np_halffloat(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	// #if PY_LITTLE_ENDIAN: pack_halffloat(state, p, v, 1), else
	// pack_halffloat(state, p, v, 0)
	return pack_halffloat(ts, state, p, v, PY_LITTLE_ENDIAN)
}

func np_float(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	x := PyFloat_AsDouble(ts, v)
	if x == -1 && PyErr_Occurred(ts) != nil {
		PyErr_SetString(ts, asType(state.StructError),
			"required argument is not a float")
		return -1
	}
	return PyFloat_Pack4(ts, x, p, PY_LITTLE_ENDIAN)
}

func np_double(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	x := PyFloat_AsDouble(ts, v)
	if x == -1 && PyErr_Occurred(ts) != nil {
		PyErr_SetString(ts, asType(state.StructError),
			"required argument is not a float")
		return -1
	}
	struct_memcpy_to(p, &x)
	return 0
}

func np_float_complex(ts *ThreadState, state *_structmodulestate, p []byte, v Value,
	f *formatdef) int {
	c := PyComplex_AsCComplex(ts, v)
	x := [2]float32{float32(c.real), float32(c.imag)}

	if c.real == -1 && PyErr_Occurred(ts) != nil {
		PyErr_SetString(ts, asType(state.StructError),
			"required argument is not a complex")
		return -1
	}
	struct_memcpy_to(p, &x)
	return 0
}

func np_double_complex(ts *ThreadState, state *_structmodulestate, p []byte, v Value,
	f *formatdef) int {
	c := PyComplex_AsCComplex(ts, v)
	x := [2]float64{c.real, c.imag}

	if c.real == -1 && PyErr_Occurred(ts) != nil {
		PyErr_SetString(ts, asType(state.StructError),
			"required argument is not a complex")
		return -1
	}
	struct_memcpy_to(p, &x)
	return 0
}

func np_void_p(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	var x uintptr

	v = get_pylong(ts, state, v)
	if v.IsNULL() {
		return -1
	}
	// x = PyLong_AsVoidPtr(v), inlined (orochi: see the header).
	if struct_SIZEOF_VOID_P <= struct_SIZEOF_LONG { // #if SIZEOF_VOID_P <= SIZEOF_LONG
		var lx int64 // long

		if PyLong_Check(v) && _PyLong_IsNegative(v) {
			lx = PyLong_AsLong(ts, v)
		} else {
			lx = int64(PyLong_AsUnsignedLong(ts, v))
		}
		if lx == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}
		x = uintptr(lx)
	} else {
		var lx int64 // long long

		if PyLong_Check(v) && _PyLong_IsNegative(v) {
			lx = PyLong_AsLongLong(ts, v)
		} else {
			lx = int64(PyLong_AsUnsignedLongLong(ts, v))
		}
		if lx == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}
		x = uintptr(lx)
	}
	if x == 0 && PyErr_Occurred(ts) != nil {
		return -1
	}
	struct_memcpy_to(p, &x)
	return 0
}

var native_table = []formatdef{
	{"x", int(unsafe.Sizeof(int8(0))), 0, nil, nil},
	{"b", int(unsafe.Sizeof(int8(0))), 0, nu_byte, np_byte},
	{"B", int(unsafe.Sizeof(int8(0))), 0, nu_ubyte, np_ubyte},
	{"c", int(unsafe.Sizeof(int8(0))), 0, nu_char, np_char},
	{"s", int(unsafe.Sizeof(int8(0))), 0, nil, nil},
	{"p", int(unsafe.Sizeof(int8(0))), 0, nil, nil},
	{"h", int(unsafe.Sizeof(int16(0))), int(unsafe.Alignof(int16(0))), nu_short, np_short},
	{"H", int(unsafe.Sizeof(int16(0))), int(unsafe.Alignof(int16(0))), nu_ushort, np_ushort},
	{"i", int(unsafe.Sizeof(int32(0))), int(unsafe.Alignof(int32(0))), nu_int, np_int},
	{"I", int(unsafe.Sizeof(int32(0))), int(unsafe.Alignof(int32(0))), nu_uint, np_uint},
	{"l", struct_SIZEOF_LONG, struct_SIZEOF_LONG, nu_long, np_long},
	{"L", struct_SIZEOF_LONG, struct_SIZEOF_LONG, nu_ulong, np_ulong},
	{"n", int(unsafe.Sizeof(uintptr(0))), int(unsafe.Alignof(uintptr(0))), nu_ssize_t, np_ssize_t},
	{"N", int(unsafe.Sizeof(uintptr(0))), int(unsafe.Alignof(uintptr(0))), nu_size_t, np_size_t},
	{"q", int(unsafe.Sizeof(int64(0))), int(unsafe.Alignof(int64(0))), nu_longlong, np_longlong},
	{"Q", int(unsafe.Sizeof(int64(0))), int(unsafe.Alignof(int64(0))), nu_ulonglong, np_ulonglong},
	{"?", int(unsafe.Sizeof(false)), int(unsafe.Alignof(false)), nu_bool, np_bool},
	{"e", int(unsafe.Sizeof(int16(0))), int(unsafe.Alignof(int16(0))), nu_halffloat, np_halffloat},
	{"f", int(unsafe.Sizeof(float32(0))), int(unsafe.Alignof(float32(0))), nu_float, np_float},
	{"d", int(unsafe.Sizeof(float64(0))), int(unsafe.Alignof(float64(0))), nu_double, np_double},
	{"F", 2 * int(unsafe.Sizeof(float32(0))), int(unsafe.Alignof(float32(0))), nu_float_complex, np_float_complex},
	{"D", 2 * int(unsafe.Sizeof(float64(0))), int(unsafe.Alignof(float64(0))), nu_double_complex, np_double_complex},
	{"Zf", 2 * int(unsafe.Sizeof(float32(0))), int(unsafe.Alignof(float32(0))), nu_float_complex, np_float_complex},
	{"Zd", 2 * int(unsafe.Sizeof(float64(0))), int(unsafe.Alignof(float64(0))), nu_double_complex, np_double_complex},
	{"P", int(unsafe.Sizeof(unsafe.Pointer(nil))), int(unsafe.Alignof(unsafe.Pointer(nil))), nu_void_p, np_void_p},
	{"", 0, 0, nil, nil},
}

/* Big-endian routines. *****************************************************/

func bu_short(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	var x uint64 = 0

	/* This function is only ever used in the case f->size == 2. */
	i := 2
	bytes := p
	for {
		x = (x << 8) | uint64(bytes[0])
		bytes = bytes[1:]
		i--
		if !(i > 0) {
			break
		}
	}
	/* Extend sign, avoiding implementation-defined or undefined behaviour. */
	x = (x ^ 0x8000) - 0x8000
	if x&0x8000 != 0 {
		return PyLong_FromLong(-1 - int64(^x))
	}
	return PyLong_FromLong(int64(x))
}

func bu_int(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	var x uint64 = 0

	/* This function is only ever used in the case f->size == 4. */
	i := 4
	bytes := p
	for {
		x = (x << 8) | uint64(bytes[0])
		bytes = bytes[1:]
		i--
		if !(i > 0) {
			break
		}
	}
	/* Extend sign, avoiding implementation-defined or undefined behaviour. */
	x = (x ^ 0x80000000) - 0x80000000
	if x&0x80000000 != 0 {
		return PyLong_FromLong(-1 - int64(^x))
	}
	return PyLong_FromLong(int64(x))
}

func bu_uint(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	var x uint64 = 0
	i := f.size
	bytes := p
	for {
		x = (x << 8) | uint64(bytes[0])
		bytes = bytes[1:]
		i--
		if !(i > 0) {
			break
		}
	}
	return PyLong_FromUnsignedLong(x)
}

func bu_longlong(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	var x uint64 = 0

	/* This function is only ever used in the case f->size == 8. */
	i := 8
	bytes := p
	for {
		x = (x << 8) | uint64(bytes[0])
		bytes = bytes[1:]
		i--
		if !(i > 0) {
			break
		}
	}
	/* Extend sign, avoiding implementation-defined or undefined behaviour. */
	x = (x ^ 0x8000000000000000) - 0x8000000000000000
	if x&0x8000000000000000 != 0 {
		return PyLong_FromLongLong(-1 - int64(^x))
	}
	return PyLong_FromLongLong(int64(x))
}

func bu_ulonglong(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	var x uint64 = 0
	i := f.size
	bytes := p
	for {
		x = (x << 8) | uint64(bytes[0])
		bytes = bytes[1:]
		i--
		if !(i > 0) {
			break
		}
	}
	return PyLong_FromUnsignedLongLong(x)
}

func bu_halffloat(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	return unpack_halffloat(ts, p, 0)
}

func bu_float(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	return unpack_float(ts, p, 0)
}

func bu_double(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	return unpack_double(ts, p, 0)
}

func bu_float_complex(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	x := PyFloat_Unpack4(p, 0)
	if x == -1.0 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	y := PyFloat_Unpack4(p[4:], 0)
	if y == -1.0 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyComplex_FromDoubles(x, y)
}

func bu_double_complex(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	var x, y float64

	x = PyFloat_Unpack8(p, 0)
	if x == -1.0 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	y = PyFloat_Unpack8(p[8:], 0)
	if y == -1.0 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyComplex_FromDoubles(x, y)
}

func bu_bool(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	return PyBool_FromLong(p[0] != 0)
}

func bp_int(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	var x int64
	var i int
	q := p
	if get_long(ts, state, v, &x) < 0 {
		if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			return RANGE_ERROR(ts, state, f, 0)
		}
		return -1
	}
	i = f.size
	if i != struct_SIZEOF_LONG {
		if (i == 2) && (x < -32768 || x > 32767) {
			return RANGE_ERROR(ts, state, f, 0)
		} else if struct_SIZEOF_LONG != 4 && // #if (SIZEOF_LONG != 4)
			(i == 4) && (x < -2147483648 || x > 2147483647) {
			return RANGE_ERROR(ts, state, f, 0)
		}
	}
	for {
		i--
		q[i] = byte(x & 0xff)
		x >>= 8
		if !(i > 0) {
			break
		}
	}
	return 0
}

func bp_uint(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	var x uint64
	var i int
	q := p
	if get_ulong(ts, state, v, &x) < 0 {
		if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			return RANGE_ERROR(ts, state, f, 1)
		}
		return -1
	}
	i = f.size
	if i != struct_SIZEOF_LONG {
		var maxint uint64 = 1
		maxint <<= uint64(i * 8)
		if x >= maxint {
			return RANGE_ERROR(ts, state, f, 1)
		}
	}
	for {
		i--
		q[i] = byte(x & 0xff)
		x >>= 8
		if !(i > 0) {
			break
		}
	}
	return 0
}

func bp_longlong(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	var res int
	v = get_pylong(ts, state, v)
	if v.IsNULL() {
		return -1
	}
	res = _PyLong_AsByteArray(ts, v,
		p[:8],
		false, /* little_endian */
		true,  /* signed */
		false /* !with_exceptions */)
	if res < 0 {
		PyErr_Format(ts, asType(state.StructError),
			"'%s' format requires %lld <= number <= %lld",
			f.format,
			int64(math.MinInt64), // LLONG_MIN
			int64(math.MaxInt64)) // LLONG_MAX
		return -1
	}
	return res
}

func bp_ulonglong(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	var res int
	v = get_pylong(ts, state, v)
	if v.IsNULL() {
		return -1
	}
	res = _PyLong_AsByteArray(ts, v,
		p[:8],
		false, /* little_endian */
		false, /* signed */
		false /* !with_exceptions */)
	if res < 0 {
		PyErr_Format(ts, asType(state.StructError),
			"'%s' format requires 0 <= number <= %llu",
			f.format,
			uint64(math.MaxUint64)) // ULLONG_MAX
		return -1
	}
	return res
}

func bp_halffloat(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	return pack_halffloat(ts, state, p, v, 0)
}

func bp_float(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	x := PyFloat_AsDouble(ts, v)
	if x == -1 && PyErr_Occurred(ts) != nil {
		PyErr_SetString(ts, asType(state.StructError),
			"required argument is not a float")
		return -1
	}
	return PyFloat_Pack4(ts, x, p, 0)
}

func bp_double(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	x := PyFloat_AsDouble(ts, v)
	if x == -1 && PyErr_Occurred(ts) != nil {
		PyErr_SetString(ts, asType(state.StructError),
			"required argument is not a float")
		return -1
	}
	return PyFloat_Pack8(ts, x, p, 0)
}

func bp_float_complex(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	x := PyComplex_AsCComplex(ts, v)
	if x.real == -1 && PyErr_Occurred(ts) != nil {
		PyErr_SetString(ts, asType(state.StructError),
			"required argument is not a complex")
		return -1
	}
	if PyFloat_Pack4(ts, x.real, p, 0) != 0 {
		return -1
	}
	return PyFloat_Pack4(ts, x.imag, p[4:], 0)
}

func bp_double_complex(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	x := PyComplex_AsCComplex(ts, v)
	if x.real == -1 && PyErr_Occurred(ts) != nil {
		PyErr_SetString(ts, asType(state.StructError),
			"required argument is not a complex")
		return -1
	}
	if PyFloat_Pack8(ts, x.real, p, 0) != 0 {
		return -1
	}
	return PyFloat_Pack8(ts, x.imag, p[8:], 0)
}

func bp_bool(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	var y int
	y = PyObject_IsTrue(ts, v)
	if y < 0 {
		return -1
	}
	p[0] = byte(y)
	return 0
}

var bigendian_table = []formatdef{
	{"x", 1, 0, nil, nil},
	{"b", 1, 0, nu_byte, np_byte},
	{"B", 1, 0, nu_ubyte, np_ubyte},
	{"c", 1, 0, nu_char, np_char},
	{"s", 1, 0, nil, nil},
	{"p", 1, 0, nil, nil},
	{"h", 2, 0, bu_short, bp_int},
	{"H", 2, 0, bu_uint, bp_uint},
	{"i", 4, 0, bu_int, bp_int},
	{"I", 4, 0, bu_uint, bp_uint},
	{"l", 4, 0, bu_int, bp_int},
	{"L", 4, 0, bu_uint, bp_uint},
	{"q", 8, 0, bu_longlong, bp_longlong},
	{"Q", 8, 0, bu_ulonglong, bp_ulonglong},
	{"?", 1, 0, bu_bool, bp_bool},
	{"e", 2, 0, bu_halffloat, bp_halffloat},
	{"f", 4, 0, bu_float, bp_float},
	{"d", 8, 0, bu_double, bp_double},
	{"F", 8, 0, bu_float_complex, bp_float_complex},
	{"D", 16, 0, bu_double_complex, bp_double_complex},
	{"Zf", 8, 0, bu_float_complex, bp_float_complex},
	{"Zd", 16, 0, bu_double_complex, bp_double_complex},
	{"", 0, 0, nil, nil},
}

/* Little-endian routines. *****************************************************/

func lu_short(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	var x uint64 = 0

	/* This function is only ever used in the case f->size == 2. */
	i := 2
	bytes := p
	for {
		i--
		x = (x << 8) | uint64(bytes[i])
		if !(i > 0) {
			break
		}
	}
	/* Extend sign, avoiding implementation-defined or undefined behaviour. */
	x = (x ^ 0x8000) - 0x8000
	if x&0x8000 != 0 {
		return PyLong_FromLong(-1 - int64(^x))
	}
	return PyLong_FromLong(int64(x))
}

func lu_int(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	var x uint64 = 0

	/* This function is only ever used in the case f->size == 4. */
	i := 4
	bytes := p
	for {
		i--
		x = (x << 8) | uint64(bytes[i])
		if !(i > 0) {
			break
		}
	}
	/* Extend sign, avoiding implementation-defined or undefined behaviour. */
	x = (x ^ 0x80000000) - 0x80000000
	if x&0x80000000 != 0 {
		return PyLong_FromLong(-1 - int64(^x))
	}
	return PyLong_FromLong(int64(x))
}

func lu_uint(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	var x uint64 = 0
	i := f.size
	bytes := p
	for {
		i--
		x = (x << 8) | uint64(bytes[i])
		if !(i > 0) {
			break
		}
	}
	return PyLong_FromUnsignedLong(x)
}

func lu_longlong(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	var x uint64 = 0

	/* This function is only ever used in the case f->size == 8. */
	i := 8
	bytes := p
	for {
		i--
		x = (x << 8) | uint64(bytes[i])
		if !(i > 0) {
			break
		}
	}
	/* Extend sign, avoiding implementation-defined or undefined behaviour. */
	x = (x ^ 0x8000000000000000) - 0x8000000000000000
	if x&0x8000000000000000 != 0 {
		return PyLong_FromLongLong(-1 - int64(^x))
	}
	return PyLong_FromLongLong(int64(x))
}

func lu_ulonglong(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	var x uint64 = 0
	i := f.size
	bytes := p
	for {
		i--
		x = (x << 8) | uint64(bytes[i])
		if !(i > 0) {
			break
		}
	}
	return PyLong_FromUnsignedLongLong(x)
}

func lu_halffloat(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	return unpack_halffloat(ts, p, 1)
}

func lu_float(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	return unpack_float(ts, p, 1)
}

func lu_double(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	return unpack_double(ts, p, 1)
}

func lu_float_complex(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	x := PyFloat_Unpack4(p, 1)
	if x == -1.0 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	y := PyFloat_Unpack4(p[4:], 1)
	if y == -1.0 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyComplex_FromDoubles(x, y)
}

func lu_double_complex(ts *ThreadState, state *_structmodulestate, p []byte, f *formatdef) Value {
	var x, y float64

	x = PyFloat_Unpack8(p, 1)
	if x == -1.0 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	y = PyFloat_Unpack8(p[8:], 1)
	if y == -1.0 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyComplex_FromDoubles(x, y)
}

func lp_int(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	var x int64
	var i int
	q := p
	if get_long(ts, state, v, &x) < 0 {
		if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			return RANGE_ERROR(ts, state, f, 0)
		}
		return -1
	}
	i = f.size
	if i != struct_SIZEOF_LONG {
		if (i == 2) && (x < -32768 || x > 32767) {
			return RANGE_ERROR(ts, state, f, 0)
		} else if struct_SIZEOF_LONG != 4 && // #if (SIZEOF_LONG != 4)
			(i == 4) && (x < -2147483648 || x > 2147483647) {
			return RANGE_ERROR(ts, state, f, 0)
		}
	}
	for {
		q[0] = byte(x & 0xff)
		q = q[1:]
		x >>= 8
		i--
		if !(i > 0) {
			break
		}
	}
	return 0
}

func lp_uint(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	var x uint64
	var i int
	q := p
	if get_ulong(ts, state, v, &x) < 0 {
		if PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
			return RANGE_ERROR(ts, state, f, 1)
		}
		return -1
	}
	i = f.size
	if i != struct_SIZEOF_LONG {
		var maxint uint64 = 1
		maxint <<= uint64(i * 8)
		if x >= maxint {
			return RANGE_ERROR(ts, state, f, 1)
		}
	}
	for {
		q[0] = byte(x & 0xff)
		q = q[1:]
		x >>= 8
		i--
		if !(i > 0) {
			break
		}
	}
	return 0
}

func lp_longlong(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	var res int
	v = get_pylong(ts, state, v)
	if v.IsNULL() {
		return -1
	}
	res = _PyLong_AsByteArray(ts, v,
		p[:8],
		true, /* little_endian */
		true, /* signed */
		false /* !with_exceptions */)
	if res < 0 {
		PyErr_Format(ts, asType(state.StructError),
			"'%s' format requires %lld <= number <= %lld",
			f.format,
			int64(math.MinInt64), // LLONG_MIN
			int64(math.MaxInt64)) // LLONG_MAX
		return -1
	}
	return res
}

func lp_ulonglong(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	var res int
	v = get_pylong(ts, state, v)
	if v.IsNULL() {
		return -1
	}
	res = _PyLong_AsByteArray(ts, v,
		p[:8],
		true,  /* little_endian */
		false, /* signed */
		false /* !with_exceptions */)
	if res < 0 {
		PyErr_Format(ts, asType(state.StructError),
			"'%s' format requires 0 <= number <= %llu",
			f.format,
			uint64(math.MaxUint64)) // ULLONG_MAX
		return -1
	}
	return res
}

func lp_halffloat(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	return pack_halffloat(ts, state, p, v, 1)
}

func lp_float(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	x := PyFloat_AsDouble(ts, v)
	if x == -1 && PyErr_Occurred(ts) != nil {
		PyErr_SetString(ts, asType(state.StructError),
			"required argument is not a float")
		return -1
	}
	return PyFloat_Pack4(ts, x, p, 1)
}

func lp_double(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	x := PyFloat_AsDouble(ts, v)
	if x == -1 && PyErr_Occurred(ts) != nil {
		PyErr_SetString(ts, asType(state.StructError),
			"required argument is not a float")
		return -1
	}
	return PyFloat_Pack8(ts, x, p, 1)
}

func lp_float_complex(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	x := PyComplex_AsCComplex(ts, v)
	if x.real == -1 && PyErr_Occurred(ts) != nil {
		PyErr_SetString(ts, asType(state.StructError),
			"required argument is not a complex")
		return -1
	}
	if PyFloat_Pack4(ts, x.real, p, 1) != 0 {
		return -1
	}
	return PyFloat_Pack4(ts, x.imag, p[4:], 1)

}

func lp_double_complex(ts *ThreadState, state *_structmodulestate, p []byte, v Value, f *formatdef) int {
	x := PyComplex_AsCComplex(ts, v)
	if x.real == -1 && PyErr_Occurred(ts) != nil {
		PyErr_SetString(ts, asType(state.StructError),
			"required argument is not a complex")
		return -1
	}
	if PyFloat_Pack8(ts, x.real, p, 1) != 0 {
		return -1
	}
	return PyFloat_Pack8(ts, x.imag, p[8:], 1)
}

var lilendian_table = []formatdef{
	{"x", 1, 0, nil, nil},
	{"b", 1, 0, nu_byte, np_byte},
	{"B", 1, 0, nu_ubyte, np_ubyte},
	{"c", 1, 0, nu_char, np_char},
	{"s", 1, 0, nil, nil},
	{"p", 1, 0, nil, nil},
	{"h", 2, 0, lu_short, lp_int},
	{"H", 2, 0, lu_uint, lp_uint},
	{"i", 4, 0, lu_int, lp_int},
	{"I", 4, 0, lu_uint, lp_uint},
	{"l", 4, 0, lu_int, lp_int},
	{"L", 4, 0, lu_uint, lp_uint},
	{"q", 8, 0, lu_longlong, lp_longlong},
	{"Q", 8, 0, lu_ulonglong, lp_ulonglong},
	{"?", 1, 0, bu_bool, bp_bool}, /* Std rep not endian dep,
	   but potentially different from native rep -- reuse bx_bool funcs. */
	{"e", 2, 0, lu_halffloat, lp_halffloat},
	{"f", 4, 0, lu_float, lp_float},
	{"d", 8, 0, lu_double, lp_double},
	{"F", 8, 0, lu_float_complex, lp_float_complex},
	{"D", 16, 0, lu_double_complex, lp_double_complex},
	{"Zf", 8, 0, lu_float_complex, lp_float_complex},
	{"Zd", 16, 0, lu_double_complex, lp_double_complex},
	{"", 0, 0, nil, nil},
}

/* Ensure endian table optimization happens exactly once across all interpreters */
var endian_tables_init_once _PyOnceFlag

func init_endian_tables(ts *ThreadState, _ any) int {
	native := native_table
	var other []formatdef
	if PY_LITTLE_ENDIAN != 0 {
		other = lilendian_table
	} else {
		other = bigendian_table
	}
	// orochi: native, other and ptr are indices into native and the
	// table other (C's pointers).
	n, o := 0, 0
	/* Scan through the native table, find a matching
	   entry in the endian table and swap in the
	   native implementations whenever possible
	   (64-bit platforms may not have "standard" sizes) */
	for native[n].format != "" && other[o].format != "" {
		ptr := o
		for other[ptr].format != "" {
			if other[ptr].format == native[n].format {
				/* Match faster when formats are
				   listed in the same order */
				if ptr == o {
					o++
				}
				/* Only use the trick if the
				   size matches */
				if other[ptr].size != native[n].size {
					break
				}
				/* Skip _Bool, semantics are different for standard size */
				if other[ptr].format == "?" {
					break
				}
				other[ptr].pack = native[n].pack
				other[ptr].unpack = native[n].unpack
				break
			}
			ptr++
		}
		n++
	}
	return 0
}

// whichtable returns the table that the byte order character at the start
// of *pfmt selects, and moves *pfmt past it.
func whichtable(pfmt *string) []formatdef {
	fmt := *pfmt
	// (*pfmt)++ /* May be backed out of later */
	if len(fmt) > 0 {
		*pfmt = fmt[1:]
	}
	switch cAt(fmt, 0) {
	case '<':
		return lilendian_table
	case '>', '!': /* Network byte order is big-endian */
		return bigendian_table
	case '=': /* Host byte order -- different from native in alignment! */
		if PY_LITTLE_ENDIAN != 0 {
			return lilendian_table
		}
		return bigendian_table
	default:
		*pfmt = fmt /* Back out of pointer increment */
		fallthrough
	case '@':
		return native_table
	}
}

// format_equal reports whether the format e has the same format code as
// the one at the start of s.
func format_equal(e *formatdef, s string) bool {
	format := e.format
	i := 0
	for cstrAt(format, i) == cstrAt(s, i) {
		i++
		if cstrAt(format, i) == 0 {
			return true
		}
	}
	return false
}

/* Get the table entry for a format code */

func getentry(ts *ThreadState, state *_structmodulestate, s string, f []formatdef) *formatdef {
	for i := 0; f[i].format != ""; i++ {
		if format_equal(&f[i], s) {
			return &f[i]
		}
	}
	PyErr_SetString(ts, asType(state.StructError), "bad char in struct format")
	return nil
}

/* Align a size according to a format code.  Return -1 on overflow. */

func align(size int, s string, e *formatdef) int {
	var extra int

	if format_equal(e, s) {
		if e.alignment != 0 && size > 0 {
			extra = (e.alignment - 1) - (size-1)%(e.alignment)
			if extra > math.MaxInt-size { // PY_SSIZE_T_MAX
				return -1
			}
			size += extra
		}
	}
	return size
}

/*
 * Struct object implementation.
 */

/* calculate the size of a format string */

func prepare_s(ts *ThreadState, self *PyStructObject, format Value) int {
	var f []formatdef
	var e *formatdef
	var codes []formatcode
	var codes0 []formatcode

	var s int
	var fmt string
	var c byte
	var size, len_, num, itemsize int
	var ncodes uint

	state := get_struct_state_structinst(ts, valueOf(self))
	if state == nil {
		return -1
	}

	// orochi: s is an index into fmt (C's pointer), and next is *s++,
	// which reads the terminating NUL past the end.
	next := func() byte {
		c := cAt(fmt, s)
		s++
		return c
	}

	if !PyUnicode_IS_ASCII(asStr(format)) {
		PyErr_SetString(ts, PyExc_ValueError, "non-ASCII character in struct format")
		return -1
	}
	fmt = asStr(format).data            // PyUnicode_1BYTE_DATA(format)
	if strings.IndexByte(fmt, 0) >= 0 { // strlen(fmt) != (size_t)PyUnicode_GET_LENGTH(format)
		PyErr_SetString(ts, asType(state.StructError),
			"embedded null character")
		return -1
	}

	f = whichtable(&fmt)

	s = 0
	size = 0
	len_ = 0
	ncodes = 0
	for c = next(); c != 0; c = next() {
		if Py_ISSPACE(c) {
			continue
		}
		if '0' <= c && c <= '9' {
			num = int(c - '0')
			for c = next(); '0' <= c && c <= '9'; c = next() {
				/* overflow-safe version of
				   if (num*10 + (c - '0') > PY_SSIZE_T_MAX) { ... } */
				if num >= math.MaxInt/10 && (num > math.MaxInt/10 ||
					int(c-'0') > math.MaxInt%10) {
					goto overflow
				}
				num = num*10 + int(c-'0')
			}
			if c == 0 {
				PyErr_SetString(ts, asType(state.StructError),
					"repeat count given without format specifier")
				return -1
			}
		} else {
			num = 1
		}

		s--
		e = getentry(ts, state, fmt[s:], f)
		if e == nil {
			return -1
		}

		switch c {
		case 's', 'p':
			if len_ == math.MaxInt { // PY_SSIZE_T_MAX
				goto overflow
			}
			len_++
			ncodes++
		case 'x':
		default:
			if num > math.MaxInt-len_ { // PY_SSIZE_T_MAX
				goto overflow
			}
			len_ += num
			if num != 0 {
				ncodes++
			}
		}

		itemsize = e.size
		size = align(size, fmt[s:], e)
		if size == -1 {
			goto overflow
		}
		s += len(e.format)

		/* if (size + num * itemsize > PY_SSIZE_T_MAX) { ... } */
		if num > (math.MaxInt-size)/itemsize {
			goto overflow
		}
		size += num * itemsize
	}

	/* check for overflow */
	if (ncodes + 1) > (uint(math.MaxInt) / sizeofFormatcode) {
		PyErr_NoMemory(ts)
		return -1
	}

	// PyMem_Malloc((ncodes + 1) * sizeof(formatcode))
	codes = make([]formatcode, ncodes+1)
	codes0 = codes
	s = 0
	size = 0
	for c = next(); c != 0; c = next() {
		if Py_ISSPACE(c) {
			continue
		}
		if '0' <= c && c <= '9' {
			num = int(c - '0')
			for c = next(); '0' <= c && c <= '9'; c = next() {
				num = num*10 + int(c-'0')
			}
		} else {
			num = 1
		}

		s--
		e = getentry(ts, state, fmt[s:], f)

		size = align(size, fmt[s:], e)
		s += len(e.format)
		if c == 's' || c == 'p' {
			codes[0].offset = size
			codes[0].size = num
			codes[0].fmtdef = e
			codes[0].repeat = 1
			codes = codes[1:]
			size += num
		} else if c == 'x' {
			size += num
		} else if num != 0 {
			codes[0].offset = size
			codes[0].size = e.size
			codes[0].fmtdef = e
			codes[0].repeat = num
			codes = codes[1:]
			size += e.size * num
		}
	}
	codes[0].fmtdef = nil
	codes[0].offset = size
	codes[0].size = 0
	codes[0].repeat = 0

	/* Free any s_codes value left over from a previous initialization. */
	self.s_codes = codes0
	self.s_size = size
	self.s_len = len_
	self.s_format = format

	return 0

overflow:
	PyErr_SetString(ts, asType(state.StructError),
		"total struct size too long")
	return -1
}

// set_format validates format, a str or bytes object, and prepares self
// with it (C's set_format, to be moved to Struct_impl when
// Struct___init__ and s_new are removed).
func set_format(ts *ThreadState, self *PyStructObject, format Value) int {
	if PyUnicode_Check(format) {
		// PyUnicode_FromObject coerces a subclass of str to str.
		format = PyUnicode_FromObject(ts, format)
		if format.IsNULL() {
			return -1
		}
	} else if PyBytes_Check(format) {
		format = PyUnicode_DecodeASCII(ts, PyBytes_AS_STRING(format), cstr("surrogateescape"))
		if format.IsNULL() {
			return -1
		}
	} else {
		PyErr_Format(ts, PyExc_TypeError,
			"Struct() argument 1 must be a str or bytes object, "+
				"not %T",
			format)
		return -1
	}
	if prepare_s(ts, self, format) != 0 {
		return -1
	}
	return 0
}

// structAlloc is the allocation of a Struct of type, half initialized
// (the tp_alloc and the field initialization of Struct_impl and s_new).
func structAlloc(ts *ThreadState, type_ *TypeObject) Value {
	self := PyType_GenericAlloc(ts, type_, 0)
	if !self.IsNULL() {
		s := PyStructObject_CAST(self)
		s.s_format = NULL
		s.s_codes = nil
		s.s_size = -1
		s.s_len = -1
		s.init_called = false
	}
	return self
}

// Struct_impl is the Struct.__new__ of Argument Clinic.
func Struct_impl(ts *ThreadState, type_ *TypeObject, format Value) Value {
	self := structAlloc(ts, type_)
	if self.IsNULL() {
		return NULL
	}
	if set_format(ts, PyStructObject_CAST(self), format) < 0 {
		return NULL
	}
	return self
}

// Struct_new_wrapper is the Argument Clinic wrapper of Struct.__new__,
// C's Struct.
func Struct_new_wrapper(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	var argsbuf [1]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	var format Value

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &Struct___init___parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	format = fastargs[0]
	return_value = Struct_impl(ts, type_, format)

exit:
	return return_value
}

func s_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	if !isFunc(type_.TpNew, s_new) {
		/* Struct.__new__() was called explicitly in a subclass' __new__(). */
		return Struct_new_wrapper(ts, type_, args, kwds)
	}

	format := NULL
	if PyTuple_GET_SIZE(args) == 1 && (kwds == nil || PyDict_GET_SIZE(kwds) == 0) {
		format = asTuple(args.value()).ObItem[0]
	} else if PyTuple_GET_SIZE(args) == 0 && kwds != nil && PyDict_GET_SIZE(kwds) == 1 {
		if PyDict_GetItemStringRef(ts, kwds.value(), "format", &format) < 0 {
			return NULL
		}
	}
	if format.IsNULL() && !isFunc(type_.TpInit, s_init) {
		nargs := PyTuple_GET_SIZE(args)
		if kwds != nil {
			nargs += PyDict_GET_SIZE(kwds)
		}
		if nargs > 1 {
			if PyErr_WarnFormat(ts, PyExc_DeprecationWarning, 1,
				"Struct() takes at most 1 argument (%zd given)", nargs) != 0 {
				return NULL
			}
		} else {
			if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
				"Struct() missing required argument 'format' (pos 1)", 1) != 0 {
				return NULL
			}
		}
	}

	self := structAlloc(ts, type_)
	if self.IsNULL() {
		return NULL
	}
	if !format.IsNULL() && set_format(ts, PyStructObject_CAST(self), format) < 0 {
		if isFunc(type_.TpInit, s_init) {
			/* No custom __init__() method, so __new__() should do
			 * all the work. */
			return NULL
		}
		exc := PyErr_GetRaisedException(ts)
		PyStructObject_CAST(self).s_format = NULL // Py_CLEAR(self->s_format)
		if PyErr_WarnFormat(ts, PyExc_DeprecationWarning, 1,
			"Invalid 'format' argument for Struct.__new__(): %S", exc) != 0 {
			return NULL
		}
	}
	return self
}

/*[clinic input]
Struct.__init__

    format: object

Create a compiled struct object.

Return a new Struct object which writes and reads binary data according to
the format string.

See help(struct) for more on format strings.
[clinic start generated code]*/

func Struct___init___impl(ts *ThreadState, self *PyStructObject, format Value) int {
	if self.s_format.IsNULL() {
		if set_format(ts, self, format) < 0 {
			return -1
		}
	} else if !same_format(self, format) {
		msg := "Different format arguments for __new__() and __init__() " +
			"methods of Struct"
		if self.init_called {
			msg = "Re-initialization of Struct by calling the __init__() method " +
				"will not work in future Python versions"
		}
		if PyErr_WarnEx(ts, PyExc_FutureWarning, msg, 1) != 0 {
			return -1
		}
		if set_format(ts, self, format) < 0 {
			return -1
		}
	}
	self.init_called = true
	return 0
}

// same_format reports whether the str or bytes format is the format self
// was prepared with.
func same_format(self *PyStructObject, format Value) bool {
	s := asStr(self.s_format)
	size := len(s.data) // PyUnicode_GET_LENGTH, which IS_ASCII makes len
	data := s.data      // PyUnicode_1BYTE_DATA
	if PyUnicode_Check(format) && PyUnicode_IS_ASCII(asStr(format)) {
		f := asStr(format)
		return len(f.data) == size && f.data == data
	}
	if PyBytes_Check(format) {
		return PyBytes_GET_SIZE(format) == size && PyBytes_AS_STRING(format) == data
	}
	return false
}

func s_init(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	if !PyStructObject_CAST(self).init_called &&
		isFunc(Py_TYPE(self).TpInit, s_init) &&
		!PyStructObject_CAST(self).s_format.IsNULL() {
		/* Struct.__init__() was called implicitly.
		 * __new__() already did all the work. */
		PyStructObject_CAST(self).init_called = true
		return 0
	}
	/* Struct.__init__() was called explicitly. */
	return Struct___init__(ts, self, args, kwargs)
}

func s_unpack_internal(ts *ThreadState, soself *PyStructObject, startfrom []byte,
	state *_structmodulestate) Value {
	i := 0
	result := PyTuple_New(soself.s_len)

	for ci := 0; soself.s_codes[ci].fmtdef != nil; ci++ {
		code := &soself.s_codes[ci]
		e := code.fmtdef
		res := startfrom[code.offset:]
		j := code.repeat
		for ; j > 0; j-- {
			var v Value
			if e.format == "s" {
				v = bytesCopy(res[:code.size])
			} else if e.format == "p" {
				var n int
				if code.size == 0 {
					n = 0
				} else {
					n = int(res[0])
					if n >= code.size {
						n = code.size - 1
					}
				}
				// orochi: res + 1 is past the end of the data when the
				// field of size 0 is the last one (n is 0 then).
				v = bytesCopy(res[min(1, len(res)):][:n])
			} else {
				v = e.unpack(ts, state, res, e)
			}
			if v.IsNULL() {
				goto fail
			}
			PyTuple_SET_ITEM(result, i, v)
			i++
			res = res[code.size:]
		}
	}

	return result.value()
fail:
	return NULL
}

// ENSURE_STRUCT_IS_READY reports whether the Struct self is initialized,
// raising RuntimeError when it is not (C's macro, whose return NULL the
// callers make).
func ENSURE_STRUCT_IS_READY(ts *ThreadState, self *PyStructObject) bool {
	if self.s_codes == nil {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"Struct object is not initialized")
		return false
	}
	return true
}

/*[clinic input]
Struct.unpack

    buffer: Py_buffer
    /

Return a tuple containing unpacked values.

Unpack according to the format string Struct.format. The buffer's size
in bytes must be Struct.size.

See help(struct) for more on format strings.
[clinic start generated code]*/

func Struct_unpack_impl(ts *ThreadState, self *PyStructObject, buffer *Py_buffer) Value {
	state := get_struct_state_structinst(ts, valueOf(self))
	if state == nil {
		return NULL
	}
	if !ENSURE_STRUCT_IS_READY(ts, self) {
		return NULL
	}
	if buffer.Len != self.s_size {
		return PyErr_Format(ts, asType(state.StructError),
			"unpack requires a buffer of %zd bytes",
			self.s_size)
	}
	return s_unpack_internal(ts, self, buffer.Buf, state)
}

/*[clinic input]
Struct.unpack_from

    buffer: Py_buffer
    offset: Py_ssize_t = 0

Return a tuple containing unpacked values.

Values are unpacked according to the format string Struct.format.

The buffer's size in bytes, starting at position offset, must be
at least Struct.size.

See help(struct) for more on format strings.
[clinic start generated code]*/

func Struct_unpack_from_impl(ts *ThreadState, self *PyStructObject, buffer *Py_buffer,
	offset int) Value {
	state := get_struct_state_structinst(ts, valueOf(self))
	if state == nil {
		return NULL
	}
	if !ENSURE_STRUCT_IS_READY(ts, self) {
		return NULL
	}

	if offset < 0 {
		if offset+self.s_size > 0 {
			return PyErr_Format(ts, asType(state.StructError),
				"not enough data to unpack %zd bytes at offset %zd",
				self.s_size,
				offset)
		}

		if offset+buffer.Len < 0 {
			return PyErr_Format(ts, asType(state.StructError),
				"offset %zd out of range for %zd-byte buffer",
				offset,
				buffer.Len)
		}
		offset += buffer.Len
	}

	if (buffer.Len - offset) < self.s_size {
		return PyErr_Format(ts, asType(state.StructError),
			"unpack_from requires a buffer of at least %zu bytes for "+
				"unpacking %zd bytes at offset %zd "+
				"(actual buffer size is %zd)",
			uint(self.s_size)+uint(offset),
			self.s_size,
			offset,
			buffer.Len)
	}
	return s_unpack_internal(ts, self, buffer.Buf[offset:], state)
}

// struct_unpack_from_data is Struct_unpack_from_impl with the buffer's
// data already at hand, for callers whose object needs no exported
// buffer.
func struct_unpack_from_data(ts *ThreadState, self *PyStructObject, data []byte,
	offset int) Value {
	state := get_struct_state_structinst(ts, valueOf(self))
	if state == nil {
		return NULL
	}
	if !ENSURE_STRUCT_IS_READY(ts, self) {
		return NULL
	}

	if offset < 0 {
		if offset+self.s_size > 0 {
			return PyErr_Format(ts, asType(state.StructError),
				"not enough data to unpack %zd bytes at offset %zd",
				self.s_size,
				offset)
		}

		if offset+len(data) < 0 {
			return PyErr_Format(ts, asType(state.StructError),
				"offset %zd out of range for %zd-byte buffer",
				offset,
				len(data))
		}
		offset += len(data)
	}

	if (len(data) - offset) < self.s_size {
		return PyErr_Format(ts, asType(state.StructError),
			"unpack_from requires a buffer of at least %zu bytes for "+
				"unpacking %zd bytes at offset %zd "+
				"(actual buffer size is %zd)",
			uint(self.s_size)+uint(offset),
			self.s_size,
			offset,
			len(data))
	}
	return s_unpack_internal(ts, self, data[offset:], state)
}

/* Unpack iterator type */

// unpackiterobject is the iterator of iter_unpack.
type unpackiterobject struct {
	Object
	so    *PyStructObject
	buf   Py_buffer
	index int
	// orochi: exportState tracks the buffer the iterator keeps past the
	// call that acquired it (memoryview_exports.go); a dropped iterator
	// gives it back through the state's Go cleanup, as CPython's dealloc
	// does.
	exportState *memoryview_export_state
}

// unpackiterobject_CAST returns the unpack iterator that op refers to.
func unpackiterobject_CAST(op Value) *unpackiterobject { return cast[unpackiterobject](op.O) }

func unpackiter_len(ts *ThreadState, op Value) Value {
	var len_ int
	self := unpackiterobject_CAST(op)
	if self.so == nil || self.so.s_size == 0 {
		// orochi: s_size is 0 when Struct.__init__ has given the Struct the
		// format of no items since; C divides by it.
		len_ = 0
	} else {
		len_ = (self.buf.Len - self.index) / self.so.s_size
	}
	return PyLong_FromSsize_t(len_)
}

var unpackiter_methods = []PyMethodDef{
	{MlName: "__length_hint__", MlMeth: methNoargs(unpackiter_len), MlFlags: METH_NOARGS},
}

func unpackiter_iternext(ts *ThreadState, op Value) Value {
	self := unpackiterobject_CAST(op)
	state := get_struct_state_iterinst(ts, op)
	if state == nil {
		return NULL
	}
	var result Value
	if self.so == nil {
		return NULL
	}
	if self.index >= self.buf.Len {
		/* Iterator exhausted */
		self.so = nil
		unpackiter_release_export(ts, self)
		return NULL
	}
	// orochi: Struct.__init__ may have given the Struct another format since,
	// for which C reads past the buffer or never ends. iter_unpack's checks
	// are repeated here.
	if self.so.s_size == 0 {
		return PyErr_Format(ts, asType(state.StructError),
			"cannot iteratively unpack with a struct of length 0")
	}
	if self.buf.Len-self.index < self.so.s_size {
		return PyErr_Format(ts, asType(state.StructError),
			"iterative unpacking requires a buffer of "+
				"a multiple of %zd bytes",
			self.so.s_size)
	}
	result = s_unpack_internal(ts, self.so,
		self.buf.Buf[self.index:],
		state)
	self.index += self.so.s_size
	return result
}

// unpackiter_type is _struct.unpack_iterator (CPython's
// unpackiter_type_slots and unpackiter_type_spec; orochi: a static type,
// see the header).
var unpackiter_type TypeObject

/*[clinic input]
Struct.iter_unpack

    buffer: object
    /

Return an iterator yielding tuples.

Tuples are unpacked from the given bytes source, like a repeated
invocation of unpack_from().

Requires that the bytes length be a multiple of the struct size.
[clinic start generated code]*/

func Struct_iter_unpack_impl(ts *ThreadState, self *PyStructObject, buffer Value) Value {
	state := get_struct_state_structinst(ts, valueOf(self))
	if state == nil {
		return NULL
	}
	var iter *unpackiterobject
	if !ENSURE_STRUCT_IS_READY(ts, self) {
		return NULL
	}

	if self.s_size == 0 {
		return PyErr_Format(ts, asType(state.StructError),
			"cannot iteratively unpack with a struct of length 0")
	}

	op := PyType_GenericAlloc(ts, asType(state.unpackiter_type), 0)
	if op.IsNULL() {
		return NULL
	}
	iter = unpackiterobject_CAST(op)

	if PyObject_GetBuffer(ts, buffer, &iter.buf, PyBUF_SIMPLE) < 0 {
		return NULL
	}
	if self.s_size == 0 {
		// orochi: the exporter's __buffer__ has called Struct.__init__; C
		// divides by 0.
		PyBuffer_Release(ts, &iter.buf)
		return PyErr_Format(ts, asType(state.StructError),
			"cannot iteratively unpack with a struct of length 0")
	}
	if iter.buf.Len%self.s_size != 0 {
		PyErr_Format(ts, asType(state.StructError),
			"iterative unpacking requires a buffer of "+
				"a multiple of %zd bytes",
			self.s_size)
		// orochi: C's Py_DECREF(iter) releases the buffer in
		// unpackiter_dealloc (see the header).
		PyBuffer_Release(ts, &iter.buf)
		return NULL
	}
	iter.so = self
	iter.index = 0
	memoryview_track_unpackiter(ts, iter)
	return op
}

// unpackiter_release_export gives back the buffer of an exhausted
// iterator, exactly once across the explicit release here, the Go cleanup
// of a dropped iterator and a scan release (memoryview_exports.go).
func unpackiter_release_export(ts *ThreadState, self *unpackiterobject) {
	st := self.exportState
	if st == nil {
		PyBuffer_Release(ts, &self.buf)
		return
	}
	self.buf.Obj = NULL
	if memoryview_export_withdraw(st) {
		if buf := st.releaseBuffer(); buf != nil {
			PyBuffer_Release(ts, buf)
		}
	}
}

/*
 * Guts of the pack function.
 *
 * Takes a struct object, a tuple of arguments, and offset in that tuple of
 * argument for where to start processing the arguments for packing, and a
 * character buffer for writing the packed data.  The caller must ensure
 * that the buffer may contain the required length for packing the arguments.
 * 0 is returned on success, 1 is returned if there is an error.
 *
 */
// orochi: buf is the rest of the buffer from where the data goes (see the
// header for the count byte of a Pascal string of size 0).
func s_pack_internal(ts *ThreadState, soself *PyStructObject, args []Value, offset int,
	buf []byte, state *_structmodulestate) int {
	/* XXX(nnorwitz): why does i need to be a local?  can we use
	   the offset parameter or do we need the wider width? */
	var i int

	clear(buf[:soself.s_size]) // memset(buf, '\0', soself->s_size)
	i = offset
	// orochi: the codes that the caller has checked args and buf against. An
	// __index__, __float__ or __bool__ of an argument can call
	// Struct.__init__, which replaces them; C goes on with freed memory.
	s_codes := soself.s_codes
	for ci := 0; s_codes[ci].fmtdef != nil; ci++ {
		code := &s_codes[ci]
		e := code.fmtdef
		res := buf[code.offset:]
		j := code.repeat
		for ; j > 0; j-- {
			v := args[i]
			i++
			if e.format == "s" {
				var n int
				var isstring bool
				var p []byte
				isstring = PyBytes_Check(v)
				if !isstring && !PyByteArray_Check(v) {
					PyErr_SetString(ts, asType(state.StructError),
						"argument for 's' must be a bytes object")
					return -1
				}
				if isstring {
					n = PyBytes_GET_SIZE(v)
					p = ucsSlice[uint8](PyBytes_AS_STRING(v))
				} else {
					n = PyByteArray_GET_SIZE(v)
					p = PyByteArray_AS_STRING(v)
				}
				if n > code.size {
					n = code.size
				}
				if n > 0 {
					copy(res[:n], p)
				}
			} else if e.format == "p" {
				var n int
				var isstring bool
				var p []byte
				isstring = PyBytes_Check(v)
				if !isstring && !PyByteArray_Check(v) {
					PyErr_SetString(ts, asType(state.StructError),
						"argument for 'p' must be a bytes object")
					return -1
				}
				if isstring {
					n = PyBytes_GET_SIZE(v)
					p = ucsSlice[uint8](PyBytes_AS_STRING(v))
				} else {
					n = PyByteArray_GET_SIZE(v)
					p = PyByteArray_AS_STRING(v)
				}
				if code.size == 0 {
					n = 0
				} else if n > (code.size - 1) {
					n = code.size - 1
				}
				if n > 0 {
					copy(res[1:1+n], p)
				}
				if n > 255 {
					n = 255
				}
				// orochi: n is 0 whenever the field's size is 0, so *res
				// is in bounds here.
				if n > 0 {
					res[0] = byte(n) // Py_SAFE_DOWNCAST(n, Py_ssize_t, unsigned char)
				}
			} else {
				if e.pack(ts, state, res, v, e) < 0 {
					if PyLong_Check(v) && PyErr_ExceptionMatches(ts, PyExc_OverflowError) {
						PyErr_SetString(ts, asType(state.StructError),
							"int too large to convert")
					}
					return -1
				}
			}
			res = res[code.size:]
		}
	}

	/* Success */
	return 0
}

const s_pack__doc__ = "pack($self, /, *values)\n" +
	"--\n" +
	"\n" +
	"Pack values and return the packed bytes.\n" +
	"\n" +
	"Return a bytes object containing the provided values packed\n" +
	"according to the struct format string.  See help(struct) for more on\n" +
	"format strings."

func s_pack(ts *ThreadState, self Value, args []Value) Value {
	var soself *PyStructObject
	nargs := len(args)
	state := get_struct_state_structinst(ts, self)
	if state == nil {
		return NULL
	}

	/* Validate arguments. */
	soself = PyStructObject_CAST(self)
	if !ENSURE_STRUCT_IS_READY(ts, soself) {
		return NULL
	}
	if nargs != soself.s_len {
		return PyErr_Format(ts, asType(state.StructError),
			"pack expected %zd items for packing (got %zd)", soself.s_len, nargs)
	}

	/* Allocate a new string. The size is exact and known before any
	 * packing, so the result is written in place rather than through a
	 * bytes writer, except for a size of one byte: C finishes its writer
	 * from the writer's small buffer, so that result is the cached
	 * character. */
	if soself.s_size == 1 {
		var small [1]byte
		if s_pack_internal(ts, soself, args, 0, small[:], state) != 0 {
			return NULL
		}
		return bytesCopy(small[:])
	}
	result := PyBytes_FromStringAndSizeNULL(ts, soself.s_size)
	if result.IsNULL() {
		return NULL
	}

	/* Call the guts */
	if s_pack_internal(ts, soself, args, 0, bytesData(result), state) != 0 {
		return NULL
	}

	return result
}

const s_pack_into__doc__ = "pack_into($self, buffer, offset, /, *values)\n" +
	"--\n" +
	"\n" +
	"Pack values and write the packed bytes into the buffer.\n" +
	"\n" +
	"Pack the provided values according to the struct format string\n" +
	"and write the packed bytes into the writable buffer starting at\n" +
	"offset.  Note that the offset is a required argument.  A negative\n" +
	"offset counts from the end of the buffer.  See help(struct) for\n" +
	"more on format strings."

// s_pack_into is Struct.pack_into, C's Struct_pack_into and
// Struct_pack_into_impl together: the fastcall wrapper parses the buffer
// and the offset before the implementation validates the count.
func s_pack_into(ts *ThreadState, self Value, args []Value) Value {
	var buffer Py_buffer
	var offset int
	nargs := len(args)
	state := get_struct_state_structinst(ts, self)
	if state == nil {
		return NULL
	}
	soself := PyStructObject_CAST(self)

	if !_PyArg_CheckPositional(ts, "pack_into", nargs, 2, math.MaxInt) { // PY_SSIZE_T_MAX
		return NULL
	}
	if PyObject_GetBuffer(ts, args[0], &buffer, PyBUF_WRITABLE) < 0 {
		_PyArg_BadArgument(ts, "pack_into", "argument 1", "read-write bytes-like object", args[0])
		return NULL
	}
	ival := -1
	if iobj := _PyNumber_Index(ts, args[1]); !iobj.IsNULL() {
		ival = PyLong_AsSsize_t(ts, iobj)
	}
	if ival == -1 && PyErr_Occurred(ts) != nil {
		PyBuffer_Release(ts, &buffer)
		return NULL
	}
	offset = ival

	return struct_pack_into_impl(ts, state, soself, &buffer, offset, args[2:])
}

// struct_pack_into_impl is C's Struct_pack_into_impl, shared by the
// method and the module function: it validates the count and the offset
// and packs.
func struct_pack_into_impl(ts *ThreadState, state *_structmodulestate, soself *PyStructObject,
	buffer *Py_buffer, offset int, values []Value) Value {
	if !ENSURE_STRUCT_IS_READY(ts, soself) {
		PyBuffer_Release(ts, buffer)
		return NULL
	}
	if len(values) != soself.s_len {
		PyErr_Format(ts, asType(state.StructError),
			"pack_into expected %zd items for packing (got %zd)",
			soself.s_len, len(values))
		PyBuffer_Release(ts, buffer)
		return NULL
	}

	/* Support negative offsets. */
	if offset < 0 {
		/* Check that negative offset is low enough to fit data */
		if offset+soself.s_size > 0 {
			PyErr_Format(ts, asType(state.StructError),
				"no space to pack %zd bytes at offset %zd",
				soself.s_size,
				offset)
			PyBuffer_Release(ts, buffer)
			return NULL
		}

		/* Check that negative offset is not crossing buffer boundary */
		if offset+buffer.Len < 0 {
			PyErr_Format(ts, asType(state.StructError),
				"offset %zd out of range for %zd-byte buffer",
				offset,
				buffer.Len)
			PyBuffer_Release(ts, buffer)
			return NULL
		}

		offset += buffer.Len
	}

	/* Check boundaries */
	if (buffer.Len - offset) < soself.s_size {
		PyErr_Format(ts, asType(state.StructError),
			"pack_into requires a buffer of at least %zu bytes for "+
				"packing %zd bytes at offset %zd "+
				"(actual buffer size is %zd)",
			uint(soself.s_size)+uint(offset),
			soself.s_size,
			offset,
			buffer.Len)
		PyBuffer_Release(ts, buffer)
		return NULL
	}

	/* Call the guts */
	if s_pack_internal(ts, soself, values, 0, buffer.Buf[offset:buffer.Len], state) != 0 {
		PyBuffer_Release(ts, buffer)
		return NULL
	}

	PyBuffer_Release(ts, buffer)
	return Py_None
}

const s_sizeof__doc__ = "__sizeof__($self, /)\n" +
	"--\n" +
	"\n" +
	""

func s_sizeof(ts *ThreadState, op Value) Value {
	self := PyStructObject_CAST(op)
	if !ENSURE_STRUCT_IS_READY(ts, self) {
		return NULL
	}
	size := uint(Py_TYPE(op).TpBasicsize) + sizeofFormatcode // _PyObject_SIZE(Py_TYPE(self)) + sizeof(formatcode)
	for ci := 0; self.s_codes[ci].fmtdef != nil; ci++ {
		size += sizeofFormatcode
	}
	return PyLong_FromSize_t(size)
}

func s_repr(ts *ThreadState, op Value) Value {
	self := PyStructObject_CAST(op)
	if !ENSURE_STRUCT_IS_READY(ts, self) {
		return NULL
	}
	return PyUnicode_FromFormat(ts, "%s(%R)", _PyType_Name(Py_TYPE(op)), self.s_format)
}

/* List of functions */

var s_methods = []PyMethodDef{
	STRUCT_ITER_UNPACK_METHODDEF,
	{MlName: "pack", MlMeth: methFastcall(s_pack), MlFlags: METH_FASTCALL, MlDoc: s_pack__doc__},
	{MlName: "pack_into", MlMeth: methFastcall(s_pack_into), MlFlags: METH_FASTCALL, MlDoc: s_pack_into__doc__},
	STRUCT_UNPACK_METHODDEF,
	STRUCT_UNPACK_FROM_METHODDEF,
	{MlName: "__sizeof__", MlMeth: methNoargs(s_sizeof), MlFlags: METH_NOARGS, MlDoc: s_sizeof__doc__},
}

// orochi: s_members holds only __weaklistoffset__, which becomes
// PyStructType's TpWeaklistoffset and the weak reference list of its
// layout.

// s_members has the format and size members of 3.15: format is
// Py_T_OBJECT_EX of s_format, read-only, and size Py_T_PYSSIZET of
// s_size, read-only (orochi: their Get functions read the fields).
var s_members = []PyMemberDef{
	{
		Name:     "format",
		Get:      struct_format_member,
		Flags:    Py_READONLY,
		ReadOnly: true,
		Doc:      "struct format string",
	},
	{
		Name:     "size",
		Get:      struct_size_member,
		Flags:    Py_READONLY,
		ReadOnly: true,
		Doc:      "struct size in bytes",
	},
}

// struct_format_member is the read of the format member (PyMember_GetOne
// for Py_T_OBJECT_EX of s_format): the str of the format, or
// AttributeError for a half-initialized Struct, whose s_format is NULL.
func struct_format_member(ts *ThreadState, op Value) Value {
	self := PyStructObject_CAST(op)
	if self.s_format.IsNULL() {
		PyErr_Format(ts, PyExc_AttributeError,
			"'%T' object has no attribute 'format'",
			op)
		return NULL
	}
	return self.s_format
}

// struct_size_member is the read of the size member (PyMember_GetOne for
// Py_T_PYSSIZET of s_size).
func struct_size_member(ts *ThreadState, op Value) Value {
	return PyLong_FromSsize_t(PyStructObject_CAST(op).s_size)
}

// s__doc__ is C's Struct__doc__ (orochi: the type's TpDoc carries the
// clinic text, whose signature line __doc__ splits off).
const s__doc__ = "Struct(format)\n" +
	"--\n" +
	"\n" +
	"Create a compiled struct object.\n" +
	"\n" +
	"Return a new Struct object which writes and reads binary data according\n" +
	"to the format string.  See help(struct) for more on format strings."

// PyStructType is _struct.Struct (CPython's PyStructType_slots and
// PyStructType_spec; orochi: a static type, see the header).
var PyStructType TypeObject

/* ---- Standalone functions  ---- */

const MAXCACHE = 100

func cache_struct_converter(ts *ThreadState, module, fmt Value, ptr **PyStructObject) int {
	var s_object Value
	state := get_struct_state(module)

	if fmt.IsNULL() {
		*ptr = nil // Py_SETREF(*ptr, NULL)
		return 1
	}

	/* Use a str cache key: an equal str and bytes would collide and be
	   compared, raising BytesWarning under -bb. */
	key := fmt
	if PyBytes_Check(fmt) {
		key = PyUnicode_DecodeASCII(ts, PyBytes_AS_STRING(fmt), cstr("surrogateescape"))
		if key.IsNULL() {
			return 0
		}
	}

	if PyDict_GetItemRef(ts, state.cache, key, &s_object) < 0 {
		return 0
	}
	if !s_object.IsNULL() {
		*ptr = PyStructObject_CAST(s_object)
		return Py_CLEANUP_SUPPORTED
	}

	s_object = PyObject_CallOneArg(ts, state.PyStructType, key)
	if !s_object.IsNULL() {
		if PyDict_GET_SIZE(asDict(state.cache)) >= MAXCACHE {
			PyDict_Clear(state.cache)
		}
		/* Attempt to cache the result */
		if PyDict_SetItem(ts, state.cache, key, s_object) == -1 {
			PyErr_Clear(ts)
		}
		*ptr = PyStructObject_CAST(s_object)
		return Py_CLEANUP_SUPPORTED
	}
	return 0
}

/*[clinic input]
_clearcache

Clear the internal cache.
[clinic start generated code]*/

func _clearcache_impl(ts *ThreadState, module Value) Value {
	PyDict_Clear(get_struct_state(module).cache)
	return Py_None
}

/*[clinic input]
calcsize -> Py_ssize_t

    format as s_object: cache_struct
    /

Return size in bytes of the struct described by the format string.
[clinic start generated code]*/

// struct_calcsize_impl is C's calcsize_impl (orochi: see the header for
// the name).
func struct_calcsize_impl(ts *ThreadState, module Value, s_object *PyStructObject) int {
	return s_object.s_size
}

// struct_pack_doc is C's pack__doc__.
const struct_pack_doc = "pack($module, format, /, *values)\n" +
	"--\n" +
	"\n" +
	"Pack values and return the packed bytes.\n" +
	"\n" +
	"Return a bytes object containing the provided values packed according\n" +
	"to the format string.  See help(struct) for more on format strings."

// struct_pack is C's pack (orochi: see the header for the name).
func struct_pack(ts *ThreadState, module Value, args []Value) Value {
	var s_object *PyStructObject
	var format, result Value
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "pack", nargs, 1, math.MaxInt) { // PY_SSIZE_T_MAX
		return NULL
	}
	format = args[0]

	if cache_struct_converter(ts, module, format, &s_object) == 0 {
		return NULL
	}
	result = s_pack(ts, valueOf(s_object), args[1:])
	return result
}

// struct_pack_into_doc is C's pack_into__doc__.
const struct_pack_into_doc = "pack_into($module, format, buffer, offset, /, *values)\n" +
	"--\n" +
	"\n" +
	"Pack values and write the packed bytes into the buffer.\n" +
	"\n" +
	"Pack the provided values according to the format string and write the\n" +
	"packed bytes into the writable buffer starting at offset.  Note that the\n" +
	"offset is a required argument.  A negative offset counts from the end of\n" +
	"the buffer.  See help(struct) for more on format strings."

// struct_pack_into is C's pack_into (orochi: see the header for the
// name).
func struct_pack_into(ts *ThreadState, module Value, args []Value) Value {
	var s_object *PyStructObject
	var result Value
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "pack_into", nargs, 3, math.MaxInt) { // PY_SSIZE_T_MAX
		return NULL
	}
	if cache_struct_converter(ts, module, args[0], &s_object) == 0 {
		return NULL
	}
	// the module wrapper converts the buffer and the offset before
	// pack_into_impl, C's Struct_pack_into_impl, validates the count.
	var buffer Py_buffer
	if PyObject_GetBuffer(ts, args[1], &buffer, PyBUF_WRITABLE) < 0 {
		_PyArg_BadArgument(ts, "pack_into", "argument 2", "read-write bytes-like object", args[1])
		return NULL
	}
	ival := -1
	if iobj := _PyNumber_Index(ts, args[2]); !iobj.IsNULL() {
		ival = PyLong_AsSsize_t(ts, iobj)
	}
	if ival == -1 && PyErr_Occurred(ts) != nil {
		PyBuffer_Release(ts, &buffer)
		return NULL
	}
	state := get_struct_state(module)
	result = struct_pack_into_impl(ts, state, s_object, &buffer, ival, args[3:])
	return result
}

/*[clinic input]
unpack

    format as s_object: cache_struct
    buffer: Py_buffer
    /

Return a tuple containing values unpacked according to the format string.

The buffer's size in bytes must be calcsize(format).

See help(struct) for more on format strings.
[clinic start generated code]*/

// struct_unpack_impl is C's unpack_impl (orochi: see the header for the
// name).
func struct_unpack_impl(ts *ThreadState, module Value, s_object *PyStructObject, buffer *Py_buffer) Value {
	return Struct_unpack_impl(ts, s_object, buffer)
}

/*[clinic input]
unpack_from

    format as s_object: cache_struct
    /
    buffer: Py_buffer
    offset: Py_ssize_t = 0

Return a tuple containing values unpacked according to the format string.

The buffer's size, minus offset, must be at least calcsize(format).

See help(struct) for more on format strings.
[clinic start generated code]*/

// struct_unpack_from_impl is C's unpack_from_impl (orochi: see the
// header for the name).
func struct_unpack_from_impl(ts *ThreadState, module Value, s_object *PyStructObject,
	buffer *Py_buffer, offset int) Value {
	return Struct_unpack_from_impl(ts, s_object, buffer, offset)
}

/*[clinic input]
iter_unpack

    format as s_object: cache_struct
    buffer: object
    /

Return an iterator yielding tuples unpacked from the given bytes.

The bytes are unpacked according to the format string, like
a repeated invocation of unpack_from().

Requires that the bytes length be a multiple of the format struct size.
[clinic start generated code]*/

// struct_iter_unpack_impl is C's iter_unpack_impl (orochi: see the
// header for the name).
func struct_iter_unpack_impl(ts *ThreadState, module Value, s_object *PyStructObject,
	buffer Value) Value {
	return Struct_iter_unpack(ts, valueOf(s_object), buffer)
}

// struct_module_functions is C's module_functions.
var struct_module_functions = []PyMethodDef{
	_CLEARCACHE_METHODDEF,
	CALCSIZE_METHODDEF,
	ITER_UNPACK_METHODDEF,
	{MlName: "pack", MlMeth: methFastcall(struct_pack), MlFlags: METH_FASTCALL, MlDoc: struct_pack_doc},
	{MlName: "pack_into", MlMeth: methFastcall(struct_pack_into), MlFlags: METH_FASTCALL, MlDoc: struct_pack_into_doc},
	UNPACK_METHODDEF,
	UNPACK_FROM_METHODDEF,
}

/* Module initialization */

// struct_module_doc is C's module_doc.
const struct_module_doc = "Functions to convert between Python values and C structs.\n" +
	"Python bytes objects are used to hold the data representing the C struct.\n" +
	"The format string (explained below) describes the layout of data\n" +
	"in the C struct.\n" +
	"\n" +
	"The optional first format char indicates byte order, size and alignment:\n" +
	"  @: native order, size & alignment (default)\n" +
	"  =: native order, std. size & alignment\n" +
	"  <: little-endian, std. size & alignment\n" +
	"  >: big-endian, std. size & alignment\n" +
	"  !: same as >\n" +
	"\n" +
	"The remaining characters indicate types of args and must match exactly;\n" +
	"these can be preceded by a decimal repeat count:\n" +
	"  x: pad byte (no data); c: char; b: signed byte; B: unsigned byte;\n" +
	"  ?: _Bool; h: short; H: unsigned short; i: int; I: unsigned int;\n" +
	"  l: long; L: unsigned long; q: long long; Q: unsigned long long;\n" +
	"  f: float; d: double; e: half-float;\n" +
	"  F: float complex; D: double complex.\n" +
	"Special cases (preceding decimal count indicates length):\n" +
	"  s: byte string (array of char); p: Pascal string (with count byte).\n" +
	"Special cases (only available in native format):\n" +
	"  n: ssize_t; N: size_t;\n" +
	"  P: an integer type that is wide enough to hold a pointer.\n" +
	"Whitespace between formats is ignored.\n" +
	"\n" +
	"The variable struct.error is an exception raised on errors.\n"

func _structmodule_exec(ts *ThreadState, m Value) int {
	// orochi: the state is the interpreter's, which _struct_get_state
	// makes the first time with the cache (C's PyDict_New() here), the
	// static types (C makes them here with PyType_FromModuleAndSpec) and
	// struct.error (C's PyErr_NewException here); see the header.
	state := _struct_get_state(ts)
	if state == nil {
		return -1
	}
	PyModule_SetState(m, state)

	if PyModule_AddType(ts, m, asType(state.PyStructType)) < 0 {
		return -1
	}

	/* init cannot fail */
	_ = _PyOnceFlag_CallOnce(ts, &endian_tables_init_once, init_endian_tables, nil)

	/* Add some symbolic constants to the module */
	if PyModule_AddObjectRef(ts, m, "error", state.StructError) < 0 {
		return -1
	}

	return 0
}

// _structmodule is the definition of the _struct module.
var _structmodule = PyModuleDef{
	MName:    "_struct",
	MDoc:     struct_module_doc,
	MMethods: struct_module_functions,
	MExec:    _structmodule_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__struct makes the _struct module.
func PyInit__struct(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_structmodule)
}

/* Modules/clinic/_struct.c.h */

const Struct___init____doc__ = "Struct(format)\n" +
	"--\n" +
	"\n" +
	"Create a compiled struct object.\n" +
	"\n" +
	"Return a new Struct object which writes and reads binary data according to\n" +
	"the format string.\n" +
	"\n" +
	"See help(struct) for more on format strings."

// Struct___init___parser describes the parameters of Struct.__init__.
var Struct___init___parser = _PyArg_Parser{
	keywords: []string{"format"},
	fname:    "Struct",
}

// Struct___init__ is the parsing of Struct.__init__'s arguments that
// Argument Clinic generates.
func Struct___init__(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	return_value := -1
	var argsbuf [1]Value
	var fastargs []Value
	nargs := PyTuple_GET_SIZE(args)
	var format Value

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &Struct___init___parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	format = fastargs[0]
	return_value = Struct___init___impl(ts, PyStructObject_CAST(self), format)

exit:
	return return_value
}

const Struct_unpack__doc__ = "unpack($self, buffer, /)\n" +
	"--\n" +
	"\n" +
	"Return a tuple containing unpacked values.\n" +
	"\n" +
	"Unpack according to the struct format string.  The buffer's\n" +
	"size in bytes must be the struct size.  See help(struct) for more on\n" +
	"format strings."

// Struct_unpack is the parsing of Struct.unpack's argument that Argument
// Clinic generates.
func Struct_unpack(ts *ThreadState, self Value, arg Value) Value {
	return_value := NULL
	var buffer Py_buffer

	if PyObject_GetBuffer(ts, arg, &buffer, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	return_value = Struct_unpack_impl(ts, PyStructObject_CAST(self), &buffer)

exit:
	/* Cleanup for buffer */
	if !buffer.Obj.IsNULL() {
		PyBuffer_Release(ts, &buffer)
	}

	return return_value
}

const Struct_unpack_from__doc__ = "unpack_from($self, /, buffer, offset=0)\n" +
	"--\n" +
	"\n" +
	"Return a tuple containing unpacked values.\n" +
	"\n" +
	"Values are unpacked according to the struct format string.  The\n" +
	"buffer's size in bytes, starting at position offset, must be at\n" +
	"least the struct size.  A negative offset counts from the end of\n" +
	"the buffer.  See help(struct) for more on format strings."

// Struct_unpack_from_parser describes the parameters of Struct.unpack_from.
var Struct_unpack_from_parser = _PyArg_Parser{
	keywords: []string{"buffer", "offset"},
	fname:    "unpack_from",
}

// struct_unpack_from_fast is Struct_unpack_from for an exact bytes or
// bytearray buffer: their memory is contiguous without a Py_buffer, but
// a bytearray's exports still pin it while the offset conversion may run
// Python code, exactly as the exported buffer of the general path does.
func struct_unpack_from_fast(ts *ThreadState, self *PyStructObject, args []Value, noptargs int) Value {
	// The export pin matters only while the offset conversion can run
	// Python code; an exact int index needs no conversion at all.
	baobj := NULL
	if PyByteArray_CheckExact(args[0]) && !(noptargs != 0 && PyLong_CheckExact(args[1])) && noptargs != 0 {
		baobj = args[0]
		atomic.AddInt64(&_PyByteArray_CAST(baobj).ob_exports, 1)
	}
	offset := 0
	if noptargs != 0 {
		ival := -1
		iobj := _PyNumber_Index(ts, args[1])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			if !baobj.IsNULL() {
				atomic.AddInt64(&_PyByteArray_CAST(baobj).ob_exports, -1)
			}
			return NULL
		}
		offset = ival
	}
	// The data is read only after the offset conversion, the last thing
	// here that can run Python code.
	var data []byte
	if PyBytes_CheckExact(args[0]) {
		data = ucsSlice[uint8](PyBytes_AS_STRING(args[0]))
	} else {
		data = PyByteArray_AS_STRING(args[0])
	}
	res := struct_unpack_from_data(ts, self, data, offset)
	if !baobj.IsNULL() {
		atomic.AddInt64(&_PyByteArray_CAST(baobj).ob_exports, -1)
	}
	return res
}

// Struct_unpack_from is the parsing of Struct.unpack_from's arguments that
// Argument Clinic generates.
func Struct_unpack_from(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 1
	var buffer Py_buffer
	offset := 0

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &Struct_unpack_from_parser,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if PyBytes_CheckExact(args[0]) || PyByteArray_CheckExact(args[0]) {
		return_value = struct_unpack_from_fast(ts, PyStructObject_CAST(self), args, noptargs)
		goto exit
	}
	if PyObject_GetBuffer(ts, args[0], &buffer, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[1])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		offset = ival
	}
skip_optional_pos:
	return_value = Struct_unpack_from_impl(ts, PyStructObject_CAST(self), &buffer, offset)

exit:
	/* Cleanup for buffer */
	if !buffer.Obj.IsNULL() {
		PyBuffer_Release(ts, &buffer)
	}

	return return_value
}

const Struct_iter_unpack__doc__ = "iter_unpack($self, buffer, /)\n" +
	"--\n" +
	"\n" +
	"Return an iterator yielding tuples.\n" +
	"\n" +
	"Tuples are unpacked from the given bytes source, like a repeated\n" +
	"invocation of unpack_from().  Requires that the bytes length be\n" +
	"a multiple of the struct size."

// Struct_iter_unpack is Struct.iter_unpack(buffer) as Argument Clinic
// generates it.
func Struct_iter_unpack(ts *ThreadState, self Value, buffer Value) Value {
	return_value := NULL

	return_value = Struct_iter_unpack_impl(ts, PyStructObject_CAST(self), buffer)

	return return_value
}

const _clearcache__doc__ = "_clearcache($module, /)\n" +
	"--\n" +
	"\n" +
	"Clear the internal cache."

// _clearcache is _clearcache() as Argument Clinic generates it.
func _clearcache(ts *ThreadState, module Value) Value {
	return _clearcache_impl(ts, module)
}

// struct_calcsize__doc__ is C's calcsize__doc__.
const struct_calcsize__doc__ = "calcsize($module, format, /)\n" +
	"--\n" +
	"\n" +
	"Return size in bytes of the struct described by the format string."

// struct_calcsize is the parsing of calcsize's argument that Argument
// Clinic generates (C's calcsize; orochi: see the header for the name).
func struct_calcsize(ts *ThreadState, module Value, arg Value) Value {
	return_value := NULL
	var s_object *PyStructObject
	var _return_value int

	if cache_struct_converter(ts, module, arg, &s_object) == 0 {
		goto exit
	}
	_return_value = struct_calcsize_impl(ts, module, s_object)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromSsize_t(_return_value)

exit:
	/* Cleanup for s_object */

	return return_value
}

// struct_unpack__doc__ is C's unpack__doc__.
const struct_unpack__doc__ = "unpack($module, format, buffer, /)\n" +
	"--\n" +
	"\n" +
	"Return a tuple containing values unpacked according to the format string.\n" +
	"\n" +
	"The buffer's size in bytes must be calcsize(format).  See help(struct)\n" +
	"for more on format strings."

// struct_unpack is the parsing of unpack's arguments that Argument Clinic
// generates (C's unpack; orochi: see the header for the name).
func struct_unpack(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var s_object *PyStructObject
	var buffer Py_buffer

	if !_PyArg_CheckPositional(ts, "unpack", nargs, 2, 2) {
		goto exit
	}
	if cache_struct_converter(ts, module, args[0], &s_object) == 0 {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[1], &buffer, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	return_value = struct_unpack_impl(ts, module, s_object, &buffer)

exit:
	/* Cleanup for s_object */
	/* Cleanup for buffer */
	if !buffer.Obj.IsNULL() {
		PyBuffer_Release(ts, &buffer)
	}

	return return_value
}

// struct_unpack_from__doc__ is C's unpack_from__doc__.
const struct_unpack_from__doc__ = "unpack_from($module, format, /, buffer, offset=0)\n" +
	"--\n" +
	"\n" +
	"Return a tuple containing values unpacked according to the format string.\n" +
	"\n" +
	"The buffer must contain at least calcsize(format) bytes starting at\n" +
	"offset.  A negative offset counts from the end of the buffer.  See\n" +
	"help(struct) for more on format strings."

// struct_unpack_from_parser describes the parameters of unpack_from.
var struct_unpack_from_parser = _PyArg_Parser{
	keywords: []string{"", "buffer", "offset"},
	fname:    "unpack_from",
}

// struct_unpack_from is the parsing of unpack_from's arguments that
// Argument Clinic generates (C's unpack_from; orochi: see the header for
// the name).
func struct_unpack_from(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := len(args) - 2 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 2
	var s_object *PyStructObject
	var buffer Py_buffer
	offset := 0

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &struct_unpack_from_parser,
		/*minpos*/ 2 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if cache_struct_converter(ts, module, args[0], &s_object) == 0 {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[1], &buffer, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[2])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		offset = ival
	}
skip_optional_pos:
	return_value = struct_unpack_from_impl(ts, module, s_object, &buffer, offset)

exit:
	/* Cleanup for s_object */
	/* Cleanup for buffer */
	if !buffer.Obj.IsNULL() {
		PyBuffer_Release(ts, &buffer)
	}

	return return_value
}

// struct_iter_unpack__doc__ is C's iter_unpack__doc__.
const struct_iter_unpack__doc__ = "iter_unpack($module, format, buffer, /)\n" +
	"--\n" +
	"\n" +
	"Return an iterator yielding tuples unpacked from the given bytes.\n" +
	"\n" +
	"The bytes are unpacked according to the format string, like a repeated\n" +
	"invocation of unpack_from().  Requires that the bytes length be\n" +
	"a multiple of calcsize(format)."

// struct_iter_unpack is the parsing of iter_unpack's arguments that
// Argument Clinic generates (C's iter_unpack; orochi: see the header for
// the name).
func struct_iter_unpack(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var s_object *PyStructObject
	var buffer Value

	if !_PyArg_CheckPositional(ts, "iter_unpack", nargs, 2, 2) {
		goto exit
	}
	if cache_struct_converter(ts, module, args[0], &s_object) == 0 {
		goto exit
	}
	buffer = args[1]
	return_value = struct_iter_unpack_impl(ts, module, s_object, buffer)

exit:
	/* Cleanup for s_object */

	return return_value
}

var (
	STRUCT_UNPACK_METHODDEF = PyMethodDef{MlName: "unpack", MlMeth: methO(Struct_unpack),
		MlFlags: METH_O, MlDoc: Struct_unpack__doc__}
	STRUCT_UNPACK_FROM_METHODDEF = PyMethodDef{MlName: "unpack_from", MlMeth: methFastcallKw(Struct_unpack_from),
		MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: Struct_unpack_from__doc__}
	STRUCT_ITER_UNPACK_METHODDEF = PyMethodDef{MlName: "iter_unpack", MlMeth: methO(Struct_iter_unpack),
		MlFlags: METH_O, MlDoc: Struct_iter_unpack__doc__}
	_CLEARCACHE_METHODDEF = PyMethodDef{MlName: "_clearcache", MlMeth: methNoargs(_clearcache),
		MlFlags: METH_NOARGS, MlDoc: _clearcache__doc__}
	CALCSIZE_METHODDEF = PyMethodDef{MlName: "calcsize", MlMeth: methO(struct_calcsize),
		MlFlags: METH_O, MlDoc: struct_calcsize__doc__}
	UNPACK_METHODDEF = PyMethodDef{MlName: "unpack", MlMeth: methFastcall(struct_unpack),
		MlFlags: METH_FASTCALL, MlDoc: struct_unpack__doc__}
	UNPACK_FROM_METHODDEF = PyMethodDef{MlName: "unpack_from", MlMeth: methFastcallKw(struct_unpack_from),
		MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: struct_unpack_from__doc__}
	ITER_UNPACK_METHODDEF = PyMethodDef{MlName: "iter_unpack", MlMeth: methFastcall(struct_iter_unpack),
		MlFlags: METH_FASTCALL, MlDoc: struct_iter_unpack__doc__}
)

func init() {
	// PyStructType_slots and PyStructType_spec.
	PyStructType = TypeObject{
		TpName:      "_struct.Struct",
		specSlots:   true,
		TpBasicsize: 64, // sizeof(PyStructObject)
		// Py_tp_dealloc, Py_tp_traverse, Py_tp_clear and Py_tp_free: see
		// the header.
		TpGetattro:       PyObject_GenericGetAttr,
		TpSetattro:       PyObject_GenericSetAttr,
		TpRepr:           s_repr,
		TpDoc:            s__doc__,
		TpMethods:        s_methods,
		TpWeaklistoffset: 48, // offsetof(PyStructObject, weakreflist): s_members
		TpMembers:        s_members,
		TpInit:           s_init,
		// Py_tp_alloc: PyType_GenericAlloc (see s_new).
		TpNew: s_new,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_BASETYPE | Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOfWeak(0, func(s *PyStructObject) **weakrefList { return &s.weakreflist }),
	}

	// unpackiter_type_slots and unpackiter_type_spec.
	unpackiter_type = TypeObject{
		TpName:      "_struct.unpack_iterator",
		specSlots:   true,
		TpBasicsize: 112, // sizeof(unpackiterobject)
		// Py_tp_dealloc and Py_tp_traverse: see the header.
		TpGetattro: PyObject_GenericGetAttr,
		TpIter:     PyObject_SelfIter,
		TpIternext: unpackiter_iternext,
		TpMethods:  unpackiter_methods,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_DISALLOW_INSTANTIATION,
		layout: layoutOf[unpackiterobject](0),
	}

	registerStaticType(&PyStructType)
	registerStaticType(&unpackiter_type)

	PyImport_AppendInittab("_struct", PyInit__struct)
}
