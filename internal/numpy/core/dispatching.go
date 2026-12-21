// Translates numpy/_core/src/umath/dispatching.cpp of NumPy 2.5.5: the
// promotion and dispatching of ufunc calls to their ArrayMethods.
//
// orochi:
//   - The dispatch cache (PyArrayIdentityHash, npy_hashtable.cpp) is a Go
//     map keyed by the identity of the DTypes, guarded by a mutex; calls
//     with more than dispatchKeyLen operands are not cached (only speed
//     differs).
//   - A promoter is a Go func in a capsule named "numpy._ufunc_promoter".

package core

import (
	"sync"

	"github.com/i2y/orochi/internal/vm"
)

// PyArrayMethod_PromoterFunction (dtype_api.h).
type PyArrayMethod_PromoterFunction func(ts *vm.ThreadState, ufunc vm.Value,
	op_dtypes []*PyArray_DTypeMeta, signature []*PyArray_DTypeMeta,
	new_op_dtypes []*PyArray_DTypeMeta) int

const dispatchKeyLen = 4

type dispatchKey [dispatchKeyLen]*PyArray_DTypeMeta

// PyArrayIdentityHash maps a tuple of DTypes, by identity, to the info.
type PyArrayIdentityHash struct {
	mu    sync.RWMutex
	key   int
	items map[dispatchKey]vm.Value
}

func PyArrayIdentityHash_New(key_len int) *PyArrayIdentityHash {
	return &PyArrayIdentityHash{key: key_len, items: map[dispatchKey]vm.Value{}}
}

func (tb *PyArrayIdentityHash) makeKey(key []*PyArray_DTypeMeta) (dispatchKey, bool) {
	var k dispatchKey
	if tb.key > dispatchKeyLen {
		return k, false
	}
	copy(k[:], key[:tb.key])
	return k, true
}

// PyArrayIdentityHash_GetItem returns the item stored for key, or NULL.
func PyArrayIdentityHash_GetItem(tb *PyArrayIdentityHash, key []*PyArray_DTypeMeta) vm.Value {
	k, ok := tb.makeKey(key)
	if !ok {
		return vm.NULL
	}
	tb.mu.RLock()
	v := tb.items[k]
	tb.mu.RUnlock()
	return v
}

// PyArrayIdentityHash_SetItemDefault stores value for key unless an item
// is there, and returns the stored item in result.
func PyArrayIdentityHash_SetItemDefault(tb *PyArrayIdentityHash, key []*PyArray_DTypeMeta,
	value vm.Value, result *vm.Value) int {
	k, ok := tb.makeKey(key)
	if !ok {
		*result = value
		return 0
	}
	tb.mu.Lock()
	if v, found := tb.items[k]; found {
		*result = v
	} else {
		tb.items[k] = value
		*result = value
	}
	tb.mu.Unlock()
	return 0
}

// PyUFunc_AddLoop adds a new loop or promoter to the ufunc; info is a
// tuple (DType tuple, ArrayMethod or promoter).
func PyUFunc_AddLoop(ts *vm.ThreadState, ufunc *PyUFuncObject, info vm.Value, ignore_duplicate bool) int {
	/*
	 * Validate the info object, this should likely move to a different
	 * entry-point in the future (and is mostly unnecessary currently).
	 */
	if !vm.PyTuple_CheckExact(info) || tupSize(info) != 2 {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError,
			"Info must be a tuple: "+
				"(tuple of DTypes or None, ArrayMethod or promoter)")
		return -1
	}
	DType_tuple := tupItem(info, 0)
	if tupSize(DType_tuple) != ufunc.Nargs {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError,
			"DType tuple length does not match ufunc number of operands")
		return -1
	}
	for i := 0; i < tupSize(DType_tuple); i++ {
		item := tupItem(DType_tuple, i)
		if !vm.Is(item, vm.Py_None) && !vm.PyObject_TypeCheck(item, &PyArrayDTypeMeta_Type) {
			vm.PyErr_SetString(ts, vm.PyExc_TypeError,
				"DType tuple may only contain None and DType classes")
			return -1
		}
	}
	meth_or_promoter := tupItem(info, 1)
	if !vm.PyObject_TypeCheck(meth_or_promoter, &PyArrayMethod_Type) &&
		vm.PyCapsule_IsValid(meth_or_promoter, vm.Cstr("numpy._ufunc_promoter")) == 0 {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError,
			"Second argument to info must be an ArrayMethod or promoter")
		return -1
	}

	var existing vm.Value
	found := vm.PyDict_SetDefaultRef(ts, ufunc.Loops, DType_tuple, info, &existing)
	if found < 0 {
		return -1
	}
	if found != 0 && !ignore_duplicate {
		vm.PyErr_Format(ts, vm.PyExc_TypeError,
			"A loop/promoter has already been registered with '%s' for %R",
			ufunc_get_name_cstr(ufunc), DType_tuple)
		return -1
	}
	return 0
}

// PyUFunc_AddLoopFromSpec_int adds a loop directly to a ufunc from a
// given ArrayMethod spec.
func PyUFunc_AddLoopFromSpec_int(ts *vm.ThreadState, ufunc vm.Value, spec *PyArrayMethod_Spec, priv int) int {
	if !vm.PyObject_TypeCheck(ufunc, &PyUFunc_Type) {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError,
			"ufunc object passed is not a ufunc!")
		return -1
	}
	bmeth := PyArrayMethod_FromSpec_int(ts, spec, priv)
	if bmeth == nil {
		return -1
	}
	nargs := bmeth.Method.Nin + bmeth.Method.Nout
	dtypes := PyArray_TupleFromDTypes(bmeth.Dtypes[:nargs])
	info := vm.PyTuple_Pack(dtypes, vm.ValueOf(bmeth.Method))
	return PyUFunc_AddLoop(ts, vm.ObjectOf[PyUFuncObject](ufunc), info, false)
}

func tupleDType(t vm.Value, i int) *PyArray_DTypeMeta {
	item := tupItem(t, i)
	if vm.Is(item, vm.Py_None) {
		return nil
	}
	return vm.ObjectOf[PyArray_DTypeMeta](item)
}

// resolve_implementation_info resolves the implementation for the given
// DTypes: out_info is the best (dtypes, ArrayMethod or promoter) tuple
// (borrowed), or NULL if none matches.
func resolve_implementation_info(ts *vm.ThreadState, ufunc *PyUFuncObject,
	op_dtypes []*PyArray_DTypeMeta, only_promoters bool, out_info *vm.Value) int {
	nin, nargs := ufunc.Nin, ufunc.Nargs
	/* PyDict_Values returns a snapshot, safe against concurrent additions. */
	loops := vm.PyDict_Values(ts, ufunc.Loops)
	if loops.IsNULL() {
		return -1
	}
	size := len(vm.ObjectOf[vm.ListObject](loops).ObItem)
	var best_dtypes, best_resolver_info vm.Value

	for res_idx := 0; res_idx < size; res_idx++ {
		/* Test all resolvers  */
		resolver_info := vm.ObjectOf[vm.ListObject](loops).ObItem[res_idx]

		if only_promoters && vm.PyObject_TypeCheck(tupItem(resolver_info, 1), &PyArrayMethod_Type) {
			continue
		}

		curr_dtypes := tupItem(resolver_info, 0)
		/*
		 * Test if the current resolver matches, it could make sense to
		 * reorder these checks to avoid the IsSubclass check as much as
		 * possible.
		 */

		matches := true
		/*
		 * NOTE: We currently match the output dtype exactly here, this is
		 *       actually only necessary if the signature includes.
		 *       Currently, we rely that op-dtypes[nin:nout] is NULLed if not.
		 */
		for i := 0; i < nargs; i++ {
			given_dtype := op_dtypes[i]
			resolver_obj := tupItem(curr_dtypes, i)
			if given_dtype == nil {
				if i >= nin {
					/* Unspecified out always matches (see below for inputs) */
					continue
				}
				/*
				 * This is a reduce-like operation, we enforce that these
				 * register with None as the first DType.  If a reduction
				 * uses the same DType, we will do that promotion.
				 * A `(res_DType, op_DType, res_DType)` pattern can make sense
				 * in other context as well and could be confusing.
				 */
				if vm.Is(tupItem(curr_dtypes, 0), vm.Py_None) {
					continue
				}
				/* Otherwise, this is not considered a match */
				matches = false
				break
			}

			if vm.Is(resolver_obj, vm.Py_None) {
				/* always matches */
				continue
			}
			resolver_dtype := vm.ObjectOf[PyArray_DTypeMeta](resolver_obj)
			if given_dtype == resolver_dtype {
				continue
			}
			if !NPY_DT_is_abstract(resolver_dtype) {
				matches = false
				break
			}

			subclass := vm.PyObject_IsSubclass(ts, dtypeValue(given_dtype), resolver_obj)
			if subclass < 0 {
				return -1
			}
			if subclass == 0 {
				matches = false
				break
			}
			/*
			 * TODO: Could consider allowing reverse subclass relation, i.e.
			 *       the operation DType passed in to be abstract.  That
			 *       definitely is OK for outputs (and potentially useful,
			 *       you could enforce e.g. an inexact result).
			 *       It might also be useful for some stranger promoters.
			 */
		}
		if !matches {
			continue
		}

		/* The resolver matches, but we have to check if it is better */
		if !best_dtypes.IsNULL() {
			current_best := -1 /* -1 neither, 0 current best, 1 new */
			/*
			 * If both have concrete and None in the same position and
			 * they are identical, we will continue searching using the
			 * first best for comparison, in an attempt to find a better
			 * one.
			 * In all cases, we give up resolution, since it would be
			 * necessary to compare to two "best" cases.
			 */
			for i := 0; i < nargs; i++ {
				if i == ufunc.Nin && current_best != -1 {
					/* inputs prefer one loop and outputs have lower priority */
					break
				}

				var best int

				prev_dtype := tupItem(best_dtypes, i)
				new_dtype := tupItem(curr_dtypes, i)

				if vm.Is(prev_dtype, new_dtype) {
					/* equivalent, so this entry does not matter */
					continue
				}
				if op_dtypes[i] == nil {
					/*
					 * If an a dtype is NULL it always matches, so there is no
					 * point in defining one as more precise than the other.
					 */
					continue
				}
				/* If either is None, the other is strictly more specific */
				if vm.Is(prev_dtype, vm.Py_None) {
					best = 1
				} else if vm.Is(new_dtype, vm.Py_None) {
					best = 0
				} else if !NPY_DT_is_abstract(vm.ObjectOf[PyArray_DTypeMeta](prev_dtype)) &&
					!NPY_DT_is_abstract(vm.ObjectOf[PyArray_DTypeMeta](new_dtype)) {
					/*
					 * If both are concrete and not identical, this is
					 * ambiguous.
					 * Ambiguous unless they are identical (checked above),
					 * or one matches exactly.
					 */
					if vm.Is(prev_dtype, dtypeValue(op_dtypes[i])) {
						best = 0
					} else if vm.Is(new_dtype, dtypeValue(op_dtypes[i])) {
						best = 1
					} else {
						best = -1
					}
				} else if !NPY_DT_is_abstract(vm.ObjectOf[PyArray_DTypeMeta](prev_dtype)) {
					/* old is not abstract, so better (both not possible) */
					best = 0
				} else if !NPY_DT_is_abstract(vm.ObjectOf[PyArray_DTypeMeta](new_dtype)) {
					/* new is not abstract, so better (both not possible) */
					best = 1
				} else {
					/*
					 * TODO: This will need logic for abstract DTypes to decide if
					 *       one is a subclass of the other (And their subclass
					 *       relation is well defined).  For now, we bail out
					 *       in cas someone manages to get here.
					 */
					vm.PyErr_SetString(ts, vm.PyExc_NotImplementedError,
						"deciding which one of two abstract dtypes is "+
							"a better match is not yet implemented.  This "+
							"will pick the better (or bail) in the future.")
					*out_info = vm.NULL
					return -1
				}

				if best == -1 {
					/* no new info, nothing to update */
					continue
				}
				if current_best != -1 && current_best != best {
					/*
					 * We need a clear best, this could be tricky, unless
					 * the signature is identical, we would have to compare
					 * against both of the found ones until we find a
					 * better one.
					 * Instead, only support the case where they are
					 * identical.
					 */
					/* TODO: Document the above comment, may need relaxing? */
					current_best = -1
					break
				}
				current_best = best
			}

			if current_best == -1 {
				/*
				 * We could not find a best loop, but promoters should be
				 * designed in a way to disambiguate such scenarios, so we
				 * retry the whole lookup using only promoters.
				 * (There is a small chance we already got two promoters.
				 * We just redo it anyway for simplicity.)
				 */
				if !only_promoters {
					return resolve_implementation_info(ts, ufunc, op_dtypes, true, out_info)
				}
				/*
				 * If this is already the retry, we are out of luck.  Promoters
				 * should be designed in a way that this cannot happen!
				 * (It should be noted, that the retry might not find anything
				 * and we still do a legacy lookup later.)
				 */
				given := PyArray_TupleFromDTypes(op_dtypes[:ufunc.Nargs])
				vm.PyErr_Format(ts, vm.PyExc_RuntimeError,
					"Could not find a loop for the inputs:\n    %S\n"+
						"The two promoters %S and %S matched the input "+
						"equally well.  Promoters must be designed "+
						"to be unambiguous.  NOTE: This indicates an error "+
						"in NumPy or an extending library and should be "+
						"reported.",
					given, best_dtypes, curr_dtypes)
				*out_info = vm.NULL
				return 0
			} else if current_best == 0 {
				/* The new match is not better, continue looking. */
				continue
			}
		}
		/* The new match is better (or there was no previous match) */
		best_dtypes = curr_dtypes
		best_resolver_info = resolver_info
	}
	if best_dtypes.IsNULL() {
		/* The non-legacy lookup failed */
		*out_info = vm.NULL
	} else {
		*out_info = best_resolver_info
	}
	return 0
}

// call_promoter_and_recurse calls a promoter (or does the reduction
// special case when info is NULL) and recurses with its result.
func call_promoter_and_recurse(ts *vm.ThreadState, ufunc *PyUFuncObject, info vm.Value,
	op_dtypes []*PyArray_DTypeMeta, signature []*PyArray_DTypeMeta,
	operands []*PyArrayObject) vm.Value {
	nargs := ufunc.Nargs
	var resolved_info vm.Value
	var promoter_result int
	new_op_dtypes := make([]*PyArray_DTypeMeta, nargs)

	if !info.IsNULL() {
		promoter := tupItem(info, 1)
		if vm.PyCapsule_CheckExact(promoter) {
			/* We could also go the other way and wrap up the python function... */
			p := vm.PyCapsule_GetPointer(ts, promoter, vm.Cstr("numpy._ufunc_promoter"))
			promoter_function, _ := p.(PyArrayMethod_PromoterFunction)
			if promoter_function == nil {
				return vm.NULL
			}
			promoter_result = promoter_function(ts, vm.ValueOf(ufunc),
				op_dtypes, signature, new_op_dtypes)
		} else {
			vm.PyErr_SetString(ts, vm.PyExc_NotImplementedError,
				"Calling python functions for promotion is not implemented.")
			return vm.NULL
		}
		if promoter_result < 0 {
			return vm.NULL
		}
		/*
		 * If none of the dtypes changes, we would recurse infinitely, abort.
		 * (Of course it is nevertheless possible to recurse infinitely.)
		 * If the user indicates a `1` result, we trust the user.
		 */
		if promoter_result != 1 {
			dtypes_changed := false
			for i := 0; i < nargs; i++ {
				if new_op_dtypes[i] != op_dtypes[i] {
					dtypes_changed = true
					break
				}
			}
			if !dtypes_changed {
				return vm.NULL
			}
		}
	} else {
		/* Reduction special path */
		new_op_dtypes[0] = op_dtypes[1]
		new_op_dtypes[1] = op_dtypes[1]
		new_op_dtypes[2] = op_dtypes[2]
	}

	/*
	 * Do a recursive call, the promotion function has to ensure that the
	 * new tuple is strictly more precise (thus guaranteeing eventual finishing)
	 */
	if vm.Py_EnterRecursiveCall(ts, " during ufunc promotion.") != 0 {
		return vm.NULL
	}
	resolved_info = promote_and_get_info_and_ufuncimpl(ts, ufunc,
		operands, signature, new_op_dtypes,
		/* no legacy promotion */ false)

	vm.Py_LeaveRecursiveCall(ts)
	return resolved_info
}

// _make_new_typetup converts the DType signature into the tuple of
// descriptors that is used by the old ufunc type resolvers.
func _make_new_typetup(ts *vm.ThreadState, nop int, signature []*PyArray_DTypeMeta, out_typetup *vm.Value) int {
	items := make([]vm.Value, nop)
	none_count := 0
	for i := 0; i < nop; i++ {
		if signature[i] == nil {
			items[i] = vm.Py_None
			none_count++
		} else {
			if !NPY_DT_is_legacy(signature[i]) {
				/*
				 * The legacy type resolution can't deal with these.
				 * This path will return `None` or so in the future to
				 * set an error later if the legacy type resolution is used.
				 */
				vm.PyErr_SetString(ts, vm.PyExc_RuntimeError,
					"Internal NumPy error: new DType in signature not yet "+
						"supported. (This should be unreachable code!)")
				*out_typetup = vm.NULL
				return -1
			}
			items[i] = descrValue(signature[i].Singleton)
		}
	}
	if none_count == nop {
		/* The whole signature was None, simply ignore type tuple */
		*out_typetup = vm.NULL
		return 0
	}
	*out_typetup = vm.PyTuple_Pack(items...)
	return 0
}

// legacy_promote_using_legacy_type_resolver fills in the
// operation_DTypes using the legacy type resolution.
func legacy_promote_using_legacy_type_resolver(ts *vm.ThreadState, ufunc *PyUFuncObject,
	ops []*PyArrayObject, signature []*PyArray_DTypeMeta,
	operation_DTypes []*PyArray_DTypeMeta, out_cacheable *bool, check_only bool) int {
	nargs := ufunc.Nargs
	out_descrs := make([]*PyArray_Descr, NPY_MAXARGS)

	var type_tuple vm.Value
	if _make_new_typetup(ts, nargs, signature, &type_tuple) < 0 {
		return -1
	}

	/*
	 * We use unsafe casting. This is of course not accurate, but that is OK
	 * here, because for promotion/dispatching the casting safety makes no
	 * difference.  Whether the actual operands can be casts must be checked
	 * during the type resolution step (which may _also_ calls this!).
	 */
	if ufunc.TypeResolver(ts, ufunc, NPY_UNSAFE_CASTING, ops, type_tuple, out_descrs) < 0 {
		return -1
	}

	if check_only {
		/*
		 * When warnings are enabled, we don't replace the DTypes, but only
		 * check whether the old result is the same as the new one.
		 * For noise reason, we do this only on the *output* dtypes which
		 * ignores floating point precision changes for comparisons such as
		 * `np.float32(3.1) < 3.1`.
		 */
		return notTranslated(ts, "legacy_promote_using_legacy_type_resolver (check_only)")
	}

	for i := 0; i < nargs; i++ {
		operation_DTypes[i] = NPY_DTYPE(out_descrs[i])
	}
	/*
	 * datetime legacy resolvers ignore the signature, which should be
	 * warn/raise (when used).  In such cases, the signature is (incorrectly)
	 * mutated, and caching is not possible.
	 */
	for i := 0; i < nargs; i++ {
		if signature[i] != nil && signature[i] != operation_DTypes[i] {
			signature[i] = operation_DTypes[i]
			*out_cacheable = false
		}
	}
	return 0
}

// add_and_return_legacy_wrapping_ufunc_loop returns a BORROWED reference
// to info since it adds it to the loops.
func add_and_return_legacy_wrapping_ufunc_loop(ts *vm.ThreadState, ufunc *PyUFuncObject,
	operation_dtypes []*PyArray_DTypeMeta, ignore_duplicate bool) vm.Value {
	DType_tuple := PyArray_TupleFromDTypes(operation_dtypes[:ufunc.Nargs])

	method := PyArray_NewLegacyWrappingArrayMethod(ts, ufunc, operation_dtypes)
	if method == nil {
		return vm.NULL
	}
	info := vm.PyTuple_Pack(DType_tuple, vm.ValueOf(method))
	if PyUFunc_AddLoop(ts, ufunc, info, ignore_duplicate) < 0 {
		return vm.NULL
	}
	/* Loop currently borrowed from the _loops (use original if not replaced) */
	return vm.PyDict_GetItemWithError(ts, ufunc.Loops, tupItem(info, 0))
}

func isArrayMethodInfo(info vm.Value) bool {
	return vm.PyObject_TypeCheck(tupItem(info, 1), &PyArrayMethod_Type)
}

// promote_and_get_info_and_ufuncimpl is the main implementation to find
// the correct DType signature and ArrayMethod to use for a ufunc.
func promote_and_get_info_and_ufuncimpl(ts *vm.ThreadState, ufunc *PyUFuncObject,
	ops []*PyArrayObject,
	signature []*PyArray_DTypeMeta,
	op_dtypes []*PyArray_DTypeMeta,
	legacy_promotion_is_possible bool) vm.Value {
	/*
	 * Fetch the dispatching info which consists of the implementation and
	 * the DType signature tuple.  There are three steps:
	 *
	 * 1. Check the cache.
	 * 2. Check all registered loops/promoters to find the best match.
	 * 3. Fall back to the legacy implementation if no match was found.
	 */
	info := PyArrayIdentityHash_GetItem(ufunc.DispatchCache, op_dtypes)
	if !info.IsNULL() && isArrayMethodInfo(info) {
		/* Found the ArrayMethod and NOT a promoter: return it */
		return info
	}

	/*
	 * If `info == NULL`, loading from cache failed, use the full resolution
	 * in `resolve_implementation_info` (which caches its result on success).
	 */
	if info.IsNULL() {
		if resolve_implementation_info(ts, ufunc, op_dtypes, false, &info) < 0 {
			return vm.NULL
		}
		if !info.IsNULL() && isArrayMethodInfo(info) {
			/*
			 * Found the ArrayMethod and NOT promoter.  Before returning it
			 * add it to the cache for faster lookup in the future.
			 */
			var result vm.Value
			if PyArrayIdentityHash_SetItemDefault(ufunc.DispatchCache, op_dtypes, info, &result) < 0 {
				return vm.NULL
			}
			return result
		}
	}

	/*
	 * At this point `info` is NULL if there is no matching loop, or it is
	 * a promoter that needs to be used/called.
	 * TODO: It may be nice to find a better reduce-solution, but this way
	 *       it is a True fallback (not registered so lowest priority)
	 */
	if !info.IsNULL() || op_dtypes[0] == nil {
		info = call_promoter_and_recurse(ts, ufunc, info, op_dtypes, signature, ops)
		if info.IsNULL() && vm.PyErr_Occurred(ts) != nil {
			return vm.NULL
		} else if !info.IsNULL() {
			/* Add result to the cache using the original types: */
			var result vm.Value
			if PyArrayIdentityHash_SetItemDefault(ufunc.DispatchCache, op_dtypes, info, &result) < 0 {
				return vm.NULL
			}
			return result
		}
	}

	/*
	 * Even using promotion no loop was found.
	 * Using promotion failed, this should normally be an error.
	 * However, we need to give the legacy implementation a chance here.
	 * (it will modify `op_dtypes`).
	 */
	if !legacy_promotion_is_possible || ufunc.TypeResolver == nil ||
		(ufunc.Ntypes == 0 && ufunc.Userloops.IsNULL()) {
		/* Already tried or not a "legacy" ufunc (no loop found, return) */
		return vm.NULL
	}

	new_op_dtypes := make([]*PyArray_DTypeMeta, NPY_MAXARGS)
	cacheable := true /* TODO: only the comparison deprecation needs this */
	if legacy_promote_using_legacy_type_resolver(ts, ufunc,
		ops, signature, new_op_dtypes, &cacheable, false) < 0 {
		return vm.NULL
	}
	info = promote_and_get_info_and_ufuncimpl(ts, ufunc,
		ops, signature, new_op_dtypes, false)
	if info.IsNULL() {
		/*
		 * NOTE: This block exists solely to support numba's DUFuncs which add
		 * new loops dynamically, so our list may get outdated.  Thus, we
		 * have to make sure that the loop exists.
		 *
		 * Before adding a new loop, ensure that it actually exists. There
		 * is a tiny chance that this would not work, but it would require an
		 * extension additionally have a custom loop getter.
		 * This check should ensure a the right error message, but in principle
		 * we could try to call the loop getter here.
		 */
		types := ufunc.Types
		loop_exists := false
		for i := 0; i < ufunc.Ntypes; i++ {
			loop_exists = true /* assume it exists, break if not */
			for j := 0; j < ufunc.Nargs; j++ {
				if int(types[j]) != new_op_dtypes[j].TypeNum {
					loop_exists = false
					break
				}
			}
			if loop_exists {
				break
			}
			types = types[ufunc.Nargs:]
		}

		if loop_exists {
			info = add_and_return_legacy_wrapping_ufunc_loop(ts, ufunc, new_op_dtypes, false)
		}
	}

	if info.IsNULL() {
		return vm.NULL
	}

	if cacheable {
		var result vm.Value
		/* Add this to the cache using the original types: */
		if PyArrayIdentityHash_SetItemDefault(ufunc.DispatchCache, op_dtypes, info, &result) < 0 {
			return vm.NULL
		}
		return result
	}
	return info
}

// promote_and_get_ufuncimpl is the central entry-point for the promotion
// and dispatching machinery. signature is filled in with the operation
// signature used.
func promote_and_get_ufuncimpl(ts *vm.ThreadState, ufunc *PyUFuncObject,
	ops []*PyArrayObject,
	signature []*PyArray_DTypeMeta,
	op_dtypes []*PyArray_DTypeMeta,
	force_legacy_promotion bool,
	promoting_pyscalars bool,
	ensure_reduce_compatible bool) *PyArrayMethodObject {
	nin, nargs := ufunc.Nin, ufunc.Nargs
	legacy_promotion_is_possible := true

	/*
	 * Get the actual DTypes we operate with by setting op_dtypes[i] from
	 * signature[i].
	 */
	for i := 0; i < nargs; i++ {
		if signature[i] != nil {
			/*
			 * ignore the operand input, we cannot overwrite signature yet
			 * since it is fixed (cannot be promoted!)
			 */
			op_dtypes[i] = signature[i]
		} else if i >= nin {
			/*
			 * We currently just ignore outputs if not in signature, this will
			 * always give the/a correct result (limits registering specialized
			 * loops which include the cast).
			 * (See also comment in resolve_implementation_info.)
			 */
			op_dtypes[i] = nil
		}
		/*
		 * If the op_dtype ends up being a non-legacy one, then we cannot use
		 * legacy promotion (unless this is a python scalar).
		 */
		if op_dtypes[i] != nil && !NPY_DT_is_legacy(op_dtypes[i]) && (signature[i] != nil || // signature cannot be a pyscalar
			PyArray_FLAGS(ops[i])&NPY_ARRAY_WAS_PYTHON_LITERAL == 0) {
			legacy_promotion_is_possible = false
		}
	}

	var all_dtypes vm.Value
	var method *PyArrayMethodObject
	info := promote_and_get_info_and_ufuncimpl(ts, ufunc,
		ops, signature, op_dtypes, legacy_promotion_is_possible)

	if info.IsNULL() {
		goto handle_error
	}

	method = vm.ObjectOf[PyArrayMethodObject](tupItem(info, 1))
	all_dtypes = tupItem(info, 0)

	/*
	 * In certain cases (only the logical ufuncs really), the loop we found may
	 * not be reduce-compatible.  Since the machinery can't distinguish a
	 * reduction with an output from a normal ufunc call, we have to assume
	 * the result DType is correct and force it for the input (if not forced
	 * already).
	 * NOTE: This does assume that all loops are "safe" see the NOTE in this
	 *       comment.  That could be relaxed, in which case we may need to
	 *       cache if a call was for a reduction.
	 */
	if ensure_reduce_compatible && signature[0] == nil &&
		!vm.Is(tupItem(all_dtypes, 0), tupItem(all_dtypes, 2)) {
		signature[0] = tupleDType(all_dtypes, 2)
		return promote_and_get_ufuncimpl(ts, ufunc,
			ops, signature, op_dtypes,
			force_legacy_promotion,
			promoting_pyscalars, false)
	}

	for i := 0; i < nargs; i++ {
		if signature[i] == nil {
			signature[i] = tupleDType(all_dtypes, i)
		} else if !vm.Is(dtypeValue(signature[i]), tupItem(all_dtypes, i)) {
			/*
			 * If signature is forced the cache may contain an incompatible
			 * loop found via promotion (signature not enforced).  Reject it.
			 */
			goto handle_error
		}
	}

	return method

handle_error:
	/* We only set the "no loop found error here" */
	if vm.PyErr_Occurred(ts) == nil {
		raise_no_loop_found_error(ts, ufunc, op_dtypes)
	} else if vm.PyErr_ExceptionMatches(ts, vm.AsType(npy_state(ts).Pydata.DTypePromotionError)) {
		/*
		 * Otherwise an error occurred, but if the error was DTypePromotionError
		 * then we chain it, because DTypePromotionError effectively means that there
		 * is no loop available.  (We failed finding a loop by using promotion.)
		 */
		exc := vm.PyErr_GetRaisedException(ts)
		raise_no_loop_found_error(ts, ufunc, op_dtypes)
		npy_PyErr_ChainExceptionsCause(ts, exc)
	}
	return nil
}

// logical_ufunc_promoter: the promoter of logical_and, logical_or and
// logical_xor.
func logical_ufunc_promoter(ts *vm.ThreadState, ufunc vm.Value,
	op_dtypes []*PyArray_DTypeMeta, signature []*PyArray_DTypeMeta,
	new_op_dtypes []*PyArray_DTypeMeta) int {
	/*
	 * If we find any object DType at all, we currently force to object.
	 * However, if the output is specified and not object, there is no point,
	 * it should be just as well to cast the input rather than doing the
	 * unsafe out cast.
	 */
	force_object := false

	for i := 0; i < 3; i++ {
		var item *PyArray_DTypeMeta
		if signature[i] != nil {
			item = signature[i]
			if item.TypeNum == NPY_OBJECT {
				force_object = true
			}
		} else {
			/* Always override to boolean */
			item = PyArray_DTypeFromTypeNum(ts, NPY_BOOL)
			if op_dtypes[i] != nil && op_dtypes[i].TypeNum == NPY_OBJECT {
				force_object = true
			}
		}
		new_op_dtypes[i] = item
	}

	if !force_object || (op_dtypes[2] != nil && op_dtypes[2].TypeNum != NPY_OBJECT) {
		return 0
	}
	/*
	 * Actually, we have to use the OBJECT loop after all, set all we can
	 * to object (that might not work out, but try).
	 */
	return notTranslated(ts, "logical_ufunc_promoter (object)")
}

// install_logical_ufunc_promoter installs logical_ufunc_promoter.
func install_logical_ufunc_promoter(ts *vm.ThreadState, ufunc vm.Value) int {
	if vm.Py_TYPE(ufunc) != &PyUFunc_Type {
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError,
			"internal numpy array, logical ufunc was not a ufunc?!")
		return -1
	}
	d := dtypeValue(&PyArrayDescr_TypeFull)
	dtype_tuple := vm.PyTuple_Pack(d, d, d)
	promoter := vm.PyCapsule_New(ts, PyArrayMethod_PromoterFunction(logical_ufunc_promoter),
		vm.Cstr("numpy._ufunc_promoter"), nil)
	if promoter.IsNULL() {
		return -1
	}
	info := vm.PyTuple_Pack(dtype_tuple, promoter)
	return PyUFunc_AddLoop(ts, vm.ObjectOf[PyUFuncObject](ufunc), info, false)
}

// get_info_no_cast returns the PyArrayMethodObject or PyCapsule that
// matches a registered tuple of identical dtypes (borrowed), or None.
func get_info_no_cast(ts *vm.ThreadState, ufunc *PyUFuncObject, op_dtype *PyArray_DTypeMeta, ndtypes int) vm.Value {
	items := make([]vm.Value, ndtypes)
	for i := range items {
		items[i] = dtypeValue(op_dtype)
	}
	t_dtypes := vm.PyTuple_Pack(items...)
	var info vm.Value
	if vm.PyDict_GetItemRef(ts, ufunc.Loops, t_dtypes, &info) < 0 {
		return vm.NULL
	}
	if !info.IsNULL() {
		return tupItem(info, 1)
	}
	return vm.Py_None
}
