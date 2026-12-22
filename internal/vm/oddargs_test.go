// Differential tests of built-in functions called with odd arguments: every
// program runs with orochi and with CPython, and standard output, standard
// error and exit status must match.

package vm

import (
	"testing"
)

// oddArgsPrologue defines t(f, *args, **kwargs), which prints the result of
// a call, or its exception.
const oddArgsPrologue = `
def t(f, *args, **kwargs):
    try:
        r = f(*args, **kwargs)
    except BaseException as e:
        print(type(e).__name__, e, getattr(e, '__notes__', ''))
    else:
        print('->', r if type(r) in (int, str, bytes, bool, tuple, list, dict, type(None)) else type(r))
class Index:
    def __init__(self, r): self.r = r
    def __index__(self):
        print('index')
        if isinstance(self.r, BaseException): raise self.r
        return self.r
class Bool:
    def __bool__(self):
        print('bool')
        return 5
`

// TestOddArgsType checks type() with keyword arguments, which are not
// counted as positional ones.
func TestOddArgsType(t *testing.T) {
	checkSameAsCPython(t, oddArgsPrologue+`
t(type, 1, a=1)
t(type, a=1)
t(type, 1, 2, a=1)
t(type, 1, 2)
t(type, 1, 2, 3, a=1)
t(type, 1, 2, 3, 4, a=1)
t(type, name='X', bases=(), dict={})
`)
}
