//go:build !orochi_nossl

package vm

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"math/big"
	"slices"
	"testing"
	"time"
)

// sslHostTestCert describes a certificate for the host check tests: subject
// commonName attributes (each in its own RDN, as the CPython oracle's
// certificates have them) and the subjectAltName entries, in order.
type sslHostTestCert struct {
	cn  []sslHostTestCN
	san []sslHostTestGN
}

// sslHostTestCN is a commonName attribute with an explicit ASN.1 string tag.
type sslHostTestCN struct {
	tag  int
	data []byte
}

// sslHostTestGN is a GeneralName: its context tag and content octets.
type sslHostTestGN struct {
	tag  int
	data []byte
}

func sslTestUTF8CN(names ...string) []sslHostTestCN {
	var out []sslHostTestCN
	for _, n := range names {
		out = append(out, sslHostTestCN{vASN1UTF8String, []byte(n)})
	}
	return out
}

func sslTestDNS(names ...string) []sslHostTestGN {
	var out []sslHostTestGN
	for _, n := range names {
		out = append(out, sslHostTestGN{genDNS, []byte(n)})
	}
	return out
}

// sslTestATV and sslTestRDNSET are an AttributeTypeAndValue and an RDN, for
// encoding/asn1.
type sslTestATV struct {
	Type  asn1.ObjectIdentifier
	Value asn1.RawValue
}
type sslTestRDNSET []sslTestATV

func sslTestMakeCert(t *testing.T, c sslHostTestCert) *sslX509 {
	t.Helper()
	var rdns [][]sslTestATV
	for _, cn := range c.cn {
		rdns = append(rdns, []sslTestATV{{
			Type:  asn1.ObjectIdentifier{2, 5, 4, 3},
			Value: asn1.RawValue{Class: asn1.ClassUniversal, Tag: cn.tag, Bytes: cn.data},
		}})
	}
	rdns = append(rdns, []sslTestATV{{
		Type:  asn1.ObjectIdentifier{2, 5, 4, 10},
		Value: asn1.RawValue{Class: asn1.ClassUniversal, Tag: asn1.TagPrintableString, Bytes: []byte("verifytest")},
	}})
	rawSubject, err := asn1.Marshal(rdnSeq(rdns))
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		RawSubject:   rawSubject,
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	if c.san != nil {
		var body []byte
		for _, gn := range c.san {
			el, err := asn1.Marshal(asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: gn.tag, IsCompound: gn.tag == genOtherName, Bytes: gn.data})
			if err != nil {
				t.Fatal(err)
			}
			body = append(body, el...)
		}
		der, err := asn1.Marshal(asn1.RawValue{Class: asn1.ClassUniversal, Tag: asn1.TagSequence, IsCompound: true, Bytes: body})
		if err != nil {
			t.Fatal(err)
		}
		template.ExtraExtensions = []pkix.Extension{{Id: asn1.ObjectIdentifier{2, 5, 29, 17}, Value: der}}
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	x, _, err := sslD2iX509(der)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

// rdnSeq builds the DER SEQUENCE OF SET OF AttributeTypeAndValue of a Name.
func rdnSeq(rdns [][]sslTestATV) []sslTestRDNSET {
	out := make([]sslTestRDNSET, len(rdns))
	for i, r := range rdns {
		out[i] = sslTestRDNSET(r)
	}
	return out
}

// The certificates of the CPython differential matrix (the host/ cases).
var sslHostTestCerts = map[string]sslHostTestCert{
	"h_exact":        {san: sslTestDNS("localhost", "example.com")},
	"h_wild":         {san: sslTestDNS("*.example.com")},
	"h_wild_tld":     {san: sslTestDNS("*.com")},
	"h_wild_partial": {san: sslTestDNS("f*.example.com", "*o.example.org", "b*r.example.net")},
	"h_wild_mid":     {san: sslTestDNS("www.*.example.com")},
	"h_wild_idna":    {san: sslTestDNS("xn--*.example.com", "*.xn--bcher-kva.example")},
	"h_wild_upper":   {san: sslTestDNS("*.EXAMPLE.com")},
	"h_wild_double":  {san: sslTestDNS("*.*.example.com")},
	"h_trailing_dot": {san: sslTestDNS("example.com.")},
	"h_cn_only":      {cn: sslTestUTF8CN("cn.example.com")},
	"h_cn_wild":      {cn: sslTestUTF8CN("*.cn.example.com")},
	"h_cn_and_san":   {cn: sslTestUTF8CN("cn.example.com"), san: sslTestDNS("san.example.com")},
	"h_cn_ipsan":     {cn: sslTestUTF8CN("cn.example.com"), san: []sslHostTestGN{{genIPAdd, []byte{127, 0, 0, 1}}}},
	"h_multi_cn":     {cn: sslTestUTF8CN("a.example.com", "b.example.com")},
	"h_cn_ip":        {cn: sslTestUTF8CN("127.0.0.1")},
	"h_ip4":          {san: []sslHostTestGN{{genIPAdd, []byte{127, 0, 0, 1}}}},
	"h_ip6":          {san: []sslHostTestGN{{genIPAdd, []byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1}}}},
	// The oracle's certificate was made by Go's x509.CreateCertificate from
	// the IPv4-mapped IPv6 address ::ffff:127.0.0.1, which stores it as the
	// 4 octets of 127.0.0.1 (and Go refuses to parse the 16 octet form).
	"h_ip_mapped":  {san: []sslHostTestGN{{genIPAdd, []byte{127, 0, 0, 1}}}},
	"h_ip_in_dns":  {san: sslTestDNS("127.0.0.1")},
	"h_underscore": {san: sslTestDNS("a_b.example.com", "*.under.example")},
}

// sslHostTestCheck is what _ssl does for a server_hostname with check_hostname
// on: set1_ip and X509_check_ip for an IP address, else X509_check_host.
func sslHostTestCheck(c *sslX509, host string, flags uint32) bool {
	return sslCheckID(c, host, flags)
}

func TestSSLHostCheckMatrix(t *testing.T) {
	certs := map[string]*sslX509{}
	for name, spec := range sslHostTestCerts {
		certs[name] = sslTestMakeCert(t, spec)
	}
	for _, row := range sslHostCheckMatches {
		cert := certs[row.cert]
		if cert == nil {
			t.Fatalf("unknown certificate %q", row.cert)
		}
		for _, host := range sslHostCheckNames {
			want := slices.Contains(row.match, host)
			if got := sslHostTestCheck(cert, host, row.flags); got != want {
				t.Errorf("%s flags=%#x host=%q: match=%v, CPython %v", row.cert, row.flags, host, got, want)
			}
		}
	}
}

func TestSSLA2iIPADDRESS(t *testing.T) {
	for _, tc := range sslA2iCases {
		if got := sslA2iIPADDRESS(tc.host) != nil; got != tc.isIP {
			t.Errorf("a2i_IPADDRESS(%q) accepted=%v, CPython %v", tc.host, got, tc.isIP)
		}
	}
	// The octets: IPv4 gives 4 bytes, IPv6 16, '::' expands in place.
	values := []struct {
		host string
		want []byte
	}{
		{"1.2.3.4", []byte{1, 2, 3, 4}},
		{"0.0.0.0", []byte{0, 0, 0, 0}},
		{"255.255.255.255", []byte{255, 255, 255, 255}},
		{"::", make([]byte, 16)},
		{"::1", append(make([]byte, 15), 1)},
		{"1::", append([]byte{0, 1}, make([]byte, 14)...)},
		{"1:2:3:4:5:6:7:8", []byte{0, 1, 0, 2, 0, 3, 0, 4, 0, 5, 0, 6, 0, 7, 0, 8}},
		{"1::8", []byte{0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 8}},
		{"::ffff:1.2.3.4", []byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xff, 0xff, 1, 2, 3, 4}},
		{"a:B:c:D:e:F:1.2.3.4", []byte{0, 0xa, 0, 0xb, 0, 0xc, 0, 0xd, 0, 0xe, 0, 0xf, 1, 2, 3, 4}},
		{"FE80::1", []byte{0xfe, 0x80, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1}},
	}
	for _, tc := range values {
		if got := sslA2iIPADDRESS(tc.host); !bytes.Equal(got, tc.want) {
			t.Errorf("a2i_IPADDRESS(%q) = %v, want %v", tc.host, got, tc.want)
		}
	}
	// C strings end at the first NUL.
	if got := sslA2iIPADDRESS("1.2.3.4\x00x"); !bytes.Equal(got, []byte{1, 2, 3, 4}) {
		t.Errorf("a2i_IPADDRESS with a NUL = %v", got)
	}
}

// Behavior that follows from do_x509_check and that the CPython matrix does
// not reach: the order and types of the subjectAltName entries, the
// X509_CHECK_FLAG_* flags it does not set, the string types of the CN and the
// return values.
func TestSSLHostCheckSemantics(t *testing.T) {
	ip4 := sslHostTestGN{genIPAdd, []byte{10, 0, 0, 1}}
	email := sslHostTestGN{genEmail, []byte("a@example.com")}
	uri := sslHostTestGN{genURI, []byte("https://www.example.com/")}
	t.Run("san order and other types", func(t *testing.T) {
		c := sslTestMakeCert(t, sslHostTestCert{
			cn:  sslTestUTF8CN("cn.example.com"),
			san: []sslHostTestGN{email, ip4, {genDNS, []byte("one.example.com")}, uri, {genDNS, []byte("two.example.com")}},
		})
		for host, want := range map[string]int{"one.example.com": 1, "two.example.com": 1, "cn.example.com": 0, "www.example.com": 0} {
			if got := sslX509CheckHost(c, host, 0, 0, nil); got != want {
				t.Errorf("X509_check_host(%q) = %d, want %d", host, got, want)
			}
		}
		// ALWAYS_CHECK_SUBJECT also looks at the CN.
		if got := sslX509CheckHost(c, "cn.example.com", 0, x509CheckFlagAlwaysCheckSubject, nil); got != 1 {
			t.Errorf("ALWAYS_CHECK_SUBJECT: %d", got)
		}
		if got := sslX509CheckIP(c, []byte{10, 0, 0, 1}, 0); got != 1 {
			t.Errorf("X509_check_ip = %d", got)
		}
		if got := sslX509CheckIP(c, []byte{10, 0, 0, 2}, 0); got != 0 {
			t.Errorf("X509_check_ip mismatch = %d", got)
		}
	})
	t.Run("ip san only leaves the CN to X509_check_host", func(t *testing.T) {
		c := sslTestMakeCert(t, sslHostTestCert{cn: sslTestUTF8CN("cn.example.com"), san: []sslHostTestGN{ip4, email}})
		if got := sslX509CheckHost(c, "cn.example.com", 0, 0, nil); got != 1 {
			t.Errorf("CN with a SAN that has no dNSName: %d", got)
		}
		if got := sslX509CheckHost(c, "cn.example.com", 0, x509CheckFlagNeverCheckSubject, nil); got != 0 {
			t.Errorf("NEVER_CHECK_SUBJECT: %d", got)
		}
	})
	t.Run("peername", func(t *testing.T) {
		c := sslTestMakeCert(t, sslHostTestCert{san: sslTestDNS("*.example.com")})
		var peer string
		if got := sslX509CheckHost(c, "WWW.example.com", 0, 0, &peer); got != 1 || peer != "*.example.com" {
			t.Errorf("peername = %q (%d)", peer, got)
		}
	})
	t.Run("dot subdomains and multi label", func(t *testing.T) {
		c := sslTestMakeCert(t, sslHostTestCert{san: sslTestDNS("www.example.com", "*.wild.example")})
		// A leading '.' in the checked name is OpenSSL's sub-domain match.
		if got := sslX509CheckHost(c, ".example.com", 0, 0, nil); got != 1 {
			t.Errorf(".example.com: %d", got)
		}
		if got := sslX509CheckHost(c, "a.b.wild.example", 0, 0, nil); got != 0 {
			t.Errorf("two labels: %d", got)
		}
		if got := sslX509CheckHost(c, "a.b.wild.example", 0, x509CheckFlagMultiLabelWildcards, nil); got != 1 {
			t.Errorf("MULTI_LABEL_WILDCARDS: %d", got)
		}
		if got := sslX509CheckHost(c, ".example.com", 0, x509CheckFlagSingleLabelSubdomains, nil); got != 1 {
			t.Errorf("SINGLE_LABEL_SUBDOMAINS: %d", got)
		}
		if got := sslX509CheckHost(c, ".com", 0, x509CheckFlagSingleLabelSubdomains, nil); got != 0 {
			t.Errorf("SINGLE_LABEL_SUBDOMAINS .com: %d", got)
		}
	})
	t.Run("a NUL in the pattern never matches", func(t *testing.T) {
		c := sslTestMakeCert(t, sslHostTestCert{san: sslTestDNS("www.example.com\x00.evil.test")})
		if got := sslX509CheckHost(c, "www.example.com", 0, 0, nil); got != 0 {
			t.Errorf("%d", got)
		}
		if got := sslX509CheckHost(c, "www.example.com\x00.evil.test", 27, 0, nil); got != -2 {
			t.Errorf("embedded NUL in the name: %d", got)
		}
	})
	t.Run("cn string types", func(t *testing.T) {
		bmp := []byte{0, 'w', 0, 'w', 0, 'w', 0x00, 0xe9} // "wwwé"
		c := sslTestMakeCert(t, sslHostTestCert{cn: []sslHostTestCN{{vASN1BMPString, bmp}, {vASN1T61String, []byte("t61.example.com")}, {vASN1PrintableStr, []byte("p.example.com")}}})
		for host, want := range map[string]int{"wwwé": 1, "t61.example.com": 1, "p.example.com": 1, "other": 0} {
			if got := sslX509CheckHost(c, host, 0, 0, nil); got != want {
				t.Errorf("X509_check_host(%q) = %d, want %d", host, got, want)
			}
		}
		// T61String is ISO 8859-1 for ASN1_STRING_to_UTF8.
		c = sslTestMakeCert(t, sslHostTestCert{cn: []sslHostTestCN{{vASN1T61String, []byte{'w', 0xe9}}}})
		if got := sslX509CheckHost(c, "wé", 0, 0, nil); got != 1 {
			t.Errorf("T61String: %d", got)
		}
	})
	t.Run("host argument", func(t *testing.T) {
		c := sslTestMakeCert(t, sslHostTestCert{san: sslTestDNS("example.com")})
		if got := sslX509CheckHost(c, "example.com\x00", 12, 0, nil); got != 1 {
			t.Errorf("terminating NUL in the length: %d", got)
		}
		if got := sslX509CheckHost(c, "example.com", 4, 0, nil); got != 0 {
			t.Errorf("chklen 4: %d", got)
		}
	})
}

// Generated from CPython 3.14.6 + OpenSSL 3.6.4 (ssl.SSLContext with check_hostname
// against a server certificate): the host names of sslHostCheckNames that each
// certificate matched under each _host_flags value (None is the default, 4).
var sslHostCheckMatches = []struct {
	cert  string
	flags uint32
	match []string
}{
	{"h_exact", 4, []string{"localhost", "LOCALHOST", "example.com", "EXAMPLE.COM"}},
	{"h_wild", 4, []string{"www.example.com", "WWW.Example.Com", "foo.example.com", "fo.example.com", "f.example.com", "xn--abc.example.com", "cn.example.com", "san.example.com", "a.example.com", "b.example.com", "*.example.com", "-a.example.com", "a-.example.com"}},
	{"h_wild_tld", 4, []string{}},
	{"h_wild_partial", 4, []string{}},
	{"h_wild_mid", 4, []string{}},
	{"h_wild_idna", 4, []string{"abc.xn--bcher-kva.example"}},
	{"h_wild_upper", 4, []string{"www.example.com", "WWW.Example.Com", "foo.example.com", "fo.example.com", "f.example.com", "xn--abc.example.com", "cn.example.com", "san.example.com", "a.example.com", "b.example.com", "*.example.com", "-a.example.com", "a-.example.com"}},
	{"h_wild_double", 4, []string{}},
	{"h_trailing_dot", 4, []string{"example.com."}},
	{"h_cn_only", 4, []string{"cn.example.com"}},
	{"h_cn_wild", 4, []string{"x.cn.example.com"}},
	{"h_cn_and_san", 4, []string{"san.example.com"}},
	{"h_cn_ipsan", 4, []string{"cn.example.com", "127.0.0.1"}},
	{"h_multi_cn", 4, []string{"a.example.com", "b.example.com"}},
	{"h_cn_ip", 4, []string{}},
	{"h_ip4", 4, []string{"127.0.0.1"}},
	{"h_ip6", 4, []string{"::1", "0:0:0:0:0:0:0:1"}},
	{"h_ip_mapped", 4, []string{"127.0.0.1"}},
	{"h_ip_in_dns", 4, []string{}},
	{"h_underscore", 4, []string{"a_b.example.com", "x.under.example", "a-b.under.example"}},
	{"h_exact", 0, []string{"localhost", "LOCALHOST", "example.com", "EXAMPLE.COM"}},
	{"h_wild", 0, []string{"www.example.com", "WWW.Example.Com", "foo.example.com", "fo.example.com", "f.example.com", "xn--abc.example.com", "cn.example.com", "san.example.com", "a.example.com", "b.example.com", "*.example.com", "-a.example.com", "a-.example.com"}},
	{"h_wild_tld", 0, []string{}},
	{"h_wild_partial", 0, []string{"foo.example.com", "fo.example.com", "f.example.com", "zoo.example.org", "o.example.org"}},
	{"h_wild_mid", 0, []string{}},
	{"h_wild_idna", 0, []string{"abc.xn--bcher-kva.example"}},
	{"h_wild_upper", 0, []string{"www.example.com", "WWW.Example.Com", "foo.example.com", "fo.example.com", "f.example.com", "xn--abc.example.com", "cn.example.com", "san.example.com", "a.example.com", "b.example.com", "*.example.com", "-a.example.com", "a-.example.com"}},
	{"h_wild_double", 0, []string{}},
	{"h_trailing_dot", 0, []string{"example.com."}},
	{"h_cn_only", 0, []string{"cn.example.com"}},
	{"h_cn_wild", 0, []string{"x.cn.example.com"}},
	{"h_cn_and_san", 0, []string{"san.example.com"}},
	{"h_cn_ipsan", 0, []string{"cn.example.com", "127.0.0.1"}},
	{"h_multi_cn", 0, []string{"a.example.com", "b.example.com"}},
	{"h_cn_ip", 0, []string{}},
	{"h_ip4", 0, []string{"127.0.0.1"}},
	{"h_ip6", 0, []string{"::1", "0:0:0:0:0:0:0:1"}},
	{"h_ip_mapped", 0, []string{"127.0.0.1"}},
	{"h_ip_in_dns", 0, []string{}},
	{"h_underscore", 0, []string{"a_b.example.com", "x.under.example", "a-b.under.example"}},
	{"h_exact", 2, []string{"localhost", "LOCALHOST", "example.com", "EXAMPLE.COM"}},
	{"h_wild", 2, []string{"*.example.com"}},
	{"h_wild_tld", 2, []string{}},
	{"h_wild_partial", 2, []string{}},
	{"h_wild_mid", 2, []string{}},
	{"h_wild_idna", 2, []string{}},
	{"h_wild_upper", 2, []string{"*.example.com"}},
	{"h_wild_double", 2, []string{}},
	{"h_trailing_dot", 2, []string{"example.com."}},
	{"h_cn_only", 2, []string{"cn.example.com"}},
	{"h_cn_wild", 2, []string{}},
	{"h_cn_and_san", 2, []string{"san.example.com"}},
	{"h_cn_ipsan", 2, []string{"cn.example.com", "127.0.0.1"}},
	{"h_multi_cn", 2, []string{"a.example.com", "b.example.com"}},
	{"h_cn_ip", 2, []string{}},
	{"h_ip4", 2, []string{"127.0.0.1"}},
	{"h_ip6", 2, []string{"::1", "0:0:0:0:0:0:0:1"}},
	{"h_ip_mapped", 2, []string{"127.0.0.1"}},
	{"h_ip_in_dns", 2, []string{}},
	{"h_underscore", 2, []string{"a_b.example.com"}},
	{"h_exact", 8, []string{"localhost", "LOCALHOST", "example.com", "EXAMPLE.COM"}},
	{"h_wild", 8, []string{"www.example.com", "WWW.Example.Com", "a.b.example.com", "foo.example.com", "fo.example.com", "f.example.com", "www.foo.example.com", "xn--abc.example.com", "cn.example.com", "x.cn.example.com", "san.example.com", "a.example.com", "b.example.com", "*.example.com", "-a.example.com", "a-.example.com", "1.2.3.4.example.com"}},
	{"h_wild_tld", 8, []string{}},
	{"h_wild_partial", 8, []string{"foo.example.com", "fo.example.com", "f.example.com", "zoo.example.org", "o.example.org"}},
	{"h_wild_mid", 8, []string{}},
	{"h_wild_idna", 8, []string{"abc.xn--bcher-kva.example"}},
	{"h_wild_upper", 8, []string{"www.example.com", "WWW.Example.Com", "a.b.example.com", "foo.example.com", "fo.example.com", "f.example.com", "www.foo.example.com", "xn--abc.example.com", "cn.example.com", "x.cn.example.com", "san.example.com", "a.example.com", "b.example.com", "*.example.com", "-a.example.com", "a-.example.com", "1.2.3.4.example.com"}},
	{"h_wild_double", 8, []string{}},
	{"h_trailing_dot", 8, []string{"example.com."}},
	{"h_cn_only", 8, []string{"cn.example.com"}},
	{"h_cn_wild", 8, []string{"x.cn.example.com"}},
	{"h_cn_and_san", 8, []string{"san.example.com"}},
	{"h_cn_ipsan", 8, []string{"cn.example.com", "127.0.0.1"}},
	{"h_multi_cn", 8, []string{"a.example.com", "b.example.com"}},
	{"h_cn_ip", 8, []string{}},
	{"h_ip4", 8, []string{"127.0.0.1"}},
	{"h_ip6", 8, []string{"::1", "0:0:0:0:0:0:0:1"}},
	{"h_ip_mapped", 8, []string{"127.0.0.1"}},
	{"h_ip_in_dns", 8, []string{}},
	{"h_underscore", 8, []string{"a_b.example.com", "x.under.example", "a-b.under.example"}},
	{"h_exact", 1, []string{"localhost", "LOCALHOST", "example.com", "EXAMPLE.COM"}},
	{"h_wild", 1, []string{"www.example.com", "WWW.Example.Com", "foo.example.com", "fo.example.com", "f.example.com", "xn--abc.example.com", "cn.example.com", "san.example.com", "a.example.com", "b.example.com", "*.example.com", "-a.example.com", "a-.example.com"}},
	{"h_wild_tld", 1, []string{}},
	{"h_wild_partial", 1, []string{"foo.example.com", "fo.example.com", "f.example.com", "zoo.example.org", "o.example.org"}},
	{"h_wild_mid", 1, []string{}},
	{"h_wild_idna", 1, []string{"abc.xn--bcher-kva.example"}},
	{"h_wild_upper", 1, []string{"www.example.com", "WWW.Example.Com", "foo.example.com", "fo.example.com", "f.example.com", "xn--abc.example.com", "cn.example.com", "san.example.com", "a.example.com", "b.example.com", "*.example.com", "-a.example.com", "a-.example.com"}},
	{"h_wild_double", 1, []string{}},
	{"h_trailing_dot", 1, []string{"example.com."}},
	{"h_cn_only", 1, []string{"cn.example.com"}},
	{"h_cn_wild", 1, []string{"x.cn.example.com"}},
	{"h_cn_and_san", 1, []string{"cn.example.com", "san.example.com"}},
	{"h_cn_ipsan", 1, []string{"cn.example.com", "127.0.0.1"}},
	{"h_multi_cn", 1, []string{"a.example.com", "b.example.com"}},
	{"h_cn_ip", 1, []string{}},
	{"h_ip4", 1, []string{"127.0.0.1"}},
	{"h_ip6", 1, []string{"::1", "0:0:0:0:0:0:0:1"}},
	{"h_ip_mapped", 1, []string{"127.0.0.1"}},
	{"h_ip_in_dns", 1, []string{}},
	{"h_underscore", 1, []string{"a_b.example.com", "x.under.example", "a-b.under.example"}},
	{"h_exact", 32, []string{"localhost", "LOCALHOST", "example.com", "EXAMPLE.COM"}},
	{"h_wild", 32, []string{"www.example.com", "WWW.Example.Com", "foo.example.com", "fo.example.com", "f.example.com", "xn--abc.example.com", "cn.example.com", "san.example.com", "a.example.com", "b.example.com", "*.example.com", "-a.example.com", "a-.example.com"}},
	{"h_wild_tld", 32, []string{}},
	{"h_wild_partial", 32, []string{"foo.example.com", "fo.example.com", "f.example.com", "zoo.example.org", "o.example.org"}},
	{"h_wild_mid", 32, []string{}},
	{"h_wild_idna", 32, []string{"abc.xn--bcher-kva.example"}},
	{"h_wild_upper", 32, []string{"www.example.com", "WWW.Example.Com", "foo.example.com", "fo.example.com", "f.example.com", "xn--abc.example.com", "cn.example.com", "san.example.com", "a.example.com", "b.example.com", "*.example.com", "-a.example.com", "a-.example.com"}},
	{"h_wild_double", 32, []string{}},
	{"h_trailing_dot", 32, []string{"example.com."}},
	{"h_cn_only", 32, []string{}},
	{"h_cn_wild", 32, []string{}},
	{"h_cn_and_san", 32, []string{"san.example.com"}},
	{"h_cn_ipsan", 32, []string{"127.0.0.1"}},
	{"h_multi_cn", 32, []string{}},
	{"h_cn_ip", 32, []string{}},
	{"h_ip4", 32, []string{"127.0.0.1"}},
	{"h_ip6", 32, []string{"::1", "0:0:0:0:0:0:0:1"}},
	{"h_ip_mapped", 32, []string{"127.0.0.1"}},
	{"h_ip_in_dns", 32, []string{}},
	{"h_underscore", 32, []string{"a_b.example.com", "x.under.example", "a-b.under.example"}},
}

var sslHostCheckNames = []string{
	"localhost",
	"LOCALHOST",
	"example.com",
	"EXAMPLE.COM",
	"example.com.",
	"www.example.com",
	"WWW.Example.Com",
	"a.b.example.com",
	"a_b.example.com",
	"x.under.example",
	"a-b.under.example",
	"foo.example.com",
	"fo.example.com",
	"f.example.com",
	"zoo.example.org",
	"o.example.org",
	"bar.example.net",
	"br.example.net",
	"baz.example.net",
	"www.foo.example.com",
	"xn--abc.example.com",
	"abc.xn--bcher-kva.example",
	"bücher.example",
	"cn.example.com",
	"x.cn.example.com",
	"san.example.com",
	"a.example.com",
	"b.example.com",
	"127.0.0.1",
	"::1",
	"::ffff:127.0.0.1",
	"0:0:0:0:0:0:0:1",
	"127.000.000.001",
	"127.1",
	"com",
	"example",
	"*.example.com",
	"-a.example.com",
	"a-.example.com",
	"127.0.0.1.",
	" 127.0.0.1",
	"[::1]",
	"1.2.3.4.example.com",
}

// Generated from CPython 3.14.6 + OpenSSL 3.6.4: server_hostname values for which
// a2i_IPADDRESS succeeded (the certificate check ended with verify code 64, IP
// address mismatch, or matched) and those it rejected (code 62, host name mismatch).
var sslA2iCases = []struct {
	host string
	isIP bool
}{
	{"1.2.3.4", true},
	{"01.2.3.4", false},
	{"1.02.3.4", false},
	{"0.0.0.0", true},
	{"00.0.0.0", false},
	{"1.2.3.4.", false},
	{"1.2.3", false},
	{"1.2.3.4.5", false},
	{"256.1.1.1", false},
	{"255.255.255.255", true},
	{"1.2.3.256", false},
	{"1.2.3.-4", false},
	{"+1.2.3.4", false},
	{"1.2.3.4 ", false},
	{" 1.2.3.4", false},
	{"1.2.3.", false},
	{"0x1.2.3.4", false},
	{"1.2.3.0004", false},
	{"1.2.3.000", false},
	{"127.1", false},
	{"::", true},
	{"::1", true},
	{"1::", true},
	{"::1.2.3.4", true},
	{"::ffff:1.2.3.4", true},
	{"1:2:3:4:5:6:7:8", true},
	{"1:2:3:4:5:6:7::", true},
	{"::2:3:4:5:6:7:8", true},
	{"1:2:3:4:5:6:7:8:9", false},
	{"1:2:3:4:5:6::8", true},
	{"1::8", true},
	{"1:::8", false},
	{":::", false},
	{":::1", false},
	{"1:2::3::4", false},
	{"::1::", false},
	{"1:2:3:4:5:6:1.2.3.4", true},
	{"1:2:3:4:5:6:7:1.2.3.4", false},
	{"::1.2.3.4.5", false},
	{"1.2.3.4::", false},
	{"::1.2.3", false},
	{"::01.2.3.4", false},
	{"12345::", false},
	{"::12345", false},
	{"::g", false},
	{"::G1", false},
	{"::fFfF", true},
	{"FE80::1", true},
	{"fe80::1%eth0", false},
	{"[::1]", false},
	{"::1 ", false},
	{" ::1", false},
	{"::1.", false},
	{"1:2:3:4:5:6:7:", false},
	{"1:2:3:4:5:6:7", false},
	{"1:2:3:4:5::6:7:8", false},
	{"1:2:3:4:5:6:7::8", false},
	{"::1:2:3:4:5:6:7", true},
	{"::1:2:3:4:5:6:7:8", false},
	{"0:0:0:0:0:0:0:1", true},
	{"00000::1", false},
	{"1:2:3:4::5:6:7:8", false},
	{"a:b:c:d:e:f:1.2.3.4", true},
	{"a:b:c:d:e:f:7:1.2.3.4", false},
	{"::0.0.0.0", true},
	{":1:2:3:4:5:6:7", false},
	{"1:2:3:4:5:6:7:", false},
	{"::ffff:1.2.3.4.", false},
	{"1.2.3.4:5", false},
	{"localhost", false},
	{"example.com", false},
	{"1.2.3.4.example.com", false},
	{"12.34.56.78", true},
	{"1e2.3.4.5", false},
}
