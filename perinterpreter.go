package orochi

import (
	"errors"
	"sync"
	"sync/atomic"

	"github.com/i2y/orochi/internal/vm"
)

// PerInterpreter is a Go value of which every interpreter has its own, such as the
// open connections of an extension module:
//
//	var pools = orochi.NewPerInterpreter(func(t *orochi.Thread) (*pool, error) {
//		return &pool{conns: map[string]*conn{}}, nil
//	})
//
//	func connect(t *orochi.Thread, args orochi.Args) (orochi.Object, error) {
//		p, err := pools.Get(t)
//		...
//	}
//
// A variable of a Go package is shared by all interpreters of the process, which
// run in parallel, and an Object belongs to one interpreter.
//
// The value lives as long as its interpreter. Nothing is called at the end: register
// a function with Python's atexit module for what must be closed then.
type PerInterpreter[T any] struct {
	slot   vm.InterpSlot[interpreterValue[T]]
	create func(*Thread) (T, error)
}

// interpreterValue is the value of a PerInterpreter in one interpreter.
type interpreterValue[T any] struct {
	value atomic.Pointer[T] // nil until it is made

	mu    sync.Mutex
	maker *vm.ThreadState // the thread that makes the value, or nil
	made  chan struct{}   // closed when maker has ended
}

// NewPerInterpreter returns a PerInterpreter whose values create makes, each on the
// first Get in its interpreter. Call it once for a kind of value, for a variable of
// the package or together with the Module: each call takes a place in every
// interpreter for good.
func NewPerInterpreter[T any](create func(t *Thread) (T, error)) *PerInterpreter[T] {
	if create == nil {
		panic("orochi: NewPerInterpreter function is nil")
	}
	return &PerInterpreter[T]{slot: vm.NewInterpSlot[interpreterValue[T]](), create: create}
}

// Get returns the value of the interpreter of t, which it makes if there is none.
// Only one thread makes it while the others wait, without the GIL. After an error of
// the function of NewPerInterpreter, which Get returns, the next Get calls it again.
func (p *PerInterpreter[T]) Get(t *Thread) (T, error) {
	t.check()
	v := p.slot.Get(t.ts)
	if v == nil {
		v = new(interpreterValue[T])
		p.slot.Set(t.ts, v)
	}
	for {
		if value := v.value.Load(); value != nil {
			return *value, nil
		}
		v.mu.Lock()
		maker, made := v.maker, v.made
		if maker == nil {
			v.maker, v.made = t.ts, make(chan struct{})
		}
		v.mu.Unlock()
		var none T
		switch maker {
		case nil:
			return v.make(t, p.create)
		case t.ts:
			return none, errors.New("orochi: PerInterpreter.Get called by the function that makes the value")
		}
		ctx := t.Context()
		t.Detach(func() {
			select {
			case <-made:
			case <-ctx.Done():
			}
		})
		if err := ctx.Err(); err != nil {
			return none, err
		}
	}
}

// make makes the value with create, for the thread of t, which is v.maker.
func (v *interpreterValue[T]) make(t *Thread, create func(*Thread) (T, error)) (T, error) {
	defer func() { // also after a panic, and without the GIL when the thread has ended
		v.mu.Lock()
		defer v.mu.Unlock()
		v.maker = nil
		close(v.made)
	}()
	value, err := create(t)
	if err == nil {
		v.value.Store(&value)
	}
	return value, err
}
