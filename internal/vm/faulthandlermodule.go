//go:build darwin || linux

// Translates Modules/faulthandler.c of CPython 3.15.3: the built-in module
// faulthandler (enable, disable, is_enabled, dump_traceback,
// dump_c_stack, dump_traceback_later, cancel_dump_traceback_later,
// register, unregister and the private functions of Lib/test/test_faulthandler.py),
// with _PyFaulthandler_Init and _PyFaulthandler_Fini. The module has no
// Argument Clinic file: the functions parse their arguments with
// PyArg_ParseTupleAndKeywords, as CPython's do.
//
// orochi: how this differs from CPython (a goroutine is not a C thread, and
// Go's runtime owns the process's signals; see signalmodule_unix.go):
//   - The fatal signals. A SIGBUS, SIGILL, SIGFPE, SIGABRT or SIGSEGV that
//     the program sends itself (signal.raise_signal, os.kill of the
//     process, and the private functions _sigsegv, _sigfpe and _sigabrt)
//     goes to the handler of enable() through the hub of the signals, which
//     gives a Go function the place of a C signal handler (sig_chandler).
//     A SIGABRT from outside the process is caught by os/signal too, and
//     the user signals of register() are. What Go's runtime keeps cannot be
//     caught: a SIGBUS, SIGILL, SIGFPE or SIGSEGV that comes from outside
//     (kill) ends the process as Go's runtime does, without a report.
//   - A fault in Go code is a Go panic (a nil dereference is the runtime's
//     SIGSEGV, an integer division by zero its SIGFPE), and _read_null
//     really dereferences nil. The panic is recovered where a goroutine of
//     a program starts (the main one in runUnwindingExit and the threads in
//     thread_run), _Py_CrashHook calls _PyFaulthandler_Crash, which writes
//     what the handler of the signal writes when enable() is on, and the
//     panic goes on: the process ends with the Go stack and exit status 2,
//     where CPython's handler restores the previous action and raises the
//     signal again, so that the process is killed by it. The same goes for
//     the other crashes that Go can recover (Py_FatalError's panics get
//     the fatal_error report). A fatal error of Go's runtime (a stack
//     overflow of the goroutine, an out of memory, a deadlock, a fault in
//     the runtime's own code) runs no code at all, and nothing is written
//     for it.
//   - The signals that the hub raises in the process are killed in the
//     way of C: when the handler has restored the previous action and
//     raised the signal again, the hub takes its default action, which
//     kills the process by the signal (sig_default_action).
//   - A signal handler of C runs on the thread that gets the signal, which
//     for the signals that come from outside is the main thread in
//     practice. The handlers here run on a goroutine of the hub, and dump
//     as the current thread the thread that raised the signal (raise,
//     pthread_kill, os.kill from the process's thread), or the main thread
//     of the interpreter. They run without the GIL, as CPython's do, and
//     read the state of the threads without a lock (the race detector says
//     so): the dumps recover a panic that a state that changes may cause.
//     When enable() is called at start-up (-X faulthandler) in a run whose
//     standard error is a Go writer without a file descriptor, the dumps go
//     to the writer.
//   - The alternate stack of sigaltstack is not needed (Go's runtime runs
//     its handlers on its own stack). _stack_overflow recurses as C does,
//     but the stack of a goroutine grows to what the recursion needs, so
//     it leaves the window of 100 MiB that C's loop has, and raises the
//     RuntimeError that it raises when the stack did not overflow.
//   - There is no C stack to dump: dump_c_stack and the fatal handlers
//     write what CPython writes where its C library has no backtrace().
//     _fatal_error_c_thread's thread is a goroutine without a thread
//     state.
//   - The state is the run's, which its interpreters share (CPython's is
//     the process's, _PyRuntime.faulthandler): the runtime is a run's
//     (pylifecycle.go). The module is built on darwin and linux, as the
//     signal and posix modules are: the other systems have none of the
//     file descriptors and signals it needs.

package vm

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"runtime"
	"strconv"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

/* Allocate at maximum 100 MiB of the stack to raise the stack overflow */
const STACK_OVERFLOW_MAX_SIZE = 100 * 1024 * 1024

// fdWriter writes to a file descriptor: C's _Py_write_noraise(fd, ...).
type fdWriter int

func (fd fdWriter) Write(p []byte) (int, error) {
	total := 0
	for len(p) > 0 {
		n, err := unix.Write(int(fd), p)
		if err != nil {
			if err == unix.EINTR {
				continue
			}
			return total, err
		}
		total += n
		p = p[n:]
	}
	return total, nil
}

// fault_handler_t is the handler of a fatal signal.
type fault_handler_t struct {
	signum   int
	enabled  bool
	name     string
	previous sighub_sigaction
}

// faulthandler_user_signal is the handler of a signal that register()
// gives a dump.
type faulthandler_user_signal struct {
	enabled     bool
	file        Value
	fd          int
	all_threads bool
	chain       bool
	interp      *Interpreter
	previous    sighub_sigaction
	max_threads int
}

// faulthandler_thread is the watchdog thread of dump_traceback_later.
type faulthandler_thread struct {
	file     Value
	fd       int
	timeout  time.Duration
	repeat   bool
	interp   *Interpreter
	exit     bool
	header   string
	cancel   chan struct{} // closed to cancel
	done     chan struct{} // closed when the thread ends
	finished bool

	max_threads int
}

// faulthandlerState is the state of the module (CPython's
// _PyRuntime.faulthandler), the run's (see the top of the file).
type faulthandlerState struct {
	// mu guards the fields, which the handlers read from goroutines of the
	// hub.
	mu sync.Mutex

	fatal_error struct {
		file Value
		// out is where the dump goes: the writer of the file descriptor fd
		// of enable()'s file, or the run's standard error for the
		// start-up's enable() of a run whose stderr is not a file (see
		// faulthandler_init_enable).
		out         io.Writer
		all_threads bool
		enabled     bool
		interp      *Interpreter
		c_stack     bool
		max_threads int
	}
	handlers [5]fault_handler_t

	thread *faulthandler_thread

	user_signals map[int]*faulthandler_user_signal

	// reentrant keeps a dump from starting while another runs in a
	// handler (the static reentrant variables of the dumping functions).
	dumping    bool
	dumpingCSt bool
}

// faulthandlerStates keeps the states of the module from being made twice.
var faulthandlerStates sync.Mutex

// faulthandler_get_state returns the state of the module in the run of
// interp.
func faulthandler_get_state(interp *Interpreter) *faulthandlerState {
	faulthandlerStates.Lock()
	defer faulthandlerStates.Unlock()
	if fh, ok := interp.runtime.faulthandler.(*faulthandlerState); ok {
		return fh
	}
	fh := &faulthandlerState{}
	fh.handlers = [5]fault_handler_t{
		{signum: int(unix.SIGBUS), name: "Bus error"},
		{signum: int(unix.SIGILL), name: "Illegal instruction"},
		{signum: int(unix.SIGFPE), name: "Floating-point exception"},
		{signum: int(unix.SIGABRT), name: "Aborted"},
		/* define SIGSEGV at the end to make it the default choice if
		   searching the handler fails in faulthandler_fatal_error() */
		{signum: int(unix.SIGSEGV), name: "Segmentation fault"},
	}
	interp.runtime.faulthandler = fh
	return fh
}

// faulthandler_existing_state returns the state of the module in the run
// of interp, or nil when the module never ran in it.
func faulthandler_existing_state(interp *Interpreter) *faulthandlerState {
	faulthandlerStates.Lock()
	defer faulthandlerStates.Unlock()
	fh, _ := interp.runtime.faulthandler.(*faulthandlerState)
	return fh
}

// fh_safe runs f and recovers a panic: a dump that runs without the GIL
// reads state that changes, and must not fail the process.
func fh_safe(f func()) {
	defer func() { recover() }()
	f()
}

/* Get the file descriptor of a file by calling its fileno() method and then
   call its flush() method.

   If file is NULL or Py_None, use sys.stderr as the new file.
   If file is an integer, it will be treated as file descriptor.

   On success, return the file descriptor and write the new file into *file_ptr.
   On error, return -1. */

func faulthandler_get_fileno(ts *ThreadState, file_ptr *Value) int {
	var result Value
	var fd_long int
	var fd int
	file := *file_ptr

	if file.IsNULL() || Is(file, Py_None) {
		file = _PySys_GetRequiredAttr(ts, _Py_ID.stderr.value())
		if file.IsNULL() {
			return -1
		}
		if Is(file, Py_None) {
			PyErr_SetString(ts, PyExc_RuntimeError, "sys.stderr is None")
			return -1
		}
	} else if PyLong_Check(file) {
		if PyBool_Check(file) {
			if PyErr_WarnEx(ts, PyExc_RuntimeWarning,
				"bool is used as a file descriptor", 1) != 0 {
				return -1
			}
		}
		fd = PyLong_AsInt(ts, file)
		if fd == -1 && PyErr_Occurred(ts) != nil {
			return -1
		}
		if fd < 0 {
			PyErr_SetString(ts, PyExc_ValueError,
				"file is not a valid file descriptor")
			return -1
		}
		*file_ptr = NULL
		return fd
	}

	result = PyObject_CallMethodNoArgs(ts, file, _Py_ID.fileno.value())
	if result.IsNULL() {
		return -1
	}

	fd = -1
	if PyLong_Check(result) {
		fd_long = int(PyLong_AsLong(ts, result))
		if 0 <= fd_long && fd_long < 1<<31-1 {
			fd = fd_long
		}
	}

	if fd == -1 {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"file.fileno() is not a valid file descriptor")
		return -1
	}

	if _PyFile_Flush(ts, file) < 0 {
		/* ignore flush() error */
		PyErr_Clear(ts)
	}
	*file_ptr = file
	return fd
}

// fh_main_thread returns the thread state that a signal that comes from
// outside finds running, in the run of interp: the main thread's of the
// main interpreter (_PyRuntime.main_tstate).
func fh_main_thread(interp *Interpreter) *ThreadState {
	if interp == nil {
		return nil
	}
	return interp.runtime.mainTstate
}

func faulthandler_dump_traceback(fh *faulthandlerState, fd io.Writer, all_threads bool,
	interp *Interpreter, tstate *ThreadState, max_threads int) {
	fh.mu.Lock()
	dumping := fh.dumping
	fh.dumping = true
	fh.mu.Unlock()
	if dumping {
		return
	}
	defer func() {
		fh.mu.Lock()
		fh.dumping = false
		fh.mu.Unlock()
	}()

	/* SIGSEGV, SIGFPE, SIGABRT, SIGBUS and SIGILL are synchronous signals and
	   are thus delivered to the thread that caused the fault. */
	if tstate == nil {
		tstate = fh_main_thread(interp)
	}

	fh_safe(func() {
		if all_threads {
			PyUnstable_DumpTracebackThreads(fd, interp, tstate, max_threads)
		} else if tstate != nil {
			_Py_DumpTraceback(fd, tstate)
		}
	})
}

func faulthandler_dump_c_stack(fh *faulthandlerState, fd io.Writer, c_stack bool) {
	fh.mu.Lock()
	dumping := fh.dumpingCSt
	fh.dumpingCSt = true
	fh.mu.Unlock()
	if dumping {
		return
	}
	defer func() {
		fh.mu.Lock()
		fh.dumpingCSt = false
		fh.mu.Unlock()
	}()

	if c_stack {
		putsNoraise(fd, "\n")
		_Py_DumpStack(fd)
	}
}

// faulthandler_ssize is the conversion of the max_threads parameter of
// the clinic wrappers: the index protocol, then the ssize_t conversion
// of the int.
func faulthandler_ssize(ts *ThreadState, v Value) int {
	iobj := _PyNumber_Index(ts, v)
	if iobj.IsNULL() {
		return -1
	}
	return PyLong_AsSsize_t(ts, iobj)
}

var faulthandler_dump_traceback_parser = &_PyArg_Parser{keywords: []string{"file", "all_threads", "max_threads"}, fname: "dump_traceback"}

func faulthandler_dump_traceback_py(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	// orochi: the parsing of the clinic wrapper of dump_traceback
	// (METH_FASTCALL|METH_KEYWORDS), of the arguments that the tuple and
	// the dict bring.
	file := NULL
	all_threads := 1
	max_threads := 100

	// orochi: the fast path of _PyArg_UnpackKeywords returns the arguments
	// themselves, which has no entries for the optional parameters that
	// the call did not pass, so the reads of the entries are guarded by
	// the count of the passed optional arguments, as in the clinic
	// wrapper.
	argsbuf := make([]Value, 3)
	nkwargs := 0
	if kwargs != nil {
		nkwargs = PyDict_GET_SIZE(kwargs)
	}
	unpacked := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kwargs, nil,
		faulthandler_dump_traceback_parser, 0, 2, 0, false, argsbuf)
	if unpacked == nil {
		return NULL
	}
	noptargs := len(args.ObItem) + nkwargs
	if noptargs != 0 {
		if !unpacked[0].IsNULL() {
			file = unpacked[0]
			noptargs--
			if noptargs == 0 {
				goto skipOptionalPos
			}
		}
		if !unpacked[1].IsNULL() {
			all_threads = PyObject_IsTrue(ts, unpacked[1])
			if all_threads < 0 {
				return NULL
			}
			noptargs--
		}
	}
skipOptionalPos:
	if noptargs != 0 && !unpacked[2].IsNULL() {
		max_threads = faulthandler_ssize(ts, unpacked[2])
		if max_threads == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}

	fd := faulthandler_get_fileno(ts, &file)
	if fd < 0 {
		return NULL
	}
	// orochi: in a sandbox, a descriptor of the code, held during the
	// dump; into another, which is not open for the code, the dump
	// writes nothing, as into a closed descriptor (sandbox_fds.go).
	if !sandboxFdHold(ts, fd) {
		return Py_None
	}
	defer sandboxFdDone(ts, fd)

	tstate := ts
	w, end := faulthandler_writer(ts, fd)

	if all_threads != 0 {
		// gh-128400: Accessing other thread states while they're running
		// isn't safe if those threads are running: the GIL, which this
		// thread holds, keeps the others from running Python code.
		errmsg := PyUnstable_DumpTracebackThreads(w, nil, tstate, max_threads)
		if errmsg != "" {
			PyErr_SetString(ts, PyExc_RuntimeError, errmsg)
			return NULL
		}
	} else {
		_Py_DumpTraceback(w, tstate)
	}

	if !end() || PyErr_CheckSignals(ts) != 0 {
		return NULL
	}

	return Py_None
}

// faulthandler_writer returns the writer into the descriptor fd of a dump of
// ts, and end, which ends the dump: false with an exception set when it was
// interrupted. orochi: the dump, which has the GIL, waits when fd is a pipe
// that is full. That of a Run that can be cancelled goes to memory first, and
// end writes it as os.write does, but without an error.
func faulthandler_writer(ts *ThreadState, fd int) (w io.Writer, end func() bool) {
	if ts.cancel == nil {
		return fdWriter(fd), func() bool { return true }
	}
	var buf bytes.Buffer
	return &buf, func() bool {
		for buf.Len() != 0 {
			e := eintr_start_restartable(ts)
			_save := PyEval_SaveThread(ts)
			n := write_intr(ts, e, fd, buf.Bytes())
			PyEval_RestoreThread(_save)
			if n >= 0 {
				buf.Next(n)
			} else if ts.errno != EINTR {
				break
			} else if PyErr_CheckSignals(ts) != 0 {
				return false
			}
		}
		return true
	}
}

var faulthandler_dump_c_stack_kwlist = []string{"file"}

func faulthandler_dump_c_stack_py(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	file := NULL

	if !PyArg_ParseTupleAndKeywords(ts, args, kwargs,
		"|O:dump_c_stack", faulthandler_dump_c_stack_kwlist,
		&file) {
		return NULL
	}

	fd := faulthandler_get_fileno(ts, &file)
	if fd < 0 {
		return NULL
	}
	// orochi: as in dump_traceback (sandbox_fds.go).
	if !sandboxFdHold(ts, fd) {
		return Py_None
	}
	defer sandboxFdDone(ts, fd)

	w, end := faulthandler_writer(ts, fd)
	_Py_DumpStack(w)

	if !end() || PyErr_CheckSignals(ts) != 0 {
		return NULL
	}

	return Py_None
}

// faulthandler_set_action sets the action of sig to a, for a handler of
// this file, which has no thread state to take errno from.
func faulthandler_set_action(sig int, a sighub_sigaction) (sighub_sigaction, bool) {
	var scratch ThreadState
	return sighub_setaction(&scratch, sig, a)
}

func faulthandler_disable_fatal_handler(handler *fault_handler_t) {
	if !handler.enabled {
		return
	}
	handler.enabled = false
	faulthandler_set_action(handler.signum, handler.previous)
}

/* Handler for SIGSEGV, SIGFPE, SIGABRT, SIGBUS and SIGILL signals.

   Display the current Python traceback, restore the previous handler and call
   the previous handler. */

func faulthandler_fatal_error(fh *faulthandlerState, signum int, tstate *ThreadState) {
	var handler *fault_handler_t
	found := false
	var interp *Interpreter
	var out io.Writer
	var all_threads, c_stack bool
	with_lock(&fh.mu, func() {
		if !fh.fatal_error.enabled {
			return
		}
		out, all_threads = fh.fatal_error.out, fh.fatal_error.all_threads
		interp, c_stack = fh.fatal_error.interp, fh.fatal_error.c_stack
		for i := range fh.handlers {
			handler = &fh.handlers[i]
			if handler.signum == signum {
				found = true
				break
			}
		}

		/* restore the previous handler */
		faulthandler_disable_fatal_handler(handler)
	})
	if handler == nil {
		return
	}

	faulthandler_report_fatal_error(fh, out, found, handler.name, signum,
		all_threads, interp, tstate, c_stack)

	/* call the previous signal handler: it is called immediately (the
	   hub takes the action that the signal has now) */
	sighub_raise(interp, signum, tstate)
}

// faulthandler_report_fatal_error writes what faulthandler_fatal_error
// writes: the name of the signal, the tracebacks, the C stack and the
// extension modules.
func faulthandler_report_fatal_error(fh *faulthandlerState, fd io.Writer, found bool,
	name string, signum int, all_threads bool, interp *Interpreter,
	tstate *ThreadState, c_stack bool) {
	if found {
		putsNoraise(fd, "Fatal Python error: ")
		putsNoraise(fd, name)
		putsNoraise(fd, "\n\n")
	} else {
		putsNoraise(fd, "Fatal Python error from unexpected signum: ")
		putsNoraise(fd, strconv.Itoa(signum))
		putsNoraise(fd, "\n\n")
	}

	faulthandler_dump_traceback(fh, fd, all_threads, interp, tstate, fh.fatal_error.max_threads)
	faulthandler_dump_c_stack(fh, fd, c_stack)

	fh_safe(func() { _Py_DumpExtensionModules(fd, interp) })
}

// _PyFaulthandler_Crash is what the handlers of enable() do for a fault of
// Go code: the panic r, recovered in the goroutine of tstate (nil: a
// goroutine without a thread state), is a SIGSEGV when it is a nil
// dereference and a SIGFPE when it is an integer division by zero. It
// writes what the handler of the signal writes, when enable() is on, and
// returns, so that the panic goes on. See the top of the file.
func _PyFaulthandler_Crash(interp *Interpreter, tstate *ThreadState, r any) {
	if interp == nil {
		return
	}
	fh := faulthandler_existing_state(interp)
	if fh == nil {
		return
	}
	err, ok := r.(runtime.Error)
	if !ok {
		return
	}
	sig := 0
	switch err.Error() {
	case "runtime error: invalid memory address or nil pointer dereference":
		sig = int(unix.SIGSEGV)
	case "runtime error: integer divide by zero":
		sig = int(unix.SIGFPE)
	default:
		return
	}
	fh.mu.Lock()
	if !fh.fatal_error.enabled {
		fh.mu.Unlock()
		return
	}
	var handler *fault_handler_t
	for i := range fh.handlers {
		if fh.handlers[i].signum == sig {
			handler = &fh.handlers[i]
		}
	}
	if handler == nil || !handler.enabled {
		fh.mu.Unlock()
		return
	}
	name := handler.name
	out := fh.fatal_error.out
	all_threads := fh.fatal_error.all_threads
	finterp := fh.fatal_error.interp
	c_stack := fh.fatal_error.c_stack
	fh.mu.Unlock()

	faulthandler_report_fatal_error(fh, out, true, name, sig,
		all_threads, finterp, tstate, c_stack)
}

func faulthandler_enable(ts *ThreadState, fh *faulthandlerState) int {
	if fh.fatal_error.enabled {
		return 0
	}
	fh.fatal_error.enabled = true

	// gh-137185: Initialize C stack trace dumping outside of the signal
	// handler.
	_Py_InitDumpStack()

	for i := range fh.handlers {
		handler := &fh.handlers[i]
		signum := handler.signum
		if handler.enabled {
			panic("faulthandler_enable: handler already enabled")
		}
		fn := func(sig int, info siginfo_t) {
			faulthandler_fatal_error(fh, sig, info.ts)
		}
		previous, ok := sighub_setaction(ts, signum, sighub_sigaction{disp: sig_chandler, fn: fn})
		if !ok {
			PyErr_SetFromErrno(ts, PyExc_RuntimeError, ts.errno)
			return -1
		}
		handler.previous = previous
		handler.enabled = true
	}
	return 0
}

var faulthandler_py_enable_parser = &_PyArg_Parser{keywords: []string{"file", "all_threads", "c_stack", "max_threads"}, fname: "enable"}

func faulthandler_py_enable(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	// orochi: the parsing of the clinic wrapper of enable, as in
	// dump_traceback.
	file := NULL
	all_threads := 1
	c_stack := 1
	max_threads := 100

	// orochi: the reads of the entries of the unpacked arguments are
	// guarded by the count of the passed optional arguments, as in the
	// clinic wrapper (see dump_traceback).
	argsbuf := make([]Value, 4)
	nkwargs := 0
	if kwargs != nil {
		nkwargs = PyDict_GET_SIZE(kwargs)
	}
	unpacked := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kwargs, nil,
		faulthandler_py_enable_parser, 0, 3, 0, false, argsbuf)
	if unpacked == nil {
		return NULL
	}
	noptargs := len(args.ObItem) + nkwargs
	if noptargs != 0 {
		if !unpacked[0].IsNULL() {
			file = unpacked[0]
			noptargs--
			if noptargs == 0 {
				goto skipOptionalPos
			}
		}
		if !unpacked[1].IsNULL() {
			all_threads = PyObject_IsTrue(ts, unpacked[1])
			if all_threads < 0 {
				return NULL
			}
			noptargs--
			if noptargs == 0 {
				goto skipOptionalPos
			}
		}
		if !unpacked[2].IsNULL() {
			c_stack = PyObject_IsTrue(ts, unpacked[2])
			if c_stack < 0 {
				return NULL
			}
			noptargs--
		}
	}
skipOptionalPos:
	if noptargs != 0 && !unpacked[3].IsNULL() {
		max_threads = faulthandler_ssize(ts, unpacked[3])
		if max_threads == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	if ts.interp.sandbox != nil {
		// orochi: the actions of the fatal signals are the whole
		// process's (sandbox.go).
		return sandboxForbid(ts)
	}

	fd := faulthandler_get_fileno(ts, &file)
	if fd < 0 {
		return NULL
	}

	return faulthandler_enable_to(ts, file, fdWriter(fd), all_threads != 0, c_stack != 0, max_threads)
}

// faulthandler_enable_to enables the handler of the fatal signals, which
// writes to out, and keeps file (the file of enable(), nil for none) alive.
func faulthandler_enable_to(ts *ThreadState, file Value, out io.Writer, all_threads, c_stack bool, max_threads int) Value {
	tstate := ts

	fh := faulthandler_get_state(ts.interp)
	fh.mu.Lock()
	defer fh.mu.Unlock()
	fh.fatal_error.file = file
	fh.fatal_error.out = out
	fh.fatal_error.all_threads = all_threads
	fh.fatal_error.interp = PyThreadState_GetInterpreter(tstate)
	fh.fatal_error.c_stack = c_stack
	fh.fatal_error.max_threads = max_threads

	if faulthandler_enable(ts, fh) < 0 {
		return NULL
	}

	return Py_None
}

func faulthandler_disable(fh *faulthandlerState) {
	if fh.fatal_error.enabled {
		fh.fatal_error.enabled = false
		for i := range fh.handlers {
			faulthandler_disable_fatal_handler(&fh.handlers[i])
		}
	}
	fh.fatal_error.file = NULL
}

func faulthandler_disable_py(ts *ThreadState, self Value) Value {
	fh := faulthandler_get_state(ts.interp)
	fh.mu.Lock()
	defer fh.mu.Unlock()
	if !fh.fatal_error.enabled {
		return Py_False
	}
	faulthandler_disable(fh)
	return Py_True
}

func faulthandler_is_enabled(ts *ThreadState, self Value) Value {
	fh := faulthandler_get_state(ts.interp)
	fh.mu.Lock()
	defer fh.mu.Unlock()
	return PyBool_FromLong(fh.fatal_error.enabled)
}

// faulthandlerLaterWriter is the fdWriter of a dump of dump_traceback_later.
// orochi: cancel_dump_traceback_later and the end of the interpreter wait
// for the dump. When cancel is closed, the dump into a pipe that stays full
// for a second ends, where C waits for good.
type faulthandlerLaterWriter struct {
	fd     int
	cancel <-chan struct{}
	failed error
}

func (w *faulthandlerLaterWriter) Write(p []byte) (int, error) {
	total := 0
	for len(p) > 0 && w.failed == nil {
		if !w.wait() {
			w.failed = unix.EAGAIN
			break
		}
		// A write of PIPE_BUF bytes does not wait after wait.
		n, err := unix.Write(w.fd, p[:min(len(p), PIPE_BUF)])
		if err == unix.EINTR {
			continue
		}
		if err != nil {
			w.failed = err
			break
		}
		total += n
		p = p[n:]
	}
	return total, w.failed
}

// wait waits until the descriptor is writable, or the write fails at once.
// It returns false when cancel has been closed for a second.
func (w *faulthandlerLaterWriter) wait() bool {
	const step = 20 // ms
	for left := 1000; left > 0; {
		fds := [1]unix.PollFd{{Fd: int32(w.fd), Events: unix.POLLOUT}}
		if n, err := unix.Poll(fds[:], step); n != 0 && err != unix.EINTR {
			return true
		}
		select {
		case <-w.cancel:
			left -= step
		default:
		}
	}
	return false
}

// faulthandler_thread_run is the watchdog thread.
func faulthandler_thread_run(fh *faulthandlerState, th *faulthandler_thread) {
	defer close(th.done)
	run_guard(th.interp.runtime, th.run)
}

func (th *faulthandler_thread) run() {
	for {
		timer := time.NewTimer(th.timeout)
		select {
		case <-th.cancel:
			timer.Stop()
			return
		case <-timer.C:
		}

		/* Timeout => dump traceback */
		// orochi: in a sandbox, into a descriptor of the code, held
		// during the dump: one that the code closed since is not open for
		// it, and the dump writes nothing into it (sandbox_fds.go).
		ok := true
		if sb := th.interp.sandbox; sb == nil || sb.fds.use(th.fd) {
			fd := &faulthandlerLaterWriter{fd: th.fd, cancel: th.cancel}
			putsNoraise(fd, th.header)

			errmsg := ""
			fh_safe(func() { errmsg = PyUnstable_DumpTracebackThreads(fd, th.interp, nil, th.max_threads) })
			ok = errmsg == ""
			if sb != nil {
				sb.fds.done(th.fd)
			}
		}

		if th.exit {
			os.Exit(1) // _exit(1)
		}
		if !(ok && th.repeat) {
			return
		}
	}
}

func cancel_dump_traceback_later(fh *faulthandlerState) {
	th := fh.thread
	/* If not scheduled, nothing to cancel */
	if th == nil {
		return
	}

	/* Notify cancellation */
	if !th.finished {
		th.finished = true
		close(th.cancel)
	}

	/* Wait for thread to join */
	<-th.done

	fh.thread = nil
}

func format_timeout(us PyTime_t) string {
	/* the downcast is safe: the caller check that 0 < us <= LONG_MAX */
	sec := uint64(us / SEC_TO_US)
	us %= SEC_TO_US

	min := sec / 60
	sec %= 60
	hour := min / 60
	min %= 60

	if us != 0 {
		return fmt.Sprintf("Timeout (%d:%02d:%02d.%06d)!\n", hour, min, sec, uint(us))
	}
	return fmt.Sprintf("Timeout (%d:%02d:%02d)!\n", hour, min, sec)
}

var faulthandler_dump_traceback_later_parser = &_PyArg_Parser{keywords: []string{"timeout", "repeat", "file", "exit", "max_threads"}, fname: "dump_traceback_later"}

func faulthandler_dump_traceback_later(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	var timeout_obj Value
	var timeout PyTime_t
	repeat := 0
	file := NULL
	exit := 0

	// orochi: the reads of the entries of the unpacked arguments are
	// guarded by the count of the passed optional arguments, as in the
	// clinic wrapper (see dump_traceback).
	argsbuf := make([]Value, 5)
	nkwargs := 0
	if kwargs != nil {
		nkwargs = PyDict_GET_SIZE(kwargs)
	}
	unpacked := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kwargs, nil,
		faulthandler_dump_traceback_later_parser, 1, 4, 0, false, argsbuf)
	if unpacked == nil {
		return NULL
	}
	timeout_obj = unpacked[0]
	noptargs := len(args.ObItem) + nkwargs - 1
	if noptargs != 0 {
		if !unpacked[1].IsNULL() {
			repeat = PyObject_IsTrue(ts, unpacked[1])
			if repeat < 0 {
				return NULL
			}
			noptargs--
			if noptargs == 0 {
				goto skipOptionalPos
			}
		}
		if !unpacked[2].IsNULL() {
			file = unpacked[2]
			noptargs--
			if noptargs == 0 {
				goto skipOptionalPos
			}
		}
		if !unpacked[3].IsNULL() {
			exit = PyObject_IsTrue(ts, unpacked[3])
			if exit < 0 {
				return NULL
			}
			noptargs--
		}
	}
skipOptionalPos:
	max_threads := 100
	if noptargs != 0 && !unpacked[4].IsNULL() {
		max_threads = faulthandler_ssize(ts, unpacked[4])
		if max_threads == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	if exit != 0 && ts.interp.sandbox != nil {
		// orochi: exit=True ends the whole process (sandbox.go).
		return sandboxForbid(ts)
	}

	if _PyTime_FromSecondsObject(ts, &timeout, timeout_obj, _PyTime_ROUND_TIMEOUT) < 0 {
		return NULL
	}
	timeout_us := _PyTime_AsMicroseconds(timeout, _PyTime_ROUND_TIMEOUT)
	if timeout_us <= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "timeout must be greater than 0")
		return NULL
	}
	/* Limit to LONG_MAX seconds for format_timeout() */
	if timeout_us > PY_TIMEOUT_MAX {
		PyErr_SetString(ts, PyExc_OverflowError,
			"timeout value is too large")
		return NULL
	}

	tstate := ts

	fd := faulthandler_get_fileno(ts, &file)
	if fd < 0 {
		return NULL
	}

	/* format the timeout */
	header := format_timeout(timeout_us)

	fh := faulthandler_get_state(ts.interp)
	fh.mu.Lock()
	defer fh.mu.Unlock()

	/* Cancel previous thread, if running */
	cancel_dump_traceback_later(fh)

	th := &faulthandler_thread{
		file:        file,
		fd:          fd,
		timeout:     time.Duration(timeout_us) * time.Microsecond,
		repeat:      repeat != 0,
		interp:      PyThreadState_GetInterpreter(tstate),
		exit:        exit != 0,
		header:      header,
		cancel:      make(chan struct{}),
		done:        make(chan struct{}),
		max_threads: max_threads,
	}
	fh.thread = th

	if PyThread_start_new_thread(func(arg any) { faulthandler_thread_run(fh, th) }, nil) ==
		PYTHREAD_INVALID_THREAD_ID {
		fh.thread = nil
		PyErr_SetString(ts, PyExc_RuntimeError,
			"unable to start watchdog thread")
		return NULL
	}

	return Py_None
}

func faulthandler_cancel_dump_traceback_later_py(ts *ThreadState, self Value) Value {
	fh := faulthandler_get_state(ts.interp)
	fh.mu.Lock()
	defer fh.mu.Unlock()
	cancel_dump_traceback_later(fh)
	return Py_None
}

/* Handler of user signals (e.g. SIGUSR1).

   Dump the traceback of the current thread, or of all threads if
   thread.all_threads is true. */

func faulthandler_user(fh *faulthandlerState, signum int, tstate *ThreadState) {
	fh.mu.Lock()
	user := fh.user_signals[signum]
	if user == nil || !user.enabled {
		fh.mu.Unlock()
		return
	}
	fd, all_threads, interp, chain, previous := user.fd, user.all_threads, user.interp, user.chain, user.previous
	max_threads := user.max_threads
	fh.mu.Unlock()

	faulthandler_dump_traceback(fh, fdWriter(fd), all_threads, interp, tstate, max_threads)

	if chain {
		faulthandler_set_action(signum, previous)

		/* call the previous signal handler */
		sighub_raise(interp, signum, tstate)

		faulthandler_register(fh, signum)
	}
}

// faulthandler_register installs the handler of the user signal signum and
// returns its previous action.
func faulthandler_register(fh *faulthandlerState, signum int) (sighub_sigaction, bool) {
	fn := func(sig int, info siginfo_t) { faulthandler_user(fh, sig, info.ts) }
	return faulthandler_set_action(signum, sighub_sigaction{disp: sig_chandler, fn: fn})
}

func check_signum(ts *ThreadState, fh *faulthandlerState, signum int) bool {
	for i := range fh.handlers {
		if fh.handlers[i].signum == signum {
			PyErr_Format(ts, PyExc_RuntimeError,
				"signal %i cannot be registered, "+
					"use enable() instead",
				signum)
			return false
		}
	}
	if signum < 1 || Py_NSIG <= signum {
		PyErr_SetString(ts, PyExc_ValueError, "signal number out of range")
		return false
	}
	return true
}

var faulthandler_register_parser = &_PyArg_Parser{keywords: []string{"signum", "file", "all_threads", "chain", "max_threads"}, fname: "register"}

func faulthandler_register_py(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) Value {
	// orochi: the parsing of the clinic wrapper of register, as in
	// dump_traceback.
	var signum int
	file := NULL
	all_threads := 1
	chain := 0
	max_threads := 100

	argsbuf := make([]Value, 5)
	nkwargs := 0
	if kwargs != nil {
		nkwargs = PyDict_GET_SIZE(kwargs)
	}
	unpacked := _PyArg_UnpackKeywords(ts, args.ObItem, len(args.ObItem), kwargs, nil,
		faulthandler_register_parser, 1, 4, 0, false, argsbuf)
	if unpacked == nil {
		return NULL
	}
	signum = PyLong_AsInt(ts, unpacked[0])
	if signum == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	// orochi: the reads of the entries of the unpacked arguments are
	// guarded by the count of the passed optional arguments, as in the
	// clinic wrapper (see dump_traceback).
	noptargs := len(args.ObItem) + nkwargs - 1
	if noptargs != 0 {
		if !unpacked[1].IsNULL() {
			file = unpacked[1]
			noptargs--
			if noptargs == 0 {
				goto skipOptionalPos
			}
		}
		if !unpacked[2].IsNULL() {
			all_threads = PyObject_IsTrue(ts, unpacked[2])
			if all_threads < 0 {
				return NULL
			}
			noptargs--
			if noptargs == 0 {
				goto skipOptionalPos
			}
		}
		if !unpacked[3].IsNULL() {
			chain = PyObject_IsTrue(ts, unpacked[3])
			if chain < 0 {
				return NULL
			}
			noptargs--
		}
	}
skipOptionalPos:
	if noptargs != 0 && !unpacked[4].IsNULL() {
		max_threads = faulthandler_ssize(ts, unpacked[4])
		if max_threads == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	if ts.interp.sandbox != nil {
		// orochi: the action of a signal is the whole process's
		// (sandbox.go).
		return sandboxForbid(ts)
	}

	fh := faulthandler_get_state(ts.interp)
	if !check_signum(ts, fh, signum) {
		return NULL
	}

	tstate := ts

	fd := faulthandler_get_fileno(ts, &file)
	if fd < 0 {
		return NULL
	}

	fh.mu.Lock()
	defer fh.mu.Unlock()
	if fh.user_signals == nil {
		fh.user_signals = make(map[int]*faulthandler_user_signal)
	}
	user := fh.user_signals[signum]
	if user == nil {
		user = &faulthandler_user_signal{fd: -1}
		fh.user_signals[signum] = user
	}

	if !user.enabled {
		previous, ok := faulthandler_register(fh, signum)
		if !ok {
			PyErr_SetFromErrno(ts, PyExc_OSError, int(unix.EINVAL))
			return NULL
		}

		user.previous = previous
	}

	user.file = file
	user.fd = fd
	user.all_threads = all_threads != 0
	user.chain = chain != 0
	user.interp = PyThreadState_GetInterpreter(tstate)
	user.max_threads = max_threads
	user.enabled = true

	return Py_None
}

func faulthandler_unregister(user *faulthandler_user_signal, signum int) bool {
	if !user.enabled {
		return false
	}
	user.enabled = false
	faulthandler_set_action(signum, user.previous)
	user.file = NULL
	user.fd = -1
	return true
}

func faulthandler_unregister_py(ts *ThreadState, self Value, arg Value) Value {
	// orochi: the conversion of the clinic wrapper of unregister
	// (METH_O).
	signum := PyLong_AsInt(ts, arg)
	if signum == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}

	fh := faulthandler_get_state(ts.interp)
	if !check_signum(ts, fh, signum) {
		return NULL
	}

	fh.mu.Lock()
	defer fh.mu.Unlock()
	if fh.user_signals == nil {
		return Py_False
	}

	user := fh.user_signals[signum]
	if user == nil {
		return Py_False
	}
	change := faulthandler_unregister(user, signum)
	return PyBool_FromLong(change)
}

func faulthandler_suppress_crash_report() {
	var rl unix.Rlimit

	/* Disable creation of core dump */
	if unix.Getrlimit(unix.RLIMIT_CORE, &rl) == nil {
		rl.Cur = 0
		unix.Setrlimit(unix.RLIMIT_CORE, &rl)
	}
}

func faulthandler_raise_sigsegv(ts *ThreadState) {
	faulthandler_suppress_crash_report()
	raise(ts, int(unix.SIGSEGV))
}

func faulthandler_sigsegv(ts *ThreadState, self Value, args []Value) Value {
	// orochi: the parsing of the clinic wrapper of _sigsegv
	// (METH_FASTCALL, positional-only).
	release_gil := 0
	nargs := len(args)
	if !_PyArg_CheckPositional(ts, "_sigsegv", nargs, 0, 1) {
		return NULL
	}
	if nargs != 0 {
		release_gil = PyObject_IsTrue(ts, args[0])
		if release_gil < 0 {
			return NULL
		}
	}
	if ts.interp.sandbox != nil {
		// orochi: see faulthandler_read_null.
		return sandboxForbid(ts)
	}

	if release_gil != 0 {
		_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
		faulthandler_raise_sigsegv(ts)
		PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
	} else {
		faulthandler_raise_sigsegv(ts)
	}
	return Py_None
}

// faulthandler_abort is C's abort(): it raises SIGABRT, and when that
// returns it gives the signal its default action and raises it again.
func faulthandler_abort(ts *ThreadState) {
	raise(ts, int(unix.SIGABRT))
	PyOS_setsig(ts, int(unix.SIGABRT), SIG_DFL)
	raise(ts, int(unix.SIGABRT))
	os.Exit(128 + int(unix.SIGABRT))
}

func faulthandler_fatal_error_thread(interp *Interpreter) {
	Py_FatalErrorFunc(interp, "faulthandler_fatal_error_thread", "in new thread")
}

func faulthandler_fatal_error_c_thread(ts *ThreadState, self Value) Value {
	if ts.interp.sandbox != nil {
		// orochi: see faulthandler_read_null.
		return sandboxForbid(ts)
	}
	faulthandler_suppress_crash_report()

	lock := make(chan struct{})

	interp := ts.interp
	tid := PyThread_start_new_thread(func(arg any) {
		run_guard(interp.runtime, func() { faulthandler_fatal_error_thread(interp) })
	}, nil)
	if tid == PYTHREAD_INVALID_THREAD_ID {
		PyErr_SetString(ts, PyExc_RuntimeError, "unable to start the thread")
		return NULL
	}

	/* wait until the thread completes: it will never occur, since Py_FatalError()
	   exits the process immediately. */
	// orochi: or it ends the run, and this thread with it (runtime_end.go).
	select {
	case <-lock:
	case <-run_end_event(ts):
	}

	return Py_None
}

func faulthandler_sigfpe(ts *ThreadState, self Value) Value {
	if ts.interp.sandbox != nil {
		// orochi: see faulthandler_read_null.
		return sandboxForbid(ts)
	}
	faulthandler_suppress_crash_report()

	/* Do an integer division by zero: raise a SIGFPE on Intel CPU, but not on
	   PowerPC. If the division by zero didn't raise a SIGFPE (e.g. on
	   PowerPC), raise it manually: here, Go's runtime does not raise a
	   signal for the division of its code (see the top of the file), so the
	   signal is raised. */
	raise(ts, int(unix.SIGFPE))

	return PyLong_FromLong(0)
}

func faulthandler_sigabrt(ts *ThreadState, self Value) Value {
	if ts.interp.sandbox != nil {
		// orochi: see faulthandler_read_null.
		return sandboxForbid(ts)
	}
	faulthandler_suppress_crash_report()
	faulthandler_abort(ts)
	return Py_None
}

// faulthandlerSink keeps stack_overflow's buffer alive.
var faulthandlerSink byte

func stack_overflow(depth *int, maxdepth int) {
	/* Allocate (at least) 4096 bytes on the stack at each call. */
	var buffer [4096]byte
	*depth += 1
	if *depth > maxdepth {
		faulthandlerSink += buffer[0]
		return
	}
	buffer[0] = 1
	buffer[4095] = 0
	stack_overflow(depth, maxdepth)
	faulthandlerSink += buffer[0] + buffer[4095]
}

func faulthandler_stack_overflow(ts *ThreadState, self Value) Value {
	if ts.interp.sandbox != nil {
		// orochi: see faulthandler_read_null.
		return sandboxForbid(ts)
	}
	faulthandler_suppress_crash_report()
	depth := 0

	// C recurses until the stack pointer leaves a window of
	// STACK_OVERFLOW_MAX_SIZE around its start, or until the stack
	// overflows. Go's stack grows to what the recursion needs: it
	// leaves the window.
	stack_overflow(&depth, STACK_OVERFLOW_MAX_SIZE/4096+1)
	size := depth * 4096
	PyErr_Format(ts, PyExc_RuntimeError,
		"unable to raise a stack overflow (allocated %zu bytes "+
			"on the stack, %zu recursive calls)",
		size, depth)
	return NULL
}

const faulthandler_module_doc = "faulthandler module."

var faulthandler_methods = []PyMethodDef{
	{MlName: "enable", MlMeth: methVarargsKw(faulthandler_py_enable), MlFlags: METH_VARARGS | METH_KEYWORDS,
		MlDoc: "enable($module, /, file=sys.stderr, all_threads=True, c_stack=True, *,\n" +
			"       max_threads=100)\n--\n\n" +
			"Enable the fault handler."},
	{MlName: "disable", MlMeth: methNoargs(faulthandler_disable_py), MlFlags: METH_NOARGS,
		MlDoc: "disable($module, /)\n--\n\n" +
			"Disable the fault handler."},
	{MlName: "is_enabled", MlMeth: methNoargs(faulthandler_is_enabled), MlFlags: METH_NOARGS,
		MlDoc: "is_enabled($module, /)\n--\n\n" +
			"Check if the handler is enabled."},
	{MlName: "dump_traceback", MlMeth: methVarargsKw(faulthandler_dump_traceback_py), MlFlags: METH_VARARGS | METH_KEYWORDS,
		MlDoc: "dump_traceback($module, /, file=sys.stderr, all_threads=True, *,\n" +
			"               max_threads=100)\n--\n\n" +
			"Dump the traceback of the current thread into file.\n" +
			"\n" +
			"Dump the traceback of all threads if all_threads is true. max_threads\n" +
			"caps the number of threads dumped."},
	{MlName: "dump_c_stack", MlMeth: methVarargsKw(faulthandler_dump_c_stack_py), MlFlags: METH_VARARGS | METH_KEYWORDS,
		MlDoc: "dump_c_stack($module, /, file=sys.stderr)\n--\n\n" +
			"Dump the C stack of the current thread."},
	{MlName: "dump_traceback_later", MlMeth: methVarargsKw(faulthandler_dump_traceback_later), MlFlags: METH_VARARGS | METH_KEYWORDS,
		MlDoc: "dump_traceback_later($module, /, timeout, repeat=False,\n" +
			"                     file=sys.stderr, exit=False, *, max_threads=100)\n--\n\n" +
			"Dump the traceback of all threads in timeout seconds.\n" +
			"\n" +
			"If repeat is true, the tracebacks of all threads are dumped every\n" +
			"timeout seconds.  If exit is true, call _exit(1) which is not safe.\n" +
			"max_threads caps the number of threads dumped."},
	{MlName: "cancel_dump_traceback_later", MlMeth: methNoargs(faulthandler_cancel_dump_traceback_later_py), MlFlags: METH_NOARGS,
		MlDoc: "cancel_dump_traceback_later($module, /)\n--\n\n" +
			"Cancel the previous call to dump_traceback_later()."},
	{MlName: "register", MlMeth: methVarargsKw(faulthandler_register_py), MlFlags: METH_VARARGS | METH_KEYWORDS,
		MlDoc: "register($module, /, signum, file=sys.stderr, all_threads=True,\n" +
			"         chain=False, *, max_threads=100)\n--\n\n" +
			"Register a handler for the signal 'signum'.\n" +
			"\n" +
			"Dump the traceback of the current thread, or of all threads if\n" +
			"all_threads is True, into file. max_threads caps the number of threads\n" +
			"dumped."},
	{MlName: "unregister", MlMeth: methO(faulthandler_unregister_py), MlFlags: METH_O,
		MlDoc: "unregister($module, signum, /)\n--\n\n" +
			"Unregister the handler of the signal " +
			"'signum' registered by register()."},
	{MlName: "_sigsegv", MlMeth: methFastcall(faulthandler_sigsegv), MlFlags: METH_FASTCALL,
		MlDoc: "_sigsegv($module, release_gil=False, /)\n--\n\n" +
			"Raise a SIGSEGV signal."},
	{MlName: "_fatal_error_c_thread", MlMeth: methNoargs(faulthandler_fatal_error_c_thread), MlFlags: METH_NOARGS,
		MlDoc: "_fatal_error_c_thread($module, /)\n--\n\n" +
			"Call Py_FatalError() in a new C thread."},
	{MlName: "_sigabrt", MlMeth: methNoargs(faulthandler_sigabrt), MlFlags: METH_NOARGS,
		MlDoc: "_sigabrt($module, /)\n--\n\n" +
			"Raise a SIGABRT signal."},
	{MlName: "_sigfpe", MlMeth: methNoargs(faulthandler_sigfpe), MlFlags: METH_NOARGS,
		MlDoc: "_sigfpe($module, /)\n--\n\n" +
			"Raise a SIGFPE signal."},
	{MlName: "_stack_overflow", MlMeth: methNoargs(faulthandler_stack_overflow), MlFlags: METH_NOARGS,
		MlDoc: "_stack_overflow($module, /)\n--\n\n" +
			"Recursive call to raise a stack overflow."},
}

// faulthandlermodule is the definition of the faulthandler module.
var faulthandlermodule = PyModuleDef{
	MName:    "faulthandler",
	MDoc:     faulthandler_module_doc,
	MMethods: faulthandler_methods,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit_faulthandler makes the faulthandler module.
func PyInit_faulthandler(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &faulthandlermodule)
}

func init() {
	PyImport_AppendInittab("faulthandler", PyInit_faulthandler)
}

func faulthandler_init_enable(ts *ThreadState) int {
	// PyImport_ImportModuleAttrString("faulthandler", "enable")
	if PyImport_ImportModule(ts, "faulthandler").IsNULL() {
		return -1
	}

	// orochi: faulthandler.enable() with no file, which dumps into the
	// file descriptor of sys.stderr, except for a run whose standard error
	// is not a file (a Go writer that an embedder gave): C's stderr is the
	// run's writer, which the dumps then go to.
	var file Value
	fd := faulthandler_get_fileno(ts, &file)
	if fd < 0 {
		if !PyErr_ExceptionMatches(ts, PyExc_OSError) {
			return -1
		}
		PyErr_Clear(ts)
		var out io.Writer = io.Discard
		if runtime := ts.interp.config.runtime; runtime != nil && runtime.stderr != nil {
			out = runtime.stderr
		}
		if faulthandler_enable_to(ts, NULL, out, true, true, 100).IsNULL() {
			return -1
		}
		return 0
	}
	if faulthandler_enable_to(ts, file, fdWriter(fd), true, true, 100).IsNULL() {
		return -1
	}
	return 0
}

// _PyFaulthandler_Init enables the module when -X faulthandler or
// PYTHONFAULTHANDLER asks for it.
func _PyFaulthandler_Init(ts *ThreadState, enable int) PyStatus {
	if enable != 0 {
		if faulthandler_init_enable(ts) < 0 {
			return _PyStatus_ERR("failed to enable faulthandler")
		}
	}
	return _PyStatus_OK()
}

// _PyFaulthandler_Fini cancels the watchdog thread, unregisters the user
// signals and disables the fatal handlers of interp.
func _PyFaulthandler_Fini(interp *Interpreter) {
	if interp == nil {
		return
	}
	fh := faulthandler_existing_state(interp)
	if fh == nil {
		return
	}
	fh.mu.Lock()
	defer fh.mu.Unlock()

	/* later */
	cancel_dump_traceback_later(fh)

	/* user */
	for signum, user := range fh.user_signals {
		faulthandler_unregister(user, signum)
	}
	fh.user_signals = nil

	/* fatal */
	faulthandler_disable(fh)
}

// Py_FatalErrorFunc is _Py_FatalErrorFunc for a goroutine that has no
// thread state: it writes the fatal error, the state of the run and the
// tracebacks of all threads, and ends the process as abort() does.
func Py_FatalErrorFunc(interp *Interpreter, fn, msg string) {
	runtime := interp.config.runtime
	if runtime == nil {
		runtime = &_PyRuntimeState{initialized: 1, stderr: os.Stderr}
	}
	fatal_error_thread(runtime, interp, nil, runtime.stderr, 1, fn, msg)
	var scratch ThreadState
	faulthandler_abort(&scratch)
}
