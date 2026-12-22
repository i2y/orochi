// Modules/_sysconfig.c of CPython 3.15.3: the _sysconfig module, which
// provides data for sysconfig. orochi: the suffixes of extension modules are
// not in config_vars() on Windows, as orochi loads none.

package vm

import "runtime"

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

const _sysconfig_get_platform__doc__ = "get_platform($module, /)\n" +
	"--\n" +
	"\n" +
	"Return a string that identifies the current platform."

// _sysconfig_get_platform is _sysconfig.get_platform, which only Windows has.
func _sysconfig_get_platform(ts *ThreadState, module Value) Value {
	switch runtime.GOARCH {
	case "amd64":
		return PyUnicode_FromString("win-amd64")
	case "arm64":
		return PyUnicode_FromString("win-arm64")
	case "386":
		return PyUnicode_FromString("win32")
	}
	return Py_None
}

func sysconfig_methods() []PyMethodDef {
	methods := []PyMethodDef{
		{MlName: "config_vars", MlMeth: methNoargs(_sysconfig_config_vars), MlFlags: METH_NOARGS, MlDoc: _sysconfig_config_vars__doc__},
	}
	if MS_WINDOWS {
		methods = append(methods, PyMethodDef{MlName: "get_platform", MlMeth: methNoargs(_sysconfig_get_platform),
			MlFlags: METH_NOARGS, MlDoc: _sysconfig_get_platform__doc__})
	}
	return methods
}

var sysconfig_module = PyModuleDef{
	MName:    "_sysconfig",
	MDoc:     "A helper for the sysconfig module.",
	MMethods: sysconfig_methods(),
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__sysconfig makes the _sysconfig module.
func PyInit__sysconfig(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &sysconfig_module)
}

func init() {
	PyImport_AppendInittab("_sysconfig", PyInit__sysconfig)
}
