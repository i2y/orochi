// The network part of the sandbox (sandbox.go): the hosts that Python
// code may reach.
//
// An entry of Net is a host name ("example.com", "*.example.com" for its
// subdomains), an address ("192.0.2.1", "2001:db8::1") or a network in
// CIDR form ("10.0.0.0/8", "fd00::/8"), each optionally with a port
// ("example.com:443", "192.0.2.1:80", "[2001:db8::1]:443",
// "10.0.0.0/8:22", "[fd00::/8]:22"). A port restricts the entry to it.
//
// socket's methods that take an INET or INET6 address (connect, connect_ex,
// bind, sendto and sendmsg; the conversion getsockaddrarg) need an entry
// that matches the address and port. A host name given to them, or to
// getaddrinfo, gethostbyname and gethostbyname_ex, must match a name entry
// before it is resolved, since the resolution itself reaches the network;
// the addresses an allowed name resolves to are then allowed for the ports
// of the entries that the name matched, when they are global
// (sandboxGlobal): an address of the loopback interface, of a private or
// link-local network or of another special range needs an address entry, so
// that a name, through DNS rebinding for example, cannot lead the code to a
// local service. (The orochi command, whose user writes the names of services,
// lets some names lead to private networks: sandboxLocal.) Numeric hosts need
// no resolution. gethostbyaddr and
// getnameinfo, which look names up, need the address to be allowed. bind to
// port 0 needs an entry without a port.

package vm

import (
	"fmt"
	"net/netip"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

// sandboxNetRule is an entry of Net.
type sandboxNetRule struct {
	// host is a host name in lower case without a trailing dot; wild is
	// set for "*.suffix", whose host is ".suffix".
	host string
	wild bool
	// prefix is the address or network of an address entry (valid).
	prefix netip.Prefix
	// port is the entry's port, or 0 for any.
	port int
}

// sandboxNet is the network part of a sandbox.
type sandboxNet struct {
	rules []sandboxNetRule

	// private is SandboxConfig.PrivateNames.
	private bool

	// mu guards learned: the addresses that allowed names resolved to,
	// with the ports of the entries that allowed them (0: any).
	mu      sync.Mutex
	learned map[netip.Addr]map[int]bool
}

func (n *sandboxNet) init(entries []string) error {
	for _, s := range entries {
		r, err := parseSandboxNetRule(s)
		if err != nil {
			return sandboxEntryError("Net", s, err)
		}
		n.rules = append(n.rules, r)
	}
	n.learned = map[netip.Addr]map[int]bool{}
	return nil
}

// parseSandboxNetRule parses an entry of Net.
func parseSandboxNetRule(s string) (sandboxNetRule, error) {
	var r sandboxNetRule
	if s == "" {
		return r, fmt.Errorf("empty entry")
	}
	parsePort := func(p string) (int, error) {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return 0, fmt.Errorf("bad port %q", p)
		}
		return n, nil
	}
	host, port := s, ""
	if strings.HasPrefix(s, "[") {
		end := strings.IndexByte(s, ']')
		if end < 0 {
			return r, fmt.Errorf("missing ']'")
		}
		host = s[1:end]
		rest := s[end+1:]
		if rest != "" {
			if !strings.HasPrefix(rest, ":") {
				return r, fmt.Errorf("bad text after ']'")
			}
			port = rest[1:]
		}
		if !strings.Contains(host, ":") {
			return r, fmt.Errorf("brackets around %q, which is not an IPv6 address", host)
		}
	} else if slash := strings.IndexByte(s, '/'); slash >= 0 {
		// cidr or cidr:port
		bits := s[slash+1:]
		if colon := strings.IndexByte(bits, ':'); colon >= 0 {
			host, port = s[:slash+1+colon], bits[colon+1:]
		}
	} else if _, err := netip.ParseAddr(s); err == nil {
		host = s
	} else if colon := strings.LastIndexByte(s, ':'); colon >= 0 {
		host, port = s[:colon], s[colon+1:]
		if strings.Contains(host, ":") {
			return r, fmt.Errorf("an IPv6 address with a port must be in brackets")
		}
	}
	if port != "" {
		p, err := parsePort(port)
		if err != nil {
			return r, err
		}
		r.port = p
	}
	if strings.Contains(host, "/") {
		prefix, err := netip.ParsePrefix(host)
		if err != nil {
			return r, err
		}
		r.prefix = prefix.Masked()
		if r.prefix.Addr().Is4In6() {
			r.prefix = netip.PrefixFrom(r.prefix.Addr().Unmap(), r.prefix.Bits()-96).Masked()
		}
		return r, nil
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		addr = addr.WithZone("").Unmap()
		r.prefix = netip.PrefixFrom(addr, addr.BitLen())
		return r, nil
	}
	name := strings.ToLower(strings.TrimSuffix(host, "."))
	if strings.HasPrefix(name, "*.") {
		r.wild = true
		name = name[1:]
	}
	if name == "" || name == "." || strings.ContainsAny(name, "*/[] \t\x00") {
		return r, fmt.Errorf("bad host %q", host)
	}
	r.host = name
	return r, nil
}

// matchName reports whether the rule's host matches name (in lower case,
// without a trailing dot).
func (r *sandboxNetRule) matchName(name string) bool {
	if r.host == "" {
		return false
	}
	if strings.ContainsAny(name, ":%") {
		// An IPv6 address whose zone ends as the entry does: a resolver may
		// take it although netip.ParseAddr does not.
		return false
	}
	if r.wild {
		return strings.HasSuffix(name, r.host) && len(name) > len(r.host)
	}
	return name == r.host
}

// sandboxHostName returns the form of a host name that the rules match.
func sandboxHostName(name string) string {
	return strings.ToLower(strings.TrimSuffix(name, "."))
}

// sandboxAddr returns the address that the rules match: without its zone,
// an IPv4-mapped IPv6 address as IPv4.
func sandboxAddr(addr netip.Addr) netip.Addr {
	return addr.WithZone("").Unmap()
}

// The networks that are not globally reachable, as Lib/ipaddress.py lists
// them from IANA's special-purpose address registries: _private_networks
// and _private_networks_exceptions of _IPv4Constants and _IPv6Constants,
// and _public_network, the shared address space of IPv4, which is neither
// private nor global.
var (
	sandboxPrivate4 = sandboxPrefixes(
		"0.0.0.0/8", "10.0.0.0/8", "127.0.0.0/8", "169.254.0.0/16",
		"172.16.0.0/12", "192.0.0.0/24", "192.0.0.170/31", "192.0.2.0/24",
		"192.168.0.0/16", "198.18.0.0/15", "198.51.100.0/24",
		"203.0.113.0/24", "240.0.0.0/4", "255.255.255.255/32")
	sandboxPrivate4Exceptions = sandboxPrefixes("192.0.0.9/32", "192.0.0.10/32")
	sandboxShared4            = netip.MustParsePrefix("100.64.0.0/10")
	sandboxPrivate6           = sandboxPrefixes(
		"::1/128", "::/128", "::ffff:0:0/96", "64:ff9b:1::/48", "100::/64",
		"2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20", "fc00::/7",
		"fe80::/10")
	sandboxPrivate6Exceptions = sandboxPrefixes(
		"2001:1::1/128", "2001:1::2/128", "2001:3::/32", "2001:4:112::/48",
		"2001:20::/28", "2001:30::/28")
)

func sandboxPrefixes(s ...string) []netip.Prefix {
	p := make([]netip.Prefix, len(s))
	for i, s := range s {
		p[i] = netip.MustParsePrefix(s)
	}
	return p
}

// sandboxGlobal reports whether a name may lead to addr: whether addr is a
// global unicast address, one whose ipaddress object has is_global true
// and is_multicast false. An IPv4-mapped IPv6 address is its IPv4 address,
// as ipaddress takes it. The others need an address entry: the loopback
// interface, the private and link-local networks (where the metadata
// service of a cloud answers, at 169.254.169.254), the shared address
// space, the reserved ranges and the multicast groups.
func sandboxGlobal(addr netip.Addr) bool {
	addr = sandboxAddr(addr)
	if !addr.IsValid() || addr.IsMulticast() {
		return false
	}
	private, exceptions := sandboxPrivate6, sandboxPrivate6Exceptions
	if addr.Is4() {
		if sandboxShared4.Contains(addr) {
			return false
		}
		private, exceptions = sandboxPrivate4, sandboxPrivate4Exceptions
	}
	in := func(nets []netip.Prefix) bool {
		for _, p := range nets {
			if p.Contains(addr) {
				return true
			}
		}
		return false
	}
	return !in(private) || in(exceptions)
}

// The networks of the services that a cloud gives its machines by IPv6, in the
// range of the unique local addresses: credentials (the metadata services of
// AWS and Google Cloud, the pod identities of EKS), names and the time.
var sandboxCloud6 = sandboxPrefixes("fd00:ec2::/32", "fd20:ce::/32")

// sandboxLocal reports whether r, an entry that a name matches, may lead to
// addr, an address that is not global, where SandboxConfig.PrivateNames holds:
// an address of a private network (RFC 1918 and RFC 4193), as "db:5432" has in
// a network of containers, and one of the loopback interface for "localhost".
//
// The entry is a name in full, with a port: whoever controls the names below a
// wildcard, and there are such names for sale below some domains, could give
// one the address of any local service. The link-local networks, where the
// services of a cloud give out credentials, and the other special networks
// always need an entry of their own.
func (r *sandboxNetRule) sandboxLocal(addr netip.Addr) bool {
	if r.host == "" || r.wild || r.port == 0 {
		return false
	}
	addr = sandboxAddr(addr)
	if addr.IsLoopback() {
		return r.host == "localhost"
	}
	for _, p := range sandboxCloud6 {
		if p.Contains(addr) {
			return false
		}
	}
	return addr.IsPrivate()
}

// leads reports whether r, an entry that a name matches, allows the address addr
// of the name.
func (n *sandboxNet) leads(r *sandboxNetRule, addr netip.Addr) bool {
	return sandboxGlobal(addr) || n.private && r.sandboxLocal(addr)
}

// HasNet reports whether the sandbox has a Net entry.
func (sb *Sandbox) HasNet() bool { return len(sb.net.rules) > 0 }

// sandboxNoteName is what a refusal tells of the lookup of a name for port, an
// argument of getaddrinfo: the entry that would allow it.
func sandboxNoteName(name, port string) string {
	n, _ := strconv.Atoi(port)
	return sandboxHostPort(name, n)
}

// sandboxHostPort is the entry for name and port, or for any port when port is
// none that an entry can have.
func sandboxHostPort(name string, port int) string {
	if port > 0 && port <= 65535 {
		return sandboxHostName(name) + ":" + strconv.Itoa(port)
	}
	return sandboxHostName(name)
}

// noteAddr tells of the refusal of addr at port (SandboxConfig.Refused).
func (sb *Sandbox) noteAddr(addr netip.Addr, port int) {
	if sb.refused == nil {
		return
	}
	addr = sandboxAddr(addr)
	if port == 0 {
		sb.note(SandboxRefusedNet, addr.String())
		return
	}
	sb.note(SandboxRefusedNet, netip.AddrPortFrom(addr, uint16(port)).String())
}

// AllowsAddr reports whether the sandbox allows reaching addr at port
// (bind and connect). port 0 (bind to any port) needs an entry without a
// port.
func (sb *Sandbox) AllowsAddr(addr netip.Addr, port int) bool {
	n := &sb.net
	addr = sandboxAddr(addr)
	for i := range n.rules {
		r := &n.rules[i]
		if r.prefix.IsValid() && r.prefix.Contains(addr) && (r.port == 0 || r.port == port) {
			return true
		}
	}
	n.mu.Lock()
	ports := n.learned[addr]
	ok := ports[0] || (port != 0 && ports[port])
	n.mu.Unlock()
	return ok
}

// AllowsAddrLookup reports whether the sandbox allows looking up the name
// of addr (gethostbyaddr, getnameinfo): an entry that allows the address
// at some port.
func (sb *Sandbox) AllowsAddrLookup(addr netip.Addr) bool {
	n := &sb.net
	addr = sandboxAddr(addr)
	for i := range n.rules {
		r := &n.rules[i]
		if r.prefix.IsValid() && r.prefix.Contains(addr) {
			return true
		}
	}
	n.mu.Lock()
	ok := len(n.learned[addr]) > 0
	n.mu.Unlock()
	return ok
}

// sandboxZone reports whether zone, of an IPv6 address, can be the name or
// the number of an interface: up to 15 characters (IFNAMSIZ), and on darwin
// none is a dot. The resolver could take an address with another zone for a
// host name, and ask the network for it.
func sandboxZone(zone string) bool {
	return len(zone) < 16 && !strings.ContainsFunc(zone, func(r rune) bool {
		switch {
		case '0' <= r && r <= '9', 'a' <= r && r <= 'z', 'A' <= r && r <= 'Z', r == '_', r == '-':
			return false
		case r == '.':
			return runtime.GOOS == "darwin"
		}
		return true
	})
}

// AllowsName reports whether the sandbox allows resolving the host name
// name: a name entry that matches it. A numeric host needs no resolution.
func (sb *Sandbox) AllowsName(name string) bool {
	if addr, err := netip.ParseAddr(name); err == nil {
		return sandboxZone(addr.Zone())
	}
	if strings.IndexByte(name, 0) >= 0 {
		return false // a C string ends there: another name
	}
	name = sandboxHostName(name)
	for i := range sb.net.rules {
		if sb.net.rules[i].matchName(name) {
			return true
		}
	}
	return false
}

// Learn records that the allowed name resolved to addrs: those that are
// global (sandboxGlobal), and with SandboxConfig.PrivateNames those that an
// entry may lead to all the same (sandboxLocal), are allowed for the ports of
// the entries that match name.
func (sb *Sandbox) Learn(name string, addrs []netip.Addr) {
	if _, err := netip.ParseAddr(name); err == nil {
		return
	}
	name = sandboxHostName(name)
	var rules []*sandboxNetRule
	for i := range sb.net.rules {
		if r := &sb.net.rules[i]; r.matchName(name) {
			rules = append(rules, r)
		}
	}
	if len(rules) == 0 {
		return
	}
	n := &sb.net
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, a := range addrs {
		a = sandboxAddr(a)
		for _, r := range rules {
			if !n.leads(r, a) {
				continue
			}
			m := n.learned[a]
			if m == nil {
				m = map[int]bool{}
				n.learned[a] = m
			}
			m[r.port] = true
		}
	}
}
