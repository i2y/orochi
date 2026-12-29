//go:build darwin || linux

// The checks of the socket module in a sandbox (sandbox_net.go).

package vm

import (
	"net/netip"
	"strconv"
	"unsafe"

	"golang.org/x/sys/unix"
)

// sandbox_socket_family reports whether a sandbox allows sockets of
// family: AF_INET, AF_INET6 and AF_UNIX.
func sandbox_socket_family(family int) bool {
	return family == unix.AF_INET || family == unix.AF_INET6 || family == unix.AF_UNIX
}

// linux_IPPROTO_MPTCP is Linux's IPPROTO_MPTCP.
const linux_IPPROTO_MPTCP = 262

// sandbox_socket_proto reports whether a sandbox allows sockets of kind with
// the protocol proto: TCP for the streams and UDP for the datagrams of the
// internet families, which are their protocols by default, and none for
// AF_UNIX. The other protocols have ways to name an address that the sandbox
// does not see, and a socket of ICMP can get the answers to the messages of
// other programs.
func sandbox_socket_proto(kind sandbox_sock_kinds, proto int) bool {
	switch {
	case proto == 0:
		return true
	case kind&sandbox_sock_tcp != 0:
		return proto == unix.IPPROTO_TCP
	case kind&(sandbox_sock_udp4|sandbox_sock_udp6) != 0:
		return proto == unix.IPPROTO_UDP
	}
	return false
}

// sandbox_socket_check is the check of a new socket: nil, or the error for
// one that the sandbox does not allow. Its kinds are streams and datagrams,
// and sequenced packets for AF_UNIX (sandbox_sock_kind). A raw socket, which
// needs privileges, reads the packets of other connections and writes
// packets whose headers choose where they go, whatever address the call
// names. A socket of the internet needs a Net entry, as nothing can be
// reached with it without one.
func sandbox_socket_check(sb *Sandbox, family, typ, proto int) error {
	kind := sandbox_sock_kind(family, typ)
	if kind == 0 || !sandbox_socket_proto(kind, proto) {
		return errSandboxForbidden
	}
	if kind&sandbox_sock_inet != 0 && !sb.HasNet() {
		sb.note(SandboxRefusedNet, "")
		return errSandboxDenied
	}
	return nil
}

// sandbox_socket_adopt is the check of a socket that is made for the
// descriptor fd, of the family family: its type and, where the system tells
// it, its protocol, whatever the call gives. The code or the host made the
// descriptor, so a socket of the internet needs no Net entry.
func sandbox_socket_adopt(ts *ThreadState, fd, family int) error {
	option := func(opt int) (int, bool) {
		var v int32
		size := socklen_t(unsafe.Sizeof(v))
		r := libc_getsockopt(ts, fd, unix.SOL_SOCKET, opt, unsafe.Pointer(&v), &size)
		return int(v), r == 0
	}
	typ, ok := option(unix.SO_TYPE)
	kind := sandbox_sock_kind(family, typ)
	if !ok || kind == 0 {
		return errSandboxForbidden
	}
	if HAVE_SO_PROTOCOL {
		proto, ok := option(SO_PROTOCOL)
		// The streams that a Go host makes can be of Multipath TCP
		// (net.ListenConfig).
		if !ok || !sandbox_socket_proto(kind, proto) && !(kind&sandbox_sock_tcp != 0 && proto == linux_IPPROTO_MPTCP) {
			return errSandboxForbidden
		}
	}
	return nil
}

// sandbox_cmsg_check is the check of an ancillary data item that sendmsg
// sends on a socket of family: descriptors (SCM_RIGHTS) on an AF_UNIX socket.
// Other items can give a packet another way than the address of the call, or
// an identity that is not the code's.
func sandbox_cmsg_check(family, level, typ int) error {
	if family == unix.AF_UNIX && level == unix.SOL_SOCKET && typ == unix.SCM_RIGHTS {
		return nil
	}
	return errSandboxForbidden
}

// sandbox_send checks the flags of a send in a sandbox, and sandbox_recv
// those of a receive: they are those that the sandbox knows
// (sandbox_send_flags and sandbox_recv_flags of the system). They return
// false with an exception raised.
func sandbox_send(ts *ThreadState, flags int) bool {
	return !sandboxDeniesFlags(ts, flags, sandbox_send_flags)
}

func sandbox_recv(ts *ThreadState, flags int) bool {
	return !sandboxDeniesFlags(ts, flags, sandbox_recv_flags)
}

// sandbox_allowed raises the exception of err, the result of a check, and
// reports whether there is none.
func sandbox_allowed(ts *ThreadState, err error) bool {
	if err != nil {
		sandboxRaise(ts, err, NULL)
	}
	return err == nil
}

// sandbox_listen is listen(2) of the socket of s in a sandbox. It returns
// false with an exception raised.
func sandbox_listen(ts *ThreadState, s *PySocketSockObject, backlog int) bool {
	return sandbox_sock_use(ts, s, func(fd int) error {
		addr, err := unix.Getsockname(fd)
		if err != nil {
			return err
		}
		if err := sandbox_listen_check(ts.interp.sandbox, addr); err != nil {
			// A socket that listens already gets another backlog.
			if on, e := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_ACCEPTCONN); e != nil || on == 0 {
				return err
			}
		}
		_save := PyEval_SaveThread(ts)
		defer PyEval_RestoreThread(_save)
		return unix.Listen(fd, backlog)
	})
}

// sandbox_listen_check is the check of a listen of a socket that has the
// address addr and does not listen yet. A socket of the internet without a
// port gets a free one then, of every interface if it has no address, which
// needs the Net entry that a bind to it needs. One with a port and the
// address of every interface needs the entry too: linux still tells the port
// of a connection that failed, but the socket has lost it, and gets another.
func sandbox_listen_check(sb *Sandbox, addr unix.Sockaddr) error {
	var ip netip.Addr
	var port int
	switch addr := addr.(type) {
	case *unix.SockaddrUnix:
		return nil
	case *unix.SockaddrInet4:
		ip, port = netip.AddrFrom4(addr.Addr), addr.Port
	case *unix.SockaddrInet6:
		ip, port = netip.AddrFrom16(addr.Addr), addr.Port
	default:
		return errSandboxForbidden
	}
	if (port == 0 || ip.Unmap().IsUnspecified()) && !sb.AllowsAddr(ip, port) {
		sb.noteAddr(ip, port)
		return errSandboxDenied
	}
	return nil
}

// sandboxUnpin closes the descriptors that the AF_UNIX address of a socket
// call of ts names (ThreadState.sandboxPins): those after the first n, which
// the call found when it began. Python code that runs between the check of the
// address and the system call (an audit hook, the iterable of sendmsg, a
// signal handler) can make another such call, which must leave them open: the
// address names their numbers.
func sandboxUnpin(ts *ThreadState, n int) {
	for _, fd := range ts.sandboxPins[n:] {
		unix.Close(fd)
	}
	ts.sandboxPins = ts.sandboxPins[:n]
}

// sandbox_sockaddr_ip returns the IP address of an AF_INET or AF_INET6
// address.
func sandbox_sockaddr_ip(addr *sock_addr_t) (netip.Addr, bool) {
	switch sockaddr_family(addr) {
	case unix.AF_INET:
		return netip.AddrFrom4(addr.in().Addr), true
	case unix.AF_INET6:
		return netip.AddrFrom16(addr.in6().Addr), true
	}
	return netip.Addr{}, false
}

// sandbox_addrinfo_addrs returns the IP addresses of res.
func sandbox_addrinfo_addrs(res []addrinfo) []netip.Addr {
	var addrs []netip.Addr
	for i := range res {
		if res[i].ai_addr == nil {
			continue
		}
		if a, ok := sandbox_sockaddr_ip(res[i].ai_addr); ok {
			addrs = append(addrs, a)
		}
	}
	return addrs
}

// sandbox_hostent_addrs returns the addresses of h.
func sandbox_hostent_addrs(h hostent) []netip.Addr {
	var addrs []netip.Addr
	for _, b := range h.h_addr_list {
		if a, ok := netip.AddrFromSlice(b); ok {
			addrs = append(addrs, a)
		}
	}
	return addrs
}

// sandbox_sockaddr checks the address that getsockaddrarg parsed for the
// method caller (bind, connect, connect_ex, sendto or sendmsg) of s: an
// INET or INET6 address and port need a Net entry (bind to port 0 one
// without a port); an AF_UNIX path needs a Write entry, and a Linux
// abstract name is never allowed. It returns 1, or 0 with PermissionError
// raised.
//
// The address is checked by the family that it has itself, which the system
// call reads: the family of s can have changed since the address was parsed,
// as Python code runs in between (__index__ of the port).
func sandbox_sockaddr(ts *ThreadState, s *PySocketSockObject, args Value,
	addrbuf *sock_addr_t, len_ret *int, caller string) int {
	sb := ts.interp.sandbox
	if !sandbox_sock_family(ts, s) {
		return 0
	}
	switch family := sockaddr_family(addrbuf); family {
	case unix.AF_INET, unix.AF_INET6:
		ip, ok := sandbox_sockaddr_ip(addrbuf)
		var port int
		if family == unix.AF_INET {
			port = int(ntohs(addrbuf.in().Port))
		} else {
			port = int(ntohs(addrbuf.in6().Port))
		}
		if !ok || !sb.AllowsAddr(ip, port) {
			sb.noteAddr(ip, port)
			sandboxRaise(ts, errSandboxDenied, args)
			return 0
		}
		return 1
	case unix.AF_UNIX:
		name, ok := sandbox_unix_name(addrbuf, *len_ret)
		if !ok {
			// The abstract names of Linux, and its automatic binding.
			sandboxForbid(ts)
			return 0
		}
		path := int8sToBytes(addrbuf.un().Path[:])
		pinned, err := sb.UnixAddr(name, caller == "bind")
		if err != nil {
			sandboxRaise(ts, err, args)
			return 0
		}
		if pinned >= 0 {
			// The call goes to the socket the walk found, through its
			// descriptor (linux).
			ts.sandboxPins = append(ts.sandboxPins, pinned)
			p := sandbox_proc_fd_path(pinned)
			clear(path)
			copy(path, p)
			*len_ret = len(p) + unix_sun_path_offset + 1
		}
		return 1
	}
	// The sandbox has no sockets of other families (sock_initobj_impl).
	sandboxForbid(ts)
	return 0
}

// sandbox_sock_family checks that the socket of s has the family that s has,
// which an address and ancillary data are made for: the code can put another
// socket at its number (os.dup2). It returns false with an exception raised.
func sandbox_sock_family(ts *ThreadState, s *PySocketSockObject) bool {
	var addr sock_addr_t
	addrlen := socklen_t(unsafe.Sizeof(addr))
	if libc_getsockname(ts, get_sock_fd(s), &addr, &addrlen) < 0 {
		s.errorhandler(ts)
		return false
	}
	if sockaddr_family(&addr) != s.sock_family {
		sandboxForbid(ts)
		return false
	}
	return true
}

// sandbox_unix_name returns the path of an AF_UNIX address of length
// addrlen, or false for Linux's abstract names and automatic binding.
func sandbox_unix_name(addrbuf *sock_addr_t, addrlen int) (string, bool) {
	n := addrlen - unix_sun_path_offset
	path := int8sToBytes(addrbuf.un().Path[:])
	if n <= 0 || path[0] == 0 {
		return "", false
	}
	name := string(path[:n])
	if k := indexNUL(name); k >= 0 {
		name = name[:k]
	}
	return name, true
}

// sandbox_bind is bind(2) of the socket s to addrbuf, of length addrlen,
// for an interpreter with the sandbox sb: an AF_UNIX path is checked again
// and bound while the code of no sandbox changes a name
// (Sandbox.BindUnix). sandbox_sockaddr checked the address first. It runs
// without the GIL, and returns 0, or -1 with ts.errno set.
func sandbox_bind(ts *ThreadState, sb *Sandbox, s *PySocketSockObject, addrbuf *sock_addr_t, addrlen int) int {
	name, ok := sandbox_unix_name(addrbuf, addrlen)
	if sockaddr_family(addrbuf) != unix.AF_UNIX || !ok {
		return libc_bind(ts, get_sock_fd(s), addrbuf, socklen_t(addrlen))
	}
	var res int
	err := sb.BindUnix(name, func() error {
		res = libc_bind(ts, get_sock_fd(s), addrbuf, socklen_t(addrlen))
		return nil
	})
	if err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	return res
}

// sandbox_proc_fd_path is the path of the descriptor fd in /proc.
func sandbox_proc_fd_path(fd int) string {
	return "/proc/self/fd/" + strconv.Itoa(fd)
}
