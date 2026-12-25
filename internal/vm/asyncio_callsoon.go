// The call_soon of asyncio's event loop.
//
// orochi: each step of a task and each callback of a future goes through the
// event loop: _asyncio, in C, calls loop.call_soon(), a method in Python that
// calls two others and makes a Handle, whose __init__ calls a fourth: a third
// of what a turn of a task costs. While these are asyncio's own functions,
// callSoonStock does what they do. It leaves the call to them when a program
// could see or has changed any of it:
//   - a trace or profile function or a tool of sys.monitoring is set, or work
//     waits for the evaluation loop (a signal, the budget of a Run), which the
//     call of a Python function sees to;
//   - the class of the loop, or the loop itself, has another call_soon,
//     _call_soon, _check_closed or get_debug, by a subclass, an assignment or
//     another __code__; events.Handle is another class, or has another
//     __init__, __new__, __setattr__ or __del__, or other slots; or base_events
//     has another module `events`;
//   - the loop is closed or in debug mode, where the checks and the
//     tracebacks of the handles are the methods' work;
//   - the queue is not a deque, or has a limit;
//   - the thread is so near its recursion limit that the methods could raise
//     RecursionError.
//
// The defaults of the functions do not matter: they get all of their arguments.
//
// The functions are asyncio's own when the hash of their code is the one below
// (AOTCodeHash), which a test compares with the standard library.

package vm

import (
	"encoding/hex"
	"reflect"
	"unsafe"
)

// callSoonFuncs are the functions that callSoonStock stands for, with the
// hashes of their code. The first four are methods of the loop.
var callSoonFuncs = [...]struct{ qualname, hash string }{
	{"BaseEventLoop.call_soon", "e1c209474d6811861b38e97b132b58410fbe42c5efad65d3b60b9eb19bd1efc9"},
	{"BaseEventLoop._call_soon", "69c0df95ceb5d415ce1853d44b3cb6891dd9f3bf1a0fec4859978f34fab062b5"},
	{"BaseEventLoop._check_closed", "cae33ddcfc1bd758ee8f54ebc7853e326d619204f612e4c0d8e6be8dab4d99ff"},
	{"BaseEventLoop.get_debug", "fcb0c83ee659d99b3ebf47c67bd3625993cd2c51445f23336979b57290f9d037"},
	{"Handle.__init__", "da04f4ab8e30857a72aabac90c58d6f83f8d367836e1be97cb883094c58c9377"},
}

// asyncioHandle is an instance of asyncio.events.Handle, with its slots in the
// same allocation.
type asyncioHandle struct {
	extended[Object]
	slots [callSoonSlots]Value
}

// The attributes of a Handle, in the order of callSoonCache.slot.
const (
	handleCallback = iota
	handleArgs
	handleCancelled
	handleLoop
	handleSourceTraceback
	handleRepr
	handleContext
	callSoonSlots
)

// callSoonCache is what callSoonStock knows about the loop that it saw last:
// a loop of the type with the version tag loopTag, whose attributes have the
// shape, calls funcs with codes and makes instances of handleType.
type callSoonCache struct {
	loopTag, handleTag uint32
	handleType         *TypeObject
	slot               [callSoonSlots]int

	funcs [len(callSoonFuncs)]*PyFunctionObject
	codes [len(callSoonFuncs)]*PyCodeObject

	// The indexes of the attributes of the loop in shapeValues.
	shape                *instanceShape
	closed, debug, ready int

	// The names `events` in the module of the loop and `Handle` in that.
	events, handle dictEntryHint

	// fills counts the searches, which callSoonFills bounds: a program whose
	// loops differ all the time calls the methods.
	fills int
}

const callSoonFills = 1000

// callSoonDepth is more than the frames that the methods need one in another.
const callSoonDepth = 8

// dictEntryHint is the entry of a name in the dict of a module.
type dictEntryHint struct {
	dict  *DictObject
	index int
	value Value
}

// find looks for name in d, and reports whether it has a value there.
func (h *dictEntryHint) find(d *DictObject, name *StrObject) bool {
	if d == nil || !DK_IS_UNICODE(d.maKeys) {
		return false
	}
	h.dict, h.index = d, unicodekeys_lookup_unicode(d.maKeys, name.value(), unicodeHash(name))
	if h.index < 0 {
		return false
	}
	h.value = DK_UNICODE_ENTRIES(d.maKeys)[h.index].meValue
	return !h.value.IsNULL()
}

// holds reports whether name still has the value that find found.
func (h *dictEntryHint) holds(name *StrObject) bool {
	dk := h.dict.maKeys
	if !DK_IS_UNICODE(dk) {
		return false
	}
	entries := DK_UNICODE_ENTRIES(dk)
	return h.index < len(entries) && Is(entries[h.index].meValue, h.value) && entries[h.index].meKey.O == name.value().O
}

// callSoonStock is loop.call_soon(function, arg, context=ctx), or without arg
// when that is NULL. It returns false, and has done nothing, when the method is
// to be called.
func callSoonStock(ts *ThreadState, state *asyncio_state, loop, function, arg, ctx Value) bool {
	if ts.entryBreaker() || !ts.traceObj.IsNULL() || !ts.profileObj.IsNULL() || ctx.IsNULL() || Is(ctx, Py_None) ||
		ts.pyRecursionRemaining < callSoonDepth {
		return false
	}
	c := &state.callSoon
	tag := Py_TYPE(loop).TpVersionTag
	if tag == 0 || tag != c.loopTag || c.handleType.TpVersionTag != c.handleTag ||
		!c.events.holds(_Py_ID.events) || !c.handle.holds(_Py_ID.Handle) {
		if !c.fill(ts, loop) {
			return false
		}
	}
	for i, f := range &c.funcs {
		if f.funcCode != c.codes[i] {
			c.loopTag = 0
			return false
		}
	}
	ext, ok := instanceShapeStorage(loop)
	if !ok || ext.shape != c.shape && !c.fillShape(ext) {
		return false
	}
	ready := ext.shapeValues[c.ready]
	if !Is(ext.shapeValues[c.closed], Py_False) || !Is(ext.shapeValues[c.debug], Py_False) ||
		!Py_IS_TYPE(ready, &deque_type) || dequeobject_CAST(ready).maxlen >= 0 {
		return false
	}

	args := tuple_get_empty().value()
	if !arg.IsNULL() {
		args = PyTuple_Pack(arg)
	}
	h := new(asyncioHandle)
	h.base.ObType = c.handleType
	h.ext.slots = h.slots[:]
	h.slots[c.slot[handleCallback]] = function
	h.slots[c.slot[handleArgs]] = args
	h.slots[c.slot[handleCancelled]] = Py_False
	h.slots[c.slot[handleLoop]] = loop
	h.slots[c.slot[handleSourceTraceback]] = Py_None
	h.slots[c.slot[handleRepr]] = Py_None
	h.slots[c.slot[handleContext]] = ctx
	deque_append_lock_held(ts, dequeobject_CAST(ready), valueOf(h), -1)
	return true
}

// fill looks at the class of loop, and reports whether its call_soon is that of
// asyncio. It runs no Python code but the __eq__ of a key in the dict of a class.
func (c *callSoonCache) fill(ts *ThreadState, loop Value) bool {
	c.loopTag = 0
	if c.fills >= callSoonFills {
		return false
	}
	c.fills++
	tp := Py_TYPE(loop)
	if !assign_version_tag(ts, tp) {
		return false
	}
	loopTag := tp.TpVersionTag
	if !isFunc(tp.TpGetattro, PyObject_GenericGetAttr) {
		return false
	}
	for _, name := range [...]*StrObject{_Py_ID._closed, _Py_ID._debug, _Py_ID._ready} {
		if !_PyType_Lookup(ts, tp, name).IsNULL() {
			return false // it can be a property
		}
	}
	names := [...]*StrObject{_Py_ID.call_soon, _Py_ID._call_soon, _Py_ID._check_closed, _Py_ID.get_debug}
	for i, name := range names {
		if !c.function(i, _PyType_Lookup(ts, tp, name)) {
			return false
		}
	}

	// events.Handle in the module of _call_soon.
	if !c.events.find(c.funcs[1].funcGlobals, _Py_ID.events) || !PyModule_CheckExact(c.events.value) ||
		!c.handle.find(asDict(PyModule_GetDict(ts, c.events.value)), _Py_ID.Handle) || !PyType_CheckExact(c.handle.value) {
		return false
	}
	handle := asType(c.handle.value)
	if !assign_version_tag(ts, handle) {
		return false
	}
	handleTag := handle.TpVersionTag
	if !isFunc(handle.TpNew, object_new) || !isFunc(handle.TpSetattro, PyObject_GenericSetAttr) || handle.TpFinalize != nil ||
		handle.TpFlags&Py_TPFLAGS_IS_ABSTRACT != 0 || !c.function(len(names), _PyType_Lookup(ts, handle, _Py_ID.__init__)) {
		return false
	}
	if l := handle.layout; l.extOffset != unsafe.Offsetof(extended[Object]{}.ext) || l.nslots != callSoonSlots || layoutHasManagedExtDict(l) ||
		l.goType != reflect.TypeFor[extended[Object]]() {
		return false
	}
	for i, name := range [...]*StrObject{handleCallback: _Py_ID._callback, handleArgs: _Py_ID._args, handleCancelled: _Py_ID._cancelled,
		handleLoop: _Py_ID._loop, handleSourceTraceback: _Py_ID._source_traceback, handleRepr: _Py_ID._repr, handleContext: _Py_ID._context} {
		descr := _PyType_Lookup(ts, handle, name)
		if descr.IsNULL() || !Py_IS_TYPE(descr, &PyMemberDescr_Type) {
			return false
		}
		member := cast[PyMemberDescrObject](descr.O)
		if !member.dMember.ObjectSlot || member.dMember.SlotIndex < 0 || member.dMember.SlotIndex >= callSoonSlots || member.dType != handle {
			return false
		}
		c.slot[i] = member.dMember.SlotIndex
	}
	if tp.TpVersionTag != loopTag || handle.TpVersionTag != handleTag {
		return false // the __eq__ of a key has modified a class during a lookup
	}
	c.handleType, c.handleTag, c.loopTag = handle, handleTag, loopTag
	return true
}

// function notes that f, what a class has for the name of callSoonFuncs[i],
// is that function, or returns false.
func (c *callSoonCache) function(i int, f Value) bool {
	if f.IsNULL() || !PyFunction_Check(f) {
		return false
	}
	fn := asFunction(f)
	if fn.funcCode != c.codes[i] {
		if fn.funcCode.coQualname.goString() != callSoonFuncs[i].qualname {
			return false
		}
		sum, ok := AOTCodeHash(fn.funcCode)
		if !ok || hex.EncodeToString(sum[:]) != callSoonFuncs[i].hash {
			return false
		}
		c.codes[i] = fn.funcCode
	}
	c.funcs[i] = fn
	return true
}

// fillShape finds the attributes of a loop in its shape, and reports whether it
// has them and none that hides a method.
func (c *callSoonCache) fillShape(ext *instExt) bool {
	c.shape = nil
	for _, name := range [...]*StrObject{_Py_ID.call_soon, _Py_ID._call_soon, _Py_ID._check_closed, _Py_ID.get_debug} {
		if _, _, found := shapeLookupSlot(ext, name); found {
			return false
		}
	}
	for _, a := range [...]struct {
		name  *StrObject
		index *int
	}{{_Py_ID._closed, &c.closed}, {_Py_ID._debug, &c.debug}, {_Py_ID._ready, &c.ready}} {
		_, index, found := shapeLookupSlot(ext, a.name)
		if !found {
			return false
		}
		*a.index = index
	}
	c.shape = ext.shape
	return true
}
