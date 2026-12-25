// Translates numpy/_core/src/umath/umathmodule.c of NumPy 2.5.5
// (initumath), npy_cpu_dispatch.c's tracer, and the parts of
// _multiarray_umath_exec (multiarraymodule.c) that set up the ufuncs.
//
// orochi:
//   - The tables and InitOperators are generated into umath_generated.go
//     (see the go:generate line below).
//   - The placeholders of the generated tables (notTranslatedLoop and the
//     others) stand for loops, type resolvers and data that are not
//     translated yet; they raise when called.
//   - init_string_ufuncs, init_real_imag_ufuncs, init_stringdtype_ufuncs,
//     init_special_int_comparisons and set_matmul_flags are not translated
//     yet: the ufuncs of strings, real/imag, StringDType, and the loops
//     that compare Python ints with other integer types are missing.
//   - The casts are registered once per process, in the first
//     interpreter that initializes the module: the DTypes and their
//     castingimpls are shared, as the builtin descriptors are.

// NOSIMD names the python of NumPy 2.5.5 built without SIMD (the nosimd
// oracle).
//go:generate env -i PATH=/usr/bin:/bin HOME=$HOME $NOSIMD -I ../tools/gen_umath.py

package core

import (
	"math"
	"sync"

	"github.com/i2y/orochi/internal/vm"
)

// notTranslatedLoop is a legacy inner loop that is not translated yet.
func notTranslatedLoop(name string) PyUFuncGenericFunction {
	return func(ts *vm.ThreadState, args []dataptr, dimensions, strides []npy_intp, innerloopdata any) {
		notTranslated(ts, name)
	}
}

// notTranslatedTypeResolver is a type resolver that is not translated yet.
func notTranslatedTypeResolver(name string) PyUFunc_TypeResolutionFunc {
	return func(ts *vm.ThreadState, ufunc *PyUFuncObject, casting NPY_CASTING,
		operands []*PyArrayObject, type_tup vm.Value, out_dtypes []*PyArray_Descr) int {
		return notTranslated(ts, name)
	}
}

// notTranslatedFuncData is the data of a loop whose function is not
// translated yet.
type notTranslatedFuncData struct{ name string }

func notTranslatedData(name string) any { return notTranslatedFuncData{name} }

// notTranslatedStridedLoop is a strided loop that is not translated yet.
func notTranslatedStridedLoop(name string) PyArrayMethod_StridedLoop {
	return func(ts *vm.ThreadState, context *PyArrayMethod_Context,
		data []dataptr, dimensions, strides []npy_intp, auxdata NpyAuxData) int {
		return notTranslated(ts, name)
	}
}

// npy_cpu_dispatch_tracer_init makes the module's __cpu_targets_info__.
func npy_cpu_dispatch_tracer_init(ts *vm.ThreadState, mod vm.Value) int {
	p := &npy_state(ts).Pydata
	if !p.cpu_dispatch_registry.IsNULL() {
		vm.PyErr_Format(ts, vm.PyExc_RuntimeError, "CPU dispatcher tracer already initialized")
		return -1
	}
	mod_dict := vm.PyModule_GetDict(ts, mod)
	if mod_dict.IsNULL() {
		return -1
	}
	reg_dict := vm.PyDict_New()
	if vm.PyDict_SetItemString(ts, mod_dict, "__cpu_targets_info__", reg_dict) != 0 {
		return -1
	}
	p.cpu_dispatch_registry = reg_dict
	return 0
}

// npy_cpu_dispatch_trace records the dispatched target of fname for
// signature.
func npy_cpu_dispatch_trace(ts *vm.ThreadState, fname, signature string, dispatch_info []string) {
	registry := npy_state(ts).Pydata.cpu_dispatch_registry
	var func_dict vm.Value
	if vm.PyDict_GetItemStringRef(ts, registry, fname, &func_dict) <= 0 {
		func_dict = vm.PyDict_New()
		if vm.PyDict_SetItemString(ts, registry, fname, func_dict) != 0 {
			return
		}
	}
	// target info for each signature
	sig_dict := vm.PyDict_New()
	if vm.PyDict_SetItemString(ts, func_dict, signature, sig_dict) != 0 {
		return
	}
	// current dispatched target
	if vm.PyDict_SetItemString(ts, sig_dict, "current", vm.PyUnicode_FromString(dispatch_info[0])) != 0 {
		return
	}
	// available targets
	vm.PyDict_SetItemString(ts, sig_dict, "available", vm.PyUnicode_FromString(dispatch_info[1]))
}

// The mathematical constants of npy_math.h.
const (
	NPY_PI    = 3.141592653589793238462643383279502884
	NPY_E     = 2.718281828459045235360287471352662498
	NPY_EULER = 0.577215664901532860606512090082402431
)

const (
	UFUNC_PYVALS_NAME            = "UFUNC_PYVALS"
	UFUNC_FLOATING_POINT_SUPPORT = 1
)

// initumath adds the ufuncs and the constants to the module m.
func initumath(ts *vm.ThreadState, m vm.Value) int {
	/* Add some symbolic constants to the module */
	d := vm.PyModule_GetDict(ts, m)

	if InitOperators(ts, d) < 0 {
		return -1
	}

	vm.PyDict_SetItemString(ts, d, "pi", vm.PyFloat_FromDouble(NPY_PI))
	vm.PyDict_SetItemString(ts, d, "e", vm.PyFloat_FromDouble(NPY_E))
	vm.PyDict_SetItemString(ts, d, "euler_gamma", vm.PyFloat_FromDouble(NPY_EULER))

	vm.PyModule_AddIntConstant(ts, m, "FPE_DIVIDEBYZERO", UFUNC_FPE_DIVIDEBYZERO)
	vm.PyModule_AddIntConstant(ts, m, "FPE_OVERFLOW", UFUNC_FPE_OVERFLOW)
	vm.PyModule_AddIntConstant(ts, m, "FPE_UNDERFLOW", UFUNC_FPE_UNDERFLOW)
	vm.PyModule_AddIntConstant(ts, m, "FPE_INVALID", UFUNC_FPE_INVALID)
	vm.PyModule_AddIntConstant(ts, m, "FLOATING_POINT_SUPPORT", UFUNC_FLOATING_POINT_SUPPORT)
	vm.PyModule_AddStringConstant(ts, m, "UFUNC_PYVALS_NAME", UFUNC_PYVALS_NAME)
	vm.PyModule_AddIntConstant(ts, m, "UFUNC_BUFSIZE_DEFAULT", NPY_BUFSIZE)

	vm.PyModule_AddObjectRef(ts, m, "_extobj_contextvar", npy_state(ts).Pydata.npy_extobj_contextvar)

	vm.PyModule_AddObjectRef(ts, m, "PINF", vm.PyFloat_FromDouble(math.Inf(1)))
	vm.PyModule_AddObjectRef(ts, m, "NINF", vm.PyFloat_FromDouble(math.Inf(-1)))
	vm.PyModule_AddObjectRef(ts, m, "PZERO", vm.PyFloat_FromDouble(0))
	vm.PyModule_AddObjectRef(ts, m, "NZERO", vm.PyFloat_FromDouble(math.Copysign(0, -1)))
	vm.PyModule_AddObjectRef(ts, m, "NAN", vm.PyFloat_FromDouble(math.NaN()))

	var s, s2 vm.Value
	vm.PyDict_GetItemStringRef(ts, d, "divide", &s)
	vm.PyDict_SetItemString(ts, d, "true_divide", s)

	vm.PyDict_GetItemStringRef(ts, d, "conjugate", &s)
	vm.PyDict_GetItemStringRef(ts, d, "remainder", &s2)

	/* Setup the array object's numerical structures with appropriate
	   ufuncs in d*/
	if _PyArray_SetNumericOps(ts, d) < 0 {
		return -1
	}

	vm.PyDict_SetItemString(ts, d, "conj", s)
	vm.PyDict_SetItemString(ts, d, "mod", s2)

	/*
	 * Set up promoters for logical functions
	 * TODO: This should probably be done at a better place, or even in the
	 *       code generator directly.
	 */
	for _, name := range []string{"logical_and", "logical_or", "logical_xor"} {
		var u vm.Value
		res := vm.PyDict_GetItemStringRef(ts, d, name, &u)
		if res <= 0 {
			return -1
		}
		if install_logical_ufunc_promoter(ts, u) < 0 {
			return -1
		}
	}
	return 0
}

var castsOnce sync.Once
var castsErr int

// initUmathTypes readies the types of the ufunc machinery (process-wide).
func initUmathTypes() {
	initUFuncType()
	initArrayMethodTypes()
}

// _multiarray_umath_exec_umath is the part of _multiarray_umath_exec that
// sets up the error state, the casts and the ufuncs.
func _multiarray_umath_exec_umath(ts *vm.ThreadState, m vm.Value) int {
	if npy_cpu_dispatch_tracer_init(ts, m) < 0 {
		return -1
	}
	if init_extobj(ts) < 0 {
		return -1
	}
	castsOnce.Do(func() {
		castsErr = -1 // until it returns, for a panic
		castsErr = PyArray_InitializeNumericCasts(ts)
	})
	if castsErr < 0 {
		if vm.PyErr_Occurred(ts) == nil {
			vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, "orochi: the casts of numpy failed to initialize")
		}
		return -1
	}
	if initumath(ts, m) != 0 {
		return -1
	}

	// initialize static reference to a zero-like array
	zero := PyArray_Zeros_int(ts, 0, nil, PyArray_DescrFromType(ts, NPY_LONG), nil, 0)
	if zero.IsNULL() {
		return -1
	}
	asArray(zero).Flags |= NPY_ARRAY_WAS_PYTHON_INT | NPY_ARRAY_WAS_INT_AND_REPLACED
	npy_state(ts).Pydata.zero_pyint_like_arr = zero
	return 0
}
