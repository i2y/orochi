package vm

import (
	"syscall"

	"golang.org/x/sys/unix"
)

// fdPoller is the kernel's side of an FDWatcher: an epoll instance with the
// descriptors and an eventfd, which ends a wait.
type fdPoller struct{ epfd, event int }

func (p *fdPoller) open() int {
	epfd, err := unix.EpollCreate1(unix.EPOLL_CLOEXEC)
	if err != nil {
		return fdErrno(err)
	}
	event, err := unix.Eventfd(0, unix.EFD_CLOEXEC|unix.EFD_NONBLOCK)
	if err != nil {
		unix.Close(epfd)
		return fdErrno(err)
	}
	p.epfd, p.event = epfd, event
	if err := unix.EpollCtl(epfd, unix.EPOLL_CTL_ADD, event, &unix.EpollEvent{Events: unix.EPOLLIN, Fd: int32(event)}); err != nil {
		p.close()
		return fdErrno(err)
	}
	return 0
}

// set makes the changes of EpollSelector's register, unregister and modify.
func (p *fdPoller) set(fd, old, events int) int {
	op := unix.EPOLL_CTL_MOD
	switch {
	case events == 0:
		op = unix.EPOLL_CTL_DEL
	case old == 0:
		op = unix.EPOLL_CTL_ADD
	}
	e := unix.EpollEvent{Fd: int32(fd)}
	if events&FDRead != 0 {
		e.Events |= unix.EPOLLIN
	}
	if events&FDWrite != 0 {
		e.Events |= unix.EPOLLOUT
	}
	if err := unix.EpollCtl(p.epfd, op, fd, &e); err != nil {
		return fdErrno(err)
	}
	return 0
}

// wait appends the events of the descriptors to buf. With block, it returns
// when there are any, or after wake.
func (p *fdPoller) wait(buf []FDEvent, block bool) []FDEvent {
	var events [64]unix.EpollEvent
	timeout := 0
	if block {
		timeout = -1
	}
	for {
		n, err := unix.EpollWait(p.epfd, events[:], timeout)
		if err == unix.EINTR && block {
			continue
		}
		for i := range max(n, 0) {
			if int(events[i].Fd) == p.event {
				continue // it stays readable: the watcher closes
			}
			// EpollSelector.select: an error or a hang-up is both.
			ready := 0
			if events[i].Events&^unix.EPOLLIN != 0 {
				ready |= FDWrite
			}
			if events[i].Events&^unix.EPOLLOUT != 0 {
				ready |= FDRead
			}
			buf = append(buf, FDEvent{int(events[i].Fd), ready})
		}
		return buf
	}
}

// wake ends a wait that is under way, or else the next one.
func (p *fdPoller) wake() { unix.Write(p.event, []byte{1, 0, 0, 0, 0, 0, 0, 0}) }

func (p *fdPoller) close() {
	unix.Close(p.event)
	unix.Close(p.epfd)
}

func fdErrno(err error) int {
	if errno, ok := err.(syscall.Errno); ok {
		return int(errno)
	}
	return int(syscall.EIO)
}
