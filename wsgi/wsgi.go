// Package wsgi serves WSGI applications (PEP 3333), such as those of Django
// and Flask, from a Go program: an App is an http.Handler.
//
//	app, err := wsgi.New(ctx, wsgi.Config{
//		App:     "mysite.wsgi:application",
//		Options: orochi.Options{Stdlib: stdlib.FS, Path: []string{"/srv/mysite"}},
//	})
//	...
//	srv := &http.Server{Addr: "127.0.0.1:8000", Handler: app}
//
// An App runs the application in one interpreter, or in several at once
// (Config.Interpreters), each with its own GIL and its own copy of the
// application, as the worker processes of another server have. An
// interpreter runs Config.Threads requests at once; further requests wait
// until a thread is free.
//
// To end, let the http.Server finish its requests and then the App:
//
//	srv.Shutdown(ctx)
//	app.Shutdown(ctx)
//
// Package asgi is the same for ASGI applications.
package wsgi

import (
	"context"
	"errors"
	"net/http"

	"github.com/i2y/orochi"
	"github.com/i2y/orochi/internal/web/embed"
	impl "github.com/i2y/orochi/internal/web/wsgi"
)

// Config configures an App.
type Config struct {
	// App names the application, "module:attribute", as in
	// "mysite.wsgi:application". The module is imported in each
	// interpreter, from Options.Path.
	App string
	// Factory says that the attribute is a function without arguments that
	// returns the application.
	Factory bool
	// Interpreters is the number of interpreters; 0 is 1, for applications
	// that keep data in global variables. More of them use more processors:
	// runtime.GOMAXPROCS(0) is one for each. Each needs memory for its own
	// copy of the application.
	Interpreters int
	// Threads is the number of the requests that an interpreter runs at
	// once, each in a thread; 0 is 1, for applications that are not safe
	// for threads. One interpreter's threads take turns on its GIL: they
	// help an application that waits (for a database, for a slow client),
	// not one that computes.
	Threads int
	// Options are the options of each interpreter. Its Stdlib or its Path
	// must have the standard library. MaxSteps must be 0: the budget would
	// be that of all requests together. Options.Stderr is wsgi.errors.
	Options orochi.Options
	// ScriptName is SCRIPT_NAME: the path below which a proxy, or the
	// program's http.StripPrefix, has put the application, without a slash
	// at its end.
	ScriptName string
	// Logf logs the errors of the application, with their tracebacks, and
	// the ends of interpreters. Nil is log.Printf.
	Logf func(format string, args ...any)
}

// App is a WSGI application that serves requests. Its methods can be called
// from several goroutines at once.
type App struct {
	impl *impl.App
}

// New makes the interpreters and imports the application in each. It returns
// when all of them can serve, or with the error of the first that failed.
// The end of ctx ends the wait, not the App.
//
// SIGINT is the program's, which ends the App with Shutdown: Python's own
// handler, which raises KeyboardInterrupt, is not installed in these
// interpreters (signal.getsignal(SIGINT) is None). The application can set a
// handler.
func New(ctx context.Context, cfg Config) (*App, error) {
	if cfg.Options.MaxSteps != 0 {
		return nil, errors.New("wsgi: Config.Options.MaxSteps must be 0")
	}
	if cfg.Threads < 0 {
		return nil, errors.New("wsgi: Config.Threads is negative")
	}
	app, err := impl.New(ctx, impl.Config{
		App:          cfg.App,
		Factory:      cfg.Factory,
		ScriptName:   cfg.ScriptName,
		Interpreters: cfg.Interpreters,
		Threads:      cfg.Threads,
		Logf:         cfg.Logf,
		New:          embed.New(cfg.Options),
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

// Shutdown ends the App. New requests get status 503, and those that run
// have until the end of ctx. Then their waits for clients end, and a second
// later the code of the application is interrupted; Shutdown then returns
// the error of ctx.
func (a *App) Shutdown(ctx context.Context) error { return a.impl.Shutdown(ctx) }
