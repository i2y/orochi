// The module _missing_stdlib_info of CPython 3.15.3, which
// Tools/build/check_extension_modules.py writes next to the standard
// library at build time: _MISSING_STDLIB_MODULE_MESSAGES maps the name of a
// standard library module that this build lacks to the message that
// traceback prints for its ModuleNotFoundError. orochi: the module is built
// in, and holds the modules that exist only on Windows, which an orochi
// build lacks on every other platform; it holds no module that a build
// disabled (there is no configure step), so such a module gets traceback's
// generic message.

package vm

import "runtime"

// windowsOnlyStdlibModules are the standard library modules that CPython
// builds only on Windows, in the order check_extension_modules.py writes
// them.
var windowsOnlyStdlibModules = []string{
	"_overlapped", "_testconsole", "_winapi", "_wmi", "msvcrt", "nt",
	"winreg", "winsound",
}

// missing_stdlib_info_exec adds _MISSING_STDLIB_MODULE_MESSAGES to the
// module.
func missing_stdlib_info_exec(ts *ThreadState, module Value) int {
	messages := PyDict_New()
	if messages.IsNULL() {
		return -1
	}
	if runtime.GOOS != "windows" {
		for _, name := range windowsOnlyStdlibModules {
			msg := PyUnicode_FromString("Unsupported platform for Windows-only standard library module '" + name + "'")
			if msg.IsNULL() || PyDict_SetItemString(ts, messages, name, msg) < 0 {
				return -1
			}
		}
	}
	return PyModule_Add(ts, module, "_MISSING_STDLIB_MODULE_MESSAGES", messages)
}

var missing_stdlib_info_module = PyModuleDef{
	MName:  "_missing_stdlib_info",
	MExec:  missing_stdlib_info_exec,
	MSlots: perInterpreterGILModuleSlots,
}

// PyInit__missing_stdlib_info makes the module _missing_stdlib_info.
func PyInit__missing_stdlib_info(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &missing_stdlib_info_module)
}

func init() {
	PyImport_AppendInittab("_missing_stdlib_info", PyInit__missing_stdlib_info)
}
