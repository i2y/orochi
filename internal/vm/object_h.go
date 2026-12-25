// Translates Include/object.h and Include/cpython/object.h of CPython 3.15.3:
// the type object, its slots and flags.

package vm

import "weak"

// Slot function types (Include/object.h). Each takes the thread state first.
type (
	unaryfunc       func(ts *ThreadState, a Value) Value
	binaryfunc      func(ts *ThreadState, a, b Value) Value
	ternaryfunc     func(ts *ThreadState, a, b, c Value) Value
	inquiry         func(ts *ThreadState, a Value) int
	lenfunc         func(ts *ThreadState, a Value) int
	ssizeargfunc    func(ts *ThreadState, a Value, i int) Value
	ssizeobjargproc func(ts *ThreadState, a Value, i int, v Value) int
	objobjargproc   func(ts *ThreadState, a, k, v Value) int
	objobjproc      func(ts *ThreadState, a, k Value) int
	getattrofunc    func(ts *ThreadState, o Value, name *StrObject) Value
	setattrofunc    func(ts *ThreadState, o Value, name *StrObject, v Value) int
	reprfunc        func(ts *ThreadState, o Value) Value
	hashfunc        func(ts *ThreadState, o Value) Py_hash_t
	richcmpfunc     func(ts *ThreadState, a, b Value, op int) Value
	getiterfunc     func(ts *ThreadState, o Value) Value
	iternextfunc    func(ts *ThreadState, o Value) Value
	descrgetfunc    func(ts *ThreadState, descr, obj, typ Value) Value
	descrsetfunc    func(ts *ThreadState, descr, obj, v Value) int
	initproc        func(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) int
	newfunc         func(ts *ThreadState, subtype *TypeObject, args *TupleObject, kwds *DictObject) Value
	destructor      func(ts *ThreadState, o Value)
	sendfunc        func(ts *ThreadState, iter, arg Value, result *Value) PySendResult

	// vectorcallfunc calls callable with the positional arguments
	// args[:len(args)-len(kwnames)] and the keyword arguments named by
	// kwnames, whose values are the rest of args. kwnames is nil when there
	// are none. orochi: C's nargsf and PY_VECTORCALL_ARGUMENTS_OFFSET are
	// gone; a callee that changes args[-1] has no counterpart here.
	vectorcallfunc func(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value
)

// Py_hash_t is CPython's Py_hash_t.
type Py_hash_t = int64

// PySendResult is the result of am_send.
type PySendResult int

const (
	PYGEN_RETURN PySendResult = 0
	PYGEN_ERROR  PySendResult = -1
	PYGEN_NEXT   PySendResult = 1
)

// Rich comparison operators.
const (
	Py_LT = 0
	Py_LE = 1
	Py_EQ = 2
	Py_NE = 3
	Py_GT = 4
	Py_GE = 5
)

// PyNumberMethods is the number protocol of a type.
type PyNumberMethods struct {
	NbAdd                   binaryfunc
	NbSubtract              binaryfunc
	NbMultiply              binaryfunc
	NbRemainder             binaryfunc
	NbDivmod                binaryfunc
	NbPower                 ternaryfunc
	NbNegative              unaryfunc
	NbPositive              unaryfunc
	NbAbsolute              unaryfunc
	NbBool                  inquiry
	NbInvert                unaryfunc
	NbLshift                binaryfunc
	NbRshift                binaryfunc
	NbAnd                   binaryfunc
	NbXor                   binaryfunc
	NbOr                    binaryfunc
	NbInt                   unaryfunc
	NbFloat                 unaryfunc
	NbInplaceAdd            binaryfunc
	NbInplaceSubtract       binaryfunc
	NbInplaceMultiply       binaryfunc
	NbInplaceRemainder      binaryfunc
	NbInplacePower          ternaryfunc
	NbInplaceLshift         binaryfunc
	NbInplaceRshift         binaryfunc
	NbInplaceAnd            binaryfunc
	NbInplaceXor            binaryfunc
	NbInplaceOr             binaryfunc
	NbFloorDivide           binaryfunc
	NbTrueDivide            binaryfunc
	NbInplaceFloorDivide    binaryfunc
	NbInplaceTrueDivide     binaryfunc
	NbIndex                 unaryfunc
	NbMatrixMultiply        binaryfunc
	NbInplaceMatrixMultiply binaryfunc
}

// PySequenceMethods is the sequence protocol of a type.
type PySequenceMethods struct {
	SqLength        lenfunc
	SqConcat        binaryfunc
	SqRepeat        ssizeargfunc
	SqItem          ssizeargfunc
	SqAssItem       ssizeobjargproc
	SqContains      objobjproc
	SqInplaceConcat binaryfunc
	SqInplaceRepeat ssizeargfunc
}

// PyMappingMethods is the mapping protocol of a type.
type PyMappingMethods struct {
	MpLength       lenfunc
	MpSubscript    binaryfunc
	MpAssSubscript objobjargproc
}

// PyAsyncMethods is the awaitable and asynchronous iterator protocol of a type.
type PyAsyncMethods struct {
	AmAwait unaryfunc
	AmAiter unaryfunc
	AmAnext unaryfunc
	AmSend  sendfunc
}

// PyBufferProcs is the buffer protocol of a type (Include/cpython/object.h;
// getbufferproc and releasebufferproc are in buffer.go).
type PyBufferProcs struct {
	BfGetbuffer     getbufferproc
	BfReleasebuffer releasebufferproc
}

// TypeSlots are the method suites of a type (as_number, as_sequence, as_mapping,
// as_async and as_buffer of C's PyHeapTypeObject). orochi: most classes fill the
// same slots of the suites as their base, and few of them, so they share the
// TypeSlots of the base (typeslots_share.go). The slots of a type are read as
// its fields (t.NbAdd) and written through OwnSlots only.
type TypeSlots struct {
	PyNumberMethods
	PySequenceMethods
	PyMappingMethods
	PyAsyncMethods
	PyBufferProcs

	// shared is set for good once several types have these slots, which nobody
	// writes from then on.
	shared bool
}

// TypeObject is a type: CPython's PyTypeObject, with the method suites of
// PyHeapTypeObject (orochi: every type has them once it is ready; C gives a
// static type that lacks one its base's, which comes to the same).
//
// orochi: programs have thousands of classes, so the fields fill one of Go's size
// classes, and what instructions read for each object is in the first 128 bytes.
type TypeObject struct {
	Object

	TpFlags        uint64
	TpVersionTag   uint32
	tpVersionsUsed uint16
	// assumedPlain is set when a cache rests on a value of this type, in a class,
	// staying without __get__ and __set__ (assumePlainValue).
	assumedPlain bool
	// listedEarly is set while a class is among the subclasses of its bases before
	// PyType_Ready adds it there: code that PyType_Ready runs has assigned its
	// __bases__ (type_set_bases).
	listedEarly bool

	TpGetattro getattrofunc
	// layout is how the Go structs of instances of the type are laid out.
	layout *layout
	TpMro  *TupleObject

	*TypeSlots

	// init is the __init__ that a call of the class enters after it has made the
	// object (initOfClass), or nil while that is not known, and methods are the other
	// special methods in Python that instructions enter for the objects of the class,
	// or nil while none is known. A class without a version tag has none.
	methods *specialMethods
	init    *PyFunctionObject

	// shapeRoot is the empty instance-attribute shape of the type's instances.
	shapeRoot *instanceShape

	TpNew        newfunc
	TpInit       initproc
	TpDescrGet   descrgetfunc
	TpDescrSet   descrsetfunc
	TpCall       vectorcallfunc
	TpVectorcall vectorcallfunc

	TpSetattro    setattrofunc
	TpHash        hashfunc
	TpRichcompare richcmpfunc
	TpIter        getiterfunc
	TpIternext    iternextfunc
	TpDict        *DictObject

	// staticIndex is, for a static type that interpreters share, one more
	// than the index of the type's dict in Interpreter.staticDicts, else 0
	// (static_shared.go).
	staticIndex int32
	// fastIter tags the built-in iterator types whose next step FOR_ITER
	// takes in evalFast (see fastIterKind).
	fastIter fastIterKind
	// iterNests is set on the iterators over iterators, which know their
	// depth (iternest.go).
	iterNests bool
	// holdsExport says that memoryview_scan.value looks at the objects of this
	// type.
	holdsExport bool
	// specSlots is set on a static type that stands for a heap type of
	// PyType_FromSpec (see _PyType_IsHeapType). Its __flags__ are those of
	// a heap type, its dict holds __module__, and a slot the spec sets
	// gets its slot wrapper in the dict even when it equals the slot of
	// the base (add_operators skips only the slots a static built-in type
	// inherits).
	specSlots bool

	TpFinalize destructor
	TpRepr     reprfunc
	TpStr      reprfunc
	TpBase     *TypeObject
	TpBases    *TupleObject

	// aotWatch is set for a heap type that compiled code depends on.
	aotWatch *aotEnv
	// plainClassVersion is the version of a class at which the __class__ of its
	// instances was found to be that of object, and plainCheckVersion the one of
	// a metaclass at which the __instancecheck__ of its classes was that of
	// type. Only heap types have them.
	plainClassVersion uint32
	plainCheckVersion uint32

	TpName string // for printing, in the format "<module>.<name>"

	// The sizes of CPython's instances, kept for solid_base, __basicsize__
	// and __class__ assignment (layout says how Go lays instances out).
	TpBasicsize      int
	TpItemsize       int
	TpDictoffset     int
	TpWeaklistoffset int

	TpDoc     string
	TpMethods []PyMethodDef
	TpMembers []PyMemberDef
	TpGetset  []PyGetSetDef

	// tpSubclasses are weak references to the subclasses of a heap type
	// (those of a static type are the interpreter's: lookup_tp_subclasses).
	tpSubclasses []weak.Pointer[TypeObject]
	tpWeaklist   *weakrefList // the weak references to a heap type (a static type's are the interpreter's)

	// The fields that only the types of the test modules use
	// (typeslots_testcapi.go).
	typeTestcapi

	// The fields of PyHeapTypeObject.
	HtName     *StrObject // __name__
	HtQualname *StrObject // __qualname__
	HtSlots    *TupleObject
	HtModule   valueRef

	// structseq is, for a struct sequence type, the numbers of its fields
	// (structseq.go), else nil.
	structseq *structseqSizes
}

// Type flags (Include/object.h).
const (
	Py_TPFLAGS_HAVE_FINALIZE          = 1 << 0
	_Py_TPFLAGS_STATIC_BUILTIN        = 1 << 1
	Py_TPFLAGS_INLINE_VALUES          = 1 << 2
	Py_TPFLAGS_MANAGED_WEAKREF        = 1 << 3
	Py_TPFLAGS_MANAGED_DICT           = 1 << 4
	Py_TPFLAGS_PREHEADER              = Py_TPFLAGS_MANAGED_WEAKREF | Py_TPFLAGS_MANAGED_DICT
	Py_TPFLAGS_SEQUENCE               = 1 << 5
	Py_TPFLAGS_MAPPING                = 1 << 6
	Py_TPFLAGS_DISALLOW_INSTANTIATION = 1 << 7
	Py_TPFLAGS_IMMUTABLETYPE          = 1 << 8
	Py_TPFLAGS_HEAPTYPE               = 1 << 9
	Py_TPFLAGS_BASETYPE               = 1 << 10
	Py_TPFLAGS_HAVE_VECTORCALL        = 1 << 11
	Py_TPFLAGS_READY                  = 1 << 12
	Py_TPFLAGS_READYING               = 1 << 13
	Py_TPFLAGS_HAVE_GC                = 1 << 14
	Py_TPFLAGS_METHOD_DESCRIPTOR      = 1 << 17
	Py_TPFLAGS_HAVE_VERSION_TAG       = 1 << 18
	Py_TPFLAGS_VALID_VERSION_TAG      = 1 << 19
	Py_TPFLAGS_IS_ABSTRACT            = 1 << 20
	_Py_TPFLAGS_MATCH_SELF            = 1 << 22
	Py_TPFLAGS_ITEMS_AT_END           = 1 << 23
	Py_TPFLAGS_LONG_SUBCLASS          = 1 << 24
	Py_TPFLAGS_LIST_SUBCLASS          = 1 << 25
	Py_TPFLAGS_TUPLE_SUBCLASS         = 1 << 26
	Py_TPFLAGS_BYTES_SUBCLASS         = 1 << 27
	Py_TPFLAGS_UNICODE_SUBCLASS       = 1 << 28
	Py_TPFLAGS_DICT_SUBCLASS          = 1 << 29
	Py_TPFLAGS_BASE_EXC_SUBCLASS      = 1 << 30
	Py_TPFLAGS_TYPE_SUBCLASS          = 1 << 31

	Py_TPFLAGS_DEFAULT = 0
)

// PyType_HasFeature reports whether t has the flags f.
func PyType_HasFeature(t *TypeObject, f uint64) bool { return t.TpFlags&f != 0 }

// PyType_FastSubclass reports whether t has the subclass flag f.
func PyType_FastSubclass(t *TypeObject, f uint64) bool { return t.TpFlags&f != 0 }

// PyType_Check reports whether v is a type.
func PyType_Check(v Value) bool {
	return PyType_FastSubclass(Py_TYPE(v), Py_TPFLAGS_TYPE_SUBCLASS)
}

// PyType_CheckExact reports whether v is an exact type.
func PyType_CheckExact(v Value) bool { return Py_IS_TYPE(v, &PyType_Type) }

// asType returns the type v refers to, which must be a type.
func asType(v Value) *TypeObject { return cast[TypeObject](v.O) }

// typeValue returns the Value that refers to t.
func typeValue(t *TypeObject) Value { return Value{O: &t.Object} }
