package greenlet_test

import (
	"context"
	"errors"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/greenlet"
	"github.com/i2y/orochi/stdlib"
)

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

// waiting makes greenlets that wait: three in a list, one of which holds a
// function of the host on its stack, and says when their code ends.
const waiting = `
import greenlet, host
def waits(name):
    try:
        greenlet.getcurrent().parent.switch(name)
    finally:
        host.log(name + " ends")
def calls(name):
    host.call(lambda: waits(name))
gs = [greenlet.greenlet(waits), greenlet.greenlet(calls), greenlet.greenlet(waits)]
host.log(" ".join(g.switch(n) for g, n in zip(gs, "abc")))
`

// host is a module for the programs of the tests.
type host struct {
	mu  sync.Mutex // after a fault the deferred functions of several threads run at a time
	log []string
	it  *orochi.Interpreter
	// cancel is what host.cancel() calls.
	cancel context.CancelFunc
}

func (h *host) says(s string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.log = append(h.log, s)
}

func (h *host) module() *orochi.Module {
	return orochi.NewModule("host", orochi.Members{
		"log": orochi.Func("log", func(t *orochi.Thread, args orochi.Args) (orochi.Object, error) {
			s, err := t.Str(args.Arg(0))
			h.says(s)
			return orochi.None, err
		}),
		"call": orochi.Func("call", func(t *orochi.Thread, args orochi.Args) (orochi.Object, error) {
			defer h.says("call ends")
			return t.Call(args.Arg(0))
		}),
		"cancel": orochi.Func("cancel", func(t *orochi.Thread, args orochi.Args) (orochi.Object, error) {
			h.cancel()
			return orochi.None, nil
		}),
		"panics": orochi.Func("panics", func(t *orochi.Thread, args orochi.Args) (orochi.Object, error) {
			panic(errHost)
		}),
		"exits": orochi.Func("exits", func(t *orochi.Thread, args orochi.Args) (orochi.Object, error) {
			runtime.Goexit()
			return orochi.None, nil
		}),
		"nested": orochi.Func("nested", func(t *orochi.Thread, args orochi.Args) (orochi.Object, error) {
			if err := h.it.Exec(context.Background(), "pass"); err != nil {
				return orochi.Object{}, err
			}
			return orochi.None, nil
		}),
		"detached": orochi.Func("detached", func(t *orochi.Thread, args orochi.Args) (orochi.Object, error) {
			var err error
			t.Detach(func() { err = h.it.Exec(context.Background(), "import host; host.log('another Run')") })
			return orochi.None, err
		}),
	})
}

var errHost = errors.New("the host's error")

func newHost(t *testing.T, opts orochi.Options) *host {
	t.Helper()
	h := &host{}
	opts.Modules = append(opts.Modules, h.module())
	opts.Stdlib = stdlib.FS
	it, err := orochi.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	h.it = it
	return h
}

func (h *host) takeLog() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := strings.Join(h.log, ", ")
	h.log = nil
	return s
}

// TestRunEndsGreenlets: the greenlets that wait when a Run ends get GreenletExit,
// or the interrupt when the Run was cancelled or is over its steps, and their
// handlers run. No goroutine stays in any case, before the interpreter is closed.
func TestRunEndsGreenlets(t *testing.T) {
	const all = "a b c, a ends, b ends, call ends, c ends"
	for _, test := range []struct {
		name  string
		end   string // what the program does then
		want  string
		err   error
		steps int64
	}{
		{name: "returns", want: all},
		{name: "raises", end: "raise ValueError", want: all},
		{name: "keeps them in a cycle", end: "gs[0].x = gs", want: all},
		{name: "cancelled", end: "host.cancel()\nwhile True: pass", want: all, err: context.Canceled},
		{name: "over its steps", end: "while True: pass", want: all, err: orochi.ErrMaxSteps, steps: 10000},
		{name: "cancelled in a greenlet", end: `
def loops():
    host.cancel()
    while True: pass
greenlet.greenlet(loops).switch()`, want: all, err: context.Canceled},
	} {
		t.Run(test.name, func(t *testing.T) {
			// The handlers end, however long they take.
			h := newHost(t, orochi.Options{CancelGrace: time.Hour})
			if err := h.it.Exec(context.Background(), "import greenlet"); err != nil {
				t.Fatal(err)
			}
			before := runtime.NumGoroutine()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			h.cancel = cancel
			err := h.it.Run(ctx, func(th *orochi.Thread) error {
				if err := th.Exec(waiting); err != nil {
					return err
				}
				if test.steps != 0 {
					th.SetMaxSteps(test.steps)
				}
				return th.Exec(test.end)
			})
			if test.err != nil && !errors.Is(err, test.err) {
				t.Errorf("the error is %v, want %v", err, test.err)
			}
			if got := h.takeLog(); got != test.want {
				t.Errorf("got %s\nwant %s", got, test.want)
			}
			waitGoroutines(t, before)
			if err := h.it.Exec(context.Background(), "host.log(str([g.dead for g in gs]))"); err != nil {
				t.Error(err)
			}
			if got, want := h.takeLog(), "[True, True, True]"; got != want {
				t.Errorf("got %s\nwant %s", got, want)
			}
			if err := h.it.Close(); err != nil {
				t.Error(err)
			}
		})
	}
}

// TestCancelledRunReleases: what a greenlet of a cancelled Run holds in the middle
// of a builtin or an import is free afterwards, also when its handlers do not end
// within the grace, or switch away.
func TestCancelledRunReleases(t *testing.T) {
	for _, handler := range []string{"raise", "while True: pass", "main.switch()", "pass"} {
		t.Run(handler, func(t *testing.T) {
			h := newHost(t, orochi.Options{CancelGrace: 50 * time.Millisecond})
			err := h.it.Exec(context.Background(), `
import io, sqlite3, sys, zlib
from greenlet import greenlet, getcurrent

def switches(what):
    try:
        main.switch(what)
    except BaseException:
        `+handler+`

con = sqlite3.connect(":memory:", check_same_thread=False)
con.create_function("away", 0, lambda: switches("in SQLite"))

class Raw(io.RawIOBase):
    def writable(self): return True
    def write(self, b):
        if getcurrent() is not main:
            switches("in a buffered file")
        return len(b)
file = io.BufferedWriter(Raw())

def write():
    file.write(b"x")
    file.flush()

class Finder:
    @staticmethod
    def find_spec(name, path, target=None):
        if name == "slow":
            import importlib.util
            return importlib.util.spec_from_loader(name, Finder)
    @staticmethod
    def create_module(spec): return None
    @staticmethod
    def exec_module(module):
        if getcurrent() is not main:
            switches("in an import")
sys.meta_path.append(Finder)

def imports():
    import slow

class Words:
    def __buffer__(self, flags):
        switches("in zlib")
        return memoryview(b"hello")
c = zlib.compressobj(zdict=b"hello")
packed = c.compress(b"hello hello") + c.flush()
unpacks = zlib.decompressobj(zdict=Words())
`)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			err = h.it.Run(ctx, func(th *orochi.Thread) error {
				if err := th.Exec(`
main = getcurrent()
import host
gs = [greenlet(f) for f in (lambda: con.execute("select away()").fetchall(), write, imports, lambda: unpacks.decompress(packed))]
host.log(", ".join([g.switch() for g in gs]))
`); err != nil {
					return err
				}
				cancel()
				return th.Exec("while True: pass")
			})
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("the error is %v", err)
			}
			if got, want := h.takeLog(), "in SQLite, in a buffered file, in an import, in zlib"; got != want {
				t.Fatalf("got %s\nwant %s", got, want)
			}
			for _, code := range []string{
				"con.execute('select 1').fetchall()", "file.write(b'y'); file.flush()", "import slow", "unpacks.unused_data", "con.close()",
			} {
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				if err := h.it.Exec(ctx, "main = getcurrent()\n"+code); err != nil {
					t.Errorf("%s: %v", code, err)
				}
				cancel()
			}
			if err := h.it.Close(); err != nil {
				t.Error(err)
			}
		})
	}
}

// TestCloseWhileThreadsSwitch: the interpreter is closed while its threads switch
// between greenlets all the time. For the race detector: the threads end by
// themselves, at the same time as Close clears their thread states.
func TestCloseWhileThreadsSwitch(t *testing.T) {
	before := runtime.NumGoroutine()
	for range 5 {
		h := newHost(t, orochi.Options{})
		if err := h.it.Exec(context.Background(), `
import threading
from greenlet import greenlet, getcurrent

def waits(main):
    while True:
        main.switch()

def switches():
    gs = [greenlet(waits), greenlet(waits)]
    for g in gs:
        g.switch(getcurrent())
    ready.release()
    while True:
        for g in gs:
            g.switch()

ready = threading.Semaphore(0)
for i in range(3):
    threading.Thread(target=switches, daemon=True).start()
for i in range(3):
    ready.acquire()
`); err != nil {
			t.Fatal(err)
		}
		if err := h.it.Close(); err != nil {
			t.Error(err)
		}
	}
	waitGoroutines(t, before)
}

// TestCloseInterruptsStatements: the end of the interpreter ends the statements of
// SQLite that greenlets of its threads are in.
func TestCloseInterruptsStatements(t *testing.T) {
	const setup = `
import sqlite3, threading
from greenlet import greenlet, getcurrent
ready = threading.Semaphore(0)
def connect():
    c = sqlite3.connect(":memory:")
    c.create_function("ready", 0, lambda: ready.release())
    return c
def query(c): # calls ready once, when it has begun, and has no end
    c.execute("with recursive n(i) as (select 1 union all select i + 1 from n) select max(i) from n where i <> 1000 or ready()").fetchall()
def start(f):
    threading.Thread(target=f, daemon=True).start()
    ready.acquire()
`
	for _, test := range []struct{ name, code string }{
		{"in a greenlet", "start(lambda: greenlet(query).switch(connect()))"},
		// The callback of the thread's statement switches to a greenlet with
		// another one.
		{"in both", `
def thread():
    c = connect()
    g = greenlet(query)
    c.create_function("f", 0, lambda: g.switch(connect()))
    c.execute("select f()").fetchall()
start(thread)`},
		// The greenlet waits in its statement, or is unwound out of it, while the
		// thread is in another one.
		{"in the thread", `
def thread(ends):
    main = getcurrent()
    def waits():
        d = connect()
        d.create_function("f", 0, lambda: main.switch())
        d.execute("select f()").fetchall()
    g = greenlet(waits)
    g.switch()
    if ends:
        g = None
    query(connect())
start(lambda: thread(False))
start(lambda: thread(True))`},
	} {
		t.Run(test.name, func(t *testing.T) {
			before := runtime.NumGoroutine()
			h := newHost(t, orochi.Options{})
			if err := h.it.Exec(context.Background(), setup+test.code); err != nil {
				t.Fatal(err)
			}
			if err := h.it.Close(); err != nil {
				t.Error(err)
			}
			waitGoroutines(t, before)
		})
	}
}

// TestCleanupIsCancelled: the end of the context stops a greenlet that does not
// end when the Run ends.
func TestCleanupIsCancelled(t *testing.T) {
	h := newHost(t, orochi.Options{CancelGrace: 100 * time.Millisecond})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.cancel = cancel
	ended := make(chan error, 1)
	go func() {
		ended <- h.it.Exec(ctx, `
import greenlet, host
def loops():
    try:
        greenlet.getcurrent().parent.switch()
    finally:
        host.cancel()
        while True: pass
g = greenlet.greenlet(loops)
g.switch()
`)
	}()
	select {
	case err := <-ended:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("the error is %v", err)
		}
	case <-time.After(time.Minute):
		t.Fatal("nothing stops the greenlet")
	}
	if err := h.it.Close(); err != nil {
		t.Error(err)
	}
}

// TestHostPanicInGreenlet: the panic of a function of the host in a greenlet
// goes on in the goroutine of the Run, as a *Panic with the value and the stack
// of the panic. The other greenlets end, and the interpreter works.
func TestHostPanicInGreenlet(t *testing.T) {
	h := newHost(t, orochi.Options{})
	defer h.it.Close()
	if err := h.it.Exec(context.Background(), "import greenlet"); err != nil {
		t.Fatal(err)
	}
	before := runtime.NumGoroutine()
	r := func() (r any) {
		defer func() { r = recover() }()
		return h.it.Exec(context.Background(), waiting+"greenlet.greenlet(lambda: greenlet.greenlet(host.panics).switch()).switch()")
	}()
	p, ok := r.(*greenlet.Panic)
	if !ok {
		t.Fatalf("the value of the panic is %T: %v", r, r)
	}
	if p.Value != errHost || !errors.Is(p, errHost) {
		t.Errorf("the original value is %v", p.Value)
	}
	if !strings.Contains(string(p.Stack), "(*host).module") || !strings.Contains(p.Error(), "(*host).module") {
		t.Errorf("the function is not in the stack:\n%s", p.Error())
	}
	if got, want := h.takeLog(), "a b c, call ends"; got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
	waitGoroutines(t, before)
	if err := h.it.Exec(context.Background(), waiting); err != nil {
		t.Error(err)
	}
	// The frames of the greenlet have ended.
	func() {
		defer func() { recover() }()
		h.it.Exec(context.Background(), "def g(): yield host.panics()\nx = g()\ngreenlet.greenlet(lambda: next(x)).switch()")
	}()
	if err := h.it.Exec(context.Background(), "assert not x.gi_running and x.gi_frame is None and list(x) == []"); err != nil {
		t.Error(err)
	}
}

// TestHostPanicInSQLiteOfGreenlet: the panic of a function that SQLite calls for a greenlet
// leaves that greenlet, while SQLite waits in a function of another one, which ends then.
func TestHostPanicInSQLiteOfGreenlet(t *testing.T) {
	h := newHost(t, orochi.Options{})
	defer h.it.Close()
	r := func() (r any) {
		defer func() { r = recover() }()
		return h.it.Exec(context.Background(), `
import greenlet, host, sqlite3
main = greenlet.getcurrent()
a, b = (sqlite3.connect(':memory:', check_same_thread=False) for _ in 'ab')
a.create_function('f', 0, main.switch)
b.create_function('f', 0, host.panics)
ga = greenlet.greenlet(lambda: a.execute('select f()').fetchall()); ga.switch()
greenlet.greenlet(lambda: b.execute('select f()').fetchall()).switch()
`)
	}()
	if p, ok := r.(*greenlet.Panic); !ok || p.Value != errHost {
		t.Fatalf("the panic is %v", r)
	}
	if err := h.it.Exec(context.Background(), `
assert ga.dead
for c in a, b:
    c.executescript("create table t(x); insert into t values (1)")
    assert c.execute("select * from t").fetchall() == [(1,)]
    c.close()
`); err != nil {
		t.Error(err)
	}
}

// TestHostExitsInGreenlet: runtime.Goexit in a function of the host ends the
// goroutine of the Run, from another greenlet too.
func TestHostExitsInGreenlet(t *testing.T) {
	h := newHost(t, orochi.Options{})
	defer h.it.Close()
	if err := h.it.Exec(context.Background(), "import greenlet"); err != nil {
		t.Fatal(err)
	}
	before := runtime.NumGoroutine()
	returned, done := false, make(chan struct{})
	go func() {
		defer close(done)
		h.it.Exec(context.Background(), waiting+"greenlet.greenlet(host.exits).switch()")
		returned = true
	}()
	<-done
	if returned {
		t.Error("Run returned")
	}
	if got, want := h.takeLog(), "a b c, call ends"; got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
	waitGoroutines(t, before)
	if err := h.it.Exec(context.Background(), waiting); err != nil {
		t.Error(err)
	}
}

// TestNestedRunInGreenlet: a Run on the goroutine of a greenlet is refused as one
// on the goroutine of the Run is, and allowed while the Thread is detached.
func TestNestedRunInGreenlet(t *testing.T) {
	h := newHost(t, orochi.Options{})
	defer h.it.Close()
	err := h.it.Exec(context.Background(), `
import greenlet, host
def body():
    for i in range(2):
        try:
            host.nested()
        except RuntimeError as e:
            host.log(str(e))
        greenlet.getcurrent().parent.switch()
    host.detached()
g = greenlet.greenlet(body)
g.switch()
greenlet.greenlet(body).switch()
g.switch()
g.switch()
`)
	if err != nil {
		t.Fatal(err)
	}
	const refused = "orochi: nested Run on the same goroutine; use the *Thread passed to the host function or Run callback"
	if got, want := h.takeLog(), strings.Join([]string{refused, refused, refused, "another Run"}, ", "); got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
}

// TestCloseEndsGreenlets: greenlets that only the memory of the interpreter holds
// end with it, and so do those of its threads.
func TestCloseEndsGreenlets(t *testing.T) {
	before := runtime.NumGoroutine()
	for range 5 {
		h := newHost(t, orochi.Options{CancelGrace: 50 * time.Millisecond})
		if err := h.it.Exec(context.Background(), waiting+`
import threading, time
def thread():
    exec(source, {})
    ready.set()
    while True: time.sleep(0.01)
ready = threading.Event()
source = """`+waiting+`"""
threading.Thread(target=thread, daemon=True).start()
ready.wait()
`); err != nil {
			t.Fatal(err)
		}
		if err := h.it.Close(); err != nil {
			t.Fatal(err)
		}
	}
	waitGoroutines(t, before)
}

// TestExecutorKeepsGreenlets: the Executes of an Executor are one thread, whose
// greenlets go on in the next one. An Execute that is stopped ends them.
func TestExecutorKeepsGreenlets(t *testing.T) {
	before := runtime.NumGoroutine()
	e, err := orochi.NewExecutor(orochi.ExecOptions{Stdlib: stdlib.FS, Limits: orochi.Limits{MaxSteps: 200000}})
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ code, stdout string }{
		{`
import greenlet
def body():
    try:
        for i in range(5):
            main.switch(i)
    finally:
        print("ends")
main = greenlet.getcurrent()
g = greenlet.greenlet(body)
print(g.switch())`, "0\n"},
		{"print(g.switch(), main is greenlet.getcurrent())", "1 True\n"},
		{`class E(Exception):
    calls = 0
    def __str__(self):
        E.calls += 1
        while E.calls > 1: pass
print(g.switch())
raise E`, "2\n"}, // the description of the exception takes too long, not the code
		{"print(g.switch())\nwhile True: pass", "3\nends\n"},
		{"print(g.dead, main is greenlet.getcurrent())\ng = greenlet.greenlet(body)\nprint(g.switch())", "True True\n0\n"},
	} {
		res, err := e.Execute(context.Background(), test.code)
		if err != nil {
			t.Fatal(err)
		}
		stops := strings.HasSuffix(test.code, "while True: pass")
		if res.Stdout != test.stdout || res.SessionLost || (res.Stop == orochi.StopSteps) != stops {
			t.Errorf("%s\ngot %q (%+v, %+v)\nwant %q", test.code, res.Stdout, res, res.Exception, test.stdout)
		}
	}
	if err := e.Close(); err != nil {
		t.Error(err)
	}
	waitGoroutines(t, before)
}

// TestManyGreenlets: the memory of greenlets that have ended or been dropped is
// free again.
func TestManyGreenlets(t *testing.T) {
	it, err := orochi.New(orochi.Options{Stdlib: stdlib.FS})
	if err != nil {
		t.Fatal(err)
	}
	defer it.Close()
	heap := func() uint64 {
		var m runtime.MemStats
		runtime.GC()
		runtime.GC()
		runtime.ReadMemStats(&m)
		return m.HeapInuse + m.StackInuse
	}
	const src = `
import gc, greenlet
def many(n):
    main = greenlet.getcurrent()
    kept = []
    for i in range(n):
        g = greenlet.greenlet(lambda: main.switch(i))
        g.switch()
        kept.append(g)
        greenlet.greenlet(lambda: None).switch()
    for g in kept[::2]:
        g.switch()
    del kept[:], g
    gc.collect()
`
	if err := it.Exec(context.Background(), src+"many(100)"); err != nil {
		t.Fatal(err)
	}
	goroutines, before := runtime.NumGoroutine(), heap()
	for range 5 {
		if err := it.Exec(context.Background(), "many(4000)"); err != nil {
			t.Fatal(err)
		}
	}
	waitGoroutines(t, goroutines)
	if after := heap(); after > before+16<<20 {
		t.Errorf("%d KiB before, %d KiB after", before>>10, after>>10)
	}
}

// TestMemoryLimit: greenlets that wait count for the memory limit, which raises
// MemoryError in the code that makes too many of them. Those that the program
// drops do not add up.
func TestMemoryLimit(t *testing.T) {
	h := newHost(t, orochi.Options{CancelGrace: 10 * time.Second})
	defer h.it.Close()
	if err := h.it.Exec(context.Background(), "import gc, greenlet, host"); err != nil {
		t.Fatal(err)
	}
	goLimit := debug.SetMemoryLimit(-1)
	debug.FreeOSMemory()
	s := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
	metrics.Read(s)
	prev := orochi.SetMemoryLimit(int64(s[0].Value.Uint64()-s[1].Value.Uint64()) + 64<<20)
	defer func() {
		orochi.SetMemoryLimit(prev)
		debug.SetMemoryLimit(goLimit)
	}()
	before := runtime.NumGoroutine()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := h.it.Exec(ctx, `
main = greenlet.getcurrent()
def body():
    data = bytearray(2000)
    main.switch()
kept = []
try:
    while True:
        g = greenlet.greenlet(body)
        g.switch()
        kept.append(g)
except MemoryError:
    n = len(kept)
    kept.clear()
    g = None
    host.log(str(1000 < n < 60000))
gc.collect()
for i in range(3 * n):
    greenlet.greenlet(body).switch()
host.log("three times as many")
`); err != nil {
		t.Error(err)
	}
	if got, want := h.takeLog(), "True, three times as many"; got != want {
		t.Errorf("got %s\nwant %s", got, want)
	}
	waitGoroutines(t, before)
}

// TestHostPanicOuterThreadInGreenlet recovers a panic in a function of the host that runs
// in a greenlet and uses the Thread of the Run, also when the code that panics has been in
// another greenlet in the meantime.
func TestHostPanicOuterThreadInGreenlet(t *testing.T) {
	var outer *orochi.Thread
	var deep orochi.Object
	caught := 0
	it, err := orochi.New(orochi.Options{Stdlib: stdlib.FS, Modules: []*orochi.Module{orochi.NewModule("host", orochi.Members{
		"panic": orochi.Func("panic", func(*orochi.Thread, orochi.Args) (orochi.Object, error) { panic("mine") }),
		"middle": orochi.Func("middle", func(*orochi.Thread, orochi.Args) (obj orochi.Object, err error) {
			defer func() {
				if r := recover(); r != "mine" {
					t.Errorf("panic %v", r)
				}
				caught++
				obj = orochi.None
			}()
			return outer.Call(deep)
		}),
	})}})
	if err != nil {
		t.Fatal(err)
	}
	defer it.Close()
	err = it.Run(context.Background(), func(th *orochi.Thread) error {
		outer = th
		if err := th.Exec(`
import greenlet, host, sys
main = greenlet.getcurrent()
def deep():
    if away: main.switch('away')
    host.panic()
def g(a):
    b = a + 1
    try: raise KeyError
    except KeyError as e:
        host.middle()
        assert sys.exception() is e
    return a + b
def top():
    global away
    n = 0
    for away in False, True:
        x, y = greenlet.greenlet(g), greenlet.greenlet(g)
        if away:
            assert x.switch(1) == y.switch(2) == 'away'
            assert g_in_main() == 7
        n += x.switch(*() if away else (1,)) + y.switch(*() if away else (2,))
        assert x.dead and y.dead
    return n
def g_in_main():
    global away
    away = False
    try: return g(3)
    finally: away = True
`); err != nil {
			return err
		}
		if deep, err = th.Eval("deep"); err != nil {
			return err
		}
		top, err := th.Eval("top")
		if err != nil {
			return err
		}
		for range 100 {
			res, err := th.Call(top)
			if err != nil {
				return err
			}
			if n, err := th.Int(res); n != 16 || err != nil {
				t.Errorf("top() returns %d, %v", n, err)
			}
		}
		return nil
	})
	if err != nil {
		t.Error(err)
	}
	if caught != 500 {
		t.Errorf("%d panics", caught)
	}
}

// TestHostPanicKeepsFilesOfGreenlets: the lock of a file is not taken from a greenlet that
// waits in the read, and the panic of a greenlet in a read releases it.
func TestHostPanicKeepsFilesOfGreenlets(t *testing.T) {
	it, err := orochi.New(orochi.Options{Stdlib: stdlib.FS, Modules: []*orochi.Module{orochi.NewModule("host", orochi.Members{
		"panic": orochi.Func("panic", func(*orochi.Thread, orochi.Args) (orochi.Object, error) { panic("mine") }),
		"guard": orochi.Func("guard", func(th *orochi.Thread, args orochi.Args) (obj orochi.Object, err error) {
			defer func() {
				if recover() != nil {
					obj, err = th.NewStr("recovered"), nil
				}
			}()
			return th.Call(args.Arg(0))
		}),
	})}})
	if err != nil {
		t.Fatal(err)
	}
	defer it.Close()
	if err := it.Exec(context.Background(), `
import greenlet, host, io
main = greenlet.getcurrent()
class Raw(io.RawIOBase):
    first = None
    def readable(self): return True
    def readinto(self, b):
        first, self.first = self.first, None
        if first: first()
        b[:3] = b'abc'
        return 3
for i in range(50):
    raw = Raw()
    raw.first = lambda: main.switch('waits')
    r, out = io.BufferedReader(raw), []
    g = greenlet.greenlet(lambda: out.append(r.read(3)))
    def f():
        assert g.switch() == 'waits'
        host.panic()
    assert host.guard(f) == 'recovered'
    try: r.read(1)
    except RuntimeError as e: assert 'reentrant' in str(e), e
    else: assert 0, 'the lock is free'
    g.switch()
    assert out == [b'abc'], out
    # In the greenlet itself, and in the main one, which has the lock already.
    raw.first = host.panic
    greenlet.greenlet(lambda: host.guard(lambda: r.read(3))).switch()
    assert r.read(3) == b'abc'
    raw.first = host.panic
    assert host.guard(lambda: r.read(3)) == 'recovered' and r.read(3) == b'abc'
`); err != nil {
		t.Error(err)
	}
	// The panic leaves the greenlet, and the Run.
	func() {
		defer func() {
			if p, ok := recover().(*greenlet.Panic); !ok || p.Value != "mine" {
				t.Errorf("panic %v", p)
			}
		}()
		it.Exec(context.Background(), "raw.first = host.panic\ngreenlet.greenlet(lambda: r.read(3)).switch()")
	}()
	if err := it.Exec(context.Background(), "assert r.read(3) == b'abc'"); err != nil {
		t.Error(err)
	}
}
