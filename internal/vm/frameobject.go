// Translates Objects/frameobject.c (with Objects/clinic/frameobject.c.h) of
// CPython 3.15.3: frame objects and the FrameLocalsProxy of PEP 667, which
// f_locals returns for optimized frames and which writes through to their
// fast locals; and, at the end, the functions of Python/ceval.c that return
// the locals, globals and builtins of the running frame.
//
// orochi: left out are the GC and deallocation functions
// (framelocalsproxy_dealloc, framelocalsproxy_tp_clear,
// framelocalsproxy_visit, frame_dealloc, frame_traverse: Go's collector),
// add_overwritten_fast_local (reference counting: see PyFrameObject),
// _Py_Executors_InvalidateDependency (orochi has no tier 2 executors) and
// the critical sections. The jump analysis of the f_lineno setter
// (mark_stacks) finds the values that CPython's stack would have in the
// registers of orochi's bytecode. f_lasti is the offset of a
// code unit, as CPython's (codeunits.go).

package vm

import (
	"cmp"
	"math"
	"slices"

	"github.com/i2y/orochi/internal/bytecode"
)

// PyFrameLocalsProxyObject is a FrameLocalsProxy: the mapping that
// f_locals returns for an optimized frame.
type PyFrameLocalsProxyObject struct {
	Object
	frame *PyFrameObject
}

// PyFrameLocalsProxy_Type is the type of FrameLocalsProxy objects.
var PyFrameLocalsProxy_Type TypeObject

// PyFrameLocalsProxy_Check reports whether op is a FrameLocalsProxy.
func PyFrameLocalsProxy_Check(op Value) bool { return Py_IS_TYPE(op, &PyFrameLocalsProxy_Type) }

// PyFrameLocalsProxyObject_CAST returns the FrameLocalsProxy op refers to.
func PyFrameLocalsProxyObject_CAST(op Value) *PyFrameLocalsProxyObject {
	return cast[PyFrameLocalsProxyObject](op.O)
}

// PyFrame_Type is the type of frame objects.
var PyFrame_Type TypeObject

// framelocalsproxy_getval returns the value of the local i of frame, which
// runs co, or NULL when it has none.
func framelocalsproxy_getval(frame *_PyInterpreterFrame, co *PyCodeObject, i int) Value {
	fast := _PyFrame_GetLocalsArray(frame)
	kind := _PyLocals_GetKind(co.kinds(), i)

	value := fast[i]
	var cell Value

	if value.IsNULL() {
		return NULL
	}

	if kind == CO_FAST_FREE || kind&CO_FAST_CELL != 0 {
		// The cell was set when the frame was created from
		// the function's closure.
		// GH-128396: With PEP 709, it's possible to have a fast variable in
		// an inlined comprehension that has the same name as the cell variable
		// in the frame, where the `kind` obtained from frame can not guarantee
		// that the variable is a cell.
		// If the variable is not a cell, we are okay with it and we can simply
		// return the value.
		if PyCell_Check(value) {
			cell = value
		}
	}

	if !cell.IsNULL() {
		value = PyCell_GetRef(asCell(cell))
	}

	if value.IsNULL() {
		return NULL
	}

	return value
}

// framelocalsproxy_hasval reports whether the local i of frame, which runs
// co, has a value.
func framelocalsproxy_hasval(frame *_PyInterpreterFrame, co *PyCodeObject, i int) bool {
	value := framelocalsproxy_getval(frame, co, i)
	if value.IsNULL() {
		return false
	}
	return true
}

// framelocalsproxy_getkeyindex returns the index in the fast locals of the
// local of frame named key.
func framelocalsproxy_getkeyindex(ts *ThreadState, frame *PyFrameObject, key Value, read bool, valuePtr *Value) int {
	/*
	 * Returns -2 (!) if an error occurred; exception will be set.
	 * Returns the fast locals index of the key on success:
	 *   - if read == true, returns the index if the value is not NULL
	 *   - if read == false, returns the index if the value is not hidden
	 * Otherwise returns -1.
	 *
	 * If read == true and value_ptr is not NULL, *value_ptr is set to
	 * the value of the key if it is found (with a new reference).
	 */

	co := _PyFrame_GetCode(frame.fFrame)

	// Ensure that the key is hashable.
	keyHash := PyObject_Hash(ts, key)
	if keyHash == -1 {
		return -2
	}

	found := false

	// We do 2 loops here because it's highly possible the key is interned
	// and we can do a pointer comparison.
	for i := 0; i < co.coNlocalsplus; i++ {
		name := PyTuple_GET_ITEM(co.coLocalsplusnames, i)
		if Is(name, key) {
			if read {
				value := framelocalsproxy_getval(frame.fFrame, co, i)
				if !value.IsNULL() {
					if valuePtr != nil {
						*valuePtr = value
					}
					return i
				}
			} else {
				if _PyLocals_GetKind(co.kinds(), i)&CO_FAST_HIDDEN == 0 {
					return i
				}
			}
			found = true
		}
	}
	if found {
		// This is an attempt to read an unset local variable or
		// write to a variable that is hidden from regular write operations
		return -1
	}
	// This is unlikely, but we need to make sure. This means the key
	// is not interned.
	for i := 0; i < co.coNlocalsplus; i++ {
		name := PyTuple_GET_ITEM(co.coLocalsplusnames, i)
		nameHash := PyObject_Hash(ts, name)
		if nameHash != keyHash {
			continue
		}
		same := PyObject_RichCompareBool(ts, name, key, Py_EQ)
		if same < 0 {
			return -2
		}
		if same != 0 {
			if read {
				value := framelocalsproxy_getval(frame.fFrame, co, i)
				if !value.IsNULL() {
					if valuePtr != nil {
						*valuePtr = value
					}
					return i
				}
			} else {
				if _PyLocals_GetKind(co.kinds(), i)&CO_FAST_HIDDEN == 0 {
					return i
				}
			}
		}
	}

	return -1
}

// framelocalsproxy_getitem is proxy[key].
func framelocalsproxy_getitem(ts *ThreadState, self, key Value) Value {
	frame := PyFrameLocalsProxyObject_CAST(self).frame
	var value Value

	i := framelocalsproxy_getkeyindex(ts, frame, key, true, &value)
	if i == -2 {
		return NULL
	}
	if i >= 0 {
		return value
	}

	// Okay not in the fast locals, try extra locals

	extra := frame.extraLocals()
	if !extra.IsNULL() {
		if PyDict_GetItemRef(ts, extra, key, &value) < 0 {
			return NULL
		}
		if !value.IsNULL() {
			return value
		}
	}

	return PyErr_Format(ts, PyExc_KeyError, "local variable '%R' is not defined", key)
}

// framelocalsproxy_setitem is proxy[key] = value, or del proxy[key] when
// value is NULL. A fast local of the frame is set in its register, or in
// its cell; other keys go to the frame's extra locals.
func framelocalsproxy_setitem(ts *ThreadState, self, key, value Value) int {
	/* Merge locals into fast locals */
	frame := PyFrameLocalsProxyObject_CAST(self).frame
	co := _PyFrame_GetCode(frame.fFrame)

	i := framelocalsproxy_getkeyindex(ts, frame, key, false, nil)
	if i == -2 {
		return -1
	}
	// orochi: C takes the array before it looks for the key. The __hash__ and
	// the __eq__ of the key can let the frame end, whose locals move then to
	// the frame object, and another frame uses the array.
	fast := _PyFrame_GetLocalsArray(frame.fFrame)
	if i >= 0 {
		if value.IsNULL() {
			PyErr_SetString(ts, PyExc_ValueError, "cannot remove local variables from FrameLocalsProxy")
			return -1
		}

		kind := _PyLocals_GetKind(co.kinds(), i)
		oldvalue := fast[i]
		var cell Value
		if kind == CO_FAST_FREE {
			// The cell was set when the frame was created from
			// the function's closure.
			// orochi: C asserts that the register holds a cell. It holds
			// none in a frame that frame.clear() emptied, where C stores
			// value in the register itself, and then whatever was stored
			// there, which C would write to as a cell (corrupting the
			// object); orochi checks, to stay memory safe, and stores
			// value in the register again.
			if !oldvalue.IsNULL() && PyCell_Check(oldvalue) {
				cell = oldvalue
			}
		} else if kind&CO_FAST_CELL != 0 && !oldvalue.IsNULL() {
			asObj := oldvalue
			if PyCell_Check(asObj) {
				cell = asObj
			}
		}
		if !cell.IsNULL() {
			PyCell_SET(asCell(cell), value)
		} else if !Is(value, oldvalue) {
			keepOperands(frame)
			fast[i] = value
			frame.fLocalsWritten = true
			if frame.keeps(i) {
				frame.withExtras().kept = value
			}
		}
		return 0
	}

	// Okay not in the fast locals, try extra locals

	extra := frame.extraLocals()

	if extra.IsNULL() {
		if value.IsNULL() {
			_PyErr_SetKeyError(ts, key)
			return -1
		}
		extra = PyDict_New()
		frame.withExtras().locals = extra.O
	}

	if value.IsNULL() {
		return PyDict_DelItem(ts, extra, key)
	}
	return PyDict_SetItem(ts, extra, key, value)
}

// framelocalsproxy_merge sets the items of other, a dict or a
// FrameLocalsProxy, in the proxy self. It returns -1 without an exception
// set when other is neither.
func framelocalsproxy_merge(ts *ThreadState, self, other Value) int {
	if !PyDict_Check(other) && !PyFrameLocalsProxy_Check(other) {
		return -1
	}

	keys := PyMapping_Keys(ts, other)
	if keys.IsNULL() {
		return -1
	}

	iter := PyObject_GetIter(ts, keys)
	if iter.IsNULL() {
		return -1
	}

	for {
		key := PyIter_Next(ts, iter)
		if key.IsNULL() {
			break
		}
		value := PyObject_GetItem(ts, other, key)
		if value.IsNULL() {
			return -1
		}

		if framelocalsproxy_setitem(ts, self, key, value) < 0 {
			return -1
		}
	}

	if PyErr_Occurred(ts) != nil {
		return -1
	}

	return 0
}

// framelocalsproxy_keys is proxy.keys(): a list of the names of the fast
// locals that have a value, in the order of co_localsplusnames, then the
// extra locals.
func framelocalsproxy_keys(ts *ThreadState, self Value) Value {
	frame := PyFrameLocalsProxyObject_CAST(self).frame
	co := _PyFrame_GetCode(frame.fFrame)
	names := PyList_New(0).value()

	for i := 0; i < co.coNlocalsplus; i++ {
		if framelocalsproxy_hasval(frame.fFrame, co, i) {
			name := PyTuple_GET_ITEM(co.coLocalsplusnames, i)
			if PyList_Append(ts, names, name) < 0 {
				return NULL
			}
		}
	}

	// Iterate through the extra locals
	if extra := frame.extraLocals(); !extra.IsNULL() {
		i := 0
		var key, value Value

		for PyDict_Next(extra, &i, &key, &value) {
			if PyList_Append(ts, names, key) < 0 {
				return NULL
			}
		}
	}

	return names
}

// framelocalsproxy_new is FrameLocalsProxy(frame).
func framelocalsproxy_new(ts *ThreadState, t *TypeObject, args *TupleObject, kwds *DictObject) Value {
	if len(args.ObItem) != 1 {
		return PyErr_Format(ts, PyExc_TypeError,
			"FrameLocalsProxy expected 1 argument, got %zd",
			len(args.ObItem))
	}
	item := args.ObItem[0]

	if !PyFrame_Check(item) {
		return PyErr_Format(ts, PyExc_TypeError, "expect frame, not %T", item)
	}
	frame := asFrame(item)

	if kwds != nil && PyDict_Size(ts, kwds.value()) != 0 {
		PyErr_SetString(ts, PyExc_TypeError,
			"FrameLocalsProxy takes no keyword arguments")
		return NULL
	}

	self := PyType_GenericAlloc(ts, t, 0)
	if self.IsNULL() {
		return NULL
	}

	PyFrameLocalsProxyObject_CAST(self).frame = frame

	return self
}

// framelocalsproxy_iter is iter(proxy): an iterator over its keys.
func framelocalsproxy_iter(ts *ThreadState, self Value) Value {
	keys := framelocalsproxy_keys(ts, self)
	if keys.IsNULL() {
		return NULL
	}

	return PyObject_GetIter(ts, keys)
}

// framelocalsproxy_richcompare compares a proxy with another proxy (equal
// when they are of the same frame) or with a dict (as the dict of its
// items).
func framelocalsproxy_richcompare(ts *ThreadState, lhs, rhs Value, op int) Value {
	self := PyFrameLocalsProxyObject_CAST(lhs)
	if PyFrameLocalsProxy_Check(rhs) {
		other := PyFrameLocalsProxyObject_CAST(rhs)
		result := self.frame == other.frame
		if op == Py_EQ {
			return PyBool_FromLong(result)
		} else if op == Py_NE {
			return PyBool_FromLong(!result)
		}
	} else if PyDict_Check(rhs) {
		dct := PyDict_New()

		if PyDict_Update(ts, dct, lhs) < 0 {
			return NULL
		}

		result := PyObject_RichCompare(ts, dct, rhs, op)
		return result
	}

	return Py_NotImplemented
}

// framelocalsproxy_repr is repr(proxy): the repr of the dict of its items.
func framelocalsproxy_repr(ts *ThreadState, self Value) Value {
	i := Py_ReprEnter(ts, self)
	if i != 0 {
		if i > 0 {
			return PyUnicode_FromString("{...}")
		}
		return NULL
	}

	dct := PyDict_New()

	if PyDict_Update(ts, dct, self) < 0 {
		Py_ReprLeave(ts, self)
		return NULL
	}

	repr := PyObject_Repr(ts, dct)

	Py_ReprLeave(ts, self)

	return repr
}

// framelocalsproxy_or is self | other: a dict of the items of both, where
// one of them is a proxy and the other a dict or a proxy.
func framelocalsproxy_or(ts *ThreadState, self, other Value) Value {
	if !PyDict_Check(other) && !PyFrameLocalsProxy_Check(other) {
		return Py_NotImplemented
	}

	result := PyDict_New()

	if PyDict_Update(ts, result, self) < 0 {
		return NULL
	}

	if PyDict_Update(ts, result, other) < 0 {
		return NULL
	}

	return result
}

// framelocalsproxy_inplace_or is proxy |= other: it sets the items of
// other in the proxy.
func framelocalsproxy_inplace_or(ts *ThreadState, self, other Value) Value {
	if !PyDict_Check(other) && !PyFrameLocalsProxy_Check(other) {
		return Py_NotImplemented
	}

	if framelocalsproxy_merge(ts, self, other) < 0 {
		return Py_NotImplemented
	}

	return self
}

// framelocalsproxy_values is proxy.values().
func framelocalsproxy_values(ts *ThreadState, self Value) Value {
	frame := PyFrameLocalsProxyObject_CAST(self).frame
	co := _PyFrame_GetCode(frame.fFrame)
	values := PyList_New(0).value()

	for i := 0; i < co.coNlocalsplus; i++ {
		value := framelocalsproxy_getval(frame.fFrame, co, i)
		if !value.IsNULL() {
			if PyList_Append(ts, values, value) < 0 {
				return NULL
			}
		}
	}

	// Iterate through the extra locals
	if extra := frame.extraLocals(); !extra.IsNULL() {
		j := 0
		var key, value Value
		for PyDict_Next(extra, &j, &key, &value) {
			if PyList_Append(ts, values, value) < 0 {
				return NULL
			}
		}
	}

	return values
}

// framelocalsproxy_items is proxy.items().
func framelocalsproxy_items(ts *ThreadState, self Value) Value {
	frame := PyFrameLocalsProxyObject_CAST(self).frame
	co := _PyFrame_GetCode(frame.fFrame)
	items := PyList_New(0).value()

	for i := 0; i < co.coNlocalsplus; i++ {
		name := PyTuple_GET_ITEM(co.coLocalsplusnames, i)
		value := framelocalsproxy_getval(frame.fFrame, co, i)

		if !value.IsNULL() {
			pair := PyTuple_Pack(name, value)

			if PyList_Append(ts, items, pair) < 0 {
				return NULL
			}
		}
	}

	// Iterate through the extra locals
	if extra := frame.extraLocals(); !extra.IsNULL() {
		j := 0
		var key, value Value
		for PyDict_Next(extra, &j, &key, &value) {
			pair := PyTuple_Pack(key, value)

			if PyList_Append(ts, items, pair) < 0 {
				return NULL
			}
		}
	}

	return items
}

// framelocalsproxy_length is len(proxy).
func framelocalsproxy_length(ts *ThreadState, self Value) int {
	frame := PyFrameLocalsProxyObject_CAST(self).frame
	co := _PyFrame_GetCode(frame.fFrame)
	size := 0

	if extra := frame.extraLocals(); !extra.IsNULL() {
		size += PyDict_Size(ts, extra)
	}

	for i := 0; i < co.coNlocalsplus; i++ {
		if framelocalsproxy_hasval(frame.fFrame, co, i) {
			size++
		}
	}
	return size
}

// framelocalsproxy_contains is key in proxy.
func framelocalsproxy_contains(ts *ThreadState, self, key Value) int {
	frame := PyFrameLocalsProxyObject_CAST(self).frame

	i := framelocalsproxy_getkeyindex(ts, frame, key, true, nil)
	if i == -2 {
		return -1
	}
	if i >= 0 {
		return 1
	}

	extra := frame.extraLocals()
	if !extra.IsNULL() {
		return PyDict_Contains(ts, extra, key)
	}

	return 0
}

// framelocalsproxy___contains__ is proxy.__contains__(key).
func framelocalsproxy___contains__(ts *ThreadState, self, key Value) Value {
	result := framelocalsproxy_contains(ts, self, key)
	if result < 0 {
		return NULL
	}
	return PyBool_FromLong(result != 0)
}

// framelocalsproxy_update is proxy.update(other).
func framelocalsproxy_update(ts *ThreadState, self, other Value) Value {
	if framelocalsproxy_merge(ts, self, other) < 0 {
		PyErr_SetString(ts, PyExc_TypeError, "update() argument must be dict or another FrameLocalsProxy")
		return NULL
	}

	return Py_None
}

// framelocalsproxy_get is proxy.get(key[, default]).
func framelocalsproxy_get(ts *ThreadState, self Value, args []Value) Value {
	nargs := len(args)
	if nargs < 1 || nargs > 2 {
		PyErr_SetString(ts, PyExc_TypeError, "get expected 1 or 2 arguments")
		return NULL
	}

	key := args[0]
	defaultValue := Py_None

	if nargs == 2 {
		defaultValue = args[1]
	}

	result := framelocalsproxy_getitem(ts, self, key)

	if result.IsNULL() {
		if PyErr_ExceptionMatches(ts, PyExc_KeyError) {
			PyErr_Clear(ts)
			return defaultValue
		}
		return NULL
	}

	return result
}

// framelocalsproxy_setdefault is proxy.setdefault(key[, default]).
func framelocalsproxy_setdefault(ts *ThreadState, self Value, args []Value) Value {
	nargs := len(args)
	if nargs < 1 || nargs > 2 {
		PyErr_SetString(ts, PyExc_TypeError, "setdefault expected 1 or 2 arguments")
		return NULL
	}

	key := args[0]
	defaultValue := Py_None

	if nargs == 2 {
		defaultValue = args[1]
	}

	result := framelocalsproxy_getitem(ts, self, key)

	if result.IsNULL() {
		if PyErr_ExceptionMatches(ts, PyExc_KeyError) {
			PyErr_Clear(ts)
			if framelocalsproxy_setitem(ts, self, key, defaultValue) < 0 {
				return NULL
			}
			return defaultValue
		}
		return NULL
	}

	return result
}

// framelocalsproxy_pop is proxy.pop(key[, default]): it removes an extra
// local; the fast locals cannot be removed.
func framelocalsproxy_pop(ts *ThreadState, self Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "pop", nargs, 1, 2) {
		return NULL
	}

	key := args[0]
	var defaultValue Value

	if nargs == 2 {
		defaultValue = args[1]
	}

	frame := PyFrameLocalsProxyObject_CAST(self).frame

	i := framelocalsproxy_getkeyindex(ts, frame, key, false, nil)
	if i == -2 {
		return NULL
	}

	if i >= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "cannot remove local variables from FrameLocalsProxy")
		return NULL
	}

	var result Value

	extra := frame.extraLocals()
	if extra.IsNULL() {
		if !defaultValue.IsNULL() {
			return defaultValue
		}
		_PyErr_SetKeyError(ts, key)
		return NULL
	}

	if PyDict_Pop(ts, extra, key, &result) < 0 {
		return NULL
	}

	if result.IsNULL() {
		if !defaultValue.IsNULL() {
			return defaultValue
		}
		_PyErr_SetKeyError(ts, key)
		return NULL
	}

	return result
}

// framelocalsproxy_copy is proxy.copy(): a dict of its items.
func framelocalsproxy_copy(ts *ThreadState, self Value) Value {
	result := PyDict_New()

	if PyDict_Update(ts, result, self) < 0 {
		return NULL
	}

	return result
}

// framelocalsproxy_reversed is proxy.__reversed__(): the list of its keys
// reversed.
func framelocalsproxy_reversed(ts *ThreadState, self Value) Value {
	result := framelocalsproxy_keys(ts, self)

	if result.IsNULL() {
		return NULL
	}

	if PyList_Reverse(ts, result) < 0 {
		return NULL
	}
	return result
}

// _PyFrameLocalsProxy_New returns a FrameLocalsProxy of frame.
func _PyFrameLocalsProxy_New(ts *ThreadState, frame *PyFrameObject) Value {
	args := tupleFromSlice([]Value{valueOf(frame)})

	proxy := framelocalsproxy_new(ts, &PyFrameLocalsProxy_Type, args, nil)
	return proxy
}

/*[clinic input]
@critical_section
@getter
frame.f_locals as frame_locals

Return the mapping used by the frame to look up local variables.
[clinic start generated code]*/

// frame_locals_get_impl is frame.f_locals: the locals mapping of a frame
// that is not optimized and has no hidden locals, else a
// FrameLocalsProxy.
func frame_locals_get_impl(ts *ThreadState, self *PyFrameObject) Value {
	co := _PyFrame_GetCode(self.fFrame)

	if co.coFlags&CO_OPTIMIZED == 0 && !_PyFrame_HasHiddenLocals(self.fFrame) {
		if self.fFrame.fLocals == nil {
			// We found cases when f_locals is NULL for non-optimized code.
			// We fill the f_locals with an empty dict to avoid crash until
			// we find the root cause.
			self.fFrame.setLocals(PyDict_New())
		}
		return objectValue(self.fFrame.fLocals)
	}

	return _PyFrameLocalsProxy_New(ts, self)
}

func frame_locals_get(ts *ThreadState, self Value, closure any) Value {
	return frame_locals_get_impl(ts, asFrame(self))
}

// PyFrame_GetLineNumber returns the line that frame f runs, or -1 when it
// has none.
func PyFrame_GetLineNumber(f *PyFrameObject) int {
	if f.fLineno == -1 {
		// We should calculate it once. If we can't get the line number,
		// set f->f_lineno to 0.
		f.fLineno = PyUnstable_InterpreterFrame_GetLine(f.fFrame)
		if f.fLineno < 0 {
			f.fLineno = 0
			return -1
		}
	}

	if f.fLineno > 0 {
		return f.fLineno
	}
	if f.fLineno == frameNoLine {
		return -1
	}
	return PyUnstable_InterpreterFrame_GetLine(f.fFrame)
}

// frameNoLine is the fLineno of a frame that has no line while
// monitoringExceptionHandled runs its callbacks.
const frameNoLine = -2

/*[clinic input]
@critical_section
@getter
frame.f_lineno as frame_lineno

Return the current line number in the frame.
[clinic start generated code]*/

func frame_lineno_get_impl(ts *ThreadState, self *PyFrameObject) Value {
	lineno := PyFrame_GetLineNumber(self)
	if lineno < 0 {
		return Py_None
	}
	return PyLong_FromLong(int64(lineno))
}

func frame_lineno_get(ts *ThreadState, self Value, closure any) Value {
	return frame_lineno_get_impl(ts, asFrame(self))
}

/*[clinic input]
@critical_section
@getter
frame.f_lasti as frame_lasti

Return the index of the last attempted instruction in the frame.
[clinic start generated code]*/

func frame_lasti_get_impl(ts *ThreadState, self *PyFrameObject) Value {
	lasti := PyUnstable_InterpreterFrame_GetLasti(ts, self.fFrame)
	if lasti < 0 {
		return PyLong_FromLong(-1)
	}
	return PyLong_FromLong(int64(lasti))
}

func frame_lasti_get(ts *ThreadState, self Value, closure any) Value {
	return frame_lasti_get_impl(ts, asFrame(self))
}

/*[clinic input]
@critical_section
@getter
frame.f_globals as frame_globals

Return the global variables in the frame.
[clinic start generated code]*/

func frame_globals_get_impl(ts *ThreadState, self *PyFrameObject) Value {
	globals := self.fFrame.fGlobals
	if globals == nil {
		return Py_None
	}
	return globals.value()
}

func frame_globals_get(ts *ThreadState, self Value, closure any) Value {
	return frame_globals_get_impl(ts, asFrame(self))
}

/*[clinic input]
@critical_section
@getter
frame.f_builtins as frame_builtins

Return the built-in variables in the frame.
[clinic start generated code]*/

func frame_builtins_get_impl(ts *ThreadState, self *PyFrameObject) Value {
	builtins := builtinsValue(self.fFrame.fBuiltins)
	if builtins.IsNULL() {
		return Py_None
	}
	return builtins
}

func frame_builtins_get(ts *ThreadState, self Value, closure any) Value {
	return frame_builtins_get_impl(ts, asFrame(self))
}

/*[clinic input]
@getter
frame.f_code as frame_code

Return the code object being executed in this frame.
[clinic start generated code]*/

func frame_code_get_impl(ts *ThreadState, self *PyFrameObject) Value {
	if audits(ts) && PySys_Audit(ts, "object.__getattr__", valueOf(self), "f_code") < 0 {
		return NULL
	}
	return PyFrame_GetCode(self).value()
}

func frame_code_get(ts *ThreadState, self Value, closure any) Value {
	return frame_code_get_impl(ts, asFrame(self))
}

/*[clinic input]
@critical_section
@getter
frame.f_back as frame_back
[clinic start generated code]*/

func frame_back_get_impl(ts *ThreadState, self *PyFrameObject) Value {
	res := PyFrame_GetBack(self)
	if res == nil {
		return Py_None
	}
	return valueOf(res)
}

func frame_back_get(ts *ThreadState, self Value, closure any) Value {
	return frame_back_get_impl(ts, asFrame(self))
}

/*[clinic input]
@critical_section
@getter
frame.f_trace_opcodes as frame_trace_opcodes

Return True if opcode tracing is enabled, False otherwise.
[clinic start generated code]*/

func frame_trace_opcodes_get_impl(ts *ThreadState, self *PyFrameObject) Value {
	if self.fTraceOpcodes {
		return Py_True
	}
	return Py_False
}

func frame_trace_opcodes_get(ts *ThreadState, self Value, closure any) Value {
	return frame_trace_opcodes_get_impl(ts, asFrame(self))
}

/*[clinic input]
@critical_section
@setter
frame.f_trace_opcodes as frame_trace_opcodes
[clinic start generated code]*/

// frame_trace_opcodes_set_impl sets frame.f_trace_opcodes, and turns the
// INSTRUCTION event of sys.settrace's tool on or off for the frame's code.
func frame_trace_opcodes_set_impl(ts *ThreadState, self *PyFrameObject, value Value) int {
	if !PyBool_Check(value) {
		PyErr_SetString(ts, PyExc_TypeError,
			"attribute value type must be bool")
		return -1
	}
	if Is(value, Py_True) {
		self.fTraceOpcodes = true
		if !self.fTrace.isNULL() {
			return _PyEval_SetOpcodeTrace(ts, self, true)
		}
	} else {
		self.fTraceOpcodes = false
		return _PyEval_SetOpcodeTrace(ts, self, false)
	}
	return 0
}

func frame_trace_opcodes_set(ts *ThreadState, self, value Value, closure any) int {
	if value.IsNULL() {
		PyErr_SetString(ts, PyExc_AttributeError,
			"attribute 'f_trace_opcodes' of 'frame' objects cannot be deleted")
		return -1
	}
	return frame_trace_opcodes_set_impl(ts, asFrame(self), value)
}

// marklines returns, for each of the len instructions of code, the line
// that starts there, or -1. orochi: the END_FOR that CPython has at the end of
// a for loop is a part of FOR_ITER; the second result has, for the
// instruction after the END_FOR of a loop that starts a line, the FOR_ITER.
func marklines(code *PyCodeObject, instrs []bytecode.Instr, length int) ([]int, map[int][]int) {
	lastLine := -1

	linestarts := make([]int, length)
	for i := 0; i < length; i++ {
		linestarts[i] = -1
	}
	loops := make(map[int][]int)
	for i, in := range instrs {
		if in.Op != bytecode.OpForIter {
			continue
		}
		at := int(in.C)
		if at <= i {
			// The exit of a loop that ends the body of another one is the jump
			// back to it.
			for j := i + 1; j < len(instrs); j++ {
				if instrs[j].Op == bytecode.OpJumpBackward && int(instrs[j].A) == i {
					at = j + 1
				}
			}
		}
		loops[at] = append(loops[at], i)
	}

	// orochi: C walks the address ranges of the line table
	// (_PyLineTable_NextAddressRange); orochi's are the instructions of
	// co_positions().
	//
	// They start where a frame does: a jump cannot go to the instructions
	// before it (the GET_ITER of a generator expression and
	// RETURN_GENERATOR), which would iterate over the iterable again. C's
	// jump prefers the FOR_ITER on the line of a GET_ITER, as its value
	// stack is deeper, and runs RETURN_GENERATOR again, which its frame does
	// not survive, when the line starts nowhere else.
	positions := code.positions()
	endFors := make(map[int][]int)
	for i := int(code.coFirsttraceable); i < length; i++ {
		// Of two loops that end at the same place, the inner one ends first.
		for _, head := range slices.Backward(loops[i]) {
			if line := int(positions[head].Line); line != lastLine && line != -1 {
				endFors[i] = append(endFors[i], head)
				lastLine = line
			}
		}
		if line := int(positions[i].Line); line != lastLine && line != -1 {
			linestarts[i] = line
			lastLine = line
		}
	}
	return linestarts, endFors
}

// first_line_not_before returns the first line of lines at or after line,
// or -1.
func first_line_not_before(lines []int, length int, line int) int {
	result := math.MaxInt32
	for i := 0; i < length; i++ {
		if lines[i] < result && lines[i] >= line {
			result = lines[i]
		}
	}
	if result == math.MaxInt32 {
		return -1
	}
	return result
}

// jumpLiveInRegisters returns the temporary registers that the paths from
// each instruction read before they write, with the edges to handlers.
func jumpLiveInRegisters(code *PyCodeObject, handlers []bytecode.Handler) [][]uint64 {
	if code.livenessTooLarge() {
		return everyRegisterLive(code)
	}
	return bytecode.LiveInRegisters(&bytecode.Code{
		Instrs:          monitoringBaseInstructions(code),
		NRegs:           code.coFramesize - code.coNlocalsplus,
		Handlers:        handlers,
		LocalsPlusKinds: code.kinds(),
	}, code.coNlocalsplus)
}

func jumpBitSet(bits []uint64, r int) bool {
	word := uint(r) / 64
	return int(word) < len(bits) && bits[word]&(uint64(1)<<(uint(r)%64)) != 0
}

/* Model the evaluation stack, to determine which jumps
 * are safe and how many values needs to be popped.
 * The stack is modelled by a 64 integer, treating any
 * stack that can't fit into 64 bits as "overflowed".
 */

type jumpKind int64

const (
	jumpIterator jumpKind = 1
	jumpExcept   jumpKind = 2
	jumpObject   jumpKind = 3
	jumpNull     jumpKind = 4
	jumpLasti    jumpKind = 5
)

func compatible_kind(from, to jumpKind) bool {
	if to == 0 {
		return false
	}
	if to == jumpObject {
		return from != jumpNull
	}
	if to == jumpNull {
		return true
	}
	return from == to
}

const (
	jumpBitsPerBlock = 3

	jumpUninitialized = -2
	jumpOverflowed    = -1

	jumpMaxStackEntries = 63 / jumpBitsPerBlock
	jumpWillOverflow    = 1 << ((jumpMaxStackEntries - 1) * jumpBitsPerBlock)

	jumpEmptyStack = 0
)

func push_value(stack int64, kind jumpKind) int64 {
	if uint64(stack) >= jumpWillOverflow {
		return jumpOverflowed
	}
	return stack<<jumpBitsPerBlock | int64(kind)
}

func pop_value(stack int64) int64 {
	return stack >> jumpBitsPerBlock
}

func top_of_stack(stack int64) jumpKind {
	return jumpKind(stack & (1<<jumpBitsPerBlock - 1))
}

// jumpSlot is an entry of the evaluation stack that CPython's frame has at an
// instruction, with the register of orochi's frame that holds its value.
type jumpSlot struct {
	kind jumpKind
	// reg is the register, jumpNoReg for an entry that orochi does not have (the
	// second one of an iterator) or jumpLostReg for a value that nothing reads
	// any more, whose register may have got another one.
	reg int32
	// def is the instruction that wrote a temporary value, or -1 for an entry of
	// a block statement.
	def int32
	// push is the instruction where the block statement begins.
	push int32
	// async is set for the iterator of an async for loop.
	async bool
	// nullable is set for the second entry of a with statement, the self of
	// __exit__, or NULL.
	nullable bool
}

const (
	jumpNoReg   = -1
	jumpLostReg = -2
)

// jumpStacks is what mark_stacks finds: the entries that the block statements
// around each instruction have on the stack, and which instructions are
// reachable.
type jumpStacks struct {
	code   *PyCodeObject
	instrs []bytecode.Instr
	view   *bytecode.Code
	blocks [][]jumpSlot
	marked []bool
	liveIn [][]uint64
	// preds has the instructions before each one (temporary).
	preds [][]int32
	// seen has the number of the last search that came to an instruction.
	seen     []int32
	searches int32
	// subjects has the subject of a match statement for the instructions where
	// CPython has the POP_TOP of it, at the start of the body of a case.
	subjects map[int]jumpSlot
}

// mark_stacks finds the stack of each instruction. orochi: CPython follows the
// effect of every instruction on the stack. Here only the entries that last
// for a block statement come from the instructions that begin and end it: the
// iterator of a loop, the __exit__ of a with, the exception that the end of a
// handler restores. The others are the temporary registers with a value that
// is read later (at).
func mark_stacks(code *PyCodeObject, instrs []bytecode.Instr) *jumpStacks {
	n := len(instrs)
	s := &jumpStacks{
		code:   code,
		instrs: instrs,
		view:   &bytecode.Code{Instrs: instrs, NRegs: code.stacksize()},
		blocks: make([][]jumpSlot, n),
		marked: make([]bool, n),
	}
	// The edges to the handlers are left out: PUSH_EXC_INFO and the like are in
	// the range of another handler, although they cannot raise, so what they
	// write for it would look like a value from before. Only the end of an async
	// for loop is a part of the normal flow.
	var ends []bytecode.Handler
	for _, h := range code.coExceptiontable {
		if h.Target >= 0 && int(h.Target) < n && instrs[h.Target].Op == bytecode.OpEndAsyncFor {
			ends = append(ends, h)
		}
	}
	s.liveIn = jumpLiveInRegisters(code, ends)
	if n == 0 {
		return s
	}
	handlerOf := make([]int, n)
	for i := range handlerOf {
		handlerOf[i] = -1
	}
	for i, h := range code.coExceptiontable {
		for pc := int(h.Start); pc < int(h.End) && pc < n; pc++ {
			handlerOf[pc] = i
		}
	}
	// levels has, for the target of each handler, the entries that all the
	// instructions which it protects have: those below its try statement.
	levels := make(map[int][]jumpSlot)
	s.marked[0] = true
	todo := []int{0}
	mark := func(pc int, stack []jumpSlot) {
		if !s.marked[pc] {
			s.marked[pc] = true
			s.blocks[pc] = stack
			todo = append(todo, pc)
		} else if joined, changed := jumpJoin(s.blocks[pc], stack); changed {
			s.blocks[pc] = joined
			todo = append(todo, pc)
		}
	}
	for len(todo) != 0 {
		pc := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		stack := s.blocks[pc]
		if i := handlerOf[pc]; i >= 0 {
			h := code.coExceptiontable[i]
			target := int(h.Target)
			level, ok := levels[target]
			changed := !ok
			if ok {
				level, changed = jumpJoin(level, stack)
			} else {
				level = stack
			}
			if changed && target >= 0 && target < n {
				levels[target] = level
				next := jumpKill(level, h.Reg)
				if h.Lasti {
					next = append(jumpKill(next, h.Reg+1), jumpSlot{kind: jumpLasti, reg: h.Reg + 1, def: -1, push: h.Target})
				}
				if in := instrs[target]; in.Op == bytecode.OpPushExcInfo {
					// PUSH_EXC_INFO puts the previous exception below the new
					// one: the entry belongs to what the handler of the
					// instruction itself finds.
					next = append(jumpKill(next, in.A), jumpSlot{kind: jumpExcept, reg: in.A, def: -1, push: h.Target})
				}
				s.marked[target] = true
				s.blocks[target] = next
				todo = append(todo, target)
			}
		}
		in := instrs[pc]
		next := stack
		if in.Op != bytecode.OpPushExcInfo {
			_, writes := bytecode.RegEffects(s.view, in)
			for _, r := range writes {
				next = jumpKill(next, r)
			}
		}
		exit := next // the stack where a FOR_ITER ends its loop
		switch in.Op {
		case bytecode.OpGetAIter:
			next = append(next[:len(next):len(next)], jumpSlot{kind: jumpIterator, reg: in.A, def: -1, push: int32(pc), async: true})
		case bytecode.OpForIter:
			if i := jumpFind(next, jumpIterator, in.B); i >= 0 {
				exit = next[:i]
			}
			next = jumpPushIterator(exit, in.B, pc)
		case bytecode.OpEndAsyncFor:
			for i := len(next) - 1; i >= 0; i-- {
				if next[i].async {
					next = next[:i]
					break
				}
			}
		case bytecode.OpLoadSpecial:
			if in.C == SPECIAL___EXIT__ || in.C == SPECIAL___AEXIT__ {
				next = append(next[:len(next):len(next)], jumpSlot{kind: jumpObject, reg: in.A, def: -1, push: int32(pc)},
					jumpSlot{kind: jumpObject, reg: in.A + 1, def: -1, push: int32(pc), nullable: true})
			}
		case bytecode.OpCall:
			// The call of __exit__ at the end of a with.
			if i := jumpFind(stack, jumpObject, in.B); i >= 0 {
				next = next[:i]
			}
		case bytecode.OpLoadNull:
			// POP_ITER, where a break or return has it in the code.
			if i := jumpFind(stack, jumpIterator, in.A); i >= 0 {
				next = next[:i]
			}
		case bytecode.OpPopExcept:
			for i := len(next) - 1; i >= 0; i-- {
				if next[i].kind == jumpExcept {
					next = next[:i]
					break
				}
			}
			if i := len(next) - 3; i >= 0 && next[i+1].nullable && next[i+2].kind == jumpLasti {
				// The end of a with whose __exit__ has swallowed the exception.
				next = next[:i]
			}
		}
		jumpSuccessors(instrs, pc, func(x int32) {
			if in.Op == bytecode.OpForIter && x == in.C {
				mark(int(x), exit)
			} else {
				mark(int(x), next)
			}
		})
	}
	s.findSubjects()
	return s
}

// jumpJoin returns the entries that two stacks of the same instruction have in
// common, and whether they are not all of a. A loop that break leaves has its
// iterator on the stack of one of them only.
func jumpJoin(a, b []jumpSlot) ([]jumpSlot, bool) {
	n := 0
	lost := false
	for n < len(a) && n < len(b) && a[n].kind == b[n].kind && a[n].async == b[n].async {
		if a[n].reg != b[n].reg {
			if a[n].reg != jumpLostReg && b[n].reg != jumpLostReg {
				break
			}
			lost = lost || a[n].reg != jumpLostReg
		}
		n++
	}
	if !lost {
		return a[:n:n], n < len(a)
	}
	joined := slices.Clone(a[:n])
	for i := range joined {
		if b[i].reg == jumpLostReg {
			joined[i].reg = jumpLostReg
		}
	}
	return joined, true
}

// jumpKill returns stack with the entry in register r, which gets another
// value, lost.
func jumpKill(stack []jumpSlot, r int32) []jumpSlot {
	for i := range stack {
		if stack[i].reg == r {
			stack = slices.Clone(stack)
			stack[i].reg = jumpLostReg
			break
		}
	}
	return stack[:len(stack):len(stack)]
}

func jumpFind(stack []jumpSlot, kind jumpKind, r int32) int {
	return slices.IndexFunc(stack, func(s jumpSlot) bool { return s.kind == kind && s.reg == r })
}

// jumpPushIterator pushes what GET_ITER does: the iterator and the entry for
// the index of a list or tuple, which orochi has in the iterator.
func jumpPushIterator(stack []jumpSlot, r int32, pc int) []jumpSlot {
	return append(stack[:len(stack):len(stack)], jumpSlot{kind: jumpIterator, reg: r, def: -1, push: int32(pc)},
		jumpSlot{kind: jumpIterator, reg: jumpNoReg, def: -1, push: int32(pc)})
}

// at returns the entries of the stack at the instruction at pc: those of the
// block statements and the temporary values that are read later.
func (s *jumpStacks) at(pc int) []jumpSlot {
	stack := s.blocks[pc]
	switch in := s.instrs[pc]; in.Op {
	case bytecode.OpForIter:
		if jumpFind(stack, jumpIterator, in.B) < 0 {
			stack = jumpPushIterator(stack, in.B, pc)
		}
	case bytecode.OpPushExcInfo:
		stack = stack[:max(len(stack)-1, 0)]
	}
	var temps []jumpSlot
	for r := s.code.coNlocalsplus; r < s.code.coFramesize; r++ {
		if s.live(pc, r, stack) {
			temps = append(temps, s.temporary(pc, int32(r)))
		}
	}
	if t, ok := s.subjects[pc]; ok {
		temps = append(temps, t)
	}
	// The values were pushed in the order of the code. The register compactor
	// does not keep it. A comprehension puts what it iterates over above the
	// variables that it saves and its result.
	slices.SortStableFunc(temps, func(a, b jumpSlot) int { return cmp.Compare(a.def, b.def) })
	if i := slices.IndexFunc(temps, func(t jumpSlot) bool {
		op, _, ok := s.firstUse(pc, t.reg, false)
		return ok && op == bytecode.OpGetIter
	}); i >= 0 {
		t := temps[i]
		temps = append(slices.Delete(temps, i, i+1), t)
	}
	stack = slices.Clone(stack)
	n := 0 // where the next one belongs at the earliest
	for _, t := range temps {
		// A comprehension begins above the values of the expression around it,
		// but the exception of a handler is above the previous one.
		for n < len(stack) && (t.reg < 0 || stack[n].def >= 0 || stack[n].push == t.def || !jumpBitSet(s.liveIn[stack[n].push], int(t.reg)) ||
			s.temporary(int(stack[n].push), t.reg).def != t.def) {
			n++
		}
		slots := s.withSend(pc, t)
		stack = slices.Insert(stack, n, slots...)
		n += len(slots)
	}
	return stack
}

// withSend returns the entries for the temporary value t: with those that
// CPython has beside it, and orochi has not, while an await or a yield from
// runs. SEND has an entry between what it sends to and the value: NULL for
// an await, the second one of an iterator for a yield from. CLEANUP_THROW has
// all three below the exception.
func (s *jumpStacks) withSend(pc int, t jumpSlot) []jumpSlot {
	if in := s.instrs[pc]; in.Op == bytecode.OpCleanupThrow && t.reg == in.B {
		for _, h := range s.code.coExceptiontable {
			// The SEND is before the YIELD_VALUE that the handler is for.
			if send := int(h.Start) - 1; int(h.Target) == pc && send >= 0 && s.instrs[send].Op == bytecode.OpSend {
				below := s.withSend(send, s.temporary(send, s.instrs[send].B))
				for i := range below {
					below[i].reg = jumpNoReg
				}
				return append(below, jumpSlot{kind: jumpObject, reg: jumpNoReg, def: -1}, t)
			}
		}
	}
	if t.kind == jumpObject && t.def >= 0 && t.reg >= 0 {
		switch s.instrs[t.def].Op {
		case bytecode.OpGetAwaitable, bytecode.OpGetANext:
			return []jumpSlot{t, {kind: jumpNull, reg: jumpNoReg, def: -1}}
		case bytecode.OpGetYieldFromIter:
			t.kind = jumpIterator
			return []jumpSlot{t, {kind: jumpIterator, reg: jumpNoReg, def: -1}}
		}
	}
	return []jumpSlot{t}
}

// live reports whether register r has a value that is read after pc and that is
// not one of the stack's.
func (s *jumpStacks) live(pc, r int, stack []jumpSlot) bool {
	return jumpBitSet(s.liveIn[pc], r) && !slices.ContainsFunc(stack, func(e jumpSlot) bool { return e.reg == int32(r) })
}

// findSubjects finds the bodies of the cases of match statements. The subject
// is read again where the pattern does not match and not where it does. (The
// two paths of a condition in an expression meet before the next line.)
func (s *jumpStacks) findSubjects() {
	s.subjects = make(map[int]jumpSlot)
	positions := s.code.positions()
	for j, in := range s.instrs {
		switch in.Op {
		case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
		default:
			continue
		}
		if j+1 >= len(s.instrs) || in.B < 0 || int(in.B) >= len(s.instrs) {
			continue
		}
		for r := s.code.coNlocalsplus; r < s.code.coFramesize; r++ {
			if s.instrs[in.B].Op == bytecode.OpNop && positions[in.B].Line == positions[j].Line && int32(r) != in.A &&
				s.live(j+1, r, s.blocks[j+1]) && !jumpBitSet(s.liveIn[in.B], r) {
				// The POP_TOP after the last case, on the line of its pattern.
				if subject := s.temporary(j+1, int32(r)); subject.kind == jumpObject {
					s.subjects[int(in.B)] = subject
				}
			}
			if int32(r) == in.A || !s.live(int(in.B), r, s.blocks[in.B]) {
				continue
			}
			subject := s.temporary(int(in.B), int32(r))
			if subject.kind != jumpObject {
				continue
			}
			for pc := j + 1; pc < len(s.instrs) && pc != int(in.B); pc++ {
				if line := positions[pc].Line; line != positions[j].Line && line != -1 {
					if !jumpBitSet(s.liveIn[pc], r) {
						s.subjects[pc] = subject
					}
					break
				}
				if _, writes := bytecode.RegEffects(s.view, s.instrs[pc]); slices.Contains(writes, int32(r)) {
					subject.reg = jumpLostReg
				}
				falls := false
				jumpSuccessors(s.instrs, pc, func(x int32) { falls = falls || int(x) == pc+1 })
				if !falls {
					break
				}
			}
		}
	}
}

// temporary returns the entry for the value in register r before the
// instruction at pc, with the instruction that has written it, or the handler
// that begins with it. Where several paths meet, all of them have written the
// same kind.
func (s *jumpStacks) temporary(pc int, r int32) jumpSlot {
	return s.temporaryAfter(pc, r, 0)
}

// temporaryAfter is temporary for a value that moves instructions have copied
// from one temporary register to another. Two registers that a loop swaps have
// no first copy.
func (s *jumpStacks) temporaryAfter(pc int, r int32, moves int) jumpSlot {
	if s.preds == nil {
		s.preds = make([][]int32, len(s.instrs))
		for i := range s.instrs {
			jumpSuccessors(s.instrs, i, func(x int32) { s.preds[x] = append(s.preds[x], int32(i)) })
		}
	}
	locals := int32(s.code.coNlocalsplus)
	visit := s.search()
	visit(int32(pc))
	queue := []int{pc}
	for len(queue) != 0 {
		at := queue[0]
		queue = queue[1:]
		for _, h := range s.code.coExceptiontable {
			if int(h.Target) != at {
				continue
			}
			if h.Reg == r {
				return jumpSlot{kind: jumpExcept, reg: r, def: int32(at)}
			}
			if h.Lasti && h.Reg+1 == r {
				return jumpSlot{kind: jumpLasti, reg: r, def: int32(at)}
			}
			if visit(h.Start) {
				queue = append(queue, int(h.Start))
			}
		}
		for _, x := range s.preds[at] {
			in := s.instrs[x]
			_, writes := bytecode.RegEffects(s.view, in)
			if slices.Contains(writes, r) {
				kind := jumpObject
				switch {
				case in.Op == bytecode.OpMove && in.B >= locals:
					if moves < 100 {
						kind = s.temporaryAfter(int(x), in.B, moves+1).kind
					}
				case in.Op == bytecode.OpLoadNull,
					r == in.A+1 && (in.Op == bytecode.OpLoadMethod || in.Op == bytecode.OpLoadSuperAttr):
					kind = jumpNull
				case r == in.A+1 && in.Op == bytecode.OpCheckEgMatch:
					// The rest takes the place of the exception.
					kind = jumpExcept
				}
				return jumpSlot{kind: kind, reg: r, def: x}
			}
			if visit(x) {
				queue = append(queue, int(x))
			}
		}
	}
	return jumpSlot{kind: jumpObject, reg: r, def: -1}
}

// search starts a search of the instructions. The result marks an instruction
// and reports whether the search comes to it for the first time.
func (s *jumpStacks) search() func(pc int32) bool {
	if s.seen == nil {
		s.seen = make([]int32, len(s.instrs))
	}
	s.searches++
	number := s.searches
	return func(pc int32) bool {
		if s.seen[pc] == number {
			return false
		}
		s.seen[pc] = number
		return true
	}
}

// jumpSuccessors calls add with the instructions that can run after the one at
// pc when it raises no exception.
func jumpSuccessors(instrs []bytecode.Instr, pc int, add func(int32)) {
	target, falls := int32(-1), true
	switch in := instrs[pc]; in.Op {
	case bytecode.OpJump, bytecode.OpJumpBackward:
		target, falls = in.A, false
	case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
		target = in.B
	case bytecode.OpForIter, bytecode.OpSend:
		target = in.C
	case bytecode.OpReturn, bytecode.OpRaise, bytecode.OpReraise:
		falls = false
	}
	if target >= 0 && int(target) < len(instrs) {
		add(target)
	}
	if falls && pc+1 < len(instrs) {
		add(int32(pc + 1))
	}
}

// jumpModel returns the integer that models a stack in CPython. orochi: the
// stack_swap of CPython 3.15.3 returns a Kind, so a SWAP cuts a stack of more
// than ten entries to 32 bits, and what CPython finds for the instructions
// after it (the body of a comprehension in the arguments of nested calls in a
// loop) is not their stack: it refuses some jumps, and allows others that
// lose values. orochi goes by the whole stack.
func jumpModel(slots []jumpSlot) int64 {
	stack := int64(jumpEmptyStack)
	for _, s := range slots {
		if stack = push_value(stack, s.kind); stack == jumpOverflowed {
			break
		}
	}
	return stack
}

func compatible_stack(from_stack, to_stack int64) bool {
	if from_stack < 0 || to_stack < 0 {
		return false
	}
	for from_stack > to_stack {
		from_stack = pop_value(from_stack)
	}
	for from_stack != 0 {
		from_top := top_of_stack(from_stack)
		to_top := top_of_stack(to_stack)
		if !compatible_kind(from_top, to_top) {
			return false
		}
		from_stack = pop_value(from_stack)
		to_stack = pop_value(to_stack)
	}
	return to_stack == 0
}

func explain_incompatible_stack(to_stack int64) string {
	if to_stack == jumpOverflowed {
		return "stack is too deep to analyze"
	}
	if to_stack == jumpUninitialized {
		return "can't jump into an exception handler, or code may be unreachable"
	}
	switch top_of_stack(to_stack) {
	case jumpExcept:
		return "can't jump into an 'except' block as there's no exception"
	case jumpLasti:
		return "can't jump into a re-raising block as there's no location"
	case jumpIterator:
		return "can't jump into the body of a for loop"
	}
	return "incompatible stacks"
}

// jumpMove is a value that a jump puts in a register.
type jumpMove struct {
	reg int32
	val Value
}

// moves returns the values that a jump from an instruction with the stack from
// to the one at pc with the stack to takes along: the entries that remain on
// CPython's stack, which can be in other registers there. It reports false
// when orochi does not have one of them any more, or has it for an operation
// that takes a value of another type (CPython would crash).
func (s *jumpStacks) moves(frame *_PyInterpreterFrame, from, to []jumpSlot, pc int) ([]jumpMove, bool) {
	var moves []jumpMove
	for i, t := range to {
		if t.reg < 0 {
			continue
		}
		f := from[i]
		v := NULL
		if f.reg >= 0 {
			v = anextAwaitable(&frame.localsplus[f.reg])
		}
		switch {
		case f.reg == t.reg && f.def == t.def:
			// The same value.
			if v.IsNULL() && t.kind != jumpNull && !t.nullable {
				return nil, false
			}
			continue
		case v.IsNULL():
			if t.kind != jumpNull && !t.nullable {
				return nil, false
			}
		case f.async != t.async:
			return nil, false
		case !s.fits(v, pc, t.reg):
			return nil, false
		}
		moves = append(moves, jumpMove{t.reg, v})
	}
	return moves, true
}

// fits reports whether the operation that reads register r first, on the paths
// from pc, can take v. Most Python values are type-checked by their consumer,
// but these operations rely on the code around them, as CPython's do.
func (s *jumpStacks) fits(v Value, pc int, r int32) bool {
	op, pos, ok := s.firstUse(pc, r, false)
	if !ok {
		if op, pos, ok = s.firstUse(pc, r, true); !ok {
			return true
		}
	}
	isExceptionOrNone := PyExceptionInstance_Check(v) || Is(v, Py_None)
	switch op {
	case bytecode.OpPushExcInfo, bytecode.OpPopExcept, bytecode.OpCleanupThrow:
		return pos == 0 && isExceptionOrNone
	case bytecode.OpCheckExcMatch:
		return pos != 0 || PyExceptionInstance_Check(v)
	case bytecode.OpCheckEgMatch:
		return pos != 0 || isExceptionOrNone
	case bytecode.OpWithExceptStart:
		return pos != 2 || isExceptionOrNone
	case bytecode.OpEndAsyncFor:
		return pos != 0 || isExceptionOrNone
	case bytecode.OpReraise:
		return pos == 0 && isExceptionOrNone || pos == 1 && PyLong_Check(v)
	case bytecode.OpListAppend, bytecode.OpListExtend:
		return pos != 0 || PyList_Check(v)
	case bytecode.OpSetAdd, bytecode.OpSetUpdate:
		return pos != 0 || PySet_Check(v)
	case bytecode.OpMapAdd, bytecode.OpDictUpdate, bytecode.OpDictMerge:
		return pos != 0 || PyDict_Check(v)
	case bytecode.OpCallEx:
		return pos < 2 || pos == 2 && PyTuple_Check(v) || pos == 3 && PyDict_Check(v)
	case bytecode.OpMatchKeys:
		return pos != 1 || PyTuple_Check(v)
	case bytecode.OpCallKw, bytecode.OpMakeFunction, bytecode.OpBuildTemplate, bytecode.OpIntrinsic2, bytecode.OpImportName:
		return false
	}
	return true
}

// firstUse returns the operation and read position of the use of register r
// that is the fewest instructions after pc, with or without the edges to the
// exception handlers. The register compactor gives a register to several
// values, so the paths end where it is written.
func (s *jumpStacks) firstUse(pc int, r int32, handlers bool) (bytecode.Op, int, bool) {
	visit := s.search()
	visit(int32(pc))
	queue := []int{pc}
	add := func(x int32) {
		if x >= 0 && int(x) < len(s.instrs) && visit(x) {
			queue = append(queue, int(x))
		}
	}
	for len(queue) != 0 {
		at := queue[0]
		queue = queue[1:]
		in := s.instrs[at]
		reads, writes := bytecode.RegEffects(s.view, in)
		if pos := slices.Index(reads, r); pos >= 0 {
			return in.Op, pos, true
		}
		if handlers {
			for _, h := range s.code.coExceptiontable {
				if int(h.Start) <= at && at < int(h.End) && h.Reg != r && !(h.Lasti && h.Reg+1 == r) {
					add(h.Target)
				}
			}
		}
		if slices.Contains(writes, r) {
			continue
		}
		jumpSuccessors(s.instrs, at, add)
	}
	return 0, 0, false
}

// frame_is_suspended reports whether frame is the frame of a suspended
// generator or coroutine.
func frame_is_suspended(frame *PyFrameObject) bool {
	if frame.fFrame.owner == FRAME_OWNED_BY_GENERATOR {
		gen := _PyGen_GetGeneratorFromFrame(frame.fFrame)
		return gen == nil || FRAME_STATE_SUSPENDED(gen.giFrameState)
	}
	return false
}

/* Setter for f_lineno - you can set f_lineno from within a trace function in
 * order to jump to a given line of code, subject to some restrictions.  Most
 * lines are OK to jump to because they don't make any assumptions about the
 * state of the stack (obvious because you could remove the line and the code
 * would still work without any stack errors), but there are some constructs
 * that limit jumping:
 *
 *  o Any exception handlers.
 *  o 'for' and 'async for' loops can't be jumped into because the
 *    iterator needs to be on the stack.
 *  o Jumps cannot be made from within a trace function invoked with a
 *    'return' or 'exception' event since the eval loop has been exited at
 *    that time.
 */
/*[clinic input]
@critical_section
@setter
frame.f_lineno as frame_lineno
[clinic start generated code]*/

func frame_lineno_set_impl(ts *ThreadState, self *PyFrameObject, value Value) int {
	if ts.heldFrame != nil {
		settleHeldTraceback(ts)
	}
	code := _PyFrame_GetCode(self.fFrame)
	/* f_lineno must be an integer. */
	if !PyLong_CheckExact(value) {
		PyErr_SetString(ts, PyExc_ValueError,
			"lineno must be an integer")
		return -1
	}

	isSuspended := frame_is_suspended(self)
	/*
	 * This code preserves the historical restrictions on
	 * setting the line number of a frame.
	 * Jumps are forbidden on a 'return' trace event (except after a yield).
	 * Jumps from 'call' trace events are also forbidden.
	 * In addition, jumps are forbidden when not tracing,
	 * as this is a debugging feature.
	 */
	whatEvent, reported := reportedEvent(ts, self.fFrame)
	if !reported && ts.whatEvent < 0 {
		PyErr_Format(ts, PyExc_ValueError,
			"f_lineno can only be set in a trace function")
		return -1
	}
	if !reported {
		PyErr_Format(ts, PyExc_ValueError,
			"f_lineno can only be set in the frame of the trace event")
		return -1
	}
	switch whatEvent {
	case PY_MONITORING_EVENT_PY_RESUME,
		PY_MONITORING_EVENT_JUMP,
		PY_MONITORING_EVENT_BRANCH,
		PY_MONITORING_EVENT_BRANCH_LEFT,
		PY_MONITORING_EVENT_BRANCH_RIGHT,
		PY_MONITORING_EVENT_LINE,
		PY_MONITORING_EVENT_PY_YIELD:
		/* Setting f_lineno is allowed for the above events */
	case PY_MONITORING_EVENT_PY_START:
		PyErr_Format(ts, PyExc_ValueError,
			"can't jump from the 'call' trace event of a new frame")
		return -1
	case PY_MONITORING_EVENT_CALL,
		PY_MONITORING_EVENT_C_RETURN:
		PyErr_SetString(ts, PyExc_ValueError,
			"can't jump during a call")
		return -1
	case PY_MONITORING_EVENT_PY_RETURN,
		PY_MONITORING_EVENT_PY_UNWIND,
		PY_MONITORING_EVENT_PY_THROW,
		PY_MONITORING_EVENT_RAISE,
		PY_MONITORING_EVENT_C_RAISE,
		PY_MONITORING_EVENT_INSTRUCTION,
		PY_MONITORING_EVENT_EXCEPTION_HANDLED:
		PyErr_Format(ts, PyExc_ValueError,
			"can only jump from a 'line' trace event")
		return -1
	default:
		PyErr_SetString(ts, PyExc_SystemError,
			"unexpected event type")
		return -1
	}

	var newLineno int

	/* Fail if the line falls outside the code block and
	   select first line with actual code. */
	lNewLineno, overflow := PyLong_AsLongAndOverflow(value)
	if overflow != 0 || lNewLineno > math.MaxInt32 || lNewLineno < math.MinInt32 {
		PyErr_SetString(ts, PyExc_ValueError,
			"lineno out of range")
		return -1
	}
	newLineno = int(lNewLineno)

	if newLineno < int(code.coFirstlineno) {
		PyErr_Format(ts, PyExc_ValueError,
			"line %d comes before the current code block",
			newLineno)
		return -1
	}

	/* PyCode_NewWithPosOnlyArgs limits co_code to be under INT_MAX so this
	 * should never overflow. */
	length := len(code.code)
	instrs := slices.Clone(monitoringBaseInstructions(code))
	for i := range instrs {
		instrs[i].Op = instrs[i].Op.Base()
	}
	lines, endFors := marklines(code, instrs, length)

	newLineno = first_line_not_before(lines, length, newLineno)
	if newLineno < 0 {
		PyErr_Format(ts, PyExc_ValueError,
			"line %d comes after the current code block",
			int(lNewLineno))
		return -1
	}

	if code.livenessTooLarge() {
		// orochi: mark_stacks needs to know which registers are live.
		PyErr_SetString(ts, PyExc_ValueError, "stack to deep to analyze")
		return -1
	}
	stacks := mark_stacks(code, instrs)
	proof := newJumpProof(ts, code)
	for i := 0; i < length; i++ {
		for _, head := range endFors[i] {
			if int(code.positions()[head].Line) == newLineno {
				proof.addTarget(int(instrs[head].C))
			}
		}
		if lines[i] == newLineno {
			proof.addTarget(i)
		}
	}

	bestStack := int64(jumpOverflowed)
	bestAddr, bestDepth := -1, 0
	var bestMoves []jumpMove
	startStack := int64(jumpUninitialized)
	var startSlots []jumpSlot
	lasti := self.fFrame.instrPtr
	if lasti >= 0 && lasti < len(stacks.marked) && stacks.marked[lasti] {
		startSlots = stacks.at(lasti)
		startStack = jumpModel(startSlots)
	}
	err := -1
	msg := "cannot find bytecode for specified line"
	consider := func(target []jumpSlot, marked bool, addr int) {
		targetStack := int64(jumpUninitialized)
		if marked {
			targetStack = jumpModel(target)
		}
		unproven := false
		if compatible_stack(startStack, targetStack) {
			if moves, ok := stacks.moves(self.fFrame, startSlots, target, addr); ok {
				if proof.registers(self.fFrame, moves, addr) != nil {
					err = 0
					if targetStack > bestStack {
						bestStack = targetStack
						bestAddr, bestDepth, bestMoves = addr, len(target), moves
					}
					return
				}
				unproven = true
			}
		}
		if err < 0 {
			if startStack == jumpOverflowed {
				msg = "stack to deep to analyze"
			} else if startStack == jumpUninitialized {
				msg = "can't jump from unreachable code"
			} else if unproven {
				msg = jumpUnprovenMessage
				err = 1
			} else {
				msg = explain_incompatible_stack(targetStack)
				err = 1
			}
		}
	}
	for i := 0; i < length; i++ {
		for _, head := range endFors[i] {
			if int(code.positions()[head].Line) == newLineno {
				// The stack at END_FOR is the one after FOR_ITER. orochi goes on
				// behind it, without the iterator.
				loop := slices.Clone(stacks.at(head))
				if i := jumpFind(loop, jumpIterator, instrs[head].B); i >= 0 {
					loop[i].reg = jumpNoReg
				}
				consider(append(loop, jumpSlot{kind: jumpObject, reg: jumpNoReg, def: -1}), stacks.marked[head], int(instrs[head].C))
			}
		}
		if lines[i] == newLineno {
			consider(stacks.at(i), stacks.marked[i], i)
		}
	}
	if err != 0 {
		PyErr_SetString(ts, PyExc_ValueError, msg)
		return -1
	}

	// Populate NULL locals that the compiler might have proven to exist at
	// the target, warning as CPython does. Temporary registers are not
	// Python locals and are checked with mark_stacks above.
	unbound := 0
	localsLimit := code.coNlocalsplus
	if len(self.fFrame.localsplus) < localsLimit {
		localsLimit = len(self.fFrame.localsplus)
	}
	for i := 0; i < localsLimit; i++ {
		if self.fFrame.localsplus[i].IsNULL() {
			unbound++
		}
	}
	if unbound != 0 {
		plural := "s"
		if unbound == 1 {
			plural = ""
		}
		if PyErr_WarnFormat(ts, PyExc_RuntimeWarning, 0,
			"assigning None to %d unbound local%s", unbound, plural) != 0 {
			return -1
		}
		if self.fFrame.instrPtr != lasti {
			// orochi: the code that showed the warning has assigned f_lineno
			// too. C goes on with the stack of the line before that jump.
			return frame_lineno_set_impl(ts, self, value)
		}
	}
	// The registers for the target, None for the unbound locals included. The
	// code that showed the warning may have changed the locals.
	regs := proof.registers(self.fFrame, bestMoves, bestAddr)
	if regs == nil {
		PyErr_SetString(ts, PyExc_ValueError, jumpUnprovenMessage)
		return -1
	}
	if isSuspended && len(startSlots) > 0 {
		/* Account for value popped by yield */
		startSlots = startSlots[:len(startSlots)-1]
	}
	for len(startSlots) > bestDepth {
		popped := startSlots[len(startSlots)-1]
		if popped.kind == jumpExcept && popped.reg >= 0 {
			/* Pop exception stack as well as the evaluation stack */
			if exc := self.fFrame.localsplus[popped.reg]; Is(exc, Py_None) {
				ts.excInfo.excValue = nil
			} else if !exc.IsNULL() && PyExceptionInstance_Check(exc) {
				ts.excInfo.excValue = exc.O
			}
		}
		startSlots = startSlots[:len(startSlots)-1]
	}
	for r, v := range regs {
		self.fFrame.localsplus[r] = v
	}
	// An instruction that a callback had made one with an event after it does not run.
	monitoringForgetStore(self.fFrame)
	self.fFrame.instrPtr = bestAddr
	// The jump lands directly on the target line's first instruction, so its
	// line event does not fire: in CPython the events of neither the source
	// nor the target line repeat for the jump itself.
	self.fFrame.monNext = arriveAt(code, bestAddr, int32(newLineno))
	self.fFrame.monPending = monPendingRedirect
	self.fLineno = newLineno
	return 0
}

func frame_lineno_set(ts *ThreadState, self, value Value, closure any) int {
	if value.IsNULL() {
		PyErr_SetString(ts, PyExc_AttributeError,
			"attribute 'f_lineno' of 'frame' objects cannot be deleted")
		return -1
	}
	return frame_lineno_set_impl(ts, asFrame(self), value)
}

/*[clinic input]
@critical_section
@getter
frame.f_trace as frame_trace

Return the trace function for this frame, or None if no trace function is set.
[clinic start generated code]*/

func frame_trace_get_impl(ts *ThreadState, self *PyFrameObject) Value {
	trace := self.fTrace.value()
	if trace.IsNULL() {
		trace = Py_None
	}
	return trace
}

func frame_trace_get(ts *ThreadState, self Value, closure any) Value {
	return frame_trace_get_impl(ts, asFrame(self))
}

/*[clinic input]
@critical_section
@setter
frame.f_trace as frame_trace
[clinic start generated code]*/

// frame_trace_set_impl sets (or, with NULL, deletes) frame.f_trace.
// When f_trace_opcodes is set, it turns the INSTRUCTION event of
// sys.settrace's tool on for the frame's code.
func frame_trace_set_impl(ts *ThreadState, self *PyFrameObject, value Value) int {
	if Is(value, Py_None) {
		value = NULL
	}
	if !Is(value, self.fTrace.value()) {
		self.fTrace = valueRefOf(value)
		if !value.IsNULL() && self.fTraceOpcodes {
			return _PyEval_SetOpcodeTrace(ts, self, true)
		}
	}
	return 0
}

func frame_trace_set(ts *ThreadState, self, value Value, closure any) int {
	return frame_trace_set_impl(ts, asFrame(self), value)
}

/*[clinic input]
@critical_section
@getter
frame.f_generator as frame_generator

Return the generator or coroutine associated with this frame, or None.
[clinic start generated code]*/

func frame_generator_get_impl(ts *ThreadState, self *PyFrameObject) Value {
	if self.fFrame.owner == FRAME_OWNED_BY_GENERATOR {
		if gen := _PyGen_GetGeneratorFromFrame(self.fFrame); gen != nil {
			return valueOf(gen)
		}
	}
	return Py_None
}

func frame_generator_get(ts *ThreadState, self Value, closure any) Value {
	return frame_generator_get_impl(ts, asFrame(self))
}

// frame_tp_clear clears the trace function, the extra locals and the
// locals of the frame object op, which owns its frame.
func frame_tp_clear(ts *ThreadState, op Value) int {
	f := asFrame(op)
	f.fTrace = valueRef{}
	if x := f.extras; x != nil {
		x.locals, x.localsCache = nil, nil
	}

	/* locals and stack */
	// orochi: every register (C clears the values below the stack pointer
	// and moves the stack pointer down to the localsplus).
	clear(f.fFrame.localsplus)
	f.fFrame.fLocals = nil
	return 0
}

/*[clinic input]
@critical_section
frame.clear

Clear all references held by the frame.
[clinic start generated code]*/

func frame_clear_impl(ts *ThreadState, self *PyFrameObject) Value {
	if self.fFrame.owner == FRAME_OWNED_BY_GENERATOR {
		gen := _PyGen_GetGeneratorFromFrame(self.fFrame)
		if gen == nil {
			// orochi: the generator is gone. In C the frame object owns the
			// frame then; here its finalizer, if it has one, has yet to run
			// the frame to its end.
			if codeGenFinalizable(_PyFrame_GetCode(self.fFrame)) {
				PyErr_SetString(ts, PyExc_RuntimeError,
					"cannot clear an suspended frame")
				return NULL
			}
			self.fFrame.owner = FRAME_OWNED_BY_FRAME_OBJECT
			frame_tp_clear(ts, valueOf(self))
			return Py_None
		}
		if _PyGen_ClearFrame(ts, gen) < 0 {
			return NULL
		}
	} else if self.fFrame.owner == FRAME_OWNED_BY_THREAD {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"cannot clear an executing frame")
		return NULL
	} else {
		frame_tp_clear(ts, valueOf(self))
	}
	return Py_None
}

func frame_clear(ts *ThreadState, self Value) Value {
	return frame_clear_impl(ts, asFrame(self))
}

/*[clinic input]
@critical_section
frame.__sizeof__

Return the size of the frame in memory, in bytes.
[clinic start generated code]*/

// sizeofFrameObjectHead is offsetof(PyFrameObject, _f_frame_data) +
// offsetof(_PyInterpreterFrame, localsplus) of a 64-bit CPython: the size
// of a frame object without its slots.
const sizeofFrameObjectHead = 72 + 80

func frame___sizeof___impl(ts *ThreadState, self *PyFrameObject) Value {
	res := sizeofFrameObjectHead
	code := _PyFrame_GetCode(self.fFrame)
	res += _PyFrame_NumSlotsForCodeObject(code) * 8
	return PyLong_FromSsize_t(res)
}

func frame___sizeof__(ts *ThreadState, self Value) Value {
	return frame___sizeof___impl(ts, asFrame(self))
}

// frame_repr is repr(frame).
func frame_repr(ts *ThreadState, op Value) Value {
	f := asFrame(op)
	lineno := PyFrame_GetLineNumber(f)
	code := _PyFrame_GetCode(f.fFrame)
	result := PyUnicode_FromFormat(ts,
		"<frame at %p, file %R, line %d, code %S>",
		op, code.coFilename.value(), lineno, code.coName.value())
	return result
}

var frameLocalsProxy_slots = TypeSlots{
	PyNumberMethods: PyNumberMethods{
		NbOr:        framelocalsproxy_or,
		NbInplaceOr: framelocalsproxy_inplace_or,
	},
	PySequenceMethods: PySequenceMethods{
		SqContains: framelocalsproxy_contains,
	},
	PyMappingMethods: PyMappingMethods{
		MpLength:       framelocalsproxy_length,
		MpSubscript:    framelocalsproxy_getitem,
		MpAssSubscript: framelocalsproxy_setitem,
	},
}

func init() {
	PyFrameLocalsProxy_Type = TypeObject{
		TpName:      "FrameLocalsProxy",
		TpBasicsize: 24, // sizeof(PyFrameLocalsProxyObject)
		TpRepr:      framelocalsproxy_repr,
		TypeSlots:   &frameLocalsProxy_slots,
		TpGetattro:  PyObject_GenericGetAttr,
		TpSetattro:  PyObject_GenericSetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_MAPPING,
		TpDoc: "FrameLocalsProxy($frame)\n" +
			"--\n" +
			"\n" +
			"Create a write-through view of the locals dictionary for a frame.\n" +
			"\n" +
			"  frame\n" +
			"    the frame object to wrap.",
		TpRichcompare: framelocalsproxy_richcompare,
		TpIter:        framelocalsproxy_iter,
		TpMethods: []PyMethodDef{
			{MlName: "__contains__", MlMeth: methO(framelocalsproxy___contains__), MlFlags: METH_O | METH_COEXIST},
			{MlName: "__getitem__", MlMeth: methO(framelocalsproxy_getitem), MlFlags: METH_O | METH_COEXIST},
			{MlName: "update", MlMeth: methO(framelocalsproxy_update), MlFlags: METH_O},
			{MlName: "__reversed__", MlMeth: methNoargs(framelocalsproxy_reversed), MlFlags: METH_NOARGS},
			{MlName: "copy", MlMeth: methNoargs(framelocalsproxy_copy), MlFlags: METH_NOARGS},
			{MlName: "keys", MlMeth: methNoargs(framelocalsproxy_keys), MlFlags: METH_NOARGS},
			{MlName: "values", MlMeth: methNoargs(framelocalsproxy_values), MlFlags: METH_NOARGS},
			{MlName: "items", MlMeth: methNoargs(framelocalsproxy_items), MlFlags: METH_NOARGS},
			{MlName: "get", MlMeth: methFastcall(framelocalsproxy_get), MlFlags: METH_FASTCALL},
			{MlName: "pop", MlMeth: methFastcall(framelocalsproxy_pop), MlFlags: METH_FASTCALL},
			{MlName: "setdefault", MlMeth: methFastcall(framelocalsproxy_setdefault), MlFlags: METH_FASTCALL},
		},
		TpNew:  framelocalsproxy_new,
		layout: layoutOf[PyFrameLocalsProxyObject](0),
	}
	registerStaticType(&PyFrameLocalsProxy_Type)

	PyFrame_Type = TypeObject{
		TpName: "frame",
		// offsetof(PyFrameObject, _f_frame_data) +
		// offsetof(_PyInterpreterFrame, localsplus)
		TpBasicsize: sizeofFrameObjectHead,
		TpItemsize:  8, // sizeof(PyObject *)
		TpRepr:      frame_repr,
		TpGetattro:  PyObject_GenericGetAttr,
		TpSetattro:  PyObject_GenericSetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpMethods: []PyMethodDef{
			{MlName: "clear", MlMeth: methNoargs(frame_clear), MlFlags: METH_NOARGS,
				MlDoc: "clear($self, /)\n--\n\nClear all references held by the frame."},
			{MlName: "__sizeof__", MlMeth: methNoargs(frame___sizeof__), MlFlags: METH_NOARGS,
				MlDoc: "__sizeof__($self, /)\n--\n\nReturn the size of the frame in memory, in bytes."},
		},
		TpMembers: []PyMemberDef{
			// Py_T_BOOL
			{Name: "f_trace_lines",
				Get: func(ts *ThreadState, obj Value) Value { return PyBool_FromLong(asFrame(obj).fTraceLines) },
				Set: func(ts *ThreadState, obj, value Value) int {
					if value.IsNULL() {
						PyErr_SetString(ts, PyExc_TypeError, "can't delete numeric/char attribute")
						return -1
					}
					if !PyBool_Check(value) {
						PyErr_SetString(ts, PyExc_TypeError, "attribute value type must be bool")
						return -1
					}
					asFrame(obj).fTraceLines = Is(value, Py_True)
					return 0
				}},
		},
		TpGetset: []PyGetSetDef{
			{Name: "f_back", Get: frame_back_get},
			{Name: "f_locals", Get: frame_locals_get,
				Doc: "Return the mapping used by the frame to look up local variables."},
			{Name: "f_lineno", Get: frame_lineno_get, Set: frame_lineno_set,
				Doc: "Return the current line number in the frame."},
			{Name: "f_trace", Get: frame_trace_get, Set: frame_trace_set,
				Doc: "Return the trace function for this frame, or None if no trace function is set."},
			{Name: "f_lasti", Get: frame_lasti_get,
				Doc: "Return the index of the last attempted instruction in the frame."},
			{Name: "f_globals", Get: frame_globals_get,
				Doc: "Return the global variables in the frame."},
			{Name: "f_builtins", Get: frame_builtins_get,
				Doc: "Return the built-in variables in the frame."},
			{Name: "f_code", Get: frame_code_get,
				Doc: "Return the code object being executed in this frame."},
			{Name: "f_trace_opcodes", Get: frame_trace_opcodes_get, Set: frame_trace_opcodes_set,
				Doc: "Return True if opcode tracing is enabled, False otherwise."},
			{Name: "f_generator", Get: frame_generator_get,
				Doc: "Return the generator or coroutine associated with this frame, or None."},
		},
		layout: layoutOf[PyFrameObject](0),
	}
	registerStaticType(&PyFrame_Type)
}

// init_frame sets up frame to run the code of func with the locals.
func init_frame(ts *ThreadState, frame *_PyInterpreterFrame, fn *PyFunctionObject, locals Value) {
	code := fn.funcCode
	_PyFrame_Initialize(ts, frame, fn, locals, code, nil)
}

// frameObjectRoom is a frame object with room for a few locals. The sizes of the
// room fill Go's size classes.
type frameObjectRoom[T any] struct {
	PyFrameObject
	room T
}

// _PyFrame_New_NoTrack returns a new frame object for a frame that runs
// code. As in C, the frame object is allocated with room for the frame that
// it may own: for the locals of code, without its temporaries.
func _PyFrame_New_NoTrack(code *PyCodeObject) *PyFrameObject {
	var f *PyFrameObject
	switch n := code.coNlocalsplus; {
	case n == 0:
		f = new(PyFrameObject)
	case n == 1:
		o := new(frameObjectRoom[[1]Value])
		f, o.data.localsplus = &o.PyFrameObject, o.room[:n:n]
	case n <= 3:
		o := new(frameObjectRoom[[3]Value])
		f, o.data.localsplus = &o.PyFrameObject, o.room[:n:n]
	case n <= 5:
		o := new(frameObjectRoom[[5]Value])
		f, o.data.localsplus = &o.PyFrameObject, o.room[:n:n]
	case n <= 9:
		o := new(frameObjectRoom[[9]Value])
		f, o.data.localsplus = &o.PyFrameObject, o.room[:n:n]
	default:
		f = new(PyFrameObject)
		f.data.localsplus = make([]Value, n)
	}
	f.ObType = &PyFrame_Type
	f.fBack = nil
	f.fTrace = valueRef{}
	f.fTraceLines = true
	f.fTraceOpcodes = false
	f.fLineno = 0
	return f
}

/* Legacy API */

// PyFrame_New returns a frame object that owns a frame for code with the
// globals and locals, as for a function without arguments or closure. It
// returns nil with an exception set on error.
func PyFrame_New(ts *ThreadState, code *PyCodeObject, globals *DictObject, locals Value) *PyFrameObject {
	builtins := _PyDict_LoadBuiltinsFromGlobals(ts, globals)
	if builtins == nil {
		return nil
	}
	desc := PyFrameConstructor{
		fcGlobals:  globals,
		fcBuiltins: builtins,
		fcName:     code.coName.value(),
		fcQualname: code.coName.value(),
		fcCode:     code,
	}
	fn := _PyFunction_FromConstructor(ts, &desc)
	if fn == nil {
		return nil
	}
	f := _PyFrame_New_NoTrack(code)
	frame := &f.data
	init_frame(ts, frame, fn, locals)
	f.fFrame = frame
	f.fFrame.owner = FRAME_OWNED_BY_FRAME_OBJECT
	// This frame needs to be "complete", so pretend that the first RESUME ran:
	f.fFrame.instrPtr = int(code.coFirsttraceable)
	return f
}

// frame_init_get_vars initializes the free variables of frame if needed.
// orochi: C copies them in when the frame has not run its COPY_FREE_VARS
// yet; orochi's frames get them when they are pushed
// (_PyFrame_MakeCellsAndFreeVars), so they are always initialized.
func frame_init_get_vars(frame *_PyInterpreterFrame) {}

// frame_get_var stores the value of the variable i of frame, which runs co,
// in *pvalue (NULL when it is unbound), and returns 1; it returns 0 for a
// free variable of a frame that is not optimized.
func frame_get_var(frame *_PyInterpreterFrame, co *PyCodeObject, i int, pvalue *Value) int {
	kind := _PyLocals_GetKind(co.kinds(), i)

	/* If the namespace is unoptimized, then one of the
	   following cases applies:
	   1. It does not contain free variables, because it
	      uses import * or is a top-level namespace.
	   2. It is a class namespace.
	   We don't want to accidentally copy free variables
	   into the locals dict used by the class.
	*/
	if kind&CO_FAST_FREE != 0 && co.coFlags&CO_OPTIMIZED == 0 {
		return 0
	}

	// orochi: C reads the register only while it is below the stack
	// pointer, which clearing the frame (frame.clear()) moves down to the
	// localsplus; clearing sets orochi's registers to NULL instead, so a
	// NULL register is an unbound variable here, a cell variable or a free
	// variable included. A value that f_locals stored in a cleared frame
	// is read here, where C, which does not move the stack pointer up
	// again, reads none; and C asserts that the register of a free
	// variable holds a cell, which it does not after such a store (see
	// framelocalsproxy_setitem): orochi checks, to stay memory safe, and
	// reads the value itself.
	value := frame.localsplus[i]
	if kind&CO_FAST_FREE != 0 {
		// The cell was set by COPY_FREE_VARS.
		if !value.IsNULL() && PyCell_Check(value) {
			value = PyCell_GetRef(asCell(value))
		}
	} else if kind&CO_FAST_CELL != 0 {
		if !value.IsNULL() {
			if PyCell_Check(value) {
				value = PyCell_GetRef(asCell(value))
			}
			// (likely) Otherwise it is an arg (kind & CO_FAST_LOCAL),
			// with the initial value set when the frame was created...
			// (unlikely) ...or it was set via the f_locals proxy.
		}
	}
	*pvalue = value
	return 1
}

// _PyFrame_HasHiddenLocals reports whether a hidden local of frame has a
// value.
func _PyFrame_HasHiddenLocals(frame *_PyInterpreterFrame) bool {
	/*
	 * This function returns if there are hidden locals introduced by PEP 709,
	 * which are the isolated fast locals for inline comprehensions
	 */
	co := _PyFrame_GetCode(frame)

	for i := 0; i < co.coNlocalsplus; i++ {
		kind := _PyLocals_GetKind(co.kinds(), i)

		if kind&CO_FAST_HIDDEN != 0 {
			if framelocalsproxy_hasval(frame, co, i) {
				return true
			}
		}
	}

	return false
}

// _PyFrame_GetLocals returns the locals of frame: its locals mapping when
// it is not optimized and has no hidden locals with a value, else a
// FrameLocalsProxy.
func _PyFrame_GetLocals(ts *ThreadState, frame *_PyInterpreterFrame) Value {
	// We should try to avoid creating the FrameObject if possible.
	// So we check if the frame is a module or class level scope
	co := _PyFrame_GetCode(frame)

	if co.coFlags&CO_OPTIMIZED == 0 && !_PyFrame_HasHiddenLocals(frame) {
		if frame.fLocals == nil {
			// We found cases when f_locals is NULL for non-optimized code.
			// We fill the f_locals with an empty dict to avoid crash until
			// we find the root cause.
			frame.setLocals(PyDict_New())
		}
		return objectValue(frame.fLocals)
	}

	f := _PyFrame_GetFrameObject(frame)

	return _PyFrameLocalsProxy_New(ts, f)
}

// PyFrame_GetVar returns the value of the variable name of frameObj,
// raising NameError when it has no such variable or it is unbound.
func PyFrame_GetVar(ts *ThreadState, frameObj *PyFrameObject, name Value) Value {
	if !PyUnicode_Check(name) {
		return PyErr_Format(ts, PyExc_TypeError, "name must be str, not %s",
			Py_TYPE(name).TpName)
	}

	frame := frameObj.fFrame
	frame_init_get_vars(frame)

	co := _PyFrame_GetCode(frame)
	for i := 0; i < co.coNlocalsplus; i++ {
		varName := PyTuple_GET_ITEM(co.coLocalsplusnames, i)
		if !_PyUnicode_Equal(asStr(varName), asStr(name)) {
			continue
		}

		var value Value
		if frame_get_var(frame, co, i, &value) == 0 {
			break
		}
		if value.IsNULL() {
			break
		}
		return value
	}

	return PyErr_Format(ts, PyExc_NameError, "variable %R does not exist", name)
}

// PyFrame_GetVarString is PyFrame_GetVar with a Go string.
func PyFrame_GetVarString(ts *ThreadState, frame *PyFrameObject, name string) Value {
	nameObj := PyUnicode_FromString(name)
	return PyFrame_GetVar(ts, frame, nameObj)
}

// PyFrame_FastToLocalsWithError does nothing and returns 0.
func PyFrame_FastToLocalsWithError(f *PyFrameObject) int {
	// Nothing to do here, as f_locals is now a write-through proxy in
	// optimized frames. Soft-deprecated, since there's no maintenance hassle.
	return 0
}

// PyFrame_FastToLocals does nothing.
func PyFrame_FastToLocals(f *PyFrameObject) {
	// Nothing to do here, as f_locals is now a write-through proxy in
	// optimized frames. Soft-deprecated, since there's no maintenance hassle.
}

// PyFrame_LocalsToFast does nothing.
func PyFrame_LocalsToFast(f *PyFrameObject, clear int) {
	// Nothing to do here, as f_locals is now a write-through proxy in
	// optimized frames. Soft-deprecated, since there's no maintenance hassle.
}

// _PyFrame_IsEntryFrame reports whether the interpreter loop was entered
// with the frame of frame (from Go), which runs. orochi: C checks that the
// frame before it is an entry frame (owned by FRAME_OWNED_BY_INTERPRETER),
// which links the frame while it runs; orochi marks the entered frame
// (frameEntry) until a generator's frame is suspended.
func _PyFrame_IsEntryFrame(frame *PyFrameObject) int {
	f := frame.fFrame
	if !f.isEntry() {
		return 0
	}
	return b2i(f.owner == FRAME_OWNED_BY_GENERATOR || f.owner == FRAME_OWNED_BY_THREAD)
}

// PyFrame_GetCode returns the code object of frame.
func PyFrame_GetCode(frame *PyFrameObject) *PyCodeObject {
	code := _PyFrame_GetCode(frame.fFrame)
	return code
}

// PyFrame_GetBack returns the frame object of the frame before frame, or
// nil.
func PyFrame_GetBack(frame *PyFrameObject) *PyFrameObject {
	back := frame.fBack
	if back == nil {
		prev := frame.fFrame.previous
		prev = _PyFrame_GetFirstComplete(prev)
		if prev != nil {
			back = _PyFrame_GetFrameObject(prev)
		}
	}
	return back
}

// PyFrame_GetLocals returns frame.f_locals.
func PyFrame_GetLocals(ts *ThreadState, frame *PyFrameObject) Value {
	return frame_locals_get(ts, valueOf(frame), nil)
}

// PyFrame_GetGlobals returns frame.f_globals.
func PyFrame_GetGlobals(ts *ThreadState, frame *PyFrameObject) Value {
	return frame_globals_get(ts, valueOf(frame), nil)
}

// PyFrame_GetBuiltins returns frame.f_builtins.
func PyFrame_GetBuiltins(ts *ThreadState, frame *PyFrameObject) Value {
	return frame_builtins_get(ts, valueOf(frame), nil)
}

// PyFrame_GetLasti returns frame.f_lasti.
func PyFrame_GetLasti(ts *ThreadState, frame *PyFrameObject) int {
	return frameOffset(ts, frame.fFrame)
}

// PyFrame_GetGenerator returns frame.f_generator.
func PyFrame_GetGenerator(ts *ThreadState, frame *PyFrameObject) Value {
	return frame_generator_get(ts, valueOf(frame), nil)
}

// The functions of Python/ceval.c of CPython 3.15.3 that return the
// locals, globals and builtins of the running frame.

// PyEval_GetLocals returns the locals of the running frame: its locals
// mapping, or for an optimized frame a dict of its locals, which the frame
// object keeps and which this updates on each call. It raises SystemError
// when no frame runs.
func PyEval_GetLocals(ts *ThreadState) Value {
	// We need to return a borrowed reference here, so some tricks are needed
	currentFrame := _PyThreadState_GetFrame(ts)
	if currentFrame == nil {
		PyErr_SetString(ts, PyExc_SystemError, "frame does not exist")
		return NULL
	}

	// Be aware that this returns a new reference
	locals := _PyFrame_GetLocals(ts, currentFrame)

	if locals.IsNULL() {
		return NULL
	}

	if PyFrameLocalsProxy_Check(locals) {
		f := _PyFrame_GetFrameObject(currentFrame)

		x := f.withExtras()
		ret := objectValue(x.localsCache)
		if ret.IsNULL() {
			ret = PyDict_New()
			x.localsCache = ret.O
		}
		if PyDict_Update(ts, ret, locals) < 0 {
			// At this point, if the cache dict is broken, it will stay broken, as
			// trying to clean it up or replace it will just cause other problems
			ret = NULL
		}
		return ret
	}

	return locals
}

// _PyEval_GetFrameLocals returns the locals of the running frame, as
// locals() does: its locals mapping, or for an optimized frame a new dict
// of its locals. It raises SystemError when no frame runs.
func _PyEval_GetFrameLocals(ts *ThreadState) Value {
	currentFrame := _PyThreadState_GetFrame(ts)
	if currentFrame == nil {
		PyErr_SetString(ts, PyExc_SystemError, "frame does not exist")
		return NULL
	}

	locals := _PyFrame_GetLocals(ts, currentFrame)
	if locals.IsNULL() {
		return NULL
	}

	if PyFrameLocalsProxy_Check(locals) {
		ret := PyDict_New()
		if PyDict_Update(ts, ret, locals) < 0 {
			return NULL
		}
		return ret
	}

	return locals
}

// PyEval_GetFrameLocals is _PyEval_GetFrameLocals.
func PyEval_GetFrameLocals(ts *ThreadState) Value {
	return _PyEval_GetFrameLocals(ts)
}

// PyEval_GetFrameGlobals returns the globals of the running frame, or NULL
// (with no exception set) when no frame runs.
func PyEval_GetFrameGlobals(ts *ThreadState) Value {
	currentFrame := _PyThreadState_GetFrame(ts)
	if currentFrame == nil || currentFrame.fGlobals == nil {
		return NULL
	}
	return currentFrame.fGlobals.value()
}

// PyEval_GetFrameBuiltins returns the builtins of the running frame, or the
// interpreter's when no frame runs.
func PyEval_GetFrameBuiltins(ts *ThreadState) Value {
	return _PyEval_GetBuiltins(ts)
}
