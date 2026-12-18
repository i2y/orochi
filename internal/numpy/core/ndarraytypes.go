// Translates numpy/_core/include/numpy/ndarraytypes.h, npy_common.h and the
// parts of dtype_api.h that declare types, of NumPy 2.5.5: the type
// numbers, type characters, flags and the structs of arrays and
// descriptors.
//
// orochi: how this differs from NumPy:
//   - C's char * into array memory is a dataptr (alloc.go), and the
//     dimensions and strides are slices of one []npy_intp of 2*nd.
//   - npy_intp is Go's int (64 bits on the supported platforms), as the
//     vm's Py_ssize_t; npy_bool is uint8.
//   - NpyAuxData's free and clone function pointers are an interface with
//     Clone; freeing disappears.

package core

import "github.com/i2y/orochi/internal/vm"

type (
	npy_intp   = int
	npy_uintp  = uint
	npy_bool   = uint8
	npy_hash_t = vm.Py_hash_t
)

const (
	NPY_FALSE = 0
	NPY_TRUE  = 1

	NPY_FAIL    = 0
	NPY_SUCCEED = 1
)

// NPY_MAXDIMS is the maximum number of dimensions of an array.
const (
	NPY_MAXDIMS = 64
	NPY_MAXARGS = 64
)

// NPY_RAVEL_AXIS is the axis argument that means "ravel the array"
// (NPY_MIN_INT inside NumPy 2, npy_2_compat.h).
const NPY_RAVEL_AXIS = -1 << 31

// NPY_TYPES, the type numbers of the legacy dtypes.
const (
	NPY_BOOL = iota
	NPY_BYTE
	NPY_UBYTE
	NPY_SHORT
	NPY_USHORT
	NPY_INT
	NPY_UINT
	NPY_LONG
	NPY_ULONG
	NPY_LONGLONG
	NPY_ULONGLONG
	NPY_FLOAT
	NPY_DOUBLE
	NPY_LONGDOUBLE
	NPY_CFLOAT
	NPY_CDOUBLE
	NPY_CLONGDOUBLE
	NPY_OBJECT
	NPY_STRING
	NPY_UNICODE
	NPY_VOID
	NPY_DATETIME
	NPY_TIMEDELTA
	NPY_HALF
	NPY_CHAR

	NPY_NTYPES_LEGACY         = 24
	NPY_NOTYPE                = 25
	NPY_USERDEF               = 256
	NPY_NTYPES_ABI_COMPATIBLE = 21

	// orochi: npy_intp is long on the supported (LP64 and LLP64 with a
	// 64-bit Py_ssize_t) platforms: NPY_INTP is NPY_LONG as on macOS and
	// Linux. orochi: Windows' long is 32 bits, where NumPy's NPY_INTP is
	// NPY_LONGLONG; the supported Windows build follows the reference.
	NPY_INTP         = NPY_LONG
	NPY_UINTP        = NPY_ULONG
	NPY_DEFAULT_TYPE = NPY_DOUBLE
)

// NPY_TYPECHAR, the characters of the types.
const (
	NPY_BOOLLTR        = '?'
	NPY_BYTELTR        = 'b'
	NPY_UBYTELTR       = 'B'
	NPY_SHORTLTR       = 'h'
	NPY_USHORTLTR      = 'H'
	NPY_INTLTR         = 'i'
	NPY_UINTLTR        = 'I'
	NPY_LONGLTR        = 'l'
	NPY_ULONGLTR       = 'L'
	NPY_LONGLONGLTR    = 'q'
	NPY_ULONGLONGLTR   = 'Q'
	NPY_HALFLTR        = 'e'
	NPY_FLOATLTR       = 'f'
	NPY_DOUBLELTR      = 'd'
	NPY_LONGDOUBLELTR  = 'g'
	NPY_CFLOATLTR      = 'F'
	NPY_CDOUBLELTR     = 'D'
	NPY_CLONGDOUBLELTR = 'G'
	NPY_OBJECTLTR      = 'O'
	NPY_STRINGLTR      = 'S'
	NPY_UNICODELTR     = 'U'
	NPY_VOIDLTR        = 'V'
	NPY_DATETIMELTR    = 'M'
	NPY_TIMEDELTALTR   = 'm'
	NPY_CHARLTR        = 'c'
	NPY_VSTRINGLTR     = 'T'

	NPY_GENBOOLLTR  = 'b'
	NPY_SIGNEDLTR   = 'i'
	NPY_UNSIGNEDLTR = 'u'
	NPY_FLOATINGLTR = 'f'
	NPY_COMPLEXLTR  = 'c'
)

// Byte orders.
const (
	NPY_LITTLE  = '<'
	NPY_BIG     = '>'
	NPY_NATIVE  = '='
	NPY_SWAP    = 's'
	NPY_IGNORE  = '|'
	NPY_NATBYTE = NPY_LITTLE // orochi: the supported platforms are little-endian
	NPY_OPPBYTE = NPY_BIG
)

// The flags of descriptors (PyArray_Descr.flags).
const (
	NPY_ITEM_REFCOUNT   = 0x01
	NPY_ITEM_HASOBJECT  = 0x01
	NPY_LIST_PICKLE     = 0x02
	NPY_ITEM_IS_POINTER = 0x04
	NPY_NEEDS_INIT      = 0x08
	NPY_NEEDS_PYAPI     = 0x10
	NPY_USE_GETITEM     = 0x20
	NPY_USE_SETITEM     = 0x40
	NPY_ALIGNED_STRUCT  = 0x80

	NPY_FROM_FIELDS        = NPY_NEEDS_INIT | NPY_LIST_PICKLE | NPY_ITEM_REFCOUNT | NPY_NEEDS_PYAPI
	NPY_OBJECT_DTYPE_FLAGS = NPY_LIST_PICKLE | NPY_USE_GETITEM | NPY_ITEM_IS_POINTER |
		NPY_ITEM_REFCOUNT | NPY_NEEDS_INIT | NPY_NEEDS_PYAPI
)

// The flags of arrays.
const (
	NPY_ARRAY_C_CONTIGUOUS    = 0x0001
	NPY_ARRAY_F_CONTIGUOUS    = 0x0002
	NPY_ARRAY_OWNDATA         = 0x0004
	NPY_ARRAY_FORCECAST       = 0x0010
	NPY_ARRAY_ENSURECOPY      = 0x0020
	NPY_ARRAY_ENSUREARRAY     = 0x0040
	NPY_ARRAY_ELEMENTSTRIDES  = 0x0080
	NPY_ARRAY_ALIGNED         = 0x0100
	NPY_ARRAY_NOTSWAPPED      = 0x0200
	NPY_ARRAY_WRITEABLE       = 0x0400
	NPY_ARRAY_WRITEBACKIFCOPY = 0x2000
	NPY_ARRAY_ENSURENOCOPY    = 0x4000

	NPY_ARRAY_BEHAVED    = NPY_ARRAY_ALIGNED | NPY_ARRAY_WRITEABLE
	NPY_ARRAY_BEHAVED_NS = NPY_ARRAY_ALIGNED | NPY_ARRAY_WRITEABLE | NPY_ARRAY_NOTSWAPPED
	NPY_ARRAY_CARRAY     = NPY_ARRAY_C_CONTIGUOUS | NPY_ARRAY_BEHAVED
	NPY_ARRAY_CARRAY_RO  = NPY_ARRAY_C_CONTIGUOUS | NPY_ARRAY_ALIGNED
	NPY_ARRAY_FARRAY     = NPY_ARRAY_F_CONTIGUOUS | NPY_ARRAY_BEHAVED
	NPY_ARRAY_DEFAULT    = NPY_ARRAY_CARRAY
	NPY_ARRAY_IN_ARRAY   = NPY_ARRAY_CARRAY_RO
	NPY_ARRAY_UPDATE_ALL = NPY_ARRAY_C_CONTIGUOUS | NPY_ARRAY_F_CONTIGUOUS | NPY_ARRAY_ALIGNED

	// arrayobject.h's private flags.
	NPY_ARRAY_WAS_PYTHON_INT       = 1 << 30
	NPY_ARRAY_WAS_PYTHON_FLOAT     = 1 << 29
	NPY_ARRAY_WAS_PYTHON_COMPLEX   = 1 << 28
	NPY_ARRAY_WAS_PYTHON_LITERAL   = 1<<30 | 1<<29 | 1<<28
	NPY_ARRAY_WAS_INT_AND_REPLACED = 1 << 27
	// NPY_ARRAY_SAME_KIND_CASTING allows same kind casting, similar to
	// NPY_ARRAY_FORCECAST. An array never has this flag set; they are only
	// used as parameter flags to the various FromAny functions.
	NPY_ARRAY_SAME_KIND_CASTING = 1 << 26
	// _NPY_ARRAY_ZEROED and _NPY_ARRAY_ALLOW_EMPTY_STRING are the cflags of
	// PyArray_NewFromDescr_int (ctors.h).
	_NPY_ARRAY_ZEROED             = 1 << 0
	_NPY_ARRAY_ALLOW_EMPTY_STRING = 1 << 1
	// _NPY_ARRAY_ENSURE_DTYPE_IDENTITY: if we take a view into an existing
	// array and use its dtype, then that dtype must be preserved.
	_NPY_ARRAY_ENSURE_DTYPE_IDENTITY = 1 << 2
)

// NPY_ORDER.
type NPY_ORDER int

const (
	NPY_ANYORDER     NPY_ORDER = -1
	NPY_CORDER       NPY_ORDER = 0
	NPY_FORTRANORDER NPY_ORDER = 1
	NPY_KEEPORDER    NPY_ORDER = 2
)

// NPY_CASTING.
type NPY_CASTING int

const (
	_NPY_ERROR_OCCURRED_IN_CAST NPY_CASTING = -1
	NPY_NO_CASTING              NPY_CASTING = 0
	NPY_EQUIV_CASTING           NPY_CASTING = 1
	NPY_SAFE_CASTING            NPY_CASTING = 2
	NPY_SAME_KIND_CASTING       NPY_CASTING = 3
	NPY_UNSAFE_CASTING          NPY_CASTING = 4
	NPY_SAME_VALUE_CASTING_FLAG NPY_CASTING = 64
	NPY_SAME_VALUE_CASTING      NPY_CASTING = NPY_UNSAFE_CASTING | NPY_SAME_VALUE_CASTING_FLAG
	_NPY_CAST_IS_VIEW           NPY_CASTING = 1 << 16
)

// NPY_COPYMODE (the copy= argument).
type NPY_COPYMODE int

const (
	NPY_COPY_NEVER     NPY_COPYMODE = 0
	NPY_COPY_ALWAYS    NPY_COPYMODE = 1
	NPY_COPY_IF_NEEDED NPY_COPYMODE = 2
)

// PyArrayObject_fields is an array (ndarraytypes.h).
type PyArrayObject_fields struct {
	vm.Object
	// Data is the first element (C's char *data).
	Data dataptr
	Nd   int
	// Dimensions and Strides are dims[:nd] and dims[nd:] of one []npy_intp
	// of 2*nd (npy_alloc_cache_dim); nil when nd is 0.
	Dimensions  []npy_intp
	Strides     []npy_intp
	Base        vm.Value
	Descr       *PyArray_Descr
	Flags       int
	weakreflist *vm.WeakrefList
	BufferInfo  any // _buffer_info
	MemHandler  vm.Value
}

// PyArrayObject is an array.
type PyArrayObject = PyArrayObject_fields

// PyArray_Descr is a descriptor: the fields of every DType's instances
// (_PyArray_DescrNumPy2).
type PyArray_Descr struct {
	vm.Object
	Typeobj     *vm.TypeObject
	Kind        byte
	Type        byte
	Byteorder   byte
	FormerFlags byte // _former_flags
	TypeNum     int
	Flags       uint64
	Elsize      npy_intp
	Alignment   npy_intp
	Metadata    vm.Value
	// Hash is the cached hash, -1 until computed. orochi: a builtin
	// descriptor's is computed when the process's static data is made,
	// since interpreters share it.
	Hash npy_hash_t
}

// _PyArray_LegacyDescr is a descriptor of a legacy DType.
type _PyArray_LegacyDescr struct {
	PyArray_Descr
	Subarray  *PyArray_ArrayDescr
	Fields    vm.Value
	Names     vm.Value
	CMetadata NpyAuxData
}

// PyArray_ArrayDescr is the subarray of a descriptor.
type PyArray_ArrayDescr struct {
	Base  *PyArray_Descr
	Shape vm.Value // a tuple
}

// NpyAuxData is the auxiliary data of loops.
type NpyAuxData interface {
	Clone() NpyAuxData
}

// The legacy functions of a dtype (PyArray_ArrFuncs). void *ip is a
// dataptr; void *ap is the array (or nil).
type (
	PyArray_GetItemFunc        func(ts *vm.ThreadState, ip dataptr, ap *PyArrayObject) vm.Value
	PyArray_SetItemFunc        func(ts *vm.ThreadState, op vm.Value, ov dataptr, ap *PyArrayObject) int
	PyArray_CopySwapNFunc      func(ts *vm.ThreadState, dst dataptr, dstride npy_intp, src dataptr, sstride, n npy_intp, swap int, arr *PyArrayObject)
	PyArray_CopySwapFunc       func(ts *vm.ThreadState, dst, src dataptr, swap int, arr *PyArrayObject)
	PyArray_NonzeroFunc        func(ts *vm.ThreadState, ip dataptr, arr *PyArrayObject) bool
	PyArray_FillWithScalarFunc func(ts *vm.ThreadState, buffer dataptr, length npy_intp, value dataptr, arr *PyArrayObject) int
)

// PyArray_ArrFuncs are the legacy functions of a dtype. orochi: the slots
// that nothing reaches yet (compare, argmax, dotfunc, scanfunc, fromstr,
// fill, the sorts, argmin, the cast functions and their dict) are added as
// they are translated.
type PyArray_ArrFuncs struct {
	Getitem        PyArray_GetItemFunc
	Setitem        PyArray_SetItemFunc
	Copyswapn      PyArray_CopySwapNFunc
	Copyswap       PyArray_CopySwapFunc
	Nonzero        PyArray_NonzeroFunc
	Fillwithscalar PyArray_FillWithScalarFunc
}

// PyArray_Dims is the result of PyArray_IntpConverter.
type PyArray_Dims struct {
	Ptr []npy_intp
	Len int
}
