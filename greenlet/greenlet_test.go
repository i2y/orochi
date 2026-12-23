package greenlet_test

import (
	"context"
	"errors"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"strings"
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
	for range 200 {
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
	log []string
	it  *orochi.Interpreter
}

func (h *host) module() *orochi.Module {
	return orochi.NewModule("host", orochi.Members{
		"log": orochi.Func("log", func(t *orochi.Thread, args orochi.Args) (orochi.Object, error) {
			s, err := t.Str(args.Arg(0))
			h.log = append(h.log, s)
			return orochi.None, err
		}),
		"call": orochi.Func("call", func(t *orochi.Thread, args orochi.Args) (orochi.Object, error) {
			defer func() { h.log = append(h.log, "call ends") }()
			return t.Call(args.Arg(0))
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
	s := strings.Join(h.log, ", ")
	h.log = nil
	return s
}

// TestRunEndsGreenlets: the greenlets that wait when a Run ends get GreenletExit,
// unless the Run was cancelled or is over its steps: then no code of theirs
// runs. The deferred calls of the host's functions do. No goroutine stays in any
// case, before the interpreter is closed.
func TestRunEndsGreenlets(t *testing.T) {
	const all = "a b c, a ends, b ends, call ends, c ends"
	const none = "a b c, call ends"
	for _, test := range []struct {
		name string
		end  string // what the program does then
		want string
		err  error
		stop func(th *orochi.Thread, cancel context.CancelFunc)
	}{
		{name: "returns", want: all},
		{name: "raises", end: "raise ValueError", want: all},
		{name: "keeps them in a cycle", end: "gs[0].x = gs", want: all},
		{name: "cancelled", end: "while True: pass", want: none, err: context.Canceled,
			stop: func(th *orochi.Thread, cancel context.CancelFunc) { time.AfterFunc(20*time.Millisecond, cancel) }},
		{name: "over its steps", end: "while True: pass", want: none, err: orochi.ErrMaxSteps,
			stop: func(th *orochi.Thread, cancel context.CancelFunc) { th.SetMaxSteps(10000) }},
		{name: "cancelled in a greenlet", end: `
def loops():
    while True: pass
greenlet.greenlet(loops).switch()`, want: none, err: context.Canceled,
			stop: func(th *orochi.Thread, cancel context.CancelFunc) { time.AfterFunc(20*time.Millisecond, cancel) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := newHost(t, orochi.Options{CancelGrace: 100 * time.Millisecond})
			if err := h.it.Exec(context.Background(), "import greenlet"); err != nil {
				t.Fatal(err)
			}
			before := runtime.NumGoroutine()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			err := h.it.Run(ctx, func(th *orochi.Thread) error {
				if err := th.Exec(waiting); err != nil {
					return err
				}
				if test.stop != nil {
					test.stop(th, cancel)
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

// TestCleanupIsCancelled: the end of the context stops a greenlet that does not
// end when the Run ends.
func TestCleanupIsCancelled(t *testing.T) {
	h := newHost(t, orochi.Options{CancelGrace: 100 * time.Millisecond})
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := h.it.Exec(ctx, `
import greenlet
def loops():
    try:
        greenlet.getcurrent().parent.switch()
    finally:
        while True: pass
g = greenlet.greenlet(loops)
g.switch()
`)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("the error is %v", err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("it took %v", d)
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
		h.it.Exec(context.Background(), waiting+"greenlet.greenlet(lambda: greenlet.greenlet(host.panics).switch()).switch()")
		return nil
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
		{"print(g.switch())\nwhile True: pass", "3\n"},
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
