//go:build darwin || linux

package vm

import (
	"testing"
	"weak"

	"golang.org/x/sys/unix"
)

// guardedRun returns a run that a mistake ends.
func guardedRun(t *testing.T) *ThreadState {
	ts := newTestThreadState(t)
	endsOnFault(ts.interp)
	return ts
}

// checkEndedBy checks that a mistake of orochi's has ended the run of ts.
func checkEndedBy(t *testing.T, ts *ThreadState) {
	t.Helper()
	if f := PyInterpreterState_Fault(ts.interp); f == nil || f.Where == "" || !PyInterpreterState_HasEnded(ts.interp) {
		t.Errorf("the run has ended: %v, by %+v", PyInterpreterState_HasEnded(ts.interp), f)
	}
}

// TestFinalizerQueueMistake makes mistakes in the queue of the finalizers: on Go's
// goroutine, and with the mutex of the queue held, which that goroutine takes too.
func TestFinalizerQueueMistake(t *testing.T) {
	ts := guardedRun(t)
	finalizerEnqueueMade(interpreterWeakPointer(ts.interp), nil, 0, 0)
	checkEndedBy(t, ts)

	noType := finQueued{o: &Object{}}
	for name, f := range map[string]func(fs *finalizerState, ts *ThreadState){
		"dropInterrupted": func(fs *finalizerState, ts *ThreadState) { fs.dropInterrupted(ts) },
		"takeNext":        func(fs *finalizerState, _ *ThreadState) { fs.takeNext(-1) },
	} {
		ts := guardedRun(t)
		fs := &ts.interp.fin
		fs.queue = append(fs.queue, noType)
		fs.nqueued.Add(1)
		run_guard(ts.interp.runtime, func() { f(fs, ts) })
		returns(t, func() {
			fs.mu.Lock()
			defer fs.mu.Unlock()
			fs.queue = nil
			fs.nqueued.Store(0)
		})
		if checkEndedBy(t, ts); t.Failed() {
			t.Fatal(name)
		}
	}
}

// TestUnwindingMistake makes a mistake in the collection of an unwinding: it ends the
// run that has started it, and another run can start the next one.
func TestUnwindingMistake(t *testing.T) {
	noUnwinding(t)
	for name, f := range map[string]func(run *unwindRun){
		"collect":   func(run *unwindRun) { run.collect(false) },
		"goOnLater": func(run *unwindRun) { run.round.goOnLater() },
	} {
		ts := guardedRun(t)
		run := &unwindRun{start: 1, low: 1, goal: 1, until: unwindPatience, starter: weak.Make(ts.interp.runtime)}
		with_lock(&gcUnwind, func() {
			run.newRound()
			run.round.interps = []*Interpreter{nil}
			gcUnwind.run.Store(run)
		})
		f(run)
		if !comesTrue(func() bool { return PyInterpreterState_HasEnded(ts.interp) && !PyGC_Unwinding() }) {
			t.Fatalf("%s: the run does not end, or the unwinding goes on", name)
		}
		checkEndedBy(t, ts)
	}
}

// TestSignalMistakeOfOneRun breaks what the hub of the signals knows of one run: a signal
// ends that run and reaches the other one, each time, and one whose delivery fails
// altogether does not end the program.
func TestSignalMistakeOfOneRun(t *testing.T) {
	const sig = int(unix.SIGUSR1)
	other := newInitializedThreadState(t)
	globals := PyDict_New()
	run := func(src string) {
		t.Helper()
		if PyRun_StringFlags(other, []byte(src), Py_file_input, globals, globals, nil).IsNULL() {
			t.Fatal(formatExceptionForPanic(other))
		}
	}
	run("import signal\ngot = []\nold = signal.signal(signal.SIGUSR1, lambda *a: got.append(a[0]))")
	defer run("signal.signal(signal.SIGUSR1, old)")

	ts := newInitializedThreadState(t)
	endsOnFault(ts.interp)
	state := sighub_state(ts.interp)
	table := state.threads.table
	with_lock(&sighub.mu, func() {
		main := new(sigthread)
		main.mask.add(sig)
		state.threads.table = map[PyThread_ident_t]*sigthread{state.threads.main: main, 0: nil}
	})
	defer with_lock(&sighub.mu, func() { state.threads.table = table })
	run("n = 0")
	for range 3 {
		sighub_caught_one(sig)
		run("n += 1\nassert got == [signal.SIGUSR1] * n, got")
	}
	checkEndedBy(t, ts)
	if out := reported(t, func() { sighub_caught_one(Py_NSIG) }); out == "" {
		t.Error("the mistake of no run is not reported")
	}
	run("assert len(got) == 3")
}
