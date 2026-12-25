// Values of the process that are made once: orochi's own. sync.Once counts its
// function as done when that has panicked, and the next caller goes on with a value
// that is half made; these two do not (with_lock.go says why that matters).

package vm

import (
	"sync"
	"sync/atomic"
)

// retryOnce is sync.Once for a value that can be made anew: when f panics, the
// next Do calls its function again. f makes the value aside, or writes the same
// again.
type retryOnce struct {
	done atomic.Bool
	mu   sync.Mutex
}

func (o *retryOnce) Do(f func()) {
	if !o.done.Load() {
		o.do(f)
	}
}

func (o *retryOnce) do(f func()) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.done.Load() {
		f()
		o.done.Store(true)
	}
}

// failOnce is sync.Once for a value that cannot be made a second time: after a
// panic of f every Do panics with the same value, as the function of sync.OnceFunc
// does, so that nobody goes on with what f has left.
type failOnce struct {
	once    sync.Once
	ok      bool
	mistake any
}

func (o *failOnce) Do(f func()) {
	o.once.Do(func() {
		defer func() {
			if !o.ok {
				if o.mistake = recover(); o.mistake == nil {
					o.mistake = "orochi: a value of the process is half made"
				}
				panic(o.mistake)
			}
		}()
		f()
		o.ok = true
	})
	if !o.ok {
		panic(o.mistake)
	}
}
