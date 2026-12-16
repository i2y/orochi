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
	"testing"
	"time"
)

// sslTestNode is a generated certificate and its key.
type sslTestNode struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	x    *sslX509
}

var sslTestSerial int64

func sslTestCert(t *testing.T, cn string, parent *sslTestNode, edit func(*x509.Certificate)) *sslTestNode {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	sslTestSerial++
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(sslTestSerial),
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{cn},
	}
	if parent == nil || edit != nil {
		// CA defaults; edit may turn them off.
		tmpl.IsCA = parent == nil
	}
	if tmpl.IsCA {
		tmpl.BasicConstraintsValid = true
		tmpl.KeyUsage = x509.KeyUsageCertSign | x509.KeyUsageCRLSign
		tmpl.ExtKeyUsage = nil
		tmpl.DNSNames = nil
	}
	if edit != nil {
		edit(tmpl)
	}
	issuer, signer := tmpl, key
	if parent != nil {
		issuer, signer = parent.cert, parent.key
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, issuer, &key.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	x := sslX509FromGo(c)
	if x == nil {
		t.Fatal("sslX509FromGo failed")
	}
	return &sslTestNode{cert: c, key: key, x: x}
}

func sslTestCA(t *testing.T, cn string, parent *sslTestNode, edit func(*x509.Certificate)) *sslTestNode {
	return sslTestCert(t, cn, parent, func(c *x509.Certificate) {
		c.IsCA = true
		c.BasicConstraintsValid = true
		c.KeyUsage = x509.KeyUsageCertSign | x509.KeyUsageCRLSign
		c.ExtKeyUsage = nil
		c.DNSNames = nil
		if edit != nil {
			edit(c)
		}
	})
}

func sslTestStore(t *testing.T, trusted ...*sslTestNode) *sslX509Store {
	t.Helper()
	st := newSSLX509Store()
	var data []byte
	for _, n := range trusted {
		data = append(data, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: n.cert.Raw})...)
	}
	if len(data) > 0 {
		if e := st.addCACertsLocked(data, true); e != nil {
			t.Fatalf("addCACertsLocked: %v", e.msg)
		}
	}
	return st
}

// TestSSLVerifyPeerChain runs X509_verify_cert on generated chains and
// checks the error OpenSSL 3.6.4 reports for each.
func TestSSLVerifyPeerChain(t *testing.T) {
	root := sslTestCA(t, "Root", nil, nil)
	inter := sslTestCA(t, "Inter", root, nil)
	leaf := sslTestCert(t, "leaf.example", inter, nil)
	other := sslTestCA(t, "Other", nil, nil)
	expired := sslTestCert(t, "leaf.example", inter, func(c *x509.Certificate) {
		c.NotBefore = time.Now().Add(-48 * time.Hour)
		c.NotAfter = time.Now().Add(-24 * time.Hour)
	})
	pl0 := sslTestCA(t, "PathLen0", root, func(c *x509.Certificate) { c.MaxPathLenZero = true })
	under := sslTestCA(t, "Under PathLen0", pl0, nil)
	deep := sslTestCert(t, "leaf.example", under, nil)
	pol := sslTestCert(t, "leaf.example", inter, func(c *x509.Certificate) {
		c.PolicyIdentifiers = []asn1.ObjectIdentifier{{1, 3, 6, 1, 4, 1, 99999, 1}}
	})

	type tc struct {
		name  string
		store []*sslTestNode
		peer  []*sslTestNode
		flags uint64
		host  string
		code  int
		depth int
	}
	cases := []tc{
		{"ok", []*sslTestNode{root}, []*sslTestNode{leaf, inter}, 0, "leaf.example", X509_V_OK, 3},
		{"no-intermediate", []*sslTestNode{root}, []*sslTestNode{leaf}, 0, "", X509_V_ERR_UNABLE_TO_GET_ISSUER_CERT_LOCALLY, 1},
		{"partial-chain", []*sslTestNode{inter}, []*sslTestNode{leaf}, X509_V_FLAG_PARTIAL_CHAIN, "", X509_V_OK, 2},
		{"untrusted", []*sslTestNode{other}, []*sslTestNode{leaf, inter}, 0, "", X509_V_ERR_UNABLE_TO_GET_ISSUER_CERT_LOCALLY, 2},
		{"expired", []*sslTestNode{root}, []*sslTestNode{expired, inter}, 0, "", X509_V_ERR_CERT_HAS_EXPIRED, 3},
		{"pathlen", []*sslTestNode{root}, []*sslTestNode{deep, under, pl0}, 0, "", X509_V_ERR_PATH_LENGTH_EXCEEDED, 4},
		{"hostname", []*sslTestNode{root}, []*sslTestNode{leaf, inter}, 0, "other.example", X509_V_ERR_HOSTNAME_MISMATCH, 3},
		{"self-signed", nil, []*sslTestNode{root}, 0, "", X509_V_ERR_DEPTH_ZERO_SELF_SIGNED_CERT, 1},
		// With no user policies, a required explicit policy always fails.
		{"explicit-policy", []*sslTestNode{root}, []*sslTestNode{pol, inter}, X509_V_FLAG_POLICY_CHECK | X509_V_FLAG_EXPLICIT_POLICY, "", X509_V_ERR_NO_EXPLICIT_POLICY, 3},
		{"policy-check", []*sslTestNode{root}, []*sslTestNode{pol, inter}, X509_V_FLAG_POLICY_CHECK, "", X509_V_OK, 3},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st := sslTestStore(t, c.store...)
			peer := make([]*sslX509, len(c.peer))
			for i, n := range c.peer {
				peer[i] = n.x
			}
			res := sslVerifyPeerChain(st, peer, sslNewVerifyParam(c.flags, false, 2, 0, c.host, nil))
			if res.code != c.code || res.ok != (c.code == X509_V_OK) {
				t.Fatalf("code %d (%s), ok %v; want %d (%s)", res.code, X509_verify_cert_error_string(res.code), res.ok, c.code, X509_verify_cert_error_string(c.code))
			}
			if len(res.chain) != c.depth {
				t.Fatalf("chain length %d, want %d", len(res.chain), c.depth)
			}
		})
	}
}

// TestSSLVerifyCRL checks CRL lookup in the store with
// X509_V_FLAG_CRL_CHECK: a missing CRL, a CRL that revokes the leaf and
// one that does not.
func TestSSLVerifyCRL(t *testing.T) {
	root := sslTestCA(t, "Root", nil, nil)
	inter := sslTestCA(t, "Inter", root, nil)
	leaf := sslTestCert(t, "leaf.example", inter, nil)
	mkCRL := func(revoked ...*sslTestNode) []byte {
		var entries []x509.RevocationListEntry
		for _, r := range revoked {
			entries = append(entries, x509.RevocationListEntry{SerialNumber: r.cert.SerialNumber, RevocationTime: time.Now().Add(-time.Minute)})
		}
		sslTestSerial++
		der, err := x509.CreateRevocationList(rand.Reader, &x509.RevocationList{
			Number: big.NewInt(sslTestSerial), ThisUpdate: time.Now().Add(-time.Hour), NextUpdate: time.Now().Add(time.Hour),
			RevokedCertificateEntries: entries,
		}, inter.cert, inter.key)
		if err != nil {
			t.Fatal(err)
		}
		return pem.EncodeToMemory(&pem.Block{Type: "X509 CRL", Bytes: der})
	}
	for _, c := range []struct {
		name string
		crl  []byte
		code int
	}{
		{"no-crl", nil, X509_V_ERR_UNABLE_TO_GET_CRL},
		{"revoked", mkCRL(leaf), X509_V_ERR_CERT_REVOKED},
		{"not-revoked", mkCRL(), X509_V_OK},
	} {
		t.Run(c.name, func(t *testing.T) {
			st := sslTestStore(t, root)
			if c.crl != nil {
				// cadata only reads certificates; CRLs come from a file
				// (X509_load_cert_crl_file).
				file := filepath.Join(t.TempDir(), "crl.pem")
				if err := os.WriteFile(file, c.crl, 0o600); err != nil {
					t.Fatal(err)
				}
				if n, err := st.loadCertCRLFileLocked(file); n != 1 || err != nil {
					t.Fatalf("loading the CRL: %d, %v", n, err)
				}
			}
			res := sslVerifyPeerChain(st, []*sslX509{leaf.x, inter.x}, sslNewVerifyParam(X509_V_FLAG_CRL_CHECK, false, 2, 0, "", nil))
			if res.code != c.code {
				t.Fatalf("code %d (%s), want %d", res.code, X509_verify_cert_error_string(res.code), c.code)
			}
		})
	}
}

// TestSSLStoreDuplicates checks that X509_STORE_add_cert keeps one object
// for a certificate added twice.
func TestSSLStoreDuplicates(t *testing.T) {
	root := sslTestCA(t, "Root", nil, nil)
	other := sslTestCA(t, "Other", nil, nil)
	st := sslTestStore(t, root, other, root)
	if n := len(st.objectsLocked()); n != 2 {
		t.Fatalf("%d objects, want 2", n)
	}
}

// TestSSLX509CmpTime checks X509_cmp_time on well-formed times and on the
// forms its format check refuses.
func TestSSLX509CmpTime(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC).Unix()
	utc := func(s string) sslASN1Time { return sslASN1Time{typ: vASN1UTCTime, data: []byte(s)} }
	gen := func(s string) sslASN1Time { return sslASN1Time{typ: vASN1GeneralizedTim, data: []byte(s)} }
	for _, c := range []struct {
		t    sslASN1Time
		want int
	}{
		{utc("260601115959Z"), -1},
		{utc("260601120001Z"), 1},
		{utc("260601120000Z"), -1}, // equal counts as before
		{gen("20260601120001Z"), 1},
		{gen("20260601115959Z"), -1},
		{utc("2606011200Z"), 0},       // no seconds
		{utc("260601120000+0000"), 0}, // offsets are refused
		{gen("20260601120000.5Z"), 0}, // fractions are refused
		{utc("261301120000Z"), 0},     // month 13
	} {
		if got := sslX509CmpTime(c.t, &now); got != c.want {
			t.Errorf("X509_cmp_time(%q) = %d, want %d", c.t.data, got, c.want)
		}
	}
}

// TestSSLCipherRuleSecLevel checks the @SECLEVEL handling of
// ssl_cipher_process_rulestr.
func TestSSLCipherRuleSecLevel(t *testing.T) {
	for _, c := range []struct {
		rule  string
		level int
		ok    bool
	}{
		{"DEFAULT", 2, true},
		{"@SECLEVEL=1", 1, true},
		{"DEFAULT:@SECLEVEL=0", 0, true},
		{"DEFAULT@SECLEVEL=3", 3, true},
		{"@SECLEVEL=6", 2, false},
		{"@SECLEVEL=10", 2, false},
		{"@SECLEVEL=1:@SECLEVEL=x", 1, false},
		{"@STRENGTH", 2, true},
		{"", 2, true},
	} {
		level, ok := sslCipherRuleSecLevel(c.rule, 2)
		if level != c.level || ok != c.ok {
			t.Errorf("%q: level %d ok %v, want %d %v", c.rule, level, ok, c.level, c.ok)
		}
	}
}
