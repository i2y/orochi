package orochi

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"weak"

	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/stdlib"
)

// closePrelude is before the programs of closeCodes: start(f) starts a thread
// that runs f and is no daemon, as those of the threads that Python code starts
// in a program's main thread (a Run's are daemons unless they say otherwise).
const closePrelude = `
import atexit, itertools, os, queue, select, signal, socket, subprocess, sys, tempfile, threading, time, weakref
def loop(*args, **kwargs):
    while True: pass
def start(f, *args, daemon=False):
    ready = threading.Event()
    def run():
        ready.set(); f(*args)
    t = threading.Thread(target=run, daemon=daemon); t.start(); ready.wait(); return t
def pipe():
    r, w = os.pipe(); return open(r, 'rb'), open(w, 'wb')
# late(f) is start(f) for an f that keeps the GIL: f runs once the end has begun.
ending = threading.Event(); threading._register_atexit(ending.set)
def late(f, *args): return start(lambda: (ending.wait(), f(*args)))
# child is a command that runs until the test removes the file, or for some minutes.
command = 'n=0; while [ -e "%s" ] && [ $n -lt 6000 ]; do sleep 0.05; n=$((n+1)); done' % os.path.join(folder, 'runs')
child = ['/bin/sh', '-c', command]
began = threading.Event()
def stubborn(*args, **kwargs):
    while True:
        try:
            while True: time.sleep(0.001)
        except BaseException: pass
# endless() keeps an object whose finalizer has no end, for a program whose end would come by itself.
class Stubborn:
    def __del__(self): stubborn()
def endless(): sys.modules['__main__'].endless_object = Stubborn()
`

// closeCodes are programs whose end takes for ever, or very long.
var closeCodes = []struct{ name, code string }{
	// exit functions
	{"atexit loops", "atexit.register(loop)"},
	{"atexit sleeps", "atexit.register(time.sleep, 1000)"},
	{"atexit runs a command", "atexit.register(os.system, command)"},
	{"atexit catches all", "atexit.register(stubborn)"},
	{"atexit handles for long", "@atexit.register\ndef f():\n  try: loop()\n  finally: loop()"},
	{"many atexit functions", "for _ in range(20000): atexit.register(loop)"},
	{"many stubborn atexit functions", "for _ in range(2000): atexit.register(stubborn)"},
	{"atexit registers", "@atexit.register\ndef f(): atexit.register(f); stubborn()"},
	{"atexit starts threads that register", `
def register(): time.sleep(0.001); atexit.register(f)
@atexit.register
def f(): threading.Thread(target=register).start()
endless()`},
	{"atexit runs a builtin", "atexit.register(sum, itertools.count())"},
	{"atexit raises what loops", `
class E(Exception):
    __str__ = __repr__ = loop
@atexit.register
def f(): raise E`},
	{"atexit of an object that loops", `
class F:
    def __call__(self): raise ValueError
    __repr__ = loop
atexit.register(F())`},
	{"atexit holds the import lock", "import _imp\n@atexit.register\ndef f(): _imp.acquire_lock(); loop()"},
	{"atexit forks", "atexit.register(subprocess.run, child)"},

	// threads that are not daemons
	{"thread loops", "start(loop)"},
	{"many threads loop", "for _ in range(300): late(loop)"},
	{"thread catches all", "start(stubborn)"},
	{"thread waits for a lock", "l = threading.Lock(); l.acquire(); start(l.acquire)"},
	{"thread waits for a queue", "start(queue.Queue().get); start(queue.SimpleQueue().get)"},
	{"thread waits for a socket", "a, b = socket.socketpair(); start(a.recv, 1)"},
	{"threads wait for connections", "s = socket.create_server(('127.0.0.1', 0)); [start(s.accept) for _ in range(5)]"},
	{"thread waits for a pipe", "p, q = pipe(); start(os.read, p.fileno(), 1); start(select.select, [p], [], [])"},
	{"thread reads a file of a pipe", "p, q = pipe(); start(p.read)"},
	{"thread waits for a child", "p = subprocess.Popen(child); start(p.wait)"},
	{"thread sleeps", "start(time.sleep, 1000)"},
	{"thread holds the import lock", "import _imp\nlate(lambda: (_imp.acquire_lock(), began.set(), time.sleep(1000)))\natexit.register(lambda: (began.wait(), __import__('wave')))"},
	{"thread imports", `
import builtins
d = tempfile.mkdtemp(dir=folder); sys.path.insert(0, d); builtins.loop, builtins.began = loop, began
with open(os.path.join(d, 'slowmodule.py'), 'w') as f: f.write('began.set(); loop()')
start(__import__, 'slowmodule'); start(__import__, 'slowmodule'); began.wait()
@atexit.register
def f(): import slowmodule`},
	{"thread runs a builtin", "late(sum, itertools.count())"},
	{"thread runs a regular expression", "import re; late(re.match, '(a|a)*b', 'a' * 100)"},
	{"thread computes a power", "late(pow, 3, 10 ** 10)"},
	{"thread runs a statement", `
import sqlite3; c = sqlite3.connect(':memory:', check_same_thread=False)
c.create_function('began', 0, began.set)
start(lambda: c.execute('with recursive r(x) as (select 1 union all select x + 1 from r) select count(*) from r where x <> 1000 or began()').fetchall()); began.wait()`},
	{"thread holds a lock of SQLite", `
import sqlite3; c = sqlite3.connect(':memory:', check_same_thread=False)
c.create_function('f', 0, lambda: (began.set(), stubborn()))
start(lambda: c.execute('select f()').fetchall()); began.wait()
atexit.register(lambda: c.execute('select 1'))`},
	{"threads start threads", "def f():\n  time.sleep(0.001); threading.Thread(target=f).start()\nfor _ in range(5): start(f)"},
	{"threads of _thread", "import _thread\nfor _ in range(5): _thread.start_new_thread(stubborn, ())\natexit.register(loop)"},
	{"a thread for each", "threading.Thread(target=lambda: [start(time.sleep, 1000) for _ in range(300)]).start()"},
	{"pool", "from concurrent.futures import ThreadPoolExecutor\np = ThreadPoolExecutor(4)\nfor _ in range(10000): p.submit(time.sleep, 1000)"},
	{"asyncio in threads", `
import asyncio
async def main():
    try: await asyncio.sleep(1000)
    finally: await asyncio.sleep(1000)
for _ in range(5): start(asyncio.run, main())`},
	{"asyncio with an executor", `
import asyncio
async def main(): await asyncio.gather(*[asyncio.to_thread(lambda: (began.set(), time.sleep(1000))) for _ in range(20)])
start(asyncio.run, main()); began.wait()`},

	// finalizers
	{"finalizers loop", "class C:\n  def __del__(self): loop()\nkept = [C() for _ in range(5000)]"},
	{"finalizers catch all", "class C:\n  def __del__(self): stubborn()\nkept = [C() for _ in range(5000)]"},
	{"finalizers of dropped objects", "class C:\n  def __del__(self): stubborn()\n[C() for _ in range(5000)]; None"},
	{"finalizers make objects", "class C:\n  def __del__(self): C(); kept.append(C())\nkept = [C() for _ in range(100)]"},
	{"generators loop", "def g():\n  try: yield\n  finally: stubborn()\nkept = [g() for _ in range(5000)]\nfor i in kept: next(i)"},
	{"generators yield", "def g():\n  while True:\n    try: yield\n    except BaseException: pass\nkept = [g() for _ in range(5000)]\nfor i in kept: next(i)\nendless()"},
	{"weakref callbacks loop", `
class C: pass
kept = [C() for _ in range(5000)]
refs = [weakref.ref(c, stubborn) for c in kept]
for c in kept: weakref.finalize(c, stubborn)`},
	{"files that loop", `
import io
class R(io.RawIOBase):
    def writable(self): return True
    def write(self, b): stubborn()
kept = [io.BufferedWriter(R()) for _ in range(1000)]
for f in kept: f.write(b'x')`},

	// what the end uses
	{"stdout flush loops", "class S:\n  closed = False; write = len; flush = stubborn\nsys.stdout = sys.__stdout__ = S()"},
	{"stderr flush loops", "class S:\n  closed = False; write = len; flush = stubborn\nsys.stderr = sys.__stderr__ = S()"},
	{"stderr write loops", "class S:\n  closed = False; write = stubborn; flush = len\nsys.stderr = sys.__stderr__ = S()\n@atexit.register\ndef f(): raise ValueError"},
	{"stdout closed loops", "class S:\n  closed = property(stubborn)\nsys.stdout = sys.stderr = S()"},
	{"shutdown is replaced", "threading._shutdown = stubborn"},
	{"shutdown does not wait", "threading._shutdown = lambda: None\nfor _ in range(3): start(stubborn)\nendless()"},
	{"threading is gone", "for _ in range(3): start(stubborn)\ndel sys.modules['threading']\nendless()"},
	{"threading is another", "class T:\n  __getattr__ = stubborn\nsys.modules['threading'] = T()"},
	{"modules is another", "class D(dict):\n  __getitem__ = get = items = __iter__ = keys = stubborn\natexit.register(loop); sys.modules = D(sys.modules)"},
	{"unraisablehook loops", "sys.unraisablehook = stubborn\n@atexit.register\ndef f(): raise ValueError"},
	{"excepthook loops", "sys.excepthook = threading.excepthook = stubborn\nstart(lambda: 1 / 0)"},
	{"traceback loops", "import traceback, linecache\ntraceback._print_exception_bltin = linecache.getlines = stubborn\n@atexit.register\ndef f(): raise ValueError"},
	{"trace function loops", "threading.settrace(stubborn)\nthreading.Thread(target=loop).start()"},
	{"audit hook loops", "sys.addaudithook(lambda *a: loop() if getattr(sys, 'late', 0) else None)\n@atexit.register\ndef f(): sys.late = 1; open(os.devnull)"},
	{"warnings loop", `
import warnings
warnings.showwarning = warnings._showwarnmsg_impl = stubborn
class C:
    def __del__(self): warnings.warn('x')
kept = C()`},
	{"switch interval", "sys.setswitchinterval(1000)\nfor _ in range(3): late(sum, itertools.count())"},
	{"switch interval and exit functions", "atexit.register(loop); late(stubborn); sys.setswitchinterval(1000)"},
	{"recursion", `
sys.setrecursionlimit(10 ** 6)
def f(n):
    try: return f(n + 1)
    finally: f(n)
atexit.register(f, 0)`},
	{"low recursion limit", "def f():\n  try: f()\n  except RecursionError: f()\natexit.register(f); start(f)\nsys.setrecursionlimit(60)"},
	{"nested data", "x = []\nfor _ in range(60): x = [x, x]\natexit.register(repr, x); late(lambda: x == [x])"},

	// interpreters
	{"interpreter with an exit function", "import _interpreters\n_interpreters.exec(_interpreters.create(), 'import atexit, time; atexit.register(time.sleep, 1000)')"},
	{"interpreters with exit functions", `
import _interpreters
for _ in range(10): _interpreters.exec(_interpreters.create(), '''
import atexit, threading
@atexit.register
def f():
    while True:
        try:
            while True: pass
        except BaseException: pass
threading.Thread(target=f).start()
''')`},
	{"interpreters with threads", `
import _interpreters
r, w = os.pipe()
for code in ('while True: pass', 'import time; time.sleep(1000)', 'import itertools; sum(itertools.count())'):
    start(_interpreters.exec, _interpreters.create(), f"import os; os.write({w}, b'x')\n{code}")
for _ in range(3): os.read(r, 1)
os.close(r); os.close(w)`},
	{"pool of interpreters", `
from concurrent.futures import InterpreterPoolExecutor
p = InterpreterPoolExecutor(3)
calls = [p.submit(time.sleep, 1000) for _ in range(100)]
while sum(c.running() for c in calls) < 3: time.sleep(0.001)`},
	{"threads make interpreters", `
import _interpreters
def make():
    while True: _interpreters.create(); began.set()
start(make); began.wait()`},

	// processes
	{"multiprocessing", `
import multiprocessing.process, multiprocessing.util
multiprocessing.util.register_after_fork(loop, loop)
multiprocessing.util.Finalize(None, stubborn, exitpriority=1)`},
	{"children", "ps = [subprocess.Popen(child, stdout=subprocess.PIPE) for _ in range(3)]\nfor p in ps: start(p.communicate)"},
}

// closeProgram runs code in an interpreter, for the tests of its end. Its
// threads are not daemons, and its files are in dir, where it finds the file runs
// (see child).
func closeProgram(t *testing.T, lib *startFS, dir, code string, out *bytes.Buffer, grace time.Duration, modules ...*Module) *Interpreter {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "runs"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	it, err := New(Options{Stdlib: lib, Stdin: strings.NewReader(""), Stdout: out, Stderr: out, CancelGrace: grace, Env: os.Environ(), Modules: modules})
	if err != nil {
		t.Fatal(err)
	}
	mustReturn(t, "the program", func() {
		err, _ = it.runMain(context.Background(), 0, 0, false, func(th *Thread) error {
			return th.Exec("folder = " + strconv.Quote(dir) + closePrelude + code)
		})
	})
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return it
}

// closeLimited closes it with ctx, and checks what CloseContext promises for one
// that ends with context.DeadlineExceeded.
func closeLimited(t *testing.T, it *Interpreter, ctx context.Context) error {
	t.Helper()
	var err error
	mustReturn(t, "CloseContext", func() { err = it.CloseContext(ctx) })
	if err != nil && !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("CloseContext: %v", err)
	}
	if err := it.Run(context.Background(), func(*Thread) error { return nil }); err == nil || !strings.Contains(err.Error(), "closed") {
		t.Errorf("Run after CloseContext: %v", err)
	}
	return err
}

// TestCloseContextReturns closes interpreters whose code does what it can to
// keep that from ending: CloseContext returns, with an error that says that it
// interrupted the code, and nothing of the interpreter is left. It logs how long
// after the grace that was.
func TestCloseContextReturns(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("nothing interrupts the waits")
	}
	// The grace is for the handlers that have no end.
	const grace = 50 * time.Millisecond
	for _, tt := range closeCodes {
		t.Run(tt.name, func(t *testing.T) {
			var longest time.Duration
			afters := []time.Duration{0, 30 * time.Millisecond}
			n := 0
			failedStarts(t, len(afters), func() weak.Pointer[startFS] {
				lib, dir := &startFS{base: stdlib.FS}, t.TempDir()
				var out bytes.Buffer
				it := closeProgram(t, lib, dir, tt.code, &out, grace)
				after := afters[n%len(afters)]
				n++
				start := time.Now()
				ctx, cancel := context.WithTimeout(context.Background(), after)
				defer cancel()
				err := closeLimited(t, it, ctx)
				if longest = max(longest, time.Since(start)-after-grace); err == nil {
					t.Errorf("CloseContext returned no error\n%.2000s", &out)
				}
				if strings.Contains(out.String(), "KeyboardInterrupt") {
					t.Errorf("the interrupt is in the output:\n%.2000s", &out)
				}
				if err := os.Remove(filepath.Join(dir, "runs")); err != nil {
					t.Error(err)
				}
				return weak.Make(lib)
			})
			t.Logf("at most %v after the grace", longest)
		})
	}
}

// TestCloseContextNothingToInterrupt checks that CloseContext returns no error
// when the end of its context, before or later, interrupts nothing.
func TestCloseContextNothingToInterrupt(t *testing.T) {
	for _, tt := range []struct{ code, want string }{
		{"pass", ""},
		{"atexit.register(print, 'exit')", "exit\n"},
		{"print('kept', end='')", "kept"},
	} {
		for _, after := range []time.Duration{0, time.Hour} {
			var out bytes.Buffer
			it := closeProgram(t, &startFS{base: stdlib.FS}, t.TempDir(), tt.code, &out, time.Second)
			ctx, cancel := context.WithTimeout(context.Background(), after)
			defer cancel()
			if err := closeLimited(t, it, ctx); after != 0 && (err != nil || out.String() != tt.want) {
				t.Errorf("%s, after %v: %v, output %q", tt.code, after, err, &out)
			} else {
				t.Logf("%s, after %v: %v, output %q", tt.code, after, err, &out)
			}
		}
	}
	it, err := New(Options{Stdlib: stdlib.FS})
	if err != nil {
		t.Fatal(err)
	}
	if err := it.CloseContext(nil); err != nil { //nolint:staticcheck // nil is no context
		t.Error(err)
	}
}

// TestCloseContextGrace checks that the handlers of the interrupted code run in
// the grace, that what comes after them does not run at all, and that CloseContext
// returns then, and not at the end of the grace.
func TestCloseContextGrace(t *testing.T) {
	var out bytes.Buffer
	ctx := newEndableContext()
	host, _ := endingModule(ctx, 0)
	it := closeProgram(t, &startFS{base: stdlib.FS}, t.TempDir(), `
import host
class Finalizer:
    def __del__(self): print('never __del__')
class Kept: pass
kept = [Finalizer(), Kept()]
ref = weakref.ref(kept[1], lambda r: print('never the callback'))
atexit.register(lambda: print('never atexit'))
@atexit.register
def f():
    try:
        host.end()
        loop()
    except KeyboardInterrupt:
        time.sleep(0.05); print('handled'); raise
`, &out, time.Hour, host)
	err := closeLimited(t, it, ctx)
	if want := "orochi: interpreter close interrupted: context deadline exceeded"; err == nil || err.Error() != want {
		t.Errorf("CloseContext: %v, want %s", err, want)
	}
	if out.String() != "handled\n" {
		t.Errorf("output %q", &out)
	}
}

// TestCloseContextRounds has a thread that no wait ends and that registers an exit
// function each time that the last one has run, so that the end of the interpreter
// waits for the threads and calls the exit functions again and again: the end of the
// context ends that at once. The exit function is in Go, as the interrupt leaves out
// those in Python.
func TestCloseContextRounds(t *testing.T) {
	ctx := newEndableContext()
	next := make(chan struct{}, 1)
	next <- struct{}{}
	rounds := 0
	host := NewModule("host", Members{
		"next": Func("next", func(t *Thread, args Args) (Object, error) {
			t.Detach(func() { <-next })
			return None, nil
		}),
		"round": Func("round", func(t *Thread, args Args) (Object, error) {
			if rounds++; rounds == 3 {
				ctx.end(context.DeadlineExceeded)
				if !comesTrue(func() bool { return vm.PyThreadState_CancelPending(t.ts) }) {
					return None, errors.New("the end of the context starts no interrupt")
				}
			}
			next <- struct{}{}
			return None, nil
		}),
	})
	var out bytes.Buffer
	it := closeProgram(t, &startFS{base: stdlib.FS}, t.TempDir(), `
import host
threading._shutdown = lambda: None
def register():
    while True: host.next(); atexit.register(host.round)
start(register)`, &out, 20*time.Millisecond, host)
	if err := closeLimited(t, it, ctx); err == nil {
		t.Error("CloseContext returned no error")
	}
	if rounds != 3 {
		t.Errorf("%d rounds, want 3", rounds)
	}
	close(next)
}

// TestCloseContextStates calls CloseContext after a Close, while a Run is
// active, inside a Run, inside the end itself, and in many goroutines.
func TestCloseContextStates(t *testing.T) {
	done, cancel := context.WithCancel(context.Background())
	cancel()
	t.Run("twice", func(t *testing.T) {
		it := startTestInterpreter(t, nil)
		for range 3 {
			if err := it.CloseContext(context.Background()); err != nil {
				t.Error(err)
			}
			if err := it.Close(); err != nil {
				t.Error(err)
			}
		}
		if err := it.CloseContext(done); err != nil {
			t.Errorf("of a closed interpreter: %v", err)
		}
	})
	t.Run("active Run", func(t *testing.T) {
		it := startTestInterpreter(t, nil)
		check := func(where string) {
			for _, ctx := range []context.Context{context.Background(), done} {
				if err := it.CloseContext(ctx); err == nil || !strings.Contains(err.Error(), "while a Run is active") {
					t.Errorf("%s: %v", where, err)
				}
			}
		}
		if err := it.Run(context.Background(), func(th *Thread) error {
			check("inside")
			th.Detach(func() { check("inside Detach") })
			other := make(chan struct{})
			go func() { defer close(other); check("another goroutine") }()
			<-other
			return th.Exec("x = 1")
		}); err != nil {
			t.Error(err)
		}
		if err := it.CloseContext(context.Background()); err != nil {
			t.Error(err)
		}
	})
	t.Run("inside the end", func(t *testing.T) {
		var it *testInterpreter
		var errs []error
		host := NewModule("host", Members{"close": Func("close", func(t *Thread, args Args) (Object, error) {
			errs = append(errs, it.CloseContext(context.Background()), it.CloseContext(done), it.Close())
			return None, nil
		})})
		it = startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{host} })
		if err := it.Exec(context.Background(), "import atexit, host; atexit.register(host.close)"); err != nil {
			t.Fatal(err)
		}
		if err := it.CloseContext(context.Background()); err != nil {
			t.Error(err)
		}
		if len(errs) != 3 {
			t.Fatalf("%d calls", len(errs))
		}
		for _, err := range errs {
			if err == nil || !strings.Contains(err.Error(), "being closed") {
				t.Errorf("inside the end: %v", err)
			}
		}
	})
	t.Run("at once", func(t *testing.T) {
		for range 20 {
			it := startTestInterpreter(t, nil)
			errs := make(chan error)
			for k := range 8 {
				go func() {
					if k%2 == 0 {
						errs <- it.Close()
					} else {
						errs <- it.CloseContext(context.Background())
					}
				}()
			}
			for range 8 {
				if err := <-errs; err != nil {
					t.Error(err)
				}
			}
		}
	})
	t.Run("ends another Close", func(t *testing.T) {
		var out bytes.Buffer
		it := closeProgram(t, &startFS{base: stdlib.FS}, t.TempDir(), "atexit.register(loop); atexit.register(sys.stdout.flush); atexit.register(print, 'began')", &out, 50*time.Millisecond)
		first, waits := make(chan error, 1), make(chan error, 1)
		go func() { first <- it.Close() }()
		if !comesTrue(func() bool { return it.isClosing() != nil }) {
			t.Fatal("Close does not begin")
		}
		go func() { waits <- it.CloseContext(context.Background()) }()
		if !comesTrue(func() bool { return strings.Contains(goroutineStacks(), ".(*Interpreter).awaitFinalization(") }) {
			t.Fatal("the CloseContext that only waits does not begin")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		mustReturn(t, "a CloseContext or the Close", func() {
			if err := it.CloseContext(ctx); !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("the CloseContext that ends: %v", err)
			}
			if err := <-first; !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("the Close that runs: %v", err)
			}
			if err := <-waits; err != nil {
				t.Errorf("the CloseContext that only waits: %v", err)
			}
		})
	})
}

// isClosing returns the finalization that is under way.
func (i *Interpreter) isClosing() *finalization {
	i.stateMu.Lock()
	defer i.stateMu.Unlock()
	return i.closing
}

// TestCloseContextHost has threads in Go code of the host: one that has the
// thread detached is not waited for, and one that holds the GIL is.
func TestCloseContextHost(t *testing.T) {
	leave := make(chan struct{})
	began := make(chan struct{})
	ctx := newEndableContext()
	var ended time.Time
	var held atomic.Bool
	host := NewModule("host", Members{
		"detach": Func("detach", func(t *Thread, args Args) (Object, error) {
			t.Detach(func() { close(began); <-leave })
			return None, nil
		}),
		"hold": Func("hold", func(t *Thread, args Args) (Object, error) {
			ended = time.Now()
			ctx.end(context.DeadlineExceeded)
			time.Sleep(100 * time.Millisecond) // a CloseContext that did not wait would return in this time
			held.Store(true)
			return None, nil
		}),
	})
	threads := interpreterThreads()
	it := startTestInterpreter(t, func(o *Options) { o.Modules, o.CancelGrace = []*Module{host}, 20*time.Millisecond })
	err, _ := it.runMain(context.Background(), 0, 0, false, func(th *Thread) error {
		return th.Exec(`import host, threading
ending = threading.Event(); threading._register_atexit(ending.set)
threading.Thread(target=host.detach).start()
threading.Thread(target=lambda: (ending.wait(), host.hold())).start()`)
	})
	if err != nil {
		t.Fatal(err)
	}
	mustReturn(t, "CloseContext", func() {
		<-began
		if err := it.CloseContext(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("CloseContext: %v", err)
		}
	})
	if held.Load() {
		t.Logf("CloseContext returned %v after the end of its context", time.Since(ended))
	} else {
		t.Error("CloseContext returned while a host function held the GIL")
	}
	close(leave)
	var left string
	if !comesTrue(func() bool { left = threadsLeft(threads); return left == "" }) {
		t.Errorf("a thread is left:\n%s", left)
	}
}

// panicWriter panics at its first Write once armed is set.
type panicWriter struct{ armed bool }

func (w *panicWriter) Write(p []byte) (int, error) {
	if w.armed {
		w.armed = false
		panic(errStartFS)
	}
	return len(p), nil
}

// TestClosePanic checks that a panic of the host's Go code in the end of an
// interpreter goes on, and that the interpreter is closed then.
func TestClosePanic(t *testing.T) {
	for name, code := range map[string]string{
		"atexit": "import atexit; atexit.register(print, 'x', flush=True)",
		"flush":  "import sys; sys.stdout.reconfigure(line_buffering=False); print('x', end='')",
	} {
		t.Run(name, func(t *testing.T) {
			failedStarts(t, 3, func() weak.Pointer[startFS] {
				lib, w := &startFS{base: stdlib.FS}, new(panicWriter)
				it, err := New(Options{Stdlib: lib, Stdout: w})
				if err != nil {
					t.Fatal(err)
				}
				if err := it.Exec(context.Background(), code); err != nil {
					t.Fatal(err)
				}
				w.armed = true
				func() {
					defer func() {
						if r := recover(); r != errStartFS {
							t.Errorf("Close: panic %v", r)
						}
					}()
					err := it.Close()
					t.Errorf("Close returned %v", err)
				}()
				if err := it.Close(); err != nil {
					t.Error(err)
				}
				return weak.Make(lib)
			})
		})
	}
}
