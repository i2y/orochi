//go:build testcapi

// Translates the parts of Python/import.c, Python/importdl.c and
// Python/dynload_shlib.c of CPython 3.15.3 that need HAVE_DYNAMIC_LOADING:
// _imp.create_dynamic, _imp.exec_dynamic and _imp.extension_suffixes, the
// running of init and export functions, and the extensions cache, with
// which single-phase modules are loaded again and in other interpreters.
//
// orochi: how this differs from CPython:
//   - A normal build has no dynamic loading (import.go, impmodule.go):
//     this is in the testcapi build, for the modules of testcapi.go.
//     Functions that import.go has for the built-in modules in a smaller
//     form have the prefix dynload_ here.
//   - dlopen reads the stub file (testcapi.go) and finds the library that
//     it names; dlsym finds the symbol in the table of the library. The
//     dlopen flags do nothing.
//   - The key of the extensions cache is the pair of Go strings of the
//     path and the name; the cache is the process's, as C's, under a lock.
//   - extensions_cache_value.m_dict (cached_m_dict, for the interpreter
//     that owns the copy) is only its dict.
//   - The package context is the thread state's in C (a thread-local
//     variable): here it is a field of a table by thread state, set only
//     while an init function runs.
//   - The GIL slots of the free-threaded build are left out.

package vm

import (
	"os"
	"reflect"
	"strings"
	"sync"
)

/* Support for dynamic loading of extension modules */

// _PyImport_DynLoadFiletab are the suffixes of extension modules.
var _PyImport_DynLoadFiletab = []string{
	"." + _PySys_ImplCacheTag + "-" + sysImplementationMultiarch() + ".so",
	".abi3.so",
	".abi3t.so",
	".so",
}

// dlopen returns the symbols of the library of the file at path, or the
// message of dlerror().
func dlopen(ts *ThreadState, path string) (map[string]any, string) {
	data, err := sandboxReadFile(ts, path)
	if err != nil {
		reason := err.Error()
		if errno, ok := sandboxErrno(err); ok {
			reason = sandboxStrerror(errno)
		} else if os.IsNotExist(err) {
			reason = "no such file"
		}
		return nil, "dlopen(" + path + ", 0x0002): tried: '" + path + "' (" + reason + ")"
	}
	s, ok := strings.CutPrefix(string(data), testcapiStubPrefix)
	if ok {
		if lib, ok := testcapiLibraries[strings.TrimSuffix(s, "\n")]; ok {
			return lib, ""
		}
	}
	return nil, "dlopen(" + path + ", 0x0002): tried: '" + path + "' (not an orochi test library)"
}

func _PyImport_FindSharedFuncptr(ts *ThreadState, prefix, shortname, pathname string) any {
	if !strings.Contains(pathname, "/") {
		/* Prefix bare filename with "./" */
		pathname = "./" + pathname
	}

	funcname := prefix + "_" + shortname

	handle, dlerror := dlopen(ts, pathname)
	if handle == nil {
		error_ob := PyUnicode_FromString(dlerror)
		mod_name := PyUnicode_FromString(shortname)
		path := PyUnicode_DecodeFSDefault(ts, pathname)
		if path.IsNULL() {
			return nil
		}
		PyErr_SetImportError(ts, error_ob, mod_name, path)
		return nil
	}
	return handle[funcname]
}

/***********************************/
/* module info to use when loading */
/***********************************/

type hook_prefixes struct{ init_prefix, export_prefix string }

var (
	ascii_only_prefixes = &hook_prefixes{"PyInit", "PyModExport"}
	nonascii_prefixes   = &hook_prefixes{"PyInitU", "PyModExportU"}
)

// dynload_info is _Py_ext_module_loader_info (import.go) with the fields
// for shared libraries.
type dynload_info struct {
	_Py_ext_module_loader_info
	filename_encoded string
	hook_prefixes    *hook_prefixes
	newcontext       string
}

/* Get the variable part of a module's export symbol name.
 * Returns a bytes instance. For non-ASCII-named modules, the name is
 * encoded as per PEP 489.
 * The hook_prefix pointer is set to either ascii_only_prefix or
 * nonascii_prefix, as appropriate.
 */
func get_encoded_name(ts *ThreadState, name Value, hook_prefixes **hook_prefixes) Value {
	/* Get the short name (substring after last dot) */
	name_len := PyUnicode_GET_LENGTH(asStr(name))
	lastdot := PyUnicode_FindChar(asStr(name), '.', 0, name_len, -1)
	if lastdot < -1 {
		return NULL
	} else if lastdot >= 0 {
		name = PyUnicode_Substring(asStr(name), lastdot+1, name_len).value()
	}

	/* Encode to ASCII or Punycode, as needed */
	encoded := PyUnicode_AsEncodedString(ts, name, cstr("ascii"), cstring{})
	if !encoded.IsNULL() {
		*hook_prefixes = ascii_only_prefixes
	} else {
		if PyErr_ExceptionMatches(ts, PyExc_UnicodeEncodeError) {
			PyErr_Clear(ts)
			encoded = PyUnicode_AsEncodedString(ts, name, cstr("punycode"), cstring{})
			if encoded.IsNULL() {
				return NULL
			}
			*hook_prefixes = nonascii_prefixes
		} else {
			return NULL
		}
	}

	/* Replace '-' by '_' */
	return PyBytes_FromStringAndSize(strings.ReplaceAll(PyBytes_AS_STRING(encoded), "-", "_"))
}

func _Py_ext_module_loader_info_init(ts *ThreadState, p_info *dynload_info,
	name, filename Value, origin _Py_ext_module_origin) int {
	var info dynload_info
	info.origin = origin

	if !PyUnicode_Check(name) {
		PyErr_SetString(ts, PyExc_TypeError,
			"module name must be a string")
		return -1
	}
	info.name = name

	info.name_encoded = get_encoded_name(ts, info.name, &info.hook_prefixes)
	if info.name_encoded.IsNULL() {
		return -1
	}

	b := PyUnicode_AsUTF8String(ts, info.name)
	if b.IsNULL() {
		return -1
	}
	info.newcontext = PyBytes_AS_STRING(b)
	if strings.IndexByte(info.newcontext, 0) >= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return -1
	}

	if !filename.IsNULL() {
		if !PyUnicode_Check(filename) {
			PyErr_SetString(ts, PyExc_TypeError,
				"module filename must be a string")
			return -1
		}
		if PyUnicode_FindChar(asStr(filename), 0, 0,
			PyUnicode_GET_LENGTH(asStr(filename)), 1) != -1 {
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			return -1
		}
		info.filename = filename

		b := PyUnicode_EncodeFSDefault(ts, info.filename)
		if b.IsNULL() {
			return -1
		}
		info.filename_encoded = PyBytes_AS_STRING(b)

		info.path = info.filename
	} else {
		info.path = info.name
	}

	*p_info = info
	return 0
}

func _Py_ext_module_loader_info_init_from_spec(ts *ThreadState, p_info *dynload_info, spec Value) int {
	name := PyObject_GetAttrString(ts, spec, "name")
	if name.IsNULL() {
		return -1
	}
	filename := PyObject_GetAttrString(ts, spec, "origin")
	if filename.IsNULL() {
		return -1
	}
	/* We could also accommodate builtin modules here without much trouble. */
	origin := _Py_ext_module_origin_DYNAMIC
	return _Py_ext_module_loader_info_init(ts, p_info, name, filename, origin)
}

/********************************/
/* module init function results */
/********************************/

type _Py_ext_module_kind int

const (
	_Py_ext_module_kind_UNKNOWN     _Py_ext_module_kind = 0
	_Py_ext_module_kind_SINGLEPHASE _Py_ext_module_kind = 1
	_Py_ext_module_kind_MULTIPHASE  _Py_ext_module_kind = 2
	_Py_ext_module_kind_INVALID     _Py_ext_module_kind = 3
)

// The errors of an init function that import.go does not have.
const (
	dynload_result_ERR_UNINITIALIZED _Py_ext_module_loader_result_error_kind = 100 + iota
	dynload_result_ERR_NONASCII_NOT_MULTIPHASE
)

// dynload_result is _Py_ext_module_loader_result (import.go) with the kind
// of the module.
type dynload_result struct {
	_Py_ext_module_loader_result
	kind _Py_ext_module_kind
}

func dynload_result_apply_error(ts *ThreadState, res *dynload_result, name string) {
	var msg string
	switch res.err.kind {
	case dynload_result_ERR_UNINITIALIZED:
		msg = "init function of %s returned uninitialized object"
	case dynload_result_ERR_NONASCII_NOT_MULTIPHASE:
		msg = "initialization of %s did not return PyModuleDef"
	default:
		_Py_ext_module_loader_result_apply_error(ts, &res._Py_ext_module_loader_result, name)
		return
	}
	res._Py_ext_module_loader_result = _Py_ext_module_loader_result{}
	PyErr_Format(ts, PyExc_SystemError, msg, name)
}

/********************************************/
/* getting/running the module init function */
/********************************************/

func _PyImport_GetModuleExportHooks(ts *ThreadState, info *dynload_info,
	modinit *PyModInitFunction, modexport *PyModExportFunction) int {
	*modinit = nil
	*modexport = nil

	name_buf := PyBytes_AS_STRING(info.name_encoded)

	exportfunc := _PyImport_FindSharedFuncptr(ts,
		info.hook_prefixes.export_prefix,
		name_buf, info.filename_encoded)
	if exportfunc != nil {
		*modexport = exportfunc.(PyModExportFunction)
		return 2
	}
	if PyErr_Occurred(ts) != nil {
		return -1
	}

	exportfunc = _PyImport_FindSharedFuncptr(ts,
		info.hook_prefixes.init_prefix,
		name_buf, info.filename_encoded)
	if exportfunc != nil {
		*modinit = exportfunc.(PyModInitFunction)
		return 1
	}

	if PyErr_Occurred(ts) == nil {
		msg := PyUnicode_FromFormat(ts,
			"dynamic module does not define "+
				"module export function (%s_%s or %s_%s)",
			info.hook_prefixes.export_prefix, name_buf,
			info.hook_prefixes.init_prefix, name_buf)
		if !msg.IsNULL() {
			PyErr_SetImportError(ts, msg, info.name, info.filename)
		}
	}
	return -1
}

func dynload_RunModInitFunc(ts *ThreadState, p0 PyModInitFunction,
	info *dynload_info, p_res *dynload_result) int {
	res := dynload_result{kind: _Py_ext_module_kind_UNKNOWN}

	/* Call the module init function. */

	/* Package context is needed for single-phase init */
	oldcontext := _PyImport_SwapPackageContext(ts, cstr(info.newcontext))
	m := p0(ts)
	_PyImport_SwapPackageContext(ts, oldcontext)

	/* Validate the result (and populate "res". */

	if m.IsNULL() {
		/* The init func for multi-phase init modules is expected
		 * to return a PyModuleDef after calling PyModuleDef_Init().
		 * That function never raises an exception nor returns NULL,
		 * so at this point it must be a single-phase init modules. */
		res.kind = _Py_ext_module_kind_SINGLEPHASE
		if PyErr_Occurred(ts) != nil {
			_Py_ext_module_loader_result_set_error(ts,
				&res._Py_ext_module_loader_result, _Py_ext_module_loader_result_EXCEPTION)
		} else {
			_Py_ext_module_loader_result_set_error(ts,
				&res._Py_ext_module_loader_result, _Py_ext_module_loader_result_ERR_MISSING)
		}
		goto error
	} else if PyErr_Occurred(ts) != nil {
		/* Likewise, we infer that this is a single-phase init module. */
		res.kind = _Py_ext_module_kind_SINGLEPHASE
		_Py_ext_module_loader_result_set_error(ts,
			&res._Py_ext_module_loader_result, _Py_ext_module_loader_result_ERR_UNREPORTED_EXC)
		goto error
	}

	if Py_TYPE(m) == nil {
		/* This can happen when a PyModuleDef is returned without calling
		 * PyModuleDef_Init on it
		 */
		_Py_ext_module_loader_result_set_error(ts,
			&res._Py_ext_module_loader_result, dynload_result_ERR_UNINITIALIZED)
		res.kind = _Py_ext_module_kind_INVALID
		goto error
	}

	if PyObject_TypeCheck(m, &PyModuleDef_Type) {
		/* multi-phase init */
		res.kind = _Py_ext_module_kind_MULTIPHASE
		res.def = cast[PyModuleDef](m.O)
		/* Run PyModule_FromDefAndSpec() to finish loading the module. */
	} else if info.hook_prefixes == nonascii_prefixes {
		/* Non-ASCII is only supported for multi-phase init. */
		res.kind = _Py_ext_module_kind_MULTIPHASE
		/* Don't allow legacy init for non-ASCII module names. */
		_Py_ext_module_loader_result_set_error(ts,
			&res._Py_ext_module_loader_result, dynload_result_ERR_NONASCII_NOT_MULTIPHASE)
		goto error
	} else {
		/* single-phase init (legacy) */
		res.kind = _Py_ext_module_kind_SINGLEPHASE
		res.module = m

		if !PyModule_Check(m) {
			_Py_ext_module_loader_result_set_error(ts,
				&res._Py_ext_module_loader_result, _Py_ext_module_loader_result_ERR_NOT_MODULE)
			goto error
		}

		res.def = asModule(m).mdDef // _PyModule_GetDefOrNull(m)
		if res.def == nil {
			PyErr_Clear(ts)
			_Py_ext_module_loader_result_set_error(ts,
				&res._Py_ext_module_loader_result, _Py_ext_module_loader_result_ERR_MISSING_DEF)
			goto error
		}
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

/* Make sure name is fully qualified.

   This is a bit of a hack: when the shared library is loaded,
   the module name is "package.module", but the module calls
   PyModule_Create*() with just "module" for the name.  The shared
   library loader squirrels away the true name of the module in
   _PyRuntime.imports.pkgcontext, and PyModule_Create*() will
   substitute this (if the name actually matches).
*/

var pkgcontexts sync.Map // *ThreadState -> cstring

func _PyImport_ResolveNameWithPackageContext(ts *ThreadState, name string) string {
	if v, ok := pkgcontexts.Load(ts); ok {
		pkgcontext := v.(cstring).s
		p := strings.LastIndexByte(pkgcontext, '.')
		if p >= 0 && name == pkgcontext[p+1:] {
			name = pkgcontext
			pkgcontexts.Delete(ts)
		}
	}
	return name
}

func _PyImport_SwapPackageContext(ts *ThreadState, newcontext cstring) cstring {
	var oldcontext cstring
	if v, ok := pkgcontexts.Load(ts); ok {
		oldcontext = v.(cstring)
	}
	if newcontext.isNULL() {
		pkgcontexts.Delete(ts)
	} else {
		pkgcontexts.Store(ts, newcontext)
	}
	return oldcontext
}

// _PyImport_ClearExtension forgets the single-phase module name of the
// file filename.
// Currently, this is only used for testing.
// (See _testinternalcapi.clear_extension().)
// If adding another use, be careful about modules that import themselves
// recursively (see gh-123880).
func _PyImport_ClearExtension(ts *ThreadState, name, filename Value) int {
	interp := ts.interp

	/* Clearing a module's C globals is up to the module. */
	if clear_singlephase_extension(ts, interp, name, filename) < 0 {
		return -1
	}

	// In the future we'll probably also make sure the extension's
	// file handle (and DL handle) is closed (requires saving it).

	return 0
}

/*****************************/
/* single-phase init modules */
/*****************************/

/* Magic for extension modules (built-in as well as dynamically
   loaded).  To prevent initializing an extension module more than
   once, we keep a static dictionary 'extensions' keyed by the tuple
   (module name, module name)  (for built-in modules) or by
   (filename, module name) (for dynamically loaded modules), containing these
   modules. */

type extensions_cache_key struct{ path, name string }

type extensions_cache_value struct {
	def *PyModuleDef

	/* The function used to re-initialize the module.
	   This is only set for legacy (single-phase init) extension modules
	   and only used for those that support multiple initializations
	   (m_size >= 0).
	   It is set by update_global_state_for_extension(). */
	m_init PyModInitFunction

	/* The module's index into its interpreter's modules_by_index cache.
	   This is set for all extension modules but only used for legacy ones.
	   (See PyInterpreterState.modules_by_index for more info.) */
	m_index int

	/* A copy of the module's __dict__ after the first time it was loaded.
	   This is only set/used for legacy modules that do not support
	   multiple initializations.
	   It is set exclusively by fixup_cached_def(). */
	m_dict Value

	origin _Py_ext_module_origin
}

// dynload_extensions is _PyRuntime.imports.extensions.
var dynload_extensions struct {
	mutex     sync.Mutex
	hashtable map[extensions_cache_key]*extensions_cache_value
}

// _set_module_index sets the index of def (def->m_base.m_index), 0 for
// none.
func _set_module_index(def *PyModuleDef, index int) {
	moduleDefIndexes.mu.Lock()
	defer moduleDefIndexes.mu.Unlock()
	if index == 0 {
		delete(moduleDefIndexes.m, def)
	} else {
		moduleDefIndexes.m[def] = index
	}
}

func fixup_cached_def(value *extensions_cache_value) {
	/* For the moment, the values in the def's m_base may belong
	 * to another module, and we're replacing them here.  This can
	 * cause problems later if the old module is reloaded. */
	def := value.def
	def.mInit = value.m_init
	_set_module_index(def, value.m_index)

	/* Different modules can share the same def, so we can't just
	 * expect m_copy to be NULL. */
	if !value.m_dict.IsNULL() {
		def.mCopy = value.m_dict
	}
}

func init_cached_m_dict(ts *ThreadState, value *extensions_cache_value, m_dict Value) int {
	if m_dict.IsNULL() {
		return 0
	}
	copied := PyDict_Copy(ts, m_dict)
	if copied.IsNULL() {
		return -1
	}
	value.m_dict = copied
	return 0
}

func extensions_key(path, name Value) extensions_cache_key {
	return extensions_cache_key{PyUnicode_AsUTF8(asStr(path)), PyUnicode_AsUTF8(asStr(name))}
}

func _extensions_cache_get(path, name Value) *extensions_cache_value {
	dynload_extensions.mutex.Lock()
	defer dynload_extensions.mutex.Unlock()
	return dynload_extensions.hashtable[extensions_key(path, name)]
}

func _extensions_cache_set(ts *ThreadState, path, name Value,
	def *PyModuleDef, m_init PyModInitFunction,
	m_index int, m_dict Value,
	origin _Py_ext_module_origin) *extensions_cache_value {
	dynload_extensions.mutex.Lock()
	defer dynload_extensions.mutex.Unlock()

	if dynload_extensions.hashtable == nil {
		dynload_extensions.hashtable = map[extensions_cache_key]*extensions_cache_value{}
	}

	/* Create a cached value to populate for the module. */
	key := extensions_key(path, name)
	if value := dynload_extensions.hashtable[key]; value != nil {
		/* gh-123880: If there's an existing cache value, it means a module is
		 * being imported recursively from its PyInit_* or Py_mod_* function.
		 * (That function presumably handles returning a partially
		 *  constructed module in such a case.)
		 * We can reuse the existing cache value; it is owned by the cache.
		 * (Entries get removed from it in exceptional circumstances,
		 *  after interpreter shutdown, and in runtime shutdown.)
		 */
		return value
	}

	/* Populate the new cache value data. */
	newvalue := &extensions_cache_value{
		def:     def,
		m_init:  m_init,
		m_index: m_index,
		/* m_dict is set by set_cached_m_dict(). */
		origin: origin,
	}
	if init_cached_m_dict(ts, newvalue, m_dict) < 0 {
		return nil
	}
	fixup_cached_def(newvalue)

	dynload_extensions.hashtable[key] = newvalue
	return newvalue
}

func _extensions_cache_delete(path, name Value) {
	dynload_extensions.mutex.Lock()
	defer dynload_extensions.mutex.Unlock()
	key := extensions_key(path, name)
	value := dynload_extensions.hashtable[key]
	if value == nil {
		return
	}
	delete(dynload_extensions.hashtable, key)
	value.m_dict = NULL
	value.def.mCopy = NULL // del_cached_def
}

func switch_to_main_interpreter(ts *ThreadState) *ThreadState {
	if _Py_IsMainInterpreter(ts.interp) {
		return ts
	}
	main_tstate := _PyThreadState_NewBoundTo(
		_PyInterpreterState_Main(ts.interp.runtime), _PyThreadState_WHENCE_EXEC, ts)
	if main_tstate == nil {
		return nil
	}
	PyThreadState_Swap(ts, main_tstate)
	return main_tstate
}

func switch_back_from_main_interpreter(ts, main_tstate *ThreadState) {
	/* Handle any exceptions, which we cannot propagate directly
	 * to the subinterpreter. */
	if PyErr_Occurred(main_tstate) != nil {
		if PyErr_ExceptionMatches(main_tstate, PyExc_MemoryError) {
			/* We trust it will be caught again soon. */
			PyErr_Clear(main_tstate)
		} else {
			/* Printing the exception should be sufficient. */
			PyErr_PrintEx(main_tstate, 0)
		}
	}

	PyThreadState_Clear(main_tstate)
	PyThreadState_Swap(main_tstate, ts)
	PyThreadState_Delete(main_tstate)
}

type singlephase_global_update struct {
	m_init  PyModInitFunction
	m_index int
	m_dict  Value
	origin  _Py_ext_module_origin
}

func update_global_state_for_extension(ts *ThreadState,
	path, name Value,
	def *PyModuleDef,
	singlephase *singlephase_global_update) *extensions_cache_value {
	var cached *extensions_cache_value
	var m_init PyModInitFunction
	var m_dict Value

	/* Set up for _extensions_cache_set(). */
	if singlephase.m_init != nil {
		/* Remember pointer to module init function. */
		// XXX If two modules share a def then def->m_base will
		// reflect the last one added (here) to the global cache.
		// We should prevent this somehow.  The simplest solution
		// is probably to store m_copy/m_init in the cache along
		// with the def, rather than within the def.
		m_init = singlephase.m_init
	} else {
		// gh-88216: Extensions and def->m_base.m_copy can be updated
		// when the extension module doesn't support sub-interpreters.
		m_dict = singlephase.m_dict
	}

	/* Add the module's def to the global cache. */
	// XXX Why special-case the main interpreter?
	if _Py_IsMainInterpreter(ts.interp) || def.MSize == -1 {
		cached = _extensions_cache_set(ts,
			path, name, def, m_init, singlephase.m_index, m_dict,
			singlephase.origin)
		if cached == nil {
			// XXX Ignore this error?  Doing so would effectively
			// mark the module as not loadable.
			return nil
		}
	}

	return cached
}

/* For multi-phase init modules, the module is finished
 * by PyModule_FromDefAndSpec(). */
func dynload_finish_singlephase_extension(ts *ThreadState, mod Value,
	cached *extensions_cache_value, name, modules Value) int {
	index := cached.m_index // _get_cached_module_index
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

func dynload_reload_singlephase_extension(ts *ThreadState,
	cached *extensions_cache_value, info *dynload_info) Value {
	def := cached.def
	var mod Value

	/* It may have been successfully imported previously
	   in an interpreter that allows legacy modules
	   but is not allowed in the current interpreter. */
	name_buf := PyUnicode_AsUTF8(asStr(info.name))
	if _PyImport_CheckSubinterpIncompatibleExtensionAllowed(ts, name_buf) < 0 {
		return NULL
	}

	modules := get_modules_dict(ts, true).value()
	if def.MSize == -1 {
		/* Module does not support repeated initialization */
		// XXX Copying the cached dict may break interpreter isolation.
		// We could solve this by temporarily acquiring the original
		// interpreter's GIL.
		m_copy := cached.def.mCopy // get_cached_m_dict
		if m_copy.IsNULL() {
			return NULL
		}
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
	} else {
		// XXX Use cached->m_init.
		p0 := def.mInit
		if p0 == nil {
			return NULL
		}
		var res dynload_result
		if dynload_RunModInitFunc(ts, p0, info, &res) < 0 {
			dynload_result_apply_error(ts, &res, name_buf)
			return NULL
		}
		mod = res.module
		/* Tchnically, the init function could return a different module def.
		 * Then we would probably need to update the global cache.
		 * However, we don't expect anyone to change the def. */

		/* Remember the filename as the __file__ attribute */
		if !info.filename.IsNULL() {
			if PyModule_AddObjectRef(ts, mod, "__file__", info.filename) < 0 {
				PyErr_Clear(ts) /* Not important enough to report */
			}
		}

		if PyObject_SetItem(ts, modules, info.name, mod) == -1 {
			return NULL
		}
	}

	index := cached.m_index
	if _modules_by_index_set(ts, ts.interp, index, mod) < 0 {
		PyObject_DelItem(ts, modules, info.name)
		return NULL
	}

	return mod
}

func dynload_find_extension(ts *ThreadState, info *dynload_info,
	p_cached **extensions_cache_value) Value {
	/* Only single-phase init modules will be in the cache. */
	cached := _extensions_cache_get(info.path, info.name)
	if cached == nil {
		return NULL
	}
	*p_cached = cached

	/* It may have been successfully imported previously
	   in an interpreter that allows legacy modules
	   but is not allowed in the current interpreter. */
	name_buf := PyUnicode_AsUTF8(asStr(info.name))
	if _PyImport_CheckSubinterpIncompatibleExtensionAllowed(ts, name_buf) < 0 {
		return NULL
	}

	mod := dynload_reload_singlephase_extension(ts, cached, info)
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

func import_run_modexport(ts *ThreadState, ex0 PyModExportFunction,
	info *dynload_info, spec Value) Value {
	/* This is like import_run_extension, but avoids interpreter switching
	 * and code for for single-phase modules.
	 */
	slots := ex0(ts)
	if slots == nil {
		if PyErr_Occurred(ts) == nil {
			PyErr_Format(ts,
				PyExc_SystemError,
				"module export hook for module %R failed without setting an exception",
				info.name)
		}
		return NULL
	}
	if PyErr_Occurred(ts) != nil {
		PyErr_Format(ts,
			PyExc_SystemError,
			"module export hook for module %R raised unreported exception",
			info.name)
	}
	result := PyModule_FromSlotsAndSpec(ts, slots, spec)
	if result.IsNULL() {
		return NULL
	}
	if PyModule_Check(result) {
		mod := asModule(result)
		if mod.mdToken == nil {
			mod.mdToken = &slots[0]
		}
	}
	return result
}

// dynload_run_extension is import_run_extension of C. See there for why
// the init function runs in the main interpreter.
func dynload_run_extension(ts *ThreadState, p0 PyModInitFunction,
	info *dynload_info, spec, modules Value) Value {
	var mod Value
	var def *PyModuleDef
	var cached *extensions_cache_value
	name_buf := PyBytes_AS_STRING(info.name_encoded)

	switched := false
	/* We *could* leave in place a legacy interpreter here
	 * (one that shares obmalloc/GIL with main interp),
	 * but there isn't a big advantage, we anticipate
	 * such interpreters will be increasingly uncommon,
	 * and the code is a bit simpler if we always switch
	 * to the main interpreter. */
	main_tstate := switch_to_main_interpreter(ts)
	if main_tstate == nil {
		return NULL
	} else if main_tstate != ts {
		switched = true
		/* In the switched case, we could play it safe
		 * by getting the main interpreter's import lock here.
		 * It's unlikely to matter though. */
	}

	var res dynload_result
	rc := dynload_RunModInitFunc(main_tstate, p0, info, &res)
	if rc >= 0 {
		mod = res.module
		res.module = NULL
		def = res.def

		/* Do anything else that should be done
		 * while still using the main interpreter. */
		if res.kind == _Py_ext_module_kind_SINGLEPHASE {
			/* Remember the filename as the __file__ attribute */
			if !info.filename.IsNULL() {
				filename := info.filename
				if switched {
					// The original filename may be allocated by subinterpreter's
					// obmalloc, so we create a copy here.
					filename = PyUnicode_FromString(PyUnicode_AsUTF8(asStr(info.filename)))
				}
				if PyModule_AddObjectRef(main_tstate, mod, "__file__", filename) < 0 {
					PyErr_Clear(main_tstate) /* Not important enough to report */
				}
			}

			/* Update global import state. */
			singlephase := singlephase_global_update{
				// XXX Modules that share a def should each get their own index,
				// whereas currently they share (which means the per-interpreter
				// cache is less reliable than it should be).
				m_index: _get_module_index_from_def(def),
				origin:  info.origin,
			}
			// gh-88216: Extensions and def->m_base.m_copy can be updated
			// when the extension module doesn't support sub-interpreters.
			if def.MSize == -1 {
				/* We will reload from m_copy. */
				singlephase.m_dict = PyModule_GetDict(main_tstate, mod)
			} else {
				/* We will reload via the init function. */
				singlephase.m_init = p0
			}
			cached = update_global_state_for_extension(
				main_tstate, info.path, info.name, def, &singlephase)
			if cached == nil {
				goto main_finally
			}
		}
	}

main_finally:
	if rc < 0 {
		dynload_result_apply_error(main_tstate, &res, name_buf)
	}

	/* Switch back to the subinterpreter. */
	if switched {
		// gh-144601: The exception object can't be transferred across
		// interpreters. Instead, we print out an unraisable exception, and
		// then raise a different exception for the calling interpreter.
		if rc < 0 {
			PyErr_FormatUnraisable(main_tstate, "Exception while importing from subinterpreter")
		}
		switch_back_from_main_interpreter(ts, main_tstate)
		/* Any module we got from the init function will have to be
		 * reloaded in the subinterpreter. */
		mod = NULL
		if rc < 0 {
			PyErr_SetString(ts, PyExc_ImportError,
				"failed to import from subinterpreter due to exception")
			return NULL
		}
	}

	/*****************************************************************/
	/* At this point we are back to the interpreter we started with. */
	/*****************************************************************/

	/* Finally we handle the error return from _PyImport_RunModInitFunc(). */
	if rc < 0 {
		return NULL
	}

	if res.kind == _Py_ext_module_kind_MULTIPHASE {
		/* Note that we cheat a little by not repeating the calls
		 * to _PyImport_GetModuleExportHooks() and _PyImport_RunModInitFunc(). */
		mod = PyModule_FromDefAndSpec(ts, def, spec)
		if mod.IsNULL() {
			return NULL
		}
	} else {
		if _PyImport_CheckSubinterpIncompatibleExtensionAllowed(ts, name_buf) < 0 {
			return NULL
		}

		if switched {
			/* We switched to the main interpreter to run the init
			 * function, so now we will "reload" the module from the
			 * cached data using the original subinterpreter. */
			mod = dynload_reload_singlephase_extension(ts, cached, info)
			if mod.IsNULL() {
				return NULL
			}
		} else {
			/* Update per-interpreter import state. */
			modules := get_modules_dict(ts, true)
			if dynload_finish_singlephase_extension(
				ts, mod, cached, info.name, modules.value()) < 0 {
				return NULL
			}
		}
	}

	return mod
}

// Used in _PyImport_ClearExtension; see notes there.
func clear_singlephase_extension(ts *ThreadState, interp *Interpreter, name, path Value) int {
	cached := _extensions_cache_get(path, name)
	if cached == nil {
		return 0
	}
	def := cached.def

	/* Clear data set when the module was initially loaded. */
	def.mInit = nil
	def.mCopy = NULL
	_set_module_index(def, 0)

	/* Clear the PyState_*Module() cache entry. */
	index := cached.m_index
	if _modules_by_index_check(interp, index) == "" {
		if _modules_by_index_clear_one(ts, interp, index) < 0 {
			return -1
		}
	}

	// orochi: C switches to the main interpreter to clean up the cache,
	// whose objects are its own; here they are Go values.

	/* Clear the cached module def. */
	_extensions_cache_delete(path, name)

	return 0
}

/**************/
/* the module */
/**************/

const _imp_create_dynamic__doc__ = "create_dynamic($module, spec, file=<unrepresentable>, /)\n" +
	"--\n" +
	"\n" +
	"Create an extension module."

func _imp_create_dynamic(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	var file Value

	if !_PyArg_CheckPositional(ts, "create_dynamic", nargs, 1, 2) {
		return NULL
	}
	spec := args[0]
	if nargs >= 2 {
		file = args[1]
	}
	return _imp_create_dynamic_impl(ts, module, spec, file)
}

func _imp_create_dynamic_impl(ts *ThreadState, module, spec, file Value) Value {
	var info dynload_info
	if _Py_ext_module_loader_info_init_from_spec(ts, &info, spec) < 0 {
		return NULL
	}

	var cached *extensions_cache_value
	mod := dynload_find_extension(ts, &info, &cached)
	if !mod.IsNULL() {
		return mod
	} else if PyErr_Occurred(ts) != nil {
		return NULL
	}
	/* Otherwise it must be multi-phase init or the first time it's loaded. */

	/* If the module was added to the global cache
	 * but def->m_base.m_copy was cleared (e.g. subinterp fini)
	 * then we have to do a little dance here. */
	if cached != nil {
		/* For now we clear the cache and move on. */
		_extensions_cache_delete(info.path, info.name)
	}

	if PySys_Audit(ts, "import", info.name, info.filename,
		Py_None, Py_None, Py_None) < 0 {
		return NULL
	}

	/* We would move this (and the fclose() below) into
	 * _PyImport_GetModuleExportHooks(), but it isn't clear if the intervening
	 * code relies on fp still being open. */
	if !file.IsNULL() {
		fp, _ := Py_fopen(ts, info.filename, "r")
		if fp == nil {
			return NULL
		}
		defer fp.Close()
	}

	var p0 PyModInitFunction
	var ex0 PyModExportFunction
	_PyImport_GetModuleExportHooks(ts, &info, &p0, &ex0)
	if ex0 != nil {
		return import_run_modexport(ts, ex0, &info, spec)
	}
	if p0 == nil {
		return NULL
	}

	return dynload_run_extension(ts, p0, &info, spec, get_modules_dict(ts, true).value())
}

const _imp_exec_dynamic__doc__ = "exec_dynamic($module, mod, /)\n" +
	"--\n" +
	"\n" +
	"Initialize an extension module."

func _imp_exec_dynamic(ts *ThreadState, module, mod Value) Value {
	_return_value := _imp_exec_dynamic_impl(ts, module, mod)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromLong(int64(_return_value))
}

func _imp_exec_dynamic_impl(ts *ThreadState, module, mod Value) int {
	// exec_builtin_or_dynamic
	if !PyModule_Check(mod) {
		return 0
	}

	state := PyModule_GetState(ts, mod)
	if state != nil {
		/* Already initialized; skip reload */
		return 0
	}

	return PyModule_Exec(ts, mod)
}

func dynload_extension_suffixes(ts *ThreadState, module Value) Value {
	list := PyList_New(0).value()
	for _, suffix := range _PyImport_DynLoadFiletab {
		if PyList_Append(ts, list, PyUnicode_FromString(suffix)) < 0 {
			return NULL
		}
	}
	return list
}

// sameSlice reports whether a and b are the same slice (C compares the
// pointers of the arrays).
func sameSlice[T any](a, b []T) bool {
	if len(a) != len(b) {
		return false
	}
	return len(a) == 0 || &a[0] == &b[0]
}

// sameSlotFunc reports whether the values a and b of two slots, functions
// or nil, are the same function.
func sameSlotFunc(a, b any) bool {
	if _PySlot_isNULL(a) || _PySlot_isNULL(b) {
		return _PySlot_isNULL(a) == _PySlot_isNULL(b)
	}
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	if va.Kind() != vb.Kind() || va.Kind() != reflect.Func {
		return false
	}
	return va.Pointer() == vb.Pointer()
}

func init() {
	for i := range imp_methods {
		if imp_methods[i].MlName == "extension_suffixes" {
			imp_methods[i].MlMeth = methNoargs(dynload_extension_suffixes)
		}
	}
	imp_methods = append(imp_methods,
		PyMethodDef{MlName: "create_dynamic", MlMeth: methFastcall(_imp_create_dynamic), MlFlags: METH_FASTCALL,
			MlDoc: _imp_create_dynamic__doc__},
		PyMethodDef{MlName: "exec_dynamic", MlMeth: methO(_imp_exec_dynamic), MlFlags: METH_O,
			MlDoc: _imp_exec_dynamic__doc__},
		PyMethodDef{MlName: "_testcapi_stubs", MlMeth: methNoargs(_imp__testcapi_stubs), MlFlags: METH_NOARGS})
	imp_module.MMethods = imp_methods
}
