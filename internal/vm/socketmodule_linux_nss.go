//go:build linux

// The name service switch of the hosts database on linux, as glibc 2.39
// does it for gethostbyname_r, gethostbyaddr_r and getaddrinfo.
//
// orochi: a pure-Go program has no glibc and cannot load NSS modules, so the
// sources the hosts line of /etc/nsswitch.conf can name are the two that
// glibc has built in: "files" (nss/nss_files/files-hosts.c, over
// /etc/hosts and the "multi" flag of /etc/host.conf) and "dns" (the
// resolver, here Go's over /etc/resolv.conf). Any other source (mdns,
// resolve, myhostname, nis, and so on) is a module that is not available,
// which is the status NSS_STATUS_UNAVAIL that the actions of the line then
// handle. The code is written from the behavior of the functions it
// names; their results (the errors, the order of the addresses and the
// canonical names) are the observable part.

package vm

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// The enum nss_status of <nss.h>.
const (
	nssTryAgain = -2
	nssUnavail  = -1
	nssNotFound = 0
	nssSuccess  = 1
)

// The lookup_actions of nss_action_parse.
const (
	nssActionContinue = iota
	nssActionReturn
	nssActionMerge
)

// NETDB_INTERNAL and NETDB_SUCCESS are the h_errno values of <netdb.h>
// that are not errors of the resolver.
const (
	NETDB_INTERNAL = -1
	NETDB_SUCCESS  = 0
)

// nssSource is one service of a database line with the actions for the
// statuses TRYAGAIN, UNAVAIL, NOTFOUND and SUCCESS, in that order (the
// index is the status + 2).
type nssSource struct {
	name    string
	actions [4]int
}

// nss_parse_sources is nss_action_parse (nss/nss_action_parse.c): the
// services of a database line, each with its [STATUS=action] list. It
// reports false for a line that does not parse.
func nss_parse_sources(line string) ([]nssSource, bool) {
	var out []nssSource
	i := 0
	isspace := func(c byte) bool { return c == ' ' || (c >= '\t' && c <= '\r') }
	skip := func() {
		for i < len(line) && isspace(line[i]) {
			i++
		}
	}
	token := func(stops string) string {
		start := i
		for i < len(line) && !isspace(line[i]) && !strings.ContainsRune(stops, rune(line[i])) {
			i++
		}
		return line[start:i]
	}
	for {
		skip()
		if i >= len(line) {
			return out, true
		}
		name := token("[")
		if name == "" {
			return out, true
		}
		src := nssSource{name: name}
		for k := range src.actions {
			src.actions[k] = nssActionContinue
		}
		src.actions[nssSuccess+2] = nssActionReturn
		skip()
		if i < len(line) && line[i] == '[' {
			i++
			skip()
			for {
				not := i < len(line) && line[i] == '!'
				if not {
					i++
				}
				status := token("=]")
				var st int
				switch strings.ToUpper(status) {
				case "SUCCESS":
					st = nssSuccess
				case "UNAVAIL":
					st = nssUnavail
				case "NOTFOUND":
					st = nssNotFound
				case "TRYAGAIN":
					st = nssTryAgain
				default:
					return nil, false
				}
				skip()
				if i >= len(line) || line[i] != '=' {
					return nil, false
				}
				i++
				skip()
				var action int
				switch strings.ToUpper(token("=]")) {
				case "RETURN":
					action = nssActionReturn
				case "CONTINUE":
					action = nssActionContinue
				case "MERGE":
					action = nssActionMerge
				default:
					return nil, false
				}
				if not {
					save := src.actions[st+2]
					for k := range src.actions {
						src.actions[k] = action
					}
					src.actions[st+2] = save
				} else {
					src.actions[st+2] = action
				}
				skip()
				if i >= len(line) {
					return nil, false
				}
				if line[i] == ']' {
					break
				}
			}
			i++
		}
		out = append(out, src)
	}
}

// nss_hosts_sources is the hosts database of /etc/nsswitch.conf. A missing
// file or line is nss_database.c's default for hosts, "files dns"; a line
// that does not parse leaves no source.
func nss_hosts_sources() []nssSource {
	line := "files dns"
	if data, err := os.ReadFile("/etc/nsswitch.conf"); err == nil {
		for _, l := range strings.Split(string(data), "\n") {
			if i := strings.IndexByte(l, '#'); i >= 0 {
				l = l[:i]
			}
			l = strings.TrimSpace(l)
			if v, ok := strings.CutPrefix(l, "hosts:"); ok {
				line = v
			}
		}
	}
	srcs, ok := nss_parse_sources(line)
	if !ok {
		return nil
	}
	return srcs
}

// nss_hconf_multi is the "multi" flag of _res_hconf (resolv/res_hconf.c):
// the "multi" line of /etc/host.conf and then RESOLV_MULTI.
func nss_hconf_multi() bool {
	multi := false
	arg := func(args string) {
		switch {
		case len(args) >= 2 && strings.EqualFold(args[:2], "on"):
			multi = true
		case len(args) >= 3 && strings.EqualFold(args[:3], "off"):
			multi = false
		}
	}
	if data, err := os.ReadFile("/etc/host.conf"); err == nil {
		for _, l := range strings.Split(string(data), "\n") {
			if i := strings.IndexByte(l, '#'); i >= 0 {
				l = l[:i]
			}
			f := strings.Fields(strings.ReplaceAll(l, "=", " "))
			if len(f) >= 2 && f[0] == "multi" {
				arg(f[1])
			}
		}
	}
	if v, ok := os.LookupEnv("RESOLV_MULTI"); ok {
		arg(v)
	}
	return multi
}

// nss_hostent_entry is a line of /etc/hosts.
type nss_hostent_entry struct {
	addr    string
	name    string
	aliases []string
}

// nss_read_hosts is internal_getent's view of /etc/hosts: the lines with an
// address and a name, without the comments.
func nss_read_hosts() ([]nss_hostent_entry, bool) {
	data, err := os.ReadFile("/etc/hosts")
	if err != nil {
		return nil, false
	}
	var out []nss_hostent_entry
	for _, l := range strings.Split(string(data), "\n") {
		if i := strings.IndexByte(l, '#'); i >= 0 {
			l = l[:i]
		}
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		out = append(out, nss_hostent_entry{addr: f[0], name: f[1], aliases: f[2:]})
	}
	return out, true
}

// nss_hosts_inet_pton is inet_pton for the hosts file: an IPv4 address
// without leading zeros, or an IPv6 address without a scope.
func nss_hosts_inet_pton(af int, s string) ([]byte, bool) {
	a, ok := socket_parse_numeric(s, af)
	if !ok {
		return nil, false
	}
	if af == unix.AF_INET {
		b := a.As4()
		return b[:], true
	}
	b := a.As16()
	return b[:], true
}

// nss_files_parse_addr is the address part of the line parser of
// files-hosts.c, for the family af (AF_UNSPEC takes the address as written)
// and the flags (AI_V4MAPPED). It returns the address and its family, or
// false for a line that the parser ignores.
func nss_files_parse_addr(addr string, af, flags int) ([]byte, int, bool) {
	try := af
	if af == unix.AF_UNSPEC {
		try = unix.AF_INET
	}
	if b, ok := nss_hosts_inet_pton(try, addr); ok {
		return b, try, true
	}
	if af == unix.AF_INET6 && flags&AI_V4MAPPED != 0 {
		if b, ok := nss_hosts_inet_pton(unix.AF_INET, addr); ok {
			// map_v4v6_address
			m := make([]byte, 16)
			m[10], m[11] = 0xff, 0xff
			copy(m[12:], b)
			return m, af, true
		}
	}
	if af == unix.AF_INET {
		if b, ok := nss_hosts_inet_pton(unix.AF_INET6, addr); ok {
			a := netip.AddrFrom16([16]byte(b))
			if a.Is4In6() {
				return append([]byte(nil), b[12:]...), af, true
			}
			if a.IsLoopback() {
				return []byte{127, 0, 0, 1}, af, true
			}
		}
		return nil, 0, false
	}
	if af == unix.AF_UNSPEC {
		if b, ok := nss_hosts_inet_pton(unix.AF_INET6, addr); ok {
			return b, unix.AF_INET6, true
		}
	}
	return nil, 0, false
}

func nss_name_matches(name string, e nss_hostent_entry) bool {
	if strings.EqualFold(name, e.name) {
		return true
	}
	for _, a := range e.aliases {
		if strings.EqualFold(name, a) {
			return true
		}
	}
	return false
}

// nss_files_gethostbyname3 is _nss_files_gethostbyname3_r.
func nss_files_gethostbyname3(name string, af int) (hostent, int, int) {
	entries, ok := nss_read_hosts()
	if !ok {
		return hostent{}, nssUnavail, NO_DATA
	}
	multi := nss_hconf_multi()
	var h hostent
	found := false
	for _, e := range entries {
		addr, rt, ok := nss_files_parse_addr(e.addr, af, 0)
		if !ok {
			continue
		}
		if !nss_name_matches(name, e) {
			continue
		}
		if !found {
			found = true
			h = hostent{h_name: e.name, h_aliases: append([]string(nil), e.aliases...), h_addrtype: rt, h_length: len(addr), h_addr_list: [][]byte{addr}}
			if !multi {
				break
			}
			continue
		}
		// gethostbyname3_multi: the addresses and the aliases of the
		// following lines, with the name of the line when it differs.
		h.h_addr_list = append(h.h_addr_list, addr)
		h.h_aliases = append(h.h_aliases, e.aliases...)
		if h.h_name != e.name {
			h.h_aliases = append(h.h_aliases, e.name)
		}
	}
	if !found {
		return hostent{}, nssNotFound, HOST_NOT_FOUND
	}
	return h, nssSuccess, NETDB_SUCCESS
}

// nssAddrTuple is a struct gaih_addrtuple.
type nssAddrTuple struct {
	name   string
	family int
	addr   [16]byte
	scope  uint32
}

// nss_files_gethostbyname4 is _nss_files_gethostbyname4_r: a tuple for each
// line of the name (the first only unless "multi" is on).
func nss_files_gethostbyname4(name string) ([]nssAddrTuple, int, int) {
	entries, ok := nss_read_hosts()
	if !ok {
		return nil, nssUnavail, NO_DATA
	}
	multi := nss_hconf_multi()
	var out []nssAddrTuple
	gotCanon := false
	for _, e := range entries {
		addr, rt, ok := nss_files_parse_addr(e.addr, unix.AF_UNSPEC, 0)
		if !ok {
			continue
		}
		if !nss_name_matches(name, e) {
			continue
		}
		t := nssAddrTuple{family: rt}
		if !gotCanon {
			t.name = e.name
		}
		gotCanon = true
		copy(t.addr[:], addr)
		out = append(out, t)
		if !multi {
			break
		}
	}
	if len(out) == 0 {
		return nil, nssNotFound, HOST_NOT_FOUND
	}
	return out, nssSuccess, NETDB_SUCCESS
}

// nss_files_gethostbyaddr is _nss_files_gethostbyaddr_r: the first line
// with the address (an IPv6 lookup also matches IPv4 lines, mapped).
func nss_files_gethostbyaddr(addr []byte, af int) (hostent, int, int) {
	entries, ok := nss_read_hosts()
	if !ok {
		return hostent{}, nssUnavail, NO_DATA
	}
	flags := 0
	if len(addr) == 16 {
		flags = AI_V4MAPPED
	}
	for _, e := range entries {
		a, rt, ok := nss_files_parse_addr(e.addr, af, flags)
		if !ok || string(a) != string(addr) {
			continue
		}
		return hostent{h_name: e.name, h_aliases: append([]string(nil), e.aliases...), h_addrtype: rt, h_length: len(a), h_addr_list: [][]byte{a}}, nssSuccess, NETDB_SUCCESS
	}
	return hostent{}, nssNotFound, HOST_NOT_FOUND
}

// The resolver of the dns source is Go's, reading /etc/resolv.conf as the
// resolver of the C library does (nameservers, search, ndots, timeout and
// attempts).
var nssResolver = &net.Resolver{PreferGo: true}

func nss_dns_context() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 5*time.Minute)
}

// nss_dns_herrno is the h_errno of a failed query: TRY_AGAIN for a timeout
// or a temporary failure, HOST_NOT_FOUND for no such name, and NO_RECOVERY
// for any other error (a server failure).
func nss_dns_herrno(err error) int {
	var dns *net.DNSError
	if errors.As(err, &dns) {
		if dns.IsNotFound {
			return HOST_NOT_FOUND
		}
		if dns.IsTimeout || dns.IsTemporary {
			return TRY_AGAIN
		}
	}
	return NO_RECOVERY
}

// nss_dns_status is the status the dns module returns for a failed query:
// UNAVAIL when the connection to the nameserver is refused, TRYAGAIN for
// TRY_AGAIN, and NOTFOUND otherwise.
func nss_dns_status(herrno int, refused bool) int {
	if refused {
		return nssUnavail
	}
	if herrno == TRY_AGAIN {
		return nssTryAgain
	}
	return nssNotFound
}

// nss_dns_lookup_ips sends the query of one address family (A or AAAA).
func nss_dns_lookup_ips(name string, af int) ([]netip.Addr, int, bool) {
	network := "ip4"
	if af == unix.AF_INET6 {
		network = "ip6"
	}
	ctx, cancel := nss_dns_context()
	defer cancel()
	ips, err := nssResolver.LookupIP(ctx, network, name)
	if err != nil {
		return nil, nss_dns_herrno(err), errors.Is(err, syscall.ECONNREFUSED)
	}
	var out []netip.Addr
	for _, ip := range ips {
		a, ok := netip.AddrFromSlice(ip)
		if !ok {
			continue
		}
		a = a.Unmap()
		if (af == unix.AF_INET) != a.Is4() {
			continue
		}
		out = append(out, a)
	}
	if len(out) == 0 {
		return nil, HOST_NOT_FOUND, false
	}
	return out, NETDB_SUCCESS, false
}

// nss_dns_nodata tells a name that exists but has no address of the family
// (NO_DATA) from one that does not exist (HOST_NOT_FOUND): the answer of
// the other family decides, as the response code is not seen through Go.
func nss_dns_nodata(name string, af int) int {
	other := unix.AF_INET6
	if af == unix.AF_INET6 {
		other = unix.AF_INET
	}
	if ips, _, _ := nss_dns_lookup_ips(name, other); len(ips) > 0 {
		return NO_DATA
	}
	return HOST_NOT_FOUND
}

// nss_dns_canonical is the canonical name of a name and, when it is not the
// name, the name as an alias (getanswer_r keeps the owner of each CNAME).
func nss_dns_canonical(name string) (string, []string) {
	ctx, cancel := nss_dns_context()
	defer cancel()
	c, err := nssResolver.LookupCNAME(ctx, name)
	c = strings.TrimSuffix(c, ".")
	if err != nil || c == "" || strings.EqualFold(c, strings.TrimSuffix(name, ".")) {
		return name, nil
	}
	return c, []string{name}
}

// nss_dns_gethostbyname3 is _nss_dns_gethostbyname3_r.
func nss_dns_gethostbyname3(name string, af int) (hostent, int, int) {
	ips, herrno, refused := nss_dns_lookup_ips(name, af)
	if len(ips) == 0 {
		if herrno == HOST_NOT_FOUND {
			herrno = nss_dns_nodata(name, af)
		}
		return hostent{}, nss_dns_status(herrno, refused), herrno
	}
	canon, aliases := nss_dns_canonical(name)
	h := hostent{h_name: canon, h_aliases: aliases, h_addrtype: af}
	for _, a := range ips {
		if af == unix.AF_INET {
			b := a.As4()
			h.h_addr_list = append(h.h_addr_list, b[:])
			h.h_length = 4
		} else {
			b := a.As16()
			h.h_addr_list = append(h.h_addr_list, b[:])
			h.h_length = 16
		}
	}
	return h, nssSuccess, NETDB_SUCCESS
}

// nss_dns_gethostbyname4 is _nss_dns_gethostbyname4_r: the AAAA and the A
// queries of one name.
func nss_dns_gethostbyname4(name string) ([]nssAddrTuple, int, int) {
	v6, e6, r6 := nss_dns_lookup_ips(name, unix.AF_INET6)
	v4, e4, r4 := nss_dns_lookup_ips(name, unix.AF_INET)
	if len(v6) == 0 && len(v4) == 0 {
		herrno := HOST_NOT_FOUND
		if e6 == TRY_AGAIN || e4 == TRY_AGAIN {
			herrno = TRY_AGAIN
		} else if e6 == NO_RECOVERY || e4 == NO_RECOVERY {
			herrno = NO_RECOVERY
		}
		return nil, nss_dns_status(herrno, r6 && r4), herrno
	}
	canon, _ := nss_dns_canonical(name)
	var out []nssAddrTuple
	for _, a := range v6 {
		t := nssAddrTuple{family: unix.AF_INET6, addr: a.As16()}
		out = append(out, t)
	}
	for _, a := range v4 {
		t := nssAddrTuple{family: unix.AF_INET}
		b := a.As4()
		copy(t.addr[:], b[:])
		out = append(out, t)
	}
	out[0].name = canon
	return out, nssSuccess, NETDB_SUCCESS
}

// nss_dns_gethostbyaddr is _nss_dns_gethostbyaddr2_r: the PTR query of an
// address, with the unmapping of the IPv4-mapped and IPv4-compatible
// IPv6 addresses.
func nss_dns_gethostbyaddr(addr []byte, af int) (hostent, int, int) {
	if af == unix.AF_INET6 && len(addr) == 16 {
		mapped := true
		for i := 0; i < 10; i++ {
			if addr[i] != 0 {
				mapped = false
			}
		}
		if mapped && addr[10] == 0xff && addr[11] == 0xff {
			addr, af = addr[12:], unix.AF_INET
		} else {
			tunnelled := true
			for i := 0; i < 12; i++ {
				if addr[i] != 0 {
					tunnelled = false
				}
			}
			// v6local is 0,0,0,1: the loopback and the unspecified
			// address are not tunnelled IPv4 addresses.
			if tunnelled && !(addr[12] == 0 && addr[13] == 0 && addr[14] == 0 && addr[15] == 1) {
				addr, af = addr[12:], unix.AF_INET
			}
		}
	}
	var ip netip.Addr
	switch {
	case af == unix.AF_INET && len(addr) >= 4:
		ip = netip.AddrFrom4([4]byte(addr[:4]))
	case af == unix.AF_INET6 && len(addr) >= 16:
		ip = netip.AddrFrom16([16]byte(addr[:16]))
	default:
		return hostent{}, nssUnavail, NETDB_INTERNAL
	}
	ctx, cancel := nss_dns_context()
	defer cancel()
	names, err := nssResolver.LookupAddr(ctx, ip.String())
	if err != nil || len(names) == 0 {
		herrno := HOST_NOT_FOUND
		if err != nil {
			herrno = nss_dns_herrno(err)
		}
		return hostent{}, nss_dns_status(herrno, err != nil && errors.Is(err, syscall.ECONNREFUSED)), herrno
	}
	return hostent{h_name: strings.TrimSuffix(names[0], "."), h_addrtype: af, h_length: len(addr),
		h_addr_list: [][]byte{append([]byte(nil), addr...)}}, nssSuccess, NETDB_SUCCESS
}

// nss_lookup runs a lookup function on the sources of the hosts database
// in order, as getXXbyYY_r.c does: the action of a source for the status it
// gives decides whether the next source is tried. The module of a source
// that is not built in is not available.
func nss_lookup[T any](call func(source string) (T, int, int)) (T, int, int) {
	var result T
	status := nssUnavail
	herrno := NETDB_SUCCESS
	anyService := false
	for _, src := range nss_hosts_sources() {
		switch src.name {
		case "files", "dns":
			anyService = true
			var r T
			var h int
			r, status, h = call(src.name)
			result, herrno = r, h
		default:
			status = nssUnavail
		}
		if src.actions[status+2] != nssActionContinue {
			break
		}
	}
	if status != nssSuccess && !anyService {
		herrno = NO_RECOVERY
	}
	return result, status, herrno
}

// nss_hostname_digits_dots is __nss_hostname_digits_dots_context: a name
// that is all digits and dots, or that looks like an IPv6 address, is
// never looked up. It reports whether it decided the lookup.
func nss_hostname_digits_dots(name string, af int) (hostent, int, bool) {
	if name == "" {
		return hostent{}, 0, false
	}
	isdigit := func(c byte) bool { return c >= '0' && c <= '9' }
	isxdigit := func(c byte) bool {
		return isdigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')
	}
	if !(isdigit(name[0]) || isxdigit(name[0]) || name[0] == ':') {
		return hostent{}, 0, false
	}
	if af != unix.AF_INET && af != unix.AF_INET6 {
		af = unix.AF_INET
	}
	if isdigit(name[0]) {
		allnum := true
		for i := 0; i < len(name); i++ {
			if !isdigit(name[i]) && name[i] != '.' {
				allnum = false
				break
			}
		}
		if allnum && name[len(name)-1] != '.' {
			var b []byte
			ok := false
			if af == unix.AF_INET {
				var a4 [4]byte
				if libc_inet_aton(name, &a4) == 1 {
					b, ok = a4[:], true
				}
			} else if a, k := socket_parse_numeric(name, unix.AF_INET6); k {
				a16 := a.As16()
				b, ok = a16[:], true
			}
			if !ok {
				return hostent{}, HOST_NOT_FOUND, true
			}
			return hostent{h_name: name, h_addrtype: af, h_length: len(b), h_addr_list: [][]byte{b}}, 0, true
		}
	}
	if (isxdigit(name[0]) && strings.IndexByte(name, ':') >= 0) || name[0] == ':' {
		if af == unix.AF_INET {
			return hostent{}, HOST_NOT_FOUND, true
		}
		for i := 0; i < len(name); i++ {
			if !isxdigit(name[i]) && name[i] != ':' && name[i] != '.' {
				return hostent{}, 0, false
			}
		}
		if name[len(name)-1] == '.' {
			return hostent{}, 0, false
		}
		a, ok := socket_parse_numeric(name, unix.AF_INET6)
		if !ok {
			return hostent{}, HOST_NOT_FOUND, true
		}
		b := a.As16()
		return hostent{h_name: name, h_addrtype: af, h_length: 16, h_addr_list: [][]byte{b[:]}}, 0, true
	}
	return hostent{}, 0, false
}

// nss_gethostbyname2 is gethostbyname2_r: the hostent of a name for one
// family, the status of the lookup and the h_errno (0 on success).
func nss_gethostbyname2(name string, af int) (hostent, int, int) {
	if h, herrno, done := nss_hostname_digits_dots(name, af); done {
		if herrno != 0 {
			return h, nssNotFound, herrno
		}
		return h, nssSuccess, 0
	}
	h, status, herrno := nss_lookup(func(source string) (hostent, int, int) {
		if source == "files" {
			return nss_files_gethostbyname3(name, af)
		}
		return nss_dns_gethostbyname3(name, af)
	})
	if status == nssSuccess {
		return h, status, 0
	}
	if herrno == NETDB_SUCCESS {
		herrno = HOST_NOT_FOUND
	}
	return hostent{}, status, herrno
}

// nss_gethostbyaddr is gethostbyaddr_r.
func nss_gethostbyaddr(addr []byte, af int) (hostent, int) {
	h, status, herrno := nss_lookup(func(source string) (hostent, int, int) {
		if source == "files" {
			return nss_files_gethostbyaddr(addr, af)
		}
		return nss_dns_gethostbyaddr(addr, af)
	})
	if status == nssSuccess {
		return h, 0
	}
	if herrno == NETDB_SUCCESS {
		herrno = HOST_NOT_FOUND
	}
	return hostent{}, herrno
}

// nss_gethostbyname4 is the lookup getaddrinfo makes with AF_UNSPEC:
// gethostbyname4_r of each source in turn. It also gives the status and
// the h_errno of the last source that answered.
func nss_gethostbyname4(name string) ([]nssAddrTuple, int, int) {
	return nss_lookup(func(source string) ([]nssAddrTuple, int, int) {
		if source == "files" {
			return nss_files_gethostbyname4(name)
		}
		return nss_dns_gethostbyname4(name)
	})
}
