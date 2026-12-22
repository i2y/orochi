//go:build !darwin

package vm

import (
	"os"
	"os/signal"
)

// signal_note_fd is false: only on darwin does the runtime's signal handler
// wake os/signal through a pipe.
func signal_note_fd(fd int) bool { return false }

// signal_notify is signal.Notify.
func signal_notify(c chan<- os.Signal, sig os.Signal) { signal.Notify(c, sig) }
