package orochi

import (
	"context"
	"errors"
	"sync/atomic"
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
import host
def start(f):
    def run():
        host.begun()
        f()
        host.ended()
    threading.Thread(target=run, daemon=True).start()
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
			var ended atomic.Int64
			// The context ends once the thread has begun.
			in := newInterruption(10*time.Millisecond, context.DeadlineExceeded)
			host := NewModule("host", Members{"begun": in.function(), "ended": Func("ended", func(*Thread, Args) (Object, error) {
				ended.Add(1)
				return None, nil
			})})
			it := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{host} })
			if err := it.Exec(context.Background(), setup); err != nil {
				t.Fatal(err)
			}
			err, _ := in.run(t, it, test.src+"\nwhile True: pass")
			checkInterrupted(t, err, context.DeadlineExceeded)
			// The threads go on, and the next Run ends with its context too,
			// also when it waits for the GIL until then.
			ctx := newEndableContext()
			time.AfterFunc(30*time.Millisecond, func() { ctx.end(context.DeadlineExceeded) })
			mustReturn(t, "the next Run", func() { err = it.Exec(ctx, "while True: pass") })
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("the next Run returned %v", err)
			}
			// The Runs did not wait for the end of a builtin.
			if n := ended.Load(); n != 0 {
				t.Errorf("%d of the threads have ended", n)
			}
			watchdog := time.AfterFunc(hangTime, func() { panic("Close did not return: " + test.name) })
			defer watchdog.Stop()
			closeTestInterpreter(t, it)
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
	// Runs whose contexts end ask for the GIL, some before they have it.
	for range 20 {
		ctx := newEndableContext()
		time.AfterFunc(5*time.Millisecond, func() { ctx.end(context.DeadlineExceeded) })
		mustReturn(t, "a Run", func() { err = it.Exec(ctx, "while True: pass") })
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("a Run returned %v", err)
		}
	}
	err = it.Exec(context.Background(), `
for t in threads: t.join()
assert [sum(p) for p in zip(*parts)] == [N * (N - 1) // 2, N], parts
`)
	if err != nil {
		t.Error(err)
	}
}
