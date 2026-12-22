package vm

// Tests of atexitmodule.go: programs that register exit functions run with
// orochi and with CPython 3.15, whose outputs, the exit functions' and the
// unraisable exceptions' included, must be the same (the runner is
// timemodule_test.go's, which finalizes the interpreter as the end of the
// -c command does).

import (
	"testing"
)

// atexitPrelude defines CB, a callable that prints its name and its
// arguments, or raises exc, with a repr of its own (a function's repr would
// show its address).
const atexitPrelude = timePrelude + `
import atexit
class CB:
    def __init__(self, name, exc=None):
        self.name = name
        self.exc = exc
    def __call__(self, *args, **kwargs):
        print('call', self.name, args, sorted(kwargs.items()))
        if self.exc is not None:
            raise self.exc
    def __repr__(self):
        return '<CB %s>' % self.name
`

// TestAtexitModule checks the module's doc and the docs of its functions.
func TestAtexitModule(t *testing.T) {
	checkTimeProgram(t, "UTC", atexitPrelude+`
print(repr(atexit.__doc__), atexit.__name__)
for k, v in vars(atexit).items():
    if not k.startswith('__'):
        print(k, repr(v.__doc__), repr(v.__text_signature__), repr(v))
`)
}

// TestAtexitRegister checks register(), unregister(), _ncallbacks(),
// _clear() and _run_exitfuncs(), and the functions run at the exit, last
// registered first, with their arguments and their exceptions.
func TestAtexitRegister(t *testing.T) {
	checkTimeProgram(t, "UTC", atexitPrelude+`
a, b, c = CB('a'), CB('b'), CB('c')
print(atexit.register(a, 1, 2, x=3) is a)
atexit.register(b)
atexit.register(CB('raises', ValueError('boom')))
atexit.register(b)
atexit.register(c, func=4)
print(atexit._ncallbacks())
print(atexit.unregister(b))
print(atexit._ncallbacks())
atexit.unregister(CB('unknown'))
print(atexit._ncallbacks())
show(atexit.register, 5)
show(atexit.register)
try:
    atexit.register(func=a)
except TypeError as e:
    print('TypeError', e)
show(atexit.unregister)
show(atexit.unregister, a, b)
show(atexit._ncallbacks, 1)
atexit._run_exitfuncs()
print('after _run_exitfuncs', atexit._ncallbacks())
atexit.register(a, 'first')
atexit.register(b, 'second')
atexit._clear()
print('after _clear', atexit._ncallbacks())
class EqRaises(CB):
    def __eq__(self, other):
        raise RuntimeError('eq')
    __hash__ = None
atexit.register(EqRaises('eq'))
show(atexit.unregister, a)
atexit._clear()
def nested():
    print('nested runs')
    atexit.register(CB('registered during the exit'))
atexit.register(a, 'at exit')
atexit.register(CB('exit', SystemExit(3)))
atexit.register(CB('keyboard', KeyboardInterrupt()))
atexit.register(CB('type', TypeError('bad')))
atexit.register(nested)
atexit.register(c)
print('end')
`)
}

// TestAtexitInittab checks that atexit is a built-in module.
func TestAtexitInittab(t *testing.T) {
	for _, e := range PyImport_Inittab {
		if e.name == "atexit" && e.initfunc != nil {
			return
		}
	}
	t.Error("atexit is not in PyImport_Inittab")
}
