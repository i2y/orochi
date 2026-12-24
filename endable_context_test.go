package orochi

import (
	"context"
	"sync"
	"testing"
	"time"
)

// endableContext is a context that is done when a test says so, with the error
// that the test wants: context.DeadlineExceeded for a deadline that passes at an
// exact place, however long what comes before it takes on a slow machine. The child
// process of an Executor has a clock of its own, so that needs a real deadline.
type endableContext struct {
	context.Context
	deadline time.Time
	done     chan struct{}

	mu    sync.Mutex
	err   error
	funcs map[int]func()
	count int
}

func newEndableContext() *endableContext {
	return &endableContext{
		Context:  context.Background(),
		deadline: time.Now().Add(time.Hour),
		done:     make(chan struct{}),
		funcs:    map[int]func(){},
	}
}

func (c *endableContext) Deadline() (time.Time, bool) { return c.deadline, true }
func (c *endableContext) Done() <-chan struct{}       { return c.done }

func (c *endableContext) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// AfterFunc is what package context calls for the contexts made from c.
func (c *endableContext) AfterFunc(f func()) (stop func() bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		go f()
		return func() bool { return false }
	}
	c.count++
	n := c.count
	c.funcs[n] = f
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		_, waits := c.funcs[n]
		delete(c.funcs, n)
		return waits
	}
}

// end makes c done with err, unless it is. The contexts made from c are done
// before c is, and so before end returns.
func (c *endableContext) end(err error) {
	c.mu.Lock()
	if c.err != nil {
		c.mu.Unlock()
		return
	}
	c.err = err
	funcs := c.funcs
	c.funcs = map[int]func(){}
	c.mu.Unlock()
	for _, f := range funcs {
		f()
	}
	close(c.done)
}

func TestEndableContext(t *testing.T) {
	c := newEndableContext()
	child, cancel := context.WithCancelCause(c)
	defer cancel(nil)
	limited, stop := context.WithTimeout(child, 2*time.Hour)
	defer stop()
	gone, leave := context.WithCancel(c)
	leave()
	if c.Err() != nil || limited.Err() != nil || len(c.funcs) != 1 {
		t.Fatalf("before the end: %v, %v, %d functions", c.Err(), limited.Err(), len(c.funcs))
	}
	if d, ok := limited.Deadline(); !ok || !d.Equal(c.deadline) {
		t.Errorf("the deadline is %v", d)
	}
	c.end(context.DeadlineExceeded)
	c.end(context.Canceled)
	late, stopLate := context.WithCancel(c)
	defer stopLate()
	for i, ctx := range []context.Context{c, child, limited, late} {
		if ctx.Err() != context.DeadlineExceeded {
			t.Errorf("context %d: %v", i, ctx.Err())
		}
		<-ctx.Done()
	}
	if gone.Err() != context.Canceled {
		t.Errorf("a context that had ended before: %v", gone.Err())
	}
}
