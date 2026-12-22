// The module _missing_stdlib_info of CPython 3.15.3, which
// Tools/build/check_extension_modules.py writes next to the standard
// library at build time: _MISSING_STDLIB_MODULE_MESSAGES maps the name of a
// standard library module that this build lacks to the message that
// traceback prints for its ModuleNotFoundError. orochi: the module is built
// in, and holds the modules that exist only on Windows, which an orochi
// build lacks on every other platform, _scproxy, which exists only on macOS,
// and the two other modules that the reference build of CPython lacks and
// orochi does too; there is no configure
// step, so no other disabled module has an entry.

package vm

import (
	"runtime"
	"strings"
)

// missingStdlibMessages are the messages of the modules that an orochi
// build lacks, in the order check_extension_modules.py writes them
// (pformat sorts the keys): the modules that exist only on Windows, _scproxy,
// which exists only on macOS, _tkinter, which a build without Tk lacks, and
// _gdbm, which CPython's build leaves disabled where gdbm is not found.
var missingStdlibMessages = []struct{ name, message string }{
	{"_gdbm", "Standard library module disabled during build '_gdbm' was not found"},
	{"_overlapped", "Unsupported platform for Windows-only standard library module '_overlapped'"},
	{"_scproxy", "Unsupported platform for standard library module '_scproxy'"},
	{"_testconsole", "Unsupported platform for Windows-only standard library module '_testconsole'"},
	{"_tkinter", "Unsupported platform for standard library module '_tkinter'"},
	{"_winapi", "Unsupported platform for Windows-only standard library module '_winapi'"},
	{"_wmi", "Unsupported platform for Windows-only standard library module '_wmi'"},
	{"msvcrt", "Unsupported platform for Windows-only standard library module 'msvcrt'"},
	{"nt", "Unsupported platform for Windows-only standard library module 'nt'"},
	{"winreg", "Unsupported platform for Windows-only standard library module 'winreg'"},
	{"winsound", "Unsupported platform for Windows-only standard library module 'winsound'"},
}

// missing_stdlib_info_exec adds _MISSING_STDLIB_MODULE_MESSAGES to the
// module.
func missing_stdlib_info_exec(ts *ThreadState, module Value) int {
	messages := PyDict_New()
	if messages.IsNULL() {
		return -1
	}
	for _, m := range missingStdlibMessages {
		if runtime.GOOS == "windows" && strings.HasPrefix(m.message, "Unsupported platform for Windows-only") {
			continue
		}
		if runtime.GOOS == "darwin" && m.name == "_scproxy" {
			continue
		}
		msg := PyUnicode_FromString(m.message)
		if msg.IsNULL() || PyDict_SetItemString(ts, messages, m.name, msg) < 0 {
			return -1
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
