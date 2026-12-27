package vm

import (
	"syscall"

	"golang.org/x/sys/unix"
)

// threadKiller returns a function that sends a signal to the thread that calls
// threadKiller.
func threadKiller() func(sig int) {
	tid := unix.Gettid()
	return func(sig int) { unix.Tgkill(unix.Getpid(), tid, syscall.Signal(sig)) }
}
