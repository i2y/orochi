// Package hostapi is what package orochi gives to the other public packages
// of the module that run interpreters (asgi, command) and does not export:
// package orochi fills it in when the program starts.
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

// CommandConfinement is what the orochi command asks the operating system to
// confine its own process to, for the program that it runs in a sandbox, and
// what it hands the process that it starts again as.
type CommandConfinement struct {
	// Code, Read and Write are the entries of the sandbox, and Net and Exec
	// say that it has the others (vm.SandboxConfig).
	Code, Read, Write []string
	Net, Exec         bool
	// Own are directories that the interpreter reads for itself, and its
	// code cannot.
	Own []string
	// Temp is AOTRoot.Temp of package vm, the directory in which the
	// interpreter makes files that it removes at once, or "".
	Temp string
	// Environ is the environment of the new process.
	Environ []string
	// Payload is for the new process (ResumeCommand), and Secret too: no other
	// process and no code that the new one runs can see it on the way, as they
	// could see the environment in which Payload may go.
	Payload []byte
	Secret  []byte
}

// ConfineCommand executes the program of this process again, as the same
// process, with the command line of now and the environment c.Environ,
// confined by the operating system to c. It returns only an error: the system
// cannot confine it.
var ConfineCommand func(c CommandConfinement) error

// RestartCommand is ConfineCommand without the confinement.
var RestartCommand func(c CommandConfinement) error

// ResumeCommand completes the confinement in the process that ConfineCommand
// or RestartCommand executed, before it runs any code: policy returns the
// CommandConfinement of the payload, the same as before. It reports whether
// this is such a process. When it returns an error, the process may be
// confined to less than it should be, and must end.
var ResumeCommand func(policy func(payload, secret []byte) (CommandConfinement, error)) (bool, error)
