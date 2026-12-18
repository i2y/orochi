// Translates numpy/_core/src/multiarray/abstractdtypes.c and abstractdtypes.h
// of NumPy 2.5.5: the abstract DTypes (_IntegerAbstractDType,
// _FloatAbstractDType, _ComplexAbstractDType) and the DTypes of Python's
// int, float and complex, which make Python scalars weak (NEP 50).
//
// orochi: the DTypes are static types made in an init function and readied
// by the vm with its own (initialize_and_map_pytypes_to_dtypes's
// PyType_Ready calls). Branches that reach DTypes not made yet (user
// DTypes, half, the complex DTypes) raise "not translated yet".

package core

import "github.com/i2y/orochi/internal/vm"

func int_default_descriptor(ts *vm.ThreadState, cls *PyArray_DTypeMeta) *PyArray_Descr {
	return PyArray_DescrFromType(ts, NPY_INTP)
}

func discover_descriptor_from_pylong(ts *vm.ThreadState, cls *PyArray_DTypeMeta, obj vm.Value) *PyArray_Descr {
	value, overflow := vm.PyLong_AsLongLongAndOverflow(ts, obj)
	if overflow == 0 && !(value == -1 && vm.PyErr_Occurred(ts) != nil) {
		// orochi: npy_intp is 64 bits, so every long long is an intp.
		return PyArray_DescrFromType(ts, NPY_INTP)
	}
	vm.PyErr_Clear(ts)
	return notTranslatedDescr(ts, "discover_descriptor_from_pylong (unsigned and object results)")
}

func float_default_descriptor(ts *vm.ThreadState, cls *PyArray_DTypeMeta) *PyArray_Descr {
	return PyArray_DescrFromType(ts, NPY_DOUBLE)
}

func discover_descriptor_from_pyfloat(ts *vm.ThreadState, cls *PyArray_DTypeMeta, obj vm.Value) *PyArray_Descr {
	return PyArray_DescrFromType(ts, NPY_DOUBLE)
}

func complex_default_descriptor(ts *vm.ThreadState, cls *PyArray_DTypeMeta) *PyArray_Descr {
	return PyArray_DescrFromType(ts, NPY_CDOUBLE)
}

func discover_descriptor_from_pycomplex(ts *vm.ThreadState, cls *PyArray_DTypeMeta, obj vm.Value) *PyArray_Descr {
	return PyArray_DescrFromType(ts, NPY_CDOUBLE)
}

// initialize_and_map_pytypes_to_dtypes maps Python's scalar types to their
// DTypes (the PyType_Ready calls are the vm's; see the header).
func initialize_and_map_pytypes_to_dtypes() int {
	PyArray_PyLongDType.TpBase = &PyArray_IntAbstractDType.TypeObject
	PyArray_PyLongDType.ScalarType = &vm.PyLong_Type
	PyArray_PyFloatDType.TpBase = &PyArray_FloatAbstractDType.TypeObject
	PyArray_PyFloatDType.ScalarType = &vm.PyFloat_Type
	PyArray_PyComplexDType.TpBase = &PyArray_ComplexAbstractDType.TypeObject
	PyArray_PyComplexDType.ScalarType = &vm.PyComplex_Type
	for _, dt := range []*PyArray_DTypeMeta{&PyArray_IntAbstractDType, &PyArray_FloatAbstractDType,
		&PyArray_ComplexAbstractDType, &PyArray_PyLongDType, &PyArray_PyFloatDType, &PyArray_PyComplexDType} {
		vm.SetLayout(&dt.TypeObject, vm.LayoutOf[PyArray_Descr](0))
		vm.RegisterStaticType(&dt.TypeObject)
	}
	if _PyArray_MapPyTypeToDType(&PyArray_PyLongDType, &vm.PyLong_Type, false) < 0 {
		return -1
	}
	if _PyArray_MapPyTypeToDType(&PyArray_PyFloatDType, &vm.PyFloat_Type, false) < 0 {
		return -1
	}
	if _PyArray_MapPyTypeToDType(&PyArray_PyComplexDType, &vm.PyComplex_Type, false) < 0 {
		return -1
	}
	// orochi: unicode and bytes map to the string DTypes, which are not
	// made yet.
	if _PyArray_MapPyTypeToDType(typenum_to_dtypemeta(NPY_BOOL), &vm.PyBool_Type, false) < 0 {
		return -1
	}
	return 0
}

func int_common_dtype(ts *vm.ThreadState, cls, other *PyArray_DTypeMeta) *PyArray_DTypeMeta {
	if NPY_DT_is_legacy(other) && other.TypeNum < NPY_NTYPES_LEGACY {
		if other.TypeNum == NPY_BOOL {
			/* Use the default integer for bools: */
			return _Long_dtype // PyArray_IntpDType
		}
	} else if NPY_DT_is_legacy(other) {
		notTranslated(ts, "int_common_dtype (legacy user DTypes)")
		return nil
	}
	return notImplementedDType
}

func float_common_dtype(ts *vm.ThreadState, cls, other *PyArray_DTypeMeta) *PyArray_DTypeMeta {
	if NPY_DT_is_legacy(other) && other.TypeNum < NPY_NTYPES_LEGACY {
		if other.TypeNum == NPY_BOOL || PyTypeNum_ISINTEGER(other.TypeNum) {
			/* Use the default integer for bools and ints: */
			return _Double_dtype
		}
	} else if other == &PyArray_PyLongDType {
		return cls
	} else if NPY_DT_is_legacy(other) {
		notTranslated(ts, "float_common_dtype (legacy user DTypes)")
		return nil
	}
	return notImplementedDType
}

func complex_common_dtype(ts *vm.ThreadState, cls, other *PyArray_DTypeMeta) *PyArray_DTypeMeta {
	if NPY_DT_is_legacy(other) && other.TypeNum < NPY_NTYPES_LEGACY {
		if other.TypeNum == NPY_BOOL || PyTypeNum_ISINTEGER(other.TypeNum) {
			notTranslated(ts, "complex_common_dtype (PyArray_CDoubleDType)")
			return nil
		}
	} else if NPY_DT_is_legacy(other) {
		notTranslated(ts, "complex_common_dtype (legacy user DTypes)")
		return nil
	} else if other == &PyArray_PyLongDType || other == &PyArray_PyFloatDType {
		return cls
	}
	return notImplementedDType
}

// The abstract DTypes and the DTypes of Python's scalars.
var (
	PyArray_IntAbstractDType     PyArray_DTypeMeta
	PyArray_PyLongDType          PyArray_DTypeMeta
	PyArray_FloatAbstractDType   PyArray_DTypeMeta
	PyArray_PyFloatDType         PyArray_DTypeMeta
	PyArray_ComplexAbstractDType PyArray_DTypeMeta
	PyArray_PyComplexDType       PyArray_DTypeMeta
)

// initAbstractDTypes fills in the abstract DTypes (C's static
// definitions) and registers them.
func initAbstractDTypes() {
	abstract := func(name string) PyArray_DTypeMeta {
		return PyArray_DTypeMeta{
			TypeObject: vm.TypeObject{
				Object:      vm.Object{ObType: &PyArrayDTypeMeta_Type},
				TpName:      name,
				TpBase:      &PyArrayDescr_TypeFull.TypeObject,
				TpBasicsize: descrSize,
				TpFlags:     vm.Py_TPFLAGS_DEFAULT,
			},
			TypeNum: -1,
			Flags:   NPY_DT_ABSTRACT,
		}
	}
	pyDType := func(name string, slots *NPY_DType_Slots) PyArray_DTypeMeta {
		return PyArray_DTypeMeta{
			TypeObject: vm.TypeObject{
				Object:      vm.Object{ObType: &PyArrayDTypeMeta_Type},
				TpName:      name,
				TpBasicsize: descrSize,
				TpFlags:     vm.Py_TPFLAGS_DEFAULT,
			},
			TypeNum: -1,
			DtSlots: slots,
		}
	}
	PyArray_IntAbstractDType = abstract("numpy.dtypes._IntegerAbstractDType")
	PyArray_PyLongDType = pyDType("numpy.dtypes._PyLongDType", &NPY_DType_Slots{
		DiscoverDescrFromPyobject: discover_descriptor_from_pylong,
		DefaultDescr:              int_default_descriptor,
		CommonDtype:               int_common_dtype,
	})
	PyArray_FloatAbstractDType = abstract("numpy.dtypes._FloatAbstractDType")
	PyArray_PyFloatDType = pyDType("numpy.dtypes._PyFloatDType", &NPY_DType_Slots{
		DiscoverDescrFromPyobject: discover_descriptor_from_pyfloat,
		DefaultDescr:              float_default_descriptor,
		CommonDtype:               float_common_dtype,
	})
	PyArray_ComplexAbstractDType = abstract("numpy.dtypes._ComplexAbstractDType")
	PyArray_PyComplexDType = pyDType("numpy.dtypes._PyComplexDType", &NPY_DType_Slots{
		DiscoverDescrFromPyobject: discover_descriptor_from_pycomplex,
		DefaultDescr:              complex_default_descriptor,
		CommonDtype:               complex_common_dtype,
	})
}

// npy_mark_tmp_array_if_pyscalar marks arr, made from the Python int,
// float or complex obj, as such (abstractdtypes.h), and gives its DType,
// when dtype is not nil, as the Python scalar's.
func npy_mark_tmp_array_if_pyscalar(obj vm.Value, arr *PyArrayObject, dtype **PyArray_DTypeMeta) bool {
	if vm.PyLong_CheckExact(obj) && (PyArray_ISINTEGER(arr) || PyArray_DESCR(arr).TypeNum == NPY_OBJECT) {
		arr.Flags |= NPY_ARRAY_WAS_PYTHON_INT
		if dtype != nil {
			*dtype = &PyArray_PyLongDType
		}
		return true
	} else if vm.PyFloat_CheckExact(obj) && !PyArray_IsScalar(obj, &PyDoubleArrType_Type) &&
		PyArray_DESCR(arr).TypeNum == NPY_DOUBLE {
		arr.Flags |= NPY_ARRAY_WAS_PYTHON_FLOAT
		if dtype != nil {
			*dtype = &PyArray_PyFloatDType
		}
		return true
	} else if vm.PyComplex_CheckExact(obj) && PyArray_DESCR(arr).TypeNum == NPY_CDOUBLE {
		arr.Flags |= NPY_ARRAY_WAS_PYTHON_COMPLEX
		if dtype != nil {
			*dtype = &PyArray_PyComplexDType
		}
		return true
	}
	return false
}
