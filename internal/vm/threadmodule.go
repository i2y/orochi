// Translates Modules/_threadmodule.c of CPython 3.15.3 with
// Modules/clinic/_threadmodule.c.h: the built-in module _thread, which the
// threading module builds on: threads (start_new_thread,
// start_joinable_thread and _ThreadHandle), lock, RLock, thread-local data
// (_local), the thread identifiers, _excepthook and _ExceptHookArgs, and the
// waiting for the non-daemon threads at shutdown (_shutdown).
//
// orochi: how this differs from CPython:
//   - A thread is a goroutine with a thread state of its own
//     (pystate_threads.go). thread_run gives the thread state the
//     identifier of its thread, which ThreadHandle_start received from
//     PyThread_start_joinable_thread (CPython's bind_tstate asks the OS).
//   - The types lock, RLock, _local, _localdummy and _ThreadHandle are static
//     types, shared by all interpreters (registerStaticType), with CPython's
//     names, slots, flags, sizes and docs. CPython makes them heap types
//     per module object with PyType_FromSpec and PyType_FromModuleAndSpec.
//     They stand for those heap types (see specSlots of TypeObject): Python
//     code sees the __flags__ and the __module__ of heap types, but every
//     _thread module object of every interpreter has the same types. The Go
//     names of the types are lock_type, rlock_type, local_type,
//     local_dummy_type and ThreadHandle_Type, after the specs (C's statics
//     lock_type_spec and so on). The weak references of lock and RLock
//     (Py_TPFLAGS_MANAGED_WEAKREF), which CPython keeps before the object,
//     are a field of their structs; the __weaklistoffset__ members of _local
//     and _localdummy, which PyType_FromSpec turns into tp_weaklistoffset,
//     are their tp_weaklistoffset. _ExceptHookArgs is a heap type per module
//     object, made by PyStructSequence_NewType as in CPython.
//   - The module state (thread_module_state) is one per module object
//     (PyModule_SetState in thread_module_exec, where C allocates m_size
//     bytes with the module). The slots of the types that look for the
//     state of their module (PyType_GetModuleByDef), which a static type
//     cannot find, take thread_static_state, which holds the same static
//     types: local_new, local_getattro and local_setattro through
//     thread_state_by_type, and lock_new, whose newlockobject takes a state
//     rather than a module.
//   - The list of the handles to non-daemon threads (shutdown_handles) is
//     locked by HEAD_LOCK of the interpreter, the lock of its thread states
//     (C's HEAD_LOCK(&_PyRuntime), the runtime's lock: see
//     pystate_threads.go), so add_to_shutdown_handles,
//     clear_shutdown_handles and remove_from_shutdown_handles take the
//     interpreter. A handle's ident is
//     an atomic, as thread_shutdown reads it without the handle's mutex (as
//     C does).
//   - The list of all the handles of the runtime (_PyRuntime.threads.handles,
//     the node of a ThreadHandle) serves _PyThread_AfterFork only, which is
//     left out with fork (and with it _at_fork_reinit's reason to exist; the
//     methods stay where HAVE_FORK is defined, everywhere but Windows).
//   - The reference count of a ThreadHandle (refcount, ThreadHandle_incref
//     and ThreadHandle_decref) disappears with C's memory management, as
//     thread_bootstate_free's freeing does: the last ThreadHandle_decref
//     frees the handle and detaches a thread still running, which Go's
//     collector and goroutines do not need.
//   - Deallocation, GC traversal and clearing (lock_dealloc, lock_traverse,
//     rlock_dealloc, rlock_traverse, local_dealloc, local_traverse,
//     local_clear, PyThreadHandleObject_dealloc,
//     PyThreadHandleObject_traverse, thread_module_traverse,
//     thread_module_clear, thread_module_free) disappear, with
//     _PyObject_SetDeferredRefcount. localdummy_dealloc stays: the thread
//     state holds the only reference to its sentinel, whose deallocation
//     calls the callbacks of its weak references, and PyThreadState_Clear
//     (pystate_threads.go) calls it where CPython's Py_CLEAR deallocates the
//     sentinel.
//   - detach_thread, the C static of this file, is ThreadHandle_detach_thread:
//     pystate_threads.go has pystate.c's detach_thread.
//   - A goroutine has no OS thread to name: set_name keeps the name, encoded
//     and truncated as it would be given to pthread_setname_np, with the
//     thread state (ThreadState.threadName, which the thread states bound
//     to one thread share), and _get_name returns it, decoded as
//     the name pthread_getname_np returns; a thread whose name was never set
//     has the name of its creator on linux (clone copies the comm; the main
//     thread's is the process's comm) and the empty name on darwin
//     (threadname_linux.go). _NAME_MAXLEN is the
//     platform's _PYTHREAD_NAME_MAXLEN (63 on darwin, 15 on linux). The
//     branches of Windows (SetThreadDescription and GetThreadDescription,
//     names of UTF-16 code units) are left out: there the names are kept
//     as elsewhere.

package vm

import (
	"context"
	"math"
	"runtime"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"time"
	"unsafe"
)

// ThreadError is just an alias to PyExc_RuntimeError
// orochi: a function, as PyExc_RuntimeError is made at start-up.
func ThreadError() *TypeObject { return PyExc_RuntimeError }

// Module state
type thread_module_state struct {
	excepthook_type    *TypeObject
	lock_type          *TypeObject
	local_type         *TypeObject
	local_dummy_type   *TypeObject
	thread_handle_type *TypeObject

	// Linked list of handles to all non-daemon threads created by the
	// threading module. We wait for these to finish at shutdown.
	shutdown_handles llist_node
}

func get_thread_state(module Value) *thread_module_state {
	state := asModule(module).mdState // _PyModule_GetState(module)
	return state.(*thread_module_state)
}

// thread_static_state is the state that the slots of the static types
// take (orochi: see the top of the file).
var thread_static_state = thread_module_state{
	lock_type:          &lock_type,
	local_type:         &local_type,
	local_dummy_type:   &local_dummy_type,
	thread_handle_type: &ThreadHandle_Type,
}

// thread_state_by_type returns the state of the _thread module that defines
// typ or one of its bases: CPython's
// get_thread_state(PyType_GetModuleByDef(type, &thread_module)) (orochi:
// see the top of the file).
func thread_state_by_type(typ *TypeObject) *thread_module_state {
	return &thread_static_state
}

/*[clinic input]
module _thread
[clinic start generated code]*/
/*[clinic end generated code: output=da39a3ee5e6b4b0d input=be8dbe5cc4b16df7]*/

// _ThreadHandle type

// Handles state transitions according to the following diagram:
//
//	NOT_STARTED -> STARTING -> RUNNING -> DONE
//	                  |                    ^
//	                  |                    |
//	                  +----- error --------+
const (
	THREAD_HANDLE_NOT_STARTED = 1
	THREAD_HANDLE_STARTING    = 2
	THREAD_HANDLE_RUNNING     = 3
	THREAD_HANDLE_DONE        = 4
)

// A handle to wait for thread completion.
//
// This may be used to wait for threads that were spawned by the threading
// module as well as for the "main" thread of the threading module. In the
// former case an OS thread, identified by the `os_handle` field, will be
// associated with the handle. The handle "owns" this thread and ensures that
// the thread is either joined or detached after the handle is destroyed.
//
// Joining the handle is idempotent; the underlying OS thread, if any, is
// joined or detached only once. Concurrent join operations are serialized
// until it is their turn to execute or an earlier operation completes
// successfully. Once a join has completed successfully all future joins
// complete immediately.
//
// This must be separately reference counted because it may be destroyed
// in `thread_run()` after the PyThreadState has been destroyed.
//
// orochi: no reference count and no node in the runtime's list of handles
// (see the top of the file).
type ThreadHandle struct {
	// linked list node (see thread_module_state)
	shutdown_node llist_node

	// The `ident`, `os_handle`, `has_os_handle`, and `state` fields are
	// protected by `mutex`.
	ident         atomic.Uint64 // orochi: an atomic (see the top of the file)
	os_handle     PyThread_handle_t
	has_os_handle int

	// Holds a value from the `ThreadHandleState` enum.
	state int

	mutex PyMutex

	// Set immediately before `thread_run` returns to indicate that the OS
	// thread is about to exit. This is used to avoid false positives when
	// detecting self-join attempts. See the comment in `ThreadHandle_join()`
	// for a more detailed explanation.
	thread_is_exiting PyEvent

	// Serializes calls to `join` and `set_done`.
	once _PyOnceFlag
}

func get_thread_handle_state(ts *ThreadState, handle *ThreadHandle) int {
	PyMutex_Lock(ts, &handle.mutex)
	state := handle.state
	PyMutex_Unlock(&handle.mutex)
	return state
}

func set_thread_handle_state(ts *ThreadState, handle *ThreadHandle, state int) {
	PyMutex_Lock(ts, &handle.mutex)
	handle.state = state
	PyMutex_Unlock(&handle.mutex)
}

func ThreadHandle_ident(ts *ThreadState, handle *ThreadHandle) PyThread_ident_t {
	PyMutex_Lock(ts, &handle.mutex)
	ident := handle.ident.Load()
	PyMutex_Unlock(&handle.mutex)
	return ident
}

func ThreadHandle_get_os_handle(ts *ThreadState, handle *ThreadHandle, os_handle *PyThread_handle_t) int {
	PyMutex_Lock(ts, &handle.mutex)
	has_os_handle := handle.has_os_handle
	if has_os_handle != 0 {
		*os_handle = handle.os_handle
	}
	PyMutex_Unlock(&handle.mutex)
	return has_os_handle
}

func add_to_shutdown_handles(interp *Interpreter, state *thread_module_state, handle *ThreadHandle) {
	HEAD_LOCK(interp)
	defer HEAD_UNLOCK(interp)
	llist_insert_tail(&state.shutdown_handles, &handle.shutdown_node)
}

func clear_shutdown_handles(interp *Interpreter, state *thread_module_state) {
	HEAD_LOCK(interp)
	defer HEAD_UNLOCK(interp)
	root := &state.shutdown_handles
	for node, next := root.next, root.next.next; node != root; node, next = next, next.next {
		llist_remove(node)
	}
}

func remove_from_shutdown_handles(interp *Interpreter, handle *ThreadHandle) {
	HEAD_LOCK(interp)
	defer HEAD_UNLOCK(interp)
	if handle.shutdown_node.next != nil {
		llist_remove(&handle.shutdown_node)
	}
}

func ThreadHandle_new() *ThreadHandle {
	self := &ThreadHandle{} // PyMem_RawCalloc(1, sizeof(ThreadHandle))
	self.ident.Store(0)
	self.os_handle = nil
	self.has_os_handle = 0
	self.state = THREAD_HANDLE_NOT_STARTED

	// orochi: refcount and the runtime's list of handles: see the top of
	// the file.

	return self
}

// ThreadHandle_detach_thread is the C static detach_thread of this file
// (orochi: see the top of the file).
func ThreadHandle_detach_thread(self *ThreadHandle) int {
	if self.has_os_handle == 0 {
		return 0
	}
	// This is typically short so no need to release the GIL
	if PyThread_detach_thread(self.os_handle) != 0 {
		writeStderr("detach_thread: failed detaching thread\n")
		return -1
	}
	return 0
}

// orochi: ThreadHandle_incref, ThreadHandle_decref and _PyThread_AfterFork:
// see the top of the file.

// bootstate is used to "bootstrap" new threads. Any arguments needed by
// `thread_run()`, which can only take a single argument due to platform
// limitations, are contained in bootstate.
type bootstate struct {
	tstate       *ThreadState
	func_        Value
	args         *TupleObject
	kwargs       *DictObject
	handle       *ThreadHandle
	handle_ready PyEvent

	// orochi: the context of the threads of the interpreter, and the grace
	// of their handlers (PyInterpreterState_WatchThreads, cancel.go).
	ctx   context.Context
	grace time.Duration
}

func thread_bootstate_free(boot *bootstate, decref int) {
	// orochi: no reference counts and nothing to free: the bootstate lets
	// go of what it refers to, as the Py_DECREFs and ThreadHandle_decref
	// do.
	if decref != 0 {
		boot.func_ = NULL
		boot.args = nil
		boot.kwargs = nil
	}
	boot.handle = nil
}

// orochi: this is the outermost boundary of the thread: a mistake in what thread_main
// does outside of its own ends the run too, and the threads that wait for the end of
// this one can end.
func thread_run(boot_raw any) {
	boot := boot_raw.(*bootstate)
	tstate, handle, interp := boot.tstate, boot.handle, boot.tstate.interp
	if interp.runtime.end.ch != nil {
		defer func() {
			if r := recover(); r != nil {
				if !PyThreadState_RunFailed(tstate, r) {
					panic_again(r)
				}
				run_guard(interp.runtime, func() { thread_run_exit(interp, handle) })
			}
		}()
	}
	thread_main(boot)
}

func thread_main(boot *bootstate) {
	tstate := boot.tstate
	var res Value
	returned := false // orochi: the thread is at its end

	// `handle` needs to be manipulated after bootstate has been freed
	handle := boot.handle
	interp := tstate.interp
	defer interp.left.threadEnded(tstate) // orochi: runtime_end.go

	// Wait until the handle is marked as running
	// orochi: the thread has no thread state attached yet (C's current
	// thread state is NULL here).
	PyEvent_Wait(nil, &boot.handle_ready)

	// gh-108987: If _thread.start_new_thread() is called before or while
	// Python is being finalized, thread_run() can called *after*.
	// _PyRuntimeState_SetFinalizing() is called. At this point, all Python
	// threads must exit, except of the thread calling Py_Finalize() which
	// holds the GIL and must not exit.
	if _PyThreadState_MustExit(tstate) {
		// Don't call PyThreadState_Clear() nor _PyThreadState_DeleteCurrent().
		// These functions are called on tstate indirectly by Py_Finalize()
		// which calls _PyInterpreterState_Clear().
		//
		// Py_DECREF() cannot be called because the GIL is not held: leak
		// references on purpose. Python is being finalized anyway.
		thread_bootstate_free(boot, 0)
		cancel_abandon(tstate) // orochi: cancel.go
		goto exit
	}

	// orochi: a fault of the thread, or of another, ends the run, not the
	// process (runtime_end.go). The threads that wait for the end of this one
	// can end too.
	if interp.runtime.end.ch != nil {
		debug.SetPanicOnFault(true)
		defer func() {
			// Also when the thread is at its end: it can have held the GIL
			// when the run ended (sqliteReleaseEnded).
			ended, r := PyThreadState_RunEnded(tstate, recover())
			if r != nil {
				panic_again(r)
			}
			if ended && !returned {
				thread_run_exit(interp, handle)
			}
		}()
	}

	// orochi: a thread that cannot take the GIL any more ends with
	// runtime.Goexit, here or in one of its greenlets.
	defer PyThreadState_EndGreenlets(tstate)

	// orochi: the thread state takes the identifier of its thread, which
	// ThreadHandle_start stored in the handle (see the top of the file).
	tstate.threadId = handle.ident.Load()
	_PyThreadState_Bind(tstate)
	// orochi: the thread watches the context of the threads of its
	// interpreter (cancel.go).
	if boot.ctx != nil {
		PyThreadState_WatchContext(tstate, boot.ctx, boot.grace)
	}
	PyEval_AcquireThread(tstate)
	tstate.interp.threads.count.Add(1)

	// orochi: a crash of the thread: report it as CPython's fatal error or
	// faulthandler would (see _Py_CrashHook), unless it ends the run only.
	func() {
		defer func() {
			if r := recover(); r != nil {
				if _, exit := r.(runExit); exit {
					panic(r)
				}
				f, origin := run_fault_of(tstate, r)
				if f != nil {
					run_end_by(interp.runtime, f)
					panic(runExit{})
				}
				tstate.thread.origin = origin
				_Py_CrashHook(tstate.interp.config.runtime, tstate, r)
				panic(r)
			}
		}()
		res = PyObject_Call(tstate, boot.func_, boot.args, boot.kwargs)
	}()
	if res.IsNULL() {
		if PyErr_ExceptionMatches(tstate, PyExc_SystemExit) {
			/* SystemExit is ignored silently */
			PyErr_Clear(tstate)
		} else {
			PyErr_FormatUnraisable(tstate,
				"Exception ignored in thread started by %R", boot.func_)
		}
	}

	PyThreadState_FinishGreenlets(tstate) // orochi: greenletobject.go

	thread_bootstate_free(boot, 1)

	tstate.interp.threads.count.Add(-1)
	// orochi: see above.
	if c := PyThreadState_Cancellation(tstate); c != nil {
		c.Release()
	}
	if c := tstate.ending.Load(); c != nil {
		c.abandon()
	}
	PyThreadState_Clear(tstate)
	_PyThreadState_DeleteCurrent(tstate)

exit:
	returned = true
	thread_run_exit(interp, handle)

	// bpo-44434: Don't call explicitly PyThread_exit_thread(). On Linux with
	// the glibc, pthread_exit() can abort the whole process if dlopen() fails
	// to open the libgcc_s.so library (ex: EMFILE error).
	return
}

// thread_run_exit is the end of thread_run, also for a thread whose run has
// ended. A mistake in one of its parts does not keep the others from being done.
func thread_run_exit(interp *Interpreter, handle *ThreadHandle) {
	defer _PyEvent_Notify(&handle.thread_is_exiting)

	// Don't need to wait for this thread anymore
	defer remove_from_shutdown_handles(interp, handle)

	sighub_thread_end(interp, handle.ident.Load()) // orochi: signalmodule_mask.go
}

func force_done(ts *ThreadState, arg any) int {
	handle := arg.(*ThreadHandle)
	_PyEvent_Notify(&handle.thread_is_exiting)
	set_thread_handle_state(ts, handle, THREAD_HANDLE_DONE)
	return 0
}

func ThreadHandle_start(ts *ThreadState, self *ThreadHandle, func_ Value, args *TupleObject,
	kwargs *DictObject, daemon int) int {
	var boot *bootstate
	var interp *Interpreter
	var ident PyThread_ident_t
	var os_handle PyThread_handle_t

	// Mark the handle as starting to prevent any other threads from doing so
	PyMutex_Lock(ts, &self.mutex)
	if self.state != THREAD_HANDLE_NOT_STARTED {
		PyMutex_Unlock(&self.mutex)
		PyErr_SetString(ts, ThreadError(), "thread already started")
		return -1
	}
	self.state = THREAD_HANDLE_STARTING
	PyMutex_Unlock(&self.mutex)

	// Do all the heavy lifting outside of the mutex. All other operations on
	// the handle should fail since the handle is in the starting state.

	// gh-109795: Use PyMem_RawMalloc() instead of PyMem_Malloc(),
	// because it should be possible to call thread_bootstate_free()
	// without holding the GIL.
	// orochi: Go's allocator does not fail.
	boot = &bootstate{}
	interp = ts.interp
	whence := _PyThreadState_WHENCE_THREADING
	if daemon != 0 {
		whence = _PyThreadState_WHENCE_THREADING_DAEMON
	}
	boot.tstate = _PyThreadState_New(interp, whence)
	if boot.tstate == nil {
		if PyErr_Occurred(ts) == nil {
			PyErr_NoMemory(ts)
		}
		goto start_failed
	}
	// orochi: the name the new OS thread has before it sets its own
	// (threadname_linux.go).
	boot.tstate.threadName.set(threadNameInherited(ts))
	boot.func_ = func_
	boot.args = args
	boot.kwargs = kwargs
	boot.handle = self
	boot.handle_ready = PyEvent{}
	// orochi: see bootstate.
	boot.ctx, boot.grace = interp.threadsCtx, interp.threadsGrace
	if boot.ctx == nil {
		cancel_at_end(boot.tstate)
	}

	interp.left.threadStarts() // orochi: runtime_end.go
	if PyThread_start_joinable_thread(thread_run, boot, &ident, &os_handle) != 0 {
		interp.left.threadEnded(boot.tstate)
		cancel_abandon(boot.tstate)
		PyThreadState_Clear(boot.tstate)
		PyThreadState_Delete(boot.tstate)
		thread_bootstate_free(boot, 1)
		PyErr_SetString(ts, ThreadError(), "can't start new thread")
		goto start_failed
	}

	// Unblock the thread
	// orochi: also after a panic, with which the run ends, and so the thread.
	defer _PyEvent_Notify(&boot.handle_ready)

	// Mark the handle running
	PyMutex_Lock(ts, &self.mutex)
	self.ident.Store(ident)
	self.has_os_handle = 1
	self.os_handle = os_handle
	self.state = THREAD_HANDLE_RUNNING
	PyMutex_Unlock(&self.mutex)

	// orochi: the thread has the signal mask of this one
	// (signalmodule_mask.go).
	sighub_thread_start(ts, ident)
	return 0

start_failed:
	_PyOnceFlag_CallOnce(ts, &self.once, force_done, self)
	return -1
}

func join_thread(ts *ThreadState, arg any) int {
	handle := arg.(*ThreadHandle)
	var os_handle PyThread_handle_t
	if ThreadHandle_get_os_handle(ts, handle, &os_handle) != 0 {
		err := 0
		_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
		err = PyThread_join_thread(os_handle)
		PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
		if err != 0 {
			PyErr_SetString(ts, ThreadError(), "Failed joining thread")
			return -1
		}
	}
	set_thread_handle_state(ts, handle, THREAD_HANDLE_DONE)
	return 0
}

func check_started(ts *ThreadState, self *ThreadHandle) int {
	state := get_thread_handle_state(ts, self)
	if state < THREAD_HANDLE_RUNNING {
		PyErr_SetString(ts, ThreadError(), "thread not started")
		return -1
	}
	return 0
}

func ThreadHandle_join(ts *ThreadState, self *ThreadHandle, timeout_ns PyTime_t) int {
	if check_started(ts, self) < 0 {
		return -1
	}

	// We want to perform this check outside of the `_PyOnceFlag` to prevent
	// deadlock in the scenario where another thread joins us and we then
	// attempt to join ourselves. However, it's not safe to check thread
	// identity once the handle's os thread has finished. We may end up reusing
	// the identity stored in the handle and erroneously think we are
	// attempting to join ourselves.
	//
	// To work around this, we set `thread_is_exiting` immediately before
	// `thread_run` returns.  We can be sure that we are not attempting to join
	// ourselves if the handle's thread is about to exit.
	if !_PyEvent_IsSet(&self.thread_is_exiting) {
		if ThreadHandle_ident(ts, self) == PyThread_get_thread_ident_ex(ts) {
			// PyThread_join_thread() would deadlock or error out.
			PyErr_SetString(ts, ThreadError(), "Cannot join current thread")
			return -1
		}
		if Py_IsFinalizing(ts) {
			// gh-123940: On finalization, other threads are prevented from
			// running Python code. They cannot finalize themselves,
			// so join() would hang forever (or until timeout).
			// We raise instead.
			PyErr_SetString(ts, PyExc_PythonFinalizationError,
				"cannot join thread at interpreter shutdown")
			return -1
		}
	}

	// Wait until the deadline for the thread to exit.
	var deadline PyTime_t
	if timeout_ns != -1 {
		deadline = _PyDeadline_Init(timeout_ns)
	}
	detach := 1
	for PyEvent_WaitTimed(ts, &self.thread_is_exiting, timeout_ns, detach) == 0 {
		if deadline != 0 {
			// _PyDeadline_Get will return a negative value if the deadline has
			// been exceeded.
			timeout_ns = max(_PyDeadline_Get(deadline), 0)
		}

		if timeout_ns != 0 {
			// Interrupted
			if Py_MakePendingCalls(ts) < 0 {
				return -1
			}
		} else {
			// Timed out
			return 0
		}
	}

	if _PyOnceFlag_CallOnce(ts, &self.once, join_thread, self) == -1 {
		return -1
	}
	return 0
}

func set_done(ts *ThreadState, arg any) int {
	handle := arg.(*ThreadHandle)
	if ThreadHandle_detach_thread(handle) < 0 {
		PyErr_SetString(ts, ThreadError(), "failed detaching handle")
		return -1
	}
	_PyEvent_Notify(&handle.thread_is_exiting)
	set_thread_handle_state(ts, handle, THREAD_HANDLE_DONE)
	return 0
}

func ThreadHandle_set_done(ts *ThreadState, self *ThreadHandle) int {
	if check_started(ts, self) < 0 {
		return -1
	}

	if _PyOnceFlag_CallOnce(ts, &self.once, set_done, self) ==
		-1 {
		return -1
	}
	return 0
}

// A wrapper around a ThreadHandle.
type PyThreadHandleObject struct {
	Object

	handle *ThreadHandle
}

func PyThreadHandleObject_CAST(op Value) *PyThreadHandleObject {
	return cast[PyThreadHandleObject](op.O)
}

func PyThreadHandleObject_new(ts *ThreadState, type_ *TypeObject) *PyThreadHandleObject {
	handle := ThreadHandle_new()

	op := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	if op.IsNULL() {
		return nil
	}
	self := PyThreadHandleObject_CAST(op)

	self.handle = handle

	return self
}

func PyThreadHandleObject_tp_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	self := PyThreadHandleObject_new(ts, type_)
	if self == nil {
		return NULL
	}
	return valueOf(self)
}

func PyThreadHandleObject_repr(ts *ThreadState, op Value) Value {
	self := PyThreadHandleObject_CAST(op)
	ident := ThreadHandle_ident(ts, self.handle)
	return PyUnicode_FromFormat(ts, "<%s object: ident=%"+PY_FORMAT_THREAD_IDENT_T+">",
		Py_TYPE(op).TpName, ident)
}

func PyThreadHandleObject_get_ident(ts *ThreadState, op Value, closure any) Value {
	self := PyThreadHandleObject_CAST(op)
	return PyLong_FromUnsignedLongLong(ThreadHandle_ident(ts, self.handle))
}

func PyThreadHandleObject_join(ts *ThreadState, op Value, args *TupleObject) Value {
	self := PyThreadHandleObject_CAST(op)

	timeout_obj := NULL
	if !PyArg_ParseTuple(ts, args, "|O:join", &timeout_obj) {
		return NULL
	}

	var timeout_ns PyTime_t = -1
	if !timeout_obj.IsNULL() && !Is(timeout_obj, Py_None) {
		if _PyTime_FromSecondsObject(ts, &timeout_ns, timeout_obj,
			_PyTime_ROUND_TIMEOUT) < 0 {
			return NULL
		}
	}

	if ThreadHandle_join(ts, self.handle, timeout_ns) < 0 {
		return NULL
	}
	return Py_None
}

func PyThreadHandleObject_is_done(ts *ThreadState, op Value) Value {
	self := PyThreadHandleObject_CAST(op)
	if _PyEvent_IsSet(&self.handle.thread_is_exiting) {
		if _PyOnceFlag_CallOnce(ts, &self.handle.once, join_thread, self.handle) == -1 {
			return NULL
		}
		return Py_True
	} else {
		return Py_False
	}
}

func PyThreadHandleObject_set_done(ts *ThreadState, op Value) Value {
	self := PyThreadHandleObject_CAST(op)
	if ThreadHandle_set_done(ts, self.handle) < 0 {
		return NULL
	}
	return Py_None
}

var ThreadHandle_getsetlist = []PyGetSetDef{
	{Name: "ident", Get: PyThreadHandleObject_get_ident},
}

var ThreadHandle_methods = []PyMethodDef{
	{MlName: "join", MlMeth: methVarargs(PyThreadHandleObject_join), MlFlags: METH_VARARGS},
	{MlName: "_set_done", MlMeth: methNoargs(PyThreadHandleObject_set_done), MlFlags: METH_NOARGS},
	{MlName: "is_done", MlMeth: methNoargs(PyThreadHandleObject_is_done), MlFlags: METH_NOARGS},
}

// ThreadHandle_Type is the type of ThreadHandle_Type_spec (orochi: a
// static type, see the top of the file).
var ThreadHandle_Type TypeObject

/* Lock objects */

type lockobject struct {
	Object
	lock PyMutex

	// orochi: the list of weak references of Py_TPFLAGS_MANAGED_WEAKREF
	// (see the top of the file).
	weakreflist *weakrefList
}

func lockobject_CAST(op Value) *lockobject { return cast[lockobject](op.O) }

// lock_acquire_parse_args is the parsing of blocking and timeout that the
// clinic wrappers of lock.acquire, lock.acquire_lock and RLock.acquire do,
// with the lock_acquire_parse_timeout of their impls.
// orochi: C passes blocking and timeoutobj on to the impl; Go passes the
// converted timeout, the impls differ only in the lock they take.
func lock_acquire_parse_args(ts *ThreadState, args []Value, kwnames *TupleObject,
	parser *_PyArg_Parser, timeout *PyTime_t) int {
	noptargs := len(args)
	nargs := builtinNargs(args, kwnames)
	var argsbuf [2]Value
	blocking := true
	timeoutobj := NULL

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, parser,
		/*minpos*/ 0 /*maxpos*/, 2 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		return -1
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[0].IsNULL() {
		b := PyObject_IsTrue(ts, args[0])
		if b < 0 {
			return -1
		}
		blocking = b != 0
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	timeoutobj = args[1]
skip_optional_pos:
	return lock_acquire_parse_timeout(ts, timeoutobj, blocking, timeout)
}

func lock_acquire_parse_timeout(ts *ThreadState, timeout_obj Value, blocking bool,
	timeout *PyTime_t) int {
	// XXX Use PyThread_ParseTimeoutArg().

	unset_timeout := _PyTime_FromSeconds(-1)
	*timeout = unset_timeout

	if !timeout_obj.IsNULL() &&
		_PyTime_FromSecondsObject(ts, timeout,
			timeout_obj, _PyTime_ROUND_TIMEOUT) < 0 {
		return -1
	}

	if !blocking && *timeout != unset_timeout {
		PyErr_SetString(ts, PyExc_ValueError,
			"can't specify a timeout for a non-blocking call")
		return -1
	}
	if *timeout < 0 && *timeout != unset_timeout {
		PyErr_SetString(ts, PyExc_ValueError,
			"timeout value must be a non-negative number")
		return -1
	}
	if !blocking {
		*timeout = 0
	} else if *timeout != unset_timeout {
		var microseconds PyTime_t

		microseconds = _PyTime_AsMicroseconds(*timeout, _PyTime_ROUND_TIMEOUT)
		if microseconds > PY_TIMEOUT_MAX {
			PyErr_SetString(ts, PyExc_OverflowError,
				"timeout value is too large")
			return -1
		}
	}
	return 0
}

// _thread_lock_acquire_parser is the parser of lock.acquire and RLock.acquire,
// whose names in the messages are the same.
var _thread_lock_acquire_parser = _PyArg_Parser{
	keywords: []string{"blocking", "timeout"},
	fname:    "acquire",
}

var _thread_lock_acquire_lock_parser = _PyArg_Parser{
	keywords: []string{"blocking", "timeout"},
	fname:    "acquire_lock",
}

func _thread_lock_acquire(ts *ThreadState, op Value, args []Value, kwnames *TupleObject) Value {
	var timeout PyTime_t
	if lock_acquire_parse_args(ts, args, kwnames, &_thread_lock_acquire_parser, &timeout) < 0 {
		return NULL
	}
	return lock_acquire_impl(ts, op, timeout)
}

func _thread_lock_acquire_lock(ts *ThreadState, op Value, args []Value, kwnames *TupleObject) Value {
	var timeout PyTime_t
	if lock_acquire_parse_args(ts, args, kwnames, &_thread_lock_acquire_lock_parser, &timeout) < 0 {
		return NULL
	}
	return lock_acquire_impl(ts, op, timeout)
}

// lock_acquire_impl is _thread_lock_acquire_impl after the parsing of the
// timeout.
func lock_acquire_impl(ts *ThreadState, op Value, timeout PyTime_t) Value {
	self := lockobject_CAST(op)

	r := _PyMutex_LockTimed(ts, &self.lock, timeout,
		_PY_LOCK_PYTHONLOCK|_PY_LOCK_HANDLE_SIGNALS|_PY_LOCK_DETACH)
	if r == PY_LOCK_INTR {
		return NULL
	}
	if r == PY_LOCK_FAILURE && PyErr_Occurred(ts) != nil {
		return NULL
	}

	return PyBool_FromLong(r == PY_LOCK_ACQUIRED)
}

const acquire_doc = "acquire($self, /, blocking=True, timeout=-1)\n" +
	"--\n" +
	"\n" +
	"Lock the lock.\n" +
	"\n" +
	"Without argument, this blocks if the lock is already locked\n" +
	"(even by the same thread), waiting for another thread to release\n" +
	"the lock, and return True once the lock is acquired.\n" +
	"With an argument, this will only block if the argument is true,\n" +
	"and the return value reflects whether the lock is acquired.\n" +
	"The blocking operation is interruptible."

const acquire_lock_doc = "acquire_lock($self, /, blocking=True, timeout=-1)\n" +
	"--\n" +
	"\n" +
	"An obsolete synonym of acquire()."

const enter_doc = "__enter__($self, /)\n" +
	"--\n" +
	"\n" +
	"Lock the lock."

func lock_PyThread_release_lock(ts *ThreadState, op Value) Value {
	self := lockobject_CAST(op)
	/* Sanity check: the lock must be locked */
	if _PyMutex_TryUnlock(&self.lock) < 0 {
		PyErr_SetString(ts, ThreadError(), "release unlocked lock")
		return NULL
	}

	return Py_None
}

// lock___enter__ is _thread_lock___enter___impl (3.15): acquire with no
// argument conversion, as a METH_NOARGS method.
func lock___enter__(ts *ThreadState, op Value) Value {
	return lock_acquire_impl(ts, op, _PyTime_FromSeconds(-1))
}

// lock___exit__ is _thread_lock___exit___impl (3.15): exactly three
// positional arguments, checked before the release.
func lock___exit__(ts *ThreadState, op Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "__exit__", len(args), 3, 3) {
		return NULL
	}
	return lock_PyThread_release_lock(ts, op)
}

const release_doc = "release($self, /)\n" +
	"--\n" +
	"\n" +
	"Release the lock.\n" +
	"\n" +
	"Allows another thread that is blocked waiting for\n" +
	"the lock to acquire the lock.  The lock must be in the locked state,\n" +
	"but it needn't be locked by the same thread that unlocks it."

const release_lock_doc = "release_lock($self, /)\n" +
	"--\n" +
	"\n" +
	"An obsolete synonym of release()."

const lock_exit_doc = "__exit__($self, exc_type, exc_value, exc_tb, /)\n" +
	"--\n" +
	"\n" +
	"Release the lock."

func lock_locked_lock(ts *ThreadState, op Value) Value {
	self := lockobject_CAST(op)
	return PyBool_FromLong(PyMutex_IsLocked(&self.lock))
}

const locked_doc = "locked($self, /)\n" +
	"--\n" +
	"\n" +
	"Return whether the lock is in the locked state."

const locked_lock_doc = "locked_lock($self, /)\n" +
	"--\n" +
	"\n" +
	"An obsolete synonym of locked()."

func lock_repr(ts *ThreadState, op Value) Value {
	self := lockobject_CAST(op)
	state := "unlocked"
	if PyMutex_IsLocked(&self.lock) {
		state = "locked"
	}
	return PyUnicode_FromFormat(ts, "<%s %s object at %p>",
		state, Py_TYPE(op).TpName, op)
}

// HAVE_FORK
func lock__at_fork_reinit(ts *ThreadState, op Value) Value {
	self := lockobject_CAST(op)
	_PyMutex_at_fork_reinit(&self.lock)
	return Py_None
}

func lock_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	base_tp := &lock_type

	if (type_ == base_tp || isFunc(type_.TpInit, base_tp.TpInit)) &&
		!_PyArg_NoPositional(ts, "lock", args) {
		return NULL
	}
	if (type_ == base_tp || isFunc(type_.TpInit, base_tp.TpInit)) &&
		!_PyArg_NoKeywords(ts, "lock", kwargs) {
		return NULL
	}
	// orochi: lock_new_impl allocates with type->tp_alloc; lock is not a
	// base type, so newlockobject makes the same object.
	return newlockobject(ts, thread_state_by_type(type_))
}

var lock_methods = []PyMethodDef{
	{MlName: "acquire_lock", MlMeth: methFastcallKw(_thread_lock_acquire_lock),
		MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: acquire_lock_doc},
	{MlName: "acquire", MlMeth: methFastcallKw(_thread_lock_acquire),
		MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: acquire_doc},
	{MlName: "release_lock", MlMeth: methNoargs(lock_PyThread_release_lock),
		MlFlags: METH_NOARGS, MlDoc: release_lock_doc},
	{MlName: "release", MlMeth: methNoargs(lock_PyThread_release_lock),
		MlFlags: METH_NOARGS, MlDoc: release_doc},
	{MlName: "locked_lock", MlMeth: methNoargs(lock_locked_lock),
		MlFlags: METH_NOARGS, MlDoc: locked_lock_doc},
	{MlName: "locked", MlMeth: methNoargs(lock_locked_lock),
		MlFlags: METH_NOARGS, MlDoc: locked_doc},
	{MlName: "__enter__", MlMeth: methNoargs(lock___enter__),
		MlFlags: METH_NOARGS, MlDoc: enter_doc},
	{MlName: "__exit__", MlMeth: methFastcall(lock___exit__),
		MlFlags: METH_FASTCALL, MlDoc: lock_exit_doc},
	// HAVE_FORK (the last entry, which init drops on Windows)
	{MlName: "_at_fork_reinit", MlMeth: methNoargs(lock__at_fork_reinit),
		MlFlags: METH_NOARGS},
}

const lock_doc = "lock()\n" +
	"--\n" +
	"\n" +
	"A lock object is a synchronization primitive.  To create a lock,\n" +
	"call threading.Lock().  Methods are:\n" +
	"\n" +
	"acquire() -- lock the lock, possibly blocking until it can be obtained\n" +
	"release() -- unlock of the lock\n" +
	"locked() -- test whether the lock is currently locked\n" +
	"\n" +
	"A lock is not owned by the thread that locked it; another thread may\n" +
	"unlock it.  A thread attempting to lock a lock that it has already locked\n" +
	"will block until another thread unlocks it.  Deadlocks may ensue."

// lock_type is the type of lock_type_spec (orochi: a static type, see the
// top of the file).
var lock_type TypeObject

/* Recursive lock objects */

type rlockobject struct {
	Object
	lock _PyRecursiveMutex

	// orochi: the list of weak references of Py_TPFLAGS_MANAGED_WEAKREF
	// (see the top of the file).
	weakreflist *weakrefList
}

func rlockobject_CAST(op Value) *rlockobject { return cast[rlockobject](op.O) }

func rlock_locked_impl(self *rlockobject) bool {
	return PyMutex_IsLocked(&self.lock.mutex)
}

func rlock_acquire(ts *ThreadState, op Value, args []Value, kwnames *TupleObject) Value {
	self := rlockobject_CAST(op)
	var timeout PyTime_t

	if lock_acquire_parse_args(ts, args, kwnames, &_thread_lock_acquire_parser, &timeout) < 0 {
		return NULL
	}

	r := _PyRecursiveMutex_LockTimed(ts, &self.lock, timeout,
		_PY_LOCK_PYTHONLOCK|_PY_LOCK_HANDLE_SIGNALS|_PY_LOCK_DETACH)
	if r == PY_LOCK_INTR {
		return NULL
	}
	if r == PY_LOCK_FAILURE && PyErr_Occurred(ts) != nil {
		return NULL
	}

	return PyBool_FromLong(r == PY_LOCK_ACQUIRED)
}

const rlock_acquire_doc = "acquire($self, /, blocking=True, timeout=-1)\n" +
	"--\n" +
	"\n" +
	"Lock the lock.\n" +
	"\n" +
	"`blocking` indicates whether we should wait\n" +
	"for the lock to be available or not.  If `blocking` is False\n" +
	"and another thread holds the lock, the method will return False\n" +
	"immediately.  If `blocking` is True and another thread holds\n" +
	"the lock, the method will wait for the lock to be released,\n" +
	"take it and then return True.\n" +
	"(note: the blocking operation is interruptible.)\n" +
	"\n" +
	"In all other cases, the method will return True immediately.\n" +
	"Precisely, if the current thread already holds the lock, its\n" +
	"internal counter is simply incremented. If nobody holds the lock,\n" +
	"the lock is taken and its internal counter initialized to 1."

const rlock_enter_doc = "__enter__($self, /)\n" +
	"--\n" +
	"\n" +
	"Lock the lock."

func rlock_release(ts *ThreadState, op Value) Value {
	self := rlockobject_CAST(op)
	if _PyRecursiveMutex_TryUnlock(ts, &self.lock) < 0 {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"cannot release un-acquired lock")
		return NULL
	}
	return Py_None
}

// rlock___enter__ is _thread_RLock___enter___impl (3.15): acquire with no
// argument conversion, as a METH_NOARGS method.
func rlock___enter__(ts *ThreadState, op Value) Value {
	self := rlockobject_CAST(op)
	r := _PyRecursiveMutex_LockTimed(ts, &self.lock, _PyTime_FromSeconds(-1),
		_PY_LOCK_PYTHONLOCK|_PY_LOCK_HANDLE_SIGNALS|_PY_LOCK_DETACH)
	if r == PY_LOCK_INTR {
		return NULL
	}
	if r == PY_LOCK_FAILURE && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyBool_FromLong(r == PY_LOCK_ACQUIRED)
}

// rlock___exit__ is _thread_RLock___exit___impl (3.15): exactly three
// positional arguments, checked before the release.
func rlock___exit__(ts *ThreadState, op Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "__exit__", len(args), 3, 3) {
		return NULL
	}
	return rlock_release(ts, op)
}

const rlock_release_doc = "release($self, /)\n" +
	"--\n" +
	"\n" +
	"Release the lock.\n" +
	"\n" +
	"Allows another thread that is blocked waiting for the lock\n" +
	"to acquire the lock.  The lock must be in the locked state,\n" +
	"and must be locked by the same thread that unlocks it; otherwise a\n" +
	"`RuntimeError` is raised.\n" +
	"\n" +
	"Do note that if the lock was acquire()d several times in a row by\n" +
	"the current thread, release() needs to be called as many times for\n" +
	"the lock to be available for other threads."

const rlock_exit_doc = "__exit__($self, exc_type, exc_value, exc_tb, /)\n" +
	"--\n" +
	"\n" +
	"Release the lock."

func rlock_locked(ts *ThreadState, op Value) Value {
	self := rlockobject_CAST(op)
	is_locked := rlock_locked_impl(self)
	return PyBool_FromLong(is_locked)
}

const rlock_locked_doc = "locked($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a boolean indicating whether this object is locked right now."

// rlock_owner returns the identifier of the thread that owns self, 0 for
// none: C's self->lock.thread (orochi: the owner is a thread state, see
// lock.go).
func rlock_owner(self *rlockobject) PyThread_ident_t {
	if t := self.lock.thread.Load(); t != nil {
		return t.threadId
	}
	return 0
}

// rlock_owner_tstate returns the owner of a recursive mutex whose thread
// has the identifier owner: C stores the identifier. orochi: the owner is
// a thread state (lock.go): ts when owner is the identifier of its thread,
// which is threading.Condition's use, else the thread state of the
// interpreter whose thread has that identifier, nil (no owner) for 0, and
// for an identifier of no thread state a thread state of its own that no
// thread runs, so that, as in CPython, no thread owns the lock and its
// repr still shows the owner.
func rlock_owner_tstate(ts *ThreadState, owner PyThread_ident_t) *ThreadState {
	if owner == PyThread_get_thread_ident_ex(ts) {
		return ts
	}
	if owner == 0 {
		return nil
	}
	interp := ts.interp
	var found *ThreadState
	with_head_lock(interp, func() {
		for t := interp.threads.head; t != nil; t = t.next {
			if t.threadId == owner {
				found = t
				break
			}
		}
	})
	if found == nil {
		found = &ThreadState{interp: interp, threadId: owner}
	}
	return found
}

// rlock_acquire_restore is _thread_RLock__acquire_restore_impl (3.15):
// a METH_O method whose state argument it parses itself.
func rlock_acquire_restore(ts *ThreadState, op Value, state Value) Value {
	self := rlockobject_CAST(op)
	var owner PyThread_ident_t
	var count int

	if !PyArg_Parse(ts, state, "(n"+Py_PARSE_THREAD_IDENT_T+"):_acquire_restore",
		&count, &owner) {
		return NULL
	}

	// orochi: a thread that never releases the lock does not keep the
	// thread of a Run whose cancellation's grace has ended.
	if _PyRecursiveMutex_LockCancel(ts, &self.lock, _PY_LOCK_CANCEL_HARD) < 0 {
		return NULL
	}
	self.lock.thread.Store(rlock_owner_tstate(ts, owner))
	self.lock.level = uint(count) - 1
	return Py_None
}

const rlock_acquire_restore_doc = "_acquire_restore($self, state, /)\n" +
	"--\n" +
	"\n" +
	"For internal use by `threading.Condition`."

func rlock_release_save(ts *ThreadState, op Value) Value {
	self := rlockobject_CAST(op)

	if !_PyRecursiveMutex_IsLockedByCurrentThread(ts, &self.lock) {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"cannot release un-acquired lock")
		return NULL
	}

	owner := rlock_owner(self)
	count := int(self.lock.level + 1)
	self.lock.level = 0 // ensure the unlock releases the lock
	_PyRecursiveMutex_Unlock(ts, &self.lock)
	return PyTuple_Pack(PyLong_FromSsize_t(count), PyLong_FromUnsignedLongLong(owner)) // Py_BuildValue("nK", ...)
}

const rlock_release_save_doc = "_release_save($self, /)\n" +
	"--\n" +
	"\n" +
	"For internal use by `threading.Condition`."

func rlock_recursion_count(ts *ThreadState, op Value) Value {
	self := rlockobject_CAST(op)
	if _PyRecursiveMutex_IsLockedByCurrentThread(ts, &self.lock) {
		return PyLong_FromSize_t(self.lock.level + 1)
	}
	return PyLong_FromLong(0)
}

const rlock_recursion_count_doc = "_recursion_count($self, /)\n" +
	"--\n" +
	"\n" +
	"For internal use by reentrancy checks."

func rlock_is_owned(ts *ThreadState, op Value) Value {
	self := rlockobject_CAST(op)
	owned := _PyRecursiveMutex_IsLockedByCurrentThread(ts, &self.lock)
	return PyBool_FromLong(owned)
}

const rlock_is_owned_doc = "_is_owned($self, /)\n" +
	"--\n" +
	"\n" +
	"For internal use by `threading.Condition`."

func rlock_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	base_tp := &rlock_type

	// A subclass with an __init__ of its own takes any arguments.
	if (type_ == base_tp || isFunc(type_.TpInit, base_tp.TpInit)) &&
		!_PyArg_NoPositional(ts, "RLock", args) {
		return NULL
	}
	if (type_ == base_tp || isFunc(type_.TpInit, base_tp.TpInit)) &&
		!_PyArg_NoKeywords(ts, "RLock", kwds) {
		return NULL
	}
	op := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	if op.IsNULL() {
		return NULL
	}
	// self->lock = (_PyRecursiveMutex){0}: the new object is zeroed.
	return op
}

func rlock_repr(ts *ThreadState, op Value) Value {
	self := rlockobject_CAST(op)
	owner := rlock_owner(self)
	locked := rlock_locked_impl(self)
	var count uint
	if locked {
		count = self.lock.level + 1
	} else {
		count = 0
	}
	state := "unlocked"
	if locked {
		state = "locked"
	}
	return PyUnicode_FromFormat(ts,
		"<%s %s object owner=%"+PY_FORMAT_THREAD_IDENT_T+" count=%zu at %p>",
		state,
		Py_TYPE(op).TpName, owner,
		count, op)
}

// HAVE_FORK
func rlock__at_fork_reinit(ts *ThreadState, op Value) Value {
	self := rlockobject_CAST(op)
	// self->lock = (_PyRecursiveMutex){0};
	_PyMutex_at_fork_reinit(&self.lock.mutex)
	self.lock.thread.Store(nil)
	self.lock.level = 0
	return Py_None
}

var rlock_methods = []PyMethodDef{
	{MlName: "acquire", MlMeth: methFastcallKw(rlock_acquire),
		MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: rlock_acquire_doc},
	{MlName: "release", MlMeth: methNoargs(rlock_release),
		MlFlags: METH_NOARGS, MlDoc: rlock_release_doc},
	{MlName: "locked", MlMeth: methNoargs(rlock_locked),
		MlFlags: METH_NOARGS, MlDoc: rlock_locked_doc},
	{MlName: "_is_owned", MlMeth: methNoargs(rlock_is_owned),
		MlFlags: METH_NOARGS, MlDoc: rlock_is_owned_doc},
	{MlName: "_acquire_restore", MlMeth: methO(rlock_acquire_restore),
		MlFlags: METH_O, MlDoc: rlock_acquire_restore_doc},
	{MlName: "_release_save", MlMeth: methNoargs(rlock_release_save),
		MlFlags: METH_NOARGS, MlDoc: rlock_release_save_doc},
	{MlName: "_recursion_count", MlMeth: methNoargs(rlock_recursion_count),
		MlFlags: METH_NOARGS, MlDoc: rlock_recursion_count_doc},
	{MlName: "__enter__", MlMeth: methNoargs(rlock___enter__),
		MlFlags: METH_NOARGS, MlDoc: rlock_enter_doc},
	{MlName: "__exit__", MlMeth: methFastcall(rlock___exit__),
		MlFlags: METH_FASTCALL, MlDoc: rlock_exit_doc},
	// HAVE_FORK (the last entry, which init drops on Windows)
	{MlName: "_at_fork_reinit", MlMeth: methNoargs(rlock__at_fork_reinit),
		MlFlags: METH_NOARGS},
}

// rlock_type is the type of rlock_type_spec (orochi: a static type, see
// the top of the file).
var rlock_type TypeObject

// newlockobject returns a new lock. orochi: it takes the state of the
// module rather than the module (see the top of the file).
func newlockobject(ts *ThreadState, state *thread_module_state) Value {
	type_ := state.lock_type
	op := PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	if op.IsNULL() {
		return NULL
	}
	// self->lock = (PyMutex){0}: the new object is zeroed.
	return op
}

/* Thread-local objects */

/* Quick overview:

   We need to be able to reclaim reference cycles as soon as possible
   (both when a thread is being terminated, or a thread-local object
    becomes unreachable from user data).  Constraints:
   - it must not be possible for thread-state dicts to be involved in
     reference cycles (otherwise the cyclic GC will refuse to consider
     objects referenced from a reachable thread-state dict, even though
     local_dealloc would clear them)
   - the death of a thread-state dict must still imply destruction of the
     corresponding local dicts in all thread-local objects.

   Our implementation uses small "localdummy" objects in order to break
   the reference chain. These trivial objects are hashable (using the
   default scheme of identity hashing) and weakrefable.

   Each thread-state holds two separate localdummy objects:

   - `threading_local_key` is used as a key to retrieve the locals dictionary
     for the thread in any `threading.local` object.
   - `threading_local_sentinel` is used to signal when a thread is being
     destroyed. Consequently, the associated thread-state must hold the only
     reference.

   Each `threading.local` object contains a dict mapping localdummy keys to
   locals dicts and a set containing weak references to localdummy
   sentinels. Each sentinel weak reference has a callback that removes itself
   and the locals dict for the key from the `threading.local` object when
   called.

   Therefore:
   - The thread-state only holds strong references to localdummy objects, which
     cannot participate in cycles.
   - Only outside objects (application- or library-level) hold strong
     references to the thread-local objects.
   - As soon as thread-state's sentinel dummy is destroyed the callbacks for
     all weakrefs attached to the sentinel are called, and destroy the
     corresponding local dicts from thread-local objects.
   - As soon as a thread-local object is destroyed, its local dicts are
     destroyed.
   - The GC can do its work correctly when a thread-local object is dangling,
     without any interference from the thread-state dicts.

   This dual key arrangement is necessary to ensure that `threading.local`
   values can be retrieved from finalizers. If we were to only keep a mapping
   of localdummy weakrefs to locals dicts it's possible that the weakrefs would
   be cleared before finalizers were called (GC currently clears weakrefs that
   are garbage before invoking finalizers), causing lookups in finalizers to
   fail.
*/

type localdummyobject struct {
	Object
	weakreflist *weakrefList /* List of weak references to self */
}

// localdummy_dealloc is the deallocation of a localdummy: it clears its
// weak references and calls their callbacks. orochi: there is no
// deallocation; PyThreadState_Clear calls it for the sentinel of a thread
// state, which the thread state holds the only reference to (see the top
// of the file).
func localdummy_dealloc(ts *ThreadState, op Value) {
	// FT_CLEAR_WEAKREFS(op, self->weakreflist)
	PyObject_ClearWeakRefs(ts, op)
}

// local_dummy_type is the type of local_dummy_type_spec (orochi: a static
// type, see the top of the file).
var local_dummy_type TypeObject

type localobject struct {
	Object
	args        *TupleObject
	kw          *DictObject
	weakreflist *weakrefList /* List of weak references to self */
	/* A {localdummy -> localdict} dict */
	localdicts Value
	/* A set of weakrefs to thread sentinels localdummies*/
	thread_watchdogs Value
}

func localobject_CAST(op Value) *localobject { return cast[localobject](op.O) }

var wr_callback_def = PyMethodDef{
	MlName: "clear_locals", MlMeth: methO(clear_locals), MlFlags: METH_O,
}

/* Create a weakref to the sentinel localdummy for the current thread */
func create_sentinel_wr(ts *ThreadState, self *localobject) Value {
	tstate := ts // PyThreadState_Get()

	/* We use a weak reference to self in the callback closure
	   in order to avoid spurious reference cycles */
	self_wr := PyWeakref_NewRef(ts, valueOf(self), NULL)
	if self_wr.IsNULL() {
		return NULL
	}

	args := PyTuple_New(2)
	args.ObItem[0] = self_wr                  // PyTuple_SET_ITEM(args, 0, self_wr)
	args.ObItem[1] = tstate.threadingLocalKey // PyTuple_SET_ITEM(args, 1, ...)

	cb := PyCFunction_NewEx(&wr_callback_def, args.value(), NULL) // PyCFunction_New
	if cb.IsNULL() {
		return NULL
	}

	wr := PyWeakref_NewRef(ts, tstate.threadingLocalSentinel, cb)

	return wr
}

func local_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kw *DictObject) Value {
	var self *localobject
	var op, localsdict, sentinel_wr Value
	var state *thread_module_state

	if isFunc(type_.TpInit, PyBaseObject_Type.TpInit) {
		rc := 0
		if args != nil {
			rc = PyObject_IsTrue(ts, args.value())
		}
		if rc == 0 && kw != nil {
			rc = PyObject_IsTrue(ts, kw.value())
		}
		if rc != 0 {
			if rc > 0 {
				PyErr_SetString(ts, PyExc_TypeError,
					"Initialization arguments are not supported")
			}
			return NULL
		}
	}

	// orochi: PyType_GetModuleByDef (see the top of the file).
	state = thread_state_by_type(type_)

	op = PyType_GenericAlloc(ts, type_, 0) // type->tp_alloc(type, 0)
	if op.IsNULL() {
		return NULL
	}
	self = localobject_CAST(op)

	// gh-128691: Use deferred reference counting for thread-locals to avoid
	// contention on the shared object.
	// orochi: no reference counts (see the top of the file).

	self.args = args
	self.kw = kw

	self.localdicts = PyDict_New()
	if self.localdicts.IsNULL() {
		goto err
	}

	self.thread_watchdogs = PySet_New(ts, NULL)
	if self.thread_watchdogs.IsNULL() {
		goto err
	}

	if create_localsdict(ts, self, state, &localsdict, &sentinel_wr) < 0 {
		goto err
	}

	return op

err:
	return NULL
}

/* Create the TLS key and sentinel if they don't exist */
func create_localdummies(ts *ThreadState, state *thread_module_state) int {
	tstate := ts // _PyThreadState_GET()

	if !tstate.threadingLocalKey.IsNULL() {
		return 0
	}

	ld_type := state.local_dummy_type
	tstate.threadingLocalKey = PyType_GenericAlloc(ts, ld_type, 0) // ld_type->tp_alloc(ld_type, 0)
	if tstate.threadingLocalKey.IsNULL() {
		return -1
	}

	tstate.threadingLocalSentinel = PyType_GenericAlloc(ts, ld_type, 0)
	if tstate.threadingLocalSentinel.IsNULL() {
		tstate.threadingLocalKey = NULL
		return -1
	}

	return 0
}

/*
Insert a localsdict and sentinel weakref for the current thread, placing

	strong references in localsdict and sentinel_wr, respectively.
*/
func create_localsdict(ts *ThreadState, self *localobject, state *thread_module_state,
	localsdict *Value, sentinel_wr *Value) int {
	tstate := ts // _PyThreadState_GET()
	ldict := NULL
	wr := NULL

	if create_localdummies(ts, state) < 0 {
		goto err
	}

	/* Create and insert the locals dict and sentinel weakref */
	ldict = PyDict_New()
	if ldict.IsNULL() {
		goto err
	}

	if PyDict_SetItem(ts, self.localdicts, tstate.threadingLocalKey,
		ldict) < 0 {
		goto err
	}

	wr = create_sentinel_wr(ts, self)
	if wr.IsNULL() {
		exc := PyErr_GetRaisedException(ts)
		if PyDict_DelItem(ts, self.localdicts,
			tstate.threadingLocalKey) < 0 {
			PyErr_FormatUnraisable(ts, "Exception ignored while deleting "+
				"thread local of %R", valueOf(self))
		}
		PyErr_SetRaisedException(ts, exc)
		goto err
	}

	if PySet_Add(ts, self.thread_watchdogs, wr) < 0 {
		exc := PyErr_GetRaisedException(ts)
		if PyDict_DelItem(ts, self.localdicts,
			tstate.threadingLocalKey) < 0 {
			PyErr_FormatUnraisable(ts, "Exception ignored while deleting "+
				"thread local of %R", valueOf(self))
		}
		PyErr_SetRaisedException(ts, exc)
		goto err
	}

	*localsdict = ldict
	*sentinel_wr = wr
	return 0

err:
	return -1
}

/*
Return a strong reference to the locals dict for the current thread,

	creating it if necessary.
*/
func _ldict(ts *ThreadState, self *localobject, state *thread_module_state) Value {
	if create_localdummies(ts, state) < 0 {
		return NULL
	}

	/* Check if a localsdict already exists */
	var ldict Value
	tstate := ts // _PyThreadState_GET()
	if PyDict_GetItemRef(ts, self.localdicts, tstate.threadingLocalKey,
		&ldict) < 0 {
		return NULL
	}
	if !ldict.IsNULL() {
		return ldict
	}

	/* threading.local hasn't been instantiated for this thread */
	var wr Value
	if create_localsdict(ts, self, state, &ldict, &wr) < 0 {
		return NULL
	}

	/* run __init__ if we're a subtype of `threading.local` */
	if !isFunc(Py_TYPE(valueOf(self)).TpInit, PyBaseObject_Type.TpInit) &&
		Py_TYPE(valueOf(self)).TpInit(ts, valueOf(self), self.args, self.kw) < 0 {
		/* we need to get rid of ldict from thread so
		   we create a new one the next time we do an attr
		   access */
		exc := PyErr_GetRaisedException(ts)
		if PyDict_DelItem(ts, self.localdicts,
			tstate.threadingLocalKey) < 0 {
			PyErr_FormatUnraisable(ts, "Exception ignored while deleting "+
				"thread local of %R", valueOf(self))
		}
		if PySet_Discard(ts, self.thread_watchdogs, wr) < 0 {
			PyErr_FormatUnraisable(ts, "Exception ignored while discarding "+
				"thread watchdog of %R", valueOf(self))
		}
		PyErr_SetRaisedException(ts, exc)
		return NULL
	}

	return ldict
}

// local_setattro_name and local_getattro_name are local_setattro and
// local_getattro for a name that is not a str: they return with the exception
// set, or with the value of local_getattro.
// orochi: tp_getattro and tp_setattro take a str, so the wrappers of
// __getattribute__, __setattr__ and __delattr__ call these for a name of
// another type. The generic functions that C goes on to raise the TypeError.
func local_setattro_name(ts *ThreadState, op, name Value) {
	if _ldict(ts, localobject_CAST(op), thread_state_by_type(Py_TYPE(op))).IsNULL() {
		return
	}
	switch PyObject_RichCompareBool(ts, name, _Py_ID.__dict__.value(), Py_EQ) {
	case 0:
		attrNameError(ts, name)
	case 1:
		PyErr_Format(ts, PyExc_AttributeError,
			"'%.100s' object attribute %R is read-only",
			Py_TYPE(op).TpName, name)
	}
}

func local_getattro_name(ts *ThreadState, op, name Value) Value {
	state := thread_state_by_type(Py_TYPE(op))
	ldict := _ldict(ts, localobject_CAST(op), state)
	if ldict.IsNULL() {
		return NULL
	}
	switch PyObject_RichCompareBool(ts, name, _Py_ID.__dict__.value(), Py_EQ) {
	case 1:
		return ldict
	case -1:
		return NULL
	}
	if Py_IS_TYPE(op, state.local_type) {
		/* Optimization: just look in dict ourselves */
		var value Value
		if PyDict_GetItemRef(ts, ldict, name, &value) != 0 {
			// found or error
			return value
		}
	}
	return attrNameError(ts, name)
}

func local_setattro(ts *ThreadState, op Value, name *StrObject, v Value) int {
	self := localobject_CAST(op)
	// orochi: PyType_GetModuleByDef (see the top of the file).
	state := thread_state_by_type(Py_TYPE(op))

	var r, st int
	ldict := _ldict(ts, self, state)
	if ldict.IsNULL() {
		goto err
	}

	r = PyObject_RichCompareBool(ts, name.value(), _Py_ID.__dict__.value(), Py_EQ)
	if r == -1 {
		goto err
	}
	if r == 1 {
		PyErr_Format(ts, PyExc_AttributeError,
			"'%.100s' object attribute %R is read-only",
			Py_TYPE(op).TpName, name.value())
		goto err
	}

	st = _PyObject_GenericSetAttrWithDict(ts, op, name, v, asDict(ldict))
	return st

err:
	return -1
}

// local_type is the type of local_type_spec (orochi: a static type, see
// the top of the file).
var local_type TypeObject

func local_getattro(ts *ThreadState, op Value, name *StrObject) Value {
	self := localobject_CAST(op)
	// orochi: PyType_GetModuleByDef (see the top of the file).
	state := thread_state_by_type(Py_TYPE(op))

	ldict := _ldict(ts, self, state)
	if ldict.IsNULL() {
		return NULL
	}

	r := PyObject_RichCompareBool(ts, name.value(), _Py_ID.__dict__.value(), Py_EQ)
	if r == 1 {
		return ldict
	}
	if r == -1 {
		return NULL
	}

	if !Py_IS_TYPE(op, state.local_type) {
		/* use generic lookup for subtypes */
		res := _PyObject_GenericGetAttrWithDict(ts, op, name, asDict(ldict), false)
		return res
	}

	/* Optimization: just look in dict ourselves */
	var value Value
	if PyDict_GetItemRef(ts, ldict, name.value(), &value) != 0 {
		// found or error
		return value
	}

	/* Fall back on generic to get __class__ and __dict__ */
	res := _PyObject_GenericGetAttrWithDict(ts, op, name, asDict(ldict), false)
	return res
}

/*
Called when a dummy is destroyed, indicating that the owning thread is being

	cleared.
*/
func clear_locals(ts *ThreadState, locals_and_key, dummyweakref Value) Value {
	localweakref := PyTuple_GetItem(ts, locals_and_key, 0)
	selfv := _PyWeakref_GET_REF(localweakref)
	if selfv.IsNULL() {
		return Py_None
	}
	self := localobject_CAST(selfv)

	/* If the thread-local object is still alive and not being cleared,
	   remove the corresponding local dict */
	if !self.localdicts.IsNULL() {
		key := PyTuple_GetItem(ts, locals_and_key, 1)
		if PyDict_Pop(ts, self.localdicts, key, nil) < 0 {
			PyErr_FormatUnraisable(ts, "Exception ignored while clearing "+
				"thread local %R", selfv)
		}
	}
	if !self.thread_watchdogs.IsNULL() {
		if PySet_Discard(ts, self.thread_watchdogs, dummyweakref) < 0 {
			PyErr_FormatUnraisable(ts, "Exception ignored while clearing "+
				"thread local %R", selfv)
		}
	}

	return Py_None
}

/* Module functions */

func thread_daemon_threads_allowed(ts *ThreadState, module Value) Value {
	interp := ts.interp
	if interp.featureFlags&Py_RTFLAGS_DAEMON_THREADS != 0 {
		return Py_True
	} else {
		return Py_False
	}
}

const daemon_threads_allowed_doc = "daemon_threads_allowed($module, /)\n" +
	"--\n" +
	"\n" +
	"Return True if daemon threads are allowed in the current interpreter,\n" +
	"and False otherwise.\n"

func do_start_new_thread(ts *ThreadState, state *thread_module_state, func_ Value, args *TupleObject,
	kwargs *DictObject, handle *ThreadHandle, daemon int) int {
	interp := ts.interp
	if !_PyInterpreterState_HasFeature(interp, Py_RTFLAGS_THREADS) {
		PyErr_SetString(ts, PyExc_RuntimeError,
			"thread is not supported for isolated subinterpreters")
		return -1
	}
	if _PyInterpreterState_GetFinalizing(interp) != nil {
		PyErr_SetString(ts, PyExc_PythonFinalizationError,
			"can't create new thread at interpreter shutdown")
		return -1
	}

	if daemon == 0 {
		// Add the handle before starting the thread to avoid adding a handle
		// to a thread that has already finished (i.e. if the thread finishes
		// before the call to `ThreadHandle_start()` below returns).
		add_to_shutdown_handles(interp, state, handle)
	}

	if ThreadHandle_start(ts, handle, func_, args, kwargs, daemon) < 0 {
		if daemon == 0 {
			remove_from_shutdown_handles(interp, handle)
		}
		return -1
	}

	return 0
}

func thread_PyThread_start_new_thread(ts *ThreadState, module Value, fargs *TupleObject) Value {
	var func_, args, kwargs Value
	state := get_thread_state(module)

	if !PyArg_UnpackTuple(ts, fargs, "start_new_thread", 2, 3,
		&func_, &args, &kwargs) {
		return NULL
	}
	if !PyCallable_Check(func_) {
		PyErr_SetString(ts, PyExc_TypeError,
			"first arg must be callable")
		return NULL
	}
	if !PyTuple_Check(args) {
		PyErr_SetString(ts, PyExc_TypeError,
			"2nd arg must be a tuple")
		return NULL
	}
	if !kwargs.IsNULL() && !PyDict_Check(kwargs) {
		PyErr_SetString(ts, PyExc_TypeError,
			"optional 3rd arg must be a dictionary")
		return NULL
	}

	auditKwargs := kwargs
	if auditKwargs.IsNULL() {
		auditKwargs = Py_None
	}
	if PySys_Audit(ts, "_thread.start_new_thread",
		func_, args, auditKwargs) < 0 {
		return NULL
	}

	handle := ThreadHandle_new()

	var kwdict *DictObject
	if !kwargs.IsNULL() {
		kwdict = asDict(kwargs)
	}
	st := do_start_new_thread(ts, state, func_, asTuple(args), kwdict, handle /*daemon=*/, 1)
	if st < 0 {
		return NULL
	}
	ident := ThreadHandle_ident(ts, handle)
	return PyLong_FromUnsignedLongLong(ident)
}

const start_new_thread_doc = "start_new_thread($module, function, args, kwargs={}, /)\n" +
	"--\n" +
	"\n" +
	"Start a new thread and return its identifier.\n" +
	"\n" +
	"The thread will call the function with positional arguments from the\n" +
	"tuple args and keyword arguments taken from the optional dictionary\n" +
	"kwargs.  The thread exits when the function returns; the return value\n" +
	"is ignored.  The thread will also exit when the function raises an\n" +
	"unhandled exception; a stack trace will be printed unless the exception\n" +
	"is SystemExit."

const start_new_doc = "start_new($module, function, args, kwargs={}, /)\n" +
	"--\n" +
	"\n" +
	"An obsolete synonym of start_new_thread()."

func thread_PyThread_start_joinable_thread(ts *ThreadState, module Value, fargs *TupleObject,
	fkwargs *DictObject) Value {
	keywords := []string{"function", "handle", "daemon"}
	func_ := NULL
	daemon := 1
	state := get_thread_state(module)
	hobj := NULL
	if !PyArg_ParseTupleAndKeywords(ts, fargs, fkwargs,
		"O|Op:start_joinable_thread", keywords,
		&func_, &hobj, &daemon) {
		return NULL
	}

	if !PyCallable_Check(func_) {
		PyErr_SetString(ts, PyExc_TypeError,
			"thread function must be callable")
		return NULL
	}

	if hobj.IsNULL() {
		hobj = Py_None
	} else if !Is(hobj, Py_None) && !Py_IS_TYPE(hobj, state.thread_handle_type) {
		PyErr_SetString(ts, PyExc_TypeError, "'handle' must be a _ThreadHandle")
		return NULL
	}

	if PySys_Audit(ts, "_thread.start_joinable_thread", func_, daemon,
		hobj) < 0 {
		return NULL
	}

	if Is(hobj, Py_None) {
		h := PyThreadHandleObject_new(ts, state.thread_handle_type)
		if h == nil {
			return NULL
		}
		hobj = valueOf(h)
	}

	args := PyTuple_New(0)
	st := do_start_new_thread(ts, state, func_, args,
		/*kwargs=*/ nil, PyThreadHandleObject_CAST(hobj).handle, daemon)
	if st < 0 {
		return NULL
	}
	return hobj
}

const start_joinable_doc = "start_joinable_thread($module, /, function, handle=None, daemon=True)\n" +
	"--\n" +
	"\n" +
	"*For internal use only*: start a new thread.\n" +
	"\n" +
	"Like start_new_thread(), this starts a new thread calling the given function.\n" +
	"Unlike start_new_thread(), this returns a handle object with methods to join\n" +
	"or detach the given thread.\n" +
	"This function is not for third-party code, please use the\n" +
	"`threading` module instead. During finalization the runtime will not wait for\n" +
	"the thread to exit if daemon is True. If handle is provided it must be a\n" +
	"newly created thread._ThreadHandle instance."

func thread_PyThread_exit_thread(ts *ThreadState, self Value) Value {
	PyErr_SetNone(ts, PyExc_SystemExit)
	return NULL
}

const exit_doc = "exit($module, /)\n" +
	"--\n" +
	"\n" +
	"This is synonymous to ``raise SystemExit''.  It will cause the current\n" +
	"thread to exit silently unless the exception is caught."

const exit_thread_doc = "exit_thread($module, /)\n" +
	"--\n" +
	"\n" +
	"An obsolete synonym of exit()."

func thread_PyThread_interrupt_main(ts *ThreadState, self Value, args *TupleObject) Value {
	signum := 2 // SIGINT
	if !PyArg_ParseTuple(ts, args, "|i:signum", &signum) {
		return NULL
	}

	if PyErr_SetInterruptEx(ts.interp, signum) != 0 {
		PyErr_SetString(ts, PyExc_ValueError, "signal number out of range")
		return NULL
	}
	return Py_None
}

const interrupt_doc = "interrupt_main($module, signum=signal.SIGINT, /)\n" +
	"--\n" +
	"\n" +
	"Simulate the arrival of the given signal in the main thread,\n" +
	"where the corresponding signal handler will be executed.\n" +
	"If *signum* is omitted, SIGINT is assumed.\n" +
	"A subthread can use this function to interrupt the main thread.\n" +
	"\n" +
	"Note: the default signal handler for SIGINT raises ``KeyboardInterrupt``."

func thread_PyThread_allocate_lock(ts *ThreadState, module Value) Value {
	return newlockobject(ts, get_thread_state(module))
}

const allocate_lock_doc = "allocate_lock($module, /)\n" +
	"--\n" +
	"\n" +
	"Create a new lock object. See help(type(threading.Lock())) for\n" +
	"information about locks."

const allocate_doc = "allocate($module, /)\n" +
	"--\n" +
	"\n" +
	"An obsolete synonym of allocate_lock()."

func thread_get_ident(ts *ThreadState, self Value) Value {
	ident := PyThread_get_thread_ident_ex(ts)
	if ident == PYTHREAD_INVALID_THREAD_ID {
		PyErr_SetString(ts, ThreadError(), "no current thread ident")
		return NULL
	}
	return PyLong_FromUnsignedLongLong(ident)
}

const get_ident_doc = "get_ident($module, /)\n" +
	"--\n" +
	"\n" +
	"Return a non-zero integer that uniquely identifies the current thread\n" +
	"amongst other threads that exist simultaneously.\n" +
	"This may be used to identify per-thread resources.\n" +
	"Even though on some platforms threads identities may appear to be\n" +
	"allocated consecutive numbers starting at 1, this behavior should not\n" +
	"be relied upon, and the number should be seen purely as a magic cookie.\n" +
	"A thread's identity may be reused for another thread after it exits."

// PY_HAVE_THREAD_NATIVE_ID
func thread_get_native_id(ts *ThreadState, self Value) Value {
	native_id := PyThread_get_thread_native_id(ts)
	return PyLong_FromUnsignedLong(native_id)
}

const get_native_id_doc = "get_native_id($module, /)\n" +
	"--\n" +
	"\n" +
	"Return a non-negative integer identifying the thread as reported\n" +
	"by the OS (kernel). This may be used to uniquely identify a\n" +
	"particular thread within a system."

func thread__count(ts *ThreadState, self Value) Value {
	interp := ts.interp
	return PyLong_FromSsize_t(int(interp.threads.count.Load()))
}

const _count_doc = "_count($module, /)\n" +
	"--\n" +
	"\n" +
	"Return the number of currently running Python threads, excluding\n" +
	"the main thread. The returned number comprises all threads created\n" +
	"through `start_new_thread()` as well as `threading.Thread`, and not\n" +
	"yet finished.\n" +
	"\n" +
	"This function is meant for internal and specialized purposes only.\n" +
	"In most applications `threading.enumerate()` should be used instead."

func thread_stack_size(ts *ThreadState, self Value, args *TupleObject) Value {
	var old_size uintptr
	new_size := 0
	var rc int

	if !PyArg_ParseTuple(ts, args, "|n:stack_size", &new_size) {
		return NULL
	}

	const (
		_PyOS_MIN_STACK_SIZE = 2048 * 8 * 3 // Include/internal/pycore_pythonrun.h
		SYSTEM_PAGE_SIZE     = 4 * 1024     // Include/internal/pycore_obmalloc.h
	)
	min_size := _PyOS_MIN_STACK_SIZE + SYSTEM_PAGE_SIZE
	if new_size != 0 && new_size < min_size {
		PyErr_Format(ts, PyExc_ValueError,
			"size must be at least %zi bytes", min_size)
		return NULL
	}

	old_size = PyThread_get_stacksize(ts)

	rc = PyThread_set_stacksize(ts, uintptr(new_size))
	if rc == -1 {
		PyErr_Format(ts, PyExc_ValueError,
			"size not valid: %zd bytes",
			new_size)
		return NULL
	}
	if rc == -2 {
		PyErr_SetString(ts, ThreadError(),
			"setting stack size not supported")
		return NULL
	}

	return PyLong_FromSsize_t(int(old_size))
}

const stack_size_doc = "stack_size($module, size=0, /)\n" +
	"--\n" +
	"\n" +
	"Return the thread stack size used when creating new threads.  The\n" +
	"optional size argument specifies the stack size (in bytes) to be used\n" +
	"for subsequently created threads, and must be 0 (use platform or\n" +
	"configured default) or a positive integer value of at least 32,768 (32k).\n" +
	"If changing the thread stack size is unsupported, a ThreadError\n" +
	"exception is raised.  If the specified size is invalid, a ValueError\n" +
	"exception is raised, and the stack size is unmodified.  32k bytes\n" +
	" currently the minimum supported stack size value to guarantee\n" +
	"sufficient stack space for the interpreter itself.\n" +
	"\n" +
	"Note that some platforms may have particular restrictions on values for\n" +
	"the stack size, such as requiring a minimum stack size larger than 32 KiB or\n" +
	"requiring allocation in multiples of the system memory page size\n" +
	"- platform documentation should be referred to for more information\n" +
	"(4 KiB pages are common; using multiples of 4096 for the stack size is\n" +
	"the suggested approach in the absence of more specific information)."

func thread_excepthook_file(ts *ThreadState, file, exc_type, exc_value,
	exc_traceback, thread Value) int {
	/* print(f"Exception in thread {thread.name}:", file=file) */
	if PyFile_WriteString(ts, "Exception in thread ", file) < 0 {
		return -1
	}

	name := NULL
	if !Is(thread, Py_None) {
		if PyObject_GetOptionalAttr(ts, thread, _Py_ID.name.value(), &name) < 0 {
			return -1
		}
	}
	if !name.IsNULL() {
		if PyFile_WriteObject(ts, name, file, Py_PRINT_RAW) < 0 {
			return -1
		}
	} else {
		ident := PyThread_get_thread_ident_ex(ts)
		str := PyUnicode_FromFormat(ts, "%"+PY_FORMAT_THREAD_IDENT_T, ident)
		if !str.IsNULL() {
			if PyFile_WriteObject(ts, str, file, Py_PRINT_RAW) < 0 {
				return -1
			}
		} else {
			PyErr_Clear(ts)

			if PyFile_WriteString(ts, "<failed to get thread name>", file) < 0 {
				return -1
			}
		}
	}

	if PyFile_WriteString(ts, ":\n", file) < 0 {
		return -1
	}

	/* Display the traceback */
	_PyErr_Display(ts, file, exc_type, exc_value, exc_traceback)

	/* Call file.flush() */
	if _PyFile_Flush(ts, file) < 0 {
		return -1
	}

	return 0
}

const ExceptHookArgs__doc__ = "ExceptHookArgs\n" +
	"\n" +
	"Type used to pass arguments to threading.excepthook."

var ExceptHookArgs_fields = []PyStructSequence_Field{
	{Name: "exc_type", Doc: "Exception type"},
	{Name: "exc_value", Doc: "Exception value"},
	{Name: "exc_traceback", Doc: "Exception traceback"},
	{Name: "thread", Doc: "Thread"},
}

var ExceptHookArgs_desc = PyStructSequence_Desc{
	Name:        "_thread._ExceptHookArgs",
	Doc:         ExceptHookArgs__doc__,
	Fields:      ExceptHookArgs_fields,
	NInSequence: 4,
}

func thread_excepthook(ts *ThreadState, module, args Value) Value {
	state := get_thread_state(module)

	if !Py_IS_TYPE(args, state.excepthook_type) {
		PyErr_SetString(ts, PyExc_TypeError,
			"_thread.excepthook argument type "+
				"must be ExceptHookArgs")
		return NULL
	}

	/* Borrowed reference */
	exc_type := PyStructSequence_GET_ITEM(args, 0)
	if Is(exc_type, typeValue(PyExc_SystemExit)) {
		/* silently ignore SystemExit */
		return Py_None
	}

	/* Borrowed references */
	exc_value := PyStructSequence_GET_ITEM(args, 1)
	exc_tb := PyStructSequence_GET_ITEM(args, 2)
	thread := PyStructSequence_GET_ITEM(args, 3)

	var file Value
	if _PySys_GetOptionalAttr(ts, _Py_ID.stderr.value(), &file) < 0 {
		return NULL
	}
	if file.IsNULL() || Is(file, Py_None) {
		if Is(thread, Py_None) {
			/* do nothing if sys.stderr is None and thread is None */
			return Py_None
		}

		file = PyObject_GetAttrString(ts, thread, "_stderr")
		if file.IsNULL() {
			return NULL
		}
		if Is(file, Py_None) {
			/* do nothing if sys.stderr is None and sys.stderr was None
			   when the thread was created */
			return Py_None
		}
	}

	res := thread_excepthook_file(ts, file, exc_type, exc_value, exc_tb,
		thread)
	if res < 0 {
		return NULL
	}

	return Py_None
}

const excepthook_doc = "_excepthook($module, args, /)\n" +
	"--\n" +
	"\n" +
	"Handle uncaught Thread.run() exception."

func thread__is_main_interpreter(ts *ThreadState, module Value) Value {
	interp := ts.interp
	return PyBool_FromLong(_Py_IsMainInterpreter(interp))
}

const thread__is_main_interpreter_doc = "_is_main_interpreter($module, /)\n" +
	"--\n" +
	"\n" +
	"Return True if the current interpreter is the main Python interpreter."

func thread_shutdown(ts *ThreadState, self Value) Value {
	ident := PyThread_get_thread_ident_ex(ts)
	state := get_thread_state(self)
	interp := ts.interp

	for {
		var handle *ThreadHandle

		// Find a thread that's not yet finished.
		with_head_lock(interp, func() {
			root := &state.shutdown_handles
			for node, next := root.next, root.next.next; node != root; node, next = next, next.next {
				cur := llist_data[ThreadHandle](node, unsafe.Offsetof(ThreadHandle{}.shutdown_node))
				if cur.ident.Load() != ident {
					handle = cur
					break
				}
			}
		})

		if handle == nil {
			// No more threads to wait on!
			break
		}

		// Wait for the thread to finish. If we're interrupted, such
		// as by a ctrl-c we print the error and exit early.
		if ThreadHandle_join(ts, handle, -1) < 0 {
			return NULL
		}
	}

	return Py_None
}

const shutdown_doc = "_shutdown($module, /)\n" +
	"--\n" +
	"\n" +
	"Wait for all non-daemon threads (other than the calling thread) to stop."

func thread__make_thread_handle(ts *ThreadState, module, identobj Value) Value {
	state := get_thread_state(module)
	if !PyLong_Check(identobj) {
		PyErr_SetString(ts, PyExc_TypeError, "ident must be an integer")
		return NULL
	}
	ident := PyLong_AsUnsignedLongLong(ts, identobj)
	if PyErr_Occurred(ts) != nil {
		return NULL
	}
	hobj := PyThreadHandleObject_new(ts, state.thread_handle_type)
	if hobj == nil {
		return NULL
	}
	PyMutex_Lock(ts, &hobj.handle.mutex)
	hobj.handle.ident.Store(ident)
	hobj.handle.state = THREAD_HANDLE_RUNNING
	PyMutex_Unlock(&hobj.handle.mutex)
	return valueOf(hobj)
}

const thread__make_thread_handle_doc = "_make_thread_handle($module, ident, /)\n" +
	"--\n" +
	"\n" +
	"Internal only. Make a thread handle for threads not spawned\n" +
	"by the _thread or threading module."

func thread__get_main_thread_ident(ts *ThreadState, module Value) Value {
	// orochi: _PyRuntime.main_thread is the one of the run of ts.
	return PyLong_FromUnsignedLongLong(ts.interp.runtime.mainThread)
}

const thread__get_main_thread_ident_doc = "_get_main_thread_ident($module, /)\n" +
	"--\n" +
	"\n" +
	"Internal only. Return a non-zero integer that uniquely identifies the main thread\n" +
	"of the main interpreter."

// _PYTHREAD_NAME_MAXLEN is the longest name of a thread, in bytes, that
// configure finds for the platform (0: none, as where C leaves it
// undefined).
var _PYTHREAD_NAME_MAXLEN = func() int {
	switch runtime.GOOS {
	case "linux", "android", "netbsd":
		return 15
	case "solaris", "illumos":
		return 31
	case "darwin", "ios":
		return 63
	case "freebsd":
		return 19
	case "openbsd":
		return 23
	case "windows":
		return 32766 // PC/pyconfig.h
	}
	return 0
}()

/*[clinic input]
_thread._get_name

Get the name of the current thread.
[clinic start generated code]*/

func _thread__get_name_impl(ts *ThreadState, module Value) Value {
	// orochi: the name that set_name kept in the thread state, as
	// pthread_getname_np returns it (see the top of the file).
	name := ts.threadName.get()

	return PyUnicode_DecodeFSDefault(ts, name)
}

/*[clinic input]
_thread.set_name

    name as name_obj: unicode

Set the name of the current thread.
[clinic start generated code]*/

func _thread_set_name_impl(ts *ThreadState, module, name_obj Value) Value {
	// Encode the thread name to the filesystem encoding using the "replace"
	// error handler
	encoding := ts.interp.fs_codec.encoding
	if encoding == "" {
		// orochi: an interpreter made without a configuration.
		encoding = "utf-8"
	}
	name_encoded := PyUnicode_AsEncodedString(ts, name_obj, cstr(encoding), cstr("replace"))
	if name_encoded.IsNULL() {
		return NULL
	}

	// _PYTHREAD_NAME_MAXLEN
	if _PYTHREAD_NAME_MAXLEN != 0 {
		// Truncate to _PYTHREAD_NAME_MAXLEN bytes + the NUL byte if needed
		if PyBytes_GET_SIZE(name_encoded) > _PYTHREAD_NAME_MAXLEN {
			truncated := PyBytes_FromStringAndSize(PyBytes_AS_STRING(name_encoded)[:_PYTHREAD_NAME_MAXLEN])
			name_encoded = truncated
		}
	}

	name := PyBytes_AS_STRING(name_encoded)
	// orochi: pthread_setname_np(name) names the OS thread; the thread state
	// keeps the name instead (see the top of the file), as the C string
	// that pthread_setname_np takes: up to its first NUL byte.
	if i := strings.IndexByte(name, 0); i >= 0 {
		name = name[:i]
	}
	ts.threadName.set(name)
	return Py_None
}

/* --- Modules/clinic/_threadmodule.c.h --------------------------------- */

const _thread__get_name__doc__ = "_get_name($module, /)\n" +
	"--\n" +
	"\n" +
	"Get the name of the current thread."

var _THREAD__GET_NAME_METHODDEF = PyMethodDef{
	MlName: "_get_name", MlMeth: methNoargs(_thread__get_name), MlFlags: METH_NOARGS,
	MlDoc: _thread__get_name__doc__,
}

func _thread__get_name(ts *ThreadState, module Value) Value {
	return _thread__get_name_impl(ts, module)
}

const _thread_set_name__doc__ = "set_name($module, /, name)\n" +
	"--\n" +
	"\n" +
	"Set the name of the current thread."

var _THREAD_SET_NAME_METHODDEF = PyMethodDef{
	MlName: "set_name", MlMeth: methFastcallKw(_thread_set_name), MlFlags: METH_FASTCALL | METH_KEYWORDS,
	MlDoc: _thread_set_name__doc__,
}

var _thread_set_name_parser = _PyArg_Parser{
	keywords: []string{"name"},
	fname:    "set_name",
}

func _thread_set_name(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var name_obj Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_thread_set_name_parser,
		/*minpos*/ 1 /*maxpos*/, 1 /*minkw*/, 0 /*varpos*/, false, argsbuf[:])
	if args == nil {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "set_name", "argument 'name'", "str", args[0])
		goto exit
	}
	name_obj = args[0]
	return_value = _thread_set_name_impl(ts, module, name_obj)

exit:
	return return_value
}

/* --- Modules/_threadmodule.c (continued) ------------------------------ */

var thread_methods = []PyMethodDef{
	{MlName: "start_new_thread", MlMeth: methVarargs(thread_PyThread_start_new_thread),
		MlFlags: METH_VARARGS, MlDoc: start_new_thread_doc},
	{MlName: "start_new", MlMeth: methVarargs(thread_PyThread_start_new_thread),
		MlFlags: METH_VARARGS, MlDoc: start_new_doc},
	{MlName: "start_joinable_thread", MlMeth: methVarargsKw(thread_PyThread_start_joinable_thread),
		MlFlags: METH_VARARGS | METH_KEYWORDS, MlDoc: start_joinable_doc},
	{MlName: "daemon_threads_allowed", MlMeth: methNoargs(thread_daemon_threads_allowed),
		MlFlags: METH_NOARGS, MlDoc: daemon_threads_allowed_doc},
	{MlName: "allocate_lock", MlMeth: methNoargs(thread_PyThread_allocate_lock),
		MlFlags: METH_NOARGS, MlDoc: allocate_lock_doc},
	{MlName: "allocate", MlMeth: methNoargs(thread_PyThread_allocate_lock),
		MlFlags: METH_NOARGS, MlDoc: allocate_doc},
	{MlName: "exit_thread", MlMeth: methNoargs(thread_PyThread_exit_thread),
		MlFlags: METH_NOARGS, MlDoc: exit_thread_doc},
	{MlName: "exit", MlMeth: methNoargs(thread_PyThread_exit_thread),
		MlFlags: METH_NOARGS, MlDoc: exit_doc},
	{MlName: "interrupt_main", MlMeth: methVarargs(thread_PyThread_interrupt_main),
		MlFlags: METH_VARARGS, MlDoc: interrupt_doc},
	{MlName: "get_ident", MlMeth: methNoargs(thread_get_ident),
		MlFlags: METH_NOARGS, MlDoc: get_ident_doc},
	// PY_HAVE_THREAD_NATIVE_ID
	{MlName: "get_native_id", MlMeth: methNoargs(thread_get_native_id),
		MlFlags: METH_NOARGS, MlDoc: get_native_id_doc},
	{MlName: "_count", MlMeth: methNoargs(thread__count),
		MlFlags: METH_NOARGS, MlDoc: _count_doc},
	{MlName: "stack_size", MlMeth: methVarargs(thread_stack_size),
		MlFlags: METH_VARARGS, MlDoc: stack_size_doc},
	{MlName: "_excepthook", MlMeth: methO(thread_excepthook),
		MlFlags: METH_O, MlDoc: excepthook_doc},
	{MlName: "_is_main_interpreter", MlMeth: methNoargs(thread__is_main_interpreter),
		MlFlags: METH_NOARGS, MlDoc: thread__is_main_interpreter_doc},
	{MlName: "_shutdown", MlMeth: methNoargs(thread_shutdown),
		MlFlags: METH_NOARGS, MlDoc: shutdown_doc},
	{MlName: "_make_thread_handle", MlMeth: methO(thread__make_thread_handle),
		MlFlags: METH_O, MlDoc: thread__make_thread_handle_doc},
	{MlName: "_get_main_thread_ident", MlMeth: methNoargs(thread__get_main_thread_ident),
		MlFlags: METH_NOARGS, MlDoc: thread__get_main_thread_ident_doc},
	_THREAD_SET_NAME_METHODDEF,
	_THREAD__GET_NAME_METHODDEF,
}

/* Initialization function */

// thread_module_exec fills in the module. orochi: C makes the types from
// their specs; here they are static (see the top of the file), made in
// init, and PyModule_AddType readies one if it is not ready yet.
func thread_module_exec(ts *ThreadState, module Value) int {
	// orochi: the state that C allocates with the module (m_size).
	PyModule_SetState(module, &thread_module_state{})
	state := get_thread_state(module)
	d := PyModule_GetDict(ts, module)

	// Initialize the C thread library
	PyThread_init_thread()

	// _ThreadHandle
	state.thread_handle_type = &ThreadHandle_Type
	if !_PyType_IsReady(state.thread_handle_type) && PyType_Ready(ts, state.thread_handle_type) < 0 {
		return -1
	}
	if PyDict_SetItemString(ts, d, "_ThreadHandle", typeValue(state.thread_handle_type)) < 0 {
		return -1
	}

	// Lock
	state.lock_type = &lock_type
	if PyModule_AddType(ts, module, state.lock_type) < 0 {
		return -1
	}
	// Old alias: lock -> LockType
	if PyDict_SetItemString(ts, d, "LockType", typeValue(state.lock_type)) < 0 {
		return -1
	}

	// RLock
	if PyModule_AddType(ts, module, &rlock_type) < 0 {
		return -1
	}

	// Local dummy
	state.local_dummy_type = &local_dummy_type
	if !_PyType_IsReady(state.local_dummy_type) && PyType_Ready(ts, state.local_dummy_type) < 0 {
		return -1
	}

	// Local
	state.local_type = &local_type
	if PyModule_AddType(ts, module, state.local_type) < 0 {
		return -1
	}

	// Add module attributes
	if PyDict_SetItemString(ts, d, "error", typeValue(ThreadError())) < 0 {
		return -1
	}

	// _ExceptHookArgs type
	state.excepthook_type = PyStructSequence_NewType(ts, &ExceptHookArgs_desc)
	if state.excepthook_type == nil {
		return -1
	}
	if PyModule_AddType(ts, module, state.excepthook_type) < 0 {
		return -1
	}

	// TIMEOUT_MAX
	timeout_max := float64(PY_TIMEOUT_MAX) * 1e-6
	time_max := PyTime_AsSecondsDouble(PyTime_MAX)
	timeout_max = min(timeout_max, time_max)
	// Round towards minus infinity
	timeout_max = math.Floor(timeout_max)

	if PyModule_Add(ts, module, "TIMEOUT_MAX",
		PyFloat_FromDouble(timeout_max)) < 0 {
		return -1
	}

	llist_init(&state.shutdown_handles)

	// _PYTHREAD_NAME_MAXLEN
	if _PYTHREAD_NAME_MAXLEN != 0 {
		if PyModule_AddIntConstant(ts, module, "_NAME_MAXLEN",
			int64(_PYTHREAD_NAME_MAXLEN)) < 0 {
			return -1
		}
	}

	return 0
}

// orochi: thread_module_traverse, thread_module_clear and
// thread_module_free: see the top of the file.

const thread_doc = "This module provides primitive operations to write multi-threaded programs.\n" +
	"The 'threading' module provides a more convenient interface."

// thread_module is the definition of the _thread module.
var thread_module = PyModuleDef{
	MName:    "_thread",
	MDoc:     thread_doc,
	MMethods: thread_methods,
	MExec:    thread_module_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__thread makes the _thread module.
func PyInit__thread(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &thread_module)
}

func init() {
	// HAVE_FORK is not defined on Windows (PC/pyconfig.h): the locks have
	// no _at_fork_reinit there, the last entry of their method tables.
	if runtime.GOOS == "windows" {
		lock_methods = lock_methods[:len(lock_methods)-1]
		rlock_methods = rlock_methods[:len(rlock_methods)-1]
	}

	// ThreadHandle_Type_slots and ThreadHandle_Type_spec.
	ThreadHandle_Type = TypeObject{
		TpName:      "_thread._ThreadHandle",
		specSlots:   true,
		TpBasicsize: 24, // sizeof(PyThreadHandleObject)
		TpRepr:      PyThreadHandleObject_repr,
		TpGetset:    ThreadHandle_getsetlist,
		TpMethods:   ThreadHandle_methods,
		TpNew:       PyThreadHandleObject_tp_new,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_HAVE_GC,
		layout:      layoutOf[PyThreadHandleObject](0),
	}

	// lock_type_slots and lock_type_spec.
	lock_type = TypeObject{
		TpName:      "_thread.lock",
		specSlots:   true,
		TpBasicsize: 24, // sizeof(lockobject)
		TpRepr:      lock_repr,
		TpDoc:       lock_doc,
		TpMethods:   lock_methods,
		TpNew:       lock_new,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_MANAGED_WEAKREF,
		layout: layoutOfWeak(0, func(o *lockobject) **weakrefList { return &o.weakreflist }),
	}

	// rlock_type_slots and rlock_type_spec.
	rlock_type = TypeObject{
		TpName:      "_thread.RLock",
		specSlots:   true,
		TpBasicsize: 40, // sizeof(rlockobject)
		TpRepr:      rlock_repr,
		TpMethods:   rlock_methods,
		// Py_tp_alloc: PyType_GenericAlloc
		TpNew: rlock_new,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE |
			Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_MANAGED_WEAKREF,
		layout: layoutOfWeak(0, func(o *rlockobject) **weakrefList { return &o.weakreflist }),
	}

	// local_dummy_type_slots and local_dummy_type_spec.
	local_dummy_type = TypeObject{
		TpName:           "_thread._localdummy",
		specSlots:        true,
		TpBasicsize:      24, // sizeof(localdummyobject)
		TpDoc:            "Thread-local dummy",
		TpWeaklistoffset: 16, // offsetof(localdummyobject, weakreflist): local_dummy_type_members
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_DISALLOW_INSTANTIATION |
			Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOfWeak(0, func(o *localdummyobject) **weakrefList { return &o.weakreflist }),
	}

	// local_type_slots and local_type_spec.
	local_type = TypeObject{
		TpName:           "_thread._local",
		specSlots:        true,
		TpBasicsize:      56, // sizeof(localobject)
		TpGetattro:       local_getattro,
		TpSetattro:       local_setattro,
		TpDoc:            "_local()\n--\n\nThread-local data",
		TpNew:            local_new,
		TpWeaklistoffset: 32, // offsetof(localobject, weakreflist): local_type_members
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC |
			Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOfWeak(0, func(o *localobject) **weakrefList { return &o.weakreflist }),
	}

	registerStaticType(&ThreadHandle_Type)
	registerStaticType(&lock_type)
	registerStaticType(&rlock_type)
	registerStaticType(&local_dummy_type)
	registerStaticType(&local_type)

	PyImport_AppendInittab("_thread", PyInit__thread)
}
