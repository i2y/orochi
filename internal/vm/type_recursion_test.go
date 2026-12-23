// Tests of objects that refer to themselves where calls and lookups follow the
// reference. They check orochi's own results: CPython 3.15.3 overflows its C
// stack in some of the programs, and the texts of RecursionError differ.

package vm

import (
	"os"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

var selfReferencePrograms = []struct{ name, src, want string }{
	{"class as its own __init__", `
class A: pass
A.__init__ = A
t(A)
t(A, 1)
t(lambda: A(x=1))
class B: pass
class C: pass
B.__init__ = C; C.__init__ = B
t(B); t(C)
class M(type): pass
class D(metaclass=M): __init__ = B
t(D)
`, strings.Repeat("RecursionError\n", 6)},
	{"__init__ that is no function", `
class Init:
    def __init__(self, *a): log.append(a)
class A: __init__ = Init
class B: __init__ = len
class C: __init__ = staticmethod(lambda *a: log.append(a))
class D: __init__ = classmethod(lambda *a: log.append(a[1:]))
log = []
t(A, 1, 2); t(B, 1); t(C, 3); t(D, 4)
print(log)
import sys
def nest(n): return A(n) if n == 0 else nest(n - 1)
for limit in 60, 1000:
    old = sys.getrecursionlimit(); sys.setrecursionlimit(limit)
    try: nest(20)
    except RecursionError: print('RecursionError')
    except TypeError as e: print(e)
    finally: sys.setrecursionlimit(old)
for _ in range(20000):
    try: A()
    except TypeError: pass
t(A)
`, `TypeError __init__() should return None, not 'Init'
TypeError object of type 'int' has no len()
no exception
no exception
[(1, 2), (3,), (4,)]
__init__() should return None, not 'Init'
__init__() should return None, not 'Init'
TypeError __init__() should return None, not 'Init'
`},
	{"dir() of bases that hold themselves", `
class P:
    def __init__(self, bases): self.bases = bases
    @property
    def __bases__(self): return self.bases
    def __dir__(self): raise SystemExit
class K:
    __class__ = None
p = P(()); p.bases = (p,)
q = P((p,)); r = P((q,)); q.bases = (r,)
class T:
    @property
    def __class__(self): return self.k
for o in p, q, r:
    x = T(); x.k = o
    t(dir, x)
class S: a = 1
y = T(); y.k = S
print('a' in dir(y))
`, "RecursionError\nRecursionError\nRecursionError\nTrue\n"},
	{"staticmethod and classmethod of themselves", `
def f(a: int): pass
for wrapper in staticmethod, classmethod:
    s = wrapper(f); s.__init__(s)
    for name in '__annotations__', '__annotate__', '__isabstractmethod__': t(getattr, s, name)
    a = wrapper(f); b = wrapper(a); a.__init__(b)
    for name in '__annotations__', '__annotate__', '__isabstractmethod__': t(getattr, b, name)
    w = f
    for _ in range(20): w = wrapper(w)
    print(w.__annotations__, w.__annotate__(1), w.__isabstractmethod__)
`, strings.Repeat(strings.Repeat("RecursionError\n", 6)+"{'a': <class 'int'>} {'a': <class 'int'>} False\n", 2)},
}

// TestSelfReference runs each program in a process of its own, as the overflow
// of a stack ends the process.
func TestSelfReference(t *testing.T) {
	const env = "OROCHI_SELF_REFERENCE_CHILD"
	const prologue = `
def t(f, *a):
    try: f(*a)
    except RecursionError: print('RecursionError')
    except Exception as e: print(type(e).__name__, e)
    else: print('no exception')
`
	if name := os.Getenv(env); name != "" {
		for _, p := range selfReferencePrograms {
			if p.name == name {
				stdout, stderr, status := runOrochi(prologue + p.src)
				os.Stdout.WriteString(stdout + stderr)
				os.Exit(status)
			}
		}
	}
	for _, p := range selfReferencePrograms {
		t.Run(p.name, func(t *testing.T) {
			cmd := cpytest.Child(t, os.Args[0], "-test.run=^TestSelfReference$")
			cmd.Env = append(os.Environ(), env+"="+p.name)
			out, err := cmd.CombinedOutput()
			if got := string(out); err != nil || got != p.want {
				if len(got) > 4000 {
					got = got[:4000]
				}
				t.Errorf("%v\n%s", err, lineDiff(got, p.want))
			}
		})
	}
}
