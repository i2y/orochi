//go:build !orochi_nossl

package vm

import (
	"bytes"
	"encoding/hex"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The tests in this file give the decoders, loaders and verifier inputs
// on which OpenSSL 3.6.4 decides as each case says. A chain's verdict is
// the error and depth of `openssl verify -verify_name ssl_server
// -auth_level 2 -CAfile ca.pem -untrusted chain.pem [-CRLfile crl.pem]
// leaf.pem`, with -crl_check or -policy_check where the flags say so; a
// loader's verdict is what load_verify_locations of CPython 3.14 over
// libcrypto 3.6.4 does with the CA file or cadata. The certificates are
// ECDSA P-256 ones valid from 2020 to 2120, under "Test Root" (root).

// sslOSSLTestDER is the DER of the PEM block s.
func sslOSSLTestDER(t *testing.T, s string) []byte {
	t.Helper()
	b, _ := pem.Decode([]byte(s))
	if b == nil {
		t.Fatal("no PEM block")
	}
	return b.Bytes
}

// sslOSSLTestHex decodes hex, with spaces between the octets allowed.
func sslOSSLTestHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(strings.ReplaceAll(s, " ", ""))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// sslOSSLTestPEM is a PEM block of the type with the headers (lines
// "Name: value") and the data.
func sslOSSLTestPEM(typ, headers string, data []byte) []byte {
	var b bytes.Buffer
	b.WriteString("-----BEGIN " + typ + "-----\n")
	if headers != "" {
		b.WriteString(headers + "\n\n")
	}
	body := pem.EncodeToMemory(&pem.Block{Type: "X", Bytes: data})
	body = body[bytes.IndexByte(body, '\n')+1:]
	body = body[:bytes.LastIndex(body[:len(body)-1], []byte("\n"))+1]
	b.Write(body)
	b.WriteString("-----END " + typ + "-----\n")
	return b.Bytes()
}

// sslOSSLTestLoadFile is load_verify_locations(cafile) of data: the
// number of objects the store gained and the error.
func sslOSSLTestLoadFile(t *testing.T, st *sslX509Store, data []byte) (int, error) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(f, data, 0o644); err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	before := len(st.objs)
	_, err := st.loadCertCRLFileLocked(f)
	return len(st.objs) - before, err
}

// sslOSSLTestLoadData is load_verify_locations(cadata) of data, PEM or
// DER: the number of objects the store gained and the error.
func sslOSSLTestLoadData(st *sslX509Store, data []byte, isPEM bool) (int, *sslAddCACertsError) {
	st.mu.Lock()
	defer st.mu.Unlock()
	before := len(st.objs)
	e := st.addCACertsLocked(data, isPEM)
	return len(st.objs) - before, e
}

// sslOSSLTestCase is a chain and OpenSSL's verdict on it.
type sslOSSLTestCase struct {
	name  string
	peer  []string // the leaf, then the other certificates the peer sends
	ca    []byte   // the CA file; nil is root
	crl   string   // a CRL file of sslOSSLTestCRLs, or none
	flags uint64
	host  string
	code  int
	depth int
}

// sslOSSLTestVerify verifies each chain as ssl_verify_cert_chain does for
// a client (purpose ssl_server, security level 2) and checks the error
// and its depth.
func sslOSSLTestVerify(t *testing.T, cases []sslOSSLTestCase) {
	t.Helper()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			st := newSSLX509Store()
			ca := c.ca
			if ca == nil {
				ca = []byte(sslOSSLTestCerts["root"])
			}
			if n, err := sslOSSLTestLoadFile(t, st, ca); n < 1 || err != nil {
				t.Fatalf("loading the CA file: %d objects, %v", n, err)
			}
			if c.crl != "" {
				if n, err := sslOSSLTestLoadFile(t, st, []byte(sslOSSLTestCRLs[c.crl])); n != 1 || err != nil {
					t.Fatalf("loading the CRL: %d objects, %v", n, err)
				}
			}
			chain := make([]*sslX509, len(c.peer))
			for i, name := range c.peer {
				x, _, err := sslD2iX509(sslOSSLTestDER(t, sslOSSLTestCerts[name]))
				if err != nil {
					t.Fatalf("d2i_X509 of %s: %v", name, err)
				}
				chain[i] = x
			}
			st.mu.Lock()
			ctx := sslX509StoreCtxInit(st, chain[0], chain, sslNewVerifyParam(c.flags, false, 2, 0, c.host, nil))
			ok := ctx.X509VerifyCert() > 0
			st.mu.Unlock()
			code, depth := ctx.err, ctx.errorDepth
			if ok {
				code, depth = X509_V_OK, 0
			}
			if code != c.code || depth != c.depth {
				t.Errorf("error %d at depth %d, OpenSSL: %d at depth %d", code, depth, c.code, c.depth)
			}
		})
	}
}

// TestSSLOpenSSLSubjectAltNameTrailingOctets: X509V3_EXT_d2i ignores
// octets after the value of an extension (X509_get_ext_d2i in do_x509_check,
// crypto/x509/v3_utl.c:905), so a subjectAltName whose GeneralNames are
// followed by 00 still has its DNS name: the host is matched against it
// and not the CN (v3_utl.c:969, :979), and the issuer's name constraints
// (permitted DNS allowed.example) apply to it.
func TestSSLOpenSSLSubjectAltNameTrailingOctets(t *testing.T) {
	// san_trailing: CN=victim.test, SAN 30 13 82 11 "a.allowed.example" 00
	sslOSSLTestVerify(t, []sslOSSLTestCase{
		{name: "cn", peer: []string{"san_trailing", "nc_dns_inter"}, host: "victim.test", code: X509_V_ERR_HOSTNAME_MISMATCH},
		{name: "dns", peer: []string{"san_trailing", "nc_dns_inter"}, host: "a.allowed.example", code: X509_V_OK},
	})
}

// TestSSLOpenSSLNameConstraintsURI: nc_uri (crypto/x509/v3_ncons.c:777)
// takes the host from OSSL_parse_url (v3_ncons.c:789): userinfo ends at an
// '@' before the first '/', '?' or '#' (crypto/http/http_lib.c:101-108),
// the host at the first ':', '/', '?' or '#' (http_lib.c:119), and the
// port must be what sscanf("%u") stores as at most 65535 (http_lib.c:131),
// 4294967376 storing 80.
func TestSSLOpenSSLNameConstraintsURI(t *testing.T) {
	// nc_uri_excl excludes URI evil.example; nc_uri_perm permits URI
	// host.example. The leaves have the URI of the comment in their SAN.
	sslOSSLTestVerify(t, []sslOSSLTestCase{
		{name: "excluded_path_colon", peer: []string{"uri_x0", "nc_uri_excl"}, code: X509_V_ERR_EXCLUDED_VIOLATION},       // http://evil.example/x:80
		{name: "excluded_path_at", peer: []string{"uri_x1", "nc_uri_excl"}, code: X509_V_ERR_EXCLUDED_VIOLATION},          // http://evil.example/@ok.example
		{name: "excluded_query_slash", peer: []string{"uri_x2", "nc_uri_excl"}, code: X509_V_ERR_EXCLUDED_VIOLATION},      // http://evil.example?a/b
		{name: "excluded_plain", peer: []string{"uri_x3", "nc_uri_excl"}, code: X509_V_ERR_EXCLUDED_VIOLATION},            // http://evil.example/
		{name: "permitted_path_at", peer: []string{"uri_p0", "nc_uri_perm"}, code: X509_V_ERR_PERMITTED_VIOLATION},        // http://evil.example/@host.example
		{name: "permitted_path_colon", peer: []string{"uri_p1", "nc_uri_perm"}, code: X509_V_OK},                          // http://host.example/x:80
		{name: "permitted_port_wraps", peer: []string{"uri_p2", "nc_uri_perm"}, code: X509_V_OK},                          // http://host.example:4294967376/
		{name: "permitted_port_65536", peer: []string{"uri_p3", "nc_uri_perm"}, code: X509_V_ERR_UNSUPPORTED_NAME_SYNTAX}, // http://host.example:65536/
		{name: "permitted_userinfo", peer: []string{"uri_p4", "nc_uri_perm"}, code: X509_V_OK},                            // http://user@host.example:443/p
		{name: "permitted_ipv6_form", peer: []string{"uri_p5", "nc_uri_perm"}, code: X509_V_ERR_PERMITTED_VIOLATION},      // http://[host.example]/
		{name: "permitted_no_scheme", peer: []string{"uri_p6", "nc_uri_perm"}, code: X509_V_ERR_UNSUPPORTED_NAME_SYNTAX},  // host.example
	})
}

// TestSSLOpenSSLAuxTrust: the trust settings after the certificate of a
// TRUSTED CERTIFICATE in the CA file (d2i_X509_AUX,
// crypto/x509/x_x509.c:184). An empty trust list decodes to an empty
// stack, not to none, and obj_trust rejects the anchor
// (crypto/x509/x509_trust.c:288).
func TestSSLOpenSSLAuxTrust(t *testing.T) {
	root := sslOSSLTestDER(t, sslOSSLTestCerts["root"])
	ca := func(aux string) []byte {
		return sslOSSLTestPEM("TRUSTED CERTIFICATE", "", append(append([]byte{}, root...), sslOSSLTestHex(t, aux)...))
	}
	sslOSSLTestVerify(t, []sslOSSLTestCase{
		{name: "empty_trust", peer: []string{"leaf", "inter"}, ca: ca("30 02 30 00"), code: X509_V_ERR_CERT_REJECTED, depth: 2},
		{name: "empty_reject", peer: []string{"leaf", "inter"}, ca: ca("30 02 a0 00"), code: X509_V_OK},
		{name: "empty_aux", peer: []string{"leaf", "inter"}, ca: ca("30 00"), code: X509_V_OK},
	})
}

// TestSSLOpenSSLIssuingDistributionPoint: CRLs whose issuingDistributionPoint
// OpenSSL decodes (the ISSUING_DIST_POINT template of
// crypto/x509/v3_crld.c) and applies, and one it does not decode, which
// leaves the CRL without one (crypto/x509/x_crl.c:192-200).
func TestSSLOpenSSLIssuingDistributionPoint(t *testing.T) {
	sslOSSLTestVerify(t, []sslOSSLTestCase{
		// onlySomeReasons [3] in the constructed form: 30 06 a3 04 03 02 07 80
		{name: "constructed_reasons", peer: []string{"leaf", "inter"}, crl: "idp_0", flags: X509_V_FLAG_CRL_CHECK, code: X509_V_ERR_UNABLE_TO_GET_CRL},
		// an empty nameRelativeToCRLIssuer and onlyContainsCACerts: 30 07 a0 02 a1 00 82 01 ff
		{name: "empty_relative_name", peer: []string{"leaf", "inter"}, crl: "idp_1", flags: X509_V_FLAG_CRL_CHECK, code: X509_V_ERR_DIFFERENT_CRL_SCOPE},
		// a registeredID with a subidentifier starting with 80, which
		// does not decode: 30 09 a0 07 a0 05 88 03 2a 80 03
		{name: "bad_registered_id", peer: []string{"leaf", "inter"}, crl: "idp_2", flags: X509_V_FLAG_CRL_CHECK, code: X509_V_OK},
		// a directoryName with an empty RDN, and onlyContainsCACerts
		{name: "empty_rdn", peer: []string{"leaf", "inter"}, crl: "idp_3", flags: X509_V_FLAG_CRL_CHECK, code: X509_V_ERR_DIFFERENT_CRL_SCOPE},
		// a URI in the constructed form, and onlyContainsCACerts
		{name: "constructed_uri", peer: []string{"leaf", "inter"}, crl: "idp_4", flags: X509_V_FLAG_CRL_CHECK, code: X509_V_ERR_DIFFERENT_CRL_SCOPE},
	})
}

// TestSSLOpenSSLCertificateIssuer: when the certificateIssuer extension
// of a revoked entry does not decode, crl_set_issuers marks the CRL
// invalid and stops (crypto/x509/x_crl.c:97-101), so the entry stays the
// CRL issuer's.
func TestSSLOpenSSLCertificateIssuer(t *testing.T) {
	// The CRLs revoke the leaf's serial with these certificateIssuer
	// values; Somebody is the directoryName CN=Somebody Else.
	sslOSSLTestVerify(t, []sslOSSLTestCase{
		// {[8] 2a 80 03, Somebody}
		{name: "bad_registered_id", peer: []string{"leaf", "inter"}, crl: "certissuer_0", flags: X509_V_FLAG_CRL_CHECK, code: X509_V_ERR_CERT_REVOKED},
		// {URI http://x, Somebody}
		{name: "uri", peer: []string{"leaf", "inter"}, crl: "certissuer_1", flags: X509_V_FLAG_CRL_CHECK, code: X509_V_OK},
		// {Somebody}
		{name: "dirname", peer: []string{"leaf", "inter"}, crl: "certissuer_2", flags: X509_V_FLAG_CRL_CHECK, code: X509_V_OK},
	})
}

// TestSSLOpenSSLPolicyExtensions: policy extensions that do not decode
// (the templates of crypto/x509/v3_cpols.c and v3_pmaps.c) make the
// certificate's policy cache invalid (crypto/x509/pcy_cache.c:72, :172),
// which check_policy reports (pcy_tree.c:154, x509_vfy.c:2037).
func TestSSLOpenSSLPolicyExtensions(t *testing.T) {
	sslOSSLTestVerify(t, []sslOSSLTestCase{
		// 30 13 30 11 06 03 2a 03 04 30 0a 30 08 06 02 2a 03 01 02 00 00:
		// a qualifier id followed by a BOOLEAN of two octets
		{name: "qualifier_boolean", peer: []string{"pol_0", "inter"}, flags: X509_V_FLAG_POLICY_CHECK, code: X509_V_ERR_INVALID_POLICY_EXTENSION},
		// 30 12 30 10 06 03 2a 03 04 30 09 30 07 06 02 2a 03 05 01 00:
		// an unknown qualifier whose value, a NULL of one octet, does not
		// decode as ANY
		{name: "qualifier_null", peer: []string{"pol_1", "inter"}, flags: X509_V_FLAG_POLICY_CHECK, code: X509_V_ERR_INVALID_POLICY_EXTENSION},
		// a qualifier id with a subidentifier starting with 80
		{name: "qualifier_id_padded", peer: []string{"pol_2", "inter"}, flags: X509_V_FLAG_POLICY_CHECK, code: X509_V_ERR_INVALID_POLICY_EXTENSION},
		// the intermediate maps 1.2.3.4 to 06 03 2a 80 05
		{name: "mapping_padded", peer: []string{"pol_leaf", "pol_inter"}, flags: X509_V_FLAG_POLICY_CHECK, code: X509_V_ERR_INVALID_POLICY_EXTENSION, depth: 1},
	})
}

// TestSSLOpenSSLGeneralNames: GeneralNames that do not decode (the
// GENERAL_NAME template of crypto/x509/v3_genn.c) make the subjectAltName
// or nameConstraints extension fail, which marks the certificate invalid
// (crypto/x509/v3_purp.c:608-613), and ossl_x509_likely_issued then
// finds no issuer for it (v3_purp.c:1010).
func TestSSLOpenSSLGeneralNames(t *testing.T) {
	// The leaves have the SAN of the comment, followed by a DNS name.
	sslOSSLTestVerify(t, []sslOSSLTestCase{
		{name: "empty_edi_party", peer: []string{"gn_0", "inter"}, code: X509_V_ERR_UNABLE_TO_GET_ISSUER_CERT_LOCALLY},      // a5 00
		{name: "empty_registered_id", peer: []string{"gn_1", "inter"}, code: X509_V_ERR_UNABLE_TO_GET_ISSUER_CERT_LOCALLY},  // 88 00
		{name: "padded_registered_id", peer: []string{"gn_2", "inter"}, code: X509_V_ERR_UNABLE_TO_GET_ISSUER_CERT_LOCALLY}, // 88 02 2a 80
		{name: "constructed_rid", peer: []string{"gn_3", "inter"}, code: X509_V_ERR_UNABLE_TO_GET_ISSUER_CERT_LOCALLY},      // a8 03 2a 03 04
		{name: "tag_11", peer: []string{"gn_4", "inter"}, code: X509_V_ERR_UNABLE_TO_GET_ISSUER_CERT_LOCALLY},               // 8b 01 61
		// the intermediate excludes 30 02 a5 00
		{name: "name_constraints", peer: []string{"gn_leaf", "gn_inter"}, code: X509_V_ERR_UNABLE_TO_GET_ISSUER_CERT_LOCALLY},
		// a5 0f a0 0a 0c 08 "assigner" a1 07 0c 05 "party"
		{name: "edi_party", peer: []string{"gn_edi_ok", "inter"}, host: "leaf.example", code: X509_V_OK},
	})
}

// TestSSLOpenSSLSmtpUTF8MailboxConstructed: the value of an otherName is
// an ANY, whose constructed UTF8String the decoder collects into one
// string (asn1_collect, crypto/asn1/tasn_dec.c:1083), which nc_email_eai
// then matches (crypto/x509/v3_ncons.c:662-689).
func TestSSLOpenSSLSmtpUTF8MailboxConstructed(t *testing.T) {
	// nc_email excludes email evil.example; smtp_leaf has the
	// SmtpUTF8Mailbox 2c 15 {04 05 "user@" 04 0c "evil.example"}.
	sslOSSLTestVerify(t, []sslOSSLTestCase{
		{name: "excluded", peer: []string{"smtp_leaf", "nc_email"}, code: X509_V_ERR_EXCLUDED_VIOLATION},
	})
}

// TestSSLOpenSSLPEMProcType: PEM_get_EVP_CIPHER_INFO fails, with no
// error, on a Proc-Type header that does not start with "4,"
// (crypto/pem/pem_lib.c:538), so PEM_read_bio_X509 returns NULL there:
// cadata loads the certificates before the block, and the CA file loader
// (PEM_X509_INFO_read_bio_ex) fails (crypto/x509/by_file.c:251-254).
func TestSSLOpenSSLPEMProcType(t *testing.T) {
	data := append(append([]byte(sslOSSLTestCerts["root"]+"\n"),
		sslOSSLTestPEM("CERTIFICATE", "Proc-Type: 3,ENCRYPTED", sslOSSLTestDER(t, sslOSSLTestCerts["inter"]))...),
		sslOSSLTestCerts["leaf"]+"\n"...)
	if n, e := sslOSSLTestLoadData(newSSLX509Store(), data, true); n != 1 || e != nil {
		t.Errorf("cadata: %d certificates, %v; CPython: 1, no error", n, e)
	}
	if n, err := sslOSSLTestLoadFile(t, newSSLX509Store(), data); n != 0 || err != errX509PEMLib {
		t.Errorf("cafile: %d certificates, %v; CPython: 0, [X509] PEM lib", n, err)
	}
}

// TestSSLOpenSSLDERCADataNesting: asn1_d2i_read_bio reads nested
// indefinite length headers in a loop, counting them
// (crypto/asn1/a_d2i_fp.c:247); the input ends inside them, which is
// ASN1_R_NOT_ENOUGH_DATA, and no certificate was loaded.
func TestSSLOpenSSLDERCADataNesting(t *testing.T) {
	data := bytes.Repeat([]byte{0x30, 0x80}, 12000000)
	n, e := sslOSSLTestLoadData(newSSLX509Store(), data, false)
	if n != 0 || e == nil || e.msg != "not enough data: cadata does not contain a certificate" {
		t.Errorf("%d certificates, %+v; CPython: not enough data: cadata does not contain a certificate", n, e)
	}
}

// TestSSLOpenSSLD2iRefuses: encodings d2i refuses.
func TestSSLOpenSSLD2iRefuses(t *testing.T) {
	leaf := sslOSSLTestDER(t, sslOSSLTestCerts["leaf"])
	for _, c := range []struct {
		name string
		der  []byte
	}{
		// an extension whose OID has a subidentifier starting with 80,
		// 06 04 55 1d 80 13 (ossl_c2i_ASN1_OBJECT,
		// crypto/asn1/a_object.c:258)
		{"padded_extension_oid", sslOSSLTestDER(t, sslOSSLTestCerts["oid_pad"])},
		// notBefore UTCTime "2001010000Z", shorter than 13 octets
		// (asn1_ex_c2i, crypto/asn1/tasn_dec.c:966)
		{"short_utctime", sslOSSLTestDER(t, sslOSSLTestCerts["short_utc"])},
		// the leaf's outer tag written as 3f 81 80 80 80 80 80 80 80 80 80
		// 10, a tag number above INT_MAX (ASN1_get_object,
		// crypto/asn1/asn1_lib.c:72)
		{"tag_number_overflow", append(sslOSSLTestHex(t, "3f 81 80 80 80 80 80 80 80 80 80 10"), leaf[1:]...)},
	} {
		if x, _, err := sslD2iX509(c.der); err == nil {
			t.Errorf("%s: d2i_X509 decoded %v; OpenSSL: NULL", c.name, x.subjectCan)
		}
	}

	// The aux of a TRUSTED CERTIFICATE whose other [1] holds an
	// AlgorithmIdentifier without its algorithm: d2i_X509_CERT_AUX fails
	// (crypto/x509/x_x509.c:201), and with it the CA file.
	root := sslOSSLTestDER(t, sslOSSLTestCerts["root"])
	for _, c := range []struct {
		aux string
		n   int
		err error
	}{
		{"30 04 a1 02 30 00", 0, errX509PEMLib},
		{"30 08 a1 06 30 04 06 02 2a 03", 1, nil},
	} {
		data := sslOSSLTestPEM("TRUSTED CERTIFICATE", "", append(append([]byte{}, root...), sslOSSLTestHex(t, c.aux)...))
		if n, err := sslOSSLTestLoadFile(t, newSSLX509Store(), data); n != c.n || err != c.err {
			t.Errorf("aux %s: %d certificates, %v; CPython: %d, %v", c.aux, n, err, c.n, c.err)
		}
	}

	// CRLs with a version or a revoked serial number in the constructed
	// form, 22 03 02 01 01 and 22 04 02 02 10 00: an INTEGER must be
	// primitive (asn1_d2i_ex_primitive, crypto/asn1/tasn_dec.c:814).
	for _, name := range []string{"version_constructed", "serial_constructed"} {
		if n, err := sslOSSLTestLoadFile(t, newSSLX509Store(), []byte(sslOSSLTestCRLs[name])); n != 0 || err != errX509PEMLib {
			t.Errorf("%s: %d CRLs, %v; CPython: 0, [X509] PEM lib", name, n, err)
		}
	}
}

// TestSSLOpenSSLD2iAccepts: forms that d2i takes and DER does not: an
// empty RDN, strings in the constructed form, a SEQUENCE OF in the
// primitive form (asn1_template_noexp_d2i does not check the form of a
// SEQUENCE OF), and non-minimal lengths and tag forms in names.
func TestSSLOpenSSLD2iAccepts(t *testing.T) {
	sslOSSLTestVerify(t, []sslOSSLTestCase{
		// subject O=Org, an empty RDN, CN=leaf.example
		{name: "empty_rdn", peer: []string{"empty_rdn", "inter"}, host: "leaf.example", code: X509_V_OK},
		// SAN 10 0e 82 0c "prim.example"
		{name: "primitive_san", peer: []string{"prim_san", "inter"}, host: "prim.example", code: X509_V_OK},
		// SAN 30 10 a2 0e 16 05 "cons." 16 07 "example"
		{name: "constructed_dns", peer: []string{"cons_san", "inter"}, host: "cons.example", code: X509_V_OK},
		// nc_prim permits DNS example, in 80 0b 30 09 82 07 "example"
		{name: "nc_primitive", peer: []string{"nc_prim_leaf", "nc_prim"}, code: X509_V_OK},
		{name: "nc_primitive_violation", peer: []string{"nc_prim_bad", "nc_prim"}, code: X509_V_ERR_PERMITTED_VIOLATION},
		// the intermediate's subject CN is 2c {0c "Cons" 0c "  INTER"},
		// whose canonical form is the leaf's issuer CN=cons inter
		{name: "constructed_issuer_name", peer: []string{"cons_leaf", "cons_inter"}, host: "leaf.example", code: X509_V_OK},
		// qualifiers in a SEQUENCE OF of tag 10 (primitive form)
		{name: "primitive_qualifiers", peer: []string{"pol_3", "inter"}, flags: X509_V_FLAG_POLICY_CHECK, code: X509_V_OK},
		{name: "qualifiers", peer: []string{"pol_4", "inter"}, flags: X509_V_FLAG_POLICY_CHECK, code: X509_V_OK},
	})

	// X509_NAME_hash_ex of names in these forms: x509_name_ex_d2i
	// (crypto/x509/x_name.c:141) and x509_name_canon (x_name.c:311), which
	// leaves out empty RDNs. The hashes are those of OpenSSL 3.6.4.
	for _, c := range []struct {
		name, der string
		hash      uint32 // 0: d2i fails
	}{
		{"minimal", "300e310c300a06035504030c03616263", 0xcf4dffc9},
		{"long_value_length", "300f310d300b06035504030c8103616263", 0xcf4dffc9},
		{"long_outer_length", "30810e310c300a06035504030c03616263", 0xcf4dffc9},
		{"high_tag_form", "300f310d300b06035504031f0c03616263", 0xcf4dffc9},
		{"constructed_utf8", "30123110300e06035504032c070c0261620c0163", 0xcf4dffc9},
		{"empty_rdn", "30103100310c300a06035504030c03616263", 0xcf4dffc9},
		{"only_empty_rdn", "30023100", 0xeea339da},
		{"empty", "3000", 0xeea339da},
		{"two_in_set", "30163114300806035504030c0142300806035504030c0162", 0x9c8f8583},
		{"padded_oid", "300f310d300b0604558004030c03616263", 0},
	} {
		h, ok := sslX509NameHash(sslOSSLTestHex(t, c.der))
		if !ok {
			h = 0
		}
		if h != c.hash {
			t.Errorf("%s: hash %08x, OpenSSL %08x", c.name, h, c.hash)
		}
	}
}

// TestSSLOpenSSLCRLEntries: DIST_POINT_set_dpname adds each entry of a
// nameRelativeToCRLIssuer as an RDN of its own (X509_NAME_add_entry with
// loc -1, crypto/x509/x509name.c:215-217), and the reasonCode of a revoked
// entry is ASN1_ENUMERATED_get stored in an int (crypto/x509/x_crl.c:127).
func TestSSLOpenSSLCRLEntries(t *testing.T) {
	sslOSSLTestVerify(t, []sslOSSLTestCase{
		// The CRL's distribution point is CN=Test Inter plus the RDN
		// {OU=a, O=b}; rel_multi's is CN=Test Inter, {OU=a, O=b} and
		// rel_single's CN=Test Inter, {OU=a}, {O=b}.
		{name: "relative_multi", peer: []string{"rel_multi", "inter"}, crl: "relative", flags: X509_V_FLAG_CRL_CHECK, code: X509_V_ERR_DIFFERENT_CRL_SCOPE},
		{name: "relative_single", peer: []string{"rel_single", "inter"}, crl: "relative", flags: X509_V_FLAG_CRL_CHECK, code: X509_V_OK},
		// The CRLs revoke the leaf with these reasonCodes: 0a 05 01 00 00
		// 00 08 is 0x100000008, which as an int is 8 (removeFromCRL).
		{name: "reason_wide", peer: []string{"leaf", "inter"}, crl: "reason_0", flags: X509_V_FLAG_CRL_CHECK, code: X509_V_OK},
		{name: "reason_remove", peer: []string{"leaf", "inter"}, crl: "reason_1", flags: X509_V_FLAG_CRL_CHECK, code: X509_V_OK},
		{name: "reason_key_compromise", peer: []string{"leaf", "inter"}, crl: "reason_2", flags: X509_V_FLAG_CRL_CHECK, code: X509_V_ERR_CERT_REVOKED},
	})
}

// TestSSLOpenSSLCALoaders: the PEM and DER readers of the CA loaders.
func TestSSLOpenSSLCALoaders(t *testing.T) {
	rootPEM := sslOSSLTestCerts["root"] + "\n"
	root := sslOSSLTestDER(t, rootPEM)

	// PEM_get_EVP_CIPHER_INFO checks the DEK-Info of an encrypted key in
	// a CA file (crypto/pem/pem_info.c:174): a cipher
	// EVP_get_cipherbyname knows, in any case or by its OID
	// (pem_lib.c:571-576), with an IV of its length in hex
	// (pem_lib.c:581-606).
	for _, c := range []struct {
		dek string
		n   int
		err error
	}{
		{"AES-128-CBC,00112233445566778899AABBCCDDEEFF", 1, nil},
		{"aes-128-cbc,00112233445566778899aabbccddeeff", 1, nil},
		{"2.16.840.1.101.3.4.1.2,00112233445566778899AABBCCDDEEFF", 1, nil},
		{"AES-128-CBC", 0, errX509PEMLib},
		{"NOSUCH-128-CBC,00112233445566778899AABBCCDDEEFF", 0, errX509PEMLib},
		{"AES-128-ECB,00", 0, errX509PEMLib},
		{"AES-128-CBC,0011223344556677889XAABBCCDDEEFF", 0, errX509PEMLib},
		{"AES-128-CBC,0011", 0, errX509PEMLib},
	} {
		key := sslOSSLTestPEM("RSA PRIVATE KEY", "Proc-Type: 4,ENCRYPTED\nDEK-Info: "+c.dek, bytes.Repeat([]byte{1}, 48))
		if n, err := sslOSSLTestLoadFile(t, newSSLX509Store(), append([]byte(rootPEM), key...)); n != c.n || err != c.err {
			t.Errorf("DEK-Info %s: %d certificates, %v; CPython: %d, %v", c.dek, n, err, c.n, c.err)
		}
	}

	// sanitize_line strips the trailing characters that compare as at
	// most ' ' (crypto/pem/pem_lib.c:739), which with a signed char
	// include the octets from 0x80 on: a base64 line ending in a0 reads
	// as the line without it.
	lines := strings.SplitAfter(rootPEM, "\n")
	highBit := lines[0] + strings.TrimSuffix(lines[1], "\n") + "\xa0\n" + strings.Join(lines[2:], "")
	want, wantErr := 1, error(nil)
	if !sslCharIsSigned {
		want, wantErr = 0, errX509PEMLib
	}
	if n, err := sslOSSLTestLoadFile(t, newSSLX509Store(), []byte(highBit)); n != want || err != wantErr {
		t.Errorf("a0 after a line: %d certificates, %v; OpenSSL: %d, %v", n, err, want, wantErr)
	}

	// get_header_and_data passes each line to BIO_puts, which stops at a
	// NUL (pem_lib.c:918).
	nul := lines[0] + strings.TrimSuffix(lines[1], "\n") + "\x00!!!\n" + strings.Join(lines[2:], "")
	if n, e := sslOSSLTestLoadData(newSSLX509Store(), []byte(nul), true); n != 1 || e != nil {
		t.Errorf("NUL in a line, cadata: %d certificates, %+v; CPython: 1, no error", n, e)
	}
	if n, err := sslOSSLTestLoadFile(t, newSSLX509Store(), []byte(nul)); n != 1 || err != nil {
		t.Errorf("NUL in a line, cafile: %d certificates, %v; CPython: 1, no error", n, err)
	}

	// A block whose text decodes to no octets ("-" ends the base64 data
	// in EVP_DecodeUpdate): PEM_read_bio_ex fails with no error
	// (PEM_MALLOC of 0 octets, pem_lib.c:1008), which ends cadata without
	// an error and fails the CA file.
	empty := "-----BEGIN CERTIFICATE-----\n-\n-----END CERTIFICATE-----\n"
	if n, e := sslOSSLTestLoadData(newSSLX509Store(), []byte(rootPEM+empty), true); n != 1 || e != nil {
		t.Errorf("empty block after a certificate, cadata: %d certificates, %+v; CPython: 1, no error", n, e)
	}
	if n, e := sslOSSLTestLoadData(newSSLX509Store(), []byte(empty+rootPEM), true); n != 0 || e == nil || e.msg != "no start line: cadata does not contain a certificate" {
		t.Errorf("empty block first, cadata: %d certificates, %+v; CPython: no start line: cadata does not contain a certificate", n, e)
	}
	if n, err := sslOSSLTestLoadFile(t, newSSLX509Store(), []byte(rootPEM+empty)); n != 0 || err != errX509PEMLib {
		t.Errorf("empty block, cafile: %d certificates, %v; CPython: 0, [X509] PEM lib", n, err)
	}

	// DER cadata after a certificate: the reasons asn1_d2i_read_bio raises
	// (crypto/asn1/a_d2i_fp.c), which _add_ca_certs reports unless the
	// input ended where a certificate could start.
	for _, c := range []struct {
		name, after string
		err         *sslOSSLErr
	}{
		// a tag of more than five octets (a_d2i_fp.c:188)
		{"tag_too_long", "1f 81 81 81 81 81 01 00", errASN1HeaderTooLong},
		// nine length octets (a_d2i_fp.c:214)
		{"length_too_long", "30 89 01 00 00 00 00 00 00 00 00", errASN1TooLong},
		// 80 00 ends the indefinite length form as 00 00 does
		// (a_d2i_fp.c:249); the object read is no certificate
		{"eoc_of_any_class", "30 80 04 00 80 00", errASN1NestedASN1},
		{"truncated_content", "30 05 02 01 01", errASN1NotEnoughData},
		{"end_in_indefinite", "30 80 04 00", errASN1NotEnoughData},
	} {
		data := append(append([]byte{}, root...), sslOSSLTestHex(t, c.after)...)
		n, e := sslOSSLTestLoadData(newSSLX509Store(), data, false)
		if n != 1 || e == nil || e.last != c.err {
			t.Errorf("%s: %d certificates, %+v; CPython: 1, %s", c.name, n, e, c.err.text)
		}
	}
}

// TestSSLOpenSSLNameCanonBitString: x509_name_canon copies a value of a
// type asn1_string_canon does not convert (crypto/x509/x_name.c:399),
// and its encoding of a BIT STRING follows the unused bits decoded with
// it (ossl_i2c_ASN1_BIT_STRING, crypto/asn1/a_bitstr.c:32), so the hash
// is that of 03 02 03 f8.
func TestSSLOpenSSLNameCanonBitString(t *testing.T) {
	// x500UniqueIdentifier BIT STRING 03 02 03 ff
	h, ok := sslX509NameHash(sslOSSLTestHex(t, "300d310b3009060355042d030203ff"))
	if !ok || h != 0xb0e94c1e {
		t.Errorf("hash %08x %v, OpenSSL b0e94c1e", h, ok)
	}
}

// TestSSLOpenSSLGeneralNameCmp: idp_check_dp compares the names of a
// distribution point with GENERAL_NAME_cmp (crypto/x509/x509_vfy.c:1797),
// which compares the contents of a URI (crypto/x509/v3_genn.c:142-143),
// not its encoding.
func TestSSLOpenSSLGeneralNameCmp(t *testing.T) {
	// dp_leaf's CRL distribution point is URI http://x/crl; the CRLs
	// revoke it and have that URI in their issuingDistributionPoint, the
	// second with the length in the long form (86 81 0c).
	sslOSSLTestVerify(t, []sslOSSLTestCase{
		{name: "minimal", peer: []string{"dp_leaf", "inter"}, crl: "dp_uri_0", flags: X509_V_FLAG_CRL_CHECK, code: X509_V_ERR_CERT_REVOKED},
		{name: "long_length", peer: []string{"dp_leaf", "inter"}, crl: "dp_uri_1", flags: X509_V_FLAG_CRL_CHECK, code: X509_V_ERR_CERT_REVOKED},
	})
}

// sslOSSLTestCerts are the certificates of the tests, by the name the
// tests give them.
var sslOSSLTestCerts = map[string]string{
	"root": `-----BEGIN CERTIFICATE-----
MIIBfTCCASKgAwIBAgIBATAKBggqhkjOPQQDAjAUMRIwEAYDVQQDDAlUZXN0IFJv
b3QwIBcNMjAwMTAxMDAwMDAwWhgPMjEyMDAxMDEwMDAwMDBaMBQxEjAQBgNVBAMM
CVRlc3QgUm9vdDBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABAnGFHhnGDuT0kD6
04hTW3ss4h0k8ISTfOKW4zq431Eyo/poutA9OHRW2R0lwpEVmCR/xQExLWfxWp/A
wMSFwZ6jYzBhMA8GA1UdEwEB/wQFMAMBAf8wDgYDVR0PAQH/BAQDAgEGMB0GA1Ud
DgQWBBQ4ripF7Snupz+P3V0Oy5N5M25s1TAfBgNVHSMEGDAWgBQ4ripF7Snupz+P
3V0Oy5N5M25s1TAKBggqhkjOPQQDAgNJADBGAiEAqg0qQIljUHHgAS53cXDHGCAe
ppvhY7jLNPFOpypgDroCIQCYEXXgrmO8ZgM6vEaPnyhoiKDE8afltOWGxMgwal9H
bg==
-----END CERTIFICATE-----`,
	"inter": `-----BEGIN CERTIFICATE-----
MIIBfTCCASOgAwIBAgIBAjAKBggqhkjOPQQDAjAUMRIwEAYDVQQDDAlUZXN0IFJv
b3QwIBcNMjAwMTAxMDAwMDAwWhgPMjEyMDAxMDEwMDAwMDBaMBUxEzARBgNVBAMM
ClRlc3QgSW50ZXIwWTATBgcqhkjOPQIBBggqhkjOPQMBBwNCAAQxiKa+NpQk+zS1
CxyqTfctFvVnNjHgIeUElRuznHMbVVOhrn5Ba1/M3JDbEyjUOKnVXzN7ISQTMwxa
1eRBnjlMo2MwYTAPBgNVHRMBAf8EBTADAQH/MA4GA1UdDwEB/wQEAwIBBjAdBgNV
HQ4EFgQU4lN0vs0qm8o7xOKbNl9dF0dgBO4wHwYDVR0jBBgwFoAUOK4qRe0p7qc/
j91dDsuTeTNubNUwCgYIKoZIzj0EAwIDSAAwRQIgYv/gl9rXTCdBBm0pWWILYzO9
Nj2nYP8fLuCtKNEBoW0CIQCjokPVHX+jRzR5MFjuM6ShTPvCjEDKfnZfm6+ffrUS
0g==
-----END CERTIFICATE-----`,
	"leaf": `-----BEGIN CERTIFICATE-----
MIIBnjCCAUWgAwIBAgICEAAwCgYIKoZIzj0EAwIwFTETMBEGA1UEAwwKVGVzdCBJ
bnRlcjAgFw0yMDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowFzEVMBMGA1UE
AwwMbGVhZi5leGFtcGxlMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEz8yVQz7j
jrlg9kl0xzFHiwlS19UyfgG+1LGuLc0fDB0iOFJH46HkunZbqbKPr+Ba0NlPXH0q
HBNqTA9r3LfzqKOBgDB+MA4GA1UdDwEB/wQEAwIHgDATBgNVHSUEDDAKBggrBgEF
BQcDATAdBgNVHQ4EFgQUAXTZHwiMwvnekyBrJJD0v6lb8pkwHwYDVR0jBBgwFoAU
4lN0vs0qm8o7xOKbNl9dF0dgBO4wFwYDVR0RBBAwDoIMbGVhZi5leGFtcGxlMAoG
CCqGSM49BAMCA0cAMEQCIENtQTQEbCgeLkqDuU2A1KgCLra4EPJUfUkvd4hrmLa7
AiB+Nr5uJtSL96XP9eu0VVA3rclyWH5QwIfLJVaM9VqOOg==
-----END CERTIFICATE-----`,
	"nc_dns_inter": `-----BEGIN CERTIFICATE-----
MIIBpDCCAUqgAwIBAgIBAzAKBggqhkjOPQQDAjAUMRIwEAYDVQQDDAlUZXN0IFJv
b3QwIBcNMjAwMTAxMDAwMDAwWhgPMjEyMDAxMDEwMDAwMDBaMBcxFTATBgNVBAMM
DE5DIEROUyBJbnRlcjBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABPRKmb3pZX5D
9C+2/u0tnSA6qwvNWEPt0gJGZTgJfiwrWld77A6QnESzk5OGloD262NBRfKdh8VS
zDyCgf01EvejgYcwgYQwDwYDVR0TAQH/BAUwAwEB/zAOBgNVHQ8BAf8EBAMCAQYw
HQYDVR0OBBYEFDBRCw72oeGClPhf4wKIbZeSmA4cMB8GA1UdIwQYMBaAFDiuKkXt
Ke6nP4/dXQ7Lk3kzbmzVMCEGA1UdHgEB/wQXMBWgEzARgg9hbGxvd2VkLmV4YW1w
bGUwCgYIKoZIzj0EAwIDSAAwRQIgDzP60wBtUAgQgpqa93WJOIPwe2Tw3W3Qx4+k
ub2DkWECIQCrU4ktO69XQskGAZ11pY/iwVndx7OxrgyoPzkJ7K/8eQ==
-----END CERTIFICATE-----`,
	"san_trailing": `-----BEGIN CERTIFICATE-----
MIIBpjCCAU2gAwIBAgICEAEwCgYIKoZIzj0EAwIwFzEVMBMGA1UEAwwMTkMgRE5T
IEludGVyMCAXDTIwMDEwMTAwMDAwMFoYDzIxMjAwMTAxMDAwMDAwWjAWMRQwEgYD
VQQDDAt2aWN0aW0udGVzdDBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABGmEh+0F
CV1Ez9lA5t/07cZT1fkABSp2/J4G+7/jH+qVOPwZhRjiHlZMo3UXU6bL5eO7FX2H
aJDkMc80Az1o41KjgYcwgYQwDgYDVR0PAQH/BAQDAgeAMBMGA1UdJQQMMAoGCCsG
AQUFBwMBMB0GA1UdDgQWBBTmxbHLvUOVfTh4RRxoVBAFTwRmvzAfBgNVHSMEGDAW
gBQwUQsO9qHhgpT4X+MCiG2XkpgOHDAdBgNVHREEFjATghFhLmFsbG93ZWQuZXhh
bXBsZQAwCgYIKoZIzj0EAwIDRwAwRAIgJtHiFlp8OFnDyTjkhPryW/Jad1uTtzcd
3nh1+ini4PMCIHci0J3a92mnHIcliECEuDXy4cIYupozTCImpqWKYTPT
-----END CERTIFICATE-----`,
	"nc_uri_excl": `-----BEGIN CERTIFICATE-----
MIIBozCCAUqgAwIBAgIBBDAKBggqhkjOPQQDAjAUMRIwEAYDVQQDDAlUZXN0IFJv
b3QwIBcNMjAwMTAxMDAwMDAwWhgPMjEyMDAxMDEwMDAwMDBaMBoxGDAWBgNVBAMM
D05DIFVSSSBFeGNsdWRlZDBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABCXYDONM
uHoc4twxMVyebkeP2eHN7OE99b+cnffF965V3fpqnjdZjfXt6QkSf/PIj0Y96yeL
iEr/tWKnoKfkjGujgYQwgYEwDwYDVR0TAQH/BAUwAwEB/zAOBgNVHQ8BAf8EBAMC
AQYwHQYDVR0OBBYEFA0ZcQIkyUrF3bNf8wpwtafOdqPhMB8GA1UdIwQYMBaAFDiu
KkXtKe6nP4/dXQ7Lk3kzbmzVMB4GA1UdHgEB/wQUMBKhEDAOhgxldmlsLmV4YW1w
bGUwCgYIKoZIzj0EAwIDRwAwRAIgd7i1GBNnjSoj4UmOFIF2HTag3v58ScGGLfnc
5n160MICIBr6cYuS4SfjjsBW/Qlr+FxHg1jQFLpdthg1v1fuzzjP
-----END CERTIFICATE-----`,
	"nc_uri_perm": `-----BEGIN CERTIFICATE-----
MIIBpjCCAUugAwIBAgIBBTAKBggqhkjOPQQDAjAUMRIwEAYDVQQDDAlUZXN0IFJv
b3QwIBcNMjAwMTAxMDAwMDAwWhgPMjEyMDAxMDEwMDAwMDBaMBsxGTAXBgNVBAMM
EE5DIFVSSSBQZXJtaXR0ZWQwWTATBgcqhkjOPQIBBggqhkjOPQMBBwNCAAQ1EYm6
KJsGaRCzwc6NqV8oKk4H1N3/raO68WKwtxGyJnErklWZvHPBj2DbLsoaeZVUuEZR
Or2ZEhrAHsH+7gQXo4GEMIGBMA8GA1UdEwEB/wQFMAMBAf8wDgYDVR0PAQH/BAQD
AgEGMB0GA1UdDgQWBBThw1c0DZuX4mHPgMkDJiw/VP9RRTAfBgNVHSMEGDAWgBQ4
ripF7Snupz+P3V0Oy5N5M25s1TAeBgNVHR4BAf8EFDASoBAwDoYMaG9zdC5leGFt
cGxlMAoGCCqGSM49BAMCA0kAMEYCIQCmJm1EKEbMmA5LJRGq79hUjPJzJ3bKjbhR
J37TvFWJBwIhAOiZ2D6uoj+QziCvA/DHCTD1HQ+9+I759t4ghBIut3fn
-----END CERTIFICATE-----`,
	"uri_x0": `-----BEGIN CERTIFICATE-----
MIIBqTCCAU+gAwIBAgICEQAwCgYIKoZIzj0EAwIwGjEYMBYGA1UEAwwPTkMgVVJJ
IEV4Y2x1ZGVkMCAXDTIwMDEwMTAwMDAwMFoYDzIxMjAwMTAxMDAwMDAwWjAPMQ0w
CwYDVQQDDARsZWFmMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAE8JTMejAJhaf4
SZSBHQ1u0sp8AVlnuBO/aNaywACuTUr41NVlxbzN9Z7lWm7LyuEzm/Ym/mLtJRuG
da+09VHzVaOBjTCBijAOBgNVHQ8BAf8EBAMCB4AwEwYDVR0lBAwwCgYIKwYBBQUH
AwEwHQYDVR0OBBYEFJ+jpnBrgpXSa2SMze0W8MLBWf0LMB8GA1UdIwQYMBaAFA0Z
cQIkyUrF3bNf8wpwtafOdqPhMCMGA1UdEQQcMBqGGGh0dHA6Ly9ldmlsLmV4YW1w
bGUveDo4MDAKBggqhkjOPQQDAgNIADBFAiBr07Mx7qddTCRT2c0EVNZKUHELwfCE
o1BDpKQDWUtisgIhAJCMnh2SyRKMnLFH7bdCrVMRwy69B4LXUsERzPo/uqsA
-----END CERTIFICATE-----`,
	"uri_x1": `-----BEGIN CERTIFICATE-----
MIIBsTCCAVagAwIBAgICEQEwCgYIKoZIzj0EAwIwGjEYMBYGA1UEAwwPTkMgVVJJ
IEV4Y2x1ZGVkMCAXDTIwMDEwMTAwMDAwMFoYDzIxMjAwMTAxMDAwMDAwWjAPMQ0w
CwYDVQQDDARsZWFmMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAE6qNzywlGsOI7
NW5VbvZ4BDInebVxjnhEqSbVoHnaiDuzOQVr3VBkRiOWpUoLdeNe3YDEsw47OXkc
SAM7px8ffKOBlDCBkTAOBgNVHQ8BAf8EBAMCB4AwEwYDVR0lBAwwCgYIKwYBBQUH
AwEwHQYDVR0OBBYEFLfonx3+9eCDlHl5yIaG9htr6iPyMB8GA1UdIwQYMBaAFA0Z
cQIkyUrF3bNf8wpwtafOdqPhMCoGA1UdEQQjMCGGH2h0dHA6Ly9ldmlsLmV4YW1w
bGUvQG9rLmV4YW1wbGUwCgYIKoZIzj0EAwIDSQAwRgIhALnBdPf9WN7ThV0LKoTJ
l975i5vuJ89FRrjNuTa65EAKAiEA5v53jRW8TBA2NyiR2GciXNGaNJazAOROuUcs
sGb03ow=
-----END CERTIFICATE-----`,
	"uri_x2": `-----BEGIN CERTIFICATE-----
MIIBpzCCAU6gAwIBAgICEQIwCgYIKoZIzj0EAwIwGjEYMBYGA1UEAwwPTkMgVVJJ
IEV4Y2x1ZGVkMCAXDTIwMDEwMTAwMDAwMFoYDzIxMjAwMTAxMDAwMDAwWjAPMQ0w
CwYDVQQDDARsZWFmMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAECP0W9WbxnbCt
cSMOH6NmltAON3CXji7L+zdUlc3VRapiIE8GJ2/o+J3LdwXJqyohN12x81up+vRh
/hXNOBos46OBjDCBiTAOBgNVHQ8BAf8EBAMCB4AwEwYDVR0lBAwwCgYIKwYBBQUH
AwEwHQYDVR0OBBYEFH4L0D+RcX15CidCgzCzO0BPC3jjMB8GA1UdIwQYMBaAFA0Z
cQIkyUrF3bNf8wpwtafOdqPhMCIGA1UdEQQbMBmGF2h0dHA6Ly9ldmlsLmV4YW1w
bGU/YS9iMAoGCCqGSM49BAMCA0cAMEQCIDZy09uzTKbyopMH6qC9K4mmcHcPuf6+
iUgQxLxwow64AiBIvhORD1LHrtyMEq7PIM+o6vMwWphHXgqW3ZMNI1NuDA==
-----END CERTIFICATE-----`,
	"uri_x3": `-----BEGIN CERTIFICATE-----
MIIBpjCCAUugAwIBAgICEQMwCgYIKoZIzj0EAwIwGjEYMBYGA1UEAwwPTkMgVVJJ
IEV4Y2x1ZGVkMCAXDTIwMDEwMTAwMDAwMFoYDzIxMjAwMTAxMDAwMDAwWjAPMQ0w
CwYDVQQDDARsZWFmMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAE70dTvpqb/D5H
2KQzJuBAunuhYk7GqHaC3V3ZNsVy9fvRS0BgywrgADr2ioqavk0XbwEpDBjPBzyr
85cEhNsp/aOBiTCBhjAOBgNVHQ8BAf8EBAMCB4AwEwYDVR0lBAwwCgYIKwYBBQUH
AwEwHQYDVR0OBBYEFCzFmyjN22vAkiMSDkys/IQMLHPwMB8GA1UdIwQYMBaAFA0Z
cQIkyUrF3bNf8wpwtafOdqPhMB8GA1UdEQQYMBaGFGh0dHA6Ly9ldmlsLmV4YW1w
bGUvMAoGCCqGSM49BAMCA0kAMEYCIQDfnBh4no7WjFCPSE1D0re19qqhn4htuJ9c
xCNiWOh0cwIhAKjo7M/PBJdtX6b/xenAi/BaPDE8PZssAuN7hx9vSp2W
-----END CERTIFICATE-----`,
	"uri_p0": `-----BEGIN CERTIFICATE-----
MIIBtDCCAVmgAwIBAgICEgAwCgYIKoZIzj0EAwIwGzEZMBcGA1UEAwwQTkMgVVJJ
IFBlcm1pdHRlZDAgFw0yMDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowDzEN
MAsGA1UEAwwEbGVhZjBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABIWHwCL38Zso
RtngVSEG8JMKjVXR+okKt/t7BsGFoJH2caOfYXTKlt8baJMzez1F1btiJCD0MYco
lKTmsM/fdqejgZYwgZMwDgYDVR0PAQH/BAQDAgeAMBMGA1UdJQQMMAoGCCsGAQUF
BwMBMB0GA1UdDgQWBBTVfSx73H6tYjPflRWiRG/80Qx/FTAfBgNVHSMEGDAWgBTh
w1c0DZuX4mHPgMkDJiw/VP9RRTAsBgNVHREEJTAjhiFodHRwOi8vZXZpbC5leGFt
cGxlL0Bob3N0LmV4YW1wbGUwCgYIKoZIzj0EAwIDSQAwRgIhAMA7UmvqSgPm8zlN
4F18znl7grPuHPogSEPCxQbwZIiNAiEArrDuppYVtnxC/M+pqvgD3ZzXHODG5w7h
YGXFSYJbJ7M=
-----END CERTIFICATE-----`,
	"uri_p1": `-----BEGIN CERTIFICATE-----
MIIBqjCCAVCgAwIBAgICEgEwCgYIKoZIzj0EAwIwGzEZMBcGA1UEAwwQTkMgVVJJ
IFBlcm1pdHRlZDAgFw0yMDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowDzEN
MAsGA1UEAwwEbGVhZjBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABLwMeSMvrPFY
IYGsfBCq4hq+7p6uPVh03Uvuc+Oe6G3Z2/8f7nDxaverDtocdJSBBFG1DV8EesWX
QF+pRrYniVejgY0wgYowDgYDVR0PAQH/BAQDAgeAMBMGA1UdJQQMMAoGCCsGAQUF
BwMBMB0GA1UdDgQWBBSNNwCTeC3+1zMnozULhZxrjjH0ajAfBgNVHSMEGDAWgBTh
w1c0DZuX4mHPgMkDJiw/VP9RRTAjBgNVHREEHDAahhhodHRwOi8vaG9zdC5leGFt
cGxlL3g6ODAwCgYIKoZIzj0EAwIDSAAwRQIhALBcnhIMRyYYLPVB0N95ZMNuFjKA
bt4J9r+7/FEPegFdAiBCMby2kK07Cff3bXK9/byvW0XJsa08lzu9cm+eo63ODw==
-----END CERTIFICATE-----`,
	"uri_p2": `-----BEGIN CERTIFICATE-----
MIIBsjCCAVegAwIBAgICEgIwCgYIKoZIzj0EAwIwGzEZMBcGA1UEAwwQTkMgVVJJ
IFBlcm1pdHRlZDAgFw0yMDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowDzEN
MAsGA1UEAwwEbGVhZjBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABGjxbfqdM7c7
Cl8T2wA82960cCVJ5c/US+tL2DuOoG7/hlOpkQwgZI3nm1jX0A1zbR1BFcVfEXoj
ZPhZzYQ4rtOjgZQwgZEwDgYDVR0PAQH/BAQDAgeAMBMGA1UdJQQMMAoGCCsGAQUF
BwMBMB0GA1UdDgQWBBQ78BaqfEPc+dua8GDn7bafA1fPkDAfBgNVHSMEGDAWgBTh
w1c0DZuX4mHPgMkDJiw/VP9RRTAqBgNVHREEIzAhhh9odHRwOi8vaG9zdC5leGFt
cGxlOjQyOTQ5NjczNzYvMAoGCCqGSM49BAMCA0kAMEYCIQDJs+sFqxgeSfsQUiBl
yPmLIVuFNwONvTFZ9airWApEMgIhAMnkqkKvcyNQukDsfjqCoYO2wpEXOrDjBlC8
IHYMULwn
-----END CERTIFICATE-----`,
	"uri_p3": `-----BEGIN CERTIFICATE-----
MIIBqzCCAVKgAwIBAgICEgMwCgYIKoZIzj0EAwIwGzEZMBcGA1UEAwwQTkMgVVJJ
IFBlcm1pdHRlZDAgFw0yMDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowDzEN
MAsGA1UEAwwEbGVhZjBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABFgzbbqPL3BQ
+PGjldlnwMj3SIibQbN32qJ5wOq2538u1QpGK3QugdCXyMmQYTX9GjUYQiEEcYKx
GTNb8Xpx5TejgY8wgYwwDgYDVR0PAQH/BAQDAgeAMBMGA1UdJQQMMAoGCCsGAQUF
BwMBMB0GA1UdDgQWBBRNxaKaY4Js3/itPOWnOyaCI74TSDAfBgNVHSMEGDAWgBTh
w1c0DZuX4mHPgMkDJiw/VP9RRTAlBgNVHREEHjAchhpodHRwOi8vaG9zdC5leGFt
cGxlOjY1NTM2LzAKBggqhkjOPQQDAgNHADBEAiB2JB+zGBfFsonGVZIZz5tJP/jE
WDCADTUH9ewCvubSGQIgC2mCe0DHPoLUd7zqOCM0uVEj49CQVUF382a9yvRqksk=
-----END CERTIFICATE-----`,
	"uri_p4": `-----BEGIN CERTIFICATE-----
MIIBsDCCAVagAwIBAgICEgQwCgYIKoZIzj0EAwIwGzEZMBcGA1UEAwwQTkMgVVJJ
IFBlcm1pdHRlZDAgFw0yMDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowDzEN
MAsGA1UEAwwEbGVhZjBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABPfVBpMP3R6X
+AjzOw9nUvgfvWmrQzFqFNzxHT/4i5wREu94VGRZnf1gIjIaOGE8tp8iYGzwHjXN
xBh82cWQhu6jgZMwgZAwDgYDVR0PAQH/BAQDAgeAMBMGA1UdJQQMMAoGCCsGAQUF
BwMBMB0GA1UdDgQWBBQtFRtkVnLzHZv3FPI6toFR0evKETAfBgNVHSMEGDAWgBTh
w1c0DZuX4mHPgMkDJiw/VP9RRTApBgNVHREEIjAghh5odHRwOi8vdXNlckBob3N0
LmV4YW1wbGU6NDQzL3AwCgYIKoZIzj0EAwIDSAAwRQIgE74k+wDlcPJyu70VGviV
Wjr8XyBq+FLy4OyZiWCCSsQCIQCkgEh3ftbKHIwYmdFo9pWi5wxh7ytS9+CMZ19g
GaMpvQ==
-----END CERTIFICATE-----`,
	"uri_p5": `-----BEGIN CERTIFICATE-----
MIIBpzCCAU6gAwIBAgICEgUwCgYIKoZIzj0EAwIwGzEZMBcGA1UEAwwQTkMgVVJJ
IFBlcm1pdHRlZDAgFw0yMDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowDzEN
MAsGA1UEAwwEbGVhZjBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABKIzPXfTwPj9
HUscn9nYpzNNCq2eeVpaTUprJt1KIHe22TZnWfMmOxj5JKZcs215+qOfhlFKVrrf
lXf5j4NAKCajgYswgYgwDgYDVR0PAQH/BAQDAgeAMBMGA1UdJQQMMAoGCCsGAQUF
BwMBMB0GA1UdDgQWBBQziNFj2creTF181MbjbJZh8olLmTAfBgNVHSMEGDAWgBTh
w1c0DZuX4mHPgMkDJiw/VP9RRTAhBgNVHREEGjAYhhZodHRwOi8vW2hvc3QuZXhh
bXBsZV0vMAoGCCqGSM49BAMCA0cAMEQCID6xN+plN3/dR+WE2jNYtdc5FFa6Yqgu
nZL314n3pyVKAiAVn0bTtF2dl82ScujJ/CpUGSnDMW5gZJ4c/Im21vY0vg==
-----END CERTIFICATE-----`,
	"uri_p6": `-----BEGIN CERTIFICATE-----
MIIBnDCCAUOgAwIBAgICEgYwCgYIKoZIzj0EAwIwGzEZMBcGA1UEAwwQTkMgVVJJ
IFBlcm1pdHRlZDAgFw0yMDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowDzEN
MAsGA1UEAwwEbGVhZjBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABLPV04MR3Woi
5o7UBeft5pPOWPdV2iJrbPUjszU0JD33oOsl320qZWu+GCrlzBO2k6ykiKx6/E6u
6D337LpXYB2jgYAwfjAOBgNVHQ8BAf8EBAMCB4AwEwYDVR0lBAwwCgYIKwYBBQUH
AwEwHQYDVR0OBBYEFLj4DV8o7CrTjxQyzz4XJnOhJaVyMB8GA1UdIwQYMBaAFOHD
VzQNm5fiYc+AyQMmLD9U/1FFMBcGA1UdEQQQMA6GDGhvc3QuZXhhbXBsZTAKBggq
hkjOPQQDAgNHADBEAiBQ2MoLbonGZdfN7rXbkoTEk3hGEdi4ujaFvbIKX4jiPQIg
EBjHWT3OdWUzZ9P8BRHn12OU6fb58eJMMsFiSxij2JA=
-----END CERTIFICATE-----`,
	"rel_multi": `-----BEGIN CERTIFICATE-----
MIIB4DCCAYagAwIBAgICEwAwCgYIKoZIzj0EAwIwFTETMBEGA1UEAwwKVGVzdCBJ
bnRlcjAgFw0yMDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowFzEVMBMGA1UE
AwwMbGVhZi5leGFtcGxlMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAE5y50xiz7
70wpeSnn2gpHT50vUYDkLGHxXLCLh89WIxQgU4JOk5plECD84+W/H292LITylfJ2
CWLgszh+c8tSHKOBwTCBvjAOBgNVHQ8BAf8EBAMCB4AwEwYDVR0lBAwwCgYIKwYB
BQUHAwEwHQYDVR0OBBYEFC9knjvv+lveLCGn1eu/nR3uNomxMB8GA1UdIwQYMBaA
FOJTdL7NKpvKO8TimzZfXRdHYATuMBcGA1UdEQQQMA6CDGxlYWYuZXhhbXBsZTA+
BgNVHR8ENzA1MDOgMaAvpC0wKzETMBEGA1UEAwwKVGVzdCBJbnRlcjEUMAgGA1UE
CwwBYTAIBgNVBAoMAWIwCgYIKoZIzj0EAwIDSAAwRQIhAJZ2f7nMbVEVr7+Xf83S
p25K1NfNbehSavodcMQyyLagAiBxLMWvtez8vPrGoEMPX9gVIAn3SzLL/cLxe2dr
VJM5OQ==
-----END CERTIFICATE-----`,
	"rel_single": `-----BEGIN CERTIFICATE-----
MIIB4jCCAYigAwIBAgICEwEwCgYIKoZIzj0EAwIwFTETMBEGA1UEAwwKVGVzdCBJ
bnRlcjAgFw0yMDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowFzEVMBMGA1UE
AwwMbGVhZi5leGFtcGxlMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAE9VJgAHmp
o3HjPFm25Dqe03KGZy5v3vLt+A0dz3nJHamg4LWnGezhbHs6gQv0zCeG8XSxtti4
mqze6BfqipTEIqOBwzCBwDAOBgNVHQ8BAf8EBAMCB4AwEwYDVR0lBAwwCgYIKwYB
BQUHAwEwHQYDVR0OBBYEFMdEs9DU5//Y2GZmXTpVsY1ESL6PMB8GA1UdIwQYMBaA
FOJTdL7NKpvKO8TimzZfXRdHYATuMBcGA1UdEQQQMA6CDGxlYWYuZXhhbXBsZTBA
BgNVHR8EOTA3MDWgM6AxpC8wLTETMBEGA1UEAwwKVGVzdCBJbnRlcjEKMAgGA1UE
CwwBYTEKMAgGA1UECgwBYjAKBggqhkjOPQQDAgNIADBFAiEA3S/Idgwd0BlE9uHp
XekSK5R1Zur4M04JV8ftzPhR+CYCIBYjTE44Etp4+IaZH/3d8Sn8kR3Tqy00itpE
T3E7hDLk
-----END CERTIFICATE-----`,
	"pol_0": `-----BEGIN CERTIFICATE-----
MIIBvzCCAWSgAwIBAgICFAAwCgYIKoZIzj0EAwIwFTETMBEGA1UEAwwKVGVzdCBJ
bnRlcjAgFw0yMDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowFzEVMBMGA1UE
AwwMbGVhZi5leGFtcGxlMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEHAF3BYCM
USPkJOpK42+7aEJADsUNBmjDfTgrlcJfdG1MIdU8J7oP3dOt7FLUU8W+BO6OYvWh
1RAozhkc2poyRqOBnzCBnDAOBgNVHQ8BAf8EBAMCB4AwEwYDVR0lBAwwCgYIKwYB
BQUHAwEwHQYDVR0OBBYEFNk9qpZlRlnY9dWE7+a63gp3a5SNMB8GA1UdIwQYMBaA
FOJTdL7NKpvKO8TimzZfXRdHYATuMBcGA1UdEQQQMA6CDGxlYWYuZXhhbXBsZTAc
BgNVHSAEFTATMBEGAyoDBDAKMAgGAioDAQIAADAKBggqhkjOPQQDAgNJADBGAiEA
t/4iqoDKTBb29R8A6Us6JAeiMbBXWNo0v5JmHi+rqowCIQCwpHhDljn9zGxSPm4M
S1zcWD5AF+1NRUX+Dg6QwndBtA==
-----END CERTIFICATE-----`,
	"pol_1": `-----BEGIN CERTIFICATE-----
MIIBvTCCAWOgAwIBAgICFAEwCgYIKoZIzj0EAwIwFTETMBEGA1UEAwwKVGVzdCBJ
bnRlcjAgFw0yMDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowFzEVMBMGA1UE
AwwMbGVhZi5leGFtcGxlMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEDQsX04+K
W1Zu3i1O8SLfy0TwrPsWobnVT11srjkasEE0CPNPXYWdihAqIFbZKNSfl29rOhQA
4hZSwf+WatKGXKOBnjCBmzAOBgNVHQ8BAf8EBAMCB4AwEwYDVR0lBAwwCgYIKwYB
BQUHAwEwHQYDVR0OBBYEFGhVmMfXJhXpZ0LjnIXpoK/Vcc31MB8GA1UdIwQYMBaA
FOJTdL7NKpvKO8TimzZfXRdHYATuMBcGA1UdEQQQMA6CDGxlYWYuZXhhbXBsZTAb
BgNVHSAEFDASMBAGAyoDBDAJMAcGAioDBQEAMAoGCCqGSM49BAMCA0gAMEUCIQDs
1AqjToamJfyjgnqUoyCaaJc6yoQ6eqyMylHAkO1KWQIge5Pho7F5D1qYG7Mpte0q
LE9N1wWKb/E3KkxHl6tDXwg=
-----END CERTIFICATE-----`,
	"pol_2": `-----BEGIN CERTIFICATE-----
MIIBwzCCAWqgAwIBAgICFAIwCgYIKoZIzj0EAwIwFTETMBEGA1UEAwwKVGVzdCBJ
bnRlcjAgFw0yMDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowFzEVMBMGA1UE
AwwMbGVhZi5leGFtcGxlMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEtKLfVweS
caqZWaWw1IL1wlnfV8a7lQPQsANcy29GFy4nhluIjB2Kd+hhTQvIuhVKjgIMc0/G
25z3jc2zPsmv46OBpTCBojAOBgNVHQ8BAf8EBAMCB4AwEwYDVR0lBAwwCgYIKwYB
BQUHAwEwHQYDVR0OBBYEFAM4jT9Dp/qWQGyMsQo5hKk2sUGJMB8GA1UdIwQYMBaA
FOJTdL7NKpvKO8TimzZfXRdHYATuMBcGA1UdEQQQMA6CDGxlYWYuZXhhbXBsZTAi
BgNVHSAEGzAZMBcGAyoDBDAQMA4GCSsGAQUFBwKAARYBeDAKBggqhkjOPQQDAgNH
ADBEAiA6ddKQmhw7lJF7+Qb07PRROovq0nqdg41Zfy4GvABEjQIgQztyquek7yPK
aprqLSNrUQNxSQvldb+DAsaZmVu+qNg=
-----END CERTIFICATE-----`,
	"pol_3": `-----BEGIN CERTIFICATE-----
MIIBwzCCAWmgAwIBAgICFAMwCgYIKoZIzj0EAwIwFTETMBEGA1UEAwwKVGVzdCBJ
bnRlcjAgFw0yMDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowFzEVMBMGA1UE
AwwMbGVhZi5leGFtcGxlMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAER2ovOs89
fzxHCweBviC7LcQ5MI4T/FPHLFdCbqHNyqa9IF4dS+hGdUVeBbFWkxN9WnqJBrzc
vCDoXGFf9O39jKOBpDCBoTAOBgNVHQ8BAf8EBAMCB4AwEwYDVR0lBAwwCgYIKwYB
BQUHAwEwHQYDVR0OBBYEFLEt5uBt1WlSRqKnCnuqw9LcUJWUMB8GA1UdIwQYMBaA
FOJTdL7NKpvKO8TimzZfXRdHYATuMBcGA1UdEQQQMA6CDGxlYWYuZXhhbXBsZTAh
BgNVHSAEGjAYMBYGAyoDBBAPMA0GCCsGAQUFBwIBFgF4MAoGCCqGSM49BAMCA0gA
MEUCIF1hP/rLpTE0GAK6faSh5WR08EDirMFFOtsdy2Lb5Ne2AiEAmqgaVOCYEciC
toUDPXRG0WGlK0pQ0Hq29/t/5YxTBow=
-----END CERTIFICATE-----`,
	"pol_4": `-----BEGIN CERTIFICATE-----
MIIBxDCCAWmgAwIBAgICFAQwCgYIKoZIzj0EAwIwFTETMBEGA1UEAwwKVGVzdCBJ
bnRlcjAgFw0yMDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowFzEVMBMGA1UE
AwwMbGVhZi5leGFtcGxlMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEv5hihAy7
L6SUsRAb3/Wr9tuFVza3bEmODnnslm7ls5I8eoamP0OuzFTTWuggRLtQfpMKC4KW
Y4A0o3E59+Kf2KOBpDCBoTAOBgNVHQ8BAf8EBAMCB4AwEwYDVR0lBAwwCgYIKwYB
BQUHAwEwHQYDVR0OBBYEFGnqL0TjoY6rmVAf7k49Y7o6IrsjMB8GA1UdIwQYMBaA
FOJTdL7NKpvKO8TimzZfXRdHYATuMBcGA1UdEQQQMA6CDGxlYWYuZXhhbXBsZTAh
BgNVHSAEGjAYMBYGAyoDBDAPMA0GCCsGAQUFBwIBFgF4MAoGCCqGSM49BAMCA0kA
MEYCIQDnJwlh2u4pe4hUsnOvmg4sWG1ca2WCTDD2TMvanRfxjQIhANJcsNpGJqg7
wZfqAg7e5/TF+mEUuTSJX5OVsIjcsv/E
-----END CERTIFICATE-----`,
	"pol_inter": `-----BEGIN CERTIFICATE-----
MIIBqzCCAVGgAwIBAgIBBjAKBggqhkjOPQQDAjAUMRIwEAYDVQQDDAlUZXN0IFJv
b3QwIBcNMjAwMTAxMDAwMDAwWhgPMjEyMDAxMDEwMDAwMDBaMBcxFTATBgNVBAMM
DFBvbGljeSBJbnRlcjBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABIeCNPPo5jHW
CK0uipZEEoqMyKPll5a+kU1WRckyLDhO0wlLbIia7HI9UZ+xIkPlI2XQ9vEk5PxT
I+VBwUwszJujgY4wgYswDwYDVR0TAQH/BAUwAwEB/zAOBgNVHQ8BAf8EBAMCAQYw
HQYDVR0OBBYEFBCCqmXOzgi2YXyELTydBH28mEeTMB8GA1UdIwQYMBaAFDiuKkXt
Ke6nP4/dXQ7Lk3kzbmzVMBEGA1UdIAQKMAgwBgYEVR0gADAVBgNVHSEEDjAMMAoG
AyoDBAYDKoAFMAoGCCqGSM49BAMCA0gAMEUCIQC7MoyFA/MbprvSuFGt5j6Jw7M4
bRx0tU/P6H/hO2j9fwIgQU+x5V63QLmsMI6DQW+8fpBdctmHs/uKcZDWiavsqY8=
-----END CERTIFICATE-----`,
	"pol_leaf": `-----BEGIN CERTIFICATE-----
MIIBtDCCAVqgAwIBAgICFBAwCgYIKoZIzj0EAwIwFzEVMBMGA1UEAwwMUG9saWN5
IEludGVyMCAXDTIwMDEwMTAwMDAwMFoYDzIxMjAwMTAxMDAwMDAwWjAXMRUwEwYD
VQQDDAxsZWFmLmV4YW1wbGUwWTATBgcqhkjOPQIBBggqhkjOPQMBBwNCAAR4f1BT
eDdqBkxI+08XDcgxOZcnQb91eLHAP/FOxooJVaSls7CXoL6xNgjisC7jyq2niJj1
SgXl37tcB6pzs2yUo4GTMIGQMA4GA1UdDwEB/wQEAwIHgDATBgNVHSUEDDAKBggr
BgEFBQcDATAdBgNVHQ4EFgQUy+8uoESUPr1CR3dpTsaGZd/5G4wwHwYDVR0jBBgw
FoAUEIKqZc7OCLZhfIQtPJ0EfbyYR5MwFwYDVR0RBBAwDoIMbGVhZi5leGFtcGxl
MBAGA1UdIAQJMAcwBQYDKgMEMAoGCCqGSM49BAMCA0gAMEUCIBYqByPIb98Po7GI
RkOxpgqQlX1ipImS0GP0T/4iqy2lAiEAvjyVgRvB+e16KB2diPThVjB6dc/PbGzb
obhvJyphMkc=
-----END CERTIFICATE-----`,
	"gn_0": `-----BEGIN CERTIFICATE-----
MIIBrjCCAVSgAwIBAgICFQAwCgYIKoZIzj0EAwIwFTETMBEGA1UEAwwKVGVzdCBJ
bnRlcjAgFw0yMDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowHTEbMBkGA1UE
AwwSdmljdGltLmV4YW1wbGUuY29tMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAE
hi1QcfyiELm0zsEEOnATqpIr31hqzejWjBIJymikpLnKlJL43DfIp/1iQsq1D1W7
WSG26498thH4jLDO1P1f46OBiTCBhjAOBgNVHQ8BAf8EBAMCB4AwEwYDVR0lBAww
CgYIKwYBBQUHAwEwHQYDVR0OBBYEFA3bSuSU7EBR2nMq4s6oZoiqZuMyMB8GA1Ud
IwQYMBaAFOJTdL7NKpvKO8TimzZfXRdHYATuMB8GA1UdEQQYMBalAIISdmljdGlt
LmV4YW1wbGUuY29tMAoGCCqGSM49BAMCA0gAMEUCIQDgfAv03hAb+nXYkGWtuBFT
z91CT6uD6Y86nmq0aSsbJwIgE0R4Y3kpHwL600u7J3utoy3jEmYBt69oUtDTy2oZ
27E=
-----END CERTIFICATE-----`,
	"gn_1": `-----BEGIN CERTIFICATE-----
MIIBrjCCAVSgAwIBAgICFQEwCgYIKoZIzj0EAwIwFTETMBEGA1UEAwwKVGVzdCBJ
bnRlcjAgFw0yMDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowHTEbMBkGA1UE
AwwSdmljdGltLmV4YW1wbGUuY29tMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAE
vxuLarc9ANfJJ7UIrqKJA2mU6T/E8k8SLBo+G7T/mxICHEbxOpMKhxl7qcR8NVT3
gZ2Sijd0LfJ37fv/KSUqJ6OBiTCBhjAOBgNVHQ8BAf8EBAMCB4AwEwYDVR0lBAww
CgYIKwYBBQUHAwEwHQYDVR0OBBYEFLngK2DHB995Ypzg2b+NSnxoyZKiMB8GA1Ud
IwQYMBaAFOJTdL7NKpvKO8TimzZfXRdHYATuMB8GA1UdEQQYMBaIAIISdmljdGlt
LmV4YW1wbGUuY29tMAoGCCqGSM49BAMCA0gAMEUCIQDl+W314wXK3j28NQdkCJjp
FAtyRGVTn5K96zfFGXAuDAIgDF9PqqhQbu1aZpyImkb6pY0XJiXVTp9ZsAc+D2H+
b3U=
-----END CERTIFICATE-----`,
	"gn_2": `-----BEGIN CERTIFICATE-----
MIIBrzCCAVagAwIBAgICFQIwCgYIKoZIzj0EAwIwFTETMBEGA1UEAwwKVGVzdCBJ
bnRlcjAgFw0yMDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowHTEbMBkGA1UE
AwwSdmljdGltLmV4YW1wbGUuY29tMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAE
vGHD2d1XZDMcslaMIvSrylrIXbav5Nbwe/HklqXRuaBb6cM+oBPhCW51+n/+8vK7
m4H9QdI8qxvhH8bba54146OBizCBiDAOBgNVHQ8BAf8EBAMCB4AwEwYDVR0lBAww
CgYIKwYBBQUHAwEwHQYDVR0OBBYEFNPhmrKKZJvrF/udMtqmUKIZv7/9MB8GA1Ud
IwQYMBaAFOJTdL7NKpvKO8TimzZfXRdHYATuMCEGA1UdEQQaMBiIAiqAghJ2aWN0
aW0uZXhhbXBsZS5jb20wCgYIKoZIzj0EAwIDRwAwRAIgTYAQ+duMBQwzRylc8XmG
+fLGxNdTvbHQp9YU2h0MlKUCIEewHdnWoGUwcYRvCjrHrReelrO9sKlNN6xE+/F6
I3h1
-----END CERTIFICATE-----`,
	"gn_3": `-----BEGIN CERTIFICATE-----
MIIBsTCCAVegAwIBAgICFQMwCgYIKoZIzj0EAwIwFTETMBEGA1UEAwwKVGVzdCBJ
bnRlcjAgFw0yMDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowHTEbMBkGA1UE
AwwSdmljdGltLmV4YW1wbGUuY29tMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAE
bOLy5Si2MSN0AGPOY56ucnTv7ciqh3Y+9EqV+XqEHYBoaKPlVW1PKG8WNgGSL9Ri
sqPxnz9pCKlQSplZmyFuNqOBjDCBiTAOBgNVHQ8BAf8EBAMCB4AwEwYDVR0lBAww
CgYIKwYBBQUHAwEwHQYDVR0OBBYEFD8ZxrnwLiCGLj2qh+3+IgiWvUaLMB8GA1Ud
IwQYMBaAFOJTdL7NKpvKO8TimzZfXRdHYATuMCIGA1UdEQQbMBmoAyoDBIISdmlj
dGltLmV4YW1wbGUuY29tMAoGCCqGSM49BAMCA0gAMEUCIFtz+1wBIdzKQJ47cfs/
CJ3FvKG3ve2FYJprdEuxvA+SAiEAj6Umw/aCMuM2NjzQcC4hKCLzZG2N66qMkg4t
vRnxl7U=
-----END CERTIFICATE-----`,
	"gn_4": `-----BEGIN CERTIFICATE-----
MIIBrjCCAVWgAwIBAgICFQQwCgYIKoZIzj0EAwIwFTETMBEGA1UEAwwKVGVzdCBJ
bnRlcjAgFw0yMDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowHTEbMBkGA1UE
AwwSdmljdGltLmV4YW1wbGUuY29tMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAE
Nu3GcZeI7U1FNCe+UTWQgYZwMb/cnafQa2vNYUW2I6jO3q8jFfVauk9J5uIgfOgJ
0wKk+36JaQz+u9ExDcANEaOBijCBhzAOBgNVHQ8BAf8EBAMCB4AwEwYDVR0lBAww
CgYIKwYBBQUHAwEwHQYDVR0OBBYEFEo4gchk+tVxZWRVSQT5e6sUHY02MB8GA1Ud
IwQYMBaAFOJTdL7NKpvKO8TimzZfXRdHYATuMCAGA1UdEQQZMBeLAWGCEnZpY3Rp
bS5leGFtcGxlLmNvbTAKBggqhkjOPQQDAgNHADBEAiBoA+Wt+dmp0/P2O2Ov8V1Y
FfCxEyKIWFHJmmkXK6PbEAIgNWgbG2IU9X+DE28VeH99PndD8biLyFG10+i+NJqR
B5k=
-----END CERTIFICATE-----`,
	"gn_inter": `-----BEGIN CERTIFICATE-----
MIIBkDCCATagAwIBAgIBBzAKBggqhkjOPQQDAjAUMRIwEAYDVQQDDAlUZXN0IFJv
b3QwIBcNMjAwMTAxMDAwMDAwWhgPMjEyMDAxMDEwMDAwMDBaMBQxEjAQBgNVBAMM
CUVESSBJbnRlcjBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABJ+c0tAj18ni/hge
HvxK3V+p0Q8Qu7bC8cGH9wI9oNyPKbNCNI33OsPe+HEGfOnQP0fbIBKW03PZazwt
Ra8ESFSjdzB1MA8GA1UdEwEB/wQFMAMBAf8wDgYDVR0PAQH/BAQDAgEGMB0GA1Ud
DgQWBBQ7xVqezK9yxj5C2b5WyPUoP/Rq/DAfBgNVHSMEGDAWgBQ4ripF7Snupz+P
3V0Oy5N5M25s1TASBgNVHR4BAf8ECDAGoQQwAqUAMAoGCCqGSM49BAMCA0gAMEUC
IQD3yup/m483fbjEvT51MGx2czP66s11q60yHSnEeCfAxQIgNqujK10btJUZYiv4
jjLDPeYNnS7/FYRSm/fatCYbHTU=
-----END CERTIFICATE-----`,
	"gn_leaf": `-----BEGIN CERTIFICATE-----
MIIBnjCCAUSgAwIBAgICFRAwCgYIKoZIzj0EAwIwFDESMBAGA1UEAwwJRURJIElu
dGVyMCAXDTIwMDEwMTAwMDAwMFoYDzIxMjAwMTAxMDAwMDAwWjAXMRUwEwYDVQQD
DAxsZWFmLmV4YW1wbGUwWTATBgcqhkjOPQIBBggqhkjOPQMBBwNCAASMGH0UMZu0
ejuqZ55nxtXdFU1xs68CnwJWVBJeKh9Rrju//GxpCmhOaCobB3azir/mmqykiMin
SLK4/nDRT7uno4GAMH4wDgYDVR0PAQH/BAQDAgeAMBMGA1UdJQQMMAoGCCsGAQUF
BwMBMB0GA1UdDgQWBBRVSWnUAtGy0CE5B8l8rIYx4zjnoTAfBgNVHSMEGDAWgBQ7
xVqezK9yxj5C2b5WyPUoP/Rq/DAXBgNVHREEEDAOggxsZWFmLmV4YW1wbGUwCgYI
KoZIzj0EAwIDSAAwRQIgIFY0o3/zEtmS+e5U8OQ1DXFAFGlXp9Z+rvtompratBYC
IQCBfPG5FbvIq+kPfvueuW4lhSTbO7FqbN/wW4dy9sx05Q==
-----END CERTIFICATE-----`,
	"gn_edi_ok": `-----BEGIN CERTIFICATE-----
MIIBtzCCAV2gAwIBAgICFREwCgYIKoZIzj0EAwIwFTETMBEGA1UEAwwKVGVzdCBJ
bnRlcjAgFw0yMDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowFzEVMBMGA1UE
AwwMbGVhZi5leGFtcGxlMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEK0zvt27E
qlPBIk27KSjUzDpA0tM5fi+bNuPDMk/FKuEXdJOWvpc5jmgwq5q+5fqJJ/HLZnGX
aDme8Ga/eIwjf6OBmDCBlTAOBgNVHQ8BAf8EBAMCB4AwEwYDVR0lBAwwCgYIKwYB
BQUHAwEwHQYDVR0OBBYEFKe4IWrm+PIPmgvKg1XclL7UNv9HMB8GA1UdIwQYMBaA
FOJTdL7NKpvKO8TimzZfXRdHYATuMC4GA1UdEQQnMCWlFaAKDAhhc3NpZ25lcqEH
DAVwYXJ0eYIMbGVhZi5leGFtcGxlMAoGCCqGSM49BAMCA0gAMEUCIQDHwkKD8bNc
8F2xta97aDDpOycR6PAFnI8B9msrQ+FzUAIgRYRe2E3XLzz70AbdIJb2Wfw1Qjf0
McNGt+8yS8taJeQ=
-----END CERTIFICATE-----`,
	"nc_email": `-----BEGIN CERTIFICATE-----
MIIBpDCCAUmgAwIBAgIBCDAKBggqhkjOPQQDAjAUMRIwEAYDVQQDDAlUZXN0IFJv
b3QwIBcNMjAwMTAxMDAwMDAwWhgPMjEyMDAxMDEwMDAwMDBaMBkxFzAVBgNVBAMM
Dk5DIEVtYWlsIEludGVyMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAECoJlht4F
X/ENu9x40NMiRobQJFL1TveZeSjFTpE6X+wURqzD5wTIABvLQjk898naNRnvPiPS
F/LdXRTurM7IbqOBhDCBgTAPBgNVHRMBAf8EBTADAQH/MA4GA1UdDwEB/wQEAwIB
BjAdBgNVHQ4EFgQUp9sLxgSX6V18F2j7lAFl1WGOzU4wHwYDVR0jBBgwFoAUOK4q
Re0p7qc/j91dDsuTeTNubNUwHgYDVR0eAQH/BBQwEqEQMA6BDGV2aWwuZXhhbXBs
ZTAKBggqhkjOPQQDAgNJADBGAiEAlUy/i/ctoEQ8lCcKmc+OtHJYpliM/72H5xa6
B66gduICIQDzNxgiJBDABpu8sAWjzQ4hqvnOFhb81Vsirv2aqWDbjg==
-----END CERTIFICATE-----`,
	"smtp_leaf": `-----BEGIN CERTIFICATE-----
MIIBwTCCAWegAwIBAgICFgAwCgYIKoZIzj0EAwIwGTEXMBUGA1UEAwwOTkMgRW1h
aWwgSW50ZXIwIBcNMjAwMTAxMDAwMDAwWhgPMjEyMDAxMDEwMDAwMDBaMA8xDTAL
BgNVBAMMBGxlYWYwWTATBgcqhkjOPQIBBggqhkjOPQMBBwNCAAQabJ+t9Y7u9CrJ
PXhVvsxsh+61faNdcImLHtqKhgJJezBi40kAV88ETUrjSS6zmhW0TTKKmpylRk+t
MQi7mcc6o4GmMIGjMA4GA1UdDwEB/wQEAwIHgDATBgNVHSUEDDAKBggrBgEFBQcD
ATAdBgNVHQ4EFgQUzlCBLfMh8H52FV/ImX35Xwc8vpQwHwYDVR0jBBgwFoAUp9sL
xgSX6V18F2j7lAFl1WGOzU4wPAYDVR0RBDUwM6AjBggrBgEFBQcICaAXLBUEBXVz
ZXJABAxldmlsLmV4YW1wbGWCDGxlYWYuZXhhbXBsZTAKBggqhkjOPQQDAgNIADBF
AiEAtJsqeZb3ZAJK5rhZLmjZmOzyF5SWNYMTcoAGh2cHwlwCIGT2j4BxbLN4180l
KsVKrG9CDwFx2DHirfWPpkr6k0Yw
-----END CERTIFICATE-----`,
	"empty_rdn": `-----BEGIN CERTIFICATE-----
MIIBrzCCAVWgAwIBAgICFwAwCgYIKoZIzj0EAwIwFTETMBEGA1UEAwwKVGVzdCBJ
bnRlcjAgFw0yMDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowJzEMMAoGA1UE
CgwDT3JnMQAxFTATBgNVBAMMDGxlYWYuZXhhbXBsZTBZMBMGByqGSM49AgEGCCqG
SM49AwEHA0IABKwX1YvvabpAxWdbikHG4zueXyOG9BvcEZkLbuJsW/HVzRKxOCan
0eHK07++W+aULy7jWOE6r5gTtxeoqVgdXvWjgYAwfjAOBgNVHQ8BAf8EBAMCB4Aw
EwYDVR0lBAwwCgYIKwYBBQUHAwEwHQYDVR0OBBYEFBBZ9+s6ts/oE9w21U3L6Pft
OjiYMB8GA1UdIwQYMBaAFOJTdL7NKpvKO8TimzZfXRdHYATuMBcGA1UdEQQQMA6C
DGxlYWYuZXhhbXBsZTAKBggqhkjOPQQDAgNIADBFAiEAkhaVr5VGVFKgkSRZfhl1
5zKrFFB0arpS4tFv8gCGoBcCIHtE8jvpNunw7dbi6AbC5aNTMrl0RXwVFHVizrwe
xwFI
-----END CERTIFICATE-----`,
	"prim_san": `-----BEGIN CERTIFICATE-----
MIIBlzCCAT2gAwIBAgICFwEwCgYIKoZIzj0EAwIwFTETMBEGA1UEAwwKVGVzdCBJ
bnRlcjAgFw0yMDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowDzENMAsGA1UE
AwwEbGVhZjBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABOn/XNrnSnzOt7hcK9Aj
mwyDu0zNRG0A0LGfMlCn+Cdqi1y/K1aOkK6Lf/gR12URBhDeqE3Z3D8Ab/MDKRRl
2lGjgYAwfjAOBgNVHQ8BAf8EBAMCB4AwEwYDVR0lBAwwCgYIKwYBBQUHAwEwHQYD
VR0OBBYEFKvysZkmdCiAzhEH9R530v3cboMVMB8GA1UdIwQYMBaAFOJTdL7NKpvK
O8TimzZfXRdHYATuMBcGA1UdEQQQEA6CDHByaW0uZXhhbXBsZTAKBggqhkjOPQQD
AgNIADBFAiBC5CXTwGeHRFweoQhl33aqD0u9jt9VZxI8GLWzJStNMQIhAMS21ARn
MDW4/qptf8A+7TQXKoFENgrJjXI8CZrQ05ou
-----END CERTIFICATE-----`,
	"cons_san": `-----BEGIN CERTIFICATE-----
MIIBnDCCAUKgAwIBAgICFwIwCgYIKoZIzj0EAwIwFTETMBEGA1UEAwwKVGVzdCBJ
bnRlcjAgFw0yMDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowDzENMAsGA1UE
AwwEbGVhZjBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABGIvqJPwggoubOGSLYHl
eGG+9zI+9x72NGHWjUEddPploaEhkIaS/5HnfwYa8npA4Ra6kBxGeKu+fCU6IojV
9lmjgYUwgYIwDgYDVR0PAQH/BAQDAgeAMBMGA1UdJQQMMAoGCCsGAQUFBwMBMB0G
A1UdDgQWBBS6/+396WJIKtaYJvSIT9Y3uVT7CTAfBgNVHSMEGDAWgBTiU3S+zSqb
yjvE4ps2X10XR2AE7jAbBgNVHREEFDASohAWBWNvbnMuFgdleGFtcGxlMAoGCCqG
SM49BAMCA0gAMEUCIFCU5lFiSm8jyZHRrHuKHyEn0Y3IZ4q1zWaT8sTXQRFQAiEA
r8qyeU3vLk8vgAsFJaVydMwBV4HaVBod7SlJ2yAoW8g=
-----END CERTIFICATE-----`,
	"nc_prim": `-----BEGIN CERTIFICATE-----
MIIBnzCCAUagAwIBAgIBCTAKBggqhkjOPQQDAjAUMRIwEAYDVQQDDAlUZXN0IFJv
b3QwIBcNMjAwMTAxMDAwMDAwWhgPMjEyMDAxMDEwMDAwMDBaMB0xGzAZBgNVBAMM
Ek5DIFByaW1pdGl2ZSBJbnRlcjBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABDBu
P2hNuHuaE1ByTsSTOcLjd31UXt2iBZ8ml/7q30SwxSHPuaDTHjrWgSZ7cm/ne++6
FAP4kLnDVE/FOgKLv4WjfjB8MA8GA1UdEwEB/wQFMAMBAf8wDgYDVR0PAQH/BAQD
AgEGMB0GA1UdDgQWBBQ7NB+Pbu0Y9ocq51l5VOfLvTQnqDAfBgNVHSMEGDAWgBQ4
ripF7Snupz+P3V0Oy5N5M25s1TAZBgNVHR4BAf8EDzANgAswCYIHZXhhbXBsZTAK
BggqhkjOPQQDAgNHADBEAiAFOx4AIf6oXlZcYHbgeajIaqYbbM3x7mTAJP/7uLoA
JAIgQvoCDAy9FlP4dXBKGOsKnEuGuroiOEURQ3ErV4REgHw=
-----END CERTIFICATE-----`,
	"nc_prim_leaf": `-----BEGIN CERTIFICATE-----
MIIBnDCCAUGgAwIBAgICFwMwCgYIKoZIzj0EAwIwHTEbMBkGA1UEAwwSTkMgUHJp
bWl0aXZlIEludGVyMCAXDTIwMDEwMTAwMDAwMFoYDzIxMjAwMTAxMDAwMDAwWjAP
MQ0wCwYDVQQDDARsZWFmMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAE84O+hj44
owy7sFaqOXAaS19bal4EF3JMpxHBqBu59z4AAvhGb6e+pVLUbrichGRZaR7ewqha
ElV1y3HWii2c2KN9MHswDgYDVR0PAQH/BAQDAgeAMBMGA1UdJQQMMAoGCCsGAQUF
BwMBMB0GA1UdDgQWBBTCBFnydsNfUGcWer8bg9P7PONiFTAfBgNVHSMEGDAWgBQ7
NB+Pbu0Y9ocq51l5VOfLvTQnqDAUBgNVHREEDTALgglhLmV4YW1wbGUwCgYIKoZI
zj0EAwIDSQAwRgIhAP4/gph1mG6kNc4ROM4b4kXqFhjn4QJy4wWQhXq+QWqpAiEA
4uiQHMABM720zFF2iTelEgpdqLcZMLQGU9bzekBGq7E=
-----END CERTIFICATE-----`,
	"nc_prim_bad": `-----BEGIN CERTIFICATE-----
MIIBmTCCAT+gAwIBAgICFwQwCgYIKoZIzj0EAwIwHTEbMBkGA1UEAwwSTkMgUHJp
bWl0aXZlIEludGVyMCAXDTIwMDEwMTAwMDAwMFoYDzIxMjAwMTAxMDAwMDAwWjAP
MQ0wCwYDVQQDDARsZWFmMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEVsCPneAT
yVc+mfYuHFAzRiB7F3NWxiKkC2Dc2lPZ3QmrbU4o0NQYMNEKdRX/bW4ebntJJ+kV
VFMDwffZxlini6N7MHkwDgYDVR0PAQH/BAQDAgeAMBMGA1UdJQQMMAoGCCsGAQUF
BwMBMB0GA1UdDgQWBBQ4D3qSdHfyu8TmNfnIxrVvU5uUQzAfBgNVHSMEGDAWgBQ7
NB+Pbu0Y9ocq51l5VOfLvTQnqDASBgNVHREECzAJggdhLm90aGVyMAoGCCqGSM49
BAMCA0gAMEUCIQCNF3CviG6h5VgSm0vfo5cAGVjq/loS9dl08aB/LfLrFAIgL+AL
/bwk3nELMRxhyZOB64NWXy187inFBIhO3pU+acU=
-----END CERTIFICATE-----`,
	"cons_inter": `-----BEGIN CERTIFICATE-----
MIIBgjCCASigAwIBAgIBCjAKBggqhkjOPQQDAjAUMRIwEAYDVQQDDAlUZXN0IFJv
b3QwIBcNMjAwMTAxMDAwMDAwWhgPMjEyMDAxMDEwMDAwMDBaMBoxGDAWBgNVBAMs
DwwEQ29ucwwHICBJTlRFUjBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABL+x1HNA
POEvO0TIfN0Zmka63CExYAlXRjqRW9zwoTrtMIcNMO5NR5Yjcb3j77cWRq24+Hpi
5swLQ7z5+ERA7f6jYzBhMA8GA1UdEwEB/wQFMAMBAf8wDgYDVR0PAQH/BAQDAgEG
MB0GA1UdDgQWBBR9jlT/7SNvRfjPQGQGUuhuvuLagDAfBgNVHSMEGDAWgBQ4ripF
7Snupz+P3V0Oy5N5M25s1TAKBggqhkjOPQQDAgNIADBFAiEA4DDliNO19vUSNwfx
RysEyzfVTtorGAPJINw3i7lVL88CIGhVMVjFAcUOCM4WAW5t6ITNOSrfs+zHvbbw
NEaitnt2
-----END CERTIFICATE-----`,
	"cons_leaf": `-----BEGIN CERTIFICATE-----
MIIBnzCCAUWgAwIBAgICFwUwCgYIKoZIzj0EAwIwFTETMBEGA1UEAwwKY29ucyBp
bnRlcjAgFw0yMDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowFzEVMBMGA1UE
AwwMbGVhZi5leGFtcGxlMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAE5qakjdbl
lhEw/qu0HA4gQ0xt7W3GdBo5axZPaJX+tOPFbSCPTshEKsnZbN3KBP65fXqzWbfg
cVbM5tMVwrbwv6OBgDB+MA4GA1UdDwEB/wQEAwIHgDATBgNVHSUEDDAKBggrBgEF
BQcDATAdBgNVHQ4EFgQUD9wOICY5lR3dVBRW8njUIdipIpMwHwYDVR0jBBgwFoAU
fY5U/+0jb0X4z0BkBlLobr7i2oAwFwYDVR0RBBAwDoIMbGVhZi5leGFtcGxlMAoG
CCqGSM49BAMCA0gAMEUCIQC1dBzzeTHGWT9PLSr534RPjiJ3nGp3ZqJ/gFxWHHCw
GgIgDF63LxeS+Ca01ukYHsvDX+F0CoAOqpwFFwB87mCuavI=
-----END CERTIFICATE-----`,
	"dp_leaf": `-----BEGIN CERTIFICATE-----
MIIBvjCCAWWgAwIBAgICGAAwCgYIKoZIzj0EAwIwFTETMBEGA1UEAwwKVGVzdCBJ
bnRlcjAgFw0yMDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowFzEVMBMGA1UE
AwwMbGVhZi5leGFtcGxlMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEPRt7tFzH
SS3BCDIApxRIgfMNxKSYiknjQKdsbhzWauL7TojZNjfq5jVX3FVi1K0FpkF9zGEB
lA/RhTDEYhVoTKOBoDCBnTAOBgNVHQ8BAf8EBAMCB4AwEwYDVR0lBAwwCgYIKwYB
BQUHAwEwHQYDVR0OBBYEFBmOUmlQj7tVBmVi0ECcX1Qwii97MB8GA1UdIwQYMBaA
FOJTdL7NKpvKO8TimzZfXRdHYATuMBcGA1UdEQQQMA6CDGxlYWYuZXhhbXBsZTAd
BgNVHR8EFjAUMBKgEKAOhgxodHRwOi8veC9jcmwwCgYIKoZIzj0EAwIDRwAwRAIg
WNJugSx39SSMK7yc/X6tkxyIgJunaU41BpmpUKKqGQ0CICSVs+q1PNCYa+DyjYsJ
XW7iJ0z2G9cK5qytN51V4AIb
-----END CERTIFICATE-----`,
	"oid_pad": `-----BEGIN CERTIFICATE-----
MIIBrzCCAVWgAwIBAgICGQAwCgYIKoZIzj0EAwIwFTETMBEGA1UEAwwKVGVzdCBJ
bnRlcjAgFw0yMDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowFzEVMBMGA1UE
AwwMbGVhZi5leGFtcGxlMFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEN+9+08xd
bCTcSfChafPU8ff+1s9xmPS34LCGEuA38j2gTot8o/Gu//OSLaMVHtS3WtyBzJeq
oKCqJPvgqdSg36OBkDCBjTAOBgNVHQ8BAf8EBAMCB4AwEwYDVR0lBAwwCgYIKwYB
BQUHAwEwHQYDVR0OBBYEFLhQLbBzyjwiDZxyBEY0lTSeWsabMB8GA1UdIwQYMBaA
FOJTdL7NKpvKO8TimzZfXRdHYATuMBcGA1UdEQQQMA6CDGxlYWYuZXhhbXBsZTAN
BgRVHYATBAUwAwEB/zAKBggqhkjOPQQDAgNIADBFAiA9HZc/Zi8c9ZgI4hMdaMHc
OtP1vPnNW/gMokOBQG3BbwIhAJ9RE9dqg57UNv+2RE7A6UhP7HIn2o/ODLARq+xr
9efO
-----END CERTIFICATE-----`,
	"short_utc": `-----BEGIN CERTIFICATE-----
MIIBnTCCAUOgAwIBAgICGQEwCgYIKoZIzj0EAwIwFTETMBEGA1UEAwwKVGVzdCBJ
bnRlcjAeFwsyMDAxMDEwMDAwWhgPMjEyMDAxMDEwMDAwMDBaMBcxFTATBgNVBAMM
DGxlYWYuZXhhbXBsZTBZMBMGByqGSM49AgEGCCqGSM49AwEHA0IABOY9s/xu/cuZ
pPaXiDon7XYVphqQb5xiVN6XH36kS7WzwK1ph54r/2mtHDxZz59Mg4AVTor7+xiK
rGScm4bBaQ+jgYAwfjAOBgNVHQ8BAf8EBAMCB4AwEwYDVR0lBAwwCgYIKwYBBQUH
AwEwHQYDVR0OBBYEFP7QZ1KnsPMofliHWWqCDaTGTaNQMB8GA1UdIwQYMBaAFOJT
dL7NKpvKO8TimzZfXRdHYATuMBcGA1UdEQQQMA6CDGxlYWYuZXhhbXBsZTAKBggq
hkjOPQQDAgNIADBFAiB5NZZkRZHaYBwtQXh/s1LwouAkOFYLBq3vk62zVI3iBQIh
AICTvwtQTPx0Ta1YvsLvY3CkCqiN39hTT2VBWeblgAD3
-----END CERTIFICATE-----`,
}

// sslOSSLTestCRLs are the CRLs of the tests, issued by inter.
var sslOSSLTestCRLs = map[string]string{
	"idp_0": `-----BEGIN X509 CRL-----
MIHkMIGLAgEBMAoGCCqGSM49BAMCMBUxEzARBgNVBAMMClRlc3QgSW50ZXIXDTIw
MDEwMTAwMDAwMFoYDzIxMjAwMTAxMDAwMDAwWqBDMEEwHwYDVR0jBBgwFoAU4lN0
vs0qm8o7xOKbNl9dF0dgBO4wCgYDVR0UBAMCAQEwEgYDVR0cAQH/BAgwBqMEAwIH
gDAKBggqhkjOPQQDAgNIADBFAiAQ3BR4d+QvS7KQjdXRvvlY3kPGy0odIy12wJtD
Ib2bqAIhAM0Ywa1kg6GD3V6z+VA+03utkJQzfKrjyHxnbXgZ5dv6
-----END X509 CRL-----`,
	"idp_1": `-----BEGIN X509 CRL-----
MIHmMIGMAgEBMAoGCCqGSM49BAMCMBUxEzARBgNVBAMMClRlc3QgSW50ZXIXDTIw
MDEwMTAwMDAwMFoYDzIxMjAwMTAxMDAwMDAwWqBEMEIwHwYDVR0jBBgwFoAU4lN0
vs0qm8o7xOKbNl9dF0dgBO4wCgYDVR0UBAMCAQEwEwYDVR0cAQH/BAkwB6ACoQCC
Af8wCgYIKoZIzj0EAwIDSQAwRgIhAK8yubwyachPphC3ta6HAklUTN9zpT1EyNIt
Y52wvldrAiEA49xr3i1TT1r/ymdXdQuf8zWDZGRz0tURFZ9Qy7N8oGA=
-----END X509 CRL-----`,
	"idp_2": `-----BEGIN X509 CRL-----
MIHnMIGOAgEBMAoGCCqGSM49BAMCMBUxEzARBgNVBAMMClRlc3QgSW50ZXIXDTIw
MDEwMTAwMDAwMFoYDzIxMjAwMTAxMDAwMDAwWqBGMEQwHwYDVR0jBBgwFoAU4lN0
vs0qm8o7xOKbNl9dF0dgBO4wCgYDVR0UBAMCAQEwFQYDVR0cAQH/BAswCaAHoAWI
AyqAAzAKBggqhkjOPQQDAgNIADBFAiA6EerWh9ZBikepSt6Yq0jsCw3E3VmnxBVv
75gjtbxLAwIhAKH/897QuNbYFyZ4TZ1KWejIhbJ+s33qIwgrDt3VcPVt
-----END X509 CRL-----`,
	"idp_3": `-----BEGIN X509 CRL-----
MIH2MIGeAgEBMAoGCCqGSM49BAMCMBUxEzARBgNVBAMMClRlc3QgSW50ZXIXDTIw
MDEwMTAwMDAwMFoYDzIxMjAwMTAxMDAwMDAwWqBWMFQwHwYDVR0jBBgwFoAU4lN0
vs0qm8o7xOKbNl9dF0dgBO4wCgYDVR0UBAMCAQEwJQYDVR0cAQH/BBswGaAUoBKk
EDAOMQAxCjAIBgNVBAMMAXiCAf8wCgYIKoZIzj0EAwIDRwAwRAIgSgKHnWrwFg5t
M6rN2ppov3cxx2OOtkGxnR6gPrd2Us0CIAC+6OsPL+RdUyEdRYEzLiC/g0AiGtLP
6VMJIMZGx1iY
-----END X509 CRL-----`,
	"idp_4": `-----BEGIN X509 CRL-----
MIHyMIGYAgEBMAoGCCqGSM49BAMCMBUxEzARBgNVBAMMClRlc3QgSW50ZXIXDTIw
MDEwMTAwMDAwMFoYDzIxMjAwMTAxMDAwMDAwWqBQME4wHwYDVR0jBBgwFoAU4lN0
vs0qm8o7xOKbNl9dF0dgBO4wCgYDVR0UBAMCAQEwHwYDVR0cAQH/BBUwE6AOoAym
ChYIaHR0cDovL3iCAf8wCgYIKoZIzj0EAwIDSQAwRgIhAKAA5ZeQve9Vrp4BjtrI
fz8geEK/66g/1m68Ps1MzQWKAiEAk59nMFjDzV83EcCaaOrQmzmYCsft/3+ZkJLn
SCdMuj4=
-----END X509 CRL-----`,
	"certissuer_0": `-----BEGIN X509 CRL-----
MIIBFzCBvwIBATAKBggqhkjOPQQDAjAVMRMwEQYDVQQDDApUZXN0IEludGVyFw0y
MDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowRjBEAgIQABcNMjEwMTAxMDAw
MDAwWjAvMC0GA1UdHQEB/wQjMCGIAyqAA6QaMBgxFjAUBgNVBAMMDVNvbWVib2R5
IEVsc2WgLzAtMB8GA1UdIwQYMBaAFOJTdL7NKpvKO8TimzZfXRdHYATuMAoGA1Ud
FAQDAgEBMAoGCCqGSM49BAMCA0cAMEQCICeRnKnAWh4W7MHnS0E69YjTIRO4pi34
4WptVfLOmeK+AiAw0OoMvgqGm9PfNczbngpjfrDPGe+zTl4VWCVN3tOvcg==
-----END X509 CRL-----`,
	"certissuer_1": `-----BEGIN X509 CRL-----
MIIBIDCBxgIBATAKBggqhkjOPQQDAjAVMRMwEQYDVQQDDApUZXN0IEludGVyFw0y
MDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowTTBLAgIQABcNMjEwMTAxMDAw
MDAwWjA2MDQGA1UdHQEB/wQqMCimChYIaHR0cDovL3ikGjAYMRYwFAYDVQQDDA1T
b21lYm9keSBFbHNloC8wLTAfBgNVHSMEGDAWgBTiU3S+zSqbyjvE4ps2X10XR2AE
7jAKBgNVHRQEAwIBATAKBggqhkjOPQQDAgNJADBGAiEAmeGDXGnyBt3SVIROabgw
RTEMMAj9boOxlc6M1CiPg4MCIQDb2yS515wxostj803jUwZO1knBg8cnnP0fYxtf
jHeHzg==
-----END X509 CRL-----`,
	"certissuer_2": `-----BEGIN X509 CRL-----
MIIBEjCBugIBATAKBggqhkjOPQQDAjAVMRMwEQYDVQQDDApUZXN0IEludGVyFw0y
MDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowQTA/AgIQABcNMjEwMTAxMDAw
MDAwWjAqMCgGA1UdHQEB/wQeMBykGjAYMRYwFAYDVQQDDA1Tb21lYm9keSBFbHNl
oC8wLTAfBgNVHSMEGDAWgBTiU3S+zSqbyjvE4ps2X10XR2AE7jAKBgNVHRQEAwIB
ATAKBggqhkjOPQQDAgNHADBEAiASALqeoFrYEzVAbKT519YWJzRRf0EMily1H0Yu
ZLPeHwIgJ+vMyziZkZ3kA4ZK318oAByT5aIbhibCqKGJF6HKhBI=
-----END X509 CRL-----`,
	"reason_0": `-----BEGIN X509 CRL-----
MIH5MIGgAgEBMAoGCCqGSM49BAMCMBUxEzARBgNVBAMMClRlc3QgSW50ZXIXDTIw
MDEwMTAwMDAwMFoYDzIxMjAwMTAxMDAwMDAwWjAnMCUCAhAAFw0yMTAxMDEwMDAw
MDBaMBAwDgYDVR0VBAcKBQEAAAAIoC8wLTAfBgNVHSMEGDAWgBTiU3S+zSqbyjvE
4ps2X10XR2AE7jAKBgNVHRQEAwIBATAKBggqhkjOPQQDAgNIADBFAiEAxxKfzGuZ
Vdz9voWr0S4hcZjKjn9kLeZHqbRYpfenZtMCIFvIyRUnrFGQSzZCZglt3idBxZRx
LbeRc75r7J7jvn1w
-----END X509 CRL-----`,
	"reason_1": `-----BEGIN X509 CRL-----
MIH0MIGcAgEBMAoGCCqGSM49BAMCMBUxEzARBgNVBAMMClRlc3QgSW50ZXIXDTIw
MDEwMTAwMDAwMFoYDzIxMjAwMTAxMDAwMDAwWjAjMCECAhAAFw0yMTAxMDEwMDAw
MDBaMAwwCgYDVR0VBAMKAQigLzAtMB8GA1UdIwQYMBaAFOJTdL7NKpvKO8TimzZf
XRdHYATuMAoGA1UdFAQDAgEBMAoGCCqGSM49BAMCA0cAMEQCID4l5zxBMUtaj6aO
2UdGDPXjkzdYpjB8WcaatTYNaFFVAiAWzOctZdX8jMoUgCeyX2zCAxbYo+Hhlro5
UKjgD9IwGA==
-----END X509 CRL-----`,
	"reason_2": `-----BEGIN X509 CRL-----
MIH1MIGcAgEBMAoGCCqGSM49BAMCMBUxEzARBgNVBAMMClRlc3QgSW50ZXIXDTIw
MDEwMTAwMDAwMFoYDzIxMjAwMTAxMDAwMDAwWjAjMCECAhAAFw0yMTAxMDEwMDAw
MDBaMAwwCgYDVR0VBAMKAQGgLzAtMB8GA1UdIwQYMBaAFOJTdL7NKpvKO8TimzZf
XRdHYATuMAoGA1UdFAQDAgEBMAoGCCqGSM49BAMCA0gAMEUCIQCX7fYcydmLY9mU
jQ3wYUBEz7UO5NCt1Hrvx5OQ8dyv0AIge6r8sFeSMj3G6OGtPKHCijvyN8C9ZuNN
zqcHRFiJDVQ=
-----END X509 CRL-----`,
	"dp_uri_0": `-----BEGIN X509 CRL-----
MIIBBjCBrgIBATAKBggqhkjOPQQDAjAVMRMwEQYDVQQDDApUZXN0IEludGVyFw0y
MDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowFTATAgIYABcNMjEwMTAxMDAw
MDAwWqBPME0wHwYDVR0jBBgwFoAU4lN0vs0qm8o7xOKbNl9dF0dgBO4wCgYDVR0U
BAMCAQEwHgYDVR0cAQH/BBQwEqAQoA6GDGh0dHA6Ly94L2NybDAKBggqhkjOPQQD
AgNHADBEAiB5y9teQI+IHAETxC0AHcENPbi7Nyt/pm89jkDq0+DUVwIgO8OABXgK
eU8Xt8lP44NfX/VeV7nodd351HRuKHFhFoY=
-----END X509 CRL-----`,
	"dp_uri_1": `-----BEGIN X509 CRL-----
MIIBBzCBrwIBATAKBggqhkjOPQQDAjAVMRMwEQYDVQQDDApUZXN0IEludGVyFw0y
MDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFowFTATAgIYABcNMjEwMTAxMDAw
MDAwWqBQME4wHwYDVR0jBBgwFoAU4lN0vs0qm8o7xOKbNl9dF0dgBO4wCgYDVR0U
BAMCAQEwHwYDVR0cAQH/BBUwE6ARoA+GgQxodHRwOi8veC9jcmwwCgYIKoZIzj0E
AwIDRwAwRAIgRSprukTBhBe/TFK2G15kI2b+SdgBl5igJzMW3rmtPaACIHT+uKP0
cL+1mPYGS44GcCRDo9acQQIv/7vJw4ZYhZNJ
-----END X509 CRL-----`,
	"relative": `-----BEGIN X509 CRL-----
MIH2MIGdAgEBMAoGCCqGSM49BAMCMBUxEzARBgNVBAMMClRlc3QgSW50ZXIXDTIw
MDEwMTAwMDAwMFoYDzIxMjAwMTAxMDAwMDAwWqBVMFMwHwYDVR0jBBgwFoAU4lN0
vs0qm8o7xOKbNl9dF0dgBO4wCgYDVR0UBAMCAQEwJAYDVR0cAQH/BBowGKAWoRQw
CAYDVQQLDAFhMAgGA1UECgwBYjAKBggqhkjOPQQDAgNIADBFAiEAnuxbq9ZrVy8+
YqxYTiVepR/M44722/WEeRCjvnfAJWACICkPB+v0cdkY3RLrEV7Bad+Il3ZK5tRW
le0u0k9WXSGp
-----END X509 CRL-----`,
	"version_constructed": `-----BEGIN X509 CRL-----
MIHRMHkiAwIBATAKBggqhkjOPQQDAjAVMRMwEQYDVQQDDApUZXN0IEludGVyFw0y
MDAxMDEwMDAwMDBaGA8yMTIwMDEwMTAwMDAwMFqgLzAtMB8GA1UdIwQYMBaAFOJT
dL7NKpvKO8TimzZfXRdHYATuMAoGA1UdFAQDAgEBMAoGCCqGSM49BAMCA0gAMEUC
IQCvfZN+L19UL2yoC+OFlvC44jnzb/WotXUmBd0NKyCouAIgek1HzRVP6xGUB2Vq
J5goouLxjzd+n3VwoxTsM1mRy1A=
-----END X509 CRL-----`,
	"serial_constructed": `-----BEGIN X509 CRL-----
MIHpMIGQAgEBMAoGCCqGSM49BAMCMBUxEzARBgNVBAMMClRlc3QgSW50ZXIXDTIw
MDEwMTAwMDAwMFoYDzIxMjAwMTAxMDAwMDAwWjAXMBUiBAICEAAXDTIxMDEwMTAw
MDAwMFqgLzAtMB8GA1UdIwQYMBaAFOJTdL7NKpvKO8TimzZfXRdHYATuMAoGA1Ud
FAQDAgEBMAoGCCqGSM49BAMCA0gAMEUCIHsa0GgXnzEC98ocNKkR4nOJBVl2RAql
SMXUj3RwPOKzAiEApCAms7S9LfFGBkAWKDJT0yI+ZiDnaqUnD4S5TqQ/SMU=
-----END X509 CRL-----`,
}
