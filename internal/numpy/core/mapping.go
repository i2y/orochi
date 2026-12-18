// Translates numpy/_core/src/multiarray/mapping.c of NumPy 2.5.5 for basic
// indexing (integers, slices, Ellipsis and None): prepare_index,
// get_item_pointer, get_view_from_index, array_item, array_subscript and
// array_assign_subscript; with PyArray_CopyObject (arrayobject.c),
// PyArray_PyIntAsIntp (conversion_utils.c) and check_and_adjust_index
// (common.h).
//
// orochi: how this differs from NumPy: index arrays (fancy and boolean
// indexing) and field access raise "not translated yet".

package core

import (
	"github.com/i2y/orochi/internal/vm"
)

// The index types (mapping.h).
const (
	HAS_INTEGER      = 1
	HAS_NEWAXIS      = 2
	HAS_SLICE        = 4
	HAS_ELLIPSIS     = 8
	HAS_FANCY        = 16
	HAS_BOOL         = 32
	HAS_SCALAR_ARRAY = 64
	HAS_0D_BOOL      = HAS_FANCY | 128
)

// npy_index_info is one parsed index.
type npy_index_info struct {
	typ    int
	value  npy_intp
	object vm.Value
}

// array_length is the sq_length/mp_length of ndarray.
func array_length(ts *vm.ThreadState, self vm.Value) int {
	arr := asArray(self)
	if PyArray_NDIM(arr) != 0 {
		return PyArray_DIMS(arr)[0]
	}
	vm.PyErr_SetString(ts, vm.PyExc_TypeError, "len() of unsized object")
	return -1
}

// check_and_adjust_index checks the index against max_item and makes it
// non-negative.
func check_and_adjust_index(ts *vm.ThreadState, index *npy_intp, max_item npy_intp, axis int) int {
	/* Check that index is valid, taking into account negative indices */
	if *index < -max_item || *index >= max_item {
		/* Try to be as clear as possible about what went wrong. */
		if axis >= 0 {
			vm.PyErr_Format(ts, vm.PyExc_IndexError, "index %zd is out of bounds for axis %d with size %zd",
				*index, axis, max_item)
		} else {
			vm.PyErr_Format(ts, vm.PyExc_IndexError, "index %zd is out of bounds for size %zd", *index, max_item)
		}
		return -1
	}
	/* adjust negative indices */
	if *index < 0 {
		*index += max_item
	}
	return 0
}

// PyArray_PyIntAsIntp converts o to an npy_intp.
func PyArray_PyIntAsIntp(ts *vm.ThreadState, o vm.Value) npy_intp {
	return PyArray_PyIntAsIntp_ErrMsg(ts, o, "an integer is required")
}

// PyArray_PyIntAsIntp_ErrMsg converts o to an npy_intp, raising
// TypeError(msg) for objects that are not integers.
func PyArray_PyIntAsIntp_ErrMsg(ts *vm.ThreadState, o vm.Value, msg string) npy_intp {
	/*
	 * Be a bit stricter and not allow bools.
	 * np.bool is also disallowed as Boolean arrays do not currently
	 * support index.
	 */
	if o.IsNULL() || vm.PyBool_Check(o) || PyArray_IsScalar(o, &PyBoolArrType_Type) {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, msg)
		return -1
	}

	/*
	 * Since it is the usual case, first check if o is an integer. This is
	 * an exact check, since otherwise __index__ is used.
	 */
	if vm.PyLong_CheckExact(o) {
		return npy_intp(vm.PyLong_AsLong(ts, o))
	}

	/*
	 * The most general case. PyNumber_Index(o) covers everything
	 * including arrays. In principle it may be possible to replace
	 * the whole function by PyIndex_AsSSize_t after deprecation.
	 */
	obj := vm.PyNumber_Index(ts, o)
	if obj.IsNULL() {
		return -1
	}
	long_value := vm.PyLong_AsLong(ts, obj)
	if error_converting(ts, long_value) {
		/* Only replace TypeError's here, which are the normal errors. */
		if vm.PyErr_ExceptionMatches(ts, vm.PyExc_TypeError) {
			vm.PyErr_SetString(ts, vm.PyExc_TypeError, msg)
		}
		return -1
	}
	return npy_intp(long_value)
}

// unpack_indices unpacks index into its items (a tuple) or itself.
func unpack_indices(ts *vm.ThreadState, index vm.Value) ([]vm.Value, int) {
	/* Fast route for passing a tuple */
	if vm.PyTuple_CheckExact(index) {
		return vm.ObjectOf[vm.TupleObject](index).ObItem, 0
	}
	/*
	 * Passing a tuple subclass - coerce to the base type. This incurs an
	 * allocation, but doesn't need to be a fast path anyway. Note that by
	 * calling `PySequence_Tuple`, we ensure that the subclass `__iter__` is
	 * called.
	 */
	if vm.PyTuple_Check(index) {
		tup := vm.PySequence_Tuple(ts, index)
		if tup.IsNULL() {
			return nil, -1
		}
		return vm.ObjectOf[vm.TupleObject](tup).ObItem, 0
	}
	// unpack_scalar
	return []vm.Value{index}, 0
}

// prepare_index parses index for an array of array_ndims dims; it returns
// the index type, or -1 on error.
func prepare_index(ts *vm.ThreadState, self *PyArrayObject, index vm.Value, indices []npy_index_info,
	num, ndim, out_fancy_ndim *int, allow_boolean bool) int {
	return prepare_index_noarray(ts, PyArray_NDIM(self), PyArray_DIMS(self), index, indices, num, ndim,
		out_fancy_ndim, allow_boolean, false)
}

func prepare_index_noarray(ts *vm.ThreadState, array_ndims int, array_dims []npy_intp, index vm.Value,
	indices []npy_index_info, num, ndim, out_fancy_ndim *int, allow_boolean, is_flatiter_object bool) int {
	index_type := 0
	ellipsis_pos := -1

	raw_indices, err := unpack_indices(ts, index)
	if err == -1 {
		return -1
	}
	index_ndim := len(raw_indices)

	/*
	 * Parse all indices into the `indices` array of index_info structs
	 */
	used_ndim := 0
	new_ndim := 0
	fancy_ndim := 0
	get_idx := 0
	curr_idx := 0

	arrayName := "array"
	if is_flatiter_object {
		arrayName = "flat iterator"
	}

	for get_idx < index_ndim {
		if curr_idx > NPY_MAXDIMS*2 {
			vm.PyErr_Format(ts, vm.PyExc_IndexError, "too many indices for %s", arrayName)
			return -1
		}

		obj := raw_indices[get_idx]
		get_idx++

		/**** Try the cascade of possible indices ****/

		/* Index is an ellipsis (`...`) */
		if vm.Is(obj, vm.Py_Ellipsis) {
			/* At most one ellipsis in an index */
			if index_type&HAS_ELLIPSIS != 0 {
				vm.PyErr_Format(ts, vm.PyExc_IndexError, "an index can only have a single ellipsis ('...')")
				return -1
			}
			index_type |= HAS_ELLIPSIS
			indices[curr_idx] = npy_index_info{typ: HAS_ELLIPSIS}
			ellipsis_pos = curr_idx
			/* the used and new ndim will be found later */
			curr_idx++
			continue
		} else if vm.Is(obj, vm.Py_None) {
			/* Index is np.newaxis/None */
			index_type |= HAS_NEWAXIS
			indices[curr_idx] = npy_index_info{typ: HAS_NEWAXIS}
			new_ndim++
			curr_idx++
			continue
		} else if vm.PySlice_Check(obj) {
			/* Index is a slice object. */
			index_type |= HAS_SLICE
			indices[curr_idx] = npy_index_info{typ: HAS_SLICE, object: obj}
			used_ndim++
			new_ndim++
			curr_idx++
			continue
		} else if array_ndims != 0 {
			/*
			 * Single integer index, there are two cases here.
			 * It could be an array, a 0-d array is handled
			 * a bit weird however, so need to special case it.
			 *
			 * Check for integers first, purely for performance
			 */
			if vm.PyLong_CheckExact(obj) || !PyArray_Check(obj) {
				ind := PyArray_PyIntAsIntp(ts, obj)
				if error_converting(ts, int64(ind)) {
					vm.PyErr_Clear(ts)
				} else {
					index_type |= HAS_INTEGER
					indices[curr_idx] = npy_index_info{typ: HAS_INTEGER, value: ind}
					used_ndim++
					curr_idx++
					continue
				}
			}
		}

		/*
		 * At this point, we must have an index array (or array-like).
		 * It might still be a (purely) bool special case, a 0-d integer
		 * array (an array scalar) or something invalid.
		 */
		var arr *PyArrayObject
		if !PyArray_Check(obj) {
			var was_scalar bool
			tmp := PyArray_FromAny_int(ts, obj, nil, nil, 0, NPY_MAXDIMS, 0, &was_scalar)
			if tmp.IsNULL() {
				/* TODO: Should maybe replace the error here? */
				return -1
			}
			tmp_arr := asArray(tmp)
			/*
			 * For example an empty list can be cast to an integer array,
			 * however it will default to a float one.
			 */
			if PyArray_SIZE(tmp_arr) == 0 {
				return notTranslated(ts, "prepare_index (empty index arrays: casts)")
			}
			arr = tmp_arr
		} else {
			arr = asArray(obj)
		}

		/* Check if the array is valid and fill the information */
		if PyArray_ISBOOL(arr) {
			return notTranslated(ts, "prepare_index (boolean indices)")
		} else if PyArray_ISINTEGER(arr) {
			/* Normal case of an integer array */
			if PyArray_NDIM(arr) == 0 {
				/*
				 * A 0-d integer array is an array scalar and can
				 * be dealt with the HAS_SCALAR_ARRAY flag.
				 * We could handle 0-d arrays early on, but this makes
				 * sure that array-likes or odder arrays are always
				 * handled right.
				 */
				ind := PyArray_PyIntAsIntp(ts, arrayValue(arr))
				if error_converting(ts, int64(ind)) {
					return -1
				}
				index_type |= HAS_INTEGER | HAS_SCALAR_ARRAY
				indices[curr_idx] = npy_index_info{typ: HAS_INTEGER, value: ind}
				used_ndim++
				curr_idx++
				continue
			}
			return notTranslated(ts, "prepare_index (integer index arrays: fancy indexing)")
		}

		/*
		 * The array does not have a valid type.
		 */
		if arrayValue(arr).O == obj.O {
			/* The input was an array already */
			vm.PyErr_SetString(ts, vm.PyExc_IndexError, "arrays used as indices must be of integer (or boolean) type")
		} else {
			/* The input was not an array, so give a general error message */
			newaxis := ", numpy.newaxis (`None`)"
			if is_flatiter_object {
				newaxis = ""
			}
			vm.PyErr_Format(ts, vm.PyExc_IndexError,
				"only integers, slices (`:`), ellipsis (`...`)%s and integer or boolean arrays are valid indices",
				newaxis)
		}
		return -1
	}

	/*
	 * Compare dimension of the index to the real ndim. this is
	 * to find the ellipsis value or append an ellipsis if necessary.
	 */
	if used_ndim < array_ndims {
		if index_type&HAS_ELLIPSIS != 0 {
			indices[ellipsis_pos].value = npy_intp(array_ndims - used_ndim)
			used_ndim = array_ndims
			new_ndim += int(indices[ellipsis_pos].value)
		} else {
			/*
			 * There is no ellipsis yet, but it is not a full index
			 * so we append an ellipsis to the end.
			 */
			index_type |= HAS_ELLIPSIS
			indices[curr_idx] = npy_index_info{typ: HAS_ELLIPSIS, value: npy_intp(array_ndims - used_ndim)}
			ellipsis_pos = curr_idx

			used_ndim = array_ndims
			new_ndim += int(indices[curr_idx].value)
			curr_idx++
		}
	} else if used_ndim > array_ndims {
		vm.PyErr_Format(ts, vm.PyExc_IndexError, "too many indices for %s: %s is %d-dimensional, but %d were indexed",
			arrayName, arrayName, array_ndims, used_ndim)
		return -1
	} else if index_ndim == 0 {
		/*
		 * 0-d index into 0-d array, i.e. array[()]
		 * We consider this an integer index. Which means it will return
		 * the scalar.
		 * This makes sense, because then array[...] gives
		 * an array and array[()] gives the scalar.
		 */
		used_ndim = 0
		index_type = HAS_INTEGER
	}

	/* HAS_SCALAR_ARRAY requires cleaning up the index_type */
	if index_type&HAS_SCALAR_ARRAY != 0 {
		/* clear as info is unnecessary and makes life harder later */
		if index_type&HAS_FANCY != 0 {
			index_type -= HAS_SCALAR_ARRAY
		} else if index_type == HAS_INTEGER|HAS_SCALAR_ARRAY {
			/* A full integer index sees array scalars as part of itself */
			index_type -= HAS_SCALAR_ARRAY
		}
	}

	/*
	 * At this point indices are all set correctly, no bounds checking
	 * has been made and the new array may still have more dimensions
	 * than is possible and boolean indexing arrays may have an incorrect shape.
	 *
	 * Check this now so we do not have to worry about it later.
	 * It can happen for fancy indexing or with newaxis.
	 * This means broadcasting errors in the case of too many dimensions
	 * take less priority.
	 */
	if index_type&(HAS_NEWAXIS|HAS_FANCY) != 0 {
		if new_ndim+fancy_ndim > NPY_MAXDIMS {
			vm.PyErr_Format(ts, vm.PyExc_IndexError,
				"number of dimensions must be within [0, %d], indexing result would have %d",
				NPY_MAXDIMS, new_ndim+fancy_ndim)
			return -1
		}
	}

	*num = curr_idx
	*ndim = new_ndim + fancy_ndim
	*out_fancy_ndim = fancy_ndim
	return index_type
}

// get_item_pointer returns the pointer to the item of a full integer
// index.
func get_item_pointer(ts *vm.ThreadState, self *PyArrayObject, ptr *dataptr, indices []npy_index_info, index_num int) int {
	*ptr = PyArray_BYTES(self)
	for i := 0; i < index_num; i++ {
		if check_and_adjust_index(ts, &indices[i].value, PyArray_DIMS(self)[i], i) < 0 {
			return -1
		}
		*ptr = ptr.add(PyArray_STRIDE(self, i) * indices[i].value)
	}
	return 0
}

// get_view_from_index returns the view of self for the non-array indices.
func get_view_from_index(ts *vm.ThreadState, self *PyArrayObject, view **PyArrayObject, indices []npy_index_info,
	index_num int, ensure_array bool) int {
	var new_strides, new_shape [NPY_MAXDIMS]npy_intp
	new_dim := 0
	orig_dim := 0
	data_ptr := PyArray_BYTES(self)

	/* for slice parsing */
	var start, stop, step, n_steps int

	for i := 0; i < index_num; i++ {
		switch indices[i].typ {
		case HAS_INTEGER:
			if check_and_adjust_index(ts, &indices[i].value, PyArray_DIMS(self)[orig_dim], orig_dim) < 0 {
				return -1
			}
			data_ptr = data_ptr.add(PyArray_STRIDE(self, orig_dim) * indices[i].value)
			orig_dim++
		case HAS_ELLIPSIS:
			for j := npy_intp(0); j < indices[i].value; j++ {
				new_strides[new_dim] = PyArray_STRIDE(self, orig_dim)
				new_shape[new_dim] = PyArray_DIMS(self)[orig_dim]
				new_dim++
				orig_dim++
			}
		case HAS_SLICE:
			if vm.PySlice_GetIndicesEx(ts, indices[i].object, PyArray_DIMS(self)[orig_dim],
				&start, &stop, &step, &n_steps) < 0 {
				return -1
			}
			if n_steps <= 0 {
				/* TODO: Always points to start then, could change that */
				n_steps = 0
				step = 1
				start = 0
			}

			data_ptr = data_ptr.add(PyArray_STRIDE(self, orig_dim) * start)
			new_strides[new_dim] = PyArray_STRIDE(self, orig_dim) * step
			new_shape[new_dim] = n_steps
			new_dim++
			orig_dim++
		case HAS_NEWAXIS:
			new_strides[new_dim] = 0
			new_shape[new_dim] = 1
			new_dim++
		/* Fancy and 0-d boolean indices are ignored here */
		case HAS_0D_BOOL:
		default:
			orig_dim++
		}
	}

	/* Create the new view and set the base array */
	subtype := vm.Py_TYPE(arrayValue(self))
	obj := arrayValue(self)
	if ensure_array {
		subtype = &PyArray_Type
		obj = vm.NULL
	}
	v := PyArray_NewFromDescr_int(ts, subtype, PyArray_DESCR(self), new_dim, new_shape[:new_dim],
		new_strides[:new_dim], data_ptr, PyArray_FLAGS(self), obj, arrayValue(self), _NPY_ARRAY_ENSURE_DTYPE_IDENTITY)
	if v.IsNULL() {
		return -1
	}
	*view = asArray(v)
	return 0
}

// array_item_asarray returns self[i] as an array.
func array_item_asarray(ts *vm.ThreadState, self *PyArrayObject, i npy_intp) vm.Value {
	if PyArray_NDIM(self) == 0 {
		vm.PyErr_SetString(ts, vm.PyExc_IndexError, "too many indices for array")
		return vm.NULL
	}
	if i < 0 {
		/* This is an error, but undo PySequence_GetItem fix for message */
		i -= PyArray_DIM(self, 0)
	}
	indices := []npy_index_info{
		{typ: HAS_INTEGER, value: i},
		{typ: HAS_ELLIPSIS, value: npy_intp(PyArray_NDIM(self) - 1)},
	}
	var result *PyArrayObject
	if get_view_from_index(ts, self, &result, indices, 2, false) < 0 {
		return vm.NULL
	}
	return arrayValue(result)
}

// array_item is ndarray's sq_item.
func array_item(ts *vm.ThreadState, selfv vm.Value, i int) vm.Value {
	self := asArray(selfv)
	if PyArray_NDIM(self) == 1 {
		if i < 0 {
			/* This is an error, but undo PySequence_GetItem fix for message */
			i -= PyArray_DIM(self, 0)
		}
		index := []npy_index_info{{typ: HAS_INTEGER, value: i}}
		var item dataptr
		if get_item_pointer(ts, self, &item, index, 1) < 0 {
			return vm.NULL
		}
		return PyArray_Scalar(ts, item, PyArray_DESCR(self), selfv)
	}
	return array_item_asarray(ts, self, i)
}

// array_subscript is ndarray's mp_subscript.
func array_subscript(ts *vm.ThreadState, selfv, op vm.Value) vm.Value {
	self := asArray(selfv)
	var index_num, ndim, fancy_ndim int
	/*
	 * Index info array. We can have twice as many indices as dimensions
	 * (because of None). The + 1 is to not need to check as much.
	 */
	var indices [NPY_MAXDIMS*2 + 1]npy_index_info

	/* return fields if op is a string index */
	if PyDataType_HASFIELDS(PyArray_DESCR(self)) {
		return notTranslatedValue(ts, "_get_field_view")
	}

	/* Prepare the indices */
	index_type := prepare_index(ts, self, op, indices[:], &index_num, &ndim, &fancy_ndim, true)

	if index_type < 0 {
		return vm.NULL
	} else if index_type == HAS_INTEGER {
		/* Full integer index */
		var item dataptr
		if get_item_pointer(ts, self, &item, indices[:], index_num) < 0 {
			return vm.NULL
		}
		/* Because the index is full integer, we do not need to decref */
		return PyArray_Scalar(ts, item, PyArray_DESCR(self), selfv)
	} else if index_type == HAS_BOOL {
		return notTranslatedValue(ts, "array_boolean_subscript")
	} else if index_type == HAS_ELLIPSIS {
		/* If it is only a single ellipsis, just return a view */
		/*
		 * TODO: Should this be a view or not? The only reason not would be
		 *       optimization (i.e. of array[...] += 1) I think.
		 *       Before, it was just self for a single ellipsis.
		 */
		return PyArray_View(ts, self, nil, nil)
	}

	/*
	 * View based indexing.
	 * There are two cases here. First we need to create a simple view,
	 * second we need to create a (possibly invalid) view for the
	 * subspace to the fancy index. This procedure is identical.
	 */
	var view *PyArrayObject
	if index_type&(HAS_SLICE|HAS_NEWAXIS|HAS_ELLIPSIS|HAS_INTEGER) != 0 {
		if get_view_from_index(ts, self, &view, indices[:], index_num, index_type&HAS_FANCY != 0) < 0 {
			return vm.NULL
		}
		/*
		 * There is a scalar array, so we need to force a copy to simulate
		 * fancy indexing.
		 */
		if index_type&HAS_SCALAR_ARRAY != 0 {
			return notTranslatedValue(ts, "array_subscript (scalar arrays)")
		}
	}

	/* If there is no fancy indexing, we have the result */
	if index_type&HAS_FANCY == 0 {
		return arrayValue(view)
	}
	return notTranslatedValue(ts, "array_subscript (fancy indexing)")
}

// array_assign_item is ndarray's sq_ass_item.
func array_assign_item(ts *vm.ThreadState, selfv vm.Value, i int, op vm.Value) int {
	self := asArray(selfv)
	if op.IsNULL() {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, "cannot delete array elements")
		return -1
	}
	if PyArray_FailUnlessWriteable(ts, self, "assignment destination") < 0 {
		return -1
	}
	if PyArray_NDIM(self) == 0 {
		vm.PyErr_SetString(ts, vm.PyExc_IndexError, "too many indices for array")
		return -1
	}

	if i < 0 {
		/* This is an error, but undo PySequence_SetItem fix for message */
		i -= PyArray_DIM(self, 0)
	}

	indices := []npy_index_info{{typ: HAS_INTEGER, value: i}, {}}
	if PyArray_NDIM(self) == 1 {
		var item dataptr
		if get_item_pointer(ts, self, &item, indices, 1) < 0 {
			return -1
		}
		if PyArray_Pack(ts, PyArray_DESCR(self), item, op) < 0 {
			return -1
		}
	} else {
		indices[1] = npy_index_info{typ: HAS_ELLIPSIS, value: npy_intp(PyArray_NDIM(self) - 1)}
		var view *PyArrayObject
		if get_view_from_index(ts, self, &view, indices, 2, false) < 0 {
			return -1
		}
		if PyArray_CopyObject(ts, view, op) < 0 {
			return -1
		}
	}
	return 0
}

// array_assign_subscript is ndarray's mp_ass_subscript.
func array_assign_subscript(ts *vm.ThreadState, selfv, ind, op vm.Value) int {
	self := asArray(selfv)
	var index_num, ndim, fancy_ndim int
	var indices [NPY_MAXDIMS*2 + 1]npy_index_info

	if op.IsNULL() {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError, "cannot delete array elements")
		return -1
	}
	if PyArray_FailUnlessWriteable(ts, self, "assignment destination") < 0 {
		return -1
	}

	/* field access */
	if PyDataType_HASFIELDS(PyArray_DESCR(self)) {
		return notTranslated(ts, "_get_field_view")
	}

	/* Prepare the indices */
	index_type := prepare_index(ts, self, ind, indices[:], &index_num, &ndim, &fancy_ndim, true)
	if index_type < 0 {
		return -1
	}

	/* Full integer index */
	if index_type == HAS_INTEGER {
		var item dataptr
		if get_item_pointer(ts, self, &item, indices[:], index_num) < 0 {
			return -1
		}
		if PyArray_Pack(ts, PyArray_DESCR(self), item, op) < 0 {
			return -1
		}
		/* integers do not store objects in indices */
		return 0
	}

	/* Single boolean array */
	if index_type == HAS_BOOL {
		return notTranslated(ts, "array_assign_boolean_subscript")
	}

	var view *PyArrayObject
	if index_type == HAS_ELLIPSIS {
		/*
		 * Single ellipsis index, no need to create a new view.
		 * Note that here, we do *not* go through self.__getitem__ for subclasses
		 * (defchar array failed then, due to uninitialized values...)
		 */
		if vm.Is(selfv, op) {
			/*
			 * CopyObject does not handle this case gracefully and
			 * there is nothing to do. Removing the special case
			 * will cause segfaults, though it is unclear what exactly
			 * happens.
			 */
			return 0
		}
		view = self
	} else if index_type&(HAS_FANCY|HAS_SCALAR_ARRAY) == 0 && !PyArray_CheckExact(selfv) {
		return notTranslated(ts, "array_assign_subscript (subtypes of ndarray)")
	} else if index_type&(HAS_SLICE|HAS_NEWAXIS|HAS_ELLIPSIS|HAS_INTEGER) != 0 {
		/*
		 * View based indexing.
		 * There are two cases here. First we need to create a simple view,
		 * second we need to create a (possibly invalid) view for the
		 * subspace to the fancy index. This procedure is identical.
		 */
		if get_view_from_index(ts, self, &view, indices[:], index_num, index_type&HAS_FANCY != 0) < 0 {
			return -1
		}
	}

	/* If there is no fancy indexing, we have the array to assign to */
	if index_type&HAS_FANCY == 0 {
		if PyArray_CopyObject(ts, view, op) < 0 {
			return -1
		}
		return 0
	}
	return notTranslated(ts, "array_assign_subscript (fancy indexing)")
}

// PyArray_CopyObject assigns the object src_object to dest, broadcasting
// it (arrayobject.c).
func PyArray_CopyObject(ts *vm.ThreadState, dest *PyArrayObject, src_object vm.Value) int {
	var dtype *PyArray_Descr
	var dims [NPY_MAXDIMS]npy_intp
	var cache *coercion_cache_obj

	/*
	 * We have to set the maximum number of dimensions here to support
	 * sequences within object arrays.
	 */
	ndim := PyArray_DiscoverDTypeAndShape(ts, src_object, PyArray_NDIM(dest), dims[:], &cache,
		NPY_DTYPE(PyArray_DESCR(dest)), PyArray_DESCR(dest), &dtype, -1, nil)
	if ndim < 0 {
		return -1
	}

	if cache != nil && !cache.sequence {
		/* The input is an array or array object, so assign directly */
		view := asArray(cache.arr_or_sequence)
		return PyArray_AssignArray(ts, dest, view)
	}

	/*
	 * We may need to broadcast, due to shape mismatches, in this case
	 * create a temporary array first, and assign that after filling
	 * it from the sequences/scalar.
	 */
	var view *PyArrayObject
	if ndim != PyArray_NDIM(dest) || !PyArray_CompareLists(PyArray_DIMS(dest), dims[:], ndim) {
		/*
		 * Broadcasting may be necessary, so assign to a view first.
		 * This branch could lead to a shape mismatch error later.
		 */
		v := PyArray_NewFromDescr(ts, &PyArray_Type, dtype, ndim, dims[:ndim], nil, nullptr,
			PyArray_FLAGS(dest)&NPY_ARRAY_F_CONTIGUOUS, vm.NULL)
		if v.IsNULL() {
			return -1
		}
		view = asArray(v)
	} else {
		view = dest
	}

	/* Assign the values to `view` (whichever array that is) */
	if cache == nil {
		/* single (non-array) item, assign immediately */
		if PyArray_Pack(ts, PyArray_DESCR(view), PyArray_DATA(view), src_object) < 0 {
			return -1
		}
	} else {
		if PyArray_AssignFromCache(ts, view, cache) < 0 {
			return -1
		}
	}
	if view == dest {
		return 0
	}
	return PyArray_AssignArray(ts, dest, view)
}

// PyArray_AssignArray assigns src to dst with unsafe casting
// (array_assign_array.c).
//
// orochi: only between equivalent descriptors yet (see PyArray_CopyInto).
func PyArray_AssignArray(ts *vm.ThreadState, dst, src *PyArrayObject) int {
	return PyArray_CopyInto(ts, dst, src)
}

// PyArray_CompareLists reports whether the first n values of l1 and l2
// are equal.
func PyArray_CompareLists(l1, l2 []npy_intp, n int) bool {
	for i := 0; i < n; i++ {
		if l1[i] != l2[i] {
			return false
		}
	}
	return true
}
