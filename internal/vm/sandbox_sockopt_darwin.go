//go:build darwin

package vm

import (
	"unsafe"

	"golang.org/x/sys/unix"
)

// The lengths of the values of IP_MULTICAST_IF (a struct in_addr) and of the
// memberships (a struct ip_mreq): ip(4).
var (
	sandbox_len_multicast_if = []int{4}
	sandbox_len_mreq         = []int{unix.SizeofIPMreq}
)

// sandbox_send_flags are the flags of a send that a sandbox allows, and
// sandbox_recv_flags those of a receive: send(2), recv(2) and
// <sys/socket.h>.
const (
	sandbox_send_flags = unix.MSG_OOB | unix.MSG_DONTROUTE | unix.MSG_EOR | unix.MSG_DONTWAIT | unix.MSG_NOSIGNAL
	sandbox_recv_flags = unix.MSG_OOB | unix.MSG_PEEK | unix.MSG_WAITALL | unix.MSG_DONTWAIT
)

// sandbox_sockopts_system are the options of darwin that a sandbox allows:
// getsockopt(2), tcp(4), ip(4) and unix(4). The level of the options of
// AF_UNIX sockets (SOL_LOCAL) has the number of IPPROTO_IP.
var sandbox_sockopts_system = []sandbox_sockopt{
	{sandbox_sock_all, unix.SOL_SOCKET, unix.SO_NOSIGPIPE, sandbox_sockopt_both, nil},
	{sandbox_sock_all, unix.SOL_SOCKET, unix.SO_NREAD, sandbox_sockopt_get, nil},
	{sandbox_sock_all, unix.SOL_SOCKET, unix.SO_NWRITE, sandbox_sockopt_get, nil},
	{sandbox_sock_all, unix.SOL_SOCKET, unix.SO_LINGER_SEC, sandbox_sockopt_both, sandbox_len_linger},

	{sandbox_sock_tcp, unix.IPPROTO_TCP, unix.TCP_KEEPALIVE, sandbox_sockopt_both, nil},
	{sandbox_sock_tcp, unix.IPPROTO_TCP, unix.TCP_NOPUSH, sandbox_sockopt_both, nil},
	{sandbox_sock_tcp, unix.IPPROTO_TCP, unix.TCP_CONNECTIONTIMEOUT, sandbox_sockopt_both, nil},
	{sandbox_sock_tcp, unix.IPPROTO_TCP, unix.TCP_CONNECTION_INFO, sandbox_sockopt_get, nil},

	{sandbox_sock_udp4, unix.IPPROTO_IP, unix.IP_RECVDSTADDR, sandbox_sockopt_both, nil},

	{sandbox_sock_unix, unix.SOL_LOCAL, unix.LOCAL_PEERCRED, sandbox_sockopt_get, nil},
}

// sandbox_sys_getsockopt is getsockopt(2), for a descriptor that the code
// does not have.
func sandbox_sys_getsockopt(fd, level, opt int, value unsafe.Pointer, optlen *socklen_t) error {
	r, _, e := posix_syscall6(socket_getsockopt_trampoline_addr, uintptr(fd), uintptr(level), uintptr(opt), uintptr(value), uintptr(unsafe.Pointer(optlen)), 0)
	if int32(r) == -1 {
		return e
	}
	return nil
}

// sandbox_sys_setsockopt is setsockopt(2), for a descriptor that the code
// does not have.
func sandbox_sys_setsockopt(fd, level, opt int, value []byte) error {
	if level == unix.SOL_SOCKET && (opt == unix.SO_LINGER || opt == unix.SO_LINGER_SEC) {
		sock_linger_used.Store(true)
	}
	return unix.SetsockoptString(fd, level, opt, string(value))
}
