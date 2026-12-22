package vm

import (
	"os"
	"os/signal"
	"sync"
	"sync/atomic"

	"golang.org/x/sys/unix"
)

// signal_note_fds are the read and the write end of the pipe of the
// runtime's signal handler (sigNoteSetup), 0 when they are not known.
var signal_note_fds [2]atomic.Int32

// signal_note_fd reports whether fd is an end of the pipe. The first call of
// the process makes the pipe if there is none. Every function that takes a
// descriptor from Python code asks first, so Python code has not made a pipe
// with the flags of this one before.
func signal_note_fd(fd int) bool {
	signal_note_once.Do(func() {
		c := make(chan os.Signal, 1)
		signal_note_find(func() { signal.Notify(c, unix.SIGWINCH) })
		signal.Stop(c)
	})
	return int32(fd) == signal_note_fds[0].Load() || int32(fd) == signal_note_fds[1].Load()
}

// signal_notify is signal.Notify. Its first call finds the pipe.
func signal_notify(c chan<- os.Signal, sig os.Signal) {
	first := false
	signal_note_once.Do(func() {
		first = true
		signal_note_find(func() { signal.Notify(c, sig) })
	})
	if !first {
		signal.Notify(c, sig)
	}
}

// signal_note_once is for signal_note_find.
var signal_note_once sync.Once

// signal_note_scan bounds the numbers that signal_note_find looks at, and
// signal_note_free the free ones among them: the pipe gets the two lowest,
// unless other threads of the process open descriptors meanwhile.
const (
	signal_note_scan = 1024
	signal_note_free = 16
)

// signal_note_find finds the pipe of the runtime. The first signal.Notify of
// the process makes it, so its ends are two descriptors that are open after
// notify, which calls signal.Notify, and not before it. When the program that
// embeds the interpreter called signal.Notify before, they are among the
// other descriptors, and only their flags tell them.
func signal_note_find(notify func()) {
	var free []int
	for fd := 3; fd < signal_note_scan && len(free) < signal_note_free; fd++ {
		if _, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0); err != nil {
			free = append(free, fd)
		}
	}
	notify()
	r, w := 0, 0
	for _, fd := range free {
		signal_note_check(fd, &r, &w)
	}
	if w == 0 {
		r = 0
	}
	for fd := 3; fd < signal_note_scan && w == 0; fd++ {
		signal_note_check(fd, &r, &w)
	}
	if w != 0 {
		signal_note_fds[0].Store(int32(r))
		signal_note_fds[1].Store(int32(w))
	}
}

// signal_note_check stores fd in r or, after r, in w when it has the flags
// that sigNoteSetup gives this end: both ends of the pipe are closed on exec,
// and only the write end does not block. The pipes of os.Pipe do not block at
// either end.
func signal_note_check(fd int, r, w *int) {
	flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
	if err != nil || flags&unix.FD_CLOEXEC == 0 {
		return
	}
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFIFO {
		return
	}
	mode, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
	switch {
	case err != nil:
	case mode&(unix.O_ACCMODE|unix.O_NONBLOCK) == unix.O_RDONLY:
		if *w == 0 {
			*r = fd // the last one before w
		}
	case *r != 0 && *w == 0 && mode&(unix.O_ACCMODE|unix.O_NONBLOCK) == unix.O_WRONLY|unix.O_NONBLOCK:
		*w = fd
	}
}
