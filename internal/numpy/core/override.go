// Translates numpy/_core/src/umath/override.c (PyUFunc_CheckOverride) and
// numpy/_core/src/common/ufunc_override.c of NumPy 2.5.5, and
// ndarray.__array_ufunc__ (array_ufunc and any_array_ufunc_overrides of
// numpy/_core/src/multiarray/methods.c).

package core

import "github.com/i2y/orochi/internal/vm"

// PyUFuncOverride_GetNonDefaultArrayUfunc returns the __array_ufunc__ of
// the class of obj if it defines one that is not ndarray's, else NULL
// (with no error set). Since the result is new, it is used as a check.
func PyUFuncOverride_GetNonDefaultArrayUfunc(ts *vm.ThreadState, obj vm.Value) vm.Value {
	/* Fast return for ndarray */
	if PyArray_CheckExact(obj) {
		return vm.NULL
	}
	/* Fast return for numpy scalar types */
	if is_anyscalar_exact(obj) {
		return vm.NULL
	}

	/*
	 * Does the class define __array_ufunc__? (Note that LookupSpecial has fast
	 * return for basic python types, so no need to worry about those here)
	 */
	var cls_array_ufunc vm.Value
	if PyArray_LookupSpecial(ts,
		obj, npy_state(ts).Str.array_ufunc, &cls_array_ufunc) < 0 {
		vm.PyErr_Clear(ts) /* TODO[gh-14801]: propagate crashes during attribute access? */
		return vm.NULL
	}
	/* Ignore if the same as ndarray.__array_ufunc__ (it may be NULL here) */
	if vm.Is(cls_array_ufunc, npy_state(ts).Pydata.ndarray_array_ufunc) {
		return vm.NULL
	}
	return cls_array_ufunc
}

// PyUFunc_HasOverride checks whether an object has __array_ufunc__
// defined on its class and it is not the default, i.e., the object is not
// an ndarray, and its __array_ufunc__ is not the same as that of ndarray.
func PyUFunc_HasOverride(ts *vm.ThreadState, obj vm.Value) bool {
	return !PyUFuncOverride_GetNonDefaultArrayUfunc(ts, obj).IsNULL()
}

// PyUFuncOverride_GetOutObjects gets the possible out argument from
// kwds, and returns the number of outputs contained within it: if a
// tuple, the number of elements in it, 1 otherwise. The out argument
// itself goes to out_kwd_obj, and the outputs to out_objs. It returns -1
// on failure.
func PyUFuncOverride_GetOutObjects(ts *vm.ThreadState, kwds vm.Value, out_kwd_obj *vm.Value, out_objs *[]vm.Value) int {
	if kwds.IsNULL() {
		*out_kwd_obj = vm.Py_None
		return 0
	}
	if !vm.PyDict_CheckExact(kwds) {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError,
			"Internal Numpy error: call to PyUFuncOverride_GetOutObjects "+
				"with non-dict kwds")
		*out_kwd_obj = vm.NULL
		return -1
	}
	result := vm.PyDict_GetItemStringRef(ts, kwds, "out", out_kwd_obj)
	if result == -1 {
		return -1
	} else if result == 0 {
		*out_kwd_obj = vm.Py_None
		return 0
	}
	if vm.PyTuple_CheckExact(*out_kwd_obj) {
		items := vm.ObjectOf[vm.TupleObject](*out_kwd_obj).ObItem
		*out_objs = items
		return len(items)
	}
	*out_objs = []vm.Value{*out_kwd_obj}
	return 1
}

// get_array_ufunc_overrides looks, for each positional argument and each
// argument in a possible "out" keyword, for overrides of the standard
// ufunc behaviour, i.e., non-default __array_ufunc__ methods.
//
// It returns the number of overrides, setting corresponding objects in
// with_override and the corresponding __array_ufunc__ methods in
// methods. Only the first override for a given class is returned. It
// returns -1 on failure.
func get_array_ufunc_overrides(ts *vm.ThreadState, in_args, out_args, wheremask_obj vm.Value,
	with_override, methods []vm.Value) int {
	num_override_args := 0

	narg := tupSize(in_args)
	/* It is valid for out_args to be NULL: */
	nout := 0
	if !out_args.IsNULL() {
		nout = tupSize(out_args)
	}
	nwhere := 0
	if !wheremask_obj.IsNULL() {
		nwhere = 1
	}

	for i := 0; i < narg+nout+nwhere; i++ {
		var obj vm.Value
		new_class := true

		if i < narg {
			obj = tupItem(in_args, i)
		} else if i < narg+nout {
			obj = tupItem(out_args, i-narg)
		} else {
			obj = wheremask_obj
		}
		/*
		 * Have we seen this class before?  If so, ignore.
		 */
		for j := 0; j < num_override_args; j++ {
			new_class = vm.Py_TYPE(obj) != vm.Py_TYPE(with_override[j])
			if !new_class {
				break
			}
		}
		if new_class {
			/*
			 * Now see if the object provides an __array_ufunc__. However, we should
			 * ignore the base ndarray.__ufunc__, so we skip any ndarray as well as
			 * any ndarray subclass instances that did not override __array_ufunc__.
			 */
			method := PyUFuncOverride_GetNonDefaultArrayUfunc(ts, obj)
			if method.IsNULL() {
				continue
			}
			if vm.Is(method, vm.Py_None) {
				vm.PyErr_Format(ts, vm.PyExc_TypeError,
					"operand '%.200s' does not support ufuncs "+
						"(__array_ufunc__=None)",
					vm.Py_TYPE(obj).TpName)
				return -1
			}
			with_override[num_override_args] = obj
			methods[num_override_args] = method
			num_override_args++
		}
	}
	return num_override_args
}

// initialize_normal_kwds builds a dictionary from the keyword arguments,
// but replaces out with the normalized version (and always passes it even
// if it was passed by position).
func initialize_normal_kwds(ts *vm.ThreadState, out_args vm.Value,
	args []vm.Value, len_args int, kwnames *vm.TupleObject,
	normal_kwds vm.Value) int {
	if kwnames != nil {
		for i := 0; i < len(kwnames.ObItem); i++ {
			if vm.PyDict_SetItem(ts, normal_kwds,
				kwnames.ObItem[i], args[i+len_args]) < 0 {
				return -1
			}
		}
	}

	out := npy_state(ts).Str.out
	if !out_args.IsNULL() {
		/* Replace `out` argument with the normalized version */
		if vm.PyDict_SetItem(ts, normal_kwds, out, out_args) < 0 {
			return -1
		}
	} else {
		/* Ensure that `out` is not present. */
		res := vm.PyDict_Contains(ts, normal_kwds, out)
		if res < 0 {
			return -1
		}
		if res != 0 {
			return vm.PyDict_DelItem(ts, normal_kwds, out)
		}
	}
	return 0
}

// normalize_signature_keyword: ufunc() and ufunc.outer() accept 'sig' or
// 'signature'.  We guarantee that it is passed as 'signature' by renaming
// 'sig' if present. Note that we have already validated that only one of
// them was passed before checking for overrides.
func normalize_signature_keyword(ts *vm.ThreadState, normal_kwds vm.Value) int {
	/* If the keywords include `sig` rename to `signature`. */
	var obj vm.Value
	result := vm.PyDict_GetItemStringRef(ts, normal_kwds, "sig", &obj)
	if result == -1 {
		return -1
	}
	if result == 1 {
		if vm.PyDict_SetItemString(ts, normal_kwds, "signature", obj) < 0 {
			return -1
		}
		if vm.PyDict_DelItemString(ts, normal_kwds, "sig") < 0 {
			return -1
		}
	}
	return 0
}

func copy_positional_args_to_kwargs(ts *vm.ThreadState, keywords []string,
	args []vm.Value, len_args int,
	normal_kwds vm.Value) int {
	for i := 0; i < len_args; i++ {
		if keywords[i] == "" {
			/* keyword argument is either input or output and not set here */
			continue
		}
		if i == 5 {
			/*
			 * This is only relevant for reduce, which is the only one with
			 * 5 keyword arguments.
			 */
			if vm.Is(args[i], npy_state(ts).Pydata._NoValue) {
				continue
			}
		}
		if vm.PyDict_SetItemString(ts, normal_kwds, keywords[i], args[i]) < 0 {
			return -1
		}
	}
	return 0
}

// PyUFunc_CheckOverride checks a set of args for the `__array_ufunc__`
// method.  If more than one of the input arguments implements
// `__array_ufunc__`, they are tried in the order: subclasses before
// superclasses, otherwise left to right. The first (non-None) routine
// returning something other than `NotImplemented` determines the result.
// If all of the `__array_ufunc__` operations return `NotImplemented` (or
// are None), a `TypeError` is raised.
//
// It returns 0 on success and 1 (orochi: -1, as C's goto fail sets) on
// exception. On success, *result contains the result of the operation,
// if any. If *result is NULL, there is no override.
func PyUFunc_CheckOverride(ts *vm.ThreadState, ufunc *PyUFuncObject, method string,
	in_args, out_args, wheremask_obj vm.Value,
	args []vm.Value, len_args int, kwnames *vm.TupleObject,
	result *vm.Value) int {
	var status int
	with_override := make([]vm.Value, NPY_MAXARGS)
	array_ufunc_methods := make([]vm.Value, NPY_MAXARGS)

	*result = vm.NULL

	/*
	 * Check inputs for overrides
	 */
	num_override_args := get_array_ufunc_overrides(ts,
		in_args, out_args, wheremask_obj, with_override, array_ufunc_methods)
	if num_override_args == -1 {
		return -1
	}
	/* No overrides, bail out.*/
	if num_override_args == 0 {
		return 0
	}

	/*
	 * Normalize ufunc arguments, note that any input and output arguments
	 * have already been stored in `in_args` and `out_args`.
	 */
	normal_kwds := vm.PyDict_New()
	if initialize_normal_kwds(ts, out_args,
		args, len_args, kwnames, normal_kwds) < 0 {
		return -1
	}

	/*
	 * Reduce-like methods can pass keyword arguments also by position,
	 * in which case the additional positional arguments have to be copied
	 * into the keyword argument dictionary. The `__call__` and `__outer__`
	 * method have to normalize sig and signature.
	 */
	switch method {
	case "__call__":
		/* ufunc.__call__ */
		status = normalize_signature_keyword(ts, normal_kwds)
	case "reduce":
		/* ufunc.reduce */
		keywords := []string{
			"", "axis", "dtype", "", "keepdims",
			"initial", "where"}
		status = copy_positional_args_to_kwargs(ts, keywords,
			args, len_args, normal_kwds)
	case "accumulate":
		/* ufunc.accumulate */
		keywords := []string{
			"", "axis", "dtype", ""}
		status = copy_positional_args_to_kwargs(ts, keywords,
			args, len_args, normal_kwds)
	case "reduceat":
		/* ufunc.reduceat */
		keywords := []string{
			"", "", "axis", "dtype", ""}
		status = copy_positional_args_to_kwargs(ts, keywords,
			args, len_args, normal_kwds)
	case "outer":
		/* ufunc.outer (identical to call) */
		status = normalize_signature_keyword(ts, normal_kwds)
	case "at":
		/* ufunc.at */
		status = 0
	default:
		/* unknown method */
		vm.PyErr_Format(ts, vm.PyExc_TypeError,
			"Internal Numpy error: unknown ufunc method '%s' in call "+
				"to PyUFunc_CheckOverride", method)
		status = -1
	}
	if status != 0 {
		return -1
	}

	method_name := vm.PyUnicode_FromString(method)

	length := tupSize(in_args)

	/* Call __array_ufunc__ functions in correct order */
	for {
		var override_obj, override_array_ufunc vm.Value

		*result = vm.NULL

		/* Choose an overriding argument */
		for i := 0; i < num_override_args; i++ {
			override_obj = with_override[i]
			if override_obj.IsNULL() {
				continue
			}

			/* Check for sub-types to the right of obj. */
			for j := i + 1; j < num_override_args; j++ {
				other_obj := with_override[j]
				if !other_obj.IsNULL() &&
					vm.Py_TYPE(other_obj) != vm.Py_TYPE(override_obj) &&
					vm.PyObject_IsInstance(ts, other_obj,
						vm.TypeValue(vm.Py_TYPE(override_obj))) != 0 {
					// orochi: C treats an error of PyObject_IsInstance (-1)
					// as true, too.
					override_obj = vm.NULL
					break
				}
			}

			/* override_obj had no subtypes to the right. */
			if !override_obj.IsNULL() {
				override_array_ufunc = array_ufunc_methods[i]
				/* We won't call this one again */
				with_override[i] = vm.NULL
				array_ufunc_methods[i] = vm.NULL
				break
			}
		}
		/*
		 * Set override arguments for each call since the tuple must
		 * not be mutated after use
		 */
		items := make([]vm.Value, length+3)
		items[1] = vm.ValueOf(ufunc)
		items[2] = method_name
		for i := 0; i < length; i++ {
			items[i+3] = tupItem(in_args, i)
		}

		/* Check if there is a method left to call */
		if override_obj.IsNULL() {
			/* No acceptable override found. */
			items[0] = vm.Py_None
			formatter := npy_import(ts, "numpy._core._internal",
				"array_ufunc_errmsg_formatter")
			if formatter.IsNULL() {
				return -1
			}
			errmsg := vm.PyObject_Call(ts, formatter,
				vm.ObjectOf[vm.TupleObject](vm.PyTuple_Pack(items...)),
				vm.ObjectOf[vm.DictObject](normal_kwds))
			if !errmsg.IsNULL() {
				vm.PyErr_SetObject(ts, vm.PyExc_TypeError, errmsg)
			}
			return -1
		}

		/*
		 * Set the self argument of our unbound method.
		 */
		items[0] = override_obj

		/* Call the method */
		*result = vm.PyObject_Call(ts,
			override_array_ufunc, vm.ObjectOf[vm.TupleObject](vm.PyTuple_Pack(items...)),
			vm.ObjectOf[vm.DictObject](normal_kwds))
		if result.IsNULL() {
			/* Exception occurred */
			return -1
		} else if vm.Is(*result, vm.Py_NotImplemented) {
			/* Try the next one */
			continue
		} else {
			/* Good result. */
			break
		}
	}
	/* Override found, return it. */
	return 0
}

// any_array_ufunc_overrides reports whether any input, output or where=
// of a call has an __array_ufunc__ override (methods.c).
func any_array_ufunc_overrides(ts *vm.ThreadState, args, kwds vm.Value) int {
	/* check inputs */
	nin := tupSize(args)
	for i := 0; i < nin; i++ {
		obj := tupItem(args, i)
		if PyUFunc_HasOverride(ts, obj) {
			return 1
		}
	}
	if kwds.IsNULL() {
		return 0
	}
	/* check outputs, if any */
	var out_kwd_obj vm.Value
	var out_objs []vm.Value
	nout := PyUFuncOverride_GetOutObjects(ts, kwds, &out_kwd_obj, &out_objs)
	if nout < 0 {
		return -1
	}
	for i := 0; i < nout; i++ {
		if PyUFunc_HasOverride(ts, out_objs[i]) {
			return 1
		}
	}
	/* check where if it exists */
	var where_obj vm.Value
	res := vm.PyDict_GetItemRef(ts, kwds, npy_state(ts).Str.where, &where_obj)
	if res < 0 {
		return -1
	} else if res == 1 {
		if PyUFunc_HasOverride(ts, where_obj) {
			return 1
		}
	}
	return 0
}

// array_ufunc is ndarray.__array_ufunc__.
func array_ufunc(ts *vm.ThreadState, self vm.Value, argst *vm.TupleObject, kwdsd *vm.DictObject) vm.Value {
	args := vm.ValueOf(argst)
	var kwds vm.Value
	if kwdsd != nil {
		kwds = vm.ValueOf(kwdsd)
	}

	if tupSize(args) < 2 {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError,
			"__array_ufunc__ requires at least 2 arguments")
		return vm.NULL
	}
	normal_args := vm.PyTuple_GetSlice(ts, args, 2, tupSize(args))
	if normal_args.IsNULL() {
		return vm.NULL
	}
	/* ndarray cannot handle overrides itself */
	has_override := any_array_ufunc_overrides(ts, normal_args, kwds)
	if has_override < 0 {
		return vm.NULL
	} else if has_override != 0 {
		return vm.Py_NotImplemented
	}

	ufunc := tupItem(args, 0)
	method_name := tupItem(args, 1)
	/*
	 * TODO(?): call into UFunc code at a later point, since here arguments are
	 * already normalized and we do not have to look for __array_ufunc__ again.
	 */
	ufunc_method := vm.PyObject_GetAttr(ts, ufunc, method_name)
	if ufunc_method.IsNULL() {
		return vm.NULL
	}
	return vm.PyObject_Call(ts, ufunc_method, vm.ObjectOf[vm.TupleObject](normal_args), kwdsd)
}
