// Translates numpy/_core/src/multiarray/flagsobject.c of NumPy 2.5.5: the
// flags object (PyArrayFlags_Type, PyArray_NewFlagsObject) and ndarray's
// `flags` attribute (array_flags_get of getset.c).
//
// orochi: how this differs from NumPy:
//   - The setters (writeable, aligned, writebackifcopy) call the array's
//     setflags method, as C does; ndarray.setflags is not translated yet, so
//     they raise AttributeError until it is.

package core

import (
	"github.com/i2y/orochi/internal/vm"
)

// PyArrayFlagsObject (arrayobject.h).
type PyArrayFlagsObject struct {
	vm.Object
	arr   vm.Value
	flags int
}

var PyArrayFlags_Type vm.TypeObject

func asFlags(v vm.Value) *PyArrayFlagsObject { return vm.ObjectOf[PyArrayFlagsObject](v) }

/*
 * Get New ArrayFlagsObject
 */
func PyArray_NewFlagsObject(ts *vm.ThreadState, obj vm.Value) vm.Value {
	var flags int

	if obj.IsNULL() {
		flags = NPY_ARRAY_C_CONTIGUOUS |
			NPY_ARRAY_OWNDATA |
			NPY_ARRAY_F_CONTIGUOUS |
			NPY_ARRAY_ALIGNED
	} else {
		if !PyArray_Check(obj) {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError,
				"Need a NumPy array to create a flags object")
			return vm.NULL
		}

		flags = PyArray_FLAGS(asArray(obj))
	}
	flagobj := vm.PyType_GenericAlloc(ts, &PyArrayFlags_Type, 0)
	if flagobj.IsNULL() {
		return vm.NULL
	}
	asFlags(flagobj).arr = obj
	asFlags(flagobj).flags = flags
	return flagobj
}

// _define_get(UPPER, lower)
func arrayflags_define_get(UPPER int) func(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	return func(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
		return vm.PyBool_FromLong((asFlags(self).flags & UPPER) == UPPER)
	}
}

const arrayflags_msg = "future versions will not create a writeable " +
	"array from broadcast_array. Set the writable flag explicitly to " +
	"avoid this warning."

// _define_get_warn(UPPER, lower)
func arrayflags_define_get_warn(UPPER int) func(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	return func(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
		if asFlags(self).flags&NPY_ARRAY_WARN_ON_WRITE != 0 {
			if vm.PyErr_WarnEx(ts, vm.PyExc_FutureWarning, arrayflags_msg, 1) < 0 {
				return vm.NULL
			}
		}
		return vm.PyBool_FromLong((asFlags(self).flags & UPPER) == UPPER)
	}
}

var (
	arrayflags_contiguous_get        = arrayflags_define_get(NPY_ARRAY_C_CONTIGUOUS)
	arrayflags_fortran_get           = arrayflags_define_get(NPY_ARRAY_F_CONTIGUOUS)
	arrayflags_writebackifcopy_get   = arrayflags_define_get(NPY_ARRAY_WRITEBACKIFCOPY)
	arrayflags_owndata_get           = arrayflags_define_get(NPY_ARRAY_OWNDATA)
	arrayflags_aligned_get           = arrayflags_define_get(NPY_ARRAY_ALIGNED)
	arrayflags_writeable_no_warn_get = arrayflags_define_get(NPY_ARRAY_WRITEABLE)
	arrayflags_writeable_get         = arrayflags_define_get_warn(NPY_ARRAY_WRITEABLE)
	arrayflags_behaved_get           = arrayflags_define_get_warn(NPY_ARRAY_ALIGNED |
		NPY_ARRAY_WRITEABLE)
	arrayflags_carray_get = arrayflags_define_get_warn(NPY_ARRAY_ALIGNED |
		NPY_ARRAY_WRITEABLE |
		NPY_ARRAY_C_CONTIGUOUS)
)

func arrayflags_forc_get(ts *vm.ThreadState, selfv vm.Value, _ any) vm.Value {
	self := asFlags(selfv)
	return vm.PyBool_FromLong(((self.flags & NPY_ARRAY_F_CONTIGUOUS) == NPY_ARRAY_F_CONTIGUOUS) ||
		((self.flags & NPY_ARRAY_C_CONTIGUOUS) == NPY_ARRAY_C_CONTIGUOUS))
}

func arrayflags_fnc_get(ts *vm.ThreadState, selfv vm.Value, _ any) vm.Value {
	self := asFlags(selfv)
	return vm.PyBool_FromLong(((self.flags & NPY_ARRAY_F_CONTIGUOUS) == NPY_ARRAY_F_CONTIGUOUS) &&
		!((self.flags & NPY_ARRAY_C_CONTIGUOUS) == NPY_ARRAY_C_CONTIGUOUS))
}

func arrayflags_farray_get(ts *vm.ThreadState, selfv vm.Value, _ any) vm.Value {
	self := asFlags(selfv)
	return vm.PyBool_FromLong(((self.flags & (NPY_ARRAY_ALIGNED |
		NPY_ARRAY_WRITEABLE |
		NPY_ARRAY_F_CONTIGUOUS)) != 0) &&
		!((self.flags & NPY_ARRAY_C_CONTIGUOUS) != 0))
}

func arrayflags_num_get(ts *vm.ThreadState, selfv vm.Value, _ any) vm.Value {
	return vm.PyLong_FromLong(int64(asFlags(selfv).flags))
}

// arrayflags_setflags calls self->arr.setflags(write, align, uic), the
// common part of the three setters below.
func arrayflags_setflags(ts *vm.ThreadState, self *PyArrayFlagsObject, obj vm.Value, name string,
	pos int) int {
	if obj.IsNULL() {
		vm.PyErr_SetString(ts, vm.PyExc_AttributeError,
			"Cannot delete flags "+name+" attribute")
		return -1
	}
	if self.arr.IsNULL() {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError,
			"Cannot set flags on array scalars.")
		return -1
	}
	istrue := vm.PyObject_IsTrue(ts, obj)
	if istrue == -1 {
		return -1
	}
	args := []vm.Value{vm.Py_None, vm.Py_None, vm.Py_None}
	args[pos] = vm.PyBool_FromLong(istrue != 0)
	res := vm.PyObject_CallMethodObjArgs(ts, self.arr,
		vm.ValueOf(vm.PyUnicode_InternFromString(ts, "setflags")), args...)
	if res.IsNULL() {
		return -1
	}
	return 0
}

/* relies on setflags order being write, align, uic */
func arrayflags_writebackifcopy_set(ts *vm.ThreadState, self, obj vm.Value, _ any) int {
	return arrayflags_setflags(ts, asFlags(self), obj, "writebackifcopy", 2)
}

func arrayflags_aligned_set(ts *vm.ThreadState, self, obj vm.Value, _ any) int {
	return arrayflags_setflags(ts, asFlags(self), obj, "aligned", 1)
}

func arrayflags_writeable_set(ts *vm.ThreadState, self, obj vm.Value, _ any) int {
	return arrayflags_setflags(ts, asFlags(self), obj, "writeable", 0)
}

func arrayflags_warn_on_write_set(ts *vm.ThreadState, selfv, obj vm.Value, _ any) int {
	self := asFlags(selfv)
	/*
	 * This code should go away in a future release, so do not mangle the
	 * array_setflags function with an extra kwarg
	 */
	if obj.IsNULL() {
		vm.PyErr_SetString(ts, vm.PyExc_AttributeError,
			"Cannot delete flags _warn_on_write attribute")
		return -1
	}
	ret := vm.PyObject_IsTrue(ts, obj)
	if ret > 0 {
		if PyArray_FLAGS(asArray(self.arr))&NPY_ARRAY_WRITEABLE == 0 {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError,
				"cannot set '_warn_on_write' flag when 'writable' is "+
					"False")
			return -1
		}
		PyArray_ENABLEFLAGS(asArray(self.arr), NPY_ARRAY_WARN_ON_WRITE)
	} else if ret < 0 {
		return -1
	} else {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError,
			"cannot clear '_warn_on_write', set "+
				"writeable True to clear this private flag")
		return -1
	}
	return 0
}

// arrayflags_key is the key of arrayflags_getitem and arrayflags_setitem:
// the ASCII bytes of a str (at most 16 for getitem) or a bytes.
func arrayflags_key(ts *vm.ThreadState, ind vm.Value) (string, bool) {
	if vm.PyUnicode_Check(ind) {
		tmp_str := vm.PyUnicode_AsASCIIString(ts, ind)
		if tmp_str.IsNULL() {
			return "", false
		}
		return vm.PyBytes_AS_STRING(tmp_str), true
	} else if vm.PyBytes_Check(ind) {
		return vm.PyBytes_AS_STRING(ind), true
	}
	return "", true
}

func arrayflags_getitem(ts *vm.ThreadState, self, ind vm.Value) vm.Value {
	key, ok := arrayflags_key(ts, ind)
	if !ok {
		return vm.NULL
	}
	if len(key) <= 16 {
		switch key {
		case "C", "CONTIGUOUS", "C_CONTIGUOUS":
			return arrayflags_contiguous_get(ts, self, nil)
		case "F", "FORTRAN", "F_CONTIGUOUS":
			return arrayflags_fortran_get(ts, self, nil)
		case "W", "WRITEABLE":
			return arrayflags_writeable_get(ts, self, nil)
		case "B", "BEHAVED":
			return arrayflags_behaved_get(ts, self, nil)
		case "O", "OWNDATA":
			return arrayflags_owndata_get(ts, self, nil)
		case "A", "ALIGNED":
			return arrayflags_aligned_get(ts, self, nil)
		case "X", "WRITEBACKIFCOPY":
			return arrayflags_writebackifcopy_get(ts, self, nil)
		case "CA", "CARRAY":
			return arrayflags_carray_get(ts, self, nil)
		case "FA", "FARRAY":
			return arrayflags_farray_get(ts, self, nil)
		case "FNC":
			return arrayflags_fnc_get(ts, self, nil)
		case "FORC":
			return arrayflags_forc_get(ts, self, nil)
		}
	}
	// fail:
	vm.PyErr_SetString(ts, vm.PyExc_KeyError, "Unknown flag")
	return vm.NULL
}

func arrayflags_setitem(ts *vm.ThreadState, self, ind, item vm.Value) int {
	key, ok := arrayflags_key(ts, ind)
	if ok {
		if len(key) > 16 {
			key = key[:16]
		}
		switch key {
		case "WRITEABLE", "W":
			return arrayflags_writeable_set(ts, self, item, nil)
		case "ALIGNED", "A":
			return arrayflags_aligned_set(ts, self, item, nil)
		case "WRITEBACKIFCOPY", "X":
			return arrayflags_writebackifcopy_set(ts, self, item, nil)
		}
	}
	// fail:
	vm.PyErr_SetString(ts, vm.PyExc_KeyError, "Unknown flag")
	return -1
}

func _torf_(flags, val int) string {
	if (flags & val) == val {
		return "True"
	}
	return "False"
}

func arrayflags_print(ts *vm.ThreadState, self vm.Value) vm.Value {
	fl := asFlags(self).flags
	_warn_on_write := ""
	if fl&NPY_ARRAY_WARN_ON_WRITE != 0 {
		_warn_on_write = "  (with WARN_ON_WRITE=True)"
	}
	return vm.PyUnicode_FromString(
		"  C_CONTIGUOUS : " + _torf_(fl, NPY_ARRAY_C_CONTIGUOUS) + "\n" +
			"  F_CONTIGUOUS : " + _torf_(fl, NPY_ARRAY_F_CONTIGUOUS) + "\n" +
			"  OWNDATA : " + _torf_(fl, NPY_ARRAY_OWNDATA) + "\n" +
			"  WRITEABLE : " + _torf_(fl, NPY_ARRAY_WRITEABLE) + _warn_on_write + "\n" +
			"  ALIGNED : " + _torf_(fl, NPY_ARRAY_ALIGNED) + "\n" +
			"  WRITEBACKIFCOPY : " + _torf_(fl, NPY_ARRAY_WRITEBACKIFCOPY) + "\n")
}

func arrayflags_richcompare(ts *vm.ThreadState, self, other vm.Value, cmp_op int) vm.Value {
	if !vm.PyObject_TypeCheck(other, &PyArrayFlags_Type) {
		return vm.Py_NotImplemented
	}
	eq := asFlags(self).flags == asFlags(other).flags
	if cmp_op == vm.Py_EQ {
		return vm.PyBool_FromLong(eq)
	} else if cmp_op == vm.Py_NE {
		return vm.PyBool_FromLong(!eq)
	}
	return vm.Py_NotImplemented
}

func arrayflags_new(ts *vm.ThreadState, _ *vm.TypeObject, args *vm.TupleObject, _ *vm.DictObject) vm.Value {
	var arg vm.Value

	if !vm.PyArg_UnpackTuple(ts, args, "flagsobj", 0, 1, &arg) {
		return vm.NULL
	}
	if !arg.IsNULL() && PyArray_Check(arg) {
		return PyArray_NewFlagsObject(ts, arg)
	}
	return PyArray_NewFlagsObject(ts, vm.NULL)
}

// array_flags_get is ndarray.flags (getset.c).
func array_flags_get(ts *vm.ThreadState, self vm.Value, _ any) vm.Value {
	return PyArray_NewFlagsObject(ts, self)
}

func initArrayFlagsType() {
	PyArrayFlags_Type = vm.TypeObject{
		TpName:        "numpy._core.multiarray.flagsobj",
		TpBasicsize:   8 * 4, // sizeof(PyArrayFlagsObject)
		TpRepr:        arrayflags_print,
		TpStr:         arrayflags_print,
		TpFlags:       vm.Py_TPFLAGS_DEFAULT,
		TpRichcompare: arrayflags_richcompare,
		PyMappingMethods: vm.PyMappingMethods{
			MpSubscript:    arrayflags_getitem,
			MpAssSubscript: arrayflags_setitem,
		},
		TpGetset: []vm.PyGetSetDef{
			{Name: "contiguous", Get: arrayflags_contiguous_get},
			{Name: "c_contiguous", Get: arrayflags_contiguous_get},
			{Name: "f_contiguous", Get: arrayflags_fortran_get},
			{Name: "fortran", Get: arrayflags_fortran_get},
			{Name: "writebackifcopy", Get: arrayflags_writebackifcopy_get, Set: arrayflags_writebackifcopy_set},
			{Name: "owndata", Get: arrayflags_owndata_get},
			{Name: "aligned", Get: arrayflags_aligned_get, Set: arrayflags_aligned_set},
			{Name: "writeable", Get: arrayflags_writeable_get, Set: arrayflags_writeable_set},
			{Name: "_writeable_no_warn", Get: arrayflags_writeable_no_warn_get},
			{Name: "_warn_on_write", Set: arrayflags_warn_on_write_set},
			{Name: "fnc", Get: arrayflags_fnc_get},
			{Name: "forc", Get: arrayflags_forc_get},
			{Name: "behaved", Get: arrayflags_behaved_get},
			{Name: "carray", Get: arrayflags_carray_get},
			{Name: "farray", Get: arrayflags_farray_get},
			{Name: "num", Get: arrayflags_num_get},
		},
		TpNew: arrayflags_new,
	}
	vm.SetLayout(&PyArrayFlags_Type, vm.LayoutOf[PyArrayFlagsObject](0))
	vm.RegisterStaticType(&PyArrayFlags_Type)
}
