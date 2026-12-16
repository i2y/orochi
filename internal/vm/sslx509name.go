//go:build !orochi_nossl

// OpenSSL 3.6's canonical encoding of an X509_NAME, which X509_NAME_cmp
// compares and X509_NAME_hash_ex hashes (crypto/x509/x_name.c,
// x509_name_canon, asn1_string_canon and i2d_name_canon; crypto/x509/
// x509_cmp.c, X509_NAME_cmp and X509_NAME_hash_ex). The certificate store
// of _ssl (sslx509store.go) orders and finds certificates and CRLs by it,
// and a capath directory names its files by its hash, as OpenSSL's do.
//
// orochi: how this differs from OpenSSL:
//   - The name is the DER of a Name that Go's parser accepted (the
//     RawSubject or RawIssuer of a certificate, the RawIssuer of a CRL);
//     sslX509NameCanon reads it again instead of keeping OpenSSL's parsed
//     X509_NAME_ENTRY stack, and returns ok false where OpenSSL's
//     canonicalization fails (a string that ASN1_STRING_to_UTF8 rejects).

package vm

import (
	"bytes"
	"crypto/sha1"
	"encoding/asn1"
	"errors"
	"sort"
	"unicode/utf8"
)

// The universal tags of the ASN.1 string types (include/openssl/asn1.h.in).
const (
	sslV_ASN1_UTF8STRING      = 12
	sslV_ASN1_SEQUENCE        = 16
	sslV_ASN1_SET             = 17
	sslV_ASN1_NUMERICSTRING   = 18
	sslV_ASN1_PRINTABLESTRING = 19
	sslV_ASN1_T61STRING       = 20
	sslV_ASN1_VIDEOTEXSTRING  = 21
	sslV_ASN1_IA5STRING       = 22
	sslV_ASN1_UTCTIME         = 23
	sslV_ASN1_GENERALIZEDTIME = 24
	sslV_ASN1_GRAPHICSTRING   = 25
	sslV_ASN1_VISIBLESTRING   = 26
	sslV_ASN1_GENERALSTRING   = 27
	sslV_ASN1_UNIVERSALSTRING = 28
	sslV_ASN1_BMPSTRING       = 30
)

// sslASN1MaskCanon reports whether asn1_string_canon converts a string of
// the universal tag to its canonical form (ASN1_MASK_CANON): UTF8String,
// BMPString, UniversalString, PrintableString, T61String, IA5String and
// VisibleString. Other values are copied across.
func sslASN1MaskCanon(tag int) bool {
	switch tag {
	case sslV_ASN1_UTF8STRING, sslV_ASN1_BMPSTRING, sslV_ASN1_UNIVERSALSTRING,
		sslV_ASN1_PRINTABLESTRING, sslV_ASN1_T61STRING, sslV_ASN1_IA5STRING,
		sslV_ASN1_VISIBLESTRING:
		return true
	}
	return false
}

// sslASN1Tag2Nbyte is a_mbstr.c's tag2nbyte through ASN1_STRING_to_UTF8:
// the width of a character of a string of the tag, 0 for UTF-8, -1 for a
// type ASN1_STRING_to_UTF8 does not convert.
func sslASN1Tag2Nbyte(tag int) int {
	switch tag {
	case sslV_ASN1_UTF8STRING:
		return 0
	case sslV_ASN1_NUMERICSTRING, sslV_ASN1_PRINTABLESTRING, sslV_ASN1_T61STRING,
		sslV_ASN1_VIDEOTEXSTRING, sslV_ASN1_IA5STRING, sslV_ASN1_UTCTIME,
		sslV_ASN1_GENERALIZEDTIME, sslV_ASN1_GRAPHICSTRING, sslV_ASN1_VISIBLESTRING,
		sslV_ASN1_GENERALSTRING:
		return 1
	case sslV_ASN1_UNIVERSALSTRING:
		return 4
	case sslV_ASN1_BMPSTRING:
		return 2
	}
	return -1
}

var errSSLASN1String = errors.New("ASN1_STRING_to_UTF8 failed")

// sslASN1StringToUTF8Tag is ASN1_STRING_to_UTF8 (crypto/asn1/a_mbstr.c,
// ASN1_mbstring_copy to B_ASN1_UTF8STRING) of the content of a string of
// the universal tag: Latin-1 bytes for the one-byte types, UCS-2 and UCS-4
// big-endian for BMPString and UniversalString, UTF-8 checked as such.
func sslASN1StringToUTF8Tag(tag int, data []byte) ([]byte, error) {
	var values []rune
	switch sslASN1Tag2Nbyte(tag) {
	case 0:
		for len(data) > 0 {
			r, n := utf8.DecodeRune(data)
			if r == utf8.RuneError && n <= 1 {
				return nil, errSSLASN1String // ASN1_R_INVALID_UTF8STRING
			}
			values = append(values, r)
			data = data[n:]
		}
	case 1:
		for _, b := range data {
			values = append(values, rune(b))
		}
	case 2:
		if len(data)&1 != 0 {
			return nil, errSSLASN1String // ASN1_R_INVALID_BMPSTRING_LENGTH
		}
		for i := 0; i < len(data); i += 2 {
			values = append(values, rune(data[i])<<8|rune(data[i+1]))
		}
	case 4:
		if len(data)&3 != 0 {
			return nil, errSSLASN1String // ASN1_R_INVALID_UNIVERSALSTRING_LENGTH
		}
		for i := 0; i < len(data); i += 4 {
			v := uint32(data[i])<<24 | uint32(data[i+1])<<16 | uint32(data[i+2])<<8 | uint32(data[i+3])
			if v > 0x10ffff {
				return nil, errSSLASN1String
			}
			values = append(values, rune(v))
		}
	default:
		return nil, errSSLASN1String
	}
	out := make([]byte, 0, len(values))
	for _, v := range values {
		// UTF8_putc refuses the surrogates.
		if v >= 0xd800 && v <= 0xdfff {
			return nil, errSSLASN1String
		}
		out = utf8.AppendRune(out, v)
	}
	return out, nil
}

// sslOsslIsspace is ossl_isspace: the C locale's white space.
func sslOsslIsspace(c byte) bool {
	return c == ' ' || (c >= '\t' && c <= '\r')
}

// sslASN1StringCanon is asn1_string_canon: the canonical form of the value
// of a name entry, as the DER of its new ASN1_STRING. A string of a type
// in ASN1_MASK_CANON becomes a UTF8String without leading and trailing
// white space, with each run of white space made one space and ASCII
// letters made lower case; any other value is copied across.
func sslASN1StringCanon(v asn1.RawValue) ([]byte, error) {
	if v.Class != asn1.ClassUniversal || v.IsCompound || !sslASN1MaskCanon(v.Tag) {
		return v.FullBytes, nil
	}
	data, err := sslASN1StringToUTF8Tag(v.Tag, v.Bytes)
	if err != nil {
		return nil, err
	}
	from := 0
	length := len(data)
	/* Ignore leading spaces */
	for length > 0 && sslOsslIsspace(data[from]) {
		from++
		length--
	}
	/* Ignore trailing spaces */
	for length > 0 && sslOsslIsspace(data[from+length-1]) {
		length--
	}
	out := make([]byte, 0, length)
	for i := 0; i < length; {
		c := data[from]
		switch {
		case c > 0x7f:
			/* If not ASCII set just copy across */
			out = append(out, c)
			from++
			i++
		case sslOsslIsspace(c):
			/* Collapse multiple spaces */
			out = append(out, ' ')
			for {
				from++
				i++
				if !(from < len(data) && sslOsslIsspace(data[from])) {
					break
				}
			}
		default:
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			out = append(out, c)
			from++
			i++
		}
	}
	return sslDERTLV(asn1.ClassUniversal, false, sslV_ASN1_UTF8STRING, out), nil
}

// sslDERTLV encodes a DER element of the class, form and tag (low tag
// numbers only) around content.
func sslDERTLV(class int, compound bool, tag int, content []byte) []byte {
	b := byte(class<<6) | byte(tag)
	if compound {
		b |= 0x20
	}
	out := []byte{b}
	n := len(content)
	switch {
	case n < 0x80:
		out = append(out, byte(n))
	default:
		var lb []byte
		for x := n; x > 0; x >>= 8 {
			lb = append([]byte{byte(x)}, lb...)
		}
		out = append(out, 0x80|byte(len(lb)))
		out = append(out, lb...)
	}
	return append(out, content...)
}

// sslDERCmp is tasn_enc.c's der_cmp, the order in which the DER encoder
// writes the elements of a SET OF.
func sslDERCmp(a, b []byte) int {
	n := min(len(a), len(b))
	if c := bytes.Compare(a[:n], b[:n]); c != 0 {
		return c
	}
	return len(a) - len(b)
}

var errSSLName = errors.New("malformed X509_NAME")

// sslX509NameCanon is x509_name_canon followed by i2d_name_canon: the
// canonical encoding of the Name whose DER is der, the encodings of its
// RDNs (SET OF X509_NAME_ENTRY, its entries canonical and in DER order)
// one after the other with no SEQUENCE around them, and empty for an empty
// name.
func sslX509NameCanon(der []byte) ([]byte, error) {
	var name asn1.RawValue
	rest, err := asn1.Unmarshal(der, &name)
	if err != nil || len(rest) != 0 || name.Class != asn1.ClassUniversal || name.Tag != sslV_ASN1_SEQUENCE {
		return nil, errSSLName
	}
	out := []byte{}
	rdns := name.Bytes
	for len(rdns) > 0 {
		var set asn1.RawValue
		if rdns, err = asn1.Unmarshal(rdns, &set); err != nil || set.Tag != sslV_ASN1_SET {
			return nil, errSSLName
		}
		var entries [][]byte
		atvs := set.Bytes
		for len(atvs) > 0 {
			var atv asn1.RawValue
			if atvs, err = asn1.Unmarshal(atvs, &atv); err != nil || atv.Tag != sslV_ASN1_SEQUENCE {
				return nil, errSSLName
			}
			var oid, value asn1.RawValue
			fields, err := asn1.Unmarshal(atv.Bytes, &oid)
			if err != nil || oid.Tag != asn1.TagOID {
				return nil, errSSLName
			}
			if fields, err = asn1.Unmarshal(fields, &value); err != nil || len(fields) != 0 {
				return nil, errSSLName
			}
			canon, err := sslASN1StringCanon(value)
			if err != nil {
				return nil, err
			}
			entry := append(append([]byte{}, oid.FullBytes...), canon...)
			entries = append(entries, sslDERTLV(asn1.ClassUniversal, true, sslV_ASN1_SEQUENCE, entry))
		}
		sort.SliceStable(entries, func(i, j int) bool { return sslDERCmp(entries[i], entries[j]) < 0 })
		out = append(out, sslDERTLV(asn1.ClassUniversal, true, sslV_ASN1_SET, bytes.Join(entries, nil))...)
	}
	return out, nil
}

// sslX509NameCmp is X509_NAME_cmp over canonical encodings: the shorter
// encoding first, then memcmp; -2 when either name has none.
func sslX509NameCmp(a, b []byte) int {
	if a == nil || b == nil {
		return -2
	}
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	return bytes.Compare(a, b)
}

// sslX509NameHash is X509_NAME_hash_ex: the first four bytes of the SHA-1
// of the canonical encoding, little-endian. ok is false where the name has
// no canonical encoding.
func sslX509NameHash(der []byte) (h uint32, ok bool) {
	canon, err := sslX509NameCanon(der)
	if err != nil {
		return 0, false
	}
	md := sha1.Sum(canon)
	return uint32(md[0]) | uint32(md[1])<<8 | uint32(md[2])<<16 | uint32(md[3])<<24, true
}
