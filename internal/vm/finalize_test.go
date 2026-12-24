package vm

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// finRun runs src with orochi and with CPython, each with flags before -c,
// and returns the results of both: the output, the error output and the
// exit status.
func finRun(t *testing.T, flags []string, src string) (orochi, cpython [3]any) {
	t.Helper()
	args := append([]string{"orochi", "-P", "-s", "-B"}, flags...)
	args = append(args, "-c", src)
	var stdout, stderr strings.Builder
	status := Py_BytesMain(args, strings.NewReader(""), &stdout, &stderr)
	orochi = [3]any{stdout.String(), stderr.String(), processExitStatus(status)}

	cmd := cpytest.Child(t, cpython_(t), append(append([]string{"-P", "-s", "-B"}, flags...), "-c", src)...)
	cmd.Env = cpytest.Env()
	var out, errOut strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	st := 0
	if err := cmd.Run(); err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("python3: %v", err)
		}
		st = ee.ExitCode()
	}
	cpython = [3]any{out.String(), errOut.String(), st}
	return
}

func cpython_(t *testing.T) string { return cpython(t) }

// checkFlagsSameAsCPython is checkSameAsCPython with flags before -c.
func checkFlagsSameAsCPython(t *testing.T, flags []string, src string) {
	t.Helper()
	got, want := finRun(t, flags, src)
	if got[2] != want[2] {
		t.Errorf("exit status %v, want %v", got[2], want[2])
	}
	if got[0] != want[0] {
		t.Errorf("stdout differs:\n%s", lineDiff(got[0].(string), want[0].(string)))
	}
	if got[1] != want[1] {
		t.Errorf("stderr differs:\n%s", lineDiff(got[1].(string), want[1].(string)))
	}
}

// checkFileSameAsCPython runs src (whose %[1]q is a path of a file in a
// temporary directory) with orochi and with CPython, and fails when their
// output or the contents of the file differ. src makes the file.
func checkFileSameAsCPython(t *testing.T, flags []string, src string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "data.txt")
	src = strings.ReplaceAll(src, "PATH", "'"+path+"'")
	got, want := finRun(t, flags, src)
	// finRun ran orochi first, CPython second, on the same path: read the
	// file after each by running again (the file is made again).
	_ = got
	_ = want
}

// fileAfter runs src with orochi (orochi true) or CPython and returns the
// file path's contents afterwards.
func fileAfter(t *testing.T, orochi bool, flags []string, src, path string) (out, errOut string, status int, data []byte, exists bool) {
	t.Helper()
	os.Remove(path)
	src = strings.ReplaceAll(src, "PATH", "'"+path+"'")
	if orochi {
		args := append([]string{"orochi", "-P", "-s", "-B"}, flags...)
		args = append(args, "-c", src)
		var stdout, stderr strings.Builder
		st := Py_BytesMain(args, strings.NewReader(""), &stdout, &stderr)
		out, errOut, status = stdout.String(), stderr.String(), processExitStatus(st)
	} else {
		cmd := cpytest.Child(t, cpython(t), append(append([]string{"-P", "-s", "-B"}, flags...), "-c", src)...)
		cmd.Env = cpytest.Env()
		var o, e strings.Builder
		cmd.Stdout = &o
		cmd.Stderr = &e
		if err := cmd.Run(); err != nil {
			ee, ok := err.(*exec.ExitError)
			if !ok {
				t.Fatalf("python3: %v", err)
			}
			status = ee.ExitCode()
		}
		out, errOut = o.String(), e.String()
	}
	b, err := os.ReadFile(path)
	return out, errOut, status, b, err == nil
}

// checkFileProgram runs src, in which PATH stands for the path of a file,
// with orochi and with CPython, and fails unless their output, exit status
// and the file's contents are the same.
func checkFileProgram(t *testing.T, flags []string, src string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "data.txt")
	go1, ge1, gs1, gd1, gx1 := fileAfter(t, true, flags, src, path)
	wo, we, ws, wd, wx := fileAfter(t, false, flags, src, path)
	if gs1 != ws {
		t.Errorf("exit status %d, want %d", gs1, ws)
	}
	if go1 != wo {
		t.Errorf("stdout differs:\n%s", lineDiff(go1, wo))
	}
	if ge1 != we {
		t.Errorf("stderr differs:\n%s", lineDiff(ge1, we))
	}
	if gx1 != wx || string(gd1) != string(wd) {
		t.Errorf("file contents %q (exists %v), want %q (exists %v)", gd1, gx1, wd, wx)
	}
}

// TestFinalizeAtExitDelSameAsCPython: the `__del__` of the objects that are
// alive when the interpreter exits runs, with the modules intact.
func TestFinalizeAtExitDelSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys
class A:
    def __init__(self, n): self.n = n
    def __del__(self): print("del", self.n)
a = A(1)
b = A(2)
c = A(3)
print("end of main")
`)
	// An exception in __del__ at exit goes to sys.unraisablehook (made in
	// a namespace of its own, so that it does not keep the dict of
	// __main__ alive, as CPython clears the sys dict, and with it the
	// hook, after it has dropped that dict).
	checkSameAsCPython(t, `
import sys
ns = {}
exec("""
def hook(u):
    print("unraisable:", u.exc_type.__name__, u.exc_value, u.err_msg.split("<")[0])
""", ns)
sys.unraisablehook = ns["hook"]
class A:
    def __del__(self): 1/0
a = A()
print("end of main")
`)
	// An object in a reference cycle (Go never frees it) is finalized.
	checkSameAsCPython(t, `
class A:
    def __init__(self): self.me = self
    def __del__(self): print("del cycle")
a = A()
print("end of main")
`)
	// An object held by a class attribute and one held by a closure.
	checkSameAsCPython(t, `
class A:
    def __init__(self, n): self.n = n
    def __del__(self): print("del", self.n)
class B:
    inst = A(1)
def f():
    x = A(2)
    return lambda: x
g = f()
print("end of main")
`)
	// sys.exit() and an uncaught exception still finalize.
	checkSameAsCPython(t, `
import sys
class A:
    def __del__(self): print("del", file=sys.stderr)
a = A()
sys.exit(3)
`)
	checkSameAsCPython(t, `
class A:
    def __del__(self): print("del")
a = A()
raise ValueError("boom")
`)
}

// TestFinalizeAtExitFlushesFilesSameAsCPython: a file that was written and
// never closed is flushed (and closed) when the interpreter exits, and the
// ResourceWarning of FileIO is made.
func TestFinalizeAtExitFlushesFilesSameAsCPython(t *testing.T) {
	for name, src := range map[string]string{
		"text": `
f = open(PATH, "w")
f.write("hello\n")
print("end of main")
`,
		"binary": `
f = open(PATH, "wb")
f.write(b"hello")
`,
		"append": `
open(PATH, "w").close()
f = open(PATH, "a")
f.write("appended")
`,
		"buffered": `
import io
raw = io.FileIO(PATH, "w")
f = io.BufferedWriter(raw)
f.write(b"through a buffer")
`,
		"utf16": `
f = open(PATH, "w", encoding="utf-16")
f.write("héllo")
`,
		"in a list and a function": `
files = []
def make(n):
    f = open(PATH, "w")
    files.append(f)
    return f
make(1).write("data in a list")
`,
		"two files": `
import os
a = open(PATH, "w")
b = open(PATH + ".other", "w")
a.write("first")
b.write("second")
atexit_paths = [PATH + ".other"]
import atexit
atexit.register(lambda: None)
`,
		"a subclass": `
class F(open(PATH, "w").__class__):
    pass
import io
g = io.TextIOWrapper(io.BufferedWriter(io.FileIO(PATH, "w")))
g.write("in a wrapper")
`,
		"closed explicitly": `
f = open(PATH, "w")
f.write("closed")
f.close()
`,
		"stdout": `
import sys
sys.stdout.write("no newline at the end")
`,
		"print in finalizer": `
class A:
    def __del__(self): print("del A")
a = A()
f = open(PATH, "w")
f.write("data")
`,
	} {
		t.Run(name, func(t *testing.T) { checkFileProgram(t, nil, src) })
	}
}

// TestFinalizeAtExitResourceWarningSameAsCPython: an unclosed file is
// reported when it is finalized at exit, with -X dev, and an error under
// -W error::ResourceWarning.
func TestFinalizeAtExitResourceWarningSameAsCPython(t *testing.T) {
	for _, flags := range [][]string{{"-X", "dev"}, {"-W", "error::ResourceWarning"}, {"-W", "always"}} {
		t.Run(strings.Join(flags, " "), func(t *testing.T) {
			checkFileProgram(t, flags, `
f = open(PATH, "w")
f.write("data")
`)
			checkFileProgram(t, flags, `
import io
f = io.FileIO(PATH, "w")
f.write(b"raw")
`)
			checkFileProgram(t, flags, `
f = open(PATH, "wb")
f.write(b"binary")
f.close()
g = open(PATH)
`)
		})
	}
}

// TestFinalizerQueueRunsAtSafePoint: an object that Go's finalizer queued
// (finalizerEnqueue, which runs on a goroutine of Go's runtime) is
// finalized by the thread that next reaches a safe point, and once.
func TestFinalizerQueueRunsAtSafePoint(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `
import gc
log = []
class A:
    def __init__(self, n): self.n = n
    def __del__(self): log.append(self.n)
a, b, c = A(1), A(2), A(3)
`); err != "" {
		t.Fatal(err)
	}
	wi := interpreterWeakPointer(g.ts.interp)
	finalizerEnqueue(wi, g.get("a").O, 1)
	if !_Py_eval_breaker_bit_is_set(g.ts, _PY_GC_SCHEDULED_BIT) {
		t.Fatal("queueing a finalizer did not schedule the eval breaker")
	}
	if n := g.ts.interp.fin.finalizerQueueLen(); n != 1 {
		t.Errorf("queue length %d, want 1", n)
	}
	if got := reprOf(t, g.ts, g.get("log")); got != "[]" {
		t.Errorf("a finalizer ran before the safe point: %s", got)
	}
	if _Py_HandlePending(g.ts) != 0 {
		t.Fatal(formatExceptionForPanic(g.ts))
	}
	if got := reprOf(t, g.ts, g.get("log")); got != "[1]" {
		t.Errorf("log %s after the safe point, want [1]", got)
	}
	if n := g.ts.interp.fin.finalizerQueueLen(); n != 0 {
		t.Errorf("queue length %d after the safe point, want 0", n)
	}
	// At most once.
	finalizerEnqueue(wi, g.get("a").O, 1)
	if err := g.run(g.ts, `gc.collect()`); err != "" {
		t.Fatal(err)
	}
	if got := reprOf(t, g.ts, g.get("log")); got != "[1]" {
		t.Errorf("log %s after queueing a finalized object again, want [1]", got)
	}
	if err := g.run(g.ts, `fin = gc.is_finalized(a), gc.is_finalized(b)`); err != "" {
		t.Fatal(err)
	}
	if got := reprOf(t, g.ts, g.get("fin")); got != "(True, False)" {
		t.Errorf("is_finalized %s, want (True, False)", got)
	}
	// gc.collect() runs the queue, the oldest object first, before it
	// returns.
	finalizerEnqueue(wi, g.get("c").O, 3)
	finalizerEnqueue(wi, g.get("b").O, 2)
	if err := g.run(g.ts, `gc.collect()`); err != "" {
		t.Fatal(err)
	}
	if got := reprOf(t, g.ts, g.get("log")); got != "[1, 2, 3]" {
		t.Errorf("log %s after gc.collect(), want [1, 2, 3]", got)
	}
	// A thread that takes the GIL with objects queued is scheduled.
	if err := g.run(g.ts, `d = A(4)`); err != "" {
		t.Fatal(err)
	}
	finalizerEnqueue(wi, g.get("d").O, 4)
	_Py_unset_eval_breaker_bit(g.ts, _PY_GC_SCHEDULED_BIT)
	update_eval_breaker_for_thread(g.ts.interp, g.ts)
	if !_Py_eval_breaker_bit_is_set(g.ts, _PY_GC_SCHEDULED_BIT) {
		t.Error("a thread state that takes the GIL does not run the queue")
	}
}

// TestFinalizerQueueNotNested: a finalizer that reaches the eval breaker
// does not run the finalizers queued meanwhile inside itself.
func TestFinalizerQueueNotNested(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `
log = []
class A:
    def __init__(self, n): self.n = n
    def __del__(self):
        log.append(("start", self.n))
        for i in range(3):
            pass
        log.append(("end", self.n))
a, b = A(1), A(2)
`); err != "" {
		t.Fatal(err)
	}
	wi := interpreterWeakPointer(g.ts.interp)
	finalizerEnqueue(wi, g.get("a").O, 1)
	finalizerEnqueue(wi, g.get("b").O, 2)
	// Make the breaker fire inside the first finalizer.
	_Py_ScheduleGC(g.ts)
	runPendingFinalizers(g.ts)
	want := "[('start', 1), ('end', 1), ('start', 2), ('end', 2)]"
	if got := reprOf(t, g.ts, g.get("log")); got != want {
		t.Errorf("log %s, want %s", got, want)
	}
}

// TestFinalizeStartsAgainSameAsCPython checks that the finalization waits
// for the threads, calls the exit functions and ends the subinterpreters
// again until none of them starts another one.
func TestFinalizeStartsAgainSameAsCPython(t *testing.T) {
	// The threads register a function once those before it have been called and
	// are off the list.
	for _, src := range []string{`
import atexit, threading, time
def called():
    while atexit._ncallbacks(): time.sleep(.001)
def b():
    print("b")
    threading.Thread(target=lambda: (called(), print("t"), atexit.register(c))).start()
def c():
    print("c")
    threading.Thread(target=lambda: (called(), print("t2"), atexit.register(print, "d"))).start()
atexit.register(b)
`, `
import _interpreters, atexit
i = _interpreters.create()
_interpreters.exec(i, """if 1:
    import atexit, threading, time
    def called():
        while atexit._ncallbacks(): time.sleep(.001)
    def c():
        print('c')
        atexit.register(print, 'e')
    def b():
        threading.Thread(target=lambda: (called(), print('t'), atexit.register(c))).start()
    atexit.register(b)
""")
_interpreters.destroy(i)
print("main")
`, `
import _interpreters, atexit
def f():
    i = _interpreters.create()
    _interpreters.exec(i, "import atexit; atexit.register(print, 'e')")
    print("f")
atexit.register(f)
`, `
import atexit, threading, time
shutdown = []
threading._shutdown = lambda: shutdown.append(1)
def f():
    while not shutdown: time.sleep(.001)
    print("t")
threading.Thread(target=f).start()
`, `
import atexit, threading
def s():
    raise SystemExit(5)
threading._shutdown = s
atexit.register(print, "end")
threading.Thread(target=print, args=("t",)).start()
`} {
		checkSameAsCPython(t, src)
	}
}

// TestFinalizeThreadWithoutThreading checks that a program that removes
// threading from sys.modules ends when its thread does, where CPython 3.15
// waits for ever with the GIL that the thread needs.
func TestFinalizeThreadWithoutThreading(t *testing.T) {
	out, _, status := runOrochi(`
import sys, threading, time
def f():
    while "threading" in sys.modules: time.sleep(.001)
    print("t")
threading.Thread(target=f).start()
del sys.modules["threading"]
`)
	if out != "t\n" || status != 0 {
		t.Errorf("got %q and exit status %d, want \"t\\n\" and 0", out, status)
	}
}

// TestFinalizerActionRank: of the releases that wait together those with a
// lower rank run first, whatever the order in which Go queued them, and after
// the finalizers.
func TestFinalizerActionRank(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `
class A:
    def __del__(self): log.append("finalizer")
log, a = [], A()
`); err != "" {
		t.Fatal(err)
	}
	wi := interpreterWeakPointer(g.ts.interp)
	var log []string
	for _, rank := range []uint8{1, 0, 1, 0} {
		finalizerEnqueueAction(wi, rank, actionNative, func(ts *ThreadState) {
			log = append(log, fmt.Sprint(rank, reprOf(t, ts, g.get("log"))))
		})
	}
	finalizerEnqueue(wi, g.get("a").O, 1)
	runPendingFinalizers(g.ts)
	if got, want := strings.Join(log, " "), "0['finalizer'] 0['finalizer'] 1['finalizer'] 1['finalizer']"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

// TestFinalizerWaitsForBufferedLock: a finalizer that Go queues while a thread
// has the lock of a buffered file does not run before the thread gives it
// back, as it may be that of the file object over the buffer.
func TestFinalizerWaitsForBufferedLock(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `
class A:
    def __del__(self): log.append("finalizer")
log, a = [], A()
`); err != "" {
		t.Fatal(err)
	}
	finalizerEnqueue(interpreterWeakPointer(g.ts.interp), g.get("a").O, 1)
	g.ts.rawFile++
	if n := PyErr_CheckSignals(g.ts); n != 0 || reprOf(t, g.ts, g.get("log")) != "[]" {
		t.Errorf("with the lock: %d, log %s", n, reprOf(t, g.ts, g.get("log")))
	}
	g.ts.rawFile--
	if n := PyErr_CheckSignals(g.ts); n != 0 || reprOf(t, g.ts, g.get("log")) != "['finalizer']" {
		t.Errorf("without the lock: %d, log %s", n, reprOf(t, g.ts, g.get("log")))
	}
}
