// Translates Python/_contextvars.c and Python/clinic/_contextvars.c.h of
// CPython 3.15.3: the _contextvars module, which the contextvars module
// imports. Its types are the static types of context.go.

package vm

/*[clinic input]
module _contextvars
[clinic start generated code]*/

/*[clinic input]
_contextvars.copy_context
[clinic start generated code]*/

func _contextvars_copy_context_impl(ts *ThreadState, module Value) Value {
	return PyContext_CopyCurrent(ts)
}

const _contextvars_copy_context__doc__ = "copy_context($module, /)\n" +
	"--\n" +
	"\n"

func _contextvars_copy_context(ts *ThreadState, module Value) Value {
	return _contextvars_copy_context_impl(ts, module)
}

const contextvars_module_doc = "Context Variables"

var _contextvars_methods = []PyMethodDef{
	// _CONTEXTVARS_COPY_CONTEXT_METHODDEF
	{MlName: "copy_context", MlMeth: methNoargs(_contextvars_copy_context), MlFlags: METH_NOARGS,
		MlDoc: _contextvars_copy_context__doc__},
}

func _contextvars_exec(ts *ThreadState, m Value) int {
	if PyModule_AddType(ts, m, &PyContext_Type) < 0 {
		return -1
	}
	if PyModule_AddType(ts, m, &PyContextVar_Type) < 0 {
		return -1
	}
	if PyModule_AddType(ts, m, &PyContextToken_Type) < 0 {
		return -1
	}
	return 0
}

// _contextvarsmodule is the definition of the _contextvars module.
var _contextvarsmodule = PyModuleDef{
	MName:    "_contextvars",
	MDoc:     contextvars_module_doc,
	MMethods: _contextvars_methods,
	MExec:    _contextvars_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__contextvars makes the _contextvars module.
func PyInit__contextvars(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_contextvarsmodule)
}

func init() {
	PyImport_AppendInittab("_contextvars", PyInit__contextvars)
}
