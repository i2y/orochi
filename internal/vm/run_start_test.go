//go:build (darwin || linux) && !orochi_nosqlite

package vm

import (
	"runtime"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"testing"
)

// importMistakes makes the start of the built-in module name a mistake in the code of
// the package while on is set, for the runs that begin before undo is called.
func importMistakes(t *testing.T, name string) (on *atomic.Bool, undo func()) {
	t.Helper()
	on = new(atomic.Bool)
	for i := range PyImport_Inittab {
		if e := &PyImport_Inittab[i]; e.name == name {
			init := e.initfunc
			e.initfunc = func(ts *ThreadState) Value {
				if on.Load() {
					mistake()
				}
				return init(ts)
			}
			return on, func() { e.initfunc = init }
		}
	}
	t.Fatalf("no built-in module %s", name)
	return nil, nil
}

// hostStart starts a run as the public package does, and gives it up when that fails.
func hostStart(sb *Sandbox) (ts *ThreadState, fault *RunFault) {
	var config PyConfig
	PyConfig_InitIsolatedConfig(&config)
	config.Stdin, config.Stdout, config.Stderr = strings.NewReader(""), new(strings.Builder), new(strings.Builder)
	config.WriteBytecode = 0
	config.Sandbox = sb
	config.Embedded = 1
	config.EndOnFault = true
	config.InitMain = 0
	fault = PyRuntime_Guard(&config, func() {
		if ts, _ = Py_InitializeFromConfig(&config); ts != nil {
			Py_InitializeMain(ts)
		}
	})
	if fault != nil {
		PyRuntime_GiveUp(&config)
		return nil, fault
	}
	return ts, nil
}

// openSince returns a function that gives the number of the interpreters that are open
// and were not when openSince was called.
func openSince() func() int {
	open := func() map[*Interpreter]bool {
		openInterps.Lock()
		defer openInterps.Unlock()
		set := map[*Interpreter]bool{}
		for wi := range openInterps.set {
			if interp := wi.Value(); interp != nil {
				set[interp] = true
			}
		}
		return set
	}
	before := open()
	return func() (n int) {
		for interp := range open() {
			if !before[interp] {
				n++
			}
		}
		return n
	}
}

// TestRunStartMistake makes a mistake in the start of a run, before it has a boundary:
// the start returns it, nothing of the run is left, and the next start works.
func TestRunStartMistake(t *testing.T) {
	if f := PyRuntime_Guard(nil, mistake); f == nil || !strings.HasPrefix(f.Where, "vm.PyErr_Clear (") {
		t.Errorf("before the run: the fault is %+v", f)
	}
	for _, name := range []string{"_thread", "_weakref", "_warnings", "_io", "posix", "_codecs"} {
		sb, err := NewSandbox(SandboxConfig{Read: []string{testStdlibDir, PREFIX}})
		if err != nil {
			t.Fatal(err)
		}
		left, goroutines := openSince(), runtime.NumGoroutine()
		on, undo := importMistakes(t, name)
		on.Store(true)
		returns(t, func() {
			if _, f := hostStart(sb); f == nil || !strings.HasPrefix(f.Where, "vm.PyErr_Clear (") || !strings.Contains(string(f.Stack), ".Py_Initialize") {
				t.Errorf("%s: the fault is %+v", name, f)
			}
		})
		undo()
		if n := left(); n != 0 {
			t.Errorf("%s: %d interpreters are left open", name, n)
		}
		if n := sb.refs.Load(); n != 1 {
			t.Errorf("%s: the sandbox has %d uses, want 1", name, n)
		}
		if !comesTrue(func() bool { return runtime.NumGoroutine() <= goroutines }) {
			t.Errorf("%s: %d goroutines, %d before", name, runtime.NumGoroutine(), goroutines)
		}
		returns(t, func() {
			ts, f := hostStart(sb)
			if f != nil {
				t.Errorf("%s: the next start: %+v", name, f)
				return
			}
			if PyInterpreterState_HasEnded(ts.interp) || !ts.thread.host {
				t.Errorf("%s: the next run has ended, or its thread is not the host's", name)
			}
			PyRuntime_Abandon(ts)
		})
		sb.Release()
	}
}

// TestRunStartMistakeEarly gives up runs that have no thread state yet.
func TestRunStartMistakeEarly(t *testing.T) {
	left := openSince()
	PyRuntime_GiveUp(new(PyConfig))
	config := &PyConfig{EndOnFault: true}
	rt, _ := _PyRuntime_Initialize(config)
	if rt.end.ch == nil {
		t.Fatal("a mistake would end the process")
	}
	PyRuntime_GiveUp(config)
	config = &PyConfig{EndOnFault: true}
	rt, _ = _PyRuntime_Initialize(config)
	f := PyRuntime_Guard(config, func() {
		_PyInterpreterState_Enable(rt)
		var interp *Interpreter
		_PyInterpreterState_New(nil, rt, nil, &interp)
		mistake()
	})
	if f == nil || !rt.end.ended.Load() || left() > 1 {
		t.Errorf("the fault is %+v, the run has ended: %v, %d interpreters are open", f, rt.end.ended.Load(), left())
	}
	returns(t, func() { PyRuntime_GiveUp(config) })
	if n := left(); n != 0 {
		t.Errorf("%d interpreters are left open", n)
	}
}

// TestRunStartMistakeSubinterpreter makes a mistake in the start of a subinterpreter:
// the run ends, and its end waits for nobody.
func TestRunStartMistakeSubinterpreter(t *testing.T) {
	for _, name := range []string{"_thread", "posix"} {
		sb, err := NewSandbox(SandboxConfig{Read: []string{testStdlibDir, PREFIX}})
		if err != nil {
			t.Fatal(err)
		}
		left := openSince()
		on, undo := importMistakes(t, name)
		main, f := hostStart(sb)
		if f != nil {
			t.Fatalf("the start: %+v", f)
		}
		PyEval_SaveThread(main)
		on.Store(true)
		within(t, name, endedRun(main, func(ts *ThreadState) {
			config := _PyInterpreterConfig_INIT()
			_PyXI_NewInterpreter(ts, &config, nil, nil, nil)
		}))
		undo()
		checkMistake(t, main)
		if n := main.interp.runtime.interpreters.making; n != 0 {
			t.Errorf("%s: %d threads count as making an interpreter", name, n)
		}
		returns(t, func() { PyRuntime_CloseEnded(main) })
		if n := left(); n != 0 {
			t.Errorf("%s: %d interpreters are left open", name, n)
		}
		if n := sb.refs.Load(); n != 1 {
			t.Errorf("%s: the sandbox has %d uses, want 1", name, n)
		}
		sb.Release()
	}
}

// TestRunFailed makes a mistake in the boundary of a Run, before and after the end of
// its thread: the run ends, and the thread has no GIL.
func TestRunFailed(t *testing.T) {
	for _, after := range []bool{false, true} {
		ts := newGuardedThreadState(t)
		func() {
			defer func() {
				if !PyThreadState_RunFailed(ts, recover()) {
					t.Error("the mistake goes on")
				}
			}()
			PyThreadState_EnterRun(ts)
			if after {
				PyThreadState_RunEnded(ts, nil)
				PyEval_SaveThread(ts)
			}
			mistake()
		}()
		checkMistake(t, ts)
		if run_holds_gil(ts.interp.runtime) || !ts.thread.gone.Load() {
			t.Errorf("after %v: the thread has the GIL, or goes on", after)
		}
	}
	ts := newGuardedThreadState(t)
	func() {
		defer func() {
			if PyThreadState_RunFailed(ts, recover()) || PyInterpreterState_HasEnded(ts.interp) {
				t.Error("the panic of the host ends the run")
			}
		}()
		PyThreadState_EnterRun(ts)
		panic(&HostPanic{Value: "mine"})
	}()
}

// TestGuardsKeepSettingOfHost checks whose setting of debug.SetPanicOnFault the
// boundaries take for the host's, which decides whether a fault at a wild address ends
// the process: not one that a boundary around them has set.
func TestGuardsKeepSettingOfHost(t *testing.T) {
	setting := func() (set bool) {
		set = debug.SetPanicOnFault(true)
		debug.SetPanicOnFault(set)
		return set
	}
	defer debug.SetPanicOnFault(debug.SetPanicOnFault(false))
	ts := newGuardedThreadState(t)
	wild := func() { panic(wildFault{}) }
	for _, host := range []bool{false, true} {
		debug.SetPanicOnFault(host)
		PyRuntime_Guard(nil, func() {
			if set := setting(); set != host {
				t.Errorf("the parts of a start find the setting %v, the host has %v", set, host)
			}
			PyRuntime_Guard(&PyConfig{}, func() {
				if !setting() {
					t.Error("a part of a start has the setting off")
				}
			})
		})
		if set := setting(); set != host {
			t.Errorf("the host finds the setting %v after a start, it had %v", set, host)
		}
	}
	// The setting is on. In a thread of the run that is orochi's own doing.
	if r := panicOf(func() { run_guard(ts.interp.runtime, wild) }); r != any(wildFault{}) || PyInterpreterState_HasEnded(ts.interp) {
		t.Errorf("in a thread the fault became %v", r)
	}
	if r := panicOf(func() { PyInterpreterState_Guard(ts.interp, wild) }); r != nil || !PyInterpreterState_HasEnded(ts.interp) {
		t.Errorf("for a host that has the setting on the fault became %v", r)
	}
}
