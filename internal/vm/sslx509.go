//go:build !orochi_nossl

// This file is a translation to Go, with changes, of parts of these files of
// OpenSSL 3.6:
//   crypto/x509/v3_purp.c
//     Copyright 1999-2025 The OpenSSL Project Authors. All Rights Reserved.
//   crypto/x509/x509_cmp.c
//     Copyright 1995-2025 The OpenSSL Project Authors. All Rights Reserved.
//   crypto/x509/x509_set.c
//     Copyright 1995-2025 The OpenSSL Project Authors. All Rights Reserved.
//   include/openssl/x509v3.h.in
//     Copyright 1999-2025 The OpenSSL Project Authors. All Rights Reserved.
//   crypto/x509/x_x509.c
//   crypto/x509/v3_genn.c
//   crypto/asn1/tasn_dec.c
//   crypto/asn1/a_int.c
//   crypto/asn1/a_verify.c
//   crypto/bn/bn_lib.c
//   crypto/ec/ec_ameth.c
//   crypto/objects/obj_xref.h
//   crypto/rsa/rsa_lib.c
//     Copyright The OpenSSL Project Authors
// Licensed under the Apache License 2.0; its text is in section 3.9 of
// THIRD_PARTY_NOTICES.md.

// The certificate object of OpenSSL 3.6's verifier: the parts of an X509
// that d2i_X509 (crypto/x509/x_x509.c, through the templates of
// crypto/asn1/tasn_dec.c) decodes, the extension cache of
// crypto/x509/v3_purp.c (ossl_x509v3_cache_extensions, setup_dp,
// setup_crldp, X509_supported_extension, check_sig_alg_match, check_ca,
// check_ssl_ca, the purpose checks, X509_check_purpose, X509_check_issued,
// ossl_x509_likely_issued, ossl_x509_signing_allowed, X509_check_akid), the
// signature information of crypto/x509/x509_set.c (x509_sig_info_init), the
// comparisons of crypto/x509/x509_cmp.c (X509_cmp, X509_subject_name_cmp,
// X509_issuer_name_cmp), X509_self_signed and X509_verify, and the security
// bits of public keys (EVP_PKEY_get_security_bits:
// ossl_ifc_ffc_compute_security_bits of crypto/rsa/rsa_lib.c,
// BN_security_bits of crypto/bn/bn_lib.c and the EC and ECX key methods).
// sslx509store.go keeps these objects in a store and sslx509vfy.go verifies
// chains of them.
//
// orochi: how this differs from OpenSSL:
//   - The DER is read by sslParseDER (sslcert.go) and the primitive
//     decoders of sslx509asn1.go, not by OpenSSL's template decoder; each
//     decoder below says which template it follows. Lengths must be
//     definite: OpenSSL also takes the BER indefinite length form in
//     constructed elements.
//   - The SubjectPublicKeyInfo must be DER where Go's
//     x509.ParsePKIXPublicKey reads it: d2i refuses a public key BIT STRING
//     in constructed form, which OpenSSL collects.
//   - Certificates the peer sends are first parsed by crypto/tls with Go's
//     x509.ParseCertificate, which refuses certificates OpenSSL decodes
//     (for example a malformed or duplicated basicConstraints, keyUsage or
//     subjectAltName extension, or a negative serial number); crypto/tls
//     ends such a handshake before the verifier sees the certificate.
//   - Public keys and signatures use Go's crypto packages. A key Go cannot
//     use for verification (RSA-PSS keys with an MGF1 hash other than the
//     signature hash, Ed448, EC keys on curves other than P-224, P-256,
//     P-384 and P-521, keys with explicit EC parameters, RSA moduli below
//     1024 bits that Go refuses) makes the signature check fail where
//     OpenSSL would verify it. The key still has its type and size for the
//     security level checks.
//   - EVP_PKEY_get_security_bits of DH, X25519/X448 and SM2 keys follows
//     the OpenSSL key methods; keys of other algorithms have none (pkey is
//     NULL), as for an algorithm OpenSSL does not know.

package vm

import (
	"bytes"
	"crypto"
	"crypto/dsa"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"errors"
	"math/big"
	"strconv"
	"strings"

	_ "crypto/md5"
	_ "crypto/sha256"
	_ "crypto/sha3"
	_ "crypto/sha512"
)

// include/openssl/x509v3.h.in
const (
	exflagBCONS          = 0x1
	exflagKUSAGE         = 0x2
	exflagXKUSAGE        = 0x4
	exflagNSCERT         = 0x8
	exflagCA             = 0x10
	exflagSI             = 0x20
	exflagV1             = 0x40
	exflagINVALID        = 0x80
	exflagSET            = 0x100
	exflagCRITICAL       = 0x200
	exflagPROXY          = 0x400
	exflagINVALIDPOLICY  = 0x800
	exflagFRESHEST       = 0x1000
	exflagSS             = 0x2000
	exflagBCONSCRITICAL  = 0x10000
	exflagAKIDCRITICAL   = 0x20000
	exflagSKIDCRITICAL   = 0x40000
	exflagSANCRITICAL    = 0x80000
	exflagNOFINGERPRINT  = 0x100000
	kuDigitalSignature   = 0x0080
	kuNonRepudiation     = 0x0040
	kuKeyEncipherment    = 0x0020
	kuDataEncipherment   = 0x0010
	kuKeyAgreement       = 0x0008
	kuKeyCertSign        = 0x0004
	kuCRLSign            = 0x0002
	kuEncipherOnly       = 0x0001
	kuDecipherOnly       = 0x8000
	nsSSLClient          = 0x80
	nsSSLServer          = 0x40
	nsSMIME              = 0x20
	nsObjsign            = 0x10
	nsSSLCA              = 0x04
	nsSMIMECA            = 0x02
	nsObjsignCA          = 0x01
	nsAnyCA              = nsSSLCA | nsSMIMECA | nsObjsignCA
	xkuSSLServer         = 0x1
	xkuSSLClient         = 0x2
	xkuSMIME             = 0x4
	xkuCodeSign          = 0x8
	xkuSGC               = 0x10
	xkuOCSPSign          = 0x20
	xkuTimestamp         = 0x40
	xkuDVCS              = 0x80
	xkuAnyEKU            = 0x100
	x509PurposeSSLClient = 1
	x509PurposeSSLServer = 2
	x509TrustDefault     = 0
	x509TrustCompat      = 1
	x509TrustSSLClient   = 2
	x509TrustSSLServer   = 3
	x509TrustTrusted     = 1
	x509TrustRejected    = 2
	x509TrustUntrusted   = 3
	x509TrustNoSSCompat  = 1 << 2 // X509_TRUST_NO_SS_COMPAT
	x509TrustDoSSCompat  = 1 << 3 // X509_TRUST_DO_SS_COMPAT
	x509TrustOKAnyEKU    = 1 << 4 // X509_TRUST_OK_ANY_EKU
	x509PurposeCRLSign   = 6
	x509SigInfoValid     = 0x1
	x509SigInfoTLS       = 0x2
	crldpAllReasons      = 0x807f
	sslV_ASN1_NEG        = 0x100
)

// The object identifiers the verifier looks at.
const (
	oidBasicConstraints  = "2.5.29.19"
	oidKeyUsage          = "2.5.29.15"
	oidExtKeyUsage       = "2.5.29.37"
	oidSubjectKeyID      = "2.5.29.14"
	oidAuthorityKeyID    = "2.5.29.35"
	oidSubjectAltName    = "2.5.29.17"
	oidIssuerAltName     = "2.5.29.18"
	oidNameConstraints   = "2.5.29.30"
	oidCRLDistPoints     = "2.5.29.31"
	oidCertPolicies      = "2.5.29.32"
	oidPolicyMappings    = "2.5.29.33"
	oidPolicyConstraints = "2.5.29.36"
	oidInhibitAnyPolicy  = "2.5.29.54"
	oidFreshestCRL       = "2.5.29.46"
	oidNSCertType        = "2.16.840.1.113730.1.1"
	oidProxyCertInfo     = "1.3.6.1.5.5.7.1.14"
	oidIPAddrBlock       = "1.3.6.1.5.5.7.1.7"
	oidASID              = "1.3.6.1.5.5.7.1.8"
	oidOCSPNoCheck       = "1.3.6.1.5.5.7.48.1.5"
	oidCRLNumber         = "2.5.29.20"
	oidDeltaCRL          = "2.5.29.27"
	oidIssuingDistPoint  = "2.5.29.28"
	oidCRLReason         = "2.5.29.21"
	oidCertIssuer        = "2.5.29.29"
	oidInvalidityDate    = "2.5.29.24"
	oidAnyExtendedKU     = "2.5.29.37.0"
	oidEmailAddress      = "1.2.840.113549.1.9.1"
	oidCommonName        = "2.5.4.3"
)

// sslASN1Integer is an ASN1_INTEGER: the magnitude, big-endian with no
// leading zero octets (one zero octet for zero), and the sign in its type.
type sslASN1Integer struct {
	typ int // 2 (V_ASN1_INTEGER) or 2|V_ASN1_NEG
	mag []byte
}

// sslC2iASN1Integer is ossl_c2i_ASN1_INTEGER (crypto/asn1/a_int.c): the
// content octets of an INTEGER, refused when empty or padded with a
// redundant leading octet.
func sslC2iASN1Integer(content []byte) (sslASN1Integer, bool) {
	if len(content) == 0 {
		return sslASN1Integer{}, false // ASN1_R_ILLEGAL_ZERO_CONTENT
	}
	if len(content) > 1 && (content[0] == 0 && content[1]&0x80 == 0 || content[0] == 0xff && content[1]&0x80 != 0) {
		return sslASN1Integer{}, false // ASN1_R_ILLEGAL_PADDING
	}
	v := new(big.Int).SetBytes(content)
	typ := 2
	if content[0]&0x80 != 0 {
		v.Sub(v, new(big.Int).Lsh(big.NewInt(1), uint(len(content)*8)))
		v.Neg(v)
		typ |= sslV_ASN1_NEG
	}
	mag := v.Bytes()
	if len(mag) == 0 {
		mag = []byte{0}
	}
	return sslASN1Integer{typ: typ, mag: mag}, true
}

// sslASN1StringCmp is ASN1_STRING_cmp: length, then the octets, then the
// type.
func sslASN1StringCmp(atyp int, a []byte, btyp int, b []byte) int {
	if len(a) != len(b) {
		return len(a) - len(b)
	}
	if c := bytes.Compare(a, b); c != 0 {
		return c
	}
	return atyp - btyp
}

// sslASN1IntegerCmp is ASN1_INTEGER_cmp.
func sslASN1IntegerCmp(x, y sslASN1Integer) int {
	neg := x.typ & sslV_ASN1_NEG
	if neg != y.typ&sslV_ASN1_NEG {
		if neg != 0 {
			return -1
		}
		return 1
	}
	ret := sslASN1StringCmp(x.typ, x.mag, y.typ, y.mag)
	if neg != 0 {
		return -ret
	}
	return ret
}

// sslX509Algor is an X509_ALGOR: the algorithm, and its parameters as
// their encoding (for the key and signature decoders) and as the ASN1_TYPE
// they decode to (both nil when absent).
type sslX509Algor struct {
	oid    string
	params []byte
	param  *sslASN1Type
}

// sslX509AlgorCmp is X509_ALGOR_cmp: the algorithm, then the parameters
// (ASN1_TYPE_cmp; absent parameters differ from any present ones).
func sslX509AlgorCmp(a, b sslX509Algor) int {
	if a.oid != b.oid {
		return 1
	}
	if a.param == nil && b.param == nil {
		return 0
	}
	return sslASN1TypeCmp(a.param, b.param)
}

// sslD2iX509Algor decodes an X509_ALGOR: SEQUENCE { algorithm OBJECT
// IDENTIFIER, parameter ANY OPTIONAL }.
func sslD2iX509Algor(n *sslDERNode) (sslX509Algor, bool) {
	if n.class != 0 || n.tag != 16 || !n.constructed {
		return sslX509Algor{}, false
	}
	parts, err := sslDERChildren(n.content)
	if err != nil || len(parts) < 1 || len(parts) > 2 || !sslIsUniversal(parts[0], sslV_ASN1_OBJECT) {
		return sslX509Algor{}, false
	}
	oid, _, ok := sslD2iASN1Object(parts[0])
	if !ok {
		return sslX509Algor{}, false
	}
	a := sslX509Algor{oid: oid}
	if len(parts) == 2 {
		if a.param, ok = sslD2iASN1Any(parts[1]); !ok {
			return sslX509Algor{}, false
		}
		a.params = parts[1].full
	}
	return a, true
}

// sslASN1Time is an ASN1_TIME as decoded: UTCTime or GeneralizedTime and
// its content octets, checked only when used (ASN1_TIME_to_tm).
type sslASN1Time struct {
	typ  int
	data []byte
}

// sslD2iASN1Time decodes an ASN1_TIME, the MSTRING of B_ASN1_TIME.
func sslD2iASN1Time(n *sslDERNode) (sslASN1Time, bool) {
	s, ok := sslD2iASN1MString(n, sslB_ASN1_TIME)
	if !ok {
		return sslASN1Time{}, false
	}
	return sslASN1Time{typ: s.typ, data: s.data}, true
}

// sslX509Ext is an X509_EXTENSION.
type sslX509Ext struct {
	oid      string
	critical bool
	value    []byte
}

// sslD2iExtensions decodes Extensions (SEQUENCE SIZE (1..MAX) OF Extension;
// OpenSSL also takes an empty one, and does not check the form of the
// SEQUENCE OF). An X509_EXTENSION is SEQUENCE { extnID OBJECT IDENTIFIER,
// critical BOOLEAN DEFAULT FALSE, extnValue OCTET STRING }.
func sslD2iExtensions(n *sslDERNode) ([]sslX509Ext, bool) {
	if n.class != 0 || n.tag != 16 {
		return nil, false
	}
	items, err := sslDERChildren(n.content)
	if err != nil {
		return nil, false
	}
	exts := make([]sslX509Ext, 0, len(items))
	for _, it := range items {
		if it.class != 0 || it.tag != 16 || !it.constructed {
			return nil, false
		}
		parts, err := sslDERChildren(it.content)
		if err != nil || len(parts) < 2 || len(parts) > 3 || !sslIsUniversal(parts[0], sslV_ASN1_OBJECT) {
			return nil, false
		}
		oid, _, ok := sslD2iASN1Object(parts[0])
		if !ok {
			return nil, false
		}
		ext := sslX509Ext{oid: oid}
		v := parts[len(parts)-1]
		if len(parts) == 3 {
			if !sslIsUniversal(parts[1], sslV_ASN1_BOOLEAN) {
				return nil, false
			}
			b, ok := sslD2iASN1Primitive(parts[1], sslV_ASN1_BOOLEAN)
			if !ok {
				return nil, false
			}
			ext.critical = b.data[0] != 0
		}
		if !sslIsUniversal(v, sslV_ASN1_OCTET_STRING) {
			return nil, false
		}
		value, ok := sslD2iASN1Primitive(v, sslV_ASN1_OCTET_STRING)
		if !ok {
			return nil, false
		}
		ext.value = value.data
		exts = append(exts, ext)
	}
	return exts, true
}

// sslX509GetExt is the lookup part of X509V3_get_d2i: the extension of the
// object and i, which is -1 when there is none and -2 when there is more
// than one (and OpenSSL returns NULL), else the criticality.
func sslX509GetExt(exts []sslX509Ext, oid string) (*sslX509Ext, int) {
	var found *sslX509Ext
	for k := range exts {
		if exts[k].oid == oid {
			if found != nil {
				return nil, -2
			}
			found = &exts[k]
		}
	}
	if found == nil {
		return nil, -1
	}
	if found.critical {
		return found, 1
	}
	return found, 0
}

// sslX509GetExtByOID is X509_get_ext_by_NID(x, nid, -1) >= 0.
func sslX509HasExt(exts []sslX509Ext, oid string) bool {
	for _, e := range exts {
		if e.oid == oid {
			return true
		}
	}
	return false
}

// The decoders of the extension values (X509V3_EXT_d2i with the item of
// the extension method). Like ASN1_item_d2i they ignore octets after the
// value. ok false is a NULL result.

func sslExtTop(value []byte) (*sslDERNode, bool) {
	n, _, err := sslParseDER(value)
	if err != nil {
		return nil, false
	}
	return n, true
}

// sslBasicConstraints is BASIC_CONSTRAINTS.
type sslBasicConstraints struct {
	ca      bool
	pathlen *sslASN1Integer
}

func sslD2iBasicConstraints(value []byte) (*sslBasicConstraints, bool) {
	n, ok := sslExtTop(value)
	if !ok || n.class != 0 || n.tag != 16 || !n.constructed {
		return nil, false
	}
	parts, err := sslDERChildren(n.content)
	if err != nil {
		return nil, false
	}
	bc := &sslBasicConstraints{}
	i := 0
	if i < len(parts) && parts[i].class == 0 && parts[i].tag == 1 {
		if parts[i].constructed || len(parts[i].content) != 1 {
			return nil, false
		}
		bc.ca = parts[i].content[0] != 0
		i++
	}
	if i < len(parts) && parts[i].class == 0 && parts[i].tag == 2 {
		v, ok := sslD2iASN1Integer(parts[i], sslV_ASN1_INTEGER)
		if !ok {
			return nil, false
		}
		bc.pathlen = &v
		i++
	}
	if i != len(parts) {
		return nil, false
	}
	return bc, true
}

// sslD2iBitStringExt decodes an ASN1_BIT_STRING value (keyUsage,
// nsCertType): its octets with the unused bits cleared.
func sslD2iBitStringExt(value []byte) ([]byte, bool) {
	n, ok := sslExtTop(value)
	if !ok || !sslIsUniversal(n, sslV_ASN1_BIT_STRING) {
		return nil, false
	}
	s, ok := sslD2iASN1Primitive(n, sslV_ASN1_BIT_STRING)
	return s.data, ok
}

// sslD2iOctetStringExt decodes an ASN1_OCTET_STRING value
// (subjectKeyIdentifier).
func sslD2iOctetStringExt(value []byte) ([]byte, bool) {
	n, ok := sslExtTop(value)
	if !ok || !sslIsUniversal(n, sslV_ASN1_OCTET_STRING) {
		return nil, false
	}
	s, ok := sslD2iASN1Primitive(n, sslV_ASN1_OCTET_STRING)
	return s.data, ok
}

// sslD2iEKU decodes EXTENDED_KEY_USAGE, a SEQUENCE OF OBJECT IDENTIFIER
// (whose form is not checked).
func sslD2iEKU(value []byte) ([]string, bool) {
	n, ok := sslExtTop(value)
	if !ok || !sslIsUniversal(n, sslV_ASN1_SEQUENCE) {
		return nil, false
	}
	parts, err := sslDERChildren(n.content)
	if err != nil {
		return nil, false
	}
	oids := make([]string, 0, len(parts))
	for _, p := range parts {
		if !sslIsUniversal(p, sslV_ASN1_OBJECT) {
			return nil, false
		}
		oid, _, ok := sslD2iASN1Object(p)
		if !ok {
			return nil, false
		}
		oids = append(oids, oid)
	}
	return oids, true
}

// sslX509GeneralName is a GENERAL_NAME (crypto/x509/v3_genn.c): its type
// and, by type, what OpenSSL keeps of the value.
type sslX509GeneralName struct {
	typ         int
	data        []byte             // rfc822Name, dNSName, URI: the IA5String; iPAddress: the OCTET STRING; registeredID: the content octets of the OBJECT IDENTIFIER
	x400        []byte             // x400Address: the encoding of the element, which ASN1_SEQUENCE keeps whole
	dirnEntries []sslX509NameEntry // directoryName
	dirnCanon   []byte
	otherOID    string       // otherName: type-id
	otherValue  *sslASN1Type // otherName: value
	ediAssigner *sslASN1String
	ediParty    sslASN1String
}

// sslD2iGeneralName decodes one GeneralName, the CHOICE of the
// GENERAL_NAME template, whose alternatives have context-specific tags.
func sslD2iGeneralName(el *sslDERNode) (sslX509GeneralName, bool) {
	gen := sslX509GeneralName{typ: el.tag}
	if el.class != 2 {
		return gen, false // ASN1_R_NO_MATCHING_CHOICE_TYPE
	}
	// explicit is the inner element of an EXPLICIT tag, which must be
	// constructed and hold exactly one element.
	explicit := func(n *sslDERNode) (*sslDERNode, bool) {
		if !n.constructed {
			return nil, false // ASN1_R_EXPLICIT_TAG_NOT_CONSTRUCTED
		}
		inner, rest, err := sslParseDER(n.content)
		if err != nil || len(rest) != 0 {
			return nil, false // ASN1_R_EXPLICIT_LENGTH_MISMATCH
		}
		return inner, true
	}
	switch el.tag {
	case genOtherName:
		// [0] IMPLICIT OTHERNAME: SEQUENCE { type-id OBJECT IDENTIFIER,
		// value [0] EXPLICIT ANY }
		if !el.constructed {
			return gen, false // ASN1_R_SEQUENCE_NOT_CONSTRUCTED
		}
		parts, err := sslDERChildren(el.content)
		if err != nil || len(parts) != 2 || !sslIsUniversal(parts[0], sslV_ASN1_OBJECT) || parts[1].class != 2 || parts[1].tag != 0 {
			return gen, false
		}
		oid, _, ok := sslD2iASN1Object(parts[0])
		if !ok {
			return gen, false
		}
		inner, ok := explicit(parts[1])
		if !ok {
			return gen, false
		}
		if gen.otherValue, ok = sslD2iASN1Any(inner); !ok {
			return gen, false
		}
		gen.otherOID = oid
	case genEmail, genDNS, genURI:
		// [1], [2], [6] IMPLICIT IA5String
		s, ok := sslD2iASN1Primitive(el, sslV_ASN1_IA5STRING)
		if !ok {
			return gen, false
		}
		gen.data = s.data
	case genX400:
		// [3] IMPLICIT ASN1_SEQUENCE
		s, ok := sslD2iASN1Primitive(el, sslV_ASN1_SEQUENCE)
		if !ok {
			return gen, false
		}
		gen.x400 = s.data
	case genDirName:
		// [4] EXPLICIT Name
		inner, ok := explicit(el)
		if !ok {
			return gen, false
		}
		if gen.dirnEntries, gen.dirnCanon, ok = sslD2iX509Name(inner); !ok {
			return gen, false
		}
	case genEDIParty:
		// [5] IMPLICIT EDIPARTYNAME: SEQUENCE { nameAssigner [0] EXPLICIT
		// DirectoryString OPTIONAL, partyName [1] EXPLICIT DirectoryString }
		if !el.constructed {
			return gen, false // ASN1_R_SEQUENCE_NOT_CONSTRUCTED
		}
		parts, err := sslDERChildren(el.content)
		if err != nil {
			return gen, false
		}
		dirString := func(n *sslDERNode) (sslASN1String, bool) {
			inner, ok := explicit(n)
			if !ok {
				return sslASN1String{}, false
			}
			return sslD2iASN1MString(inner, sslB_ASN1_DIRECTORYSTRING)
		}
		i := 0
		if i < len(parts) && parts[i].class == 2 && parts[i].tag == 0 {
			s, ok := dirString(parts[i])
			if !ok {
				return gen, false
			}
			gen.ediAssigner = &s
			i++
		}
		if i >= len(parts) || parts[i].class != 2 || parts[i].tag != 1 {
			return gen, false // ASN1_R_FIELD_MISSING, ASN1_R_WRONG_TAG
		}
		s, ok := dirString(parts[i])
		if !ok {
			return gen, false
		}
		gen.ediParty = s
		if i+1 != len(parts) {
			return gen, false // ASN1_R_SEQUENCE_LENGTH_MISMATCH
		}
	case genIPAdd:
		// [7] IMPLICIT OCTET STRING
		s, ok := sslD2iASN1Primitive(el, sslV_ASN1_OCTET_STRING)
		if !ok {
			return gen, false
		}
		gen.data = s.data
	case genRID:
		// [8] IMPLICIT OBJECT IDENTIFIER
		_, content, ok := sslD2iASN1Object(el)
		if !ok {
			return gen, false
		}
		gen.data = content
	default:
		return gen, false // ASN1_R_NO_MATCHING_CHOICE_TYPE
	}
	return gen, true
}

// sslD2iGeneralNamesNode decodes GENERAL_NAMES (SEQUENCE OF GeneralName,
// whose form is not checked) from its node.
func sslD2iGeneralNamesNode(n *sslDERNode) ([]sslX509GeneralName, bool) {
	if n.class != 0 || n.tag != 16 {
		return nil, false
	}
	return sslD2iGeneralNamesContent(n.content)
}

func sslD2iGeneralNamesContent(content []byte) ([]sslX509GeneralName, bool) {
	parts, err := sslDERChildren(content)
	if err != nil {
		return nil, false
	}
	gens := make([]sslX509GeneralName, 0, len(parts))
	for _, p := range parts {
		g, ok := sslD2iGeneralName(p)
		if !ok {
			return nil, false
		}
		gens = append(gens, g)
	}
	return gens, true
}

func sslD2iGeneralNames(value []byte) ([]sslX509GeneralName, bool) {
	n, ok := sslExtTop(value)
	if !ok {
		return nil, false
	}
	return sslD2iGeneralNamesNode(n)
}

// sslAuthorityKeyID is AUTHORITY_KEYID.
type sslAuthorityKeyID struct {
	keyid  []byte
	hasKey bool
	issuer []sslX509GeneralName
	hasIss bool
	serial *sslASN1Integer
}

func sslD2iAKID(value []byte) (*sslAuthorityKeyID, bool) {
	n, ok := sslExtTop(value)
	if !ok || n.class != 0 || n.tag != 16 || !n.constructed {
		return nil, false
	}
	parts, err := sslDERChildren(n.content)
	if err != nil {
		return nil, false
	}
	a := &sslAuthorityKeyID{}
	i := 0
	if i < len(parts) && parts[i].class == 2 && parts[i].tag == 0 {
		// keyIdentifier [0] IMPLICIT OCTET STRING
		s, ok := sslD2iASN1Primitive(parts[i], sslV_ASN1_OCTET_STRING)
		if !ok {
			return nil, false
		}
		a.keyid, a.hasKey = s.data, true
		i++
	}
	if i < len(parts) && parts[i].class == 2 && parts[i].tag == 1 {
		// authorityCertIssuer [1] IMPLICIT GeneralNames
		gens, ok := sslD2iGeneralNamesContent(parts[i].content)
		if !ok {
			return nil, false
		}
		a.issuer, a.hasIss = gens, true
		i++
	}
	if i < len(parts) && parts[i].class == 2 && parts[i].tag == 2 {
		// authorityCertSerialNumber [2] IMPLICIT INTEGER
		v, ok := sslD2iASN1Integer(parts[i], sslV_ASN1_INTEGER)
		if !ok {
			return nil, false
		}
		a.serial = &v
		i++
	}
	if i != len(parts) {
		return nil, false
	}
	return a, true
}

// sslDistPointName is DIST_POINT_NAME: type 0 is fullname, type 1
// nameRelativeToCRLIssuer; dpnameCanon is the canonical encoding of the
// full name DIST_POINT_set_dpname builds for type 1, nil where it has
// none.
type sslDistPointName struct {
	typ         int
	fullname    []sslX509GeneralName
	relative    []sslX509NameEntry
	dpnameCanon []byte
}

// sslDistPoint is DIST_POINT with the cached dp_reasons.
type sslDistPoint struct {
	distpoint *sslDistPointName
	reasons   []byte
	hasReason bool
	crlIssuer []sslX509GeneralName
	dpReasons int
}

func sslD2iDistPointName(n *sslDERNode) (*sslDistPointName, bool) {
	// DistributionPointName ::= CHOICE { fullName [0] IMPLICIT GeneralNames,
	// nameRelativeToCRLIssuer [1] IMPLICIT RelativeDistinguishedName }, an
	// IMPLICIT SEQUENCE OF and SET OF whose form is not checked
	if n.class != 2 {
		return nil, false
	}
	switch n.tag {
	case 0:
		gens, ok := sslD2iGeneralNamesContent(n.content)
		if !ok {
			return nil, false
		}
		return &sslDistPointName{typ: 0, fullname: gens}, true
	case 1:
		entries, ok := sslD2iX509NameEntrySet(n.content, 0)
		if !ok {
			return nil, false
		}
		return &sslDistPointName{typ: 1, relative: entries}, true
	}
	return nil, false // ASN1_R_NO_MATCHING_CHOICE_TYPE
}

func sslD2iDistPoint(n *sslDERNode) (*sslDistPoint, bool) {
	if n.class != 0 || n.tag != 16 || !n.constructed {
		return nil, false
	}
	parts, err := sslDERChildren(n.content)
	if err != nil {
		return nil, false
	}
	dp := &sslDistPoint{}
	i := 0
	if i < len(parts) && parts[i].class == 2 && parts[i].tag == 0 {
		// distributionPoint [0] EXPLICIT DistributionPointName
		inner, rest, err := sslParseDER(parts[i].content)
		if err != nil || len(rest) != 0 || !parts[i].constructed {
			return nil, false
		}
		dpn, ok := sslD2iDistPointName(inner)
		if !ok {
			return nil, false
		}
		dp.distpoint = dpn
		i++
	}
	if i < len(parts) && parts[i].class == 2 && parts[i].tag == 1 {
		// reasons [1] IMPLICIT BIT STRING
		bits, ok := sslD2iASN1Primitive(parts[i], sslV_ASN1_BIT_STRING)
		if !ok {
			return nil, false
		}
		dp.reasons, dp.hasReason = bits.data, true
		i++
	}
	if i < len(parts) && parts[i].class == 2 && parts[i].tag == 2 {
		// cRLIssuer [2] IMPLICIT GeneralNames
		gens, ok := sslD2iGeneralNamesContent(parts[i].content)
		if !ok {
			return nil, false
		}
		dp.crlIssuer = gens
		i++
	}
	if i != len(parts) {
		return nil, false
	}
	return dp, true
}

// sslD2iCRLDistPoints decodes CRL_DIST_POINTS, a SEQUENCE OF DIST_POINT
// (whose form is not checked).
func sslD2iCRLDistPoints(value []byte) ([]*sslDistPoint, bool) {
	n, ok := sslExtTop(value)
	if !ok || !sslIsUniversal(n, sslV_ASN1_SEQUENCE) {
		return nil, false
	}
	parts, err := sslDERChildren(n.content)
	if err != nil {
		return nil, false
	}
	out := make([]*sslDistPoint, 0, len(parts))
	for _, p := range parts {
		dp, ok := sslD2iDistPoint(p)
		if !ok {
			return nil, false
		}
		out = append(out, dp)
	}
	return out, true
}

// sslDistPointSetDpname is DIST_POINT_set_dpname: for a
// nameRelativeToCRLIssuer, the full name is iname with the entries of the
// RDN added after its last entry, X509_NAME_add_entry with loc -1 making
// each a new RDN of its own; false where its canonical encoding fails.
func sslDistPointSetDpname(dpn *sslDistPointName, iname []sslX509NameEntry) bool {
	if dpn == nil || dpn.typ != 1 {
		return true
	}
	dpn.dpnameCanon = nil
	entries := append([]sslX509NameEntry{}, iname...)
	for _, ne := range dpn.relative {
		ne.set = 0
		if len(entries) != 0 {
			ne.set = entries[len(entries)-1].set + 1
		}
		entries = append(entries, ne)
	}
	canon, ok := sslX509NameCanonEntries(entries)
	if !ok {
		return false
	}
	dpn.dpnameCanon = canon
	return true
}

// sslProxyCertInfo is the part of PROXY_CERT_INFO_EXTENSION the cache uses.
type sslProxyCertInfo struct {
	pathlen *sslASN1Integer
}

func sslD2iProxyCertInfo(value []byte) (*sslProxyCertInfo, bool) {
	n, ok := sslExtTop(value)
	if !ok || n.class != 0 || n.tag != 16 || !n.constructed {
		return nil, false
	}
	parts, err := sslDERChildren(n.content)
	if err != nil || len(parts) < 1 {
		return nil, false
	}
	pci := &sslProxyCertInfo{}
	i := 0
	if parts[i].class == 0 && parts[i].tag == 2 {
		v, ok := sslD2iASN1Integer(parts[i], sslV_ASN1_INTEGER)
		if !ok {
			return nil, false
		}
		pci.pathlen = &v
		i++
	}
	// proxyPolicy PROXY_POLICY ::= SEQUENCE { policyLanguage OID, policy OCTET STRING OPTIONAL }
	if i != len(parts)-1 || parts[i].class != 0 || parts[i].tag != 16 || !parts[i].constructed {
		return nil, false
	}
	pp, err := sslDERChildren(parts[i].content)
	if err != nil || len(pp) < 1 || len(pp) > 2 || !sslIsUniversal(pp[0], sslV_ASN1_OBJECT) {
		return nil, false
	}
	if _, _, ok := sslD2iASN1Object(pp[0]); !ok {
		return nil, false
	}
	if len(pp) == 2 {
		if !sslIsUniversal(pp[1], sslV_ASN1_OCTET_STRING) {
			return nil, false
		}
		if _, ok := sslD2iASN1Primitive(pp[1], sslV_ASN1_OCTET_STRING); !ok {
			return nil, false
		}
	}
	return pci, true
}

// sslPKey is the part of an EVP_PKEY the verifier uses: the key type
// (OpenSSL's key management name), the key for Go's crypto, and the sizes
// for EVP_PKEY_get_security_bits.
type sslPKey struct {
	typ           string // "RSA", "RSA-PSS", "EC", "DSA", "ED25519", "ED448", "X25519", "X448", "DH", "SM2"
	key           any    // *rsa.PublicKey, *ecdsa.PublicKey, ed25519.PublicKey, *dsa.PublicKey or nil
	bits          int    // RSA/DSA/DH modulus bits, EC order bits
	qbits         int    // DSA/DH subgroup bits, -1 when unknown
	explicitCurve bool   // EC key decoded from explicit parameters
	curve         string // the named curve of an EC key (object identifier)
}

// The EC named curves OpenSSL knows, by the bits of the order of their
// group (EC_GROUP_order_bits); Go can verify with the first four.
var sslECCurveOrderBits = map[string]int{
	"1.3.132.0.33":          224, // secp224r1
	"1.2.840.10045.3.1.7":   256, // prime256v1
	"1.3.132.0.34":          384, // secp384r1
	"1.3.132.0.35":          521, // secp521r1
	"1.2.840.10045.3.1.1":   192, // prime192v1
	"1.3.132.0.10":          256, // secp256k1
	"1.3.132.0.31":          192, // secp192k1
	"1.3.132.0.32":          225, // secp224k1
	"1.3.132.0.6":           112, // secp112r1
	"1.3.132.0.7":           112, // secp112r2
	"1.3.132.0.28":          128, // secp128r1
	"1.3.132.0.29":          126, // secp128r2
	"1.3.132.0.9":           161, // secp160k1
	"1.3.132.0.8":           161, // secp160r1
	"1.3.132.0.30":          161, // secp160r2
	"1.3.36.3.3.2.8.1.1.1":  160, // brainpoolP160r1
	"1.3.36.3.3.2.8.1.1.3":  192, // brainpoolP192r1
	"1.3.36.3.3.2.8.1.1.5":  224, // brainpoolP224r1
	"1.3.36.3.3.2.8.1.1.7":  256, // brainpoolP256r1
	"1.3.36.3.3.2.8.1.1.9":  320, // brainpoolP320r1
	"1.3.36.3.3.2.8.1.1.11": 384, // brainpoolP384r1
	"1.3.36.3.3.2.8.1.1.13": 512, // brainpoolP512r1
	"1.2.156.10197.1.301":   256, // SM2
	"1.2.840.10045.3.1.2":   192, // prime192v2
	"1.2.840.10045.3.1.3":   192, // prime192v3
	"1.2.840.10045.3.1.4":   239, // prime239v1
	"1.2.840.10045.3.1.5":   239, // prime239v2
	"1.2.840.10045.3.1.6":   239, // prime239v3
	"1.3.132.0.4":           113, // sect113r1
	"1.3.132.0.5":           113, // sect113r2
	"1.3.132.0.1":           163, // sect163k1
	"1.3.132.0.2":           163, // sect163r1
	"1.3.132.0.15":          163, // sect163r2
	"1.3.132.0.24":          193, // sect193r1
	"1.3.132.0.25":          193, // sect193r2
	"1.3.132.0.26":          232, // sect233k1
	"1.3.132.0.27":          233, // sect233r1
	"1.3.132.0.3":           239, // sect239k1
	"1.3.132.0.16":          281, // sect283k1
	"1.3.132.0.17":          282, // sect283r1
	"1.3.132.0.36":          407, // sect409k1
	"1.3.132.0.37":          409, // sect409r1
	"1.3.132.0.38":          570, // sect571k1
	"1.3.132.0.39":          570, // sect571r1
}

// sslDecodePubkey is x509_pubkey_decode for the key types the verifier
// needs: the EVP_PKEY of a SubjectPublicKeyInfo, nil where OpenSSL has
// none (an unknown algorithm or a key that does not decode).
func sslDecodePubkey(spki *sslDERNode) *sslPKey {
	parts, err := sslDERChildren(spki.content)
	if err != nil || len(parts) != 2 {
		return nil
	}
	alg, ok := sslD2iX509Algor(parts[0])
	if !ok {
		return nil
	}
	if !sslIsUniversal(parts[1], sslV_ASN1_BIT_STRING) || parts[1].constructed {
		return nil
	}
	bits, ok := sslC2iASN1BitString(parts[1].content)
	if !ok {
		return nil
	}
	keyBits := bits.data
	goKey, goErr := x509.ParsePKIXPublicKey(spki.full)
	switch alg.oid {
	case "1.2.840.113549.1.1.1", "1.2.840.113549.1.1.10":
		pub, err := x509.ParsePKCS1PublicKey(keyBits)
		if err != nil {
			// Go refuses some keys OpenSSL decodes (a modulus Go finds too
			// small or a public exponent it does not support); read the
			// modulus to keep the size.
			var raw struct {
				N *big.Int
				E *big.Int
			}
			if rest, err := asn1.Unmarshal(keyBits, &raw); err != nil || len(rest) != 0 || raw.N == nil || raw.N.Sign() <= 0 {
				return nil
			}
			pk := &sslPKey{typ: "RSA", bits: raw.N.BitLen(), qbits: -1}
			if alg.oid == "1.2.840.113549.1.1.10" {
				pk.typ = "RSA-PSS"
			}
			return pk
		}
		pk := &sslPKey{typ: "RSA", key: pub, bits: pub.N.BitLen(), qbits: -1}
		if alg.oid == "1.2.840.113549.1.1.10" {
			pk.typ = "RSA-PSS"
		}
		return pk
	case "1.2.840.10045.2.1":
		if alg.params == nil {
			return nil
		}
		pn, _, err := sslParseDER(alg.params)
		if err != nil {
			return nil
		}
		pk := &sslPKey{typ: "EC", qbits: -1}
		switch {
		case pn.class == 0 && pn.tag == 6:
			curve, err := sslDecodeOID(pn.content)
			if err != nil {
				return nil
			}
			bits, known := sslECCurveOrderBits[curve]
			if !known {
				return nil
			}
			if curve == "1.2.156.10197.1.301" {
				pk.typ = "SM2"
			}
			pk.bits = bits
			pk.curve = curve
		case pn.class == 0 && pn.tag == 16:
			// ECParameters: version, fieldID, curve, base, order, cofactor
			ps, err := sslDERChildren(pn.content)
			if err != nil || len(ps) < 5 || ps[4].tag != 2 {
				return nil
			}
			order, ok := sslC2iASN1Integer(ps[4].content)
			if !ok || order.typ != 2 {
				return nil
			}
			pk.bits = new(big.Int).SetBytes(order.mag).BitLen()
			pk.explicitCurve = true
		default:
			return nil
		}
		if len(keyBits) == 0 {
			return nil
		}
		if goErr == nil {
			if k, ok := goKey.(*ecdsa.PublicKey); ok {
				pk.key = k
			}
		}
		return pk
	case "1.2.840.10040.4.1":
		pk := &sslPKey{typ: "DSA", qbits: -1}
		if goErr == nil {
			if k, ok := goKey.(*dsa.PublicKey); ok {
				pk.key = k
				pk.bits = k.P.BitLen()
				pk.qbits = k.Q.BitLen()
				return pk
			}
		}
		if alg.params == nil {
			return nil
		}
		var params struct{ P, Q, G *big.Int }
		if rest, err := asn1.Unmarshal(alg.params, &params); err != nil || len(rest) != 0 {
			return nil
		}
		pk.bits = params.P.BitLen()
		pk.qbits = params.Q.BitLen()
		return pk
	case "1.3.101.112":
		if len(keyBits) != ed25519.PublicKeySize {
			return nil
		}
		return &sslPKey{typ: "ED25519", key: ed25519.PublicKey(keyBits), bits: 253, qbits: -1}
	case "1.3.101.113":
		if len(keyBits) != 57 {
			return nil
		}
		return &sslPKey{typ: "ED448", bits: 456, qbits: -1}
	case "1.3.101.110":
		if len(keyBits) != 32 {
			return nil
		}
		return &sslPKey{typ: "X25519", bits: 253, qbits: -1}
	case "1.3.101.111":
		if len(keyBits) != 56 {
			return nil
		}
		return &sslPKey{typ: "X448", bits: 448, qbits: -1}
	case "1.2.840.113549.1.3.1", "1.2.840.10046.2.1":
		if alg.params == nil {
			return nil
		}
		pn, _, err := sslParseDER(alg.params)
		if err != nil || pn.tag != 16 {
			return nil
		}
		ps, err := sslDERChildren(pn.content)
		if err != nil || len(ps) < 2 || ps[0].tag != 2 {
			return nil
		}
		p, ok := sslC2iASN1Integer(ps[0].content)
		if !ok {
			return nil
		}
		pk := &sslPKey{typ: "DH", bits: new(big.Int).SetBytes(p.mag).BitLen(), qbits: -1}
		if alg.oid == "1.2.840.10046.2.1" && len(ps) >= 3 && ps[2].tag == 2 {
			if q, ok := sslC2iASN1Integer(ps[2].content); ok {
				pk.qbits = new(big.Int).SetBytes(q.mag).BitLen()
			}
		} else if len(ps) >= 3 && ps[2].tag == 2 {
			// PKCS#3 privateValueLength is not q
		}
		return pk
	}
	return nil
}

// sslIfcFfcComputeSecurityBits is ossl_ifc_ffc_compute_security_bits
// (crypto/rsa/rsa_lib.c): the security strength of an n-bit RSA modulus or
// finite field prime by the formula of SP 800-56B rev 2 Appendix D, with
// the canonical values of the standards for the common sizes.
func sslIfcFfcComputeSecurityBits(n int) int {
	const (
		scale     = 1 << 18
		cbrtScale = 1 << (2 * 18 / 3)
		log2      = 0x02c5c8 // scale * log(2)
		logE      = 0x05c551 // scale * log2(M_E)
		c1923     = 0x07b126 // scale * 1.923
		c4690     = 0x12c28f // scale * 4.690
	)
	mul2 := func(a, b uint64) uint64 { return a * b / scale }
	icbrt64 := func(x uint64) uint64 {
		var r uint64
		for s := 63; s >= 0; s -= 3 {
			r <<= 1
			b := 3*r*(r+1) + 1
			if (x >> uint(s)) >= b {
				x -= b << uint(s)
				r++
			}
		}
		return r * cbrtScale
	}
	ilogE := func(v uint64) uint32 {
		var r uint32
		for v >= 2*scale {
			v >>= 1
			r += scale
		}
		for i := uint32(scale / 2); i != 0; i /= 2 {
			v = mul2(v, v)
			if v >= 2*scale {
				v >>= 1
				r += i
			}
		}
		return uint32(uint64(r) * scale / logE)
	}
	switch n {
	case 2048:
		return 112
	case 3072:
		return 128
	case 4096:
		return 152
	case 6144:
		return 176
	case 7680:
		return 192
	case 8192:
		return 200
	case 15360:
		return 256
	}
	if n >= 687737 {
		return 1200
	}
	if n < 8 {
		return 0
	}
	var capv uint16
	switch {
	case n <= 7680:
		capv = 192
	case n <= 15360:
		capv = 256
	default:
		capv = 1200
	}
	x := uint64(n) * log2
	lx := uint64(ilogE(x))
	y := uint16((mul2(c1923, icbrt64(mul2(mul2(x, lx), lx))) - c4690) / log2)
	y = (y + 4) &^ 7
	if y > capv {
		y = capv
	}
	return int(y)
}

// sslBNSecurityBits is BN_security_bits (crypto/bn/bn_lib.c).
func sslBNSecurityBits(L, N int) int {
	var secbits int
	switch {
	case L >= 15360:
		secbits = 256
	case L >= 7680:
		secbits = 192
	case L >= 3072:
		secbits = 128
	case L >= 2048:
		secbits = 112
	case L >= 1024:
		secbits = 80
	default:
		return 0
	}
	if N == -1 {
		return secbits
	}
	bits := N / 2
	if bits < 80 {
		return 0
	}
	if bits >= secbits {
		return secbits
	}
	return bits
}

// sslPKeySecurityBits is EVP_PKEY_get_security_bits.
func sslPKeySecurityBits(pk *sslPKey) int {
	if pk == nil {
		return 0
	}
	switch pk.typ {
	case "RSA", "RSA-PSS":
		return sslIfcFfcComputeSecurityBits(pk.bits)
	case "DSA":
		return sslBNSecurityBits(pk.bits, pk.qbits)
	case "DH":
		if pk.qbits < 0 {
			return sslIfcFfcComputeSecurityBits(pk.bits)
		}
		return sslBNSecurityBits(pk.bits, pk.qbits)
	case "EC", "SM2":
		// ec_security_bits (crypto/ec/ec_ameth.c, providers' ec_kmgmt.c)
		ecbits := pk.bits
		switch {
		case ecbits >= 512:
			return 256
		case ecbits >= 384:
			return 192
		case ecbits >= 256:
			return 128
		case ecbits >= 224:
			return 112
		case ecbits >= 160:
			return 80
		}
		return ecbits / 2
	case "ED25519", "X25519":
		return 128
	case "ED448", "X448":
		return 224
	}
	return 0
}

// sslSigAlg is a row of OpenSSL's signature algorithm table
// (crypto/objects/obj_xref.h, OBJ_find_sigid_algs): the digest and the key
// algorithm of a signature algorithm.
type sslSigAlg struct {
	md   string // "" for NID_undef
	pkey string // the short name of the key algorithm
}

var sslSigAlgs = map[string]sslSigAlg{
	"1.2.840.113549.1.1.2":    {"md2", "rsaEncryption"},
	"1.2.840.113549.1.1.3":    {"md4", "rsaEncryption"},
	"1.2.840.113549.1.1.4":    {"md5", "rsaEncryption"},
	"1.2.840.113549.1.1.5":    {"sha1", "rsaEncryption"},
	"1.2.840.113549.1.1.14":   {"sha224", "rsaEncryption"},
	"1.2.840.113549.1.1.11":   {"sha256", "rsaEncryption"},
	"1.2.840.113549.1.1.12":   {"sha384", "rsaEncryption"},
	"1.2.840.113549.1.1.13":   {"sha512", "rsaEncryption"},
	"1.2.840.113549.1.1.15":   {"sha512-224", "rsaEncryption"},
	"1.2.840.113549.1.1.16":   {"sha512-256", "rsaEncryption"},
	"1.3.14.3.2.29":           {"sha1", "rsaEncryption"},
	"1.3.14.3.2.3":            {"md5", "rsaEncryption"},
	"1.3.36.3.3.1.2":          {"ripemd160", "rsaEncryption"},
	"2.16.840.1.101.3.4.3.13": {"sha3-224", "rsaEncryption"},
	"2.16.840.1.101.3.4.3.14": {"sha3-256", "rsaEncryption"},
	"2.16.840.1.101.3.4.3.15": {"sha3-384", "rsaEncryption"},
	"2.16.840.1.101.3.4.3.16": {"sha3-512", "rsaEncryption"},
	"1.2.840.113549.1.1.10":   {"", "RSASSA-PSS"},
	"1.2.840.10045.4.1":       {"sha1", "id-ecPublicKey"},
	"1.2.840.10045.4.3.1":     {"sha224", "id-ecPublicKey"},
	"1.2.840.10045.4.3.2":     {"sha256", "id-ecPublicKey"},
	"1.2.840.10045.4.3.3":     {"sha384", "id-ecPublicKey"},
	"1.2.840.10045.4.3.4":     {"sha512", "id-ecPublicKey"},
	"2.16.840.1.101.3.4.3.9":  {"sha3-224", "id-ecPublicKey"},
	"2.16.840.1.101.3.4.3.10": {"sha3-256", "id-ecPublicKey"},
	"2.16.840.1.101.3.4.3.11": {"sha3-384", "id-ecPublicKey"},
	"2.16.840.1.101.3.4.3.12": {"sha3-512", "id-ecPublicKey"},
	"1.2.840.10040.4.3":       {"sha1", "DSA"},
	"1.3.14.3.2.27":           {"sha1", "dsaEncryption-old"},
	"2.16.840.1.101.3.4.3.1":  {"sha224", "DSA"},
	"2.16.840.1.101.3.4.3.2":  {"sha256", "DSA"},
	"2.16.840.1.101.3.4.3.3":  {"sha384", "DSA"},
	"2.16.840.1.101.3.4.3.4":  {"sha512", "DSA"},
	"2.16.840.1.101.3.4.3.5":  {"sha3-224", "DSA"},
	"2.16.840.1.101.3.4.3.6":  {"sha3-256", "DSA"},
	"2.16.840.1.101.3.4.3.7":  {"sha3-384", "DSA"},
	"2.16.840.1.101.3.4.3.8":  {"sha3-512", "DSA"},
	"1.3.101.112":             {"", "ED25519"},
	"1.3.101.113":             {"", "ED448"},
	"1.2.156.10197.1.501":     {"sm3", "SM2"},
}

// The digests: their size, and the crypto.Hash Go verifies with (0 when
// Go has none). md2 is not available in OpenSSL 3 (EVP_get_digestbynid
// fails).
var sslDigests = map[string]struct {
	size int
	hash crypto.Hash
}{
	"md4":        {16, 0},
	"md5":        {16, crypto.MD5},
	"sha1":       {20, crypto.SHA1},
	"sha224":     {28, crypto.SHA224},
	"sha256":     {32, crypto.SHA256},
	"sha384":     {48, crypto.SHA384},
	"sha512":     {64, crypto.SHA512},
	"sha512-224": {28, crypto.SHA512_224},
	"sha512-256": {32, crypto.SHA512_256},
	"sha3-224":   {28, crypto.SHA3_224},
	"sha3-256":   {32, crypto.SHA3_256},
	"sha3-384":   {48, crypto.SHA3_384},
	"sha3-512":   {64, crypto.SHA3_512},
	"ripemd160":  {20, 0},
	"sm3":        {32, 0},
}

// The digest object identifiers of RSASSA-PSS parameters.
var sslDigestOIDs = map[string]string{
	"1.3.14.3.2.26":           "sha1",
	"2.16.840.1.101.3.4.2.4":  "sha224",
	"2.16.840.1.101.3.4.2.1":  "sha256",
	"2.16.840.1.101.3.4.2.2":  "sha384",
	"2.16.840.1.101.3.4.2.3":  "sha512",
	"2.16.840.1.101.3.4.2.5":  "sha512-224",
	"2.16.840.1.101.3.4.2.6":  "sha512-256",
	"2.16.840.1.101.3.4.2.7":  "sha3-224",
	"2.16.840.1.101.3.4.2.8":  "sha3-256",
	"2.16.840.1.101.3.4.2.9":  "sha3-384",
	"2.16.840.1.101.3.4.2.10": "sha3-512",
	"1.2.840.113549.2.5":      "md5",
}

// sslPKeyIsA is EVP_PKEY_is_a for the names a key management knows.
func sslPKeyIsA(pk *sslPKey, name string) bool {
	switch pk.typ {
	case "RSA":
		return name == "RSA" || name == "rsaEncryption"
	case "RSA-PSS":
		return name == "RSA-PSS" || name == "RSASSA-PSS"
	case "EC":
		return name == "EC" || name == "id-ecPublicKey"
	case "SM2":
		return name == "SM2"
	case "DSA":
		return name == "DSA" || name == "dsaEncryption"
	case "ED25519":
		return name == "ED25519"
	case "ED448":
		return name == "ED448"
	case "X25519":
		return name == "X25519"
	case "X448":
		return name == "X448"
	case "DH":
		return name == "DH" || name == "dhKeyAgreement" || name == "DHX" || name == "X9.42 DH"
	}
	return false
}

// sslRSAPSSParams is RSA_PSS_PARAMS as the verifier reads it
// (ossl_rsa_pss_get_param_unverified): the digest, the MGF1 digest, the
// salt length and the trailer field.
type sslRSAPSSParams struct {
	md, mgf1md string
	saltlen    int
}

func sslDecodeRSAPSSParams(params []byte) (*sslRSAPSSParams, bool) {
	p := &sslRSAPSSParams{md: "sha1", mgf1md: "sha1", saltlen: 20}
	if params == nil {
		return nil, false
	}
	n, _, err := sslParseDER(params)
	if err != nil || n.tag != 16 || n.class != 0 {
		return nil, false
	}
	parts, err := sslDERChildren(n.content)
	if err != nil {
		return nil, false
	}
	for _, part := range parts {
		if part.class != 2 || !part.constructed {
			return nil, false
		}
		inner, _, err := sslParseDER(part.content)
		if err != nil {
			return nil, false
		}
		switch part.tag {
		case 0:
			alg, ok := sslD2iX509Algor(inner)
			if !ok {
				return nil, false
			}
			md, ok := sslDigestOIDs[alg.oid]
			if !ok {
				return nil, false
			}
			p.md = md
		case 1:
			alg, ok := sslD2iX509Algor(inner)
			if !ok || alg.oid != "1.2.840.113549.1.1.8" || alg.params == nil {
				return nil, false
			}
			hn, _, err := sslParseDER(alg.params)
			if err != nil {
				return nil, false
			}
			halg, ok := sslD2iX509Algor(hn)
			if !ok {
				return nil, false
			}
			md, ok := sslDigestOIDs[halg.oid]
			if !ok {
				return nil, false
			}
			p.mgf1md = md
		case 2:
			v, ok := sslC2iASN1Integer(inner.content)
			if !ok || inner.tag != 2 || v.typ != 2 {
				return nil, false
			}
			p.saltlen = int(sslASN1IntegerGet(v))
			if p.saltlen < 0 {
				return nil, false
			}
		case 3:
			v, ok := sslC2iASN1Integer(inner.content)
			if !ok || inner.tag != 2 || sslASN1IntegerGet(v) != 1 {
				return nil, false
			}
		default:
			return nil, false
		}
	}
	return p, true
}

// sslX509SigInfo is X509_SIG_INFO.
type sslX509SigInfo struct {
	md      string
	pkey    string
	secbits int
	flags   uint32
}

// sslX509SigInfoInit is x509_sig_info_init (crypto/x509/x509_set.c), with
// the siginf_set methods of RSA-PSS (rsa_pss_siginf_set) and of Ed25519 and
// Ed448 (ecx_siginf_set).
func sslX509SigInfoInit(alg sslX509Algor, pubkey *sslPKey) sslX509SigInfo {
	si := sslX509SigInfo{secbits: -1}
	sa, ok := sslSigAlgs[alg.oid]
	if !ok || sa.pkey == "" {
		return si // X509_R_UNKNOWN_SIGID_ALGS
	}
	si.md, si.pkey = sa.md, sa.pkey
	switch sa.md {
	case "":
		switch sa.pkey {
		case "RSASSA-PSS":
			p, ok := sslDecodeRSAPSSParams(alg.params)
			if ok {
				d, known := sslDigests[p.md]
				if known {
					si.md = p.md
					switch p.md {
					case "sha1":
						si.secbits = 64
					case "md5":
						si.secbits = 39
					default:
						si.secbits = d.size * 4
					}
					if p.mgf1md == p.md && p.saltlen == d.size {
						switch p.md {
						case "sha256", "sha384", "sha512":
							si.flags |= x509SigInfoTLS
						}
					}
					si.flags |= x509SigInfoValid
					return si
				}
			}
		case "ED25519":
			si.secbits = 128
			si.flags |= x509SigInfoTLS | x509SigInfoValid
			return si
		case "ED448":
			si.secbits = 224
			si.flags |= x509SigInfoTLS | x509SigInfoValid
			return si
		}
		if pubkey != nil {
			if secbits := sslPKeySecurityBits(pubkey); secbits != 0 {
				si.secbits = secbits
				break
			}
		}
		return si // X509_R_ERROR_USING_SIGINF_SET
	case "sha1":
		si.secbits = 63
	case "md5":
		si.secbits = 39
	default:
		d, known := sslDigests[sa.md]
		if !known {
			return si // X509_R_ERROR_GETTING_MD_BY_NID
		}
		si.secbits = d.size * 4
	}
	switch sa.md {
	case "sha1", "sha256", "sha384", "sha512":
		si.flags |= x509SigInfoTLS
	}
	si.flags |= x509SigInfoValid
	return si
}

// sslX509Aux is the X509_CERT_AUX of a TRUSTED CERTIFICATE: the trusted
// and rejected uses (object identifiers), the alias and the key id.
type sslX509Aux struct {
	trust  []string
	reject []string
}

// sslX509 is an X509 with its cached extension data.
type sslX509 struct {
	der        []byte
	tbs        []byte
	version    int64
	serial     sslASN1Integer
	tbsSigAlg  sslX509Algor
	sigAlg     sslX509Algor
	signature  []byte
	sigPadding int
	issuer     []byte
	issuerCan  []byte
	subject    []byte
	subjectCan []byte

	issuerEntries  []sslX509NameEntry
	subjectEntries []sslX509NameEntry

	notBefore sslASN1Time
	notAfter  sslASN1Time
	spki      []byte
	pkey      *sslPKey
	exts      []sslX509Ext
	aux       *sslX509Aux

	// ossl_x509v3_cache_extensions
	exFlags     uint32
	exKusage    uint32
	exXkusage   uint32
	exNscert    uint32
	exPathlen   int64
	exPcpathlen int64
	skid        []byte
	hasSKID     bool
	akid        *sslAuthorityKeyID
	altname     []sslX509GeneralName
	hasAltname  bool
	nc          *sslNameConstraints
	crldp       []*sslDistPoint
	sha1Hash    [20]byte
	siginf      sslX509SigInfo
	policyCache *sslPolicyCache // ossl_policy_cache_set, filled on first use

	goCert *x509.Certificate // the raw fields and extensions, for sslPublicCertificate
}

var errSSLD2i = errors.New("d2i_X509 failed")

// sslD2iX509 is d2i_X509: the certificate at the start of der and the
// octets after it.
func sslD2iX509(der []byte) (*sslX509, []byte, error) {
	top, rest, err := sslParseDER(der)
	if err != nil || top.class != 0 || top.tag != 16 || !top.constructed {
		return nil, nil, errSSLD2i
	}
	x, ok := sslX509FromNode(top)
	if !ok {
		return nil, nil, errSSLD2i
	}
	return x, rest, nil
}

func sslX509FromNode(top *sslDERNode) (*sslX509, bool) {
	parts, err := sslDERChildren(top.content)
	if err != nil || len(parts) != 3 {
		return nil, false
	}
	tbs := parts[0]
	if tbs.class != 0 || tbs.tag != 16 || !tbs.constructed {
		return nil, false
	}
	x := &sslX509{der: top.full, tbs: tbs.full}
	var ok bool
	if x.sigAlg, ok = sslD2iX509Algor(parts[1]); !ok {
		return nil, false
	}
	if !sslIsUniversal(parts[2], sslV_ASN1_BIT_STRING) {
		return nil, false
	}
	sig, ok := sslD2iASN1Primitive(parts[2], sslV_ASN1_BIT_STRING)
	if !ok {
		return nil, false
	}
	x.sigPadding = sig.flags & 0x07
	x.signature = sig.data
	f, err := sslDERChildren(tbs.content)
	if err != nil {
		return nil, false
	}
	i := 0
	if i < len(f) && f[i].class == 2 && f[i].tag == 0 {
		// version [0] EXPLICIT INTEGER
		inner, rest, err := sslParseDER(f[i].content)
		if err != nil || len(rest) != 0 || !f[i].constructed || !sslIsUniversal(inner, sslV_ASN1_INTEGER) {
			return nil, false
		}
		v, ok := sslD2iASN1Integer(inner, sslV_ASN1_INTEGER)
		if !ok {
			return nil, false
		}
		x.version = sslASN1IntegerGet(v)
		i++
	}
	if i+6 > len(f) || !sslIsUniversal(f[i], sslV_ASN1_INTEGER) {
		return nil, false
	}
	if x.serial, ok = sslD2iASN1Integer(f[i], sslV_ASN1_INTEGER); !ok {
		return nil, false
	}
	i++
	if x.tbsSigAlg, ok = sslD2iX509Algor(f[i]); !ok {
		return nil, false
	}
	i++
	if x.issuerEntries, x.issuerCan, ok = sslD2iX509Name(f[i]); !ok {
		return nil, false
	}
	x.issuer = f[i].full
	i++
	if f[i].class != 0 || f[i].tag != 16 || !f[i].constructed {
		return nil, false
	}
	val, err := sslDERChildren(f[i].content)
	if err != nil || len(val) != 2 {
		return nil, false
	}
	if x.notBefore, ok = sslD2iASN1Time(val[0]); !ok {
		return nil, false
	}
	if x.notAfter, ok = sslD2iASN1Time(val[1]); !ok {
		return nil, false
	}
	i++
	if x.subjectEntries, x.subjectCan, ok = sslD2iX509Name(f[i]); !ok {
		return nil, false
	}
	x.subject = f[i].full
	i++
	spki := f[i]
	if spki.class != 0 || spki.tag != 16 || !spki.constructed {
		return nil, false
	}
	sp, err := sslDERChildren(spki.content)
	if err != nil || len(sp) != 2 {
		return nil, false
	}
	if _, ok := sslD2iX509Algor(sp[0]); !ok {
		return nil, false
	}
	if sp[1].class != 0 || sp[1].tag != 3 || sp[1].constructed {
		return nil, false
	}
	x.spki = spki.full
	x.pkey = sslDecodePubkey(spki)
	i++
	// issuerUniqueID [1] and subjectUniqueID [2], IMPLICIT BIT STRING
	if i < len(f) && f[i].class == 2 && f[i].tag == 1 {
		if _, ok := sslD2iASN1Primitive(f[i], sslV_ASN1_BIT_STRING); !ok {
			return nil, false
		}
		i++
	}
	if i < len(f) && f[i].class == 2 && f[i].tag == 2 {
		if _, ok := sslD2iASN1Primitive(f[i], sslV_ASN1_BIT_STRING); !ok {
			return nil, false
		}
		i++
	}
	if i < len(f) && f[i].class == 2 && f[i].tag == 3 {
		inner, rest, err := sslParseDER(f[i].content)
		if err != nil || len(rest) != 0 || !f[i].constructed {
			return nil, false
		}
		if x.exts, ok = sslD2iExtensions(inner); !ok {
			return nil, false
		}
		i++
	}
	if i != len(f) {
		return nil, false
	}
	x.goCert = &x509.Certificate{Raw: x.der, RawSubject: x.subject, RawIssuer: x.issuer}
	for _, e := range x.exts {
		// An object identifier with an arc beyond an int has no
		// asn1.ObjectIdentifier; its extension is left out.
		if oid, ok := sslOIDFromString(e.oid); ok {
			x.goCert.Extensions = append(x.goCert.Extensions, pkix.Extension{Id: oid, Critical: e.critical, Value: e.value})
		}
	}
	x.cacheExtensions()
	return x, true
}

// sslD2iX509Aux is d2i_X509_AUX: a certificate followed by an optional
// X509_CERT_AUX (SEQUENCE { trust SEQUENCE OF OID OPTIONAL, reject [0]
// IMPLICIT SEQUENCE OF OID OPTIONAL, alias UTF8String OPTIONAL, keyid
// OCTET STRING OPTIONAL, other [1] IMPLICIT SEQUENCE OF AlgorithmIdentifier
// OPTIONAL }). The form of the SEQUENCE OFs is not checked, and an empty
// trust or reject list is a list, which obj_trust tells from none.
func sslD2iX509Aux(der []byte) (*sslX509, error) {
	x, rest, err := sslD2iX509(der)
	if err != nil {
		return nil, err
	}
	if len(rest) == 0 {
		return x, nil
	}
	n, _, err := sslParseDER(rest)
	if err != nil || n.class != 0 || n.tag != 16 || !n.constructed {
		return nil, errSSLD2i
	}
	parts, err := sslDERChildren(n.content)
	if err != nil {
		return nil, errSSLD2i
	}
	aux := &sslX509Aux{}
	oids := func(content []byte) ([]string, bool) {
		items, err := sslDERChildren(content)
		if err != nil {
			return nil, false
		}
		out := []string{}
		for _, it := range items {
			if !sslIsUniversal(it, sslV_ASN1_OBJECT) {
				return nil, false
			}
			o, _, ok := sslD2iASN1Object(it)
			if !ok {
				return nil, false
			}
			out = append(out, o)
		}
		return out, true
	}
	i := 0
	if i < len(parts) && sslIsUniversal(parts[i], sslV_ASN1_SEQUENCE) {
		var ok bool
		if aux.trust, ok = oids(parts[i].content); !ok {
			return nil, errSSLD2i
		}
		i++
	}
	if i < len(parts) && parts[i].class == 2 && parts[i].tag == 0 {
		var ok bool
		if aux.reject, ok = oids(parts[i].content); !ok {
			return nil, errSSLD2i
		}
		i++
	}
	if i < len(parts) && sslIsUniversal(parts[i], sslV_ASN1_UTF8STRING) {
		if _, ok := sslD2iASN1Primitive(parts[i], sslV_ASN1_UTF8STRING); !ok {
			return nil, errSSLD2i
		}
		i++
	}
	if i < len(parts) && sslIsUniversal(parts[i], sslV_ASN1_OCTET_STRING) {
		if _, ok := sslD2iASN1Primitive(parts[i], sslV_ASN1_OCTET_STRING); !ok {
			return nil, errSSLD2i
		}
		i++
	}
	if i < len(parts) && parts[i].class == 2 && parts[i].tag == 1 {
		items, err := sslDERChildren(parts[i].content)
		if err != nil {
			return nil, errSSLD2i
		}
		for _, it := range items {
			if _, ok := sslD2iX509Algor(it); !ok {
				return nil, errSSLD2i
			}
		}
		i++
	}
	if i != len(parts) {
		return nil, errSSLD2i
	}
	x.aux = aux
	return x, nil
}

// sslOIDFromString is the asn1.ObjectIdentifier of a dotted object
// identifier.
func sslOIDFromString(s string) (asn1.ObjectIdentifier, bool) {
	parts := strings.Split(s, ".")
	oid := make(asn1.ObjectIdentifier, len(parts))
	for i, p := range parts {
		v, err := strconv.Atoi(p)
		if err != nil {
			return nil, false
		}
		oid[i] = v
	}
	return oid, true
}

// sslX509FromGo is the X509 of a certificate crypto/tls parsed.
func sslX509FromGo(cert *x509.Certificate) *sslX509 {
	x, _, err := sslD2iX509(cert.Raw)
	if err != nil {
		return nil
	}
	return x
}

// cacheExtensions is ossl_x509v3_cache_extensions. The cache is filled
// once, when the object is made; it depends on nothing but the
// certificate.
func (x *sslX509) cacheExtensions() {
	/* Cache the SHA1 digest of the cert */
	x.sha1Hash = sha1.Sum(x.der)

	/* V1 should mean no extensions ... */
	if x.version == 0 {
		x.exFlags |= exflagV1
	}

	/* Handle basic constraints */
	x.exPathlen = -1
	if ext, i := sslX509GetExt(x.exts, oidBasicConstraints); ext != nil {
		if bs, ok := sslD2iBasicConstraints(ext.value); ok {
			if bs.ca {
				x.exFlags |= exflagCA
			}
			if bs.pathlen != nil {
				if bs.pathlen.typ&sslV_ASN1_NEG != 0 {
					x.exFlags |= exflagINVALID
				} else {
					x.exPathlen = sslASN1IntegerGet(*bs.pathlen)
				}
			}
			x.exFlags |= exflagBCONS
		} else {
			x.exFlags |= exflagINVALID
		}
	} else if i != -1 {
		x.exFlags |= exflagINVALID
	}

	/* Handle proxy certificates */
	if ext, i := sslX509GetExt(x.exts, oidProxyCertInfo); ext != nil {
		if pci, ok := sslD2iProxyCertInfo(ext.value); ok {
			if x.exFlags&exflagCA != 0 || sslX509HasExt(x.exts, oidSubjectAltName) || sslX509HasExt(x.exts, oidIssuerAltName) {
				x.exFlags |= exflagINVALID
			}
			if pci.pathlen != nil {
				x.exPcpathlen = sslASN1IntegerGet(*pci.pathlen)
			} else {
				x.exPcpathlen = -1
			}
			x.exFlags |= exflagPROXY
		} else {
			x.exFlags |= exflagINVALID
		}
	} else if i != -1 {
		x.exFlags |= exflagINVALID
	}

	/* Handle (basic) key usage */
	if ext, i := sslX509GetExt(x.exts, oidKeyUsage); ext != nil {
		if usage, ok := sslD2iBitStringExt(ext.value); ok {
			x.exKusage = 0
			if len(usage) > 0 {
				x.exKusage = uint32(usage[0])
				if len(usage) > 1 {
					x.exKusage |= uint32(usage[1]) << 8
				}
			}
			x.exFlags |= exflagKUSAGE
			/* Check for empty key usage according to RFC 5280 section 4.2.1.3 */
			if x.exKusage == 0 {
				x.exFlags |= exflagINVALID
			}
		} else {
			x.exFlags |= exflagINVALID
		}
	} else if i != -1 {
		x.exFlags |= exflagINVALID
	}

	/* Handle extended key usage */
	x.exXkusage = 0
	if ext, i := sslX509GetExt(x.exts, oidExtKeyUsage); ext != nil {
		if extusage, ok := sslD2iEKU(ext.value); ok {
			x.exFlags |= exflagXKUSAGE
			for _, oid := range extusage {
				switch oid {
				case "1.3.6.1.5.5.7.3.1":
					x.exXkusage |= xkuSSLServer
				case "1.3.6.1.5.5.7.3.2":
					x.exXkusage |= xkuSSLClient
				case "1.3.6.1.5.5.7.3.4":
					x.exXkusage |= xkuSMIME
				case "1.3.6.1.5.5.7.3.3":
					x.exXkusage |= xkuCodeSign
				case "1.3.6.1.4.1.311.10.3.3", "2.16.840.1.113730.4.1":
					x.exXkusage |= xkuSGC
				case "1.3.6.1.5.5.7.3.9":
					x.exXkusage |= xkuOCSPSign
				case "1.3.6.1.5.5.7.3.8":
					x.exXkusage |= xkuTimestamp
				case "1.3.6.1.5.5.7.3.10":
					x.exXkusage |= xkuDVCS
				case oidAnyExtendedKU:
					x.exXkusage |= xkuAnyEKU
				}
			}
		} else {
			x.exFlags |= exflagINVALID
		}
	} else if i != -1 {
		x.exFlags |= exflagINVALID
	}

	/* Handle legacy Netscape extension */
	if ext, i := sslX509GetExt(x.exts, oidNSCertType); ext != nil {
		if ns, ok := sslD2iBitStringExt(ext.value); ok {
			if len(ns) > 0 {
				x.exNscert = uint32(ns[0])
			} else {
				x.exNscert = 0
			}
			x.exFlags |= exflagNSCERT
		} else {
			x.exFlags |= exflagINVALID
		}
	} else if i != -1 {
		x.exFlags |= exflagINVALID
	}

	/* Handle subject key identifier and issuer/authority key identifier */
	if ext, i := sslX509GetExt(x.exts, oidSubjectKeyID); ext != nil {
		if skid, ok := sslD2iOctetStringExt(ext.value); ok {
			x.skid, x.hasSKID = skid, true
		} else {
			x.exFlags |= exflagINVALID
		}
	} else if i != -1 {
		x.exFlags |= exflagINVALID
	}
	if ext, i := sslX509GetExt(x.exts, oidAuthorityKeyID); ext != nil {
		if akid, ok := sslD2iAKID(ext.value); ok {
			x.akid = akid
		} else {
			x.exFlags |= exflagINVALID
		}
	} else if i != -1 {
		x.exFlags |= exflagINVALID
	}

	/* Check if subject name matches issuer */
	if sslX509NameCmp(x.subjectCan, x.issuerCan) == 0 {
		x.exFlags |= exflagSI /* Cert is self-issued */
		/* SKID matches AKID .. and the signature alg matches the PUBKEY alg: */
		if sslX509CheckAkid(x, x.akid) == X509_V_OK && sslCheckSigAlgMatch(x.pkey, x) == X509_V_OK {
			x.exFlags |= exflagSS /* indicate self-signed */
		}
	}

	/* Handle subject alternative names and various other extensions */
	if ext, i := sslX509GetExt(x.exts, oidSubjectAltName); ext != nil {
		if gens, ok := sslD2iGeneralNames(ext.value); ok {
			x.altname, x.hasAltname = gens, true
		} else {
			x.exFlags |= exflagINVALID
		}
	} else if i != -1 {
		x.exFlags |= exflagINVALID
	}
	if ext, i := sslX509GetExt(x.exts, oidNameConstraints); ext != nil {
		if nc, ok := sslD2iNameConstraints(ext.value); ok {
			x.nc = nc
		} else {
			x.exFlags |= exflagINVALID
		}
	} else if i != -1 {
		x.exFlags |= exflagINVALID
	}

	/* Handle CRL distribution point entries */
	if res := x.setupCRLDP(); res == 0 {
		x.exFlags |= exflagINVALID
	}

	// RFC 3779 extensions: decoded only to see whether they decode.
	for _, oid := range []string{oidIPAddrBlock, oidASID} {
		if ext, i := sslX509GetExt(x.exts, oid); ext != nil {
			if n, ok := sslExtTop(ext.value); !ok || n.class != 0 || n.tag != 16 || !n.constructed {
				x.exFlags |= exflagINVALID
			}
		} else if i != -1 {
			x.exFlags |= exflagINVALID
		}
	}
	for _, ex := range x.exts {
		if ex.oid == oidFreshestCRL {
			x.exFlags |= exflagFRESHEST
		}
		if !ex.critical {
			continue
		}
		if !sslX509SupportedExtension(ex.oid) {
			x.exFlags |= exflagCRITICAL
			break
		}
		switch ex.oid {
		case oidBasicConstraints:
			x.exFlags |= exflagBCONSCRITICAL
		case oidAuthorityKeyID:
			x.exFlags |= exflagAKIDCRITICAL
		case oidSubjectKeyID:
			x.exFlags |= exflagSKIDCRITICAL
		case oidSubjectAltName:
			x.exFlags |= exflagSANCRITICAL
		}
	}

	/* Set x->siginf, ignoring errors due to unsupported algos */
	x.siginf = sslX509SigInfoInit(x.sigAlg, x.pkey)

	x.exFlags |= exflagSET
}

// sslX509SupportedExtension is X509_supported_extension.
func sslX509SupportedExtension(oid string) bool {
	switch oid {
	case oidNSCertType, oidKeyUsage, oidSubjectAltName, oidBasicConstraints,
		oidCertPolicies, oidCRLDistPoints, oidExtKeyUsage, oidIPAddrBlock,
		oidASID, oidOCSPNoCheck, oidPolicyConstraints, oidProxyCertInfo,
		oidNameConstraints, oidPolicyMappings, oidInhibitAnyPolicy:
		return true
	}
	return false
}

// setupDP is setup_dp: 1 on success, 0 if the certificate is invalid.
func (x *sslX509) setupDP(dp *sslDistPoint) int {
	if dp.distpoint == nil && len(dp.crlIssuer) <= 0 {
		return 0 // X509_R_INVALID_DISTPOINT
	}
	if dp.hasReason {
		if len(dp.reasons) > 0 {
			dp.dpReasons = int(dp.reasons[0])
		}
		if len(dp.reasons) > 1 {
			dp.dpReasons |= int(dp.reasons[1]) << 8
		}
		dp.dpReasons &= crldpAllReasons
	} else {
		dp.dpReasons = crldpAllReasons
	}
	if dp.distpoint == nil || dp.distpoint.typ != 1 {
		return 1
	}
	/* Handle name fragment given by nameRelativeToCRLIssuer */
	iname := x.issuerEntries
	for _, gen := range dp.crlIssuer {
		if gen.typ == genDirName {
			iname = gen.dirnEntries
			break
		}
	}
	if sslDistPointSetDpname(dp.distpoint, iname) {
		return 1
	}
	return -1
}

// setupCRLDP is setup_crldp.
func (x *sslX509) setupCRLDP() int {
	ext, i := sslX509GetExt(x.exts, oidCRLDistPoints)
	if ext == nil {
		if i != -1 {
			return 0
		}
		return 1
	}
	dps, ok := sslD2iCRLDistPoints(ext.value)
	if !ok {
		return 0
	}
	x.crldp = dps
	for _, dp := range x.crldp {
		if res := x.setupDP(dp); res < 1 {
			return res
		}
	}
	return 1
}

// sslCheckSigAlgMatch is check_sig_alg_match: does the issuer's key
// algorithm match the subject's signature algorithm.
func sslCheckSigAlgMatch(issuerKey *sslPKey, subject *sslX509) int {
	if issuerKey == nil {
		return X509_V_ERR_NO_ISSUER_PUBLIC_KEY
	}
	sa, ok := sslSigAlgs[subject.tbsSigAlg.oid]
	if !ok {
		return X509_V_ERR_UNSUPPORTED_SIGNATURE_ALGORITHM
	}
	if sslPKeyIsA(issuerKey, sa.pkey) || sslPKeyIsA(issuerKey, "RSA") && sa.pkey == "RSASSA-PSS" {
		return X509_V_OK
	}
	return X509_V_ERR_SIGNATURE_ALGORITHM_MISMATCH
}

func (x *sslX509) kuReject(usage uint32) bool {
	return x.exFlags&exflagKUSAGE != 0 && x.exKusage&usage == 0
}

func (x *sslX509) xkuReject(usage uint32) bool {
	return x.exFlags&exflagXKUSAGE != 0 && x.exXkusage&usage == 0
}

func (x *sslX509) nsReject(usage uint32) bool {
	return x.exFlags&exflagNSCERT != 0 && x.exNscert&usage == 0
}

// cacheOK is the result of ossl_x509v3_cache_extensions.
func (x *sslX509) cacheOK() bool {
	return x.exFlags&exflagINVALID == 0
}

// checkCA is check_ca.
func (x *sslX509) checkCA() int {
	/* keyUsage if present should allow cert signing */
	if x.kuReject(kuKeyCertSign) {
		return 0
	}
	if x.exFlags&exflagBCONS != 0 {
		/* If basicConstraints says not a CA then say so */
		if x.exFlags&exflagCA != 0 {
			return 1
		}
		return 0
	}
	/* We support V1 roots for...  uh, I don't really know why. */
	if x.exFlags&(exflagV1|exflagSS) == exflagV1|exflagSS {
		return 3
	} else if x.exFlags&exflagKUSAGE != 0 {
		/* If key usage present it must have certSign so tolerate it */
		return 4
	} else if x.exFlags&exflagNSCERT != 0 && x.exNscert&nsAnyCA != 0 {
		/* Older certificates could have Netscape-specific CA types */
		return 5
	}
	/* Can this still be regarded a CA certificate?  I doubt it. */
	return 0
}

// X509_check_ca.
func (x *sslX509) X509CheckCA() int {
	/* Note 0 normally means "not a CA" - but in this case means error. */
	if !x.cacheOK() {
		return 0
	}
	return x.checkCA()
}

// checkSSLCA is check_ssl_ca.
func (x *sslX509) checkSSLCA() int {
	caRet := x.checkCA()
	if caRet == 0 {
		return 0
	}
	/* Check nsCertType if present */
	if caRet != 5 || x.exNscert&nsSSLCA != 0 {
		return 1
	}
	return 0
}

// checkPurposeSSLClient is check_purpose_ssl_client.
func (x *sslX509) checkPurposeSSLClient(nonLeaf bool) int {
	if x.xkuReject(xkuSSLClient) {
		return 0
	}
	if nonLeaf {
		return x.checkSSLCA()
	}
	/* We need to do digital signatures or key agreement */
	if x.kuReject(kuDigitalSignature | kuKeyAgreement) {
		return 0
	}
	/* nsCertType if present should allow SSL client use */
	if x.nsReject(nsSSLClient) {
		return 0
	}
	return 1
}

// checkPurposeSSLServer is check_purpose_ssl_server.
func (x *sslX509) checkPurposeSSLServer(nonLeaf bool) int {
	if x.xkuReject(xkuSSLServer | xkuSGC) {
		return 0
	}
	if nonLeaf {
		return x.checkSSLCA()
	}
	if x.nsReject(nsSSLServer) {
		return 0
	}
	if x.kuReject(kuDigitalSignature | kuKeyEncipherment | kuKeyAgreement) {
		return 0
	}
	return 1
}

// X509CheckPurpose is X509_check_purpose for the purposes the verifier
// uses (X509_PURPOSE_SSL_CLIENT and X509_PURPOSE_SSL_SERVER, which _ssl
// sets, and X509_PURPOSE_CRL_SIGN of CRL path validation), -1 for none.
func (x *sslX509) X509CheckPurpose(id int, nonLeaf bool) int {
	if !x.cacheOK() {
		return -1
	}
	switch id {
	case -1:
		return 1
	case x509PurposeSSLClient:
		return x.checkPurposeSSLClient(nonLeaf)
	case x509PurposeSSLServer:
		return x.checkPurposeSSLServer(nonLeaf)
	case x509PurposeCRLSign:
		return x.checkPurposeCRLSign(nonLeaf)
	}
	return -1
}

// checkPurposeCRLSign is check_purpose_crl_sign.
func (x *sslX509) checkPurposeCRLSign(nonLeaf bool) int {
	if nonLeaf {
		caRet := x.checkCA()
		if caRet == 2 {
			return 0
		}
		return caRet
	}
	if x.kuReject(kuCRLSign) {
		return 0
	}
	return 1
}

// sslX509CheckIssued is X509_check_issued.
func sslX509CheckIssued(issuer, subject *sslX509) int {
	if ret := sslX509LikelyIssued(issuer, subject); ret != X509_V_OK {
		return ret
	}
	return sslX509SigningAllowed(issuer, subject)
}

// sslX509LikelyIssued is ossl_x509_likely_issued.
func sslX509LikelyIssued(issuer, subject *sslX509) int {
	if sslX509NameCmp(issuer.subjectCan, subject.issuerCan) != 0 {
		return X509_V_ERR_SUBJECT_ISSUER_MISMATCH
	}
	/* set issuer->skid and subject->akid */
	if !issuer.cacheOK() || !subject.cacheOK() {
		return X509_V_ERR_UNSPECIFIED
	}
	if ret := sslX509CheckAkid(issuer, subject.akid); ret != X509_V_OK {
		return ret
	}
	/* Check if the subject signature alg matches the issuer's PUBKEY alg */
	return sslCheckSigAlgMatch(issuer.pkey, subject)
}

// sslX509SigningAllowed is ossl_x509_signing_allowed.
func sslX509SigningAllowed(issuer, subject *sslX509) int {
	if subject.exFlags&exflagPROXY != 0 {
		if issuer.kuReject(kuDigitalSignature) {
			return X509_V_ERR_KEYUSAGE_NO_DIGITAL_SIGNATURE
		}
	} else if issuer.kuReject(kuKeyCertSign) {
		return X509_V_ERR_KEYUSAGE_NO_CERTSIGN
	}
	return X509_V_OK
}

// sslX509CheckAkid is X509_check_akid.
func sslX509CheckAkid(issuer *sslX509, akid *sslAuthorityKeyID) int {
	if akid == nil {
		return X509_V_OK
	}
	/* Check key ids (if present) */
	if akid.hasKey && issuer.hasSKID && sslASN1StringCmp(4, akid.keyid, 4, issuer.skid) != 0 {
		return X509_V_ERR_AKID_SKID_MISMATCH
	}
	/* Check serial number */
	if akid.serial != nil && sslASN1IntegerCmp(issuer.serial, *akid.serial) != 0 {
		return X509_V_ERR_AKID_ISSUER_SERIAL_MISMATCH
	}
	/* Check issuer name */
	if akid.hasIss {
		var nm []byte
		for _, gen := range akid.issuer {
			if gen.typ == genDirName {
				nm = gen.dirnCanon
				break
			}
		}
		if nm != nil && sslX509NameCmp(nm, issuer.issuerCan) != 0 {
			return X509_V_ERR_AKID_ISSUER_SERIAL_MISMATCH
		}
	}
	return X509_V_OK
}

// sslX509Cmp is X509_cmp: the SHA-1 fingerprints, then the encodings of
// the TBSCertificate.
func sslX509Cmp(a, b *sslX509) int {
	if a == b {
		return 0
	}
	if rv := bytes.Compare(a.sha1Hash[:], b.sha1Hash[:]); rv != 0 {
		return rv
	}
	if len(a.tbs) != len(b.tbs) {
		if len(a.tbs) < len(b.tbs) {
			return -1
		}
		return 1
	}
	return bytes.Compare(a.tbs, b.tbs)
}

// sslX509SelfSigned is X509_self_signed: 1 if the certificate is
// considered self-signed, 0 if not, -1 on error.
func sslX509SelfSigned(cert *sslX509, verifySignature bool) int {
	if cert.pkey == nil {
		return -1 // X509_R_UNABLE_TO_GET_CERTS_PUBLIC_KEY
	}
	if !cert.cacheOK() {
		return -1
	}
	if cert.exFlags&exflagSS == 0 {
		return 0
	}
	if !verifySignature {
		return 1
	}
	return sslX509Verify(cert, cert.pkey)
}

// sslX509Verify is X509_verify: 1 when the signature of the certificate
// verifies with pkey, 0 or -1 otherwise.
func sslX509Verify(x *sslX509, pkey *sslPKey) int {
	if sslX509AlgorCmp(x.sigAlg, x.tbsSigAlg) != 0 {
		return 0
	}
	return sslASN1ItemVerify(x.sigAlg, x.signature, x.sigPadding, x.tbs, pkey)
}

// sslASN1ItemVerify is ASN1_item_verify_ex (crypto/asn1/a_verify.c) with
// the item_verify methods of RSA-PSS and EdDSA keys and the verification of
// the EVP_PKEY methods: 1 if the signature over data verifies, 0 if it does
// not, -1 when it cannot be checked.
func sslASN1ItemVerify(alg sslX509Algor, sig []byte, padding int, data []byte, pkey *sslPKey) int {
	if pkey == nil {
		return -1
	}
	if padding != 0 {
		return -1 // ASN1_R_INVALID_BIT_STRING_BITS_LEFT
	}
	sa, ok := sslSigAlgs[alg.oid]
	if !ok {
		return -1 // ASN1_R_UNKNOWN_SIGNATURE_ALGORITHM
	}
	if sa.md == "" {
		switch sa.pkey {
		case "RSASSA-PSS":
			// rsa_item_verify
			if pkey.typ != "RSA" && pkey.typ != "RSA-PSS" {
				return -1
			}
			p, ok := sslDecodeRSAPSSParams(alg.params)
			if !ok {
				return -1
			}
			d := sslDigests[p.md]
			m := sslDigests[p.mgf1md]
			pub, _ := pkey.key.(*rsa.PublicKey)
			if pub == nil || d.hash == 0 || m.hash != d.hash {
				return -1
			}
			h := d.hash.New()
			h.Write(data)
			if rsa.VerifyPSS(pub, d.hash, h.Sum(nil), sig, &rsa.PSSOptions{SaltLength: p.saltlen, Hash: d.hash}) != nil {
				return 0
			}
			return 1
		case "ED25519":
			// ecd_item_verify: the parameters must be absent
			if alg.params != nil || pkey.typ != "ED25519" {
				return -1
			}
			pub, _ := pkey.key.(ed25519.PublicKey)
			if pub == nil {
				return -1
			}
			if !ed25519.Verify(pub, data, sig) {
				return 0
			}
			return 1
		}
		return -1
	}
	// EVP_PKEY_type(pknid) must be the key's base type
	keyAlg := map[string]string{"rsaEncryption": "RSA", "id-ecPublicKey": "EC", "DSA": "DSA", "dsaEncryption-old": "DSA", "SM2": "SM2"}[sa.pkey]
	if keyAlg != pkey.typ {
		return -1 // ASN1_R_WRONG_PUBLIC_KEY_TYPE
	}
	d, known := sslDigests[sa.md]
	if !known || d.hash == 0 || !d.hash.Available() {
		return -1
	}
	h := d.hash.New()
	h.Write(data)
	digest := h.Sum(nil)
	switch k := pkey.key.(type) {
	case *rsa.PublicKey:
		if rsa.VerifyPKCS1v15(k, d.hash, digest, sig) != nil {
			return 0
		}
		return 1
	case *ecdsa.PublicKey:
		if !ecdsa.VerifyASN1(k, digest, sig) {
			return 0
		}
		return 1
	case *dsa.PublicKey:
		var rs struct{ R, S *big.Int }
		if rest, err := asn1.Unmarshal(sig, &rs); err != nil || len(rest) != 0 {
			return 0
		}
		qlen := (k.Q.BitLen() + 7) / 8
		if len(digest) > qlen {
			digest = digest[:qlen]
		}
		if !dsa.Verify(k, digest, rs.R, rs.S) {
			return 0
		}
		return 1
	}
	return -1
}
