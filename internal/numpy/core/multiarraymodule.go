// Translates numpy/_core/src/multiarray/multiarraymodule.c of NumPy 2.5.5
// for the slice: the module numpy._core._multiarray_umath (its static
// types, set up in C's _multiarray_umath_exec, and its exec function) and
// the functions array, empty and zeros.
//
// orochi: how this differs from NumPy:
//   - The static types are set up once per process, in init below, in the
//     order of C's module exec (Go runs the init functions of the files of
//     a package in file-name order, so one init orders them). Each
//     interpreter that imports the module gets its own copies of the
//     types' dicts (see the vm's static types) and its own module state.
//   - The arguments are parsed with the vm's PyArg_ParseTupleAndKeywords,
//     not with NumPy's npy_parse_arguments; the error messages for bad
//     arguments can differ.
//   - The functions and constants of the module not listed above are not
//     there yet.

package core

import (
	"github.com/i2y/orochi/internal/vm"
)

func init() {
	initDTypeMetaType()
	initDescrType()
	initScalarTypes()
	initArrayType()
	initArrayFlagsType()
	initAbstractDTypes()
	initBuiltinDescrs()
	initialize_and_map_pytypes_to_dtypes()
	initUmathTypes()

	vm.PyImport_AppendInittab("numpy._core._multiarray_umath", func(ts *vm.ThreadState) vm.Value {
		return vm.PyModule_FromDef(ts, &moduledef)
	})
}

var moduledef = vm.PyModuleDef{
	MName: "_multiarray_umath",
	MSlots: []vm.PyModuleDef_Slot{
		{Slot: vm.Py_mod_multiple_interpreters, Value: vm.Py_MOD_PER_INTERPRETER_GIL_SUPPORTED},
		{Slot: vm.Py_mod_gil, Value: vm.Py_MOD_GIL_NOT_USED},
	},
	MMethods: []vm.PyMethodDef{
		{MlName: "array", MlMeth: vm.MethVarargsKw(array_array), MlFlags: vm.METH_VARARGS | vm.METH_KEYWORDS},
		{MlName: "empty", MlMeth: vm.MethVarargsKw(array_empty), MlFlags: vm.METH_VARARGS | vm.METH_KEYWORDS},
		{MlName: "zeros", MlMeth: vm.MethVarargsKw(array_zeros), MlFlags: vm.METH_VARARGS | vm.METH_KEYWORDS},
		{MlName: "_make_extobj", MlMeth: vm.MethFastcallKw(extobj_make_extobj), MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS},
		{MlName: "_get_extobj_dict", MlMeth: vm.MethNoargs(extobj_get_extobj_dict), MlFlags: vm.METH_NOARGS},
		{MlName: "asarray", MlMeth: vm.MethFastcallKw(array_asarray), MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS},
		{MlName: "asanyarray", MlMeth: vm.MethFastcallKw(array_asanyarray), MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS},
		{MlName: "ascontiguousarray", MlMeth: vm.MethFastcallKw(array_ascontiguousarray), MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS},
		{MlName: "asfortranarray", MlMeth: vm.MethFastcallKw(array_asfortranarray), MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS},
		{MlName: "empty_like", MlMeth: vm.MethFastcallKw(array_empty_like), MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS},
		{MlName: "copyto", MlMeth: vm.MethFastcallKw(array_copyto), MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS},
		{MlName: "can_cast", MlMeth: vm.MethFastcallKw(array_can_cast_safely), MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS},
		{MlName: "promote_types", MlMeth: vm.MethFastcall(array_promote_types), MlFlags: vm.METH_FASTCALL},
		{MlName: "result_type", MlMeth: vm.MethFastcall(array_result_type), MlFlags: vm.METH_FASTCALL},
	},
	MExec: _multiarray_umath_exec,
}

// _multiarray_umath_exec is the module's exec function.
func _multiarray_umath_exec(ts *vm.ThreadState, m vm.Value) int {
	st := &npy_interp_state{}
	npyState.Set(ts, st)

	/* Initialize CPU features */
	/* Initialize static globals */
	if intern_strings(ts, &st.Str) < 0 {
		return -1
	}
	if initialize_static_globals(ts, st) < 0 {
		return -1
	}

	d := vm.PyModule_GetDict(ts, m)
	if d.IsNULL() {
		return -1
	}

	/*
	 * PyExc_Exception should catch all the standard errors that are
	 * now raised instead of the string exception "multiarray.error"
	 * This is for backward compatibility with existing code.
	 */
	vm.PyDict_SetItemString(ts, d, "error", vm.TypeValue(vm.PyExc_Exception))

	for _, c := range []struct {
		name  string
		value int
	}{
		{"ALLOW_THREADS", 1},
		{"BUFSIZE", NPY_BUFSIZE},
		{"CLIP", NPY_CLIP},
		{"ITEM_HASOBJECT", NPY_ITEM_HASOBJECT},
		{"LIST_PICKLE", NPY_LIST_PICKLE},
		{"ITEM_IS_POINTER", NPY_ITEM_IS_POINTER},
		{"NEEDS_INIT", NPY_NEEDS_INIT},
		{"NEEDS_PYAPI", NPY_NEEDS_PYAPI},
		{"USE_GETITEM", NPY_USE_GETITEM},
		{"USE_SETITEM", NPY_USE_SETITEM},
		{"RAISE", NPY_RAISE},
		{"WRAP", NPY_WRAP},
		{"MAXDIMS", NPY_MAXDIMS},
		{"MAY_SHARE_BOUNDS", NPY_MAY_SHARE_BOUNDS},
		{"MAY_SHARE_EXACT", NPY_MAY_SHARE_EXACT},
	} {
		if vm.PyDict_SetItemString(ts, d, c.name, vm.PyLong_FromLong(int64(c.value))) < 0 {
			return -1
		}
	}

	for _, t := range []struct {
		name string
		typ  *vm.TypeObject
	}{
		{"ndarray", &PyArray_Type},
		{"dtype", &PyArrayDescr_TypeFull.TypeObject},
		{"generic", &PyGenericArrType_Type},
		{"number", &PyNumberArrType_Type},
		{"integer", &PyIntegerArrType_Type},
		{"signedinteger", &PySignedIntegerArrType_Type},
		{"inexact", &PyInexactArrType_Type},
		{"floating", &PyFloatingArrType_Type},
		{"flexible", &PyFlexibleArrType_Type},
	} {
		if vm.PyDict_SetItemString(ts, d, t.name, vm.TypeValue(t.typ)) < 0 {
			return -1
		}
	}

	// initialize static references to ndarray.__array_*__ special methods
	// orochi: __array_function__ is not translated yet.
	st.Pydata.ndarray_array_finalize = vm.PyObject_GetAttrString(ts,
		vm.TypeValue(&PyArray_Type), "__array_finalize__")
	if st.Pydata.ndarray_array_finalize.IsNULL() {
		return -1
	}
	st.Pydata.ndarray_array_ufunc = vm.PyObject_GetAttrString(ts,
		vm.TypeValue(&PyArray_Type), "__array_ufunc__")
	if st.Pydata.ndarray_array_ufunc.IsNULL() {
		return -1
	}
	return _multiarray_umath_exec_umath(ts, m)
}

// The constants of the module (ndarraytypes.h).
const (
	NPY_BUFSIZE          = 8192
	NPY_CLIP             = 0
	NPY_WRAP             = 1
	NPY_RAISE            = 2
	NPY_MAY_SHARE_BOUNDS = 0
	NPY_MAY_SHARE_EXACT  = -1
)

// npy_dtype_info is a DType with an optional descriptor.
type npy_dtype_info struct {
	dtype *PyArray_DTypeMeta
	descr *PyArray_Descr
}

// PyArray_DTypeOrDescrConverterRequired converts obj to a DType class
// and, if given, a descriptor (descriptor.c).
func PyArray_DTypeOrDescrConverterRequired(ts *vm.ThreadState, obj vm.Value, dt_info *npy_dtype_info) int {
	/*
	 * Allow dtype classes pass, this could also be generalized to at least
	 * some scalar types (right now most of these give instances or)
	 */
	dt_info.dtype = nil
	dt_info.descr = nil

	if vm.PyObject_TypeCheck(obj, &PyArrayDTypeMeta_Type) {
		if vm.AsType(obj) == &PyArrayDescr_TypeFull.TypeObject {
			vm.PyErr_SetString(ts, vm.PyExc_TypeError, "Cannot convert np.dtype into a dtype.")
			return NPY_FAIL
		}
		dt_info.dtype = asDTypeMeta(obj)
		return NPY_SUCCEED
	}
	var descr *PyArray_Descr
	if PyArray_DescrConverter(ts, obj, &descr) != NPY_SUCCEED {
		return NPY_FAIL
	}
	/*
	 * The above converts e.g. "S" or "S0" to the prototype instance, we make
	 * it behave the same as the DType.  This is not fully correct, "S0" should
	 * be considered an instance with actual 0 length.
	 * TODO: It would be nice to fix that eventually.
	 */
	PyArray_ExtractDTypeAndDescriptor(descr, &dt_info.descr, &dt_info.dtype)
	return NPY_SUCCEED
}

// PyArray_DTypeOrDescrConverterOptional is the converter that leaves
// dt_info as it is for None.
func PyArray_DTypeOrDescrConverterOptional(ts *vm.ThreadState, obj vm.Value, dt_info *npy_dtype_info) int {
	if vm.Is(obj, vm.Py_None) {
		/* caller must have initialized for the optional version */
		return NPY_SUCCEED
	}
	return PyArray_DTypeOrDescrConverterRequired(ts, obj, dt_info)
}

// PyArray_ExtractDTypeAndDescriptor splits dtype into its DType and,
// unless it is a legacy parametric prototype, the descriptor.
func PyArray_ExtractDTypeAndDescriptor(dtype *PyArray_Descr, out_descr **PyArray_Descr, out_DType **PyArray_DTypeMeta) {
	*out_DType = nil
	*out_descr = nil

	if dtype != nil {
		*out_DType = NPY_DTYPE(dtype)
		if !descr_is_legacy_parametric_instance(dtype, *out_DType) {
			*out_descr = dtype
		}
	}
}

// descr_is_legacy_parametric_instance reports whether descr is an unsized
// flexible legacy descriptor (such as "S" or "V").
func descr_is_legacy_parametric_instance(descr *PyArray_Descr, DType *PyArray_DTypeMeta) bool {
	if !NPY_DT_is_legacy(DType) {
		return false
	}
	if PyDataType_ISUNSIZED(descr) {
		return true
	}
	/* Flexible descr with generic time unit (which can be adapted) */
	if PyDataType_ISDATETIME(descr) {
		panic("orochi: not translated yet: descr_is_legacy_parametric_instance (datetimes)")
	}
	return false
}

// PyArray_CopyConverter converts the copy argument (True, False, None or
// np._CopyMode) (conversion_utils.c).
func PyArray_CopyConverter(ts *vm.ThreadState, obj vm.Value, copymode *NPY_COPYMODE) int {
	if vm.Is(obj, vm.Py_None) {
		*copymode = NPY_COPY_IF_NEEDED
		return NPY_SUCCEED
	}

	var int_copymode int
	numpy_CopyMode := npy_state(ts).Pydata._CopyMode

	if vm.Py_TYPE(obj) == vm.AsType(numpy_CopyMode) {
		mode_value := vm.PyObject_GetAttrString(ts, obj, "value")
		if mode_value.IsNULL() {
			return NPY_FAIL
		}
		int_copymode = int(vm.PyLong_AsLong(ts, mode_value))
		if error_converting(ts, int64(int_copymode)) {
			return NPY_FAIL
		}
	} else if vm.PyUnicode_Check(obj) {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError,
			"strings are not allowed for 'copy' keyword. Use True/False/None instead.")
		return NPY_FAIL
	} else {
		var bool_copymode bool
		if PyArray_BoolConverter(ts, obj, &bool_copymode) != NPY_SUCCEED {
			return NPY_FAIL
		}
		int_copymode = boolInt(bool_copymode)
	}

	*copymode = NPY_COPYMODE(int_copymode)
	return NPY_SUCCEED
}

// STRIDING_OK reports whether op's layout fits order.
func STRIDING_OK(op *PyArrayObject, order NPY_ORDER) bool {
	return order == NPY_ANYORDER || order == NPY_KEEPORDER ||
		(order == NPY_CORDER && PyArray_IS_C_CONTIGUOUS(op)) ||
		(order == NPY_FORTRANORDER && PyArray_IS_F_CONTIGUOUS(op))
}

func _array_fromobject_generic(ts *vm.ThreadState, op vm.Value, in_descr *PyArray_Descr, in_DType *PyArray_DTypeMeta,
	copyMode NPY_COPYMODE, order NPY_ORDER, subok bool, ndmin, ndmax int) vm.Value {
	var ret vm.Value
	flags := 0

	/* Hold on to `in_descr` as `dtype`, since we may also set it below. */
	dtype := in_descr

	if ndmin > ndmax {
		return vm.PyErr_Format(ts, vm.PyExc_ValueError, "ndmin must be <= ndmax (%d)", ndmax)
	}
	/* fast exit if simple call */
	if PyArray_CheckExact(op) || (subok && PyArray_Check(op)) {
		oparr := asArray(op)
		if dtype == nil && in_DType == nil {
			/*
			 * User did not ask for a specific dtype instance or class. So
			 * we can return either self or a copy.
			 */
			if copyMode != NPY_COPY_ALWAYS && STRIDING_OK(oparr, order) {
				ret = op
				goto finish
			}
			if copyMode == NPY_COPY_NEVER {
				vm.PyErr_SetString(ts, vm.PyExc_ValueError, npy_no_copy_err_msg)
				return vm.NULL
			}
			ret = PyArray_NewCopy(ts, oparr, order)
			goto finish
		} else if dtype == nil {
			return notTranslatedValue(ts, "PyArray_AdaptDescriptorToArray")
		}

		/* One more chance for faster exit if user specified the dtype. */
		oldtype := PyArray_DESCR(oparr)
		// orochi: PyArray_SafeCast(oldtype, dtype, NO_CASTING) with a view
		// offset is PyArray_EquivTypes for the DTypes translated so far.
		eq := PyArray_EquivTypes(ts, oldtype, dtype)
		if eq < 0 {
			return vm.NULL
		}
		if eq == 1 {
			if copyMode != NPY_COPY_ALWAYS && STRIDING_OK(oparr, order) {
				if oldtype == dtype {
					ret = op
				} else {
					/* Create a new PyArrayObject from the caller's
					 * PyArray_Descr. Use the reference `op` as the base
					 * object. */
					ret = PyArray_NewFromDescrAndBase(ts, vm.Py_TYPE(op), dtype, PyArray_NDIM(oparr),
						PyArray_DIMS(oparr), PyArray_STRIDES(oparr), PyArray_DATA(oparr), PyArray_FLAGS(oparr), op, op)
				}
				goto finish
			}
			if copyMode == NPY_COPY_NEVER {
				vm.PyErr_SetString(ts, vm.PyExc_ValueError, "Unable to avoid copy while creating a new array.")
				return vm.NULL
			}
			ret = PyArray_NewCopy(ts, oparr, order)
			if oldtype == dtype || ret.IsNULL() {
				goto finish
			}
			asArray(ret).Descr = oldtype
			goto finish
		}
	}

	if copyMode == NPY_COPY_ALWAYS {
		flags = NPY_ARRAY_ENSURECOPY
	} else if copyMode == NPY_COPY_NEVER {
		flags = NPY_ARRAY_ENSURENOCOPY
	}
	if order == NPY_CORDER {
		flags |= NPY_ARRAY_C_CONTIGUOUS
	} else if order == NPY_FORTRANORDER ||
		/* order == NPY_ANYORDER && */
		(PyArray_Check(op) && PyArray_ISFORTRAN(asArray(op))) {
		flags |= NPY_ARRAY_F_CONTIGUOUS
	}
	if !subok {
		flags |= NPY_ARRAY_ENSUREARRAY
	}

	flags |= NPY_ARRAY_FORCECAST

	ret = PyArray_CheckFromAny_int(ts, op, dtype, in_DType, 0, ndmax, flags, vm.NULL)

finish:
	if ret.IsNULL() {
		return vm.NULL
	}

	nd := PyArray_NDIM(asArray(ret))
	if nd >= ndmin {
		return ret
	}
	/*
	 * create a new array from the same data with ones in the shape
	 * steals a reference to ret
	 */
	return _prepend_ones(ts, asArray(ret), nd, ndmin, order)
}

// _prepend_ones returns a view of arr with ones prepended to its shape up
// to ndmin dimensions.
func _prepend_ones(ts *vm.ThreadState, arr *PyArrayObject, nd, ndmin int, order NPY_ORDER) vm.Value {
	var newdims, newstrides [NPY_MAXDIMS]npy_intp
	var newstride npy_intp

	if order == NPY_FORTRANORDER || PyArray_ISFORTRAN(arr) || PyArray_NDIM(arr) == 0 {
		newstride = PyArray_ITEMSIZE(arr)
	} else {
		newstride = PyArray_STRIDES(arr)[0] * PyArray_DIMS(arr)[0]
	}

	num := ndmin - nd
	for i := 0; i < num; i++ {
		newdims[i] = 1
		newstrides[i] = newstride
	}
	for i := num; i < ndmin; i++ {
		k := i - num
		newdims[i] = PyArray_DIMS(arr)[k]
		newstrides[i] = PyArray_STRIDES(arr)[k]
	}

	return PyArray_NewFromDescrAndBase(ts, vm.Py_TYPE(arrayValue(arr)), PyArray_DESCR(arr), ndmin,
		newdims[:ndmin], newstrides[:ndmin], PyArray_DATA(arr), PyArray_FLAGS(arr), arrayValue(arr), arrayValue(arr))
}

func array_array(ts *vm.ThreadState, self vm.Value, args *vm.TupleObject, kwds *vm.DictObject) vm.Value {
	var op vm.Value
	subok := false
	copyMode := NPY_COPY_ALWAYS
	ndmin := 0
	ndmax := NPY_MAXDIMS
	var dt_info npy_dtype_info
	order := NPY_KEEPORDER
	like := vm.Py_None

	if len(args.ObItem) != 1 || kwds != nil {
		var dtypeObj, copyObj, orderObj, subokObj, ndminObj, ndmaxObj vm.Value
		if !vm.PyArg_ParseTupleAndKeywords(ts, args, kwds, "O|O$OOOOOO:array",
			[]string{"object", "dtype", "copy", "order", "subok", "ndmin", "ndmax", "like"},
			&op, &dtypeObj, &copyObj, &orderObj, &subokObj, &ndminObj, &ndmaxObj, &like) {
			return vm.NULL
		}
		if !dtypeObj.IsNULL() && PyArray_DTypeOrDescrConverterOptional(ts, dtypeObj, &dt_info) == NPY_FAIL {
			return vm.NULL
		}
		if !copyObj.IsNULL() && PyArray_CopyConverter(ts, copyObj, &copyMode) == NPY_FAIL {
			return vm.NULL
		}
		if !orderObj.IsNULL() && PyArray_OrderConverter(ts, orderObj, &order) == NPY_FAIL {
			return vm.NULL
		}
		if !subokObj.IsNULL() && PyArray_BoolConverter(ts, subokObj, &subok) == NPY_FAIL {
			return vm.NULL
		}
		if !ndminObj.IsNULL() && PyArray_PythonPyIntFromInt(ts, ndminObj, &ndmin) == NPY_FAIL {
			return vm.NULL
		}
		if !ndmaxObj.IsNULL() && PyArray_PythonPyIntFromInt(ts, ndmaxObj, &ndmax) == NPY_FAIL {
			return vm.NULL
		}
		if like.IsNULL() {
			like = vm.Py_None
		}
		if !vm.Is(like, vm.Py_None) {
			return notTranslatedValue(ts, "array_implement_c_array_function_creation")
		}
	} else {
		/* Fast path for symmetry (we copy by default which is slow) */
		op = args.ObItem[0]
	}

	if ndmax > NPY_MAXDIMS || ndmax < 0 {
		return vm.PyErr_Format(ts, vm.PyExc_ValueError, "ndmax must be in the range [0, NPY_MAXDIMS (%d)] ", NPY_MAXDIMS)
	}

	return _array_fromobject_generic(ts, op, dt_info.descr, dt_info.dtype, copyMode, order, subok, ndmin, ndmax)
}

// PyArray_PythonPyIntFromInt converts obj to a C int, refusing floats
// (npy_argparse.c).
func PyArray_PythonPyIntFromInt(ts *vm.ThreadState, obj vm.Value, value *int) int {
	/* Pythons behaviour is to check only for float explicitly... */
	if vm.PyFloat_Check(obj) {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "integer argument expected, got float")
		return NPY_FAIL
	}

	result := vm.PyLong_AsLong(ts, obj)
	if error_converting(ts, result) {
		return NPY_FAIL
	}
	if result > 1<<31-1 || result < -1<<31 {
		vm.PyErr_SetString(ts, vm.PyExc_OverflowError, "Python int too large to convert to C int")
		return NPY_FAIL
	}

	*value = int(result)
	return NPY_SUCCEED
}

// parseShapeDtypeOrder parses the arguments of empty and zeros.
func parseShapeDtypeOrder(ts *vm.ThreadState, fname string, args *vm.TupleObject, kwds *vm.DictObject,
	shape *PyArray_Dims, dt_info *npy_dtype_info, order *NPY_ORDER) bool {
	var shapeObj, dtypeObj, orderObj, deviceObj, likeObj vm.Value
	if !vm.PyArg_ParseTupleAndKeywords(ts, args, kwds, "O|OO$OO:"+fname,
		[]string{"shape", "dtype", "order", "device", "like"}, &shapeObj, &dtypeObj, &orderObj, &deviceObj, &likeObj) {
		return false
	}
	if PyArray_IntpConverter(ts, shapeObj, shape) == NPY_FAIL {
		return false
	}
	if !dtypeObj.IsNULL() && PyArray_DTypeOrDescrConverterOptional(ts, dtypeObj, dt_info) == NPY_FAIL {
		return false
	}
	if !orderObj.IsNULL() && PyArray_OrderConverter(ts, orderObj, order) == NPY_FAIL {
		return false
	}
	if !deviceObj.IsNULL() && !vm.Is(deviceObj, vm.Py_None) {
		if !vm.PyUnicode_Check(deviceObj) || vm.PyUnicode_AsUTF8(vm.ObjectOf[vm.StrObject](deviceObj)) != "cpu" {
			vm.PyErr_Format(ts, vm.PyExc_ValueError,
				"Device not understood. Only \"cpu\" is allowed, but received: %S", deviceObj)
			return false
		}
	}
	if !likeObj.IsNULL() && !vm.Is(likeObj, vm.Py_None) {
		notTranslated(ts, "array_implement_c_array_function_creation")
		return false
	}
	return true
}

func orderIsF(ts *vm.ThreadState, order NPY_ORDER) (bool, bool) {
	switch order {
	case NPY_CORDER:
		return false, true
	case NPY_FORTRANORDER:
		return true, true
	}
	vm.PyErr_SetString(ts, vm.PyExc_ValueError, "only 'C' or 'F' order is permitted")
	return false, false
}

func array_empty(ts *vm.ThreadState, self vm.Value, args *vm.TupleObject, kwds *vm.DictObject) vm.Value {
	var dt_info npy_dtype_info
	order := NPY_CORDER
	var shape PyArray_Dims

	if !parseShapeDtypeOrder(ts, "empty", args, kwds, &shape, &dt_info, &order) {
		return vm.NULL
	}
	is_f_order, ok := orderIsF(ts, order)
	if !ok {
		return vm.NULL
	}
	return PyArray_Empty_int(ts, shape.Len, shape.Ptr, dt_info.descr, dt_info.dtype, boolInt(is_f_order))
}

func array_zeros(ts *vm.ThreadState, self vm.Value, args *vm.TupleObject, kwds *vm.DictObject) vm.Value {
	var dt_info npy_dtype_info
	order := NPY_CORDER
	var shape PyArray_Dims

	if !parseShapeDtypeOrder(ts, "zeros", args, kwds, &shape, &dt_info, &order) {
		return vm.NULL
	}
	is_f_order, ok := orderIsF(ts, order)
	if !ok {
		return vm.NULL
	}
	return PyArray_Zeros_int(ts, shape.Len, shape.Ptr, dt_info.descr, dt_info.dtype, boolInt(is_f_order))
}
