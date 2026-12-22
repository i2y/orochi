//go:build darwin

// The darwin parts of socketmodule.go: the socket and name-resolution
// functions of libSystem, called through the trampolines of
// socketmodule_darwin.s as golang.org/x/sys/unix calls the C library; the
// platform's address families (PF_SYSTEM/SYSPROTO_CONTROL); and the
// configuration of Modules/socketmodule.c of CPython 3.14.6 on macOS.
//
// orochi: the memory that libSystem returns (the addrinfo list, the
// hostent, servent and protoent structures and the if_nameindex array) is
// copied with the C library's memcpy before it is freed or before the
// netdb lock is released. A C pointer stays a uintptr: it never becomes
// an unsafe.Pointer (go vet's unsafeptr), only the C library reads it.

package vm

import (
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// socket_linux is C's __linux__.
const socket_linux = false

// sa_family_t is <sys/socket.h>'s sa_family_t.
type sa_family_t = uint8

// unix_sun_path_offset is offsetof(struct sockaddr_un, sun_path).
const unix_sun_path_offset = 2

// The configuration of darwin (pyconfig.h and its headers) that
// socketmodule.go tests.
const (
	HAVE_ACCEPT4       = false
	HAVE_SOCK_NONBLOCK = false
	HAVE_SOCK_CLOEXEC  = false
	HAVE_SOCKADDR_ALG  = false
	HAVE_SO_PROTOCOL   = false
	HAVE_AF_VSOCK      = false
	HAVE_IF_NAMEINDEX  = true
	ENABLE_IPV6        = true

	// USE_GETHOSTBYNAME_LOCK: there is no gethostbyname_r.
	USE_GETHOSTBYNAME_LOCK = true
)

/*
accept4() and the type flags do not exist on darwin; their values are

	linux's, never used because the HAVE_ constants above are false.
*/
const (
	SOCK_NONBLOCK = 0x800
	SOCK_CLOEXEC  = 0x80000
	AF_ALG        = 38
	AF_VSOCK      = 40
	SO_PROTOCOL   = 38
)

// socket_INFTIM is poll(2)'s INFTIM.
const socket_INFTIM = -1

/* Error codes of <netdb.h>. */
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
	EAI_BADHINTS   = 12
	EAI_PROTOCOL   = 13
	EAI_OVERFLOW   = 14
)

/* Flags of getaddrinfo(). */
const (
	AI_PASSIVE     = 0x00000001
	AI_CANONNAME   = 0x00000002
	AI_NUMERICHOST = 0x00000004
	AI_NUMERICSERV = 0x00001000
)

/* Flags of getnameinfo(). */
const (
	NI_NOFQDN       = 0x00000001
	NI_NUMERICHOST  = 0x00000002
	NI_NAMEREQD     = 0x00000004
	NI_NUMERICSERV  = 0x00000008
	NI_NUMERICSCOPE = 0x00000010
	NI_DGRAM        = 0x00000020
)

// sockaddr_in_set_len sets sin_len.
func sockaddr_in_set_len(sin *unix.RawSockaddrInet4) {
	sin.Len = uint8(unsafe.Sizeof(*sin))
}

// sockaddr_in6_set_len sets sin6_len.
func sockaddr_in6_set_len(sin *unix.RawSockaddrInet6) {
	sin.Len = uint8(unsafe.Sizeof(*sin))
}

// cmsg_align is darwin's CMSG_ALIGN (32-bit alignment on the 64-bit
// kernels).
func cmsg_align(length uint64) uint64 { return (length + 3) &^ 3 }

// CMSG_NXTHDR is <sys/socket.h>'s macro: the offset of the header after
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

// syscall9 is syscall.syscall9, for getnameinfo's seven arguments.
//
//go:linkname socket_syscall9 syscall.syscall9
func socket_syscall9(fn, a1, a2, a3, a4, a5, a6, a7, a8, a9 uintptr) (r1, r2 uintptr, err syscall.Errno)

// The C library functions called through trampolines
// (socketmodule_darwin.s), with posix_syscall, posix_syscall6 and
// posix_syscallPtr (posixmodule_darwin.go).

var socket_socket_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_socket socket "/usr/lib/libSystem.B.dylib"

var socket_bind_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_bind bind "/usr/lib/libSystem.B.dylib"

var socket_connect_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_connect connect "/usr/lib/libSystem.B.dylib"

var socket_getsockname_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_getsockname getsockname "/usr/lib/libSystem.B.dylib"

var socket_getpeername_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_getpeername getpeername "/usr/lib/libSystem.B.dylib"

var socket_listen_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_listen listen "/usr/lib/libSystem.B.dylib"

var socket_accept_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_accept accept "/usr/lib/libSystem.B.dylib"

var socket_recv_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_recv recv "/usr/lib/libSystem.B.dylib"

var socket_recvfrom_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_recvfrom recvfrom "/usr/lib/libSystem.B.dylib"

var socket_recvmsg_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_recvmsg recvmsg "/usr/lib/libSystem.B.dylib"

var socket_send_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_send send "/usr/lib/libSystem.B.dylib"

var socket_sendto_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_sendto sendto "/usr/lib/libSystem.B.dylib"

var socket_sendmsg_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_sendmsg sendmsg "/usr/lib/libSystem.B.dylib"

var socket_setsockopt_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_setsockopt setsockopt "/usr/lib/libSystem.B.dylib"

var socket_getsockopt_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_getsockopt getsockopt "/usr/lib/libSystem.B.dylib"

var socket_shutdown_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_shutdown shutdown "/usr/lib/libSystem.B.dylib"

var socket_socketpair_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_socketpair socketpair "/usr/lib/libSystem.B.dylib"

var socket_poll_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_poll poll "/usr/lib/libSystem.B.dylib"

var socket_close_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_close close "/usr/lib/libSystem.B.dylib"

var socket_dup_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_dup dup "/usr/lib/libSystem.B.dylib"

var socket_gethostname_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_gethostname gethostname "/usr/lib/libSystem.B.dylib"

var socket_sethostname_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_sethostname sethostname "/usr/lib/libSystem.B.dylib"

var socket_inet_pton_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_inet_pton inet_pton "/usr/lib/libSystem.B.dylib"

var socket_inet_ntop_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_inet_ntop inet_ntop "/usr/lib/libSystem.B.dylib"

var socket_inet_aton_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_inet_aton inet_aton "/usr/lib/libSystem.B.dylib"

var socket_inet_ntoa_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_inet_ntoa inet_ntoa "/usr/lib/libSystem.B.dylib"

var socket_getaddrinfo_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_getaddrinfo getaddrinfo "/usr/lib/libSystem.B.dylib"

var socket_freeaddrinfo_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_freeaddrinfo freeaddrinfo "/usr/lib/libSystem.B.dylib"

var socket_getnameinfo_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_getnameinfo getnameinfo "/usr/lib/libSystem.B.dylib"

var socket_gai_strerror_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_gai_strerror gai_strerror "/usr/lib/libSystem.B.dylib"

var socket_gethostbyname_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_gethostbyname gethostbyname "/usr/lib/libSystem.B.dylib"

var socket_gethostbyaddr_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_gethostbyaddr gethostbyaddr "/usr/lib/libSystem.B.dylib"

var socket_getservbyname_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_getservbyname getservbyname "/usr/lib/libSystem.B.dylib"

var socket_getservbyport_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_getservbyport getservbyport "/usr/lib/libSystem.B.dylib"

var socket_getprotobyname_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_getprotobyname getprotobyname "/usr/lib/libSystem.B.dylib"

var socket_if_nameindex_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_if_nameindex if_nameindex "/usr/lib/libSystem.B.dylib"

var socket_if_freenameindex_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_if_freenameindex if_freenameindex "/usr/lib/libSystem.B.dylib"

var socket_if_nametoindex_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_if_nametoindex if_nametoindex "/usr/lib/libSystem.B.dylib"

var socket_if_indextoname_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_if_indextoname if_indextoname "/usr/lib/libSystem.B.dylib"

var socket_hstrerror_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_hstrerror hstrerror "/usr/lib/libSystem.B.dylib"

var socket_dlsym_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_dlsym dlsym "/usr/lib/libSystem.B.dylib"

var socket_strlen_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_strlen strlen "/usr/lib/libSystem.B.dylib"

var socket_memcpy_trampoline_addr uintptr

//go:cgo_import_dynamic socket_libc_memcpy memcpy "/usr/lib/libSystem.B.dylib"

// socket_call0 calls the libSystem function fn with no argument.
func socket_call0(fn uintptr) (uintptr, syscall.Errno) {
	r1, _, e := posix_syscall(fn, 0, 0, 0)
	return r1, e
}

// socket_memcpy copies n bytes of the C library's memory at src into dst.
func socket_memcpy(dst unsafe.Pointer, src uintptr, n uintptr) {
	if n != 0 {
		posix_syscall(socket_memcpy_trampoline_addr, uintptr(dst), src, n)
	}
}

// socket_cstring copies the C string at ptr.
func socket_cstring(ptr uintptr) string {
	if ptr == 0 {
		return ""
	}
	n, _, _ := posix_syscall(socket_strlen_trampoline_addr, ptr, 0, 0)
	if n == 0 {
		return ""
	}
	buf := make([]byte, n)
	socket_memcpy(unsafe.Pointer(&buf[0]), ptr, n)
	return string(buf)
}

// socket_copy copies n bytes of the C memory at src into dst.
func socket_copy(dst unsafe.Pointer, src uintptr, n uintptr) {
	if n != 0 {
		socket_memcpy(dst, src, n)
	}
}

// cString makes the NUL-terminated memory of s. A cstring that is NULL
// is a nil pointer.
func socket_cstr(s cstring) (*byte, error) {
	if s.isNULL() {
		return nil, nil
	}
	return unix.BytePtrFromString(s.s)
}

// socket_result is the int result of a libc call: r, or -1 with ts.errno
// set. An int is the low 32 bits of the register: a function of libc
// such as sethostname returns -1 in them only (the system call stubs set
// all 64 bits), as syscall's call of libc reads it (CMPW $-1).
func socket_result(ts *ThreadState, r uintptr, e syscall.Errno) int {
	if int32(r) == -1 {
		ts.errno = int(e)
		return -1
	}
	return int(int32(r))
}

// socket_result_ssize is the ssize_t result of a libc call.
func socket_result_ssize(ts *ThreadState, r uintptr, e syscall.Errno) int {
	if int64(r) == -1 {
		ts.errno = int(e)
		return -1
	}
	return int(int64(r))
}

func libc_socket(ts *ThreadState, domain, type_, protocol int) int {
	// darwin has no type bits such as linux's SOCK_CLOEXEC: the type is
	// exactly one of sys/socket.h's SOCK_* values. Validate it before the
	// socket system call so an invalid type is EPROTONOSUPPORT even when a
	// process sandbox denies socket(2) itself with EPERM first.
	if type_ < unix.SOCK_STREAM || type_ > unix.SOCK_SEQPACKET {
		ts.errno = int(unix.EPROTONOSUPPORT)
		return -1
	}
	r, _, e := posix_syscall(socket_socket_trampoline_addr, uintptr(domain), uintptr(type_), uintptr(protocol))
	return socket_result(ts, r, e)
}

func libc_bind(ts *ThreadState, fd int, addr *sock_addr_t, addrlen socklen_t) int {
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	r, _, e := posix_syscall(socket_bind_trampoline_addr, uintptr(fd), uintptr(unsafe.Pointer(addr)), uintptr(addrlen))
	return socket_result(ts, r, e)
}

func libc_connect(ts *ThreadState, fd int, addr *sock_addr_t, addrlen socklen_t) int {
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	r, _, e := posix_syscall(socket_connect_trampoline_addr, uintptr(fd), uintptr(unsafe.Pointer(addr)), uintptr(addrlen))
	return socket_result(ts, r, e)
}

func libc_getsockname(ts *ThreadState, fd int, addr *sock_addr_t, addrlen *socklen_t) int {
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	r, _, e := posix_syscall(socket_getsockname_trampoline_addr, uintptr(fd), uintptr(unsafe.Pointer(addr)), uintptr(unsafe.Pointer(addrlen)))
	return socket_result(ts, r, e)
}

func libc_getpeername(ts *ThreadState, fd int, addr *sock_addr_t, addrlen *socklen_t) int {
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	r, _, e := posix_syscall(socket_getpeername_trampoline_addr, uintptr(fd), uintptr(unsafe.Pointer(addr)), uintptr(unsafe.Pointer(addrlen)))
	return socket_result(ts, r, e)
}

func libc_listen(ts *ThreadState, fd, backlog int) int {
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	r, _, e := posix_syscall(socket_listen_trampoline_addr, uintptr(fd), uintptr(backlog), 0)
	return socket_result(ts, r, e)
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
	r, _, e := posix_syscall(socket_accept_trampoline_addr, uintptr(fd), ap, lp)
	return socket_result(ts, r, e)
}

func libc_accept4(ts *ThreadState, fd int, addr *sock_addr_t, addrlen *socklen_t, flags int) int {
	// HAVE_ACCEPT4 is false on darwin.
	return libc_accept(ts, fd, addr, addrlen)
}

func libc_recv(ts *ThreadState, fd int, buf []byte, flags int) int {
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	var p uintptr
	if len(buf) != 0 {
		p = uintptr(unsafe.Pointer(&buf[0]))
	}
	r, _, e := posix_syscall6(socket_recv_trampoline_addr, uintptr(fd), p, uintptr(len(buf)), uintptr(flags), 0, 0)
	return socket_result_ssize(ts, r, e)
}

func libc_recvfrom(ts *ThreadState, fd int, buf []byte, flags int, addr *sock_addr_t, addrlen *socklen_t) int {
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	var p uintptr
	if len(buf) != 0 {
		p = uintptr(unsafe.Pointer(&buf[0]))
	}
	r, _, e := posix_syscall6(socket_recvfrom_trampoline_addr, uintptr(fd), p, uintptr(len(buf)), uintptr(flags), uintptr(unsafe.Pointer(addr)), uintptr(unsafe.Pointer(addrlen)))
	return socket_result_ssize(ts, r, e)
}

func libc_recvmsg(ts *ThreadState, fd int, msg *unix.Msghdr, flags int) int {
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	r, _, e := posix_syscall(socket_recvmsg_trampoline_addr, uintptr(fd), uintptr(unsafe.Pointer(msg)), uintptr(flags))
	return socket_result_ssize(ts, r, e)
}

func libc_send(ts *ThreadState, fd int, buf []byte, flags int) int {
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	var p uintptr
	if len(buf) != 0 {
		p = uintptr(unsafe.Pointer(&buf[0]))
	}
	r, _, e := posix_syscall6(socket_send_trampoline_addr, uintptr(fd), p, uintptr(len(buf)), uintptr(flags), 0, 0)
	return socket_result_ssize(ts, r, e)
}

func libc_sendto(ts *ThreadState, fd int, buf []byte, flags int, addr *sock_addr_t, addrlen socklen_t) int {
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	var p uintptr
	if len(buf) != 0 {
		p = uintptr(unsafe.Pointer(&buf[0]))
	}
	r, _, e := posix_syscall6(socket_sendto_trampoline_addr, uintptr(fd), p, uintptr(len(buf)), uintptr(flags), uintptr(unsafe.Pointer(addr)), uintptr(addrlen))
	return socket_result_ssize(ts, r, e)
}

func libc_sendmsg(ts *ThreadState, fd int, msg *unix.Msghdr, flags int) int {
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	r, _, e := posix_syscall(socket_sendmsg_trampoline_addr, uintptr(fd), uintptr(unsafe.Pointer(msg)), uintptr(flags))
	return socket_result_ssize(ts, r, e)
}

func libc_setsockopt(ts *ThreadState, fd, level, opt int, value unsafe.Pointer, optlen socklen_t) int {
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	if level == unix.SOL_SOCKET && (opt == unix.SO_LINGER || opt == unix.SO_LINGER_SEC) {
		sock_linger_used.Store(true)
	}
	r, _, e := posix_syscall6(socket_setsockopt_trampoline_addr, uintptr(fd), uintptr(level), uintptr(opt), uintptr(value), uintptr(optlen), 0)
	return socket_result(ts, r, e)
}

func libc_getsockopt(ts *ThreadState, fd, level, opt int, value unsafe.Pointer, optlen *socklen_t) int {
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	r, _, e := posix_syscall6(socket_getsockopt_trampoline_addr, uintptr(fd), uintptr(level), uintptr(opt), uintptr(value), uintptr(unsafe.Pointer(optlen)), 0)
	return socket_result(ts, r, e)
}

func libc_shutdown(ts *ThreadState, fd, how int) int {
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	r, _, e := posix_syscall(socket_shutdown_trampoline_addr, uintptr(fd), uintptr(how), 0)
	return socket_result(ts, r, e)
}

func libc_socketpair(ts *ThreadState, domain, type_, protocol int, sv *[2]int32) int {
	r, _, e := posix_syscall6(socket_socketpair_trampoline_addr, uintptr(domain), uintptr(type_), uintptr(protocol), uintptr(unsafe.Pointer(sv)), 0, 0)
	return socket_result(ts, r, e)
}

func libc_poll(ts *ThreadState, fds []unix.PollFd, timeout int) int {
	var p uintptr
	if len(fds) != 0 {
		p = uintptr(unsafe.Pointer(&fds[0]))
	}
	r, _, e := posix_syscall(socket_poll_trampoline_addr, p, uintptr(len(fds)), uintptr(timeout))
	return socket_result(ts, r, e)
}

func libc_dup(ts *ThreadState, fd int) int {
	if !sandboxFdHold(ts, fd) { // orochi: sandbox_fds.go
		return -1
	}
	defer sandboxFdDone(ts, fd)
	r, _, e := posix_syscall(socket_dup_trampoline_addr, uintptr(fd), 0, 0)
	return socket_result(ts, r, e)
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
	r, _, e := posix_syscall(socket_gethostname_trampoline_addr, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
	return socket_result(ts, r, e)
}

func libc_sethostname(ts *ThreadState, name []byte) int {
	var p uintptr
	if len(name) != 0 {
		p = uintptr(unsafe.Pointer(&name[0]))
	}
	r, _, e := posix_syscall(socket_sethostname_trampoline_addr, p, uintptr(len(name)), 0)
	return socket_result(ts, r, e)
}

func libc_inet_pton(ts *ThreadState, family int, src string, dst []byte) int {
	p, err := unix.BytePtrFromString(src)
	if err != nil {
		return 0
	}
	r, _, e := posix_syscall(socket_inet_pton_trampoline_addr, uintptr(family), uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&dst[0])))
	if int(int32(r)) < 0 {
		ts.errno = int(e)
	}
	return int(int32(r))
}

// orochi: C code reads a copy of src, the memory of a buffer: a memory fault
// in C code would end the process (runtime_end.go).
func libc_inet_ntop(ts *ThreadState, family int, src []byte, size int) (string, bool) {
	buf := make([]byte, size)
	addr := make([]byte, len(src))
	copy(addr, src)
	r, _, e := posix_syscallPtr(socket_inet_ntop_trampoline_addr, uintptr(family), uintptr(unsafe.Pointer(&addr[0])), uintptr(unsafe.Pointer(&buf[0])))
	if r == 0 {
		ts.errno = int(e)
		return "", false
	}
	return cstringAt(buf), true
}

func libc_inet_aton(src string, dst *[4]byte) int {
	p, err := unix.BytePtrFromString(src)
	if err != nil {
		return 0
	}
	r, _, _ := posix_syscall(socket_inet_aton_trampoline_addr, uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(dst)), 0)
	return int(int32(r))
}

func libc_inet_ntoa(src [4]byte) string {
	r, _, _ := posix_syscallPtr(socket_inet_ntoa_trampoline_addr, uintptr(binaryNativeUint32(src[:])), 0, 0)
	return socket_cstring(r)
}

/*
struct addrinfo, struct hostent, struct servent, struct protoent and

	struct if_nameindex as libSystem lays them out on 64-bit darwin. The
	pointers are uintptrs of C memory.
*/
type socket_c_addrinfo struct {
	flags     int32
	family    int32
	socktype  int32
	protocol  int32
	addrlen   uint32
	_         uint32
	canonname uintptr
	addr      uintptr
	next      uintptr
}

type socket_c_hostent struct {
	name      uintptr
	aliases   uintptr
	addrtype  int32
	length    int32
	addr_list uintptr
}

type socket_c_servent struct {
	name    uintptr
	aliases uintptr
	port    int32
	_       int32
	proto   uintptr
}

type socket_c_protoent struct {
	name    uintptr
	aliases uintptr
	proto   int32
	_       int32
}

type socket_c_if_nameindex struct {
	index uint32
	_     uint32
	name  uintptr
}

func socket_read_c_struct[T any](dst *T, src uintptr) {
	socket_memcpy(unsafe.Pointer(dst), src, unsafe.Sizeof(*dst))
}

// socket_ptr_array_next copies pointer i of a C pointer array.
func socket_ptr_array_at(array uintptr, i int) uintptr {
	var p uintptr
	socket_memcpy(unsafe.Pointer(&p), array+uintptr(i)*8, 8)
	return p
}

func socket_copy_cstrings(array uintptr) []string {
	if array == 0 {
		return nil
	}
	var out []string
	for i := 0; ; i++ {
		p := socket_ptr_array_at(array, i)
		if p == 0 {
			break
		}
		out = append(out, socket_cstring(p))
	}
	return out
}

func socket_copy_hostent(ptr uintptr) hostent {
	if ptr == 0 {
		return hostent{}
	}
	var h socket_c_hostent
	socket_read_c_struct(&h, ptr)
	out := hostent{
		h_name:     socket_cstring(h.name),
		h_aliases:  socket_copy_cstrings(h.aliases),
		h_addrtype: int(h.addrtype),
		h_length:   int(h.length),
	}
	if h.addr_list != 0 {
		for i := 0; ; i++ {
			p := socket_ptr_array_at(h.addr_list, i)
			if p == 0 {
				break
			}
			b := make([]byte, h.length)
			socket_memcpy(unsafe.Pointer(&b[0]), p, uintptr(h.length))
			out.h_addr_list = append(out.h_addr_list, b)
		}
	}
	return out
}

func socket_copy_servent(ptr uintptr) servent {
	if ptr == 0 {
		return servent{}
	}
	var s socket_c_servent
	socket_read_c_struct(&s, ptr)
	return servent{
		s_name:    socket_cstring(s.name),
		s_aliases: socket_copy_cstrings(s.aliases),
		s_port:    int(s.port),
		s_proto:   socket_cstring(s.proto),
	}
}

func socket_copy_protoent(ptr uintptr) protoent {
	if ptr == 0 {
		return protoent{}
	}
	var p socket_c_protoent
	socket_read_c_struct(&p, ptr)
	return protoent{
		p_name:    socket_cstring(p.name),
		p_aliases: socket_copy_cstrings(p.aliases),
		p_proto:   int(p.proto),
	}
}

func libc_getaddrinfo(ts *ThreadState, node, service cstring, hints *addrinfo) ([]addrinfo, int) {
	nodep, err := socket_cstr(node)
	if err != nil {
		return nil, EAI_NONAME
	}
	servicep, err := socket_cstr(service)
	if err != nil {
		return nil, EAI_SERVICE
	}
	var chints socket_c_addrinfo
	var hintsp uintptr
	if hints != nil {
		chints.flags = int32(hints.ai_flags)
		chints.family = int32(hints.ai_family)
		chints.socktype = int32(hints.ai_socktype)
		chints.protocol = int32(hints.ai_protocol)
		hintsp = uintptr(unsafe.Pointer(&chints))
	}
	var res uintptr
	r1, _, e := posix_syscall6(socket_getaddrinfo_trampoline_addr,
		uintptr(unsafe.Pointer(nodep)), uintptr(unsafe.Pointer(servicep)), hintsp,
		uintptr(unsafe.Pointer(&res)), 0, 0)
	if int32(r1) != 0 {
		if e != 0 {
			ts.errno = int(e)
		}
		return nil, int(int32(r1))
	}
	defer posix_syscall(socket_freeaddrinfo_trampoline_addr, res, 0, 0)

	var out []addrinfo
	for p := res; p != 0; {
		var ca socket_c_addrinfo
		socket_read_c_struct(&ca, p)
		a := addrinfo{
			ai_flags:    int(ca.flags),
			ai_family:   int(ca.family),
			ai_socktype: int(ca.socktype),
			ai_protocol: int(ca.protocol),
			ai_addrlen:  ca.addrlen,
		}
		if ca.canonname != 0 {
			a.ai_canonname = cstr(socket_cstring(ca.canonname))
		}
		if ca.addr != 0 {
			sa := &sock_addr_t{}
			n := int(ca.addrlen)
			if n > len(sa.bytes()) {
				n = len(sa.bytes())
			}
			socket_memcpy(unsafe.Pointer(&sa.storage[0]), ca.addr, uintptr(n))
			a.ai_addr = sa
		}
		out = append(out, a)
		p = ca.next
	}
	return out, 0
}

func libc_getnameinfo(ts *ThreadState, addr *sock_addr_t, addrlen socklen_t, hostlen, servlen, flags int) (string, string, int) {
	host := make([]byte, hostlen)
	serv := make([]byte, servlen)
	r1, _, e := socket_syscall9(socket_getnameinfo_trampoline_addr,
		uintptr(unsafe.Pointer(addr)), uintptr(addrlen),
		uintptr(unsafe.Pointer(&host[0])), uintptr(hostlen),
		uintptr(unsafe.Pointer(&serv[0])), uintptr(servlen), uintptr(flags), 0, 0)
	if int32(r1) != 0 {
		if e != 0 {
			ts.errno = int(e)
		}
		return "", "", int(int32(r1))
	}
	return cstringAt(host), cstringAt(serv), 0
}

func gai_strerror(error int) string {
	r, _, _ := posix_syscallPtr(socket_gai_strerror_trampoline_addr, uintptr(error), 0, 0)
	return socket_cstring(r)
}

var socket_h_errno_addr struct {
	once sync.Once
	addr uintptr
}

// socket_h_errno is h_errno of libSystem. orochi: h_errno is data, which
// go:cgo_import_dynamic cannot import; dlsym(RTLD_DEFAULT, "h_errno")
// finds it.
func socket_h_errno() int {
	socket_h_errno_addr.once.Do(func() {
		name, _ := unix.BytePtrFromString("h_errno")
		const RTLD_DEFAULT = ^uintptr(1) // (void *)-2
		socket_h_errno_addr.addr, _, _ = posix_syscallPtr(socket_dlsym_trampoline_addr, RTLD_DEFAULT, uintptr(unsafe.Pointer(name)), 0)
	})
	if socket_h_errno_addr.addr == 0 {
		return NO_RECOVERY
	}
	var n int32
	socket_memcpy(unsafe.Pointer(&n), socket_h_errno_addr.addr, 4)
	return int(n)
}

func hstrerror(h_error int) string {
	r, _, _ := posix_syscallPtr(socket_hstrerror_trampoline_addr, uintptr(h_error), 0, 0)
	return socket_cstring(r)
}

func libc_gethostbyname(ts *ThreadState, name string) (hostent, int) {
	p, err := unix.BytePtrFromString(name)
	if err != nil {
		return hostent{}, HOST_NOT_FOUND
	}
	r, _, _ := posix_syscallPtr(socket_gethostbyname_trampoline_addr, uintptr(unsafe.Pointer(p)), 0, 0)
	if r == 0 {
		return hostent{}, socket_h_errno()
	}
	return socket_copy_hostent(r), 0
}

func libc_gethostbyaddr(ts *ThreadState, addr []byte, family int) (hostent, int) {
	r, _, _ := posix_syscallPtr(socket_gethostbyaddr_trampoline_addr,
		uintptr(unsafe.Pointer(&addr[0])), uintptr(len(addr)), uintptr(family))
	if r == 0 {
		return hostent{}, socket_h_errno()
	}
	return socket_copy_hostent(r), 0
}

func libc_getservbyname(ts *ThreadState, name string, proto cstring) *servent {
	namep, _ := unix.BytePtrFromString(name)
	protop, _ := socket_cstr(proto)
	r, _, _ := posix_syscallPtr(socket_getservbyname_trampoline_addr,
		uintptr(unsafe.Pointer(namep)), uintptr(unsafe.Pointer(protop)), 0)
	if r == 0 {
		return nil
	}
	s := socket_copy_servent(r)
	return &s
}

func libc_getservbyport(ts *ThreadState, port int, proto cstring) *servent {
	protop, _ := socket_cstr(proto)
	r, _, _ := posix_syscallPtr(socket_getservbyport_trampoline_addr,
		uintptr(port), uintptr(unsafe.Pointer(protop)), 0)
	if r == 0 {
		return nil
	}
	s := socket_copy_servent(r)
	return &s
}

func libc_getprotobyname(ts *ThreadState, name string) *protoent {
	namep, _ := unix.BytePtrFromString(name)
	r, _, _ := posix_syscallPtr(socket_getprotobyname_trampoline_addr, uintptr(unsafe.Pointer(namep)), 0, 0)
	if r == 0 {
		return nil
	}
	p := socket_copy_protoent(r)
	return &p
}

func libc_if_nameindex(ts *ThreadState) []if_nameindex_t {
	r, _, _ := posix_syscallPtr(socket_if_nameindex_trampoline_addr, 0, 0, 0)
	if r == 0 {
		return nil
	}
	defer posix_syscall(socket_if_freenameindex_trampoline_addr, r, 0, 0)
	var out []if_nameindex_t
	for i := 0; ; i++ {
		var ni socket_c_if_nameindex
		socket_read_c_struct(&ni, r+uintptr(i)*unsafe.Sizeof(ni))
		if ni.index == 0 && ni.name == 0 {
			break
		}
		out = append(out, if_nameindex_t{if_index: ni.index, if_name: socket_cstring(ni.name)})
	}
	return out
}

func libc_if_nametoindex(ts *ThreadState, name string) uint32 {
	p, err := unix.BytePtrFromString(name)
	if err != nil {
		ts.errno = int(unix.ENODEV)
		return 0
	}
	r, _, e := posix_syscall(socket_if_nametoindex_trampoline_addr, uintptr(unsafe.Pointer(p)), 0, 0)
	if uint32(r) == 0 {
		ts.errno = int(e)
	}
	return uint32(r)
}

func libc_if_indextoname(ts *ThreadState, index uint32) (string, bool) {
	buf := make([]byte, unix.IFNAMSIZ)
	r, _, e := posix_syscallPtr(socket_if_indextoname_trampoline_addr, uintptr(index), uintptr(unsafe.Pointer(&buf[0])), 0)
	if r == 0 {
		ts.errno = int(e)
		return "", false
	}
	return cstringAt(buf), true
}

/* PF_SYSTEM/SYSPROTO_CONTROL. */

const (
	SYSPROTO_CONTROL = 2
	AF_SYS_CONTROL   = unix.AF_SYS_CONTROL
)

type sockaddr_ctl struct {
	sc_len      uint8
	sc_family   uint8
	ss_sysaddr  uint16
	sc_id       uint32
	sc_unit     uint32
	sc_reserved [5]uint32
}

type ctl_info struct {
	ctl_id   uint32
	ctl_name [96]byte
}

func (a *sock_addr_t) ctl() *sockaddr_ctl {
	return (*sockaddr_ctl)(unsafe.Pointer(a))
}

func makesockaddr_platform(ts *ThreadState, sockfd SOCKET_T, addr *sock_addr_t, addrlen int, proto int) Value {
	if sockaddr_family(addr) == unix.AF_SYSTEM && proto == SYSPROTO_CONTROL {
		a := addr.ctl()
		return PyTuple_Pack(PyLong_FromUnsignedLong(uint64(a.sc_id)), PyLong_FromUnsignedLong(uint64(a.sc_unit)))
	}
	return makesockaddr_default(addr)
}

func getsockaddrarg_platform(ts *ThreadState, s *PySocketSockObject, args Value,
	addrbuf *sock_addr_t, len_ret *int, caller string) int {
	if s.sock_family == unix.AF_SYSTEM {
		if s.sock_proto != SYSPROTO_CONTROL {
			PyErr_Format(ts, PyExc_OSError, "%s(): unsupported PF_SYSTEM protocol", caller)
			return 0
		}
		addr := addrbuf.ctl()
		*addr = sockaddr_ctl{}
		addr.sc_len = uint8(unsafe.Sizeof(*addr))
		addr.sc_family = unix.AF_SYSTEM
		addr.ss_sysaddr = AF_SYS_CONTROL
		if PyUnicode_Check(args) {
			var ctl_name Value
			if !PyArg_Parse(ts, args, "O&", PyUnicode_FSConverter, &ctl_name) {
				return 0
			}
			name := PyBytes_AS_STRING(ctl_name)
			if len(name) > len(ctl_info{}.ctl_name) {
				PyErr_SetString(ts, PyExc_ValueError, "provided string is too long")
				return 0
			}
			var info ctl_info
			copy(info.ctl_name[:], name)
			if ioctl_ptr(ts, get_sock_fd(s), unix.CTLIOCGINFO, unsafe.Pointer(&info)) != 0 {
				PyErr_SetString(ts, PyExc_OSError, "cannot find kernel control with provided name")
				return 0
			}
			addr.sc_id = info.ctl_id
			addr.sc_unit = 0
		} else if !PyTuple_Check(args) || // orochi: PyArg_ParseTuple's own check, whose error is replaced too
			!PyArg_ParseTuple(ts, asTuple(args), "II", &addr.sc_id, &addr.sc_unit) {
			PyErr_Format(ts, PyExc_TypeError,
				"%s(): PF_SYSTEM address must be a str or a pair (id, unit)", caller)
			return 0
		}
		*len_ret = int(unsafe.Sizeof(*addr))
		return 1
	}
	return getsockaddrarg_default(ts, caller)
}

func getsockaddrlen_platform(ts *ThreadState, s *PySocketSockObject, len_ret *socklen_t) int {
	if s.sock_family == unix.AF_SYSTEM {
		if s.sock_proto != SYSPROTO_CONTROL {
			PyErr_SetString(ts, PyExc_OSError, "getsockaddrlen: unknown PF_SYSTEM protocol")
			return 0
		}
		*len_ret = socklen_t(unsafe.Sizeof(sockaddr_ctl{}))
		return 1
	}
	return getsockaddrlen_default(ts)
}

// sock_methods_platform is the platform's methods of the socket type.
var sock_methods_platform []PyMethodDef

// The calls of the blocking sockets of the thread that handles signals
// (socketmodule_eintr.go): a send waits until the socket is writable, then
// blocks in the kernel, and a send of a stream is made in chunks that fit
// (sock_room); accept does not follow SO_RCVTIMEO (its sleep has
// no timeout); a call with SO_RCVTIMEO or SO_SNDTIMEO is restarted as the
// others are when the signal's action has SA_RESTART (sbwait sleeps with
// PCATCH, which gives ERESTART then).
const (
	sock_send_dontwait    = false
	sock_accept_rcvtimeo  = false
	sock_timeo_restarts   = true
	sock_connect_restarts = false
)

// sock_room tells the room of the send buffer of a stream socket, for a
// send in chunks (sock_send_intr): the data of a kqueue's EVFILT_WRITE
// event (filt_sowrite) is sbspace of the send buffer, the room that a
// blocking send fills without waiting (sosendcheck), and for an AF_UNIX
// stream no more than the room of the peer's receive buffer, where its
// data goes. SO_SNDBUF and SO_NWRITE do not tell the room: an AF_UNIX
// stream's SO_SNDBUF adds back what the peer holds and its SO_NWRITE is
// 0, and the room of TCP counts the mbufs of small writes too. The kqueue
// lives for one send (a kqueue is closed on exec and not inherited by
// fork); kq is -1 when it cannot be made.
type sock_room struct{ kq int }

// sock_room_open returns the sock_room of the socket fd.
func sock_room_open(fd int) sock_room {
	kq, err := unix.Kqueue()
	if err != nil {
		return sock_room{kq: -1}
	}
	var ev unix.Kevent_t
	unix.SetKevent(&ev, fd, unix.EVFILT_WRITE, unix.EV_ADD)
	if _, err := unix.Kevent(kq, []unix.Kevent_t{ev}, nil, nil); err != nil {
		unix.Close(kq)
		return sock_room{kq: -1}
	}
	return sock_room{kq: kq}
}

// get returns the room of the socket and true when it is writable now,
// else 0 and false (also when the check fails).
func (r sock_room) get() (int, bool) {
	var evs [1]unix.Kevent_t
	n, err := unix.Kevent(r.kq, nil, evs[:], &unix.Timespec{})
	if err != nil || n != 1 || evs[0].Flags&unix.EV_ERROR != 0 {
		return 0, false
	}
	return int(evs[0].Data), true
}

// close closes the kqueue of r.
func (r sock_room) close() {
	if r.kq >= 0 {
		unix.Close(r.kq)
	}
}

// sock_listen_state reports whether the socket fd listens, and whether that
// is known. darwin does not read SO_ACCEPTCONN (ENOPROTOOPT), but proc_info
// tells the options of a socket of the process.
func sock_listen_state(fd int) (listening, known bool) {
	const (
		PROC_INFO_CALL_PIDFDINFO = 3
		PROC_PIDFDSOCKETINFO     = 3
	)
	// socket_fdinfo of sys/proc_info.h, up to soi_options; the rest is
	// room for the whole structure (792 bytes), which the call asks for.
	var info struct {
		pfi          [24]byte  // struct proc_fileinfo
		soi_stat     [136]byte // struct vinfo_stat
		soi_so       uint64
		soi_pcb      uint64
		soi_type     int32
		soi_protocol int32
		soi_family   int32
		soi_options  int16
		rest         [1024]byte
	}
	n, _, errno := unix.Syscall6(unix.SYS_PROC_INFO, PROC_INFO_CALL_PIDFDINFO, uintptr(unix.Getpid()),
		PROC_PIDFDSOCKETINFO, uintptr(fd), uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info))
	if errno != 0 || n < unsafe.Offsetof(info.rest) {
		return false, false
	}
	return info.soi_options&unix.SO_ACCEPTCONN != 0, true
}
