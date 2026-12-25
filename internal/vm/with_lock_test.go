//go:build darwin || linux

package vm

import (
	"testing"
	"unsafe"
)

// The state of the process after a mistake in orochi's own code (with_lock.go).

// mistakes calls f with values that orochi never has, which makes f panic with a
// lock of the process held.
func mistakes(t *testing.T, what string, f func()) {
	t.Helper()
	returns(t, func() {
		defer func() {
			if recover() == nil {
				t.Errorf("%s: no panic", what)
			}
		}()
		f()
	})
}

// othersWork checks that a new interpreter starts, runs a program that uses what the
// interpreters of the process share, and ends.
func othersWork(t *testing.T, program string) {
	t.Helper()
	returns(t, func() {
		ts := newInitializedThreadState(t)
		globals := PyDict_New()
		if PyRun_StringFlags(ts, []byte(program), Py_file_input, globals, globals, nil).IsNULL() {
			t.Error(formatExceptionForPanic(ts))
		}
		Py_FinalizeEx(ts)
	})
}

const threadsProgram = `
import threading, queue, gc
class A:
    def __del__(self): ended.set()
ended = threading.Event()
lock, q = threading.Lock(), queue.SimpleQueue()
def f():
    for i in range(100):
        with lock: q.put(i)
threads = [threading.Thread(target=f) for _ in range(4)]
for t in threads: t.start()
assert sum(q.get() for _ in range(400)) == 4 * 4950
for t in threads: t.join()
a = A()
del a
while not ended.is_set(): gc.collect()
`

func TestMistakeParkingLot(t *testing.T) {
	word, expected := uint32(1), uint32(1)
	addr := unsafe.Pointer(&word)
	checkFree := func(what string) {
		t.Helper()
		if !buckets[uintptr(addr)%NUM_BUCKETS].mutex.TryLock() {
			t.Fatalf("%s: the bucket stays locked", what)
		}
		buckets[uintptr(addr)%NUM_BUCKETS].mutex.Unlock()
		if n := parkedOn(addr); n != 0 {
			t.Errorf("%s: %d threads wait", what, n)
		}
	}
	mistakes(t, "a comparison", func() { _PyParkingLot_Park(nil, addr, unsafe.Pointer(&expected), 3, -1, nil, 0) })
	checkFree("a comparison")
	mistakes(t, "a hand-off", func() { _PyParkingLot_Unpark(addr, mutex_unpark, nil) })
	checkFree("a hand-off")
	// A thread that believes that it has the GIL, which nobody has, ends between its
	// entry into the list and its wait.
	ts := newTestThreadState(t)
	PyEval_SaveThread(ts)
	ts.state.Store(_Py_THREAD_ATTACHED)
	mistakes(t, "a wait", func() { _PyParkingLot_Park(ts, addr, unsafe.Pointer(&expected), 4, -1, nil, 1) })
	checkFree("a wait")
	othersWork(t, threadsProgram)
}

// TestMistakeUnparked: a thread that ends when it has been taken off the list of
// a mutex, but has not waited yet, passes the mutex on.
func TestMistakeUnparked(t *testing.T) {
	for _, handedOff := range []int{0, 1} {
		var m PyMutex
		PyMutex_Lock(nil, &m)
		done := make(chan struct{})
		go func() {
			defer close(done)
			PyMutex_LockFlags(nil, &m, _Py_LOCK_DONT_DETACH)
			PyMutex_Unlock(&m)
		}()
		waitParked(t, &m)
		// The mutex as mutex_unpark leaves it for the thread that is gone.
		m._bits.Store(_Py_HAS_PARKED | uint32(handedOff)*_Py_LOCKED)
		addr := unsafe.Pointer(&m._bits)
		gone := &wait_entry{addr: addr, park_arg: &mutex_entry{handed_off: handedOff}, is_unparking: true}
		gone.leave(&buckets[uintptr(addr)%NUM_BUCKETS])
		returns(t, func() { <-done })
		if bits := m._bits.Load(); bits != _Py_UNLOCKED {
			t.Errorf("handed off %d: bits %d", handedOff, bits)
		}
	}
}

func TestMistakePendingCalls(t *testing.T) {
	ts := newTestThreadState(t)
	pending := &ts.interp.runtime.ceval.pendingMainthread
	next, first := pending.next, pending.first
	call := func(*ThreadState, any) int { return 0 }
	pending.next = -1
	mistakes(t, "a new call", func() { Py_AddPendingCall(ts.interp, call, nil) })
	pending.next = next
	if Py_AddPendingCall(ts.interp, call, nil) != 0 {
		t.Error("no room for a call")
	}
	pending.first = -1
	var n int32
	mistakes(t, "a call", func() { _make_pending_calls(ts, pending, &n) })
	pending.first = first
	returns(t, func() {
		if _make_pending_calls(ts, pending, &n) != 0 || n != 0 {
			t.Errorf("%d calls are left", n)
		}
	})
}

func TestMistakeCancelEvent(t *testing.T) {
	var h cancelHub
	closed := make(chan struct{})
	close(closed)
	h.ev.Store(&closed)
	mistakes(t, "the event", h.wake)
	returns(t, func() {
		event := h.event()
		h.wake()
		<-event
	})
}

func TestMistakeUnwinding(t *testing.T) {
	noUnwinding(t)
	begin := func(ts *ThreadState) *unwindRun {
		run := &unwindRun{start: 1, low: 1, goal: 1, until: unwindPatience}
		gcUnwind.Lock()
		defer gcUnwind.Unlock()
		run.newRound()
		run.round.interps = []*Interpreter{nil}
		gcUnwind.run.Store(run)
		return run
	}
	for _, tt := range []struct {
		what string
		f    func(run *unwindRun)
	}{
		{"goOnWithout", func(run *unwindRun) { run.round.goOnWithout() }},
		{"collect", func(run *unwindRun) { run.collect(true) }},
	} {
		mistakes(t, tt.what, func() { tt.f(begin(nil)) })
		returns(t, func() {
			if unwindCollecting() || PyGC_Unwinding() {
				t.Errorf("%s: the unwinding goes on", tt.what)
			}
		})
		othersWork(t, threadsProgram)
	}
	// Before the first collection.
	unwindTest(t)
	ts := newTestThreadState(t)
	fs := &ts.interp.fin
	fs.young = append(fs.young, youngGen{})
	mistakes(t, "unwindIfGrown", func() { fs.unwindIfGrown(ts) })
	fs.young = nil
	returns(t, func() {
		if unwindCollecting() || PyGC_Unwinding() {
			t.Error("unwindIfGrown: the unwinding goes on")
		}
	})
	othersWork(t, threadsProgram)
}

// TestMistakeMemoryLimit: a measurement of the memory that does not end leaves the
// limit in force.
func TestMistakeMemoryLimit(t *testing.T) {
	memMu.Lock()
	samples := memSamples
	memSamples = samples[:1]
	memMu.Unlock()
	mistakes(t, "a collection", mem_collect)
	mistakes(t, "a new limit", func() { PyMem_SetMemoryLimit(memLimit.Load()) })
	returns(t, func() {
		with_lock(&memMu, func() { memSamples = samples })
		if memCollecting.Load() {
			t.Error("the collection goes on")
		}
		before := memCollected.Load()
		mem_collect()
		if memCollected.Load() == before {
			t.Error("no collection")
		}
	})
}
