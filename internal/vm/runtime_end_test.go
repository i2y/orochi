//go:build (darwin || linux) && !orochi_nosqlite

package vm

import (
	"os"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
	"modernc.org/libc"
	sqlite3 "modernc.org/sqlite/lib"

	"github.com/i2y/orochi/internal/cpytest"
)

// endedRun starts a goroutine that runs f with a new thread state of the run
// of ts, as a Run of a host does, and returns a channel with what f
// panicked with, or nil.
func endedRun(ts *ThreadState, f func(ts *ThreadState)) <-chan any {
	done := make(chan any, 1)
	go func() {
		t := PyThreadState_New(ts.interp)
		old := PyThreadState_EnterRun(t)
		defer PyThreadState_LeaveRun(t, old)
		defer func() {
			r := recover()
			PyThreadState_RunEnded(t, r)
			done <- r
		}()
		PyEval_AcquireThread(t)
		f(t)
		PyEval_ReleaseThread(t)
	}()
	return done
}

// within fails the test when c gives nothing for long.
func within[T any](t *testing.T, what string, c <-chan T) (v T) {
	t.Helper()
	select {
	case v = <-c:
	case <-time.After(20 * time.Second):
		t.Fatalf("%s: no end", what)
	}
	return v
}

// TestRunEndMutexOfProcess ends a run while one of its threads waits for a
// mutex that all interpreters of the process take: the thread gives it back.
func TestRunEndMutexOfProcess(t *testing.T) {
	ts := newTestThreadState(t)
	PyInterpreterState_EndOnFault(ts.interp)
	PyEval_SaveThread(ts)
	var mu sync.Mutex
	mu.Lock()
	done := endedRun(ts, func(ts *ThreadState) {
		if lock_mutex(ts, &mu) {
			defer mu.Unlock()
		}
		PyErr_CheckSignals(ts)
	})
	time.Sleep(50 * time.Millisecond)
	run_end(ts.interp.runtime)
	mu.Unlock()
	if _, ok := within(t, "lock_mutex", done).(runExit); !ok {
		t.Error("the thread went on")
	}
	free := make(chan struct{})
	go func() { mu.Lock(); close(free) }()
	within(t, "the mutex after the thread", free)
}

// TestRunEndFinalization ends a run while its finalization waits for a thread
// that makes a subinterpreter, and that ends with the run.
func TestRunEndFinalization(t *testing.T) {
	ts := newTestThreadState(t)
	PyInterpreterState_EndOnFault(ts.interp)
	if !interp_begin_making(ts) {
		t.Fatal("interp_begin_making")
	}
	defer interp_end_making(ts.interp.runtime)
	PyEval_SaveThread(ts)
	done := endedRun(ts, func(ts *ThreadState) { finalize_subinterpreters(ts) })
	time.Sleep(50 * time.Millisecond)
	run_end(ts.interp.runtime)
	if _, ok := within(t, "the finalization", done).(runExit); !ok {
		t.Error("the finalization went on")
	}
}

// TestRunEndGILs checks that the end of a run finds a thread that holds the
// GIL of any of its interpreters, before it closes the databases.
func TestRunEndGILs(t *testing.T) {
	main, _ := newSubinterpRun(t)
	rt := main.interp.runtime
	held := func(what string, want bool) {
		if got := run_holds_gil(rt); got != want {
			t.Errorf("%s: %v", what, got)
		}
	}
	held("the main interpreter runs", true)
	for _, config := range []PyInterpreterConfig{_PyInterpreterConfig_INIT(), _PyInterpreterConfig_LEGACY_INIT()} {
		sub := newSubinterp(t, main, config)
		held("a subinterpreter runs", true)
		PyEval_SaveThread(sub)
		held("nothing runs", false)
		PyEval_RestoreThread(sub)
		Py_EndInterpreter(sub)
		held("no interpreter is current", false)
		PyEval_RestoreThread(main)
	}
}

// TestRunEndDeletedThread ends a run between the end of a thread, which has
// deleted its thread state and given the GIL back, and its look for the end of
// the run: the thread that holds the GIL meanwhile keeps it.
func TestRunEndDeletedThread(t *testing.T) {
	ts := newTestThreadState(t)
	PyInterpreterState_EndOnFault(ts.interp)
	rt := ts.interp.runtime
	PyEval_SaveThread(ts)
	ended := PyThreadState_New(ts.interp)
	PyEval_AcquireThread(ended)
	PyThreadState_Clear(ended)
	_PyThreadState_DeleteCurrent(ended)
	PyEval_RestoreThread(ts)
	run_end(rt)
	if end, r := PyThreadState_RunEnded(ended, nil); !end || r != nil {
		t.Errorf("RunEnded: %v, %v", end, r)
	}
	if !run_holds_gil(rt) {
		t.Error("the thread that has ended released the GIL of another one")
	}
	PyThreadState_RunEnded(ts, nil)
	if run_holds_gil(rt) {
		t.Error("the GIL is still held")
	}
}

// TestRunEndDescriptor ends a run between the opening of a descriptor and the
// GIL, which its thread wants next: the thread closes the descriptor.
func TestRunEndDescriptor(t *testing.T) {
	ts := newTestThreadState(t)
	PyInterpreterState_EndOnFault(ts.interp)
	PyEval_SaveThread(ts)
	var fds [2]int
	if err := unix.Pipe(fds[:]); err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fds[0])
	done := endedRun(ts, func(ts *ThreadState) {
		save := PyEval_SaveThread(ts)
		run_end(ts.interp.runtime)
		restore_or_close(save, -1, fds[1])
	})
	if _, ok := within(t, "the thread", done).(runExit); !ok {
		t.Error("the thread went on")
	}
	read := make(chan int, 1)
	go func() {
		n, _ := unix.Read(fds[0], make([]byte, 1))
		read <- n
	}()
	if n := within(t, "the read of the pipe, whose other end is open", read); n != 0 {
		t.Errorf("read %d bytes", n)
	}
}

// TestRunEndPanics checks the panics of orochi itself: they go on, but in a
// run that has ended they are part of the end.
func TestRunEndPanics(t *testing.T) {
	ts := newTestThreadState(t)
	PyInterpreterState_EndOnFault(ts.interp)
	recovered := func() (ended bool, other any) {
		old := PyThreadState_EnterRun(ts)
		defer PyThreadState_LeaveRun(ts, old)
		defer func() { ended, other = PyThreadState_RunEnded(ts, recover()) }()
		panic("mistake")
	}
	if ended, other := recovered(); ended || other != "mistake" {
		t.Errorf("before the end: %v, %v", ended, other)
	}
	run_end(ts.interp.runtime)
	if ended, other := recovered(); !ended || other != nil {
		t.Errorf("after the end: %v, %v", ended, other)
	}
}

// TestRunEndSQLiteMutex ends a run while one of its threads, with the GIL,
// waits for a mutex that SQLite has for the whole process: the call of
// SQLite goes on to its end, and the thread ends after it.
func TestRunEndSQLiteMutex(t *testing.T) {
	ts := newTestThreadState(t)
	PyInterpreterState_EndOnFault(ts.interp)
	PyEval_SaveThread(ts)
	const mem = uintptr(sqlite3.SQLITE_MUTEX_STATIC_MEM) + 1
	holder := libc.NewTLS()
	defer holder.Close()
	sqliteMutexEnter(holder, mem)
	left := false
	done := endedRun(ts, func(ts *ThreadState) {
		tls := sqliteThreadTLS(ts)
		sqliteMutexEnter(tls, mem)
		if !ts.holdsGil || sqliteMutexHeld(tls, mem) == 0 {
			t.Error("the thread is in SQLite without the GIL or the mutex")
		}
		sqliteMutexLeave(tls, mem)
		left = true
		PyErr_CheckSignals(ts)
	})
	time.Sleep(50 * time.Millisecond)
	run_end(ts.interp.runtime)
	time.Sleep(150 * time.Millisecond)
	sqliteMutexLeave(holder, mem)
	if _, ok := within(t, "the thread", done).(runExit); !ok || !left {
		t.Errorf("the thread ended with %v, after the mutex: %v", ok, left)
	}
	free := make(chan struct{})
	go func() { sqliteMutexEnter(holder, mem); sqliteMutexLeave(holder, mem); close(free) }()
	within(t, "the mutex after the thread", free)
}

// TestRunEndFaultAddress checks that a fault ends the run only when its
// address is in memory that the run's code can have mapped.
func TestRunEndFaultAddress(t *testing.T) {
	ts := newTestThreadState(t)
	PyInterpreterState_EndOnFault(ts.interp)
	page := unix.Getpagesize()
	data, err := unix.Mmap(-1, 0, 4*page, unix.PROT_NONE, unix.MAP_PRIVATE|unix.MAP_ANON)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Munmap(data)
	addr := uintptr(unsafe.Pointer(&data[0]))
	fault := func(i int) (r any) {
		defer debug.SetPanicOnFault(debug.SetPanicOnFault(true))
		defer func() { r = recover() }()
		return data[i]
	}
	// The kernel can use the addresses of a mapping of an earlier test again.
	m := &mappedRanges
	m.mu.Lock()
	earlier := m.r
	m.r = nil
	m.mu.Unlock()
	defer func() {
		for _, r := range earlier {
			mapped_add(r.start, r.end-r.start)
		}
	}()
	if r := fault(page); run_is_fault(ts, r) {
		t.Errorf("a fault outside the mappings ends the run: %v", r)
	}
	mapped_add(addr+uintptr(page), uintptr(page)+1)
	for i, want := range []bool{false, true, true, false} {
		if got := run_is_fault(ts, fault(i*page+5)); got != want {
			t.Errorf("page %d: %v", i, got)
		}
	}
	mapped_add(addr, 1)
	if !run_is_fault(ts, fault(0)) || !run_is_fault(ts, fault(2*page)) {
		t.Error("a range that touches another")
	}
	var null *int
	if r := func() (r any) {
		defer func() { r = recover() }()
		return *null
	}(); run_is_fault(ts, r) {
		t.Errorf("a nil pointer ends the run: %v", r)
	}
}

// TestRunEndFaultElsewhere checks that a fault outside of mapped memory, a
// mistake in Go code, ends the process as it does without an interpreter,
// though the program recovers panics.
func TestRunEndFaultElsewhere(t *testing.T) {
	if os.Getenv("OROCHI_TEST_FAULT") == "" {
		cmd := cpytest.Child(t, os.Args[0], "-test.run=^TestRunEndFaultElsewhere$")
		cmd.Env = append(os.Environ(), "OROCHI_TEST_FAULT=1")
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "unexpected fault address") || !strings.Contains(string(out), "wildRead") {
			t.Errorf("%v\n%s", err, out)
		}
		return
	}
	ts := newTestThreadState(t)
	PyInterpreterState_EndOnFault(ts.interp)
	data, err := unix.Mmap(-1, 0, unix.Getpagesize(), unix.PROT_NONE, unix.MAP_PRIVATE|unix.MAP_ANON)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { t.Logf("recovered: %v", recover()) }()
	old := PyThreadState_EnterRun(ts)
	defer PyThreadState_LeaveRun(ts, old)
	defer func() {
		if _, r := PyThreadState_RunEnded(ts, recover()); r != nil {
			panic(r)
		}
	}()
	wildRead(data)
}

//go:noinline
func wildRead(data []byte) { runFatalByte = data[0] }
