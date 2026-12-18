// Small helpers of NumPy 2.5.5's headers (common.h, npy_pycompat.h,
// dtypemeta.h) and of multiarraymodule.c and dtypemeta.c that the slice
// needs: exception chaining, PyArray_GetDefaultDescr, PyArray_EquivTypes and
// the common DType of the builtin legacy DTypes.

package core

import (
	"math"
	"unsafe"

	"github.com/i2y/orochi/internal/vm"
)

// npy_PyErr_ChainExceptionsCause sets exc as the cause (and context) of
// the current exception, or raises exc if none is set (npy_pycompat.h's
// _PyErr_ChainExceptions with the cause set).
func npy_PyErr_ChainExceptionsCause(ts *vm.ThreadState, exc vm.Value) {
	if exc.IsNULL() {
		return
	}
	if vm.PyErr_Occurred(ts) != nil {
		exc2 := vm.PyErr_GetRaisedException(ts)
		vm.PyException_SetCause(exc2, exc)
		vm.PyException_SetContext(exc2, exc)
		vm.PyErr_SetRaisedException(ts, exc2)
	} else {
		vm.PyErr_SetRaisedException(ts, exc)
	}
}

func ptrOf(p *uint64) unsafe.Pointer { return unsafe.Pointer(p) }

func float64frombits(u uint64) float64 { return math.Float64frombits(u) }

// PyArray_GetDefaultDescr returns the default descriptor of DType
// (dtypemeta.h).
func PyArray_GetDefaultDescr(ts *vm.ThreadState, DType *PyArray_DTypeMeta) *PyArray_Descr {
	if DType.Singleton != nil {
		return DType.Singleton
	}
	return NPY_DT_SLOTS(DType).DefaultDescr(ts, DType)
}

// PyArray_EquivTypes reports whether type1 and type2 are equivalent: the
// cast between them needs no casting (multiarraymodule.c).
func PyArray_EquivTypes(ts *vm.ThreadState, type1, type2 *PyArray_Descr) int {
	if type1 == type2 {
		return 1
	}
	/*
	 * Do not use PyArray_CanCastTypeTo because it supports legacy flexible
	 * dtypes as input.
	 */
	// orochi: PyArray_GetCastInfo is not translated yet. For the builtin
	// legacy DTypes translated so far its answer is known: the cast
	// between two DTypes is never "no casting", and a nonparametric cast
	// to the same DType (legacy_same_dtype_resolve_descriptors) is "no
	// casting" when both byte orders are native or equal, and
	// "equivalent" otherwise.
	d1, d2 := NPY_DTYPE(type1), NPY_DTYPE(type2)
	if !translatedLegacyDType(d1) || !translatedLegacyDType(d2) {
		return notTranslated(ts, "PyArray_GetCastInfo")
	}
	if d1 != d2 {
		return 0
	}
	if PyArray_ISNBO(type1.Byteorder) == PyArray_ISNBO(type2.Byteorder) {
		return 1
	}
	return 0
}

// translatedLegacyDType reports whether DType is one of the builtin legacy
// DTypes that the translation has reached.
func translatedLegacyDType(DType *PyArray_DTypeMeta) bool {
	return DType == _Bool_dtype || DType == _Long_dtype || DType == _Double_dtype
}

// default_builtin_common_dtype is the common_dtype of the builtin legacy
// DTypes (dtypemeta.c).
func default_builtin_common_dtype(ts *vm.ThreadState, cls, other *PyArray_DTypeMeta) *PyArray_DTypeMeta {
	if !NPY_DT_is_legacy(other) {
		/*
		 * Deal with the non-legacy types we understand: python scalars.
		 * These may have lower priority than the concrete inexact types,
		 * but can change the type of the result (complex, float, int).
		 * If our own DType is not numerical or has lower priority (e.g.
		 * integer but abstract one is float), signal not implemented.
		 */
		if other == &PyArray_PyComplexDType {
			if PyTypeNum_ISCOMPLEX(cls.TypeNum) {
				return cls
			} else if cls.TypeNum == NPY_HALF || cls.TypeNum == NPY_FLOAT {
				return PyArray_DTypeFromTypeNum(ts, NPY_CFLOAT)
			} else if cls.TypeNum == NPY_DOUBLE {
				return PyArray_DTypeFromTypeNum(ts, NPY_CDOUBLE)
			} else if cls.TypeNum == NPY_LONGDOUBLE {
				return PyArray_DTypeFromTypeNum(ts, NPY_CLONGDOUBLE)
			}
		} else if other == &PyArray_PyFloatDType {
			if PyTypeNum_ISCOMPLEX(cls.TypeNum) || PyTypeNum_ISFLOAT(cls.TypeNum) {
				return cls
			}
		} else if other == &PyArray_PyLongDType {
			if PyTypeNum_ISCOMPLEX(cls.TypeNum) || PyTypeNum_ISFLOAT(cls.TypeNum) ||
				PyTypeNum_ISINTEGER(cls.TypeNum) || cls.TypeNum == NPY_TIMEDELTA {
				return cls
			}
		}
		return notImplementedDType
	}
	if other.TypeNum > cls.TypeNum {
		/*
		 * Let the more generic (larger type number) DType handle this
		 * (note that half is after all others, which works out here.)
		 */
		return notImplementedDType
	}
	common_num := _npy_type_promotion(cls.TypeNum, other.TypeNum)
	if common_num == -2 {
		notTranslated(ts, "_npy_type_promotion_table")
		return nil
	}
	if common_num < 0 {
		return notImplementedDType
	}
	return PyArray_DTypeFromTypeNum(ts, common_num)
}

// _npy_type_promotion is _npy_type_promotion_table[i][j] (scalartypes.c.src's
// initialize_casting_tables), or -2 where the translation has not reached
// the types.
//
// orochi: the table is built in C from _npy_can_cast_safely_table, which is
// not translated yet; the entries among bool, long and double are those
// that it gives (checked against the oracle in the tests).
func _npy_type_promotion(i, j int) int {
	known := func(t int) bool { return t == NPY_BOOL || t == NPY_LONG || t == NPY_DOUBLE }
	if !known(i) || !known(j) {
		return -2
	}
	if i > j {
		return i
	}
	return j
}

// tupItem and tupSize are PyTuple_GET_ITEM and PyTuple_GET_SIZE on a
// tuple held as a Value.
func tupItem(t vm.Value, i int) vm.Value { return vm.ObjectOf[vm.TupleObject](t).ObItem[i] }
func tupSize(t vm.Value) int             { return len(vm.ObjectOf[vm.TupleObject](t).ObItem) }
