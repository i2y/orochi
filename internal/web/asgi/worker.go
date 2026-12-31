package asgi

import (
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/internal/web"
)

// worker is an interpreter of the pool with its event loop. It is a Python
// object too: the driver (orochi._asgi) reaches Go through its methods.
//
// The fields after mu are guarded by it; the others belong to the thread of
// the loop, which uses them with the GIL.
type worker struct {
	vm.Object
	app  *App
	base *web.Worker

	// wake delivers when the loop sleeps and there is news.
	wake chan struct{}

	// port tells the loop that the works of coroutine functions of the host
	// have returned (attach).
	port *vm.HostPort

	names names
	// The driver gave these to start.
	loop        vm.Value
	application vm.Value
	state       vm.Value
	run         vm.Value // the coroutine function of a request
	context     vm.Value // of the driver, which the tasks copy
	stopped     vm.Value // the future that the driver waits for
	logError    vm.Value // log(text, exception)
	futureType  vm.Value
	cancelled   vm.Value // the class CancelledError
	taskType    vm.Value
	goneError   vm.Value // the class ClientDisconnected
	started     bool
	stopping    bool
	forced      bool
	over        bool   // the driver has been told to stop
	closing     bool   // the loop has ended, and cancels its tasks
	failure     string // the text of a start that failed

	// live is the list of the sessions whose task has not ended, and heads
	// are those whose response has begun but was not handed on, because its
	// first body may come soon.
	live  session
	nlive int
	// factory is the loop's task factory, when it has one (NULL or None:
	// none).
	factory  vm.Value
	heads    []*httpSession
	oldHeads int // of heads, those that were there in the last select
	// ts is the thread of the loop, and selecting says that it is in
	// selectEvents.
	ts        *vm.ThreadState
	selecting bool
	spare     []event
	timer     *time.Timer
	watcher   *vm.FDWatcher
	keys      map[int]watchedKey
	fdBuf     []vm.FDEvent
	handOvers      // of functions to threads (jobs.go)
	crew      crew // the loop's own threads (crew.go)

	mu       sync.Mutex
	inbox    []event
	sleeping bool
	kicked   bool
}

// watchedKey is a descriptor that the loop watches: the SelectorKey, and
// its events.
type watchedKey struct {
	key    vm.Value
	events int
}

// eventKind says what an event tells the loop.
type eventKind uint8

const (
	// evStart: a session begins.
	evStart eventKind = iota
	// evReceive: receive has something to give.
	evReceive
	// evSend: the writer has caught up.
	evSend
	// evStop and evForce: the pool's Stop.
	evStop
	evForce
	// evSockets: CloseWebSockets.
	evSockets
	// evWorks: works of coroutine functions of the host have returned.
	evWorks
)

// event is news for the loop from another goroutine.
type event struct {
	kind eventKind
	s    *session
}

func newWorker(app *App, base *web.Worker) *worker {
	w := &worker{Object: vm.Object{ObType: &workerType}, app: app, base: base, wake: make(chan struct{}, 1)}
	w.live.next, w.live.prev = &w.live, &w.live
	return w
}

// post gives an event to the loop. Any goroutine calls it.
func (w *worker) post(kind eventKind, s *session) {
	w.mu.Lock()
	w.inbox = append(w.inbox, event{kind, s})
	w.rouse()
	w.mu.Unlock()
}

// rouse ends the sleep of the loop. The caller holds w.mu.
func (w *worker) rouse() {
	if w.sleeping {
		w.sleeping = false
		select {
		case w.wake <- struct{}{}:
		default: // not reached: awake takes what a sleep left
		}
	}
}

// take returns the events that came since the last take, and whether the
// loop was kicked (wakeUp). When there is nothing and sleep is set, the loop
// sleeps from then on, until awake: the next news sends to w.wake.
func (w *worker) take(sleep bool) (events []event, kicked bool) {
	w.mu.Lock()
	events, w.inbox = w.inbox, w.spare
	w.spare = nil
	kicked, w.kicked = w.kicked, false
	w.sleeping = sleep && len(events) == 0 && !kicked
	w.mu.Unlock()
	return events, kicked
}

// awake ends the sleep that take began.
func (w *worker) awake() {
	w.mu.Lock()
	w.sleeping = false
	select {
	case <-w.wake:
	default:
	}
	w.mu.Unlock()
}

// kick makes the loop return from its select: another thread gave it
// something to do (call_soon_threadsafe).
func (w *worker) kick() {
	w.mu.Lock()
	w.kicked = true
	w.rouse()
	w.mu.Unlock()
}

// serve is the Serve of the pool.
func (w *worker) serve(ts *vm.ThreadState) error {
	defer w.close()
	w.ts = ts
	if !w.names.init(ts) {
		return web.PythonError(ts)
	}
	driver := vm.PyImport_ImportModule(ts, "orochi._asgi")
	if driver.IsNULL() {
		return web.PythonError(ts)
	}
	serve := vm.PyObject_GetAttrString(ts, driver, "serve")
	if serve.IsNULL() {
		return web.PythonError(ts)
	}
	c := &w.app.cfg
	app := c.Object
	if app.IsNULL() {
		app = vm.PyUnicode_FromString(c.App)
	}
	r := vm.PyObject_Vectorcall(ts, serve, []vm.Value{
		vm.ValueOf(w), app, vm.PyBool_FromLong(c.Factory), vm.PyUnicode_FromString(c.Lifespan),
		vm.PyBool_FromLong(w.base.Slot == 0),
	}, nil)
	if r.IsNULL() {
		return web.PythonError(ts)
	}
	if w.failure != "" {
		return errors.New(w.failure)
	}
	return nil
}

// close ends what w has outside Python.
func (w *worker) close() {
	if w.port != nil {
		w.port.Close()
	}
	if w.watcher != nil {
		w.watcher.Close()
	}
	if w.timer != nil {
		w.timer.Stop()
	}
}

// selectEvents is the select of the loop's selector: it handles the news of
// the server and returns the list of the pairs of the descriptors that are
// ready. It returns after timeout, and as soon as the loop has something to
// do.
func (w *worker) selectEvents(ts *vm.ThreadState, timeout vm.Value) vm.Value {
	if ts != w.ts || w.selecting {
		// The code of the application can reach it (loop._selector).
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, "select() is the event loop's, in its thread")
		return vm.NULL
	}
	w.selecting = true
	defer func() { w.selecting = false }()
	w.newRound()
	web.LetOthersRun()

	// The starts that the last select saw have waited for a whole round of
	// the loop: their body does not come at once.
	w.flushHeads(w.oldHeads)
	w.oldHeads = len(w.heads)

	block, limited := true, false
	var wait time.Duration
	if !timeout.IsNULL() && !vm.Is(timeout, vm.Py_None) {
		seconds := vm.PyFloat_AsDouble(ts, timeout)
		if seconds == -1 && vm.PyErr_Occurred(ts) != nil {
			return vm.NULL
		}
		limited = true
		block = seconds > 0
		wait = time.Duration(min(seconds, 1e9) * 1e9)
	}
	var expired <-chan time.Time
	for {
		events, kicked := w.take(block)
		if len(events) > 0 {
			ok := w.handle(ts, events)
			clear(events)
			w.spare = events[:0]
			if !ok {
				return vm.NULL
			}
		}
		if kicked && !w.anyio {
			w.findAnyIO(ts)
		}
		if len(events) > 0 || kicked || !block {
			return w.ready(ts, w.pollFDs())
		}
		w.flushHeads(len(w.heads))
		if fds := w.pollFDs(); len(fds) > 0 {
			w.awake()
			return w.ready(ts, fds)
		}
		var watched <-chan struct{}
		if len(w.keys) > 0 {
			w.watcher.Arm()
			watched = w.watcher.C()
		}
		if limited && expired == nil {
			if w.timer == nil {
				w.timer = time.NewTimer(wait)
			} else {
				w.timer.Reset(wait)
			}
			expired = w.timer.C
		}
		result := vm.PyThread_WaitChan(ts, w.wake, watched, expired)
		w.awake()
		switch result {
		case vm.WaitAlso:
			w.fdBuf = w.watcher.Take(w.fdBuf[:0])
			return w.ready(ts, w.fdBuf)
		case vm.WaitTimeout:
			block = false
		case vm.WaitInterrupted:
			if vm.PyErr_CheckSignals(ts) != 0 {
				return vm.NULL
			}
			// Nothing is ready, as after EINTR: a handler may have given
			// the loop something to do.
			return w.ready(ts, nil)
		}
	}
}

// pollFDs returns the descriptors that are ready now.
func (w *worker) pollFDs() []vm.FDEvent {
	if len(w.keys) == 0 {
		return nil
	}
	w.fdBuf = w.watcher.Poll(w.fdBuf[:0])
	return w.fdBuf
}

// ready returns the pairs (key, events) of the descriptors fds, as the
// select of a selector does.
func (w *worker) ready(ts *vm.ThreadState, fds []vm.FDEvent) vm.Value {
	if len(fds) == 0 {
		return w.names.empty
	}
	list := vm.PyList_New(0)
	for _, e := range fds {
		k, ok := w.keys[e.FD]
		if !ok || e.Events&k.events == 0 {
			continue
		}
		pair := vm.PyTuple_Pack(k.key, vm.PyLong_FromLong(int64(e.Events&k.events)))
		if vm.PyList_Append(ts, vm.ValueOf(list), pair) < 0 {
			return vm.NULL
		}
	}
	return vm.ValueOf(list)
}

// putBack gives back the events that handle has not come to. The loop, which an
// exception leaves, runs once more for the cleanup of its tasks, and that can
// wait for them.
func (w *worker) putBack(events []event) {
	w.mu.Lock()
	w.inbox = slices.Concat(events, w.inbox)
	w.mu.Unlock()
}

// handle tells the sessions the news. It returns false with an exception
// that ends the loop.
func (w *worker) handle(ts *vm.ThreadState, events []event) bool {
	for i, e := range events {
		ok := true
		switch e.kind {
		case evStart:
			if w.over || w.closing {
				w.base.Release()
				e.s.proto.refuse()
				continue
			}
			ok = w.begin(ts, e.s)
		case evReceive:
			ok = e.s.wakeAll(ts, &e.s.receivers)
		case evSend:
			ok = e.s.wakeAll(ts, &e.s.senders)
		case evStop, evForce:
			ok = w.stop(ts, e.kind == evForce)
		case evSockets:
			w.goingAway(true)
		case evWorks:
			ok = w.port.Drain(ts)
		}
		if !ok {
			w.putBack(events[i+1:])
			return false
		}
	}
	return true
}

// stop ends the serving once no session lives, or, with force, now: it
// gives the driver's future its result.
func (w *worker) stop(ts *vm.ThreadState, force bool) bool {
	first := !w.stopping
	w.stopping = true
	w.forced = w.forced || force
	if first {
		w.goingAway(false)
	}
	return w.checkStopped(ts)
}

// goingAway tells the sessions, or only the websockets, that the server
// shuts down.
func (w *worker) goingAway(sockets bool) {
	for s := w.live.next; s != &w.live; s = s.next {
		if _, is := s.proto.(*wsSession); is || !sockets {
			s.proto.goingAway()
		}
	}
}

// checkStopped gives the driver's future its result when the serving has
// ended: whether sessions are left.
func (w *worker) checkStopped(ts *vm.ThreadState) bool {
	if !w.stopping || !w.started || w.nlive > 0 && !w.forced {
		return true
	}
	w.over = true
	return w.resolve(ts, w.stopped, vm.PyBool_FromLong(w.nlive > 0))
}

// resolve gives the future fut the result, unless it is done.
func (w *worker) resolve(ts *vm.ThreadState, fut, result vm.Value) bool {
	done := vm.PyObject_CallMethodNoArgs(ts, fut, w.names.done)
	if done.IsNULL() {
		return false
	}
	if vm.Is(done, vm.Py_True) {
		return true
	}
	return !vm.PyObject_CallMethodOneArg(ts, fut, w.names.setResult, result).IsNULL()
}

// newFuture returns a future of the loop.
func (w *worker) newFuture(ts *vm.ThreadState) vm.Value {
	return vm.PyObject_Vectorcall(ts, w.futureType, []vm.Value{w.loop}, w.names.kwLoop)
}

// log writes text, which can have several lines, to the log.
func (w *worker) log(text string) { w.app.cfg.Logf("%s", text) }

// logException writes text and the traceback of exc to the log.
func (w *worker) logException(ts *vm.ThreadState, text string, exc vm.Value) {
	if vm.PyObject_Vectorcall(ts, w.logError, []vm.Value{vm.PyUnicode_FromString(text), exc}, nil).IsNULL() {
		err := web.PythonError(ts)
		w.log(text + "\n" + vm.PyErr_FormatExceptionNoCode(ts, exc, "") + "\nIts traceback could not be printed: " + err.Error())
	}
}
