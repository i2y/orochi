//go:build !orochi_nossl

package vm

// A port of OpenSSL 3.6's host name and IP address matching
// (crypto/x509/v3_utl.c: X509_check_host, X509_check_ip, do_x509_check,
// do_check_string, equal_nocase, equal_case, equal_wildcard, valid_star,
// wildcard_match, skip_prefix, a2i_IPADDRESS, ipv4_from_asc, ipv6_from_asc and
// its helpers), so that _ssl's check_hostname accepts and rejects exactly the
// names that OpenSSL does. Go's own x509.Certificate.VerifyHostname is not
// used: it differs from OpenSSL for wildcards, case, trailing dots, the
// subject CN and the X509_CHECK_FLAG_* flags.
//
// The C code works on (pointer, length) pairs; here those are byte slices.
// NUL bytes are ordinary bytes in a Go string, and the places where OpenSSL's
// C strings stop at a NUL (strlen, strchr, OPENSSL_strndup) are kept.

import (
	"bytes"
	"crypto/x509"
	"encoding/asn1"
	"strings"
)

// include/openssl/x509v3.h.in
const (
	x509CheckFlagAlwaysCheckSubject    = 0x1
	x509CheckFlagNoWildcards           = 0x2
	x509CheckFlagNoPartialWildcards    = 0x4
	x509CheckFlagMultiLabelWildcards   = 0x8
	x509CheckFlagSingleLabelSubdomains = 0x10
	x509CheckFlagNeverCheckSubject     = 0x20

	// "This flag is internal-only", see do_x509_check.
	_x509CheckFlagDotSubdomains = 0x8000
)

// GENERAL_NAME types (include/openssl/x509v3.h.in), also the context tag
// numbers of the GeneralName CHOICE.
const (
	genOtherName = 0
	genEmail     = 1
	genDNS       = 2
	genX400      = 3
	genDirName   = 4
	genEDIParty  = 5
	genURI       = 6
	genIPAdd     = 7
	genRID       = 8
)

// ASN.1 universal tags that OpenSSL's ASN1_STRING.type holds.
const (
	vASN1OctetString    = 4
	vASN1UTF8String     = 12
	vASN1NumericString  = 18
	vASN1PrintableStr   = 19
	vASN1T61String      = 20
	vASN1IA5String      = 22
	vASN1UTCTime        = 23
	vASN1GeneralizedTim = 24
	vASN1ISO64String    = 26
	vASN1UniversalStr   = 28
	vASN1BMPString      = 30
)

// sslASN1String is the part of OpenSSL's ASN1_STRING that the host check
// uses: the type tag and the content octets.
type sslASN1String struct {
	typ  int
	data []byte
}

// equal_fn
type sslEqualFn func(pattern, subject []byte, flags uint32) int

// Skip pattern prefix to match "wildcard" subject
func sslSkipPrefix(p *[]byte, subjectLen int, flags uint32) {
	pattern := *p

	// If subject starts with a leading '.' followed by more octets, and
	// pattern is longer, compare just an equal-length suffix with the
	// full subject (starting at the '.'), provided the prefix contains
	// no NULs.
	if flags&_x509CheckFlagDotSubdomains == 0 {
		return
	}

	for len(pattern) > subjectLen && pattern[0] != 0 {
		if flags&x509CheckFlagSingleLabelSubdomains != 0 && pattern[0] == '.' {
			break
		}
		pattern = pattern[1:]
	}

	// Skip if entire prefix acceptable
	if len(pattern) == subjectLen {
		*p = pattern
	}
}

// Compare while ASCII ignoring case.
func sslEqualNocase(pattern, subject []byte, flags uint32) int {
	sslSkipPrefix(&pattern, len(subject), flags)
	if len(pattern) != len(subject) {
		return 0
	}
	for i := range pattern {
		l := pattern[i]
		r := subject[i]

		// The pattern must not contain NUL characters.
		if l == 0 {
			return 0
		}
		if l != r {
			if 'A' <= l && l <= 'Z' {
				l = (l - 'A') + 'a'
			}
			if 'A' <= r && r <= 'Z' {
				r = (r - 'A') + 'a'
			}
			if l != r {
				return 0
			}
		}
	}
	return 1
}

// Compare using memcmp.
func sslEqualCase(pattern, subject []byte, flags uint32) int {
	sslSkipPrefix(&pattern, len(subject), flags)
	if len(pattern) != len(subject) {
		return 0
	}
	if !bytes.Equal(pattern, subject) {
		return 0
	}
	return 1
}

// HAS_CASE_PREFIX(s, "xn--"): OPENSSL_strncasecmp(s, "xn--", 4) == 0.
func sslHasXNPrefix(s []byte) bool {
	const prefix = "xn--"
	if len(s) < len(prefix) {
		return false
	}
	for i := 0; i < len(prefix); i++ {
		c := s[i]
		if 'A' <= c && c <= 'Z' {
			c = (c - 'A') + 'a'
		}
		if c != prefix[i] {
			return false
		}
	}
	return true
}

// Compare the prefix and suffix with the subject, and check that the
// characters in-between are valid.
func sslWildcardMatch(prefix, suffix, subject []byte, flags uint32) int {
	allowMulti := false
	allowIDNA := false

	prefixLen, suffixLen, subjectLen := len(prefix), len(suffix), len(subject)
	if subjectLen < prefixLen+suffixLen {
		return 0
	}
	if sslEqualNocase(prefix, subject[:prefixLen], flags) == 0 {
		return 0
	}
	wildcardStart := prefixLen
	wildcardEnd := subjectLen - suffixLen
	if sslEqualNocase(subject[wildcardEnd:], suffix, flags) == 0 {
		return 0
	}
	// If the wildcard makes up the entire first label, it must match at
	// least one character.
	if prefixLen == 0 && suffix[0] == '.' {
		if wildcardStart == wildcardEnd {
			return 0
		}
		allowIDNA = true
		if flags&x509CheckFlagMultiLabelWildcards != 0 {
			allowMulti = true
		}
	}
	// IDNA labels cannot match partial wildcards
	if !allowIDNA && subjectLen >= 4 && sslHasXNPrefix(subject) {
		return 0
	}
	// The wildcard may match a literal '*'
	if wildcardEnd == wildcardStart+1 && subject[wildcardStart] == '*' {
		return 1
	}
	// Check that the part matched by the wildcard contains only
	// permitted characters and only matches a single label unless
	// allow_multi is set.
	for _, c := range subject[wildcardStart:wildcardEnd] {
		if !(('0' <= c && c <= '9') || ('A' <= c && c <= 'Z') || ('a' <= c && c <= 'z') || c == '-' || (allowMulti && c == '.')) {
			return 0
		}
	}
	return 1
}

const (
	sslLabelStart  = 1 << 0
	sslLabelEnd    = 1 << 1
	sslLabelHyphen = 1 << 2
	sslLabelIDNA   = 1 << 3
)

// valid_star returns the index of the legal wildcard in p, or -1 where the C
// code returns NULL (an invalid pattern, or one without a wildcard).
func sslValidStar(p []byte, flags uint32) int {
	star := -1
	state := sslLabelStart
	dots := 0

	for i := 0; i < len(p); i++ {
		// Locate first and only legal wildcard, either at the start
		// or end of a non-IDNA first and not final label.
		if p[i] == '*' {
			atstart := state&sslLabelStart != 0
			atend := i == len(p)-1 || p[i+1] == '.'
			// At most one wildcard per pattern.
			// No wildcards in IDNA labels.
			// No wildcards after the first label.
			if star != -1 || state&sslLabelIDNA != 0 || dots != 0 {
				return -1
			}
			// Only full-label '*.example.com' wildcards?
			if flags&x509CheckFlagNoPartialWildcards != 0 && (!atstart || !atend) {
				return -1
			}
			// No 'foo*bar' wildcards
			if !atstart && !atend {
				return -1
			}
			star = i
			state &^= sslLabelStart
		} else if ('a' <= p[i] && p[i] <= 'z') || ('A' <= p[i] && p[i] <= 'Z') || ('0' <= p[i] && p[i] <= '9') {
			if state&sslLabelStart != 0 && len(p)-i >= 4 && sslHasXNPrefix(p[i:]) {
				state |= sslLabelIDNA
			}
			state &^= sslLabelHyphen | sslLabelStart
		} else if p[i] == '.' {
			if state&(sslLabelHyphen|sslLabelStart) != 0 {
				return -1
			}
			state = sslLabelStart
			dots++
		} else if p[i] == '-' {
			// no domain/subdomain starts with '-'
			if state&sslLabelStart != 0 {
				return -1
			}
			state |= sslLabelHyphen
		} else {
			return -1
		}
	}

	// The final label must not end in a hyphen or ".", and
	// there must be at least two dots after the star.
	if state&(sslLabelStart|sslLabelHyphen) != 0 || dots < 2 {
		return -1
	}
	return star
}

// Compare using wildcards.
func sslEqualWildcard(pattern, subject []byte, flags uint32) int {
	star := -1

	// Subject names starting with '.' can only match a wildcard pattern
	// via a subject sub-domain pattern suffix match.
	if !(len(subject) > 1 && subject[0] == '.') {
		star = sslValidStar(pattern, flags)
	}
	if star == -1 {
		return sslEqualNocase(pattern, subject, flags)
	}
	return sslWildcardMatch(pattern[:star], pattern[star+1:], subject, flags)
}

// ASN1_STRING_to_UTF8: converts a string of any of the ASN.1 string types to
// UTF-8. ok is false where OpenSSL returns a negative length.
func sslASN1StringToUTF8(in *sslASN1String) ([]byte, bool) {
	switch in.typ {
	case vASN1UTF8String:
		// If string is already UTF8 just copy across
		return append([]byte(nil), in.data...), true
	case vASN1NumericString, vASN1PrintableStr, vASN1T61String, vASN1IA5String,
		vASN1UTCTime, vASN1GeneralizedTim, vASN1ISO64String:
		// One octet per character (MBSTRING_ASC): ISO 8859-1 to UTF-8.
		out := make([]byte, 0, len(in.data))
		for _, c := range in.data {
			if c < 0x80 {
				out = append(out, c)
			} else {
				out = append(out, 0xc0|c>>6, 0x80|c&0x3f)
			}
		}
		return out, true
	case vASN1BMPString:
		// Two octets per character (MBSTRING_BMP); surrogates are not
		// characters of a BMPString.
		if len(in.data)&1 != 0 {
			return nil, false
		}
		var out []byte
		for i := 0; i < len(in.data); i += 2 {
			c := rune(in.data[i])<<8 | rune(in.data[i+1])
			if c >= 0xd800 && c <= 0xdfff {
				return nil, false
			}
			out = appendRuneUTF8(out, c)
		}
		return out, true
	case vASN1UniversalStr:
		// Four octets per character (MBSTRING_UNIV).
		if len(in.data)&3 != 0 {
			return nil, false
		}
		var out []byte
		for i := 0; i < len(in.data); i += 4 {
			c := uint32(in.data[i])<<24 | uint32(in.data[i+1])<<16 | uint32(in.data[i+2])<<8 | uint32(in.data[i+3])
			if c > 0x10ffff || (c >= 0xd800 && c <= 0xdfff) {
				return nil, false
			}
			out = appendRuneUTF8(out, rune(c))
		}
		return out, true
	}
	return nil, false
}

func appendRuneUTF8(out []byte, c rune) []byte {
	return append(out, string(c)...)
}

// OPENSSL_strndup: copies at most n bytes, stopping at a NUL.
func sslStrndup(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return string(b)
}

// Compare an ASN1_STRING to a supplied string. If they match return 1. If
// cmp_type > 0 only compare if string matches the type, otherwise convert it
// to UTF8. A negative result is an error. peername, if not nil, receives the
// matched name.
func sslDoCheckString(a *sslASN1String, cmpType int, equal sslEqualFn, flags uint32, b []byte, peername *string) int {
	rv := 0

	if len(a.data) == 0 {
		return 0
	}
	if cmpType > 0 {
		if cmpType != a.typ {
			return 0
		}
		if cmpType == vASN1IA5String {
			rv = equal(a.data, b, flags)
		} else if len(a.data) == len(b) && bytes.Equal(a.data, b) {
			rv = 1
		}
		if rv > 0 && peername != nil {
			*peername = sslStrndup(a.data)
		}
	} else {
		astr, ok := sslASN1StringToUTF8(a)
		if !ok {
			// -1 could be an internal malloc failure or a decoding error from
			// malformed input; we can't distinguish.
			return -1
		}
		rv = equal(astr, b, flags)
		if rv > 0 && peername != nil {
			*peername = sslStrndup(astr)
		}
	}
	return rv
}

// sslGeneralName is a GENERAL_NAME, as far as do_x509_check reads one: its
// type and, for the types it looks at, the string payload.
type sslGeneralName struct {
	typ int
	str sslASN1String
}

// sslGetSubjectAltNames is X509_get_ext_d2i(x, NID_subject_alt_name, ...) for
// the parts do_x509_check uses: the entries of the subjectAltName extension
// in their original order and with their types. ok is false where OpenSSL
// returns NULL (no such extension, more than one, or one that does not
// decode). Go's x509 parser keeps the DER of every extension in
// Certificate.Extensions, so the raw SEQUENCE OF GeneralName is walked here;
// dNSName and rfc822Name are IA5String and iPAddress an OCTET STRING.
func sslGetSubjectAltNames(x *x509.Certificate) ([]sslGeneralName, bool) {
	oidSAN := asn1.ObjectIdentifier{2, 5, 29, 17}
	var der []byte
	count := 0
	for _, ext := range x.Extensions {
		if ext.Id.Equal(oidSAN) {
			der = ext.Value
			count++
		}
	}
	if count != 1 {
		return nil, false
	}
	var seq asn1.RawValue
	rest, err := asn1.Unmarshal(der, &seq)
	if err != nil || len(rest) != 0 || seq.Class != asn1.ClassUniversal || seq.Tag != asn1.TagSequence || !seq.IsCompound {
		return nil, false
	}
	gens := []sslGeneralName{}
	body := seq.Bytes
	for len(body) > 0 {
		var el asn1.RawValue
		body, err = asn1.Unmarshal(body, &el)
		if err != nil || el.Class != asn1.ClassContextSpecific {
			return nil, false
		}
		gen := sslGeneralName{typ: el.Tag}
		switch el.Tag {
		case genOtherName, genDirName, genX400, genEDIParty:
			if !el.IsCompound {
				return nil, false
			}
		case genEmail, genDNS, genURI, genIPAdd, genRID:
			if el.IsCompound {
				return nil, false
			}
			switch el.Tag {
			case genDNS, genEmail:
				gen.str = sslASN1String{typ: vASN1IA5String, data: el.Bytes}
			case genIPAdd:
				gen.str = sslASN1String{typ: vASN1OctetString, data: el.Bytes}
			}
		default:
			return nil, false
		}
		gens = append(gens, gen)
	}
	return gens, true
}

// X509_NAME_get_index_by_NID(name, NID_commonName, ...) walked to the end:
// the commonName entries of the subject, in order, flattened across RDNs, as
// ASN1_STRINGs with the string type they were encoded with.
type sslATV struct {
	Type  asn1.ObjectIdentifier
	Value asn1.RawValue
}

type sslRDNSET []sslATV

func sslSubjectCommonNames(x *x509.Certificate) []sslASN1String {
	var rdns []sslRDNSET
	if rest, err := asn1.Unmarshal(x.RawSubject, &rdns); err != nil || len(rest) != 0 {
		return nil
	}
	oidCN := asn1.ObjectIdentifier{2, 5, 4, 3}
	var out []sslASN1String
	for _, rdn := range rdns {
		for _, atv := range rdn {
			if !atv.Type.Equal(oidCN) || atv.Value.Class != asn1.ClassUniversal {
				continue
			}
			out = append(out, sslASN1String{typ: atv.Value.Tag, data: atv.Value.Bytes})
		}
	}
	return out
}

// do_x509_check. check_type is genDNS or genIPAdd (genEmail is not needed by
// _ssl and is not ported).
func sslDoX509Check(x *x509.Certificate, chk []byte, flags uint32, checkType int, peername *string) int {
	cnid := false
	var altType int
	sanPresent := false
	rv := 0
	var equal sslEqualFn

	// See below, this flag is internal-only
	flags &^= _x509CheckFlagDotSubdomains
	if checkType == genDNS {
		cnid = true // NID_commonName
		// Implicit client-side DNS sub-domain pattern
		if len(chk) > 1 && chk[0] == '.' {
			flags |= _x509CheckFlagDotSubdomains
		}
		altType = vASN1IA5String
		if flags&x509CheckFlagNoWildcards != 0 {
			equal = sslEqualNocase
		} else {
			equal = sslEqualWildcard
		}
	} else {
		altType = vASN1OctetString
		equal = sslEqualCase
	}

	if gens, ok := sslGetSubjectAltNames(x); ok {
		for i := range gens {
			gen := &gens[i]

			switch gen.typ {
			default:
				continue
			case genOtherName:
				// Only SmtpUTF8Mailbox is looked at, and only for GEN_EMAIL.
				continue
			case genEmail:
				continue
			case genDNS:
				if checkType != genDNS {
					continue
				}
			case genIPAdd:
				if checkType != genIPAdd {
					continue
				}
			}
			sanPresent = true
			// Positive on success, negative on error!
			rv = sslDoCheckString(&gen.str, altType, equal, flags, chk, peername)
			if rv != 0 {
				break
			}
		}
		if rv != 0 {
			return rv
		}
		if sanPresent && flags&x509CheckFlagAlwaysCheckSubject == 0 {
			return 0
		}
	}

	// We're done if CN-ID is not pertinent
	if !cnid || flags&x509CheckFlagNeverCheckSubject != 0 {
		return 0
	}

	for _, str := range sslSubjectCommonNames(x) {
		// Positive on success, negative on error!
		rv = sslDoCheckString(&str, -1, equal, flags, chk, peername)
		if rv != 0 {
			return rv
		}
	}
	return 0
}

// X509_check_host: 1 for a match, 0 for no match, -1 on an error and -2 for
// an invalid name. chklen as in C: 0 means the NUL-terminated length of chk.
// peername, if not nil, receives the matched certificate name.
func sslX509CheckHost(x *x509.Certificate, chk string, chklen int, flags uint32, peername *string) int {
	// Embedded NULs are disallowed, except as the last character of a
	// string of length 2 or more (tolerate caller including terminating
	// NUL in string length).
	if chklen == 0 {
		chklen = sslStrlen(chk)
	} else {
		if chklen > len(chk) {
			chklen = len(chk)
		}
		n := chklen
		if chklen > 1 {
			n = chklen - 1
		}
		if strings.IndexByte(chk[:n], 0) >= 0 {
			return -2
		}
	}
	if chklen > 1 && chk[chklen-1] == 0 {
		chklen--
	}
	return sslDoX509Check(x, []byte(chk[:chklen]), flags, genDNS, peername)
}

// X509_check_ip
func sslX509CheckIP(x *x509.Certificate, chk []byte, flags uint32) int {
	if chk == nil {
		return -2
	}
	return sslDoX509Check(x, chk, flags, genIPAdd, nil)
}

// strlen of a Go string that models a C string.
func sslStrlen(s string) int {
	if i := strings.IndexByte(s, 0); i >= 0 {
		return i
	}
	return len(s)
}

// cAt is s[i] with the C string's terminating NUL at the end.
func sslCAt(s string, i int) byte {
	if i >= len(s) {
		return 0
	}
	return s[i]
}

// a2i_IPADDRESS: an OCTET STRING for an IPv4 (4 bytes) or IPv6 (16 bytes)
// address, nil where OpenSSL returns NULL. The result is what
// X509_VERIFY_PARAM_set1_ip takes and what an iPAddress subjectAltName
// compares against.
func sslA2iIPADDRESS(ipasc string) []byte {
	var ipout [16]byte

	// The C string ends at the first NUL.
	ipasc = ipasc[:sslStrlen(ipasc)]

	// If string contains a ':' assume IPv6
	iplen := sslA2iIPAdd(ipout[:], ipasc)
	if iplen == 0 {
		return nil
	}
	return append([]byte(nil), ipout[:iplen]...)
}

// ossl_a2i_ipadd
func sslA2iIPAdd(ipout []byte, ipasc string) int {
	// If string contains a ':' assume IPv6
	if strings.IndexByte(ipasc, ':') >= 0 {
		if !sslIPv6FromAsc(ipout, ipasc) {
			return 0
		}
		return 16
	}
	if !sslIPv4FromAsc(ipout, ipasc) {
		return 0
	}
	return 4
}

// get_ipv4_component consumes one IPv4 component, terminated by either '.' or
// the end of the string, from in[*pos:]. On success, it returns one, sets
// *outByte to the component, and advances *pos to the first unconsumed
// character. On invalid input, it returns zero.
func sslGetIPv4Component(outByte *byte, in string, pos *int) bool {
	// Store a slightly larger intermediary so the overflow check is easier.
	var out uint32

	for {
		c := sslCAt(in, *pos)
		if c < '0' || c > '9' {
			return false
		}
		out = (out * 10) + uint32(c-'0')
		if out > 255 {
			// Components must be 8-bit.
			return false
		}
		*pos++
		if n := sslCAt(in, *pos); n == '.' || n == 0 {
			*outByte = byte(out)
			return true
		}
		if out == 0 {
			// Reject extra leading zeros. Parsers sometimes treat them as
			// octal, so accepting them would misinterpret input.
			return false
		}
	}
}

// get_ipv4_dot consumes a '.' and advances. It returns one on success and
// zero if the next character is not a '.'.
func sslGetIPv4Dot(in string, pos *int) bool {
	if sslCAt(in, *pos) != '.' {
		return false
	}
	*pos++
	return true
}

func sslIPv4FromAsc(v4 []byte, in string) bool {
	pos := 0
	if !sslGetIPv4Component(&v4[0], in, &pos) || !sslGetIPv4Dot(in, &pos) ||
		!sslGetIPv4Component(&v4[1], in, &pos) || !sslGetIPv4Dot(in, &pos) ||
		!sslGetIPv4Component(&v4[2], in, &pos) || !sslGetIPv4Dot(in, &pos) ||
		!sslGetIPv4Component(&v4[3], in, &pos) || sslCAt(in, pos) != 0 {
		return false
	}
	return true
}

type sslIPv6Stat struct {
	// Temporary store for IPV6 output
	tmp [16]byte
	// Total number of bytes in tmp
	total int
	// The position of a zero (corresponding to '::')
	zeroPos int
	// Number of zeroes
	zeroCnt int
}

// CONF_parse_list(list, sep, nospc = 0, cb, arg). The callback gets the
// element's offset in list and its length; a zero length element is passed
// with a NULL (here: offset 0) pointer in C.
func sslConfParseList(list string, sep byte, cb func(elem int, length int) bool) bool {
	lstart := 0
	for {
		p := strings.IndexByte(list[lstart:], sep)
		if p >= 0 {
			p += lstart
		}
		var ok bool
		if p == lstart || sslCAt(list, lstart) == 0 {
			ok = cb(0, 0)
		} else {
			var tmpend int
			if p >= 0 {
				tmpend = p - 1
			} else {
				tmpend = len(list) - 1
			}
			ok = cb(lstart, tmpend-lstart+1)
		}
		if !ok {
			return false
		}
		if p < 0 {
			return true
		}
		lstart = p + 1
	}
}

func sslIPv6FromAsc(v6 []byte, in string) bool {
	var v6stat sslIPv6Stat
	v6stat.total = 0
	v6stat.zeroPos = -1
	v6stat.zeroCnt = 0
	// Treat the IPv6 representation as a list of values separated by ':'.
	// The presence of a '::' will parse as one, two or three zero length
	// elements.
	if !sslConfParseList(in, ':', func(elem, length int) bool { return sslIPv6Cb(in, elem, length, &v6stat) }) {
		return false
	}

	// Now for some sanity checks

	if v6stat.zeroPos == -1 {
		// If no '::' must have exactly 16 bytes
		if v6stat.total != 16 {
			return false
		}
	} else {
		// If '::' must have less than 16 bytes
		if v6stat.total == 16 {
			return false
		}
		// More than three zeroes is an error
		if v6stat.zeroCnt > 3 {
			return false
			// Can only have three zeroes if nothing else present
		} else if v6stat.zeroCnt == 3 {
			if v6stat.total > 0 {
				return false
			}
		} else if v6stat.zeroCnt == 2 {
			// Can only have two zeroes if at start or end
			if v6stat.zeroPos != 0 && v6stat.zeroPos != v6stat.total {
				return false
			}
		} else {
			// Can only have one zero if *not* start or end
			if v6stat.zeroPos == 0 || v6stat.zeroPos == v6stat.total {
				return false
			}
		}
	}

	// Format result

	if v6stat.zeroPos >= 0 {
		// Copy initial part
		copy(v6[:v6stat.zeroPos], v6stat.tmp[:v6stat.zeroPos])
		// Zero middle
		for i := v6stat.zeroPos; i < v6stat.zeroPos+16-v6stat.total; i++ {
			v6[i] = 0
		}
		// Copy final part
		if v6stat.total != v6stat.zeroPos {
			copy(v6[v6stat.zeroPos+16-v6stat.total:16], v6stat.tmp[v6stat.zeroPos:v6stat.total])
		}
	} else {
		copy(v6[:16], v6stat.tmp[:])
	}

	return true
}

func sslIPv6Cb(in string, elem, length int, s *sslIPv6Stat) bool {
	// Error if 16 bytes written
	if s.total == 16 {
		return false
	}
	if length == 0 {
		// Zero length element, corresponds to '::'
		if s.zeroPos == -1 {
			s.zeroPos = s.total
		} else if s.zeroPos != s.total {
			// If we've already got a :: its an error
			return false
		}
		s.zeroCnt++
	} else {
		// If more than 4 characters could be final a.b.c.d form
		if length > 4 {
			// Need at least 4 bytes left
			if s.total > 12 {
				return false
			}
			// Must be end of string
			if sslCAt(in, elem+length) != 0 {
				return false
			}
			if !sslIPv4FromAsc(s.tmp[s.total:], in[elem:]) {
				return false
			}
			s.total += 4
		} else {
			if !sslIPv6Hex(s.tmp[s.total:], in[elem:elem+length]) {
				return false
			}
			s.total += 2
		}
	}
	return true
}

// OPENSSL_hexchar2int
func sslHexchar2int(c byte) int {
	switch {
	case '0' <= c && c <= '9':
		return int(c - '0')
	case 'a' <= c && c <= 'f':
		return int(c-'a') + 10
	case 'A' <= c && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}

// Convert a string of up to 4 hex digits into the corresponding IPv6 form.
func sslIPv6Hex(out []byte, in string) bool {
	var num uint32

	if len(in) > 4 {
		return false
	}
	for i := 0; i < len(in); i++ {
		num <<= 4
		x := sslHexchar2int(in[i])
		if x < 0 {
			return false
		}
		num |= uint32(x)
	}
	out[0] = byte(num >> 8)
	out[1] = byte(num & 0xff)
	return true
}

// sslCheckID is check_id() of crypto/x509/x509_vfy.c for the leaf
// certificate as _ssl configures it (_ssl_configure_hostname): when the
// server_hostname is an IP address (a2i_IPADDRESS accepts it) the parameter
// is set with X509_VERIFY_PARAM_set1_ip and the certificate is checked with
// X509_check_ip, otherwise it is set with X509_VERIFY_PARAM_set1_host and
// checked with X509_check_host (check_hosts). It reports whether the check
// passed (no X509_V_ERR_HOSTNAME_MISMATCH / X509_V_ERR_IP_ADDRESS_MISMATCH).
func sslCheckID(x *x509.Certificate, hostname string, hostflags uint32) bool {
	if ip := sslA2iIPADDRESS(hostname); ip != nil {
		return sslX509CheckIP(x, ip, hostflags) > 0
	}
	// X509_VERIFY_PARAM_set1_host(.., hostname, strlen(hostname)) and then
	// check_hosts(): X509_check_host(x, name, 0, hostflags, &peername).
	// CPython never reads the peername, so it is not kept.
	var peername string
	return sslX509CheckHost(x, hostname, 0, hostflags, &peername) > 0
}
