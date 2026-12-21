//go:build !orochi_nossl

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
	"crypto/tls"
	"slices"
	"strings"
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

// sslClinicSetError is _setSSLError(state, msg, 0, __FILE__, __LINE__) for a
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

// _ssl__SSLContext_get_groups_impl is the translation of the method of that
// name: SSL_CTX_get0_implemented_groups, which OpenSSL 3.5 added.
func _ssl__SSLContext_get_groups_impl(ts *ThreadState, self Value, includeAliases bool) Value {
	groups := sslImplementedGroups
	if includeAliases {
		groups = sslImplementedGroupsAliases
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
