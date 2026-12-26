package orochi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/i2y/orochi/internal/vm"
)

// Backend selects where an Executor runs its code (ExecOptions.Backend).
type Backend int

const (
	// InProcess runs the code in an interpreter of the calling process,
	// under the sandbox and the budgets of the options. It is the zero
	// value.
	InProcess Backend = iota
	// ChildProcess runs the code in a child process: the orochi command, or
	// the program of ExecOptions.Command. The session has the same API and
	// the same Result as in process, and the process gives it what the
	// calling process cannot: a memory limit of its own
	// (ExecOptions.MemoryLimit), a hard kill of code that does not stop
	// within the grace of its limits, and containment of a crash: a fatal
	// error of Go, or a signal, ends the child and not the host (the Result
	// has SessionLost, and the next Execute starts a new session). The code
	// runs under the sandbox and the limits that the options give, in the
	// child. The tools run in the host: the child calls them over its
	// protocol. See ExecOptions.Command, ChildMain and Result.SessionLost.
	ChildProcess
)

// The defaults of the zero values of Limits.
const (
	DefaultTimeout       = 30 * time.Second
	DefaultMaxOutput     = 1 << 20
	DefaultMaxToolCalls  = 1000
	DefaultMaxResultSize = 64 << 20
	// DefaultMaxConcurrentToolCalls is the zero value of
	// Limits.MaxConcurrentToolCalls.
	DefaultMaxConcurrentToolCalls = 16
)

// Limits are the budgets of each Execute of an Executor. The zero value of
// a field is its default.
type Limits struct {
	// Timeout is the time that an Execute may take, from its start: its
	// code is then interrupted as when the ctx of a Run is done, its
	// handlers have the grace of ExecOptions.CancelGrace, and the Result
	// says StopTime. Zero is DefaultTimeout; a negative Timeout is none,
	// which leaves only the deadline of the ctx given to Execute.
	Timeout time.Duration
	// MaxSteps is the step budget of each Execute (see Options.MaxSteps):
	// past it, the code is interrupted and the Result says StopSteps. Zero
	// is no budget. The steps are counted only under a budget, so
	// Result.Steps is 0 without one.
	MaxSteps int64
	// MaxOutput is the bytes of output, stdout and stderr together, that
	// the Result keeps. The output past it is dropped and counted in
	// Result.OutputDropped; the code goes on. Zero is DefaultMaxOutput. It
	// bounds Result.Value too, on its own.
	MaxOutput int
	// MaxToolCalls is the number of tool calls that an Execute may make:
	// the call past it is refused with ToolError, the code is interrupted
	// and the Result says StopToolCalls. Zero is DefaultMaxToolCalls; a
	// negative value is no limit.
	MaxToolCalls int
	// MaxConcurrentToolCalls is the number of tool calls that may run at
	// once, from the threads of the code: a call past it waits, without
	// the GIL, until another ends. Calls that outlive their Execute count
	// until they return. Zero is DefaultMaxConcurrentToolCalls; a negative
	// value is no limit.
	MaxConcurrentToolCalls int
	// MaxResultSize is the size in bytes of what an Execute may produce:
	// what its code writes to stdout and stderr, kept or dropped, and the
	// results of its tool calls. Past it, the code is interrupted and the
	// Result says StopResultSize. Zero is DefaultMaxResultSize; a negative
	// value is no limit.
	MaxResultSize int64
}

// A Tool is a Go function that the code calls as a function of the module
// of the tools (ExecOptions.ToolModule), as code mode and CodeAct give an
// agent's tools to the code that the model writes. The arguments and the
// result pass as JSON, so that a tool works the same in every backend.
type Tool struct {
	// Name is the name of the function in the module: a Python identifier.
	Name string
	// Description is the function's docstring.
	Description string
	// Params names the positional parameters, in order: the code may pass
	// the first len(Params) arguments by position, and any by keyword.
	// Without Params, the code passes keyword arguments, or one dict of
	// them.
	Params []string
	// Call runs the tool. args is a JSON object of the arguments, made by
	// Python's json.dumps. The result is JSON text, which the code gets as
	// json.loads makes it, or text that is not JSON, which it gets as a
	// str. An error is raised in the code as the module's ToolError, with
	// the error's text. ctx is the context of the Execute: Call should
	// return when it is done, as the interpreter cannot interrupt Go code.
	// The code is then interrupted at the call, also when Call returns an error.
	// Call runs without the GIL, so the code's other threads run meanwhile,
	// and calls from several of the code's threads may run at once. A panic of
	// Call goes on out of Execute, with the ChildProcess backend after the code has
	// been ended as by a cancellation. When the program recovers it, the session
	// goes on, without the code that called the tool. Call must not call Close,
	// Execute or Modules of its own Executor, nor wait for a goroutine that does:
	// they wait for the Execute that runs, which waits for the tool.
	Call func(ctx context.Context, args string) (string, error)
	// Async makes the function a coroutine function, which the code awaits:
	//
	//	a, b = await asyncio.gather(tools.search(q="a"), tools.search(q="b"))
	//
	// runs the two calls at once, up to the limits and the keys that hold for
	// every tool. The calls wait for them, and run, on goroutines, while the
	// other tasks of the code go on. ctx is done earlier when the code cancels
	// the await, with asyncio.timeout for example: a call that waits is then not
	// run, and the result of one that runs is dropped, but it counts for the
	// limits until it returns. A panic of Call goes on out of Execute as that of
	// another tool does, in a value that wraps the one of Call (the first one,
	// when several calls panic), and in a goroutine of its own, which ends the
	// process, when the code does not wait for the call.
	Async bool
	// begin is set, beside Call, for an asynchronous tool of the child process,
	// whose calls have no gate there: it is Executor.beginCall, and returns the
	// wait for the result.
	begin func(execute, ctx context.Context, loop int64, args string) (wait func() (string, error), cancel func() (passed func()), err error)
	// MaxConcurrent is the number of calls of the tool that may run at
	// once; zero is no limit of the tool's own, under
	// Limits.MaxConcurrentToolCalls.
	MaxConcurrent int
	// Mutating says that the tool changes the state that its calls touch
	// (see Keys), as a write does. A call of a mutating tool runs alone
	// among the calls that touch any of its keys; calls of tools that are
	// not mutating touch them together, as reads do.
	Mutating bool
	// Keys names the state that a call touches, from its arguments (the
	// JSON object that Call gets): for example "file:" and a path. Two
	// calls conflict when one of them is of a mutating tool and they share
	// a key. A nil Keys is every key: its calls conflict with every call of
	// a mutating tool that touches a key, and, when the tool is mutating,
	// with every call that touches a key. An empty result is no key. An
	// error of Keys is raised in the code as ToolError, and the tool is not
	// called. Keys should return at once, without I/O: with ChildProcess the
	// host calls it in the loop that reads the child's messages, so that the
	// calls keep their order.
	Keys func(args string) ([]string, error)
}

// ExecOptions configures an Executor or RunCode.
type ExecOptions struct {
	// Backend selects where the code runs. The zero value is InProcess.
	Backend Backend
	// Command is the program and the arguments of the child process of
	// ChildProcess. When it is nil, the program is the orochi command, which
	// NewExecutor looks for in PATH; the error names it when it is missing.
	// The program must be the orochi command, or a program whose main calls
	// ChildMain first. The child has a minimal environment (OROCHI_EXECUTOR_CHILD
	// and the variables GOGC, GOMAXPROCS, GODEBUG and GOTRACEBACK of the
	// calling process, and SYSTEMROOT on Windows), so that the secrets of
	// the host's environment do not reach it; the code's os.environ is Env.
	// It is an error with InProcess.
	Command []string
	// Confine is how the operating system confines the child process of
	// ChildProcess, under the Sandbox, besides orochi's own checks. With
	// ConfineSandbox, the zero value, the child is confined to what the
	// Sandbox allows before it runs any code, and so are the processes it
	// starts: on Linux by Landlock and a seccomp filter that the child
	// applies to itself, on macOS by a Seatbelt profile under
	// /usr/bin/sandbox-exec. Where the system cannot confine it (a Linux
	// kernel without Landlock, a macOS without sandbox-exec), NewExecutor
	// fails rather than run without. ConfineNone leaves only orochi's own
	// checks. With NoSandbox, Confine has no effect. It is an error with
	// InProcess.
	Confine Confinement
	// MemoryLimit is, with ChildProcess, the memory limit of the child, in
	// bytes: the child calls SetMemoryLimit with it, so that the code that
	// passes it gets MemoryError (StopMemory) and the session goes on. Zero
	// is no limit. With InProcess a non-zero MemoryLimit is an error: set the
	// limit of the whole process with SetMemoryLimit.
	MemoryLimit int64
	// Stdlib is the standard library, such as stdlib.FS (see
	// Options.Stdlib). ChildProcess ignores it: the child has the standard
	// library of its own program (the argument of ChildMain).
	Stdlib fs.FS
	// Path is the module search path before the standard library. Under
	// a sandbox, the code can import from an entry of Path only when a
	// Read entry of the sandbox covers it.
	Path []string
	// Env is os.environ, in KEY=value form; empty when nil.
	Env []string
	// Args is sys.argv; [""] when nil.
	Args []string
	// Stdin is what the code reads from its standard input over the
	// session; it reads end of file after it, and at once when Stdin is
	// nil.
	Stdin []byte
	// Sandbox is the allow-list of the files, hosts and subprocesses that
	// the code may reach. When it is nil, the code may reach none of them
	// (an empty Sandbox), unless NoSandbox is set. With ChildProcess the
	// sandbox is the child's, resolved in the child, and Sandbox.FDs must be
	// empty: they are descriptors of the host, not of the child.
	Sandbox *Sandbox
	// NoSandbox runs the code without a sandbox, with all the rights of
	// the process: to read and write its files, to reach the network, to
	// start processes, and to end the process (os._exit). It must be set
	// explicitly, with Sandbox nil. On Windows, where the sandbox is not
	// implemented, an Executor needs it.
	NoSandbox bool
	// Tools are the Go functions that the code may call, as functions of
	// the module ToolModule.
	Tools []Tool
	// ToolModule is the name of the module of the tools; "tools" when it
	// is empty.
	ToolModule string
	// Modules are modules written in Go that the code can import, as those
	// of Options.Modules. They are for functions that compute: what reaches
	// outside of the interpreter belongs in Tools. The Sandbox does not hold
	// the Go code of a module, the budgets of Limits for tools do not count its
	// calls, and an Execute whose time is over waits for a function that is in
	// Go code, unless it looks at Thread.Context. No module may have the name
	// of another one, of ToolModule or of a built-in module.
	//
	// With ChildProcess the functions run in the child, which the operating
	// system confines (Confine), and only the names of Modules go there: the
	// child's program must have modules of these names, which its main gives to
	// ChildMain, as a program of command.Main does. NewExecutor fails when one
	// is missing.
	Modules []*Module
	// Limits are the budgets of each Execute.
	Limits Limits
	// CancelGrace is the grace of the handlers of interrupted code (see
	// Options.CancelGrace): of an Execute's code when a limit stops it, and
	// of the threads that Close and the end of RunCode interrupt. With
	// ChildProcess it also sets how long the host waits for the child before
	// it kills it, after the time limit or after the cancellation of the
	// ctx: CancelGrace for the handlers of the code, CancelGrace again, and
	// at least a second, for the description of the exception, and one
	// second more.
	CancelGrace time.Duration
}

// StopReason says why the code of an Execute stopped.
type StopReason string

const (
	// StopFinished: the code ran to its end.
	StopFinished StopReason = "finished"
	// StopException: an exception that the code did not catch ended it
	// (Result.Exception).
	StopException StopReason = "exception"
	// StopExit: SystemExit ended the code (sys.exit, exit, raise
	// SystemExit); Result.ExitCode is its code.
	StopExit StopReason = "exit"
	// StopMemory: MemoryError ended the code: the memory limit of the
	// process (SetMemoryLimit), or an allocation that cannot be made.
	StopMemory StopReason = "memory"
	// StopTime: the time limit (Limits.Timeout, or the deadline of the ctx
	// given to Execute) interrupted the code.
	StopTime StopReason = "time"
	// StopCancelled: the ctx given to Execute was cancelled.
	StopCancelled StopReason = "cancelled"
	// StopSteps: the step budget (Limits.MaxSteps) interrupted the code.
	StopSteps StopReason = "steps"
	// StopToolCalls: the code made more tool calls than
	// Limits.MaxToolCalls.
	StopToolCalls StopReason = "tool_calls"
	// StopResultSize: the code's output and the results of its tool calls
	// passed Limits.MaxResultSize.
	StopResultSize StopReason = "result_size"
	// StopCrash: the child process of the ChildProcess backend ended during
	// the Execute, by a fatal error of Go, by a signal, by the code ending
	// the process, or by a violation of the protocol. The Result has
	// SessionLost, and Stderr has the end of what the child wrote to its
	// standard error and how it ended. In process, the interpreter of the
	// session ended (ErrInterpreterEnded), by a mistake in orochi's own code
	// or as the code used memory of a mapped file that is no longer there:
	// Result.Crash tells which.
	StopCrash StopReason = "crash"
)

// ExceptionInfo describes the exception that ended the code of an Execute.
type ExceptionInfo struct {
	// Type is the exception's type as the last line of its traceback
	// names it: its module and qualified name, as
	// json.decoder.JSONDecodeError, or the qualified name alone for the
	// types of builtins and __main__, as ValueError. (Exception.Type, by
	// contrast, has no module.)
	Type string `json:"type"`
	// Message is str() of the exception.
	Message string `json:"message"`
	// Traceback is the exception as the traceback module formats it
	// (format_exception), from the frames of the code on.
	Traceback string `json:"traceback"`
	// MissingModule is the name of the module that a ModuleNotFoundError
	// did not find, as "numpy": the code imports a module that the
	// interpreter does not have, such as a package of C extensions.
	MissingModule string `json:"missing_module,omitempty"`
}

// Result is what an Execute did. Its fields have JSON names, for hosts
// that pass it on.
type Result struct {
	// Stop is why the code stopped.
	Stop StopReason `json:"stop"`
	// SessionLost says that the child process of the session ended during
	// the Execute (ChildProcess), and with it the names that the earlier
	// code defined, and the output that this Execute's code had written.
	// Stop says why: StopTime or StopCancelled when the host killed a child
	// that did not stop within the grace of the limit or of the
	// cancellation, and StopCrash otherwise. In process it says that the
	// interpreter of the session ended (ErrInterpreterEnded), with
	// StopCrash; the output that the code had flushed is kept. The next
	// Execute or Modules starts a new child or interpreter, a new session
	// with the same options. When the child or interpreter had already
	// ended between two Executes, the Execute does not run its code and
	// returns StopCrash with SessionLost. Hint explains it.
	SessionLost bool `json:"session_lost,omitempty"`
	// Crash is the error with which the interpreter of the session ended in
	// process (ErrInterpreterEnded): an *InternalError, whose Value and Stack
	// tell what is wrong in orochi, or the error for a mapped file that is no
	// longer there. It is for the host's log, not for the author of the code. With
	// ChildProcess it is nil when the child ended by itself, as Stderr has the
	// report then, and an *InternalError when the mistake was in the program that
	// started the child.
	Crash error `json:"-"`
	// Stdout and Stderr are what the code wrote, up to Limits.MaxOutput
	// together. They begin with what the session's threads wrote since
	// the last Execute.
	Stdout string `json:"stdout"`
	Stderr string `json:"stderr"`
	// OutputDropped is the bytes of output past Limits.MaxOutput, which
	// were dropped.
	OutputDropped int64 `json:"output_dropped,omitempty"`
	// Value is repr() of the value of the last statement of the code when
	// it is an expression, as the REPL shows it, and empty when it is not
	// or the value is None. It is cut at Limits.MaxOutput bytes.
	Value string `json:"value,omitempty"`
	// ValueTruncated says that Value was cut.
	ValueTruncated bool `json:"value_truncated,omitempty"`
	// Exception is the exception that ended the code, or nil: one that the
	// code raised, or the KeyboardInterrupt with which a limit interrupted
	// it, whose traceback shows where it was.
	Exception *ExceptionInfo `json:"exception,omitempty"`
	// Hint is advice for the author of the code, as a model that wrote
	// it, or empty: for a ModuleNotFoundError of a package of C extensions
	// that the interpreter cannot have, such as numpy or pandas, it says
	// to write the code with the standard library, and for a coroutine that
	// the code did not await, or an event loop that it used in a wrong
	// place, where to write await.
	Hint string `json:"hint,omitempty"`
	// ExitCode is the code of the SystemExit of StopExit, as the python
	// command makes its exit status of it: 0 for None, the int, or 1 for
	// another value, whose str() is then written to Stderr.
	ExitCode int `json:"exit_code,omitempty"`
	// Duration is the wall time of the Execute.
	Duration time.Duration `json:"duration_ns"`
	// Steps is the steps that the code took, under Limits.MaxSteps (0
	// without a budget).
	Steps int64 `json:"steps"`
	// ToolCalls is the number of tool calls that the code made.
	ToolCalls int `json:"tool_calls"`
	// ResultSize is the bytes of output that the code wrote and of the
	// results of its tool calls (see Limits.MaxResultSize).
	ResultSize int64 `json:"result_size"`
	// ProcessMemory is the memory in use when the Execute ended, as
	// SetMemoryLimit counts it: the live objects of Go's heap at its last
	// collection and the runtime's memory beside them. It is the whole
	// process's, the host's and every interpreter's: Go has no accounting
	// of the memory of one interpreter. With ChildProcess it is the child's,
	// and 0 when the child was lost.
	ProcessMemory int64 `json:"process_memory"`
}

// Executor runs code, as an AI agent writes it, in a session: an
// interpreter that keeps the names that one Execute defines for the next,
// as a notebook's kernel does, under a sandbox and the budgets of each
// Execute. Execute may be called from any goroutine; the calls run one at a
// time. See docs/go-api.md, "Running code from AI agents".
type Executor struct {
	mu sync.Mutex
	// interp is nil after a fault that ended the session's interpreter
	// (ErrInterpreterEnded), until the next Execute or Modules.
	interp *Interpreter
	closed bool
	cells  int

	limits Limits
	grace  time.Duration
	// opts are the options of the sessions of InProcess, with the Sandbox
	// that they use.
	opts ExecOptions

	// session is the context of the threads that the code starts, which
	// Close cancels.
	session       context.Context
	cancelSession context.CancelFunc

	sink *outputSink
	// gate limits the tool calls that run at once and keeps the conflicting
	// ones apart, for both backends.
	gate *toolGate
	// cur is the Execute that runs, or nil.
	cur atomic.Pointer[execution]

	// futureFlags are the __future__ features of the session's code so
	// far, which the next Executes compile with, as the REPL's.
	futureFlags int

	// child is the session of the ChildProcess backend, which makes
	// interp and the fields that follow it unused; it is nil in process, and
	// between the loss of a child and the next Execute.
	child *childSession
	cfg   *childConfig

	// path, toolModule and modules are ExecOptions.Path, the module of the
	// tools and ExecOptions.Modules, for Modules.
	path       []string
	toolModule string
	modules    []*Module

	// The objects of the interpreter that each Execute uses, taken before
	// the code can change their modules.
	compileFn, execFn, evalFn, registerCode Object
	exprType, expressionType                Object
	moduleNotFound, memoryError, valueError Object
	stdout, stderr                          Object
	jsonDumps, jsonLoads, toolError         Object

	// awaitLoop is the class of the event loops for code with a top-level await,
	// once there was some, and loop that of the last Execute when it has not
	// ended (executor_await.go).
	awaitLoop, loop Object
	// endWaits, in the child process, asks the host for toolGate.endAsyncWaits.
	endWaits func()
}

// execution is the state of a running Execute that its tools and its
// output reach from the code's threads.
type execution struct {
	ctx           context.Context
	stop          context.CancelCauseFunc
	toolCalls     atomic.Int64 // calls asked for
	toolCallsMade atomic.Int64 // calls that ran
	resultSize    atomic.Int64
	maxToolCalls  int64
	maxResultSize int64
	// panicked says that a call of an asynchronous tool has panicked.
	panicked atomic.Bool
}

// The causes of the stops of an Execute that the executor makes.
var (
	errToolCalls  = errors.New("orochi: tool call limit")
	errResultSize = errors.New("orochi: result size limit")
)

// addResult counts n bytes of output or tool results, and stops the
// Execute when they pass its limit.
func (x *execution) addResult(n int) {
	if total := x.resultSize.Add(int64(n)); x.maxResultSize > 0 && total > x.maxResultSize {
		x.stop(errResultSize)
	}
}

// executorTestSetup, which only the tests set, runs at the end of the
// set-up of each session of the InProcess backend, which the child process
// of the ChildProcess backend makes too: it gives the code of the sessions
// of a test what ExecOptions cannot, such as host functions.
var executorTestSetup func(t *Thread, opts *ExecOptions) error

// NewExecutor opens a session. Close ends it. With ChildProcess it starts
// the child process and waits for it to be ready, for a minute at most: its
// error is the child's own when the child cannot make the session, as for a
// Sandbox entry that does not exist.
func NewExecutor(opts ExecOptions) (*Executor, error) {
	return newExecutor(context.Background(), opts)
}

// newExecutor is NewExecutor with a context whose end ends the start of the
// session: the error then wraps ctx.Err().
func newExecutor(ctx context.Context, opts ExecOptions) (*Executor, error) {
	if err := checkConfine(opts); err != nil {
		return nil, err
	}
	switch opts.Backend {
	case InProcess:
		if opts.Command != nil {
			return nil, fmt.Errorf("orochi: ExecOptions.Command is for the ChildProcess backend")
		}
		if opts.MemoryLimit != 0 {
			return nil, fmt.Errorf("orochi: ExecOptions.MemoryLimit is for the ChildProcess backend; with InProcess, set the limit of the whole process with SetMemoryLimit")
		}
	case ChildProcess:
		if opts.MemoryLimit < 0 {
			return nil, fmt.Errorf("orochi: negative MemoryLimit %d", opts.MemoryLimit)
		}
		if opts.Sandbox != nil && len(opts.Sandbox.FDs) != 0 {
			return nil, fmt.Errorf("orochi: Sandbox.FDs are descriptors of the host and cannot be used by the code of a child process")
		}
	default:
		return nil, fmt.Errorf("orochi: unknown backend %d", opts.Backend)
	}
	limits, err := normalizeLimits(opts.Limits)
	if err != nil {
		return nil, err
	}
	sandbox := opts.Sandbox
	switch {
	case opts.NoSandbox && sandbox != nil:
		return nil, fmt.Errorf("orochi: ExecOptions has both Sandbox and NoSandbox")
	case !opts.NoSandbox && sandbox == nil:
		sandbox = &Sandbox{}
	}
	moduleName := opts.ToolModule
	if moduleName == "" {
		moduleName = "tools"
	}
	if err := checkTools(opts.Tools); err != nil {
		return nil, err
	}
	opts.Modules = slices.Clone(opts.Modules)
	taken := opts.Modules
	if len(opts.Tools) != 0 {
		taken = append([]*Module{NewModule(moduleName, nil)}, taken...)
	}
	if err := validateModules(taken); err != nil {
		return nil, err
	}
	e := &Executor{
		limits:     limits,
		grace:      cancelGrace(opts.CancelGrace),
		path:       append([]string{}, opts.Path...),
		toolModule: moduleName,
		modules:    opts.Modules,
		gate:       newToolGate(limits.MaxConcurrentToolCalls),
	}
	if opts.Backend == ChildProcess {
		if e.cfg, err = newChildConfig(opts, limits, sandbox, moduleName); err != nil {
			return nil, err
		}
		e.cfg.gate = e.gate
		if e.child, err = e.cfg.start(ctx); err != nil {
			return nil, err
		}
		return e, nil
	}
	e.opts = opts
	e.opts.Sandbox = sandbox
	e.opts.Stdin = append([]byte(nil), opts.Stdin...)
	if err := e.open(ctx); err != nil {
		return nil, err
	}
	return e, nil
}

// open starts a session of InProcess: a new interpreter. The end of ctx ends
// the start.
func (e *Executor) open(ctx context.Context) error {
	opts := &e.opts
	e.cells, e.futureFlags = 0, 0
	e.awaitLoop, e.loop = Object{}, Object{}
	e.sink = &outputSink{limit: e.limits.MaxOutput, cur: &e.cur}
	members := Members{}
	for k := range opts.Tools {
		tool := &opts.Tools[k]
		fn := e.toolFunction(tool)
		fn.doc = tool.Description
		members[tool.Name] = fn
	}
	modules := slices.Clone(opts.Modules)
	if len(opts.Tools) != 0 {
		modules = append(modules, NewModule(e.toolModule, members))
	}
	interp, err := NewWithContext(ctx, Options{
		Stdin:       bytes.NewReader(opts.Stdin),
		Stdout:      sinkWriter{e.sink, false},
		Stderr:      sinkWriter{e.sink, true},
		Args:        opts.Args,
		Env:         opts.Env,
		Path:        opts.Path,
		Stdlib:      opts.Stdlib,
		Modules:     modules,
		CancelGrace: opts.CancelGrace,
		Sandbox:     opts.Sandbox,
	})
	if err != nil {
		return err
	}
	e.interp = interp
	e.session, e.cancelSession = context.WithCancel(context.Background())
	err, _ = interp.runMain(ctx, e.grace, 0, false, func(t *Thread) error {
		if err := e.setup(t, e.toolModule, len(opts.Tools) != 0); err != nil {
			return err
		}
		if executorTestSetup != nil {
			return executorTestSetup(t, opts)
		}
		return nil
	})
	if err != nil {
		e.cancelSession()
		interp.closeContext(e.session, 0) // which is done
		e.interp = nil
		return fmt.Errorf("orochi: executor set-up: %w", err)
	}
	return nil
}

// ended reports whether the session of InProcess is over, as its interpreter
// has ended (ErrInterpreterEnded).
func (e *Executor) ended() bool {
	return e.interp != nil && vm.PyInterpreterState_HasEnded(e.interp.vmInterp)
}

// loseInterp closes the ended interpreter and says so in res, the Result of
// the Execute that found it: before its code ran, or while it did.
func (e *Executor) loseInterp(res *Result, before bool) {
	res.Crash = e.interp.endedError()
	e.cancelSession()
	e.interp.closeContext(nil, 0)
	e.interp = nil
	res.Stop, res.SessionLost = StopCrash, true
	res.Value, res.ValueTruncated, res.Exception, res.ExitCode = "", false, nil, 0
	res.Hint = "The interpreter ended during this run"
	if before {
		res.Hint = "The interpreter had ended before this code was run, and the code was not run"
	}
	if _, internal := res.Crash.(*InternalError); internal {
		res.Hint += ": an internal error of the interpreter, which the same code can cause again."
	} else if res.Crash == errMappedFileGone {
		who := "the code"
		if before {
			who = "a thread of earlier code"
		}
		res.Hint += ": " + who + " used the memory of a mapped file (mmap) that is no longer there, as the file was cut short or its disk is full."
	} else {
		res.Hint += "." // by a panic of the host's code, which the host has seen
	}
	res.Hint += " The names that earlier code defined are gone; the next run is in a new session."
}

// checkTools checks the names, the parameters and the calls of tools.
func checkTools(tools []Tool) error {
	taken := map[string]bool{}
	for k := range tools {
		tool := &tools[k]
		if !isIdentifier(tool.Name) {
			return fmt.Errorf("orochi: tool name %q is not a Python identifier", tool.Name)
		}
		if tool.Call == nil {
			return fmt.Errorf("orochi: tool %q has no Call", tool.Name)
		}
		if taken[tool.Name] || tool.Name == "ToolError" {
			return fmt.Errorf("orochi: tool name %q is taken", tool.Name)
		}
		taken[tool.Name] = true
		if tool.MaxConcurrent < 0 {
			return fmt.Errorf("orochi: negative MaxConcurrent %d of tool %q", tool.MaxConcurrent, tool.Name)
		}
		for _, p := range tool.Params {
			if !isIdentifier(p) {
				return fmt.Errorf("orochi: parameter %q of tool %q is not a Python identifier", p, tool.Name)
			}
		}
	}
	return nil
}

// setup takes the objects that Execute uses, gives the threads of the code
// the session's context, and adds exit, quit and help to the builtins, as
// the site module does (the interpreter runs without site).
func (e *Executor) setup(t *Thread, toolModule string, tools bool) error {
	vm.PyInterpreterState_WatchThreads(e.interp.vmInterp, e.session, e.grace)
	attrs := func(module string, names map[string]*Object) error {
		m, err := t.Import(module)
		if err != nil {
			return err
		}
		for name, dst := range names {
			if *dst, err = t.Attr(m, name); err != nil {
				return err
			}
		}
		return nil
	}
	var quitter, helper Object
	for _, a := range []struct {
		module string
		names  map[string]*Object
	}{
		{"builtins", map[string]*Object{"compile": &e.compileFn, "exec": &e.execFn, "eval": &e.evalFn,
			"ModuleNotFoundError": &e.moduleNotFound, "MemoryError": &e.memoryError, "ValueError": &e.valueError}},
		{"_ast", map[string]*Object{"Expr": &e.exprType, "Expression": &e.expressionType}},
		{"linecache", map[string]*Object{"_register_code": &e.registerCode}},
		{"sys", map[string]*Object{"stdout": &e.stdout, "stderr": &e.stderr}},
		{"_sitebuiltins", map[string]*Object{"Quitter": &quitter, "_Helper": &helper}},
	} {
		if err := attrs(a.module, a.names); err != nil {
			return err
		}
	}
	// describe prints the traceback of an exception with the traceback
	// module, as PyErr_Display does, within a grace of its own. The module
	// is imported now, so that the time of its import does not count
	// against the grace of the first exception of the session, which a
	// slow or loaded machine can make it exceed.
	if _, err := t.Import("traceback"); err != nil {
		return err
	}
	// site.setquit, with the end-of-file key of the platform's terminal.
	eof := "Ctrl-D (i.e. EOF)"
	if runtime.GOOS == "windows" {
		eof = "Ctrl-Z plus Return"
	}
	builtins, err := t.Import("builtins")
	if err != nil {
		return err
	}
	for _, name := range []string{"quit", "exit"} {
		q, err := t.Call(quitter, t.NewStr(name), t.NewStr(eof))
		if err != nil {
			return err
		}
		if err := t.SetAttr(builtins, name, q); err != nil {
			return err
		}
	}
	// site.sethelper
	h, err := t.Call(helper)
	if err != nil {
		return err
	}
	if err := t.SetAttr(builtins, "help", h); err != nil {
		return err
	}
	if !tools {
		return nil
	}
	if err := attrs("json", map[string]*Object{"dumps": &e.jsonDumps, "loads": &e.jsonLoads}); err != nil {
		return err
	}
	module, err := t.Import(toolModule)
	if err != nil {
		return err
	}
	var typeFn, exception Object
	if err := attrs("builtins", map[string]*Object{"type": &typeFn, "Exception": &exception}); err != nil {
		return err
	}
	bases, err := t.NewTuple(exception)
	if err != nil {
		return err
	}
	ns := t.NewDict()
	if err := t.SetItem(ns, t.NewStr("__module__"), t.NewStr(toolModule)); err != nil {
		return err
	}
	if err := t.SetItem(ns, t.NewStr("__doc__"), t.NewStr("The error of a tool: the text of the Go error that its call returned.")); err != nil {
		return err
	}
	if e.toolError, err = t.Call(typeFn, t.NewStr("ToolError"), bases, ns); err != nil {
		return err
	}
	return t.SetAttr(module, "ToolError", e.toolError)
}

// RunCode runs code in a fresh session, which it closes before it returns:
// NewExecutor, Execute and Close. Unlike a session's Close, it then waits
// for the threads that are not daemons, as the python command does at its
// end, until the time limit, which interrupts them; what they and the
// atexit functions write is in the Result. With ChildProcess it starts a
// child, runs the code once in it, with the same wait, and ends it; the host
// kills the child as it does for an Execute, with one more grace for the end.
// When ctx is done before the session is ready, RunCode ends the start, and the
// code does not run (see Execute); the time limit counts from the start of the
// code.
func RunCode(ctx context.Context, code string, opts ExecOptions) (*Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	e, err := newExecutor(ctx, opts)
	if err != nil {
		return notStarted(ctx, err)
	}
	return e.runOnce(ctx, code)
}

// notStarted returns what an Execute returns whose session did not start, with
// the error err: a Result when the end of ctx, the caller's, is the reason.
func notStarted(ctx context.Context, err error) (*Result, error) {
	cause := ctx.Err()
	if cause == nil || !errors.Is(err, cause) {
		return nil, err
	}
	return &Result{
		Stop: stopCause(cause, ctx),
		Hint: "The code did not run: its context was done before the interpreter was ready.",
	}, nil
}

// Execute runs code in the session's __main__ and returns what it did. The
// code is compiled as a module named "<cell-N>" (N counts the Executes of
// the session); when its last statement is an expression, its value is
// Result.Value. The code may use await, async for and async with outside a
// function: it then runs on an event loop of asyncio that ends with the
// Execute, as asyncio.run ends one: the tasks that still run are cancelled.
// The exceptions of the code, its refusals by the sandbox
// and the stops of the limits are in the Result; the error is for an
// Executor that cannot run code, such as a closed one. After a lost session
// (Result.SessionLost), Execute starts a new one first; when ctx is done before
// that is ready, the code does not run, and the Result has the StopReason of the
// ctx and a Hint that says so.
func (e *Executor) Execute(ctx context.Context, code string) (*Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil, fmt.Errorf("orochi: Executor is closed")
	}
	if e.cfg != nil {
		return e.executeChild(ctx, code, false)
	}
	if e.interp == nil {
		if err := e.open(ctx); err != nil {
			return notStarted(ctx, err)
		}
	}
	start := time.Now()
	res := &Result{}
	if e.ended() {
		e.loseInterp(res, true)
	} else {
		execCtx, cancel := e.limitContext(ctx, start)
		defer cancel()
		if res = e.execute(execCtx, code); e.ended() {
			e.loseInterp(res, false)
		}
	}
	e.takeOutput(res)
	res.Duration = time.Since(start)
	return res, nil
}

// limitContext returns the context of an Execute that starts at start: ctx
// with the time limit.
func (e *Executor) limitContext(ctx context.Context, start time.Time) (context.Context, context.CancelFunc) {
	if e.limits.Timeout > 0 {
		return context.WithDeadline(ctx, start.Add(e.limits.Timeout))
	}
	return context.WithCancel(ctx)
}

// execute runs the next cell under execCtx, the context of the Execute with
// its time limit, and returns its Result without the output.
func (e *Executor) execute(execCtx context.Context, code string) *Result {
	e.cells++
	filename := fmt.Sprintf("<cell-%d>", e.cells)
	runCtx, stop := context.WithCancelCause(execCtx)
	defer e.gate.release() // after stop: no call of this Execute that waits starts
	defer stop(nil)
	x := &execution{
		ctx:           runCtx,
		stop:          stop,
		maxToolCalls:  int64(e.limits.MaxToolCalls),
		maxResultSize: e.limits.MaxResultSize,
	}
	e.cur.Store(x)
	defer e.cur.Store(nil)

	res := &Result{}
	// The bindings of the cell stay for the description of its exception,
	// whose str() may use them, and end after it.
	err, steps := e.interp.runMain(runCtx, e.grace, e.limits.MaxSteps, true, func(t *Thread) error {
		return e.runCell(t, code, filename, res)
	})
	res.Steps = steps
	// The exception is described, and the output flushed, within a grace
	// of their own, and no more than it: they run Python code (str() and
	// the traceback module), which a limit that has passed would interrupt
	// at once. What the grace cuts short is made without Python code.
	describeCtx, cancel := context.WithTimeout(context.Background(), max(e.grace, time.Second))
	described := false
	e.interp.runMain(describeCtx, 0, 0, false, func(t *Thread) error {
		described = true
		t.more().keepGreenlets = true // those of a session outlive a description that takes too long
		e.describeWait(t, err)
		e.describe(t, err, runCtx, res)
		if e.loop.valid() {
			e.flush(t) // the end of the loop may take the rest of the time
			e.releaseLoop(t)
		}
		if err == nil && res.Hint != "" {
			// The value was a coroutine (coroutineHint): the warning that it was
			// never awaited belongs to this Execute, not to a later one.
			vm.PyGC_Collect(t.ts)
		}
		e.flush(t)
		return nil
	})
	cancel()
	if !described {
		// The bindings of the cell end before the next Execute even so.
		e.interp.runMain(context.Background(), 0, 0, false, func(*Thread) error { return nil })
	}
	res.ToolCalls = int(x.toolCallsMade.Load())
	res.ResultSize = x.resultSize.Load()
	res.ProcessMemory = vm.PyMem_GetMemoryInUse()
	return res
}

// runCell compiles and runs one Execute's code. As IPython does, it parses
// the code to a module's syntax tree and, when the last statement is an
// expression, compiles that expression on its own, to evaluate it after
// the statements before it and keep its repr() in res. When one of the two has a
// top-level await, both run on an event loop (awaitCode), which has ended when
// repr() is called.
func (e *Executor) runCell(t *Thread, code, filename string, res *Result) error {
	e.releaseLoop(t) // that of an Execute that a panic ended
	dict, err := t.mainDict()
	if err != nil {
		return err
	}
	globals := t.wrap(dict)
	source, name := t.NewStr(code), t.NewStr(filename)
	compile := func(src Object, mode string, flags int) (Object, error) {
		return t.CallKw(e.compileFn, []Object{src, name, t.NewStr(mode)}, map[string]Object{
			"flags":        t.NewInt(int64(flags)),
			"dont_inherit": t.wrap(vm.Py_True),
		})
	}
	tree, err := compile(source, "exec", e.futureFlags|vm.PyCF_ONLY_AST|vm.PyCF_ALLOW_TOP_LEVEL_AWAIT)
	if err != nil {
		return err
	}
	body, err := t.Attr(tree, "body")
	if err != nil {
		return err
	}
	n, err := t.Len(body)
	if err != nil {
		return err
	}
	var last Object
	if n > 0 {
		stmt, err := t.Item(body, t.NewInt(int64(n-1)))
		if err != nil {
			return err
		}
		if isExpr, err := t.IsInstance(stmt, e.exprType); err != nil {
			return err
		} else if isExpr {
			if last, err = t.Attr(stmt, "value"); err != nil {
				return err
			}
			if _, err := t.CallMethod(body, "pop"); err != nil {
				return err
			}
		}
	}
	module, err := compile(tree, "exec", e.futureFlags|vm.PyCF_ALLOW_TOP_LEVEL_AWAIT)
	if err != nil {
		return err
	}
	// The __future__ imports of the code hold for the next Executes, as
	// codeop.Compile keeps them for the REPL's next inputs.
	if flags, err := t.Attr(module, "co_flags"); err == nil {
		if v, err := t.Int(flags); err == nil {
			e.futureFlags |= int(v) & vm.PyCF_MASK
		}
	}
	// The source is registered for the tracebacks, as the REPL's is.
	t.Call(e.registerCode, module, source, name)
	var expr Object
	if last.valid() {
		node, err := t.Call(e.expressionType, last)
		if err != nil {
			return err
		}
		if expr, err = compile(node, "eval", e.futureFlags|vm.PyCF_ALLOW_TOP_LEVEL_AWAIT); err != nil {
			return err
		}
		t.Call(e.registerCode, expr, source, name)
	}
	var value Object
	if vm.PyCode_IsCoroutine(module.value) || expr.valid() && vm.PyCode_IsCoroutine(expr.value) {
		if value, err = e.awaitCode(t, module, expr, globals); err != nil {
			return err
		}
	} else {
		if _, err := t.Call(e.execFn, module, globals); err != nil {
			return err
		}
		if !expr.valid() {
			return nil
		}
		if value, err = t.Call(e.evalFn, expr, globals); err != nil {
			return err
		}
	}
	if value.IsNone() {
		return nil
	}
	res.Hint = coroutineHint(value)
	repr, err := t.Repr(value)
	if err != nil {
		return err
	}
	res.Value, res.ValueTruncated = truncateUTF8(repr, e.limits.MaxOutput)
	return nil
}

// missingPackageHint is Result.Hint for the packages of C extensions that
// code written for CPython imports most.
var missingPackageHint = map[string]bool{
	"numpy": true, "pandas": true, "scipy": true, "sklearn": true, "matplotlib": true,
}

// describe fills res.Stop, and res.Exception, res.ExitCode and res.Hint, for
// err, the error of the code of an Execute whose context was runCtx.
func (e *Executor) describe(t *Thread, err error, runCtx context.Context, res *Result) {
	if err == nil {
		res.Stop = StopFinished
		switch context.Cause(runCtx) {
		case errToolCalls:
			res.Stop = StopToolCalls
		case errResultSize:
			res.Stop = StopResultSize
		}
		return
	}
	var exc *Exception
	if !errors.As(err, &exc) || !exc.Object.valid() || exc.Object.owner != e.interp {
		exc = nil
	}
	var interrupted *interruptedError
	switch {
	case context.Cause(runCtx) == errToolCalls:
		// The limits of the executor stop the code, even when it ends
		// before the interrupt, with the exception of the refusal.
		res.Stop = StopToolCalls
	case context.Cause(runCtx) == errResultSize:
		res.Stop = StopResultSize
	case errors.As(err, &interrupted):
		res.Stop = stopCause(interrupted.cause, runCtx)
	case exc == nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)):
		// The context was done before the code began.
		res.Stop = stopCause(err, runCtx)
	case exc != nil && isSystemExitInstance(t.ts, e.interp, exc.Object.value):
		res.Stop = StopExit
	case exc != nil && isInstance(t, exc.Object, e.memoryError):
		res.Stop = StopMemory
	default:
		res.Stop = StopException
	}
	if exc == nil {
		if res.Stop == StopException {
			res.Exception = &ExceptionInfo{Message: err.Error()}
		}
		return
	}
	if res.Stop == StopExit {
		var text string
		res.ExitCode, text = systemExitCode(t.ts, exc.Object.value, exc.Message)
		if text != "" {
			e.sink.write(true, []byte(text))
		}
		return
	}
	info := &ExceptionInfo{Message: exc.Message, Type: exc.Type}
	if cls, err := t.Attr(exc.Object, "__class__"); err == nil {
		if qualname, err := t.Attr(cls, "__qualname__"); err == nil {
			if s, err := t.Str(qualname); err == nil {
				info.Type = s
			}
		}
		// traceback.TracebackException.format_exception_only
		if module, err := t.Attr(cls, "__module__"); err == nil {
			smod := "<unknown>"
			if vm.PyUnicode_Check(module.value) {
				smod, _ = vm.PyUnicode_AsGoString(module.value)
			}
			if smod != "__main__" && smod != "builtins" {
				info.Type = smod + "." + info.Type
			}
		}
	}
	if s, err := t.Str(exc.Object); err == nil {
		info.Message = s
	}
	info.Traceback = captureExceptionTraceback(t.ts, exc.Object.value, info.Message)
	if isInstance(t, exc.Object, e.moduleNotFound) {
		if name, err := t.Attr(exc.Object, "name"); err == nil && vm.PyUnicode_Check(name.value) {
			info.MissingModule, _ = vm.PyUnicode_AsGoString(name.value)
		}
		top, _, _ := strings.Cut(info.MissingModule, ".")
		if missingPackageHint[top] {
			res.Hint = fmt.Sprintf("%s is not available: this interpreter runs Python code and the standard library, without packages of C extensions. Rewrite the code with the standard library, such as csv, statistics, math, datetime, collections, json and sqlite3.", top)
		}
	}
	if res.Hint == "" {
		res.Hint = awaitHint(info)
	}
	res.Exception = info
}

// stopCause is the StopReason of the interrupt of an Execute whose context
// was runCtx, and whose cancellation's error is cause.
func stopCause(cause error, runCtx context.Context) StopReason {
	switch {
	case errors.Is(cause, ErrMaxSteps):
		return StopSteps
	case errors.Is(cause, context.DeadlineExceeded):
		return StopTime
	}
	switch context.Cause(runCtx) {
	case errToolCalls:
		return StopToolCalls
	case errResultSize:
		return StopResultSize
	}
	if errors.Is(context.Cause(runCtx), context.DeadlineExceeded) {
		return StopTime
	}
	return StopCancelled
}

func isInstance(t *Thread, obj, cls Object) bool {
	ok, err := t.IsInstance(obj, cls)
	return err == nil && ok
}

// systemExitCode is the exit status that the python command makes of the
// SystemExit exc (_Py_HandleSystemExitAndKeyboardInterrupt), and the text
// that it writes to stderr then. message is str(exc).
func systemExitCode(ts *vm.ThreadState, exc vm.Value, message string) (int, string) {
	code := vm.PyObject_GetAttrString(ts, exc, "code")
	if code.IsNULL() {
		vm.PyErr_Clear(ts)
		return 1, captureExceptionTraceback(ts, exc, message)
	}
	if vm.Is(code, vm.Py_None) {
		return 0, ""
	}
	if vm.PyLong_Check(code) {
		v := vm.PyLong_AsLongLong(ts, code)
		if v == -1 && vm.PyErr_Occurred(ts) != nil {
			vm.PyErr_Clear(ts)
			return -1, ""
		}
		return int(int32(v)), ""
	}
	return 1, systemExitText(ts, exc, message)
}

// flush flushes the session's sys.stdout and sys.stderr, the objects of the
// start, so that the Result has what the code wrote to them.
func (e *Executor) flush(t *Thread) {
	for _, f := range []Object{e.stdout, e.stderr} {
		t.CallMethod(f, "flush")
	}
}

// takeOutput moves the output kept so far to res.
func (e *Executor) takeOutput(res *Result) {
	stdout, stderr, dropped := e.sink.take()
	res.Stdout += stdout
	res.Stderr += stderr
	res.OutputDropped += dropped
}

// Close ends the session: it interrupts the threads that the code left
// running, as a limit interrupts an Execute's code (KeyboardInterrupt, with
// the grace of ExecOptions.CancelGrace for their handlers), then closes the
// interpreter, whose finalization waits for those threads and runs the
// atexit functions within one more grace. A thread that still runs then,
// or that waits, ends when it next wants the interpreter, as a daemon
// thread does at the end of CPython. The output of this is dropped. Close
// waits for an Execute that runs, so a tool must not call it (see Tool.Call),
// and is idempotent. With ChildProcess it
// asks the child to close its Executor in the same way, waits for it to exit
// for as long as the kill of an Execute does (see ExecOptions.CancelGrace),
// kills it after that, and returns when the goroutines that served it have
// ended.
func (e *Executor) Close() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil
	}
	e.closed = true
	if e.cfg != nil {
		return e.closeChild()
	}
	if e.interp == nil {
		return nil
	}
	e.cancelSession()
	ctx, cancel := context.WithTimeout(context.Background(), e.grace)
	defer cancel()
	return e.interp.closeContext(ctx, e.grace)
}

// unavailableModules are the modules of the standard library that the
// import system finds but that fail when imported, as their C part is not
// in orochi (TestExecutorModules checks the list).
var unavailableModules = map[string]bool{
	"ctypes": true, "curses": true, "turtle": true,
}

// modulesSource is the function of Executor.Modules.
const modulesSource = `
def modules(path, extra, unavailable):
    import sys, importlib.util, pkgutil
    names = set(sys.builtin_module_names)
    for name in sys.stdlib_module_names:
        if name.startswith('_') or name in unavailable:
            continue
        try:
            if importlib.util.find_spec(name) is not None:
                names.add(name)
        except Exception:
            pass
    for m in pkgutil.iter_modules(path):
        names.add(m.name)
    names.update(extra)
    return '\n'.join(sorted(n for n in names if not n.startswith('_')))
`

// Modules returns the names of the modules, without the private ones, that
// the session's code can import, to describe them to the model that writes
// it: those of the standard library that the import system finds and whose
// C part orochi has, the built-in ones, the top-level ones of
// ExecOptions.Path that the sandbox lets the code list, ExecOptions.Modules
// (the package of one with a dotted name, and those of its files) and the module of
// the tools. It imports none of them. The import system is the session's, which the
// code can change, so Limits.Timeout bounds it as it bounds an Execute, with the
// start of the new session that it makes after a lost one.
func (e *Executor) Modules(ctx context.Context) ([]string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil, fmt.Errorf("orochi: Executor is closed")
	}
	ctx, cancel := e.limitContext(ctx, time.Now())
	defer cancel()
	if e.cfg != nil {
		return e.modulesChild(ctx)
	}
	if e.interp == nil {
		if err := e.open(ctx); err != nil {
			return nil, err
		}
	}
	defer func() {
		if e.ended() {
			e.loseInterp(&Result{}, true)
		}
	}()
	var names []string
	err, _ := e.interp.runMain(ctx, e.grace, 0, false, func(t *Thread) error {
		code, err := t.Compile(modulesSource, "<modules>", "exec")
		if err != nil {
			return err
		}
		ns := t.NewDict()
		if _, err := t.Call(e.execFn, code, ns); err != nil {
			return err
		}
		fn, err := t.Item(ns, t.NewStr("modules"))
		if err != nil {
			return err
		}
		path, err := t.FromGo(e.path)
		if err != nil {
			return err
		}
		extra := []string{} // FromGo makes None of a nil slice
		if e.toolError.valid() {
			extra = append(extra, e.toolModule)
		}
		for _, m := range e.modules {
			top, _, _ := strings.Cut(m.name, ".")
			extra = append(append(extra, top), m.Packages()...)
		}
		added, err := t.FromGo(extra)
		if err != nil {
			return err
		}
		var unavailable []string
		for name := range unavailableModules {
			unavailable = append(unavailable, name)
		}
		skip, err := t.FromGo(unavailable)
		if err != nil {
			return err
		}
		list, err := t.Call(fn, path, added, skip)
		if err != nil {
			return err
		}
		text, err := t.Str(list)
		if err != nil {
			return err
		}
		names = strings.Split(text, "\n")
		return nil
	})
	if errors.Is(err, ErrInterpreterEnded) {
		return nil, fmt.Errorf("%w; the next call starts a new session", err)
	}
	if err != nil {
		return nil, err
	}
	return names, nil
}

// runOnce is RunCode's Execute and Close.
func (e *Executor) runOnce(ctx context.Context, code string) (*Result, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.cfg != nil {
		e.closed = true
		res, err := e.executeChild(ctx, code, true)
		if e.child != nil {
			e.closeChild()
		}
		return res, err
	}
	start := time.Now()
	execCtx, cancel := e.limitContext(ctx, start)
	defer cancel()
	// The time limit interrupts the code's threads too.
	stopThreads := context.AfterFunc(execCtx, e.cancelSession)
	defer stopThreads()
	res := e.execute(execCtx, code)
	e.closed = true
	// The finalization waits for the threads that are not daemons until
	// the time limit.
	e.interp.closeContext(execCtx, e.grace)
	if e.ended() {
		e.loseInterp(res, false)
	}
	e.cancelSession()
	e.takeOutput(res)
	res.Duration = time.Since(start)
	return res, nil
}

// outputSink keeps the output of a session's code up to its limit, and
// counts the rest, and all of it for the Execute that runs.
type outputSink struct {
	mu             sync.Mutex
	limit          int
	cur            *atomic.Pointer[execution]
	stdout, stderr []byte
	full           bool
	dropped        int64
}

func (s *outputSink) write(stderr bool, p []byte) {
	if x := s.cur.Load(); x != nil {
		x.addResult(len(p))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	dst := &s.stdout
	if stderr {
		dst = &s.stderr
	}
	room := 0
	if !s.full {
		room = max(s.limit-len(s.stdout)-len(s.stderr), 0)
	}
	if len(p) <= room {
		*dst = append(*dst, p...)
		return
	}
	// The output is cut at the start of a character.
	for room > 0 && !utf8.RuneStart(p[room]) {
		room--
	}
	*dst = append(*dst, p[:room]...)
	s.dropped += int64(len(p) - room)
	s.full = true
}

// take returns the output kept since the last take, and the bytes dropped.
func (s *outputSink) take() (stdout, stderr string, dropped int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	stdout, stderr, dropped = string(s.stdout), string(s.stderr), s.dropped
	s.stdout, s.stderr, s.dropped, s.full = nil, nil, 0, false
	return stdout, stderr, dropped
}

// sinkWriter is the io.Writer of the session's stdout or stderr.
type sinkWriter struct {
	sink   *outputSink
	stderr bool
}

func (w sinkWriter) Write(p []byte) (int, error) {
	w.sink.write(w.stderr, p)
	return len(p), nil
}

// toolFunction makes the function of tool.
func (e *Executor) toolFunction(tool *Tool) *HostFunction {
	if tool.Async {
		return e.asyncTool(tool)
	}
	return Func(tool.Name, func(t *Thread, args Args) (Object, error) {
		return e.callTool(t, tool, args)
	})
}

// admitCall counts a call of tool with args for the Execute that runs, which it
// returns, and makes the JSON object of its arguments.
func (e *Executor) admitCall(t *Thread, tool *Tool, args Args) (*execution, string, error) {
	x := e.cur.Load()
	if x == nil {
		return nil, "", e.newToolError(t, fmt.Sprintf("tool %s called while no Execute runs", tool.Name))
	}
	if n := x.toolCalls.Add(1); x.maxToolCalls > 0 && n > x.maxToolCalls {
		x.stop(errToolCalls)
		return nil, "", e.newToolError(t, fmt.Sprintf("tool %s refused: the code made %d tool calls, the limit", tool.Name, x.maxToolCalls))
	}
	argsJSON, err := e.toolArgs(t, tool, args)
	return x, argsJSON, err
}

// callTool is the call of tool by the code.
func (e *Executor) callTool(t *Thread, tool *Tool, args Args) (Object, error) {
	x, argsJSON, err := e.admitCall(t, tool, args)
	if err != nil {
		return Object{}, err
	}
	var out string
	var callErr error
	t.Detach(func() {
		out, callErr = e.gatedCall(x.ctx, tool, argsJSON)
	})
	x.toolCallsMade.Add(1)
	return e.toolResult(t, x, out, callErr)
}

// toolResult makes the result of a call in the Execute x that returned out and
// callErr: the value of the JSON text out, or the text, or ToolError.
func (e *Executor) toolResult(t *Thread, x *execution, out string, callErr error) (Object, error) {
	if callErr != nil {
		return Object{}, e.callError(t, callErr)
	}
	x.addResult(len(out))
	text := t.NewStr(out)
	value, err := t.Call(e.jsonLoads, text)
	if err != nil {
		var exc *Exception
		if errors.As(err, &exc) && isInstance(t, exc.Object, e.valueError) {
			return text, nil
		}
		return Object{}, err
	}
	return value, nil
}

// gatedCall runs a call of tool with the JSON arguments args through the
// gate, without the GIL. The error is the one that the code gets as
// ToolError.
func (e *Executor) gatedCall(ctx context.Context, tool *Tool, args string) (string, error) {
	keys, err := toolKeys(tool, args)
	if err != nil {
		return "", err
	}
	return e.gate.run(ctx, tool, e.gate.enter(tool, keys, ctx), args)
}

// toolArgs makes the JSON object of the arguments of a call of tool.
func (e *Executor) toolArgs(t *Thread, tool *Tool, args Args) (string, error) {
	dict := t.NewDict()
	switch n := args.Len(); {
	case n <= len(tool.Params):
		for i := range n {
			if err := t.SetItem(dict, t.NewStr(tool.Params[i]), args.Arg(i)); err != nil {
				return "", err
			}
		}
	case len(tool.Params) == 0 && n == 1 && args.KeywordCount() == 0 && vm.PyDict_Check(args.Arg(0).value):
		dict = args.Arg(0)
	default:
		return "", args.typeError(tool.Name, fmt.Sprintf("%s() takes %d positional arguments but %d were given", tool.Name, len(tool.Params), n))
	}
	for _, name := range args.Keywords() {
		key := t.NewStr(name)
		if has, err := t.Contains(dict, key); err != nil {
			return "", err
		} else if has {
			return "", args.typeError(tool.Name, fmt.Sprintf("%s() got multiple values for argument '%s'", tool.Name, name))
		}
		value, _ := args.Keyword(name)
		if err := t.SetItem(dict, key, value); err != nil {
			return "", err
		}
	}
	text, err := t.Call(e.jsonDumps, dict)
	if err != nil {
		return "", err
	}
	return t.Str(text)
}

// callError returns the exception of a call of a tool that failed with err:
// ToolError, or the interrupt when the Execute's time is up or it was cancelled
// (Thread.interrupt).
func (e *Executor) callError(t *Thread, err error) error {
	if interrupt := t.interrupt(); interrupt != nil {
		return interrupt
	}
	return e.newToolError(t, err.Error())
}

// newToolError returns the module's ToolError with the message msg.
func (e *Executor) newToolError(t *Thread, msg string) error {
	exc, err := t.Call(e.toolError, t.NewStr(msg))
	if err != nil {
		return err
	}
	return describeException(t.ts, e.interp, exc.value)
}

func isIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= 0x80 || i > 0 && r >= '0' && r <= '9' {
			continue
		}
		return false
	}
	return true
}

func normalizeLimits(l Limits) (Limits, error) {
	if l.Timeout == 0 {
		l.Timeout = DefaultTimeout
	}
	if l.MaxSteps < 0 {
		return l, fmt.Errorf("orochi: negative MaxSteps %d", l.MaxSteps)
	}
	switch {
	case l.MaxOutput == 0:
		l.MaxOutput = DefaultMaxOutput
	case l.MaxOutput < 0:
		return l, fmt.Errorf("orochi: negative MaxOutput %d", l.MaxOutput)
	}
	if l.MaxToolCalls == 0 {
		l.MaxToolCalls = DefaultMaxToolCalls
	}
	if l.MaxConcurrentToolCalls == 0 {
		l.MaxConcurrentToolCalls = DefaultMaxConcurrentToolCalls
	}
	if l.MaxResultSize == 0 {
		l.MaxResultSize = DefaultMaxResultSize
	}
	return l, nil
}

// truncateUTF8 cuts s to at most n bytes, at the start of a character.
func truncateUTF8(s string, n int) (string, bool) {
	if len(s) <= n {
		return s, false
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n], true
}
