//go:build (darwin || linux) && !orochi_nosqlite

package vm

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"weak"

	"golang.org/x/sys/unix"
)

// mistake is a mistake in the code of the package: a nil pointer.
func mistake() { PyErr_Clear(nil) }

// panicOf calls f and returns what it panics with, or nil.
func panicOf(f func()) (r any) {
	defer func() { r = recover() }()
	f()
	return nil
}

// checkMistake checks that the run of ts has ended by mistake().
func checkMistake(t *testing.T, ts *ThreadState) {
	t.Helper()
	f := PyInterpreterState_Fault(ts.interp)
	if f == nil || !PyInterpreterState_HasEnded(ts.interp) {
		t.Fatalf("the run has ended: %v, by %+v", PyInterpreterState_HasEnded(ts.interp), f)
	}
	if !strings.HasPrefix(f.Where, "vm.PyErr_Clear (") || !strings.Contains(string(f.Stack), "vm.mistake(") {
		t.Errorf("the fault is at %s\n%s", f.Where, f.Stack)
	}
}

// TestGuardHostMistake: a mistake of orochi's own in what PyThreadState_GuardHost calls ends
// the run at once, and says where it was.
func TestGuardHostMistake(t *testing.T) {
	ts := newGuardedThreadState(t)
	r := panicOf(func() { PyThreadState_GuardHost(ts, mistake) })
	if _, exit := r.(runExit); !exit {
		t.Errorf("PyThreadState_GuardHost panics with %v", r)
	}
	checkMistake(t, ts)
	if n, depth := len(ts.hostMarks), ts.hostDepth; n != 0 || depth != 0 {
		t.Errorf("%d marks, depth %d", n, depth)
	}
	// Of a boundary for work that belongs to no run, the caller gets it.
	if fault, panicked, _ := PyRuntime_GuardHost(mistake); fault == nil || panicked != nil || !strings.HasPrefix(fault.Where, "vm.PyErr_Clear (") {
		t.Errorf("PyRuntime_GuardHost: %+v, %v", fault, panicked)
	}
}

// TestRunGuard checks what run_guard does for each kind of panic, in a run that ends
// on a fault and in one that does not, as that of the orochi command.
func TestRunGuard(t *testing.T) {
	ts := newTestThreadState(t)
	rt := ts.interp.runtime
	if r := panicOf(func() { run_guard(rt, mistake) }); r == nil {
		t.Error("the mistake did not go on in a run that does not end on a fault")
	}
	endsOnFault(ts.interp)
	host := &HostPanic{Value: "mine"}
	if r := panicOf(func() { run_guard(rt, func() { panic(host) }) }); r != any(host) {
		t.Errorf("the panic of the host became %v", r)
	}
	if r := panicOf(func() { run_guard(rt, func() { panic(runExit{}) }) }); r != nil {
		t.Errorf("the end of a run became %v", r)
	}
	if PyInterpreterState_HasEnded(ts.interp) {
		t.Fatal("the run has ended")
	}
	run_guard(rt, func() {
		if !debug.SetPanicOnFault(true) {
			t.Error("a fault of mapped memory ends the process")
		}
	})
	if debug.SetPanicOnFault(false) {
		t.Error("the setting of the goroutine is not given back")
	}
	run_guard(rt, mistake)
	checkMistake(t, ts)
}

// reported calls f and returns what it writes to os.Stderr, as if no mistake had been
// reported before.
func reported(t *testing.T, f func()) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "stderr")
	file, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	defer func(old *os.File) { os.Stderr = old }(os.Stderr)
	os.Stderr = file
	faultReported.Store(false)
	f()
	text, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

// TestRunGuardLost makes mistakes that belong to no run that the host still asks
// about: the first one is written to os.Stderr, and nothing else happens.
func TestRunGuardLost(t *testing.T) {
	ts := newGuardedThreadState(t)
	rt := ts.interp.runtime
	gone := func() *_PyRuntimeState { return nil }
	for name, f := range map[string]func(){
		"no run": func() { run_guard_shared(mistake, gone) },
		"a run that is over": func() {
			PyRuntime_Over(ts.interp)
			run_guard(rt, mistake)
		},
		"a run that is over just then": func() {
			PyRuntime_Over(ts.interp) // after run_end_by has looked
			run_end_records(rt, &RunFault{Value: "a nil pointer", Stack: []byte("vm.mistake()")})
			rt.end.fault.Store(nil)
		},
		"recovered": func() {
			defer func() { run_fault_lost(recover()) }()
			mistake()
		},
	} {
		text := reported(t, func() { f(); f() })
		if strings.Count(text, "orochi: an internal error") != 1 || strings.Count(text, "vm.mistake(") != 1 ||
			!strings.Contains(text, "nil pointer") {
			t.Errorf("%s: %q", name, text)
		}
	}
	if PyInterpreterState_HasEnded(ts.interp) {
		t.Error("the run has ended")
	}
	host := &HostPanic{Value: "mine"}
	if r := panicOf(func() { run_guard_shared(func() { panic(host) }, gone) }); r != any(host) {
		t.Errorf("the panic of the host became %v", r)
	}

	// The host knows of the first mistake, and the second can come from it.
	ts = newGuardedThreadState(t)
	run_guard(ts.interp.runtime, mistake)
	if f := PyRuntime_Over(ts.interp); f == nil {
		t.Error("the host is not told of the mistake")
	}
	if text := reported(t, func() { run_guard(ts.interp.runtime, mistake) }); text != "" {
		t.Errorf("a mistake after the one that the host knows: %q", text)
	}
}

// TestRunEndParts makes mistakes in parts of the end of a run: the others are done
// all the same.
func TestRunEndParts(t *testing.T) {
	main, _ := sandboxedRun(t)
	rt := main.interp.runtime
	var cancels []*ThreadCancel
	for i := range 3 {
		ts := PyThreadState_New(main.interp)
		c := &ThreadCancel{ts: ts, home: ts}
		c.hub.init(ts)
		if i == 1 {
			c.ts = nil // its end fails
		}
		ts.cancelShared.Store(c)
		cancels = append(cancels, c)
	}
	main.interp.hostAsync = new(hostAsync) // hostasync_fini fails
	exits := 0
	for i := range 3 {
		Py_AtExit(main, func() {
			if exits++; i == 1 {
				mistake()
			}
		})
	}
	returns(t, func() { run_end(rt) })
	if f := PyInterpreterState_Fault(main.interp); f == nil || !strings.Contains(string(f.Stack), "(*ThreadCancel).end(") {
		t.Errorf("the fault is %+v", f)
	}
	for i, c := range cancels {
		if c.stage.Load() != cancelHard || !c.mu.TryLock() {
			t.Errorf("cancellation %d has not ended, or is locked", i)
		} else {
			c.mu.Unlock()
		}
	}
	signals := func() bool {
		sighub.mu.Lock()
		defer sighub.mu.Unlock()
		return sighub.runs[weak.Make(rt)] != nil
	}
	if !signals() {
		t.Error("the run has no signals before its end")
	}
	returns(t, func() {
		run_thread_gone(main)
		PyRuntime_CloseEnded(main)
	})
	if signals() {
		t.Error("the run still has its signals")
	}
	if exits != 3 {
		t.Errorf("%d exit functions ran, want 3", exits)
	}
}

// TestRunEndInterpreterMakerGone ends a run by a mistake of the thread that makes a
// subinterpreter, which has no GIL yet, or that takes one out of the list: the end of
// the run does not wait for that thread.
func TestRunEndInterpreterMakerGone(t *testing.T) {
	config := _PyInterpreterConfig_INIT()
	for name, f := range map[string]func(ts *ThreadState){
		"made": func(ts *ThreadState) {
			var interp *Interpreter
			_PyInterpreterState_New(ts, ts.interp.runtime, ts, &interp)
			if interp == nil {
				t.Error("no interpreter")
			}
			mistake()
		},
		"deleted": func(ts *ThreadState) {
			if !interp_begin_delete(newSubinterp(t, ts, config)) {
				t.Error("the thread does not delete the interpreter")
			}
			mistake()
		},
	} {
		t.Run(name, func(t *testing.T) {
			main, sb := sandboxedRun(t)
			within(t, "the thread", endedRun(main, f))
			checkMistake(t, main)
			returns(t, func() { PyRuntime_CloseEnded(main) })
			if n := len(subinterpIDs(main.interp.runtime)); n != 2 {
				t.Errorf("%d interpreters, want 2", n)
			}
			if n := sb.refs.Load(); n != 1 {
				t.Errorf("the sandbox has %d uses after the end of the run, want 1", n)
			}
		})
	}
}

// TestRunEndGILOfNoThreadState ends a run by a mistake in the middle of taking or
// releasing the GIL, when it is locked and no thread state counts as attached.
func TestRunEndGILOfNoThreadState(t *testing.T) {
	for name, f := range map[string]func(ts *ThreadState){
		"released": func(ts *ThreadState) {
			tstate_deactivate(ts)
			mistake()
		},
		"taken": func(ts *ThreadState) {
			PyEval_SaveThread(ts)
			_PyEval_AcquireLock(ts)
			mistake()
		},
	} {
		ts := newGuardedThreadState(t)
		PyEval_SaveThread(ts)
		within(t, name, endedRun(ts, f))
		checkMistake(t, ts)
		if run_holds_gil(ts.interp.runtime) {
			t.Errorf("%s: the GIL is still locked", name)
		}
	}
}

// TestRunEndGILTakenByAnother ends a thread that had the GIL while another one takes it:
// between the two steps in which take_gil locks the GIL and says who has it.
func TestRunEndGILTakenByAnother(t *testing.T) {
	first := newGuardedThreadState(t)
	other := PyThreadState_New(first.interp)
	other.thread = new(runThread)
	PyEval_SaveThread(first)
	gil := first.interp.ceval.gil
	if gil.lastHolder.Load() != first {
		t.Fatal("the thread had not the GIL")
	}
	done := make(chan struct{})
	func() {
		MUTEX_LOCK(&gil.mutex)
		defer MUTEX_UNLOCK(&gil.mutex)
		gil.locked.Store(1)
		go func() {
			defer close(done)
			run_release_gils(first)
		}()
		if !comesTrue(waitsIn("sync.Mutex.Lock", "run_release_gils")) {
			t.Error("the thread that ends does not wait for the other to have the GIL")
		}
		gil.lastHolder.Store(other)
	}()
	within(t, "the end of the thread", done)
	if gil.locked.Load() != 1 {
		t.Error("the thread that ended released the GIL of the other")
	}
	gil.locked.Store(0)
}

// TestIntrCallPanics makes a mistake in a system call that a signal can interrupt:
// the thread has its signal mask back and gets no more signals.
func TestIntrCallPanics(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ts, cancel := newCancelTest(t)
	urgent := func() bool { mask := exec_thread_getmask(); return mask.has(int(unix.SIGURG)) }
	for _, mode := range []intrMode{intr_again, intr_partial, intr_once, intr_wait} {
		e := eintr_start(ts)
		if panicOf(func() { intr_call(ts, e, mode, func() int { mistake(); return 0 }) }) == nil {
			t.Fatal("the mistake does not go on")
		}
		if p, _ := e.pipe(); p.call.active || !p.mu.TryLock() {
			t.Errorf("mode %d: the call is still active, or its pipe locked", mode)
		} else {
			p.mu.Unlock()
		}
		if urgent() {
			t.Errorf("mode %d: the thread blocks SIGURG after the call", mode)
		}
	}
	// The same while a goroutine sends the signals.
	e := eintr_start(ts)
	p, _ := e.pipe()
	if panicOf(func() {
		intr_call(ts, e, intr_partial, func() int {
			cancel()
			if !comesTrue(func() bool {
				p.mu.Lock()
				defer p.mu.Unlock()
				return p.call.interrupting
			}) {
				t.Error("nothing interrupts the call")
			}
			mistake()
			return 0
		})
	}) == nil {
		t.Fatal("the mistake does not go on")
	}
	if !comesTrue(func() bool { return !waitsIn("sleep", "(*intrPipe).interrupt_run")() }) {
		t.Error("the thread still gets signals")
	}
	if urgent() {
		t.Error("the thread blocks SIGURG after the call")
	}
}

// TestCancelCallPanics makes a mistake in a call that has a goroutine of its own, as
// the context of its Run could end before it: the run ends, and the thread that waits
// for the call with it.
func TestCancelCallPanics(t *testing.T) {
	ts, _ := newCancelTest(t)
	endsOnFault(ts.interp)
	PyEval_SaveThread(ts)
	all := cancelGivenUpAll.Load()
	done := endedRun(ts, func(ts *ThreadState) {
		ctx, end := context.WithCancel(context.Background())
		defer end()
		PyThreadState_WatchContext(ts, ctx, 0)
		PyEval_SaveThread(ts)
		cancel_call(ts, eintr_start(ts), func() int { mistake(); return 0 })
		PyEval_RestoreThread(ts)
	})
	if _, ok := within(t, "the thread", done).(runExit); !ok {
		t.Error("the thread went on")
	}
	checkMistake(t, ts)
	if n := ts.interp.runtime.cancelGivenUp.Load(); n != 0 || cancelGivenUpAll.Load() != all {
		t.Errorf("%d calls count as given up", n)
	}
}

// TestCancelGuard makes a mistake in what ends a call of a thread, on the goroutine
// that the cancellation starts for it.
func TestCancelGuard(t *testing.T) {
	ts, cancel := newCancelTest(t)
	endsOnFault(ts.interp)
	b := cancel_block(ts, unblocksWithMistake{})
	cancel()
	if !comesTrue(func() bool { return PyInterpreterState_HasEnded(ts.interp) }) {
		t.Fatal("the run does not end")
	}
	checkMistake(t, ts)
	returns(t, func() { b.end() })
}

type unblocksWithMistake struct{}

func (unblocksWithMistake) unblock() { mistake() }

// TestHostRunMistake makes a mistake of orochi's on the goroutine of the work of a
// coroutine function, while the call waits for it and when nobody does: it ends the
// run, and is no panic of the host's.
func TestHostRunMistake(t *testing.T) {
	for _, dropped := range []bool{false, true} {
		ts := newGuardedThreadState(t)
		b := newTestHostBell(t)
		b.home.runtime = weak.Make(ts.interp.runtime)
		r := newTestHostRun(b)
		if dropped {
			b.drop(r)
		}
		if p := panicOf(func() { r.main(func(context.Context) { mistake() }) }); p != nil {
			t.Errorf("dropped %v: the goroutine panicked: %v", dropped, p)
		}
		checkMistake(t, ts)
		if r.panicked != nil {
			t.Errorf("dropped %v: the panic counts as the host's: %v", dropped, r.panicked)
		}
	}
}
