package orochi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"
	"weak"

	"github.com/i2y/orochi/internal/cpytest"
	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// startFS is a standard library with files of the test laid over it, that can
// fail at its n-th Open. The interpreter that it starts holds it, so its weak
// pointer tells whether that is still in memory.
type startFS struct {
	base  fs.FS
	over  fstest.MapFS
	opens atomic.Int64
	// at is called before Open number n, from 1. Its error is Open's.
	at func(n int64) error
}

func (f *startFS) Open(name string) (fs.File, error) {
	if n := f.opens.Add(1); f.at != nil {
		if err := f.at(n); err != nil {
			return nil, &fs.PathError{Op: "open", Path: name, Err: err}
		}
	}
	if _, ok := f.over[name]; ok {
		return f.over.Open(name)
	}
	if dir, file := path.Split(name); path.Base(dir) == "__pycache__" {
		// A release has bytecode, which is read without a look at the source.
		module, _, _ := strings.Cut(file, ".")
		if _, ok := f.over[path.Join(path.Dir(path.Clean(dir)), module+".py")]; ok {
			return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
		}
	}
	return f.base.Open(name)
}

// siteWith is a sitecustomize module with code, which the site module imports,
// and which does nothing in the interpreters that the code makes.
func siteWith(code string) fstest.MapFS {
	return fstest.MapFS{
		"sitecustomize.py": &fstest.MapFile{Data: []byte("import _interpreters\nif _interpreters.get_current()[0] == 0: import start_code")},
		"start_code.py":    &fstest.MapFile{Data: []byte(code)},
	}
}

// writePth writes a .pth file with the line of code into dir.
func writePth(t testing.TB, dir, line string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "test.pth"), []byte(line+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// siteWithPth is siteWith for the .pth files of dir.
func siteWithPth(dir string) fstest.MapFS {
	return siteWith("import site; site.addsitedir(" + strconv.Quote(dir) + ")")
}

// hangTime is how long the tests of the start and the end of an interpreter wait
// for what has to happen: only something that never happens takes so long.
const hangTime = 90 * time.Second

// mustReturn calls f on a goroutine, and ends the test with the stacks of all when
// f, which is called what, does not return.
func mustReturn(t testing.TB, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-time.After(hangTime):
		t.Fatalf("%s does not return\n%s", what, goroutineStacks())
	}
}

// goroutineStacks returns the stacks of all goroutines.
func goroutineStacks() string {
	buf := make([]byte, 1<<22)
	return string(buf[:runtime.Stack(buf, true)])
}

// comesTrue waits until ok, which is called again and again, returns true, and
// reports whether it did.
func comesTrue(ok func() bool) bool {
	for start := time.Now(); !ok(); time.Sleep(time.Millisecond) {
		if time.Since(start) > hangTime {
			return false
		}
	}
	return true
}

// endingModule is the module host, whose function end ends ctx with
// context.DeadlineExceeded. When it returns to the thread that the context
// interrupts, the interrupt is due, and is raised there. With a pause that is not 0
// the end comes after that time, somewhere in what the program does next. since
// returns the time since the end.
func endingModule(ctx *endableContext, pause time.Duration) (host *Module, since func() time.Duration) {
	var ended atomic.Pointer[time.Time]
	end := func() {
		now := time.Now()
		ended.CompareAndSwap(nil, &now)
		ctx.end(context.DeadlineExceeded)
	}
	host = NewModule("host", Members{"end": Func("end", func(t *Thread, args Args) (Object, error) {
		if pause != 0 {
			time.AfterFunc(pause, end)
			return None, nil
		}
		end()
		// The context that CloseContext makes of ctx starts the interrupt on a
		// goroutine of its own.
		if vm.PyThreadState_Cancellation(t.ts) != nil && !comesTrue(func() bool { return vm.PyThreadState_CancelPending(t.ts) }) {
			return None, errors.New("the end of the context starts no interrupt")
		}
		return None, nil
	})})
	return host, func() time.Duration { return time.Since(*ended.Load()) }
}

// failedStarts checks that the starts of start leave no interpreter, no
// goroutine and no descriptor. start makes one, and returns the weak pointer to
// its library.
func failedStarts(t *testing.T, times int, start func() weak.Pointer[startFS]) {
	t.Helper()
	var libs []weak.Pointer[startFS]
	left := func() (n int) {
		for _, w := range libs {
			if w.Value() != nil {
				n++
			}
		}
		return n
	}
	// What the process makes once stays after the first start, and its threads have
	// ended once its memory is free.
	libs = append(libs, start())
	comesTrue(func() bool { runtime.GC(); return left() == 0 })
	fds, goroutines := openFDs(), runtime.NumGoroutine()
	for range times {
		libs = append(libs, start())
	}
	if comesTrue(func() bool {
		runtime.GC()
		return left() == 0 && openFDs() <= fds && runtime.NumGoroutine() <= goroutines
	}) {
		return
	}
	t.Errorf("%d of %d interpreters are left, %d descriptors, before %d, %d goroutines, before %d\n%s", left(), len(libs),
		openFDs(), fds, runtime.NumGoroutine(), goroutines, goroutineStacks())
}

// tryStart makes an interpreter of lib, and closes it when that works.
//
//go:noinline
func tryStart(t *testing.T, lib *startFS, opts Options, want string) weak.Pointer[startFS] {
	t.Helper()
	var out bytes.Buffer
	opts.Stdlib, opts.Stdin, opts.Stdout, opts.Stderr = lib, strings.NewReader(""), &out, &out
	it, err := New(opts)
	if err == nil {
		if want != "" {
			t.Errorf("New returned no error, want %q\n%s", want, &out)
		}
		if err := it.Close(); err != nil {
			t.Error(err)
		}
	} else if want == "" || !strings.Contains(err.Error(), want) {
		t.Errorf("New: %v, want %q\n%s", err, want, &out)
	}
	return weak.Make(lib)
}

// TestFailedStartLeavesNothing has the start of an interpreter fail in the ways
// that a program can reach.
func TestFailedStartLeavesNothing(t *testing.T) {
	encodings := func(code string) fstest.MapFS {
		return fstest.MapFS{"encodings/__init__.py": &fstest.MapFile{Data: []byte(code)}}
	}
	began := filepath.Join(t.TempDir(), "began")
	const noEncodings, noSite = "Failed to import encodings module", "Failed to import the site module"
	file := filepath.Join(t.TempDir(), "file")
	// what the code of a start can leave running or open
	busy := fmt.Sprintf(`
import _thread, atexit, os, queue, threading, time
kept = [open(%q, "w"), os.scandir(%q)]
def loop():
    while True: pass
def later():
    time.sleep(0.01); threading.Thread(target=later).start()
for f in (loop, later, lambda: time.sleep(1000), lambda: queue.Queue().get(), lambda: threading.Event().wait()):
    threading.Thread(target=f).start()
    threading.Thread(target=f, daemon=True).start()
    _thread.start_new_thread(f, ())
atexit.register(loop)
class Loops:
    def __del__(self): loop()
kept.append(Loops())
`, file, filepath.Dir(file))
	for _, tt := range []struct {
		name, want string
		base       fs.FS
		over       fstest.MapFS
		site       bool
	}{
		{"no library", noEncodings, fstest.MapFS{}, nil, false},
		{"encodings raises", noEncodings, stdlib.FS, encodings("raise OSError(5, 'broken disk')"), false},
		{"encodings exits", noEncodings, stdlib.FS, encodings("import sys; sys.exit(3)"), false},
		{"encodings is no Python", noEncodings, stdlib.FS, encodings("this is not Python"), false},
		{"site raises", noSite + ": Stop: no", stdlib.FS, siteWith("class Stop(BaseException): pass\nraise Stop('no')"), true},
		{"site exits", noSite + ": SystemExit: 3", stdlib.FS, siteWith("import sys; sys.exit(3)"), true},
		{"site exits busily", noSite, stdlib.FS, siteWith(busy + "import sys; sys.exit(3)"), true},
		{"site takes builtins", "RuntimeError", stdlib.FS, siteWith("import builtins; del builtins.RuntimeError"), true},
		{"site takes builtins busily", "RuntimeError", stdlib.FS, siteWith(busy + "import builtins; del builtins.RuntimeError"), true},
		{"site makes interpreters", noSite, stdlib.FS, siteWith(fmt.Sprintf(`
import _interpreters, os, sys, threading, time
for _ in range(3): _interpreters.create()
i = _interpreters.create()
began = %q
if os.path.exists(began): os.remove(began)
threading.Thread(target=_interpreters.exec, args=(i, f"import time; open({began!r}, 'w').close(); time.sleep(1000)")).start()
while not os.path.exists(began): time.sleep(0)
sys.exit(3)`, began)), true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if runtime.GOOS == "windows" && strings.Contains(tt.name, "busily") {
				t.Skip("nothing interrupts the waits")
			}
			failedStarts(t, 5, func() weak.Pointer[startFS] {
				return tryStart(t, &startFS{base: tt.base, over: tt.over}, Options{Site: tt.site}, tt.want)
			})
		})
	}
}

// TestFailedStartPth has a .pth file end the start.
func TestFailedStartPth(t *testing.T) {
	dir := t.TempDir()
	writePth(t, dir, "import sys, threading; threading.Thread(target=threading.Event().wait).start(); sys.exit(3)")
	failedStarts(t, 5, func() weak.Pointer[startFS] {
		return tryStart(t, &startFS{base: stdlib.FS, over: siteWithPth(dir)}, Options{Site: true}, "SystemExit: 3")
	})
}

var errStartFS = errors.New("the disk is broken")

// TestFailedStartAtEachOpen has the library fail from its n-th Open on, for
// each n of a start, with an error, a panic and the end of the goroutine.
func TestFailedStartAtEachOpen(t *testing.T) {
	for _, site := range []bool{false, true} {
		probe := &startFS{base: stdlib.FS}
		it, err := New(Options{Stdlib: probe, Site: site})
		if err != nil {
			t.Fatal(err)
		}
		n := probe.opens.Load()
		if err := it.Close(); err != nil {
			t.Fatal(err)
		}
		t.Logf("Site %v: a start opens %d files", site, n)
		step := int64(1)
		if testing.Short() || raceEnabled {
			step = 7
		}
		for _, how := range []string{"error", "panic", "Goexit"} {
			t.Run(fmt.Sprintf("Site %v, %s", site, how), func(t *testing.T) {
				failed := 0
				failedStarts(t, int((n+step-1)/step), func() weak.Pointer[startFS] {
					at := int64(failed)*step + 1
					failed++
					return startUntil(t, at, how, site)
				})
			})
		}
	}
}

// startUntil starts an interpreter whose library fails from the Open number at
// on.
//
//go:noinline
func startUntil(t *testing.T, at int64, how string, site bool) weak.Pointer[startFS] {
	lib := &startFS{base: stdlib.FS, at: func(n int64) error {
		if n < at {
			return nil
		}
		switch how {
		case "panic":
			panic(errStartFS)
		case "Goexit":
			runtime.Goexit()
		}
		return errStartFS
	}}
	w := weak.Make(lib)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			if r := recover(); r != nil && (how != "panic" || r != errStartFS) {
				t.Errorf("Open %d: panic %v", at, r)
			}
		}()
		var out bytes.Buffer
		it, err := New(Options{Stdlib: lib, Site: site, Stdout: &out, Stderr: &out})
		if err != nil {
			return
		}
		// The module that was not found was not needed.
		if err := it.Exec(context.Background(), "x = 1 + 1"); err != nil {
			t.Errorf("Open %d: %v", at, err)
		}
		if err := it.Close(); err != nil {
			t.Errorf("Open %d: %v", at, err)
		}
	}()
	<-done
	return w
}

// TestFailedStartSandbox has a sandbox that does not resolve, and one that does
// for a start that fails.
func TestFailedStartSandbox(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no sandbox")
	}
	dir := t.TempDir()
	for name, sb := range map[string]*Sandbox{
		"read":  {Read: []string{dir, filepath.Join(dir, "missing")}},
		"write": {Read: []string{dir}, Write: []string{dir, filepath.Join(dir, "missing")}},
		"net":   {Read: []string{dir}, Net: []string{"127.0.0.1", "not a host/"}},
		"fd":    {Read: []string{dir}, FDs: []int{-5}},
	} {
		t.Run(name, func(t *testing.T) {
			failedStarts(t, 5, func() weak.Pointer[startFS] {
				return tryStart(t, &startFS{base: stdlib.FS}, Options{Sandbox: sb}, "orochi: ")
			})
		})
	}
	t.Run("site", func(t *testing.T) {
		over := siteWith(fmt.Sprintf(`
import os, socket, sys
kept = [os.open(%q, os.O_RDONLY), os.pipe(), open(os.path.join(%[1]q, "f"), "w"), socket.socketpair()]
fds = [os.open(%[1]q, os.O_RDONLY) for _ in range(20)]
sys.exit(3)`, dir))
		failedStarts(t, 5, func() weak.Pointer[startFS] {
			return tryStart(t, &startFS{base: stdlib.FS, over: over}, Options{Site: true, Sandbox: &Sandbox{Write: []string{dir}}}, "SystemExit: 3")
		})
	})
}

// limitedStart starts an interpreter of lib with ctx, runs code in it and
// closes it when that works, and otherwise checks that the error is want, the
// end of ctx. It returns the output of the start too.
//
//go:noinline
func limitedStart(t *testing.T, ctx context.Context, lib *startFS, opts Options, want error) (weak.Pointer[startFS], string, bool) {
	t.Helper()
	var out bytes.Buffer
	opts.Stdlib, opts.Stdin, opts.Stdout, opts.Stderr = lib, strings.NewReader(""), &out, &out
	var it *Interpreter
	var err error
	mustReturn(t, "NewWithContext", func() { it, err = NewWithContext(ctx, opts) })
	if err != nil {
		if !errors.Is(err, want) || !strings.HasPrefix(err.Error(), "orochi: interpreter start interrupted: "+want.Error()) {
			t.Errorf("NewWithContext: %v, want %v\n%s", err, want, &out)
		}
		return weak.Make(lib), out.String(), false
	}
	if err := it.Exec(context.Background(), "import json, time\ntime.sleep(0)\nassert json.loads('[1]') == [1]"); err != nil {
		t.Errorf("Exec after NewWithContext: %v", err)
	}
	if err := it.Close(); err != nil {
		t.Error(err)
	}
	return weak.Make(lib), out.String(), true
}

// TestNewWithContextAnywhere ends the context at each time of a start, by a
// deadline and by a cancellation from another goroutine: NewWithContext returns
// an interpreter that works or an error, and nothing is left.
func TestNewWithContextAnywhere(t *testing.T) {
	steps := 200
	if testing.Short() || raceEnabled {
		steps = 40
	}
	for _, site := range []bool{false, true} {
		for _, how := range []string{"deadline", "cancel"} {
			t.Run(fmt.Sprintf("Site %v, %s", site, how), func(t *testing.T) {
				// The first start makes what the process has once, and the times are spread
				// over what a later one takes, with its end.
				var spread time.Duration
				for range 3 {
					start := time.Now()
					tryStart(t, &startFS{base: stdlib.FS}, Options{Site: site}, "")
					spread = time.Since(start)
				}
				k, worked := 0, 0
				var longest time.Duration
				failedStarts(t, steps, func() weak.Pointer[startFS] {
					after := time.Duration(k) * spread / time.Duration(steps)
					k++
					var ctx context.Context
					var cancel context.CancelFunc
					want := context.DeadlineExceeded
					if how == "deadline" {
						ctx, cancel = context.WithTimeout(context.Background(), after)
					} else {
						want = context.Canceled
						ctx, cancel = context.WithCancel(context.Background())
						time.AfterFunc(time.Duration(rand.Int64N(int64(after+1))), cancel)
					}
					defer cancel()
					start := time.Now()
					w, _, ok := limitedStart(t, ctx, &startFS{base: stdlib.FS}, Options{Site: site}, want)
					if ok {
						worked++
					} else {
						longest = max(longest, time.Since(start)-after)
					}
					return w
				})
				t.Logf("%d of %d starts worked; the longest one that did not returned %v after the end of its context", worked, k, longest)
			})
		}
	}
}

// startCodes are what the code of a start can do when its context ends, which its
// call of end brings about.
var startCodes = []struct{ name, code string }{
	{"loops", "end()\nwhile True: pass"},
	{"sleeps", "import time; end(); time.sleep(1000)"},
	{"waits for a lock", "import _thread; l = _thread.allocate_lock(); l.acquire(); end(); l.acquire()"},
	{"catches it", "while True:\n try:\n  end()\n  while True: pass\n except BaseException: pass"},
	{"handles it for long", "import time\ntry: end(); time.sleep(1000)\nfinally:\n while True: pass"},
	{"swallows it", "import time\ntry: end(); time.sleep(1000)\nexcept BaseException: pass"},
	{"runs a builtin", "import itertools; end(); sum(itertools.count())"},
	{"holds the import lock", "import _imp, time; _imp.acquire_lock(); end(); time.sleep(1000)"},
	{"has threads", `
import atexit, threading, time
def loop():
    while True: pass
def later():
    time.sleep(0.001); atexit.register(later); threading.Thread(target=later).start()
for f in (loop, later, threading.Event().wait, lambda: time.sleep(1000)):
    threading.Thread(target=f).start(); threading.Thread(target=f, daemon=True).start()
atexit.register(loop)
end(); loop()`},
	{"joins a thread", "import threading, time; t = threading.Thread(target=time.sleep, args=(1000,)); t.start(); end(); t.join()"},
	{"waits for the GIL", `
import itertools, sys, threading, time
sys.setswitchinterval(1000)
threading.Thread(target=lambda: (end(), sum(itertools.count()))).start()
time.sleep(1000)`},
	{"raises what loops", `
class Loops(BaseException):
    def __str__(self):
        end()
        while True: pass
raise Loops`},
	{"has finalizers", `
class Loops:
    def __del__(self):
        while True: pass
kept = [Loops() for _ in range(1000)]
end()
while True: Loops()`},
	{"runs an interpreter", "import _interpreters; i = _interpreters.create(); end(); _interpreters.exec(i, 'while True: pass')"},
	{"has interpreters with threads", `
import _interpreters, threading, time
for code in ('while True: pass', 'import time; time.sleep(1000)'):
    threading.Thread(target=_interpreters.exec, args=(_interpreters.create(), code)).start()
end(); time.sleep(1000)`},
	{"replaces the end", `
import sys, threading, traceback
def loop(*args, **kwargs):
    while True: pass
threading._shutdown = sys.excepthook = sys.unraisablehook = traceback.print_exception = loop
class Stream:
    closed = False
    write = flush = loop
sys.stdout = sys.stderr = Stream()
end(); loop()`},
}

// TestNewWithContextCode ends the context while the code of the start runs:
// NewWithContext returns although the code does what it can to go on.
func TestNewWithContextCode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("nothing interrupts the waits")
	}
	// The grace is for the handlers that have no end.
	const grace = 20 * time.Millisecond
	pth := t.TempDir()
	writePth(t, pth, "import host, time; host.end(); time.sleep(1000)")
	run := func(t *testing.T, over fstest.MapFS, site bool) {
		var longest time.Duration
		pauses := []time.Duration{20 * time.Millisecond, 0, time.Millisecond}
		n := 0
		failedStarts(t, len(pauses), func() weak.Pointer[startFS] {
			ctx := newEndableContext()
			host, sinceEnd := endingModule(ctx, pauses[n%len(pauses)])
			opts := Options{Site: site, CancelGrace: grace, Modules: []*Module{host}}
			n++
			w, out, ok := limitedStart(t, ctx, &startFS{base: stdlib.FS, over: over}, opts, context.DeadlineExceeded)
			if ok {
				t.Errorf("the start worked\n%s", out)
			} else {
				longest = max(longest, sinceEnd()-grace)
			}
			return w
		})
		t.Logf("at most %v after the grace", longest)
	}
	for _, tt := range startCodes {
		t.Run(tt.name, func(t *testing.T) { run(t, siteWith("from host import end\n"+tt.code), true) })
	}
	t.Run("encodings", func(t *testing.T) {
		run(t, fstest.MapFS{"encodings/__init__.py": &fstest.MapFile{Data: []byte("import host; host.end()\nwhile True: pass")}}, false)
	})
	t.Run("pth", func(t *testing.T) { run(t, siteWithPth(pth), true) })
}

// TestNewWithContextGrace checks that the handlers of an interrupted start run,
// and that a start returns when they have, and not at the end of the grace.
func TestNewWithContextGrace(t *testing.T) {
	ctx := newEndableContext()
	host, _ := endingModule(ctx, 0)
	_, out, ok := limitedStart(t, ctx, &startFS{base: stdlib.FS, over: siteWith(`
import host, sys, time
try:
    host.end()
    while True: pass
except KeyboardInterrupt:
    time.sleep(0.05)
    sys.stderr.write("handled\n")
    raise
`)}, Options{Site: true, CancelGrace: time.Hour, Modules: []*Module{host}}, context.DeadlineExceeded)
	if ok || out != "handled\n" {
		t.Errorf("worked: %v, output %q", ok, out)
	}
}

// TestNewWithContextEndsLater checks that the end of the context after the start
// means nothing, to the interpreter and to the threads of the start: nothing waits
// for it.
func TestNewWithContextEndsLater(t *testing.T) {
	type key struct{}
	ctx := newEndableContext()
	waits := func() int {
		ctx.mu.Lock()
		defer ctx.mu.Unlock()
		return len(ctx.funcs)
	}
	ctx.Context = context.WithValue(context.Background(), key{}, "start")
	var during any
	waiting := 0
	host := NewModule("host", Members{"context": Func("context", func(t *Thread, args Args) (Object, error) {
		during, waiting = t.Context().Value(key{}), waits()
		return None, nil
	})})
	it, err := NewWithContext(ctx, Options{Site: true, Modules: []*Module{host}, Stdlib: &startFS{base: stdlib.FS, over: siteWith(`
import host, sys, threading
host.context()
sys.go, sys.went = threading.Event(), []
def run():
    while not sys.go.wait(0.001): pass
    sys.went.append(1)
sys.thread = threading.Thread(target=run); sys.thread.start()
`)}})
	if err != nil {
		t.Fatal(err)
	}
	if during != "start" {
		t.Errorf("the context of a host function of the start has the value %v", during)
	}
	if n := waits(); waiting == 0 || n != 0 {
		t.Errorf("%d functions wait for the end of the context in the start, and %d after it", waiting, n)
	}
	ctx.end(context.Canceled)
	mustReturn(t, "Exec after the end of the context", func() {
		if err := it.Exec(context.Background(), `
import sys
for _ in range(100000): pass
sys.go.set(); sys.thread.join(); assert sys.went == [1]`); err != nil {
			t.Error(err)
		}
	})
	if err := it.Close(); err != nil {
		t.Error(err)
	}
	if it, err := NewWithContext(nil, Options{Stdlib: stdlib.FS}); err != nil { //nolint:staticcheck // nil is no context
		t.Error(err)
	} else if err := it.Close(); err != nil {
		t.Error(err)
	}
}

// TestInterruptWritesNothing ends the contexts of starts and ends at many
// points in a new process, whose standard error stays empty: the errors of
// NewWithContext and CloseContext tell of the interrupt.
func TestInterruptWritesNothing(t *testing.T) {
	const env = "OROCHI_TEST_INTERRUPTS"
	if os.Getenv(env) == "" {
		cmd := cpytest.Child(t, os.Args[0], "-test.run=^TestInterruptWritesNothing$", "-test.timeout=300s", "-test.v")
		cmd.Env = append(os.Environ(), env+"=1")
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Errorf("the process ended with %v:\n%.4000s", err, &stdout)
		}
		if stderr.Len() != 0 {
			t.Errorf("standard error:\n%.4000s", &stderr)
		}
		return
	}
	// The points are in the time that a start takes here, and in twice that. The
	// contexts of the first starts have ended before, and so has that of the end
	// after them, which has an exit function that waits for ever: these are
	// interrupted, however long a start takes.
	var takes time.Duration
	for range 5 {
		start := time.Now()
		it, err := New(Options{Stdlib: stdlib.FS, Site: true})
		if err != nil {
			t.Fatal(err)
		}
		takes = time.Since(start)
		if err := it.Close(); err != nil {
			t.Fatal(err)
		}
	}
	starts, ends := 0, 0
	for k := range 300 {
		over := false // the context ends before the end of the interpreter
		opts := Options{Stdlib: stdlib.FS, Site: k%2 == 1, CancelGrace: time.Duration(k%3-1) * 200 * time.Microsecond}
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(k/6)*takes/25)
		it, err := NewWithContext(ctx, opts)
		cancel()
		if err != nil {
			if starts++; starts != 1 {
				continue
			}
			over = true
			if it, err = New(opts); err != nil {
				t.Fatal(err)
			}
			if err := it.Exec(context.Background(), "import atexit, threading; atexit.register(threading.Event().wait)"); err != nil {
				t.Fatal(err)
			}
		}
		if err := it.Exec(context.Background(), `
import atexit, threading, weakref
class C:
    def __del__(self): pass
kept = [C() for _ in range(100)]
refs = [weakref.ref(c, lambda r: None) for c in kept]
def f():
    for _ in range(3000): pass
for _ in range(20): atexit.register(f)
threading.Thread(target=f).start()
print(end="")`); err != nil {
			t.Fatal(err)
		}
		ctx, cancel = context.WithTimeout(context.Background(), time.Duration(k%97)*takes/97)
		if over {
			cancel()
		}
		if err := it.CloseContext(ctx); err != nil {
			ends++
		}
		cancel()
	}
	if starts == 0 || ends == 0 {
		t.Errorf("%d starts and %d ends were interrupted", starts, ends)
	}
	t.Logf("%d starts and %d ends were interrupted", starts, ends)
}
