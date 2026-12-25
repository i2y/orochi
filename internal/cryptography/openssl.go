package cryptography

import (
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

/* ----- _Reasons: the reasons of UnsupportedAlgorithm */

// reasonNames are the members of _Reasons, in the order of their numbers.
var reasonNames = []string{
	"BACKEND_MISSING_INTERFACE", "UNSUPPORTED_HASH", "UNSUPPORTED_CIPHER", "UNSUPPORTED_PADDING", "UNSUPPORTED_MGF",
	"UNSUPPORTED_PUBLIC_KEY_ALGORITHM", "UNSUPPORTED_ELLIPTIC_CURVE", "UNSUPPORTED_SERIALIZATION", "UNSUPPORTED_X509",
	"UNSUPPORTED_EXCHANGE_ALGORITHM", "UNSUPPORTED_DIFFIE_HELLMAN", "UNSUPPORTED_MAC",
}

type reasonObject struct {
	vm.Object
	number int
}

func init() {
	number := func(_ *TS, self Value) Value {
		return vm.PyLong_FromLong(int64(vm.ObjectOf[reasonObject](self).number))
	}
	addClass(&classSpec{
		in: "exceptions", name: "_Reasons", layout: vm.LayoutOf[reasonObject](0), basicsize: 24,
		slots: func(t *vm.TypeObject) {
			t.TpRepr = func(_ *TS, self Value) Value {
				return vm.PyUnicode_FromString("_Reasons." + reasonNames[vm.ObjectOf[reasonObject](self).number])
			}
			t.OwnSlots().NbInt = number
			t.TpHash = vm.PyObject_HashNotImplemented
			t.TpRichcompare = compareReason
		},
		ready: func(ts *TS, st *moduleState, t *vm.TypeObject) bool {
			for i, name := range reasonNames {
				v := vm.PyType_GenericAlloc(ts, t, 0)
				if v.IsNULL() {
					return false
				}
				vm.ObjectOf[reasonObject](v).number = i
				st.reasons[name] = v
				if vm.PyObject_SetAttrString(ts, vm.TypeValue(t), name, v) < 0 {
					return false
				}
			}
			return true
		},
	})
}

// compareReason compares a reason with another. It is not equal to its number.
func compareReason(ts *TS, a, b Value, op int) Value {
	if op != vm.Py_EQ && op != vm.Py_NE {
		return vm.Py_NotImplemented
	}
	if vm.Py_TYPE(a) != vm.Py_TYPE(b) {
		return vm.Py_NotImplemented
	}
	equal := vm.ObjectOf[reasonObject](a).number == vm.ObjectOf[reasonObject](b).number
	return vm.PyBool_FromLong(equal == (op == vm.Py_EQ))
}

/* ----- openssl: the version and the errors of the library */

// The version is the one that orochi's module ssl reports.
const (
	opensslVersion     = 0x30600040
	opensslVersionText = "OpenSSL 3.6.4 compatible (Go crypto)"
)

type emptyObject struct{ vm.Object }

var classLoadedProviders, classLib, classFFI *classSpec

func init() {
	none := func(name string) *signature { return sig(name, "()", 0) }
	addFunction("openssl", none("openssl_version"), func(*TS, []Value) Value { return vm.PyLong_FromLong(opensslVersion) })
	addFunction("openssl", none("openssl_version_text"), func(*TS, []Value) Value { return vm.PyUnicode_FromString(opensslVersionText) })
	addFunction("openssl", none("is_fips_enabled"), func(*TS, []Value) Value { return vm.Py_False })
	addFunction("openssl", none("capture_error_stack"), func(*TS, []Value) Value { return vm.PyList_FromSlice(nil) })
	addFunction("openssl", none("raise_openssl_error"), func(ts *TS, _ []Value) Value { return internalError(ts) })
	addFunction("openssl", sig("enable_fips", "(providers)", 0, "providers"), func(ts *TS, _ []Value) Value { return internalError(ts) })

	addClass(&classSpec{in: "openssl", name: "OpenSSLError", layout: vm.LayoutOf[emptyObject](0), basicsize: 40})
	// These three have no name in the original's modules either, or are of
	// another kind there: cffi's lib and ffi.
	classLoadedProviders = &classSpec{name: "LoadedProviders", layout: vm.LayoutOf[emptyObject](0), basicsize: 40}
	classLib = &classSpec{in: "_openssl", name: "Lib", layout: vm.LayoutOf[emptyObject](0), basicsize: 16, slots: func(t *vm.TypeObject) {
		t.TpMethods = []vm.PyMethodDef{
			{MlName: "OpenSSL_version_num", MlFlags: vm.METH_NOARGS, MlMeth: vm.MethNoargs(func(*TS, Value) Value {
				return vm.PyLong_FromLong(opensslVersion)
			})},
			// The package copies what dir() lists to a module: only the names
			// of the library, as cffi does it.
			{MlName: "__dir__", MlFlags: vm.METH_NOARGS, MlMeth: vm.MethNoargs(func(*TS, Value) Value {
				names := []Value{vm.PyUnicode_FromString("CRYPTOGRAPHY_PACKAGE_VERSION"), vm.PyUnicode_FromString("OpenSSL_version_num")}
				for _, name := range libConditions {
					names = append(names, vm.PyUnicode_FromString("Cryptography_HAS_"+name))
				}
				return vm.PyList_FromSlice(names)
			})},
		}
	}}
	classFFI = &classSpec{in: "_openssl", name: "FFI", layout: vm.LayoutOf[emptyObject](0), basicsize: 16, slots: func(t *vm.TypeObject) {
		// The package reads one C string, its version, which is bytes here.
		t.TpMethods = []vm.PyMethodDef{{MlName: "string", MlFlags: vm.METH_O, MlMeth: vm.MethO(func(ts *TS, _, v Value) Value {
			if !vm.PyBytes_Check(v) {
				typeError(ts, "string(): unexpected object of type '%s'", typeName(v))
				return vm.NULL
			}
			return v
		})}}
	}}
}

// internalError raises InternalError with an empty error stack.
func internalError(ts *TS) Value {
	return raise(ts, "InternalError", vm.PyUnicode_FromString("Unknown OpenSSL error. This module has no OpenSSL. ([])"), vm.PyList_FromSlice(nil))
}

// libConditions are the conditions that the package asks lib for: which
// functions of OpenSSL it has. It has none.
var libConditions = strings.Fields(`
	CUSTOM_EXT DTLS_GET_DATA_MTU ENGINE EVP_PKEY_DHX GET_EXTMS_SUPPORT OP_NO_RENEGOTIATION PRIME_CHECKS PSK PSK_TLSv1_3
	SET_CERT_CB SIGALGS SRTP SSL_COOKIE SSL_GET0_GROUP_NAME SSL_OP_IGNORE_UNEXPECTED_EOF SSL_ST TLS_ST TLSv1_3_FUNCTIONS
	TLSv1_3_HS_FUNCTIONS SSL_VERIFY_CLIENT_POST_HANDSHAKE UNEXPECTED_EOF_WHILE_READING VERIFIED_CHAIN`)

// addOpenSSL adds the constants of openssl and _openssl.
func addOpenSSL(ts *TS, st *moduleState, add func(in, name string, v Value) bool) bool {
	single := func(spec *classSpec) Value {
		t := makeClass(ts, st, spec)
		if t == nil {
			return vm.NULL
		}
		return vm.PyType_GenericAlloc(ts, t, 0)
	}
	providers, lib, ffi := single(classLoadedProviders), single(classLib), single(classFFI)
	if providers.IsNULL() || lib.IsNULL() || ffi.IsNULL() {
		return false
	}
	set := func(name string, v Value) bool {
		return vm.PyObject_SetAttrString(ts, vm.TypeValue(vm.Py_TYPE(lib)), name, v) == 0
	}
	for _, name := range libConditions {
		if !set("Cryptography_HAS_"+name, vm.PyLong_FromLong(0)) {
			return false
		}
	}
	if !set("CRYPTOGRAPHY_PACKAGE_VERSION", newBytes([]byte(packageVersion))) || !add("_openssl", "lib", lib) || !add("_openssl", "ffi", ffi) {
		return false
	}
	for _, v := range []string{"300", "309", "320", "330", "350"} {
		if !add("openssl", "CRYPTOGRAPHY_OPENSSL_"+v+"_OR_GREATER", vm.Py_True) {
			return false
		}
	}
	for _, v := range []string{"LIBRESSL", "BORINGSSL", "AWSLC"} {
		if !add("openssl", "CRYPTOGRAPHY_IS_"+v, vm.Py_False) {
			return false
		}
	}
	return add("openssl", "_legacy_provider_loaded", vm.Py_False) && add("openssl", "_providers", providers)
}

/* ----- ObjectIdentifier */

type oidObject struct {
	vm.Object
	dotted string
}

func init() {
	addClass(&classSpec{
		name: "ObjectIdentifier", layout: vm.LayoutOf[oidObject](0), basicsize: 88, textSignature: "(value)",
		slots: func(t *vm.TypeObject) {
			s := sig("ObjectIdentifier.__new__", "", 0, "value")
			t.TpNew = func(ts *TS, t *vm.TypeObject, args *vm.TupleObject, kwds *vm.DictObject) Value {
				return newFunc(s, func(ts *TS, args []Value) Value { return newOID(ts, t, args[0]) })(ts, t, args, kwds)
			}
			t.TpRepr = func(ts *TS, self Value) Value {
				name, ok := vm.PyUnicode_AsGoString(oidName(ts, self))
				if !ok {
					return vm.NULL
				}
				return vm.PyUnicode_FromString("<ObjectIdentifier(oid=" + vm.ObjectOf[oidObject](self).dotted + ", name=" + name + ")>")
			}
			t.TpHash = func(ts *TS, self Value) vm.Py_hash_t {
				return vm.PyObject_Hash(ts, vm.PyUnicode_FromString(vm.ObjectOf[oidObject](self).dotted))
			}
			t.TpRichcompare = compareEqual(func(_ *TS, a, b Value) bool {
				return vm.ObjectOf[oidObject](a).dotted == vm.ObjectOf[oidObject](b).dotted
			})
			t.TpMethods = []vm.PyMethodDef{
				*method(sig("ObjectIdentifier.__deepcopy__", "($self, _memo)", 0, "_memo"), func(_ *TS, self Value, _ []Value) Value { return self }),
			}
			t.TpGetset = []vm.PyGetSetDef{
				getter("dotted_string", func(o *oidObject) Value { return vm.PyUnicode_FromString(o.dotted) }),
				{Name: "_name", Get: func(ts *TS, self Value, _ any) Value { return oidName(ts, self) }},
			}
		},
	})
}

func newOID(ts *TS, t *vm.TypeObject, value Value) Value {
	if !vm.PyUnicode_Check(value) {
		convertError(ts, value, "value", "PyString")
		return vm.NULL
	}
	text, _ := vm.PyUnicode_AsGoString(value)
	dotted, ok := parseOID(text)
	if !ok {
		return valueError(ts, "error parsing asn1 value: ParseError { kind: InvalidValue }")
	}
	v := vm.PyType_GenericAlloc(ts, t, 0)
	if !v.IsNULL() {
		vm.ObjectOf[oidObject](v).dotted = dotted
	}
	return v
}

// oidName returns the name that the package knows an identifier by.
func oidName(ts *TS, self Value) Value {
	names := attrOf(ts, "hazmat._oid", "_OID_NAMES")
	if names.IsNULL() {
		return vm.NULL
	}
	return vm.PyObject_CallMethodObjArgs(ts, names, vm.PyUnicode_FromString("get"), self, vm.PyUnicode_FromString("Unknown OID"))
}
