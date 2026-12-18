// Translates numpy/_core/src/multiarray/dtypemeta.c and dtypemeta.h of
// NumPy 2.5.5 (with the declarations of numpy/_core/include/numpy/dtype_api.h):
// the metaclass numpy._DTypeMeta, the DType slots and the wrapping of the
// legacy descriptors in DType classes.
//
// orochi: how this differs from NumPy:
//   - The DType classes of the builtin descriptors, which
//     dtypemeta_wrap_legacy_descriptor makes from a prototype at module
//     init, are made once per process from the same prototype in an init
//     function and registered as static types, which the vm readies with
//     its own (interpreters share them, as they share the builtin
//     descriptors; see internal/numpy/DESIGN.md). PyType_Ready runs then,
//     not inside dtypemeta_wrap_legacy_descriptor.
//   - castingimpls is a Go map that is complete and read-only once the
//     process's static data is made, where C fills a dict lazily.
//   - A slot that returns Py_NotImplemented as a PyArray_DTypeMeta * in C
//     returns notImplementedDType.
//   - The legacy DTypes that the slice does not reach yet (all but bool,
//     long and double) are not made yet.

package core

import (
	"unsafe"

	"github.com/i2y/orochi/internal/vm"
)

// PyArray_DTypeMeta is a DType class: a type whose metatype is
// numpy._DTypeMeta. vm.TypeObject holds the fields of PyHeapTypeObject.
type PyArray_DTypeMeta struct {
	vm.TypeObject
	Singleton  *PyArray_Descr
	TypeNum    int
	ScalarType *vm.TypeObject
	Flags      uint64
	DtSlots    *NPY_DType_Slots
}

// The flags of DTypes.
const (
	NPY_DT_LEGACY     = 1 << 0
	NPY_DT_ABSTRACT   = 1 << 1
	NPY_DT_PARAMETRIC = 1 << 2
	NPY_DT_NUMERIC    = 1 << 3
)

// The slot functions of DTypes (dtype_api.h).
type (
	PyArrayDTypeMeta_DiscoverDescrFromPyobject func(ts *vm.ThreadState, cls *PyArray_DTypeMeta, obj vm.Value) *PyArray_Descr
	PyArrayDTypeMeta_IsKnownScalarType         func(ts *vm.ThreadState, cls *PyArray_DTypeMeta, obj *vm.TypeObject) int
	PyArrayDTypeMeta_DefaultDescriptor         func(ts *vm.ThreadState, cls *PyArray_DTypeMeta) *PyArray_Descr
	PyArrayDTypeMeta_CommonDType               func(ts *vm.ThreadState, dtype1, dtype2 *PyArray_DTypeMeta) *PyArray_DTypeMeta
	PyArrayDTypeMeta_CommonInstance            func(ts *vm.ThreadState, descr1, descr2 *PyArray_Descr) *PyArray_Descr
	PyArrayDTypeMeta_EnsureCanonical           func(ts *vm.ThreadState, descr *PyArray_Descr) *PyArray_Descr
	PyArrayDTypeMeta_SetItem                   func(ts *vm.ThreadState, descr *PyArray_Descr, value vm.Value, data dataptr) int
	PyArrayDTypeMeta_GetItem                   func(ts *vm.ThreadState, descr *PyArray_Descr, data dataptr) vm.Value
	PyArrayDTypeMeta_FinalizeDescriptor        func(ts *vm.ThreadState, descr *PyArray_Descr) *PyArray_Descr
	PyArrayDTypeMeta_GetConstant               func(ts *vm.ThreadState, descr *PyArray_Descr, constantID int, data dataptr) int
)

// NPY_DType_Slots are the slots of a DType (dtypemeta.h).
type NPY_DType_Slots struct {
	DiscoverDescrFromPyobject PyArrayDTypeMeta_DiscoverDescrFromPyobject
	IsKnownScalarType         PyArrayDTypeMeta_IsKnownScalarType
	DefaultDescr              PyArrayDTypeMeta_DefaultDescriptor
	CommonDtype               PyArrayDTypeMeta_CommonDType
	CommonInstance            PyArrayDTypeMeta_CommonInstance
	EnsureCanonical           PyArrayDTypeMeta_EnsureCanonical
	Setitem                   PyArrayDTypeMeta_SetItem
	Getitem                   PyArrayDTypeMeta_GetItem
	GetClearLoop              PyArrayMethod_GetTraverseLoop
	GetFillZeroLoop           PyArrayMethod_GetTraverseLoop
	FinalizeDescr             PyArrayDTypeMeta_FinalizeDescriptor
	GetConstant               PyArrayDTypeMeta_GetConstant
	WithinDtypeCastingimpl    *PyArrayMethodObject
	// Castingimpls maps a DType to the cast to it (a PyArrayMethodObject),
	// or None when there is none (see the header).
	Castingimpls map[*PyArray_DTypeMeta]vm.Value
	F            PyArray_ArrFuncs
}

// notImplementedDType stands for Py_NotImplemented returned as a DType.
var notImplementedDType = &PyArray_DTypeMeta{}

// NPY_DTYPE returns the DType of descr.
func NPY_DTYPE(descr *PyArray_Descr) *PyArray_DTypeMeta {
	return (*PyArray_DTypeMeta)(unsafe.Pointer(descr.ObType))
}

// NPY_DT_SLOTS returns the slots of dtype.
func NPY_DT_SLOTS(dtype *PyArray_DTypeMeta) *NPY_DType_Slots { return dtype.DtSlots }

func NPY_DT_is_legacy(dtype *PyArray_DTypeMeta) bool     { return dtype.Flags&NPY_DT_LEGACY != 0 }
func NPY_DT_is_abstract(dtype *PyArray_DTypeMeta) bool   { return dtype.Flags&NPY_DT_ABSTRACT != 0 }
func NPY_DT_is_parametric(dtype *PyArray_DTypeMeta) bool { return dtype.Flags&NPY_DT_PARAMETRIC != 0 }
func NPY_DT_is_numeric(dtype *PyArray_DTypeMeta) bool    { return dtype.Flags&NPY_DT_NUMERIC != 0 }

// PyArray_DescrCheck reports whether op is a descriptor.
func PyArray_DescrCheck(op vm.Value) bool {
	return vm.PyObject_TypeCheck(op, &PyArrayDescr_TypeFull.TypeObject)
}

// asDTypeMeta returns the DType that v (a DType class) is.
func asDTypeMeta(v vm.Value) *PyArray_DTypeMeta { return vm.ObjectOf[PyArray_DTypeMeta](v) }

// dtypeValue returns the Value of the DType dt.
func dtypeValue(dt *PyArray_DTypeMeta) vm.Value { return vm.TypeValue(&dt.TypeObject) }

// PyArrayDTypeMeta_Type is numpy._DTypeMeta.
var PyArrayDTypeMeta_Type vm.TypeObject

func dtypemeta_alloc(ts *vm.ThreadState, t *vm.TypeObject, items int) vm.Value {
	vm.PyErr_SetString(ts, vm.PyExc_TypeError, "DTypes can only be created using the NumPy API.")
	return vm.NULL
}

func dtypemeta_new(ts *vm.ThreadState, t *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) vm.Value {
	vm.PyErr_SetString(ts, vm.PyExc_TypeError, "Preliminary-API: Cannot subclass DType.")
	return vm.NULL
}

func dtypemeta_init(ts *vm.ThreadState, self vm.Value, args *vm.TupleObject, kwds *vm.DictObject) int {
	vm.PyErr_SetString(ts, vm.PyExc_TypeError, "Preliminary-API: Cannot __init__ DType class.")
	return -1
}

// default_get_constant is the get_constant of DTypes without constants.
func default_get_constant(ts *vm.ThreadState, descr *PyArray_Descr, constantID int, data dataptr) int {
	return 0
}

// legacy_fallback_setitem is the setitem slot of legacy DTypes: the
// legacy setitem with a stand-in array.
func legacy_fallback_setitem(ts *vm.ThreadState, descr *PyArray_Descr, value vm.Value, data dataptr) int {
	arr_fields := PyArrayObject_fields{
		Flags: NPY_ARRAY_WRITEABLE, /* assume array is not behaved. */
		Descr: descr,
	}
	arr_fields.ObType = &PyArray_Type
	return PyDataType_GetArrFuncs(descr).Setitem(ts, value, data, &arr_fields)
}

// legacy_setitem_using_DType is the legacy setitem of DTypes that define
// only the new one.
func legacy_setitem_using_DType(ts *vm.ThreadState, obj vm.Value, data dataptr, arr *PyArrayObject) int {
	if arr == nil {
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError,
			"Using legacy SETITEM with NULL array object is only supported for basic NumPy DTypes.")
		return -1
	}
	return NPY_DT_SLOTS(NPY_DTYPE(PyArray_DESCR(arr))).Setitem(ts, PyArray_DESCR(arr), obj, data)
}

func legacy_dtype_default_new(ts *vm.ThreadState, t *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) vm.Value {
	self := (*PyArray_DTypeMeta)(unsafe.Pointer(t))
	/* TODO: This should allow endianness and possibly metadata */
	if NPY_DT_is_parametric(self) {
		/* reject parametric ones since we would need to get unit, etc. info */
		return vm.PyErr_Format(ts, vm.PyExc_TypeError,
			"Preliminary-API: Flexible/Parametric legacy DType '%S' can only be instantiated using `np.dtype(...)`",
			vm.TypeValue(t))
	}
	if len(args.ObItem) != 0 || (kwds != nil && vm.PyDict_Size(ts, vm.ValueOf(kwds)) != 0) {
		return vm.PyErr_Format(ts, vm.PyExc_TypeError,
			"currently only the no-argument instantiation is supported; use `np.dtype` instead.")
	}
	return vm.ValueOf(self.Singleton)
}

func nonparametric_discover_descr_from_pyobject(ts *vm.ThreadState, cls *PyArray_DTypeMeta, obj vm.Value) *PyArray_Descr {
	/* If the object is of the correct scalar type return our singleton */
	return cls.Singleton
}

func nonparametric_default_descr(ts *vm.ThreadState, cls *PyArray_DTypeMeta) *PyArray_Descr {
	return cls.Singleton
}

// ensure_native_byteorder is the ensure_canonical of most builtin DTypes.
func ensure_native_byteorder(ts *vm.ThreadState, descr *PyArray_Descr) *PyArray_Descr {
	if PyArray_ISNBO(descr.Byteorder) {
		return descr
	}
	return PyArray_DescrNewByteorder(ts, descr, NPY_NATIVE)
}

// python_builtins_are_known_scalar_types is the is_known_scalar_type of
// most legacy DTypes.
func python_builtins_are_known_scalar_types(ts *vm.ThreadState, cls *PyArray_DTypeMeta, pytype *vm.TypeObject) int {
	/*
	 * Always accept the common Python types, this ensures that we do not
	 * convert pyfloat->float64->integers. Subclasses are hopefully rejected
	 * as being discovered.
	 * This is necessary only for python scalar classes which we discover
	 * as valid DTypes.
	 */
	if pytype == &vm.PyFloat_Type {
		return 1
	}
	if pytype == &vm.PyLong_Type {
		return 1
	}
	if pytype == &vm.PyBool_Type {
		return 1
	}
	if pytype == &vm.PyComplex_Type {
		return 1
	}
	if pytype == &vm.PyUnicode_Type {
		return 1
	}
	if pytype == &vm.PyBytes_Type {
		return 1
	}
	return 0
}

// signed_integers_is_known_scalar_types is the is_known_scalar_type of
// the signed integer DTypes.
func signed_integers_is_known_scalar_types(ts *vm.ThreadState, cls *PyArray_DTypeMeta, pytype *vm.TypeObject) int {
	if python_builtins_are_known_scalar_types(ts, cls, pytype) != 0 {
		return 1
	}
	/* Convert our scalars (raise on too large unsigned and NaN, etc.) */
	if vm.PyType_IsSubtype(pytype, &PyGenericArrType_Type) {
		return 1
	}
	return 0
}

func dtypemeta_get_abstract(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	return vm.PyBool_FromLong(NPY_DT_is_abstract(asDTypeMeta(self)))
}

func dtypemeta_get_legacy(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	return vm.PyBool_FromLong(NPY_DT_is_legacy(asDTypeMeta(self)))
}

func dtypemeta_get_parametric(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	return vm.PyBool_FromLong(NPY_DT_is_parametric(asDTypeMeta(self)))
}

func dtypemeta_get_is_numeric(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	return vm.PyBool_FromLong(NPY_DT_is_numeric(asDTypeMeta(self)))
}

// dtypemeta_wrap_legacy_descriptor makes the DType class of the legacy
// descriptor descr (see the header for when it runs).
func dtypemeta_wrap_legacy_descriptor(descr *_PyArray_LegacyDescr, arr_funcs *PyArray_ArrFuncs,
	dtype_super_class *vm.TypeObject, name, alias string) *PyArray_DTypeMeta {
	dt_slots := &NPY_DType_Slots{}
	dt_slots.GetConstant = default_get_constant

	/*
	 * Initialize the struct fields identically to static code by copying
	 * a prototype instances for everything except our own fields which
	 * vary between the DTypes.
	 */
	dtype_class := &PyArray_DTypeMeta{
		TypeObject: vm.TypeObject{
			Object:      vm.Object{ObType: &PyArrayDTypeMeta_Type},
			TpBasicsize: int(unsafe.Sizeof(legacyDescrSizeof{})),
			TpFlags:     vm.Py_TPFLAGS_DEFAULT,
			TpNew:       legacy_dtype_default_new,
		},
		Flags: NPY_DT_LEGACY,
	}
	/* Fix name and superclass of the Type*/
	dtype_class.TpName = name
	dtype_class.TpBase = dtype_super_class
	dtype_class.DtSlots = dt_slots
	vm.SetLayout(&dtype_class.TypeObject, vm.LayoutOf[_PyArray_LegacyDescr](0))

	/* Let python finish the initialization */
	// orochi: the vm readies the registered static types (see the header).
	vm.RegisterStaticType(&dtype_class.TypeObject)
	dt_slots.Castingimpls = map[*PyArray_DTypeMeta]vm.Value{}

	/*
	 * Fill DTypeMeta information that varies between DTypes, any variable
	 * type information would need to be set before PyType_Ready().
	 */
	dtype_class.Singleton = &descr.PyArray_Descr
	dtype_class.ScalarType = descr.Typeobj
	dtype_class.TypeNum = descr.TypeNum
	dt_slots.F = *arr_funcs

	/* Set default functions (correct for most dtypes, override below) */
	dt_slots.DefaultDescr = nonparametric_default_descr
	dt_slots.DiscoverDescrFromPyobject = nonparametric_discover_descr_from_pyobject
	dt_slots.IsKnownScalarType = python_builtins_are_known_scalar_types
	dt_slots.CommonDtype = default_builtin_common_dtype
	dt_slots.CommonInstance = nil
	dt_slots.EnsureCanonical = ensure_native_byteorder
	dt_slots.FinalizeDescr = nil
	// May be overwritten, but if not provide fallback via array struct hack.
	// `getitem` is a trickier because of structured dtypes returning views.
	if dt_slots.F.Setitem == nil {
		dt_slots.F.Setitem = legacy_setitem_using_DType
	}
	dt_slots.Setitem = legacy_fallback_setitem
	dt_slots.Getitem = nil

	if PyTypeNum_ISSIGNED(dtype_class.TypeNum) {
		/* Convert our scalars (raise on too large unsigned and NaN, etc.) */
		dt_slots.IsKnownScalarType = signed_integers_is_known_scalar_types
	}
	// orochi: user DTypes, object, datetimes, strings, unicode and void
	// (the other branches of C's chain) are not made yet.

	if PyTypeNum_ISNUMBER(dtype_class.TypeNum) {
		dtype_class.Flags |= NPY_DT_NUMERIC
	}

	// orochi: C's _add_dtype_helper registers the DType (and its alias) in
	// _global_pytype_to_type_dict and in numpy.dtypes; see
	// _PyArray_MapPyTypeToDType.
	if _PyArray_MapPyTypeToDType(dtype_class, descr.Typeobj, PyTypeNum_ISUSERDEF(dtype_class.TypeNum)) < 0 {
		panic("orochi: cannot map the scalar type of " + name)
	}
	_ = alias
	return dtype_class
}

// legacyDescrSizeof has the size of C's _PyArray_LegacyDescr (the
// __basicsize__ of the legacy DType classes): PyObject_HEAD, typeobj, four
// chars, type_num, flags, elsize, alignment, metadata, hash,
// reserved_null[2], subarray, fields, names, c_metadata.
type legacyDescrSizeof struct {
	head                  [2]uintptr
	typeobj               uintptr
	kind, typ, bo, former byte
	typeNum               int32
	flags                 uint64
	elsize, alignment     int64
	metadata              uintptr
	hash                  int64
	reserved              [2]uintptr
	subarray, fields      uintptr
	names, cMetadata      uintptr
}

// descrSizeof has the size of C's PyArray_Descr (_PyArray_DescrNumPy2).
type descrSizeof struct {
	head                  [2]uintptr
	typeobj               uintptr
	kind, typ, bo, former byte
	typeNum               int32
	flags                 uint64
	elsize, alignment     int64
	metadata              uintptr
	hash                  int64
	reserved              [2]uintptr
}

// dtypeMetaSizeof has the size of C's PyArray_DTypeMeta on CPython 3.14
// (sizeof(PyHeapTypeObject) is 936 on 64-bit builds): singleton, type_num,
// scalar_type, flags, dt_slots, reserved[3] (1000 bytes, as the oracle reports).
const dtypeMetaSizeof = 936 + 8*8

// The builtin DTypes (C's _Bool_dtype, _Long_dtype, ...).
var (
	_Bool_dtype   *PyArray_DTypeMeta
	_Long_dtype   *PyArray_DTypeMeta
	_Double_dtype *PyArray_DTypeMeta
)

// initDTypeMetaType makes numpy._DTypeMeta (called first by the init of
// multiarraymodule.go, which orders the static types).
func initDTypeMetaType() {
	PyArrayDTypeMeta_Type = vm.TypeObject{
		TpName:      "numpy._DTypeMeta",
		TpBasicsize: dtypeMetaSizeof,
		/* Types are garbage collected (see dtypemeta_is_gc documentation) */
		TpFlags: vm.Py_TPFLAGS_DEFAULT | vm.Py_TPFLAGS_HAVE_GC,
		TpDoc:   "Preliminary NumPy API: The Type of NumPy DTypes (metaclass)",
		TpMembers: []vm.PyMemberDef{{Name: "type", Get: func(ts *vm.ThreadState, o vm.Value) vm.Value {
			if st := asDTypeMeta(o).ScalarType; st != nil {
				return vm.TypeValue(st)
			}
			return vm.Py_None
		}, ReadOnly: true, Doc: "scalar type corresponding to the DType."}},
		TpGetset: []vm.PyGetSetDef{
			{Name: "_abstract", Get: dtypemeta_get_abstract},
			{Name: "_legacy", Get: dtypemeta_get_legacy},
			{Name: "_parametric", Get: dtypemeta_get_parametric},
			{Name: "_is_numeric", Get: dtypemeta_get_is_numeric},
		},
		TpBase: &vm.PyType_Type, /* set to PyType_Type at import time */
		TpInit: dtypemeta_init,
		TpNew:  dtypemeta_new,
	}
	// orochi: dtypemeta_alloc is the tp_alloc that refuses; TypeObject has
	// no tp_alloc and tp_new refuses first.
	_ = dtypemeta_alloc
	vm.SetLayout(&PyArrayDTypeMeta_Type, vm.TypeLayoutOf[PyArray_DTypeMeta]())
	vm.RegisterStaticType(&PyArrayDTypeMeta_Type)
}
