package vm

import "testing"

// TestUnraisableHookFields checks sys.__unraisablehook__ with an
// UnraisableHookArgs that a program made of any objects. It checks orochi's own
// result: CPython takes the first field for a class.
func TestUnraisableHookFields(t *testing.T) {
	stdout, stderr, status := runOrochi(`
import sys, io, traceback
seen = []
sys.unraisablehook = seen.append
def g():
    try: yield
    finally: raise KeyError(1)
x = g(); next(x); del x
import gc; gc.collect()
Args = type(seen[0])
def show(*fields):
    sys.stderr = f = io.StringIO()
    try: r = sys.__unraisablehook__(Args(fields))
    except Exception as e: r = repr(e)
    finally: sys.stderr = sys.__stderr__
    print(r, f.getvalue().splitlines())
class C: __module__ = 'm'
del traceback._print_exception_bltin
for typ in KeyError, 3, 2.5, 'KeyError', C(), C, object(), None, [KeyError]:
    show(typ, KeyError(1), None, 'message', 'object')
show(3, 4, 5, 6, 7)
show(3, None, None, None, None)
`)
	const want = `None ["message: 'object'", 'KeyError: 1']
None ["message: 'object'", '<unknown><unknown>: 1']
None ["message: 'object'", '<unknown><unknown>: 1']
None ["message: 'object'", '<unknown><unknown>: 1']
None ["message: 'object'", 'm.<unknown>: 1']
None ["message: 'object'", 'm.C: 1']
None ["message: 'object'", '<unknown><unknown>: 1']
SystemError('<built-in function unraisablehook> returned NULL without setting an exception') ["message: 'object'"]
None ["message: 'object'", '<unknown><unknown>: 1']
None ['6: 7', '<unknown><unknown>: 4']
None ['<unknown><unknown>']
`
	if status != 0 || stderr != "" || stdout != want {
		t.Errorf("exit status %d, stderr:\n%sstdout differs:\n%s", status, stderr, lineDiff(stdout, want))
	}
}
