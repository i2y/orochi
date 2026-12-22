//go:build darwin || linux

package vm

import (
	"encoding/binary"
	"net/netip"
	"slices"
	"testing"

	"golang.org/x/sys/unix"
)

// These tests call the checks of the sandbox alone: no number of theirs
// reaches the system.

// sandboxNetOf returns a sandbox with the Net entries net.
func sandboxNetOf(t *testing.T, net ...string) *Sandbox {
	t.Helper()
	sb, err := NewSandbox(SandboxConfig{Net: net})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sb.Release)
	return sb
}

var sandboxKinds = []sandbox_sock_kinds{sandbox_sock_tcp4, sandbox_sock_tcp6, sandbox_sock_udp4, sandbox_sock_udp6, sandbox_sock_unix}

// TestSandboxSocketOptionsNever checks that the options that choose the way
// of a packet are not in the tables, whatever is added to them.
func TestSandboxSocketOptionsNever(t *testing.T) {
	never := [][2]int{
		{unix.IPPROTO_IP, unix.IP_OPTIONS}, {unix.IPPROTO_IP, unix.IP_HDRINCL}, {unix.IPPROTO_IP, unix.IP_RETOPTS},
		{unix.IPPROTO_IPV6, unix.IPV6_RTHDR}, {unix.IPPROTO_IPV6, unix.IPV6_HOPOPTS}, {unix.IPPROTO_IPV6, unix.IPV6_DSTOPTS},
		{unix.IPPROTO_IPV6, unix.IPV6_RTHDRDSTOPTS}, {unix.IPPROTO_IPV6, unix.IPV6_NEXTHOP}, {unix.IPPROTO_IPV6, unix.IPV6_PKTINFO},
	}
	for _, o := range slices.Concat(sandbox_sockopts, sandbox_sockopts_system) {
		if slices.Contains(never, [2]int{o.level, o.opt}) && o.kinds&sandbox_sock_inet != 0 {
			t.Errorf("option %d of level %d is in the table", o.opt, o.level)
		}
	}
	sb := sandboxNetOf(t, "0.0.0.0/0", "::/0")
	for _, n := range never {
		for _, kind := range sandboxKinds {
			if kind == sandbox_sock_unix {
				continue // darwin's SOL_LOCAL has the number of IPPROTO_IP
			}
			if err := sandbox_getsockopt_check(kind, n[0], n[1]); err != errSandboxForbidden {
				t.Errorf("getsockopt(%d, %d) of kind %d: %v", n[0], n[1], kind, err)
			}
			for size := range 65 {
				if err := sandbox_setsockopt_check(sb, kind, n[0], n[1], make([]byte, size)); err != errSandboxForbidden {
					t.Errorf("setsockopt(%d, %d) of kind %d with %d bytes: %v", n[0], n[1], kind, size, err)
				}
			}
		}
	}
}

// TestSandboxSocketOptions checks which options the sockets of each kind
// have, and the lengths of their values.
func TestSandboxSocketOptions(t *testing.T) {
	sb := sandboxNetOf(t, "192.0.2.1:9")
	const all = sandbox_sock_all
	for _, c := range []struct {
		name       string
		level, opt int
		get, set   sandbox_sock_kinds
		size       int
	}{
		{"SO_REUSEADDR", unix.SOL_SOCKET, unix.SO_REUSEADDR, all, all, 4},
		{"SO_KEEPALIVE", unix.SOL_SOCKET, unix.SO_KEEPALIVE, all, all, 4},
		{"SO_LINGER", unix.SOL_SOCKET, unix.SO_LINGER, all, all, 8},
		{"SO_RCVTIMEO", unix.SOL_SOCKET, unix.SO_RCVTIMEO, all, all, sandbox_len_timeval[0]},
		{"SO_ERROR", unix.SOL_SOCKET, unix.SO_ERROR, all, 0, 4},
		{"SO_TYPE", unix.SOL_SOCKET, unix.SO_TYPE, all, 0, 4},
		{"SO_DEBUG", unix.SOL_SOCKET, unix.SO_DEBUG, 0, 0, 4},
		{"TCP_NODELAY", unix.IPPROTO_TCP, unix.TCP_NODELAY, sandbox_sock_tcp, sandbox_sock_tcp, 4},
		{"TCP_KEEPINTVL", unix.IPPROTO_TCP, unix.TCP_KEEPINTVL, sandbox_sock_tcp, sandbox_sock_tcp, 4},
		{"IPV6_V6ONLY", unix.IPPROTO_IPV6, unix.IPV6_V6ONLY, sandbox_sock_ip6, sandbox_sock_ip6, 4},
		{"IP_MULTICAST_TTL", unix.IPPROTO_IP, unix.IP_MULTICAST_TTL, sandbox_sock_udp4, sandbox_sock_udp4, 1},
		{"an unknown level", 12345, unix.SO_REUSEADDR, 0, 0, 4},
		{"an unknown option", unix.SOL_SOCKET, 12345, 0, 0, 4},
		{"a negative option", unix.SOL_SOCKET, -1, 0, 0, 4},
	} {
		for _, kind := range sandboxKinds {
			if got, want := sandbox_getsockopt_check(kind, c.level, c.opt) == nil, c.get&kind != 0; got != want {
				t.Errorf("getsockopt %s of kind %d: allowed %v, want %v", c.name, kind, got, want)
			}
			for _, size := range []int{0, 1, 2, 4, 8, 12, 16, 20, 32, 1024} {
				want := c.set&kind != 0 && (size == c.size || c.opt == unix.IP_MULTICAST_TTL && size == 4)
				if got := sandbox_setsockopt_check(sb, kind, c.level, c.opt, make([]byte, size)) == nil; got != want {
					t.Errorf("setsockopt %s of kind %d with %d bytes: allowed %v, want %v", c.name, kind, size, got, want)
				}
			}
		}
	}
	for _, typ := range []int{unix.SOCK_RAW, unix.SOCK_SEQPACKET, 0, -1} {
		if kind := sandbox_sock_kind(unix.AF_INET, typ); kind != 0 {
			t.Errorf("an AF_INET socket of type %d has the kind %d", typ, kind)
		}
	}
}

// TestSandboxMulticastGroups checks that joining a group needs a Net entry
// that holds its address, and leaving one does not.
func TestSandboxMulticastGroups(t *testing.T) {
	mreq := func(group string) []byte { // struct ip_mreq
		a := netip.MustParseAddr(group).As4()
		return append(a[:], 0, 0, 0, 0)
	}
	mreq6 := func(group string) []byte { // struct ipv6_mreq
		a := netip.MustParseAddr(group).As16()
		return binary.NativeEndian.AppendUint32(a[:], 0)
	}
	sb := sandboxNetOf(t, "224.0.0.251:5353", "ff02::fb", "192.0.2.1")
	for _, c := range []struct {
		kind       sandbox_sock_kinds
		level, opt int
		value      []byte
		want       error
	}{
		{sandbox_sock_udp4, unix.IPPROTO_IP, unix.IP_ADD_MEMBERSHIP, mreq("224.0.0.251"), nil},
		{sandbox_sock_udp4, unix.IPPROTO_IP, unix.IP_ADD_MEMBERSHIP, mreq("239.1.2.3"), errSandboxDenied},
		{sandbox_sock_udp4, unix.IPPROTO_IP, unix.IP_DROP_MEMBERSHIP, mreq("239.1.2.3"), nil},
		{sandbox_sock_udp4, unix.IPPROTO_IP, unix.IP_ADD_MEMBERSHIP, mreq("224.0.0.251")[:4], errSandboxForbidden},
		{sandbox_sock_tcp4, unix.IPPROTO_IP, unix.IP_ADD_MEMBERSHIP, mreq("224.0.0.251"), errSandboxForbidden},
		{sandbox_sock_udp6, unix.IPPROTO_IPV6, unix.IPV6_JOIN_GROUP, mreq6("ff02::fb"), nil},
		{sandbox_sock_udp6, unix.IPPROTO_IPV6, unix.IPV6_JOIN_GROUP, mreq6("ff02::1"), errSandboxDenied},
		{sandbox_sock_udp6, unix.IPPROTO_IPV6, unix.IPV6_LEAVE_GROUP, mreq6("ff02::1"), nil},
	} {
		if err := sandbox_setsockopt_check(sb, c.kind, c.level, c.opt, c.value); err != c.want {
			t.Errorf("setsockopt(%d, %d, %x) of kind %d: %v, want %v", c.level, c.opt, c.value, c.kind, err, c.want)
		}
	}
	if err := sandbox_getsockopt_check(sandbox_sock_udp4, unix.IPPROTO_IP, unix.IP_ADD_MEMBERSHIP); err != errSandboxForbidden {
		t.Errorf("getsockopt of IP_ADD_MEMBERSHIP: %v", err)
	}
}

// TestSandboxSocketProtocols checks the families, types and protocols of new
// sockets, and that those of the internet need a Net entry.
func TestSandboxSocketProtocols(t *testing.T) {
	const flags = SOCK_NONBLOCK | SOCK_CLOEXEC
	none, some := sandboxNetOf(t), sandboxNetOf(t, "192.0.2.1:9")
	for _, c := range []struct {
		family, typ, proto int
		want, wantNone     error // with a Net entry, and without one
	}{
		{unix.AF_INET, unix.SOCK_STREAM, 0, nil, errSandboxDenied},
		{unix.AF_INET, unix.SOCK_STREAM | flags, unix.IPPROTO_TCP, nil, errSandboxDenied},
		{unix.AF_INET6, unix.SOCK_STREAM, unix.IPPROTO_TCP, nil, errSandboxDenied},
		{unix.AF_INET, unix.SOCK_DGRAM, 0, nil, errSandboxDenied},
		{unix.AF_INET6, unix.SOCK_DGRAM, unix.IPPROTO_UDP, nil, errSandboxDenied},
		{unix.AF_INET, unix.SOCK_DGRAM, unix.IPPROTO_ICMP, errSandboxForbidden, errSandboxForbidden},
		{unix.AF_INET6, unix.SOCK_DGRAM, unix.IPPROTO_ICMPV6, errSandboxForbidden, errSandboxForbidden},
		{unix.AF_INET, unix.SOCK_DGRAM, unix.IPPROTO_TCP, errSandboxForbidden, errSandboxForbidden},
		{unix.AF_INET, unix.SOCK_STREAM, unix.IPPROTO_UDP, errSandboxForbidden, errSandboxForbidden},
		{unix.AF_INET, unix.SOCK_STREAM, unix.IPPROTO_SCTP, errSandboxForbidden, errSandboxForbidden},
		{unix.AF_INET, unix.SOCK_STREAM, linux_IPPROTO_MPTCP, errSandboxForbidden, errSandboxForbidden},
		{unix.AF_INET, unix.SOCK_SEQPACKET, 0, errSandboxForbidden, errSandboxForbidden},
		{unix.AF_INET, unix.SOCK_RAW, unix.IPPROTO_ICMP, errSandboxForbidden, errSandboxForbidden},
		{unix.AF_INET, unix.SOCK_STREAM, -1, errSandboxForbidden, errSandboxForbidden},
		{unix.AF_UNIX, unix.SOCK_STREAM, 0, nil, nil},
		{unix.AF_UNIX, unix.SOCK_DGRAM | flags, 0, nil, nil},
		{unix.AF_UNIX, unix.SOCK_SEQPACKET, 0, nil, nil},
		{unix.AF_UNIX, unix.SOCK_STREAM, 9, errSandboxForbidden, errSandboxForbidden},
		{unix.AF_UNSPEC, unix.SOCK_STREAM, 0, errSandboxForbidden, errSandboxForbidden},
		{12345, unix.SOCK_STREAM, 0, errSandboxForbidden, errSandboxForbidden},
	} {
		if err := sandbox_socket_check(some, c.family, c.typ, c.proto); err != c.want {
			t.Errorf("socket(%d, %d, %d): %v, want %v", c.family, c.typ, c.proto, err, c.want)
		}
		if err := sandbox_socket_check(none, c.family, c.typ, c.proto); err != c.wantNone {
			t.Errorf("socket(%d, %d, %d) without a Net entry: %v, want %v", c.family, c.typ, c.proto, err, c.wantNone)
		}
	}
}

// TestSandboxListenAddress checks that a listen that chooses a port, or that
// is at the address of every interface, needs the Net entry that a bind to
// its address needs.
func TestSandboxListenAddress(t *testing.T) {
	in4 := func(addr string, port int) unix.Sockaddr {
		return &unix.SockaddrInet4{Addr: netip.MustParseAddr(addr).As4(), Port: port}
	}
	in6 := func(addr string, port int) unix.Sockaddr {
		return &unix.SockaddrInet6{Addr: netip.MustParseAddr(addr).As16(), Port: port}
	}
	one, any4 := sandboxNetOf(t, "127.0.0.1", "0.0.0.0:80"), sandboxNetOf(t, "0.0.0.0")
	for _, c := range []struct {
		name string
		sb   *Sandbox
		addr unix.Sockaddr
		want error
	}{
		{"at an address", one, in4("192.0.2.1", 80), nil},
		{"at an address without a port", one, in4("192.0.2.1", 0), errSandboxDenied},
		{"at an allowed address without a port", one, in4("127.0.0.1", 0), nil},
		{"everywhere", one, in4("0.0.0.0", 80), nil},
		{"everywhere, at another port", one, in4("0.0.0.0", 81), errSandboxDenied},
		{"everywhere without a port", one, in4("0.0.0.0", 0), errSandboxDenied},
		{"everywhere, 6", any4, in6("::", 80), errSandboxDenied},
		{"everywhere without a port, 6", any4, in6("::", 0), errSandboxDenied},
		{"everywhere, 4 as 6", one, in6("::ffff:0.0.0.0", 81), errSandboxDenied},
		{"everywhere without a port, with an entry", any4, in4("0.0.0.0", 0), nil},
		{"everywhere, with an entry", any4, in4("0.0.0.0", 81), nil},
		{"unix", one, &unix.SockaddrUnix{Name: "s"}, nil},
	} {
		if err := sandbox_listen_check(c.sb, c.addr); err != c.want {
			t.Errorf("listen %s: %v, want %v", c.name, err, c.want)
		}
	}
}

// TestSandboxSocketKind checks that the kind of a socket is the one that the
// system tells, not that of the family that the socket object has.
func TestSandboxSocketKind(t *testing.T) {
	for _, c := range []struct {
		family, typ int
		want        sandbox_sock_kinds
	}{
		{unix.AF_INET, unix.SOCK_STREAM, sandbox_sock_tcp4},
		{unix.AF_INET, unix.SOCK_DGRAM, sandbox_sock_udp4},
		{unix.AF_INET6, unix.SOCK_STREAM, sandbox_sock_tcp6},
		{unix.AF_INET6, unix.SOCK_DGRAM, sandbox_sock_udp6},
		{unix.AF_UNIX, unix.SOCK_STREAM, sandbox_sock_unix},
		{unix.AF_UNIX, unix.SOCK_DGRAM, sandbox_sock_unix},
	} {
		fd, err := unix.Socket(c.family, c.typ, 0)
		if err != nil {
			t.Logf("socket(%d, %d): %v", c.family, c.typ, err) // no IPv6
			continue
		}
		for _, family := range []int{unix.AF_INET, unix.AF_INET6, unix.AF_UNIX} {
			if kind, err := sandbox_sock_kind_of(fd, unix.IPPROTO_IP, family); kind != c.want || err != nil {
				t.Errorf("socket(%d, %d) in an object of family %d: kind %d, %v; want %d", c.family, c.typ, family, kind, err, c.want)
			}
		}
		unix.Close(fd)
	}
}

// TestSandboxMessages checks the flags and the ancillary data of messages.
func TestSandboxMessages(t *testing.T) {
	for _, flags := range []int{0, unix.MSG_OOB, unix.MSG_DONTWAIT, unix.MSG_NOSIGNAL | unix.MSG_DONTROUTE} {
		if err := sandbox_send_check(flags); err != nil {
			t.Errorf("send with the flags %#x: %v", flags, err)
		}
	}
	for _, flags := range []int{0, unix.MSG_PEEK, unix.MSG_WAITALL, unix.MSG_DONTWAIT | unix.MSG_OOB} {
		if err := sandbox_recv_check(flags); err != nil {
			t.Errorf("recv with the flags %#x: %v", flags, err)
		}
	}
	const zerocopy = 0x4000000 // Linux's MSG_ZEROCOPY
	for _, flags := range []int{zerocopy, zerocopy | unix.MSG_DONTWAIT, 1 << 30, -1, unix.MSG_PEEK} {
		if err := sandbox_send_check(flags); err != errSandboxForbidden {
			t.Errorf("send with the flags %#x: %v", flags, err)
		}
	}
	for _, flags := range []int{zerocopy, 1 << 29, -1, unix.MSG_DONTROUTE} {
		if err := sandbox_recv_check(flags); err != errSandboxForbidden {
			t.Errorf("recv with the flags %#x: %v", flags, err)
		}
	}
	for _, c := range []struct {
		family, level, typ int
		want               error
	}{
		{unix.AF_UNIX, unix.SOL_SOCKET, unix.SCM_RIGHTS, nil},
		{unix.AF_INET, unix.SOL_SOCKET, unix.SCM_RIGHTS, errSandboxForbidden},
		{unix.AF_UNIX, unix.SOL_SOCKET, 2, errSandboxForbidden}, // Linux's SCM_CREDENTIALS
		{unix.AF_UNIX, unix.SOL_SOCKET, 3, errSandboxForbidden}, // darwin's SCM_CREDS
		{unix.AF_INET, unix.IPPROTO_IP, unix.IP_RETOPTS, errSandboxForbidden},
		{unix.AF_INET, unix.IPPROTO_IP, unix.IP_PKTINFO, errSandboxForbidden},
		{unix.AF_INET6, unix.IPPROTO_IPV6, unix.IPV6_RTHDR, errSandboxForbidden},
		{unix.AF_INET6, unix.IPPROTO_IPV6, unix.IPV6_PKTINFO, errSandboxForbidden},
	} {
		if err := sandbox_cmsg_check(c.family, c.level, c.typ); err != c.want {
			t.Errorf("ancillary data (%d, %d) on family %d: %v, want %v", c.level, c.typ, c.family, err, c.want)
		}
	}
}
