// Translates Objects/moduleobject.c of CPython 3.15.3: modules. orochi:
// a module written in Go is described by a PyModuleDef of Go functions;
// its exec function is MExec, and its other slots (MSlots) say whether it
// supports subinterpreters (Py_mod_multiple_interpreters, which
// PyModule_FromDef checks as PyModule_FromDefAndSpec2 does) and whether it
// needs the GIL (Py_mod_gil, which, as in CPython's build with the GIL,
// changes nothing). Module state of a given size and the rest of the
// extension-module API (the module spec, Py_mod_create, the ABI checks)
// are left out.

package vm

import (
	"path/filepath"
	"strings"
	"unsafe"
)

// PyModuleDef describes a module written in Go.
type PyModuleDef struct {
	moduleDefTestcapi // nothing in a normal build (testcapi_off.go)

	MName    string
	MDoc     string
	MMethods []PyMethodDef
	// MSlots are the module's slots (m_slots) other than its exec
	// function: Py_mod_multiple_interpreters and Py_mod_gil.
	MSlots []PyModuleDef_Slot
	// MExec, when not nil, runs after the methods are added (CPython's
	// Py_mod_exec slot).
	MExec func(ts *ThreadState, module Value) int
	// MExecLate says that MExec runs when the import system executes the
	// module (_imp.exec_builtin), as CPython runs every Py_mod_exec slot,
	// and not when it makes it. A module needs it whose exec function
	// imports Python modules that import the module: they find it in
	// sys.modules. Its functions must stand a module that was not executed.
	MExecLate bool
}

/* --- Include/moduleobject.h -------------------------------------------- */

// PyModuleDef_Slot is a slot of a module definition. orochi: the values
// are those of Py_mod_multiple_interpreters and Py_mod_gil, C's void
// pointers that are small integers.
type PyModuleDef_Slot struct {
	Slot  int
	Value uintptr
}

// The slot IDs. orochi: Py_mod_create and Py_mod_exec have no slot here
// (MExec is the exec function), so their IDs are unknown slot IDs in
// MSlots.
const (
	Py_mod_create                = 1
	Py_mod_exec                  = 2
	Py_mod_multiple_interpreters = 3
	Py_mod_gil                   = 4
	_Py_mod_LAST_SLOT            = 4
)

/* for Py_mod_multiple_interpreters: */
const (
	Py_MOD_MULTIPLE_INTERPRETERS_NOT_SUPPORTED = 0
	Py_MOD_MULTIPLE_INTERPRETERS_SUPPORTED     = 1
	Py_MOD_PER_INTERPRETER_GIL_SUPPORTED       = 2
)

/* for Py_mod_gil: */
const (
	Py_MOD_GIL_USED     = 0
	Py_MOD_GIL_NOT_USED = 1
)

// perInterpreterGILModuleSlots are the slots of the modules of CPython's
// standard library that orochi translates, but _suggestions: each
// supports interpreters with a GIL of their own and does not need the GIL
// ({Py_mod_multiple_interpreters, Py_MOD_PER_INTERPRETER_GIL_SUPPORTED},
// {Py_mod_gil, Py_MOD_GIL_NOT_USED}). The core modules (sys, builtins)
// have no slots.
var perInterpreterGILModuleSlots = []PyModuleDef_Slot{
	{Py_mod_multiple_interpreters, Py_MOD_PER_INTERPRETER_GIL_SUPPORTED},
	{Py_mod_gil, Py_MOD_GIL_NOT_USED},
}

// suggestionsModuleSlots are the slots of the _suggestions and _tracemalloc
// modules, which do not support subinterpreters (Modules/_suggestions.c,
// Modules/_tracemalloc.c).
var suggestionsModuleSlots = []PyModuleDef_Slot{
	{Py_mod_multiple_interpreters, Py_MOD_MULTIPLE_INTERPRETERS_NOT_SUPPORTED},
	{Py_mod_gil, Py_MOD_GIL_NOT_USED},
}

// PyModuleObject is a module.
type PyModuleObject struct {
	Object
	mdDict         *DictObject
	mdDef          *PyModuleDef
	moduleTestcapi // nothing in a normal build (testcapi_off.go)
	mdState        any
	mdWeaklist     *weakrefList
	// for logging purposes after md_dict is cleared
	mdName Value
}

// PyModule_Type is the type of modules.
var PyModule_Type TypeObject

// PyModule_Check reports whether op is a module.
func PyModule_Check(op Value) bool { return PyObject_TypeCheck(op, &PyModule_Type) }

// PyModule_CheckExact reports whether op is an exact module.
func PyModule_CheckExact(op Value) bool { return Py_IS_TYPE(op, &PyModule_Type) }

// asModule returns the module op refers to.
func asModule(op Value) *PyModuleObject { return cast[PyModuleObject](op.O) }

// _PyModule_GetDict returns the dict of the module mod.
func _PyModule_GetDict(mod Value) *DictObject { return asModule(mod).mdDict }

// module_init_dict sets the module attributes that every module has.
func module_init_dict(ts *ThreadState, mod *PyModuleObject, mdDict *DictObject, name, doc Value) int {
	if doc.IsNULL() {
		doc = Py_None
	}
	d := mdDict.value()
	if PyDict_SetItem(ts, d, _Py_ID.__name__.value(), name) != 0 {
		return -1
	}
	if PyDict_SetItem(ts, d, _Py_ID.__doc__.value(), doc) != 0 {
		return -1
	}
	if PyDict_SetItem(ts, d, _Py_ID.__package__.value(), Py_None) != 0 {
		return -1
	}
	if PyDict_SetItem(ts, d, _Py_ID.__loader__.value(), Py_None) != 0 {
		return -1
	}
	if PyDict_SetItem(ts, d, _Py_ID.__spec__.value(), Py_None) != 0 {
		return -1
	}
	if PyUnicode_CheckExact(name) {
		mod.mdName = name
	}
	return 0
}

// new_module_notrack allocates a module of type mt with an empty dict.
func new_module_notrack(ts *ThreadState, mt *TypeObject) *PyModuleObject {
	mv := PyType_GenericAlloc(ts, mt, 0)
	if mv.IsNULL() {
		return nil
	}
	m := asModule(mv)
	m.mdDef = nil
	m.mdState = nil
	m.mdWeaklist = nil
	m.mdName = NULL
	m.mdDict = newDict()
	// orochi's counterpart of the module_dict_watcher's dict watch
	// (track_module): a lazy import object stored over an existing entry
	// of a module dict invalidates the inline caches holding its entries.
	dictWatchLazy(m.mdDict)
	return m
}

// new_module is module.__new__.
func new_module(ts *ThreadState, mt *TypeObject, args *TupleObject, kws *DictObject) Value {
	m := new_module_notrack(ts, mt)
	if m == nil {
		return NULL
	}
	return valueOf(m)
}

// PyModule_NewObject returns a new module named name.
func PyModule_NewObject(ts *ThreadState, name Value) Value {
	m := new_module_notrack(ts, &PyModule_Type)
	if m == nil {
		return NULL
	}
	if module_init_dict(ts, m, m.mdDict, name, NULL) != 0 {
		return NULL
	}
	return valueOf(m)
}

// PyModule_New returns a new module named name.
func PyModule_New(ts *ThreadState, name string) Value {
	return PyModule_NewObject(ts, PyUnicode_FromString(name))
}

// _add_methods_to_object adds the functions of functions to module, bound
// to it.
func _add_methods_to_object(ts *ThreadState, module, name Value, functions []PyMethodDef) int {
	for i := range functions {
		fdef := &functions[i]
		if fdef.MlFlags&METH_CLASS != 0 || fdef.MlFlags&METH_STATIC != 0 {
			PyErr_SetString(ts, PyExc_ValueError, "module functions cannot set METH_CLASS or METH_STATIC")
			return -1
		}
		fn := PyCFunction_NewEx(fdef, module, name)
		if fn.IsNULL() {
			return -1
		}
		if PyObject_SetAttrString(ts, module, fdef.MlName, fn) != 0 {
			return -1
		}
	}
	return 0
}

// PyModule_FromDef returns the module that def describes, made in the
// interpreter of ts, with its functions added and its exec function run
// (CPython's PyModule_FromDefAndSpec followed by PyModule_ExecDef, for a
// multi-phase init module, as orochi's built-in modules are: import.go).
// It checks the slots of def first, as PyModule_FromDefAndSpec2 does: an
// interpreter that checks its modules (check_multi_interp_extensions)
// refuses one that does not support subinterpreters, or their own GIL.
// orochi: the name is def's (there is no module spec).
func PyModule_FromDef(ts *ThreadState, def *PyModuleDef) Value {
	has_multiple_interpreters_slot := false
	var multiple_interpreters uintptr = 0
	has_gil_slot := false
	var gil_slot uintptr = Py_MOD_GIL_USED
	interp := ts.interp
	name := def.MName

	for _, cur_slot := range def.MSlots {
		switch cur_slot.Slot {
		case Py_mod_multiple_interpreters:
			if has_multiple_interpreters_slot {
				PyErr_Format(ts, PyExc_SystemError,
					"module %s has more than one 'multiple interpreters' slots",
					name)
				return NULL
			}
			multiple_interpreters = cur_slot.Value
			has_multiple_interpreters_slot = true
		case Py_mod_gil:
			if has_gil_slot {
				PyErr_Format(ts, PyExc_SystemError,
					"module %s has more than one 'gil' slot",
					name)
				return NULL
			}
			gil_slot = cur_slot.Value
			has_gil_slot = true
		default:
			PyErr_Format(ts, PyExc_SystemError,
				"module %s uses unknown slot ID %i",
				name, cur_slot.Slot)
			return NULL
		}
	}

	/* By default, multi-phase init modules are expected
	   to work under multiple interpreters. */
	if !has_multiple_interpreters_slot {
		multiple_interpreters = Py_MOD_MULTIPLE_INTERPRETERS_SUPPORTED
	}
	if multiple_interpreters == Py_MOD_MULTIPLE_INTERPRETERS_NOT_SUPPORTED {
		if !_Py_IsMainInterpreter(interp) &&
			_PyImport_CheckSubinterpIncompatibleExtensionAllowed(ts, name) < 0 {
			return NULL
		}
	} else if multiple_interpreters != Py_MOD_PER_INTERPRETER_GIL_SUPPORTED &&
		interp.ceval.ownGil != 0 &&
		!_Py_IsMainInterpreter(interp) &&
		_PyImport_CheckSubinterpIncompatibleExtensionAllowed(ts, name) < 0 {
		return NULL
	}
	_ = gil_slot // (void)gil_slot: the GIL of the free-threaded build

	return module_from_def(ts, def)
}

// _PyModule_CreateInitialized returns the module that def describes, a
// single-phase module, which has no slots, made in the interpreter of ts
// with its functions and its doc: the core modules sys and builtins, and
// sys.monitoring and sys._jit. orochi: MExec stands for the code of the C
// caller that fills the module, and runs too.
func _PyModule_CreateInitialized(ts *ThreadState, def *PyModuleDef) Value {
	if def.MSlots != nil {
		PyErr_Format(ts, PyExc_SystemError,
			"module %s: PyModule_Create is incompatible with m_slots", def.MName)
		return NULL
	}
	return module_from_def(ts, def)
}

// module_from_def makes the module of def, adds its functions and its doc
// and runs its exec function.
func module_from_def(ts *ThreadState, def *PyModuleDef) Value {
	m := PyModule_New(ts, def.MName)
	if m.IsNULL() {
		return NULL
	}
	asModule(m).mdDef = def
	nameobj := PyUnicode_FromString(def.MName)
	if def.MMethods != nil {
		if _add_methods_to_object(ts, m, nameobj, def.MMethods) != 0 {
			return NULL
		}
	}
	if def.MDoc != "" {
		if PyModule_SetDocString(ts, m, def.MDoc) != 0 {
			return NULL
		}
	}
	if !def.MExecLate && PyModule_ExecDef(ts, m, def) < 0 {
		return NULL
	}
	return m
}

// PyModule_ExecDef runs the exec function of def for the module m.
func PyModule_ExecDef(ts *ThreadState, m Value, def *PyModuleDef) int {
	if def.MExec == nil {
		return 0
	}
	nameobj := PyUnicode_FromString(def.MName)
	if def.MExec(ts, m) != 0 {
		if PyErr_Occurred(ts) == nil {
			PyErr_Format(ts, PyExc_SystemError, "execution of module %U failed without setting an exception", nameobj)
		}
		return -1
	}
	if PyErr_Occurred(ts) != nil {
		_PyErr_FormatFromCause(ts, PyExc_SystemError, "execution of module %U raised unreported exception", nameobj)
		return -1
	}
	return 0
}

// PyModule_AddFunctions adds the functions to the module m.
func PyModule_AddFunctions(ts *ThreadState, m Value, functions []PyMethodDef) int {
	name := PyModule_GetNameObject(ts, m)
	if name.IsNULL() {
		return -1
	}
	return _add_methods_to_object(ts, m, name, functions)
}

// PyModule_SetDocString sets the __doc__ of the module m.
func PyModule_SetDocString(ts *ThreadState, m Value, doc string) int {
	v := PyUnicode_FromString(doc)
	if PyObject_SetAttr(ts, m, _Py_ID.__doc__.value(), v) != 0 {
		return -1
	}
	return 0
}

// PyModule_GetDict returns the dict of the module m.
func PyModule_GetDict(ts *ThreadState, m Value) Value {
	if !PyModule_Check(m) {
		PyErr_BadInternalCall(ts)
		return NULL
	}
	return _PyModule_GetDict(m).value()
}

// PyModule_GetNameObject returns the __name__ of the module mod.
func PyModule_GetNameObject(ts *ThreadState, mod Value) Value {
	if !PyModule_Check(mod) {
		PyErr_BadArgument(ts)
		return NULL
	}
	dict := asModule(mod).mdDict
	var name Value
	if dict != nil {
		if PyDict_GetItemRef(ts, dict.value(), _Py_ID.__name__.value(), &name) > 0 {
			if PyUnicode_Check(name) {
				return name
			}
		}
	}
	if PyErr_Occurred(ts) == nil {
		PyErr_SetString(ts, PyExc_SystemError, "nameless module")
	}
	return NULL
}

// _PyModule_GetFilenameObject returns the __file__ of the module mod, or
// None when it has none (or a bogus one).
func _PyModule_GetFilenameObject(ts *ThreadState, mod Value) Value {
	// We return None to indicate "not found" or "bogus".
	if !PyModule_Check(mod) {
		PyErr_BadArgument(ts)
		return NULL
	}
	dict := asModule(mod).mdDict
	if dict == nil {
		// The module has been tampered with.
		return Py_None
	}
	var fileobj Value
	res := PyDict_GetItemRef(ts, dict.value(), _Py_ID.__file__.value(), &fileobj)
	if res < 0 {
		return NULL
	}
	if res == 0 {
		// __file__ isn't set. There are several reasons why this might be
		// so, most of them valid reasons. If it's the __main__ module then
		// we're running the REPL or with -c. Otherwise it's a namespace
		// package or other module with a loader that isn't disk-based. It
		// could also be that a user created a module manually but without
		// manually setting __file__.
		return Py_None
	}
	if !PyUnicode_Check(fileobj) {
		return Py_None
	}
	return fileobj
}

// _PyModule_GetFilenameUTF8 returns the __file__ of the module mod in
// UTF-8 and its length: "" and 0 for a missing, empty or invalid
// filename, or -1 with an exception set (ValueError when it is longer
// than maxlen bytes). orochi: C copies it into buffer, of maxlen bytes.
func _PyModule_GetFilenameUTF8(ts *ThreadState, mod Value, maxlen int) (string, int) {
	// We "return" an empty string for an invalid module
	// and for a missing, empty, or invalid filename.
	size := -1
	filenameobj := _PyModule_GetFilenameObject(ts, mod)
	if filenameobj.IsNULL() {
		return "", -1
	}
	var filename string
	if Is(filenameobj, Py_None) {
		// It is missing or invalid.
		size = 0
	} else {
		var ok bool
		filename, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(filenameobj))
		if !ok {
			return "", -1
		}
		size = len(filename)
		if size > maxlen {
			size = -1
			filename = ""
			PyErr_SetString(ts, PyExc_ValueError, "__file__ too long")
		}
	}
	return filename, size
}

// PyModule_GetFilenameObject returns the __file__ of the module mod.
func PyModule_GetFilenameObject(ts *ThreadState, mod Value) Value {
	fileobj := _PyModule_GetFilenameObject(ts, mod)
	if fileobj.IsNULL() {
		return NULL
	}
	if Is(fileobj, Py_None) {
		PyErr_SetString(ts, PyExc_SystemError, "module filename missing")
		return NULL
	}
	return fileobj
}

// PyModule_GetDef returns the PyModuleDef of the module m, or nil.
func PyModule_GetDef(ts *ThreadState, m Value) *PyModuleDef {
	if !PyModule_Check(m) {
		PyErr_BadArgument(ts)
		return nil
	}
	return asModule(m).mdDef
}

// PyModule_GetState returns the state of the module m.
func PyModule_GetState(ts *ThreadState, m Value) any {
	if !PyModule_Check(m) {
		PyErr_BadArgument(ts)
		return nil
	}
	return asModule(m).mdState
}

// PyModule_SetState sets the state of the module m. orochi: CPython
// allocates m_size bytes of state; a Go module keeps any Go value.
func PyModule_SetState(m Value, state any) { asModule(m).mdState = state }

// _PyModule_Clear clears the dict of the module m (see
// _PyModule_ClearDict), as the finalization does (pylifecycle.go).
func _PyModule_Clear(ts *ThreadState, m Value) {
	d := asModule(m).mdDict
	if d != nil {
		_PyModule_ClearDict(ts, d.value())
	}
}

// _PyModule_ClearDict sets the values of the module dict d to None, but
// for __builtins__.
func _PyModule_ClearDict(ts *ThreadState, d Value) {
	/* To make the execution order of destructors for global
	   objects a bit more predictable, we first zap all objects
	   whose name starts with a single underscore, before we clear
	   the entire dictionary.  We zap them by replacing them with
	   None, rather than deleting them from the dictionary, to
	   avoid rehashing the dictionary (to some extent). */

	var pos int
	var key, value Value

	verbose := _Py_GetConfig(ts).Verbose

	// orochi: C reads the terminating NUL past the end of a key (the
	// second character of "_", the first of "").
	readChar := func(s *StrObject, i int) rune {
		if i >= PyUnicode_GET_LENGTH(s) {
			return 0
		}
		return PyUnicode_READ_CHAR(s, i)
	}

	/* First, clear only names starting with a single underscore */
	pos = 0
	for PyDict_Next(d, &pos, &key, &value) {
		if !Is(value, Py_None) && PyUnicode_Check(key) {
			if readChar(asStr(key), 0) == '_' &&
				readChar(asStr(key), 1) != '_' {
				if verbose > 1 {
					// orochi: PyUnicode_AsUTF8AndCheck is the
					// PyUnicode_AsUTF8 that fails for a lone surrogate.
					s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(key))
					if ok {
						PySys_WriteStderr(ts, "#   clear[1] %s\n", s)
					} else {
						PyErr_Clear(ts)
					}
				}
				if PyDict_SetItem(ts, d, key, Py_None) != 0 {
					PyErr_FormatUnraisable(ts, "Exception ignored while clearing module dict")
				}
			}
		}
	}

	/* Next, clear all names except for __builtins__ */
	pos = 0
	for PyDict_Next(d, &pos, &key, &value) {
		if !Is(value, Py_None) && PyUnicode_Check(key) {
			if readChar(asStr(key), 0) != '_' ||
				!_PyUnicode_EqualToASCIIString(asStr(key), "__builtins__") {
				if verbose > 1 {
					s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(key))
					if ok {
						PySys_WriteStderr(ts, "#   clear[2] %s\n", s)
					} else {
						PyErr_Clear(ts)
					}
				}
				if PyDict_SetItem(ts, d, key, Py_None) != 0 {
					PyErr_FormatUnraisable(ts, "Exception ignored while clearing module dict")
				}
			}
		}
	}

	/* Note: we leave __builtins__ in place, so that destructors
	   of non-global objects defined in this module can still use
	   builtins, in particularly 'None'. */

}

var moduleInitParser = _PyArg_Parser{keywords: []string{"name", "doc"}, fname: "module"}

// module___init__ is module.__init__(name, doc=None): the name must be a
// string; the optional doc argument can have any type.
func module___init__(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	var name, doc Value
	if !_PyArg_UnpackKeywordsTo(ts, &moduleInitParser, args.ObItem, len(args.ObItem), kwargs, nil, 1, 2, 0, &name, &doc) {
		return -1
	}
	if !PyUnicode_Check(name) {
		_PyArg_BadArgument(ts, "module", "argument 'name'", "str", name)
		return -1
	}
	if doc.IsNULL() {
		doc = Py_None
	}
	m := asModule(self)
	return module_init_dict(ts, m, m.mdDict, name, doc)
}

// module_repr is repr(module): importlib._bootstrap._module_repr.
func module_repr(ts *ThreadState, self Value) Value {
	return _PyImport_ImportlibModuleRepr(ts, self)
}

// _PyImport_ImportlibModuleRepr returns importlib's repr of the module m.
// orochi: until importlib is set up, a Go translation of _module_repr and
// _module_repr_from_spec of Lib/importlib/_bootstrap.py gives it.
func _PyImport_ImportlibModuleRepr(ts *ThreadState, m Value) Value {
	if importlib := ts.interp.importlib; !importlib.IsNULL() {
		return PyObject_CallMethodOneArg(ts, importlib, _Py_ID._module_repr.value(), m)
	}
	getattr := func(obj Value, name string, out *Value) int {
		return PyObject_GetOptionalAttr(ts, obj, internedValue(ts, name), out)
	}
	repr := func(v Value) (string, bool) {
		r := PyObject_Repr(ts, v)
		if r.IsNULL() {
			return "", false
		}
		return asStr(r).goString(), true
	}
	var loader, spec Value
	if getattr(m, "__loader__", &loader) < 0 {
		return NULL
	}
	if loader.IsNULL() {
		loader = Py_None
	}
	if getattr(m, "__spec__", &spec) < 0 {
		return NULL
	}
	if !spec.IsNULL() {
		truth := PyObject_IsTrue(ts, spec)
		if truth < 0 {
			return NULL
		}
		if truth > 0 {
			return module_repr_from_spec(ts, spec)
		}
	}
	// Fall through to a catch-all which always succeeds.
	var name, filename Value
	if getattr(m, "__name__", &name) < 0 {
		return NULL
	}
	nameRepr := "'?'"
	if !name.IsNULL() {
		r, ok := repr(name)
		if !ok {
			return NULL
		}
		nameRepr = r
	}
	if getattr(m, "__file__", &filename) < 0 {
		return NULL
	}
	if filename.IsNULL() {
		if Is(loader, Py_None) {
			return PyUnicode_FromString("<module " + nameRepr + ">")
		}
		loaderRepr, ok := repr(loader)
		if !ok {
			return NULL
		}
		return PyUnicode_FromString("<module " + nameRepr + " (" + loaderRepr + ")>")
	}
	fileRepr, ok := repr(filename)
	if !ok {
		return NULL
	}
	return PyUnicode_FromString("<module " + nameRepr + " from " + fileRepr + ">")
}

// module_repr_from_spec is _module_repr_from_spec of importlib: the repr
// of a module from its spec. orochi: without the case of a namespace
// loader, which only importlib makes.
func module_repr_from_spec(ts *ThreadState, spec Value) Value {
	attr := func(name string) Value { return PyObject_GetAttr(ts, spec, internedValue(ts, name)) }
	repr := func(v Value) (string, bool) {
		r := PyObject_Repr(ts, v)
		if r.IsNULL() {
			return "", false
		}
		return asStr(r).goString(), true
	}
	specName := attr("name")
	if specName.IsNULL() {
		return NULL
	}
	name := specName
	if Is(name, Py_None) {
		name = PyUnicode_FromString("?")
	}
	nameRepr, ok := repr(name)
	if !ok {
		return NULL
	}
	origin := attr("origin")
	if origin.IsNULL() {
		return NULL
	}
	if Is(origin, Py_None) {
		loader := attr("loader")
		if loader.IsNULL() {
			return NULL
		}
		if Is(loader, Py_None) {
			return PyUnicode_FromString("<module " + nameRepr + ">")
		}
		loaderRepr, ok := repr(loader)
		if !ok {
			return NULL
		}
		return PyUnicode_FromString("<module " + nameRepr + " (" + loaderRepr + ")>")
	}
	hasLocation := attr("has_location")
	if hasLocation.IsNULL() {
		return NULL
	}
	truth := PyObject_IsTrue(ts, hasLocation)
	if truth < 0 {
		return NULL
	}
	if truth > 0 {
		originRepr, ok := repr(origin)
		if !ok {
			return NULL
		}
		return PyUnicode_FromString("<module " + nameRepr + " from " + originRepr + ">")
	}
	specNameRepr, ok := repr(specName)
	if !ok {
		return NULL
	}
	originStr := PyObject_Str(ts, origin)
	if originStr.IsNULL() {
		return NULL
	}
	return PyUnicode_FromString("<module " + specNameRepr + " (" + asStr(originStr).goString() + ")>")
}

// _PyModuleSpec_IsInitializing reports whether the "_initializing"
// attribute of the module spec is set to true.
func _PyModuleSpec_IsInitializing(ts *ThreadState, spec Value) int {
	if spec.IsNULL() {
		return 0
	}
	var value Value
	rc := PyObject_GetOptionalAttr(ts, spec, _Py_ID._initializing.value(), &value)
	if rc > 0 {
		rc = PyObject_IsTrue(ts, value)
	}
	return rc
}

// _PyModuleSpec_IsUninitializedSubmodule reports whether the submodule name
// is in the "_uninitialized_submodules" attribute of the module spec.
func _PyModuleSpec_IsUninitializedSubmodule(ts *ThreadState, spec, name Value) int {
	if spec.IsNULL() {
		return 0
	}
	var value Value
	rc := PyObject_GetOptionalAttr(ts, spec, _Py_ID._uninitialized_submodules.value(), &value)
	if rc > 0 {
		rc = PySequence_Contains(ts, value, name)
	}
	return rc
}

// _PyModuleSpec_GetFileOrigin stores the origin of spec in *pOrigin and
// returns 1 when it is a location (a str), else 0, or -1 on error.
func _PyModuleSpec_GetFileOrigin(ts *ThreadState, spec Value, pOrigin *Value) int {
	var hasLocation Value
	rc := PyObject_GetOptionalAttr(ts, spec, _Py_ID.has_location.value(), &hasLocation)
	if rc <= 0 {
		return rc
	}
	// If origin is not a location, or doesn't exist, or is not a str, we
	// could consider falling back to module.__file__. But the cases in
	// which module.__file__ is not __spec__.origin are cases in which we
	// probably shouldn't be guessing.
	rc = PyObject_IsTrue(ts, hasLocation)
	if rc <= 0 {
		return rc
	}
	// has_location is true, so origin is a location
	var origin Value
	rc = PyObject_GetOptionalAttr(ts, spec, _Py_ID.origin.value(), &origin)
	if rc <= 0 {
		return rc
	}
	if !PyUnicode_Check(origin) {
		return 0
	}
	*pOrigin = origin
	return 1
}

// _PyModule_IsPossiblyShadowing returns 1 if the module at origin could be
// shadowing a module of the same name later in the module search path, 0
// otherwise (or if we aren't sure), and -1 on error. The condition is
// basically:
//
//	root = os.path.dirname(origin.removesuffix(os.sep + "__init__.py"))
//	return not sys.flags.safe_path and root == (sys.path[0] or os.getcwd())
func _PyModule_IsPossiblyShadowing(ts *ThreadState, origin Value) int {
	if origin.IsNULL() {
		return 0
	}
	// not sys.flags.safe_path
	config := &ts.interp.config
	if config.safePath {
		return 0
	}
	// root = os.path.dirname(origin.removesuffix(os.sep + "__init__.py"))
	root := PyUnicode_AsUTF8(asStr(origin)) // PyUnicode_AsWideCharString(origin, NULL)
	if strings.IndexByte(root, 0) >= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return -1
	}
	sep := strings.LastIndexByte(root, filepath.Separator)
	if sep < 0 {
		return 0
	}
	// If it's a package then we need to look one directory further up
	if root[sep+1:] == "__init__.py" {
		root = root[:sep]
		sep = strings.LastIndexByte(root, filepath.Separator)
		if sep < 0 {
			return 0
		}
	}
	root = root[:sep]
	// sys.path[0] or os.getcwd()
	if !config.haveSysPath0 {
		return 0
	}
	sysPath0 := config.sysPath0
	if sysPath0 == "" {
		// if sys.path[0] == "", treat it as if it were the current
		// directory
		wd, ok := _Py_wgetcwd()
		if !ok {
			// If we failed to getcwd, don't raise an exception and
			// instead let the caller proceed assuming no shadowing
			return 0
		}
		sysPath0 = wd
	}
	return b2i(sysPath0 == root)
}

// _Py_module_getattro_impl looks name up on the module m, then calls the
// module's __getattr__; with suppress it suppresses AttributeError.
// module_get_resolved_dict_item is PyDict_GetItemRef that resolves a lazy
// import the item is: a placeholder the caller's thread is resolving reads
// as a missing key; any other is reified in the dict.
func module_get_resolved_dict_item(ts *ThreadState, dict, name Value, result *Value) int {
	rc := PyDict_GetItemRef(ts, dict, name, result)
	if rc <= 0 || !PyLazyImport_CheckExact(*result) {
		return rc
	}
	if _PyLazyImport_IsResolving(ts, *result) != 0 {
		*result = NULL
		return 0
	}
	value := _PyLazyImport_Reify(ts, *result, name, dict)
	*result = value
	if value.IsNULL() {
		return -1
	}
	return 1
}

func _Py_module_getattro_impl(ts *ThreadState, m *PyModuleObject, name *StrObject, suppress bool) Value {
	attr := _PyObject_GenericGetAttrWithDict(ts, valueOf(m), name, nil, suppress)
	if attr.IsNULL() {
		if suppress {
			if PyErr_Occurred(ts) != nil {
				// pass up non-AttributeError exception
				return NULL
			}
		} else {
			if !PyErr_ExceptionMatches(ts, PyExc_AttributeError) {
				// pass up non-AttributeError exception
				return NULL
			}
			PyErr_Clear(ts)
		}
		recheckDict := 0
		suppressInt := 0
		if suppress {
			suppressInt = 1
		}
		attr = _PyImport_TryLoadLazySubmodule(ts, valueOf(m), name.value(), suppressInt, &recheckDict)
		if !attr.IsNULL() || PyErr_Occurred(ts) != nil {
			return attr
		}
		// A concurrent load may have bound the child and removed its pending
		// registration after our initial dictionary lookup.
		if recheckDict != 0 {
			if Py_TYPE(valueOf(m)) != &PyModule_Type {
				if descr := _PyType_Lookup(ts, Py_TYPE(valueOf(m)), name); !descr.IsNULL() {
					// Preserve the fallback after a descriptor raised.
					recheckDict = b2i(Py_TYPE(descr).TpDescrGet == nil)
				}
			}
			if recheckDict != 0 &&
				PyDict_GetItemRef(ts, m.mdDict.value(), name.value(), &attr) < 0 {
				return NULL
			}
		}
	}
	if !attr.IsNULL() {
		if PyLazyImport_CheckExact(attr) {
			if suppress && _PyLazyImport_IsResolving(ts, attr) != 0 {
				// Only direct reentry means this attribute is unavailable.
				return NULL
			}
			return _PyLazyImport_Reify(ts, attr, name.value(), m.mdDict.value())
		}
		return attr
	}
	var getattr Value
	if module_get_resolved_dict_item(ts, m.mdDict.value(), _Py_ID.__getattr__.value(), &getattr) < 0 {
		return NULL
	}
	if !getattr.IsNULL() {
		result := PyObject_CallOneArg(ts, getattr, name.value())
		if result.IsNULL() && suppress && PyErr_ExceptionMatches(ts, PyExc_AttributeError) {
			// suppress AttributeError
			PyErr_Clear(ts)
		}
		return result
	}
	// The attribute was not found. We make a best effort attempt at a
	// useful error message, but only if we're not suppressing
	// AttributeError.
	if suppress {
		return NULL
	}
	var modName Value
	if PyDict_GetItemRef(ts, m.mdDict.value(), _Py_ID.__name__.value(), &modName) < 0 {
		return NULL
	}
	if modName.IsNULL() || !PyUnicode_Check(modName) {
		PyErr_Format(ts, PyExc_AttributeError, "module has no attribute '%U'", name)
		return NULL
	}
	var spec Value
	if PyDict_GetItemRef(ts, m.mdDict.value(), _Py_ID.__spec__.value(), &spec) < 0 {
		return NULL
	}
	if spec.IsNULL() {
		PyErr_Format(ts, PyExc_AttributeError, "module '%U' has no attribute '%U'", modName, name)
		return NULL
	}
	var origin Value
	if _PyModuleSpec_GetFileOrigin(ts, spec, &origin) < 0 {
		return NULL
	}
	isPossiblyShadowing := _PyModule_IsPossiblyShadowing(ts, origin)
	if isPossiblyShadowing < 0 {
		return NULL
	}
	isPossiblyShadowingStdlib := 0
	if isPossiblyShadowing != 0 {
		var stdlibModules Value
		if _PySys_GetOptionalAttrString(ts, "stdlib_module_names", &stdlibModules) < 0 {
			return NULL
		}
		if !stdlibModules.IsNULL() && PyAnySet_Check(stdlibModules) {
			isPossiblyShadowingStdlib = PySet_Contains(ts, stdlibModules, modName)
			if isPossiblyShadowingStdlib < 0 {
				return NULL
			}
		}
	}
	if isPossiblyShadowingStdlib != 0 {
		PyErr_Format(ts, PyExc_AttributeError,
			"module '%U' has no attribute '%U' "+
				"(consider renaming '%U' since it has the same "+
				"name as the standard library module named '%U' "+
				"and prevents importing that standard library module)",
			modName, name, origin, modName)
	} else {
		rc := _PyModuleSpec_IsInitializing(ts, spec)
		if rc < 0 {
			return NULL
		} else if rc > 0 {
			if isPossiblyShadowing != 0 {
				// For non-stdlib modules, only mention the possibility of
				// shadowing if the module is being initialized.
				PyErr_Format(ts, PyExc_AttributeError,
					"module '%U' has no attribute '%U' "+
						"(consider renaming '%U' if it has the same name "+
						"as a library you intended to import)",
					modName, name, origin)
			} else if !origin.IsNULL() {
				PyErr_Format(ts, PyExc_AttributeError,
					"partially initialized "+
						"module '%U' from '%U' has no attribute '%U' "+
						"(most likely due to a circular import)",
					modName, origin, name)
			} else {
				PyErr_Format(ts, PyExc_AttributeError,
					"partially initialized "+
						"module '%U' has no attribute '%U' "+
						"(most likely due to a circular import)",
					modName, name)
			}
		} else {
			rc = _PyModuleSpec_IsUninitializedSubmodule(ts, spec, name.value())
			if rc > 0 {
				PyErr_Format(ts, PyExc_AttributeError,
					"cannot access submodule '%U' of module '%U' "+
						"(most likely due to a circular import)",
					name, modName)
			} else if rc == 0 {
				PyErr_Format(ts, PyExc_AttributeError, "module '%U' has no attribute '%U'", modName, name)
			}
		}
	}
	return NULL
}

// _Py_module_getattro is the tp_getattro of modules.
func _Py_module_getattro(ts *ThreadState, self Value, name *StrObject) Value {
	return _Py_module_getattro_impl(ts, asModule(self), name, false)
}

// module_dir is module.__dir__(): the module's __dir__ function, or the
// keys of its dict.
func module_dir(ts *ThreadState, self Value) Value {
	var result Value
	var dict Value
	if PyModule_CheckExact(self) {
		dict = asModule(self).mdDict.value()
	} else {
		dict = PyObject_GetAttr(ts, self, _Py_ID.__dict__.value())
	}
	if !dict.IsNULL() {
		if PyDict_Check(dict) {
			var dirfunc Value
			rc := module_get_resolved_dict_item(ts, dict, _Py_ID.__dir__.value(), &dirfunc)
			if rc > 0 {
				result = _PyObject_CallNoArgs(ts, dirfunc)
			} else if rc == 0 {
				result = PyDict_Keys(ts, dict)
			}
		} else {
			PyErr_Format(ts, PyExc_TypeError, "<module>.__dict__ is not a dictionary")
		}
	}
	return result
}

// module_get_dict returns the __dict__ of m, which must be a dict.
func module_get_dict(ts *ThreadState, m Value) Value {
	dict := PyObject_GetAttr(ts, m, _Py_ID.__dict__.value())
	if dict.IsNULL() {
		return NULL
	}
	if !PyDict_Check(dict) {
		PyErr_Format(ts, PyExc_TypeError, "<module>.__dict__ is not a dictionary")
		return NULL
	}
	return dict
}

// module_get_annotate is module.__annotate__.
func module_get_annotate(ts *ThreadState, self Value, closure any) Value {
	dict := module_get_dict(ts, self)
	if dict.IsNULL() {
		return NULL
	}
	var annotate Value
	if PyDict_GetItemRef(ts, dict, _Py_ID.__annotate__.value(), &annotate) == 0 {
		annotate = Py_None
		if PyDict_SetItem(ts, dict, _Py_ID.__annotate__.value(), annotate) == -1 {
			annotate = NULL
		}
	}
	return annotate
}

// module_set_annotate sets module.__annotate__.
func module_set_annotate(ts *ThreadState, self, value Value, closure any) int {
	if value.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError, "cannot delete __annotate__ attribute")
		return -1
	}
	dict := module_get_dict(ts, self)
	if dict.IsNULL() {
		return -1
	}
	if !Is(value, Py_None) && !PyCallable_Check(value) {
		PyErr_SetString(ts, PyExc_TypeError, "__annotate__ must be callable or None")
		return -1
	}
	if PyDict_SetItem(ts, dict, _Py_ID.__annotate__.value(), value) == -1 {
		return -1
	}
	if !Is(value, Py_None) {
		if PyDict_Pop(ts, dict, _Py_ID.__annotations__.value(), nil) == -1 {
			return -1
		}
	}
	return 0
}

// module_get_annotations is module.__annotations__.
func module_get_annotations(ts *ThreadState, self Value, closure any) Value {
	m := asModule(self)
	dict := module_get_dict(ts, self)
	if dict.IsNULL() {
		return NULL
	}
	var annotations Value
	if PyDict_GetItemRef(ts, dict, _Py_ID.__annotations__.value(), &annotations) == 0 {
		var spec Value
		if PyDict_GetItemRef(ts, m.mdDict.value(), _Py_ID.__spec__.value(), &spec) < 0 {
			return NULL
		}
		isInitializing := false
		if !spec.IsNULL() {
			rc := _PyModuleSpec_IsInitializing(ts, spec)
			if rc < 0 {
				return NULL
			}
			if rc != 0 {
				isInitializing = true
			}
		}
		var annotate Value
		annotateResult := PyDict_GetItemRef(ts, dict, _Py_ID.__annotate__.value(), &annotate)
		if annotateResult < 0 {
			return NULL
		}
		if annotateResult == 1 && PyCallable_Check(annotate) {
			annotations = PyObject_CallOneArg(ts, annotate, MakeInt(1))
			if annotations.IsNULL() {
				return NULL
			}
			if !PyDict_Check(annotations) {
				return PyErr_Format(ts, PyExc_TypeError,
					"__annotate__() must return a dict, not %T",
					annotations)
			}
		} else {
			annotations = PyDict_New()
		}
		// Do not cache annotations if the module is still initializing
		if !annotations.IsNULL() && !isInitializing {
			if PyDict_SetItem(ts, dict, _Py_ID.__annotations__.value(), annotations) != 0 {
				annotations = NULL
			}
		}
	}
	return annotations
}

// module_set_annotations sets or deletes module.__annotations__.
func module_set_annotations(ts *ThreadState, self, value Value, closure any) int {
	dict := module_get_dict(ts, self)
	if dict.IsNULL() {
		return -1
	}
	var ret int
	if !value.IsNULL() {
		// set
		ret = PyDict_SetItem(ts, dict, _Py_ID.__annotations__.value(), value)
	} else {
		// delete
		ret = PyDict_Pop(ts, dict, _Py_ID.__annotations__.value(), nil)
		if ret == 0 {
			PyErr_SetObject(ts, PyExc_AttributeError, _Py_ID.__annotations__.value())
			ret = -1
		} else if ret > 0 {
			ret = 0
		}
	}
	if ret == 0 && PyDict_Pop(ts, dict, _Py_ID.__annotate__.value(), nil) < 0 {
		ret = -1
	}
	return ret
}

// PyModule_AddObjectRef adds value to the module mod as name.
func PyModule_AddObjectRef(ts *ThreadState, mod Value, name string, value Value) int {
	if !PyModule_Check(mod) {
		PyErr_SetString(ts, PyExc_TypeError, "PyModule_AddObjectRef() first argument must be a module")
		return -1
	}
	if value.IsNULL() {
		if PyErr_Occurred(ts) == nil {
			PyErr_SetString(ts, PyExc_SystemError, "PyModule_AddObjectRef() must be called with an exception raised if value is NULL")
		}
		return -1
	}
	return PyDict_SetItemString(ts, _PyModule_GetDict(mod).value(), name, value)
}

// PyModule_Add is PyModule_AddObjectRef.
func PyModule_Add(ts *ThreadState, mod Value, name string, value Value) int {
	return PyModule_AddObjectRef(ts, mod, name, value)
}

// PyModule_AddIntConstant adds the int value to the module m as name.
func PyModule_AddIntConstant(ts *ThreadState, m Value, name string, value int64) int {
	return PyModule_Add(ts, m, name, MakeInt(value))
}

// PyModule_AddStringConstant adds the str value to the module m as name.
func PyModule_AddStringConstant(ts *ThreadState, m Value, name, value string) int {
	return PyModule_Add(ts, m, name, PyUnicode_FromString(value))
}

// PyModule_AddType adds the type t to the module as its short name.
func PyModule_AddType(ts *ThreadState, module Value, t *TypeObject) int {
	if !_PyType_IsReady(t) && PyType_Ready(ts, t) < 0 {
		return -1
	}
	name := t.TpName
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		name = name[i+1:]
	}
	return PyModule_AddObjectRef(ts, module, name, typeValue(t))
}

func init() {
	PyModule_Type = TypeObject{
		TpName:      "module",
		TpBasicsize: 104, // sizeof(PyModuleObject)
		TpRepr:      module_repr,
		TpGetattro:  _Py_module_getattro,
		TpSetattro:  PyObject_GenericSetAttr,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_BASETYPE,
		TpDoc: "module(name, doc=None)\n--\n\n" +
			"Create a module object.\n\n" +
			"The name must be a string; the optional doc argument can have any type.",
		TpWeaklistoffset: 32,
		TpMethods: []PyMethodDef{
			{MlName: "__dir__", MlMeth: methNoargs(module_dir), MlFlags: METH_NOARGS,
				MlDoc: "__dir__() -> list\nspecialized dir() implementation"},
		},
		TpMembers: []PyMemberDef{
			readonlyValueMember("__dict__", func(m *PyModuleObject) Value { return m.mdDict.value() }),
		},
		TpGetset: []PyGetSetDef{
			{Name: "__annotations__", Get: module_get_annotations, Set: module_set_annotations},
			{Name: "__annotate__", Get: module_get_annotate, Set: module_set_annotate},
		},
		TpDictoffset: 16,
		TpInit:       module___init__,
		TpNew:        new_module,
		layout:       layoutOfWeak(unsafe.Offsetof(PyModuleObject{}.mdDict), func(o *PyModuleObject) **weakrefList { return &o.mdWeaklist }),
	}
	registerStaticType(&PyModule_Type)
}
