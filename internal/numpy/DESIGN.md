# NumPy on orochi: design of the core

This note is binding for the code under `internal/numpy`. It applies the repository's
DESIGN.md "Translating CPython" to NumPy 2.5.5's C (`numpy/_core/src`), built as NumPy's
CI builds it "without optimizations" (`-Ddisable-optimization=true -Dallow-noblas=true
-Dblas=none -Dlapack=none`: no SIMD dispatch, no BLAS, no LAPACK). The results are to be
that build's, bit for bit. SIMD may come later, through Go's `simd` package, only where
it gives the same bits.

## Packages and files

- `internal/numpy/core` is the extension module `numpy._core._multiarray_umath`
  (multiarray, umath and common in one package, because they call each other). It
  imports `internal/vm` and holds NumPy's `LICENSE.txt`.
- One Go file per C file, named after it: `arrayobject.c` -> `arrayobject.go`,
  `dispatching.cpp` -> `dispatching.go`, `nditer_constr.c` -> `nditer_constr.go`. A
  `.c.src` becomes a `.go.src` template and the file generated from it (see
  "Templates"). Headers with code (`npy_static_data.h`, `binop_override.h`,
  `fast_loop_macros.h`, `lowlevel_strided_loops.h`) become Go files of the same name.
- Each file starts with: the C file(s) it translates, "NumPy 2.5.5", and the
  `// orochi:` list of how it differs. Functions keep their C names, structure and order.
- First files, for the slice: `alloc.go` (the buffer value), `arrayobject.go`,
  `ctors.go`, `array_coercion.go`, `descriptor.go`, `dtypemeta.go`, `abstractdtypes.go`,
  `convert_datatype.go`, `dtype_transfer.go`, `lowlevel_strided_loops.go.src`,
  `array_method.go`, `array_assign_array.go`, `array_assign_scalar.go`, `mapping.go`,
  `shape.go`, `methods.go`, `getset.go`, `number.go`, `convert.go`, `flagsobject.go`,
  `scalartypes.go.src`, `scalarapi.go`, `arraytypes.go.src`, `conversion_utils.go`,
  `npy_argparse.go`, `npy_static_data.go`, `multiarraymodule.go`, `nditer_constr.go`,
  `nditer_api.go`, `nditer_templ.go.src`, `mem_overlap.go`; and for umath
  `umathmodule.go`, `ufunc_object.go`, `ufunc_type_resolution.go`, `dispatching.go`,
  `legacy_array_method.go`, `reduction.go`, `extobj.go`, `override.go`,
  `loops.go.src`, `loops_utils.go.src`, `loops_arithm_fp.go.src`,
  `loops_autovec.go.src`, `loops_comparison.go.src`, `loops_logical.go`,
  `umath_generated.go` (the tables of `__umath_generated.c`), and `npy_math.go` (the
  elementary-function wrappers).
- A function or branch that the slice does not reach yet raises
  `NotImplementedError("orochi: not translated yet: <C function name>")`.

## Array memory

C's `char *` into array memory is a buffer and a byte offset, never a stored Go pointer:

```go
// npyBuffer is the memory of arrays (alloc.go): one Go allocation, shared by the
// array that allocated it and every view of it.
type npyBuffer struct {
	// b is the raw bytes. A buffer that NumPy allocates is a []uint64 viewed as bytes
	// (8-byte aligned: every builtin dtype's alignment on the reference platform), of
	// max(nbytes, 1) bytes as in PyArray_NewFromDescr_int; one made over an exporter's
	// memory (Py_buffer.Buf) is that slice, and the array's base keeps the export.
	b []byte
	// objs holds the Python references of dtypes with NPY_ITEM_REFCOUNT (object, and
	// structured dtypes with object fields): one slot per 8 raw bytes, the slot of a
	// reference at byte offset off being objs[off/8] (two references never overlap,
	// so their slots differ). nil for other dtypes. References never live in b.
	objs []vm.Value
}

// dataptr is C's char * into array memory. The zero buf with off -1 is NULL.
type dataptr struct {
	buf *npyBuffer
	off int
}

func (p dataptr) add(n npy_intp) dataptr // C's p + n
func (p dataptr) isNULL() bool
// raw returns the address of byte off, or nil when off is not inside b (an empty
// view may have an offset at the end, which C may point to and Go may not).
func (p dataptr) raw() unsafe.Pointer
// obj returns the slot of the reference at byte offset off+n.
func (p dataptr) obj(n npy_intp) *vm.Value
```

Rules:

- `unsafe.Pointer` values live only in local variables of one loop call (or the helpers
  it calls, such as the pairwise sum). Nothing stores them.
- Inner loops use index form: `*(*float64)(unsafe.Add(p, i*s))` for `i < n`. C's
  `for (; n > 0; --n, p += s)` advances once past the last element, which Go forbids,
  so no loop advances a pointer. `NPY_PREFETCH` (an address ahead, possibly past the
  end) is dropped. Each loop file says so in its header.
- Loops that need aligned data get aligned data (NumPy's iterator buffers or casts
  unaligned operands); unaligned loops use byte copies, as NumPy's do with memcpy.
  checkptr (`-race`) rejects misaligned `*T` conversions, so misuse shows in tests.
- Pointer comparisons (`src0 == dst`) compare dataptrs. Overlap tests
  (`solve_may_share_memory`, `get_array_memory_extents`) compare
  `uintptr(unsafe.Pointer(unsafe.SliceData(buf.b))) + off`, so two buffers over the same
  exporter memory are seen to overlap, as in C.
- `ndarray.tobytes()` and buffer exports of object arrays expose the (zero) raw bytes,
  not addresses: a documented deviation.
- An object array whose offset or stride is not a multiple of 8 raises (C's behavior
  there is undefined): a documented deviation. Integer addresses (`__array_interface__`,
  ctypes, `as_strided`) map back to a buffer only through the base chain; an integer is
  never converted to a pointer.
- `np.longdouble` is float64 everywhere, as on the reference platform (macOS arm64): a
  documented deviation on Linux and x86-64. So 8-byte alignment serves every builtin
  dtype.

## Object structs

`npy_intp` is `int` (as the vm's `Py_ssize_t`), `npy_bool` is `uint8`, NPY_TYPES are
constants with NumPy's values. Struct fields are CamelCased C names.

```go
// PyArrayObject_fields (ndarraytypes.h).
type PyArrayObject_fields struct {
	vm.Object
	Data       dataptr     // char *data
	Nd         int
	Dimensions []npy_intp  // dims[:nd] of one []npy_intp of 2*nd (npy_alloc_cache_dim)
	Strides    []npy_intp  // dims[nd:]
	Base       vm.Value
	Descr      *PyArray_Descr
	Flags      int
	weakreflist *vm.WeakrefList
	BufferInfo any         // _buffer_info
	MemHandler vm.Value    // the default handler's capsule; allocation is always Go's
}
type PyArrayObject = PyArrayObject_fields

// PyArray_Descr (_PyArray_DescrNumPy2): the fields every DType's instances have.
type PyArray_Descr struct {
	vm.Object
	Typeobj      *vm.TypeObject
	Kind         byte
	Type         byte
	Byteorder    byte
	FormerFlags  byte  // _former_flags
	TypeNum      int
	Flags        uint64
	Elsize       npy_intp
	Alignment    npy_intp
	Metadata     vm.Value
	Hash         vm.Py_hash_t // filled when the descriptor is made (see "Sharing")
}

// _PyArray_LegacyDescr: the instances of legacy DTypes (all builtin ones).
type _PyArray_LegacyDescr struct {
	PyArray_Descr
	Subarray  *PyArray_ArrayDescr
	Fields    vm.Value
	Names     vm.Value
	CMetadata NpyAuxData // c_metadata
}

type PyArray_ArrayDescr struct {
	Base  *PyArray_Descr
	Shape vm.Value // a tuple
}

// NpyAuxData: free and clone function pointers become an interface; free disappears.
type NpyAuxData interface{ Clone() NpyAuxData }

// PyArray_DTypeMeta (dtype_api.h): a static type whose ObType is
// &PyArrayDTypeMeta_Type ("numpy._DTypeMeta"). vm.TypeObject holds the fields of
// PyHeapTypeObject, so it is the whole of `super`.
type PyArray_DTypeMeta struct {
	vm.TypeObject
	Singleton  *PyArray_Descr
	TypeNum    int
	ScalarType *vm.TypeObject
	Flags      uint64
	DtSlots    *NPY_DType_Slots
}

// NPY_DType_Slots (dtypemeta.h).
type NPY_DType_Slots struct {
	DiscoverDescrFromPyobject func(ts *vm.ThreadState, cls *PyArray_DTypeMeta, obj vm.Value) *PyArray_Descr
	IsKnownScalarType         func(ts *vm.ThreadState, cls *PyArray_DTypeMeta, obj *vm.TypeObject) int
	DefaultDescr              func(ts *vm.ThreadState, cls *PyArray_DTypeMeta) *PyArray_Descr
	CommonDtype               func(ts *vm.ThreadState, dtype1, dtype2 *PyArray_DTypeMeta) *PyArray_DTypeMeta // orochi: NotImplemented is notImplementedDType
	CommonInstance            func(ts *vm.ThreadState, descr1, descr2 *PyArray_Descr) *PyArray_Descr
	EnsureCanonical           func(ts *vm.ThreadState, descr *PyArray_Descr) *PyArray_Descr
	Setitem                   func(ts *vm.ThreadState, descr *PyArray_Descr, value vm.Value, data dataptr) int
	Getitem                   func(ts *vm.ThreadState, descr *PyArray_Descr, data dataptr) vm.Value
	GetClearLoop              PyArrayMethod_GetTraverseLoop
	GetFillZeroLoop           PyArrayMethod_GetTraverseLoop
	FinalizeDescr             func(ts *vm.ThreadState, descr *PyArray_Descr) *PyArray_Descr
	GetConstant               func(ts *vm.ThreadState, descr *PyArray_Descr, constantID int, out dataptr) int
	WithinDtypeCastingimpl    *PyArrayMethodObject
	// orochi: castingimpls is a Go map, complete and read-only once the process's
	// static data is made (see "Sharing"), where C fills a dict lazily.
	Castingimpls map[*PyArray_DTypeMeta]vm.Value // PyArrayMethodObject or None
	F            PyArray_ArrFuncs
	SortMeth, ArgsortMeth *PyArrayMethodObject
	RealMeth, ImagMeth    *PyBoundArrayMethodObject
}

// PyArray_ArrFuncs: the legacy functions; void *ip is a dataptr, void *ap the array.
type PyArray_ArrFuncs struct {
	Getitem        func(ts *vm.ThreadState, ip dataptr, ap *PyArrayObject) vm.Value
	Setitem        func(ts *vm.ThreadState, op vm.Value, ov dataptr, ap *PyArrayObject) int
	Copyswapn      func(ts *vm.ThreadState, dst dataptr, dstride npy_intp, src dataptr, sstride, n npy_intp, swap int, arr *PyArrayObject)
	Copyswap       func(ts *vm.ThreadState, dst, src dataptr, swap int, arr *PyArrayObject)
	Compare        func(ts *vm.ThreadState, a, b dataptr, arr *PyArrayObject) int
	Argmax         func(ts *vm.ThreadState, data dataptr, n npy_intp, maxInd *npy_intp, arr *PyArrayObject) int
	Dotfunc        func(ts *vm.ThreadState, ip1 dataptr, is1 npy_intp, ip2 dataptr, is2 npy_intp, op dataptr, n npy_intp, arr *PyArrayObject)
	Scanfunc       any // FILE * input: later
	Fromstr        func(ts *vm.ThreadState, s string, ip dataptr, endptr *int, descr *PyArray_Descr) int
	Nonzero        func(ts *vm.ThreadState, ip dataptr, arr *PyArrayObject) bool
	Fill           func(ts *vm.ThreadState, data dataptr, length npy_intp, arr *PyArrayObject) int
	Fillwithscalar func(ts *vm.ThreadState, buffer dataptr, length npy_intp, value dataptr, arr *PyArrayObject) int
	Sort           [NPY_NSORTS]PyArray_SortFunc
	Argsort        [NPY_NSORTS]PyArray_ArgSortFunc
	Castdict       vm.Value
	// the rest of the 22 slots as they are reached
}

// PyArrayMethod_Context (dtype_api.h).
type PyArrayMethod_Context struct {
	Caller      vm.Value
	Method      *PyArrayMethodObject
	Descriptors []*PyArray_Descr
	Flags       uint64
	Parameters  any
}

// PyArrayMethod_StridedLoop: data are dataptrs, so object loops reach their slots;
// numeric loops call raw() once per operand per call. Every function type gets the
// thread state first, as the vm's do, for loops that set Python errors.
type PyArrayMethod_StridedLoop func(ts *vm.ThreadState, context *PyArrayMethod_Context,
	data []dataptr, dimensions, strides []npy_intp, transferdata NpyAuxData) int

type PyArrayMethod_GetLoop func(ts *vm.ThreadState, context *PyArrayMethod_Context,
	aligned, moveReferences int, strides []npy_intp,
	outLoop *PyArrayMethod_StridedLoop, outTransferdata *NpyAuxData,
	flags *NPY_ARRAYMETHOD_FLAGS) int

type PyArrayMethod_ResolveDescriptors func(ts *vm.ThreadState, method *PyArrayMethodObject,
	dtypes []*PyArray_DTypeMeta, givenDescrs, loopDescrs []*PyArray_Descr,
	viewOffset *npy_intp) NPY_CASTING

// PyUFuncGenericFunction: the legacy loops (DOUBLE_add, ...).
type PyUFuncGenericFunction func(ts *vm.ThreadState, args []dataptr,
	dimensions, steps []npy_intp, innerloopdata any)

// PyArrayMethodObject (array_method.h).
type PyArrayMethodObject struct {
	vm.Object
	Name                          string
	Nin, Nout                     int
	Casting                       NPY_CASTING
	Flags                         NPY_ARRAYMETHOD_FLAGS
	StaticData                    any
	ResolveDescriptorsWithScalars PyArrayMethod_ResolveDescriptorsWithScalar
	ResolveDescriptors            PyArrayMethod_ResolveDescriptors
	GetStridedLoop                PyArrayMethod_GetLoop
	GetReductionInitial           PyArrayMethod_GetReductionInitial // initial is a dataptr
	StridedLoop                   PyArrayMethod_StridedLoop
	ContiguousLoop                PyArrayMethod_StridedLoop
	UnalignedStridedLoop          PyArrayMethod_StridedLoop
	UnalignedContiguousLoop       PyArrayMethod_StridedLoop
	ContiguousIndexedLoop         PyArrayMethod_StridedLoop
	WrappedMeth                   *PyArrayMethodObject
	WrappedDtypes                 []*PyArray_DTypeMeta
	TranslateGivenDescrs          PyArrayMethod_TranslateGivenDescriptors
	TranslateLoopDescrs           PyArrayMethod_TranslateLoopDescriptors
	LegacyInitial                 *npyBuffer // char legacy_initial[16], as a 16-byte buffer
}

type PyBoundArrayMethodObject struct {
	vm.Object
	Dtypes []*PyArray_DTypeMeta
	Method *PyArrayMethodObject
}

// PyUFuncObject (ufuncobject.h).
type PyUFuncObject struct {
	vm.Object
	Nin, Nout, Nargs    int
	Identity            int
	Functions           []PyUFuncGenericFunction
	Data                []any
	Ntypes              int
	UfuncFlags          int    // _ufunc_flags
	Name                string
	Types               []byte // ntypes*nargs type numbers
	Doc                 string
	Ptr                 any
	Obj                 vm.Value
	Userloops           vm.Value
	CoreEnabled         int
	CoreNumDimIx        int
	CoreNumDims         []int
	CoreDimIxs          []int
	CoreOffsets         []int
	CoreSignature       string
	TypeResolver        PyUFunc_TypeResolutionFunc
	Dict                *vm.DictObject // tp_dictoffset
	OpFlags             []uint32
	IterFlags           uint32
	CoreDimSizes        []npy_intp
	CoreDimFlags        []uint32
	IdentityValue       vm.Value
	DispatchCache       *PyArrayIdentityHash // _dispatch_cache
	Loops               vm.Value             // _loops, a list
	ProcessCoreDimsFunc PyUFunc_ProcessCoreDimsFunc
	// orochi: vectorcall is PyUFunc_Type's TpCall (the vm calls through the type).
}
```

Scalars that derive from a Python type use the vm's struct: `np.float64` is a
`vm.FloatObject` (its value through `vm.PyFloat_AS_DOUBLE` and an exported setter),
later `np.complex128`, `np.str_` and `np.bytes_` likewise. The others have NumPy's
structs (`PyLongScalarObject{vm.Object; Obval int64}`, `PyBoolScalarObject`).

## Static types and sharing between interpreters

- NumPy's static types are package-level values, registered with
  `vm.RegisterStaticType` from `init` and readied with the vm's static types:
  `PyArray_Type`, `PyArrayDescr_TypeFull` (a `PyArray_DTypeMeta`: `np.dtype` is itself
  a DType), `PyArrayDTypeMeta_Type` (registered before every DType), the abstract DTypes
  (`_PyLongDType`, `_PyFloatDType`, `_PyComplexDType`), the scalar types,
  `PyUFunc_Type`, `PyArrayMethod_Type`, `PyBoundArrayMethod_Type`, `PyArrayFlags_Type`.
- The legacy DType classes (`numpy.dtypes.Float64DType`, ...) that
  `dtypemeta_wrap_legacy_descriptor` makes at module init in C are made once per
  process here: their `PyArray_DTypeMeta` values are filled in `init` (from the same
  prototype, names and flags) and registered as static types. `_DTypeMeta` has C's
  flags (no BASETYPE), `dtypemeta_new`, `dtypemeta_init` and `dtypemeta_alloc`, so
  subclassing raises NumPy's errors.
- The builtin descriptors (`@from@_Descr` of arraytypes.c.src) are package-level
  `_PyArray_LegacyDescr` values whose ObType is their DType class, as after
  `Py_SET_TYPE` in C. What needs an interpreter (the hash of each descriptor, the
  casts of `PyArray_InitializeCasts`, the ArrayMethod objects of the legacy casts) is
  made in a `vm.RegisterStaticTypeInit` function, once per process, before the static
  types get their version tags. Afterwards they are immutable: `castingimpls` is filled
  for every pair of builtin DTypes there (what `PyArray_GetCastingImpl` would cache
  lazily), and the type-number tables and `_global_pytype_to_type_dict` are Go maps
  and arrays that nothing writes after.
- Everything that holds an interpreter's objects is per interpreter (next section):
  ufunc objects with their `_loops`, dispatch caches and lazily wrapped legacy loops,
  `npy_static_pydata`, `npy_interned_str`, `n_ops`, the errstate context variable.
  `npy_static_cdata` (pure C data) is package-level and immutable.
- A builtin descriptor refuses `__setstate__` and any other in-place change, where C
  changes the process-wide object: a documented deviation. `add_docstring` (later): the
  docs of `_add_newdocs.py` and `_add_newdocs_scalars.py` are generated into the static
  definitions at build time, so the run-time call only compares, as C does for an equal
  doc.

## Per-interpreter state

The vm gets a slot per interpreter for each extension that asks for one in `init`:

```go
// internal/vm/extapi_state.go
type InterpSlot[T any] struct{ index int }
func NewInterpSlot[T any]() InterpSlot[T]                  // from init only (panics later)
func (s InterpSlot[T]) Get(ts *ThreadState) *T              // nil until Set
func (s InterpSlot[T]) Set(ts *ThreadState, v *T)
```

(an `[]unsafe.Pointer` in `Interpreter`, sized when the interpreter is made: two loads.)
The core keeps:

```go
// npy_static_data.go
type npy_interp_state struct {
	Str          npy_interned_str_struct
	Pydata       npy_static_pydata_struct
	GlobalState  npy_global_state_struct
	NOps         NumericOps // n_ops (number.c)
	Module       vm.Value
}

var npyState = vm.NewInterpSlot[npy_interp_state]()

// npy_state returns the interpreter's state. A static type is reachable without the
// import (object.__subclasses__()), so when the module has not been imported in this
// interpreter it imports numpy._core._multiarray_umath, whose exec makes the state,
// as the import that C's caller necessarily did.
func npy_state(ts *vm.ThreadState) *npy_interp_state
```

C-API-style functions have no module argument; like every vm function, each
translated function takes `ts *vm.ThreadState` first, and reaches the state with
`npy_state(ts)` (`npy_static_pydata.X` -> `npy_state(ts).Pydata.X`). Python code runs
one thread at a time per interpreter (the GIL), so the state needs no lock.

## Templates (.c.src and C++ templates) and generated C

- The C that NumPy's build generates (`__umath_generated.c`, the API tables) is generated
  into Go by Python scripts under `internal/numpy/tools` that import NumPy's own
  code generators from `third_party/numpy-src` (fetched by `tools/fetch-numpy.sh`) and
  run under the oracle interpreter; the `go:generate` line names the command. A loop,
  type resolver or data entry that the tables name and the Go does not define yet is a
  "not translated yet" placeholder, which raises when it is selected.

- `internal/numpy/tools/npysrc` is a Go translation of NumPy's `conv_template.py`
  (`/**begin repeat ... **/`, `#name = a, b#`, `*N`, nested repeats). Each `.c.src`
  becomes a `.go.src` with the same repeat blocks, so the template reads next to the C;
  `go generate` writes the `.go` (marked generated, committed). Conditionals
  (`#if @PW@`) become separate repeat blocks, since Go has no preprocessor and dead
  typed code still has to compile.
- Generics are used where a benchmark shows them as fast as generated code on the hot
  path. Phase 2 measures the float64 add loop and the pairwise sum both ways and keeps
  the generator if generics lose (Go's GC-shape stenciling keeps float64 and int64
  apart, but an operation passed as a type parameter is an indirect call).
- C++ templates (`dispatching.cpp`, `loops_logical.dispatch.cpp`) are translated by
  hand when they have few instances, else through the same generator.

## Floating-point arithmetic

- Where clang (`-ffp-contract=on`, the reference build's) fuses a product into an
  addition or subtraction of the same C expression, the Go calls `math.FMA` the same
  way (`a*b + c*d` -> `math.FMA(a, b, float64(c*d))`); every other product that feeds an
  addition or subtraction is wrapped in `float64(...)`. The slice's loops have no such
  site: add, subtract, multiply, divide and the comparisons have one operation each,
  and the pairwise sum only adds (its products are integer index arithmetic). The
  first sites come with the complex loops, `matmul` and `npy_divmod`'s relatives.
- The pairwise sum keeps C's order exactly: `-0.0` start, 8 accumulators, the combine
  `((r0+r1)+(r2+r3))+((r4+r5)+(r6+r7))`, blocks of `PW_BLOCKSIZE` 128, the split
  `n2 = n/2; n2 -= n2 % 8`. That is what makes `add.reduce` bit-exact.
- Elementary functions go through `npy_math.go` (`npy_exp`, `npy_log`, ...), which calls
  Go's `math` for now; nothing else calls `math.Exp` and the like. Go's `math` differs from
  macOS's libm in the last places for many arguments (on 2026-12-19: `pow` for two thirds
  of random arguments, by up to 17 units, `exp` for a tenth, `log` for 0.2%), so which
  library the wrappers call is still open.
- The FP status is `internal/numpy/fpstatus`, called where NumPy calls
  `npy_clear_floatstatus_barrier` (`ClearFloatstatusBarrier(&b)`) and
  `npy_get_floatstatus_barrier` (`GetFloatstatusBarrier(&b)`, `b.Release()` on error
  paths), and `npy_set_floatstatus_*` (`SetFloatstatus*`). Go's `math` does not raise the
  flags that macOS's libm raises (exp overflow, log divide-by-zero, ...), so the
  `npy_math.go` wrappers raise them with `SetFloatstatus*` where C's libm would.
- `NPY_BEGIN_THREADS` is translated as C does: `vm.PyEval_SaveThread` and
  `vm.PyEval_RestoreThread`, with NumPy's thresholds and its `NPY_NEEDS_PYAPI` checks.

## The vm exports needed first (internal/vm/extapi*.go)

Thin wrappers with doc comments, no behavior:

- Layouts: `type Layout = layout`, `type WeakrefList = weakrefList`,
  `LayoutOf[T](dictOffset uintptr) *Layout`, `LayoutOfWeak[T](dictOffset, func(*T) **WeakrefList)`,
  `TypeLayoutOf[T]() *Layout` (for a struct that embeds TypeObject first: the dict and
  weak-reference fields of the embedded type), `SetLayout(t *TypeObject, l *Layout)`.
- Static types: `RegisterStaticType(t)`, `RegisterStaticTypeInit(func(ts) int)`.
- Conversions: `ObjectOf[T](v Value) *T` (cast), `ValueOf[T](x *T) Value`,
  `TypeValue(t) Value`, `AsType(v) *TypeObject`.
- Method and slot function types: aliases `MethNoargs`, `MethO`, `MethVarargs`,
  `MethVarargsKw`, `MethFastcall`, `MethFastcallKw`, `MethMethod`, and the slot types
  of object_h.go and buffer.go (`BinaryFunc`, `RichCmpFunc`, `GetBufferProc`, ...);
  `SameFunc[F](a, b F) bool` (isFunc), for binop_override.h's slot comparisons.
- Per-interpreter slots: `InterpSlot[T]` (above).
- Private CPython names NumPy uses: `_Py_HashDouble`, and CPython's public
  `Py_EnterRecursiveCall`/`Py_LeaveRecursiveCall` (orochi names them with `_`); the
  setter of `FloatObject`'s value. A private name is exported as X plus the C name
  (`X_Py_HashDouble`); a public CPython name that the vm spells with an underscore is
  exported under the public name (`Py_EnterRecursiveCall`).
- Already exported and used as they are: the `Py*` API (`PyType_Ready`, `PyErr_*`,
  `PyTuple_*`, `PyImport_AppendInittab`, `PyModule_*`, `PyContextVar_*`, ...),
  `TypeObject`'s fields, `PyMethodDef`, `PyMemberDef`, `PyGetSetDef`, `PyModuleDef`.

## Module registration and tests

- `multiarraymodule.go`'s `init` calls
  `vm.PyImport_AppendInittab("numpy._core._multiarray_umath", PyInit__multiarray_umath)`.
  BuiltinImporter finds a dotted built-in name once the parent packages are in
  `sys.modules`.
- The module's init imports NumPy's Python modules `numpy.exceptions`, `numpy._globals`,
  `numpy._core._exceptions` and `numpy._core.printoptions` (npy_static_data.c), as C
  does. The tests' stub packages `numpy` and `numpy._core` have their `__path__` in
  `third_party/numpy-src`, so NumPy's own files load; a test skips with a message when
  `third_party/numpy-src` is absent.
- Python-level tests are in package `core_test`: a helper makes an interpreter with
  `orochi.New(orochi.Options{Stdlib: stdlib.FS, Stdout: &out, Stderr: &out})`, blank-
  imports the core, runs a prelude that creates `numpy` and `numpy._core` as packages
  (`types.ModuleType` with `__path__`) in `sys.modules`, then `Exec`s the snippet and
  compares the output with NumPy's. Expected outputs are files written by a committed
  script that runs the same snippets under the oracle (CPython 3.14.6 + NumPy 2.5.5
  built without SIMD and BLAS), never from the Go code's output. The core's tests also run with `-race`.
- vm tests in internal/vm cover the metaclass static types, the slot, and the dotted
  built-in module (with a test-only module).
