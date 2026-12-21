package vm

// Tests of randommodule.go: Python programs that use the _random module
// run with orochi and with CPython 3.15, whose outputs must be the same.
// This file also has the runner of the programs of bisectmodule_test.go and
// heapqmodule_test.go.

import (
	"bytes"
	"fmt"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
)

// randBisectHeapqStartupImports reports whether the start-up installs the
// import system, so that a program run by runOrochi imports _random,
// _bisect and _heapq.
var randBisectHeapqStartupImports = sync.OnceValue(func() bool {
	_, _, status := runOrochi("import _random, _bisect, _heapq\n")
	return status == 0
})

// checkRandBisectHeapqProgram runs src, which imports _random, _bisect or
// _heapq, with orochi and with CPython 3.15 and fails the test when their
// standard output or error differ.
//
// orochi: the start-up does not install the import system yet (see the
// top of pylifecycle.go), so an import statement finds only the modules in
// sys.modules. Until it does, the orochi run starts an interpreter as the
// start-up does, puts the built-in modules _random, _bisect and _heapq in
// sys.modules itself, and runs src as the -c command runs it; once the
// start-up imports them, the test is checkSameAsCPython's. (A copy of
// collectionsmodule_test.go's checkCollectionsProgram.)
func checkRandBisectHeapqProgram(t *testing.T, src string) {
	t.Helper()
	if randBisectHeapqStartupImports() {
		checkSameAsCPython(t, src)
		return
	}
	wantOut, wantErr, _ := runCPythonFull(t, src)
	gotOut, gotErr := runRandBisectHeapqProgram(t, src)
	if gotOut != wantOut {
		t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
	}
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
	}
}

// runRandBisectHeapqProgram runs src in the __main__ module of a new
// interpreter whose sys.modules has _random, _bisect and _heapq (see
// checkRandBisectHeapqProgram), and returns what it wrote to the standard
// output and error. A panic of the interpreter fails the test.
func runRandBisectHeapqProgram(t *testing.T, src string) (string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	var failure string
	func() {
		defer func() {
			if r := recover(); r != nil {
				failure = fmt.Sprintf("panic: %v\n%s", r, debug.Stack())
			}
		}()
		var config PyConfig
		PyConfig_InitIsolatedConfig(&config)
		config.Stdin = strings.NewReader("")
		config.Stdout = &stdout
		config.Stderr = &stderr
		config.WriteBytecode = 0
		ts, status := Py_InitializeFromConfig(&config)
		if _PyStatus_EXCEPTION(status) {
			failure = fmt.Sprintf("start-up: %s: %s\n%s", status.Func, status.ErrMsg, stderr.String())
			return
		}
		for _, m := range []struct {
			name string
			init func(*ThreadState) Value
		}{
			{"_random", PyInit__random},
			{"_bisect", PyInit__bisect},
			{"_heapq", PyInit__heapq},
		} {
			mod := m.init(ts)
			if mod.IsNULL() || _PyImport_SetModuleString(ts, m.name, mod) < 0 {
				failure = fmt.Sprintf("module %s: %s", m.name, formatExceptionForPanic(ts))
				return
			}
		}
		PyRun_SimpleStringFlags(ts, []byte(src), nil)
		Py_FinalizeEx(ts)
	}()
	if failure != "" {
		t.Fatalf("%s\nstdout:\n%s\nstderr:\n%s", failure, stdout.String(), stderr.String())
	}
	return stdout.String(), stderr.String()
}

// randomPrelude imports the module and defines show(label, f), which
// prints repr(f()), or the type and message of the exception f raises.
const randomPrelude = `import _random
R = _random.Random

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, '->', type(e).__name__ + ':', e)
    else:
        print(label, '->', repr(r))
`

// TestRandomModule compares the module and the type Random: their names,
// attributes, docstrings and text signatures.
func TestRandomModule(t *testing.T) {
	checkRandBisectHeapqProgram(t, randomPrelude+`
print(_random.__name__, repr(_random.__doc__))
print([k for k in sorted(_random.__dict__) if not k.startswith('__')])
print(R, R.__name__, R.__qualname__, R.__module__, R.__mro__, R.__base__)
print(repr(R.__doc__), repr(R.__text_signature__))
print(R.__basicsize__, R.__itemsize__, R.__weakrefoffset__, R.__dictoffset__)
# orochi: the type is static (see randommodule.go), so __flags__ lacks
# Py_TPFLAGS_HEAPTYPE and the type's __dict__ lacks __module__; compare
# Py_TPFLAGS_BASETYPE only.
print(bool(R.__flags__ & (1 << 10)))
print(sorted(k for k in R.__dict__ if k != '__module__'))
for name in ('random', 'seed', 'getstate', 'setstate', 'getrandbits', '__init__', '__new__'):
    m = getattr(R, name)
    print(name, type(m).__name__, repr(m.__doc__), repr(m.__text_signature__))
r = R(5)
print(type(r) is R, isinstance(r, R), hasattr(r, '__dict__'))
show('r.__dict__', lambda: r.__dict__)
def setx():
    r.x = 1
show('r.x = 1', setx)
show('r.random.__self__ is r', lambda: r.random.__self__ is r)
show('R.random(5)', lambda: R.random(5))
show('R.random()', lambda: R.random())
show('R.__init__(5)', lambda: R.__init__(5))
`)
}

// TestRandomSeeds compares the sequences of generators seeded with ints of
// every size and sign, int subclasses (whose __abs__ is not called), and
// the hashes of floats, strs, bytes and other hashable objects, and the
// errors of objects that cannot be hashed.
func TestRandomSeeds(t *testing.T) {
	checkRandBisectHeapqProgram(t, randomPrelude+`
class I(int):
    pass

class J(int):
    def __abs__(self):
        return 'not an int'

SEEDS = [0, 1, 2, 3, -1, -2, 5, 42, 2**31 - 1, 2**31, 2**32 - 1, 2**32,
         2**32 + 1, -2**32, 2**63 - 1, 2**63, -2**63, 2**64 - 1, 2**64,
         -2**64, 2**64 + 1, 2**100 + 12345, -(2**100 + 12345), 2**1000 + 7,
         3**500, 10**50, -10**50, True, False, I(-7), I(2**70), J(-5), J(0),
         0.0, -0.0, 1.5, -1.5, 0.1, 1e300, -1e-300, float('inf'),
         float('-inf'), 2.0**64, 123456789.123, '', 'a', 'abc',
         'hello world', '\xe9', '日本語', '\U0001f600', b'', b'abc',
         b'\x00\xff', (), (1, 2), (1, 'a', 2.5), frozenset(),
         frozenset({1, 2, 3}), complex(1, 2), range(10)]

for s in SEEDS:
    r = R(s)
    a = [r.random() for _ in range(3)]
    b = r.getrandbits(64)
    for _ in range(700):
        r.random()
    c = r.random()
    r2 = R(12345)
    r2.seed(s)
    print(repr(s)[:30], a, b, c, r2.getstate() == R(s).getstate())

# int.__abs__, not the subclass's __abs__, makes the key.
print(R(J(-5)).getstate() == R(5).getstate(), R(I(-7)).getstate() == R(7).getstate())
print(R(True).getstate() == R(1).getstate(), R(-0.0).getstate() == R(0).getstate())
# A hash is taken modulo 2**64, as C casts it to size_t.
print(R('abc').getstate() == R(hash('abc') % 2**64).getstate())
print(R(-1.5).getstate() == R(hash(-1.5) % 2**64).getstate())

class H1:
    def __hash__(self):
        return -1

class H2:
    def __hash__(self):
        return 2**70

class H3:
    def __hash__(self):
        raise ValueError('no hash')

class H4:
    __hash__ = None

class H5:
    def __hash__(self):
        return 'x'

show('H1', lambda: R(H1()).getstate() == R(hash(H1()) % 2**64).getstate())
show('H2', lambda: R(H2()).getstate() == R(hash(H2()) % 2**64).getstate())
show('H3', lambda: R(H3()))
show('H4', lambda: R(H4()))
show('H5', lambda: R(H5()))
show('list', lambda: R([1, 2]))
show('dict', lambda: R({}))
r = R(1)
show('seed(1, 2)', lambda: r.seed(1, 2))
show('seed(n=1)', lambda: r.seed(n=1))
show('seed() returns', lambda: r.seed(3))
print(r.getstate() == R(3).getstate())
`)
}

// TestRandomSeedBytearray compares the errors of seeding with a
// bytearray, which cannot be hashed. orochi: bytearray
// (Objects/bytearrayobject.c) is not translated yet; the test skips itself
// until it is.
func TestRandomSeedBytearray(t *testing.T) {
	if out, _ := runRandBisectHeapqProgram(t, "print('bytearray' in dir(__builtins__))\n"); out != "True\n" {
		t.Skip("orochi has no bytearray yet")
	}
	checkRandBisectHeapqProgram(t, randomPrelude+`
show('bytearray', lambda: R(bytearray(b'abc')))
r = R(1)
show('seed(bytearray)', lambda: r.seed(bytearray()))
show('seed(bytearray(b"x"))', lambda: r.seed(bytearray(b'x')))
print(r.getstate() == R(1).getstate())
`)
}

// TestRandomNone compares seeding from the OS's random source, whose
// values cannot be compared: only that it gives generators that differ and
// numbers in [0, 1).
func TestRandomNone(t *testing.T) {
	checkRandBisectHeapqProgram(t, randomPrelude+`
a, b = R(), R(None)
print(a.getstate() != b.getstate(), len(a.getstate()), a.getstate()[-1])
x = a.random()
print(type(x).__name__, 0.0 <= x < 1.0)
s = a.getstate()
a.seed()
print(a.getstate() != s)
a.seed(None)
print(a.getstate() != s, a.getstate()[-1])
print(all(0.0 <= R().random() < 1.0 for _ in range(50)))
print(len({R().getrandbits(64) for _ in range(50)}))
`)
}

// TestRandomGetrandbits compares getrandbits for sizes around the word
// boundaries and large ones, and its errors.
func TestRandomGetrandbits(t *testing.T) {
	checkRandBisectHeapqProgram(t, randomPrelude+`
r = R(42)
for k in [0, 1, 2, 3, 7, 8, 16, 31, 32, 33, 48, 63, 64, 65, 96, 127, 128,
          129, 200, 1000, 4096, 19937, 20000, 100000]:
    v = r.getrandbits(k)
    print(k, type(v).__name__, v.bit_length() <= k, v if k <= 200 else hash(v))
print(r.random(), r.getstate()[-1])

class Idx:
    def __index__(self):
        return 40

class I(int):
    pass

r = R(7)
show('Idx()', lambda: r.getrandbits(Idx()))
show('I(33)', lambda: r.getrandbits(I(33)))
show('True', lambda: r.getrandbits(True))
show('False', lambda: r.getrandbits(False))
show('-1', lambda: r.getrandbits(-1))
show('-2**70', lambda: r.getrandbits(-2**70))
show('2**64', lambda: r.getrandbits(2**64))
show('2**64 - 1', lambda: r.getrandbits(2**64 - 1))
show('2**62', lambda: r.getrandbits(2**62))
show('1.5', lambda: r.getrandbits(1.5))
show("'3'", lambda: r.getrandbits('3'))
show('None', lambda: r.getrandbits(None))
show('no argument', lambda: r.getrandbits())
show('two arguments', lambda: r.getrandbits(1, 2))
print(r.random())

# The 32-bit fast path and the words of a longer int come from the same
# stream: 64 bits are two words, the first one the least significant.
a, b = R(99), R(99)
lo, hi = a.getrandbits(32), a.getrandbits(32)
print(b.getrandbits(64) == lo | (hi << 32))
a, b = R(99), R(99)
w = [a.getrandbits(32) for _ in range(3)]
print(b.getrandbits(80) == w[0] | (w[1] << 32) | ((w[2] >> 16) << 64))
`)
}

// TestRandomState compares getstate and setstate: round trips, the index
// at the ends of its range, the truncation of words, and the messages of
// corrupt states (which leave the state as it was).
func TestRandomState(t *testing.T) {
	checkRandBisectHeapqProgram(t, randomPrelude+`
r = R(2024)
s = r.getstate()
print(type(s).__name__, len(s), s[:3], s[-3:], hash(s))
a = [r.random() for _ in range(5)]
r.setstate(s)
b = [r.random() for _ in range(5)]
print(a == b, a)
for idx in (0, 1, 2, 312, 623, 624):
    r.setstate(s[:-1] + (idx,))
    x = r.random()
    print(idx, x, r.getstate()[-1], r.getrandbits(32))

st = tuple(x + 2**32 * 7 for x in s[:-1]) + (s[-1],)
r.setstate(st)
print(r.getstate() == s)
st = tuple(2**64 - 1 for x in s[:-1]) + (5,)
r.setstate(st)
print(r.getstate()[:2], r.getstate()[-1], r.random())

class I(int):
    pass

class T(tuple):
    pass

r.setstate(tuple(I(x) for x in s[:-1]) + (I(s[-1]),))
print(r.getstate() == s)
r.setstate(T(s))
print(r.getstate() == s)
r.setstate((True,) * 624 + (False,))
print(r.getstate()[:3], r.getstate()[-1], r.random())

class Idx:
    def __index__(self):
        return 3

r.setstate(s)
before = r.getstate()
show('int', lambda: r.setstate(1))
show('list', lambda: r.setstate(list(s)))
show('empty', lambda: r.setstate(()))
show('short', lambda: r.setstate(s[:-1]))
show('long', lambda: r.setstate(s + (0,)))
show('float element', lambda: r.setstate((1.5,) + s[1:]))
show('Idx element', lambda: r.setstate((Idx(),) + s[1:]))
show('negative element', lambda: r.setstate(s[:5] + (-1,) + s[6:]))
show('big element', lambda: r.setstate(s[:5] + (2**64,) + s[6:]))
show('index 625', lambda: r.setstate(s[:-1] + (625,)))
show('index -1', lambda: r.setstate(s[:-1] + (-1,)))
show('index 1.5', lambda: r.setstate(s[:-1] + (1.5,)))
show('index 2**64', lambda: r.setstate(s[:-1] + (2**64,)))
show('index -2**64', lambda: r.setstate(s[:-1] + (-2**64,)))
show('index None', lambda: r.setstate(s[:-1] + (None,)))
print(r.getstate() == before)
show('no argument', lambda: r.setstate())
show('two arguments', lambda: r.setstate(s, s))
show('getstate(1)', lambda: r.getstate(1))
show('random(1)', lambda: r.random(1))
show('Idx index', lambda: (r.setstate(s[:-1] + (Idx(),)), r.getstate()[-1]))
`)
}

// TestRandomInit compares the construction of Random and of subclasses:
// the keyword arguments that random_init rejects unless the subclass has a
// __new__ of its own, the count of positional arguments, __new__ without
// __init__, and calls of __init__ that seed again.
func TestRandomInit(t *testing.T) {
	checkRandBisectHeapqProgram(t, randomPrelude+`
class R1(R):
    pass

class R2(R):
    def __new__(cls, *args, **kwargs):
        return super().__new__(cls)

class R3(R):
    def __init__(self, x=None, **kw):
        super().__init__(x)
        self.kw = kw

show('R(seed=1)', lambda: R(seed=1))
show('R(1, 2)', lambda: R(1, 2))
show('R(1, seed=2)', lambda: R(1, seed=2))
show('R(**{})', lambda: R(**{}).random() < 1.0)
show('R1(seed=1)', lambda: R1(seed=1))
show('R1(1, 2)', lambda: R1(1, 2))
show('R1(5)', lambda: R1(5).getstate() == R(5).getstate())
show('R2(seed=1)', lambda: type(R2(seed=1)).__name__)
show('R2(1, 2)', lambda: R2(1, 2))
show('R2(7, seed=1)', lambda: R2(7, seed=1).getstate() == R(7).getstate())
show('R3(7, a=1)', lambda: (R3(7, a=1).kw, R3(7, a=1).getstate() == R(7).getstate()))
show('R3(seed=1)', lambda: R3(seed=1).kw)

o = R.__new__(R, 1, 2, x=3)
print(o.getstate()[-1], o.random(), o.getrandbits(32), o.getstate()[-1], set(o.getstate()[:-1]))
R.__init__(o, 5)
print(o.getstate() == R(5).getstate())
o.__init__(6)
print(o.getstate() == R(6).getstate())
show('o.__init__(seed=1)', lambda: o.__init__(seed=1))
show('o.__init__(1, 2)', lambda: o.__init__(1, 2))
show('R1.__init__(seed=1)', lambda: R1.__init__(R1(3), seed=1))
show('R2.__init__(seed=1)', lambda: R2.__init__(R2(3), seed=1))
o.__init__()
print(o.getstate() != R(6).getstate())

r1 = R1(3)
r1.attr = 'x'
print(r1.attr, r1.__dict__, isinstance(r1, R), R1.__mro__)
print(r1.getstate() == R(3).getstate(), type(r1.random()).__name__)
`)
}
