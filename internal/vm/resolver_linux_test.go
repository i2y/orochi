//go:build linux

// Tests of name resolution. They use files and a DNS server of their own, on
// the loopback interface, and need neither a network nor root.

package vm

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

/* --- fixtures ------------------------------------------------------------------ */

// test_resolver is a resolver with files in a directory of its own.
type test_resolver struct {
	*resolver
	t   testing.TB
	dir string
	env map[string]string
}

func new_test_resolver(t testing.TB) *test_resolver {
	r := &test_resolver{t: t, dir: t.TempDir(), env: map[string]string{}}
	path := func(name string) string { return filepath.Join(r.dir, name) }
	r.resolver = &resolver{
		nsswitchPath: path("nsswitch.conf"), hostsPath: path("hosts"), hostConfPath: path("host.conf"),
		resolvPath: path("resolv.conf"), gaiPath: path("gai.conf"), servicesPath: path("services"),
		protocolsPath: path("protocols"), passwdPath: path("passwd"), groupPath: path("group"),
		getenv:   func(name string) (string, bool) { v, ok := r.env[name]; return v, ok },
		hostname: func() (string, error) { return "me.own.test", nil },
	}
	return r
}

func (r *test_resolver) write(name, content string) {
	r.t.Helper()
	if err := os.WriteFile(filepath.Join(r.dir, name), []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *test_resolver) lookup() *name_lookup { return r.begin(&ThreadState{}) }

// resolve calls getaddrinfo for stream sockets and writes the result down:
// the addresses, "=" with the canonical name when there is one, or the
// error.
func (r *test_resolver) resolve(node string, family, flags int) string {
	l := r.lookup()
	res, eai := l.getaddrinfo(cstr(node), cstring{}, &addrinfo{ai_family: family, ai_socktype: unix.SOCK_STREAM, ai_flags: flags})
	if eai == EAI_SYSTEM {
		return fmt.Sprintf("errno %d", l.ts.errno)
	}
	if eai != 0 {
		return gai_strerror(eai)
	}
	var out []string
	for i, ai := range res {
		a, _ := sandbox_sockaddr_ip(ai.ai_addr)
		s := a.String()
		if ai.ai_family == unix.AF_INET6 {
			// The address as the kernel gets it.
			s = netip.AddrFrom16(ai.ai_addr.in6().Addr).String()
			if scope := ai.ai_addr.in6().Scope_id; scope != 0 {
				s += fmt.Sprintf("%%%d", scope)
			}
		}
		out = append(out, s)
		if (i == 0) != (flags&AI_CANONNAME != 0) && !ai.ai_canonname.isNULL() {
			r.t.Errorf("%q: result %d has the canonical name %q", node, i, ai.ai_canonname.s)
		}
	}
	s := strings.Join(out, " ")
	if !res[0].ai_canonname.isNULL() {
		s += " =" + res[0].ai_canonname.s
	}
	return s
}

func (r *test_resolver) check(node string, family, flags int, want string) {
	r.t.Helper()
	if got := r.resolve(node, family, flags); got != want {
		r.t.Errorf("getaddrinfo(%q, family %d, flags %#x):\n got  %s\n want %s", node, family, flags, got, want)
	}
}

func host_text(h hostent, herr int) string {
	if herr != 0 {
		return hstrerror(herr)
	}
	var addrs []string
	for _, b := range h.h_addr_list {
		a, _ := netip.AddrFromSlice(b)
		addrs = append(addrs, a.String())
	}
	return fmt.Sprintf("%s %q %s", h.h_name, h.h_aliases, strings.Join(addrs, " "))
}

/* --- the files ------------------------------------------------------------------- */

func TestResolverHostsFile(t *testing.T) {
	r := new_test_resolver(t)
	r.write("nsswitch.conf", "hosts: files\n")
	r.write("host.conf", "multi on\n")
	r.write("hosts", "# comment\n"+
		"10.1.0.1 plain\n"+
		"\t10.1.0.2\tTabbed  deux   # comment\n"+
		"10.1.0.3 crlf\r\n"+
		"010.1.0.4 zero\n10.1.5 short\n0x0a.1.0.6 hex\nfe80::5%lo scoped\nnothost\n"+
		"10.1.0.7 many one\n2001:db8::7 many\n10.1.0.8 Many two\n10.1.0.9 other many\n"+
		"::1 six\n"+
		"10.1.0.10\n"+
		"10.1.0.11 nul\x00cut\n"+
		"::ffff:10.1.0.13 mapped\n::ffff:10.1.0.14 mixed\n2001:db8::14 mixed\n10.1.0.15 mixed\n"+
		"10.1.0.12 last")
	const v4, v6, any, canon = unix.AF_INET, unix.AF_INET6, unix.AF_UNSPEC, AI_CANONNAME
	for _, c := range []struct {
		name          string
		family, flags int
		want          string
	}{
		{"plain", any, canon, "10.1.0.1 =plain"},
		{"PLAIN", v4, 0, "10.1.0.1"},
		{"plain.", any, 0, "Name or service not known"},
		{"deux", any, canon, "10.1.0.2 =Tabbed"},
		{"comment", any, 0, "Name or service not known"},
		{"crlf", any, canon, "10.1.0.3 =crlf"},
		{"zero", any, 0, "Name or service not known"},
		{"short", any, 0, "Name or service not known"},
		{"hex", any, 0, "Name or service not known"},
		{"scoped", any, 0, "Name or service not known"},
		{"nothost", any, 0, "Name or service not known"},
		{"many", v6, canon, "2001:db8::7 =many"},
		{"six", v4, 0, "127.0.0.1"},
		{"six", v6, 0, "::1"},
		{"plain", v6, 0, "Name or service not known"},
		{"plain", v6, AI_V4MAPPED, "::ffff:10.1.0.1"},
		{"mapped", v4, 0, "10.1.0.13"},
		{"mapped", v6, 0, "::ffff:10.1.0.13"},
		{"mapped", v6, AI_V4MAPPED, "Name or service not known"},
		{"mixed", v6, AI_V4MAPPED, "2001:db8::14"},
		{"nul", any, canon, "10.1.0.11 =nul"},
		{"nulcut", any, 0, "Name or service not known"},
		{"", any, 0, "10.1.0.10"},
		{"last", any, canon, "10.1.0.12 =last"},
	} {
		r.check(c.name, c.family, c.flags, c.want)
	}

	l := r.lookup()
	many, herr := l.gethostbyname("MANY")
	if got, want := host_text(many, herr), `many ["one" "two" "Many" "many" "other"] 10.1.0.7 10.1.0.8 10.1.0.9`; got != want {
		t.Errorf("gethostbyname with multi on:\n got  %s\n want %s", got, want)
	}
	for addr, want := range map[string]string{
		"10.1.0.2":         `Tabbed ["deux"] 10.1.0.2`,
		"::ffff:10.1.0.2":  `Tabbed ["deux"] ::ffff:10.1.0.2`,
		"127.0.0.1":        `six [] 127.0.0.1`,
		"::1":              `six [] ::1`,
		"::ffff:127.0.0.1": "Unknown host",
		"10.9.9.9":         "Unknown host",
	} {
		a := netip.MustParseAddr(addr)
		family := v4
		if a.Is6() {
			family = v6
		}
		if got := host_text(l.gethostbyaddr(a.AsSlice(), family)); got != want {
			t.Errorf("gethostbyaddr(%s):\n got  %s\n want %s", addr, got, want)
		}
	}

	// The process reads host.conf once, and the hosts file every time.
	r.write("host.conf", "multi off\n")
	r.write("hosts", "10.1.0.21 many\n10.1.0.22 many\n")
	if got := len(strings.Fields(r.resolve("many", v4, 0))); got != 2 {
		t.Errorf("%d addresses after the files changed, want 2", got)
	}
	r = new_test_resolver(t)
	r.write("nsswitch.conf", "hosts: files\n")
	r.write("hosts", "10.1.0.21 many\n10.1.0.22 many\n")
	r.check("many", v4, 0, "10.1.0.21")
}

func TestResolverHostConf(t *testing.T) {
	for _, c := range []struct {
		content string
		env     map[string]string
		want    bool
	}{
		{"", nil, false},
		{"multi on\n", nil, true},
		{" MULTI\tOn # yes", nil, true},
		{"multi on\nmulti off\n", nil, false},
		{"multi on\nmulti bogus\nbogus\n", nil, true},
		{"order hosts,bind\ntrim .example\n", nil, false},
		{"multi on\n", map[string]string{"RESOLV_MULTI": "off"}, false},
		{"multi on\n", map[string]string{"RESOLV_MULTI": "?"}, true},
		{"multi on\n", map[string]string{"RESOLV_HOST_CONF": "/nonexistent"}, false},
	} {
		r := new_test_resolver(t)
		r.write("host.conf", c.content)
		if c.env != nil {
			r.env = c.env
		}
		if got := r.lookup().host_conf_multi(); got != c.want {
			t.Errorf("%q with %v: multi is %v", c.content, c.env, got)
		}
	}
}

func TestResolverNsswitch(t *testing.T) {
	// The sources with the actions that are not the default ones: a letter
	// for the status, and what to do.
	text := func(sources []name_source) string {
		var out []string
		for _, s := range sources {
			def := new_name_source("")
			item := s.name
			for i, a := range s.actions {
				if a != def.actions[i] {
					item += fmt.Sprintf("/%c%c", "SNUT"[i], "crm"[a])
				}
			}
			out = append(out, item)
		}
		return strings.Join(out, " ")
	}
	for _, c := range []struct{ content, want string }{
		{"hosts: files dns\n", "files dns"},
		{"hosts:files\tdns \r\n", "files dns"},
		{"  hosts : dns\n", "dns"},
		{"hosts dns\n", "dns"},
		{"HOSTS: dns\n", "files dns"},
		{"hostsx: dns\n", "files dns"},
		{"#hosts: nis\nhosts: dns\n", "dns"},
		{"hosts: nis\nhosts: dns\npasswd: [\n", "dns"},
		{"hosts: nis", "files dns"},
		{"", "files dns"},
		{"hosts:\n", ""},
		{"hosts: files # dns\n", "files # dns"},
		{"hosts: files [NOTFOUND=return] dns\n", "files/Nr dns"},
		{"hosts: files[ notfound = Return UNAVAIL=RETURN ]dns\n", "files/Nr/Ur dns"},
		{"hosts: files [!SUCCESS=return] dns\n", "files/Nr/Ur/Tr dns"},
		{"hosts: files [!NOTFOUND=continue] dns\n", "files/Sc dns"},
		{"hosts: files [SUCCESS=merge] dns\n", "files/Sm dns"},
		{"hosts: files [NOTFOUND=return NOTFOUND=continue] dns\n", "files dns"},
		{"hosts: files [NOTFOUND=return] [NOTFOUND=continue] dns\n", "files/Nr"},
		{"hosts: [NOTFOUND=return] files\n", ""},
		{"hosts: files [NOTFOUND=return dns\n", "EINVAL"},
		{"hosts: files [] dns\n", "EINVAL"},
		{"hosts: files [NOTFOUND] dns\n", "EINVAL"},
		{"hosts: files [NOTFOUND=] dns\n", "EINVAL"},
		{"hosts: files [BOGUS=return] dns\n", "EINVAL"},
		{"hosts: files [NOTFOUND=bogus] dns\n", "EINVAL"},
		{"hosts: files [! NOTFOUND=return] dns\n", "EINVAL"},
	} {
		r := new_test_resolver(t)
		r.write("nsswitch.conf", c.content)
		sources, errno := r.lookup().host_sources()
		got := text(sources)
		if errno != 0 {
			got = unix.ErrnoName(unix.Errno(errno))
		}
		if got != c.want {
			t.Errorf("%q: got %q, want %q", c.content, got, c.want)
		}
	}

	r := new_test_resolver(t)
	r.write("hosts", "10.1.0.1 h\n")
	r.check("h", 0, 0, "10.1.0.1") // without the file
	r.write("nsswitch.conf", "hosts: nis [UNAVAIL=return] files\n")
	r.check("h", 0, 0, "errno 16")
	r.check("h", unix.AF_INET, 0, "Name or service not known")
	r.write("nsswitch.conf", "hosts: files [\n")
	r.check("h", 0, 0, "Name or service not known")
	r.check("h", unix.AF_INET, 0, "errno 22")
	r.write("nsswitch.conf", "hosts: nis files mdns4\n")
	r.check("h", 0, 0, "10.1.0.1")
	r.check("nosuch", 0, 0, "Name or service not known")
}

func TestResolverServices(t *testing.T) {
	r := new_test_resolver(t)
	r.write("services", "# comment\n"+
		"http 80/tcp www # alias\n"+
		"domain 53/tcp\ndomain 53/udp\n"+
		"hex 0x50/tcp\noct 010/tcp\nplus +81/tcp\nbig 70000/tcp\n"+
		"neg -5/tcp\nbin 0b1/tcp\nnoproto 7\nword x/tcp\n"+
		"twice 1000/tcp\ntwice 1001/tcp\n"+
		"assoc 7006/sctp\nupper 90/TCP\n"+
		"last 99/tcp")
	const stream, dgram, raw = unix.SOCK_STREAM, unix.SOCK_DGRAM, unix.SOCK_RAW
	for _, c := range []struct {
		service        string
		socktype, prot int
		flags          int
		want           string
	}{
		{"80", 0, 0, 0, "1/6:80 2/17:80 3/0:80"},
		{"", 0, 0, 0, "1/6:0 2/17:0 3/0:0"},
		{" +80", stream, 0, AI_NUMERICSERV, "1/6:80"},
		{"65616", stream, 0, 0, "1/6:80"},
		{"-1", stream, 0, 0, "Servname not supported for ai_socktype"},
		{"-1", stream, unix.IPPROTO_UDP, 0, "ai_socktype not supported"},
		{"4294967295", stream, 0, 0, "Servname not supported for ai_socktype"},
		{"99999999999999999999", stream, 0, 0, "Servname not supported for ai_socktype"},
		{"http", 0, 0, 0, "1/6:80"},
		{"www", stream, 0, 0, "1/6:80"},
		{"http", stream, 0, AI_NUMERICSERV, "Name or service not known"},
		{"HTTP", 0, 0, 0, "Servname not supported for ai_socktype"},
		{"http", dgram, 0, 0, "Servname not supported for ai_socktype"},
		{"http", raw, 0, 0, "Servname not supported for ai_socktype"},
		{"80", raw, 0, 0, "Servname not supported for ai_socktype"},
		{"80 ", stream, 0, 0, "Servname not supported for ai_socktype"},
		{"domain", 0, 0, 0, "1/6:53 2/17:53"},
		{"assoc", 0, 0, 0, "1/132:7006 5/132:7006"},
		{"hex", stream, 0, 0, "1/6:80"},
		{"oct", stream, 0, 0, "1/6:8"},
		{"plus", stream, 0, 0, "1/6:81"},
		{"big", stream, 0, 0, "1/6:4464"},
		{"neg", stream, 0, 0, "Servname not supported for ai_socktype"},
		{"bin", stream, 0, 0, "Servname not supported for ai_socktype"},
		{"noproto", 0, 0, 0, "Servname not supported for ai_socktype"},
		{"twice", stream, 0, 0, "1/6:1000"},
		{"upper", 0, 0, 0, "Servname not supported for ai_socktype"},
		{"last", stream, 0, 0, "1/6:99"},
		{"80", 0, unix.IPPROTO_UDP, 0, "2/17:80"},
		{"80", 0, unix.IPPROTO_SCTP, 0, "1/132:80"},
		{"80", unix.SOCK_SEQPACKET, 0, 0, "5/132:80"},
		{"", 0, 99, 0, "3/99:0"},
		{"80", stream, unix.IPPROTO_UDP, 0, "ai_socktype not supported"},
		{"80", unix.SOCK_RDM, 0, 0, "ai_socktype not supported"},
	} {
		sockets, eai := r.lookup().sockets_for(cstr(c.service), c.flags, c.socktype, c.prot)
		var out []string
		for _, s := range sockets {
			out = append(out, fmt.Sprintf("%d/%d:%d", s.socktype, s.protocol, s.port))
		}
		got := strings.Join(out, " ")
		if eai != 0 {
			got = gai_strerror(eai)
		}
		if got != c.want {
			t.Errorf("service %q, type %d, protocol %d: got %s, want %s", c.service, c.socktype, c.prot, got, c.want)
		}
	}
	l := r.lookup()
	for _, c := range []struct {
		port     uint16
		protocol string
		want     string
	}{{80, "tcp", "http"}, {80, "udp", ""}, {53, "udp", "domain"}, {4464, "tcp", "big"}, {99, "tcp", "last"}, {90, "tcp", ""}} {
		if got := l.service_name(c.port, c.protocol); got != c.want {
			t.Errorf("port %d/%s: got %q, want %q", c.port, c.protocol, got, c.want)
		}
	}
	r.write("services", "http 8080/tcp\n") // read again
	if got := r.lookup().service_ports("http"); !reflect.DeepEqual(got, map[string]uint16{"tcp": 8080}) {
		t.Errorf("after a change of the file: %v", got)
	}
}

func TestResolverResolvConf(t *testing.T) {
	text := func(c *dns_config) string {
		var servers []string
		for _, s := range c.servers {
			servers = append(servers, s.Addr().String())
		}
		s := fmt.Sprintf("%s %q ndots:%d timeout:%d attempts:%d", strings.Join(servers, ","), c.search, c.ndots, c.timeout, c.attempts)
		for _, o := range []struct {
			set  bool
			name string
		}{{c.rotate, "rotate"}, {c.edns0, "edns0"}, {c.trustAD, "trust-ad"}, {c.useTCP, "use-vc"}, {c.oneByOne, "single"}, {c.noAAAA, "no-aaaa"}} {
			if o.set {
				s += " " + o.name
			}
		}
		return s
	}
	const rest = " ndots:1 timeout:5 attempts:2"
	for _, c := range []struct {
		content string
		env     map[string]string
		want    string
	}{
		{"", nil, `127.0.0.1 ["own.test"]` + rest},
		{"nameserver 10.0.0.1\nnameserver bogus\nnameserver ::1\nnameserver 10.3 x\nnameserver 10.0.0.4\n", nil, `10.0.0.1,::1,10.0.0.3 ["own.test"]` + rest},
		{"nameserver 10.0.0.1:53\nnameserver 10.0.0.1#c\nNAMESERVER 10.0.0.1\n nameserver 10.0.0.1\nnameserver 10.0.0.1\r\n", nil, `127.0.0.1 ["own.test"]` + rest},
		{"nameserver fe80::1%1", nil, `fe80::1%1 ["own.test"]` + rest},
		{"search a.test b.test.\n", nil, `127.0.0.1 ["a.test" "b.test"]` + rest},
		{"search a.test\ndomain b.test c.test\n", nil, `127.0.0.1 ["b.test"]` + rest},
		{"search .\n", nil, `127.0.0.1 [""]` + rest},
		{"search a.test\nsearch\nsearch \n", nil, `127.0.0.1 ["a.test"]` + rest},
		{"options ndots:3 timeout:7 attempts:4 rotate edns0\noptions trust-ad use-vc single-request no-aaaa bogus\n", nil,
			`127.0.0.1 ["own.test"] ndots:3 timeout:7 attempts:4 rotate edns0 trust-ad use-vc single no-aaaa`},
		{"options ndots:99 timeout:99999 attempts:99\n", nil, `127.0.0.1 ["own.test"] ndots:15 timeout:30 attempts:5`},
		{"options ndots:-1 timeout:x attempts\n", nil, `127.0.0.1 ["own.test"] ndots:15 timeout:0 attempts:2`},
		{"options ndots: 2 timeout: +3x attempts:-1\n", nil, `127.0.0.1 ["own.test"] ndots:2 timeout:3 attempts:-1`},
		{"search a.test\noptions ndots:3\n", map[string]string{"LOCALDOMAIN": "x.test  y.test", "RES_OPTIONS": "ndots:2 edns0"},
			`127.0.0.1 ["x.test" "y.test"] ndots:2 timeout:5 attempts:2 edns0`},
		{"search a.test\n", map[string]string{"LOCALDOMAIN": ""}, `127.0.0.1 []` + rest},
		{"search a.test\n", map[string]string{"LOCALDOMAIN": " x.test\ty.test.\nz.test"}, `127.0.0.1 ["" "x.test" "y.test"]` + rest},
	} {
		r := new_test_resolver(t)
		r.write("resolv.conf", c.content)
		if c.env != nil {
			r.env = c.env
		}
		if got := text(r.lookup().dns_settings()); got != c.want {
			t.Errorf("%q with %v:\n got  %s\n want %s", c.content, c.env, got, c.want)
		}
	}

	r := new_test_resolver(t)
	r.write("resolv.conf", "nameserver 10.0.0.1\noptions no-reload\n")
	first := text(r.lookup().dns_settings())
	r.write("resolv.conf", "nameserver 10.0.0.2\n")
	if got := text(r.lookup().dns_settings()); got != first {
		t.Errorf("with no-reload: %s after a change, before it %s", got, first)
	}
}

// TestResolverOddFiles checks that a lookup ends, and finds what it can,
// whatever the files are and hold.
func TestResolverOddFiles(t *testing.T) {
	binaryBytes := make([]byte, 256*50)
	for i := range binaryBytes {
		binaryBytes[i] = byte(i)
	}
	contents := map[string]string{
		"empty":     "",
		"binary":    string(binaryBytes),
		"zeros":     strings.Repeat("\x00", 100000),
		"long line": strings.Repeat("a", 3<<20) + "\n",
		"long word": "a" + strings.Repeat("b", 900000) + " x\n",
		"brackets":  "hosts: " + strings.Repeat("[", 100000) + "\n",
		"newlines":  strings.Repeat("\n", 100000),
	}
	files := []string{"nsswitch.conf", "hosts", "resolv.conf", "host.conf", "gai.conf", "services"}
	prepare := func() *test_resolver {
		r := new_test_resolver(t)
		r.dnsPort = 1 // where nothing listens
		r.write("nsswitch.conf", "hosts: files\n")
		r.write("hosts", "10.0.0.1 h\n2001:db8::1 h\n")
		r.write("host.conf", "multi on\n")
		r.write("resolv.conf", "options attempts:1 timeout:1\n")
		r.write("services", "http 80/tcp\n")
		return r
	}
	use := func(r *test_resolver) {
		l := r.lookup()
		l.getaddrinfo(cstr("h"), cstr("http"), &addrinfo{ai_flags: AI_CANONNAME})
		l.getaddrinfo(cstr("nosuch"), cstring{}, nil)
		l.gethostbyname("h")
		l.gethostbyaddr([]byte{10, 0, 0, 1}, unix.AF_INET)
		sa, salen, _ := target_address{addr: netip.MustParseAddr("10.0.0.1")}.sockaddr(80)
		l.getnameinfo(sa, salen, NI_MAXHOST, NI_MAXSERV, NI_NOFQDN)
	}
	for _, file := range files {
		for name, content := range contents {
			r := prepare()
			r.write(file, content)
			use(r)
			if file != "nsswitch.conf" && file != "hosts" {
				if got := r.resolve("h", unix.AF_INET, 0); got != "10.0.0.1" {
					t.Errorf("%s is %s: h is %s", file, name, got)
				}
			}
			// What can be read still counts.
			good := map[string]string{"hosts": "10.0.0.1 h\n", "nsswitch.conf": "hosts: files\n"}[file]
			if good != "" && name != "brackets" {
				r = prepare()
				r.write(file, content+"\n"+good)
				if got := r.resolve("h", unix.AF_INET, 0); got != "10.0.0.1" {
					t.Errorf("%s is %s and a good line: h is %s", file, name, got)
				}
			}
		}
		path := func(r *test_resolver) string {
			p := filepath.Join(r.dir, file)
			if err := os.RemoveAll(p); err != nil {
				t.Fatal(err)
			}
			return p
		}
		for name, make := range map[string]func(p string) error{
			"missing":     func(p string) error { return nil },
			"a directory": func(p string) error { return os.Mkdir(p, 0o755) },
			"a FIFO":      func(p string) error { return unix.Mkfifo(p, 0o644) },
			"/dev/zero":   func(p string) error { return os.Symlink("/dev/zero", p) },
			"a loop":      func(p string) error { return os.Symlink(p, p) },
			"not readable": func(p string) error {
				return os.WriteFile(p, nil, 0)
			},
		} {
			r := prepare()
			if err := make(path(r)); err != nil {
				t.Fatal(err)
			}
			done := time.AfterFunc(60*time.Second, func() { panic(file + " is " + name + ": the lookup does not end") })
			use(r)
			done.Stop()
		}
	}
	r := prepare()
	if err := os.Remove(filepath.Join(r.dir, "nsswitch.conf")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(r.dir, "nsswitch.conf"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.check("h", 0, 0, "Name or service not known")
	r.check("h", unix.AF_INET, 0, fmt.Sprintf("errno %d", unix.EISDIR))
}

/* --- addresses --------------------------------------------------------------------- */

func TestResolverLiterals(t *testing.T) {
	r := new_test_resolver(t)
	r.write("nsswitch.conf", "hosts: files\n")
	const v4, v6, any = unix.AF_INET, unix.AF_INET6, unix.AF_UNSPEC
	const (
		noName   = "Name or service not known"
		noFamily = "Address family for hostname not supported"
	)
	for _, c := range []struct {
		node          string
		family, flags int
		want          string
	}{
		{"127.1", any, AI_CANONNAME, "127.0.0.1 =127.1"},
		{"0x7f.1", any, 0, "127.0.0.1"},
		{"0177.0.0.01", any, 0, "127.0.0.1"},
		{"4294967295", any, 0, "255.255.255.255"},
		{"4294967296", any, 0, noName},
		{"1.2.3.256", any, 0, noName},
		{"1.2.3.4 ", any, 0, noName},
		{"1.2.3.4", v6, 0, noFamily},
		{"1.2.3.4", v6, AI_V4MAPPED, "::ffff:1.2.3.4"},
		{"::1", any, AI_NUMERICHOST, "::1"},
		{"::1", v4, 0, noFamily},
		{"::ffff:1.2.3.4", v4, 0, "1.2.3.4"},
		{"::ffff:1.2.3.4", any, 0, "::ffff:1.2.3.4"},
		{"::1%lo", any, 0, noName}, // not a scope of interfaces
		{"::1%7", any, AI_CANONNAME, "::1%7 =::1%7"},
		{"::1%4294967295", any, 0, "::1%4294967295"},
		{"::1%4294967296", any, 0, noName},
		{"::1%+1", any, 0, noName},
		{"::1%", any, 0, noName},
		{"fe80::1%lo", any, 0, "fe80::1%1"},
		{"ff02::1%lo", any, 0, "ff02::1%1"},
		{"fe80::1%nosuchif", any, 0, noName},
		{"fe80::1%nosuchif", v4, 0, noFamily},
		{"[::1]", any, 0, noName},
		{"localhost", any, AI_NUMERICHOST, noName},
	} {
		r.check(c.node, c.family, c.flags, c.want)
	}
	for text, want := range map[string]string{
		"::": "::", "::1": "::1", "::2": "::2", "::1:0": "::0.1.0.0", "::c000:201": "::192.0.2.1",
		"::ffff:102:304": "::ffff:1.2.3.4", "1:0:0:2::3": "1:0:0:2::3", "0:0:1::": "0:0:1::",
		"1:0:2:0:3:0:4:0": "1:0:2:0:3:0:4:0", "10.0.0.1": "10.0.0.1",
	} {
		if got := address_text(netip.MustParseAddr(text)); got != want {
			t.Errorf("the text of %s is %s, want %s", text, got, want)
		}
	}
}

func TestResolverArguments(t *testing.T) {
	r := new_test_resolver(t)
	r.write("nsswitch.conf", "hosts: files\n")
	null := cstring{}
	for _, c := range []struct {
		node, service cstring
		hints         addrinfo
		want          int
	}{
		{null, null, addrinfo{ai_flags: -1}, EAI_NONAME},
		{cstr("*"), null, addrinfo{}, EAI_NONAME},
		{null, cstr("80"), addrinfo{ai_flags: 0x800}, EAI_BADFLAGS},
		{null, cstr("80"), addrinfo{ai_flags: AI_CANONNAME}, EAI_BADFLAGS},
		{null, cstr("80"), addrinfo{ai_family: 99}, EAI_FAMILY},
		{null, cstr("80"), addrinfo{ai_socktype: 99}, EAI_SOCKTYPE},
		{cstr("nosuch"), cstr("nosuch"), addrinfo{}, EAI_SERVICE},
		{cstr("caf\xc3\xa9"), null, addrinfo{ai_flags: AI_IDN}, EAI_IDN_ENCODE},
		{cstr("nosuch"), cstr("80"), addrinfo{}, EAI_NONAME},
		{cstr("1.2.3.4\x00x"), cstr("80\x00x"), addrinfo{}, 0},
		{null, cstr("80"), addrinfo{}, 0},
	} {
		if _, eai := r.lookup().getaddrinfo(c.node, c.service, &c.hints); eai != c.want {
			t.Errorf("getaddrinfo(%q, %q, %+v) is %d, want %d", c.node.s, c.service.s, c.hints, eai, c.want)
		}
	}

	r.write("hosts", "10.0.0.1 a.own.test\n10.0.0.2 "+strings.Repeat("n", 2000)+"\n")
	r.write("services", "http 80/tcp\nlog 80/udp\n")
	name := func(addr string, scope uint32, flags int) string {
		sa, salen, _ := target_address{netip.MustParseAddr(addr), scope}.sockaddr(80)
		host, serv, eai := r.lookup().getnameinfo(sa, salen, NI_MAXHOST, NI_MAXSERV, flags)
		if eai != 0 {
			return gai_strerror(eai)
		}
		return host + " " + serv
	}
	for _, c := range []struct {
		addr  string
		scope uint32
		flags int
		want  string
	}{
		{"10.0.0.1", 0, 0, "a.own.test http"},
		{"10.0.0.1", 0, NI_NOFQDN | NI_DGRAM, "a log"},
		{"10.0.0.1", 0, NI_NUMERICHOST | NI_NUMERICSERV, "10.0.0.1 80"},
		{"10.0.0.1", 0, NI_NUMERICHOST | NI_NAMEREQD, "Name or service not known"},
		{"10.0.0.9", 0, NI_NAMEREQD, "Name or service not known"},
		{"10.0.0.9", 0, 0x100, "Bad value for ai_flags"},
		{"10.0.0.2", 0, 0, "Result too large for supplied buffer"},
		{"fe80::1", 1, 0, "fe80::1%lo http"},
		{"2001:db8::1", 1, 0, "2001:db8::1%1 http"},
		{"ff01::1", 1, 0, "ff01::1%1 http"},
		{"ff02::1", 1, 0, "ff02::1%lo http"},
		{"fe80::1", 1 << 30, 0, "fe80::1%1073741824 http"},
	} {
		if got := name(c.addr, c.scope, c.flags); got != c.want {
			t.Errorf("getnameinfo(%s%%%d, %#x) is %q, want %q", c.addr, c.scope, c.flags, got, c.want)
		}
	}
	var sa sock_addr_t
	if _, _, eai := r.lookup().getnameinfo(&sa, 4, NI_MAXHOST, NI_MAXSERV, 0); eai != EAI_FAMILY {
		t.Errorf("getnameinfo of a short address is %d", eai)
	}
}

/* --- the order ------------------------------------------------------------------------- */

// TestResolverOrder checks the rules of RFC 6724, section 6, with source
// addresses that do not depend on the interfaces of this host. The
// destinations of the first five cases are those of section 10.2.
func TestResolverOrder(t *testing.T) {
	r := new_test_resolver(t)
	order := func(gai string, own []own_address, pairs ...string) string {
		r.write("gai.conf", gai)
		r.mu.Lock()
		r.policy = nil
		r.mu.Unlock()
		p := r.lookup().address_policy()
		var list []sort_candidate
		for _, pair := range pairs {
			dst, src, reachable := strings.Cut(pair, "<")
			c := sort_candidate{target: target_address{addr: netip.MustParseAddr(dst)}}
			c.dst = v4_mapped(c.target.addr)
			c.scope = p.scope(c.target.addr)
			c.label = value_for(p.labels, c.dst, unmatchedLabel)
			c.precedence = value_for(p.precedences, c.dst, unmatchedPrecedence)
			if reachable {
				a := netip.MustParseAddr(src)
				c.src, c.srcScope = v4_mapped(a), p.scope(a)
				c.srcLabel = value_for(p.labels, c.src, unmatchedLabel)
			}
			list = append(list, c)
		}
		details := func(c *sort_candidate) *own_address {
			for i := range own {
				if v4_mapped(own[i].addr) == c.src {
					return &own[i]
				}
			}
			return &own_address{bits: 24}
		}
		// Insertion, as few candidates as there are.
		for i := range list {
			for j := i; j > 0 && compare_candidates(&list[j], &list[j-1], details) < 0; j-- {
				list[j], list[j-1] = list[j-1], list[j]
			}
		}
		var out []string
		for _, c := range list {
			out = append(out, c.target.addr.String())
		}
		return strings.Join(out, " ")
	}
	addr := netip.MustParseAddr
	for _, c := range []struct {
		name string
		gai  string
		own  []own_address
		in   []string
		want string
	}{
		{"matching scope, IPv6", "", nil, []string{"198.51.100.121<169.254.13.78", "2001:db8:1::1<2001:db8:1::2"}, "2001:db8:1::1 198.51.100.121"},
		{"matching scope, IPv4", "", nil, []string{"2001:db8:1::1<fe80::1", "198.51.100.121<198.51.100.117"}, "198.51.100.121 2001:db8:1::1"},
		{"higher precedence", "", nil, []string{"10.1.2.3<10.1.2.4", "2001:db8:1::1<2001:db8:1::2"}, "2001:db8:1::1 10.1.2.3"},
		{"smaller scope", "", nil, []string{"2001:db8:1::1<2001:db8:1::2", "fe80::1<fe80::2"}, "fe80::1 2001:db8:1::1"},
		{"matching label", "", nil, []string{"2001:db8:1::1<2002:c633:6401::2", "2002:c633:6401::1<2002:c633:6401::2"}, "2002:c633:6401::1 2001:db8:1::1"},
		{"unreachable", "", nil, []string{"2001:db8:1::1", "10.1.2.3<10.1.2.4"}, "10.1.2.3 2001:db8:1::1"},
		{"all unreachable", "", nil, []string{"10.1.2.3", "2001:db8:1::1", "::1"}, "::1 2001:db8:1::1 10.1.2.3"},
		{"deprecated source", "", []own_address{{addr: addr("2001:db8:1::2"), deprecated: true}}, []string{"2001:db8:1::1<2001:db8:1::2", "10.1.2.3<10.1.2.4"}, "10.1.2.3 2001:db8:1::1"},
		{"home address", "", []own_address{{addr: addr("2001:db8:2::2"), home: true}}, []string{"2001:db8:1::1<2001:db8:1::2", "2001:db8:2::9<2001:db8:2::2"}, "2001:db8:2::9 2001:db8:1::1"},
		{"native transport", "", []own_address{{addr: addr("2001:db8:1::2"), tunnel: true}}, []string{"2001:db8:1::1<2001:db8:1::2", "2001:db8:2::ff<2001:db8:2::2"}, "2001:db8:2::ff 2001:db8:1::1"},
		{"longest prefix, IPv6", "", nil, []string{"2001:db8:3::1<2001:db8:1::2", "2001:db8:1::1<2001:db8:1::2"}, "2001:db8:1::1 2001:db8:3::1"},
		{"longest prefix, IPv4 in the subnet", "", nil, []string{"10.0.0.200<10.0.0.2", "10.0.0.3<10.0.0.2"}, "10.0.0.3 10.0.0.200"},
		{"longest prefix, IPv4 elsewhere", "", nil, []string{"198.51.100.1<10.0.0.2", "10.0.1.1<10.0.0.2"}, "198.51.100.1 10.0.1.1"},
		{"gai.conf precedence", "precedence ::ffff:0:0/96 100\n", nil, []string{"2001:db8:1::1<2001:db8:1::2", "10.1.2.3<10.1.2.4"}, "10.1.2.3 2001:db8:1::1"},
		{"gai.conf precedence, not valid", "precedence ::ffff:0:0/129 100\nprecedence 10.0.0.0/8 100\nprecedence ::/0\n", nil, []string{"2001:db8:1::1<2001:db8:1::2", "10.1.2.3<10.1.2.4"}, "2001:db8:1::1 10.1.2.3"},
		{"gai.conf label", "label ::/0 1\nlabel 2001:db8:1::/48 9\n", nil, []string{"2001:db8:1::1<2001:db8:3::2", "2001:db8:4::1<2001:db8:3::2"}, "2001:db8:4::1 2001:db8:1::1"},
		{"gai.conf scopev4", "scopev4 10.0.0.0/8 5\nscopev4 ::ffff:0:0/96 14\n", nil, []string{"198.51.100.1<198.51.100.2", "10.1.2.3<10.1.2.4"}, "10.1.2.3 198.51.100.1"},
	} {
		if got := order(c.gai, c.own, c.in...); got != c.want {
			t.Errorf("%s: got %s, want %s", c.name, got, c.want)
		}
	}
}

func TestResolverGaiConfReload(t *testing.T) {
	r := new_test_resolver(t)
	v4 := v4_mapped(netip.MustParseAddr("10.0.0.1"))
	for i, step := range []struct {
		content string
		want    int
	}{
		{"reload yes\n", 10},
		{"reload yes\nprecedence ::ffff:0:0/96 100\n", 100},
		{"precedence ::ffff:0:0/96 7\n", 7},
		{"reload yes\n", 7}, // the last one read did not say to read it again
	} {
		r.write("gai.conf", step.content)
		if got := value_for(r.lookup().address_policy().precedences, v4, -1); got != step.want {
			t.Errorf("step %d: the precedence is %d, want %d", i, got, step.want)
		}
	}
}

/* --- DNS ----------------------------------------------------------------------------------- */

// dns_test_server answers DNS questions on the loopback interface.
type dns_test_server struct {
	port uint16
	mu   sync.Mutex
	log  []string
}

// start_dns_test_server starts a server whose answers are those of reply:
// the response to a query, nil for none.
func start_dns_test_server(t testing.TB, reply func(name string, qtype uint16, tcp bool, query []byte) []byte) *dns_test_server {
	t.Helper()
	s := &dns_test_server{}
	var udp *net.UDPConn
	var tcp net.Listener
	for try := 0; ; try++ {
		var err error
		if udp, err = net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)}); err != nil {
			t.Fatal(err)
		}
		s.port = uint16(udp.LocalAddr().(*net.UDPAddr).Port)
		if tcp, err = net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", s.port)); err == nil {
			break
		}
		udp.Close()
		if try == 20 {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { udp.Close(); tcp.Close() })
	answer := func(query []byte, overTCP bool) []byte {
		name, off, ok := read_dns_name(query, dnsHeaderSize)
		if !ok || off+4 > len(query) {
			t.Errorf("a query that is not valid: %x", query)
			return nil
		}
		qtype := binary.BigEndian.Uint16(query[off:])
		protocol := ""
		if overTCP {
			protocol = "/tcp"
		}
		s.mu.Lock()
		s.log = append(s.log, fmt.Sprintf("%s/%d%s", name, qtype, protocol))
		s.mu.Unlock()
		return reply(name, qtype, overTCP, query)
	}
	go func() {
		buf := make([]byte, 65536)
		for {
			n, from, err := udp.ReadFromUDP(buf)
			if err != nil {
				return
			}
			if msg := answer(buf[:n], false); msg != nil {
				udp.WriteToUDP(msg, from)
			}
		}
	}()
	go func() {
		for {
			conn, err := tcp.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				var size [2]byte
				if _, err := io.ReadFull(conn, size[:]); err != nil {
					return
				}
				query := make([]byte, binary.BigEndian.Uint16(size[:]))
				if _, err := io.ReadFull(conn, query); err != nil {
					return
				}
				if msg := answer(query, true); msg != nil {
					// In two parts, as a network may deliver them.
					out := append(binary.BigEndian.AppendUint16(nil, uint16(len(msg))), msg...)
					conn.Write(out[:3])
					time.Sleep(time.Millisecond)
					conn.Write(out[3:])
				}
			}()
		}
	}()
	return s
}

// queries returns the questions since the last call.
func (s *dns_test_server) queries() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := strings.Join(s.log, " ")
	s.log = nil
	return out
}

// dns_test_response is a response to a query with a code, flags and records.
func dns_test_response(query []byte, rcode int, flags uint16, records ...[]byte) []byte {
	_, off, _ := read_dns_name(query, dnsHeaderSize)
	msg := append([]byte(nil), query[:2]...)
	msg = binary.BigEndian.AppendUint16(msg, dnsFlagQR|dnsFlagRD|1<<7|flags|uint16(rcode))
	for _, n := range []int{1, len(records), 0, 0} {
		msg = binary.BigEndian.AppendUint16(msg, uint16(n))
	}
	msg = append(msg, query[dnsHeaderSize:off+4]...)
	for _, r := range records {
		msg = append(msg, r...)
	}
	return msg
}

// dns_test_record is a record; data is an address or a name.
func dns_test_record(owner string, rtype uint16, data string) []byte {
	b, _ := append_dns_name(nil, owner)
	b = binary.BigEndian.AppendUint16(b, rtype)
	b = append(b, 0, dnsClassIN, 0, 0, 0, 60)
	value, _ := append_dns_name(nil, strings.TrimSuffix(data, "."))
	if a, err := netip.ParseAddr(data); err == nil && rtype != dnsTypePTR {
		value = a.AsSlice()
	}
	b = binary.BigEndian.AppendUint16(b, uint16(len(value)))
	return append(b, value...)
}

// dns_test_zone answers from a zone: "A 192.0.2.1" and the like, a response
// code, or a kind of bad behavior.
func dns_test_zone(zone map[string][]string) func(string, uint16, bool, []byte) []byte {
	types := map[string]uint16{"A": dnsTypeA, "AAAA": dnsTypeAAAA, "CNAME": dnsTypeCNAME, "PTR": dnsTypePTR}
	codes := map[string]int{"formerr": 1, "servfail": 2, "notimp": 4, "refused": 5}
	return func(name string, qtype uint16, tcp bool, query []byte) []byte {
		entries, ok := zone[strings.ToLower(name)]
		if !ok {
			return dns_test_response(query, 3, 0)
		}
		var records [][]byte
		owner := name
		for depth := 0; depth < 10; depth++ {
			next := ""
			for _, e := range entries {
				kind, data, _ := strings.Cut(e, " ")
				if code, ok := codes[kind]; ok {
					return dns_test_response(query, code, 0)
				}
				switch kind {
				case "silent":
					return nil
				case "servfail6":
					if qtype == dnsTypeAAAA {
						return dns_test_response(query, 2, 0)
					}
				case "big":
					if !tcp {
						return dns_test_response(query, 0, dnsFlagTC)
					}
					for i := range 200 {
						if qtype == dnsTypeA {
							records = append(records, dns_test_record(name, dnsTypeA, fmt.Sprintf("198.51.100.%d", i)))
						}
					}
				case "junk":
					msg := dns_test_response(query, 0, 0, dns_test_record(name, dnsTypeA, "192.0.2.66"))
					switch data {
					case "id":
						msg[0] ^= 1
					case "question":
						msg[dnsHeaderSize+1] ^= 1
					case "query":
						msg[2] &^= 0x80
					case "short":
						msg = msg[:7]
					case "cut":
						msg = msg[:len(msg)-1]
					case "owner":
						msg = dns_test_response(query, 0, 0, dns_test_record("other.test", dnsTypeA, "192.0.2.66"))
					case "loop":
						msg = dns_test_response(query, 0, 0, []byte{0xc0, byte(len(query)), 0, 1, 0, 1, 0, 0, 0, 0, 0, 4, 1, 2, 3, 4})
					}
					return msg
				default:
					if rtype := types[kind]; rtype == qtype || kind == "CNAME" {
						records = append(records, dns_test_record(owner, rtype, data))
						if kind == "CNAME" {
							next = data
						}
					}
				}
			}
			if next == "" {
				break
			}
			owner, entries = next, zone[strings.ToLower(next)]
		}
		return dns_test_response(query, 0, 0, records...)
	}
}

func new_dns_test_resolver(t testing.TB, zone map[string][]string) (*test_resolver, *dns_test_server) {
	s := start_dns_test_server(t, dns_test_zone(zone))
	r := new_test_resolver(t)
	r.dnsPort = s.port
	r.write("nsswitch.conf", "hosts: dns\n")
	r.write("resolv.conf", "nameserver 127.0.0.1\nsearch s1.test s2.test\noptions timeout:1 attempts:1\n")
	return r, s
}

func TestResolverDNS(t *testing.T) {
	r, s := new_dns_test_resolver(t, map[string][]string{
		"a.test":        {"A 192.0.2.1"},
		"both.test":     {"A 192.0.2.2", "AAAA 2001:db8::2"},
		"alias.test":    {"CNAME alias2.test"},
		"alias2.test":   {"CNAME a.test"},
		"dangling.test": {"CNAME nowhere.test"},
		"circle.test":   {"CNAME circle2.test"},
		"circle2.test":  {"CNAME circle.test"},
		"odd.test":      {"CNAME od*d.test"},
		"od*d.test":     {"A 192.0.2.9"},
		"empty.test":    {},
		"fail.test":     {"servfail"},
		"split.test":    {"servfail6"},
		"refused.test":  {"refused"},
		"formerr.test":  {"formerr"},
		"silent.test":   {"silent"},
		"big.test":      {"big"},
		"id.test":       {"junk id"},
		"question.test": {"junk question"},
		"query.test":    {"junk query"},
		"short.test":    {"junk short"},
		"cut.test":      {"junk cut"},
		"owner.test":    {"junk owner"},
		"loop.test":     {"junk loop"},
		"h.s1.test":     {"A 192.0.2.11"},
		"g.s2.test":     {"A 192.0.2.12"},
		"k.s1.test":     {"servfail"},
		"k.s2.test":     {"A 192.0.2.13"},
		"m.s1.test":     {},
		"n.s1.test":     {"servfail"},
		"o.s1.test":     {"refused"},
		"o.s2.test":     {"A 192.0.2.14"},
		"top":           {"A 192.0.2.15"},
	})
	const v4, v6, any, canon = unix.AF_INET, unix.AF_INET6, unix.AF_UNSPEC, AI_CANONNAME
	const noName, noData, again = "Name or service not known", "No address associated with hostname", "Temporary failure in name resolution"
	for _, c := range []struct {
		name          string
		family, flags int
		want, queries string
	}{
		{"a.test", any, canon, "192.0.2.1 =a.test", "a.test/1 a.test/28"},
		{"A.Test", v4, canon, "192.0.2.1 =A.Test", "A.Test/1"},
		{"a.test.", v4, canon, "192.0.2.1 =a.test", "a.test/1"},
		{"a.test", v6, 0, noData, "a.test/28 a.test.s1.test/28 a.test.s2.test/28"},
		{"a.test", v6, AI_V4MAPPED, "::ffff:192.0.2.1", "a.test/28 a.test.s1.test/28 a.test.s2.test/28 a.test/1"},
		{"both.test", v6, canon, "2001:db8::2 =both.test", "both.test/28"},
		{"alias.test", v4, canon, "192.0.2.1 =a.test", "alias.test/1"},
		{"dangling.test", any, 0, noName, "dangling.test/1 dangling.test/28"},
		{"circle.test", v4, canon, noName, "circle.test/1"},
		{"circle.test", v4, 0, noData, "circle.test/1"},
		{"odd.test", v4, canon, "192.0.2.9 =odd.test", "odd.test/1"},
		{"empty.test.", v6, AI_V4MAPPED, noData, "empty.test/28 empty.test/1"},
		{"cut.test.", v6, AI_V4MAPPED, noName, "cut.test/28 cut.test/1"},
		{"fail.test.", v6, AI_V4MAPPED, again, "fail.test/28 fail.test/1"},
		{"split.test.", v6, AI_V4MAPPED, noData, "split.test/28 split.test/1"},
		{"empty.test.", any, 0, noData, "empty.test/1 empty.test/28"},
		{"nosuch.test.", any, 0, noName, "nosuch.test/1 nosuch.test/28"},
		{"fail.test.", any, 0, again, "fail.test/1 fail.test/28"},
		{"refused.test.", v4, 0, again, "refused.test/1"},
		{"formerr.test.", v4, 0, noName, "formerr.test/1"},
		{"silent.test.", v4, 0, again, "silent.test/1"},
		{"id.test.", v4, 0, again, "id.test/1"},
		{"question.test.", v4, 0, again, "question.test/1"},
		{"query.test.", v4, 0, again, "query.test/1"},
		{"short.test.", v4, 0, again, "short.test/1"},
		{"cut.test.", v4, canon, noName, "cut.test/1"},
		{"owner.test.", v4, canon, noName, "owner.test/1"},
		{"loop.test.", v4, canon, noName, "loop.test/1"},
		{"h", v4, canon, "192.0.2.11 =h.s1.test", "h.s1.test/1"},
		{"g", v4, canon, "192.0.2.12 =g.s2.test", "g.s1.test/1 g.s2.test/1"},
		{"k", v4, canon, "192.0.2.13 =k.s2.test", "k.s1.test/1 k.s2.test/1"},
		{"m", v4, canon, noData, "m.s1.test/1 m.s2.test/1 m/1"},
		{"n", v4, canon, again, "n.s1.test/1 n.s2.test/1 n/1"},
		{"n", v4, 0, noName, "n.s1.test/1 n.s2.test/1 n/1"},
		{"o", v4, canon, noName, "o.s1.test/1 o/1"},
		{"top", v4, canon, "192.0.2.15 =top", "top.s1.test/1 top.s2.test/1 top/1"},
		{"top.", v4, canon, "192.0.2.15 =top", "top/1"},
		{"-a.test", any, 0, noName, ""},
		{"a*b.test", any, 0, noName, ""},
		{"a..test", any, 0, noName, ""},
		{strings.Repeat("x", 64) + ".test.", any, 0, noName, ""},
		{strings.Repeat("x.", 127) + "x", any, 0, noName, ""},
		{"1.2.3.999", v4, 0, noName, ""},
		{"1.2.3.999.", v4, 0, noName, "1.2.3.999/1"},
		{"", any, 0, noName, ""},
	} {
		got := r.resolve(c.name, c.family, c.flags)
		queries := s.queries()
		if got != c.want || queries != c.queries {
			t.Errorf("getaddrinfo(%q, family %d, flags %#x):\n got  %s [%s]\n want %s [%s]", c.name, c.family, c.flags, got, queries, c.want, c.queries)
		}
	}

	big := strings.Fields(r.resolve("big.test", v4, 0))
	if len(big) != 200 {
		t.Errorf("%d addresses over TCP, want 200", len(big))
	}
	if got := s.queries(); got != "big.test/1 big.test/1/tcp" {
		t.Errorf("a truncated answer: the questions are %s", got)
	}

	// The file is read again for each lookup.
	r.write("resolv.conf", "nameserver 127.0.0.1\nsearch s2.test\noptions ndots:3 attempts:1 no-aaaa use-vc trust-ad edns0\n")
	r.check("a.b.g", any, 0, noName)
	if got := s.queries(); got != "a.b.g.s2.test/1/tcp a.b.g/1/tcp" {
		t.Errorf("with other options: the questions are %s", got)
	}

	// Whatever is in the search list is asked for, a second time too.
	r.write("resolv.conf", "nameserver 127.0.0.1\nsearch a#b.test . s1.test\noptions attempts:1\n")
	r.check("x.y", v4, canon, noName)
	if got := s.queries(); got != `x.y/1 x.y.a\035b.test/1 x.y/1 x.y.s1.test/1` {
		t.Errorf("with an odd search list: the questions are %s", got)
	}
	// A name of the list that is too long ends it.
	r.write("resolv.conf", "nameserver 127.0.0.1\nsearch "+strings.Repeat("x", 64)+" s1.test\noptions attempts:1\n")
	r.check("top", v4, canon, "192.0.2.15 =top")
	s.queries()
	r.write("resolv.conf", "nameserver 127.0.0.1\noptions ndots:3 attempts:1 use-vc no-aaaa\nsearch s2.test\n")
	r.check("a.b.g", any, 0, noName)
	if got := s.queries(); got != "a.b.g.s2.test/1/tcp a.b.g/1/tcp" {
		t.Errorf("with other options: the questions are %s", got)
	}
}

func TestResolverDNSReverse(t *testing.T) {
	r, s := new_dns_test_resolver(t, map[string][]string{
		"1.2.0.192.in-addr.arpa":   {"PTR one.test", "PTR two.test"},
		"2.2.0.192.in-addr.arpa":   {"CNAME 2.net.test"},
		"2.net.test":               {"PTR classless.test"},
		"3.2.0.192.in-addr.arpa":   {"PTR b*d.test"},
		"4.2.0.192.in-addr.arpa":   {"servfail"},
		"5.2.0.192.in-addr.arpa":   {},
		"6.2.0.192.in-addr.arpa":   {"formerr"},
		"7.2.0.192.in-addr.arpa":   {"PTR ."},
		reverse_dns_name(v6doc(1)): {"PTR six.test"},
	})
	l := r.lookup()
	for _, c := range []struct{ addr, want, queries string }{
		{"192.0.2.1", "one.test [] 192.0.2.1", "1.2.0.192.in-addr.arpa/12"},
		{"::ffff:192.0.2.1", "one.test [] 192.0.2.1", "1.2.0.192.in-addr.arpa/12"},
		{"::192.0.2.1", "one.test [] 192.0.2.1", "1.2.0.192.in-addr.arpa/12"},
		{"192.0.2.2", "classless.test [] 192.0.2.2", "2.2.0.192.in-addr.arpa/12"},
		{"192.0.2.3", "Unknown host", "3.2.0.192.in-addr.arpa/12"},
		{"192.0.2.4", "Host name lookup failure", "4.2.0.192.in-addr.arpa/12"},
		{"192.0.2.5", "No address associated with name", "5.2.0.192.in-addr.arpa/12"},
		{"192.0.2.6", "Unknown server error", "6.2.0.192.in-addr.arpa/12"},
		{"192.0.2.7", ". [] 192.0.2.7", "7.2.0.192.in-addr.arpa/12"},
		{"192.0.2.8", "Unknown host", "8.2.0.192.in-addr.arpa/12"},
		{"::", "Unknown host", ""},
		{"2001:db8::1", "six.test [] 2001:db8::1", "1" + strings.Repeat(".0", 23) + ".8.b.d.0.1.0.0.2.ip6.arpa/12"},
	} {
		a := netip.MustParseAddr(c.addr)
		family := unix.AF_INET
		if a.Is6() {
			family = unix.AF_INET6
		}
		got := host_text(l.gethostbyaddr(a.AsSlice(), family))
		if queries := s.queries(); got != c.want || queries != c.queries {
			t.Errorf("gethostbyaddr(%s):\n got  %s [%s]\n want %s [%s]", c.addr, got, queries, c.want, c.queries)
		}
	}
	name := func(addr string, flags int) string {
		sa, salen, _ := target_address{addr: netip.MustParseAddr(addr)}.sockaddr(0)
		host, _, eai := l.getnameinfo(sa, salen, NI_MAXHOST, NI_MAXSERV, flags)
		if eai != 0 {
			return gai_strerror(eai)
		}
		return host
	}
	for addr, want := range map[string][2]string{
		"192.0.2.1": {"one.test", "one.test"},
		"192.0.2.3": {"192.0.2.3", "Name or service not known"},
		"192.0.2.4": {"Temporary failure in name resolution", "Temporary failure in name resolution"},
		"192.0.2.8": {"192.0.2.8", "Name or service not known"},
	} {
		if got := [2]string{name(addr, 0), name(addr, NI_NAMEREQD)}; got != want {
			t.Errorf("getnameinfo(%s) is %q, want %q", addr, got, want)
		}
	}
}

func v6doc(n byte) netip.Addr {
	return netip.AddrFrom16([16]byte{0: 0x20, 1: 0x01, 2: 0x0d, 3: 0xb8, 15: n})
}

// TestResolverDNSSources checks the actions of nsswitch.conf after each kind
// of answer.
func TestResolverDNSSources(t *testing.T) {
	r, _ := new_dns_test_resolver(t, map[string][]string{
		"found.test": {"A 192.0.2.1"}, "fail.test": {"servfail"}, "empty.test": {},
		"dangling.test": {"CNAME nowhere.test"}, "six.test": {"AAAA 2001:db8::6"},
	})
	r.write("resolv.conf", "options timeout:1 attempts:1\nsearch .\n")
	r.write("hosts", "10.0.0.1 found.test\n10.0.0.1 fail.test\n10.0.0.1 empty.test\n10.0.0.1 nosuch.test\n10.0.0.1 dangling.test\n")
	const file, noName, noData, again = "10.0.0.1", "Name or service not known", "No address associated with hostname", "Temporary failure in name resolution"
	names := []string{"found.test", "fail.test", "empty.test", "nosuch.test", "dangling.test"}
	for _, c := range []struct {
		line  string
		flags int
		want  []string
	}{
		{"dns files", 0, []string{"192.0.2.1", file, file, file, file}},
		{"files dns", 0, []string{file, file, file, file, file}},
		{"dns [NOTFOUND=return] files", 0, []string{"192.0.2.1", file, noData, noName, file}},
		{"dns [NOTFOUND=return] files", AI_CANONNAME, []string{"192.0.2.1 =found.test", file + " =fail.test", noData, noName, file + " =dangling.test"}},
		{"dns [UNAVAIL=return] files", 0, []string{"192.0.2.1", again, file, file, file}},
		{"dns [TRYAGAIN=return] files", 0, []string{"192.0.2.1", file, file, file, noData}},
		{"dns [SUCCESS=continue] files", 0, []string{file, file, file, file, file}},
		{"dns [!UNAVAIL=return] files", 0, []string{"192.0.2.1", file, noData, noName, noData}},
	} {
		r.write("nsswitch.conf", "hosts: "+c.line+"\n")
		for i, name := range names {
			r.check(name, unix.AF_INET, c.flags, c.want[i])
		}
	}

	// With AI_V4MAPPED each source is asked for the addresses of both
	// families before the next one.
	r.write("nsswitch.conf", "hosts: files dns\n")
	r.write("hosts", "10.0.0.1 six.test\n")
	r.check("six.test", unix.AF_INET6, 0, "2001:db8::6")
	r.check("six.test", unix.AF_INET6, AI_V4MAPPED, "::ffff:10.0.0.1")
}

// TestResolverDNSServers checks the servers that are asked: each of them, as
// often as the options say.
func TestResolverDNSServers(t *testing.T) {
	answers := map[string]int{} // by the first label
	var mu sync.Mutex
	s := start_dns_test_server(t, func(name string, qtype uint16, tcp bool, query []byte) []byte {
		mu.Lock()
		defer mu.Unlock()
		label, _, _ := strings.Cut(name, ".")
		n := answers[label]
		answers[label]++
		switch {
		case label == "never":
			return dns_test_response(query, 2, 0)
		case n == 0:
			return dns_test_response(query, 2, 0) // the first time only
		case qtype == dnsTypeA:
			return dns_test_response(query, 0, 0, dns_test_record(name, dnsTypeA, "192.0.2.1"))
		}
		return dns_test_response(query, 0, 0)
	})
	r := new_test_resolver(t)
	r.dnsPort = s.port
	r.write("nsswitch.conf", "hosts: dns\n")
	for _, c := range []struct {
		conf, name string
		queries    int
		want       string
	}{
		{"nameserver 127.0.0.1\noptions attempts:3\n", "never.test.", 3, "Temporary failure in name resolution"},
		{"nameserver 127.0.0.1\nnameserver 127.0.0.1\noptions attempts:2\n", "never.test.", 4, "Temporary failure in name resolution"},
		{"nameserver 127.0.0.1\noptions attempts:0\n", "never.test.", 0, "Temporary failure in name resolution"},
		{"nameserver 127.0.0.1\noptions attempts:2\n", "second.test.", 2, "192.0.2.1"},
		{"nameserver 127.0.0.1\nnameserver 127.0.0.1\noptions attempts:1 rotate\n", "third.test.", 2, "192.0.2.1"},
	} {
		r.write("resolv.conf", c.conf)
		r.check(c.name, unix.AF_INET, 0, c.want)
		if got := len(strings.Fields(s.queries())); got != c.queries {
			t.Errorf("%q: %d questions, want %d", c.conf, got, c.queries)
		}
	}
}

// TestResolverStop checks that a lookup ends when the interpreter is
// stopped, wherever it waits.
func TestResolverStop(t *testing.T) {
	r, _ := new_dns_test_resolver(t, map[string][]string{"silent.test": {"silent"}})
	for _, options := range []string{"timeout:30 attempts:5", "timeout:30 attempts:5 use-vc"} {
		r.write("resolv.conf", "nameserver 127.0.0.1\noptions "+options+"\n")
		ts := newTestThreadState(t)
		ctx, cancel := context.WithCancelCause(context.Background())
		ts.ctx, ts.cancelGrace = ctx, time.Minute
		c := cancel_new(ts)
		time.AfterFunc(50*time.Millisecond, func() { cancel(errors.New("stop")) })
		start := time.Now()
		_, eai := r.begin(ts).getaddrinfo(cstr("silent.test"), cstring{}, nil)
		if d := time.Since(start); d > 20*time.Second || eai != EAI_AGAIN {
			t.Errorf("options %s: the lookup ended after %v with %d", options, d, eai)
		}
		c.Release()
		cancel(nil)
	}
}

// TestResolverConcurrent makes lookups at the same time while the files
// change, for the race detector.
func TestResolverConcurrent(t *testing.T) {
	r, _ := new_dns_test_resolver(t, map[string][]string{"a.test": {"A 192.0.2.1", "AAAA 2001:db8::1"}})
	r.write("nsswitch.conf", "hosts: files dns\n")
	r.write("gai.conf", "reload yes\n")
	stop := make(chan struct{})
	var writers, readers sync.WaitGroup
	writers.Go(func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			r.write("hosts", strings.Repeat("10.0.0.1 h\n", i%5))
			r.write("gai.conf", "reload yes\n"+strings.Repeat("precedence ::ffff:0:0/96 100\n", i%2))
		}
	})
	for range 4 {
		readers.Go(func() {
			for range 50 {
				r.resolve("h", 0, 0)
				r.resolve("a.test", 0, AI_CANONNAME|AI_ADDRCONFIG)
				l := r.lookup()
				sa, salen, _ := target_address{addr: v6doc(1)}.sockaddr(80)
				l.getnameinfo(sa, salen, NI_MAXHOST, NI_MAXSERV, NI_NOFQDN)
			}
		})
	}
	readers.Wait()
	close(stop)
	writers.Wait()
}

/* --- messages that are not valid ---------------------------------------------------------------- */

func TestResolverDNSNames(t *testing.T) {
	long := strings.Repeat("a", 63)
	for name, ok := range map[string]bool{
		"": true, "a": true, "a.b": true, long: true, long + "a": false, ".a": false, "a..b": false, "a.": false,
		strings.Join([]string{long, long, long, long[:61]}, "."): true, strings.Join([]string{long, long, long, long[:62]}, "."): false,
	} {
		b, got := append_dns_name(nil, name)
		if got != ok {
			t.Errorf("append_dns_name(%q) is %v", name, got)
		}
		if ok {
			back, next, valid := read_dns_name(append(b, 7), 0)
			if want := name; !valid || next != len(b) || back != want && !(name == "" && back == ".") {
				t.Errorf("read_dns_name of %q is %q, %d, %v", name, back, next, valid)
			}
		}
	}
	for _, c := range []struct {
		msg  string
		off  int
		name string
		next int
		ok   bool
	}{
		{"\x01a\x00\x01b\xc0\x00", 3, "b.a", 7, true},
		{"\x01a\x00\xc0\x00\xc0\x03", 5, "a", 7, true},
		{"\xc0\x00", 0, "", 0, false},         // to itself
		{"\xc0\x02\xc0\x00", 0, "", 0, false}, // forward
		{"\x01a\xc0\x00", 0, "", 0, false},    // to its own start
		{"\x05ab", 0, "", 0, false},
		{"\x01a", 0, "", 0, false},
		{"\x41a\x00", 0, "", 0, false},
		{"\x03a.b\x00", 0, `a\046b`, 5, true},
		{"\x02\x00\xff\x00", 0, `\000\255`, 4, true},
	} {
		if name, next, ok := read_dns_name([]byte(c.msg), c.off); name != c.name || next != c.next && c.ok || ok != c.ok {
			t.Errorf("read_dns_name(%q, %d) is %q, %d, %v", c.msg, c.off, name, next, ok)
		}
	}
}

// TestResolverDNSRecords checks answers whose records are not valid, of
// which nothing is used, and the case of the letters in a name.
func TestResolverDNSRecords(t *testing.T) {
	const v4, noData = unix.AF_INET, "No address associated with hostname"
	r, _ := new_dns_test_resolver(t, nil)
	var change func(name string, msg []byte) []byte
	s := start_dns_test_server(t, func(name string, _ uint16, _ bool, query []byte) []byte {
		return change(name, dns_test_response(query, 0, 0,
			dns_test_record(name, dnsTypeA, "192.0.2.1"), dns_test_record(name, dnsTypeA, "192.0.2.2")))
	})
	r.dnsPort = s.port
	for _, c := range []struct {
		what   string
		change func(name string, msg []byte) []byte
		want   string
	}{
		{"as it is", func(_ string, msg []byte) []byte { return msg }, "192.0.2.1 192.0.2.2 =a.test"},
		{"the last record cut off", func(_ string, msg []byte) []byte { return msg[:len(msg)-3] }, noData},
		{"the last record without data", func(_ string, msg []byte) []byte { return msg[:len(msg)-4] }, noData},
		{"the last record without a name", func(_ string, msg []byte) []byte { return msg[:len(msg)-14-len("a.test")] }, noData},
		{"more records counted than there are", func(_ string, msg []byte) []byte { msg[6] = 0xff; return msg }, noData},
		{"an alias that is no name", func(name string, msg []byte) []byte {
			msg[7]++
			alias := dns_test_record(name, dnsTypeCNAME, "b.test")
			alias[len(alias)-1] = 0x3f
			return append(msg, alias...)
		}, noData},
		{"other letters", func(name string, msg []byte) []byte {
			copy(msg[dnsHeaderSize:], "\x01A\x04Test")
			return msg
		}, "192.0.2.1 192.0.2.2 =A.Test"},
	} {
		change = c.change
		flags := AI_CANONNAME
		if c.want == noData {
			flags = 0
		}
		if got := r.resolve("a.test.", v4, flags); got != c.want {
			t.Errorf("%s:\n got  %s\n want %s", c.what, got, c.want)
		}
	}
}

// TestResolverDNSLate checks that a response that comes after the timeout
// counts in the next attempt. The server answers the first query, at the
// socket that sent it, only when another one has come, and so with each
// later one: an attempt has a second, which a busy machine can miss.
func TestResolverDNSLate(t *testing.T) {
	for _, options := range []string{"", " single-request"} {
		t.Run("options"+options, func(t *testing.T) {
			t.Parallel()
			server, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			go func() {
				var late []byte
				var asked *net.UDPAddr
				for buf := make([]byte, 4096); ; {
					n, from, err := server.ReadFromUDP(buf)
					switch {
					case err != nil:
						return
					case late == nil:
						late, asked = dns_test_response(buf[:n], 0, 0, dns_test_record("late.test", dnsTypeA, "192.0.2.1")), from
					default:
						server.WriteToUDP(late, asked)
					}
				}
			}()
			r := new_test_resolver(t)
			r.dnsPort = uint16(server.LocalAddr().(*net.UDPAddr).Port)
			r.write("resolv.conf", "nameserver 127.0.0.1\noptions timeout:1 attempts:5"+options+"\n")
			r.check("late.test.", unix.AF_INET, 0, "192.0.2.1")
		})
	}
}

// TestResolverPython checks lookups of Python code with files of their own:
// one does not wait for another, and names that are not UTF-8 raise. The
// server answers when the program has made the file "answer".
func TestResolverPython(t *testing.T) {
	dir := t.TempDir()
	asked, answer := filepath.Join(dir, "asked"), filepath.Join(dir, "answer")
	s := start_dns_test_server(t, func(_ string, _ uint16, _ bool, query []byte) []byte {
		if err := os.WriteFile(asked, nil, 0o600); err != nil {
			t.Error(err)
		}
		for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
			if _, err := os.Stat(answer); err == nil {
				break
			}
		}
		return dns_test_response(query, 2, 0)
	})
	r := new_test_resolver(t)
	r.dnsPort = s.port
	r.write("nsswitch.conf", "hosts: files dns\n")
	r.write("resolv.conf", "nameserver 127.0.0.1\noptions timeout:30 attempts:1\n")
	r.write("hosts", "10.0.0.1 one.test uno\n10.0.0.2 caf\xe9.test\n10.0.0.3 three.test caf\xe9\n10.0.0.4 caf\u00e9.test\n")
	saved := system_resolver
	system_resolver = r.resolver
	defer func() { system_resolver = saved }()
	stdout, stderr, status := runOrochi(fmt.Sprintf("asked, answer = %q, %q", asked, answer) + `
import os, threading, time
from socket import *
def slow():
    try:
        gethostbyaddr('192.0.2.1')
    except OSError as e:
        print('slow', e)
t = threading.Thread(target=slow)
t.start()
while not os.path.exists(asked): time.sleep(0.001)
print(gethostbyaddr('10.0.0.1'), gethostbyname_ex('uno'), 'the slow one waits:', t.is_alive())
open(answer, 'w').close()
t.join()
for f, *args in ((gethostbyaddr, '10.0.0.2'), (gethostbyaddr, '10.0.0.3'), (gethostbyaddr, '10.0.0.4'), (getnameinfo, ('10.0.0.2', 0), 0),
        (gethostbyname_ex, 'three.test'), (getaddrinfo, b'caf\xe9', 1, 0, SOCK_STREAM, 0, AI_CANONNAME)):
    try:
        print(f(*args))
    except UnicodeDecodeError as e:
        print(e)
`)
	const bad = "'utf-8' codec can't decode byte 0xe9 in position 3: "
	want := `('one.test', ['uno'], ['10.0.0.1']) ('one.test', ['uno'], ['10.0.0.1']) the slow one waits: True
slow [Errno 2] Host name lookup failure
` + bad + "invalid continuation byte\n" + bad + "unexpected end of data\n" + `('café.test', [], ['10.0.0.4'])
` + bad + "invalid continuation byte\n" + bad + "unexpected end of data\n" + `[(<AddressFamily.AF_INET: 2>, <SocketKind.SOCK_STREAM: 1>, 6, 'three.test', ('10.0.0.3', 1))]
`
	if stdout != want || stderr != "" || status != 0 {
		t.Errorf("status %d, stderr %q\n%s", status, stderr, lineDiff(stdout, want))
	}
}

func FuzzResolverDNSResponse(f *testing.F) {
	query, _ := append_dns_name(make([]byte, dnsHeaderSize), "a.test")
	query = append(query, 0, dnsTypeA, 0, dnsClassIN)
	query[5] = 1
	f.Add([]byte{})
	f.Add(dns_test_response(query, 0, 0, dns_test_record("a.test", dnsTypeA, "192.0.2.1")))
	f.Add(dns_test_response(query, 0, 0, dns_test_record("a.test", dnsTypeCNAME, "b.test"), dns_test_record("b.test", dnsTypeA, "192.0.2.1")))
	f.Add(dns_test_response(query, 0, 0, dns_test_record("a.test", dnsTypeCNAME, "a.test")))
	f.Fuzz(func(t *testing.T, msg []byte) {
		for _, qtype := range []uint16{dnsTypeA, dnsTypeAAAA, dnsTypePTR} {
			q := &dns_question{name: "a.test", qtype: qtype}
			if len(msg) >= 2 {
				q.id = binary.BigEndian.Uint16(msg)
			}
			if q.answered_by(msg) {
				q.take(msg)
			}
			if q.outcome == dnsFound && len(q.addrs) == 0 && q.target == "" {
				t.Errorf("found nothing in %x", msg)
			}
		}
	})
}

func FuzzResolverFiles(f *testing.F) {
	for _, s := range []string{
		"", "hosts: files [NOTFOUND=return] dns\n", "hosts: files [", "10.0.0.1 h a # c\n", "multi on\n", "http 80/tcp www\n",
		"nameserver ::1%lo\nsearch a b\noptions ndots:2 timeout:1\n", "label ::/0 1\nscopev4 10.0.0.0/8 2\nprecedence ::1/128 50\n", "\x00\xff[]=!",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, content string) {
		r := new_test_resolver(t)
		for _, name := range []string{"nsswitch.conf", "hosts", "resolv.conf", "host.conf", "gai.conf", "services"} {
			r.write(name, content)
		}
		l := r.lookup()
		l.host_sources()
		l.dns_settings()
		l.host_conf_multi()
		l.service_ports("h")
		l.service_name(80, "tcp")
		l.hosts_file_by_name("h", unix.AF_UNSPEC)
		l.hosts_file_by_address(netip.MustParseAddr("10.0.0.1"))
		l.sort_targets([]target_address{{addr: netip.MustParseAddr("10.0.0.1")}, {addr: v6doc(1)}})
	})
}

/* --- the same as CPython ------------------------------------------------------------------------- */

func TestResolverMessagesDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import socket
from socket import *
def show(f, *a, **k):
    try:
        r = f(*a, **k)
    except Exception as e:
        r = type(e).__name__, getattr(e, 'errno', None), str(e)
    print(f.__name__, a, k, r)
SVC = None, 0, 80, '80', ' +80', '80 ', '-1', '65536', '4294967376', '2147483648', 'nosuchservice', 'http', ''
for service in SVC:
    for kind in 0, SOCK_STREAM, SOCK_DGRAM, SOCK_RAW, SOCK_SEQPACKET, SOCK_RDM, 99:
        for proto in 0, IPPROTO_TCP, IPPROTO_UDP, 132, 99, -1:
            show(getaddrinfo, '1.2.3.4', service, 0, kind, proto)
for host in None, '', '127.1', '0x7f.1', '08', '1.2.3.4', '1.2.3.256', '::1', '::1%lo', '::1%1', 'fe80::1%lo', 'fe80::1%x', '::ffff:1.2.3.4', '[::1]', '1.2.3.4 ', b'1.2.3.4', b'\xff':
    for family in 0, AF_INET, AF_INET6, 99:
        for flags in 0, AI_PASSIVE, AI_CANONNAME, AI_NUMERICHOST, AI_V4MAPPED | AI_NUMERICHOST, AI_ALL | AI_NUMERICHOST, 0x800, -1:
            if flags & AI_NUMERICHOST or host is None or host[-1:] in ('4', '1', 'o') or flags < 0:
                show(getaddrinfo, host, '80', family, SOCK_STREAM, 0, flags)
for addr in ('127.0.0.1', 80), ('1.2.3.4', 0), ('::1', 80), ('::1', 80, 0, 5), ('fe80::1', 80, 0, 1), ('ff02::1', 53, 0, 1), ('::ffff:1.2.3.4', 80), ('::1.2.3.4', 1), ('x y', 80), ('1.2.3.4', -1), ('1.2.3.4', 70000):
    for flags in NI_NUMERICHOST, NI_NUMERICHOST | NI_NUMERICSERV, NI_NUMERICHOST | NI_DGRAM, NI_NUMERICHOST | NI_NAMEREQD, 0x100:
        show(getnameinfo, addr, flags)
for text in '1.2.3.4', '01.2.3.4', '1.2.3.00', '0177.0.0.1', '1.2.3', '::1', '::1%lo', 'fe80::1%1', '::ffff:1.2.3.4', '::ffff:1.2.3.04', '1::2::3', '':
    show(inet_pton, AF_INET, text)
    show(inet_pton, AF_INET6, text)
for name in '0177.0.0.01', '127.0.0.1', '1.2.3', '1.2.3.999', '255.255.255.255', '<broadcast>', '::1', '1:2':
    show(gethostbyname, name)
    show(gethostbyname_ex, name)
`)
}

func TestResolverLocalhostDifferential(t *testing.T) {
	checkSameAsCPython(t, `
from socket import *
for family in 0, AF_INET, AF_INET6:
    for flags in 0, AI_CANONNAME, AI_ADDRCONFIG, AI_PASSIVE, AI_V4MAPPED | AI_ALL:
        try:
            r = getaddrinfo('localhost', 80, family, SOCK_STREAM, 0, flags)
        except OSError as e:
            r = e.errno, str(e)
        print(family, flags, r)
print(gethostbyname('localhost'), gethostbyname_ex('localhost'))
print(gethostbyaddr('127.0.0.1'), getfqdn('127.0.0.1'), getnameinfo(('127.0.0.1', 80), 0))
`)
}

// TestResolverStrerror checks messages that Python code does not see
// easily.
func TestResolverStrerror(t *testing.T) {
	for code, want := range map[int]string{
		0: "Success", EAI_FAIL: "Non-recoverable failure in name resolution", EAI_MEMORY: "Memory allocation failure",
		EAI_INTR: "Interrupted by a signal", -99: "Unknown error", 1: "Unknown error",
	} {
		if got := gai_strerror(code); got != want {
			t.Errorf("gai_strerror(%d) is %q, want %q", code, got, want)
		}
	}
	for code, want := range map[int]string{
		-1: "Resolver internal error", 0: "Resolver Error 0 (no error)", NO_DATA: "No address associated with name", 5: "Unknown resolver error",
	} {
		if got := hstrerror(code); got != want {
			t.Errorf("hstrerror(%d) is %q, want %q", code, got, want)
		}
	}
}

/* --- shared memory and terminals -------------------------------------------------------------------- */

// TestPosixshmemLinuxDifferential checks the names of shared memory, and the
// files that Linux has for it (shm_overview(7)).
func TestPosixshmemLinuxDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import _posixshmem, os, stat, fcntl
def show(label, f, *a, **k):
    try:
        r = f(*a, **k)
    except Exception as e:
        r = type(e).__name__, getattr(e, 'errno', None), str(e)
    print(label, r if not isinstance(r, int) else 'int')
    return r
name = '/orochi-posixshmem-linux-test'
RDWR = os.O_RDWR
if os.path.exists('/dev/shm' + name):
    os.unlink('/dev/shm' + name)
show('missing', _posixshmem.shm_open, name, RDWR)
fd = show('create', _posixshmem.shm_open, name, RDWR | os.O_CREAT | os.O_EXCL, mode=0o600)
print(oct(os.fstat(fd).st_mode), fcntl.fcntl(fd, fcntl.F_GETFD) == fcntl.FD_CLOEXEC, os.path.exists('/dev/shm' + name))
os.ftruncate(fd, 100)
show('again', _posixshmem.shm_open, name, RDWR | os.O_CREAT | os.O_EXCL, mode=0o600)
fd2 = show('read only', _posixshmem.shm_open, '//' + name, os.O_RDONLY)
print(os.fstat(fd2).st_size)
os.close(fd); os.close(fd2)
show('unlink', _posixshmem.shm_unlink, name)
show('unlink', _posixshmem.shm_unlink, name)
class Name: pass
for bad in None, b'/x', Name():
    show('type', _posixshmem.shm_unlink, bad)
for bad in '', '/', '/a/b', 'x' * 300, '/.', '/..', '/a\0b':
    show(repr(bad[:9]), _posixshmem.shm_open, bad, RDWR)
    show(repr(bad[:9]), _posixshmem.shm_unlink, bad) if len(bad) < 200 else None
`)
}

// TestTermiosLinuxDifferential checks the speeds, which c_cflag holds on
// Linux, and what tcsetattr(3) changes.
func TestTermiosLinuxDifferential(t *testing.T) {
	checkSameAsCPython(t, `
import os, termios as T
m, s = os.openpty()
def set(label, f, when=T.TCSANOW):
    a = T.tcgetattr(s)
    f(a)
    try:
        T.tcsetattr(s, when, a)
    except Exception as e:
        print(label, type(e).__name__, e.args)
    print(label, T.tcgetattr(s))
def speed(i, o):
    def f(a):
        a[4], a[5] = i, o
    return f
def cflag(on, off):
    def f(a):
        a[2] = a[2] & ~off | on
    return f
for name in 'B0', 'B50', 'B9600', 'B38400', 'B57600', 'B115200', 'B4000000':
    v = getattr(T, name)
    set(name, speed(v, v))
    set(name + ' input 0', speed(0, v))
    set(name + ' output only', speed(T.B9600, v))
for bad in 1 << 12, 16, 9600, -1:
    set('speed %d' % bad, speed(bad, bad))
set('CS7', cflag(T.CS7, T.CSIZE))
set('parity', cflag(T.PARENB, 0))
set('no CREAD', cflag(0, T.CREAD))
for when in T.TCSANOW, T.TCSADRAIN, T.TCSAFLUSH, 3, -1, 99:
    set('when %d' % when, lambda a: None, when)
def high(a):
    a[0] |= 1 << 31
set('the highest bit of c_iflag', high)
for fd in 9999, os.open('/dev/null', os.O_RDWR), m:
    for f in T.tcflush, T.tcflow:
        for x in 4, -1, 99:
            try:
                f(fd, x)
            except Exception as e:
                print(f.__name__, x, type(e).__name__, e.args)
for fd in 9999, os.open('/dev/null', os.O_RDWR):
    for when in T.TCSANOW, 99:
        try:
            T.tcsetattr(fd, when, T.tcgetattr(s))
        except Exception as e:
            print(type(e).__name__, e.args)
`)
}
