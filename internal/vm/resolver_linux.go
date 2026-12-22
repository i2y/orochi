//go:build linux

// Name resolution on linux: getaddrinfo, getnameinfo, gethostbyname and
// gethostbyaddr of the C library, in Go.
//
// orochi: a pure-Go program on linux has no C library. This is an
// implementation of its own, written from the documents and from what
// programs observe: POSIX.1-2024 and RFC 3493 (the functions), RFC 4007 and
// RFC 5952 (scoped addresses and their text), the manual pages
// getaddrinfo(3), getnameinfo(3), gethostbyname(3), gai_strerror(3),
// hosts(5), services(5), host.conf(5), nsswitch.conf(5), resolv.conf(5) and
// gai.conf(5). Go's package net has a resolver too, but it reports neither
// canonical names nor aliases, does not tell a name that does not exist from
// one without addresses, and consults the files in its own order.
//
// The parts: this file has the functions that the socket module calls;
// resolver_config_linux.go reads the files, resolver_dns_linux.go asks DNS
// servers, resolver_order_linux.go sorts addresses.

package vm

import (
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"golang.org/x/sys/unix"
)

// resolver is where name resolution finds its files, and what a process
// remembers between two lookups. Tests make their own.
type resolver struct {
	nsswitchPath                         string
	hostsPath                            string
	hostConfPath                         string
	resolvPath                           string
	gaiPath                              string
	servicesPath                         string
	protocolsPath, passwdPath, groupPath string
	dnsPort                              uint16

	// getenv looks up a variable of the environment.
	//
	// orochi: this is the environment of the process, as it is not known
	// here whether the interpreter that asks has one of its own, and the
	// lookup runs without the GIL.
	getenv   func(string) (string, bool)
	hostname func() (string, error)

	// rotation counts the lookups that start at the next server ("options
	// rotate" of resolv.conf(5)).
	rotation atomic.Uint32

	mu sync.Mutex // guards what follows
	// multi is the option of host.conf(5), which a process reads once.
	multiKnown, multi bool
	// policy is what gai.conf(5) says, and policyFile the file it is from.
	policy     *address_policy
	policyFile file_identity
	// fixedDNS is a resolv.conf(5) that says not to read it again.
	fixedDNS *dns_config
	// domain is the domain of this host, for NI_NOFQDN.
	domainKnown bool
	domain      string
	// sources is what nsswitch.conf(5) says about the databases that were
	// looked up, and sourcesFile the file it is from (sources_of).
	sources     map[string][]name_source
	sourcesFile file_identity
}

// system_resolver uses the files of the system.
var system_resolver = &resolver{
	nsswitchPath:  "/etc/nsswitch.conf",
	hostsPath:     "/etc/hosts",
	hostConfPath:  "/etc/host.conf",
	resolvPath:    "/etc/resolv.conf",
	gaiPath:       "/etc/gai.conf",
	servicesPath:  "/etc/services",
	protocolsPath: "/etc/protocols",
	passwdPath:    "/etc/passwd",
	groupPath:     "/etc/group",
	dnsPort:       53,
	getenv:        os.LookupEnv,
	hostname:      os.Hostname,
}

// name_lookup is one call of a function of name resolution. It runs without
// the GIL, so it uses nothing of the interpreter but ts.errno and what tells
// that the interpreter is being stopped.
type name_lookup struct {
	r  *resolver
	ts *ThreadState
	// stop is the interruption of the lookup by a cancellation. A signal
	// does not interrupt a lookup: its Python handler runs afterwards.
	stop eintr
}

func (r *resolver) begin(ts *ThreadState) *name_lookup {
	l := &name_lookup{r: r, ts: ts}
	l.stop.cancel, l.stop.stage, l.stop.pre = cancel_wait(ts)
	return l
}

// host_entry is what a source of names knows about a host.
type host_entry struct {
	name    string // the canonical name
	aliases []string
	addrs   []netip.Addr
}

// service_status is how a source of names answered (nsswitch.conf(5)).
type service_status int

const (
	statusSuccess service_status = iota
	statusNotFound
	statusUnavailable
	statusTryAgain
	numServiceStatus
)

// lookup_result is the answer of a source of names. When status is not
// statusSuccess, eai and herr are the error for getaddrinfo and for
// gethostbyname. herr is 0 for a source that does not tell one.
type lookup_result struct {
	status      service_status
	eai, herr   int
	interrupted bool
	host        host_entry
}

// lookup_failure is a failed lookup; the error for gethostbyname follows
// from the one for getaddrinfo.
func lookup_failure(status service_status, eai int) lookup_result {
	herr := NO_RECOVERY
	switch eai {
	case EAI_NONAME:
		herr = HOST_NOT_FOUND
	case EAI_AGAIN:
		herr = TRY_AGAIN
	case EAI_NODATA:
		herr = NO_DATA
	case EAI_SYSTEM:
		herr = NETDB_INTERNAL
	}
	return lookup_result{status: status, eai: eai, herr: herr}
}

// lookup_interrupted is the end of a lookup that the interpreter stops: the
// caller raises what stops it instead of the error.
func lookup_interrupted() lookup_result {
	res := lookup_failure(statusUnavailable, EAI_AGAIN)
	res.interrupted = true
	return res
}

// NETDB_INTERNAL is the h_errno for an error that errno describes.
const NETDB_INTERNAL = -1

/* --- the functions of the C library ------------------------------------- */

func libc_getaddrinfo(ts *ThreadState, node, service cstring, hints *addrinfo) ([]addrinfo, int) {
	return system_resolver.begin(ts).getaddrinfo(node, service, hints)
}

func libc_getnameinfo(ts *ThreadState, addr *sock_addr_t, addrlen socklen_t, hostlen, servlen, flags int) (string, string, int) {
	return system_resolver.begin(ts).getnameinfo(addr, addrlen, hostlen, servlen, flags)
}

func libc_gethostbyname(ts *ThreadState, name string) (hostent, int) {
	return system_resolver.begin(ts).gethostbyname(name)
}

func libc_gethostbyaddr(ts *ThreadState, addr []byte, family int) (hostent, int) {
	return system_resolver.begin(ts).gethostbyaddr(addr, family)
}

// gai_strerror returns the message for an error of getaddrinfo and
// getnameinfo.
func gai_strerror(error int) string {
	switch error {
	case 0:
		return "Success"
	case EAI_BADFLAGS:
		return "Bad value for ai_flags"
	case EAI_NONAME:
		return "Name or service not known"
	case EAI_AGAIN:
		return "Temporary failure in name resolution"
	case EAI_FAIL:
		return "Non-recoverable failure in name resolution"
	case EAI_NODATA:
		return "No address associated with hostname"
	case EAI_FAMILY:
		return "ai_family not supported"
	case EAI_SOCKTYPE:
		return "ai_socktype not supported"
	case EAI_SERVICE:
		return "Servname not supported for ai_socktype"
	case EAI_ADDRFAMILY:
		return "Address family for hostname not supported"
	case EAI_MEMORY:
		return "Memory allocation failure"
	case EAI_SYSTEM:
		return "System error"
	case EAI_OVERFLOW:
		return "Result too large for supplied buffer"
	case EAI_INPROGRESS:
		return "Processing request in progress"
	case EAI_CANCELED:
		return "Request canceled"
	case EAI_NOTCANCELED:
		return "Request not canceled"
	case EAI_ALLDONE:
		return "All requests done"
	case EAI_INTR:
		return "Interrupted by a signal"
	case EAI_IDN_ENCODE:
		return "Parameter string not correctly encoded"
	}
	return "Unknown error"
}

// hstrerror returns the message for an h_errno.
func hstrerror(h_error int) string {
	switch {
	case h_error < 0:
		return "Resolver internal error"
	case h_error == 0:
		return "Resolver Error 0 (no error)"
	case h_error == HOST_NOT_FOUND:
		return "Unknown host"
	case h_error == TRY_AGAIN:
		return "Host name lookup failure"
	case h_error == NO_RECOVERY:
		return "Unknown server error"
	case h_error == NO_DATA:
		return "No address associated with name"
	}
	return "Unknown resolver error"
}

/* --- numeric addresses --------------------------------------------------- */

// v4_mapped is the IPv4-mapped IPv6 address of an IPv4 address (RFC 4291,
// section 2.5.5.2).
func v4_mapped(a netip.Addr) netip.Addr { return netip.AddrFrom16(a.As16()) }

// parse_strict_address parses the text of an address as inet_pton(3) does:
// four decimal numbers for IPv4, no zone for IPv6.
func parse_strict_address(s string) (netip.Addr, bool) {
	if strings.IndexByte(s, '%') >= 0 {
		return netip.Addr{}, false
	}
	a, err := netip.ParseAddr(s)
	return a, err == nil
}

// address_text is the text of an address (RFC 5952). An IPv6 address that
// embeds an IPv4 address ends in its dotted form (section 5): the
// IPv4-mapped ones, and those with 96 zero bits in front of an IPv4 address
// that does not start with 0.0, so that ::1 stays as it is.
func address_text(a netip.Addr) string {
	a = a.WithZone("")
	if a.Is6() && !a.Is4In6() {
		b := a.As16()
		if [12]byte(b[:12]) == ([12]byte{}) && (b[12] != 0 || b[13] != 0) {
			return "::" + netip.AddrFrom4([4]byte(b[12:])).String()
		}
	}
	return a.String()
}

// literal_kind says what the text of a node is.
type literal_kind int

const (
	notLiteral   literal_kind = iota
	literal                   // an address
	badlyScoped               // an IPv6 address with a scope that is not valid
	numScopeBits = 32
)

// parse_literal parses a node that is a numeric address: the numbers and
// dots of inet_aton(3) (RFC 3493, section 6.1, POSIX inet_addr), or an IPv6
// address with an optional scope (RFC 4007, section 11).
func (l *name_lookup) parse_literal(s string) (a netip.Addr, scope uint32, kind literal_kind) {
	var b [4]byte
	if libc_inet_aton(s, &b) == 1 {
		return netip.AddrFrom4(b), 0, literal
	}
	text, zone, scoped := strings.Cut(s, "%")
	a, ok := parse_strict_address(text)
	if !ok || !a.Is6() {
		return netip.Addr{}, 0, notLiteral
	}
	if !scoped {
		return a, 0, literal
	}
	if scope, ok = l.parse_scope(a, zone); !ok {
		return a, 0, badlyScoped
	}
	return a, scope, literal
}

// interface_scoped reports whether the zones of the scope of an address are
// interfaces, so that a zone can have the name of one: the link-local
// addresses, and the multicast addresses for an interface or a link
// (RFC 4007, sections 5 and 6).
func interface_scoped(a netip.Addr) bool {
	return a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsInterfaceLocalMulticast()
}

// parse_scope returns the sin6_scope_id for a zone in the text of an
// address: the name of an interface or a decimal number.
func (l *name_lookup) parse_scope(a netip.Addr, zone string) (uint32, bool) {
	if interface_scoped(a) && zone != "" {
		errno := l.ts.errno
		index := libc_if_nametoindex(l.ts, zone)
		l.ts.errno = errno
		if index != 0 {
			return index, true
		}
	}
	if !all_digits(zone) {
		return 0, false
	}
	n, err := strconv.ParseUint(zone, 10, numScopeBits)
	return uint32(n), err == nil
}

// all_digits reports whether s is decimal digits, at least one.
func all_digits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

// looks_numeric reports whether name can only be an address that is not
// valid, for a lookup of an IPv4 address without its canonical name: digits
// and dots that do not end in a dot, or a colon in what starts as an IPv6
// address does. gethostbyname(3) does not look up such a name, and
// getaddrinfo answers for it in the same way. Other lookups do look it up.
func looks_numeric(name string) bool {
	if name == "" {
		return false
	}
	c := name[0]
	digit := c >= '0' && c <= '9'
	if digit && strings.Trim(name, "0123456789.") == "" && !strings.HasSuffix(name, ".") {
		return true
	}
	hex := digit || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F'
	return (hex || c == ':') && strings.IndexByte(name, ':') >= 0
}

/* --- getaddrinfo ---------------------------------------------------------- */

// knownAddrinfoFlags are the flags that getaddrinfo accepts.
const knownAddrinfoFlags = AI_PASSIVE | AI_CANONNAME | AI_NUMERICHOST | AI_V4MAPPED | AI_ALL |
	AI_ADDRCONFIG | AI_IDN | AI_CANONIDN | DEPRECATED_AI_IDN | AI_NUMERICSERV

// target_address is an address that getaddrinfo found, before the sockets
// for it are known.
type target_address struct {
	addr  netip.Addr
	scope uint32
}

func (l *name_lookup) getaddrinfo(node, service cstring, hints *addrinfo) ([]addrinfo, int) {
	var h addrinfo
	if hints != nil {
		h = *hints
	}
	flags, family := h.ai_flags, h.ai_family
	if !node.isNULL() && c_string(node.s) == "*" {
		node = cstring{} // observed: the same as no node
	}
	if node.isNULL() && service.isNULL() {
		return nil, EAI_NONAME
	}
	if flags&^knownAddrinfoFlags != 0 || flags&AI_CANONNAME != 0 && node.isNULL() {
		return nil, EAI_BADFLAGS
	}
	if family != unix.AF_UNSPEC && family != unix.AF_INET && family != unix.AF_INET6 {
		return nil, EAI_FAMILY
	}
	if flags&AI_ADDRCONFIG != 0 {
		// Only addresses of a family that this host has an address of. When
		// it has none at all, any family will do.
		v4, v6 := configured_families()
		switch {
		case family == unix.AF_INET && !v4, family == unix.AF_INET6 && !v6:
			return nil, EAI_NONAME
		case family == unix.AF_UNSPEC && v4 && !v6:
			family = unix.AF_INET
		case family == unix.AF_UNSPEC && v6 && !v4:
			family = unix.AF_INET6
		}
	}
	sockets, eai := l.sockets_for(service, flags, h.ai_socktype, h.ai_protocol)
	if eai != 0 {
		return nil, eai
	}

	var targets []target_address
	canonical := cstring{}
	if node.isNULL() {
		targets = null_node_addresses(family, flags)
	} else {
		var name string
		targets, name, eai = l.node_addresses(c_string(node.s), family, flags)
		if eai != 0 {
			return nil, eai
		}
		if flags&AI_CANONNAME != 0 {
			canonical = cstr(name)
		}
	}
	targets = l.sort_targets(targets)

	out := make([]addrinfo, 0, len(targets)*len(sockets))
	for _, t := range targets {
		for _, s := range sockets {
			sa, salen, fam := t.sockaddr(s.port)
			out = append(out, addrinfo{
				ai_flags:    flags,
				ai_family:   fam,
				ai_socktype: s.socktype,
				ai_protocol: s.protocol,
				ai_addrlen:  salen,
				ai_addr:     sa,
			})
		}
	}
	if len(out) == 0 {
		return nil, EAI_NONAME
	}
	// POSIX: the first of the results has the canonical name.
	out[0].ai_canonname = canonical
	return out, 0
}

// c_string is s up to its first NUL, as a C function sees it.
func c_string(s string) string {
	if i := strings.IndexByte(s, 0); i >= 0 {
		return s[:i]
	}
	return s
}

// sockaddr is the socket address of t with a port.
func (t target_address) sockaddr(port uint16) (*sock_addr_t, socklen_t, int) {
	sa := &sock_addr_t{}
	if t.addr.Is4() {
		in := sa.in()
		in.Family, in.Port, in.Addr = unix.AF_INET, htons(port), t.addr.As4()
		return sa, unix.SizeofSockaddrInet4, unix.AF_INET
	}
	in6 := sa.in6()
	in6.Family, in6.Port, in6.Addr, in6.Scope_id = unix.AF_INET6, htons(port), t.addr.As16(), t.scope
	return sa, unix.SizeofSockaddrInet6, unix.AF_INET6
}

// null_node_addresses are the addresses without a node: those to bind to
// with AI_PASSIVE, else those of this host (POSIX getaddrinfo).
func null_node_addresses(family, flags int) []target_address {
	v6, v4 := netip.IPv6Loopback(), netip.AddrFrom4([4]byte{127, 0, 0, 1})
	if flags&AI_PASSIVE != 0 {
		v6, v4 = netip.IPv6Unspecified(), netip.IPv4Unspecified()
	}
	var out []target_address
	if family != unix.AF_INET {
		out = append(out, target_address{addr: v6})
	}
	if family != unix.AF_INET6 {
		out = append(out, target_address{addr: v4})
	}
	return out
}

// node_addresses are the addresses of a node, and its canonical name.
func (l *name_lookup) node_addresses(node string, family, flags int) ([]target_address, string, int) {
	if flags&AI_IDN != 0 && !is_ascii(node) {
		// orochi: the C library converts the name with a library that it
		// loads when it is installed (libidn2). This is what it returns
		// where that library is missing. Python encodes a str itself.
		return nil, "", EAI_IDN_ENCODE
	}
	a, scope, kind := l.parse_literal(node)
	if kind != notLiteral {
		mapped := a.Is4In6()
		switch {
		case a.Is4() && family == unix.AF_INET6:
			if flags&AI_V4MAPPED == 0 {
				return nil, "", EAI_ADDRFAMILY
			}
			a = v4_mapped(a)
		case a.Is6() && family == unix.AF_INET && !mapped:
			return nil, "", EAI_ADDRFAMILY
		case kind == badlyScoped:
			return nil, "", EAI_NONAME
		case mapped && family == unix.AF_INET:
			a, scope = a.Unmap(), 0
		}
		return []target_address{{a, scope}}, node, 0
	}
	if flags&AI_NUMERICHOST != 0 {
		return nil, "", EAI_NONAME
	}

	plain := family == unix.AF_INET && flags&AI_CANONNAME == 0
	if plain && looks_numeric(node) {
		return nil, "", EAI_NONAME
	}
	mapped := mappedNever
	if family == unix.AF_INET6 && flags&AI_V4MAPPED != 0 {
		mapped = mappedInstead
		if flags&AI_ALL != 0 {
			mapped = mappedToo
		}
	}
	res := l.host_by_name(node, family, plain, mapped)
	if res.status != statusSuccess {
		return nil, "", res.eai
	}
	if len(res.host.addrs) == 0 {
		return nil, "", EAI_NONAME
	}
	out := make([]target_address, len(res.host.addrs))
	for i, a := range res.host.addrs {
		out[i].addr = a
	}
	return out, res.host.name, 0
}

func is_ascii(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

/* --- services -------------------------------------------------------------- */

// socket_choice is a kind of socket for the results of getaddrinfo.
type socket_choice struct {
	socktype, protocol int
	service            string // the name of the protocol in services(5)
	port               uint16
}

// socket_choices are the kinds of sockets that getaddrinfo knows, in the
// order of its results. The last one is for any other protocol.
var socket_choices = []socket_choice{
	{socktype: unix.SOCK_STREAM, protocol: unix.IPPROTO_TCP, service: "tcp"},
	{socktype: unix.SOCK_DGRAM, protocol: unix.IPPROTO_UDP, service: "udp"},
	{socktype: unix.SOCK_DCCP, protocol: unix.IPPROTO_DCCP, service: "dccp"},
	{socktype: unix.SOCK_DGRAM, protocol: unix.IPPROTO_UDPLITE, service: "udplite"},
	{socktype: unix.SOCK_STREAM, protocol: unix.IPPROTO_SCTP, service: "sctp"},
	{socktype: unix.SOCK_SEQPACKET, protocol: unix.IPPROTO_SCTP, service: "sctp"},
	{socktype: unix.SOCK_RAW},
}

// parse_port parses a service that is a number, as strtoul(3) reads it:
// spaces and a sign may precede it, and too large a number is the largest
// one. Its low 32 bits are an int, which may not be negative, and the port is
// the low 16 bits of that.
func parse_port(s string) (port uint16, isNumber, ok bool) {
	digits := strings.TrimLeft(s, " \t\n\v\f\r")
	negative := strings.HasPrefix(digits, "-")
	if negative || strings.HasPrefix(digits, "+") {
		digits = digits[1:]
	}
	if s == "" {
		return 0, true, true
	}
	if !all_digits(digits) {
		return 0, false, false
	}
	n, err := strconv.ParseUint(digits, 10, 64)
	if err == nil && negative {
		n = -n
	}
	return uint16(n), true, int32(n) >= 0
}

// sockets_for returns the kinds of sockets, with their ports, that a service
// and the hints for the type and the protocol ask for.
func (l *name_lookup) sockets_for(service cstring, flags, socktype, protocol int) ([]socket_choice, int) {
	var port uint16
	number, ok := true, true
	if !service.isNULL() {
		port, number, ok = parse_port(c_string(service.s))
	}
	if !number && flags&AI_NUMERICSERV != 0 {
		return nil, EAI_NONAME
	}

	negative := number && !ok

	if socktype == 0 && protocol == 0 {
		if negative {
			return nil, EAI_SERVICE
		}
		var out []socket_choice
		if number {
			for _, i := range []int{0, 1, len(socket_choices) - 1} {
				s := socket_choices[i]
				s.port = port
				out = append(out, s)
			}
			return out, 0
		}
		ports := l.service_ports(c_string(service.s))
		for _, s := range socket_choices {
			if p, ok := ports[s.service]; ok && s.service != "" {
				s.port = p
				out = append(out, s)
			}
		}
		if out == nil {
			return nil, EAI_SERVICE
		}
		return out, 0
	}

	for _, s := range socket_choices {
		raw := s.socktype == unix.SOCK_RAW
		if socktype != 0 && socktype != s.socktype || protocol != 0 && protocol != s.protocol && !raw {
			continue
		}
		if raw {
			// A raw socket has no ports.
			s.protocol = protocol
			if !service.isNULL() && c_string(service.s) != "" {
				return nil, EAI_SERVICE
			}
		}
		if negative {
			return nil, EAI_SERVICE
		}
		s.port = port
		if !number {
			if s.port, ok = l.service_ports(c_string(service.s))[s.service]; !ok {
				return nil, EAI_SERVICE
			}
		}
		return []socket_choice{s}, 0
	}
	return nil, EAI_SOCKTYPE
}

/* --- getnameinfo ----------------------------------------------------------- */

// knownNameinfoFlags are the flags that getnameinfo accepts.
const knownNameinfoFlags = NI_NUMERICHOST | NI_NUMERICSERV | NI_NOFQDN | NI_NAMEREQD | NI_DGRAM |
	NI_IDN | DEPRECATED_NI_IDN

func (l *name_lookup) getnameinfo(sa *sock_addr_t, salen socklen_t, hostlen, servlen, flags int) (string, string, int) {
	if flags&^knownNameinfoFlags != 0 {
		return "", "", EAI_BADFLAGS
	}
	var a netip.Addr
	var scope uint32
	var port uint16
	switch family := sockaddr_family(sa); {
	case family == unix.AF_INET && salen >= unix.SizeofSockaddrInet4:
		in := sa.in()
		a, port = netip.AddrFrom4(in.Addr), ntohs(in.Port)
	case family == unix.AF_INET6 && salen >= unix.SizeofSockaddrInet6:
		in6 := sa.in6()
		a, port, scope = netip.AddrFrom16(in6.Addr), ntohs(in6.Port), in6.Scope_id
	default:
		return "", "", EAI_FAMILY
	}

	host := ""
	if hostlen > 0 {
		var eai int
		if host, eai = l.name_of_address(a, scope, flags); eai != 0 {
			return "", "", eai
		}
		if len(host) >= hostlen {
			return "", "", EAI_OVERFLOW
		}
	}
	serv := ""
	if servlen > 0 {
		if flags&NI_NUMERICSERV == 0 {
			protocol := "tcp"
			if flags&NI_DGRAM != 0 {
				protocol = "udp"
			}
			serv = l.service_name(port, protocol)
		}
		if serv == "" {
			serv = strconv.Itoa(int(port))
		}
		if len(serv) >= servlen {
			return "", "", EAI_OVERFLOW
		}
	}
	return host, serv, 0
}

// name_of_address is the host of getnameinfo: the name of an address, or its
// text when it has none.
func (l *name_lookup) name_of_address(a netip.Addr, scope uint32, flags int) (string, int) {
	if flags&NI_NUMERICHOST == 0 {
		res := l.host_by_address(a)
		if res.status == statusSuccess {
			name := res.host.name
			if flags&NI_NOFQDN != 0 {
				name = l.without_own_domain(name)
			}
			// orochi: NI_IDN needs the library that AI_IDN needs. The name
			// stays as it is, as it does where that library is missing.
			return name, 0
		}
		if res.eai == EAI_AGAIN || res.eai == EAI_SYSTEM {
			return "", res.eai
		}
	}
	if flags&NI_NAMEREQD != 0 {
		return "", EAI_NONAME
	}
	text := address_text(a)
	if scope != 0 {
		text += "%" + l.scope_text(a, scope)
	}
	return text, 0
}

// scope_text is the zone of an address in its text: the name of the
// interface for a link-local address, else the number (RFC 4007, section
// 11.2).
func (l *name_lookup) scope_text(a netip.Addr, scope uint32) string {
	if a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() {
		errno := l.ts.errno
		name, ok := libc_if_indextoname(l.ts, scope)
		l.ts.errno = errno
		if ok {
			return name
		}
	}
	return strconv.FormatUint(uint64(scope), 10)
}

// without_own_domain removes the domain of this host from a name
// (NI_NOFQDN). A process looks for its domain once.
func (l *name_lookup) without_own_domain(name string) string {
	l.r.mu.Lock()
	domain, known := l.r.domain, l.r.domainKnown
	l.r.mu.Unlock()
	if !known {
		var ok bool
		if domain, ok = l.own_domain(); !ok {
			return name // the interpreter is being stopped
		}
		l.r.mu.Lock()
		l.r.domain, l.r.domainKnown = domain, true
		l.r.mu.Unlock()
	}
	if domain == "" {
		return name
	}
	if short, ok := strings.CutSuffix(strings.TrimSuffix(name, "."), "."+domain); ok {
		return short
	}
	return name
}

// own_domain is the domain of this host: what follows the first dot in the
// name of the host, or in its canonical name. ok is false when the
// interpreter stops the lookup.
func (l *name_lookup) own_domain() (domain string, ok bool) {
	host, err := l.r.hostname()
	if err != nil || host == "" {
		return "", true
	}
	if _, domain, ok := strings.Cut(host, "."); ok {
		return domain, true
	}
	res := l.host_by_name(host, unix.AF_UNSPEC, false, mappedNever)
	_, domain, _ = strings.Cut(res.host.name, ".")
	return domain, !res.interrupted
}

/* --- gethostbyname and gethostbyaddr ---------------------------------------- */

func (l *name_lookup) gethostbyname(name string) (hostent, int) {
	name = c_string(name)
	if looks_numeric(name) {
		// Only digits and dots are an address here; 0x7f.1 is a name.
		var b [4]byte
		if libc_inet_aton(name, &b) == 1 {
			return new_hostent(host_entry{name: name, addrs: []netip.Addr{netip.AddrFrom4(b)}}), 0
		}
		return hostent{}, HOST_NOT_FOUND
	}
	res := l.host_by_name(name, unix.AF_INET, true, mappedNever)
	if res.status != statusSuccess {
		return hostent{}, res.h_errno()
	}
	return new_hostent(res.host), 0
}

func (l *name_lookup) gethostbyaddr(addr []byte, family int) (hostent, int) {
	a, ok := netip.AddrFromSlice(addr)
	if !ok || a.Is4() != (family == unix.AF_INET) {
		return hostent{}, NETDB_INTERNAL
	}
	res := l.host_by_address(a)
	if res.status != statusSuccess {
		return hostent{}, res.h_errno()
	}
	return new_hostent(res.host), 0
}

// h_errno is the error for gethostbyname and gethostbyaddr.
//
// orochi: when no source tells an error, as when a name is not in the hosts
// file and there is no other source, h_errno of the C library keeps its
// value, which is 0 ("no error") at first. Here the host is unknown then.
func (res *lookup_result) h_errno() int {
	if res.herr == 0 {
		return HOST_NOT_FOUND
	}
	return res.herr
}

// new_hostent is the struct hostent of a host whose addresses are of one
// family.
func new_hostent(h host_entry) hostent {
	out := hostent{h_name: h.name, h_aliases: h.aliases, h_addrtype: unix.AF_INET, h_length: 4}
	for _, a := range h.addrs {
		if a.Is6() {
			out.h_addrtype, out.h_length = unix.AF_INET6, 16
		}
		out.h_addr_list = append(out.h_addr_list, a.AsSlice())
	}
	return out
}

/* --- the sources of names ---------------------------------------------------- */

// mapped_addresses says whether a lookup of IPv6 addresses gives the IPv4
// addresses of the host too, as IPv4-mapped ones (RFC 3493, section 6.1).
type mapped_addresses int

const (
	mappedNever   mapped_addresses = iota
	mappedInstead                  // when there are no IPv6 addresses: AI_V4MAPPED
	mappedToo                      // besides the IPv6 addresses: with AI_ALL
)

// host_by_name looks a host up in the sources of the "hosts" line of
// nsswitch.conf(5). family is AF_UNSPEC for the addresses of both families.
// plain is set for gethostbyname, and for getaddrinfo when it asks for no
// more than gethostbyname tells: in a few cases these get other errors.
func (l *name_lookup) host_by_name(name string, family int, plain bool, mapped mapped_addresses) lookup_result {
	sources, errno := l.host_sources()
	if errno != 0 && errno != int(unix.EINTR) && !plain {
		// orochi: the C library gives this error for a file that is not
		// valid until the process makes a plain lookup, and from then on the
		// errno. Here a lookup does not depend on those before it.
		return lookup_failure(statusUnavailable, EAI_NONAME)
	}
	return l.ask_sources(sources, errno, plain, func(source string) (lookup_result, bool) {
		var ask func(family int) lookup_result
		switch source {
		case "files":
			ask = func(family int) lookup_result { return l.hosts_file_by_name(name, family) }
		case "dns":
			ask = func(family int) lookup_result { return l.dns_by_name(name, family, plain) }
		default:
			return lookup_result{}, false
		}
		res := ask(family)
		if mapped != mappedNever && !res.interrupted {
			res = with_mapped_addresses(res, mapped, ask)
		}
		return res, true
	})
}

// with_mapped_addresses completes res, the IPv6 addresses that a source has,
// with the IPv4 addresses of the same source.
func with_mapped_addresses(res lookup_result, mapped mapped_addresses, ask func(family int) lookup_result) lookup_result {
	found := res.status == statusSuccess
	if found && mapped == mappedInstead {
		// Observed: IPv4-mapped addresses that the source has as IPv6
		// addresses do not count then, and there may be none left.
		res.host.addrs = slices.DeleteFunc(res.host.addrs, netip.Addr.Is4In6)
		return res
	}
	v4 := ask(unix.AF_INET)
	switch {
	case v4.interrupted:
		return v4
	case v4.status == statusSuccess:
		for i, a := range v4.host.addrs {
			v4.host.addrs[i] = v4_mapped(a)
		}
		if !found {
			return v4
		}
		res.host.addrs = append(res.host.addrs, v4.host.addrs...)
		return res
	case found:
		return res
	}
	// Of two failures, that the name does not exist tells more than that it
	// has no addresses, and this more than that no server answered.
	out := res
	for _, eai := range []int{EAI_AGAIN, EAI_NODATA, EAI_NONAME} {
		if res.eai == eai || v4.eai == eai {
			out.eai = eai
		}
	}
	for _, status := range []service_status{statusUnavailable, statusNotFound, statusTryAgain} {
		if res.status == status || v4.status == status {
			out.status = status
		}
	}
	return out
}

// host_by_address looks up the name of an address.
func (l *name_lookup) host_by_address(a netip.Addr) lookup_result {
	sources, errno := l.host_sources()
	return l.ask_sources(sources, errno, false, func(source string) (lookup_result, bool) {
		switch source {
		case "files":
			return l.hosts_file_by_address(a), true
		case "dns":
			return l.dns_by_address(a), true
		}
		return lookup_result{}, false
	})
}

// ask_sources asks what host_sources returned, in this order, until the
// action for the status of one says to return. ask returns false for a
// source that does not exist here.
//
// orochi: a source other than files and dns is a module of the C library
// that a program loads. Without a C library none can be loaded, so they are
// unavailable, as one that is not installed is. Such a source at the end
// does not hide the error of those before it, though: the C library has the
// module where the file names it, and it does not know the name either.
func (l *name_lookup) ask_sources(sources []name_source, errno int, plain bool, ask func(source string) (lookup_result, bool)) lookup_result {
	switch errno {
	case 0:
	case int(unix.EINTR):
		return lookup_interrupted()
	default:
		l.ts.errno = errno
		return lookup_failure(statusUnavailable, EAI_SYSTEM)
	}
	var last lookup_result
	answered := false
search:
	for _, s := range sources {
		status := statusUnavailable
		if res, exists := ask(s.name); exists {
			if res.interrupted {
				return res
			}
			if res.herr == 0 {
				res.herr = last.herr
			}
			last, answered, status = res, true, res.status
		}
		switch s.actions[status] {
		case actionReturn:
			break search
		case actionMerge:
			// nsswitch.conf(5): merging is for the group database, and for
			// entries that were found. Here it is an error.
			if status == statusSuccess {
				if plain {
					return lookup_failure(statusTryAgain, EAI_NODATA)
				}
				return lookup_failure(statusNotFound, EAI_NONAME)
			}
		}
	}
	if answered {
		return last
	}
	// There was no source to ask.
	if plain {
		return lookup_failure(statusNotFound, EAI_NONAME)
	}
	l.ts.errno = int(unix.EBUSY)
	return lookup_failure(statusUnavailable, EAI_SYSTEM)
}
