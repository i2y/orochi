//go:build socket_pending && darwin

//
// orochi: socket_pending because this module is incomplete: socketmodule_funcs.go
// and the platform files socketmodule_darwin.go/socketmodule_linux.go (the libc
// socket calls, name resolution and platform address families) are missing.

// Translates the constants of socket_exec in Modules/socketmodule.c of
// CPython 3.14.6 for darwin (see socketmodule_funcs.go).

package vm

import "golang.org/x/sys/unix"

// socket_constants are the integer constants that socket_exec adds on
// darwin: the ADD_INT_MACRO and ADD_INT_CONST calls that the preprocessor
// keeps with the headers of the macOS SDK (the same as CPython 3.14.6's
// _socket on macOS), in C's order with C's comments, and their values.
var socket_constants = []socket_constant{
	/* Address families (we only support AF_INET and AF_UNIX) */
	{"AF_UNSPEC", unix.AF_UNSPEC},
	{"AF_INET", unix.AF_INET},
	{"AF_UNIX", unix.AF_UNIX},
	{"AF_IPX", unix.AF_IPX}, /* Novell IPX */
	/* Appletalk DDP */
	{"AF_APPLETALK", unix.AF_APPLETALK},
	{"AF_INET6", unix.AF_INET6}, /* IP version 6 */
	/* Reserved for DECnet project */
	{"AF_DECnet", unix.AF_DECnet},
	/* Alias to emulate 4.4BSD */
	{"AF_ROUTE", unix.AF_ROUTE},
	{"AF_LINK", unix.AF_LINK},
	/* Linux SNA Project (nutters!) */
	{"AF_SNA", unix.AF_SNA},
	/* Kernel event messages */
	{"PF_SYSTEM", 32},
	{"AF_SYSTEM", unix.AF_SYSTEM},
	/* IEEE 802.3 protocol numbers required for a standard TCP/IP network stack */
	{"ETHERTYPE_ARP", 2054},
	{"ETHERTYPE_IP", 2048},
	{"ETHERTYPE_IPV6", 34525},
	{"ETHERTYPE_VLAN", 33024},
	/* Socket types */
	{"SOCK_STREAM", unix.SOCK_STREAM},
	{"SOCK_DGRAM", unix.SOCK_DGRAM},
	/* We have incomplete socket support. */
	/* SOCK_RAW is marked as optional in the POSIX specification */
	{"SOCK_RAW", unix.SOCK_RAW},
	{"SOCK_SEQPACKET", unix.SOCK_SEQPACKET},
	{"SOCK_RDM", unix.SOCK_RDM},
	{"SO_DEBUG", unix.SO_DEBUG},
	{"SO_ACCEPTCONN", unix.SO_ACCEPTCONN},
	{"SO_REUSEADDR", unix.SO_REUSEADDR},
	{"SO_KEEPALIVE", unix.SO_KEEPALIVE},
	{"SO_DONTROUTE", unix.SO_DONTROUTE},
	{"SO_BROADCAST", unix.SO_BROADCAST},
	{"SO_USELOOPBACK", unix.SO_USELOOPBACK},
	{"SO_LINGER", unix.SO_LINGER},
	{"SO_OOBINLINE", unix.SO_OOBINLINE},
	{"SO_REUSEPORT", unix.SO_REUSEPORT},
	{"SO_SNDBUF", unix.SO_SNDBUF},
	{"SO_RCVBUF", unix.SO_RCVBUF},
	{"SO_SNDLOWAT", unix.SO_SNDLOWAT},
	{"SO_RCVLOWAT", unix.SO_RCVLOWAT},
	{"SO_SNDTIMEO", unix.SO_SNDTIMEO},
	{"SO_RCVTIMEO", unix.SO_RCVTIMEO},
	{"SO_ERROR", unix.SO_ERROR},
	{"SO_TYPE", unix.SO_TYPE},
	{"LOCAL_PEERCRED", unix.LOCAL_PEERCRED},
	{"SO_BINDTODEVICE", 4404},
	/* Maximum number of connections for "listen" */
	{"SOMAXCONN", unix.SOMAXCONN},
	/* Ancillary message types */
	{"SCM_RIGHTS", unix.SCM_RIGHTS},
	{"SCM_CREDS", unix.SCM_CREDS},
	/* Flags for send, recv */
	{"MSG_OOB", unix.MSG_OOB},
	{"MSG_PEEK", unix.MSG_PEEK},
	{"MSG_DONTROUTE", unix.MSG_DONTROUTE},
	{"MSG_DONTWAIT", unix.MSG_DONTWAIT},
	{"MSG_EOR", unix.MSG_EOR},
	// workaround for https://github.com/WebAssembly/wasi-libc/issues/305
	{"MSG_TRUNC", unix.MSG_TRUNC},
	{"MSG_CTRUNC", unix.MSG_CTRUNC},
	{"MSG_WAITALL", unix.MSG_WAITALL},
	{"MSG_NOSIGNAL", unix.MSG_NOSIGNAL},
	{"MSG_EOF", unix.MSG_EOF},
	/* Protocol level and numbers, usable for [gs]etsockopt */
	{"SOL_SOCKET", unix.SOL_SOCKET},
	{"SOL_IP", 0},
	{"SOL_TCP", 6},
	{"SOL_UDP", 17},
	{"IPPROTO_IP", unix.IPPROTO_IP},
	{"IPPROTO_HOPOPTS", unix.IPPROTO_HOPOPTS},
	{"IPPROTO_ICMP", unix.IPPROTO_ICMP},
	{"IPPROTO_IGMP", unix.IPPROTO_IGMP},
	{"IPPROTO_GGP", unix.IPPROTO_GGP},
	{"IPPROTO_IPV4", unix.IPPROTO_IPV4},
	{"IPPROTO_IPV6", unix.IPPROTO_IPV6},
	{"IPPROTO_IPIP", unix.IPPROTO_IPIP},
	{"IPPROTO_TCP", unix.IPPROTO_TCP},
	{"IPPROTO_EGP", unix.IPPROTO_EGP},
	{"IPPROTO_PUP", unix.IPPROTO_PUP},
	{"IPPROTO_UDP", unix.IPPROTO_UDP},
	{"IPPROTO_IDP", unix.IPPROTO_IDP},
	{"IPPROTO_HELLO", unix.IPPROTO_HELLO},
	{"IPPROTO_ND", unix.IPPROTO_ND},
	{"IPPROTO_TP", unix.IPPROTO_TP},
	{"IPPROTO_ROUTING", unix.IPPROTO_ROUTING},
	{"IPPROTO_FRAGMENT", unix.IPPROTO_FRAGMENT},
	{"IPPROTO_RSVP", unix.IPPROTO_RSVP},
	{"IPPROTO_GRE", unix.IPPROTO_GRE},
	{"IPPROTO_ESP", unix.IPPROTO_ESP},
	{"IPPROTO_AH", unix.IPPROTO_AH},
	{"IPPROTO_ICMPV6", unix.IPPROTO_ICMPV6},
	{"IPPROTO_NONE", unix.IPPROTO_NONE},
	{"IPPROTO_DSTOPTS", unix.IPPROTO_DSTOPTS},
	{"IPPROTO_XTP", unix.IPPROTO_XTP},
	{"IPPROTO_EON", unix.IPPROTO_EON},
	{"IPPROTO_PIM", unix.IPPROTO_PIM},
	{"IPPROTO_IPCOMP", unix.IPPROTO_IPCOMP},
	{"IPPROTO_SCTP", unix.IPPROTO_SCTP},
	/**/
	{"IPPROTO_RAW", unix.IPPROTO_RAW},
	{"IPPROTO_MAX", unix.IPPROTO_MAX},
	{"SYSPROTO_CONTROL", 2},
	/* Some port configuration */
	{"IPPORT_RESERVED", 1024},
	{"IPPORT_USERRESERVED", 5000},
	/* Some reserved IP v.4 addresses */
	{"INADDR_ANY", 0},
	{"INADDR_BROADCAST", 0xffffffff},
	{"INADDR_LOOPBACK", 0x7f000001},
	{"INADDR_UNSPEC_GROUP", 0xe0000000},
	{"INADDR_ALLHOSTS_GROUP", 0xe0000001},
	{"INADDR_MAX_LOCAL_GROUP", 0xe00000ff},
	{"INADDR_NONE", 0xffffffff},
	/* IPv4 [gs]etsockopt options */
	{"IP_OPTIONS", unix.IP_OPTIONS},
	{"IP_HDRINCL", unix.IP_HDRINCL},
	{"IP_TOS", unix.IP_TOS},
	{"IP_TTL", unix.IP_TTL},
	{"IP_RECVOPTS", unix.IP_RECVOPTS},
	{"IP_RECVRETOPTS", unix.IP_RECVRETOPTS},
	{"IP_RECVTOS", unix.IP_RECVTOS},
	{"IP_RECVTTL", unix.IP_RECVTTL},
	{"IP_RECVDSTADDR", unix.IP_RECVDSTADDR},
	{"IP_RETOPTS", unix.IP_RETOPTS},
	{"IP_MULTICAST_IF", unix.IP_MULTICAST_IF},
	{"IP_MULTICAST_TTL", unix.IP_MULTICAST_TTL},
	{"IP_MULTICAST_LOOP", unix.IP_MULTICAST_LOOP},
	{"IP_ADD_MEMBERSHIP", unix.IP_ADD_MEMBERSHIP},
	{"IP_DROP_MEMBERSHIP", unix.IP_DROP_MEMBERSHIP},
	{"IP_DEFAULT_MULTICAST_TTL", unix.IP_DEFAULT_MULTICAST_TTL},
	{"IP_DEFAULT_MULTICAST_LOOP", unix.IP_DEFAULT_MULTICAST_LOOP},
	{"IP_MAX_MEMBERSHIPS", unix.IP_MAX_MEMBERSHIPS},
	{"IP_PKTINFO", unix.IP_PKTINFO},
	{"IP_UNBLOCK_SOURCE", unix.IP_UNBLOCK_SOURCE},
	{"IP_BLOCK_SOURCE", unix.IP_BLOCK_SOURCE},
	{"IP_ADD_SOURCE_MEMBERSHIP", unix.IP_ADD_SOURCE_MEMBERSHIP},
	{"IP_DROP_SOURCE_MEMBERSHIP", unix.IP_DROP_SOURCE_MEMBERSHIP},
	/* IPv6 [gs]etsockopt options, defined in RFC2553 */
	{"IPV6_JOIN_GROUP", unix.IPV6_JOIN_GROUP},
	{"IPV6_LEAVE_GROUP", unix.IPV6_LEAVE_GROUP},
	{"IPV6_MULTICAST_HOPS", unix.IPV6_MULTICAST_HOPS},
	{"IPV6_MULTICAST_IF", unix.IPV6_MULTICAST_IF},
	{"IPV6_MULTICAST_LOOP", unix.IPV6_MULTICAST_LOOP},
	{"IPV6_UNICAST_HOPS", unix.IPV6_UNICAST_HOPS},
	/* Additional IPV6 socket options, defined in RFC 3493 */
	{"IPV6_V6ONLY", unix.IPV6_V6ONLY},
	/* Advanced IPV6 socket options, from RFC 3542 */
	{"IPV6_CHECKSUM", unix.IPV6_CHECKSUM},
	{"IPV6_DONTFRAG", unix.IPV6_DONTFRAG},
	{"IPV6_DSTOPTS", unix.IPV6_DSTOPTS},
	{"IPV6_HOPLIMIT", unix.IPV6_HOPLIMIT},
	{"IPV6_HOPOPTS", unix.IPV6_HOPOPTS},
	{"IPV6_NEXTHOP", unix.IPV6_NEXTHOP},
	{"IPV6_PATHMTU", unix.IPV6_PATHMTU},
	{"IPV6_PKTINFO", unix.IPV6_PKTINFO},
	{"IPV6_RECVDSTOPTS", unix.IPV6_RECVDSTOPTS},
	{"IPV6_RECVHOPLIMIT", unix.IPV6_RECVHOPLIMIT},
	{"IPV6_RECVHOPOPTS", unix.IPV6_RECVHOPOPTS},
	{"IPV6_RECVPKTINFO", unix.IPV6_RECVPKTINFO},
	{"IPV6_RECVRTHDR", unix.IPV6_RECVRTHDR},
	{"IPV6_RECVTCLASS", unix.IPV6_RECVTCLASS},
	{"IPV6_RTHDR", unix.IPV6_RTHDR},
	{"IPV6_RTHDRDSTOPTS", unix.IPV6_RTHDRDSTOPTS},
	{"IPV6_RTHDR_TYPE_0", unix.IPV6_RTHDR_TYPE_0},
	{"IPV6_RECVPATHMTU", unix.IPV6_RECVPATHMTU},
	{"IPV6_TCLASS", unix.IPV6_TCLASS},
	{"IPV6_USE_MIN_MTU", unix.IPV6_USE_MIN_MTU},
	/* TCP options */
	{"TCP_NODELAY", unix.TCP_NODELAY},
	{"TCP_MAXSEG", unix.TCP_MAXSEG},
	/* TCP_KEEPALIVE is OSX's TCP_KEEPIDLE equivalent */
	{"TCP_KEEPALIVE", unix.TCP_KEEPALIVE},
	{"TCP_KEEPINTVL", unix.TCP_KEEPINTVL},
	{"TCP_KEEPCNT", unix.TCP_KEEPCNT},
	{"TCP_CONNECTION_INFO", unix.TCP_CONNECTION_INFO},
	{"TCP_FASTOPEN", unix.TCP_FASTOPEN},
	{"TCP_NOTSENT_LOWAT", unix.TCP_NOTSENT_LOWAT},
	/* get{addr,name}info parameters */
	{"EAI_ADDRFAMILY", 1},
	{"EAI_AGAIN", 2},
	{"EAI_BADFLAGS", 3},
	{"EAI_FAIL", 4},
	{"EAI_FAMILY", 5},
	{"EAI_MEMORY", 6},
	{"EAI_NODATA", 7},
	{"EAI_NONAME", 8},
	{"EAI_OVERFLOW", 14},
	{"EAI_SERVICE", 9},
	{"EAI_SOCKTYPE", 10},
	{"EAI_SYSTEM", 11},
	{"EAI_BADHINTS", 12},
	{"EAI_PROTOCOL", 13},
	{"EAI_MAX", 15},
	{"AI_PASSIVE", 1},
	{"AI_CANONNAME", 2},
	{"AI_NUMERICHOST", 4},
	{"AI_NUMERICSERV", 4096},
	{"AI_MASK", 5127},
	{"AI_ALL", 256},
	{"AI_V4MAPPED_CFG", 512},
	{"AI_ADDRCONFIG", 1024},
	{"AI_V4MAPPED", 2048},
	{"AI_DEFAULT", 1536},
	{"NI_MAXHOST", 1025},
	{"NI_MAXSERV", 32},
	{"NI_NOFQDN", 1},
	{"NI_NUMERICHOST", 2},
	{"NI_NAMEREQD", 4},
	{"NI_NUMERICSERV", 8},
	{"NI_DGRAM", 16},
	/* shutdown() parameters */
	{"SHUT_RD", unix.SHUT_RD},
	{"SHUT_WR", unix.SHUT_WR},
	{"SHUT_RDWR", unix.SHUT_RDWR},
}
