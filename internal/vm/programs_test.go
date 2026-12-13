package vm

import (
	"bytes"
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// programDifferences are the known differences between orochi's and
// CPython's runs of the programs of testdata/programs, by file name, with
// their reasons. A program listed here is still run; the test fails if
// its output stops differing, so the entry can be removed.
var programDifferences = map[string]string{}

// TestPrograms runs each program of testdata/programs with orochi and
// with CPython, and compares their standard output, standard error and
// exit status.
func TestPrograms(t *testing.T) {
	python := cpython(t)
	files, err := filepath.Glob(filepath.Join("..", "..", "testdata", "programs", "*.py"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no programs in testdata/programs")
	}
	for _, file := range files {
		name := filepath.Base(file)
		t.Run(strings.TrimSuffix(name, ".py"), func(t *testing.T) {
			wantOut, wantErr, wantStatus := runProgramCPython(t, python, file)
			gotOut, gotErr, gotStatus := runProgramOrochi(file)
			same := gotOut == wantOut && gotErr == wantErr && gotStatus == wantStatus
			if reason, ok := programDifferences[name]; ok {
				if same {
					t.Errorf("%s now runs as in CPython; remove it from programDifferences (%s)", name, reason)
				}
				return
			}
			if gotStatus != wantStatus {
				t.Errorf("exit status %d, want %d", gotStatus, wantStatus)
			}
			if gotOut != wantOut {
				t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
			}
			if gotErr != wantErr {
				t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
			}
		})
	}
}

// TestComparisonFastPathsSameAsCPython compares with CPython the direct
// small-int and exact-float comparisons of the comparison instructions:
// ordinary and fused-branch forms, exact large int and str comparisons that
// still take the exact-type slow path, int and float subclasses (including
// the reflected-operation rule), non-bool comparison results and their
// truth conversion, exceptions, and unsupported operand errors.
func TestComparisonFastPathsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import traceback

def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        tb = traceback.extract_tb(e.__traceback__)[-1]
        print(label, type(e).__name__, e, tb.lineno, tb.colno, tb.end_colno)

def ops(a, b):
    return (a < b, a <= b, a == b, a != b, a > b, a >= b)

def branches(a, b):
    out = []
    if a < b: out.append('lt')
    if a <= b: out.append('le')
    if a == b: out.append('eq')
    if a != b: out.append('ne')
    if a > b: out.append('gt')
    if a >= b: out.append('ge')
    return out

ints = [(-3, -3), (-3, 2), (2, -3), (0, 0), (2**63 - 1, 2**63 - 1),
        (2**63, 2**63), (-2**63, 2**63), (2**100, 2**100 + 1)]
for a, b in ints:
    show(('ops', repr(a), repr(b)), lambda a=a, b=b: ops(a, b))
    show(('branches', repr(a), repr(b)), lambda a=a, b=b: branches(a, b))

floats = [(0.0, -0.0), (1.5, 2.5), (float('nan'), float('nan')),
          (float('nan'), 1.0), (float('inf'), 1e100), (-float('inf'), 0.0)]
for a, b in floats:
    show(('float-ops', repr(a), repr(b)), lambda a=a, b=b: ops(a, b))
    show(('float-branches', repr(a), repr(b)), lambda a=a, b=b: branches(a, b))

mixed = [(1, 1.0), (2**100, 1.0), (1.0, 2**100), (float('nan'), 2**100),
         (2**100, float('nan'))]
for a, b in mixed:
    show(('mixed', repr(a), repr(b)), lambda a=a, b=b: ops(a, b))

for a, b in [('a', 'b'), ('a', 'a'), ((1, 2), (1, 3)), ([1], [2]), ({}, {})]:
    show(('exact', repr(a), repr(b)), lambda a=a, b=b: ops(a, b))

class Booly:
    def __init__(self, value, name):
        self.value = value
        self.name = name
    def __bool__(self):
        print('bool', self.name)
        if self.name == 'raise':
            raise ValueError('bool broke')
        return self.value
    def __repr__(self):
        return 'Booly(%r, %r)' % (self.value, self.name)

class I(int):
    def __lt__(self, other): print('I lt', int(self), other); return Booly(True, 'lt')
    def __le__(self, other): print('I le', int(self), other); return Booly(False, 'le')
    def __eq__(self, other): print('I eq', int(self), other); return Booly(True, 'eq')
    def __ne__(self, other): print('I ne', int(self), other); return Booly(False, 'ne')
    def __gt__(self, other): print('I gt', int(self), other); return Booly(True, 'gt')
    def __ge__(self, other): print('I ge', int(self), other); return Booly(False, 'ge')
    __hash__ = int.__hash__

class F(float):
    def __lt__(self, other): print('F lt', float(self), other); return Booly(True, 'flt')
    def __le__(self, other): print('F le', float(self), other); return Booly(False, 'fle')
    def __eq__(self, other): print('F eq', float(self), other); return Booly(True, 'feq')
    def __ne__(self, other): print('F ne', float(self), other); return Booly(False, 'fne')
    def __gt__(self, other): print('F gt', float(self), other); return Booly(True, 'fgt')
    def __ge__(self, other): print('F ge', float(self), other); return Booly(False, 'fge')

for x, y in [(I(1), 2), (1, I(2)), (I(1), I(2)), (F(1.5), 2.5), (1.5, F(2.5))]:
    show(('subclass ops', type(x).__name__, type(y).__name__), lambda x=x, y=y: ops(x, y))
    show(('subclass branches', type(x).__name__, type(y).__name__), lambda x=x, y=y: branches(x, y))

class Raises:
    def __lt__(self, other): raise RuntimeError('lt broke')

class BoolRaises:
    def __lt__(self, other): return Booly(True, 'raise')

show('comparison raises', lambda: 1 < Raises())
show('comparison raises left', lambda: Raises() < 1)
show('bool raises', lambda: branches(1, BoolRaises()))

for expr in ["1 < 'a'", "'a' < 1", "1.5 < 'a'", "[] < 1"]:
    show(('error', expr), lambda expr=expr: eval(expr))

def chained(x):
    return 0 < x < 3, 3 > x > 0, x < 2 < x

show('chained', lambda: (chained(1), chained(2), chained(4)))
`)
}

// TestCallLenFastPathSameAsCPython covers the direct exact-container
// length lookup of CALL_LEN, including exact-type results, subclasses and
// overrides that must leave the fast path, shadowing of the len name, and
// the error shapes owned by the generic call protocol.
func TestCallLenFastPathSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__, e)

out = []
for i in range(5):
    out.append((len([1, 2]), len((1, 2, 3)), len('abcd'), len({'a': 1})))
print('exact', out)

class PlainList(list):
    pass

class LenList(list):
    def __len__(self):
        print('LenList len')
        return 99

class LenTuple(tuple):
    def __len__(self):
        print('LenTuple len')
        return 98

class LenStr(str):
    def __len__(self):
        print('LenStr len')
        return 97

class LenDict(dict):
    def __len__(self):
        print('LenDict len')
        return 96

for obj in [PlainList([1, 2, 3]), LenList([1, 2, 3]), LenTuple((1, 2)), LenStr('xy'), LenDict(a=1)]:
    show(('len', type(obj).__name__), lambda obj=obj: len(obj))

real_len = len
def fake_len(x):
    print('fake len')
    return 42

len = fake_len
print('shadowed', len([1, 2, 3]))
len = real_len
print('restored', len([1, 2, 3]))

show('no args', lambda: len())
show('two args', lambda: len([], []))
show('kwarg', lambda: len(x=[]))
show('object', lambda: len(object()))

class Negative:
    def __len__(self):
        return -1

class Huge:
    def __len__(self):
        return 2**70

class NonInt:
    def __len__(self):
        return '4'

for cls in [Negative, Huge, NonInt]:
    show(('bad len', cls.__name__), lambda cls=cls: len(cls()))
`)
}

func TestFrameLifetimePoppedFrames(t *testing.T) {
	checkSameAsCPython(t, `import sys, gc, weakref

sys.setrecursionlimit(8000)

class C: pass

def basic():
    def make():
        o = C()
        return weakref.ref(o)
    r = make()
    def check():
        gc.collect()
        return r()
    return check()
print('basic', basic())

def function_object():
    def make():
        def inner():
            pass
        return weakref.ref(inner)
    r = make()
    gc.collect()
    return r()
print('function', function_object())

holder = []
class InitC:
    def __init__(self):
        holder.append(weakref.ref(self))
def init_object():
    holder.clear()
    InitC()
    gc.collect()
    return holder[0]()
print('init', init_object())

def deep_object():
    def deep(n):
        if n == 0:
            return weakref.ref(C())
        return deep(n - 1)
    r = deep(5000)
    gc.collect()
    return r()
print('deep', deep_object())

def closure_object():
    def make():
        o = C()
        r = weakref.ref(o)
        def inner():
            return o
        return r
    r = make()
    gc.collect()
    return r()
print('closure-local', closure_object())

def closure_function():
    def make():
        o = C()
        def inner():
            return o
        return weakref.ref(inner)
    r = make()
    gc.collect()
    return r()
print('closure-function', closure_function())
`)
}

func TestFrameLifetimeSuspendedFrames(t *testing.T) {
	checkSameAsCPython(t, `import asyncio, gc, weakref

class C: pass
holder = []

def generator_dead_temp():
    def gen():
        holder.append(weakref.ref(C()))
        yield
    holder.clear()
    g = gen()
    next(g)
    gc.collect()
    answer = holder[0]()
    g.close()
    return answer
print('generator-dead-temp', generator_dead_temp())

def generator_live_local():
    def gen():
        o = C()
        holder.append(weakref.ref(o))
        yield
    holder.clear()
    g = gen()
    next(g)
    gc.collect()
    alive = holder[0]() is not None
    g.close()
    return alive
print('generator-live-local', generator_live_local())

class Awaitable:
    def __await__(self):
        yield

def coroutine_dead_temp():
    async def co():
        holder.append(weakref.ref(C()))
        await Awaitable()
    holder.clear()
    c = co()
    c.send(None)
    gc.collect()
    answer = holder[0]()
    c.close()
    return answer
print('coroutine-dead-temp', coroutine_dead_temp())

async def asyncgen_dead_temp():
    async def agen():
        holder.append(weakref.ref(C()))
        yield
    holder.clear()
    ag = agen()
    await ag.__anext__()
    gc.collect()
    answer = holder[0]()
    await ag.aclose()
    return answer
print('asyncgen-dead-temp', asyncio.run(asyncgen_dead_temp()))

class InitC:
    def __init__(self):
        holder.append(weakref.ref(self))

def yielded_input():
    def gen():
        yield InitC()
    holder.clear()
    g = gen()
    next(g)
    gc.collect()
    answer = holder[0]()
    g.close()
    return answer
print('yielded-input', yielded_input())

def suspension_temp():
    def gen():
        result = [InitC(), (yield)]
        return result
    holder.clear()
    g = gen()
    next(g)
    gc.collect()
    before = holder[0]() is not None
    try:
        g.send(2)
    except StopIteration as e:
        value = e.value
    else:
        value = 'missing'
    del value
    gc.collect()
    after = holder[0]()
    return before, after
print('suspension-temp', suspension_temp())
`)
}

func TestFrameLifetimeThreads(t *testing.T) {
	checkSameAsCPython(t, `import gc, threading, weakref

class C: pass
holder = []
started = threading.Event()
release = threading.Event()

def worker():
    holder.append(weakref.ref(C()))
    started.set()
    release.wait()

t = threading.Thread(target=worker)
t.start()
started.wait()
gc.collect()
print('thread-dead-temp', holder[0]())
release.set()
t.join()
`)
}

func TestFrameLifetimeIntrospection(t *testing.T) {
	checkSameAsCPython(t, `import sys, gc, weakref

class C: pass
holder = []

def getframe_lifetime():
    def make():
        o = C()
        holder.append(weakref.ref(o))
        return sys._getframe()
    holder.clear()
    f = make()
    gc.collect()
    before = holder[0]() is not None
    names = sorted(f.f_locals)
    f.clear()
    gc.collect()
    after = holder[0]()
    return before, names, after
print('getframe', getframe_lifetime())

def frame_clear_executing():
    try:
        sys._getframe().clear()
    except BaseException as e:
        return type(e).__name__, str(e)
    return 'no error'
print('frame-clear-executing', frame_clear_executing())

def traceback_lifetime():
    def raiseit():
        o = C()
        holder.append(weakref.ref(o))
        raise ValueError('traceback test')
    def capture():
        try:
            raiseit()
        except ValueError as e:
            return e.__traceback__
    holder.clear()
    tb = capture()
    gc.collect()
    before = holder[0]() is not None
    tb = None
    gc.collect()
    after = holder[0]()
    return before, after
print('traceback', traceback_lifetime())
`)
}

// runProgramCPython runs file with CPython and returns its standard
// output, standard error and exit status.
func runProgramCPython(t *testing.T, python, file string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(python, "-P", "-s", "-B", file)
	cmd.Env = cpytest.Env()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	status := 0
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("python3: %v", err)
		}
		status = exitErr.ExitCode()
	}
	return stdout.String(), stderr.String(), status
}

// runProgramOrochi runs file with orochi as the orochi command does and
// returns its standard output, standard error and exit status.
func runProgramOrochi(file string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	status := Py_BytesMain([]string{"orochi", "-P", "-s", "-B", file}, strings.NewReader(""), &stdout, &stderr)
	return stdout.String(), stderr.String(), processExitStatus(status)
}

// processExitStatus is the exit status that a process exiting with status
// reports, as exit() truncates it: its low 8 bits on Unix, the whole
// 32-bit value on Windows.
func processExitStatus(status int) int {
	if runtime.GOOS == "windows" {
		return int(uint32(status))
	}
	return status & 0xff
}

// runOrochi runs the Python source src in-process as `orochi -P -s -B -c
// src` does, with an empty standard input, and returns its standard output,
// standard error and exit status. Compare with runCPythonFull.
func runOrochi(src string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	status := Py_BytesMain([]string{"orochi", "-P", "-s", "-B", "-c", src}, strings.NewReader(""), &stdout, &stderr)
	return stdout.String(), stderr.String(), processExitStatus(status)
}

// runCPythonFull runs the Python source src with CPython 3.14 as
// `python3 -P -s -B -c src` and returns its standard output, standard error
// and exit status.
func runCPythonFull(t testing.TB, src string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(cpython(t), "-P", "-s", "-B", "-c", src)
	cmd.Env = cpytest.Env()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	status := 0
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if !errors.As(err, &exitErr) {
			t.Fatalf("python3: %v", err)
		}
		status = exitErr.ExitCode()
	}
	return stdout.String(), stderr.String(), status
}

// checkSameAsCPython runs src with orochi and with CPython and fails the
// test when their standard output, standard error or exit status differ.
func checkSameAsCPython(t *testing.T, src string) {
	t.Helper()
	wantOut, wantErr, wantStatus := runCPythonFull(t, src)
	gotOut, gotErr, gotStatus := runOrochi(src)
	if gotStatus != wantStatus {
		t.Errorf("exit status %d, want %d", gotStatus, wantStatus)
	}
	if gotOut != wantOut {
		t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
	}
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
	}
}

// lineDiff shows the first lines where got and want differ.
func lineDiff(got, want string) string {
	g := strings.Split(got, "\n")
	w := strings.Split(want, "\n")
	var b strings.Builder
	shown := 0
	for i := 0; i < len(g) || i < len(w); i++ {
		var gl, wl string
		if i < len(g) {
			gl = g[i]
		}
		if i < len(w) {
			wl = w[i]
		}
		if gl == wl {
			continue
		}
		b.WriteString("line ")
		b.WriteString(strconv.Itoa(i + 1))
		b.WriteString(":\n  got:  ")
		b.WriteString(gl)
		b.WriteString("\n  want: ")
		b.WriteString(wl)
		b.WriteString("\n")
		if shown++; shown == 10 {
			b.WriteString("...\n")
			break
		}
	}
	return b.String()
}
