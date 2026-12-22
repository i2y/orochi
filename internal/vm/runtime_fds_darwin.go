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

// signal_note_scan bounds the numbers that signal_notify looks at, and
// signal_note_free the free ones among them: the pipe gets the two lowest,
// unless other threads of the process open descriptors meanwhile.
const (
	signal_note_scan = 256
	signal_note_free = 16
)

// signal_notify is signal.Notify, which makes the pipe of the runtime at the
// first call of the process: the two descriptors that are open after it, not
// before it, and have the flags that sigNoteSetup gives them. When the
// program that embeds the interpreter called Notify before, the pipe stays
// unknown. The caller holds sighub.mu.
func signal_notify(c chan<- os.Signal, sig os.Signal) {
	if signal_note_done {
		signal.Notify(c, sig)
		return
	}
	signal_note_done = true
	var free [signal_note_free]int
	n := 0
	for fd := 3; fd < signal_note_scan && n < len(free); fd++ {
		if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err != nil {
			free[n] = fd
			n++
		}
	}
	signal.Notify(c, sig)
	r, w := 0, 0
	for _, fd := range free[:n] {
		flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
		if err != nil || flags&unix.FD_CLOEXEC == 0 {
			continue
		}
		var st unix.Stat_t
		if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFIFO {
			continue
		}
		mode, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
		switch {
		case err != nil:
		case r == 0 && mode&(unix.O_ACCMODE|unix.O_NONBLOCK) == unix.O_RDONLY:
			r = fd
		case r != 0 && w == 0 && mode&(unix.O_ACCMODE|unix.O_NONBLOCK) == unix.O_WRONLY|unix.O_NONBLOCK:
			w = fd
		}
	}
	if r != 0 && w != 0 {
		signal_note_fds[0].Store(int32(r))
		signal_note_fds[1].Store(int32(w))
	}
}

// signal_note_done is whether signal_notify ran.
var signal_note_done bool
