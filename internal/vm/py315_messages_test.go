package vm

// Tests of the error messages that CPython 3.15 changed: each program runs
// with orochi and with CPython 3.15 (checkSameAsCPython), whose standard
// output, standard error and exit status must be the same. The programs use
// types of a module other than __main__, as %T names such a type with its
// module ("mod.Foo") and leaves the module out of a type of __main__.

import "testing"

// messagesPrelude defines t(label, f), which prints the exception that f
// raises or its result, and Foo, a type that is not in __main__.
const messagesPrelude = `import sys
def t(label, f):
    try:
        r = f()
        print(label, "OK", repr(r)[:80])
    except BaseException as e:
        print(label, type(e).__name__, e)
class Foo: pass
Foo.__module__ = "mod"
`

// TestMessageFileReadlineAndFileno covers fileobject.c: the message of
// PyFile_GetLine (input() reads a stdin that is not a file) and of
// PyObject_AsFileDescriptor (select.select asks the object for its
// fileno()).
func TestMessageFileReadlineAndFileno(t *testing.T) {
	checkSameAsCPython(t, messagesPrelude+`
class BadReadline:
    def readline(self, *args): return Foo()
class BadReadline2:
    def readline(self, *args): return 5
class FileLike:
    def readline(self, *args): return ""
class BadFileno:
    def fileno(self): return Foo()
class BadFileno2:
    def fileno(self): return "1"
BadReadline.__module__ = "mod"
BadReadline2.__module__ = "mod"
BadFileno.__module__ = "mod"
BadFileno2.__module__ = "mod"
old = sys.stdin
for cls in (BadReadline, BadReadline2):
    sys.stdin = cls()
    t("input " + cls.__name__, lambda: input())
sys.stdin = old
import select
for cls in (BadFileno, BadFileno2):
    t("select " + cls.__name__, lambda: select.select([cls()], [], [], 0))
`)
}

// TestMessageModuleAnnotate covers moduleobject.c: module.__annotations__
// with an __annotate__ that returns what is not a dict.
func TestMessageModuleAnnotate(t *testing.T) {
	checkSameAsCPython(t, messagesPrelude+`
import types
for result in (1, Foo(), None, [], "s"):
    m = types.ModuleType("m")
    m.__annotate__ = lambda format, result=result: result
    t("annotations " + type(result).__name__, lambda: m.__annotations__)
`)
}

// TestMessageBisectLoNegative covers _bisectmodule.c, whose clinic wrappers
// reject a negative lo.
func TestMessageBisectLoNegative(t *testing.T) {
	checkSameAsCPython(t, messagesPrelude+`
import bisect
for f in (bisect.bisect_left, bisect.bisect_right, bisect.bisect, bisect.insort_left, bisect.insort_right, bisect.insort):
    t(f.__name__ + " positional", lambda: f([1, 2, 3], 2, -1))
    t(f.__name__ + " keyword", lambda: f([1, 2, 3], 2, lo=-5))
    t(f.__name__ + " zero", lambda: f([1, 2, 3], 2, 0))
    t(f.__name__ + " hi", lambda: f([1, 2, 3], 2, -1, 3))
`)
}

// TestMessageStructFormatType covers _struct.c: Struct() with a format that
// is neither a str nor a bytes object names the type with %T.
func TestMessageStructFormatType(t *testing.T) {
	checkSameAsCPython(t, messagesPrelude+`
import struct
for v in (Foo(), 1, None, 1.5, [], bytearray(b"i")):
    t("Struct " + type(v).__name__, lambda: struct.Struct(v))
`)
}

// TestMessageImpCreateBuiltin covers import.c: _imp.create_builtin rejects
// a spec whose name is empty.
func TestMessageImpCreateBuiltin(t *testing.T) {
	checkSameAsCPython(t, messagesPrelude+`
import _imp
class Spec:
    def __init__(self, name): self.name = name
t("empty", lambda: _imp.create_builtin(Spec("")))
t("not str", lambda: _imp.create_builtin(Spec(5)))
t("no name", lambda: _imp.create_builtin(object()))
t("unknown", lambda: _imp.create_builtin(Spec("no_such_builtin_module")))
`)
}

// TestMessageImpAcquireLockRecursion covers import.c: _imp.acquire_lock
// raises RecursionError when little stack is left, so that importlib can
// still release the lock.
func TestMessageImpAcquireLockRecursion(t *testing.T) {
	checkSameAsCPython(t, `import _imp, sys
class R:
    def __repr__(self):
        try:
            _imp.acquire_lock()
            _imp.release_lock()
        except RecursionError as e:
            msgs.add(str(e))
            return "x"
        return repr(R())
class S(R):
    # A turn with one more call.
    def __repr__(self): return R.__repr__(self)
    __str__ = R.__repr__
# With the first two limits it is Python's own that ends the recursion.
for limit in sys.getrecursionlimit(), 200, 100000:
    sys.setrecursionlimit(limit)
    for f in lambda: repr(R()), lambda: str(R()), lambda: repr([R()]), lambda: str(S()), lambda: repr([[S()]]):
        msgs = set()
        try:
            f()
        except RecursionError as e:
            msgs.add(str(e))
        print(limit, sorted(msgs))
`)
}

// TestMessageSetAddNotASet covers bytecodes.c: SET_ADD tests that its
// target is a set, as user code can rebind __conditional_annotations__.
func TestMessageSetAddNotASet(t *testing.T) {
	checkSameAsCPython(t, messagesPrelude+`
import sys
__conditional_annotations__ = Foo()
if sys.argv:
    x: int = 1
`)
}
