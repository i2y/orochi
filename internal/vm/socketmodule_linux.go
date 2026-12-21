//go:build linux

// The linux parts of socketmodule.go: the socket system calls, made as
// the C library makes them for 64-bit linux, and name resolution.
//
// orochi: a pure-Go program on linux has no C library, so name resolution
// is glibc's (getaddrinfo, getnameinfo and the gethostby* functions with
// the name service switch of the hosts database), written in
// socketmodule_linux_nss.go and socketmodule_linux_gai.go over the files
// /etc/nsswitch.conf, /etc/hosts and /etc/host.conf and Go's DNS client for
// the "dns" source; the other sources of the switch (modules of glibc that
// need the C library) are not available. The EAI_* codes are glibc's, which
// are negative. The interface is the one of socketmodule.go (addrinfo,
// hostent and the EAI/h_errno codes). The socket system calls themselves
// are the kernel's, exactly what the thin wrappers of the C library call.

package vm

import (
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

// The error codes of <netdb.h> (h_errno and getaddrinfo) of glibc. NO_ADDRESS
// is NO_DATA.
const (
	HOST_NOT_FOUND = 1
	TRY_AGAIN      = 2
	NO_RECOVERY    = 3
	NO_DATA        = 4

	EAI_BADFLAGS    = -1
	EAI_NONAME      = -2
	EAI_AGAIN       = -3
	EAI_FAIL        = -4
	EAI_NODATA      = -5
	EAI_FAMILY      = -6
	EAI_SOCKTYPE    = -7
	EAI_SERVICE     = -8
	EAI_ADDRFAMILY  = -9
	EAI_MEMORY      = -10
	EAI_SYSTEM      = -11
	EAI_OVERFLOW    = -12
	EAI_INPROGRESS  = -100
	EAI_CANCELED    = -101
	EAI_NOTCANCELED = -102
	EAI_ALLDONE     = -103
	EAI_INTR        = -104
	EAI_IDN_ENCODE  = -105
)

// The flags of getaddrinfo().
const (
	AI_PASSIVE        = 0x0001
	AI_CANONNAME      = 0x0002
	AI_NUMERICHOST    = 0x0004
	AI_V4MAPPED       = 0x0008
	AI_ALL            = 0x0010
	AI_ADDRCONFIG     = 0x0020
	AI_IDN            = 0x0040
	AI_CANONIDN       = 0x0080
	DEPRECATED_AI_IDN = 0x0300
	AI_NUMERICSERV    = 0x0400
	AI_DEFAULT        = AI_V4MAPPED | AI_ADDRCONFIG
)

// The flags of getnameinfo().
const (
	NI_NUMERICHOST    = 1
	NI_NUMERICSERV    = 2
	NI_NOFQDN         = 4
	NI_NAMEREQD       = 8
	NI_DGRAM          = 16
	NI_IDN            = 32
	DEPRECATED_NI_IDN = 192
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
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	r, _, e := unix.Syscall(unix.SYS_BIND, uintptr(fd), uintptr(unsafe.Pointer(addr)), uintptr(addrlen))
	return socket_syscall_result(ts, r, e)
}

func libc_connect(ts *ThreadState, fd int, addr *sock_addr_t, addrlen socklen_t) int {
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	r, _, e := unix.Syscall(unix.SYS_CONNECT, uintptr(fd), uintptr(unsafe.Pointer(addr)), uintptr(addrlen))
	return socket_syscall_result(ts, r, e)
}

func libc_getsockname(ts *ThreadState, fd int, addr *sock_addr_t, addrlen *socklen_t) int {
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	r, _, e := unix.Syscall(unix.SYS_GETSOCKNAME, uintptr(fd), uintptr(unsafe.Pointer(addr)), uintptr(unsafe.Pointer(addrlen)))
	return socket_syscall_result(ts, r, e)
}

func libc_getpeername(ts *ThreadState, fd int, addr *sock_addr_t, addrlen *socklen_t) int {
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	r, _, e := unix.Syscall(unix.SYS_GETPEERNAME, uintptr(fd), uintptr(unsafe.Pointer(addr)), uintptr(unsafe.Pointer(addrlen)))
	return socket_syscall_result(ts, r, e)
}

func libc_listen(ts *ThreadState, fd, backlog int) int {
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	r, _, e := unix.Syscall(unix.SYS_LISTEN, uintptr(fd), uintptr(backlog), 0)
	return socket_syscall_result(ts, r, e)
}

func libc_accept(ts *ThreadState, fd int, addr *sock_addr_t, addrlen *socklen_t) int {
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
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
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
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
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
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
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	r, _, e := unix.Syscall(unix.SYS_RECVMSG, uintptr(fd), uintptr(unsafe.Pointer(msg)), uintptr(flags))
	return socket_syscall_ssize(ts, r, e)
}

func libc_sendto(ts *ThreadState, fd int, buf []byte, flags int, addr *sock_addr_t, addrlen socklen_t) int {
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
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
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	r, _, e := unix.Syscall(unix.SYS_SENDMSG, uintptr(fd), uintptr(unsafe.Pointer(msg)), uintptr(flags))
	return socket_syscall_ssize(ts, r, e)
}

func libc_setsockopt(ts *ThreadState, fd, level, opt int, value unsafe.Pointer, optlen socklen_t) int {
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	r, _, e := unix.Syscall6(unix.SYS_SETSOCKOPT, uintptr(fd), uintptr(level), uintptr(opt), uintptr(value), uintptr(optlen), 0)
	return socket_syscall_result(ts, r, e)
}

func libc_getsockopt(ts *ThreadState, fd, level, opt int, value unsafe.Pointer, optlen *socklen_t) int {
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	r, _, e := unix.Syscall6(unix.SYS_GETSOCKOPT, uintptr(fd), uintptr(level), uintptr(opt), uintptr(value), uintptr(unsafe.Pointer(optlen)), 0)
	return socket_syscall_result(ts, r, e)
}

func libc_shutdown(ts *ThreadState, fd, how int) int {
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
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
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	n, err := unix.Dup(fd)
	if err != nil {
		ts.errno = posix_errno(err)
		return -1
	}
	return n
}

// libc_ioctl_FIONBIO is ioctl(fd, FIONBIO, &blocking).
func libc_ioctl_FIONBIO(ts *ThreadState, fd int, blocking int32) int {
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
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

// inet_ntop6 is glibc's inet_ntop for AF_INET6 (resolv/inet_ntop.c, from
// BIND): the longest run of two or more zero words, the first of equal
// ones, is "::", and an address whose first 96 bits are zero or ::ffff ends
// in the dotted IPv4 address (Go's netip writes only the latter so). The
// notice of BIND's file is in section 5.10 of THIRD_PARTY_NOTICES.md.
func inet_ntop6(src []byte) string {
	var words [8]int
	for i := 0; i < 16; i += 2 {
		words[i/2] = int(src[i])<<8 | int(src[i+1])
	}
	bestBase, bestLen, curBase, curLen := -1, 0, -1, 0
	for i := range words {
		if words[i] == 0 {
			if curBase == -1 {
				curBase, curLen = i, 1
			} else {
				curLen++
			}
		} else if curBase != -1 {
			if bestBase == -1 || curLen > bestLen {
				bestBase, bestLen = curBase, curLen
			}
			curBase = -1
		}
	}
	if curBase != -1 && (bestBase == -1 || curLen > bestLen) {
		bestBase, bestLen = curBase, curLen
	}
	if bestBase != -1 && bestLen < 2 {
		bestBase = -1
	}
	var b strings.Builder
	for i := range words {
		// Inside the best run of zeros.
		if bestBase != -1 && i >= bestBase && i < bestBase+bestLen {
			if i == bestBase {
				b.WriteByte(':')
			}
			continue
		}
		if i != 0 {
			b.WriteByte(':')
		}
		// An encapsulated IPv4 address.
		if i == 6 && bestBase == 0 && (bestLen == 6 || (bestLen == 5 && words[5] == 0xffff)) {
			fmt.Fprintf(&b, "%d.%d.%d.%d", src[12], src[13], src[14], src[15])
			break
		}
		fmt.Fprintf(&b, "%x", words[i])
	}
	// A trailing run of zeros.
	if bestBase != -1 && bestBase+bestLen == len(words) {
		b.WriteByte(':')
	}
	return b.String()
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
		s = inet_ntop6(src[:16])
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

/* Name resolution is in socketmodule_linux_nss.go and socketmodule_linux_gai.go. */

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

// The calls of the blocking sockets of the thread that handles signals
// (socketmodule_eintr.go): a send is made with MSG_DONTWAIT, and the rest
// sent when the socket has room again; accept follows SO_RCVTIMEO; a call
// with SO_RCVTIMEO or SO_SNDTIMEO fails with EINTR whatever the
// SA_RESTART of the signal's action (signal(7): sock_intr_errno).
const (
	sock_send_dontwait   = true
	sock_accept_rcvtimeo = true
	sock_timeo_restarts  = false
)

// sock_room tells darwin's sends in chunks the room of a socket
// (socketmodule_darwin.go); linux sends with MSG_DONTWAIT instead.
type sock_room struct{ kq int }

func sock_room_open(fd int) sock_room { return sock_room{kq: -1} }
func (r sock_room) get() (int, bool)  { return 0, false }
func (r sock_room) close()            {}

// sock_listen_state reports whether the socket fd listens (SO_ACCEPTCONN),
// and whether that is known.
func sock_listen_state(fd int) (listening, known bool) {
	v, err := unix.GetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_ACCEPTCONN)
	return v != 0, err == nil
}
