//go:build !orochi_nossl

// This file is a translation to Go, with changes, of parts of these files of
// OpenSSL 3.6:
//   crypto/x509/x509_vfy.c
//     Copyright 1995-2026 The OpenSSL Project Authors. All Rights Reserved.
//   crypto/x509/x509_cmp.c
//     Copyright 1995-2025 The OpenSSL Project Authors. All Rights Reserved.
//   crypto/x509/x509_trust.c
//     Copyright 1999-2023 The OpenSSL Project Authors. All Rights Reserved.
//   crypto/asn1/a_time.c
//     Copyright 1999-2025 The OpenSSL Project Authors. All Rights Reserved.
//   crypto/o_time.c
//     Copyright 2001-2021 The OpenSSL Project Authors. All Rights Reserved.
//   ssl/ssl_cert.c
//     Copyright 1995-2026 The OpenSSL Project Authors. All Rights Reserved.
//     Copyright (c) 2002, Oracle and/or its affiliates. All rights reserved
// Licensed under the Apache License 2.0; its text is in section 3.9 of
// THIRD_PARTY_NOTICES.md.

// A port of OpenSSL 3.6's certificate chain verification
// (crypto/x509/x509_vfy.c: X509_verify_cert, x509_verify_x509,
// verify_chain, build_chain, get1_trusted_issuer, X509_STORE_CTX_get1_issuer,
// get0_best_issuer_sk, check_issued, lookup_cert_match, check_trust,
// check_purpose, check_extensions, check_curve, check_auth_level,
// check_key_level, check_sig_level, check_id, check_hosts, check_policy,
// check_revocation, check_cert_crl, check_crl_time, get_crl_sk,
// crl_extension_match, check_delta_base, get_delta_sk, get_crl_score,
// crl_akid_check, check_crl_path, check_crl_chain, idp_check_dp,
// crldp_check_crlissuer, crl_crldp_check, get_crl_delta, check_crl,
// cert_crl, internal_verify, ossl_x509_check_cert_time, X509_cmp_time,
// X509_get_pubkey_parameters, check_name_constraints and has_san_id), with
// X509_check_trust and its helpers (crypto/x509/x509_trust.c),
// X509_chain_check_suiteb and X509_CRL_check_suiteb
// (crypto/x509/x509_cmp.c), ossl_asn1_time_to_tm, ASN1_TIME_diff and
// ASN1_TIME_compare (crypto/asn1/a_time.c), OPENSSL_gmtime_adj and
// OPENSSL_gmtime_diff (crypto/o_time.c), and the part of ssl_verify_internal
// (ssl/ssl_cert.c) that sets up the X509_STORE_CTX for a TLS connection.
//
// _ssl installs no verify callback, so the callback is OpenSSL's
// null_callback: the first error ends the verification, and ctx.err and
// ctx.errorDepth hold it.
//
// orochi: how this differs from OpenSSL:
//   - Certificate policies are evaluated (sslx509pcy.go) with an empty user
//     policy set, the only one _ssl can configure.
//   - The RFC 3779 path checks (X509v3_asid_validate_path,
//     X509v3_addr_validate_path) are not ported: certificates with IP
//     address or AS identifier delegation extensions are not checked
//     against their issuers.
//   - There are no OCSP responses (_ssl never asks for them), so the OCSP
//     checks of check_revocation see none, as OpenSSL does when no
//     response was received. DANE and raw public keys are not used by _ssl.
//   - The Suite B flags that ssl_verify_internal takes from a "SUITEB128"
//     cipher string (tls1_suiteb) are not set; X509_V_FLAG_SUITEB_* set in
//     verify_flags are honored.
//   - DSA keys without domain parameters are undecodable here (pkey nil);
//     OpenSSL decodes them and X509_get_pubkey_parameters copies the
//     parameters of the issuer's key into them.

package vm

import (
	"crypto/sha256"
	"crypto/x509"
	"slices"
	"time"
)

// The trust results of X509_check_trust (include/openssl/x509_vfy.h.in)
// are x509TrustTrusted, x509TrustRejected and x509TrustUntrusted.

// The CRL score values of x509_vfy.c.
const (
	crlScoreNoCritical  = 0x100 /* No unhandled critical extensions */
	crlScoreScope       = 0x080 /* certificate is within CRL scope */
	crlScoreTime        = 0x040 /* CRL times valid */
	crlScoreIssuerName  = 0x020 /* Issuer name matches certificate */
	crlScoreValid       = crlScoreNoCritical | crlScoreTime | crlScoreScope
	crlScoreIssuerCert  = 0x018 /* CRL issuer is certificate issuer */
	crlScoreSamePath    = 0x008 /* CRL issuer is on certificate path */
	crlScoreAKID        = 0x004 /* CRL issuer matches CRL AKID */
	crlScoreTimeDelta   = 0x002 /* Have a delta CRL with valid times */
	vOCSPCertstatusGood = 0
	vOCSPCertstatusRevd = 1
)

// The search bits of build_chain.
const (
	sDoUntrusted = 1 << 0 /* Search untrusted chain */
	sDoTrusted   = 1 << 1 /* Search trusted store */
	sDoAlternate = 1 << 2 /* Retry with pruned alternate chain */
)

// minbits_table: the security bits that an authentication level asks of
// keys and signatures.
var sslMinbitsTable = [...]int{80, 112, 128, 192, 256}

// sslVerifyParam is the X509_VERIFY_PARAM of the X509_STORE_CTX that
// ssl_verify_internal sets up: the flags of the context (CPython's
// verify_flags) and of the "default" table entry, depth 100, the purpose
// and trust of "ssl_server" or "ssl_client", the security level as the
// authentication level, and the host or IP address check_hostname set.
type sslVerifyParam struct {
	flags     uint64
	depth     int
	purpose   int
	trust     int
	authLevel int
	hostflags uint32
	hosts     []string
	ip        []byte
	checkTime int64
}

// sslNewVerifyParam builds the parameters of ssl_verify_internal. server
// is true when a server verifies a client certificate.
func sslNewVerifyParam(ctxFlags uint64, server bool, secLevel int, hostflags uint32, host string, ip []byte) *sslVerifyParam {
	p := &sslVerifyParam{
		// X509_STORE_CTX_init inherits the store's parameters and those
		// of "default" (X509_V_FLAG_TRUSTED_FIRST, depth 100); the flags
		// of the parameters accumulate.
		flags:     ctxFlags | X509_V_FLAG_TRUSTED_FIRST,
		depth:     100,
		authLevel: secLevel,
		hostflags: hostflags,
		ip:        ip,
	}
	// X509_STORE_CTX_set_default(ctx, s->server ? "ssl_client" : "ssl_server")
	if server {
		p.purpose, p.trust = x509PurposeSSLClient, x509TrustSSLClient
	} else {
		p.purpose, p.trust = x509PurposeSSLServer, x509TrustSSLServer
	}
	if host != "" {
		p.hosts = []string{host}
	}
	return p
}

// sslX509StoreCtx is X509_STORE_CTX.
type sslX509StoreCtx struct {
	store        *sslX509Store
	param        *sslVerifyParam
	cert         *sslX509
	untrusted    []*sslX509
	hasUntrusted bool
	// rejectDistrusted installs _ssl_verify_callback, which the context's
	// SSL_CTX_set_verify gives every handshake.
	rejectDistrusted bool
	chain            []*sslX509
	numUntrusted     int

	err             int
	errorDepth      int
	currentCert     *sslX509
	currentIssuer   *sslX509
	currentCRL      *sslX509CRL
	currentCRLScore int
	currentReasons  int

	parent *sslX509StoreCtx
}

// sslX509StoreCtxInit is X509_STORE_CTX_init. The caller holds the store
// lock for the whole verification.
func sslX509StoreCtxInit(store *sslX509Store, x *sslX509, chain []*sslX509, param *sslVerifyParam) *sslX509StoreCtx {
	return &sslX509StoreCtx{
		store:        store,
		param:        param,
		cert:         x,
		untrusted:    chain,
		hasUntrusted: chain != nil,
	}
}

// verifyCB is null_callback, or _ssl_verify_callback in a handshake: a
// certificate whose public key is on the distrusted list fails the chain
// with X509_V_ERR_CERT_REJECTED.
func (ctx *sslX509StoreCtx) verifyCB(ok int) int {
	if !ctx.rejectDistrusted || ok == 0 || ctx.currentCert == nil {
		return ok
	}
	digest := sha256.Sum256(ctx.currentCert.spki)
	if slices.Contains(sslDistrustedSPKI, digest) {
		ctx.err = X509_V_ERR_CERT_REJECTED
		return 0
	}
	return ok
}

// verifyCbCert is verify_cb_cert.
func (ctx *sslX509StoreCtx) verifyCbCert(x *sslX509, depth, err int) int {
	if depth < 0 {
		depth = ctx.errorDepth
	} else {
		ctx.errorDepth = depth
	}
	if x != nil {
		ctx.currentCert = x
	} else if depth < len(ctx.chain) {
		ctx.currentCert = ctx.chain[depth]
	} else {
		ctx.currentCert = nil
	}
	if err != X509_V_OK {
		ctx.err = err
	}
	return ctx.verifyCB(0)
}

// verifyCbCRL is verify_cb_crl.
func (ctx *sslX509StoreCtx) verifyCbCRL(err int) int {
	ctx.err = err
	return ctx.verifyCB(0)
}

// verifyCbOCSP is verify_cb_ocsp.
func (ctx *sslX509StoreCtx) verifyCbOCSP(err int) int {
	ctx.err = err
	return ctx.verifyCB(0)
}

// cbFailIf is CB_FAIL_IF without the return: true when the caller must
// return 0.
func (ctx *sslX509StoreCtx) cbFailIf(cond bool, x *sslX509, depth, err int) bool {
	return cond && ctx.verifyCbCert(x, depth, err) == 0
}

// X509VerifyCert is X509_verify_cert: 1 if the chain verifies, 0 or -1 if
// not, with the error in ctx.err.
func (ctx *sslX509StoreCtx) X509VerifyCert() int {
	return ctx.verifyX509()
}

// verifyX509 is x509_verify_x509.
func (ctx *sslX509StoreCtx) verifyX509() int {
	if ctx.cert == nil {
		/* X509_R_NO_CERT_SET_FOR_US_TO_VERIFY */
		ctx.err = X509_V_ERR_INVALID_CALL
		return -1
	}
	if ctx.chain != nil {
		/*
		 * This X509_STORE_CTX has already been used to verify a cert. We
		 * cannot do another one.
		 */
		ctx.err = X509_V_ERR_INVALID_CALL
		return -1
	}
	ctx.chain = []*sslX509{ctx.cert}
	ctx.numUntrusted = 1

	/* If the peer's public key is too weak, we can stop early. */
	if ctx.cbFailIf(!ctx.checkCertKeyLevel(ctx.cert), ctx.cert, 0, X509_V_ERR_EE_KEY_TOO_SMALL) {
		return 0
	}

	ret := ctx.verifyChain()

	/*
	 * Safety-net.  If we are returning an error, we must also set ctx->error,
	 * so that the chain is not considered verified should the error be ignored
	 * (e.g. TLS with SSL_VERIFY_NONE).
	 */
	if ret <= 0 && ctx.err == X509_V_OK {
		ctx.err = X509_V_ERR_UNSPECIFIED
	}
	return ret
}

// verifyChain is verify_chain.
func (ctx *sslX509StoreCtx) verifyChain() int {
	ok := ctx.buildChain()
	if ok <= 0 {
		return ok
	}
	if ok = ctx.checkExtensions(); ok <= 0 {
		return ok
	}
	if ok = ctx.checkAuthLevel(); ok <= 0 {
		return ok
	}
	if ok = ctx.checkID(); ok <= 0 {
		return ok
	}
	if !sslX509GetPubkeyParameters(ctx.chain) {
		return -1
	}
	if ok = ctx.checkRevocation(); ok <= 0 {
		return ok
	}

	errDepth, err := sslX509ChainCheckSuiteb(nil, ctx.chain, ctx.param.flags)
	if err != X509_V_OK {
		ctx.errorDepth = errDepth
	}
	if ctx.cbFailIf(err != X509_V_OK, nil, ctx.errorDepth, err) {
		return 0
	}

	/* Verify chain signatures and expiration times */
	if ok = ctx.internalVerify(); ok <= 0 {
		return ok
	}

	if ok = ctx.checkNameConstraints(); ok <= 0 {
		return ok
	}

	/*
	 * RFC 3779 path validation (X509v3_asid_validate_path,
	 * X509v3_addr_validate_path) is not ported.
	 */

	/* If we get this far evaluate policies */
	if ctx.param.flags&X509_V_FLAG_POLICY_CHECK != 0 {
		ok = ctx.checkPolicy()
	}
	return ok
}

// checkPolicy is check_policy. _ssl sets no policies in the
// X509_VERIFY_PARAM, so the user policy set is always empty.
func (ctx *sslX509StoreCtx) checkPolicy() int {
	if ctx.parent != nil {
		return 1
	}
	/*
	 * DANE (a bare trust anchor public key) is not used by _ssl.
	 */
	ret, _ := sslX509PolicyCheck(ctx.chain, nil, ctx.param.flags)

	if ret == x509PcyTreeInternal {
		/* ERR_R_X509_LIB */
		ctx.err = X509_V_ERR_OUT_OF_MEM
		return -1
	}
	/* Invalid or inconsistent extensions */
	if ret == x509PcyTreeInvalid {
		cbcalled := false

		/* Locate certificates with bad extensions and notify callback. */
		for i, x := range ctx.chain {
			if x.exFlags&exflagINVALIDPOLICY != 0 {
				cbcalled = true
			}
			if ctx.cbFailIf(x.exFlags&exflagINVALIDPOLICY != 0, x, i, X509_V_ERR_INVALID_POLICY_EXTENSION) {
				return 0
			}
		}
		if !cbcalled {
			/* Should not be able to get here: ERR_R_INTERNAL_ERROR */
			return 0
		}
		/* The callback ignored the error so we return success */
		return 1
	}
	if ret == x509PcyTreeFailure {
		ctx.currentCert = nil
		ctx.err = X509_V_ERR_NO_EXPLICIT_POLICY
		return ctx.verifyCB(0)
	}
	if ret != x509PcyTreeValid {
		/* ERR_R_INTERNAL_ERROR */
		return 0
	}

	if ctx.param.flags&X509_V_FLAG_NOTIFY_POLICY != 0 {
		ctx.currentCert = nil
		/*
		 * Verification errors need to be "sticky", a callback may have allowed
		 * an SSL handshake to continue despite an error, and we must then
		 * remain in an error state.  Therefore, we MUST NOT clear earlier
		 * verification errors by setting the error to X509_V_OK.
		 */
		if ctx.verifyCB(2) == 0 {
			return 0
		}
	}
	return 1
}

// sslX509GetPubkeyParameters is X509_get_pubkey_parameters(NULL, chain).
// No key decoded here lacks its parameters, so the search ends at the
// first certificate, which must have a public key.
func sslX509GetPubkeyParameters(chain []*sslX509) bool {
	for _, x := range chain {
		if x.pkey == nil {
			/* X509_R_UNABLE_TO_GET_CERTS_PUBLIC_KEY */
			return false
		}
		break
	}
	return true
}

// get1TrustedIssuer is get1_trusted_issuer with the store's get_issuer,
// X509_STORE_CTX_get1_issuer.
func (ctx *sslX509StoreCtx) get1TrustedIssuer(x *sslX509) (int, *sslX509) {
	return ctx.get1Issuer(x)
}

// get1Issuer is X509_STORE_CTX_get1_issuer: 1 and the issuer when found
// in the store, 0 if not.
func (ctx *sslX509StoreCtx) get1Issuer(x *sslX509) (int, *sslX509) {
	ret, obj := ctx.store.getBySubjectLocked(x509LUX509, x.issuerCan)
	if ret != 1 {
		return ret, nil
	}
	/* quick happy path: certificate matches and is currently valid */
	if ctx.checkIssued(x, obj.x509) {
		if ctx.checkCertTime(obj.x509, -1) != 0 {
			return 1, obj.x509
		}
	}
	certs := ctx.store.get1CertsLocked(x.issuerCan)
	issuer := ctx.get0BestIssuerSk(false, false /* allow duplicates */, certs, x)
	if issuer != nil {
		return 1, issuer
	}
	return 0, nil
}

// skX509Contains is sk_X509_contains.
func skX509Contains(sk []*sslX509, cert *sslX509) bool {
	for _, c := range sk {
		if sslX509Cmp(c, cert) == 0 {
			return true
		}
	}
	return false
}

// get0BestIssuerSk is get0_best_issuer_sk: the first issuer of x in sk
// that check_issued accepts and whose validity period holds, else the one
// of those that expires last.
func (ctx *sslX509StoreCtx) get0BestIssuerSk(checkSigningAllowed, noDup bool, sk []*sslX509, x *sslX509) *sslX509 {
	var issuer *sslX509
	for _, candidate := range sk {
		if noDup && !(x.exFlags&exflagSI != 0 && len(ctx.chain) == 1) && skX509Contains(ctx.chain, candidate) {
			continue
		}
		if ctx.checkIssued(x, candidate) {
			if checkSigningAllowed && sslX509SigningAllowed(candidate, x) != X509_V_OK {
				continue
			}
			if ctx.checkCertTime(candidate, -1) != 0 {
				return candidate
			}
			/*
			 * Leave in *issuer the first match that has the latest expiration
			 * date so we return nearest match if no certificate time is OK.
			 */
			if issuer == nil || sslASN1TimeCompare(candidate.notAfter, issuer.notAfter) > 0 {
				issuer = candidate
			}
		}
	}
	return issuer
}

// checkIssued is check_issued.
func (ctx *sslX509StoreCtx) checkIssued(x, issuer *sslX509) bool {
	return sslX509LikelyIssued(issuer, x) == X509_V_OK
}

// lookupCertMatch is lookup_cert_match: 1 and the store certificate equal
// to x, 0 if there is none.
func (ctx *sslX509StoreCtx) lookupCertMatch(x *sslX509) (int, *sslX509) {
	/* Lookup all certs with matching subject name */
	certs := ctx.store.get1CertsLocked(x.subjectCan)
	/* Look for exact match */
	for _, xtmp := range certs {
		if sslX509Cmp(xtmp, x) == 0 {
			return 1, xtmp
		}
	}
	return 0, nil
}

// checkTrust is check_trust (without DANE).
func (ctx *sslX509StoreCtx) checkTrust(numUntrusted int) int {
	num := len(ctx.chain)
	var x *sslX509
	i := numUntrusted

	/*
	 * Check trusted certificates in chain at depth num_untrusted and up.
	 * Note, that depths 0..num_untrusted-1 may also contain trusted
	 * certificates, but the caller is expected to have already checked those,
	 * and wants to incrementally check just any added since.
	 */
	for ; i < num; i++ {
		x = ctx.chain[i]
		trust := sslX509CheckTrust(x, ctx.param.trust, 0)
		/* If explicitly trusted (so not neutral nor rejected) return trusted */
		if trust == x509TrustTrusted {
			return x509TrustTrusted
		}
		if trust == x509TrustRejected {
			return ctx.trustRejected(x, i)
		}
	}

	/*
	 * If we are looking at a trusted certificate, and accept partial chains,
	 * the chain is PKIX trusted.
	 */
	if numUntrusted < num {
		if ctx.param.flags&X509_V_FLAG_PARTIAL_CHAIN != 0 {
			return x509TrustTrusted
		}
		return x509TrustUntrusted
	}

	if numUntrusted == num && ctx.param.flags&X509_V_FLAG_PARTIAL_CHAIN != 0 {
		/*
		 * Last-resort call with no new trusted certificates, check the leaf
		 * for a direct trust store match.
		 */
		i = 0
		x = ctx.chain[i]
		res, mx := ctx.lookupCertMatch(x)
		if res < 0 {
			return res
		}
		if res == 0 {
			return x509TrustUntrusted
		}

		/*
		 * Check explicit auxiliary trust/reject settings.  If none are set,
		 * we'll accept X509_TRUST_UNTRUSTED when not self-signed.
		 */
		trust := sslX509CheckTrust(mx, ctx.param.trust, 0)
		if trust == x509TrustRejected {
			return ctx.trustRejected(x, i)
		}

		/* Replace leaf with trusted match */
		ctx.chain[0] = mx
		ctx.numUntrusted = 0
		return x509TrustTrusted
	}

	/*
	 * If no trusted certs in chain at all return untrusted and allow
	 * standard (no issuer cert) etc errors to be indicated.
	 */
	return x509TrustUntrusted
}

// trustRejected is the "rejected:" exit of check_trust.
func (ctx *sslX509StoreCtx) trustRejected(x *sslX509, i int) int {
	if ctx.verifyCbCert(x, i, X509_V_ERR_CERT_REJECTED) == 0 {
		return x509TrustRejected
	}
	return x509TrustUntrusted
}

// The trust OIDs of the X509_TRUST table (crypto/x509/x509_trust.c,
// trstandard): NID_client_auth, NID_server_auth, NID_email_protect,
// NID_code_sign, NID_OCSP_sign, NID_ad_OCSP and NID_time_stamp.
var sslTrustOIDs = map[int]string{
	2: "1.3.6.1.5.5.7.3.2",
	3: "1.3.6.1.5.5.7.3.1",
	4: "1.3.6.1.5.5.7.3.4",
	5: "1.3.6.1.5.5.7.3.3",
	6: "1.3.6.1.5.5.7.3.9",
	7: "1.3.6.1.5.5.7.48.1",
	8: "1.3.6.1.5.5.7.3.8",
}

// sslX509CheckTrust is X509_check_trust for the standard trust ids.
func sslX509CheckTrust(x *sslX509, id int, flags int) int {
	/* We get this as a default value */
	if id == x509TrustDefault {
		return sslObjTrust(oidAnyExtendedKU, x, flags|x509TrustDoSSCompat)
	}
	switch id {
	case x509TrustCompat:
		return sslTrustCompat(x, flags)
	case 2, 3, 4, 5, 8:
		/* trust_1oidany */
		flags |= x509TrustDoSSCompat | x509TrustOKAnyEKU
		return sslObjTrust(sslTrustOIDs[id], x, flags)
	case 6, 7:
		/* trust_1oid */
		flags &^= x509TrustDoSSCompat | x509TrustOKAnyEKU
		return sslObjTrust(sslTrustOIDs[id], x, flags)
	}
	/* default_trust, obj_trust with a NID _ssl never passes */
	return sslObjTrust("", x, flags)
}

// sslTrustCompat is trust_compat.
func sslTrustCompat(x *sslX509, flags int) int {
	/* Call for side-effect of setting EXFLAG_SS for self-signed-certs */
	if x.X509CheckPurpose(-1, false) != 1 {
		return x509TrustUntrusted
	}
	if flags&x509TrustNoSSCompat == 0 && x.exFlags&exflagSS != 0 {
		return x509TrustTrusted
	}
	return x509TrustUntrusted
}

// sslObjTrust is obj_trust: id is the object identifier of the trust NID.
func sslObjTrust(id string, x *sslX509, flags int) int {
	ax := x.aux
	match := func(obj string) bool {
		return obj == id && id != "" || obj == oidAnyExtendedKU && flags&x509TrustOKAnyEKU != 0
	}
	if ax != nil && ax.reject != nil {
		for _, obj := range ax.reject {
			if match(obj) {
				return x509TrustRejected
			}
		}
	}
	if ax != nil && ax.trust != nil {
		for _, obj := range ax.trust {
			if match(obj) {
				return x509TrustTrusted
			}
		}
		/*
		 * Reject when explicit trust EKU are set and none match.
		 */
		return x509TrustRejected
	}
	if flags&x509TrustDoSSCompat == 0 {
		return x509TrustUntrusted
	}
	/*
	 * Not rejected, and there is no list of accepted uses, try compat.
	 */
	return sslTrustCompat(x, flags)
}

// buildChain is build_chain (without DANE): 1 when a trusted chain was
// built, 0 when the verify callback stopped, -1 on internal error.
func (ctx *sslX509StoreCtx) buildChain() int {
	num := len(ctx.chain)
	search := 0
	mayTrusted := false
	mayAlternate := false
	trust := x509TrustUntrusted
	altUntrusted := 0
	ok := 0

	intErr := func() int {
		ctx.err = X509_V_ERR_UNSPECIFIED
		return -1
	}

	/* Our chain starts with a single untrusted element. */
	if !(num == 1 && ctx.numUntrusted == num) {
		return intErr()
	}

	/*
	 * Set up search policy, untrusted if possible, trusted-first if enabled,
	 * which is the default.
	 */
	if ctx.hasUntrusted {
		search = sDoUntrusted
	}
	if search == 0 || ctx.param.flags&X509_V_FLAG_TRUSTED_FIRST != 0 {
		search |= sDoTrusted
	} else if ctx.param.flags&X509_V_FLAG_NO_ALT_CHAINS == 0 {
		mayAlternate = true
	}
	mayTrusted = true

	/*
	 * Shallow-copy the stack of untrusted certificates (with TLS, this is
	 * typically the content of the peer's certificate message) so we can make
	 * multiple passes over it, while free to remove elements as we go.
	 */
	skUntrusted := append([]*sslX509(nil), ctx.untrusted...)

	/*
	 * Still absurdly large, but arithmetically safe, a lower hard upper bound
	 * might be reasonable.
	 */
	const intMax = 1<<31 - 1
	if ctx.param.depth > intMax/2 {
		ctx.param.depth = intMax / 2
	}

	/*
	 * Try to extend the chain until we reach an ultimately trusted issuer.
	 * Build chains up to one longer the limit, later fail if we hit the limit,
	 * with an X509_V_ERR_CERT_CHAIN_TOO_LONG error code.
	 */
	maxDepth := ctx.param.depth + 1

	for search != 0 {
		var curr, issuer *sslX509

		num = len(ctx.chain)
		ctx.errorDepth = num - 1
		/*
		 * Look in the trust store if enabled for first lookup, or we've run
		 * out of untrusted issuers and search here is not disabled.
		 */
		if search&sDoTrusted != 0 {
			i := num
			if search&sDoAlternate != 0 {
				/*
				 * As high up the chain as we can, look for an alternative
				 * trusted issuer of an untrusted certificate that currently
				 * has an untrusted issuer.
				 */
				i = altUntrusted
			}
			curr = ctx.chain[i-1]

			/* Note: get1_trusted_issuer() must be used even if self-signed. */
			if num > maxDepth {
				ok = 0
			} else {
				ok, issuer = ctx.get1TrustedIssuer(curr)
			}

			if ok < 0 {
				trust = -1
				ctx.err = X509_V_ERR_STORE_LOOKUP
				break
			}

			if ok > 0 {
				selfSigned := sslX509SelfSigned(curr, false)

				if selfSigned < 0 {
					return intErr()
				}
				/*
				 * Alternative trusted issuer for a mid-chain untrusted cert?
				 * Pop the untrusted cert's successors and retry.
				 */
				if search&sDoAlternate != 0 {
					if !(num > i && i > 0 && selfSigned == 0) {
						return intErr()
					}
					search &^= sDoAlternate
					for ; num > i; num-- {
						ctx.chain = ctx.chain[:len(ctx.chain)-1]
					}
					ctx.numUntrusted = num
				}

				if selfSigned == 0 { /* untrusted not self-signed certificate */
					/* Grow the chain by trusted issuer */
					ctx.chain = append(ctx.chain, issuer)
					if selfSigned = sslX509SelfSigned(issuer, false); selfSigned < 0 {
						return intErr()
					}
				} else {
					/*
					 * We have a self-signed untrusted cert that has the same
					 * subject name (and perhaps keyid and/or serial number) as
					 * a trust anchor.  We must have an exact match to avoid
					 * possible impersonation via key substitution etc.
					 */
					if sslX509Cmp(curr, issuer) != 0 {
						/* Self-signed untrusted mimic. */
						ok = 0
					} else { /* curr "==" issuer */
						/*
						 * Replace self-signed untrusted certificate
						 * by its trusted matching issuer.
						 */
						num--
						ctx.numUntrusted = num
						ctx.chain[num] = issuer
					}
				}

				/*
				 * We've added a new trusted certificate to the chain, re-check
				 * trust.  If not done, and not self-signed look deeper.
				 * Whether or not we're doing "trusted first", we no longer
				 * look for untrusted certificates from the peer's chain.
				 */
				if ok != 0 {
					if !(ctx.numUntrusted <= num) {
						return intErr()
					}
					search &^= sDoUntrusted
					trust = ctx.checkTrust(num)
					if trust != x509TrustUntrusted {
						break
					}
					if selfSigned == 0 {
						continue
					}
				}
			}

			/*
			 * No dispositive decision, and either self-signed or no match, if
			 * we were doing untrusted-first, and alt-chains are not disabled,
			 * do that, by repeatedly losing one untrusted element at a time,
			 * and trying to extend the shorted chain.
			 */
			if search&sDoUntrusted == 0 {
				/* Continue search for a trusted issuer of a shorter chain? */
				if search&sDoAlternate != 0 {
					altUntrusted--
					if altUntrusted > 0 {
						continue
					}
				}
				/* Still no luck and no fallbacks left? */
				if !mayAlternate || search&sDoAlternate != 0 || ctx.numUntrusted < 2 {
					break
				}
				/* Search for a trusted issuer of a shorter chain */
				search |= sDoAlternate
				altUntrusted = ctx.numUntrusted - 1
			}
		}

		/*
		 * Try to extend chain with peer-provided untrusted certificate
		 */
		if search&sDoUntrusted != 0 {
			num = len(ctx.chain)
			if num != ctx.numUntrusted {
				return intErr()
			}
			curr = ctx.chain[num-1]
			if sslX509SelfSigned(curr, false) > 0 || num > maxDepth {
				issuer = nil
			} else {
				issuer = ctx.get0BestIssuerSk(false, true /* no_dup */, skUntrusted, curr)
			}
			if issuer == nil {
				/*
				 * Once we have reached a self-signed cert or num > max_depth
				 * or can't find an issuer in the untrusted list we stop looking
				 * there and start looking only in the trust store if enabled.
				 */
				search &^= sDoUntrusted
				if mayTrusted {
					search |= sDoTrusted
				}
				continue
			}

			/* Drop this issuer from future consideration */
			for k, c := range skUntrusted {
				if c == issuer {
					skUntrusted = append(skUntrusted[:k:k], skUntrusted[k+1:]...)
					break
				}
			}

			/* Grow the chain by untrusted issuer */
			ctx.chain = append(ctx.chain, issuer)
			ctx.numUntrusted++
		}
	}

	if trust < 0 { /* internal error */
		return trust
	}

	/*
	 * Last chance to make a trusted chain, direct leaf PKIX trust.
	 */
	num = len(ctx.chain)
	if num <= maxDepth {
		if trust == x509TrustUntrusted && num == ctx.numUntrusted {
			trust = ctx.checkTrust(num)
		}
	}

	switch trust {
	case x509TrustTrusted:
		return 1
	case x509TrustRejected:
		/* Callback already issued */
		return 0
	}
	switch ctx.err {
	case X509_V_ERR_ERROR_IN_CERT_NOT_BEFORE_FIELD, X509_V_ERR_CERT_NOT_YET_VALID,
		X509_V_ERR_ERROR_IN_CERT_NOT_AFTER_FIELD, X509_V_ERR_CERT_HAS_EXPIRED:
		return 0 /* Callback already done by ossl_x509_check_cert_time() */
	case X509_V_OK:
	default: /* A preliminary error has become final */
		return ctx.verifyCbCert(nil, num-1, ctx.err)
	}
	if ctx.cbFailIf(num > maxDepth, nil, num-1, X509_V_ERR_CERT_CHAIN_TOO_LONG) {
		return 0
	}
	if sslX509SelfSigned(ctx.chain[num-1], false) > 0 {
		if num == 1 {
			return ctx.verifyCbCert(nil, num-1, X509_V_ERR_DEPTH_ZERO_SELF_SIGNED_CERT)
		}
		return ctx.verifyCbCert(nil, num-1, X509_V_ERR_SELF_SIGNED_CERT_IN_CHAIN)
	}
	if ctx.numUntrusted < num {
		return ctx.verifyCbCert(nil, num-1, X509_V_ERR_UNABLE_TO_GET_ISSUER_CERT)
	}
	return ctx.verifyCbCert(nil, num-1, X509_V_ERR_UNABLE_TO_GET_ISSUER_CERT_LOCALLY)
}

// checkPurpose is check_purpose.
func (ctx *sslX509StoreCtx) checkPurpose(x *sslX509, purpose, depth, mustBeCA int) int {
	trOK := x509TrustUntrusted

	/*
	 * For trusted certificates we want to see whether any auxiliary trust
	 * settings trump the purpose constraints.
	 */
	if depth >= ctx.numUntrusted && purpose == ctx.param.purpose {
		trOK = sslX509CheckTrust(x, ctx.param.trust, x509TrustNoSSCompat)
	}

	switch trOK {
	case x509TrustTrusted:
		return 1
	case x509TrustRejected:
	default: /* can only be X509_TRUST_UNTRUSTED */
		switch x.X509CheckPurpose(purpose, mustBeCA > 0) {
		case 1:
			return 1
		case 0:
		default:
			if ctx.param.flags&X509_V_FLAG_X509_STRICT == 0 {
				return 1
			}
		}
	}
	return ctx.verifyCbCert(x, depth, X509_V_ERR_INVALID_PURPOSE)
}

// sslX509NameEntryCount is X509_NAME_entry_count.
func sslX509NameEntryCount(entries []sslX509NameEntry) int {
	return len(entries)
}

// checkExtensions is check_extensions.
func (ctx *sslX509StoreCtx) checkExtensions() int {
	plen := 0
	proxyPathLength := 0
	num := len(ctx.chain)
	flags := ctx.param.flags

	/*-
	 *  must_be_ca can have 1 of 3 values:
	 * -1: we accept both CA and non-CA certificates, to allow direct
	 *     use of self-signed certificates (which are marked as CA).
	 * 0:  we only accept non-CA certificates.  This is currently not
	 *     used, but the possibility is present for future extensions.
	 * 1:  we only accept CA certificates.  This is currently used for
	 *     all certificates in the chain except the leaf certificate.
	 */
	mustBeCA := -1

	var allowProxyCerts bool
	var purpose int
	/* CRL path validation */
	if ctx.parent != nil {
		allowProxyCerts = false
		purpose = x509PurposeCRLSign
	} else {
		allowProxyCerts = flags&X509_V_FLAG_ALLOW_PROXY_CERTS != 0
		purpose = ctx.param.purpose
	}

	for i := 0; i < num; i++ {
		x := ctx.chain[i]
		if ctx.cbFailIf(flags&X509_V_FLAG_IGNORE_CRITICAL == 0 && x.exFlags&exflagCRITICAL != 0,
			x, i, X509_V_ERR_UNHANDLED_CRITICAL_EXTENSION) {
			return 0
		}
		if ctx.cbFailIf(!allowProxyCerts && x.exFlags&exflagPROXY != 0,
			x, i, X509_V_ERR_PROXY_CERTIFICATES_NOT_ALLOWED) {
			return 0
		}
		ret := x.X509CheckCA()
		switch mustBeCA {
		case -1:
			if ctx.cbFailIf(flags&X509_V_FLAG_X509_STRICT != 0 && ret != 1 && ret != 0,
				x, i, X509_V_ERR_INVALID_CA) {
				return 0
			}
		case 0:
			if ctx.cbFailIf(ret != 0, x, i, X509_V_ERR_INVALID_NON_CA) {
				return 0
			}
		default:
			/* X509_V_FLAG_X509_STRICT is implicit for intermediate CAs */
			if ctx.cbFailIf(ret == 0 || ((i+1 < num || flags&X509_V_FLAG_X509_STRICT != 0) && ret != 1),
				x, i, X509_V_ERR_INVALID_CA) {
				return 0
			}
		}
		if num > 1 {
			/* Check for presence of explicit elliptic curve parameters */
			ret = sslCheckCurve(x)
			if ctx.cbFailIf(ret < 0, x, i, X509_V_ERR_UNSPECIFIED) {
				return 0
			}
			if ctx.cbFailIf(ret == 0, x, i, X509_V_ERR_EC_KEY_EXPLICIT_PARAMS) {
				return 0
			}
		}
		/*
		 * Do the following set of checks only if strict checking is requested
		 * and not for self-issued (including self-signed) EE (non-CA) certs
		 * because RFC 5280 does not apply to them according RFC 6818 section 2.
		 */
		if flags&X509_V_FLAG_X509_STRICT != 0 && num > 1 {
			if r := ctx.checkExtensionsStrict(x, i, num); r == 0 {
				return 0
			}
		}

		/* check_purpose() makes the callback as needed */
		if purpose >= 1 && ctx.checkPurpose(x, purpose, i, mustBeCA) == 0 {
			return 0
		}
		/* Check path length */
		if ctx.cbFailIf(i > 1 && x.exPathlen != -1 && int64(plen) > x.exPathlen+int64(proxyPathLength),
			x, i, X509_V_ERR_PATH_LENGTH_EXCEEDED) {
			return 0
		}
		/* Increment path length if not a self-issued intermediate CA */
		if i > 0 && x.exFlags&exflagSI == 0 {
			plen++
		}
		/*
		 * If this certificate is a proxy certificate, the next certificate
		 * must be another proxy certificate or a EE certificate.  If not,
		 * the next certificate must be a CA certificate.
		 */
		if x.exFlags&exflagPROXY != 0 {
			if x.exPcpathlen != -1 {
				if ctx.cbFailIf(int64(proxyPathLength) > x.exPcpathlen,
					x, i, X509_V_ERR_PROXY_PATH_LENGTH_EXCEEDED) {
					return 0
				}
				proxyPathLength = int(x.exPcpathlen)
			}
			proxyPathLength++
			mustBeCA = 0
		} else {
			mustBeCA = 1
		}
	}
	return 1
}

// checkExtensionsStrict is the X509_V_FLAG_X509_STRICT block of
// check_extensions: 0 when the callback stopped the verification.
func (ctx *sslX509StoreCtx) checkExtensionsStrict(x *sslX509, i, num int) int {
	/* Check Basic Constraints according to RFC 5280 section 4.2.1.9 */
	if x.exPathlen != -1 {
		if ctx.cbFailIf(x.exFlags&exflagCA == 0, x, i, X509_V_ERR_PATHLEN_INVALID_FOR_NON_CA) {
			return 0
		}
		if ctx.cbFailIf(x.exKusage&kuKeyCertSign == 0, x, i, X509_V_ERR_PATHLEN_WITHOUT_KU_KEY_CERT_SIGN) {
			return 0
		}
	}
	if ctx.cbFailIf(x.exFlags&exflagCA != 0 && x.exFlags&exflagBCONS != 0 && x.exFlags&exflagBCONSCRITICAL == 0,
		x, i, X509_V_ERR_CA_BCONS_NOT_CRITICAL) {
		return 0
	}
	/* Check Key Usage according to RFC 5280 section 4.2.1.3 */
	if x.exFlags&exflagCA != 0 {
		if ctx.cbFailIf(x.exFlags&exflagKUSAGE == 0, x, i, X509_V_ERR_CA_CERT_MISSING_KEY_USAGE) {
			return 0
		}
	} else {
		if ctx.cbFailIf(x.exKusage&kuKeyCertSign != 0, x, i, X509_V_ERR_KU_KEY_CERT_SIGN_INVALID_FOR_NON_CA) {
			return 0
		}
	}
	/* Check issuer is non-empty acc. to RFC 5280 section 4.1.2.4 */
	if ctx.cbFailIf(sslX509NameEntryCount(x.issuerEntries) == 0, x, i, X509_V_ERR_ISSUER_NAME_EMPTY) {
		return 0
	}
	/* Check subject is non-empty acc. to RFC 5280 section 4.1.2.6 */
	subjectCount := sslX509NameEntryCount(x.subjectEntries)
	if ctx.cbFailIf((x.exFlags&exflagCA != 0 || x.exKusage&kuCRLSign != 0 || !x.hasAltname) && subjectCount == 0,
		x, i, X509_V_ERR_SUBJECT_NAME_EMPTY) {
		return 0
	}
	if ctx.cbFailIf(subjectCount == 0 && x.hasAltname && x.exFlags&exflagSANCRITICAL == 0,
		x, i, X509_V_ERR_EMPTY_SUBJECT_SAN_NOT_CRITICAL) {
		return 0
	}
	/* Check SAN is non-empty according to RFC 5280 section 4.2.1.6 */
	if ctx.cbFailIf(x.hasAltname && len(x.altname) <= 0, x, i, X509_V_ERR_EMPTY_SUBJECT_ALT_NAME) {
		return 0
	}
	/* Check sig alg consistency acc. to RFC 5280 section 4.1.1.2 */
	if ctx.cbFailIf(sslX509AlgorCmp(x.sigAlg, x.tbsSigAlg) != 0, x, i, X509_V_ERR_SIGNATURE_ALGORITHM_INCONSISTENCY) {
		return 0
	}
	if ctx.cbFailIf(x.akid != nil && x.exFlags&exflagAKIDCRITICAL != 0, x, i, X509_V_ERR_AUTHORITY_KEY_IDENTIFIER_CRITICAL) {
		return 0
	}
	if ctx.cbFailIf(x.hasSKID && x.exFlags&exflagSKIDCRITICAL != 0, x, i, X509_V_ERR_SUBJECT_KEY_IDENTIFIER_CRITICAL) {
		return 0
	}
	if x.version >= 2 { /* X509_VERSION_3 */
		/* Check AKID presence acc. to RFC 5280 section 4.2.1.1 */
		if ctx.cbFailIf(i+1 < num && (x.akid == nil || !x.akid.hasKey),
			x, i, X509_V_ERR_MISSING_AUTHORITY_KEY_IDENTIFIER) {
			return 0
		}
		/* Check SKID presence acc. to RFC 5280 section 4.2.1.2 */
		if ctx.cbFailIf(x.exFlags&exflagCA != 0 && !x.hasSKID, x, i, X509_V_ERR_MISSING_SUBJECT_KEY_IDENTIFIER) {
			return 0
		}
	} else {
		if ctx.cbFailIf(len(x.exts) > 0, x, i, X509_V_ERR_EXTENSIONS_REQUIRE_VERSION_3) {
			return 0
		}
	}
	return 1
}

// sslHasSanID is has_san_id.
func sslHasSanID(x *sslX509, gtype int) bool {
	if !x.hasAltname {
		return false
	}
	for _, g := range x.altname {
		if g.typ == gtype {
			return true
		}
	}
	return false
}

// checkNameConstraints is check_name_constraints.
func (ctx *sslX509StoreCtx) checkNameConstraints() int {
	/* Check name constraints for all certificates */
	for i := len(ctx.chain) - 1; i >= 0; i-- {
		x := ctx.chain[i]

		/* Ignore self-issued certs unless last in chain */
		if i != 0 && x.exFlags&exflagSI != 0 {
			continue
		}

		/*
		 * Proxy certificates policy has an extra constraint, where the
		 * certificate subject MUST be the issuer with a single CN entry
		 * added.
		 * (RFC 3820: 3.4, 4.1.3 (a)(4))
		 */
		if x.exFlags&exflagPROXY != 0 {
			err := X509_V_OK
			tmpsubject := x.subjectEntries
			lastLoc := sslX509NameEntryCount(tmpsubject) - 1
			switch {
			case lastLoc < 1:
				/* Check that there are at least two RDNs */
				err = X509_V_ERR_PROXY_SUBJECT_NAME_VIOLATION
			case sslX509NameEntryCount(tmpsubject) != sslX509NameEntryCount(x.issuerEntries)+1:
				/*
				 * Check that there is exactly one more RDN in subject as
				 * there is in issuer.
				 */
				err = X509_V_ERR_PROXY_SUBJECT_NAME_VIOLATION
			case tmpsubject[lastLoc].set == tmpsubject[lastLoc-1].set:
				/*
				 * Check that the last subject component isn't part of a
				 * multi-valued RDN
				 */
				err = X509_V_ERR_PROXY_SUBJECT_NAME_VIOLATION
			default:
				/*
				 * Check that the last subject RDN is a commonName, and that
				 * all the previous RDNs match the issuer exactly: the
				 * subject with its last entry deleted
				 * (X509_NAME_delete_entry), compared by its canonical
				 * encoding
				 */
				canon, ok := sslX509NameCanonEntries(tmpsubject[:lastLoc])
				if !ok {
					canon = nil /* X509_NAME_cmp returns -2 */
				}
				if tmpsubject[lastLoc].oid != oidCommonName || sslX509NameCmp(canon, x.issuerCan) != 0 {
					err = X509_V_ERR_PROXY_SUBJECT_NAME_VIOLATION
				}
			}
			if ctx.cbFailIf(err != X509_V_OK, x, i, err) {
				return 0
			}
		}

		/*
		 * Check against constraints for all certificates higher in chain
		 * including trust anchor. Trust anchor not strictly speaking needed
		 * but if it includes constraints it is to be assumed it expects them
		 * to be obeyed.
		 */
		for j := len(ctx.chain) - 1; j > i; j-- {
			nc := ctx.chain[j].nc
			if nc == nil {
				continue
			}
			rv := sslNameConstraintsCheck(x, nc)

			/* If EE certificate check commonName too */
			if rv == X509_V_OK && i == 0 &&
				ctx.param.hostflags&x509CheckFlagNeverCheckSubject == 0 &&
				(ctx.param.hostflags&x509CheckFlagAlwaysCheckSubject != 0 || !sslHasSanID(x, genDNS)) {
				rv = sslNameConstraintsCheckCN(x, nc)
			}

			switch rv {
			case X509_V_OK:
			case X509_V_ERR_OUT_OF_MEM:
				return -1
			default:
				if ctx.cbFailIf(true, x, i, rv) {
					return 0
				}
			}
		}
	}
	return 1
}

// checkID is check_id.
func (ctx *sslX509StoreCtx) checkID() int {
	vpm := ctx.param
	x := ctx.cert

	if vpm.hosts != nil && ctx.checkHosts(x) <= 0 {
		if ctx.verifyCbCert(ctx.cert, 0, X509_V_ERR_HOSTNAME_MISMATCH) == 0 {
			return 0
		}
	}
	if vpm.ip != nil && sslX509CheckIP(x, vpm.ip, 0) <= 0 {
		if ctx.verifyCbCert(ctx.cert, 0, X509_V_ERR_IP_ADDRESS_MISMATCH) == 0 {
			return 0
		}
	}
	return 1
}

// checkHosts is check_hosts.
func (ctx *sslX509StoreCtx) checkHosts(x *sslX509) int {
	for _, name := range ctx.param.hosts {
		if sslX509CheckHost(x, name, 0, ctx.param.hostflags, nil) > 0 {
			return 1
		}
	}
	if len(ctx.param.hosts) == 0 {
		return 1
	}
	return 0
}

// checkKeyLevel is check_key_level.
func (ctx *sslX509StoreCtx) checkKeyLevel(pkey *sslPKey) bool {
	level := ctx.param.authLevel

	/*
	 * At security level zero, return without checking for a supported public
	 * key type.
	 */
	if level <= 0 {
		return true
	}
	/* Unsupported or malformed keys are not secure */
	if pkey == nil {
		return false
	}
	if level > len(sslMinbitsTable) {
		level = len(sslMinbitsTable)
	}
	return sslPKeySecurityBits(pkey) >= sslMinbitsTable[level-1]
}

// checkCertKeyLevel is check_cert_key_level.
func (ctx *sslX509StoreCtx) checkCertKeyLevel(cert *sslX509) bool {
	return ctx.checkKeyLevel(cert.pkey)
}

// sslCheckCurve is check_curve: 1 unless the key is an EC key decoded
// from explicit parameters (0), -1 without a key.
func sslCheckCurve(cert *sslX509) int {
	pkey := cert.pkey
	/* Unsupported or malformed key */
	if pkey == nil {
		return -1
	}
	if pkey.typ != "EC" {
		return 1
	}
	if pkey.explicitCurve {
		return 0
	}
	return 1
}

// checkSigLevel is check_sig_level.
func (ctx *sslX509StoreCtx) checkSigLevel(cert *sslX509) bool {
	level := ctx.param.authLevel
	if level <= 0 {
		return true
	}
	if level > len(sslMinbitsTable) {
		level = len(sslMinbitsTable)
	}
	/* X509_get_signature_info */
	if !cert.cacheOK() || cert.siginf.flags&x509SigInfoValid == 0 {
		return false
	}
	return cert.siginf.secbits >= sslMinbitsTable[level-1]
}

// checkAuthLevel is check_auth_level.
func (ctx *sslX509StoreCtx) checkAuthLevel() int {
	num := len(ctx.chain)
	if ctx.param.authLevel <= 0 {
		return 1
	}
	for i := 0; i < num; i++ {
		cert := ctx.chain[i]
		/*
		 * We've already checked the security of the leaf key, so here we only
		 * check the security of issuer keys.
		 */
		if ctx.cbFailIf(i > 0 && !ctx.checkCertKeyLevel(cert), cert, i, X509_V_ERR_CA_KEY_TOO_SMALL) {
			return 0
		}
		/*
		 * We also check the signature algorithm security of all certificates
		 * except those of the trust anchor at index num-1.
		 */
		if ctx.cbFailIf(i < num-1 && !ctx.checkSigLevel(cert), cert, i, X509_V_ERR_CA_MD_TOO_WEAK) {
			return 0
		}
	}
	return 1
}

// sslCheckSuiteB is check_suite_b. signOID is the signature algorithm, ""
// for none (-1).
func sslCheckSuiteB(pkey *sslPKey, signOID string, pflags *uint64) int {
	if pkey == nil || pkey.typ != "EC" {
		return X509_V_ERR_SUITE_B_INVALID_ALGORITHM
	}
	if pkey.curve == "" {
		return X509_V_ERR_SUITE_B_INVALID_CURVE
	}
	/* Check curve is consistent with LOS */
	switch pkey.curve {
	case "1.3.132.0.34": /* P-384 */
		/*
		 * Check signature algorithm is consistent with curve.
		 */
		if signOID != "" && signOID != "1.2.840.10045.4.3.3" {
			return X509_V_ERR_SUITE_B_INVALID_SIGNATURE_ALGORITHM
		}
		if *pflags&X509_V_FLAG_SUITEB_192_LOS == 0 {
			return X509_V_ERR_SUITE_B_LOS_NOT_ALLOWED
		}
		/* If we encounter P-384 we cannot use P-256 later */
		*pflags &^= X509_V_FLAG_SUITEB_128_LOS_ONLY
	case "1.2.840.10045.3.1.7": /* P-256 */
		if signOID != "" && signOID != "1.2.840.10045.4.3.2" {
			return X509_V_ERR_SUITE_B_INVALID_SIGNATURE_ALGORITHM
		}
		if *pflags&X509_V_FLAG_SUITEB_128_LOS_ONLY == 0 {
			return X509_V_ERR_SUITE_B_LOS_NOT_ALLOWED
		}
	default:
		return X509_V_ERR_SUITE_B_INVALID_CURVE
	}
	return X509_V_OK
}

// sslX509ChainCheckSuiteb is X509_chain_check_suiteb with x NULL: the
// error and its depth.
func sslX509ChainCheckSuiteb(x *sslX509, chain []*sslX509, flags uint64) (int, int) {
	tflags := flags
	if flags&X509_V_FLAG_SUITEB_128_LOS == 0 {
		return 0, X509_V_OK
	}
	var i int
	/* If no EE certificate passed in must be first in chain */
	if x == nil {
		x = chain[0]
		i = 1
	} else {
		i = 0
	}
	pk := x.pkey
	var rv int

	end := func() (int, int) {
		if rv != X509_V_OK {
			/* Invalid signature or LOS errors are for previous cert */
			if (rv == X509_V_ERR_SUITE_B_INVALID_SIGNATURE_ALGORITHM || rv == X509_V_ERR_SUITE_B_LOS_NOT_ALLOWED) && i != 0 {
				i--
			}
			/*
			 * If we have LOS error and flags changed then we are signing P-384
			 * with P-256. Use more meaningful error.
			 */
			if rv == X509_V_ERR_SUITE_B_LOS_NOT_ALLOWED && flags != tflags {
				rv = X509_V_ERR_SUITE_B_CANNOT_SIGN_P_384_WITH_P_256
			}
		}
		return i, rv
	}

	if x.version != 2 {
		rv = X509_V_ERR_SUITE_B_INVALID_VERSION
		/* Correct error depth */
		i = 0
		return end()
	}

	/* Check EE key only */
	rv = sslCheckSuiteB(pk, "", &tflags)
	if rv != X509_V_OK {
		/* Correct error depth */
		i = 0
		return end()
	}
	for ; i < len(chain); i++ {
		signOID := x.sigAlg.oid
		x = chain[i]
		if x.version != 2 {
			rv = X509_V_ERR_SUITE_B_INVALID_VERSION
			return end()
		}
		pk = x.pkey
		rv = sslCheckSuiteB(pk, signOID, &tflags)
		if rv != X509_V_OK {
			return end()
		}
	}

	/* Final check: root CA signature */
	rv = sslCheckSuiteB(pk, x.sigAlg.oid, &tflags)
	return end()
}

// sslX509CRLCheckSuiteb is X509_CRL_check_suiteb.
func sslX509CRLCheckSuiteb(crl *sslX509CRL, pk *sslPKey, flags uint64) int {
	if flags&X509_V_FLAG_SUITEB_128_LOS == 0 {
		return X509_V_OK
	}
	return sslCheckSuiteB(pk, crl.sigAlg.oid, &flags)
}

// checkRevocation is check_revocation.
func (ctx *sslX509StoreCtx) checkRevocation() int {
	flags := ctx.param.flags
	last := 0
	crlCheckEnabled := flags&X509_V_FLAG_CRL_CHECK != 0
	crlCheckAllEnabled := crlCheckEnabled && flags&X509_V_FLAG_CRL_CHECK_ALL != 0
	ocspCheckEnabled := flags&X509_V_FLAG_OCSP_RESP_CHECK != 0
	ocspCheckAllEnabled := ocspCheckEnabled && flags&X509_V_FLAG_OCSP_RESP_CHECK_ALL != 0

	if !crlCheckEnabled && !ocspCheckEnabled {
		return 1
	}

	if ocspCheckEnabled {
		/*
		 * certificate status checking with OCSP
		 */
		if ocspCheckAllEnabled {
			last = len(ctx.chain) - 1
		} else if !crlCheckAllEnabled && ctx.parent != nil {
			return 1 /* If checking CRL paths this isn't the EE certificate */
		}

		for i := 0; i <= last; i++ {
			ctx.errorDepth = i
			ctx.currentCert = ctx.chain[i]

			/* skip if cert is apparently self-signed */
			if ctx.currentCert.exFlags&exflagSS != 0 {
				continue
			}

			/* the issuer certificate is the next in the chain */
			ctx.currentIssuer = nil
			if i+1 < len(ctx.chain) {
				ctx.currentIssuer = ctx.chain[i+1]
			}
			if ctx.currentIssuer == nil {
				/*
				 * No issuer exists at i+1 — this is the partial-chain
				 * trust anchor. OCSP requires an issuer to build the
				 * CertID, so skip OCSP checking for this certificate.
				 */
				if flags&X509_V_FLAG_PARTIAL_CHAIN != 0 {
					continue
				}
				return ctx.verifyCbOCSP(X509_V_ERR_OCSP_VERIFY_FAILED)
			}

			ok := ctx.checkCertOCSPResp()

			/*
			 * In the case the certificate status is REVOKED, the verification
			 * can stop here.
			 */
			if ok == vOCSPCertstatusRevd {
				if ctx.err != 0 {
					return ctx.verifyCbOCSP(ctx.err)
				}
				return ctx.verifyCbOCSP(X509_V_ERR_OCSP_VERIFY_FAILED)
			}

			/*
			 * In the case the certificate status is GOOD, continue with the next
			 * certificate.
			 */
			if ok == vOCSPCertstatusGood {
				continue
			}

			/*
			 * As stated in RFC 6961 section 2.2: the client SHOULD attempt to
			 * validate the certificate using an alternative retrieval method,
			 * such as downloading the relevant CRL;
			 */
			if crlCheckAllEnabled || (crlCheckEnabled && i == 0) {
				if ok = ctx.checkCertCRL(); ok == 0 {
					return ok
				}
			} else {
				if ok = ctx.verifyCbOCSP(X509_V_ERR_OCSP_VERIFY_FAILED); ok == 0 {
					return ok
				}
			}
		}
	}

	if crlCheckEnabled && !ocspCheckAllEnabled {
		/* certificate status check with CRLs */
		if crlCheckAllEnabled {
			last = len(ctx.chain) - 1
		} else {
			/* If checking CRL paths this isn't the EE certificate */
			if ctx.parent != nil {
				return 1
			}
			last = 0
		}

		/*
		 * in the case that OCSP is only enabled for the server certificate
		 * and CRL for the complete chain, the rest of the chain has to be
		 * checked here
		 */
		i := 0
		if ocspCheckEnabled && crlCheckAllEnabled {
			i = 1
		}
		for ; i <= last; i++ {
			ctx.errorDepth = i
			if ok := ctx.checkCertCRL(); ok == 0 {
				return ok
			}
		}
	}
	return 1
}

// checkCertOCSPResp is check_cert_ocsp_resp with no OCSP responses, which
// is all _ssl ever has.
func (ctx *sslX509StoreCtx) checkCertOCSPResp() int {
	return X509_V_ERR_OCSP_NO_RESPONSE
}

// checkCertCRL is check_cert_crl.
func (ctx *sslX509StoreCtx) checkCertCRL() int {
	var crl, dcrl *sslX509CRL
	ok := 0
	cnum := ctx.errorDepth
	x := ctx.chain[cnum]

	ctx.currentCert = x
	ctx.currentIssuer = nil
	ctx.currentCRLScore = 0
	ctx.currentReasons = 0

	/* skip if cert is apparently self-signed */
	if ctx.currentCert.exFlags&exflagSS != 0 {
		return 1
	}
	if x.exFlags&exflagPROXY != 0 {
		return 1
	}

	for ctx.currentReasons != crldpAllReasons {
		lastReasons := ctx.currentReasons

		/* Try to retrieve relevant CRL */
		ok, crl, dcrl = ctx.getCRLDelta(x)
		/* If error looking up CRL, nothing we can do except notify callback */
		if ok == 0 {
			ok = ctx.verifyCbCRL(X509_V_ERR_UNABLE_TO_GET_CRL)
			break
		}
		ctx.currentCRL = crl
		if ok = ctx.checkCRL(crl); ok == 0 {
			break
		}

		if dcrl != nil {
			if ok = ctx.checkCRL(dcrl); ok == 0 {
				break
			}
			if ok = ctx.certCRL(dcrl, x); ok == 0 {
				break
			}
		} else {
			ok = 1
		}

		/* Don't look in full CRL if delta reason is removefromCRL */
		if ok != 2 {
			if ok = ctx.certCRL(crl, x); ok == 0 {
				break
			}
		}

		ctx.currentCRL = nil
		crl = nil
		dcrl = nil
		/*
		 * If reasons not updated we won't get anywhere by another iteration,
		 * so exit loop.
		 */
		if lastReasons == ctx.currentReasons {
			ok = ctx.verifyCbCRL(X509_V_ERR_UNABLE_TO_GET_CRL)
			break
		}
	}
	ctx.currentCRL = nil
	return ok
}

// checkCRLTime is check_crl_time.
func (ctx *sslX509StoreCtx) checkCRLTime(crl *sslX509CRL, notify bool) bool {
	var ptime *int64
	if ctx.param.flags&X509_V_FLAG_USE_CHECK_TIME != 0 {
		ptime = &ctx.param.checkTime
	} else if ctx.param.flags&X509_V_FLAG_NO_CHECK_TIME != 0 {
		return true
	}
	if notify {
		ctx.currentCRL = crl
	}

	i := sslX509CmpTime(crl.lastUpdate, ptime)
	if i == 0 {
		if !notify {
			return false
		}
		if ctx.verifyCbCRL(X509_V_ERR_ERROR_IN_CRL_LAST_UPDATE_FIELD) == 0 {
			return false
		}
	}

	if i > 0 {
		if !notify {
			return false
		}
		if ctx.verifyCbCRL(X509_V_ERR_CRL_NOT_YET_VALID) == 0 {
			return false
		}
	}

	if crl.nextUpdate != nil {
		i = sslX509CmpTime(*crl.nextUpdate, ptime)

		if i == 0 {
			if !notify {
				return false
			}
			if ctx.verifyCbCRL(X509_V_ERR_ERROR_IN_CRL_NEXT_UPDATE_FIELD) == 0 {
				return false
			}
		}
		/* Ignore expiration of base CRL is delta is valid */
		if i < 0 && ctx.currentCRLScore&crlScoreTimeDelta == 0 {
			if !notify || ctx.verifyCbCRL(X509_V_ERR_CRL_HAS_EXPIRED) == 0 {
				return false
			}
		}
	}

	if notify {
		ctx.currentCRL = nil
	}
	return true
}

// getCRLSk is get_crl_sk.
func (ctx *sslX509StoreCtx) getCRLSk(pcrl, pdcrl **sslX509CRL, pissuer **sslX509, pscore *int, preasons *int, crls []*sslX509CRL) int {
	bestScore := *pscore
	bestReasons := 0
	x := ctx.currentCert
	var bestCRL *sslX509CRL
	var bestCRLIssuer *sslX509

	for _, crl := range crls {
		reasons := *preasons
		var crlIssuer *sslX509
		crlScore := ctx.getCRLScore(&crlIssuer, &reasons, crl, x)
		if crlScore < bestScore || crlScore == 0 {
			continue
		}
		/* If current CRL is equivalent use it if it is newer */
		if crlScore == bestScore && bestCRL != nil {
			day, sec, ok := sslASN1TimeDiff(bestCRL.lastUpdate, crl.lastUpdate)
			if !ok {
				continue
			}
			/*
			 * ASN1_TIME_diff never returns inconsistent signs for |day|
			 * and |sec|.
			 */
			if day <= 0 && sec <= 0 {
				continue
			}
		}
		bestCRL = crl
		bestCRLIssuer = crlIssuer
		bestScore = crlScore
		bestReasons = reasons
	}

	if bestCRL != nil {
		*pcrl = bestCRL
		*pissuer = bestCRLIssuer
		*pscore = bestScore
		*preasons = bestReasons
		*pdcrl = nil
		ctx.getDeltaSk(pdcrl, pscore, bestCRL, crls)
	}

	if bestScore >= crlScoreValid {
		return 1
	}
	return 0
}

// sslCRLExtensionMatch is crl_extension_match.
func sslCRLExtensionMatch(a, b *sslX509CRL, oid string) bool {
	exta, i := sslX509GetExt(a.exts, oid)
	if i == -2 {
		/* Can't have multiple occurrences */
		return false
	}
	extb, j := sslX509GetExt(b.exts, oid)
	if j == -2 {
		return false
	}
	if exta == nil && extb == nil {
		return true
	}
	if exta == nil || extb == nil {
		return false
	}
	return sslASN1StringCmp(4, exta.value, 4, extb.value) == 0
}

// sslCheckDeltaBase is check_delta_base.
func sslCheckDeltaBase(delta, base *sslX509CRL) bool {
	/* Delta CRL must be a delta */
	if delta.baseCRLNumber == nil {
		return false
	}
	/* Base must have a CRL number */
	if base.crlNumber == nil {
		return false
	}
	/* Issuer names must match */
	if sslX509NameCmp(base.issuerCan, delta.issuerCan) != 0 {
		return false
	}
	/* AKID and IDP must match */
	if !sslCRLExtensionMatch(delta, base, oidAuthorityKeyID) {
		return false
	}
	if !sslCRLExtensionMatch(delta, base, oidIssuingDistPoint) {
		return false
	}
	/* Delta CRL base number must not exceed Full CRL number. */
	if sslASN1IntegerCmp(*delta.baseCRLNumber, *base.crlNumber) > 0 {
		return false
	}
	/* Delta CRL number must exceed full CRL number */
	if delta.crlNumber == nil {
		return false
	}
	return sslASN1IntegerCmp(*delta.crlNumber, *base.crlNumber) > 0
}

// getDeltaSk is get_delta_sk.
func (ctx *sslX509StoreCtx) getDeltaSk(dcrl **sslX509CRL, pscore *int, base *sslX509CRL, crls []*sslX509CRL) {
	if ctx.param.flags&X509_V_FLAG_USE_DELTAS == 0 {
		return
	}
	if (ctx.currentCert.exFlags|base.flags)&exflagFRESHEST == 0 {
		return
	}
	for _, delta := range crls {
		if sslCheckDeltaBase(delta, base) {
			*dcrl = delta
			if ctx.checkCRLTime(delta, false) {
				*pscore |= crlScoreTimeDelta
			}
			return
		}
	}
	*dcrl = nil
}

// getCRLScore is get_crl_score.
func (ctx *sslX509StoreCtx) getCRLScore(pissuer **sslX509, preasons *int, crl *sslX509CRL, x *sslX509) int {
	crlScore := 0
	tmpReasons := *preasons
	crlReasons := 0

	/* First see if we can reject CRL straight away */

	/* Invalid IDP cannot be processed */
	if crl.idpFlags&idpInvalid != 0 {
		return 0
	}
	/*
	 * Reject delta CRLs unconditionally here. They are considered by
	 * get_delta_sk() after a base CRL is selected.
	 */
	if crl.baseCRLNumber != nil {
		return 0
	}
	/* Reason codes or indirect CRLs need extended CRL support */
	if ctx.param.flags&X509_V_FLAG_EXTENDED_CRL_SUPPORT == 0 {
		if crl.idpFlags&(idpIndirect|idpReasons) != 0 {
			return 0
		}
	} else if crl.idpFlags&idpReasons != 0 {
		/* If no new reasons reject */
		if crl.idpReasons&^tmpReasons == 0 {
			return 0
		}
	}
	/* If issuer name doesn't match certificate need indirect CRL */
	if sslX509NameCmp(x.issuerCan, crl.issuerCan) != 0 {
		if crl.idpFlags&idpIndirect == 0 {
			return 0
		}
	} else {
		crlScore |= crlScoreIssuerName
	}

	if crl.flags&exflagCRITICAL == 0 {
		crlScore |= crlScoreNoCritical
	}

	/* Check expiration */
	if ctx.checkCRLTime(crl, false) {
		crlScore |= crlScoreTime
	}

	/* Check authority key ID and locate certificate issuer */
	ctx.crlAkidCheck(crl, pissuer, &crlScore)

	/* If we can't locate certificate issuer at this point forget it */
	if crlScore&crlScoreAKID == 0 {
		return 0
	}

	/* Check cert for matching CRL distribution points */
	if sslCRLCrldpCheck(x, crl, crlScore, &crlReasons) {
		/* If no new reasons reject */
		if crlReasons&^tmpReasons == 0 {
			return 0
		}
		tmpReasons |= crlReasons
		crlScore |= crlScoreScope
	}

	*preasons = tmpReasons
	return crlScore
}

// crlAkidCheck is crl_akid_check.
func (ctx *sslX509StoreCtx) crlAkidCheck(crl *sslX509CRL, pissuer **sslX509, pcrlScore *int) {
	cnm := crl.issuerCan
	cidx := ctx.errorDepth

	if cidx != len(ctx.chain)-1 {
		cidx++
	}

	crlIssuer := ctx.chain[cidx]

	if sslX509CheckAkid(crlIssuer, crl.akid) == X509_V_OK {
		if *pcrlScore&crlScoreIssuerName != 0 {
			*pcrlScore |= crlScoreAKID | crlScoreIssuerCert
			*pissuer = crlIssuer
			return
		}
	}

	for cidx++; cidx < len(ctx.chain); cidx++ {
		crlIssuer = ctx.chain[cidx]
		if sslX509NameCmp(crlIssuer.subjectCan, cnm) != 0 {
			continue
		}
		if sslX509CheckAkid(crlIssuer, crl.akid) == X509_V_OK {
			*pcrlScore |= crlScoreAKID | crlScoreSamePath
			*pissuer = crlIssuer
			return
		}
	}

	/* Anything else needs extended CRL support */
	if ctx.param.flags&X509_V_FLAG_EXTENDED_CRL_SUPPORT == 0 {
		return
	}

	/*
	 * Otherwise the CRL issuer is not on the path. Look for it in the set of
	 * untrusted certificates.
	 */
	for _, ci := range ctx.untrusted {
		if sslX509NameCmp(ci.subjectCan, cnm) != 0 {
			continue
		}
		if sslX509CheckAkid(ci, crl.akid) == X509_V_OK {
			*pissuer = ci
			*pcrlScore |= crlScoreAKID
			return
		}
	}
}

// checkCRLPath is check_crl_path.
func (ctx *sslX509StoreCtx) checkCRLPath(x *sslX509) int {
	/* Don't allow recursive CRL path validation */
	if ctx.parent != nil {
		return 0
	}
	if x == nil {
		return -1
	}
	crlCtx := sslX509StoreCtxInit(ctx.store, x, ctx.untrusted, ctx.param)
	crlCtx.hasUntrusted = ctx.hasUntrusted
	crlCtx.parent = ctx

	/* Verify CRL issuer */
	ret := crlCtx.X509VerifyCert()
	if ret <= 0 {
		return ret
	}

	/* Check chain is acceptable */
	if sslCheckCRLChain(ctx.chain, crlCtx.chain) {
		return 1
	}
	return 0
}

// sslCheckCRLChain is check_crl_chain.
func sslCheckCRLChain(certPath, crlPath []*sslX509) bool {
	certTA := certPath[len(certPath)-1]
	crlTA := crlPath[len(crlPath)-1]
	return sslX509Cmp(certTA, crlTA) == 0
}

// sslGeneralNameCmp is GENERAL_NAME_cmp: 0 when equal.
func sslGeneralNameCmp(a, b *sslX509GeneralName) int {
	if a.typ != b.typ {
		return -1
	}
	switch a.typ {
	case genX400:
		return sslASN1StringCmp(sslV_ASN1_SEQUENCE, a.x400, sslV_ASN1_SEQUENCE, b.x400)
	case genEDIParty:
		return sslEDIPartyNameCmp(a, b)
	case genOtherName:
		/* OTHERNAME_cmp: check their type first, then the value */
		if a.otherOID != b.otherOID {
			return -1
		}
		return sslASN1TypeCmp(a.otherValue, b.otherValue)
	case genEmail, genDNS, genURI:
		return sslASN1StringCmp(sslV_ASN1_IA5STRING, a.data, sslV_ASN1_IA5STRING, b.data)
	case genDirName:
		return sslX509NameCmp(a.dirnCanon, b.dirnCanon)
	case genIPAdd:
		return sslASN1StringCmp(sslV_ASN1_OCTET_STRING, a.data, sslV_ASN1_OCTET_STRING, b.data)
	case genRID:
		return sslOBJCmp(a.data, b.data)
	}
	return -1
}

// sslEDIPartyNameCmp is edipartyname_cmp.
func sslEDIPartyNameCmp(a, b *sslX509GeneralName) int {
	if a.ediAssigner == nil && b.ediAssigner != nil {
		return -1
	}
	if a.ediAssigner != nil && b.ediAssigner == nil {
		return 1
	}
	/* If we get here then both have nameAssigner set, or both unset */
	if a.ediAssigner != nil {
		if res := sslASN1StringCmp(a.ediAssigner.typ, a.ediAssigner.data, b.ediAssigner.typ, b.ediAssigner.data); res != 0 {
			return res
		}
	}
	return sslASN1StringCmp(a.ediParty.typ, a.ediParty.data, b.ediParty.typ, b.ediParty.data)
}

// sslIdpCheckDp is idp_check_dp.
func sslIdpCheckDp(a, b *sslDistPointName) bool {
	var nm []byte
	var gens []sslX509GeneralName

	if a == nil || b == nil {
		return true
	}
	if a.typ == 1 {
		if a.dpnameCanon == nil {
			return false
		}
		/* Case 1: two X509_NAME */
		if b.typ == 1 {
			if b.dpnameCanon == nil {
				return false
			}
			return sslX509NameCmp(a.dpnameCanon, b.dpnameCanon) == 0
		}
		/* Case 2: set name and GENERAL_NAMES appropriately */
		nm = a.dpnameCanon
		gens = b.fullname
	} else if b.typ == 1 {
		if b.dpnameCanon == nil {
			return false
		}
		/* Case 2: set name and GENERAL_NAMES appropriately */
		gens = a.fullname
		nm = b.dpnameCanon
	}

	/* Handle case 2 with one GENERAL_NAMES and one X509_NAME */
	if nm != nil {
		for k := range gens {
			gena := &gens[k]
			if gena.typ != genDirName {
				continue
			}
			if sslX509NameCmp(nm, gena.dirnCanon) == 0 {
				return true
			}
		}
		return false
	}

	/* Else case 3: two GENERAL_NAMES */
	for k := range a.fullname {
		for l := range b.fullname {
			if sslGeneralNameCmp(&a.fullname[k], &b.fullname[l]) == 0 {
				return true
			}
		}
	}
	return false
}

// sslCrldpCheckCRLIssuer is crldp_check_crlissuer.
func sslCrldpCheckCRLIssuer(dp *sslDistPoint, crl *sslX509CRL, crlScore int) bool {
	nm := crl.issuerCan

	/* If no CRLissuer return is successful iff don't need a match */
	if dp.crlIssuer == nil {
		return crlScore&crlScoreIssuerName != 0
	}
	for k := range dp.crlIssuer {
		gen := &dp.crlIssuer[k]
		if gen.typ != genDirName {
			continue
		}
		if sslX509NameCmp(gen.dirnCanon, nm) == 0 {
			return true
		}
	}
	return false
}

// sslCRLCrldpCheck is crl_crldp_check.
func sslCRLCrldpCheck(x *sslX509, crl *sslX509CRL, crlScore int, preasons *int) bool {
	if crl.idpFlags&idpOnlyAttr != 0 {
		return false
	}
	if x.exFlags&exflagCA != 0 {
		if crl.idpFlags&idpOnlyUser != 0 {
			return false
		}
	} else {
		if crl.idpFlags&idpOnlyCA != 0 {
			return false
		}
	}
	*preasons = crl.idpReasons
	for _, dp := range x.crldp {
		if sslCrldpCheckCRLIssuer(dp, crl, crlScore) {
			if crl.idp == nil || sslIdpCheckDp(dp.distpoint, crl.idp.distpoint) {
				*preasons &= dp.dpReasons
				return true
			}
		}
	}
	return (crl.idp == nil || crl.idp.distpoint == nil) && crlScore&crlScoreIssuerName != 0
}

// getCRLDelta is get_crl_delta: whether a CRL was found, the CRL and the
// delta CRL.
func (ctx *sslX509StoreCtx) getCRLDelta(x *sslX509) (int, *sslX509CRL, *sslX509CRL) {
	var issuer *sslX509
	crlScore := 0
	var crl, dcrl *sslX509CRL

	reasons := ctx.currentReasons
	/* ctx->crls is NULL: _ssl sets no CRLs on the X509_STORE_CTX */
	ok := ctx.getCRLSk(&crl, &dcrl, &issuer, &crlScore, &reasons, nil)
	if ok == 0 {
		/* Lookup CRLs from store */
		skcrl := ctx.store.get1CRLsLocked(x.issuerCan)

		/* If no CRLs found and a near match from get_crl_sk use that */
		if !(skcrl == nil && crl != nil) {
			ctx.getCRLSk(&crl, &dcrl, &issuer, &crlScore, &reasons, skcrl)
		}
	}

	/* If we got any kind of CRL use it and return success */
	if crl != nil {
		ctx.currentIssuer = issuer
		ctx.currentCRLScore = crlScore
		ctx.currentReasons = reasons
		return 1, crl, dcrl
	}
	return 0, nil, nil
}

// checkCRL is check_crl.
func (ctx *sslX509StoreCtx) checkCRL(crl *sslX509CRL) int {
	var issuer *sslX509
	cnum := ctx.errorDepth
	chnum := len(ctx.chain) - 1

	/* If we have an alternative CRL issuer cert use that */
	if ctx.currentIssuer != nil {
		issuer = ctx.currentIssuer
		/*
		 * Else find CRL issuer: if not last certificate then issuer is next
		 * certificate in chain.
		 */
	} else if cnum < chnum {
		issuer = ctx.chain[cnum+1]
	} else {
		issuer = ctx.chain[chnum]
		/* If not self-issued, can't check signature */
		if !ctx.checkIssued(issuer, issuer) && ctx.verifyCbCRL(X509_V_ERR_UNABLE_TO_GET_CRL_ISSUER) == 0 {
			return 0
		}
	}

	if issuer == nil {
		return 1
	}

	/*
	 * Skip most tests for deltas because they have already been done
	 */
	if crl.baseCRLNumber == nil {
		/* Check for cRLSign bit if keyUsage present */
		if issuer.exFlags&exflagKUSAGE != 0 && issuer.exKusage&kuCRLSign == 0 && ctx.verifyCbCRL(X509_V_ERR_KEYUSAGE_NO_CRL_SIGN) == 0 {
			return 0
		}
		if ctx.currentCRLScore&crlScoreScope == 0 && ctx.verifyCbCRL(X509_V_ERR_DIFFERENT_CRL_SCOPE) == 0 {
			return 0
		}
		if ctx.currentCRLScore&crlScoreSamePath == 0 && ctx.checkCRLPath(ctx.currentIssuer) <= 0 && ctx.verifyCbCRL(X509_V_ERR_CRL_PATH_VALIDATION_ERROR) == 0 {
			return 0
		}
		if crl.idpFlags&idpInvalid != 0 && ctx.verifyCbCRL(X509_V_ERR_INVALID_EXTENSION) == 0 {
			return 0
		}
	}

	if ctx.currentCRLScore&crlScoreTime == 0 && !ctx.checkCRLTime(crl, true) {
		return 0
	}

	/* Attempt to get issuer certificate public key */
	ikey := issuer.pkey
	if ikey == nil && ctx.verifyCbCRL(X509_V_ERR_UNABLE_TO_DECODE_ISSUER_PUBLIC_KEY) == 0 {
		return 0
	}

	if ikey != nil {
		rv := sslX509CRLCheckSuiteb(crl, ikey, ctx.param.flags)
		if rv != X509_V_OK && ctx.verifyCbCRL(rv) == 0 {
			return 0
		}
		/* Verify CRL signature */
		if sslX509CRLVerify(crl, ikey) <= 0 && ctx.verifyCbCRL(X509_V_ERR_CRL_SIGNATURE_FAILURE) == 0 {
			return 0
		}
	}
	return 1
}

// certCRL is cert_crl.
func (ctx *sslX509StoreCtx) certCRL(crl *sslX509CRL, x *sslX509) int {
	/*
	 * The rules changed for this... previously if a CRL contained unhandled
	 * critical extensions it could still be used to indicate a certificate
	 * was revoked. This has since been changed since critical extensions can
	 * change the meaning of CRL entries.
	 */
	if ctx.param.flags&X509_V_FLAG_IGNORE_CRITICAL == 0 && crl.flags&exflagCRITICAL != 0 &&
		ctx.verifyCbCRL(X509_V_ERR_UNHANDLED_CRITICAL_CRL_EXTENSION) == 0 {
		return 0
	}
	/*
	 * Look for serial number of certificate in CRL.  If found, make sure
	 * reason is not removeFromCRL.
	 */
	if found, rev := sslDefCRLLookup(crl, x.serial, x.issuerCan); found != 0 {
		if rev.reason == crlReasonRemoveFromCRL {
			return 2
		}
		if ctx.verifyCbCRL(X509_V_ERR_CERT_REVOKED) == 0 {
			return 0
		}
	}
	return 1
}

// checkCertTime is ossl_x509_check_cert_time: 1 when the validity period
// holds; with depth < 0 no callback is made.
func (ctx *sslX509StoreCtx) checkCertTime(x *sslX509, depth int) int {
	var ptime *int64
	if ctx.param.flags&X509_V_FLAG_USE_CHECK_TIME != 0 {
		ptime = &ctx.param.checkTime
	} else if ctx.param.flags&X509_V_FLAG_NO_CHECK_TIME != 0 {
		return 1
	}

	i := sslX509CmpTime(x.notBefore, ptime)
	if i >= 0 && depth < 0 {
		return 0
	}
	if ctx.cbFailIf(i == 0, x, depth, X509_V_ERR_ERROR_IN_CERT_NOT_BEFORE_FIELD) {
		return 0
	}
	if ctx.cbFailIf(i > 0, x, depth, X509_V_ERR_CERT_NOT_YET_VALID) {
		return 0
	}

	i = sslX509CmpTime(x.notAfter, ptime)
	if i <= 0 && depth < 0 {
		return 0
	}
	if ctx.cbFailIf(i == 0, x, depth, X509_V_ERR_ERROR_IN_CERT_NOT_AFTER_FIELD) {
		return 0
	}
	if ctx.cbFailIf(i < 0, x, depth, X509_V_ERR_CERT_HAS_EXPIRED) {
		return 0
	}
	return 1
}

// internalVerify is internal_verify.
func (ctx *sslX509StoreCtx) internalVerify() int {
	n := len(ctx.chain) - 1
	xi := ctx.chain[n]
	xs := xi

	ctx.errorDepth = n
	if sslX509LikelyIssued(xi, xi) != X509_V_OK &&
		/* exceptional case: last cert in the chain is not self-issued */
		ctx.param.flags&X509_V_FLAG_PARTIAL_CHAIN == 0 {
		if n > 0 {
			n--
			ctx.errorDepth = n
			xs = ctx.chain[n]
		} else {
			if ctx.cbFailIf(true, xi, 0, X509_V_ERR_UNABLE_TO_VERIFY_LEAF_SIGNATURE) {
				return 0
			}
		}
		/*
		 * The below code will certainly not do a
		 * self-signature check on xi because it is not self-issued.
		 */
	}

	/*
	 * Do not clear error (by ctx->error = X509_V_OK), it must be "sticky",
	 * only the user's callback is allowed to reset errors (at its own peril).
	 */
	for n >= 0 {
		/*
		 * Do signature check for self-signed certificates only if explicitly
		 * asked for because it does not add any security and just wastes time.
		 */
		if xi != nil && (xs != xi || (ctx.param.flags&X509_V_FLAG_CHECK_SS_SIGNATURE != 0 && xi.exFlags&exflagSS != 0)) {
			/*
			 * If the issuer's public key is not available or its key usage
			 * does not support issuing the subject cert, report the issuer
			 * cert and its depth (rather than n, the depth of the subject).
			 */
			issuerDepth := n
			if xs != xi {
				issuerDepth++
			}
			/*
			 * In case the 'issuing' certificate is the last in the chain and is
			 * not a CA certificate but a 'self-issued' end-entity cert,
			 * RFC 5280 does not apply and we are free to ignore any key usage
			 * restrictions on such certs.
			 */
			ret := X509_V_OK
			if !(xs == xi && xi.exFlags&exflagCA == 0) {
				ret = sslX509SigningAllowed(xi, xs)
			}

			if ctx.cbFailIf(ret != X509_V_OK, xi, issuerDepth, ret) {
				return 0
			}
			if pkey := xi.pkey; pkey == nil {
				if ctx.cbFailIf(true, xi, issuerDepth, X509_V_ERR_UNABLE_TO_DECODE_ISSUER_PUBLIC_KEY) {
					return 0
				}
			} else {
				if ctx.cbFailIf(sslX509Verify(xs, pkey) <= 0, xs, n, X509_V_ERR_CERT_SIGNATURE_FAILURE) {
					return 0
				}
			}
		}

		/* In addition to RFC 5280 requirements do also for trust anchor cert */
		/* Calls verify callback as needed */
		if ctx.checkCertTime(xs, n) == 0 {
			return 0
		}

		/*
		 * Signal success at this depth.  However, the previous error (if any)
		 * is retained.
		 */
		ctx.currentIssuer = xi
		ctx.currentCert = xs
		ctx.errorDepth = n
		if ctx.verifyCB(1) == 0 {
			return 0
		}

		n--
		if n >= 0 {
			xi = xs
			xs = ctx.chain[n]
		}
	}
	return 1
}

// sslTm is the part of a struct tm that the time functions use.
type sslTm struct {
	year, mon, mday, hour, min, sec int // tm_year is year - 1900, tm_mon 0-11
}

// sslLeapYear is leap_year of a_time.c.
func sslLeapYear(year int) int {
	if year%400 == 0 || (year%100 != 0 && year%4 == 0) {
		return 1
	}
	return 0
}

// sslASN1TimeToTm is ossl_asn1_time_to_tm for an ASN1_TIME without
// ASN1_STRING_FLAG_X509_TIME (as d2i makes it).
func sslASN1TimeToTm(d sslASN1Time) (sslTm, bool) {
	min := [9]int{0, 0, 1, 1, 0, 0, 0, 0, 0}
	max := [9]int{99, 99, 12, 31, 23, 59, 59, 12, 59}
	mdays := [12]int{31, 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}
	var tmp sslTm
	end, btz, minL := 6, 5, 0

	switch d.typ {
	case vASN1UTCTime:
		minL = 13
	case vASN1GeneralizedTim:
		end = 7
		btz = 6
		minL = 15
	default:
		return tmp, false
	}

	a := d.data
	l := len(a)
	o := 0
	isdigit := func(c byte) bool { return c >= '0' && c <= '9' }

	/*
	 * GENERALIZEDTIME is similar to UTCTIME except the year is represented
	 * as YYYY. This stuff treats everything as a two digit field so make
	 * first two fields 00 to 99
	 */
	if l < minL {
		return tmp, false
	}
	for i := 0; i < end; i++ {
		if i == btz && (a[o] == 'Z' || a[o] == '+' || a[o] == '-') {
			break
		}
		if !isdigit(a[o]) {
			return tmp, false
		}
		n := int(a[o] - '0')
		/* incomplete 2-digital number */
		if o++; o == l {
			return tmp, false
		}
		if !isdigit(a[o]) {
			return tmp, false
		}
		n = n*10 + int(a[o]-'0')
		/* no more bytes to read, but we haven't seen time-zone yet */
		if o++; o == l {
			return tmp, false
		}

		i2 := i
		if d.typ == vASN1UTCTime {
			i2 = i + 1
		}
		if n < min[i2] || n > max[i2] {
			return tmp, false
		}
		switch i2 {
		case 0:
			/* UTC will never be here */
			tmp.year = n*100 - 1900
		case 1:
			if d.typ == vASN1UTCTime {
				if n < 50 {
					tmp.year = n + 100
				} else {
					tmp.year = n
				}
			} else {
				tmp.year += n
			}
		case 2:
			tmp.mon = n - 1
		case 3:
			/* check if tm_mday is valid in tm_mon */
			md := mdays[tmp.mon]
			if tmp.mon == 1 {
				/* it's February */
				md = mdays[1] + sslLeapYear(tmp.year+1900)
			}
			if n > md {
				return tmp, false
			}
			tmp.mday = n
		case 4:
			tmp.hour = n
		case 5:
			tmp.min = n
		case 6:
			tmp.sec = n
		}
	}

	/*
	 * Optional fractional seconds: decimal point followed by one or more
	 * digits.
	 */
	if d.typ == vASN1GeneralizedTim && a[o] == '.' {
		if o++; o == l {
			return tmp, false
		}
		i := o
		for o < l && isdigit(a[o]) {
			o++
		}
		/* Must have at least one digit after decimal point */
		if i == o {
			return tmp, false
		}
		/* no more bytes to read, but we haven't seen time-zone yet */
		if o == l {
			return tmp, false
		}
	}

	switch {
	case a[o] == 'Z':
		o++
	case a[o] == '+' || a[o] == '-':
		offsign := -1
		if a[o] == '-' {
			offsign = 1
		}
		offset := 0
		o++
		if o+4 != l {
			return tmp, false
		}
		for i := end; i < end+2; i++ {
			if !isdigit(a[o]) {
				return tmp, false
			}
			n := int(a[o] - '0')
			o++
			if !isdigit(a[o]) {
				return tmp, false
			}
			n = n*10 + int(a[o]-'0')
			i2 := i
			if d.typ == vASN1UTCTime {
				i2 = i + 1
			}
			if n < min[i2] || n > max[i2] {
				return tmp, false
			}
			if i == end {
				offset = n * 3600
			} else if i == end+1 {
				offset += n * 60
			}
			o++
		}
		if offset != 0 && !sslGmtimeAdj(&tmp, 0, int64(offset*offsign)) {
			return tmp, false
		}
	default:
		/* not Z, or not +/- in non-strict mode */
		return tmp, false
	}
	if o == l {
		return tmp, true
	}
	return tmp, false
}

const sslSecsPerDay = 24 * 60 * 60

// sslDateToJulian is date_to_julian of o_time.c.
func sslDateToJulian(y, m, d int64) int64 {
	return (1461*(y+4800+(m-14)/12))/4 + (367*(m-2-12*((m-14)/12)))/12 - (3*((y+4900+(m-14)/12)/100))/4 + d - 32075
}

// sslJulianToDate is julian_to_date of o_time.c.
func sslJulianToDate(jd int64) (y, m, d int64) {
	L := jd + 68569
	n := (4 * L) / 146097
	L = L - (146097*n+3)/4
	i := (4000 * (L + 1)) / 1461001
	L = L - (1461*i)/4 + 31
	j := (80 * L) / 2447
	d = L - (2447*j)/80
	L = j / 11
	m = j + 2 - (12 * L)
	y = 100*(n-49) + i + L
	return
}

// sslJulianAdj is julian_adj of o_time.c.
func sslJulianAdj(tm *sslTm, offDay int64, offsetSec int64) (int64, int64, bool) {
	/* split offset into days and day seconds */
	offsetDay := offsetSec / sslSecsPerDay
	/* Avoid sign issues with % operator */
	offsetHms := offsetSec - offsetDay*sslSecsPerDay
	offsetDay += offDay
	/* Add current time seconds to offset */
	offsetHms += int64(tm.hour*3600 + tm.min*60 + tm.sec)
	/* Adjust day seconds if overflow */
	if offsetHms >= sslSecsPerDay {
		offsetDay++
		offsetHms -= sslSecsPerDay
	} else if offsetHms < 0 {
		offsetDay--
		offsetHms += sslSecsPerDay
	}

	/*
	 * Convert date of time structure into a Julian day number.
	 */
	timeJd := sslDateToJulian(int64(tm.year+1900), int64(tm.mon+1), int64(tm.mday))

	/* Work out Julian day of new date */
	timeJd += offsetDay

	if timeJd < 0 {
		return 0, 0, false
	}
	return timeJd, offsetHms, true
}

// sslGmtimeAdj is OPENSSL_gmtime_adj.
func sslGmtimeAdj(tm *sslTm, offDay int64, offsetSec int64) bool {
	/* Convert time and offset into Julian day and seconds */
	timeJd, timeSec, ok := sslJulianAdj(tm, offDay, offsetSec)
	if !ok {
		return false
	}
	/* Convert Julian day back to date */
	y, m, d := sslJulianToDate(timeJd)
	if y < 1900 || y > 9999 {
		return false
	}
	/* Update tm structure */
	tm.year = int(y - 1900)
	tm.mon = int(m - 1)
	tm.mday = int(d)
	tm.hour = int(timeSec / 3600)
	tm.min = int((timeSec / 60) % 60)
	tm.sec = int(timeSec % 60)
	return true
}

// sslGmtimeDiff is OPENSSL_gmtime_diff.
func sslGmtimeDiff(from, to *sslTm) (int64, int64, bool) {
	fromJd, fromSec, ok := sslJulianAdj(from, 0, 0)
	if !ok {
		return 0, 0, false
	}
	toJd, toSec, ok := sslJulianAdj(to, 0, 0)
	if !ok {
		return 0, 0, false
	}
	diffDay := toJd - fromJd
	diffSec := toSec - fromSec
	/* Adjust differences so both positive or both negative */
	if diffDay > 0 && diffSec < 0 {
		diffDay--
		diffSec += sslSecsPerDay
	}
	if diffDay < 0 && diffSec > 0 {
		diffDay++
		diffSec -= sslSecsPerDay
	}
	return diffDay, diffSec, true
}

// sslASN1TimeDiff is ASN1_TIME_diff.
func sslASN1TimeDiff(from, to sslASN1Time) (int64, int64, bool) {
	tmFrom, ok := sslASN1TimeToTm(from)
	if !ok {
		return 0, 0, false
	}
	tmTo, ok := sslASN1TimeToTm(to)
	if !ok {
		return 0, 0, false
	}
	return sslGmtimeDiff(&tmFrom, &tmTo)
}

// sslASN1TimeCompare is ASN1_TIME_compare: -2 on error.
func sslASN1TimeCompare(a, b sslASN1Time) int {
	day, sec, ok := sslASN1TimeDiff(b, a)
	if !ok {
		return -2
	}
	if day > 0 || sec > 0 {
		return 1
	}
	if day < 0 || sec < 0 {
		return -1
	}
	return 0
}

// sslTmFromUnix is OPENSSL_gmtime.
func sslTmFromUnix(t int64) sslTm {
	u := time.Unix(t, 0).UTC()
	return sslTm{year: u.Year() - 1900, mon: int(u.Month()) - 1, mday: u.Day(), hour: u.Hour(), min: u.Minute(), sec: u.Second()}
}

// sslX509CmpTime is X509_cmp_time: -1 if ctm is at or before the time
// (now when cmpTime is nil), 1 if after, 0 on error.
func sslX509CmpTime(ctm sslASN1Time, cmpTime *int64) int {
	const utctimeLength = len("YYMMDDHHMMSSZ")
	const generalizedtimeLength = len("YYYYMMDDHHMMSSZ")

	switch ctm.typ {
	case vASN1UTCTime:
		if len(ctm.data) != utctimeLength {
			return 0
		}
	case vASN1GeneralizedTim:
		if len(ctm.data) != generalizedtimeLength {
			return 0
		}
	default:
		return 0
	}

	/**
	 * Verify the format: the ASN.1 functions we use below allow a more
	 * flexible format than what's mandated by RFC 5280.
	 * Digit and date ranges will be verified in the conversion methods.
	 */
	for i := 0; i < len(ctm.data)-1; i++ {
		if c := ctm.data[i]; c < '0' || c > '9' {
			return 0
		}
	}
	if ctm.data[len(ctm.data)-1] != 'Z' {
		return 0
	}

	/*
	 * X509_time_adj(NULL, 0, cmp_time): the comparison time as an
	 * ASN1_TIME (UTCTime for 1950-2049, GeneralizedTime otherwise).
	 */
	var t int64
	if cmpTime != nil {
		t = *cmpTime
	} else {
		t = time.Now().Unix()
	}
	tmCmp := sslTmFromUnix(t)
	tmCtm, ok := sslASN1TimeToTm(ctm)
	if !ok {
		return 0
	}
	day, sec, ok := sslGmtimeDiff(&tmCtm, &tmCmp)
	if !ok {
		return 0
	}
	/*
	 * X509_cmp_time comparison is <=.
	 * The return value 0 is reserved for errors.
	 */
	if day >= 0 && sec >= 0 {
		return -1
	}
	return 1
}

// sslVerifyResult is what ssl_verify_internal leaves on the connection:
// the verify result (SSL_get_verify_result) and the verified chain, set
// even when verification failed.
type sslVerifyResult struct {
	ok    bool
	code  int
	chain []*sslX509
}

// sslVerifyPeerChain is ssl_verify_internal for a certificate chain: the
// peer's chain (leaf first) verified against the store with param. It
// takes the store lock for the whole verification.
func sslVerifyPeerChain(store *sslX509Store, peer []*sslX509, param *sslVerifyParam) sslVerifyResult {
	store.mu.Lock()
	defer store.mu.Unlock()
	ctx := sslX509StoreCtxInit(store, peer[0], peer, param)
	ctx.rejectDistrusted = true
	i := ctx.X509VerifyCert()
	/* We treat an error in the same way as a failure to verify */
	return sslVerifyResult{ok: i > 0, code: ctx.err, chain: ctx.chain}
}

// sslPublicCertificate returns the x509.Certificate for a certificate of
// a verified chain: the one crypto/tls parsed for peer certificates, else
// Go's parse of the DER, else a certificate with the raw fields only.
func sslPublicCertificate(x *sslX509, peer map[*sslX509]*x509.Certificate) *x509.Certificate {
	if c, ok := peer[x]; ok {
		return c
	}
	if c, err := x509.ParseCertificate(x.der); err == nil {
		return c
	}
	c := *x.goCert
	c.RawTBSCertificate = x.tbs
	return &c
}
