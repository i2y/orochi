// The context of the work of a coroutine function of the host (hostasync.go).

package vm

import (
	"context"
	"runtime"
	"sync"
	"time"
	"unsafe"
	"weak"
)

// hostContext is the context of a work. It has the values and the deadline of
// its parent, the context of the Run whose Python code made the call, and is
// done when that is, when the interpreter ends (home), or when nobody waits for
// the result of the work any more.
//
// context.WithCancel would make one that stays in its parent until somebody
// cancels it. Nobody does when the result of a call still needs the context,
// as the rows of a database query do, and the parent can live as long as a
// server. This one watches its parent only once somebody asks for its Done, and
// leaves it when Go finds that nothing refers to the context any more, nor to
// the channel that Done returned (forgotten).
type hostContext struct{ s *hostContextState }

// hostContextState is what a hostContext and its parents share. It does not
// refer to the hostContext, but in after.
type hostContextState struct {
	parent context.Context
	home   *hostHome

	mu   sync.Mutex
	done chan struct{} // nil until the first Done
	err  error
	// after are the functions of AfterFunc.
	after map[*hostAfter]struct{}
	// leave ends the watch of the parents, if there is one.
	leave [2]func() bool
	// waits is what done was, once nothing refers to the hostContext.
	waits weak.Pointer[byte]
}

// hostAfter is a function of AfterFunc. ctx keeps the context from being
// forgotten.
type hostAfter struct {
	f   func()
	ctx *hostContext
}

func newHostContext(parent context.Context, home *hostHome) *hostContext {
	return &hostContext{&hostContextState{parent: parent, home: home}}
}

// Deadline returns the deadline of the parent.
func (c *hostContext) Deadline() (time.Time, bool) { return c.s.parent.Deadline() }

// Value returns the value of the parent for key.
func (c *hostContext) Value(key any) any { return c.s.parent.Value(key) }

func (c *hostContext) String() string { return "orochi.AsyncWork" }

// Err returns nil until the context is done.
func (c *hostContext) Err() error {
	s := c.s
	var err error
	with_lock(&s.mu, func() { err = s.err })
	if err != nil {
		return err
	}
	// Nobody may have asked for Done.
	if err = s.parent.Err(); err == nil {
		err = s.home.ctx.Err()
	}
	if err != nil {
		err = s.cancel(err)
	}
	return err
}

// Done returns the channel that is closed when the context is done.
func (c *hostContext) Done() <-chan struct{} {
	c.Err() // one of the parents can be done already
	s := c.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done == nil {
		s.done = make(chan struct{})
		if s.err != nil {
			close(s.done)
			return s.done
		}
		for i, parent := range [...]context.Context{s.parent, s.home.ctx} {
			if parent.Done() != nil {
				s.leave[i] = context.AfterFunc(parent, func() { s.home.guard(func() { s.cancel(parent.Err()) }) })
			}
		}
		runtime.AddCleanup(c, func(s *hostContextState) { s.home.guard(s.forgotten) }, s)
	}
	return s.done
}

// AfterFunc calls f on a goroutine of its own once the context is done, unless
// the function that it returns is called before. Package context uses it for the
// contexts that are made from this one.
func (c *hostContext) AfterFunc(f func()) (stop func() bool) {
	c.Done() // so that the parents are watched
	s := c.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		go f()
		return func() bool { return false }
	}
	a := &hostAfter{f, c}
	if s.after == nil {
		s.after = make(map[*hostAfter]struct{})
	}
	s.after[a] = struct{}{}
	return func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		_, waits := s.after[a]
		delete(s.after, a)
		return waits
	}
}

// forgotten is called when nothing refers to the context any more. Somebody can
// still wait for the channel of its Done: only when nothing refers to that
// either, the context leaves its parents.
func (s *hostContextState) forgotten() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return
	}
	channel := *(**byte)(unsafe.Pointer(&s.done)) // a channel is a pointer
	s.waits = weak.Make(channel)
	s.done = nil
	runtime.AddCleanup(channel, func(s *hostContextState) { s.home.guard(func() { s.cancel(context.Canceled) }) }, s)
}

// cancel ends the context with err, unless it has ended already, and returns the
// error with which it ended.
func (s *hostContextState) cancel(err error) error {
	var leave [2]func() bool
	var after map[*hostAfter]struct{}
	with_lock(&s.mu, func() {
		if s.err != nil {
			err = s.err
			return
		}
		s.err = err
		done := s.done
		if channel := s.waits.Value(); channel != nil {
			done = *(*chan struct{})(unsafe.Pointer(&channel))
		}
		if done != nil {
			close(done)
		}
		leave, after = s.leave, s.after
		s.leave, s.after = [2]func() bool{}, nil
	})
	for _, f := range leave {
		if f != nil {
			f()
		}
	}
	for a := range after {
		go a.f()
	}
	return err
}

func (c *hostContext) cancel(err error) { c.s.cancel(err) }
