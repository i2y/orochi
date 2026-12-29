package vm

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// identityPackage is a package with the pattern of the identity map of an object
// mapper: a dict of states that refer weakly to their objects, whose callback
// deletes the entry, as its other functions do.
var identityPackage = map[string]string{
	"idmap/__init__.py": "from .map import Map\nfrom .calls import *\n",
	"idmap/map.py": `
import weakref
class State:
    map = None
    def __init__(self, map, key, obj):
        self.map, self.key = map, key
        self.ref = weakref.ref(obj, self.cleanup)
    def cleanup(self, ref):
        map = self.map
        if map is not None:
            map.discard(self)
class Map:
    def __init__(self):
        self.states = {}
        self.replaced = 0
    def replace(self, key, obj):
        state = State(self, key, obj)
        if key in self.states:
            old = self.states[key]
            self.removed(old)
            self.replaced += 1
        self.states[key] = state
    def removed(self, state):
        for i in range(3):
            pass
        del state.map
    def discard(self, state):
        if self.states.get(state.key) is state:
            del self.states[state.key]
            self.removed(state)
`,
	"idmap/calls.py": `
import weakref
log = []
def called(name):
    def callback(ref): log.append(name)
    return callback
def watch(obj, name): return weakref.ref(obj, called(name))
def inside(f, *args):
    log.append('begin')
    f(*args)
    log.append('end')
def deeper(f, *args): inside(f, *args)
def generate(f):
    f()
    yield 1
class Caller:
    def __init__(self, f): f(); log.append('made')
    def __call__(self, ref): log.append('instance')
    def method(self, *args): log.append('method')
def fails(f): f(); raise ValueError
`,
}

// newWaitTest is newGILTest with the packages of files, relative paths and what
// they hold, on sys.path. queued() in the program collects as Go does by itself:
// what that queues runs at the next check.
func newWaitTest(t *testing.T, files map[string]string) *gilTest {
	t.Helper()
	dir := t.TempDir()
	for name, src := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	g := newGILTest(t)
	queued := &PyMethodDef{MlName: "queued", MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, self Value) Value {
		python_sweep_all_frames(ts)
		collectGoGarbage()
		return Py_None
	})}
	breaker := &PyMethodDef{MlName: "breaker", MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, self Value) Value {
		return PyBool_FromLong(_Py_eval_breaker_bit_is_set(ts, _PY_GC_SCHEDULED_BIT))
	})}
	for name, v := range map[string]Value{
		"queued":   PyCFunction_NewEx(queued, NULL, NULL),
		"breaker":  PyCFunction_NewEx(breaker, NULL, NULL),
		"dir":      PyUnicode_FromString(dir),
		"__name__": PyUnicode_FromString("__main__"),
	} {
		if PyDict_SetItemString(g.ts, g.globals, name, v) < 0 {
			t.Fatal(formatExceptionForPanic(g.ts))
		}
	}
	g.must("import sys, gc, time, functools, threading, weakref\nsys.path.insert(0, dir)\nclass C: pass\n")
	return g
}

// def defines the function name, without arguments, in the test's globals.
func (g *gilTest) def(name string, f func(ts *ThreadState) Value) {
	g.t.Helper()
	def := &PyMethodDef{MlName: name, MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, self Value) Value { return f(ts) })}
	if PyDict_SetItemString(g.ts, g.globals, name, PyCFunction_NewEx(def, NULL, NULL)) < 0 {
		g.t.Fatal(formatExceptionForPanic(g.ts))
	}
}

// must is run for a program that raises nothing.
func (g *gilTest) must(src string) {
	g.t.Helper()
	if err := g.run(g.ts, src); err != "" {
		g.t.Fatal(err)
	}
}

// setWeakrefWaitMax changes the longest wait for a test.
func setWeakrefWaitMax(t *testing.T, d time.Duration) {
	old := weakrefWaitMax
	weakrefWaitMax = d
	t.Cleanup(func() { weakrefWaitMax = old })
}

// TestWeakrefCallbackIdentityMap: the callback of a state does not run between
// the read of the state and its removal.
func TestWeakrefCallbackIdentityMap(t *testing.T) {
	if regcheckBuild {
		t.Skip("a turn is so slow that its objects are gone before the next one")
	}
	g := newWaitTest(t, identityPackage)
	setWeakrefWaitMax(t, time.Hour)
	// A collection starts at every second turn and ends in the middle of it, with
	// the objects of the turn before.
	var collecting sync.WaitGroup
	defer collecting.Wait()
	collect := &PyMethodDef{MlName: "collect", MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, self Value) Value {
		collecting.Wait()
		collecting.Go(runtime.GC)
		return Py_None
	})}
	if PyDict_SetItemString(g.ts, g.globals, "collect", PyCFunction_NewEx(collect, NULL, NULL)) < 0 {
		t.Fatal(formatExceptionForPanic(g.ts))
	}
	g.must(`
from idmap import Map
m = Map()
errors = []
sys.unraisablehook = lambda u: errors.append(repr(u.exc_value))
turns = 0
while (turns < 200 or not m.replaced) and not errors:
    turns += 1
    if turns % 2: collect()
    for key in range(10000):
        try: m.replace(key, C())
        except Exception as e: errors.append(repr(e))
found = '%d errors' % len(errors) + ''.join(' ' + e for e in errors[:3])
some = m.replaced > 0
`)
	if got := reprOf(t, g.ts, g.get("found")); got != "'0 errors'" {
		t.Errorf("%s after %s turns", got, reprOf(t, g.ts, g.get("turns")))
	} else if !Is(g.get("some"), Py_True) {
		t.Error("the map had no state to replace")
	}
}

// TestWeakrefCallbackWaits: when callbacks run, by what is on the stack.
func TestWeakrefCallbackWaits(t *testing.T) {
	for _, tt := range []struct{ name, src, want string }{
		{"a function of the package", `
def f(): r.append(watch(C(), 'a')); queued(); tick()
inside(f)
tick()`, "begin end a"},
		{"the outermost call", `
def f(): r.append(watch(C(), 'a')); queued(); tick()
deeper(inside, f)
tick()`, "begin begin end end a"},
		{"in the order in which they died", `
def f():
    for name in 'abc': r.append(watch(C(), name)); queued(); tick()
inside(f)
tick()`, "begin end a b c"},
		{"before the next call into the package", `
def f(): r.append(watch(C(), 'a')); queued(); tick()
inside(f); inside(id, 1)`, "begin end a begin end"},
		{"an exception", `
def f(): r.append(watch(C(), 'a')); queued(); tick(); log.append('raises')
try: fails(f)
except ValueError: pass
tick()`, "raises a"},
		{"a constructor", `
def f(): r.append(watch(C(), 'a')); queued(); tick()
Caller(f)
tick()`, "made a"},
		{"a frame with a frame object", `
def f(): r.append(watch(C(), 'a')); keep.append(sys._getframe(1)); queued(); tick()
keep = []
inside(f)
tick()`, "begin end a"},
		{"a method, a partial and an instance", `
caller = Caller(int)
log.clear()
def f():
    for cb in caller.method, functools.partial(functools.partial(caller.method, 1), 2), caller:
        r.append(weakref.ref(C(), cb)); queued(); tick()
inside(f)
tick()`, "begin end method method instance"},
		{"a callback of __main__", `
def f(): r.append(weakref.ref(C(), lambda ref: log.append('main'))); queued(); tick()
inside(f)`, "begin main end"},
		{"a callback in Go", `
def f(): r.append(weakref.ref(C(), out.append)); queued(); tick(); log.append(len(out))
out = []
inside(f)`, "begin 1 end"},
		{"a function without the name of a module", `
space = {'log': log}
exec('def cb(ref): log.append("nameless")', space)
space.pop('__name__', None)
def f(): r.append(weakref.ref(C(), space['cb'])); queued(); tick()
inside(f)`, "begin nameless end"},
		{"gc.collect() in the package", `
def f():
    for name in 'ab': r.append(watch(C(), name)); queued(); tick()
    gc.collect()
inside(f)`, "begin a b end"},
		{"the weak reference is dead before", `
def f(): r.append(watch(C(), 'a')); queued(); tick(); log.append(r[0]())
inside(f)
tick()`, "begin None end a"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := newWaitTest(t, identityPackage)
			setWeakrefWaitMax(t, time.Hour)
			g.must("from idmap import *\nfrom idmap.calls import log\nr = []\ndef tick():\n    for i in range(3): pass\n" + tt.src + "\n")
			g.must("got = ' '.join([str(x) for x in log])")
			if got := strings.Trim(reprOf(t, g.ts, g.get("got")), "'"); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
			if weakrefCallsWait(g.ts.interp) || g.ts.interp.gc.weakrefWaits.timer != nil {
				t.Error("something waits at the end")
			}
		})
	}
}

// TestWeakrefCallbackTimer: a callback runs in its package when that stays on
// the stack, or when a generator is its outermost function, and the eval breaker
// is not set meanwhile. It waits for as long as weakrefWaitMax says: for an hour,
// which the program ends, and for 50 ms.
func TestWeakrefCallbackTimer(t *testing.T) {
	g := newWaitTest(t, identityPackage)
	setWeakrefWaitMax(t, time.Hour)
	gcstate := &g.ts.interp.gc
	g.def("expire", func(*ThreadState) Value {
		gcstate.weakrefMu.Lock()
		defer gcstate.weakrefMu.Unlock()
		if gcstate.weakrefWaits.timer != nil {
			gcstate.weakrefWaits.timer.Reset(0)
		}
		return Py_None
	})
	g.must(`
from idmap import *
from idmap.calls import log
r = []
def f():
    r.append(watch(C(), 'a'))
    queued()
    for i in range(3): pass
    early.append((breaker(), log[-1:] == ['a']))
    expire()
    called()
def called():
    end = time.monotonic() + 60
    while log[-1:] != ['a'] and time.monotonic() < end: pass
early = []
inside(f)
for x in generate(f): pass
got = log, early
`)
	if got, want := reprOf(t, g.ts, g.get("got")), "(['begin', 'a', 'end', 'a'], [(False, False), (False, False)])"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	setWeakrefWaitMax(t, 50*time.Millisecond)
	g.must(`
log.clear()
def f():
    r.append(watch(C(), 'a'))
    start = time.monotonic()
    queued()
    called()
    waited.append(time.monotonic() - start)
waited = []
inside(f)
for x in generate(f): pass
got = log, all(t > 0.04 for t in waited)
`)
	if got, want := reprOf(t, g.ts, g.get("got")), "(['begin', 'a', 'end', 'a'], True)"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// TestWeakrefCallbackThreads: a callback waits for the thread that made the weak
// reference, and not for others.
func TestWeakrefCallbackThreads(t *testing.T) {
	for _, tt := range []struct{ name, maker, want string }{
		{"of the thread in the package", "g()", "['begin', 'end', 'a']"},
		{"of the other thread", "pass", "['begin', 'a', 'end']"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := newWaitTest(t, identityPackage)
			setWeakrefWaitMax(t, time.Hour)
			g.must(fmt.Sprintf(`
from idmap import *
from idmap.calls import log
r = []
def g(): r.append(watch(C(), 'a'))
entered, leave = threading.Event(), threading.Event()
def f():
    %s
    entered.set()
    leave.wait()
thread = threading.Thread(target=inside, args=(f,))
thread.start()
entered.wait()
if not r: g()
queued()
for i in range(3): pass
leave.set()
thread.join()
for i in range(3): pass
got = log
`, tt.maker))
			if got := reprOf(t, g.ts, g.get("got")); got != tt.want {
				t.Errorf("got %s, want %s", got, tt.want)
			}
		})
	}
}

// TestWeakrefCallbackCancel: the callbacks that wait when a Run is cancelled do
// not run any more.
func TestWeakrefCallbackCancel(t *testing.T) {
	g := newWaitTest(t, identityPackage)
	setWeakrefWaitMax(t, time.Hour)
	ctx, cancelRun := context.WithCancel(context.Background())
	defer cancelRun()
	PyThreadState_WatchContext(g.ts, ctx, 0)
	c := PyThreadState_Cancellation(g.ts)
	cancel := &PyMethodDef{MlName: "cancel", MlFlags: METH_NOARGS, MlMeth: methNoargs(func(ts *ThreadState, self Value) Value {
		cancelRun()
		return Py_None
	})}
	if PyDict_SetItemString(g.ts, g.globals, "cancel", PyCFunction_NewEx(cancel, NULL, NULL)) < 0 {
		t.Fatal(formatExceptionForPanic(g.ts))
	}
	err := g.run(g.ts, `
from idmap import *
from idmap.calls import log
r = []
def f():
    r.append(watch(C(), 'a'))
    queued()
    for i in range(3): pass
    log.append(r[0]())
    cancel()
    while True: pass
inside(f)
`)
	if !strings.Contains(err, "KeyboardInterrupt") {
		t.Fatalf("the Run ended with %q", err)
	}
	c.Release()
	PyThreadState_UnwatchContext(g.ts)
	PyErr_Clear(g.ts)
	if weakrefCallsWait(g.ts.interp) {
		t.Error("a callback still waits")
	}
	g.must("for i in range(3): pass\ngc.collect()\ngot = log")
	if got := reprOf(t, g.ts, g.get("got")); got != "['begin', None]" {
		t.Errorf("got %s", got)
	}
}

// TestWeakrefCallbackClose: the callbacks that wait at the end of the
// interpreter run before the functions of atexit, as they would have without the
// wait.
func TestWeakrefCallbackClose(t *testing.T) {
	var g *gilTest
	t.Run("run", func(t *testing.T) {
		g = newWaitTest(t, identityPackage)
		setWeakrefWaitMax(t, time.Hour)
		g.must(`
import atexit
from idmap import *
from idmap.calls import log
r = []
atexit.register(lambda: print(log, file=sys.stderr))
def f():
    r.append(watch(C(), 'a'))
    queued()
    for i in range(3): pass
inside(f)
`)
		if !weakrefCallsWait(g.ts.interp) {
			t.Error("the callback does not wait")
		}
	})
	if got := g.stderr.String(); got != "['begin', 'end', 'a']\n" {
		t.Errorf("got %q", got)
	}
}
