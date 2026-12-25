//go:build darwin || linux

package vm

import (
	"testing"

	"golang.org/x/sys/unix"
)

const signalsProgram = `
import signal, os, subprocess
got = []
old = signal.signal(signal.SIGUSR2, lambda sig, frame: got.append(sig))
os.kill(os.getpid(), signal.SIGUSR2)
assert got == [signal.SIGUSR2]
signal.pthread_sigmask(signal.SIG_BLOCK, [signal.SIGUSR2])
os.kill(os.getpid(), signal.SIGUSR2)
assert signal.sigwait([signal.SIGUSR2]) == signal.SIGUSR2
signal.pthread_sigmask(signal.SIG_UNBLOCK, [signal.SIGUSR2])
signal.signal(signal.SIGUSR2, old)
assert os.system("exit 3") == 3 << 8
`

// TestMistakeSignals: a mistake under the mutex of the signals of the process
// leaves them to the other interpreters.
func TestMistakeSignals(t *testing.T) {
	const sig = int(unix.SIGUSR1)
	info := siginfo_t{si_signo: sig, si_code: SI_USER}
	mistakes(t, "a signal that there is not", func() { sighub_deliver(Py_NSIG, nil, false, info) })
	var none *_signals_runtime_state
	mistakes(t, "a mask", func() { none.setmask(1, SIG_BLOCK, 1, new(sigset_t)) })
	ts := newTestThreadState(t)
	mistakes(t, "a pending signal", func() { sighub_unhold(ts, none) })
	othersWork(t, signalsProgram)

	// The Go function of an action does not end.
	set, disp, chandler := sighub.set[sig], sighub.disp[sig], sighub.chandler[sig]
	with_lock(&sighub.mu, func() {
		sighub.set[sig], sighub.disp[sig] = true, sig_chandler
		sighub.chandler[sig] = func(int, siginfo_t) { panic("mistake") }
	})
	n := sighub.received[sig]
	mistakes(t, "the function of an action", func() { sighub_deliver(sig, nil, false, info) })
	with_lock(&sighub.mu, func() {
		if sighub.running[sig] != 0 || sighub.received[sig] == n {
			t.Errorf("the signal still runs: %d, received %d times", sighub.running[sig], sighub.received[sig]-n)
		}
		sighub.set[sig], sighub.disp[sig], sighub.chandler[sig] = set, disp, chandler
	})
	othersWork(t, signalsProgram)
}

// TestMistakeSignalsGivenBack: a mistake while a run that ends gives a signal back
// keeps neither that one nor the others from the next interpreter.
func TestMistakeSignalsGivenBack(t *testing.T) {
	ts := newInitializedThreadState(t)
	globals := PyDict_New()
	if PyRun_StringFlags(ts, []byte(`
import signal
signal.signal(signal.SIGUSR1, lambda sig, frame: None)
signal.signal(signal.SIGUSR2, signal.SIG_IGN)
`), Py_file_input, globals, globals, nil).IsNULL() {
		t.Fatal(formatExceptionForPanic(ts))
	}
	usr1, usr2 := int(unix.SIGUSR1), int(unix.SIGUSR2)
	with_lock(&sighub.mu, func() {
		if sighub.chans[usr1] == nil || !sighub.raw[usr2] {
			t.Fatal("the signals do not have the actions of the program")
		}
		close(sighub.chans[usr1]) // it is closed again when the run ends
	})
	mistakes(t, "the end of the signals", func() { _PySignal_Fini(ts) })
	with_lock(&sighub.mu, func() {
		for _, sig := range []int{usr1, usr2} {
			if sighub.set[sig] || sighub.raw[sig] || sighub.touched[sig] || sighub.chans[sig] != nil {
				t.Errorf("the signal %d is not given back", sig)
			}
		}
	})
	if ts.interp.signals.finished.Load() == nil {
		t.Error("the state of the run is not finished")
	}
	Py_FinalizeEx(ts)
	othersWork(t, signalsProgram)
}
