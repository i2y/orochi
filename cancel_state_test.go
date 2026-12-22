package orochi

import (
	"context"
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
