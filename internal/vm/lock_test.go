package vm

// Tests of lock.go: PyMutex, PyEvent, _PyOnceFlag, _PyRecursiveMutex and
// the parking lot, used by goroutines with thread states that are not
// attached (nil, or thread states of no interpreter), so that they never
// detach.

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"
)

const lockTestMs = PyTime_t(1000 * 1000) // a millisecond in PyTime_t

func TestPyMutexLockUnlock(t *testing.T) {
	var m PyMutex
	if PyMutex_IsLocked(&m) {
		t.Fatal("a new mutex is locked")
	}
	PyMutex_Lock(nil, &m)
	if !PyMutex_IsLocked(&m) {
		t.Fatal("PyMutex_Lock left the mutex unlocked")
	}
	if PyMutex_LockFast(&m) {
		t.Fatal("PyMutex_LockFast locked a locked mutex")
	}
	if r := _PyMutex_LockTimed(nil, &m, 0, _Py_LOCK_DONT_DETACH); r != PY_LOCK_FAILURE {
		t.Fatalf("_PyMutex_LockTimed(0) of a locked mutex = %d", r)
	}
	PyMutex_Unlock(&m)
	if PyMutex_IsLocked(&m) {
		t.Fatal("PyMutex_Unlock left the mutex locked")
	}
	if !PyMutex_LockFast(&m) {
		t.Fatal("PyMutex_LockFast failed on an unlocked mutex")
	}
	if _PyMutex_TryUnlock(&m) != 0 {
		t.Fatal("_PyMutex_TryUnlock of a locked mutex failed")
	}
	if _PyMutex_TryUnlock(&m) != -1 {
		t.Fatal("_PyMutex_TryUnlock of an unlocked mutex succeeded")
	}
	if r := _PyMutex_LockTimed(nil, &m, 0, _Py_LOCK_DONT_DETACH); r != PY_LOCK_ACQUIRED {
		t.Fatalf("_PyMutex_LockTimed(0) of an unlocked mutex = %d", r)
	}
	_PyMutex_at_fork_reinit(&m)
	if PyMutex_IsLocked(&m) {
		t.Fatal("_PyMutex_at_fork_reinit left the mutex locked")
	}
}

func TestPyMutexContention(t *testing.T) {
	var m PyMutex
	const goroutines, rounds = 8, 3000
	counter := 0
	var wg sync.WaitGroup
	for g := 0; g < goroutines; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < rounds; i++ {
				PyMutex_Lock(nil, &m)
				counter++
				PyMutex_Unlock(&m)
			}
		}()
	}
	wg.Wait()
	if counter != goroutines*rounds {
		t.Fatalf("counter = %d, want %d", counter, goroutines*rounds)
	}
	if bits := m._bits.Load(); bits != _Py_UNLOCKED {
		t.Fatalf("the mutex's bits are %d after the last unlock", bits)
	}
}

func TestPyMutexLockTimedTimeout(t *testing.T) {
	var m PyMutex
	PyMutex_Lock(nil, &m)
	start := time.Now()
	if r := _PyMutex_LockTimed(nil, &m, 20*lockTestMs, _PY_LOCK_DETACH); r != PY_LOCK_FAILURE {
		t.Fatalf("_PyMutex_LockTimed of a locked mutex = %d", r)
	}
	if d := time.Since(start); d < 20*time.Millisecond {
		t.Fatalf("_PyMutex_LockTimed(20 ms) returned after %v", d)
	}
	// As in CPython, the waiter that timed out leaves _Py_HAS_PARKED set:
	// the next unlock, finding no waiter, clears it.
	if bits := m._bits.Load(); bits != _Py_LOCKED|_Py_HAS_PARKED {
		t.Fatalf("bits after the waiter timed out = %d, want _Py_LOCKED|_Py_HAS_PARKED", bits)
	}

	// A waiter with a timeout gets the mutex that is released before.
	got := make(chan PyLockStatus, 1)
	go func() { got <- _PyMutex_LockTimed(nil, &m, 3600*1000*lockTestMs, _PY_LOCK_DETACH) }()
	waitParked(t, &m)
	PyMutex_Unlock(&m)
	returns(t, func() {
		if r := <-got; r != PY_LOCK_ACQUIRED {
			t.Errorf("_PyMutex_LockTimed = %d, want PY_LOCK_ACQUIRED", r)
		}
	})
	PyMutex_Unlock(&m)
	if bits := m._bits.Load(); bits != _Py_UNLOCKED {
		t.Fatalf("bits after the last unlock = %d", bits)
	}
}

// returns fails the test when fn does not return.
func returns(t *testing.T, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(60 * time.Second):
		t.Fatal("the call did not return in 60 s")
	}
}

// waitParked waits until a thread waits for m, which another one has.
func waitParked(t *testing.T, m *PyMutex) {
	t.Helper()
	if !comesTrue(func() bool { return parkedOn(unsafe.Pointer(&m._bits)) != 0 }) {
		t.Fatal("no thread waits for the mutex")
	}
}

// comesTrue waits until ok returns true, and reports whether it does within a
// minute.
func comesTrue(ok func() bool) bool {
	for start := time.Now(); !ok(); time.Sleep(time.Millisecond) {
		if time.Since(start) > time.Minute {
			return false
		}
	}
	return true
}

// parkedOn returns the number of the threads that wait at the address addr.
func parkedOn(addr unsafe.Pointer) (n int) {
	bucket := &buckets[uintptr(addr)%NUM_BUCKETS]
	bucket.mutex.Lock()
	defer bucket.mutex.Unlock()
	for node := bucket.root.next; node != &bucket.root; node = node.next {
		if llist_data[wait_entry](node, unsafe.Offsetof(wait_entry{}.node)).addr == addr {
			n++
		}
	}
	return n
}

// TestPyMutexHandOff checks that a waiter parked longer than
// TIME_TO_BE_FAIR_NS gets the mutex directly from the unlocking thread: the
// mutex stays locked across the unlock.
func TestPyMutexHandOff(t *testing.T) {
	var m PyMutex
	PyMutex_Lock(nil, &m)
	acquired := make(chan struct{})
	release := make(chan struct{})
	go func() {
		PyMutex_Lock(nil, &m)
		close(acquired)
		<-release
		PyMutex_Unlock(&m)
	}()
	waitParked(t, &m)
	time.Sleep(5 * time.Millisecond) // the waiter is past TIME_TO_BE_FAIR_NS
	PyMutex_Unlock(&m)
	if PyMutex_LockFast(&m) {
		t.Fatal("the mutex was not handed off to the waiter")
	}
	<-acquired
	if bits := m._bits.Load(); bits != _Py_LOCKED {
		t.Fatalf("bits after the hand-off = %d, want _Py_LOCKED", bits)
	}
	close(release)
	PyMutex_Lock(nil, &m)
	PyMutex_Unlock(&m)
}

func TestPyEvent(t *testing.T) {
	var evt PyEvent
	if _PyEvent_IsSet(&evt) {
		t.Fatal("a new event is set")
	}
	start := time.Now()
	if PyEvent_WaitTimed(nil, &evt, 10*lockTestMs, 1) != 0 {
		t.Fatal("PyEvent_WaitTimed of an event that is not set returned 1")
	}
	if d := time.Since(start); d < 10*time.Millisecond {
		t.Fatalf("PyEvent_WaitTimed(10 ms) returned after %v", d)
	}
	if PyEvent_WaitTimed(nil, &evt, 0, 1) != 0 {
		t.Fatal("PyEvent_WaitTimed(0) of an event that is not set returned 1")
	}

	// _PyEvent_Notify wakes every waiter.
	const waiters = 5
	var woken atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < waiters; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			PyEvent_Wait(nil, &evt)
			woken.Add(1)
		}()
	}
	for evt.v.Load() != _Py_HAS_PARKED {
		time.Sleep(time.Millisecond)
	}
	_PyEvent_Notify(&evt)
	wg.Wait()
	if woken.Load() != waiters {
		t.Fatalf("%d waiters woke, want %d", woken.Load(), waiters)
	}
	if !_PyEvent_IsSet(&evt) || PyEvent_WaitTimed(nil, &evt, 0, 1) != 1 {
		t.Fatal("the notified event is not set")
	}
	_PyEvent_Notify(&evt) // a second notification does nothing
	if !_PyEvent_IsSet(&evt) {
		t.Fatal("the notified event is not set")
	}
}

func TestPyOnceFlag(t *testing.T) {
	var flag _PyOnceFlag
	var calls atomic.Int32
	slow := func(ts *ThreadState, arg any) int {
		calls.Add(1)
		if !comesTrue(func() bool { return parkedOn(unsafe.Pointer(&flag.v)) == 7 }) {
			t.Error("the other threads do not wait")
		}
		*arg.(*int) = 42
		return 0
	}
	var value int
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if r := _PyOnceFlag_CallOnce(nil, &flag, slow, &value); r != 0 {
				t.Errorf("_PyOnceFlag_CallOnce = %d", r)
			}
			if value != 42 {
				t.Errorf("_PyOnceFlag_CallOnce returned before the function ended")
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("the function ran %d times", calls.Load())
	}

	// A failing call leaves the flag unset, so that the next call runs the
	// function again.
	var flag2 _PyOnceFlag
	n := 0
	failFirst := func(ts *ThreadState, arg any) int {
		n++
		if n == 1 {
			return -1
		}
		return 0
	}
	if r := _PyOnceFlag_CallOnce(nil, &flag2, failFirst, nil); r != -1 {
		t.Fatalf("the failing call returned %d", r)
	}
	if r := _PyOnceFlag_CallOnce(nil, &flag2, failFirst, nil); r != 0 {
		t.Fatalf("the second call returned %d", r)
	}
	if r := _PyOnceFlag_CallOnce(nil, &flag2, failFirst, nil); r != 0 || n != 2 {
		t.Fatalf("the third call returned %d and ran the function (%d calls)", r, n)
	}
}

func TestPyRecursiveMutex(t *testing.T) {
	a, b := &ThreadState{}, &ThreadState{}
	var m _PyRecursiveMutex
	_PyRecursiveMutex_Lock(a, &m)
	_PyRecursiveMutex_Lock(a, &m)
	if r := _PyRecursiveMutex_LockTimed(a, &m, 0, _Py_LOCK_DONT_DETACH); r != PY_LOCK_ACQUIRED {
		t.Fatalf("a's third lock = %d", r)
	}
	if m.level != 2 {
		t.Fatalf("level = %d, want 2", m.level)
	}
	if !_PyRecursiveMutex_IsLockedByCurrentThread(a, &m) || _PyRecursiveMutex_IsLockedByCurrentThread(b, &m) {
		t.Fatal("the owner is not a")
	}
	if _PyRecursiveMutex_TryUnlock(b, &m) != -1 {
		t.Fatal("b unlocked a's mutex")
	}
	if r := _PyRecursiveMutex_LockTimed(b, &m, 10*lockTestMs, _PY_LOCK_DETACH); r != PY_LOCK_FAILURE {
		t.Fatalf("b's timed lock of a's mutex = %d", r)
	}
	_PyRecursiveMutex_Unlock(a, &m)
	if _PyRecursiveMutex_TryUnlock(a, &m) != 0 {
		t.Fatal("a's second unlock failed")
	}
	if !PyMutex_IsLocked(&m.mutex) || m.level != 0 {
		t.Fatal("a's mutex is not locked once")
	}

	got := make(chan PyLockStatus)
	go func() { got <- _PyRecursiveMutex_LockTimed(b, &m, -1, _PY_LOCK_DETACH) }()
	waitParked(t, &m.mutex) // and not: b has it
	_PyRecursiveMutex_Unlock(a, &m)
	if r := <-got; r != PY_LOCK_ACQUIRED {
		t.Fatalf("b's lock = %d", r)
	}
	if !_PyRecursiveMutex_IsLockedByCurrentThread(b, &m) || _PyRecursiveMutex_IsLockedByCurrentThread(a, &m) {
		t.Fatal("the owner is not b")
	}
	if _PyRecursiveMutex_TryUnlock(b, &m) != 0 || PyMutex_IsLocked(&m.mutex) {
		t.Fatal("b's unlock left the mutex locked")
	}
	if _PyRecursiveMutex_TryUnlock(b, &m) != -1 {
		t.Fatal("unlocking an unlocked mutex succeeded")
	}
}

func TestParkingLot(t *testing.T) {
	var word atomic.Uint32
	addr := unsafe.Pointer(&word)
	expected := uint32(1)
	if r := _PyParkingLot_Park(nil, addr, unsafe.Pointer(&expected), 4, -1, nil, 1); r != Py_PARK_AGAIN {
		t.Fatalf("Park with a word that changed = %d, want Py_PARK_AGAIN", r)
	}
	expected = 0
	if r := _PyParkingLot_Park(nil, addr, unsafe.Pointer(&expected), 4, 10*lockTestMs, nil, 1); r != Py_PARK_TIMEOUT {
		t.Fatalf("Park with a timeout = %d, want Py_PARK_TIMEOUT", r)
	}

	// Unpark wakes one waiter, after calling fn with its park_arg under the
	// bucket's lock.
	res := make(chan int, 2)
	for _, arg := range []string{"first", "second"} {
		go func() {
			res <- _PyParkingLot_Park(nil, addr, unsafe.Pointer(&expected), 4, -1, arg, 1)
		}()
	}
	var seen []any
	var more []int
	for len(seen) < 2 {
		_PyParkingLot_Unpark(addr, func(arg, park_arg any, has_more_waiters int) {
			if arg != "unpark arg" {
				t.Errorf("fn got arg %v", arg)
			}
			if park_arg != nil {
				seen = append(seen, park_arg)
				more = append(more, has_more_waiters)
			}
		}, "unpark arg")
		time.Sleep(time.Millisecond)
	}
	for i := 0; i < 2; i++ {
		if r := <-res; r != Py_PARK_OK {
			t.Fatalf("Park = %d, want Py_PARK_OK", r)
		}
	}
	if !(seen[0] == "first" && seen[1] == "second" || seen[0] == "second" && seen[1] == "first") {
		t.Fatalf("park args %v", seen)
	}
	if more[1] != 0 {
		t.Fatalf("has_more_waiters of the last waiter = %d", more[1])
	}
	called := false
	_PyParkingLot_Unpark(addr, func(arg, park_arg any, has_more_waiters int) {
		called = true
		if park_arg != nil || has_more_waiters != 0 {
			t.Errorf("fn of no waiter got %v, %d", park_arg, has_more_waiters)
		}
	}, nil)
	if !called {
		t.Fatal("Unpark of no waiter did not call fn")
	}

	// UnparkAll wakes every waiter.
	const waiters = 4
	for i := 0; i < waiters; i++ {
		go func() {
			res <- _PyParkingLot_Park(nil, addr, unsafe.Pointer(&expected), 4, -1, nil, 1)
		}()
	}
	woken := 0
	deadline := time.Now().Add(time.Minute)
	for woken < waiters && time.Now().Before(deadline) {
		_PyParkingLot_UnparkAll(addr)
		select {
		case r := <-res:
			if r != Py_PARK_OK {
				t.Fatalf("Park = %d, want Py_PARK_OK", r)
			}
			woken++
		case <-time.After(time.Millisecond):
		}
	}
	if woken != waiters {
		t.Fatalf("%d of %d waiters woke", woken, waiters)
	}
}
