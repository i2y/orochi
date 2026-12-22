//go:build darwin || linux

// Where the Go runtime's descriptors are (runtime_fds.go): out of the way of
// a Python program, and in no child.

package vm

import (
	"os"
	"os/signal"
	_ "unsafe" // for go:linkname

	"golang.org/x/sys/unix"
)

//go:linkname poll_runtime_pollServerInit internal/poll.runtime_pollServerInit
func poll_runtime_pollServerInit()

const (
	// startup_fds_top is the highest number that UseCFileDescriptors gives a
	// descriptor of the runtime. signal_notify looks for them below 256.
	startup_fds_top = 254
	// startup_fds_count is how many the runtime has: a kqueue and the two
	// ends of a pipe.
	startup_fds_count = 3
)

// UseCFileDescriptors makes the runtime open its descriptors now, with the
// highest numbers up to startup_fds_top. python3 has none of them: the
// numbers from 3 on are free in it, and programs use them (os.dup2(fd, 3)
// before os.execv), which fails for a number that the runtime has. The
// command calls it before Python starts and before anything else uses
// os/signal. A descriptor that the runtime has opened already, as it does
// for a non-blocking standard input, stays where it is.
//
// orochi: on linux golang.org/x/sys/cpu reads a file before main, and so the
// runtime has opened all its descriptors by then: they keep their numbers.
//
// The runtime's poller would otherwise open its descriptors at the first
// timer, and could then take a number that the program has just closed.
func UseCFileDescriptors() {
	if !__APPLE__ {
		return
	}
	// A new descriptor has the lowest free number: with the lower numbers
	// taken, the runtime gets the last ones.
	var taken []int
	fd, err := unix.Open(os.DevNull, unix.O_RDONLY|unix.O_CLOEXEC, 0)
	for err == nil {
		taken = append(taken, fd)
		if fd >= startup_fds_top {
			break
		}
		fd, err = unix.FcntlInt(uintptr(fd), unix.F_DUPFD_CLOEXEC, 3)
	}
	low := max(len(taken)-startup_fds_count, 0)
	for _, fd := range taken[low:] {
		unix.Close(fd)
	}

	poll_runtime_pollServerInit()
	// The pipe of the signals comes with the first signal that os/signal
	// catches.
	c := make(chan os.Signal, 1)
	sighub.mu.Lock()
	signal_notify(c, unix.SIGWINCH)
	signal.Stop(c)
	sighub.mu.Unlock()

	for _, fd := range taken[:low] {
		unix.Close(fd)
	}
}

// runtime_child_fds returns the descriptors that a child of fork inherits
// and that are not open for Python code: the runtime's and orochi's own. It
// closes them first, so that they are not open for the file actions of
// posix_spawn and the pass_fds of subprocess, as in CPython.
func runtime_child_fds() []int {
	var fds []int
	for fd := 3; fd < 1024; fd++ {
		if hidden_fd(fd) {
			fds = append(fds, fd)
		}
	}
	return fds
}

// runtime_child_close closes fds in a child of fork (runtime_child_fds).
//
//go:norace
//go:nosplit
func runtime_child_close(fds []int) {
	for _, fd := range fds {
		posixsubprocess_child_close(fd)
	}
}
