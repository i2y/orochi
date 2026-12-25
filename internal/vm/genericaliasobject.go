// Translates Objects/genericaliasobject.c of CPython 3.15.3: types.GenericAlias
// (list[int] and the like), the generic alias iterator (which makes the
// starred alias *tuple[int]), Py_GenericAlias, _Py_make_parameters and
// _Py_subs_parameters. The reprs of GenericAlias and Union use
// _Py_typing_type_repr of Objects/typevarobject.c (typevarobject.go).
//
// orochi: deallocation, GC traversal and clearing disappear;
// weakreflist is a list of weak references of weakrefobject.go.

package vm

import "math"

// gaobject is a GenericAlias.
type gaobject struct {
	Object
	origin      Value
	args        Value
	parameters  Value
	weakreflist *weakrefList
	// Whether we're a starred type, e.g. *tuple[int].
	starred    bool
	vectorcall vectorcallfunc
}

// gaiterobject is the iterator of a GenericAlias.
type gaiterobject struct {
	Object
	obj Value // Set to NULL when iterator is exhausted
}

// Py_GenericAliasType is types.GenericAlias.
var Py_GenericAliasType TypeObject

// _Py_GenericAliasIterType is the type of the iterators of GenericAlias.
var _Py_GenericAliasIterType TypeObject

// _PyGenericAlias_Check reports whether op is a GenericAlias (of
// pycore_unionobject.h).
func _PyGenericAlias_Check(op Value) bool { return PyObject_TypeCheck(op, &Py_GenericAliasType) }

// ga_repr_items_list writes the list p of type arguments (those of a
// ParamSpec) as [a, b].
func ga_repr_items_list(ts *ThreadState, writer *PyUnicodeWriter, p Value) int {
	length := PyList_GET_SIZE(asList(p))

	if _Py_CheckVisits(ts, length) || PyUnicodeWriter_WriteChar(ts, writer, '[') < 0 {
		return -1
	}

	for i := 0; i < length; i++ {
		if i > 0 {
			if PyUnicodeWriter_WriteASCII(ts, writer, ", ") < 0 {
				return -1
			}
		}
		item := PyList_GetItemRef(ts, p, i)
		if item.IsNULL() {
			return -1 // list can be mutated in a callback
		}
		if _Py_typing_type_repr(ts, writer, item) < 0 {
			return -1
		}
	}

	if PyUnicodeWriter_WriteChar(ts, writer, ']') < 0 {
		return -1
	}

	return 0
}

// ga_repr is repr(GenericAlias): list[int], *tuple[int], tuple[()].
func ga_repr(ts *ThreadState, self Value) Value {
	alias := cast[gaobject](self.O)
	length := PyTuple_GET_SIZE(asTuple(alias.args))
	if _Py_CheckVisits(ts, 1+length) {
		return NULL
	}

	// Estimation based on the shortest format: "int[int, int, int]"
	estimate := length
	if length <= math.MaxInt/5 {
		estimate = length * 5
	}
	estimate = 3 + 1 + estimate + 1
	writer := PyUnicodeWriter_Create(ts, estimate)
	if writer == nil {
		return NULL
	}

	if alias.starred {
		if PyUnicodeWriter_WriteChar(ts, writer, '*') < 0 {
			goto error
		}
	}
	if _Py_typing_type_repr(ts, writer, alias.origin) < 0 {
		goto error
	}
	if PyUnicodeWriter_WriteChar(ts, writer, '[') < 0 {
		goto error
	}
	for i := 0; i < length; i++ {
		if i > 0 {
			if PyUnicodeWriter_WriteASCII(ts, writer, ", ") < 0 {
				goto error
			}
		}
		p := PyTuple_GET_ITEM(asTuple(alias.args), i)
		if PyList_CheckExact(p) {
			// Looks like we are working with ParamSpec's list of type args:
			if ga_repr_items_list(ts, writer, p) < 0 {
				goto error
			}
		} else if _Py_typing_type_repr(ts, writer, p) < 0 {
			goto error
		}
	}
	if length == 0 {
		// for something like tuple[()] we should print a "()"
		if PyUnicodeWriter_WriteASCII(ts, writer, "()") < 0 {
			goto error
		}
	}
	if PyUnicodeWriter_WriteChar(ts, writer, ']') < 0 {
		goto error
	}
	return PyUnicodeWriter_Finish(ts, writer)

error:
	PyUnicodeWriter_Discard(writer)
	return NULL
}

// ga_tuple_index returns the index of item in self[:len], or -1 if not
// found (self is the items of a tuple). orochi: C's tuple_index, renamed
// because tupleobject.go has the tuple_index of tuple.index.
func ga_tuple_index(self []Value, length int, item Value) int {
	for i := 0; i < length; i++ {
		if Is(self[i], item) {
			return i
		}
	}
	return -1
}

// tuple_add stores item at self[len] unless it is in self[:len]; it
// returns the number of items added.
func tuple_add(self []Value, length int, item Value) int {
	if ga_tuple_index(self, length, item) < 0 {
		self[length] = item
		return 1
	}
	return 0
}

// tuple_extend replaces the item (*dst)[dstindex] by the items src,
// resizing *dst, and returns the index after them. orochi: the tuple
// being built is the slice *dst; _PyTuple_Resize reslices it.
func tuple_extend(dst *[]Value, dstindex int, src []Value) int {
	count := len(src)
	// _PyTuple_Resize(dst, PyTuple_GET_SIZE(*dst) + count - 1)
	newsize := len(*dst) + count - 1
	if newsize <= len(*dst) {
		*dst = (*dst)[:newsize]
	} else {
		*dst = append(*dst, make([]Value, newsize-len(*dst))...)
	}
	for i := 0; i < count; i++ {
		item := src[i]
		(*dst)[dstindex+i] = item
	}
	return dstindex + count
}

// _Py_make_parameters returns the type variables of args, a tuple or a
// list: the items that have __typing_subst__ and the __parameters__ of the
// others, without duplicates, in order.
//
// orochi: CPython 3.15 checks its C stack depth at the entry of
// _Py_make_parameters (" in __parameter__ calculation"); the count of
// orochi stands in for it (see _Py_EnterRecursiveCallTstate). The descent
// through __parameters__, a getset that calls _Py_make_parameters again,
// is counted once more around the attribute access, with the message
// " while calling a Python object", as it was before 3.15; the classes
// and the type variables among the arguments, which need none, are not.
// _Py_subs_parameters counts its descents in the same way.
func _Py_make_parameters(ts *ThreadState, args Value) Value {
	// orochi: Py_EnterRecursiveCall of CPython 3.15, whose check is the
	// C stack depth; here the count stands in for it, as below.
	if _Py_EnterRecursiveVisit(ts, " in __parameter__ calculation") != 0 {
		return NULL
	}
	defer _Py_LeaveRecursiveCall(ts) // orochi: see above
	isArgsList := PyList_Check(args)
	if isArgsList {
		args = PySequence_Tuple(ts, args)
		if args.IsNULL() {
			return NULL
		}
	}
	nargs := PyTuple_GET_SIZE(asTuple(args))
	length := nargs
	// orochi: the tuple being built is the slice parameters, which
	// _PyTuple_Resize reslices.
	parameters := make([]Value, length)
	iparam := 0
	for iarg := 0; iarg < nargs; iarg++ {
		t := PyTuple_GET_ITEM(asTuple(args), iarg)
		// We don't want __parameters__ descriptor of a bare Python class.
		if PyType_Check(t) {
			continue
		}
		rc := PyObject_HasAttrWithError(ts, t, _Py_ID.__typing_subst__.value())
		if rc < 0 {
			return NULL
		}
		if rc != 0 {
			iparam += tuple_add(parameters, iparam, t)
		} else {
			var subparams Value
			if _Py_EnterRecursiveCall(ts, " while calling a Python object") != 0 {
				return NULL
			}
			if PyObject_GetOptionalAttr(ts, t, _Py_ID.__parameters__.value(), &subparams) < 0 {
				_Py_LeaveRecursiveCall(ts)
				return NULL
			}
			if subparams.IsNULL() && (PyTuple_Check(t) || PyList_Check(t)) {
				// Recursively call _Py_make_parameters for lists/tuples and
				// add the results to the current parameters.
				subparams = _Py_make_parameters(ts, t)
				if subparams.IsNULL() {
					_Py_LeaveRecursiveCall(ts)
					return NULL
				}
			}
			_Py_LeaveRecursiveCall(ts)
			if !subparams.IsNULL() && PyTuple_Check(subparams) {
				len2 := PyTuple_GET_SIZE(asTuple(subparams))
				needed := len2 - 1 - (iarg - iparam)
				if needed > 0 {
					length += needed
					parameters = append(parameters, make([]Value, needed)...)
				}
				for j := 0; j < len2; j++ {
					t2 := PyTuple_GET_ITEM(asTuple(subparams), j)
					iparam += tuple_add(parameters, iparam, t2)
				}
			}
		}
	}
	if iparam < length {
		parameters = parameters[:iparam]
	}
	return tupleFromSlice(parameters).value()
}

// subs_tvars substitutes the type variables params of obj, if obj is a
// generic alias, with substitutions argitems. For example, if obj is
// list[T], params is (T, S), and argitems is (str, int), return list[str].
// If obj doesn't have a __parameters__ attribute or that's not a non-empty
// tuple, return obj.
func subs_tvars(ts *ThreadState, obj, params Value, argitems []Value, nargs int) Value {
	var subparams Value
	if PyObject_GetOptionalAttr(ts, obj, _Py_ID.__parameters__.value(), &subparams) < 0 {
		return NULL
	}
	if !subparams.IsNULL() && PyTuple_Check(subparams) && PyTuple_GET_SIZE(asTuple(subparams)) != 0 {
		nparams := PyTuple_GET_SIZE(asTuple(params))
		nsubargs := PyTuple_GET_SIZE(asTuple(subparams))
		// orochi: the tuple being built is the slice subargs.
		subargs := make([]Value, nsubargs)
		j := 0
		for i := 0; i < nsubargs; i++ {
			arg := PyTuple_GET_ITEM(asTuple(subparams), i)
			iparam := ga_tuple_index(asTuple(params).ObItem, nparams, arg)
			if iparam >= 0 {
				param := PyTuple_GET_ITEM(asTuple(params), iparam)
				arg = argitems[iparam]
				if Py_TYPE(param).TpIter != nil && PyTuple_Check(arg) { // TypeVarTuple
					j = tuple_extend(&subargs, j, asTuple(arg).ObItem)
					if j < 0 {
						return NULL
					}
					continue
				}
			}
			subargs[j] = arg
			j++
		}

		obj = PyObject_GetItem(ts, obj, tupleFromSlice(subargs).value())
	}
	return obj
}

// _is_unpacked_typevartuple reports whether arg is an unpacked
// TypeVarTuple (*Ts): 1 or 0, or -1 with an exception set.
func _is_unpacked_typevartuple(ts *ThreadState, arg Value) int {
	var tmp Value
	if PyType_Check(arg) { // TODO: Add test
		return 0
	}
	res := PyObject_GetOptionalAttr(ts, arg, _Py_ID.__typing_is_unpacked_typevartuple__.value(), &tmp)
	if res > 0 {
		res = PyObject_IsTrue(ts, tmp)
	}
	return res
}

// _unpacked_tuple_args returns the arguments of arg when it is an unpacked
// tuple (*tuple[int, str]), else NULL (with an exception set on error).
func _unpacked_tuple_args(ts *ThreadState, arg Value) Value {
	var result Value
	// Fast path
	if _PyGenericAlias_Check(arg) &&
		cast[gaobject](arg.O).starred &&
		Is(cast[gaobject](arg.O).origin, typeValue(&PyTuple_Type)) {
		result = cast[gaobject](arg.O).args
		return result
	}

	if PyObject_GetOptionalAttr(ts, arg, _Py_ID.__typing_unpacked_tuple_args__.value(), &result) > 0 {
		if Is(result, Py_None) {
			return NULL
		}
		return result
	}
	return NULL
}

// _unpack_args returns the tuple of the items of item (or of item, when it
// is not a tuple), with the arguments of the unpacked tuples among them in
// their place.
func _unpack_args(ts *ThreadState, item Value) Value {
	newargs := PyList_New(0).value()
	isTuple := PyTuple_Check(item)
	var argitems []Value
	if isTuple {
		argitems = asTuple(item).ObItem
	} else {
		argitems = []Value{item}
	}
	nitems := len(argitems)
	for i := 0; i < nitems; i++ {
		item = argitems[i]
		if !PyType_Check(item) {
			subargs := _unpacked_tuple_args(ts, item)
			if !subargs.IsNULL() &&
				PyTuple_Check(subargs) &&
				!(PyTuple_GET_SIZE(asTuple(subargs)) != 0 &&
					Is(PyTuple_GET_ITEM(asTuple(subargs), PyTuple_GET_SIZE(asTuple(subargs))-1), Py_Ellipsis)) {
				if PyList_SetSlice(ts, newargs, math.MaxInt, math.MaxInt, subargs) < 0 {
					return NULL
				}
				continue
			}
			if PyErr_Occurred(ts) != nil {
				return NULL
			}
		}
		if PyList_Append(ts, newargs, item) < 0 {
			return NULL
		}
	}
	return PySequence_Tuple(ts, newargs)
}

// _Py_subs_parameters returns the arguments args (a tuple or a list) of
// self with the type variables parameters substituted by item, as
// self[item] does.
func _Py_subs_parameters(ts *ThreadState, self, args, parameters, item Value) Value {
	if _Py_CheckVisit(ts) {
		return NULL
	}
	nparams := PyTuple_GET_SIZE(asTuple(parameters))
	if nparams == 0 {
		return PyErr_Format(ts, PyExc_TypeError, "%R is not a generic class", self)
	}
	item = _unpack_args(ts, item)
	if item.IsNULL() {
		return NULL
	}
	for i := 0; i < nparams; i++ {
		param := PyTuple_GET_ITEM(asTuple(parameters), i)
		var prepare, tmp Value
		if PyObject_GetOptionalAttr(ts, param, _Py_ID.__typing_prepare_subst__.value(), &prepare) < 0 {
			return NULL
		}
		if !prepare.IsNULL() && !Is(prepare, Py_None) {
			// orochi: PyObject_CallFunction(prepare, "OO", self, item) and
			// PyObject_CallFunction(prepare, "O(O)", self, item), with the
			// arguments their formats build.
			if PyTuple_Check(item) {
				tmp = PyObject_CallFunctionObjArgs(ts, prepare, self, item)
			} else {
				tmp = PyObject_CallFunctionObjArgs(ts, prepare, self, PyTuple_Pack(item))
			}
			item = tmp
			if item.IsNULL() {
				return NULL
			}
		}
	}
	isTuple := PyTuple_Check(item)
	var argitems []Value
	if isTuple {
		argitems = asTuple(item).ObItem
	} else {
		argitems = []Value{item}
	}
	nitems := len(argitems)
	if nitems != nparams {
		manyOrFew := "few"
		if nitems > nparams {
			manyOrFew = "many"
		}
		return PyErr_Format(ts, PyExc_TypeError,
			"Too %s arguments for %R; actual %zd, expected %zd",
			manyOrFew, self, nitems, nparams)
	}
	/* Replace all type variables (specified by parameters)
	   with corresponding values specified by argitems.
	    t = list[T];          t[int]      -> newargs = [int]
	    t = dict[str, T];     t[int]      -> newargs = [str, int]
	    t = dict[T, list[S]]; t[str, int] -> newargs = [str, list[int]]
	    t = list[[T]];        t[str]      -> newargs = [[str]]
	*/
	isArgsList := PyList_Check(args)
	if isArgsList {
		args = PySequence_Tuple(ts, args)
		if args.IsNULL() {
			return NULL
		}
	}
	nargs := PyTuple_GET_SIZE(asTuple(args))
	// orochi: the tuple being built is the slice newargs.
	newargs := make([]Value, nargs)
	for iarg, jarg := 0, 0; iarg < nargs; iarg++ {
		arg := PyTuple_GET_ITEM(asTuple(args), iarg)
		if PyType_Check(arg) {
			newargs[jarg] = arg
			jarg++
			continue
		}
		// Recursively substitute params in lists/tuples.
		if PyTuple_Check(arg) || PyList_Check(arg) {
			// orochi: the descent is counted, as in _Py_make_parameters.
			if _Py_EnterRecursiveCall(ts, " while calling a Python object") != 0 {
				return NULL
			}
			subargs := _Py_subs_parameters(ts, self, arg, parameters, item)
			_Py_LeaveRecursiveCall(ts)
			if subargs.IsNULL() {
				return NULL
			}
			if PyTuple_Check(arg) {
				newargs[jarg] = subargs
			} else {
				// _Py_subs_parameters returns a tuple. If the original arg was a list,
				// convert subargs to a list as well.
				subargsList := PySequence_List(ts, subargs)
				if subargsList.IsNULL() {
					return NULL
				}
				newargs[jarg] = subargsList
			}
			jarg++
			continue
		}
		unpack := _is_unpacked_typevartuple(ts, arg)
		if unpack < 0 {
			return NULL
		}
		var subst Value
		if PyObject_GetOptionalAttr(ts, arg, _Py_ID.__typing_subst__.value(), &subst) < 0 {
			return NULL
		}
		if !subst.IsNULL() {
			iparam := ga_tuple_index(asTuple(parameters).ObItem, nparams, arg)
			if iparam < 0 {
				// __parameters__ may be stale if an argument gained
				// __typing_subst__ after the tuple was computed.
				PyErr_Format(ts, PyExc_TypeError,
					"argument %R with __typing_subst__ was not found "+
						"in __parameters__",
					arg)
				return NULL
			}
			arg = PyObject_CallOneArg(ts, subst, argitems[iparam])
		} else {
			// orochi: subs_tvars subscripts arg, which reaches
			// _Py_subs_parameters again: the descent is counted, as in
			// _Py_make_parameters.
			if _Py_EnterRecursiveCall(ts, " while calling a Python object") != 0 {
				return NULL
			}
			arg = subs_tvars(ts, arg, parameters, argitems, nitems)
			_Py_LeaveRecursiveCall(ts)
		}
		if arg.IsNULL() {
			return NULL
		}
		if unpack != 0 {
			if !PyTuple_Check(arg) {
				original := PyTuple_GET_ITEM(asTuple(args), iarg)
				PyErr_Format(ts, PyExc_TypeError,
					"expected __typing_subst__ of %T objects to return a tuple, not %T",
					original, arg)
				return NULL
			}
			jarg = tuple_extend(&newargs, jarg, asTuple(arg).ObItem)
			if jarg < 0 {
				return NULL
			}
		} else {
			newargs[jarg] = arg
			jarg++
		}
	}

	return tupleFromSlice(newargs).value()
}

const genericalias__doc__ = "GenericAlias(origin, args, /)\n" +
	"--\n\n" +
	"Represent a PEP 585 generic type\n" +
	"\n" +
	"For example, for t = list[int], t.__origin__ is list and t.__args__\n" +
	"is (int,)."

// ga_getitem is alias[item]: the alias with its type variables
// substituted.
func ga_getitem(ts *ThreadState, self, item Value) Value {
	alias := cast[gaobject](self.O)
	// Populate __parameters__ if needed.
	if alias.parameters.IsNULL() {
		alias.parameters = _Py_make_parameters(ts, alias.args)
		if alias.parameters.IsNULL() {
			return NULL
		}
	}

	newargs := _Py_subs_parameters(ts, self, alias.args, alias.parameters, item)
	if newargs.IsNULL() {
		return NULL
	}

	res := Py_GenericAlias(ts, alias.origin, newargs)
	if res.IsNULL() {
		return NULL
	}
	cast[gaobject](res.O).starred = alias.starred

	return res
}

// ga_hash is hash(GenericAlias).
func ga_hash(ts *ThreadState, self Value) Py_hash_t {
	if _Py_CheckVisit(ts) {
		return -1
	}
	alias := cast[gaobject](self.O)
	// orochi: an alias can be the origin of an alias, and so on: CPython
	// recurses here and in the functions below without a check.
	if _Py_EnterRecursiveCall(ts, "") != 0 {
		return -1
	}
	defer _Py_LeaveRecursiveCall(ts)
	// TODO: Hash in the hash for the origin
	h0 := PyObject_Hash(ts, alias.origin)
	if h0 == -1 {
		return -1
	}
	h1 := PyObject_Hash(ts, alias.args)
	if h1 == -1 {
		return -1
	}
	return h0 ^ h1
}

// set_orig_class sets obj.__orig_class__ to self, ignoring AttributeError
// and TypeError; it returns obj, or NULL when obj is NULL or another error
// is raised.
func set_orig_class(ts *ThreadState, obj, self Value) Value {
	if !obj.IsNULL() {
		if PyObject_SetAttr(ts, obj, _Py_ID.__orig_class__.value(), self) < 0 {
			if !PyErr_ExceptionMatches(ts, PyExc_AttributeError) &&
				!PyErr_ExceptionMatches(ts, PyExc_TypeError) {
				return NULL
			}
			PyErr_Clear(ts)
		}
	}
	return obj
}

// ga_call is the tp_call of GenericAlias: it calls the origin.
func ga_call(ts *ThreadState, self Value, args *TupleObject, kwds *DictObject) Value {
	alias := cast[gaobject](self.O)
	if _Py_EnterRecursiveCall(ts, " while calling a Python object") != 0 {
		return NULL // orochi: see ga_hash
	}
	obj := PyObject_Call(ts, alias.origin, args, kwds)
	obj = set_orig_class(ts, obj, self) // a __setattr__ can be such an alias
	_Py_LeaveRecursiveCall(ts)
	return obj
}

// ga_vectorcall is the vectorcall of a GenericAlias whose origin has one.
func ga_vectorcall(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	alias := cast[gaobject](self.O)
	if _Py_EnterRecursiveCall(ts, " while calling a Python object") != 0 {
		return NULL // orochi: see ga_hash
	}
	obj := PyObject_Vectorcall(ts, alias.origin, args, kwnames)
	obj = set_orig_class(ts, obj, self) // a __setattr__ can be such an alias
	_Py_LeaveRecursiveCall(ts)
	return obj
}

// ga_tp_call is the TpCall of GenericAlias. orochi: TpCall is a
// vectorcallfunc (see call.go); as CPython's call functions do with
// Py_TPFLAGS_HAVE_VECTORCALL, it calls the alias's vectorcall when
// setup_ga set one, else ga_call as _PyObject_MakeTpCall does.
func ga_tp_call(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	if vc := cast[gaobject](self.O).vectorcall; vc != nil {
		return vc(ts, self, args, kwnames)
	}
	return callTupleDict(ts, ga_call, self, args, kwnames)
}

var attr_exceptions = []string{
	"__class__",
	"__origin__",
	"__args__",
	"__unpacked__",
	"__parameters__",
	"__typing_unpacked_tuple_args__",
	"__mro_entries__",
	"__reduce_ex__", // needed so we don't look up object.__reduce_ex__
	"__reduce__",
}

var attr_blocked = []string{
	"__bases__",
	"__copy__",
	"__deepcopy__",
}

// ga_getattro is getattr(alias, name): the attributes of attr_exceptions
// and attr_blocked are the alias's own, every other one is its origin's.
func ga_getattro(ts *ThreadState, self Value, name *StrObject) Value {
	alias := cast[gaobject](self.O)
	if PyUnicode_Check(name.value()) {
		// When we check blocked attrs, we don't allow to proxy them to `__origin__`.
		// Otherwise, we can break existing code.
		for _, p := range attr_blocked {
			if _PyUnicode_EqualToASCIIString(name, p) {
				goto generic_getattr
			}
		}

		// When we see own attrs, it has a priority over `__origin__`'s attr.
		for _, p := range attr_exceptions {
			if _PyUnicode_EqualToASCIIString(name, p) {
				goto generic_getattr
			}
		}
		if PyType_Check(alias.origin) {
			return PyObject_GetAttr(ts, alias.origin, name.value())
		}
		return held_getattr(ts, alias.origin, name.value())
	}

generic_getattr:
	return PyObject_GenericGetAttr(ts, self, name)
}

// ga_richcompare compares aliases for (in)equality: the same starredness,
// origin and args.
func ga_richcompare(ts *ThreadState, a, b Value, op int) Value {
	if !_PyGenericAlias_Check(b) ||
		(op != Py_EQ && op != Py_NE) {
		return Py_NotImplemented
	}

	if op == Py_NE {
		eq := ga_richcompare(ts, a, b, Py_EQ)
		if eq.IsNULL() {
			return NULL
		}
		if Is(eq, Py_True) {
			return Py_False
		}
		return Py_True
	}

	aa := cast[gaobject](a.O)
	bb := cast[gaobject](b.O)
	if aa.starred != bb.starred {
		return Py_False
	}
	eq := PyObject_RichCompareBool(ts, aa.origin, bb.origin, Py_EQ)
	if eq < 0 {
		return NULL
	}
	if eq == 0 {
		return Py_False
	}
	return PyObject_RichCompare(ts, aa.args, bb.args, Py_EQ)
}

// ga_mro_entries is alias.__mro_entries__(bases): (origin,).
func ga_mro_entries(ts *ThreadState, self, args Value) Value {
	alias := cast[gaobject](self.O)
	return PyTuple_Pack(alias.origin)
}

// ga_instancecheck is alias.__instancecheck__(obj), which raises.
func ga_instancecheck(ts *ThreadState, self, ignored Value) Value {
	PyErr_SetString(ts, PyExc_TypeError,
		"isinstance() argument 2 cannot be a parameterized generic")
	return NULL
}

// ga_subclasscheck is alias.__subclasscheck__(cls), which raises.
func ga_subclasscheck(ts *ThreadState, self, ignored Value) Value {
	PyErr_SetString(ts, PyExc_TypeError,
		"issubclass() argument 2 cannot be a parameterized generic")
	return NULL
}

// ga_reduce is alias.__reduce__().
func ga_reduce(ts *ThreadState, self Value) Value {
	alias := cast[gaobject](self.O)
	if alias.starred {
		tmp := Py_GenericAlias(ts, alias.origin, alias.args)
		if !tmp.IsNULL() {
			tmp = PyObject_GetIter(ts, tmp)
		}
		if tmp.IsNULL() {
			return NULL
		}
		// orochi: Py_BuildValue("N(N)", _PyEval_GetBuiltin(&_Py_ID(next)), tmp).
		next := _PyEval_GetBuiltin(ts, _Py_ID.next)
		if next.IsNULL() {
			return NULL
		}
		return PyTuple_Pack(next, PyTuple_Pack(tmp))
	}
	// orochi: Py_BuildValue("O(OO)", Py_TYPE(alias), alias->origin, alias->args).
	return PyTuple_Pack(typeValue(Py_TYPE(self)), PyTuple_Pack(alias.origin, alias.args))
}

// ga_dir is alias.__dir__(): dir(origin) and the names of
// attr_exceptions.
func ga_dir(ts *ThreadState, self Value) Value {
	alias := cast[gaobject](self.O)
	dir := PyObject_Dir(ts, alias.origin)
	if dir.IsNULL() {
		return NULL
	}

	for _, p := range attr_exceptions {
		dirEntry := PyUnicode_FromString(p)
		contains := PySequence_Contains(ts, dir, dirEntry)
		if contains < 0 {
			return NULL
		}
		if contains == 0 && PyList_Append(ts, dir, dirEntry) < 0 {
			return NULL
		}
	}
	return dir
}

// ga_parameters is alias.__parameters__.
func ga_parameters(ts *ThreadState, self Value, unused any) Value {
	alias := cast[gaobject](self.O)
	if alias.parameters.IsNULL() {
		alias.parameters = _Py_make_parameters(ts, alias.args)
		if alias.parameters.IsNULL() {
			return NULL
		}
	}
	return alias.parameters
}

// ga_unpacked_tuple_args is alias.__typing_unpacked_tuple_args__: the args
// of *tuple[...], else None.
func ga_unpacked_tuple_args(ts *ThreadState, self Value, unused any) Value {
	alias := cast[gaobject](self.O)
	if alias.starred && Is(alias.origin, typeValue(&PyTuple_Type)) {
		return alias.args
	}
	return Py_None
}

// setup_ga is a helper function to create GenericAlias' args tuple and set
// its attributes. Returns 1 on success, 0 on failure.
func setup_ga(ts *ThreadState, alias *gaobject, origin, args Value) int {
	if !PyTuple_Check(args) {
		args = PyTuple_Pack(args)
	}

	alias.origin = origin
	alias.args = args
	alias.parameters = NULL
	alias.weakreflist = nil

	// orochi: PyVectorcall_Function is the type's TpCall, which every
	// callable has (see call.go), so the alias of a callable origin
	// calls it through ga_vectorcall.
	if PyVectorcall_Function(origin) != nil {
		alias.vectorcall = ga_vectorcall
	} else {
		alias.vectorcall = nil
	}

	return 1
}

// ga_new is GenericAlias(origin, args).
func ga_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	if !_PyArg_NoKeywords(ts, "GenericAlias", kwds) {
		return NULL
	}
	if !_PyArg_CheckPositional(ts, "GenericAlias", PyTuple_GET_SIZE(args), 2, 2) {
		return NULL
	}
	origin := PyTuple_GET_ITEM(args, 0)
	arguments := PyTuple_GET_ITEM(args, 1)
	self := PyType_GenericAlloc(ts, typ, 0)
	if self.IsNULL() {
		return NULL
	}
	if setup_ga(ts, cast[gaobject](self.O), origin, arguments) == 0 {
		return NULL
	}
	return self
}

// ga_iternext returns the starred alias once.
func ga_iternext(ts *ThreadState, op Value) Value {
	gi := cast[gaiterobject](op.O)
	if gi.obj.IsNULL() {
		PyErr_SetNone(ts, PyExc_StopIteration)
		return NULL
	}
	alias := cast[gaobject](gi.obj.O)
	starredAlias := Py_GenericAlias(ts, alias.origin, alias.args)
	if starredAlias.IsNULL() {
		return NULL
	}
	cast[gaobject](starredAlias.O).starred = true
	gi.obj = NULL
	return starredAlias
}

// ga_iter_reduce is the iterator's __reduce__().
func ga_iter_reduce(ts *ThreadState, self Value) Value {
	iter := _PyEval_GetBuiltin(ts, _Py_ID.iter)
	gi := cast[gaiterobject](self.O)

	/* _PyEval_GetBuiltin can invoke arbitrary code,
	 * call must be before access of iterator pointers.
	 * see issue #101765 */

	// orochi: Py_BuildValue("N(O)", iter, gi->obj) and
	// Py_BuildValue("N(())", iter), which fail when iter is NULL.
	if iter.IsNULL() {
		return NULL
	}
	if !gi.obj.IsNULL() {
		return PyTuple_Pack(iter, PyTuple_Pack(gi.obj))
	}
	return PyTuple_Pack(iter, PyTuple_Pack(emptyTuple.value()))
}

// ga_iter is iter(alias).
func ga_iter(ts *ThreadState, self Value) Value {
	gi := &gaiterobject{Object: Object{ObType: &_Py_GenericAliasIterType}}
	gi.obj = self
	return valueOf(gi)
}

// Py_GenericAlias returns types.GenericAlias(origin, args); it is the
// __class_getitem__ of the built-in generic types.
func Py_GenericAlias(ts *ThreadState, origin, args Value) Value {
	alias := PyType_GenericAlloc(ts, &Py_GenericAliasType, 0)
	if alias.IsNULL() {
		return NULL
	}
	if setup_ga(ts, cast[gaobject](alias.O), origin, args) == 0 {
		return NULL
	}
	return alias
}

var genericAlias_slots = TypeSlots{
	// allow X | Y of GenericAlias objs
	PyNumberMethods: PyNumberMethods{
		NbOr: _Py_union_type_or, // Add __or__ function
	},
	PyMappingMethods: PyMappingMethods{
		MpSubscript: ga_getitem,
	},
}

func init() {
	// gh-91632: _Py_GenericAliasIterType is exported  to be cleared
	// in _PyTypes_FiniTypes.
	_Py_GenericAliasIterType = TypeObject{
		TpName:      "generic_alias_iterator",
		TpBasicsize: 24, // sizeof(gaiterobject)
		TpIter:      PyObject_SelfIter,
		TpIternext:  ga_iternext,
		TpMethods: []PyMethodDef{
			{MlName: "__reduce__", MlMeth: methNoargs(ga_iter_reduce), MlFlags: METH_NOARGS},
		},
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		layout:  layoutOf[gaiterobject](0),
	}

	// TODO:
	// - argument clinic?
	// - cache?
	Py_GenericAliasType = TypeObject{
		TpName:           "types.GenericAlias",
		TpDoc:            genericalias__doc__,
		TpBasicsize:      64, // sizeof(gaobject)
		TpRepr:           ga_repr,
		TypeSlots:        &genericAlias_slots,
		TpHash:           ga_hash,
		TpCall:           ga_tp_call,
		TpGetattro:       ga_getattro,
		TpFlags:          Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_VECTORCALL,
		TpRichcompare:    ga_richcompare,
		TpWeaklistoffset: 40, // offsetof(gaobject, weakreflist)
		TpMethods: []PyMethodDef{
			{MlName: "__mro_entries__", MlMeth: methO(ga_mro_entries), MlFlags: METH_O},
			{MlName: "__instancecheck__", MlMeth: methO(ga_instancecheck), MlFlags: METH_O},
			{MlName: "__subclasscheck__", MlMeth: methO(ga_subclasscheck), MlFlags: METH_O},
			{MlName: "__reduce__", MlMeth: methNoargs(ga_reduce), MlFlags: METH_NOARGS},
			{MlName: "__dir__", MlMeth: methNoargs(ga_dir), MlFlags: METH_NOARGS},
		},
		TpMembers: []PyMemberDef{
			readonlyMember(objectMember[gaobject]("__origin__", func(a *gaobject) *Value { return &a.origin }, "")),
			readonlyMember(objectMember[gaobject]("__args__", func(a *gaobject) *Value { return &a.args }, "")),
			// Py_T_BOOL
			{Name: "__unpacked__",
				Get:      func(ts *ThreadState, obj Value) Value { return PyBool_FromLong(cast[gaobject](obj.O).starred) },
				Flags:    Py_READONLY,
				ReadOnly: true},
		},
		TpNew: ga_new,
		TpGetset: []PyGetSetDef{
			{Name: "__parameters__", Get: ga_parameters, Doc: "Type variables in the GenericAlias."},
			{Name: "__typing_unpacked_tuple_args__", Get: ga_unpacked_tuple_args},
		},
		TpIter: ga_iter,
		layout: layoutOfWeak(0, func(o *gaobject) **weakrefList { return &o.weakreflist }),
	}
	registerStaticType(&_Py_GenericAliasIterType)
	registerStaticType(&Py_GenericAliasType)
}
