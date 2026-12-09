// Translates Modules/_typingmodule.c and Modules/clinic/_typingmodule.c.h
// of CPython 3.14.6: the _typing module, the primitives in C of the typing
// module (TypeVar and its kin, Generic, TypeAliasType, Union, NoDefault)
// and _idfunc, which makes typing.NewType.__call__ faster.
//
// orochi: the Py_mod_multiple_interpreters and Py_mod_gil slots of the
// module are left out (orochi's PyModuleDef has no slots; every
// interpreter has its own module, whose types are the interpreter's).

package vm

/* typing accelerator C extension: _typing module. */

/*[clinic input]
module _typing

[clinic start generated code]*/

/* helper function to make typing.NewType.__call__ method faster */

const _typing__idfunc__doc__ = "_idfunc($module, x, /)\n" +
	"--\n" +
	"\n"

/*[clinic input]
_typing._idfunc -> object

    x: object
    /

[clinic start generated code]*/

func _typing__idfunc(ts *ThreadState, module, x Value) Value {
	return x
}

var typing_methods = []PyMethodDef{
	// _TYPING__IDFUNC_METHODDEF
	{MlName: "_idfunc", MlMeth: methO(_typing__idfunc), MlFlags: METH_O,
		MlDoc: _typing__idfunc__doc__},
}

const typing_doc = "Primitives and accelerators for the typing module.\n"

// _typing_exec adds the types of the typing primitives to the module m.
func _typing_exec(ts *ThreadState, m Value) int {
	interp := ts.interp

	// EXPORT_TYPE
	EXPORT_TYPE := func(name string, typ *TypeObject) int {
		if PyModule_AddObjectRef(ts, m, name, typeValue(typ)) < 0 {
			return -1
		}
		return 0
	}

	if EXPORT_TYPE("TypeVar", interp.cachedObjects.typevarType) < 0 {
		return -1
	}
	if EXPORT_TYPE("TypeVarTuple", interp.cachedObjects.typevartupleType) < 0 {
		return -1
	}
	if EXPORT_TYPE("ParamSpec", interp.cachedObjects.paramspecType) < 0 {
		return -1
	}
	if EXPORT_TYPE("ParamSpecArgs", interp.cachedObjects.paramspecargsType) < 0 {
		return -1
	}
	if EXPORT_TYPE("ParamSpecKwargs", interp.cachedObjects.paramspeckwargsType) < 0 {
		return -1
	}
	if EXPORT_TYPE("Generic", interp.cachedObjects.genericType) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, m, "TypeAliasType", typeValue(&_PyTypeAlias_Type)) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, m, "Union", typeValue(&_PyUnion_Type)) < 0 {
		return -1
	}
	if PyModule_AddObjectRef(ts, m, "NoDefault", Py_NoDefault) < 0 {
		return -1
	}
	return 0
}

// typingmodule is the definition of the _typing module.
var typingmodule = PyModuleDef{
	MName:    "_typing",
	MDoc:     typing_doc,
	MMethods: typing_methods,
	MExec:    _typing_exec,
}

// PyInit__typing makes the _typing module.
func PyInit__typing(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &typingmodule)
}

func init() {
	PyImport_AppendInittab("_typing", PyInit__typing)
}
