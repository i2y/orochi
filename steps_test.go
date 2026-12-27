package orochi

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// runWithBudget runs setup without a budget, then src with a budget of n
// steps, in one Run of it, and returns Run's error and the steps that the
// Run took.
func runWithBudget(t *testing.T, it *testInterpreter, setup, src string, n int64) (error, int64) {
	t.Helper()
	var steps int64
	var err error
	mustReturn(t, "the Run", func() { err = runSteps(it, setup, src, n, &steps) })
	return err, steps
}

func runSteps(it *testInterpreter, setup, src string, n int64, steps *int64) error {
	return it.Run(context.Background(), func(th *Thread) error {
		if setup != "" {
			if err := th.Exec(setup); err != nil {
				return fmt.Errorf("setup: %w", err)
			}
		}
		th.SetMaxSteps(n)
		err := th.Exec(src)
		*steps = th.Steps()
		return err
	})
}

// TestMaxStepsStops checks that a step budget stops every kind of loop and
// recursion: Python loops, calls, generators and coroutines, and the loops
// of Go code over the iterators that do not end and in the regular
// expression matcher.
func TestMaxStepsStops(t *testing.T) {
	// asyncio's clean-up can wait, for the grace, for a task that the
	// interrupt left without a callback to wake it.
	it := startTestInterpreter(t, func(o *Options) { o.CancelGrace = 200 * time.Millisecond })
	defer closeTestInterpreter(t, it)
	for _, test := range []struct{ name, setup, src string }{
		{"pass", "", "while True:\n    pass\n"},
		{"loop", "", "i = 0\nwhile True:\n    i += 1\n"},
		{"for", "", "for x in iter(int, 1):\n    pass\n"},
		{"calls", "", "def f():\n    pass\nwhile True:\n    f()\n"},
		{"recursion", "", "def f(n):\n    return f(n - 1) + f(n - 1) if n else 1\nf(100)\n"},
		{"generator", "", "def g():\n    n = 0\n    while True:\n        yield n\n        n += 1\nsum(g())\n"},
		{"yieldfrom", "", "def g():\n    while True:\n        yield 1\ndef h():\n    yield from g()\nsum(h())\n"},
		{"coroutine", "import asyncio", "async def f():\n    while True:\n        await asyncio.sleep(0)\nasyncio.run(f())\n"},
		{"await", "import asyncio", "class A:\n    def __await__(self):\n        while True:\n            yield\nasync def f():\n    await A()\nc = f()\nwhile True:\n    c.send(None)\n"},
		{"count", "import itertools", "sum(itertools.count())\n"},
		{"repeat", "import collections, itertools", "collections.deque(itertools.repeat(0), maxlen=1)\n"},
		{"calliter", "", "sum(iter(int, 1))\n"},
		{"range", "", "sum(range(1 << 62))\n"},
		// Small numbers, as a loop that does not look at the budget takes memory.
		{"deque times", "import collections", "collections.deque([1]) * 100_000\n"},
		{"deque of two times", "import collections", "collections.deque([1, 2]) * 100_000\n"},
		{"tee", "import itertools", "itertools.tee((), 100_000)\n"},
		{"elements", "import _elementtree\ne = _elementtree.Element('a')\nfor i in range(60):\n    p = _elementtree.Element('a')\n    p.append(e)\n    p.append(e)\n    e = p", "next(e.iter('b'))\n"},
		// The pattern is compiled first, so that the matcher takes the
		// steps.
		{"regex", "import re\np = re.compile(r'(a+)+$')", "p.match('a' * 64 + 'b')\n"},
		{"unpickler", "import pickle; a = b'N0' * 100_000 + b'N.'", "pickle.loads(a)\n"},
		{"marshal of a list", "import marshal; a = [None] * 100_000", "marshal.dumps(a, 2)\n"},
		{"marshal of a set", "import marshal; a = set(range(100_000))", "marshal.dumps(a, 2)\n"},
		{"list of marshal", "import marshal; a = marshal.dumps([None] * 100_000)", "marshal.loads(a)\n"},
		{"tuple of marshal", "import marshal; a = marshal.dumps((None,) * 100_000)", "marshal.loads(a)\n"},
		// A small first input with a stable input buffer (key 1006).
		{"zstd", "import _zstd\nc = _zstd.ZstdCompressor(options={1006: 1})", "c.compress(b'spam')\n"},
	} {
		t.Run(test.name, func(t *testing.T) {
			budget := int64(10_000)
			if test.name == "coroutine" {
				// Far past the start of the event loop, which takes about
				// 250 steps (each round of the loop about 16).
				budget = 100_000
			}
			err, steps := runWithBudget(t, it, test.setup, test.src, budget)
			checkInterrupted(t, err, ErrMaxSteps)
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("Run returned %v, which wraps the error of a context", err)
			}
			if steps <= budget {
				t.Fatalf("the Run took %d steps, not more than its budget of %d", steps, budget)
			}
		})
	}
	// The interpreter runs code again after the Runs that ran out of steps.
	if s := evalString(t, it, "str(40 + 2)"); s != "42" {
		t.Fatalf("40 + 2 = %s after the budgets ran out", s)
	}
}

// TestMaxStepsCount checks what the steps are: each backward jump and each
// entry of a frame, and the check that goes past the budget interrupts.
func TestMaxStepsCount(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	for _, test := range []struct {
		src   string
		steps int64
	}{
		// The entry of the module's frame, and a backward jump for each
		// iteration.
		{"for i in range(1000):\n    pass\n", 1 + 1000},
		// And the entry of f's frame at each call.
		{"def f():\n    pass\nfor i in range(1000):\n    f()\n", 1 + 1000 + 1000},
		// A generator's frame is entered for each item, and for its end.
		{"def g():\n    yield 1\n    yield 2\n    yield 3\nfor x in g():\n    pass\n", 1 + 3 + 4},
		// A loop of Go code over an iterator of Python code: the frames of
		// the class body, __init__, __iter__ and each __next__.
		{"class I:\n    def __init__(self):\n        self.n = 0\n    def __iter__(self):\n        return self\n    def __next__(self):\n        self.n += 1\n        if self.n > 100:\n            raise StopIteration\n        return self.n\nlist(I())\n", 1 + 1 + 1 + 1 + 101},
	} {
		err, steps := runWithBudget(t, it, "", test.src, 1<<40)
		if err != nil {
			t.Fatalf("%q: %v", test.src, err)
		}
		if steps != test.steps {
			t.Errorf("%q took %d steps, want %d", test.src, steps, test.steps)
		}
	}
	// The check that goes past the budget raises the interrupt: the module's
	// frame and 99 backward jumps fit in a budget of 100, the next jump
	// does not.
	err, steps := runWithBudget(t, it, "", "while True:\n    pass\n", 100)
	checkInterrupted(t, err, ErrMaxSteps)
	if steps != 101 {
		t.Fatalf("a budget of 100 stopped the loop after %d steps, want 101", steps)
	}
}

// TestMaxStepsWithTool checks that a tool of sys.monitoring without an event at
// the start of a function changes no step: frames that start without the work of
// RESUME, for the budget or for the tool, are counted as the others.
func TestMaxStepsWithTool(t *testing.T) {
	const calls = `
class C:
    def __init__(self, n):
        self.n = n
    def method(self, *args, **kwargs):
        return args
    @property
    def prop(self):
        return self.n
def f(a, b=1, *, c=2):
    return a
def run(n):
    for i in range(n):
        c = C(i)
        c.method(i)
        c.method(i, k=1)
        c.prop
        f(i)
        f(i, c=3)
        f(*(i,), **{'b': 2})
        list(map(f, (1, 2)))
`
	const tool = `
import sys
M = sys.monitoring
M.use_tool_id(2, 'test')
M.set_events(2, M.events.RAISE)
`
	const turns = 200
	want := int64(1 + 1 + turns*(1+9))
	for _, test := range []struct{ name, setup, src string }{
		{"no tool", calls, "run(200)"},
		{"warm with a tool", calls + tool + "run(100)\n", "run(200)"},
		{"warm without a tool", calls + "run(100)\n" + tool, "run(200)"},
		{"tool taken away", calls + tool + "run(100)\nM.set_events(2, 0)\n", "run(200)"},
	} {
		it := startTestInterpreter(t, nil)
		err, steps := runWithBudget(t, it, test.setup, test.src, 1<<40)
		if err != nil {
			t.Fatalf("%s: %v", test.name, err)
		}
		if steps != want {
			t.Errorf("%s: %d steps, want %d", test.name, steps, want)
		}
		err, steps = runWithBudget(t, it, "", test.src, 1000)
		checkInterrupted(t, err, ErrMaxSteps)
		if steps != 1001 {
			t.Errorf("%s: a budget of 1000 stopped it after %d steps, want 1001", test.name, steps)
		}
		closeTestInterpreter(t, it)
	}
}

// TestMaxStepsDeterministic checks that a budget stops the same program at
// the same step in every run: in one interpreter, and in interpreters of
// their own.
func TestMaxStepsDeterministic(t *testing.T) {
	const src = `
import re
n = 0
def fib(k):
    return k if k < 2 else fib(k - 1) + fib(k - 2)
def items():
    while True:
        yield n
try:
    for x in items():
        n += 1
        fib(6)
        re.match(r'(a+)+$', 'a' * 10 + 'b')
        sorted(range(n % 50, 0, -1), key=lambda v: -v)
finally:
    print(n, flush=True)
`
	const budget = 200_000
	run := func(it *testInterpreter) (string, int64) {
		it.stdout.Reset()
		// The pattern is compiled, and in the cache of re, before the
		// budget.
		err, steps := runWithBudget(t, it, "import re\nre.match(r'(a+)+$', 'a' * 10 + 'b')", src, budget)
		checkInterrupted(t, err, ErrMaxSteps)
		return strings.TrimSpace(it.stdout.String()), steps
	}
	type result struct {
		printed string
		steps   int64
	}
	var results []result
	it := startTestInterpreter(t, nil)
	for range 5 {
		printed, steps := run(it)
		results = append(results, result{printed, steps})
	}
	closeTestInterpreter(t, it)
	for range 5 {
		it := startTestInterpreter(t, nil)
		printed, steps := run(it)
		closeTestInterpreter(t, it)
		results = append(results, result{printed, steps})
	}
	for i, r := range results {
		if r != results[0] {
			t.Fatalf("run %d stopped at %q after %d steps, run 0 at %q after %d steps", i, r.printed, r.steps, results[0].printed, results[0].steps)
		}
	}
	if results[0].printed == "" || results[0].printed == "0" {
		t.Fatalf("the finally block printed %q", results[0].printed)
	}
	t.Logf("stopped at n = %s after %d steps", results[0].printed, results[0].steps)
}

// TestMaxStepsCollector checks the steps of the code that Go's collector
// runs, finalizers and the callbacks of weak references: a budget of their
// own bounds them, and they do not move the place where the program stops,
// while Go collects at times that no program decides.
func TestMaxStepsCollector(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	// A finalizer that does not end is interrupted, and the program after
	// it: the steps of the Run are those of the program.
	const budget = 10_000
	err, steps := runWithBudget(t, it, "import gc", `
class A:
    def __del__(self):
        while True:
            pass
A()
gc.collect()
while True:
    pass
`, budget)
	checkInterrupted(t, err, ErrMaxSteps)
	if steps >= budget {
		t.Fatalf("the Run took %d steps of its budget of %d, with a finalizer that does not end", steps, budget)
	}

	// The program makes garbage with finalizers and callbacks, which run
	// when Go collects it, and runs with and without a goroutine that makes
	// Go collect all the time. Their steps, six for each of the program's
	// 25, stay within their budget. The callbacks of the package lib wait until
	// it has returned.
	const setup = `
import types, weakref
lib = types.ModuleType("lib")
exec('''
def callback(ref):
    pass
def call():
    for i in range(3):
        pass
''', lib.__dict__)
`
	const src = `
n = 0
refs = []
class A:
    def __del__(self):
        pass
def callback(ref):
    pass
try:
    while True:
        n += 1
        for i in range(20):
            pass
        a = A()
        refs.append(weakref.ref(A(), callback))
        refs.append(weakref.ref(A(), lib.callback))
        lib.call()
        a = None
finally:
    print(n, flush=True)
`
	run := func() string {
		it.stdout.Reset()
		err, steps := runWithBudget(t, it, setup, src, 100_000)
		checkInterrupted(t, err, ErrMaxSteps)
		return fmt.Sprintf("n = %s after %d steps", strings.TrimSpace(it.stdout.String()), steps)
	}
	want := run()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				runtime.GC()
			}
		}
	}()
	defer func() {
		close(stop)
		wg.Wait()
	}()
	for range 5 {
		if got := run(); got != want {
			t.Fatalf("the budget stopped the program at %s while Go collected, at %s before", got, want)
		}
	}
	t.Logf("stopped at %s", want)
}

// TestMaxStepsCompletes checks that code completes under a budget that is
// large enough, and that Options.MaxSteps gives each Run its budget.
func TestMaxStepsCompletes(t *testing.T) {
	it := startTestInterpreter(t, func(o *Options) { o.MaxSteps = 50_000_000 })
	defer closeTestInterpreter(t, it)
	for range 2 {
		var steps int64
		err := it.Run(context.Background(), func(th *Thread) error {
			err := th.Exec(`
import json, re, itertools
data = {str(i): [i, i * i, str(i)] for i in range(2000)}
assert json.loads(json.dumps(data)) == data
assert len(re.findall(r'\d+', ' '.join(map(str, range(5000))))) == 5000
assert sum(itertools.islice(itertools.count(), 100000)) == 4999950000
def gen(n):
    for i in range(n):
        yield i
assert sum(gen(100000)) == 4999950000
`)
			steps = th.Steps()
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if steps <= 100_000 || steps >= 50_000_000 {
			t.Fatalf("the Run took %d steps", steps)
		}
	}
}

// TestMaxStepsSetDuringRun checks Thread.SetMaxSteps and Thread.Steps during
// a Run: the steps grow, 0 removes the budget, a new budget counts from the
// steps taken, and a host function can set it.
func TestMaxStepsSetDuringRun(t *testing.T) {
	budget := Func("budget", func(th *Thread, args Args) (Object, error) {
		var n int64
		if err := args.Unpack("budget", &n); err != nil {
			return Object{}, err
		}
		th.SetMaxSteps(n)
		return th.NewInt(th.Steps()), nil
	})
	it := startTestInterpreter(t, func(o *Options) {
		o.Modules = []*Module{NewModule("stepshost", Members{"budget": budget})}
	})
	defer closeTestInterpreter(t, it)
	err := it.Run(context.Background(), func(th *Thread) error {
		if err := th.Exec("import stepshost\nfor i in range(100000):\n    pass\n"); err != nil {
			return err
		}
		if n := th.Steps(); n != 0 {
			return fmt.Errorf("a Run without a budget took %d steps", n)
		}
		th.SetMaxSteps(1_000_000)
		var last int64
		for range 3 {
			if err := th.Exec("for i in range(1000):\n    pass\n"); err != nil {
				return err
			}
			n := th.Steps()
			if n != last+1001 {
				return fmt.Errorf("the steps went from %d to %d for a loop of 1000", last, n)
			}
			last = n
		}
		th.SetMaxSteps(0)
		if err := th.Exec("for i in range(100000):\n    pass\n"); err != nil {
			return err
		}
		if n := th.Steps(); n != last {
			return fmt.Errorf("the steps went from %d to %d without a budget", last, n)
		}
		// The host function sets a budget of 500 steps from those taken:
		// the module's frame was entered without one.
		err := th.Exec("taken = stepshost.budget(500)\nwhile True:\n    pass\n")
		if n := th.Steps(); n != last+501 {
			return fmt.Errorf("a budget of 500 set at %d stopped the loop at %d", last, n)
		}
		return err
	})
	checkInterrupted(t, err, ErrMaxSteps)
	if err := it.Run(context.Background(), func(th *Thread) error {
		assertPanics(t, "SetMaxSteps(-1)", func() { th.SetMaxSteps(-1) })
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Options{MaxSteps: -1}); err == nil || !strings.Contains(err.Error(), "MaxSteps") {
		t.Fatalf("New with a negative MaxSteps returned %v", err)
	}
}

// TestMaxStepsAndDeadline checks a budget and a deadline together: the
// first to come interrupts the Run, and its error is the one that Run
// wraps.
func TestMaxStepsAndDeadline(t *testing.T) {
	for _, test := range []struct {
		name    string
		steps   int64
		end     time.Duration // when the deadline passes, after the first step
		want    error
		notWant error
	}{
		{"deadline", 1 << 50, 10 * time.Millisecond, context.DeadlineExceeded, ErrMaxSteps},
		{"budget", 10_000, time.Hour, ErrMaxSteps, context.DeadlineExceeded},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := newEndableContext()
			host := NewModule("host", Members{"begun": Func("begun", func(*Thread, Args) (Object, error) {
				time.AfterFunc(test.end, func() { ctx.end(context.DeadlineExceeded) })
				return None, nil
			})})
			it := startTestInterpreter(t, func(o *Options) { o.MaxSteps, o.Modules = test.steps, []*Module{host} })
			defer closeTestInterpreter(t, it)
			var err error
			mustReturn(t, "the Run", func() {
				err = it.Exec(ctx, "import host\nhost.begun()\nwhile True:\n    pass\n")
			})
			checkInterrupted(t, err, test.want)
			if errors.Is(err, test.notWant) {
				t.Fatalf("Run returned %v, which wraps %v too", err, test.notWant)
			}
			// The interpreter runs code again, under the same budget.
			if s := evalString(t, it, "str(40 + 2)"); s != "42" {
				t.Fatalf("40 + 2 = %s after the interrupt", s)
			}
		})
	}
}

// TestMaxStepsHandlers checks that the handlers of the interrupt run when
// the budget runs out, as when the context is done, and that they cannot
// swallow it.
func TestMaxStepsHandlers(t *testing.T) {
	it := startTestInterpreter(t, func(o *Options) { o.MaxSteps = 10_000 })
	defer closeTestInterpreter(t, it)
	err := it.Exec(context.Background(), `
done = []
try:
    while True:
        try:
            while True:
                pass
        except KeyboardInterrupt:
            done.append("except")
finally:
    for i in range(100):
        pass
    done.append("finally")
`)
	checkInterrupted(t, err, ErrMaxSteps)
	if s := evalString(t, it, "repr(done)"); s != "['except', 'finally']" {
		t.Fatalf("the handlers recorded %s", s)
	}
}

// TestMaxStepsThreads checks that the threads that the Run's code starts
// take no steps of its budget.
func TestMaxStepsThreads(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	err, steps := runWithBudget(t, it, "import threading", `
def work():
    for i in range(200000):
        pass
t = threading.Thread(target=work)
t.start()
t.join()
`, 100_000)
	if err != nil {
		t.Fatal(err)
	}
	if steps > 10_000 {
		t.Fatalf("the Run took %d steps with a thread that looped 200000 times", steps)
	}
}

// TestMaxStepsParallel runs interpreters in parallel, each with a budget of
// its own: each stops where it stops alone.
func TestMaxStepsParallel(t *testing.T) {
	const n = 4
	const src = `
n = 0
def f(k):
    return k if k < 2 else f(k - 1) + f(k - 2)
try:
    while True:
        n += 1
        f(5)
finally:
    print(n, flush=True)
`
	its := make([]*testInterpreter, n)
	for i := range its {
		its[i] = startTestInterpreter(t, func(o *Options) { o.MaxSteps = int64(20_000 * (i + 1)) })
		defer closeTestInterpreter(t, its[i])
	}
	run := func(it *testInterpreter) (string, error) {
		it.stdout.Reset()
		err := it.Exec(context.Background(), src)
		if !errors.Is(err, ErrMaxSteps) {
			return "", fmt.Errorf("Run returned %v, want an error that wraps ErrMaxSteps", err)
		}
		return strings.TrimSpace(it.stdout.String()), nil
	}
	want := make([]string, n)
	for i, it := range its {
		var err error
		if want[i], err = run(it); err != nil {
			t.Fatal(err)
		}
		if want[i] == "" || want[i] == "0" || i > 0 && want[i] == want[i-1] {
			t.Fatalf("interpreter %d stopped at n = %q", i, want[i])
		}
	}
	for round := range 3 {
		got := make([]string, n)
		errs := make([]error, n)
		var wg sync.WaitGroup
		for i, it := range its {
			wg.Add(1)
			go func() {
				defer wg.Done()
				got[i], errs[i] = run(it)
			}()
		}
		wg.Wait()
		for i := range its {
			if errs[i] != nil {
				t.Fatalf("round %d, interpreter %d: %v", round, i, errs[i])
			}
			if got[i] != want[i] {
				t.Fatalf("round %d: interpreter %d stopped at n = %s in parallel, at n = %s alone", round, i, got[i], want[i])
			}
		}
	}
}
