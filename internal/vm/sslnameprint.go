//go:build !orochi_nossl

// This file is a translation to Go, with changes, of parts of these files of
// OpenSSL 3.6:
//   crypto/asn1/a_strex.c
//   crypto/asn1/a_utf8.c
//   crypto/asn1/charmap.h
//     Copyright The OpenSSL Project Authors
// Licensed under the Apache License 2.0; its text is in section 3.9 of
// THIRD_PARTY_NOTICES.md.

// X509_NAME_print_ex with XN_FLAG_RFC2253, with which the repr of an
// _ssl.Certificate prints its subject (Modules/_ssl/cert.c).

package vm

import (
	"fmt"
	"strings"
)

// The escape flags of ASN1_STRFLGS_RFC2253 (include/openssl/asn1.h), and
// the character types of crypto/asn1/charmap.h that share their bits.
const (
	sslASN1StrflgsEsc2253 = 0x1
	sslASN1StrflgsEscCtrl = 0x2
	sslASN1StrflgsEscMSB  = 0x4
	sslASN1StrflgsEsc2254 = 0x400

	sslCharTypeFirstEsc2253 = 0x20
	sslCharTypeLastEsc2253  = 0x40

	// sslCharTypeBSEsc is CHARTYPE_BS_ESC of crypto/asn1/a_strex.c.
	sslCharTypeBSEsc = sslASN1StrflgsEsc2253 | sslCharTypeFirstEsc2253 | sslCharTypeLastEsc2253

	// sslASN1EscRFC2253 is ASN1_STRFLGS_RFC2253 & ESC_FLAGS, the escape
	// flags do_print_ex passes to do_buf.
	sslASN1EscRFC2253 = sslASN1StrflgsEsc2253 | sslASN1StrflgsEscCtrl | sslASN1StrflgsEscMSB
)

// sslCharType is char_type of crypto/asn1/charmap.h without the bits of
// CHARTYPE_HOST_*, which no escape flag shares.
var sslCharType = [128]uint16{
	1026, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2,
	2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2, 2,
	120, 0, 1, 40, 0, 0, 0, 16, 1040, 1040, 1024, 25, 25, 16, 16, 16,
	16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 9, 9, 16, 9, 16,
	0, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16,
	16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 0, 1025, 0, 0, 0,
	0, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16,
	16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 16, 0, 0, 0, 0, 2,
}

// sslX509NamePrintRFC2253 is X509_NAME_print_ex(out, name, 0,
// XN_FLAG_RFC2253), do_name_ex of crypto/asn1/a_strex.c, for the entries
// of a name as d2i_X509_NAME decodes it: the entries last to first
// (XN_FLAG_DN_REV), ',' between RDNs and '+' between the entries of one
// (XN_FLAG_SEP_COMMA_PLUS), each the short name of its object
// (XN_FLAG_FN_SN), '=' and its value as do_print_ex prints it with
// ASN1_STRFLGS_RFC2253. An object OpenSSL has no NID for is named as
// OBJ_obj2txt writes it into an 80-byte buffer, and its value is dumped
// (XN_FLAG_DUMP_UNKNOWN_FIELDS). A name with no entries prints nothing.
func sslX509NamePrintRFC2253(entries []sslX509NameEntry) string {
	var b strings.Builder
	prev := -1
	for i := len(entries) - 1; i >= 0; i-- {
		ent := entries[i]
		if prev != -1 {
			if prev == ent.set {
				b.WriteByte('+')
			} else {
				b.WriteByte(',')
			}
		}
		prev = ent.set
		info, known := sslOIDIndexes().byOID[ent.oid]
		if known {
			b.WriteString(info.shortName)
		} else {
			b.WriteString(sslOBJObj2txt80(ent.oid, ent.oidDER))
		}
		b.WriteByte('=')
		sslASN1PrintRFC2253(&b, ent.value, !known)
	}
	return b.String()
}

// sslOBJObj2txt80 is what OBJ_obj2txt(buf, 80, obj, 1) leaves in buf for
// an object with the text oid and the content octets der: its numeric
// form cut to 79 characters, nothing for more than 586 octets.
func sslOBJObj2txt80(oid string, der []byte) string {
	if len(der) > 586 {
		return ""
	}
	if len(oid) > 79 {
		return oid[:79]
	}
	return oid
}

// sslASN1PrintRFC2253 is do_print_ex with ASN1_STRFLGS_RFC2253, and with
// ASN1_STRFLGS_DUMP_ALL when dumpAll is set. Such a string, or one of a
// type with no character width (tag2nbyte), is dumped as '#' and the hex
// of its DER encoding (ASN1_STRFLGS_DUMP_UNKNOWN, ASN1_STRFLGS_DUMP_DER).
// Otherwise do_buf writes each character as UTF-8
// (ASN1_STRFLGS_UTF8_CONVERT, which reads a UTF8String octet by octet),
// each octet escaped by do_esc_char.
func sslASN1PrintRFC2253(b *strings.Builder, str sslASN1String, dumpAll bool) {
	width := -1
	if !dumpAll && str.typ > 0 && str.typ < 31 {
		width = sslASN1Tag2Nbyte(str.typ)
	}
	if width == -1 {
		fmt.Fprintf(b, "#%X", sslI2dASN1String(str))
		return
	}
	conv := width != 0
	if width == 0 {
		width = 1
	}
	// d2i_X509_NAME has converted every BMPString and UniversalString of
	// the name to UTF-8 (x509_name_canon), so they hold whole and valid
	// characters, and do_buf's checks of their length do not fail.
	buf := str.data
	for p := 0; p+width <= len(buf); {
		var c uint32
		for _, o := range buf[p : p+width] {
			c = c<<8 | uint32(o)
		}
		orflags := 0
		if p == 0 {
			orflags = sslCharTypeFirstEsc2253
		}
		p += width
		if p == len(buf) {
			orflags = sslCharTypeLastEsc2253
		}
		if !conv {
			sslASN1EscCharRFC2253(b, byte(c), orflags)
			continue
		}
		for _, o := range sslUTF8Putc(c) {
			sslASN1EscCharRFC2253(b, o, orflags)
		}
	}
}

// sslUTF8Putc is UTF8_putc of crypto/asn1/a_utf8.c: no octets for a
// surrogate or a value past Unicode.
func sslUTF8Putc(c uint32) []byte {
	switch {
	case c < 0x80:
		return []byte{byte(c)}
	case c < 0x800:
		return []byte{byte(c>>6&0x1f | 0xc0), byte(c&0x3f | 0x80)}
	case c < 0x10000:
		if c >= 0xd800 && c < 0xe000 {
			return nil
		}
		return []byte{byte(c>>12&0xf | 0xe0), byte(c>>6&0x3f | 0x80), byte(c&0x3f | 0x80)}
	case c < 0x110000:
		return []byte{byte(c>>18&0x07 | 0xf0), byte(c>>12&0x3f | 0x80), byte(c>>6&0x3f | 0x80), byte(c&0x3f | 0x80)}
	}
	return nil
}

// sslASN1EscCharRFC2253 is do_esc_char of an octet with the escape flags of
// ASN1_STRFLGS_RFC2253 and orflags, the first or the last character's
// type: a backslash before a character RFC 2253 escapes there, '\' and
// two hex digits for a control character or an octet past 0x7f.
// ASN1_STRFLGS_ESC_QUOTE is not among the flags, so no value is quoted.
func sslASN1EscCharRFC2253(b *strings.Builder, ch byte, orflags int) {
	flags := sslASN1EscRFC2253 | orflags
	var chflgs int
	if ch > 0x7f {
		chflgs = flags & sslASN1StrflgsEscMSB
	} else {
		chflgs = int(sslCharType[ch]) & flags
	}
	switch {
	case chflgs&sslCharTypeBSEsc != 0:
		b.WriteByte('\\')
		b.WriteByte(ch)
	case chflgs&(sslASN1StrflgsEscCtrl|sslASN1StrflgsEscMSB|sslASN1StrflgsEsc2254) != 0:
		fmt.Fprintf(b, "\\%02X", ch)
	case ch == '\\':
		// With any escaping, the escape character itself.
		b.WriteString(`\\`)
	default:
		b.WriteByte(ch)
	}
}
