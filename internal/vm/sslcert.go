//go:build !orochi_nossl

// Parts of this file are translated to Go, with changes, from these files of
// OpenSSL 3.6:
//   crypto/asn1/asn1_lib.c
//   crypto/asn1/a_object.c
//   crypto/asn1/tasn_dec.c
//   crypto/objects/obj_dat.c
//     Copyright The OpenSSL Project Authors
// Licensed under the Apache License 2.0; its text is in section 3.9 of
// THIRD_PARTY_NOTICES.md.

// Certificate decoding and ASN.1 object identifiers for _ssl.

package vm

import (
	"bytes"
	"crypto/x509"
	"encoding/asn1"
	"encoding/pem"
	"errors"
	"fmt"
	"math"
	"math/big"
	"net"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

type sslDERNode struct {
	class       int
	tag         int
	constructed bool
	content     []byte
	full        []byte
}

// sslSizeofLong is sizeof(long) of the C compiler OpenSSL is built with: 4
// on Windows and on 32-bit platforms, 8 elsewhere.
var sslSizeofLong = func() int {
	if runtime.GOOS == "windows" || strconv.IntSize == 32 {
		return 4
	}
	return 8
}()

// sslLongMax is LONG_MAX.
var sslLongMax = uint64(1)<<(8*sslSizeofLong-1) - 1

// The reasons ASN1_get_object raises.
const (
	sslASN1RTooSmall      = 1 // ASN1_R_TOO_SMALL
	sslASN1RHeaderTooLong = 2 // ASN1_R_HEADER_TOO_LONG
	sslASN1RTooLong       = 3 // ASN1_R_TOO_LONG
)

// sslASN1Header is what ASN1_get_object (crypto/asn1/asn1_lib.c) reads of
// an identifier and length: the number of header octets, the class, tag
// and form, whether the length is the indefinite form, and the length of
// the content. reason is 0, or the ASN1_R_* reason OpenSSL raises: the
// header does not fit in the max octets (HEADER_TOO_LONG, also for a tag
// number above INT_MAX >> 7 before its last octet, a length of more
// significant octets than a long has or above LONG_MAX, and the indefinite
// form of a primitive), or the content does not fit (TOO_LONG, where the
// header is still returned).
type sslASN1Header struct {
	hdrlen      int
	class       int
	tag         int
	constructed bool
	inf         bool
	length      uint64
	reason      int
}

func sslASN1GetObject(data []byte, omax int) sslASN1Header {
	var h sslASN1Header
	if omax <= 0 {
		h.reason = sslASN1RTooSmall
		return h
	}
	max := omax
	p := 0
	h.constructed = data[0]&0x20 != 0
	h.class = int(data[0] >> 6)
	if i := int(data[0] & 0x1f); i == 0x1f { /* high-tag */
		p++
		if max--; max == 0 {
			h.reason = sslASN1RHeaderTooLong
			return h
		}
		l := 0
		for data[p]&0x80 != 0 {
			l <<= 7
			l |= int(data[p] & 0x7f)
			p++
			if max--; max == 0 {
				h.reason = sslASN1RHeaderTooLong
				return h
			}
			if l > math.MaxInt32>>7 {
				h.reason = sslASN1RHeaderTooLong
				return h
			}
		}
		l <<= 7
		l |= int(data[p] & 0x7f)
		p++
		h.tag = l
		if max--; max == 0 {
			h.reason = sslASN1RHeaderTooLong
			return h
		}
	} else {
		h.tag = i
		p++
		if max--; max == 0 {
			h.reason = sslASN1RHeaderTooLong
			return h
		}
	}
	/* asn1_get_length */
	if max < 1 {
		h.reason = sslASN1RHeaderTooLong
		return h
	}
	max--
	if data[p] == 0x80 {
		h.inf = true
		p++
	} else {
		i := int(data[p] & 0x7f)
		long := data[p]&0x80 != 0
		p++
		if long {
			if max < i {
				h.reason = sslASN1RHeaderTooLong
				return h
			}
			/* Skip leading zeroes */
			for i > 0 && data[p] == 0 {
				p++
				i--
			}
			if i > sslSizeofLong {
				h.reason = sslASN1RHeaderTooLong
				return h
			}
			for ; i > 0; i-- {
				h.length = h.length<<8 | uint64(data[p])
				p++
			}
			if h.length > sslLongMax {
				h.reason = sslASN1RHeaderTooLong
				return h
			}
		} else {
			h.length = uint64(i)
		}
	}
	if h.inf && !h.constructed {
		h.reason = sslASN1RHeaderTooLong
		return h
	}
	h.hdrlen = p
	if h.length > uint64(omax-p) {
		h.reason = sslASN1RTooLong
	}
	return h
}

var errSSLDERHeader = errors.New("bad object header")

// sslParseDER reads the element at the start of data as asn1_check_tlen
// (crypto/asn1/tasn_dec.c) does through ASN1_get_object: any number of
// octets for a high tag number, leading zero octets in a long form length,
// and an error where OpenSSL raises ASN1_R_BAD_OBJECT_HEADER. The
// indefinite length form, which OpenSSL takes in constructed elements, is
// refused here.
func sslParseDER(data []byte) (*sslDERNode, []byte, error) {
	h := sslASN1GetObject(data, len(data))
	if h.reason != 0 || h.inf {
		return nil, nil, errSSLDERHeader
	}
	end := h.hdrlen + int(h.length)
	return &sslDERNode{
		class:       h.class,
		tag:         h.tag,
		constructed: h.constructed,
		content:     data[h.hdrlen:end],
		full:        data[:end],
	}, data[end:], nil
}

var errSSLUnexpectedEOC = errors.New("unexpected end of contents")

// sslDERChildren reads the elements of the content of a constructed
// element, the fields of a SEQUENCE or the items of a SEQUENCE OF or SET
// OF. Two zero octets where an element starts are an end-of-contents,
// which outside the indefinite length form is ASN1_R_UNEXPECTED_EOC
// (asn1_check_eoc in the SEQUENCE and SEQUENCE OF decoders of
// asn1_item_embed_d2i and asn1_template_noexp_d2i).
func sslDERChildren(content []byte) ([]*sslDERNode, error) {
	var out []*sslDERNode
	for len(content) != 0 {
		if len(content) >= 2 && content[0] == 0 && content[1] == 0 {
			return nil, errSSLUnexpectedEOC
		}
		n, rest, err := sslParseDER(content)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
		content = rest
	}
	return out, nil
}

var errSSLObjectEncoding = errors.New("invalid object encoding")

// sslDecodeOID is the text of the OBJECT IDENTIFIER with the content
// octets, as OBJ_obj2txt (crypto/objects/obj_dat.c) writes it with no_name
// set, with any number of octets in a subidentifier. The content must be
// what ossl_c2i_ASN1_OBJECT (crypto/asn1/a_object.c) takes: at least one
// octet, the last with its high bit clear, and no subidentifier starting
// with the octet 0x80. Distinct valid encodings have distinct texts.
func sslDecodeOID(content []byte) (string, error) {
	if len(content) == 0 || content[len(content)-1]&0x80 != 0 {
		return "", errSSLObjectEncoding
	}
	for i, c := range content {
		if c == 0x80 && (i == 0 || content[i-1]&0x80 == 0) {
			return "", errSSLObjectEncoding
		}
	}
	var sb strings.Builder
	first := true
	for len(content) > 0 {
		var l uint64
		var bl *big.Int
		for {
			c := content[0]
			content = content[1:]
			if bl != nil {
				bl.Or(bl, big.NewInt(int64(c&0x7f)))
			} else {
				l |= uint64(c & 0x7f)
			}
			if c&0x80 == 0 {
				break
			}
			if bl == nil && l > math.MaxUint64>>7 {
				bl = new(big.Int).SetUint64(l)
			}
			if bl != nil {
				bl.Lsh(bl, 7)
			} else {
				l <<= 7
			}
		}
		if first {
			first = false
			if bl != nil || l >= 80 {
				sb.WriteByte('2')
				if bl != nil {
					bl.Sub(bl, big.NewInt(80))
				} else {
					l -= 80
				}
			} else {
				sb.WriteByte(byte('0' + l/40))
				l %= 40
			}
		}
		sb.WriteByte('.')
		if bl != nil {
			sb.WriteString(bl.String())
		} else {
			sb.WriteString(strconv.FormatUint(l, 10))
		}
	}
	return sb.String(), nil
}

func sslOIDLongName(oid string) string {
	if info, ok := sslOIDIndexes().byOID[oid]; ok {
		return info.longName
	}
	return oid
}

func sslASN1StringToPython(n *sslDERNode) Value {
	if n.tag == 3 && len(n.content) > 0 { // BIT STRING
		// OpenSSL's ASN1_STRING_get0_data exposes the primitive content of
		// the BIT STRING, including its initial unused-bits byte.
		return PyBytes_FromStringAndSize(string(n.content))
	}
	content := n.content
	var s string
	switch n.tag {
	case 12, 19, 20, 22, 23, 24, 25, 26, 27, 29: // UTF8, Printable, T61, IA5, times and related string forms
		// certificates in the wild use ASCII almost everywhere for the
		// restricted alphabets; mapping T61/Visible as bytes preserves that.
		s = string(content)
	case 30: // BMPString, UTF-16BE
		if len(content)%2 == 0 {
			u := make([]uint16, len(content)/2)
			for i := range u {
				u[i] = uint16(content[2*i])<<8 | uint16(content[2*i+1])
			}
			s = string(utf16.Decode(u))
		} else {
			s = string(content)
		}
	case 28: // UniversalString, UTF-32BE
		if len(content)%4 == 0 {
			u := make([]rune, len(content)/4)
			for i := range u {
				u[i] = rune(content[4*i])<<24 | rune(content[4*i+1])<<16 | rune(content[4*i+2])<<8 | rune(content[4*i+3])
			}
			s = string(u)
		} else {
			s = string(content)
		}
	default:
		s = string(content)
	}
	return PyUnicode_FromString(s)
}

func sslDecodeNameDER(ts *ThreadState, der []byte) (Value, error) {
	top, rest, err := sslParseDER(der)
	if err != nil {
		return NULL, err
	}
	if len(rest) != 0 || top.class != 0 || top.tag != 16 {
		// GeneralName directoryName sometimes carries the Name's content
		// without the outer SEQUENCE bytes.
		top = &sslDERNode{class: 0, tag: 16, constructed: true, content: der, full: der}
	}
	rdnNodes, err := sslDERChildren(top.content)
	if err != nil {
		return NULL, err
	}
	rdns := make([]Value, 0, len(rdnNodes))
	for _, rdnNode := range rdnNodes {
		if rdnNode.tag != 17 {
			continue
		}
		atvs, err := sslDERChildren(rdnNode.content)
		if err != nil {
			return NULL, err
		}
		attrs := make([]Value, 0, len(atvs))
		for _, atv := range atvs {
			if atv.tag != 16 {
				continue
			}
			parts, err := sslDERChildren(atv.content)
			if err != nil || len(parts) < 2 {
				return NULL, errors.New("bad attribute")
			}
			oid, err := sslDecodeOID(parts[0].content)
			if err != nil {
				return NULL, err
			}
			name := sslOIDLongName(oid)
			value := sslASN1StringToPython(parts[1])
			attrs = append(attrs, PyTuple_Pack(PyUnicode_FromString(name), value))
		}
		if len(attrs) != 0 {
			rdns = append(rdns, PyTuple_Pack(attrs...))
		}
	}
	return PyTuple_Pack(rdns...), nil
}

func sslFindExtension(cert *x509.Certificate, oid asn1.ObjectIdentifier) []byte {
	for _, ext := range cert.Extensions {
		if ext.Id.Equal(oid) {
			return ext.Value
		}
	}
	return nil
}

func sslDecodeGeneralNames(ts *ThreadState, der []byte) ([]Value, error) {
	top, rest, err := sslParseDER(der)
	if err != nil {
		return nil, err
	}
	if len(rest) != 0 || top.tag != 16 {
		return nil, errors.New("bad general names")
	}
	nodes, err := sslDERChildren(top.content)
	if err != nil {
		return nil, err
	}
	out := make([]Value, 0, len(nodes))
	for _, n := range nodes {
		if n.class != 2 {
			continue
		}
		var pair Value
		switch n.tag {
		case 0: // otherName
			pair = PyTuple_Pack(PyUnicode_FromString("othername"), PyUnicode_FromString("<unsupported>"))
		case 1:
			pair = PyTuple_Pack(PyUnicode_FromString("email"), PyUnicode_FromString(string(n.content)))
		case 2:
			pair = PyTuple_Pack(PyUnicode_FromString("DNS"), PyUnicode_FromString(string(n.content)))
		case 3:
			pair = PyTuple_Pack(PyUnicode_FromString("X400Name"), PyUnicode_FromString("<unsupported>"))
		case 4:
			name, err := sslDecodeNameDER(ts, n.content)
			if err != nil {
				return nil, err
			}
			pair = PyTuple_Pack(PyUnicode_FromString("DirName"), name)
		case 5:
			pair = PyTuple_Pack(PyUnicode_FromString("EdiPartyName"), PyUnicode_FromString("<unsupported>"))
		case 6:
			pair = PyTuple_Pack(PyUnicode_FromString("URI"), PyUnicode_FromString(string(n.content)))
		case 7:
			var ip string
			if len(n.content) == 4 || len(n.content) == 16 {
				if len(n.content) == 4 {
					ip = fmt.Sprintf("%d.%d.%d.%d", n.content[0], n.content[1], n.content[2], n.content[3])
				} else {
					groups := make([]string, 8)
					for i := 0; i < 8; i++ {
						groups[i] = fmt.Sprintf("%X", int(n.content[2*i])<<8|int(n.content[2*i+1]))
					}
					ip = strings.Join(groups, ":")
				}
			} else {
				ip = "<invalid>"
			}
			pair = PyTuple_Pack(PyUnicode_FromString("IP Address"), PyUnicode_FromString(ip))
		case 8:
			oid, err := sslDecodeOID(n.content)
			if err != nil {
				return nil, err
			}
			pair = PyTuple_Pack(PyUnicode_FromString("Registered ID"), PyUnicode_FromString(oid))
		default:
			pair = PyTuple_Pack(PyUnicode_FromString("unknown"), PyUnicode_FromString("<unsupported>"))
		}
		out = append(out, pair)
	}
	return out, nil
}

func sslAIAURIs(der []byte, want string) []string {
	if der == nil {
		return nil
	}
	top, rest, err := sslParseDER(der)
	if err != nil || len(rest) != 0 || top.tag != 16 {
		return nil
	}
	ads, err := sslDERChildren(top.content)
	if err != nil {
		return nil
	}
	var out []string
	for _, ad := range ads {
		parts, err := sslDERChildren(ad.content)
		if err != nil || len(parts) != 2 || parts[0].tag != 6 {
			continue
		}
		oid, err := sslDecodeOID(parts[0].content)
		if err != nil || oid != want {
			continue
		}
		loc := parts[1]
		if loc.class == 2 && loc.tag == 6 {
			out = append(out, string(loc.content))
		}
	}
	return out
}

func sslCRLDistributionPoints(der []byte) []string {
	if der == nil {
		return nil
	}
	top, rest, err := sslParseDER(der)
	if err != nil || len(rest) != 0 || top.tag != 16 {
		return nil
	}
	dps, err := sslDERChildren(top.content)
	if err != nil {
		return nil
	}
	var out []string
	for _, dp := range dps {
		if dp.tag != 16 {
			continue
		}
		parts, err := sslDERChildren(dp.content)
		if err != nil || len(parts) == 0 {
			continue
		}
		dpname := parts[0]
		if dpname.class != 2 || dpname.tag != 0 {
			continue
		}
		// DistributionPointName fullName is [0] GeneralNames. Depending on
		// the encoder the outer sequence is explicit in the content.
		content := dpname.content
		if inner, rest, err := sslParseDER(content); err == nil && len(rest) == 0 && inner.class == 2 && inner.tag == 0 {
			content = inner.content
		}
		if seq, rest, err := sslParseDER(content); err == nil && len(rest) == 0 && seq.class == 0 && seq.tag == 16 {
			content = seq.content
		}
		nodes, err := sslDERChildren(content)
		if err != nil {
			continue
		}
		for _, gn := range nodes {
			if gn.class == 2 && gn.tag == 6 {
				out = append(out, string(gn.content))
			}
		}
	}
	return out
}

func sslASN1TimeString(t time.Time) string {
	t = t.UTC()
	return fmt.Sprintf("%s %2d %02d:%02d:%02d %d GMT",
		t.Format("Jan"), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Year())
}

func sslSerialStringInfo(info *sslCertInfo) string {
	n := info.serial
	if n == nil || n.Sign() == 0 {
		return "00"
	}
	s := strings.ToUpper(new(big.Int).Abs(n).Text(16))
	if len(s)%2 != 0 {
		s = "0" + s
	}
	if n.Sign() < 0 {
		s = "-" + s
	}
	return s
}

func sslSerialString(cert *x509.Certificate) string {
	n := cert.SerialNumber
	if n == nil {
		return "00"
	}
	if n.Sign() == 0 {
		return "00"
	}
	s := strings.ToUpper(n.Text(16))
	if len(s)%2 != 0 {
		s = "0" + s
	}
	if n.Sign() < 0 {
		s = "-" + s
	}
	return s
}

func sslTupleOfStrings(ss []string) Value {
	vals := make([]Value, len(ss))
	for i, s := range ss {
		vals[i] = PyUnicode_FromString(s)
	}
	return PyTuple_Pack(vals...)
}

type sslCertInfo struct {
	rawSubject []byte
	rawIssuer  []byte
	version    int
	serial     *big.Int
	notBefore  time.Time
	notAfter   time.Time
	extensions map[string][]byte
}

func sslDecodeASN1Time(n *sslDERNode) (time.Time, error) {
	s := string(n.content)
	layout := ""
	if n.tag == 23 { // UTCTime
		layout = "060102150405Z07:00"
	} else if n.tag == 24 { // GeneralizedTime
		layout = "20060102150405Z07:00"
	} else {
		return time.Time{}, errors.New("not a time")
	}
	// time.Parse does not accept the RFC451 parentheses-free zone form used
	// here in all versions consistently; certificates use Z almost always.
	if strings.HasSuffix(s, "Z") {
		s = strings.TrimSuffix(s, "Z") + "+00:00"
	}
	layout = strings.Replace(layout, "Z07:00", "-07:00", 1)
	return time.Parse(layout, s)
}

func sslParseCertificateInfo(der []byte) (*sslCertInfo, error) {
	top, rest, err := sslParseDER(der)
	if err != nil || len(rest) != 0 || top.tag != 16 {
		return nil, errors.New("bad certificate")
	}
	topParts, err := sslDERChildren(top.content)
	if err != nil || len(topParts) < 1 || topParts[0].tag != 16 {
		return nil, errors.New("bad certificate")
	}
	tbs := topParts[0]
	parts, err := sslDERChildren(tbs.content)
	if err != nil || len(parts) < 6 {
		return nil, errors.New("bad tbs certificate")
	}
	idx := 0
	version := 1
	if parts[idx].class == 2 && parts[idx].tag == 0 {
		versions, err := sslDERChildren(parts[idx].content)
		if err != nil || len(versions) != 1 {
			return nil, errors.New("bad version")
		}
		version = sslDERInt(versions[0]) + 1
		idx++
	}
	if len(parts) < idx+6 || parts[idx].tag != 2 {
		return nil, errors.New("bad serial")
	}
	serial := new(big.Int).SetBytes(parts[idx].content)
	if len(parts[idx].content) != 0 && parts[idx].content[0]&0x80 != 0 {
		serial.Neg(serial)
	}
	idx++
	// signature algorithm
	idx++
	if idx >= len(parts) || parts[idx].tag != 16 {
		return nil, errors.New("bad issuer")
	}
	issuer := parts[idx].full
	idx++
	if idx >= len(parts) || parts[idx].tag != 16 {
		return nil, errors.New("bad validity")
	}
	validity, err := sslDERChildren(parts[idx].content)
	if err != nil || len(validity) != 2 {
		return nil, errors.New("bad validity")
	}
	notBefore, err := sslDecodeASN1Time(validity[0])
	if err != nil {
		return nil, err
	}
	notAfter, err := sslDecodeASN1Time(validity[1])
	if err != nil {
		return nil, err
	}
	idx++
	if idx >= len(parts) || parts[idx].tag != 16 {
		return nil, errors.New("bad subject")
	}
	subject := parts[idx].full
	idx++
	if idx >= len(parts) || parts[idx].tag != 16 {
		return nil, errors.New("bad public key")
	}
	idx++
	info := &sslCertInfo{
		rawSubject: append([]byte(nil), subject...),
		rawIssuer:  append([]byte(nil), issuer...),
		version:    version,
		serial:     serial,
		notBefore:  notBefore,
		notAfter:   notAfter,
		extensions: make(map[string][]byte),
	}
	for ; idx < len(parts); idx++ {
		p := parts[idx]
		if p.class != 2 || p.tag != 3 {
			continue
		}
		extseqs, err := sslDERChildren(p.content)
		if err != nil {
			continue
		}
		if len(extseqs) == 1 && extseqs[0].tag == 16 {
			exts, err := sslDERChildren(extseqs[0].content)
			if err != nil {
				continue
			}
			for _, ext := range exts {
				ep, err := sslDERChildren(ext.content)
				if err != nil || len(ep) < 2 {
					continue
				}
				oid, err := sslDecodeOID(ep[0].content)
				if err != nil {
					continue
				}
				val := ep[len(ep)-1]
				if val.tag == 4 {
					info.extensions[oid] = append([]byte(nil), val.content...)
				}
			}
		}
	}
	return info, nil
}

func sslFindInfoExtension(info *sslCertInfo, oid string) []byte {
	return info.extensions[oid]
}

// sslDecodeCertificate translates _decode_certificate of _ssl.c.
func sslDecodeCertificate(ts *ThreadState, cert *x509.Certificate) Value {
	info, err := sslParseCertificateInfo(cert.Raw)
	if err != nil {
		return NULL
	}
	return sslDecodeCertificateInfo(ts, info)
}

func sslDecodeCertificateInfo(ts *ThreadState, info *sslCertInfo) Value {
	d := PyDict_New()
	set := func(name string, v Value) bool {
		return PyDict_SetItemString(ts, d, name, v) == 0
	}
	subject, err := sslDecodeNameDER(ts, info.rawSubject)
	if err != nil || !set("subject", subject) {
		return NULL
	}
	issuer, err := sslDecodeNameDER(ts, info.rawIssuer)
	if err != nil || !set("issuer", issuer) {
		return NULL
	}
	if !set("version", MakeInt(int64(info.version))) ||
		!set("serialNumber", PyUnicode_FromString(sslSerialStringInfo(info))) ||
		!set("notBefore", PyUnicode_FromString(sslASN1TimeString(info.notBefore))) ||
		!set("notAfter", PyUnicode_FromString(sslASN1TimeString(info.notAfter))) {
		return NULL
	}

	if san := sslFindInfoExtension(info, "2.5.29.17"); san != nil {
		names, err := sslDecodeGeneralNames(ts, san)
		if err != nil {
			return NULL
		}
		if len(names) != 0 && !set("subjectAltName", PyTuple_Pack(names...)) {
			return NULL
		}
	}
	aia := sslFindInfoExtension(info, "1.3.6.1.5.5.7.1.1")
	if ocsp := sslAIAURIs(aia, "1.3.6.1.5.5.7.48.1"); len(ocsp) != 0 {
		if !set("OCSP", sslTupleOfStrings(ocsp)) {
			return NULL
		}
	}
	if issuers := sslAIAURIs(aia, "1.3.6.1.5.5.7.48.2"); len(issuers) != 0 {
		if !set("caIssuers", sslTupleOfStrings(issuers)) {
			return NULL
		}
	}
	crl := sslFindInfoExtension(info, "2.5.29.31")
	if points := sslCRLDistributionPoints(crl); len(points) != 0 {
		if !set("crlDistributionPoints", sslTupleOfStrings(points)) {
			return NULL
		}
	}
	return d
}

func sslPEMBlocksStrict(data []byte) ([]*pem.Block, error) {
	var blocks []*pem.Block
	for len(data) != 0 {
		start := bytes.Index(data, []byte("-----BEGIN "))
		if start < 0 {
			break
		}
		lineEnd := bytes.IndexByte(data[start:], '\n')
		if lineEnd < 0 {
			return nil, errors.New("truncated PEM header")
		}
		headerLine := strings.TrimSuffix(string(data[start:start+lineEnd]), "\r")
		if !strings.HasSuffix(headerLine, "-----") {
			return nil, errors.New("bad PEM header")
		}
		typ := strings.TrimSuffix(strings.TrimPrefix(headerLine, "-----BEGIN "), "-----")
		endMarker := "-----END " + typ + "-----"
		relEnd := bytes.Index(data[start+lineEnd:], []byte(endMarker))
		if relEnd < 0 {
			return nil, errors.New("missing PEM end marker")
		}
		contentStart := start + lineEnd + 1
		contentEnd := start + lineEnd + relEnd
		content := string(data[contentStart:contentEnd])
		inHeaders := true
		valid := true
		for _, line := range strings.Split(content, "\n") {
			line = strings.TrimSuffix(line, "\r")
			if line == "" {
				inHeaders = false
				continue
			}
			if inHeaders && strings.Contains(line, ":") {
				continue
			}
			inHeaders = false
			for _, c := range []byte(line) {
				if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '+' || c == '/' || c == '=') {
					valid = false
					break
				}
			}
			if !valid {
				break
			}
		}
		if !valid {
			return nil, errors.New("bad PEM base64")
		}
		afterEnd := contentEnd + len(endMarker)
		if nl := bytes.IndexByte(data[afterEnd:], '\n'); nl >= 0 {
			afterEnd += nl + 1
		} else {
			afterEnd = len(data)
		}
		block, _ := pem.Decode(data[start:afterEnd])
		if block == nil {
			return nil, errors.New("bad PEM block")
		}
		blocks = append(blocks, block)
		data = data[afterEnd:]
	}
	return blocks, nil
}

func sslParsePEMCertificateDER(data []byte) ([]byte, error) {
	blocks, err := sslPEMBlocksStrict(data)
	if err != nil {
		return nil, err
	}
	for _, block := range blocks {
		if block.Type == "CERTIFICATE" {
			return block.Bytes, nil
		}
	}
	return nil, errors.New("no PEM certificate")
}

func sslParsePEMCertificate(data []byte) (*x509.Certificate, error) {
	der, err := sslParsePEMCertificateDER(data)
	if err != nil {
		return nil, err
	}
	return x509.ParseCertificate(der)
}

func sslTestDecodeCert(ts *ThreadState, path string) Value {
	state := ssl_get_state(ts)
	if state == nil {
		return NULL
	}
	data, err := sandboxReadFile(ts, path)
	if err != nil {
		if errno, ok := sandboxErrno(err); ok {
			// orochi: a denial of the sandbox (sandbox.go).
			PyErr_SetFromErrnoWithFilenameObject(ts, PyExc_OSError, errno, PyUnicode_FromString(path))
			return NULL
		}
		PyErr_SetString(ts, sslErrorType(state, state.PySSLErrorObject), "Can't open file")
		return NULL
	}
	der, err := sslParsePEMCertificateDER(data)
	if err != nil {
		PyErr_SetString(ts, sslErrorType(state, state.PySSLErrorObject), "Error decoding PEM-encoded file")
		return NULL
	}
	info, infoerr := sslParseCertificateInfo(der)
	if infoerr != nil {
		PyErr_SetString(ts, sslErrorType(state, state.PySSLErrorObject), "Error decoding PEM-encoded file")
		return NULL
	}
	ret := sslDecodeCertificateInfo(ts, info)
	if ret.IsNULL() && PyErr_Occurred(ts) == nil {
		PyErr_SetString(ts, sslErrorType(state, state.PySSLErrorObject), "Error decoding PEM-encoded file")
	}
	return ret
}

func sslOIDTuple(info sslOIDInfo) Value {
	var oid Value
	if info.hasOID {
		oid = PyUnicode_FromString(info.oid)
	} else {
		oid = Py_None
	}
	return PyTuple_Pack(MakeInt(int64(info.nid)), PyUnicode_FromString(info.shortName), PyUnicode_FromString(info.longName), oid)
}

// sslParseOIDText parses the dotted-decimal text of an object identifier as
// OpenSSL's a2d_ASN1_OBJECT does: the arcs are separated by '.' or ' ' (one
// trailing separator is ignored, and an empty arc is 0), the first arc is at
// most 2 and, when it is below 2, the second is below 40. It returns the
// canonical text, or false when text is not an object identifier.
func sslParseOIDText(text string) (string, bool) {
	rest := text
	if strings.HasSuffix(rest, ".") || strings.HasSuffix(rest, " ") {
		rest = rest[:len(rest)-1]
	}
	var arcs []*big.Int
	start := 0
	for i := 0; i <= len(rest); i++ {
		if i < len(rest) && rest[i] != '.' && rest[i] != ' ' {
			if rest[i] < '0' || rest[i] > '9' {
				return "", false
			}
			continue
		}
		arc := new(big.Int)
		if i > start {
			arc.SetString(rest[start:i], 10)
		} else if len(arcs) == 0 {
			return "", false
		}
		if len(arcs) == 0 && rest[start] == '0' && i-start > 1 {
			return "", false
		}
		arcs = append(arcs, arc)
		start = i + 1
	}
	if len(arcs) < 2 || arcs[0].Cmp(big.NewInt(2)) > 0 {
		return "", false
	}
	if arcs[0].Cmp(big.NewInt(2)) < 0 && arcs[1].Cmp(big.NewInt(40)) >= 0 {
		return "", false
	}
	parts := make([]string, len(arcs))
	for i, arc := range arcs {
		parts[i] = arc.String()
	}
	return strings.Join(parts, "."), true
}

// sslTxt2Obj is _ssl_txt2obj_impl: OBJ_txt2obj(txt, name ? 0 : 1).
func sslTxt2Obj(ts *ThreadState, txt string, name bool) Value {
	var info sslOIDInfo
	ok := false
	if name {
		info, ok = sslOIDIndexes().byName[txt]
	}
	if !ok {
		oid, valid := sslParseOIDText(txt)
		if !valid {
			if len(txt) > 100 {
				txt = txt[:100]
			}
			PyErr_Format(ts, PyExc_ValueError, "unknown object '%s'", txt)
			return NULL
		}
		if info, ok = sslOIDIndexes().byOID[oid]; !ok {
			// A valid identifier that OpenSSL has no NID for: asn1obj2py
			// refuses a NID_undef object.
			PyErr_SetString(ts, PyExc_ValueError, "Unknown object")
			return NULL
		}
	}
	return sslOIDTuple(info)
}

// sslNid2Obj is _ssl_nid2obj_impl.
func sslNid2Obj(ts *ThreadState, nid int) Value {
	if nid < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "NID must be positive.")
		return NULL
	}
	if nid == 0 {
		// OBJ_nid2obj(NID_undef) is the undefined object, which asn1obj2py
		// refuses.
		PyErr_SetString(ts, PyExc_ValueError, "Unknown object")
		return NULL
	}
	info, exists := sslNID2Info(nid)
	if !exists {
		PyErr_Format(ts, PyExc_ValueError, "unknown NID %i", nid)
		return NULL
	}
	return sslOIDTuple(info)
}

func sslGetDefaultVerifyPaths(ts *ThreadState, self Value) Value {
	// X509_get_default_cert_file_env and friends; the paths are chosen at
	// run time (see sslOpenSSLDefaultPaths).
	cafile, capath := sslOpenSSLDefaultPaths()
	return PyTuple_Pack(
		PyUnicode_FromString("SSL_CERT_FILE"), PyUnicode_FromString(cafile),
		PyUnicode_FromString("SSL_CERT_DIR"), PyUnicode_FromString(capath),
	)
}

func sslCanonicalIP(s string) string {
	if ip := net.ParseIP(s); ip != nil {
		return ip.String()
	}
	return s
}
