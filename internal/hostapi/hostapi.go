// Package hostapi is what package orochi gives to the other public packages
// of the module that run interpreters (asgi, command) and does not export: package
// orochi fills it in when the program starts.
package hostapi

import (
	"context"
	"time"

	"github.com/i2y/orochi/internal/vm"
)

// New opens an *orochi.Interpreter with the configuration config, where
// orochi.New makes one of Options.
var New func(config *vm.PyConfig) (any, error)

// RunMain runs fn on the main thread state of interp, an
// *orochi.Interpreter, holding its GIL: the code that fn runs is in the main
// thread of the interpreter (threading.main_thread()), as a program's is.
// It is Interpreter.Run otherwise, without a step budget: the end of ctx
// interrupts the code, whose handlers have grace to run, and
// ErrInterpreterEnded tells that the interpreter has ended. No two RunMains
// of an interpreter run at once.
var RunMain func(interp any, ctx context.Context, grace time.Duration, fn func(ts *vm.ThreadState) error) error

// Close is Interpreter.Close of interp, whose Python code (the wait for the
// threads that are not daemons, the atexit functions, the finalizers) the
// end of ctx interrupts, with grace for its handlers.
var Close func(interp any, ctx context.Context, grace time.Duration) error

// Module is an *orochi.Module.
type Module interface{ Name() string }

// Extensions returns the entries of the table of built-in modules for modules,
// each an *orochi.Module, in an interpreter that package orochi did not open:
// that of the orochi command, or of a program that orochi-compile built. It
// is an error when Options.Modules cannot be modules either.
var Extensions func(modules []Module) ([]vm.BuiltinModule, error)
