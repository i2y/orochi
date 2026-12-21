package vm

// Tests of errnomodule.go: the errno module of orochi and of CPython 3.14
// must define the same names, values and errorcode, in the same order
// (the runner is timemodule_test.go's).

import (
	"testing"
)

// TestErrnoModule checks the module's doc, its names and values in the
// order of the module's dict, and errorcode.
func TestErrnoModule(t *testing.T) {
	checkTimeProgram(t, "UTC", `
import errno
print(repr(errno.__doc__), errno.__name__)
print([(k, v) for k, v in vars(errno).items() if not k.startswith('__') and k != 'errorcode'])
print(list(errno.errorcode.items()))
print(type(errno.errorcode).__name__, len(errno.errorcode))
print(all(errno.errorcode[getattr(errno, k)] in dir(errno) for k in dir(errno) if k.isupper()))
`)
}

// TestErrnoInittab checks that errno is a built-in module.
func TestErrnoInittab(t *testing.T) {
	for _, e := range PyImport_Inittab {
		if e.name == "errno" && e.initfunc != nil {
			return
		}
	}
	t.Error("errno is not in PyImport_Inittab")
}

// TestOSErrorErrnoSubclassesSameAsCPython checks the errno values that
// Objects/exceptions.c maps to subclasses of OSError, among them
// ENOTCAPABLE, which it maps to PermissionError where the platform defines
// it (macOS does, with 107).
func TestOSErrorErrnoSubclassesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import errno

names = {}
for code in sorted(errno.errorcode):
    names[code] = type(OSError(code, "x")).__name__
print(names)
print(type(OSError(107, "x")).__name__, getattr(errno, "ENOTCAPABLE", None))
print(type(OSError(errno.EPERM, "x")).__name__, type(OSError(errno.ETIMEDOUT, "x")).__name__)
`)
}
