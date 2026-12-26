package orochi

import (
	"errors"
	"fmt"
	"testing"
)

// ownedKit is a module with a class whose instances own their values, and one
// of borrowed views of them.
type ownedKit struct {
	counter *Class[*ownedCounter]
	view    *Class[*ownedCounter]
	module  *Module
}

type ownedCounter struct{ n int64 }

func newOwnedKit() *ownedKit {
	k := &ownedKit{}
	value := map[string]Attr[*ownedCounter]{"n": {
		Get: func(t *Thread, c *ownedCounter) (Object, error) { return t.NewInt(c.n), nil },
	}}
	k.view = NewClass(ClassDef[*ownedCounter]{Name: "View", Attrs: value})
	k.counter = NewClass(ClassDef[*ownedCounter]{
		Name:  "Counter",
		Owned: true,
		Attrs: value,
		New:   func(t *Thread, args Args) (*ownedCounter, error) { return &ownedCounter{}, nil },
		Methods: map[string]Method[*ownedCounter]{
			"add": func(t *Thread, c *ownedCounter, args Args) (Object, error) {
				c.n++
				return t.NewInt(c.n), nil
			},
			"copy": func(t *Thread, c *ownedCounter, args Args) (Object, error) {
				return k.counter.Bind(t, &ownedCounter{c.n})
			},
			"view": func(t *Thread, c *ownedCounter, args Args) (Object, error) {
				return k.view.Bind(t, c)
			},
		},
	})
	k.module = NewModule("counting", Members{
		"Counter": k.counter,
		"View":    k.view,
		"make": Func("make", func(t *Thread, args Args) (Object, error) {
			return k.counter.Bind(t, &ownedCounter{100})
		}),
		"borrow": Func("borrow", func(t *Thread, args Args) (Object, error) {
			return k.view.Bind(t, &ownedCounter{100})
		}),
		"release": Func("release", func(t *Thread, args Args) (Object, error) {
			if args.Len() != 1 {
				return Object{}, errors.New("release takes one argument")
			}
			if err := k.counter.Release(t, args.Arg(0)); err != nil {
				return Object{}, err
			}
			return t.FromGo(nil)
		}),
	})
	return k
}

const ownedChecks = `
def ended(f):
    try:
        f()
    except ReferenceError:
        return True
    return False
`

// TestClassOwned checks that the binding of an instance of a class with Owned
// ends neither with the Run, the Python thread or the instance that made it,
// however it was made, and that Release ends it, with the views chained to it.
func TestClassOwned(t *testing.T) {
	k := newOwnedKit()
	it := startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{k.module} })
	defer closeTestInterpreter(t, it)
	var host Object
	runClass(t, it, func(th *Thread) error {
		var err error
		if host, err = k.counter.Bind(th, &ownedCounter{7}); err != nil {
			return err
		}
		if err := th.SetAttr(th.Main(), "host", host); err != nil {
			return err
		}
		return th.Exec(ownedChecks + `
import counting, gc, threading
made = {'new': counting.Counter(), 'make': counting.make()}
made['copy'] = made['make'].copy()
borrowed = {'borrow': counting.borrow()}
def work():
    made['thread new'] = counting.Counter()
    made['thread make'] = counting.make()
    made['thread copy'] = made['make'].copy()
    borrowed['thread'] = counting.borrow()
th = threading.Thread(target=work)
th.start()
th.join()
assert ended(lambda: borrowed['thread'].n)
view = made['copy'].view()
`)
	})
	runClass(t, it, func(th *Thread) error {
		if v, ok := k.counter.Value(th, host); !ok || v.n != 7 {
			return fmt.Errorf("Value after the Run is %v, %v", v, ok)
		}
		if err := th.Exec(`
gc.collect()
assert host.add() == 8
assert {name: c.add() for name, c in made.items()} == {
    'new': 1, 'make': 101, 'copy': 101, 'thread new': 1, 'thread make': 101, 'thread copy': 101}
# A view, whose class does not own its values, is bound as long as the instance
# that it came from; one without such an instance ended with its Run.
assert view.n == 101
assert ended(lambda: borrowed['borrow'].n)
# The end of the instance that made another does not end that one.
counting.release(made['make'])
assert ended(made['make'].add) and ended(lambda: made['make'].n)
assert made['copy'].add() == 102
counting.release(made['copy'])
assert ended(made['copy'].add) and ended(lambda: view.n)
assert made['thread copy'].add() == 102
`); err != nil {
			return err
		}
		if err := k.counter.Release(th, host); err != nil {
			return err
		}
		if v, ok := k.counter.Value(th, host); ok || v != nil {
			return fmt.Errorf("Value after Release is %v, %v", v, ok)
		}
		return th.Exec("assert ended(host.add)")
	})
}
