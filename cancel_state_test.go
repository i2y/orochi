package orochi

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

// startCancelledHost returns an interpreter with the function cancelled(x) of
// the module host, which ends the context of its Run with the function returned,
// and calls fn with x once the cancellation has started.
func startCancelledHost(t *testing.T, fn func(*Thread, Object) error) (*testInterpreter, *context.CancelFunc) {
	cancel := new(context.CancelFunc)
	cancelled := Func("cancelled", func(th *Thread, args Args) (Object, error) {
		(*cancel)()
		for {
			if _, err := th.Eval("1"); err != nil {
				break
			}
			time.Sleep(time.Millisecond)
		}
		if err := fn(th, args.Arg(0)); err != nil {
			return Object{}, err
		}
		return th.FromGo(nil)
	})
	it := startTestInterpreter(t, func(o *Options) {
		o.Modules = []*Module{NewModule("host", Members{"cancelled": cancelled})}
	})
	return it, cancel
}

// TestCancelLeavesClassesWhole checks that the interrupt does not stop the
// assignment of a special method half way: the subclasses follow the class.
func TestCancelLeavesClassesWhole(t *testing.T) {
	it, cancel := startCancelledHost(t, func(th *Thread, cls Object) error {
		three, err := th.Attr(cls, "three")
		if err != nil {
			return err
		}
		return th.SetAttr(cls, "__len__", three)
	})
	defer closeTestInterpreter(t, it)
	if err := it.Exec(context.Background(), `
import host
class A:
    def three(self): return 3
class B(A): pass
class C(B): pass
`); err != nil {
		t.Fatal(err)
	}
	var ctx context.Context
	ctx, *cancel = context.WithCancel(context.Background())
	defer (*cancel)()
	err := it.Run(ctx, func(th *Thread) error { return th.Exec("host.cancelled(A)") })
	checkInterrupted(t, err, context.Canceled)
	if err := it.Exec(context.Background(), "assert [len(c()) for c in (A, B, C)] == [3, 3, 3]"); err != nil {
		t.Error(err)
	}
}

// TestSpecialMethodOfDiamonds checks that a special method that is assigned to
// a class reaches every subclass, also when there are too many ways to them to
// walk each.
func TestSpecialMethodOfDiamonds(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := it.Exec(ctx, classDiamonds+`
class Own(A):
    def __len__(self): return 5
class Below(Own): pass
classes, todo = {top}, [top]
while todo:
    for c in todo.pop().__subclasses__():
        if c not in classes:
            classes.add(c)
            todo.append(c)
assert len(classes) == 123, len(classes)
for n in 1, 2:
    top.__len__ = lambda self: n
    assert {c: len(c()) for c in classes} == {c: 5 if c in (Own, Below) else n for c in classes}
del top.__len__
assert {c for c in classes if hasattr(c, '__len__')} == {Own, Below}
for c in classes - {Own, Below}:
    try:
        len(c())
    except TypeError:
        pass
    else:
        assert False, c
`); err != nil {
		t.Error(err)
	}
}

// TestRunsWhileOthersAreCancelled checks that the builtins of a Run, which
// give the GIL up to cancelled Runs, return the right results, and that a list
// that a cancelled Run makes shorter meanwhile gives an error and no data that
// cannot be read.
func TestRunsWhileOthersAreCancelled(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	if err := it.Exec(context.Background(), `
import json, marshal, pickle
def deep(make, n):
    v = 7
    for _ in range(n):
        v = make([v, v])
    return v
a, b = deep(tuple, 21), deep(tuple, 21)
text = json.dumps(deep(list, 21))
data = marshal.dumps(a, 2)
shared = {}
`); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ name, src string }{
		{"compare", "assert a == b"},
		{"json", "assert json.dumps(a) == text"},
		{"marshal", "assert marshal.dumps(a, 2) == data"},
		{"repr", "assert repr(a).count('7') == 2**21"},
		{"sort", "l = [(a, 2), (b, 1), (a, 0)]\nl.sort()\nassert [i for _, i in l] == [0, 1, 2]"},
		{"changed list", `
shared = [a, *range(1000)]
try:
    result = marshal.loads(marshal.dumps(shared, 2))
except RuntimeError as e:
    assert str(e) == 'list changed size during iteration', e
else:
    assert result[0] == a and result[1:] == list(range(1000))
`},
	} {
		t.Run(test.name, func(t *testing.T) {
			done := make(chan error, 1)
			go func() { done <- it.Exec(context.Background(), test.src) }()
			for {
				err, _ := runUntilDeadline(it, `
try:
    while True: pass
except KeyboardInterrupt:
    if type(shared) is list: shared.clear()
`)
				checkInterrupted(t, err, context.DeadlineExceeded)
				select {
				case err := <-done:
					if err != nil {
						t.Error(err)
					}
					return
				default:
				}
			}
		})
	}
}

// TestCloseWithBusySubinterpreter checks that the end of the context and Close
// get the GIL from a thread of a subinterpreter that keeps it in a builtin,
// where the subinterpreter shares the GIL and where it has its own.
func TestCloseWithBusySubinterpreter(t *testing.T) {
	for _, config := range []string{"legacy", "isolated"} {
		t.Run(config, func(t *testing.T) {
			it := startTestInterpreter(t, nil)
			if err := it.Exec(context.Background(), fmt.Sprintf(`
import _interpreters, warnings
warnings.simplefilter('ignore')
config = _interpreters.new_config(%q, allow_daemon_threads=True)
interp = _interpreters.create(config)
assert _interpreters.exec(interp, 'import itertools, threading') is None
`, config)); err != nil {
				t.Fatal(err)
			}
			watchdog := time.AfterFunc(time.Minute, func() { panic("the interpreter did not stop") })
			defer watchdog.Stop()
			// The Run without a context would wait for good, as it would in
			// CPython.
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			defer cancel()
			err := it.Exec(ctx, `_interpreters.exec(interp, """if True:
    threading.Thread(target=lambda: sum(itertools.count()), daemon=True).start()
    while True: pass
""")
while True: pass`)
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("Run returned %v", err)
			}
			closeTestInterpreter(t, it)
		})
	}
}

// TestExecutorWithBusyThread checks that Execute returns after its time limit
// and that Close returns while a thread of the session keeps the GIL in a
// builtin.
func TestExecutorWithBusyThread(t *testing.T) {
	e := newTestExecutor(t, ExecOptions{Limits: Limits{Timeout: 500 * time.Millisecond}, CancelGrace: 200 * time.Millisecond})
	watchdog := time.AfterFunc(time.Minute, func() { panic("the Executor did not stop") })
	defer watchdog.Stop()
	for _, code := range []string{
		"import itertools, threading\nfor _ in range(2): threading.Thread(target=lambda: sum(itertools.count())).start()\nwhile True: pass",
		"while True: pass",
	} {
		if res := execute(t, e, code); res.Stop != StopTime {
			t.Errorf("the cell stopped with %v (%v)", res.Stop, res.Exception)
		}
	}
	if err := e.Close(); err != nil {
		t.Error(err)
	}
}
