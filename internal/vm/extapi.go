// The API of the vm for Go packages outside internal/vm that translate C
// extension modules (internal/numpy/core): thin, documented wrappers of
// vm internals, with no behavior of their own. Names that CPython spells
// with a leading underscore (private names) are exported as X plus the C
// name (X_Py_HashDouble); where CPython has a public name that the vm
// spells with an underscore, the public name is exported.

package vm

import (
	"os"
	"reflect"
	"strings"
	"unsafe"
)

// Layout says how the instances of a type are laid out in Go memory (see
// layout in typeobject.go). A static type gets one with SetLayout.
type Layout = layout

// WeakrefList is the list of weak references to an object. A Go struct
// whose instances can be weakly referenced has a *WeakrefList field and
// names it to LayoutOfWeak.
type WeakrefList = weakrefList

// LayoutOf returns the layout of a type whose instances are a T, a struct
// whose first field is Object (or a struct that starts with one).
// dictOffset is the offset of T's own *DictObject field that holds the
// instance's __dict__, or 0 (layoutOf).
func LayoutOf[T any](dictOffset uintptr) *Layout { return layoutOf[T](dictOffset) }

// LayoutOfWeak is LayoutOf for a T whose instances hold their weak
// references in the field that weaklist returns the address of
// (layoutOfWeak).
func LayoutOfWeak[T any](dictOffset uintptr, weaklist func(*T) **WeakrefList) *Layout {
	return layoutOfWeak(dictOffset, weaklist)
}

// TypeLayoutOf returns the layout of a metatype whose instances (types) are
// a T: a struct whose first field is TypeObject, such as NumPy's
// PyArray_DTypeMeta. Its dict and weak references are those of the
// embedded TypeObject, as for type (PyType_Type's layout).
func TypeLayoutOf[T any]() *Layout {
	rt := reflect.TypeOf((*T)(nil)).Elem()
	if rt.Kind() != reflect.Struct || rt.NumField() == 0 || rt.Field(0).Type != reflect.TypeOf(TypeObject{}) ||
		rt.Field(0).Offset != 0 {
		panic("orochi: TypeLayoutOf: " + rt.String() + " does not start with TypeObject")
	}
	return layoutOfWeak(unsafe.Offsetof(TypeObject{}.TpDict), func(x *T) **weakrefList {
		return &(*TypeObject)(unsafe.Pointer(x)).tpWeaklist
	})
}

// SetLayout gives the static type t the layout l, before t is registered.
func SetLayout(t *TypeObject, l *Layout) { t.layout = l }

// RegisterStaticType adds t to the static types that the vm readies once
// per process, before any interpreter runs, and that interpreters share
// (registerStaticType). Call it from an init function; a metatype is
// registered before the types whose ObType it is.
func RegisterStaticType(t *TypeObject) { registerStaticType(t) }

// RegisterStaticTypeInit adds init to what runs once the static types are
// ready, before they get their version tags (registerStaticTypeInit): the
// place for process-wide objects that need a thread state to be made. init
// returns -1 with an exception set on failure, which stops the start-up.
func RegisterStaticTypeInit(init func(ts *ThreadState) int) { registerStaticTypeInit(init) }

// ObjectOf returns the struct of the object v refers to, whose type the
// caller has checked (cast).
func ObjectOf[T any](v Value) *T { return cast[T](v.O) }

// ValueOf returns the Value that refers to the object x, a struct that
// starts with Object (valueOf).
func ValueOf[T any](x *T) Value { return valueOf(x) }

// TypeValue returns the Value that refers to the type t (typeValue).
func TypeValue(t *TypeObject) Value { return typeValue(t) }

// AsType returns the type v refers to, which must be a type (asType).
func AsType(v Value) *TypeObject { return asType(v) }

// The function types of PyMethodDef.MlMeth (methodobject.go).
type (
	MethNoargs     = methNoargs
	MethO          = methO
	MethVarargs    = methVarargs
	MethVarargsKw  = methVarargsKw
	MethFastcall   = methFastcall
	MethFastcallKw = methFastcallKw
	MethMethod     = methMethod
)

// The slot function types of TypeObject (object_h.go, buffer.go).
type (
	UnaryFunc         = unaryfunc
	BinaryFunc        = binaryfunc
	TernaryFunc       = ternaryfunc
	Inquiry           = inquiry
	LenFunc           = lenfunc
	SsizeArgFunc      = ssizeargfunc
	SsizeObjArgProc   = ssizeobjargproc
	ObjObjArgProc     = objobjargproc
	ObjObjProc        = objobjproc
	GetattroFunc      = getattrofunc
	SetattroFunc      = setattrofunc
	ReprFunc          = reprfunc
	HashFunc          = hashfunc
	RichCmpFunc       = richcmpfunc
	GetIterFunc       = getiterfunc
	IterNextFunc      = iternextfunc
	DescrGetFunc      = descrgetfunc
	DescrSetFunc      = descrsetfunc
	InitProc          = initproc
	NewFunc           = newfunc
	Destructor        = destructor
	VectorcallFunc    = vectorcallfunc
	GetBufferProc     = getbufferproc
	ReleaseBufferProc = releasebufferproc
)

// SameFunc reports whether the function values a and b are the same
// function: C's comparison of function pointers, such as a type's slot
// with a module's slot function (isFunc).
func SameFunc[F any](a, b F) bool { return isFunc(a, b) }

// X_Py_HashDouble is CPython's _Py_HashDouble: the hash of the float v,
// for the object inst (whose identity hashes a NaN).
func X_Py_HashDouble(inst Value, v float64) Py_hash_t { return _Py_HashDouble(inst, v) }

// X_PyGen_SetStopIterationValue is CPython's _PyGen_SetStopIterationValue:
// it sets StopIteration with value, whatever value is, for the send of an
// awaitable that is done.
func X_PyGen_SetStopIterationValue(ts *ThreadState, value Value) int {
	return _PyGen_SetStopIterationValue(ts, value)
}

// Py_EnterRecursiveCall is CPython's Py_EnterRecursiveCall: it returns -1
// with RecursionError set when the C recursion limit is reached.
func Py_EnterRecursiveCall(ts *ThreadState, where string) int {
	return _Py_EnterRecursiveCall(ts, where)
}

// Py_LeaveRecursiveCall is CPython's Py_LeaveRecursiveCall.
func Py_LeaveRecursiveCall(ts *ThreadState) { _Py_LeaveRecursiveCall(ts) }

// X_Py_EnterTreeCall is Py_EnterRecursiveCall for the call of a tree of Go
// nodes, such as a validator, that can be 10,000 levels deep and does not count
// them: it looks at the size of the stack at every call, not at every 32nd, and
// whether the run ends (X_Py_CheckVisit).
func X_Py_EnterTreeCall(ts *ThreadState, where string) int {
	if _Py_CheckVisit(ts) || native_stack_check(ts, where) < 0 {
		return -1
	}
	return _Py_EnterRecursiveCall(ts, where)
}

// X_Py_StackIsLow reports whether X_Py_EnterTreeCall would raise RecursionError
// for the size of the stack, for code without a thread state.
func X_Py_StackIsLow() bool { return goroutine_stack_used() >= maxNativeStack }

// FloatObjectSetValue sets the value of the float object f, an instance of
// a float subtype that Go code allocated (C's f->ob_fval = v).
func FloatObjectSetValue(f *FloatObject, v float64) { f.obFval = v }

// CString is a C string that may be NULL (cstring): the zero value is
// NULL.
type CString = cstring

// Cstr returns the C string s (not NULL).
func Cstr(s string) CString { return cstr(s) }

// TypeSpec describes a heap type that a package outside the vm makes for one
// interpreter (PyType_Spec). C's slots are the fields of the TypeObject that
// Slots sets.
type TypeSpec struct {
	Name      string // "module.Name"
	Basicsize int    // 0: the base's
	Flags     uint64 // Py_TPFLAGS_DEFAULT, Py_TPFLAGS_BASETYPE, ...
	Slots     func(t *TypeObject)
	Layout    *Layout // nil: the base's
}

// PyType_FromTypeSpec returns a new heap type of the interpreter of ts made
// from spec, with the one base base (nil: object), or nil with an exception
// set (PyType_FromModuleAndSpec). module is what PyType_GetModule returns, or
// NULL.
func PyType_FromTypeSpec(ts *ThreadState, module Value, spec *TypeSpec, base *TypeObject) *TypeObject {
	return PyType_FromModuleAndSpec(ts, module, &PyType_Spec{
		name:      spec.Name,
		basicsize: spec.Basicsize,
		flags:     spec.Flags,
		slots:     spec.Slots,
		layout:    spec.Layout,
	}, base)
}

// ExceptionLayoutOf returns the layout of an exception type whose instances
// are a T, a struct that starts with BaseExceptionObject (exceptionLayout).
func ExceptionLayoutOf[T any]() *Layout { return exceptionLayout[T]() }

// X_Py_CheckVisit is the check that a loop over data of any size makes for
// each item: true with an exception set when the run ends (a cancel, a limit).
// It takes a few instructions.
func X_Py_CheckVisit(ts *ThreadState) bool { return _Py_CheckVisit(ts) }

// X_Py_CheckVisits is X_Py_CheckVisit for code that looks once in n items: unlike
// _Py_CheckVisits, all of them count for the memory limit, which lets some visits go
// on, as such code runs no Python code that the limit could wait for.
func X_Py_CheckVisits(ts *ThreadState, n int) bool {
	return ts.visitsLook.Load() && cancel_visits(ts, n, n) != 0
}

// X_PyErr_Clear is PyErr_Clear for code that goes on after any exception, as
// that of a Rust extension does (see X_PyErr_Dropped).
func X_PyErr_Clear(ts *ThreadState) {
	X_PyErr_Dropped(ts, ts.currentException)
	PyErr_Clear(ts)
}

// X_PyErr_Dropped is for code that does not raise exc, which it has taken from
// ts or clears: when it is the MemoryError of the memory limit (memlimit.go),
// which a call into Python code raised, the next _Py_CheckVisit raises another
// one if the memory is still over the limit. Without it a loop of Go code that
// calls Python code and drops its exceptions goes past the limit without end,
// as each check of the eval breaker takes the bit from the checks of the loop.
func X_PyErr_Dropped(ts *ThreadState, exc Value) {
	if exc.IsNULL() || !memOver.Load() || !PyType_IsSubtype(Py_TYPE(exc), PyExc_MemoryError) {
		return
	}
	ts.memoryVisits, ts.memoryRest = memoryVisits, 0
	_Py_set_eval_breaker_bit(ts, _PY_MEMORY_BIT)
	ts.visitsLook.Store(true)
}

// X_PyMem_Fits reports whether a block of size bytes fits within the memory
// limit.
func X_PyMem_Fits(size int) bool { return !allocTooLarge(size) }

// Py_GetEnv returns the value of the variable name in the environment of the
// interpreter of ts (PyConfig.Environ, or the process's), and whether there is
// one. C extensions call getenv.
func Py_GetEnv(ts *ThreadState, name string) (string, bool) {
	environ := ts.interp.config.Environ
	if environ == nil {
		environ = os.Environ()
	}
	for _, kv := range environ {
		if value, ok := strings.CutPrefix(kv, name); ok && value != "" && value[0] == '=' {
			value, _, _ = strings.Cut(value[1:], "\x00") // an entry ends at its first NUL
			return value, true
		}
	}
	return "", false
}
