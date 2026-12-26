// Translates Objects/object.c of CPython 3.15.3: the generic object
// operations (repr, str, comparison, hashing, truth, attributes) and the
// None and NotImplemented singletons.

package vm

import (
	"unsafe"

	"github.com/i2y/orochi/internal/bytecode"
)

// The singletons.
var (
	_Py_NoneStruct           Object
	_Py_NotImplementedStruct Object

	// Py_None is None.
	Py_None = Value{O: &_Py_NoneStruct}
	// Py_NotImplemented is NotImplemented.
	Py_NotImplemented = Value{O: &_Py_NotImplementedStruct}
)

// Py_RETURN_NOTIMPLEMENTED is the value slot functions return when they do
// not implement an operation for their operands.
func Py_RETURN_NOTIMPLEMENTED() Value { return Py_NotImplemented }

// PyObject_Repr returns repr(v).
func PyObject_Repr(ts *ThreadState, v Value) Value {
	if v.IsNULL() {
		return PyUnicode_FromString("<NULL>")
	}
	if Py_TYPE(v).TpRepr == nil {
		return PyUnicode_FromFormat(ts, "<%s object at %p>", Py_TYPE(v).TpName, v)
	}
	// It is possible for a type to have a tp_repr representation that loops
	// infinitely.
	if _Py_EnterRecursiveCallTstate(ts, " while getting the repr of an object") != 0 {
		return NULL
	}
	res := Py_TYPE(v).TpRepr(ts, v)
	_Py_LeaveRecursiveCallTstate(ts)
	if res.IsNULL() {
		return NULL
	}
	if !PyUnicode_Check(res) {
		return PyErr_Format(ts, PyExc_TypeError,
			"%T.__repr__() must return a str, not %T", v, res)
	}
	return res
}

// PyObject_Str returns str(v).
func PyObject_Str(ts *ThreadState, v Value) Value {
	if v.IsNULL() {
		return PyUnicode_FromString("<NULL>")
	}
	if PyUnicode_CheckExact(v) {
		return v
	}
	if Py_TYPE(v).TpStr == nil {
		return PyObject_Repr(ts, v)
	}
	// It is possible for a type to have a tp_str representation that loops
	// infinitely.
	if _Py_EnterRecursiveCallTstate(ts, " while getting the str of an object") != 0 {
		return NULL
	}
	res := Py_TYPE(v).TpStr(ts, v)
	_Py_LeaveRecursiveCallTstate(ts)
	if res.IsNULL() {
		return NULL
	}
	if !PyUnicode_Check(res) {
		return PyErr_Format(ts, PyExc_TypeError,
			"%T.__str__() must return a str, not %T", v, res)
	}
	return res
}

// _Py_SwappedOp maps each comparison to the one with the operands swapped.
var _Py_SwappedOp = [6]int{Py_GT, Py_GE, Py_EQ, Py_NE, Py_LT, Py_LE}

var opstrings = [6]string{"<", "<=", "==", "!=", ">", ">="}

// do_richcompare compares v and w: v's method, or w's reflected one first
// when w's type is a subclass of v's.
func do_richcompare(ts *ThreadState, v, w Value, op int) Value {
	checkedReverseOp := false
	if !Py_IS_TYPE(v, Py_TYPE(w)) && PyType_IsSubtype(Py_TYPE(w), Py_TYPE(v)) {
		if f := Py_TYPE(w).TpRichcompare; f != nil {
			checkedReverseOp = true
			res := f(ts, w, v, _Py_SwappedOp[op])
			if !Is(res, Py_NotImplemented) {
				return res
			}
		}
	}
	if f := Py_TYPE(v).TpRichcompare; f != nil {
		res := f(ts, v, w, op)
		if !Is(res, Py_NotImplemented) {
			return res
		}
	}
	if !checkedReverseOp {
		if f := Py_TYPE(w).TpRichcompare; f != nil {
			res := f(ts, w, v, _Py_SwappedOp[op])
			if !Is(res, Py_NotImplemented) {
				return res
			}
		}
	}
	// If neither object implements it, provide a sensible default for ==
	// and !=, but raise an exception for ordering.
	switch op {
	case Py_EQ:
		return PyBool_FromLong(Is(v, w))
	case Py_NE:
		return PyBool_FromLong(!Is(v, w))
	}
	return PyErr_Format(ts, PyExc_TypeError,
		"'%s' not supported between instances of '%.100s' and '%.100s'",
		opstrings[op], Py_TYPE(v).TpName, Py_TYPE(w).TpName)
}

// PyObject_RichCompare compares v and w with the operator op (Py_LT, ...).
func PyObject_RichCompare(ts *ThreadState, v, w Value, op int) Value {
	// orochi: only the testcapi build has C's check, which costs a clock
	// cycle on a hot path; no caller in Go passes NULL.
	if testcapiBuild && (v.IsNULL() || w.IsNULL()) {
		if PyErr_Occurred(ts) == nil {
			PyErr_BadInternalCall(ts)
		}
		return NULL
	}
	if _Py_EnterRecursiveCallTstate(ts, " in comparison") != 0 {
		return NULL
	}
	res := do_richcompare(ts, v, w, op)
	_Py_LeaveRecursiveCallTstate(ts)
	return res
}

// PyObject_RichCompareBool compares v and w and returns the truth of the
// result, or -1 on error. Identity implies equality.
func PyObject_RichCompareBool(ts *ThreadState, v, w Value, op int) int {
	// orochi: two ints held in values and, for ==, two exact strs are compared
	// here: list.index, min, sorted and the like end here for each item.
	if v.O == smallIntObject && w.O == smallIntObject {
		return b2i(compareTruth(bytecode.Op(op), intOrder(v.smallInt(), w.smallInt())))
	}
	// Quick result when objects are the same. Guarantees that identity
	// implies equality.
	if Is(v, w) {
		if op == Py_EQ {
			return 1
		} else if op == Py_NE {
			return 0
		}
	} else if op == Py_EQ && v.O.ObType == &PyUnicode_Type && w.O.ObType == &PyUnicode_Type {
		return b2i(unicode_eq(asStr(v), asStr(w)))
	}
	return richCompareTruth(ts, v, w, op)
}

// richCompareTruth is PyObject_RichCompareBool without its short ways.
func richCompareTruth(ts *ThreadState, v, w Value, op int) int {
	res := PyObject_RichCompare(ts, v, w, op)
	if res.IsNULL() {
		return -1
	}
	if PyBool_Check(res) {
		if Is(res, Py_True) {
			return 1
		}
		return 0
	}
	return PyObject_IsTrue(ts, res)
}

// richCompareNewItem is PyObject_RichCompareBool(item, w, Py_EQ) for an item
// that the caller has just made. orochi: a float of C's is a new object there,
// so it is never identical to w and a NaN equals nothing, where two inline
// floats with the same bits are identical.
func richCompareNewItem(ts *ThreadState, item, w Value) int {
	if item.isInlineFloat() && w.isInlineFloat() {
		if item.inlineFloat() == w.inlineFloat() {
			return 1
		}
		return 0
	}
	return PyObject_RichCompareBool(ts, item, w, Py_EQ)
}

// PyObject_HashNotImplemented raises the TypeError of an unhashable object.
func PyObject_HashNotImplemented(ts *ThreadState, v Value) Py_hash_t {
	PyErr_Format(ts, PyExc_TypeError, "unhashable type: '%.200s'", Py_TYPE(v).TpName)
	return -1
}

// PyObject_Hash returns hash(v), or -1 on error.
func PyObject_Hash(ts *ThreadState, v Value) Py_hash_t {
	tp := Py_TYPE(v)
	if tp.TpHash != nil {
		return tp.TpHash(ts, v)
	}
	// To keep to the general practice that inheriting solely from object in
	// C code should work without an explicit call to PyType_Ready, we
	// implicitly call PyType_Ready here and then check the tp_hash slot
	// again.
	if !_PyType_IsReady(tp) {
		if PyType_Ready(ts, tp) < 0 {
			return -1
		}
		if tp.TpHash != nil {
			return tp.TpHash(ts, v)
		}
	}
	// Otherwise, the object can't be hashed.
	return PyObject_HashNotImplemented(ts, v)
}

// PyObject_IsTrue returns the truth of v: 1, 0, or -1 on error.
func PyObject_IsTrue(ts *ThreadState, v Value) int {
	switch {
	case Is(v, Py_True):
		return 1
	case Is(v, Py_False), Is(v, Py_None):
		return 0
	case v.isSmallInt():
		if v.N != 0 {
			return 1
		}
		return 0
	}
	s := Py_TYPE(v).TypeSlots
	var res int
	if f := s.NbBool; f != nil {
		res = f(ts, v)
	} else if f := s.MpLength; f != nil {
		res = f(ts, v)
	} else if f := s.SqLength; f != nil {
		res = f(ts, v)
	} else {
		return 1
	}
	// if it is negative, it should be either -1 or -2
	if res > 0 {
		return 1
	}
	return res
}

// PyObject_Not returns the truth of not v: 1, 0, or -1 on error.
func PyObject_Not(ts *ThreadState, v Value) int {
	res := PyObject_IsTrue(ts, v)
	if res < 0 {
		return res
	}
	if res == 0 {
		return 1
	}
	return 0
}

// PyCallable_Check reports whether x is callable.
func PyCallable_Check(x Value) bool {
	if x.IsNULL() {
		return false
	}
	return Py_TYPE(x).TpCall != nil
}

// PyObject_GetAttr returns getattr(v, name).
func PyObject_GetAttr(ts *ThreadState, v Value, name Value) Value {
	tp := Py_TYPE(v)
	if !PyUnicode_Check(name) {
		return PyErr_Format(ts, PyExc_TypeError,
			"attribute name must be string, not '%.200s'", Py_TYPE(name).TpName)
	}
	return pyObjectGetAttr(ts, tp, v, asStr(name))
}

// held_getattr is PyObject_GetAttr(held, name) for a getter that asks the
// object that its own object holds for an attribute, such as closed of
// io.BufferedReader. orochi: held can be the object itself, or the first of
// millions, so the call counts as a recursive one. CPython has no check
// there and crashes.
//
// Calls that nest more than heldDepthMax deep raise the interrupt of a cancelled
// Run when it is due. The files that such a Run and the end of an Executor still
// close can be a million, one over the other: each asks for closed all the way
// down. A file with more than heldDepthMax files under it is then not closed,
// neither by its finalizer, to which closed raises, nor by its close method, so
// what it holds is lost. The files below it are closed and written.
func held_getattr(ts *ThreadState, held, name Value) Value {
	if _Py_EnterRecursiveCall(ts, "") != 0 {
		return NULL
	}
	var res Value
	ts.heldDepth++
	if ts.heldDepth <= heldDepthMax || _PyThreadState_CheckCancel(ts) == 0 {
		res = PyObject_GetAttr(ts, held, name)
	}
	ts.heldDepth--
	_Py_LeaveRecursiveCall(ts)
	return res
}

// heldDepthMax is more than the files that a program puts one over the other.
const heldDepthMax = 32

// pyObjectGetAttr calls the tp_getattro of tp.
func pyObjectGetAttr(ts *ThreadState, tp *TypeObject, v Value, name *StrObject) Value {
	if tp.TpGetattro != nil {
		result := tp.TpGetattro(ts, v, name)
		if result.IsNULL() {
			_PyObject_SetAttributeErrorContext(ts, v, name)
		}
		return result
	}
	PyErr_Format(ts, PyExc_AttributeError,
		"'%.100s' object has no attribute '%U'", tp.TpName, name)
	_PyObject_SetAttributeErrorContext(ts, v, name)
	return NULL
}

// PyObject_GetAttrString returns getattr(v, name).
func PyObject_GetAttrString(ts *ThreadState, v Value, name string) Value {
	return pyObjectGetAttr(ts, Py_TYPE(v), v, PyUnicode_InternFromString(ts, name))
}

// PyObject_GetOptionalAttr looks up the attribute name of v: it stores it
// in result and returns 1, stores NULL and returns 0 when there is none
// (AttributeError is suppressed), or returns -1 on another error.
func PyObject_GetOptionalAttr(ts *ThreadState, v Value, name Value, result *Value) int {
	tp := Py_TYPE(v)
	if !PyUnicode_Check(name) {
		PyErr_Format(ts, PyExc_TypeError,
			"attribute name must be string, not '%.200s'", Py_TYPE(name).TpName)
		*result = NULL
		return -1
	}
	n := asStr(name)
	if isFunc(tp.TpGetattro, PyObject_GenericGetAttr) {
		*result = _PyObject_GenericGetAttrWithDict(ts, v, n, nil, true)
		if !result.IsNULL() {
			return 1
		}
		if PyErr_Occurred(ts) != nil {
			return -1
		}
		return 0
	}
	if isFunc(tp.TpGetattro, type_getattro) {
		suppressMissingAttributeException := false
		*result = _Py_type_getattro_impl(ts, asType(v), n, &suppressMissingAttributeException)
		if suppressMissingAttributeException {
			// return 0 without having to clear the exception
			return 0
		}
	} else if isFunc(tp.TpGetattro, _Py_module_getattro) {
		// We do not want to call _PyModule_GetAttro here, because it
		// raises a fully formed AttributeError message.
		*result = _Py_module_getattro_impl(ts, asModule(v), n, true)
		if !result.IsNULL() {
			return 1
		}
		if PyErr_Occurred(ts) != nil {
			return -1
		}
		return 0
	} else if isFunc(tp.TpGetattro, super_getattro) {
		*result = super_getattro_impl(ts, v, n, true)
		if result.IsNULL() && PyErr_Occurred(ts) == nil {
			return 0
		}
	} else if tp.TpGetattro != nil {
		*result = tp.TpGetattro(ts, v, n)
	} else {
		*result = NULL
		return 0
	}
	if !result.IsNULL() {
		return 1
	}
	if !PyErr_ExceptionMatches(ts, PyExc_AttributeError) {
		return -1
	}
	PyErr_Clear(ts)
	return 0
}

// PyObject_GetOptionalAttrString is PyObject_GetOptionalAttr with a name
// given as a Go string.
func PyObject_GetOptionalAttrString(ts *ThreadState, v Value, name string, result *Value) int {
	return PyObject_GetOptionalAttr(ts, v, PyUnicode_InternFromString(ts, name).value(), result)
}

// PyObject_HasAttrWithError returns 1 if v has the attribute name, 0 if
// not, -1 on error.
func PyObject_HasAttrWithError(ts *ThreadState, v Value, name Value) int {
	var res Value
	return PyObject_GetOptionalAttr(ts, v, name, &res)
}

// PyObject_SetAttr sets (or, when value is NULL, deletes) the attribute
// name of v.
func PyObject_SetAttr(ts *ThreadState, v Value, name Value, value Value) int {
	if value.IsNULL() && PyErr_Occurred(ts) != nil {
		exc := PyErr_GetRaisedException(ts)
		PyErr_SetString(ts, PyExc_SystemError,
			"PyObject_SetAttr() must not be called with NULL value "+
				"and an exception set")
		_PyErr_ChainExceptions1(ts, exc)
		return -1
	}
	tp := Py_TYPE(v)
	if !PyUnicode_Check(name) {
		PyErr_Format(ts, PyExc_TypeError,
			"attribute name must be string, not '%.200s'", Py_TYPE(name).TpName)
		return -1
	}
	n := asStr(name)
	n = PyUnicode_InternMortal(ts, n)
	if tp.TpSetattro != nil {
		return tp.TpSetattro(ts, v, n, value)
	}
	if tp.TpGetattro == nil {
		if value.IsNULL() {
			PyErr_Format(ts, PyExc_TypeError,
				"'%.100s' object has no attributes (del .%U)", tp.TpName, n)
		} else {
			PyErr_Format(ts, PyExc_TypeError,
				"'%.100s' object has no attributes (assign to .%U)", tp.TpName, n)
		}
	} else {
		if value.IsNULL() {
			PyErr_Format(ts, PyExc_TypeError,
				"'%.100s' object has only read-only attributes (del .%U)", tp.TpName, n)
		} else {
			PyErr_Format(ts, PyExc_TypeError,
				"'%.100s' object has only read-only attributes (assign to .%U)", tp.TpName, n)
		}
	}
	return -1
}

// PyObject_SetAttrString is PyObject_SetAttr with a name given as a Go
// string.
func PyObject_SetAttrString(ts *ThreadState, v Value, name string, value Value) int {
	if value.IsNULL() && PyErr_Occurred(ts) != nil {
		exc := PyErr_GetRaisedException(ts)
		PyErr_SetString(ts, PyExc_SystemError,
			"PyObject_SetAttrString() must not be called with NULL value "+
				"and an exception set")
		_PyErr_ChainExceptions1(ts, exc)
		return -1
	}
	return PyObject_SetAttr(ts, v, PyUnicode_InternFromString(ts, name).value(), value)
}

// PyObject_DelAttr deletes the attribute name of v.
func PyObject_DelAttr(ts *ThreadState, v Value, name Value) int {
	return PyObject_SetAttr(ts, v, name, NULL)
}

// _PyObject_SetAttributeErrorContext sets the name and obj attributes of
// the AttributeError being raised, which suggestions use.
func _PyObject_SetAttributeErrorContext(ts *ThreadState, v Value, name *StrObject) int {
	// Only enrich the AttributeError of the attribute the caller asked for.
	if !PyErr_ExceptionMatches(ts, PyExc_AttributeError) {
		return 0
	}
	// Intercept AttributeError exceptions and augment them to offer
	// suggestions later.
	fresh := ts.excFresh
	exc := PyErr_GetRaisedException(ts)
	if !PyErr_GivenExceptionMatches(ts, exc, typeValue(PyExc_AttributeError)) {
		goto restore
	}
	{
		theExc := cast[PyAttributeErrorObject](exc.O)
		// Check if this exception was already augmented.
		if !theExc.name.IsNULL() || !theExc.obj.IsNULL() {
			goto restore
		}
		// Augment the exception with the name and object.
		if Py_TYPE(exc) == PyExc_AttributeError {
			theExc.name, theExc.obj = name.value(), v
			goto restore
		}
		if PyObject_SetAttr(ts, exc, _Py_ID.name.value(), name.value()) < 0 ||
			PyObject_SetAttr(ts, exc, _Py_ID.obj.value(), v) < 0 {
			return 1
		}
	}
restore:
	PyErr_SetRaisedException(ts, exc)
	ts.excFresh = fresh
	return 0
}

// PyObject_GenericGetAttr is the tp_getattro of objects whose attributes
// are their type's descriptors and their __dict__.
func PyObject_GenericGetAttr(ts *ThreadState, obj Value, name *StrObject) Value {
	return _PyObject_GenericGetAttrWithDict(ts, obj, name, nil, false)
}

// _PyObject_GenericGetAttrWithDict looks up name on obj: a data descriptor
// of its type, else its dict (dict, or the object's own when nil), else a
// non-data descriptor or other attribute of its type. With suppress, a
// missing attribute returns NULL without an exception.
func _PyObject_GenericGetAttrWithDict(ts *ThreadState, obj Value, name *StrObject, dict *DictObject, suppress bool) Value {
	// Make sure the logic of _PyObject_GetMethod is in sync with this
	// method.
	tp := Py_TYPE(obj)
	if !_PyType_IsReady(tp) {
		if PyType_Ready(ts, tp) < 0 {
			return NULL
		}
	}
	descr := _PyType_Lookup(ts, tp, name)
	var f descrgetfunc
	if !descr.IsNULL() {
		f = Py_TYPE(descr).TpDescrGet
		if f != nil && PyDescr_IsData(descr) {
			if suppress && Py_TYPE(descr) == &PyMemberDescr_Type {
				// orochi: an unset slot is absent without an exception that
				// is made to be dropped.
				if i, ok := pythonObjectSlot(descr, obj, false); ok {
					res := instExtOf(obj, tp.layout).slots[i]
					if res.IsNULL() {
						PyErr_Clear(ts)
					}
					return res
				}
			}
			res := f(ts, descr, obj, typeValue(Py_TYPE(obj)))
			if res.IsNULL() && suppress && PyErr_ExceptionMatches(ts, PyExc_AttributeError) {
				PyErr_Clear(ts)
			}
			return res
		}
	}
	if dict == nil {
		if dictptr := _PyObject_ComputedDictPointer(obj); dictptr != nil {
			dict = *dictptr
			if dict == nil {
				if attrNameActs(name) {
					dict = materializeInstanceDict(ts, obj, dictptr)
				} else if ext, ok := instanceShapeStorage(obj); ok {
					if res, found := shapeLookup(ext, name); found {
						return res
					}
				}
			}
		}
	}
	if dict != nil {
		var res Value
		rc := PyDict_GetItemRef(ts, dict.value(), name.value(), &res)
		if !res.IsNULL() {
			return res
		} else if rc < 0 {
			if suppress && PyErr_ExceptionMatches(ts, PyExc_AttributeError) {
				PyErr_Clear(ts)
			} else {
				return NULL
			}
		}
	}
	if f != nil {
		res := f(ts, descr, obj, typeValue(Py_TYPE(obj)))
		if res.IsNULL() && suppress && PyErr_ExceptionMatches(ts, PyExc_AttributeError) {
			PyErr_Clear(ts)
		}
		return res
	}
	if !descr.IsNULL() {
		return descr
	}
	if !suppress {
		PyErr_Format(ts, PyExc_AttributeError,
			"'%.100s' object has no attribute '%U'", tp.TpName, name)
		_PyObject_SetAttributeErrorContext(ts, obj, name)
	}
	return NULL
}

// PyObject_GenericSetAttr is the tp_setattro of objects whose attributes
// are their type's descriptors and their __dict__.
func PyObject_GenericSetAttr(ts *ThreadState, obj Value, name *StrObject, value Value) int {
	return _PyObject_GenericSetAttrWithDict(ts, obj, name, value, nil)
}

// _PyObject_GenericSetAttrWithDict sets (value NULL: deletes) the attribute
// name of obj: through a data descriptor of its type, else in its dict
// (dict, or the object's own when nil).
func _PyObject_GenericSetAttrWithDict(ts *ThreadState, obj Value, name *StrObject, value Value, dict *DictObject) int {
	tp := Py_TYPE(obj)
	if !_PyType_IsReady(tp) && PyType_Ready(ts, tp) < 0 {
		return -1
	}
	descr := _PyType_Lookup(ts, tp, name)
	if !descr.IsNULL() {
		if f := Py_TYPE(descr).TpDescrSet; f != nil {
			return f(ts, descr, obj, value)
		}
	}
	var res int
	if dict == nil {
		dictptr := _PyObject_ComputedDictPointer(obj)
		if dictptr == nil {
			if descr.IsNULL() {
				if isFunc(tp.TpSetattro, PyObject_GenericSetAttr) {
					PyErr_Format(ts, PyExc_AttributeError,
						"'%.100s' object has no attribute '%U' and no __dict__ for setting new attributes",
						tp.TpName, name)
				} else {
					PyErr_Format(ts, PyExc_AttributeError,
						"'%.100s' object has no attribute '%U'", tp.TpName, name)
				}
				_PyObject_SetAttributeErrorContext(ts, obj, name)
			} else {
				PyErr_Format(ts, PyExc_AttributeError,
					"'%.100s' object attribute '%U' is read-only", tp.TpName, name)
			}
			return -1
		}
		res = _PyObjectDict_SetItem(ts, tp, obj, dictptr, name, value)
	} else {
		if value.IsNULL() {
			res = PyDict_DelItem(ts, dict.value(), name.value())
		} else {
			res = PyDict_SetItem(ts, dict.value(), name.value(), value)
		}
	}
	if res < 0 && PyErr_ExceptionMatches(ts, PyExc_KeyError) {
		PyErr_Format(ts, PyExc_AttributeError,
			"'%.100s' object has no attribute '%U'", tp.TpName, name)
		_PyObject_SetAttributeErrorContext(ts, obj, name)
	}
	return res
}

// _PyObjectDict_SetItem stores value (NULL: deletes) under key in the dict
// at dictptr, making the dict first if there is none.
func _PyObjectDict_SetItem(ts *ThreadState, tp *TypeObject, obj Value, dictptr **DictObject, key *StrObject, value Value) int {
	dict := *dictptr
	if dict == nil && attrNameActs(key) {
		dict = materializeInstanceDict(ts, obj, dictptr)
	}
	if value.IsNULL() {
		// Deletion can remove a shape-stored attribute. Materialize first,
		// which also preserves the insertion order of the remaining entries.
		if dict == nil {
			if shapeDeleteLast(obj, key) {
				return 0
			}
			dict = materializeInstanceDict(ts, obj, dictptr)
			if dict == nil {
				if PyErr_Occurred(ts) != nil {
					return -1
				}
				PyErr_SetObject(ts, PyExc_KeyError, key.value())
				return -1
			}
		}
		return PyDict_DelItem(ts, dict.value(), key.value())
	}
	if dict == nil {
		if shapeStore(ts, obj, key, value) {
			return 0
		}
		dict = materializeInstanceDict(ts, obj, dictptr)
		if dict == nil {
			if PyErr_Occurred(ts) != nil {
				return -1
			}
			PyErr_SetString(ts, PyExc_SystemError, "cannot make the instance dictionary")
			return -1
		}
	}
	return PyDict_SetItem(ts, dict.value(), key.value(), value)
}

// _PyObject_ComputedDictPointer returns the location of obj's __dict__, or
// nil if its type gives its instances none.
func _PyObject_ComputedDictPointer(obj Value) **DictObject {
	l := Py_TYPE(obj).layout
	if l == nil || l.dictOffset == 0 || obj.O == smallIntObject || obj.O == floatObject {
		return nil
	}
	return (**DictObject)(unsafe.Add(unsafe.Pointer(obj.O), l.dictOffset))
}

// _PyObject_GetDictPtr returns the location of obj's __dict__, or nil.
func _PyObject_GetDictPtr(obj Value) **DictObject {
	return _PyObject_ComputedDictPointer(obj)
}

// PyObject_GenericGetDict is the getter of __dict__.
func PyObject_GenericGetDict(ts *ThreadState, obj Value, context any) Value {
	dictptr := _PyObject_GetDictPtr(obj)
	if dictptr == nil {
		PyErr_SetString(ts, PyExc_AttributeError, "This object has no __dict__")
		return NULL
	}
	if *dictptr == nil {
		if materializeInstanceDict(ts, obj, dictptr) == nil {
			return NULL
		}
	}
	return (*dictptr).value()
}

// PyObject_GenericSetDict is the setter of __dict__.
func PyObject_GenericSetDict(ts *ThreadState, obj Value, value Value, context any) int {
	dictptr := _PyObject_GetDictPtr(obj)
	if dictptr == nil {
		PyErr_SetString(ts, PyExc_AttributeError, "This object has no __dict__")
		return -1
	}
	if value.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError, "cannot delete __dict__")
		return -1
	}
	if !PyDict_Check(value) {
		PyErr_Format(ts, PyExc_TypeError,
			"__dict__ must be set to a dictionary, not a '%.200s'", Py_TYPE(value).TpName)
		return -1
	}
	dropShapeStorage(obj)
	*dictptr = asDict(value)
	return 0
}

// _PyObject_GetMethod looks up the method name of obj for a call. When the
// attribute is a method descriptor (a function, ...) of obj's type that no
// instance attribute shadows, it stores the unbound method in method and
// returns 1, so the caller passes obj as the first argument without making
// a bound method. Otherwise it stores the attribute (or NULL on error) and
// returns 0.
func _PyObject_GetMethod(ts *ThreadState, obj Value, name *StrObject, method *Value) int {
	tp := Py_TYPE(obj)
	if !_PyType_IsReady(tp) {
		if PyType_Ready(ts, tp) < 0 {
			return 0
		}
	}
	if !isFunc(tp.TpGetattro, PyObject_GenericGetAttr) || !PyUnicode_CheckExact(name.value()) {
		*method = PyObject_GetAttr(ts, obj, name.value())
		return 0
	}
	descr := _PyType_Lookup(ts, tp, name)
	var f descrgetfunc
	methFound := false
	if !descr.IsNULL() {
		if _PyType_HasFeature(Py_TYPE(descr), Py_TPFLAGS_METHOD_DESCRIPTOR) {
			methFound = true
		} else {
			f = Py_TYPE(descr).TpDescrGet
			if f != nil && PyDescr_IsData(descr) {
				*method = f(ts, descr, obj, typeValue(Py_TYPE(obj)))
				return 0
			}
		}
	}
	if dictptr := _PyObject_GetDictPtr(obj); dictptr != nil {
		if *dictptr != nil {
			var attr Value
			ret := PyDict_GetItemRef(ts, (*dictptr).value(), name.value(), &attr)
			if ret > 0 {
				*method = attr
				return 0
			} else if ret < 0 {
				*method = NULL
				return 0
			}
		} else if ext, ok := instanceShapeStorage(obj); ok {
			if attr, found := shapeLookup(ext, name); found {
				*method = attr
				return 0
			}
		}
	}
	if methFound {
		*method = descr
		return 1
	}
	if f != nil {
		*method = f(ts, descr, obj, typeValue(Py_TYPE(obj)))
		return 0
	}
	if !descr.IsNULL() {
		*method = descr
		return 0
	}
	PyErr_Format(ts, PyExc_AttributeError,
		"'%.100s' object has no attribute '%U'", tp.TpName, name)
	_PyObject_SetAttributeErrorContext(ts, obj, name)
	*method = NULL
	return 0
}

// _PyType_HasFeature reports whether t has the flags f.
func _PyType_HasFeature(t *TypeObject, f uint64) bool { return t.TpFlags&f != 0 }

// none_repr is repr(None).
func none_repr(ts *ThreadState, op Value) Value {
	return _Py_ID.None.value()
}

// none_bool is bool(None).
func none_bool(ts *ThreadState, v Value) int { return 0 }

// none_hash is hash(None), a constant (gh-99540).
func none_hash(ts *ThreadState, v Value) Py_hash_t { return 0xFCA86420 }

// none_new is NoneType.__new__.
func none_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	if (args != nil && len(args.ObItem) != 0) || (kwargs != nil && PyDict_GET_SIZE(kwargs) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "NoneType takes no arguments")
		return NULL
	}
	return Py_None
}

// notimplemented_repr is repr(NotImplemented).
func notimplemented_repr(ts *ThreadState, op Value) Value {
	return _Py_ID.NotImplemented.value()
}

// notimplemented_reduce is NotImplemented.__reduce__.
func notimplemented_reduce(ts *ThreadState, op Value) Value {
	return _Py_ID.NotImplemented.value()
}

// notimplemented_new is NotImplementedType.__new__.
func notimplemented_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	if (args != nil && len(args.ObItem) != 0) || (kwargs != nil && PyDict_GET_SIZE(kwargs) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "NotImplementedType takes no arguments")
		return NULL
	}
	return Py_NotImplemented
}

// notimplemented_bool is bool(NotImplemented), which raises.
func notimplemented_bool(ts *ThreadState, v Value) int {
	PyErr_SetString(ts, PyExc_TypeError,
		"NotImplemented should not be used in a boolean context")
	return -1
}

var (
	_PyNone_Type           TypeObject
	_PyNotImplemented_Type TypeObject
)

var none_slots = TypeSlots{
	PyNumberMethods: PyNumberMethods{
		NbBool: none_bool,
	},
}

var notImplemented_slots = TypeSlots{
	PyNumberMethods: PyNumberMethods{
		NbBool: notimplemented_bool,
	},
}

func init() {
	_PyNone_Type = TypeObject{
		TpName:        "NoneType",
		TpRepr:        none_repr,
		TpHash:        none_hash,
		TpFlags:       Py_TPFLAGS_DEFAULT,
		TpRichcompare: _Py_BaseObject_RichCompare,
		TpDoc:         "NoneType()\n--\n\nThe type of the None singleton.",
		TpNew:         none_new,
		TypeSlots:     &none_slots,
	}
	_PyNotImplemented_Type = TypeObject{
		TpName:  "NotImplementedType",
		TpRepr:  notimplemented_repr,
		TpFlags: Py_TPFLAGS_DEFAULT,
		TpDoc:   "NotImplementedType()\n--\n\nThe type of the NotImplemented singleton.",
		TpMethods: []PyMethodDef{
			{MlName: "__reduce__", MlMeth: notimplemented_reduce, MlFlags: METH_NOARGS},
		},
		TpNew:     notimplemented_new,
		TypeSlots: &notImplemented_slots,
	}
	_Py_NoneStruct.ObType = &_PyNone_Type
	_Py_NotImplementedStruct.ObType = &_PyNotImplemented_Type
	registerStaticType(&_PyNone_Type)
	registerStaticType(&_PyNotImplemented_Type)
}

// _PyObject_FunctionStr returns the name of the function x for messages:
// "module.qualname()", or "qualname()" for a builtin, or str(x) when x has
// no __qualname__.
func _PyObject_FunctionStr(ts *ThreadState, x Value) Value {
	var qualname Value
	ret := PyObject_GetOptionalAttr(ts, x, _Py_ID.__qualname__.value(), &qualname)
	if qualname.IsNULL() {
		if ret < 0 {
			return NULL
		}
		return PyObject_Str(ts, x)
	}
	var module Value
	ret = PyObject_GetOptionalAttr(ts, x, _Py_ID.__module__.value(), &module)
	if !module.IsNULL() && !Is(module, Py_None) {
		ret = PyObject_RichCompareBool(ts, module, _Py_ID.builtins.value(), Py_NE)
		if ret < 0 {
			// error
			return NULL
		}
		if ret > 0 {
			return PyUnicode_FromFormat(ts, "%S.%S()", module, qualname)
		}
	} else if ret < 0 {
		return NULL
	}
	return PyUnicode_FromFormat(ts, "%S()", qualname)
}

// _PyObject_IsAbstract returns obj.__isabstractmethod__ as a truth value
// (0 when obj has none), or -1 with an exception set.
func _PyObject_IsAbstract(ts *ThreadState, obj Value) int {
	if obj.IsNULL() {
		return 0
	}
	// orochi: a property, classmethod or staticmethod can be made to hold
	// itself, and its __isabstractmethod__ then recurses without end. C has
	// no check here and runs out of its stack.
	if _Py_EnterRecursiveCall(ts, "") != 0 {
		return -1
	}
	var isabstract Value
	res := PyObject_GetOptionalAttr(ts, obj, _Py_ID.__isabstractmethod__.value(), &isabstract)
	_Py_LeaveRecursiveCall(ts)
	if res > 0 {
		res = PyObject_IsTrue(ts, isabstract)
	}
	return res
}

// _PyObject_NextNotImplemented is the tp_iternext of a type whose
// instances are not iterators although the type sets the slot (so that
// PyIter_Check fails), raising TypeError.
func _PyObject_NextNotImplemented(ts *ThreadState, self Value) Value {
	return PyErr_Format(ts, PyExc_TypeError, "'%.200s' object is not iterable", Py_TYPE(self).TpName)
}

// Py_ReprEnter records that the repr of obj is being computed: it returns
// 1 when it already was (a recursive repr), else 0. orochi: the list is
// the thread state's reprStack, not an entry of its dict.
func Py_ReprEnter(ts *ThreadState, obj Value) int { return reprEnterItems(ts, obj, 1) }

// reprEnterItems is Py_ReprEnter for a container whose repr writes those of n items.
// The characters of its text count too, as its writer grows
// (_PyUnicodeWriter_PrepareInternal).
func reprEnterItems(ts *ThreadState, obj Value, n int) int {
	if _Py_CheckVisits(ts, n) {
		return -1
	}
	for i := len(ts.reprStack) - 1; i >= 0; i-- {
		if Is(ts.reprStack[i], obj) {
			return 1
		}
	}
	ts.reprStack = append(ts.reprStack, obj)
	return 0
}

// Py_ReprLeave ends the repr of obj that Py_ReprEnter started.
func Py_ReprLeave(ts *ThreadState, obj Value) {
	// Count backwards because we always expect obj to be list[-1]
	for i := len(ts.reprStack) - 1; i >= 0; i-- {
		if Is(ts.reprStack[i], obj) {
			// The vacated slot is cleared: the slice keeps the backing
			// array, whose slot past the new length would hold obj, so
			// that no object whose repr was taken could be freed.
			last := len(ts.reprStack) - 1
			copy(ts.reprStack[i:], ts.reprStack[i+1:])
			ts.reprStack[last] = Value{}
			ts.reprStack = ts.reprStack[:last]
			break
		}
	}
}

// PyObject_SelfIter is the tp_iter of iterators: it returns obj.
func PyObject_SelfIter(ts *ThreadState, obj Value) Value { return obj }

// _dir_locals is the helper for PyObject_Dir without arguments: returns the
// local scope.
func _dir_locals(ts *ThreadState) Value {
	var names Value
	var locals Value

	if _PyEval_GetFrame(ts) != nil {
		locals = _PyEval_GetFrameLocals(ts)
	} else {
		if g := _PyEval_GetGlobalsFromRunningMain(ts); g != nil {
			locals = g.value()
		} else if PyErr_Occurred(ts) == nil {
			locals = _PyEval_GetFrameLocals(ts)
		}
	}
	if locals.IsNULL() {
		return NULL
	}

	names = PyMapping_Keys(ts, locals)
	if names.IsNULL() {
		return NULL
	}
	if !PyList_Check(names) {
		PyErr_Format(ts, PyExc_TypeError,
			"dir(): expected keys() of locals to be a list, "+
				"not '%.200s'", Py_TYPE(names).TpName)
		return NULL
	}
	if PyList_Sort(ts, names) != 0 {
		return NULL
	}
	return names
}

// _dir_object is the helper for PyObject_Dir: object introspection.
func _dir_object(ts *ThreadState, obj Value) Value {
	dirfunc := _PyObject_LookupSpecial(ts, obj, _Py_ID.__dir__)

	if dirfunc.IsNULL() {
		if PyErr_Occurred(ts) == nil {
			PyErr_SetString(ts, PyExc_TypeError, "object does not provide __dir__")
		}
		return NULL
	}
	// use __dir__
	result := _PyObject_CallNoArgs(ts, dirfunc)
	if result.IsNULL() {
		return NULL
	}
	// return sorted(result)
	sorted := PySequence_List(ts, result)
	if sorted.IsNULL() {
		return NULL
	}
	if PyList_Sort(ts, sorted) != 0 {
		return NULL
	}
	return sorted
}

// PyObject_Dir is the implementation of dir(): if obj is NULL, returns the
// names in the current (local) scope. Otherwise, performs introspection of
// the object: returns a sorted list of attribute names (supposedly)
// accessible from the object.
func PyObject_Dir(ts *ThreadState, obj Value) Value {
	if obj.IsNULL() {
		return _dir_locals(ts)
	}
	return _dir_object(ts, obj)
}
