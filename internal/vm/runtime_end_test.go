//go:build (darwin || linux) && !orochi_nosqlite

package vm

import (
	"encoding/binary"
	"fmt"
	"go/build"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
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

// within fails the test when c gives nothing for a minute.
func within[T any](t *testing.T, what string, c <-chan T) (v T) {
	t.Helper()
	select {
	case v = <-c:
	case <-time.After(time.Minute):
		t.Fatalf("%s: no end", what)
	}
	return v
}

// TestRunEndMutexOfProcess ends a run while one of its threads waits for a
// mutex that all interpreters of the process take: the thread gives it back.
func TestRunEndMutexOfProcess(t *testing.T) {
	ts := newGuardedThreadState(t)
	PyEval_SaveThread(ts)
	var mu sync.Mutex
	mu.Lock()
	done := endedRun(ts, func(ts *ThreadState) {
		if lock_mutex(ts, &mu) {
			defer mu.Unlock()
		}
		PyErr_CheckSignals(ts)
	})
	if !comesTrue(waitsIn("sync.Mutex.Lock", "cancel_lock")) {
		t.Error("the thread does not wait for the mutex")
	}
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
	ts := newGuardedThreadState(t)
	if !interp_begin_making(ts) {
		t.Fatal("interp_begin_making")
	}
	defer interp_end_making(ts.interp.runtime)
	PyEval_SaveThread(ts)
	done := endedRun(ts, func(ts *ThreadState) { finalize_subinterpreters(ts) })
	if !comesTrue(waitsIn("sleep", "interp_next_to_finalize")) {
		t.Error("the finalization does not wait")
	}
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
	ts := newGuardedThreadState(t)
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

// sandboxedRun returns the main thread state, detached, of a run that can end, and
// the sandbox that its interpreters share.
func sandboxedRun(t *testing.T) (*ThreadState, *Sandbox) {
	t.Helper()
	sb, err := NewSandbox(SandboxConfig{Read: []string{testStdlibDir, PREFIX}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sb.Release)
	ts := newInitializedGuardedThreadState(t)
	ts.interp.sandbox = sb
	PyEval_SaveThread(ts)
	return ts, sb
}

// abandonRun calls PyRuntime_Abandon with ts on a goroutine of its own, and
// returns when that waits for another thread to make or to delete an interpreter.
func abandonRun(t *testing.T, ts *ThreadState) <-chan struct{} {
	t.Helper()
	done := make(chan struct{})
	go func() {
		PyRuntime_Abandon(ts)
		close(done)
	}()
	if !comesTrue(waitsIn("sleep", "interps_of_ended_run")) {
		t.Error("the end of the run does not wait")
	}
	return done
}

// TestRunEndInterpreterBeingMade ends a run while a thread makes a subinterpreter
// that is in the list of the runtime and has no GIL yet. The end of the run waits
// until it has one, which the thread, that ends, does not take, and gives back what
// the interpreter has. No other one is made from then on.
func TestRunEndInterpreterBeingMade(t *testing.T) {
	for name, config := range map[string]PyInterpreterConfig{
		"own GIL": _PyInterpreterConfig_INIT(), "shared GIL": _PyInterpreterConfig_LEGACY_INIT(),
	} {
		t.Run(name, func(t *testing.T) {
			main, sb := sandboxedRun(t)
			main.interp.configMu.Lock() // the thread copies the configuration between the two
			made := endedRun(main, func(ts *ThreadState) { _PyXI_NewInterpreter(ts, &config, nil, nil, nil) })
			if !comesTrue(waitsIn("sync.Mutex.Lock", "new_interpreter")) {
				t.Error("the thread does not wait")
			}
			closed := abandonRun(t, main)
			main.interp.configMu.Unlock()
			if _, ok := within(t, "the thread", made).(runExit); !ok {
				t.Error("the thread went on")
			}
			within(t, "the end of the run", closed)
			if n := sb.refs.Load(); n != 1 {
				t.Errorf("the sandbox has %d uses after the end of the run, want 1", n)
			}
			var late *ThreadState
			status := Py_NewInterpreterFromConfig(PyThreadState_New(main.interp), &late, &config)
			if !_PyStatus_EXCEPTION(status) {
				t.Error("an interpreter was made after the end of the run")
			}
			if n := len(subinterpIDs(main.interp.runtime)); n != 2 {
				t.Errorf("%d interpreters, want 2", n)
			}
		})
	}
}

// TestRunEndInterpreterBeingDeleted ends a run while a thread takes a
// subinterpreter that it has ended out of the list of the runtime: the end of the
// run waits for that. A thread that comes to it when the run has ended leaves the
// interpreter to the end of the run.
func TestRunEndInterpreterBeingDeleted(t *testing.T) {
	for name, config := range map[string]PyInterpreterConfig{
		"own GIL": _PyInterpreterConfig_INIT(), "shared GIL": _PyInterpreterConfig_LEGACY_INIT(),
	} {
		t.Run(name, func(t *testing.T) {
			main, sb := sandboxedRun(t)
			sub := newSubinterp(t, PyThreadState_New(main.interp), config)
			if !interp_begin_delete(sub) {
				t.Fatal("the thread does not delete the interpreter")
			}
			closed := abandonRun(t, main)
			finalize_interp_delete(sub, sub.interp)
			within(t, "the end of the run", closed)
			if n := sb.refs.Load(); n != 1 {
				t.Errorf("the sandbox has %d uses after the end of the run, want 1", n)
			}

			main, sb = sandboxedRun(t)
			ended := endedRun(main, func(ts *ThreadState) {
				PyEval_SaveThread(ts)
				sub := newSubinterp(t, ts, config)
				run_end(ts.interp.runtime)
				Py_EndInterpreter(sub)
				PyEval_RestoreThread(ts)
			})
			if _, ok := within(t, "the thread", ended).(runExit); !ok {
				t.Error("the thread went on")
			}
			if n := len(subinterpIDs(main.interp.runtime)); n != 2 {
				t.Errorf("%d interpreters, want 2", n)
			}
			PyRuntime_Abandon(main)
			if n := sb.refs.Load(); n != 1 {
				t.Errorf("the sandbox has %d uses after the end of the run, want 1", n)
			}
		})
	}
}

// TestRunEndDescriptor ends a run between the opening of a descriptor and the
// GIL, which its thread wants next: the thread closes the descriptor.
func TestRunEndDescriptor(t *testing.T) {
	ts := newGuardedThreadState(t)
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

// recoveredBy panics with v in a use of ts by a Run and returns what
// PyThreadState_RunEnded says of it.
func recoveredBy(ts *ThreadState, v any) (ended bool, other any) {
	old := PyThreadState_EnterRun(ts)
	defer PyThreadState_LeaveRun(ts, old)
	defer func() { ended, other = PyThreadState_RunEnded(ts, recover()) }()
	panic(v)
}

// TestRunEndPanics checks the panics of orochi itself: the first ends the run, and
// is kept, and later ones are part of the end. In the orochi command they go on.
func TestRunEndPanics(t *testing.T) {
	ts := newTestThreadState(t)
	if ended, other := recoveredBy(ts, "mistake"); ended || other != "mistake" {
		t.Errorf("in the command: %v, %v", ended, other)
	}
	endsOnFault(ts.interp)
	for _, v := range []any{"mistake", "another"} {
		if ended, other := recoveredBy(ts, v); !ended || other != nil {
			t.Errorf("%v: %v, %v", v, ended, other)
		}
		f := PyInterpreterState_Fault(ts.interp)
		if f == nil || f.Value != "mistake" || f.Mapped || !strings.Contains(string(f.Stack), "vm.recoveredBy(") ||
			!strings.HasPrefix(f.Where, "vm.recoveredBy (runtime_end_test.go:") {
			t.Errorf("%v: the fault of the run is %+v", v, f)
		}
	}
}

// TestRunEndPanicsHost checks that the panics of others go on, and which of them do
// so in a run that has ended.
func TestRunEndPanicsHost(t *testing.T) {
	ts := newGuardedThreadState(t)
	host := &GreenletPanic{Value: "mine", origin: panicOfHost}
	sqlite := &GreenletPanic{Value: "in C", origin: panicOfSQLite}
	for _, v := range []any{host, sqlite, &HostPanic{Value: "mine"}} {
		if ended, other := recoveredBy(ts, v); ended || other != v {
			t.Errorf("%v: %v, %v", v, ended, other)
		}
	}
	run_end(ts.interp.runtime)
	if ended, other := recoveredBy(ts, host); !ended || other != any(host) {
		t.Errorf("the host after the end: %v, %v", ended, other)
	}
	if ended, other := recoveredBy(ts, sqlite); !ended || other != nil {
		t.Errorf("SQLite after the end: %v, %v", ended, other)
	}
	if f := PyInterpreterState_Fault(ts.interp); f != nil {
		t.Errorf("the fault of a run that ended without one: %+v", f)
	}
}

// TestPanicOrigin checks whose code a function is of: Go's own library is nobody's.
func TestPanicOrigin(t *testing.T) {
	for function, want := range map[string]struct {
		pkg, function string
		library       bool
	}{
		"runtime.panicIndex":                                    {"runtime", "panicIndex", true},
		"internal/runtime/maps.(*Map).PutSlot":                  {"internal/runtime/maps", "(*Map).PutSlot", true},
		"encoding/binary.bigEndian.Uint32":                      {"encoding/binary", "bigEndian.Uint32", true},
		"slices.SortFunc[...]":                                  {"slices", "SortFunc[...]", true},
		"vendor/golang.org/x/net/http/httpguts.F":               {"vendor/golang.org/x/net/http/httpguts", "F", true},
		"type:.eq.struct { github.com/i2y/orochi.a string }":    {"runtime", "type:.eq.struct { github.com/i2y/orochi.a string }", true},
		"main.main.func1":                                       {"main", "main.func1", false},
		"command-line-arguments.TestX":                          {"command-line-arguments", "TestX", false},
		"shop/internal/cart.(*Cart).Add":                        {"shop/internal/cart", "(*Cart).Add", false},
		"shop_test.TestCart":                                    {"shop_test", "TestCart", false},
		"shopping.F":                                            {"shopping", "F", false},
		"example.com/app/internal/vm.(*T).F":                    {"example.com/app/internal/vm", "(*T).F", false},
		"example%2ecom.F":                                       {"example%2ecom", "F", false},
		"gopkg.in/yaml%2ev3.Unmarshal":                          {"gopkg.in/yaml%2ev3", "Unmarshal", false},
		"github.com/i2y/orochi/internal/vm.(*pyMutex).lock":     {"github.com/i2y/orochi/internal/vm", "(*pyMutex).lock", false},
		"github.com/i2y/orochi_test.TestInternalErrorHostPanic": {"github.com/i2y/orochi_test", "TestInternalErrorHostPanic", false},
	} {
		pkg, name := function_package(function)
		if pkg != want.pkg || name != want.function {
			t.Errorf("%s: package %q, function %q", function, pkg, name)
		}
		if in := in_standard_library(pkg, []string{"shop"}); in != want.library {
			t.Errorf("%s: in Go's library: %v", function, in)
		}
	}
	// What orochi's own code calls with wrong arguments is its mistake.
	for want, f := range map[string]func(){
		"index out of range": func() { binary.BigEndian.Uint32(nil) },
		"negative":           func() { _ = strings.Repeat("x", -1+len(os.Args)-len(os.Args)) },
		"unhashable":         func() { _ = map[any]int{[]int{}: 1} },
	} {
		func() {
			defer func() {
				r := recover()
				origin, frame := panic_origin(r)
				if origin != panicOfOrochi || !strings.Contains(frame.Function, "TestPanicOrigin") || !strings.Contains(fmt.Sprint(r), want) {
					t.Errorf("%v: origin %d, %s", r, origin, frame.Function)
				}
			}()
			f()
		}()
	}
}

// TestStandardLibrary checks that standardLibrary has the packages of the Go that is
// there.
func TestStandardLibrary(t *testing.T) {
	entries, err := os.ReadDir(filepath.Join(build.Default.GOROOT, "src"))
	if err != nil {
		t.Skip(err)
	}
	for _, e := range entries {
		switch name := e.Name(); name {
		case "builtin", "cmd", "testdata": // none is in a program
		default:
			if e.IsDir() && !in_standard_library(name, nil) {
				t.Errorf("%s is missing", name)
			}
		}
	}
}

// wildFault is the error of an access to an address that nobody has mapped.
type wildFault struct{}

func (wildFault) RuntimeError() {}
func (wildFault) Error() string { return "a wild address" }
func (wildFault) Addr() uintptr { return 1 << 50 }

// TestGuardedRunsWildFault checks that a boundary inside of that of a thread leaves the
// fault at a wild address to it.
func TestGuardedRunsWildFault(t *testing.T) {
	ts := newGuardedThreadState(t)
	wi := interpreterWeakPointer(ts.interp)
	defer debug.SetPanicOnFault(debug.SetPanicOnFault(true)) // as in a thread
	var runs guardedRuns
	if r := panicOf(func() { runs.do(wi, func() { panic(wildFault{}) }) }); r != any(wildFault{}) || len(runs.faults) != 0 {
		t.Errorf("the fault became %v, and %d faults of runs", r, len(runs.faults))
	}
	if r := panicOf(func() { runs.do(wi, mistake) }); r != nil || len(runs.faults) != 1 {
		t.Errorf("the mistake became %v, and %d faults of runs", r, len(runs.faults))
	}
}

// TestRunEndSQLiteMutex ends a run while one of its threads, with the GIL,
// waits for a mutex that SQLite has for the whole process: the call of
// SQLite goes on to its end, and the thread ends after it.
func TestRunEndSQLiteMutex(t *testing.T) {
	ts := newGuardedThreadState(t)
	PyEval_SaveThread(ts)
	const mem = uintptr(sqlite3.SQLITE_MUTEX_STATIC_MEM) + 1
	holder := libc.NewTLS()
	defer holder.Close()
	sqliteMutexEnter(holder, mem)
	left := false
	var thread atomic.Pointer[ThreadState]
	done := endedRun(ts, func(ts *ThreadState) {
		thread.Store(ts)
		tls := sqliteThreadTLS(ts)
		sqliteMutexEnter(tls, mem)
		if !ts.holdsGil || sqliteMutexHeld(tls, mem) == 0 {
			t.Error("the thread is in SQLite without the GIL or the mutex")
		}
		sqliteMutexLeave(tls, mem)
		left = true
		PyErr_CheckSignals(ts)
	})
	waits := func() bool { ts := thread.Load(); return ts != nil && ts.sqliteWaits.Load() != nil }
	if !comesTrue(waits) {
		t.Fatal("the thread does not wait for the mutex")
	}
	run_end(ts.interp.runtime)
	// The thread sets sqliteWaits each time before it looks whether its run has
	// ended, so once it does so the second time it has gone on after such a look.
	for range 2 {
		if thread.Load().sqliteWaits.Store(nil); !comesTrue(waits) {
			t.Error("the thread does not go on waiting")
		}
	}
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
	ts := newGuardedThreadState(t)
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
// though the program recovers panics: in a Run, and in the start of an interpreter,
// whose parts have boundaries inside of that of the whole.
func TestRunEndFaultElsewhere(t *testing.T) {
	where := os.Getenv("OROCHI_TEST_FAULT")
	if where == "" {
		for _, where := range []string{"run", "start"} {
			cmd := cpytest.Child(t, os.Args[0], "-test.run=^TestRunEndFaultElsewhere$")
			cmd.Env = append(os.Environ(), "OROCHI_TEST_FAULT="+where)
			out, err := cmd.CombinedOutput()
			if err == nil || !strings.Contains(string(out), "unexpected fault address") || !strings.Contains(string(out), "wildRead") {
				t.Errorf("in the %s: %v\n%s", where, err, out)
			}
		}
		return
	}
	ts := newGuardedThreadState(t)
	data, err := unix.Mmap(-1, 0, unix.Getpagesize(), unix.PROT_NONE, unix.MAP_PRIVATE|unix.MAP_ANON)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { t.Logf("recovered: %v", recover()) }()
	if where == "start" {
		PyRuntime_Guard(nil, func() {
			PyRuntime_Guard(&PyConfig{}, func() { wildRead(data) })
		})
		return
	}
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

// unblockCounter is a call that counts how often its interruption comes.
type unblockCounter struct{ n atomic.Int64 }

func (c *unblockCounter) unblock() { c.n.Add(1) }

// TestRunEndCallOfThread ends a run while a thread that Python code started is in a
// call that the end interrupts (cancel_block). A memory fault, or the end in a
// callback, takes the thread out of the call without its end: nothing interrupts the
// call once the thread has left the run, as what it used is closed then.
func TestRunEndCallOfThread(t *testing.T) {
	for name, end := range map[string]func(ts, thread *ThreadState){
		"fault": func(ts, thread *ThreadState) {
			run_end(ts.interp.runtime)
			if ended, _ := PyThreadState_RunEnded(thread, runExit{}); !ended {
				t.Error("the run has not ended")
			}
		},
		"goroutine ends": func(ts, thread *ThreadState) {
			thread.ending.Load().end()
			thread.interp.left.threadStarts()
			thread.interp.left.threadEnded(thread)
		},
	} {
		ts := newGuardedThreadState(t)
		PyEval_SaveThread(ts)
		thread := PyThreadState_New(ts.interp)
		cancel_at_end(thread)
		var call unblockCounter
		if cancel_block(thread, &call) == nil {
			t.Fatal("nothing interrupts the call of a thread")
		}
		end(ts, thread)
		n := call.n.Load()
		time.Sleep(20 * cancelUnblockInterval)
		if again := call.n.Load(); again != n {
			t.Errorf("%s: the call was interrupted %d times after its thread had left", name, again-n)
		}
	}
}

// TestRunEndBuiltinOfThread ends a run while a thread that has no cancellation keeps
// the GIL in a builtin that has no end, with a switch interval of 1000 seconds.
func TestRunEndBuiltinOfThread(t *testing.T) {
	main, sb := sandboxedRun(t)
	ended := endedRun(main, func(ts *ThreadState) {
		subinterpExec(ts, "import itertools, sys; sys.setswitchinterval(1000); sum(itertools.count())")
	})
	if !comesTrue(waitsIn("runn", "builtin_sum_impl")) {
		t.Fatal("the thread does not compute")
	}
	closed := make(chan struct{})
	go func() {
		PyRuntime_Abandon(main)
		close(closed)
	}()
	within(t, "the end of the run", closed)
	if _, ok := within(t, "the thread", ended).(runExit); !ok {
		t.Error("the thread went on")
	}
	if n := sb.refs.Load(); n != 1 {
		t.Errorf("the sandbox has %d uses after the end of the run, want 1", n)
	}
}

// TestRunEndBlobOfThread closes a blob in a thread whose calls the end of the
// interpreter interrupts. When nothing else keeps the connection, the call frees it,
// so nothing may interrupt this call.
func TestRunEndBlobOfThread(t *testing.T) {
	ts := newTestThreadState(t)
	cancel_at_end(ts)
	if sqliteInitialize(ts) != 0 { // the module could not do so after the first database
		t.Fatal("sqlite3 cannot be initialized")
	}
	tls := sqliteThreadTLS(ts)
	name := sqliteCString(tls, ":memory:")
	defer libc.Xfree(tls, name)
	out := tls.Alloc(sqlitePtrBytes)
	defer tls.Free(sqlitePtrBytes)
	if rc := sqlite3.Xsqlite3_open(tls, name, out); rc != sqlite3.SQLITE_OK {
		t.Fatal(rc)
	}
	db := sqliteLoadPtr(out)
	defer sqlite3.Xsqlite3_close(tls, db)
	if call := sqliteBlockClose(ts, db, false); call != nil {
		t.Error("the end interrupts a call that can free the connection")
	}
	call := sqliteBlockClose(ts, db, true)
	if call == nil {
		t.Error("the end does not interrupt a call that can wait for a lock")
	}
	call.end()
}

// TestRunEndWaitingMutex finalizes the interpreter of a thread that waits for a mutex
// inside SQLite: the thread ends there, and must leave the mutex free, be it that of a
// connection, which the finalization can need, or one of the whole process.
func TestRunEndWaitingMutex(t *testing.T) {
	ts := newTestThreadState(t)
	PyEval_SaveThread(ts)
	holder := libc.NewTLS()
	defer holder.Close()
	own := sqliteMutexAlloc(holder, sqlite3.SQLITE_MUTEX_RECURSIVE)
	defer sqliteMutexFree(holder, own)
	fast := sqliteMutexAlloc(holder, sqlite3.SQLITE_MUTEX_FAST)
	defer sqliteMutexFree(holder, fast)
	for _, m := range []uintptr{own, fast, sqlite3.SQLITE_MUTEX_STATIC_APP1 + 1} {
		thread := PyThreadState_New(ts.interp)
		sqliteMutexEnter(holder, m)
		ready, ended := make(chan struct{}), make(chan struct{})
		went := false
		go func() {
			defer close(ended)
			PyEval_AcquireThread(thread)
			tls := sqliteThreadTLS(thread)
			close(ready)
			sqliteMutexEnter(tls, m)
			went = true
		}()
		<-ready
		waitParked(t, &sqliteMutexOf(m).mu)
		_PyThreadState_SetShuttingDown(thread) // the finalization
		sqliteMutexLeave(holder, m)
		within(t, "the thread that waits for the mutex", ended)
		if went {
			t.Errorf("mutex %#x: the thread went on without the GIL", m)
		}
		if sqliteMutexTry(holder, m) != sqlite3.SQLITE_OK {
			t.Fatalf("mutex %#x: the thread that ended still has it", m)
		}
		sqliteMutexLeave(holder, m)
	}
}

// TestRunEndMutexInherited ends a thread in a function that SQLite calls, with the
// mutexes of a connection and of a cache. The thread that finalizes the interpreter
// uses them, as the function could, others not, and the closing of the databases
// unlocks them.
func TestRunEndMutexInherited(t *testing.T) {
	ts := newGuardedThreadState(t)
	rt := ts.interp.runtime
	other := libc.NewTLS()
	defer other.Close()
	own := sqliteMutexAlloc(other, sqlite3.SQLITE_MUTEX_RECURSIVE)
	fast := sqliteMutexAlloc(other, sqlite3.SQLITE_MUTEX_FAST)
	thread := PyThreadState_New(ts.interp)
	ended := make(chan struct{})
	thread.interp.left.threadStarts()
	go func() {
		defer close(ended)
		defer thread.interp.left.threadEnded(thread)
		tls := sqliteThreadTLS(thread)
		sqliteMutexEnter(tls, own)
		sqliteMutexEnter(tls, own)
		sqliteMutexEnter(tls, fast)
		_PyThreadState_SetShuttingDown(thread)
		_PyThreadState_HangThread(thread)
	}()
	within(t, "the thread", ended)
	if n := sqliteHeirCount.Load(); n != 1 {
		t.Fatalf("%d threads have left mutexes, want 1", n)
	}
	tls := sqliteThreadTLS(ts)
	if sqliteMutexTry(tls, own) == sqlite3.SQLITE_OK {
		t.Fatal("a thread that does not finalize the interpreter has a mutex that is in use")
	}
	_PyInterpreterState_SetFinalizing(ts.interp, ts)
	defer _PyInterpreterState_SetFinalizing(ts.interp, nil)
	for range 2 {
		done := make(chan struct{})
		go func() {
			defer close(done)
			for _, m := range []uintptr{own, own, fast} {
				sqliteMutexEnter(tls, m)
			}
			for _, m := range []uintptr{fast, own, own} {
				sqliteMutexLeave(tls, m)
			}
		}()
		within(t, "the thread that finalizes the interpreter", done)
	}
	for _, m := range []uintptr{own, fast} {
		if sqliteMutexTry(other, m) == sqlite3.SQLITE_OK {
			t.Fatalf("mutex %#x is free before the databases are closed", m)
		}
	}
	PyEval_SaveThread(ts)
	rt.end.finalized.Store(true)
	if !sqliteReleaseEnded(rt, ts) {
		t.Fatal("the databases are not closed")
	}
	PyEval_RestoreThread(ts)
	if n := sqliteHeirCount.Load(); n != 0 {
		t.Errorf("%d heirs are left", n)
	}
	for _, m := range []uintptr{own, fast} {
		if sqliteMutexTry(other, m) != sqlite3.SQLITE_OK {
			t.Fatalf("mutex %#x is still locked", m)
		}
		sqliteMutexLeave(other, m)
		sqliteMutexFree(other, m)
	}
}

// openSQLite opens a database in memory, as _sqlite3 does.
func openSQLite(t *testing.T, tls *libc.TLS) (db uintptr) {
	t.Helper()
	if err := sqliteConfigureMutex(tls); err != nil {
		t.Fatal(err)
	}
	name := sqliteCString(tls, ":memory:")
	defer libc.Xfree(tls, name)
	out := tls.Alloc(sqlitePtrBytes)
	defer tls.Free(sqlitePtrBytes)
	if rc := sqlite3.Xsqlite3_open(tls, name, out); rc != sqlite3.SQLITE_OK {
		t.Fatal(rc)
	}
	return sqliteLoadPtr(out)
}

// TestRunEndCompilationLeft ends a run while SQLite compiles a statement, as in an
// authorizer. The compilation was in the stack of a thread that is gone: nothing writes
// into it, although a window function, whose statement the closing of the databases
// ends, fails then.
func TestRunEndCompilationLeft(t *testing.T) {
	step := func(tls *libc.TLS, ctx uintptr, _ int32, _ uintptr) { sqlite3.Xsqlite3_aggregate_context(tls, ctx, 8) }
	value := func(tls *libc.TLS, ctx uintptr) { sqlite3.Xsqlite3_result_int(tls, ctx, 1) }
	for _, finalizes := range []bool{false, true} { // whether the interpreter was finalized
		ts := newGuardedThreadState(t)
		tls := sqliteThreadTLS(ts)
		db := openSQLite(t, tls)
		mutex := sqlite3.Xsqlite3_db_mutex(tls, db)
		sqliteMutexOf(mutex).db = db
		sqliteDBOpened(ts, db)
		str := func(s string) uintptr {
			p := sqliteCString(tls, s)
			t.Cleanup(func() { libc.Xfree(tls, p) })
			return p
		}
		out := tls.Alloc(sqlitePtrBytes)
		for _, rc := range []int32{
			sqlite3.Xsqlite3_create_window_function(tls, db, str("w"), 1, sqlite3.SQLITE_UTF8, sqliteRegisterCallbackContext(Py_None, nil, db),
				sqliteCFuncPointer(step), sqliteFinalPtr, sqliteCFuncPointer(value), sqliteCFuncPointer(step), sqliteDestructorPtr),
			sqlite3.Xsqlite3_exec(tls, db, str("create table t(x); insert into t values (1), (2), (3)"), 0, 0, 0),
			sqlite3.Xsqlite3_prepare_v2(tls, db, str("select w(x) over (order by x rows 1 preceding) from t"), -1, out, 0),
			sqlite3.Xsqlite3_step(tls, sqliteLoadPtr(out)) - sqlite3.SQLITE_ROW,
		} {
			if rc != sqlite3.SQLITE_OK {
				t.Fatalf("the setup fails: %d", rc)
			}
		}
		tls.Free(sqlitePtrBytes)
		var compilation [512]uintptr // a Parse, which begins with the connection
		if unsafe.Sizeof(sqlite3.TParse{}) > unsafe.Sizeof(compilation) {
			t.Fatal("a compilation is larger")
		}
		compilation[0] = db
		libc.AtomicStoreNUintptr(db+unsafe.Offsetof(sqlite3.Tsqlite3{}.FpParse), uintptr(unsafe.Pointer(&compilation[0])), 0)
		if finalizes {
			thread := PyThreadState_New(ts.interp)
			ended := make(chan struct{})
			ts.interp.left.threadStarts()
			go func() {
				defer close(ended)
				defer ts.interp.left.threadEnded(thread)
				sqliteMutexEnter(sqliteThreadTLS(thread), mutex)
				_PyThreadState_SetShuttingDown(thread)
				_PyThreadState_HangThread(thread)
			}()
			within(t, "the thread", ended)
		}
		PyEval_SaveThread(ts)
		ts.interp.runtime.end.finalized.Store(true)
		if !sqliteReleaseEnded(ts.interp.runtime, ts) {
			t.Fatal("the databases are not closed")
		}
		PyEval_RestoreThread(ts)
		if sqliteMutexOf(mutex).db == db {
			t.Errorf("finalized: %v: the connection is still open", finalizes)
		}
		if compilation[0] = 0; compilation != [512]uintptr{} {
			t.Errorf("finalized: %v: something writes into the compilation", finalizes)
		}
	}
}

// TestSQLiteDaemonThreadsAtExit ends a run as the command does, while daemon threads use
// one connection. A thread that waits for the mutex of the connection ends there, and
// the finalization of the statements must not wait for it. With two processors the
// threads leave the most to the finalizers of the thread that ends the run.
func TestSQLiteDaemonThreadsAtExit(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(0))
	for i := range 10 {
		if i == 5 {
			runtime.GOMAXPROCS(2)
		}
		ts := newInitializedThreadState(t)
		if PyRun_SimpleStringFlags(ts, []byte(`
import sqlite3, threading, time
c = sqlite3.connect(':memory:', isolation_level=None, check_same_thread=False)
c.execute('create table t(x)')
started = threading.Event()
def f():
    started.set()
    while True:
        c.execute('insert into t values (1)')
        c.execute('select count(*) from t').fetchall()
for _ in range(8):
    threading.Thread(target=f, daemon=True).start()
started.wait()
time.sleep(0.02)
`), nil) != 0 {
			t.Fatal("the program failed")
		}
		done := make(chan struct{})
		go func() {
			defer close(done)
			Py_FinalizeEx(ts)
		}()
		within(t, "the end of the run", done)
	}
}

// TestRunEndSkippedCallback runs statements in a thread whose interpreter has ended,
// as one that was in SQLite then does to the end of its statement. The functions of
// the program that they call do not run, and a statement that needs one fails and
// changes nothing: it does not go on with NULL for a result, or with a collation for
// which all texts are equal.
func TestRunEndSkippedCallback(t *testing.T) {
	for _, c := range []struct{ name, setup, sql string }{
		{"function", "", "insert into t select f(1)"},
		{"function, one of many rows", "", "insert into t select case when x = 'a' then 'b' else f(1) end from t, (select 1 union select 2)"},
		{"aggregate", "", "insert into t select a(1)"},
		{"window function", "", "insert into t select a(x) over (order by x rows 1 preceding) from t"},
		{"collation", "create unique index i on t(x collate c)", "insert into t values ('c')"},
		{"collation in the last step", "create index i on t(x collate c)", "insert into t values ('c')"},
		{"collation of a sort", "", "insert into t select x from t order by x collate c"},
	} {
		ts := newTestThreadState(t)
		tls := sqliteThreadTLS(ts)
		str := func(s string) uintptr {
			p := sqliteCString(tls, s)
			t.Cleanup(func() { libc.Xfree(tls, p) })
			return p
		}
		db := openSQLite(t, tls)
		exec := func(sql string) int32 { return sqlite3.Xsqlite3_exec(tls, db, str(sql), 0, 0, 0) }
		ctx := func() uintptr { return sqliteRegisterCallbackContext(Py_None, nil, db) }
		for _, rc := range []int32{
			sqlite3.Xsqlite3_create_function_v2(tls, db, str("f"), 1, sqlite3.SQLITE_UTF8, ctx(), sqliteFuncPtr, 0, 0, sqliteDestructorPtr),
			sqlite3.Xsqlite3_create_window_function(tls, db, str("a"), 1, sqlite3.SQLITE_UTF8, ctx(), sqliteStepPtr, sqliteFinalPtr, sqliteValuePtr, sqliteInversePtr, sqliteDestructorPtr),
			sqlite3.Xsqlite3_create_collation_v2(tls, db, str("c"), sqlite3.SQLITE_UTF8, ctx(), sqliteCollationPtr, sqliteDestructorPtr),
			exec("create table t(x)"), exec("insert into t values ('a')"), exec(c.setup),
		} {
			if rc != sqlite3.SQLITE_OK {
				t.Fatalf("%s: the setup fails: %d", c.name, rc)
			}
		}
		if c.name == "collation of a sort" || c.name == "function, one of many rows" {
			exec("insert into t values ('b')")
		}
		before := sqlite3.Xsqlite3_total_changes(tls, db)
		PyEval_SaveThread(ts)
		_PyThreadState_SetShuttingDown(ts) // the finalization, by another thread
		if rc := exec(c.sql); rc == sqlite3.SQLITE_OK {
			t.Errorf("%s: the statement does not fail", c.name)
		}
		if n := sqlite3.Xsqlite3_total_changes(tls, db); n != before {
			t.Errorf("%s: the statement has changed %d rows", c.name, n-before)
		}
		// The connection is as after any failed statement.
		if rc := exec("insert into t values ('d'), (1); drop table t"); c.setup == "" && rc != sqlite3.SQLITE_OK {
			t.Errorf("%s: the next statement fails: %d", c.name, rc)
		}
		if rc := sqlite3.Xsqlite3_close(tls, db); rc != sqlite3.SQLITE_OK {
			t.Errorf("%s: close: %d", c.name, rc)
		}
	}
}
