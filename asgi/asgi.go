// Package asgi serves ASGI 3.0 applications, such as those of FastAPI and
// Starlette, from a Go program: an App is an http.Handler.
//
//	app, err := asgi.New(ctx, asgi.Config{
//		App:     "main:app",
//		Options: orochi.Options{Stdlib: stdlib.FS, Path: []string{"/srv/app"}},
//	})
//	...
//	srv := &http.Server{Addr: "127.0.0.1:8000", Handler: app}
//
// The program has the http.Server: TLS, HTTP/2, time limits, the size of
// headers and bodies (http.MaxBytesHandler) and the routes beside the
// application are its own.
//
// An App runs the application in one interpreter, or in several at once
// (Config.Interpreters). Each has its own GIL, its own asyncio event loop and
// its own copy of the application: a global variable of the application is
// one per interpreter, as it is one per process with several worker
// processes of another server. A request goes to the interpreter that has the
// fewest.
//
// How often Go collects garbage is the program's choice, also for the objects of
// the application: with debug.SetGCPercent(500), where Go's default is 100,
// requests of a FastAPI application are 10 to 15% faster, for a heap that grows
// to three times the size.
//
// To end, let the http.Server finish its requests and then the App:
//
//	srv.Shutdown(ctx)
//	app.Shutdown(ctx)
//
// Websockets come over HTTP/1.1, without compression. They are not among the
// requests that http.Server.Shutdown waits for: App.Shutdown closes them, or
// App.CloseWebSockets earlier, with srv.RegisterOnShutdown(app.CloseWebSockets).
package asgi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/i2y/orochi"
	impl "github.com/i2y/orochi/internal/web/asgi"
	"github.com/i2y/orochi/internal/web/embed"
)

// Config configures an App.
type Config struct {
	// App names the application, "module:attribute", as in "main:app". The
	// module is imported in each interpreter, from Options.Path.
	App string
	// Factory says that the attribute is a function without arguments that
	// returns the application.
	Factory bool
	// Interpreters is the number of interpreters; 0 is 1, for applications
	// that keep data in global variables. More of them use more processors:
	// runtime.GOMAXPROCS(0) is one for each. Each needs memory for its own
	// copy of the application, 100 MB and more for one of FastAPI.
	Interpreters int
	// Options are the options of each interpreter. Its Stdlib or its Path
	// must have the standard library. MaxSteps must be 0: the budget would
	// be that of all requests together.
	Options orochi.Options
	// Lifespan is "auto", "on" or "off". With "off", the application gets
	// no lifespan scope. With "auto", the zero value, one that raises an
	// exception for it is taken as one that does not support the protocol;
	// with "on", New fails with the exception.
	Lifespan string
	// RootPath is the path below which a proxy, or the program's
	// http.StripPrefix, has put the application: root_path of its scopes,
	// and the begin of their path.
	RootPath string
	// MaxRequests is the number of requests that run at once in one
	// interpreter; 0 is no limit. More requests wait until one has ended.
	MaxRequests int
	// WebSocketMaxSize is the size in bytes of the largest message that a
	// client can send over a websocket; 0 is 16 MiB. A larger one ends the
	// websocket with code 1009.
	WebSocketMaxSize int64
	// WebSocketPing is the time after which the client of a websocket that
	// sends nothing gets a ping; 0 is 20 seconds, and with a negative time
	// it gets none. One that does not answer in the same time is gone.
	WebSocketPing time.Duration
	// Logf logs the errors of the application, with their tracebacks, and
	// the ends of interpreters. Nil is log.Printf.
	Logf func(format string, args ...any)
}

// App is an ASGI application that serves requests. Its methods can be called
// from several goroutines at once.
type App struct {
	impl *impl.App
}

// New makes the interpreters, imports the application in each and lets it
// start (lifespan.startup). It returns when all of them can serve, or with
// the error of the first that failed. The end of ctx ends the wait, not the
// App.
//
// SIGINT is the program's, which ends the App with Shutdown: Python's own
// handler, which raises KeyboardInterrupt, is not installed in these
// interpreters (signal.getsignal(SIGINT) is None). The application can set a
// handler.
func New(ctx context.Context, cfg Config) (*App, error) {
	switch cfg.Lifespan {
	case "":
		cfg.Lifespan = "auto"
	case "auto", "on", "off":
	default:
		return nil, fmt.Errorf("asgi: Config.Lifespan is %q, not \"auto\", \"on\" or \"off\"", cfg.Lifespan)
	}
	if cfg.WebSocketMaxSize < 0 {
		return nil, errors.New("asgi: Config.WebSocketMaxSize is negative")
	}
	if cfg.Options.MaxSteps != 0 {
		return nil, errors.New("asgi: Config.Options.MaxSteps must be 0")
	}
	app, err := impl.New(ctx, impl.Config{
		App:              cfg.App,
		Factory:          cfg.Factory,
		Lifespan:         cfg.Lifespan,
		RootPath:         cfg.RootPath,
		Interpreters:     cfg.Interpreters,
		MaxRequests:      cfg.MaxRequests,
		WebSocketMaxSize: cfg.WebSocketMaxSize,
		WebSocketPing:    cfg.WebSocketPing,
		Logf:             cfg.Logf,
		New:              embed.New(cfg.Options),
	})
	if err != nil {
		return nil, err
	}
	return &App{app}, nil
}

// ServeHTTP answers r with the application.
//
// An exception of the application gives a response with status 500, and its
// traceback goes to the log. When the response has begun, the connection is
// cut off instead, as an http.Handler does with http.ErrAbortHandler.
func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) { a.impl.ServeHTTP(w, r) }

// CloseWebSockets closes the websockets that are open now, with code 1012.
func (a *App) CloseWebSockets() { a.impl.CloseWebSockets() }

// Shutdown ends the App. New requests get status 503, those that run have
// until the end of ctx, and websockets are closed with code 1012. Then the
// application ends what it began (lifespan.shutdown), and the interpreters
// close. When ctx ends first, the tasks of the requests are cancelled, code
// that does not end then is interrupted, and Shutdown returns the error of
// ctx.
func (a *App) Shutdown(ctx context.Context) error { return a.impl.Shutdown(ctx) }
