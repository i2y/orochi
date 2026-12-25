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
