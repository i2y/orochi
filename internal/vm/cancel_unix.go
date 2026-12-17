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
	sig     *_signals_runtime_state
	eventMu sync.Mutex
	ev      atomic.Pointer[chan struct{}]
	pipe    intrPipe
}

func (h *cancelHub) init(ts *ThreadState) {
	h.sig = eintr_state(ts)
	h.pipe.fd = [2]int{-1, -1}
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
	h.eventMu.Lock()
	if p := h.ev.Swap(nil); p != nil {
		close(*p)
	}
	h.eventMu.Unlock()
	h.pipe.write()
	if h.sig != nil {
		h.sig.fire_event()
		h.sig.intr_write()
	}
}

// close closes the cancellation's interrupt fd.
func (h *cancelHub) close() {
	h.pipe.close()
}
