package orochi

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
)

// counter is the value of the tests: a number, and an object of its interpreter.
type interpreterCounter struct {
	n   int64
	obj Object
}

// counterModule has the function next, which counts in its interpreter.
func counterModule(counters *PerInterpreter[*interpreterCounter]) *Module {
	return NewModule("counter", Members{"next": Func("next", func(t *Thread, args Args) (Object, error) {
		c, err := counters.Get(t)
		if err != nil {
			return Object{}, err
		}
		c.n++
		return t.Call(c.obj, t.NewInt(c.n))
	})})
}

// TestPerInterpreter checks that each interpreter has one value of its own, which the
// first Get makes.
func TestPerInterpreter(t *testing.T) {
	made := 0
	counters := NewPerInterpreter(func(th *Thread) (*interpreterCounter, error) {
		made++
		if made == 1 {
			return nil, ValueError.Errorf("not yet")
		}
		obj, err := th.Eval("lambda n: n * 10")
		return &interpreterCounter{obj: obj}, err
	})
	var its [2]*testInterpreter
	for i := range its {
		its[i] = startTestInterpreter(t, func(o *Options) { o.Modules = []*Module{counterModule(counters)} })
		defer closeTestInterpreter(t, its[i])
	}
	if made != 0 {
		t.Errorf("%d values before the first Get", made)
	}
	for _, step := range []struct {
		it   int
		code string
	}{
		{0, "import counter\ntry:\n    counter.next()\nexcept ValueError as e:\n    assert str(e) == 'not yet'\nelse:\n    raise AssertionError"},
		{0, "assert [counter.next(), counter.next()] == [10, 20]"},
		{1, "import counter\nassert counter.next() == 10"},
		{0, "assert counter.next() == 30"},
		{1, "assert counter.next() == 20"},
		// The module of a host is not for interpreters that are isolated, unless the
		// code says so. They have values of their own.
		{0, `
from concurrent import interpreters
interp = interpreters.create()
interp.exec("import _imp\n_imp._override_multi_interp_extensions_check(-1)\nimport counter\nassert counter.next() == 10")
interp.close()
assert counter.next() == 40`},
	} {
		if err := its[step.it].Exec(context.Background(), step.code); err != nil {
			t.Errorf("%s: %v", step.code, err)
		}
	}
	if made != 4 {
		t.Errorf("made %d times, want 4", made)
	}
}

// TestPerInterpreterThreads calls Get in several threads while the value is being
// made: it is made once, and a Run that waits for it can be cancelled.
func TestPerInterpreterThreads(t *testing.T) {
	var made, asked atomic.Int64
	waiting, goOn := make(chan struct{}), make(chan struct{})
	counters := NewPerInterpreter(func(th *Thread) (*interpreterCounter, error) {
		made.Add(1)
		th.Detach(func() { close(waiting); <-goOn })
		obj, err := th.Eval("int")
		return &interpreterCounter{obj: obj}, err
	})
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	const threads = 4
	results := make(chan *interpreterCounter, threads)
	get := func() {
		err := it.Run(context.Background(), func(th *Thread) error {
			asked.Add(1)
			c, err := counters.Get(th)
			results <- c
			return err
		})
		if err != nil {
			t.Error(err)
		}
	}
	go get()
	<-waiting
	ctx, cancel := context.WithCancel(context.Background())
	err := it.Run(ctx, func(th *Thread) error {
		go cancel()
		_, err := counters.Get(th)
		return err
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("a cancelled Run: %v", err)
	}
	for range threads - 1 {
		go get()
	}
	for asked.Load() < threads { // a Run gets the GIL only while the others wait without it
		if err := it.Exec(context.Background(), "pass"); err != nil {
			t.Fatal(err)
		}
	}
	close(goOn)
	first := <-results
	for range threads - 1 {
		if c := <-results; c != first || c == nil {
			t.Errorf("another value: %p, want %p", c, first)
		}
	}
	if made.Load() != 1 {
		t.Errorf("made %d times", made.Load())
	}
}

// TestPerInterpreterFaults checks a function that asks for the value that it is to
// make, and one that panics.
func TestPerInterpreterFaults(t *testing.T) {
	it := startTestInterpreter(t, nil)
	defer closeTestInterpreter(t, it)
	var own *PerInterpreter[int]
	own = NewPerInterpreter(func(th *Thread) (int, error) { return own.Get(th) })
	panics := true
	later := NewPerInterpreter(func(*Thread) (int, error) {
		if panics {
			panic("no value")
		}
		return 7, nil
	})
	err := it.Run(context.Background(), func(th *Thread) error {
		if _, err := own.Get(th); err == nil || !strings.Contains(err.Error(), "called by the function that makes the value") {
			t.Errorf("Get in the function itself: %v", err)
		}
		func() {
			defer func() {
				if r := recover(); r != "no value" {
					t.Errorf("recovered %v", r)
				}
			}()
			later.Get(th)
		}()
		panics = false
		if v, err := later.Get(th); v != 7 || err != nil {
			t.Errorf("after a panic: %d, %v", v, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
