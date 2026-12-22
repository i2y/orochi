//go:build linux

// The order of the addresses of getaddrinfo: RFC 6724, section 6, with the
// tables of gai.conf(5), and the addresses of this host.

package vm

import (
	"math/bits"
	"net/netip"
	"slices"
	"strconv"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The scopes of addresses (RFC 6724, section 3.1; RFC 4291, section 2.7).
const (
	scopeLinkLocal = 2
	scopeSiteLocal = 5
	scopeGlobal    = 14
)

/* --- the addresses of this host ------------------------------------------------ */

// own_address is an address of an interface.
type own_address struct {
	addr       netip.Addr
	bits       int // the length of its prefix
	up         bool
	tunnel     bool
	deprecated bool // RFC 4862, section 5.5.4
	home       bool // RFC 6275: the home address of a mobile node
}

// own_addresses asks the kernel for the addresses of the interfaces
// (rtnetlink(7)). ok is false when it does not tell.
func own_addresses() (out []own_address, ok bool) {
	type link struct{ up, tunnel bool }
	links := map[uint32]link{}
	err := each_route_message(unix.RTM_GETLINK, unix.RTM_NEWLINK, func(m *syscall.NetlinkMessage) {
		if len(m.Data) < unix.SizeofIfInfomsg {
			return
		}
		info := (*unix.IfInfomsg)(unsafe.Pointer(&m.Data[0]))
		l := link{up: info.Flags&unix.IFF_UP != 0}
		switch info.Type {
		case unix.ARPHRD_TUNNEL, unix.ARPHRD_TUNNEL6, unix.ARPHRD_SIT:
			l.tunnel = true
		}
		links[uint32(info.Index)] = l
	})
	if err != nil {
		return nil, false
	}
	err = each_route_message(unix.RTM_GETADDR, unix.RTM_NEWADDR, func(m *syscall.NetlinkMessage) {
		if len(m.Data) < unix.SizeofIfAddrmsg {
			return
		}
		info := (*unix.IfAddrmsg)(unsafe.Pointer(&m.Data[0]))
		attrs, err := syscall.ParseNetlinkRouteAttr(m)
		if err != nil {
			return
		}
		flags := uint32(info.Flags)
		var addr, local netip.Addr
		for _, a := range attrs {
			switch a.Attr.Type {
			case unix.IFA_ADDRESS:
				addr, _ = netip.AddrFromSlice(a.Value)
			case unix.IFA_LOCAL:
				// The address of this end of a point-to-point link.
				local, _ = netip.AddrFromSlice(a.Value)
			case unix.IFA_FLAGS:
				if len(a.Value) >= 4 {
					flags = *(*uint32)(unsafe.Pointer(&a.Value[0]))
				}
			}
		}
		if local.IsValid() {
			addr = local
		}
		if addr.IsValid() {
			l := links[info.Index]
			out = append(out, own_address{
				addr: addr, bits: int(info.Prefixlen), up: l.up, tunnel: l.tunnel,
				deprecated: flags&unix.IFA_F_DEPRECATED != 0,
				home:       flags&unix.IFA_F_HOMEADDRESS != 0,
			})
		}
	})
	return out, err == nil
}

// each_route_message calls f for the messages of a type in the answer to a
// request.
func each_route_message(request int, want uint16, f func(m *syscall.NetlinkMessage)) error {
	data, err := syscall.NetlinkRIB(request, syscall.AF_UNSPEC)
	if err != nil {
		return err
	}
	msgs, err := syscall.ParseNetlinkMessage(data)
	if err != nil {
		return err
	}
	for i := range msgs {
		if msgs[i].Header.Type == want {
			f(&msgs[i])
		}
	}
	return nil
}

// configured_families reports of which families this host has an address,
// besides 127.0.0.1 and ::1, for AI_ADDRCONFIG (RFC 3493, section 6.1).
func configured_families() (v4, v6 bool) {
	own, ok := own_addresses()
	if !ok {
		return true, true
	}
	for _, o := range own {
		if !o.up {
			continue
		}
		if o.addr.Is4() {
			v4 = v4 || o.addr != netip.AddrFrom4([4]byte{127, 0, 0, 1})
		} else {
			v6 = v6 || o.addr != netip.IPv6Loopback()
		}
	}
	return v4, v6
}

/* --- the order ------------------------------------------------------------------- */

// sort_candidate is a destination address with what the rules compare.
type sort_candidate struct {
	target target_address
	dst    netip.Addr // of 16 bytes: IPv4-mapped for an IPv4 address
	src    netip.Addr // likewise; not valid when dst cannot be reached

	scope, srcScope int
	label, srcLabel int
	precedence      int
	own             *own_address // the interface address that is src
}

// sort_targets sorts addresses by RFC 6724, section 6. Those that the rules
// do not tell apart keep their order.
func (l *name_lookup) sort_targets(targets []target_address) []target_address {
	if len(targets) < 2 {
		return targets
	}
	policy := l.address_policy()
	list := make([]sort_candidate, len(targets))
	for i, t := range targets {
		if i%64 == 63 && l.stop.interrupted() {
			return targets
		}
		c := sort_candidate{target: t, dst: v4_mapped(t.addr)}
		c.scope = policy.scope(t.addr)
		c.label = value_for(policy.labels, c.dst, unmatchedLabel)
		c.precedence = value_for(policy.precedences, c.dst, unmatchedPrecedence)
		if src, ok := source_address(t); ok {
			c.src = v4_mapped(src)
			c.srcScope = policy.scope(src)
			c.srcLabel = value_for(policy.labels, c.src, unmatchedLabel)
		}
		list[i] = c
	}

	// What the kernel knows about the source addresses is needed only when
	// the first two rules do not decide.
	var own []own_address
	asked := false
	details := func(c *sort_candidate) *own_address {
		if !asked {
			own, _ = own_addresses()
			asked = true
		}
		if c.own == nil {
			c.own = &own_address{}
			for i := range own {
				if v4_mapped(own[i].addr) == c.src {
					c.own = &own[i]
					break
				}
			}
		}
		return c.own
	}
	merge_sort(list, func(a, b *sort_candidate) bool { return compare_candidates(a, b, details) <= 0 })
	out := make([]target_address, len(list))
	for i := range list {
		out[i] = list[i].target
	}
	return out
}

// merge_sort sorts a list by halves; a before b in the list stays there when
// in_order(a, b).
//
// The rules of RFC 6724 are not an order in the mathematical sense: rule 9
// compares only addresses of one family, so that a can be before b, b before
// c and c before a. The result then depends on the way of sorting, and this
// one gives what the C library gives for all lists that were compared.
func merge_sort(list []sort_candidate, in_order func(a, b *sort_candidate) bool) {
	if len(list) < 2 {
		return
	}
	half := len(list) / 2
	left, right := slices.Clone(list[:half]), list[half:]
	merge_sort(left, in_order)
	merge_sort(right, in_order)
	for i := 0; len(left) > 0; i++ {
		if len(right) == 0 || in_order(&left[0], &right[0]) {
			list[i], left = left[0], left[1:]
		} else {
			list[i], right = right[0], right[1:]
		}
	}
}

// What a table of gai.conf says about an address that no line of it matches.
const (
	unmatchedLabel      = 1 << 31
	unmatchedPrecedence = 40
)

// prefer returns -1 when only a has a property that an address should have,
// 1 when only b has it, and 0 otherwise.
func prefer(a, b bool) int {
	switch {
	case a && !b:
		return -1
	case b && !a:
		return 1
	}
	return 0
}

// compare_candidates is the rules of RFC 6724, section 6: negative when a is
// the better destination. details looks up what is known of a source
// address.
func compare_candidates(a, b *sort_candidate, details func(*sort_candidate) *own_address) int {
	// Rule 1: avoid unusable destinations.
	if c := prefer(a.src.IsValid(), b.src.IsValid()); c != 0 {
		return c
	}
	reachable := a.src.IsValid()
	if reachable {
		// Rule 2: prefer matching scope.
		if c := prefer(a.scope == a.srcScope, b.scope == b.srcScope); c != 0 {
			return c
		}
		// Rule 3: avoid deprecated addresses.
		ownA, ownB := details(a), details(b)
		if c := prefer(!ownA.deprecated, !ownB.deprecated); c != 0 {
			return c
		}
		// Rule 4: prefer home addresses.
		if c := prefer(ownA.home, ownB.home); c != 0 {
			return c
		}
		// Rule 5: prefer matching label.
		if c := prefer(a.label == a.srcLabel, b.label == b.srcLabel); c != 0 {
			return c
		}
	}
	// Rule 6: prefer higher precedence.
	if a.precedence != b.precedence {
		return b.precedence - a.precedence
	}
	if reachable {
		// Rule 7: prefer native transport.
		if c := prefer(!details(a).tunnel, !details(b).tunnel); c != 0 {
			return c
		}
	}
	// Rule 8: prefer smaller scope.
	if a.scope != b.scope {
		return a.scope - b.scope
	}
	// Rule 9: use longest matching prefix, for addresses of one family.
	if reachable && a.target.addr.Is4() == b.target.addr.Is4() {
		if c := common_prefix(b, details) - common_prefix(a, details); c != 0 {
			return c
		}
	}
	// Rule 10: leave the order unchanged.
	return 0
}

// common_prefix is CommonPrefixLen of RFC 6724, section 2.2, for the source
// and the destination of c.
//
// Two things differ from the RFC, as programs observe them of the C library:
// the bits after the prefix of the source address count too, and for IPv4 the
// length is 0 unless both addresses are in the same subnet.
func common_prefix(c *sort_candidate, details func(*sort_candidate) *own_address) int {
	src, dst := c.src.As16(), c.dst.As16()
	n := 0
	for i := range src {
		if x := src[i] ^ dst[i]; x != 0 {
			n = i*8 + bits.LeadingZeros8(x)
			break
		}
		n = i*8 + 8
	}
	if c.target.addr.Is4() {
		n -= 96
		if n < details(c).bits {
			return 0
		}
	}
	return n
}

// scope is the scope of an address (RFC 6724, sections 3.1 and 3.2).
func (p *address_policy) scope(a netip.Addr) int {
	if a.Is4() {
		return value_for(p.scopes, v4_mapped(a), scopeGlobal)
	}
	b := a.As16()
	switch {
	case a.IsMulticast():
		return int(b[1] & 0x0f)
	case a.IsLoopback(), a.IsLinkLocalUnicast():
		return scopeLinkLocal
	case b[0] == 0xfe && b[1]&0xc0 == 0xc0:
		return scopeSiteLocal
	}
	return scopeGlobal
}

// prefix_matches reports whether an address of 16 bytes has a prefix.
func prefix_matches(p netip.Prefix, a netip.Addr) bool {
	want, have := p.Addr().As16(), a.As16()
	n := p.Bits()
	for i := 0; i < n/8; i++ {
		if want[i] != have[i] {
			return false
		}
	}
	if n%8 == 0 {
		return true
	}
	return (want[n/8]^have[n/8])>>(8-n%8) == 0
}

// source_address is the address that the kernel chooses for sending to t
// (RFC 6724, section 5): that of a UDP socket connected to it, which sends
// nothing. ok is false when t cannot be reached.
func source_address(t target_address) (netip.Addr, bool) {
	family := unix.AF_INET6
	if t.addr.Is4() {
		family = unix.AF_INET
	}
	fd, err := unix.Socket(family, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, unix.IPPROTO_UDP)
	if err != nil {
		return netip.Addr{}, false
	}
	defer unix.Close(fd)
	const anyPort = 9
	if unix.Connect(fd, unix_sockaddr(t.addr, t.scope, anyPort)) != nil {
		return netip.Addr{}, false
	}
	sa, err := unix.Getsockname(fd)
	if err != nil {
		return netip.Addr{}, false
	}
	switch sa := sa.(type) {
	case *unix.SockaddrInet4:
		return netip.AddrFrom4(sa.Addr), true
	case *unix.SockaddrInet6:
		return netip.AddrFrom16(sa.Addr), true
	}
	return netip.Addr{}, false
}

// unix_sockaddr is the socket address of an address, a scope and a port. The
// zone of the address, when it has one, is the number of its scope.
func unix_sockaddr(a netip.Addr, scope uint32, port uint16) unix.Sockaddr {
	if a.Is4() {
		return &unix.SockaddrInet4{Port: int(port), Addr: a.As4()}
	}
	if zone, err := strconv.ParseUint(a.Zone(), 10, 32); err == nil {
		scope = uint32(zone)
	}
	return &unix.SockaddrInet6{Port: int(port), ZoneId: scope, Addr: a.As16()}
}
