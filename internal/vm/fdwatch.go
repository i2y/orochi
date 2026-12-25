// FDWatcher: the readiness of file descriptors as a Go channel, for an event
// loop that waits for Go code and for descriptors at once (internal/web).
//
// orochi: CPython has no counterpart. select.kqueue and select.epoll, which
// asyncio's selectors use, block their thread in the kernel, where a Go
// program can wake it only through one more descriptor. Here a goroutine
// waits in the kernel, and only while the loop waits and has descriptors: a
// loop without any makes no system call.
//
// The descriptors are level-triggered, as those of asyncio's selectors. The
// goroutine makes one wait each time that the loop arms it, and then keeps
// what it found until the loop takes it, so that a descriptor that stays
// ready does not make it spin.

package vm

import (
	"sync"
	"weak"
)

// The events of a descriptor, with the values of selectors.EVENT_READ and
// EVENT_WRITE.
const (
	FDRead  = 1
	FDWrite = 2
)

// FDEvent says that the descriptor FD is ready for Events.
type FDEvent struct {
	FD     int
	Events int
}

// FDWatcher watches descriptors. Its methods are called with the GIL of the
// interpreter that made it.
type FDWatcher struct {
	poller fdPoller
	// interp is the interpreter that made it.
	interp weak.Pointer[Interpreter]
	// c delivers once for each Arm, when there are events to Take.
	c chan struct{}
	// arm makes the goroutine wait once; closing it ends the goroutine,
	// which closes done.
	arm  chan struct{}
	done chan struct{}

	// armed says that the goroutine waits, or has found events that nobody
	// took yet.
	armed bool
	// dropped are the descriptors whose events were given up while the
	// goroutine waited: what it finds for them can be about a file that has
	// been closed since, whose number another one has now.
	dropped map[int]struct{}
	closed  bool

	mu    sync.Mutex
	found []FDEvent // guarded by mu
}

// NewFDWatcher returns a watcher without descriptors, or nil with OSError
// set.
func NewFDWatcher(ts *ThreadState) *FDWatcher {
	w := &FDWatcher{c: make(chan struct{}, 1), interp: interpreterWeakPointer(ts.interp)}
	if errno := w.poller.open(); errno != 0 {
		PyErr_SetFromErrno(ts, PyExc_OSError, errno)
		return nil
	}
	return w
}

// C returns the channel that delivers when an armed watcher has events.
func (w *FDWatcher) C() <-chan struct{} { return w.c }

// Set changes the events for which fd is watched from old to events (0: it
// is not watched), and returns 0, or -1 with OSError set. A sandboxed
// interpreter can watch its own descriptors only.
func (w *FDWatcher) Set(ts *ThreadState, fd, old, events int) int {
	if w.closed {
		PyErr_SetString(ts, PyExc_ValueError, "I/O operation on closed selector")
		return -1
	}
	if events == 0 && w.armed {
		if w.dropped == nil {
			w.dropped = make(map[int]struct{})
		}
		w.dropped[fd] = struct{}{}
	}
	held, ok := sandboxFdWatch(ts, fd)
	if !ok {
		if events == 0 {
			return 0 // closed: the kernel does not watch it any more
		}
		PyErr_SetFromErrno(ts, PyExc_OSError, ts.errno)
		return -1
	}
	errno := w.poller.set(fd, old, events)
	if held {
		sandboxFdDone(ts, fd)
	}
	if errno != 0 && events != 0 {
		PyErr_SetFromErrno(ts, PyExc_OSError, errno)
		return -1
	}
	return 0
}

// Poll returns the events that there are now, without a wait, appended to
// buf. While the watcher is armed, they are the ones that its goroutine
// found.
func (w *FDWatcher) Poll(buf []FDEvent) []FDEvent {
	if w.closed {
		return buf
	}
	if w.armed {
		select {
		case <-w.c:
			return w.Take(buf)
		default:
			return buf
		}
	}
	return w.poller.wait(buf, false)
}

// Arm makes the watcher wait for events, which C announces.
func (w *FDWatcher) Arm() {
	if w.armed || w.closed {
		return
	}
	w.armed = true
	if w.arm == nil {
		w.arm = make(chan struct{}, 1)
		w.done = make(chan struct{})
		go w.run()
	}
	w.arm <- struct{}{}
}

// run is the goroutine of w.
func (w *FDWatcher) run() {
	defer close(w.done)
	run_guard_of(w.interp, func() {
		var buf []FDEvent
		for range w.arm {
			buf = w.poller.wait(buf[:0], true)
			with_lock(&w.mu, func() { w.found = append(w.found[:0], buf...) })
			w.c <- struct{}{}
		}
	})
}

// Take appends to buf the events that C announced, and disarms w.
func (w *FDWatcher) Take(buf []FDEvent) []FDEvent {
	with_lock(&w.mu, func() {
		for _, e := range w.found {
			if _, dropped := w.dropped[e.FD]; !dropped {
				buf = append(buf, e)
			}
		}
		w.found = w.found[:0]
	})
	clear(w.dropped)
	w.armed = false
	return buf
}

// Close ends the goroutine of w and closes its descriptors.
func (w *FDWatcher) Close() {
	if w.closed {
		return
	}
	w.closed = true
	if w.arm != nil {
		w.poller.wake()
		close(w.arm)
		<-w.done
	}
	w.poller.close()
}
