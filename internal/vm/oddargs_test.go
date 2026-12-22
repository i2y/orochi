// Differential tests of built-in functions called with odd arguments: every
// program runs with orochi and with CPython, and standard output, standard
// error and exit status must match.

package vm

import (
	"strings"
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

// TestObjectsThatHoldThemselves calls objects that an __init__ or a
// __setstate__ made to hold themselves. CPython runs out of its stack for
// all of them but the staticmethod. The check for a closed file takes any
// error of the attribute closed for true, as in C.
func TestObjectsThatHoldThemselves(t *testing.T) {
	stdout, stderr, _ := runOrochi(`
import functools, io, types
def t(f, *args):
    try: print(f(*args))
    except (RecursionError, ValueError) as e: print(type(e).__name__, '' if type(e) is RecursionError else e)
s = staticmethod(len); s.__init__(s)
c = classmethod(len); c.__init__(c)
p = property(); p.__init__(p, p, p)
f = functools.partial(len); f.__setstate__((f, (), {}, {}))
g = functools.partial(len); g.__setstate__((types.MethodType(g, 1), (), {}, {}))
h = functools.partial(len); h.__setstate__((staticmethod(h), (1,), {'a': 1}, {}))
b = io.BufferedRWPair(io.BytesIO(b'abc'), io.BytesIO()); b.__init__(b, b)
for x in s, f, g, h: t(x)
for x in s, c, p: t(lambda: x.__isabstractmethod__)
for x in b.read, b.flush, b.close, b.readable, b.peek, b.isatty: t(x)
t(b.write, b'a')
t(lambda: b.closed)
print('end')
`)
	n := strings.Count(stdout, "RecursionError \n") + strings.Count(stdout, " closed file\n")
	if n != 15 || strings.Count(stdout, "\n") != 16 || !strings.HasSuffix(stdout, "\nend\n") || stderr != "" {
		t.Errorf("got:\n%s%s", stdout, stderr)
	}
}
