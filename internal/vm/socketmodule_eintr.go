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
//     uninterrupted. A socket that does not listen is never readable: when
//     the system tells that it does not (sock_listen_state), its accept is
//     made at once, which fails with EINVAL.
//   - On linux, send, sendto and sendmsg are called with MSG_DONTWAIT, and
//     send the rest when the socket has room again, as a blocking send
//     does: a signal that interrupts the wait ends the call with the count
//     of the bytes sent, or with EINTR when none was (sendmsg sends its
//     ancillary data with the first bytes).
//   - darwin's send blocks even with MSG_DONTWAIT when the socket has less
//     room than it sends (sock_send_dontwait). There a send of a stream
//     (sock_send_chunks) is made in chunks no larger than the room of the
//     socket, each when it is writable, so that a chunk does not block: a
//     writable socket has room for SO_SNDLOWAT bytes (sowriteable), and
//     the room of a larger send is the data of a kqueue's EVFILT_WRITE
//     event (sock_room). A signal that interrupts the wait between two
//     chunks ends the call as on linux; else the call sends all the bytes,
//     as a blocking send does. The other sends (datagrams, which a chunk
//     would split, and which AF_UNIX fails with ENOBUFS rather than block;
//     sends with ancillary data or flags such as MSG_OOB; a send whose
//     room is not known) wait until the socket is writable, then block in
//     the kernel when it has too little room, uninterrupted. A stream
//     socket that is not connected is never writable, and its send is made
//     at once, which fails with ENOTCONN (sock_send_fails_now).
//   - connect is not interrupted by the signals: a blocking socket connects
//     in the kernel. On the thread of a Run that can be cancelled it starts
//     the connection in non-blocking mode and then waits for it
//     (sock_connect_start).
//   - SO_RCVTIMEO and SO_SNDTIMEO bound the waits as they bound the calls:
//     when the time is up, the call fails with EAGAIN, or returns the bytes
//     it sent. Each wait of a send has the whole of SO_SNDTIMEO where the
//     kernel takes it again for each wait (darwin's sbwait) or for each
//     buffer (linux's AF_UNIX stream); the waits of linux's other sends
//     share it. On linux, such a call fails with EINTR for every signal
//     (signal(7)), so its wait watches every trip (sock_timeo_restarts);
//     linux's accept follows SO_RCVTIMEO, darwin's does not
//     (sock_accept_rcvtimeo).
//
// The cancellation of a Run (cancel.go) interrupts these waits too, and ends
// the calls that block in the kernel, which no signal interrupts, by a
// shutdown of the socket (sock_kernel_call).
//
// The waits of the sockets with a timeout poll (internal_select), which C
// never restarts: every signal interrupts them (poll_intr).

package vm

import (
	"runtime"
	"time"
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
	timeo    PyTime_t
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
				w.timeo = PyTime_t(ms) * 1000000
				w.deadline = _PyDeadline_Init(w.timeo)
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

// rearm starts the socket's timeout again, for the next wait of a send
// whose each wait has the whole of SO_SNDTIMEO (sock_send_intr).
func (w *sock_waiter) rearm() {
	if w.timed {
		w.deadline = _PyDeadline_Init(w.timeo)
	}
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
	if e.none() {
		return call(flags)
	}
	w := sock_waiter{ts: ts, e: e, fd: fd, events: unix.POLLIN, opt: unix.SO_RCVTIMEO}
	if flags&unix.MSG_WAITALL != 0 {
		if !fd_ready_now(ts, fd, unix.POLLIN) && w.blocks() && w.wait() < 0 {
			return -1
		}
		return sock_kernel_call(ts, e, fd, func() int { return call(flags) })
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

// sock_connect_start starts the connection of the blocking socket s without
// waiting for it, for the thread of a Run that can be cancelled: it returns
// what connect returns, and started true when that is the result of a
// connect in non-blocking mode, for whose EINPROGRESS the caller waits. A
// socket with SO_SNDTIMEO, which bounds its connect, connects in the
// kernel, where a shutdown ends it. The mode is that of the open file, which
// other descriptors may share: it is non-blocking for the time of the call.
// A socket in non-blocking mode connects as it does in C. The connect to an
// AF_UNIX socket whose queue is full does not start (EAGAIN): it is tried
// again until e interrupts the wait.
func sock_connect_start(ts *ThreadState, e eintr, s *PySocketSockObject, addr *sock_addr_t, addrlen socklen_t) (res int, started bool) {
	fd := get_sock_fd(s)
	if !sandboxFdHold(ts, fd) {
		return -1, false
	}
	defer sandboxFdDone(ts, fd)
	mode, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0)
	if err != nil || mode&unix.O_NONBLOCK != 0 {
		return libc_connect(ts, fd, addr, addrlen), false
	}
	if sock_timeo(fd, unix.SO_SNDTIMEO) >= 0 {
		return sock_kernel_call(ts, e, fd, func() int { return libc_connect(ts, fd, addr, addrlen) }), false
	}
	for delay := time.Millisecond; ; delay = min(2*delay, 50*time.Millisecond) {
		if _, err := unix.FcntlInt(uintptr(fd), unix.F_SETFL, mode|unix.O_NONBLOCK); err != nil {
			return libc_connect(ts, fd, addr, addrlen), false
		}
		res = libc_connect(ts, fd, addr, addrlen)
		errno := ts.errno
		unix.FcntlInt(uintptr(fd), unix.F_SETFL, mode)
		ts.errno = errno
		if res == 0 || s.sock_family != unix.AF_UNIX || errno != EAGAIN {
			return res, true
		}
		event := e.event()
		if e.interrupted() {
			ts.errno = EINTR
			return -1, false
		}
		select {
		case <-time.After(delay):
		case <-event:
		}
	}
}

// sock_connect_finish ends the connect that sock_connect_start started and
// that has succeeded. On Linux the next connect of the socket returns 0 then,
// and only the one after it fails with EISCONN, as every connect does after a
// blocking one: this is that next connect. It does not wait.
func sock_connect_finish(ts *ThreadState, s *PySocketSockObject, addr *sock_addr_t, addrlen socklen_t) {
	fd := get_sock_fd(s)
	if runtime.GOOS != "linux" || !sandboxFdHold(ts, fd) {
		return
	}
	defer sandboxFdDone(ts, fd)
	if mode, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0); err == nil {
		if _, err := unix.FcntlInt(uintptr(fd), unix.F_SETFL, mode|unix.O_NONBLOCK); err == nil {
			libc_connect(ts, fd, addr, addrlen)
			unix.FcntlInt(uintptr(fd), unix.F_SETFL, mode)
		}
	}
}

// sock_accept_wait is the wait of the accept of a blocking socket fd that
// e interrupts (see the top of the file): it returns 0 when the accept may
// go on, or -1 with ts.errno set as the accept's would be.
func sock_accept_wait(ts *ThreadState, e eintr, fd int) int {
	if e.none() {
		return 0
	}
	w := sock_waiter{ts: ts, e: e, fd: fd, events: unix.POLLIN}
	if sock_accept_rcvtimeo {
		w.opt = unix.SO_RCVTIMEO
	}
	if !fd_ready_now(ts, fd, unix.POLLIN) && sock_accept_waits(fd) && w.blocks() && w.wait() < 0 {
		return -1
	}
	return 0
}

// sock_accept_waits reports whether the accept of the blocking socket fd,
// which is not readable, may wait for a connection: the accept of a socket
// that does not listen fails at once with EINVAL, where a wait for it to be
// readable would never end. A socket whose state is not known is waited for.
func sock_accept_waits(fd int) bool {
	listening, known := sock_listen_state(fd)
	return listening || !known
}

// sock_send_fails_now reports whether a send of the blocking socket fd,
// which is not writable, fails at once rather than waiting for room: darwin
// fails the send of a stream or seqpacket socket that is not connected
// with ENOTCONN before it would wait (sosendcheck), and such a socket is
// never writable (sowriteable).
func sock_send_fails_now(fd int) bool {
	t, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_TYPE)
	if err != nil || (t != unix.SOCK_STREAM && t != unix.SOCK_SEQPACKET) {
		return false
	}
	_, err = unix.Getpeername(fd)
	return err == unix.ENOTCONN
}

// sock_send_intr makes the send call(off, n, flags) of the size bytes of
// a blocking socket s that e interrupts (see the top of the file), which
// sends n bytes from off: the number of bytes sent, or -1 with ts.errno
// set. ancillary says that the send has ancillary data.
func sock_send_intr(ts *ThreadState, e eintr, s *PySocketSockObject, size int, flags int, ancillary bool, call func(off, n, flags int) int) int {
	if e.none() {
		return call(0, size, flags)
	}
	fd := get_sock_fd(s)
	w := sock_waiter{ts: ts, e: e, fd: fd, events: unix.POLLOUT, opt: unix.SO_SNDTIMEO}
	if sock_send_dontwait {
		// Each wait of a send of an AF_UNIX stream has the whole of
		// SO_SNDTIMEO, as linux takes it again for each buffer of the
		// send (unix_stream_sendmsg, sock_alloc_send_pskb); the waits of
		// the other sends share it (tcp_sendmsg_locked takes it once).
		each := s.sock_family == unix.AF_UNIX && s.sock_type == unix.SOCK_STREAM
		sent := 0
		for {
			n := call(sent, size-sent, flags|unix.MSG_DONTWAIT)
			if n >= 0 {
				sent += n
				if sent >= size || n == 0 {
					return sent
				}
				continue
			}
			if ts.errno == EAGAIN || ts.errno == EWOULDBLOCK {
				if w.blocks() {
					if each {
						w.rearm()
					}
					if w.wait() == 0 {
						continue
					}
				}
			}
			if sent > 0 {
				return sent
			}
			return -1
		}
	}
	// kernel makes the send of n bytes from off, which waits in the kernel
	// when the socket has less room.
	kernel := func(off, n int) int {
		return sock_kernel_call(ts, e, fd, func() int { return call(off, n, flags) })
	}
	lowat := 0
	if sock_send_chunks(s, flags, ancillary) && size > 0 {
		lowat = sock_send_lowat(s, fd)
	}
	if lowat <= 0 {
		if !fd_ready_now(ts, fd, unix.POLLOUT) && !sock_send_fails_now(fd) && w.blocks() && w.wait() < 0 {
			return -1
		}
		return kernel(0, size)
	}
	// A writable socket has room for SO_SNDLOWAT bytes, so that a send of
	// no more does not block; a larger one is capped at the room of the
	// socket (sock_room), or is the plain blocking send of the rest when
	// the room is not known. The type that the kernel gives the socket
	// says that a chunk splits no datagram, whatever the type that a
	// socket object was given (socket.fromfd).
	room := sock_room{kq: -1}
	if size > lowat {
		if t, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_TYPE); err == nil && t == unix.SOCK_STREAM {
			room = sock_room_open(fd)
		}
	}
	sent := 0
	for sent < size {
		n := size - sent
		capped := n > lowat && room.kq >= 0
		space := 0
		var ready bool
		if capped {
			space, ready = room.get()
		} else {
			ready = fd_ready_now(ts, fd, unix.POLLOUT)
		}
		if !ready {
			if !w.blocks() || sock_send_fails_now(fd) {
				// In non-blocking mode, the call sends what fits or fails
				// with EAGAIN, and ends the send; a socket that is not
				// connected fails it at once.
				k := kernel(sent, n)
				room.close()
				if k < 0 {
					return sock_send_partial(ts, sent)
				}
				return sent + k
			}
			w.rearm()
			if w.wait() < 0 {
				room.close()
				return sock_send_partial(ts, sent)
			}
			if capped {
				space, _ = room.get()
			}
		}
		if capped && space > 0 {
			n = min(n, space)
		}
		k := kernel(sent, n)
		if k < 0 {
			room.close()
			return sock_send_partial(ts, sent)
		}
		sent += k
		if k == 0 {
			break
		}
	}
	room.close()
	return sent
}

// sock_send_lowat returns the SO_SNDLOWAT of the socket s, whose
// descriptor is fd: the room that it has when it is writable (darwin's
// sowriteable), or 0 when it is not known. s keeps it from one send to the
// next, and forgets it when its setsockopt sets SO_SNDLOWAT or SO_SNDBUF.
// A value that a setsockopt through another object of the socket made
// stale only lets a chunk block in the kernel, uninterrupted, as a send
// whose room is not known does.
func sock_send_lowat(s *PySocketSockObject, fd int) int {
	if n := s.sndlowat.Load(); n > 0 {
		return int(n)
	}
	n, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_SNDLOWAT)
	if err != nil || n <= 0 || n > INT_MAX {
		return 0
	}
	s.sndlowat.Store(int32(n))
	return n
}

// sock_send_partial is the result of a send in chunks that a wait or a
// call ended after sent bytes, ts.errno set: as darwin's send, the count
// of the bytes sent when a signal (EINTR) or the socket's timeout (EAGAIN)
// ended it after some, else -1.
func sock_send_partial(ts *ThreadState, sent int) int {
	if sent > 0 && (ts.errno == EINTR || ts.errno == EAGAIN || ts.errno == EWOULDBLOCK) {
		return sent
	}
	return -1
}

// sock_send_chunks reports whether a send of s with flags, with ancillary
// data or not, may be made in chunks where a send blocks even with
// MSG_DONTWAIT (sock_send_intr): a stream of
// AF_UNIX, AF_INET or AF_INET6, without ancillary data, which goes with
// the first bytes, and without the flags that a chunk would change
// (MSG_OOB marks the last byte of each send, MSG_EOR and MSG_EOF end a
// record or the connection, MSG_DONTWAIT asks for no wait).
func sock_send_chunks(s *PySocketSockObject, flags int, ancillary bool) bool {
	return s.sock_type == unix.SOCK_STREAM && !ancillary &&
		(s.sock_family == unix.AF_UNIX || s.sock_family == unix.AF_INET || s.sock_family == unix.AF_INET6) &&
		flags&^(unix.MSG_NOSIGNAL|unix.MSG_DONTROUTE) == 0
}

// sendmsg_from returns msg for the n bytes of its data from off: msg when
// they are all its data, else msg with its iovecs from off to off+n, and
// without its ancillary data unless off is 0 (it goes with the first
// bytes).
func sendmsg_from(msg *msghdr, off, n int) *unix.Msghdr {
	if off == 0 && n >= msghdr_size(msg) {
		return &msg.Msghdr
	}
	m := msg.Msghdr
	if off > 0 {
		m.Control = nil
		m.SetControllen(0)
	}
	var iovs []unix.Iovec
	if msg.Iov != nil {
		iovs = append(iovs, unsafe.Slice(msg.Iov, int(msg.Iovlen))...)
	}
	for len(iovs) > 0 && off >= int(iovs[0].Len) {
		off -= int(iovs[0].Len)
		iovs = iovs[1:]
	}
	if len(iovs) > 0 && off > 0 {
		iovs[0].Base = (*byte)(unsafe.Add(unsafe.Pointer(iovs[0].Base), off))
		iovs[0].SetLen(int(iovs[0].Len) - off)
	}
	for i := range iovs {
		if n <= int(iovs[i].Len) {
			iovs[i].SetLen(n)
			iovs = iovs[:i+1]
			break
		}
		n -= int(iovs[i].Len)
	}
	m.Iov = nil
	if len(iovs) > 0 {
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
