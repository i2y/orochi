// Translates Modules/_functoolsmodule.c of CPython 3.15.3 with
// Modules/clinic/_functoolsmodule.c.h: the built-in module _functools,
// which the functools module builds on: partial and the Placeholder
// singleton, reduce, cmp_to_key (functools.KeyWrapper) and
// _lru_cache_wrapper (for lru_cache).
//
// orochi: how this differs from CPython:
//   - The types of the module are static types, shared by all interpreters
//     (registerStaticType), with CPython's names, slots, flags, sizes and
//     docstrings. CPython makes them heap types per module object with
//     PyType_FromModuleAndSpec. They stand for those heap types (see
//     specSlots of TypeObject): Python code sees the __flags__ and the
//     __module__ of heap types, but every _functools module object of every
//     interpreter has the same types. The Go names of the types are those
//     that CPython gave its static types before they became heap types
//     (partial_type, keyobject_type, lru_list_elem_type, lru_cache_type), and
//     placeholder_type for _PlaceholderType, which came later.
//   - The members __dictoffset__ and __weaklistoffset__ of partial and
//     _lru_cache_wrapper, which PyType_FromMetaclass takes as tp_dictoffset
//     and tp_weaklistoffset and removes from the type's dict, are those
//     fields of the static types (C's offsets; the layout has Go's).
//     __vectorcalloffset__ stays a member, which reads the vectorcall field
//     of the instance as Py_T_PYSSIZET reads the function pointer there
//     (vectorcalloffsetMember).
//   - The module state (_functools_state) is one per interpreter, made when
//     it is first needed (by _functools_exec, or by a method of a type,
//     whose static type cannot lead to the module that C's
//     PyType_GetModuleByDef finds), with the kwd_mark and the Placeholder
//     singleton that _functools_exec makes in C. So a second _functools
//     module object of an interpreter (after del sys.modules['_functools'])
//     has the same Placeholder and kwd_mark, where CPython makes new ones
//     with new types.
//   - Every callable's tp_call is a vectorcall here (call.go), so
//     PyVectorcall_Function(pto->fn) is never NULL for the callable fn of a
//     partial, and partial_setvectorcall always picks partial_vectorcall.
//     The TpCall of partial, partial_tp_call, calls the vectorcall of the
//     instance when it is set and else partial_call with a tuple and a dict
//     (callTupleDict, C's _PyObject_MakeTpCall), as CPython's call
//     functions do for a type of Py_TPFLAGS_HAVE_VECTORCALL. KeyWrapper and
//     _lru_cache_wrapper, whose tp_call takes a tuple and a dict, are called
//     through callTupleDict likewise (keyobject_tp_call, lru_cache_tp_call).
//   - partial_vectorcall's fast path for PY_VECTORCALL_ARGUMENTS_OFFSET,
//     which borrows the slot before args to prepend the one argument of the
//     partial, has no counterpart: args is a slice with no slot before it,
//     and that call takes the general path.
//   - _PyObject_IsUniquelyReferenced is never true without reference
//     counts: partial_new copies the dict of keyword arguments that CPython
//     takes over when nothing else refers to it, and reduce makes a new
//     argument tuple for each call where CPython reuses the previous one
//     when nothing else refers to it.
//   - The links of _lru_cache_wrapper's list are Go pointers; the root of
//     the list is the root field at the start of lru_cache_object, as in C.
//   - Reference counting, GC traversal and clearing (placeholder_traverse,
//     partial_clear, partial_traverse, keyobject_clear, keyobject_traverse,
//     lru_cache_tp_clear, lru_cache_tp_traverse and lru_cache_clear_list,
//     which only releases the links of an unlinked list), the deallocators,
//     the module's traverse, clear and free functions, critical sections and
//     the free-threaded build's atomics disappear.

package vm

import (
	"reflect"
	"unsafe"
)

/*[clinic input]
module _functools
class _functools._lru_cache_wrapper "PyObject *" "&lru_cache_type_spec"
[clinic start generated code]*/

/* _functools module written and maintained
   by Hye-Shik Chang <perky@FreeBSD.org>
   with adaptations by Raymond Hettinger <python@rcn.com>
   Copyright (c) 2004 Python Software Foundation.
   All rights reserved.
*/

// _functools_state is the state of the _functools module (orochi: one per
// interpreter, see the header).
type _functools_state struct {
	/* this object is used delimit args and keywords in the cache keys */
	kwd_mark           Value
	placeholder_type   *TypeObject
	placeholder        Value // strong reference (singleton)
	partial_type       *TypeObject
	keyobject_type     *TypeObject
	lru_list_elem_type *TypeObject
}

// functoolsStates holds the state of each interpreter's _functools
// module (orochi: see the header).
var functoolsStates = NewInterpSlot[_functools_state]()

// _functools_get_state returns the state of the _functools module of the
// interpreter of ts, making it the first time with what _functools_exec
// puts in it in C: kwd_mark, the types and the Placeholder singleton
// (placeholder_new's, made as placeholder_new makes it). It returns nil
// with an exception set when it cannot make them. orochi: see the header.
func _functools_get_state(ts *ThreadState) *_functools_state {
	if state := functoolsStates.Get(ts); state != nil {
		return state
	}
	state := &_functools_state{
		placeholder_type:   &placeholder_type,
		partial_type:       &partial_type,
		keyobject_type:     &keyobject_type,
		lru_list_elem_type: &lru_list_elem_type,
	}
	state.kwd_mark = _PyObject_CallNoArgs(ts, typeValue(&PyBaseObject_Type))
	if state.kwd_mark.IsNULL() {
		return nil
	}
	state.placeholder = PyType_GenericNew(ts, state.placeholder_type, nil, nil)
	if state.placeholder.IsNULL() {
		return nil
	}

	if prev := functoolsStates.Get(ts); prev != nil {
		// Another thread made the state first.
		return prev
	}
	functoolsStates.Set(ts, state)
	return state
}

// get_functools_state returns the state of the module.
func get_functools_state(ts *ThreadState, module Value) *_functools_state {
	state, _ := PyModule_GetState(ts, module).(*_functools_state)
	return state
}

// vectorcalloffsetMember returns the member __vectorcalloffset__ of the
// instances of a type whose struct T has a vectorcall field, which field
// gives: C's {"__vectorcalloffset__", Py_T_PYSSIZET, offsetof(T,
// vectorcall), Py_READONLY}, which reads the function pointer in the field
// as an integer. orochi: the integer is the address of the code of the Go
// function (reflect's Pointer), 0 when the field is nil. operatormodule.go
// uses it too.
func vectorcalloffsetMember[T any](field func(*T) *vectorcallfunc) PyMemberDef {
	return PyMemberDef{
		Name: "__vectorcalloffset__",
		Get: func(ts *ThreadState, obj Value) Value {
			return PyLong_FromSsize_t(int(reflect.ValueOf(*field(cast[T](obj.O))).Pointer()))
		},
		Flags:    Py_READONLY,
		ReadOnly: true,
	}
}

/* partial object **********************************************************/

// The 'Placeholder' singleton indicates which formal positional
// parameters are to be bound first when using a 'partial' object.

// placeholderobject is an instance of functools._PlaceholderType.
type placeholderobject struct {
	Object
}

// placeholder_type is functools._PlaceholderType (orochi: a static type,
// see the header).
var placeholder_type TypeObject

const placeholder_doc = "The type of the Placeholder singleton.\n\n" +
	"Used as a placeholder for partial arguments."

// placeholder_repr is repr(Placeholder).
func placeholder_repr(ts *ThreadState, op Value) Value {
	return PyUnicode_FromString("Placeholder")
}

// placeholder_reduce is Placeholder.__reduce__(): the name of the
// singleton.
func placeholder_reduce(ts *ThreadState, op Value) Value {
	return PyUnicode_FromString("Placeholder")
}

var placeholder_methods = []PyMethodDef{
	{MlName: "__reduce__", MlMeth: methNoargs(placeholder_reduce), MlFlags: METH_NOARGS},
}

// placeholder_new is _PlaceholderType.__new__: the singleton of the
// module.
func placeholder_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	if PyTuple_GET_SIZE(args) != 0 || (kwargs != nil && PyDict_GET_SIZE(kwargs) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "PlaceholderType takes no arguments")
		return NULL
	}
	state := get_functools_state_by_type(ts, type_)
	if state == nil {
		// orochi: C does not check the state here; this one is nil with
		// an exception set when it cannot be made (see the header).
		return NULL
	}
	if !state.placeholder.IsNULL() {
		return state.placeholder
	}

	placeholder := PyType_GenericNew(ts, type_, nil, nil)
	if placeholder.IsNULL() {
		return NULL
	}

	if state.placeholder.IsNULL() {
		state.placeholder = placeholder
	}
	return placeholder
}

// partialobject is an instance of functools.partial.
type partialobject struct {
	Object
	fn          Value
	args        Value
	kw          Value
	dict        *DictObject  /* __dict__ */
	weakreflist *weakrefList /* List of weak references */
	placeholder Value        /* Placeholder for positional arguments */
	phcount     int          /* Number of placeholders */
	vectorcall  vectorcallfunc
}

// cast a PyObject pointer PTR to a partialobject pointer (no type checks)
func partialobject_CAST(op Value) *partialobject { return cast[partialobject](op.O) }

// partial_type is functools.partial (orochi: a static type, see the
// header).
var partial_type TypeObject

// get_functools_state_by_type returns the state of the module that
// defines type_ or a base of it. orochi: C finds the module with
// PyType_GetModuleByDef; the types are static, so this is the state of the
// interpreter's module (see the header), which is nil with an exception set
// when it cannot be made.
func get_functools_state_by_type(ts *ThreadState, type_ *TypeObject) *_functools_state {
	return _functools_get_state(ts)
}

// Not converted to argument clinic, because of `*args, **kwargs` arguments.
func partial_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kw *DictObject) Value {
	var func_, pto_args, new_args, pto_kw, phold Value
	var pto *partialobject
	pto_phcount := 0
	new_nargs := PyTuple_GET_SIZE(args) - 1

	if new_nargs < 0 {
		PyErr_SetString(ts, PyExc_TypeError,
			"type 'partial' takes at least one argument")
		return NULL
	}
	func_ = PyTuple_GET_ITEM(args, 0)
	if !PyCallable_Check(func_) {
		PyErr_SetString(ts, PyExc_TypeError,
			"the first argument must be callable")
		return NULL
	}

	state := get_functools_state_by_type(ts, type_)
	if state == nil {
		return NULL
	}
	phold = state.placeholder

	/* Placeholder restrictions */
	if new_nargs != 0 && Is(PyTuple_GET_ITEM(args, new_nargs), phold) {
		PyErr_SetString(ts, PyExc_TypeError,
			"trailing Placeholders are not allowed")
		return NULL
	}

	/* keyword Placeholder prohibition */
	if kw != nil {
		var key, val Value
		pos := 0
		for PyDict_Next(kw.value(), &pos, &key, &val) {
			if Is(val, phold) {
				PyErr_SetString(ts, PyExc_TypeError,
					"Placeholder cannot be passed as a keyword argument")
				return NULL
			}
		}
	}

	/* check wrapped function / object */
	pto_args = NULL
	pto_kw = NULL
	// orochi: PyObject_TypeCheck cannot fail, so C's check of res == -1
	// has no counterpart.
	res := PyObject_TypeCheck(func_, state.partial_type)
	if res {
		// We can use its underlying function directly and merge the arguments.
		part := partialobject_CAST(func_)
		if part.dict == nil {
			pto_args = part.args
			pto_kw = part.kw
			func_ = part.fn
			pto_phcount = part.phcount
		}
	}

	/* create partialobject structure */
	ptov := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	if ptov.IsNULL() {
		return NULL
	}
	pto = partialobject_CAST(ptov)

	pto.fn = func_
	pto.placeholder = phold

	new_args = PyTuple_GetSlice(ts, args.value(), 1, new_nargs+1)
	if new_args.IsNULL() {
		return NULL
	}

	/* Count placeholders */
	phcount := 0
	for i := 0; i < new_nargs-1; i++ {
		if Is(PyTuple_GET_ITEM(asTuple(new_args), i), phold) {
			phcount++
		}
	}
	/* merge args with args of `func` which is `partial` */
	if pto_phcount > 0 && new_nargs > 0 {
		npargs := PyTuple_GET_SIZE(asTuple(pto_args))
		tot_nargs := npargs
		if new_nargs > pto_phcount {
			tot_nargs += new_nargs - pto_phcount
		}
		var item Value
		tot_args := PyTuple_New(tot_nargs)
		for i, j := 0, 0; i < tot_nargs; i++ {
			if i < npargs {
				item = PyTuple_GET_ITEM(asTuple(pto_args), i)
				if j < new_nargs && Is(item, phold) {
					item = PyTuple_GET_ITEM(asTuple(new_args), j)
					j++
					pto_phcount--
				}
			} else {
				item = PyTuple_GET_ITEM(asTuple(new_args), j)
				j++
			}
			PyTuple_SET_ITEM(tot_args, i, item)
		}
		pto.args = tot_args.value()
		pto.phcount = pto_phcount + phcount
	} else if pto_args.IsNULL() {
		pto.args = new_args
		pto.phcount = phcount
	} else {
		pto.args = PySequence_Concat(ts, pto_args, new_args)
		pto.phcount = pto_phcount + phcount
		if pto.args.IsNULL() {
			return NULL
		}
	}

	if pto_kw.IsNULL() || PyDict_GET_SIZE(asDict(pto_kw)) == 0 {
		if kw == nil {
			pto.kw = PyDict_New()
		} else {
			// orochi: _PyObject_IsUniquelyReferenced(kw), with which C
			// takes kw itself, is never true (see the header).
			pto.kw = PyDict_Copy(ts, kw.value())
		}
	} else {
		pto.kw = PyDict_Copy(ts, pto_kw)
		if kw != nil && !pto.kw.IsNULL() {
			if PyDict_Merge(ts, pto.kw, kw.value(), 1) != 0 {
				return NULL
			}
		}
	}
	if pto.kw.IsNULL() {
		return NULL
	}

	partial_setvectorcall(pto)
	return ptov
}

// partial_descr_get is partial.__get__: the partial bound to obj as a
// method.
func partial_descr_get(ts *ThreadState, self, obj, type_ Value) Value {
	if Is(obj, Py_None) || obj.IsNULL() {
		return self
	}
	return PyMethod_New(ts, self, obj)
}

// partial_vectorcall is the vectorcall of a partial: pto.fn called with
// the arguments of the partial, those of the call in its placeholders and
// after them, and the keyword arguments of the partial merged with those
// of the call. It works on the function, the arguments and the keywords
// the partial holds when the call starts, as code run by a hash or an
// equality of a keyword can change the partial (partial.__setstate__).
func partial_vectorcall(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	pto := partialobject_CAST(self)
	nargs := builtinNargs(args, kwnames) // PyVectorcall_NARGS(nargsf)

	/* Placeholder check */
	pto_phcount := pto.phcount
	if nargs < pto_phcount {
		PyErr_Format(ts, PyExc_TypeError,
			"missing positional arguments in 'partial' call; "+
				"expected at least %zd, got %zd", pto_phcount, nargs)
		return NULL
	}

	// orochi: a partial with keywords is called by a function of its own,
	// whose stack is twice as large and whose variables the merge takes the
	// addresses of: Go sets them all to zero in every call.
	if PyDict_GET_SIZE(asDict(pto.kw)) != 0 {
		return partial_vectorcall_merge(ts, pto, args, nargs, kwnames)
	}

	partial_function := pto.fn
	pto_args := asTuple(pto.args).ObItem // _PyTuple_ITEMS(partial_args)
	pto_nargs := len(pto_args)

	/* Fast path if we're called without arguments */
	if len(args) == 0 {
		if partial_callee_recurses(partial_function) {
			return PyObject_Vectorcall(ts, partial_function, pto_args, nil) // _PyObject_VectorcallTstate
		}
		if _Py_EnterRecursiveCall(ts, " while calling a Python object") != 0 {
			return NULL
		}
		ret := PyObject_Vectorcall(ts, partial_function, pto_args, nil) // _PyObject_VectorcallTstate
		_Py_LeaveRecursiveCall(ts)
		return ret
	}

	/* Use PY_VECTORCALL_ARGUMENTS_OFFSET to prepend a single
	 * positional argument. */
	// orochi: no counterpart (see the header): the general path below
	// makes that call.

	/* Allocate Stack */
	// small_stack stays on the stack, as map_next's does: vectorcallStack
	// copies it for a callee that might keep it.
	var small_stack [_PY_FASTCALL_SMALL_STACK]Value
	var stack []Value
	tot_nargskw := pto_nargs + len(args) - pto_phcount
	if tot_nargskw <= len(small_stack) {
		stack = small_stack[:tot_nargskw]
	} else {
		stack = make([]Value, tot_nargskw)
	}

	/* Copy Positionals to stack; if !pto_nkwds & nkwds, then simply append kw */
	if pto_phcount != 0 {
		partial_fill_placeholders(stack, pto_args, pto.placeholder, args)
	} else {
		copy(stack, pto_args)
		copy(stack[pto_nargs:], args)
	}

	// tot_nargs, the number of positional arguments of the call, is
	// len(stack) - len(kwnames) here (orochi: a vectorcall takes no
	// count).
	if partial_callee_recurses(partial_function) {
		return vectorcallStack(ts, partial_function, stack, kwnames) // _PyObject_VectorcallTstate
	}
	return partial_vectorcall_recursive(ts, partial_function, stack, kwnames)
}

// partial_callee_recurses reports whether a call of fn, the function of a
// partial object, counts as a recursive call by itself, as a call of a Python
// function or a builtin function does.
//
// orochi: __setstate__ can make a partial object that calls itself, through
// other objects or not. C has no check in the calls of a partial object and
// runs out of its stack; so would Go, which ends the process. The calls of
// other functions than these two therefore count.
func partial_callee_recurses(fn Value) bool {
	return Py_IS_TYPE(fn, &PyFunction_Type) || Py_IS_TYPE(fn, &PyCFunction_Type)
}

// partial_vectorcall_recursive is vectorcallStack for a function that does
// not count as a recursive call by itself.
//
//go:noinline
func partial_vectorcall_recursive(ts *ThreadState, fn Value, stack []Value, kwnames *TupleObject) Value {
	if _Py_EnterRecursiveCall(ts, " while calling a Python object") != 0 {
		return NULL
	}
	ret := vectorcallStack(ts, fn, stack, kwnames) // _PyObject_VectorcallTstate
	_Py_LeaveRecursiveCall(ts)
	return ret
}

// partial_fill_placeholders copies pto_args to stack, with the first
// arguments of args in the place of the placeholders, and the rest of args
// after them.
func partial_fill_placeholders(stack, pto_args []Value, placeholder Value, args []Value) {
	j := 0 // New args index
	for i := range pto_args {
		if Is(pto_args[i], placeholder) {
			stack[i] = args[j]
			j += 1
		} else {
			stack[i] = pto_args[i]
		}
	}
	/* Add remaining args from new_args */
	copy(stack[len(pto_args):], args[j:])
}

// partial_vectorcall_merge is the part of partial_vectorcall for a partial
// that has keywords, which it merges with those of the call. nargs is the
// number of positional arguments in args.
func partial_vectorcall_merge(ts *ThreadState, pto *partialobject, args []Value, nargs int, kwnames *TupleObject) Value {
	partial_function := pto.fn
	partial_args := pto.args
	partial_keywords := pto.kw

	pto_args := asTuple(partial_args).ObItem // _PyTuple_ITEMS(partial_args)
	pto_nargs := PyTuple_GET_SIZE(asTuple(partial_args))
	pto_nkwds := PyDict_GET_SIZE(asDict(partial_keywords))
	pto_phcount := pto.phcount
	nkwds := len(args) - nargs

	/* Total sizes */
	tot_nargs := pto_nargs + nargs - pto_phcount
	tot_nkwds := pto_nkwds + nkwds
	tot_nargskw := tot_nargs + tot_nkwds

	var pto_kw_merged Value // pto_kw with duplicates merged (if any)
	var tot_kwnames *TupleObject

	/* Allocate Stack
	 * Note, _PY_FASTCALL_SMALL_STACK is optimal for positional only
	 * This case might have keyword arguments
	 *  furthermore, it might use extra stack space for temporary key storage
	 *  thus, double small_stack size is used. */
	var small_stack [_PY_FASTCALL_SMALL_STACK * 2]Value
	var stack []Value
	// allocate additional space for temporary new keys
	init_stack_size := tot_nargskw + nkwds
	if init_stack_size <= len(small_stack) {
		stack = small_stack[:init_stack_size]
	} else {
		stack = make([]Value, init_stack_size)
	}

	/* Copy keywords to stack */
	/* stack is now         [<positionals>, <pto_kwds>, <kwds>, <kwds_keys>]
	 * Will resize later to [<positionals>, <merged_kwds>] */
	var key, val Value

	/* Merge kw to pto_kw or add to tail (if not duplicate) */
	n_tail := 0
	for i := 0; i < nkwds; i++ {
		key = PyTuple_GET_ITEM(kwnames, i)
		val = args[nargs+i]
		contains := PyDict_Contains(ts, partial_keywords, key)
		if contains < 0 {
			return NULL
		} else if contains == 1 {
			if pto_kw_merged.IsNULL() {
				pto_kw_merged = PyDict_Copy(ts, partial_keywords)
				if pto_kw_merged.IsNULL() {
					return NULL
				}
			}
			if PyDict_SetItem(ts, pto_kw_merged, key, val) < 0 {
				return NULL
			}
		} else {
			/* Copy keyword tail to stack */
			stack[tot_nargs+pto_nkwds+n_tail] = val
			stack[tot_nargskw+n_tail] = key
			n_tail++
		}
	}
	n_merges := nkwds - n_tail

	/* Create total kwnames */
	tot_kwnames = PyTuple_New(tot_nkwds - n_merges)
	for i := 0; i < n_tail; i++ {
		key = stack[tot_nargskw+i]
		PyTuple_SET_ITEM(tot_kwnames, pto_nkwds+i, key)
	}

	/* Copy pto_keywords with overlapping call keywords merged
	 * Note, tail is already coppied. */
	pos, i := 0, 0
	keyword_dict := partial_keywords
	if n_merges != 0 {
		keyword_dict = pto_kw_merged
	}
	for PyDict_Next(keyword_dict, &pos, &key, &val) {
		// orochi: a hash or an equality of a keyword can have changed
		// the keywords of the partial, and C writes past the stack
		// then.
		if i >= pto_nkwds {
			break
		}
		PyTuple_SET_ITEM(tot_kwnames, i, key)
		stack[tot_nargs+i] = val
		i++
	}
	if i != pto_nkwds {
		PyErr_SetString(ts, PyExc_RuntimeError, "dictionary changed size during iteration")
		return NULL
	}

	/* orochi: the stack loses its keys here, as C's resize does. */
	stack = stack[:tot_nargskw-n_merges]

	/* Copy Positionals to stack */
	if pto_phcount != 0 {
		partial_fill_placeholders(stack, pto_args, pto.placeholder, args[:nargs])
	} else {
		copy(stack, pto_args)
		copy(stack[pto_nargs:], args[:nargs])
	}

	// tot_nargs, the number of positional arguments of the call, is
	// len(stack) - len(tot_kwnames) here (orochi: a vectorcall takes no
	// count).
	if partial_callee_recurses(partial_function) {
		return vectorcallStack(ts, partial_function, stack, tot_kwnames) // _PyObject_VectorcallTstate
	}
	return partial_vectorcall_recursive(ts, partial_function, stack, tot_kwnames)
}

/* Set pto->vectorcall depending on the parameters of the partial object */
func partial_setvectorcall(pto *partialobject) {
	if PyVectorcall_Function(pto.fn) == nil {
		/* Don't use vectorcall if the underlying function doesn't support it */
		pto.vectorcall = nil
	} else {
		/* We could have a special case if there are no arguments,
		 * but that is unlikely (why use partial without arguments?),
		 * so we don't optimize that */
		pto.vectorcall = partial_vectorcall
	}
}

// Not converted to argument clinic, because of `*args, **kwargs` arguments.
func partial_call(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	pto := partialobject_CAST(self)

	// orochi: the function and the arguments are read together with the count
	// of the placeholders, before the merge of the keywords: an __eq__ of a
	// keyword can change the partial (partial.__setstate__). C reads them
	// after the merge.
	partial_function := pto.fn
	pto_args := asTuple(pto.args)

	nargs := PyTuple_GET_SIZE(args)
	pto_phcount := pto.phcount
	if nargs < pto_phcount {
		PyErr_Format(ts, PyExc_TypeError,
			"missing positional arguments in 'partial' call; "+
				"expected at least %zd, got %zd", pto_phcount, nargs)
		return NULL
	}

	/* Merge keywords */
	var tot_kw *DictObject
	if PyDict_GET_SIZE(asDict(pto.kw)) == 0 {
		/* kwargs can be NULL */
		tot_kw = kwargs
	} else {
		/* bpo-27840, bpo-29318: dictionary of keyword parameters must be
		   copied, because a function using "**kwargs" can modify the
		   dictionary. */
		copied := PyDict_Copy(ts, pto.kw)
		if copied.IsNULL() {
			return NULL
		}
		tot_kw = asDict(copied)

		if kwargs != nil {
			if PyDict_Merge(ts, copied, kwargs.value(), 1) != 0 {
				return NULL
			}
		}
	}

	/* Merge positional arguments */
	var tot_args Value
	if pto_phcount != 0 {
		pto_nargs := PyTuple_GET_SIZE(pto_args)
		tot_nargs := pto_nargs + nargs - pto_phcount
		t := PyTuple_New(tot_nargs)
		var item Value
		j := 0 // New args index
		for i := 0; i < pto_nargs; i++ {
			item = PyTuple_GET_ITEM(pto_args, i)
			if Is(item, pto.placeholder) {
				item = PyTuple_GET_ITEM(args, j)
				j += 1
			}
			PyTuple_SET_ITEM(t, i, item)
		}
		for i := pto_nargs; i < tot_nargs; i++ {
			item = PyTuple_GET_ITEM(args, j)
			PyTuple_SET_ITEM(t, i, item)
			j += 1
		}
		tot_args = t.value()
	} else {
		/* Note: tupleconcat() is optimized for empty tuples */
		tot_args = PySequence_Concat(ts, pto_args.value(), args.value())
		if tot_args.IsNULL() {
			return NULL
		}
	}

	res := PyObject_Call(ts, partial_function, asTuple(tot_args), tot_kw)
	return res
}

// partial_tp_call is the TpCall of partial: the vectorcall of the instance
// when partial_setvectorcall set one, else partial_call with a tuple and a
// dict, as CPython's call functions call a type of
// Py_TPFLAGS_HAVE_VECTORCALL (orochi: see the header).
func partial_tp_call(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	if vc := partialobject_CAST(callable).vectorcall; vc != nil {
		return vc(ts, callable, args, kwnames)
	}
	return callTupleDict(ts, partial_call, callable, args, kwnames)
}

const partial_doc = "partial(func, /, *args, **keywords)\n--\n\n" +
	"Create a new function with partial application of the given arguments\n" +
	"and keywords."

// The members of partial: C's OFF(x) is offsetof(partialobject, x).
// __weaklistoffset__ and __dictoffset__ are tp_weaklistoffset and
// tp_dictoffset of the type (orochi: see the header).
var partial_memberlist = []PyMemberDef{
	readonlyMember(objectMember("func", func(p *partialobject) *Value { return &p.fn },
		"function object to use in future partial calls")),
	readonlyMember(objectMember("args", func(p *partialobject) *Value { return &p.args },
		"tuple of arguments to future partial calls")),
	readonlyMember(objectMember("keywords", func(p *partialobject) *Value { return &p.kw },
		"dictionary of keyword arguments to future partial calls")),
	vectorcalloffsetMember(func(p *partialobject) *vectorcallfunc { return &p.vectorcall }),
}

var partial_getsetlist = []PyGetSetDef{
	{Name: "__dict__", Get: PyObject_GenericGetDict, Set: PyObject_GenericSetDict},
}

// partial_repr is repr(partial): module.qualname(fn, args..., key=value...).
func partial_repr(ts *ThreadState, self Value) Value {
	pto := partialobject_CAST(self)
	result := NULL
	var arglist, mod, name Value
	var i, n int
	var key, value Value
	var status int
	var fn, args, kw Value
	var error_ int

	status = Py_ReprEnter(ts, self)
	if status != 0 {
		if status < 0 {
			return NULL
		}
		return PyUnicode_FromString("...")
	}
	/* Reference arguments in case they change */
	fn = pto.fn
	args = pto.args
	kw = pto.kw

	arglist = unicode_empty.value() // Py_GetConstant(Py_CONSTANT_EMPTY_STR)
	/* Pack positional arguments */
	n = PyTuple_GET_SIZE(asTuple(args))
	for i = 0; i < n; i++ {
		arglist = PyUnicode_FromFormat(ts, "%U, %R", arglist,
			PyTuple_GET_ITEM(asTuple(args), i))
		if arglist.IsNULL() {
			goto done
		}
	}
	/* Pack keyword arguments */
	error_ = 0
	for i = 0; PyDict_Next(kw, &i, &key, &value); {
		/* Prevent key.__str__ from deleting the value. */
		arglist = PyUnicode_FromFormat(ts, "%U, %S=%R", arglist,
			key, value)
		if arglist.IsNULL() {
			error_ = 1
			break
		}
	}
	if error_ != 0 {
		goto done
	}

	mod = PyType_GetModuleName(ts, Py_TYPE(self))
	if mod.IsNULL() {
		goto done
	}

	name = PyType_GetQualName(ts, Py_TYPE(self))
	if name.IsNULL() {
		goto done
	}

	result = PyUnicode_FromFormat(ts, "%S.%S(%R%U)", mod, name, fn, arglist)
done:
	Py_ReprLeave(ts, self)
	return result
}

/* Pickle strategy:
   __reduce__ by itself doesn't support getting kwargs in the unpickle
   operation so we define a __setstate__ that replaces all the information
   about the partial.  If we only replaced part of it someone would use
   it as a hook to do strange things.
*/

// partial_reduce is partial.__reduce__().
func partial_reduce(ts *ThreadState, self Value) Value {
	pto := partialobject_CAST(self)
	dict := Py_None
	if pto.dict != nil {
		dict = pto.dict.value()
	}
	// orochi: Py_BuildValue("O(O)(OOOO)", ...) builds the tuples from its
	// format.
	return PyTuple_Pack(typeValue(Py_TYPE(self)), PyTuple_Pack(pto.fn),
		PyTuple_Pack(pto.fn, pto.args, pto.kw, dict))
}

// partial_setstate is partial.__setstate__(state).
func partial_setstate(ts *ThreadState, self, state Value) Value {
	pto := partialobject_CAST(self)
	var fn, fnargs, kw, dict Value

	if !PyTuple_Check(state) {
		PyErr_SetString(ts, PyExc_TypeError, "invalid partial state")
		return NULL
	}
	if !PyArg_ParseTuple(ts, asTuple(state), "OOOO", &fn, &fnargs, &kw, &dict) ||
		!PyCallable_Check(fn) ||
		!PyTuple_Check(fnargs) ||
		(!Is(kw, Py_None) && !PyDict_Check(kw)) ||
		(!Is(dict, Py_None) && !PyDict_Check(dict)) {
		PyErr_SetString(ts, PyExc_TypeError, "invalid partial state")
		return NULL
	}

	// orochi: C makes the exact tuple after it has counted the placeholders,
	// but the __iter__ of a subclass can give other items, and partial_call
	// relies on the count.
	if !PyTuple_CheckExact(fnargs) {
		fnargs = PySequence_Tuple(ts, fnargs)
		if fnargs.IsNULL() {
			return NULL
		}
	}

	nargs := PyTuple_GET_SIZE(asTuple(fnargs))
	if nargs != 0 && Is(PyTuple_GET_ITEM(asTuple(fnargs), nargs-1), pto.placeholder) {
		PyErr_SetString(ts, PyExc_TypeError,
			"trailing Placeholders are not allowed")
		return NULL
	}
	/* Count placeholders */
	phcount := 0
	for i := 0; i < nargs-1; i++ {
		if Is(PyTuple_GET_ITEM(asTuple(fnargs), i), pto.placeholder) {
			phcount++
		}
	}

	if Is(kw, Py_None) {
		kw = PyDict_New()
	} else if !PyDict_CheckExact(kw) {
		kw = PyDict_Copy(ts, kw)
	}
	if kw.IsNULL() {
		return NULL
	}

	var d *DictObject
	if !Is(dict, Py_None) {
		d = asDict(dict)
	}
	pto.fn = fn
	pto.args = fnargs
	pto.kw = kw
	pto.phcount = phcount
	pto.dict = d
	partial_setvectorcall(pto)
	return Py_None
}

var partial_methods = []PyMethodDef{
	{MlName: "__reduce__", MlMeth: methNoargs(partial_reduce), MlFlags: METH_NOARGS},
	{MlName: "__setstate__", MlMeth: methO(partial_setstate), MlFlags: METH_O},
	{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias),
		MlFlags: METH_O | METH_CLASS,
		MlDoc:   "partial is generic over the wrapped function's return type"},
}

/* cmp_to_key ***************************************************************/

// keyobject is an instance of functools.KeyWrapper.
type keyobject struct {
	Object
	cmp    Value
	object Value
}

func keyobject_CAST(op Value) *keyobject { return cast[keyobject](op.O) }

// keyobject_type is functools.KeyWrapper (orochi: a static type, see the
// header).
var keyobject_type TypeObject

var keyobject_members = []PyMemberDef{
	objectMember("obj", func(k *keyobject) *Value { return &k.object },
		"Value wrapped by a key function."),
}

// keyobject_text_signature is KeyWrapper.__text_signature__.
func keyobject_text_signature(ts *ThreadState, self Value, ignored any) Value {
	return PyUnicode_FromString("(obj)")
}

var keyobject_getset = []PyGetSetDef{
	{Name: "__text_signature__", Get: keyobject_text_signature},
}

// keyobject_call is the tp_call of KeyWrapper: a new key of obj with the
// same comparison function.
func keyobject_call(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	var object Value
	var result *keyobject
	kwargs := []string{"obj"}
	ko := keyobject_CAST(self)

	if !PyArg_ParseTupleAndKeywords(ts, args, kwds, "O:K", kwargs, &object) {
		return NULL
	}

	result = &keyobject{Object: Object{ObType: Py_TYPE(self)}} // PyObject_GC_New(keyobject, Py_TYPE(ko))
	result.cmp = ko.cmp
	result.object = object
	return valueOf(result)
}

// keyobject_tp_call is the TpCall of KeyWrapper: keyobject_call with a
// tuple and a dict, as _PyObject_MakeTpCall calls it (orochi: see the
// header).
func keyobject_tp_call(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	return callTupleDict(ts, keyobject_call, callable, args, kwnames)
}

// keyobject_richcompare compares two keys with the comparison function.
func keyobject_richcompare(ts *ThreadState, self, other Value, op int) Value {
	if !Py_IS_TYPE(other, Py_TYPE(self)) {
		PyErr_Format(ts, PyExc_TypeError, "other argument must be K instance")
		return NULL
	}

	lhs := keyobject_CAST(self)
	rhs := keyobject_CAST(other)

	compare := lhs.cmp
	x := lhs.object
	y := rhs.object
	if x.IsNULL() || y.IsNULL() {
		PyErr_Format(ts, PyExc_AttributeError, "object")
		return NULL
	}

	/* Call the user's comparison function and translate the 3-way
	 * result into true or false (or error).
	 */
	args := []Value{x, y}
	res := PyObject_Vectorcall(ts, compare, args, nil)
	if res.IsNULL() {
		return NULL
	}

	answer := PyObject_RichCompare(ts, res, _PyLong_GetZero(), op)
	return answer
}

/*[clinic input]
_functools.cmp_to_key

    mycmp: object
        Function that compares two objects.

Convert a cmp= function into a key= function.
[clinic start generated code]*/

func _functools_cmp_to_key_impl(ts *ThreadState, module, mycmp Value) Value {
	var object *keyobject
	var state *_functools_state

	state = get_functools_state(ts, module)
	object = &keyobject{Object: Object{ObType: state.keyobject_type}} // PyObject_GC_New(keyobject, state->keyobject_type)
	object.cmp = mycmp
	object.object = NULL
	return valueOf(object)
}

const _functools_cmp_to_key__doc__ = "cmp_to_key($module, /, mycmp)\n" +
	"--\n" +
	"\n" +
	"Convert a cmp= function into a key= function.\n" +
	"\n" +
	"  mycmp\n" +
	"    Function that compares two objects."

var _functools_cmp_to_key_parser = _PyArg_Parser{keywords: []string{"mycmp"}, fname: "cmp_to_key"}

// _functools_cmp_to_key is the parsing of cmp_to_key's arguments that
// Argument Clinic generates.
func _functools_cmp_to_key(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var mycmp Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_functools_cmp_to_key_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	mycmp = args[0]
	return_value = _functools_cmp_to_key_impl(ts, module, mycmp)

exit:
	return return_value
}

/* reduce (used to be a builtin) ********************************************/

/*[clinic input]
_functools.reduce

    function as func: object
    iterable as seq: object
    /
    initial as result: object = NULL

Apply a function of two arguments cumulatively to the items of an iterable, from left to right.

This effectively reduces the iterable to a single value.  If initial is
present, it is placed before the items of the iterable in the
calculation, and serves as a default when the iterable is empty.

For example, reduce(lambda x, y: x+y, [1, 2, 3, 4, 5])
calculates ((((1 + 2) + 3) + 4) + 5).
[clinic start generated code]*/

func _functools_reduce_impl(ts *ThreadState, module, func_, seq, result Value) Value {
	var args *TupleObject
	var it Value

	it = PyObject_GetIter(ts, seq)
	if it.IsNULL() {
		if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			PyErr_SetString(ts, PyExc_TypeError,
				"reduce() arg 2 must support iteration")
		}
		return NULL
	}

	args = PyTuple_New(2)

	for {
		var op2 Value

		if _Py_CheckVisit(ts) {
			return NULL
		}

		// orochi: _PyObject_IsUniquelyReferenced(args) is never true (see
		// the header): each call gets a new tuple, as CPython makes one
		// when something still refers to the previous one.
		args = PyTuple_New(2)

		op2 = PyIter_Next(ts, it)
		if op2.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				goto Fail
			}
			break
		}

		if result.IsNULL() {
			result = op2
		} else {
			/* Update the args tuple in-place */
			args.ObItem[0] = result // Py_XSETREF(_PyTuple_ITEMS(args)[0], result)
			args.ObItem[1] = op2    // Py_XSETREF(_PyTuple_ITEMS(args)[1], op2)
			if result = PyObject_Call(ts, func_, args, nil); result.IsNULL() {
				goto Fail
			}
			// bpo-42536: The GC may have untracked this args tuple. Since we're
			// recycling it, make sure it's tracked again:
			// orochi: _PyTuple_Recycle(args) only does that, which Go's
			// collector does not need.
		}
	}

	if result.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError,
			"reduce() of empty iterable with no initial value")
	}

	return result

Fail:
	return NULL
}

const _functools_reduce__doc__ = "reduce($module, function, iterable, /,\n" +
	"       initial=functools._initial_missing)\n" +
	"--\n" +
	"\n" +
	"Apply a function of two arguments cumulatively to the items of an iterable, from left to right.\n" +
	"\n" +
	"This effectively reduces the iterable to a single value.  If initial is\n" +
	"present, it is placed before the items of the iterable in the\n" +
	"calculation, and serves as a default when the iterable is empty.\n" +
	"\n" +
	"For example, reduce(lambda x, y: x+y, [1, 2, 3, 4, 5])\n" +
	"calculates ((((1 + 2) + 3) + 4) + 5)."

var _functools_reduce_parser = _PyArg_Parser{keywords: []string{"", "", "initial"}, fname: "reduce"}

// _functools_reduce is the parsing of reduce's arguments that Argument
// Clinic generates.
func _functools_reduce(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := len(args) - 2 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 2
	var func_, seq Value
	result := NULL

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_functools_reduce_parser,
		/*minpos*/ 2 /*maxpos*/, 3 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	func_ = args[0]
	seq = args[1]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	result = args[2]
skip_optional_pos:
	return_value = _functools_reduce_impl(ts, module, func_, seq, result)

exit:
	return return_value
}

/* lru_cache object **********************************************************/

/* There are four principal algorithmic differences from the pure python version:

   1). The C version relies on the GIL instead of having its own reentrant lock.

   2). The prev/next link fields use borrowed references.

   3). For a full cache, the pure python version rotates the location of the
       root entry so that it never has to move individual links and it can
       limit updates to just the key and result fields.  However, in the C
       version, links are temporarily removed while the cache dict updates are
       occurring. Afterwards, they are appended or prepended back into the
       doubly-linked lists.

   4)  In the Python version, the _HashSeq class is used to prevent __hash__
       from being called more than once.  In the C version, the "known hash"
       variants of dictionary calls as used to the same effect.

*/

// lru_list_elem is a link of the list of an lru cache, and the value of its
// key in the cache dict.
type lru_list_elem struct {
	Object
	prev, next  *lru_list_elem /* borrowed links */
	hash        Py_hash_t
	key, result Value
}

func lru_list_elem_CAST(op Value) *lru_list_elem { return cast[lru_list_elem](op.O) }

// lru_list_elem_type is functools._lru_list_elem (orochi: a static type,
// see the header).
var lru_list_elem_type TypeObject

// lru_cache_ternaryfunc is the caching function of an lru cache.
type lru_cache_ternaryfunc func(ts *ThreadState, self *lru_cache_object, args *TupleObject, kwds *DictObject) Value

// lru_cache_object is an instance of functools._lru_cache_wrapper.
type lru_cache_object struct {
	root    lru_list_elem /* includes PyObject_HEAD */
	wrapper lru_cache_ternaryfunc
	typed   int
	cache   Value
	hits    int
	func_   Value // C's func
	maxsize int
	misses  int
	/* the kwd_mark is used delimit args and keywords in the cache keys */
	kwd_mark           Value
	lru_list_elem_type *TypeObject
	cache_info_type    Value
	dict               *DictObject
	weakreflist        *weakrefList
}

func lru_cache_object_CAST(op Value) *lru_cache_object { return cast[lru_cache_object](op.O) }

// lru_cache_type is functools._lru_cache_wrapper (orochi: a static type,
// see the header).
var lru_cache_type TypeObject

// lru_cache_make_key returns the key of the cache for a call with args and
// kwds.
func lru_cache_make_key(kwd_mark Value, args *TupleObject, kwds *DictObject, typed int) Value {
	var key, keyword, value Value
	var key_size, pos, key_pos, kwds_size int

	if kwds != nil {
		kwds_size = PyDict_GET_SIZE(kwds)
	}

	/* short path, key will match args anyway, which is a tuple */
	if typed == 0 && kwds_size == 0 {
		if PyTuple_GET_SIZE(args) == 1 {
			key = PyTuple_GET_ITEM(args, 0)
			if PyUnicode_CheckExact(key) || PyLong_CheckExact(key) {
				/* For common scalar keys, save space by
				   dropping the enclosing args tuple  */
				return key
			}
		}
		return args.value()
	}

	key_size = PyTuple_GET_SIZE(args)
	if kwds_size != 0 {
		key_size += kwds_size*2 + 1
	}
	if typed != 0 {
		key_size += PyTuple_GET_SIZE(args) + kwds_size
	}

	k := PyTuple_New(key_size)

	key_pos = 0
	for pos = 0; pos < PyTuple_GET_SIZE(args); pos++ {
		item := PyTuple_GET_ITEM(args, pos)
		PyTuple_SET_ITEM(k, key_pos, item)
		key_pos++
	}
	if kwds_size != 0 {
		PyTuple_SET_ITEM(k, key_pos, kwd_mark)
		key_pos++
		for pos = 0; PyDict_Next(kwds.value(), &pos, &keyword, &value); {
			PyTuple_SET_ITEM(k, key_pos, keyword)
			key_pos++
			PyTuple_SET_ITEM(k, key_pos, value)
			key_pos++
		}
	}
	if typed != 0 {
		for pos = 0; pos < PyTuple_GET_SIZE(args); pos++ {
			item := typeValue(Py_TYPE(PyTuple_GET_ITEM(args, pos)))
			PyTuple_SET_ITEM(k, key_pos, item)
			key_pos++
		}
		if kwds_size != 0 {
			for pos = 0; PyDict_Next(kwds.value(), &pos, &keyword, &value); {
				item := typeValue(Py_TYPE(value))
				PyTuple_SET_ITEM(k, key_pos, item)
				key_pos++
			}
		}
	}
	return k.value()
}

// uncached_lru_cache_wrapper is the caching function of maxsize 0: a call
// that counts a miss.
func uncached_lru_cache_wrapper(ts *ThreadState, self *lru_cache_object, args *TupleObject, kwds *DictObject) Value {
	var result Value

	self.misses += 1 // FT_ATOMIC_ADD_SSIZE(self->misses, 1)
	result = PyObject_Call(ts, self.func_, args, kwds)
	if result.IsNULL() {
		return NULL
	}
	return result
}

// infinite_lru_cache_wrapper is the caching function of maxsize None: a
// dict of the results, which only grows.
func infinite_lru_cache_wrapper(ts *ThreadState, self *lru_cache_object, args *TupleObject, kwds *DictObject) Value {
	var result Value
	var hash Py_hash_t
	key := lru_cache_make_key(self.kwd_mark, args, kwds, self.typed)
	if key.IsNULL() {
		return NULL
	}
	hash = PyObject_Hash(ts, key)
	if hash == -1 {
		return NULL
	}
	res := _PyDict_GetItemRef_KnownHash(ts, asDict(self.cache), key, hash, &result)
	if res > 0 {
		self.hits += 1 // FT_ATOMIC_ADD_SSIZE(self->hits, 1)
		return result
	}
	if res < 0 {
		return NULL
	}
	self.misses += 1 // FT_ATOMIC_ADD_SSIZE(self->misses, 1)
	result = PyObject_Call(ts, self.func_, args, kwds)
	if result.IsNULL() {
		return NULL
	}
	if _PyDict_SetItem_KnownHash(ts, self.cache, key, result, hash) < 0 {
		return NULL
	}
	return result
}

// lru_cache_extract_link takes link out of its list.
func lru_cache_extract_link(link *lru_list_elem) {
	link_prev := link.prev
	link_next := link.next
	link_prev.next = link.next
	link_next.prev = link.prev
}

// lru_cache_append_link puts link at the end of the list of self (the most
// recently used).
func lru_cache_append_link(self *lru_cache_object, link *lru_list_elem) {
	root := &self.root
	last := root.prev
	root.prev = link
	last.next = link
	link.prev = last
	link.next = root
}

// lru_cache_prepend_link puts link at the start of the list of self (the
// least recently used).
func lru_cache_prepend_link(self *lru_cache_object, link *lru_list_elem) {
	root := &self.root
	first := root.next
	root.next = link
	first.prev = link
	link.prev = root
	link.next = first
}

/* General note on reentrancy:

   There are four dictionary calls in the bounded_lru_cache_wrapper():
   1) The initial check for a cache match.  2) The post user-function
   check for a cache match.  3) The deletion of the oldest entry.
   4) The addition of the newest entry.

   In all four calls, we have a known hash which lets use avoid a call
   to __hash__().  That leaves only __eq__ as a possible source of a
   reentrant call.

   The __eq__ method call is always made for a cache hit (dict access #1).
   Accordingly, we have make sure not modify the cache state prior to
   this call.

   The __eq__ method call is never made for the deletion (dict access #3)
   because it is an identity match.

   For the other two accesses (#2 and #4), calls to __eq__ only occur
   when some other entry happens to have an exactly matching hash (all
   64-bits).  Though rare, this can happen, so we have to make sure to
   either call it at the top of its code path before any cache
   state modifications (dict access #2) or be prepared to restore
   invariants at the end of the code path (dict access #4).

   Another possible source of reentrancy is a decref which can trigger
   arbitrary code execution.  To make the code easier to reason about,
   the decrefs are deferred to the end of the each possible code path
   so that we know the cache is a consistent state.
*/

// bounded_lru_cache_get_lock_held looks up the call in the cache of self:
// it returns 1 with *result set for a hit, 0 for a miss (with *key and
// *hash set for bounded_lru_cache_update_lock_held), -1 on error.
func bounded_lru_cache_get_lock_held(ts *ThreadState, self *lru_cache_object, args *TupleObject, kwds *DictObject,
	result *Value, key *Value, hash *Py_hash_t) int {
	var link *lru_list_elem

	key_ := lru_cache_make_key(self.kwd_mark, args, kwds, self.typed)
	*key = key_
	if key_.IsNULL() {
		return -1
	}
	hash_ := PyObject_Hash(ts, key_)
	*hash = hash_
	if hash_ == -1 {
		return -1 /* dead reference left in *key, is not used */
	}
	var linkv Value
	res := _PyDict_GetItemRef_KnownHash_LockHeld(ts, asDict(self.cache), key_, hash_, &linkv)
	if res > 0 {
		link = lru_list_elem_CAST(linkv)
		lru_cache_extract_link(link)
		lru_cache_append_link(self, link)
		*result = link.result
		self.hits += 1 // FT_ATOMIC_ADD_SSIZE(self->hits, 1)
		return 1
	}
	if res < 0 {
		return -1
	}
	self.misses += 1 // FT_ATOMIC_ADD_SSIZE(self->misses, 1)
	return 0
}

// bounded_lru_cache_update_lock_held puts result in the cache of self
// under key after a miss, evicting the least recently used link when the
// cache is full, and returns result (NULL on error).
func bounded_lru_cache_update_lock_held(ts *ThreadState, self *lru_cache_object,
	result, key Value, hash Py_hash_t) Value {
	var link *lru_list_elem
	var testresult Value
	var res int

	if result.IsNULL() {
		return NULL
	}
	res = _PyDict_GetItemRef_KnownHash_LockHeld(ts, asDict(self.cache), key, hash,
		&testresult)
	if res > 0 {
		/* Getting here means that this same key was added to the cache
		   during the PyObject_Call().  Since the link update is already
		   done, we need only return the computed result. */
		return result
	}
	if res < 0 {
		/* This is an unusual case since this same lookup
		   did not previously trigger an error during lookup.
		   Treat it the same as an error in user function
		   and return with the error set. */
		return NULL
	}
	/* This is the normal case.  The new key wasn't found before
	   user function call and it is still not there.  So we
	   proceed normally and update the cache with the new result. */

	if PyDict_GET_SIZE(asDict(self.cache)) < self.maxsize ||
		self.root.next == &self.root {
		/* Cache is not full, so put the result in a new link */
		link = &lru_list_elem{Object: Object{ObType: self.lru_list_elem_type}} // PyObject_New(lru_list_elem, self->lru_list_elem_type)

		link.hash = hash
		link.key = key
		link.result = result
		/* What is really needed here is a SetItem variant with a "no clobber"
		   option.  If the __eq__ call triggers a reentrant call that adds
		   this same key, then this setitem call will update the cache dict
		   with this new link, leaving the old link as an orphan (i.e. not
		   having a cache dict entry that refers to it). */
		if _PyDict_SetItem_KnownHash_LockHeld(ts, asDict(self.cache), key,
			valueOf(link), hash) < 0 {
			return NULL
		}
		lru_cache_append_link(self, link)
		return result
	}
	/* Since the cache is full, we need to evict an old key and add
	   a new key.  Rather than free the old link and allocate a new
	   one, we reuse the link for the new key and result and move it
	   to front of the cache to mark it as recently used.

	   We try to assure all code paths (including errors) leave all
	   of the links in place.  Either the link is successfully
	   updated and moved or it is restored to its old position.
	   However if an unrecoverable error is found, it doesn't
	   make sense to reinsert the link, so we leave it out
	   and the cache will no longer register as full.
	*/
	var popresult Value

	/* Extract the oldest item. */
	link = self.root.next
	lru_cache_extract_link(link)
	/* Remove it from the cache.
	   The cache dict holds one reference to the link.
	   We created one other reference when the link was created.
	   The linked list only has borrowed references. */
	res = _PyDict_Pop_KnownHash(ts, asDict(self.cache), link.key,
		link.hash, &popresult)
	if res < 0 {
		/* An error arose while trying to remove the oldest key (the one
		   being evicted) from the cache.  We restore the link to its
		   original position as the oldest link.  Then we allow the
		   error propagate upward; treating it the same as an error
		   arising in the user function. */
		lru_cache_prepend_link(self, link)
		return NULL
	}
	if res == 0 {
		/* Getting here means that the user function call or another
		   thread has already removed the old key from the dictionary.
		   This link is now an orphan.  Since we don't want to leave the
		   cache in an inconsistent state, we don't restore the link. */
		return result
	}

	/* Keep a reference to the old key and old result to prevent their
	   ref counts from going to zero during the update. That will
	   prevent potentially arbitrary object clean-up code (i.e. __del__)
	   from running while we're still adjusting the links. */
	// orochi: no counts go to zero here: the old key and result (C's
	// oldkey and oldresult) need no references.

	link.hash = hash
	link.key = key
	link.result = result
	/* Note:  The link is being added to the cache dict without the
	   prev and next fields set to valid values.   We have to wait
	   for successful insertion in the cache dict before adding the
	   link to the linked list.  Otherwise, the potentially reentrant
	   __eq__ call could cause the then orphan link to be visited. */
	if _PyDict_SetItem_KnownHash_LockHeld(ts, asDict(self.cache), key,
		valueOf(link), hash) < 0 {
		/* Somehow the cache dict update failed.  We no longer can
		   restore the old link.  Let the error propagate upward and
		   leave the cache short one link. */
		return NULL
	}
	lru_cache_append_link(self, link)
	return result
}

// bounded_lru_cache_wrapper is the caching function of a positive maxsize:
// a dict of links in a list from the least to the most recently used.
func bounded_lru_cache_wrapper(ts *ThreadState, self *lru_cache_object, args *TupleObject, kwds *DictObject) Value {
	var key, result Value
	var hash Py_hash_t
	var res int

	res = bounded_lru_cache_get_lock_held(ts, self, args, kwds, &result, &key, &hash)

	if res < 0 {
		return NULL
	}
	if res > 0 {
		return result
	}

	result = PyObject_Call(ts, self.func_, args, kwds)

	/* Note:  key will be stolen in the below function, and
	   result may be stolen or sometimes re-returned as a passthrough.
	   Treat both as being stolen.
	*/
	result = bounded_lru_cache_update_lock_held(ts, self, result, key, hash)

	return result
}

// lru_cache_new is _lru_cache_wrapper.__new__(user_function, maxsize,
// typed, cache_info_type).
func lru_cache_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kw *DictObject) Value {
	var func_, maxsize_O, cache_info_type, cachedict Value
	var typed int
	var obj *lru_cache_object
	var maxsize int
	var wrapper lru_cache_ternaryfunc
	var state *_functools_state
	keywords := []string{"user_function", "maxsize", "typed",
		"cache_info_type"}

	if !PyArg_ParseTupleAndKeywords(ts, args, kw, "OOpO:lru_cache", keywords,
		&func_, &maxsize_O, &typed,
		&cache_info_type) {
		return NULL
	}

	if !PyCallable_Check(func_) {
		PyErr_SetString(ts, PyExc_TypeError,
			"the first argument must be callable")
		return NULL
	}

	state = get_functools_state_by_type(ts, type_)
	if state == nil {
		return NULL
	}

	/* select the caching function, and make/inc maxsize_O */
	if Is(maxsize_O, Py_None) {
		wrapper = infinite_lru_cache_wrapper
		/* use this only to initialize lru_cache_object attribute maxsize */
		maxsize = -1
	} else if PyIndex_Check(maxsize_O) {
		maxsize = PyNumber_AsSsize_t(ts, maxsize_O, PyExc_OverflowError)
		if maxsize == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		if maxsize < 0 {
			maxsize = 0
		}
		if maxsize == 0 {
			wrapper = uncached_lru_cache_wrapper
		} else {
			wrapper = bounded_lru_cache_wrapper
		}
	} else {
		PyErr_SetString(ts, PyExc_TypeError, "maxsize should be integer or None")
		return NULL
	}

	if cachedict = PyDict_New(); cachedict.IsNULL() {
		return NULL
	}

	objv := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	if objv.IsNULL() {
		return NULL
	}
	obj = lru_cache_object_CAST(objv)

	obj.root.prev = &obj.root
	obj.root.next = &obj.root
	obj.wrapper = wrapper
	obj.typed = typed
	obj.cache = cachedict
	obj.func_ = func_
	obj.hits = 0
	obj.misses = 0
	obj.maxsize = maxsize
	obj.kwd_mark = state.kwd_mark
	obj.lru_list_elem_type = state.lru_list_elem_type
	obj.cache_info_type = cache_info_type
	obj.dict = nil
	obj.weakreflist = nil
	return objv
}

// lru_cache_unlink_list empties the list of self and returns its first
// link, whose list ends with a nil next, or nil when it was empty.
func lru_cache_unlink_list(self *lru_cache_object) *lru_list_elem {
	root := &self.root
	link := root.next
	if link == root {
		return nil
	}
	root.prev.next = nil
	root.prev = root
	root.next = root
	return link
}

// lru_cache_call is the tp_call of _lru_cache_wrapper: the call through
// the caching function.
func lru_cache_call(ts *ThreadState, op Value, args *TupleObject, kwds *DictObject) Value {
	self := lru_cache_object_CAST(op)
	var result Value
	result = self.wrapper(ts, self, args, kwds)
	return result
}

// lru_cache_tp_call is the TpCall of _lru_cache_wrapper: lru_cache_call
// with a tuple and a dict, as _PyObject_MakeTpCall calls it (orochi: see
// the header).
func lru_cache_tp_call(ts *ThreadState, callable Value, args []Value, kwnames *TupleObject) Value {
	if len(args) == 1 && kwnames == nil {
		if res := lru_cache_hit(ts, lru_cache_object_CAST(callable), args[0]); !res.IsNULL() {
			return res
		}
	}
	return callTupleDict(ts, lru_cache_call, callable, args, kwnames)
}

// lru_cache_hit returns the cached result of a call with the argument arg alone
// when that is the key of the cache itself (lru_cache_make_key), or NULL when the
// call has to go the general way. orochi: it needs no tuple of the arguments. The
// comparison of such a key with another key runs no Python code, so a second
// search is not seen.
func lru_cache_hit(ts *ThreadState, self *lru_cache_object, arg Value) Value {
	if self.typed != 0 || !PyUnicode_CheckExact(arg) && !PyLong_CheckExact(arg) {
		return NULL
	}
	var result Value
	if _PyDict_GetItemRef_KnownHash(ts, asDict(self.cache), arg, setHashFast(ts, arg), &result) <= 0 {
		return NULL
	}
	if self.maxsize > 0 {
		link := lru_list_elem_CAST(result)
		lru_cache_extract_link(link)
		lru_cache_append_link(self, link)
		result = link.result
	}
	self.hits++
	return result
}

// lru_cache_descr_get is _lru_cache_wrapper.__get__: the wrapper bound to
// obj as a method.
func lru_cache_descr_get(ts *ThreadState, self, obj, type_ Value) Value {
	if Is(obj, Py_None) || obj.IsNULL() {
		return self
	}
	return PyMethod_New(ts, self, obj)
}

/*[clinic input]
@critical_section
_functools._lru_cache_wrapper.cache_info

Report cache statistics
[clinic start generated code]*/

func _functools__lru_cache_wrapper_cache_info_impl(ts *ThreadState, self Value) Value {
	_self := lru_cache_object_CAST(self)
	// orochi: PyObject_CallFunction(_self->cache_info_type, "nnOn", ...)
	// and "nnnn" build the arguments from the format.
	if _self.maxsize == -1 {
		return PyObject_CallFunctionObjArgs(ts, _self.cache_info_type,
			PyLong_FromSsize_t(_self.hits),
			PyLong_FromSsize_t(_self.misses),
			Py_None,
			PyLong_FromSsize_t(PyDict_GET_SIZE(asDict(_self.cache))))
	}
	return PyObject_CallFunctionObjArgs(ts, _self.cache_info_type,
		PyLong_FromSsize_t(_self.hits),
		PyLong_FromSsize_t(_self.misses),
		PyLong_FromSsize_t(_self.maxsize),
		PyLong_FromSsize_t(PyDict_GET_SIZE(asDict(_self.cache))))
}

const _functools__lru_cache_wrapper_cache_info__doc__ = "cache_info($self, /)\n" +
	"--\n" +
	"\n" +
	"Report cache statistics"

// _functools__lru_cache_wrapper_cache_info is the wrapper of cache_info
// that Argument Clinic generates (in a critical section in C).
func _functools__lru_cache_wrapper_cache_info(ts *ThreadState, self Value) Value {
	return_value := NULL

	return_value = _functools__lru_cache_wrapper_cache_info_impl(ts, self)

	return return_value
}

/*[clinic input]
@critical_section
_functools._lru_cache_wrapper.cache_clear

Clear the cache and cache statistics
[clinic start generated code]*/

func _functools__lru_cache_wrapper_cache_clear_impl(ts *ThreadState, self Value) Value {
	_self := lru_cache_object_CAST(self)
	// orochi: lru_cache_clear_list(list), which only releases the links
	// of the unlinked list, disappears (see the header).
	lru_cache_unlink_list(_self)
	_self.hits = 0   // FT_ATOMIC_STORE_SSIZE_RELAXED(_self->hits, 0)
	_self.misses = 0 // FT_ATOMIC_STORE_SSIZE_RELAXED(_self->misses, 0)
	// orochi: C clears the dict with _PyDict_Clear_LockHeld when
	// _self->wrapper == bounded_lru_cache_wrapper, whose critical section
	// protects the dict, and else with PyDict_Clear; without critical
	// sections both are PyDict_Clear (and Go cannot compare functions).
	PyDict_Clear(_self.cache)
	return Py_None
}

const _functools__lru_cache_wrapper_cache_clear__doc__ = "cache_clear($self, /)\n" +
	"--\n" +
	"\n" +
	"Clear the cache and cache statistics"

// _functools__lru_cache_wrapper_cache_clear is the wrapper of cache_clear
// that Argument Clinic generates (in a critical section in C).
func _functools__lru_cache_wrapper_cache_clear(ts *ThreadState, self Value) Value {
	return_value := NULL

	return_value = _functools__lru_cache_wrapper_cache_clear_impl(ts, self)

	return return_value
}

// lru_cache_reduce is _lru_cache_wrapper.__reduce__(): the qualified name
// of the wrapper, which pickle finds as a global.
func lru_cache_reduce(ts *ThreadState, self Value) Value {
	return PyObject_GetAttrString(ts, self, "__qualname__")
}

// lru_cache_copy is _lru_cache_wrapper.__copy__(): the wrapper itself.
func lru_cache_copy(ts *ThreadState, self Value, args *TupleObject) Value {
	return self
}

// lru_cache_deepcopy is _lru_cache_wrapper.__deepcopy__(memo): the wrapper
// itself.
func lru_cache_deepcopy(ts *ThreadState, self Value, args *TupleObject) Value {
	return self
}

const lru_cache_doc = "Create a cached callable that wraps another function.\n" +
	"\n" +
	"user_function:      the function being cached\n" +
	"\n" +
	"maxsize:  0         for no caching\n" +
	"          None      for unlimited cache size\n" +
	"          n         for a bounded cache\n" +
	"\n" +
	"typed:    False     cache f(3) and f(3.0) as identical calls\n" +
	"          True      cache f(3) and f(3.0) as distinct calls\n" +
	"\n" +
	"cache_info_type:    namedtuple class with the fields:\n" +
	"                        hits misses currsize maxsize\n"

var (
	_FUNCTOOLS__LRU_CACHE_WRAPPER_CACHE_INFO_METHODDEF = PyMethodDef{MlName: "cache_info",
		MlMeth: methNoargs(_functools__lru_cache_wrapper_cache_info), MlFlags: METH_NOARGS,
		MlDoc: _functools__lru_cache_wrapper_cache_info__doc__}
	_FUNCTOOLS__LRU_CACHE_WRAPPER_CACHE_CLEAR_METHODDEF = PyMethodDef{MlName: "cache_clear",
		MlMeth: methNoargs(_functools__lru_cache_wrapper_cache_clear), MlFlags: METH_NOARGS,
		MlDoc: _functools__lru_cache_wrapper_cache_clear__doc__}
	_FUNCTOOLS_CMP_TO_KEY_METHODDEF = PyMethodDef{MlName: "cmp_to_key",
		MlMeth: methFastcallKw(_functools_cmp_to_key), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _functools_cmp_to_key__doc__}
	_FUNCTOOLS_REDUCE_METHODDEF = PyMethodDef{MlName: "reduce",
		MlMeth: methFastcallKw(_functools_reduce), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _functools_reduce__doc__}
)

var lru_cache_methods = []PyMethodDef{
	_FUNCTOOLS__LRU_CACHE_WRAPPER_CACHE_INFO_METHODDEF,
	_FUNCTOOLS__LRU_CACHE_WRAPPER_CACHE_CLEAR_METHODDEF,
	{MlName: "__reduce__", MlMeth: methNoargs(lru_cache_reduce), MlFlags: METH_NOARGS},
	{MlName: "__copy__", MlMeth: methVarargs(lru_cache_copy), MlFlags: METH_VARARGS},
	{MlName: "__deepcopy__", MlMeth: methVarargs(lru_cache_deepcopy), MlFlags: METH_VARARGS},
}

var lru_cache_getsetlist = []PyGetSetDef{
	{Name: "__dict__", Get: PyObject_GenericGetDict, Set: PyObject_GenericSetDict},
}

// lru_cache_memberlist, whose __dictoffset__ and __weaklistoffset__ are
// tp_dictoffset and tp_weaklistoffset of the type, is empty here (orochi:
// see the header).

/* module level code ********************************************************/

const _functools_doc = "Tools that operate on functions."

var _functools_methods = []PyMethodDef{
	_FUNCTOOLS_REDUCE_METHODDEF,
	_FUNCTOOLS_CMP_TO_KEY_METHODDEF,
}

// _functools_exec fills in the _functools module.
func _functools_exec(ts *ThreadState, module Value) int {
	// orochi: the state is the interpreter's, which _functools_get_state
	// makes the first time with kwd_mark (C's
	// _PyObject_CallNoArgs(&PyBaseObject_Type) here), the static types (C
	// makes them here with PyType_FromModuleAndSpec) and the Placeholder
	// singleton; see the header.
	state := _functools_get_state(ts)
	if state == nil {
		return -1
	}
	PyModule_SetState(module, state)

	if PyModule_AddType(ts, module, state.placeholder_type) < 0 {
		return -1
	}

	placeholder := PyObject_CallNoArgs(ts, typeValue(state.placeholder_type))
	if placeholder.IsNULL() {
		return -1
	}
	if PyModule_AddObjectRef(ts, module, "Placeholder", placeholder) < 0 {
		return -1
	}

	if PyModule_AddType(ts, module, state.partial_type) < 0 {
		return -1
	}

	if PyModule_AddType(ts, module, &lru_cache_type) < 0 {
		return -1
	}

	// keyobject_type is used only internally.
	// So we don't expose it in module namespace.

	// lru_list_elem is used only in _lru_cache_wrapper.
	// So we don't expose it in module namespace.

	return 0
}

var _functools_module = PyModuleDef{
	MName:    "_functools",
	MDoc:     _functools_doc,
	MMethods: _functools_methods,
	MExec:    _functools_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__functools makes the _functools module.
func PyInit__functools(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_functools_module)
}

func init() {
	// placeholder_type_slots and placeholder_type_spec.
	placeholder_type = TypeObject{
		TpName:      "functools._PlaceholderType",
		specSlots:   true,
		TpBasicsize: 16, // sizeof(placeholderobject)
		TpRepr:      placeholder_repr,
		TpDoc:       placeholder_doc,
		TpMethods:   placeholder_methods,
		TpNew:       placeholder_new,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_HAVE_GC,
		layout:      layoutOf[placeholderobject](0),
	}

	// partial_type_slots and partial_type_spec.
	partial_type = TypeObject{
		TpName:           "functools.partial",
		specSlots:        true,
		TpBasicsize:      80, // sizeof(partialobject)
		TpRepr:           partial_repr,
		TpCall:           partial_tp_call,
		TpGetattro:       PyObject_GenericGetAttr,
		TpSetattro:       PyObject_GenericSetAttr,
		TpDoc:            partial_doc,
		TpMethods:        partial_methods,
		TpMembers:        partial_memberlist,
		TpGetset:         partial_getsetlist,
		TpDescrGet:       partial_descr_get,
		TpNew:            partial_new,
		TpDictoffset:     40, // offsetof(partialobject, dict): __dictoffset__
		TpWeaklistoffset: 48, // offsetof(partialobject, weakreflist): __weaklistoffset__
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_VECTORCALL |
			Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOfWeak(unsafe.Offsetof(partialobject{}.dict),
			func(p *partialobject) **weakrefList { return &p.weakreflist }),
	}

	// keyobject_type_slots and keyobject_type_spec.
	keyobject_type = TypeObject{
		TpName:        "functools.KeyWrapper",
		specSlots:     true,
		TpBasicsize:   32, // sizeof(keyobject)
		TpCall:        keyobject_tp_call,
		TpGetattro:    PyObject_GenericGetAttr,
		TpRichcompare: keyobject_richcompare,
		TpMembers:     keyobject_members,
		TpGetset:      keyobject_getset,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_DISALLOW_INSTANTIATION |
			Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOf[keyobject](0),
	}

	// lru_list_elem_type_slots and lru_list_elem_type_spec.
	lru_list_elem_type = TypeObject{
		TpName:      "functools._lru_list_elem",
		specSlots:   true,
		TpBasicsize: 56, // sizeof(lru_list_elem)
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_DISALLOW_INSTANTIATION |
			Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOf[lru_list_elem](0),
	}

	// lru_cache_type_slots and lru_cache_type_spec.
	lru_cache_type = TypeObject{
		TpName:           "functools._lru_cache_wrapper",
		specSlots:        true,
		TpBasicsize:      152, // sizeof(lru_cache_object)
		TpCall:           lru_cache_tp_call,
		TpDoc:            lru_cache_doc,
		TpMethods:        lru_cache_methods,
		TpGetset:         lru_cache_getsetlist,
		TpDescrGet:       lru_cache_descr_get,
		TpNew:            lru_cache_new,
		TpDictoffset:     136, // offsetof(lru_cache_object, dict): __dictoffset__
		TpWeaklistoffset: 144, // offsetof(lru_cache_object, weakreflist): __weaklistoffset__
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_METHOD_DESCRIPTOR | Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOfWeak(unsafe.Offsetof(lru_cache_object{}.dict),
			func(o *lru_cache_object) **weakrefList { return &o.weakreflist }),
	}

	registerStaticType(&placeholder_type)
	registerStaticType(&partial_type)
	registerStaticType(&keyobject_type)
	registerStaticType(&lru_list_elem_type)
	registerStaticType(&lru_cache_type)

	PyImport_AppendInittab("_functools", PyInit__functools)
}
