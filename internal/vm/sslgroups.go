//go:build !orochi_nossl

// Parts of this file are translated to Go, with changes, from these files of
// OpenSSL 3.6:
//   ssl/t1_lib.c
//     Copyright 1995-2026 The OpenSSL Project Authors. All Rights Reserved.
//   crypto/conf/conf_mod.c
//     Copyright The OpenSSL Project Authors
// Licensed under the Apache License 2.0; its text is in section 3.9 of
// THIRD_PARTY_NOTICES.md.

// Translates the groups, signature algorithms and cipher suites of
// Modules/_ssl.c of CPython 3.15.3: get_sigalgs, _SSLContext.set_groups,
// _SSLContext.get_groups, the group of a connection, and the parsing of the
// colon-separated lists that OpenSSL's CONF_parse_list splits.
//
// orochi: the TLS implementation is Go's crypto/tls, not OpenSSL, so the
// lists of OpenSSL 3.6 (the groups and signature algorithms its default
// provider implements) are tables here, and what crypto/tls can honour of a
// list is applied to the connection: sslBuildTLSConfig reads the groups.

package vm

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/tls"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync/atomic"
)

// sslDefaultGroups are the groups of OpenSSL 3.6's default group list that
// the provider implements, in its order.
var sslDefaultGroups = []tls.CurveID{
	tls.X25519MLKEM768, tls.X25519, tls.CurveP256, 30, tls.CurveP384, tls.CurveP521, 256, 257,
}

var sslImplementedGroups = []string{
	"sect163k1",
	"sect163r1",
	"sect163r2",
	"sect193r1",
	"sect193r2",
	"sect233k1",
	"sect233r1",
	"sect239k1",
	"sect283k1",
	"sect283r1",
	"sect409k1",
	"sect409r1",
	"sect571k1",
	"sect571r1",
	"secp160k1",
	"secp160r1",
	"secp160r2",
	"secp192k1",
	"secp192r1",
	"secp224k1",
	"secp224r1",
	"secp256k1",
	"secp256r1",
	"secp384r1",
	"secp521r1",
	"brainpoolP256r1",
	"brainpoolP384r1",
	"brainpoolP512r1",
	"x25519",
	"x448",
	"brainpoolP256r1tls13",
	"brainpoolP384r1tls13",
	"brainpoolP512r1tls13",
	"ffdhe2048",
	"ffdhe3072",
	"ffdhe4096",
	"ffdhe6144",
	"ffdhe8192",
	"MLKEM512",
	"MLKEM768",
	"MLKEM1024",
	"SecP256r1MLKEM768",
	"X25519MLKEM768",
	"SecP384r1MLKEM1024",
}

var sslImplementedGroupsAliases = []string{
	"sect163k1",
	"K-163",
	"sect163r1",
	"sect163r2",
	"B-163",
	"sect193r1",
	"sect193r2",
	"sect233k1",
	"K-233",
	"sect233r1",
	"B-233",
	"sect239k1",
	"sect283k1",
	"K-283",
	"sect283r1",
	"B-283",
	"sect409k1",
	"K-409",
	"sect409r1",
	"B-409",
	"sect571k1",
	"K-571",
	"sect571r1",
	"B-571",
	"secp160k1",
	"secp160r1",
	"secp160r2",
	"secp192k1",
	"secp192r1",
	"P-192",
	"secp224k1",
	"secp224r1",
	"P-224",
	"secp256k1",
	"secp256r1",
	"P-256",
	"secp384r1",
	"P-384",
	"secp521r1",
	"P-521",
	"brainpoolP256r1",
	"brainpoolP384r1",
	"brainpoolP512r1",
	"x25519",
	"x448",
	"brainpoolP256r1tls13",
	"brainpoolP384r1tls13",
	"brainpoolP512r1tls13",
	"ffdhe2048",
	"ffdhe3072",
	"ffdhe4096",
	"ffdhe6144",
	"ffdhe8192",
	"MLKEM512",
	"MLKEM768",
	"MLKEM1024",
	"SecP256r1MLKEM768",
	"X25519MLKEM768",
	"SecP384r1MLKEM1024",
}

// sslBuiltinSigalgs are the signature algorithms that OpenSSL 3.6's default
// provider offers, in the order of SSL_get1_builtin_sigalgs(NULL).
var sslBuiltinSigalgs = []string{
	"ecdsa_secp256r1_sha256", "ecdsa_secp384r1_sha384", "ecdsa_secp521r1_sha512",
	"ed25519", "ed448", "ecdsa_sha224", "ecdsa_sha1",
	"ecdsa_brainpoolP256r1tls13_sha256", "ecdsa_brainpoolP384r1tls13_sha384",
	"ecdsa_brainpoolP512r1tls13_sha512",
	"rsa_pss_rsae_sha256", "rsa_pss_rsae_sha384", "rsa_pss_rsae_sha512",
	"rsa_pss_pss_sha256", "rsa_pss_pss_sha384", "rsa_pss_pss_sha512",
	"rsa_pkcs1_sha256", "rsa_pkcs1_sha384", "rsa_pkcs1_sha512",
	"rsa_pkcs1_sha224", "rsa_pkcs1_sha1",
	"dsa_sha256", "dsa_sha384", "dsa_sha512", "dsa_sha224", "dsa_sha1",
}

// _ssl_get_sigalgs is _ssl_get_sigalgs_impl: the list that
// SSL_get1_builtin_sigalgs returns, joined with colons, split at them.
func _ssl_get_sigalgs(ts *ThreadState, module Value) Value {
	lst := PyList_New(len(sslBuiltinSigalgs))
	for i, name := range sslBuiltinSigalgs {
		PyList_SET_ITEM(lst, i, PyUnicode_FromString(name))
	}
	return lst.value()
}

// sslConfParseListNoSpace is CONF_parse_list(list, sep, nospc=1, cb): cb gets each
// element with the white space around it removed, and a NULL element (empty
// is true) for an empty one. The parse stops at the first element for which
// cb returns 0, which is the result.
func sslConfParseListNoSpace(list string, sep byte, cb func(elem string, empty bool) int) int {
	for {
		lstart := strings.TrimLeft(list, " \t\n\v\f\r")
		p := strings.IndexByte(lstart, sep)
		var ret int
		if p == 0 || lstart == "" {
			ret = cb("", true)
		} else {
			elem := lstart
			if p >= 0 {
				elem = lstart[:p]
			}
			ret = cb(strings.TrimRight(elem, " \t\n\v\f\r"), false)
		}
		if ret <= 0 {
			return ret
		}
		if p < 0 {
			return 1
		}
		list = lstart[p+1:]
	}
}

// sslGroupIDs are the groups that SSL_CTX_set1_groups_list names, by lower
// case name: the TLS group names of the provider with their aliases, and the
// short names of the NIDs that SSL_CTX_set1_groups takes.
var sslGroupIDs = func() map[string]tls.CurveID {
	m := map[string]tls.CurveID{}
	for name, id := range sslTLSGroups {
		if id >= 34 && id <= 40 {
			continue // the GOST groups need an engine
		}
		m[strings.ToLower(name)] = id
	}
	for name, id := range map[string]tls.CurveID{
		"secp192r1": 19, "secp256r1": 23, "x25519": 29, "x448": 30,
		"k-163": 1, "b-163": 3, "k-233": 6, "b-233": 7, "k-283": 9, "b-283": 10,
		"k-409": 11, "b-409": 12, "k-571": 13, "b-571": 14,
		"p-192": 19, "p-224": 21, "p-256": 23, "p-384": 24, "p-521": 25,
		"mlkem512": 512, "mlkem768": 513, "mlkem1024": 514,
		"secp256r1mlkem768": 4587, "x25519mlkem768": 4588, "secp384r1mlkem1024": 4589,
	} {
		m[name] = id
	}
	return m
}()

// sslGroupName is the TLS group name that SSL_get0_group_name gives the
// group a connection negotiated, "" for one the provider does not name.
func sslGroupName(id tls.CurveID) string {
	switch id {
	case tls.CurveP256:
		return "secp256r1"
	case tls.CurveP384:
		return "secp384r1"
	case tls.CurveP521:
		return "secp521r1"
	case tls.X25519:
		return "x25519"
	case tls.X25519MLKEM768:
		return "X25519MLKEM768"
	case tls.SecP256r1MLKEM768:
		return "SecP256r1MLKEM768"
	case tls.SecP384r1MLKEM1024:
		return "SecP384r1MLKEM1024"
	}
	return ""
}

// sslParseGroupsList is tls1_set1_groups_list for a group list: the groups
// in the order given, or false for a list that SSL_CTX_set1_groups_list
// refuses. An element is an optional run of the prefixes '?' (an unknown
// name is ignored), '*' (a key share is sent) and '-' (the group is
// removed) and a group name; a '/' inside an element starts a new tuple of
// groups, which crypto/tls has no counterpart of, so the tuples are
// flattened. DEFAULT, with no prefix, stands for the default groups.
func sslParseGroupsList(list string) (ids []tls.CurveID, ok bool) {
	if list == "" {
		return nil, true
	}
	ret := sslConfParseListNoSpace(list, ':', func(elem string, empty bool) int {
		if empty {
			return 0
		}
		for _, piece := range strings.Split(elem, "/") {
			ignoreUnknown, remove, prefixed := false, false, false
			for piece != "" && strings.IndexByte("?*-", piece[0]) >= 0 {
				prefixed = true
				switch piece[0] {
				case '?':
					ignoreUnknown = true
				case '-':
					remove = true
				}
				piece = piece[1:]
			}
			if piece == "" || len(piece) > 63 {
				return 0
			}
			if strings.EqualFold(piece, "DEFAULT") {
				if ignoreUnknown || remove || prefixed {
					return 0
				}
				for _, id := range sslDefaultGroups {
					if !slices.Contains(ids, id) {
						ids = append(ids, id)
					}
				}
				continue
			}
			id, known := sslGroupIDs[strings.ToLower(piece)]
			if !known {
				if ignoreUnknown {
					continue
				}
				return 0
			}
			at := -1
			for i, have := range ids {
				if have == id {
					at = i
				}
			}
			switch {
			case remove && at >= 0:
				ids = append(ids[:at], ids[at+1:]...)
			case !remove && at < 0:
				ids = append(ids, id)
			}
		}
		return 1
	})
	return ids, ret > 0
}

// sslSetErrorMessage is _setSSLError(state, msg, 0, __FILE__, __LINE__) for a
// message of the caller's own, with no library or reason.
func sslSetErrorMessage(ts *ThreadState, msg string, line int) {
	state := ssl_get_state(ts)
	fillAndSetSSLError(ts, state, state.PySSLErrorObject, 0, msg, "", "", -1, "", line)
}

// _ssl__SSLContext_set_groups_impl is the translation of the method of that
// name: SSL_CTX_set1_groups_list.
func _ssl__SSLContext_set_groups_impl(ts *ThreadState, self Value, grouplist string) Value {
	ids, ok := sslParseGroupsList(grouplist)
	if !ok {
		sslSetErrorMessage(ts, "unrecognized group", 3858)
		return NULL
	}
	ctx := sslContextCast(self)
	ctx.mu.Lock()
	ctx.groupsSet, ctx.groups = true, ids
	ctx.mu.Unlock()
	return Py_None
}

// sslGroupVersions returns the first and the last TLS version (mintls and
// maxtls of TLS_GROUP_INFO; 0: no limit) of the implemented group name, as
// OpenSSL's default provider gives them (param_group_list).
func sslGroupVersions(name string) (mintls, maxtls int) {
	switch name {
	case "secp256r1", "P-256", "secp384r1", "P-384", "secp521r1", "P-521", "x25519", "x448":
		return pyProtoTLSv1, 0
	}
	if strings.HasSuffix(name, "tls13") || strings.HasPrefix(name, "ffdhe") || strings.Contains(name, "MLKEM") {
		return pyProtoTLSv1_3, 0
	}
	return pyProtoTLSv1, pyProtoTLSv1_2
}

// _ssl__SSLContext_get_groups_impl is the translation of the method of that
// name: SSL_CTX_get0_implemented_groups, which OpenSSL 3.5 added, and its
// tls1_get0_implemented_groups, which leaves out the groups that no version
// between the lowest and the highest one of the context can use.
func _ssl__SSLContext_get_groups_impl(ts *ThreadState, self Value, includeAliases bool) Value {
	implemented := sslImplementedGroups
	if includeAliases {
		implemented = sslImplementedGroupsAliases
	}
	ctx := sslContextCast(self)
	groups := make([]string, 0, len(implemented))
	for _, name := range implemented {
		mintls, maxtls := sslGroupVersions(name)
		// The two special values are negative.
		if ctx.maxVersion > 0 && mintls > ctx.maxVersion {
			continue
		}
		if maxtls > 0 && ctx.minVersion > 0 && maxtls < ctx.minVersion {
			continue
		}
		groups = append(groups, name)
	}
	lst := PyList_New(len(groups))
	for i, name := range groups {
		PyList_SET_ITEM(lst, i, PyUnicode_FromString(name))
	}
	return lst.value()
}

// _ssl__SSLSocket_group_impl is the translation of the method of that name:
// SSL_get0_group_name of the connection, once it has a session.
func _ssl__SSLSocket_group_impl(ts *ThreadState, self Value) Value {
	sock := sslSocketCast(self)
	if sock.engine == nil || !sslInitFinished(sock) {
		return Py_None
	}
	name := sslGroupName(sslConnectionState(sock).CurveID)
	if name == "" {
		return Py_None
	}
	return PyUnicode_FromString(name)
}

// sslSigalg is an entry of sigalg_lookup_tbl (ssl/t1_lib.c): the name of a
// signature algorithm, its code point, and the signature and hash names that
// the "sig+hash" form of a list takes.
type sslSigalg struct {
	name string
	code tls.SignatureScheme
	sig  string
	hash string
}

// sslSigalgTable is the part of sigalg_lookup_tbl that OpenSSL 3.6's default
// provider offers, in its order, so that the first entry of a "sig+hash"
// pair is the one the table lookup finds. The names without a signature and
// hash are those that no pair selects.
var sslSigalgTable = []sslSigalg{
	{"ecdsa_secp256r1_sha256", 0x0403, "ECDSA", "SHA256"},
	{"ecdsa_secp384r1_sha384", 0x0503, "ECDSA", "SHA384"},
	{"ecdsa_secp521r1_sha512", 0x0603, "ECDSA", "SHA512"},
	{"ed25519", 0x0807, "", ""},
	{"ed448", 0x0808, "", ""},
	{"ecdsa_sha224", 0x0303, "ECDSA", "SHA224"},
	{"ecdsa_sha1", 0x0203, "ECDSA", "SHA1"},
	{"ecdsa_brainpoolP256r1tls13_sha256", 0x081a, "ECDSA", "SHA256"},
	{"ecdsa_brainpoolP384r1tls13_sha384", 0x081b, "ECDSA", "SHA384"},
	{"ecdsa_brainpoolP512r1tls13_sha512", 0x081c, "ECDSA", "SHA512"},
	{"rsa_pss_rsae_sha256", 0x0804, "RSA-PSS", "SHA256"},
	{"rsa_pss_rsae_sha384", 0x0805, "RSA-PSS", "SHA384"},
	{"rsa_pss_rsae_sha512", 0x0806, "RSA-PSS", "SHA512"},
	{"rsa_pss_pss_sha256", 0x0809, "RSA-PSS", "SHA256"},
	{"rsa_pss_pss_sha384", 0x080a, "RSA-PSS", "SHA384"},
	{"rsa_pss_pss_sha512", 0x080b, "RSA-PSS", "SHA512"},
	{"rsa_pkcs1_sha256", 0x0401, "RSA", "SHA256"},
	{"rsa_pkcs1_sha384", 0x0501, "RSA", "SHA384"},
	{"rsa_pkcs1_sha512", 0x0601, "RSA", "SHA512"},
	{"rsa_pkcs1_sha224", 0x0301, "RSA", "SHA224"},
	{"rsa_pkcs1_sha1", 0x0201, "RSA", "SHA1"},
	{"dsa_sha256", 0x0402, "DSA", "SHA256"},
	{"dsa_sha384", 0x0502, "DSA", "SHA384"},
	{"dsa_sha512", 0x0602, "DSA", "SHA512"},
	{"dsa_sha224", 0x0302, "DSA", "SHA224"},
	{"dsa_sha1", 0x0202, "DSA", "SHA1"},
	{"mldsa44", 0x0904, "", ""},
	{"mldsa65", 0x0905, "", ""},
	{"mldsa87", 0x0906, "", ""},
	{"ecdsa_brainpoolP256r1_sha256", 0x081a, "", ""},
	{"ecdsa_brainpoolP384r1_sha384", 0x081b, "", ""},
	{"ecdsa_brainpoolP512r1_sha512", 0x081c, "", ""},
}

// sslSigalgName is the name that SSL_get0_signature_name gives a signature
// algorithm.
func sslSigalgName(code tls.SignatureScheme) string {
	for _, a := range sslSigalgTable {
		if a.code == code {
			return a.name
		}
	}
	return ""
}

// sslSigorhash is get_sigorhash: whether a token of the "sig+hash" form
// names a signature algorithm (sig) or a digest (hash), or neither.
func sslSigorhash(token string) (sig, hash string) {
	switch {
	case strings.EqualFold(token, "RSA"):
		return "RSA", ""
	case strings.EqualFold(token, "RSA-PSS"), strings.EqualFold(token, "PSS"):
		return "RSA-PSS", ""
	case strings.EqualFold(token, "DSA"):
		return "DSA", ""
	case strings.EqualFold(token, "ECDSA"):
		return "ECDSA", ""
	}
	// OBJ_sn2nid and OBJ_ln2nid: the short names are upper case, the long
	// ones lower case.
	for _, d := range []string{"SHA1", "SHA224", "SHA256", "SHA384", "SHA512"} {
		if token == d || token == strings.ToLower(d) {
			return "", d
		}
	}
	return "", ""
}

// sslParseSigalgsList is tls1_set_sigalgs_list: the signature algorithms of
// a list in the order given, or false for a list that
// SSL_CTX_set1_sigalgs_list refuses. An element is the name of an algorithm
// or a "sig+hash" pair, and a '?' before it ignores a name that is unknown.
func sslParseSigalgsList(list string) ([]tls.SignatureScheme, bool) {
	var out []tls.SignatureScheme
	ret := sslConfParseListNoSpace(list, ':', func(elem string, empty bool) int {
		if empty {
			return 0
		}
		unknown := 0
		if elem[0] == '?' {
			unknown = 1
			elem = elem[1:]
		}
		if len(elem) > 39 {
			return 0
		}
		plus := strings.IndexByte(elem, '+')
		if plus < 0 {
			for _, a := range sslSigalgTable {
				if strings.EqualFold(elem, a.name) {
					out = append(out, a.code)
					return 1
				}
			}
			return unknown
		}
		first, second := elem[:plus], elem[plus+1:]
		if second == "" {
			return 0
		}
		var sig, hash string
		for _, token := range []string{first, second} {
			if s, h := sslSigorhash(token); s != "" {
				sig = s
			} else if h != "" {
				hash = h
			}
		}
		if sig == "" || hash == "" {
			return unknown
		}
		for _, a := range sslSigalgTable {
			if a.sig == sig && a.hash == hash {
				out = append(out, a.code)
				return 1
			}
		}
		return unknown
	})
	return out, ret > 0 && len(out) > 0
}

// _ssl__SSLContext_set_client_sigalgs_impl is the translation of the method
// of that name: SSL_CTX_set1_client_sigalgs_list.
func _ssl__SSLContext_set_client_sigalgs_impl(ts *ThreadState, self Value, sigalgslist string) Value {
	algs, ok := sslParseSigalgsList(sigalgslist)
	if !ok {
		sslSetErrorMessage(ts, "unrecognized signature algorithm", 3948)
		return NULL
	}
	ctx := sslContextCast(self)
	ctx.mu.Lock()
	ctx.clientSigalgs = algs
	ctx.mu.Unlock()
	return Py_None
}

// _ssl__SSLContext_set_server_sigalgs_impl is the translation of the method
// of that name: SSL_CTX_set1_sigalgs_list.
func _ssl__SSLContext_set_server_sigalgs_impl(ts *ThreadState, self Value, sigalgslist string) Value {
	algs, ok := sslParseSigalgsList(sigalgslist)
	if !ok {
		sslSetErrorMessage(ts, "unrecognized signature algorithm", 3973)
		return NULL
	}
	ctx := sslContextCast(self)
	ctx.mu.Lock()
	ctx.serverSigalgs = algs
	ctx.mu.Unlock()
	return Py_None
}

// sslSigRecorder wraps the private key of a certificate that a connection
// signs with, to learn which signature algorithm crypto/tls picked: its
// ConnectionState does not say.
type sslSigRecorder struct {
	crypto.Signer
	code *atomic.Uint32
}

func (r sslSigRecorder) Sign(rand io.Reader, digest []byte, opts crypto.SignerOpts) ([]byte, error) {
	sig, err := r.Signer.Sign(rand, digest, opts)
	if err == nil {
		r.code.Store(uint32(sslSignatureScheme(r.Public(), opts)))
	}
	return sig, err
}

// sslSignatureScheme is the signature algorithm of a signature that key made
// with opts, as crypto/tls asks for it: RSA signs with PSS or PKCS #1 and the
// hash, ECDSA names the hash (TLS 1.2 takes any hash with any curve, so the
// curve is not what decides), and Ed25519 signs the message itself.
func sslSignatureScheme(pub crypto.PublicKey, opts crypto.SignerOpts) tls.SignatureScheme {
	h := opts.HashFunc()
	switch pub.(type) {
	case *rsa.PublicKey:
		_, pss := opts.(*rsa.PSSOptions)
		switch {
		case pss && h == crypto.SHA256:
			return tls.PSSWithSHA256
		case pss && h == crypto.SHA384:
			return tls.PSSWithSHA384
		case pss && h == crypto.SHA512:
			return tls.PSSWithSHA512
		case h == crypto.SHA256:
			return tls.PKCS1WithSHA256
		case h == crypto.SHA384:
			return tls.PKCS1WithSHA384
		case h == crypto.SHA512:
			return tls.PKCS1WithSHA512
		case h == crypto.SHA1:
			return tls.PKCS1WithSHA1
		}
	case *ecdsa.PublicKey:
		switch h {
		case crypto.SHA256:
			return tls.ECDSAWithP256AndSHA256
		case crypto.SHA384:
			return tls.ECDSAWithP384AndSHA384
		case crypto.SHA512:
			return tls.ECDSAWithP521AndSHA512
		case crypto.SHA1:
			return tls.ECDSAWithSHA1
		}
	case ed25519.PublicKey:
		return tls.Ed25519
	}
	return 0
}

// sslSigalgCerts is the certificates of a connection with the signature
// algorithms that crypto/tls may sign with restricted to algs (all of them
// when algs is nil), and the signatures recorded in code. OpenSSL's
// set_server_sigalgs and set_client_sigalgs act on what the endpoint
// advertises, which crypto/tls does not let a program change, so only what
// this endpoint signs with can be restricted: a server's certificate by
// set_server_sigalgs, and a client's by set_client_sigalgs (or, when that
// was not called, set_server_sigalgs).
func sslSigalgCerts(certs []tls.Certificate, algs []tls.SignatureScheme, code *atomic.Uint32) []tls.Certificate {
	out := append([]tls.Certificate(nil), certs...)
	for i := range out {
		if signer, ok := out[i].PrivateKey.(crypto.Signer); ok {
			out[i].PrivateKey = sslSigRecorder{signer, code}
		}
		if algs != nil {
			out[i].SupportedSignatureAlgorithms = algs
		}
	}
	return out
}

// sslPeerSigalg is the signature algorithm that the peer of a connection
// signed its handshake with. OpenSSL reads it from the CertificateVerify or
// ServerKeyExchange message, which crypto/tls does not report. It is the
// one a peer with the default preferences chooses for its certificate:
// RSA-PSS with SHA-256 for an RSA key, and for an ECDSA key the hash of its
// curve.
func sslPeerSigalg(st tls.ConnectionState) tls.SignatureScheme {
	if len(st.PeerCertificates) == 0 || st.DidResume {
		return 0
	}
	switch pub := st.PeerCertificates[0].PublicKey.(type) {
	case *rsa.PublicKey:
		return tls.PSSWithSHA256
	case *ecdsa.PublicKey:
		switch pub.Curve {
		case elliptic.P256():
			return tls.ECDSAWithP256AndSHA256
		case elliptic.P384():
			return tls.ECDSAWithP384AndSHA384
		case elliptic.P521():
			return tls.ECDSAWithP521AndSHA512
		}
	case ed25519.PublicKey:
		return tls.Ed25519
	}
	return 0
}

// ssl_socket_signame_impl is the translation of the function of that name:
// the signature algorithm of the client (self_socket_type false) or of the
// server of the connection, the one this socket made when it is that
// endpoint and its peer's otherwise.
func ssl_socket_signame_impl(ts *ThreadState, sock *PySSLSocket, selfSocketType bool) Value {
	if sock.engine == nil || !sslInitFinished(sock) {
		return Py_None
	}
	var code tls.SignatureScheme
	if sock.serverSide == selfSocketType {
		code = tls.SignatureScheme(sock.engine.localSigalg.Load())
	} else {
		code = sslPeerSigalg(sslConnectionState(sock))
	}
	name := sslSigalgName(code)
	if name == "" {
		return Py_None
	}
	return PyUnicode_FromString(name)
}

// _ssl__SSLSocket_client_sigalg_impl is the translation of the method of that
// name.
func _ssl__SSLSocket_client_sigalg_impl(ts *ThreadState, self Value) Value {
	return ssl_socket_signame_impl(ts, sslSocketCast(self), false)
}

// _ssl__SSLSocket_server_sigalg_impl is the translation of the method of that
// name.
func _ssl__SSLSocket_server_sigalg_impl(ts *ThreadState, self Value) Value {
	return ssl_socket_signame_impl(ts, sslSocketCast(self), true)
}

// sslCannotDelete is the check that the generated setters of 3.15 start with:
// deleting the attribute name is an AttributeError.
func sslCannotDelete(ts *ThreadState, obj Value, name string) bool {
	PyErr_Format(ts, PyExc_AttributeError, "attribute '%s' of '%.100s' objects cannot be deleted", name, Py_TYPE(obj).TpName)
	return true
}

// _ssl__SSLSocket_uses_ktls is uses_ktls_for_send_impl and
// uses_ktls_for_recv_impl: BIO_get_ktls_send and BIO_get_ktls_recv say 0 for
// a connection that does not use Kernel TLS, and crypto/tls never does.
func _ssl__SSLSocket_uses_ktls(ts *ThreadState, self Value) Value {
	return Py_False
}

// _ssl__SSLSocket_sendfile is the METH_FASTCALL method sendfile (fd: int,
// offset: Py_off_t, size: size_t, flags: int = 0, /).
func _ssl__SSLSocket_sendfile(ts *ThreadState, self Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "sendfile", len(args), 3, 4) {
		return NULL
	}
	fd := PyLong_AsInt(ts, args[0])
	if fd == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	offset := PyLong_AsLong(ts, args[1])
	if offset == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	var size uint
	if _PyLong_Size_t_Converter(ts, args[2], &size) == 0 {
		return NULL
	}
	if len(args) > 3 {
		flags := PyLong_AsInt(ts, args[3])
		if flags == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	// orochi: a connection never uses Kernel TLS, and OpenSSL's SSL_sendfile
	// then fails with SSL_R_UNINITIALIZED, which sendfile reports as an I/O
	// error of the system call.
	// _setSSLError ignores the errcode it is given (PY_SSL_ERROR_SYSCALL)
	// when it has a message, so the error number is 0.
	sock := sslSocketCast(self)
	state := ssl_get_state(ts)
	if !sock.engine.getSocket(ts, state, 2681) || sock.engine.setEOFError(ts, state) {
		return NULL
	}
	fillAndSetSSLError(ts, state, NULL, 0, "Some I/O error occurred in sendfile()", "", "", -1, "", 2768)
	return NULL
}

// sslTLS13Suites are the TLS 1.3 cipher suites of OpenSSL 3.6 that
// SSL_CTX_set_ciphersuites knows by their standard names.
var sslTLS13Suites = []sslCipherInfo{
	{id: 0x1302, name: "TLS_AES_256_GCM_SHA384"},
	{id: 0x1303, name: "TLS_CHACHA20_POLY1305_SHA256"},
	{id: 0x1301, name: "TLS_AES_128_GCM_SHA256"},
	{id: 0x1304, name: "TLS_AES_128_CCM_SHA256"},
	{id: 0x1305, name: "TLS_AES_128_CCM_8_SHA256"},
	{id: 0xc0b4, name: "TLS_SHA256_SHA256"},
	{id: 0xc0b5, name: "TLS_SHA384_SHA384"},
}

// sslCipherStdNameKnown is whether ssl3_get_cipher_by_std_name finds name.
func sslCipherStdNameKnown(name string) bool {
	for _, c := range sslTLS13Suites {
		if c.name == name {
			return true
		}
	}
	for i := range sslOpenSSLCiphers {
		if sslOpenSSLCiphers[i].stdname == name {
			return true
		}
	}
	return name == "TLS_EMPTY_RENEGOTIATION_INFO_SCSV" || name == "TLS_FALLBACK_SCSV"
}

// _ssl__SSLContext_set_ciphersuites_impl is the translation of the method of
// that name: SSL_CTX_set_ciphersuites. An empty list is accepted, an unknown
// name is ignored, and a list in which no name is known is refused.
//
// orochi: crypto/tls chooses its TLS 1.3 suite itself, so the list is kept
// for get_ciphers but does not restrict the suite of a connection. The
// names of TLS 1.2 suites and of the signalling suites, which OpenSSL
// keeps in the list, are not kept.
func _ssl__SSLContext_set_ciphersuites_impl(ts *ThreadState, self Value, ciphersuites string) Value {
	var ids []uint16
	known := 0
	ret := sslConfParseListNoSpace(ciphersuites, ':', func(elem string, empty bool) int {
		if empty || len(elem) > 63 || !sslCipherStdNameKnown(elem) {
			return 1
		}
		known++
		for _, c := range sslTLS13Suites {
			if c.name == elem {
				ids = append(ids, c.id)
			}
		}
		return 1
	})
	if ciphersuites != "" && (ret <= 0 || known == 0) {
		sslSetErrorMessage(ts, "No cipher suite can be selected.", 3796)
		return NULL
	}
	ctx := sslContextCast(self)
	ctx.mu.Lock()
	ctx.ciphersuites, ctx.ciphersuitesSet = ids, true
	ctx.mu.Unlock()
	return Py_None
}

// sslTLS13SuiteDict is the dict that get_ciphers makes of a TLS 1.3 suite.
func sslTLS13SuiteDict(ts *ThreadState, id uint16) Value {
	type suite struct {
		name, desc, symmetric, digest string
		strength, alg                 int
		aead                          bool
	}
	suites := map[uint16]suite{
		0x1302: {"TLS_AES_256_GCM_SHA384", "AESGCM(256)", "aes-256-gcm", "", 256, 256, true},
		0x1303: {"TLS_CHACHA20_POLY1305_SHA256", "CHACHA20/POLY1305(256)", "chacha20-poly1305", "", 256, 256, true},
		0x1301: {"TLS_AES_128_GCM_SHA256", "AESGCM(128)", "aes-128-gcm", "", 128, 128, true},
		0x1304: {"TLS_AES_128_CCM_SHA256", "AESCCM(128)", "aes-128-ccm", "", 128, 128, true},
		0x1305: {"TLS_AES_128_CCM_8_SHA256", "AESCCM8(128)", "aes-128-ccm", "", 64, 128, true},
		0xc0b4: {"TLS_SHA256_SHA256", "None", "", "sha256", 0, 256, false},
		0xc0b5: {"TLS_SHA384_SHA384", "None", "", "sha384", 0, 384, false},
	}
	c := suites[id]
	mac := "AEAD"
	if !c.aead {
		mac = strings.ToUpper(c.digest)
	}
	d := PyDict_New()
	set := func(k string, v Value) { PyDict_SetItemString(ts, d, k, v) }
	set("id", MakeInt(int64(0x3000000|int(id))))
	set("name", PyUnicode_FromString(c.name))
	set("protocol", PyUnicode_FromString("TLSv1.3"))
	set("description", PyUnicode_FromString(fmt.Sprintf("%-30s %-7s Kx=%-9sAu=%-6sEnc=%-23sMac=%s", c.name, "TLSv1.3", "any", "any", c.desc, mac)))
	set("strength_bits", MakeInt(int64(c.strength)))
	set("alg_bits", MakeInt(int64(c.alg)))
	set("aead", PyBool_FromLong(c.aead))
	if c.symmetric == "" {
		set("symmetric", Py_None)
	} else {
		set("symmetric", PyUnicode_FromString(c.symmetric))
	}
	if c.digest == "" {
		set("digest", Py_None)
	} else {
		set("digest", PyUnicode_FromString(c.digest))
	}
	set("kea", PyUnicode_FromString("kx-any"))
	set("auth", PyUnicode_FromString("auth-any"))
	return d
}
