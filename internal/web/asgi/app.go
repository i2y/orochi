// Package asgi is the implementation of the public package asgi: a server
// of ASGI 3.0 applications as an http.Handler of Go's net/http.
//
// An App is a pool of interpreters (internal/web), of which each has a copy
// of the application and one goroutine that runs an asyncio event loop. A
// request is a session (session.go, http.go): the goroutine that net/http has
// for it gives it to the loop of the interpreter with the fewest requests, as
// an event in the inbox of its worker (worker.go), and then writes the
// response, which it gets as Go values. The goroutines of requests never use
// a Python object and never take the GIL.
//
// The driver, the Python module orochi._asgi, makes the event loop, imports
// the application and speaks the lifespan protocol with it.
package asgi

import (
	"cmp"
	"context"
	"log"
	"net/http"
	"sync"
	"time"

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
	Lifespan     string
	RootPath     string
	Interpreters int
	MaxRequests  int
	// WebSocketMaxSize is the size of the largest message of a client, and
	// WebSocketPing the time after which one that sends nothing is asked.
	WebSocketMaxSize int64
	WebSocketPing    time.Duration
	// LingerTime, HurriedTime and WriteTime take the place of lingerTime,
	// hurriedTime and writeTime, if they are not 0. Only tests set them, whose
	// clients then need not be in time.
	LingerTime, HurriedTime, WriteTime time.Duration
	Logf                               func(format string, args ...any)
	// New makes an interpreter.
	New func() (*web.Interp, error)
}

// App is an ASGI application that serves.
type App struct {
	cfg  Config
	pool *web.Pool

	mu      sync.Mutex
	sockets int                    // the websockets that ServeHTTP serves
	idle    chan struct{}          // closes when sockets is 0, if not nil
	conns   map[*liveConn]struct{} // of the websockets that are open or close
}

// New starts the interpreters, imports the application in each and runs its
// lifespan.startup.
func New(ctx context.Context, cfg Config) (*App, error) {
	if cfg.Logf == nil {
		cfg.Logf = log.Printf
	}
	if cfg.WebSocketMaxSize == 0 {
		cfg.WebSocketMaxSize = 16 << 20
	}
	if cfg.WebSocketPing == 0 {
		cfg.WebSocketPing = 20 * time.Second
	}
	cfg.Logf = web.Logf(cfg.Logf)
	cfg.LingerTime = cmp.Or(cfg.LingerTime, lingerTime)
	cfg.HurriedTime = cmp.Or(cfg.HurriedTime, hurriedTime)
	cfg.WriteTime = cmp.Or(cfg.WriteTime, writeTime)
	a := &App{cfg: cfg}
	pool, err := web.Start(ctx, web.Config{
		Name:         "asgi",
		Interpreters: cfg.Interpreters,
		MaxRequests:  cfg.MaxRequests,
		Once:         !cfg.Object.IsNULL(),
		New:          cfg.New,
		Logf:         cfg.Logf,
		Init:         func(w *web.Worker) { w.Data = newWorker(a, w) },
		Serve:        func(ts *vm.ThreadState, w *web.Worker) error { return w.Data.(*worker).serve(ts) },
		Stop: func(w *web.Worker, force bool) {
			kind := evStop
			if force {
				kind = evForce
			}
			w.Data.(*worker).post(kind, nil)
		},
	})
	if err != nil {
		return nil, err
	}
	a.pool = pool
	return a, nil
}

// ServeHTTP answers a request with the application.
func (a *App) ServeHTTP(rw http.ResponseWriter, r *http.Request) {
	socket := isWebSocket(r)
	if socket {
		if !checkHandshake(rw, r) {
			return
		}
		a.count(1)
		defer a.count(-1)
	}
	addr, unix := web.LocalAddr(r)
	w, err := a.pool.Acquire(r.Context())
	switch {
	case err != nil:
		a.unserved(rw, r)
	case socket:
		a.serveWebSocket(w, rw, r, addr, unix)
	default:
		a.serveHTTP(w, rw, r, addr, unix)
	}
}

func (a *App) count(n int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sockets += n
	if a.sockets == 0 && a.idle != nil {
		close(a.idle)
		a.idle = nil
	}
}

// unserved answers a request that no worker took: the App shuts down, or the
// client has left.
func (a *App) unserved(rw http.ResponseWriter, r *http.Request) {
	if r.Context().Err() == nil {
		web.WriteError(rw, http.StatusServiceUnavailable)
	}
}

func (a *App) addConn(c *liveConn) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.conns == nil {
		a.conns = make(map[*liveConn]struct{})
	}
	a.conns[c] = struct{}{}
}

func (a *App) removeConn(c *liveConn) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.conns, c)
}

// hurry gives the clients of the websockets less time: also those of which the
// loop knows nothing any more, as their application has returned.
func (a *App) hurry() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for c := range a.conns {
		c.hurry()
	}
}

// CloseWebSockets closes the websockets that are open.
func (a *App) CloseWebSockets() {
	a.hurry()
	a.pool.Each(func(w *web.Worker) { w.Data.(*worker).post(evSockets, nil) })
}

// Closed returns the channel that closes when the App serves no more.
func (a *App) Closed() <-chan struct{} { return a.pool.Closed() }

// Shutdown ends the App. See the public package.
func (a *App) Shutdown(ctx context.Context) error {
	a.hurry()
	err := a.pool.Shutdown(ctx)
	// The Close frames can still be on their way: http.Server knows nothing
	// of these connections. They end by themselves (hurriedTime).
	a.mu.Lock()
	idle := make(chan struct{})
	switch {
	case a.sockets == 0:
		close(idle)
	case a.idle != nil:
		idle = a.idle
	default:
		a.idle = idle
	}
	a.mu.Unlock()
	select {
	case <-idle:
	case <-time.After(3 * a.cfg.HurriedTime):
	}
	return err
}
