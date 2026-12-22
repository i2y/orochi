//go:build darwin || linux

// Where the descriptors of the Go runtime (runtime_fds.go) and those of
// orochi itself are: out of the way of a Python program, and in no child.

package vm

import (
	"os"
	"os/signal"
	"slices"
	"sync/atomic"
	_ "unsafe" // for go:linkname

	"golang.org/x/sys/unix"
)

//go:linkname poll_runtime_pollServerInit internal/poll.runtime_pollServerInit
func poll_runtime_pollServerInit()

const (
	// startup_fds_top is the highest number that UseCFileDescriptors gives a
	// descriptor of the runtime.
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
// closes them first, so that they are not open for the pass_fds of
// subprocess, as in CPython.
func runtime_child_fds() []int {
	fds := slices.Clone(poll_fds())
	for i := range signal_note_fds {
		if fd := signal_note_fds[i].Load(); fd != 0 {
			fds = append(fds, int(fd))
		}
	}
	if own := own_fds.Load(); own != nil {
		for _, o := range *own {
			if o.open() {
				fds = append(fds, o.fd)
			}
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

// poll_fds_found is what poll_fds found: the runtime keeps the descriptors
// of its poller for good.
var poll_fds_found atomic.Pointer[[]int]

// poll_fds returns the descriptors of the runtime's poller. They have low
// numbers, or the highest ones that UseCFileDescriptors gives them.
func poll_fds() []int {
	if fds := poll_fds_found.Load(); fds != nil {
		return *fds
	}
	count := 1 // a kqueue
	if !__APPLE__ {
		count = 2 // an epoll and an eventfd
	}
	var fds []int
	for fd := 3; fd < 4096; fd++ {
		if poll_IsPollDescriptor(uintptr(fd)) {
			if fds = append(fds, fd); len(fds) == count {
				poll_fds_found.Store(&fds)
				break
			}
		}
	}
	return fds
}

/* --- the descriptors that orochi opens for itself ------------------------ */

// own_fds_from is the lowest number that own_fd_high gives a descriptor,
// when the limit allows it: above the numbers that a program counts on, and
// below FD_SETSIZE, as darwin's waits on devices use select (fd_poll).
const own_fds_from = 256

// own_fd_entry is a descriptor that orochi opened for itself. pipe is the
// interrupt fd (signalmodule_eintr.go) of which it is an end, and id its
// identity.
type own_fd_entry struct {
	fd   int
	id   fd_identity
	pipe *intrPipe
}

// open reports whether o is still what orochi opened: the program that
// embeds the interpreter may have closed an end of an interrupt fd.
func (o own_fd_entry) open() bool { return o.pipe == nil || o.id.is(o.fd) }

// own_fds are the descriptors that orochi opened for itself; nil for none.
var own_fds atomic.Pointer[[]own_fd_entry]

// own_fd_find returns the entry of fd in own_fds, or the zero own_fd_entry.
func own_fd_find(fd int) own_fd_entry {
	if own := own_fds.Load(); own != nil {
		for _, o := range *own {
			if o.fd == fd && o.open() {
				return o
			}
		}
	}
	return own_fd_entry{}
}

// own_fd reports whether fd is a descriptor that orochi opened for itself.
func own_fd(fd int) bool { return fd > 2 && own_fd_find(fd).fd == fd }

// own_fds_add adds o to own_fds.
func own_fds_add(o own_fd_entry) {
	own_fds_update(func(own []own_fd_entry) []own_fd_entry { return append(own, o) })
}

// own_fds_remove takes fd out of own_fds, as an end of pipe, but not that of
// another interrupt fd that has the number now.
func own_fds_remove(fd int, pipe *intrPipe) {
	own_fds_update(func(own []own_fd_entry) []own_fd_entry {
		return slices.DeleteFunc(own, func(o own_fd_entry) bool { return o.fd == fd && o.pipe == pipe })
	})
}

// own_fds_update replaces the descriptors with what update makes of a copy
// of them.
func own_fds_update(update func([]own_fd_entry) []own_fd_entry) {
	for {
		old := own_fds.Load()
		var own []own_fd_entry
		if old != nil {
			own = slices.Clone(*old)
		}
		own = update(own)
		if own_fds.CompareAndSwap(old, &own) {
			return
		}
	}
}

// own_fd_high moves fd, which orochi opened for itself and nobody knows yet,
// above the low numbers, and returns its number.
func own_fd_high(fd int) int {
	if high, err := own_fd_dup(fd); err == nil {
		unix.Close(fd)
		return high
	}
	return fd
}

// own_fd_dup duplicates fd, a descriptor that orochi opened for itself, to a
// high number: from own_fds_from on, or one of the last that a smaller
// RLIMIT_NOFILE allows.
func own_fd_dup(fd int) (int, error) {
	high, err := unix.FcntlInt(uintptr(fd), unix.F_DUPFD_CLOEXEC, own_fds_from)
	if err == unix.EINVAL {
		if lim, ok := nofile_getrlimit(); ok && lim.Cur > 32 && lim.Cur <= own_fds_from {
			high, err = unix.FcntlInt(uintptr(fd), unix.F_DUPFD_CLOEXEC, int(lim.Cur)-16)
		}
	}
	return high, err
}
