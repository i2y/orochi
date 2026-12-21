//go:build !orochi_nossl

// This file is a translation to Go, with changes, of parts of these files of
// OpenSSL 3.6:
//   crypto/x509/x_name.c
//     Copyright 1995-2025 The OpenSSL Project Authors. All Rights Reserved.
//   crypto/x509/x509_cmp.c
//     Copyright 1995-2025 The OpenSSL Project Authors. All Rights Reserved.
//   crypto/asn1/a_strex.c
//   crypto/asn1/a_bitstr.c
//   crypto/asn1/a_mbstr.c
//     Copyright The OpenSSL Project Authors
// Licensed under the Apache License 2.0; its text is in section 3.9 of
// THIRD_PARTY_NOTICES.md.

// OpenSSL 3.6's X509_NAME as d2i_X509_NAME decodes it, and its canonical
// encoding, which X509_NAME_cmp compares and X509_NAME_hash_ex hashes
// (crypto/x509/x_name.c: the X509_NAME_ENTRY template, x509_name_ex_d2i,
// x509_name_canon, asn1_string_canon and i2d_name_canon; crypto/x509/
// x509_cmp.c: X509_NAME_cmp and X509_NAME_hash_ex; crypto/asn1/a_strex.c:
// ASN1_STRING_to_UTF8; crypto/asn1/a_bitstr.c: ossl_i2c_ASN1_BIT_STRING).
// The certificate store of _ssl (sslx509store.go) orders and finds
// certificates and CRLs by the canonical encoding, and a capath directory
// names its files by its hash, as OpenSSL's do.

package vm

import (
	"bytes"
	"crypto/sha1"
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

// sslASN1Tag2Nbyte is tag2nbyte of crypto/asn1/a_strex.c, as
// ASN1_STRING_to_UTF8 reads it: the width of a character of a string of
// the tag, 0 for UTF-8, -1 for a type ASN1_STRING_to_UTF8 does not
// convert.
func sslASN1Tag2Nbyte(tag int) int {
	switch tag {
	case sslV_ASN1_UTF8STRING:
		return 0
	case sslV_ASN1_NUMERICSTRING, sslV_ASN1_PRINTABLESTRING, sslV_ASN1_T61STRING,
		sslV_ASN1_IA5STRING, sslV_ASN1_UTCTIME, sslV_ASN1_GENERALIZEDTIME,
		sslV_ASN1_ISO64STRING:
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
		// The surrogates are not characters (is_unicode_valid in type_str
		// of crypto/asn1/a_mbstr.c).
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
// of a name entry. A string of a type in ASN1_MASK_CANON becomes a
// UTF8String without leading and trailing white space, with each run of
// white space made one space and ASCII letters made lower case; any other
// value is copied across (ASN1_STRING_copy, the flags included).
func sslASN1StringCanon(in sslASN1String) (sslASN1String, error) {
	/* If type not in bitmask just copy string across */
	if !sslASN1MaskCanon(in.typ) {
		return in, nil
	}
	data, err := sslASN1StringToUTF8Tag(in.typ, in.data)
	if err != nil {
		return sslASN1String{}, err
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
	return sslASN1String{typ: sslV_ASN1_UTF8STRING, data: out}, nil
}

// sslI2cASN1BitString is ossl_i2c_ASN1_BIT_STRING: the unused bits octet
// (from the flags when ASN1_STRING_FLAG_BITS_LEFT is set, else from the
// last nonzero octet, whose trailing zero octets are dropped) and the
// octets with the unused bits cleared.
func sslI2cASN1BitString(a sslASN1String) []byte {
	data := a.data
	bits := 0
	if len(data) > 0 {
		if a.flags&sslASN1StringFlagBitsLeft != 0 {
			bits = a.flags & 0x07
		} else {
			for len(data) > 0 && data[len(data)-1] == 0 {
				data = data[:len(data)-1]
			}
			if len(data) > 0 {
				j := data[len(data)-1]
				for bits = 0; bits < 8 && j&(1<<bits) == 0; bits++ {
				}
				if bits == 8 {
					bits = 0 /* should not happen */
				}
			}
		}
	}
	out := append([]byte{byte(bits)}, data...)
	if len(data) > 0 {
		out[len(out)-1] &= byte(0xff << bits)
	}
	return out
}

// sslI2dASN1String is the encoding asn1_i2d_ex_primitive writes for a
// string of an MSTRING (its type is the tag): a SEQUENCE, SET or OTHER
// value is its kept encoding, a BIT STRING goes through
// ossl_i2c_ASN1_BIT_STRING, any other type is its octets.
func sslI2dASN1String(a sslASN1String) []byte {
	switch a.typ {
	case sslV_ASN1_SEQUENCE, sslV_ASN1_SET, sslV_ASN1_OTHER:
		return a.data
	case sslV_ASN1_BIT_STRING:
		return sslDERTLV(0, false, sslV_ASN1_BIT_STRING, sslI2cASN1BitString(a))
	}
	return sslDERTLV(0, false, a.typ, a.data)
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

// sslX509NameEntry is an X509_NAME_ENTRY: the object (its text and content
// octets), the value (an ASN1_PRINTABLE) and the index of the RDN of the
// Name it came from (set).
type sslX509NameEntry struct {
	oid    string
	oidDER []byte
	value  sslASN1String
	set    int
}

// sslX509NameMax is X509_NAME_MAX, the most octets x509_name_ex_d2i reads.
const sslX509NameMax = 1024 * 1024

// sslD2iX509NameEntry decodes an X509_NAME_ENTRY: SEQUENCE { object OBJECT
// IDENTIFIER, value ASN1_PRINTABLE }.
func sslD2iX509NameEntry(n *sslDERNode) (sslX509NameEntry, bool) {
	if n.class != 0 || n.tag != sslV_ASN1_SEQUENCE || !n.constructed {
		return sslX509NameEntry{}, false
	}
	parts, err := sslDERChildren(n.content)
	if err != nil || len(parts) != 2 || !sslIsUniversal(parts[0], sslV_ASN1_OBJECT) {
		return sslX509NameEntry{}, false
	}
	oid, oidDER, ok := sslD2iASN1Object(parts[0])
	if !ok {
		return sslX509NameEntry{}, false
	}
	value, ok := sslD2iASN1MString(parts[1], sslB_ASN1_PRINTABLE)
	if !ok {
		return sslX509NameEntry{}, false
	}
	return sslX509NameEntry{oid: oid, oidDER: oidDER, value: value}, true
}

// sslD2iX509NameEntrySet decodes the content of a SET OF X509_NAME_ENTRY
// (an RDN, or a nameRelativeToCRLIssuer), giving the entries the set
// index.
func sslD2iX509NameEntrySet(content []byte, set int) ([]sslX509NameEntry, bool) {
	items, err := sslDERChildren(content)
	if err != nil {
		return nil, false
	}
	entries := make([]sslX509NameEntry, 0, len(items))
	for _, it := range items {
		e, ok := sslD2iX509NameEntry(it)
		if !ok {
			return nil, false
		}
		e.set = set
		entries = append(entries, e)
	}
	return entries, true
}

// sslD2iX509Name is x509_name_ex_d2i: the Name, at most X509_NAME_MAX
// octets, is a SEQUENCE OF SET OF X509_NAME_ENTRY (the form of the
// SEQUENCE OF and SET OF is not checked, and an RDN may be empty), whose
// entries take the index of their RDN as set; its canonical encoding must
// be computable. It returns the entries and that encoding.
func sslD2iX509Name(n *sslDERNode) ([]sslX509NameEntry, []byte, bool) {
	if len(n.full) > sslX509NameMax || n.class != 0 || n.tag != sslV_ASN1_SEQUENCE {
		return nil, nil, false
	}
	rdns, err := sslDERChildren(n.content)
	if err != nil {
		return nil, nil, false
	}
	entries := []sslX509NameEntry{}
	for i, rdn := range rdns {
		if rdn.class != 0 || rdn.tag != sslV_ASN1_SET {
			return nil, nil, false
		}
		es, ok := sslD2iX509NameEntrySet(rdn.content, i)
		if !ok {
			return nil, nil, false
		}
		entries = append(entries, es...)
	}
	canon, ok := sslX509NameCanonEntries(entries)
	if !ok {
		return nil, nil, false
	}
	return entries, canon, true
}

// sslX509NameCanonEntries is x509_name_canon followed by i2d_name_canon:
// the canonical encoding of a name with these entries. Each run of
// entries with the same set is an RDN, encoded as a SET OF its entries
// with canonical values in DER order; the encodings of the RDNs follow one
// another with no SEQUENCE around them, and a name with no entries has
// the empty encoding.
func sslX509NameCanonEntries(entries []sslX509NameEntry) ([]byte, bool) {
	out := []byte{}
	var rdn [][]byte
	flush := func() {
		if rdn == nil {
			return
		}
		sort.SliceStable(rdn, func(i, j int) bool { return sslDERCmp(rdn[i], rdn[j]) < 0 })
		out = append(out, sslDERTLV(0, true, sslV_ASN1_SET, bytes.Join(rdn, nil))...)
		rdn = nil
	}
	set := -1
	for _, e := range entries {
		if e.set != set {
			flush()
			rdn = [][]byte{}
			set = e.set
		}
		value, err := sslASN1StringCanon(e.value)
		if err != nil {
			return nil, false
		}
		ent := append(sslDERTLV(0, false, sslV_ASN1_OBJECT, e.oidDER), sslI2dASN1String(value)...)
		rdn = append(rdn, sslDERTLV(0, true, sslV_ASN1_SEQUENCE, ent))
	}
	flush()
	return out, true
}

var errSSLName = errors.New("malformed X509_NAME")

// sslX509NameCanon is the canonical encoding of the Name whose DER is der,
// as d2i_X509_NAME leaves it.
func sslX509NameCanon(der []byte) ([]byte, error) {
	n, _, err := sslParseDER(der)
	if err != nil {
		return nil, errSSLName
	}
	_, canon, ok := sslD2iX509Name(n)
	if !ok {
		return nil, errSSLName
	}
	return canon, nil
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

// sslX509NameHashCanon is X509_NAME_hash_ex of a name with the canonical
// encoding: the first four bytes of its SHA-1, little-endian.
func sslX509NameHashCanon(canon []byte) uint32 {
	md := sha1.Sum(canon)
	return uint32(md[0]) | uint32(md[1])<<8 | uint32(md[2])<<16 | uint32(md[3])<<24
}

// sslX509NameHash is X509_NAME_hash_ex of the Name whose DER is der. ok is
// false where d2i_X509_NAME fails.
func sslX509NameHash(der []byte) (h uint32, ok bool) {
	canon, err := sslX509NameCanon(der)
	if err != nil {
		return 0, false
	}
	return sslX509NameHashCanon(canon), true
}
