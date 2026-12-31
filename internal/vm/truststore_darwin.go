//go:build !orochi_nossl

// The private module _orochi_truststore: the evaluation of a chain of certificates by
// macOS, for truststore (https://github.com/sethmlarson/truststore), which
// calls Security.framework through ctypes. The Python half is
// internal/frozen/orochi/_truststore.py, which the import of truststore's
// module _macos finds in the place of its file (truststoreFrozen).
//
// orochi: none of this is CPython's. The calls are those of truststore's
// _macos.py, in its order. They go through trampolines (truststore_darwin.s),
// as crypto/x509/internal/macos of the Go standard library makes them, which is
// also what names both frameworks to the linker of a program that uses cgo
// (scproxy_darwin.go); and as there, a reference is a uintptr, never an
// unsafe.Pointer. Go's crypto/x509 itself does not do: it takes no further
// anchors and no policy for revoked certificates, and keeps the message of the
// system to itself.
//
// The certificates come from whoever answers a connection. An object that
// cannot be made from them must not get into an array: CoreFoundation ends the
// process for a NULL.
//
// macOS fetches what a chain lacks, and asks whether a certificate is revoked,
// at addresses that are written in the certificates, from a process of its own.
// That would lead out of a sandbox to any address, so a sandbox has none of it.

package vm

import (
	"runtime"
	"strings"
	"unsafe"
)

// The values of <Security/SecBase.h> and <Security/SecPolicy.h>.
const (
	errSecAllocate = -108
	errSecDecode   = -26275

	kSecRevocationUseAnyAvailableMethod   = 3
	kSecRevocationRequirePositiveResponse = 8
)

// The functions called through trampolines (truststore_darwin.s).

var truststore_CFRelease_trampoline_addr uintptr

//go:cgo_import_dynamic truststore_cf_CFRelease CFRelease "/System/Library/Frameworks/CoreFoundation.framework/Versions/A/CoreFoundation"

var truststore_CFStringGetCStringPtr_trampoline_addr uintptr

//go:cgo_import_dynamic truststore_cf_CFStringGetCStringPtr CFStringGetCStringPtr "/System/Library/Frameworks/CoreFoundation.framework/Versions/A/CoreFoundation"

var truststore_CFStringGetLength_trampoline_addr uintptr

//go:cgo_import_dynamic truststore_cf_CFStringGetLength CFStringGetLength "/System/Library/Frameworks/CoreFoundation.framework/Versions/A/CoreFoundation"

var truststore_CFStringGetCString_trampoline_addr uintptr

//go:cgo_import_dynamic truststore_cf_CFStringGetCString CFStringGetCString "/System/Library/Frameworks/CoreFoundation.framework/Versions/A/CoreFoundation"

var truststore_CFStringCreateWithCString_trampoline_addr uintptr

//go:cgo_import_dynamic truststore_cf_CFStringCreateWithCString CFStringCreateWithCString "/System/Library/Frameworks/CoreFoundation.framework/Versions/A/CoreFoundation"

var truststore_CFDataCreate_trampoline_addr uintptr

//go:cgo_import_dynamic truststore_cf_CFDataCreate CFDataCreate "/System/Library/Frameworks/CoreFoundation.framework/Versions/A/CoreFoundation"

var truststore_CFArrayCreateMutable_trampoline_addr uintptr

//go:cgo_import_dynamic truststore_cf_CFArrayCreateMutable CFArrayCreateMutable "/System/Library/Frameworks/CoreFoundation.framework/Versions/A/CoreFoundation"

var truststore_CFArrayAppendValue_trampoline_addr uintptr

//go:cgo_import_dynamic truststore_cf_CFArrayAppendValue CFArrayAppendValue "/System/Library/Frameworks/CoreFoundation.framework/Versions/A/CoreFoundation"

var truststore_CFErrorGetCode_trampoline_addr uintptr

//go:cgo_import_dynamic truststore_cf_CFErrorGetCode CFErrorGetCode "/System/Library/Frameworks/CoreFoundation.framework/Versions/A/CoreFoundation"

var truststore_CFErrorCopyDescription_trampoline_addr uintptr

//go:cgo_import_dynamic truststore_cf_CFErrorCopyDescription CFErrorCopyDescription "/System/Library/Frameworks/CoreFoundation.framework/Versions/A/CoreFoundation"

var truststore_SecCertificateCreateWithData_trampoline_addr uintptr

//go:cgo_import_dynamic truststore_sec_SecCertificateCreateWithData SecCertificateCreateWithData "/System/Library/Frameworks/Security.framework/Versions/A/Security"

var truststore_SecCopyErrorMessageString_trampoline_addr uintptr

//go:cgo_import_dynamic truststore_sec_SecCopyErrorMessageString SecCopyErrorMessageString "/System/Library/Frameworks/Security.framework/Versions/A/Security"

var truststore_SecPolicyCreateSSL_trampoline_addr uintptr

//go:cgo_import_dynamic truststore_sec_SecPolicyCreateSSL SecPolicyCreateSSL "/System/Library/Frameworks/Security.framework/Versions/A/Security"

var truststore_SecPolicyCreateRevocation_trampoline_addr uintptr

//go:cgo_import_dynamic truststore_sec_SecPolicyCreateRevocation SecPolicyCreateRevocation "/System/Library/Frameworks/Security.framework/Versions/A/Security"

var truststore_SecTrustCreateWithCertificates_trampoline_addr uintptr

//go:cgo_import_dynamic truststore_sec_SecTrustCreateWithCertificates SecTrustCreateWithCertificates "/System/Library/Frameworks/Security.framework/Versions/A/Security"

var truststore_SecTrustSetAnchorCertificates_trampoline_addr uintptr

//go:cgo_import_dynamic truststore_sec_SecTrustSetAnchorCertificates SecTrustSetAnchorCertificates "/System/Library/Frameworks/Security.framework/Versions/A/Security"

var truststore_SecTrustSetAnchorCertificatesOnly_trampoline_addr uintptr

//go:cgo_import_dynamic truststore_sec_SecTrustSetAnchorCertificatesOnly SecTrustSetAnchorCertificatesOnly "/System/Library/Frameworks/Security.framework/Versions/A/Security"

var truststore_SecTrustSetNetworkFetchAllowed_trampoline_addr uintptr

//go:cgo_import_dynamic truststore_sec_SecTrustSetNetworkFetchAllowed SecTrustSetNetworkFetchAllowed "/System/Library/Frameworks/Security.framework/Versions/A/Security"

var truststore_SecTrustEvaluateWithError_trampoline_addr uintptr

//go:cgo_import_dynamic truststore_sec_SecTrustEvaluateWithError SecTrustEvaluateWithError "/System/Library/Frameworks/Security.framework/Versions/A/Security"

// truststore_kCFTypeArrayCallBacks returns the address of
// kCFTypeArrayCallBacks, the callbacks of an array that keeps its elements
// alive (truststore_darwin_arm64.s and truststore_darwin_amd64.s).
//
//go:cgo_import_dynamic truststore_cf_kCFTypeArrayCallBacks kCFTypeArrayCallBacks "/System/Library/Frameworks/CoreFoundation.framework/Versions/A/CoreFoundation"
func truststore_kCFTypeArrayCallBacks() uintptr

func cfRelease(cf uintptr) {
	if cf != 0 {
		posix_syscall(truststore_CFRelease_trampoline_addr, cf, 0, 0)
	}
}

func cfStringGetCStringPtr(ref uintptr, encoding uint32) uintptr {
	r1, _, _ := posix_syscallPtr(truststore_CFStringGetCStringPtr_trampoline_addr, ref, uintptr(encoding), 0)
	return r1
}

func cfStringGetLength(ref uintptr) int {
	r1, _, _ := posix_syscall(truststore_CFStringGetLength_trampoline_addr, ref, 0, 0)
	return int(r1)
}

func cfStringGetCString(ref uintptr, buffer unsafe.Pointer, bufferSize int, encoding uint32) bool {
	r1, _, _ := posix_syscall6(truststore_CFStringGetCString_trampoline_addr, ref, uintptr(buffer), uintptr(bufferSize), uintptr(encoding), 0, 0)
	return r1 != 0
}

// cfRefs are references that their holder releases when it is done.
type cfRefs []uintptr

// own adds ref, which may be 0 (NULL), and returns it.
func (r *cfRefs) own(ref uintptr) uintptr {
	if ref != 0 {
		*r = append(*r, ref)
	}
	return ref
}

func (r *cfRefs) release() {
	for _, ref := range *r {
		cfRelease(ref)
	}
	*r = nil
}

// array makes an empty array, or returns 0.
func (r *cfRefs) array() uintptr {
	a, _, _ := posix_syscallPtr(truststore_CFArrayCreateMutable_trampoline_addr, 0, 0, truststore_kCFTypeArrayCallBacks())
	return r.own(a)
}

// cfArrayAppend adds value, which is not 0, to array, which retains it.
func cfArrayAppend(array, value uintptr) {
	posix_syscall(truststore_CFArrayAppendValue_trampoline_addr, array, value, 0)
}

// cfStringText returns the text of the CFString ref up to its first NUL, as C
// reads it, and whether there is one.
func cfStringText(ref uintptr) (string, bool) {
	if ref == 0 {
		return "", false
	}
	if s := cfStringGetCStringPtr(ref, kCFStringEncodingUTF8); s != 0 {
		return scproxy_cstring(s), true
	}
	// A UTF-16 unit is at most three bytes of UTF-8.
	buf := make([]byte, cfStringGetLength(ref)*3+1)
	if !cfStringGetCString(ref, unsafe.Pointer(&buf[0]), len(buf), kCFStringEncodingUTF8) {
		return "", false
	}
	return cstringAt(buf), true
}

// secCertificate returns a certificate of its DER, or 0 with the status that
// says why there is none.
func secCertificate(der string) (uintptr, int32) {
	data, _, _ := posix_syscallPtr(truststore_CFDataCreate_trampoline_addr, 0, uintptr(unsafe.Pointer(unsafe.StringData(der))), uintptr(len(der)))
	runtime.KeepAlive(der)
	if data == 0 {
		return 0, errSecAllocate
	}
	defer cfRelease(data)
	cert, _, _ := posix_syscallPtr(truststore_SecCertificateCreateWithData_trampoline_addr, 0, data, 0)
	if cert == 0 {
		return 0, errSecDecode
	}
	return cert, 0
}

// secErrorMessage returns the system's text for status.
func secErrorMessage(status int32) (string, bool) {
	ref, _, _ := posix_syscallPtr(truststore_SecCopyErrorMessageString_trampoline_addr, uintptr(status), 0, 0)
	defer cfRelease(ref)
	return cfStringText(ref)
}

// secTrustQuery is what evaluate asks. Its strings are Go's: an evaluation goes
// on without the interpreter when the Run is cancelled.
type secTrustQuery struct {
	chain, anchors []string // DER
	hostname       string
	checkHostname  bool
	revocation     bool
	noFetch        bool // the system reaches no address for the evaluation
}

// secTrustAnswer is what the system says.
type secTrustAnswer struct {
	status  int32 // of a call that failed, or 0
	trusted bool
	code    int // of the CFError, if not trusted
	message string
}

// secTrustEvaluate asks the system about q.
func secTrustEvaluate(q secTrustQuery) secTrustAnswer {
	var refs cfRefs
	defer refs.release()

	// The policies: a server's certificate, for the name if it is checked.
	var name uintptr
	if q.checkHostname {
		cname := append([]byte(q.hostname), 0)
		name, _, _ = posix_syscallPtr(truststore_CFStringCreateWithCString_trampoline_addr, 0, uintptr(unsafe.Pointer(&cname[0])), kCFStringEncodingUTF8)
		if refs.own(name) == 0 {
			// Without a name the policy would accept any.
			return secTrustAnswer{status: errSecDecode}
		}
	}
	policies, _, _ := posix_syscallPtr(truststore_SecPolicyCreateSSL_trampoline_addr, 1, name, 0)
	if refs.own(policies) == 0 {
		return secTrustAnswer{status: errSecAllocate}
	}
	if q.revocation {
		revocation, _, _ := posix_syscallPtr(truststore_SecPolicyCreateRevocation_trampoline_addr,
			kSecRevocationUseAnyAvailableMethod|kSecRevocationRequirePositiveResponse, 0, 0)
		both := refs.array()
		if refs.own(revocation) == 0 || both == 0 {
			return secTrustAnswer{status: errSecAllocate}
		}
		cfArrayAppend(both, policies)
		cfArrayAppend(both, revocation)
		policies = both
	}

	chain := refs.array()
	if chain == 0 {
		return secTrustAnswer{status: errSecAllocate}
	}
	for _, der := range q.chain {
		cert, status := secCertificate(der)
		if status == errSecDecode {
			message, _ := secErrorMessage(status)
			return secTrustAnswer{code: int(status), message: message}
		} else if status != 0 {
			return secTrustAnswer{status: status}
		}
		cfArrayAppend(chain, cert)
		cfRelease(cert)
	}
	var trust uintptr
	r, _, _ := posix_syscall(truststore_SecTrustCreateWithCertificates_trampoline_addr, chain, policies, uintptr(unsafe.Pointer(&trust)))
	if refs.own(trust); int32(r) != 0 {
		return secTrustAnswer{status: int32(r)}
	} else if trust == 0 {
		return secTrustAnswer{status: errSecAllocate}
	}

	// The anchors of the program, and always those of the system too.
	anchors := refs.array()
	if anchors == 0 {
		return secTrustAnswer{status: errSecAllocate}
	}
	some := false
	for _, der := range q.anchors {
		cert, status := secCertificate(der)
		if status == errSecDecode {
			// One that the system cannot read makes nothing trusted. A file of
			// many anchors can have such a one, which few servers need.
			continue
		} else if status != 0 {
			return secTrustAnswer{status: status}
		}
		cfArrayAppend(anchors, cert)
		cfRelease(cert)
		some = true
	}
	if some {
		if r, _, _ := posix_syscall(truststore_SecTrustSetAnchorCertificates_trampoline_addr, trust, anchors, 0); int32(r) != 0 {
			return secTrustAnswer{status: int32(r)}
		}
	}
	if r, _, _ := posix_syscall(truststore_SecTrustSetAnchorCertificatesOnly_trampoline_addr, trust, 0, 0); int32(r) != 0 {
		return secTrustAnswer{status: int32(r)}
	}
	if q.noFetch {
		if r, _, _ := posix_syscall(truststore_SecTrustSetNetworkFetchAllowed_trampoline_addr, trust, 0, 0); int32(r) != 0 {
			return secTrustAnswer{status: int32(r)}
		}
	}

	var failure uintptr
	r, _, _ = posix_syscall(truststore_SecTrustEvaluateWithError_trampoline_addr, trust, uintptr(unsafe.Pointer(&failure)), 0)
	refs.own(failure)
	if uint8(r) == 1 { // a bool of C: the other bits of the register say nothing
		return secTrustAnswer{trusted: true}
	}
	var a secTrustAnswer
	if failure != 0 {
		code, _, _ := posix_syscall(truststore_CFErrorGetCode_trampoline_addr, failure, 0, 0)
		a.code = int(code)
		description, _, _ := posix_syscallPtr(truststore_CFErrorCopyDescription_trampoline_addr, failure, 0, 0)
		a.message, _ = cfStringText(refs.own(description))
	}
	return a
}

// truststoreSandboxMax is how many bytes of certificates a sandboxed program
// may have evaluated at a time: they go to a service that all programs of the
// user share. Files of anchors have a few hundred kilobytes.
const truststoreSandboxMax = 4 << 20

const truststore_evaluate_doc = "evaluate($module, certificates, anchors, hostname, revocation, /)\n--\n\n" +
	"Ask macOS whether it trusts a chain of certificates for a TLS server.\n\n" +
	"certificates, with the server's first, and anchors, which are trusted besides\n" +
	"the system's, are lists of DER. hostname is bytes, or None for any name. With\n" +
	"revocation, each certificate needs an answer that it is not revoked.\n" +
	"Return None, or the code and the message of the failure."

// truststore_strings returns the contents of list, a list of bytes.
func truststore_strings(ts *ThreadState, list Value, size *int) ([]string, bool) {
	if !PyList_Check(list) {
		PyErr_Format(ts, PyExc_TypeError, "certificates must be in a list, not %T", list)
		return nil, false
	}
	items := asList(list).ObItem
	out := make([]string, 0, len(items))
	for _, item := range items {
		if !PyBytes_Check(item) {
			PyErr_Format(ts, PyExc_TypeError, "a certificate must be bytes, not %T", item)
			return nil, false
		}
		der := PyBytes_AS_STRING(item)
		*size += len(der)
		out = append(out, der)
	}
	return out, true
}

func truststore_evaluate(ts *ThreadState, _ Value, args []Value) Value {
	if len(args) != 4 {
		PyErr_Format(ts, PyExc_TypeError, "evaluate expected 4 arguments, got %zd", len(args))
		return NULL
	}
	var q secTrustQuery
	var ok bool
	size := 0
	if q.chain, ok = truststore_strings(ts, args[0], &size); !ok {
		return NULL
	}
	if q.anchors, ok = truststore_strings(ts, args[1], &size); !ok {
		return NULL
	}
	if !Is(args[2], Py_None) {
		if !PyBytes_Check(args[2]) {
			PyErr_Format(ts, PyExc_TypeError, "hostname must be bytes or None, not %T", args[2])
			return NULL
		}
		q.checkHostname = true
		q.hostname, _, _ = strings.Cut(PyBytes_AS_STRING(args[2]), "\x00") // a C string
		size += len(q.hostname)
	}
	revocation := PyObject_IsTrue(ts, args[3])
	if revocation < 0 {
		return NULL
	}
	q.revocation = revocation != 0

	if sb := ts.interp.sandbox; sb != nil {
		// Without a network there is no server whose certificate this is, and
		// the system's answer depends on what its user trusts.
		if !sb.HasNet() {
			sb.note(SandboxRefusedNet, "")
			return sandboxRaise(ts, errSandboxDenied, NULL)
		}
		if q.revocation || size > truststoreSandboxMax {
			return sandboxForbid(ts)
		}
		q.noFetch = true
	}

	// The system can take long, as it may fetch from the network.
	a, ok := sock_lookup(ts, nil, func(*ThreadState) secTrustAnswer { return secTrustEvaluate(q) })
	switch {
	case !ok:
		return NULL
	case a.status != 0:
		message, ok := secErrorMessage(a.status)
		if !ok {
			PyErr_Format(ts, PySSLErrorType, "SecureTransport operation returned a non-zero OSStatus: %d", int(a.status))
			return NULL
		}
		// truststore gives the message as it gets it from C.
		PyErr_SetObject(ts, PySSLErrorType, PyBytes_FromStringAndSize(message))
		return NULL
	case a.trusted:
		return Py_None
	}
	if a.message == "" {
		a.message = "Certificate verification failed"
	}
	return PyTuple_Pack(MakeInt(int64(a.code)), PyUnicode_FromString(a.message))
}

var truststore_module = PyModuleDef{
	MName: "_orochi_truststore",
	MDoc:  "The Go part of truststore on macOS.",
	MMethods: []PyMethodDef{
		{MlName: "evaluate", MlMeth: methFastcall(truststore_evaluate), MlFlags: METH_FASTCALL, MlDoc: truststore_evaluate_doc},
	},
	MSlots: perInterpreterGILModuleSlots,
}

func init() {
	PyImport_ExtendInittab([]_inittab{{
		name:     "_orochi_truststore",
		initfunc: func(ts *ThreadState) Value { return PyModule_FromDef(ts, &truststore_module) },
		private:  true,
	}})
}

// truststoreFrozen returns the frozen module for name when that is the module
// _macos of truststore, or of a copy of truststore inside another package, and
// nil otherwise.
func truststoreFrozen(name string) *_frozen {
	if rest, ok := strings.CutSuffix(name, "truststore._macos"); ok && (rest == "" || strings.HasSuffix(rest, ".")) {
		return &truststore_macos
	}
	return nil
}
