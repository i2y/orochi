//go:build linux

// The linux parts of socketmodule.go: the socket system calls, made as
// the C library makes them for 64-bit linux, and name resolution.
//
// orochi: a pure-Go program on linux has no C library, so the resolver is
// Go's (package net) over its own DNS client, /etc/hosts, /etc/services and
// /etc/protocols, not glibc's NSS: it does not use the passwd-like nsswitch
// modules of the host (mDNS, LDAP, systemd-resolved's nss plugin and the
// rest), it may order answers differently, and its legacy hostent aliases
// are only what the DNS or the files give it. The interface is the one of
// socketmodule.go (addrinfo, hostent and the EAI/h_errno codes), so the
// difference is confined to this file. The socket system calls themselves
// are the kernel's, exactly what the thin wrappers of the C library call.

package vm

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// socket_linux is C's __linux__.
const socket_linux = true

// sa_family_t is <sys/socket.h>'s sa_family_t.
type sa_family_t = uint16

// unix_sun_path_offset is offsetof(struct sockaddr_un, sun_path).
const unix_sun_path_offset = 2

// The configuration of linux (pyconfig.h and the C library and kernel headers)
// that socketmodule.go tests.
const (
	HAVE_ACCEPT4       = true
	HAVE_SOCK_NONBLOCK = true
	HAVE_SOCK_CLOEXEC  = true
	HAVE_SOCKADDR_ALG  = true
	HAVE_SO_PROTOCOL   = true
	HAVE_AF_VSOCK      = true
	HAVE_IF_NAMEINDEX  = true
	ENABLE_IPV6        = true
)

const (
	SOCK_NONBLOCK = unix.SOCK_NONBLOCK
	SOCK_CLOEXEC  = unix.SOCK_CLOEXEC
	AF_ALG        = unix.AF_ALG
	AF_VSOCK      = unix.AF_VSOCK
	SO_PROTOCOL   = unix.SO_PROTOCOL
)

// socket_INFTIM is poll(2)'s infinite timeout.
const socket_INFTIM = -1

// The error codes of <netdb.h> (h_errno and getaddrinfo).
const (
	HOST_NOT_FOUND = 1
	TRY_AGAIN      = 2
	NO_RECOVERY    = 3
	NO_DATA        = 4

	EAI_ADDRFAMILY = 1
	EAI_AGAIN      = 2
	EAI_BADFLAGS   = 3
	EAI_FAIL       = 4
	EAI_FAMILY     = 5
	EAI_MEMORY     = 6
	EAI_NODATA     = 7
	EAI_NONAME     = 8
	EAI_SERVICE    = 9
	EAI_SOCKTYPE   = 10
	EAI_SYSTEM     = 11
	EAI_OVERFLOW   = 21
)

// The flags of getaddrinfo().
const (
	AI_PASSIVE     = 0x00000001
	AI_CANONNAME   = 0x00000002
	AI_NUMERICHOST = 0x00000004
	AI_NUMERICSERV = 0x00001000
)

// The flags of getnameinfo().
const (
	NI_NOFQDN       = 0x00000001
	NI_NUMERICHOST  = 0x00000002
	NI_NAMEREQD     = 0x00000004
	NI_NUMERICSERV  = 0x00000008
	NI_NUMERICSCOPE = 0x00000010
	NI_DGRAM        = 0x00000020
)

// sockaddr_in_set_len and sockaddr_in6_set_len set sin_len and sin6_len,
// which linux does not have.
func sockaddr_in_set_len(sin *unix.RawSockaddrInet4)  {}
func sockaddr_in6_set_len(sin *unix.RawSockaddrInet6) {}

// cmsg_align is linux's CMSG_ALIGN (size_t alignment).
func cmsg_align(length uint64) uint64 { return (length + 7) &^ 7 }

// CMSG_NXTHDR is the macro of cmsg(3): the offset of the header after
// cmsgh, or -1.
func CMSG_NXTHDR(msg *msghdr, cmsgh int) int {
	if cmsgh == -1 {
		return CMSG_FIRSTHDR(msg)
	}
	if !cmsg_min_space(msg, cmsgh, CMSG_LEN(0)) {
		return -1
	}
	next := cmsgh + int(cmsg_align(uint64(msg.cmsg(cmsgh).Len)))
	if uint64(next)+uint64(unix.SizeofCmsghdr) > msg.controllen() {
		return -1
	}
	return next
}

// socket_syscall_result is the result convention of a linux system call:
// r1 is -errno as a negative value, which unix.Syscall reports in err.
func socket_syscall_result(ts *ThreadState, r uintptr, err syscall.Errno) int {
	if err != 0 {
		ts.errno = int(err)
		return -1
	}
	return int(r)
}

func socket_syscall_ssize(ts *ThreadState, r uintptr, err syscall.Errno) int {
	if err != 0 {
		ts.errno = int(err)
		return -1
	}
	return int(int64(r))
}

func libc_socket(ts *ThreadState, domain, type_, protocol int) int {
	r, _, e := unix.Syscall(unix.SYS_SOCKET, uintptr(domain), uintptr(type_), uintptr(protocol))
	return socket_syscall_result(ts, r, e)
}

func libc_bind(ts *ThreadState, fd int, addr *sock_addr_t, addrlen socklen_t) int {
	r, _, e := unix.Syscall(unix.SYS_BIND, uintptr(fd), uintptr(unsafe.Pointer(addr)), uintptr(addrlen))
	return socket_syscall_result(ts, r, e)
}

func libc_connect(ts *ThreadState, fd int, addr *sock_addr_t, addrlen socklen_t) int {
	r, _, e := unix.Syscall(unix.SYS_CONNECT, uintptr(fd), uintptr(unsafe.Pointer(addr)), uintptr(addrlen))
	return socket_syscall_result(ts, r, e)
}

func libc_getsockname(ts *ThreadState, fd int, addr *sock_addr_t, addrlen *socklen_t) int {
	r, _, e := unix.Syscall(unix.SYS_GETSOCKNAME, uintptr(fd), uintptr(unsafe.Pointer(addr)), uintptr(unsafe.Pointer(addrlen)))
	return socket_syscall_result(ts, r, e)
}

func libc_getpeername(ts *ThreadState, fd int, addr *sock_addr_t, addrlen *socklen_t) int {
	r, _, e := unix.Syscall(unix.SYS_GETPEERNAME, uintptr(fd), uintptr(unsafe.Pointer(addr)), uintptr(unsafe.Pointer(addrlen)))
	return socket_syscall_result(ts, r, e)
}

func libc_listen(ts *ThreadState, fd, backlog int) int {
	r, _, e := unix.Syscall(unix.SYS_LISTEN, uintptr(fd), uintptr(backlog), 0)
	return socket_syscall_result(ts, r, e)
}

func libc_accept(ts *ThreadState, fd int, addr *sock_addr_t, addrlen *socklen_t) int {
	var ap, lp uintptr
	if addr != nil {
		ap = uintptr(unsafe.Pointer(addr))
	}
	if addrlen != nil {
		lp = uintptr(unsafe.Pointer(addrlen))
	}
	r, _, e := unix.Syscall(unix.SYS_ACCEPT, uintptr(fd), ap, lp)
	return socket_syscall_result(ts, r, e)
}

func libc_accept4(ts *ThreadState, fd int, addr *sock_addr_t, addrlen *socklen_t, flags int) int {
	var ap, lp uintptr
	if addr != nil {
		ap = uintptr(unsafe.Pointer(addr))
	}
	if addrlen != nil {
		lp = uintptr(unsafe.Pointer(addrlen))
	}
	r, _, e := unix.Syscall6(unix.SYS_ACCEPT4, uintptr(fd), ap, lp, uintptr(flags), 0, 0)
	return socket_syscall_result(ts, r, e)
}

func libc_recvfrom(ts *ThreadState, fd int, buf []byte, flags int, addr *sock_addr_t, addrlen *socklen_t) int {
	var p, ap, lp uintptr
	if len(buf) != 0 {
		p = uintptr(unsafe.Pointer(&buf[0]))
	}
	if addr != nil {
		ap = uintptr(unsafe.Pointer(addr))
	}
	if addrlen != nil {
		lp = uintptr(unsafe.Pointer(addrlen))
	}
	r, _, e := unix.Syscall6(unix.SYS_RECVFROM, uintptr(fd), p, uintptr(len(buf)), uintptr(flags), ap, lp)
	return socket_syscall_ssize(ts, r, e)
}

func libc_recv(ts *ThreadState, fd int, buf []byte, flags int) int {
	return libc_recvfrom(ts, fd, buf, flags, nil, nil)
}

func libc_recvmsg(ts *ThreadState, fd int, msg *unix.Msghdr, flags int) int {
	r, _, e := unix.Syscall(unix.SYS_RECVMSG, uintptr(fd), uintptr(unsafe.Pointer(msg)), uintptr(flags))
	return socket_syscall_ssize(ts, r, e)
}

func libc_sendto(ts *ThreadState, fd int, buf []byte, flags int, addr *sock_addr_t, addrlen socklen_t) int {
	var p, ap uintptr
	if len(buf) != 0 {
		p = uintptr(unsafe.Pointer(&buf[0]))
	}
	if addr != nil {
		ap = uintptr(unsafe.Pointer(addr))
	}
	r, _, e := unix.Syscall6(unix.SYS_SENDTO, uintptr(fd), p, uintptr(len(buf)), uintptr(flags), ap, uintptr(addrlen))
	return socket_syscall_ssize(ts, r, e)
}

func libc_send(ts *ThreadState, fd int, buf []byte, flags int) int {
	return libc_sendto(ts, fd, buf, flags, nil, 0)
}

func libc_sendmsg(ts *ThreadState, fd int, msg *unix.Msghdr, flags int) int {
	r, _, e := unix.Syscall(unix.SYS_SENDMSG, uintptr(fd), uintptr(unsafe.Pointer(msg)), uintptr(flags))
	return socket_syscall_ssize(ts, r, e)
}

func libc_setsockopt(ts *ThreadState, fd, level, opt int, value unsafe.Pointer, optlen socklen_t) int {
	r, _, e := unix.Syscall6(unix.SYS_SETSOCKOPT, uintptr(fd), uintptr(level), uintptr(opt), uintptr(value), uintptr(optlen), 0)
	return socket_syscall_result(ts, r, e)
}

func libc_getsockopt(ts *ThreadState, fd, level, opt int, value unsafe.Pointer, optlen *socklen_t) int {
	r, _, e := unix.Syscall6(unix.SYS_GETSOCKOPT, uintptr(fd), uintptr(level), uintptr(opt), uintptr(value), uintptr(unsafe.Pointer(optlen)), 0)
	return socket_syscall_result(ts, r, e)
}

func libc_shutdown(ts *ThreadState, fd, how int) int {
	r, _, e := unix.Syscall(unix.SYS_SHUTDOWN, uintptr(fd), uintptr(how), 0)
	return socket_syscall_result(ts, r, e)
}

func libc_socketpair(ts *ThreadState, domain, type_, protocol int, sv *[2]int32) int {
	r, _, e := unix.Syscall6(unix.SYS_SOCKETPAIR, uintptr(domain), uintptr(type_), uintptr(protocol), uintptr(unsafe.Pointer(sv)), 0, 0)
	return socket_syscall_result(ts, r, e)
}

func libc_poll(ts *ThreadState, fds []unix.PollFd, timeout int) int {
	n, err := unix.Poll(fds, timeout)
	if err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	return n
}

func libc_dup(ts *ThreadState, fd int) int {
	n, err := unix.Dup(fd)
	if err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	return n
}

// libc_ioctl_FIONBIO is ioctl(fd, FIONBIO, &blocking).
func libc_ioctl_FIONBIO(ts *ThreadState, fd int, blocking int32) int {
	return ioctl_ptr(ts, fd, uint64(FIONBIO), unsafe.Pointer(&blocking))
}

func libc_gethostname(ts *ThreadState, buf []byte) int {
	// orochi: linux has no gethostname system call; glibc's function reads
	// utsname.nodename of uname(2).
	var uts unix.Utsname
	if err := unix.Uname(&uts); err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	name := cstringAt(uts.Nodename[:])
	if len(name) >= len(buf) {
		ts.errno = int(unix.ENAMETOOLONG)
		return -1
	}
	copy(buf, name)
	buf[len(name)] = 0
	return 0
}

func libc_sethostname(ts *ThreadState, name []byte) int {
	var p uintptr
	if len(name) != 0 {
		p = uintptr(unsafe.Pointer(&name[0]))
	}
	r, _, e := unix.Syscall(unix.SYS_SETHOSTNAME, p, uintptr(len(name)), 0)
	return socket_syscall_result(ts, r, e)
}

/* inet_pton and inet_ntop. orochi: linux has no libSystem/libc to call;
   these are translations of their RFC 3493 behavior. inet_aton is the
   historical inet_addr syntax (octal, hexadecimal and the short
   forms). */

func socket_parse_ipv4(s string) ([4]byte, bool) {
	var out [4]byte
	parts := strings.Split(s, ".")
	if len(parts) != 4 {
		return out, false
	}
	for i, part := range parts {
		if part == "" {
			return out, false
		}
		n := 0
		for _, c := range []byte(part) {
			if c < '0' || c > '9' {
				return out, false
			}
			n = n*10 + int(c-'0')
			if n > 255 {
				return out, false
			}
		}
		out[i] = byte(n)
	}
	return out, true
}

func socket_parse_numeric(s string, family int) (netip.Addr, bool) {
	if family == unix.AF_INET {
		b, ok := socket_parse_ipv4(s)
		if !ok {
			return netip.Addr{}, false
		}
		return netip.AddrFrom4(b), true
	}
	a, err := netip.ParseAddr(s)
	if err != nil || a.Is4() {
		return netip.Addr{}, false
	}
	return a, true
}

func libc_inet_pton(ts *ThreadState, family int, src string, dst []byte) int {
	if family != unix.AF_INET && family != unix.AF_INET6 {
		ts.errno = int(unix.EAFNOSUPPORT)
		return -1
	}
	a, ok := socket_parse_numeric(src, family)
	if !ok {
		return 0
	}
	if family == unix.AF_INET {
		b := a.As4()
		copy(dst, b[:])
	} else {
		b := a.As16()
		copy(dst, b[:])
	}
	return 1
}

func libc_inet_ntop(ts *ThreadState, family int, src []byte, size int) (string, bool) {
	var s string
	switch family {
	case unix.AF_INET:
		if len(src) < 4 {
			ts.errno = int(unix.EAFNOSUPPORT)
			return "", false
		}
		s = fmt.Sprintf("%d.%d.%d.%d", src[0], src[1], src[2], src[3])
	case unix.AF_INET6:
		if len(src) < 16 {
			ts.errno = int(unix.EAFNOSUPPORT)
			return "", false
		}
		s = netip.AddrFrom16([16]byte(src[:16])).String()
	default:
		ts.errno = int(unix.EAFNOSUPPORT)
		return "", false
	}
	if len(s)+1 > size {
		ts.errno = int(unix.ENOSPC)
		return "", false
	}
	return s, true
}

func socket_inet_aton_number(s string) (uint64, bool) {
	if s == "" {
		return 0, false
	}
	base := 10
	digits := s
	if len(s) >= 2 && s[0] == '0' && (s[1] == 'x' || s[1] == 'X') {
		base = 16
		digits = s[2:]
		if digits == "" {
			return 0, false
		}
	} else if len(s) > 1 && s[0] == '0' {
		base = 8
		digits = s[1:]
	}
	if strings.IndexByte(digits, '_') >= 0 {
		return 0, false
	}
	n, err := strconv.ParseUint(digits, base, 32)
	return n, err == nil
}

func libc_inet_aton(src string, dst *[4]byte) int {
	parts := strings.Split(src, ".")
	if len(parts) > 4 {
		return 0
	}
	nums := make([]uint64, len(parts))
	for i, p := range parts {
		n, ok := socket_inet_aton_number(p)
		if !ok {
			return 0
		}
		nums[i] = n
	}
	var value uint64
	switch len(nums) {
	case 1:
		if nums[0] > 0xffffffff {
			return 0
		}
		value = nums[0]
	case 2:
		if nums[0] > 0xff || nums[1] > 0xffffff {
			return 0
		}
		value = nums[0]<<24 | nums[1]
	case 3:
		if nums[0] > 0xff || nums[1] > 0xff || nums[2] > 0xffff {
			return 0
		}
		value = nums[0]<<24 | nums[1]<<16 | nums[2]
	case 4:
		if nums[0] > 0xff || nums[1] > 0xff || nums[2] > 0xff || nums[3] > 0xff {
			return 0
		}
		value = nums[0]<<24 | nums[1]<<16 | nums[2]<<8 | nums[3]
	default:
		return 0
	}
	dst[0] = byte(value >> 24)
	dst[1] = byte(value >> 16)
	dst[2] = byte(value >> 8)
	dst[3] = byte(value)
	return 1
}

func libc_inet_ntoa(src [4]byte) string {
	return fmt.Sprintf("%d.%d.%d.%d", src[0], src[1], src[2], src[3])
}

/* Name resolution with Go's resolver (see the header). */

func socket_eai_of_error(err error) int {
	var dns *net.DNSError
	if ok := errorAs(err, &dns); ok {
		if dns.IsTemporary {
			return EAI_AGAIN
		}
	}
	return EAI_NONAME
}

// errorAs is errors.As.
func errorAs(err error, target any) bool { return errors.As(err, target) }

func socket_lookup_ips(name string, family int) ([]netip.Addr, int) {
	if a, ok := socket_parse_numeric(name, unix.AF_INET); ok && family != unix.AF_INET6 {
		return []netip.Addr{a}, 0
	}
	if a, ok := socket_parse_numeric(name, unix.AF_INET6); ok && family != unix.AF_INET {
		return []netip.Addr{a}, 0
	}
	if strings.IndexByte(name, '%') >= 0 {
		// netip parses the zone; LookupIP does not.
		if a, err := netip.ParseAddr(name); err == nil && !a.Is4() && family != unix.AF_INET {
			return []netip.Addr{a}, 0
		}
	}
	network := "ip"
	if family == unix.AF_INET {
		network = "ip4"
	} else if family == unix.AF_INET6 {
		network = "ip6"
	}
	ips, err := net.DefaultResolver.LookupIP(context.Background(), network, name)
	if err != nil {
		return nil, socket_eai_of_error(err)
	}
	out := make([]netip.Addr, 0, len(ips))
	for _, ip := range ips {
		if a, ok := netip.AddrFromSlice(ip); ok {
			out = append(out, a)
		}
	}
	if len(out) == 0 {
		return nil, EAI_NONAME
	}
	return out, 0
}

func socket_zone_index(zone string) uint32 {
	if zone == "" {
		return 0
	}
	if n, err := strconv.ParseUint(zone, 10, 32); err == nil {
		return uint32(n)
	}
	if iface, err := net.InterfaceByName(zone); err == nil {
		return uint32(iface.Index)
	}
	return 0
}

func socket_make_inet_addr(a netip.Addr, port int) *sock_addr_t {
	out := &sock_addr_t{}
	if a.Is4() {
		sin := out.in()
		sin.Family = unix.AF_INET
		sin.Port = htons(uint16(port))
		sin.Addr = a.As4()
	} else {
		sin := out.in6()
		sin.Family = unix.AF_INET6
		sin.Port = htons(uint16(port))
		sin.Addr = a.As16()
		sin.Scope_id = socket_zone_index(a.Zone())
	}
	return out
}

func socket_lookup_service(service string, socktype, protocol, flags int) (int, int) {
	if service == "" {
		return 0, 0
	}
	numeric := true
	for _, c := range []byte(service) {
		if c < '0' || c > '9' {
			numeric = false
			break
		}
	}
	if numeric {
		n, err := strconv.ParseUint(service, 10, 32)
		if err != nil || n > 65535 {
			return 0, EAI_SERVICE
		}
		return int(n), 0
	}
	if flags&AI_NUMERICSERV != 0 {
		return 0, EAI_SERVICE
	}
	network := ""
	switch {
	case socktype == unix.SOCK_STREAM || protocol == unix.IPPROTO_TCP:
		network = "tcp"
	case socktype == unix.SOCK_DGRAM || protocol == unix.IPPROTO_UDP:
		network = "udp"
	}
	if network != "" {
		port, err := net.LookupPort(network, service)
		if err != nil {
			return 0, EAI_SERVICE
		}
		return port, 0
	}
	if port, err := net.LookupPort("tcp", service); err == nil {
		return port, 0
	}
	if port, err := net.LookupPort("udp", service); err == nil {
		return port, 0
	}
	return 0, EAI_SERVICE
}

func socket_addrinfo_port(ai *addrinfo, port int) {
	if ai.ai_addr == nil {
		return
	}
	switch ai.ai_family {
	case unix.AF_INET:
		ai.ai_addr.in().Port = htons(uint16(port))
	case unix.AF_INET6:
		ai.ai_addr.in6().Port = htons(uint16(port))
	}
}

func libc_getaddrinfo(ts *ThreadState, node, service cstring, hints *addrinfo) ([]addrinfo, int) {
	family, socktype, protocol, flags := 0, 0, 0, 0
	if hints != nil {
		family, socktype, protocol, flags = hints.ai_family, hints.ai_socktype, hints.ai_protocol, hints.ai_flags
	}
	if family != 0 && family != unix.AF_INET && family != unix.AF_INET6 && family != unix.AF_UNSPEC {
		return nil, EAI_FAMILY
	}
	const ai_mask = AI_PASSIVE | AI_CANONNAME | AI_NUMERICHOST | AI_NUMERICSERV | 0x100 | 0x200 | 0x400 | 0x800
	if flags&^ai_mask != 0 {
		return nil, EAI_BADFLAGS
	}
	if node.isNULL() && service.isNULL() {
		return nil, EAI_NONAME
	}

	serviceName := ""
	if !service.isNULL() {
		serviceName = service.s
	}
	port, eai := socket_lookup_service(serviceName, socktype, protocol, flags)
	if eai != 0 {
		return nil, eai
	}

	var ips []netip.Addr
	if node.isNULL() || node.s == "" {
		if flags&AI_PASSIVE != 0 {
			if family != unix.AF_INET {
				ips = append(ips, netip.IPv6Unspecified())
			}
			if family != unix.AF_INET6 {
				ips = append(ips, netip.IPv4Unspecified())
			}
		} else {
			if family != unix.AF_INET {
				ips = append(ips, netip.MustParseAddr("::1"))
			}
			if family != unix.AF_INET6 {
				ips = append(ips, netip.MustParseAddr("127.0.0.1"))
			}
		}
	} else {
		var errcode int
		ips, errcode = socket_lookup_ips(node.s, family)
		if errcode != 0 {
			return nil, errcode
		}
		if flags&AI_NUMERICHOST != 0 {
			numeric := false
			for _, ip := range ips {
				if ip.String() == node.s || strings.HasPrefix(node.s, ip.String()+"%") {
					numeric = true
				}
			}
			if !numeric {
				if _, ok4 := socket_parse_numeric(node.s, unix.AF_INET); !ok4 {
					if _, ok6 := socket_parse_numeric(node.s, unix.AF_INET6); !ok6 {
						return nil, EAI_NONAME
					}
				}
			}
		}
	}

	type combination struct{ socktype, protocol int }
	var combinations []combination
	if socktype != 0 {
		proto := protocol
		if proto == 0 {
			switch socktype {
			case unix.SOCK_STREAM:
				proto = unix.IPPROTO_TCP
			case unix.SOCK_DGRAM:
				proto = unix.IPPROTO_UDP
			}
		}
		combinations = append(combinations, combination{socktype, proto})
	} else if protocol == unix.IPPROTO_TCP {
		combinations = append(combinations, combination{unix.SOCK_STREAM, unix.IPPROTO_TCP})
	} else if protocol == unix.IPPROTO_UDP {
		combinations = append(combinations, combination{unix.SOCK_DGRAM, unix.IPPROTO_UDP})
	} else {
		combinations = append(combinations,
			combination{unix.SOCK_STREAM, unix.IPPROTO_TCP},
			combination{unix.SOCK_DGRAM, unix.IPPROTO_UDP},
			combination{unix.SOCK_RAW, 0})
	}

	canon := cstring{}
	if flags&AI_CANONNAME != 0 && !node.isNULL() && node.s != "" {
		name, err := net.DefaultResolver.LookupCNAME(context.Background(), node.s)
		if err == nil {
			canon = cstr(strings.TrimSuffix(name, "."))
		} else {
			canon = cstr(node.s)
		}
	}

	var out []addrinfo
	for _, ip := range ips {
		if family == unix.AF_INET && !ip.Is4() {
			continue
		}
		if family == unix.AF_INET6 && ip.Is4() {
			continue
		}
		for _, c := range combinations {
			sa := socket_make_inet_addr(ip, port)
			ai := addrinfo{
				ai_flags:     flags,
				ai_family:    int(sa.sa().Family),
				ai_socktype:  c.socktype,
				ai_protocol:  c.protocol,
				ai_canonname: canon,
				ai_addr:      sa,
			}
			if ai.ai_family == unix.AF_INET {
				ai.ai_addrlen = unix.SizeofSockaddrInet4
			} else {
				ai.ai_addrlen = unix.SizeofSockaddrInet6
			}
			out = append(out, ai)
		}
	}
	if len(out) == 0 {
		return nil, EAI_NONAME
	}
	return out, 0
}

func libc_getnameinfo(ts *ThreadState, addr *sock_addr_t, addrlen socklen_t, hostlen, servlen, flags int) (string, string, int) {
	var ip netip.Addr
	port := 0
	switch sockaddr_family(addr) {
	case unix.AF_INET:
		a := addr.in()
		ip = netip.AddrFrom4(a.Addr)
		port = int(ntohs(a.Port))
	case unix.AF_INET6:
		a := addr.in6()
		ip = netip.AddrFrom16(a.Addr)
		port = int(ntohs(a.Port))
	default:
		return "", "", EAI_FAMILY
	}
	host := ip.String()
	if flags&NI_NUMERICHOST == 0 {
		names, err := net.DefaultResolver.LookupAddr(context.Background(), host)
		if err != nil || len(names) == 0 {
			if flags&NI_NAMEREQD != 0 {
				return "", "", EAI_NONAME
			}
		} else {
			host = names[0]
			if flags&NI_NOFQDN != 0 {
				if i := strings.IndexByte(host, '.'); i >= 0 {
					host = host[:i]
				}
			}
		}
	}
	serv := strconv.Itoa(port)
	if flags&NI_NUMERICSERV == 0 {
		proto := "tcp"
		if flags&NI_DGRAM != 0 {
			proto = "udp"
		}
		if s := socket_service_name_by_port(port, proto); s != "" {
			serv = s
		}
	}
	if len(host)+1 > hostlen || len(serv)+1 > servlen {
		return "", "", EAI_OVERFLOW
	}
	return host, serv, 0
}

func gai_strerror(error int) string {
	switch error {
	case 0:
		return "Success"
	case EAI_ADDRFAMILY:
		return "Address family for hostname not supported"
	case EAI_AGAIN:
		return "Temporary failure in name resolution"
	case EAI_BADFLAGS:
		return "Bad value for ai_flags"
	case EAI_FAIL:
		return "Non-recoverable failure in name resolution"
	case EAI_FAMILY:
		return "ai_family not supported"
	case EAI_MEMORY:
		return "Memory allocation failure"
	case EAI_NODATA:
		return "No address associated with hostname"
	case EAI_NONAME:
		return "Name or service not known"
	case EAI_SERVICE:
		return "Servname not supported for ai_socktype"
	case EAI_SOCKTYPE:
		return "ai_socktype not supported"
	case EAI_SYSTEM:
		return "System error"
	case EAI_OVERFLOW:
		return "Buffer overflow"
	default:
		return "Unknown error"
	}
}

func hstrerror(h_error int) string {
	switch h_error {
	case HOST_NOT_FOUND:
		return "Unknown host"
	case TRY_AGAIN:
		return "Host name lookup failure"
	case NO_RECOVERY:
		return "Unknown server error"
	case NO_DATA:
		return "No address associated with name"
	default:
		return "Unknown resolver error"
	}
}

func libc_gethostbyname(ts *ThreadState, name string) (hostent, int) {
	ips, err := net.DefaultResolver.LookupIP(context.Background(), "ip4", name)
	if err != nil {
		var dns *net.DNSError
		if errorAs(err, &dns) && dns.IsTemporary {
			return hostent{}, TRY_AGAIN
		}
		return hostent{}, HOST_NOT_FOUND
	}
	h := hostent{h_name: name, h_addrtype: unix.AF_INET, h_length: 4}
	for _, ip := range ips {
		if a, ok := netip.AddrFromSlice(ip); ok && a.Is4() {
			b := a.As4()
			h.h_addr_list = append(h.h_addr_list, b[:])
		}
	}
	if len(h.h_addr_list) == 0 {
		return hostent{}, NO_DATA
	}
	return h, 0
}

func libc_gethostbyaddr(ts *ThreadState, addr []byte, family int) (hostent, int) {
	var ip netip.Addr
	if family == unix.AF_INET && len(addr) == 4 {
		ip = netip.AddrFrom4([4]byte(addr))
	} else if family == unix.AF_INET6 && len(addr) == 16 {
		ip = netip.AddrFrom16([16]byte(addr))
	} else {
		return hostent{}, HOST_NOT_FOUND
	}
	names, err := net.DefaultResolver.LookupAddr(context.Background(), ip.String())
	if err != nil || len(names) == 0 {
		return hostent{}, HOST_NOT_FOUND
	}
	h := hostent{h_name: strings.TrimSuffix(names[0], "."), h_addrtype: family, h_length: len(addr)}
	if len(names) > 1 {
		for _, name := range names[1:] {
			h.h_aliases = append(h.h_aliases, strings.TrimSuffix(name, "."))
		}
	}
	h.h_addr_list = [][]byte{append([]byte(nil), addr...)}
	return h, 0
}

/*
/etc/services, as nss_files reads it: name port/protocol aliases, with

	comments after '#'.
*/
type socketServiceEntry struct {
	name    string
	port    int
	proto   string
	aliases []string
}

var socketServices struct {
	once sync.Once
	list []socketServiceEntry
}

func socket_read_services() []socketServiceEntry {
	data, err := os.ReadFile("/etc/services")
	if err != nil {
		return nil
	}
	var out []socketServiceEntry
	for _, line := range strings.Split(string(data), "\n") {
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		pp := strings.Split(fields[1], "/")
		if len(pp) != 2 {
			continue
		}
		port, err := strconv.Atoi(pp[0])
		if err != nil {
			continue
		}
		out = append(out, socketServiceEntry{fields[0], port, pp[1], fields[2:]})
	}
	return out
}

func socket_services() []socketServiceEntry {
	socketServices.once.Do(func() { socketServices.list = socket_read_services() })
	return socketServices.list
}

func socket_find_service(name, proto string) *socketServiceEntry {
	for i := range socket_services() {
		s := &socket_services()[i]
		if proto != "" && s.proto != proto {
			continue
		}
		if s.name == name {
			return s
		}
		for _, a := range s.aliases {
			if a == name {
				return s
			}
		}
	}
	return nil
}

func socket_service_name_by_port(port int, proto string) string {
	for i := range socket_services() {
		s := &socket_services()[i]
		if s.port == port && s.proto == proto {
			return s.name
		}
	}
	return ""
}

func libc_getservbyname(ts *ThreadState, name string, proto cstring) *servent {
	p := ""
	if !proto.isNULL() {
		p = proto.s
	}
	e := socket_find_service(name, p)
	if e == nil {
		return nil
	}
	return &servent{s_name: e.name, s_aliases: append([]string(nil), e.aliases...), s_port: int(htons(uint16(e.port))), s_proto: e.proto}
}

func libc_getservbyport(ts *ThreadState, port int, proto cstring) *servent {
	p := ""
	if !proto.isNULL() {
		p = proto.s
	}
	hostport := int(ntohs(uint16(port)))
	for i := range socket_services() {
		e := &socket_services()[i]
		if e.port == hostport && (p == "" || e.proto == p) {
			return &servent{s_name: e.name, s_aliases: append([]string(nil), e.aliases...), s_port: port, s_proto: e.proto}
		}
	}
	return nil
}

type socketProtocolEntry struct {
	name    string
	proto   int
	aliases []string
}

var socketProtocols struct {
	once sync.Once
	list []socketProtocolEntry
}

func socket_protocols() []socketProtocolEntry {
	socketProtocols.once.Do(func() {
		data, err := os.ReadFile("/etc/protocols")
		if err != nil {
			return
		}
		for _, line := range strings.Split(string(data), "\n") {
			if i := strings.IndexByte(line, '#'); i >= 0 {
				line = line[:i]
			}
			fields := strings.Fields(line)
			if len(fields) < 2 {
				continue
			}
			n, err := strconv.Atoi(fields[1])
			if err != nil {
				continue
			}
			socketProtocols.list = append(socketProtocols.list, socketProtocolEntry{fields[0], n, fields[2:]})
		}
	})
	return socketProtocols.list
}

func libc_getprotobyname(ts *ThreadState, name string) *protoent {
	for i := range socket_protocols() {
		e := &socket_protocols()[i]
		if e.name == name {
			return &protoent{p_name: e.name, p_aliases: append([]string(nil), e.aliases...), p_proto: e.proto}
		}
		for _, a := range e.aliases {
			if a == name {
				return &protoent{p_name: e.name, p_aliases: append([]string(nil), e.aliases...), p_proto: e.proto}
			}
		}
	}
	return nil
}

func libc_if_nameindex(ts *ThreadState) []if_nameindex_t {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	out := make([]if_nameindex_t, 0, len(interfaces))
	for _, iface := range interfaces {
		out = append(out, if_nameindex_t{if_index: uint32(iface.Index), if_name: iface.Name})
	}
	return out
}

func libc_if_nametoindex(ts *ThreadState, name string) uint32 {
	iface, err := net.InterfaceByName(name)
	if err != nil {
		ts.errno = int(unix.ENODEV)
		return 0
	}
	return uint32(iface.Index)
}

func libc_if_indextoname(ts *ThreadState, index uint32) (string, bool) {
	iface, err := net.InterfaceByIndex(int(index))
	if err != nil {
		ts.errno = int(unix.ENODEV)
		return "", false
	}
	return iface.Name, true
}

/* The linux-only address families are translated with the rest of the
   module in socketmodule_linux_families.go. */

// sock_methods_platform is the platform's methods of the socket type.
var sock_methods_platform []PyMethodDef
