// Translates numpy/_core/src/multiarray/scalartypes.c.src and scalarapi.c of
// NumPy 2.5.5, for the abstract scalar types (generic, number, integer,
// signedinteger, inexact, floating) and the scalar types bool, int64 and
// float64: their type objects, str and repr, the conversions of
// scalarmath.c.src that int(), float() and operator.index() reach, and
// PyArray_Scalar, PyArray_DescrFromScalar and PyArray_DescrFromTypeObject,
// and the scalars' dtype attribute (gentype_typedescr_get).
//
// orochi: how this differs from NumPy:
//   - np.float64 is laid out as the vm's float (vm.FloatObject), as
//     PyDoubleScalarObject is laid out as PyFloatObject in C, so the vm's
//     float code reads it.
//   - The scalar types are static types registered with the vm; np.True_
//     and np.False_ (PyArrayScalar_True and _False) are process-wide
//     immutable objects, as the builtin descriptors.
//   - The methods and number slots of the scalar types that the slice does
//     not reach (gentype's array methods, scalarmath's arithmetic, the
//     float repr, which waits for dragon4) are not translated yet.

package core

import (
	"math"

	"github.com/i2y/orochi/internal/vm"
)

// PyBoolScalarObject is a np.bool scalar.
type PyBoolScalarObject struct {
	vm.Object
	Obval npy_bool
}

// PyLongScalarObject is a np.int64 (C long) scalar.
type PyLongScalarObject struct {
	vm.Object
	Obval int64
}

// The scalar types.
var (
	PyGenericArrType_Type       vm.TypeObject
	PyNumberArrType_Type        vm.TypeObject
	PyIntegerArrType_Type       vm.TypeObject
	PySignedIntegerArrType_Type vm.TypeObject
	PyInexactArrType_Type       vm.TypeObject
	PyFloatingArrType_Type      vm.TypeObject
	PyFlexibleArrType_Type      vm.TypeObject
	PyBoolArrType_Type          vm.TypeObject
	PyLongArrType_Type          vm.TypeObject
	PyDoubleArrType_Type        vm.TypeObject
)

// PyArrayScalar_True and PyArrayScalar_False are np.True_ and np.False_
// (_PyArrayScalar_BoolValues).
var (
	PyArrayScalar_True  PyBoolScalarObject
	PyArrayScalar_False PyBoolScalarObject
)

// PyArrayScalar_FromLong returns np.True_ or np.False_.
func PyArrayScalar_FromLong(i bool) vm.Value {
	if i {
		return vm.ValueOf(&PyArrayScalar_True)
	}
	return vm.ValueOf(&PyArrayScalar_False)
}

// PyArrayScalar_VAL_Bool is PyArrayScalar_VAL(obj, Bool).
func PyArrayScalar_VAL_Bool(obj vm.Value) npy_bool { return vm.ObjectOf[PyBoolScalarObject](obj).Obval }

// PyArrayScalar_VAL_Long is PyArrayScalar_VAL(obj, Long).
func PyArrayScalar_VAL_Long(obj vm.Value) int64 { return vm.ObjectOf[PyLongScalarObject](obj).Obval }

// get_legacy_print_mode returns the legacy printing mode (multiarraymodule.c).
func get_legacy_print_mode(ts *vm.ThreadState) int {
	/* Get the C value of the legacy printing mode.
	 *
	 * It is stored as a Python context variable so we access it via the C
	 * API. For simplicity the mode is encoded as an integer where INT_MAX
	 * means no legacy mode, and '113'/'121'/'125' means 1.13/1.21/1.25 legacy
	 * mode; and 0 maps to INT_MAX. We can upgrade this if we have more
	 * complex requirements in the future.
	 */
	st := npy_state(ts)
	if st == nil {
		return -1
	}
	var format_options vm.Value
	vm.PyContextVar_Get(ts, st.Pydata.format_options, vm.NULL, &format_options)
	if format_options.IsNULL() {
		vm.PyErr_SetString(ts, vm.PyExc_SystemError, "NumPy internal error: unable to get format_options context variable")
		return -1
	}
	var legacy_print_mode vm.Value
	if vm.PyDict_GetItemRef(ts, format_options, st.Str.legacy, &legacy_print_mode) == -1 {
		return -1
	}
	if legacy_print_mode.IsNULL() {
		vm.PyErr_SetString(ts, vm.PyExc_SystemError, "NumPy internal error: unable to get legacy print mode")
		return -1
	}
	ret := vm.PyLong_AsSsize_t(ts, legacy_print_mode)
	if error_converting(ts, int64(ret)) {
		return -1
	}
	if ret == 0 {
		return 1<<31 - 1 // INT_MAX
	}
	return ret
}

func genint_type_str(ts *vm.ThreadState, self vm.Value) vm.Value {
	dtype := PyArray_DescrFromTypeObject(ts, vm.Py_TYPE(self))
	if dtype == nil {
		return vm.NULL
	}
	var item vm.Value
	switch dtype.TypeNum {
	case NPY_LONG:
		item = vm.PyLong_FromLong(PyArrayScalar_VAL_Long(self))
	default:
		return notTranslatedValue(ts, "genint_type_str for "+vm.Py_TYPE(self).TpName)
	}
	return vm.PyObject_Str(ts, item)
}

func genint_type_repr(ts *vm.ThreadState, self vm.Value) vm.Value {
	value_string := genint_type_str(ts, self)
	if value_string.IsNULL() {
		return vm.NULL
	}
	legacy_print_mode := get_legacy_print_mode(ts)
	if legacy_print_mode == -1 {
		return vm.NULL
	}
	if legacy_print_mode <= 125 {
		return value_string
	}
	num := _typenum_fromtypeobj(vm.TypeValue(vm.Py_TYPE(self)), false)
	if num == NPY_NOTYPE {
		/* Not a builtin scalar (presumably), just use the name */
		return vm.PyUnicode_FromFormat(ts, "%s(%S)", vm.Py_TYPE(self).TpName, value_string)
	}
	descr := PyArray_DescrFromType(ts, num) /* cannot fail */
	bitsize := descr.Elsize * 8
	if PyTypeNum_ISUNSIGNED(num) {
		return vm.PyUnicode_FromFormat(ts, "np.uint%d(%S)", bitsize, value_string)
	}
	return vm.PyUnicode_FromFormat(ts, "np.int%d(%S)", bitsize, value_string)
}

func genbool_type_str(ts *vm.ThreadState, self vm.Value) vm.Value {
	if PyArrayScalar_VAL_Bool(self) != 0 {
		return vm.PyUnicode_FromString("True")
	}
	return vm.PyUnicode_FromString("False")
}

func genbool_type_repr(ts *vm.ThreadState, self vm.Value) vm.Value {
	legacy_print_mode := get_legacy_print_mode(ts)
	if legacy_print_mode == -1 {
		return vm.NULL
	}
	if legacy_print_mode <= 125 {
		return genbool_type_str(ts, self)
	}
	if PyArrayScalar_VAL_Bool(self) != 0 {
		return vm.PyUnicode_FromString("np.True_")
	}
	return vm.PyUnicode_FromString("np.False_")
}

func doubletype_repr(ts *vm.ThreadState, self vm.Value) vm.Value {
	// orochi: the float repr waits for the dragon4 translation.
	return notTranslatedValue(ts, "doubletype_repr (Dragon4)")
}

func bool_arrtype_nonzero(ts *vm.ThreadState, a vm.Value) int {
	return int(PyArrayScalar_VAL_Bool(a))
}

func bool_index(ts *vm.ThreadState, a vm.Value) vm.Value {
	return vm.PyLong_FromLong(int64(PyArrayScalar_VAL_Bool(a)))
}

// The conversions of scalarmath.c.src (@name@_int, @name@_float).
func bool_int(ts *vm.ThreadState, a vm.Value) vm.Value { return bool_index(ts, a) }
func bool_float(ts *vm.ThreadState, a vm.Value) vm.Value {
	return vm.PyFloat_FromDouble(float64(PyArrayScalar_VAL_Bool(a)))
}
func long_int(ts *vm.ThreadState, a vm.Value) vm.Value {
	return vm.PyLong_FromLong(PyArrayScalar_VAL_Long(a))
}
func long_float(ts *vm.ThreadState, a vm.Value) vm.Value {
	return vm.PyFloat_FromDouble(float64(PyArrayScalar_VAL_Long(a)))
}
func long_bool(ts *vm.ThreadState, a vm.Value) int {
	if PyArrayScalar_VAL_Long(a) != 0 {
		return 1
	}
	return 0
}

// PyArray_Scalar returns the scalar of the item at data of descr (base is
// the array it belongs to, or NULL).
func PyArray_Scalar(ts *vm.ThreadState, data dataptr, descr *PyArray_Descr, base vm.Value) vm.Value {
	type_num := descr.TypeNum
	if type_num == NPY_BOOL {
		return PyArrayScalar_FromLong(*(*npy_bool)(data.raw()) != 0)
	}
	swap := !PyArray_ISNBO(descr.Byteorder)
	switch type_num {
	case NPY_LONG:
		v := vm.PyType_GenericAlloc(ts, descr.Typeobj, 0)
		u := loadUint64(data)
		if swap {
			byte_swap_vector((*[8]byte)(ptrOf(&u))[:], 8)
		}
		vm.ObjectOf[PyLongScalarObject](v).Obval = int64(u)
		return v
	case NPY_DOUBLE:
		v := vm.PyType_GenericAlloc(ts, descr.Typeobj, 0)
		u := loadUint64(data)
		if swap {
			byte_swap_vector((*[8]byte)(ptrOf(&u))[:], 8)
		}
		vm.FloatObjectSetValue(vm.ObjectOf[vm.FloatObject](v), float64frombits(u))
		return v
	}
	return notTranslatedValue(ts, "PyArray_Scalar for "+descr.Typeobj.TpName)
}

// _typenum_fromtypeobj returns the type number of the scalar type typ, or
// NPY_NOTYPE (scalarapi.c).
func _typenum_fromtypeobj(typ vm.Value, user bool) int {
	t := vm.AsType(typ)
	for i, d := range _builtin_descrs {
		if d != nil && d.Typeobj == t {
			return i
		}
	}
	return NPY_NOTYPE
}

// PyArray_DescrFromTypeObject returns the descriptor of the scalar type
// typ (scalarapi.c).
func PyArray_DescrFromTypeObject(ts *vm.ThreadState, typ *vm.TypeObject) *PyArray_Descr {
	/* if it's a builtin type, then use the typenumber */
	typenum := _typenum_fromtypeobj(vm.TypeValue(typ), true)
	if typenum != NPY_NOTYPE {
		return PyArray_DescrFromType(ts, typenum)
	}
	return notTranslatedDescr(ts, "PyArray_DescrFromTypeObject for "+typ.TpName)
}

func gentype_typedescr_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	d := PyArray_DescrFromScalar(ts, self)
	if d == nil {
		return vm.NULL
	}
	return descrValue(d)
}

// PyArray_DescrFromScalar returns the descriptor of the NumPy scalar sc
// (scalarapi.c).
func PyArray_DescrFromScalar(ts *vm.ThreadState, sc vm.Value) *PyArray_Descr {
	return PyArray_DescrFromTypeObject(ts, vm.Py_TYPE(sc))
}

// PyArray_FromScalar converts the NumPy scalar scalar to a 0-d array of
// its type (scalarapi.c).
//
// orochi: outcode is always NULL here (no caller passes one yet), and the
// scalar types are those of bool, int64 and float64, whose values
// scalar_value copies.
func PyArray_FromScalar(ts *vm.ThreadState, scalar vm.Value, outcode *PyArray_Descr) vm.Value {
	/* convert to 0-dim array of scalar typecode */
	typecode := PyArray_DescrFromScalar(ts, scalar)
	if typecode == nil {
		return vm.NULL
	}
	if outcode != nil {
		return notTranslatedValue(ts, "PyArray_FromScalar with outcode")
	}
	rv := PyArray_NewFromDescr(ts, &PyArray_Type,
		typecode,
		0, nil,
		nil, dataptr{}, 0, vm.NULL)
	if rv.IsNULL() {
		return vm.NULL
	}
	r := asArray(rv)
	/* the dtype used by the array may be different to the one requested */
	typecode = PyArray_DESCR(r)
	// memcpy(PyArray_DATA(r), scalar_value(scalar, typecode), itemsize)
	switch typecode.TypeNum {
	case NPY_BOOL:
		PyArray_DATA(r).bytes(1)[0] = byte(vm.ObjectOf[PyBoolScalarObject](scalar).Obval)
	case NPY_LONG:
		storeInt64(PyArray_DATA(r), vm.ObjectOf[PyLongScalarObject](scalar).Obval, false)
	case NPY_DOUBLE:
		storeInt64(PyArray_DATA(r), int64(math.Float64bits(vm.PyFloat_AS_DOUBLE(scalar))), false)
	default:
		return notTranslatedValue(ts, "scalar_value for "+typecode.Typeobj.TpName)
	}
	return rv
}

// is_anyscalar_exact reports whether obj is a NumPy scalar of a builtin
// scalar type.
func is_anyscalar_exact(obj vm.Value) bool {
	return _typenum_fromtypeobj(vm.TypeValue(vm.Py_TYPE(obj)), false) != NPY_NOTYPE
}

// gentype_alloc is not needed: the vm's PyType_GenericAlloc allocates.

var boolArrType_slots = vm.TypeSlots{
	PyNumberMethods: vm.PyNumberMethods{
		NbBool:  bool_arrtype_nonzero,
		NbInt:   bool_int,
		NbFloat: bool_float,
		NbIndex: bool_index,
	},
}

var longArrType_slots = vm.TypeSlots{
	PyNumberMethods: vm.PyNumberMethods{
		NbBool:  long_bool,
		NbInt:   long_int,
		NbFloat: long_float,
		NbIndex: long_int,
	},
}

// initScalarTypes fills in and registers the scalar types (C's static
// definitions and the parts of setup_scalartypes that set bases).
func initScalarTypes() {
	abstract := func(t *vm.TypeObject, name string, base *vm.TypeObject) {
		*t = vm.TypeObject{
			TpName:      name,
			TpBasicsize: 16, // sizeof(PyObject)
			TpFlags:     vm.Py_TPFLAGS_DEFAULT | vm.Py_TPFLAGS_BASETYPE,
			TpBase:      base,
		}
		vm.SetLayout(t, vm.LayoutOf[vm.Object](0))
	}
	abstract(&PyGenericArrType_Type, "numpy.generic", nil)
	abstract(&PyNumberArrType_Type, "numpy.number", &PyGenericArrType_Type)
	abstract(&PyIntegerArrType_Type, "numpy.integer", &PyNumberArrType_Type)
	abstract(&PySignedIntegerArrType_Type, "numpy.signedinteger", &PyIntegerArrType_Type)
	abstract(&PyInexactArrType_Type, "numpy.inexact", &PyNumberArrType_Type)
	abstract(&PyFloatingArrType_Type, "numpy.floating", &PyInexactArrType_Type)
	abstract(&PyFlexibleArrType_Type, "numpy.flexible", &PyGenericArrType_Type)
	PyGenericArrType_Type.TpDoc = "Base class for numpy scalar types.\n\n    Class from which most (all?) numpy scalar types are derived.  For\n    consistency, exposes the same API as `ndarray`, despite many\n    consequent attributes being either \"get-only,\" or completely irrelevant.\n    This is the class from which it is strongly suggested users should derive\n    custom scalar types.\n\n    "
	PyGenericArrType_Type.TpNew = func(ts *vm.ThreadState, t *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) vm.Value {
		return notTranslatedValue(ts, "gentype_new")
	}
	// orochi: of gentype_getsets, only "dtype" is translated yet.
	PyGenericArrType_Type.TpGetset = []vm.PyGetSetDef{
		{Name: "dtype", Get: gentype_typedescr_get},
	}

	PyBoolArrType_Type = vm.TypeObject{
		TpName:      "numpy.bool",
		TpBasicsize: 24, // sizeof(PyBoolScalarObject)
		TpFlags:     vm.Py_TPFLAGS_DEFAULT,
		TpBase:      &PyGenericArrType_Type,
		TpRepr:      genbool_type_repr,
		TpStr:       genbool_type_str,
		TypeSlots:   &boolArrType_slots,
	}
	vm.SetLayout(&PyBoolArrType_Type, vm.LayoutOf[PyBoolScalarObject](0))
	PyLongArrType_Type = vm.TypeObject{
		TpName:      "numpy.int64",
		TpBasicsize: 24, // sizeof(PyLongScalarObject)
		TpFlags:     vm.Py_TPFLAGS_DEFAULT | vm.Py_TPFLAGS_BASETYPE,
		TpBase:      &PySignedIntegerArrType_Type,
		TpRepr:      genint_type_repr,
		TpStr:       genint_type_str,
		TypeSlots:   &longArrType_slots,
	}
	vm.SetLayout(&PyLongArrType_Type, vm.LayoutOf[PyLongScalarObject](0))
	PyDoubleArrType_Type = vm.TypeObject{
		TpName:      "numpy.float64",
		TpBasicsize: 24, // sizeof(PyDoubleScalarObject)
		TpFlags:     vm.Py_TPFLAGS_DEFAULT | vm.Py_TPFLAGS_BASETYPE,
		TpBase:      &PyFloatingArrType_Type,
		TpRepr:      doubletype_repr,
		TpStr:       doubletype_repr,
		// setup_scalartypes: DUAL_INHERIT(Double, Float, Floating).
		TpBases: vm.ObjectOf[vm.TupleObject](vm.PyTuple_Pack(vm.TypeValue(&PyFloatingArrType_Type), vm.TypeValue(&vm.PyFloat_Type))),
	}
	vm.SetLayout(&PyDoubleArrType_Type, vm.LayoutOf[vm.FloatObject](0))

	PyArrayScalar_False = PyBoolScalarObject{Object: vm.Object{ObType: &PyBoolArrType_Type}, Obval: 0}
	PyArrayScalar_True = PyBoolScalarObject{Object: vm.Object{ObType: &PyBoolArrType_Type}, Obval: 1}

	for _, t := range []*vm.TypeObject{&PyGenericArrType_Type, &PyNumberArrType_Type, &PyIntegerArrType_Type,
		&PySignedIntegerArrType_Type, &PyInexactArrType_Type, &PyFloatingArrType_Type, &PyFlexibleArrType_Type, &PyBoolArrType_Type,
		&PyLongArrType_Type, &PyDoubleArrType_Type} {
		vm.RegisterStaticType(t)
	}
}
