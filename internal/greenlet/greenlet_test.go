package greenlet

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// bytecodeCache is a directory that the interpreters of the tests share, so
// that only the first one compiles the standard library.
var bytecodeCache string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "orochi-greenlet-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	bytecodeCache = dir
	status := m.Run()
	os.RemoveAll(dir)
	os.Exit(status)
}

// runPython runs src as __main__ in a new interpreter, which it finalizes, and
// returns what the program writes, with an error when it raises. What it writes
// to sys.stderr goes to stderr.
func runPython(src string, stderr io.Writer) (output string, err error) {
	var out bytes.Buffer
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v\n%s", r, debug.Stack())
		}
		output = out.String()
	}()
	var config vm.PyConfig
	vm.PyConfig_InitIsolatedConfig(&config)
	config.UseHashSeed = 1 // PYTHONHASHSEED=0
	config.Stdin = strings.NewReader("")
	config.Stdout = &out
	config.Stderr = stderr
	config.WriteBytecode = 0
	config.EmbeddedStdlib = stdlib.FS
	config.EmbeddedStdlibCacheDir = bytecodeCache
	ts, status := vm.Py_InitializeFromConfig(&config)
	if vm.PyStatus_Exception(status) {
		return "", fmt.Errorf("start-up: %s: %s", status.Func, status.ErrMsg)
	}
	rc := vm.PyRun_SimpleStringFlags(ts, []byte(src), nil)
	if vm.Py_FinalizeEx(ts) < 0 {
		return "", fmt.Errorf("finalization failed")
	}
	if rc != 0 {
		return "", fmt.Errorf("the program raised")
	}
	return "", nil
}

// checkOutput runs src and compares what it writes.
func checkOutput(t *testing.T, src, want string) {
	t.Helper()
	var stderr bytes.Buffer
	got, err := runPython(src, &stderr)
	if err != nil {
		t.Error(err)
	}
	if stderr.Len() != 0 {
		t.Logf("sys.stderr:\n%s", stderr.Bytes())
	}
	compareLines(t, want, got)
}

// compareLines reports the first lines in which got is not want.
func compareLines(t *testing.T, want, got string) {
	t.Helper()
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	line := func(lines []string, i int) string {
		if i < len(lines) {
			return strconv.Quote(lines[i])
		}
		return "(no line)"
	}
	bad := 0
	for i := 0; i < len(w) || i < len(g); i++ {
		if line(w, i) != line(g, i) {
			if bad++; bad <= 20 {
				t.Errorf("line %d:\n got %s\nwant %s", i+1, line(g, i), line(w, i))
			}
		}
	}
	if bad > 20 {
		t.Errorf("%d lines differ", bad)
	}
}

// waitGoroutines fails the test unless the number of goroutines goes back to
// before.
func waitGoroutines(t *testing.T, before int) {
	t.Helper()
	for start := time.Now(); time.Since(start) < time.Minute; {
		if runtime.NumGoroutine() <= before {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	buf := make([]byte, 1<<20)
	t.Errorf("%d goroutines, %d before:\n%s", runtime.NumGoroutine(), before, buf[:runtime.Stack(buf, true)])
}

// TestPrograms runs the programs of testdata and compares the output of each
// with name.out, which CPython 3.15.3 wrote with greenlet 3.5.6 compiled for it.
// No goroutine stays when the interpreter is finalized.
func TestPrograms(t *testing.T) {
	programs, err := filepath.Glob(filepath.Join("testdata", "*.py"))
	if err != nil || len(programs) == 0 {
		t.Fatal("no programs", err)
	}
	checkOutput(t, "", "") // the goroutine of os/signal stays
	for _, program := range programs {
		t.Run(strings.TrimSuffix(filepath.Base(program), ".py"), func(t *testing.T) {
			want, err := os.ReadFile(strings.TrimSuffix(program, ".py") + ".out")
			if err != nil {
				t.Fatal(err)
			}
			src, err := os.ReadFile(program)
			if err != nil {
				t.Fatal(err)
			}
			before := runtime.NumGoroutine()
			checkOutput(t, string(src), string(want))
			waitGoroutines(t, before)
		})
	}
}

// TestCachesOfWaitingFrames: the functions that a waiting greenlet runs keep
// their inline caches when many others have run since.
func TestCachesOfWaitingFrames(t *testing.T) {
	checkOutput(t, `
import greenlet
main = greenlet.getcurrent()

def inner(x):
    y = main.switch(x) + 1
    return [y, x + y, max(x, y)]

def outer(x):
    r = inner(x)
    return r, len(r), x * 2

g = greenlet.greenlet(outer)
print(g.switch(5))
for i in range(400):
    ns = {}
    exec("def f(a):\n" + "    a = a + 1; a = len([a]); a = max(a, 2)\n" * 5 + "    return a\n", ns)
    ns["f"](i)
print(g.switch(6))
`, "5\n([7, 12, 7], 3, 10)\n")
}

// TestCachesOfWaitingBodies: the body of a module that waits in a greenlet keeps
// its inline caches when the same code runs again, and ends, meanwhile.
func TestCachesOfWaitingBodies(t *testing.T) {
	checkOutput(t, `
import greenlet
main = greenlet.getcurrent()
body = """
class A: n = 1
a = []
for i in range(20):
    a.append(i); b = len(a); c = str(b); d = A.n + b
if waits:
    main.switch(b)
for i in range(20):
    a.append(i); b = len(a); c = str(b); d = A.n + b
print(waits, b, c, d)
"""
for i in range(3):
    code = compile(body, "body", "exec")
    g = greenlet.greenlet(exec)
    print(g.switch(code, {"main": main, "waits": True}))
    exec(code, {"waits": False})
    for j in range(5):
        exec(compile(body + "\nprint(j)" * 9, "another", "exec"), {"waits": False, "j": j})
    g.switch()
`, strings.Repeat("20\nFalse 40 40 41\n"+waitingBodiesOthers()+"True 40 40 41\n", 3))
}

func waitingBodiesOthers() string {
	var b strings.Builder
	for j := range 5 {
		b.WriteString("False 40 40 41\n" + strings.Repeat(strconv.Itoa(j)+"\n", 9))
	}
	return b.String()
}

// TestSweepOfWaitingFrames: what a waiting greenlet does not use any more is not
// kept by the memory of the frames that it has left.
func TestSweepOfWaitingFrames(t *testing.T) {
	checkOutput(t, `
import gc, weakref
import greenlet
main = greenlet.getcurrent()

class Thing: pass

def deep(n, thing):
    if n:
        return deep(n - 1, thing)
    refs.append(weakref.ref(thing))

def body():
    thing = Thing()
    deep(10, thing)
    del thing
    main.switch()

refs = []
gs = [greenlet.greenlet(body) for i in range(5)]
for g in gs:
    g.switch()
gc.collect()
print([r() for r in refs])
`, "[None, None, None, None, None]\n")
}

// TestExportsOfWaitingFrames: a memoryview in a frame of a waiting greenlet is
// found by the look at the frames, without a collection.
func TestExportsOfWaitingFrames(t *testing.T) {
	const src = `
import greenlet
main = greenlet.getcurrent()

def body(data):
    view = memoryview(data)
    main.switch()
    view.release()

data = bytearray(b"abc")
g = greenlet.greenlet(body)
g.switch(data)
failed = 0
for i in range(50):
    try:
        data.append(1)
    except BufferError:
        failed += 1
g.switch()
data.append(1)
print(failed, len(data))
`
	forced := func() uint32 {
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.NumForcedGC
	}
	before := forced()
	checkOutput(t, src, "50 4\n")
	if n := forced() - before; n >= 50 {
		t.Errorf("%d collections for 50 tries", n)
	}
}

// TestDroppedInLoop: greenlets that a loop drops while they wait end while it
// runs, without gc.collect().
func TestDroppedInLoop(t *testing.T) {
	checkOutput(t, `
import greenlet
main = greenlet.getcurrent()
started = ended = most = 0

def body():
    global ended
    try:
        main.switch()
    finally:
        ended += 1

for i in range(20000):
    greenlet.greenlet(body).switch()
    started += 1
    most = max(most, started - ended)
print(most < 15000 or most)
`, "True\n")
}

// TestGreenletThatRefuses: one that catches GreenletExit each time ends too.
func TestGreenletThatRefuses(t *testing.T) {
	before := runtime.NumGoroutine()
	checkOutput(t, `
import gc, greenlet
main = greenlet.getcurrent()

def body():
    while True:
        try:
            main.switch()
        except greenlet.GreenletExit:
            print("refused")

import re, sys, io
g = greenlet.greenlet(body)
g.switch()
del g
err, sys.stderr = sys.stderr, io.StringIO()
gc.collect()
gc.collect()
text, sys.stderr = sys.stderr.getvalue(), err
print(re.sub("0x[0-9a-f]+", "0x", text), end="")
gc.collect()
`, "refused\nGreenletExit did not kill <greenlet.greenlet object at 0x (otid=0x) suspended active started>\n")
	waitGoroutines(t, before)
}

// TestThreadsEndTheirGreenlets: at the end of a thread the greenlets that wait
// get GreenletExit, those that they start then too, and nothing stays.
func TestThreadsEndTheirGreenlets(t *testing.T) {
	before := runtime.NumGoroutine()
	checkOutput(t, `
import threading, greenlet
out = []

def waits(name):
    try:
        greenlet.getcurrent().parent.switch()
    except greenlet.GreenletExit as e:
        out.append("%s: %s" % (name, e))
        if name == "a":
            other = greenlet.greenlet(waits)
            keep.append(other)
            other.switch("started at the end")
    finally:
        out.append(name + " ends")

keep = []
def thread():
    for name in "abc":
        g = greenlet.greenlet(waits)
        g.switch(name)
        keep.append(g)
    def ends_with_error():
        try:
            greenlet.getcurrent().parent.switch()
        finally:
            1 / 0
    g = greenlet.greenlet(ends_with_error)
    g.switch()
    keep.append(g)

import sys
sys.unraisablehook = lambda e: out.append("unraisable %r" % (e.exc_value,))
t = threading.Thread(target=thread)
t.start()
t.join()
print(*out, sep="\n")
print([g.dead for g in keep])
`, `a: Killing the greenlet because its thread ends.
a ends
b: Killing the greenlet because its thread ends.
b ends
c: Killing the greenlet because its thread ends.
c ends
unraisable ZeroDivisionError('division by zero')
[True, True, True, True, True]
`)
	waitGoroutines(t, before)
}

// TestFinalizationRunsNoGreenlets: the greenlets that wait when the interpreter
// is finalized, in its main thread or in a daemon thread, end without running
// their code, and what they hold in a daemon thread is not finalized.
func TestFinalizationRunsNoGreenlets(t *testing.T) {
	before := runtime.NumGoroutine()
	checkOutput(t, `
import atexit, threading, time, greenlet

def waits():
    try:
        greenlet.getcurrent().parent.switch("waits")
    finally:
        print("never")

gs = [greenlet.greenlet(waits) for i in range(3)]
print([g.switch() for g in gs])

class Held:
    def __del__(self):
        print("the thread still holds it")

def daemon():
    held = Held()
    mine = [greenlet.greenlet(waits) for i in range(3)]
    for g in mine:
        g.switch()
    def sleeps():
        ready.set()
        while True:
            time.sleep(0.01)
    greenlet.greenlet(sleeps).switch()

ready = threading.Event()
threading.Thread(target=daemon, daemon=True).start()
ready.wait()
atexit.register(lambda: print("atexit", greenlet.greenlet(lambda: "works").switch()))
class AtEnd:
    def __del__(self):
        try:
            greenlet.getcurrent()
        except RuntimeError as e:
            print(e)
        print("a greenlet in the finalization:", greenlet.greenlet(lambda: "works").switch())
at_end = AtEnd()
`, "['waits', 'waits', 'waits']\natexit works\ngreenlet is being finalized\na greenlet in the finalization: works\n")
	waitGoroutines(t, before)
}

// TestFinalizerSwitches: a __del__ that switches to another greenlet does not
// stop the finalizers of what that drops.
func TestFinalizerSwitches(t *testing.T) {
	checkOutput(t, `
import gc, greenlet
main = greenlet.getcurrent()
out = []

class Switches:
    def __del__(self):
        out.append("del begins")
        out.append(other.switch("from del"))
        out.append("del ends")

class Plain:
    def __init__(self, name): self.name = name
    def __del__(self): out.append("plain " + self.name)

def body(x):
    out.append("body got " + x)
    Plain("in the greenlet")
    gc.collect()
    out.append("back to main")
    main.switch("main")

other = greenlet.greenlet(body)
Switches()
def collects():
    gc.collect()
    out.append("collected")
g = greenlet.greenlet(collects)
print(g.switch())
Plain("in main")
gc.collect()
print(out)
out.clear()
g.switch("to del")
Plain("last")
gc.collect()
print(out, g.dead)
`, "main\n['del begins', 'body got from del', 'plain in the greenlet', 'back to main', 'plain in main']\n"+
		"['to del', 'del ends', 'collected', 'plain last'] True\n")
}

// TestSubinterpreters: each interpreter has greenlets of its own, of which one
// can call code of another interpreter. Those that wait at the end of a call
// into an interpreter end with it. (C's greenlet has one phase of
// initialization, so such an interpreter cannot import it.)
func TestSubinterpreters(t *testing.T) {
	before := runtime.NumGoroutine()
	checkOutput(t, `
import greenlet
from concurrent import interpreters
source = """
import functools, greenlet
print = functools.partial(print, flush=True) # each interpreter has a buffer
def waits(name):
    try:
        greenlet.getcurrent().parent.switch(name)
    finally:
        print(name, "ends", greenlet.getcurrent().parent is main)
main = greenlet.getcurrent()
gs = [greenlet.greenlet(waits) for i in range(2)]
print([g.switch(n) for g, n in zip(gs, "ab")])
"""
exec(source)
def other():
    i = interpreters.create()
    i.exec(source)
    main.switch("in another interpreter")
    i.exec("print([g.dead for g in gs], greenlet.getcurrent() is main)")
    i.close()
    return "closed"
g = greenlet.greenlet(other)
print(g.switch())
print([g.switch() for g in gs])
print(g.switch())
`, `['a', 'b']
['a', 'b']
a ends True
b ends True
in another interpreter
a ends True
b ends True
[None, None]
[True, True] False
closed
`)
	waitGoroutines(t, before)
}

// TestEventsOfGreenlets: the callbacks of two greenlets do not end in the reverse
// order of their begin. A frame that has left its event cannot jump: it is in
// the middle of a call.
func TestEventsOfGreenlets(t *testing.T) {
	checkOutput(t, `
import greenlet, sys
main = greenlet.getcurrent()
frames = {}
used = set()

def trace(frame, event, arg):
    name = frame.f_code.co_name
    if event == "line" and name in ("fa", "fb") and name not in used:
        used.add(name)
        frames[name] = frame
        if name == "fa":
            sys.call_tracing(b.switch, ())
        else:
            a.switch()
    return trace

def fa():
    x = 1
    x = b.switch()
    x = 3
    return x

def fb():
    x = 1
    return x

def run_b():
    print("fb", fb())
    try:
        frames["fa"].f_lineno += 2
    except ValueError as e:
        print("refused:", e)
    return "b ends"

a, b = greenlet.greenlet(fa), greenlet.greenlet(run_b)
b.parent = a
sys.settrace(trace)
print("fa", a.switch())
sys.settrace(None)
`, "fb 1\nrefused: f_lineno can only be set in a trace function\nfa 3\n")
}

// TestChecksOutOfOrder: a greenlet can wait in the handler of a signal, in the check
// of the eval breaker at the end of a call, while the check of another one that began
// before ends. A collection then keeps the result of its call.
func TestChecksOutOfOrder(t *testing.T) {
	checkOutput(t, `
import _thread, gc, signal
from greenlet import getcurrent, greenlet
def handler(sig, frame):
    (other if getcurrent() is main else main).switch()
def run():
    return list(map(_thread.interrupt_main, [signal.SIGINT]))[0], "ended"
main = getcurrent()
signal.signal(signal.SIGINT, handler)
for i in range(3):
    other = greenlet(run)
    first = run() # its handler switches to other, whose handler switches back
    gc.collect()
    print(first, other.switch(), other.dead)
`, strings.Repeat("(None, 'ended') (None, 'ended') True\n", 3))
}

// TestWeakrefCallbackOfWaitingPackage: a callback that waits for the return of
// its package runs also when that is in a greenlet that has switched away, soon
// after or when the greenlet ends.
func TestWeakrefCallbackOfWaitingPackage(t *testing.T) {
	stop, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		for {
			select {
			case <-stop:
				return
			case <-time.After(2 * time.Millisecond):
				runtime.GC()
			}
		}
	}()
	defer func() { close(stop); <-ended }()
	checkOutput(t, `
import greenlet, types
package = types.ModuleType("package")
exec("""
import weakref
log = []
def called(ref): log.append("called")
def inside(f):
    log.append("begin")
    try: f()
    finally: log.append("end")
""", package.__dict__)
log = package.log
main = greenlet.getcurrent()
class C: pass
refs = []
def f():
    o = C()
    gone = []
    refs[:] = package.weakref.ref(o, package.called), package.weakref.ref(o, gone.append)
    del o
    while not gone: pass
    main.switch()
def wait():
    while log[-1] != "called": pass
g = greenlet.greenlet(package.inside)
g.switch(f)
wait()
print(log)
g.switch()
print(log, g.dead)
log.clear()
g = greenlet.greenlet(package.inside)
g.switch(f)
g.throw()
while "called" not in log: pass
print(sorted(log), g.dead)
`, "['begin', 'called']\n['begin', 'called', 'end'] True\n['begin', 'called', 'end'] True\n")
}

// TestResultsThatWaitForHandlers: the result of a call waits for the signal handler
// that runs at its end. The handler switches away, and another greenlet has a
// result that waits: each keeps its own, and both hold the exports of their buffers.
func TestResultsThatWaitForHandlers(t *testing.T) {
	checkOutput(t, `
import _thread, functools, operator, signal
from greenlet import greenlet, getcurrent

# A call that asks for the signal handler and gives a view of b, to which nothing
# else refers.
def view(b):
    return functools.partial(next, map(memoryview, map(operator.itemgetter(1), zip(map(_thread.interrupt_main, [signal.SIGINT]), [b]))))

def resize(who, b):
    try:
        b.append(1)
        print(who, 'resized')
    except BufferError as e:
        print(who, e)

def handler(*args):
    if getcurrent() is main:
        print('handler of main')
        other.switch()
        resize('main', b2)
    else:
        print('handler of other')
        resize('other', b1)
        main.switch()

def call(f):
    r = f()
    return bytes(r)

main = getcurrent()
other = greenlet(lambda: print('other', call(view(b2))))
b1, b2 = bytearray(b'one'), bytearray(b'two')
signal.signal(signal.SIGINT, handler)
print('main', call(view(b1)))
resize('main', b1)
other.switch()
resize('main', b2)
# main waits again, and no result waits with it
greenlet(lambda: [resize('third', b) for b in (b1, b2)]).switch()
`, `handler of main
handler of other
other Existing exports of data: object cannot be re-sized
main Existing exports of data: object cannot be re-sized
main b'one'
main resized
other b'two'
main resized
third resized
third resized
`)
}
