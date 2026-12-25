// Translates the call path of numpy/_core/src/umath/ufunc_object.c of
// NumPy 2.5.5: the ufunc object, its creation, ufunc.__call__ (argument
// conversion, promotion, descriptor resolution, the trivial loop and the
// iterator loop) and the wrapping of the results.
//
// orochi:
//   - Generalized ufuncs (a core signature) are not translated yet and
//     raise.
//   - The scratch space of C (NPY_ALLOC_WORKSPACE) is Go slices.
//   - PyUFunc_FromFuncAndDataAndSignatureAndIdentity registers the legacy
//     loops whose DTypes are translated (bool, int64, float64); the loops of
//     the other types stay in the tables (ufunc.types lists them) but have no
//     ArrayMethod until their DTypes exist.
//   - _parse_signature is not translated: a generalized ufunc keeps its
//     signature string only, and calling it raises.
//   - The ufunc's __dict__ (tp_dictoffset) is not translated; dict holds the
//     __doc__ set on the instance.

package core

import (
	"math"
	"reflect"

	"github.com/i2y/orochi/internal/numpy/fpstatus"
	"github.com/i2y/orochi/internal/vm"
)

// The identities (ufuncobject.h).
const (
	PyUFunc_Zero            = 0
	PyUFunc_One             = 1
	PyUFunc_MinusOne        = 2
	PyUFunc_None            = -1
	PyUFunc_ReorderableNone = -2
	PyUFunc_IdentityValue   = -3
)

// UFUNC_NO_FLOATINGPOINT_ERRORS is the flag of ufuncs whose loops never
// set floating-point errors (ufuncobject.h).
const UFUNC_NO_FLOATINGPOINT_ERRORS = 0x1

// PyUFuncObject is a ufunc (ufuncobject.h).
type PyUFuncObject struct {
	vm.Object
	/* The number of elements in 'functions' and 'data' */
	Nin, Nout, Nargs int
	/*
	 * Identity for reduction, any of PyUFunc_One, PyUFunc_Zero
	 * PyUFunc_MinusOne, PyUFunc_None, PyUFunc_ReorderableNone,
	 * PyUFunc_IdentityValue.
	 */
	Identity int
	/* Array of one-dimensional core loops */
	Functions []PyUFuncGenericFunction
	/* Array of funcdata that gets passed into the functions */
	Data []any
	/* The number of elements in 'functions' and 'data' */
	Ntypes int
	/* The name of the ufunc */
	Name string
	/* Array of type numbers, of size ('nargs' * 'ntypes') */
	Types []byte
	/* Documentation string */
	Doc string
	Ptr any
	Obj vm.Value
	/* List of loops for user types (orochi: none yet) */
	Userloops vm.Value

	/* generalized ufunc parameters */
	/* 0 for scalar ufunc; 1 for generalized ufunc */
	CoreEnabled int
	/* Core signature string */
	CoreSignature string

	/*
	 * A function which resolves the types and fills an array
	 * with the dtypes for the inputs and outputs.
	 */
	TypeResolver PyUFunc_TypeResolutionFunc

	/* A dictionary to monkeypatch ufuncs */
	Dict vm.Value

	/* Was the legacy loop resolver */
	OpFlags []uint32
	/* Override for the iterator flags */
	IterFlags uint32

	/* Identity for reduction, when identity == PyUFunc_IdentityValue */
	IdentityValue vm.Value

	/* New in NPY_API_VERSION 0x0000000F and above */
	/* New private fields related to dispatching */
	DispatchCache *PyArrayIdentityHash
	/* A PyListObject of `(tuple of DTypes, ArrayMethod/Promoter)` (a dict) */
	Loops vm.Value
	/* Flags for the ufunc (e.g. UFUNC_NO_FLOATINGPOINT_ERRORS) */
	UfuncFlags int
}

// PyUFunc_Type is numpy.ufunc.
var PyUFunc_Type vm.TypeObject

// translatedTypeNum reports whether the DType of a builtin type number is
// translated.
func translatedTypeNum(typeNum int) bool {
	return typeNum >= 0 && typeNum < NPY_NTYPES_LEGACY && _builtin_descrs[typeNum] != nil
}

// ufunc_get_name_cstr produces a name for the ufunc.
func ufunc_get_name_cstr(ufunc *PyUFuncObject) string {
	if ufunc.Name != "" {
		return ufunc.Name
	}
	return "<unnamed ufunc>"
}

// PyUFunc_FromFuncAndDataAndSignatureAndIdentity creates a ufunc.
func PyUFunc_FromFuncAndDataAndSignatureAndIdentity(ts *vm.ThreadState,
	fn []PyUFuncGenericFunction, data []any,
	types []byte, ntypes int,
	nin, nout, identity int,
	name, doc string,
	unused int, signature string,
	identity_value vm.Value) vm.Value {
	if nin+nout > NPY_MAXARGS {
		vm.PyErr_Format(ts, vm.PyExc_ValueError,
			"Cannot construct a ufunc with more than %d operands "+
				"(requested number were: inputs = %d and outputs = %d)",
			NPY_MAXARGS, nin, nout)
		return vm.NULL
	}

	ufunc := &PyUFuncObject{Object: vm.Object{ObType: &PyUFunc_Type}}
	ufunc.Nin = nin
	ufunc.Nout = nout
	ufunc.Nargs = nin + nout
	ufunc.Identity = identity
	if ufunc.Identity == PyUFunc_IdentityValue {
		ufunc.IdentityValue = identity_value
	}

	ufunc.Functions = fn
	ufunc.Data = data
	ufunc.Types = types
	ufunc.Ntypes = ntypes

	/* Type resolution and inner loop selection functions */
	ufunc.TypeResolver = PyUFunc_DefaultTypeResolver

	if nin+nout != 0 {
		ufunc.DispatchCache = PyArrayIdentityHash_New(nin + nout)
	}
	ufunc.Loops = vm.PyDict_New()

	if name == "" {
		ufunc.Name = "?"
	} else {
		ufunc.Name = name
	}
	ufunc.Doc = doc

	ufunc.OpFlags = make([]uint32, ufunc.Nargs)

	if signature != "" {
		// orochi: _parse_signature is not translated yet; the ufunc is
		// marked generalized and keeps its signature, and calling it
		// raises (see ufunc_generic_fastcall).
		ufunc.CoreEnabled = 1
		ufunc.CoreSignature = signature
	}

	curr_types := ufunc.Types
	op_dtypes := make([]*PyArray_DTypeMeta, NPY_MAXARGS)
	for i := 0; i < ntypes*(nin+nout); i += nin + nout {
		/*
		 * Add all legacy wrapping loops here. This is normally not necessary,
		 * but makes sense.  It could also help/be needed to avoid issues with
		 * ambiguous loops such as: `OO->?` and `OO->O` where in theory the
		 * wrong loop could be picked if only the second one is added.
		 */
		translated := true
		for arg := 0; arg < nin+nout; arg++ {
			if !translatedTypeNum(int(curr_types[arg])) {
				translated = false
			}
		}
		if translated {
			for arg := 0; arg < nin+nout; arg++ {
				op_dtypes[arg] = PyArray_DTypeFromTypeNum(ts, int(curr_types[arg]))
			}
		}
		curr_types = curr_types[nin+nout:]
		if !translated {
			// orochi: a DType of the loop is not translated yet (see the header).
			continue
		}

		info := add_and_return_legacy_wrapping_ufunc_loop(ts, ufunc, op_dtypes, true)
		if info.IsNULL() {
			return vm.NULL
		}
	}
	ufunc.Dict = vm.PyDict_New()
	return vm.ValueOf(ufunc)
}

// PyUFunc_GetDefaultIdentity returns the identity of the ufunc and whether
// it is reorderable.
func PyUFunc_GetDefaultIdentity(ts *vm.ThreadState, ufunc *PyUFuncObject, reorderable *npy_bool) vm.Value {
	switch ufunc.Identity {
	case PyUFunc_One:
		*reorderable = 1
		return vm.PyLong_FromLong(1)
	case PyUFunc_Zero:
		*reorderable = 1
		return vm.PyLong_FromLong(0)
	case PyUFunc_MinusOne:
		*reorderable = 1
		return vm.PyLong_FromLong(-1)
	case PyUFunc_ReorderableNone:
		*reorderable = 1
		return vm.Py_None
	case PyUFunc_None:
		*reorderable = 0
		return vm.Py_None
	case PyUFunc_IdentityValue:
		*reorderable = 1
		return ufunc.IdentityValue
	default:
		vm.PyErr_Format(ts, vm.PyExc_ValueError,
			"ufunc %s has an invalid identity", ufunc_get_name_cstr(ufunc))
		return vm.NULL
	}
}

// ufunc_full_args holds the original inputs and outputs.
type ufunc_full_args struct {
	in  vm.Value /* tuple */
	out vm.Value /* tuple or NULL */
}

func _set_out_array(ts *vm.ThreadState, obj vm.Value, store **PyArrayObject) int {
	if vm.Is(obj, vm.Py_None) {
		/* Translate None to NULL */
		return 0
	}
	if PyArray_Check(obj) {
		/* If it's an array, store it */
		if PyArray_FailUnlessWriteable(ts, vm.ObjectOf[PyArrayObject](obj), "output array") < 0 {
			return -1
		}
		*store = vm.ObjectOf[PyArrayObject](obj)
		return 0
	}
	if vm.Is(obj, vm.Py_Ellipsis) {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError,
			"must use `...` as `out=...` and not per-operand/in a tuple")
		return -1
	}
	vm.PyErr_SetString(ts, vm.PyExc_TypeError, "return arrays must be of ArrayType")
	return -1
}

func _subok_converter(ts *vm.ThreadState, obj vm.Value, subok *bool) bool {
	if vm.PyBool_Check(obj) {
		*subok = vm.Is(obj, vm.Py_True)
		return true
	}
	vm.PyErr_SetString(ts, vm.PyExc_TypeError, "'subok' must be a boolean")
	return false
}

func tuple_all_none(tup vm.Value) bool {
	for i := 0; i < tupSize(tup); i++ {
		if !vm.Is(tupItem(tup, i), vm.Py_None) {
			return false
		}
	}
	return true
}

func _set_full_args_out(ts *vm.ThreadState, nout int, out_obj vm.Value, full_args *ufunc_full_args) int {
	if vm.PyTuple_CheckExact(out_obj) {
		if tupSize(out_obj) != nout {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError,
				"The 'out' tuple must have exactly "+
					"one entry per ufunc output")
			return -1
		}
		if tuple_all_none(out_obj) {
			return 0
		}
		full_args.out = out_obj
	} else if nout == 1 {
		if vm.Is(out_obj, vm.Py_None) {
			return 0
		}
		/* Can be an array if it only has one output */
		full_args.out = vm.PyTuple_Pack(out_obj)
	} else {
		if nout > 1 {
			vm.PyErr_SetString(ts, vm.PyExc_TypeError, "'out' must be a tuple of arrays")
		} else {
			vm.PyErr_SetString(ts, vm.PyExc_TypeError,
				"'out' must be an array or a tuple with a single array")
		}
		return -1
	}
	return 0
}

func _check_and_copy_sig_to_signature(ts *vm.ThreadState,
	sig_obj, signature_obj, dtype vm.Value, out_signature *vm.Value) int {
	*out_signature = vm.NULL
	if !signature_obj.IsNULL() {
		*out_signature = signature_obj
	}

	if !sig_obj.IsNULL() {
		if !out_signature.IsNULL() {
			vm.PyErr_SetString(ts, vm.PyExc_TypeError,
				"cannot specify both 'sig' and 'signature'")
			*out_signature = vm.NULL
			return -1
		}
		*out_signature = sig_obj
	}

	if !dtype.IsNULL() {
		if !out_signature.IsNULL() {
			vm.PyErr_SetString(ts, vm.PyExc_TypeError,
				"cannot specify both 'signature' and 'dtype'")
			return -1
		}
		/* dtype needs to be converted, delay after the override check */
	}
	return 0
}

// _get_fixed_signature parses the passed `dtype` or `signature` into an
// array containing PyArray_DTypeMeta and/or None.
func _get_fixed_signature(ts *vm.ThreadState, ufunc *PyUFuncObject,
	dtype_obj, signature_obj vm.Value, signature []*PyArray_DTypeMeta) int {
	if dtype_obj.IsNULL() && signature_obj.IsNULL() {
		return 0
	}

	nin, nout := ufunc.Nin, ufunc.Nout
	nop := nin + nout

	if !dtype_obj.IsNULL() {
		if vm.Is(dtype_obj, vm.Py_None) {
			/* If `dtype=None` is passed, no need to do anything */
			return 0
		}
		if nout == 0 {
			/* This may be allowed (NumPy does not do this)? */
			vm.PyErr_SetString(ts, vm.PyExc_TypeError,
				"Cannot provide `dtype` when a ufunc has no outputs")
			return -1
		}
		dtype := _get_dtype(ts, dtype_obj)
		if dtype == nil {
			return -1
		}
		for i := nin; i < nop; i++ {
			signature[i] = dtype
		}
		return 0
	}

	/* Fill in specified_types from the tuple or string (signature_obj) */
	if vm.PyTuple_Check(signature_obj) {
		items := vm.ObjectOf[vm.TupleObject](signature_obj).ObItem
		n := len(items)
		if n == 1 && nop != 1 {
			/*
			 * Special handling, because we deprecate this path.  The path
			 * probably mainly existed since the `dtype=obj` was passed through
			 * as `(obj,)` and parsed later.
			 */
			if vm.Is(items[0], vm.Py_None) {
				vm.PyErr_SetString(ts, vm.PyExc_TypeError,
					"a single item type tuple cannot contain None.")
				return -1
			}
			vm.PyErr_SetString(ts, vm.PyExc_TypeError,
				"Use `dtype` or  fill the tuple with more than one 'None'.")
			return -1
		}
		if n != nop {
			vm.PyErr_Format(ts, vm.PyExc_ValueError,
				"a type-tuple must be specified of length %d for ufunc '%s'",
				nop, ufunc_get_name_cstr(ufunc))
			return -1
		}
		for i := 0; i < nop; i++ {
			item := items[i]
			if vm.Is(item, vm.Py_None) {
				continue
			}
			signature[i] = _get_dtype(ts, item)
			if signature[i] == nil {
				return -1
			} else if i < nin && NPY_DT_is_abstract(signature[i]) {
				/*
				 * We reject abstract input signatures for now.  These
				 * can probably be defined by finding the common DType with
				 * the actual input and using the result of this for the
				 * promotion.
				 */
				vm.PyErr_SetString(ts, vm.PyExc_TypeError,
					"Input DTypes to the signature must not be "+
						"abstract.  The behaviour may be defined in the "+
						"future.")
				return -1
			}
		}
	} else if vm.PyBytes_Check(signature_obj) || vm.PyUnicode_Check(signature_obj) {
		str_object := signature_obj
		if vm.PyBytes_Check(signature_obj) {
			var none vm.CString
			str_object = vm.PyUnicode_FromEncodedObject(ts, signature_obj, none, none)
			if str_object.IsNULL() {
				return -1
			}
		}

		str, ok := vm.PyUnicode_AsUTF8AndCheck(ts, vm.ObjectOf[vm.StrObject](str_object))
		if !ok {
			return -1
		}
		length := len(str)

		if length != 1 && (length != nin+nout+2 ||
			str[nin] != '-' || str[nin+1] != '>') {
			vm.PyErr_Format(ts, vm.PyExc_ValueError,
				"a type-string for %s, %d typecode(s) before and %d after "+
					"the -> sign", ufunc_get_name_cstr(ufunc), nin, nout)
			return -1
		}
		if length == 1 && nin+nout != 1 {
			vm.PyErr_SetString(ts, vm.PyExc_TypeError,
				"Use `dtype` or  fill the tuple with more than one 'None'.")
			return -1
		}
		for i := 0; i < nin+nout; i++ {
			istr := i
			if i >= nin {
				istr = i + 2
			}
			descr := PyArray_DescrFromType(ts, int(str[istr]))
			if descr == nil {
				return -1
			}
			signature[i] = NPY_DTYPE(descr)
		}
	} else {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError,
			"the signature object to ufunc must be a string or a tuple.")
		return -1
	}
	return 0
}

// npy_update_operand_for_scalar replaces the operand by a new array that
// has the descriptor descr and holds the scalar (abstractdtypes.c).
func npy_update_operand_for_scalar(ts *vm.ThreadState, operand **PyArrayObject, scalar vm.Value,
	descr *PyArray_Descr, casting NPY_CASTING) int {
	if PyArray_EquivTypes(ts, PyArray_DESCR(*operand), descr) != 0 {
		/*
		 * TODO: This is an unfortunate work-around for legacy type resolvers
		 *       (see `convert_ufunc_arguments` in `ufunc_object.c`), that
		 *       currently forces us to replace the array.
		 */
		if PyArray_FLAGS(*operand)&NPY_ARRAY_WAS_PYTHON_INT == 0 {
			return 0
		}
	} else if casting == NPY_EQUIV_CASTING && descr.TypeNum != NPY_OBJECT {
		/*
		 * incredibly niche, but users could pass equiv casting and we
		 * actually need to cast.  Let object pass (technically correct) but
		 * in all other cases, we don't technically consider equivalent.
		 */
		var name string
		if !scalar.IsNULL() {
			name = vm.Py_TYPE(scalar).TpName
		} else if PyArray_FLAGS(*operand)&NPY_ARRAY_WAS_PYTHON_INT != 0 {
			name = "int"
		} else if PyArray_FLAGS(*operand)&NPY_ARRAY_WAS_PYTHON_FLOAT != 0 {
			name = "float"
		} else {
			name = "complex"
		}
		vm.PyErr_Format(ts, vm.PyExc_TypeError,
			"cannot cast Python %s to %S under the casting rule 'equiv'",
			name, descrValue(descr))
		return -1
	}

	newv := PyArray_NewFromDescr(ts, &PyArray_Type, descr, 0, nil, nil, nullptr, 0, vm.NULL)
	if newv.IsNULL() {
		*operand = nil
		return -1
	}
	n := vm.ObjectOf[PyArrayObject](newv)
	*operand = n
	if scalar.IsNULL() {
		/* The ufunc.resolve_dtypes paths can go here.  Anything should go. */
		return 0
	}
	return PyArray_SETITEM(ts, n, PyArray_BYTES(n), scalar)
}

// npy_find_descr_for_scalar finds the descriptor to use for a Python
// literal (abstractdtypes.c).
func npy_find_descr_for_scalar(ts *vm.ThreadState, scalar vm.Value, original_descr *PyArray_Descr,
	in_DT, op_DT *PyArray_DTypeMeta) *PyArray_Descr {
	/* There is a good chance, descriptors already match... */
	if NPY_DTYPE(original_descr) == op_DT {
		return original_descr
	}

	common := PyArray_CommonDType(ts, in_DT, op_DT)
	if common == nil {
		vm.PyErr_Clear(ts)
		/* This is fine.  We simply assume the original descr is viable. */
		return original_descr
	}
	/* A very likely case is that there is nothing to do: */
	if NPY_DTYPE(original_descr) == common {
		return original_descr
	}
	if !NPY_DT_is_parametric(common) ||
		/* In some paths we only have a scalar type, can't discover */
		scalar.IsNULL() ||
		/* If the DType doesn't know the scalar type, guess at default. */
		NPY_DT_SLOTS(common).IsKnownScalarType(ts, common, vm.Py_TYPE(scalar)) == 0 {
		if common.Singleton != nil {
			return common.Singleton
		}
		return NPY_DT_CALL_default_descr(ts, common)
	}
	return NPY_DT_SLOTS(common).DiscoverDescrFromPyobject(ts, common, scalar)
}

// convert_ufunc_arguments converts the inputs to arrays and parses the
// keyword arguments.
func convert_ufunc_arguments(ts *vm.ThreadState, ufunc *PyUFuncObject,
	full_args ufunc_full_args, out_op []*PyArrayObject,
	out_op_DTypes []*PyArray_DTypeMeta,
	force_legacy_promotion *bool,
	promoting_pyscalars *bool,
	order_obj vm.Value, out_order *NPY_ORDER,
	casting_obj vm.Value, out_casting *NPY_CASTING,
	subok_obj vm.Value, out_subok *bool,
	where_obj vm.Value, out_wheremask **PyArrayObject, /* PyArray of bool */
	keepdims_obj vm.Value, out_keepdims *int) int {
	nin := ufunc.Nin
	nout := ufunc.Nout
	nop := ufunc.Nargs
	var obj vm.Value

	/* Convert and fill in input arguments */
	all_scalar := true
	any_scalar := false
	*force_legacy_promotion = false
	*promoting_pyscalars = false
	for i := 0; i < nin; i++ {
		obj = tupItem(full_args.in, i)

		if PyArray_Check(obj) {
			out_op[i] = vm.ObjectOf[PyArrayObject](obj)
		} else {
			/* Convert the input to an array and check for special cases */
			arr := PyArray_FromAny(ts, obj, nil, 0, 0, 0, vm.NULL)
			if arr.IsNULL() {
				goto fail
			}
			out_op[i] = vm.ObjectOf[PyArrayObject](arr)
		}
		out_op_DTypes[i] = NPY_DTYPE(PyArray_DESCR(out_op[i]))

		if nin == 1 {
			/*
			 * TODO: If nin == 1 we don't promote!  This has exactly the effect
			 *       that right now integers can still go to object/uint64 and
			 *       their behavior is thus unchanged for unary ufuncs (like
			 *       isnan).  This is not ideal, but pragmatic...
			 */
			break
		}

		if PyArray_NDIM(out_op[i]) == 0 {
			any_scalar = true
		} else {
			all_scalar = false
			continue
		}

		/*
		 * Handle the "weak" Python scalars/literals.  We use a special DType
		 * for these.
		 * Further, we mark the operation array with a special flag to indicate
		 * this.  This is because the legacy dtype resolution makes use of
		 * `np.can_cast(operand, dtype)`.  The flag is local to this use, but
		 * necessary to propagate the information to the legacy type resolution.
		 */
		if npy_mark_tmp_array_if_pyscalar(obj, out_op[i], &out_op_DTypes[i]) {
			if PyArray_FLAGS(out_op[i])&NPY_ARRAY_WAS_PYTHON_INT != 0 && PyArray_TYPE(out_op[i]) != NPY_LONG {
				/*
				 * When `np.array(integer)` is not the default integer (mainly
				 * object dtype), this confuses many type resolvers.  Simply
				 * forcing a default integer array is unfortunately easiest.
				 */
				out_op[i] = vm.ObjectOf[PyArrayObject](npy_state(ts).Pydata.zero_pyint_like_arr)
			}
			*promoting_pyscalars = true
		}
	}
	if !all_scalar && any_scalar {
		*force_legacy_promotion = should_use_min_scalar(nin, out_op, 0, nil)
	}

	/* Convert and fill in output arguments */
	for i := nin; i < nin+nout; i++ {
		out_op_DTypes[i] = nil
	}
	if !full_args.out.IsNULL() {
		for i := 0; i < nout; i++ {
			obj = tupItem(full_args.out, i)
			if _set_out_array(ts, obj, &out_op[i+nin]) < 0 {
				goto fail
			}
			if out_op[i+nin] != nil {
				out_op_DTypes[i+nin] = NPY_DTYPE(PyArray_DESCR(out_op[i+nin]))
			}
		}
	}

	/*
	 * Convert most arguments manually here, since it is easier to handle
	 * the ufunc override if we first parse only to objects.
	 */
	if !where_obj.IsNULL() && _wheremask_converter(ts, where_obj, out_wheremask) == 0 {
		goto fail
	}
	if !keepdims_obj.IsNULL() {
		notTranslated(ts, "_keepdims_converter")
		goto fail
	}
	if !casting_obj.IsNULL() && PyArray_CastingConverter(ts, casting_obj, out_casting) == 0 {
		goto fail
	}
	if !order_obj.IsNULL() && PyArray_OrderConverter(ts, order_obj, out_order) == 0 {
		goto fail
	}
	if !subok_obj.IsNULL() && !_subok_converter(ts, subok_obj, out_subok) {
		goto fail
	}
	return 0

fail:
	if out_wheremask != nil {
		*out_wheremask = nil
	}
	for i := 0; i < nop; i++ {
		out_op[i] = nil
	}
	return -1
}

// check_for_trivial_loop checks whether a trivial loop is ok, making
// copies of scalar and one dimensional operands if that will help.
func check_for_trivial_loop(ts *vm.ThreadState, ufuncimpl *PyArrayMethodObject,
	op []*PyArrayObject, dtypes []*PyArray_Descr,
	casting NPY_CASTING, buffersize npy_intp) int {
	force_cast_input := ufuncimpl.Flags&_NPY_METH_FORCE_CAST_INPUTS != 0
	nin := ufuncimpl.Nin
	nop := nin + ufuncimpl.Nout

	for i := 0; i < nop; i++ {
		/*
		 * If the dtype doesn't match, or the array isn't aligned,
		 * indicate that the trivial loop can't be done.
		 */
		if op[i] == nil {
			continue
		}
		must_copy := !PyArray_ISALIGNED(op[i])

		if dtypes[i] != PyArray_DESCR(op[i]) {
			var view_offset npy_intp
			is_safe := PyArray_SafeCast(ts,
				PyArray_DESCR(op[i]), dtypes[i], &view_offset, casting, false)
			if is_safe < 0 && vm.PyErr_Occurred(ts) != nil {
				/* A proper error during a cast check, should be rare */
				return -1
			}
			if view_offset != 0 {
				/* NOTE: Could possibly implement non-zero view offsets */
				must_copy = true
			}

			if force_cast_input && i < nin {
				/*
				 * ArrayMethod flagged to ignore casting (logical funcs
				 * can  force cast to bool)
				 */
			} else if is_safe != 1 {
				return 0 /* there was a cast error or cast is not safe enough */
			}
		}
		if must_copy {
			/*
			 * If op[j] is a scalar or small one dimensional
			 * array input, make a copy to keep the opportunity
			 * for a trivial loop.  Outputs are not copied here.
			 */
			if i < nin && (PyArray_NDIM(op[i]) == 0 ||
				(PyArray_NDIM(op[i]) == 1 && PyArray_DIM(op[i], 0) <= buffersize)) {
				tmp := PyArray_CastToType(ts, op[i], dtypes[i], false)
				if tmp == nil {
					return -1
				}
				op[i] = tmp
			} else {
				return 0
			}
		}
	}

	return 1
}

// try_trivial_single_output_loop checks whether a trivial loop is
// possible and calls the innerloop if it is. Returns -2 if a trivial loop
// is not possible, 0 on success and -1 on error.
func try_trivial_single_output_loop(ts *vm.ThreadState, context *PyArrayMethod_Context,
	op []*PyArrayObject, order NPY_ORDER, errormask int) int {
	nin := context.Method.Nin
	nop := nin + 1

	/* The order of all N-D contiguous operands, can be fixed by `order` */
	operation_order := 0
	if order == NPY_CORDER {
		operation_order = NPY_ARRAY_C_CONTIGUOUS
	} else if order == NPY_FORTRANORDER {
		operation_order = NPY_ARRAY_F_CONTIGUOUS
	}

	operation_ndim := 0
	var operation_shape []npy_intp
	fixed_strides := make([]npy_intp, nop)

	for iop := 0; iop < nop; iop++ {
		if op[iop] == nil {
			/* The out argument may be NULL (and only that one); fill later */
			continue
		}

		op_ndim := PyArray_NDIM(op[iop])

		/* Special case 0-D since we can handle broadcasting using a 0-stride */
		if op_ndim == 0 && iop < nin {
			fixed_strides[iop] = 0
			continue
		}

		/* First non 0-D op: fix dimensions, shape (order is fixed later) */
		if operation_ndim == 0 {
			operation_ndim = op_ndim
			operation_shape = PyArray_SHAPE(op[iop])
		} else if op_ndim != operation_ndim {
			return -2 /* dimension mismatch (except 0-d input ops) */
		} else if !PyArray_CompareLists(operation_shape, PyArray_DIMS(op[iop]), op_ndim) {
			return -2 /* shape mismatch */
		}

		if op_ndim == 1 {
			fixed_strides[iop] = PyArray_STRIDES(op[iop])[0]
		} else {
			fixed_strides[iop] = PyArray_ITEMSIZE(op[iop]) /* contiguous */

			/* This op must match the operation order (and be contiguous) */
			op_order := PyArray_FLAGS(op[iop]) & (NPY_ARRAY_C_CONTIGUOUS | NPY_ARRAY_F_CONTIGUOUS)
			if op_order == 0 {
				return -2 /* N-dimensional op must be contiguous */
			} else if operation_order == 0 {
				operation_order = op_order /* op fixes order */
			} else if operation_order != op_order {
				return -2
			}
		}
	}

	if op[nin] == nil {
		fortran := 0
		if operation_order == NPY_ARRAY_F_CONTIGUOUS {
			fortran = 1
		}
		out := PyArray_NewFromDescr(ts, &PyArray_Type,
			context.Descriptors[nin], operation_ndim, operation_shape,
			nil, nullptr, fortran, vm.NULL)
		if out.IsNULL() {
			return -1
		}
		op[nin] = vm.ObjectOf[PyArrayObject](out)
		/*
		 * PyArray_NewFromDescr may replace the descriptor by calling
		 * `finalize_descr`.  The loop must use the replacement because it may
		 * own state referenced by the output data.
		 */
		if NPY_DT_SLOTS(NPY_DTYPE(context.Descriptors[nin])).FinalizeDescr != nil {
			allocated_descrs := make([]*PyArray_Descr, nop)
			copy(allocated_descrs, context.Descriptors)
			allocated_descrs[nin] = PyArray_DESCR(op[nin])
			allocated_context := *context
			allocated_context.Descriptors = allocated_descrs
			context = &allocated_context
		}
		fixed_strides[nin] = npy_intp(context.Descriptors[nin].Elsize)
	} else {
		/* If any input overlaps with the output, we use the full path. */
		for iop := 0; iop < nin; iop++ {
			if !PyArray_EQUIVALENTLY_ITERABLE_OVERLAP_OK(
				op[iop], op[nin],
				PyArray_TRIVIALLY_ITERABLE_OP_READ,
				PyArray_TRIVIALLY_ITERABLE_OP_NOREAD) {
				return -2
			}
		}
		/* Check self-overlap (non 1-D are contiguous, perfect overlap is OK) */
		if operation_ndim == 1 &&
			PyArray_STRIDES(op[nin])[0] < PyArray_ITEMSIZE(op[nin]) &&
			PyArray_STRIDES(op[nin])[0] != 0 {
			return -2
		}
	}

	/*
	 * We can use the trivial (single inner-loop call) optimization
	 * and `fixed_strides` holds the strides for that call.
	 */
	data := make([]dataptr, nop)
	count := PyArray_MultiplyList(operation_shape, operation_ndim)
	if count == 0 {
		/* Nothing to do */
		return 0
	}

	var strided_loop PyArrayMethod_StridedLoop
	var auxdata NpyAuxData
	var flags NPY_ARRAYMETHOD_FLAGS
	if context.Method.GetStridedLoop(ts, context,
		1, 0, fixed_strides,
		&strided_loop, &auxdata, &flags) < 0 {
		return -1
	}
	for iop := 0; iop < nop; iop++ {
		data[iop] = PyArray_BYTES(op[iop])
	}

	var barrier fpstatus.Barrier
	defer barrier.Release()
	if flags&NPY_METH_NO_FLOATINGPOINT_ERRORS == 0 {
		fpstatus.ClearFloatstatusBarrier(&barrier)
	}

	var threads npyThreads
	if flags&NPY_METH_REQUIRES_PYAPI == 0 {
		threads.beginThresholded(ts, count)
	}
	res := strided_loop(ts, context, data, []npy_intp{count}, fixed_strides, auxdata)
	threads.end()
	NPY_AUXDATA_FREE(auxdata)

	/*
	 * An error should only be possible if `res != 0` is already set.
	 * But this is not strictly correct for old-style ufuncs (e.g. `power`
	 * released the GIL but manually set an Exception).
	 */
	if vm.PyErr_Occurred(ts) != nil {
		res = -1
	}

	if res == 0 && flags&NPY_METH_NO_FLOATINGPOINT_ERRORS == 0 {
		/* NOTE: We could check float errors even when `res < 0` */
		name := ufunc_get_name_cstr(vm.ObjectOf[PyUFuncObject](context.Caller))
		res = _check_ufunc_fperr(ts, errormask, name, &barrier)
	}
	barrier.Release()
	return res
}

// validate_casting checks casting.
func validate_casting(ts *vm.ThreadState, method *PyArrayMethodObject, ufunc *PyUFuncObject,
	ops []*PyArrayObject, descriptors []*PyArray_Descr, casting NPY_CASTING) int {
	if isWrappedLegacyResolve(method) {
		/*
		 * In this case the legacy type resolution was definitely called
		 * and we do not need to check (astropy/pyerfa relied on this).
		 */
		return 0
	}
	if method.Flags&_NPY_METH_FORCE_CAST_INPUTS != 0 {
		if PyUFunc_ValidateOutCasting(ts, ufunc, casting, ops, descriptors) < 0 {
			return -1
		}
	} else {
		if PyUFunc_ValidateCasting(ts, ufunc, casting, ops, descriptors) < 0 {
			return -1
		}
	}
	return 0
}

// isWrappedLegacyResolve is `method->resolve_descriptors ==
// &wrapped_legacy_resolve_descriptors`. orochi: Go funcs are compared
// by their code pointers.
func isWrappedLegacyResolve(method *PyArrayMethodObject) bool {
	return method.ResolveDescriptors != nil &&
		reflect.ValueOf(method.ResolveDescriptors).Pointer() ==
			reflect.ValueOf(PyArrayMethod_ResolveDescriptors(wrapped_legacy_resolve_descriptors)).Pointer()
}

const (
	NPY_UFUNC_DEFAULT_INPUT_FLAGS = NPY_ITER_READONLY |
		NPY_ITER_ALIGNED |
		NPY_ITER_OVERLAP_ASSUME_ELEMENTWISE

	NPY_UFUNC_DEFAULT_OUTPUT_FLAGS = NPY_ITER_ALIGNED |
		NPY_ITER_ALLOCATE |
		NPY_ITER_NO_BROADCAST |
		NPY_ITER_NO_SUBTYPE |
		NPY_ITER_OVERLAP_ASSUME_ELEMENTWISE
)

func _ufunc_setup_flags(ufunc *PyUFuncObject, op_in_flags, op_out_flags uint32, op_flags []uint32) {
	nin := ufunc.Nin
	nout := ufunc.Nout
	nop := nin + nout

	/* Set up the flags */
	for i := 0; i < nin; i++ {
		op_flags[i] = ufunc.OpFlags[i] | op_in_flags
		/*
		 * If READWRITE flag has been set for this operand,
		 * then clear default READONLY flag
		 */
		if op_flags[i]&(NPY_ITER_READWRITE|NPY_ITER_WRITEONLY) != 0 {
			op_flags[i] &^= NPY_ITER_READONLY
		}
	}
	for i := nin; i < nop; i++ {
		if ufunc.OpFlags[i] != 0 {
			op_flags[i] = ufunc.OpFlags[i]
		} else {
			op_flags[i] = op_out_flags
		}
	}
}

// PyUFunc_GenericFunctionInternal does the final preparations and calls
// the inner loop of a (non-generalized) ufunc.
func PyUFunc_GenericFunctionInternal(ts *vm.ThreadState, ufunc *PyUFuncObject,
	ufuncimpl *PyArrayMethodObject, operation_descrs []*PyArray_Descr,
	op []*PyArrayObject, casting NPY_CASTING, order NPY_ORDER,
	wheremask *PyArrayObject) int {
	nin, nout := ufunc.Nin, ufunc.Nout
	nop := nin + nout
	op_flags := make([]uint32, nop+1) // orochi: C uses NPY_MAXARGS on the stack

	/* These parameters come from a TLS global */
	buffersize, errormask := 0, 0

	/* Get the buffersize and errormask */
	if _get_bufsize_errmask(ts, &buffersize, &errormask) < 0 {
		return -1
	}

	var default_op_out_flags uint32
	if wheremask != nil {
		/* Set up the flags. */
		default_op_out_flags = NPY_ITER_NO_SUBTYPE |
			NPY_ITER_WRITEMASKED |
			NPY_UFUNC_DEFAULT_OUTPUT_FLAGS
		_ufunc_setup_flags(ufunc, NPY_UFUNC_DEFAULT_INPUT_FLAGS,
			default_op_out_flags, op_flags)
	} else {
		/* Set up the flags. */
		default_op_out_flags = NPY_ITER_WRITEONLY |
			NPY_UFUNC_DEFAULT_OUTPUT_FLAGS
		_ufunc_setup_flags(ufunc, NPY_UFUNC_DEFAULT_INPUT_FLAGS,
			default_op_out_flags, op_flags)
	}

	/* Final preparation of the arraymethod call */
	context := PyArrayMethod_Context{Descriptors: operation_descrs[:nop]}
	context.Caller = vm.ValueOf(ufunc)
	context.Method = ufuncimpl

	/* Do the ufunc loop */
	if wheremask != nil {
		if nop+1 > NPY_MAXARGS {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError,
				"Too many operands when including where= parameter")
			return -1
		}
		op[nop] = wheremask
		operation_descrs[nop] = nil

		return execute_ufunc_loop(ts, &context, true,
			op, order, npy_intp(buffersize), casting,
			op_flags, errormask)
	}

	/*
	 * This checks whether a trivial loop is ok, making copies of
	 * scalar and one dimensional operands if that should help.
	 */
	trivial_ok := check_for_trivial_loop(ts, ufuncimpl,
		op, operation_descrs, casting, npy_intp(buffersize))
	if trivial_ok < 0 {
		return -1
	}
	if trivial_ok != 0 && context.Method.Nout == 1 {
		/* Try to handle everything without using the (heavy) iterator */
		retval := try_trivial_single_output_loop(ts, &context, op, order, errormask)
		if retval != -2 {
			return retval
		}
	}

	return execute_ufunc_loop(ts, &context, false,
		op, order, npy_intp(buffersize), casting, op_flags, errormask)
}

// resolve_descriptors finds the correct descriptors for the operation.
func resolve_descriptors(ts *vm.ThreadState, nop int,
	ufunc *PyUFuncObject, ufuncimpl *PyArrayMethodObject,
	operands []*PyArrayObject, dtypes []*PyArray_Descr,
	signature []*PyArray_DTypeMeta, original_DTypes []*PyArray_DTypeMeta,
	inputs_tup vm.Value, casting NPY_CASTING) int {
	var safety NPY_CASTING
	original_descrs := make([]*PyArray_Descr, nop)

	if ufuncimpl.ResolveDescriptorsWithScalars != nil {
		/*
		 * Allow a somewhat more powerful approach which:
		 * 1. Has access to scalars (currently only ever Python ones)
		 * 2. Can in principle customize `PyArray_CastDescrToDType()`
		 *    (also because we want to avoid calling it for the scalars).
		 */
		nin := ufunc.Nin
		input_scalars := make([]vm.Value, nop)
		for i := 0; i < nop; i++ {
			if operands[i] == nil {
				original_descrs[i] = nil
			} else {
				/* For abstract DTypes, we might want to change what this is */
				original_descrs[i] = PyArray_DTYPE(operands[i])
			}
			/*
			 * Check whether something is a scalar of the given type.
			 * We leave it to resolve_descriptors_with_scalars to deal
			 * with, e.g., only doing something special for python scalars.
			 */
			if i < nin && !inputs_tup.IsNULL() {
				input := tupItem(inputs_tup, i)
				if signature[i].ScalarType == vm.Py_TYPE(input) {
					input_scalars[i] = input
				}
			}
		}

		view_offset := NPY_MIN_INTP /* currently ignored */
		safety = ufuncimpl.ResolveDescriptorsWithScalars(ts,
			ufuncimpl, signature, original_descrs, input_scalars,
			dtypes, &view_offset)

		/* For scalars, replace the operand if needed (scalars can't be out) */
		for i := 0; i < nin; i++ {
			if PyArray_FLAGS(operands[i])&NPY_ARRAY_WAS_PYTHON_LITERAL != 0 {
				/* `resolve_descriptors_with_scalars` decides the descr */
				if npy_update_operand_for_scalar(ts,
					&operands[i], input_scalars[i], dtypes[i],
					/* ignore cast safety for this op (resolvers job) */
					NPY_SAFE_CASTING) < 0 {
					return -1
				}
			}
		}
		goto check_safety
	}

	for i := 0; i < nop; i++ {
		if operands[i] == nil {
			original_descrs[i] = nil
			continue
		}
		descr := PyArray_DTYPE(operands[i])

		/*
		 * If we are working with Python literals/scalars, deal with them.
		 * If needed, we create new array with the right descriptor.
		 */
		if PyArray_FLAGS(operands[i])&NPY_ARRAY_WAS_PYTHON_LITERAL != 0 {
			var input vm.Value
			if !inputs_tup.IsNULL() {
				input = tupItem(inputs_tup, i)
			}

			new_descr := npy_find_descr_for_scalar(ts,
				input, descr, original_DTypes[i], signature[i])
			if new_descr == nil {
				return -1
			}
			res := npy_update_operand_for_scalar(ts,
				&operands[i], input, new_descr, casting)
			if res < 0 {
				return -1
			}

			/* Descriptor may have been modified along the way */
			descr = PyArray_DESCR(operands[i])
		}

		/*
		 * The dtype may mismatch the signature, in which case we need
		 * to make it fit before calling the resolution.
		 */
		original_descrs[i] = PyArray_CastDescrToDType(ts, descr, signature[i])
		if original_descrs[i] == nil {
			return -1
		}
	}

	if !isWrappedLegacyResolve(ufuncimpl) {
		/* The default: use the `ufuncimpl` as nature intended it */
		view_offset := NPY_MIN_INTP /* currently ignored */

		safety = ufuncimpl.ResolveDescriptors(ts, ufuncimpl,
			signature, original_descrs, dtypes, &view_offset)
		goto check_safety
	} else {
		/*
		 * Fall-back to legacy resolver using `operands`, used exclusively
		 * for datetime64/timedelta64 and custom ufuncs (in pyerfa/astropy).
		 */
		return ufunc.TypeResolver(ts, ufunc, casting, operands, vm.NULL, dtypes)
	}

check_safety:
	if safety < 0 {
		return -1
	}
	if PyArray_MinCastSafety(safety, casting) != casting {
		/* TODO: Currently impossible to reach (specialized unsafe loop) */
		vm.PyErr_Format(ts, vm.PyExc_TypeError,
			"The ufunc implementation for %s with the given dtype "+
				"signature is not possible under the casting rule %s",
			ufunc_get_name_cstr(ufunc), npy_casting_to_string(casting))
		return -1
	}
	return 0
}

// PyArray_Return returns a 0-d array as a scalar (scalarapi.c).
func PyArray_Return(ts *vm.ThreadState, mp *PyArrayObject) vm.Value {
	if mp == nil {
		return vm.NULL
	}
	if vm.PyErr_Occurred(ts) != nil {
		return vm.NULL
	}
	if PyArray_NDIM(mp) == 0 {
		return PyArray_Scalar(ts, PyArray_DATA(mp), PyArray_DESCR(mp), arrayValue(mp))
	}
	return arrayValue(mp)
}

// npy_find_array_wrap finds the __array_wrap__ of the inputs
// (arraywrap.c).
func npy_find_array_wrap(ts *vm.ThreadState, inputs []vm.Value, out_wrap, out_wrap_type *vm.Value) int {
	var wrap, wrap_type vm.Value
	priority := math.Inf(-1) /* -NPY_INFINITY */

	/*
	 * Iterate through all inputs taking the first one with the highest
	 * priority (or the first one that defines __array_wrap__).
	 */
	for _, obj := range inputs {
		if PyArray_CheckExact(obj) {
			if priority < NPY_PRIORITY {
				wrap = vm.Py_None
				priority = NPY_PRIORITY
			}
		} else if PyArray_IsAnyScalar(obj) {
			if priority < NPY_SCALAR_PRIORITY {
				wrap = vm.Py_None
				priority = NPY_SCALAR_PRIORITY
			}
		} else {
			var new_wrap vm.Value
			if PyArray_LookupSpecial_OnInstance(ts, obj, npy_state(ts).Str.array_wrap, &new_wrap) < 0 {
				return -1
			} else if new_wrap.IsNULL() {
				continue
			}
			curr_priority := PyArray_GetPriority(ts, obj, NPY_PRIORITY)
			if wrap.IsNULL() || priority < curr_priority ||
				/* Prefer subclasses `__array_wrap__`: */
				(curr_priority == NPY_PRIORITY && vm.Is(wrap, vm.Py_None)) {
				wrap = new_wrap
				wrap_type = vm.TypeValue(vm.Py_TYPE(obj))
				priority = curr_priority
			}
		}
	}
	if wrap.IsNULL() {
		wrap = vm.Py_None
	}
	if wrap_type.IsNULL() {
		wrap_type = vm.TypeValue(&PyArray_Type)
	}
	*out_wrap = wrap
	*out_wrap_type = wrap_type
	return 0
}

// NPY_SCALAR_PRIORITY is the __array_priority__ of scalars (ndarraytypes.h).
const NPY_SCALAR_PRIORITY = -1000000.0

// NpyUFuncContext is the ufunc call an __array_wrap__ is called for
// (arraywrap.h).
type NpyUFuncContext struct {
	ufunc, in, out vm.Value
	out_i          int
}

// _get_wrap_prepare_args returns the inputs and outputs of the call.
func _get_wrap_prepare_args(ts *vm.ThreadState, context *NpyUFuncContext) vm.Value {
	if context.out.IsNULL() {
		return context.in
	}
	return vm.PySequence_Concat(ts, context.in, context.out)
}

// npy_apply_wrap applies the array wrapping to a result array
// (arraywrap.c).
//
// obj is the object (should be an array) to wrap. original_out is
// NULL/None (both valid) or an object whose wrapping method is always
// used/preferred: for an `out=` argument we always trigger its own
// wrapping method. wrap is the array wrap function to call, and
// wrap_type the type belonging to it: when it matches, wrapping may be
// short-cut. context is the ufunc context or nil, only used by normal
// ufunc calls. return_scalar says whether to prefer a scalar return
// (ignored when original_out is passed, as an `out` argument is never
// scalar). If force_wrap, the wrap is always called (for subclasses),
// because the ufunc would have mutated the content.
func npy_apply_wrap(ts *vm.ThreadState, obj vm.Value, original_out vm.Value,
	wrap, wrap_type vm.Value, context *NpyUFuncContext, return_scalar, force_wrap bool) vm.Value {
	/* If provided, we prefer the actual out objects wrap: */
	if !original_out.IsNULL() && !vm.Is(original_out, vm.Py_None) {
		/*
		 * If an original output object was passed, wrapping shouldn't
		 * change it.  In particular, it doesn't make sense to convert to
		 * scalar.  So replace the passed in wrap and wrap_type.
		 */
		return_scalar = false

		if PyArray_CheckExact(original_out) {
			/* Replace passed wrap/wrap_type (borrowed refs) with default. */
			wrap = vm.Py_None
			wrap_type = vm.TypeValue(&PyArray_Type)
		} else {
			/* Replace passed wrap/wrap_type (borrowed refs) with new_wrap/type. */
			var new_wrap vm.Value
			if PyArray_LookupSpecial_OnInstance(ts,
				original_out, npy_state(ts).Str.array_wrap, &new_wrap) < 0 {
				return vm.NULL
			} else if !new_wrap.IsNULL() {
				wrap = new_wrap
				wrap_type = vm.TypeValue(vm.Py_TYPE(original_out))
			}
		}
	}

	/*
	 * If the result is the same type as the wrapping (and there is no
	 * `original_out`, when we should be wrapping `self` probably)
	 * we can skip wrapping, unless we need the scalar return.
	 */
	if !return_scalar && !force_wrap && vm.Is(vm.TypeValue(vm.Py_TYPE(obj)), wrap_type) {
		return obj
	}

	if vm.Is(wrap, vm.Py_None) {
		if return_scalar {
			/*
			 * Use PyArray_Return to convert to scalar when necessary
			 * (PyArray_Return actually checks for non-arrays).
			 */
			return PyArray_Return(ts, vm.ObjectOf[PyArrayObject](obj))
		}
		return obj
	}

	/*
	 * We have to call array-wrap.  In some branches, input might be non-array.
	 * (We should try to phase all of these out, though!)
	 */
	var py_context vm.Value
	if context == nil {
		py_context = vm.Py_None
	} else {
		/* Call the method with appropriate context */
		args_tup := _get_wrap_prepare_args(ts, context)
		if args_tup.IsNULL() {
			return vm.NULL
		}
		py_context = vm.PyTuple_Pack(context.ufunc, args_tup, vm.PyLong_FromLong(int64(context.out_i)))
	}

	var arr vm.Value
	if PyArray_Check(obj) {
		arr = obj
	} else {
		/*
		 * TODO: Ideally, we never end up in this branch!  But when we use
		 *       this from Python and NumPy's (current) habit of converting
		 *       0-d arrays to scalars means that it would be odd to convert
		 *       back to an array in python when we may not need to wrap.
		 */
		arr = PyArray_FromAny(ts, obj, nil, 0, 0, 0, vm.NULL)
		if arr.IsNULL() {
			return vm.NULL
		}
	}

	rs := vm.Py_False
	if return_scalar && PyArray_NDIM(asArray(arr)) == 0 {
		rs = vm.Py_True
	}
	res := vm.PyObject_CallFunctionObjArgs(ts, wrap, arr, py_context, rs)
	if !res.IsNULL() {
		return res
	} else if !vm.PyErr_ExceptionMatches(ts, vm.PyExc_TypeError) {
		return vm.NULL
	}

	/*
	 * Retry without passing return_scalar.  If that succeeds give a
	 * Deprecation warning.
	 * When context is None, there is no reason to try this, though.
	 */
	var err vm.Value
	if !vm.Is(py_context, vm.Py_None) {
		err = vm.PyErr_GetRaisedException(ts)
		res = vm.PyObject_CallFunctionObjArgs(ts, wrap, arr, py_context)
		if res.IsNULL() {
			if !vm.PyErr_ExceptionMatches(ts, vm.PyExc_TypeError) {
				return vm.NULL
			}
		}
	}

	if res.IsNULL() {
		/*
		 * Retry without passing context and return_scalar parameters.
		 * If that succeeds, we give a DeprecationWarning.
		 */
		err = vm.PyErr_GetRaisedException(ts)
		res = vm.PyObject_CallFunctionObjArgs(ts, wrap, arr)
		if res.IsNULL() {
			return vm.NULL
		}
	}

	/* deprecation_warning: */
	/* If we reach here, the original error is still stored. */
	/* Deprecated 2024-01-17, NumPy 2.0 */
	if vm.PyErr_WarnEx(ts, vm.PyExc_DeprecationWarning,
		"__array_wrap__ must accept context and return_scalar arguments "+
			"(positionally) in the future. (Deprecated NumPy 2.0)", 1) < 0 {
		npy_PyErr_ChainExceptionsCause(ts, err)
		return vm.NULL
	}
	return res
}

// npy_apply_wrap_simple calls arr_of_subclass.__array_wrap__(towrap), in
// order to make towrap have the same ndarray subclass as
// arr_of_subclass. towrap should be a base-class ndarray.
func npy_apply_wrap_simple(ts *vm.ThreadState, arr_of_subclass, towrap *PyArrayObject) vm.Value {
	/*
	 * Same as apply-wrap, but when there is only a single other array we
	 * can  `original_out` and not worry about passing a useful wrap.
	 */
	return npy_apply_wrap(ts,
		arrayValue(towrap), arrayValue(arr_of_subclass), vm.Py_None, vm.NULL,
		nil, false, true)
}

// replace_with_wrapped_result_and_return wraps all outputs and returns
// the result.
func replace_with_wrapped_result_and_return(ts *vm.ThreadState, ufunc *PyUFuncObject,
	full_args ufunc_full_args, subok bool,
	result_arrays []*PyArrayObject, return_scalar bool) vm.Value {
	var wrap, wrap_type vm.Value
	if !subok {
		/* subok=False ignores input wrapping (but not output) */
		wrap = vm.Py_None
		wrap_type = vm.TypeValue(&PyArray_Type)
	} else if npy_find_array_wrap(ts, vm.ObjectOf[vm.TupleObject](full_args.in).ObItem[:ufunc.Nin],
		&wrap, &wrap_type) < 0 {
		return vm.NULL
	}

	/* wrap outputs */
	context := NpyUFuncContext{
		ufunc: vm.ValueOf(ufunc),
		in:    full_args.in, out: full_args.out}

	var items []vm.Value
	for out_i := 0; out_i < ufunc.Nout; out_i++ {
		context.out_i = out_i
		var original_out vm.Value
		if !full_args.out.IsNULL() {
			original_out = tupItem(full_args.out, out_i)
		}

		ret_i := npy_apply_wrap(ts,
			arrayValue(result_arrays[out_i]), original_out, wrap, wrap_type,
			/* Always try to return a scalar right now: */
			&context, PyArray_NDIM(result_arrays[out_i]) == 0 && return_scalar, true)
		result_arrays[out_i] = nil
		if ret_i.IsNULL() {
			return vm.NULL
		}
		/* When we are not returning a tuple, this is the result: */
		if ufunc.Nout == 1 {
			return ret_i
		}
		items = append(items, ret_i)
	}
	return vm.PyTuple_Pack(items...)
}

// _is_basic_python_type reports whether tp is a builtin type that never
// defines __array_ufunc__ (binop_override.h).
func _is_basic_python_type(tp *vm.TypeObject) bool {
	return tp == vm.Py_TYPE(vm.Py_None) ||
		tp == &vm.PyBool_Type ||
		tp == &vm.PyLong_Type ||
		tp == &vm.PyFloat_Type ||
		tp == &vm.PyComplex_Type ||
		tp == &vm.PyList_Type ||
		tp == &vm.PyTuple_Type ||
		tp == &vm.PyDict_Type ||
		tp == &vm.PySet_Type ||
		tp == &vm.PyFrozenSet_Type ||
		tp == &vm.PyUnicode_Type ||
		tp == &vm.PyBytes_Type ||
		tp == &vm.PySlice_Type ||
		tp == vm.Py_TYPE(vm.Py_Ellipsis) ||
		tp == vm.Py_TYPE(vm.Py_NotImplemented)
}

// ufunc_generic_fastcall is ufunc.__call__ (and ufunc.outer).
func ufunc_generic_fastcall(ts *vm.ThreadState, ufunc *PyUFuncObject,
	args []vm.Value, len_args int, kwnames *vm.TupleObject, outer bool) vm.Value {
	nin, nout, nop := ufunc.Nin, ufunc.Nout, ufunc.Nargs

	/* All following variables are cleared in the `fail` error path */
	var full_args ufunc_full_args
	var wheremask *PyArrayObject

	/*
	 * Scratch space for operands, dtypes, etc.  Note that operands and
	 * operation_descrs may hold an entry for the wheremask.
	 */
	signature := make([]*PyArray_DTypeMeta, nop)
	operands := make([]*PyArrayObject, nop+1)
	operand_DTypes := make([]*PyArray_DTypeMeta, nop)
	operation_descrs := make([]*PyArray_Descr, nop+1)

	/*
	 * Note that the input (and possibly output) arguments are passed in as
	 * positional arguments. We extract these first and check for `out`
	 * passed by keyword later.
	 * Outputs and inputs are stored in `full_args.in` and `full_args.out`
	 * as tuples (or NULL when no outputs are passed).
	 */

	/* Check number of arguments */
	if len_args < nin || len_args > nop {
		verb := "were"
		if len_args == 1 {
			verb = "was"
		}
		vm.PyErr_Format(ts, vm.PyExc_TypeError,
			"%s() takes from %d to %d positional arguments but "+
				"%d %s given",
			ufunc_get_name_cstr(ufunc), nin, nop, len_args, verb)
		return vm.NULL
	}

	if ufunc.CoreEnabled != 0 {
		return notTranslatedValue(ts, "PyUFunc_GeneralizedFunctionInternal")
	}

	/* Fetch input arguments. */
	full_args.in = vm.PyTuple_Pack(args[:ufunc.Nin]...)

	/*
	 * If there are more arguments, they define the out args. Otherwise
	 * full_args.out is NULL for now, and the `out` kwarg may still be passed.
	 */
	out_is_passed_by_position := len_args > nin
	if out_is_passed_by_position {
		all_none := true

		outs := make([]vm.Value, nout)
		for i := nin; i < nop; i++ {
			var tmp vm.Value
			if i < len_args {
				tmp = args[i]
				if vm.Is(tmp, vm.Py_Ellipsis) {
					vm.PyErr_SetString(ts, vm.PyExc_TypeError,
						"out=... is only allowed as a keyword argument.")
					return vm.NULL
				}
				if !vm.Is(tmp, vm.Py_None) {
					all_none = false
				}
			} else {
				tmp = vm.Py_None
			}
			outs[i-nin] = tmp
		}
		full_args.out = vm.PyTuple_Pack(outs...)
		/* Extra positional args but no keywords */
		/* DEPRECATED NumPy 2.4, 2025-08 */
		self := vm.ValueOf(ufunc)
		if vm.Is(self, n_ops(ts).maximum) || vm.Is(self, n_ops(ts).minimum) {
			if vm.PyErr_WarnEx(ts, vm.PyExc_DeprecationWarning,
				"Passing more than 2 positional arguments to np.maximum and np.minimum "+
					"is deprecated. If you meant to use the third argument as an output, "+
					"use the `out` keyword argument instead. If you hoped to work with "+
					"more than 2 inputs, combine them into a single array and get the extrema "+
					"for the relevant axis.", 1) < 0 {
				return vm.NULL
			}
		}
		if all_none {
			full_args.out = vm.NULL
		}
	} else {
		full_args.out = vm.NULL
	}

	/*
	 * We have now extracted (but not converted) the input arguments.
	 * To simplify overrides, extract all other arguments (as objects only)
	 */
	var out_obj, where_obj, keepdims_obj, casting_obj, order_obj vm.Value
	var subok_obj, signature_obj, sig_obj, dtype_obj vm.Value
	/* Typically, NumPy defaults to returning scalars for 0-D results */
	return_scalar := true

	/* Skip parsing if there are no keyword arguments, nothing left to do */
	if kwnames != nil {
		if ufunc.CoreEnabled == 0 {
			for i, k := range kwnames.ObItem {
				v := args[len_args+i]
				var slot *vm.Value
				switch vm.PyUnicode_AsUTF8(vm.ObjectOf[vm.StrObject](k)) {
				case "out":
					slot = &out_obj
				case "where":
					slot = &where_obj
				case "casting":
					slot = &casting_obj
				case "order":
					slot = &order_obj
				case "subok":
					slot = &subok_obj
				case "dtype":
					slot = &dtype_obj
				case "signature":
					slot = &signature_obj
				case "sig":
					slot = &sig_obj
				default:
					vm.PyErr_Format(ts, vm.PyExc_TypeError,
						"%s() got an unexpected keyword argument '%S'",
						ufunc.Name, k)
					return vm.NULL
				}
				*slot = v
			}
		} else {
			return notTranslatedValue(ts, "ufunc_generic_fastcall (generalized ufuncs)")
		}

		/* Handle `out` arguments passed by keyword */
		if !out_obj.IsNULL() {
			if out_is_passed_by_position {
				vm.PyErr_SetString(ts, vm.PyExc_TypeError,
					"cannot specify 'out' as both a "+
						"positional and keyword argument")
				return vm.NULL
			}
			if vm.Is(out_obj, vm.Py_Ellipsis) {
				return_scalar = false
			} else if _set_full_args_out(ts, nout, out_obj, &full_args) < 0 {
				return vm.NULL
			}
		}
		/*
		 * Only one of signature, sig, and dtype should be passed. If `sig`
		 * was passed, this puts it into `signature_obj` instead (these
		 * are borrowed references).
		 */
		if _check_and_copy_sig_to_signature(ts,
			sig_obj, signature_obj, dtype_obj, &signature_obj) < 0 {
			return vm.NULL
		}
	}

	method := "__call__"
	if outer {
		method = "outer"
	}
	/* We now have all the information required to check for Overrides */
	var override vm.Value
	if PyUFunc_CheckOverride(ts, ufunc, method,
		full_args.in, full_args.out, where_obj,
		args, len_args, kwnames, &override) != 0 {
		return vm.NULL
	} else if !override.IsNULL() {
		return override
	}

	/* Warn if "where" is used without "out", issue 29561 */
	if !where_obj.IsNULL() && !vm.Is(where_obj, vm.Py_True) &&
		full_args.out.IsNULL() && out_obj.IsNULL() {
		if vm.PyErr_WarnEx(ts, vm.PyExc_UserWarning,
			"'where' used without 'out', expect uninitialized memory in output. "+
				"If this is intentional, use out=None.", 1) < 0 {
			return vm.NULL
		}
	}

	if outer {
		/* Outer uses special preparation of inputs (expand dims) */
		new_in := prepare_input_arguments_for_outer(ts, full_args.in, ufunc)
		if new_in.IsNULL() {
			return vm.NULL
		}
		full_args.in = new_in
	}

	/*
	 * Parse the passed `dtype` or `signature` into an array containing
	 * PyArray_DTypeMeta and/or None.
	 */
	if _get_fixed_signature(ts, ufunc, dtype_obj, signature_obj, signature) < 0 {
		return vm.NULL
	}

	order := NPY_KEEPORDER
	casting := NPY_DEFAULT_ASSIGN_CASTING
	subok := true
	keepdims := -1 /* We need to know if it was passed */
	var force_legacy_promotion, promoting_pyscalars bool
	if convert_ufunc_arguments(ts, ufunc,
		/* extract operand related information: */
		full_args, operands,
		operand_DTypes,
		&force_legacy_promotion,
		&promoting_pyscalars,
		/* extract general information: */
		order_obj, &order,
		casting_obj, &casting,
		subok_obj, &subok,
		where_obj, &wheremask,
		keepdims_obj, &keepdims) < 0 {
		return vm.NULL
	}

	/*
	 * Note that part of the promotion is to the complete the signature
	 * (until here it only represents the fixed part and is usually NULLs).
	 *
	 * After promotion, we could push the following logic into the ArrayMethod
	 * in the future.  For now, we do it here.  The type resolution step can
	 * be shared between the ufunc and gufunc code.
	 */
	ufuncimpl := promote_and_get_ufuncimpl(ts, ufunc,
		operands, signature,
		operand_DTypes, force_legacy_promotion,
		promoting_pyscalars, false)
	if ufuncimpl == nil {
		return vm.NULL
	}

	/* Find the correct descriptors for the operation */
	if resolve_descriptors(ts, nop, ufunc, ufuncimpl,
		operands, operation_descrs, signature, operand_DTypes,
		full_args.in, casting) < 0 {
		return vm.NULL
	}

	/*
	 * Do the final preparations and call the inner-loop.
	 */
	if PyUFunc_GenericFunctionInternal(ts, ufunc, ufuncimpl,
		operation_descrs, operands, casting, order,
		wheremask) < 0 {
		return vm.NULL
	}

	/* The following steals the references to the outputs: */
	return replace_with_wrapped_result_and_return(ts, ufunc,
		full_args, subok, operands[nin:], return_scalar)
}

// ufunc_generic_vectorcall is the vectorcall of ufuncs.
func ufunc_generic_vectorcall(ts *vm.ThreadState, callable vm.Value, args []vm.Value, kwnames *vm.TupleObject) vm.Value {
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	return ufunc_generic_fastcall(ts, vm.ObjectOf[PyUFuncObject](callable), args, nargs, kwnames, false)
}

func ufunc_repr(ts *vm.ThreadState, op vm.Value) vm.Value {
	return vm.PyUnicode_FromFormat(ts, "<ufunc '%s'>", vm.ObjectOf[PyUFuncObject](op).Name)
}

/* The getters */

func ufunc_get_doc(ts *vm.ThreadState, op vm.Value, closure any) vm.Value {
	ufunc := vm.ObjectOf[PyUFuncObject](op)
	var doc vm.Value
	// If there is a __doc__ in the instance __dict__, use it.
	result := vm.PyDict_GetItemRef(ts, ufunc.Dict, npy_state(ts).Str.__doc__, &doc)
	if result == -1 {
		return vm.NULL
	} else if result == 1 {
		return doc
	}

	formatter := npy_import(ts, "numpy._core._internal", "_ufunc_doc_signature_formatter")
	if formatter.IsNULL() {
		return vm.NULL
	}

	/*
	 * Put docstring first or FindMethod finds it... could so some
	 * introspection on name and nin + nout to automate the first part
	 * of it the doc string shouldn't need the calling convention
	 */
	doc = vm.PyObject_CallOneArg(ts, formatter, op)
	if doc.IsNULL() {
		return vm.NULL
	}
	if ufunc.Doc != "" {
		doc = vm.PyUnicode_FromFormat(ts, "%S\n\n%s", doc, ufunc.Doc)
	}
	return doc
}

func ufunc_get_nin(ts *vm.ThreadState, op vm.Value, closure any) vm.Value {
	return vm.PyLong_FromLong(int64(vm.ObjectOf[PyUFuncObject](op).Nin))
}

func ufunc_get_nout(ts *vm.ThreadState, op vm.Value, closure any) vm.Value {
	return vm.PyLong_FromLong(int64(vm.ObjectOf[PyUFuncObject](op).Nout))
}

func ufunc_get_nargs(ts *vm.ThreadState, op vm.Value, closure any) vm.Value {
	return vm.PyLong_FromLong(int64(vm.ObjectOf[PyUFuncObject](op).Nargs))
}

func ufunc_get_ntypes(ts *vm.ThreadState, op vm.Value, closure any) vm.Value {
	return vm.PyLong_FromLong(int64(vm.ObjectOf[PyUFuncObject](op).Ntypes))
}

// typeLetters are the type characters of the builtin type numbers
// (NPY_*LTR). orochi: C's _typecharfromnum reads them from the
// descriptors, which are not all translated yet.
var typeLetters = [NPY_NTYPES_LEGACY]byte{
	'?', 'b', 'B', 'h', 'H', 'i', 'I', 'l', 'L', 'q', 'Q',
	'f', 'd', 'g', 'F', 'D', 'G', 'O', 'S', 'U', 'V', 'M', 'm', 'e',
}

func _typecharfromnum(num byte) byte { return typeLetters[num] }

func ufunc_get_types(ts *vm.ThreadState, op vm.Value, closure any) vm.Value {
	ufunc := vm.ObjectOf[PyUFuncObject](op)
	/* return a list with types grouped input->output */
	nt := ufunc.Ntypes
	ni := ufunc.Nin
	no := ufunc.Nout
	items := make([]vm.Value, nt)
	n := 0
	for k := 0; k < nt; k++ {
		t := make([]byte, 0, ni+no+2)
		for j := 0; j < ni; j++ {
			t = append(t, _typecharfromnum(ufunc.Types[n]))
			n++
		}
		t = append(t, '-', '>')
		for j := 0; j < no; j++ {
			t = append(t, _typecharfromnum(ufunc.Types[n]))
			n++
		}
		items[k] = vm.PyUnicode_FromString(string(t))
	}
	l := vm.PyList_New(len(items))
	copy(l.ObItem, items)
	return vm.ValueOf(l)
}

func ufunc_get_name(ts *vm.ThreadState, op vm.Value, closure any) vm.Value {
	return vm.PyUnicode_FromString(vm.ObjectOf[PyUFuncObject](op).Name)
}

func ufunc_get_identity(ts *vm.ThreadState, op vm.Value, closure any) vm.Value {
	var reorderable npy_bool
	return PyUFunc_GetDefaultIdentity(ts, vm.ObjectOf[PyUFuncObject](op), &reorderable)
}

func ufunc_get_signature(ts *vm.ThreadState, op vm.Value, closure any) vm.Value {
	ufunc := vm.ObjectOf[PyUFuncObject](op)
	if ufunc.CoreEnabled == 0 {
		return vm.Py_None
	}
	return vm.PyUnicode_FromString(ufunc.CoreSignature)
}

func initUFuncType() {
	PyUFunc_Type = vm.TypeObject{
		TpName:      "numpy.ufunc",
		TpBasicsize: 8 * 37,
		TpRepr:      ufunc_repr,
		TpStr:       ufunc_repr,
		TpCall:      ufunc_generic_vectorcall,
		TpFlags:     vm.Py_TPFLAGS_DEFAULT,
		TpMethods: []vm.PyMethodDef{
			{MlName: "reduce", MlMeth: vm.MethFastcallKw(ufunc_reduce), MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS},
			{MlName: "outer", MlMeth: vm.MethFastcallKw(ufunc_outer), MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS},
			{MlName: "resolve_dtypes", MlMeth: vm.MethFastcallKw(py_resolve_dtypes), MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS},
			{MlName: "_resolve_dtypes_and_context", MlMeth: vm.MethFastcallKw(py_resolve_dtypes_and_context), MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS},
			{MlName: "accumulate", MlMeth: vm.MethFastcallKw(ufunc_accumulate), MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS},
			{MlName: "reduceat", MlMeth: vm.MethFastcallKw(ufunc_reduceat), MlFlags: vm.METH_FASTCALL | vm.METH_KEYWORDS},
		},
		TpGetset: []vm.PyGetSetDef{
			{Name: "__doc__", Get: ufunc_get_doc},
			{Name: "nin", Get: ufunc_get_nin},
			{Name: "nout", Get: ufunc_get_nout},
			{Name: "nargs", Get: ufunc_get_nargs},
			{Name: "ntypes", Get: ufunc_get_ntypes},
			{Name: "types", Get: ufunc_get_types},
			{Name: "__name__", Get: ufunc_get_name},
			{Name: "identity", Get: ufunc_get_identity},
			{Name: "signature", Get: ufunc_get_signature},
		},
	}
	vm.SetLayout(&PyUFunc_Type, vm.LayoutOf[PyUFuncObject](0))
	vm.RegisterStaticType(&PyUFunc_Type)
}

// execute_ufunc_loop runs the ufunc loop through the iterator.
func execute_ufunc_loop(ts *vm.ThreadState, context *PyArrayMethod_Context, masked bool,
	op []*PyArrayObject, order NPY_ORDER, buffersize npy_intp,
	casting NPY_CASTING,
	op_flags []uint32, errormask int) int {
	ufunc := vm.ObjectOf[PyUFuncObject](context.Caller)
	nin, nout := context.Method.Nin, context.Method.Nout
	nop := nin + nout

	if validate_casting(ts, context.Method,
		ufunc, op, context.Descriptors, casting) < 0 {
		return -1
	}

	nmask := 0
	if masked {
		/*
		 * NOTE: In the masked version, we consider the output read-write,
		 *       this gives a best-effort of preserving the input, but does
		 *       not always work.  It could allow the operand to be copied
		 *       due to copy-if-overlap, but only if it was passed in.
		 */
		for i := nin; i < nop; i++ {
			if op[i] != nil {
				op_flags[i] |= NPY_ITER_READWRITE
			} else {
				op_flags[i] |= NPY_ITER_WRITEONLY
			}
		}
		op_flags[nop] = NPY_ITER_READONLY | NPY_ITER_ARRAYMASK /* mask */
		nmask = 1
	}

	iter_flags := ufunc.IterFlags |
		NPY_ITER_EXTERNAL_LOOP |
		NPY_ITER_REFS_OK |
		NPY_ITER_ZEROSIZE_OK |
		NPY_ITER_BUFFERED |
		NPY_ITER_GROWINNER |
		NPY_ITER_DELAY_BUFALLOC |
		NPY_ITER_COPY_IF_OVERLAP

	/*
	 * Allocate the iterator.  Because the types of the inputs
	 * were already checked, we use the casting rule 'unsafe' which
	 * is faster to calculate.
	 */
	iter := NpyIter_AdvancedNew(ts, nop+nmask, op[:nop+nmask],
		iter_flags,
		order, NPY_UNSAFE_CASTING,
		op_flags[:nop+nmask], context.Descriptors[:nop+nmask],
		-1, nil, nil, buffersize)
	if iter == nil {
		return -1
	}

	/* Set newly allocated arrays as outputs */
	op_it := NpyIter_GetOperandArray(iter)
	for i := 0; i < nout; i++ {
		if op[nin+i] == nil {
			op[nin+i] = op_it[nin+i]
		}
	}

	iter_context := *context
	iter_context.Descriptors = NpyIter_GetDescrArray(iter)
	context = &iter_context

	/* Only do the loop if the iteration size is non-zero */
	full_size := NpyIter_GetIterSize(iter)
	if full_size == 0 {
		if NpyIter_Deallocate(ts, iter) == 0 {
			return -1
		}
		return 0
	}

	/*
	 * Get the inner loop, with the possibility of specialization
	 * based on the fixed strides.
	 */
	var strided_loop PyArrayMethod_StridedLoop
	var auxdata NpyAuxData
	fixed_strides := make([]npy_intp, nop+nmask)
	NpyIter_GetInnerFixedStrideArray(iter, fixed_strides)
	var flags NPY_ARRAYMETHOD_FLAGS
	if masked {
		if PyArrayMethod_GetMaskedStridedLoop(ts, context,
			1, fixed_strides, &strided_loop, &auxdata, &flags) < 0 {
			NpyIter_Deallocate(ts, iter)
			return -1
		}
	} else {
		if context.Method.GetStridedLoop(ts, context,
			1, 0, fixed_strides, &strided_loop, &auxdata, &flags) < 0 {
			NpyIter_Deallocate(ts, iter)
			return -1
		}
	}

	/* Get the variables needed for the loop */
	iternext := NpyIter_GetIterNext(ts, iter, nil)
	if iternext == nil {
		NPY_AUXDATA_FREE(auxdata)
		NpyIter_Deallocate(ts, iter)
		return -1
	}
	dataptr := NpyIter_GetDataPtrArray(iter)
	strides := NpyIter_GetInnerStrideArray(iter)
	countptr := NpyIter_GetInnerLoopSizePtr(iter)

	flags = PyArrayMethod_COMBINED_FLAGS(flags, NpyIter_GetTransferFlags(iter))

	var barrier fpstatus.Barrier
	defer barrier.Release()
	if flags&NPY_METH_NO_FLOATINGPOINT_ERRORS == 0 {
		fpstatus.ClearFloatstatusBarrier(&barrier)
	}
	var threads npyThreads
	if flags&NPY_METH_REQUIRES_PYAPI == 0 {
		threads.beginThresholded(ts, full_size)
	}

	/* The reset may copy the first buffer chunk, which could cause FPEs */
	if NpyIter_Reset(ts, iter, nil) != NPY_SUCCEED {
		threads.end()
		barrier.Release()
		NPY_AUXDATA_FREE(auxdata)
		NpyIter_Deallocate(ts, iter)
		return -1
	}

	/* Execute the loop */
	var res int
	count := []npy_intp{0}
	for {
		count[0] = *countptr
		res = strided_loop(ts, context, dataptr, count, strides, auxdata)
		if !(res == 0 && iternext(ts, iter) != 0) {
			break
		}
	}

	threads.end()
	NPY_AUXDATA_FREE(auxdata)

	if res == 0 && flags&NPY_METH_NO_FLOATINGPOINT_ERRORS == 0 {
		/* NOTE: We could check float errors even when `res < 0` */
		name := ufunc_get_name_cstr(vm.ObjectOf[PyUFuncObject](context.Caller))
		res = _check_ufunc_fperr(ts, errormask, name, &barrier)
	}
	barrier.Release()

	if NpyIter_Deallocate(ts, iter) == 0 {
		return -1
	}
	return res
}

// npyThreads is NPY_BEGIN_THREADS_DEF: the thread state saved by
// NPY_BEGIN_THREADS_THRESHOLDED, restored by NPY_END_THREADS.
type npyThreads struct {
	save *vm.ThreadState
}

// beginThresholded is NPY_BEGIN_THREADS_THRESHOLDED(loop_size).
func (t *npyThreads) beginThresholded(ts *vm.ThreadState, loop_size npy_intp) {
	if loop_size > 500 {
		t.save = vm.PyEval_SaveThread(ts)
	}
}

// begin is NPY_BEGIN_THREADS.
func (t *npyThreads) begin(ts *vm.ThreadState) {
	t.save = vm.PyEval_SaveThread(ts)
}

// end is NPY_END_THREADS.
func (t *npyThreads) end() {
	if t.save != nil {
		vm.PyEval_RestoreThread(t.save)
		t.save = nil
	}
}

// _wheremask_converter converts the where= argument to a boolean array.
func _wheremask_converter(ts *vm.ThreadState, obj vm.Value, wheremask **PyArrayObject) int {
	/*
	 * Optimization: where=True is the same as no where argument.
	 * This lets us document True as the default.
	 */
	if vm.Is(obj, vm.Py_True) {
		return NPY_SUCCEED
	}
	dtype := PyArray_DescrFromType(ts, NPY_BOOL)
	if dtype == nil {
		return NPY_FAIL
	}
	res := PyArray_FromAny(ts, obj, dtype, 0, 0, 0, vm.NULL)
	if res.IsNULL() {
		return NPY_FAIL
	}
	*wheremask = asArray(res)
	return NPY_SUCCEED
}

// ufunc_outer is ufunc.outer.
func ufunc_outer(ts *vm.ThreadState, ufuncv vm.Value, args []vm.Value, kwnames *vm.TupleObject) vm.Value {
	ufunc := vm.ObjectOf[PyUFuncObject](ufuncv)
	len_args := len(args)
	if kwnames != nil {
		len_args -= len(kwnames.ObItem)
	}
	if ufunc.CoreEnabled != 0 {
		vm.PyErr_Format(ts, vm.PyExc_TypeError,
			"method outer is not allowed in ufunc with non-trivial"+
				" signature")
		return vm.NULL
	}

	if ufunc.Nin != 2 {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError,
			"outer product only supported "+
				"for binary functions")
		return vm.NULL
	}

	if len_args != 2 {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "exactly two arguments expected")
		return vm.NULL
	}

	return ufunc_generic_fastcall(ts, ufunc, args, len_args, kwnames, true)
}

// prepare_input_arguments_for_outer reshapes the two inputs of
// ufunc.outer so that they broadcast to the outer product.
func prepare_input_arguments_for_outer(ts *vm.ThreadState, args vm.Value, ufunc *PyUFuncObject) vm.Value {
	st := npy_state(ts)
	if st.Pydata.numpy_matrix.IsNULL() {
		// npy_cache_import_runtime
		st.Pydata.numpy_matrix = npy_import(ts, "numpy", "matrix")
		if st.Pydata.numpy_matrix.IsNULL() {
			return vm.NULL
		}
	}

	const matrix_deprecation_msg = "%s.outer() was passed a numpy matrix as %s argument. " +
		"Special handling of matrix is removed. Convert to a " +
		"ndarray via 'matrix.A' "

	tmp := tupItem(args, 0)

	var ap1 *PyArrayObject
	if r := vm.PyObject_IsInstance(ts, tmp, st.Pydata.numpy_matrix); r != 0 {
		// orochi: C treats an error of PyObject_IsInstance (-1) as true.
		vm.PyErr_Format(ts, vm.PyExc_TypeError,
			matrix_deprecation_msg, ufunc.Name, "first")
		return vm.NULL
	}
	ap1v := PyArray_FromAny(ts, tmp, nil, 0, 0, 0, vm.NULL)
	if ap1v.IsNULL() {
		return vm.NULL
	}
	ap1 = asArray(ap1v)

	tmp = tupItem(args, 1)
	if r := vm.PyObject_IsInstance(ts, tmp, st.Pydata.numpy_matrix); r != 0 {
		vm.PyErr_Format(ts, vm.PyExc_TypeError,
			matrix_deprecation_msg, ufunc.Name, "second")
		return vm.NULL
	}
	ap2v := PyArray_FromAny(ts, tmp, nil, 0, 0, 0, vm.NULL)
	if ap2v.IsNULL() {
		return vm.NULL
	}

	/* Construct new shape from ap1 and ap2 and then reshape */
	ap2 := asArray(ap2v)
	var newdims PyArray_Dims
	newdims.Len = PyArray_NDIM(ap1) + PyArray_NDIM(ap2)

	if newdims.Len > NPY_MAXDIMS {
		vm.PyErr_Format(ts, vm.PyExc_ValueError,
			"maximum supported dimension for an ndarray is %d, but "+
				"`%s.outer()` result would have %d.",
			NPY_MAXDIMS, ufunc.Name, newdims.Len)
		return vm.NULL
	}
	newshape := make([]npy_intp, newdims.Len)
	newdims.Ptr = newshape
	copy(newshape, PyArray_DIMS(ap1)[:PyArray_NDIM(ap1)])
	for i := PyArray_NDIM(ap1); i < newdims.Len; i++ {
		newshape[i] = 1
	}

	ap_newv := PyArray_Newshape(ts, ap1, &newdims, NPY_CORDER)
	if ap_newv.IsNULL() {
		return vm.NULL
	}
	ap_new := asArray(ap_newv)
	if PyArray_NDIM(ap_new) != newdims.Len ||
		!PyArray_CompareLists(PyArray_DIMS(ap_new), newshape, newdims.Len) {
		vm.PyErr_Format(ts, vm.PyExc_TypeError,
			"%s.outer() called with ndarray-subclass of type '%s' "+
				"which modified its shape after a reshape. `outer()` relies "+
				"on reshaping the inputs and is for example not supported for "+
				"the 'np.matrix' class (the usage of matrix is generally "+
				"discouraged). "+
				"To work around this issue, please convert the inputs to "+
				"numpy arrays.",
			ufunc.Name, vm.Py_TYPE(ap_newv).TpName)
		return vm.NULL
	}

	return vm.PyTuple_Pack(ap_newv, ap2v)
}

// PyArray_Newshape returns a new array with the new shape from the data
// in the old array, in the order order (shape.c).
func PyArray_Newshape(ts *vm.ThreadState, self *PyArrayObject, newdims *PyArray_Dims,
	order NPY_ORDER) vm.Value {
	return _reshape_with_copy_arg(ts, self, newdims, order, NPY_COPY_IF_NEEDED)
}

// PyArray_Empty creates an uninitialized array of descr (ctors.c).
func PyArray_Empty(ts *vm.ThreadState, nd int, dims []npy_intp, typ *PyArray_Descr, is_f_order int) vm.Value {
	var dt_info npy_dtype_info

	PyArray_ExtractDTypeAndDescriptor(typ, &dt_info.descr, &dt_info.dtype)

	return PyArray_Empty_int(ts,
		nd, dims, dt_info.descr, dt_info.dtype, is_f_order)
}

// PyArray_TupleFromItems makes a tuple of n items (common.h).
func PyArray_TupleFromItems(n int, items []vm.Value, make_null_none bool) vm.Value {
	tuple := vm.PyTuple_New(n)
	for i := 0; i < n; i++ {
		var tmp vm.Value
		if !make_null_none || !items[i].IsNULL() {
			tmp = items[i]
		} else {
			tmp = vm.Py_None
		}
		vm.PyTuple_SET_ITEM(tuple, i, tmp)
	}
	return vm.ValueOf(tuple)
}

// ufunc_call_info is the content of the context capsule of
// ufunc._resolve_dtypes_and_context (ufunc_object.h).
//
// orochi: strided_loop and auxdata are left out, as _get_strided_loop
// (their only user) is not translated.
type ufunc_call_info struct {
	context       *PyArrayMethod_Context
	_full_context PyArrayMethod_Context
}

/*
 * Python entry-point to ufunc promotion and dtype/descr resolution.
 *
 * This function does most of the work required to execute ufunc without
 * actually executing it.
 * This can be very useful for downstream libraries that reimplement NumPy
 * functionality, such as Numba or Dask.
 */
func py_resolve_dtypes_generic(ts *vm.ThreadState, ufuncv vm.Value, return_context bool,
	args []vm.Value, kwnames *vm.TupleObject) vm.Value {
	ufunc := vm.ObjectOf[PyUFuncObject](ufuncv)
	var descrs_tuple, signature_obj, casting_obj, reduction_obj vm.Value
	casting := NPY_DEFAULT_ASSIGN_CASTING
	reduction := false

	len_args := len(args)
	if kwnames != nil {
		len_args -= len(kwnames.ObItem)
	}
	if npy_parse_arguments(ts, "resolve_dtypes", args, len_args, kwnames, []npy_arg_spec{
		{"", nil, &descrs_tuple},
		{"$signature", nil, &signature_obj},
		{"$casting", func(ts *vm.ThreadState, obj vm.Value) bool {
			return PyArray_CastingConverter(ts, obj, &casting) != 0
		}, &casting_obj},
		{"$reduction", func(ts *vm.ThreadState, obj vm.Value) bool {
			return PyArray_BoolConverter(ts, obj, &reduction) != 0
		}, &reduction_obj},
	}) < 0 {
		return vm.NULL
	}

	if reduction && (ufunc.Nin != 2 || ufunc.Nout != 1) {
		vm.PyErr_SetString(ts, vm.PyExc_ValueError,
			"ufunc is not compatible with reduction operations.")
		return vm.NULL
	}

	/*
	 * Legacy type resolvers expect NumPy arrays as input.  Until NEP 50 is
	 * adopted, it is most convenient to ensure that we have an "array" object
	 * before calling the type promotion.  Eventually, this hack may be moved
	 * into the legacy type resolution code itself (probably after NumPy stops
	 * using legacy type resolution itself for the most part).
	 *
	 * We make the pretty safe assumptions here that:
	 * - Nobody will actually do anything with the array objects besides
	 *   checking the descriptor or calling CanCast.
	 * - No type resolver will cause weird paths that mess with our promotion
	 *   state (or mind us messing with it).
	 */
	var result, result_dtype_tuple vm.Value

	dummy_arrays := make([]*PyArrayObject, ufunc.Nargs)
	DTypes := make([]*PyArray_DTypeMeta, ufunc.Nargs)
	signature := make([]*PyArray_DTypeMeta, ufunc.Nargs)
	operation_descrs := make([]*PyArray_Descr, ufunc.Nargs)

	promoting_pyscalars := false

	if _get_fixed_signature(ts, ufunc, vm.NULL, signature_obj, signature) < 0 {
		return vm.NULL
	}

	if !vm.PyTuple_CheckExact(descrs_tuple) ||
		len(vm.ObjectOf[vm.TupleObject](descrs_tuple).ObItem) != ufunc.Nargs {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError,
			"resolve_dtypes: The dtypes must be a tuple of "+
				"`ufunc.nargs` length.")
		return vm.NULL
	}
	for i := 0; i < ufunc.Nargs; i++ {
		/*
		 * We create dummy arrays for now.  It should be OK to make this
		 * truly "dummy" (not even proper objects), but that is a hack better
		 * left for the legacy_type_resolution wrapper when NEP 50 is done.
		 */
		descr_obj := vm.ObjectOf[vm.TupleObject](descrs_tuple).ObItem[i]
		var descr *PyArray_Descr

		if PyArray_DescrCheck(descr_obj) {
			descr = asDescr(descr_obj)
			a := PyArray_NewFromDescr_int(ts,
				&PyArray_Type, descr, 0, nil, nil, nullptr,
				0, vm.NULL, vm.NULL, _NPY_ARRAY_ENSURE_DTYPE_IDENTITY)
			if a.IsNULL() {
				return vm.NULL
			}
			dummy_arrays[i] = asArray(a)
			DTypes[i] = NPY_DTYPE(descr)
		} else if vm.Is(descr_obj, vm.TypeValue(&vm.PyLong_Type)) {
			/* Explicitly allow int, float, and complex for the "weak" types. */
			descr = PyArray_DescrFromType(ts, NPY_INTP)
			a := PyArray_Empty(ts, 0, nil, descr, 0)
			if a.IsNULL() {
				return vm.NULL
			}
			dummy_arrays[i] = asArray(a)
			PyArray_ENABLEFLAGS(dummy_arrays[i], NPY_ARRAY_WAS_PYTHON_INT)
			DTypes[i] = &PyArray_PyLongDType
			promoting_pyscalars = true
		} else if vm.Is(descr_obj, vm.TypeValue(&vm.PyFloat_Type)) {
			descr = PyArray_DescrFromType(ts, NPY_DOUBLE)
			a := PyArray_Empty(ts, 0, nil, descr, 0)
			if a.IsNULL() {
				return vm.NULL
			}
			dummy_arrays[i] = asArray(a)
			PyArray_ENABLEFLAGS(dummy_arrays[i], NPY_ARRAY_WAS_PYTHON_FLOAT)
			DTypes[i] = &PyArray_PyFloatDType
			promoting_pyscalars = true
		} else if vm.Is(descr_obj, vm.TypeValue(&vm.PyComplex_Type)) {
			descr = PyArray_DescrFromType(ts, NPY_CDOUBLE)
			if descr == nil {
				return vm.NULL
			}
			a := PyArray_Empty(ts, 0, nil, descr, 0)
			if a.IsNULL() {
				return vm.NULL
			}
			dummy_arrays[i] = asArray(a)
			PyArray_ENABLEFLAGS(dummy_arrays[i], NPY_ARRAY_WAS_PYTHON_COMPLEX)
			DTypes[i] = &PyArray_PyComplexDType
			promoting_pyscalars = true
		} else if vm.Is(descr_obj, vm.Py_None) {
			if i < ufunc.Nin && !(reduction && i == 0) {
				vm.PyErr_SetString(ts, vm.PyExc_TypeError,
					"All input dtypes must be provided "+
						"(except the first one in reductions)")
				return vm.NULL
			}
		} else {
			vm.PyErr_SetString(ts, vm.PyExc_TypeError,
				"Provided dtype must be a valid NumPy dtype, "+
					"int, float, complex, or None.")
			return vm.NULL
		}
	}

	var ufuncimpl *PyArrayMethodObject
	if !reduction {
		ufuncimpl = promote_and_get_ufuncimpl(ts, ufunc,
			dummy_arrays, signature, DTypes, false,
			promoting_pyscalars, false)
		if ufuncimpl == nil {
			return vm.NULL
		}

		/* Find the correct descriptors for the operation */
		if resolve_descriptors(ts, ufunc.Nargs, ufunc, ufuncimpl,
			dummy_arrays, operation_descrs, signature, DTypes,
			vm.NULL, casting) < 0 {
			return vm.NULL
		}

		if validate_casting(ts,
			ufuncimpl, ufunc, dummy_arrays, operation_descrs, casting) < 0 {
			return vm.NULL
		}
	} else { /* reduction */
		if signature[2] != nil {
			vm.PyErr_SetString(ts, vm.PyExc_ValueError,
				"Reduction signature must end with None, instead pass "+
					"the first DType in the signature.")
			return vm.NULL
		}

		if dummy_arrays[2] != nil {
			vm.PyErr_SetString(ts, vm.PyExc_TypeError,
				"Output dtype must not be passed for reductions, "+
					"pass the first input instead.")
			return vm.NULL
		}

		ufuncimpl = reducelike_promote_and_resolve(ts, ufunc,
			dummy_arrays[1], dummy_arrays[0], signature, false,
			operation_descrs, casting, "resolve_dtypes")

		if ufuncimpl == nil {
			return vm.NULL
		}
	}

	items := make([]vm.Value, ufunc.Nargs)
	for i, d := range operation_descrs {
		if d != nil {
			items[i] = descrValue(d)
		}
	}
	result = PyArray_TupleFromItems(
		ufunc.Nargs, items, false)

	if result.IsNULL() || !return_context {
		return result
	}
	/* Result will be (dtype_tuple, call_info), so move it and clear result */
	result_dtype_tuple = result

	/* We may have to return the context: */
	call_info := &ufunc_call_info{}
	call_info.context = &call_info._full_context

	/*
	 * We create a capsule with NumPy 1.24 in the name to signal that it is
	 * prone to change in version updates (it doesn't have to).
	 * This capsule is documented in the `ufunc._resolve_dtypes_and_context`
	 * docstring.
	 */
	capsule := vm.PyCapsule_New(ts,
		call_info, vm.Cstr("numpy_1.24_ufunc_call_info"), nil)
	if capsule.IsNULL() {
		return vm.NULL
	}

	context := call_info.context

	context.Caller = ufuncv
	context.Method = ufuncimpl
	context.Descriptors = make([]*PyArray_Descr, ufunc.Nargs)
	copy(context.Descriptors, operation_descrs)

	result_items := []vm.Value{result_dtype_tuple, capsule}
	return vm.PyTuple_Pack(result_items...)
}

func py_resolve_dtypes(ts *vm.ThreadState, ufunc vm.Value, args []vm.Value, kwnames *vm.TupleObject) vm.Value {
	return py_resolve_dtypes_generic(ts, ufunc, false, args, kwnames)
}

func py_resolve_dtypes_and_context(ts *vm.ThreadState, ufunc vm.Value, args []vm.Value, kwnames *vm.TupleObject) vm.Value {
	return py_resolve_dtypes_generic(ts, ufunc, true, args, kwnames)
}
