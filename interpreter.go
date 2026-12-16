package orochi

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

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
	// installation prefix.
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
}

// Interpreter is a Python interpreter: its modules, sys, builtins and
// import state. At most one Interpreter may be open in a process at a
// time. Close it before opening another.
type Interpreter struct {
	vmInterp *vm.Interpreter
	mainTS   *vm.ThreadState

	stateMu      sync.Mutex
	closing      bool
	closed       bool
	closedAtomic atomic.Bool
	runs         int
	active       map[uint64]*Thread // innermost Run's Thread per goroutine

	closeMu sync.Mutex

	inittabBase int
	modules     []*Module

	runtimeError  vm.Value
	typeError     vm.Value
	valueError    vm.Value
	overflowError vm.Value
	systemExit    vm.Value
}

var processInterpreter struct {
	sync.Mutex
	open bool
}

// New opens an interpreter configured by opts. It returns an error while
// another interpreter of this package is open.
func New(opts Options) (*Interpreter, error) {
	processInterpreter.Lock()
	if processInterpreter.open {
		processInterpreter.Unlock()
		return nil, fmt.Errorf("orochi: another interpreter is open")
	}
	processInterpreter.open = true
	processInterpreter.Unlock()

	opened := false
	defer func() {
		if !opened {
			processInterpreter.Lock()
			processInterpreter.open = false
			processInterpreter.Unlock()
		}
	}()

	if err := validateModules(opts.Modules); err != nil {
		return nil, err
	}

	baseLen := len(vm.PyImport_Inittab)
	interp := &Interpreter{
		active:      make(map[uint64]*Thread),
		inittabBase: baseLen,
		modules:     append([]*Module(nil), opts.Modules...),
	}
	registered := 0
	for _, mod := range interp.modules {
		m := mod
		if vm.PyImport_AppendInittab(m.name, func(ts *vm.ThreadState) vm.Value {
			return interp.initHostModule(ts, m)
		}) < 0 {
			vm.PyImport_Inittab = vm.PyImport_Inittab[:baseLen]
			return nil, fmt.Errorf("orochi: cannot register host module %q", m.name)
		}
		registered++
	}
	undoInittab := func() {
		if registered != 0 {
			vm.PyImport_Inittab = vm.PyImport_Inittab[:baseLen]
		}
		vm.PyImport_ResetRuntimeInittab()
	}

	var config vm.PyConfig
	vm.PyConfig_InitIsolatedConfig(&config)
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
	config.EmbeddedStdlib = opts.Stdlib
	config.EmbeddedStdlibCacheDir = opts.StdlibCacheDir
	if opts.Site {
		config.SiteImport = 1
	} else {
		config.SiteImport = 0
	}

	ts, status := vm.Py_InitializeFromConfig(&config)
	if status.Type != 0 {
		undoInittab()
		msg := status.ErrMsg
		if msg == "" {
			msg = "interpreter initialization failed"
		}
		if status.Func != "" {
			msg = status.Func + ": " + msg
		}
		return nil, fmt.Errorf("orochi: %s", msg)
	}
	if ts == nil {
		undoInittab()
		return nil, fmt.Errorf("orochi: interpreter initialization returned no thread state")
	}

	interp.vmInterp = vm.PyThreadState_GetInterpreter(ts)
	interp.mainTS = ts
	if err := interp.cacheBuiltinTypes(); err != nil {
		vm.Py_FinalizeEx(ts)
		undoInittab()
		return nil, err
	}
	vm.PyEval_SaveThread(ts)
	opened = true
	return interp, nil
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

// Close finalizes the interpreter. It runs atexit handlers, waits for
// non-daemon Python threads and releases the host-module registrations, as
// Py_FinalizeEx does. Close is idempotent. It returns an error if a Run is
// still active in another goroutine.
func (i *Interpreter) Close() error {
	if i == nil {
		return fmt.Errorf("orochi: nil Interpreter")
	}
	i.closeMu.Lock()
	defer i.closeMu.Unlock()

	i.stateMu.Lock()
	if i.closed {
		i.stateMu.Unlock()
		return nil
	}
	if i.runs != 0 {
		i.stateMu.Unlock()
		return fmt.Errorf("orochi: cannot close interpreter while a Run is active")
	}
	i.closing = true
	i.stateMu.Unlock()

	vm.PyEval_RestoreThread(i.mainTS)
	rc := vm.Py_FinalizeEx(i.mainTS)

	i.stateMu.Lock()
	i.closing = false
	i.closed = true
	i.closedAtomic.Store(true)
	i.stateMu.Unlock()

	vm.PyImport_Inittab = vm.PyImport_Inittab[:i.inittabBase]
	vm.PyImport_ResetRuntimeInittab()
	processInterpreter.Lock()
	processInterpreter.open = false
	processInterpreter.Unlock()
	if rc != 0 {
		return fmt.Errorf("orochi: interpreter finalization failed")
	}
	return nil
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
// Run does not cancel running Python code: ctx is checked before Run
// starts, and cancellation while fn runs is not implemented (docs/go-api.md,
// "Cancellation and budgets").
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

	ts := vm.PyThreadState_New(i.vmInterp)
	if ts == nil {
		return fmt.Errorf("orochi: cannot create Python thread state")
	}
	thread.ts = ts
	vm.PyEval_AcquireThread(ts)
	thread.active.Store(true)
	defer func() {
		thread.active.Store(false)
		vm.PyThreadState_Clear(ts)
		vm.PyEval_ReleaseThread(ts)
		vm.PyThreadState_Delete(ts)
	}()
	err := fn(thread)
	if err != nil {
		formatExceptionTracebacks(thread, err)
	}
	return err
}

// enterRun registers thread as the innermost Run of goroutine gid. A Run may
// begin on a goroutine that already has one only while that Run's thread
// state is detached, inside Thread.Detach: the goroutine holds no GIL then,
// and the new Run takes it. Otherwise the goroutine holds the GIL, which the
// new Run would wait for forever, and enterRun refuses.
func (i *Interpreter) enterRun(gid uint64, thread *Thread) error {
	i.stateMu.Lock()
	defer i.stateMu.Unlock()
	if i.closing || i.closed {
		return fmt.Errorf("orochi: interpreter is closed")
	}
	if outer := i.active[gid]; outer != nil {
		if outer.ts == nil || vm.PyThreadState_IsAttached(outer.ts) {
			return fmt.Errorf("orochi: nested Run on the same goroutine; use the *Thread passed to the host function or Run callback")
		}
		thread.parent = outer
	}
	i.active[gid] = thread
	i.runs++
	return nil
}

func (i *Interpreter) leaveRun(gid uint64, thread *Thread) {
	i.stateMu.Lock()
	if thread.parent != nil {
		i.active[gid] = thread.parent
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
