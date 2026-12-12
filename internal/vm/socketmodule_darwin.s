// orochi: the trampolines of the C library functions that
// socketmodule_darwin.go calls, as golang.org/x/sys/unix makes them.

#include "textflag.h"

TEXT socket_socket_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_socket(SB)
GLOBL	·socket_socket_trampoline_addr(SB), RODATA, $8
DATA	·socket_socket_trampoline_addr(SB)/8, $socket_socket_trampoline<>(SB)

TEXT socket_bind_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_bind(SB)
GLOBL	·socket_bind_trampoline_addr(SB), RODATA, $8
DATA	·socket_bind_trampoline_addr(SB)/8, $socket_bind_trampoline<>(SB)

TEXT socket_connect_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_connect(SB)
GLOBL	·socket_connect_trampoline_addr(SB), RODATA, $8
DATA	·socket_connect_trampoline_addr(SB)/8, $socket_connect_trampoline<>(SB)

TEXT socket_getsockname_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_getsockname(SB)
GLOBL	·socket_getsockname_trampoline_addr(SB), RODATA, $8
DATA	·socket_getsockname_trampoline_addr(SB)/8, $socket_getsockname_trampoline<>(SB)

TEXT socket_getpeername_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_getpeername(SB)
GLOBL	·socket_getpeername_trampoline_addr(SB), RODATA, $8
DATA	·socket_getpeername_trampoline_addr(SB)/8, $socket_getpeername_trampoline<>(SB)

TEXT socket_listen_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_listen(SB)
GLOBL	·socket_listen_trampoline_addr(SB), RODATA, $8
DATA	·socket_listen_trampoline_addr(SB)/8, $socket_listen_trampoline<>(SB)

TEXT socket_accept_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_accept(SB)
GLOBL	·socket_accept_trampoline_addr(SB), RODATA, $8
DATA	·socket_accept_trampoline_addr(SB)/8, $socket_accept_trampoline<>(SB)

TEXT socket_recv_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_recv(SB)
GLOBL	·socket_recv_trampoline_addr(SB), RODATA, $8
DATA	·socket_recv_trampoline_addr(SB)/8, $socket_recv_trampoline<>(SB)

TEXT socket_recvfrom_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_recvfrom(SB)
GLOBL	·socket_recvfrom_trampoline_addr(SB), RODATA, $8
DATA	·socket_recvfrom_trampoline_addr(SB)/8, $socket_recvfrom_trampoline<>(SB)

TEXT socket_recvmsg_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_recvmsg(SB)
GLOBL	·socket_recvmsg_trampoline_addr(SB), RODATA, $8
DATA	·socket_recvmsg_trampoline_addr(SB)/8, $socket_recvmsg_trampoline<>(SB)

TEXT socket_send_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_send(SB)
GLOBL	·socket_send_trampoline_addr(SB), RODATA, $8
DATA	·socket_send_trampoline_addr(SB)/8, $socket_send_trampoline<>(SB)

TEXT socket_sendto_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_sendto(SB)
GLOBL	·socket_sendto_trampoline_addr(SB), RODATA, $8
DATA	·socket_sendto_trampoline_addr(SB)/8, $socket_sendto_trampoline<>(SB)

TEXT socket_sendmsg_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_sendmsg(SB)
GLOBL	·socket_sendmsg_trampoline_addr(SB), RODATA, $8
DATA	·socket_sendmsg_trampoline_addr(SB)/8, $socket_sendmsg_trampoline<>(SB)

TEXT socket_setsockopt_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_setsockopt(SB)
GLOBL	·socket_setsockopt_trampoline_addr(SB), RODATA, $8
DATA	·socket_setsockopt_trampoline_addr(SB)/8, $socket_setsockopt_trampoline<>(SB)

TEXT socket_getsockopt_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_getsockopt(SB)
GLOBL	·socket_getsockopt_trampoline_addr(SB), RODATA, $8
DATA	·socket_getsockopt_trampoline_addr(SB)/8, $socket_getsockopt_trampoline<>(SB)

TEXT socket_shutdown_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_shutdown(SB)
GLOBL	·socket_shutdown_trampoline_addr(SB), RODATA, $8
DATA	·socket_shutdown_trampoline_addr(SB)/8, $socket_shutdown_trampoline<>(SB)

TEXT socket_socketpair_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_socketpair(SB)
GLOBL	·socket_socketpair_trampoline_addr(SB), RODATA, $8
DATA	·socket_socketpair_trampoline_addr(SB)/8, $socket_socketpair_trampoline<>(SB)

TEXT socket_poll_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_poll(SB)
GLOBL	·socket_poll_trampoline_addr(SB), RODATA, $8
DATA	·socket_poll_trampoline_addr(SB)/8, $socket_poll_trampoline<>(SB)

TEXT socket_close_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_close(SB)
GLOBL	·socket_close_trampoline_addr(SB), RODATA, $8
DATA	·socket_close_trampoline_addr(SB)/8, $socket_close_trampoline<>(SB)

TEXT socket_dup_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_dup(SB)
GLOBL	·socket_dup_trampoline_addr(SB), RODATA, $8
DATA	·socket_dup_trampoline_addr(SB)/8, $socket_dup_trampoline<>(SB)

TEXT socket_gethostname_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_gethostname(SB)
GLOBL	·socket_gethostname_trampoline_addr(SB), RODATA, $8
DATA	·socket_gethostname_trampoline_addr(SB)/8, $socket_gethostname_trampoline<>(SB)

TEXT socket_sethostname_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_sethostname(SB)
GLOBL	·socket_sethostname_trampoline_addr(SB), RODATA, $8
DATA	·socket_sethostname_trampoline_addr(SB)/8, $socket_sethostname_trampoline<>(SB)

TEXT socket_inet_pton_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_inet_pton(SB)
GLOBL	·socket_inet_pton_trampoline_addr(SB), RODATA, $8
DATA	·socket_inet_pton_trampoline_addr(SB)/8, $socket_inet_pton_trampoline<>(SB)

TEXT socket_inet_ntop_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_inet_ntop(SB)
GLOBL	·socket_inet_ntop_trampoline_addr(SB), RODATA, $8
DATA	·socket_inet_ntop_trampoline_addr(SB)/8, $socket_inet_ntop_trampoline<>(SB)

TEXT socket_inet_aton_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_inet_aton(SB)
GLOBL	·socket_inet_aton_trampoline_addr(SB), RODATA, $8
DATA	·socket_inet_aton_trampoline_addr(SB)/8, $socket_inet_aton_trampoline<>(SB)

TEXT socket_inet_ntoa_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_inet_ntoa(SB)
GLOBL	·socket_inet_ntoa_trampoline_addr(SB), RODATA, $8
DATA	·socket_inet_ntoa_trampoline_addr(SB)/8, $socket_inet_ntoa_trampoline<>(SB)

TEXT socket_getaddrinfo_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_getaddrinfo(SB)
GLOBL	·socket_getaddrinfo_trampoline_addr(SB), RODATA, $8
DATA	·socket_getaddrinfo_trampoline_addr(SB)/8, $socket_getaddrinfo_trampoline<>(SB)

TEXT socket_freeaddrinfo_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_freeaddrinfo(SB)
GLOBL	·socket_freeaddrinfo_trampoline_addr(SB), RODATA, $8
DATA	·socket_freeaddrinfo_trampoline_addr(SB)/8, $socket_freeaddrinfo_trampoline<>(SB)

TEXT socket_getnameinfo_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_getnameinfo(SB)
GLOBL	·socket_getnameinfo_trampoline_addr(SB), RODATA, $8
DATA	·socket_getnameinfo_trampoline_addr(SB)/8, $socket_getnameinfo_trampoline<>(SB)

TEXT socket_gai_strerror_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_gai_strerror(SB)
GLOBL	·socket_gai_strerror_trampoline_addr(SB), RODATA, $8
DATA	·socket_gai_strerror_trampoline_addr(SB)/8, $socket_gai_strerror_trampoline<>(SB)

TEXT socket_gethostbyname_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_gethostbyname(SB)
GLOBL	·socket_gethostbyname_trampoline_addr(SB), RODATA, $8
DATA	·socket_gethostbyname_trampoline_addr(SB)/8, $socket_gethostbyname_trampoline<>(SB)

TEXT socket_gethostbyaddr_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_gethostbyaddr(SB)
GLOBL	·socket_gethostbyaddr_trampoline_addr(SB), RODATA, $8
DATA	·socket_gethostbyaddr_trampoline_addr(SB)/8, $socket_gethostbyaddr_trampoline<>(SB)

TEXT socket_getservbyname_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_getservbyname(SB)
GLOBL	·socket_getservbyname_trampoline_addr(SB), RODATA, $8
DATA	·socket_getservbyname_trampoline_addr(SB)/8, $socket_getservbyname_trampoline<>(SB)

TEXT socket_getservbyport_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_getservbyport(SB)
GLOBL	·socket_getservbyport_trampoline_addr(SB), RODATA, $8
DATA	·socket_getservbyport_trampoline_addr(SB)/8, $socket_getservbyport_trampoline<>(SB)

TEXT socket_getprotobyname_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_getprotobyname(SB)
GLOBL	·socket_getprotobyname_trampoline_addr(SB), RODATA, $8
DATA	·socket_getprotobyname_trampoline_addr(SB)/8, $socket_getprotobyname_trampoline<>(SB)

TEXT socket_if_nameindex_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_if_nameindex(SB)
GLOBL	·socket_if_nameindex_trampoline_addr(SB), RODATA, $8
DATA	·socket_if_nameindex_trampoline_addr(SB)/8, $socket_if_nameindex_trampoline<>(SB)

TEXT socket_if_freenameindex_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_if_freenameindex(SB)
GLOBL	·socket_if_freenameindex_trampoline_addr(SB), RODATA, $8
DATA	·socket_if_freenameindex_trampoline_addr(SB)/8, $socket_if_freenameindex_trampoline<>(SB)

TEXT socket_if_nametoindex_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_if_nametoindex(SB)
GLOBL	·socket_if_nametoindex_trampoline_addr(SB), RODATA, $8
DATA	·socket_if_nametoindex_trampoline_addr(SB)/8, $socket_if_nametoindex_trampoline<>(SB)

TEXT socket_if_indextoname_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_if_indextoname(SB)
GLOBL	·socket_if_indextoname_trampoline_addr(SB), RODATA, $8
DATA	·socket_if_indextoname_trampoline_addr(SB)/8, $socket_if_indextoname_trampoline<>(SB)

TEXT socket_hstrerror_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_hstrerror(SB)
GLOBL	·socket_hstrerror_trampoline_addr(SB), RODATA, $8
DATA	·socket_hstrerror_trampoline_addr(SB)/8, $socket_hstrerror_trampoline<>(SB)

TEXT socket_dlsym_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_dlsym(SB)
GLOBL	·socket_dlsym_trampoline_addr(SB), RODATA, $8
DATA	·socket_dlsym_trampoline_addr(SB)/8, $socket_dlsym_trampoline<>(SB)

TEXT socket_strlen_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_strlen(SB)
GLOBL	·socket_strlen_trampoline_addr(SB), RODATA, $8
DATA	·socket_strlen_trampoline_addr(SB)/8, $socket_strlen_trampoline<>(SB)

TEXT socket_memcpy_trampoline<>(SB),NOSPLIT,$0-0
	JMP	socket_libc_memcpy(SB)
GLOBL	·socket_memcpy_trampoline_addr(SB), RODATA, $8
DATA	·socket_memcpy_trampoline_addr(SB)/8, $socket_memcpy_trampoline<>(SB)
