//go:build !orochi_nossl

// This file is a translation to Go, with changes, of parts of these files of
// OpenSSL 3.6:
//   ssl/ssl_ciph.c
//     Copyright 1995-2026 The OpenSSL Project Authors. All Rights Reserved.
//     Copyright (c) 2002, Oracle and/or its affiliates. All rights reserved
//     Copyright 2005 Nokia. All rights reserved.
//   ssl/s3_lib.c
//     Copyright 1995-2026 The OpenSSL Project Authors. All Rights Reserved.
//     Copyright (c) 2002, Oracle and/or its affiliates. All rights reserved
//     Copyright 2005 Nokia. All rights reserved.
//   ssl/ssl_local.h
//     Copyright 1995-2026 The OpenSSL Project Authors. All Rights Reserved.
//     Copyright (c) 2002, Oracle and/or its affiliates. All rights reserved
//     Copyright 2005 Nokia. All rights reserved.
// Licensed under the Apache License 2.0; its text is in section 3.9 of
// THIRD_PARTY_NOTICES.md.

// OpenSSL's cipher list: the TLS 1.2 and earlier ciphers of OpenSSL 3.6
// and the rule language of SSL_CTX_set_cipher_list (ssl/ssl_ciph.c).

package vm

import "strings"

// Bits of the algorithm classes of a cipher, as ssl_local.h groups them.
// Only the classes OpenSSL 3.6's default provider offers are here: an
// alias of another class (3DES, RC4, GOST...) is not in ssl_ciph.c's alias
// list either (ssl_cipher_collect_aliases).
const (
	sslkRSA uint32 = 1 << iota
	sslkDHE
	sslkECDHE
	sslkPSK
	sslkRSAPSK
	sslkECDHEPSK
	sslkDHEPSK
	sslkSRP
)

const (
	sslaRSA uint32 = 1 << iota
	sslaDSS
	sslaNULL
	sslaECDSA
	sslaPSK
	sslaSRP
)

const (
	ssleNULL uint32 = 1 << iota
	sslAES128
	sslAES256
	sslCAMELLIA128
	sslCAMELLIA256
	sslAES128GCM
	sslAES256GCM
	sslAES128CCM
	sslAES256CCM
	sslAES128CCM8
	sslAES256CCM8
	sslCHACHA20POLY1305
	sslARIA128GCM
	sslARIA256GCM
)

const (
	sslMD5 uint32 = 1 << iota
	sslSHA1
	sslSHA256
	sslSHA384
	sslAEAD
)

// algo_strength: one of the first four, and the FIPS and NOT_DEFAULT flags.
const (
	sslStrongNone uint32 = 1 << iota
	sslLow
	sslMedium
	sslHigh
	sslFIPS
	sslNotDefault

	sslStrongMask  = sslStrongNone | sslLow | sslMedium | sslHigh | sslFIPS
	sslDefaultMask = sslNotDefault
)

// Minimum protocol versions of the ciphers (min_tls).
const (
	sslMinSSLv3   = 0x0300
	sslMinTLSv1   = 0x0301
	sslMinTLSv1_2 = 0x0303
)

const (
	sslAESGCM = sslAES128GCM | sslAES256GCM
	sslAESCCM = sslAES128CCM | sslAES256CCM | sslAES128CCM8 | sslAES256CCM8
	sslAES    = sslAES128 | sslAES256 | sslAESGCM | sslAESCCM
	sslCBC    = sslAES128 | sslAES256 | sslCAMELLIA128 | sslCAMELLIA256
	sslPSK    = sslkPSK | sslkRSAPSK | sslkECDHEPSK | sslkDHEPSK
)

type sslOpenSSLCipher struct {
	id       uint16
	name     string
	stdname  string
	mkey     uint32
	auth     uint32
	enc      uint32
	mac      uint32
	minTLS   int
	strength uint32
	bits     int
}

// sslOpenSSLCiphers are the TLS 1.2 and earlier ciphers of OpenSSL 3.6.4,
// in the order of CPython's get_ciphers() for "ALL:COMPLEMENTOFALL"; their
// classes are those of the aliases that select them. Rules are applied
// to this list, so whether a rule selects a cipher at all is OpenSSL's
// answer, and the ciphers crypto/tls implements (sslCipherCatalog) come
// out in OpenSSL's order: their order relative to one another is that of
// the cipher list after ssl_create_cipher_list's built-in ordering, and
// every rule moves each cipher it matches on its own.
var sslOpenSSLCiphers = []sslOpenSSLCipher{
	{0xc02c, "ECDHE-ECDSA-AES256-GCM-SHA384", "TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384", sslkECDHE, sslaECDSA, sslAES256GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslFIPS, 256},
	{0xc030, "ECDHE-RSA-AES256-GCM-SHA384", "TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384", sslkECDHE, sslaRSA, sslAES256GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslFIPS, 256},
	{0x00a3, "DHE-DSS-AES256-GCM-SHA384", "TLS_DHE_DSS_WITH_AES_256_GCM_SHA384", sslkDHE, sslaDSS, sslAES256GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslFIPS | sslNotDefault, 256},
	{0x009f, "DHE-RSA-AES256-GCM-SHA384", "TLS_DHE_RSA_WITH_AES_256_GCM_SHA384", sslkDHE, sslaRSA, sslAES256GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslFIPS, 256},
	{0xcca9, "ECDHE-ECDSA-CHACHA20-POLY1305", "TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256", sslkECDHE, sslaECDSA, sslCHACHA20POLY1305, sslAEAD, sslMinTLSv1_2, sslHigh, 256},
	{0xcca8, "ECDHE-RSA-CHACHA20-POLY1305", "TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256", sslkECDHE, sslaRSA, sslCHACHA20POLY1305, sslAEAD, sslMinTLSv1_2, sslHigh, 256},
	{0xccaa, "DHE-RSA-CHACHA20-POLY1305", "TLS_DHE_RSA_WITH_CHACHA20_POLY1305_SHA256", sslkDHE, sslaRSA, sslCHACHA20POLY1305, sslAEAD, sslMinTLSv1_2, sslHigh, 256},
	{0xc0ad, "ECDHE-ECDSA-AES256-CCM", "TLS_ECDHE_ECDSA_WITH_AES_256_CCM", sslkECDHE, sslaECDSA, sslAES256CCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslNotDefault, 256},
	{0xc09f, "DHE-RSA-AES256-CCM", "TLS_DHE_RSA_WITH_AES_256_CCM", sslkDHE, sslaRSA, sslAES256CCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslNotDefault, 256},
	{0xc05d, "ECDHE-ECDSA-ARIA256-GCM-SHA384", "TLS_ECDHE_ECDSA_WITH_ARIA_256_GCM_SHA384", sslkECDHE, sslaECDSA, sslARIA256GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslNotDefault, 256},
	{0xc061, "ECDHE-ARIA256-GCM-SHA384", "TLS_ECDHE_RSA_WITH_ARIA_256_GCM_SHA384", sslkECDHE, sslaRSA, sslARIA256GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslNotDefault, 256},
	{0xc057, "DHE-DSS-ARIA256-GCM-SHA384", "TLS_DHE_DSS_WITH_ARIA_256_GCM_SHA384", sslkDHE, sslaDSS, sslARIA256GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslNotDefault, 256},
	{0xc053, "DHE-RSA-ARIA256-GCM-SHA384", "TLS_DHE_RSA_WITH_ARIA_256_GCM_SHA384", sslkDHE, sslaRSA, sslARIA256GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslNotDefault, 256},
	{0x00a7, "ADH-AES256-GCM-SHA384", "TLS_DH_anon_WITH_AES_256_GCM_SHA384", sslkDHE, sslaNULL, sslAES256GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslFIPS | sslNotDefault, 256},
	{0xc02b, "ECDHE-ECDSA-AES128-GCM-SHA256", "TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256", sslkECDHE, sslaECDSA, sslAES128GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslFIPS, 128},
	{0xc02f, "ECDHE-RSA-AES128-GCM-SHA256", "TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256", sslkECDHE, sslaRSA, sslAES128GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslFIPS, 128},
	{0x00a2, "DHE-DSS-AES128-GCM-SHA256", "TLS_DHE_DSS_WITH_AES_128_GCM_SHA256", sslkDHE, sslaDSS, sslAES128GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslFIPS | sslNotDefault, 128},
	{0x009e, "DHE-RSA-AES128-GCM-SHA256", "TLS_DHE_RSA_WITH_AES_128_GCM_SHA256", sslkDHE, sslaRSA, sslAES128GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslFIPS, 128},
	{0xc0ac, "ECDHE-ECDSA-AES128-CCM", "TLS_ECDHE_ECDSA_WITH_AES_128_CCM", sslkECDHE, sslaECDSA, sslAES128CCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslNotDefault, 128},
	{0xc09e, "DHE-RSA-AES128-CCM", "TLS_DHE_RSA_WITH_AES_128_CCM", sslkDHE, sslaRSA, sslAES128CCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslNotDefault, 128},
	{0xc05c, "ECDHE-ECDSA-ARIA128-GCM-SHA256", "TLS_ECDHE_ECDSA_WITH_ARIA_128_GCM_SHA256", sslkECDHE, sslaECDSA, sslARIA128GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslNotDefault, 128},
	{0xc060, "ECDHE-ARIA128-GCM-SHA256", "TLS_ECDHE_RSA_WITH_ARIA_128_GCM_SHA256", sslkECDHE, sslaRSA, sslARIA128GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslNotDefault, 128},
	{0xc056, "DHE-DSS-ARIA128-GCM-SHA256", "TLS_DHE_DSS_WITH_ARIA_128_GCM_SHA256", sslkDHE, sslaDSS, sslARIA128GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslNotDefault, 128},
	{0xc052, "DHE-RSA-ARIA128-GCM-SHA256", "TLS_DHE_RSA_WITH_ARIA_128_GCM_SHA256", sslkDHE, sslaRSA, sslARIA128GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslNotDefault, 128},
	{0x00a6, "ADH-AES128-GCM-SHA256", "TLS_DH_anon_WITH_AES_128_GCM_SHA256", sslkDHE, sslaNULL, sslAES128GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslFIPS | sslNotDefault, 128},
	{0xc0af, "ECDHE-ECDSA-AES256-CCM8", "TLS_ECDHE_ECDSA_WITH_AES_256_CCM_8", sslkECDHE, sslaECDSA, sslAES256CCM8, sslAEAD, sslMinTLSv1_2, sslMedium | sslNotDefault, 64},
	{0xc0ae, "ECDHE-ECDSA-AES128-CCM8", "TLS_ECDHE_ECDSA_WITH_AES_128_CCM_8", sslkECDHE, sslaECDSA, sslAES128CCM8, sslAEAD, sslMinTLSv1_2, sslMedium | sslNotDefault, 64},
	{0xc0a3, "DHE-RSA-AES256-CCM8", "TLS_DHE_RSA_WITH_AES_256_CCM_8", sslkDHE, sslaRSA, sslAES256CCM8, sslAEAD, sslMinTLSv1_2, sslMedium | sslNotDefault, 64},
	{0xc0a2, "DHE-RSA-AES128-CCM8", "TLS_DHE_RSA_WITH_AES_128_CCM_8", sslkDHE, sslaRSA, sslAES128CCM8, sslAEAD, sslMinTLSv1_2, sslMedium | sslNotDefault, 64},
	{0xc024, "ECDHE-ECDSA-AES256-SHA384", "TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA384", sslkECDHE, sslaECDSA, sslAES256, sslSHA384, sslMinTLSv1_2, sslHigh | sslFIPS, 256},
	{0xc028, "ECDHE-RSA-AES256-SHA384", "TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA384", sslkECDHE, sslaRSA, sslAES256, sslSHA384, sslMinTLSv1_2, sslHigh | sslFIPS, 256},
	{0x006b, "DHE-RSA-AES256-SHA256", "TLS_DHE_RSA_WITH_AES_256_CBC_SHA256", sslkDHE, sslaRSA, sslAES256, sslSHA256, sslMinTLSv1_2, sslHigh | sslFIPS, 256},
	{0x006a, "DHE-DSS-AES256-SHA256", "TLS_DHE_DSS_WITH_AES_256_CBC_SHA256", sslkDHE, sslaDSS, sslAES256, sslSHA256, sslMinTLSv1_2, sslHigh | sslFIPS | sslNotDefault, 256},
	{0xc073, "ECDHE-ECDSA-CAMELLIA256-SHA384", "TLS_ECDHE_ECDSA_WITH_CAMELLIA_256_CBC_SHA384", sslkECDHE, sslaECDSA, sslCAMELLIA256, sslSHA384, sslMinTLSv1_2, sslHigh | sslNotDefault, 256},
	{0xc077, "ECDHE-RSA-CAMELLIA256-SHA384", "TLS_ECDHE_RSA_WITH_CAMELLIA_256_CBC_SHA384", sslkECDHE, sslaRSA, sslCAMELLIA256, sslSHA384, sslMinTLSv1_2, sslHigh | sslNotDefault, 256},
	{0x00c4, "DHE-RSA-CAMELLIA256-SHA256", "TLS_DHE_RSA_WITH_CAMELLIA_256_CBC_SHA256", sslkDHE, sslaRSA, sslCAMELLIA256, sslSHA256, sslMinTLSv1_2, sslHigh | sslNotDefault, 256},
	{0x00c3, "DHE-DSS-CAMELLIA256-SHA256", "TLS_DHE_DSS_WITH_CAMELLIA_256_CBC_SHA256", sslkDHE, sslaDSS, sslCAMELLIA256, sslSHA256, sslMinTLSv1_2, sslHigh | sslNotDefault, 256},
	{0x006d, "ADH-AES256-SHA256", "TLS_DH_anon_WITH_AES_256_CBC_SHA256", sslkDHE, sslaNULL, sslAES256, sslSHA256, sslMinTLSv1_2, sslHigh | sslFIPS | sslNotDefault, 256},
	{0x00c5, "ADH-CAMELLIA256-SHA256", "TLS_DH_anon_WITH_CAMELLIA_256_CBC_SHA256", sslkDHE, sslaNULL, sslCAMELLIA256, sslSHA256, sslMinTLSv1_2, sslHigh | sslNotDefault, 256},
	{0xc023, "ECDHE-ECDSA-AES128-SHA256", "TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA256", sslkECDHE, sslaECDSA, sslAES128, sslSHA256, sslMinTLSv1_2, sslHigh | sslFIPS, 128},
	{0xc027, "ECDHE-RSA-AES128-SHA256", "TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA256", sslkECDHE, sslaRSA, sslAES128, sslSHA256, sslMinTLSv1_2, sslHigh | sslFIPS, 128},
	{0x0067, "DHE-RSA-AES128-SHA256", "TLS_DHE_RSA_WITH_AES_128_CBC_SHA256", sslkDHE, sslaRSA, sslAES128, sslSHA256, sslMinTLSv1_2, sslHigh | sslFIPS, 128},
	{0x0040, "DHE-DSS-AES128-SHA256", "TLS_DHE_DSS_WITH_AES_128_CBC_SHA256", sslkDHE, sslaDSS, sslAES128, sslSHA256, sslMinTLSv1_2, sslHigh | sslFIPS | sslNotDefault, 128},
	{0xc072, "ECDHE-ECDSA-CAMELLIA128-SHA256", "TLS_ECDHE_ECDSA_WITH_CAMELLIA_128_CBC_SHA256", sslkECDHE, sslaECDSA, sslCAMELLIA128, sslSHA256, sslMinTLSv1_2, sslHigh | sslNotDefault, 128},
	{0xc076, "ECDHE-RSA-CAMELLIA128-SHA256", "TLS_ECDHE_RSA_WITH_CAMELLIA_128_CBC_SHA256", sslkECDHE, sslaRSA, sslCAMELLIA128, sslSHA256, sslMinTLSv1_2, sslHigh | sslNotDefault, 128},
	{0x00be, "DHE-RSA-CAMELLIA128-SHA256", "TLS_DHE_RSA_WITH_CAMELLIA_128_CBC_SHA256", sslkDHE, sslaRSA, sslCAMELLIA128, sslSHA256, sslMinTLSv1_2, sslHigh | sslNotDefault, 128},
	{0x00bd, "DHE-DSS-CAMELLIA128-SHA256", "TLS_DHE_DSS_WITH_CAMELLIA_128_CBC_SHA256", sslkDHE, sslaDSS, sslCAMELLIA128, sslSHA256, sslMinTLSv1_2, sslHigh | sslNotDefault, 128},
	{0x006c, "ADH-AES128-SHA256", "TLS_DH_anon_WITH_AES_128_CBC_SHA256", sslkDHE, sslaNULL, sslAES128, sslSHA256, sslMinTLSv1_2, sslHigh | sslFIPS | sslNotDefault, 128},
	{0x00bf, "ADH-CAMELLIA128-SHA256", "TLS_DH_anon_WITH_CAMELLIA_128_CBC_SHA256", sslkDHE, sslaNULL, sslCAMELLIA128, sslSHA256, sslMinTLSv1_2, sslHigh | sslNotDefault, 128},
	{0xc00a, "ECDHE-ECDSA-AES256-SHA", "TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA", sslkECDHE, sslaECDSA, sslAES256, sslSHA1, sslMinTLSv1, sslHigh | sslFIPS, 256},
	{0xc014, "ECDHE-RSA-AES256-SHA", "TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA", sslkECDHE, sslaRSA, sslAES256, sslSHA1, sslMinTLSv1, sslHigh | sslFIPS, 256},
	{0x0039, "DHE-RSA-AES256-SHA", "TLS_DHE_RSA_WITH_AES_256_CBC_SHA", sslkDHE, sslaRSA, sslAES256, sslSHA1, sslMinSSLv3, sslHigh | sslFIPS, 256},
	{0x0038, "DHE-DSS-AES256-SHA", "TLS_DHE_DSS_WITH_AES_256_CBC_SHA", sslkDHE, sslaDSS, sslAES256, sslSHA1, sslMinSSLv3, sslHigh | sslFIPS | sslNotDefault, 256},
	{0x0088, "DHE-RSA-CAMELLIA256-SHA", "TLS_DHE_RSA_WITH_CAMELLIA_256_CBC_SHA", sslkDHE, sslaRSA, sslCAMELLIA256, sslSHA1, sslMinSSLv3, sslHigh | sslNotDefault, 256},
	{0x0087, "DHE-DSS-CAMELLIA256-SHA", "TLS_DHE_DSS_WITH_CAMELLIA_256_CBC_SHA", sslkDHE, sslaDSS, sslCAMELLIA256, sslSHA1, sslMinSSLv3, sslHigh | sslNotDefault, 256},
	{0xc019, "AECDH-AES256-SHA", "TLS_ECDH_anon_WITH_AES_256_CBC_SHA", sslkECDHE, sslaNULL, sslAES256, sslSHA1, sslMinTLSv1, sslHigh | sslFIPS | sslNotDefault, 256},
	{0x003a, "ADH-AES256-SHA", "TLS_DH_anon_WITH_AES_256_CBC_SHA", sslkDHE, sslaNULL, sslAES256, sslSHA1, sslMinSSLv3, sslHigh | sslFIPS | sslNotDefault, 256},
	{0x0089, "ADH-CAMELLIA256-SHA", "TLS_DH_anon_WITH_CAMELLIA_256_CBC_SHA", sslkDHE, sslaNULL, sslCAMELLIA256, sslSHA1, sslMinSSLv3, sslHigh | sslNotDefault, 256},
	{0xc009, "ECDHE-ECDSA-AES128-SHA", "TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA", sslkECDHE, sslaECDSA, sslAES128, sslSHA1, sslMinTLSv1, sslHigh | sslFIPS, 128},
	{0xc013, "ECDHE-RSA-AES128-SHA", "TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA", sslkECDHE, sslaRSA, sslAES128, sslSHA1, sslMinTLSv1, sslHigh | sslFIPS, 128},
	{0x0033, "DHE-RSA-AES128-SHA", "TLS_DHE_RSA_WITH_AES_128_CBC_SHA", sslkDHE, sslaRSA, sslAES128, sslSHA1, sslMinSSLv3, sslHigh | sslFIPS, 128},
	{0x0032, "DHE-DSS-AES128-SHA", "TLS_DHE_DSS_WITH_AES_128_CBC_SHA", sslkDHE, sslaDSS, sslAES128, sslSHA1, sslMinSSLv3, sslHigh | sslFIPS | sslNotDefault, 128},
	{0x0045, "DHE-RSA-CAMELLIA128-SHA", "TLS_DHE_RSA_WITH_CAMELLIA_128_CBC_SHA", sslkDHE, sslaRSA, sslCAMELLIA128, sslSHA1, sslMinSSLv3, sslHigh | sslNotDefault, 128},
	{0x0044, "DHE-DSS-CAMELLIA128-SHA", "TLS_DHE_DSS_WITH_CAMELLIA_128_CBC_SHA", sslkDHE, sslaDSS, sslCAMELLIA128, sslSHA1, sslMinSSLv3, sslHigh | sslNotDefault, 128},
	{0xc018, "AECDH-AES128-SHA", "TLS_ECDH_anon_WITH_AES_128_CBC_SHA", sslkECDHE, sslaNULL, sslAES128, sslSHA1, sslMinTLSv1, sslHigh | sslFIPS | sslNotDefault, 128},
	{0x0034, "ADH-AES128-SHA", "TLS_DH_anon_WITH_AES_128_CBC_SHA", sslkDHE, sslaNULL, sslAES128, sslSHA1, sslMinSSLv3, sslHigh | sslFIPS | sslNotDefault, 128},
	{0x0046, "ADH-CAMELLIA128-SHA", "TLS_DH_anon_WITH_CAMELLIA_128_CBC_SHA", sslkDHE, sslaNULL, sslCAMELLIA128, sslSHA1, sslMinSSLv3, sslHigh | sslNotDefault, 128},
	{0x00ad, "RSA-PSK-AES256-GCM-SHA384", "TLS_RSA_PSK_WITH_AES_256_GCM_SHA384", sslkRSAPSK, sslaRSA, sslAES256GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslFIPS, 256},
	{0x00ab, "DHE-PSK-AES256-GCM-SHA384", "TLS_DHE_PSK_WITH_AES_256_GCM_SHA384", sslkDHEPSK, sslaPSK, sslAES256GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslFIPS, 256},
	{0xccae, "RSA-PSK-CHACHA20-POLY1305", "TLS_RSA_PSK_WITH_CHACHA20_POLY1305_SHA256", sslkRSAPSK, sslaRSA, sslCHACHA20POLY1305, sslAEAD, sslMinTLSv1_2, sslHigh, 256},
	{0xccad, "DHE-PSK-CHACHA20-POLY1305", "TLS_DHE_PSK_WITH_CHACHA20_POLY1305_SHA256", sslkDHEPSK, sslaPSK, sslCHACHA20POLY1305, sslAEAD, sslMinTLSv1_2, sslHigh, 256},
	{0xccac, "ECDHE-PSK-CHACHA20-POLY1305", "TLS_ECDHE_PSK_WITH_CHACHA20_POLY1305_SHA256", sslkECDHEPSK, sslaPSK, sslCHACHA20POLY1305, sslAEAD, sslMinTLSv1_2, sslHigh, 256},
	{0xc0a7, "DHE-PSK-AES256-CCM", "TLS_DHE_PSK_WITH_AES_256_CCM", sslkDHEPSK, sslaPSK, sslAES256CCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslNotDefault, 256},
	{0xc06f, "RSA-PSK-ARIA256-GCM-SHA384", "TLS_RSA_PSK_WITH_ARIA_256_GCM_SHA384", sslkRSAPSK, sslaRSA, sslARIA256GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslNotDefault, 256},
	{0xc06d, "DHE-PSK-ARIA256-GCM-SHA384", "TLS_DHE_PSK_WITH_ARIA_256_GCM_SHA384", sslkDHEPSK, sslaPSK, sslARIA256GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslNotDefault, 256},
	{0x009d, "AES256-GCM-SHA384", "TLS_RSA_WITH_AES_256_GCM_SHA384", sslkRSA, sslaRSA, sslAES256GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslFIPS, 256},
	{0xc09d, "AES256-CCM", "TLS_RSA_WITH_AES_256_CCM", sslkRSA, sslaRSA, sslAES256CCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslNotDefault, 256},
	{0xc051, "ARIA256-GCM-SHA384", "TLS_RSA_WITH_ARIA_256_GCM_SHA384", sslkRSA, sslaRSA, sslARIA256GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslNotDefault, 256},
	{0x00a9, "PSK-AES256-GCM-SHA384", "TLS_PSK_WITH_AES_256_GCM_SHA384", sslkPSK, sslaPSK, sslAES256GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslFIPS, 256},
	{0xccab, "PSK-CHACHA20-POLY1305", "TLS_PSK_WITH_CHACHA20_POLY1305_SHA256", sslkPSK, sslaPSK, sslCHACHA20POLY1305, sslAEAD, sslMinTLSv1_2, sslHigh, 256},
	{0xc0a5, "PSK-AES256-CCM", "TLS_PSK_WITH_AES_256_CCM", sslkPSK, sslaPSK, sslAES256CCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslNotDefault, 256},
	{0xc06b, "PSK-ARIA256-GCM-SHA384", "TLS_PSK_WITH_ARIA_256_GCM_SHA384", sslkPSK, sslaPSK, sslARIA256GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslNotDefault, 256},
	{0x00ac, "RSA-PSK-AES128-GCM-SHA256", "TLS_RSA_PSK_WITH_AES_128_GCM_SHA256", sslkRSAPSK, sslaRSA, sslAES128GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslFIPS, 128},
	{0x00aa, "DHE-PSK-AES128-GCM-SHA256", "TLS_DHE_PSK_WITH_AES_128_GCM_SHA256", sslkDHEPSK, sslaPSK, sslAES128GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslFIPS, 128},
	{0xc0a6, "DHE-PSK-AES128-CCM", "TLS_DHE_PSK_WITH_AES_128_CCM", sslkDHEPSK, sslaPSK, sslAES128CCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslNotDefault, 128},
	{0xc06e, "RSA-PSK-ARIA128-GCM-SHA256", "TLS_RSA_PSK_WITH_ARIA_128_GCM_SHA256", sslkRSAPSK, sslaRSA, sslARIA128GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslNotDefault, 128},
	{0xc06c, "DHE-PSK-ARIA128-GCM-SHA256", "TLS_DHE_PSK_WITH_ARIA_128_GCM_SHA256", sslkDHEPSK, sslaPSK, sslARIA128GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslNotDefault, 128},
	{0x009c, "AES128-GCM-SHA256", "TLS_RSA_WITH_AES_128_GCM_SHA256", sslkRSA, sslaRSA, sslAES128GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslFIPS, 128},
	{0xc09c, "AES128-CCM", "TLS_RSA_WITH_AES_128_CCM", sslkRSA, sslaRSA, sslAES128CCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslNotDefault, 128},
	{0xc050, "ARIA128-GCM-SHA256", "TLS_RSA_WITH_ARIA_128_GCM_SHA256", sslkRSA, sslaRSA, sslARIA128GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslNotDefault, 128},
	{0x00a8, "PSK-AES128-GCM-SHA256", "TLS_PSK_WITH_AES_128_GCM_SHA256", sslkPSK, sslaPSK, sslAES128GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslFIPS, 128},
	{0xc0a4, "PSK-AES128-CCM", "TLS_PSK_WITH_AES_128_CCM", sslkPSK, sslaPSK, sslAES128CCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslNotDefault, 128},
	{0xc06a, "PSK-ARIA128-GCM-SHA256", "TLS_PSK_WITH_ARIA_128_GCM_SHA256", sslkPSK, sslaPSK, sslARIA128GCM, sslAEAD, sslMinTLSv1_2, sslHigh | sslNotDefault, 128},
	{0xc0ab, "DHE-PSK-AES256-CCM8", "TLS_PSK_DHE_WITH_AES_256_CCM_8", sslkDHEPSK, sslaPSK, sslAES256CCM8, sslAEAD, sslMinTLSv1_2, sslMedium | sslNotDefault, 64},
	{0xc0aa, "DHE-PSK-AES128-CCM8", "TLS_PSK_DHE_WITH_AES_128_CCM_8", sslkDHEPSK, sslaPSK, sslAES128CCM8, sslAEAD, sslMinTLSv1_2, sslMedium | sslNotDefault, 64},
	{0xc0a1, "AES256-CCM8", "TLS_RSA_WITH_AES_256_CCM_8", sslkRSA, sslaRSA, sslAES256CCM8, sslAEAD, sslMinTLSv1_2, sslMedium | sslNotDefault, 64},
	{0xc0a0, "AES128-CCM8", "TLS_RSA_WITH_AES_128_CCM_8", sslkRSA, sslaRSA, sslAES128CCM8, sslAEAD, sslMinTLSv1_2, sslMedium | sslNotDefault, 64},
	{0xc0a9, "PSK-AES256-CCM8", "TLS_PSK_WITH_AES_256_CCM_8", sslkPSK, sslaPSK, sslAES256CCM8, sslAEAD, sslMinTLSv1_2, sslMedium | sslNotDefault, 64},
	{0xc0a8, "PSK-AES128-CCM8", "TLS_PSK_WITH_AES_128_CCM_8", sslkPSK, sslaPSK, sslAES128CCM8, sslAEAD, sslMinTLSv1_2, sslMedium | sslNotDefault, 64},
	{0x003d, "AES256-SHA256", "TLS_RSA_WITH_AES_256_CBC_SHA256", sslkRSA, sslaRSA, sslAES256, sslSHA256, sslMinTLSv1_2, sslHigh | sslFIPS, 256},
	{0x00c0, "CAMELLIA256-SHA256", "TLS_RSA_WITH_CAMELLIA_256_CBC_SHA256", sslkRSA, sslaRSA, sslCAMELLIA256, sslSHA256, sslMinTLSv1_2, sslHigh | sslNotDefault, 256},
	{0x003c, "AES128-SHA256", "TLS_RSA_WITH_AES_128_CBC_SHA256", sslkRSA, sslaRSA, sslAES128, sslSHA256, sslMinTLSv1_2, sslHigh | sslFIPS, 128},
	{0x00ba, "CAMELLIA128-SHA256", "TLS_RSA_WITH_CAMELLIA_128_CBC_SHA256", sslkRSA, sslaRSA, sslCAMELLIA128, sslSHA256, sslMinTLSv1_2, sslHigh | sslNotDefault, 128},
	{0xc038, "ECDHE-PSK-AES256-CBC-SHA384", "TLS_ECDHE_PSK_WITH_AES_256_CBC_SHA384", sslkECDHEPSK, sslaPSK, sslAES256, sslSHA384, sslMinTLSv1, sslHigh | sslFIPS, 256},
	{0xc036, "ECDHE-PSK-AES256-CBC-SHA", "TLS_ECDHE_PSK_WITH_AES_256_CBC_SHA", sslkECDHEPSK, sslaPSK, sslAES256, sslSHA1, sslMinTLSv1, sslHigh | sslFIPS, 256},
	{0xc022, "SRP-DSS-AES-256-CBC-SHA", "TLS_SRP_SHA_DSS_WITH_AES_256_CBC_SHA", sslkSRP, sslaDSS, sslAES256, sslSHA1, sslMinSSLv3, sslHigh | sslNotDefault, 256},
	{0xc021, "SRP-RSA-AES-256-CBC-SHA", "TLS_SRP_SHA_RSA_WITH_AES_256_CBC_SHA", sslkSRP, sslaRSA, sslAES256, sslSHA1, sslMinSSLv3, sslHigh, 256},
	{0xc020, "SRP-AES-256-CBC-SHA", "TLS_SRP_SHA_WITH_AES_256_CBC_SHA", sslkSRP, sslaSRP, sslAES256, sslSHA1, sslMinSSLv3, sslHigh, 256},
	{0x00b7, "RSA-PSK-AES256-CBC-SHA384", "TLS_RSA_PSK_WITH_AES_256_CBC_SHA384", sslkRSAPSK, sslaRSA, sslAES256, sslSHA384, sslMinTLSv1, sslHigh | sslFIPS, 256},
	{0x00b3, "DHE-PSK-AES256-CBC-SHA384", "TLS_DHE_PSK_WITH_AES_256_CBC_SHA384", sslkDHEPSK, sslaPSK, sslAES256, sslSHA384, sslMinTLSv1, sslHigh | sslFIPS, 256},
	{0x0095, "RSA-PSK-AES256-CBC-SHA", "TLS_RSA_PSK_WITH_AES_256_CBC_SHA", sslkRSAPSK, sslaRSA, sslAES256, sslSHA1, sslMinSSLv3, sslHigh | sslFIPS, 256},
	{0x0091, "DHE-PSK-AES256-CBC-SHA", "TLS_DHE_PSK_WITH_AES_256_CBC_SHA", sslkDHEPSK, sslaPSK, sslAES256, sslSHA1, sslMinSSLv3, sslHigh | sslFIPS, 256},
	{0xc09b, "ECDHE-PSK-CAMELLIA256-SHA384", "TLS_ECDHE_PSK_WITH_CAMELLIA_256_CBC_SHA384", sslkECDHEPSK, sslaPSK, sslCAMELLIA256, sslSHA384, sslMinTLSv1, sslHigh | sslNotDefault, 256},
	{0xc099, "RSA-PSK-CAMELLIA256-SHA384", "TLS_RSA_PSK_WITH_CAMELLIA_256_CBC_SHA384", sslkRSAPSK, sslaRSA, sslCAMELLIA256, sslSHA384, sslMinTLSv1, sslHigh | sslNotDefault, 256},
	{0xc097, "DHE-PSK-CAMELLIA256-SHA384", "TLS_DHE_PSK_WITH_CAMELLIA_256_CBC_SHA384", sslkDHEPSK, sslaPSK, sslCAMELLIA256, sslSHA384, sslMinTLSv1, sslHigh | sslNotDefault, 256},
	{0x0035, "AES256-SHA", "TLS_RSA_WITH_AES_256_CBC_SHA", sslkRSA, sslaRSA, sslAES256, sslSHA1, sslMinSSLv3, sslHigh | sslFIPS, 256},
	{0x0084, "CAMELLIA256-SHA", "TLS_RSA_WITH_CAMELLIA_256_CBC_SHA", sslkRSA, sslaRSA, sslCAMELLIA256, sslSHA1, sslMinSSLv3, sslHigh | sslNotDefault, 256},
	{0x00af, "PSK-AES256-CBC-SHA384", "TLS_PSK_WITH_AES_256_CBC_SHA384", sslkPSK, sslaPSK, sslAES256, sslSHA384, sslMinTLSv1, sslHigh | sslFIPS, 256},
	{0x008d, "PSK-AES256-CBC-SHA", "TLS_PSK_WITH_AES_256_CBC_SHA", sslkPSK, sslaPSK, sslAES256, sslSHA1, sslMinSSLv3, sslHigh | sslFIPS, 256},
	{0xc095, "PSK-CAMELLIA256-SHA384", "TLS_PSK_WITH_CAMELLIA_256_CBC_SHA384", sslkPSK, sslaPSK, sslCAMELLIA256, sslSHA384, sslMinTLSv1, sslHigh | sslNotDefault, 256},
	{0xc037, "ECDHE-PSK-AES128-CBC-SHA256", "TLS_ECDHE_PSK_WITH_AES_128_CBC_SHA256", sslkECDHEPSK, sslaPSK, sslAES128, sslSHA256, sslMinTLSv1, sslHigh | sslFIPS, 128},
	{0xc035, "ECDHE-PSK-AES128-CBC-SHA", "TLS_ECDHE_PSK_WITH_AES_128_CBC_SHA", sslkECDHEPSK, sslaPSK, sslAES128, sslSHA1, sslMinTLSv1, sslHigh | sslFIPS, 128},
	{0xc01f, "SRP-DSS-AES-128-CBC-SHA", "TLS_SRP_SHA_DSS_WITH_AES_128_CBC_SHA", sslkSRP, sslaDSS, sslAES128, sslSHA1, sslMinSSLv3, sslHigh | sslNotDefault, 128},
	{0xc01e, "SRP-RSA-AES-128-CBC-SHA", "TLS_SRP_SHA_RSA_WITH_AES_128_CBC_SHA", sslkSRP, sslaRSA, sslAES128, sslSHA1, sslMinSSLv3, sslHigh, 128},
	{0xc01d, "SRP-AES-128-CBC-SHA", "TLS_SRP_SHA_WITH_AES_128_CBC_SHA", sslkSRP, sslaSRP, sslAES128, sslSHA1, sslMinSSLv3, sslHigh, 128},
	{0x00b6, "RSA-PSK-AES128-CBC-SHA256", "TLS_RSA_PSK_WITH_AES_128_CBC_SHA256", sslkRSAPSK, sslaRSA, sslAES128, sslSHA256, sslMinTLSv1, sslHigh | sslFIPS, 128},
	{0x00b2, "DHE-PSK-AES128-CBC-SHA256", "TLS_DHE_PSK_WITH_AES_128_CBC_SHA256", sslkDHEPSK, sslaPSK, sslAES128, sslSHA256, sslMinTLSv1, sslHigh | sslFIPS, 128},
	{0x0094, "RSA-PSK-AES128-CBC-SHA", "TLS_RSA_PSK_WITH_AES_128_CBC_SHA", sslkRSAPSK, sslaRSA, sslAES128, sslSHA1, sslMinSSLv3, sslHigh | sslFIPS, 128},
	{0x0090, "DHE-PSK-AES128-CBC-SHA", "TLS_DHE_PSK_WITH_AES_128_CBC_SHA", sslkDHEPSK, sslaPSK, sslAES128, sslSHA1, sslMinSSLv3, sslHigh | sslFIPS, 128},
	{0xc09a, "ECDHE-PSK-CAMELLIA128-SHA256", "TLS_ECDHE_PSK_WITH_CAMELLIA_128_CBC_SHA256", sslkECDHEPSK, sslaPSK, sslCAMELLIA128, sslSHA256, sslMinTLSv1, sslHigh | sslNotDefault, 128},
	{0xc098, "RSA-PSK-CAMELLIA128-SHA256", "TLS_RSA_PSK_WITH_CAMELLIA_128_CBC_SHA256", sslkRSAPSK, sslaRSA, sslCAMELLIA128, sslSHA256, sslMinTLSv1, sslHigh | sslNotDefault, 128},
	{0xc096, "DHE-PSK-CAMELLIA128-SHA256", "TLS_DHE_PSK_WITH_CAMELLIA_128_CBC_SHA256", sslkDHEPSK, sslaPSK, sslCAMELLIA128, sslSHA256, sslMinTLSv1, sslHigh | sslNotDefault, 128},
	{0x002f, "AES128-SHA", "TLS_RSA_WITH_AES_128_CBC_SHA", sslkRSA, sslaRSA, sslAES128, sslSHA1, sslMinSSLv3, sslHigh | sslFIPS, 128},
	{0x0041, "CAMELLIA128-SHA", "TLS_RSA_WITH_CAMELLIA_128_CBC_SHA", sslkRSA, sslaRSA, sslCAMELLIA128, sslSHA1, sslMinSSLv3, sslHigh | sslNotDefault, 128},
	{0x00ae, "PSK-AES128-CBC-SHA256", "TLS_PSK_WITH_AES_128_CBC_SHA256", sslkPSK, sslaPSK, sslAES128, sslSHA256, sslMinTLSv1, sslHigh | sslFIPS, 128},
	{0x008c, "PSK-AES128-CBC-SHA", "TLS_PSK_WITH_AES_128_CBC_SHA", sslkPSK, sslaPSK, sslAES128, sslSHA1, sslMinSSLv3, sslHigh | sslFIPS, 128},
	{0xc094, "PSK-CAMELLIA128-SHA256", "TLS_PSK_WITH_CAMELLIA_128_CBC_SHA256", sslkPSK, sslaPSK, sslCAMELLIA128, sslSHA256, sslMinTLSv1, sslHigh | sslNotDefault, 128},
	{0xc006, "ECDHE-ECDSA-NULL-SHA", "TLS_ECDHE_ECDSA_WITH_NULL_SHA", sslkECDHE, sslaECDSA, ssleNULL, sslSHA1, sslMinTLSv1, sslStrongNone, 0},
	{0xc010, "ECDHE-RSA-NULL-SHA", "TLS_ECDHE_RSA_WITH_NULL_SHA", sslkECDHE, sslaRSA, ssleNULL, sslSHA1, sslMinTLSv1, sslStrongNone, 0},
	{0xc015, "AECDH-NULL-SHA", "TLS_ECDH_anon_WITH_NULL_SHA", sslkECDHE, sslaNULL, ssleNULL, sslSHA1, sslMinTLSv1, sslStrongNone, 0},
	{0x003b, "NULL-SHA256", "TLS_RSA_WITH_NULL_SHA256", sslkRSA, sslaRSA, ssleNULL, sslSHA256, sslMinTLSv1_2, sslStrongNone, 0},
	{0xc03b, "ECDHE-PSK-NULL-SHA384", "TLS_ECDHE_PSK_WITH_NULL_SHA384", sslkECDHEPSK, sslaPSK, ssleNULL, sslSHA384, sslMinTLSv1, sslStrongNone, 0},
	{0xc03a, "ECDHE-PSK-NULL-SHA256", "TLS_ECDHE_PSK_WITH_NULL_SHA256", sslkECDHEPSK, sslaPSK, ssleNULL, sslSHA256, sslMinTLSv1, sslStrongNone, 0},
	{0xc039, "ECDHE-PSK-NULL-SHA", "TLS_ECDHE_PSK_WITH_NULL_SHA", sslkECDHEPSK, sslaPSK, ssleNULL, sslSHA1, sslMinTLSv1, sslStrongNone, 0},
	{0x00b9, "RSA-PSK-NULL-SHA384", "TLS_RSA_PSK_WITH_NULL_SHA384", sslkRSAPSK, sslaRSA, ssleNULL, sslSHA384, sslMinTLSv1, sslStrongNone, 0},
	{0x00b8, "RSA-PSK-NULL-SHA256", "TLS_RSA_PSK_WITH_NULL_SHA256", sslkRSAPSK, sslaRSA, ssleNULL, sslSHA256, sslMinTLSv1, sslStrongNone, 0},
	{0x00b5, "DHE-PSK-NULL-SHA384", "TLS_DHE_PSK_WITH_NULL_SHA384", sslkDHEPSK, sslaPSK, ssleNULL, sslSHA384, sslMinTLSv1, sslStrongNone, 0},
	{0x00b4, "DHE-PSK-NULL-SHA256", "TLS_DHE_PSK_WITH_NULL_SHA256", sslkDHEPSK, sslaPSK, ssleNULL, sslSHA256, sslMinTLSv1, sslStrongNone, 0},
	{0x002e, "RSA-PSK-NULL-SHA", "TLS_RSA_PSK_WITH_NULL_SHA", sslkRSAPSK, sslaRSA, ssleNULL, sslSHA1, sslMinSSLv3, sslStrongNone, 0},
	{0x002d, "DHE-PSK-NULL-SHA", "TLS_DHE_PSK_WITH_NULL_SHA", sslkDHEPSK, sslaPSK, ssleNULL, sslSHA1, sslMinSSLv3, sslStrongNone, 0},
	{0x0002, "NULL-SHA", "TLS_RSA_WITH_NULL_SHA", sslkRSA, sslaRSA, ssleNULL, sslSHA1, sslMinSSLv3, sslStrongNone, 0},
	{0x0001, "NULL-MD5", "TLS_RSA_WITH_NULL_MD5", sslkRSA, sslaRSA, ssleNULL, sslMD5, sslMinSSLv3, sslStrongNone, 0},
	{0x00b1, "PSK-NULL-SHA384", "TLS_PSK_WITH_NULL_SHA384", sslkPSK, sslaPSK, ssleNULL, sslSHA384, sslMinTLSv1, sslStrongNone, 0},
	{0x00b0, "PSK-NULL-SHA256", "TLS_PSK_WITH_NULL_SHA256", sslkPSK, sslaPSK, ssleNULL, sslSHA256, sslMinTLSv1, sslStrongNone, 0},
	{0x002c, "PSK-NULL-SHA", "TLS_PSK_WITH_NULL_SHA", sslkPSK, sslaPSK, ssleNULL, sslSHA1, sslMinSSLv3, sslStrongNone, 0},
}

type sslCipherAlias struct {
	name     string
	mkey     uint32
	auth     uint32
	enc      uint32
	mac      uint32
	minTLS   int
	strength uint32
}

// sslCipherAliases is ssl_ciph.c's cipher_aliases, less the aliases of
// classes OpenSSL 3.6 does not offer.
var sslCipherAliases = []sslCipherAlias{
	{name: "ALL", enc: ^ssleNULL},
	{name: "COMPLEMENTOFALL", enc: ssleNULL},
	{name: "COMPLEMENTOFDEFAULT", strength: sslNotDefault},

	{name: "kRSA", mkey: sslkRSA},
	{name: "kEDH", mkey: sslkDHE},
	{name: "kDHE", mkey: sslkDHE},
	{name: "DH", mkey: sslkDHE},
	{name: "kEECDH", mkey: sslkECDHE},
	{name: "kECDHE", mkey: sslkECDHE},
	{name: "ECDH", mkey: sslkECDHE},
	{name: "kPSK", mkey: sslkPSK},
	{name: "kRSAPSK", mkey: sslkRSAPSK},
	{name: "kECDHEPSK", mkey: sslkECDHEPSK},
	{name: "kDHEPSK", mkey: sslkDHEPSK},
	{name: "kSRP", mkey: sslkSRP},

	{name: "aRSA", auth: sslaRSA},
	{name: "aDSS", auth: sslaDSS},
	{name: "DSS", auth: sslaDSS},
	{name: "aNULL", auth: sslaNULL},
	{name: "aECDSA", auth: sslaECDSA},
	{name: "ECDSA", auth: sslaECDSA},
	{name: "aPSK", auth: sslaPSK},
	{name: "aSRP", auth: sslaSRP},

	{name: "EDH", mkey: sslkDHE, auth: ^sslaNULL},
	{name: "DHE", mkey: sslkDHE, auth: ^sslaNULL},
	{name: "EECDH", mkey: sslkECDHE, auth: ^sslaNULL},
	{name: "ECDHE", mkey: sslkECDHE, auth: ^sslaNULL},
	{name: "NULL", enc: ssleNULL},
	{name: "RSA", mkey: sslkRSA, auth: sslaRSA},
	{name: "ADH", mkey: sslkDHE, auth: sslaNULL},
	{name: "AECDH", mkey: sslkECDHE, auth: sslaNULL},
	{name: "PSK", mkey: sslPSK},
	{name: "SRP", mkey: sslkSRP},

	{name: "eNULL", enc: ssleNULL},
	{name: "AES128", enc: sslAES128 | sslAES128GCM | sslAES128CCM | sslAES128CCM8},
	{name: "AES256", enc: sslAES256 | sslAES256GCM | sslAES256CCM | sslAES256CCM8},
	{name: "AES", enc: sslAES},
	{name: "AESGCM", enc: sslAESGCM},
	{name: "AESCCM", enc: sslAESCCM},
	{name: "AESCCM8", enc: sslAES128CCM8 | sslAES256CCM8},
	{name: "CAMELLIA128", enc: sslCAMELLIA128},
	{name: "CAMELLIA256", enc: sslCAMELLIA256},
	{name: "CAMELLIA", enc: sslCAMELLIA128 | sslCAMELLIA256},
	{name: "CHACHA20", enc: sslCHACHA20POLY1305},
	{name: "ARIA", enc: sslARIA128GCM | sslARIA256GCM},
	{name: "ARIAGCM", enc: sslARIA128GCM | sslARIA256GCM},
	{name: "ARIA128", enc: sslARIA128GCM},
	{name: "ARIA256", enc: sslARIA256GCM},
	{name: "CBC", enc: sslCBC},

	{name: "MD5", mac: sslMD5},
	{name: "SHA1", mac: sslSHA1},
	{name: "SHA", mac: sslSHA1},
	{name: "SHA256", mac: sslSHA256},
	{name: "SHA384", mac: sslSHA384},

	{name: "SSLv3", minTLS: sslMinSSLv3},
	{name: "TLSv1", minTLS: sslMinTLSv1},
	{name: "TLSv1.0", minTLS: sslMinTLSv1},
	{name: "TLSv1.2", minTLS: sslMinTLSv1_2},

	{name: "LOW", strength: sslLow},
	{name: "MEDIUM", strength: sslMedium},
	{name: "HIGH", strength: sslHigh},
	{name: "FIPS", enc: ^ssleNULL, strength: sslFIPS},
}

// sslDefaultCipherList is OSSL_default_cipher_list.
const sslDefaultCipherList = "ALL:!COMPLEMENTOFDEFAULT:!eNULL"

type sslCipherOrder struct {
	cipher     *sslOpenSSLCipher
	active     bool
	prev, next *sslCipherOrder
}

type sslCipherRuleKind int

const (
	sslCipherAdd sslCipherRuleKind = iota
	sslCipherKill
	sslCipherDel
	sslCipherOrd
	sslCipherSpecial
)

// sslCipherListBuilder is the state of ssl_create_cipher_list: the cipher
// list with its active ciphers, and the security level that @SECLEVEL
// sets.
type sslCipherListBuilder struct {
	head, tail *sslCipherOrder
	level      int
}

func (b *sslCipherListBuilder) appendTail(curr *sslCipherOrder) {
	if curr == b.tail {
		return
	}
	if curr == b.head {
		b.head = curr.next
	}
	if curr.prev != nil {
		curr.prev.next = curr.next
	}
	if curr.next != nil {
		curr.next.prev = curr.prev
	}
	b.tail.next = curr
	curr.prev = b.tail
	curr.next = nil
	b.tail = curr
}

func (b *sslCipherListBuilder) appendHead(curr *sslCipherOrder) {
	if curr == b.head {
		return
	}
	if curr == b.tail {
		b.tail = curr.prev
	}
	if curr.next != nil {
		curr.next.prev = curr.prev
	}
	if curr.prev != nil {
		curr.prev.next = curr.next
	}
	b.head.prev = curr
	curr.next = b.head
	curr.prev = nil
	b.head = curr
}

// sslCipherPattern is what a rule matches: a cipher id or the classes of
// its aliases, or the strength in bits (strengthBits >= 0).
type sslCipherPattern struct {
	id                   uint16
	mkey, auth, enc, mac uint32
	minTLS               int
	strength             uint32
	strengthBits         int
}

func (p *sslCipherPattern) matches(c *sslOpenSSLCipher) bool {
	if p.strengthBits >= 0 {
		return p.strengthBits == c.bits
	}
	switch {
	case p.id != 0 && p.id != c.id:
		return false
	case p.mkey != 0 && p.mkey&c.mkey == 0:
		return false
	case p.auth != 0 && p.auth&c.auth == 0:
		return false
	case p.enc != 0 && p.enc&c.enc == 0:
		return false
	case p.mac != 0 && p.mac&c.mac == 0:
		return false
	case p.minTLS != 0 && p.minTLS != c.minTLS:
		return false
	case p.strength&sslStrongMask != 0 && p.strength&sslStrongMask&c.strength == 0:
		return false
	case p.strength&sslDefaultMask != 0 && p.strength&sslDefaultMask&c.strength == 0:
		return false
	}
	return true
}

// apply is ssl_cipher_apply_rule.
func (b *sslCipherListBuilder) apply(p sslCipherPattern, rule sslCipherRuleKind) {
	reverse := rule == sslCipherDel
	next, last := b.head, b.tail
	if reverse {
		next, last = b.tail, b.head
	}
	var curr *sslCipherOrder
	for curr != last {
		curr = next
		if curr == nil {
			break
		}
		if reverse {
			next = curr.prev
		} else {
			next = curr.next
		}
		if !p.matches(curr.cipher) {
			continue
		}
		switch rule {
		case sslCipherAdd:
			// add the cipher if it has not been added yet
			if !curr.active {
				b.appendTail(curr)
				curr.active = true
			}
		case sslCipherOrd:
			// move the added cipher to this location
			if curr.active {
				b.appendTail(curr)
			}
		case sslCipherDel:
			// the most recently deleted ciphers get the best positions
			// for any later add
			if curr.active {
				b.appendHead(curr)
				curr.active = false
			}
		case sslCipherKill:
			if b.head == curr {
				b.head = curr.next
			} else {
				curr.prev.next = curr.next
			}
			if b.tail == curr {
				b.tail = curr.prev
			}
			curr.active = false
			if curr.next != nil {
				curr.next.prev = curr.prev
			}
			if curr.prev != nil {
				curr.prev.next = curr.next
			}
			curr.next = nil
			curr.prev = nil
		}
	}
}

// strengthSort is ssl_cipher_strength_sort: the active ciphers by
// descending strength, each strength keeping its order.
func (b *sslCipherListBuilder) strengthSort() {
	max := 0
	for curr := b.head; curr != nil; curr = curr.next {
		if curr.active && curr.cipher.bits > max {
			max = curr.cipher.bits
		}
	}
	uses := make([]int, max+1)
	for curr := b.head; curr != nil; curr = curr.next {
		if curr.active {
			uses[curr.cipher.bits]++
		}
	}
	for i := max; i >= 0; i-- {
		if uses[i] > 0 {
			b.apply(sslCipherPattern{strengthBits: i}, sslCipherOrd)
		}
	}
}

// lookup finds a cipher, by its OpenSSL or its standard name, or an
// alias, as ssl_cipher_process_rulestr searches ca_list: names are case
// sensitive.
func sslCipherLookup(name string) (c *sslOpenSSLCipher, a *sslCipherAlias, found bool) {
	for i := range sslOpenSSLCiphers {
		if sslOpenSSLCiphers[i].name == name || sslOpenSSLCiphers[i].stdname == name {
			return &sslOpenSSLCiphers[i], nil, true
		}
	}
	for i := range sslCipherAliases {
		if sslCipherAliases[i].name == name {
			return nil, &sslCipherAliases[i], true
		}
	}
	return nil, nil, false
}

func sslCipherRuleSep(ch byte) bool {
	return ch == ':' || ch == ' ' || ch == ';' || ch == ','
}

func sslCipherRuleChar(ch byte) bool {
	return ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'z' ||
		ch == '-' || ch == '_' || ch == '.' || ch == '='
}

// processRules is ssl_cipher_process_rulestr. It is false for an invalid
// command, which stops the processing, or an invalid @ command.
func (b *sslCipherListBuilder) processRules(rules string) bool {
	retval := true
	l := 0
	at := func(i int) byte {
		if i < len(rules) {
			return rules[i]
		}
		return 0
	}
	for {
		ch := at(l)
		if ch == 0 {
			break // done
		}
		rule := sslCipherAdd
		switch ch {
		case '-':
			rule = sslCipherDel
			l++
		case '+':
			rule = sslCipherOrd
			l++
		case '!':
			rule = sslCipherKill
			l++
		case '@':
			rule = sslCipherSpecial
			l++
		}
		if sslCipherRuleSep(ch) {
			l++
			continue
		}
		p := sslCipherPattern{strengthBits: -1}
		found := false
		var buf string
		for {
			start := l
			for sslCipherRuleChar(at(l)) {
				l++
			}
			if l == start {
				// neither a command, a separator nor a name:
				// SSL_R_INVALID_COMMAND
				return false
			}
			buf = rules[start:l]
			if rule == sslCipherSpecial {
				break
			}
			// a multi-part rule, such as ECDHE+AESGCM
			multi := at(l) == '+'
			if multi {
				l++
			}
			c, a, ok := sslCipherLookup(buf)
			found = ok
			if !found {
				break // ignore this rule
			}
			var mkey, auth, enc, mac, strength uint32
			if c != nil {
				mkey, auth, enc, mac, strength = c.mkey, c.auth, c.enc, c.mac, c.strength
			} else {
				mkey, auth, enc, mac, strength = a.mkey, a.auth, a.enc, a.mac, a.strength
			}
			merge := func(dst *uint32, v uint32) bool {
				if v == 0 {
					return true
				}
				if *dst != 0 {
					*dst &= v
					return *dst != 0
				}
				*dst = v
				return true
			}
			if !merge(&p.mkey, mkey) || !merge(&p.auth, auth) || !merge(&p.enc, enc) || !merge(&p.mac, mac) {
				found = false
				break
			}
			if s := strength & sslStrongMask; s != 0 {
				if p.strength&sslStrongMask != 0 {
					p.strength &= s | ^sslStrongMask
					if p.strength&sslStrongMask == 0 {
						found = false
						break
					}
				} else {
					p.strength = s
				}
			}
			if s := strength & sslDefaultMask; s != 0 {
				if p.strength&sslDefaultMask != 0 {
					p.strength &= s | ^sslDefaultMask
					if p.strength&sslDefaultMask == 0 {
						found = false
						break
					}
				} else {
					p.strength |= s
				}
			}
			if c != nil {
				// An explicit cipher: its protocol version is not part
				// of the pattern.
				p.id = c.id
			} else if a.minTLS != 0 {
				if p.minTLS != 0 && p.minTLS != a.minTLS {
					found = false
					break
				}
				p.minTLS = a.minTLS
			}
			if !multi {
				break
			}
		}
		switch {
		case rule == sslCipherSpecial:
			ok := false
			if buf == "STRENGTH" {
				b.strengthSort()
				ok = true
			} else if len(buf) == 10 && strings.HasPrefix(buf, "SECLEVEL=") {
				if n := int(buf[9]) - '0'; n >= 0 && n <= 5 {
					b.level = n
					ok = true
				}
			}
			if !ok {
				retval = false
			}
			// No multi-part rules with @: drop the rest of the rule.
			for at(l) != 0 && !sslCipherRuleSep(at(l)) {
				l++
			}
		case found:
			b.apply(p, rule)
		default:
			for at(l) != 0 && !sslCipherRuleSep(at(l)) {
				l++
			}
		}
		if at(l) == 0 {
			break // done
		}
	}
	return retval
}

// sslCipherList is ssl_create_cipher_list for the TLS 1.2 and earlier
// ciphers: the ids of the ciphers a rule string selects, in order, and the
// security level its @SECLEVEL commands set from level. ok is false when
// the string does not parse; the ciphers are then not to be used.
func sslCipherList(rule string, level int) (ids []uint16, newLevel int, ok bool) {
	// the C string ends at its first NUL
	if k := strings.IndexByte(rule, 0); k >= 0 {
		rule = rule[:k]
	}
	nodes := make([]sslCipherOrder, len(sslOpenSSLCiphers))
	b := &sslCipherListBuilder{level: level}
	for i := range nodes {
		nodes[i].cipher = &sslOpenSSLCiphers[i]
		if i > 0 {
			nodes[i].prev = &nodes[i-1]
		}
		if i+1 < len(nodes) {
			nodes[i].next = &nodes[i+1]
		}
	}
	b.head, b.tail = &nodes[0], &nodes[len(nodes)-1]
	ok = true
	rest := rule
	if strings.HasPrefix(rule, "DEFAULT") {
		ok = b.processRules(sslDefaultCipherList)
		rest = strings.TrimPrefix(rule[len("DEFAULT"):], ":")
	}
	if ok && rest != "" {
		ok = b.processRules(rest)
	}
	if !ok {
		return nil, b.level, false
	}
	ids = []uint16{}
	for curr := b.head; curr != nil; curr = curr.next {
		if curr.active {
			ids = append(ids, curr.cipher.id)
		}
	}
	return ids, b.level, true
}
