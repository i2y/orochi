package vm

import "testing"

// TestCompileWarningHook checks that an exception of warnings.showwarning goes
// through compile() as CPython 3.15.3 lets it through. It compares orochi with
// CPython.
func TestCompileWarningHook(t *testing.T) {
	checkSameAsCPython(t, `
import warnings
class E(Exception): pass
class Named(Exception): pass
Named.__name__ = Named.__qualname__ = 'SyntaxWarning'
Other = type('SyntaxWarning', (Exception,), {})
Value = type('E', (ValueError,), {})
Broken = type('E', (UnicodeError,), {'__str__': lambda self: 1 / 0})
warnings.simplefilter('always')
def show(*args, **kwargs): raise exc
warnings.showwarning = show
for src in (r'x = "\q"', r'x = b"\q"', r'x = "\777"', r'x = b"\777"', r'f"\q"', r'f"{1}\q"',
            r'"a" "\q"', r'f(a, "\q" 3)', r'("\q" b"")', r'("a" "\q", 1 2)', r't"\q"',
            '1if 1else 2', '3 is 3', r'lambda: "\q"', 'assert (1, 2)'):
    for exc in (KeyError(1), KeyboardInterrupt('k'), MemoryError('m'), UnicodeError('u'), E(),
                SyntaxWarning('s'), SyntaxError('se'), IndentationError('ie'), DeprecationWarning('d'),
                ValueError('v'), Named(), Other(), Value('w'), Broken()):
        try:
            compile(src, 'f', 'exec')
            print(src, 'ok')
        except BaseException as e:
            print(src, type(exc).__name__, type(e).__name__, None if type(e) is Broken else e,
                  e is exc, e.__context__ is None)
`)
}
