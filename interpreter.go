package orochi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/i2y/orochi/internal/ownlib"
	"github.com/i2y/orochi/internal/vm"
)

// Options configures a new Interpreter.
//
// The zero value is isolated, as python -I is: no PYTHON* variables are
// read, the user site directory is disabled, the environment is empty and
// module search paths are exactly Path. Because orochi's start-up imports
// the encodings module, Path or Stdlib must make enough of the standard
// library available for initialization to succeed.
//
// Args becomes sys.argv. As in CPython, an empty Args becomes []string{""}.
// Env becomes the process environment visible to os.environ; pass
// os.Environ() to inherit the Go process's environment. Stdin, Stdout and
// Stderr replace the corresponding streams; nil keeps CPython's embedding
// default, the process's stream.
type Options struct {
	// Stdin is Python's standard input. Nil uses the Go process's stdin.
	Stdin io.Reader
	// Stdout is Python's standard output. Nil uses the Go process's stdout.
	Stdout io.Writer
	// Stderr is Python's standard error. Nil uses the Go process's stderr.
	Stderr io.Writer
	// Args becomes sys.argv. It is copied before initialization.
	Args []string
	// Env becomes os.environ, in KEY=value form. It is copied before
	// initialization. The zero value is an empty environment, not the Go
	// process's environment.
	Env []string
	// Path is the complete module search path, copied to sys.path. It is
	// not augmented from PYTHONPATH or the executable's location.
	Path []string
	// Stdlib is an fs.FS standard library rooted as CPython's Lib is, such
	// as stdlib.FS. Its importer is appended to sys.path after the entries
	// of Path, at the virtual standard-library directory of the calculated
	// installation prefix. An interpreter needs some of the library's modules
	// to start, such as the encodings package: New returns an error when
	// neither Stdlib nor Path has them.
	Stdlib fs.FS
	// StdlibCacheDir is the directory in which the embedded standard-library
	// importer caches compiled code as checked-hash .pyc files (PEP 552).
	// The zero value disables the cache.
	StdlibCacheDir string
	// Modules are host modules imported as built-in modules.
	Modules []*Module
	// Site imports the site module during initialization, as python without
	// -S does. The zero value does not.
	Site bool
	// CancelGrace is how long the clean-up of a Run whose context is done,
	// or whose step budget ran out, may run: its finally blocks, except
	// clauses and __exit__ methods, with the calls, loops and waits they
	// make. When it has passed, the clean-up is interrupted too. The zero
	// value is DefaultCancelGrace; a negative value gives no grace.
	CancelGrace time.Duration
	// MaxSteps is the step budget of each Run: the steps that its Python
	// code may take. A step is a check that the interpreter makes as the
	// code runs: a loop's backward jump, the entry of a Python function or
	// the resumption of a generator or coroutine, an item of the iterators
	// of builtins that can run without end, such as itertools.count, and
	// the periodic check of Go code that runs long, such as a regular
	// expression's match. The count depends only on the code, its input and
	// the state of the interpreter, not on the machine or its load. When
	// the code takes more steps, the Run is cancelled as when its ctx is
	// done, at the check that goes past the budget, and Run returns an
	// error that wraps ErrMaxSteps. The zero value is no budget;
	// Thread.SetMaxSteps changes it during a Run. It must not be negative.
	// See docs/go-api.md, "Cancellation and budgets".
	MaxSteps int64
	// Audit, when it is not nil, is called for every audit event (PEP 578)
	// that the interpreter raises once New has returned: open, import,
	// exec, socket.connect, subprocess.Popen and the other events of
	// CPython's table, and those of sys.audit. It runs on the thread that
	// raises the event, holding its GIL, before the hooks that Python code
	// adds with sys.addaudithook, which cannot remove it. args are the
	// event's arguments. An error aborts the operation that raised the
	// event, which raises it as a host function's error is raised: an
	// *Exception (see Thread.Raise) as its Python exception, another error
	// as RuntimeError. See docs/go-api.md, "Audit events".
	Audit func(t *Thread, event string, args []Object) error
	// Sandbox, when it is not nil, is the allow-list of the files, hosts
	// and subprocesses that the interpreter's Python code may reach, from
	// its first line (encodings, site) on. See Sandbox and docs/go-api.md,
	// "Sandbox".
	Sandbox *Sandbox
}

// DefaultCancelGrace is the CancelGrace of an Options that sets none.
// It is long enough for the clean-up of the standard library: subprocess,
// for one, waits a quarter of a second for a child after KeyboardInterrupt
// before it kills it.
const DefaultCancelGrace = time.Second

// The allowance of the end of a Run (vm.PyThreadState_StartEpilogue): how
// long, and for how many steps, the Python code that formats the tracebacks
// of the Run's error may go on after the Run's ctx is done or its step
// budget has run out. The first formatting of an interpreter imports the
// traceback module, in about 17,000 steps.
const (
	epilogueTime  = time.Second
	epilogueSteps = 1_000_000
)

// ErrMaxSteps is the error of a Run whose Python code took more steps than
// its budget (Options.MaxSteps, Thread.SetMaxSteps). The error that Run
// returns then wraps it and the Python exception, KeyboardInterrupt, as it
// wraps ctx.Err() for a Run whose ctx is done.
var ErrMaxSteps = errors.New("orochi: step budget exhausted")

// Interpreter is a Python interpreter: its modules, sys, builtins and
// import state. Interpreters may be open at once; each has its own GIL,
// so their code runs in parallel. Some state is the process's (see
// docs/go-api.md, "Process-wide state").
type Interpreter struct {
	vmInterp *vm.Interpreter
	mainTS   *vm.ThreadState

	stateMu      sync.Mutex
	closing      *finalization // the one that is under way, or nil
	closed       bool
	closedAtomic atomic.Bool
	// told says that an error of the fault that ended the interpreter was
	// returned: Close tells of it otherwise.
	told   atomic.Bool
	runs   int
	active map[uint64]*Thread // innermost Run's Thread per goroutine

	modules []*Module

	cancelGrace time.Duration
	// epilogueTime is the constant of that name, but for the tests.
	epilogueTime time.Duration
	maxSteps     int64
	audit        func(*Thread, string, []Object) error
	sandbox      *vm.Sandbox

	runtimeError  vm.Value
	typeError     vm.Value
	valueError    vm.Value
	overflowError vm.Value
	systemExit    vm.Value
}

// New opens an interpreter configured by opts. Interpreters may be open at
// once, each with its own GIL, and run on goroutines in parallel. A New that
// fails leaves nothing of the interpreter behind. New is NewWithContext
// without an end: it waits for the Python code of the start, whatever it does.
func New(opts Options) (*Interpreter, error) {
	return NewWithContext(context.Background(), opts)
}

// NewWithContext is New with a time limit. When ctx is done before the
// interpreter is ready, the Python code of the start (importlib, the encodings
// module and, with Options.Site, the site module, sitecustomize and the .pth
// files) is interrupted as the code of a Run is, with Options.CancelGrace for
// its handlers, and NewWithContext returns an error that wraps ctx.Err(). The
// end of ctx after NewWithContext has returned means nothing to the
// interpreter. Go code of the host that the start calls (Options.Stdlib, the
// standard streams, the functions of Modules) is not interrupted; a host
// function can watch Thread.Context.
//
// When NewWithContext fails, for whatever reason, it ends what the code of the
// start began without running any more Python code: its threads, daemons or
// not, stop, its files are closed without a flush, and its atexit functions do
// not run. A thread that is in Go code or a system call that nothing
// interrupts ends when that returns.
func NewWithContext(ctx context.Context, opts Options) (*Interpreter, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	return start(func() (*Interpreter, error) { return open(ctx, opts) })
}

// start returns what open, which opens an interpreter, returns, or the error of the
// mistake in orochi's own code that ended open.
func start(open func() (*Interpreter, error)) (interp *Interpreter, err error) {
	if f := vm.PyRuntime_Guard(nil, func() { interp, err = open() }); f != nil {
		return nil, internalError(f)
	}
	return interp, err
}

func open(ctx context.Context, opts Options) (*Interpreter, error) {
	if err := validateModules(opts.Modules); err != nil {
		return nil, err
	}
	if opts.MaxSteps < 0 {
		return nil, fmt.Errorf("orochi: negative MaxSteps %d", opts.MaxSteps)
	}

	if err := ctx.Err(); err != nil {
		return nil, startInterrupted(err, nil)
	}

	sandbox, err := newSandbox(opts.Sandbox)
	if err != nil {
		return nil, err
	}

	interp := &Interpreter{
		active:  make(map[uint64]*Thread),
		modules: append([]*Module(nil), opts.Modules...),

		cancelGrace:  cancelGrace(opts.CancelGrace),
		epilogueTime: epilogueTime,
		maxSteps:     opts.MaxSteps,
		audit:        opts.Audit,
		sandbox:      sandbox,
	}

	started := false
	defer func() {
		if !started && sandbox != nil {
			sandbox.Release()
		}
	}()
	var config vm.PyConfig
	vm.PyConfig_InitIsolatedConfig(&config)
	vm.PyConfig_SetProcessHashSeed(&config)
	// The host modules are built-in modules of this interpreter only.
	for _, mod := range interp.modules {
		m := mod
		config.BuiltinModules = append(config.BuiltinModules, vm.BuiltinModule{
			Name:     m.name,
			Init:     func(ts *vm.ThreadState) vm.Value { return interp.initHostModule(ts, m) },
			Packages: m.files,
		})
	}
	if opts.Stdin != nil {
		config.Stdin = opts.Stdin
	}
	if opts.Stdout != nil {
		config.Stdout = opts.Stdout
	}
	if opts.Stderr != nil {
		config.Stderr = opts.Stderr
	}
	config.Environ = append([]string{}, opts.Env...)
	if len(opts.Args) != 0 {
		config.Argv = append([]string(nil), opts.Args...)
		config.OrigArgv = append([]string(nil), opts.Args...)
	}
	config.ModuleSearchPaths = append([]string(nil), opts.Path...)
	config.ModuleSearchPathsSet = 1
	config.NoPathFiles = true
	config.EmbeddedStdlib = opts.Stdlib
	config.EmbeddedStdlibTrusted = ownlib.Is(opts.Stdlib)
	config.EmbeddedStdlibCacheDir = opts.StdlibCacheDir
	if opts.Site {
		config.SiteImport = 1
	} else {
		config.SiteImport = 0
	}
	config.Sandbox = sandbox
	config.Embedded = 1
	if err := interp.initialize(ctx, &config); err != nil {
		return nil, err
	}
	started = true
	return interp, nil
}

// newFromConfig opens an interpreter with a configuration that is not made
// of Options (vm.PyConfig_Another).
func newFromConfig(config *vm.PyConfig) (*Interpreter, error) {
	return start(func() (*Interpreter, error) {
		interp := &Interpreter{active: make(map[uint64]*Thread), cancelGrace: cancelGrace(0), epilogueTime: epilogueTime}
		if err := interp.initialize(context.Background(), config); err != nil {
			return nil, err
		}
		return interp, nil
	})
}

// initialize starts the interpreter with config, whose Python code the end of
// ctx interrupts. When that fails, it ends the interpreter. The caller releases the
// sandbox.
func (i *Interpreter) initialize(ctx context.Context, config *vm.PyConfig) error {
	ready := false
	defer func() {
		if !ready { // also after a panic
			vm.PyRuntime_GiveUp(config)
		}
	}()
	// The first part makes the interpreter, with code of orochi's own only.
	config.InitMain = 0
	config.EndOnFault = true
	var ts *vm.ThreadState
	var status vm.PyStatus
	if f := vm.PyRuntime_Guard(config, func() { ts, status = vm.Py_InitializeFromConfig(config) }); f != nil {
		return internalError(f)
	}
	if ts == nil {
		if status.Type == 0 {
			return fmt.Errorf("orochi: interpreter initialization returned no thread state")
		}
		return i.statusError(nil, status)
	}
	i.vmInterp = vm.PyThreadState_GetInterpreter(ts)
	i.mainTS = ts
	err := i.guardRun(ts, func() error {
		vm.PyThreadState_WatchContext(ts, ctx, i.cancelGrace)
		vm.PyThreadState_QuietInterrupt(ts)
		var err error
		if status.Type == 0 {
			status = vm.Py_InitializeMain(ts)
		}
		if status.Type != 0 {
			err = i.statusError(ts, status)
		} else if err = i.cacheBuiltinTypes(); err == nil {
			vm.PyInterpreterState_DropStartCaches(ts)
		}
		vm.PyThreadState_HostReturn(ts)
		if cause := ctx.Err(); cause != nil {
			err = startInterrupted(cause, err)
		}
		if err == nil && i.audit != nil {
			vm.PySys_SetInterpreterAuditHook(i.vmInterp, i.callAuditHook)
		}
		return err
	}, func() {
		if cancel := vm.PyThreadState_Cancellation(ts); cancel != nil {
			cancel.Release()
		}
		vm.PyThreadState_UnwatchContext(ts)
		vm.PyEval_SaveThread(ts)
	})
	ready = err == nil
	return err
}

// statusError is the error of a start that failed with status, with the
// exception behind it, which the command prints. ts is nil when the
// interpreter was not made.
func (i *Interpreter) statusError(ts *vm.ThreadState, status vm.PyStatus) error {
	msg := status.ErrMsg
	if msg == "" {
		msg = "interpreter initialization failed"
	}
	if status.Func != "" {
		msg = status.Func + ": " + msg
	}
	if ts != nil {
		if exc := vm.PyErr_GetRaisedException(ts); !exc.IsNULL() {
			msg += ": " + describeException(ts, i, exc).Error()
		}
	}
	return fmt.Errorf("orochi: %s", msg)
}

// startInterrupted is the error of a start whose context ended with the error
// cause. err, which can be nil, is that of the start, which tells where it was.
func startInterrupted(cause, err error) error {
	if err == nil {
		return fmt.Errorf("orochi: interpreter start interrupted: %w", cause)
	}
	return fmt.Errorf("orochi: interpreter start interrupted: %w: %s", cause, strings.TrimPrefix(err.Error(), "orochi: "))
}

// callAuditHook is the audit hook of the embedder of the interpreter: it
// calls Options.Audit with the event's arguments.
func (i *Interpreter) callAuditHook(ts *vm.ThreadState, event string, args vm.Value) int {
	thread := &Thread{interp: i, ts: ts}
	thread.enter()
	i.enterGreenlet(vm.PyThreadState_GreenletHost(ts), thread)
	defer thread.leave()
	n := vm.PyTuple_Size(ts, args)
	if n < 0 {
		return -1
	}
	objs := make([]Object, n)
	for k := range objs {
		objs[k] = thread.wrap(vm.PyTuple_GetItem(ts, args, k))
	}
	err := i.audit(thread, event, objs)
	vm.PyThreadState_HostReturn(ts)
	if err != nil {
		thread.raiseHostError(err, "audit hook")
		return -1
	}
	return 0
}

func (i *Interpreter) cacheBuiltinTypes() error {
	ts := i.mainTS
	builtins := vm.PyImport_ImportModule(ts, "builtins")
	if builtins.IsNULL() {
		return makeException(ts, i)
	}
	cache := []struct {
		name string
		dst  *vm.Value
	}{
		{"RuntimeError", &i.runtimeError},
		{"TypeError", &i.typeError},
		{"ValueError", &i.valueError},
		{"OverflowError", &i.overflowError},
		{"SystemExit", &i.systemExit},
	}
	for _, c := range cache {
		v := vm.PyObject_GetAttrString(ts, builtins, c.name)
		if v.IsNULL() {
			return makeException(ts, i)
		}
		*c.dst = v
	}
	return nil
}

// closeRounds is how often Close repeats the wait for the threads and the
// atexit handlers when these start or register new ones.
const closeRounds = 100

// Close finalizes the interpreter. It runs atexit handlers and waits for
// non-daemon Python threads, as Py_FinalizeEx does, and again for the ones
// that these start or register, up to 100 times: handlers and threads that
// start one another without an end do not keep Close from returning. Nothing
// else bounds them: Close does not return while a handler, a finalizer or such
// a thread runs on; CloseContext has a time limit. The daemon threads end
// without running any more code, also those that wait. Close is idempotent,
// and waits for a Close that is under way in another goroutine. It returns an
// error if a Run is still active in another goroutine. When a fault ended the
// interpreter, in Close or in a thread after the last Run, and no Run has returned
// its error (ErrInterpreterEnded), Close returns it.
func (i *Interpreter) Close() error {
	return i.CloseContext(context.Background())
}

// CloseContext is Close with a time limit. When ctx is done, the Python code
// of the end (the wait for the threads that are not daemons, the atexit
// functions, the finalizers, the flush of sys.stdout and sys.stderr) is
// interrupted as the code of a Run is, with Options.CancelGrace for its
// handlers, and what is left of it does not run. The threads that still run
// then end as daemon threads do, without running any more code. So whatever
// the Python code does, CloseContext returns within CancelGrace and a small
// rest after the end of ctx. A ctx that is done already closes the interpreter
// as fast as possible.
//
// The interpreter is closed in any case. When the end of ctx interrupted code
// or left some out, the error wraps ctx.Err(), and that of a fault that ended the
// interpreter too; otherwise it is that of Close.
// Only a Run that is active, for which CloseContext returns an error at once
// as Close does, leaves the interpreter open. While another goroutine closes
// the interpreter, CloseContext waits for that, and the end of ctx interrupts
// the code of that Close, which then returns an error too.
//
// Go code of the host is not interrupted, as in Run: CloseContext waits for a
// host function that holds the GIL, for a Reader or Writer that is a standard
// stream, and for the fs.FS of Options.Stdlib. A thread in a host function
// that has released the GIL (Thread.Detach), or in a system call that nothing
// interrupts, is not waited for: it ends when that returns.
func (i *Interpreter) CloseContext(ctx context.Context) error {
	if i == nil {
		return fmt.Errorf("orochi: nil Interpreter")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	interrupted, failed, err := i.finalize(ctx, i.cancelGrace, true)
	switch {
	case err != nil:
		return err
	case interrupted != nil && failed != nil && failed != errFlush:
		return fmt.Errorf("orochi: interpreter close interrupted: %w; %w", interrupted, failed)
	case interrupted != nil:
		return fmt.Errorf("orochi: interpreter close interrupted: %w", interrupted)
	}
	return failed
}

// closeContext is CloseContext with grace for the handlers, for a host that
// ends its interpreters so by design (the Executor): that ctx interrupted the
// code is no error. A nil ctx is none.
func (i *Interpreter) closeContext(ctx context.Context, grace time.Duration) error {
	if ctx == nil {
		ctx = context.Background()
	}
	_, failed, err := i.finalize(ctx, grace, false)
	// The end of ctx can have interrupted a flush, which is no failure.
	if err == nil && (failed != errFlush || ctx.Err() == nil) {
		return failed
	}
	return err
}

// errFlush is the error of a finalization that did not flush sys.stdout or
// sys.stderr.
var errFlush = errors.New("orochi: interpreter finalization failed")

// A finalization is the end of an interpreter that is under way.
type finalization struct {
	gid  uint64        // the goroutine that runs it
	done chan struct{} // closed at its end
	// interrupt ends the context of its Python code, with a closeCause.
	interrupt context.CancelCauseFunc
	// interrupted is, once done is closed, why its code was interrupted, or
	// nil.
	interrupted error
}

// closeCause is the end of the context of a CloseContext that waits for the
// finalization of another goroutine.
type closeCause struct{ err error }

func (c *closeCause) Error() string { return c.err.Error() }
func (c *closeCause) Unwrap() error { return c.err }

// finalize ends the interpreter. interrupted is the error of the context that
// interrupted the Python code of that, ctx or that of another CloseContext;
// failed is errFlush, or the error of the fault that ended the interpreter
// meanwhile. With an err the interpreter is as it was. With quiet nothing is
// written of the interrupt.
func (i *Interpreter) finalize(ctx context.Context, grace time.Duration, quiet bool) (interrupted, failed, err error) {
	if i == nil {
		return nil, nil, fmt.Errorf("orochi: nil Interpreter")
	}
	closeCtx, interrupt := context.WithCancelCause(ctx) // without the mutex: it calls ctx, which can panic
	defer interrupt(nil)
	f := &finalization{gid: goroutineID(), done: make(chan struct{}), interrupt: interrupt}
	i.stateMu.Lock()
	if i.closed {
		i.stateMu.Unlock()
		return nil, nil, nil
	}
	if other := i.closing; other != nil {
		i.stateMu.Unlock()
		return i.awaitFinalization(ctx, other)
	}
	if i.runs != 0 {
		i.stateMu.Unlock()
		return nil, nil, fmt.Errorf("orochi: cannot close interpreter while a Run is active")
	}
	i.closing = f
	i.stateMu.Unlock()

	// What is done in every case, each also after a panic in what comes before it:
	// one of the host's, or a mistake, which ends the interpreter.
	defer close(f.done)
	defer func() {
		i.stateMu.Lock()
		defer i.stateMu.Unlock()
		i.closing = nil
		i.closed = true
		i.closedAtomic.Store(true)
	}()
	told := i.told.Load()
	defer func() {
		if fault := vm.PyRuntime_Over(i.vmInterp); fault != nil && !told {
			failed = i.endedError()
		}
	}()
	if i.sandbox != nil {
		// The finalization runs Python code in the sandbox; its
		// directories close once nothing uses them.
		defer vm.PyInterpreterState_Guard(i.vmInterp, i.sandbox.Release)
	}
	ended := false
	defer func() {
		if !ended { // the Go code of the host panicked
			vm.PyInterpreterState_Guard(i.vmInterp, func() { vm.PyRuntime_Abandon(i.mainTS) })
		}
	}()

	var cancel *vm.ThreadCancel
	runErr := i.guardRun(i.mainTS, func() error {
		vm.PyThreadState_WatchContext(i.mainTS, closeCtx, grace)
		if quiet {
			vm.PyThreadState_QuietInterrupt(i.mainTS)
		}
		cancel = vm.PyThreadState_Cancellation(i.mainTS)
		vm.PyThreadState_InsistOnGIL(i.mainTS)
		vm.PyEval_RestoreThread(i.mainTS)
		vm.PyThreadState_LimitFinalization(i.mainTS, closeRounds)
		if vm.Py_FinalizeEx(i.mainTS) != 0 {
			failed = errFlush
		}
		cancel.Release()
		return nil
	}, nil)
	ended = true
	vm.PyInterpreterState_Guard(i.vmInterp, func() {
		if cancel != nil && cancel.CutShort() != nil {
			if f.interrupted = ctx.Err(); f.interrupted == nil {
				f.interrupted = context.Cause(closeCtx)
			}
		}
	})
	if runErr != nil {
		// The interpreter has ended, before the finalization or in it, as
		// the end of ctx can end it: no Python code runs any more.
		vm.PyInterpreterState_Guard(i.vmInterp, func() { vm.PyRuntime_CloseEnded(i.mainTS) })
	}
	return f.interrupted, failed, nil
}

// awaitFinalization waits for the finalization f of another goroutine, whose
// Python code the end of ctx interrupts. interrupted is ctx.Err() when it did.
func (i *Interpreter) awaitFinalization(ctx context.Context, f *finalization) (interrupted, failed, err error) {
	if f.gid == goroutineID() {
		return nil, nil, fmt.Errorf("orochi: the interpreter is being closed by this goroutine")
	}
	cause := new(closeCause)
	stop := context.AfterFunc(ctx, func() {
		cause.err = ctx.Err()
		f.interrupt(cause)
	})
	<-f.done
	stop()
	if f.interrupted == error(cause) {
		return cause.err, nil, nil
	}
	return nil, nil, nil
}

// cancelGrace is the grace of the clean-up of a cancelled Run that
// Options.CancelGrace gives.
func cancelGrace(d time.Duration) time.Duration {
	switch {
	case d == 0:
		return DefaultCancelGrace
	case d < 0:
		return 0
	}
	return d
}

// Run gives the calling goroutine a new Python thread state, takes the
// interpreter's GIL and calls fn. Concurrent Runs take turns on the GIL,
// as Python threads do. The Thread is valid only during fn. Using it after
// fn has returned, after Close, or while it does not hold the GIL panics;
// using it from another goroutine while fn runs is a data race that is not
// detected, as with a CPython PyThreadState used from another C thread.
// A Run on a goroutine that already is in a Run fails, because that
// goroutine holds the GIL, unless the enclosing Run's thread is detached:
// inside the function of Thread.Detach the nested Run takes the GIL itself.
//
// When ctx is done while fn runs, the Python code that fn runs is
// interrupted: it raises KeyboardInterrupt at its next check (a loop, a
// call, a blocking wait, or the periodic check of a long computation such
// as a regular expression), and cannot go on. Its finally blocks, except
// clauses and __exit__ methods run, for Options.CancelGrace at most. Run
// then returns an error that wraps ctx.Err() and the Python exception
// (errors.Is(err, context.DeadlineExceeded), errors.As(err, &exc)), even
// when fn returned nil. Go code that fn or a host function runs is not
// interrupted. A host function can watch Thread.Context and return its error:
// the Python code is interrupted at the call. Threads that the Python code
// started keep running. See docs/go-api.md, "Cancellation and budgets".
//
// Run formats the tracebacks of the Python exceptions in the error that it
// returns (Exception.Traceback), which runs Python code: it is part of the
// Run, under the same bounds. When ctx is done, before or during it, the
// formatting has one second more, and then the traceback is a plainer one,
// made without running Python code. So whatever the Python code does, Run
// returns within Options.CancelGrace and one second of the end of ctx, and
// the Go code that runs then. The end of ctx during the formatting does not
// change the error.
//
// With a step budget (Options.MaxSteps, Thread.SetMaxSteps), the Python
// code is interrupted in the same way when it takes more steps than the
// budget, at the check that goes past it, and Run returns an error that
// wraps ErrMaxSteps and the Python exception. The formatting of the
// tracebacks takes steps of the budget too, and 1,000,000 more when it runs
// out.
//
// Run returns an error that wraps ErrInterpreterEnded when the interpreter
// ended in the middle of the code, or of that of another of its threads: an
// *InternalError for a mistake in orochi's own code, or the error for memory of
// a mapped file (mmap) that is no longer there. See ErrInterpreterEnded.
func (i *Interpreter) Run(ctx context.Context, fn func(*Thread) error) error {
	if i == nil {
		return fmt.Errorf("orochi: nil Interpreter")
	}
	if fn == nil {
		return fmt.Errorf("orochi: nil Run function")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	gid := goroutineID()
	thread := &Thread{interp: i}
	if err := i.enterRun(gid, thread); err != nil {
		return err
	}
	defer i.leaveRun(gid, thread)

	var ts *vm.ThreadState // made behind a boundary, as guardRun needs it
	vm.PyInterpreterState_Guard(i.vmInterp, func() { ts = vm.PyThreadState_New(i.vmInterp) })
	if ts == nil {
		if vm.PyInterpreterState_HasEnded(i.vmInterp) {
			return i.endedError()
		}
		return fmt.Errorf("orochi: cannot create Python thread state")
	}
	thread.ts = ts
	defer thread.active.Store(false)
	return i.guardRun(ts, func() error {
		// The Run watches ctx before it takes the GIL, for which the
		// program's threads can make it wait as long as
		// sys.setswitchinterval says.
		vm.PyThreadState_WatchContext(ts, ctx, i.cancelGrace)
		vm.PyEval_AcquireThread(ts)
		if i.maxSteps > 0 {
			vm.PyThreadState_SetMaxSteps(ts, i.maxSteps, ErrMaxSteps)
		}
		thread.active.Store(true)
		err := fn(thread)
		vm.PyThreadState_HostReturn(ts)
		vm.PyThreadState_FinishGreenlets(ts)
		if cancel := vm.PyThreadState_Cancellation(ts); cancel != nil {
			if cause := cancel.Interrupted(); cause != nil {
				err = &interruptedError{cause: cause, err: err}
			}
		}
		if err != nil {
			formatExceptionTracebacks(thread, err)
		}
		return err
	}, func() {
		thread.endBuffers()
		thread.active.Store(false)
		// The bindings of the Run's classes end with it, while the GIL is
		// held (PyThreadState_Clear would end them too).
		vm.PyThreadState_EndHostScope(ts)
		// The Run's bounds hold until its thread state is cleared, which
		// can call callbacks of weak references.
		vm.PyThreadState_Clear(ts)
		if cancel := vm.PyThreadState_Cancellation(ts); cancel != nil {
			cancel.Release()
		}
		vm.PyEval_ReleaseThread(ts)
		vm.PyThreadState_Delete(ts)
	})
}

// ErrInterpreterEnded is wrapped (errors.Is) by the error of a Run whose
// interpreter has ended by a fault, one of two kinds:
//
//   - A mistake in orochi's own code, a panic of Go: the error is an
//     *InternalError.
//   - The Python code, or that of another of its threads, read or wrote memory
//     of a mapped file (mmap) that is no longer there, because this program or
//     another one cut the file short, or its disk is full or failed.
//
// The code in which it happened stopped in the middle, so nothing of the
// interpreter can run any more, and its other Runs and threads stop too, each
// as soon as it would run Python code again; a Run whose code waits for a
// socket or a pipe stops at once when its ctx can be done, and otherwise when
// the wait ends. Every later Run returns the error too. Close then closes what
// the interpreter has open, without running atexit functions or finalizers or
// flushing files. The other interpreters and the rest of the program are
// unaffected. When the host's Go code panics by itself, in a Run or in a
// function, a Reader or a Writer that the Python code uses, its panic goes on,
// also while the interpreter ends. The deferred functions of the host functions
// in several threads can run at the same time then. The orochi command ends
// instead, with Go's report of the fault and the status 2.
var ErrInterpreterEnded = errors.New("orochi: the interpreter has ended")

// errMappedFileGone is the error of a Run whose interpreter ended by the memory of
// a mapped file.
var errMappedFileGone = fmt.Errorf("%w: its code read or wrote memory of a mapped file that is no longer there", ErrInterpreterEnded)

// InternalError is the error of a Run whose interpreter ended by a mistake in
// orochi's own code, such as an index out of range: a panic that comes neither
// from the Python code nor from the host's Go code. It wraps ErrInterpreterEnded.
// The program goes on, and so do its other interpreters. Please report it with
// Value and Stack, which names functions of orochi and of the program.
//
// Some mistakes still end the program, as Go does not let a program go on after
// them or the memory of the whole process is in doubt: a stack overflow of Go,
// two goroutines that write to one map, no memory left, a fault at a wild
// address, and a panic inside the code of SQLite.
type InternalError struct {
	// Value is what the code panicked with, mostly a runtime.Error.
	Value any
	// Stack is the stack of the goroutine that panicked, as debug.Stack formats
	// it.
	Stack []byte

	where string
}

func (e *InternalError) Error() string {
	return fmt.Sprintf("%v: an internal error in %s: %v", ErrInterpreterEnded, e.where, e.Value)
}

// Is reports whether target is ErrInterpreterEnded.
func (e *InternalError) Is(target error) bool { return target == ErrInterpreterEnded }

// Unwrap returns Value if it is an error.
func (e *InternalError) Unwrap() error {
	err, _ := e.Value.(error)
	return err
}

// endedError returns the error of a Run of the interpreter, which has ended.
func (i *Interpreter) endedError() error {
	f := vm.PyInterpreterState_Fault(i.vmInterp)
	if f == nil {
		return ErrInterpreterEnded
	}
	i.told.Store(true)
	return internalError(f)
}

func internalError(f *vm.RunFault) error {
	if f.Mapped {
		return errMappedFileGone
	}
	return &InternalError{Value: f.Value, Stack: f.Stack, where: f.Where}
}

// guardRun calls fn, and then done, if it is not nil, to end the use of ts:
// also when fn panics, but not when the interpreter has ended, by a fault
// of fn or of another thread: guardRun then returns endedError. A panic of the
// host's own Go code goes on in both cases.
func (i *Interpreter) guardRun(ts *vm.ThreadState, fn func() error, done func()) (err error) {
	goesOn := false // the panic of the host's
	defer func() {
		if goesOn {
			return
		}
		// A mistake in what follows, outside of fn.
		if r := recover(); r != nil {
			if !vm.PyThreadState_RunFailed(ts, r) {
				panic(r)
			}
			err = i.endedError()
		}
	}()
	old := vm.PyThreadState_EnterRun(ts)
	defer vm.PyThreadState_LeaveRun(ts, old)
	defer func() {
		ended, r := vm.PyThreadState_RunEnded(ts, recover())
		if !ended && done != nil {
			// The interpreter can end in done too: another thread's fault.
			func() {
				defer func() {
					var other any
					if ended, other = vm.PyThreadState_RunEnded(ts, recover()); other != nil {
						goesOn = true
						panic(other)
					}
				}()
				if r == nil || vm.PyThreadState_HostPanicked(ts, old) {
					done()
				}
			}()
		}
		if r != nil {
			goesOn = true
			panic(r)
		}
		if ended {
			err = i.endedError()
		}
	}()
	return fn()
}

// runMain is Run on the interpreter's main thread state, for the Executes
// of an Executor: the code runs as a program's does, in the main thread
// (threading.main_thread(), whose threads are not daemons by default), and
// the state of that thread stays from one call to the next. grace is the
// grace of the handlers once ctx is done, maxSteps the step budget of the
// call (0 for none), and steps the steps that it took.
// Unlike Run, it leaves the tracebacks of the error unformatted. The
// bindings of the main thread state (Class.Bind) end at the end of the
// call, as a Run's do, unless keep is set: then they stay until the end of
// a later runMain without keep. A panic of fn ends them either way. The
// caller makes sure that no two runMains run at once.
func (i *Interpreter) runMain(ctx context.Context, grace time.Duration, maxSteps int64, keep bool, fn func(*Thread) error) (err error, steps int64) {
	if err := ctx.Err(); err != nil {
		return err, 0
	}
	gid := goroutineID()
	thread := &Thread{interp: i}
	if err := i.enterRun(gid, thread); err != nil {
		return err, 0
	}
	defer i.leaveRun(gid, thread)

	ts := i.mainTS
	thread.ts = ts
	defer thread.active.Store(false)
	returned := false
	err = i.guardRun(ts, func() error {
		vm.PyThreadState_WatchContext(ts, ctx, grace)
		vm.PyEval_RestoreThread(ts)
		start := vm.PyThreadState_Steps(ts)
		if maxSteps > 0 {
			vm.PyThreadState_SetMaxSteps(ts, maxSteps, ErrMaxSteps)
		}
		thread.active.Store(true)
		err := fn(thread)
		vm.PyThreadState_HostReturn(ts)
		steps = vm.PyThreadState_Steps(ts) - start
		if cancel := vm.PyThreadState_Cancellation(ts); cancel != nil {
			if cause := cancel.Interrupted(); cause != nil {
				err = &interruptedError{cause: cause, err: err}
				if thread.rest == nil || !thread.rest.keepGreenlets {
					vm.PyThreadState_FinishGreenlets(ts)
					vm.PyThreadState_EndGreenlets(ts)
				}
			}
		}
		returned = true
		return err
	}, func() {
		thread.endBuffers()
		thread.active.Store(false)
		vm.PyThreadState_SetMaxSteps(ts, 0, nil)
		if cancel := vm.PyThreadState_Cancellation(ts); cancel != nil {
			cancel.Release()
		}
		vm.PyThreadState_UnwatchContext(ts)
		// The main thread state stays, but the bindings that the call made
		// end with it, as a Run's do, unless the caller keeps them for
		// its next call.
		if !keep || !returned {
			vm.PyThreadState_EndHostScope(ts)
			vm.PyThreadState_EndEventLoop(ts)
		}
		if !returned {
			vm.PyThreadState_EndGreenlets(ts)
		}
		vm.PyEval_SaveThread(ts)
	})
	return err, steps
}

// interruptedError is the error of a Run whose context or step budget
// interrupted its Python code: the context's error or ErrMaxSteps, and
// what the Run's function returned (usually the *Exception of the
// KeyboardInterrupt), or nil.
type interruptedError struct {
	cause error
	err   error
}

func (e *interruptedError) Error() string {
	cause := strings.TrimPrefix(e.cause.Error(), "orochi: ")
	if e.err == nil {
		return "orochi: Python code interrupted: " + cause
	}
	return "orochi: Python code interrupted: " + cause + ": " + e.err.Error()
}

func (e *interruptedError) Unwrap() []error {
	if e.err == nil {
		return []error{e.cause}
	}
	return []error{e.cause, e.err}
}

// enterRun registers thread as the innermost Run of goroutine gid. A Run may
// begin on a goroutine that already has one only while that Run's thread
// state is detached, inside Thread.Detach: the goroutine holds no GIL then,
// and the new Run takes it. Otherwise the goroutine holds the GIL, which the
// new Run would wait for forever, and enterRun refuses.
func (i *Interpreter) enterRun(gid uint64, thread *Thread) error {
	i.stateMu.Lock()
	defer i.stateMu.Unlock()
	if i.closing != nil || i.closed {
		return fmt.Errorf("orochi: interpreter is closed")
	}
	if vm.PyInterpreterState_HasEnded(i.vmInterp) {
		return i.endedError()
	}
	if outer := i.active[gid]; outer != nil {
		if outer.ts == nil || vm.PyThreadState_IsAttached(outer.ts) {
			return fmt.Errorf("orochi: nested Run on the same goroutine; use the *Thread passed to the host function or Run callback")
		}
		thread.more().parent = outer
	}
	i.active[gid] = thread
	i.runs++
	return nil
}

// enterGreenlet registers the goroutine of the greenlet that calls a function of
// the host with thread, unless it is the goroutine of the Run: a Run that the
// function begins must find that the goroutine has one (enterRun).
func (i *Interpreter) enterGreenlet(host *vm.GreenletHost, thread *Thread) {
	if host == nil || host.Ended != nil {
		return
	}
	gid := goroutineID()
	i.stateMu.Lock()
	i.active[gid] = &Thread{interp: i, ts: thread.ts}
	i.stateMu.Unlock()
	host.Ended = func() {
		i.stateMu.Lock()
		delete(i.active, gid)
		i.stateMu.Unlock()
	}
}

func (i *Interpreter) leaveRun(gid uint64, thread *Thread) {
	i.stateMu.Lock()
	if thread.rest != nil && thread.rest.parent != nil {
		i.active[gid] = thread.rest.parent
	} else {
		delete(i.active, gid)
	}
	if i.runs > 0 {
		i.runs--
	}
	i.stateMu.Unlock()
}

// goroutineID returns the numeric identifier of the current goroutine. Go
// does not expose it as an API; parsing runtime.Stack is the portable way
// available outside the runtime. Failure returns zero, which is not a valid
// goroutine number.
func goroutineID() uint64 {
	var buf [64]byte
	n := runtime.Stack(buf[:], false)
	line := string(buf[:n])
	if !strings.HasPrefix(line, "goroutine ") {
		return 0
	}
	line = line[len("goroutine "):]
	end := strings.IndexByte(line, ' ')
	if end <= 0 {
		return 0
	}
	id, err := strconv.ParseUint(line[:end], 10, 64)
	if err != nil {
		return 0
	}
	return id
}

// Exec runs src in __main__ in one Run.
func (i *Interpreter) Exec(ctx context.Context, src string) error {
	return i.Run(ctx, func(t *Thread) error { return t.Exec(src) })
}

// Eval evaluates expr in __main__ in one Run.
func (i *Interpreter) Eval(ctx context.Context, expr string) (Object, error) {
	var result Object
	err := i.Run(ctx, func(t *Thread) error {
		var err error
		result, err = t.Eval(expr)
		return err
	})
	return result, err
}

// Import imports name in one Run.
func (i *Interpreter) Import(ctx context.Context, name string) (Object, error) {
	var result Object
	err := i.Run(ctx, func(t *Thread) error {
		var err error
		result, err = t.Import(name)
		return err
	})
	return result, err
}

// RunFile runs path as python path does, in one Run.
func (i *Interpreter) RunFile(ctx context.Context, path string) error {
	return i.Run(ctx, func(t *Thread) error { return t.runFile(path) })
}

// RunModule runs name as python -m name does, with args as the arguments
// after the module name, in one Run.
func (i *Interpreter) RunModule(ctx context.Context, name string, args ...string) error {
	return i.Run(ctx, func(t *Thread) error { return t.runModule(name, args) })
}
