//go:build !orochi_nossl

package vm

import (
	"bytes"
	"encoding/asn1"
	"encoding/hex"
	"encoding/pem"
	"testing"
)

// Keys made by OpenSSL 3 (openssl pkcs8 -topk8 -v2 aes-256-cbc -v2prf
// hmacWithSHA256 -iter 1000, and -v2 aes-128-cbc -v2prf hmacWithSHA1
// -iter 999) from the P-256 key whose PKCS#8 DER is sslPBES2PlainHex, with
// the password "orochi-test".
const sslPBES2AES256 = `-----BEGIN ENCRYPTED PRIVATE KEY-----
MIH0MF8GCSqGSIb3DQEFDTBSMDEGCSqGSIb3DQEFDDAkBBBImItvKxSN+EXUtzg2
TmuyAgID6DAMBggqhkiG9w0CCQUAMB0GCWCGSAFlAwQBKgQQ1iYuCiBWioSydQbP
Y/U51QSBkLUJFhFPt3SOuUa/u9aqv11xHHEPiRqAHt70gDSQqhexwQhis56ciBe7
QEaQPbBGx/I/aOVpL+bBdJYR5FTnMqqQXN2eV7fppLeZjlcqqpjr3D06nuvBAMLe
ciqLMGBRLZrNHArA+PuoRynGh3II4RNduCwxgxp9TWnsd2p0sHpJv5O/lg81NDNV
on73tQzERg==
-----END ENCRYPTED PRIVATE KEY-----
`

const sslPBES2AES128 = `-----BEGIN ENCRYPTED PRIVATE KEY-----
MIHmMFEGCSqGSIb3DQEFDTBEMCMGCSqGSIb3DQEFDDAWBBCxCkNr7lpufV5bXeWc
P8csAgID5zAdBglghkgBZQMEAQIEECmCm1hTEnljyNwNw2lhj3AEgZBQxD32qI+M
b61cOs0TtV9GAvqfC9Oyj1lVgwpl2qgZY/UXxIOJsYUSvJyybmWPFVv9A1znxRz/
JpeDVWKdHOmTktgnaWIIyvRXCDIFJx0jz4dhY2U/h5GahsxOW43vyuI+7z4eumAR
pNRhhuskWC8u1hCHPAcYYDVYxtVMPmijxa4Pcz/7tgUMaOcSJoINQXw=
-----END ENCRYPTED PRIVATE KEY-----
`

const sslPBES2PlainHex = "308187020100301306072a8648ce3d020106082a8648ce3d030107046d306b02010104201322159b773475e246b2dfc48eefbec05e2653e190505252cf3680de18bc3382a14403420004f2aeeabf9ba04b583b9925889290501e052b3968693e3f72c28128517fbd9914807181c796b707c8938fc7c05be7ab077a3852b0c38ed01e79bdbab7b68ab68f"

func TestSSLDecryptPBES2SameAsOpenSSL(t *testing.T) {
	want, _ := hex.DecodeString(sslPBES2PlainHex)
	for _, text := range []string{sslPBES2AES256, sslPBES2AES128} {
		block, _ := pem.Decode([]byte(text))
		out, typ, err := sslDecryptEncryptedPrivateKey(block, []byte("orochi-test"))
		if err != nil {
			t.Fatalf("decrypt: %v", err)
		}
		got, _ := pem.Decode(out)
		if typ != "PRIVATE KEY" || got == nil || !bytes.Equal(got.Bytes, want) {
			t.Fatalf("decrypted key differs: type %q", typ)
		}
		if _, _, err := sslDecryptEncryptedPrivateKey(block, []byte("wrong")); err == nil {
			t.Fatal("a wrong password decrypted the key")
		}
	}
}

// A PBES2 key derivation function without its parameters is refused, not a
// panic.
func TestSSLDecryptPBES2MissingKDFParams(t *testing.T) {
	type alg struct{ OID asn1.ObjectIdentifier }
	type enc struct {
		OID asn1.ObjectIdentifier
		IV  []byte
	}
	der, err := asn1.Marshal(struct {
		KDF alg
		Enc enc
	}{
		alg{asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 5, 12}},
		enc{asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 42}, make([]byte, 16)},
	})
	if err != nil {
		t.Fatal(err)
	}
	node, rest, err := sslParseDER(der)
	if err != nil || len(rest) != 0 {
		t.Fatalf("parse: %v", err)
	}
	if _, err := sslDecryptPBES2(node, make([]byte, 16), []byte("pw")); err == nil {
		t.Fatal("PBES2 parameters without PBKDF2 parameters were accepted")
	}
}
