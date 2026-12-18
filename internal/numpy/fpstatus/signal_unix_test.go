//go:build unix

package fpstatus

import (
	"syscall"
	"time"
)

// selfSignal sends SIGURG to the process, the signal of the runtime's asynchronous
// preemption, until stop is closed. The runtime ignores the ones it did not send, but
// each runs its signal handler on a thread, between two instructions of whatever that
// thread was doing, which is the case the kernel's restoring of the FP state must cover.
func selfSignal(stop <-chan struct{}) {
	pid := syscall.Getpid()
	for {
		select {
		case <-stop:
			return
		default:
			syscall.Kill(pid, syscall.SIGURG)
			time.Sleep(50 * time.Microsecond)
		}
	}
}
