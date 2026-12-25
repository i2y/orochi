// Translates Python/context.c and Python/clinic/context.c.h of CPython
// 3.15.3, with Include/cpython/context.h and Include/internal/pycore_context.h:
// contexts (contextvars.Context), context variables (ContextVar), their
// tokens (Token and Token.MISSING), the C API over them (PyContext_* and
// PyContextVar_*), and the context watchers.
//
// orochi: how this differs from CPython:
//   - CPython's tstate->context and tstate->context_ver, and
//     interp->context_watchers, interp->active_context_watchers and the
//     empty hamt (hamt.go), are the fields of _PyContextThreadState and
//     _PyContextInterpState, which ThreadState and Interpreter (pystate.go)
//     hold.
//   - The functions take the thread state, which C gets with
//     _PyThreadState_GET or _PyInterpreterState_GET, as their first
//     argument, and so does a watch callback.
//   - The free list of contexts, reference counting, the GC slots
//     (tp_traverse, tp_clear), the deallocators and the asserts are left
//     out. contextvar_new's PyObject_GC_Track, which tracks a variable only
//     when its name or default may be tracked, has no counterpart:
//     gc.is_tracked goes by the type (gcmodule.go).
//   - The types are static types, as in CPython. _PyContext_Init adds
//     Token.MISSING to the dict of Token: CPython's pycore_init_types calls
//     it for each interpreter, as each has its own dicts of the static
//     types; orochi's static types have one dict for all interpreters
//     (initStaticTypes, typeobject.go), so one call is enough.
//   - PyUnicodeWriter_Format, which unicode_format.go does not have, is
//     unicode_from_format writing to the writer, which is what it does.
//   - There is no _PyContext_Fini in CPython 3.15.3: PyThreadState_Clear
//     clears tstate->context and PyInterpreterState_Clear the watchers.

package vm

import (
	"unsafe"
)

/////////////////////////// Include/cpython/context.h

// The types of contexts, context variables and tokens.
var (
	PyContext_Type      TypeObject
	PyContextVar_Type   TypeObject
	PyContextToken_Type TypeObject
)

// PyContext is a context: CPython's struct _pycontextobject.
type PyContext struct {
	Object
	// ctxPrev is ctx_prev and ctx_entered: nil in a context that is not entered,
	// and else the context that was the current one before, or &noContext when
	// there was none. It can be the context itself: a thread has the one of its first
	// use without entering it.
	ctxPrev        *PyContext
	ctxVars        *PyHamtObject
	ctxWeakreflist *weakrefList
}

// noContext stands for no context in ctxPrev.
var noContext PyContext

// entered reports whether ctx is entered: C's ctx_entered.
func (ctx *PyContext) entered() bool { return ctx.ctxPrev != nil }

// previous returns the context that was the current one when ctx was entered, or
// nil: C's ctx_prev.
func (ctx *PyContext) previous() *PyContext {
	if ctx.ctxPrev == &noContext {
		return nil
	}
	return ctx.ctxPrev
}

// PyContextVar is a context variable: CPython's struct
// _pycontextvarobject (without Py_GIL_DISABLED).
type PyContextVar struct {
	Object
	varName        Value
	varDefault     Value
	varCached      Value
	varCachedTsid  uint64
	varCachedTsver uint64
	varHash        Py_hash_t
}

// PyContextToken is a token: CPython's struct _pycontexttokenobject.
type PyContextToken struct {
	Object
	tokCtx    *PyContext
	tokVar    *PyContextVar
	tokOldval Value
	tokUsed   int
}

func PyContext_CheckExact(o Value) bool      { return Py_IS_TYPE(o, &PyContext_Type) }
func PyContextVar_CheckExact(o Value) bool   { return Py_IS_TYPE(o, &PyContextVar_Type) }
func PyContextToken_CheckExact(o Value) bool { return Py_IS_TYPE(o, &PyContextToken_Type) }

// PyContextEvent is an event that the context watchers are told of.
type PyContextEvent int

const (
	/*
	 * The current context has switched to a different context.  The object
	 * passed to the watch callback is the now-current contextvars.Context
	 * object, or None if no context is current.
	 */
	Py_CONTEXT_SWITCHED PyContextEvent = 1
)

/*
 * Context object watcher callback function.  The object passed to the callback
 * is event-specific; see PyContextEvent for details.
 *
 * if the callback returns with an exception set, it must return -1. Otherwise
 * it should return 0
 */
type PyContext_WatchCallback func(ts *ThreadState, event PyContextEvent, ctx Value) int

/////////////////////////// Include/internal/pycore_context.h

// _PyContextTokenMissing is the struct of Token.MISSING.
type _PyContextTokenMissing struct {
	Object
}

// _PyContextTokenMissing_Type is the type of Token.MISSING.
var _PyContextTokenMissing_Type TypeObject

/////////////////////////// The fields of the thread state and the interpreter

// CONTEXT_MAX_WATCHERS is the number of context watchers of an interpreter
// (Include/internal/pycore_interp_structs.h).
const CONTEXT_MAX_WATCHERS = 8

// _PyContextThreadState holds the fields of CPython's PyThreadState
// (Include/cpython/pystate.h) that contexts use.
type _PyContextThreadState struct {
	// context is the current context (tstate->context): a Context, or
	// NULL while the thread state has none.
	context Value
	// contextVer counts the switches of the current context
	// (tstate->context_ver), which the cache of ContextVar.get checks.
	contextVer uint64
}

// _PyContextInterpState holds the fields of CPython's PyInterpreterState
// (Include/internal/pycore_interp_structs.h) that contexts and hamts use.
type _PyContextInterpState struct {
	contextWatchers [CONTEXT_MAX_WATCHERS]PyContext_WatchCallback
	// One bit is set for each non-NULL entry in context_watchers
	activeContextWatchers uint8
	// hamtEmpty is the empty hamt of the interpreter
	// (interp->static_objects.singletons.hamt_empty; see _empty_hamt in
	// hamt.go), nil until it is first needed.
	hamtEmpty *PyHamtObject
}

// contextThreadState returns the context state of ts: the address of its
// tstate->context and tstate->context_ver.
func contextThreadState(ts *ThreadState) *_PyContextThreadState {
	return &ts.contextState
}

// contextInterpState returns the context state of interp.
func contextInterpState(interp *Interpreter) *_PyContextInterpState {
	return &interp.contextState
}

/////////////////////////// Python/context.c

/*[clinic input]
module _contextvars
[clinic start generated code]*/

// ENSURE_Context reports whether o is a Context, raising TypeError if not.
func ENSURE_Context(ts *ThreadState, o Value) bool {
	if !PyContext_CheckExact(o) {
		PyErr_SetString(ts, PyExc_TypeError,
			"an instance of Context was expected")
		return false
	}
	return true
}

// ENSURE_ContextVar reports whether o is a ContextVar, raising TypeError
// if not.
func ENSURE_ContextVar(ts *ThreadState, o Value) bool {
	if !PyContextVar_CheckExact(o) {
		PyErr_SetString(ts, PyExc_TypeError,
			"an instance of ContextVar was expected")
		return false
	}
	return true
}

// ENSURE_ContextToken reports whether o is a Token, raising TypeError if
// not.
func ENSURE_ContextToken(ts *ThreadState, o Value) bool {
	if !PyContextToken_CheckExact(o) {
		PyErr_SetString(ts, PyExc_TypeError,
			"an instance of Token was expected")
		return false
	}
	return true
}

/////////////////////////// Context API

// _PyContext_NewHamtForTests returns an empty hamt:
// _testinternalcapi.hamt() used by tests.
func _PyContext_NewHamtForTests(ts *ThreadState) Value {
	return valueOf(_PyHamt_New(ts))
}

// PyContext_New returns a new empty context.
func PyContext_New(ts *ThreadState) Value {
	return valueOf(context_new_empty(ts))
}

// PyContext_Copy returns a copy of the context octx.
func PyContext_Copy(ts *ThreadState, octx Value) Value {
	if !ENSURE_Context(ts, octx) {
		return NULL
	}
	ctx := cast[PyContext](octx.O)
	return valueOf(context_new_from_vars(ctx.ctxVars))
}

// PyContext_CopyCurrent returns a copy of the current context.
func PyContext_CopyCurrent(ts *ThreadState) Value {
	ctx := context_get(ts)
	if ctx == nil {
		return NULL
	}

	return valueOf(context_new_from_vars(ctx.ctxVars))
}

func context_event_name(event PyContextEvent) string {
	switch event {
	case Py_CONTEXT_SWITCHED:
		return "Py_CONTEXT_SWITCHED"
	default:
		return "?"
	}
}

func notify_context_watchers(ts *ThreadState, event PyContextEvent, ctx Value) {
	if ctx.IsNULL() {
		// This will happen after exiting the last context in the stack, which
		// can occur if context_get was never called before entering a context
		// (e.g., called `contextvars.Context().run()` on a fresh thread, as
		// PyContext_Enter doesn't call context_get).
		ctx = Py_None
	}
	interp := contextInterpState(ts.interp)
	bits := interp.activeContextWatchers
	i := 0
	for bits != 0 {
		if bits&1 != 0 {
			cb := interp.contextWatchers[i]
			// A previous callback may have cleared this watcher.
			if cb != nil && cb(ts, event, ctx) < 0 {
				PyErr_FormatUnraisable(ts,
					"Exception ignored in %s watcher callback for %R",
					context_event_name(event), ctx)
			}
		}
		i++
		bits >>= 1
	}
}

// PyContext_AddWatcher registers a per-interpreter callback that will be
// invoked for context object enter/exit events.
//
// Returns a handle that may be passed to PyContext_ClearWatcher on
// success, or -1 and sets and error if no more handles are available.
func PyContext_AddWatcher(ts *ThreadState, callback PyContext_WatchCallback) int {
	interp := contextInterpState(ts.interp)

	for i := 0; i < CONTEXT_MAX_WATCHERS; i++ {
		if interp.contextWatchers[i] == nil {
			interp.contextWatchers[i] = callback
			interp.activeContextWatchers |= 1 << i
			return i
		}
	}

	PyErr_SetString(ts, PyExc_RuntimeError, "no more context watcher IDs available")
	return -1
}

// PyContext_ClearWatcher clears the watcher associated with the
// watcher_id handle.
//
// Returns 0 on success or -1 if no watcher exists for the provided id.
func PyContext_ClearWatcher(ts *ThreadState, watcher_id int) int {
	interp := contextInterpState(ts.interp)
	if watcher_id < 0 || watcher_id >= CONTEXT_MAX_WATCHERS {
		PyErr_Format(ts, PyExc_ValueError, "Invalid context watcher ID %d", watcher_id)
		return -1
	}
	if interp.contextWatchers[watcher_id] == nil {
		PyErr_Format(ts, PyExc_ValueError, "No context watcher set for ID %d", watcher_id)
		return -1
	}
	interp.contextWatchers[watcher_id] = nil
	interp.activeContextWatchers &^= 1 << watcher_id
	return 0
}

func context_switched(ts *ThreadState) {
	cts := contextThreadState(ts)
	cts.contextVer++
	// ts->context is used instead of context_get() because context_get() might
	// throw if ts->context is NULL.
	notify_context_watchers(ts, Py_CONTEXT_SWITCHED, cts.context)
}

func _PyContext_Enter(ts *ThreadState, octx Value) int {
	if !ENSURE_Context(ts, octx) {
		return -1
	}
	ctx := cast[PyContext](octx.O)

	if ctx.entered() {
		PyErr_Format(ts, PyExc_RuntimeError, // _PyErr_Format
			"cannot enter context: %R is already entered", octx)
		return -1
	}

	cts := contextThreadState(ts)
	if cts.context.IsNULL() {
		ctx.ctxPrev = &noContext
	} else {
		ctx.ctxPrev = cast[PyContext](cts.context.O) /* borrow */
	}

	cts.context = octx
	context_switched(ts)
	return 0
}

// PyContext_Enter makes the context octx the current context.
func PyContext_Enter(ts *ThreadState, octx Value) int {
	return _PyContext_Enter(ts, octx)
}

func _PyContext_Exit(ts *ThreadState, octx Value) int {
	if !ENSURE_Context(ts, octx) {
		return -1
	}
	ctx := cast[PyContext](octx.O)

	if !ctx.entered() {
		PyErr_Format(ts, PyExc_RuntimeError,
			"cannot exit context: %R has not been entered", octx)
		return -1
	}

	cts := contextThreadState(ts)
	if !Is(cts.context, octx) {
		/* Can only happen if someone misuses the C API */
		PyErr_SetString(ts, PyExc_RuntimeError,
			"cannot exit context: thread state references "+
				"a different context object")
		return -1
	}

	cts.context = valueOf(ctx.previous()) // Py_SETREF

	ctx.ctxPrev = nil
	context_switched(ts)
	return 0
}

// PyContext_Exit makes the context that was current before octx was
// entered the current context again.
func PyContext_Exit(ts *ThreadState, octx Value) int {
	return _PyContext_Exit(ts, octx)
}

// PyContextVar_New creates a new context variable. def can be NULL.
func PyContextVar_New(ts *ThreadState, name string, def Value) Value {
	pyname := PyUnicode_FromString(name)
	if pyname.IsNULL() {
		return NULL
	}
	var_ := contextvar_new(ts, pyname, def)
	return valueOf(var_)
}

// contextVarCached returns the value of the context variable ovar that the last
// PyContextVar_Get of the thread left in its cache, or NULL.
func contextVarCached(ts *ThreadState, ovar Value) Value {
	v := cast[PyContextVar](ovar.O)
	if cts := &ts.contextState; !cts.context.IsNULL() && v.varCachedTsid == ts.id && v.varCachedTsver == cts.contextVer {
		return v.varCached
	}
	return NULL
}

// PyContextVar_Get gets a value for the variable.
//
// Returns -1 if an error occurred during lookup.
//
// Returns 0 if value either was or was not found.
//
// If value was found, *value will point to it. If not, it will point to:
//   - default_value, if not NULL;
//   - the default value of "var", if not NULL;
//   - NULL.
func PyContextVar_Get(ts *ThreadState, ovar, def Value, val *Value) int {
	if !ENSURE_ContextVar(ts, ovar) {
		return -1
	}
	var_ := cast[PyContextVar](ovar.O)

	cts := contextThreadState(ts)
	var vars *PyHamtObject
	var found Value
	var res int
	if cts.context.IsNULL() {
		goto not_found
	}

	// #ifndef Py_GIL_DISABLED
	if !var_.varCached.IsNULL() &&
		var_.varCachedTsid == ts.id &&
		var_.varCachedTsver == cts.contextVer {
		*val = var_.varCached
		goto found
	}

	vars = cast[PyContext](cts.context.O).ctxVars

	res = _PyHamt_Find(ts, vars, ovar, &found)
	if res < 0 {
		goto error
	}
	if res == 1 {
		// #ifndef Py_GIL_DISABLED
		var_.varCached = found /* borrow */
		var_.varCachedTsid = ts.id
		var_.varCachedTsver = cts.contextVer

		*val = found
		goto found
	}

not_found:
	if def.IsNULL() {
		if !var_.varDefault.IsNULL() {
			*val = var_.varDefault
			goto found
		}

		*val = NULL
		goto found
	} else {
		*val = def
		goto found
	}

found:
	return 0

error:
	*val = NULL
	return -1
}

// PyContextVar_Set sets a new value for the variable. Returns NULL if an
// error occurs.
func PyContextVar_Set(ts *ThreadState, ovar, val Value) Value {
	if !ENSURE_ContextVar(ts, ovar) {
		return NULL
	}
	var_ := cast[PyContextVar](ovar.O)

	ctx := context_get(ts)
	if ctx == nil {
		return NULL
	}

	var old_val Value
	found := _PyHamt_Find(ts, ctx.ctxVars, ovar, &old_val)
	if found < 0 {
		return NULL
	}

	tok := token_new(ctx, var_, old_val)

	if contextvar_set(ts, var_, val) != 0 {
		return NULL
	}

	return valueOf(tok)
}

// PyContextVar_Reset resets a variable to its previous value. Returns 0 on
// success, -1 on error.
func PyContextVar_Reset(ts *ThreadState, ovar, otok Value) int {
	if !ENSURE_ContextVar(ts, ovar) {
		return -1
	}
	if !ENSURE_ContextToken(ts, otok) {
		return -1
	}
	var_ := cast[PyContextVar](ovar.O)
	tok := cast[PyContextToken](otok.O)

	if tok.tokUsed != 0 {
		PyErr_Format(ts, PyExc_RuntimeError,
			"%R has already been used once", otok)
		return -1
	}

	if var_ != tok.tokVar {
		PyErr_Format(ts, PyExc_ValueError,
			"%R was created by a different ContextVar", otok)
		return -1
	}

	ctx := context_get(ts)
	if ctx != tok.tokCtx {
		PyErr_Format(ts, PyExc_ValueError,
			"%R was created in a different Context", otok)
		return -1
	}

	tok.tokUsed = 1

	if tok.tokOldval.IsNULL() {
		return contextvar_del(ts, var_)
	} else {
		return contextvar_set(ts, var_, tok.tokOldval)
	}
}

/////////////////////////// PyContext

/*[clinic input]
class _contextvars.Context "PyContext *" "&PyContext_Type"
[clinic start generated code]*/

func _PyContext_CAST(op Value) *PyContext { return cast[PyContext](op.O) }

func _context_alloc() *PyContext {
	// orochi: no free list (_Py_FREELIST_POP).
	ctx := &PyContext{Object: Object{ObType: &PyContext_Type}}

	ctx.ctxVars = nil
	ctx.ctxPrev = nil
	ctx.ctxWeakreflist = nil

	return ctx
}

func context_new_empty(ts *ThreadState) *PyContext {
	ctx := _context_alloc()

	ctx.ctxVars = _PyHamt_New(ts)

	return ctx
}

func context_new_from_vars(vars *PyHamtObject) *PyContext {
	ctx := _context_alloc()

	ctx.ctxVars = vars

	return ctx
}

func context_get(ts *ThreadState) *PyContext {
	cts := contextThreadState(ts)
	current_ctx := cts.context
	if current_ctx.IsNULL() {
		ctx := context_new_empty(ts)
		if ctx == nil {
			return nil
		}
		current_ctx = valueOf(ctx)
		cts.context = current_ctx
	}
	return _PyContext_CAST(current_ctx)
}

func context_check_key_type(ts *ThreadState, key Value) int {
	if !PyContextVar_CheckExact(key) {
		// abort();
		PyErr_Format(ts, PyExc_TypeError,
			"a ContextVar key was expected, got %R", key)
		return -1
	}
	return 0
}

func context_tp_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	if PyTuple_GET_SIZE(args) != 0 || (kwds != nil && PyDict_GET_SIZE(kwds) != 0) { // PyTuple_Size, PyDict_Size
		PyErr_SetString(ts,
			PyExc_TypeError, "Context() does not accept any arguments")
		return NULL
	}
	return PyContext_New(ts)
}

func context_tp_iter(ts *ThreadState, op Value) Value {
	self := _PyContext_CAST(op)
	return _PyHamt_NewIterKeys(self.ctxVars)
}

func context_tp_richcompare(ts *ThreadState, v, w Value, op int) Value {
	if _Py_CheckVisit(ts) {
		return NULL
	}
	if !PyContext_CheckExact(v) || !PyContext_CheckExact(w) ||
		(op != Py_EQ && op != Py_NE) {
		return Py_NotImplemented
	}

	res := _PyHamt_Eq(ts,
		_PyContext_CAST(v).ctxVars, _PyContext_CAST(w).ctxVars)
	if res < 0 {
		return NULL
	}

	if op == Py_NE {
		res = b2i(res == 0)
	}

	if res != 0 {
		return Py_True
	} else {
		return Py_False
	}
}

func context_tp_len(ts *ThreadState, op Value) int {
	self := _PyContext_CAST(op)
	return _PyHamt_Len(self.ctxVars)
}

func context_tp_subscript(ts *ThreadState, op, key Value) Value {
	if context_check_key_type(ts, key) != 0 {
		return NULL
	}
	var val Value
	self := _PyContext_CAST(op)
	found := _PyHamt_Find(ts, self.ctxVars, key, &val)
	if found < 0 {
		return NULL
	}
	if found == 0 {
		PyErr_SetObject(ts, PyExc_KeyError, key)
		return NULL
	}
	return val
}

func context_tp_contains(ts *ThreadState, op, key Value) int {
	if context_check_key_type(ts, key) != 0 {
		return -1
	}
	var val Value
	self := _PyContext_CAST(op)
	return _PyHamt_Find(ts, self.ctxVars, key, &val)
}

/*[clinic input]
_contextvars.Context.get
    key: object
    default: object = None
    /

Return the value for `key` if `key` has the value in the context object.

If `key` does not exist, return `default`.  If `default` is not
given, return None.
[clinic start generated code]*/

func _contextvars_Context_get_impl(ts *ThreadState, self *PyContext, key, default_value Value) Value {
	if context_check_key_type(ts, key) != 0 {
		return NULL
	}

	var val Value
	found := _PyHamt_Find(ts, self.ctxVars, key, &val)
	if found < 0 {
		return NULL
	}
	if found == 0 {
		return default_value
	}
	return val
}

/*[clinic input]
_contextvars.Context.items

Return all variables and their values in the context object.

The result is returned as a list of 2-tuples (variable, value).
[clinic start generated code]*/

func _contextvars_Context_items_impl(ts *ThreadState, self *PyContext) Value {
	return _PyHamt_NewIterItems(self.ctxVars)
}

/*[clinic input]
_contextvars.Context.keys

Return a list of all variables in the context object.
[clinic start generated code]*/

func _contextvars_Context_keys_impl(ts *ThreadState, self *PyContext) Value {
	return _PyHamt_NewIterKeys(self.ctxVars)
}

/*[clinic input]
_contextvars.Context.values

Return a list of all variables' values in the context object.
[clinic start generated code]*/

func _contextvars_Context_values_impl(ts *ThreadState, self *PyContext) Value {
	return _PyHamt_NewIterValues(self.ctxVars)
}

/*[clinic input]
_contextvars.Context.copy

Return a shallow copy of the context object.
[clinic start generated code]*/

func _contextvars_Context_copy_impl(ts *ThreadState, self *PyContext) Value {
	return valueOf(context_new_from_vars(self.ctxVars))
}

func context_run(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}

	if nargs < 1 {
		PyErr_SetString(ts, PyExc_TypeError, // _PyErr_SetString
			"run() missing 1 required positional argument")
		return NULL
	}

	if _PyContext_Enter(ts, self) != 0 {
		return NULL
	}

	call_result := PyObject_Vectorcall( // _PyObject_VectorcallTstate
		ts, args[0], args[1:], kwnames)

	if _PyContext_Exit(ts, self) != 0 {
		return NULL
	}

	return call_result
}

/////////////////////////// Python/clinic/context.c.h: Context

const _contextvars_Context_get__doc__ = "get($self, key, default=None, /)\n" +
	"--\n" +
	"\n" +
	"Return the value for `key` if `key` has the value in the context object.\n" +
	"\n" +
	"If `key` does not exist, return `default`.  If `default` is not\n" +
	"given, return None."

func _contextvars_Context_get(ts *ThreadState, self Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var key Value
	default_value := Py_None

	if !_PyArg_CheckPositional(ts, "get", nargs, 1, 2) {
		goto exit
	}
	key = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	default_value = args[1]
skip_optional:
	return_value = _contextvars_Context_get_impl(ts, _PyContext_CAST(self), key, default_value)

exit:
	return return_value
}

const _contextvars_Context_items__doc__ = "items($self, /)\n" +
	"--\n" +
	"\n" +
	"Return all variables and their values in the context object.\n" +
	"\n" +
	"The result is returned as a list of 2-tuples (variable, value)."

func _contextvars_Context_items(ts *ThreadState, self Value) Value {
	return _contextvars_Context_items_impl(ts, _PyContext_CAST(self))
}

const _contextvars_Context_keys__doc__ = "keys($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a list of all variables in the context object."

func _contextvars_Context_keys(ts *ThreadState, self Value) Value {
	return _contextvars_Context_keys_impl(ts, _PyContext_CAST(self))
}

const _contextvars_Context_values__doc__ = "values($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a list of all variables' values in the context object."

func _contextvars_Context_values(ts *ThreadState, self Value) Value {
	return _contextvars_Context_values_impl(ts, _PyContext_CAST(self))
}

const _contextvars_Context_copy__doc__ = "copy($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a shallow copy of the context object."

func _contextvars_Context_copy(ts *ThreadState, self Value) Value {
	return _contextvars_Context_copy_impl(ts, _PyContext_CAST(self))
}

/////////////////////////// PyContext_Type

var PyContext_methods = []PyMethodDef{
	// _CONTEXTVARS_CONTEXT_GET_METHODDEF
	{MlName: "get", MlMeth: methFastcall(_contextvars_Context_get), MlFlags: METH_FASTCALL,
		MlDoc: _contextvars_Context_get__doc__},
	// _CONTEXTVARS_CONTEXT_ITEMS_METHODDEF
	{MlName: "items", MlMeth: methNoargs(_contextvars_Context_items), MlFlags: METH_NOARGS,
		MlDoc: _contextvars_Context_items__doc__},
	// _CONTEXTVARS_CONTEXT_KEYS_METHODDEF
	{MlName: "keys", MlMeth: methNoargs(_contextvars_Context_keys), MlFlags: METH_NOARGS,
		MlDoc: _contextvars_Context_keys__doc__},
	// _CONTEXTVARS_CONTEXT_VALUES_METHODDEF
	{MlName: "values", MlMeth: methNoargs(_contextvars_Context_values), MlFlags: METH_NOARGS,
		MlDoc: _contextvars_Context_values__doc__},
	// _CONTEXTVARS_CONTEXT_COPY_METHODDEF
	{MlName: "copy", MlMeth: methNoargs(_contextvars_Context_copy), MlFlags: METH_NOARGS,
		MlDoc: _contextvars_Context_copy__doc__},
	{MlName: "run", MlMeth: methFastcallKw(context_run), MlFlags: METH_FASTCALL | METH_KEYWORDS},
}

var PyContext_as_sequence = PySequenceMethods{
	SqContains: context_tp_contains,
}

var PyContext_as_mapping = PyMappingMethods{
	MpLength:    context_tp_len,
	MpSubscript: context_tp_subscript,
}

var context_slots = TypeSlots{
	PyMappingMethods:  PyContext_as_mapping,
	PySequenceMethods: PyContext_as_sequence,
}

func init() {
	PyContext_Type = TypeObject{
		TpName:           "_contextvars.Context",
		TpBasicsize:      48, // sizeof(PyContext)
		TpMethods:        PyContext_methods,
		TypeSlots:        &context_slots,
		TpIter:           context_tp_iter,
		TpGetattro:       PyObject_GenericGetAttr,
		TpFlags:          Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpRichcompare:    context_tp_richcompare,
		TpNew:            context_tp_new,
		TpWeaklistoffset: 32, // offsetof(PyContext, ctx_weakreflist)
		TpHash:           PyObject_HashNotImplemented,
		layout:           layoutOfWeak(0, func(c *PyContext) **weakrefList { return &c.ctxWeakreflist }),
	}
	registerStaticType(&PyContext_Type)
}

/////////////////////////// ContextVar

func contextvar_set(ts *ThreadState, var_ *PyContextVar, val Value) int {
	// #ifndef Py_GIL_DISABLED
	var_.varCached = NULL
	// orochi: PyThreadState *ts = _PyThreadState_GET() is the argument.

	ctx := context_get(ts)
	if ctx == nil {
		return -1
	}

	new_vars := _PyHamt_Assoc(ts,
		ctx.ctxVars, valueOf(var_), val)
	if new_vars == nil {
		return -1
	}

	ctx.ctxVars = new_vars // Py_SETREF

	// #ifndef Py_GIL_DISABLED
	var_.varCached = val /* borrow */
	var_.varCachedTsid = ts.id
	var_.varCachedTsver = contextThreadState(ts).contextVer
	return 0
}

func contextvar_del(ts *ThreadState, var_ *PyContextVar) int {
	// #ifndef Py_GIL_DISABLED
	var_.varCached = NULL

	ctx := context_get(ts)
	if ctx == nil {
		return -1
	}

	vars := ctx.ctxVars
	new_vars := _PyHamt_Without(ts, vars, valueOf(var_))
	if new_vars == nil {
		return -1
	}

	if vars == new_vars {
		PyErr_SetObject(ts, PyExc_LookupError, valueOf(var_))
		return -1
	}

	ctx.ctxVars = new_vars // Py_SETREF
	return 0
}

func contextvar_generate_hash(ts *ThreadState, addr unsafe.Pointer, name Value) Py_hash_t {
	/* Take hash of `name` and XOR it with the object's addr.

	   The structure of the tree is encoded in objects' hashes, which
	   means that sufficiently similar hashes would result in tall trees
	   with many Collision nodes.  Which would, in turn, result in slower
	   get and set operations.

	   The XORing helps to ensure that:

	   (1) sequentially allocated ContextVar objects have
	       different hashes;

	   (2) context variables with equal names have
	       different hashes.
	*/

	name_hash := PyObject_Hash(ts, name)
	if name_hash == -1 {
		return -1
	}

	res := _Py_HashPointer(addr) ^ name_hash // Py_HashPointer
	if res == -1 {
		return -2
	}
	return res
}

func contextvar_new(ts *ThreadState, name, def Value) *PyContextVar {
	if !PyUnicode_Check(name) {
		PyErr_SetString(ts, PyExc_TypeError,
			"context variable name must be a str")
		return nil
	}

	var_ := &PyContextVar{Object: Object{ObType: &PyContextVar_Type}}

	var_.varName = name
	var_.varDefault = def

	// #ifndef Py_GIL_DISABLED
	var_.varCached = NULL
	var_.varCachedTsid = 0
	var_.varCachedTsver = 0

	var_.varHash = contextvar_generate_hash(ts, unsafe.Pointer(var_), name)
	if var_.varHash == -1 {
		return nil
	}

	// orochi: the PyObject_GC_Track of a variable whose name or default
	// may be tracked has no counterpart (see the top of the file).
	return var_
}

/*[clinic input]
class _contextvars.ContextVar "PyContextVar *" "&PyContextVar_Type"
[clinic start generated code]*/

func _PyContextVar_CAST(op Value) *PyContextVar { return cast[PyContextVar](op.O) }

func contextvar_tp_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	kwlist := []string{"", "default"}
	var name Value
	var def Value

	if !PyArg_ParseTupleAndKeywords(ts,
		args, kwds, "O|$O:ContextVar", kwlist, &name, &def) {
		return NULL
	}

	return valueOf(contextvar_new(ts, name, def))
}

func contextvar_tp_hash(ts *ThreadState, op Value) Py_hash_t {
	self := _PyContextVar_CAST(op)
	return self.varHash
}

func contextvar_tp_repr(ts *ThreadState, op Value) Value {
	self := _PyContextVar_CAST(op)
	// Estimation based on the shortest name and default value,
	// but maximize the pointer size.
	// "<ContextVar name='a' at 0x1234567812345678>"
	// "<ContextVar name='a' default=1 at 0x1234567812345678>"
	estimate := 43
	if !self.varDefault.IsNULL() {
		estimate = 53
	}
	writer := PyUnicodeWriter_Create(ts, estimate)
	if writer == nil {
		return NULL
	}

	if PyUnicodeWriter_WriteASCII(ts, writer, "<ContextVar name=") < 0 {
		goto error
	}
	if PyUnicodeWriter_WriteRepr(ts, writer, self.varName) < 0 {
		goto error
	}

	if !self.varDefault.IsNULL() {
		if PyUnicodeWriter_WriteASCII(ts, writer, " default=") < 0 {
			goto error
		}
		if PyUnicodeWriter_WriteRepr(ts, writer, self.varDefault) < 0 {
			goto error
		}
	}

	// PyUnicodeWriter_Format(writer, " at %p>", self)
	if unicode_from_format(ts, writer, " at %p>", []any{op}) < 0 {
		goto error
	}
	return PyUnicodeWriter_Finish(ts, writer)

error:
	PyUnicodeWriter_Discard(writer)
	return NULL
}

/*[clinic input]
_contextvars.ContextVar.get
    default: object = NULL
    /

Return a value for the context variable for the current context.

If there is no value for the variable in the current context, the
method will:
 * return the value of the default argument of the method, if
   provided; or
 * return the default value for the context variable, if it was
   created with one; or
 * raise a LookupError.
[clinic start generated code]*/

func _contextvars_ContextVar_get_impl(ts *ThreadState, self *PyContextVar, default_value Value) Value {
	var val Value
	if PyContextVar_Get(ts, valueOf(self), default_value, &val) < 0 {
		return NULL
	}

	if val.IsNULL() {
		PyErr_SetObject(ts, PyExc_LookupError, valueOf(self))
		return NULL
	}

	return val
}

/*[clinic input]
_contextvars.ContextVar.set
    value: object
    /

Call to set a new value for the context variable in the current context.

The required value argument is the new value for the context
variable.

Returns a Token object that can be used to restore the variable to
its previous value via the `ContextVar.reset()` method.
[clinic start generated code]*/

func _contextvars_ContextVar_set_impl(ts *ThreadState, self *PyContextVar, value Value) Value {
	return PyContextVar_Set(ts, valueOf(self), value)
}

/*[clinic input]
_contextvars.ContextVar.reset
    token: object
    /

Reset the context variable.

The variable is reset to the value it had before the
`ContextVar.set()` that created the token was used.
[clinic start generated code]*/

func _contextvars_ContextVar_reset_impl(ts *ThreadState, self *PyContextVar, token Value) Value {
	if !PyContextToken_CheckExact(token) {
		PyErr_Format(ts, PyExc_TypeError,
			"expected an instance of Token, got %R", token)
		return NULL
	}

	if PyContextVar_Reset(ts, valueOf(self), token) != 0 {
		return NULL
	}

	return Py_None
}

/////////////////////////// Python/clinic/context.c.h: ContextVar

const _contextvars_ContextVar_get__doc__ = "get($self, default=<unrepresentable>, /)\n" +
	"--\n" +
	"\n" +
	"Return a value for the context variable for the current context.\n" +
	"\n" +
	"If there is no value for the variable in the current context, the\n" +
	"method will:\n" +
	" * return the value of the default argument of the method, if\n" +
	"   provided; or\n" +
	" * return the default value for the context variable, if it was\n" +
	"   created with one; or\n" +
	" * raise a LookupError."

func _contextvars_ContextVar_get(ts *ThreadState, self Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var default_value Value

	if !_PyArg_CheckPositional(ts, "get", nargs, 0, 1) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	default_value = args[0]
skip_optional:
	return_value = _contextvars_ContextVar_get_impl(ts, _PyContextVar_CAST(self), default_value)

exit:
	return return_value
}

const _contextvars_ContextVar_set__doc__ = "set($self, value, /)\n" +
	"--\n" +
	"\n" +
	"Call to set a new value for the context variable in the current context.\n" +
	"\n" +
	"The required value argument is the new value for the context\n" +
	"variable.\n" +
	"\n" +
	"Returns a Token object that can be used to restore the variable to\n" +
	"its previous value via the `ContextVar.reset()` method."

func _contextvars_ContextVar_set(ts *ThreadState, self, value Value) Value {
	return_value := _contextvars_ContextVar_set_impl(ts, _PyContextVar_CAST(self), value)

	return return_value
}

const _contextvars_ContextVar_reset__doc__ = "reset($self, token, /)\n" +
	"--\n" +
	"\n" +
	"Reset the context variable.\n" +
	"\n" +
	"The variable is reset to the value it had before the\n" +
	"`ContextVar.set()` that created the token was used."

func _contextvars_ContextVar_reset(ts *ThreadState, self, token Value) Value {
	return_value := _contextvars_ContextVar_reset_impl(ts, _PyContextVar_CAST(self), token)

	return return_value
}

/////////////////////////// PyContextVar_Type

var PyContextVar_members = []PyMemberDef{
	readonlyMember(objectMember("name", func(v *PyContextVar) *Value { return &v.varName }, "")),
}

var PyContextVar_methods = []PyMethodDef{
	// _CONTEXTVARS_CONTEXTVAR_GET_METHODDEF
	{MlName: "get", MlMeth: methFastcall(_contextvars_ContextVar_get), MlFlags: METH_FASTCALL,
		MlDoc: _contextvars_ContextVar_get__doc__},
	// _CONTEXTVARS_CONTEXTVAR_SET_METHODDEF
	{MlName: "set", MlMeth: methO(_contextvars_ContextVar_set), MlFlags: METH_O,
		MlDoc: _contextvars_ContextVar_set__doc__},
	// _CONTEXTVARS_CONTEXTVAR_RESET_METHODDEF
	{MlName: "reset", MlMeth: methO(_contextvars_ContextVar_reset), MlFlags: METH_O,
		MlDoc: _contextvars_ContextVar_reset__doc__},
	{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias),
		MlFlags: METH_O | METH_CLASS,
		MlDoc:   "ContextVars are generic over the type of their contained values"},
}

func init() {
	PyContextVar_Type = TypeObject{
		TpName:      "_contextvars.ContextVar",
		TpBasicsize: 64, // sizeof(PyContextVar)
		TpMethods:   PyContextVar_methods,
		TpMembers:   PyContextVar_members,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpNew:       contextvar_tp_new,
		TpHash:      contextvar_tp_hash,
		TpRepr:      contextvar_tp_repr,
		layout:      layoutOf[PyContextVar](0),
	}
	registerStaticType(&PyContextVar_Type)
}

/////////////////////////// Token

/*[clinic input]
class _contextvars.Token "PyContextToken *" "&PyContextToken_Type"
[clinic start generated code]*/

func _PyContextToken_CAST(op Value) *PyContextToken { return cast[PyContextToken](op.O) }

func token_tp_new(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	PyErr_SetString(ts, PyExc_RuntimeError,
		"Tokens can only be created by ContextVars")
	return NULL
}

func token_tp_repr(ts *ThreadState, op Value) Value {
	self := _PyContextToken_CAST(op)
	writer := PyUnicodeWriter_Create(ts, 0)
	if writer == nil {
		return NULL
	}
	if PyUnicodeWriter_WriteASCII(ts, writer, "<Token") < 0 {
		goto error
	}
	if self.tokUsed != 0 {
		if PyUnicodeWriter_WriteASCII(ts, writer, " used") < 0 {
			goto error
		}
	}
	if PyUnicodeWriter_WriteASCII(ts, writer, " var=") < 0 {
		goto error
	}
	if PyUnicodeWriter_WriteRepr(ts, writer, valueOf(self.tokVar)) < 0 {
		goto error
	}
	// PyUnicodeWriter_Format(writer, " at %p>", self)
	if unicode_from_format(ts, writer, " at %p>", []any{op}) < 0 {
		goto error
	}
	return PyUnicodeWriter_Finish(ts, writer)

error:
	PyUnicodeWriter_Discard(writer)
	return NULL
}

func token_get_var(ts *ThreadState, op Value, closure any) Value {
	self := _PyContextToken_CAST(op)
	return valueOf(self.tokVar)
}

func token_get_old_value(ts *ThreadState, op Value, closure any) Value {
	self := _PyContextToken_CAST(op)
	if self.tokOldval.IsNULL() {
		return get_token_missing()
	}

	return self.tokOldval
}

var PyContextTokenType_getsetlist = []PyGetSetDef{
	{Name: "var", Get: token_get_var},
	{Name: "old_value", Get: token_get_old_value},
}

/*[clinic input]
_contextvars.Token.__enter__ as token_enter

Enter into Token context manager.
[clinic start generated code]*/

func token_enter_impl(ts *ThreadState, self *PyContextToken) Value {
	return valueOf(self)
}

/*[clinic input]
_contextvars.Token.__exit__ as token_exit

    type: object
    val: object
    tb: object
    /

Exit from Token context manager, restore the linked ContextVar.
[clinic start generated code]*/

func token_exit_impl(ts *ThreadState, self *PyContextToken, typ, val, tb Value) Value {
	ret := PyContextVar_Reset(ts, valueOf(self.tokVar), valueOf(self))
	if ret < 0 {
		return NULL
	}
	return Py_None
}

/////////////////////////// Python/clinic/context.c.h: Token

const token_enter__doc__ = "__enter__($self, /)\n" +
	"--\n" +
	"\n" +
	"Enter into Token context manager."

func token_enter(ts *ThreadState, self Value) Value {
	return token_enter_impl(ts, _PyContextToken_CAST(self))
}

const token_exit__doc__ = "__exit__($self, type, val, tb, /)\n" +
	"--\n" +
	"\n" +
	"Exit from Token context manager, restore the linked ContextVar."

func token_exit(ts *ThreadState, self Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var typ, val, tb Value

	if !_PyArg_CheckPositional(ts, "__exit__", nargs, 3, 3) {
		goto exit
	}
	typ = args[0]
	val = args[1]
	tb = args[2]
	return_value = token_exit_impl(ts, _PyContextToken_CAST(self), typ, val, tb)

exit:
	return return_value
}

/////////////////////////// PyContextToken_Type

var PyContextTokenType_methods = []PyMethodDef{
	{MlName: "__class_getitem__", MlMeth: methO(Py_GenericAlias),
		MlFlags: METH_O | METH_CLASS,
		MlDoc:   "Tokens are generic over the same type as the ContextVar which created them."},
	// TOKEN_ENTER_METHODDEF
	{MlName: "__enter__", MlMeth: methNoargs(token_enter), MlFlags: METH_NOARGS,
		MlDoc: token_enter__doc__},
	// TOKEN_EXIT_METHODDEF
	{MlName: "__exit__", MlMeth: methFastcall(token_exit), MlFlags: METH_FASTCALL,
		MlDoc: token_exit__doc__},
}

func init() {
	PyContextToken_Type = TypeObject{
		TpName:      "_contextvars.Token",
		TpBasicsize: 48, // sizeof(PyContextToken)
		TpMethods:   PyContextTokenType_methods,
		TpGetset:    PyContextTokenType_getsetlist,
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC,
		TpNew:       token_tp_new,
		TpHash:      PyObject_HashNotImplemented,
		TpRepr:      token_tp_repr,
		layout:      layoutOf[PyContextToken](0),
	}
	registerStaticType(&PyContextToken_Type)
}

func token_new(ctx *PyContext, var_ *PyContextVar, val Value) *PyContextToken {
	tok := &PyContextToken{Object: Object{ObType: &PyContextToken_Type}}

	tok.tokCtx = ctx

	tok.tokVar = var_

	tok.tokOldval = val

	tok.tokUsed = 0

	return tok
}

/////////////////////////// Token.MISSING

func context_token_missing_tp_repr(ts *ThreadState, self Value) Value {
	return PyUnicode_FromString("<Token.MISSING>")
}

func init() {
	_PyContextTokenMissing_Type = TypeObject{
		TpName:      "Token.MISSING",
		TpBasicsize: 16, // sizeof(_PyContextTokenMissing)
		TpGetattro:  PyObject_GenericGetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT,
		TpRepr:      context_token_missing_tp_repr,
		layout:      layoutOf[_PyContextTokenMissing](0),
	}
	registerStaticType(&_PyContextTokenMissing_Type)
}

// context_token_missing is _Py_SINGLETON(context_token_missing):
// Token.MISSING.
var context_token_missing = _PyContextTokenMissing{Object: Object{ObType: &_PyContextTokenMissing_Type}}

func get_token_missing() Value {
	return valueOf(&context_token_missing)
}

///////////////////////////

// _PyContext_Init adds Token.MISSING to the Token type (see the top of the
// file for when it runs).
func _PyContext_Init(ts *ThreadState, interp *Interpreter) PyStatus {
	missing := get_token_missing()
	if PyDict_SetItemString(ts,
		_PyType_GetDict(ts, &PyContextToken_Type).value(), "MISSING", missing) < 0 {
		return _PyStatus_ERR("can't init context types")
	}

	return _PyStatus_OK()
}
