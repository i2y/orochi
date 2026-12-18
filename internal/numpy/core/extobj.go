// Translates numpy/_core/src/umath/extobj.c of NumPy 2.5.5: the error
// state of the ufuncs (np.errstate), held in a context variable, and the
// handling of floating-point errors.
//
// orochi: _check_ufunc_fperr takes the fpstatus.Barrier opened by the
// npy_clear_floatstatus_barrier before the loops (C passes an unrelated
// char* that only orders the calls); it closes the bracket.

package core

import (
	"fmt"
	"os"

	"github.com/i2y/orochi/internal/numpy/fpstatus"
	"github.com/i2y/orochi/internal/vm"
)

const (
	UFUNC_ERR_IGNORE = 0
	UFUNC_ERR_WARN   = 1
	UFUNC_ERR_RAISE  = 2
	UFUNC_ERR_CALL   = 3
	UFUNC_ERR_PRINT  = 4
	UFUNC_ERR_LOG    = 5

	UFUNC_SHIFT_DIVIDEBYZERO = 0
	UFUNC_SHIFT_OVERFLOW     = 3
	UFUNC_SHIFT_UNDERFLOW    = 6
	UFUNC_SHIFT_INVALID      = 9

	/* Integer mask */
	UFUNC_MASK_DIVIDEBYZERO = 0x07
	UFUNC_MASK_OVERFLOW     = 0x07 << UFUNC_SHIFT_OVERFLOW
	UFUNC_MASK_UNDERFLOW    = 0x07 << UFUNC_SHIFT_UNDERFLOW
	UFUNC_MASK_INVALID      = 0x07 << UFUNC_SHIFT_INVALID

	/* Default user error mode (underflows are ignored, others warn) */
	UFUNC_ERR_DEFAULT = (UFUNC_ERR_WARN << UFUNC_SHIFT_DIVIDEBYZERO) +
		(UFUNC_ERR_WARN << UFUNC_SHIFT_OVERFLOW) +
		(UFUNC_ERR_WARN << UFUNC_SHIFT_INVALID)

	UFUNC_FPE_DIVIDEBYZERO = fpstatus.FPE_DIVIDEBYZERO
	UFUNC_FPE_OVERFLOW     = fpstatus.FPE_OVERFLOW
	UFUNC_FPE_UNDERFLOW    = fpstatus.FPE_UNDERFLOW
	UFUNC_FPE_INVALID      = fpstatus.FPE_INVALID
)

// npy_extobj is the error state.
type npy_extobj struct {
	bufsize npy_intp
	errmask int
	pyfunc  vm.Value
}

func make_extobj_capsule(ts *vm.ThreadState, bufsize npy_intp, errmask int, pyfunc vm.Value) vm.Value {
	extobj := &npy_extobj{bufsize: bufsize, errmask: errmask, pyfunc: pyfunc}
	return vm.PyCapsule_New(ts, extobj, vm.Cstr("numpy.ufunc.extobj"), nil)
}

// fetch_curr_extobj_state fetches the current error/extobj state.
func fetch_curr_extobj_state(ts *vm.ThreadState, extobj *npy_extobj) int {
	p := &npy_state(ts).Pydata
	var capsule vm.Value
	if vm.PyContextVar_Get(ts, p.npy_extobj_contextvar, p.default_extobj_capsule, &capsule) < 0 {
		return -1
	}
	obj, _ := vm.PyCapsule_GetPointer(ts, capsule, vm.Cstr("numpy.ufunc.extobj")).(*npy_extobj)
	if obj == nil {
		return -1
	}
	*extobj = *obj
	return 0
}

// init_extobj creates the default error state and its context variable.
func init_extobj(ts *vm.ThreadState) int {
	p := &npy_state(ts).Pydata
	p.default_extobj_capsule = make_extobj_capsule(ts, NPY_BUFSIZE, UFUNC_ERR_DEFAULT, vm.Py_None)
	if p.default_extobj_capsule.IsNULL() {
		return -1
	}
	p.npy_extobj_contextvar = vm.PyContextVar_New(ts, "numpy.ufunc.extobj", p.default_extobj_capsule)
	if p.npy_extobj_contextvar.IsNULL() {
		p.default_extobj_capsule = vm.NULL
		return -1
	}
	return 0
}

// errmodeconverter parses the modes "ignore", "raise", etc.
func errmodeconverter(ts *vm.ThreadState, obj vm.Value, mode *int) bool {
	if vm.Is(obj, vm.Py_None) {
		return true
	}
	if !vm.PyUnicode_Check(obj) {
		vm.PyErr_Format(ts, vm.PyExc_TypeError,
			"invalid error mode %.100R, must be a string or None", obj)
		return false
	}
	i := 0
	for ; i <= UFUNC_ERR_LOG; i++ {
		eq := vm.PyObject_RichCompareBool(ts, obj, npy_state(ts).Str.errmode_strings[i], vm.Py_EQ)
		if eq == -1 {
			return false
		} else if eq != 0 {
			break
		}
	}
	if i > UFUNC_ERR_LOG {
		vm.PyErr_Format(ts, vm.PyExc_ValueError, "invalid error mode %.100R", obj)
		return false
	}
	*mode = i
	return true
}

// extobj_make_extobj is umath._make_extobj: a capsule representing the
// errstate, which Python assigns to `_extobj_contextvar`.
func extobj_make_extobj(ts *vm.ThreadState, mod vm.Value, args []vm.Value, kwnames *vm.TupleObject) vm.Value {
	all_mode, divide_mode, over_mode, under_mode, invalid_mode := -1, -1, -1, -1, -1
	bufsize := npy_intp(-1)
	var pyfunc vm.Value

	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	if nargs > 0 {
		vm.PyErr_Format(ts, vm.PyExc_TypeError,
			"%s() takes %d positional arguments but %d %s given", "_seterrobj", 0, nargs,
			map[bool]string{true: "was", false: "were"}[nargs == 1])
		return vm.NULL
	}
	if kwnames != nil {
		for i, k := range kwnames.ObItem {
			v := args[nargs+i]
			name := vm.PyUnicode_AsUTF8(vm.ObjectOf[vm.StrObject](k))
			ok := true
			switch name {
			case "all":
				ok = errmodeconverter(ts, v, &all_mode)
			case "divide":
				ok = errmodeconverter(ts, v, &divide_mode)
			case "over":
				ok = errmodeconverter(ts, v, &over_mode)
			case "under":
				ok = errmodeconverter(ts, v, &under_mode)
			case "invalid":
				ok = errmodeconverter(ts, v, &invalid_mode)
			case "bufsize":
				n := PyArray_PyIntAsIntp(ts, v)
				if n == -1 && vm.PyErr_Occurred(ts) != nil {
					ok = false
				}
				bufsize = n
			case "call":
				pyfunc = v
			default:
				vm.PyErr_Format(ts, vm.PyExc_TypeError,
					"%s() got an unexpected keyword argument '%S'", "_seterrobj", k)
				return vm.NULL
			}
			if !ok {
				return vm.NULL
			}
		}
	}

	/* Check that the new buffersize is valid (negative ones mean no change) */
	if bufsize >= 0 {
		if bufsize > 10e6 {
			vm.PyErr_Format(ts, vm.PyExc_ValueError, "Buffer size, %d, is too big", int64(bufsize))
			return vm.NULL
		}
		if bufsize < 5 {
			vm.PyErr_Format(ts, vm.PyExc_ValueError, "Buffer size, %d, is too small", int64(bufsize))
			return vm.NULL
		}
		if bufsize%16 != 0 {
			vm.PyErr_Format(ts, vm.PyExc_ValueError, "Buffer size, %d, is not a multiple of 16", int64(bufsize))
			return vm.NULL
		}
	}
	/* Validate func (probably): None, callable, or callable write attribute */
	if !pyfunc.IsNULL() && !vm.Is(pyfunc, vm.Py_None) && !vm.PyCallable_Check(pyfunc) {
		temp := vm.PyObject_GetAttr(ts, pyfunc, vm.PyUnicode_FromString("write"))
		if temp.IsNULL() || !vm.PyCallable_Check(temp) {
			vm.PyErr_SetString(ts, vm.PyExc_TypeError,
				"python object must be callable or have "+
					"a callable write method")
			return vm.NULL
		}
	}

	/* Fetch the current extobj, we will mutate it and then store it: */
	var extobj npy_extobj
	if fetch_curr_extobj_state(ts, &extobj) < 0 {
		return vm.NULL
	}

	if all_mode != -1 {
		/* if all is passed use it for any mode not passed explicitly */
		if divide_mode == -1 {
			divide_mode = all_mode
		}
		if over_mode == -1 {
			over_mode = all_mode
		}
		if under_mode == -1 {
			under_mode = all_mode
		}
		if invalid_mode == -1 {
			invalid_mode = all_mode
		}
	}
	if divide_mode != -1 {
		extobj.errmask &^= UFUNC_MASK_DIVIDEBYZERO
		extobj.errmask |= divide_mode << UFUNC_SHIFT_DIVIDEBYZERO
	}
	if over_mode != -1 {
		extobj.errmask &^= UFUNC_MASK_OVERFLOW
		extobj.errmask |= over_mode << UFUNC_SHIFT_OVERFLOW
	}
	if under_mode != -1 {
		extobj.errmask &^= UFUNC_MASK_UNDERFLOW
		extobj.errmask |= under_mode << UFUNC_SHIFT_UNDERFLOW
	}
	if invalid_mode != -1 {
		extobj.errmask &^= UFUNC_MASK_INVALID
		extobj.errmask |= invalid_mode << UFUNC_SHIFT_INVALID
	}

	if bufsize > 0 {
		extobj.bufsize = bufsize
	}
	if !pyfunc.IsNULL() {
		extobj.pyfunc = pyfunc
	}
	return make_extobj_capsule(ts, extobj.bufsize, extobj.errmask, extobj.pyfunc)
}

// extobj_get_extobj_dict is umath._get_extobj_dict: a dictionary
// representing the current extobj/errobj.
func extobj_get_extobj_dict(ts *vm.ThreadState, mod vm.Value) vm.Value {
	var extobj npy_extobj
	if fetch_curr_extobj_state(ts, &extobj) < 0 {
		return vm.NULL
	}
	result := vm.PyDict_New()
	strs := npy_state(ts).Str.errmode_strings
	/* Set all error modes: */
	mode := (extobj.errmask & UFUNC_MASK_DIVIDEBYZERO) >> UFUNC_SHIFT_DIVIDEBYZERO
	if vm.PyDict_SetItemString(ts, result, "divide", strs[mode]) < 0 {
		return vm.NULL
	}
	mode = (extobj.errmask & UFUNC_MASK_OVERFLOW) >> UFUNC_SHIFT_OVERFLOW
	if vm.PyDict_SetItemString(ts, result, "over", strs[mode]) < 0 {
		return vm.NULL
	}
	mode = (extobj.errmask & UFUNC_MASK_UNDERFLOW) >> UFUNC_SHIFT_UNDERFLOW
	if vm.PyDict_SetItemString(ts, result, "under", strs[mode]) < 0 {
		return vm.NULL
	}
	mode = (extobj.errmask & UFUNC_MASK_INVALID) >> UFUNC_SHIFT_INVALID
	if vm.PyDict_SetItemString(ts, result, "invalid", strs[mode]) < 0 {
		return vm.NULL
	}
	/* Set the callable: */
	if vm.PyDict_SetItemString(ts, result, "call", extobj.pyfunc) < 0 {
		return vm.NULL
	}
	/* And the bufsize: */
	if vm.PyDict_SetItemString(ts, result, "bufsize", vm.PyLong_FromLong(int64(extobj.bufsize))) < 0 {
		return vm.NULL
	}
	return result
}

// _error_handler determines for one flag whether to ignore, warn, raise
// error, or call Python function.
func _error_handler(ts *vm.ThreadState, name string, method int, pyfunc vm.Value, errtype string, retstatus int) int {
	/* don't need C API for a simple ignore */
	if method == UFUNC_ERR_IGNORE {
		return 0
	}

	/* don't need C API for a simple print */
	if method == UFUNC_ERR_PRINT {
		fmt.Fprintf(os.Stderr, "Warning: %s encountered in %s\n", errtype, name)
		return 0
	}

	switch method {
	case UFUNC_ERR_WARN:
		msg := truncateMsg(fmt.Sprintf("%s encountered in %s", errtype, name))
		if vm.PyErr_WarnEx(ts, vm.PyExc_RuntimeWarning, msg, 1) < 0 {
			return -1
		}
	case UFUNC_ERR_RAISE:
		vm.PyErr_Format(ts, vm.PyExc_FloatingPointError, "%s encountered in %s",
			errtype, name)
		return -1
	case UFUNC_ERR_CALL:
		if vm.Is(pyfunc, vm.Py_None) {
			vm.PyErr_Format(ts, vm.PyExc_NameError,
				"python callback specified for %s (in "+
					" %s) but no function found.",
				errtype, name)
			return -1
		}
		ret := vm.PyObject_CallFunctionObjArgs(ts, pyfunc, vm.PyUnicode_FromString(errtype),
			vm.PyLong_FromLong(int64(retstatus)))
		if ret.IsNULL() {
			return -1
		}
	case UFUNC_ERR_LOG:
		if vm.Is(pyfunc, vm.Py_None) {
			vm.PyErr_Format(ts, vm.PyExc_NameError,
				"log specified for %s (in %s) but no "+
					"object with write method found.",
				errtype, name)
			return -1
		}
		msg := truncateMsg(fmt.Sprintf("Warning: %s encountered in %s\n", errtype, name))
		write := vm.PyObject_GetAttr(ts, pyfunc, vm.PyUnicode_FromString("write"))
		if write.IsNULL() {
			return -1
		}
		ret := vm.PyObject_CallOneArg(ts, write, vm.PyUnicode_FromString(msg))
		if ret.IsNULL() {
			return -1
		}
	}
	return 0
}

// truncateMsg is the effect of C's char msg[100] with PyOS_snprintf.
func truncateMsg(s string) string {
	if len(s) > 99 {
		return s[:99]
	}
	return s
}

// PyUFunc_handlefperr handles the floating-point errors retstatus
// according to errmask.
func PyUFunc_handlefperr(ts *vm.ThreadState, name string, errmask int, pyfunc vm.Value, retstatus int) int {
	if errmask != 0 && retstatus != 0 {
		handleit := func(fpe, mask, shift int, str string) bool {
			if retstatus&fpe != 0 {
				handle := errmask & mask
				if handle != 0 && _error_handler(ts, name, handle>>shift, pyfunc, str, retstatus) < 0 {
					return false
				}
			}
			return true
		}
		if !handleit(UFUNC_FPE_DIVIDEBYZERO, UFUNC_MASK_DIVIDEBYZERO, UFUNC_SHIFT_DIVIDEBYZERO, "divide by zero") ||
			!handleit(UFUNC_FPE_OVERFLOW, UFUNC_MASK_OVERFLOW, UFUNC_SHIFT_OVERFLOW, "overflow") ||
			!handleit(UFUNC_FPE_UNDERFLOW, UFUNC_MASK_UNDERFLOW, UFUNC_SHIFT_UNDERFLOW, "underflow") ||
			!handleit(UFUNC_FPE_INVALID, UFUNC_MASK_INVALID, UFUNC_SHIFT_INVALID, "invalid value") {
			return -1
		}
	}
	return 0
}

// _extract_pyvals extracts the buffer size, the error mask and the
// callback of the current error state.
func _extract_pyvals(ts *vm.ThreadState, bufsize *int, errmask *int, pyfunc *vm.Value) int {
	var extobj npy_extobj
	if fetch_curr_extobj_state(ts, &extobj) < 0 {
		return -1
	}
	if bufsize != nil {
		*bufsize = int(extobj.bufsize)
	}
	if errmask != nil {
		*errmask = extobj.errmask
	}
	if pyfunc != nil {
		*pyfunc = extobj.pyfunc
	}
	return 0
}

// PyUFunc_GiveFloatingpointErrors signals a floating point error
// respecting the error signaling setting in the NumPy errstate.
func PyUFunc_GiveFloatingpointErrors(ts *vm.ThreadState, name string, fpe_errors int) int {
	var bufsize, errmask int
	var pyfunc vm.Value
	if _extract_pyvals(ts, &bufsize, &errmask, &pyfunc) < 0 {
		return -1
	}
	if PyUFunc_handlefperr(ts, name, errmask, pyfunc, fpe_errors) != 0 {
		return -1
	}
	return 0
}

// _check_ufunc_fperr checks the floating point status (see the header
// for barrier).
func _check_ufunc_fperr(ts *vm.ThreadState, errmask int, ufunc_name string, barrier *fpstatus.Barrier) int {
	if errmask == 0 {
		barrier.Release()
		return 0
	}
	fperr := fpstatus.GetFloatstatusBarrier(barrier)
	if fperr == 0 {
		return 0
	}

	/* Get error state parameters */
	var pyfunc vm.Value
	if _extract_pyvals(ts, nil, nil, &pyfunc) < 0 {
		return -1
	}

	return PyUFunc_handlefperr(ts, ufunc_name, errmask, pyfunc, fperr)
}

// _get_bufsize_errmask gets the buffer size and the error mask.
func _get_bufsize_errmask(ts *vm.ThreadState, buffersize *int, errormask *int) int {
	return _extract_pyvals(ts, buffersize, errormask, nil)
}
