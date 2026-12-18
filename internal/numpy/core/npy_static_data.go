// Translates numpy/_core/src/multiarray/npy_static_data.c of NumPy 2.5.5:
// the interned strings (npy_interned_str), the cached Python objects
// (npy_static_pydata) and the global state of multiarraymodule.h
// (npy_global_state_struct).
//
// orochi: how this differs from NumPy: C keeps these in process globals,
// set once at module import. Each orochi interpreter imports the module and
// gets its own objects, so they live in a per-interpreter struct reached
// through npy_state(ts) (vm.InterpSlot). Only the C-level caches that hold
// no Python objects (npy_static_cdata) could stay global; those the slice
// needs are below.

package core

import (
	"github.com/i2y/orochi/internal/vm"
)

// npy_interned_str_struct holds the interned strings.
type npy_interned_str_struct struct {
	current_allocator, array, array_function, array_struct, array_priority, array_interface vm.Value
	array_wrap, array_finalize, array_ufunc, numpy_dtype, implementation, axis1, axis2      vm.Value
	item, like, numpy, where, convert, preserve, convert_if_no_array, cpu, dtype            vm.Value
	array_err_msg_substr, out                                                               vm.Value
	errmode_strings                                                                         [6]vm.Value
	__dlpack__, pyvals_name, legacy, __doc__, __signature__, copy, dl_device, max_version   vm.Value
	array_dealloc, real, imag, sort, argsort, _set_dtype                                    vm.Value
}

// npy_static_pydata_struct holds the cached Python objects.
type npy_static_pydata_struct struct {
	math_floor_func, math_ceil_func, math_trunc_func, math_gcd_func         vm.Value
	AxisError, ComplexWarning, DTypePromotionError, TooHardError            vm.Value
	VisibleDeprecationWarning, _CopyMode, _NoValue, _ArrayMemoryError       vm.Value
	_UFuncBinaryResolutionError, _UFuncInputCastingError, _UFuncNoLoopError vm.Value
	_UFuncOutputCastingError, format_options, os_fspath, os_PathLike        vm.Value
	default_truediv_type_tup, kwnames_is_copy, one_obj, zero_obj            vm.Value
	dl_call_kwnames, dl_cpu_device_tuple, dl_max_version                    vm.Value
	dlpack_dtype_registry, dlpack_export_registry                           vm.Value
	npy_extobj_contextvar, default_extobj_capsule, zero_pyint_like_arr      vm.Value
	cpu_dispatch_registry                                                   vm.Value
	axes_1d_obj_kwargs, axes_2d_obj_kwargs, ndarray_array_ufunc             vm.Value
	ndarray_array_finalize                                                  vm.Value
	numpy_matrix                                                            vm.Value // npy_runtime_imports
}

// npy_interp_state is the per-interpreter state of the module.
type npy_interp_state struct {
	Str    npy_interned_str_struct
	Pydata npy_static_pydata_struct

	// n_ops are the ufuncs of ndarray's operators (number.c's n_ops).
	n_ops NumericOps

	// optimize is sys.flags.optimize (npy_static_cdata.optimize).
	optimize int

	// typeDict is numpy's sctypeDict once numpy has set it
	// (multiarraymodule.c's typeDict, set by set_typeDict).
	typeDict vm.Value

	// defaultHandler is the default memory handler capsule
	// (PyDataMem_DefaultHandler).
	defaultHandler vm.Value

	// The global state (npy_global_state_struct).
	madvise_hugepage      bool
	warn_if_no_mem_policy bool
	reload_guard_was_hit  bool
}

var npyState = vm.NewInterpSlot[npy_interp_state]()

// npy_state returns the state of the interpreter of ts. The module's exec
// function creates it.
func npy_state(ts *vm.ThreadState) *npy_interp_state {
	return npyState.Get(ts)
}

func intern_strings(ts *vm.ThreadState, s *npy_interned_str_struct) int {
	in := func(p *vm.Value, str string) {
		*p = vm.ValueOf(vm.PyUnicode_InternFromString(ts, str))
	}
	in(&s.current_allocator, "current_allocator")
	in(&s.array, "__array__")
	in(&s.array_function, "__array_function__")
	in(&s.array_struct, "__array_struct__")
	in(&s.array_priority, "__array_priority__")
	in(&s.array_interface, "__array_interface__")
	in(&s.array_ufunc, "__array_ufunc__")
	in(&s.array_wrap, "__array_wrap__")
	in(&s.array_finalize, "__array_finalize__")
	in(&s.numpy_dtype, "__numpy_dtype__")
	in(&s.implementation, "_implementation")
	in(&s.axis1, "axis1")
	in(&s.axis2, "axis2")
	in(&s.item, "item")
	in(&s.like, "like")
	in(&s.numpy, "numpy")
	in(&s.where, "where")
	in(&s.convert, "convert")
	in(&s.preserve, "preserve")
	in(&s.convert_if_no_array, "convert_if_no_array")
	in(&s.cpu, "cpu")
	in(&s.dtype, "dtype")
	in(&s.array_err_msg_substr, "__array__() got an unexpected keyword argument 'copy'")
	in(&s.out, "out")
	in(&s.errmode_strings[0], "ignore")
	in(&s.errmode_strings[1], "warn")
	in(&s.errmode_strings[2], "raise")
	in(&s.errmode_strings[3], "call")
	in(&s.errmode_strings[4], "print")
	in(&s.errmode_strings[5], "log")
	in(&s.__dlpack__, "__dlpack__")
	in(&s.pyvals_name, "UFUNC_PYVALS_NAME")
	in(&s.legacy, "legacy")
	in(&s.__doc__, "__doc__")
	in(&s.__signature__, "__signature__")
	in(&s.copy, "copy")
	in(&s.dl_device, "dl_device")
	in(&s.max_version, "max_version")
	in(&s.array_dealloc, "array_dealloc")
	in(&s.real, "real")
	in(&s.imag, "imag")
	in(&s.sort, "sort")
	in(&s.argsort, "argsort")
	in(&s._set_dtype, "_set_dtype")
	return 0
}

// npy_import imports attr from module.
func npy_import(ts *vm.ThreadState, module, attr string) vm.Value {
	mod := vm.PyImport_ImportModule(ts, module)
	if mod.IsNULL() {
		return vm.NULL
	}
	return vm.PyObject_GetAttrString(ts, mod, attr)
}

// initialize_static_globals initializes the cached objects.
func initialize_static_globals(ts *vm.ThreadState, st *npy_interp_state) int {
	p := &st.Pydata
	imports := []struct {
		mod, name string
		obj       *vm.Value
	}{
		{"math", "floor", &p.math_floor_func},
		{"math", "ceil", &p.math_ceil_func},
		{"math", "trunc", &p.math_trunc_func},
		{"math", "gcd", &p.math_gcd_func},
		{"numpy.exceptions", "AxisError", &p.AxisError},
		{"numpy.exceptions", "ComplexWarning", &p.ComplexWarning},
		{"numpy.exceptions", "DTypePromotionError", &p.DTypePromotionError},
		{"numpy.exceptions", "TooHardError", &p.TooHardError},
		{"numpy.exceptions", "VisibleDeprecationWarning", &p.VisibleDeprecationWarning},
		{"numpy._globals", "_CopyMode", &p._CopyMode},
		{"numpy._globals", "_NoValue", &p._NoValue},
		{"numpy._core._exceptions", "_ArrayMemoryError", &p._ArrayMemoryError},
		{"numpy._core._exceptions", "_UFuncBinaryResolutionError", &p._UFuncBinaryResolutionError},
		{"numpy._core._exceptions", "_UFuncInputCastingError", &p._UFuncInputCastingError},
		{"numpy._core._exceptions", "_UFuncNoLoopError", &p._UFuncNoLoopError},
		{"numpy._core._exceptions", "_UFuncOutputCastingError", &p._UFuncOutputCastingError},
		{"numpy._core.printoptions", "format_options", &p.format_options},
		{"os", "fspath", &p.os_fspath},
		{"os", "PathLike", &p.os_PathLike},
	}
	for _, im := range imports {
		*im.obj = npy_import(ts, im.mod, im.name)
		if im.obj.IsNULL() {
			return -1
		}
	}

	// default_truediv_type_tup
	tmp := descrValue(PyArray_DescrFromType(ts, NPY_DOUBLE))
	p.default_truediv_type_tup = vm.PyTuple_Pack(tmp, tmp, tmp)
	p.kwnames_is_copy = vm.PyTuple_Pack(st.Str.copy)
	p.one_obj = vm.PyLong_FromLong(1)
	p.zero_obj = vm.PyLong_FromLong(0)
	p.dl_call_kwnames = vm.PyTuple_Pack(st.Str.dl_device, st.Str.copy, st.Str.max_version)
	p.dl_cpu_device_tuple = vm.PyTuple_Pack(vm.PyLong_FromLong(1), vm.PyLong_FromLong(0))
	p.dl_max_version = vm.PyTuple_Pack(vm.PyLong_FromLong(1), vm.PyLong_FromLong(0))
	p.dlpack_dtype_registry = vm.PyDict_New()
	p.dlpack_export_registry = vm.PyDict_New()

	flags := vm.PySys_GetObject(ts, "flags") /* borrowed object */
	if flags.IsNULL() {
		vm.PyErr_SetString(ts, vm.PyExc_AttributeError, "cannot get sys.flags")
		return -1
	}
	level := vm.PyObject_GetAttrString(ts, flags, "optimize")
	if level.IsNULL() {
		return -1
	}
	st.optimize = int(vm.PyLong_AsLong(ts, level))
	// orochi: the unpack_bits table and the other C-only caches of
	// npy_static_cdata are made where they are used, once translated.
	return 0
}
