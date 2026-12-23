// Translates Objects/enumobject.c and Objects/clinic/enumobject.c.h of
// CPython 3.15.3: enumerate and reversed.
//
// orochi: enumerate's en_result, the result tuple CPython reuses while
// nothing else refers to it (_PyObject_IsUniquelyReferenced), is gone:
// without reference counts a tuple is never known to be unreferenced, so
// each item is a new tuple, as CPython makes when the previous one is still
// referenced. The critical sections and atomic loads of the free-threaded
// build, GC traversal and the deallocators are gone too.

package vm

import "math"

/*[clinic input]
class enumerate "enumobject *" "&PyEnum_Type"
class reversed "reversedobject *" "&PyReversed_Type"
[clinic start generated code]*/
/*[clinic end generated code: output=da39a3ee5e6b4b0d input=d2dfdf1a88c88975]*/

// enumobject is an enumerate.
type enumobject struct {
	Object
	en_index     int   /* current index of enumeration */
	en_sit       Value /* secondary iterator of enumeration */
	en_longindex Value /* index for sequences >= PY_SSIZE_T_MAX */
	depth        int32 // see iternest.go
	// orochi: one, a borrowed reference to the int 1, is gone.
}

// PyEnum_Type is enumerate.
var PyEnum_Type TypeObject

// _enumobject_CAST returns the enumobject op refers to.
func _enumobject_CAST(op Value) *enumobject { return cast[enumobject](op.O) }

/*[clinic input]
@classmethod
enumerate.__new__ as enum_new

    iterable: object
        an object supporting iteration
    start: object = 0

Return an enumerate object.

The enumerate object yields pairs containing a count (from start, which
defaults to zero) and a value yielded by the iterable argument.

enumerate is useful for obtaining an indexed list:
    (0, seq[0]), (1, seq[1]), (2, seq[2]), ...
[clinic start generated code]*/

func enum_new_impl(ts *ThreadState, typ *TypeObject, iterable, start Value) Value {
	op := PyType_GenericAlloc(ts, typ, 0)
	if op.IsNULL() {
		return NULL
	}
	en := _enumobject_CAST(op)
	if !start.IsNULL() {
		start = PyNumber_Index(ts, start)
		if start.IsNULL() {
			return NULL
		}
		en.en_index = PyLong_AsSsize_t(ts, start)
		if en.en_index == -1 && PyErr_Occurred(ts) != nil {
			PyErr_Clear(ts)
			en.en_index = math.MaxInt
			en.en_longindex = start
		} else {
			en.en_longindex = NULL
		}
	} else {
		en.en_index = 0
		en.en_longindex = NULL
	}
	en.en_sit = PyObject_GetIter(ts, iterable)
	if en.en_sit.IsNULL() {
		return NULL
	}
	if en.depth, en.en_sit = iterator_depth_over(ts, en.en_sit); en.depth < 0 {
		return NULL
	}
	return op
}

// check_keyword checks that the keyword argument index of kwnames is name.
func check_keyword(ts *ThreadState, kwnames *TupleObject, index int, name string) bool {
	kw := PyTuple_GET_ITEM(kwnames, index)
	if !_PyUnicode_EqualToASCIIString(asStr(kw), name) {
		PyErr_Format(ts, PyExc_TypeError, "'%S' is an invalid keyword argument for enumerate()", kw)
		return false
	}
	return true
}

// TODO: Use AC when bpo-43447 is supported
func enumerate_vectorcall(ts *ThreadState, typ Value, args []Value, kwnames *TupleObject) Value {
	tp := asType(typ)
	nargs := len(args)
	nkwargs := 0
	if kwnames != nil {
		nkwargs = PyTuple_GET_SIZE(kwnames)
		nargs -= nkwargs
	}

	// Manually implement enumerate(iterable, start=...)
	if nargs+nkwargs == 2 {
		if nkwargs == 1 {
			if !check_keyword(ts, kwnames, 0, "start") {
				return NULL
			}
		} else if nkwargs == 2 {
			kw0 := PyTuple_GET_ITEM(kwnames, 0)
			if _PyUnicode_EqualToASCIIString(asStr(kw0), "start") {
				if !check_keyword(ts, kwnames, 1, "iterable") {
					return NULL
				}
				return enum_new_impl(ts, tp, args[1], args[0])
			}
			if !check_keyword(ts, kwnames, 0, "iterable") || !check_keyword(ts, kwnames, 1, "start") {
				return NULL
			}

		}
		return enum_new_impl(ts, tp, args[0], args[1])
	}

	if nargs+nkwargs == 1 {
		if nkwargs == 1 && !check_keyword(ts, kwnames, 0, "iterable") {
			return NULL
		}
		return enum_new_impl(ts, tp, args[0], NULL)
	}

	if nargs == 0 {
		PyErr_SetString(ts, PyExc_TypeError, "enumerate() missing required argument 'iterable'")
		return NULL
	}

	PyErr_Format(ts, PyExc_TypeError, "enumerate() takes at most 2 arguments (%zd given)", nargs+nkwargs)
	return NULL
}

// increment en_longindex with lock held, return the next index to be used
// or NULL on error
func increment_longindex_lock_held(ts *ThreadState, en *enumobject) Value {
	next_index := en.en_longindex
	if next_index.IsNULL() {
		next_index = PyLong_FromSsize_t(math.MaxInt)
	}
	stepped_up := PyNumber_Add(ts, next_index, _PyLong_GetOne())
	if stepped_up.IsNULL() {
		return NULL
	}
	en.en_longindex = stepped_up
	return next_index
}

// enum_next_long returns the item next_item with the index past
// PY_SSIZE_T_MAX.
func enum_next_long(ts *ThreadState, en *enumobject, next_item Value) Value {
	next_index := increment_longindex_lock_held(ts, en)
	if next_index.IsNULL() {
		return NULL
	}

	// orochi: no result tuple is recycled (see the file's comment).
	result := PyTuple_New(2)
	result.ObItem[0] = next_index
	result.ObItem[1] = next_item
	return result.value()
}

// enum_next returns the next (index, item) pair.
func enum_next(ts *ThreadState, op Value) Value {
	en := _enumobject_CAST(op)
	it := en.en_sit

	next_item := Py_TYPE(it).TpIternext(ts, it)
	if next_item.IsNULL() {
		return NULL
	}

	en_index := en.en_index
	if en_index == math.MaxInt {
		return enum_next_long(ts, en, next_item)
	}

	next_index := PyLong_FromSsize_t(en_index)
	en.en_index = en_index + 1

	// orochi: no result tuple is recycled (see the file's comment).
	result := PyTuple_New(2)
	result.ObItem[0] = next_index
	result.ObItem[1] = next_item
	return result.value()
}

// enum_reduce is enumerate.__reduce__().
func enum_reduce(ts *ThreadState, op Value) Value {
	en := _enumobject_CAST(op)
	var result Value
	it := iterator_unguarded(en.en_sit)
	if !en.en_longindex.IsNULL() {
		result = PyTuple_Pack(typeValue(Py_TYPE(op)), PyTuple_Pack(it, en.en_longindex))
	} else {
		result = PyTuple_Pack(typeValue(Py_TYPE(op)), PyTuple_Pack(it, PyLong_FromSsize_t(en.en_index)))
	}
	return result
}

// orochi: reduce_doc, "Return state information for pickling.", is
// setobject.go's: Go's package shares the static PyDoc_STRVARs of the same
// name and text that the C files each have.

const enum_new__doc__ = "enumerate(iterable, start=0)\n" +
	"--\n" +
	"\n" +
	"Return an enumerate object.\n" +
	"\n" +
	"  iterable\n" +
	"    an object supporting iteration\n" +
	"\n" +
	"The enumerate object yields pairs containing a count (from start, which\n" +
	"defaults to zero) and a value yielded by the iterable argument.\n" +
	"\n" +
	"enumerate is useful for obtaining an indexed list:\n" +
	"    (0, seq[0]), (1, seq[1]), (2, seq[2]), ..."

var enum_new_parser = _PyArg_Parser{keywords: []string{"iterable", "start"}, fname: "enumerate"}

// enum_new is enumerate.__new__ (the parsing Argument Clinic generates).
func enum_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	var iterable, start Value

	if !_PyArg_UnpackKeywordsTo(ts, &enum_new_parser, args.ObItem, len(args.ObItem), kwargs, nil,
		/*minpos*/ 1 /*maxpos*/, 2 /*minkw*/, 0, &iterable, &start) {
		return NULL
	}
	return enum_new_impl(ts, typ, iterable, start)
}

/* Reversed Object ***************************************************************/

// reversedobject is a reversed.
type reversedobject struct {
	Object
	index int
	seq   Value
}

// PyReversed_Type is reversed.
var PyReversed_Type TypeObject

// _reversedobject_CAST returns the reversedobject op refers to.
func _reversedobject_CAST(op Value) *reversedobject { return cast[reversedobject](op.O) }

/*[clinic input]
@classmethod
reversed.__new__ as reversed_new

    object as seq: object
    /

Return a reverse iterator over the values of the given sequence.
[clinic start generated code]*/

func reversed_new_impl(ts *ThreadState, typ *TypeObject, seq Value) Value {
	var reversed_meth, self Value
	found := _PyObject_LookupSpecialMethod(ts, _Py_ID.__reversed__, seq, &reversed_meth, &self)
	if found > 0 && Is(reversed_meth, Py_None) {
		PyErr_Format(ts, PyExc_TypeError, "'%.200s' object is not reversible", Py_TYPE(seq).TpName)
		return NULL
	}
	if found > 0 {
		return callSpecialMethod(ts, reversed_meth, self, NULL)
	} else if PyErr_Occurred(ts) != nil {
		return NULL
	}

	if !PySequence_Check(seq) {
		PyErr_Format(ts, PyExc_TypeError, "'%.200s' object is not reversible", Py_TYPE(seq).TpName)
		return NULL
	}

	n := PySequence_Size(ts, seq)
	if n == -1 {
		return NULL
	}

	op := PyType_GenericAlloc(ts, typ, 0)
	if op.IsNULL() {
		return NULL
	}
	ro := _reversedobject_CAST(op)

	ro.index = n - 1
	ro.seq = seq
	return op
}

// reversed_vectorcall is reversed(seq).
func reversed_vectorcall(ts *ThreadState, typ Value, args []Value, kwnames *TupleObject) Value {
	if !_PyArg_NoKwnames(ts, "reversed", kwnames) {
		return NULL
	}

	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "reversed", nargs, 1, 1) {
		return NULL
	}

	return reversed_new_impl(ts, asType(typ), args[0])
}

// reversed_next returns the next item, from the end of the sequence.
func reversed_next(ts *ThreadState, op Value) Value {
	ro := _reversedobject_CAST(op)
	index := ro.index

	if index >= 0 {
		// orochi: as in iter_iternext, for a __len__ that returns much.
		// Another thread can run in the check, as in a __getitem__.
		seq := ro.seq
		if index&1023 == 1023 && _PyIter_CheckBounds(ts, 1024) != 0 {
			return NULL
		}
		item := PySequence_GetItem(ts, seq, index)
		if !item.IsNULL() {
			ro.index = index - 1
			return item
		}
		if PyErr_ExceptionMatches(ts, PyExc_IndexError) || PyErr_ExceptionMatches(ts, PyExc_StopIteration) {
			PyErr_Clear(ts)
		}
	}
	ro.index = -1
	ro.seq = NULL
	return NULL
}

// reversed_len is the iterator's __length_hint__().
func reversed_len(ts *ThreadState, op Value) Value {
	ro := _reversedobject_CAST(op)
	index := ro.index

	if index == -1 {
		return PyLong_FromLong(0)
	}
	seqsize := PySequence_Size(ts, ro.seq)
	if seqsize == -1 {
		return NULL
	}
	position := index + 1
	if seqsize < position {
		return PyLong_FromSsize_t(0)
	}
	return PyLong_FromSsize_t(position)
}

// orochi: length_hint_doc is setobject.go's (see reduce_doc above).

// reversed_reduce is the iterator's __reduce__().
func reversed_reduce(ts *ThreadState, op Value) Value {
	ro := _reversedobject_CAST(op)
	index := ro.index
	if index != -1 {
		if ro.seq.IsNULL() {
			// A __getitem__ or a __len__ ran the iterator to its end before
			// reversed_next or reversed_setstate stored the index.
			// Py_BuildValue checks this in C.
			PyErr_SetString(ts, PyExc_SystemError, "NULL object passed to Py_BuildValue")
			return NULL
		}
		return PyTuple_Pack(typeValue(Py_TYPE(op)), PyTuple_Pack(ro.seq), PyLong_FromSsize_t(ro.index))
	} else {
		return PyTuple_Pack(typeValue(Py_TYPE(op)), PyTuple_Pack(emptyTuple.value()))
	}
}

// reversed_setstate is the iterator's __setstate__().
func reversed_setstate(ts *ThreadState, op, state Value) Value {
	if _PyIter_CheckBounds(ts, 1) != 0 {
		return NULL
	}
	ro := _reversedobject_CAST(op)
	index := PyLong_AsSsize_t(ts, state)
	if index == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	ro_index := ro.index
	// if the iterator is exhausted we do not set the state
	// this is for backwards compatibility reasons. in practice this situation
	// will not occur, see gh-120971
	if ro_index != -1 {
		n := PySequence_Size(ts, ro.seq)
		if n < 0 {
			return NULL
		}
		if index < -1 {
			index = -1
		} else if index > n-1 {
			index = n - 1
		}
		ro.index = index
	}
	return Py_None
}

// orochi: setstate_doc is rangeobject.go's (see reduce_doc above).

const reversed_new__doc__ = "reversed(object, /)\n" +
	"--\n" +
	"\n" +
	"Return a reverse iterator over the values of the given sequence."

// reversed_new is reversed.__new__ (the parsing Argument Clinic generates).
func reversed_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	base_tp := &PyReversed_Type

	if (typ == base_tp || isFunc(typ.TpInit, base_tp.TpInit)) &&
		!_PyArg_NoKeywords(ts, "reversed", kwargs) {
		return NULL
	}
	if !_PyArg_CheckPositional(ts, "reversed", PyTuple_GET_SIZE(args), 1, 1) {
		return NULL
	}
	seq := PyTuple_GET_ITEM(args, 0)
	return reversed_new_impl(ts, typ, seq)
}

func init() {
	PyEnum_Type = TypeObject{
		TpName:      "enumerate",
		TpBasicsize: 56,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE,
		TpDoc:       enum_new__doc__,
		TpIter:      PyObject_SelfIter,
		TpIternext:  enum_next,
		TpMethods: []PyMethodDef{
			{MlName: "__reduce__", MlMeth: methNoargs(enum_reduce), MlFlags: METH_NOARGS, MlDoc: reduce_doc},
			{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias), MlFlags: METH_O | METH_CLASS,
				MlDoc: "'enumerate' objects are generic over the type of their values"},
		},
		TpNew:        enum_new,
		TpVectorcall: enumerate_vectorcall,
		layout:       layoutOf[enumobject](0),
	}
	PyReversed_Type = TypeObject{
		TpName:      "reversed",
		TpBasicsize: 32,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE,
		TpDoc:       reversed_new__doc__,
		TpIter:      PyObject_SelfIter,
		TpIternext:  reversed_next,
		TpMethods: []PyMethodDef{
			{MlName: "__length_hint__", MlMeth: methNoargs(reversed_len), MlFlags: METH_NOARGS, MlDoc: length_hint_doc},
			{MlName: "__reduce__", MlMeth: methNoargs(reversed_reduce), MlFlags: METH_NOARGS, MlDoc: reduce_doc},
			{MlName: "__setstate__", MlMeth: methO(reversed_setstate), MlFlags: METH_O, MlDoc: setstate_doc},
		},
		TpNew:        reversed_new,
		TpVectorcall: reversed_vectorcall,
		layout:       layoutOf[reversedobject](0),
	}
	registerStaticType(&PyEnum_Type)
	registerStaticType(&PyReversed_Type)
}
