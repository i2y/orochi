// Translates numpy/_core/src/multiarray/sequence.c of NumPy 2.5.5: the
// sequence protocol of ndarray (array_length, array_item and
// array_assign_item are shared with the mapping protocol, in mapping.go).
//
// orochi: array_contains (sq_contains) needs PyArray_Any, which is not
// translated yet; `x in arr` falls back to iteration until then.

package core

import "github.com/i2y/orochi/internal/vm"

// array_concat raises a TypeError, when trying to concat NDArrays.
func array_concat(ts *vm.ThreadState, self, other vm.Value) vm.Value {
	vm.PyErr_SetString(ts, vm.PyExc_TypeError,
		"Concatenation operation is not implemented for NumPy arrays, "+
			"use np.concatenate() instead. Please do not rely on this error; "+
			"it may not be given on all Python implementations.")
	return vm.NULL
}
