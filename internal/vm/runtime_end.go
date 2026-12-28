// The end of a run by a fault: orochi's own, with no counterpart in CPython,
// where such a fault is a signal that ends the process. There are two kinds: the
// use of mapped memory that is gone, and a mistake in orochi's own code.
//
// A page of a memory mapping can go away under the program that mapped it:
// another program, or the program itself, cuts the file short, the disk
// of a file with holes is full, or the disk fails. The next access to the
// page is a SIGBUS. CPython ends with it, and so does the orochi command:
// Go turns the signal into a fatal error, which no recover stops. But an
// interpreter that a Go program embeds must not end that program, all the
// less when the code that it runs is not trusted (sandbox.go), as every
// process that may write a file can cut it, and nothing can keep a record
// of that.
//
// So the goroutines that run the code of an embedded interpreter
// (PyConfig.EndOnFault) have debug.SetPanicOnFault set: the fault
// is then a panic, a runtime.Error with an address. It is not an exception
// of Python: the code that was interrupted, Go code in the middle of a
// change of an object as well as Python code, never goes on, and leaves
// objects and locks as they were. So the fault ends the run: the whole
// tree of the main interpreter and its subinterpreters, which can share
// objects' memory and locks, and nothing else of the process.
//
// A mistake in orochi's own code is a panic of Go: a nil pointer, an index out
// of range, a type assertion that fails, Py_FatalError. It leaves the run as a
// fault of memory does, and ends the run in the same way, where the host gets
// the panic and its stack in the error of the Run (RunFault). In the orochi
// command, which is the whole process, it ends the process with Go's report.
// A panic of the host's own Go code goes on in both, as the host may wait for
// it (panic_origin). What says that memory of Go or of the process is broken is
// not kept in a run: a fault at a wild address (run_fatal), a panic inside the C
// code of SQLite, whose list of pages all connections of the process share, and
// what Go itself does not recover, such as a stack overflow or two goroutines
// that write to one map.
//
//   - The panic unwinds the goroutine to its boundary: that of a Run of the
//     host (PyThreadState_EnterRun, PyThreadState_LeaveRun) or the function
//     of a thread (thread_run). The deferred calls on the way release
//     what they release for any panic: a function that holds a lock of the
//     process, one that other runs take too, while it calls anything that can
//     panic must release it in a deferred call.
//   - The boundary recovers the panic (run_fault_of), and marks the run as ended
//     (run_end). From then on no thread of the run takes a GIL again: take_gil
//     ends the thread, as the finalization of an interpreter ends its daemon
//     threads (_PyThreadState_MustExit). The threads that run get there at their
//     next check of the eval breaker, the threads that wait for a lock at
//     once (the run's end wakes them, as their lock can be one that nobody
//     releases any more), those of a Run or a thread with a context at once
//     too, as its cancellation wakes them, and the others when their wait
//     ends.
//   - A thread that Python code started ends with runtime.Goexit. The
//     goroutine of a Run is the host's, so a panic (runExit) unwinds it to
//     the boundary instead.
//   - PyRuntime_CloseEnded, for the host's Close, gives back what the run has
//     of the process: its descriptors, signals and databases. It runs no
//     Python code: no finalizer, no atexit function, no flush of a file.
//     The memory is Go's collector's.
//   - PyRuntime_Abandon ends a run without a fault in the same way: one whose
//     start failed or was interrupted, whose threads, files and exit functions
//     nobody waits for.
//
// A host function that recovers every panic of the Python code that it calls
// recovers the fault too. The run then goes on, unless the thread is
// without the GIL (PyThreadState_HostReturn), with the objects and locks as
// the fault left them.

package vm

import (
	"errors"
	"fmt"
	"os"
	"path"
	"reflect"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
	"weak"
)

// runEnd is the end of a run (_PyRuntimeState.end).
type runEnd struct {
	// ch is closed when the run ends. It is nil when a fault ends the
	// process, as in the orochi command.
	ch    chan struct{}
	ended atomic.Bool
	// fault is what ended the run, nil when no fault did (PyRuntime_Abandon).
	fault atomic.Pointer[RunFault]

	mu sync.Mutex
	// closed is set by PyRuntime_CloseEnded.
	closed bool
	// databases are the open databases of _sqlite3 (sqlite3end.go).
	databases map[uintptr]struct{}
	// backups are the backups of _sqlite3 that their threads have left
	// (sqliteBackupLeft), and caches what sqliteLeaveOpen records.
	backups []uintptr
	caches  []uintptr
	// closes counts the threads that are closing a database, which databases
	// does not have any more.
	closes int
	// keeps is the sandbox whose files run_keep_files keeps, or nil.
	keeps *Sandbox
	// finalized is set when the finalization of the main interpreter is over
	// (run_finalized).
	finalized atomic.Bool
	// over is set when the host is told of no other fault of the run (PyRuntime_Over).
	over atomic.Bool

	// releaseMu is held while the databases are closed.
	releaseMu sync.Mutex
}

// RunFault is a fault that ended a run.
type RunFault struct {
	// Value is what the code panicked with.
	Value any
	// Stack is the stack of its goroutine, as debug.Stack formats it.
	Stack []byte
	// Mapped says that the code used memory of a mapped file that is no longer
	// there. Otherwise it is a mistake of orochi's.
	Mapped bool
	// Where is the function of orochi's that panicked, and its place in a file.
	Where string
}

// runThread is what the thread states of one thread share (they take it
// from one another in _PyThreadState_BindTo).
type runThread struct {
	// host is set for the goroutine of a Run, which must not end with
	// runtime.Goexit.
	host bool
	// attached is the thread state that the thread has attached, or nil.
	// Only the thread uses it.
	attached *ThreadState
	// panicOnFault is the setting of debug.SetPanicOnFault that the host
	// gave the goroutine of a Run.
	panicOnFault bool
	// released is set while the host has released the GIL of the thread
	// (PyThreadState_HostRelease).
	released bool
	// unwinding is set while the thread takes the GIL back for a panic of
	// the host's (PyThreadState_HostAcquire): the end of the run must not
	// take its place, neither with a runExit nor with runtime.Goexit.
	unwinding bool
	// origin is that of the panic with which the thread ends, set when the panic
	// is raised again, as the stack then tells it no longer.
	origin panicOrigin
	// panicked is the panic that waits for the return of the call of SQLite in which
	// it came (panic_waits), or nil. Only the thread uses it.
	panicked *waitingPanic
	// session is the innermost session of the thread in an interpreter
	// (_enter_session). Only the thread uses it.
	session *_PyXI_session
	// gone is set while no goroutine runs the thread: the Run is over, or
	// the thread has ended.
	gone atomic.Bool
}

// runExit is the panic that unwinds the goroutine of a Run whose run has
// ended to the boundary of the Run.
type runExit struct{}

func (runExit) Error() string { return "orochi: the interpreter has ended" }

// sqliteEndInterrupt and sqliteEndRelease are the parts of the end of a run
// that sqlite3end.go does, and sqliteThreadLeaves that of the end of a thread
// with its interpreter, nil in a build without SQLite.
var (
	sqliteEndInterrupt func(rt *_PyRuntimeState)
	sqliteEndRelease   func(rt *_PyRuntimeState, ts *ThreadState) (done bool)
	sqliteThreadLeaves func(ts *ThreadState)
)

// runsEnd says that the process has had a run whose faults end the run and not the
// process. The orochi command never has one.
var runsEnd atomic.Bool

// PyInterpreterState_HasEnded reports whether a fault has ended the run of
// interp.
func PyInterpreterState_HasEnded(interp *Interpreter) bool {
	return interp.runtime.end.ended.Load()
}

// PyInterpreterState_Fault returns the fault that ended the run of interp, or nil.
func PyInterpreterState_Fault(interp *Interpreter) *RunFault {
	return interp.runtime.end.fault.Load()
}

// run_has_ended is PyInterpreterState_HasEnded for a thread state (nil:
// false).
func run_has_ended(ts *ThreadState) bool {
	return ts != nil && ts.interp != nil && ts.interp.runtime != nil && ts.interp.runtime.end.ended.Load()
}

// run_end_event returns the channel that the end of the run of ts closes, or
// nil, which is never ready.
func run_end_event(ts *ThreadState) <-chan struct{} {
	if ts == nil || ts.interp == nil || ts.interp.runtime == nil {
		return nil
	}
	return ts.interp.runtime.end.ch
}

// run_fault_of returns the fault that r, a value that the calling deferred
// function, or a caller of it, has recovered, is for the run of ts, or nil for a
// panic that goes on, with its origin: any in the orochi command, whose origin it
// leaves out, and otherwise one that is not of orochi's own code. A fault that
// leaves the memory of the process in doubt ends the process here.
func run_fault_of(ts *ThreadState, r any) (f *RunFault, origin panicOrigin) {
	if ts.interp.runtime.end.ch == nil {
		return nil, 0
	}
	return fault_of(r, ts.thread.panicOnFault, ts.thread.origin)
}

// fault_of is run_fault_of for any goroutine. panicOnFault is the setting of
// debug.SetPanicOnFault that it had before orochi's, and origin that of the panic
// when it is known already, or 0.
func fault_of(r any, panicOnFault bool, origin panicOrigin) (*RunFault, panicOrigin) {
	if is_mapped_fault(r) {
		return &RunFault{Value: r, Stack: debug.Stack(), Mapped: true}, 0
	}
	end_on_wild_fault(r, panicOnFault)
	if origin != 0 {
		return nil, origin
	}
	origin, frame := panic_origin(r)
	if origin != panicOfOrochi {
		return nil, origin
	}
	f := &RunFault{Value: r, Where: fmt.Sprintf("%s (%s:%d)", path.Base(frame.Function), path.Base(frame.File), frame.Line)}
	if p, ok := r.(*GreenletPanic); ok {
		f.Value, f.Stack = p.Value, p.Stack
	} else {
		f.Stack = debug.Stack()
	}
	return f, origin
}

// run_is_fault reports whether r, a recovered value, is a fault of memory that
// ends the run of ts: the runtime.Error of an access to mapped memory
// (runtime_end_maps.go), which neither the nil pointer nor the wild one of a
// mistake in Go code is.
func run_is_fault(ts *ThreadState, r any) bool {
	return ts.interp.runtime.end.ch != nil && is_mapped_fault(r)
}

func is_mapped_fault(r any) bool {
	err, ok := r.(runtime.Error)
	if !ok {
		return false
	}
	var fault interface{ Addr() uintptr }
	return errors.As(err, &fault) && mapped_has(fault.Addr())
}

// run_fatal ends the process with Go's report of the fault that r is, as the
// runtime does without debug.SetPanicOnFault, unless the host had that set.
// The deferred function that recovered r calls it, for the report to show
// the stack of the fault. It returns for any other r.
func run_fatal(ts *ThreadState, r any) {
	end_on_wild_fault(r, ts.interp.runtime.end.ch == nil || ts.thread.panicOnFault)
}

func end_on_wild_fault(r any, panicOnFault bool) {
	err, ok := r.(runtime.Error)
	if !ok || panicOnFault {
		return
	}
	var fault interface{ Addr() uintptr }
	if errors.As(err, &fault) {
		addr := fault.Addr()
		defer debug.SetPanicOnFault(debug.SetPanicOnFault(false))
		runFatalByte = **(**byte)(unsafe.Pointer(&addr))
	}
}

// runFatalByte keeps the compiler from dropping run_fatal's access.
var runFatalByte byte

// run_end_by ends the run rt by the fault f. Only the first one counts: what comes
// after the end of a run can come from the state that the end left. A fault of a run
// of which the host has asked for the last time is reported (report_fault).
func run_end_by(rt *_PyRuntimeState, f *RunFault) {
	if rt.end.over.Load() {
		if rt.end.fault.Load() == nil {
			report_fault(f)
		}
		return
	}
	run_end_records(rt, f)
	run_end(rt)
}

// run_end_records records the fault f, if it is the first of the run rt. The host can
// have asked for the last time since run_end_by looked, before f was there: then f is
// reported. That it can hear of f twice in that moment does no harm.
func run_end_records(rt *_PyRuntimeState, f *RunFault) {
	if rt.end.fault.CompareAndSwap(nil, f) && rt.end.over.Load() {
		report_fault(f)
	}
}

// PyRuntime_Over is called when the host asks for the last time whether a fault has
// ended the run of interp, and returns it, or nil. Later ones are reported.
func PyRuntime_Over(interp *Interpreter) *RunFault {
	interp.runtime.end.over.Store(true)
	return interp.runtime.end.fault.Load()
}

// run_guard calls f, which works for the run rt on a goroutine that no thread of the
// run has: one of orochi's own, that of a timer, or the one on which Go calls
// finalizers and clean-up functions. A mistake of orochi's in f ends the run, as in a
// thread, and a panic of the host's Go code goes on. In the orochi command
// run_guard only calls f. What a thread waits for from f is to be told after
// run_guard has returned: the run has ended by then, and the thread ends when it wants
// the GIL.
func run_guard(rt *_PyRuntimeState, f func()) {
	if rt.end.ch == nil {
		f()
		return
	}
	run_guard_shared(f, func() *_PyRuntimeState { return rt })
}

// PyRuntime_Guard calls f, a part of the start of an interpreter that comes before its
// first Run, and returns the mistake of orochi's that ended f, or nil. The run of
// config has ended then. A panic of the host's goes on. With a nil config f is the whole
// start, which calls PyRuntime_Guard for its parts: they are to find the setting of
// debug.SetPanicOnFault that the host has.
func PyRuntime_Guard(config *PyConfig, f func()) (fault *RunFault) {
	set := debug.SetPanicOnFault(true)
	defer debug.SetPanicOnFault(set)
	if config == nil {
		debug.SetPanicOnFault(set)
	}
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		var rt *_PyRuntimeState
		if config != nil {
			rt = config.runtime
		}
		if _, exit := r.(runExit); exit && rt != nil {
			fault = rt.end.fault.Load() // of another goroutine of the run
			return
		}
		if fault, _ = fault_of(r, set, 0); fault == nil {
			panic_again(r)
		}
		if rt != nil {
			run_end_by(rt, fault)
		}
	}()
	f()
	return nil
}

// PyInterpreterState_Guard is run_guard for the host's goroutine, for what comes
// before the boundary of a Run.
func PyInterpreterState_Guard(interp *Interpreter, f func()) {
	if interp.runtime.end.ch == nil {
		f()
		return
	}
	guard_call(f, func() *_PyRuntimeState { return interp.runtime }, true)
}

// PyInterpreterState_GuardHost is PyInterpreterState_Guard for a goroutine that the host
// has not started, where its panic would end the program: it returns that one, with the
// stack, for the caller to raise in a goroutine of the host's. In the orochi command it
// only calls f.
func PyInterpreterState_GuardHost(interp *Interpreter, f func()) (panicked any, stack []byte) {
	if interp.runtime.end.ch == nil {
		f()
		return nil, nil
	}
	defer func() {
		if panicked = recover(); panicked != nil {
			stack = debug.Stack()
		}
	}()
	run_guard(interp.runtime, f)
	return nil, nil
}

// PyRuntime_GuardHost is PyRuntime_GuardAll for a goroutine that the host has not started
// and where nobody of the host's waits for f: it also returns a panic of the host's, with
// the stack. One in the C code of SQLite goes on, and so does every panic in the orochi
// command.
func PyRuntime_GuardHost(f func()) (fault *RunFault, panicked any, stack []byte) {
	defer func() {
		if fault != nil || !runsEnd.Load() {
			return
		}
		r := recover()
		if r == nil {
			return
		}
		if origin, _ := panic_origin(r); origin != panicOfHost {
			panic_passes(r)
		}
		panicked, stack = r, debug.Stack()
	}()
	return PyRuntime_GuardAll(f), nil, nil
}

// PyRuntime_GuardAll calls f, which works for interpreters of the host but not in a run
// of theirs, and returns the mistake of orochi's that ended f, or nil. A panic of the
// host's goes on, and so does every panic in the orochi command.
func PyRuntime_GuardAll(f func()) (fault *RunFault) {
	defer func() {
		if panicked_in_orochi() {
			fault, _ = fault_of(recover(), false, 0)
		}
	}()
	f()
	return nil
}

// panic_again raises r, a panic that is not a mistake of orochi's, again. Its name
// tells panic_origin so.
func panic_again(r any) { panic(r) }

// panic_passes raises r again, which the calling deferred function has recovered. Its name
// tells panic_origin that the frames of the first panic, which follow, say whose it is.
func panic_passes(r any) { panic(r) }

// run_guard_shared is run_guard for what works for several runs, or does not keep
// the one that it works for: whose is called after a mistake and returns the run that
// it ends. When that is gone, whose returns nil, and the mistake is reported.
func run_guard_shared(f func(), whose func() *_PyRuntimeState) {
	if !runsEnd.Load() {
		f()
		return
	}
	guard_call(f, whose, false)
}

// guard_call is run_guard_shared where runs end. host says that the goroutine is the
// host's, and so its setting of debug.SetPanicOnFault. On one of orochi's, that is set
// already only inside of another boundary.
func guard_call(f func(), whose func() *_PyRuntimeState, host bool) {
	set := debug.SetPanicOnFault(true)
	defer debug.SetPanicOnFault(set)
	defer func() {
		if r := recover(); r != nil {
			if set && !host {
				wild_fault_goes_on(r)
			}
			run_guard_panicked(whose(), r, set)
		}
	}()
	f()
}

// no_run is the argument whose of run_guard_shared for what belongs to no run.
func no_run() *_PyRuntimeState { return nil }

// run_guard_of is run_guard for what does not keep the interpreter of wi that it works
// for.
func run_guard_of(wi weak.Pointer[Interpreter], f func()) {
	run_guard_shared(f, func() *_PyRuntimeState {
		if interp := wi.Value(); interp != nil {
			return interp.runtime
		}
		return nil
	})
}

// guardedRuns is run_guard for a walk over things of several runs with a lock of the
// process held: a mistake with one of them ends its run and not the walk. Its zero value
// is ready. end, which is called without the lock, ends the runs, as that takes locks of
// theirs.
type guardedRuns struct{ faults []guardedFault }

type guardedFault struct {
	interp weak.Pointer[Interpreter]
	fault  *RunFault
}

// do calls f, a step of the walk that is for the run of the interpreter wi.
func (g *guardedRuns) do(wi weak.Pointer[Interpreter], f func()) {
	if !runsEnd.Load() {
		f()
		return
	}
	set := debug.SetPanicOnFault(true)
	defer debug.SetPanicOnFault(set)
	defer func() {
		if r := recover(); r != nil {
			if set {
				wild_fault_goes_on(r)
			}
			fault, _ := fault_of(r, set, 0)
			if fault == nil {
				panic_again(r)
			}
			g.faults = append(g.faults, guardedFault{wi, fault})
		}
	}()
	f()
}

func (g *guardedRuns) end() {
	for _, f := range g.faults {
		if interp := f.interp.Value(); interp != nil {
			run_end_by(interp.runtime, f.fault)
		} else {
			report_fault(f.fault)
		}
	}
}

// wild_fault_goes_on raises r again when it is a fault at an address that no mistake with
// a nil pointer gives. A boundary inside of another one calls it: whether that ends the
// process depends on the setting of debug.SetPanicOnFault that the goroutine had before
// orochi's, which the outer one knows.
func wild_fault_goes_on(r any) {
	if err, ok := r.(runtime.Error); ok && !is_mapped_fault(r) {
		if fault := (interface{ Addr() uintptr })(nil); errors.As(err, &fault) {
			panic_again(r)
		}
	}
}

// guarded_cleanup returns f, a clean-up function of Go's (runtime.AddCleanup) for an
// object of the interpreter of ts, in run_guard.
func guarded_cleanup[S any](ts *ThreadState, f func(S)) func(S) {
	wi := interpreterWeakPointer(ts.interp)
	return func(arg S) { run_guard_of(wi, func() { f(arg) }) }
}

// run_guard_panicked does what run_guard does for the panic r, which the calling
// deferred function has recovered.
func run_guard_panicked(rt *_PyRuntimeState, r any, panicOnFault bool) {
	if _, exit := r.(runExit); exit {
		return
	}
	f, _ := fault_of(r, panicOnFault, 0)
	switch {
	case f == nil:
		panic_again(r)
	case rt == nil:
		report_fault(f)
	default:
		run_end_by(rt, f)
	}
}

// run_fault_lost is run_guard_panicked for work that belongs to no run.
func run_fault_lost(r any) {
	if !runsEnd.Load() {
		panic_again(r)
	}
	run_guard_panicked(nil, r, false)
}

// panicked_in_orochi reports whether the calling deferred function runs for a panic
// that is a mistake of orochi's, in a process where that ends a run. It does not
// recover it.
func panicked_in_orochi() bool {
	if !runsEnd.Load() {
		return false
	}
	origin, _ := panic_origin(nil)
	return origin == panicOfOrochi
}

// report_fault writes the fault f, which belongs to no run that the host still asks
// about, to os.Stderr: a mistake that nobody hears of would stay. Only the first one
// of the process is written, as the same one can come after each of Go's
// collections. The use of a mapped file that is gone is no mistake.
func report_fault(f *RunFault) {
	if f.Mapped || !faultReported.CompareAndSwap(false, true) {
		return
	}
	fmt.Fprintf(os.Stderr, "orochi: an internal error in work that belongs to no interpreter, or to one that has ended; the program goes on\n"+
		"panic: %v\n\n%s\n", f.Value, f.Stack)
}

var faultReported atomic.Bool

// endParts does the parts of the end of the run rt one after the other: a mistake in
// one of them, as in an object that a fault left in the middle of a change, does not
// keep the others from being done.
type endParts struct {
	rt *_PyRuntimeState
	// other is the first panic that is not of orochi's code. finish raises it again.
	other any
}

func (p *endParts) do(f func()) {
	if p.rt.end.ch == nil {
		f()
		return
	}
	defer func() {
		r := recover()
		if _, exit := r.(runExit); r == nil || exit {
			return
		}
		if f, _ := fault_of(r, false, 0); f != nil {
			run_end_by(p.rt, f)
		} else if p.other == nil {
			p.other = r
		}
	}()
	f()
}

func (p *endParts) finish() {
	if p.other != nil {
		panic_again(p.other)
	}
}

// run_end marks the run rt as ended and stops its threads.
func run_end(rt *_PyRuntimeState) {
	e := &rt.end
	if !e.ended.CompareAndSwap(false, true) {
		return
	}
	close(e.ch)
	p := endParts{rt: rt}
	// A thread state that is made from now on ends when it wants its GIL.
	p.do(func() {
		run_threads(rt, func(t *ThreadState) {
			_Py_set_eval_breaker_bit(t, _PY_EVAL_PLEASE_STOP_BIT)
			if c := t.cancelShared.Load(); c != nil {
				p.do(c.end)
			}
			if c := t.ending.Load(); c != nil {
				p.do(c.end)
			}
		})
	})
	p.do(func() {
		with_head_lock(rt, func() {
			for interp := rt.interpreters.head; interp != nil; interp = interp.next {
				p.do(interp.endingPipe.finish) // what the threads of ending wait on
			}
		})
	})
	if sqliteEndInterrupt != nil {
		p.do(func() { sqliteEndInterrupt(rt) })
	}
	p.finish()
}

// copyBuffer is copy, for a function with a deferred call that the compiler
// does not open-code (one in a loop, or many returns) and the memory of a
// buffer. On arm64, Go before 1.27.4 ends the process ("traceback did not
// unwind completely") when such a function's own copy faults: it takes the
// frame of memmove, which has no size, for that of the function.
//
//go:noinline
func copyBuffer(dst, src []byte) { copy(dst, src) }

// PyThreadState_RunEnded is called by the deferred function of a Run with
// the value r that it recovered: it reports whether the run of ts has
// ended, by the fault that r is or before. The Run is then over: ts
// holds no GIL, and the host must not use it again. other is r when it is
// another panic, which the caller lets go on: one of the host's, or, in the
// orochi command, any.
func PyThreadState_RunEnded(ts *ThreadState, r any) (ended bool, other any) {
	rt := ts.interp.runtime
	var origin panicOrigin
	p := panic_take(ts)
	if r != nil {
		if _, exit := r.(runExit); !exit {
			var f *RunFault
			if f, origin = run_fault_of(ts, r); f != nil {
				run_end_by(rt, f)
			} else {
				other = r
			}
		}
	}
	if p != nil && other == nil {
		other, origin = p.value, panicOfHost
	}
	if !rt.end.ended.Load() {
		return false, other
	}
	if origin != panicOfHost {
		other = nil // it can come from the state that the end left
	}
	run_thread_gone(ts)
	return true, other
}

// PyThreadState_RunFailed is called with r, a panic that came out of the boundary of a
// Run itself, before PyThreadState_RunEnded was called, in it or after it. For a mistake
// of orochi's it ends the run, and ts, as PyThreadState_RunEnded does, and returns
// true.
func PyThreadState_RunFailed(ts *ThreadState, r any) bool {
	rt := ts.interp.runtime
	panicOnFault := ts.thread.panicOnFault
	defer debug.SetPanicOnFault(panicOnFault)
	p := endParts{rt: rt}
	if _, exit := r.(runExit); !exit {
		f, _ := fault_of(r, panicOnFault, 0)
		if f == nil {
			return false
		}
		p.do(func() { run_end_by(rt, f) })
	}
	p.do(func() { run_thread_gone(ts) })
	return true
}

// panicOrigin is whose code a panic began in.
type panicOrigin int8

const (
	// panicOfOrochi is a mistake in orochi's own code.
	panicOfOrochi panicOrigin = iota + 1
	// panicOfHost is a panic of the host's Go code, or for a wrong use of the
	// package that the host has of orochi.
	panicOfHost
	// panicOfSQLite is one in the C code of SQLite, which can leave memory that
	// all connections of the process share in the middle of a change.
	panicOfSQLite
)

// orochiModule is the path of orochi's module, that of the package that the host
// uses.
var orochiModule = strings.TrimSuffix(reflect.TypeFor[runExit]().PkgPath(), "/internal/vm")

// panic_origin returns whose code the panic began in that the calling deferred
// function, or a caller of it, has recovered as r, and the frame that tells it:
// the innermost one that is not of Go's own library, where a call with wrong
// arguments can panic. r is nil when nobody has recovered the panic yet.
func panic_origin(r any) (origin panicOrigin, frame runtime.Frame) {
	switch p := r.(type) {
	case *GreenletPanic:
		return p.origin, p.frame
	case *HostPanic: // of the work of a coroutine function (hostasync.go)
		return panicOfHost, frame
	}
	var pcs [64]uintptr
	panicked, first := false, false
	ofRun := false // guardRun has raised the panic again: it was no mistake
	_, mistake := r.(runtime.Error)
	for skip := 1; ; skip += len(pcs) {
		n := runtime.Callers(skip, pcs[:])
		if n == 0 {
			return panicOfHost, runtime.Frame{}
		}
		for frames, more := runtime.CallersFrames(pcs[:n]), true; more; {
			frame, more = frames.Next()
			if !panicked {
				panicked = frame.Function == "runtime.gopanic"
				first = panicked
				continue
			}
			pkg, function := function_package(frame.Function)
			if first && r == nil {
				// The runtime itself raises the errors of the runtime.
				mistake = pkg == "runtime" || strings.HasPrefix(pkg, "internal/runtime/")
			}
			first = false
			switch function {
			case "panic_goes_on", "panic_again":
				return panicOfHost, frame // raised again
			case "PyThreadState_PanicPasses", "panic_passes":
				panicked = false // the panic that it has raised again is next
				continue
			}
			if strings.HasSuffix(pkg, "_test") {
				return panicOfHost, frame // tests that use orochi as a host does
			}
			if name, ok := strings.CutPrefix(pkg, orochiModule); ok && (name == "" || name[0] == '/') {
				if name == "" {
					if function == "panicAgain" {
						panicked = false // the frames of the first panic follow
						continue
					}
					if strings.Contains(function, "guardRun.") {
						ofRun, panicked = true, false // the host's, or SQLite's
						continue
					}
					// The package of the host panics with a text when the host uses it
					// wrongly.
					if !mistake {
						return panicOfHost, frame
					}
				}
				if ofRun {
					return panicOfHost, frame
				}
				return panicOfOrochi, frame
			}
			if strings.HasPrefix(pkg, "modernc.org/") {
				if strings.HasPrefix(function, "_modernc_seh_try.func") {
					// It raises a panic of what it called again, whose own frames follow.
					panicked = false
					continue
				}
				return panicOfSQLite, frame
			}
			if !strings.HasPrefix(pkg, "golang.org/x/") && !in_standard_library(pkg, plainModules()) {
				return panicOfHost, frame
			}
		}
	}
}

// function_package divides the name of a function in a runtime.Frame into the
// path of its package and the rest.
func function_package(name string) (pkg, function string) {
	if strings.HasPrefix(name, "type:") || strings.HasPrefix(name, "go:") {
		return "runtime", name // the compiler's own, as those that compare or hash values
	}
	last := strings.LastIndexByte(name, '/') + 1
	i := strings.IndexByte(name[last:], '.')
	if i < 0 {
		return name, ""
	}
	return name[:last+i], name[last+i+1:]
}

// in_standard_library reports whether pkg is the path of a package of Go's own
// library: the first element of the path is one of the library's, and none of the
// program's modules without a dot (plainModules) has it.
func in_standard_library(pkg string, modules []string) bool {
	pkg = strings.TrimSuffix(pkg, "_test")
	first, _, _ := strings.Cut(pkg, "/")
	if !strings.Contains(standardLibrary, " "+first+" ") {
		return false
	}
	for _, m := range modules {
		if pkg == m || strings.HasPrefix(pkg, m+"/") {
			return false
		}
	}
	return true
}

// standardLibrary are the first elements of the paths of the packages of Go's library,
// each between spaces. A program can be built without the list of its modules, so that
// the lack of a dot alone tells nothing.
const standardLibrary = " archive arena bufio bytes cmp compress container context crypto" +
	" database debug embed encoding errors expvar flag fmt go hash html image index internal" +
	" io iter log maps math mime net os path plugin reflect regexp runtime simd slices sort" +
	" strconv strings structs sync syscall testing text time unicode unique unsafe uuid" +
	" vendor weak "

// plainModules returns the paths of the program's modules whose first element has
// no dot.
var plainModules = sync.OnceValue(func() (paths []string) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return nil
	}
	for _, m := range append(info.Deps, &info.Main) {
		if first, _, _ := strings.Cut(m.Path, "/"); first != "" && !strings.Contains(first, ".") {
			paths = append(paths, m.Path)
		}
	}
	return paths
})

// run_thread calls f on a goroutine of orochi's own, one that neither the host
// nor Python code started, with ts, a thread state that f attaches and
// deletes. A fault of f ends the run, as one of a thread does, and the end of the
// run ends f.
func run_thread(ts *ThreadState, f func()) {
	if ts.interp.runtime.end.ch != nil {
		defer debug.SetPanicOnFault(debug.SetPanicOnFault(true))
		defer func() {
			// Also when f returned: it can have held the GIL when the run
			// ended (sqliteReleaseEnded).
			if _, r := PyThreadState_RunEnded(ts, recover()); r != nil {
				panic_again(r)
			}
		}()
		f()
		return
	}
	f()
}

// run_thread_gone ends the thread of ts, which its goroutine no longer runs,
// in a run that has ended: it drops the GIL that the thread holds.
func run_thread_gone(ts *ThreadState) {
	p := endParts{rt: ts.interp.runtime}
	p.do(func() { PyThreadState_EndGreenlets(ts) })
	thread := ts.thread
	if t := thread.attached; t != nil {
		p.do(func() {
			tstate_deactivate(t)
			tstate_set_detached(t, _Py_THREAD_DETACHED)
		})
	}
	p.do(func() { run_release_gils(ts) })
	p.do(func() { run_abandon_cancel(ts) })
	thread.gone.Store(true)
	// The databases of the run, whose locks other interpreters may wait for,
	// unless another thread is in SQLite.
	if sqliteEndRelease != nil {
		p.do(func() { sqliteEndRelease(ts.interp.runtime, ts) })
	}
	p.finish()
}

// run_release_gils releases the GIL that the thread of ts holds: after a panic between
// the two steps of _PyThreadState_Attach or of _PyThreadState_Detach too, when no
// thread state counts as attached.
func run_release_gils(ts *ThreadState) {
	rt := ts.interp.runtime
	var gils []*_gil_runtime_state
	with_head_lock(rt, func() {
		for interp := rt.interpreters.head; interp != nil; interp = interp.next {
			if gil := interp.ceval.gil; gil != nil {
				gils = append(gils, gil)
			}
		}
	})
	for _, gil := range gils {
		if t := gil.heldBy(ts.thread); t != nil {
			drop_gil_impl(t, gil)
		}
	}
}

// heldBy returns the thread state with which the calling thread has the GIL, or nil. It
// takes the mutex: take_gil locks the GIL a moment before it says who has it, and until
// then lastHolder is the thread that had it before. A thread that has the GIL is the
// only one that can release it, so the answer holds after the mutex is unlocked.
func (gil *_gil_runtime_state) heldBy(thread *runThread) *ThreadState {
	MUTEX_LOCK(&gil.mutex)
	defer MUTEX_UNLOCK(&gil.mutex)
	if t := gil.lastHolder.Load(); t != nil && t.thread == thread && gil.locked.Load() > 0 {
		return t
	}
	return nil
}

// run_abandon_cancel ends the cancellations of the thread of ts, whose goroutine
// has left the run (cancel_abandon): that of its Run, which a thread state of a
// subinterpreter that the thread was in can hold, and that of its end. A fault can
// have unwound the thread out of a call that they interrupt (cancel_block), and
// what the call used, a database for one, is closed next.
func run_abandon_cancel(ts *ThreadState) {
	var c *ThreadCancel
	run_threads(ts.interp.runtime, func(t *ThreadState) {
		if tc := t.cancelShared.Load(); tc != nil && tc.home == ts {
			c = tc
		}
	})
	if c != nil {
		c.abandon()
	}
	if c := ts.ending.Load(); c != nil {
		c.abandon()
	}
}

// run_threads calls f for every thread state of the run rt.
func run_threads(rt *_PyRuntimeState, f func(t *ThreadState)) {
	HEAD_LOCK(rt)
	defer HEAD_UNLOCK(rt)
	for interp := rt.interpreters.head; interp != nil; interp = interp.next {
		with_head_lock(interp, func() {
			for t := interp.threads.head; t != nil; t = t.next {
				f(t)
			}
		})
	}
}

// run_holds_gil reports whether a thread holds a GIL of the run rt.
func run_holds_gil(rt *_PyRuntimeState) bool {
	HEAD_LOCK(rt)
	defer HEAD_UNLOCK(rt)
	for interp := rt.interpreters.head; interp != nil; interp = interp.next {
		if gil := interp.ceval.gil; gil != nil && gil.locked.Load() > 0 {
			return true
		}
	}
	return false
}

// PyThreadState_HostReturn is called when a function of the host returned
// to ts. When the function recovered the panic of a fault that came while
// the thread had released the GIL, or that of the end of the run, ts is
// without the GIL: PyThreadState_HostReturn ends the run, and the thread.
func PyThreadState_HostReturn(ts *ThreadState) {
	rt := ts.interp.runtime
	if rt.end.ch == nil || _PyThreadState_IsAttached(ts) && !rt.end.ended.Load() {
		return
	}
	run_end(rt)
	_PyThreadState_HangThread(ts)
}

// PyThreadState_ExitEnded ends the thread of ts if its run has ended.
func PyThreadState_ExitEnded(ts *ThreadState) {
	if run_has_ended(ts) {
		_PyThreadState_HangThread(ts)
	}
}

// PyThreadState_HostUse is called when a function of the host uses ts without
// the GIL. If it recovered the panic of the end of the run, or that of a fault
// that came while the thread had released the GIL, the run and the thread end
// there, as in PyThreadState_HostReturn. It returns if the function has
// released the GIL itself, or uses ts on another goroutine, whose
// debug.SetPanicOnFault is not set: both are mistakes of the host.
func PyThreadState_HostUse(ts *ThreadState) {
	if !run_has_ended(ts) {
		if ts.interp.runtime.end.ch == nil || ts.thread.released {
			return
		}
		set := debug.SetPanicOnFault(true)
		debug.SetPanicOnFault(set)
		if !set {
			return
		}
	}
	PyThreadState_HostReturn(ts)
}

// PyThreadState_HostRelease is PyEval_SaveThread for the host.
func PyThreadState_HostRelease(ts *ThreadState) {
	PyEval_SaveThread(ts)
	ts.thread.released = true
	if ts.interp.runtime.end.ch != nil {
		// The host's code has its own setting, also for a Run in it (EnterRun).
		debug.SetPanicOnFault(ts.thread.panicOnFault)
	}
}

// PyThreadState_HostAcquire is PyEval_RestoreThread after
// PyThreadState_HostRelease. unwinding is set in a deferred call that a panic
// of the host's Go code, or runtime.Goexit, runs. If the run has ended,
// PyThreadState_HostAcquire then returns without the GIL, and the panic goes
// on.
func PyThreadState_HostAcquire(ts *ThreadState, unwinding bool) {
	thread := ts.thread
	thread.released = false
	if ts.interp.runtime.end.ch != nil {
		debug.SetPanicOnFault(true)
	}
	if unwinding {
		thread.unwinding = true
		defer func() {
			thread.unwinding = false
			if r := recover(); r != nil {
				if _, exit := r.(runExit); !exit {
					panic(r)
				}
			}
		}()
	}
	PyEval_RestoreThread(ts)
}

// restore_or is PyEval_RestoreThread for a thread that has something that
// nobody else knows of, as a descriptor that it has just opened: when the
// thread ends there, with its run or in the finalization of its interpreter,
// it calls undo.
func restore_or(ts *ThreadState, undo func()) {
	attached := false
	defer func() {
		if !attached {
			undo()
		}
	}()
	PyEval_RestoreThread(ts)
	attached = true
}

// leftOpen are the files and the sockets that the normal end of an interpreter
// leaves open, as a thread that ends with it is in a call of one of them (see
// finalizationOrder). A process that ends closes them; in a program that goes on,
// the last of the threads does.
type leftOpen struct {
	mu      sync.Mutex
	threads int // the threads of Python code that have not ended
	objects []*Object
	interp  *Interpreter // set by take
}

func (l *leftOpen) threadStarts() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.threads++
}

// threadEnded is called at the very end of the thread of ts, however it ends.
func (l *leftOpen) threadEnded(ts *ThreadState) {
	rt := ts.interp.runtime
	p := endParts{rt: rt}
	with_lock(&l.mu, func() {
		l.threads--
		l.close(&p)
	})
	if c := ts.ending.Load(); c != nil {
		p.do(c.abandon) // what the thread was in when Go code of the host ended the goroutine
	}
	if sqliteThreadLeaves != nil && ts.state.Load() == _Py_THREAD_SHUTTING_DOWN {
		p.do(func() { sqliteThreadLeaves(ts) })
	}
	ts.thread.gone.Store(true)
	if rt.end.finalized.Load() && sqliteEndRelease != nil {
		p.do(func() { sqliteEndRelease(rt, ts) })
	}
	p.finish()
}

// run_finalized is called when the finalization of the main interpreter of ts is
// over. It closes the databases of _sqlite3 that are still open, those that the
// threads that end with the interpreter use: their locks are the process's, and
// would keep the host and its other interpreters from the files for good. What was
// not committed is rolled back. It waits for the threads for a moment, as the end
// has woken and interrupted them; the last of those that take longer, in a function
// of the host for one, closes the databases then.
func run_finalized(ts *ThreadState) {
	rt := ts.interp.runtime
	if rt.end.ch == nil || sqliteEndRelease == nil {
		return // the process ends
	}
	run_keep_files(ts.interp)
	rt.end.finalized.Store(true)
	open := false
	with_lock(&rt.end.mu, func() { open = len(rt.end.databases) != 0 || rt.end.closes != 0 })
	for wait := time.Duration(0); !sqliteEndRelease(rt, ts) && open && wait < finalizedWait; wait += time.Millisecond {
		time.Sleep(time.Millisecond)
	}
}

// finalizedWait is how long run_finalized waits for the threads.
const finalizedWait = 100 * time.Millisecond

// run_keep_files lets the threads of the run of interp that are still in SQLite use
// the files of its sandbox when the host has released the sandbox: the last of
// them rolls back what was not committed, which removes the journal. sqliteEndRelease,
// which the caller calls next, calls run_unkeep_files when no thread is in SQLite.
func run_keep_files(interp *Interpreter) {
	sb, e := interp.sandbox, &interp.runtime.end
	if sb == nil {
		return
	}
	with_lock(&e.mu, func() {
		if e.keeps == nil && sb.files.keep() {
			e.keeps = sb
		}
	})
}

func run_unkeep_files(rt *_PyRuntimeState) {
	var sb *Sandbox
	with_lock(&rt.end.mu, func() { sb, rt.end.keeps = rt.end.keeps, nil })
	if sb != nil {
		sb.files.unkeep()
	}
}

// take takes what the finalization of interp, which is at its end, has left. A
// sandbox closes the descriptors of its code itself.
func (l *leftOpen) take(interp *Interpreter) {
	if interp.sandbox != nil {
		return
	}
	p := endParts{rt: interp.runtime}
	defer p.finish()
	var left []*Object
	p.do(func() { left = interp.fin.left(interp) })
	l.mu.Lock()
	defer l.mu.Unlock()
	registry := interp.fin.registry
	for i := range registry {
		if o := registry[i].wp.Value(); o != nil && run_has_descriptor(Value{O: o}) {
			l.objects = append(l.objects, o)
		}
	}
	for _, o := range left {
		if run_has_descriptor(Value{O: o}) {
			l.objects = append(l.objects, o)
		}
	}
	l.interp = interp
	l.close(&p)
}

// close closes the descriptors when no thread is left, each as a part of p. The caller
// holds l.mu.
func (l *leftOpen) close(p *endParts) {
	if l.threads != 0 || len(l.objects) == 0 {
		return
	}
	ts := &ThreadState{interp: l.interp}
	objects := l.objects
	l.objects = nil
	for _, o := range objects {
		p.do(func() { run_close_descriptor(ts, Value{O: o}) })
	}
}

// PyRuntime_Abandon ends the run of ts, the main thread state of its main
// interpreter, which the calling goroutine no longer runs, as a memory fault
// does, and gives back what it has of the process: for a start that failed
// and a finalization that did not come to its end. No Python code runs any
// more. The host asks for no other fault.
func PyRuntime_Abandon(ts *ThreadState) {
	ts.interp.runtime.end.over.Store(true)
	p := endParts{rt: ts.interp.runtime}
	p.do(func() { run_end(ts.interp.runtime) })
	p.do(func() { run_thread_gone(ts) })
	p.do(func() { PyRuntime_CloseEnded(ts) })
	p.finish()
}

// PyRuntime_GiveUp is PyRuntime_Abandon for the run of config, whose start failed,
// perhaps before it had a thread state or an interpreter.
func PyRuntime_GiveUp(config *PyConfig) {
	rt := config.runtime
	if rt == nil {
		return
	}
	if ts := rt.mainTstate; ts != nil {
		PyRuntime_Abandon(ts)
		return
	}
	rt.end.over.Store(true)
	p := endParts{rt: rt}
	p.do(func() { run_end(rt) })
	for _, interp := range interps_of_ended_run(rt) {
		p.do(func() { interp_ends(interpreterWeakPointer(interp)) })
	}
	p.finish()
}

// PyRuntime_CloseEnded gives back what the ended run of ts, the main thread
// state of its main interpreter, has of the process. It runs no Python
// code. A thread of the run that is still in Go code that it does not
// interrupt keeps the descriptors that it uses until it is done.
func PyRuntime_CloseEnded(ts *ThreadState) {
	rt := ts.interp.runtime
	closed := false
	with_lock(&rt.end.mu, func() { closed, rt.end.closed = rt.end.closed, true })
	if closed {
		return
	}
	defer debug.SetPanicOnFault(debug.SetPanicOnFault(true))
	p := &endParts{rt: rt}
	p.do(func() { PyThreadState_EndGreenlets(ts) })
	var interps []*Interpreter
	p.do(func() { interps = interps_of_ended_run(rt) })
	for _, interp := range interps {
		p.do(func() { interp_ends(interpreterWeakPointer(interp)) })
		if interp.ceval.gil == nil || interp.deleting {
			// Its thread has ended before it had a GIL, or when it had none any
			// more: it has no objects.
			continue
		}
		p.do(func() { run_close_interp(p, ts, interp) })
	}
	if sqliteEndRelease != nil {
		// The threads that are in SQLite end soon: the end of the run has
		// interrupted them.
		p.do(func() { run_keep_files(ts.interp) })
		p.do(func() {
			for wait := time.Duration(0); !sqliteEndRelease(rt, ts) && wait < time.Second; wait += time.Millisecond {
				time.Sleep(time.Millisecond)
			}
		})
	}
	// The last use of a sandbox closes the descriptors of the code: that of
	// the main interpreter is the host's (Interpreter.Close).
	for _, interp := range interps {
		if interp.sandboxRetained {
			interp.sandboxRetained = false
			p.do(interp.sandbox.Release)
		}
	}
	p.do(func() { call_ll_exitfuncs(rt) })
	for len(rt.atexitCallbacks) != 0 { // those after one that failed
		p.do(func() { call_ll_exitfuncs(rt) })
	}
	p.finish()
}

// run_close_interp is the part of PyRuntime_CloseEnded for interp, which has a GIL.
func run_close_interp(p *endParts, ts *ThreadState, interp *Interpreter) {
	t := ts
	if interp != ts.interp {
		if t = _PyThreadState_New(interp, _PyThreadState_WHENCE_FINI); t == nil {
			return
		}
		_PyThreadState_BindTo(t, ts)
	}
	// t takes the GIL that the other threads of the run no longer take:
	// what follows reads objects that the last of them may still use. One that
	// no cancellation reaches can be in a builtin that runs for long, which gives
	// the GIL up only to a thread that insists on it.
	insists := t.insistsOnGIL
	t.closesEnded, t.insistsOnGIL = true, true
	defer func() { t.closesEnded, t.insistsOnGIL = false, insists }()
	_PyThreadState_Attach(t)
	defer _PyThreadState_Detach(t)
	p.do(func() { hostasync_fini(interp) })
	p.do(func() { idle_end(t) })
	p.do(func() { run_release_objects(p, t) })
	p.do(func() { dbm_fini(t) })
	if interp == ts.interp {
		p.do(func() { _PySignal_Fini(t) })
		p.do(func() { _PyFaulthandler_Fini(interp) })
	}
}

// run_release_objects closes the descriptors of the files and the sockets
// of the interpreter of ts, which has ended, and lets Go free its objects. It
// takes the finalizers of Go off them: no thread will run what they queue, and
// Go never frees a cycle that contains one. And it empties the modules, as a
// normal end does (finalize_modules), since a cleanup of Go can refer to an
// object (that of a TLS connection to its context), and that by its class or
// a function to the globals of a module, and so to everything. What it does for an
// object is a part of p.
func run_release_objects(p *endParts, ts *ThreadState) {
	fs := &ts.interp.fin
	var left []*Object
	p.do(func() { left = fs.left(ts.interp) })
	with_lock(&fs.mu, func() {
		fs.batch, fs.queue, fs.holes = nil, nil, 0
		fs.nqueued.Store(0)
		fs.queuedHolders.Store(0)
	})
	for _, o := range left {
		p.do(func() { run_close_descriptor(ts, Value{O: o}) })
	}
	for i := range fs.registry {
		e := &fs.registry[i]
		o := e.wp.Value()
		if o == nil {
			continue
		}
		if e.goFinalizer || o.ObType == &PyGen_Type || o.ObType == &PyCoro_Type {
			runtime.SetFinalizer(o, nil)
			e.goFinalizer = false
		}
		p.do(func() { run_close_descriptor(ts, Value{O: o}) })
	}
	fs.registry, fs.holders = nil, nil
	// The coroutines of tasks that wait (settleCoroutines).
	p.do(func() {
		fs.forTaskLists(ts, func(head *asyncioTaskNode) {
			for node := head.next; node != nil && node != head; node = node.next {
				o := node.object()
				if o == nil {
					continue
				}
				for coro := castTask(objectValue(o)).TaskCoro.value(); !coro.IsNULL() && (PyCoro_CheckExact(coro) || PyGen_CheckExact(coro)); {
					runtime.SetFinalizer(coro.O, nil)
					coro = _PyGen_yf(_PyGen_CAST(coro))
				}
			}
		})
	})
	modules := ts.interp.modules
	if modules == nil {
		return
	}
	var dicts []Value
	p.do(func() {
		var pos int
		var name, m Value
		for PyDict_Next(modules.value(), &pos, &name, &m) {
			if PyModule_Check(m) && asModule(m).mdDict != nil {
				dicts = append(dicts, asModule(m).mdDict.value())
			}
		}
	})
	for _, d := range append(dicts, modules.value()) {
		p.do(func() { PyDict_Clear(d) })
	}
}
