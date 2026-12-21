//go:build !orochi_nossl

// The cipher names below are those of OpenSSL 3.6.4 (libcrypto).
// Copyright The OpenSSL Project Authors.
// Licensed under the Apache License 2.0; its text is in section 3.9 of
// THIRD_PARTY_NOTICES.md.

// The cipher names that PEM_get_EVP_CIPHER_INFO (crypto/pem/pem_lib.c)
// accepts in a DEK-Info header: those EVP_get_cipherbyname
// (crypto/evp/names.c) finds in libcrypto 3.6.4 as OpenSSL's default
// configuration builds it, with the IV length (EVP_CIPHER_get_iv_length)
// of the cipher it returns. EVP_get_cipherbyname looks the name up among
// the short and long names and aliases of the ciphers built into libcrypto
// (OBJ_NAME_get), then among the other names the namemap gives the same
// algorithm (the names of the default provider's ciphers and the OIDs),
// ignoring the case of ASCII letters; the table lists every name that
// libcrypto 3.6.4 resolves to a cipher there.

package vm

import (
	"runtime"
	"strings"

	"golang.org/x/sys/cpu"
)

// sslEVPCipherNames are the names, by IV length.
var sslEVPCipherNames = map[int]string{
	0: "0.3.4401.5.3.1.9.1 0.3.4401.5.3.1.9.21 0.3.4401.5.3.1.9.41 " +
		"1.2.156.10197.1.104.1 1.2.410.200004.1.3 " +
		"1.2.410.200046.1.1.1 1.2.410.200046.1.1.11 " +
		"1.2.410.200046.1.1.6 1.2.840.113549.1.9.16.3.6 " +
		"1.2.840.113549.3.4 1.3.14.3.2.17 1.3.14.3.2.6 " +
		"2.16.840.1.101.3.4.1.1 2.16.840.1.101.3.4.1.21 " +
		"2.16.840.1.101.3.4.1.41 aes-128-ecb aes-192-ecb aes-256-ecb " +
		"aria-128-ecb aria-192-ecb aria-256-ecb bf-ecb " +
		"camellia-128-ecb camellia-192-ecb camellia-256-ecb cast5-ecb " +
		"des-ecb des-ede des-ede-ecb des-ede3 des-ede3-ecb des3-wrap " +
		"id-smime-alg-cms3deswrap idea-ecb rc2-ecb rc4 rc4-40 " +
		"rc4-hmac-md5 seed-ecb sm4-ecb",
	4: "2.16.840.1.101.3.4.1.28 2.16.840.1.101.3.4.1.48 " +
		"2.16.840.1.101.3.4.1.8 aes-128-wrap-pad aes-192-wrap-pad " +
		"aes-256-wrap-pad aes128-wrap-pad aes192-wrap-pad " +
		"aes256-wrap-pad id-aes128-wrap-pad id-aes192-wrap-pad " +
		"id-aes256-wrap-pad",
	8: "1.2.840.113533.7.66.10 1.2.840.113549.3.2 1.2.840.113549.3.7 " +
		"1.3.14.3.2.7 1.3.14.3.2.8 1.3.14.3.2.9 " +
		"1.3.6.1.4.1.188.7.1.1.2 1.3.6.1.4.1.3029.1.2 " +
		"2.16.840.1.101.3.4.1.25 2.16.840.1.101.3.4.1.45 " +
		"2.16.840.1.101.3.4.1.5 aes-128-wrap aes-192-wrap " +
		"aes-256-wrap aes128-wrap aes192-wrap aes256-wrap bf bf-cbc " +
		"bf-cfb bf-ofb blowfish cast cast-cbc cast5-cbc cast5-cfb " +
		"cast5-ofb des des-cbc des-cfb des-cfb1 des-cfb8 des-ede-cbc " +
		"des-ede-cfb des-ede-ofb des-ede3-cbc des-ede3-cfb " +
		"des-ede3-cfb1 des-ede3-cfb8 des-ede3-ofb des-ofb des3 desx " +
		"desx-cbc id-aes128-wrap id-aes192-wrap id-aes256-wrap idea " +
		"idea-cbc idea-cfb idea-ofb rc2 rc2-128 rc2-40 rc2-40-cbc " +
		"rc2-64 rc2-64-cbc rc2-cbc rc2-cfb rc2-ofb",
	12: "1.2.410.200046.1.1.34 1.2.410.200046.1.1.35 " +
		"1.2.410.200046.1.1.36 1.2.410.200046.1.1.37 " +
		"1.2.410.200046.1.1.38 1.2.410.200046.1.1.39 " +
		"2.16.840.1.101.3.4.1.26 2.16.840.1.101.3.4.1.27 " +
		"2.16.840.1.101.3.4.1.46 2.16.840.1.101.3.4.1.47 " +
		"2.16.840.1.101.3.4.1.6 2.16.840.1.101.3.4.1.7 aes-128-ccm " +
		"aes-128-gcm aes-128-ocb aes-192-ccm aes-192-gcm aes-192-ocb " +
		"aes-256-ccm aes-256-gcm aes-256-ocb aria-128-ccm " +
		"aria-128-gcm aria-192-ccm aria-192-gcm aria-256-ccm " +
		"aria-256-gcm chacha20-poly1305 id-aes128-ccm id-aes128-gcm " +
		"id-aes192-ccm id-aes192-gcm id-aes256-ccm id-aes256-gcm",
	16: "0.3.4401.5.3.1.9.23 0.3.4401.5.3.1.9.24 0.3.4401.5.3.1.9.29 " +
		"0.3.4401.5.3.1.9.3 0.3.4401.5.3.1.9.4 0.3.4401.5.3.1.9.43 " +
		"0.3.4401.5.3.1.9.44 0.3.4401.5.3.1.9.49 0.3.4401.5.3.1.9.9 " +
		"1.2.156.10197.1.104.2 1.2.156.10197.1.104.3 " +
		"1.2.156.10197.1.104.4 1.2.156.10197.1.104.7 " +
		"1.2.392.200011.61.1.1.1.2 1.2.392.200011.61.1.1.1.3 " +
		"1.2.392.200011.61.1.1.1.4 1.2.410.200004.1.4 " +
		"1.2.410.200004.1.5 1.2.410.200004.1.6 1.2.410.200046.1.1.10 " +
		"1.2.410.200046.1.1.12 1.2.410.200046.1.1.13 " +
		"1.2.410.200046.1.1.14 1.2.410.200046.1.1.15 " +
		"1.2.410.200046.1.1.2 1.2.410.200046.1.1.3 " +
		"1.2.410.200046.1.1.4 1.2.410.200046.1.1.5 " +
		"1.2.410.200046.1.1.7 1.2.410.200046.1.1.8 " +
		"1.2.410.200046.1.1.9 1.3.111.2.1619.0.1.1 " +
		"1.3.111.2.1619.0.1.2 2.16.840.1.101.3.4.1.2 " +
		"2.16.840.1.101.3.4.1.22 2.16.840.1.101.3.4.1.23 " +
		"2.16.840.1.101.3.4.1.24 2.16.840.1.101.3.4.1.3 " +
		"2.16.840.1.101.3.4.1.4 2.16.840.1.101.3.4.1.42 " +
		"2.16.840.1.101.3.4.1.43 2.16.840.1.101.3.4.1.44 aes-128-cbc " +
		"aes-128-cfb aes-128-cfb1 aes-128-cfb8 aes-128-ctr " +
		"aes-128-ofb aes-128-xts aes-192-cbc aes-192-cfb aes-192-cfb1 " +
		"aes-192-cfb8 aes-192-ctr aes-192-ofb aes-256-cbc aes-256-cfb " +
		"aes-256-cfb1 aes-256-cfb8 aes-256-ctr aes-256-ofb " +
		"aes-256-xts aes128 aes192 aes256 aria-128-cbc aria-128-cfb " +
		"aria-128-cfb1 aria-128-cfb8 aria-128-ctr aria-128-ofb " +
		"aria-192-cbc aria-192-cfb aria-192-cfb1 aria-192-cfb8 " +
		"aria-192-ctr aria-192-ofb aria-256-cbc aria-256-cfb " +
		"aria-256-cfb1 aria-256-cfb8 aria-256-ctr aria-256-ofb " +
		"aria128 aria192 aria256 camellia-128-cbc camellia-128-cfb " +
		"camellia-128-cfb1 camellia-128-cfb8 camellia-128-ctr " +
		"camellia-128-ofb camellia-192-cbc camellia-192-cfb " +
		"camellia-192-cfb1 camellia-192-cfb8 camellia-192-ctr " +
		"camellia-192-ofb camellia-256-cbc camellia-256-cfb " +
		"camellia-256-cfb1 camellia-256-cfb8 camellia-256-ctr " +
		"camellia-256-ofb camellia128 camellia192 camellia256 " +
		"chacha20 seed seed-cbc seed-cfb seed-ofb sm4 sm4-cbc sm4-cfb " +
		"sm4-cfb128 sm4-ctr sm4-ofb sm4-ofb128",
}

// sslEVPCipherIVLengths maps each name to its IV length. On x86-64 with
// AES-NI, libcrypto also has the AES-CBC-HMAC-SHA1 and AES-CBC-HMAC-SHA256
// ciphers (EVP_aes_128_cbc_hmac_sha1 and the others return NULL elsewhere,
// and openssl_add_all_ciphers_int adds nothing for them).
var sslEVPCipherIVLengths = func() map[string]int {
	m := map[string]int{}
	for iv, names := range sslEVPCipherNames {
		for _, n := range strings.Fields(names) {
			m[n] = iv
		}
	}
	if runtime.GOARCH == "amd64" && cpu.X86.HasAES {
		for _, n := range []string{"aes-128-cbc-hmac-sha1", "aes-256-cbc-hmac-sha1", "aes-128-cbc-hmac-sha256", "aes-256-cbc-hmac-sha256"} {
			m[n] = 16
		}
	}
	return m
}()

// sslEVPGetCipherIVLength is EVP_get_cipherbyname followed by
// EVP_CIPHER_get_iv_length: ok is false where no cipher has the name.
func sslEVPGetCipherIVLength(name []byte) (int, bool) {
	lower := make([]byte, len(name))
	for i, c := range name {
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		lower[i] = c
	}
	iv, ok := sslEVPCipherIVLengths[string(lower)]
	return iv, ok
}
