package vm

import (
	"syscall"

	"golang.org/x/sys/unix"
)

// fdPoller is the kernel's side of an FDWatcher: a kqueue with the filters
// of the descriptors and a user event, which ends a wait.
type fdPoller struct{ kq int }

func (p *fdPoller) open() int {
	kq, err := unix.Kqueue()
	if err != nil {
		return fdErrno(err)
	}
	unix.CloseOnExec(kq)
	p.kq = kq
	var wake unix.Kevent_t
	unix.SetKevent(&wake, 0, unix.EVFILT_USER, unix.EV_ADD|unix.EV_CLEAR)
	if _, err := unix.Kevent(kq, []unix.Kevent_t{wake}, nil, nil); err != nil {
		unix.Close(kq)
		return fdErrno(err)
	}
	return 0
}

// set makes the changes of KqueueSelector's register, unregister and modify.
// An error of a filter that goes is not one: the descriptor can be closed.
func (p *fdPoller) set(fd, old, events int) int {
	for _, f := range [...]struct{ event, filter int }{
		{FDRead, unix.EVFILT_READ},
		{FDWrite, unix.EVFILT_WRITE},
	} {
		if (old^events)&f.event == 0 {
			continue
		}
		flags := unix.EV_ADD
		if events&f.event == 0 {
			flags = unix.EV_DELETE
		}
		var change unix.Kevent_t
		unix.SetKevent(&change, fd, f.filter, flags)
		if _, err := unix.Kevent(p.kq, []unix.Kevent_t{change}, nil, nil); err != nil && flags == unix.EV_ADD {
			return fdErrno(err)
		}
	}
	return 0
}

// wait appends the events of the descriptors to buf. With block, it returns
// when there are any, or after wake.
func (p *fdPoller) wait(buf []FDEvent, block bool) []FDEvent {
	var events [64]unix.Kevent_t
	var timeout *unix.Timespec
	if !block {
		timeout = new(unix.Timespec)
	}
	for {
		n, err := unix.Kevent(p.kq, nil, events[:], timeout)
		if err == unix.EINTR && block {
			continue
		}
		for i := range max(n, 0) {
			switch events[i].Filter {
			case unix.EVFILT_READ:
				buf = append(buf, FDEvent{int(events[i].Ident), FDRead})
			case unix.EVFILT_WRITE:
				buf = append(buf, FDEvent{int(events[i].Ident), FDWrite})
			}
		}
		return buf
	}
}

// wake ends a wait that is under way, or else the next one.
func (p *fdPoller) wake() {
	var trigger unix.Kevent_t
	unix.SetKevent(&trigger, 0, unix.EVFILT_USER, 0)
	trigger.Fflags = unix.NOTE_TRIGGER
	unix.Kevent(p.kq, []unix.Kevent_t{trigger}, nil, nil)
}

func (p *fdPoller) close() { unix.Close(p.kq) }

func fdErrno(err error) int {
	if errno, ok := err.(syscall.Errno); ok {
		return int(errno)
	}
	return int(syscall.EIO)
}
