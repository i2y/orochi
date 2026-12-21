//go:build !orochi_nossl

// This file is a translation to Go, with changes, of parts of these files of
// OpenSSL 3.6:
//   crypto/x509/x_crl.c
//     Copyright 1995-2026 The OpenSSL Project Authors. All Rights Reserved.
//   crypto/x509/x509_cmp.c
//     Copyright 1995-2025 The OpenSSL Project Authors. All Rights Reserved.
//   crypto/x509/v3_crld.c
//     Copyright The OpenSSL Project Authors
// Licensed under the Apache License 2.0; its text is in section 3.9 of
// THIRD_PARTY_NOTICES.md.

// The CRL object of OpenSSL 3.6's verifier (crypto/x509/x_crl.c: the
// X509_CRL, X509_CRL_INFO and X509_REVOKED templates, crl_cb, setup_idp,
// crl_set_issuers, X509_REVOKED_cmp, def_crl_verify,
// crl_revoked_issuer_match and def_crl_lookup), with X509_CRL_cmp and
// X509_CRL_match of crypto/x509/x509_cmp.c and the ISSUING_DIST_POINT
// template of crypto/x509/v3_crld.c.
//
// orochi: how this differs from OpenSSL:
//   - The DER is read as for certificates (sslx509.go): lengths must be
//     definite.
//   - The revoked entries are sorted by serial number with a stable sort,
//     where def_crl_lookup calls the C library's qsort, which may reorder
//     entries with the same serial number. When two such entries both
//     match the certificate's issuer, the first one decides the result: an
//     entry with the reason removeFromCRL makes the certificate not
//     revoked, any other entry makes it revoked. Here the entry that comes
//     first in the CRL is found; OpenSSL may find the other one.

package vm

import (
	"bytes"
	"crypto/sha1"
	"sort"
)

// The idp_flags of an X509_CRL (crypto/x509/x509_local.h).
const (
	idpPresent  = 0x1
	idpInvalid  = 0x2
	idpOnlyUser = 0x4
	idpOnlyCA   = 0x8
	idpOnlyAttr = 0x10
	idpIndirect = 0x20
	idpReasons  = 0x40

	crlReasonNone          = -1
	crlReasonRemoveFromCRL = 8
)

// sslX509Revoked is X509_REVOKED with the cached issuer and reason.
type sslX509Revoked struct {
	serial sslASN1Integer
	exts   []sslX509Ext
	issuer []sslX509GeneralName // nil: the CRL issuer
	reason int
}

// sslIssuingDistPoint is ISSUING_DIST_POINT.
type sslIssuingDistPoint struct {
	distpoint       *sslDistPointName
	onlyuser        bool
	onlyCA          bool
	onlysomereasons []byte
	hasReasons      bool
	indirectCRL     bool
	onlyattr        bool
}

// sslX509CRL is X509_CRL with the data crl_cb caches.
type sslX509CRL struct {
	der        []byte
	tbs        []byte
	version    int64
	tbsSigAlg  sslX509Algor
	sigAlg     sslX509Algor
	signature  []byte
	sigPadding int
	issuer     []byte
	issuerCan  []byte
	issuerEnts []sslX509NameEntry
	lastUpdate sslASN1Time
	nextUpdate *sslASN1Time
	revoked    []*sslX509Revoked
	hasRevoked bool
	exts       []sslX509Ext

	sha1Hash      [20]byte
	flags         uint32
	idp           *sslIssuingDistPoint
	idpFlags      int
	idpReasons    int
	akid          *sslAuthorityKeyID
	crlNumber     *sslASN1Integer
	baseCRLNumber *sslASN1Integer
}

func sslD2iBoolean(n *sslDERNode) (bool, bool) {
	if n.constructed || len(n.content) != 1 {
		return false, false
	}
	return n.content[0] != 0, true
}

func sslD2iIssuingDistPoint(value []byte) (*sslIssuingDistPoint, bool) {
	n, ok := sslExtTop(value)
	if !ok || n.class != 0 || n.tag != 16 || !n.constructed {
		return nil, false
	}
	parts, err := sslDERChildren(n.content)
	if err != nil {
		return nil, false
	}
	idp := &sslIssuingDistPoint{}
	i := 0
	next := func(tag int) *sslDERNode {
		if i < len(parts) && parts[i].class == 2 && parts[i].tag == tag {
			i++
			return parts[i-1]
		}
		return nil
	}
	if p := next(0); p != nil {
		inner, rest, err := sslParseDER(p.content)
		if err != nil || len(rest) != 0 || !p.constructed {
			return nil, false
		}
		if idp.distpoint, ok = sslD2iDistPointName(inner); !ok {
			return nil, false
		}
	}
	if p := next(1); p != nil {
		if idp.onlyuser, ok = sslD2iBoolean(p); !ok {
			return nil, false
		}
	}
	if p := next(2); p != nil {
		if idp.onlyCA, ok = sslD2iBoolean(p); !ok {
			return nil, false
		}
	}
	if p := next(3); p != nil {
		// onlySomeReasons [3] IMPLICIT BIT STRING
		bits, ok := sslD2iASN1Primitive(p, sslV_ASN1_BIT_STRING)
		if !ok {
			return nil, false
		}
		idp.onlysomereasons, idp.hasReasons = bits.data, true
	}
	if p := next(4); p != nil {
		if idp.indirectCRL, ok = sslD2iBoolean(p); !ok {
			return nil, false
		}
	}
	if p := next(5); p != nil {
		if idp.onlyattr, ok = sslD2iBoolean(p); !ok {
			return nil, false
		}
	}
	if i != len(parts) {
		return nil, false
	}
	return idp, true
}

// sslD2iIntegerExt decodes an ASN1_INTEGER or ASN1_ENUMERATED (tag) value.
func sslD2iIntegerExt(value []byte, tag int) (*sslASN1Integer, bool) {
	n, ok := sslExtTop(value)
	if !ok || !sslIsUniversal(n, tag) {
		return nil, false
	}
	v, ok := sslD2iASN1Integer(n, tag)
	if !ok {
		return nil, false
	}
	return &v, true
}

// sslD2iX509CRL is d2i_X509_CRL: the CRL at the start of der.
func sslD2iX509CRL(der []byte) (*sslX509CRL, []byte, error) {
	top, rest, err := sslParseDER(der)
	if err != nil || top.class != 0 || top.tag != 16 || !top.constructed {
		return nil, nil, errSSLD2i
	}
	parts, err := sslDERChildren(top.content)
	if err != nil || len(parts) != 3 {
		return nil, nil, errSSLD2i
	}
	tbs := parts[0]
	if tbs.class != 0 || tbs.tag != 16 || !tbs.constructed {
		return nil, nil, errSSLD2i
	}
	crl := &sslX509CRL{der: top.full, tbs: tbs.full, idpReasons: crldpAllReasons}
	var ok bool
	if crl.sigAlg, ok = sslD2iX509Algor(parts[1]); !ok {
		return nil, nil, errSSLD2i
	}
	if !sslIsUniversal(parts[2], sslV_ASN1_BIT_STRING) {
		return nil, nil, errSSLD2i
	}
	sig, ok := sslD2iASN1Primitive(parts[2], sslV_ASN1_BIT_STRING)
	if !ok {
		return nil, nil, errSSLD2i
	}
	crl.sigPadding = sig.flags & 0x07
	crl.signature = sig.data
	f, err := sslDERChildren(tbs.content)
	if err != nil {
		return nil, nil, errSSLD2i
	}
	i := 0
	if i < len(f) && sslIsUniversal(f[i], sslV_ASN1_INTEGER) {
		v, ok := sslD2iASN1Integer(f[i], sslV_ASN1_INTEGER)
		if !ok {
			return nil, nil, errSSLD2i
		}
		crl.version = sslASN1IntegerGet(v)
		i++
	}
	if i+3 > len(f) {
		return nil, nil, errSSLD2i
	}
	if crl.tbsSigAlg, ok = sslD2iX509Algor(f[i]); !ok {
		return nil, nil, errSSLD2i
	}
	i++
	if crl.issuerEnts, crl.issuerCan, ok = sslD2iX509Name(f[i]); !ok {
		return nil, nil, errSSLD2i
	}
	crl.issuer = f[i].full
	i++
	if crl.lastUpdate, ok = sslD2iASN1Time(f[i]); !ok {
		return nil, nil, errSSLD2i
	}
	i++
	if i < len(f) && f[i].class == 0 && (f[i].tag == vASN1UTCTime || f[i].tag == vASN1GeneralizedTim) {
		t, ok := sslD2iASN1Time(f[i])
		if !ok {
			return nil, nil, errSSLD2i
		}
		crl.nextUpdate = &t
		i++
	}
	if i < len(f) && f[i].class == 0 && f[i].tag == 16 {
		// revokedCertificates: a SEQUENCE OF (whose form is not checked)
		// X509_REVOKED, SEQUENCE { userCertificate INTEGER, revocationDate
		// Time, crlEntryExtensions Extensions OPTIONAL }
		entries, err := sslDERChildren(f[i].content)
		if err != nil {
			return nil, nil, errSSLD2i
		}
		crl.hasRevoked = true
		for _, e := range entries {
			if e.class != 0 || e.tag != 16 || !e.constructed {
				return nil, nil, errSSLD2i
			}
			ep, err := sslDERChildren(e.content)
			if err != nil || len(ep) < 2 || len(ep) > 3 || !sslIsUniversal(ep[0], sslV_ASN1_INTEGER) {
				return nil, nil, errSSLD2i
			}
			rev := &sslX509Revoked{}
			if rev.serial, ok = sslD2iASN1Integer(ep[0], sslV_ASN1_INTEGER); !ok {
				return nil, nil, errSSLD2i
			}
			if _, ok := sslD2iASN1Time(ep[1]); !ok {
				return nil, nil, errSSLD2i
			}
			if len(ep) == 3 {
				if rev.exts, ok = sslD2iExtensions(ep[2]); !ok {
					return nil, nil, errSSLD2i
				}
			}
			crl.revoked = append(crl.revoked, rev)
		}
		i++
	}
	if i < len(f) && f[i].class == 2 && f[i].tag == 0 {
		inner, r, err := sslParseDER(f[i].content)
		if err != nil || len(r) != 0 || !f[i].constructed {
			return nil, nil, errSSLD2i
		}
		if crl.exts, ok = sslD2iExtensions(inner); !ok {
			return nil, nil, errSSLD2i
		}
		i++
	}
	if i != len(f) {
		return nil, nil, errSSLD2i
	}
	crl.cb()
	return crl, rest, nil
}

// cb is the ASN1_OP_D2I_POST case of crl_cb.
func (crl *sslX509CRL) cb() {
	crl.sha1Hash = sha1.Sum(crl.der)
	if ext, i := sslX509GetExt(crl.exts, oidIssuingDistPoint); ext != nil {
		if idp, ok := sslD2iIssuingDistPoint(ext.value); ok {
			crl.idp = idp
			if !crl.setupIDP(idp) {
				crl.flags |= exflagINVALID
			}
		} else {
			crl.flags |= exflagINVALID
		}
	} else if i != -1 {
		crl.flags |= exflagINVALID
	}

	if ext, i := sslX509GetExt(crl.exts, oidAuthorityKeyID); ext != nil {
		if akid, ok := sslD2iAKID(ext.value); ok {
			crl.akid = akid
		} else {
			crl.flags |= exflagINVALID
		}
	} else if i != -1 {
		crl.flags |= exflagINVALID
	}

	if ext, i := sslX509GetExt(crl.exts, oidCRLNumber); ext != nil {
		if v, ok := sslD2iIntegerExt(ext.value, 2); ok {
			crl.crlNumber = v
		} else {
			crl.flags |= exflagINVALID
		}
	} else if i != -1 {
		crl.flags |= exflagINVALID
	}

	if ext, i := sslX509GetExt(crl.exts, oidDeltaCRL); ext != nil {
		if v, ok := sslD2iIntegerExt(ext.value, 2); ok {
			crl.baseCRLNumber = v
		} else {
			crl.flags |= exflagINVALID
		}
	} else if i != -1 {
		crl.flags |= exflagINVALID
	}
	/* Delta CRLs must have CRL number */
	if crl.baseCRLNumber != nil && crl.crlNumber == nil {
		crl.flags |= exflagINVALID
	}

	/*
	 * See if we have any unhandled critical CRL extensions and indicate
	 * this in a flag. We only currently handle IDP so anything else
	 * critical sets the flag.
	 */
	for _, ext := range crl.exts {
		if ext.oid == oidFreshestCRL {
			crl.flags |= exflagFRESHEST
		}
		if ext.critical {
			/* We handle IDP and deltas */
			if ext.oid == oidIssuingDistPoint || ext.oid == oidAuthorityKeyID || ext.oid == oidDeltaCRL {
				continue
			}
			crl.flags |= exflagCRITICAL
			break
		}
	}

	crl.setIssuers()
	crl.flags |= exflagSET

	// def_crl_lookup sorts the entries by serial number the first time it
	// runs; they are sorted here, once crl_set_issuers has read them in
	// their order, so that lookups from several verifications only read.
	sort.SliceStable(crl.revoked, func(i, j int) bool { return sslX509RevokedCmp(crl.revoked[i], crl.revoked[j]) < 0 })
}

// sslX509RevokedCmp is X509_REVOKED_cmp.
func sslX509RevokedCmp(a, b *sslX509Revoked) int {
	return sslASN1StringCmp(a.serial.typ, a.serial.mag, b.serial.typ, b.serial.mag)
}

// setIssuers is crl_set_issuers.
func (crl *sslX509CRL) setIssuers() {
	var gens []sslX509GeneralName
	for _, rev := range crl.revoked {
		ext, j := sslX509GetExt(rev.exts, oidCertIssuer)
		if ext != nil {
			gtmp, ok := sslD2iGeneralNames(ext.value)
			if !ok {
				crl.flags |= exflagINVALID
				return
			}
			gens = gtmp
		} else if j != -1 {
			crl.flags |= exflagINVALID
			return
		}
		rev.issuer = gens

		ext, j = sslX509GetExt(rev.exts, oidCRLReason)
		if ext != nil {
			reason, ok := sslD2iIntegerExt(ext.value, sslV_ASN1_ENUMERATED)
			if !ok {
				crl.flags |= exflagINVALID
				return
			}
			// The long of ASN1_ENUMERATED_get goes into an int.
			rev.reason = int(int32(sslASN1EnumeratedGet(*reason)))
		} else if j != -1 {
			crl.flags |= exflagINVALID
			return
		} else {
			rev.reason = crlReasonNone
		}

		/* Check for critical CRL entry extensions */
		for _, e := range rev.exts {
			if e.critical {
				if e.oid == oidCertIssuer {
					continue
				}
				crl.flags |= exflagCRITICAL
				break
			}
		}
	}
}

// setupIDP is setup_idp.
func (crl *sslX509CRL) setupIDP(idp *sslIssuingDistPoint) bool {
	idpOnly := 0
	/* Set various flags according to IDP */
	crl.idpFlags |= idpPresent
	if idp.onlyuser {
		idpOnly++
		crl.idpFlags |= idpOnlyUser
	}
	if idp.onlyCA {
		idpOnly++
		crl.idpFlags |= idpOnlyCA
	}
	if idp.onlyattr {
		idpOnly++
		crl.idpFlags |= idpOnlyAttr
	}
	if idpOnly > 1 {
		crl.idpFlags |= idpInvalid
	}
	if idp.indirectCRL {
		crl.idpFlags |= idpIndirect
	}
	if idp.hasReasons {
		crl.idpFlags |= idpReasons
		if len(idp.onlysomereasons) > 0 {
			crl.idpReasons = int(idp.onlysomereasons[0])
		}
		if len(idp.onlysomereasons) > 1 {
			crl.idpReasons |= int(idp.onlysomereasons[1]) << 8
		}
		crl.idpReasons &= crldpAllReasons
	}
	ret := sslDistPointSetDpname(idp.distpoint, crl.issuerEnts)
	/*
	 * RFC5280 specifies that if onlyContainsUserCerts, onlyContainsCACerts,
	 * indirectCRL, and OnlyContainsAttributeCerts are all FALSE, there must
	 * be either a distributionPoint field or an onlySomeReasons field present.
	 */
	if crl.idpFlags == idpPresent && idp.distpoint == nil {
		crl.idpFlags |= idpInvalid
	}
	return ret
}

// sslX509CRLCmp is X509_CRL_cmp: by issuer name.
func sslX509CRLCmp(a, b *sslX509CRL) int {
	return sslX509NameCmp(a.issuerCan, b.issuerCan)
}

// sslX509CRLMatch is X509_CRL_match: by SHA-1 fingerprint.
func sslX509CRLMatch(a, b *sslX509CRL) int {
	return bytes.Compare(a.sha1Hash[:], b.sha1Hash[:])
}

// sslX509CRLVerify is def_crl_verify.
func sslX509CRLVerify(crl *sslX509CRL, pkey *sslPKey) int {
	if sslX509AlgorCmp(crl.sigAlg, crl.tbsSigAlg) != 0 {
		return 0 // X509_R_CRL_SIGNATURE_ALGORITHM_MISMATCH
	}
	return sslASN1ItemVerify(crl.sigAlg, crl.signature, crl.sigPadding, crl.tbs, pkey)
}

// sslCRLRevokedIssuerMatch is crl_revoked_issuer_match.
func sslCRLRevokedIssuerMatch(crl *sslX509CRL, nm []byte, rev *sslX509Revoked) bool {
	if rev.issuer == nil {
		if nm == nil {
			return true
		}
		return sslX509NameCmp(nm, crl.issuerCan) == 0
	}
	if nm == nil {
		nm = crl.issuerCan
	}
	for _, gen := range rev.issuer {
		if gen.typ != genDirName {
			continue
		}
		if sslX509NameCmp(nm, gen.dirnCanon) == 0 {
			return true
		}
	}
	return false
}

// sslDefCRLLookup is def_crl_lookup: 0 if the serial number is not in the
// CRL for the issuer, 1 if it is, 2 if its entry is removeFromCRL. The
// entries were sorted when the CRL was decoded.
func sslDefCRLLookup(crl *sslX509CRL, serial sslASN1Integer, issuer []byte) (int, *sslX509Revoked) {
	if !crl.hasRevoked {
		return 0, nil
	}
	cmp := sslX509RevokedCmp
	rtmp := &sslX509Revoked{serial: serial}
	idx := sort.Search(len(crl.revoked), func(i int) bool { return cmp(crl.revoked[i], rtmp) >= 0 })
	if idx >= len(crl.revoked) || cmp(crl.revoked[idx], rtmp) != 0 {
		return 0, nil
	}
	/* Need to look for matching name */
	for ; idx < len(crl.revoked); idx++ {
		rev := crl.revoked[idx]
		if sslASN1IntegerCmp(rev.serial, serial) != 0 {
			return 0, nil
		}
		if sslCRLRevokedIssuerMatch(crl, issuer, rev) {
			if rev.reason == crlReasonRemoveFromCRL {
				return 2, rev
			}
			return 1, rev
		}
	}
	return 0, nil
}
