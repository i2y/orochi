// Translates numpy/_core/src/umath/ufunc_type_resolution.c of NumPy
// 2.5.5: the legacy type resolvers of the ufuncs and the legacy inner
// loop selection.
//
// orochi:
//   - ufunc_loop_matches treats a loop that has a type number whose
//     descriptor is not translated yet (half, float32, ...) as not
//     matching: no operand of those types exists, and the casts to them
//     are not translated.
//   - The datetime, timedelta and string branches are not translated yet.
//   - User loops (userloops) do not exist yet.

package core

import (
	"github.com/i2y/orochi/internal/vm"
)

// PyUFunc_TypeResolutionFunc (ufuncobject.h).
type PyUFunc_TypeResolutionFunc func(ts *vm.ThreadState, ufunc *PyUFuncObject,
	casting NPY_CASTING, operands []*PyArrayObject, type_tup vm.Value,
	out_dtypes []*PyArray_Descr) int

// raise_no_loop_found_error raises UFuncNoLoopError; dtypes are DTypes
// or descriptors (C passes either as PyObject **).
func raise_no_loop_found_error(ts *vm.ThreadState, ufunc *PyUFuncObject, dtypes any) int {
	var items []vm.Value
	switch d := dtypes.(type) {
	case []*PyArray_DTypeMeta:
		for i := 0; i < ufunc.Nargs; i++ {
			if d[i] == nil {
				items = append(items, vm.Py_None)
			} else {
				items = append(items, dtypeValue(d[i]))
			}
		}
	case []*PyArray_Descr:
		for i := 0; i < ufunc.Nargs; i++ {
			if d[i] == nil {
				items = append(items, vm.Py_None)
			} else {
				items = append(items, descrValue(d[i]))
			}
		}
	}
	dtypes_tup := vm.PyTuple_Pack(items...)
	/* produce an error object */
	exc_value := vm.PyTuple_Pack(vm.ValueOf(ufunc), dtypes_tup)
	vm.PyErr_SetObject(ts, vm.AsType(npy_state(ts).Pydata._UFuncNoLoopError), exc_value)
	return -1
}

func npy_casting_to_py_object(casting NPY_CASTING) vm.Value {
	switch casting {
	case NPY_NO_CASTING:
		return vm.PyUnicode_FromString("no")
	case NPY_EQUIV_CASTING:
		return vm.PyUnicode_FromString("equiv")
	case NPY_SAFE_CASTING:
		return vm.PyUnicode_FromString("safe")
	case NPY_SAME_KIND_CASTING:
		return vm.PyUnicode_FromString("same_kind")
	case NPY_UNSAFE_CASTING:
		return vm.PyUnicode_FromString("unsafe")
	case NPY_SAME_VALUE_CASTING:
		return vm.PyUnicode_FromString("same_value")
	default:
		return vm.PyLong_FromLong(int64(casting))
	}
}

func raise_casting_error(ts *vm.ThreadState, exc_type vm.Value, ufunc *PyUFuncObject,
	casting NPY_CASTING, from, to *PyArray_Descr, i int) int {
	exc_value := vm.PyTuple_Pack(vm.ValueOf(ufunc), npy_casting_to_py_object(casting),
		descrValue(from), descrValue(to), vm.PyLong_FromLong(int64(i)))
	vm.PyErr_SetObject(ts, vm.AsType(exc_type), exc_value)
	return -1
}

func raise_input_casting_error(ts *vm.ThreadState, ufunc *PyUFuncObject,
	casting NPY_CASTING, from, to *PyArray_Descr, i int) int {
	return raise_casting_error(ts, npy_state(ts).Pydata._UFuncInputCastingError,
		ufunc, casting, from, to, i)
}

func raise_output_casting_error(ts *vm.ThreadState, ufunc *PyUFuncObject,
	casting NPY_CASTING, from, to *PyArray_Descr, i int) int {
	return raise_casting_error(ts, npy_state(ts).Pydata._UFuncOutputCastingError,
		ufunc, casting, from, to, i)
}

// PyUFunc_ValidateCasting validates that the input operands can be cast
// to the input types, and the output types can be cast to the output
// operands where provided.
func PyUFunc_ValidateCasting(ts *vm.ThreadState, ufunc *PyUFuncObject,
	casting NPY_CASTING, operands []*PyArrayObject, dtypes []*PyArray_Descr) int {
	nin := ufunc.Nin
	nop := nin + ufunc.Nout

	for i := 0; i < nop; i++ {
		if i < nin {
			if !PyArray_CanCastArrayTo(ts, operands[i], dtypes[i], casting) {
				return raise_input_casting_error(ts,
					ufunc, casting, PyArray_DESCR(operands[i]), dtypes[i], i)
			}
		} else if operands[i] != nil {
			if !PyArray_CanCastTypeTo(ts, dtypes[i], PyArray_DESCR(operands[i]), casting) {
				return raise_output_casting_error(ts,
					ufunc, casting, dtypes[i], PyArray_DESCR(operands[i]), i)
			}
		}
	}
	return 0
}

// PyUFunc_ValidateOutCasting is PyUFunc_ValidateCasting for the outputs
// only.
func PyUFunc_ValidateOutCasting(ts *vm.ThreadState, ufunc *PyUFuncObject,
	casting NPY_CASTING, operands []*PyArrayObject, dtypes []*PyArray_Descr) int {
	nin := ufunc.Nin
	nop := nin + ufunc.Nout

	for i := nin; i < nop; i++ {
		if operands[i] == nil {
			continue
		}
		if !PyArray_CanCastTypeTo(ts, dtypes[i], PyArray_DESCR(operands[i]), casting) {
			return raise_output_casting_error(ts,
				ufunc, casting, dtypes[i], PyArray_DESCR(operands[i]), i)
		}
	}
	return 0
}

// PyUFunc_DefaultTypeResolver applies the default type resolution rules
// for the provided ufunc.
func PyUFunc_DefaultTypeResolver(ts *vm.ThreadState, ufunc *PyUFuncObject,
	casting NPY_CASTING, operands []*PyArrayObject, type_tup vm.Value,
	out_dtypes []*PyArray_Descr) int {
	nop := ufunc.Nin + ufunc.Nout
	any_object := false

	for i := 0; i < nop; i++ {
		if operands[i] != nil && PyTypeNum_ISOBJECT(PyArray_DESCR(operands[i]).TypeNum) {
			any_object = true
			break
		}
	}

	/*
	 * Decide the casting rules for inputs and outputs.  We want
	 * NPY_SAFE_CASTING or stricter, so that the loop selection code
	 * doesn't choose an integer loop for float inputs, or a float32
	 * loop for float64 inputs.
	 */
	input_casting := casting
	if casting > NPY_SAFE_CASTING {
		input_casting = NPY_SAFE_CASTING
	}

	if type_tup.IsNULL() {
		/* Find the best ufunc inner loop, and fill in the dtypes */
		return linear_search_type_resolver(ts, ufunc, operands,
			input_casting, casting, any_object, out_dtypes)
	}
	/* Find the specified ufunc inner loop, and fill in the dtypes */
	return type_tuple_type_resolver(ts, ufunc, type_tup,
		operands, input_casting, casting, any_object, out_dtypes)
}

// PyUFunc_SimpleBinaryComparisonTypeResolver applies special type
// resolution rules for the case where all the functions have the pattern
// XX->bool.
func PyUFunc_SimpleBinaryComparisonTypeResolver(ts *vm.ThreadState, ufunc *PyUFuncObject,
	casting NPY_CASTING, operands []*PyArrayObject, type_tup vm.Value,
	out_dtypes []*PyArray_Descr) int {
	ufunc_name := ufunc_get_name_cstr(ufunc)

	if ufunc.Nin != 2 || ufunc.Nout != 1 {
		vm.PyErr_Format(ts, vm.PyExc_RuntimeError, "ufunc %s is configured "+
			"to use binary comparison type resolution but has "+
			"the wrong number of inputs or outputs",
			ufunc_name)
		return -1
	}

	/*
	 * Use the default type resolution if there's a custom data type
	 * or object arrays.
	 */
	type_num1 := PyArray_DESCR(operands[0]).TypeNum
	type_num2 := PyArray_DESCR(operands[1]).TypeNum
	if type_num1 >= NPY_NTYPES_LEGACY || type_num2 >= NPY_NTYPES_LEGACY ||
		type_num1 == NPY_OBJECT || type_num2 == NPY_OBJECT {
		return PyUFunc_DefaultTypeResolver(ts, ufunc, casting, operands,
			type_tup, out_dtypes)
	}

	if type_tup.IsNULL() {
		if PyArray_ISDATETIME(operands[0]) && PyArray_ISDATETIME(operands[1]) && type_num1 != type_num2 {
			/*
			 * Reject mixed datetime and timedelta explicitly, this was always
			 * implicitly rejected because casting fails (except with
			 * `casting="unsafe"` admittedly).
			 */
			return notTranslated(ts, "raise_binary_type_reso_error")
		} else if !PyArray_ISFLEXIBLE(operands[0]) && !PyArray_ISFLEXIBLE(operands[1]) {
			/*
			 * This check is required to avoid a potential FutureWarning that
			 * ResultType would give for number->string promotions.
			 * (We never supported flexible dtypes here.)
			 */
			out_dtypes[0] = PyArray_ResultType(ts, operands[:2], nil)
			if out_dtypes[0] == nil {
				return -1
			}
			if PyArray_ISINTEGER(operands[0]) && PyArray_ISINTEGER(operands[1]) &&
				!PyDataType_ISINTEGER(out_dtypes[0]) {
				/*
				 * NumPy promotion allows uint+int to go to float, avoid it
				 * (input must have been a mix of signed and unsigned)
				 */
				return notTranslated(ts, "PyUFunc_SimpleBinaryComparisonTypeResolver (uint and int)")
			}
			out_dtypes[1] = out_dtypes[0]
		} else {
			/* Not doing anything will lead to a loop no found error. */
			out_dtypes[0] = PyArray_DESCR(operands[0])
			out_dtypes[1] = PyArray_DESCR(operands[1])
		}
	} else {
		/* Usually a failure, but let the default version handle it */
		return PyUFunc_DefaultTypeResolver(ts, ufunc, casting,
			operands, type_tup, out_dtypes)
	}

	/* Output type is always boolean (cannot fail for builtins) */
	out_dtypes[2] = PyArray_DescrFromType(ts, NPY_BOOL)

	/* Check against the casting rules */
	if PyUFunc_ValidateCasting(ts, ufunc, casting, operands, out_dtypes) < 0 {
		for i := 0; i < 3; i++ {
			out_dtypes[i] = nil
		}
		return -1
	}

	return 0
}

// PyUFunc_SimpleUniformOperationTypeResolver applies special type
// resolution rules for the case where all of the types in the signature
// are the same, eg XX->X or XX->XX.
func PyUFunc_SimpleUniformOperationTypeResolver(ts *vm.ThreadState, ufunc *PyUFuncObject,
	casting NPY_CASTING, operands []*PyArrayObject, type_tup vm.Value,
	out_dtypes []*PyArray_Descr) int {
	ufunc_name := ufunc_get_name_cstr(ufunc)

	if ufunc.Nin < 1 {
		vm.PyErr_Format(ts, vm.PyExc_RuntimeError, "ufunc %s is configured "+
			"to use uniform operation type resolution but has "+
			"no inputs",
			ufunc_name)
		return -1
	}
	nop := ufunc.Nin + ufunc.Nout

	/*
	 * There's a custom data type or an object array
	 */
	has_custom_or_object := false
	for iop := 0; iop < ufunc.Nin; iop++ {
		type_num := PyArray_DESCR(operands[iop]).TypeNum
		if type_num >= NPY_NTYPES_LEGACY || type_num == NPY_OBJECT {
			has_custom_or_object = true
			break
		}
	}

	if has_custom_or_object {
		return PyUFunc_DefaultTypeResolver(ts, ufunc, casting, operands,
			type_tup, out_dtypes)
	}

	if type_tup.IsNULL() {
		/* PyArray_ResultType forgets to force a byte order when n == 1 */
		if ufunc.Nin == 1 {
			out_dtypes[0] = NPY_DT_CALL_ensure_canonical(ts, PyArray_DESCR(operands[0]))
		} else {
			has_flexible := false
			has_object := false
			for iop := 0; iop < ufunc.Nin; iop++ {
				if PyArray_ISOBJECT(operands[iop]) {
					has_object = true
				}
				if PyArray_ISFLEXIBLE(operands[iop]) {
					has_flexible = true
				}
			}
			if has_flexible && !has_object {
				/*
				 * DEPRECATED NumPy 1.20, 2020-12.
				 * This check is required to avoid the FutureWarning that
				 * ResultType will give for number->string promotions.
				 * (We never supported flexible dtypes here.)
				 */
				iop := 0
				for ; iop < ufunc.Nin; iop++ {
					out_dtypes[iop] = PyArray_DESCR(operands[iop])
				}
				for ; iop < nop; iop++ {
					out_dtypes[iop] = nil
				}
				raise_no_loop_found_error(ts, ufunc, out_dtypes)
				for iop = 0; iop < ufunc.Nin; iop++ {
					out_dtypes[iop] = nil
				}
				return -1
			}
			out_dtypes[0] = PyArray_ResultType(ts, operands[:ufunc.Nin], nil)
		}
		if out_dtypes[0] == nil {
			return -1
		}
	} else {
		/*
		 * This is a fast-path, since all descriptors will be identical, mainly
		 * when only a single descriptor was passed (which would set the out
		 * one in the tuple), there is no need to check all loops.
		 * Note that this also allows (None, None, float64) to resolve to
		 * (float64, float64, float64), even when the inputs do not match,
		 * i.e. fixing the output part of the signature can fix all of them.
		 * This is necessary to support `nextafter(1., inf, dtype=float32)`,
		 * where it is "clear" we want to cast 1. and inf to float32.
		 */
		var descr *PyArray_Descr
		if vm.PyTuple_CheckExact(type_tup) && tupSize(type_tup) == nop {
			for i := 0; i < nop; i++ {
				item := tupItem(type_tup, i)
				if vm.Is(item, vm.Py_None) {
					if i < ufunc.Nin {
						continue
					}
					/* All outputs must be set (this could be relaxed) */
					descr = nil
					break
				}
				if !PyArray_DescrCheck(item) {
					/* Defer to default resolver (will raise an error there) */
					descr = nil
					break
				}
				if descr != nil && descr != vm.ObjectOf[PyArray_Descr](item) {
					/* Descriptor mismatch: try with default (probable error) */
					descr = nil
					break
				}
				descr = vm.ObjectOf[PyArray_Descr](item)
			}
		}
		if descr == nil {
			/* in all bad/unlikely cases, use the default type resolver: */
			return PyUFunc_DefaultTypeResolver(ts, ufunc, casting,
				operands, type_tup, out_dtypes)
		} else if descr.TypeNum == PyArray_DESCR(operands[0]).TypeNum {
			/* Prefer the input descriptor if it matches (preserve metadata) */
			descr = PyArray_DESCR(operands[0])
		}
		out_dtypes[0] = NPY_DT_CALL_ensure_canonical(ts, descr)
		if out_dtypes[0] == nil {
			return -1
		}
	}

	/* All types are the same - copy the first one to the rest */
	for iop := 1; iop < nop; iop++ {
		out_dtypes[iop] = out_dtypes[0]
	}

	/* Check against the casting rules */
	if PyUFunc_ValidateCasting(ts, ufunc, casting, operands, out_dtypes) < 0 {
		for iop := 0; iop < nop; iop++ {
			out_dtypes[iop] = nil
		}
		return -1
	}

	return 0
}

// PyUFunc_AdditionTypeResolver is the type resolver of add.
func PyUFunc_AdditionTypeResolver(ts *vm.ThreadState, ufunc *PyUFuncObject,
	casting NPY_CASTING, operands []*PyArrayObject, type_tup vm.Value,
	out_dtypes []*PyArray_Descr) int {
	type_num1 := PyArray_DESCR(operands[0]).TypeNum
	type_num2 := PyArray_DESCR(operands[1]).TypeNum

	/* Use the default when datetime, timedelta, string and unicode are not involved */
	if !PyTypeNum_ISDATETIME(type_num1) && !PyTypeNum_ISDATETIME(type_num2) &&
		!(PyTypeNum_ISSTRING(type_num1) && PyTypeNum_ISSTRING(type_num2)) {
		return PyUFunc_SimpleUniformOperationTypeResolver(ts, ufunc, casting,
			operands, type_tup, out_dtypes)
	}
	return notTranslated(ts, "PyUFunc_AdditionTypeResolver (datetime and strings)")
}

// PyUFunc_SubtractionTypeResolver is the type resolver of subtract.
func PyUFunc_SubtractionTypeResolver(ts *vm.ThreadState, ufunc *PyUFuncObject,
	casting NPY_CASTING, operands []*PyArrayObject, type_tup vm.Value,
	out_dtypes []*PyArray_Descr) int {
	type_num1 := PyArray_DESCR(operands[0]).TypeNum
	type_num2 := PyArray_DESCR(operands[1]).TypeNum

	/* Use the default when datetime and timedelta are not involved */
	if !PyTypeNum_ISDATETIME(type_num1) && !PyTypeNum_ISDATETIME(type_num2) {
		ret := PyUFunc_SimpleUniformOperationTypeResolver(ts, ufunc, casting,
			operands, type_tup, out_dtypes)
		if ret < 0 {
			return ret
		}

		/* The type resolver would have upcast already */
		if out_dtypes[0].TypeNum == NPY_BOOL {
			vm.PyErr_Format(ts, vm.PyExc_TypeError,
				"numpy boolean subtract, the `-` operator, is not supported, "+
					"use the bitwise_xor, the `^` operator, or the logical_xor "+
					"function instead.")
			return -1
		}
		return ret
	}
	return notTranslated(ts, "PyUFunc_SubtractionTypeResolver (datetime)")
}

// PyUFunc_MultiplicationTypeResolver is the type resolver of multiply.
func PyUFunc_MultiplicationTypeResolver(ts *vm.ThreadState, ufunc *PyUFuncObject,
	casting NPY_CASTING, operands []*PyArrayObject, type_tup vm.Value,
	out_dtypes []*PyArray_Descr) int {
	type_num1 := PyArray_DESCR(operands[0]).TypeNum
	type_num2 := PyArray_DESCR(operands[1]).TypeNum

	/* Use the default when datetime and timedelta are not involved */
	if !PyTypeNum_ISDATETIME(type_num1) && !PyTypeNum_ISDATETIME(type_num2) &&
		!((PyTypeNum_ISSTRING(type_num1) && PyTypeNum_ISINTEGER(type_num2)) ||
			(PyTypeNum_ISINTEGER(type_num1) && PyTypeNum_ISSTRING(type_num2))) {
		return PyUFunc_SimpleUniformOperationTypeResolver(ts, ufunc, casting,
			operands, type_tup, out_dtypes)
	}
	return notTranslated(ts, "PyUFunc_MultiplicationTypeResolver (datetime and strings)")
}

// PyUFunc_DivisionTypeResolver is the type resolver of divide.
func PyUFunc_DivisionTypeResolver(ts *vm.ThreadState, ufunc *PyUFuncObject,
	casting NPY_CASTING, operands []*PyArrayObject, type_tup vm.Value,
	out_dtypes []*PyArray_Descr) int {
	type_num1 := PyArray_DESCR(operands[0]).TypeNum
	type_num2 := PyArray_DESCR(operands[1]).TypeNum

	/* Use the default when datetime and timedelta are not involved */
	if (!PyTypeNum_ISDATETIME(type_num1) && !PyTypeNum_ISDATETIME(type_num2)) ||
		(PyTypeNum_ISOBJECT(type_num1) || PyTypeNum_ISOBJECT(type_num2)) {
		return PyUFunc_DefaultTypeResolver(ts, ufunc, casting, operands, type_tup,
			out_dtypes)
	}
	return notTranslated(ts, "PyUFunc_DivisionTypeResolver (datetime)")
}

// PyUFunc_TrueDivisionTypeResolver is the type resolver of true_divide.
func PyUFunc_TrueDivisionTypeResolver(ts *vm.ThreadState, ufunc *PyUFuncObject,
	casting NPY_CASTING, operands []*PyArrayObject, type_tup vm.Value,
	out_dtypes []*PyArray_Descr) int {
	type_num1 := PyArray_DESCR(operands[0]).TypeNum
	type_num2 := PyArray_DESCR(operands[1]).TypeNum

	if type_tup.IsNULL() &&
		(PyTypeNum_ISINTEGER(type_num1) || PyTypeNum_ISBOOL(type_num1)) &&
		(PyTypeNum_ISINTEGER(type_num2) || PyTypeNum_ISBOOL(type_num2)) {
		return PyUFunc_DefaultTypeResolver(ts,
			ufunc, casting, operands,
			npy_state(ts).Pydata.default_truediv_type_tup, out_dtypes)
	}
	return PyUFunc_DivisionTypeResolver(ts, ufunc, casting, operands,
		type_tup, out_dtypes)
}

// PyUFunc_DefaultLegacyInnerLoopSelector selects the legacy inner loop
// for the descriptors.
func PyUFunc_DefaultLegacyInnerLoopSelector(ts *vm.ThreadState, ufunc *PyUFuncObject,
	dtypes []*PyArray_Descr,
	out_innerloop *PyUFuncGenericFunction,
	out_innerloopdata *any,
	out_needs_api *int) int {
	nargs := ufunc.Nargs

	/*
	 * If there are user-loops search them first.
	 * TODO: There needs to be a loop selection acceleration structure,
	 *       like a hash table.
	 */
	if !ufunc.Userloops.IsNULL() {
		return notTranslated(ts, "find_userloop")
	}

	types := ufunc.Types
	for i := 0; i < ufunc.Ntypes; i++ {
		/* Copy the types into an int array for matching */
		j := 0
		for ; j < nargs; j++ {
			if int(types[j]) != dtypes[j].TypeNum {
				break
			}
		}
		if j == nargs {
			*out_innerloop = ufunc.Functions[i]
			if ufunc.Data == nil {
				*out_innerloopdata = nil
			} else {
				*out_innerloopdata = ufunc.Data[i]
			}
			return 0
		}

		types = types[nargs:]
	}

	return raise_no_loop_found_error(ts, ufunc, dtypes)
}

func ufunc_loop_matches(ts *vm.ThreadState, self *PyUFuncObject,
	op []*PyArrayObject,
	input_casting NPY_CASTING,
	output_casting NPY_CASTING,
	any_object bool,
	use_min_scalar bool,
	types []int, dtypes []*PyArray_Descr,
	out_no_castable_output *bool,
	out_err_src_typecode *byte,
	out_err_dst_typecode *byte) int {
	nin := self.Nin
	nop := nin + self.Nout

	for i := 0; i < nop; i++ {
		// orochi: a loop with a type that is not translated yet cannot
		// match (see the header).
		if types[i] != NPY_NOTYPE && types[i] < NPY_NTYPES_LEGACY && _builtin_descrs[types[i]] == nil {
			return 0
		}
	}

	/*
	 * First check if all the inputs can be safely cast
	 * to the types for this function
	 */
	for i := 0; i < nin; i++ {
		var tmp *PyArray_Descr

		/*
		 * If no inputs are objects and there are more than one
		 * loop, don't allow conversion to object.  The rationale
		 * behind this is mostly performance.  Except for custom
		 * ufuncs built with just one object-parametered inner loop,
		 * only the types that are supported are implemented.  Trying
		 * the object version of logical_or on float arguments doesn't
		 * seem right.
		 */
		if types[i] == NPY_OBJECT && !any_object && self.Ntypes > 1 {
			return 0
		}
		if types[i] == NPY_NOTYPE {
			continue /* Matched by being explicitly specified. */
		}

		/*
		 * If type num is NPY_VOID and struct dtypes have been passed in,
		 * use struct dtype object. Otherwise create new dtype object
		 * from type num.
		 */
		if types[i] == NPY_VOID && dtypes != nil {
			tmp = dtypes[i]
		} else {
			tmp = PyArray_DescrFromType(ts, types[i])
		}
		if tmp == nil {
			return -1
		}

		/*
		 * If all the inputs are scalars, use the regular
		 * promotion rules, not the special value-checking ones.
		 */
		if !use_min_scalar {
			if !PyArray_CanCastTypeTo(ts, PyArray_DESCR(op[i]), tmp, input_casting) {
				return 0
			}
		} else {
			if !PyArray_CanCastArrayTo(ts, op[i], tmp, input_casting) {
				return 0
			}
		}
	}

	/*
	 * If all the inputs were ok, then check casting back to the
	 * outputs.
	 */
	for i := nin; i < nop; i++ {
		if types[i] == NPY_NOTYPE {
			continue /* Matched by being explicitly specified. */
		}
		if op[i] != nil {
			tmp := PyArray_DescrFromType(ts, types[i])
			if tmp == nil {
				return -1
			}
			if !PyArray_CanCastTypeTo(ts, tmp, PyArray_DESCR(op[i]), output_casting) {
				if !*out_no_castable_output {
					*out_no_castable_output = true
					*out_err_src_typecode = tmp.Type
					*out_err_dst_typecode = PyArray_DESCR(op[i]).Type
				}
				return 0
			}
		}
	}
	return 1
}

func set_ufunc_loop_data_types(ts *vm.ThreadState, self *PyUFuncObject, op []*PyArrayObject,
	out_dtypes []*PyArray_Descr, type_nums []int, dtypes []*PyArray_Descr) int {
	nin := self.Nin
	nop := nin + self.Nout

	/*
	 * Fill the dtypes array.
	 * For outputs,
	 * also search the inputs for a matching type_num to copy
	 * instead of creating a new one, similarly to preserve metadata.
	 **/
	for i := 0; i < nop; i++ {
		if dtypes != nil {
			out_dtypes[i] = dtypes[i]
		} else if op[i] != nil && PyArray_DESCR(op[i]).TypeNum == type_nums[i] {
			/*
			 * Copy the dtype from 'op' if the type_num matches,
			 * to preserve metadata.
			 */
			out_dtypes[i] = NPY_DT_CALL_ensure_canonical(ts, PyArray_DESCR(op[i]))
		} else if i >= nin && op[0] != nil && PyArray_DESCR(op[0]).TypeNum == type_nums[i] {
			/*
			 * For outputs, copy the dtype from op[0] if the type_num
			 * matches, similarly to preserve metadata.
			 */
			out_dtypes[i] = NPY_DT_CALL_ensure_canonical(ts, PyArray_DESCR(op[0]))
		} else {
			/* Otherwise create a plain descr from the type number */
			out_dtypes[i] = PyArray_DescrFromType(ts, type_nums[i])
		}

		if out_dtypes[i] == nil {
			for i--; i >= 0; i-- {
				out_dtypes[i] = nil
			}
			return -1
		}
	}

	return 0
}

// should_use_min_scalar_weak_literals (convert_datatype.c).
func should_use_min_scalar_weak_literals(narrs int, arr []*PyArrayObject) bool {
	all_scalars := true
	max_scalar_kind := -1
	max_array_kind := -1

	for i := 0; i < narrs; i++ {
		if PyArray_FLAGS(arr[i])&NPY_ARRAY_WAS_PYTHON_INT != 0 {
			/* A Python integer could be `u` so is effectively that: */
			n := dtype_kind_to_simplified_ordering('u')
			if n > max_scalar_kind {
				max_scalar_kind = n
			}
		} else if PyArray_FLAGS(arr[i])&NPY_ARRAY_WAS_PYTHON_FLOAT != 0 {
			/* For the new logic, only complex or not matters: */
			max_scalar_kind = dtype_kind_to_simplified_ordering('f')
		} else if PyArray_FLAGS(arr[i])&NPY_ARRAY_WAS_PYTHON_COMPLEX != 0 {
			max_scalar_kind = dtype_kind_to_simplified_ordering('f')
		} else {
			all_scalars = false
			kind := dtype_kind_to_simplified_ordering(PyArray_DESCR(arr[i]).Kind)
			if kind > max_array_kind {
				max_array_kind = kind
			}
		}
	}
	return !all_scalars && max_array_kind >= max_scalar_kind
}

// linear_search_type_resolver does a search through the arguments and
// the loops.
func linear_search_type_resolver(ts *vm.ThreadState, self *PyUFuncObject,
	op []*PyArrayObject,
	input_casting NPY_CASTING,
	output_casting NPY_CASTING,
	any_object bool,
	out_dtype []*PyArray_Descr) int {
	nop := self.Nin + self.Nout
	types := make([]int, NPY_MAXARGS)
	no_castable_output := false

	/* For making a better error message on coercion error */
	err_dst_typecode, err_src_typecode := byte('-'), byte('-')

	ufunc_name := ufunc_get_name_cstr(self)

	use_min_scalar := should_use_min_scalar_weak_literals(self.Nin, op)

	/* If the ufunc has userloops, search for them. */
	if !self.Userloops.IsNULL() {
		return notTranslated(ts, "linear_search_userloop_type_resolver")
	}

	/*
	 * Determine the UFunc loop.  This could in general be *much* faster,
	 * and a better way to implement it might be for the ufunc to
	 * provide a function which gives back the result type and inner
	 * loop function.
	 */
	no_castable_output = false
	for i := 0; i < self.Ntypes; i++ {
		orig_types := self.Types[i*self.Nargs:]

		/* Copy the types into an int array for matching */
		for j := 0; j < nop; j++ {
			types[j] = int(orig_types[j])
		}

		switch ufunc_loop_matches(ts, self, op,
			input_casting, output_casting,
			any_object, use_min_scalar,
			types, nil,
			&no_castable_output, &err_src_typecode,
			&err_dst_typecode) {
		/* Error */
		case -1:
			return -1
		/* Found a match */
		case 1:
			set_ufunc_loop_data_types(ts, self, op, out_dtype, types, nil)
			return 0
		}
	}

	/* If no function was found, throw an error */
	if no_castable_output {
		vm.PyErr_Format(ts, vm.PyExc_TypeError,
			"ufunc '%s' output (typecode '%c') could not be coerced to "+
				"provided output parameter (typecode '%c') according "+
				"to the casting rule '%s'",
			ufunc_name, rune(err_src_typecode), rune(err_dst_typecode),
			npy_casting_to_string(output_casting))
	} else {
		/*
		 * TODO: We should try again if the casting rule is same_kind
		 *       or unsafe, and look for a function more liberally.
		 */
		vm.PyErr_Format(ts, vm.PyExc_TypeError,
			"ufunc '%s' not supported for the input types, and the "+
				"inputs could not be safely coerced to any supported "+
				"types according to the casting rule '%s'",
			ufunc_name,
			npy_casting_to_string(input_casting))
	}

	return -1
}

func type_tuple_type_resolver_core(ts *vm.ThreadState, self *PyUFuncObject,
	op []*PyArrayObject,
	input_casting, casting NPY_CASTING,
	specified_types []int,
	any_object bool,
	no_castable_output bool, use_min_scalar bool,
	out_dtype []*PyArray_Descr) int {
	nop := self.Nargs
	types := make([]int, NPY_MAXARGS)

	/* For making a better error message on coercion error */
	err_dst_typecode, err_src_typecode := byte('-'), byte('-')

	/* If the ufunc has userloops, search for them. */
	if !self.Userloops.IsNULL() {
		return notTranslated(ts, "type_tuple_userloop_type_resolver")
	}

	for i := 0; i < self.Ntypes; i++ {
		orig_types := self.Types[i*self.Nargs:]

		/*
		 * Check specified types and copy into an int array for matching
		 * (Mostly duplicated in `type_tuple_userloop_type_resolver`)
		 */
		j := 0
		for ; j < nop; j++ {
			if specified_types[j] == NPY_NOTYPE {
				types[j] = int(orig_types[j])
				continue
			}
			if int(orig_types[j]) != specified_types[j] {
				break
			}
			/* indicate that we do not have to check this type anymore. */
			types[j] = NPY_NOTYPE
		}
		if j < nop {
			/* no match */
			continue
		}

		switch ufunc_loop_matches(ts, self, op,
			input_casting, casting,
			any_object, use_min_scalar,
			types, nil,
			&no_castable_output, &err_src_typecode,
			&err_dst_typecode) {
		case -1:
			/* Error */
			return -1
		case 0:
			/* Cannot cast inputs */
			continue
		case 1:
			/* Success, fill also the NPY_NOTYPE (cast from char to int) */
			for j = 0; j < nop; j++ {
				types[j] = int(orig_types[j])
			}
			set_ufunc_loop_data_types(ts, self, op, out_dtype, types, nil)
			/* In principle, we only need to validate the NPY_NOTYPE ones */
			if PyUFunc_ValidateCasting(ts, self, casting, op, out_dtype) < 0 {
				for j = 0; j < self.Nargs; j++ {
					out_dtype[j] = nil
				}
				return -1
			}

			return 0
		}
	}
	return -2
}

// type_tuple_type_resolver does a linear search for the inner loop of
// the ufunc specified by type_tup.
func type_tuple_type_resolver(ts *vm.ThreadState, self *PyUFuncObject,
	type_tup vm.Value,
	op []*PyArrayObject,
	input_casting NPY_CASTING,
	casting NPY_CASTING,
	any_object bool,
	out_dtype []*PyArray_Descr) int {
	nin := self.Nin
	nop := nin + self.Nout
	specified_types := make([]int, NPY_MAXARGS)
	no_castable_output := false

	ufunc_name := ufunc_get_name_cstr(self)

	use_min_scalar := should_use_min_scalar_weak_literals(nin, op)

	/* Fill in specified_types from the tuple or string */
	bad_type_tup_msg := "Only NumPy must call `ufunc->type_resolver()` explicitly. " +
		"NumPy ensures that a type-tuple is normalized now to be a tuple " +
		"only containing None or descriptors.  If anything else is passed " +
		"(you are seeing this message), the `type_resolver()` was called " +
		"directly by a third party. " +
		"This is unexpected, please inform the NumPy developers about it. " +
		"Also note that `type_resolver` will be phased out, since it must " +
		"be replaced."

	if vm.PyTuple_CheckExact(type_tup) {
		n := tupSize(type_tup)
		if n != nop {
			vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, bad_type_tup_msg)
			return -1
		}
		for i := 0; i < nop; i++ {
			item := tupItem(type_tup, i)
			if vm.Is(item, vm.Py_None) {
				specified_types[i] = NPY_NOTYPE
			} else {
				if !PyArray_DescrCheck(item) {
					vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, bad_type_tup_msg)
					return -1
				}
				specified_types[i] = vm.ObjectOf[PyArray_Descr](item).TypeNum
			}
		}
	} else {
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, bad_type_tup_msg)
		return -1
	}

	res := type_tuple_type_resolver_core(ts, self,
		op, input_casting, casting, specified_types, any_object,
		no_castable_output, use_min_scalar, out_dtype)

	if res != -2 {
		return res
	}

	/*
	 * When the user passes `dtype=dtype`, it gets translated to
	 * `signature=(None,)*nin + (dtype,)*nout`.  If the signature matches that
	 * exactly (could be relaxed but that is not necessary for backcompat),
	 * we also try `signature=(dtype,)*(nin+nout)`.
	 * Since reduction pass in `(dtype, None, dtype)` we broaden this to
	 * replacing all unspecified dtypes with the homogeneous output one.
	 * Note that this can (and often will) lead to unsafe casting.  This is
	 * normally rejected (but not currently for reductions!).
	 */
	homogeneous_type := NPY_NOTYPE
	if self.Nout > 0 {
		homogeneous_type = specified_types[nin]
		for i := nin + 1; i < nop; i++ {
			if specified_types[i] != homogeneous_type {
				homogeneous_type = NPY_NOTYPE
				break
			}
		}
	}
	if homogeneous_type != NPY_NOTYPE {
		for i := 0; i < nin; i++ {
			if specified_types[i] != NPY_NOTYPE {
				/* Never replace a specified type! */
				continue
			}
			specified_types[i] = homogeneous_type
		}

		/* Try again with the homogeneous specified types. */
		res = type_tuple_type_resolver_core(ts, self,
			op, input_casting, casting, specified_types, any_object,
			no_castable_output, use_min_scalar, out_dtype)

		if res != -2 {
			return res
		}
	}

	/* If no function was found, throw an error */
	vm.PyErr_Format(ts, vm.PyExc_TypeError,
		"No loop matching the specified signature and casting "+
			"was found for ufunc %s", ufunc_name)

	return -1
}

// PyUFunc_NegativeTypeResolver is the type resolver of negative.
func PyUFunc_NegativeTypeResolver(ts *vm.ThreadState, ufunc *PyUFuncObject,
	casting NPY_CASTING, operands []*PyArrayObject, type_tup vm.Value,
	out_dtypes []*PyArray_Descr) int {
	ret := PyUFunc_SimpleUniformOperationTypeResolver(ts, ufunc, casting, operands,
		type_tup, out_dtypes)
	if ret < 0 {
		return ret
	}

	/* The type resolver would have upcast already */
	if out_dtypes[0].TypeNum == NPY_BOOL {
		vm.PyErr_Format(ts, vm.PyExc_TypeError,
			"The numpy boolean negative, the `-` operator, is not supported, "+
				"use the `~` operator or the logical_not function instead.")
		return -1
	}

	return ret
}

/*
 * The ones_like function shouldn't really be a ufunc, but while it
 * still is, this provides type resolution that always forces UNSAFE
 * casting.
 */
func PyUFunc_OnesLikeTypeResolver(ts *vm.ThreadState, ufunc *PyUFuncObject,
	_ NPY_CASTING, operands []*PyArrayObject, type_tup vm.Value,
	out_dtypes []*PyArray_Descr) int {
	return PyUFunc_SimpleUniformOperationTypeResolver(ts, ufunc,
		NPY_UNSAFE_CASTING,
		operands, type_tup, out_dtypes)
}

/*
 * This function applies special type resolution rules for the absolute
 * ufunc. This ufunc converts complex -> float, so isn't covered
 * by the simple unary type resolution.
 *
 * Returns 0 on success, -1 on error.
 */
func PyUFunc_AbsoluteTypeResolver(ts *vm.ThreadState, ufunc *PyUFuncObject,
	casting NPY_CASTING, operands []*PyArrayObject, type_tup vm.Value,
	out_dtypes []*PyArray_Descr) int {
	/* Use the default for complex types, to find the loop producing float */
	if PyTypeNum_ISCOMPLEX(PyArray_DESCR(operands[0]).TypeNum) {
		return PyUFunc_DefaultTypeResolver(ts, ufunc, casting, operands,
			type_tup, out_dtypes)
	} else {
		return PyUFunc_SimpleUniformOperationTypeResolver(ts, ufunc, casting,
			operands, type_tup, out_dtypes)
	}
}

// PyUFunc_RemainderTypeResolver is the type resolver of remainder.
//
// orochi: the timedelta branch is not translated yet.
func PyUFunc_RemainderTypeResolver(ts *vm.ThreadState, ufunc *PyUFuncObject,
	casting NPY_CASTING, operands []*PyArrayObject, type_tup vm.Value,
	out_dtypes []*PyArray_Descr) int {
	type_num1 := PyArray_DESCR(operands[0]).TypeNum
	type_num2 := PyArray_DESCR(operands[1]).TypeNum

	/* Use the default when datetime and timedelta are not involved */
	if !PyTypeNum_ISDATETIME(type_num1) && !PyTypeNum_ISDATETIME(type_num2) {
		return PyUFunc_DefaultTypeResolver(ts, ufunc, casting, operands,
			type_tup, out_dtypes)
	}
	return notTranslated(ts, "PyUFunc_RemainderTypeResolver (timedelta)")
}

// PyUFunc_DivmodTypeResolver is the type resolver of divmod.
//
// orochi: the timedelta branch is not translated yet.
func PyUFunc_DivmodTypeResolver(ts *vm.ThreadState, ufunc *PyUFuncObject,
	casting NPY_CASTING, operands []*PyArrayObject, type_tup vm.Value,
	out_dtypes []*PyArray_Descr) int {
	type_num1 := PyArray_DESCR(operands[0]).TypeNum
	type_num2 := PyArray_DESCR(operands[1]).TypeNum

	/* Use the default when datetime and timedelta are not involved */
	if !PyTypeNum_ISDATETIME(type_num1) && !PyTypeNum_ISDATETIME(type_num2) {
		return PyUFunc_DefaultTypeResolver(ts, ufunc, casting, operands,
			type_tup, out_dtypes)
	}
	return notTranslated(ts, "PyUFunc_DivmodTypeResolver (timedelta)")
}

/*
 * This function applies special type resolution rules for the 'sign' ufunc.
 * 'sign' converts timedelta64 to float64, so isn't covered by the simple
 * unary type resolution.
 *
 * Returns 0 on success, -1 on error.
 *
 * orochi: the timedelta branch is not translated yet.
 */
func PyUFunc_SignTypeResolver(ts *vm.ThreadState, ufunc *PyUFuncObject,
	casting NPY_CASTING, operands []*PyArrayObject, type_tup vm.Value,
	out_dtypes []*PyArray_Descr) int {
	if PyArray_DESCR(operands[0]).TypeNum == NPY_TIMEDELTA {
		return notTranslated(ts, "PyUFunc_SignTypeResolver (timedelta)")
	}
	return PyUFunc_SimpleUniformOperationTypeResolver(ts, ufunc, casting,
		operands, type_tup, out_dtypes)
}
