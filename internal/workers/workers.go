// Package workers starts goroutines whose panics reach the goroutine that waits
// for them.
//
// A panic that a goroutine does not recover ends the process. Nobody else can
// recover it: not the boundary of the Run of an interpreter, which keeps the
// program of the host, and no deferred function of the one that waits runs.
package workers

import (
	"fmt"
	"runtime/debug"
	"sync"
	"sync/atomic"
)

// A Group is a sync.WaitGroup whose Wait raises a panic of its goroutines.
type Group struct {
	wg       sync.WaitGroup
	panicked atomic.Pointer[Panic]
}

// Go calls f in a goroutine.
func (g *Group) Go(f func()) {
	g.wg.Add(1)
	go func() {
		defer g.wg.Done()
		defer func() {
			if r := recover(); r != nil {
				p, ok := r.(*Panic) // of a Group that f waited for
				if !ok {
					p = &Panic{Value: r, Stack: debug.Stack()}
				}
				g.panicked.CompareAndSwap(nil, p)
			}
		}()
		f()
	}()
}

// Wait waits until the goroutines have ended. When one has panicked, Wait then
// panics with the *Panic of the first one, once.
func (g *Group) Wait() {
	g.wg.Wait()
	if p := g.panicked.Swap(nil); p != nil {
		panic(p)
	}
}

// A Panic is a panic of a goroutine of a Group. The report of Go shows the stack
// of the goroutine that waits, so the stack of the panic is part of the message.
type Panic struct {
	Value any    // what the function panicked with
	Stack []byte // the stack of its goroutine, as debug.Stack formats it
}

func (p *Panic) Error() string {
	return fmt.Sprintf("%v\n\nin another goroutine, on the stack:\n%s", p.Value, p.Stack)
}

// Unwrap returns Value if it is an error.
func (p *Panic) Unwrap() error {
	err, _ := p.Value.(error)
	return err
}
