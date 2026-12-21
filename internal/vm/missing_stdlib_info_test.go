package vm

import "testing"

// TestMissingStdlibInfo compares the messages that traceback prints for the
// ModuleNotFoundError of a Windows-only standard library module, which it
// takes from _missing_stdlib_info, with CPython 3.15.
func TestMissingStdlibInfo(t *testing.T) {
	checkSameAsCPython(t, `
import traceback
for name in ("msvcrt", "nt", "winreg", "winsound", "_winapi", "_overlapped", "_wmi", "_testconsole", "_gdbm", "_tkinter"):
    try:
        __import__(name)
    except ModuleNotFoundError as e:
        print(traceback.format_exception_only(e)[0], end="")
        print(e.name, e.msg)
try:
    import not_a_stdlib_module_at_all
except ModuleNotFoundError as e:
    print(traceback.format_exception_only(e)[0], end="")
import _missing_stdlib_info
m = _missing_stdlib_info._MISSING_STDLIB_MODULE_MESSAGES
for k in sorted(m):
    print(k, m[k])
`)
}
