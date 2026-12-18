// Translates the macros and inline functions of numpy/_core/include/numpy/
// ndarrayobject.h and ndarraytypes.h, and of numpy/_core/src/common/
// npy_config.h and array_assign.h that the core uses, of NumPy 2.5.5: array
// accessors, type-number predicates and descriptor flags; and orochi's
// "not translated yet" errors.

package core

import (
	"github.com/i2y/orochi/internal/vm"
)

// notTranslated raises NotImplementedError for the C function name, which
// the translation does not reach yet, and returns -1.
func notTranslated(ts *vm.ThreadState, name string) int {
	vm.PyErr_SetString(ts, vm.PyExc_NotImplementedError, "orochi: not translated yet: "+name)
	return -1
}

// notTranslatedValue is notTranslated returning NULL.
func notTranslatedValue(ts *vm.ThreadState, name string) vm.Value {
	notTranslated(ts, name)
	return vm.NULL
}

// notTranslatedDescr is notTranslated returning nil.
func notTranslatedDescr(ts *vm.ThreadState, name string) *PyArray_Descr {
	notTranslated(ts, name)
	return nil
}

func PyArray_NDIM(arr *PyArrayObject) int                 { return arr.Nd }
func PyArray_DATA(arr *PyArrayObject) dataptr             { return arr.Data }
func PyArray_BYTES(arr *PyArrayObject) dataptr            { return arr.Data }
func PyArray_DIMS(arr *PyArrayObject) []npy_intp          { return arr.Dimensions }
func PyArray_SHAPE(arr *PyArrayObject) []npy_intp         { return arr.Dimensions }
func PyArray_STRIDES(arr *PyArrayObject) []npy_intp       { return arr.Strides }
func PyArray_DIM(arr *PyArrayObject, n int) npy_intp      { return arr.Dimensions[n] }
func PyArray_STRIDE(arr *PyArrayObject, n int) npy_intp   { return arr.Strides[n] }
func PyArray_BASE(arr *PyArrayObject) vm.Value            { return arr.Base }
func PyArray_DESCR(arr *PyArrayObject) *PyArray_Descr     { return arr.Descr }
func PyArray_DTYPE(arr *PyArrayObject) *PyArray_Descr     { return arr.Descr }
func PyArray_FLAGS(arr *PyArrayObject) int                { return arr.Flags }
func PyArray_ITEMSIZE(arr *PyArrayObject) npy_intp        { return arr.Descr.Elsize }
func PyArray_TYPE(arr *PyArrayObject) int                 { return arr.Descr.TypeNum }
func PyArray_CHKFLAGS(arr *PyArrayObject, flags int) bool { return arr.Flags&flags == flags }
func PyArray_ENABLEFLAGS(arr *PyArrayObject, flags int)   { arr.Flags |= flags }
func PyArray_CLEARFLAGS(arr *PyArrayObject, flags int)    { arr.Flags &^= flags }

func PyArray_ISCONTIGUOUS(arr *PyArrayObject) bool {
	return PyArray_CHKFLAGS(arr, NPY_ARRAY_C_CONTIGUOUS)
}
func PyArray_IS_C_CONTIGUOUS(arr *PyArrayObject) bool {
	return PyArray_CHKFLAGS(arr, NPY_ARRAY_C_CONTIGUOUS)
}
func PyArray_IS_F_CONTIGUOUS(arr *PyArrayObject) bool {
	return PyArray_CHKFLAGS(arr, NPY_ARRAY_F_CONTIGUOUS)
}
func PyArray_ISWRITEABLE(arr *PyArrayObject) bool { return PyArray_CHKFLAGS(arr, NPY_ARRAY_WRITEABLE) }
func PyArray_ISALIGNED(arr *PyArrayObject) bool   { return PyArray_CHKFLAGS(arr, NPY_ARRAY_ALIGNED) }
func PyArray_ISONESEGMENT(arr *PyArrayObject) bool {
	return arr.Nd == 0 || PyArray_CHKFLAGS(arr, NPY_ARRAY_C_CONTIGUOUS) || PyArray_CHKFLAGS(arr, NPY_ARRAY_F_CONTIGUOUS)
}
func PyArray_ISFORTRAN(arr *PyArrayObject) bool {
	return PyArray_CHKFLAGS(arr, NPY_ARRAY_F_CONTIGUOUS) && !PyArray_CHKFLAGS(arr, NPY_ARRAY_C_CONTIGUOUS)
}

// PyArray_MultiplyList returns the product of the dims.
func PyArray_MultiplyList(l1 []npy_intp, n int) npy_intp {
	s := npy_intp(1)
	for i := 0; i < n; i++ {
		s *= l1[i]
	}
	return s
}

// PyArray_SIZE is the number of elements of arr.
func PyArray_SIZE(arr *PyArrayObject) npy_intp { return PyArray_MultiplyList(arr.Dimensions, arr.Nd) }

// PyArray_NBYTES is the number of bytes of the elements of arr.
func PyArray_NBYTES(arr *PyArrayObject) npy_intp { return PyArray_ITEMSIZE(arr) * PyArray_SIZE(arr) }

// PyArray_Check reports whether op is an array.
func PyArray_Check(op vm.Value) bool { return vm.PyObject_TypeCheck(op, &PyArray_Type) }

// PyArray_CheckExact reports whether op is an exact ndarray.
func PyArray_CheckExact(op vm.Value) bool { return vm.Py_IS_TYPE(op, &PyArray_Type) }

// asArray returns the array op refers to.
func asArray(op vm.Value) *PyArrayObject { return vm.ObjectOf[PyArrayObject](op) }

// arrayValue returns the Value of arr.
func arrayValue(arr *PyArrayObject) vm.Value { return vm.ValueOf(arr) }

// descrValue returns the Value of descr.
func descrValue(descr *PyArray_Descr) vm.Value { return vm.ValueOf(descr) }

// asDescr returns the descriptor op refers to.
func asDescr(op vm.Value) *PyArray_Descr { return vm.ObjectOf[PyArray_Descr](op) }

// PyArray_IsScalar reports whether obj is an instance of the scalar type t.
func PyArray_IsScalar(obj vm.Value, t *vm.TypeObject) bool { return vm.PyObject_TypeCheck(obj, t) }

// PyArray_CheckAnyScalarExact reports whether obj is a NumPy scalar of an
// exact scalar type.
func PyArray_CheckAnyScalarExact(obj vm.Value) bool { return is_anyscalar_exact(obj) }

// PyArray_IsPythonNumber reports whether obj is a Python float, complex,
// int or bool.
func PyArray_IsPythonNumber(obj vm.Value) bool {
	return vm.PyFloat_Check(obj) || vm.PyComplex_Check(obj) || vm.PyLong_Check(obj) || vm.PyBool_Check(obj)
}

// PyArray_IsPythonScalar reports whether obj is a Python number, bytes or
// str.
func PyArray_IsPythonScalar(obj vm.Value) bool {
	return PyArray_IsPythonNumber(obj) || vm.PyBytes_Check(obj) || vm.PyUnicode_Check(obj)
}

// PyArray_IsAnyScalar reports whether obj is a NumPy or Python scalar.
func PyArray_IsAnyScalar(obj vm.Value) bool {
	return PyArray_IsScalar(obj, &PyGenericArrType_Type) || PyArray_IsPythonScalar(obj)
}

// PyArray_IsZeroDim reports whether op is a 0-d array.
func PyArray_IsZeroDim(op vm.Value) bool { return PyArray_Check(op) && asArray(op).Nd == 0 }

func PyTypeNum_ISBOOL(t int) bool { return t == NPY_BOOL }
func PyTypeNum_ISUNSIGNED(t int) bool {
	return t == NPY_UBYTE || t == NPY_USHORT || t == NPY_UINT || t == NPY_ULONG || t == NPY_ULONGLONG
}
func PyTypeNum_ISSIGNED(t int) bool {
	return t == NPY_BYTE || t == NPY_SHORT || t == NPY_INT || t == NPY_LONG || t == NPY_LONGLONG
}
func PyTypeNum_ISINTEGER(t int) bool { return t >= NPY_BYTE && t <= NPY_ULONGLONG }
func PyTypeNum_ISFLOAT(t int) bool   { return (t >= NPY_FLOAT && t <= NPY_LONGDOUBLE) || t == NPY_HALF }
func PyTypeNum_ISNUMBER(t int) bool {
	return t <= NPY_CLONGDOUBLE || t == NPY_HALF
}
func PyTypeNum_ISSTRING(t int) bool  { return t == NPY_STRING || t == NPY_UNICODE }
func PyTypeNum_ISCOMPLEX(t int) bool { return t >= NPY_CFLOAT && t <= NPY_CLONGDOUBLE }
func PyTypeNum_ISFLEXIBLE(t int) bool {
	return t >= NPY_STRING && t <= NPY_VOID
}
func PyTypeNum_ISDATETIME(t int) bool { return t >= NPY_DATETIME && t <= NPY_TIMEDELTA }
func PyTypeNum_ISUSERDEF(t int) bool  { return t >= NPY_USERDEF && t < NPY_USERDEF+NPY_NUMUSERTYPES }
func PyTypeNum_ISEXTENDED(t int) bool { return PyTypeNum_ISFLEXIBLE(t) || PyTypeNum_ISUSERDEF(t) }
func PyTypeNum_ISOBJECT(t int) bool   { return t == NPY_OBJECT }

// NPY_NUMUSERTYPES is the number of user types (none here yet).
const NPY_NUMUSERTYPES = 0

func PyArray_ISINTEGER(arr *PyArrayObject) bool { return PyTypeNum_ISINTEGER(arr.Descr.TypeNum) }
func PyArray_ISBOOL(arr *PyArrayObject) bool    { return PyTypeNum_ISBOOL(arr.Descr.TypeNum) }
func PyArray_ISOBJECT(arr *PyArrayObject) bool  { return PyTypeNum_ISOBJECT(arr.Descr.TypeNum) }
func PyArray_ISSTRING(arr *PyArrayObject) bool  { return PyTypeNum_ISSTRING(arr.Descr.TypeNum) }

func PyDataType_FLAGCHK(dtype *PyArray_Descr, flag uint64) bool { return dtype.Flags&flag == flag }
func PyDataType_REFCHK(dtype *PyArray_Descr) bool {
	return PyDataType_FLAGCHK(dtype, NPY_ITEM_REFCOUNT)
}
func PyDataType_ISLEGACY(dtype *PyArray_Descr) bool { return NPY_DT_is_legacy(NPY_DTYPE(dtype)) }
func PyDataType_ISUNSIZED(dtype *PyArray_Descr) bool {
	return dtype.Elsize == 0 && !PyDataType_HASFIELDS(dtype)
}
func PyDataType_ISFLEXIBLE(dtype *PyArray_Descr) bool { return PyTypeNum_ISFLEXIBLE(dtype.TypeNum) }
func PyDataType_ISSTRING(dtype *PyArray_Descr) bool   { return PyTypeNum_ISSTRING(dtype.TypeNum) }
func PyDataType_ISNOTSWAPPED(dtype *PyArray_Descr) bool {
	return PyArray_ISNBO(dtype.Byteorder)
}

// PyDataType_HASFIELDS reports whether descr is structured.
func PyDataType_HASFIELDS(descr *PyArray_Descr) bool {
	return PyDataType_ISLEGACY(descr) && !legacyDescr(descr).Names.IsNULL()
}

// PyDataType_HASSUBARRAY reports whether descr has a subarray.
func PyDataType_HASSUBARRAY(descr *PyArray_Descr) bool {
	return PyDataType_ISLEGACY(descr) && legacyDescr(descr).Subarray != nil
}

// legacyDescr returns descr as the legacy descriptor it is.
func legacyDescr(descr *PyArray_Descr) *_PyArray_LegacyDescr {
	return vm.ObjectOf[_PyArray_LegacyDescr](descrValue(descr))
}

// PyArray_ISNBO reports whether the byte order is native.
func PyArray_ISNBO(arg byte) bool { return arg != NPY_OPPBYTE }

// PyArray_ISNOTSWAPPED reports whether arr's data is in native byte order.
func PyArray_ISNOTSWAPPED(arr *PyArrayObject) bool { return PyArray_ISNBO(arr.Descr.Byteorder) }

// PyDataType_GetArrFuncs returns the legacy functions of descr.
func PyDataType_GetArrFuncs(descr *PyArray_Descr) *PyArray_ArrFuncs {
	return &NPY_DT_SLOTS(NPY_DTYPE(descr)).F
}

// PyArray_GETITEM returns the item at itemptr of arr as a Python object.
func PyArray_GETITEM(ts *vm.ThreadState, arr *PyArrayObject, itemptr dataptr) vm.Value {
	return PyDataType_GetArrFuncs(arr.Descr).Getitem(ts, itemptr, arr)
}

// PyArray_SETITEM sets the item at itemptr of arr to v.
func PyArray_SETITEM(ts *vm.ThreadState, arr *PyArrayObject, itemptr dataptr, v vm.Value) int {
	return NPY_DT_SLOTS(NPY_DTYPE(arr.Descr)).Setitem(ts, arr.Descr, v, itemptr)
}

// error_converting reports whether a conversion that returned x failed.
func error_converting(ts *vm.ThreadState, x int64) bool {
	return x == -1 && vm.PyErr_Occurred(ts) != nil
}

// NPY_MIN_INTP is the smallest npy_intp.
const NPY_MIN_INTP npy_intp = -1 << 63

// NPY_MAX_INTP is the largest npy_intp.
const NPY_MAX_INTP npy_intp = 1<<63 - 1

// PyDataType_SUBARRAY returns the subarray of a legacy descriptor, or nil.
func PyDataType_SUBARRAY(descr *PyArray_Descr) *PyArray_ArrayDescr {
	if !PyDataType_ISLEGACY(descr) {
		return nil
	}
	return legacyDescr(descr).Subarray
}

func PyDataType_ISCOMPLEX(descr *PyArray_Descr) bool { return PyTypeNum_ISCOMPLEX(descr.TypeNum) }
func PyDataType_ISFLOAT(descr *PyArray_Descr) bool   { return PyTypeNum_ISFLOAT(descr.TypeNum) }
func PyDataType_ISINTEGER(descr *PyArray_Descr) bool { return PyTypeNum_ISINTEGER(descr.TypeNum) }
func PyDataType_ISBOOL(descr *PyArray_Descr) bool    { return PyTypeNum_ISBOOL(descr.TypeNum) }
func PyDataType_ISOBJECT(descr *PyArray_Descr) bool  { return PyTypeNum_ISOBJECT(descr.TypeNum) }

func PyArray_ISDATETIME(arr *PyArrayObject) bool { return PyTypeNum_ISDATETIME(arr.Descr.TypeNum) }
func PyArray_ISFLEXIBLE(arr *PyArrayObject) bool { return PyTypeNum_ISFLEXIBLE(arr.Descr.TypeNum) }

// NPY_AUXDATA_FREE frees auxdata, if it is not nil (ndarraytypes.h).
func NPY_AUXDATA_FREE(auxdata NpyAuxData) {
	if f, ok := auxdata.(interface{ Free() }); ok && auxdata != nil {
		f.Free()
	}
}
