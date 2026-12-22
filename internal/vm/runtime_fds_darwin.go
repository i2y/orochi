package vm

import (
	"os"
	"os/signal"
	"sync/atomic"

	"golang.org/x/sys/unix"
)

// signal_note_fds are the read and the write end of the pipe of the
// runtime's signal handler (sigNoteSetup), 0 when they are not known.
var signal_note_fds [2]atomic.Int32

func signal_note_fd(fd int) bool {
	return int32(fd) == signal_note_fds[0].Load() || int32(fd) == signal_note_fds[1].Load()
}

// signal_note_scan is the count of numbers that signal_notify looks at when
// the pipe of the runtime does not have the numbers that it should have.
const signal_note_scan = 4096

// signal_note_done is whether signal_notify ran.
var signal_note_done bool

// signal_notify is signal.Notify, which makes the pipe of the runtime at the
// first call of the process. The pipe gets the two lowest numbers that are
// free, those of a pipe that is made and closed just before it. When another
// thread opened a file in between, it is looked for by the flags that
// sigNoteSetup gives it: the read end is in blocking mode and the write end
// is not. When the program that embeds the interpreter called Notify before,
// the pipe stays unknown. The caller holds sighub.mu.
func signal_notify(c chan<- os.Signal, sig os.Signal) {
	if signal_note_done {
		signal.Notify(c, sig)
		return
	}
	signal_note_done = true
	var next [2]int
	known := unix.Pipe(next[:]) == nil
	if known {
		unix.Close(next[0])
		unix.Close(next[1])
	}
	signal.Notify(c, sig)
	if known && signal_note_end(next[0], unix.O_RDONLY) && signal_note_end(next[1], unix.O_WRONLY|unix.O_NONBLOCK) {
		signal_note_fds[0].Store(int32(next[0]))
		signal_note_fds[1].Store(int32(next[1]))
		return
	}
	r := 0
	for fd := 3; fd < signal_note_scan; fd++ {
		if signal_note_end(fd, unix.O_RDONLY) {
			r = fd
		} else if r != 0 && signal_note_end(fd, unix.O_WRONLY|unix.O_NONBLOCK) {
			signal_note_fds[0].Store(int32(r))
			signal_note_fds[1].Store(int32(fd))
			return
		}
	}
}

// signal_note_end reports whether fd is an end of a pipe that execve closes
// and that has the access mode and the O_NONBLOCK of mode.
func signal_note_end(fd int, mode int) bool {
	flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
	if err != nil || flags&unix.FD_CLOEXEC == 0 {
		return false
	}
	flags, err = unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
	if err != nil || flags&(unix.O_ACCMODE|unix.O_NONBLOCK) != mode {
		return false
	}
	var st unix.Stat_t
	return unix.Fstat(fd, &st) == nil && st.Mode&unix.S_IFMT == unix.S_IFIFO
}
