package vm

// Tests of statmodule.go: the _stat module of orochi and of CPython 3.15
// must define the same names and values, and their functions must give the
// same results and errors (the runner is timemodule_test.go's).

import (
	"testing"
)

// TestStatModule checks the module's doc, its names and values in the order
// of the module's dict, and the docs of its functions.
func TestStatModule(t *testing.T) {
	checkTimeProgram(t, "UTC", `
import _stat
print(repr(_stat.__doc__), _stat.__name__)
for k, v in vars(_stat).items():
    if k.startswith('__'):
        continue
    if callable(v):
        print(k, repr(v.__doc__), repr(v.__text_signature__), repr(v))
    else:
        print(k, repr(v))
`)
}

// TestStatFunctions checks the functions of the module on modes of each
// file type and permission, out of range and of the wrong types.
func TestStatFunctions(t *testing.T) {
	checkTimeProgram(t, "UTC", timePrelude+`
import _stat
modes = [0, 0o777, 0o100644, 0o40755, 0o120777, 0o20666, 0o60660, 0o10600,
         0o140755, 0o4755, 0o2755, 0o1777, 0o104755, 0o102755, 0o101777,
         0o41777, 0o43777, 0o160000, 0o170000, 0o130000, 0o150000, 0o110000,
         0o4000, 0o2000, 0o1000, 0o2010, 0o1001, 0o7777, 0o107777, 0o47777,
         2**16 - 1, 2**16, 2**31 - 1, 2**31, 2**32 - 1, 2**32, 2**63 - 1, 2**63,
         2**64, -1, -2**31, -2**63, -2**63 - 1, True, False, 1.5, '1', None, 3j]
for name in ['S_ISDIR', 'S_ISCHR', 'S_ISBLK', 'S_ISREG', 'S_ISFIFO', 'S_ISLNK',
             'S_ISSOCK', 'S_ISDOOR', 'S_ISPORT', 'S_ISWHT', 'S_IMODE', 'S_IFMT',
             'filemode']:
    f = getattr(_stat, name)
    print(name)
    for m in modes:
        show(f, m)
    show(f)
    show(f, 1, 2)
class I:
    def __index__(self): return 0o40755
show(_stat.filemode, I())
show(_stat.S_ISDIR, I())
`)
}

// TestStatInittab checks that _stat is a built-in module.
func TestStatInittab(t *testing.T) {
	for _, e := range PyImport_Inittab {
		if e.name == "_stat" && e.initfunc != nil {
			return
		}
	}
	t.Error("_stat is not in PyImport_Inittab")
}
