package orochi

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The interpreters that Python code makes (concurrent.interpreters, PEP
// 734) through the Go API: their parallelism, the queues between them, the
// cancellation, step budget and memory limit of the Run whose code waits on
// them, and the sandbox that they share.

// TestPyInterpretersParallel runs the same CPU-bound function in 1 and in 4
// interpreters that Python code made, each on a thread of its own, and
// reports the speed-up, as scripts/interpscale does for the interpreters of
// the Go API: the median time of a round of 4 calls at once over that of 1
// call. Each interpreter has its own GIL, so the calls run in parallel.
func TestPyInterpretersParallel(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	const n = 4
	err := it.Run(context.Background(), func(th *Thread) error {
		if err := th.Exec(fmt.Sprintf(`
import time
from concurrent import interpreters

def f(n):
    acc = 0
    for i in range(n):
        acc = (acc + i * i) %% 1000003
    return acc

# f is shared with the interpreters as a stateless function.
interps = [interpreters.create() for _ in range(%d)]

def round_(k, loops):
    start = time.perf_counter()
    threads = [interps[i].call_in_thread(f, loops) for i in range(k)]
    for t in threads:
        t.join()
    return time.perf_counter() - start

def median(xs):
    xs = sorted(xs)
    return xs[len(xs) // 2]

loops = 300_000
round_(%[1]d, loops)  # warm-up
one, many = [], []
for _ in range(5):
    one.append(round_(1, loops))
    many.append(round_(%[1]d, loops))
speedup = %[1]d * median(one) / median(many)

# The results are those of one interpreter.
expected = f(1000)
for interp in interps:
    assert interp.call(f, 1000) == expected
for interp in interps:
    interp.close()
`, n)); err != nil {
			return err
		}
		speedup, err := th.Eval("speedup")
		if err != nil {
			return err
		}
		s, err := th.Float(speedup)
		if err != nil {
			return err
		}
		t.Logf("%d interpreters made by Python code: %.2fx the throughput of one (GOMAXPROCS %d, NumCPU %d)",
			n, s, runtime.GOMAXPROCS(0), runtime.NumCPU())
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestPyInterpretersQueues passes objects through queues between
// interpreters that run on threads of their own: shareable objects (ints,
// strings, bytes, tuples of them) and objects that are pickled (lists,
// dicts), both ways.
func TestPyInterpretersQueues(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	err := it.Exec(context.Background(), `
from concurrent import interpreters

def produce(inq, outq, base):
    while True:
        item = inq.get()
        if item is None:
            break
        i, s = item
        outq.put((base, i, s * 2, b'x' * i, [i, {'k': s}]))
    outq.put(None)

N, K = 3, 200
inqs = [interpreters.create_queue() for _ in range(N)]
outq = interpreters.create_queue()
interps = [interpreters.create() for _ in range(N)]
threads = [interp.call_in_thread(produce, inq, outq, base)
           for base, (interp, inq) in enumerate(zip(interps, inqs))]
for i in range(K):
    for inq in inqs:
        inq.put((i, str(i)))
for inq in inqs:
    inq.put(None)
got, done = [], 0
while done < N:
    item = outq.get(timeout=60)
    if item is None:
        done += 1
    else:
        got.append(item)
for t in threads:
    t.join()
assert len(got) == N * K, len(got)
for base, i, s, b, rest in got:
    assert s == str(i) * 2 and b == b'x' * i and rest == [i, {'k': str(i)}], (base, i, s, b, rest)
for base in range(N):
    assert sorted(i for b, i, *_ in got if b == base) == list(range(K))
for interp in interps:
    interp.close()
`)
	if err != nil {
		t.Fatal(err)
	}
}

// TestPyInterpretersCancel cancels the context of a Run whose code waits
// on a subinterpreter that runs a loop on the Run's thread: the loop is
// interrupted, and so is the Run. The interpreter works on afterwards.
func TestPyInterpretersCancel(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	err := it.Exec(ctx, `
from concurrent import interpreters
interp = interpreters.create()
try:
    interp.exec("while True:\n    pass\n")
finally:
    interp.close()
`)
	checkInterrupted(t, err, context.DeadlineExceeded)
	if err := it.Exec(context.Background(), `
from concurrent import interpreters
interp = interpreters.create()
interp.exec("x = 6 * 7")
assert interp.call(eval, 'x') == 42
interp.close()
`); err != nil {
		t.Fatal(err)
	}
}

// TestPyInterpretersMaxSteps gives the Run a step budget: the steps that
// its thread takes in a subinterpreter are the Run's, and the budget stops
// the subinterpreter's loop and the Run. A host function that the code
// calls in the subinterpreter sets the budget of the Run too
// (Thread.SetMaxSteps), whose cancellation goes back to the Run's thread
// state with the thread.
func TestPyInterpretersMaxSteps(t *testing.T) {
	budget := Func("budget", func(th *Thread, args Args) (Object, error) {
		var n int64
		if err := args.Unpack("budget", &n); err != nil {
			return Object{}, err
		}
		th.SetMaxSteps(n)
		return th.NewInt(th.Steps()), nil
	})
	steps := Func("steps", func(th *Thread, args Args) (Object, error) {
		return th.NewInt(th.Steps()), nil
	})
	it := startTestInterpreter(t, func(o *Options) {
		o.Modules = []*Module{NewModule("stepshost", Members{"budget": budget, "steps": steps})}
	})
	defer closeTestInterpreter(t, it)

	const loop = "interp.exec('while True:\\n    pass\\n')\n"
	t.Run("Options", func(t *testing.T) {
		it.maxSteps = 200_000
		defer func() { it.maxSteps = 0 }()
		var taken int64
		err := it.Run(context.Background(), func(th *Thread) error {
			err := th.Exec("from concurrent import interpreters\ninterp = interpreters.create()\n" + loop)
			taken = th.Steps()
			return err
		})
		checkInterrupted(t, err, ErrMaxSteps)
		if taken < 200_000 || taken > 201_000 {
			t.Errorf("a budget of 200000 steps stopped the Run after %d", taken)
		}
	})
	// The host modules are single-phase modules: they load in the
	// subinterpreters that share the GIL of the main interpreter (the
	// legacy config), as CPython's do.
	t.Run("HostFunction", func(t *testing.T) {
		var taken int64
		err := it.Run(context.Background(), func(th *Thread) error {
			// The Run has no budget and no cancellation when the host
			// function, called in the subinterpreter, sets one.
			err := th.Exec(`
import _interpreters
interp = _interpreters.create('legacy')
excinfo = _interpreters.exec(interp, """
import stepshost
assert stepshost.steps() == 0
stepshost.budget(500)
while True:
    pass
""")
_interpreters.destroy(interp)
raise AssertionError(excinfo)
`)
			taken = th.Steps()
			return err
		})
		checkInterrupted(t, err, ErrMaxSteps)
		if taken < 500 || taken > 600 {
			t.Errorf("a budget of 500 steps set in the subinterpreter stopped the Run after %d", taken)
		}
	})
	t.Run("Interpreters", func(t *testing.T) {
		// The cancellation that the host function made in the first
		// subinterpreter stays the Run's: it goes with the thread to the
		// second, and back.
		var taken int64
		err := it.Run(context.Background(), func(th *Thread) error {
			err := th.Exec(`
import _interpreters
from concurrent import interpreters
a, b = _interpreters.create('legacy'), interpreters.create()
assert _interpreters.exec(a, "import stepshost\nstepshost.budget(100_000)") is None
_interpreters.destroy(a)
b.exec("for i in range(1000):\n    pass\n")
b.close()
while True:
    pass
`)
			taken = th.Steps()
			return err
		})
		checkInterrupted(t, err, ErrMaxSteps)
		if taken < 100_000 || taken > 101_000 {
			t.Errorf("a budget of 100000 steps stopped the Run after %d", taken)
		}
	})
}

// TestPyInterpretersMemoryLimit checks that the memory limit of the process
// bounds the subinterpreters: an allocation past it raises MemoryError in
// the subinterpreter, which works on afterwards. (Interpreter.exec does not
// report a MemoryError that the code leaves unhandled, in CPython 3.14.6
// too: the code handles it.)
func TestPyInterpretersMemoryLimit(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	setTestMemoryLimit(t, 256<<20)
	err := it.Exec(context.Background(), `
from concurrent import interpreters
interp = interpreters.create()
interp.exec("""
try:
    b'x' * (1 << 30)
except MemoryError:
    raised = True
else:
    raised = False
""")
assert interp.call(eval, 'raised')
interp.exec("x = [None] * 1000")
assert interp.call(eval, 'len(x)') == 1000
interp.close()
`)
	if err != nil {
		t.Fatal(err)
	}
}

// TestPyInterpretersSandbox checks that the interpreters that the code of a
// sandboxed interpreter makes share its sandbox: they read what it reads,
// and are refused what it is refused.
func TestPyInterpretersSandbox(t *testing.T) {
	ro, rw, out := sandboxDirs(t)
	it := startTestInterpreter(t, func(o *Options) {
		o.Sandbox = &Sandbox{Read: []string{testLib(t), ro}, Write: []string{rw}}
	})
	defer closeTestInterpreter(t, it)
	err := it.Exec(context.Background(), fmt.Sprintf(`
from concurrent import interpreters
interp = interpreters.create()
interp.prepare_main(ro=%[1]s, rw=%[2]s, out=%[3]s)
interp.exec("""
with open(ro + '/a.txt') as f:
    assert f.read() == 'hello'
with open(rw + '/b.txt', 'w') as f:
    f.write('sub')
for path, mode in [(out + '/secret', 'r'), (ro + '/c.txt', 'w')]:
    try:
        open(path, mode).close()
    except PermissionError:
        pass
    else:
        raise AssertionError('opened ' + path)
""")
interp.close()
with open(%[2]s + '/b.txt') as f:
    assert f.read() == 'sub'
`, pyStr(ro), pyStr(rw), pyStr(out)))
	if err != nil {
		t.Fatal(err)
	}
	if s := it.stderr.String(); strings.Contains(s, "Traceback") {
		t.Errorf("stderr: %s", s)
	}
}
