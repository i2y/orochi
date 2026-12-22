package vm

import (
	"net/netip"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// TestSandboxGlobalNetworks checks that the networks of sandboxGlobal are
// those of the standard library's ipaddress, which orochi runs as CPython
// does.
func TestSandboxGlobalNetworks(t *testing.T) {
	r := runPymainOrochi([]string{"-I", "-c", `
import ipaddress as i
c4, c6 = i._IPv4Constants, i._IPv6Constants
for name, nets in [
        ('private4', c4._private_networks),
        ('exceptions4', c4._private_networks_exceptions),
        ('shared4', [c4._public_network]),
        ('private6', c6._private_networks),
        ('exceptions6', c6._private_networks_exceptions)]:
    print(name, *nets)
`}, "", nil)
	if r.status != 0 {
		t.Fatalf("status %d: %s", r.status, r.stderr)
	}
	ours := map[string][]netip.Prefix{
		"private4":    sandboxPrivate4,
		"exceptions4": sandboxPrivate4Exceptions,
		"shared4":     {sandboxShared4},
		"private6":    sandboxPrivate6,
		"exceptions6": sandboxPrivate6Exceptions,
	}
	lines := strings.Split(strings.TrimSpace(r.stdout), "\n")
	if len(lines) != len(ours) {
		t.Fatalf("ipaddress printed %q", r.stdout)
	}
	for _, line := range lines {
		f := strings.Fields(line)
		var theirs []netip.Prefix
		for _, s := range f[1:] {
			theirs = append(theirs, netip.MustParsePrefix(s))
		}
		if !slices.Equal(ours[f[0]], theirs) {
			t.Errorf("%s: sandboxGlobal has %v, ipaddress %v", f[0], ours[f[0]], theirs)
		}
	}
}

// TestSandboxGlobal compares sandboxGlobal with ipaddress: is_global and
// not is_multicast, of the IPv4 address of an IPv4-mapped one, at the
// edges of each of ipaddress's networks and at some known addresses.
func TestSandboxGlobal(t *testing.T) {
	r := runPymainOrochi([]string{"-I", "-c", `
import ipaddress as i
c4, c6 = i._IPv4Constants, i._IPv6Constants
nets = [*c4._private_networks, *c4._private_networks_exceptions,
        c4._public_network, c4._multicast_network, *c6._private_networks,
        *c6._private_networks_exceptions, c6._multicast_network]
addrs = set()
for n in nets:
    for a in n.network_address, n.broadcast_address:
        for d in -1, 0, 1:
            try:
                addrs.add(a + d)
            except ValueError:
                pass
for s in ['8.8.8.8', '1.1.1.1', '169.254.169.254', '100.100.100.200',
          '0.0.0.0', '255.255.255.255', '224.0.0.251', '239.255.255.250',
          '::ffff:127.0.0.1', '::ffff:8.8.8.8', '::ffff:169.254.169.254',
          '::ffff:224.0.0.251', '::ffff:100.64.0.1', '::127.0.0.1',
          '64:ff9b::7f00:1', '::', '::1', 'fe80::1', 'fd00::1', 'ff02::fb',
          '2606:4700:4700::1111', '2001:4860:4860::8888']:
    addrs.add(i.ip_address(s))
for a in sorted(addrs, key=lambda a: (a.version, int(a))):
    b = getattr(a, 'ipv4_mapped', None) or a
    print(a, int(b.is_global and not b.is_multicast))
`}, "", nil)
	if r.status != 0 {
		t.Fatalf("status %d: %s", r.status, r.stderr)
	}
	lines := strings.Split(strings.TrimSpace(r.stdout), "\n")
	if len(lines) < 150 {
		t.Fatalf("ipaddress printed only %d addresses", len(lines))
	}
	global := 0
	for _, line := range lines {
		addr, want, _ := strings.Cut(line, " ")
		if got := sandboxGlobal(netip.MustParseAddr(addr)); got != (want == "1") {
			t.Errorf("sandboxGlobal(%s) = %v, ipaddress says %s", addr, got, want)
		}
		if want == "1" {
			global++
		}
	}
	if global == 0 || global == len(lines) {
		t.Errorf("%d of %d addresses are global", global, len(lines))
	}
}

// TestSandboxLearn checks that a name leads only to the global addresses
// that it resolves to, for the ports of its entries, and that an address
// entry still allows the others.
func TestSandboxLearn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("NewSandbox refuses a sandbox on windows")
	}
	sb, err := NewSandbox(SandboxConfig{Net: []string{"example.com:443", "10.0.0.0/8:22"}})
	if err != nil {
		t.Fatal(err)
	}
	defer sb.Release()
	a := netip.MustParseAddr
	sb.Learn("Example.COM.", []netip.Addr{
		a("93.184.215.14"), a("2606:2800:21f:cb07:6820:80da:af6b:8b2c"),
		a("127.0.0.1"), a("::ffff:127.0.0.1"), a("::1"), a("169.254.169.254"),
		a("10.1.2.3"), a("100.64.0.1"), a("224.0.0.251"), a("fe80::1%en0"),
		a("fd00::1"), a("0.0.0.0"),
	})
	sb.Learn("example.org", []netip.Addr{a("1.1.1.1")})
	for _, c := range []struct {
		addr string
		port int
		want bool
	}{
		{"93.184.215.14", 443, true},
		{"::ffff:93.184.215.14", 443, true},
		{"93.184.215.14", 80, false},
		{"2606:2800:21f:cb07:6820:80da:af6b:8b2c", 443, true},
		{"127.0.0.1", 443, false},
		{"::ffff:127.0.0.1", 443, false},
		{"::1", 443, false},
		{"169.254.169.254", 443, false},
		{"100.64.0.1", 443, false},
		{"224.0.0.251", 443, false},
		{"fe80::1%en0", 443, false},
		{"fd00::1", 443, false},
		{"0.0.0.0", 443, false},
		{"10.1.2.3", 443, false},
		{"10.1.2.3", 22, true},
		{"1.1.1.1", 443, false},
	} {
		if got := sb.AllowsAddr(a(c.addr), c.port); got != c.want {
			t.Errorf("AllowsAddr(%s, %d) = %v, want %v", c.addr, c.port, got, c.want)
		}
	}
	for addr, want := range map[string]bool{
		"93.184.215.14": true, "127.0.0.1": false, "169.254.169.254": false,
		"10.1.2.3": true, "1.1.1.1": false,
	} {
		if got := sb.AllowsAddrLookup(a(addr)); got != want {
			t.Errorf("AllowsAddrLookup(%s) = %v, want %v", addr, got, want)
		}
	}
}

// TestSandboxZones checks which zones an address may have where a host name
// can stand: those that can name an interface.
func TestSandboxZones(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("NewSandbox refuses a sandbox on windows")
	}
	sb, err := NewSandbox(SandboxConfig{Net: []string{"*.example.com"}})
	if err != nil {
		t.Fatal(err)
	}
	defer sb.Release()
	dot := runtime.GOOS != "darwin" // a VLAN of linux has one in its name
	for name, want := range map[string]bool{
		"127.0.0.1": true, "::1": true, "fe80::1%lo0": true, "fe80::1%en10": true, "fe80::1%3": true, "fe80::1%br-ab_c": true,
		"fe80::1%eth0.100": dot, "::1%x.example.com": dot, "::1%0123456789abcdef": false, "::1%a b": false,
		"::1%a/b": false, "www.example.com": true, "www.example.org": false,
	} {
		if got := sb.AllowsName(name); got != want {
			t.Errorf("AllowsName(%q) = %v, want %v", name, got, want)
		}
	}
}
