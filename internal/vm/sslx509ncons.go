//go:build !orochi_nossl

// A port of OpenSSL 3.6's name constraints checking
// (crypto/x509/v3_ncons.c: the NAME_CONSTRAINTS and GENERAL_SUBTREE
// templates, add_lengths, NAME_CONSTRAINTS_check, cn2dnsid,
// NAME_CONSTRAINTS_check_CN, nc_minmax_valid, nc_match, nc_match_single,
// nc_dn, nc_dns, nc_email_eai, nc_email, nc_uri, nc_ip, ia5memrchr and
// ia5ncasecmp), with the helpers it calls from elsewhere: ossl_a2ulabel and
// ossl_punycode_decode (crypto/punycode.c) and the part of OSSL_parse_url
// (crypto/http/http_lib.c) that finds the scheme and host of a URI.
// check_name_constraints of x509_vfy.c, which calls these, is in
// sslx509vfy.go.
//
// orochi: how this differs from OpenSSL:
//   - Strings are Go byte slices. Where the C code works on a NUL-ended copy
//     (OPENSSL_strndup in nc_uri and nc_email_eai, strlen of the host) the
//     copy stops at the first NUL octet here too.

package vm

import "bytes"

// sslGeneralSubtree is GENERAL_SUBTREE.
type sslGeneralSubtree struct {
	base    sslX509GeneralName
	minimum *sslASN1Integer
	maximum *sslASN1Integer
}

// sslNameConstraints is NAME_CONSTRAINTS; a nil slice is an absent
// sequence.
type sslNameConstraints struct {
	permitted []sslGeneralSubtree
	excluded  []sslGeneralSubtree
}

func sslD2iGeneralSubtrees(content []byte) ([]sslGeneralSubtree, bool) {
	items, err := sslDERChildren(content)
	if err != nil {
		return nil, false
	}
	out := make([]sslGeneralSubtree, 0, len(items))
	for _, it := range items {
		if it.class != 0 || it.tag != 16 || !it.constructed {
			return nil, false
		}
		parts, err := sslDERChildren(it.content)
		if err != nil || len(parts) < 1 {
			return nil, false
		}
		var sub sslGeneralSubtree
		if sub.base, err = sslGeneralNameOrErr(parts[0]); err != nil {
			return nil, false
		}
		i := 1
		if i < len(parts) && parts[i].class == 2 && parts[i].tag == 0 {
			// minimum [0] IMPLICIT INTEGER
			v, ok := sslD2iASN1Integer(parts[i], sslV_ASN1_INTEGER)
			if !ok {
				return nil, false
			}
			sub.minimum = &v
			i++
		}
		if i < len(parts) && parts[i].class == 2 && parts[i].tag == 1 {
			// maximum [1] IMPLICIT INTEGER
			v, ok := sslD2iASN1Integer(parts[i], sslV_ASN1_INTEGER)
			if !ok {
				return nil, false
			}
			sub.maximum = &v
			i++
		}
		if i != len(parts) {
			return nil, false
		}
		out = append(out, sub)
	}
	return out, true
}

func sslGeneralNameOrErr(n *sslDERNode) (sslX509GeneralName, error) {
	g, ok := sslD2iGeneralName(n)
	if !ok {
		return g, errSSLD2i
	}
	return g, nil
}

func sslD2iNameConstraints(value []byte) (*sslNameConstraints, bool) {
	n, ok := sslExtTop(value)
	if !ok || n.class != 0 || n.tag != 16 || !n.constructed {
		return nil, false
	}
	parts, err := sslDERChildren(n.content)
	if err != nil {
		return nil, false
	}
	// permittedSubtrees [0] and excludedSubtrees [1], IMPLICIT SEQUENCE OF
	// GeneralSubtree, whose form is not checked
	nc := &sslNameConstraints{}
	i := 0
	if i < len(parts) && parts[i].class == 2 && parts[i].tag == 0 {
		if nc.permitted, ok = sslD2iGeneralSubtrees(parts[i].content); !ok {
			return nil, false
		}
		i++
	}
	if i < len(parts) && parts[i].class == 2 && parts[i].tag == 1 {
		if nc.excluded, ok = sslD2iGeneralSubtrees(parts[i].content); !ok {
			return nil, false
		}
		i++
	}
	if i != len(parts) {
		return nil, false
	}
	return nc, true
}

// sslIA5Memrchr is ia5memrchr: the index of the last c, -1 if none.
func sslIA5Memrchr(str []byte, c byte) int {
	i := len(str)
	for i > 0 && str[i-1] != c {
		i--
	}
	return i - 1
}

// sslIA5Ncasecmp is ia5ncasecmp.
func sslIA5Ncasecmp(s1, s2 []byte, n int) int {
	for k := 0; k < n; k++ {
		if s1[k] != s2[k] {
			c1, c2 := s1[k], s2[k]
			/* Convert to lower case */
			if c1 >= 0x41 && c1 <= 0x5A {
				c1 += 0x20
			}
			if c2 >= 0x41 && c2 <= 0x5A {
				c2 += 0x20
			}
			if c1 == c2 {
				continue
			}
			if c1 < c2 {
				return -1
			}
			return 1
		}
	}
	return 0
}

const sslNameCheckMax = 1 << 20

// sslNameConstraintsCheck is NAME_CONSTRAINTS_check.
func sslNameConstraintsCheck(x *sslX509, nc *sslNameConstraints) int {
	nm := x.subjectEntries
	/*
	 * Guard against certificates with an excessive number of names or
	 * constraints causing a computationally expensive name constraints check.
	 */
	nameCount := len(nm) + len(x.altname)
	constraintCount := len(nc.permitted) + len(nc.excluded)
	if nameCount > 0 && constraintCount > sslNameCheckMax/nameCount {
		return X509_V_ERR_UNSPECIFIED
	}

	if len(nm) > 0 {
		gntmp := sslX509GeneralName{typ: genDirName, dirnEntries: nm, dirnCanon: x.subjectCan}
		if r := sslNCMatch(&gntmp, nc); r != X509_V_OK {
			return r
		}
		/* Process any email address attributes in subject name */
		for k := range nm {
			if nm[k].oid != oidEmailAddress {
				continue
			}
			if nm[k].value.typ != vASN1IA5String {
				return X509_V_ERR_UNSUPPORTED_NAME_SYNTAX
			}
			gntmp := sslX509GeneralName{typ: genEmail, data: nm[k].value.data}
			if r := sslNCMatch(&gntmp, nc); r != X509_V_OK {
				return r
			}
		}
	}

	for k := range x.altname {
		if r := sslNCMatch(&x.altname[k], nc); r != X509_V_OK {
			return r
		}
	}
	return X509_V_OK
}

// sslCn2dnsid is cn2dnsid: the CN as a DNS-ID when it looks like a host
// name of two or more labels, else nil.
func sslCn2dnsid(cn sslASN1String) ([]byte, int) {
	utf8Value, err := sslASN1StringToUTF8Tag(cn.typ, cn.data)
	if err != nil {
		return nil, X509_V_ERR_OUT_OF_MEM
	}
	utf8Length := len(utf8Value)
	/* Remove trailing NUL characters. */
	for utf8Length > 0 && utf8Value[utf8Length-1] == 0 {
		utf8Length--
	}
	/* Reject *embedded* NULs */
	for _, c := range utf8Value[:utf8Length] {
		if c == 0 {
			return nil, X509_V_ERR_UNSUPPORTED_NAME_SYNTAX
		}
	}
	isdnsname := false
	for i := 0; i < utf8Length; i++ {
		c := utf8Value[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' {
			continue
		}
		/* Dot and hyphen cannot be first or last. */
		if i > 0 && i < utf8Length-1 {
			if c == '-' {
				continue
			}
			if c == '.' && utf8Value[i+1] != '.' && utf8Value[i-1] != '-' && utf8Value[i+1] != '-' {
				isdnsname = true
				continue
			}
		}
		isdnsname = false
		break
	}
	if isdnsname {
		return utf8Value[:utf8Length], X509_V_OK
	}
	return nil, X509_V_OK
}

// sslNameConstraintsCheckCN is NAME_CONSTRAINTS_check_CN.
func sslNameConstraintsCheckCN(x *sslX509, nc *sslNameConstraints) int {
	/* Process any commonName attributes in subject name */
	for _, ne := range x.subjectEntries {
		if ne.oid != oidCommonName {
			continue
		}
		/* Only process attributes that look like hostnames */
		idval, r := sslCn2dnsid(ne.value)
		if r != X509_V_OK {
			return r
		}
		if len(idval) == 0 {
			continue
		}
		gntmp := sslX509GeneralName{typ: genDNS, data: idval}
		if r := sslNCMatch(&gntmp, nc); r != X509_V_OK {
			return r
		}
	}
	return X509_V_OK
}

// sslNCMinmaxValid is nc_minmax_valid.
func sslNCMinmaxValid(sub *sslGeneralSubtree) bool {
	ok := true
	if sub.maximum != nil {
		ok = false
	}
	if sub.minimum != nil {
		if !(len(sub.minimum.mag) == 1 && sub.minimum.mag[0] == 0) {
			ok = false
		}
	}
	return ok
}

const oidSmtpUTF8Mailbox = "1.3.6.1.5.5.7.8.9"

// sslNCMatch is nc_match.
func sslNCMatch(gen *sslX509GeneralName, nc *sslNameConstraints) int {
	match := 0
	effectiveType := gen.typ
	if effectiveType == genOtherName && gen.otherOID == oidSmtpUTF8Mailbox {
		effectiveType = genEmail
	}

	/*
	 * Permitted subtrees: if any subtrees exist of matching the type at
	 * least one subtree must match.
	 */
	for k := range nc.permitted {
		sub := &nc.permitted[k]
		if effectiveType != sub.base.typ || effectiveType == genOtherName && gen.otherOID != sub.base.otherOID {
			continue
		}
		if !sslNCMinmaxValid(sub) {
			return X509_V_ERR_SUBTREE_MINMAX
		}
		/* If we already have a match don't bother trying any more */
		if match == 2 {
			continue
		}
		if match == 0 {
			match = 1
		}
		r := sslNCMatchSingle(effectiveType, gen, &sub.base)
		if r == X509_V_OK {
			match = 2
		} else if r != X509_V_ERR_PERMITTED_VIOLATION {
			return r
		}
	}
	if match == 1 {
		return X509_V_ERR_PERMITTED_VIOLATION
	}

	/* Excluded subtrees: must not match any of these */
	for k := range nc.excluded {
		sub := &nc.excluded[k]
		if effectiveType != sub.base.typ || effectiveType == genOtherName && gen.otherOID != sub.base.otherOID {
			continue
		}
		if !sslNCMinmaxValid(sub) {
			return X509_V_ERR_SUBTREE_MINMAX
		}
		r := sslNCMatchSingle(effectiveType, gen, &sub.base)
		if r == X509_V_OK {
			return X509_V_ERR_EXCLUDED_VIOLATION
		} else if r != X509_V_ERR_PERMITTED_VIOLATION {
			return r
		}
	}
	return X509_V_OK
}

// sslNCMatchSingle is nc_match_single.
func sslNCMatchSingle(effectiveType int, gen, base *sslX509GeneralName) int {
	switch gen.typ {
	case genOtherName:
		switch effectiveType {
		case genEmail:
			return sslNCEmailEAI(gen.otherValue, base.data)
		default:
			return X509_V_ERR_UNSUPPORTED_CONSTRAINT_TYPE
		}
	case genDirName:
		return sslNCDn(gen.dirnCanon, base.dirnCanon)
	case genDNS:
		return sslNCDNS(gen.data, base.data)
	case genEmail:
		return sslNCEmail(gen.data, base.data)
	case genURI:
		return sslNCURI(gen.data, base.data)
	case genIPAdd:
		return sslNCIP(gen.data, base.data)
	default:
		return X509_V_ERR_UNSUPPORTED_CONSTRAINT_TYPE
	}
}

// sslNCDn is nc_dn: the canonical encoding of base must be a prefix of
// that of the name.
func sslNCDn(nm, base []byte) int {
	if len(base) > len(nm) {
		return X509_V_ERR_PERMITTED_VIOLATION
	}
	if len(base) == 0 {
		return X509_V_OK
	}
	if string(base) != string(nm[:len(base)]) {
		return X509_V_ERR_PERMITTED_VIOLATION
	}
	return X509_V_OK
}

// sslNCDNS is nc_dns.
func sslNCDNS(dns, base []byte) int {
	/* Empty matches everything */
	if len(base) == 0 {
		return X509_V_OK
	}
	if len(dns) < len(base) {
		return X509_V_ERR_PERMITTED_VIOLATION
	}
	dnsptr := dns
	/*
	 * Otherwise can add zero or more components on the left so compare RHS
	 * and if dns is longer and expect '.' as preceding character.
	 */
	if len(dns) > len(base) {
		off := len(dns) - len(base)
		dnsptr = dns[off:]
		if base[0] != '.' && dns[off-1] != '.' {
			return X509_V_ERR_PERMITTED_VIOLATION
		}
	}
	if sslIA5Ncasecmp(base, dnsptr, len(base)) != 0 {
		return X509_V_ERR_PERMITTED_VIOLATION
	}
	return X509_V_OK
}

// sslCStr is the C string a NUL-ended copy of b holds.
func sslCStr(b []byte) []byte {
	for i, c := range b {
		if c == 0 {
			return b[:i]
		}
	}
	return b
}

// sslNCEmailEAI is nc_email_eai: emltype is the value of the otherName.
func sslNCEmailEAI(emltype *sslASN1Type, base []byte) int {
	/* We do not accept embedded NUL characters */
	for _, c := range base {
		if c == 0 {
			return X509_V_ERR_UNSUPPORTED_NAME_SYNTAX
		}
	}
	baseptr := base
	if emltype == nil || emltype.typ != vASN1UTF8String {
		return X509_V_ERR_UNSUPPORTED_NAME_SYNTAX
	}
	eml := emltype.value.data
	emlat := sslIA5Memrchr(eml, '@')
	if emlat < 0 {
		return X509_V_ERR_UNSUPPORTED_NAME_SYNTAX
	}
	/* Special case: initial '.' is RHS match */
	if len(baseptr) > 0 && baseptr[0] == '.' {
		u, ok := sslA2ulabel(baseptr, 255)
		if !ok {
			return X509_V_ERR_UNSPECIFIED
		}
		ulabel := append([]byte{'.'}, u...)
		if len(eml) > len(ulabel) {
			emlptr := eml[len(eml)-len(ulabel):]
			if sslIA5Ncasecmp(ulabel, emlptr, len(ulabel)) == 0 {
				return X509_V_OK
			}
		}
		return X509_V_ERR_PERMITTED_VIOLATION
	}
	ulabel, ok := sslA2ulabel(baseptr, 256)
	if !ok {
		return X509_V_ERR_UNSPECIFIED
	}
	/* Just have hostname left to match: case insensitive */
	emlptr := eml[emlat+1:]
	if len(emlptr) != len(ulabel) || sslIA5Ncasecmp(ulabel, emlptr, len(emlptr)) != 0 {
		return X509_V_ERR_PERMITTED_VIOLATION
	}
	return X509_V_OK
}

// sslNCEmail is nc_email.
func sslNCEmail(eml, base []byte) int {
	baseptr := base
	emlptr := eml
	baseat := sslIA5Memrchr(base, '@')
	emlat := sslIA5Memrchr(eml, '@')
	if emlat < 0 {
		return X509_V_ERR_UNSUPPORTED_NAME_SYNTAX
	}
	/* Special case: initial '.' is RHS match */
	if baseat < 0 && len(base) > 0 && base[0] == '.' {
		if len(eml) > len(base) {
			emlptr = eml[len(eml)-len(base):]
			if sslIA5Ncasecmp(baseptr, emlptr, len(base)) == 0 {
				return X509_V_OK
			}
		}
		return X509_V_ERR_PERMITTED_VIOLATION
	}
	/* If we have anything before '@' match local part */
	if baseat >= 0 {
		if baseat != 0 {
			if baseat != emlat {
				return X509_V_ERR_PERMITTED_VIOLATION
			}
			for _, c := range base[:baseat] {
				if c == 0 {
					return X509_V_ERR_UNSUPPORTED_NAME_SYNTAX
				}
			}
			for _, c := range eml[:emlat] {
				if c == 0 {
					return X509_V_ERR_UNSUPPORTED_NAME_SYNTAX
				}
			}
			/* Case sensitive match of local part */
			if string(base[:emlat]) != string(eml[:emlat]) {
				return X509_V_ERR_PERMITTED_VIOLATION
			}
		}
		/* Position base after '@' */
		baseptr = base[baseat+1:]
	}
	emlptr = eml[emlat+1:]
	/* Just have hostname left to match: case insensitive */
	if len(baseptr) != len(emlptr) || sslIA5Ncasecmp(baseptr, emlptr, len(emlptr)) != 0 {
		return X509_V_ERR_PERMITTED_VIOLATION
	}
	return X509_V_OK
}

// sslParseURLSchemeHost is the part of OSSL_parse_url that nc_uri uses:
// the scheme (nil when there is no "://") and the host, ok false where the
// URL does not parse.
func sslParseURLSchemeHost(url []byte) (scheme, host []byte, ok bool) {
	p := url
	/* parse optional "scheme://" */
	if k := bytes.Index(url, []byte("://")); k >= 0 {
		scheme = url[:k]
		p = url[k+3:]
	}
	/* parse optional "userinfo@" */
	hostStart := p
	if k := bytes.IndexByte(p, '@'); k >= 0 {
		hostStart = p[k+1:]
	}
	var hostEnd int
	var rest []byte
	if len(hostStart) > 0 && hostStart[0] == '[' {
		/* ipv6 literal, which may include ':' */
		k := bytes.IndexByte(hostStart[1:], ']')
		if k < 0 {
			return nil, nil, false
		}
		hostEnd = k + 2
		rest = hostStart[hostEnd:]
	} else {
		/* look for start of optional port, path, query, or fragment */
		hostEnd = -1
		for _, c := range []byte{':', '/', '?', '#'} {
			if k := bytes.IndexByte(hostStart, c); k >= 0 {
				hostEnd = k
				break
			}
		}
		if hostEnd < 0 {
			hostEnd = len(hostStart)
		}
		rest = hostStart[hostEnd:]
	}
	host = hostStart[:hostEnd]
	/* parse optional port specification starting with ':' */
	if len(rest) > 0 && rest[0] == ':' {
		port := rest[1:]
		n := 0
		var v uint64
		for n < len(port) && port[n] >= '0' && port[n] <= '9' {
			v = v*10 + uint64(port[n]-'0')
			if v > 65535 {
				return nil, nil, false
			}
			n++
		}
		if n == 0 {
			return nil, nil, false
		}
		rest = port[n:]
	}
	/* check for optional path starting with '/' or '?'. Else must start '#' or be at end */
	if len(rest) > 0 && rest[0] != '/' && rest[0] != '?' && rest[0] != '#' {
		return nil, nil, false
	}
	return scheme, host, true
}

// sslNCURI is nc_uri.
func sslNCURI(uri, base []byte) int {
	uriCopy := sslCStr(uri)
	scheme, host, ok := sslParseURLSchemeHost(uriCopy)
	if !ok {
		return X509_V_ERR_UNSUPPORTED_NAME_SYNTAX
	}
	/* Make sure the scheme is there */
	if len(scheme) == 0 {
		return X509_V_ERR_UNSUPPORTED_NAME_SYNTAX
	}
	hostlen := len(host)
	/* Special case: initial '.' is RHS match */
	if len(base) > 0 && base[0] == '.' {
		if hostlen > len(base) {
			if sslIA5Ncasecmp(host[hostlen-len(base):], base, len(base)) == 0 {
				return X509_V_OK
			}
		}
		return X509_V_ERR_PERMITTED_VIOLATION
	}
	if len(base) != hostlen || sslIA5Ncasecmp(host, base, hostlen) != 0 {
		return X509_V_ERR_PERMITTED_VIOLATION
	}
	return X509_V_OK
}

// sslNCIP is nc_ip.
func sslNCIP(ip, base []byte) int {
	hostlen, baselen := len(ip), len(base)
	/* Invalid if not IPv4 or IPv6 */
	if !(hostlen == 4 || hostlen == 16) {
		return X509_V_ERR_UNSUPPORTED_NAME_SYNTAX
	}
	if !(baselen == 8 || baselen == 32) {
		return X509_V_ERR_UNSUPPORTED_NAME_SYNTAX
	}
	/* Do not match IPv4 with IPv6 */
	if hostlen*2 != baselen {
		return X509_V_ERR_PERMITTED_VIOLATION
	}
	mask := base[hostlen:]
	for i := 0; i < hostlen; i++ {
		if ip[i]&mask[i] != base[i]&mask[i] {
			return X509_V_ERR_PERMITTED_VIOLATION
		}
	}
	return X509_V_OK
}

// Punycode parameters (RFC 3492, crypto/punycode.c).
const (
	punyBase        = 36
	punyTmin        = 1
	punyTmax        = 26
	punySkew        = 38
	punyDamp        = 700
	punyInitialBias = 72
	punyInitialN    = 0x80
	punyMaxint      = 0xFFFFFFFF
	punyDelimiter   = '-'
	punyLabelBuf    = 512
)

func punyAdapt(delta, numpoints uint32, firsttime bool) uint32 {
	if firsttime {
		delta /= punyDamp
	} else {
		delta /= 2
	}
	delta += delta / numpoints
	k := uint32(0)
	for delta > ((punyBase-punyTmin)*punyTmax)/2 {
		delta /= punyBase - punyTmin
		k += punyBase
	}
	return k + ((punyBase-punyTmin+1)*delta)/(delta+punySkew)
}

func punyDigitDecoded(a byte) int {
	switch {
	case a >= 0x41 && a <= 0x5A:
		return int(a) - 0x41
	case a >= 0x61 && a <= 0x7A:
		return int(a) - 0x61
	case a >= 0x30 && a <= 0x39:
		return int(a) - 0x30 + 26
	}
	return -1
}

// sslPunycodeDecode is ossl_punycode_decode.
func sslPunycodeDecode(enc []byte, maxOut int) ([]uint32, bool) {
	n := uint32(punyInitialN)
	i := uint32(0)
	bias := uint32(punyInitialBias)
	processedIn := 0
	basicCount := 0
	var out []uint32
	for loop := 0; loop < len(enc); loop++ {
		if enc[loop] == punyDelimiter {
			basicCount = loop
		}
	}
	if basicCount > 0 {
		if basicCount > maxOut {
			return nil, false
		}
		for loop := 0; loop < basicCount; loop++ {
			if enc[loop] >= 0x80 {
				return nil, false
			}
			out = append(out, uint32(enc[loop]))
		}
		processedIn = basicCount + 1
	}
	for loop := processedIn; loop < len(enc); {
		oldi := i
		w := uint32(1)
		for k := uint32(punyBase); ; k += punyBase {
			if loop >= len(enc) {
				return nil, false
			}
			digit := punyDigitDecoded(enc[loop])
			loop++
			if digit < 0 {
				return nil, false
			}
			if uint32(digit) > (punyMaxint-i)/w {
				return nil, false
			}
			i += uint32(digit) * w
			var t uint32
			switch {
			case k <= bias:
				t = punyTmin
			case k >= bias+punyTmax:
				t = punyTmax
			default:
				t = k - bias
			}
			if uint32(digit) < t {
				break
			}
			if w > punyMaxint/(punyBase-t) {
				return nil, false
			}
			w *= punyBase - t
		}
		writtenOut := uint32(len(out))
		bias = punyAdapt(i-oldi, writtenOut+1, oldi == 0)
		if i/(writtenOut+1) > punyMaxint-n {
			return nil, false
		}
		n += i / (writtenOut + 1)
		i %= writtenOut + 1
		if int(writtenOut) >= maxOut {
			return nil, false
		}
		out = append(out, 0)
		copy(out[i+1:], out[i:])
		out[i] = n
		i++
	}
	return out, true
}

// sslCodepoint2UTF8 is codepoint2utf8.
func sslCodepoint2UTF8(c uint32) []byte {
	switch {
	case c < 0x80:
		return []byte{byte(c)}
	case c < 0x800:
		return []byte{byte(0xC0 | c>>6), byte(0x80 | c&0x3F)}
	case c < 0x10000:
		return []byte{byte(0xE0 | c>>12), byte(0x80 | (c>>6)&0x3F), byte(0x80 | c&0x3F)}
	case c < 0x110000:
		return []byte{byte(0xF0 | c>>18), byte(0x80 | (c>>12)&0x3F), byte(0x80 | (c>>6)&0x3F), byte(0x80 | c&0x3F)}
	}
	return nil
}

// sslA2ulabel is ossl_a2ulabel: the U-label form of a domain name whose
// "xn--" labels are decoded, within outlen octets including the NUL. ok is
// false where it fails (result <= 0).
func sslA2ulabel(in []byte, outlen int) ([]byte, bool) {
	in = sslCStr(in)
	var out []byte
	put := func(b ...byte) bool {
		if len(out)+len(b) > outlen {
			return false
		}
		out = append(out, b...)
		return true
	}
	for {
		dot := bytes.IndexByte(in, '.')
		delta := len(in)
		if dot >= 0 {
			delta = dot
		}
		if !(len(in) >= 4 && string(in[:4]) == "xn--") {
			if !put(in[:delta]...) {
				return nil, false
			}
		} else {
			if delta < 4 {
				return nil, false
			}
			buf, ok := sslPunycodeDecode(in[4:delta], punyLabelBuf)
			if !ok {
				return nil, false
			}
			for _, c := range buf {
				seed := sslCodepoint2UTF8(c)
				if seed == nil {
					return nil, false
				}
				if !put(seed...) {
					return nil, false
				}
			}
		}
		if dot < 0 {
			break
		}
		if !put('.') {
			return nil, false
		}
		in = in[dot+1:]
	}
	if !put(0) {
		return nil, false
	}
	return out[:len(out)-1], true
}
