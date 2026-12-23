// Translates the _imp module of Python/import.c of CPython 3.15.3 (the
// part headed "the module"), with its argument parsing of
// Python/clinic/import.c.h: the low-level import machinery that importlib
// uses.
//
// orochi: how this differs from CPython:
//   - orochi is CPython built without HAVE_DYNAMIC_LOADING (there are no
//     C extensions): create_dynamic and exec_dynamic are absent, and
//     extension_suffixes() returns an empty list, so that
//     importlib._bootstrap_external has no ExtensionFileLoader.
//   - The frozen modules are compiled from their sources (see
//     unmarshal_frozen_code in import.go); find_frozen(name, withdata=True)
//     still gives None for the data, as it did before their code was embedded,
//     where CPython gives a memoryview of the module's marshaled code.
//     Data given to get_frozen_object is marshaled code, which marshal
//     reads as in CPython.
//   - lock_held() reports whether a thread holds the import lock, which
//     the lock's owner says (CPython reads the lock's mutex): see lock.go.
//   - exec_builtin() runs nothing: the init function of a built-in module
//     ran its exec function when it made the module (see
//     exec_builtin_or_dynamic in import.go).

package vm

import "encoding/binary"

/**************/
/* the module */
/**************/

// _imp_lock_held__doc__ is the doc of lock_held.
const _imp_lock_held__doc__ = "lock_held($module, /)\n" +
	"--\n" +
	"\n" +
	"Return True if the import lock is currently held, else False.\n" +
	"\n" +
	"On platforms without threads, return False."

// _imp_lock_held is the parsing of lock_held's arguments that Argument
// Clinic generates.
func _imp_lock_held(ts *ThreadState, module Value) Value {
	return _imp_lock_held_impl(ts, module)
}

/*[clinic input]
_imp.lock_held

Return True if the import lock is currently held, else False.

On platforms without threads, return False.
[clinic start generated code]*/

func _imp_lock_held_impl(ts *ThreadState, module Value) Value {
	interp := ts.interp
	return PyBool_FromLong(PyMutex_IsLocked(&interp.importLock.mutex))
}

// _imp_acquire_lock__doc__ is the doc of acquire_lock.
const _imp_acquire_lock__doc__ = "acquire_lock($module, /)\n" +
	"--\n" +
	"\n" +
	"Acquires the interpreter's import lock for the current thread.\n" +
	"\n" +
	"This lock should be used by import hooks to ensure thread-safety when\n" +
	"importing modules.  On platforms without threads, this function does\n" +
	"nothing."

// _imp_acquire_lock is the parsing of acquire_lock's arguments that
// Argument Clinic generates.
func _imp_acquire_lock(ts *ThreadState, module Value) Value {
	return _imp_acquire_lock_impl(ts, module)
}

/*[clinic input]
_imp.acquire_lock

Acquires the interpreter's import lock for the current thread.

This lock should be used by import hooks to ensure thread-safety when
importing modules.  On platforms without threads, this function does
nothing.
[clinic start generated code]*/

func _imp_acquire_lock_impl(ts *ThreadState, module Value) Value {
	interp := ts.interp
	// Leave enough stack for importlib to release the lock.
	// orochi: _Py_ReachedRecursionLimitWithMargin(tstate, 2); the count
	// stands in for the C stack depth, as in PyErr_GivenExceptionMatches. C's
	// margin is a part of the stack that holds many calls: with 2 levels, a
	// recursion of 2 levels a turn could get here with 1 left, which is not
	// enough for the str() of this exception in its handler.
	if ts.cRecursionRemaining <= 8 {
		PyErr_SetString(ts, PyExc_RecursionError,
			"maximum recursion depth exceeded while "+
				"acquiring the import lock")
		return NULL
	}
	if _PyImport_AcquireLock(ts, interp) < 0 {
		return NULL
	}
	return Py_None
}

// _imp_release_lock__doc__ is the doc of release_lock.
const _imp_release_lock__doc__ = "release_lock($module, /)\n" +
	"--\n" +
	"\n" +
	"Release the interpreter's import lock.\n" +
	"\n" +
	"On platforms without threads, this function does nothing."

// _imp_release_lock is the parsing of release_lock's arguments that
// Argument Clinic generates.
func _imp_release_lock(ts *ThreadState, module Value) Value {
	return _imp_release_lock_impl(ts, module)
}

/*[clinic input]
_imp.release_lock

Release the interpreter's import lock.

On platforms without threads, this function does nothing.
[clinic start generated code]*/

func _imp_release_lock_impl(ts *ThreadState, module Value) Value {
	interp := ts.interp
	if !_PyRecursiveMutex_IsLockedByCurrentThread(ts, &interp.importLock) {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"not holding the import lock")
		return NULL
	}
	_PyImport_ReleaseLock(ts, interp)
	return Py_None
}

// _imp__fix_co_filename__doc__ is the doc of _fix_co_filename.
const _imp__fix_co_filename__doc__ = "_fix_co_filename($module, code, path, /)\n" +
	"--\n" +
	"\n" +
	"Changes code.co_filename to specify the passed-in file path.\n" +
	"\n" +
	"  code\n" +
	"    Code object to change.\n" +
	"  path\n" +
	"    File path to use."

// _imp__fix_co_filename is the parsing of _fix_co_filename's arguments
// that Argument Clinic generates.
func _imp__fix_co_filename(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var code *PyCodeObject
	var path Value

	if !_PyArg_CheckPositional(ts, "_fix_co_filename", nargs, 2, 2) {
		goto exit
	}
	if !PyObject_TypeCheck(args[0], &PyCode_Type) {
		_PyArg_BadArgument(ts, "_fix_co_filename", "argument 1", PyCode_Type.TpName, args[0])
		goto exit
	}
	code = asCode(args[0])
	if !PyUnicode_Check(args[1]) {
		_PyArg_BadArgument(ts, "_fix_co_filename", "argument 2", "str", args[1])
		goto exit
	}
	path = args[1]
	return_value = _imp__fix_co_filename_impl(ts, module, code, path)

exit:
	return return_value
}

/*[clinic input]
_imp._fix_co_filename

    code: object(type="PyCodeObject *", subclass_of="&PyCode_Type")
        Code object to change.

    path: unicode
        File path to use.
    /

Changes code.co_filename to specify the passed-in file path.
[clinic start generated code]*/

func _imp__fix_co_filename_impl(ts *ThreadState, module Value, code *PyCodeObject, path Value) Value {
	update_compiled_module(ts, code, path)

	return Py_None
}

// _imp_create_builtin__doc__ is the doc of create_builtin.
const _imp_create_builtin__doc__ = "create_builtin($module, spec, /)\n" +
	"--\n" +
	"\n" +
	"Create an extension module."

/*[clinic input]
_imp.create_builtin

    spec: object
    /

Create an extension module.
[clinic start generated code]*/

func _imp_create_builtin(ts *ThreadState, module, spec Value) Value {
	name := PyObject_GetAttrString(ts, spec, "name")
	if name.IsNULL() {
		return NULL
	}

	if !PyUnicode_Check(name) {
		PyErr_Format(ts, PyExc_TypeError,
			"name must be string, not %.200s",
			Py_TYPE(name).TpName)
		return NULL
	}

	if PyUnicode_GET_LENGTH(asStr(name)) == 0 {
		PyErr_Format(ts, PyExc_ValueError, "name must not be empty")
		return NULL
	}

	mod := create_builtin(ts, name, spec)
	return mod
}

// _imp_extension_suffixes__doc__ is the doc of extension_suffixes.
const _imp_extension_suffixes__doc__ = "extension_suffixes($module, /)\n" +
	"--\n" +
	"\n" +
	"Returns the list of file suffixes used to identify extension modules."

// _imp_extension_suffixes is the parsing of extension_suffixes's
// arguments that Argument Clinic generates.
func _imp_extension_suffixes(ts *ThreadState, module Value) Value {
	return _imp_extension_suffixes_impl(ts, module)
}

/*[clinic input]
_imp.extension_suffixes

Returns the list of file suffixes used to identify extension modules.
[clinic start generated code]*/

func _imp_extension_suffixes_impl(ts *ThreadState, module Value) Value {
	list := PyList_New(0).value()
	// orochi: there is no dynamic loading (HAVE_DYNAMIC_LOADING), so
	// there are no suffixes (_PyImport_DynLoadFiletab); see the top of the
	// file.
	return list
}

// _imp_init_frozen__doc__ is the doc of init_frozen.
const _imp_init_frozen__doc__ = "init_frozen($module, name, /)\n" +
	"--\n" +
	"\n" +
	"Initializes a frozen module."

// _imp_init_frozen is the parsing of init_frozen's argument that Argument
// Clinic generates.
func _imp_init_frozen(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var name Value

	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "init_frozen", "argument", "str", arg)
		goto exit
	}
	name = arg
	return_value = _imp_init_frozen_impl(ts, module, name)

exit:
	return return_value
}

/*[clinic input]
_imp.init_frozen

    name: unicode
    /

Initializes a frozen module.
[clinic start generated code]*/

func _imp_init_frozen_impl(ts *ThreadState, module, name Value) Value {
	var ret int

	ret = PyImport_ImportFrozenModuleObject(ts, name)
	if ret < 0 {
		return NULL
	}
	if ret == 0 {
		return Py_None
	}
	return import_add_module(ts, name)
}

// _imp_find_frozen__doc__ is the doc of find_frozen.
const _imp_find_frozen__doc__ = "find_frozen($module, name, /, *, withdata=False)\n" +
	"--\n" +
	"\n" +
	"Return info about the corresponding frozen module (if there is one) or None.\n" +
	"\n" +
	"The returned info (a 2-tuple):\n" +
	"\n" +
	" * data         the raw marshalled bytes\n" +
	" * is_package   whether or not it is a package\n" +
	" * origname     the originally frozen module's name, or None if not\n" +
	"                a stdlib module (this will usually be the same as\n" +
	"                the module's current name)"

var _imp_find_frozen_parser = _PyArg_Parser{
	keywords: []string{"", "withdata"},
	fname:    "find_frozen",
}

// _imp_find_frozen is the parsing of find_frozen's arguments that
// Argument Clinic generates.
func _imp_find_frozen(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	noptargs := len(args) - 1 // nargs + len(kwnames) - 1
	var name Value
	withdata := 0

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_imp_find_frozen_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "find_frozen", "argument 1", "str", args[0])
		goto exit
	}
	name = args[0]
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	withdata = PyObject_IsTrue(ts, args[1])
	if withdata < 0 {
		goto exit
	}
skip_optional_kwonly:
	return_value = _imp_find_frozen_impl(ts, module, name, withdata)

exit:
	return return_value
}

/*[clinic input]
_imp.find_frozen

    name: unicode
    /
    *
    withdata: bool = False

Return info about the corresponding frozen module (if there is one) or None.

The returned info (a 2-tuple):

 * data         the raw marshalled bytes
 * is_package   whether or not it is a package
 * origname     the originally frozen module's name, or None if not
                a stdlib module (this will usually be the same as
                the module's current name)
[clinic start generated code]*/

func _imp_find_frozen_impl(ts *ThreadState, module, name Value, withdata int) Value {
	var info frozen_info
	status := find_frozen(ts, name, &info)
	if status == FROZEN_NOT_FOUND || status == FROZEN_DISABLED {
		return Py_None
	} else if status == FROZEN_BAD_NAME {
		return Py_None
	} else if status != FROZEN_OKAY {
		set_frozen_error(ts, status, name)
		return NULL
	}

	data := NULL
	if withdata != 0 {
		// orochi: CPython gives a memoryview of the module's marshaled
		// code (PyMemoryView_FromMemory); there is none (see the top of
		// the file), so the data stays None.
	}

	origname := NULL
	if info.origname != nil && *info.origname != "" {
		origname = PyUnicode_FromString(*info.origname)
	}

	if data.IsNULL() {
		data = Py_None
	}
	if origname.IsNULL() {
		origname = Py_None
	}
	result := PyTuple_Pack(data,
		PyBool_FromLong(info.isPackage),
		origname)
	return result
}

// _imp_get_frozen_object__doc__ is the doc of get_frozen_object.
const _imp_get_frozen_object__doc__ = "get_frozen_object($module, name, data=None, /)\n" +
	"--\n" +
	"\n" +
	"Create a code object for a frozen module."

// _imp_get_frozen_object is the parsing of get_frozen_object's arguments
// that Argument Clinic generates.
func _imp_get_frozen_object(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var name Value
	dataobj := Py_None

	if !_PyArg_CheckPositional(ts, "get_frozen_object", nargs, 1, 2) {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "get_frozen_object", "argument 1", "str", args[0])
		goto exit
	}
	name = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	dataobj = args[1]
skip_optional:
	return_value = _imp_get_frozen_object_impl(ts, module, name, dataobj)

exit:
	return return_value
}

/*[clinic input]
_imp.get_frozen_object

    name: unicode
    data as dataobj: object = None
    /

Create a code object for a frozen module.
[clinic start generated code]*/

func _imp_get_frozen_object_impl(ts *ThreadState, module, name, dataobj Value) Value {
	var info frozen_info
	var buf Py_buffer
	if PyObject_CheckBuffer(dataobj) {
		if PyObject_GetBuffer(ts, dataobj, &buf, PyBUF_SIMPLE) != 0 {
			return NULL
		}
		info.data = buf.Buf[:buf.Len]
		info.size = buf.Len
	} else if !Is(dataobj, Py_None) {
		_PyArg_BadArgument(ts, "get_frozen_object", "argument 2", "bytes", dataobj)
		return NULL
	} else {
		status := find_frozen(ts, name, &info)
		if status != FROZEN_OKAY {
			set_frozen_error(ts, status, name)
			return NULL
		}
	}

	if info.nameobj.IsNULL() {
		info.nameobj = name
	}
	// orochi: the data of a frozen module is its source, which may be
	// empty (see find_frozen): the check is for the data that the caller
	// gives, marshaled code.
	if info.size == 0 && info.frozenid == "" {
		/* Does not contain executable code. */
		set_frozen_error(ts, FROZEN_INVALID, name)
		return NULL
	}

	interp := ts.interp
	codeobj := unmarshal_frozen_code(ts, interp, &info)
	if !Is(dataobj, Py_None) {
		PyBuffer_Release(ts, &buf)
	}
	return codeobj
}

// _imp_is_frozen_package__doc__ is the doc of is_frozen_package.
const _imp_is_frozen_package__doc__ = "is_frozen_package($module, name, /)\n" +
	"--\n" +
	"\n" +
	"Returns True if the module name is of a frozen package."

// _imp_is_frozen_package is the parsing of is_frozen_package's argument
// that Argument Clinic generates.
func _imp_is_frozen_package(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var name Value

	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "is_frozen_package", "argument", "str", arg)
		goto exit
	}
	name = arg
	return_value = _imp_is_frozen_package_impl(ts, module, name)

exit:
	return return_value
}

/*[clinic input]
_imp.is_frozen_package

    name: unicode
    /

Returns True if the module name is of a frozen package.
[clinic start generated code]*/

func _imp_is_frozen_package_impl(ts *ThreadState, module, name Value) Value {
	var info frozen_info
	status := find_frozen(ts, name, &info)
	if status != FROZEN_OKAY && status != FROZEN_EXCLUDED {
		set_frozen_error(ts, status, name)
		return NULL
	}
	return PyBool_FromLong(info.isPackage)
}

// _imp_is_builtin__doc__ is the doc of is_builtin.
const _imp_is_builtin__doc__ = "is_builtin($module, name, /)\n" +
	"--\n" +
	"\n" +
	"Returns True if the module name corresponds to a built-in module."

// _imp_is_builtin is the parsing of is_builtin's argument that Argument
// Clinic generates.
func _imp_is_builtin(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var name Value

	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "is_builtin", "argument", "str", arg)
		goto exit
	}
	name = arg
	return_value = _imp_is_builtin_impl(ts, module, name)

exit:
	return return_value
}

/*[clinic input]
_imp.is_builtin

    name: unicode
    /

Returns True if the module name corresponds to a built-in module.
[clinic start generated code]*/

func _imp_is_builtin_impl(ts *ThreadState, module, name Value) Value {
	return PyLong_FromLong(int64(is_builtin(ts, name)))
}

// _imp_is_frozen__doc__ is the doc of is_frozen.
const _imp_is_frozen__doc__ = "is_frozen($module, name, /)\n" +
	"--\n" +
	"\n" +
	"Returns True if the module name corresponds to a frozen module."

// _imp_is_frozen is the parsing of is_frozen's argument that Argument
// Clinic generates.
func _imp_is_frozen(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var name Value

	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, "is_frozen", "argument", "str", arg)
		goto exit
	}
	name = arg
	return_value = _imp_is_frozen_impl(ts, module, name)

exit:
	return return_value
}

/*[clinic input]
_imp.is_frozen

    name: unicode
    /

Returns True if the module name corresponds to a frozen module.
[clinic start generated code]*/

func _imp_is_frozen_impl(ts *ThreadState, module, name Value) Value {
	var info frozen_info
	status := find_frozen(ts, name, &info)
	if status != FROZEN_OKAY {
		return Py_False
	}
	return Py_True
}

// _imp__frozen_module_names__doc__ is the doc of _frozen_module_names.
const _imp__frozen_module_names__doc__ = "_frozen_module_names($module, /)\n" +
	"--\n" +
	"\n" +
	"Returns the list of available frozen modules."

// _imp__frozen_module_names is the parsing of _frozen_module_names's
// arguments that Argument Clinic generates.
func _imp__frozen_module_names(ts *ThreadState, module Value) Value {
	return _imp__frozen_module_names_impl(ts, module)
}

/*[clinic input]
_imp._frozen_module_names

Returns the list of available frozen modules.
[clinic start generated code]*/

func _imp__frozen_module_names_impl(ts *ThreadState, module Value) Value {
	return list_frozen_module_names(ts)
}

// _imp__override_frozen_modules_for_tests__doc__ is the doc of
// _override_frozen_modules_for_tests.
const _imp__override_frozen_modules_for_tests__doc__ = "_override_frozen_modules_for_tests($module, override, /)\n" +
	"--\n" +
	"\n" +
	"(internal-only) Override PyConfig.use_frozen_modules.\n" +
	"\n" +
	"(-1: \"off\", 1: \"on\", 0: no override)\n" +
	"See frozen_modules() in Lib/test/support/import_helper.py."

// _imp__override_frozen_modules_for_tests is the parsing of
// _override_frozen_modules_for_tests's argument that Argument Clinic
// generates.
func _imp__override_frozen_modules_for_tests(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var override int

	override = PyLong_AsInt(ts, arg)
	if override == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = _imp__override_frozen_modules_for_tests_impl(ts, module, override)

exit:
	return return_value
}

/*[clinic input]
_imp._override_frozen_modules_for_tests

    override: int
    /

(internal-only) Override PyConfig.use_frozen_modules.

(-1: "off", 1: "on", 0: no override)
See frozen_modules() in Lib/test/support/import_helper.py.
[clinic start generated code]*/

func _imp__override_frozen_modules_for_tests_impl(ts *ThreadState, module Value, override int) Value {
	interp := ts.interp
	importsOf(interp).overrideFrozenModules = override // OVERRIDE_FROZEN_MODULES(interp)
	return Py_None
}

// _imp__override_multi_interp_extensions_check__doc__ is the doc of
// _override_multi_interp_extensions_check.
const _imp__override_multi_interp_extensions_check__doc__ = "_override_multi_interp_extensions_check($module, override, /)\n" +
	"--\n" +
	"\n" +
	"(internal-only) Override PyInterpreterConfig.check_multi_interp_extensions.\n" +
	"\n" +
	"(-1: \"never\", 1: \"always\", 0: no override)"

// _imp__override_multi_interp_extensions_check is the parsing of
// _override_multi_interp_extensions_check's argument that Argument Clinic
// generates.
func _imp__override_multi_interp_extensions_check(ts *ThreadState, module, arg Value) Value {
	return_value := NULL
	var override int

	override = PyLong_AsInt(ts, arg)
	if override == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = _imp__override_multi_interp_extensions_check_impl(ts, module, override)

exit:
	return return_value
}

/*[clinic input]
_imp._override_multi_interp_extensions_check

    override: int
    /

(internal-only) Override PyInterpreterConfig.check_multi_interp_extensions.

(-1: "never", 1: "always", 0: no override)
[clinic start generated code]*/

func _imp__override_multi_interp_extensions_check_impl(ts *ThreadState, module Value, override int) Value {
	interp := ts.interp
	if _Py_IsMainInterpreter(interp) {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"_imp._override_multi_interp_extensions_check() "+
				"cannot be used in the main interpreter")
		return NULL
	}
	oldvalue := importsOf(interp).overrideMultiInterpExtensionsCheck
	importsOf(interp).overrideMultiInterpExtensionsCheck = override
	return PyLong_FromLong(int64(oldvalue))
}

// orochi: _imp.create_dynamic and _imp.exec_dynamic are left out, as
// without HAVE_DYNAMIC_LOADING (see the top of the file).

// _imp_exec_builtin__doc__ is the doc of exec_builtin.
const _imp_exec_builtin__doc__ = "exec_builtin($module, mod, /)\n" +
	"--\n" +
	"\n" +
	"Initialize a built-in module."

// _imp_exec_builtin is the parsing of exec_builtin's argument that
// Argument Clinic generates.
func _imp_exec_builtin(ts *ThreadState, module, mod Value) Value {
	return_value := NULL
	var _return_value int

	_return_value = _imp_exec_builtin_impl(ts, module, mod)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromLong(int64(_return_value))

exit:
	return return_value
}

/*[clinic input]
_imp.exec_builtin -> int

    mod: object
    /

Initialize a built-in module.
[clinic start generated code]*/

func _imp_exec_builtin_impl(ts *ThreadState, module, mod Value) int {
	return exec_builtin_or_dynamic(ts, mod)
}

// _imp_source_hash__doc__ is the doc of source_hash.
const _imp_source_hash__doc__ = "source_hash($module, /, key, source)\n" +
	"--\n" +
	"\n"

var _imp_source_hash_parser = _PyArg_Parser{
	keywords: []string{"key", "source"},
	fname:    "source_hash",
}

// _imp_source_hash is the parsing of source_hash's arguments that
// Argument Clinic generates.
func _imp_source_hash(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	var key int64
	var source Py_buffer

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_imp_source_hash_parser,
		/*minpos*/ 2 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	key = PyLong_AsLong(ts, args[0])
	if key == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[1], &source, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	return_value = _imp_source_hash_impl(ts, module, key, &source)

exit:
	/* Cleanup for source */
	if !source.Obj.IsNULL() {
		PyBuffer_Release(ts, &source)
	}

	return return_value
}

/*[clinic input]
_imp.source_hash

    key: long
    source: Py_buffer
[clinic start generated code]*/

func _imp_source_hash_impl(ts *ThreadState, module Value, key int64, source *Py_buffer) Value {
	var hash [8]byte
	x := _Py_KeyedHash(uint64(key), string(source.Buf[:source.Len]))
	// Force to little-endian, as CPython does on big-endian machines.
	binary.LittleEndian.PutUint64(hash[:], x)
	return PyBytes_FromStringAndSize(string(hash[:]))
}

/*[clinic input]
_imp._set_lazy_attributes

    modobj: object
    name: unicode
    /
[clinic start generated code]*/

func _imp__set_lazy_attributes(ts *ThreadState, module Value, args []Value) Value {
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "_set_lazy_attributes", nargs, 2, 2) {
		return NULL
	}
	if !PyUnicode_Check(args[1]) {
		_PyArg_BadArgument(ts, "_set_lazy_attributes", "argument 2", "str", args[1])
		return NULL
	}
	return _imp__set_lazy_attributes_impl(ts, module, args[0], args[1])
}

// _imp__set_lazy_attributes_impl removes the resolved module name from
// sys.lazy_modules.
func _imp__set_lazy_attributes_impl(ts *ThreadState, module, modobj, name Value) Value {
	interp := ts.interp
	if _PyImport_DiscardLazyModule(ts, interp, name) < 0 {
		return NULL
	}
	if _PyImport_ClearLazySubmodule(ts, name, 0) < 0 {
		return NULL
	}
	return Py_None
}

// doc_imp is the doc of the _imp module.
const doc_imp = "(Extremely) low-level import machinery bits as used by importlib."

// imp_methods are the functions of the _imp module.
var imp_methods = []PyMethodDef{
	{MlName: "extension_suffixes", MlMeth: methNoargs(_imp_extension_suffixes), MlFlags: METH_NOARGS,
		MlDoc: _imp_extension_suffixes__doc__},
	{MlName: "lock_held", MlMeth: methNoargs(_imp_lock_held), MlFlags: METH_NOARGS,
		MlDoc: _imp_lock_held__doc__},
	{MlName: "acquire_lock", MlMeth: methNoargs(_imp_acquire_lock), MlFlags: METH_NOARGS,
		MlDoc: _imp_acquire_lock__doc__},
	{MlName: "release_lock", MlMeth: methNoargs(_imp_release_lock), MlFlags: METH_NOARGS,
		MlDoc: _imp_release_lock__doc__},
	{MlName: "find_frozen", MlMeth: methFastcallKw(_imp_find_frozen), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _imp_find_frozen__doc__},
	{MlName: "get_frozen_object", MlMeth: methFastcall(_imp_get_frozen_object), MlFlags: METH_FASTCALL,
		MlDoc: _imp_get_frozen_object__doc__},
	{MlName: "is_frozen_package", MlMeth: methO(_imp_is_frozen_package), MlFlags: METH_O,
		MlDoc: _imp_is_frozen_package__doc__},
	{MlName: "create_builtin", MlMeth: methO(_imp_create_builtin), MlFlags: METH_O,
		MlDoc: _imp_create_builtin__doc__},
	{MlName: "init_frozen", MlMeth: methO(_imp_init_frozen), MlFlags: METH_O,
		MlDoc: _imp_init_frozen__doc__},
	{MlName: "is_builtin", MlMeth: methO(_imp_is_builtin), MlFlags: METH_O,
		MlDoc: _imp_is_builtin__doc__},
	{MlName: "is_frozen", MlMeth: methO(_imp_is_frozen), MlFlags: METH_O,
		MlDoc: _imp_is_frozen__doc__},
	{MlName: "_frozen_module_names", MlMeth: methNoargs(_imp__frozen_module_names), MlFlags: METH_NOARGS,
		MlDoc: _imp__frozen_module_names__doc__},
	{MlName: "_override_frozen_modules_for_tests", MlMeth: methO(_imp__override_frozen_modules_for_tests),
		MlFlags: METH_O, MlDoc: _imp__override_frozen_modules_for_tests__doc__},
	{MlName: "_override_multi_interp_extensions_check", MlMeth: methO(_imp__override_multi_interp_extensions_check),
		MlFlags: METH_O, MlDoc: _imp__override_multi_interp_extensions_check__doc__},
	// orochi: _IMP_CREATE_DYNAMIC_METHODDEF and _IMP_EXEC_DYNAMIC_METHODDEF
	// are empty without HAVE_DYNAMIC_LOADING.
	{MlName: "exec_builtin", MlMeth: methO(_imp_exec_builtin), MlFlags: METH_O,
		MlDoc: _imp_exec_builtin__doc__},
	{MlName: "_fix_co_filename", MlMeth: methFastcall(_imp__fix_co_filename), MlFlags: METH_FASTCALL,
		MlDoc: _imp__fix_co_filename__doc__},
	{MlName: "source_hash", MlMeth: methFastcallKw(_imp_source_hash), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _imp_source_hash__doc__},
	{MlName: "_set_lazy_attributes", MlMeth: methFastcall(_imp__set_lazy_attributes), MlFlags: METH_FASTCALL,
		MlDoc: "_set_lazy_attributes($module, modobj, name, /)\n--\n\n" +
			"Remove the resolved module name from sys.lazy_modules."},
}

// imp_module_exec adds check_hash_based_pycs and pyc_magic_number_token
// to the module.
func imp_module_exec(ts *ThreadState, module Value) int {
	mode := _Py_GetConfig(ts).CheckHashPycsMode
	// orochi: the configuration of an interpreter made without the
	// start-up (newInterpreter alone) has no mode, which C does not have
	// (PyUnicode_FromWideChar would fail): its mode is "default", the
	// mode that the start-up's configuration gets when none is set
	// (PyConfig_Read).
	var pyc_mode Value
	if mode == nil {
		pyc_mode = PyUnicode_FromString("default")
	} else {
		pyc_mode = PyUnicode_FromString(*mode) // PyUnicode_FromWideChar(mode, -1)
	}
	if PyModule_Add(ts, module, "check_hash_based_pycs", pyc_mode) < 0 {
		return -1
	}

	if PyModule_AddIntConstant(ts,
		module, "pyc_magic_number_token", int64(PYC_MAGIC_NUMBER_TOKEN)) < 0 {
		return -1
	}

	return 0
}

// imp_module is the definition of the _imp module.
var imp_module = PyModuleDef{
	MName:    "_imp",
	MDoc:     doc_imp,
	MMethods: imp_methods,
	MExec:    imp_module_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__imp makes the _imp module.
func PyInit__imp(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &imp_module)
}

func init() {
	// orochi: Modules/config.c lists _imp in _PyImport_Inittab ("This
	// lives in import.c").
	PyImport_AppendInittab("_imp", PyInit__imp)
}
