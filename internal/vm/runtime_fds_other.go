//go:build !darwin

package vm

import (
	"os"
	"os/signal"
	"sync/atomic"
)

// signal_note_fds are empty: only on darwin does the runtime's signal
// handler wake os/signal through a pipe.
var signal_note_fds [0]atomic.Int32

// signal_note_fd is false (signal_note_fds).
func signal_note_fd(fd int) bool { return false }

// signal_notify is signal.Notify.
func signal_notify(c chan<- os.Signal, sig os.Signal) { signal.Notify(c, sig) }
