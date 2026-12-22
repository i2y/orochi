package vm

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestInterpQueuesPutAfterRemoval checks that a queue keeps what is put
// after the last item was removed with the interpreter that put it, while
// an item of another interpreter stays. CPython writes to the freed item
// there, so this compares with no reference.
func TestInterpQueuesPutAfterRemoval(t *testing.T) {
	out, errs, _ := runOrochi(`
import _interpreters, _interpqueues as Q
REMOVE = 1
q = Q.create(0, REMOVE, -1)
Q.put(q, "a")
i = _interpreters.create()
_interpreters.run_string(i, f"import _interpqueues as Q; Q.put({q}, 'b')")
print(Q.get_count(q))
_interpreters.destroy(i)
print(Q.get_count(q))
Q.put(q, "c")
print(Q.get_count(q), Q.get(q)[0], Q.get(q)[0])
`)
	if want := "2\n1\n2 a c\n"; out != want || errs != "" {
		t.Errorf("got %q, want %q\n%s", out, want, errs)
	}
}

// TestInterpQueuesDeepTupleNoHang checks that putting a tuple nested deeper
// than the C recursion limit raises RecursionError at once and does not
// hang. The structured cross-interpreter conversion of such a tuple fails
// with RecursionError; the full fallback then used to pickle every
// sub-object as the recursion unwound, which is an uninterruptible O(n^2)
// loop that holds the GIL and never returns (see _PyObject_GetXIData). Run
// in a goroutine with a deadline so a regression fails the test instead of
// hanging the whole package.
func TestInterpQueuesDeepTupleNoHang(t *testing.T) {
	done := make(chan string, 1)
	go func() {
		out, _, _ := runOrochi(`
import _interpqueues as Q
x = ()
for _ in range(20000): x = (x,)
q = Q.create(5, 3)
try:
    Q.put(q, x)
    print('shared')
except RecursionError:
    print('RecursionError')
`)
		done <- out
	}()
	select {
	case out := <-done:
		if out != "RecursionError\n" {
			t.Errorf("got %q, want %q", out, "RecursionError\n")
		}
	case <-time.After(60 * time.Second):
		t.Fatal("cross-interpreter put of a deeply nested tuple did not return in 60s (hang)")
	}
}

// TestInterpQueuesPutEndsWithRun checks that the conversion of a nested tuple
// for another interpreter, in which no Python code runs, ends with the budget
// of the Run: that of a tuple around a lock, which fails again at each level
// with a pickle and a repr of all levels below, and that of tuples that hold
// the same tuple twice, which has 2**20 items for 20 tuples. The budgets are
// spent at the levels on the way back from the lock, and among the items.
func TestInterpQueuesPutEndsWithRun(t *testing.T) {
	for _, tt := range []struct {
		name, setup string
		steps       int64
	}{
		{"unpicklable", `
x = _thread.allocate_lock()
for _ in range(2000): x = (x,)
`, 2500},
		{"shared items", `
x = ()
for _ in range(20): x = (x, x)
`, 2500},
	} {
		t.Run(tt.name, func(t *testing.T) {
			main, _ := newSubinterpRun(t)
			PyThreadState_WatchContext(main, context.Background(), time.Second)
			if e := subinterpExec(main, "import _interpqueues as Q, _thread\nq = Q.create(0)\n"+tt.setup); e != "" {
				t.Fatalf("the setup raised %q", e)
			}
			if !PyThreadState_SetMaxSteps(main, tt.steps, errors.New("budget")) {
				t.Fatal("PyThreadState_SetMaxSteps refused the budget")
			}
			if got := subinterpExec(main, "Q.put(q, x)"); got != "KeyboardInterrupt" {
				t.Errorf("put ended with %q, not with the interrupt of the budget", got)
			}
		})
	}
}
