package cryptography

import "github.com/i2y/orochi/internal/vm"

// The classes and functions of the original that this module does not have.
// They are there because the Python files name them when they are imported.
// Calling one raises UnsupportedAlgorithm.

// stubFunctions are the functions, "submodule name", by what they need.
var stubFunctions = []struct {
	text, reason string
	in           string
	names        []string
}{
	{"DSA signatures are not supported by this backend.", "UNSUPPORTED_PUBLIC_KEY_ALGORITHM", "asn1", []string{"encode_dss_signature", "decode_dss_signature"}},
	{"This cipher is not supported by this backend.", "UNSUPPORTED_CIPHER", "openssl.ciphers", []string{"_advance", "_advance_aad"}},
	{"DH is not supported by this backend.", "UNSUPPORTED_DIFFIE_HELLMAN", "openssl.dh", []string{"generate_parameters", "from_pem_parameters", "from_der_parameters"}},
	{"DSA is not supported by this backend.", "UNSUPPORTED_PUBLIC_KEY_ALGORITHM", "openssl.dsa", []string{"generate_parameters"}},
	{"Ed25519 is not supported by this backend.", "UNSUPPORTED_PUBLIC_KEY_ALGORITHM", "openssl.ed25519", keyFunctions},
	{"Ed448 is not supported by this backend.", "UNSUPPORTED_PUBLIC_KEY_ALGORITHM", "openssl.ed448", keyFunctions},
	{"X25519 is not supported by this backend.", "UNSUPPORTED_EXCHANGE_ALGORITHM", "openssl.x25519", keyFunctions},
	{"X448 is not supported by this backend.", "UNSUPPORTED_EXCHANGE_ALGORITHM", "openssl.x448", keyFunctions},
	{"PBKDF2 is not supported by this backend.", "UNSUPPORTED_HASH", "openssl.kdf", []string{"derive_pbkdf2_hmac"}},
}

var keyFunctions = []string{"generate_key", "from_private_bytes", "from_public_bytes"}

// stubClasses are the classes that a program makes itself. static are their
// static methods.
var stubClasses = []struct {
	text, reason string
	in           string
	names        []string
	static       []string
}{
	{"Padding contexts are not supported by this backend.", "UNSUPPORTED_PADDING", "",
		[]string{"PKCS7PaddingContext", "PKCS7UnpaddingContext", "ANSIX923PaddingContext", "ANSIX923UnpaddingContext"}, nil},
	{"Authenticated encryption is not supported by this backend.", "UNSUPPORTED_CIPHER", "openssl.aead",
		[]string{"AESCCM", "AESGCM", "AESGCMSIV", "AESOCB3", "AESSIV", "ChaCha20Poly1305"}, []string{"generate_key"}},
	{"CMAC is not supported by this backend.", "UNSUPPORTED_CIPHER", "openssl.cmac", []string{"CMAC"}, nil},
	{"DH is not supported by this backend.", "UNSUPPORTED_DIFFIE_HELLMAN", "openssl.dh",
		[]string{"DHParameterNumbers", "DHPrivateNumbers", "DHPublicNumbers"}, nil},
	{"DSA is not supported by this backend.", "UNSUPPORTED_PUBLIC_KEY_ALGORITHM", "openssl.dsa",
		[]string{"DSAParameterNumbers", "DSAPrivateNumbers", "DSAPublicNumbers"}, nil},
	{"Elliptic curves are not supported by this backend.", "UNSUPPORTED_ELLIPTIC_CURVE", "openssl.ec",
		[]string{"EllipticCurvePrivateNumbers", "EllipticCurvePublicNumbers"}, nil},
	{"This key derivation is not supported by this backend.", "UNSUPPORTED_HASH", "openssl.kdf",
		[]string{"Argon2id", "HKDF", "HKDFExpand", "Scrypt"}, nil},
	{"poly1305 is not supported by this backend.", "UNSUPPORTED_MAC", "openssl.poly1305",
		[]string{"Poly1305"}, []string{"generate_tag", "verify_tag"}},
}

// resultClasses are the classes whose instances only the module makes.
var resultClasses = map[string][]string{
	"openssl.ciphers": {"AEADDecryptionContext", "AEADEncryptionContext", "CipherContext"},
	"openssl.dh":      {"DHParameters", "DHPrivateKey", "DHPublicKey"},
	"openssl.dsa":     {"DSAParameters", "DSAPrivateKey", "DSAPublicKey"},
	"openssl.ec":      {"ECPrivateKey", "ECPublicKey"},
	"openssl.ed25519": {"Ed25519PrivateKey", "Ed25519PublicKey"},
	"openssl.ed448":   {"Ed448PrivateKey", "Ed448PublicKey"},
	"openssl.x25519":  {"X25519PrivateKey", "X25519PublicKey"},
	"openssl.x448":    {"X448PrivateKey", "X448PublicKey"},
}

func init() {
	anyArgs := func(name, text, reason string, flags int) *vm.PyMethodDef {
		return &vm.PyMethodDef{MlName: name, MlFlags: vm.METH_VARARGS | vm.METH_KEYWORDS | flags,
			MlMeth: vm.MethVarargsKw(func(ts *TS, _ Value, _ *vm.TupleObject, _ *vm.DictObject) Value {
				return unsupported(ts, text, reason)
			})}
	}
	for _, s := range stubFunctions {
		for _, name := range s.names {
			functionDefs[s.in] = append(functionDefs[s.in], anyArgs(name, s.text, s.reason, 0))
		}
	}
	for _, s := range stubClasses {
		for _, name := range s.names {
			addClass(&classSpec{in: s.in, name: name, layout: vm.LayoutOf[emptyObject](0), basicsize: 16, slots: func(t *vm.TypeObject) {
				t.TpNew = func(ts *TS, _ *vm.TypeObject, _ *vm.TupleObject, _ *vm.DictObject) Value {
					return unsupported(ts, s.text, s.reason)
				}
				for _, m := range s.static {
					t.TpMethods = append(t.TpMethods, *anyArgs(m, s.text, s.reason, vm.METH_STATIC))
				}
			}})
		}
	}
	for in, names := range resultClasses {
		for _, name := range names {
			addClass(&classSpec{in: in, name: name, layout: vm.LayoutOf[emptyObject](0), basicsize: 16})
		}
	}

	// The errors of these three name what is missing, as the original's do.
	addFunction("openssl.ciphers", sig("cipher_supported", "(cipher, mode)", 0, "cipher", "mode"),
		func(*TS, []Value) Value { return vm.Py_False })
	for _, name := range []string{"create_encryption_ctx", "create_decryption_ctx"} {
		addFunction("openssl.ciphers", sig(name, "(algorithm, mode)", 0, "algorithm", "mode"), func(ts *TS, args []Value) Value {
			cipher, ok := textAttr(ts, args[0], "name")
			if !ok {
				return vm.NULL
			}
			mode := "None"
			if !isNone(args[1]) {
				if mode, ok = textAttr(ts, args[1], "name"); !ok {
					return vm.NULL
				}
			}
			return unsupported(ts, "cipher "+cipher+" in "+mode+" mode is not supported ", "UNSUPPORTED_CIPHER")
		})
	}
	curve := func(ts *TS, v Value) Value {
		name, ok := textAttr(ts, v, "name")
		if !ok {
			return vm.NULL
		}
		return unsupported(ts, "Curve "+name+" is not supported", "UNSUPPORTED_ELLIPTIC_CURVE")
	}
	addFunction("openssl.ec", sig("curve_supported", "(curve)", 0, "curve"), func(*TS, []Value) Value { return vm.Py_False })
	addFunction("openssl.ec", sig("generate_private_key", "(curve, backend=None)", 1, "curve", "backend"),
		func(ts *TS, args []Value) Value { return curve(ts, args[0]) })
	addFunction("openssl.ec", sig("derive_private_key", "(private_value, curve)", 0, "private_value", "curve"),
		func(ts *TS, args []Value) Value { return curve(ts, args[1]) })
	addFunction("openssl.ec", sig("from_public_bytes", "(curve, data)", 0, "curve", "data"),
		func(ts *TS, args []Value) Value { return curve(ts, args[0]) })
}
