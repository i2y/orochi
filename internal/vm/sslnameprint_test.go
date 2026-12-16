//go:build !orochi_nossl

package vm

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// sslNameTestATV is an attribute of a name whose value has the universal tag
// and the content.
func sslNameTestATV(oid asn1.ObjectIdentifier, tag int, content string) pkix.AttributeTypeAndValue {
	return pkix.AttributeTypeAndValue{Type: oid, Value: asn1.RawValue{
		Tag: tag, IsCompound: tag == asn1.TagSequence, Bytes: []byte(content)}}
}

// sslNameTestRawName is the DER of a name of these RDNs.
func sslNameTestRawName(t *testing.T, rdns ...[]pkix.AttributeTypeAndValue) []byte {
	t.Helper()
	seq := pkix.RDNSequence{}
	for _, r := range rdns {
		seq = append(seq, r)
	}
	der, err := asn1.Marshal(seq)
	if err != nil {
		t.Fatal(err)
	}
	return der
}

// sslNameTestIssued is a certificate made by sslNameTestIssue, with its template
// and key.
type sslNameTestIssued struct {
	tmpl *x509.Certificate
	key  *ecdsa.PrivateKey
	der  []byte
}

// sslNameTestIssue makes a certificate with the subject for a new key, signed
// by the issuer (by itself for a nil issuer). Go does not parse it, so its
// names may hold values that only OpenSSL decodes.
func sslNameTestIssue(t *testing.T, subject []byte, ca bool, issuer *sslNameTestIssued) *sslNameTestIssued {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, big.NewInt(1<<62))
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial.Add(serial, big.NewInt(1)),
		RawSubject:   subject,
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if ca {
		tmpl.IsCA = true
		tmpl.BasicConstraintsValid = true
		tmpl.KeyUsage = x509.KeyUsageCertSign
		tmpl.ExtKeyUsage = nil
	}
	parent, signer := tmpl, key
	if issuer != nil {
		parent, signer = issuer.tmpl, issuer.key
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent, &key.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	return &sslNameTestIssued{tmpl: tmpl, key: key, der: der}
}

// sslNameTestWritePEM writes the certificates, and the key if not nil, to a
// new file in dir.
func sslNameTestWritePEM(t *testing.T, dir, name string, key *ecdsa.PrivateKey, certs ...*sslNameTestIssued) string {
	t.Helper()
	var data []byte
	for _, c := range certs {
		data = append(data, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.der})...)
	}
	if key != nil {
		k, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			t.Fatal(err)
		}
		data = append(data, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: k})...)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// sslNameTestCerts writes a server's certificate and key, and a CA file
// with the intermediate that issued it and the root that issued the
// intermediate. The server's subject has the characters RFC 2253 escapes
// and strings of each type Go parses; the root's has values only OpenSSL
// decodes. A second server's subject is empty.
func sslNameTestCerts(t *testing.T) (cafile, leaf, empty string) {
	t.Helper()
	oid := func(arcs ...int) asn1.ObjectIdentifier { return arcs }
	var (
		cn, c, o, ou     = oid(2, 5, 4, 3), oid(2, 5, 4, 6), oid(2, 5, 4, 10), oid(2, 5, 4, 11)
		l, st, street    = oid(2, 5, 4, 7), oid(2, 5, 4, 8), oid(2, 5, 4, 9)
		serial, title    = oid(2, 5, 4, 5), oid(2, 5, 4, 12)
		gn, sn, pseudo   = oid(2, 5, 4, 42), oid(2, 5, 4, 4), oid(2, 5, 4, 65)
		email            = oid(1, 2, 840, 113549, 1, 9, 1)
		dc, uid          = oid(0, 9, 2342, 19200300, 100, 1, 25), oid(0, 9, 2342, 19200300, 100, 1, 1)
		unknown, longOID = oid(1, 2, 3, 4, 5), oid(1, 2, 3, 1234567, 2345678, 3456789, 4567890,
			5678901, 6789012, 7890123, 8901234, 9012345, 1234567, 2345678)
	)
	one := func(oid asn1.ObjectIdentifier, tag int, s string) []pkix.AttributeTypeAndValue {
		return []pkix.AttributeTypeAndValue{sslNameTestATV(oid, tag, s)}
	}
	root := sslNameTestIssue(t, sslNameTestRawName(t,
		one(cn, 28, "\x00\x01\xd1\x1e\x00\x00\x00a"),
		one(o, asn1.TagPrintableString, `q"<`),
		one(ou, asn1.TagSequence, "\x02\x01\x01"),
		one(l, asn1.TagBitString, "\x07\x80"),
		one(longOID, asn1.TagUTF8String, "v"),
		one(st, 7, "od"),
		one(serial, asn1.TagNumericString, "12 3"),
		one(title, asn1.TagBMPString, "\x00 \x00#"),
	), true, nil)
	mid := sslNameTestIssue(t, sslNameTestRawName(t, one(cn, asn1.TagPrintableString, "mid")), true, root)
	server := sslNameTestIssue(t, sslNameTestRawName(t,
		one(c, asn1.TagPrintableString, "XY"),
		[]pkix.AttributeTypeAndValue{sslNameTestATV(ou, asn1.TagUTF8String, "Multi"),
			sslNameTestATV(o, asn1.TagUTF8String, `Py, "Test"`)},
		one(cn, asn1.TagUTF8String, "host,name"),
		one(email, asn1.TagIA5String, "a@b.example"),
		one(serial, asn1.TagPrintableString, "42"),
		one(l, asn1.TagUTF8String, ` #lead<>;+\=trail `),
		one(st, asn1.TagUTF8String, "#x"),
		one(street, asn1.TagUTF8String, "#"),
		one(title, asn1.TagUTF8String, " "),
		one(gn, asn1.TagUTF8String, "a\x00\x01b\x7f"),
		one(sn, asn1.TagUTF8String, "café"),
		one(pseudo, asn1.TagT61String, "caf\xe9"),
		one(dc, asn1.TagBMPString, "\x30\x42"),
		one(unknown, asn1.TagUTF8String, "abc"),
		one(uid, asn1.TagIA5String, `(*)\`),
	), false, mid)
	bare := sslNameTestIssue(t, sslNameTestRawName(t), false, nil)
	dir := t.TempDir()
	return sslNameTestWritePEM(t, dir, "ca.pem", nil, mid, root),
		sslNameTestWritePEM(t, dir, "server.pem", server.key, server),
		sslNameTestWritePEM(t, dir, "empty.pem", bare.key, bare)
}

// sslNameTestSource is src after a prelude with handshake(cc, certfile),
// which runs a handshake of a client of cc with a server of the
// certificate and key in certfile and returns the client's _ssl object,
// and cc, a client that verifies with the CA file of sslNameTestCerts.
// LEAF and EMPTY in src name the server files of sslNameTestCerts.
func sslNameTestSource(t *testing.T, src string) string {
	cafile, leaf, empty := sslNameTestCerts(t)
	return strings.NewReplacer("CAFILE", cafile, "LEAF", leaf, "EMPTY", empty).Replace(`import ssl
def handshake(cc, certfile):
    sc = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    sc.load_cert_chain(certfile)
    ci, co, si, so = ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO(), ssl.MemoryBIO()
    c = cc.wrap_bio(ci, co, server_hostname='localhost')
    s = sc.wrap_bio(si, so, server_side=True)
    for i in range(4):
        for o, outp, other in ((c, co, si), (s, so, ci)):
            try:
                o.do_handshake()
            except ssl.SSLWantReadError:
                pass
            if outp.pending:
                other.write(outp.read())
    print('handshake', c.version() is not None)
    return c._sslobj
cc = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
cc.check_hostname = False
cc.load_verify_locations('CAFILE')
` + src)
}

// The repr of a Certificate prints its subject as X509_NAME_print_ex with
// XN_FLAG_RFC2253 does, from the name as d2i_X509_NAME decodes it, for a
// peer's certificate and for one from the verify store; an empty subject
// raises SSLError.
func TestSSLCertificateReprSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslNameTestSource(t, `
def show(label, certs):
    for x in certs:
        try:
            print(label, repr(x))
        except ssl.SSLError as e:
            print(label, type(e).__name__, e.args, e.library, e.reason)
c = handshake(cc, 'LEAF')
show('unverified', c.get_unverified_chain())
show('verified', c.get_verified_chain())
cc.verify_mode = ssl.CERT_NONE
show('empty', handshake(cc, 'EMPTY').get_unverified_chain())
`))
}

// The hash of a Certificate is X509_subject_name_hash, the first four
// bytes of the SHA-1 of its subject's canonical encoding.
func TestSSLCertificateHashSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, sslNameTestSource(t, `
c = handshake(cc, 'LEAF')
print([hash(x) for x in c.get_verified_chain()])
cc.verify_mode = ssl.CERT_NONE
print([hash(x) for x in handshake(cc, 'EMPTY').get_unverified_chain()])
`))
}
