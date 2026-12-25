//go:build darwin || linux

package vm

import (
	"sync"
	"sync/atomic"
)

// cancelHub wakes the waits of the thread of a cancellation (cancel.go). A
// thread that handles the signals of its run watches the run's event and
// interrupt fd in its waits (signalmodule_eintr.go), which the
// cancellation fires and writes to as well; another thread watches the
// cancellation's own.
type cancelHub struct {
	eventMu sync.Mutex // guards sig
	sig     *_signals_runtime_state
	ev      atomic.Pointer[chan struct{}]
	pipe    intrPipe
	// shared is the interrupt fd that the thread watches in place of the one of
	// pipe, or nil (cancel_at_end).
	shared *endingPipe
}

// endingPipe is the interrupt fd that the waits of the threads of an
// interpreter watch. Nothing is written to it, which one of the threads would
// read: the finalization of the interpreter closes the write end, and the read
// end is readable for all from then on. The last thread closes it.
type endingPipe struct {
	intrPipe
	// mu of intrPipe guards users, the number of the threads, and ended.
	users int
	ended bool
}

func (h *cancelHub) init(ts *ThreadState) {
	h.sig = eintr_state(ts)
	h.pipe.fd = [2]int{-1, -1}
}

// cancel_handles_signals gives the cancellation of ts the signal state of its
// run, which the initialization of the interpreter has just made: the context
// of that is watched from before.
func cancel_handles_signals(ts *ThreadState) {
	if c := ts.cancel; c != nil {
		c.hub.eventMu.Lock()
		c.hub.sig = eintr_state(ts)
		c.hub.eventMu.Unlock()
	}
}

// event returns the cancellation's event: a channel that the next move of
// the cancellation closes.
func (h *cancelHub) event() <-chan struct{} {
	// A wait that takes the event as wake closes it wakes at once, as it
	// must: the event is read without the mutex.
	if p := h.ev.Load(); p != nil {
		return *p
	}
	h.eventMu.Lock()
	defer h.eventMu.Unlock()
	if p := h.ev.Load(); p != nil {
		return *p
	}
	ch := make(chan struct{})
	h.ev.Store(&ch)
	return ch
}

// wake wakes the waits of the thread: the cancellation moved on.
func (h *cancelHub) wake() {
	var sig *_signals_runtime_state
	with_lock(&h.eventMu, func() {
		if p := h.ev.Swap(nil); p != nil {
			close(*p)
		}
		sig = h.sig
	})
	h.pipe.write()
	if sig != nil {
		sig.fire_event()
		sig.intr_write()
	}
}

// close closes the cancellation's interrupt fd.
func (h *cancelHub) close() {
	h.pipe.close()
	if h.shared != nil {
		h.shared.leave()
	}
}

// share makes the thread of h watch the interrupt fd of the threads of
// interp.
func (h *cancelHub) share(interp *Interpreter) {
	p := &interp.endingPipe
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.users == 0 && p.fd == [2]int{} {
		p.fd = [2]int{-1, -1}
	}
	p.users++
	h.shared = p
}

// leave ends the use of p by a thread.
func (p *endingPipe) leave() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.users--; p.users == 0 && p.ended {
		p.forget()
	}
}

// finish wakes the waits that watch p, whose cancellations have ended.
func (p *endingPipe) finish() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ended = true; p.users == 0 {
		if p.fd != [2]int{} {
			p.forget()
		}
		return
	}
	p.forget_end(1)
}
