//go:build linux

package vm

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

// The lengths of the values of IP_MULTICAST_IF and of the memberships: a
// struct ip_mreqn, the older struct ip_mreq, and for IP_MULTICAST_IF also a
// struct in_addr (ip(7)).
var (
	sandbox_len_multicast_if = []int{4, unix.SizeofIPMreq, unix.SizeofIPMreqn}
	sandbox_len_mreq         = []int{unix.SizeofIPMreq, unix.SizeofIPMreqn}
)

// sandbox_send_flags are the flags of a send that a sandbox allows, and
// sandbox_recv_flags those of a receive: send(2) and recv(2). MSG_ZEROCOPY is
// left out: the kernel reads the memory of the message after the call, when
// the host may use it for something else.
const (
	sandbox_send_flags = unix.MSG_OOB | unix.MSG_DONTROUTE | unix.MSG_EOR | unix.MSG_DONTWAIT | unix.MSG_NOSIGNAL |
		unix.MSG_CONFIRM | unix.MSG_MORE | unix.MSG_FASTOPEN
	sandbox_recv_flags = unix.MSG_OOB | unix.MSG_PEEK | unix.MSG_WAITALL | unix.MSG_DONTWAIT | unix.MSG_NOSIGNAL |
		unix.MSG_TRUNC | unix.MSG_ERRQUEUE | unix.MSG_CMSG_CLOEXEC
)

// sandbox_sockopts_system are the options of linux that a sandbox allows:
// socket(7), tcp(7), ip(7), ipv6(7) and unix(7). An IPv6 socket has the
// options of IPv4 too, for the IPv4 addresses that it reaches.
var sandbox_sockopts_system = []sandbox_sockopt{
	{sandbox_sock_all, unix.SOL_SOCKET, unix.SO_DOMAIN, sandbox_sockopt_get, nil},
	{sandbox_sock_all, unix.SOL_SOCKET, unix.SO_PROTOCOL, sandbox_sockopt_get, nil},
	{sandbox_sock_all, unix.SOL_SOCKET, unix.SO_TIMESTAMP, sandbox_sockopt_both, nil},
	{sandbox_sock_all, unix.SOL_SOCKET, unix.SO_TIMESTAMPNS, sandbox_sockopt_both, nil},
	// Setting SO_PASSCRED gives a socket without a name an abstract one, which
	// other programs reach.
	{sandbox_sock_unix, unix.SOL_SOCKET, unix.SO_PASSCRED, sandbox_sockopt_get, nil},
	{sandbox_sock_unix, unix.SOL_SOCKET, unix.SO_PEERCRED, sandbox_sockopt_get, nil},
	{sandbox_sock_unix, unix.SOL_SOCKET, unix.SO_PEERSEC, sandbox_sockopt_get, nil},

	{sandbox_sock_tcp, unix.IPPROTO_TCP, unix.TCP_KEEPIDLE, sandbox_sockopt_both, nil},
	{sandbox_sock_tcp, unix.IPPROTO_TCP, unix.TCP_CORK, sandbox_sockopt_both, nil},
	{sandbox_sock_tcp, unix.IPPROTO_TCP, unix.TCP_SYNCNT, sandbox_sockopt_both, nil},
	{sandbox_sock_tcp, unix.IPPROTO_TCP, unix.TCP_LINGER2, sandbox_sockopt_both, nil},
	{sandbox_sock_tcp, unix.IPPROTO_TCP, unix.TCP_DEFER_ACCEPT, sandbox_sockopt_both, nil},
	{sandbox_sock_tcp, unix.IPPROTO_TCP, unix.TCP_WINDOW_CLAMP, sandbox_sockopt_both, nil},
	{sandbox_sock_tcp, unix.IPPROTO_TCP, unix.TCP_QUICKACK, sandbox_sockopt_both, nil},
	{sandbox_sock_tcp, unix.IPPROTO_TCP, unix.TCP_USER_TIMEOUT, sandbox_sockopt_both, nil},
	{sandbox_sock_tcp, unix.IPPROTO_TCP, unix.TCP_FASTOPEN_CONNECT, sandbox_sockopt_both, nil},
	{sandbox_sock_tcp, unix.IPPROTO_TCP, unix.TCP_INFO, sandbox_sockopt_get, nil},
	{sandbox_sock_tcp, unix.IPPROTO_TCP, unix.TCP_CONGESTION, sandbox_sockopt_get, nil},

	{sandbox_sock_inet, unix.IPPROTO_IP, unix.IP_BIND_ADDRESS_NO_PORT, sandbox_sockopt_both, nil},
	{sandbox_sock_inet, unix.IPPROTO_IP, unix.IP_MTU, sandbox_sockopt_get, nil},
	{sandbox_sock_inet, unix.IPPROTO_IP, unix.IP_MTU_DISCOVER, sandbox_sockopt_both, nil},
	{sandbox_sock_inet, unix.IPPROTO_IP, unix.IP_RECVERR, sandbox_sockopt_both, nil},
	{sandbox_sock_udp4, unix.IPPROTO_IP, unix.IP_PKTINFO, sandbox_sockopt_both, nil}, // whether messages have it
	{sandbox_sock_udp4, unix.IPPROTO_IP, unix.IP_RECVTTL, sandbox_sockopt_both, nil},
	{sandbox_sock_ip6, unix.IPPROTO_IP, unix.IP_TOS, sandbox_sockopt_both, nil},
	{sandbox_sock_ip6, unix.IPPROTO_IP, unix.IP_TTL, sandbox_sockopt_both, nil},

	{sandbox_sock_ip6, unix.IPPROTO_IPV6, unix.IPV6_MTU, sandbox_sockopt_get, nil},
	{sandbox_sock_ip6, unix.IPPROTO_IPV6, unix.IPV6_MTU_DISCOVER, sandbox_sockopt_both, nil},
	{sandbox_sock_ip6, unix.IPPROTO_IPV6, unix.IPV6_RECVERR, sandbox_sockopt_both, nil},
}

// sandbox_sys_getsockopt is getsockopt(2), for a descriptor that the code
// does not have.
func sandbox_sys_getsockopt(fd, level, opt int, value unsafe.Pointer, optlen *socklen_t) error {
	_, _, e := unix.Syscall6(unix.SYS_GETSOCKOPT, uintptr(fd), uintptr(level), uintptr(opt), uintptr(value), uintptr(unsafe.Pointer(optlen)), 0)
	if e != 0 {
		return e
	}
	return nil
}

// sandbox_sys_setsockopt is setsockopt(2), for a descriptor that the code
// does not have.
func sandbox_sys_setsockopt(fd, level, opt int, value []byte) error {
	return unix.SetsockoptString(fd, level, opt, string(value))
}
