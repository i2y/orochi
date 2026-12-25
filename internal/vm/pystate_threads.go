// Translates the thread states of Python/pystate.c of CPython 3.15.3 (their
// list in the interpreter, their life, attaching and detaching them,
// asynchronous exceptions and the reports of sys._current_frames and
// sys._current_exceptions), with the threads of Python/thread.c and
// Python/thread_pthread.h (starting, joining and identifying them, their
// stack size, the timeouts of waits) and the constants of
// Include/internal/pycore_pystate.h, Include/cpython/pystate.h,
// Include/cpython/pythread.h and Include/internal/pycore_pythread.h.
//
// orochi: how this differs from CPython:
//   - A thread is a goroutine. PyThread_start_joinable_thread starts one;
//     the goroutine that runs a program (Py_BytesMain) or an embedder's
//     code is a thread too.
//   - A goroutine has no identifier that Go code can ask for, and there is
//     no thread-local storage. So a thread's identifier
//     (PyThread_get_thread_ident, which identifies a thread in CPython's
//     pthread_self() terms) comes from a process-wide counter: a thread that
//     PyThread_start_joinable_thread starts gets one there, which its thread
//     state takes when it is bound (thread_run in threadmodule.go gives it
//     to the thread state); any other thread state gets a new one when it is
//     bound, its thread being one that orochi did not start. Identifiers
//     are never reused. The native identifier (PyThread_get_thread_native_id,
//     the kernel's thread id in CPython) is made of the process's id and the
//     identifier (native_thread_id), as a goroutine has no kernel thread of
//     its own: it tells the thread from those of other processes too, as the
//     kernel's does. PyThread_get_thread_ident and
//     PyThread_get_thread_native_id take the thread state the caller runs
//     and return its thread's identifiers.
//   - There is no current thread state (CPython's _Py_tss_tstate and the
//     GIL state API's thread-specific storage): functions take the thread
//     state they act for, and _PyThreadState_Swap and PyThreadState_Swap
//     the one that the caller runs. PyThreadState_Get,
//     PyThreadState_GetUnchecked, PyThreadState_DeleteCurrent and the
//     PyGILState functions are left out, and bound_gilstate stays unset.
//   - The list of an interpreter's thread states is locked by a mutex of
//     the interpreter, and the list of the interpreters of a runtime by a
//     mutex of the runtime: HEAD_LOCK(interp) and HEAD_LOCK(runtime), where
//     CPython's HEAD_LOCK always locks _PyRuntime.interpreters.mutex. So the
//     interpreters of a run that have their own GIL do not wait for each
//     other to start and end threads.
//   - A thread state that a thread makes to run another interpreter (in
//     new_interpreter, finalize_subinterpreters, resolve_final_tstate and
//     _PyInterpreterState_IDDecref) is bound to the thread of a thread
//     state of the caller, whose identifier it takes
//     (_PyThreadState_BindTo, _PyThreadState_NewBoundTo), as CPython's is
//     bound to the current OS thread. So the main thread of a run
//     (_Py_IsMainThread) is the main thread in the subinterpreters it runs
//     too, where, as in CPython, it does not handle signals
//     (_Py_ThreadCanHandleSignals).
//   - Memory: thread states have no reference count (decref_threadstate),
//     no preallocated initial thread state and nothing to free
//     (free_threadstate): Go's collector frees them. Mimalloc, QSBR, biased
//     reference counting and the stop-the-world requests of the
//     free-threaded build, critical sections and the C stack limits
//     (_Py_InitializeRecursionLimits) are left out.
//   - PyThread_hang_thread ends the goroutine with runtime.Goexit, which
//     runs its deferred calls (the unwinding whose lack in C made CPython
//     hang the thread rather than exit it): a goroutine blocked forever
//     would be kept with all it references for the life of the process.
//   - Goroutine stacks grow: the stack size that _thread.stack_size sets is
//     checked as pthread_attr_setstacksize checks it, recorded and returned,
//     but threads start with Go's stacks.

package vm

import (
	"math"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
)

/* --- Include/cpython/pythread.h and Include/pythread.h ---------------- */

// PyThread_ident_t is the identifier of a thread (an unsigned long long).
type PyThread_ident_t = uint64

// PyThread_handle_t is the handle of a thread that
// PyThread_start_joinable_thread started, to join or detach it.
// orochi: CPython's is a pthread_t; here it is the goroutine's record.
type PyThread_handle_t = *pythread

// PY_FORMAT_THREAD_IDENT_T and Py_PARSE_THREAD_IDENT_T are the format of a
// PyThread_ident_t for PyUnicode_FromFormat and the PyArg_Parse* format
// unit of one (Include/internal/pycore_pythread.h).
const (
	PY_FORMAT_THREAD_IDENT_T = "llu"
	Py_PARSE_THREAD_IDENT_T  = "K"
)

const PYTHREAD_INVALID_THREAD_ID = ^uint64(0) // ((unsigned long)-1)

// PY_TIMEOUT_T is the type of a timeout in microseconds.
type PY_TIMEOUT_T = int64

// PY_TIMEOUT_MAX is the highest usable value (in microseconds) of PY_TIMEOUT_T
// type.
// orochi: the value of _POSIX_THREADS (Python/thread.c) on every platform:
// the timed waits (lock.go, ceval_gil.go) convert microseconds to
// nanoseconds, as PyThread_acquire_lock_timed() does.
const PY_TIMEOUT_MAX = math.MaxInt64 / 1000 // (LLONG_MAX / 1000)

// PyThread_UNSET_TIMEOUT is the timeout of a wait without one
// (Include/internal/pycore_pythread.h).
const PyThread_UNSET_TIMEOUT = PyTime_t(-1 * 1000 * 1000 * 1000)

/* --- Include/cpython/pystate.h and Include/internal/pycore_pystate.h -- */

// The values of ThreadState.whence.
const (
	_PyThreadState_WHENCE_NOTSET    = -1
	_PyThreadState_WHENCE_UNKNOWN   = 0
	_PyThreadState_WHENCE_INIT      = 1
	_PyThreadState_WHENCE_FINI      = 2
	_PyThreadState_WHENCE_THREADING = 3
	_PyThreadState_WHENCE_C_API     = 4
	_PyThreadState_WHENCE_EXEC      = 5

	_PyThreadState_WHENCE_THREADING_DAEMON = 6
)

// Values for PyThreadState.state. A thread must be in the "attached" state
// before calling most Python APIs. If the GIL is enabled, then "attached"
// implies that the thread holds the GIL and "detached" implies that the
// thread does not hold the GIL (or is in the process of releasing it). In
// `--disable-gil` builds, multiple threads may be "attached" to the same
// interpreter at the same time. Only the "bound" thread may perform the
// transitions between "attached" and "detached" on its own PyThreadState.
//
// The "suspended" state is used to implement stop-the-world pauses, such as
// for cyclic garbage collection. It is only used in `--disable-gil` builds.
// The "suspended" state is similar to the "detached" state in that in both
// states the thread is not allowed to call most Python APIs. However, unlike
// the "detached" state, a thread may not transition itself out from the
// "suspended" state. Only the thread performing a stop-the-world pause may
// transition a thread from the "suspended" state back to the "detached" state.
//
// The "shutting down" state is used when the interpreter is being finalized.
// Threads in this state can't do anything other than block the OS thread.
// (See _PyThreadState_HangThread).
//
// State transition diagram:
//
//	         (bound thread)        (stop-the-world thread)
//	[attached]       <->       [detached]       <->       [suspended]
//	  |                                                        ^
//	  +---------------------------->---------------------------+
//	                        (bound thread)
//
// The (bound thread) and (stop-the-world thread) labels indicate which thread
// is allowed to perform the transition.
const (
	_Py_THREAD_DETACHED      = 0
	_Py_THREAD_ATTACHED      = 1
	_Py_THREAD_SUSPENDED     = 2
	_Py_THREAD_SHUTTING_DOWN = 3
)

// _PyThreadState_IsAttached reports whether tstate is attached (holds the
// GIL).
func _PyThreadState_IsAttached(tstate *ThreadState) bool {
	return (tstate.state.Load() == _Py_THREAD_ATTACHED)
}

// PyThreadState_IsAttached is the embedding API's form of
// _PyThreadState_IsAttached.
func PyThreadState_IsAttached(tstate *ThreadState) bool {
	return _PyThreadState_IsAttached(tstate)
}

// _PyThreadState_status is CPython's _status bit fields of a thread state.
type _PyThreadState_status struct {
	/* Has been initialized to a safe state.

	   In order to be effective, this must be set to 0 during or right
	   after allocation. */
	initialized bool

	/* Has been bound to an OS thread. */
	bound bool
	/* Has been unbound from its OS thread. */
	unbound bool
	/* Has been bound aa current for the GILState API. */
	boundGilstate bool
	/* Currently in use (maybe holds the GIL). */
	active bool

	/* various stages of finalization */
	finalizing bool
	cleared    bool
	finalized  bool
}

// pythreads holds the thread states of an interpreter: CPython's
// interp->threads (whose main field is Interpreter.threadsMain), with the
// mutex of the list (see the top of the file).
type pythreads struct {
	// mutex locks the list (HEAD_LOCK; see the top of the file).
	mutex sync.Mutex

	nextUniqueId uint64
	/* The linked list of threads, newest first. */
	head *ThreadState
	/* Used in Modules/_threadmodule.c. */
	count atomic.Int64
	/* Support for runtime thread stack size tuning.
	   A value of 0 means using the platform's default stack size
	   or the size specified by the THREAD_STACK_SIZE macro. */
	/* Used in Python/thread.c. */
	stacksize uintptr
}

// headLocked is a list that HEAD_LOCK locks: the interpreters of a runtime
// (*_PyRuntimeState) or the thread states of an interpreter
// (*Interpreter). orochi: see the top of the file.
type headLocked interface{ headMutex() *sync.Mutex }

func (runtime *_PyRuntimeState) headMutex() *sync.Mutex { return &runtime.interpreters.mutex }

func (interp *Interpreter) headMutex() *sync.Mutex { return &interp.threads.mutex }

// HEAD_LOCK locks the list of x: the interpreters of a runtime or the
// thread states of an interpreter.
func HEAD_LOCK(x headLocked) { x.headMutex().Lock() }

// HEAD_UNLOCK unlocks the list of x.
//
// orochi: a deferred call does it, right after HEAD_LOCK, or with_head_lock: a
// panic in between ends the run, not the process, and the end of the run takes the
// locks (runtime_end.go).
func HEAD_UNLOCK(x headLocked) { x.headMutex().Unlock() }

// with_head_lock calls f with the list of x locked, for a part of a function.
func with_head_lock(x headLocked, f func()) {
	HEAD_LOCK(x)
	defer HEAD_UNLOCK(x)
	f()
}

// with_head_trylock is with_head_lock when nobody has the lock. Otherwise it returns
// false and does not call f.
func with_head_trylock(x headLocked, f func()) bool {
	if !x.headMutex().TryLock() {
		return false
	}
	defer HEAD_UNLOCK(x)
	f()
	return true
}

/* --- Python/thread.c and Python/thread_pthread.h ---------------------- */

// threadIdents numbers the threads (see the top of the file).
var threadIdents atomic.Uint64

// newThreadIdent returns the identifier of a new thread.
func newThreadIdent() PyThread_ident_t { return threadIdents.Add(1) }

// native_thread_id returns the native identifier of the thread whose
// identifier is ident. The process's first thread has the process's id, as
// on linux, and the others numbers that no process has.
func native_thread_id(ident PyThread_ident_t) PyThread_ident_t {
	pid := PyThread_ident_t(os.Getpid())
	if ident == 1 {
		return pid
	}
	return pid<<32 + ident
}

// PyThread_init_thread initializes the thread library. orochi: there is
// nothing to initialize.
func PyThread_init_thread() {}

// pythread is a thread that PyThread_start_joinable_thread started.
type pythread struct {
	ident PyThread_ident_t
	// done is closed when the thread ends.
	done chan struct{}
}

/*
bpo-33015: pythread_callback struct and pythread_wrapper() cast

	"void func(void *)" to "void* func(void *)": always return NULL.

	PyThread_start_new_thread() uses "void func(void *)" type, whereas
	pthread_create() requires a void* return value.
*/
type pythread_callback struct {
	fn  func(arg any)
	arg any
}

func pythread_wrapper(th *pythread, callback pythread_callback) {
	// orochi: the end of the goroutine, however it ends (runtime.Goexit
	// included), lets PyThread_join_thread return.
	defer close(th.done)

	callback.fn(callback.arg)
}

func do_start_joinable_thread(fn func(arg any), arg any, out_id *PyThread_handle_t) int {
	// orochi: the stack size (interp->threads.stacksize) is not applied:
	// goroutine stacks grow (see the top of the file).
	th := &pythread{ident: newThreadIdent(), done: make(chan struct{})}
	callback := pythread_callback{fn: fn, arg: arg}
	go pythread_wrapper(th, callback)
	*out_id = th
	return 0
}

// PyThread_start_joinable_thread starts a thread that calls fn(arg), and
// stores its identifier in *ident and its handle in *handle. It returns 0,
// or -1 if the thread cannot be started.
func PyThread_start_joinable_thread(fn func(arg any), arg any, ident *PyThread_ident_t, handle *PyThread_handle_t) int {
	var th *pythread
	if do_start_joinable_thread(fn, arg, &th) != 0 {
		return -1
	}
	*ident = th.ident
	*handle = th
	return 0
}

// PyThread_start_new_thread starts a thread that calls fn(arg) and that is
// not joined, and returns its identifier, or PYTHREAD_INVALID_THREAD_ID.
func PyThread_start_new_thread(fn func(arg any), arg any) uint64 {
	var th *pythread
	if do_start_joinable_thread(fn, arg, &th) != 0 {
		return PYTHREAD_INVALID_THREAD_ID
	}
	PyThread_detach_thread(th)
	return th.ident
}

// PyThread_join_thread waits until the thread of th ends, and returns 0.
func PyThread_join_thread(th PyThread_handle_t) int {
	<-th.done
	return 0
}

// PyThread_detach_thread lets the thread of th end without being joined.
// orochi: a goroutine needs nothing to be detached.
func PyThread_detach_thread(th PyThread_handle_t) int {
	return 0
}

// PyThread_get_thread_ident_ex returns the identifier of the thread that
// runs tstate. orochi: see the top of the file.
func PyThread_get_thread_ident_ex(tstate *ThreadState) PyThread_ident_t {
	return tstate.threadId
}

// PyThread_get_thread_ident returns the identifier of the thread that runs
// tstate.
func PyThread_get_thread_ident(tstate *ThreadState) uint64 {
	return PyThread_get_thread_ident_ex(tstate)
}

// PyThread_get_thread_native_id returns the native identifier of the
// thread that runs tstate. orochi: see the top of the file.
func PyThread_get_thread_native_id(tstate *ThreadState) uint64 {
	return tstate.nativeThreadId
}

// PyThread_exit_thread ends the calling thread.
func PyThread_exit_thread() {
	runtime.Goexit()
}

// PyThread_hang_thread stops the calling thread for good. orochi: it ends
// the goroutine (see the top of the file).
func PyThread_hang_thread() {
	runtime.Goexit()
}

// pythreadName is the name of a thread, which the kernel keeps for an OS
// thread in CPython (pthread_setname_np, pthread_getname_np) and orochi
// for the goroutine that is the thread (see the top of threadmodule.go).
// Other threads read it (faulthandler's dumps).
type pythreadName struct {
	name atomic.Pointer[string]
}

// get returns the name, "" for none (n may be nil: a thread state that
// new_threadstate did not make).
func (n *pythreadName) get() string {
	if n == nil {
		return ""
	}
	if p := n.name.Load(); p != nil {
		return *p
	}
	return ""
}

// set gives the thread the name s.
func (n *pythreadName) set(s string) {
	n.name.Store(&s)
}

/* return the current thread stack size */
func PyThread_get_stacksize(tstate *ThreadState) uintptr {
	return tstate.interp.threads.stacksize
}

/*
Only platforms defining a THREAD_SET_STACKSIZE() macro

	in thread_<platform>.h support changing the stack size.
	Return 0 if stack size is valid,
	   -1 if stack size value is invalid,
	   -2 if setting stack size is not supported.
*/
func PyThread_set_stacksize(tstate *ThreadState, size uintptr) int {
	return _pythread_pthread_set_stacksize(tstate, size)
}

// PyThread_ParseTimeoutArg parses the timeout argument arg of a blocking
// (blocking != 0) or non-blocking call into *timeout_p, in the units of
// PyTime_t: PyThread_UNSET_TIMEOUT for none. It returns 0, or -1 with an
// exception set.
func PyThread_ParseTimeoutArg(ts *ThreadState, arg Value, blocking int, timeout_p *PyTime_t) int {
	if arg.IsNULL() || Is(arg, Py_None) {
		if blocking != 0 {
			*timeout_p = PyThread_UNSET_TIMEOUT
		} else {
			*timeout_p = 0
		}
		return 0
	}
	if blocking == 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"can't specify a timeout for a non-blocking call")
		return -1
	}

	var timeout PyTime_t
	if _PyTime_FromSecondsObject(ts, &timeout, arg, _PyTime_ROUND_TIMEOUT) < 0 {
		return -1
	}
	if timeout < 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"timeout value must be a non-negative number")
		return -1
	}

	if _PyTime_AsMicroseconds(timeout,
		_PyTime_ROUND_TIMEOUT) > PY_TIMEOUT_MAX {
		PyErr_SetString(ts, PyExc_OverflowError,
			"timeout value is too large")
		return -1
	}
	*timeout_p = timeout
	return 0
}

const THREAD_STACK_MIN = 0x8000 /* 32 KiB */

// PTHREAD_STACK_MIN is the least stack size of a thread of the C library
// (its <limits.h>): glibc's is 128 KiB on arm64.
var PTHREAD_STACK_MIN uintptr = func() uintptr {
	if runtime.GOOS == "linux" && runtime.GOARCH == "arm64" {
		return 131072
	}
	return 16384
}()

/* set the thread stack size.
 * Return 0 if size is valid, -1 if size is invalid,
 * -2 if setting stack size is not supported.
 */
func _pythread_pthread_set_stacksize(tstate *ThreadState, size uintptr) int {
	/* set to default */
	if size == 0 {
		tstate.interp.threads.stacksize = 0
		return 0
	}

	var tss_min uintptr
	if PTHREAD_STACK_MIN > THREAD_STACK_MIN {
		tss_min = PTHREAD_STACK_MIN
	} else {
		tss_min = THREAD_STACK_MIN
	}
	if size >= tss_min {
		/* validate stack size by setting thread attribute */
		// orochi: pthread_attr_setstacksize's check: macOS's takes only
		// multiples of the page size (4 KiB), glibc's any size from
		// PTHREAD_STACK_MIN.
		if runtime.GOOS != "darwin" || size&4095 == 0 {
			tstate.interp.threads.stacksize = size
			return 0
		}
	}
	return -1
}

/* --- Python/pystate.c ------------------------------------------------- */

/********************************/
/* the per-thread runtime state */
/********************************/

func tstate_is_alive(tstate *ThreadState) bool {
	return tstate.status.initialized &&
		!tstate.status.finalized &&
		!tstate.status.cleared &&
		!tstate.status.finalizing
}

func tstate_is_bound(tstate *ThreadState) bool {
	return tstate.status.bound && !tstate.status.unbound
}

func bind_tstate(tstate *ThreadState) {
	// Currently we don't necessarily store the thread state
	// in thread-local storage (e.g. per-interpreter).

	// orochi: a goroutine has no identifier to ask for: a thread state
	// comes with its thread's identifier when PyThread_start_joinable_thread
	// started the thread, else it gets a new one (see the top of the file).
	if tstate.threadId == 0 {
		tstate.threadId = newThreadIdent()
	}
	// PY_HAVE_THREAD_NATIVE_ID
	tstate.nativeThreadId = native_thread_id(tstate.threadId)

	// orochi: no mimalloc state (tstate_mimalloc_bind).

	tstate.status.bound = true
}

func unbind_tstate(tstate *ThreadState) {
	// We leave thread_id and native_thread_id alone
	// since they can be useful for debugging.
	// Check the `_status` field to know if these values
	// are still valid.

	// We leave tstate->_status.bound set to 1
	// to indicate it was previously bound.
	tstate.status.unbound = true
}

//----------
// lifecycle
//----------

/*
Get the thread state to a minimal consistent state.

	Further init happens in pylifecycle.c before it can be used.
	All fields not initialized here are expected to be zeroed out,
	e.g. by PyMem_RawCalloc() or memset(), or otherwise pre-initialized.
	The interpreter state is not manipulated.  Instead it is assumed that
	the thread is getting added to the interpreter.
*/
func init_threadstate(tstate *ThreadState, interp *Interpreter, id uint64, whence int) {
	if tstate.status.initialized {
		Py_FatalError("thread state already initialized")
	}

	tstate.interp = interp
	// A thread created while monitoring is on starts with its flag, as
	// CPython's new thread states start from ceval.instrumentation_version.
	tstate.setMonitoringActive(interp.monitoring.active)

	// next/prev are set in add_threadstate().

	tstate.whence = whence

	tstate.id = id

	// orochi: _PyThreadState_INIT's .context_ver = 1, which C's
	// reset_threadstate copies into every new thread state.
	tstate.contextState.contextVer = 1

	// thread_id and native_thread_id are set in bind_tstate().

	// orochi: the interpreter's recursion limit is the limit of each of
	// its thread states (Py_SetRecursionLimit), and the count of the calls
	// of Go code that recurse is orochi's (CPython checks the C stack).
	tstate.pyRecursionRemaining = interp.recursionLimit
	tstate.cRecursionRemaining = defaultCRecursionLimit
	tstate.excInfo = &tstate.excState

	asyncioLListInit(&tstate.asyncioTasksHead)

	tstate.currentFrame = nil
	tstate.whatEvent = -1
	tstate.datastack = nil
	tstate.spareChunk = nil

	// orochi: no stop-the-world to start suspended in (see the top of the
	// file).

	tstate.status.initialized = true
}

func add_threadstate(interp *Interpreter, tstate *ThreadState, next *ThreadState) {
	if next != nil {
		next.prev = tstate
	}
	tstate.next = next
	interp.threads.head = tstate
}

func new_threadstate(interp *Interpreter, whence int) *ThreadState {
	// Allocate the thread state.
	tstate := &ThreadState{}
	// orochi: the name of its thread, until it is bound to the thread of
	// another thread state (_PyThreadState_NewBoundTo).
	tstate.threadName = new(pythreadName)
	tstate.thread = &tstate.ownThread // orochi: likewise (runtime_end.go)

	/* We serialize concurrent creation to protect global state. */
	with_head_lock(interp, func() {

		// Initialize the new thread state.
		interp.threads.nextUniqueId += 1
		id := interp.threads.nextUniqueId
		init_threadstate(tstate, interp, id, whence)

		// Add the new thread state to the interpreter.
		old_head := interp.threads.head
		add_threadstate(interp, tstate, old_head)

	})

	return tstate
}

// PyThreadState_New returns a new thread state of interp, bound to the
// calling thread (see the top of the file for its identifier).
func PyThreadState_New(interp *Interpreter) *ThreadState {
	return _PyThreadState_NewBound(interp, _PyThreadState_WHENCE_UNKNOWN)
}

func _PyThreadState_NewBound(interp *Interpreter, whence int) *ThreadState {
	return _PyThreadState_NewBoundTo(interp, whence, nil)
}

// tstate_share_stack gives tstate, which will run on the thread of thread,
// what is left there of the count of recursing native calls
// (_Py_EnterRecursiveCallTstate). CPython compares the stack pointer with the
// limits of the stack, which are the thread's. A count of its own for each
// interpreter that runs inside another one would overflow Go's stack, which
// ends the process.
func tstate_share_stack(tstate, thread *ThreadState) {
	tstate.cRecursionRemaining = min(tstate.cRecursionRemaining, thread.cRecursionRemaining)
}

// _PyThreadState_NewBoundTo is _PyThreadState_NewBound for a thread state
// bound to the thread that runs thread, a thread state of the caller (nil:
// a thread that orochi did not start). orochi: CPython binds the thread
// state to the current OS thread (see the top of the file).
func _PyThreadState_NewBoundTo(interp *Interpreter, whence int, thread *ThreadState) *ThreadState {
	tstate := new_threadstate(interp, whence)
	if tstate != nil {
		if thread != nil {
			tstate.threadId = thread.threadId
			tstate.threadName = thread.threadName
			tstate.thread = thread.thread
			tstate_share_stack(tstate, thread)
		}
		bind_tstate(tstate)
		// This makes sure there's a gilstate tstate bound
		// as soon as possible.
		// orochi: there is no GIL state API (see the top of the file).
	}
	return tstate
}

// _PyThreadState_New returns a new thread state of interp, not bound yet.
// This must be followed by a call to _PyThreadState_Bind();
func _PyThreadState_New(interp *Interpreter, whence int) *ThreadState {
	return new_threadstate(interp, whence)
}

func clear_datastack(tstate *ThreadState) {
	// orochi: the chunks go back to threadChunks (C frees them).
	threadChunks.recycle(tstate)
	tstate.datastack = nil
	tstate.spareChunk = nil
	tstate.frameChunks = nil
	tstate.framestack = nil
	tstate.genFree = [genSizes]genFreeList{}
}

// PyThreadState_Clear clears the state of tstate, which runs no Python code
// any more.
func PyThreadState_Clear(tstate *ThreadState) {
	// orochi: a thread that another one clears ends its greenlets itself, if it
	// still can (thread_run).
	if th := tstate.greenlets; th != nil {
		if _PyThreadState_IsAttached(tstate) {
			greenlets_clear(tstate)
		} else {
			with_head_lock(tstate.interp, func() {
				th.cleared = true
			})
		}
	}
	tstate.status.finalizing = true // just in case

	/* XXX Conditions we need to enforce:

	 * the GIL must be held by the current thread
	 * current_fast_get()->interp must match tstate->interp
	 * for the main interpreter, current_fast_get() must be the main thread
	 */

	verbose := _PyInterpreterState_GetConfig(tstate.interp).Verbose

	if verbose != 0 && tstate.currentFrame != nil {
		/* bpo-20526: After the main thread calls
		   _PyInterpreterState_SetFinalizing() in Py_FinalizeEx()
		   (or in Py_EndInterpreter() for subinterpreters),
		   threads must exit when trying to take the GIL.
		   If a thread exit in the middle of _PyEval_EvalFrameDefault(),
		   tstate->frame is not reset to its previous value.
		   It is more likely with daemon threads, but it can happen
		   with regular threads if threading._shutdown() fails
		   (ex: interrupted by CTRL+C). */
		writeStderr("PyThreadState_Clear: warning: thread still has a frame\n")
	}

	if verbose != 0 && !tstate.currentException.IsNULL() {
		writeStderr("PyThreadState_Clear: warning: thread has an exception set\n")
		_PyErr_Print(tstate)
	}

	/* At this point tstate shouldn't be used any more,
	   neither to run Python code nor for other uses.

	   This is tricky when current_fast_get() == tstate, in the same way
	   as noted in interpreter_clear() above.  The below finalizers
	   can possibly run Python code or otherwise use the partially
	   cleared thread state.  For now we trust that isn't a problem
	   in practice.
	*/
	// XXX Deal with the possibility of problematic finalizers.

	/* Don't clear tstate->pyframe: it is a borrowed reference */

	// orochi: the host's bindings on the thread state end with it: at the
	// end of the Run that made it, or of its Python thread (hosttype.go).
	PyThreadState_EndHostScope(tstate)

	tstate.threadingLocalKey = NULL
	// orochi: the thread state holds the only reference to its sentinel
	// (see the comment on thread-local objects in threadmodule.go), so
	// CPython's Py_CLEAR deallocates it here, and the callbacks of its weak
	// references (clear_locals) remove the thread's dicts from the
	// thread-local objects at once. Go would collect the sentinel at some
	// later collection only, so its deallocation (localdummy_dealloc) runs
	// here, on the thread state that holds the GIL, which is the current
	// thread state of CPython's code here (there is no current thread state
	// in orochi).
	if sentinel := tstate.threadingLocalSentinel; !sentinel.IsNULL() {
		tstate.threadingLocalSentinel = NULL
		current := tstate
		if gil := tstate.interp.ceval.gil; gil != nil {
			// orochi: a GIL that interpreters share may be held by a
			// thread state of another one.
			if holder := gil.lastHolder.Load(); holder != nil && gil.locked.Load() > 0 &&
				holder.interp == tstate.interp {
				current = holder
			}
		}
		localdummy_dealloc(current, sentinel)
	}

	tstate.asyncioRunningLoop = NULL // Py_CLEAR(asyncio_running_loop)
	tstate.asyncioRunningTask = NULL // Py_CLEAR(asyncio_running_task)

	tstate.dict = NULL
	tstate.asyncExc.Store(nil)

	tstate.currentException = NULL

	tstate.excState.excValue = NULL
	tstate.forgetHeldTraceback()

	/* The stack of exception states should contain just this thread. */
	if verbose != 0 && tstate.excInfo != &tstate.excState {
		writeStderr("PyThreadState_Clear: warning: thread still has a generator\n")
	}

	if !tstate.profileObj.IsNULL() {
		tstate.interp.sysProfilingThreads--
		tstate.profileObj = NULL
	}
	if !tstate.traceObj.IsNULL() {
		tstate.interp.sysTracingThreads--
		tstate.traceObj = NULL
	}

	tstate.asyncGenFirstiter = NULL
	tstate.asyncGenFinalizer = NULL

	tstate.contextState.context = NULL // Py_CLEAR(tstate->context)

	// Finalizers above may resolve imports and create this set.
	tstate.lazyImports = NULL

	tstate.status.cleared = true

	// XXX Call _PyThreadStateSwap(runtime, NULL) here if "current".
	// XXX Do it as early in the function as possible.
}

// release_gil releases the current thread's GIL. For states already removed
// by _PyThreadState_RemoveExcept(), is_unlinked limits cleanup to task
// transfer.
func tstate_delete_common(tstate *ThreadState, release_gil int, is_unlinked int) {
	interp := tstate.interp
	if interp == nil {
		Py_FatalError("NULL interpreter")
	}

	// Finalizers may register tasks during or after PyThreadState_Clear().
	// Transfer them before normal unlinking or GIL release.
	//
	// orochi: the GIL is the lock of the interpreter's list (C's
	// asyncio_tasks_lock); the nodes refer to their tasks weakly
	// (asynciomodule.go).
	if !asyncioLListEmpty(&tstate.asyncioTasksHead) {
		asyncioLListConcat(&interp.asyncioTasksHead, &tstate.asyncioTasksHead)
	}
	if is_unlinked != 0 {
		return
	}

	// orochi: the cancellation of a Run that tstate holds for its thread
	// goes back to the Run's thread state (cancel.go).
	if tstate.cancel != nil {
		cancel_return(tstate)
	}

	with_head_lock(interp, func() {
		if tstate.prev != nil {
			tstate.prev.next = tstate.next
		} else {
			interp.threads.head = tstate.next
		}
		if tstate.next != nil {
			tstate.next.prev = tstate.prev
		}
		// orochi: no stop-the-world requests to count down (see the top of the
		// file).
	})
	if tstate.thread == &tstate.ownThread {
		tstate.thread.gone.Store(true) // orochi: see runtime_end.go
	}

	// XXX Unbind in PyThreadState_Clear(), or earlier
	// (and assert not-equal here)?
	if tstate.status.bound {
		unbind_tstate(tstate)
	}

	// XXX Move to PyThreadState_Clear()?
	clear_datastack(tstate)

	if release_gil != 0 {
		if thread := tstate.thread; thread != nil {
			thread.attached = nil // orochi: see runtime_end.go
		}
		_PyEval_ReleaseLock(tstate.interp, tstate, 1)
	}

	tstate.status.finalized = true
}

func zapthreads(interp *Interpreter) {
	/* No need to lock the mutex here because this should only happen
	   when the threads are all really dead (XXX famous last words).

	   Cannot use _Py_FOR_EACH_TSTATE_UNLOCKED because we are freeing
	   the thread states here.
	*/
	for {
		tstate := interp.threads.head
		if tstate == nil {
			break
		}
		tstate_delete_common(tstate, 0, 0)
	}
}

// PyThreadState_Delete removes tstate, cleared, from its interpreter.
func PyThreadState_Delete(tstate *ThreadState) {
	tstate_delete_common(tstate, 0, 0)
}

// _PyThreadState_DeleteCurrent removes tstate, cleared, from its
// interpreter and drops the GIL that it holds, for good.
func _PyThreadState_DeleteCurrent(tstate *ThreadState) {
	tstate_delete_common(tstate, 1, 0) // release GIL as part of call
}

// Unlinks and removes all thread states from `tstate->interp`, with the
// exception of the one passed as an argument. However, it does not delete
// these thread states. Instead, it returns the removed thread states as a
// linked list.
//
// Note that if there is a current thread state, it *must* be the one
// passed as argument.  Also, this won't touch any interpreters other
// than the current one, since we don't know which thread state should
// be kept in those other interpreters.
func _PyThreadState_RemoveExcept(tstate *ThreadState) *ThreadState {
	interp := tstate.interp

	var list *ThreadState
	with_head_lock(interp, func() {
		/* Remove all thread states, except tstate, from the linked list of
		   thread states. */
		list = interp.threads.head
		if list == tstate {
			list = tstate.next
		}
		if tstate.prev != nil {
			tstate.prev.next = tstate.next
		}
		if tstate.next != nil {
			tstate.next.prev = tstate.prev
		}
		tstate.prev = nil
		tstate.next = nil
		interp.threads.head = tstate
	})

	return list
}

// Deletes the thread states in the linked list `list`.
//
// This is intended to be used in conjunction with _PyThreadState_RemoveExcept.
//
// If `is_after_fork` is true, the thread states are immediately freed.
// Otherwise, they are decref'd because they may still be referenced by an
// OS thread.
func _PyThreadState_DeleteList(list *ThreadState, is_after_fork int) {
	// The world can't be stopped because we PyThreadState_Clear() can
	// call destructors.

	var next *ThreadState
	for p := list; p != nil; p = next {
		next = p.next
		PyThreadState_Clear(p)
		tstate_delete_common(p, 0, 1)
		// orochi: free_threadstate and decref_threadstate: Go's collector
		// frees the thread state.
	}
}

//----------
// accessors
//----------

/* An extension mechanism to store arbitrary additional per-thread state.
   PyThreadState_GetDict() returns a dictionary that can be used to hold such
   state; the caller should pick a unique key and store its state there.  If
   PyThreadState_GetDict() returns NULL, an exception has *not* been raised
   and the caller should assume no per-thread state is available. */

func _PyThreadState_GetDict(tstate *ThreadState) Value {
	if tstate.dict.IsNULL() {
		tstate.dict = PyDict_New()
		if tstate.dict.IsNULL() {
			PyErr_Clear(tstate)
		}
	}
	return tstate.dict
}

// PyThreadState_GetDict returns the dict of per-thread state of tstate.
// orochi: CPython's takes the current thread state.
func PyThreadState_GetDict(tstate *ThreadState) Value {
	if tstate == nil {
		return NULL
	}
	return _PyThreadState_GetDict(tstate)
}

// PyThreadState_GetInterpreter returns the interpreter of tstate.
func PyThreadState_GetInterpreter(tstate *ThreadState) *Interpreter {
	return tstate.interp
}

// PyThreadState_GetID returns the unique id of tstate in its interpreter.
func PyThreadState_GetID(tstate *ThreadState) uint64 {
	return tstate.id
}

func tstate_activate(tstate *ThreadState) {
	// XXX assert(tstate_is_alive(tstate));

	// orochi: no GIL state API to bind the thread state for (see the top
	// of the file).

	tstate.status.active = true
	if thread := tstate.thread; thread != nil {
		thread.attached = tstate // orochi: see runtime_end.go
	}
}

func tstate_deactivate(tstate *ThreadState) {
	// XXX assert(tstate_is_alive(tstate));

	tstate.status.active = false
	if thread := tstate.thread; thread != nil {
		thread.attached = nil // orochi: see runtime_end.go
	}

	// We do not unbind the gilstate tstate here.
	// It will still be used in PyGILState_Ensure().
}

func tstate_try_attach(tstate *ThreadState) bool {
	tstate.state.Store(_Py_THREAD_ATTACHED)
	return true
}

func tstate_set_detached(tstate *ThreadState, detached_state int32) {
	tstate.state.Store(detached_state)
}

// _PyThreadState_Attach makes tstate the thread state that runs Python
// code for its thread: it takes the GIL, waiting for it.
func _PyThreadState_Attach(tstate *ThreadState) {
	// orochi: there is no current thread state to check ("non-NULL old
	// thread state") or set, and no C stack limits to initialize.

	// orochi: CPython loops to attach again only in the free-threaded
	// build.
	_PyEval_AcquireLock(tstate)

	// XXX assert(tstate_is_alive(tstate));
	if !tstate_try_attach(tstate) {
		// orochi: tstate_wait_attach is the free-threaded build's.
		Py_FatalError("_PyThreadState_Attach: cannot attach")
	}
	tstate_activate(tstate)

	// Resume previous critical section. This acquires the lock(s) from the
	// top-most critical section.
	// orochi: no critical sections.
}

func detach_thread(tstate *ThreadState, detached_state int32) {
	// XXX assert(tstate_is_alive(tstate) && tstate_is_bound(tstate));
	tstate_deactivate(tstate)
	tstate_set_detached(tstate, detached_state)
	_PyEval_ReleaseLock(tstate.interp, tstate, 0)
}

// _PyThreadState_Detach lets other threads run Python code: tstate drops
// the GIL.
func _PyThreadState_Detach(tstate *ThreadState) {
	detach_thread(tstate, _Py_THREAD_DETACHED)
}

// _PyThreadState_Suspend detaches tstate for a stop-the-world pause.
// orochi: there is no stop-the-world (see the top of the file), so it
// switches directly to "detached", as CPython does when there is no
// request.
func _PyThreadState_Suspend(tstate *ThreadState) {
	// Switch directly to "detached" if there is no active stop-the-world
	// request.
	detach_thread(tstate, _Py_THREAD_DETACHED)
}

// _PyThreadState_SetShuttingDown marks tstate, a thread state of a thread
// that is not the finalizing one, as one that must not run Python code
// again: its thread hangs when it tries to take the GIL.
func _PyThreadState_SetShuttingDown(tstate *ThreadState) {
	tstate.state.Store(_Py_THREAD_SHUTTING_DOWN)
}

/* Asynchronously raise an exception in a thread.
   Requested by Just van Rossum and Alex Martelli.
   To prevent naive misuse, you must write your own extension
   to call this, or use ctypes.  Must be called with the GIL held.
   Returns the number of tstates modified (normally 1, but 0 if `id` didn't
   match any known thread id).  Can be called with exc=NULL to clear an
   existing async exception.  This raises no exceptions. */

// XXX Move this to Python/ceval_gil.c?
// XXX Deprecate this.

// PyThreadState_SetAsyncExc asks the thread of the interpreter of ts whose
// identifier is id to raise exc. orochi: CPython's interpreter is the
// current thread state's.
func PyThreadState_SetAsyncExc(ts *ThreadState, id uint64, exc Value) int {
	interp := ts.interp

	/* Although the GIL is held, a few C API functions can be called
	 * without the GIL held, and in particular some that create and
	 * destroy thread and interpreter states.  Those can mutate the
	 * list of thread states we're traversing, so to prevent that we lock
	 * head_mutex for the duration.
	 */
	var tstate *ThreadState
	with_head_lock(interp, func() {
		for t := interp.threads.head; t != nil; t = t.next {
			if t.threadId == id {
				tstate = t
				break
			}
		}
	})

	if tstate != nil {
		/* Tricky:  we need to decref the current value
		 * (if any) in tstate->async_exc, but that can in turn
		 * allow arbitrary Python code to run, including
		 * perhaps calls to this function.  To prevent
		 * deadlock, we need to release head_mutex before
		 * the decref.
		 */
		var p *Value
		if !exc.IsNULL() {
			p = &exc
		}
		tstate.asyncExc.Swap(p)

		_Py_set_eval_breaker_bit(tstate, _PY_ASYNC_EXCEPTION_BIT)
	}

	if tstate != nil {
		return 1
	}
	return 0
}

// _PyThreadState_Bind binds tstate to the calling thread (see the top of
// the file for the thread's identifier).
func _PyThreadState_Bind(tstate *ThreadState) {
	// gh-104690: If Python is being finalized and PyInterpreterState_Delete()
	// was called, tstate becomes a dangling pointer.

	bind_tstate(tstate)
	// This makes sure there's a gilstate tstate bound
	// as soon as possible.
	// orochi: there is no GIL state API (see the top of the file).
}

// _PyThreadState_BindTo is _PyThreadState_Bind for the thread that runs
// thread, a thread state of the caller (nil: a thread that orochi did not
// start), whose identifier tstate takes. orochi: see the top of the file.
func _PyThreadState_BindTo(tstate, thread *ThreadState) {
	if thread != nil {
		tstate.threadId = thread.threadId
		tstate.threadName = thread.threadName
		tstate.thread = thread.thread
		tstate_share_stack(tstate, thread)
	}
	_PyThreadState_Bind(tstate)
}

//---------------------------------
// API for the current thread state
//---------------------------------

// _PyThreadState_Swap detaches oldts, the thread state that the calling
// thread runs (nil: none), and attaches newts (nil: none), which takes the
// GIL of its interpreter; it returns oldts. orochi: there is no current
// thread state: the caller passes the one it runs. The context of the Run
// of oldts and its cancellation go to newts with the thread (cancel.go).
func _PyThreadState_Swap(runtime *_PyRuntimeState, oldts, newts *ThreadState) *ThreadState {
	if oldts != nil {
		_PyThreadState_Detach(oldts)
	}
	if oldts != nil && newts != nil {
		cancel_handover(oldts, newts)
	}
	if newts != nil {
		_PyThreadState_Attach(newts)
	}
	return oldts
}

// PyThreadState_Swap is _PyThreadState_Swap in the runtime of the thread
// states. orochi: see _PyThreadState_Swap.
func PyThreadState_Swap(oldts, newts *ThreadState) *ThreadState {
	var runtime *_PyRuntimeState
	if newts != nil {
		runtime = newts.interp.runtime
	} else if oldts != nil {
		runtime = oldts.interp.runtime
	}
	return _PyThreadState_Swap(runtime, oldts, newts)
}

/***********************************/
/* routines for advanced debuggers */
/***********************************/

// (requested by David Beazley)
// Don't use unless you know what you are doing!

// PyInterpreterState_ThreadHead returns the newest thread state of interp.
func PyInterpreterState_ThreadHead(interp *Interpreter) *ThreadState {
	return interp.threads.head
}

// PyThreadState_Next returns the thread state after tstate in the list of
// its interpreter.
func PyThreadState_Next(tstate *ThreadState) *ThreadState {
	return tstate.next
}

/********************************************/
/* reporting execution state of all threads */
/********************************************/

/* The implementation of sys._current_frames().  This is intended to be
   called with the GIL held, as it will be when called via
   sys._current_frames().  It's possible it would work fine even without
   the GIL held, but haven't thought enough about that.
*/

// _PyThread_CurrentFrames returns a dict of the identifiers of the threads
// of the interpreter of ts to their top frames, as CPython 3.15 does: it
// reports the threads of the current interpreter only. orochi: CPython
// stops them (_PyEval_StopTheWorld) while it reads their frames; orochi
// has nothing that stops the threads of the interpreter, which hold its GIL
// one at a time (ceval_gil.go), so the caller, which holds the GIL, reads
// them as they are.
func _PyThread_CurrentFrames(ts *ThreadState) Value {
	if _PySys_Audit(ts, "sys._current_frames") < 0 {
		return NULL
	}

	result := PyDict_New()
	if result.IsNULL() {
		return NULL
	}

	/* for t in all of the current interpreter's thread states:
	 *     if t's frame isn't NULL, map t's id to its frame
	 * Because these lists can mutate even when the GIL is held, we
	 * need to grab head_mutex for the duration.
	 */
	i := ts.interp
	HEAD_LOCK(i)
	defer HEAD_UNLOCK(i)
	for t := i.threads.head; t != nil; t = t.next {
		frame := t.currentFrame
		frame = _PyFrame_GetFirstComplete(frame)
		if frame == nil {
			continue
		}
		id := PyLong_FromUnsignedLong(t.threadId)
		if id.IsNULL() {
			goto fail
		}
		frameobj := _PyFrame_GetFrameObject(frame)
		if frameobj == nil {
			goto fail
		}
		stat := PyDict_SetItem(ts, result, id, valueOf(frameobj))
		if stat < 0 {
			goto fail
		}
	}
	return result

fail:
	return NULL
}

/* The implementation of sys._current_exceptions().  This is intended to be
   called with the GIL held, as it will be when called via
   sys._current_exceptions().  It's possible it would work fine even without
   the GIL held, but haven't thought enough about that.
*/

// _PyThread_CurrentExceptions returns a dict of the identifiers of the
// threads of the interpreter of ts to the exceptions they handle (None for
// none). orochi: as _PyThread_CurrentFrames.
func _PyThread_CurrentExceptions(ts *ThreadState) Value {
	if _PySys_Audit(ts, "sys._current_exceptions") < 0 {
		return NULL
	}

	result := PyDict_New()
	if result.IsNULL() {
		return NULL
	}

	/* for t in all of the current interpreter's thread states:
	 *     if t's frame isn't NULL, map t's id to its exception
	 * Because these lists can mutate even when the GIL is held, we
	 * need to grab head_mutex for the duration.
	 */
	i := ts.interp
	HEAD_LOCK(i)
	defer HEAD_UNLOCK(i)
	for t := i.threads.head; t != nil; t = t.next {
		// orochi: _PyErr_GetTopmostException returns the exception of the
		// stack item (err_info->exc_value), never a missing item.
		exc := _PyErr_GetTopmostException(t)
		id := PyLong_FromUnsignedLong(t.threadId)
		if id.IsNULL() {
			goto fail
		}
		if exc.IsNULL() {
			exc = Py_None
		}
		stat := PyDict_SetItem(ts, result, id, exc)
		if stat < 0 {
			goto fail
		}
	}
	return result

fail:
	return NULL
}

// Check if a Python thread must call _PyThreadState_HangThread(), rather than
// taking the GIL or attaching to the interpreter if Py_Finalize() has been
// called.
//
// When this function is called by a daemon thread after Py_Finalize() has been
// called, the GIL may no longer exist.
//
// tstate must be non-NULL.
func _PyThreadState_MustExit(tstate *ThreadState) bool {
	state := tstate.state.Load()
	if state == _Py_THREAD_SHUTTING_DOWN {
		return true
	}
	// orochi: or a memory fault has ended the run (runtime_end.go).
	return run_has_ended(tstate) && !tstate.closesEnded
}

// _PyThreadState_HangThread stops the thread of tstate for good (see
// PyThread_hang_thread).
func _PyThreadState_HangThread(tstate *ThreadState) {
	// orochi: no reference count to drop (decref_threadstate). The
	// cancellation that the thread watches lets go of its context and its
	// interrupt fd (cancel.go).
	cancel_abandon(tstate)
	if thread := tstate.thread; thread != nil && (thread.host || thread.unwinding) && run_has_ended(tstate) {
		// orochi: the goroutine of a Run is the host's: it goes back to
		// the boundary of the Run, and a panic of the host goes on
		// (runtime_end.go).
		panic(runExit{})
	}
	PyThread_hang_thread()
}

// _Py_IsMainThread reports whether the thread that runs tstate is the main
// thread of its run. orochi: CPython asks for the identifier of the current
// thread; the caller's thread is tstate's (see the top of the file).
func _Py_IsMainThread(tstate *ThreadState) bool {
	thread := PyThread_get_thread_ident(tstate)
	return thread == tstate.interp.runtime.mainThread
}

// _Py_ThreadCanHandleSignals reports whether the thread that runs tstate
// handles the signals of interp: the main thread of the main interpreter.
func _Py_ThreadCanHandleSignals(tstate *ThreadState, interp *Interpreter) bool {
	return _Py_IsMainThread(tstate) && _Py_IsMainInterpreter(interp)
}
