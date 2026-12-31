// Translates Python/lock.c and Python/parking_lot.c of CPython 3.15.3, with
// Include/cpython/lock.h, Include/internal/pycore_lock.h,
// Include/internal/pycore_parking_lot.h, Include/internal/pycore_semaphore.h,
// Include/internal/pycore_llist.h, the _PyOnceFlag of
// Include/cpython/modsupport.h and the PyLockStatus of Include/pythread.h:
// PyMutex, PyEvent, _PyOnceFlag and the recursive mutex (the import lock,
// _thread.RLock), and the parking lot where the threads that wait for them
// sleep.
//
// orochi: how this differs from CPython:
//   - There is no current thread state: the functions that may wait take
//     the thread state of the caller (nil for none). They detach it, dropping
//     the GIL while they wait, where CPython detaches the current thread
//     state (_PY_LOCK_DETACH, the detach of PyEvent_WaitTimed and of the
//     parking lot), if it is attached. The functions of _PyOnceFlag pass the
//     thread state to the function they call (_Py_once_fn_t).
//   - The owner of a _PyRecursiveMutex is the thread state that holds it, not
//     the identifier of its thread (CPython's PyThread_get_thread_ident_ex()):
//     a thread state belongs to one thread and has its identifier
//     (pystate_threads.go), and the import machinery reads whether the mutex
//     has an owner (impmodule.go, warnings.go).
//   - Go has no 8-bit atomics: the bits of PyMutex, PyEvent and _PyOnceFlag
//     are an atomic.Uint32 (C: uint8_t), of which only the low bits are used,
//     as in CPython.
//   - The parking lot keeps the address of the word a thread waits on as an
//     unsafe.Pointer (C: uintptr_t): Go moves the stacks of goroutines, never
//     objects of the heap, and the pointer kept puts the word in the heap. The
//     bucket is chosen from the address as in C. Its list of waiters is
//     pycore_llist.h's intrusive list; llist_data finds the struct of a node
//     with unsafe.Add, as _Py_CONTAINER_OF does.
//   - _PyRawMutex, the mutex of a bucket, is a sync.Mutex.
//   - The semaphore is the one CPython builds where it has no POSIX
//     semaphores with timed waits, as on darwin: a mutex, a condition
//     variable and a counter (PyMUTEX_T and PyCOND_T, ceval_gil.go), waiting
//     with pthread_cond_timedwait_relative_np. The branches of Windows and of
//     POSIX semaphores are left out. A signal that trips for the run of the
//     thread that handles signals ends the wait of that thread, as a
//     spurious wakeup of the condition variable (signalmodule_eintr.go), so
//     the wait gives Py_PARK_INTR, as a signal handler interrupting the wait
//     gives it in CPython, and the code above it handles the signal as
//     CPython's does (_PY_LOCK_HANDLE_SIGNALS, the joins of threads,
//     SimpleQueue.get). _PySemaphore_Wait and _PySemaphore_PlatformWait
//     take the interruption of the wait, which _PyParkingLot_Park takes
//     before it releases the GIL; the waits of the other threads are not
//     interrupted. Every signal ends the wait (eintr_start), as it wakes
//     darwin's condition variable whether its action has SA_RESTART or
//     not; on linux, CPython's semaphore (sem_clockwait) is restarted when
//     the action has SA_RESTART (signal.siginterrupt(sig, False)), where
//     orochi's wait ends as on darwin.
//   - MAX_SPIN_COUNT is 0, as in the build with the GIL, so _Py_yield is
//     never called and is left out.
//   - Left out: _PyRWMutex and _PySeqLock (the free-threaded build and the
//     type cache of that build use them), _PyRawMutex's own waiter list
//     (_PyRawMutex_LockSlow, _PyRawMutex_UnlockSlow) and fork
//     (_PyParkingLot_AfterFork, _PyRecursiveMutex_at_fork_reinit);
//     _PyMutex_at_fork_reinit stays for the _at_fork_reinit methods of
//     _thread's locks.

package vm

import (
	"sync"
	"sync/atomic"
	"unsafe"
)

/* --- Include/pythread.h ----------------------------------------------- */

// PyLockStatus is the result of an acquisition of a lock.
type PyLockStatus int

const (
	PY_LOCK_FAILURE  PyLockStatus = 0
	PY_LOCK_ACQUIRED PyLockStatus = 1
	PY_LOCK_INTR     PyLockStatus = 2
)

/* --- Include/cpython/lock.h ------------------------------------------- */

const (
	_Py_UNLOCKED = 0
	_Py_LOCKED   = 1
)

// A mutex that occupies one byte. The lock can be zero initialized to
// represent the unlocked state.
//
// Typical initialization:
//
//	PyMutex m = (PyMutex){0};
//
// Or initialize as global variables:
//
//	static PyMutex m;
//
// Typical usage:
//
//	PyMutex_Lock(&m);
//	...
//	PyMutex_Unlock(&m);
//
// The contents of the PyMutex are not part of the public API, but are
// described to aid in understanding the implementation and debugging. Only
// the two least significant bits are used. The remaining bits are always zero:
// 0b00: unlocked
// 0b01: locked
// 0b10: unlocked and has parked threads
// 0b11: locked and has parked threads
//
// orochi: the bits are an atomic.Uint32 (see the top of the file).
type PyMutex struct {
	_bits atomic.Uint32 // (private)
}

// Locks the mutex.
//
// If the mutex is currently locked, the calling thread will be parked until
// the mutex is unlocked. If the current thread holds the GIL, then the GIL
// will be released while the thread is parked.
//
// orochi: this is the inline _PyMutex_Lock, which the macro PyMutex_Lock
// names in CPython; its slow path is lock.c's exported PyMutex_Lock. ts is
// the thread state of the caller (nil for none).
func PyMutex_Lock(ts *ThreadState, m *PyMutex) {
	expected := uint32(_Py_UNLOCKED)
	if !m._bits.CompareAndSwap(expected, _Py_LOCKED) {
		_PyMutex_LockTimed(ts, m, -1, _PY_LOCK_DETACH) // lock.c's PyMutex_Lock
	}
}

// Unlocks the mutex.
//
// orochi: this is the inline _PyMutex_Unlock, which the macro
// PyMutex_Unlock names in CPython; its slow path is lock.c's exported
// PyMutex_Unlock.
func PyMutex_Unlock(m *PyMutex) {
	expected := uint32(_Py_LOCKED)
	if !m._bits.CompareAndSwap(expected, _Py_UNLOCKED) {
		if _PyMutex_TryUnlock(m) < 0 { // lock.c's PyMutex_Unlock
			Py_FatalError("unlocking mutex that is not locked")
		}
	}
}

// Checks if the mutex is currently locked.
func PyMutex_IsLocked(m *PyMutex) bool {
	return (m._bits.Load() & _Py_LOCKED) != 0
}

/* --- Include/internal/pycore_lock.h ----------------------------------- */

// _Py_UNLOCKED is defined as 0 and _Py_LOCKED as 1 in Include/cpython/lock.h
const (
	_Py_HAS_PARKED       = 2
	_Py_ONCE_INITIALIZED = 4
)

// PyMutex_LockFast locks m if it is unlocked and reports whether it did.
func PyMutex_LockFast(m *PyMutex) bool {
	expected := uint32(_Py_UNLOCKED)
	lock_bits := &m._bits
	return lock_bits.CompareAndSwap(expected, _Py_LOCKED)
}

// Re-initializes the mutex after a fork to the unlocked state.
func _PyMutex_at_fork_reinit(m *PyMutex) {
	m._bits.Store(0) // memset(m, 0, sizeof(*m))
}

// _PyLockFlags are the options of _PyMutex_LockTimed.
type _PyLockFlags int

const (
	// Do not detach/release the GIL when waiting on the lock.
	_Py_LOCK_DONT_DETACH _PyLockFlags = 0

	// Detach/release the GIL while waiting on the lock.
	_PY_LOCK_DETACH _PyLockFlags = 1

	// Handle signals if interrupted while waiting on the lock.
	_PY_LOCK_HANDLE_SIGNALS _PyLockFlags = 2

	// Fail if interrupted by a signal while waiting on the lock.
	_PY_FAIL_IF_INTERRUPTED _PyLockFlags = 4

	// Locking & unlocking this lock requires attached thread state.
	// If locking returns PY_LOCK_FAILURE, a Python exception *may* be raised.
	// (Intended for use with _PY_LOCK_HANDLE_SIGNALS and _PY_LOCK_DETACH.)
	_PY_LOCK_PYTHONLOCK _PyLockFlags = 8
	// orochi: fail when the interrupt of the cancellation of the Run of the
	// thread is raised while it waits on the lock (cancel.go), which it is
	// then; the signals are left alone. The thread is attached.
	_PY_LOCK_CANCEL _PyLockFlags = 1 << 8
	// orochi: as _PY_LOCK_CANCEL, but only once the grace of the
	// cancellation has ended.
	_PY_LOCK_CANCEL_HARD _PyLockFlags = 1 << 9
	// orochi: the caller has released the GIL of ts already, as C's code
	// that locks with _Py_LOCK_DONT_DETACH in a Py_BEGIN_ALLOW_THREADS: only
	// the end of the run of ts ends the wait (runtime_end.go).
	_PY_LOCK_DETACHED _PyLockFlags = 1 << 10
)

// Lock a mutex with additional options. See _PyLockFlags for details.
func PyMutex_LockFlags(ts *ThreadState, m *PyMutex, flags _PyLockFlags) {
	expected := uint32(_Py_UNLOCKED)
	if !m._bits.CompareAndSwap(expected, _Py_LOCKED) {
		_PyMutex_LockTimed(ts, m, -1, flags)
	}
}

// PyEvent is a one-time event notification
type PyEvent struct {
	v atomic.Uint32
}

// _PyRawMutex implements a word-sized mutex that that does not depend on the
// parking lot API, and therefore can be used in the parking lot
// implementation.
//
// orochi: a sync.Mutex (see the top of the file).
type _PyRawMutex = sync.Mutex

func _PyRawMutex_Lock(m *_PyRawMutex) { m.Lock() }

func _PyRawMutex_Unlock(m *_PyRawMutex) { m.Unlock() }

// Type signature for one-time initialization functions. The function should
// return 0 on success and -1 on failure.
//
// orochi: it takes the thread state of the caller of _PyOnceFlag_CallOnce.
type _Py_once_fn_t func(ts *ThreadState, arg any) int

// Calls `fn` once using `flag`. The `arg` is passed to the call to `fn`.
//
// Returns 0 on success and -1 on failure.
//
// If `fn` returns 0 (success), then subsequent calls immediately return 0.
// If `fn` returns -1 (failure), then subsequent calls will retry the call.
func _PyOnceFlag_CallOnce(ts *ThreadState, flag *_PyOnceFlag, fn _Py_once_fn_t, arg any) int {
	if flag.v.Load() == _Py_ONCE_INITIALIZED {
		return 0
	}
	return _PyOnceFlag_CallOnceSlow(ts, flag, fn, arg)
}

// A recursive mutex. The mutex should zero-initialized.
type _PyRecursiveMutex struct {
	mutex  PyMutex
	thread atomic.Pointer[ThreadState] // i.e., PyThread_get_thread_ident_ex(); orochi: see the top of the file
	level  uint                        // size_t
}

/* --- Include/cpython/modsupport.h ------------------------------------- */

// _PyOnceFlag is a flag for one-time initialization.
type _PyOnceFlag struct {
	v atomic.Uint32
}

/* --- Include/internal/pycore_llist.h ---------------------------------- */

// A doubly-linked list that can be embedded in a struct.
//
// Usage:
//
//	struct llist_node head = LLIST_INIT(head);
//	typedef struct {
//	    ...
//	    struct llist_node node;
//	    ...
//	} MyObj;
//
//	llist_insert_tail(&head, &obj->node);
//	llist_remove(&obj->node);
//
//	struct llist_node *node;
//	llist_for_each(node, &head) {
//	    MyObj *obj = llist_data(node, MyObj, node);
//	    ...
//	}
type llist_node struct {
	next *llist_node
	prev *llist_node
}

// Get the struct containing a node. orochi: C's macro takes the type and
// the member; here the type is the type argument and the member its offset
// (unsafe.Offsetof).
func llist_data[T any](node *llist_node, offset uintptr) *T {
	return (*T)(unsafe.Add(unsafe.Pointer(node), -int(offset)))
}

// orochi: llist_for_each and llist_for_each_safe are for loops: C's
//
//	llist_for_each(node, head)
//
// is
//
//	for node := head.next; node != head; node = node.next
//
// and C's llist_for_each_safe(node, head)
//
//	for node, next := head.next, head.next.next; node != head; node, next = next, next.next

func llist_init(head *llist_node) {
	head.next = head
	head.prev = head
}

// Returns 1 if the list is empty, 0 otherwise.
func llist_empty(head *llist_node) bool {
	return head.next == head
}

// Appends to the tail of the list.
func llist_insert_tail(head, node *llist_node) {
	node.prev = head.prev
	node.next = head
	head.prev.next = node
	head.prev = node
}

// Remove a node from the list.
func llist_remove(node *llist_node) {
	prev := node.prev
	next := node.next
	prev.next = next
	next.prev = prev
	node.prev = nil
	node.next = nil
}

// Append all nodes from head2 onto head1. head2 is left empty.
func llist_concat(head1, head2 *llist_node) {
	if !llist_empty(head2) {
		head1.prev.next = head2.next
		head2.next.prev = head1.prev
		head1.prev = head2.prev
		head2.prev.next = head1
		llist_init(head2)
	}
}

/* --- Include/internal/pycore_parking_lot.h ---------------------------- */

const (
	// The thread was unparked by another thread.
	Py_PARK_OK = 0

	// The value of `address` did not match `expected`.
	Py_PARK_AGAIN = -1

	// The thread was unparked due to a timeout.
	Py_PARK_TIMEOUT = -2

	// The thread was interrupted by a signal.
	Py_PARK_INTR = -3
)

// Callback for _PyParkingLot_Unpark:
//
// `arg` is the data of the same name provided to the _PyParkingLot_Unpark()
//
//	call.
//
// `park_arg` is the data provided to _PyParkingLot_Park() call or NULL if
//
//	no waiting thread was found.
//
// `has_more_waiters` is true if there are more threads waiting on the same
//
//	address. May be true in cases where threads are waiting on a different
//	address that map to the same internal bucket.
type _Py_unpark_fn_t func(arg any, park_arg any, has_more_waiters int)

/* --- Include/internal/pycore_semaphore.h ------------------------------ */

// _PySemaphore is a semaphore, which _PySemaphore_Wakeup posts and
// _PySemaphore_Wait waits on. orochi: the fallback of a mutex, a
// condition variable and a counter (see the top of the file).
type _PySemaphore struct {
	mutex   PyMUTEX_T
	cond    PyCOND_T
	counter int
}

/* --- Python/lock.c ---------------------------------------------------- */

// Lock implementation

// If a thread waits on a lock for longer than TIME_TO_BE_FAIR_NS (1 ms), then
// the unlocking thread directly hands off ownership of the lock. This avoids
// starvation.
const TIME_TO_BE_FAIR_NS PyTime_t = 1000 * 1000

// Spin for a bit before parking the thread. This is only enabled for
// `--disable-gil` builds because it is unlikely to be helpful if the GIL is
// enabled.
const MAX_SPIN_COUNT = 0

type mutex_entry struct {
	// The time after which the unlocking thread should hand off lock ownership
	// directly to the waiting thread. Written by the waiting thread.
	time_to_be_fair PyTime_t

	// Set to 1 if the lock was handed off. Written by the unlocking thread.
	handed_off int

	// orochi: the lock is not one of the program's (_PY_LOCK_PYTHONLOCK). A thread that
	// ends as it wakes, because the interpreter is finalized, passes it on: the thread
	// that finalizes the interpreter can need it. One of the program's stays locked, as
	// in CPython, where a thread that wants it then gets a PythonFinalizationError.
	native bool
}

// Lock a mutex with an optional timeout and additional options. See
// _PyLockFlags for details.
//
// orochi: ts is the thread state of the caller, nil for none (see the top
// of the file).
func _PyMutex_LockTimed(ts *ThreadState, m *PyMutex, timeout PyTime_t, flags _PyLockFlags) PyLockStatus {
	waiter := ts
	if (flags & _PY_LOCK_DETACHED) != 0 {
		ts = nil // no thread state is attached
	}
	v := m._bits.Load()
	if (v & _Py_LOCKED) == 0 {
		if m._bits.CompareAndSwap(v, v|_Py_LOCKED) {
			return PY_LOCK_ACQUIRED
		}
		v = m._bits.Load() // orochi: C's failed compare-exchange loads v
	}
	if timeout == 0 {
		return PY_LOCK_FAILURE
	}

	var now PyTime_t
	// silently ignore error: cannot report error to the caller
	_ = PyTime_MonotonicRaw(&now)
	var endtime PyTime_t = 0
	if timeout > 0 {
		endtime = _PyTime_Add(now, timeout)
	}

	entry := &mutex_entry{
		time_to_be_fair: now + TIME_TO_BE_FAIR_NS,
		handed_off:      0,
		native:          flags&_PY_LOCK_PYTHONLOCK == 0,
	}

	spin_count := 0
	for {
		if (v & _Py_LOCKED) == 0 {
			// The lock is unlocked. Try to grab it.
			if m._bits.CompareAndSwap(v, v|_Py_LOCKED) {
				return PY_LOCK_ACQUIRED
			}
			v = m._bits.Load()
			continue
		}

		if (v&_Py_HAS_PARKED) == 0 && spin_count < MAX_SPIN_COUNT {
			// Spin for a bit.
			// orochi: _Py_yield(): see the top of the file.
			spin_count++
			continue
		}

		if timeout == 0 {
			return PY_LOCK_FAILURE
		}
		if (flags&_PY_LOCK_PYTHONLOCK) != 0 && ts != nil && Py_IsFinalizing(ts) {
			// At this phase of runtime shutdown, only the finalization thread
			// can have attached thread state; others hang if they try
			// attaching. And since operations on this lock requires attached
			// thread state (_PY_LOCK_PYTHONLOCK), the finalization thread is
			// running this code, and no other thread can unlock.
			// Raise rather than hang. (_PY_LOCK_PYTHONLOCK allows raising
			// exceptons.)
			//
			// orochi: ts is nil for a caller without a thread state, which
			// has no exception to raise.
			PyErr_SetString(ts, PyExc_PythonFinalizationError,
				"cannot acquire lock at interpreter finalization")
			return PY_LOCK_FAILURE
		}

		// orochi: a wait that the cancellation interrupts at once does not
		// start.
		if flags&(_PY_LOCK_HANDLE_SIGNALS|_PY_LOCK_CANCEL|_PY_LOCK_CANCEL_HARD) != 0 && PyThreadState_CancelPending(ts) &&
			cancel_lock_wait(ts, flags) != 0 {
			return PY_LOCK_INTR
		}

		newv := v
		if (v & _Py_HAS_PARKED) == 0 {
			// We are the first waiter. Set the _Py_HAS_PARKED flag.
			newv = v | _Py_HAS_PARKED
			if !m._bits.CompareAndSwap(v, newv) {
				v = m._bits.Load()
				continue
			}
		}

		var detach int
		if (flags & _PY_LOCK_DETACH) != 0 {
			detach = 1
		}
		ret := parkingLotPark(ts, waiter, unsafe.Pointer(&m._bits), unsafe.Pointer(&newv), unsafe.Sizeof(newv), timeout,
			entry, detach)
		if ret == Py_PARK_OK {
			if entry.handed_off != 0 {
				// We own the lock now.
				return PY_LOCK_ACQUIRED
			}
		} else if ret == Py_PARK_INTR && (flags&_PY_LOCK_HANDLE_SIGNALS) != 0 {
			if Py_MakePendingCalls(ts) < 0 {
				return PY_LOCK_INTR
			}
		} else if ret == Py_PARK_INTR && (flags&_PY_FAIL_IF_INTERRUPTED) != 0 {
			return PY_LOCK_INTR
		} else if ret == Py_PARK_INTR && (flags&(_PY_LOCK_CANCEL|_PY_LOCK_CANCEL_HARD)) != 0 {
			if cancel_lock_wait(ts, flags) != 0 {
				return PY_LOCK_INTR
			}
		} else if ret == Py_PARK_TIMEOUT {
			return PY_LOCK_FAILURE
		}

		if timeout > 0 {
			timeout = _PyDeadline_Get(endtime)
			if timeout <= 0 {
				// Avoid negative values because those mean block forever.
				timeout = 0
			}
		}

		v = m._bits.Load()
	}
}

func mutex_unpark(arg any, park_arg any, has_more_waiters int) {
	m := arg.(*PyMutex)
	entry, _ := park_arg.(*mutex_entry)
	v := uint32(0)
	if entry != nil {
		var now PyTime_t
		// silently ignore error: cannot report error to the caller
		_ = PyTime_MonotonicRaw(&now)
		should_be_fair := now > entry.time_to_be_fair

		if should_be_fair {
			entry.handed_off = 1
		} else {
			entry.handed_off = 0
		}
		if should_be_fair {
			v |= _Py_LOCKED
		}
		if has_more_waiters != 0 {
			v |= _Py_HAS_PARKED
		}
	}
	m._bits.Store(v)
}

// Unlock a mutex, returns -1 if the mutex is not locked (used for improved
// error messages) otherwise returns 0.
func _PyMutex_TryUnlock(m *PyMutex) int {
	v := m._bits.Load()
	for {
		if (v & _Py_LOCKED) == 0 {
			// error: the mutex is not locked
			return -1
		} else if (v & _Py_HAS_PARKED) != 0 {
			// wake up a single thread
			_PyParkingLot_Unpark(unsafe.Pointer(&m._bits), mutex_unpark, m)
			return 0
		} else if m._bits.CompareAndSwap(v, _Py_UNLOCKED) {
			// fast-path: no waiters
			return 0
		}
		v = m._bits.Load()
	}
}

// orochi: _PyRawMutex_LockSlow and _PyRawMutex_UnlockSlow: see the top of
// the file.

// Check if the event is set without blocking. Returns 1 if the event is set or
// 0 otherwise.
func _PyEvent_IsSet(evt *PyEvent) bool {
	v := evt.v.Load()
	return v == _Py_LOCKED
}

// Set the event and notify any waiting threads.
func _PyEvent_Notify(evt *PyEvent) {
	v := evt.v.Swap(_Py_LOCKED)
	if v == _Py_UNLOCKED {
		// no waiters
		return
	} else if v == _Py_LOCKED {
		// event already set
		return
	} else {
		_PyParkingLot_UnparkAll(unsafe.Pointer(&evt.v))
	}
}

// Wait for the event to be set. If the event is already set, then this returns
// immediately.
func PyEvent_Wait(ts *ThreadState, evt *PyEvent) {
	for PyEvent_WaitTimed(ts, evt, -1, 1 /* detach */) == 0 {
	}
}

// Wait for the event to be set, or until the timeout expires. If the event is
// already set, then this returns immediately. Returns 1 if the event was set,
// and 0 if the timeout expired or thread was interrupted. If `detach` is
// true, then the thread will detach/release the GIL while waiting.
func PyEvent_WaitTimed(ts *ThreadState, evt *PyEvent, timeout_ns PyTime_t, detach int) int {
	for {
		v := evt.v.Load()
		if v == _Py_LOCKED {
			// event already set
			return 1
		}
		if v == _Py_UNLOCKED {
			if !evt.v.CompareAndSwap(v, _Py_HAS_PARKED) {
				continue
			}
		}

		expected := uint32(_Py_HAS_PARKED)
		_ = _PyParkingLot_Park(ts, unsafe.Pointer(&evt.v), unsafe.Pointer(&expected), unsafe.Sizeof(expected),
			timeout_ns, nil, detach)

		if evt.v.Load() == _Py_LOCKED {
			return 1
		}
		return 0
	}
}

func unlock_once(o *_PyOnceFlag, res int) int {
	// On success (res=0), we set the state to _Py_ONCE_INITIALIZED.
	// On failure (res=-1), we reset the state to _Py_UNLOCKED.
	var new_value uint32
	switch res {
	case -1:
		new_value = _Py_UNLOCKED
	case 0:
		new_value = _Py_ONCE_INITIALIZED
	default:
		Py_FatalError("invalid result from _PyOnceFlag_CallOnce")
	}

	old_value := o.v.Swap(new_value)
	if (old_value & _Py_HAS_PARKED) != 0 {
		// wake up anyone waiting on the once flag
		_PyParkingLot_UnparkAll(unsafe.Pointer(&o.v))
	}
	return res
}

// (private) slow path for one time initialization
func _PyOnceFlag_CallOnceSlow(ts *ThreadState, flag *_PyOnceFlag, fn _Py_once_fn_t, arg any) int {
	v := flag.v.Load()
	for {
		if v == _Py_UNLOCKED {
			if !flag.v.CompareAndSwap(v, _Py_LOCKED) {
				v = flag.v.Load()
				continue
			}
			res := fn(ts, arg)
			return unlock_once(flag, res)
		}

		if v == _Py_ONCE_INITIALIZED {
			return 0
		}

		// The once flag is initializing (locked).
		if (v & _Py_HAS_PARKED) == 0 {
			// We are the first waiter. Set the _Py_HAS_PARKED flag.
			new_value := v | _Py_HAS_PARKED
			if !flag.v.CompareAndSwap(v, new_value) {
				v = flag.v.Load()
				continue
			}
			v = new_value
		}

		// Wait for initialization to finish.
		_PyParkingLot_Park(ts, unsafe.Pointer(&flag.v), unsafe.Pointer(&v), unsafe.Sizeof(v), -1, nil, 1)
		v = flag.v.Load()
	}
}

func recursive_mutex_is_owned_by(m *_PyRecursiveMutex, tid *ThreadState) bool {
	return m.thread.Load() == tid
}

// _PyRecursiveMutex_IsLockedByCurrentThread reports whether ts holds m.
func _PyRecursiveMutex_IsLockedByCurrentThread(ts *ThreadState, m *_PyRecursiveMutex) bool {
	return recursive_mutex_is_owned_by(m, ts)
}

// _PyRecursiveMutex_Lock locks m for ts.
func _PyRecursiveMutex_Lock(ts *ThreadState, m *_PyRecursiveMutex) {
	thread := ts
	if recursive_mutex_is_owned_by(m, thread) {
		m.level++
		return
	}
	PyMutex_Lock(ts, &m.mutex)
	m.thread.Store(thread)
}

// _PyRecursiveMutex_LockCancel is orochi's: it locks m for ts, as
// _PyRecursiveMutex_Lock does, and returns 0; or -1, with m not locked and
// the interrupt raised, when the cancellation of the Run of ts interrupts
// the wait, as flags says (_PY_LOCK_CANCEL or _PY_LOCK_CANCEL_HARD). The
// locks that Python code takes and may never give back are waited for so:
// the import lock, the warnings lock and that of an RLock.
func _PyRecursiveMutex_LockCancel(ts *ThreadState, m *_PyRecursiveMutex, flags _PyLockFlags) int {
	if ts.cancel == nil {
		_PyRecursiveMutex_Lock(ts, m)
		return 0
	}
	if _PyRecursiveMutex_LockTimed(ts, m, -1, _PY_LOCK_DETACH|flags) != PY_LOCK_ACQUIRED {
		return -1
	}
	return 0
}

// _PyRecursiveMutex_LockTimed locks m for ts, waiting at most timeout
// nanoseconds (-1: for ever), with the options flags.
func _PyRecursiveMutex_LockTimed(ts *ThreadState, m *_PyRecursiveMutex, timeout PyTime_t, flags _PyLockFlags) PyLockStatus {
	thread := ts
	if recursive_mutex_is_owned_by(m, thread) {
		m.level++
		return PY_LOCK_ACQUIRED
	}
	s := _PyMutex_LockTimed(ts, &m.mutex, timeout, flags)
	if s == PY_LOCK_ACQUIRED {
		m.thread.Store(thread)
	}
	return s
}

// _PyRecursiveMutex_Unlock unlocks m, which ts holds.
func _PyRecursiveMutex_Unlock(ts *ThreadState, m *_PyRecursiveMutex) {
	if _PyRecursiveMutex_TryUnlock(ts, m) < 0 {
		Py_FatalError("unlocking a recursive mutex that is not " +
			"owned by the current thread")
	}
}

// _PyRecursiveMutex_TryUnlock unlocks m, or returns -1 when ts does not
// hold it.
func _PyRecursiveMutex_TryUnlock(ts *ThreadState, m *_PyRecursiveMutex) int {
	thread := ts
	if !recursive_mutex_is_owned_by(m, thread) {
		return -1
	}
	if m.level > 0 {
		m.level--
		return 0
	}
	m.thread.Store(nil)
	PyMutex_Unlock(&m.mutex)
	return 0
}

// _PyRecursiveMutex_TakeBack is orochi's. The finalization of an
// interpreter calls it once ts is the interpreter's only thread state
// (_Py_Finalize, Py_EndInterpreter), for the locks that Python code takes
// and gives back: the import lock and the warnings lock. When another
// thread holds m, or the unlock of its holder handed m to a thread that
// has not taken it yet, it unlocks m and wakes the threads that wait for
// it. Those threads never run again: they have ended, or they hang when
// they want the GIL (_PyThreadState_MustExit), as the woken ones do. So m
// would stay locked, and the finalizers that ts runs from here on take
// it: importlib's weakref callbacks and imports, and warnings. CPython
// waits for such a lock for ever there, as when a daemon thread holds the
// warnings lock at the end (gh-159485); for the locks of its buffered
// files, which daemon threads can hold too, it stops waiting at the end
// (_enter_buffered_busy).
func _PyRecursiveMutex_TakeBack(ts *ThreadState, m *_PyRecursiveMutex) {
	if !PyMutex_IsLocked(&m.mutex) || recursive_mutex_is_owned_by(m, ts) {
		return
	}
	m.thread.Store(nil)
	m.level = 0
	_PyMutex_at_fork_reinit(&m.mutex)
	_PyParkingLot_UnparkAll(unsafe.Pointer(&m.mutex._bits))
}

// orochi: _PyRWMutex and _PySeqLock: see the top of the file.

/* --- Python/parking_lot.c --------------------------------------------- */

type Bucket struct {
	// The mutex protects the waiter queue and the num_waiters counter.
	mutex _PyRawMutex

	// Linked list of `struct wait_entry` waiters in this bucket.
	root        llist_node
	num_waiters int
}

type wait_entry struct {
	park_arg     any
	addr         unsafe.Pointer // orochi: C's uintptr_t (see the top of the file)
	sema         _PySemaphore
	node         llist_node
	is_unparking bool
	gil          *_gil_runtime_state // orochi: that the thread takes when it is woken, or nil
}

// wakes tells the GIL of the waiter that it comes.
func (wait *wait_entry) wakes() {
	if wait.gil != nil {
		wait.gil.coming.Add(1)
	}
}

// Prime number to avoid correlations with memory addresses.
// We want this to be roughly proportional to the number of CPU cores
// to minimize contention on the bucket locks, but not too big to avoid
// wasting memory. The exact choice does not matter much.
const NUM_BUCKETS = 257

// Table of waiters (hashed by address)
var buckets = func() *[NUM_BUCKETS]Bucket {
	b := new([NUM_BUCKETS]Bucket)
	for i := range b {
		llist_init(&b[i].root) // BUCKET_INIT
	}
	return b
}()

func _PySemaphore_Init(sema *_PySemaphore) {
	// orochi: the branch of pthread_mutex_init and pthread_cond_init (see
	// the top of the file), which cannot fail here.
	sema.counter = 0
}

func _PySemaphore_Destroy(sema *_PySemaphore) {
	// orochi: pthread_mutex_destroy and pthread_cond_destroy: nothing to
	// free.
}

// orochi: e is the interruption of the wait (see the top of the file).
func _PySemaphore_PlatformWait(sema *_PySemaphore, timeout PyTime_t, e eintr) int {
	var res int
	// orochi: the branch of the condition variable, with
	// pthread_cond_timedwait_relative_np (see the top of the file).
	sema.mutex.Lock()
	err := 0
	if sema.counter == 0 {
		if timeout >= 0 {
			var ts timespec
			_PyTime_AsTimespec_clamp(timeout, &ts)
			err = pthread_cond_timedwait_relative_np(&sema.cond, &sema.mutex, &ts, e)
		} else {
			err = pthread_cond_wait(&sema.cond, &sema.mutex, e)
		}
	}
	if sema.counter > 0 {
		sema.counter--
		res = Py_PARK_OK
	} else if err != 0 {
		res = Py_PARK_TIMEOUT
	} else {
		res = Py_PARK_INTR
	}
	sema.mutex.Unlock()
	return res
}

// Puts the current thread to sleep until _PySemaphore_Wakeup() is called.
// If `detach` is true, then the thread will detach/release the GIL while
// sleeping.
//
// orochi: ts is the thread state of the caller, nil for none; e is the
// interruption of the wait, which the caller takes (eintr_start) before
// the GIL is released (see the top of the file).
func _PySemaphore_Wait(ts *ThreadState, sema *_PySemaphore, timeout PyTime_t, detach int, e eintr) int {
	var tstate *ThreadState
	if detach != 0 {
		tstate = ts
		if tstate != nil && _PyThreadState_IsAttached(tstate) {
			// Only detach if we are attached
			PyEval_ReleaseThread(tstate)
		} else {
			tstate = nil
		}
	}
	res := _PySemaphore_PlatformWait(sema, timeout, e)
	if tstate != nil {
		PyEval_AcquireThread(tstate)
	}
	return res
}

// Wakes up a single thread waiting on sema. Note that _PySemaphore_Wakeup()
// can be called before _PySemaphore_Wait().
func _PySemaphore_Wakeup(sema *_PySemaphore) {
	sema.mutex.Lock()
	sema.counter++
	PyCOND_SIGNAL(&sema.cond)
	sema.mutex.Unlock()
}

func enqueue(bucket *Bucket, address unsafe.Pointer, wait *wait_entry) {
	llist_insert_tail(&bucket.root, &wait.node)
	bucket.num_waiters++
}

func dequeue(bucket *Bucket, address unsafe.Pointer) *wait_entry {
	// find the first waiter that is waiting on `address`
	root := &bucket.root
	for node := root.next; node != root; node = node.next {
		wait := llist_data[wait_entry](node, unsafe.Offsetof(wait_entry{}.node))
		if wait.addr == address {
			llist_remove(node)
			bucket.num_waiters--
			wait.is_unparking = true
			return wait
		}
	}
	return nil
}

func dequeue_all(bucket *Bucket, address unsafe.Pointer, dst *llist_node) {
	// remove and append all matching waiters to dst
	root := &bucket.root
	for node, next := root.next, root.next.next; node != root; node, next = next, next.next {
		wait := llist_data[wait_entry](node, unsafe.Offsetof(wait_entry{}.node))
		if wait.addr == address {
			llist_remove(node)
			llist_insert_tail(dst, node)
			bucket.num_waiters--
			wait.is_unparking = true
		}
	}
}

// leave ends the wait of a thread that a mistake in orochi's own code ends before
// it has waited (orochi's; with_lock.go). The mutex can be one that other
// interpreters wait for too, as those of SQLite are: whoever unlocks it must not
// wake a thread that is gone. When that has happened, the next waiter gets the
// mutex.
func (wait *wait_entry) leave(bucket *Bucket) {
	unparked := false
	with_lock(&bucket.mutex, func() {
		if unparked = wait.is_unparking; !unparked {
			llist_remove(&wait.node)
			bucket.num_waiters--
		}
	})
	if entry, ok := wait.park_arg.(*mutex_entry); unparked && ok {
		wait.passOn(entry)
	}
}

// passOn gives the mutex that has woken a thread, which ends without it, to the next
// waiter.
func (wait *wait_entry) passOn(entry *mutex_entry) {
	// If another thread has the mutex, that one wakes the next.
	m := (*PyMutex)(wait.addr) // _bits is its only field
	if entry.handed_off != 0 || _PyMutex_LockTimed(nil, m, 0, _Py_LOCK_DONT_DETACH) == PY_LOCK_ACQUIRED {
		PyMutex_Unlock(m)
	}
}

// Checks that `*addr == *expected` (only works for 1, 2, 4, or 8 bytes)
//
// orochi: the words of orochi's waiters have 4 bytes (see the top of the
// file); the other sizes are read as C reads them.
func atomic_memcmp(addr, expected unsafe.Pointer, addr_size uintptr) bool {
	switch addr_size {
	case 4:
		return (*atomic.Uint32)(addr).Load() == *(*uint32)(expected)
	case 8:
		return (*atomic.Uint64)(addr).Load() == *(*uint64)(expected)
	default:
		panic("orochi: atomic_memcmp: unsupported size") // Py_UNREACHABLE()
	}
}

// Checks that `*address == *expected` and puts the thread to sleep until an
// unpark operation is called on the same `address`. Otherwise, the function
// returns `Py_PARK_AGAIN`. The comparison behaves like memcmp, but is
// performed atomically with respect to unpark operations.
//
// The `address_size` argument is the size of the data pointed to by the
// `address` and `expected` pointers (i.e., sizeof(*address)). It must be
// 1, 2, 4, or 8.
//
// The `timeout_ns` argument specifies the maximum amount of time to wait, with
// -1 indicating an infinite wait.
//
// `park_arg`, which can be NULL, is passed to the unpark operation.
//
// If `detach` is true, then the thread will detach/release the GIL while
// waiting.
//
// orochi: ts is the thread state of the caller, nil for none (see the top
// of the file).
func _PyParkingLot_Park(ts *ThreadState, addr, expected unsafe.Pointer, size uintptr,
	timeout_ns PyTime_t, park_arg any, detach int) int {
	return parkingLotPark(ts, ts, addr, expected, size, timeout_ns, park_arg, detach)
}

// parkingLotPark is _PyParkingLot_Park for the thread of waiter: when a
// memory fault ends the run of waiter (runtime_end.go), the wait ends, and
// the thread with it. Who would wake it can have ended before it could.
func parkingLotPark(ts, waiter *ThreadState, addr, expected unsafe.Pointer, size uintptr,
	timeout_ns PyTime_t, park_arg any, detach int) int {
	wait := &wait_entry{
		park_arg:     park_arg,
		addr:         addr,
		is_unparking: false,
	}
	if detach != 0 && ts != nil && _PyThreadState_IsAttached(ts) {
		wait.gil = ts.interp.ceval.gil
	}

	bucket := &buckets[uintptr(addr)%NUM_BUCKETS]

	parked, woken := false, false
	with_lock(&bucket.mutex, func() {
		if !atomic_memcmp(addr, expected, size) {
			return
		}
		_PySemaphore_Init(&wait.sema)
		enqueue(bucket, addr, wait)
		parked = true
	})
	if !parked {
		return Py_PARK_AGAIN
	}
	defer func() {
		if parked {
			wait.leave(bucket)
		} else if entry, ok := park_arg.(*mutex_entry); woken && ok && entry.native {
			wait.passOn(entry)
		}
	}()

	// orochi: a signal that trips from now on interrupts the wait of the
	// thread that handles signals (see the top of the file).
	e := eintr_start_lock(ts)
	e.end = run_end_event(waiter)
	var tstate *ThreadState
	if detach != 0 {
		tstate = ts
		if tstate != nil && _PyThreadState_IsAttached(tstate) {
			// Only detach if we are attached
			PyEval_SaveThreadToWait(tstate) // orochi: PyEval_ReleaseThread
		} else {
			tstate = nil
		}
	}

	res := _PySemaphore_Wait(ts, &wait.sema, timeout_ns, 0, e)
	if res == Py_PARK_OK {
		parked = false
		goto done
	}

	// timeout or interrupt
	with_lock(&bucket.mutex, func() {
		if !wait.is_unparking {
			llist_remove(&wait.node)
			bucket.num_waiters--
			parked = false
		}
	})
	if parked {
		// Another thread has started to unpark us. Wait until we process the
		// wakeup signal.
		for {
			// orochi: a signal that trips from now on interrupts it, and
			// the loop waits again, as in C.
			res = _PySemaphore_Wait(ts, &wait.sema, -1, 0, eintr_start_lock(ts))
			if res == Py_PARK_OK {
				break
			}
		}
		parked = false
	}

done:
	_PySemaphore_Destroy(&wait.sema)
	woken = res == Py_PARK_OK // until the thread goes on: it may end instead
	if tstate != nil {
		if res == Py_PARK_OK {
			wait.gil.coming.Add(-1) // it runs, and take_gil counts it if it waits
		}
		PyEval_AcquireThread(tstate)
	} else if e.end != nil && _PyThreadState_MustExit(waiter) {
		_PyThreadState_HangThread(waiter)
	}
	woken = false
	return res
}

// Unparks a single thread waiting on `address`.
//
// Note that fn() is called regardless of whether a thread was unparked. If
// no threads are waiting on `address` then the `park_arg` argument to fn()
// will be NULL.
func _PyParkingLot_Unpark(addr unsafe.Pointer, fn _Py_unpark_fn_t, arg any) {
	bucket := &buckets[uintptr(addr)%NUM_BUCKETS]

	// Find the first waiter that is waiting on `addr`
	var waiter *wait_entry
	with_lock(&bucket.mutex, func() {
		waiter = dequeue(bucket, addr)
		if waiter != nil {
			has_more_waiters := 0
			if bucket.num_waiters > 0 {
				has_more_waiters = 1
			}
			fn(arg, waiter.park_arg, has_more_waiters)
		} else {
			fn(arg, nil, 0)
		}
	})

	if waiter != nil {
		// Wakeup the waiter outside of the bucket lock
		waiter.wakes()
		_PySemaphore_Wakeup(&waiter.sema)
	}
}

// Unparks all threads waiting on `address`.
func _PyParkingLot_UnparkAll(addr unsafe.Pointer) {
	var head llist_node
	llist_init(&head) // LLIST_INIT(head)
	bucket := &buckets[uintptr(addr)%NUM_BUCKETS]

	with_lock(&bucket.mutex, func() { dequeue_all(bucket, addr, &head) })

	for node, next := head.next, head.next.next; node != &head; node, next = next, next.next {
		waiter := llist_data[wait_entry](node, unsafe.Offsetof(wait_entry{}.node))
		llist_remove(node)
		waiter.wakes()
		_PySemaphore_Wakeup(&waiter.sema)
	}
}

// orochi: _PyParkingLot_AfterFork: see the top of the file.
