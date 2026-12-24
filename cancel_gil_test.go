package orochi

import (
	"context"
	"testing"
	"time"
)

// TestCancelThreadsThatKeepTheGIL checks that a Run ends with its context, and
// that Close returns, while other threads of the program sit in builtins that
// do not come back to Python code.
func TestCancelThreadsThatKeepTheGIL(t *testing.T) {
	const setup = `
import itertools, re, threading
a = b = ()
for _ in range(60):
    a, b = (a, a), (b, b)
def start(f):
    threading.Thread(target=f, daemon=True).start()
`
	for _, test := range []struct{ name, src string }{
		{"sum of count", "start(lambda: sum(itertools.count()))"},
		{"comparison", "start(lambda: a == b)"},
		{"isinstance", "start(lambda: isinstance(1, a))"},
		{"list of iter", "start(lambda: list(iter(int, 1)))"},
		{"max of cycle", "start(lambda: max(itertools.cycle([1])))"},
		{"range", "start(lambda: sum(range(10**15)))"},
		{"regular expression", "start(lambda: re.match('(a+)+$', 'a' * 60 + 'b'))"},
		{"large ints", "start(lambda: pow(7, 1 << 400000, (1 << 400000) - 1))"},
		{"decimal", "import decimal\nc = decimal.Context(prec=3 * 10**6)\nstart(lambda: c.sqrt(2))"},
		{"decimal of small numbers", "import decimal\nstart(lambda: pow(decimal.Decimal(3), decimal.Decimal('1e1000000000'), 7))"},
		{"two threads", "start(lambda: sum(itertools.count()))\nstart(lambda: a == b)"},
	} {
		t.Run(test.name, func(t *testing.T) {
			it := startTestInterpreter(t, nil)
			if err := it.Exec(context.Background(), setup); err != nil {
				t.Fatal(err)
			}
			err, late := runUntilDeadline(it, test.src+"\nwhile True: pass")
			checkInterrupted(t, err, context.DeadlineExceeded)
			if late > 5*time.Second {
				t.Errorf("the Run ended %v after its context", late)
			}
			// The threads go on, and the next Run ends with its context too.
			err, late = runUntilDeadline(it, "while True: pass")
			checkInterrupted(t, err, context.DeadlineExceeded)
			if late > 5*time.Second {
				t.Errorf("the next Run ended %v after its context", late)
			}
			watchdog := time.AfterFunc(time.Minute, func() { panic("Close did not return: " + test.name) })
			defer watchdog.Stop()
			start := time.Now()
			closeTestInterpreter(t, it)
			if d := time.Since(start); d > 5*time.Second {
				t.Errorf("Close took %v", d)
			}
		})
	}
}

// TestIteratorsSharedByThreads checks that threads that take the items of one
// iterator, and give the GIL up in the middle of a builtin, get each item once.
func TestIteratorsSharedByThreads(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	err := it.Exec(context.Background(), `
import itertools, threading
N = 20_000_000
n, r = iter(range(N)), itertools.repeat(1, N)
def take():
    parts.append((sum(n), sum(r)))
parts = []
threads = [threading.Thread(target=take) for _ in range(4)]
for t in threads: t.start()
`)
	if err != nil {
		t.Fatal(err)
	}
	// Runs whose contexts have ended ask for the GIL all the time.
	for range 20 {
		runUntilDeadline(it, "while True: pass")
	}
	err = it.Exec(context.Background(), `
for t in threads: t.join()
assert [sum(p) for p in zip(*parts)] == [N * (N - 1) // 2, N], parts
`)
	if err != nil {
		t.Error(err)
	}
}
