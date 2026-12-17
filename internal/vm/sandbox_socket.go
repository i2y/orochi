//go:build darwin || linux

// The checks of the socket module in a sandbox (sandbox_net.go).

package vm

import (
	"net/netip"
	"strconv"

	"golang.org/x/sys/unix"
)

// sandbox_socket_family reports whether a sandbox allows sockets of
// family: AF_INET, AF_INET6 and AF_UNIX.
func sandbox_socket_family(family int) bool {
	return family == unix.AF_INET || family == unix.AF_INET6 || family == unix.AF_UNIX
}

// sandbox_socket_type reports whether a sandbox allows sockets of the type
// typ (with Linux's flags): streams, datagrams and sequenced packets. A
// raw socket, which needs privileges, reads the packets of other
// connections and writes packets whose headers choose where they go,
// whatever address the call names.
func sandbox_socket_type(typ int) bool {
	switch typ &^ (SOCK_NONBLOCK | SOCK_CLOEXEC) {
	case unix.SOCK_STREAM, unix.SOCK_DGRAM, unix.SOCK_SEQPACKET:
		return true
	}
	return false
}

// sandboxUnpin closes the descriptors that the AF_UNIX address of the last
// socket call of ts named (ThreadState.sandboxPins).
func sandboxUnpin(ts *ThreadState) {
	for _, fd := range ts.sandboxPins {
		unix.Close(fd)
	}
	ts.sandboxPins = ts.sandboxPins[:0]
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
func sandbox_sockaddr(ts *ThreadState, s *PySocketSockObject, args Value,
	addrbuf *sock_addr_t, len_ret *int, caller string) int {
	sb := ts.interp.sandbox
	switch s.sock_family {
	case unix.AF_INET, unix.AF_INET6:
		ip, ok := sandbox_sockaddr_ip(addrbuf)
		var port int
		if s.sock_family == unix.AF_INET {
			port = int(ntohs(addrbuf.in().Port))
		} else {
			port = int(ntohs(addrbuf.in6().Port))
		}
		if !ok || !sb.AllowsAddr(ip, port) {
			sandboxRaise(ts, errSandboxDenied, args)
			return 0
		}
		return 1
	case unix.AF_UNIX:
		addr := addrbuf.un()
		n := *len_ret - unix_sun_path_offset
		path := int8sToBytes(addr.Path[:])
		if n <= 0 || path[0] == 0 {
			// The abstract names of Linux, and its automatic binding.
			sandboxForbid(ts)
			return 0
		}
		name := string(path[:n])
		if k := indexNUL(name); k >= 0 {
			name = name[:k]
		}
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

// sandbox_proc_fd_path is the path of the descriptor fd in /proc.
func sandbox_proc_fd_path(fd int) string {
	return "/proc/self/fd/" + strconv.Itoa(fd)
}
