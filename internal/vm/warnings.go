// Translates Python/_warnings.c and Python/clinic/_warnings.c.h of CPython
// 3.14.6: the warnings machinery in C. It decides what becomes of a
// warning (the filters, the registries of the warnings already shown, the
// "error" action that raises it), shows it with warnings._showwarnmsg, or
// itself when the warnings module of the standard library is not there,
// and it is the _warnings module, whose warn and warn_explicit the
// warnings module uses in place of its own.
//
// orochi: left out are Py_DEBUG's init_filters (an empty list) and the
// asserts.
//
// The file also translates, after the module, PyThreadState_GetFrame of
// Python/pystate.c, which _warnings.c calls and the package does not have
// yet (see the note there).

package vm

import (
	"maps"
	"strconv"
	"weak"
)

// warnings_MODULE_NAME is MODULE_NAME.
const warnings_MODULE_NAME = "_warnings"

const warnings__doc__ = warnings_MODULE_NAME + " provides basic warning filtering support.\n" +
	"It is a helper module to speed up interpreter start-up."

/*************************************************************************/

// WarningsState is the warnings state of an interpreter (its warnings
// field): CPython's struct _warnings_runtime_state of
// Include/internal/pycore_interp_structs.h.
type WarningsState struct {
	/* Both 'filters' and 'onceregistry' can be set in warnings.py;
	   get_warnings_attr() will reset these variables accordingly. */
	filters        Value /* List */
	onceRegistry   Value /* Dict */
	defaultAction  Value /* String */
	lock           _PyRecursiveMutex
	filtersVersion int64
	context        Value
	// orochi: lateRegistries holds the registries of late warnings by the
	// globals that they stand for, and lateSwept is how many there were after
	// those of dead globals had been taken out last (lateRegistry).
	lateRegistries map[weak.Pointer[DictObject]]*DictObject
	lateSwept      int
}

// check_interp raises RuntimeError when there is no interpreter.
func check_interp(ts *ThreadState, interp *Interpreter) int {
	if interp == nil {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"warnings_get_state: could not identify "+
				"current interpreter")
		return 0
	}
	return 1
}

// get_current_interp returns the interpreter of ts. orochi: C's
// _PyInterpreterState_GET() is the interpreter of the current thread
// state, which every function here is given.
func get_current_interp(ts *ThreadState) *Interpreter {
	interp := ts.interp
	if check_interp(ts, interp) != 0 {
		return interp
	}
	return nil
}

// get_current_tstate returns ts. orochi: C's _PyThreadState_GET() is the
// thread state every function here is given, which is never NULL.
func get_current_tstate(ts *ThreadState) *ThreadState {
	tstate := ts
	if check_interp(ts, tstate.interp) != 0 {
		return tstate
	}
	return nil
}

/* Given a module object, get its per-module state. */
func warnings_get_state(interp *Interpreter) *WarningsState {
	return &interp.warnings
}

/* Clear the given warnings module state. */
func warnings_clear_state(st *WarningsState) {
	st.filters = NULL
	st.onceRegistry = NULL
	st.defaultAction = NULL
	st.context = NULL
	st.lateRegistries, st.lateSwept = nil, 0
}

// lateWarning reports whether f, the frame that a warning is about (nil: none), is
// one of the code that a finalizer or a callback of a weak reference has
// interrupted, and not a frame of its own.
func lateWarning(ts *ThreadState, f *PyFrameObject) bool {
	if ts.lateFrame == nil {
		return false
	}
	for frame := ts.currentFrame; frame != nil && frame != ts.lateFrame; frame = frame.previous {
		if f != nil && frame == f.fFrame {
			return false
		}
	}
	return true
}

// maxLateRegistries is how many globals that are still alive can have a registry of
// late warnings.
const maxLateRegistries = 256

// lateRegistry returns the registry of late warnings about code with these globals,
// which have no registry. CPython finalizes most objects where the program drops
// them, and makes the registry in the globals of that code. orochi finalizes them
// when Go's collector has found them, in whatever code runs then, which may just go
// through these globals: a new name in them would end its loop with a RuntimeError.
// So the registry is kept here until a warning that is not late comes
// (takeLateRegistry), or until the globals are dead. When too many are alive, all go,
// and a warning can be shown once more: a registry holds the category of its
// warnings, which can be a class that keeps the globals alive in turn.
func (st *WarningsState) lateRegistry(globals *DictObject) Value {
	key := weak.Make(globals)
	registry := st.lateRegistries[key]
	if registry != nil {
		return registry.value()
	}
	if len(st.lateRegistries) >= 2*st.lateSwept+16 {
		maps.DeleteFunc(st.lateRegistries, func(key weak.Pointer[DictObject], _ *DictObject) bool { return key.Value() == nil })
		if len(st.lateRegistries) >= maxLateRegistries {
			clear(st.lateRegistries)
		}
		st.lateSwept = len(st.lateRegistries)
	}
	if st.lateRegistries == nil {
		st.lateRegistries = map[weak.Pointer[DictObject]]*DictObject{}
	}
	registry = asDict(PyDict_New())
	st.lateRegistries[key] = registry
	return registry.value()
}

// takeLateRegistry returns the registry of late warnings about code with these
// globals, for the globals themselves, or a new one.
func (st *WarningsState) takeLateRegistry(globals *DictObject) Value {
	if len(st.lateRegistries) != 0 {
		key := weak.Make(globals)
		if registry := st.lateRegistries[key]; registry != nil {
			delete(st.lateRegistries, key)
			return registry.value()
		}
	}
	return PyDict_New()
}

// create_filter returns the filter (action_str, None, category, modname,
// 0). orochi: modname "" stands for C's NULL, which no filter of
// init_filters has as its module name otherwise.
func create_filter(ts *ThreadState, category, action_str Value, modname string) Value {
	var modname_obj Value

	/* Default to "no module name" for initial filter set */
	if modname != "" {
		modname_obj = PyUnicode_InternFromString(ts, modname).value()
	} else {
		modname_obj = Py_None
	}

	/* This assumes the line number is zero for now. */
	filter := PyTuple_Pack(action_str, Py_None,
		category, modname_obj, _PyLong_GetZero())
	return filter
}

// init_filters returns the filters that a release build starts with.
func init_filters(ts *ThreadState, interp *Interpreter) Value {
	/* Other builds ignore a number of warning categories by default */
	filters := PyList_New(5)

	pos := 0 /* Post-incremented in each use. */
	ADD := func(TYPE *TypeObject, ACTION string, MODNAME string) {
		filters.ObItem[pos] = create_filter(ts, typeValue(TYPE), internedValue(ts, ACTION), MODNAME)
		pos++
	}
	ADD(PyExc_DeprecationWarning, "default", "__main__")
	ADD(PyExc_DeprecationWarning, "ignore", "")
	ADD(PyExc_PendingDeprecationWarning, "ignore", "")
	ADD(PyExc_ImportWarning, "ignore", "")
	ADD(PyExc_ResourceWarning, "ignore", "")

	for x := 0; x < pos; x++ {
		if filters.ObItem[x].IsNULL() {
			return NULL
		}
	}
	return filters.value()
}

/* Initialize the given warnings module state. */
// orochi: it takes the thread state of the interpreter (C: the
// interpreter), which interning the module name of a filter needs.
func _PyWarnings_InitState(ts *ThreadState) int {
	interp := ts.interp
	st := &interp.warnings

	if st.filters.IsNULL() {
		st.filters = init_filters(ts, interp)
		if st.filters.IsNULL() {
			return -1
		}
	}

	if st.onceRegistry.IsNULL() {
		st.onceRegistry = PyDict_New()
	}

	if st.defaultAction.IsNULL() {
		st.defaultAction = PyUnicode_FromString("default")
	}

	if st.context.IsNULL() {
		st.context = PyContextVar_New(ts, "_warnings_context", NULL)
		if st.context.IsNULL() {
			return -1
		}
	}

	st.filtersVersion = 0
	return 0
}

/*************************************************************************/

// check_matched reports whether the message or module part obj of a filter
// matches arg: 1 or 0, or -1 with an exception set.
func check_matched(ts *ThreadState, interp *Interpreter, obj, arg Value) int {
	var result Value
	var rc int

	/* A 'None' filter always matches */
	if Is(obj, Py_None) {
		return 1
	}

	/* An internal plain text default filter must match exactly */
	if PyUnicode_CheckExact(obj) {
		cmp_result := PyUnicode_Compare(ts, obj, arg)
		if cmp_result == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}
		return b2i(cmp_result == 0)
	}

	/* Otherwise assume a regex filter and call its match() method */
	result = PyObject_CallMethodOneArg(ts, obj, _Py_ID.match.value(), arg)
	if result.IsNULL() {
		return -1
	}

	rc = PyObject_IsTrue(ts, result)
	return rc
}

// GET_WARNINGS_ATTR is get_warnings_attr of the attribute named ATTR.
func GET_WARNINGS_ATTR(ts *ThreadState, interp *Interpreter, ATTR string, try_import bool) Value {
	return get_warnings_attr(ts, interp, internedValue(ts, ATTR), try_import)
}

/*
Returns a new reference.
A NULL return value can mean false or an error.
*/
func get_warnings_attr(ts *ThreadState, interp *Interpreter, attr Value, try_import bool) Value {
	var warnings_module, obj Value

	/* don't try to import after the start of the Python finallization */
	// orochi: nor in an interpreter without importlib, such as
	// newInterpreter's (testing_test.go) for tests, whose import of a module
	// that is not in sys.modules raises SystemError (see import.go): there
	// warnings is only looked up in sys.modules, as below, as if the
	// import had raised ImportError, after which CPython falls back to the
	// C implementation. That leaves out only the call of
	// builtins.__import__, whose result PyImport_Import does not use.
	if try_import && !_Py_IsInterpreterFinalizing(interp) && !interp.importlib.IsNULL() {
		warnings_module = PyImport_Import(ts, _Py_ID.warnings.value())
		if warnings_module.IsNULL() {
			/* Fallback to the C implementation if we cannot get
			   the Python implementation */
			if PyErr_ExceptionMatches(ts, PyExc_ImportError) {
				PyErr_Clear(ts)
			}
			return NULL
		}
	} else {
		/* if we're so late into Python finalization that the module dict is
		   gone, then we can't even use PyImport_GetModule without triggering
		   an interpreter abort.
		*/
		if _PyImport_GetModules(interp).IsNULL() {
			return NULL
		}
		warnings_module = PyImport_GetModule(ts, _Py_ID.warnings.value())
		if warnings_module.IsNULL() {
			return NULL
		}
	}

	PyObject_GetOptionalAttr(ts, warnings_module, attr, &obj)
	return obj
}

// warnings_lock locks the warnings lock of interp for the thread ts and
// returns 0. orochi: or -1, with the interrupt of the Run of ts raised, when
// its cancellation ends the wait for a thread that holds the lock.
func warnings_lock(ts *ThreadState, interp *Interpreter) int {
	st := warnings_get_state(interp)
	return _PyRecursiveMutex_LockCancel(ts, &st.lock, _PY_LOCK_CANCEL)
}

// warnings_unlock unlocks the warnings lock of interp, returning -1 when
// the thread ts does not hold it.
func warnings_unlock(ts *ThreadState, interp *Interpreter) int {
	st := warnings_get_state(interp)
	return _PyRecursiveMutex_TryUnlock(ts, &st.lock)
}

// warnings_lock_held reports whether a thread holds the warnings lock.
func warnings_lock_held(st *WarningsState) bool {
	return PyMutex_IsLocked(&st.lock.mutex)
}

// get_warnings_context returns the value of the context variable
// _warnings_context, or None when it is unset.
func get_warnings_context(ts *ThreadState, interp *Interpreter) Value {
	st := warnings_get_state(interp)
	var ctx Value
	if PyContextVar_Get(ts, st.context, NULL, &ctx) < 0 {
		return NULL
	}
	if ctx.IsNULL() {
		return Py_None
	}
	return ctx
}

// get_warnings_context_filters returns the _filters list of the warnings
// context, or None when there is no context.
func get_warnings_context_filters(ts *ThreadState, interp *Interpreter) Value {
	ctx := get_warnings_context(ts, interp)
	if ctx.IsNULL() {
		return NULL
	}
	if Is(ctx, Py_None) {
		return Py_None
	}
	context_filters := PyObject_GetAttr(ts, ctx, _Py_ID._filters.value())
	if context_filters.IsNULL() {
		return NULL
	}
	if !PyList_Check(context_filters) {
		PyErr_SetString(ts, PyExc_ValueError,
			"_filters of warnings._warnings_context must be a list")
		return NULL
	}
	return context_filters
}

// Returns a borrowed reference to the list.
func get_warnings_filters(ts *ThreadState, interp *Interpreter) Value {
	st := warnings_get_state(interp)
	warnings_filters := GET_WARNINGS_ATTR(ts, interp, "filters", false)
	if warnings_filters.IsNULL() {
		if PyErr_Occurred(ts) != nil {
			return NULL
		}
	} else {
		st.filters = warnings_filters
	}

	filters := st.filters
	if filters.IsNULL() || !PyList_Check(filters) {
		PyErr_SetString(ts, PyExc_ValueError,
			warnings_MODULE_NAME+".filters must be a list")
		return NULL
	}
	return filters
}

const warnings_acquire_lock__doc__ = "_acquire_lock($module, /)\n" +
	"--\n" +
	"\n"

// warnings_acquire_lock is _warnings._acquire_lock() (clinic/_warnings.c.h).
func warnings_acquire_lock(ts *ThreadState, module Value) Value {
	return warnings_acquire_lock_impl(ts, module)
}

func warnings_acquire_lock_impl(ts *ThreadState, module Value) Value {
	interp := get_current_interp(ts)
	if interp == nil {
		return NULL
	}
	if warnings_lock(ts, interp) < 0 {
		return NULL
	}
	return Py_None
}

const warnings_release_lock__doc__ = "_release_lock($module, /)\n" +
	"--\n" +
	"\n"

// warnings_release_lock is _warnings._release_lock() (clinic/_warnings.c.h).
func warnings_release_lock(ts *ThreadState, module Value) Value {
	return warnings_release_lock_impl(ts, module)
}

func warnings_release_lock_impl(ts *ThreadState, module Value) Value {
	interp := get_current_interp(ts)
	if interp == nil {
		return NULL
	}
	if warnings_unlock(ts, interp) < 0 {
		PyErr_SetString(ts, PyExc_RuntimeError, "cannot release un-acquired lock")
		return NULL
	}
	return Py_None
}

// get_once_registry returns the registry of the "once" action:
// warnings.onceregistry, else the interpreter's.
func get_once_registry(ts *ThreadState, interp *Interpreter) Value {
	st := warnings_get_state(interp)

	registry := GET_WARNINGS_ATTR(ts, interp, "onceregistry", false)
	if registry.IsNULL() {
		if PyErr_Occurred(ts) != nil {
			return NULL
		}
		return st.onceRegistry
	}
	if !PyDict_Check(registry) {
		PyErr_Format(ts, PyExc_TypeError,
			warnings_MODULE_NAME+".onceregistry must be a dict, "+
				"not '%.200s'",
			Py_TYPE(registry).TpName)
		return NULL
	}
	st.onceRegistry = registry
	return registry
}

// get_default_action returns the action of a warning that no filter
// matches: warnings.defaultaction, else the interpreter's.
func get_default_action(ts *ThreadState, interp *Interpreter) Value {
	st := warnings_get_state(interp)

	default_action := GET_WARNINGS_ATTR(ts, interp, "defaultaction", false)
	if default_action.IsNULL() {
		if PyErr_Occurred(ts) != nil {
			return NULL
		}
		return st.defaultAction
	}
	if !PyUnicode_Check(default_action) {
		PyErr_Format(ts, PyExc_TypeError,
			warnings_MODULE_NAME+".defaultaction must be a string, "+
				"not '%.200s'",
			Py_TYPE(default_action).TpName)
		return NULL
	}
	st.defaultAction = default_action
	return default_action
}

/* Search filters list of match, returns false on error.  If no match
 * then 'matched_action' is NULL.  */
func filter_search(ts *ThreadState, interp *Interpreter, category,
	text Value, lineno int,
	module Value, list_name string, filters Value,
	item, matched_action *Value) bool {
	result := true
	*matched_action = NULL
	/* Avoid the filters list changing while we iterate over it. */
	// orochi: Py_BEGIN_CRITICAL_SECTION(filters) disappears (no free
	// threading). The list is read anew at each step, as code that a step
	// calls may change it.
	for i := 0; i < PyList_GET_SIZE(asList(filters)); i++ {
		var tmp_item, action, msg, cat, mod, ln_obj Value
		var ln int
		var is_subclass, good_msg, good_mod int

		tmp_item = asList(filters).ObItem[i]
		if !PyTuple_Check(tmp_item) || PyTuple_GET_SIZE(asTuple(tmp_item)) != 5 {
			PyErr_Format(ts, PyExc_ValueError,
				"warnings.%s item %zd isn't a 5-tuple", list_name, i)
			result = false
			break
		}

		/* Python code: action, msg, cat, mod, ln = item */
		action = PyTuple_GET_ITEM(asTuple(tmp_item), 0)
		msg = PyTuple_GET_ITEM(asTuple(tmp_item), 1)
		cat = PyTuple_GET_ITEM(asTuple(tmp_item), 2)
		mod = PyTuple_GET_ITEM(asTuple(tmp_item), 3)
		ln_obj = PyTuple_GET_ITEM(asTuple(tmp_item), 4)

		if !PyUnicode_Check(action) {
			PyErr_Format(ts, PyExc_TypeError,
				"action must be a string, not '%.200s'",
				Py_TYPE(action).TpName)
			result = false
			break
		}

		good_msg = check_matched(ts, interp, msg, text)
		if good_msg == -1 {
			result = false
			break
		}

		good_mod = check_matched(ts, interp, mod, module)
		if good_mod == -1 {
			result = false
			break
		}

		is_subclass = PyObject_IsSubclass(ts, category, cat)
		if is_subclass == -1 {
			result = false
			break
		}

		ln = PyLong_AsSsize_t(ts, ln_obj)
		if ln == -1 && PyErr_Occurred(ts) != nil {
			result = false
			break
		}

		if good_msg != 0 && is_subclass != 0 && good_mod != 0 && (ln == 0 || lineno == ln) {
			*item = tmp_item
			*matched_action = action
			result = true
			break
		}
	}
	return result
}

/* The item is a new reference. */
func get_filter(ts *ThreadState, interp *Interpreter, category,
	text Value, lineno int,
	module Value, item *Value) Value {
	/* check _warning_context _filters list */
	context_filters := get_warnings_context_filters(ts, interp)
	if context_filters.IsNULL() {
		return NULL
	}
	use_global_filters := false
	if Is(context_filters, Py_None) {
		use_global_filters = true
	} else {
		var context_action Value
		if !filter_search(ts, interp, category, text, lineno, module, "_warnings_context _filters",
			context_filters, item, &context_action) {
			return NULL
		}
		if !context_action.IsNULL() {
			return context_action
		}
	}

	var action Value

	if use_global_filters {
		/* check warnings.filters list */
		filters := get_warnings_filters(ts, interp)
		if filters.IsNULL() {
			return NULL
		}
		if !filter_search(ts, interp, category, text, lineno, module, "filters",
			filters, item, &action) {
			return NULL
		}
		if !action.IsNULL() {
			return action
		}
	}

	action = get_default_action(ts, interp)
	if !action.IsNULL() {
		*item = Py_None
		return action
	}

	return NULL
}

// already_warned reports whether registry has key, a warning already
// shown: 1 or 0, or -1 with an exception set. A registry made under other
// filters is cleared first. With should_set, a key that is not there is
// added.
func already_warned(ts *ThreadState, interp *Interpreter, registry, key Value,
	should_set bool) int {
	var already_warned Value

	if key.IsNULL() {
		return -1
	}

	st := warnings_get_state(interp)

	var version_obj Value
	if PyDict_GetItemRef(ts, registry, _Py_ID.version.value(), &version_obj) < 0 {
		return -1
	}
	should_update_version := version_obj.IsNULL() ||
		!PyLong_CheckExact(version_obj) ||
		PyLong_AsLong(ts, version_obj) != st.filtersVersion
	if should_update_version {
		PyDict_Clear(registry)
		version_obj = PyLong_FromLong(st.filtersVersion)
		if PyDict_SetItem(ts, registry, _Py_ID.version.value(), version_obj) < 0 {
			return -1
		}
	} else {
		if PyDict_GetItemRef(ts, registry, key, &already_warned) < 0 {
			return -1
		}
		if !already_warned.IsNULL() {
			rc := PyObject_IsTrue(ts, already_warned)
			if rc != 0 {
				return rc
			}
		}
	}

	/* This warning wasn't found in the registry, set it. */
	if should_set {
		return PyDict_SetItem(ts, registry, key, Py_True)
	}
	return 0
}

/* New reference. */
func normalize_module(ts *ThreadState, filename Value) Value {
	var module Value
	var kind int
	var data string
	var length int

	// orochi: PyUnicode_GetLength(filename), which raises TypeError for a
	// filename that is not a str.
	if !PyUnicode_Check(filename) {
		PyErr_BadArgument(ts)
		return NULL
	}
	length = PyUnicode_GET_LENGTH(asStr(filename))

	if length == 0 {
		return PyUnicode_FromString("<unknown>")
	}

	kind = PyUnicode_KIND(asStr(filename))
	data = asStr(filename).data

	/* if filename.endswith(".py"): */
	if length >= 3 &&
		PyUnicode_READ(kind, data, length-3) == '.' &&
		PyUnicode_READ(kind, data, length-2) == 'p' &&
		PyUnicode_READ(kind, data, length-1) == 'y' {
		module = PyUnicode_Substring(asStr(filename), 0, length-3).value()
	} else {
		module = filename
	}
	return module
}

// update_registry records (text, category), or (text, category, 0) with
// add_zero, in registry; it returns 1 when it was there already.
func update_registry(ts *ThreadState, interp *Interpreter, registry, text,
	category Value, add_zero bool) int {
	var altkey Value
	var rc int

	if add_zero {
		altkey = PyTuple_Pack(text, category, _PyLong_GetZero())
	} else {
		altkey = PyTuple_Pack(text, category)
	}

	rc = already_warned(ts, interp, registry, altkey, true)
	return rc
}

// show_warning writes the warning to sys.stderr itself, when the warnings
// module cannot show it.
func show_warning(ts *ThreadState, filename Value, lineno int,
	text, category, sourceline Value) {
	var f_stderr Value
	var name Value
	var lineno_str string

	lineno_str = ":" + strconv.Itoa(lineno) + ": "

	name = PyObject_GetAttr(ts, category, _Py_ID.__name__.value())
	if name.IsNULL() {
		goto error
	}

	if _PySys_GetOptionalAttr(ts, _Py_ID.stderr.value(), &f_stderr) <= 0 {
		writeStderr("lost sys.stderr\n")
		goto error
	}

	/* Print "filename:lineno: category: text\n" */
	if PyFile_WriteObject(ts, filename, f_stderr, Py_PRINT_RAW) < 0 {
		goto error
	}
	if PyFile_WriteString(ts, lineno_str, f_stderr) < 0 {
		goto error
	}
	if PyFile_WriteObject(ts, name, f_stderr, Py_PRINT_RAW) < 0 {
		goto error
	}
	if PyFile_WriteString(ts, ": ", f_stderr) < 0 {
		goto error
	}
	if PyFile_WriteObject(ts, text, f_stderr, Py_PRINT_RAW) < 0 {
		goto error
	}
	if PyFile_WriteString(ts, "\n", f_stderr) < 0 {
		goto error
	}

	/* Print "  source_line\n" */
	if !sourceline.IsNULL() {
		var kind int
		var data string
		var i, length int
		var ch rune
		var truncated *StrObject

		kind = PyUnicode_KIND(asStr(sourceline))
		data = asStr(sourceline).data
		length = PyUnicode_GET_LENGTH(asStr(sourceline))
		for i = 0; i < length; i++ {
			ch = PyUnicode_READ(kind, data, i)
			if ch != ' ' && ch != '\t' && ch != '\014' {
				break
			}
		}

		truncated = PyUnicode_Substring(asStr(sourceline), i, length)

		// orochi: as in CPython, the line written is sourceline, not
		// truncated: it keeps its indentation.
		_ = truncated
		PyFile_WriteObject(ts, sourceline, f_stderr, Py_PRINT_RAW)
		PyFile_WriteString(ts, "\n", f_stderr)
	} else {
		_Py_DisplaySourceLine(ts, f_stderr, filename, lineno, 2, nil, nil)
	}

error:
	PyErr_Clear(ts)
}

// call_show_warning shows the warning with warnings._showwarnmsg, or with
// show_warning when the warnings module cannot be imported. It returns 0,
// or -1 with an exception set.
func call_show_warning(ts *ThreadState, category,
	text, message,
	filename Value, lineno int, lineno_obj,
	sourceline, source Value) int {
	var show_fn, msg, res, warnmsg_cls Value
	interp := ts.interp

	/* The Python implementation is able to log the traceback where the source
	   was allocated, whereas the C implementation doesn't. */
	show_fn = GET_WARNINGS_ATTR(ts, interp, "_showwarnmsg", true)
	if show_fn.IsNULL() {
		if PyErr_Occurred(ts) != nil {
			return -1
		}
		show_warning(ts, filename, lineno, text, category, sourceline)
		return 0
	}

	if !PyCallable_Check(show_fn) {
		PyErr_SetString(ts, PyExc_TypeError,
			"warnings._showwarnmsg() must be set to a callable")
		goto error
	}

	warnmsg_cls = GET_WARNINGS_ATTR(ts, interp, "WarningMessage", false)
	if warnmsg_cls.IsNULL() {
		if PyErr_Occurred(ts) == nil {
			PyErr_SetString(ts, PyExc_RuntimeError,
				"unable to get warnings.WarningMessage")
		}
		goto error
	}

	// orochi: C's argument list ends at its first NULL, so without a
	// source WarningMessage gets six arguments.
	if source.IsNULL() {
		msg = PyObject_CallFunctionObjArgs(ts, warnmsg_cls, message, category,
			filename, lineno_obj, Py_None, Py_None)
	} else {
		msg = PyObject_CallFunctionObjArgs(ts, warnmsg_cls, message, category,
			filename, lineno_obj, Py_None, Py_None, source)
	}
	if msg.IsNULL() {
		goto error
	}

	res = PyObject_CallOneArg(ts, show_fn, msg)

	if res.IsNULL() {
		return -1
	}

	return 0

error:
	return -1
}

// warn_explicit issues the warning message (a Warning, or the text of one
// of category) as raised at line lineno of filename, in module (NULL: from
// the file name), with registry the registry of the warnings shown there
// (NULL or None: none) and sourceline its line (NULL: read from the file).
// It returns None, or NULL with an exception set.
func warn_explicit(ts *ThreadState, category, message,
	filename Value, lineno int,
	module, registry, sourceline,
	source Value) Value {
	var key, text, result, lineno_obj Value
	var item Value
	var action Value
	var rc int
	interp := ts.interp

	/* module can be None if a warning is emitted late during Python shutdown.
	   In this case, the Python warnings module was probably unloaded, filters
	   are no more available to choose as action. It is safer to ignore the
	   warning and do nothing. */
	if Is(module, Py_None) {
		return Py_None
	}

	if !registry.IsNULL() && !PyDict_Check(registry) && !Is(registry, Py_None) {
		PyErr_SetString(ts, PyExc_TypeError, "'registry' must be a dict or None")
		return NULL
	}

	/* Normalize module. */
	if module.IsNULL() {
		module = normalize_module(ts, filename)
		if module.IsNULL() {
			return NULL
		}
	}

	/* Normalize message. */
	rc = PyObject_IsInstance(ts, message, typeValue(PyExc_Warning))
	if rc == -1 {
		goto cleanup
	}
	if rc == 1 {
		text = PyObject_Str(ts, message)
		if text.IsNULL() {
			goto cleanup
		}
		category = typeValue(Py_TYPE(message))
	} else {
		text = message
		message = PyObject_CallOneArg(ts, category, message)
		if message.IsNULL() {
			goto cleanup
		}
	}

	lineno_obj = PyLong_FromLong(int64(lineno))

	if Is(source, Py_None) {
		source = NULL
	}

	/* Create key. */
	key = PyTuple_Pack(text, category, lineno_obj)

	if !registry.IsNULL() && !Is(registry, Py_None) {
		rc = already_warned(ts, interp, registry, key, false)
		if rc == -1 {
			goto cleanup
		} else if rc == 1 {
			goto return_none
		}
		/* Else this warning hasn't been generated before. */
	}

	action = get_filter(ts, interp, category, text, lineno, module, &item)
	if action.IsNULL() {
		goto cleanup
	}

	if _PyUnicode_EqualToASCIIString(asStr(action), "error") {
		// orochi: PyErr_SetObject takes a type here; for a category that
		// is not one, CPython's _PyErr_SetObject raises this SystemError.
		if PyType_Check(category) {
			PyErr_SetObject(ts, asType(category), message)
		} else {
			PyErr_Format(ts, PyExc_SystemError,
				"_PyErr_SetObject: "+
					"exception %R is not a BaseException subclass",
				category)
		}
		goto cleanup
	}

	if _PyUnicode_EqualToASCIIString(asStr(action), "ignore") {
		goto return_none
	}

	/* Store in the registry that we've been here, *except* when the action
	   is "always" or "all". */
	rc = 0
	if !_PyUnicode_EqualToASCIIString(asStr(action), "always") && !_PyUnicode_EqualToASCIIString(asStr(action), "all") {
		if !registry.IsNULL() && !Is(registry, Py_None) &&
			PyDict_SetItem(ts, registry, key, Py_True) < 0 {
			goto cleanup
		}

		if _PyUnicode_EqualToASCIIString(asStr(action), "once") {
			if registry.IsNULL() || Is(registry, Py_None) {
				registry = get_once_registry(ts, interp)
				if registry.IsNULL() {
					goto cleanup
				}
			}
			/* WarningsState.once_registry[(text, category)] = 1 */
			rc = update_registry(ts, interp, registry, text, category, false)
		} else if _PyUnicode_EqualToASCIIString(asStr(action), "module") {
			/* registry[(text, category, 0)] = 1 */
			if !registry.IsNULL() && !Is(registry, Py_None) {
				rc = update_registry(ts, interp, registry, text, category, false)
			}
		} else if !_PyUnicode_EqualToASCIIString(asStr(action), "default") {
			PyErr_Format(ts, PyExc_RuntimeError,
				"Unrecognized action (%R) in warnings.filters:\n %R",
				action, item)
			goto cleanup
		}
	}

	if rc == 1 { /* Already warned for this module. */
		goto return_none
	}
	if rc == 0 {
		if call_show_warning(ts, category, text, message, filename,
			lineno, lineno_obj, sourceline, source) < 0 {
			goto cleanup
		}
	} else { /* if (rc == -1) */
		goto cleanup
	}

return_none:
	result = Py_None

cleanup:
	return result /* Py_None or NULL. */
}

// get_frame_filename returns the file name of the code of frame.
func get_frame_filename(frame *PyFrameObject) Value {
	code := PyFrame_GetCode(frame)
	filename := code.coFilename.value()
	return filename
}

// is_internal_filename reports whether filename is a file of importlib's
// bootstrap.
func is_internal_filename(ts *ThreadState, filename Value) bool {
	if !PyUnicode_Check(filename) {
		return false
	}

	contains := PyUnicode_Contains(ts, filename, _Py_ID.importlib.value())
	if contains < 0 {
		return false
	} else if contains > 0 {
		contains = PyUnicode_Contains(ts, filename, _Py_ID._bootstrap.value())
		if contains < 0 {
			return false
		} else if contains > 0 {
			return true
		}
	}

	return false
}

// is_filename_to_skip reports whether filename starts with one of
// skip_file_prefixes (nil: none).
func is_filename_to_skip(ts *ThreadState, filename Value, skip_file_prefixes *TupleObject) bool {
	if skip_file_prefixes != nil {
		if !PyUnicode_Check(filename) {
			return false
		}

		prefixes := PyTuple_GET_SIZE(skip_file_prefixes)
		for idx := 0; idx < prefixes; idx++ {
			prefix := PyTuple_GET_ITEM(skip_file_prefixes, idx)
			found := PyUnicode_Tailmatch(ts, filename, prefix,
				0, maxSsize, -1)
			if found == 1 {
				return true
			}
			if found < 0 {
				return false
			}
		}
	}
	return false
}

// is_internal_frame reports whether frame runs code of importlib's
// bootstrap.
func is_internal_frame(ts *ThreadState, frame *PyFrameObject) bool {
	if frame == nil {
		return false
	}

	filename := get_frame_filename(frame)
	if filename.IsNULL() {
		return false
	}

	return is_internal_filename(ts, filename)
}

// next_external_frame returns the first frame below frame that is not
// importlib's bootstrap and whose file is not to be skipped, or nil.
func next_external_frame(ts *ThreadState, frame *PyFrameObject, skip_file_prefixes *TupleObject) *PyFrameObject {
	var frame_filename Value
	// orochi: C's do { ... } while (frame != NULL && (frame_filename =
	// get_frame_filename(frame)) && (is_internal_filename(frame_filename)
	// || is_filename_to_skip(frame_filename, skip_file_prefixes))).
	for {
		back := PyFrame_GetBack(frame)
		frame = back
		if frame == nil {
			break
		}
		frame_filename = get_frame_filename(frame)
		if frame_filename.IsNULL() ||
			!(is_internal_filename(ts, frame_filename) ||
				is_filename_to_skip(ts, frame_filename, skip_file_prefixes)) {
			break
		}
	}

	return frame
}

/* filename, module, and registry are new refs, globals is borrowed */
/* skip_file_prefixes is either NULL or a tuple of strs. */
/* Returns 0 on error (no new refs), 1 on success */
func setup_context(ts *ThreadState, stack_level int,
	skip_file_prefixes *TupleObject,
	filename *Value, lineno *int,
	module, registry *Value) int {
	var globals *DictObject
	var rc int

	/* Setup globals, filename and lineno. */
	tstate := get_current_tstate(ts)
	if tstate == nil {
		return 0
	}
	if skip_file_prefixes != nil {
		/* Type check our data structure up front. Later code that uses it
		 * isn't structured to report errors. */
		prefixes := PyTuple_GET_SIZE(skip_file_prefixes)
		for idx := 0; idx < prefixes; idx++ {
			prefix := PyTuple_GET_ITEM(skip_file_prefixes, idx)
			if !PyUnicode_Check(prefix) {
				PyErr_Format(ts, PyExc_TypeError,
					"Found non-str '%s' in skip_file_prefixes.",
					Py_TYPE(prefix).TpName)
				return 0
			}
		}
	}
	interp := tstate.interp
	f := PyThreadState_GetFrame(tstate)
	// Stack level comparisons to Python code is off by one as there is no
	// warnings-related stack level to avoid.
	if stack_level <= 0 || is_internal_frame(ts, f) {
		for stack_level--; stack_level > 0 && f != nil; stack_level-- {
			back := PyFrame_GetBack(f)
			f = back
		}
	} else {
		for stack_level--; stack_level > 0 && f != nil; stack_level-- {
			f = next_external_frame(ts, f, skip_file_prefixes)
		}
	}

	if f == nil {
		globals = interp.sysdict
		*filename = PyUnicode_FromString("<sys>")
		*lineno = 0
	} else {
		globals = f.fFrame.fGlobals
		*filename = _PyFrame_GetCode(f.fFrame).coFilename.value()
		*lineno = PyFrame_GetLineNumber(f)
	}

	*module = NULL

	/* Setup registry. */
	// orochi: an interpreter has no sys dict until the sys module is made
	// (CPython makes it before any code runs); _PySys_GetRequiredAttr's
	// error stands for the crash of C's NULL globals.
	if globals == nil {
		PyErr_SetString(ts, PyExc_RuntimeError, "no sys module")
		goto handle_error
	}
	rc = PyDict_GetItemRef(ts, globals.value(), _Py_ID.__warningregistry__.value(),
		registry)
	if rc < 0 {
		goto handle_error
	}
	if registry.IsNULL() && lateWarning(ts, f) {
		*registry = interp.warnings.lateRegistry(globals)
	} else if registry.IsNULL() {
		*registry = interp.warnings.takeLateRegistry(globals)

		rc = PyDict_SetItem(ts, globals.value(), _Py_ID.__warningregistry__.value(), *registry)
		if rc < 0 {
			goto handle_error
		}
	}

	/* Setup module. */
	rc = PyDict_GetItemRef(ts, globals.value(), _Py_ID.__name__.value(), module)
	if rc < 0 {
		goto handle_error
	}
	if rc > 0 {
		if Is(*module, Py_None) || PyUnicode_Check(*module) {
			return 1
		}
	}
	*module = PyUnicode_FromString("<string>")

	return 1

handle_error:
	return 0
}

// get_category returns the category of a warning: the class of message
// when it is a Warning, else category (None or NULL: UserWarning), which
// must be a subclass of Warning.
func get_category(ts *ThreadState, message, category Value) Value {
	var rc int

	/* Get category. */
	rc = PyObject_IsInstance(ts, message, typeValue(PyExc_Warning))
	if rc == -1 {
		return NULL
	}

	if rc == 1 {
		category = typeValue(Py_TYPE(message))
	} else if category.IsNULL() || Is(category, Py_None) {
		category = typeValue(PyExc_UserWarning)
	}

	/* Validate category. */
	rc = PyObject_IsSubclass(ts, category, typeValue(PyExc_Warning))
	/* category is not a subclass of PyExc_Warning or
	   PyObject_IsSubclass raised an error */
	if rc == -1 || rc == 0 {
		PyErr_Format(ts, PyExc_TypeError,
			"category must be a Warning subclass, not '%s'",
			Py_TYPE(category).TpName)
		return NULL
	}

	return category
}

// do_warn issues the warning message of category as raised stack_level
// frames up. It returns None, or NULL with an exception set.
func do_warn(ts *ThreadState, message, category Value, stack_level int,
	source Value, skip_file_prefixes *TupleObject) Value {
	var filename, module, registry, res Value
	var lineno int

	tstate := get_current_tstate(ts)
	if tstate == nil {
		return NULL
	}

	if setup_context(ts, stack_level, skip_file_prefixes,
		&filename, &lineno, &module, &registry) == 0 {
		return NULL
	}

	if warnings_lock(ts, tstate.interp) < 0 {
		return NULL
	}
	res = warn_explicit(ts, category, message, filename, lineno, module, registry,
		NULL, source)
	warnings_unlock(ts, tstate.interp)
	return res
}

const warnings_warn__doc__ = "warn($module, /, message, category=None, stacklevel=1, source=None, *,\n" +
	"     skip_file_prefixes=<unrepresentable>)\n" +
	"--\n" +
	"\n" +
	"Issue a warning, or maybe ignore it or raise an exception.\n" +
	"\n" +
	"  message\n" +
	"    Text of the warning message.\n" +
	"  category\n" +
	"    The Warning category subclass. Defaults to UserWarning.\n" +
	"  stacklevel\n" +
	"    How far up the call stack to make this warning appear. A value of 2 for\n" +
	"    example attributes the warning to the caller of the code calling warn().\n" +
	"  source\n" +
	"    If supplied, the destroyed object which emitted a ResourceWarning\n" +
	"  skip_file_prefixes\n" +
	"    An optional tuple of module filename prefixes indicating frames to skip\n" +
	"    during stacklevel computations for stack frame attribution."

var warnings_warn_parser = _PyArg_Parser{
	keywords: []string{"message", "category", "stacklevel", "source", "skip_file_prefixes"},
	fname:    "warn",
}

// warnings_warn is _warnings.warn(message, category=None, stacklevel=1,
// source=None, *, skip_file_prefixes=()) (clinic/_warnings.c.h).
func warnings_warn(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	var return_value Value
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	var argsbuf [5]Value
	noptargs := len(args) - 1
	var message Value
	category := Py_None
	stacklevel := 1
	source := Py_None
	var skip_file_prefixes *TupleObject

	if !_PyArg_UnpackKeywordsTo(ts, &warnings_warn_parser, args, nargs, nil, kwnames,
		1, 4, 0, // minpos, maxpos, minkw
		&argsbuf[0], &argsbuf[1], &argsbuf[2], &argsbuf[3], &argsbuf[4]) {
		goto exit
	}
	message = argsbuf[0]
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !argsbuf[1].IsNULL() {
		category = argsbuf[1]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !argsbuf[2].IsNULL() {
		{
			ival := -1
			iobj := _PyNumber_Index(ts, argsbuf[2])
			if !iobj.IsNULL() {
				ival = PyLong_AsSsize_t(ts, iobj)
			}
			if ival == -1 && PyErr_Occurred(ts) != nil {
				goto exit
			}
			stacklevel = ival
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !argsbuf[3].IsNULL() {
		source = argsbuf[3]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
skip_optional_pos:
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !PyTuple_Check(argsbuf[4]) {
		_PyArg_BadArgument(ts, "warn", "argument 'skip_file_prefixes'", "tuple", argsbuf[4])
		goto exit
	}
	skip_file_prefixes = asTuple(argsbuf[4])
skip_optional_kwonly:
	return_value = warnings_warn_impl(ts, module, message, category, stacklevel, source, skip_file_prefixes)

exit:
	return return_value
}

func warnings_warn_impl(ts *ThreadState, module, message, category Value,
	stacklevel int, source Value,
	skip_file_prefixes *TupleObject) Value {
	category = get_category(ts, message, category)
	if category.IsNULL() {
		return NULL
	}
	if skip_file_prefixes != nil {
		if PyTuple_GET_SIZE(skip_file_prefixes) > 0 {
			if stacklevel < 2 {
				stacklevel = 2
			}
		} else {
			skip_file_prefixes = nil
		}
	}
	return do_warn(ts, message, category, stacklevel, source, skip_file_prefixes)
}

// get_source_line returns line lineno of the source of the module whose
// globals are module_globals, as its loader's get_source() gives it, or
// NULL (with an exception set only on error).
func get_source_line(ts *ThreadState, interp *Interpreter, module_globals Value, lineno int) Value {
	var loader Value
	var module_name Value
	var get_source Value
	var source Value
	var source_list Value
	var source_line Value

	/* stolen from import.c */
	loader = _PyImport_BlessMyLoader(ts, interp, module_globals)
	if loader.IsNULL() {
		return NULL
	}

	rc := PyDict_GetItemRef(ts, module_globals, _Py_ID.__name__.value(),
		&module_name)
	if rc < 0 || rc == 0 {
		return NULL
	}

	/* Make sure the loader implements the optional get_source() method. */
	PyObject_GetOptionalAttr(ts, loader, _Py_ID.get_source.value(), &get_source)
	if get_source.IsNULL() {
		return NULL
	}
	/* Call get_source() to get the source code. */
	source = PyObject_CallOneArg(ts, get_source, module_name)
	if source.IsNULL() {
		return NULL
	}
	if Is(source, Py_None) {
		return NULL
	}

	/* Split the source into lines. */
	source_list = PyUnicode_Splitlines(ts, source, false)
	if source_list.IsNULL() {
		return NULL
	}

	/* Get the source line. */
	source_line = PyList_GetItem(ts, source_list, lineno-1)
	return source_line
}

const warnings_warn_explicit__doc__ = "warn_explicit($module, /, message, category, filename, lineno,\n" +
	"              module=<unrepresentable>, registry=None,\n" +
	"              module_globals=None, source=None)\n" +
	"--\n" +
	"\n" +
	"Issue a warning, or maybe ignore it or raise an exception."

var warnings_warn_explicit_parser = _PyArg_Parser{
	keywords: []string{"message", "category", "filename", "lineno", "module", "registry", "module_globals", "source"},
	fname:    "warn_explicit",
}

// warnings_warn_explicit is _warnings.warn_explicit(message, category,
// filename, lineno, module=<unrepresentable>, registry=None,
// module_globals=None, source=None) (clinic/_warnings.c.h).
func warnings_warn_explicit(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	var return_value Value
	nargs := len(args)
	if kwnames != nil {
		nargs -= len(kwnames.ObItem)
	}
	var argsbuf [8]Value
	noptargs := len(args) - 4
	var message Value
	var category Value
	var filename Value
	var lineno int
	var mod Value
	registry := Py_None
	module_globals := Py_None
	sourceobj := Py_None

	if !_PyArg_UnpackKeywordsTo(ts, &warnings_warn_explicit_parser, args, nargs, nil, kwnames,
		4, 8, 0, // minpos, maxpos, minkw
		&argsbuf[0], &argsbuf[1], &argsbuf[2], &argsbuf[3],
		&argsbuf[4], &argsbuf[5], &argsbuf[6], &argsbuf[7]) {
		goto exit
	}
	message = argsbuf[0]
	category = argsbuf[1]
	if !PyUnicode_Check(argsbuf[2]) {
		_PyArg_BadArgument(ts, "warn_explicit", "argument 'filename'", "str", argsbuf[2])
		goto exit
	}
	filename = argsbuf[2]
	lineno = PyLong_AsInt(ts, argsbuf[3])
	if lineno == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !argsbuf[4].IsNULL() {
		mod = argsbuf[4]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !argsbuf[5].IsNULL() {
		registry = argsbuf[5]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	if !argsbuf[6].IsNULL() {
		module_globals = argsbuf[6]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	sourceobj = argsbuf[7]
skip_optional_pos:
	return_value = warnings_warn_explicit_impl(ts, module, message, category, filename, lineno, mod, registry, module_globals, sourceobj)

exit:
	return return_value
}

func warnings_warn_explicit_impl(ts *ThreadState, module, message,
	category, filename Value,
	lineno int, mod, registry,
	module_globals, sourceobj Value) Value {
	var source_line Value
	var returned Value

	tstate := get_current_tstate(ts)
	if tstate == nil {
		return NULL
	}

	if !module_globals.IsNULL() && !Is(module_globals, Py_None) {
		if !PyDict_Check(module_globals) {
			PyErr_Format(ts, PyExc_TypeError,
				"module_globals must be a dict, not '%.200s'",
				Py_TYPE(module_globals).TpName)
			return NULL
		}

		source_line = get_source_line(ts, tstate.interp, module_globals, lineno)
		if source_line.IsNULL() && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}

	if warnings_lock(ts, tstate.interp) < 0 {
		return NULL
	}
	returned = warn_explicit(ts, category, message, filename, lineno,
		mod, registry, source_line, sourceobj)
	warnings_unlock(ts, tstate.interp)
	return returned
}

const warnings_filters_mutated_lock_held__doc__ = "_filters_mutated_lock_held($module, /)\n" +
	"--\n" +
	"\n"

// warnings_filters_mutated_lock_held is
// _warnings._filters_mutated_lock_held() (clinic/_warnings.c.h).
func warnings_filters_mutated_lock_held(ts *ThreadState, module Value) Value {
	return warnings_filters_mutated_lock_held_impl(ts, module)
}

func warnings_filters_mutated_lock_held_impl(ts *ThreadState, module Value) Value {
	interp := get_current_interp(ts)
	if interp == nil {
		return NULL
	}

	st := warnings_get_state(interp)

	// Note that the lock must be held by the caller.
	if !warnings_lock_held(st) {
		PyErr_SetString(ts, PyExc_RuntimeError, "warnings lock is not held")
		return NULL
	}

	st.filtersVersion++

	return Py_None
}

/* Function to issue a warning message; may raise an exception. */

func warn_unicode(ts *ThreadState, category *TypeObject, message Value,
	stack_level int, source Value) int {
	var res Value

	if category == nil {
		category = PyExc_RuntimeWarning
	}

	res = do_warn(ts, message, typeValue(category), stack_level, source, nil)
	if res.IsNULL() {
		return -1
	}

	return 0
}

// _PyErr_WarnFormatV is _PyErr_WarnFormat with the arguments of the format
// in vargs.
func _PyErr_WarnFormatV(ts *ThreadState, source Value,
	category *TypeObject, stack_level int,
	format string, vargs ...any) int {
	var message Value
	var res int

	message = PyUnicode_FromFormat(ts, format, vargs...)
	if message.IsNULL() {
		return -1
	}

	res = warn_unicode(ts, category, message, stack_level, source)
	return res
}

// PyErr_WarnFormat issues a warning of category (nil: RuntimeWarning)
// whose message is formatted as PyUnicode_FromFormat formats, as raised
// stack_level frames up. It returns 0, or -1 with an exception set (the
// warning itself when a filter turns it into an error).
func PyErr_WarnFormat(ts *ThreadState, category *TypeObject, stack_level int,
	format string, args ...any) int {
	var res int

	res = _PyErr_WarnFormatV(ts, NULL, category, stack_level, format, args...)
	return res
}

// _PyErr_WarnFormat is PyErr_WarnFormat for a warning about the object
// source (a ResourceWarning's destroyed object).
func _PyErr_WarnFormat(ts *ThreadState, source Value, category *TypeObject, stack_level int,
	format string, args ...any) int {
	var res int

	res = _PyErr_WarnFormatV(ts, source, category, stack_level, format, args...)
	return res
}

// PyErr_ResourceWarning issues a ResourceWarning about the object source
// with a formatted message.
func PyErr_ResourceWarning(ts *ThreadState, source Value, stack_level int,
	format string, args ...any) int {
	var res int

	res = _PyErr_WarnFormatV(ts, source, PyExc_ResourceWarning,
		stack_level, format, args...)
	return res
}

// PyErr_WarnEx issues a warning of category (nil: RuntimeWarning) with
// the message text as raised stack_level frames up: 1 is the function
// running Python code that called the Go function that warns. It returns
// 0, or -1 with an exception set (the warning itself when a filter turns
// it into an error).
func PyErr_WarnEx(ts *ThreadState, category *TypeObject, text string, stack_level int) int {
	var ret int
	message := PyUnicode_FromString(text)
	ret = warn_unicode(ts, category, message, stack_level, NULL)
	return ret
}

/* PyErr_Warn is only for backwards compatibility and will be removed.
   Use PyErr_WarnEx instead. */

func PyErr_Warn(ts *ThreadState, category *TypeObject, text string) int {
	return PyErr_WarnEx(ts, category, text, 1)
}

/* Warning with explicit origin */
// PyErr_WarnExplicitObject issues a warning of category (nil:
// RuntimeWarning) with message as raised at line lineno of the file
// filename, in module (NULL: from the file name), with registry the
// registry of the warnings shown there (NULL or None: none). It returns
// 0, or -1 with an exception set.
func PyErr_WarnExplicitObject(ts *ThreadState, category *TypeObject, message,
	filename Value, lineno int,
	module, registry Value) int {
	var res Value
	if category == nil {
		category = PyExc_RuntimeWarning
	}
	tstate := get_current_tstate(ts)
	if tstate == nil {
		return -1
	}

	if warnings_lock(ts, tstate.interp) < 0 {
		return -1
	}
	res = warn_explicit(ts, typeValue(category), message, filename, lineno,
		module, registry, NULL, NULL)
	warnings_unlock(ts, tstate.interp)
	if res.IsNULL() {
		return -1
	}
	return 0
}

// PyErr_WarnExplicit is PyErr_WarnExplicitObject with the message, the
// file name and the module name (nil: NULL) as Go strings.
func PyErr_WarnExplicit(ts *ThreadState, category *TypeObject, text string,
	filename_str string, lineno int,
	module_str *string, registry Value) int {
	message := PyUnicode_FromString(text)
	filename := PyUnicode_DecodeFSDefault(ts, filename_str)
	if filename.IsNULL() {
		return -1
	}
	var module Value
	if module_str != nil {
		module = PyUnicode_FromString(*module_str)
	}

	ret := PyErr_WarnExplicitObject(ts, category, message, filename, lineno,
		module, registry)
	return ret
}

// PyErr_WarnExplicitFormat is PyErr_WarnExplicit with a message formatted
// as PyUnicode_FromFormat formats. orochi: as in CPython, category is
// not defaulted here (nil stands for C's NULL).
func PyErr_WarnExplicitFormat(ts *ThreadState, category *TypeObject,
	filename_str string, lineno int,
	module_str *string, registry Value,
	format string, args ...any) int {
	var message Value
	var module Value
	filename := PyUnicode_DecodeFSDefault(ts, filename_str)
	ret := -1
	var categoryObj Value // orochi: category as an object (NULL for nil)
	if category != nil {
		categoryObj = typeValue(category)
	}

	if filename.IsNULL() {
		goto exit
	}
	if module_str != nil {
		module = PyUnicode_FromString(*module_str)
	}

	message = PyUnicode_FromFormat(ts, format, args...)
	if !message.IsNULL() {
		var res Value
		tstate := get_current_tstate(ts)
		if tstate != nil {
			if warnings_lock(ts, tstate.interp) < 0 {
				goto exit
			}
			res = warn_explicit(ts, categoryObj, message, filename, lineno,
				module, registry, NULL, NULL)
			warnings_unlock(ts, tstate.interp)
			if !res.IsNULL() {
				ret = 0
			}
		}
	}
exit:
	return ret
}

// _PyErr_WarnUnawaitedAgenMethod warns that the awaitable that the method
// method of the asynchronous generator agen returned was never awaited.
func _PyErr_WarnUnawaitedAgenMethod(ts *ThreadState, agen *PyAsyncGenObject, method Value) {
	exc := PyErr_GetRaisedException(ts)
	if _PyErr_WarnFormat(ts, valueOf(agen), PyExc_RuntimeWarning, 1,
		"coroutine method %R of %R was never awaited",
		method, agen.giQualname) < 0 {
		PyErr_FormatUnraisable(ts, "Exception ignored while "+
			"finalizing async generator %R", valueOf(agen))
	}
	PyErr_SetRaisedException(ts, exc)
}

// _PyErr_WarnUnawaitedCoroutine warns that the coroutine coro was never
// awaited.
func _PyErr_WarnUnawaitedCoroutine(ts *ThreadState, coro Value) {
	/* First, we attempt to funnel the warning through
	   warnings._warn_unawaited_coroutine.

	   This could raise an exception, due to:
	   - a bug
	   - some kind of shutdown-related brokenness
	   - succeeding, but with an "error" warning filter installed, so the
	     warning is converted into a RuntimeWarning exception

	   In the first two cases, we want to print the error (so we know what it
	   is!), and then print a warning directly as a fallback. In the last
	   case, we want to print the error (since it's the warning!), but *not*
	   do a fallback. And after we print the error we can't check for what
	   type of error it was (because PyErr_WriteUnraisable clears it), so we
	   need a flag to keep track.

	   Since this is called from __del__ context, it's careful to never raise
	   an exception.
	*/
	warned := false
	interp := ts.interp
	fn := GET_WARNINGS_ATTR(ts, interp, "_warn_unawaited_coroutine", true)
	if !fn.IsNULL() {
		res := PyObject_CallOneArg(ts, fn, coro)
		if !res.IsNULL() || PyErr_ExceptionMatches(ts, PyExc_RuntimeWarning) {
			warned = true
		}
	}

	if PyErr_Occurred(ts) != nil {
		PyErr_FormatUnraisable(ts, "Exception ignored while "+
			"finalizing coroutine %R", coro)
	}

	if !warned {
		if _PyErr_WarnFormat(ts, coro, PyExc_RuntimeWarning, 1,
			"coroutine '%S' was never awaited",
			_PyGen_CAST(coro).giQualname) < 0 {
			PyErr_FormatUnraisable(ts, "Exception ignored while "+
				"finalizing coroutine %R", coro)
		}
	}
}

// warnings_functions are the functions of the module.
var warnings_functions = []PyMethodDef{
	{MlName: "warn", MlMeth: methFastcallKw(warnings_warn), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: warnings_warn__doc__},
	{MlName: "warn_explicit", MlMeth: methFastcallKw(warnings_warn_explicit), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: warnings_warn_explicit__doc__},
	{MlName: "_filters_mutated_lock_held", MlMeth: methNoargs(warnings_filters_mutated_lock_held), MlFlags: METH_NOARGS, MlDoc: warnings_filters_mutated_lock_held__doc__},
	{MlName: "_acquire_lock", MlMeth: methNoargs(warnings_acquire_lock), MlFlags: METH_NOARGS, MlDoc: warnings_acquire_lock__doc__},
	{MlName: "_release_lock", MlMeth: methNoargs(warnings_release_lock), MlFlags: METH_NOARGS, MlDoc: warnings_release_lock__doc__},
	/* XXX(brett.cannon): add showwarning? */
	/* XXX(brett.cannon): Reasonable to add formatwarning? */
}

// warnings_module_exec adds the interpreter's filters, once registry,
// default action and context variable to the module (its Py_mod_exec
// slot).
func warnings_module_exec(ts *ThreadState, module Value) int {
	interp := get_current_interp(ts)
	if interp == nil {
		return -1
	}
	st := warnings_get_state(interp)
	if st == nil {
		return -1
	}
	if PyModule_AddObjectRef(ts, module, "filters", st.filters) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, module, "_onceregistry", st.onceRegistry) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, module, "_defaultaction", st.defaultAction) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, module, "_warnings_context", st.context) < 0 {
		return -1
	}
	return 0
}

// warnings_module is the definition of the module. orochi: its slots
// other than Py_mod_exec are left out (see the note at the top of the
// file).
var warnings_module = PyModuleDef{
	MName:    warnings_MODULE_NAME,
	MDoc:     warnings__doc__,
	MMethods: warnings_functions,
	MExec:    warnings_module_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// _PyWarnings_Init returns the _warnings module of the interpreter of ts.
// orochi: CPython returns the definition for multi-phase initialization
// (PyModuleDef_Init), from which the import system makes the module; a
// module of orochi's inittab returns the module.
func _PyWarnings_Init(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &warnings_module)
}

// We need this to ensure that warnings still work until late in finalization.
func _PyWarnings_Fini(interp *Interpreter) {
	warnings_clear_state(&interp.warnings)
}

func init() {
	// orochi: CPython lists _warnings in the table of built-in modules
	// that Modules/config.c fills (_PyImport_Inittab).
	PyImport_AppendInittab(warnings_MODULE_NAME, _PyWarnings_Init)
}

/*************************************************************************/

// The function below belongs to Python/pystate.c: _warnings.c calls it
// and the package has no translation of it yet. It moves to pystate.go
// when that has it.

// PyThreadState_GetFrame returns the frame object of the running frame of
// tstate, or nil (Python/pystate.c). orochi: translated here until
// pystate.go has it; making the frame object cannot fail, so C's
// PyErr_Clear() on failure disappears.
func PyThreadState_GetFrame(tstate *ThreadState) *PyFrameObject {
	f := _PyThreadState_GetFrame(tstate)
	if f == nil {
		return nil
	}
	frame := _PyFrame_GetFrameObject(f)
	return frame
}
