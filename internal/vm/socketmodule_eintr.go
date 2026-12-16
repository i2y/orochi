//go:build darwin || linux

// The interruption of the calls of the blocking sockets of the thread that
// handles signals (see signalmodule_eintr.go).
//
// In C, a call of a blocking socket (sock_timeout < 0) that waits fails
// with EINTR when a signal whose action has no SA_RESTART comes (signal(7)),
// and sock_call_ex runs the handler and calls again (PEP 475). orochi's
// calls wait so that these signals interrupt them (eintr_start_restartable,
// which sock_call_ex takes before it releases the GIL):
//   - recv, recvfrom and recvmsg (and their _into forms) are called with
//     MSG_DONTWAIT; when the socket has nothing (EAGAIN), the call waits
//     until it is readable, watching the interrupt fd too (fd_wait_ready),
//     and is made again. EAGAIN is reported only when the descriptor is in
//     non-blocking mode, as C's call reports it. A receive with
//     MSG_WAITALL waits until the socket is readable, then blocks in the
//     kernel for the rest, uninterrupted.
//   - accept waits until the socket is readable, then accepts: when another
//     process takes the connection first, it blocks in the kernel,
//     uninterrupted.
//   - On linux, send, sendto and sendmsg are called with MSG_DONTWAIT, and
//     send the rest when the socket has room again, as a blocking send
//     does: a signal that interrupts the wait ends the call with the count
//     of the bytes sent, or with EINTR when none was (sendmsg sends its
//     ancillary data with the first bytes). On darwin, they wait until the
//     socket is writable, then block in the kernel: a send larger than the
//     room of the socket is not interrupted once it is there
//     (sock_send_dontwait).
//   - connect is not interrupted: a blocking socket connects in the
//     kernel.
//   - SO_RCVTIMEO and SO_SNDTIMEO bound the waits as they bound the calls:
//     when the time is up, the call fails with EAGAIN, or returns the bytes
//     it sent. On linux, such a call fails with EINTR for every signal
//     (signal(7)), so its wait watches every trip (sock_timeo_restarts);
//     linux's accept follows SO_RCVTIMEO, darwin's does not
//     (sock_accept_rcvtimeo).
//
// The waits of the sockets with a timeout poll (internal_select), which C
// never restarts: every signal interrupts them (poll_intr).

package vm

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

// sock_call_eintr is the interruption of the call of a blocking socket by
// the signals of its run: the contexts of the socket calls that block
// embed it, and sock_call_ex sets it before it releases the GIL (to the
// zero eintr for the sockets that do not block).
type sock_call_eintr struct {
	e eintr
}

func (c *sock_call_eintr) set_eintr(e eintr) { c.e = e }

// sock_eintr_setter is a context that embeds sock_call_eintr.
type sock_eintr_setter interface {
	set_eintr(e eintr)
}

// sock_waiter is the wait of one call of a blocking socket, across the
// tries of the call: until fd is ready for events, at most the socket's
// timeout opt (SO_RCVTIMEO or SO_SNDTIMEO; 0 for none), for a wait that e
// interrupts. It reads the mode of fd and the timeout when it first needs
// them.
type sock_waiter struct {
	ts       *ThreadState
	e        eintr
	fd       int
	events   int16
	opt      int
	read     bool
	blocking bool
	timed    bool
	deadline PyTime_t
}

// blocks reports whether fd is in blocking mode, so that the call waits.
func (w *sock_waiter) blocks() bool {
	if !w.read {
		w.read = true
		w.blocking = fd_blocks(w.fd)
		if w.blocking && w.opt != 0 {
			if ms := sock_timeo(w.fd, w.opt); ms >= 0 {
				w.timed = true
				w.deadline = _PyDeadline_Init(PyTime_t(ms) * 1000000)
				if !sock_timeo_restarts {
					w.e = w.e.every()
				}
			}
		}
	}
	return w.blocking
}

// wait waits until fd is ready (blocks is true): it returns 0, or -1 with
// ts.errno set, EINTR when a signal interrupted the wait and EAGAIN when
// the socket's timeout passed.
func (w *sock_waiter) wait() int {
	timeout := -1
	if w.timed {
		left := _PyDeadline_Get(w.deadline)
		if left <= 0 {
			w.ts.errno = EAGAIN
			return -1
		}
		timeout = int(min(_PyTime_AsMilliseconds(left, _PyTime_ROUND_CEILING), INT_MAX))
	}
	switch fd_wait_ready(w.ts, w.e, w.fd, w.events, timeout) {
	case 0:
		return 0
	case 1:
		w.ts.errno = EAGAIN
	}
	return -1
}

// sock_timeo returns the timeout opt (SO_RCVTIMEO, SO_SNDTIMEO) of the
// socket fd in milliseconds, or -1 when it has none.
func sock_timeo(fd int, opt int) int {
	tv, err := unix.GetsockoptTimeval(fd, unix.SOL_SOCKET, opt)
	if err != nil || (tv.Sec == 0 && tv.Usec == 0) {
		return -1
	}
	ms := int64(tv.Sec)*1000 + (int64(tv.Usec)+999)/1000
	return int(min(ms, int64(INT_MAX)))
}

// sock_recv_intr makes the receive call(flags) of a blocking socket fd
// that e interrupts (see the top of the file): the number of bytes, or -1
// with ts.errno set.
func sock_recv_intr(ts *ThreadState, e eintr, fd int, flags int, call func(flags int) int) int {
	if e.state == nil {
		return call(flags)
	}
	w := sock_waiter{ts: ts, e: e, fd: fd, events: unix.POLLIN, opt: unix.SO_RCVTIMEO}
	if flags&unix.MSG_WAITALL != 0 {
		if !fd_ready_now(ts, fd, unix.POLLIN) && w.blocks() && w.wait() < 0 {
			return -1
		}
		return call(flags)
	}
	for {
		n := call(flags | unix.MSG_DONTWAIT)
		if n >= 0 || (ts.errno != EAGAIN && ts.errno != EWOULDBLOCK) || !w.blocks() {
			return n
		}
		if w.wait() < 0 {
			return -1
		}
	}
}

// sock_accept_wait is the wait of the accept of a blocking socket fd that
// e interrupts (see the top of the file): it returns 0 when the accept may
// go on, or -1 with ts.errno set as the accept's would be.
func sock_accept_wait(ts *ThreadState, e eintr, fd int) int {
	if e.state == nil {
		return 0
	}
	w := sock_waiter{ts: ts, e: e, fd: fd, events: unix.POLLIN}
	if sock_accept_rcvtimeo {
		w.opt = unix.SO_RCVTIMEO
	}
	if !fd_ready_now(ts, fd, unix.POLLIN) && w.blocks() && w.wait() < 0 {
		return -1
	}
	return 0
}

// sock_send_intr makes the send call(off, flags) of the size bytes from
// off of a blocking socket fd that e interrupts (see the top of the file):
// the number of bytes sent, or -1 with ts.errno set.
func sock_send_intr(ts *ThreadState, e eintr, fd int, size int, flags int, call func(off, flags int) int) int {
	if e.state == nil {
		return call(0, flags)
	}
	w := sock_waiter{ts: ts, e: e, fd: fd, events: unix.POLLOUT, opt: unix.SO_SNDTIMEO}
	if !sock_send_dontwait {
		if !fd_ready_now(ts, fd, unix.POLLOUT) && w.blocks() && w.wait() < 0 {
			return -1
		}
		return call(0, flags)
	}
	sent := 0
	for {
		n := call(sent, flags|unix.MSG_DONTWAIT)
		if n >= 0 {
			sent += n
			if sent >= size || n == 0 {
				return sent
			}
			continue
		}
		if (ts.errno != EAGAIN && ts.errno != EWOULDBLOCK) || !w.blocks() || w.wait() < 0 {
			if sent > 0 {
				return sent
			}
			return -1
		}
	}
}

// sendmsg_from returns msg for the bytes of its data from off: off is 0,
// or msg without its ancillary data, which went with the first bytes, and
// with its iovecs from off.
func sendmsg_from(msg *msghdr, off int) *unix.Msghdr {
	if off == 0 {
		return &msg.Msghdr
	}
	m := msg.Msghdr
	m.Control = nil
	m.SetControllen(0)
	var iovs []unix.Iovec
	if msg.Iov != nil {
		iovs = append(iovs, unsafe.Slice(msg.Iov, int(msg.Iovlen))...)
	}
	for len(iovs) > 0 && off >= int(iovs[0].Len) {
		off -= int(iovs[0].Len)
		iovs = iovs[1:]
	}
	m.Iov = nil
	if len(iovs) > 0 {
		if off > 0 {
			iovs[0].Base = (*byte)(unsafe.Add(unsafe.Pointer(iovs[0].Base), off))
			iovs[0].SetLen(int(iovs[0].Len) - off)
		}
		m.Iov = &iovs[0]
	}
	m.SetIovlen(len(iovs))
	return &m
}

// msghdr_size returns the number of bytes of the data of msg.
func msghdr_size(msg *msghdr) int {
	if msg.Iov == nil {
		return 0
	}
	size := 0
	for _, iov := range unsafe.Slice(msg.Iov, int(msg.Iovlen)) {
		size += int(iov.Len)
	}
	return size
}
