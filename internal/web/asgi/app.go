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
	"context"
	"log"
	"net/http"

	"github.com/i2y/orochi/internal/vm"
	"github.com/i2y/orochi/internal/web"
)

// Config configures an App. See the public package.
type Config struct {
	App          string
	Factory      bool
	Lifespan     string
	RootPath     string
	Interpreters int
	MaxRequests  int
	Logf         func(format string, args ...any)
	// New makes an interpreter.
	New func() (*web.Interp, error)
}

// App is an ASGI application that serves.
type App struct {
	cfg  Config
	pool *web.Pool
}

// New starts the interpreters, imports the application in each and runs its
// lifespan.startup.
func New(ctx context.Context, cfg Config) (*App, error) {
	if cfg.Logf == nil {
		cfg.Logf = log.Printf
	}
	a := &App{cfg: cfg}
	pool, err := web.Start(ctx, web.Config{
		Name:         "asgi",
		Interpreters: cfg.Interpreters,
		MaxRequests:  cfg.MaxRequests,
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
	w, err := a.pool.Acquire(r.Context())
	if err != nil {
		a.unserved(rw, r)
		return
	}
	a.serveHTTP(w, rw, r)
}

// unserved answers a request that no worker took: the App shuts down, or the
// client has left.
func (a *App) unserved(rw http.ResponseWriter, r *http.Request) {
	if r.Context().Err() == nil {
		web.WriteError(rw, http.StatusServiceUnavailable)
	}
}

// Shutdown ends the App. See the public package.
func (a *App) Shutdown(ctx context.Context) error { return a.pool.Shutdown(ctx) }
