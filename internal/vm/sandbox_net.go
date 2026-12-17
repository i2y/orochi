// The network part of the sandbox (sandbox.go): the hosts that Python
// code may reach.
//
// An entry of Net is a host name ("example.com", "*.example.com" for its
// subdomains), an address ("192.0.2.1", "2001:db8::1") or a network in
// CIDR form ("10.0.0.0/8", "fd00::/8"), each optionally with a port
// ("example.com:443", "192.0.2.1:80", "[2001:db8::1]:443",
// "10.0.0.0/8:22", "[fd00::/8]:22"). A port restricts the entry to it.
//
// socket's methods that take an INET or INET6 address (connect,
// connect_ex, bind, sendto and sendmsg; the conversion getsockaddrarg) need
// an entry that matches the address and port. A host name given to them,
// or to getaddrinfo, gethostbyname and gethostbyname_ex, must match a name
// entry before it is resolved, since the resolution itself reaches the
// network; the addresses an allowed name resolves to are then allowed for
// the ports of the entries that the name matched. Numeric hosts need no
// resolution. gethostbyaddr and getnameinfo, which look names up, need the
// address to be allowed. bind to port 0 needs an entry without a port.

package vm

import (
	"fmt"
	"net/netip"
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

// AllowsName reports whether the sandbox allows resolving the host name
// name: a name entry that matches it. A numeric host needs no resolution.
func (sb *Sandbox) AllowsName(name string) bool {
	if _, err := netip.ParseAddr(name); err == nil {
		return true
	}
	name = sandboxHostName(name)
	for i := range sb.net.rules {
		if sb.net.rules[i].matchName(name) {
			return true
		}
	}
	return false
}

// Learn records that the allowed name resolved to addrs: they are allowed
// for the ports of the entries that match name.
func (sb *Sandbox) Learn(name string, addrs []netip.Addr) {
	if _, err := netip.ParseAddr(name); err == nil {
		return
	}
	name = sandboxHostName(name)
	var ports []int
	for i := range sb.net.rules {
		r := &sb.net.rules[i]
		if r.matchName(name) {
			ports = append(ports, r.port)
		}
	}
	if len(ports) == 0 {
		return
	}
	n := &sb.net
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, a := range addrs {
		a = sandboxAddr(a)
		m := n.learned[a]
		if m == nil {
			m = map[int]bool{}
			n.learned[a] = m
		}
		for _, p := range ports {
			m[p] = true
		}
	}
}
