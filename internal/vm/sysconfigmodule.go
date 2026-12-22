// Modules/_sysconfig.c of CPython 3.14.6: the _sysconfig module, which
// provides data for sysconfig. orochi: the suffixes of extension modules are
// not in config_vars() on Windows, as orochi loads none.

package vm

const _sysconfig_config_vars__doc__ = "config_vars($module, /)\n" +
	"--\n" +
	"\n" +
	"Returns a dictionary containing build variables intended to be exposed by sysconfig."

// _sysconfig_config_vars is _sysconfig.config_vars. Py_GIL_DISABLED and
// Py_DEBUG are not defined for orochi.
func _sysconfig_config_vars(ts *ThreadState, module Value) Value {
	config := PyDict_New()
	for _, name := range []string{"Py_GIL_DISABLED", "Py_DEBUG"} {
		if PyDict_SetItemString(ts, config, name, MakeInt(0)) < 0 {
			return NULL
		}
	}
	return config
}

var sysconfig_methods = []PyMethodDef{
	{MlName: "config_vars", MlMeth: methNoargs(_sysconfig_config_vars), MlFlags: METH_NOARGS, MlDoc: _sysconfig_config_vars__doc__},
}

var sysconfig_module = PyModuleDef{
	MName:    "_sysconfig",
	MDoc:     "A helper for the sysconfig module.",
	MMethods: sysconfig_methods,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__sysconfig makes the _sysconfig module.
func PyInit__sysconfig(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &sysconfig_module)
}

func init() {
	PyImport_AppendInittab("_sysconfig", PyInit__sysconfig)
}
