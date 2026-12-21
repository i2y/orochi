// Tests of the profiler (_lsprof) and of tracemalloc in interpreters that a
// Go program embeds.

package orochi

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestProfilerCancel checks that a cancelled Run stops a profiler's timer,
// whose exceptions the profiler reports and drops, and that the interpreter
// can profile again afterwards.
func TestProfilerCancel(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	for _, test := range []struct{ name, src string }{
		{"timer", "n = 0\ndef timer():\n    global n\n    if n: return 1\n    n = 1\n    while True: pass\np = _lsprof.Profiler(timer)\np.enable()\nwhile True: f()\n"},
		{"swallowing timer", "n = 0\ndef timer():\n    global n\n    if n: return 1\n    n = 1\n    try:\n        while True: pass\n    except BaseException: pass\n    return 1\np = _lsprof.Profiler(timer)\np.enable()\nwhile True: f()\n"},
		{"calls", "p = _lsprof.Profiler()\np.enable()\nwhile True: f()\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			err, after := runInterrupted(t, it, "import _lsprof, sys\nsys.unraisablehook = lambda u: None\ndef f(): return len([])\n"+test.src, 200*time.Millisecond)
			checkInterrupted(t, err, context.Canceled)
			if after > 5*time.Second {
				t.Errorf("Run returned %v after the cancel", after)
			}
			it.stdout.Reset()
			if err := it.Exec(context.Background(), `
p.__init__()
p.disable(); p.clear()
p.enable(); f(); p.disable()
print([e.callcount for e in p.getstats() if e.code is f.__code__], flush=True)
`); err != nil {
				t.Fatal(err)
			}
			if got := it.stdout.String(); got != "[1]\n" {
				t.Errorf("the profiler after the cancel counts %q", got)
			}
		})
	}
}

// TestProfilerParallel runs profilers in interpreters that run at once, with
// two threads in each.
func TestProfilerParallel(t *testing.T) {
	const src = `
import _lsprof, threading
def fib(n): return n if n < 2 else fib(n - 1) + fib(n - 2)
def work():
    for i in range(5): fib(8); [].append(i); ','.join(['a'])
for i in range(3):
    p = _lsprof.Profiler()
    p.enable()
    threads = [threading.Thread(target=work) for i in range(2)]
    for t in threads: t.start()
    for t in threads: t.join()
    p.disable()
    stats = {getattr(e.code, 'co_name', e.code): e for e in p.getstats()}
    assert type(stats['fib']) is _lsprof.profiler_entry
    print(stats['fib'].callcount, stats["<method 'join' of 'str' objects>"].callcount, flush=True)
`
	var wg sync.WaitGroup
	for range 4 {
		it := startTestInterpreter(t, nil)
		wg.Go(func() {
			defer closeTestInterpreter(t, it)
			if err := it.Exec(context.Background(), src); err != nil {
				t.Errorf("%v\n%s", err, it.stderr.String())
				return
			}
			if got, want := it.stdout.String(), strings.Repeat("670 10\n", 3); got != want {
				t.Errorf("got %q, want %q", got, want)
			}
		})
	}
	wg.Wait()
}

// TestTracemallocNotice checks that the line about -X tracemalloc is one of
// the python command: neither the environment of the process nor that of the
// Options makes an embedded interpreter print it.
func TestTracemallocNotice(t *testing.T) {
	t.Setenv("PYTHONTRACEMALLOC", "1")
	it := startTestInterpreter(t, func(o *Options) { o.Env = append(o.Env, "PYTHONTRACEMALLOC=5") })
	defer closeTestInterpreter(t, it)
	if err := it.Exec(context.Background(), "import tracemalloc; print(tracemalloc.is_tracing(), flush=True)"); err != nil {
		t.Fatal(err)
	}
	if out, errOut := it.stdout.String(), it.stderr.String(); out != "False\n" || errOut != "" {
		t.Errorf("got %q, %q", out, errOut)
	}
}
