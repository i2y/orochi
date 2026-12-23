// Translates Objects/frameobject.c (with Objects/clinic/frameobject.c.h) of
// CPython 3.14.6: frame objects and the FrameLocalsProxy of PEP 667, which
// f_locals returns for optimized frames and which writes through to their
// fast locals; and, at the end, the functions of Python/ceval.c that return
// the locals, globals and builtins of the running frame.
//
// orochi: left out are the GC and deallocation functions
// (framelocalsproxy_dealloc, framelocalsproxy_tp_clear,
// framelocalsproxy_visit, frame_dealloc, frame_traverse: Go's collector),
// add_overwritten_fast_local (reference counting: see PyFrameObject),
// _Py_Executors_InvalidateDependency (orochi has no tier 2 executors),
// _PyEval_SetOpcodeTrace (tracing is not translated), the critical
// sections, and the jump analysis of the f_lineno setter: mark_stacks and
// its helpers (the Kind enum, compatible_kind, push_value, pop_value,
// top_of_stack, peek, stack_swap, pop_to_level, tos_char, print_stack,
// print_stacks, compatible_stack, explain_incompatible_stack) model
// CPython's value stack, which orochi's register bytecode does not have,
// and only a trace function may jump, while tracing is not translated (see
// frame_lineno_set_impl). f_lasti counts orochi's instructions, two bytes
// each as CPython's code units, so that it indexes co_positions() and
// co_lines() as CPython's does; the instructions are not CPython's.

package vm

import (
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
	kind := _PyLocals_GetKind(co.coLocalspluskinds, i)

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
				if _PyLocals_GetKind(co.coLocalspluskinds, i)&CO_FAST_HIDDEN == 0 {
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
				if _PyLocals_GetKind(co.coLocalspluskinds, i)&CO_FAST_HIDDEN == 0 {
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

	extra := frame.fExtraLocals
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

		kind := _PyLocals_GetKind(co.coLocalspluskinds, i)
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
			fast[i] = value
		}
		return 0
	}

	// Okay not in the fast locals, try extra locals

	extra := frame.fExtraLocals

	if extra.IsNULL() {
		if value.IsNULL() {
			_PyErr_SetKeyError(ts, key)
			return -1
		}
		extra = PyDict_New()
		frame.fExtraLocals = extra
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
	if !frame.fExtraLocals.IsNULL() {
		i := 0
		var key, value Value

		for PyDict_Next(frame.fExtraLocals, &i, &key, &value) {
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
	if !frame.fExtraLocals.IsNULL() {
		j := 0
		var key, value Value
		for PyDict_Next(frame.fExtraLocals, &j, &key, &value) {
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
	if !frame.fExtraLocals.IsNULL() {
		j := 0
		var key, value Value
		for PyDict_Next(frame.fExtraLocals, &j, &key, &value) {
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

	if !frame.fExtraLocals.IsNULL() {
		size += PyDict_Size(ts, frame.fExtraLocals)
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

	extra := frame.fExtraLocals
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

	if frame.fExtraLocals.IsNULL() {
		if !defaultValue.IsNULL() {
			return defaultValue
		}
		_PyErr_SetKeyError(ts, key)
		return NULL
	}

	if PyDict_Pop(ts, frame.fExtraLocals, key, &result) < 0 {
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
		if self.fFrame.fLocals.IsNULL() {
			// We found cases when f_locals is NULL for non-optimized code.
			// We fill the f_locals with an empty dict to avoid crash until
			// we find the root cause.
			self.fFrame.fLocals = PyDict_New()
		}
		return self.fFrame.fLocals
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
	return PyUnstable_InterpreterFrame_GetLine(f.fFrame)
}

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
	lasti := PyUnstable_InterpreterFrame_GetLasti(self.fFrame)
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
	if PySys_Audit(ts, "object.__getattr__", valueOf(self), "f_code") < 0 {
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

// frame_trace_opcodes_set_impl sets frame.f_trace_opcodes. orochi: C
// then turns the INSTRUCTION event of sys.settrace's tool on or off for
// the frame's code (_PyEval_SetOpcodeTrace of Python/legacy_tracing.c);
// tracing is not translated, so there is nothing to turn on or off.
func frame_trace_opcodes_set_impl(ts *ThreadState, self *PyFrameObject, value Value) int {
	// orochi: C dereferences a NULL value (del frame.f_trace_opcodes
	// crashes CPython 3.14.6); orochi raises the TypeError of a value
	// that is not a bool.
	if value.IsNULL() || !PyBool_Check(value) {
		PyErr_SetString(ts, PyExc_TypeError,
			"attribute value type must be bool")
		return -1
	}
	if Is(value, Py_True) {
		self.fTraceOpcodes = true
		if !self.fTrace.IsNULL() {
			return legacySetOpcodeTrace(ts, self, true)
		}
	} else {
		self.fTraceOpcodes = false
		return legacySetOpcodeTrace(ts, self, false)
	}
	return 0
}

func frame_trace_opcodes_set(ts *ThreadState, self, value Value, closure any) int {
	return frame_trace_opcodes_set_impl(ts, asFrame(self), value)
}

// marklines returns, for each of the len instructions of code, the line
// that starts there, or -1.
func marklines(code *PyCodeObject, length int) []int {
	lastLine := -1

	linestarts := make([]int, length)
	for i := 0; i < length; i++ {
		linestarts[i] = -1
	}

	// orochi: C walks the address ranges of the line table
	// (_PyLineTable_NextAddressRange); orochi's are the runs of
	// instructions on one line of co_positions(), as co_lines() gives them.
	positions := code.positions()
	for start := 0; start < length; {
		line := int(positions[start].Line)
		end := start + 1
		for end < length && int(positions[end].Line) == line {
			end++
		}
		if line != lastLine && line != -1 {
			linestarts[start] = line
			lastLine = line
		}
		start = end
	}
	return linestarts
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
// each instruction read before they write. It is orochi's register-form
// counterpart of the target stack shape that CPython's mark_stacks gives
// frame_lineno_set_impl. Exceptional edges are deliberately left out: they
// make liveness a may-analysis of cleanup values that the future exceptional
// path itself writes before use (the exception state of a with or finally is
// the common case), which would reject every backward jump out of such a
// block. Handler entries are rejected separately from the real table.
func jumpLiveInRegisters(code *PyCodeObject, handlers bool) [][]uint64 {
	instrs := monitoringBaseInstructions(code)
	view := &bytecode.Code{
		Instrs:          instrs,
		NRegs:           code.coFramesize - code.coNlocalsplus,
		LocalsPlusKinds: code.coLocalspluskinds,
	}
	if handlers {
		view.Handlers = code.coExceptiontable
	}
	return bytecode.LiveInRegisters(view, code.coNlocalsplus)
}

func jumpBitSet(bits []uint64, r int) bool {
	word := uint(r) / 64
	return int(word) < len(bits) && bits[word]&(uint64(1)<<(uint(r)%64)) != 0
}

func jumpLiveCount(code *PyCodeObject, bits []uint64) int {
	n := 0
	for r := code.coNlocalsplus; r < code.coFramesize; r++ {
		if jumpBitSet(bits, r) {
			n++
		}
	}
	return n
}

// jumpRegisterState checks that every temporary register the target depends
// on has some value in the frame. The compiler's definite-assignment proof
// holds only for paths from instruction zero; a jump creates another edge,
// and without this check a temporary that the skipped code would have
// written stays NULL until an instruction reads it as a value.
func jumpRegisterState(code *PyCodeObject, frame *_PyInterpreterFrame, liveIn [][]uint64, target int, sourceLive []uint64, sourceSigs map[int32]uint32, copies *[2][2]int32) (int32, int, bool) {
	if target < 0 || target >= len(liveIn) {
		return -1, 0, false
	}
	for _, h := range code.coExceptiontable {
		if int(h.Target) == target {
			return -1, 0, false
		}
	}
	live := liveIn[target]
	liveCount := 0
	missing := int32(-1)
	ncopies := 0
	if copies != nil {
		copies[0], copies[1] = [2]int32{-1, -1}, [2]int32{-1, -1}
	}
	instrs := monitoringBaseInstructions(code)
	var targetSigs map[int32]uint32
	for r := code.coNlocalsplus; r < code.coFramesize && r < len(frame.localsplus); r++ {
		if !jumpBitSet(live, r) {
			continue
		}
		liveCount++
		if targetSigs == nil {
			targetSigs = jumpFirstUseSignatures(code, instrs, target, live)
		}
		sig := targetSigs[int32(r)]
		// Only a register live at the source holds a value of the source's
		// state: the others hold what an earlier temporary left there,
		// which the register compactor may give to another value.
		if v := frame.localsplus[r]; !v.IsNULL() && jumpBitSet(sourceLive, r) && jumpCopyValueCompatible(v, sig) {
			continue
		}
		src, ok := jumpCopyForMissing(code, frame, sourceLive, sourceSigs, int32(r), sig)
		if !ok {
			missing = int32(r)
			break
		}
		if copies != nil && ncopies < len(copies) {
			copies[ncopies] = [2]int32{int32(r), src}
		}
		ncopies++
	}
	return missing, liveCount, missing < 0 && ncopies < 3
}

// jumpFirstUseSignatures classifies each live register by the operation and
// read position of its first use after pc. It is a small register analogue
// of the value kinds of CPython's modeled stack: an iterator is first read
// by OpForIter, the bound exit of a with by its cleanup Call, an exception
// by the exception operations, and so on. The scan wraps once for values
// live around a backward edge.
func jumpFirstUseSignatures(code *PyCodeObject, instrs []bytecode.Instr, pc int, bits []uint64) map[int32]uint32 {
	view := &bytecode.Code{Instrs: instrs, NRegs: code.coStacksize}
	sigs := make(map[int32]uint32)
	n := len(instrs)
	for head := 0; head < pc && head < n; head++ {
		// In the body of a for loop the register of the iterator is that,
		// although the scan finds the next use of the register behind the loop
		// first, where it can hold another temporary.
		if in := instrs[head]; in.Op == bytecode.OpForIter && pc < int(in.C) && jumpBitSet(bits, int(in.B)) {
			sigs[in.B] = uint32(in.Op)<<8 | 1
		}
	}
	for step := 1; step <= n; step++ {
		at := (pc + step) % n
		reads, _ := bytecode.RegEffects(view, instrs[at])
		for pos, r := range reads {
			if r < 0 || !jumpBitSet(bits, int(r)) {
				continue
			}
			if _, ok := sigs[r]; !ok {
				if pos > 62 {
					pos = 62
				}
				sigs[r] = uint32(instrs[at].Op)<<8 | uint32(pos+1)
			}
		}
		if len(sigs) == jumpBitCount(bits) {
			break
		}
	}
	return sigs
}

func jumpBitCount(bits []uint64) int {
	n := 0
	for _, w := range bits {
		for w != 0 {
			w &= w - 1
			n++
		}
	}
	return n
}

// jumpCopyValueCompatible enforces the operand invariants that register
// operations rely on. Most Python values are type-checked by their consumer,
// but exception registers are sometimes restored into the thread's exception
// state before a later raise normalizes them; copying an arbitrary object
// there would be a Go-level type confusion rather than a Python TypeError.
func jumpCopyValueCompatible(v Value, sig uint32) bool {
	op := bytecode.Op(sig >> 8)
	pos := int(sig&0xff) - 1
	isExceptionOrNone := PyExceptionInstance_Check(v) || Is(v, Py_None)
	switch op {
	case bytecode.OpForIter:
		// What the register holds outside the loop is not its iterator.
		return PyIter_Check(v)
	case bytecode.OpPushExcInfo, bytecode.OpPopExcept, bytecode.OpCleanupThrow:
		return pos == 0 && isExceptionOrNone
	case bytecode.OpCheckExcMatch, bytecode.OpCheckEgMatch:
		return pos != 0 || PyExceptionInstance_Check(v)
	case bytecode.OpWithExceptStart:
		return pos != 2 || isExceptionOrNone
	case bytecode.OpEndAsyncFor:
		return pos != 0 || isExceptionOrNone
	case bytecode.OpReraise:
		if pos == 0 {
			return isExceptionOrNone
		}
		if pos == 1 {
			return PyLong_Check(v)
		}
	}
	return true
}

// jumpCopyForMissing finds a still-live source value of the same first-use
// shape for a missing target input. This is the register allocation's
// counterpart of CPython's positional stack compatibility: two adjacent with
// or except blocks, for example, use different registers for values that
// occupy the same stack position.
func jumpCopyForMissing(code *PyCodeObject, frame *_PyInterpreterFrame, sourceLive []uint64, sourceSigs map[int32]uint32, missing int32, missingSig uint32) (int32, bool) {
	for r := code.coNlocalsplus; r < code.coFramesize && r < len(frame.localsplus); r++ {
		if int32(r) == missing || !jumpBitSet(sourceLive, r) || frame.localsplus[r].IsNULL() {
			continue
		}
		if sourceSigs[int32(r)] == missingSig && jumpCopyValueCompatible(frame.localsplus[r], missingSig) {
			return int32(r), true
		}
	}
	return -1, false
}

// jumpForHead returns the OpForIter of the innermost for loop whose body pc
// is in, or -1. The loop-exit operand of OpForIter delimits the body.
func jumpForHead(instrs []bytecode.Instr, pc int) int {
	best := -1
	for head, in := range instrs {
		if in.Op != bytecode.OpForIter {
			continue
		}
		exit := int(in.C)
		if head < pc && pc < exit && head > best {
			best = head
		}
	}
	// An async for is a backward jump to the instruction after its GET_AITER;
	// its iterator is as much an implicit loop input as FOR_ITER's.
	for head, in := range instrs {
		if in.Op != bytecode.OpGetAIter || head+1 >= len(instrs) {
			continue
		}
		start := head + 1
		for tail, x := range instrs[start:] {
			if (x.Op == bytecode.OpJump || x.Op == bytecode.OpJumpBackward) && int(x.A) == start {
				end := start + tail
				if start <= pc && pc < end && head > best {
					best = head
				}
			}
		}
	}
	return best
}

// jumpNormalSuccessors returns the successors of pc when no exception is
// raised. It is the control-flow model of jumpNormallyReachable.
func jumpNormalSuccessors(instrs []bytecode.Instr, pc int) []int {
	if pc < 0 || pc >= len(instrs) {
		return nil
	}
	in := instrs[pc]
	var succ []int
	add := func(x int32) {
		if x >= 0 && int(x) < len(instrs) {
			succ = append(succ, int(x))
		}
	}
	fall := true
	switch in.Op {
	case bytecode.OpJump, bytecode.OpJumpBackward:
		add(in.A)
		fall = false
	case bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse, bytecode.OpJumpIfNone, bytecode.OpJumpIfNotNone:
		add(in.B)
	case bytecode.OpForIter, bytecode.OpSend:
		add(in.C)
	case bytecode.OpReturn, bytecode.OpRaise, bytecode.OpReraise:
		fall = false
	}
	if fall {
		add(int32(pc + 1))
	}
	return succ
}

// jumpNormallyReachable marks the instructions reachable from the entry of
// instrs without an exception edge. Except and cleanup prologues are
// unreachable in this graph even when their continuation is shared with the
// normal path.
func jumpNormallyReachable(instrs []bytecode.Instr) []bool {
	reach := make([]bool, len(instrs))
	if len(instrs) == 0 {
		return reach
	}
	reach[0] = true
	queue := []int{0}
	// END_ASYNC_FOR is reached on the exceptional edge that reports
	// StopAsyncIteration, but its fallthrough is the normal exit of the loop.
	// Treating the whole continuation as exception-only would reject legal
	// jumps out of async loops.
	for pc, in := range instrs {
		if in.Op == bytecode.OpEndAsyncFor && !reach[pc] {
			reach[pc] = true
			queue = append(queue, pc)
		}
	}
	for len(queue) != 0 {
		pc := queue[0]
		queue = queue[1:]
		for _, next := range jumpNormalSuccessors(instrs, pc) {
			if !reach[next] {
				reach[next] = true
				queue = append(queue, next)
			}
		}
	}
	return reach
}

// jumpIncompatibleMessage chooses CPython's explanation for the closest
// register-form restriction.
func jumpIncompatibleMessage(code *PyCodeObject, instrs []bytecode.Instr, reach []bool, source, target int, missing int32) string {
	sourceFor := jumpForHead(instrs, source)
	targetFor := jumpForHead(instrs, target)
	if targetFor >= 0 && targetFor != sourceFor {
		return "can't jump into the body of a for loop"
	}
	if target >= 0 && target < len(reach) && !reach[target] {
		return "can't jump into an 'except' block as there's no exception"
	}
	for _, h := range code.coExceptiontable {
		if missing == h.Reg && jumpHandlerValueReaches(code, instrs, h.Target, missing, target) {
			return "can't jump into an 'except' block as there's no exception"
		}
		if h.Lasti && missing == h.Reg+1 && jumpHandlerValueReaches(code, instrs, h.Target, missing, target) {
			return "can't jump into a re-raising block as there's no location"
		}
	}
	return "incompatible stacks"
}

// jumpHandlerValueReaches reports whether the value that the edge into the
// handler at entry writes to the register r (the exception, or the location
// to re-raise at) is what r holds at target: whether a path from entry
// reaches target without writing r. The register compactor gives a
// handler's entry registers to the body's temporaries too, such as the
// bound exit of a with, so the register alone does not tell CPython's kind
// of the value that the target lacks.
func jumpHandlerValueReaches(code *PyCodeObject, instrs []bytecode.Instr, entry int32, r int32, target int) bool {
	if entry < 0 || int(entry) >= len(instrs) || target < 0 || target >= len(instrs) {
		return false
	}
	view := &bytecode.Code{Instrs: instrs, NRegs: code.coStacksize}
	seen := make([]bool, len(instrs))
	seen[entry] = true
	queue := []int{int(entry)}
	for len(queue) != 0 {
		pc := queue[0]
		queue = queue[1:]
		if pc == target {
			return true
		}
		_, writes := bytecode.RegEffects(view, instrs[pc])
		if slices.Contains(writes, r) {
			continue
		}
		next := jumpNormalSuccessors(instrs, pc)
		for _, h := range code.coExceptiontable {
			if int(h.Start) <= pc && pc < int(h.End) && h.Reg != r && !(h.Lasti && h.Reg+1 == r) {
				next = append(next, int(h.Target))
			}
		}
		for _, x := range next {
			if x >= 0 && x < len(instrs) && !seen[x] {
				seen[x] = true
				queue = append(queue, x)
			}
		}
	}
	return false
}

// frame_is_suspended reports whether frame is the frame of a suspended
// generator or coroutine.
func frame_is_suspended(frame *PyFrameObject) bool {
	if frame.fFrame.owner == FRAME_OWNED_BY_GENERATOR {
		gen := _PyGen_GetGeneratorFromFrame(frame.fFrame)
		return FRAME_STATE_SUSPENDED(gen.giFrameState)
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

// jumpMove is a value that a jump puts in a register.
type jumpMove struct {
	reg int32
	val Value
}

// jumpMoves returns the values that a jump to pc takes along to other registers
// (jumpRegisterState).
func jumpMoves(code *PyCodeObject, frame *_PyInterpreterFrame, liveIn [][]uint64, pc int, sourceBits []uint64, sourceSigs map[int32]uint32) []jumpMove {
	var copies [2][2]int32
	jumpRegisterState(code, frame, liveIn, pc, sourceBits, sourceSigs, &copies)
	var moves []jumpMove
	for _, pair := range copies {
		if pair[0] >= 0 {
			moves = append(moves, jumpMove{pair[0], frame.localsplus[pair[1]]})
		}
	}
	return moves
}

func frame_lineno_set_impl(ts *ThreadState, self *PyFrameObject, value Value) int {
	code := _PyFrame_GetCode(self.fFrame)
	if value.IsNULL() {
		PyErr_SetString(ts, PyExc_AttributeError, "cannot delete attribute")
		return -1
	}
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
	whatEvent := ts.whatEvent
	if whatEvent < 0 {
		PyErr_Format(ts, PyExc_ValueError,
			"f_lineno can only be set in a trace function")
		return -1
	}
	if self.fFrame != ts.whatFrame {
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

	if newLineno < code.coFirstlineno {
		PyErr_Format(ts, PyExc_ValueError,
			"line %d comes before the current code block",
			newLineno)
		return -1
	}

	/* PyCode_NewWithPosOnlyArgs limits co_code to be under INT_MAX so this
	 * should never overflow. */
	length := len(code.code)
	lines := marklines(code, length)

	newLineno = first_line_not_before(lines, length, newLineno)
	if newLineno < 0 {
		PyErr_Format(ts, PyExc_ValueError,
			"line %d comes after the current code block",
			int(lNewLineno))
		return -1
	}

	// orochi's register bytecode has no value stack whose shape mark_stacks
	// could compare. Its analogue is the set of temporary registers live into
	// the target: those are the values the skipped edge into the instruction
	// must already supply. Scan every start of the selected line and use the
	// compatible target with the most live inputs, as CPython uses the
	// compatible target with the deepest stack.
	instrs := monitoringBaseInstructions(code)
	// The exceptional edges of the exception table matter where the source's
	// registers are concerned: an async-for loop, for example, reaches its
	// outer state only through the exception edge of its completion, and a
	// register that is live along it is genuinely set. For the target they
	// would only reject good jumps: execution reaches the target normally,
	// and the compiler keeps exception-machinery registers live into shared
	// cleanup blocks that write them before any normal use.
	liveIn := jumpLiveInRegisters(code, false)
	sourceLiveIn := jumpLiveInRegisters(code, true)
	reach := jumpNormallyReachable(instrs)
	sourcePC := self.fFrame.instrPtr
	sourceLive := 0
	var sourceBits []uint64
	var sourceSigs map[int32]uint32
	if sourcePC >= 0 && sourcePC < len(sourceLiveIn) {
		sourceBits = sourceLiveIn[sourcePC]
		sourceLive = jumpLiveCount(code, sourceBits)
		sourceSigs = jumpFirstUseSignatures(code, instrs, sourcePC, sourceBits)
	}
	bestPC := -1
	bestMatch := false
	var bestMoves []jumpMove
	proof := newJumpProof(ts, code)
	for pc, line := range lines {
		if line == newLineno {
			proof.addTarget(pc)
		}
	}
	err := -1
	msg := "cannot find bytecode for specified line"
	missing := int32(-1)
	for pc, line := range lines {
		if line != newLineno {
			continue
		}
		missingPC, liveCount, ok := jumpRegisterState(code, self.fFrame, liveIn, pc, sourceBits, sourceSigs, nil)
		if ok && sourcePC >= 0 && sourcePC < len(reach) && pc < len(reach) && reach[sourcePC] && !reach[pc] {
			ok = false
			missingPC = -3
		}
		if ok && liveCount > sourceLive {
			ok = false
			missingPC = -2
		}
		var moves []jumpMove
		if ok {
			moves = jumpMoves(code, self.fFrame, liveIn, pc, sourceBits, sourceSigs)
			if proof.registers(self.fFrame, moves, pc) == nil {
				ok = false
				missingPC = -4
			}
		}
		if ok {
			err = 0
			// The compiler duplicates finally and cleanup blocks for their
			// normal and exceptional paths. Both copies often compile a line,
			// and only the copy on the source's own path carries the state the
			// jump must preserve (such as the exception a finally re-raises).
			// Prefer the candidate of the source's reachability kind.
			match := pc < len(reach) && sourcePC >= 0 && sourcePC < len(reach) && reach[pc] == reach[sourcePC]
			// Unlike CPython, which can pop its value stack down to the
			// target's depth, a register frame cannot fabricate the inputs of
			// a mid-expression instruction. Take the first compatible start of
			// the line on the source's own reachability path.
			_ = liveCount
			if bestPC < 0 || match && !bestMatch {
				bestPC = pc
				bestMatch = match
				bestMoves = moves
			}
		} else if err < 0 {
			missing = missingPC
			if missing == -1 {
				msg = "can't jump into an exception handler, or code may be unreachable"
			} else if missing == -3 {
				msg = "can't jump into an 'except' block as there's no exception"
			} else if missing == -4 {
				msg = jumpUnprovenMessage
			} else {
				msg = jumpIncompatibleMessage(code, instrs, reach, sourcePC, pc, missing)
			}
			err = 1
		}
	}
	if err != 0 {
		PyErr_SetString(ts, PyExc_ValueError, msg)
		return -1
	}
	if bestPC < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "cannot find bytecode for specified line")
		return -1
	}

	// Populate NULL locals that the compiler might have proven to exist at
	// the target, warning as CPython does. Temporary registers are not
	// Python locals and are checked by jumpRegisterState instead.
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
		if self.fFrame.instrPtr != sourcePC {
			// orochi: the code that showed the warning has assigned f_lineno
			// too. C goes on with the stack of the line before that jump.
			return frame_lineno_set_impl(ts, self, value)
		}
	}
	// The registers for the target, None for the unbound locals included. The
	// code that showed the warning may have changed the locals.
	regs := proof.registers(self.fFrame, bestMoves, bestPC)
	if regs == nil {
		PyErr_SetString(ts, PyExc_ValueError, jumpUnprovenMessage)
		return -1
	}
	var copies [2][2]int32
	jumpRegisterState(code, self.fFrame, liveIn, bestPC, sourceBits, sourceSigs, &copies)
	// A jump out of an except block leaves it as CPython's does, by popping
	// its entry of the stack with the exception state it saved: the register
	// that PUSH_EXC_INFO filled with the previous exception, which only a
	// POP_EXCEPT reads and which the target does not need. Of several blocks
	// the outermost (the lowest register) is the last one popped.
	if sourceBits != nil && bestPC < len(liveIn) {
		popExceptSig := uint32(bytecode.OpPopExcept)<<8 | 1
		for r := code.coNlocalsplus; r < code.coFramesize && r < len(self.fFrame.localsplus); r++ {
			if !jumpBitSet(sourceBits, r) || sourceSigs[int32(r)] != popExceptSig || jumpBitSet(liveIn[bestPC], r) ||
				copies[0][0] >= 0 && copies[0][1] == int32(r) || copies[1][0] >= 0 && copies[1][1] == int32(r) {
				continue
			}
			if v := self.fFrame.localsplus[r]; !v.IsNULL() && (Is(v, Py_None) || PyExceptionInstance_Check(v)) {
				if Is(v, Py_None) {
					v = NULL
				}
				ts.excInfo.excValue = v
				break
			}
		}
	}
	_ = isSuspended
	for r, v := range regs {
		self.fFrame.localsplus[r] = v
	}
	self.fFrame.instrPtr = bestPC
	// The jump lands directly on the target line's first instruction, so its
	// line event does not fire: in CPython the events of neither the source
	// nor the target line repeat for the jump itself.
	self.fFrame.monLine = int32(newLineno)
	self.fFrame.monPending = monPendingRedirect
	self.fLineno = newLineno
	return 0
}

func frame_lineno_set(ts *ThreadState, self, value Value, closure any) int {
	return frame_lineno_set_impl(ts, asFrame(self), value)
}

/*[clinic input]
@critical_section
@getter
frame.f_trace as frame_trace

Return the trace function for this frame, or None if no trace function is set.
[clinic start generated code]*/

func frame_trace_get_impl(ts *ThreadState, self *PyFrameObject) Value {
	trace := self.fTrace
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
// orochi: when f_trace_opcodes is set, C turns the INSTRUCTION event of
// sys.settrace's tool on for the frame's code; tracing is not translated,
// so there is nothing to turn on.
func frame_trace_set_impl(ts *ThreadState, self *PyFrameObject, value Value) int {
	if Is(value, Py_None) {
		value = NULL
	}
	if !Is(value, self.fTrace) {
		self.fTrace = value
		if !value.IsNULL() && self.fTraceOpcodes {
			return legacySetOpcodeTrace(ts, self, true)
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
		gen := _PyGen_GetGeneratorFromFrame(self.fFrame)
		return valueOf(gen)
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
	f.fTrace = NULL
	f.fExtraLocals = NULL
	f.fLocalsCache = NULL

	/* locals and stack */
	// orochi: every register (C clears the values below the stack pointer
	// and moves the stack pointer down to the localsplus).
	clear(f.fFrame.localsplus)
	f.fFrame.fLocals = NULL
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
		if gen.giFrameState == FRAME_EXECUTING {
			goto running
		}
		if FRAME_STATE_SUSPENDED(gen.giFrameState) {
			goto suspended
		}
		_PyGen_Finalize(ts, valueOf(gen))
	} else if self.fFrame.owner == FRAME_OWNED_BY_THREAD {
		goto running
	} else {
		frame_tp_clear(ts, valueOf(self))
	}
	return Py_None
running:
	PyErr_SetString(ts, PyExc_RuntimeError,
		"cannot clear an executing frame")
	return NULL
suspended:
	PyErr_SetString(ts, PyExc_RuntimeError,
		"cannot clear a suspended frame")
	return NULL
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

func init() {
	PyFrameLocalsProxy_Type = TypeObject{
		TpName:      "FrameLocalsProxy",
		TpBasicsize: 24, // sizeof(PyFrameLocalsProxyObject)
		TpRepr:      framelocalsproxy_repr,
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
		TpGetattro:    PyObject_GenericGetAttr,
		TpSetattro:    PyObject_GenericSetAttr,
		TpFlags:       Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_MAPPING,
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

// _PyFrame_New_NoTrack returns a new frame object for a frame that runs
// code. orochi: C allocates the frame object with room for the frame data
// it may own (the slots of code); see PyFrameObject.
func _PyFrame_New_NoTrack(code *PyCodeObject) *PyFrameObject {
	f := &PyFrameObject{Object: Object{ObType: &PyFrame_Type}}
	f.fBack = nil
	f.fTrace = NULL
	f.fTraceLines = true
	f.fTraceOpcodes = false
	f.fLineno = 0
	f.fExtraLocals = NULL
	f.fLocalsCache = NULL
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
	// orochi: the frame data the frame object owns (C's _f_frame_data).
	frame := &_PyInterpreterFrame{localsplus: make([]Value, _PyFrame_NumSlotsForCodeObject(code))}
	init_frame(ts, frame, fn, locals)
	f.fFrame = frame
	f.fFrame.owner = FRAME_OWNED_BY_FRAME_OBJECT
	// This frame needs to be "complete", so pretend that the first RESUME ran:
	// orochi: orochi's code has no prologue: the frame is complete at its
	// first instruction.
	f.fFrame.instrPtr = 0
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
	kind := _PyLocals_GetKind(co.coLocalspluskinds, i)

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
		kind := _PyLocals_GetKind(co.coLocalspluskinds, i)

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
		if frame.fLocals.IsNULL() {
			// We found cases when f_locals is NULL for non-optimized code.
			// We fill the f_locals with an empty dict to avoid crash until
			// we find the root cause.
			frame.fLocals = PyDict_New()
		}
		return frame.fLocals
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
// (isEntry), which stays set when a generator's frame is suspended, where
// C's frame has no previous frame. orochi runs every generator's frame
// by entering the loop (gen_send_ex2), where CPython's SEND_GEN and
// FOR_ITER_GEN push some without one, so a running generator's frame is
// always an entry frame here.
func _PyFrame_IsEntryFrame(frame *PyFrameObject) int {
	f := frame.fFrame
	if !f.isEntry {
		return 0
	}
	if f.owner == FRAME_OWNED_BY_GENERATOR {
		return b2i(f.gen.giFrameState == FRAME_EXECUTING)
	}
	return b2i(f.owner == FRAME_OWNED_BY_THREAD)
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
func PyFrame_GetLasti(frame *PyFrameObject) int {
	lasti := _PyInterpreterFrame_LASTI(frame.fFrame)
	if lasti < 0 {
		return -1
	}
	return lasti * 2 // sizeof(_Py_CODEUNIT)
}

// PyFrame_GetGenerator returns frame.f_generator.
func PyFrame_GetGenerator(ts *ThreadState, frame *PyFrameObject) Value {
	return frame_generator_get(ts, valueOf(frame), nil)
}

// The functions of Python/ceval.c of CPython 3.14.6 that return the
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

		ret := f.fLocalsCache
		if ret.IsNULL() {
			ret = PyDict_New()
			f.fLocalsCache = ret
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
