//go:build linux

// getaddrinfo, getnameinfo and the gethostby* functions on linux, as glibc
// 2.39 gives them: nss/getaddrinfo.c (gaih_inet, getaddrinfo and the sorting
// of RFC 3484/6724 with /etc/gai.conf), nss/getnameinfo.c,
// resolv/gai_strerror and sysdeps/unix/sysv/linux/check_pf.c. The sources
// of the name service switch they call are in socketmodule_linux_nss.go.
// The code is written from the behavior of these functions, not copied.

package vm

import (
	"bytes"
	"net"
	"net/netip"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The socket types and protocols of glibc's gaih_inet_typeproto that the
// unix package does not name.
const (
	gaiSOCK_DCCP       = 6
	gaiIPPROTO_DCCP    = 33
	gaiIPPROTO_UDPLITE = 136
	gaiIPPROTO_SCTP    = 132
)

const (
	gaiProtoNoService = 1
	gaiProtoProtoAny  = 2
)

type gaiTypeProto struct {
	socktype    int
	protocol    int
	protoflag   int
	defaultflag bool
	name        string
}

// gaiInetTypeproto is gaih_inet_typeproto; the first and the last entries
// are the empty ones.
var gaiInetTypeproto = []gaiTypeProto{
	{0, 0, 0, false, ""},
	{unix.SOCK_STREAM, unix.IPPROTO_TCP, 0, true, "tcp"},
	{unix.SOCK_DGRAM, unix.IPPROTO_UDP, 0, true, "udp"},
	{gaiSOCK_DCCP, gaiIPPROTO_DCCP, 0, false, "dccp"},
	{unix.SOCK_DGRAM, gaiIPPROTO_UDPLITE, 0, false, "udplite"},
	{unix.SOCK_STREAM, gaiIPPROTO_SCTP, 0, false, "sctp"},
	{unix.SOCK_SEQPACKET, gaiIPPROTO_SCTP, 0, false, "sctp"},
	{unix.SOCK_RAW, 0, gaiProtoProtoAny | gaiProtoNoService, true, "raw"},
	{0, 0, 0, false, ""},
}

type gaiServTuple struct {
	socktype int
	protocol int
	port     uint16 // host order
}

// gaiService is a struct gaih_service: num is negative for a name.
type gaiService struct {
	name string
	num  int32
}

// gai_inet_serv is gaih_inet_serv: the port of a service name for a
// protocol of the table.
func gai_inet_serv(name string, tp gaiTypeProto, reqProtocol int) (gaiServTuple, int) {
	e := socket_find_service(name, tp.name)
	if e == nil {
		return gaiServTuple{}, EAI_SERVICE
	}
	proto := tp.protocol
	if tp.protoflag&gaiProtoProtoAny != 0 {
		proto = reqProtocol
	}
	return gaiServTuple{tp.socktype, proto, uint16(e.port)}, 0
}

// gai_get_servtuples is get_servtuples.
func gai_get_servtuples(service *gaiService, reqSocktype, reqProtocol int) ([]gaiServTuple, int) {
	tbl := gaiInetTypeproto
	tp := 0
	if reqProtocol != 0 || reqSocktype != 0 {
		tp = 1
		for tbl[tp].name != "" &&
			((reqSocktype != 0 && reqSocktype != tbl[tp].socktype) ||
				(reqProtocol != 0 && tbl[tp].protoflag&gaiProtoProtoAny == 0 && reqProtocol != tbl[tp].protocol)) {
			tp++
		}
		if tbl[tp].name == "" {
			if reqSocktype != 0 {
				return nil, EAI_SOCKTYPE
			}
			return nil, EAI_SERVICE
		}
	}
	if service != nil && tbl[tp].protoflag&gaiProtoNoService != 0 {
		return nil, EAI_SERVICE
	}
	if service == nil || service.num >= 0 {
		var port uint16
		if service != nil {
			port = uint16(service.num)
		}
		if reqSocktype != 0 || reqProtocol != 0 {
			proto := tbl[tp].protocol
			if tbl[tp].protoflag&gaiProtoProtoAny != 0 {
				proto = reqProtocol
			}
			return []gaiServTuple{{tbl[tp].socktype, proto, port}}, 0
		}
		var st []gaiServTuple
		for tp = 1; tbl[tp].name != ""; tp++ {
			if tbl[tp].defaultflag {
				st = append(st, gaiServTuple{tbl[tp].socktype, tbl[tp].protocol, port})
			}
		}
		return st, 0
	}
	if tbl[tp].name != "" {
		t, err := gai_inet_serv(service.name, tbl[tp], reqProtocol)
		if err != 0 {
			return nil, err
		}
		return []gaiServTuple{t}, 0
	}
	var st []gaiServTuple
	for tp = 1; tbl[tp].name != ""; tp++ {
		if tbl[tp].protoflag&gaiProtoNoService != 0 {
			continue
		}
		if reqSocktype != 0 && reqSocktype != tbl[tp].socktype {
			continue
		}
		if reqProtocol != 0 && tbl[tp].protoflag&gaiProtoProtoAny == 0 && reqProtocol != tbl[tp].protocol {
			continue
		}
		t, err := gai_inet_serv(service.name, tbl[tp], reqProtocol)
		if err != 0 {
			continue
		}
		st = append(st, t)
	}
	if len(st) == 0 {
		return nil, EAI_SERVICE
	}
	return st, 0
}

// gaiResult is a struct gaih_result.
type gaiResult struct {
	at      []nssAddrTuple
	canon   string
	h_name  string
	gotIPv6 bool
}

// gai_map_v4 is the IPv4-mapped IPv6 address of an IPv4 address.
func gai_map_v4(a []byte) (m [16]byte) {
	m[10], m[11] = 0xff, 0xff
	copy(m[12:], a[:4])
	return
}

// gai_scopeid_pton is __inet6_scopeid_pton: an interface name for a
// link-local address or a node-local or link-local multicast one, or else a
// number.
func gai_scopeid_pton(addr netip.Addr, scope string) (uint32, bool) {
	scopeNibble := addr.As16()[1] & 0xf
	if addr.IsLinkLocalUnicast() || (addr.IsMulticast() && (scopeNibble == 1 || scopeNibble == 2)) {
		if iface, err := net.InterfaceByName(scope); err == nil && iface.Index != 0 {
			return uint32(iface.Index), true
		}
	}
	if scope != "" && scope[0] >= '0' && scope[0] <= '9' {
		if n, err := strconv.ParseUint(scope, 10, 64); err == nil && n <= 0xffffffff {
			return uint32(n), true
		}
	}
	return 0, false
}

// gai_text_to_binary is text_to_binary_address: a numeric host. It returns
// the tuple, whether name was numeric, and an error code.
func gai_text_to_binary(name string, family, flags int) (nssAddrTuple, bool, int) {
	var t nssAddrTuple
	var a4 [4]byte
	if libc_inet_aton(name, &a4) == 1 {
		switch {
		case family == unix.AF_UNSPEC || family == unix.AF_INET:
			t.family = unix.AF_INET
			copy(t.addr[:], a4[:])
		case family == unix.AF_INET6 && flags&AI_V4MAPPED != 0:
			t.family = unix.AF_INET6
			t.addr = gai_map_v4(a4[:])
		default:
			return t, false, EAI_ADDRFAMILY
		}
		return t, true, 0
	}
	host, scope, hasScope := strings.Cut(name, "%")
	if a, err := netip.ParseAddr(host); err == nil && !a.Is4() && a.Zone() == "" {
		switch {
		case family == unix.AF_UNSPEC || family == unix.AF_INET6:
			t.family = unix.AF_INET6
			t.addr = a.As16()
		case family == unix.AF_INET && a.Is4In6():
			t.family = unix.AF_INET
			b := a.As16()
			copy(t.addr[:], b[12:])
		default:
			return t, false, EAI_ADDRFAMILY
		}
		if hasScope {
			id, ok := gai_scopeid_pton(a, scope)
			if !ok {
				return t, false, EAI_NONAME
			}
			t.scope = id
		}
		return t, true, 0
	}
	if flags&AI_NUMERICHOST != 0 {
		return t, false, EAI_NONAME
	}
	return t, false, 0
}

// gai_get_nss_addresses is get_nss_addresses: the sources of the hosts
// database in order, with gethostbyname4_r for AF_UNSPEC and the
// gethostbyname2_r of each family otherwise.
func gai_get_nss_addresses(name string, family, flags int, res *gaiResult) int {
	status := nssUnavail
	noData, noInet6Data := 0, 0
	inet6Status := nssUnavail
	for _, src := range nss_hosts_sources() {
		*res = gaiResult{}
		noData = 0
		if src.name != "files" && src.name != "dns" {
			status = nssUnavail
		} else if family == unix.AF_UNSPEC {
			var ts []nssAddrTuple
			var herrno int
			if src.name == "files" {
				ts, status, herrno = nss_files_gethostbyname4(name)
			} else {
				ts, status, herrno = nss_dns_gethostbyname4(name)
			}
			if status == nssSuccess {
				noData = 1
				if flags&AI_CANONNAME != 0 && ts[0].name != "" {
					res.canon = ts[0].name
				}
				res.at = ts
				noData = 0
			} else if herrno == TRY_AGAIN {
				noData = EAI_AGAIN
			} else if herrno == NO_DATA {
				noData = 1
			}
			noInet6Data = noData
		} else {
			gethosts := func(af int) (int, int) {
				return gai_gethosts(src.name, name, af, family, flags, res)
			}
			if family == unix.AF_INET6 {
				inet6Status, noData = gethosts(unix.AF_INET6)
				noInet6Data = noData
			}
			if family == unix.AF_INET ||
				(family == unix.AF_INET6 && flags&AI_V4MAPPED != 0 &&
					(flags&AI_ALL != 0 || !res.gotIPv6)) {
				status, noData = gethosts(unix.AF_INET)
				if family == unix.AF_INET {
					noInet6Data = noData
					inet6Status = status
				}
			}
			if inet6Status == nssSuccess || status == nssSuccess {
				if flags&AI_CANONNAME != 0 && res.canon == "" {
					res.canon = res.h_name
					if res.canon == "" {
						res.canon = name
					}
				}
				status = nssSuccess
			} else if inet6Status == nssTryAgain {
				status = nssTryAgain
			} else if status == nssUnavail && inet6Status != nssUnavail {
				status = inet6Status
			}
		}
		if src.actions[status+2] != nssActionContinue {
			break
		}
	}
	if noData != 0 && noInet6Data != 0 {
		*res = gaiResult{}
		if noData == EAI_AGAIN && noInet6Data == EAI_AGAIN {
			return EAI_AGAIN
		}
		return EAI_NODATA
	}
	return 0
}

// gai_gethosts is gethosts for one source.
func gai_gethosts(source, name string, af, family, flags int, res *gaiResult) (int, int) {
	var h hostent
	var status, herrno int
	if source == "files" {
		h, status, herrno = nss_files_gethostbyname3(name, af)
	} else {
		h, status, herrno = nss_dns_gethostbyname3(name, af)
	}
	noData := 0
	switch status {
	case nssNotFound, nssTryAgain, nssUnavail:
		if herrno == TRY_AGAIN {
			noData = EAI_AGAIN
		} else if herrno == NO_DATA {
			noData = 1
		}
	case nssSuccess:
		if len(h.h_addr_list) == 0 {
			return status, 0
		}
		res.gotIPv6 = af == unix.AF_INET6
		if res.h_name == "" {
			res.h_name = h.h_name
		}
		for _, a := range h.h_addr_list {
			var t nssAddrTuple
			if af == unix.AF_INET && family == unix.AF_INET6 {
				t.family = unix.AF_INET6
				t.addr = gai_map_v4(a)
			} else {
				t.family = af
				copy(t.addr[:], a)
			}
			res.at = append(res.at, t)
		}
		// The canonical name comes with gethostbyname3_r, which is only
		// called when AI_CANONNAME is set.
		if flags&AI_CANONNAME != 0 && res.canon == "" {
			res.canon = h.h_name
		}
	}
	return status, noData
}

// gai_try_simple is try_simple_gethostbyname: the AF_INET lookup that
// does not need the scope ids or the canonical name.
func gai_try_simple(name string, family, flags int, res *gaiResult) int {
	if family != unix.AF_INET || flags&AI_CANONNAME != 0 {
		return 0
	}
	h, status, herrno := nss_gethostbyname2(name, unix.AF_INET)
	switch status {
	case nssSuccess:
		for _, a := range h.h_addr_list {
			var t nssAddrTuple
			t.family = unix.AF_INET
			copy(t.addr[:], a)
			res.at = append(res.at, t)
		}
		return 0
	case nssNotFound:
		if herrno == NO_DATA {
			return EAI_NODATA
		}
		return EAI_NONAME
	}
	if herrno == NETDB_INTERNAL {
		return EAI_SYSTEM
	}
	if herrno == TRY_AGAIN {
		return EAI_AGAIN
	}
	return EAI_NODATA
}

// gai_inet is gaih_inet: the addresses of a name, with the socket types
// of the service, in the order of the sources.
func gai_inet(name cstring, service *gaiService, family, socktype, protocol, flags int) ([]addrinfo, int, int) {
	st, rc := gai_get_servtuples(service, socktype, protocol)
	if rc != 0 {
		return nil, 0, rc
	}
	var res gaiResult
	if name.isNULL() {
		// get_local_addresses
		if family == unix.AF_UNSPEC || family == unix.AF_INET6 {
			t := nssAddrTuple{family: unix.AF_INET6}
			if flags&AI_PASSIVE == 0 {
				t.addr[15] = 1
			}
			res.at = append(res.at, t)
		}
		if family == unix.AF_UNSPEC || family == unix.AF_INET {
			t := nssAddrTuple{family: unix.AF_INET}
			if flags&AI_PASSIVE == 0 {
				t.addr = [16]byte{127, 0, 0, 1}
			}
			res.at = append(res.at, t)
		}
	} else {
		n := name.s
		if t, numeric, err := gai_text_to_binary(n, family, flags); err != 0 {
			return nil, 0, err
		} else if numeric {
			res.at = []nssAddrTuple{t}
			if flags&AI_CANONNAME != 0 {
				res.canon = n
			}
		} else if err := gai_try_simple(n, family, flags, &res); err != 0 {
			return nil, 0, err
		} else if res.at == nil {
			if err := gai_get_nss_addresses(n, family, flags, &res); err != 0 {
				return nil, 0, err
			}
			if res.at == nil {
				return nil, 0, EAI_NONAME
			}
		}
	}

	// process_canonname
	canon := res.canon
	if flags&AI_CANONNAME != 0 && canon == "" {
		canon = name.s
	}

	var out []addrinfo
	naddrs := 0
	for _, at := range res.at {
		if at.family == unix.AF_INET6 && res.gotIPv6 && flags&(AI_V4MAPPED|AI_ALL) == AI_V4MAPPED &&
			bytes.HasPrefix(at.addr[:], []byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xff, 0xff}) {
			continue
		}
		for _, s := range st {
			sa := &sock_addr_t{}
			ai := addrinfo{ai_flags: flags, ai_family: at.family, ai_socktype: s.socktype, ai_protocol: s.protocol, ai_addr: sa}
			if at.family == unix.AF_INET6 {
				sin6 := sa.in6()
				sin6.Family = unix.AF_INET6
				sin6.Port = htons(s.port)
				sin6.Addr = at.addr
				sin6.Scope_id = at.scope
				ai.ai_addrlen = unix.SizeofSockaddrInet6
			} else {
				sin := sa.in()
				sin.Family = unix.AF_INET
				sin.Port = htons(s.port)
				copy(sin.Addr[:], at.addr[:4])
				ai.ai_addrlen = unix.SizeofSockaddrInet4
			}
			if canon != "" {
				ai.ai_canonname = cstr(canon)
				canon = ""
			}
			out = append(out, ai)
		}
		naddrs++
	}
	return out, naddrs, 0
}

// The state of the interfaces of check_pf.c.

type gaiIn6ai struct {
	addr      [16]byte
	flags     uint8
	prefixlen uint8
	index     uint32
}

const (
	gaiIn6aiDeprecated = 1
	gaiIn6aiHome       = 2
)

// gai_check_pf is __check_pf: whether the host has an IPv4 and an IPv6
// address other than the loopback ones, and its addresses. When it cannot
// ask the kernel it says both exist.
func gai_check_pf() (seen4, seen6 bool, in6ai []gaiIn6ai) {
	rib, err := syscall.NetlinkRIB(syscall.RTM_GETADDR, syscall.AF_UNSPEC)
	if err != nil {
		return true, true, nil
	}
	msgs, err := syscall.ParseNetlinkMessage(rib)
	if err != nil {
		return true, true, nil
	}
	for _, m := range msgs {
		if m.Header.Type != syscall.RTM_NEWADDR || len(m.Data) < syscall.SizeofIfAddrmsg {
			continue
		}
		ifam := (*syscall.IfAddrmsg)(unsafe.Pointer(&m.Data[0]))
		if ifam.Family != syscall.AF_INET && ifam.Family != syscall.AF_INET6 {
			continue
		}
		attrs, err := syscall.ParseNetlinkRouteAttr(&m)
		if err != nil {
			continue
		}
		var local, address []byte
		for _, a := range attrs {
			if a.Attr.Type == syscall.IFA_LOCAL {
				local = a.Value
			} else if a.Attr.Type == syscall.IFA_ADDRESS {
				address = a.Value
				break
			}
		}
		if address == nil {
			address = local
		}
		if address == nil {
			continue
		}
		var info gaiIn6ai
		const ifaFDeprecated, ifaFOptimistic, ifaFHomeaddress = 0x20, 0x04, 0x10
		if ifam.Flags&(ifaFDeprecated|ifaFOptimistic) != 0 {
			info.flags |= gaiIn6aiDeprecated
		}
		if ifam.Flags&ifaFHomeaddress != 0 {
			info.flags |= gaiIn6aiHome
		}
		info.prefixlen = ifam.Prefixlen
		info.index = ifam.Index
		if ifam.Family == syscall.AF_INET {
			if len(address) < 4 {
				continue
			}
			if !(address[0] == 127 && address[1] == 0 && address[2] == 0 && address[3] == 1) {
				seen4 = true
			}
			info.addr = gai_map_v4(address)
		} else {
			if len(address) < 16 {
				continue
			}
			copy(info.addr[:], address)
			if !netip.AddrFrom16(info.addr).IsLoopback() {
				seen6 = true
			}
		}
		in6ai = append(in6ai, info)
	}
	if !seen6 {
		in6ai = nil
	}
	return
}

// gaiSockaddr is the address of a struct sockaddr_in or sockaddr_in6.
type gaiSockaddr struct {
	family int
	addr   [16]byte
}

func (s gaiSockaddr) v6() netip.Addr { return netip.AddrFrom16(s.addr) }

// The tables of gai.conf (gaiconf_init), by default the ones of RFC 3484
// as glibc has them.

type gaiPrefixEntry struct {
	prefix [16]byte
	bits   int
	val    int
}

type gaiScopeEntry struct {
	addr    uint32 // network order read as a native uint32 of the bytes
	netmask uint32
	scope   int
}

func gai_prefix(b []byte, bits, val int) gaiPrefixEntry {
	e := gaiPrefixEntry{bits: bits, val: val}
	copy(e.prefix[:], b)
	return e
}

var gaiConf struct {
	once       sync.Once
	labels     []gaiPrefixEntry
	precedence []gaiPrefixEntry
	scopes     []gaiScopeEntry
}

func gai_default_labels() []gaiPrefixEntry {
	return []gaiPrefixEntry{
		gai_prefix([]byte{15: 1}, 128, 0),
		gai_prefix([]byte{0x20, 0x02}, 16, 2),
		gai_prefix(nil, 96, 3),
		gai_prefix([]byte{10: 0xff, 11: 0xff}, 96, 4),
		gai_prefix([]byte{0xfe, 0xc0}, 10, 5),
		gai_prefix([]byte{0xfc}, 7, 6),
		gai_prefix([]byte{0x20, 0x01}, 32, 7),
		gai_prefix(nil, 0, 1),
	}
}

func gai_default_precedence() []gaiPrefixEntry {
	return []gaiPrefixEntry{
		gai_prefix([]byte{15: 1}, 128, 50),
		gai_prefix([]byte{0x20, 0x02}, 16, 30),
		gai_prefix(nil, 96, 20),
		gai_prefix([]byte{10: 0xff, 11: 0xff}, 96, 10),
		gai_prefix(nil, 0, 40),
	}
}

func gai_default_scopes() []gaiScopeEntry {
	return []gaiScopeEntry{
		{gai_be32([]byte{169, 254, 0, 0}), gai_be32([]byte{0xff, 0xff, 0, 0}), 2},
		{gai_be32([]byte{127, 0, 0, 0}), gai_be32([]byte{0xff, 0, 0, 0}), 2},
		{0, 0, 14},
	}
}

// gai_be32 reads four bytes of an address as a uint32 in network order, so
// that a mask and a comparison act on the same bits as in glibc.
func gai_be32(b []byte) uint32 {
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

// gai_parse_prefixlist is add_prefixlist: "prefix[/bits] value".
func gai_parse_prefixlist(val1, val2 string) (gaiPrefixEntry, bool) {
	bits := 128
	if i := strings.IndexByte(val1, '/'); i >= 0 {
		n, err := strconv.ParseUint(val1[i+1:], 10, 64)
		if err != nil || n > 128 {
			return gaiPrefixEntry{}, false
		}
		bits = int(n)
		val1 = val1[:i]
	}
	a, ok := socket_parse_numeric(val1, unix.AF_INET6)
	if !ok {
		return gaiPrefixEntry{}, false
	}
	v, err := strconv.ParseUint(val2, 10, 64)
	if err != nil || v > 0x7fffffff {
		return gaiPrefixEntry{}, false
	}
	return gaiPrefixEntry{prefix: a.As16(), bits: bits, val: int(v)}, true
}

// gai_load_conf is gaiconf_init: /etc/gai.conf, whose label, precedence
// and scopev4 lines replace the tables of the kind that has any.
func gai_load_conf() {
	labels, precedence, scopes := gai_default_labels(), gai_default_precedence(), gai_default_scopes()
	defer func() {
		gaiConf.labels, gaiConf.precedence, gaiConf.scopes = labels, precedence, scopes
	}()
	data, err := os.ReadFile("/etc/gai.conf")
	if err != nil {
		return
	}
	var ll, pl []gaiPrefixEntry
	var sl []gaiScopeEntry
	lnull, pnull, snull := false, false, false
	for _, line := range strings.Split(string(data), "\n") {
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		val2 := ""
		if len(f) > 2 {
			val2 = f[2]
		}
		switch f[0] {
		case "label":
			if e, ok := gai_parse_prefixlist(f[1], val2); ok {
				ll = append(ll, e)
				lnull = lnull || e.bits == 0
			}
		case "precedence":
			if e, ok := gai_parse_prefixlist(f[1], val2); ok {
				pl = append(pl, e)
				pnull = pnull || e.bits == 0
			}
		case "scopev4":
			bits := 32
			v1 := f[1]
			var cp string
			hasSlash := false
			if i := strings.IndexByte(v1, '/'); i >= 0 {
				cp, v1, hasSlash = v1[i+1:], v1[:i], true
			}
			var prefix [16]byte
			if a, ok := socket_parse_numeric(v1, unix.AF_INET6); ok {
				bits = 128
				prefix = a.As16()
				if !a.Is4In6() {
					continue
				}
				if hasSlash {
					n, err := strconv.ParseUint(cp, 10, 64)
					if err != nil {
						continue
					}
					bits = int(n)
				}
				if bits < 96 || bits > 128 {
					continue
				}
			} else if a4, ok := socket_parse_numeric(v1, unix.AF_INET); ok {
				b := a4.As4()
				copy(prefix[12:], b[:])
				if hasSlash {
					n, err := strconv.ParseUint(cp, 10, 64)
					if err != nil || n > 32 {
						continue
					}
					bits = int(n)
				}
				bits += 96
			} else {
				continue
			}
			v, err := strconv.ParseUint(val2, 10, 64)
			if err != nil || v > 0x7fffffff {
				continue
			}
			var mask uint32
			if bits != 96 {
				mask = 0xffffffff << uint(128-bits)
			}
			sl = append(sl, gaiScopeEntry{gai_be32(prefix[12:]) & mask, mask, int(v)})
			snull = snull || bits == 96
		}
	}
	// The lists are built in reverse of their lines, then each is sorted
	// with the most specific first (a stable sort).
	prep := func(l []gaiPrefixEntry, null bool, def int) []gaiPrefixEntry {
		if !null {
			l = append(l, gaiPrefixEntry{bits: 0, val: def})
		}
		sort.SliceStable(l, func(i, j int) bool { return l[i].bits > l[j].bits })
		return l
	}
	if len(ll) > 0 {
		labels = prep(ll, lnull, 1)
	}
	if len(pl) > 0 {
		precedence = prep(pl, pnull, 40)
	}
	if len(sl) > 0 {
		if !snull {
			sl = append(sl, gaiScopeEntry{0, 0, 14})
		}
		sort.SliceStable(sl, func(i, j int) bool { return sl[i].netmask > sl[j].netmask })
		scopes = sl
	}
}

func gai_get_scope(s gaiSockaddr) int {
	switch s.family {
	case unix.AF_INET6:
		a := s.v6()
		if !a.IsMulticast() {
			if a.IsLinkLocalUnicast() || a.IsLoopback() {
				return 2
			}
			if s.addr[0] == 0xfe && s.addr[1]&0xc0 == 0xc0 {
				return 5
			}
			return 14
		}
		return int(s.addr[1] & 0xf)
	case unix.AF_INET:
		v := gai_be32(s.addr[:4])
		for _, e := range gaiConf.scopes {
			if v&e.netmask == e.addr {
				return e.scope
			}
		}
		return 14
	}
	return 15
}

func gai_match_prefix(s gaiSockaddr, list []gaiPrefixEntry, def int) int {
	var addr [16]byte
	switch s.family {
	case unix.AF_INET:
		addr = gai_map_v4(s.addr[:4])
	case unix.AF_INET6:
		addr = s.addr
	default:
		return def
	}
	for _, e := range list {
		bits := e.bits
		i := 0
		for bits >= 8 {
			if e.prefix[i] != addr[i] {
				break
			}
			i++
			bits -= 8
		}
		if i >= 16 {
			// All 16 bytes matched: C reads past the address here, and
			// 0xff00 >> 0 masks the byte away, so the entry matches.
			return e.val
		}
		if bits < 8 {
			mask := byte((int(0xff00) >> uint(bits)) & 0xff)
			if e.prefix[i]&mask == addr[i]&mask {
				return e.val
			}
		}
	}
	return def
}

// gai_fls is fls: the number of leading zero bits.
func gai_fls(a uint32) int {
	n := 0
	for mask := uint32(1) << 31; n < 32; mask >>= 1 {
		if a&mask != 0 {
			break
		}
		n++
	}
	return n
}

// gaiSortResult is a struct sort_result.
type gaiSortResult struct {
	dest      gaiSockaddr
	src       gaiSockaddr
	gotSource bool
	flags     uint8
	prefixlen uint8
	index     uint32
	native    int
}

var gaiLinks struct {
	once   sync.Once
	native map[uint32]bool
}

// gai_native is the check of __check_native: an interface is native unless
// it is a tunnel (ARPHRD_TUNNEL, ARPHRD_TUNNEL6 or ARPHRD_SIT).
func gai_native(index uint32) (bool, bool) {
	gaiLinks.once.Do(func() {
		gaiLinks.native = map[uint32]bool{}
		rib, err := syscall.NetlinkRIB(syscall.RTM_GETLINK, syscall.AF_UNSPEC)
		if err != nil {
			return
		}
		msgs, err := syscall.ParseNetlinkMessage(rib)
		if err != nil {
			return
		}
		for _, m := range msgs {
			if m.Header.Type != syscall.RTM_NEWLINK || len(m.Data) < syscall.SizeofIfInfomsg {
				continue
			}
			ifim := (*syscall.IfInfomsg)(unsafe.Pointer(&m.Data[0]))
			t := ifim.Type
			gaiLinks.native[uint32(ifim.Index)] = t != 769 && t != 768 && t != 776
		}
	})
	n, ok := gaiLinks.native[index]
	return n, ok
}

// gai_rfc3484_sort is rfc3484_sort: it reports whether result a goes before
// result b. The order of the entries (the index) is the last rule.
func gai_rfc3484_cmp(r []gaiSortResult, i1, i2 int) int {
	a1, a2 := &r[i1], &r[i2]
	// Rule 1: avoid unusable destinations.
	if a1.gotSource && !a2.gotSource {
		return -1
	}
	if !a1.gotSource && a2.gotSource {
		return 1
	}
	// Rule 2: prefer matching scope.
	d1, d2 := gai_get_scope(a1.dest), gai_get_scope(a2.dest)
	if a1.gotSource {
		s1, s2 := gai_get_scope(a1.src), gai_get_scope(a2.src)
		if d1 == s1 && d2 != s2 {
			return -1
		}
		if d1 != s1 && d2 == s2 {
			return 1
		}
	}
	// Rule 3: avoid deprecated addresses.
	if a1.gotSource {
		if a1.flags&gaiIn6aiDeprecated == 0 && a2.flags&gaiIn6aiDeprecated != 0 {
			return -1
		}
		if a1.flags&gaiIn6aiDeprecated != 0 && a2.flags&gaiIn6aiDeprecated == 0 {
			return 1
		}
	}
	// Rule 4: prefer home addresses.
	if a1.gotSource {
		if a1.flags&gaiIn6aiHome == 0 && a2.flags&gaiIn6aiHome != 0 {
			return 1
		}
		if a1.flags&gaiIn6aiHome != 0 && a2.flags&gaiIn6aiHome == 0 {
			return -1
		}
	}
	// Rule 5: prefer matching label.
	if a1.gotSource {
		dl1, sl1 := gai_match_prefix(a1.dest, gaiConf.labels, 0x7fffffff), gai_match_prefix(a1.src, gaiConf.labels, 0x7fffffff)
		dl2, sl2 := gai_match_prefix(a2.dest, gaiConf.labels, 0x7fffffff), gai_match_prefix(a2.src, gaiConf.labels, 0x7fffffff)
		if dl1 == sl1 && dl2 != sl2 {
			return -1
		}
		if dl1 != sl1 && dl2 == sl2 {
			return 1
		}
	}
	// Rule 6: prefer higher precedence.
	p1, p2 := gai_match_prefix(a1.dest, gaiConf.precedence, 0), gai_match_prefix(a2.dest, gaiConf.precedence, 0)
	if p1 > p2 {
		return -1
	}
	if p1 < p2 {
		return 1
	}
	// Rule 7: prefer native transport.
	if a1.gotSource && a1.index != a2.index {
		n1, n2 := a1.native, a2.native
		if n1 == -1 || n2 == -1 {
			if n1 == -1 {
				n1 = 0
				if v, ok := gai_native(a1.index); ok && v {
					n1 = 1
				}
			}
			if n2 == -1 {
				n2 = 0
				if v, ok := gai_native(a2.index); ok && v {
					n2 = 1
				}
			}
			for k := range r {
				if r[k].index == a1.index && a1.native == -1 {
					r[k].native = n1
				} else if r[k].index == a2.index && a2.native == -1 {
					r[k].native = n2
				}
			}
		}
		if n1 != 0 && n2 == 0 {
			return -1
		}
		if n1 == 0 && n2 != 0 {
			return 1
		}
	}
	// Rule 8: prefer smaller scope.
	if d1 < d2 {
		return -1
	}
	if d1 > d2 {
		return 1
	}
	// Rule 9: use longest matching prefix.
	if a1.gotSource && a1.dest.family == a2.dest.family {
		bit1, bit2 := 0, 0
		if a1.dest.family == unix.AF_INET {
			net := func(a *gaiSortResult) int {
				dst, src := gai_be32(a.dest.addr[:4]), gai_be32(a.src.addr[:4])
				mask := uint32(0xffffffff) << uint((32-int(a.prefixlen))&31)
				if src&mask == dst&mask {
					return gai_fls(dst ^ src)
				}
				return 0
			}
			bit1, bit2 = net(a1), net(a2)
		} else if a1.dest.family == unix.AF_INET6 {
			i := 0
			for ; i < 4; i++ {
				w := func(b [16]byte) uint32 { return gai_be32(b[i*4 : i*4+4]) }
				if w(a1.dest.addr) != w(a1.src.addr) || w(a2.dest.addr) != w(a2.src.addr) {
					break
				}
			}
			if i < 4 {
				w := func(b [16]byte) uint32 { return gai_be32(b[i*4 : i*4+4]) }
				bit1 = gai_fls(w(a1.dest.addr) ^ w(a1.src.addr))
				bit2 = gai_fls(w(a2.dest.addr) ^ w(a2.src.addr))
			}
		}
		if bit1 > bit2 {
			return -1
		}
		if bit1 < bit2 {
			return 1
		}
	}
	// Rule 10: leave the order unchanged.
	if i1 < i2 {
		return -1
	}
	return 1
}

// gai_source_address is try_connect: the source address the kernel would
// use for the destination, from the name of a connected datagram socket.
func gai_source_address(fd *int, af *int, ai *addrinfo) (gaiSockaddr, bool) {
	var to unix.Sockaddr
	if ai.ai_family == unix.AF_INET6 {
		sin6 := ai.ai_addr.in6()
		to = &unix.SockaddrInet6{Port: int(ntohs(sin6.Port)), ZoneId: sin6.Scope_id, Addr: sin6.Addr}
	} else {
		sin := ai.ai_addr.in()
		to = &unix.SockaddrInet4{Port: int(ntohs(sin.Port)), Addr: sin.Addr}
	}
	for {
		if *fd != -1 {
			if err := unix.Connect(*fd, to); err == nil {
				name, err := unix.Getsockname(*fd)
				if err == nil {
					var out gaiSockaddr
					switch n := name.(type) {
					case *unix.SockaddrInet4:
						out.family = unix.AF_INET
						copy(out.addr[:], n.Addr[:])
						return out, true
					case *unix.SockaddrInet6:
						out.family = unix.AF_INET6
						out.addr = n.Addr
						return out, true
					}
				}
			} else if err == unix.EAFNOSUPPORT && *af == unix.AF_INET6 && ai.ai_family == unix.AF_INET {
				// This could mean IPv6 sockets are IPv6-only.
				unix.Close(*fd)
				*af = unix.AF_INET
				nfd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
				if err != nil {
					nfd = -1
				}
				*fd = nfd
				continue
			}
		}
		return gaiSockaddr{}, false
	}
}

// gai_sort sorts the results by the rules of RFC 3484 as getaddrinfo does,
// with the source addresses from the kernel and the addresses of the
// interfaces.
func gai_sort(out []addrinfo, seen4, seen6 bool, in6ai []gaiIn6ai) []addrinfo {
	gaiConf.once.Do(gai_load_conf)
	byAddr := map[[16]byte]gaiIn6ai{}
	for _, a := range in6ai {
		if _, ok := byAddr[a.addr]; !ok {
			byAddr[a.addr] = a
		}
	}
	results := make([]gaiSortResult, len(out))
	fd, af := -1, unix.AF_UNSPEC
	for i := range out {
		q := &out[i]
		r := &results[i]
		r.native = -1
		r.index = 0xffffffff
		if q.ai_family == unix.AF_INET6 {
			r.dest = gaiSockaddr{family: unix.AF_INET6, addr: q.ai_addr.in6().Addr}
		} else {
			r.dest.family = unix.AF_INET
			copy(r.dest.addr[:], q.ai_addr.in().Addr[:])
		}
		if i > 0 && out[i-1].ai_family == q.ai_family && out[i-1].ai_addrlen == q.ai_addrlen &&
			bytes.Equal(out[i-1].ai_addr.bytes()[:q.ai_addrlen], q.ai_addr.bytes()[:q.ai_addrlen]) {
			p := results[i-1]
			r.src, r.gotSource, r.flags, r.prefixlen, r.index = p.src, p.gotSource, p.flags, p.prefixlen, p.index
			continue
		}
		// A datagram socket is connected only to find the source address.
		if fd == -1 || (af == unix.AF_INET && q.ai_family == unix.AF_INET6) {
			if fd != -1 {
				unix.Close(fd)
			}
			af = q.ai_family
			nfd, err := unix.Socket(af, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
			if err != nil {
				nfd = -1
			}
			fd = nfd
		} else {
			// Reset the connection: connect with AF_UNSPEC.
			var unspec unix.RawSockaddr
			unix.Syscall(unix.SYS_CONNECT, uintptr(fd), uintptr(unsafe.Pointer(&unspec)), unsafe.Sizeof(unspec))
		}
		src, ok := gai_source_address(&fd, &af, q)
		if !ok {
			continue
		}
		r.gotSource = true
		r.src = src
		if in6ai != nil {
			var key [16]byte
			if q.ai_family == unix.AF_INET && af == unix.AF_INET {
				if src.addr[0] == 127 {
					key = gai_map_v4([]byte{127, 0, 0, 1})
				} else {
					key = gai_map_v4(src.addr[:4])
				}
			} else {
				key = src.addr
			}
			if f, ok := byAddr[key]; ok {
				r.flags, r.prefixlen, r.index = f.flags, f.prefixlen, f.index
			}
		}
		if q.ai_family == unix.AF_INET && af == unix.AF_INET6 {
			// The socket is IPv6 and the request is for IPv4: the source
			// is the mapped address.
			var s4 gaiSockaddr
			s4.family = unix.AF_INET
			copy(s4.addr[:], src.addr[12:])
			r.src = s4
		}
	}
	if fd != -1 {
		unix.Close(fd)
	}
	order := make([]int, len(out))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return gai_rfc3484_cmp(results, order[a], order[b]) < 0 })
	sorted := make([]addrinfo, len(out))
	for i, k := range order {
		sorted[i] = out[k]
		sorted[i].ai_canonname = cstring{}
	}
	for _, q := range out {
		if !q.ai_canonname.isNULL() {
			sorted[0].ai_canonname = q.ai_canonname
		}
	}
	return sorted
}

// libc_getaddrinfo is getaddrinfo: it returns the results and 0, or the
// negative EAI_ code of glibc.
func libc_getaddrinfo(ts *ThreadState, node, service cstring, hints *addrinfo) ([]addrinfo, int) {
	if !node.isNULL() && node.s == "*" {
		node = cstring{}
	}
	if !service.isNULL() && service.s == "*" {
		service = cstring{}
	}
	if node.isNULL() && service.isNULL() {
		return nil, EAI_NONAME
	}
	h := addrinfo{ai_flags: AI_DEFAULT, ai_family: unix.AF_UNSPEC}
	if hints != nil {
		h = *hints
	}
	if h.ai_flags&^(AI_PASSIVE|AI_CANONNAME|AI_NUMERICHOST|AI_ADDRCONFIG|AI_V4MAPPED|
		AI_IDN|AI_CANONIDN|DEPRECATED_AI_IDN|AI_NUMERICSERV|AI_ALL) != 0 {
		return nil, EAI_BADFLAGS
	}
	if h.ai_flags&AI_CANONNAME != 0 && node.isNULL() {
		return nil, EAI_BADFLAGS
	}
	if h.ai_family != unix.AF_UNSPEC && h.ai_family != unix.AF_INET && h.ai_family != unix.AF_INET6 {
		return nil, EAI_FAMILY
	}

	var in6ai []gaiIn6ai
	var seen4, seen6 bool
	checked := false
	if h.ai_flags&AI_ADDRCONFIG != 0 {
		// The interfaces are asked every time, since new ones can be
		// added at any time.
		seen4, seen6, in6ai = gai_check_pf()
		checked = true
		if h.ai_family == unix.AF_UNSPEC && (seen4 || seen6) {
			if seen4 != seen6 {
				if seen4 {
					h.ai_family = unix.AF_INET
				} else {
					h.ai_family = unix.AF_INET6
				}
			}
		} else if (h.ai_family == unix.AF_INET && !seen4) || (h.ai_family == unix.AF_INET6 && !seen6) {
			return nil, EAI_NONAME
		}
	}

	var pservice *gaiService
	if !service.isNULL() && service.s != "" {
		s := gaiService{name: service.s}
		// strtoul: leading white space, a sign and the digits.
		t := strings.TrimLeft(service.s, " \t\n\v\f\r")
		neg := false
		if t != "" && (t[0] == '+' || t[0] == '-') {
			neg = t[0] == '-'
			t = t[1:]
		}
		n := 0
		for n < len(t) && t[n] >= '0' && t[n] <= '9' {
			n++
		}
		if n == 0 || n != len(t) {
			if h.ai_flags&AI_NUMERICSERV != 0 {
				return nil, EAI_NONAME
			}
			s.num = -1
		} else {
			v, err := strconv.ParseUint(t, 10, 64)
			if err != nil {
				v = 1<<64 - 1
			}
			if neg {
				v = -v
			}
			s.num = int32(uint32(v))
		}
		pservice = &s
	}

	out, naddrs, rc := gai_inet(node, pservice, h.ai_family, h.ai_socktype, h.ai_protocol, h.ai_flags)
	if rc != 0 {
		return nil, rc
	}
	if naddrs > 1 {
		if !checked {
			seen4, seen6, in6ai = gai_check_pf()
		}
		out = gai_sort(out, seen4, seen6, in6ai)
	}
	if len(out) == 0 {
		return nil, EAI_NONAME
	}
	return out, 0
}

// libc_gethostbyname is gethostbyname_r (AF_INET).
func libc_gethostbyname(ts *ThreadState, name string) (hostent, int) {
	h, _, herrno := nss_gethostbyname2(name, unix.AF_INET)
	return h, herrno
}

// libc_gethostbyaddr is gethostbyaddr_r.
func libc_gethostbyaddr(ts *ThreadState, addr []byte, family int) (hostent, int) {
	return nss_gethostbyaddr(addr, family)
}

// gai_domain is nrl_domainname_core: the domain of the host that NI_NOFQDN
// cuts from names, from "localhost", then the host name, and then the name
// of the loopback address.
func gai_domain() string {
	if h, e := libc_gethostbyname(nil, "localhost"); e == 0 {
		if i := strings.IndexByte(h.h_name, '.'); i >= 0 {
			return h.h_name[i+1:]
		}
	}
	var uts unix.Utsname
	if unix.Uname(&uts) == nil {
		node := string(uts.Nodename[:bytes.IndexByte(uts.Nodename[:], 0)])
		if i := strings.IndexByte(node, '.'); i >= 0 {
			return node[i+1:]
		}
		if h, e := libc_gethostbyname(nil, node); e == 0 {
			if i := strings.IndexByte(h.h_name, '.'); i >= 0 {
				return h.h_name[i+1:]
			}
		}
	}
	if h, e := libc_gethostbyaddr(nil, []byte{127, 0, 0, 1}, unix.AF_INET); e == 0 {
		if i := strings.IndexByte(h.h_name, '.'); i >= 0 {
			return h.h_name[i+1:]
		}
	}
	return ""
}

// libc_getnameinfo is getnameinfo for an AF_INET or AF_INET6 address: the
// host and the service as strings, or the negative EAI_ code.
func libc_getnameinfo(ts *ThreadState, addr *sock_addr_t, addrlen socklen_t, hostlen, servlen, flags int) (string, string, int) {
	if flags&^(NI_NUMERICHOST|NI_NUMERICSERV|NI_NOFQDN|NI_NAMEREQD|NI_DGRAM|NI_IDN|DEPRECATED_NI_IDN) != 0 {
		return "", "", EAI_BADFLAGS
	}
	if addr == nil || addrlen < 2 {
		return "", "", EAI_FAMILY
	}
	family := int(sockaddr_family(addr))
	switch family {
	case unix.AF_INET:
		if addrlen < unix.SizeofSockaddrInet4 {
			return "", "", EAI_FAMILY
		}
	case unix.AF_INET6:
		if addrlen < unix.SizeofSockaddrInet6 {
			return "", "", EAI_FAMILY
		}
	default:
		return "", "", EAI_FAMILY
	}

	var host, serv string
	var port uint16
	if hostlen > 0 {
		var raw []byte
		var scope uint32
		if family == unix.AF_INET6 {
			a := addr.in6()
			raw, scope, port = append([]byte(nil), a.Addr[:]...), a.Scope_id, ntohs(a.Port)
		} else {
			a := addr.in()
			raw, port = append([]byte(nil), a.Addr[:]...), ntohs(a.Port)
		}
		named := false
		if flags&NI_NUMERICHOST == 0 {
			h, herrno := libc_gethostbyaddr(ts, raw, family)
			if herrno == 0 {
				name := h.h_name
				if flags&NI_NOFQDN != 0 {
					if d := gai_domain(); d != "" {
						if i := strings.Index(name, d); i > 0 && name[i-1] == '.' {
							name = name[:i-1]
						}
					}
				}
				if len(name)+1 > hostlen {
					return "", "", EAI_OVERFLOW
				}
				host, named = name, true
			} else if herrno == NETDB_INTERNAL {
				return "", "", EAI_SYSTEM
			} else if herrno == TRY_AGAIN {
				return "", "", EAI_AGAIN
			}
		}
		if !named {
			if flags&NI_NAMEREQD != 0 {
				return "", "", EAI_NONAME
			}
			var ip netip.Addr
			if family == unix.AF_INET6 {
				ip = netip.AddrFrom16([16]byte(raw))
			} else {
				ip = netip.AddrFrom4([4]byte(raw))
			}
			host = ip.String()
			if family == unix.AF_INET6 && scope != 0 {
				suffix := "%" + strconv.FormatUint(uint64(scope), 10)
				if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() {
					if name, ok := libc_if_indextoname(ts, scope); ok {
						suffix = "%" + name
					}
				}
				host += suffix
			}
			if len(host)+1 > hostlen {
				return "", "", EAI_OVERFLOW
			}
		}
	}
	if servlen > 0 {
		if family == unix.AF_INET6 {
			port = ntohs(addr.in6().Port)
		} else {
			port = ntohs(addr.in().Port)
		}
		serv = strconv.Itoa(int(port))
		if flags&NI_NUMERICSERV == 0 {
			proto := "tcp"
			if flags&NI_DGRAM != 0 {
				proto = "udp"
			}
			if s := socket_service_name_by_port(int(port), proto); s != "" {
				serv = s
			}
		}
		if len(serv)+1 > servlen {
			return "", "", EAI_OVERFLOW
		}
	}
	return host, serv, 0
}

// gai_strerror is gai_strerror (sysdeps/posix/gai_strerror-strs.h).
func gai_strerror(error int) string {
	switch error {
	case 0:
		return "Success"
	case EAI_ADDRFAMILY:
		return "Address family for hostname not supported"
	case EAI_AGAIN:
		return "Temporary failure in name resolution"
	case EAI_BADFLAGS:
		return "Bad value for ai_flags"
	case EAI_FAIL:
		return "Non-recoverable failure in name resolution"
	case EAI_FAMILY:
		return "ai_family not supported"
	case EAI_MEMORY:
		return "Memory allocation failure"
	case EAI_NODATA:
		return "No address associated with hostname"
	case EAI_NONAME:
		return "Name or service not known"
	case EAI_SERVICE:
		return "Servname not supported for ai_socktype"
	case EAI_SOCKTYPE:
		return "ai_socktype not supported"
	case EAI_SYSTEM:
		return "System error"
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
	case EAI_OVERFLOW:
		return "Result too large for supplied buffer"
	default:
		return "Unknown error"
	}
}

// hstrerror is hstrerror (resolv/herror.c).
func hstrerror(h_error int) string {
	switch h_error {
	case NETDB_INTERNAL:
		return "Resolver internal error"
	case NETDB_SUCCESS:
		return "Resolver Error 0 (no error)"
	case HOST_NOT_FOUND:
		return "Unknown host"
	case TRY_AGAIN:
		return "Host name lookup failure"
	case NO_RECOVERY:
		return "Unknown server error"
	case NO_DATA:
		return "No address associated with name"
	default:
		return "Unknown resolver error"
	}
}
