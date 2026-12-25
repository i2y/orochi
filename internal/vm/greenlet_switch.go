package vm

import (
	"fmt"
	"runtime"
	"runtime/debug"
)

// This file is how one greenlet gives the thread to another one: the only part
// of the greenlets that knows of goroutines. It is orochi's own; greenlet copies
// pieces of the C stack.
//
// Each greenlet that has started is a goroutine, the main greenlet that of its
// thread, and one goroutine of a thread runs at a time. The others wait, each
// on a channel of its own. The thread state goes from hand to hand with the
// signal that wakes the next one, so nothing of it is used by two goroutines at
// a time. A greenlet that ends is a goroutine that ends.
//
// A thread ends its own greenlets, and no other thread does it for one: their Go
// code uses the thread state until it returns.

// A greenletStrand is the goroutine of a greenlet.
type greenletStrand struct {
	// wake has room for one signal: the goroutine that sends it goes on to
	// wait, or ends.
	wake chan greenletSignal
}

// greenletSignal says why a goroutine goes on.
type greenletSignal struct {
	why greenletWhy
	// panicked is the value of the panic of greenletPanics.
	panicked any
}

type greenletWhy uint8

const (
	// greenletSwitches is a switch.
	greenletSwitches greenletWhy = iota
	// greenletUnwinds ends a goroutine that nobody switches to any more: its Go
	// code returns, and no Python code runs (greenletThread.end).
	greenletUnwinds
	// greenletMustEnd ends such a goroutine of a thread without the GIL: only
	// the deferred calls of its Go code run.
	greenletMustEnd
	// greenletPanics and greenletExits tell the main greenlet that the goroutine
	// of another greenlet of the thread ended with a panic, or with
	// runtime.Goexit.
	greenletPanics
	greenletExits
)

func newGreenletStrand() greenletStrand {
	return greenletStrand{wake: make(chan greenletSignal, 1)}
}

// start runs f, the greenlet's code, on a new goroutine. The caller must not use
// the thread state any more until its own wait returns.
func (s greenletStrand) start(f func()) { go f() }

// resume lets the goroutine of s go on. For the caller, it is as start.
func (s greenletStrand) resume(sig greenletSignal) { s.wake <- sig }

// wait stops the calling goroutine, that of s, until another one resumes it, and
// reports whether the greenlet is to be unwound. It does not return if the
// goroutine must end. In the main greenlet, the panic of another greenlet's Go
// code goes on here, as does its runtime.Goexit: the deferred calls that wait for
// them (guardRun, thread_run) are on this goroutine.
func (s greenletStrand) wait() (unwinds bool) {
	sig := <-s.wake
	return sig.why != greenletSwitches && sig.stops() // small enough to be inlined
}

// stops is the rest of wait, for all but a switch.
func (sig greenletSignal) stops() (unwinds bool) {
	switch sig.why {
	case greenletMustEnd, greenletExits:
		runtime.Goexit()
	case greenletPanics:
		panic(sig.panicked)
	}
	return sig.why == greenletUnwinds
}

// GreenletPanic is the value of a panic that began in Go code called by another
// greenlet than the main one of its thread, and that goes on in the goroutine
// that runs the thread. The report of Go shows the stack of that goroutine, so
// the stack of the panic is part of the message.
type GreenletPanic struct {
	// Value is what the code panicked with.
	Value any
	// Stack is the stack of its goroutine, as debug.Stack formats it.
	Stack []byte
	// origin and frame are what panic_origin says of the panic.
	origin panicOrigin
	frame  runtime.Frame
}

func (p *GreenletPanic) Error() string {
	return fmt.Sprintf("%v\n\nin a greenlet, on the stack:\n%s", p.Value, p.Stack)
}

// Unwrap returns Value if it is an error.
func (p *GreenletPanic) Unwrap() error {
	err, _ := p.Value.(error)
	return err
}

// greenlet_panicked returns the value with which the panic r of the greenlet
// code of ts, which the caller has recovered, goes on in the main greenlet. The
// ends of a run keep their value, as the deferred calls that wait for them know
// them by it.
func greenlet_panicked(ts *ThreadState, r any) any {
	switch r := r.(type) {
	case runExit:
		return r
	case *GreenletPanic:
		return r // from the greenlets of another interpreter on this thread
	}
	if run_is_fault(ts, r) {
		return r
	}
	run_fatal(ts, r)
	p := &GreenletPanic{Value: r, Stack: debug.Stack()}
	p.origin, p.frame = panic_origin(r)
	return p
}
