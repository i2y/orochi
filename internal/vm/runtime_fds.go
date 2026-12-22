// The descriptors of the Go runtime and of orochi, which Python code does
// not see.
//
// orochi: the process has a few descriptors that no C program has: the
// runtime's poller (a kqueue on darwin; an epoll and an eventfd on linux)
// and, on darwin, the pipe through which its signal handler wakes os/signal.
// The runtime ends the process when one of its own is closed, replaced or
// written to, while Python programs do close every number they do not know:
// a daemon calls os.closerange(3, 256) or closes each number in a loop. In
// CPython those numbers are not open, so here they are not open either: each
// function that takes a descriptor from Python code fails with EBADF for
// them (sandboxFdHold and its neighbours in sandbox_fds.go, which they all
// call), and os.closerange passes over them. A sandboxed interpreter needs
// none of this, as its table holds only its own descriptors.
//
// The same holds for the descriptors that orochi opens for itself
// (own_fd_keep in startup_fds_unix.go), which a C program does not have
// either. They are not open for Python code (hidden_fd), but an interrupt fd
// makes way when os.dup2 puts another file on its number (intr_fd_yield).
//
// The orochi command and the programs of orochi-compile have the runtime's
// out of the way of the program too (internal/runtimefds).

package vm

import (
	_ "unsafe" // for go:linkname
)

// poll_IsPollDescriptor reports whether fd belongs to the runtime's poller.
// Go keeps it reachable for the programs that close the descriptors they
// inherit.
//
//go:linkname poll_IsPollDescriptor internal/poll.IsPollDescriptor
func poll_IsPollDescriptor(fd uintptr) bool

// runtime_owns_fd reports whether fd is a descriptor of the Go runtime. It is never one of the standard streams: the runtime
// opens those that are closed before it makes any of its own.
func runtime_owns_fd(fd int) bool {
	return fd > 2 && (poll_IsPollDescriptor(uintptr(fd)) || signal_note_fd(fd))
}

// hidden_fd reports whether fd is a descriptor that is not open for Python
// code: one of the Go runtime or of orochi itself.
func hidden_fd(fd int) bool {
	return runtime_owns_fd(fd) || own_fd(fd)
}

// runtime_fds_max bounds the numbers that runtime_closerange asks about: the
// runtime makes its descriptors when the process starts, so they have the
// lowest numbers that were free, or the first from the number that
// internal/runtimefds chose. An interrupt fd above it is closed, and the
// next wait makes a new one.
const runtime_fds_max = 1 << 16

// runtime_closerange calls closerange for the parts of [first, last] between
// the descriptors that are hidden from Python code.
func runtime_closerange(first, last int, closerange func(first, last int)) {
	first = max(first, 0)
	for fd := first; fd <= last && fd < runtime_fds_max; fd++ {
		if hidden_fd(fd) {
			if first < fd {
				closerange(first, fd-1)
			}
			first = fd + 1
		}
	}
	if first <= last {
		closerange(first, last)
	}
}
