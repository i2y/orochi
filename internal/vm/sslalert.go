//go:build !orochi_nossl

// Parts of this file are translated to Go, with changes, from these files of
// OpenSSL 3.6:
//   ssl/statem/statem_lib.c
//     Copyright The OpenSSL Project Authors
//   ssl/t1_enc.c
//     Copyright The OpenSSL Project Authors
//   ssl/tls13_enc.c
//     Copyright The OpenSSL Project Authors
// Licensed under the Apache License 2.0; its text is in
// THIRD_PARTY_NOTICES.md.

// The number of the fatal alert that ends a handshake: the parts of OpenSSL's
// ssl/statem/statem_lib.c (ssl_x509err2alert), ssl/t1_enc.c (tls1_alert_code)
// and ssl/tls13_enc.c (tls13_alert_code) that choose it.
//
// orochi: crypto/tls answers an error of a callback of its Config with an
// alert of its own choice (internal_error from GetConfigForClient,
// bad_certificate from VerifyConnection). Until the keys of a direction are
// in use its alerts are in the clear, so the transport writes the number that
// OpenSSL sends into that record. The alert of a TLS 1.3 certificate that
// fails the verification is encrypted, and stays crypto/tls's.

package vm

import (
	"crypto/tls"
	"slices"
)

const (
	ssl_AD_HANDSHAKE_FAILURE       = 40
	ssl_AD_BAD_CERTIFICATE         = 42
	ssl_AD_UNSUPPORTED_CERTIFICATE = 43
	ssl_AD_CERTIFICATE_REVOKED     = 44
	ssl_AD_CERTIFICATE_EXPIRED     = 45
	ssl_AD_CERTIFICATE_UNKNOWN     = 46
	ssl_AD_UNKNOWN_CA              = 48
	ssl_AD_DECRYPT_ERROR           = 51
	ssl_AD_INTERNAL_ERROR          = 80
	ssl_AD_MISSING_EXTENSION       = 109
	ssl_AD_CERTIFICATE_REQUIRED    = 116
)

// ssl_x509err2alert is the alert for the verify error code.
func ssl_x509err2alert(code int) int {
	switch code {
	case X509_V_ERR_APPLICATION_VERIFICATION:
		return ssl_AD_HANDSHAKE_FAILURE
	case X509_V_ERR_CA_KEY_TOO_SMALL, X509_V_ERR_CA_MD_TOO_WEAK,
		X509_V_ERR_CERT_NOT_YET_VALID, X509_V_ERR_CERT_REJECTED,
		X509_V_ERR_CERT_UNTRUSTED, X509_V_ERR_CRL_NOT_YET_VALID,
		X509_V_ERR_DANE_NO_MATCH, X509_V_ERR_EE_KEY_TOO_SMALL,
		X509_V_ERR_EMAIL_MISMATCH, X509_V_ERR_ERROR_IN_CERT_NOT_AFTER_FIELD,
		X509_V_ERR_ERROR_IN_CERT_NOT_BEFORE_FIELD,
		X509_V_ERR_ERROR_IN_CRL_LAST_UPDATE_FIELD,
		X509_V_ERR_ERROR_IN_CRL_NEXT_UPDATE_FIELD,
		X509_V_ERR_HOSTNAME_MISMATCH, X509_V_ERR_IP_ADDRESS_MISMATCH,
		X509_V_ERR_SUBJECT_ISSUER_MISMATCH,
		X509_V_ERR_UNABLE_TO_DECODE_ISSUER_PUBLIC_KEY,
		X509_V_ERR_UNABLE_TO_DECRYPT_CERT_SIGNATURE,
		X509_V_ERR_UNABLE_TO_DECRYPT_CRL_SIGNATURE:
		return ssl_AD_BAD_CERTIFICATE
	case X509_V_ERR_CERT_CHAIN_TOO_LONG, X509_V_ERR_DEPTH_ZERO_SELF_SIGNED_CERT,
		X509_V_ERR_INVALID_CA, X509_V_ERR_PATH_LENGTH_EXCEEDED,
		X509_V_ERR_SELF_SIGNED_CERT_IN_CHAIN, X509_V_ERR_UNABLE_TO_GET_CRL,
		X509_V_ERR_UNABLE_TO_GET_CRL_ISSUER, X509_V_ERR_UNABLE_TO_GET_ISSUER_CERT,
		X509_V_ERR_UNABLE_TO_GET_ISSUER_CERT_LOCALLY,
		X509_V_ERR_UNABLE_TO_VERIFY_LEAF_SIGNATURE:
		return ssl_AD_UNKNOWN_CA
	case X509_V_ERR_CERT_HAS_EXPIRED, X509_V_ERR_CRL_HAS_EXPIRED:
		return ssl_AD_CERTIFICATE_EXPIRED
	case X509_V_ERR_CERT_REVOKED:
		return ssl_AD_CERTIFICATE_REVOKED
	case X509_V_ERR_CERT_SIGNATURE_FAILURE, X509_V_ERR_CRL_SIGNATURE_FAILURE:
		return ssl_AD_DECRYPT_ERROR
	case X509_V_ERR_INVALID_CALL, X509_V_ERR_OUT_OF_MEM, X509_V_ERR_STORE_LOOKUP,
		X509_V_ERR_UNSPECIFIED:
		return ssl_AD_INTERNAL_ERROR
	case X509_V_ERR_INVALID_PURPOSE:
		return ssl_AD_UNSUPPORTED_CERTIFICATE
	}
	return ssl_AD_CERTIFICATE_UNKNOWN
}

// tls1_alert_code is the number on the wire of the alert code in a connection
// of TLS 1.2 or, with tls13, of TLS 1.3 (tls13_alert_code), or -1 for a code
// that is no alert, which is not sent.
func tls1_alert_code(code int, tls13 bool) int {
	switch code {
	case ssl_AD_MISSING_EXTENSION, ssl_AD_CERTIFICATE_REQUIRED:
		if tls13 {
			return code
		}
		return ssl_AD_HANDSHAKE_FAILURE
	case 0, 10, 20, 21, 22, 30, 40, 42, 43, 44, 45, 46, 47, 48, 49, 50, 51,
		60, 70, 71, 80, 86, 90, 100, 110, 111, 112, 113, 114, 115, 120:
		return code
	}
	return -1
}

// The states of sslMemoryTransport.alert other than a number.
const (
	sslAlertGo   = 0  // crypto/tls's number
	sslAlertNone = -1 // no alert is sent
	sslAlertBase = 1  // added to a number, as 0 is one
)

// setAlert makes the fatal alert that crypto/tls sends next, in the clear,
// have the number that OpenSSL's code has on the wire.
func (t *sslMemoryTransport) setAlert(code int, tls13 bool) {
	if n := tls1_alert_code(code, tls13); n < 0 {
		t.alert.Store(sslAlertNone)
	} else {
		t.alert.Store(int32(n) + sslAlertBase)
	}
}

// replaceAlert returns the records p, which crypto/tls writes, with the
// number of setAlert in a fatal alert in the clear.
func (t *sslMemoryTransport) replaceAlert(p []byte) []byte {
	a := t.alert.Load()
	if a == sslAlertGo || len(p) != 7 || p[0] != 21 || p[3] != 0 || p[4] != 2 || p[5] != 2 {
		return p
	}
	t.alert.Store(sslAlertGo)
	if a == sslAlertNone {
		return nil
	}
	p = slices.Clone(p)
	p[6] = byte(a - sslAlertBase)
	return p
}

// sslHelloTLS13 reports whether a server with cfg answers hello with TLS 1.3.
func sslHelloTLS13(cfg *tls.Config, hello *tls.ClientHelloInfo) bool {
	return (cfg.MaxVersion == 0 || cfg.MaxVersion >= tls.VersionTLS13) &&
		slices.Contains(hello.SupportedVersions, tls.VersionTLS13)
}

// sslAlertRecordSize is the size of a record in the clear with one alert.
const sslAlertRecordSize = 7

// sslCloseNotifyFatal returns the error of a record in the clear that is an
// alert close_notify of the level fatal, or nil. OpenSSL takes it for an error
// without a name (SSL_AD_REASON_OFFSET), where crypto/tls takes a close_notify
// of any level for the end of the connection.
func sslCloseNotifyFatal(record []byte) error {
	if len(record) != sslAlertRecordSize || record[0] != 21 || record[3] != 0 || record[4] != 2 || record[5] != 2 || record[6] != 0 {
		return nil
	}
	return &sslRecordHeaderError{text: "unknown error (0xa0003e8)"}
}
