// Translates Modules/_bisectmodule.c of CPython 3.15.3 with
// Modules/clinic/_bisectmodule.c.h: the built-in module _bisect, the C
// implementation of the bisection functions of the bisect module.
//
// orochi: how this differs from CPython:
//   - The module state (bisect_state, the interned "insert") is made by
//     bisect_modexec for each module object (PyModule_SetState), where C
//     allocates m_size bytes of state with the module object.
//   - _PyObject_CallMethod(a, state->str_insert, "nO", index, x) of
//     Objects/call.c is written out as that function makes the call
//     (bisect_insort_call): Py_BuildValue's format strings are not
//     translated (modsupport.go).
//   - get_sq_item's "m && m->sq_item" is tp.SqItem != nil: the sequence and
//     mapping methods are embedded in the type (object_h.go).
//   - Py_EnterRecursiveCall is ceval.go's _Py_EnterRecursiveCall.
//   - The static module_doc is bisect_module_doc: the package is one
//     namespace.
//   - Reference counting and the module's clear and free functions
//     disappear.

/* Bisection algorithms. Drop in replacement for bisect.py

Converted to C by Dmitry Vasiliev (dima at hlabs.spb.ru).
*/

package vm

/*[clinic input]
module _bisect
[clinic start generated code]*/

// bisect_state is the state of the _bisect module.
type bisect_state struct {
	str_insert Value
}

// get_bisect_state returns the state of the module.
func get_bisect_state(module Value) *bisect_state {
	state := asModule(module).mdState // PyModule_GetState(module)
	return state.(*bisect_state)
}

// get_sq_item returns the sq_item slot of the type of s, or nil with a
// TypeError set when s is not a sequence.
func get_sq_item(ts *ThreadState, s Value) ssizeargfunc {
	// The parts of PySequence_GetItem that we only need to do once
	tp := Py_TYPE(s)
	if tp.SqItem != nil { // m && m->sq_item (orochi: see the file's comment)
		return tp.SqItem
	}
	var msg string
	if tp.MpSubscript != nil {
		msg = "%.200s is not a sequence"
	} else {
		msg = "'%.200s' object does not support indexing"
	}
	PyErr_Format(ts, PyExc_TypeError, msg, tp.TpName)
	return nil
}

func internal_bisect_right(ts *ThreadState, list, item Value, lo, hi int, key Value) int {
	var litem Value
	var mid int
	var res int
	var sq_item ssizeargfunc
	var tp *TypeObject
	var compare richcmpfunc

	if hi == -1 {
		hi = PySequence_Size(ts, list)
		if hi < 0 {
			return -1
		}
	}
	sq_item = get_sq_item(ts, list)
	if sq_item == nil {
		return -1
	}
	if _Py_EnterRecursiveCall(ts, " in _bisect.bisect_right") != 0 {
		return -1
	}
	tp = Py_TYPE(item)
	compare = tp.TpRichcompare
	for lo < hi {
		/* The (size_t)cast ensures that the addition and subsequent division
		   are performed as unsigned operations, avoiding difficulties from
		   signed overflow.  (See issue 13496.) */
		mid = int((uint(lo) + uint(hi)) / 2)
		// PySequence_GetItem, but we already checked the types.
		litem = sq_item(ts, list, mid)
		if litem.IsNULL() {
			goto error
		}
		if !Is(key, Py_None) {
			newitem := PyObject_CallOneArg(ts, key, litem)
			if newitem.IsNULL() {
				goto error
			}
			litem = newitem // Py_SETREF(litem, newitem)
		}
		/* if item < key(list[mid]):
		 *     hi = mid
		 * else:
		 *     lo = mid + 1
		 */
		if compare != nil && Py_IS_TYPE(litem, tp) {
			// A fast path for comparing objects of the same type
			res_obj := compare(ts, item, litem, Py_LT)
			if Is(res_obj, Py_True) {
				hi = mid
				continue
			}
			if Is(res_obj, Py_False) {
				lo = mid + 1
				continue
			}
			if res_obj.IsNULL() {
				goto error
			}
			if Is(res_obj, Py_NotImplemented) {
				compare = nil
				res = PyObject_RichCompareBool(ts, item, litem, Py_LT)
			} else {
				res = PyObject_IsTrue(ts, res_obj)
			}
		} else {
			// A default path for comparing arbitrary objects
			res = PyObject_RichCompareBool(ts, item, litem, Py_LT)
		}
		if res < 0 {
			goto error
		}
		if res != 0 {
			hi = mid
		} else {
			lo = mid + 1
		}
	}
	_Py_LeaveRecursiveCall(ts)
	return lo
error:
	_Py_LeaveRecursiveCall(ts)
	return -1
}

// _bisect_bisect_right__doc__ is the doc of bisect_right.
const _bisect_bisect_right__doc__ = "bisect_right($module, /, a, x, lo=0, hi=None, *, key=None)\n" +
	"--\n" +
	"\n" +
	"Return the index where to insert item x in list a, assuming a is sorted.\n" +
	"\n" +
	"The return value i is such that all e in a[:i] have e <= x, and all e in\n" +
	"a[i:] have e > x.  So if x already appears in the list, a.insert(i, x)\n" +
	"will insert just after the rightmost x already there.\n" +
	"\n" +
	"Optional args lo (default 0) and hi (default len(a)) bound the\n" +
	"slice of a to be searched.\n" +
	"\n" +
	"A custom key function can be supplied to customize the sort order."

// _bisect_bisect_right_parser describes the parameters of bisect_right.
var _bisect_bisect_right_parser = _PyArg_Parser{
	keywords: []string{"a", "x", "lo", "hi", "key"},
	fname:    "bisect_right",
}

// _bisect_bisect_right is the parsing of bisect_right's arguments that
// Argument Clinic generates.
func _bisect_bisect_right(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [5]Value
	noptargs := len(args) - 2 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 2
	var a, x Value
	lo := 0
	hi := -1
	key := Py_None
	var _return_value int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_bisect_bisect_right_parser,
		/*minpos*/ 2 /*maxpos*/, 4 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	x = args[1]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[2].IsNULL() {
		{
			ival := -1
			iobj := _PyNumber_Index(ts, args[2])
			if !iobj.IsNULL() {
				ival = PyLong_AsSsize_t(ts, iobj)
			}
			if ival == -1 && PyErr_Occurred(ts) != nil {
				goto exit
			}
			lo = ival
			if lo < 0 {
				PyErr_SetString(ts, PyExc_ValueError,
					"lo cannot be negative")
				goto exit
			}
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !args[3].IsNULL() {
		if _Py_convert_optional_to_ssize_t(ts, args[3], &hi) == 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
skip_optional_pos:
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	key = args[4]
skip_optional_kwonly:
	_return_value = _bisect_bisect_right_impl(ts, module, a, x, lo, hi, key)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromSsize_t(_return_value)

exit:
	return return_value
}

/*[clinic input]
_bisect.bisect_right -> Py_ssize_t

    a: object
    x: object
    lo: Py_ssize_t = 0
    hi: Py_ssize_t(c_default='-1', accept={int, NoneType}) = None
    *
    key: object = None

Return the index where to insert item x in list a, assuming a is sorted.

The return value i is such that all e in a[:i] have e <= x, and all e in
a[i:] have e > x.  So if x already appears in the list, a.insert(i, x)
will insert just after the rightmost x already there.

Optional args lo (default 0) and hi (default len(a)) bound the
slice of a to be searched.

A custom key function can be supplied to customize the sort order.
[clinic start generated code]*/

func _bisect_bisect_right_impl(ts *ThreadState, module, a, x Value, lo, hi int, key Value) int {
	return internal_bisect_right(ts, a, x, lo, hi, key)
}

// bisect_insort_call is _PyObject_CallMethod(a, name, "nO", index, x) of
// Objects/call.c (orochi: see the file's comment): a.name(index, x), with
// callmethod's check that the attribute is callable.
func bisect_insort_call(ts *ThreadState, a, name Value, index int, x Value) Value {
	if a.IsNULL() || name.IsNULL() {
		return null_error(ts)
	}

	callable := PyObject_GetAttr(ts, a, name)
	if callable.IsNULL() {
		return NULL
	}

	// callmethod
	if !PyCallable_Check(callable) {
		PyErr_Format(ts, PyExc_TypeError,
			"attribute of type '%.200s' is not callable",
			Py_TYPE(callable).TpName)
		return NULL
	}
	// _PyObject_CallFunctionVa with "nO": the arguments index (an int) and x.
	return PyObject_Vectorcall(ts, callable, []Value{PyLong_FromSsize_t(index), x}, nil)
}

// _bisect_insort_right__doc__ is the doc of insort_right.
const _bisect_insort_right__doc__ = "insort_right($module, /, a, x, lo=0, hi=None, *, key=None)\n" +
	"--\n" +
	"\n" +
	"Insert item x in list a, and keep it sorted assuming a is sorted.\n" +
	"\n" +
	"If x is already in a, insert it to the right of the rightmost x.\n" +
	"\n" +
	"Optional args lo (default 0) and hi (default len(a)) bound the\n" +
	"slice of a to be searched.\n" +
	"\n" +
	"A custom key function can be supplied to customize the sort order."

// _bisect_insort_right_parser describes the parameters of insort_right.
var _bisect_insort_right_parser = _PyArg_Parser{
	keywords: []string{"a", "x", "lo", "hi", "key"},
	fname:    "insort_right",
}

// _bisect_insort_right is the parsing of insort_right's arguments that
// Argument Clinic generates.
func _bisect_insort_right(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [5]Value
	noptargs := len(args) - 2 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 2
	var a, x Value
	lo := 0
	hi := -1
	key := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_bisect_insort_right_parser,
		/*minpos*/ 2 /*maxpos*/, 4 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	x = args[1]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[2].IsNULL() {
		{
			ival := -1
			iobj := _PyNumber_Index(ts, args[2])
			if !iobj.IsNULL() {
				ival = PyLong_AsSsize_t(ts, iobj)
			}
			if ival == -1 && PyErr_Occurred(ts) != nil {
				goto exit
			}
			lo = ival
			if lo < 0 {
				PyErr_SetString(ts, PyExc_ValueError,
					"lo cannot be negative")
				goto exit
			}
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !args[3].IsNULL() {
		if _Py_convert_optional_to_ssize_t(ts, args[3], &hi) == 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
skip_optional_pos:
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	key = args[4]
skip_optional_kwonly:
	return_value = _bisect_insort_right_impl(ts, module, a, x, lo, hi, key)

exit:
	return return_value
}

/*[clinic input]
_bisect.insort_right

    a: object
    x: object
    lo: Py_ssize_t = 0
    hi: Py_ssize_t(c_default='-1', accept={int, NoneType}) = None
    *
    key: object = None

Insert item x in list a, and keep it sorted assuming a is sorted.

If x is already in a, insert it to the right of the rightmost x.

Optional args lo (default 0) and hi (default len(a)) bound the
slice of a to be searched.

A custom key function can be supplied to customize the sort order.
[clinic start generated code]*/

func _bisect_insort_right_impl(ts *ThreadState, module, a, x Value, lo, hi int, key Value) Value {
	var result, key_x Value
	var index int

	if Is(key, Py_None) {
		index = internal_bisect_right(ts, a, x, lo, hi, key)
	} else {
		key_x = PyObject_CallOneArg(ts, key, x)
		if key_x.IsNULL() {
			return NULL
		}
		index = internal_bisect_right(ts, a, key_x, lo, hi, key)
	}
	if index < 0 {
		return NULL
	}
	if PyList_CheckExact(a) {
		if PyList_Insert(ts, a, index, x) < 0 {
			return NULL
		}
	} else {
		state := get_bisect_state(module)
		result = bisect_insort_call(ts, a, state.str_insert, index, x)
		if result.IsNULL() {
			return NULL
		}
	}

	return Py_None
}

func internal_bisect_left(ts *ThreadState, list, item Value, lo, hi int, key Value) int {
	var litem Value
	var mid int
	var res int
	var sq_item ssizeargfunc
	var tp *TypeObject
	var compare richcmpfunc

	if hi == -1 {
		hi = PySequence_Size(ts, list)
		if hi < 0 {
			return -1
		}
	}
	sq_item = get_sq_item(ts, list)
	if sq_item == nil {
		return -1
	}
	if _Py_EnterRecursiveCall(ts, " in _bisect.bisect_left") != 0 {
		return -1
	}
	tp = Py_TYPE(item)
	compare = tp.TpRichcompare
	for lo < hi {
		/* The (size_t)cast ensures that the addition and subsequent division
		   are performed as unsigned operations, avoiding difficulties from
		   signed overflow.  (See issue 13496.) */
		mid = int((uint(lo) + uint(hi)) / 2)
		// PySequence_GetItem, but we already checked the types.
		litem = sq_item(ts, list, mid)
		if litem.IsNULL() {
			goto error
		}
		if !Is(key, Py_None) {
			newitem := PyObject_CallOneArg(ts, key, litem)
			if newitem.IsNULL() {
				goto error
			}
			litem = newitem // Py_SETREF(litem, newitem)
		}
		/* if key(list[mid]) < item:
		 *     lo = mid + 1
		 * else:
		 *     hi = mid
		 */
		if compare != nil && Py_IS_TYPE(litem, tp) {
			// A fast path for comparing objects of the same type
			res_obj := compare(ts, litem, item, Py_LT)
			if Is(res_obj, Py_True) {
				lo = mid + 1
				continue
			}
			if Is(res_obj, Py_False) {
				hi = mid
				continue
			}
			if res_obj.IsNULL() {
				goto error
			}
			if Is(res_obj, Py_NotImplemented) {
				compare = nil
				res = PyObject_RichCompareBool(ts, litem, item, Py_LT)
			} else {
				res = PyObject_IsTrue(ts, res_obj)
			}
		} else {
			// A default path for comparing arbitrary objects
			res = PyObject_RichCompareBool(ts, litem, item, Py_LT)
		}
		if res < 0 {
			goto error
		}
		if res != 0 {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	_Py_LeaveRecursiveCall(ts)
	return lo
error:
	_Py_LeaveRecursiveCall(ts)
	return -1
}

// _bisect_bisect_left__doc__ is the doc of bisect_left.
const _bisect_bisect_left__doc__ = "bisect_left($module, /, a, x, lo=0, hi=None, *, key=None)\n" +
	"--\n" +
	"\n" +
	"Return the index where to insert item x in list a, assuming a is sorted.\n" +
	"\n" +
	"The return value i is such that all e in a[:i] have e < x, and all e in\n" +
	"a[i:] have e >= x.  So if x already appears in the list, a.insert(i, x)\n" +
	"will insert just before the leftmost x already there.\n" +
	"\n" +
	"Optional args lo (default 0) and hi (default len(a)) bound the\n" +
	"slice of a to be searched.\n" +
	"\n" +
	"A custom key function can be supplied to customize the sort order."

// _bisect_bisect_left_parser describes the parameters of bisect_left.
var _bisect_bisect_left_parser = _PyArg_Parser{
	keywords: []string{"a", "x", "lo", "hi", "key"},
	fname:    "bisect_left",
}

// _bisect_bisect_left is the parsing of bisect_left's arguments that
// Argument Clinic generates.
func _bisect_bisect_left(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [5]Value
	noptargs := len(args) - 2 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 2
	var a, x Value
	lo := 0
	hi := -1
	key := Py_None
	var _return_value int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_bisect_bisect_left_parser,
		/*minpos*/ 2 /*maxpos*/, 4 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	x = args[1]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[2].IsNULL() {
		{
			ival := -1
			iobj := _PyNumber_Index(ts, args[2])
			if !iobj.IsNULL() {
				ival = PyLong_AsSsize_t(ts, iobj)
			}
			if ival == -1 && PyErr_Occurred(ts) != nil {
				goto exit
			}
			lo = ival
			if lo < 0 {
				PyErr_SetString(ts, PyExc_ValueError,
					"lo cannot be negative")
				goto exit
			}
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !args[3].IsNULL() {
		if _Py_convert_optional_to_ssize_t(ts, args[3], &hi) == 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
skip_optional_pos:
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	key = args[4]
skip_optional_kwonly:
	_return_value = _bisect_bisect_left_impl(ts, module, a, x, lo, hi, key)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromSsize_t(_return_value)

exit:
	return return_value
}

/*[clinic input]
_bisect.bisect_left -> Py_ssize_t

    a: object
    x: object
    lo: Py_ssize_t = 0
    hi: Py_ssize_t(c_default='-1', accept={int, NoneType}) = None
    *
    key: object = None

Return the index where to insert item x in list a, assuming a is sorted.

The return value i is such that all e in a[:i] have e < x, and all e in
a[i:] have e >= x.  So if x already appears in the list, a.insert(i, x)
will insert just before the leftmost x already there.

Optional args lo (default 0) and hi (default len(a)) bound the
slice of a to be searched.

A custom key function can be supplied to customize the sort order.
[clinic start generated code]*/

func _bisect_bisect_left_impl(ts *ThreadState, module, a, x Value, lo, hi int, key Value) int {
	return internal_bisect_left(ts, a, x, lo, hi, key)
}

// _bisect_insort_left__doc__ is the doc of insort_left.
const _bisect_insort_left__doc__ = "insort_left($module, /, a, x, lo=0, hi=None, *, key=None)\n" +
	"--\n" +
	"\n" +
	"Insert item x in list a, and keep it sorted assuming a is sorted.\n" +
	"\n" +
	"If x is already in a, insert it to the left of the leftmost x.\n" +
	"\n" +
	"Optional args lo (default 0) and hi (default len(a)) bound the\n" +
	"slice of a to be searched.\n" +
	"\n" +
	"A custom key function can be supplied to customize the sort order."

// _bisect_insort_left_parser describes the parameters of insort_left.
var _bisect_insort_left_parser = _PyArg_Parser{
	keywords: []string{"a", "x", "lo", "hi", "key"},
	fname:    "insort_left",
}

// _bisect_insort_left is the parsing of insort_left's arguments that
// Argument Clinic generates.
func _bisect_insort_left(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [5]Value
	noptargs := len(args) - 2 // nargs + (kwnames ? PyTuple_GET_SIZE(kwnames) : 0) - 2
	var a, x Value
	lo := 0
	hi := -1
	key := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_bisect_insort_left_parser,
		/*minpos*/ 2 /*maxpos*/, 4 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	a = args[0]
	x = args[1]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[2].IsNULL() {
		{
			ival := -1
			iobj := _PyNumber_Index(ts, args[2])
			if !iobj.IsNULL() {
				ival = PyLong_AsSsize_t(ts, iobj)
			}
			if ival == -1 && PyErr_Occurred(ts) != nil {
				goto exit
			}
			lo = ival
			if lo < 0 {
				PyErr_SetString(ts, PyExc_ValueError,
					"lo cannot be negative")
				goto exit
			}
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !args[3].IsNULL() {
		if _Py_convert_optional_to_ssize_t(ts, args[3], &hi) == 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
skip_optional_pos:
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	key = args[4]
skip_optional_kwonly:
	return_value = _bisect_insort_left_impl(ts, module, a, x, lo, hi, key)

exit:
	return return_value
}

/*[clinic input]
_bisect.insort_left

    a: object
    x: object
    lo: Py_ssize_t = 0
    hi: Py_ssize_t(c_default='-1', accept={int, NoneType}) = None
    *
    key: object = None

Insert item x in list a, and keep it sorted assuming a is sorted.

If x is already in a, insert it to the left of the leftmost x.

Optional args lo (default 0) and hi (default len(a)) bound the
slice of a to be searched.

A custom key function can be supplied to customize the sort order.
[clinic start generated code]*/

func _bisect_insort_left_impl(ts *ThreadState, module, a, x Value, lo, hi int, key Value) Value {
	var result, key_x Value
	var index int

	if Is(key, Py_None) {
		index = internal_bisect_left(ts, a, x, lo, hi, key)
	} else {
		key_x = PyObject_CallOneArg(ts, key, x)
		if key_x.IsNULL() {
			return NULL
		}
		index = internal_bisect_left(ts, a, key_x, lo, hi, key)
	}
	if index < 0 {
		return NULL
	}
	if PyList_CheckExact(a) {
		if PyList_Insert(ts, a, index, x) < 0 {
			return NULL
		}
	} else {
		state := get_bisect_state(module)
		result = bisect_insort_call(ts, a, state.str_insert, index, x)
		if result.IsNULL() {
			return NULL
		}
	}

	return Py_None
}

// bisect_methods are the functions of the _bisect module.
var bisect_methods = []PyMethodDef{
	{MlName: "bisect_right", MlMeth: methFastcallKw(_bisect_bisect_right), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _bisect_bisect_right__doc__},
	{MlName: "insort_right", MlMeth: methFastcallKw(_bisect_insort_right), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _bisect_insort_right__doc__},
	{MlName: "bisect_left", MlMeth: methFastcallKw(_bisect_bisect_left), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _bisect_bisect_left__doc__},
	{MlName: "insort_left", MlMeth: methFastcallKw(_bisect_insort_left), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _bisect_insort_left__doc__},
}

// bisect_module_doc is the doc of the module (C's module_doc; orochi: see
// the file's comment).
const bisect_module_doc = "Bisection algorithms.\n" +
	"\n" +
	"This module provides support for maintaining a list in sorted order without\n" +
	"having to sort the list after each insertion. For long lists of items with\n" +
	"expensive comparison operations, this can be an improvement over the more\n" +
	"common approach.\n"

// bisect_modexec fills in the state of the _bisect module.
func bisect_modexec(ts *ThreadState, m Value) int {
	// orochi: C allocates the state (m_size bytes) with the module object.
	PyModule_SetState(m, &bisect_state{})
	state := get_bisect_state(m)
	str_insert := PyUnicode_InternFromString(ts, "insert")
	if str_insert == nil {
		return -1
	}
	state.str_insert = str_insert.value()
	return 0
}

// _bisectmodule is the definition of the _bisect module.
var _bisectmodule = PyModuleDef{
	MName:    "_bisect",
	MDoc:     bisect_module_doc,
	MMethods: bisect_methods,
	MExec:    bisect_modexec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__bisect makes the _bisect module.
func PyInit__bisect(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_bisectmodule)
}

func init() {
	PyImport_AppendInittab("_bisect", PyInit__bisect)
}
