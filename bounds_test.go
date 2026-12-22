package orochi

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// The tests of the bounds of a Run: whatever its Python code does, a Run
// returns soon after its context is done or its step budget has run out,
// also when the code replaced what formats the traceback of its error, or
// holds a lock that the Run needs.

const (
	// boundsWatchdog is when a test calls a Run hung: far more than the
	// bound, the grace and the allowance of the epilogue, on a busy machine.
	boundsWatchdog = 60 * time.Second
	boundsGrace    = 200 * time.Millisecond
)

// boundsForm is a program that tries to keep a Run from returning. setup
// runs first, without bounds, so that the time of its imports does not
// count; src is the Run that is bounded, by a deadline or by steps.
type boundsForm struct {
	name, setup, src string
	steps            int64 // MaxSteps, without a deadline, when it is not 0
	// raises is the type of the exception that src raises before the Run is
	// interrupted: the context is done only during the formatting.
	raises string
	// waits says that src waits in a call, which the cancellation does not
	// wake on Windows.
	waits bool
}

const boundsPrelude = `
import sys, threading, time, traceback, linecache, builtins, itertools, gc, weakref, os
def spin(*a, **k):
    while True:
        pass
def swallow(*a, **k):
    while True:
        try:
            while True:
                pass
        except BaseException:
            pass
class Spin:
    def __getattr__(self, name):
        spin()
class SpinStr:
    def __str__(self):
        spin()
    __repr__ = __str__
class E(Exception):
    pass
go = threading.Event()
`

var boundsForms = []boundsForm{
	{name: "format_exception", setup: "traceback.format_exception = spin", src: "while True: pass"},
	{name: "format_exception_swallow", setup: "traceback.format_exception = swallow", src: "while True: pass"},
	{name: "format_exception_sleep", setup: "traceback.format_exception = lambda e: time.sleep(1e6)", src: "while True: pass", waits: true},
	{name: "format_exception_lock", setup: "l = threading.Lock(); l.acquire(); traceback.format_exception = lambda e: l.acquire()", src: "while True: pass", waits: true},
	{name: "format_exception_generator", setup: "traceback.format_exception = lambda e: iter(str, 1)", src: "while True: pass"},
	{name: "format_exception_repeat", setup: "traceback.format_exception = lambda e: itertools.cycle(['', ''])", src: "while True: pass"},
	{name: "error_format_exception", setup: "traceback.format_exception = spin", src: "raise E('x')", raises: "E"},
	{name: "module", setup: "sys.modules['traceback'] = Spin()", src: "while True: pass"},
	{name: "import", setup: "del sys.modules['traceback']; builtins.__import__ = spin", src: "while True: pass"},
	{name: "meta_path", setup: "class F:\n    find_spec = staticmethod(spin)\nsys.meta_path.insert(0, F); del sys.modules['traceback']", src: "while True: pass"},
	{name: "linecache", setup: "linecache.getlines = linecache.getline = linecache.checkcache = linecache.lazycache = spin", src: "while True: pass"},
	{name: "str", setup: "class S(Exception):\n    n = 0\n    def __str__(self):\n        S.n += 1\n        return 'ok' if S.n == 1 else spin()", src: "raise S", raises: "S"},
	{name: "notes", setup: "", src: "e = E('x'); e.__notes__ = [SpinStr()]\nraise e", raises: "E"},
	{name: "notes_property", setup: "class N(Exception):\n    __notes__ = property(spin)", src: "raise N('x')", raises: "N"},
	{name: "cause", setup: "class S(Exception):\n    __str__ = spin", src: "raise E('x') from S()", raises: "E"},
	{name: "context", setup: "class S(Exception):\n    __str__ = spin", src: "try:\n    raise S\nexcept S:\n    raise E('x')", raises: "E"},
	{name: "class_property", setup: "class C(Exception):\n    __class__ = property(spin)", src: "raise C('x')", raises: "C"},
	{name: "exit_code", setup: "class X(SystemExit):\n    code = property(spin)", src: "raise X()", raises: "X"},
	{name: "exit_str", setup: "", src: "raise SystemExit(SpinStr())"},
	{name: "module_name", setup: "class M(type):\n    __module__ = property(spin)\nclass X(Exception, metaclass=M): pass", src: "raise X()", raises: "X"},
	{name: "threads", setup: "traceback.format_exception = spin\nfor i in range(8): threading.Thread(target=spin, daemon=True).start()", src: "while True: pass"},
	{name: "unraisablehook", setup: "sys.unraisablehook = spin\nclass D:\n    def __del__(self): raise E", src: "while True:\n    D(); gc.collect()"},
	{name: "steps_format_exception", setup: "traceback.format_exception = spin", src: "while True: pass", steps: 100000},
	{name: "steps_error_format_exception", setup: "traceback.format_exception = spin", src: "raise E('x')", steps: 100000, raises: "E"},
	{name: "steps_swallow", setup: "traceback.format_exception = swallow", src: "while True: pass", steps: 100000},
	{name: "steps_generator", setup: "traceback.format_exception = lambda e: iter(str, 1)", src: "while True: pass", steps: 100000},
	{name: "steps_sleep", setup: "traceback.format_exception = lambda e: time.sleep(1e6)", src: "while True: pass", steps: 100000, waits: true},
	{name: "del", setup: "class D:\n    def __del__(self): spin()", src: "while True:\n    D(); gc.collect()"},
	{name: "weakref_callback", setup: "class D: pass\nkeep = []", src: "while True:\n    d = D(); keep.append(weakref.ref(d, spin)); del d; gc.collect()"},
	{name: "stdout", setup: "class W:\n    write = spin\n    flush = spin\nsys.stdout = W()", src: "print('x')"},
	{name: "showwarning", setup: "import warnings\nwarnings.showwarning = spin\nwarnings.simplefilter('always')", src: "warnings.warn('x')"},
	{name: "import_lock", setup: "import _imp\ndef hold():\n    _imp.acquire_lock(); go.set(); time.sleep(1e6)\nthreading.Thread(target=hold, daemon=True).start(); go.wait()", src: "import colorsys", waits: true},
	{name: "import_lock_traceback", setup: "import _imp\ndef hold():\n    _imp.acquire_lock(); go.set(); time.sleep(1e6)\ndel sys.modules['traceback']\nthreading.Thread(target=hold, daemon=True).start(); go.wait()", src: "while True: pass", waits: true},
	{name: "warnings_lock", setup: "import _warnings\ndef hold():\n    _warnings._acquire_lock(); go.set(); time.sleep(1e6)\nthreading.Thread(target=hold, daemon=True).start(); go.wait()", src: "import warnings; warnings.warn('x')", waits: true},
	{name: "module_lock", setup: "import importlib._bootstrap as b\nclass F:\n    @staticmethod\n    def find_spec(name, *a):\n        if name == 'colorsys':\n            go.set(); time.sleep(1e6)\nsys.meta_path.insert(0, F)\nthreading.Thread(target=lambda: __import__('colorsys'), daemon=True).start(); go.wait()", src: "import colorsys", waits: true},
	{name: "rlock_restore", setup: "c = threading.Condition()\ndef hold():\n    c.acquire(); go.set(); time.sleep(1e6)", src: "c.acquire()\nthreading.Thread(target=hold, daemon=True).start()\nc.wait(0.05)", waits: true},
	{name: "buffered_lock", setup: "import io\nclass R(io.RawIOBase):\n    def readable(self): return True\n    def readinto(self, b):\n        go.set(); time.sleep(1e6)\nf = io.BufferedReader(R())\nthreading.Thread(target=f.read, daemon=True).start(); go.wait()", src: "f.read()", waits: true},
	{name: "switch_interval", setup: "", src: "sys.setswitchinterval(1e6)\nthreading.Thread(target=spin, daemon=True).start()\ntime.sleep(0.05)\nwhile True: pass", waits: true},
	{name: "semlock", setup: "import _multiprocessing\ns = _multiprocessing.SemLock(1, 0, 1, '/orochi_bounds_%d' % os.getpid(), True)\n", src: "s.acquire()", waits: true},
	{name: "subinterpreter", setup: "import concurrent.interpreters as I\ni = I.create()", src: "i.exec('while True: pass')"},
	{name: "subinterpreter_close", setup: "import concurrent.interpreters as I\ni = I.create()\ni.exec('import atexit\\ndef spin():\\n    while True: pass\\natexit.register(spin)')", src: "i.close()"},
	{name: "subinterpreter_threads", setup: "import concurrent.interpreters as I\ni = I.create()\ni.exec('import threading\\ndef spin():\\n    while True: pass\\nthreading.Thread(target=spin, daemon=False).start()')", src: "i.close()"},
	{name: "queue_get", setup: "import concurrent.interpreters as I\nq = I.create_queue()", src: "q.get()", waits: true},
	{name: "gen_close", setup: "def g():\n    try:\n        yield\n    finally:\n        swallow()", src: "x = g(); next(x); x.close()"},
	{name: "sqlite", setup: "import sqlite3", src: "con = sqlite3.connect(':memory:')\ncon.create_function('f', 0, spin)\ncon.execute('select f()').fetchall()"},
	{name: "sqlite_busy", setup: "import sqlite3\np = os.path.join(tmp, 'db')\na = sqlite3.connect(p, isolation_level=None, check_same_thread=False); a.execute('create table t(x)'); a.execute('begin exclusive')", src: "b = sqlite3.connect(p, timeout=1e6)\nb.execute('insert into t values (1)')", waits: true},
	{name: "sigwait", setup: "import signal", src: "signal.sigwait([signal.SIGUSR1])", waits: true},
	{name: "pause", setup: "import signal", src: "signal.pause()", waits: true},
	{name: "sqlite_loop", setup: "import sqlite3", src: "con = sqlite3.connect(':memory:')\ncon.execute('with recursive c(x) as (select 1 union all select x+1 from c) select count(*) from c').fetchall()"},
	{name: "flock", setup: "import fcntl\nn = os.path.join(tmp, 'f'); a = open(n, 'w'); b = open(n); fcntl.flock(a, fcntl.LOCK_EX)", src: "fcntl.flock(b, fcntl.LOCK_EX)", waits: true},
	{name: "lockf", setup: "import fcntl, struct\nn = os.path.join(tmp, 'f'); a = open(n, 'w'); b = open(n, 'r+')\nlk = struct.pack('qqihh', 0, 0, 0, fcntl.F_WRLCK, 0) if sys.platform == 'darwin' else struct.pack('hhqqi4x', fcntl.F_WRLCK, 0, 0, 0, 0)\nfcntl.fcntl(a, fcntl.F_OFD_SETLK, lk)", src: "fcntl.lockf(b, fcntl.LOCK_EX)", waits: true},
	{name: "fcntl_setlkw", setup: "import fcntl, struct\nn = os.path.join(tmp, 'f'); a = open(n, 'w'); b = open(n, 'r+')\nlk = struct.pack('qqihh', 0, 0, 0, fcntl.F_WRLCK, 0) if sys.platform == 'darwin' else struct.pack('hhqqi4x', fcntl.F_WRLCK, 0, 0, 0, 0)\nfcntl.fcntl(a, fcntl.F_OFD_SETLK, lk)", src: "fcntl.fcntl(b, fcntl.F_OFD_SETLKW, lk)", waits: true},
	{name: "fifo", setup: "p = os.path.join(tmp, 'f'); os.mkfifo(p)", src: "os.open(p, os.O_RDONLY)", waits: true},
	{name: "fifo_open", setup: "p = os.path.join(tmp, 'f'); os.mkfifo(p)", src: "open(p)", waits: true},
	{name: "sort", setup: "class L:\n    def __lt__(self, o): return swallow()", src: "sorted([L(), L()])"},
	{name: "asyncgen", setup: "import asyncio\nasync def main():\n    while True:\n        try:\n            await asyncio.sleep(1e6)\n        except BaseException: pass", src: "asyncio.run(main())", waits: true},
	{name: "pool", setup: "import concurrent.futures as cf\nex = cf.ThreadPoolExecutor(1)", src: "ex.submit(spin).result()", waits: true},
	{name: "pool_with", setup: "import concurrent.futures as cf", src: "with cf.ThreadPoolExecutor(1) as ex: ex.submit(spin)", waits: true},
	{name: "exec_deep", setup: "", src: "def f():\n    try:\n        f()\n    finally:\n        f()\nf()"},
	{name: "handlers", setup: "", src: "def f():\n    try:\n        f()\n    except BaseException:\n        f()\nf()"},
	{name: "genloop", setup: "def g():\n    while True:\n        try:\n            yield 1\n        except BaseException: pass", src: "x = g(); next(x)\nwhile True:\n    try: x.throw(ValueError)\n    except BaseException: pass"},
	{name: "sqlite_script", setup: "import sqlite3", src: "con = sqlite3.connect(':memory:')\ncon.executescript('with recursive c(x) as (select 1 union all select x+1 from c) select count(*) from c')"},
}

// startBounds starts an interpreter for hostile code and closes it at the
// end of the test without waiting for the threads that the code left.
func startBounds(t *testing.T) *testInterpreter {
	it := startTestInterpreter(t, func(o *Options) {
		// The threads of the code may write as the test reads.
		o.Stdout, o.Stderr = new(boundsOutput), new(boundsOutput)
		o.CancelGrace = boundsGrace
	})
	t.Cleanup(func() {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		bounded(t, "the close of the interpreter", func() { it.closeContext(ctx, 0) })
	})
	return it
}

type boundsOutput struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (o *boundsOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.b.Write(p)
}

// bounded calls fn and reports whether it returned; it fails the test and
// leaves fn running when it does not.
func bounded(t *testing.T, what string, fn func()) bool {
	t.Helper()
	done := make(chan struct{})
	start := time.Now()
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
		t.Logf("%s returned after %v", what, time.Since(start).Round(time.Millisecond))
		return true
	case <-time.After(boundsWatchdog):
		t.Errorf("%s did not return in %v", what, boundsWatchdog)
		return false
	}
}

func TestRunBounds(t *testing.T) {
	for _, f := range boundsForms {
		t.Run(f.name, func(t *testing.T) {
			if f.waits && runtime.GOOS == "windows" {
				t.Skip("the cancellation does not wake the waits of Windows")
			}
			t.Parallel()
			it := startBounds(t)
			setup := "tmp = " + pyRepr(filepath.ToSlash(t.TempDir())) + "\n" + boundsPrelude + f.setup + "\n"
			if err := it.Exec(context.Background(), setup); err != nil {
				t.Fatal(tracebackOf(err))
			}
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			if f.steps == 0 && f.raises == "" {
				defer time.AfterFunc(200*time.Millisecond, func() { cancel(nil) }).Stop()
			}
			var err error
			if !bounded(t, "Run", func() {
				err = it.Run(ctx, func(th *Thread) error {
					th.SetMaxSteps(f.steps)
					err := th.Exec(f.src)
					if f.steps == 0 && f.raises != "" {
						time.AfterFunc(100*time.Millisecond, func() { cancel(nil) })
					}
					return err
				})
			}) {
				return
			}
			var exc *Exception
			if errors.As(err, &exc) && !strings.HasPrefix(f.name, "exit_") && !strings.Contains(exc.Traceback, exc.Type) {
				t.Errorf("the traceback of %s: %q", exc.Type, exc.Traceback)
			}
			switch {
			case f.raises != "":
				if exc == nil || exc.Type != f.raises && !strings.HasSuffix(exc.Type, "."+f.raises) {
					t.Errorf("Run returned %v, want the exception %s", err, f.raises)
				}
				if errors.Is(err, context.Canceled) || errors.Is(err, ErrMaxSteps) {
					t.Errorf("the error that the code raised before it was interrupted wraps the interruption: %v", err)
				}
			case f.steps != 0:
				if !errors.Is(err, ErrMaxSteps) {
					t.Errorf("Run returned %v, want ErrMaxSteps", err)
				}
			case !errors.Is(err, context.Canceled):
				t.Errorf("Run returned %v, want context.Canceled", err)
			}
		})
	}
}

func tracebackOf(err error) string {
	var exc *Exception
	if errors.As(err, &exc) {
		return exc.Traceback
	}
	return err.Error()
}

// bufferedLockHeld leaves a buffered file whose lock a daemon thread holds
// for good, which the end of the interpreter flushes.
const bufferedLockHeld = `
import io
class R(io.RawIOBase):
    def writable(self): return True
    def write(self, b):
        go.set()
        while True:
            try: time.sleep(1e6)
            except BaseException: pass
f = io.BufferedWriter(R())
f.write(b'x')
threading.Thread(target=f.flush, daemon=True).start()
go.wait()
`

// TestCloseWithHeldBuffer: what is a fatal error of the python command, a
// panic of the host's process here, is an exception that Close reports to
// sys.unraisablehook.
func TestCloseWithHeldBuffer(t *testing.T) {
	it := startTestInterpreter(t, nil)
	if err := it.Exec(context.Background(), boundsPrelude+bufferedLockHeld); err != nil {
		t.Fatal(tracebackOf(err))
	}
	bounded(t, "Close", func() { closeTestInterpreter(t, it) })
	if got := it.stderr.String(); !strings.Contains(got, "could not acquire lock for a buffered file") {
		t.Errorf("stderr: %q", got)
	}
}

// executorForms are cells that try to keep Execute, or the Close after it,
// from returning.
var executorForms = []struct{ name, src string }{
	{"format_exception", "traceback.format_exception = spin\n1/0"},
	{"format_exception_swallow", "traceback.format_exception = swallow\nwhile True: pass"},
	{"flush", "sys.stdout.flush = spin\nprint('x')"},
	{"repr", "SpinStr()"},
	{"exit", "raise SystemExit(SpinStr())"},
	{"exit_code", "class X(SystemExit):\n    code = property(spin)\nraise X()"},
	{"module_name", "class X(ModuleNotFoundError):\n    name = property(spin)\nraise X()"},
	{"atexit", "import atexit\natexit.register(spin)"},
	{"atexit_many", "import atexit\nfor i in range(200): atexit.register(swallow)"},
	{"thread", "threading.Thread(target=swallow, daemon=False).start()"},
	{"shutdown", "threading._shutdown = spin"},
	{"del", "class D:\n    def __del__(self): spin()\nd = [D() for i in range(100)]"},
	{"stdout", "class W:\n    write = flush = spin\nsys.stdout = sys.stderr = W()"},
	{"subinterpreter", "import concurrent.interpreters as I\ni = I.create()\ni.exec('import atexit\\ndef spin():\\n    while True: pass\\natexit.register(spin)')"},
	{"switch_interval", "sys.setswitchinterval(1e6)\nthreading.Thread(target=swallow, daemon=True).start()"},
	{"modules", "class M:\n    def __getattribute__(self, n): spin()\nfor i in range(100): sys.modules['m%d' % i] = M()\nsys.modules['threading'] = M()"},
	{"subinterpreter_running", "import concurrent.interpreters as I\ni = I.create()\nthreading.Thread(target=i.exec, args=('while True: pass',), daemon=False).start(); time.sleep(0.1)"},
	{"buffered", bufferedLockHeld},
	{"find_spec", "import importlib.util\nimportlib.util.find_spec = spin"},
}

func TestExecutorBounds(t *testing.T) {
	for _, f := range executorForms {
		t.Run(f.name, func(t *testing.T) {
			t.Parallel()
			e, err := NewExecutor(ExecOptions{Stdlib: stdlib.FS, NoSandbox: true, CancelGrace: boundsGrace,
				Limits: Limits{Timeout: boundsWatchdog}})
			if err != nil {
				t.Fatal(err)
			}
			if res, err := e.Execute(context.Background(), boundsPrelude); err != nil || res.Exception != nil {
				t.Fatal(err, res)
			}
			e.limits.Timeout = 500 * time.Millisecond
			if !bounded(t, "Execute", func() { _, err = e.Execute(context.Background(), f.src) }) {
				return
			}
			if err != nil {
				t.Errorf("Execute: %v", err)
			}
			if f.name == "find_spec" {
				if !bounded(t, "Modules", func() { _, err = e.Modules(context.Background()) }) {
					return
				}
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Errorf("Modules returned %v, want context.DeadlineExceeded", err)
				}
			}
			bounded(t, "Close", func() { e.Close() })
		})
	}
}

// TestTracebackWithoutPython compares the traceback that is formatted
// without Python code, for a Run whose code replaced what formats it, with
// the usual one.
func TestTracebackWithoutPython(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	carets := regexp.MustCompile(`(?m)^ +[~^]+ *\n`)
	for _, src := range []string{
		"1/0",
		"raise ValueError('x', 1)",
		"raise ValueError",
		"raise KeyError('k')",
		"raise OSError(2, 'No such file', 'name')",
		"import nosuchmodule",
		"undefined",
		"def f(): raise ValueError('a\\nb')\ntry:\n    f()\nexcept ValueError as e:\n    raise TypeError('t') from e",
		"def f(): raise ValueError('v')\ntry:\n    f()\nexcept ValueError:\n    raise TypeError('t')",
		"try:\n    raise ValueError\nexcept ValueError:\n    raise TypeError from None",
		"def f(n): return f(n - 1) if n else 1/0\nf(20)",
		"import json\njson.loads('[')",
		"class E(Exception): pass\nraise E('own')",
		"import collections\nclass E(collections.OrderedDict, Exception): pass\n1 + 'a'",
	} {
		var usual, without string
		err := it.Run(context.Background(), func(th *Thread) error {
			var exc *Exception
			if err := th.Exec(src); !errors.As(err, &exc) {
				t.Fatalf("%q raised %v", src, err)
			}
			without = vm.PyErr_FormatExceptionNoCode(th.ts, exc.Object.value, exc.Message)
			usual = th.Traceback(exc)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if usual = carets.ReplaceAllString(usual, ""); without != usual {
			t.Errorf("%q:\n%s\nwant\n%s", src, without, usual)
		}
	}
}

// TestTracebackWithoutPythonRunsNoCode formats exceptions whose every part
// is a trap.
func TestTracebackWithoutPythonRunsNoCode(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	err := it.Run(context.Background(), func(th *Thread) error {
		if err := th.Exec(`
ran = []
def trap(*a, **k):
    ran.append(a)
    return 'trap'
class M(type):
    __module__ = __name__ = property(trap)
    __getattribute__ = trap
class S(str):
    __str__ = __repr__ = __format__ = trap
class E(Exception, metaclass=M):
    __str__ = __repr__ = __getattribute__ = trap
    __cause__ = __context__ = __traceback__ = __notes__ = args = __class__ = property(trap)
class K(KeyError):
    __repr__ = __str__ = trap
def f(e, cause):
    raise e from cause
import traceback, linecache, sys
traceback.format_exception = linecache.getline = linecache.getlines = trap
sys.modules['traceback'] = sys.modules['linecache'] = None
errors = []
for e in E('a'), Exception(S('b')), KeyError(S('c')), OSError(S('d'), S('e'), S('f')), K(S('g')), Exception(S('h'), S('i')):
    try:
        f(e, E('cause'))
    except BaseException as x:
        errors.append(x)
del ran[:]
`); err != nil {
			return err
		}
		errs, err := th.Eval("errors")
		if err != nil {
			return err
		}
		n, err := th.Len(errs)
		if err != nil {
			return err
		}
		for i := range n {
			e, err := th.Item(errs, th.NewInt(int64(i)))
			if err != nil {
				return err
			}
			text := vm.PyErr_FormatExceptionNoCode(th.ts, e.value, "message")
			if !strings.Contains(text, "in f\n") || strings.Contains(text, "trap'") {
				t.Errorf("exception %d: %q", i, text)
			}
		}
		return th.Exec("assert ran == [], ran")
	})
	if err != nil {
		t.Fatal(tracebackOf(err))
	}
}

// TestTracebackWithoutPythonReadsFiles: the source lines of the traceback
// that is made without Python code come from regular files that the sandbox
// lets the code read, and from no other file, whatever name the code gives
// its source.
func TestTracebackWithoutPythonReadsFiles(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, size int) string {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("a line of "+filepath.Base(p)+"\n"+strings.Repeat("#", size)), 0o600); err != nil {
			t.Fatal(err)
		}
		return filepath.ToSlash(p)
	}
	inside, outside, big := write("in/inside", 0), write("out/outside", 0), write("in/big", 9<<20)
	format := func(t *testing.T, it *testInterpreter, name string) (text string) {
		t.Helper()
		err := it.Run(context.Background(), func(th *Thread) error {
			var exc *Exception
			err := th.Exec("exec(compile('1/0', " + pyRepr(name) + ", 'exec'))")
			if !errors.As(err, &exc) {
				return err
			}
			bounded(t, "the traceback of "+name, func() {
				text = vm.PyErr_FormatExceptionNoCode(th.ts, exc.Object.value, exc.Message)
			})
			return nil
		})
		if err != nil {
			t.Fatal(tracebackOf(err))
		}
		if !strings.HasSuffix(text, "ZeroDivisionError: division by zero\n") {
			t.Errorf("%s: %q", name, text)
		}
		return text
	}
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	for name, want := range map[string]bool{inside: true, outside: true, big: false, filepath.ToSlash(dir): false, "/dev/zero": false, "/dev/stdin": false, "": false} {
		if text := format(t, it, name); strings.Contains(text, "    a line of ") != want {
			t.Errorf("%s: %q, want its line: %v", name, text, want)
		}
	}
	if runtime.GOOS == "windows" {
		return // no sandbox
	}
	lib, err := filepath.Abs(filepath.Join("third_party", "cpython-src", "Lib"))
	if err != nil {
		t.Fatal(err)
	}
	sandboxed := startTestInterpreter(t, func(o *Options) {
		o.Sandbox = &Sandbox{Read: []string{lib, filepath.Join(dir, "in")}}
	})
	defer closeTestInterpreter(t, sandboxed)
	for name, want := range map[string]bool{inside: true, outside: false, inside + "/../../out/outside": false} {
		if text := format(t, sandboxed, name); strings.Contains(text, "    a line of ") != want {
			t.Errorf("in the sandbox, %s: %q, want its line: %v", name, text, want)
		}
	}
}

// TestTracebackInInterruptedRun: Thread.Traceback in a Run whose interrupt
// is pending runs no Python code, and the Run returns the usual text.
func TestTracebackInInterruptedRun(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	if err := it.Exec(context.Background(), "def f():\n    while True: pass\n"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	var inside string
	err := it.Run(ctx, func(th *Thread) error {
		err := th.Exec("f()")
		var exc *Exception
		if errors.As(err, &exc) {
			inside = th.Traceback(exc)
		}
		return err
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Run returned %v", err)
	}
	want := "Traceback (most recent call last):\n  File \"<string>\", line 1, in <module>\n  File \"<string>\", line 2, in f\nKeyboardInterrupt\n"
	if inside != want {
		t.Errorf("Thread.Traceback: %q, want %q", inside, want)
	}
	if got := tracebackOf(err); got != want {
		t.Errorf("the traceback after the Run: %q, want %q", got, want)
	}
}

// TestRunsAfterBounds: a Run that a hostile formatter kept until the end of
// its allowance leaves an interpreter that works, with its next Run
// unbounded again.
func TestRunsAfterBounds(t *testing.T) {
	it := startTestInterpreter(t, func(o *Options) { o.CancelGrace = -1 })
	defer closeTestInterpreter(t, it)
	if err := it.Exec(context.Background(), "import traceback\nusual = traceback.format_exception\ndef spin(e):\n    while True: pass\n"); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		var err error
		ok := bounded(t, "Run", func() {
			err = it.Exec(ctx, "traceback.format_exception = spin\nwhile True: pass")
		})
		cancel()
		if !ok {
			return
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Run returned %v", err)
		}
		if err := it.Exec(context.Background(), "for i in range(3_000_000): pass\ntraceback.format_exception = usual"); err != nil {
			t.Fatalf("the Run after it: %v", tracebackOf(err))
		}
	}
}

// TestWaitsThatEnd runs waits that end by themselves, which a Run whose ctx
// can be done makes in another way than one whose ctx cannot.
func TestWaitsThatEnd(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the waits of darwin and linux")
	}
	const later = `
import threading, time, os
def later(f, *a):
    def run():
        time.sleep(0.05)
        f(*a)
    t = threading.Thread(target=run)
    t.start()
    return t
def put(p, data):
    with open(p, 'wb') as f: f.write(data)
def get(p):
    with open(p, 'rb') as f: return f.read()
`
	for name, src := range map[string]string{
		"flock":    "import fcntl\nn = os.path.join(tmp, 'f')\na = open(n, 'w'); b = open(n)\nfcntl.flock(a, fcntl.LOCK_EX)\nlater(fcntl.flock, a, fcntl.LOCK_UN)\nfcntl.flock(b, fcntl.LOCK_EX)\nfcntl.flock(b, fcntl.LOCK_UN)\nfcntl.lockf(a, fcntl.LOCK_EX); fcntl.lockf(a, fcntl.LOCK_UN)",
		"os.open":  "p = os.path.join(tmp, 'o'); os.mkfifo(p)\nt = later(put, p, b'x')\nfd = os.open(p, os.O_RDONLY)\nassert os.read(fd, 10) == b'x'\nos.close(fd); t.join()",
		"open":     "p = os.path.join(tmp, 'p'); os.mkfifo(p)\nt = later(put, p, b'x')\nassert get(p) == b'x'\nt.join()\nt = later(get, p)\nput(p, b'y')\nt.join()",
		"sqlite":   "import sqlite3\np = os.path.join(tmp, 'db')\na = sqlite3.connect(p, isolation_level=None, check_same_thread=False)\na.execute('create table t(x)'); a.execute('begin exclusive')\nt = later(a.execute, 'commit')\nb = sqlite3.connect(p, timeout=60)\nb.execute('insert into t values (1)'); b.commit(); t.join()\nassert a.execute('select * from t').fetchall() == [(1,)]\nassert b.execute('pragma busy_timeout').fetchone() == (60000,)",
		"semlock":  "import _multiprocessing\ns = _multiprocessing.SemLock(1, 0, 1, '/orochi_waits_%d' % os.getpid(), True)\nlater(s.release)\nassert s.acquire()\nassert not s.acquire(True, 0.05)",
		"imports":  "import _imp\ngo = threading.Event()\ndef hold():\n    _imp.acquire_lock(); go.set(); time.sleep(0.05); _imp.release_lock()\nthreading.Thread(target=hold).start(); go.wait()\nimport colorsys",
		"warnings": "import _warnings, warnings\ngo = threading.Event()\ndef hold():\n    _warnings._acquire_lock(); go.set(); time.sleep(0.05); _warnings._release_lock()\nthreading.Thread(target=hold).start(); go.wait()\nwarnings.simplefilter('ignore'); warnings.warn('x')",
		"rlock":    "c = threading.Condition()\ndef notify():\n    with c:\n        c.notify(); time.sleep(0.05)\nwith c:\n    later(notify)\n    assert c.wait(60)\n    assert c._is_owned()",
	} {
		t.Run(name, func(t *testing.T) {
			for _, cancellable := range []bool{false, true} {
				it := startTestInterpreter(t, nil)
				ctx := context.Background()
				if cancellable {
					var cancel context.CancelFunc
					ctx, cancel = context.WithCancel(ctx)
					defer cancel()
				}
				var err error
				if !bounded(t, "Run", func() {
					err = it.Exec(ctx, "tmp = "+pyRepr(t.TempDir())+later+src)
				}) {
					return
				}
				if err != nil {
					t.Error(tracebackOf(err))
				}
				closeTestInterpreter(t, it)
			}
		})
	}
}

// TestSQLiteAfterInterrupt: a connection whose statement the end of ctx
// interrupted, while it ran or while it waited for the database, works on
// and has the timeout that it had.
func TestSQLiteAfterInterrupt(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	if err := it.Exec(context.Background(), `
import sqlite3
p = `+pyRepr(filepath.ToSlash(filepath.Join(t.TempDir(), "db")))+`
a = sqlite3.connect(p, isolation_level=None, check_same_thread=False)
a.execute('create table t(x)')
b = sqlite3.connect(p, timeout=1000, isolation_level=None, check_same_thread=False)
a.execute('begin exclusive')
`); err != nil {
		t.Fatal(tracebackOf(err))
	}
	for _, src := range []string{
		"b.execute('insert into t values (1)')",
		"b.executescript('insert into t values (1)')",
		"a.execute('with recursive c(x) as (select 1 union all select x+1 from c) select count(*) from c')",
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		var err error
		ok := bounded(t, "Run", func() { err = it.Exec(ctx, src) })
		cancel()
		if !ok {
			return
		}
		var exc *Exception
		if !errors.Is(err, context.DeadlineExceeded) || !errors.As(err, &exc) || exc.Type != "KeyboardInterrupt" {
			t.Errorf("%s: %v, want the interrupt", src, err)
		}
	}
	if err := it.Exec(context.Background(), `
a.execute('insert into t values (2)')
a.execute('commit')
b.execute('insert into t values (3)')
assert b.execute('select x from t order by x').fetchall() == [(2,), (3,)]
assert b.execute('pragma busy_timeout').fetchone() == (1000000,)
a.close(); b.close()
`); err != nil {
		t.Error(tracebackOf(err))
	}
}
