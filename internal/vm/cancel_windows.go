//go:build windows

package vm

// cancelHub wakes the waits of the thread of a cancellation (cancel.go):
// none on Windows, whose waits nothing interrupts (signalmodule_windows.go
// has no interruption of a wait). The interrupt is raised when the wait
// returns.
type cancelHub struct{}

func (h *cancelHub) init(ts *ThreadState) {}

// event returns nil, a channel that is never ready.
func (h *cancelHub) event() <-chan struct{} { return nil }

func (h *cancelHub) wake() {}

func (h *cancelHub) close() {}

// cancel_owns_fd is false: no call goes on by itself.
func cancel_owns_fd(fd int) bool { return false }
