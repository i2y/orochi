//go:build !orochi_nossl

// This file is a translation to Go, with changes, of parts of these files of
// OpenSSL 3.6:
//   crypto/asn1/tasn_dec.c
//   crypto/asn1/a_bitstr.c
//   crypto/asn1/a_int.c
//   crypto/asn1/a_object.c
//   crypto/asn1/a_type.c
//     Copyright The OpenSSL Project Authors
// Licensed under the Apache License 2.0; its text is in section 3.9 of
// THIRD_PARTY_NOTICES.md.

// The primitive types of OpenSSL 3.6's template decoder that the X509
// decoders of the verifier use (crypto/asn1/tasn_dec.c:
// asn1_d2i_ex_primitive, asn1_ex_c2i, asn1_collect and the MSTRING case of
// asn1_item_embed_d2i; crypto/asn1/a_bitstr.c: ossl_c2i_ASN1_BIT_STRING;
// crypto/asn1/a_int.c: ossl_c2i_ASN1_INTEGER, ASN1_INTEGER_get and
// ASN1_ENUMERATED_get; crypto/asn1/a_object.c: ossl_c2i_ASN1_OBJECT;
// crypto/asn1/a_type.c: ASN1_TYPE_cmp), working on the elements that
// sslParseDER reads.
//
// orochi: how this differs from OpenSSL:
//   - The indefinite length form is refused (sslParseDER), so a constructed
//     string is collected from definite length segments only.

package vm

// Universal tags and the types of ASN1_STRING and ASN1_TYPE
// (include/openssl/asn1.h.in) that are not in sslx509name.go.
const (
	sslV_ASN1_OTHER        = -3
	sslV_ASN1_EOC          = 0
	sslV_ASN1_BOOLEAN      = 1
	sslV_ASN1_INTEGER      = 2
	sslV_ASN1_BIT_STRING   = 3
	sslV_ASN1_OCTET_STRING = 4
	sslV_ASN1_NULL         = 5
	sslV_ASN1_OBJECT       = 6
	sslV_ASN1_ENUMERATED   = 10
	sslV_ASN1_ISO64STRING  = 26

	sslASN1StringFlagBitsLeft = 0x08 // ASN1_STRING_FLAG_BITS_LEFT
	sslASN1MaxStringNest      = 5    // ASN1_MAX_STRING_NEST
)

// The B_ASN1_* bits of the MSTRING masks.
const (
	sslB_ASN1_NUMERICSTRING   = 0x0001
	sslB_ASN1_PRINTABLESTRING = 0x0002
	sslB_ASN1_T61STRING       = 0x0004
	sslB_ASN1_VIDEOTEXSTRING  = 0x0008
	sslB_ASN1_IA5STRING       = 0x0010
	sslB_ASN1_GRAPHICSTRING   = 0x0020
	sslB_ASN1_ISO64STRING     = 0x0040
	sslB_ASN1_VISIBLESTRING   = 0x0040
	sslB_ASN1_GENERALSTRING   = 0x0080
	sslB_ASN1_UNIVERSALSTRING = 0x0100
	sslB_ASN1_OCTET_STRING    = 0x0200
	sslB_ASN1_BIT_STRING      = 0x0400
	sslB_ASN1_BMPSTRING       = 0x0800
	sslB_ASN1_UNKNOWN         = 0x1000
	sslB_ASN1_UTF8STRING      = 0x2000
	sslB_ASN1_UTCTIME         = 0x4000
	sslB_ASN1_GENERALIZEDTIME = 0x8000
	sslB_ASN1_SEQUENCE        = 0x10000

	// ASN1_PRINTABLE, the value of an X509_NAME_ENTRY
	sslB_ASN1_PRINTABLE = sslB_ASN1_NUMERICSTRING | sslB_ASN1_PRINTABLESTRING |
		sslB_ASN1_T61STRING | sslB_ASN1_IA5STRING | sslB_ASN1_BIT_STRING |
		sslB_ASN1_UNIVERSALSTRING | sslB_ASN1_BMPSTRING | sslB_ASN1_UTF8STRING |
		sslB_ASN1_SEQUENCE | sslB_ASN1_UNKNOWN
	// DIRECTORYSTRING
	sslB_ASN1_DIRECTORYSTRING = sslB_ASN1_PRINTABLESTRING | sslB_ASN1_TELETEXSTRING |
		sslB_ASN1_BMPSTRING | sslB_ASN1_UNIVERSALSTRING | sslB_ASN1_UTF8STRING
	// DISPLAYTEXT
	sslB_ASN1_DISPLAYTEXT = sslB_ASN1_IA5STRING | sslB_ASN1_VISIBLESTRING |
		sslB_ASN1_BMPSTRING | sslB_ASN1_UTF8STRING
	// ASN1_TIME
	sslB_ASN1_TIME = sslB_ASN1_UTCTIME | sslB_ASN1_GENERALIZEDTIME

	sslB_ASN1_TELETEXSTRING = sslB_ASN1_T61STRING
)

// sslASN1String is an ASN1_STRING: its type (the universal tag, with
// V_ASN1_NEG for a negative INTEGER or ENUMERATED), its octets and its
// flags (ASN1_STRING_FLAG_BITS_LEFT and the number of unused bits for a
// decoded BIT STRING).
type sslASN1String struct {
	typ   int
	data  []byte
	flags int
}

// tag2bit of crypto/asn1/tasn_dec.c.
var sslASN1Tag2BitTable = [32]uint32{
	/* tags  0 -  3 */
	0, 0, 0, sslB_ASN1_BIT_STRING,
	/* tags  4- 7 */
	sslB_ASN1_OCTET_STRING, 0, 0, sslB_ASN1_UNKNOWN,
	/* tags  8-11 */
	sslB_ASN1_UNKNOWN, sslB_ASN1_UNKNOWN, 0, sslB_ASN1_UNKNOWN,
	/* tags 12-15 */
	sslB_ASN1_UTF8STRING, sslB_ASN1_UNKNOWN, sslB_ASN1_UNKNOWN, sslB_ASN1_UNKNOWN,
	/* tags 16-19 */
	sslB_ASN1_SEQUENCE, 0, sslB_ASN1_NUMERICSTRING, sslB_ASN1_PRINTABLESTRING,
	/* tags 20-22 */
	sslB_ASN1_T61STRING, sslB_ASN1_VIDEOTEXSTRING, sslB_ASN1_IA5STRING,
	/* tags 23-24 */
	sslB_ASN1_UTCTIME, sslB_ASN1_GENERALIZEDTIME,
	/* tags 25-27 */
	sslB_ASN1_GRAPHICSTRING, sslB_ASN1_ISO64STRING, sslB_ASN1_GENERALSTRING,
	/* tags 28-31 */
	sslB_ASN1_UNIVERSALSTRING, sslB_ASN1_UNKNOWN, sslB_ASN1_BMPSTRING, sslB_ASN1_UNKNOWN,
}

// sslASN1Tag2Bit is ASN1_tag2bit.
func sslASN1Tag2Bit(tag int) uint32 {
	if tag < 0 || tag > 30 {
		return 0
	}
	return sslASN1Tag2BitTable[tag]
}

// sslASN1Collect is asn1_collect with no tag to check and the definite
// length form: the content octets of the segments of a constructed
// string, in order. The segments may have any tag and class; a constructed
// segment is collected in turn, to ASN1_MAX_STRING_NEST levels.
func sslASN1Collect(content []byte, depth int) ([]byte, bool) {
	out := []byte{}
	for len(content) > 0 {
		/* Check for EOC */
		if len(content) >= 2 && content[0] == 0 && content[1] == 0 {
			/* EOC is illegal outside indefinite length constructed form */
			return nil, false // ASN1_R_UNEXPECTED_EOC
		}
		seg, rest, err := sslParseDER(content)
		if err != nil {
			return nil, false
		}
		if seg.constructed {
			if depth >= sslASN1MaxStringNest {
				return nil, false // ASN1_R_NESTED_ASN1_STRING
			}
			inner, ok := sslASN1Collect(seg.content, depth+1)
			if !ok {
				return nil, false
			}
			out = append(out, inner...)
		} else {
			out = append(out, seg.content...)
		}
		content = rest
	}
	return out, true
}

// sslD2iASN1Primitive is asn1_d2i_ex_primitive and asn1_ex_c2i for an
// element whose tag the caller has matched (its universal tag, or an
// IMPLICIT one), decoded as the universal type utype, or for
// sslV_ASN1_OTHER the value of an ANY of another class. SEQUENCE, SET and
// OTHER are kept whole, as their encoding (a SEQUENCE or SET must be
// constructed); NULL, BOOLEAN, OBJECT, INTEGER and ENUMERATED must be
// primitive; any other type may be a constructed string, whose segments
// are collected. Then the content must be what the type takes: an OBJECT
// is checked by ossl_c2i_ASN1_OBJECT, a NULL is empty, a BOOLEAN one
// octet, a BIT STRING goes through ossl_c2i_ASN1_BIT_STRING, an INTEGER or
// ENUMERATED through ossl_c2i_ASN1_INTEGER (data is then the magnitude
// and typ has V_ASN1_NEG for a negative value), and a BMPString,
// UniversalString, GeneralizedTime or UTCTime must have a length its type
// allows.
func sslD2iASN1Primitive(n *sslDERNode, utype int) (sslASN1String, bool) {
	/* SEQUENCE, SET and "OTHER" are left in encoded form */
	if utype == sslV_ASN1_SEQUENCE || utype == sslV_ASN1_SET || utype == sslV_ASN1_OTHER {
		/* SEQUENCE and SET must be constructed */
		if utype != sslV_ASN1_OTHER && !n.constructed {
			return sslASN1String{}, false // ASN1_R_TYPE_NOT_CONSTRUCTED
		}
		return sslASN1String{typ: utype, data: n.full}, true
	}
	cont := n.content
	if n.constructed {
		switch utype {
		case sslV_ASN1_NULL, sslV_ASN1_BOOLEAN, sslV_ASN1_OBJECT, sslV_ASN1_INTEGER, sslV_ASN1_ENUMERATED:
			return sslASN1String{}, false // ASN1_R_TYPE_NOT_PRIMITIVE
		}
		var ok bool
		if cont, ok = sslASN1Collect(n.content, 0); !ok {
			return sslASN1String{}, false
		}
	}
	return sslASN1ExC2i(cont, utype)
}

// sslASN1ExC2i is asn1_ex_c2i for the content octets of a value of type
// utype.
func sslASN1ExC2i(cont []byte, utype int) (sslASN1String, bool) {
	switch utype {
	case sslV_ASN1_OBJECT:
		if _, err := sslDecodeOID(cont); err != nil {
			return sslASN1String{}, false
		}
	case sslV_ASN1_NULL:
		if len(cont) != 0 {
			return sslASN1String{}, false // ASN1_R_NULL_IS_WRONG_LENGTH
		}
	case sslV_ASN1_BOOLEAN:
		if len(cont) != 1 {
			return sslASN1String{}, false // ASN1_R_BOOLEAN_IS_WRONG_LENGTH
		}
	case sslV_ASN1_BIT_STRING:
		return sslC2iASN1BitString(cont)
	case sslV_ASN1_INTEGER, sslV_ASN1_ENUMERATED:
		v, ok := sslC2iASN1Integer(cont)
		if !ok {
			return sslASN1String{}, false
		}
		/* Fixup type to match the expected form */
		return sslASN1String{typ: utype | v.typ&sslV_ASN1_NEG, data: v.mag}, true
	default:
		if utype == sslV_ASN1_BMPSTRING && len(cont)&1 != 0 {
			return sslASN1String{}, false // ASN1_R_BMPSTRING_IS_WRONG_LENGTH
		}
		if utype == sslV_ASN1_UNIVERSALSTRING && len(cont)&3 != 0 {
			return sslASN1String{}, false // ASN1_R_UNIVERSALSTRING_IS_WRONG_LENGTH
		}
		if utype == sslV_ASN1_GENERALIZEDTIME && len(cont) < 15 {
			return sslASN1String{}, false // ASN1_R_GENERALIZEDTIME_IS_TOO_SHORT
		}
		if utype == sslV_ASN1_UTCTIME && len(cont) < 13 {
			return sslASN1String{}, false // ASN1_R_UTCTIME_IS_TOO_SHORT
		}
	}
	return sslASN1String{typ: utype, data: cont}, true
}

// sslC2iASN1BitString is ossl_c2i_ASN1_BIT_STRING: the first octet is the
// number of unused bits, at most 7, kept in the flags; the unused bits of
// the last data octet are cleared.
func sslC2iASN1BitString(cont []byte) (sslASN1String, bool) {
	if len(cont) < 1 {
		return sslASN1String{}, false // ASN1_R_STRING_TOO_SHORT
	}
	i := int(cont[0])
	if i > 7 {
		return sslASN1String{}, false // ASN1_R_INVALID_BIT_STRING_BITS_LEFT
	}
	data := append([]byte{}, cont[1:]...)
	if len(data) > 0 {
		data[len(data)-1] &= byte(0xff << i)
	}
	return sslASN1String{typ: sslV_ASN1_BIT_STRING, data: data, flags: sslASN1StringFlagBitsLeft | i}, true
}

// sslD2iASN1MString is the MSTRING case of asn1_item_embed_d2i: an element
// of one of the universal types of the B_ASN1_* mask, decoded as that
// type.
func sslD2iASN1MString(n *sslDERNode, mask uint32) (sslASN1String, bool) {
	/* Must be UNIVERSAL class */
	if n.class != 0 {
		return sslASN1String{}, false // ASN1_R_MSTRING_NOT_UNIVERSAL
	}
	/* Check tag matches bit map */
	if sslASN1Tag2Bit(n.tag)&mask == 0 {
		return sslASN1String{}, false // ASN1_R_MSTRING_WRONG_TAG
	}
	return sslD2iASN1Primitive(n, n.tag)
}

// sslD2iASN1Object decodes an OBJECT IDENTIFIER element (tag matched by
// the caller): its text and content octets.
func sslD2iASN1Object(n *sslDERNode) (string, []byte, bool) {
	if n.constructed {
		return "", nil, false // ASN1_R_TYPE_NOT_PRIMITIVE
	}
	s, err := sslDecodeOID(n.content)
	if err != nil {
		return "", nil, false
	}
	return s, n.content, true
}

// sslIsUniversal reports whether the element has the universal tag.
func sslIsUniversal(n *sslDERNode, tag int) bool {
	return n.class == 0 && n.tag == tag
}

// sslD2iASN1Integer decodes an element of the universal type INTEGER or
// ENUMERATED (tag matched by the caller).
func sslD2iASN1Integer(n *sslDERNode, utype int) (sslASN1Integer, bool) {
	s, ok := sslD2iASN1Primitive(n, utype)
	if !ok {
		return sslASN1Integer{}, false
	}
	return sslASN1Integer{typ: s.typ, mag: s.data}, true
}

// sslASN1Type is an ASN1_TYPE, the value of an ANY: typ is its type, the
// universal tag of the element or sslV_ASN1_OTHER for another class, and
// value what asn1_ex_c2i made of it (the octet of a BOOLEAN, the content
// octets of an OBJECT, nothing for NULL, an ASN1_STRING otherwise).
type sslASN1Type struct {
	typ   int
	value sslASN1String
}

// sslD2iASN1Any decodes the element as an ANY (asn1_d2i_ex_primitive with
// V_ASN1_ANY).
func sslD2iASN1Any(n *sslDERNode) (*sslASN1Type, bool) {
	/* If type is ANY need to figure out type from tag */
	utype := n.tag
	if n.class != 0 {
		utype = sslV_ASN1_OTHER
	}
	s, ok := sslD2iASN1Primitive(n, utype)
	if !ok {
		return nil, false
	}
	return &sslASN1Type{typ: utype, value: s}, true
}

// sslASN1TypeCmp is ASN1_TYPE_cmp.
func sslASN1TypeCmp(a, b *sslASN1Type) int {
	if a == nil || b == nil || a.typ != b.typ {
		return -1
	}
	switch a.typ {
	case sslV_ASN1_OBJECT:
		return sslOBJCmp(a.value.data, b.value.data)
	case sslV_ASN1_BOOLEAN:
		return int(a.value.data[0]) - int(b.value.data[0])
	case sslV_ASN1_NULL:
		return 0 /* They do not have content. */
	}
	return sslASN1StringCmp(a.value.typ, a.value.data, b.value.typ, b.value.data)
}

// sslASN1GetInt64 is asn1_get_int64: the value of a magnitude and sign,
// ok false where it does not fit in an int64_t.
func sslASN1GetInt64(b []byte, neg bool) (int64, bool) {
	if len(b) > 8 {
		return 0, false // ASN1_R_TOO_LARGE
	}
	var r uint64
	for _, c := range b {
		r = r<<8 | uint64(c)
	}
	if neg {
		if r <= 1<<63-1 {
			return -int64(r), true
		}
		if r == 1<<63 {
			return -1 << 63, true
		}
		return 0, false // ASN1_R_TOO_SMALL
	}
	if r <= 1<<63-1 {
		return int64(r), true
	}
	return 0, false // ASN1_R_TOO_LARGE
}

// sslLongInRange reports whether r is within LONG_MIN and LONG_MAX.
func sslLongInRange(r int64) bool {
	if sslSizeofLong == 4 {
		return r >= -1<<31 && r <= 1<<31-1
	}
	return true
}

// sslASN1IntegerGet is ASN1_INTEGER_get: the value as a long, -1 when it
// is not an INTEGER or does not fit.
func sslASN1IntegerGet(a sslASN1Integer) int64 {
	if a.typ&^sslV_ASN1_NEG != sslV_ASN1_INTEGER {
		return -1 // ASN1_R_WRONG_INTEGER_TYPE
	}
	r, ok := sslASN1GetInt64(a.mag, a.typ&sslV_ASN1_NEG != 0)
	if !ok || !sslLongInRange(r) {
		return -1
	}
	return r
}

// sslASN1EnumeratedGet is ASN1_ENUMERATED_get: the value as a long, -1
// when it is not an ENUMERATED or does not fit, and 0xffffffffL when it
// has more octets than a long.
func sslASN1EnumeratedGet(a sslASN1Integer) int64 {
	if a.typ&^sslV_ASN1_NEG != sslV_ASN1_ENUMERATED {
		return -1
	}
	if len(a.mag) > sslSizeofLong {
		if sslSizeofLong == 4 {
			return -1 // 0xffffffffL as a 32-bit long
		}
		return 0xffffffff
	}
	r, ok := sslASN1GetInt64(a.mag, a.typ&sslV_ASN1_NEG != 0)
	if !ok || !sslLongInRange(r) {
		return -1
	}
	return r
}
