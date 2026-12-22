//go:build darwin || linux

// The options of sockets that a sandbox allows (sandbox_net.go).
//
// An option is a number that the kernel gets as it is, and some reach past
// the rules of the sandbox: one gives the packets another way than the
// address that the sandbox checked, one attaches a program that a pointer
// names, one makes a descriptor. So the sandbox knows the options that
// programs use, by the kind of the socket, with what may be done with each
// and the lengths of its value, and refuses all others, whatever they are.
//
// Left out on purpose, and never to be added: IP_OPTIONS and the extension
// headers and addresses of IPv6 packets (IPV6_RTHDR, IPV6_HOPOPTS,
// IPV6_DSTOPTS, IPV6_RTHDRDSTOPTS, IPV6_NEXTHOP and IPV6_PKTINFO). They
// choose the way of a packet, and the code in kernels that handles them is
// seldom used.

package vm

import (
	"net/netip"
	"slices"
	"unsafe"

	"golang.org/x/sys/unix"
)

// sandbox_sock_kinds is a set of kinds of sockets.
type sandbox_sock_kinds int

const (
	sandbox_sock_tcp4 sandbox_sock_kinds = 1 << iota
	sandbox_sock_tcp6
	sandbox_sock_udp4
	sandbox_sock_udp6
	sandbox_sock_unix

	sandbox_sock_tcp  = sandbox_sock_tcp4 | sandbox_sock_tcp6
	sandbox_sock_ip4  = sandbox_sock_tcp4 | sandbox_sock_udp4
	sandbox_sock_ip6  = sandbox_sock_tcp6 | sandbox_sock_udp6
	sandbox_sock_inet = sandbox_sock_ip4 | sandbox_sock_ip6
	sandbox_sock_all  = sandbox_sock_inet | sandbox_sock_unix
)

// sandbox_sock_kind returns the kind of the sockets of family and type typ,
// 0 for one that a sandbox does not have.
func sandbox_sock_kind(family, typ int) sandbox_sock_kinds {
	switch typ &^ (SOCK_NONBLOCK | SOCK_CLOEXEC) {
	case unix.SOCK_STREAM:
		switch family {
		case unix.AF_INET:
			return sandbox_sock_tcp4
		case unix.AF_INET6:
			return sandbox_sock_tcp6
		case unix.AF_UNIX:
			return sandbox_sock_unix
		}
	case unix.SOCK_DGRAM:
		switch family {
		case unix.AF_INET:
			return sandbox_sock_udp4
		case unix.AF_INET6:
			return sandbox_sock_udp6
		case unix.AF_UNIX:
			return sandbox_sock_unix
		}
	case unix.SOCK_SEQPACKET:
		if family == unix.AF_UNIX {
			return sandbox_sock_unix
		}
	}
	return 0
}

// sandbox_sockopt_use is what code may do with an option.
type sandbox_sockopt_use int

const (
	sandbox_sockopt_get sandbox_sockopt_use = 1 << iota
	sandbox_sockopt_set
	// The value starts with the address of a multicast group. Joining the
	// group sends to it, so it needs a Net entry that holds the address.
	sandbox_sockopt_join

	sandbox_sockopt_both = sandbox_sockopt_get | sandbox_sockopt_set
)

// sandbox_sockopt is an option that a sandbox allows.
type sandbox_sockopt struct {
	kinds      sandbox_sock_kinds
	level, opt int
	use        sandbox_sockopt_use
	// lengths are those that a value may have, the ones that the manual
	// pages give; nil is that of an int.
	lengths []int
}

var (
	sandbox_len_int     = []int{4}
	sandbox_len_char    = []int{1, 4} // an unsigned char or an int
	sandbox_len_linger  = []int{int(unsafe.Sizeof(unix.Linger{}))}
	sandbox_len_timeval = []int{int(unsafe.Sizeof(unix.Timeval{}))}
	sandbox_len_mreq6   = []int{unix.SizeofIPv6Mreq}
)

// sandbox_sockopts are the options of both systems;
// sandbox_sockopts_system has those of the system.
var sandbox_sockopts = []sandbox_sockopt{
	// The options of POSIX, but SO_DEBUG.
	{sandbox_sock_all, unix.SOL_SOCKET, unix.SO_ACCEPTCONN, sandbox_sockopt_get, nil},
	{sandbox_sock_all, unix.SOL_SOCKET, unix.SO_BROADCAST, sandbox_sockopt_both, nil},
	{sandbox_sock_all, unix.SOL_SOCKET, unix.SO_DONTROUTE, sandbox_sockopt_both, nil},
	{sandbox_sock_all, unix.SOL_SOCKET, unix.SO_ERROR, sandbox_sockopt_get, nil},
	{sandbox_sock_all, unix.SOL_SOCKET, unix.SO_KEEPALIVE, sandbox_sockopt_both, nil},
	{sandbox_sock_all, unix.SOL_SOCKET, unix.SO_LINGER, sandbox_sockopt_both, sandbox_len_linger},
	{sandbox_sock_all, unix.SOL_SOCKET, unix.SO_OOBINLINE, sandbox_sockopt_both, nil},
	{sandbox_sock_all, unix.SOL_SOCKET, unix.SO_RCVBUF, sandbox_sockopt_both, nil},
	{sandbox_sock_all, unix.SOL_SOCKET, unix.SO_RCVLOWAT, sandbox_sockopt_both, nil},
	{sandbox_sock_all, unix.SOL_SOCKET, unix.SO_RCVTIMEO, sandbox_sockopt_both, sandbox_len_timeval},
	{sandbox_sock_all, unix.SOL_SOCKET, unix.SO_REUSEADDR, sandbox_sockopt_both, nil},
	{sandbox_sock_all, unix.SOL_SOCKET, unix.SO_SNDBUF, sandbox_sockopt_both, nil},
	{sandbox_sock_all, unix.SOL_SOCKET, unix.SO_SNDLOWAT, sandbox_sockopt_both, nil},
	{sandbox_sock_all, unix.SOL_SOCKET, unix.SO_SNDTIMEO, sandbox_sockopt_both, sandbox_len_timeval},
	{sandbox_sock_all, unix.SOL_SOCKET, unix.SO_TYPE, sandbox_sockopt_get, nil},

	{sandbox_sock_all, unix.SOL_SOCKET, unix.SO_REUSEPORT, sandbox_sockopt_both, nil},

	{sandbox_sock_tcp, unix.IPPROTO_TCP, unix.TCP_NODELAY, sandbox_sockopt_both, nil},
	{sandbox_sock_tcp, unix.IPPROTO_TCP, unix.TCP_MAXSEG, sandbox_sockopt_both, nil},
	{sandbox_sock_tcp, unix.IPPROTO_TCP, unix.TCP_KEEPINTVL, sandbox_sockopt_both, nil},
	{sandbox_sock_tcp, unix.IPPROTO_TCP, unix.TCP_KEEPCNT, sandbox_sockopt_both, nil},
	{sandbox_sock_tcp, unix.IPPROTO_TCP, unix.TCP_FASTOPEN, sandbox_sockopt_both, nil},
	{sandbox_sock_tcp, unix.IPPROTO_TCP, unix.TCP_NOTSENT_LOWAT, sandbox_sockopt_both, nil},

	{sandbox_sock_ip4, unix.IPPROTO_IP, unix.IP_TOS, sandbox_sockopt_both, nil},
	{sandbox_sock_ip4, unix.IPPROTO_IP, unix.IP_TTL, sandbox_sockopt_both, nil},
	{sandbox_sock_udp4, unix.IPPROTO_IP, unix.IP_RECVTOS, sandbox_sockopt_both, nil},
	{sandbox_sock_udp4, unix.IPPROTO_IP, unix.IP_MULTICAST_TTL, sandbox_sockopt_both, sandbox_len_char},
	{sandbox_sock_udp4, unix.IPPROTO_IP, unix.IP_MULTICAST_LOOP, sandbox_sockopt_both, sandbox_len_char},
	{sandbox_sock_udp4, unix.IPPROTO_IP, unix.IP_MULTICAST_IF, sandbox_sockopt_both, sandbox_len_multicast_if},
	{sandbox_sock_udp4, unix.IPPROTO_IP, unix.IP_ADD_MEMBERSHIP, sandbox_sockopt_join, sandbox_len_mreq},
	{sandbox_sock_udp4, unix.IPPROTO_IP, unix.IP_DROP_MEMBERSHIP, sandbox_sockopt_set, sandbox_len_mreq},

	{sandbox_sock_ip6, unix.IPPROTO_IPV6, unix.IPV6_V6ONLY, sandbox_sockopt_both, nil},
	{sandbox_sock_ip6, unix.IPPROTO_IPV6, unix.IPV6_UNICAST_HOPS, sandbox_sockopt_both, nil},
	{sandbox_sock_ip6, unix.IPPROTO_IPV6, unix.IPV6_TCLASS, sandbox_sockopt_both, nil},
	{sandbox_sock_udp6, unix.IPPROTO_IPV6, unix.IPV6_RECVTCLASS, sandbox_sockopt_both, nil},
	{sandbox_sock_udp6, unix.IPPROTO_IPV6, unix.IPV6_RECVHOPLIMIT, sandbox_sockopt_both, nil},
	{sandbox_sock_udp6, unix.IPPROTO_IPV6, unix.IPV6_RECVPKTINFO, sandbox_sockopt_both, nil},
	{sandbox_sock_udp6, unix.IPPROTO_IPV6, unix.IPV6_MULTICAST_IF, sandbox_sockopt_both, nil},
	{sandbox_sock_udp6, unix.IPPROTO_IPV6, unix.IPV6_MULTICAST_HOPS, sandbox_sockopt_both, nil},
	{sandbox_sock_udp6, unix.IPPROTO_IPV6, unix.IPV6_MULTICAST_LOOP, sandbox_sockopt_both, nil},
	{sandbox_sock_udp6, unix.IPPROTO_IPV6, unix.IPV6_JOIN_GROUP, sandbox_sockopt_join, sandbox_len_mreq6},
	{sandbox_sock_udp6, unix.IPPROTO_IPV6, unix.IPV6_LEAVE_GROUP, sandbox_sockopt_set, sandbox_len_mreq6},
}

// sandbox_sockopt_find returns the option opt of level for the sockets of
// kind, or nil when a sandbox does not allow it.
func sandbox_sockopt_find(kind sandbox_sock_kinds, level, opt int) *sandbox_sockopt {
	for _, table := range [][]sandbox_sockopt{sandbox_sockopts, sandbox_sockopts_system} {
		for i := range table {
			if o := &table[i]; o.kinds&kind != 0 && o.level == level && o.opt == opt {
				return o
			}
		}
	}
	return nil
}

// sandbox_getsockopt_check is the check of getsockopt: nil, or the error for
// an option that the code may not read.
func sandbox_getsockopt_check(kind sandbox_sock_kinds, level, opt int) error {
	if o := sandbox_sockopt_find(kind, level, opt); o == nil || o.use&sandbox_sockopt_get == 0 {
		return errSandboxForbidden
	}
	return nil
}

// sandbox_setsockopt_check is the check of setsockopt with value: nil, or
// the error for an option that the code may not set, for a value of another
// length than the option has, and for a group without a Net entry.
func sandbox_setsockopt_check(sb *Sandbox, kind sandbox_sock_kinds, level, opt int, value []byte) error {
	o := sandbox_sockopt_find(kind, level, opt)
	if o == nil || o.use&(sandbox_sockopt_set|sandbox_sockopt_join) == 0 {
		return errSandboxForbidden
	}
	lengths := o.lengths
	if lengths == nil {
		lengths = sandbox_len_int
	}
	if !slices.Contains(lengths, len(value)) {
		return errSandboxForbidden
	}
	if o.use&sandbox_sockopt_join != 0 {
		n := 4 // struct in_addr
		if level == unix.IPPROTO_IPV6 {
			n = 16 // struct in6_addr
		}
		group, ok := netip.AddrFromSlice(value[:n])
		if !ok || !sb.AllowsAddrLookup(group) {
			return errSandboxDenied
		}
	}
	return nil
}

// sandbox_sock_use calls fn with a descriptor of the socket of s: for a check
// of what the socket is, and the call that the check is for. It returns
// false with the exception of the error of fn raised.
//
// The descriptor is a copy that the code does not have. The code can put
// another socket at the number of s with os.dup2, before the call or, in
// another thread, between the check and the call: s then has the family of
// the socket that it was made for, and not of the one that the system uses.
func sandbox_sock_use(ts *ThreadState, s *PySocketSockObject, fn func(fd int) error) bool {
	fd := sandboxDupFd(ts, get_sock_fd(s))
	if fd < 0 {
		return false
	}
	err := fn(fd)
	_save := PyEval_SaveThread(ts)
	cancel_close(ts, fd)
	PyEval_RestoreThread(_save)
	if err != nil {
		ts.errno = posix_errno(err)
		s.errorhandler(ts)
	}
	return err == nil
}

// sandbox_sock_kind_of returns the kind of the socket fd, as the system tells
// it, for an option of level; family is the one that the socket object has.
func sandbox_sock_kind_of(fd, level, family int) (sandbox_sock_kinds, error) {
	typ, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_TYPE)
	if err != nil {
		return 0, err
	}
	addr, err := unix.Getsockname(fd)
	switch addr.(type) {
	case *unix.SockaddrInet4:
		family = unix.AF_INET
	case *unix.SockaddrInet6:
		family = unix.AF_INET6
	case *unix.SockaddrUnix:
		family = unix.AF_UNIX
	default:
		// darwin has no address for a socket whose connection is over. The
		// options of SOL_SOCKET are the same for every family.
		if err != nil && level != unix.SOL_SOCKET {
			return 0, err
		}
		if err == nil {
			return 0, nil
		}
	}
	return sandbox_sock_kind(family, typ), nil
}

// sandbox_getsockopt is getsockopt(2) of the socket of s in a sandbox, for an
// option that the code may read. It returns the length of the value that it
// put in value; ok is false with an exception raised.
func sandbox_getsockopt(ts *ThreadState, s *PySocketSockObject, level, opt int, value []byte) (n int, ok bool) {
	size := socklen_t(len(value))
	ok = sandbox_sock_use(ts, s, func(fd int) error {
		kind, err := sandbox_sock_kind_of(fd, level, s.sock_family)
		if err == nil {
			err = sandbox_getsockopt_check(kind, level, opt)
		}
		if err != nil {
			return err
		}
		if sandboxRecords(ts, uint64(opt)) {
			return unix.EINVAL
		}
		return sandbox_sys_getsockopt(fd, level, opt, bufferPointer(value), &size)
	})
	return int(size), ok
}

// sandbox_setsockopt is setsockopt(2) of the socket of s in a sandbox, for an
// option that the code may set to value. It returns false with an exception
// raised.
func sandbox_setsockopt(ts *ThreadState, s *PySocketSockObject, level, opt int, value []byte) bool {
	value = slices.Clone(value) // nothing changes it after the check
	return sandbox_sock_use(ts, s, func(fd int) error {
		kind, err := sandbox_sock_kind_of(fd, level, s.sock_family)
		if err == nil {
			err = sandbox_setsockopt_check(ts.interp.sandbox, kind, level, opt, value)
		}
		if err != nil {
			return err
		}
		if sandboxRecords(ts, uint64(opt)) {
			return unix.EINVAL
		}
		return sandbox_sys_setsockopt(fd, level, opt, value)
	})
}
