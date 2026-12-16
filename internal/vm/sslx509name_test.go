//go:build !orochi_nossl

package vm

import (
	"encoding/asn1"
	"fmt"
	"testing"
	"unicode/utf16"
)

// TestSSLX509NameHash checks X509_NAME_hash_ex of names of every string
// type that asn1_string_canon converts, white space to collapse, upper
// case, a multi-valued RDN in both orders, an empty name and a type it
// copies across. The expected values are those of
// `openssl x509 -noout -subject_hash` (OpenSSL 3.6.4) for certificates with
// these subjects.
func TestSSLX509NameHash(t *testing.T) {
	str := func(tag int, b []byte) []byte { return sslDERTLV(0, false, tag, b) }
	bmp := func(s string) []byte {
		var b []byte
		for _, u := range utf16.Encode([]rune(s)) {
			b = append(b, byte(u>>8), byte(u))
		}
		return str(sslV_ASN1_BMPSTRING, b)
	}
	univ := func(s string) []byte {
		var b []byte
		for _, r := range s {
			b = append(b, byte(r>>24), byte(r>>16), byte(r>>8), byte(r))
		}
		return str(sslV_ASN1_UNIVERSALSTRING, b)
	}
	oid := func(ids ...int) []byte {
		b, err := asn1.Marshal(asn1.ObjectIdentifier(ids))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	cn, o, c, serial := oid(2, 5, 4, 3), oid(2, 5, 4, 10), oid(2, 5, 4, 6), oid(2, 5, 4, 5)
	atv := func(oid, val []byte) []byte {
		return sslDERTLV(0, true, sslV_ASN1_SEQUENCE, append(append([]byte{}, oid...), val...))
	}
	rdn := func(atvs ...[]byte) []byte {
		var b []byte
		for _, a := range atvs {
			b = append(b, a...)
		}
		return sslDERTLV(0, true, sslV_ASN1_SET, b)
	}
	name := func(rdns ...[]byte) []byte {
		var b []byte
		for _, r := range rdns {
			b = append(b, r...)
		}
		return sslDERTLV(0, true, sslV_ASN1_SEQUENCE, b)
	}
	for _, tc := range []struct {
		label string
		der   []byte
		want  string
	}{
		{"empty", name(), "eea339da"},
		{"printable", name(rdn(atv(c, str(19, []byte("JP")))), rdn(atv(cn, str(19, []byte("Example CA"))))), "14d5e64e"},
		{"spaces", name(rdn(atv(cn, str(12, []byte("  Foo \t\n  BAR   baz  "))))), "e409e638"},
		{"utf8", name(rdn(atv(cn, str(12, []byte("Ünïcödé  ÉXAMPLE"))))), "4670c97e"},
		{"bmp", name(rdn(atv(cn, bmp("Bmp  NAME Ä")))), "cf5e2b3e"},
		{"univ", name(rdn(atv(cn, univ("Univ NAME 😀")))), "77cf8642"},
		{"t61", name(rdn(atv(cn, str(20, []byte("T61 Caf\xe9 NAME"))))), "7a0ac0af"},
		{"ia5", name(rdn(atv(cn, str(22, []byte("IA5.Example.COM"))))), "decbfc13"},
		{"numeric", name(rdn(atv(serial, str(18, []byte("12 34"))))), "7b515964"},
		{"multivalued", name(rdn(atv(o, str(19, []byte("Org"))), atv(cn, str(19, []byte("Multi"))))), "43e6956b"},
		{"multirev", name(rdn(atv(cn, str(19, []byte("Multi"))), atv(o, str(19, []byte("Org"))))), "43e6956b"},
		{"onlyspaces", name(rdn(atv(cn, str(12, []byte("    "))))), "5da78770"},
	} {
		h, ok := sslX509NameHash(tc.der)
		if got := fmt.Sprintf("%08x", h); !ok || got != tc.want {
			t.Errorf("%s: hash %s (ok %v), want %s", tc.label, got, ok, tc.want)
		}
	}
}
