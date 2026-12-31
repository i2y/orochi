// Package wsgi is the implementation of the public package wsgi: a server of
// WSGI applications (PEP 3333) as an http.Handler of Go's net/http.
//
// An App is a pool of interpreters (internal/web), of which each has a copy
// of the application and one or more threads that call it. The goroutine that
// net/http has for a request gives it to an interpreter with a free thread
// and waits. The thread (run, in this file) calls the application and writes
// the response itself (request.go): it releases the GIL for that, and for
// the reading of the body.
package wsgi

import (
	"context"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/internal/web"
)

// Config configures an App. See the public package.
type Config struct {
	App string
	// Object, if not NULL, is the application itself, of the only
	// interpreter that New can give; its end is the App's.
	Object       vm.Value
	Factory      bool
	ScriptName   string
	Interpreters int
	Threads      int
	Logf         func(format string, args ...any)
	// New makes an interpreter.
	New func() (*web.Interp, error)
}

// App is a WSGI application that serves.
type App struct {
	cfg  Config
	pool *web.Pool
}

// New starts the interpreters and imports the application in each.
func New(ctx context.Context, cfg Config) (*App, error) {
	if cfg.Logf == nil {
		cfg.Logf = log.Printf
	}
	if cfg.Threads == 0 {
		cfg.Threads = 1
	}
	cfg.Logf = web.Logf(cfg.Logf)
	a := &App{cfg: cfg}
	pool, err := web.Start(ctx, web.Config{
		Name:         "wsgi",
		Interpreters: cfg.Interpreters,
		MaxRequests:  cfg.Threads,
		Once:         !cfg.Object.IsNULL(),
		New:          cfg.New,
		Logf:         cfg.Logf,
		Init:         func(w *web.Worker) { w.Data = newWorker(a, w) },
		Serve:        func(ts *vm.ThreadState, w *web.Worker) error { return w.Data.(*worker).serve(ts) },
		Stop:         func(w *web.Worker, force bool) { w.Data.(*worker).stop(force) },
	})
	if err != nil {
		return nil, err
	}
	a.pool = pool
	return a, nil
}

// Closed returns the channel that closes when the App serves no more.
func (a *App) Closed() <-chan struct{} { return a.pool.Closed() }

// Shutdown ends the App. See the public package.
func (a *App) Shutdown(ctx context.Context) error { return a.pool.Shutdown(ctx) }

// ServeHTTP answers a request with the application.
func (a *App) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	q := newRequest(rw, r)
	duplex := r.Body == nil || r.Body == http.NoBody
	for {
		base, err := a.pool.Acquire(r.Context())
		if err != nil {
			if r.Context().Err() == nil {
				web.WriteError(rw, http.StatusServiceUnavailable)
			}
			return
		}
		w := base.Data.(*worker)
		q.w = w
		if !duplex {
			q.duplex(base)
			duplex = true
		}
		w.post(q)
		select {
		case <-q.done:
		case <-base.Dead():
			select {
			case <-q.done:
			default:
				if w.withdraw(q) {
					continue // the interpreter ended before: another one can
				}
				sent := q.detach()
				if q.panicked.Load() != nil {
					break
				}
				if !sent {
					web.WriteError(rw, http.StatusInternalServerError)
					return
				}
				panic(http.ErrAbortHandler)
			}
		}
		if p := q.panicked.Load(); p != nil {
			q.end()
			panic(p.value)
		}
		if q.cut {
			panic(http.ErrAbortHandler)
		}
		return
	}
}

// requestsOfTurn is the number of requests after which the interpreter lets other goroutines
// run, on one processor (web.LetOthersRun). With each request the longest waits are as
// short, but short requests wait longer: while the interpreter itself stands in the
// scheduler's queue, Go does not ask the network for new requests, except every 10 ms.
// Eight short requests take about a millisecond, and Go interrupts long ones anyway.
const requestsOfTurn = 8

// worker is an interpreter of the pool. It is a Python object too, for the
// driver (orochi._wsgi).
type worker struct {
	vm.Object
	app  *App
	base *web.Worker

	names       names
	application vm.Value
	logError    vm.Value
	failure     string // the text of a start that failed

	// begun counts the calls of next. The GIL guards it.
	begun uint

	// free delivers to the threads that wait: there are requests.
	free chan struct{}
	// stopped closes with the first stop.
	stopped chan struct{}

	mu       sync.Mutex
	stopping bool
	forced   bool
	queue    []*request
	running  map[*request]struct{}
}

func newWorker(app *App, base *web.Worker) *worker {
	return &worker{
		Object: vm.Object{ObType: &workerType}, app: app, base: base,
		free: make(chan struct{}, app.cfg.Threads), stopped: make(chan struct{}), running: make(map[*request]struct{}),
	}
}

// post gives q to a thread.
func (w *worker) post(q *request) {
	w.mu.Lock()
	w.queue = append(w.queue, q)
	w.mu.Unlock()
	select {
	case w.free <- struct{}{}:
	default: // there are as many as threads
	}
}

// withdraw takes q back, whose interpreter has ended. It returns false when
// a thread has begun it.
func (w *worker) withdraw(q *request) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	i := slices.Index(w.queue, q)
	if i < 0 {
		return false
	}
	w.queue = slices.Delete(w.queue, i, i+1)
	return true
}

// stop is the pool's Stop. With force, a thread that waits for a client
// waits no more.
func (w *worker) stop(force bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.stopping {
		w.stopping = true
		close(w.stopped)
	}
	if force && !w.forced {
		w.forced = true
		if n := len(w.running); n > 0 {
			w.log("Ending the running requests at the end of the shutdown's time")
		}
		for q := range w.running {
			q.interrupt()
		}
	}
}

// next returns the next request, or nil when the worker stops, or with an
// exception set.
func (w *worker) next(ts *vm.ThreadState) *request {
	if w.begun++; w.begun%requestsOfTurn == 0 {
		web.LetOthersRun()
	}
	for {
		w.mu.Lock()
		if len(w.queue) > 0 {
			q := w.queue[0]
			w.queue[0] = nil
			w.queue = w.queue[1:]
			w.running[q] = struct{}{}
			forced := w.forced
			w.mu.Unlock()
			if forced {
				q.interrupt()
			}
			return q
		}
		stopping := w.stopping
		w.mu.Unlock()
		if stopping {
			return nil
		}
		if vm.PyThread_WaitChan(ts, w.free, w.stopped, nil) == vm.WaitInterrupted && vm.PyErr_CheckSignals(ts) != 0 {
			return nil
		}
	}
}

// run is the method run() of the driver's threads: it answers requests until
// the worker stops.
func (w *worker) run(ts *vm.ThreadState) vm.Value {
	for {
		q := w.next(ts)
		if q == nil {
			if vm.PyErr_Occurred(ts) != nil {
				return vm.NULL
			}
			return vm.Py_None
		}
		ok := q.serve(ts)
		w.mu.Lock()
		delete(w.running, q)
		w.mu.Unlock()
		w.base.Release()
		if !ok {
			if w.app.cfg.Threads == 1 {
				return vm.NULL
			}
			// Only the main thread ends the interpreter, and that one waits
			// for the others: with one of them less it would be no use.
			vm.PyErr_Clear(ts)
		}
	}
}

// serve is the Serve of the pool.
func (w *worker) serve(ts *vm.ThreadState) error {
	driver := vm.PyImport_ImportModule(ts, "orochi._wsgi")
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
		vm.ValueOf(w), app, vm.PyBool_FromLong(c.Factory), vm.PyLong_FromLong(int64(c.Threads)),
	}, nil)
	if r.IsNULL() {
		return web.PythonError(ts)
	}
	if w.failure != "" {
		return errors.New(w.failure)
	}
	return nil
}

func (w *worker) log(text string) { w.app.cfg.Logf("%s", text) }

// logException writes text and the traceback of exc to the log.
func (w *worker) logException(ts *vm.ThreadState, text string, exc vm.Value) {
	if vm.PyObject_Vectorcall(ts, w.logError, []vm.Value{vm.PyUnicode_FromString(text), exc}, nil).IsNULL() {
		err := web.PythonError(ts)
		w.log(text + "\n" + strings.TrimSpace(vm.PyErr_FormatExceptionNoCode(ts, exc, "")) +
			"\nIts traceback could not be printed: " + err.Error())
	}
}

/* ----- the methods of the driver */

func workerOf(self vm.Value) *worker { return vm.ObjectOf[worker](self) }

// workerStart is start(application, log_error, FileWrapper).
func workerStart(ts *vm.ThreadState, self vm.Value, args []vm.Value) vm.Value {
	w := workerOf(self)
	if len(args) != 3 || !w.application.IsNULL() {
		vm.PyErr_SetString(ts, vm.PyExc_TypeError, "start() is the driver's, which calls it once")
		return vm.NULL
	}
	w.application, w.logError = args[0], args[1]
	if !w.names.init(ts, &w.app.cfg, args[2]) {
		return vm.NULL
	}
	w.base.Ready()
	return vm.Py_None
}

func workerRun(ts *vm.ThreadState, self vm.Value) vm.Value {
	w := workerOf(self)
	if w.application.IsNULL() {
		vm.PyErr_SetString(ts, vm.PyExc_RuntimeError, "run() before start()")
		return vm.NULL
	}
	return w.run(ts)
}

// workerFail is fail(text): the start failed.
func workerFail(ts *vm.ThreadState, self, text vm.Value) vm.Value {
	workerOf(self).failure = web.Str(ts, text)
	return vm.Py_None
}

// workerLog is log(text).
func workerLog(ts *vm.ThreadState, self, text vm.Value) vm.Value {
	workerOf(self).log(web.Str(ts, text))
	return vm.Py_None
}
