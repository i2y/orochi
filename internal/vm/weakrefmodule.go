// Translates Modules/_weakref.c and Modules/clinic/_weakref.c.h of CPython
// 3.15.3: the _weakref module, which the weakref module builds on.
//
// orochi: the lists of weak references hold their weak references weakly
// (see weakrefobject.go): getweakrefcount() and getweakrefs() count and
// return the weak references that Go has not collected, which may include
// some that the program dropped until a collection (gc.collect()) runs.

package vm

// GET_WEAKREFS_LISTPTR is weakrefobject.go's.

// _weakref_getweakrefcount__doc__ is the doc of getweakrefcount.
const _weakref_getweakrefcount__doc__ = "getweakrefcount($module, object, /)\n" +
	"--\n" +
	"\n" +
	"Return the number of weak references to 'object'."

// _weakref_getweakrefcount is the parsing of getweakrefcount's argument
// that Argument Clinic generates.
func _weakref_getweakrefcount(ts *ThreadState, module, object Value) Value {
	return_value := NULL

	_return_value := _weakref_getweakrefcount_impl(ts, module, object)
	if (_return_value == -1) && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromSsize_t(_return_value)

exit:
	return return_value
}

/*[clinic input]
_weakref.getweakrefcount -> Py_ssize_t

  object: object
  /

Return the number of weak references to 'object'.
[clinic start generated code]*/

func _weakref_getweakrefcount_impl(ts *ThreadState, module, object Value) int {
	return _PyWeakref_GetWeakrefCount(ts, object)
}

// is_dead_weakref is the predicate of _remove_dead_weakref.
func is_dead_weakref(ts *ThreadState, value Value, unused any) int {
	if !PyWeakref_Check(value) {
		PyErr_SetString(ts, PyExc_TypeError, "not a weakref")
		return -1
	}
	return b2i(_PyWeakref_IS_DEAD(value))
}

// _weakref__remove_dead_weakref__doc__ is the doc of _remove_dead_weakref.
const _weakref__remove_dead_weakref__doc__ = "_remove_dead_weakref($module, dct, key, /)\n" +
	"--\n" +
	"\n" +
	"Atomically remove key from dict if it points to a dead weakref."

// _weakref__remove_dead_weakref is the parsing of _remove_dead_weakref's
// arguments that Argument Clinic generates.
func _weakref__remove_dead_weakref(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var dct, key Value

	if !_PyArg_CheckPositional(ts, "_remove_dead_weakref", nargs, 2, 2) {
		goto exit
	}
	if !PyDict_Check(args[0]) {
		_PyArg_BadArgument(ts, "_remove_dead_weakref", "argument 1", "dict", args[0])
		goto exit
	}
	dct = args[0]
	key = args[1]
	return_value = _weakref__remove_dead_weakref_impl(ts, module, dct, key)

exit:
	return return_value
}

/*[clinic input]

_weakref._remove_dead_weakref -> object

  dct: object(subclass_of='&PyDict_Type')
  key: object
  /

Atomically remove key from dict if it points to a dead weakref.
[clinic start generated code]*/

func _weakref__remove_dead_weakref_impl(ts *ThreadState, module, dct, key Value) Value {
	if _PyDict_DelItemIf(ts, dct, key, is_dead_weakref, nil) < 0 {
		return NULL
	}
	return Py_None
}

// _weakref_getweakrefs__doc__ is the doc of getweakrefs.
const _weakref_getweakrefs__doc__ = "getweakrefs($module, object, /)\n" +
	"--\n" +
	"\n" +
	"Return a list of all weak reference objects pointing to 'object'."

/*[clinic input]
_weakref.getweakrefs
    object: object
    /

Return a list of all weak reference objects pointing to 'object'.
[clinic start generated code]*/

func _weakref_getweakrefs(ts *ThreadState, module, object Value) Value {
	if !_PyType_SUPPORTS_WEAKREFS(Py_TYPE(object)) {
		return PyList_New(0).value()
	}

	result := PyList_New(0).value()

	// orochi: next skips the weak references that Go has collected
	// (C's _Py_TryIncref fails for those being deallocated).
	list := *GET_WEAKREFS_LISTPTR(ts, object)
	current, i := list.next(0)
	for current != nil {
		curobj := current.value()
		if PyList_Append(ts, result, curobj) != 0 {
			return NULL
		}
		current, i = list.next(i + 1)
	}
	return result
}

// _weakref_proxy__doc__ is the doc of proxy.
const _weakref_proxy__doc__ = "proxy($module, object, callback=None, /)\n" +
	"--\n" +
	"\n" +
	"Create a proxy object that weakly references 'object'.\n" +
	"\n" +
	"'callback', if given, is called with a reference to the\n" +
	"proxy when 'object' is about to be finalized."

// _weakref_proxy is the parsing of proxy's arguments that Argument Clinic
// generates.
func _weakref_proxy(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	var object Value
	callback := NULL

	if !_PyArg_CheckPositional(ts, "proxy", nargs, 1, 2) {
		goto exit
	}
	object = args[0]
	if nargs < 2 {
		goto skip_optional
	}
	callback = args[1]
skip_optional:
	return_value = _weakref_proxy_impl(ts, module, object, callback)

exit:
	return return_value
}

/*[clinic input]

_weakref.proxy
    object: object
    callback: object(c_default="NULL") = None
    /

Create a proxy object that weakly references 'object'.

'callback', if given, is called with a reference to the
proxy when 'object' is about to be finalized.
[clinic start generated code]*/

func _weakref_proxy_impl(ts *ThreadState, module, object, callback Value) Value {
	return PyWeakref_NewProxy(ts, object, callback)
}

// weakref_functions are the functions of the _weakref module.
var weakref_functions = []PyMethodDef{
	{MlName: "getweakrefcount", MlMeth: methO(_weakref_getweakrefcount), MlFlags: METH_O,
		MlDoc: _weakref_getweakrefcount__doc__},
	{MlName: "_remove_dead_weakref", MlMeth: methFastcall(_weakref__remove_dead_weakref), MlFlags: METH_FASTCALL,
		MlDoc: _weakref__remove_dead_weakref__doc__},
	{MlName: "getweakrefs", MlMeth: methO(_weakref_getweakrefs), MlFlags: METH_O,
		MlDoc: _weakref_getweakrefs__doc__},
	{MlName: "proxy", MlMeth: methFastcall(_weakref_proxy), MlFlags: METH_FASTCALL,
		MlDoc: _weakref_proxy__doc__},
}

// weakref_exec adds the weak reference types to the module.
func weakref_exec(ts *ThreadState, module Value) int {
	if PyModule_AddObjectRef(ts, module, "ref", typeValue(&_PyWeakref_RefType)) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, module, "ReferenceType",
		typeValue(&_PyWeakref_RefType)) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, module, "ProxyType",
		typeValue(&_PyWeakref_ProxyType)) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, module, "CallableProxyType",
		typeValue(&_PyWeakref_CallableProxyType)) < 0 {
		return -1
	}

	return 0
}

// weakrefmodule is the definition of the _weakref module.
var weakrefmodule = PyModuleDef{
	MName:    "_weakref",
	MDoc:     "Weak-reference support module.",
	MMethods: weakref_functions,
	MExec:    weakref_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__weakref makes the _weakref module.
func PyInit__weakref(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &weakrefmodule)
}

func init() {
	PyImport_AppendInittab("_weakref", PyInit__weakref)
}
