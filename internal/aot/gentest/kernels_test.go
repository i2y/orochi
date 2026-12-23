package gentest_test

// The tests of the hand-written kernels of internal/vm/aot_test.go, run on
// the Go that Generate writes for their module, aotmod (the corpus's
// gen/aotmod.py is aotModuleSource).

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/internal/aot/gentest"
	"github.com/i2y/orochi/internal/aot/gentest/compiled"
)

// TestKernelResults checks that the compiled functions return the
// interpreter's results, bit for bit, on random arguments, int64's bounds
// and 0 among them, and raise its exceptions: the int overflow of a
// compiled + gives the interpreter's int, a division by zero its
// ZeroDivisionError, deep recursion its RecursionError.
func TestKernelResults(t *testing.T) {
	out, c := kernelCompare(t, `
import math, random, struct

M = 2**63 - 1
m = -2**63

def fmt(r):
    if isinstance(r, float):
        return 'float ' + struct.pack('<d', r).hex()
    return type(r).__name__ + ' ' + repr(r)

def result(call):
    try:
        return fmt(call())
    except Exception as e:
        return 'raises %s %s' % (type(e).__name__, e)

# Each call is made at a call site of its own (CALL_PY_AOT), in the lambda
# that show is given, and by map (_PyFunction_Vectorcall).
def show(name, args, call):
    f = getattr(aotmod, name)
    print(name, args, result(call), result(lambda: next(map(f, *[[a] for a in args]))))

def direct():
    print(fmt(aotmod.fib(20)), fmt(aotmod.floop(1000)), fmt(aotmod.idiv(-7, 2)),
          fmt(aotmod.hyp(3.0, 4.0)), fmt(aotmod.iadd(M, 1)), fmt(aotmod.iadd(m, -1)),
          fmt(aotmod.idiv2(m, -1)), fmt(aotmod.rec(100)))
for _ in range(3):
    direct()

rng = random.Random(20261219)
ints = [0, 1, -1, 2, -2, 3, M, m, M - 1, m + 1, 2**31, -2**31, 2**53 + 1, 7, -7]
ints += [rng.randrange(m, M + 1) for _ in range(40)]
ints += [rng.randrange(-100, 101) for _ in range(30)]
for n in [0, 1, 2, 3, 10, 20, 25, -1, -7, m, M]:
    show('fib', (n,), lambda: aotmod.fib(n))
for n in [0, 1, 2, 3, 1000, 12345, -1, m]:
    show('floop', (n,), lambda: aotmod.floop(n))
pairs = [(a, b) for a in ints[:15] for b in ints[:15]]
pairs += [(rng.choice(ints), rng.choice(ints)) for _ in range(300)]
for a, b in pairs:
    show('idiv', (a, b), lambda: aotmod.idiv(a, b))
    show('iadd', (a, b), lambda: aotmod.iadd(a, b))
    show('idiv1', (a, b), lambda: aotmod.idiv1(a, b))
    show('idiv2', (a, b), lambda: aotmod.idiv2(a, b))
floats = [0.0, -0.0, 1.0, -1.0, 3.0, 4.0, 0.5, 1e-310, -1e-310, 5e-324, 1e154, 1.5e154,
          1e308, -1e308, math.inf, -math.inf, math.nan, -math.nan, 2.0**-537, 1e-200]
floats += [rng.uniform(-1e6, 1e6) for _ in range(20)]
floats += [struct.unpack('<d', rng.getrandbits(64).to_bytes(8, 'little'))[0] for _ in range(20)]
for x in floats:
    for y in floats[:24]:
        show('hyp', (x, y), lambda: aotmod.hyp(x, y))
for n in [0, 1, 5, 500, -3, m, M]:
    show('rec', (n,), lambda: aotmod.rec(n))
`)
	aotCheckRan(t, c, aotFibIdx, aotFloopIdx, aotIdivIdx, aotHypIdx, aotIaddIdx, aotIdiv1Idx, aotIdiv2Idx, aotRecIdx)
	if c.stops[aotIaddIdx] == 0 || c.stops[aotIdivIdx] == 0 {
		t.Errorf("no compiled + or // overflowed or divided by zero: %v", c)
	}
	if c.unwinds[aotRecIdx] == 0 {
		t.Errorf("no RecursionError unwound compiled frames: %v", c)
	}
	aotCheckOutput(t, out,
		"int 9223372036854775808 int -9223372036854775809 int 18446744073709551618",
		"iadd (9223372036854775807, 9223372036854775807) int 18446744073709551614 int 18446744073709551614\n",
		"idiv (1, 0) raises ZeroDivisionError",
		"idiv (-9223372036854775808, -1) int 9223372036854775808 int 9223372036854775808\n",
		"fib (9223372036854775807,) raises RecursionError",
		"hyp (3.0, 4.0) float 0000000000001440 float 0000000000001440\n",
	)
}

// TestKernelEntries checks which calls run compiled code: a call site
// (CALL_PY_AOT; the first call in the driver's loop, the next ones in
// evalFast), a call with f(*args) (CALL_FUNCTION_EX) and a call from Go
// (_PyFunction_Vectorcall), and the calls with keywords, whose arguments
// aotBindArgs binds.
func TestKernelEntries(t *testing.T) {
	resetEntryProbes()
	probeDeadline = time.Now().Add(2 * time.Minute)
	_, c := kernelCompare(t, `
import _aotprobe

def site(a, b):
    return aotmod.idiv(a, b)

while True:
    before = _aotprobe.entries('aotmod.idiv')
    site_result = [site(7, i) for i in range(1, 4)]
    after = _aotprobe.entries('aotmod.idiv')
    if _aotprobe.entry_done('site', after - before, 3):
        break
print(site_result)

while True:
    before = _aotprobe.entries('aotmod.idiv')
    map_result = next(map(aotmod.idiv, [7], [2]))
    after = _aotprobe.entries('aotmod.idiv')
    if _aotprobe.entry_done('map idiv', after - before, 1):
        break
print(map_result)

while True:
    before = _aotprobe.entries('aotmod.idiv')
    unpack_result = aotmod.idiv(*(7, 2))
    after = _aotprobe.entries('aotmod.idiv')
    if _aotprobe.entry_done('unpack', after - before, 1):
        break
print(unpack_result)

while True:
    before = _aotprobe.entries('aotmod.idiv')
    keyword_result = aotmod.idiv(7, b=2), aotmod.idiv(a=7, b=2)
    after = _aotprobe.entries('aotmod.idiv')
    if _aotprobe.entry_done('keywords', after - before, 2):
        break
print(keyword_result)

while True:
    before = _aotprobe.entries('aotmod.iadd')
    map_iadd_result = list(map(aotmod.iadd, [1, 2, 3], [4, 5, 6]))
    after = _aotprobe.entries('aotmod.iadd')
    if _aotprobe.entry_done('map iadd', after - before, 3):
        break
print(map_iadd_result)
`)
	check := func(name string, want int64) {
		t.Helper()
		r := entryProbes[name]
		if r == nil {
			t.Errorf("%s made no attempt", name)
			return
		}
		if r.count != want || !r.ok {
			t.Errorf("%s entered compiled code %d times in its last attempt (%d attempts), want %d; counts: %v", name, r.count, r.attempts, want, c)
		}
	}
	check("site", 3)
	check("map idiv", 1)
	check("unpack", 1)
	check("keywords", 2)
	check("map iadd", 3)
}

// TestKernelTraceback checks that an error in compiled code, at one compiled
// call and at two compiled calls deep, has the interpreter's exception and
// formatted traceback.
func TestKernelTraceback(t *testing.T) {
	out, c := kernelCompare(t, `
import traceback

def tb(call):
    try:
        call()
    except BaseException as e:
        print(''.join(traceback.format_exception(e)), end='')
    print('--')

def caller(a, b):
    return aotmod.idiv2(a, b)

for _ in range(2):
    tb(lambda: aotmod.idiv(1, 0))
    tb(lambda: aotmod.idiv1(1, 0))
    tb(lambda: aotmod.idiv2(1, 0))
    tb(lambda: caller(5, 0))
    tb(lambda: next(map(aotmod.idiv2, [1], [0])))
    tb(lambda: aotmod.idiv(2**70, 0))
    tb(lambda: aotmod.hyp(3.0, 'x'))
`)
	aotCheckRan(t, c, aotIdivIdx, aotIdiv1Idx, aotIdiv2Idx)
	if c.unwinds[aotIdiv1Idx] == 0 || c.unwinds[aotIdiv2Idx] == 0 {
		t.Errorf("the error did not unwind the compiled callers: %v", c)
	}
	aotCheckOutput(t, out, `<dir>/aotmod.py", line 16, in idiv`, `<dir>/aotmod.py", line 28, in idiv1`, `<dir>/aotmod.py", line 32, in idiv2`)
}

// TestKernelRecursion checks that compiled code reaches the interpreter's
// recursion limits at the same depth, with the same RecursionError: the
// Python one, and the C one of calls from Go and of a builtin; and that it
// runs recursion as deep as a raised limit allows.
func TestKernelRecursion(t *testing.T) {
	_, c := kernelCompare(t, `
import sys, traceback

def depth(f):
    n = 0
    while True:
        try:
            f(n)
        except RecursionError:
            return n
        n += 1

def nested(n):
    return aotmod.rec(n)

sys.setrecursionlimit(80)
print('rec', depth(aotmod.rec))
print('nested', depth(nested))
print('map', depth(lambda n: next(map(aotmod.rec, [n]))))
for f, arg in ((aotmod.rec, 1000), (aotmod.fib, 2**63 - 1)):
    try:
        f(arg)
    except RecursionError as e:
        print(''.join(traceback.format_exception(e)), end='')

# The C recursion: each level of g and h is a call from Go (map), at whose
# end is a compiled function, called at a call site and by map.
sys.setrecursionlimit(10**6)
def g(n):
    if n > 0:
        return next(map(g, [n - 1]))
    return aotmod.hyp(3.0, 4.0)
def h(n):
    if n > 0:
        return next(map(h, [n - 1]))
    return next(map(aotmod.idiv, [7], [2]))
for f in (g, h):
    lo, hi = 0, 1
    while True:
        try:
            f(hi)
        except RecursionError:
            break
        lo, hi = hi, hi * 2
    while hi - lo > 1:
        mid = (lo + hi) // 2
        try:
            f(mid)
            lo = mid
        except RecursionError:
            hi = mid
    try:
        f(hi)
    except RecursionError as e:
        print(f.__name__, lo, f(lo), type(e).__name__, e)

sys.setrecursionlimit(20000)
print(aotmod.rec(15000))
`)
	aotCheckRan(t, c, aotRecIdx, aotFibIdx, aotHypIdx, aotIdivIdx)
	if c.stops[aotRecIdx] == 0 || c.unwinds[aotRecIdx] == 0 {
		t.Errorf("the recursion limit did not stop compiled code: %v", c)
	}
}

// TestKernelGuards checks that the calls whose guards fail, and the code
// whose globals change under it, give the interpreter's results.
func TestKernelGuards(t *testing.T) {
	_, c := kernelCompare(t, `
import builtins, math

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, 'raises', type(e).__name__, e)
    else:
        print(label, type(r).__name__, repr(r))

class I(int):
    pass

class F(float):
    pass

show('True', lambda: aotmod.fib(True))
show('False', lambda: aotmod.iadd(False, 1))
show('int subclass', lambda: aotmod.fib(I(10)))
show('big int', lambda: aotmod.idiv(2**70, 3))
show('big int sum', lambda: aotmod.iadd(2**64, 1))
show('float for int', lambda: aotmod.fib(10.0))
show('int for float', lambda: aotmod.hyp(3, 4))
show('float subclass', lambda: aotmod.hyp(F(3.0), 4.0))
show('bool for float', lambda: aotmod.hyp(True, 4.0))
show('str', lambda: aotmod.floop('3'))
show('compiled', lambda: aotmod.fib(15))

real_fib = aotmod.fib
saved = real_fib.__code__
def other(n):
    return -n
real_fib.__code__ = other.__code__
show('fib.__code__ = other.__code__', lambda: real_fib(10))
real_fib.__code__ = saved
show('fib.__code__ = saved', lambda: real_fib(10))
real_fib.__code__ = saved.replace()
show('fib.__code__ = saved.replace()', lambda: real_fib(10))
real_fib.__code__ = saved.replace(co_consts=tuple(
    3 if type(k) is int and k == 2 else k for k in saved.co_consts))
show('fib.__code__ with 3 for 2', lambda: real_fib(10))
real_fib.__code__ = saved

aotmod.fib = lambda n: 100
show('fib rebound', lambda: real_fib(10))
aotmod.fib = aotmod.rec
show('fib is rec', lambda: real_fib(10))
calls = []
def spy(n):
    calls.append(n)
    aotmod.fib = real_fib
    return real_fib(n)
aotmod.fib = spy
show('fib rebound once', lambda: real_fib(12))
print(calls)
del aotmod.fib
show('fib deleted', lambda: real_fib(10))
aotmod.fib = real_fib
show('fib restored', lambda: real_fib(10))

real_sqrt = math.sqrt
math.sqrt = lambda x: -1.0
show('math.sqrt rebound', lambda: aotmod.hyp(3.0, 4.0))
math.sqrt = real_sqrt
show('math.sqrt restored', lambda: aotmod.hyp(3.0, 4.0))
class FakeMath:
    @staticmethod
    def sqrt(x):
        return 'fake'
aotmod.math = FakeMath
show('math rebound', lambda: aotmod.hyp(3.0, 4.0))
aotmod.math = math
show('math restored', lambda: aotmod.hyp(3.0, 4.0))

aotmod.range = lambda n: [10, 20]
show('range shadowed', lambda: aotmod.floop(5))
del aotmod.range
show('range unshadowed', lambda: aotmod.floop(5))
real_range = builtins.range
builtins.range = lambda n: [1, 2, 3]
show('builtins.range rebound', lambda: aotmod.floop(5))
builtins.range = real_range
show('builtins.range restored', lambda: aotmod.floop(5))

real_idiv = aotmod.idiv
del aotmod.idiv
show('idiv deleted', lambda: aotmod.idiv2(7, 2))
aotmod.idiv = real_idiv
show('idiv restored', lambda: aotmod.idiv2(7, 2))
`)
	aotCheckRan(t, c, aotFibIdx, aotFloopIdx, aotHypIdx, aotIdiv2Idx, aotRecIdx)
}

// TestKernelMonitoring checks that the interpreter runs the functions while
// sys.settrace or sys.monitoring is on, with the same events, and that
// compiled code whose callee turns monitoring on goes on in the
// interpreter.
//
// The programs record the events of their own code and of aotmod's (ours):
// the callbacks that a collection of Go's runs, such as the callback of the
// weak reference to a module lock of importlib._bootstrap, run when the
// collector chooses, which differs between the runs (CPython runs it when
// the lock's last reference goes).
func TestKernelMonitoring(t *testing.T) {
	_, c := kernelCompare(t, `
import sys

def ours(code):
    return code.co_filename in ('<string>', aotmod.__file__)

def name(x):
    if isinstance(x, (int, float, str)) or x is None:
        return x
    return getattr(x, '__name__', type(x).__name__)

def calls():
    aotmod.fib(4)
    aotmod.floop(3)
    aotmod.hyp(3.0, 4.0)
    aotmod.idiv2(7, 2)
    next(map(aotmod.iadd, [1], [2]))
    try:
        aotmod.idiv2(1, 0)
    except ZeroDivisionError:
        pass

events = []
def tracer(frame, event, arg):
    if ours(frame.f_code):
        events.append((event, frame.f_code.co_name, frame.f_lineno, name(arg)))
    return tracer
sys.settrace(tracer)
calls()
sys.settrace(None)
for e in events:
    print(e)

mon = sys.monitoring
TOOL = 2
mon.use_tool_id(TOOL, 'aot')
E = mon.events
evs = []
def callback(label):
    def f(code, *args):
        if ours(code):
            evs.append((label, code.co_name) + tuple(name(a) for a in args))
    return f
for event, label in ((E.PY_START, 'PY_START'), (E.PY_RETURN, 'PY_RETURN'), (E.LINE, 'LINE'),
                     (E.CALL, 'CALL'), (E.RAISE, 'RAISE'), (E.PY_UNWIND, 'PY_UNWIND'),
                     (E.JUMP, 'JUMP'), (E.BRANCH_LEFT, 'BRANCH_LEFT'), (E.BRANCH_RIGHT, 'BRANCH_RIGHT')):
    mon.register_callback(TOOL, event, callback(label))
ALL = (E.PY_START | E.PY_RETURN | E.LINE | E.CALL | E.RAISE | E.PY_UNWIND | E.JUMP |
       E.BRANCH_LEFT | E.BRANCH_RIGHT)
mon.set_events(TOOL, ALL)
calls()
mon.set_events(TOOL, 0)
for e in evs:
    print(e)
mon.free_tool_id(TOOL)
`)
	if !c.zero() {
		t.Errorf("compiled code ran while monitoring was on: %v", c)
	}

	_, c = kernelCompare(t, `
import sys

def ours(code):
    return code.co_filename in ('<string>', aotmod.__file__)

mon = sys.monitoring
TOOL = 2
mon.use_tool_id(TOOL, 'aot')
E = mon.events
evs = []
def callback(label):
    def f(code, *args):
        if ours(code):
            evs.append((label, code.co_name, args[0]))
    return f
EVENTS = (('PY_START', E.PY_START), ('PY_RETURN', E.PY_RETURN), ('LINE', E.LINE),
          ('RAISE', E.RAISE), ('PY_UNWIND', E.PY_UNWIND), ('PY_THROW', E.PY_THROW),
          ('RERAISE', E.RERAISE), ('EXCEPTION_HANDLED', E.EXCEPTION_HANDLED))
ALL = 0
for label, event in EVENTS:
    mon.register_callback(TOOL, event, callback(label))
    ALL |= event

# idiv2 and idiv1 are compiled; idiv1 calls turn_on, which is not, and
# which turns monitoring on: idiv1 and idiv2 go on in the interpreter, with
# their events, also when turn_on raises.
real_idiv = aotmod.idiv
def turn_on(a, b):
    mon.set_events(TOOL, ALL)
    return a // b
aotmod.idiv = turn_on
print(aotmod.idiv2(7, 2))
mon.set_events(TOOL, 0)
try:
    aotmod.idiv2(7, 0)
except ZeroDivisionError as e:
    print('raises', e)
mon.set_events(TOOL, 0)
aotmod.idiv = real_idiv
for e in evs:
    print(e)
mon.free_tool_id(TOOL)
`)
	aotCheckRan(t, c, aotIdiv2Idx, aotIdiv1Idx)
	if c.stops[aotIdiv2Idx] == 0 || c.unwinds[aotIdiv2Idx] == 0 {
		t.Errorf("compiled idiv2 did not stop, or did not unwind, when monitoring came on: %v", c)
	}
}

// TestKernelSignals checks a signal that comes during a compiled loop: the
// compiled code runs the handler itself, in the frame that the interpreter
// gives it, and goes on, and the result is the interpreter's.
func TestKernelSignals(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no SIGUSR1 or setitimer on Windows")
	}
	const handler = `
import os, signal, sys, threading, time

got = []
seen = []
rearm = None
def handler(sig, frame):
    # The frame that the signal finds can be that of a callback that a
    # collection of Go's runs on top of floop's, such as the callback of the
    # weak reference to a module lock of importlib._bootstrap: the handler
    # looks at the frame below it.
    while frame.f_code.co_name not in ('floop', '<module>') and frame.f_back is not None:
        frame = frame.f_back
    if seen or frame.f_code.co_name != 'floop' or 'i' not in frame.f_locals:
        # A signal that comes before floop's loop runs: the signals come
        # again until one comes while it runs. Or one after the signal
        # that the handler takes, which can come while the handler runs.
        if not seen and rearm is not None:
            rearm()
        return
    seen.append(sig)
    loc = frame.f_locals
    info = [frame.f_code.co_name, frame.f_lineno, sorted(loc)]
    if frame.f_code.co_name == 'floop':
        i, s = loc.get('i'), loc.get('s')
        t = 0.0
        if i is not None:
            for k in range(i + 1):
                t += k * 0.5
        info.append(s == t)
    b = frame.f_back
    info.append((b.f_code.co_name, b.f_lineno) if b is not None else None)
    got.append(info)
`
	// The loops call floop until the handler has run, should the signal
	// come late. The handler takes one signal, the first that comes while
	// floop's loop runs, and the signals come again until it has one: on a
	// loaded CI runner, the first came before the main thread had reached
	// the loop.
	for _, test := range []struct{ name, prog string }{
		{"kill from a thread", handler + `
signal.signal(signal.SIGUSR1, handler)
sys.setswitchinterval(1e-4)
def send():
    while not seen:
        time.sleep(0.001)
        os.kill(os.getpid(), signal.SIGUSR1)
th = threading.Thread(target=send, daemon=True)
th.start()
while not got:
    r = aotmod.floop(10**7)
th.join()
print(r.hex(), got)
`},
		{"raise_signal from a thread", handler + `
signal.signal(signal.SIGUSR1, handler)
sys.setswitchinterval(1e-4)
def send():
    while not seen:
        time.sleep(0.001)
        signal.raise_signal(signal.SIGUSR1)
th = threading.Thread(target=send, daemon=True)
th.start()
while not got:
    r = aotmod.floop(10**7)
th.join()
print(r.hex(), got)
`},
		// No other thread asks for the GIL: the signal comes while the
		// compiled loop runs.
		{"timer", handler + `
signal.signal(signal.SIGALRM, handler)
rearm = lambda: signal.setitimer(signal.ITIMER_REAL, 0.001)
rearm()
try:
    while not got:
        r = aotmod.floop(10**7)
finally:
    signal.setitimer(signal.ITIMER_REAL, 0)
print(r.hex(), got)
`},
	} {
		t.Run(test.name, func(t *testing.T) {
			out, c := kernelCompare(t, test.prog)
			aotCheckRan(t, c, aotFloopIdx)
			var pending int64
			for _, n := range c.pendingAt[aotFloopIdx] {
				pending += n
			}
			if pending == 0 || c.stops[aotFloopIdx] != 0 {
				t.Errorf("the compiled loop did no pending work, or stopped: %v", c)
			}
			aotCheckOutput(t, out, "[['floop', 11, ['i', 'n', 's'], True, ('<module>',")
		})
	}
}

// TestKernelGoAPI checks that the cancellation and the step budget of the Go
// API stop a compiled loop as they stop an interpreted one: the compiled
// loop raises the KeyboardInterrupt of the cancellation at its back edge,
// and under a budget the interpreter runs the function.
func TestKernelGoAPI(t *testing.T) {
	compiledDir, interpretedDir := testDirs(t)
	lib, err := filepath.Abs(filepath.Join(gentest.LibDir))
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		cancelled, budget string
		steps             int64
		counts            counts
	}
	run := func(dir string, isCompiled bool) result {
		var out bytes.Buffer
		it, err := orochi.New(orochi.Options{
			Stdin:  strings.NewReader(""),
			Stdout: &out,
			Stderr: &out,
			Path:   []string{lib, dir},
		})
		if err != nil {
			t.Fatal(err)
		}
		exception := func(err error, cause error) string {
			t.Helper()
			var exc *orochi.Exception
			if !errors.Is(err, cause) || !errors.As(err, &exc) || exc.Type != "KeyboardInterrupt" {
				t.Fatalf("Run returned %v, want a KeyboardInterrupt that wraps %v\n%s", err, cause, out.String())
			}
			return strings.ReplaceAll(exc.Traceback, dir, "<dir>")
		}
		// The callbacks of importlib for the locks of the imported modules run
		// when a collection finds these: here, and not in the loops, where an
		// interrupt could come in one of them and their steps would count.
		collect := func(src string) {
			t.Helper()
			if err := it.Exec(context.Background(), src+"import gc\ngc.collect()\n"); err != nil {
				t.Fatalf("%s: %v\n%s", src, err, out.String())
			}
		}
		collect("import aotmod\n")
		var r result
		compiled.Reset()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		err = it.Run(ctx, func(th *orochi.Thread) error {
			go func() {
				// The compiled loop runs once floop has been entered.
				for deadline := time.Now().Add(30 * time.Second); isCompiled && compiled.Entries(aotFloopIdx) == 0 && time.Now().Before(deadline); {
					time.Sleep(time.Millisecond)
				}
				time.Sleep(20 * time.Millisecond)
				cancel()
			}()
			return th.Exec("aotmod.floop(10**12)\n")
		})
		r.cancelled = exception(err, context.Canceled)
		collect("") // the text of the exception imported modules
		err = it.Run(context.Background(), func(th *orochi.Thread) error {
			th.SetMaxSteps(10_000)
			err := th.Exec("aotmod.floop(10**9)\n")
			r.steps = th.Steps()
			return err
		})
		r.budget = exception(err, orochi.ErrMaxSteps)
		r.counts = snapshot()
		if err := it.Close(); err != nil {
			t.Fatal(err)
		}
		return r
	}
	want := run(interpretedDir, false)
	if !want.counts.zero() {
		t.Errorf("compiled code ran for the interpreted module: %v", want.counts)
	}
	got := run(compiledDir, true)
	if got.cancelled != want.cancelled {
		t.Errorf("the traceback of the cancelled compiled loop is\n%s\nwant\n%s", got.cancelled, want.cancelled)
	}
	if got.budget != want.budget || got.steps != want.steps {
		t.Errorf("the budget stopped the compiled loop after %d steps with\n%s\nwant %d steps with\n%s", got.steps, got.budget, want.steps, want.budget)
	}
	if !strings.Contains(got.cancelled, `aotmod.py", line 11, in floop`) {
		t.Errorf("the interrupt is not in the loop:\n%s", got.cancelled)
	}
	// The compiled loop did the pending work of the cancellation and
	// unwound its frame with the KeyboardInterrupt; under the budget the
	// interpreter runs floop.
	if n := got.counts; n.entries[aotFloopIdx] != 1 || n.stops[aotFloopIdx] != 0 || n.unwinds[aotFloopIdx] != 1 {
		t.Errorf("the compiled loop ran %d times, stopped %d times and unwound %d times, want once, never and once", n.entries[aotFloopIdx], n.stops[aotFloopIdx], n.unwinds[aotFloopIdx])
	}
}

// TestKernelBudgetPlaces checks that a budget stops hot interpreted code that calls
// compiled functions, and what these functions do under a budget, at the step where
// it stops the same program when nothing is compiled.
func TestKernelBudgetPlaces(t *testing.T) {
	compiledDir, interpretedDir := testDirs(t)
	lib, err := filepath.Abs(gentest.LibDir)
	if err != nil {
		t.Fatal(err)
	}
	run := func(dir string) (places []string, c counts) {
		it, err := orochi.New(orochi.Options{Path: []string{lib, dir}, CancelGrace: time.Minute})
		if err != nil {
			t.Fatal(err)
		}
		defer it.Close()
		compiled.Reset()
		if err := it.Exec(context.Background(), `
import aotmod
class C:
    def __init__(self, a): self.a = aotmod.iadd(a, 1)
def items(n):
    for i in range(n): yield aotmod.fib(i)
def turn(i):
    return aotmod.fib(4) + aotmod.floop(5) + aotmod.idiv2(i, 3) + aotmod.rec(3) + C(i).a + sum(items(3))
def run(n):
    global turns
    for turns in range(n): turn(turns)
run(500)
`); err != nil {
			t.Fatal(err)
		}
		c = snapshot()
		for budget := int64(3000); budget < 3120; budget++ {
			var steps int64
			err := it.Run(context.Background(), func(th *orochi.Thread) error {
				th.SetMaxSteps(budget)
				err := th.Exec("run(1000)")
				steps = th.Steps()
				return err
			})
			var exc *orochi.Exception
			if !errors.Is(err, orochi.ErrMaxSteps) || !errors.As(err, &exc) {
				t.Fatalf("a budget of %d: the error is %v", budget, err)
			}
			if err := it.Run(context.Background(), func(th *orochi.Thread) error {
				turns, err := th.Eval("str(turns)")
				if err != nil {
					return err
				}
				text, err := th.Str(turns)
				places = append(places, fmt.Sprintf("%d steps, turn %s\n%s", steps, text, strings.ReplaceAll(exc.Traceback, dir, "<dir>")))
				return err
			}); err != nil {
				t.Fatal(err)
			}
		}
		return places, c
	}
	want, c := run(interpretedDir)
	if !c.zero() {
		t.Errorf("compiled code ran for the interpreted module: %v", c)
	}
	got, c := run(compiledDir)
	aotCheckRan(t, c, aotFibIdx, aotFloopIdx, aotIaddIdx, aotRecIdx)
	inCompiled := 0
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("with a budget of %d:\n%s\nwant\n%s", 3000+i, got[i], want[i])
		}
		if last := want[i][strings.LastIndex(want[i], "File "):]; strings.Contains(last, "aotmod.py") {
			inCompiled++
		}
	}
	if inCompiled < 30 {
		t.Errorf("only %d budgets ended in a function of aotmod", inCompiled)
	}
}
