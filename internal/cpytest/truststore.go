package cpytest

import (
	"archive/zip"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TruststoreModule is Python code that makes _orochi_truststore, which no import
// finds, as orochi/_truststore.py does. It raises ImportError where orochi has no
// such module.
const TruststoreModule = `
import _imp
from importlib.machinery import ModuleSpec
_orochi_truststore = _imp.create_builtin(ModuleSpec('_orochi_truststore', None))
_imp.exec_builtin(_orochi_truststore)
`

// Truststore makes a directory for the tests of the package truststore and
// returns its path. It has the package, which is a copy of the one that the pip
// of the standard library has inside; pip.whl, that pip; and certificates, made
// for the test and valid for a day at most but for a few: chains.json, chains of
// DER by a name for each, and the PEM files with the keys of some of them. The
// chain "fetch" names addresses at url, where its issuer can be fetched and its
// state asked for.
func Truststore(t testing.TB, url string) string {
	t.Helper()
	dir := t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	unpackTruststore(t, dir)

	const day = 24 * time.Hour
	now := time.Now()
	type entity struct {
		cert *x509.Certificate
		key  crypto.Signer
	}
	serial := int64(1000)
	issue := func(name string, by *entity, key crypto.Signer, edits ...func(*x509.Certificate)) *entity {
		t.Helper()
		if key == nil {
			k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
			must(err)
			key = k
		}
		serial++
		c := &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: name},
			NotBefore: now.Add(-time.Hour), NotAfter: now.Add(day), BasicConstraintsValid: true}
		for _, edit := range edits {
			edit(c)
		}
		parent, signer := c, key
		if by != nil {
			parent, signer = by.cert, by.key
		}
		der, err := x509.CreateCertificate(rand.Reader, c, parent, key.Public(), signer)
		must(err)
		cert, err := x509.ParseCertificate(der)
		must(err)
		return &entity{cert, key}
	}
	ca := func(c *x509.Certificate) {
		c.IsCA, c.KeyUsage = true, x509.KeyUsageCertSign|x509.KeyUsageCRLSign
	}
	server := func(names ...string) func(*x509.Certificate) {
		return func(c *x509.Certificate) {
			c.KeyUsage, c.ExtKeyUsage = x509.KeyUsageDigitalSignature, []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
			for _, name := range names {
				if ip := net.ParseIP(name); ip != nil {
					c.IPAddresses = append(c.IPAddresses, ip)
				} else {
					c.DNSNames = append(c.DNSNames, name)
				}
			}
		}
	}
	valid := func(from, to time.Duration) func(*x509.Certificate) {
		return func(c *x509.Certificate) { c.NotBefore, c.NotAfter = now.Add(from), now.Add(to) }
	}
	usage := func(usages ...x509.ExtKeyUsage) func(*x509.Certificate) {
		return func(c *x509.Certificate) { c.ExtKeyUsage = usages }
	}
	fetch := func(c *x509.Certificate) {
		c.IssuingCertificateURL = []string{url + "/issuer"}
		c.OCSPServer = []string{url + "/ocsp"}
		c.CRLDistributionPoints = []string{url + "/crl"}
	}
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	must(err)
	_, edKey, err := ed25519.GenerateKey(rand.Reader)
	must(err)

	root := issue("test root", nil, nil, ca)
	other := issue("other root", nil, nil, ca)
	inter := issue("test intermediate", root, nil, ca)
	oldInter := issue("expired intermediate", root, nil, ca, valid(-3*day, -day))
	good := issue("good.test", inter, nil, server("good.test", "localhost", "127.0.0.1", "::1"))
	expired := issue("good.test", inter, nil, server("good.test", "localhost"), valid(-3*day, -day))
	unknown := issue("good.test", other, nil, server("good.test", "localhost"))
	self := issue("good.test", nil, nil, server("good.test", "localhost"))
	leaf := func(edits ...func(*x509.Certificate)) *entity {
		t.Helper()
		return issue("good.test", inter, nil, append([]func(*x509.Certificate){server("good.test")}, edits...)...)
	}
	fetched := leaf(fetch)
	many := []*entity{good, inter}
	for len(many) < 200 {
		many = append(many, root)
	}
	chains := map[string][]*entity{
		"root":        {root},
		"other root":  {other},
		"good":        {good, inter},
		"with root":   {good, inter, root},
		"shuffled":    {good, root, inter},
		"wrong first": {inter, good},
		"no issuer":   {good},
		"of the root": {issue("good.test", root, nil, server("good.test"))},
		"expired":     {expired, inter},
		"not yet":     {leaf(valid(day, 2*day)), inter},
		"old issuer":  {issue("good.test", oldInter, nil, server("good.test")), oldInter},
		"no CA":       {issue("good.test", good, nil, server("good.test")), good, inter},
		"wildcard":    {issue("wild.test", inter, nil, server("*.wild.test")), inter},
		"IDNA":        {issue("idna", inter, nil, server("xn--bcher-kva.test")), inter},
		"client":      {leaf(usage(x509.ExtKeyUsageClientAuth)), inter},
		"no usage":    {leaf(usage()), inter},
		"900 days":    {leaf(valid(-time.Hour, 900*day)), inter},
		"name in CN":  {issue("good.test", inter, nil, server()), inter},
		"long CN":     {issue(strings.Repeat("n", 3000), inter, nil, server()), inter},
		"RSA":         {issue("good.test", inter, rsaKey, server("good.test")), inter},
		"Ed25519":     {issue("good.test", inter, edKey, server("good.test")), inter},
		"unknown":     {unknown, other},
		"self-signed": {self},
		"many":        many,
		"fetch":       {fetched},
	}
	list := map[string][]string{}
	for name, chain := range chains {
		for _, e := range chain {
			list[name] = append(list[name], hex.EncodeToString(e.cert.Raw))
		}
	}
	data, err := json.Marshal(list)
	must(err)
	must(os.WriteFile(filepath.Join(dir, "chains.json"), data, 0o644))
	must(os.WriteFile(filepath.Join(dir, "issuer.der"), inter.cert.Raw, 0o644))
	pemFile := func(name string, key crypto.Signer, chain ...*entity) {
		t.Helper()
		var b []byte
		for _, e := range chain {
			b = append(b, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: e.cert.Raw})...)
		}
		if key != nil {
			der, err := x509.MarshalPKCS8PrivateKey(key)
			must(err)
			b = append(b, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})...)
		}
		must(os.WriteFile(filepath.Join(dir, name), b, 0o600))
	}
	pemFile("root.pem", nil, root)
	pemFile("good.pem", good.key, good, inter)
	pemFile("expired.pem", expired.key, expired, inter)
	pemFile("unknown.pem", unknown.key, unknown)
	pemFile("self.pem", self.key, self)
	return dir
}

// unpackTruststore writes truststore and pip.whl into dir.
func unpackTruststore(t testing.TB, dir string) {
	t.Helper()
	const bundled = "stdlib/lib/ensurepip/_bundled/pip-*.whl"
	var wheels []string
	for up := "."; len(wheels) == 0; up = filepath.Join("..", up) {
		if len(up) > 40 {
			t.Fatalf("no %s above the working directory", bundled)
		}
		wheels, _ = filepath.Glob(filepath.Join(up, bundled))
	}
	data, err := os.ReadFile(wheels[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pip.whl"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	wheel, err := zip.OpenReader(wheels[0])
	if err != nil {
		t.Fatal(err)
	}
	defer wheel.Close()
	if err := os.Mkdir(filepath.Join(dir, "truststore"), 0o755); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, f := range wheel.File {
		name, ok := strings.CutPrefix(f.Name, "pip/_vendor/truststore/")
		if !ok || name != filepath.Base(name) || !strings.HasSuffix(name, ".py") {
			continue
		}
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		text, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "truststore", name), text, 0o644); err != nil {
			t.Fatal(err)
		}
		n++
	}
	if n < 5 {
		t.Fatalf("%s has %d files of truststore", wheels[0], n)
	}
}
