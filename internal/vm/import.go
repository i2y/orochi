// Translates Python/import.c of CPython 3.15.3: module definition and import
// implementation (sys.modules, the import functions that the runtime calls,
// modules by index, built-in and frozen modules, the start-up and the
// finalization of the import system), with the parts of Python/importdl.c
// that create_builtin uses (the loader information of a built-in module and
// the running of its init function). The _imp module is impmodule.go. The
// finding and loading of modules is importlib's: the frozen
// importlib._bootstrap, which _PyImport_InitCore installs, and
// importlib._bootstrap_external, which _PyImport_InitExternal installs.
//
// orochi: how this differs from CPython, and what is left out:
//   - There are no C extensions and no dynamic loading: orochi is CPython
//     built without HAVE_DYNAMIC_LOADING. A built-in module is a Go function
//     of the inittab that returns the module that PyModule_FromDef made and
//     executed. Such modules behave as CPython's multi-phase init modules:
//     create_builtin makes a new module each time, which the importer puts
//     in sys.modules, so a module imported twice in an interpreter is the
//     same object. The core modules sys and builtins are the only
//     single-phase modules.
//   - The extensions cache (_PyRuntime.imports.extensions, with which
//     CPython copies single-phase modules between interpreters through
//     m_copy, or makes them again with m_init) is left out: each interpreter
//     makes its own module objects. What it gives the core modules is kept:
//     create_builtin does not make sys and builtins again but reloads them
//     from the interpreter's copies of their dicts (get_core_module_dict),
//     as CPython does. Left out with it are the package context of shared
//     libraries, the dlopen flags, the switch to the main interpreter in
//     import_run_extension (which is for single-phase modules, whose init
//     function runs once in the main interpreter), the GIL slots of the
//     free-threaded build and the DTrace probes.
//   - PyModuleDef (moduleobject.go) has no m_base: the indexes of the
//     definitions (m_base.m_index), which PyState_FindModule and
//     modules_by_index use, are kept in a table of the process
//     (moduleDefIndexes), and a definition has slots (m_slots) when it has
//     an exec function (MExec) or other slots (MSlots).
//   - The frozen modules are sources (frozen.go): unmarshal_frozen_code
//     unmarshals the code that was made of them at build time, a new code
//     object at each call as in CPython. When that is out of date it
//     compiles them, with the file name "<frozen NAME>" that
//     Programs/_freeze_module gives, and keeps the code object of each for
//     the interpreter, so that a source is compiled once per interpreter:
//     then the calls get the same object. There is no
//     marshaled code of the frozen modules: _imp.find_frozen(name,
//     withdata=True) gives None for the data. Data given to
//     _imp.get_frozen_object is marshaled code, which marshal reads as in
//     CPython (marshal.go).
//   - pyc files: orochi's code objects hold orochi's bytecode, so its pyc
//     files have a magic number of their own (PYC_MAGIC_NUMBER), and
//     sys.implementation.cache_tag, which names the files of __pycache__, is
//     "orochi-315" (_PySys_ImplCacheTag, sysmodule.go).
//   - The table of built-in modules is the process's: its runs share it
//     (_PyImport_Init), and its entries are added when the program starts,
//     by the init functions of the Go files of the modules.
//   - _PyImport_ReInitLock (after fork) is left out: orochi does not fork.
//   - _PyImport_InitDefaultImportFunc is pylifecycle.go's;
//     _PyImport_ImportlibModuleRepr is moduleobject.go's.
//   - Until the start-up installs importlib (_PyImport_InitCore), or when
//     the configuration's _install_importlib is 0, an import of a module that
//     is not in sys.modules raises SystemError (see import_find_and_load).
//   - The timings of -X importtime use Go's monotonic clock and go to the
//     run's stderr (C's stderr; sysConfigStderr).
//   - C's Py_FatalError is a macro that passes the calling function's name
//     (__func__), which the message starts with; orochi's Py_FatalError
//     (ceval.go) takes the message only, so the messages here start with
//     the names of the C functions.

package vm

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/i2y/orochi/internal/frozen"
)

/*******************************/
/* process-global import state */
/*******************************/

// _inittab is an entry of the table of built-in modules (CPython's struct
// _inittab): the name of a module and the function that makes it (nil for
// sys and builtins, which the start-up makes).
type _inittab struct {
	name     string
	initfunc func(ts *ThreadState) Value
	// embedded says that the module is an extension module of a package that
	// is part of the executable (AppendEmbeddedExtension): it is no built-in
	// module for Python code, and embeddedExtensionImporter finds it.
	embedded bool
	// private says that the module is the Go half of a frozen module of orochi,
	// which makes it with _imp.create_builtin. No program can import it, and none
	// sees a built-in module that CPython does not list.
	private bool
}

// isBuiltin reports whether e is a built-in module for Python code.
func (e *_inittab) isBuiltin() bool { return !e.embedded && !e.private }

/* This table is defined in config.c: */

// _PyImport_Inittab is the table of Modules/config.c: the built-in modules
// that are not in the Go files of their own. orochi: those add themselves
// to PyImport_Inittab from init functions (PyImport_AppendInittab), as
// config.c's other entries, made by makesetup, would be; _imp is
// impmodule.go's.
var _PyImport_Inittab = []_inittab{
	/* These entries are here for sys.builtin_module_names */
	{name: "builtins"},
	{name: "sys"},
}

// PyImport_Inittab is the table of built-in modules. This is not used
// after Py_Initialize() is called. (See _PyRuntimeState.imports.inittab.)
// orochi: there is no copy to free (inittab_copy), as Go frees it.
var PyImport_Inittab = _PyImport_Inittab

/*******************************/
/* runtime-global import state */
/*******************************/

// _PyRuntime_imports is the runtime-global import state (CPython's
// _PyRuntime.imports, struct _import_runtime_state). orochi: it is the
// process's, shared by its runs, as CPython's is shared by the
// interpreters of its runtime, but for the table of built-in modules,
// which is the run's (_PyRuntimeState.importsInittab); the extensions
// cache and the package context are left out (see the top of the file).
var _PyRuntime_imports struct {
	// inittabCopied is set once a run has copied PyImport_Inittab, which
	// may not change afterwards (CPython checks that its runtime's copy is
	// NULL).
	inittabCopied atomic.Bool
	/* The most recent value assigned to a PyModuleDef.m_base.m_index.
	   This is incremented each time PyModuleDef_Init() is called,
	   which is just about every time an extension module is imported.
	   See PyInterpreterState.modules_by_index for more info. */
	lastModuleIndex atomic.Int64
}

// INITTAB returns the runtime's table of built-in modules (CPython's
// INITTAB macro), that of the run of ts. orochi: an interpreter made
// without the start-up, whose run has no table, where C would read a NULL
// table, has PyImport_Inittab.
func INITTAB(ts *ThreadState) []_inittab {
	if runtime := ts.interp.config.runtime; runtime != nil && runtime.importsInittab != nil {
		return runtime.importsInittab
	}
	return PyImport_Inittab
}

/*******************************/
/* interpreter import state */
/*******************************/

// _import_state is the import state of an interpreter (CPython's struct
// _import_state, interp->imports), which importsOf returns. orochi: the
// Interpreter fields modules (sys.modules), importlib, importFunc and
// importLock (pystate.go) are CPython's modules, importlib, import_func and
// lock; dlopenflags is left out, as there is no dynamic loading;
// frozenCode is orochi's.
type _import_state struct {
	/* This is the list of module objects for all legacy (single-phase init)
	   extension modules ever loaded in this process (i.e. imported
	   in this interpreter or in any other).  Py_None stands in for
	   modules that haven't actually been imported in this interpreter.

	   A module's index (PyModuleDef.m_base.m_index) is used to look up
	   the corresponding module object for this interpreter, if any.
	   (See PyState_FindModule().)  When any extension module
	   is initialized during import, its moduledef gets initialized by
	   PyModuleDef_Init(), and the first time that happens for each
	   PyModuleDef, its index gets set to the current value of
	   a global counter (see _PyRuntimeState.imports.last_module_index).
	   The entry for that index in this interpreter remains unset until
	   the module is actually imported here.  (Py_None is used as
	   a placeholder.)  Note that multi-phase init modules always get
	   an index for which there will never be a module set.

	   This is initialized lazily in PyState_AddModule(), which is also
	   where modules get added. */
	modulesByIndex *ListObject
	/* override for config->use_frozen_modules (for tests)
	   (-1: "off", 1: "on", 0: no override) */
	overrideFrozenModules              int
	overrideMultiInterpExtensionsCheck int
	/* diagnostic info in PyImport_ImportModuleLevelObject() */
	findAndLoad struct {
		importLevel int
		accumulated time.Duration // PyTime_t
		// headerPrinted is set once the header of -X importtime is
		// printed. orochi: CPython's header, which starts at 1 and is
		// cleared then; its negation, so that the zero state is the
		// initial one.
		headerPrinted bool
	}
	// lazyImportFunc is the builtins' __lazy_import__ (CPython's
	// interp->imports.lazy_import_func).
	lazyImportFunc Value

	// lazyImportsMode is PyImport_LAZY_NORMAL or PyImport_LAZY_ALL
	// (interp->imports.lazy_imports_mode), or 0 before the mode is set.
	lazyImportsMode atomic.Int32

	// lazyImportsFilter is the filter sys.set_lazy_imports_filter installs,
	// or NULL (interp->imports.lazy_imports_filter).
	lazyImportsFilter Value

	// lazyModules is sys.lazy_modules, a set used for debugging and
	// introspection only, or NULL before sys module initialization.
	lazyModules Value

	// lazyPendingSubmodules maps a package name to the dict of its pending
	// lazy children (interp->imports.lazy_pending_submodules), or nil.
	lazyPendingSubmodules *DictObject

	// hasLazySubmodules is set once a plain dotted lazy import takes the
	// pending-submodule path (interp->imports.has_lazy_submodules).
	hasLazySubmodules atomic.Int32

	// frozenCode holds the code objects of the frozen modules whose source
	// was compiled in the interpreter, by frozen id (see
	// unmarshal_frozen_code).
	frozenCode   map[string]Value
	frozenCodeMu sync.Mutex

	// frozenFuncs are some functions of those modules (abccheck.go).
	frozenFuncs frozenFunctions
}

// importsOf returns the import state of interp: CPython's interp->imports.
func importsOf(interp *Interpreter) *_import_state {
	return &interp.imports
}

// _IMPORT_TIME_HEADER prints the header of the timings of -X importtime,
// the first time.
func _IMPORT_TIME_HEADER(interp *Interpreter) {
	if !importsOf(interp).findAndLoad.headerPrinted {
		fputs("import time: self [us] | cumulative | imported package\n",
			sysConfigStderr(interp))
		importsOf(interp).findAndLoad.headerPrinted = true
	}
}

/*******************/
/* the import lock */
/*******************/

/* Locking primitives to prevent parallel imports of the same module
   in different threads to return with a partially loaded module.
   These calls are serialized by the global interpreter lock. */

// _PyImport_AcquireLock takes the import lock for ts and returns 0. orochi:
// or -1, with the interrupt of the Run of ts raised, when its cancellation
// ends the wait for a thread that holds the lock.
func _PyImport_AcquireLock(ts *ThreadState, interp *Interpreter) int {
	return _PyRecursiveMutex_LockCancel(ts, &interp.importLock, _PY_LOCK_CANCEL)
}

// _PyImport_ReleaseLock releases the import lock, which ts holds.
func _PyImport_ReleaseLock(ts *ThreadState, interp *Interpreter) {
	_PyRecursiveMutex_Unlock(ts, &interp.importLock)
}

/***************/
/* sys.modules */
/***************/

// _PyImport_InitModules makes the interpreter's sys.modules and returns
// it.
func _PyImport_InitModules(interp *Interpreter) Value {
	interp.modules = newDict()
	return interp.modules.value()
}

// _PyImport_GetModules returns the interpreter's sys.modules, or NULL
// before it has one.
func _PyImport_GetModules(interp *Interpreter) Value {
	if interp.modules == nil {
		return NULL
	}
	return interp.modules.value()
}

// _PyImport_InitLazyModules makes the interpreter's lazy-module containers
// and returns sys.lazy_modules.
func _PyImport_InitLazyModules(interp *Interpreter) Value {
	importsOf(interp).lazyPendingSubmodules = newDict()
	importsOf(interp).lazyModules = PySet_New(nil, NULL)
	return importsOf(interp).lazyModules
}

// _PyImport_ClearLazyModules clears the interpreter's lazy-module containers.
func _PyImport_ClearLazyModules(interp *Interpreter) {
	importsOf(interp).lazyModules = NULL
	importsOf(interp).lazyPendingSubmodules = nil
}

// _PyImport_DiscardLazyModule removes name from sys.lazy_modules.
func _PyImport_DiscardLazyModule(ts *ThreadState, interp *Interpreter, name Value) int {
	if importsOf(interp).lazyModules.IsNULL() {
		return 0
	}
	return PySet_Discard(ts, importsOf(interp).lazyModules, name)
}

// _PyImport_GetModulesRef returns sys.modules, or None before the
// interpreter has it. orochi: or NULL with an exception set
// (_PyImport_AcquireLock).
func _PyImport_GetModulesRef(ts *ThreadState, interp *Interpreter) Value {
	if _PyImport_AcquireLock(ts, interp) < 0 {
		return NULL
	}
	modules := interp.modules
	var result Value
	if modules == nil {
		/* The interpreter hasn't been initialized yet. */
		result = Py_None
	} else {
		result = modules.value()
	}
	_PyImport_ReleaseLock(ts, interp)
	return result
}

// _PyImport_ClearModules forgets the interpreter's sys.modules.
func _PyImport_ClearModules(interp *Interpreter) {
	interp.modules = nil
}

// get_modules_dict returns sys.modules.
func get_modules_dict(ts *ThreadState, fatal bool) *DictObject {
	/* Technically, it would make sense to incref the dict,
	 * since sys.modules could be swapped out and decref'ed to 0
	 * before the caller is done using it.  However, that is highly
	 * unlikely, especially since we can rely on a global lock
	 * (i.e. the GIL) for thread-safety. */
	modules := ts.interp.modules
	if modules == nil {
		if fatal {
			Py_FatalError("get_modules_dict: interpreter has no modules dictionary")
		}
		PyErr_SetString(ts, PyExc_RuntimeError, "unable to get sys.modules")
		return nil
	}
	return modules
}

// PyImport_GetModuleDict returns sys.modules.
func PyImport_GetModuleDict(ts *ThreadState) *DictObject { return get_modules_dict(ts, true) }

// _PyImport_SetModule sets sys.modules[name] = m.
func _PyImport_SetModule(ts *ThreadState, name, m Value) int {
	modules := get_modules_dict(ts, true)
	return PyObject_SetItem(ts, modules.value(), name, m)
}

// _PyImport_SetModuleString sets sys.modules[name] = m.
func _PyImport_SetModuleString(ts *ThreadState, name string, m Value) int {
	modules := get_modules_dict(ts, true)
	return PyMapping_SetItemString(ts, modules.value(), name, m)
}

// import_get_module returns sys.modules[name], or NULL (with an exception
// only on error).
func import_get_module(ts *ThreadState, name Value) Value {
	modules := get_modules_dict(ts, false)
	if modules == nil {
		return NULL
	}
	var m Value
	PyMapping_GetOptionalItem(ts, modules.value(), name, &m)
	return m
}

// get_importtime_name returns the name of a module as -X importtime prints
// it: UTF-8 with the surrogates and the other characters that UTF-8 cannot
// hold written as backslash escapes, or "?" when that fails.
func get_importtime_name(ts *ThreadState, name Value) string {
	exc := PyErr_GetRaisedException(ts)
	encoded := PyUnicode_AsEncodedString(ts, name, cstr("utf-8"),
		cstr("backslashreplace"))
	result := "?"
	if encoded.IsNULL() {
		PyErr_Clear(ts)
	} else {
		result = PyBytes_AS_STRING(encoded)
	}
	PyErr_SetRaisedException(ts, exc)
	return result
}

// import_ensure_initialized waits until the module mod, which another
// thread may be importing, is initialized.
func import_ensure_initialized(ts *ThreadState, interp *Interpreter, mod, name Value) int {
	var spec, value Value

	/* Optimization: only call _bootstrap._lock_unlock_module() if
	   __spec__._initializing is true.
	   NOTE: because of this, initializing must be set *before*
	   stuffing the new module in sys.modules.
	*/
	rc := PyObject_GetOptionalAttr(ts, mod, _Py_ID.__spec__.value(), &spec)
	if rc > 0 {
		rc = _PyModuleSpec_IsInitializing(ts, spec)
	}
	if rc == 0 {
		goto done
	} else if rc < 0 {
		return rc
	}

	/* Wait until module is done importing. */
	// orochi: a module can only be initializing once importlib is
	// installed; before, there is no importlib to wait with.
	if interp.importlib.IsNULL() {
		goto done
	}
	value = PyObject_CallMethodOneArg(ts, interp.importlib, _Py_ID._lock_unlock_module.value(), name)
	if value.IsNULL() {
		return -1
	}

done:
	/* When -X importtime=2, print an import time entry even if an
	   imported module has already been loaded.
	*/
	if _PyInterpreterState_GetConfig(interp).ImportTime == 2 {
		_IMPORT_TIME_HEADER(interp)
		import_level := importsOf(interp).findAndLoad.importLevel
		fmt.Fprintf(sysConfigStderr(interp), "import time: cached    | cached     | %*s\n",
			import_level*2, get_importtime_name(ts, name))
	}

	return rc
}

// PyImport_GetModule returns sys.modules[name] once it is initialized, or
// NULL.
func PyImport_GetModule(ts *ThreadState, name Value) Value {
	mod := import_get_module(ts, name)
	if !mod.IsNULL() && !Is(mod, Py_None) {
		if import_ensure_initialized(ts, ts.interp, mod, name) < 0 {
			remove_importlib_frames(ts)
			return NULL
		}
		/* Verify the module is still in sys.modules. Another thread may have
		   removed it (due to import failure) between our import_get_module()
		   call and the _initializing check in import_ensure_initialized(). */
		mod_check := import_get_module(ts, name)
		if !Is(mod_check, mod) {
			if PyErr_Occurred(ts) != nil {
				remove_importlib_frames(ts)
				return NULL
			}
			/* The module was removed or replaced. Return NULL to report
			   "not found" rather than trying to keep up with racing
			   modifications to sys.modules; returning the new value would
			   require looping to redo the ensure_initialized check. */
			return NULL
		}
	}
	return mod
}

/* Get the module object corresponding to a module name.
   First check the modules dictionary if there's one there,
   if not, create a new one and insert it in the modules dictionary. */

// import_add_module_lock_held returns modules[name], first making it a
// new module when it is not a module.
func import_add_module_lock_held(ts *ThreadState, modules, name Value) Value {
	var m Value
	if PyMapping_GetOptionalItem(ts, modules, name, &m) < 0 {
		return NULL
	}
	if !m.IsNULL() && PyModule_Check(m) {
		return m
	}
	m = PyModule_NewObject(ts, name)
	if m.IsNULL() {
		return NULL
	}
	if PyObject_SetItem(ts, modules, name, m) != 0 {
		return NULL
	}

	return m
}

// import_add_module returns sys.modules[name], first making it a new
// module when it is not a module.
func import_add_module(ts *ThreadState, name Value) Value {
	modules := get_modules_dict(ts, false)
	if modules == nil {
		return NULL
	}
	// orochi: no critical section (Py_BEGIN_CRITICAL_SECTION), which is
	// for the free-threaded build.
	return import_add_module_lock_held(ts, modules.value(), name)
}

// PyImport_AddModuleRef returns sys.modules[name], making it a new module
// when it is not a module.
func PyImport_AddModuleRef(ts *ThreadState, name string) Value {
	name_obj := PyUnicode_FromString(name)
	module := import_add_module(ts, name_obj)
	return module
}

// PyImport_AddModuleObject returns sys.modules[name], making it a new
// module when it is not a module. orochi: CPython returns a borrowed
// reference, which it checks through a weak reference that sys.modules
// still holds the module ("sys.modules does not hold a strong reference to
// the module"); Go's collector keeps the module alive for the caller, so
// there is nothing to check.
func PyImport_AddModuleObject(ts *ThreadState, name Value) Value {
	mod := import_add_module(ts, name)
	if mod.IsNULL() {
		return NULL
	}
	return mod /* borrowed reference */
}

// PyImport_AddModule is PyImport_AddModuleObject with the name as a Go
// string.
func PyImport_AddModule(ts *ThreadState, name string) Value {
	nameobj := PyUnicode_FromString(name)
	module := PyImport_AddModuleObject(ts, nameobj)
	return module
}

/* Remove name from sys.modules, if it's there.
 * Can be called with an exception raised.
 * If fail to remove name a new exception will be chained with the old
 * exception, otherwise the old exception is preserved.
 */
func remove_module(ts *ThreadState, name Value) {
	exc := PyErr_GetRaisedException(ts)

	modules := get_modules_dict(ts, true).value()
	if PyDict_CheckExact(modules) {
		// Error is reported to the caller
		PyDict_Pop(ts, modules, name, nil)
	} else if PyObject_DelItem(ts, modules, name) < 0 { // PyMapping_DelItem
		if PyErr_ExceptionMatches(ts, PyExc_KeyError) {
			PyErr_Clear(ts)
		}
	}

	_PyErr_ChainExceptions1(ts, exc)
}

/************************************/
/* per-interpreter modules-by-index */
/************************************/

// _PyImport_GetNextModuleIndex returns a new module index.
func _PyImport_GetNextModuleIndex() int {
	return int(_PyRuntime_imports.lastModuleIndex.Add(1))
}

// moduleDefIndexes holds the indexes of the module definitions (CPython's
// def->m_base.m_index, which PyModuleDef_Init sets from
// _PyImport_GetNextModuleIndex the first time a definition is
// initialized). orochi: PyModuleDef has no m_base (see the top of the
// file), so the indexes are kept here, for the process, as the
// definitions are the process's; a definition gets its index the first
// time it is wanted.
var moduleDefIndexes struct {
	mu sync.Mutex
	m  map[*PyModuleDef]int
}

// _get_module_index_from_def returns the module index of def.
func _get_module_index_from_def(def *PyModuleDef) int {
	moduleDefIndexes.mu.Lock()
	defer moduleDefIndexes.mu.Unlock()
	index, ok := moduleDefIndexes.m[def]
	if !ok {
		// orochi: PyModuleDef_Init's part (see moduleDefIndexes).
		if moduleDefIndexes.m == nil {
			moduleDefIndexes.m = make(map[*PyModuleDef]int)
		}
		index = _PyImport_GetNextModuleIndex()
		moduleDefIndexes.m[def] = index
	}
	return index
}

// _modules_by_index_check returns why index is not an index of the
// interpreter's modules_by_index, or "" when it is (C's NULL).
func _modules_by_index_check(interp *Interpreter, index int) string {
	if index <= 0 {
		return "invalid module index"
	}
	if importsOf(interp).modulesByIndex == nil {
		return "Interpreters module-list not accessible."
	}
	if index >= PyList_GET_SIZE(importsOf(interp).modulesByIndex) {
		return "Module index out of bounds."
	}
	return ""
}

// _modules_by_index_get returns the module of the index, or NULL.
func _modules_by_index_get(interp *Interpreter, index int) Value {
	if _modules_by_index_check(interp, index) != "" {
		return NULL
	}
	res := PyList_GET_ITEM(importsOf(interp).modulesByIndex, index)
	if Is(res, Py_None) {
		return NULL
	}
	return res
}

// _modules_by_index_set makes module the module of the index.
func _modules_by_index_set(ts *ThreadState, interp *Interpreter, index int, module Value) int {
	if importsOf(interp).modulesByIndex == nil {
		importsOf(interp).modulesByIndex = PyList_New(0)
	}

	for PyList_GET_SIZE(importsOf(interp).modulesByIndex) <= index {
		if PyList_Append(ts, importsOf(interp).modulesByIndex.value(), Py_None) < 0 {
			return -1
		}
	}

	return PyList_SetItem(ts, importsOf(interp).modulesByIndex.value(), index, module)
}

// _modules_by_index_clear_one forgets the module of the index.
func _modules_by_index_clear_one(ts *ThreadState, interp *Interpreter, index int) int {
	err := _modules_by_index_check(interp, index)
	if err != "" {
		Py_FatalError("_modules_by_index_clear_one: " + err)
		return -1
	}
	return PyList_SetItem(ts, importsOf(interp).modulesByIndex.value(), index, Py_None)
}

// PyState_FindModule returns the module of the definition module in the
// interpreter of ts, or NULL.
func PyState_FindModule(ts *ThreadState, module *PyModuleDef) Value {
	interp := ts.interp
	if module.MExec != nil || module.MSlots != nil { // module->m_slots
		return NULL
	}
	index := _get_module_index_from_def(module)
	return _modules_by_index_get(interp, index)
}

// _PyState_AddModule() has been completely removed from the C-API
// (and was removed from the limited API in 3.6).  However, we're
// playing it safe and keeping it around for any stable ABI extensions
// built against 3.2-3.5.
func _PyState_AddModule(ts *ThreadState, module Value, def *PyModuleDef) int {
	if def == nil {
		return -1
	}
	if def.MExec != nil || def.MSlots != nil { // def->m_slots
		PyErr_SetString(ts, PyExc_SystemError,
			"PyState_AddModule called on module with slots")
		return -1
	}
	index := _get_module_index_from_def(def)
	return _modules_by_index_set(ts, ts.interp, index, module)
}

// PyState_AddModule makes module the module of the definition def in the
// interpreter of ts.
func PyState_AddModule(ts *ThreadState, module Value, def *PyModuleDef) int {
	if def == nil {
		Py_FatalError("PyState_AddModule: module definition is NULL")
		return -1
	}

	if def.MExec != nil || def.MSlots != nil { // def->m_slots
		PyErr_SetString(ts, PyExc_SystemError,
			"PyState_AddModule called on module with slots")
		return -1
	}

	interp := ts.interp
	index := _get_module_index_from_def(def)
	if importsOf(interp).modulesByIndex != nil &&
		index < PyList_GET_SIZE(importsOf(interp).modulesByIndex) &&
		Is(module, PyList_GET_ITEM(importsOf(interp).modulesByIndex, index)) {
		// _Py_FatalErrorFormat(__func__, "module %p already added", module)
		Py_FatalError(fmt.Sprintf("PyState_AddModule: module %p already added", module.O))
		return -1
	}

	return _modules_by_index_set(ts, interp, index, module)
}

// PyState_RemoveModule forgets the module of the definition def in the
// interpreter of ts.
func PyState_RemoveModule(ts *ThreadState, def *PyModuleDef) int {
	if def.MExec != nil || def.MSlots != nil { // def->m_slots
		PyErr_SetString(ts, PyExc_SystemError,
			"PyState_RemoveModule called on module with slots")
		return -1
	}
	index := _get_module_index_from_def(def)
	return _modules_by_index_clear_one(ts, ts.interp, index)
}

// Used by finalize_modules()
func _PyImport_ClearModulesByIndex(ts *ThreadState, interp *Interpreter) {
	if importsOf(interp).modulesByIndex == nil {
		return
	}

	// orochi: there are no saved copies of module dicts (m_copy) to clean
	// up (see the top of the file).

	/* Setting modules_by_index to NULL could be dangerous, so we
	   clear the list instead. */
	if PyList_SetSlice(ts, importsOf(interp).modulesByIndex.value(),
		0, PyList_GET_SIZE(importsOf(interp).modulesByIndex),
		NULL) != 0 {
		PyErr_FormatUnraisable(ts, "Exception ignored while clearing interpreters module list")
	}
}

/*********************/
/* extension modules */
/*********************/

/* Common implementation for _imp.exec_dynamic and _imp.exec_builtin */
func exec_builtin_or_dynamic(ts *ThreadState, mod Value) int {
	if !PyModule_Check(mod) {
		return 0
	}

	def := PyModule_GetDef(ts, mod)
	if def == nil {
		return 0
	}

	state := PyModule_GetState(ts, mod)
	if state != nil {
		/* Already initialized; skip reload */
		return 0
	}

	// orochi: PyModule_FromDef ran the definition's exec function when it
	// made the module (create_builtin), unless the definition has
	// MExecLate, whose exec function sets the state.
	if def.MExecLate {
		return PyModule_ExecDef(ts, mod, def)
	}
	return 0
}

/*****************************/
/* single-phase init modules */
/*****************************/

// The parts of Python/importdl.c (and Include/internal/pycore_importdl.h)
// that create_builtin uses.

// _Py_ext_module_origin is where an extension module comes from.
type _Py_ext_module_origin int

const (
	_Py_ext_module_origin_CORE    _Py_ext_module_origin = 1
	_Py_ext_module_origin_BUILTIN _Py_ext_module_origin = 2
	_Py_ext_module_origin_DYNAMIC _Py_ext_module_origin = 3
)

// _Py_ext_module_loader_info describes the module to load. orochi: the
// fields for shared libraries (filename_encoded, hook_prefix and
// newcontext) are left out.
type _Py_ext_module_loader_info struct {
	filename     Value
	name         Value
	name_encoded Value
	/* path is always a borrowed ref of name or filename,
	 * depending on if it's builtin or not. */
	path   Value
	origin _Py_ext_module_origin
}

// _Py_ext_module_loader_info_init_for_builtin sets info for the built-in
// module name.
func _Py_ext_module_loader_info_init_for_builtin(ts *ThreadState, info *_Py_ext_module_loader_info, name Value) int {
	name_encoded := PyUnicode_AsEncodedString(ts, name, cstr("ascii"), cstring{})
	if name_encoded.IsNULL() {
		return -1
	}

	*info = _Py_ext_module_loader_info{
		name:         name,
		name_encoded: name_encoded,
		/* We won't need filename. */
		path:   name,
		origin: _Py_ext_module_origin_BUILTIN,
	}
	return 0
}

// _Py_ext_module_loader_result_error_kind is how running an init function
// failed. orochi: ERR_UNINITIALIZED and ERR_NONASCII_NOT_MULTIPHASE,
// which concern the PyModuleDef that a multi-phase init function returns,
// do not apply: an init function returns a module.
type _Py_ext_module_loader_result_error_kind int

const (
	_Py_ext_module_loader_result_EXCEPTION _Py_ext_module_loader_result_error_kind = iota
	_Py_ext_module_loader_result_ERR_MISSING
	_Py_ext_module_loader_result_ERR_UNREPORTED_EXC
	_Py_ext_module_loader_result_ERR_NOT_MODULE
	_Py_ext_module_loader_result_ERR_MISSING_DEF
)

type _Py_ext_module_loader_result_error struct {
	kind _Py_ext_module_loader_result_error_kind
	exc  Value
}

// _Py_ext_module_loader_result is the result of running an init function.
// orochi: it has no kind (single-phase or multi-phase): see
// import_run_extension.
type _Py_ext_module_loader_result struct {
	def    *PyModuleDef
	module Value
	err    *_Py_ext_module_loader_result_error
	_err   _Py_ext_module_loader_result_error
}

func _Py_ext_module_loader_result_clear(res *_Py_ext_module_loader_result) {
	/* Instead, the caller should have called
	 * _Py_ext_module_loader_result_apply_error(). */
	*res = _Py_ext_module_loader_result{}
}

func _Py_ext_module_loader_result_set_error(ts *ThreadState, res *_Py_ext_module_loader_result,
	kind _Py_ext_module_loader_result_error_kind) {
	res.err = &res._err
	*res.err = _Py_ext_module_loader_result_error{
		kind: kind,
		exc:  PyErr_GetRaisedException(ts),
	}
}

// _Py_ext_module_loader_result_apply_error raises the error of res, for
// the module name.
func _Py_ext_module_loader_result_apply_error(ts *ThreadState, res *_Py_ext_module_loader_result, name string) {
	err := *res.err
	res.err = nil

	/* We're otherwise done with the result at this point. */
	_Py_ext_module_loader_result_clear(res)

	var msg string
	switch err.kind {
	case _Py_ext_module_loader_result_EXCEPTION:
	case _Py_ext_module_loader_result_ERR_MISSING:
		msg = "initialization of %s failed without raising an exception"
	case _Py_ext_module_loader_result_ERR_UNREPORTED_EXC:
		msg = "initialization of %s raised unreported exception"
	case _Py_ext_module_loader_result_ERR_NOT_MODULE:
		msg = "initialization of %s did not return an extension module"
	case _Py_ext_module_loader_result_ERR_MISSING_DEF:
		msg = "initialization of %s did not return a valid extension module"
	default:
		/* We added a new error kind but forgot to add it to this switch. */
		PyErr_Format(ts, PyExc_SystemError, "loading %s failed due to init function", name)
		return
	}

	if !err.exc.IsNULL() {
		PyErr_SetRaisedException(ts, err.exc)
		err.exc = NULL /* PyErr_SetRaisedException() stole our reference. */
		if msg != "" {
			_PyErr_FormatFromCause(ts, PyExc_SystemError, msg, name)
		}
	} else {
		PyErr_Format(ts, PyExc_SystemError, msg, name)
	}
}

// _PyImport_RunModInitFunc runs the init function p0 of the module of info
// and validates its result into *p_res.
// orochi: an init function returns the module that PyModule_FromDef made
// and executed, not a PyModuleDef (multi-phase init): the result is
// validated as CPython validates the module that a single-phase init
// function returns. There is no package context to set (it is for the
// single-phase modules of shared libraries).
func _PyImport_RunModInitFunc(ts *ThreadState, p0 func(*ThreadState) Value,
	info *_Py_ext_module_loader_info, p_res *_Py_ext_module_loader_result) int {
	var res _Py_ext_module_loader_result

	/* Call the module init function. */

	m := p0(ts)

	/* Validate the result (and populate "res". */

	if m.IsNULL() {
		if PyErr_Occurred(ts) != nil {
			_Py_ext_module_loader_result_set_error(ts,
				&res, _Py_ext_module_loader_result_EXCEPTION)
		} else {
			_Py_ext_module_loader_result_set_error(ts,
				&res, _Py_ext_module_loader_result_ERR_MISSING)
		}
		goto error
	} else if PyErr_Occurred(ts) != nil {
		_Py_ext_module_loader_result_set_error(ts,
			&res, _Py_ext_module_loader_result_ERR_UNREPORTED_EXC)
		goto error
	}

	res.module = m

	if !PyModule_Check(m) {
		_Py_ext_module_loader_result_set_error(ts,
			&res, _Py_ext_module_loader_result_ERR_NOT_MODULE)
		goto error
	}

	res.def = asModule(m).mdDef // _PyModule_GetDef(m)
	if res.def == nil {
		PyErr_Clear(ts)
		_Py_ext_module_loader_result_set_error(ts,
			&res, _Py_ext_module_loader_result_ERR_MISSING_DEF)
		goto error
	}

	*p_res = res
	return 0

error:
	res.module = NULL
	res.def = nil
	*p_res = res
	p_res.err = &p_res._err
	return -1
}

// check_multi_interp_extensions reports whether the interpreter refuses
// the modules that do not support it (the single-phase modules, and the
// modules that do not support subinterpreters, or their own GIL).
func check_multi_interp_extensions(interp *Interpreter) bool {
	override := importsOf(interp).overrideMultiInterpExtensionsCheck
	if override < 0 {
		return false
	} else if override > 0 {
		return true
	} else if _PyInterpreterState_HasFeature(interp, Py_RTFLAGS_MULTI_INTERP_EXTENSIONS) {
		return true
	}
	return false
}

// _PyImport_CheckSubinterpIncompatibleExtensionAllowed raises ImportError
// when the interpreter of ts refuses the single-phase module name.
func _PyImport_CheckSubinterpIncompatibleExtensionAllowed(ts *ThreadState, name string) int {
	interp := ts.interp
	if check_multi_interp_extensions(interp) {
		PyErr_Format(ts, PyExc_ImportError,
			"module %s does not support loading in subinterpreters",
			name)
		return -1
	}
	return 0
}

// get_core_module_dict returns the copy of the dict of the core module
// name (sys or builtins) that the interpreter made at its start-up, or
// NULL for another module. orochi: also NULL while the interpreter has no
// copy (see sysdict_copy), where C's pointer would be NULL: create_builtin
// then gives the module of sys.modules (see create_builtin).
func get_core_module_dict(interp *Interpreter, name, path Value) Value {
	/* Only builtin modules are core. */
	if Is(path, name) {
		if PyUnicode_CompareWithASCIIString(asStr(name), "sys") == 0 {
			if d := sysdict_copy(interp); d != nil {
				return d.value()
			}
			return NULL
		}
		if PyUnicode_CompareWithASCIIString(asStr(name), "builtins") == 0 {
			if d := builtins_copy(interp); d != nil {
				return d.value()
			}
			return NULL
		}
	}
	return NULL
}

// sysdict_copy returns interp->sysdict_copy, the copy of the dict of sys
// that _PySys_Create makes before it adds modules to it.
func sysdict_copy(interp *Interpreter) *DictObject { return interp.sysdictCopy }

// builtins_copy returns interp->builtins_copy, the copy of the dict of
// builtins that pycore_init_builtins makes.
func builtins_copy(interp *Interpreter) *DictObject { return interp.builtinsCopy }

// is_core_module reports whether name is a core module. orochi: CPython
// uses it in assertions only.
func is_core_module(interp *Interpreter, name, path Value) bool {
	/* This might be called before the core dict copies are in place,
	   so we can't rely on get_core_module_dict() here. */
	if Is(path, name) {
		if PyUnicode_CompareWithASCIIString(asStr(name), "sys") == 0 {
			return true
		}
		if PyUnicode_CompareWithASCIIString(asStr(name), "builtins") == 0 {
			return true
		}
	}
	return false
}

/* For multi-phase init modules, the module is finished
 * by PyModule_FromDefAndSpec(). */
func finish_singlephase_extension(ts *ThreadState, mod Value, def *PyModuleDef,
	name, modules Value) int {
	// orochi: CPython reads the index from the extensions cache's entry
	// for the module (_get_cached_module_index), which is the index of its
	// definition def.
	index := _get_module_index_from_def(def)
	if _modules_by_index_set(ts, ts.interp, index, mod) < 0 {
		return -1
	}

	if !modules.IsNULL() {
		if PyObject_SetItem(ts, modules, name, mod) < 0 {
			return -1
		}
	}

	return 0
}

// reload_singlephase_extension makes the single-phase module of info
// again in the interpreter of ts from m_copy, the copy of its dict.
// orochi: only the core modules get here (see import_find_extension),
// which do not support repeated initialization (m_size == -1, CPython's
// first branch), and the copy is get_core_module_dict's.
func reload_singlephase_extension(ts *ThreadState, m_copy Value, info *_Py_ext_module_loader_info) Value {
	var mod Value

	/* It may have been successfully imported previously
	   in an interpreter that allows legacy modules
	   but is not allowed in the current interpreter. */
	name_buf := PyUnicode_AsUTF8(asStr(info.name))
	if _PyImport_CheckSubinterpIncompatibleExtensionAllowed(ts, name_buf) < 0 {
		return NULL
	}

	modules := get_modules_dict(ts, true)
	/* Module does not support repeated initialization */
	mod = import_add_module(ts, info.name)
	if mod.IsNULL() {
		return NULL
	}
	mdict := PyModule_GetDict(ts, mod)
	if mdict.IsNULL() {
		return NULL
	}
	rc := PyDict_Update(ts, mdict, m_copy)
	if rc < 0 {
		return NULL
	}
	/* We can't set mod->md_def if it's missing,
	 * because _PyImport_ClearModulesByIndex() might break
	 * due to violating interpreter isolation.
	 * See the note in set_cached_m_dict().
	 * Until that is solved, we leave md_def set to NULL. */

	// orochi: the index is that of the module's definition, which the
	// extensions cache holds in CPython; a module that import_add_module
	// has just made has no definition, and keeps no index here.
	if def := asModule(mod).mdDef; def != nil {
		index := _get_module_index_from_def(def)
		if _modules_by_index_set(ts, ts.interp, index, mod) < 0 {
			PyObject_DelItem(ts, modules.value(), info.name) // PyMapping_DelItem
			return NULL
		}
	}

	return mod
}

// import_find_extension returns the single-phase module of info, made
// again in the interpreter of ts, or NULL (with an exception on error)
// when it is not one.
// orochi: CPython looks the module up in the extensions cache, which
// holds the single-phase modules that an interpreter has loaded; orochi's
// only single-phase modules are the core modules, and there is no cache
// (see the top of the file): a module is found when it is a core module
// whose dict the interpreter has copied (get_core_module_dict).
func import_find_extension(ts *ThreadState, info *_Py_ext_module_loader_info) Value {
	/* Only single-phase init modules will be in the cache. */
	m_copy := get_core_module_dict(ts.interp, info.name, info.path)
	if m_copy.IsNULL() {
		return NULL
	}

	/* It may have been successfully imported previously
	   in an interpreter that allows legacy modules
	   but is not allowed in the current interpreter. */
	name_buf := PyUnicode_AsUTF8(asStr(info.name))
	if _PyImport_CheckSubinterpIncompatibleExtensionAllowed(ts, name_buf) < 0 {
		return NULL
	}

	mod := reload_singlephase_extension(ts, m_copy, info)
	if mod.IsNULL() {
		return NULL
	}

	verbose := _PyInterpreterState_GetConfig(ts.interp).Verbose
	if verbose != 0 {
		PySys_FormatStderr(ts, "import %U # previously loaded (%R)\n",
			info.name, info.path)
	}

	return mod
}

// import_run_extension runs the init function p0 of the module of info and
// returns the module.
// orochi: the module is a built-in one (there is no dynamic loading),
// which the init function returns made and executed: as the module of a
// multi-phase init module (PyModule_FromDefAndSpec), it is returned as it
// is, neither recorded (update_global_state_for_extension) nor put in
// sys.modules (finish_singlephase_extension). The init function runs in
// the interpreter of ts, as a multi-phase module's does
// (switch_to_main_interpreter is for single-phase modules), and its
// PyModule_FromDef checks whether the interpreter takes the module;
// spec and modules are not used.
func import_run_extension(ts *ThreadState, p0 func(*ThreadState) Value,
	info *_Py_ext_module_loader_info, spec, modules Value) Value {
	var mod Value
	name_buf := PyBytes_AS_STRING(info.name_encoded)

	var res _Py_ext_module_loader_result
	rc := _PyImport_RunModInitFunc(ts, p0, info, &res)
	if rc < 0 {
		_Py_ext_module_loader_result_apply_error(ts, &res, name_buf)
		return NULL
	}

	mod = res.module
	_Py_ext_module_loader_result_clear(&res)
	return mod
}

/*******************/
/* builtin modules */
/*******************/

// _PyImport_FixupBuiltin records the core module mod (sys or builtins)
// made at the start-up of the interpreter of ts, and puts it in modules
// (sys.modules) when it is not NULL.
func _PyImport_FixupBuiltin(ts *ThreadState, mod Value, name string, modules Value) int {
	res := -1

	nameobj := PyUnicode_InternFromString(ts, name).value()

	def := PyModule_GetDef(ts, mod)
	if def == nil {
		PyErr_BadInternalCall(ts)
		goto finally
	}

	/* We only use _PyImport_FixupBuiltin() for the core builtin modules
	 * (sys and builtins).  These modules are single-phase init with no
	 * module state, but we also don't populate def->m_base.m_copy
	 * for them. */

	// orochi: CPython adds the module's definition to the extensions
	// cache here (update_global_state_for_extension), which is left out
	// (see the top of the file): import_find_extension finds the core
	// modules without it.

	if finish_singlephase_extension(ts, mod, def, nameobj, modules) < 0 {
		goto finally
	}

	res = 0

finally:
	return res
}

/* Helper to test for built-in module */

// is_builtin returns 1 when name is a built-in module, -1 when it is one
// that cannot be made again (sys and builtins), and 0 otherwise. orochi: also
// 0 for the extension modules of embedded packages.
func is_builtin(ts *ThreadState, name Value) int {
	inittab := INITTAB(ts)
	for i := range inittab {
		if inittab[i].isBuiltin() && _PyUnicode_EqualToASCIIString(asStr(name), inittab[i].name) {
			if inittab[i].initfunc == nil {
				return -1
			} else {
				return 1
			}
		}
	}
	return 0
}

// create_builtin returns the built-in module name, made for spec, or NULL
// with an exception.
func create_builtin(ts *ThreadState, name, spec Value) Value {
	var info _Py_ext_module_loader_info
	if _Py_ext_module_loader_info_init_for_builtin(ts, &info, name) < 0 {
		return NULL
	}

	mod := import_find_extension(ts, &info)
	if !mod.IsNULL() {
		return mod
	} else if PyErr_Occurred(ts) != nil {
		return NULL
	}

	// orochi: there is no entry of the extensions cache to delete (see the
	// top of the file).

	var found *_inittab
	inittab := INITTAB(ts)
	for i := range inittab {
		if _PyUnicode_EqualToASCIIString(asStr(info.name), inittab[i].name) {
			found = &inittab[i]
		}
	}
	if found == nil {
		// not found
		_PyErr_SetModuleNotFoundError(ts, name)
		return NULL
	}

	p0 := found.initfunc
	if p0 == nil {
		/* Cannot re-init internal module ("sys" or "builtins") */
		return import_add_module(ts, info.name)
	}

	/* Now load it. */
	mod = import_run_extension(ts, p0, &info, spec, get_modules_dict(ts, true).value())
	return mod
}

/*****************************/
/* the builtin modules table */
/*****************************/

/* API for embedding applications that want to add their own entries
   to the table of built-in modules.  This should normally be called
   *before* Py_Initialize().  When the table resize fails, -1 is
   returned and the existing table is unchanged.

   After a similar function by Just van Rossum. */

// PyImport_ExtendInittab adds the modules of newtab to the table of
// built-in modules. orochi: newtab is a slice, not a table that ends with
// an entry without a name, and a module that is in the table already is
// a mistake of the program (a panic), where CPython lets the last entry of
// the name make the module.
func PyImport_ExtendInittab(newtab []_inittab) int {
	if _PyRuntime_imports.inittabCopied.Load() {
		Py_FatalError("PyImport_ExtendInittab: PyImport_ExtendInittab() may not be called after Py_Initialize()")
	}

	/* Count the number of entries in both tables */
	n := len(newtab)
	if n == 0 {
		return 0 /* Nothing to do */
	}
	for _, e := range newtab {
		for _, p := range PyImport_Inittab {
			if p.name == e.name {
				panic("orochi: the built-in module " + e.name + " is added twice")
			}
		}
	}

	/* Copy the tables into the new memory. */
	// orochi: the table grows as a slice grows, as C's realloc grows it:
	// the Go file of each module adds it from an init function, so that a
	// new copy for each would copy the table once per module.
	PyImport_Inittab = append(PyImport_Inittab, newtab...)
	return 0
}

/* Shorthand to add a single entry given a name and a function */

// PyImport_AppendInittab adds the module name, made by initfunc, to the
// built-in modules. orochi: the Go file of a module calls it from an init
// function, as Modules/config.c lists the module.
func PyImport_AppendInittab(name string, initfunc func(ts *ThreadState) Value) int {
	if _PyRuntime_imports.inittabCopied.Load() {
		Py_FatalError("PyImport_AppendInittab: PyImport_AppendInittab() may not be called after Py_Initialize()")
	}

	newtab := []_inittab{{name: name, initfunc: initfunc}}

	return PyImport_ExtendInittab(newtab)
}

/* the internal table */

// init_builtin_modules_table makes the runtime's copy of the table of
// built-in modules. orochi: the copy of a run has the run's own built-in
// modules too (PyConfig.BuiltinModules), after PyImport_Inittab's, and then
// its extension modules (_PyRuntimeState.extensions).
func init_builtin_modules_table(runtime *_PyRuntimeState, config *PyConfig) int {
	_PyRuntime_imports.inittabCopied.Store(true)
	/* Make the copy. */
	copied := make([]_inittab, 0, len(PyImport_Inittab)+len(config.BuiltinModules))
	copied = append(copied, PyImport_Inittab...)
	for _, m := range config.BuiltinModules {
		for _, e := range copied {
			if e.name == m.Name {
				return -1
			}
		}
		copied = append(copied, _inittab{name: m.Name, initfunc: m.Init})
	}
	for _, m := range runtime.extensions {
		copied = append(copied, _inittab{name: m.Name, initfunc: m.Init, embedded: true})
	}
	runtime.packageSets = nil
	for _, m := range slices.Concat(config.BuiltinModules, runtime.extensions) {
		if m.Packages != nil {
			runtime.packageSets = append(runtime.packageSets, m.Packages)
		}
	}
	runtime.importsInittab = copied
	return 0
}

// _PyImport_GetBuiltinModuleNames returns the list of the names of the
// built-in modules. orochi: without the extension modules of embedded packages and
// the private modules.
func _PyImport_GetBuiltinModuleNames(ts *ThreadState) Value {
	list := PyList_New(0).value()
	inittab := INITTAB(ts)
	for i := range inittab {
		if !inittab[i].isBuiltin() {
			continue
		}
		name := PyUnicode_FromString(inittab[i].name)
		if PyList_Append(ts, list, name) < 0 {
			return NULL
		}
	}
	return list
}

/********************/
/* the magic number */
/********************/

// PYC_MAGIC_NUMBER is the magic number of the pyc files (CPython's is in
// Include/internal/pycore_magic_number.h).
// orochi: the code objects of orochi hold orochi's bytecode, so its pyc
// files must never be taken for CPython's, nor CPython's for orochi's:
// the number is orochi's own, 0x778e (30606), whose two bytes, in
// little-endian order, are "\x8ew", so that orochi's pyc files start with
// b"\x8ew\r\n". CPython's numbers (the list of pycore_magic_number.h) are
// 20121 (Python 1.5), 50428 to 62211 (Python 1.6 to 2.7) and 3000 and up
// (Python 3; from 3.11, Python 3.n starts with 2900+50n: 3.14 has 3627),
// none of them between 0x7700 and 0x77ff (30464 to 30719), which Python 3
// would reach at 3.551. Change it within that range whenever the format of
// orochi's code objects in pyc files changes, or a compiler fix changes the
// code made of some source, which earlier pyc files would keep.
const PYC_MAGIC_NUMBER = 0x778e

// PYC_MAGIC_NUMBER_TOKEN is equivalent to converting PYC_MAGIC_NUMBER to
// 2 bytes (little-endian) and then appending b'\r\n'.
const PYC_MAGIC_NUMBER_TOKEN = uint32(PYC_MAGIC_NUMBER) | uint32('\r')<<16 | uint32('\n')<<24

/* Helper for pythonrun.c -- return magic number and tag. */

// PyImport_GetMagicNumber returns the magic number of the pyc files, with
// the b"\r\n" that follows it, as an int.
func PyImport_GetMagicNumber() int64 {
	return int64(PYC_MAGIC_NUMBER_TOKEN)
}

// PyImport_GetMagicTag returns the tag of the pyc files
// (sys.implementation.cache_tag).
func PyImport_GetMagicTag() string {
	return _PySys_ImplCacheTag
}

/*********************************/
/* a Python module's code object */
/*********************************/

/* Execute a code object in a module and return the module object
 * WITH INCREMENTED REFERENCE COUNT.  If an error occurs, name is
 * removed from sys.modules, to avoid leaving damaged module objects
 * in sys.modules.  The caller may wish to restore the original
 * module object (if any) in this case; PyImport_ReloadModule is an
 * example.
 *
 * Note that PyImport_ExecCodeModuleWithPathnames() is the preferred, richer
 * interface.  The other two exist primarily for backward compatibility.
 */
func PyImport_ExecCodeModule(ts *ThreadState, name string, co Value) Value {
	return PyImport_ExecCodeModuleWithPathnames(ts,
		name, co, "", "")
}

// PyImport_ExecCodeModuleEx is PyImport_ExecCodeModule with the path of
// the module's file.
func PyImport_ExecCodeModuleEx(ts *ThreadState, name string, co Value, pathname string) Value {
	return PyImport_ExecCodeModuleWithPathnames(ts,
		name, co, pathname, "")
}

// PyImport_ExecCodeModuleWithPathnames runs the code object co in the
// module name, whose file is pathname and whose compiled file is
// cpathname. orochi: an empty pathname or cpathname is C's NULL.
func PyImport_ExecCodeModuleWithPathnames(ts *ThreadState, name string, co Value,
	pathname, cpathname string) Value {
	var m, pathobj, cpathobj, external Value

	nameobj := PyUnicode_FromString(name)

	if cpathname != "" {
		cpathobj = PyUnicode_DecodeFSDefault(ts, cpathname)
		if cpathobj.IsNULL() {
			goto error
		}
	} else {
		cpathobj = NULL
	}

	if pathname != "" {
		pathobj = PyUnicode_DecodeFSDefault(ts, pathname)
		if pathobj.IsNULL() {
			goto error
		}
	} else if !cpathobj.IsNULL() {
		interp := ts.interp

		if interp == nil {
			Py_FatalError("PyImport_ExecCodeModuleWithPathnames: no current interpreter")
		}

		// orochi: PyObject_GetAttrString does not take NULL: before
		// importlib is installed, this fails as PyObject_CallMethod does
		// for NULL.
		if interp.importlib.IsNULL() {
			external = null_error(ts)
		} else {
			external = PyObject_GetAttrString(ts, interp.importlib,
				"_bootstrap_external")
		}
		if !external.IsNULL() {
			pathobj = PyObject_CallMethodOneArg(ts,
				external, _Py_ID._get_sourcefile.value(), cpathobj)
		}
		if pathobj.IsNULL() {
			PyErr_Clear(ts)
		}
	} else {
		pathobj = NULL
	}

	m = PyImport_ExecCodeModuleObject(ts, nameobj, co, pathobj, cpathobj)
error:
	return m
}

// module_dict_for_exec returns the dict of the module name of sys.modules,
// made if need be, with __builtins__.
func module_dict_for_exec(ts *ThreadState, name Value) Value {
	m := import_add_module(ts, name)
	if m.IsNULL() {
		return NULL
	}
	/* If the module is being reloaded, we get the old module back
	   and re-use its dict to exec the new code. */
	d := PyModule_GetDict(ts, m)
	r := PyDict_Contains(ts, d, _Py_ID.__builtins__.value())
	if r == 0 {
		r = PyDict_SetItem(ts, d, _Py_ID.__builtins__.value(), PyEval_GetBuiltins(ts))
	}
	if r < 0 {
		remove_module(ts, name)
		return NULL
	}

	return d
}

// exec_code_in_module runs code_object in module_dict, the dict of the
// module name, and returns the module of sys.modules.
func exec_code_in_module(ts *ThreadState, name, module_dict, code_object Value) Value {
	v := PyEval_EvalCode(ts, code_object, asDict(module_dict), module_dict)
	if v.IsNULL() {
		remove_module(ts, name)
		return NULL
	}

	m := import_get_module(ts, name)
	if m.IsNULL() && PyErr_Occurred(ts) == nil {
		PyErr_Format(ts, PyExc_ImportError,
			"Loaded module %R not found in sys.modules",
			name)
	}

	return m
}

// PyImport_ExecCodeModuleObject runs the code object co in the module
// name, whose file is pathname (NULL: co's) and whose compiled file is
// cpathname (or NULL).
func PyImport_ExecCodeModuleObject(ts *ThreadState, name, co, pathname, cpathname Value) Value {
	var external, res Value

	d := module_dict_for_exec(ts, name)
	if d.IsNULL() {
		return NULL
	}

	if pathname.IsNULL() {
		pathname = asCode(co).coFilename.value()
	}
	// orochi: see PyImport_ExecCodeModuleWithPathnames.
	if ts.interp.importlib.IsNULL() {
		return null_error(ts)
	}
	external = PyObject_GetAttrString(ts, ts.interp.importlib,
		"_bootstrap_external")
	if external.IsNULL() {
		return NULL
	}
	// orochi: the NULL that ends C's arguments ends them before cpathname
	// when cpathname is NULL.
	args := []Value{d, name, pathname}
	if !cpathname.IsNULL() {
		args = append(args, cpathname)
	}
	res = PyObject_CallMethodObjArgs(ts, external, _Py_ID._fix_up_module.value(),
		args...)
	if !res.IsNULL() {
		res = exec_code_in_module(ts, name, d, co)
	}
	return res
}

// update_code_filenames makes newname the file name of co and of its code
// constants, recursively, whose file name is oldname.
func update_code_filenames(ts *ThreadState, co *PyCodeObject, oldname, newname Value) {
	// orochi: a loop, since code.replace() makes a nest of any depth.
	for todo := []*PyCodeObject{co}; len(todo) != 0; {
		co := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if PyUnicode_Compare(ts, co.coFilename.value(), oldname) != 0 {
			continue
		}

		co.coFilename = asStr(newname)

		for _, tmp := range co.coConsts.ObItem {
			if PyCode_Check(tmp) {
				todo = append(todo, asCode(tmp))
			}
		}
	}
}

// update_compiled_module makes newname the file name of co and of its
// code constants.
func update_compiled_module(ts *ThreadState, co *PyCodeObject, newname Value) {
	if PyUnicode_Compare(ts, co.coFilename.value(), newname) == 0 {
		return
	}

	oldname := co.coFilename.value()
	update_code_filenames(ts, co, oldname, newname)
}

/******************/
/* frozen modules */
/******************/

// Return true if the name is an alias.  In that case, "alias" is set
// to the original module name.  If it is an alias but the original
// module isn't known then "alias" is set to NULL while true is returned.
func resolve_module_alias(name string, aliases []_module_alias, alias **string) bool {
	for i := range aliases {
		entry := &aliases[i]
		if name == entry.name {
			if alias != nil {
				*alias = entry.orig
			}
			return true
		}
	}
	/* It isn't an alias. */
	return false
}

// use_frozen reports whether the frozen modules of the standard library
// and of the tests are used (-X frozen_modules).
func use_frozen(ts *ThreadState) bool {
	interp := ts.interp
	override := importsOf(interp).overrideFrozenModules
	if override > 0 {
		return true
	} else if override < 0 {
		return false
	} else {
		return interp.config.UseFrozenModules != 0
	}
}

// list_frozen_module_names returns the list of the names of the frozen
// modules in use.
func list_frozen_module_names(ts *ThreadState) Value {
	names := PyList_New(0).value()
	enabled := use_frozen(ts)
	ADD_MODULE := func(name string) bool {
		nameobj := PyUnicode_FromString(name)
		res := PyList_Append(ts, names, nameobj)
		return res == 0
	}
	// We always use the bootstrap modules.
	for i := range _PyImport_FrozenBootstrap {
		if !ADD_MODULE(_PyImport_FrozenBootstrap[i].name) {
			return NULL
		}
	}
	// Frozen stdlib modules may be disabled.
	for i := range _PyImport_FrozenStdlib {
		if enabled {
			if !ADD_MODULE(_PyImport_FrozenStdlib[i].name) {
				return NULL
			}
		}
	}
	for i := range _PyImport_FrozenTest {
		if enabled {
			if !ADD_MODULE(_PyImport_FrozenTest[i].name) {
				return NULL
			}
		}
	}
	// Add any custom modules.
	if PyImport_FrozenModules != nil {
		for i := range PyImport_FrozenModules {
			nameobj := PyUnicode_FromString(PyImport_FrozenModules[i].name)
			found := PySequence_Contains(ts, names, nameobj)
			if found < 0 {
				return NULL
			} else if found != 0 {
			} else {
				res := PyList_Append(ts, names, nameobj)
				if res != 0 {
					return NULL
				}
			}
		}
	}
	return names
}

// frozen_status is the result of looking up a frozen module.
type frozen_status int

const (
	FROZEN_OKAY      frozen_status = iota
	FROZEN_BAD_NAME                // The given module name wasn't valid.
	FROZEN_NOT_FOUND               // It wasn't in PyImport_FrozenModules.
	FROZEN_DISABLED                // -X frozen_modules=off (and not essential)
	FROZEN_EXCLUDED                /* The PyImport_FrozenModules entry has NULL "code"
	   (module is present but marked as unimportable, stops search). */
	FROZEN_INVALID /* The PyImport_FrozenModules entry is bogus
	   (eg. does not contain executable code). */
)

// set_frozen_error raises the ImportError of status for the module
// modname.
func set_frozen_error(ts *ThreadState, status frozen_status, modname Value) {
	var err string
	switch status {
	case FROZEN_BAD_NAME, FROZEN_NOT_FOUND:
		err = "No such frozen object named %R"
	case FROZEN_DISABLED:
		err = "Frozen modules are disabled and the frozen object named %R is not essential"
	case FROZEN_EXCLUDED:
		err = "Excluded frozen object named %R"
	case FROZEN_INVALID:
		err = "Frozen object named %R is invalid"
	case FROZEN_OKAY:
		// There was no error.
	default:
		panic("unreachable") // Py_UNREACHABLE()
	}
	if err != "" {
		msg := PyUnicode_FromFormat(ts, err, modname)
		if msg.IsNULL() {
			PyErr_Clear(ts)
		}
		PyErr_SetImportError(ts, msg, modname, NULL)
	}
}

// look_up_frozen returns the entry of the frozen module name, or nil.
func look_up_frozen(ts *ThreadState, name string) *_frozen {
	// We always use the bootstrap modules.
	for i := range _PyImport_FrozenBootstrap {
		if name == _PyImport_FrozenBootstrap[i].name {
			return &_PyImport_FrozenBootstrap[i]
		}
	}
	// Prefer custom modules, if any.  Frozen stdlib modules can be
	// disabled here by setting "code" to NULL in the array entry.
	if PyImport_FrozenModules != nil {
		for i := range PyImport_FrozenModules {
			if name == PyImport_FrozenModules[i].name {
				return &PyImport_FrozenModules[i]
			}
		}
	}
	// orochi: a module that takes the place of a package's own.
	if p := truststoreFrozen(name); p != nil {
		return p
	}
	// Frozen stdlib modules may be disabled.
	if use_frozen(ts) {
		for i := range _PyImport_FrozenStdlib {
			if name == _PyImport_FrozenStdlib[i].name {
				return &_PyImport_FrozenStdlib[i]
			}
		}
		for i := range _PyImport_FrozenTest {
			if name == _PyImport_FrozenTest[i].name {
				return &_PyImport_FrozenTest[i]
			}
		}
	}
	return nil
}

// frozen_info is what find_frozen finds out about a frozen module.
// orochi: data is only the data given to _imp.get_frozen_object, whose
// frozenid is "". A module of the table has its frozen id, and source, the
// path of its source in package frozen, which is read only when the module
// has no marshaled code to unmarshal (see unmarshal_frozen_code).
type frozen_info struct {
	nameobj   Value
	data      []byte
	size      int
	isPackage bool
	isAlias   bool
	origname  *string
	frozenid  string
	source    string
}

// find_frozen looks up the frozen module nameobj, and stores what it
// finds out in *info when info is not nil.
func find_frozen(ts *ThreadState, nameobj Value, info *frozen_info) frozen_status {
	if info != nil {
		*info = frozen_info{}
	}

	if nameobj.IsNULL() || Is(nameobj, Py_None) {
		return FROZEN_BAD_NAME
	}
	// _PyUnicode_AsUTF8NoNUL
	var name string
	var ok bool
	if PyUnicode_Check(nameobj) {
		name, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(nameobj))
		if ok && strings.IndexByte(name, 0) >= 0 {
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			ok = false
		}
	} else {
		PyErr_BadArgument(ts)
	}
	if !ok {
		// Note that this function previously used
		// _PyUnicode_EqualToASCIIString().  We clear the error here
		// (instead of propagating it) to match the earlier behavior
		// more closely.
		PyErr_Clear(ts)
		return FROZEN_BAD_NAME
	}

	p := look_up_frozen(ts, name)
	if p == nil {
		return FROZEN_NOT_FOUND
	}
	// orochi: the code is the module's source, of which an entry without
	// one ("") has none (C's NULL code). An empty source, such as that of
	// __phello__.ham, is the code of a module without statements, which
	// CPython marshals as any other: the code that does not contain
	// executable code is a source that package frozen lacks. It is read only
	// to be compiled (frozen_source_code), which the marshaled code of the
	// module makes unnecessary.
	found := p.source != "" && frozen.Has(p.source)
	if info != nil {
		info.nameobj = nameobj // borrowed
		info.source = p.source
		info.isPackage = p.isPackage
		// orochi: there are no negative sizes (for packages, kept by
		// CPython for backward compatibility).
		info.origname = &name
		info.isAlias = resolve_module_alias(name, _PyImport_FrozenAliases,
			&info.origname)
		if p == &truststore_macos {
			info.isAlias, info.origname = true, nil // as the aliases of orochi_modules
		}
		info.frozenid = p.frozenid
	}
	if p.source == "" {
		/* It is frozen but marked as un-importable. */
		return FROZEN_EXCLUDED
	}
	if !found {
		/* Does not contain executable code. */
		return FROZEN_INVALID
	}
	return FROZEN_OKAY
}

// unmarshal_frozen_code returns the code object of the frozen module of
// info.
// orochi: as CPython, the code that tools/gen-frozen-code marshaled at
// build time is unmarshaled. When it is absent (a stale generated file), the
// module's source is compiled as _freeze_module compiles it (with the file
// name "<frozen NAME>", NAME being the frozen id, and optimization level 0),
// and the code object is kept in the
// interpreter, so that each source is compiled once per interpreter (see
// the top of the file). A source that does not compile is a fault of
// orochi's compiler, not data that does not unmarshal: its exception is
// raised as it is. Only the data that the caller of
// _imp.get_frozen_object gives (info without a frozen id) is marshaled
// code, which is unmarshaled as CPython unmarshals it.
func unmarshal_frozen_code(ts *ThreadState, interp *Interpreter, info *frozen_info) Value {
	var co Value
	if info.frozenid == "" {
		co = PyMarshal_ReadObjectFromString(ts, string(info.data))
		if co.IsNULL() {
			/* Does not contain executable code. */
			PyErr_Clear(ts)
			set_frozen_error(ts, FROZEN_INVALID, info.nameobj)
			return NULL
		}
	} else {
		co = frozen_source_code(ts, interp, info)
		if co.IsNULL() {
			return NULL
		}
	}
	if !PyCode_Check(co) {
		// We stick with TypeError for backward compatibility.
		PyErr_Format(ts, PyExc_TypeError,
			"frozen object %R is not a code object",
			info.nameobj)
		return NULL
	}
	return co
}

// frozen_source_code returns the code object of the frozen module of info,
// unmarshaling its generated marshal data, or compiling its source as a
// fallback, the first time (see unmarshal_frozen_code).
func frozen_source_code(ts *ThreadState, interp *Interpreter, info *frozen_info) Value {
	if data, marshaled := embeddedMarshaledFrozenCode(info.frozenid); marshaled {
		co := PyMarshal_ReadTrustedObjectFromString(ts, data, true)
		if co.IsNULL() {
			PyErr_Clear(ts)
			set_frozen_error(ts, FROZEN_INVALID, info.nameobj)
			return NULL
		}
		with_lock(&importsOf(interp).frozenCodeMu, func() {
			importsOf(interp).frozenFuncs.note(info.frozenid, co)
		})
		return co
	}
	importsOf(interp).frozenCodeMu.Lock()
	co, ok := importsOf(interp).frozenCode[info.frozenid]
	importsOf(interp).frozenCodeMu.Unlock()
	if !ok {
		source, ok := frozen.Source(info.source)
		if !ok {
			set_frozen_error(ts, FROZEN_INVALID, info.nameobj)
			return NULL
		}
		noteFrozenSourceCompilation()
		filename := PyUnicode_FromString("<frozen " + info.frozenid + ">")
		co = Py_CompileStringObject(ts, source, filename, Py_file_input, nil, 0)
		if co.IsNULL() {
			return NULL
		}
		with_lock(&importsOf(interp).frozenCodeMu, func() {
			if prev, ok := importsOf(interp).frozenCode[info.frozenid]; ok {
				// Another thread compiled it meanwhile.
				co = prev
			} else {
				if importsOf(interp).frozenCode == nil {
					importsOf(interp).frozenCode = make(map[string]Value)
				}
				importsOf(interp).frozenCode[info.frozenid] = co
				importsOf(interp).frozenFuncs.note(info.frozenid, co)
			}
		})
	}
	return co
}

/* Initialize a frozen module.
   Return 1 for success, 0 if the module is not found, and -1 with
   an exception set if the initialization failed.
   This function is also used from frozenmain.c */

// PyImport_ImportFrozenModuleObject imports the frozen module name.
func PyImport_ImportFrozenModuleObject(ts *ThreadState, name Value) int {
	var co, m, d, origname Value
	var err int

	var info frozen_info
	status := find_frozen(ts, name, &info)
	if status == FROZEN_NOT_FOUND || status == FROZEN_DISABLED {
		return 0
	} else if status == FROZEN_BAD_NAME {
		return 0
	} else if status != FROZEN_OKAY {
		set_frozen_error(ts, status, name)
		return -1
	}
	co = unmarshal_frozen_code(ts, ts.interp, &info)
	if co.IsNULL() {
		return -1
	}
	if info.isPackage {
		/* Set __path__ to the empty list */
		m = import_add_module(ts, name)
		if m.IsNULL() {
			goto err_return
		}
		d = PyModule_GetDict(ts, m)
		l := PyList_New(0).value()
		err = PyDict_SetItemString(ts, d, "__path__", l)
		if err != 0 {
			goto err_return
		}
	}
	d = module_dict_for_exec(ts, name)
	if d.IsNULL() {
		goto err_return
	}
	m = exec_code_in_module(ts, name, d, co)
	if m.IsNULL() {
		goto err_return
	}
	/* Set __origname__ (consumed in FrozenImporter._setup_module()). */
	if info.origname != nil {
		origname = PyUnicode_FromString(*info.origname)
	} else {
		origname = Py_None
	}
	err = PyDict_SetItemString(ts, d, "__origname__", origname)
	if err != 0 {
		goto err_return
	}
	return 1

err_return:
	return -1
}

// PyImport_ImportFrozenModule is PyImport_ImportFrozenModuleObject with
// the name as a Go string.
func PyImport_ImportFrozenModule(ts *ThreadState, name string) int {
	nameobj := PyUnicode_InternFromString(ts, name).value()
	ret := PyImport_ImportFrozenModuleObject(ts, nameobj)
	return ret
}

/*************/
/* importlib */
/*************/

// Import the _imp extension by calling manually _imp.create_builtin() and
// _imp.exec_builtin() since importlib is not initialized yet. Initializing
// importlib requires the _imp module: this function fix the bootstrap issue.
func bootstrap_imp(ts *ThreadState) Value {
	name := PyUnicode_FromString("_imp")

	// Mock a ModuleSpec object just good enough for PyModule_FromDefAndSpec():
	// an object with just a name attribute.
	//
	// _imp.__spec__ is overridden by importlib._bootstrap._instal() anyway.
	attrs := PyDict_New() // Py_BuildValue("{sO}", "name", name)
	if PyDict_SetItemString(ts, attrs, "name", name) < 0 {
		return NULL
	}
	spec := _PyNamespace_New(ts, attrs)
	if spec.IsNULL() {
		return NULL
	}

	// Create the _imp module from its definition.
	mod := create_builtin(ts, name, spec)
	if mod.IsNULL() {
		return NULL
	}

	// Execute the _imp module: call imp_module_exec().
	if exec_builtin_or_dynamic(ts, mod) < 0 {
		return NULL
	}
	return mod
}

// Global initializations.  Can be undone by Py_FinalizeEx().  Don't
// call this twice without an intervening Py_FinalizeEx() call.  When
// initializations fail, a fatal error is issued and the function does
// not return.  On return, the first thread and interpreter state have
// been created.
//
// Locking: you must hold the interpreter lock while calling this.
// (If the lock has not yet been initialized, that's equivalent to
// having the lock, but you cannot use multiple threads.)
func init_importlib(ts *ThreadState, sysmod Value) int {
	interp := ts.interp
	verbose := _PyInterpreterState_GetConfig(interp).Verbose

	// Import _importlib through its frozen version, _frozen_importlib.
	if verbose != 0 {
		PySys_FormatStderr(ts, "import _frozen_importlib # frozen\n")
	}
	if PyImport_ImportFrozenModule(ts, "_frozen_importlib") <= 0 {
		return -1
	}

	importlib := PyImport_AddModuleRef(ts, "_frozen_importlib")
	if importlib.IsNULL() {
		return -1
	}
	interp.importlib = importlib
	recordImportlibFunctions(ts)

	// Import the _imp module
	if verbose != 0 {
		PySys_FormatStderr(ts, "import _imp # builtin\n")
	}
	imp_mod := bootstrap_imp(ts)
	if imp_mod.IsNULL() {
		return -1
	}
	if _PyImport_SetModuleString(ts, "_imp", imp_mod) < 0 {
		return -1
	}

	// Install importlib as the implementation of import
	value := PyObject_CallMethodObjArgs(ts, importlib, _Py_ID._install.value(),
		sysmod, imp_mod)
	if value.IsNULL() {
		return -1
	}

	return 0
}

// init_importlib_external installs the importers of
// importlib._bootstrap_external.
func init_importlib_external(ts *ThreadState, interp *Interpreter) int {
	value := PyObject_CallMethodObjArgs(ts, interp.importlib,
		_Py_ID._install_external_importers.value())
	if value.IsNULL() {
		return -1
	}
	return 0
}

// _PyImport_GetImportlibLoader returns the class loader_name of
// importlib._bootstrap.
func _PyImport_GetImportlibLoader(ts *ThreadState, interp *Interpreter, loader_name string) Value {
	// orochi: see PyImport_ExecCodeModuleWithPathnames.
	if interp.importlib.IsNULL() {
		return null_error(ts)
	}
	return PyObject_GetAttrString(ts, interp.importlib, loader_name)
}

// _PyImport_GetImportlibExternalLoader returns the class loader_name of
// importlib._bootstrap_external. orochi: the interpreter is that of ts.
func _PyImport_GetImportlibExternalLoader(ts *ThreadState, loader_name string) Value {
	interp := ts.interp
	// orochi: see PyImport_ExecCodeModuleWithPathnames.
	if interp.importlib.IsNULL() {
		return null_error(ts)
	}
	bootstrap := PyObject_GetAttrString(ts, interp.importlib,
		"_bootstrap_external")
	if bootstrap.IsNULL() {
		return NULL
	}

	loader_type := PyObject_GetAttrString(ts, bootstrap, loader_name)
	return loader_type
}

// _PyImport_BlessMyLoader returns the loader of the module whose globals
// are module_globals, as importlib._bootstrap_external._bless_my_loader
// finds it.
func _PyImport_BlessMyLoader(ts *ThreadState, interp *Interpreter, module_globals Value) Value {
	// orochi: see PyImport_ExecCodeModuleWithPathnames.
	if interp.importlib.IsNULL() {
		return null_error(ts)
	}
	external := PyObject_GetAttrString(ts, interp.importlib,
		"_bootstrap_external")
	if external.IsNULL() {
		return NULL
	}

	loader := PyObject_CallMethodObjArgs(ts, external, _Py_ID._bless_my_loader.value(),
		module_globals)
	return loader
}

/*******************/

/* Return a finder object for a sys.path/pkg.__path__ item 'p',
   possibly by fetching it from the path_importer_cache dict. If it
   wasn't yet cached, traverse path_hooks until a hook is found
   that can handle the path item. Return None if no hook could;
   this tells our caller that the path based finder could not find
   a finder for this path item. Cache the result in
   path_importer_cache. */

func get_path_importer(ts *ThreadState, path_importer_cache, path_hooks, p Value) Value {
	var importer Value

	if !PyList_Check(path_hooks) {
		PyErr_SetString(ts, PyExc_RuntimeError, "sys.path_hooks is not a list")
		return NULL
	}
	if !PyDict_Check(path_importer_cache) {
		PyErr_SetString(ts, PyExc_RuntimeError, "sys.path_importer_cache is not a dict")
		return NULL
	}

	nhooks := PyList_Size(ts, path_hooks)
	if nhooks < 0 {
		return NULL /* Shouldn't happen */
	}

	if PyDict_GetItemRef(ts, path_importer_cache, p, &importer) != 0 {
		// found or error
		return importer
	}
	// not found
	/* set path_importer_cache[p] to None to avoid recursion */
	if PyDict_SetItem(ts, path_importer_cache, p, Py_None) != 0 {
		return NULL
	}

	for j := 0; j < nhooks; j++ {
		hook := PyList_GetItem(ts, path_hooks, j)
		if hook.IsNULL() {
			return NULL
		}
		importer = PyObject_CallOneArg(ts, hook, p)
		if !importer.IsNULL() {
			break
		}

		if !PyErr_ExceptionMatches(ts, PyExc_ImportError) {
			return NULL
		}
		PyErr_Clear(ts)
	}
	if importer.IsNULL() {
		return Py_None
	}
	if PyDict_SetItem(ts, path_importer_cache, p, importer) < 0 {
		return NULL
	}
	return importer
}

// PyImport_GetImporter returns the finder of the sys.path item path (None
// for none).
func PyImport_GetImporter(ts *ThreadState, path Value) Value {
	path_importer_cache := _PySys_GetRequiredAttrString(ts, "path_importer_cache")
	if path_importer_cache.IsNULL() {
		return NULL
	}
	path_hooks := _PySys_GetRequiredAttrString(ts, "path_hooks")
	if path_hooks.IsNULL() {
		return NULL
	}
	importer := get_path_importer(ts, path_importer_cache, path_hooks, path)
	return importer
}

/*********************/
/* importing modules */
/*********************/

// _PyImport_IsDefaultImportFunc reports whether fn is the builtins'
// __import__ that the interpreter started with.
func _PyImport_IsDefaultImportFunc(interp *Interpreter, fn Value) bool {
	return Is(fn, interp.importFunc)
}

// _PyImport_IsDefaultLazyImportFunc reports whether fn is the builtins'
// __lazy_import__ that the interpreter started with.
func _PyImport_IsDefaultLazyImportFunc(interp *Interpreter, fn Value) bool {
	return Is(fn, importsOf(interp).lazyImportFunc)
}

/* Import a module, either built-in, frozen, or external, and return
   its module object WITH INCREMENTED REFERENCE COUNT */

// PyImport_ImportModule imports the module name, either built-in, frozen,
// or external, and returns it.
func PyImport_ImportModule(ts *ThreadState, name string) Value {
	pname := PyUnicode_FromString(name)
	result := PyImport_Import(ts, pname)
	return result
}

/* Import a module without blocking
 *
 * At first it tries to fetch the module from sys.modules. If the module was
 * never loaded before it loads it with PyImport_ImportModule() unless another
 * thread holds the import lock. In the latter case the function raises an
 * ImportError instead of blocking.
 *
 * Returns the module object with incremented ref count.
 */
func PyImport_ImportModuleNoBlock(ts *ThreadState, name string) Value {
	if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
		"PyImport_ImportModuleNoBlock() is deprecated and scheduled for "+
			"removal in Python 3.15. Use PyImport_ImportModule() instead.", 1) != 0 {
		return NULL
	}
	return PyImport_ImportModule(ts, name)
}

/* Remove importlib frames from the traceback,
 * except in Verbose mode. */
func remove_importlib_frames(ts *ThreadState) {
	const (
		importlib_filename = "<frozen importlib._bootstrap>"
		external_filename  = "<frozen importlib._bootstrap_external>"
		embedded_filename  = "<embedded stdlib>"
		remove_frames      = "_call_with_frames_removed"
	)
	always_trim := false
	in_importlib := false
	var prev_link, outer_link tbLink

	/* Synopsis: if it's an ImportError, we trim all importlib chunks
	   from the traceback. We always trim chunks
	   which end with a call to "_call_with_frames_removed". */

	exc := PyErr_GetRaisedException(ts)
	if exc.IsNULL() || _PyInterpreterState_GetConfig(ts.interp).Verbose != 0 {
		PyErr_SetRaisedException(ts, exc) // goto done
		return
	}

	if PyType_IsSubtype(Py_TYPE(exc), PyExc_ImportError) {
		always_trim = true
	}

	base_tb := PyException_GetTraceback(exc)
	tb := base_tb
	for !tb.IsNULL() {
		traceback := asTraceback(tb)
		var next Value
		if traceback.tbNext != nil {
			next = valueOf(traceback.tbNext)
		}
		code := _PyFrame_GetCode(traceback.tbFrame.fFrame)

		// orochi: the importer of embedded files (embedded_stdlib.py) stands
		// for the loader of files on disk, which is importlib's.
		now_in_importlib := _PyUnicode_EqualToASCIIString(code.coFilename, importlib_filename) ||
			_PyUnicode_EqualToASCIIString(code.coFilename, external_filename) ||
			_PyUnicode_EqualToASCIIString(code.coFilename, embedded_filename)
		if now_in_importlib && !in_importlib {
			/* This is the link to this chunk of importlib tracebacks */
			outer_link = prev_link
		}
		in_importlib = now_in_importlib

		if in_importlib &&
			(always_trim ||
				_PyUnicode_EqualToASCIIString(code.coName, remove_frames)) {
			outer_link.set(&base_tb, next)
			prev_link = outer_link
		} else {
			prev_link = tbLink{traceback}
		}
		tb = next
	}
	if base_tb.IsNULL() {
		base_tb = Py_None
	}
	PyException_SetTraceback(ts, exc, base_tb)
	// done:
	PyErr_SetRaisedException(ts, exc)
}

// tbLink is where a traceback entry hangs: the base of the chain (tb nil)
// or the tb_next of the entry tb. orochi: C keeps a PyObject ** pointing
// to either.
type tbLink struct{ tb *PyTracebackObject }

// set makes next hang from the link; base is the base of the chain.
func (l tbLink) set(base *Value, next Value) {
	if l.tb == nil {
		*base = next
	} else if next.IsNULL() {
		l.tb.tbNext = nil
	} else {
		l.tb.tbNext = asTraceback(next)
	}
}

// resolve_name returns the absolute name of the module name imported with
// the level of a relative import from the module of globals.
func resolve_name(ts *ThreadState, name, globals Value, level int) Value {
	var pkg, spec Value
	var last_dot int
	var base *StrObject

	if globals.IsNULL() {
		PyErr_SetString(ts, PyExc_KeyError, "'__name__' not in globals")
		return NULL
	}
	if !PyAnyDict_Check(globals) {
		PyErr_SetString(ts, PyExc_TypeError,
			"globals must be a dict or a frozendict")
		return NULL
	}
	if PyDict_GetItemRef(ts, globals, _Py_ID.__package__.value(), &pkg) < 0 {
		return NULL
	}
	if Is(pkg, Py_None) {
		pkg = NULL
	}
	if PyDict_GetItemRef(ts, globals, _Py_ID.__spec__.value(), &spec) < 0 {
		return NULL
	}

	if !pkg.IsNULL() {
		if !PyUnicode_Check(pkg) {
			PyErr_SetString(ts, PyExc_TypeError, "package must be a string")
			return NULL
		} else if !spec.IsNULL() && !Is(spec, Py_None) && !specParentIs(ts, spec, pkg) {
			parent := PyObject_GetAttr(ts, spec, _Py_ID.parent.value())
			if parent.IsNULL() {
				return NULL
			}

			equal := PyObject_RichCompareBool(ts, pkg, parent, Py_EQ)
			if equal < 0 {
				return NULL
			} else if equal == 0 {
				if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
					"__package__ != __spec__.parent", 1) < 0 {
					return NULL
				}
			}
		}
	} else if !spec.IsNULL() && !Is(spec, Py_None) {
		pkg = PyObject_GetAttr(ts, spec, _Py_ID.parent.value())
		if pkg.IsNULL() {
			return NULL
		} else if !PyUnicode_Check(pkg) {
			PyErr_SetString(ts, PyExc_TypeError,
				"__spec__.parent must be a string")
			return NULL
		}
	} else {
		if PyErr_WarnEx(ts, PyExc_ImportWarning,
			"can't resolve package from __spec__ or __package__, "+
				"falling back on __name__ and __path__", 1) < 0 {
			return NULL
		}

		if PyDict_GetItemRef(ts, globals, _Py_ID.__name__.value(), &pkg) < 0 {
			return NULL
		}
		if pkg.IsNULL() {
			PyErr_SetString(ts, PyExc_KeyError, "'__name__' not in globals")
			return NULL
		}

		if !PyUnicode_Check(pkg) {
			PyErr_SetString(ts, PyExc_TypeError, "__name__ must be a string")
			return NULL
		}

		haspath := PyDict_Contains(ts, globals, _Py_ID.__path__.value())
		if haspath < 0 {
			return NULL
		}
		if haspath == 0 {
			p := asStr(pkg)
			dot := PyUnicode_FindChar(p, '.', 0, PyUnicode_GET_LENGTH(p), -1)
			if dot == -2 {
				return NULL
			} else if dot == -1 {
				goto no_parent_error
			}
			pkg = PyUnicode_Substring(p, 0, dot).value()
		}
	}

	last_dot = PyUnicode_GET_LENGTH(asStr(pkg))
	if last_dot == 0 {
		goto no_parent_error
	}

	for level_up := 1; level_up < level; level_up += 1 {
		last_dot = PyUnicode_FindChar(asStr(pkg), '.', 0, last_dot, -1)
		if last_dot == -2 {
			return NULL
		} else if last_dot == -1 {
			PyErr_SetString(ts, PyExc_ImportError,
				"attempted relative import beyond top-level package")
			return NULL
		}
	}

	base = PyUnicode_Substring(asStr(pkg), 0, last_dot)
	if PyUnicode_GET_LENGTH(asStr(name)) == 0 {
		return base.value()
	}

	return PyUnicode_FromFormat(ts, "%U.%U", base.value(), name)

no_parent_error:
	PyErr_SetString(ts, PyExc_ImportError,
		"attempted relative import "+
			"with no known parent package")

	return NULL
}

// import_find_and_load_with_name imports the module abs_name through the
// importlib method findAndLoad. notFound is the sentinel the method returns
// when it does not find the module (used by CPython's DTrace probe, which
// orochi does not have).
func import_find_and_load_with_name(ts *ThreadState, abs_name, findAndLoadName, notFound Value) Value {
	var mod Value
	interp := ts.interp
	import_time := _PyInterpreterState_GetConfig(interp).ImportTime
	find_and_load := &importsOf(interp).findAndLoad // import_level, accumulated

	var t1 time.Time
	accumulated_copy := find_and_load.accumulated

	if interp.importlib.IsNULL() {
		// orochi: C's call of the method of NULL below raises
		// SystemError("null argument to internal routine"); this says
		// why (see the top of the file).
		PyErr_Format(ts, PyExc_SystemError,
			"orochi: cannot import %R: the import system (importlib) is not set up yet", abs_name)
		return NULL
	}

	/* XOptions is initialized after first some imports.
	 * So we can't have negative cache before completed initialization.
	 * Anyway, importlib._find_and_load is much slower than
	 * _PyDict_GetItemIdWithError().
	 */
	if import_time != 0 {
		_IMPORT_TIME_HEADER(interp)

		find_and_load.importLevel++
		// ignore error: don't block import if reading the clock fails
		t1 = time.Now() // PyTime_PerfCounterRaw
		find_and_load.accumulated = 0
	}

	mod = PyObject_CallMethodObjArgs(ts, interp.importlib, findAndLoadName,
		abs_name, interp.importFunc)

	if import_time != 0 {
		cum := time.Since(t1)

		find_and_load.importLevel--
		fmt.Fprintf(sysConfigStderr(interp), "import time: %9d | %10d | %*s%s\n",
			import_time_us(cum-find_and_load.accumulated),
			import_time_us(cum),
			find_and_load.importLevel*2, "", get_importtime_name(ts, abs_name))

		find_and_load.accumulated = accumulated_copy + cum
	}

	return mod
}

// import_find_and_load imports the module abs_name with importlib.
func import_find_and_load(ts *ThreadState, abs_name Value) Value {
	return import_find_and_load_with_name(ts, abs_name, _Py_ID._find_and_load.value(), NULL)
}

// _PyImport_GetAbsName resolves name against globals when level is not 0,
// and rejects the empty absolute name.
func _PyImport_GetAbsName(ts *ThreadState, name, globals Value, level int) Value {
	if level > 0 {
		return resolve_name(ts, name, globals, level)
	}
	if PyUnicode_GET_LENGTH(asStr(name)) == 0 {
		PyErr_SetString(ts, PyExc_ValueError, "Empty module name")
		return NULL
	}
	return name
}

// import_time_us returns d in microseconds, rounded up:
// _PyTime_AsMicroseconds(d, _PyTime_ROUND_CEILING).
func import_time_us(d time.Duration) int64 {
	ns := int64(d)
	if ns > 0 {
		return (ns + 999) / 1000
	}
	return ns / 1000
}

// PyImport_ImportModuleLevelObject is the core of __import__(name,
// globals, locals, fromlist, level).
func PyImport_ImportModuleLevelObject(ts *ThreadState, name, globals, locals, fromlist Value, level int) Value {
	var abs_name, final_mod, mod Value
	interp := ts.interp
	var has_from int

	if name.IsNULL() {
		PyErr_SetString(ts, PyExc_ValueError, "Empty module name")
		goto error
	}

	/* The below code is importlib.__import__() & _gcd_import(), ported to C
	   for added performance. */

	if !PyUnicode_Check(name) {
		PyErr_SetString(ts, PyExc_TypeError,
			"module name must be a string")
		goto error
	}
	if level < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "level must be >= 0")
		goto error
	}

	abs_name = _PyImport_GetAbsName(ts, name, globals, level)
	if abs_name.IsNULL() {
		goto error
	}

	mod = import_get_module(ts, abs_name)
	if mod.IsNULL() && PyErr_Occurred(ts) != nil {
		goto error
	}

	if !mod.IsNULL() && !Is(mod, Py_None) {
		initializing := import_ensure_initialized(ts, ts.interp, mod, abs_name)
		if initializing < 0 {
			goto error
		}
		/* Verify the module is still in sys.modules. Another thread may have
		   removed it (due to import failure) between our import_get_module()
		   call and the _initializing check in import_ensure_initialized().
		   If removed, we retry the import to preserve normal semantics: the
		   caller gets the exception from the actual import failure rather
		   than a synthetic error. */
		mod_check := import_get_module(ts, abs_name)
		if !Is(mod_check, mod) {
			if PyErr_Occurred(ts) != nil {
				goto error
			}
			mod = import_find_and_load(ts, abs_name)
			if mod.IsNULL() {
				goto error
			}
		} else if initializing == 0 &&
			importsOf(interp).hasLazySubmodules.Load() != 0 &&
			_PyImport_ClearLazySubmodule(ts, abs_name, 1) < 0 {
			goto error
		}
	} else {
		mod = import_find_and_load(ts, abs_name)
		if mod.IsNULL() {
			goto error
		}
	}

	has_from = 0
	if !fromlist.IsNULL() && !Is(fromlist, Py_None) {
		has_from = PyObject_IsTrue(ts, fromlist)
		if has_from < 0 {
			goto error
		}
	}
	if has_from == 0 {
		length := PyUnicode_GET_LENGTH(asStr(name))
		if level == 0 || length > 0 {
			dot := PyUnicode_FindChar(asStr(name), '.', 0, length, 1)
			if dot == -2 {
				goto error
			}

			if dot == -1 {
				/* No dot in module name, simple exit */
				final_mod = mod
				goto error
			}

			if level == 0 {
				front := PyUnicode_Substring(asStr(name), 0, dot).value()
				final_mod = PyImport_ImportModuleLevelObject(ts, front, NULL, NULL, NULL, 0)
			} else {
				cut_off := length - dot
				abs_name_len := PyUnicode_GET_LENGTH(asStr(abs_name))
				to_return := PyUnicode_Substring(asStr(abs_name), 0,
					abs_name_len-cut_off).value()

				final_mod = import_get_module(ts, to_return)
				if final_mod.IsNULL() {
					if PyErr_Occurred(ts) == nil {
						PyErr_Format(ts, PyExc_KeyError,
							"%R not in sys.modules as expected",
							to_return)
					}
					goto error
				}
			}
		} else {
			final_mod = mod
		}
	} else {
		has_path := PyObject_HasAttrWithError(ts, mod, _Py_ID.__path__.value())
		if has_path < 0 {
			goto error
		}
		if has_path != 0 && !fromlistPresent(ts, mod, fromlist) {
			final_mod = PyObject_CallMethodObjArgs(ts,
				interp.importlib, _Py_ID._handle_fromlist.value(),
				mod, fromlist, interp.importFunc)
		} else {
			final_mod = mod
		}
	}

error:
	if final_mod.IsNULL() {
		remove_importlib_frames(ts)
	}
	return final_mod
}

// lazy_modules_add adds name to sys.lazy_modules, unless the module is
// already imported and fully initialized. When existingModP is not nil it
// receives the already imported object (or NULL), for register_lazy_on_parent.
func lazy_modules_add(ts *ThreadState, name Value, existingModP *Value) int {
	mod := import_get_module(ts, name)
	if mod.IsNULL() && PyErr_Occurred(ts) != nil {
		return -1
	}
	loaded := !mod.IsNULL() && !Is(mod, Py_None)
	if loaded && PyModule_Check(mod) {
		var spec Value
		if PyDict_GetItemRef(ts, _PyModule_GetDict(mod).value(), _Py_ID.__spec__.value(), &spec) < 0 {
			return -1
		}
		loaded = spec.IsNULL() || Is(spec, Py_None)
		if !loaded {
			// Read the usual flag without callbacks or dictionary allocation.
			// Unsupported spec representations stay conservatively tracked.
			var initializing Value
			if _PyObject_TryGetInstanceAttribute(spec, _Py_ID._initializing, &initializing) {
				loaded = initializing.IsNULL() || Is(initializing, Py_False)
			}
		}
	}
	if existingModP != nil {
		*existingModP = mod
	}
	if loaded || importsOf(ts.interp).lazyModules.IsNULL() {
		return 0
	}
	return PySet_Add(ts, importsOf(ts.interp).lazyModules, name)
}

// ensure_lazy_pending_submodules ensures a dict of pending submodule names
// exists for parent.
func ensure_lazy_pending_submodules(ts *ThreadState, lazyModules *DictObject, parent Value) Value {
	var lazySubmodules Value
	err := _PyDict_GetItemRef_Unicode_LockHeld(ts, lazyModules, parent, &lazySubmodules)
	if err == 0 {
		lazySubmodules = PyDict_New()
		if !lazySubmodules.IsNULL() &&
			_PyDict_SetItem_LockHeld(ts, lazyModules, parent, lazySubmodules) < 0 {
			lazySubmodules = NULL
		}
	}
	return lazySubmodules
}

// register_lazy_on_parent records all parent-child relationships in
// lazyPendingSubmodules for a lazily imported module name. When a parent
// module's attribute is accessed, module_getattro checks the relationships
// and triggers the import.
func register_lazy_on_parent(ts *ThreadState, name, source Value) int {
	pending := importsOf(ts.interp).lazyPendingSubmodules
	// Finalizers can still run after finalize_modules() cleared the dict.
	if pending == nil {
		return 0
	}
	nameStr := asStr(name)
	end := PyUnicode_GET_LENGTH(nameStr)
	for {
		dot := PyUnicode_FindChar(nameStr, '.', 0, end, -1)
		if dot < 0 {
			return 0
		}
		parent := PyUnicode_Substring(nameStr, 0, dot)
		if parent == nil {
			return -1
		}
		child := PyUnicode_Substring(nameStr, dot+1, end)
		if child == nil {
			return -1
		}

		submodules := ensure_lazy_pending_submodules(ts, pending, parent.value())
		fullname := PyUnicode_Substring(nameStr, 0, end)
		var cached Value
		if fullname != nil {
			cached = import_get_module(ts, fullname.value())
		}
		value := source
		if !cached.IsNULL() && !Is(cached, Py_None) {
			value = Py_None
		}
		err := -1
		if !submodules.IsNULL() && PyErr_Occurred(ts) == nil {
			if Is(source, Py_None) {
				err = PyDict_SetDefaultRef(ts, submodules, child.value(), value, nil)
			} else {
				err = PyDict_SetItem(ts, submodules, child.value(), value)
			}
		}
		if err < 0 {
			return -1
		}
		end = dot
	}
}

// register_from_lazy_on_parent registers the submodule of a lazy
// from-import, unless it is already an attribute of its imported module.
func register_from_lazy_on_parent(ts *ThreadState, existingModule, absName, from Value) int {
	// IMPORT_FROM returns stored attributes directly. Their imports are
	// already resolved or tracked by their own placeholders, so skip the alias.
	rc := 0
	if !existingModule.IsNULL() && PyModule_Check(existingModule) {
		rc = PyDict_Contains(ts, _PyModule_GetDict(existingModule).value(), from)
		if rc != 0 {
			if rc < 0 {
				return -1
			}
			return 0
		}
	}

	fromname := PyUnicode_FromFormat(ts, "%U.%U", absName, from)
	if fromname.IsNULL() {
		return -1
	}
	rc = lazy_modules_add(ts, fromname, nil)
	if rc == 0 {
		rc = register_lazy_on_parent(ts, fromname, Py_None)
	}
	return rc
}

// _PyImport_ClearLazySubmodule releases completed declarations, retaining
// names while their parent may fail. Cached eager imports also restore a
// child removed after failed validation.
func _PyImport_ClearLazySubmodule(ts *ThreadState, name Value, bind int) int {
	lazyPending := importsOf(ts.interp).lazyPendingSubmodules
	if lazyPending == nil || PyDict_GET_SIZE(lazyPending) == 0 {
		return 0
	}
	nameStr := asStr(name)
	end := PyUnicode_GET_LENGTH(nameStr)
	dot := PyUnicode_FindChar(nameStr, '.', 0, end, -1)
	if dot < 0 {
		return 0
	}
	parentObj := PyUnicode_Substring(nameStr, 0, dot)
	childObj := PyUnicode_Substring(nameStr, dot+1, end)
	var pending Value
	rc := -1
	if parentObj != nil && childObj != nil {
		parent, child := parentObj.value(), childObj.value()
		rc = PyDict_GetItemRef(ts, lazyPending.value(), parent, &pending)
		if rc > 0 {
			rc = PyDict_Contains(ts, pending, child)
		}
		if rc > 0 {
			loaded := import_get_module(ts, name)
			var loadedSpec Value
			loading := 0
			if loaded.IsNULL() {
				if PyErr_Occurred(ts) != nil {
					loading = -1
				}
			} else {
				loading = PyObject_GetOptionalAttr(ts, loaded, _Py_ID.__spec__.value(), &loadedSpec)
			}
			if loading > 0 {
				loading = _PyModuleSpec_IsInitializing(ts, loadedSpec)
			}
			if loading != 0 {
				if PyErr_ExceptionMatches(ts, PyExc_Exception) {
					PyErr_Clear(ts)
					loading = 1
				}
				if loading < 0 {
					rc = -1
				} else {
					rc = 0
				}
				goto done
			}
			module := import_get_module(ts, parent)
			var spec Value
			initializing := 0
			if module.IsNULL() {
				if PyErr_Occurred(ts) != nil {
					initializing = -1
				}
			} else {
				initializing = PyObject_GetOptionalAttr(ts, module, _Py_ID.__spec__.value(), &spec)
			}
			if initializing > 0 {
				initializing = _PyModuleSpec_IsInitializing(ts, spec)
			}
			if bind != 0 && initializing == 0 && !module.IsNULL() &&
				PyModule_CheckExact(module) && PyDict_Contains(ts, pending, child) > 0 {
				value := import_get_module(ts, name)
				if !value.IsNULL() && !Is(value, Py_None) {
					if PyDict_SetDefaultRef(ts, _PyModule_GetDict(module).value(), child, value, nil) < 0 {
						initializing = -1
					} else {
						initializing = 0
					}
				}
			}
			if initializing < 0 {
				rc = -1
			} else if initializing != 0 {
				rc = PyDict_SetItem(ts, pending, child, Py_None)
			} else {
				rc = PyDict_Pop(ts, pending, child, nil)
			}
		}
	}
done:
	if rc < 0 {
		return -1
	}
	return 0
}

// lazy_submodule_matches is the identity predicate of _PyDict_DelItemIf.
func lazy_submodule_matches(ts *ThreadState, value Value, expected any) int {
	if Is(value, expected.(Value)) {
		return 1
	}
	return 0
}

// _PyImport_TryLoadLazySubmodule loads the pending lazy child attr_name of
// module, when there is one. It sets recheck_dict when the module dict may
// have changed; suppress is module_getattro's AttributeError suppression.
func _PyImport_TryLoadLazySubmodule(ts *ThreadState, module, attrName Value,
	suppress int, recheckDict *int) Value {
	*recheckDict = 0
	modDictValue := _PyModule_GetDict(module).value()
	var modName Value
	if PyDict_GetItemRef(ts, modDictValue, _Py_ID.__name__.value(), &modName) <= 0 {
		return NULL
	}
	var mod, pendingSet, source Value
	if !PyUnicode_Check(modName) {
		goto done
	}
	{
		lazyPending := importsOf(ts.interp).lazyPendingSubmodules
		// orochi: an empty dict holds no pending child, and the lookup of
		// an exact str in it runs no code, its hash being pure: C's lookup
		// finds nothing there, as this exit does. A str subclass may hash
		// with code of its own, which the lookup runs as C's does.
		if lazyPending == nil ||
			lazyPending.maUsed == 0 && PyUnicode_CheckExact(modName) ||
			PyDict_GetItemRef(ts, lazyPending.value(), modName, &pendingSet) <= 0 {
			goto done
		}
	}

	*recheckDict = 1
	if PyDict_GetItemRef(ts, pendingSet, attrName, &source) <= 0 {
		goto done
	}
	{
		fullName := PyUnicode_FromFormat(ts, "%U.%U", modName, attrName)
		if fullName.IsNULL() {
			goto done
		}
		// Match eager from-imports: accept a partial module in an import cycle.
		if !Is(source, Py_None) && suppress == 0 &&
			(_PyLazyImport_IsActive(source) != 0 ||
				PyDict_Contains(ts, modDictValue, _Py_ID.__getattr__.value()) == 0) {
			mod = _PyLazyImport_LoadChild(ts, source, fullName)
		} else {
			mod = PyImport_GetModule(ts, fullName)
			if (mod.IsNULL() && PyErr_Occurred(ts) == nil) || Is(mod, Py_None) {
				mod = import_find_and_load_with_name(ts, fullName, _Py_ID._find_and_load_lazy_submodule.value(), Py_None)
			}
		}
		if mod.IsNULL() {
			exc := PyErr_GetRaisedException(ts)
			loaded := import_get_module(ts, fullName)
			if !loaded.IsNULL() && !Is(loaded, Py_None) {
				_PyDict_DelItemIf(ts, modDictValue, attrName, lazy_submodule_matches, loaded)
				PyDict_SetDefaultRef(ts, pendingSet, attrName, source, nil)
			}
			PyErr_SetRaisedException(ts, exc)
			remove_importlib_frames(ts)
		} else {
			// Keep missing children pending: a finder may provide them later.
			var spec Value
			rc := 0
			if !Is(mod, Py_None) {
				rc = PyObject_GetOptionalAttr(ts, mod, _Py_ID.__spec__.value(), &spec)
			}
			initializing := rc
			if rc > 0 {
				initializing = _PyModuleSpec_IsInitializing(ts, spec)
			}
			if initializing < 0 && PyErr_ExceptionMatches(ts, PyExc_Exception) {
				PyErr_Clear(ts)
				initializing = 0
			}
			if Is(mod, Py_None) || initializing < 0 ||
				(initializing == 0 &&
					(PyDict_SetItem(ts, modDictValue, attrName, mod) < 0 ||
						PyDict_Pop(ts, pendingSet, attrName, nil) < 0)) {
				mod = NULL
			}
		}
	}

done:
	return mod
}

// _PyImport_LazyImportModuleLevelObject is the lazy form of
// PyImport_ImportModuleLevelObject: it returns a placeholder, after the
// module-level, filter and fromlist checks, and registers its pending
// submodules.
func _PyImport_LazyImportModuleLevelObject(ts *ThreadState,
	name, builtins, globals, locals, fromlist Value, level int) Value {
	if !PyUnicode_Check(name) {
		PyErr_Format(ts, PyExc_TypeError,
			"module name must be a string, got %T", name)
		return NULL
	}
	if level < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "level must be >= 0")
		return NULL
	}

	absName := _PyImport_GetAbsName(ts, name, globals, level)
	if absName.IsNULL() {
		return NULL
	}

	frame := _PyEval_GetFrame(ts)
	if frame == nil || !Is(objectValue(frame.fLocals), frame.fGlobals.value()) {
		PyErr_SetString(ts, PyExc_SyntaxError,
			"'lazy import' is only allowed at module level")
		return NULL
	}

	res := NULL
	var existingModule Value
	if !fromlist.IsNULL() && PyUnicode_Check(fromlist) {
		fromlist = PyTuple_Pack(fromlist)
	} else if fromlist.IsNULL() {
		fromlist = Py_None
	}

	// Check if the filter disables the lazy import.
	filter := PyImport_GetLazyImportsFilter(ts)
	if !filter.IsNULL() {
		var modname Value
		if PyDict_GetItemRef(ts, globals, _Py_ID.__name__.value(), &modname) < 0 {
			goto done
		}
		if modname.IsNULL() {
			modname = Py_None
		}
		decision := vectorcallStack(ts, filter, []Value{modname, absName, fromlist}, nil)
		if decision.IsNULL() {
			goto done
		}
		isTrue := PyObject_IsTrue(ts, decision)
		if isTrue < 0 {
			goto done
		}
		if isTrue == 0 {
			res = PyImport_ImportModuleLevelObject(ts,
				name, globals, locals, fromlist, level)
			goto done
		}
	}

	// Validate the entire fromlist before registering any pending imports.
	if PyTuple_Check(fromlist) {
		for i := 0; i < PyTuple_GET_SIZE(asTuple(fromlist)); i++ {
			item := PyTuple_GET_ITEM(asTuple(fromlist), i)
			if !PyUnicode_Check(item) {
				PyErr_Format(ts, PyExc_TypeError,
					"Item in ``from list'' must be str, not %.200s",
					Py_TYPE(item).TpName)
				goto done
			}
		}
	}
	res = _PyLazyImport_New(ts, frame, builtins, absName, fromlist)
	if res.IsNULL() {
		goto done
	}

	if lazy_modules_add(ts, absName, &existingModule) < 0 {
		res = NULL
		goto done
	}

	if PyTuple_Check(fromlist) && PyTuple_GET_SIZE(asTuple(fromlist)) != 0 {
		for i := 0; i < PyTuple_GET_SIZE(asTuple(fromlist)); i++ {
			if register_from_lazy_on_parent(ts, existingModule, absName,
				PyTuple_GET_ITEM(asTuple(fromlist), i)) < 0 {
				res = NULL
				goto done
			}
		}
	} else if register_lazy_on_parent(ts, absName, res) < 0 {
		res = NULL
		goto done
	}

done:
	return res
}

const (
	// PyImport_LAZY_NORMAL respects the lazy keyword and __lazy_modules__.
	PyImport_LAZY_NORMAL = 0
	// PyImport_LAZY_ALL makes every import lazy unless forced eager.
	PyImport_LAZY_ALL = 1
)

// PyImport_SetLazyImportsFilter installs filter, or clears it for None.
func PyImport_SetLazyImportsFilter(ts *ThreadState, filter Value) int {
	if Is(filter, Py_None) {
		filter = NULL
	}
	if !filter.IsNULL() && !PyCallable_Check(filter) {
		PyErr_SetString(ts, PyExc_ValueError,
			"filter provided but is not callable")
		return -1
	}
	importsOf(ts.interp).lazyImportsFilter = filter
	return 0
}

// PyImport_GetLazyImportsFilter returns the current lazy imports filter,
// or NULL when none exists.
func PyImport_GetLazyImportsFilter(ts *ThreadState) Value {
	return importsOf(ts.interp).lazyImportsFilter
}

// PyImport_SetLazyImportsMode sets the interpreter's lazy imports mode.
func PyImport_SetLazyImportsMode(ts *ThreadState, mode int) int {
	importsOf(ts.interp).lazyImportsMode.Store(int32(mode))
	return 0
}

// PyImport_GetLazyImportsMode returns the interpreter's lazy imports mode.
func PyImport_GetLazyImportsMode(ts *ThreadState) int {
	return int(importsOf(ts.interp).lazyImportsMode.Load())
}

// PyImport_ImportModuleLevel is PyImport_ImportModuleLevelObject with the
// name as a Go string.
func PyImport_ImportModuleLevel(ts *ThreadState, name string, globals, locals, fromlist Value, level int) Value {
	nameobj := PyUnicode_FromString(name)
	mod := PyImport_ImportModuleLevelObject(ts, nameobj, globals, locals,
		fromlist, level)
	return mod
}

/* Re-import a module of any kind and return its module object, WITH
   INCREMENTED REFERENCE COUNT */

// PyImport_ReloadModule reloads the module m (importlib.reload(m)).
func PyImport_ReloadModule(ts *ThreadState, m Value) Value {
	var reloaded_module Value
	importlib := PyImport_GetModule(ts, _Py_ID.importlib.value())
	if importlib.IsNULL() {
		if PyErr_Occurred(ts) != nil {
			return NULL
		}

		importlib = PyImport_ImportModule(ts, "importlib")
		if importlib.IsNULL() {
			return NULL
		}
	}

	reloaded_module = PyObject_CallMethodOneArg(ts, importlib, _Py_ID.reload.value(), m)
	return reloaded_module
}

/* Higher-level import emulator which emulates the "import" statement
   more accurately -- it invokes the __import__() function from the
   builtins of the current globals.  This means that the import is
   done using whatever import hooks are installed in the current
   environment.
   A dummy list ["__doc__"] is passed as the 4th argument so that
   e.g. PyImport_Import(PyUnicode_FromString("win32com.client.gencache"))
   will return <module "gencache"> instead of <module "win32com">. */

// PyImport_Import imports module_name as the import statement does.
func PyImport_Import(ts *ThreadState, module_name Value) Value {
	var globals, imp, builtins, r Value

	from_list := PyList_New(0).value()

	/* Get the builtins from current globals */
	if g := PyEval_GetGlobals(ts); g != nil { // borrowed
		globals = g.value()
		// XXX Use _PyEval_EnsureBuiltins()?
		builtins = PyObject_GetItem(ts, globals, _Py_ID.__builtins__.value())
		if builtins.IsNULL() {
			// XXX Fall back to interp->builtins or sys.modules['builtins']?
			return NULL
		}
	} else if PyErr_Occurred(ts) != nil {
		return NULL
	} else {
		/* No globals -- use standard builtins, and fake globals */
		globals = PyDict_New()
		if _PyEval_EnsureBuiltinsWithModule(ts, globals, &builtins) < 0 {
			return NULL
		}
	}

	/* Get the __import__ function from the builtins */
	if PyDict_Check(builtins) {
		imp = PyObject_GetItem(ts, builtins, _Py_ID.__import__.value())
		if imp.IsNULL() {
			_PyErr_SetObject(ts, PyExc_KeyError, _Py_ID.__import__.value())
		}
	} else {
		imp = PyObject_GetAttr(ts, builtins, _Py_ID.__import__.value())
	}
	if imp.IsNULL() {
		return NULL
	}

	/* Call the __import__ function with the proper argument list
	   Always use absolute import here.
	   Calling for side-effect of import. */
	if module_name.IsNULL() {
		// The error of Py_BuildValue in PyObject_CallFunction.
		if PyErr_Occurred(ts) == nil {
			PyErr_SetString(ts, PyExc_SystemError, "NULL object passed to Py_BuildValue")
		}
		return NULL
	}
	r = PyObject_CallFunctionObjArgs(ts, imp, module_name, globals,
		globals, from_list, MakeInt(0))
	if r.IsNULL() {
		return NULL
	}

	r = import_get_module(ts, module_name)
	if r.IsNULL() && PyErr_Occurred(ts) == nil {
		_PyErr_SetObject(ts, PyExc_KeyError, module_name)
	}

	return r
}

/*********************/
/* runtime lifecycle */
/*********************/

// _PyImport_Init makes the runtime's table of built-in modules: the
// table of the run, from config.
func _PyImport_Init(runtime *_PyRuntimeState, config *PyConfig) PyStatus {
	if runtime.importsInittab != nil {
		return _PyStatus_ERR("global import state already initialized")
	}
	if init_builtin_modules_table(runtime, config) != 0 {
		return _PyStatus_ERR("a built-in module of the configuration is in the table already")
	}
	return _PyStatus_OK()
}

// _PyImport_Fini frees the runtime's import state. orochi: there is no
// extensions cache to destroy (see the top of the file); the run's table
// of built-in modules is dropped, as fini_builtin_modules_table does, so
// that the run can be initialized again.
func _PyImport_Fini(runtime *_PyRuntimeState) {
	/* Free memory allocated by _PyImport_Init() */
	runtime.importsInittab = nil
}

// _PyImport_Fini2 resets PyImport_Inittab. orochi: the table keeps the
// entries that the modules' Go files added when the program started, which
// later runs need: there is nothing to reset or free.
func _PyImport_Fini2() {
}

/*************************/
/* interpreter lifecycle */
/*************************/

// _PyImport_InitCore installs importlib's importers of built-in and frozen
// modules (importlib._bootstrap) in the interpreter of ts, whose sys
// module is sysmod, when importlib is not 0.
func _PyImport_InitCore(ts *ThreadState, sysmod Value, importlib int) PyStatus {
	// XXX Initialize here: interp->modules and interp->import_func.
	// XXX Initialize here: sys.modules and sys.meta_path.

	if importlib != 0 {
		/* This call sets up builtin and frozen import support */
		if init_importlib(ts, sysmod) < 0 {
			return _PyStatus_ERR("failed to initialize importlib")
		}
	}

	return _PyStatus_OK()
}

/* In some corner cases it is important to be sure that the import
   machinery has been initialized (or not cleaned up yet).  For
   example, see issue #4236 and PyModule_Create2(). */

// _PyImport_IsInitialized reports whether the interpreter has sys.modules.
func _PyImport_IsInitialized(interp *Interpreter) bool {
	if interp.modules == nil {
		return false
	}
	return true
}

/* Clear the direct per-interpreter import state, if not cleared already. */
func _PyImport_ClearCore(interp *Interpreter) {
	/* interp->modules should have been cleaned up and cleared already
	   by _PyImport_FiniCore(). */
	interp.modules = nil
	importsOf(interp).modulesByIndex = nil
	interp.importlib = NULL
	interp.importFunc = NULL
	importsOf(interp).lazyImportFunc = NULL
	// orochi: C's finalize_modules clears these before the last destructors
	// run, whose lazy imports then read a NULL pointer.
	_PyImport_ClearLazyModules(interp)
	importsOf(interp).lazyImportsFilter = NULL
	// orochi: and the code of the frozen modules (unmarshal_frozen_code).
	importsOf(interp).frozenCodeMu.Lock()
	defer importsOf(interp).frozenCodeMu.Unlock()
	importsOf(interp).frozenCode = nil
	importsOf(interp).frozenFuncs = frozenFunctions{}
}

// _PyImport_FiniCore clears sys.meta_path and sys.modules, and the
// interpreter's import state.
func _PyImport_FiniCore(ts *ThreadState, interp *Interpreter) {
	verbose := _PyInterpreterState_GetConfig(interp).Verbose

	if _PySys_ClearAttrString(ts, interp, "meta_path", verbose) < 0 {
		PyErr_FormatUnraisable(ts, "Exception ignored while clearing sys.meta_path")
	}

	// XXX Pull in most of finalize_modules() in pylifecycle.c.

	if _PySys_ClearAttrString(ts, interp, "modules", verbose) < 0 {
		PyErr_FormatUnraisable(ts, "Exception ignored while clearing sys.modules")
	}

	_PyImport_ClearCore(interp)
}

// XXX Add something like _PyImport_Disable() for use early in interp fini?

/* "external" imports */

// init_zipimport puts zipimport.zipimporter first in sys.path_hooks.
func init_zipimport(ts *ThreadState, verbose int) int {
	path_hooks := _PySys_GetRequiredAttrString(ts, "path_hooks")
	if path_hooks.IsNULL() {
		return -1
	}

	if verbose != 0 {
		PySys_WriteStderr(ts, "# installing zipimport hook\n")
	}

	zipimporter := PyImport_ImportModuleAttrString(ts, "zipimport", "zipimporter")
	if zipimporter.IsNULL() {
		PyErr_Clear(ts) /* No zipimporter object -- okay */
		if verbose != 0 {
			PySys_WriteStderr(ts, "# can't import zipimport.zipimporter\n")
		}
	} else {
		/* sys.path_hooks.insert(0, zipimporter) */
		err := PyList_Insert(ts, path_hooks, 0, zipimporter)
		if err < 0 {
			return -1
		}
		if verbose != 0 {
			PySys_WriteStderr(ts, "# installed zipimport hook\n")
		}
	}

	return 0
}

// _PyImport_InitExternal installs importlib's importers of the file
// system (importlib._bootstrap_external) and zipimport's in the
// interpreter of ts.
func _PyImport_InitExternal(ts *ThreadState) PyStatus {
	verbose := _PyInterpreterState_GetConfig(ts.interp).Verbose

	// XXX Initialize here: sys.path_hooks and sys.path_importer_cache.

	if init_importlib_external(ts, ts.interp) != 0 {
		PyErr_Print(ts) // _PyErr_Print(tstate)
		return _PyStatus_ERR("external importer setup failed")
	}

	if init_zipimport(ts, verbose) != 0 {
		PyErr_Print(ts)
		return _PyStatus_ERR("initializing zipimport failed")
	}

	return _PyStatus_OK()
}

// _PyImport_FiniExternal clears sys.path_importer_cache and
// sys.path_hooks.
func _PyImport_FiniExternal(ts *ThreadState, interp *Interpreter) {
	verbose := _PyInterpreterState_GetConfig(interp).Verbose

	// XXX Uninstall importlib metapath importers here?

	if _PySys_ClearAttrString(ts, interp, "path_importer_cache", verbose) < 0 {
		PyErr_FormatUnraisable(ts, "Exception ignored while clearing sys.path_importer_cache")
	}
	if _PySys_ClearAttrString(ts, interp, "path_hooks", verbose) < 0 {
		PyErr_FormatUnraisable(ts, "Exception ignored while clearing sys.path_hooks")
	}
}

/******************/
/* module helpers */
/******************/

// PyImport_ImportModuleAttr returns the attribute attrname of the module
// modname, importing it.
func PyImport_ImportModuleAttr(ts *ThreadState, modname, attrname Value) Value {
	mod := PyImport_Import(ts, modname)
	if mod.IsNULL() {
		return NULL
	}
	result := PyObject_GetAttr(ts, mod, attrname)
	return result
}

// PyImport_ImportModuleAttrString is PyImport_ImportModuleAttr with Go
// strings.
func PyImport_ImportModuleAttrString(ts *ThreadState, modname, attrname string) Value {
	pmodname := PyUnicode_FromString(modname)
	pattrname := PyUnicode_FromString(attrname)
	result := PyImport_ImportModuleAttr(ts, pmodname, pattrname)
	return result
}

// PyImport_InittabHas reports whether name is in the process's table of
// built-in modules. It is for embedding APIs that validate host modules
// before PyImport_AppendInittab, whose duplicate check panics.
func PyImport_InittabHas(name string) bool {
	for _, e := range PyImport_Inittab {
		if e.name == name {
			return true
		}
	}
	return false
}
