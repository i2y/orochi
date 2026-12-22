//go:build !orochi_nossl

// Translates Modules/_ssl.c of CPython 3.15.3 on top of Go's crypto/tls.
//
// orochi: the TLS implementation is Go's crypto/tls, not OpenSSL. The
// Python-visible objects, exceptions, constants and certificate decoding
// follow CPython's _ssl module; TLS operations are driven through the
// memory-BIO engine in sslengine.go.

package vm

import (
	"crypto/rand"
	"crypto/tls"
	"fmt"
	"math"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"weak"
)

const (
	pySslCertNone     = 0
	pySslCertOptional = 1
	pySslCertRequired = 2

	pySslVersionSSL2      = 0
	pySslVersionSSL3      = 1
	pySslVersionTLS       = 2
	pySslVersionTLS1      = 3
	pySslVersionTLS1_1    = 4
	pySslVersionTLS1_2    = 5
	pySslVersionTLSClient = 16
	pySslVersionTLSServer = 17

	pyProtoMinimumSupported = -2
	pyProtoMaximumSupported = -1
	pyProtoSSLv3            = 768
	pyProtoTLSv1            = 769
	pyProtoTLSv1_1          = 770
	pyProtoTLSv1_2          = 771
	pyProtoTLSv1_3          = 772

	pySslEncodingPEM    = 1
	pySslEncodingDER    = 2
	pySslEncodingPEMAux = 0x101

	pySslServer = 0
	pySslClient = 1
)

// Python-visible OpenSSL option bits. They are OpenSSL's ABI values: ssl.py
// exposes them and applications test them, even when crypto/tls has no
// separate switch for the feature.
const (
	sslOpNetscapeReuseCipherTypeBug uint64 = 0x00000002 // no longer exported by OpenSSL 3
	sslOpLegacyServerConnect        uint64 = 0x00000004
	sslOpEnableKTLS                 uint64 = 0x00000008
	sslOpDontInsertEmptyFragments   uint64 = 0x00000800
	sslOpNoTicket                   uint64 = 0x00004000
	sslOpNoCompression              uint64 = 0x00020000
	sslOpCipherServerPreference     uint64 = 0x00400000
	sslOpEnableMiddleboxCompat      uint64 = 0x00100000
	sslOpNoSSLv3                    uint64 = 0x02000000
	sslOpNoTLSv1                    uint64 = 0x04000000
	sslOpNoTLSv1_2                  uint64 = 0x08000000
	sslOpNoTLSv1_1                  uint64 = 0x10000000
	sslOpNoTLSv1_3                  uint64 = 0x20000000
	sslOpNoRenegotiation            uint64 = 0x40000000
	sslOpAll                        uint64 = 0x80000050
	sslOpSingleDHUse                uint64 = 0
	sslOpSingleECDHUse              uint64 = 0
	sslOpNoSSLv2                    uint64 = 0
	sslOpIgnoreUnexpectedEOF        uint64 = 0x00000080
)

const sslDefaultVerifyFlags uint64 = 0x8000 // VERIFY_X509_TRUSTED_FIRST

type sslmoduleState struct {
	PySSLErrorObject           Value
	PySSLCertVerificationError Value
	PySSLZeroReturnError       Value
	PySSLWantReadError         Value
	PySSLWantWriteError        Value
	PySSLSyscallError          Value
	PySSLEOFError              Value
}

var sslStates struct {
	sync.Mutex
	m map[weak.Pointer[Interpreter]]*sslmoduleState
}

// The docstrings of the exceptions (Modules/_ssl.c).
const (
	sslErrorDoc                 = "An error occurred in the SSL implementation."
	sslCertVerificationErrorDoc = "A certificate could not be verified."
	sslZeroReturnErrorDoc       = "SSL/TLS session closed cleanly."
	sslWantReadErrorDoc         = "Non-blocking SSL socket needs to read more data\n" +
		"before the requested operation can be completed."
	sslWantWriteErrorDoc = "Non-blocking SSL socket needs to write more data\n" +
		"before the requested operation can be completed."
	sslSyscallErrorDoc = "System error when attempting SSL operation."
	sslEOFErrorDoc     = "SSL/TLS connection terminated abruptly."
)

// sslErrorStr is SSLError_str: the strerror of the error when it is a str,
// else str(args).
func sslErrorStr(ts *ThreadState, op Value) Value {
	self := cast[PyOSErrorObject](op.O)
	if !self.strerror.IsNULL() && PyUnicode_Check(self.strerror) {
		return self.strerror
	}
	return PyObject_Str(ts, self.args.value())
}

// PySSLErrorType is ssl.SSLError, the type that CPython makes with
// PyType_FromSpecWithBases(&sslerror_type_spec, PyExc_OSError).
// orochi: a static type, shared by the interpreters like the other static
// types and readied with them (sslInitErrorType).
var PySSLErrorType *TypeObject

// sslInitErrorType makes PySSLErrorType.
func sslInitErrorType() {
	t := exceptionType(PyExc_OSError, "ssl.SSLError", sslErrorDoc)
	t.TpFlags |= Py_TPFLAGS_IMMUTABLETYPE
	t.specSlots = true
	t.TpInit, t.TpNew = nil, nil // inherited
	t.TpStr = sslErrorStr
	PySSLErrorType = t
	registerStaticType(t)
}

// sslNewException is PyErr_NewExceptionWithDoc("ssl."+name, doc, base, NULL).
func sslNewException(ts *ThreadState, name, doc string, base Value) Value {
	dict := newDict()
	if PyDict_SetItem(ts, dict.value(), _Py_ID.__doc__.value(), PyUnicode_FromString(doc)) < 0 {
		return NULL
	}
	return PyErr_NewException(ts, "ssl."+name, base, dict)
}

func ssl_get_state(ts *ThreadState) *sslmoduleState {
	interp := ts.interp
	key := weak.Make(interp)
	sslStates.Lock()
	if state := sslStates.m[key]; state != nil {
		sslStates.Unlock()
		return state
	}
	sslStates.Unlock()

	state := &sslmoduleState{}
	state.PySSLErrorObject = typeValue(PySSLErrorType)
	// ssl.CertificateError used to be a subclass of ValueError
	state.PySSLCertVerificationError = sslNewException(ts, "SSLCertVerificationError", sslCertVerificationErrorDoc,
		PyTuple_Pack(state.PySSLErrorObject, typeValue(PyExc_ValueError)))
	state.PySSLZeroReturnError = sslNewException(ts, "SSLZeroReturnError", sslZeroReturnErrorDoc, state.PySSLErrorObject)
	state.PySSLWantWriteError = sslNewException(ts, "SSLWantWriteError", sslWantWriteErrorDoc, state.PySSLErrorObject)
	state.PySSLWantReadError = sslNewException(ts, "SSLWantReadError", sslWantReadErrorDoc, state.PySSLErrorObject)
	state.PySSLSyscallError = sslNewException(ts, "SSLSyscallError", sslSyscallErrorDoc, state.PySSLErrorObject)
	state.PySSLEOFError = sslNewException(ts, "SSLEOFError", sslEOFErrorDoc, state.PySSLErrorObject)
	if state.PySSLCertVerificationError.IsNULL() || state.PySSLZeroReturnError.IsNULL() ||
		state.PySSLWantReadError.IsNULL() || state.PySSLWantWriteError.IsNULL() ||
		state.PySSLSyscallError.IsNULL() || state.PySSLEOFError.IsNULL() {
		return nil
	}

	sslStates.Lock()
	defer sslStates.Unlock()
	if prior := sslStates.m[key]; prior != nil {
		return prior
	}
	if sslStates.m == nil {
		sslStates.m = make(map[weak.Pointer[Interpreter]]*sslmoduleState)
	}
	sslStates.m[key] = state
	runtime.AddCleanup(interp, func(key weak.Pointer[Interpreter]) {
		sslStates.Lock()
		delete(sslStates.m, key)
		sslStates.Unlock()
	}, key)
	return state
}

func sslErrorType(state *sslmoduleState, v Value) *TypeObject {
	if v.IsNULL() || !PyType_Check(v) {
		return PyExc_Exception
	}
	return asType(v)
}

// fillAndSetSSLError translates CPython's fill_and_set_sslerror. errno is
// OpenSSL's reason code when one is available; errstr is the message that
// becomes strerror. library and reason are Python-visible uppercase names.
func fillAndSetSSLError(ts *ThreadState, state *sslmoduleState, exc Value, errno int,
	errstr, library, reason string, verifyCode int, verifyMessage string, line int) {

	if state == nil {
		state = ssl_get_state(ts)
	}
	if state == nil {
		return
	}
	if exc.IsNULL() {
		exc = state.PySSLErrorObject
	}
	msg := errstr
	if library != "" || reason != "" {
		bracket := reason
		if library != "" {
			if reason != "" {
				bracket = library + ": " + reason
			} else {
				bracket = library
			}
		}
		msg = "[" + bracket + "] " + errstr
	}
	if verifyMessage != "" {
		msg += ": " + verifyMessage
	}
	if line != 0 {
		msg += fmt.Sprintf(" (_ssl.c:%d)", line)
	}
	args := PyTuple_Pack(MakeInt(int64(errno)), PyUnicode_FromString(msg))
	err := PyObject_CallObject(ts, exc, args)
	if err.IsNULL() {
		return
	}
	setattr := func(name string, value Value) bool {
		return PyObject_SetAttrString(ts, err, name, value) == 0
	}
	if library != "" {
		if !setattr("library", PyUnicode_FromString(library)) {
			return
		}
	} else if !setattr("library", Py_None) {
		return
	}
	if reason != "" {
		if !setattr("reason", PyUnicode_FromString(reason)) {
			return
		}
	} else if !setattr("reason", Py_None) {
		return
	}
	if verifyCode >= 0 {
		if !setattr("verify_code", MakeInt(int64(verifyCode))) {
			return
		}
	}
	if verifyMessage != "" {
		if !setattr("verify_message", PyUnicode_FromString(verifyMessage)) {
			return
		}
	}
	PyErr_SetObject(ts, sslErrorType(state, exc), err)
}

func setSSLErrorString(ts *ThreadState, state *sslmoduleState, exc Value, msg string, line int) {
	fillAndSetSSLError(ts, state, exc, 1, msg, "SSL", "SSL_ERROR_SSL", -1, "", line)
}

func sslErrNoMemory(ts *ThreadState) {
	PyErr_NoMemory(ts)
}

func sslIndexBool(v Value) int {
	if Is(v, Py_True) {
		return 1
	}
	return 0
}

// ---- RAND helpers -------------------------------------------------------

func _ssl_RAND_bytes_impl(ts *ThreadState, self Value, n int) Value {
	if n < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "num must be positive")
		return NULL
	}
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		PyErr_SetString(ts, PyExc_RuntimeError, "cryptographic random number generator failed")
		return NULL
	}
	return PyBytes_FromStringAndSize(string(buf))
}

func sslRANDStatus(ts *ThreadState, self Value) Value { return Py_True }

// _ssl_RAND_add_impl: crypto/rand does not accept entropy samples, so the
// data is validated by the caller and dropped.
func _ssl_RAND_add_impl(ts *ThreadState, self Value, view *Py_buffer, entropy float64) Value {
	return Py_None
}

// ---- MemoryBIO ----------------------------------------------------------

type PySSLMemoryBIO struct {
	Object
	mu         sync.Mutex
	buf        []byte
	off        int
	eofWritten bool
	notify     chan struct{}
	generation uint64
}

func sslMemoryBIOCast(op Value) *PySSLMemoryBIO { return cast[PySSLMemoryBIO](op.O) }

func sslBIOPendingLocked(bio *PySSLMemoryBIO) int { return len(bio.buf) - bio.off }

func sslBIOConsumeLocked(bio *PySSLMemoryBIO, n int) {
	if n > sslBIOPendingLocked(bio) {
		n = sslBIOPendingLocked(bio)
	}
	bio.off += n
	if bio.off == len(bio.buf) {
		bio.buf = bio.buf[:0]
		bio.off = 0
		return
	}
	if bio.off >= 4096 && bio.off*2 >= len(bio.buf) {
		copy(bio.buf, bio.buf[bio.off:])
		bio.buf = bio.buf[:len(bio.buf)-bio.off]
		bio.off = 0
	}
}

// sslBIOLen is the number of bytes that wait in bio.
func sslBIOLen(bio *PySSLMemoryBIO) int {
	bio.mu.Lock()
	n := sslBIOPendingLocked(bio)
	bio.mu.Unlock()
	return n
}

var PySSLMemoryBIOType TypeObject

func memoryBIONew(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	baseTp := &PySSLMemoryBIOType
	if (typ == baseTp || isFunc(typ.TpInit, baseTp.TpInit)) && !_PyArg_NoPositional(ts, "MemoryBIO", args) {
		return NULL
	}
	if (typ == baseTp || isFunc(typ.TpInit, baseTp.TpInit)) && !_PyArg_NoKeywords(ts, "MemoryBIO", kwds) {
		return NULL
	}
	obj := PyType_GenericAlloc(ts, typ, 0)
	if !obj.IsNULL() {
		sslMemoryBIOCast(obj).notify = make(chan struct{}, 1)
	}
	return obj
}

func memoryBIOPendingGet(ts *ThreadState, obj Value, closure any) Value {
	bio := sslMemoryBIOCast(obj)
	bio.mu.Lock()
	n := sslBIOPendingLocked(bio)
	bio.mu.Unlock()
	return MakeInt(int64(n))
}

func memoryBIOEOFGet(ts *ThreadState, obj Value, closure any) Value {
	bio := sslMemoryBIOCast(obj)
	bio.mu.Lock()
	eof := bio.eofWritten && sslBIOPendingLocked(bio) == 0
	bio.mu.Unlock()
	return PyBool_FromLong(eof)
}

func _ssl_MemoryBIO_read_impl(ts *ThreadState, self Value, length int) Value {
	bio := sslMemoryBIOCast(self)
	bio.mu.Lock()
	avail := sslBIOPendingLocked(bio)
	if length < 0 || length > avail {
		length = avail
	}
	out := string(bio.buf[bio.off : bio.off+length])
	sslBIOConsumeLocked(bio, length)
	bio.mu.Unlock()
	return PyBytes_FromStringAndSize(out)
}

func sslMemoryBIOSignal(bio *PySSLMemoryBIO) {
	if bio.notify != nil {
		select {
		case bio.notify <- struct{}{}:
		default:
		}
	}
}

func _ssl_MemoryBIO_write_impl(ts *ThreadState, self Value, data []byte) Value {
	bio := sslMemoryBIOCast(self)
	if len(data) > math.MaxInt32 {
		PyErr_Format(ts, PyExc_OverflowError, "string longer than %d bytes", math.MaxInt32)
		return NULL
	}
	bio.mu.Lock()
	if bio.eofWritten {
		bio.mu.Unlock()
		state := ssl_get_state(ts)
		if state == nil {
			return NULL
		}
		PyErr_SetString(ts, sslErrorType(state, state.PySSLErrorObject), "cannot write() after write_eof()")
		return NULL
	}
	bio.buf = append(bio.buf, data...)
	bio.generation++
	n := len(data)
	sslMemoryBIOSignal(bio)
	bio.mu.Unlock()
	return MakeInt(int64(n))
}

func memoryBIOWriteEOF(ts *ThreadState, self Value) Value {
	bio := sslMemoryBIOCast(self)
	bio.mu.Lock()
	bio.eofWritten = true
	bio.generation++
	sslMemoryBIOSignal(bio)
	bio.mu.Unlock()
	return Py_None
}

// bytesLikeBytes copies the bytes of a bytes-like object. Contiguous
// memoryviews are accepted, as CPython's y* buffer converter accepts them.
func bytesLikeBytes(ts *ThreadState, arg Value) ([]byte, bool) {
	if PyBytes_Check(arg) {
		return []byte(func() string { s, _ := PyBytes_AsString(ts, arg); return s }()), true
	}
	if PyByteArray_Check(arg) {
		return []byte(PyByteArray_AsString(arg)), true
	}
	var view Py_buffer
	if PyObject_GetBuffer(ts, arg, &view, PyBUF_SIMPLE) < 0 {
		return nil, false
	}
	data := append([]byte(nil), view.Buf[:view.Len]...)
	PyBuffer_Release(ts, &view)
	return data, true
}

// ---- SSL contexts --------------------------------------------------------

type PySSLContext struct {
	Object
	mu sync.Mutex

	protocol      int
	checkHostname bool
	verifyMode    int
	options       uint64
	verifyFlags   uint64
	hostFlags     uint64
	minVersion    int
	maxVersion    int
	numTickets    int

	alpnWire     []byte
	cipherString string
	// ciphersuites are the TLS 1.3 suites of set_ciphersuites, by id, in
	// order; nil until it is called.
	ciphersuites    []uint16
	ciphersuitesSet bool

	// certSlots are the CERT_PKEY slots of the CERT, by key type;
	// certificates are those that have a chain and a key, which
	// connections use.
	certSlots      []*sslCertSlot
	certificates   []tls.Certificate
	hasCertificate bool
	// groupsSet is whether set_ecdh_curve or set_groups replaced the
	// default groups of the context with groups (SSL_CTX_set1_groups).
	groupsSet bool
	groups    []tls.CurveID

	// serverSigalgs and clientSigalgs are the lists that
	// set_server_sigalgs and set_client_sigalgs took, nil until then.
	serverSigalgs []tls.SignatureScheme
	clientSigalgs []tls.SignatureScheme

	// store is the X509_STORE of the SSL_CTX (sslx509store.go), with a
	// lock of its own; securityLevel is the sec_level of its CERT, which
	// @SECLEVEL in the cipher string sets.
	store         *sslX509Store
	securityLevel int

	sniCallback Value
	// sniSet is whether sniCallback is set: OpenSSL's servername callback
	// is installed on the SSL_CTX, which a handshake reads without the
	// interpreter lock.
	sniSet         atomic.Bool
	keylogFilename Value
	msgCallback    Value
	keylogFile     *os.File

	sessionStats     map[string]int
	sessionTicketKey [32]byte
}

func sslContextCast(op Value) *PySSLContext { return cast[PySSLContext](op.O) }

var PySSLContextType TypeObject

func sslContextNew(ts *ThreadState, typ *TypeObject, args *TupleObject, kwds *DictObject) Value {
	baseTp := &PySSLContextType
	if (typ == baseTp || isFunc(typ.TpInit, baseTp.TpInit)) && !_PyArg_NoKeywords(ts, "_SSLContext", kwds) {
		return NULL
	}
	if !_PyArg_CheckPositional(ts, "_SSLContext", len(args.ObItem), 1, 1) {
		return NULL
	}
	protocol := PyLong_AsInt(ts, args.ObItem[0])
	if protocol == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	valid := false
	fixed := false
	switch protocol {
	case pySslVersionTLS, pySslVersionTLSClient, pySslVersionTLSServer:
		valid = true
	case pySslVersionTLS1_2:
		valid, fixed = true, true
	case pySslVersionTLS1, pySslVersionTLS1_1:
		// orochi: TLS 1.0 and 1.1 are not implemented, as in an OpenSSL
		// without their methods, where the constants do not exist.
		valid = false
	}
	if !valid {
		PyErr_Format(ts, PyExc_ValueError, "invalid or unsupported protocol version %i", protocol)
		return NULL
	}
	if protocol == pySslVersionTLS || protocol == pySslVersionTLS1_2 {
		name := "ssl.PROTOCOL_TLS is deprecated"
		if protocol == pySslVersionTLS1_2 {
			name = "ssl.PROTOCOL_TLSv1_2 is deprecated"
		}
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, name, 2) != 0 {
			return NULL
		}
	}
	objv := PyType_GenericAlloc(ts, typ, 0)
	if objv.IsNULL() {
		return NULL
	}
	self := sslContextCast(objv)
	self.protocol = protocol
	self.options = (sslOpAll &^ sslOpDontInsertEmptyFragments) | sslOpNoSSLv2 |
		sslOpNoSSLv3 | sslOpNoCompression | sslOpCipherServerPreference | sslOpEnableMiddleboxCompat |
		sslOpSingleDHUse | sslOpSingleECDHUse
	self.verifyFlags = sslDefaultVerifyFlags
	self.store = newSSLX509Store()
	self.securityLevel = 2 // SSL_CTX_set_cipher_list(ctx, "@SECLEVEL=2:...")
	self.hostFlags = 4     // X509_HOST_FLAG_NO_PARTIAL_WILDCARDS
	self.minVersion = pyProtoTLSv1_2
	self.maxVersion = pyProtoMaximumSupported
	self.numTickets = 2
	self.cipherString = "@SECLEVEL=2:ECDH+AESGCM:ECDH+CHACHA20:ECDH+AES:DHE+AES:!aNULL:!eNULL:!aDSS:!SHA1:!AESCCM"
	self.sessionStats = make(map[string]int)
	_, _ = rand.Read(self.sessionTicketKey[:])
	if protocol == pySslVersionTLSClient {
		self.checkHostname = true
		self.verifyMode = pySslCertRequired
	} else {
		self.verifyMode = pySslCertNone
	}
	if fixed {
		// TLSv1_2_method: the method fixes the version, not these limits.
		self.minVersion = pyProtoMinimumSupported
		self.maxVersion = pyProtoMaximumSupported
	}
	return objv
}

func sslContextProtocolGet(ts *ThreadState, obj Value, closure any) Value {
	return MakeInt(int64(sslContextCast(obj).protocol))
}

func sslContextCheckHostnameGet(ts *ThreadState, obj Value, closure any) Value {
	return PyBool_FromLong(sslContextCast(obj).checkHostname)
}

func sslContextCheckHostnameSet(ts *ThreadState, obj Value, checkHostname bool) int {
	ctx := sslContextCast(obj)
	ctx.mu.Lock()
	if checkHostname && ctx.verifyMode == pySslCertNone {
		// check_hostname = True sets verify_mode = CERT_REQUIRED
		ctx.verifyMode = pySslCertRequired
	}
	ctx.checkHostname = checkHostname
	ctx.mu.Unlock()
	return 0
}

func sslContextVerifyModeGet(ts *ThreadState, obj Value, closure any) Value {
	return MakeInt(int64(sslContextCast(obj).verifyMode))
}

func sslContextVerifyModeSet(ts *ThreadState, obj Value, n int) int {
	ctx := sslContextCast(obj)
	ctx.mu.Lock()
	defer ctx.mu.Unlock()
	if n == pySslCertNone && ctx.checkHostname {
		PyErr_SetString(ts, PyExc_ValueError, "Cannot set verify_mode to CERT_NONE when check_hostname is enabled.")
		return -1
	}
	if n != pySslCertNone && n != pySslCertOptional && n != pySslCertRequired {
		PyErr_SetString(ts, PyExc_ValueError, "invalid value for verify_mode")
		return -1
	}
	ctx.verifyMode = n
	return 0
}

func sslContextOptionsGet(ts *ThreadState, obj Value, closure any) Value {
	return PyLong_FromUnsignedLongLong(sslContextCast(obj).options)
}

func sslContextOptionsSet(ts *ThreadState, obj Value, newOpts uint64) int {
	ctx := sslContextCast(obj)
	opt_no := sslOpNoSSLv2 | sslOpNoSSLv3 | sslOpNoTLSv1 | sslOpNoTLSv1_1 | sslOpNoTLSv1_2 | sslOpNoTLSv1_3
	ctx.mu.Lock()
	opts := ctx.options
	ctx.mu.Unlock()
	set := ^opts & newOpts
	if set&opt_no != 0 {
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
			"ssl.OP_NO_SSL*/ssl.OP_NO_TLS* options are deprecated", 2) < 0 {
			return -1
		}
	}
	ctx.mu.Lock()
	ctx.options = newOpts
	ctx.mu.Unlock()
	return 0
}

func sslContextVerifyFlagsGet(ts *ThreadState, obj Value, closure any) Value {
	return PyLong_FromUnsignedLongLong(sslContextCast(obj).verifyFlags)
}

// sslContextVerifyFlagsSet is set_verify_flags: the flags to clear are
// cleared (X509_VERIFY_PARAM_clear_flags) and those to set are set
// (X509_VERIFY_PARAM_set_flags, which also sets X509_V_FLAG_POLICY_CHECK
// when one of X509_V_FLAG_POLICY_MASK is set).
func sslContextVerifyFlagsSet(ts *ThreadState, obj Value, newFlags uint64) int {
	ctx := sslContextCast(obj)
	flags := ctx.verifyFlags
	clear := flags &^ newFlags
	set := ^flags & newFlags
	if clear != 0 {
		flags &^= clear
	}
	if set != 0 {
		flags |= set
		if set&X509_V_FLAG_POLICY_MASK != 0 {
			flags |= X509_V_FLAG_POLICY_CHECK
		}
	}
	ctx.verifyFlags = flags
	return 0
}

func sslContextHostFlagsGet(ts *ThreadState, obj Value, closure any) Value {
	return MakeInt(int64(sslContextCast(obj).hostFlags))
}

func sslVersionRangeGet(max bool) func(ts *ThreadState, obj Value, closure any) Value {
	return func(ts *ThreadState, obj Value, closure any) Value {
		ctx := sslContextCast(obj)
		if max {
			return MakeInt(int64(ctx.maxVersion))
		}
		return MakeInt(int64(ctx.minVersion))
	}
}

// sslSetMinMaxProtoVersion is set_min_max_proto_version; what is 0 for the
// minimum and 1 for the maximum.
func sslSetMinMaxProtoVersion(ts *ThreadState, obj, arg Value, what int) int {
	ctx := sslContextCast(obj)
	var v int
	if !PyArg_Parse(ts, arg, "i", &v) {
		return -1
	}
	if ctx.protocol != pySslVersionTLS && ctx.protocol != pySslVersionTLSClient && ctx.protocol != pySslVersionTLSServer {
		PyErr_SetString(ts, PyExc_ValueError, "The context's protocol doesn't support modification of highest and lowest version.")
		return -1
	}
	// check for deprecations and supported values
	switch v {
	case pyProtoSSLv3:
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "ssl.TLSVersion.SSLv3 is deprecated", 2) < 0 {
			return -1
		}
	case pyProtoTLSv1:
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "ssl.TLSVersion.TLSv1 is deprecated", 2) < 0 {
			return -1
		}
	case pyProtoTLSv1_1:
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning, "ssl.TLSVersion.TLSv1_1 is deprecated", 2) < 0 {
			return -1
		}
	case pyProtoMinimumSupported, pyProtoMaximumSupported, pyProtoTLSv1_2, pyProtoTLSv1_3:
		// ok
	default:
		PyErr_Format(ts, PyExc_ValueError, "Unsupported TLS/SSL version 0x%x", uint32(v))
		return -1
	}
	if what == 0 {
		if v == pyProtoMaximumSupported {
			// Emulate max for set_min_proto_version
			v = pyProtoTLSv1_3
		}
	} else {
		if v == pyProtoMinimumSupported {
			// Emulate min for set_max_proto_version
			v = pyProtoTLSv1
		}
	}
	ctx.mu.Lock()
	if what == 0 {
		ctx.minVersion = v
	} else {
		ctx.maxVersion = v
	}
	ctx.mu.Unlock()
	return 0
}

func sslContextNumTicketsGet(ts *ThreadState, obj Value, closure any) Value {
	return MakeInt(int64(sslContextCast(obj).numTickets))
}

func sslContextNumTicketsSet(ts *ThreadState, obj Value, num int64) int {
	if num < 0 {
		PyErr_SetString(ts, PyExc_ValueError, "value must be non-negative")
		return -1
	}
	ctx := sslContextCast(obj)
	if ctx.protocol != pySslVersionTLSServer {
		PyErr_SetString(ts, PyExc_ValueError, "SSLContext is not a server context.")
		return -1
	}
	ctx.numTickets = int(num)
	return 0
}

func sslContextPostHandshakeAuthGet(ts *ThreadState, obj Value, closure any) Value {
	// crypto/tls has no post-handshake authentication. As with an OpenSSL
	// build without the feature, the property exists but reads as None.
	return Py_None
}

// sslContextSecurityLevel is get_security_level: SSL_CTX_get_security_level.
func sslContextSecurityLevel(ts *ThreadState, obj Value, closure any) Value {
	ctx := sslContextCast(obj)
	ctx.mu.Lock()
	level := ctx.securityLevel
	ctx.mu.Unlock()
	return MakeInt(int64(level))
}

func sslContextSetALPNProtocols(ts *ThreadState, self Value, protos []byte) Value {
	// SSL_CTX_set_alpn_protos refuses a list that is not a sequence of
	// non-empty length-prefixed names; _ssl reports that as a MemoryError.
	for rest := protos; len(rest) > 0; {
		n := int(rest[0])
		if n == 0 || n >= len(rest) {
			return PyErr_NoMemory(ts)
		}
		rest = rest[1+n:]
	}
	sslContextCast(self).alpnWire = append([]byte(nil), protos...)
	return Py_None
}

func sslContextSetECDHCurve(ts *ThreadState, self, nameV Value) Value {
	var nameBytes Value
	if PyUnicode_FSConverter(ts, nameV, &nameBytes) == 0 {
		return NULL
	}
	// OBJ_sn2nid takes the short name of any object; SSL_CTX_set1_groups
	// then takes only those of TLS groups, without an error of its own.
	name := PyBytes_AS_STRING(nameBytes)
	if sslOBJsn2nid(name) == 0 {
		PyErr_Format(ts, PyExc_ValueError, "unknown elliptic curve name %R", nameV)
		return NULL
	}
	if _, ok := sslTLSGroups[name]; !ok {
		fillAndSetSSLError(ts, ssl_get_state(ts), NULL, 0, "unknown error (0x0)", "", "", -1, "", 5225)
		return NULL
	}
	ctx := sslContextCast(self)
	ctx.mu.Lock()
	ctx.groupsSet, ctx.groups = true, []tls.CurveID{sslTLSGroups[name]}
	ctx.mu.Unlock()
	return Py_None
}

var (
	sslSNToNIDOnce sync.Once
	sslSNToNID     map[string]int
)

// sslOBJsn2nid is OBJ_sn2nid: the NID of the object whose short name is
// sn, 0 if none.
func sslOBJsn2nid(sn string) int {
	sslSNToNIDOnce.Do(func() {
		sslSNToNID = make(map[string]int, len(sslOIDByNID))
		for nid := range sslOIDByNID {
			info, assigned := sslNID2Info(nid)
			if !assigned {
				continue
			}
			if old, ok := sslSNToNID[info.shortName]; !ok || nid < old {
				sslSNToNID[info.shortName] = nid
			}
		}
	})
	return sslSNToNID[sn]
}

// sslContextSetPSKClientCallback and sslContextSetPSKServerCallback are the
// impls of a build without PSK (OPENSSL_NO_PSK): crypto/tls has no TLS-PSK.
func sslContextSetPSKClientCallback(ts *ThreadState, self, callback Value) Value {
	PyErr_SetString(ts, PyExc_NotImplementedError, "TLS-PSK is not supported by your OpenSSL version.")
	return NULL
}

func sslContextSetPSKServerCallback(ts *ThreadState, self, callback Value) Value {
	PyErr_SetString(ts, PyExc_NotImplementedError, "TLS-PSK is not supported by your OpenSSL version.")
	return NULL
}

func sslContextSessionStats(ts *ThreadState, self Value) Value {
	ctx := sslContextCast(self)
	ctx.mu.Lock()
	d := PyDict_New()
	for _, k := range []string{"number", "connect", "connect_good", "connect_renegotiate", "accept", "accept_good", "accept_renegotiate", "hits", "misses", "timeouts", "cache_full"} {
		PyDict_SetItemString(ts, d, k, MakeInt(int64(ctx.sessionStats[k])))
	}
	ctx.mu.Unlock()
	return d
}

// ---- module and type initialization --------------------------------------

func init() {
	PySSLMemoryBIOType = TypeObject{
		TpName:      "_ssl.MemoryBIO",
		specSlots:   true,
		TpBasicsize: 32,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_IMMUTABLETYPE,
		TpNew:       memoryBIONew,
		TpMethods: []PyMethodDef{
			{MlName: "read", MlMeth: methFastcall(_ssl_MemoryBIO_read), MlFlags: METH_FASTCALL, MlDoc: "read($self, size=-1, /)\n--\n\nRead up to size bytes from the memory BIO.\n\nIf size is not specified, read the entire buffer.\nIf the return value is an empty bytes instance, this means either\nEOF or that no data is available. Use the \"eof\" property to\ndistinguish between the two."},
			{MlName: "write", MlMeth: methO(_ssl_MemoryBIO_write), MlFlags: METH_O, MlDoc: "write($self, b, /)\n--\n\nWrites the bytes b into the memory BIO.\n\nReturns the number of bytes written."},
			{MlName: "write_eof", MlMeth: methNoargs(memoryBIOWriteEOF), MlFlags: METH_NOARGS, MlDoc: "write_eof($self, /)\n--\n\nWrite an EOF marker to the memory BIO.\n\nWhen all data has been read, the \"eof\" property will be True."},
		},
		TpGetset: []PyGetSetDef{
			{Name: "pending", Get: memoryBIOPendingGet, Doc: "The number of bytes pending in the memory BIO."},
			{Name: "eof", Get: memoryBIOEOFGet, Doc: "Whether the memory BIO is at EOF."},
		},
		layout: layoutOf[PySSLMemoryBIO](0),
	}

	PySSLContextType = TypeObject{
		TpName:      "_ssl._SSLContext",
		specSlots:   true,
		TpBasicsize: 120, // sizeof(PySSLContext)
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_IMMUTABLETYPE,
		TpNew:       sslContextNew,
		TpMethods: []PyMethodDef{
			{MlName: "_wrap_socket", MlMeth: methFastcallKw(_ssl__SSLContext__wrap_socket), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: "_wrap_socket($self, /, sock, server_side, server_hostname=None, *,\n             owner=None, session=None)\n--\n\n"},
			{MlName: "_wrap_bio", MlMeth: methFastcallKw(_ssl__SSLContext__wrap_bio), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: "_wrap_bio($self, /, incoming, outgoing, server_side,\n          server_hostname=None, *, owner=None, session=None)\n--\n\n"},
			{MlName: "set_ciphers", MlMeth: methO(_ssl__SSLContext_set_ciphers), MlFlags: METH_O, MlDoc: "set_ciphers($self, cipherlist, /)\n--\n\n"},
			{MlName: "set_ciphersuites", MlMeth: methO(_ssl__SSLContext_set_ciphersuites), MlFlags: METH_O, MlDoc: "set_ciphersuites($self, ciphersuites, /)\n--\n\n"},
			{MlName: "set_groups", MlMeth: methO(_ssl__SSLContext_set_groups), MlFlags: METH_O, MlDoc: "set_groups($self, grouplist, /)\n--\n\n"},
			{MlName: "set_client_sigalgs", MlMeth: methO(_ssl__SSLContext_set_client_sigalgs), MlFlags: METH_O, MlDoc: "set_client_sigalgs($self, sigalgslist, /)\n--\n\n"},
			{MlName: "set_server_sigalgs", MlMeth: methO(_ssl__SSLContext_set_server_sigalgs), MlFlags: METH_O, MlDoc: "set_server_sigalgs($self, sigalgslist, /)\n--\n\n"},
			{MlName: "_set_alpn_protocols", MlMeth: methO(_ssl__SSLContext__set_alpn_protocols), MlFlags: METH_O, MlDoc: "_set_alpn_protocols($self, protos, /)\n--\n\n"},
			{MlName: "load_cert_chain", MlMeth: methFastcallKw(_ssl__SSLContext_load_cert_chain), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: "load_cert_chain($self, /, certfile, keyfile=None, password=None)\n--\n\n"},
			{MlName: "load_dh_params", MlMeth: methO(_ssl__SSLContext_load_dh_params), MlFlags: METH_O, MlDoc: "load_dh_params($self, path, /)\n--\n\n"},
			{MlName: "load_verify_locations", MlMeth: methFastcallKw(_ssl__SSLContext_load_verify_locations), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: "load_verify_locations($self, /, cafile=None, capath=None, cadata=None)\n--\n\n"},
			{MlName: "session_stats", MlMeth: methNoargs(sslContextSessionStats), MlFlags: METH_NOARGS, MlDoc: "session_stats($self, /)\n--\n\n"},
			{MlName: "set_default_verify_paths", MlMeth: methNoargs(sslContextSetDefaultVerifyPaths), MlFlags: METH_NOARGS, MlDoc: "set_default_verify_paths($self, /)\n--\n\n"},
			{MlName: "set_ecdh_curve", MlMeth: methO(_ssl__SSLContext_set_ecdh_curve), MlFlags: METH_O, MlDoc: "set_ecdh_curve($self, name, /)\n--\n\n"},
			{MlName: "cert_store_stats", MlMeth: methNoargs(sslContextCertStoreStats), MlFlags: METH_NOARGS, MlDoc: "cert_store_stats($self, /)\n--\n\nReturns quantities of loaded X.509 certificates.\n\nX.509 certificates with a CA extension and certificate revocation\nlists inside the context's cert store.\n\nNOTE: Certificates in a capath directory aren't loaded unless they\nhave been used at least once."},
			{MlName: "get_ca_certs", MlMeth: methFastcallKw(_ssl__SSLContext_get_ca_certs), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: "get_ca_certs($self, /, binary_form=False)\n--\n\nReturns a list of dicts with information of loaded CA certs.\n\nIf the optional argument is True, returns a DER-encoded copy of the\nCA certificate.\n\nNOTE: Certificates in a capath directory aren't loaded unless they\nhave been used at least once."},
			{MlName: "get_ciphers", MlMeth: methNoargs(sslContextGetCiphers), MlFlags: METH_NOARGS, MlDoc: "get_ciphers($self, /)\n--\n\n"},
			{MlName: "get_groups", MlMeth: methFastcallKw(_ssl__SSLContext_get_groups), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: "get_groups($self, /, *, include_aliases=False)\n--\n\n"},
			{MlName: "set_psk_client_callback", MlMeth: methFastcallKw(_ssl__SSLContext_set_psk_client_callback), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: "set_psk_client_callback($self, /, callback)\n--\n\n"},
			{MlName: "set_psk_server_callback", MlMeth: methFastcallKw(_ssl__SSLContext_set_psk_server_callback), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: "set_psk_server_callback($self, /, callback, identity_hint=None)\n--\n\n"},
		},
		TpGetset: []PyGetSetDef{
			{Name: "check_hostname", Get: sslContextCheckHostnameGet, Set: _ssl__SSLContext_check_hostname_set},
			{Name: "_host_flags", Get: sslContextHostFlagsGet, Set: _ssl__SSLContext__host_flags_set},
			{Name: "minimum_version", Get: sslVersionRangeGet(false), Set: _ssl__SSLContext_minimum_version_set},
			{Name: "maximum_version", Get: sslVersionRangeGet(true), Set: _ssl__SSLContext_maximum_version_set},
			{Name: "keylog_filename", Get: sslContextKeylogFilenameGet, Set: sslContextKeylogFilenameSet},
			{Name: "_msg_callback", Get: sslContextMsgCallbackGet, Set: sslContextMsgCallbackSet},
			{Name: "sni_callback", Get: sslContextSNICallbackGet, Set: sslContextSNICallbackSet, Doc: "Set a callback that will be called when a server name is provided by the SSL/TLS client in the SNI extension.\n\nIf the argument is None then the callback is disabled.  The method\nis called with the SSLSocket, the server name as a string, and the\nSSLContext object.\n\nSee RFC 6066 for details of the SNI extension."},
			{Name: "num_tickets", Get: sslContextNumTicketsGet, Set: _ssl__SSLContext_num_tickets_set, Doc: "Control the number of TLSv1.3 session tickets."},
			{Name: "options", Get: sslContextOptionsGet, Set: _ssl__SSLContext_options_set},
			{Name: "post_handshake_auth", Get: sslContextPostHandshakeAuthGet},
			{Name: "protocol", Get: sslContextProtocolGet},
			{Name: "verify_flags", Get: sslContextVerifyFlagsGet, Set: _ssl__SSLContext_verify_flags_set},
			{Name: "verify_mode", Get: sslContextVerifyModeGet, Set: _ssl__SSLContext_verify_mode_set},
			{Name: "security_level", Get: sslContextSecurityLevel, Doc: "The current security level."},
		},
		layout: layoutOf[PySSLContext](0),
	}

	sslInitObjectTypes()
	sslInitErrorType()
	for _, t := range []*TypeObject{&PySSLContextType, &PySSLMemoryBIOType, &PySSLSessionType, &PySSLCertificateType, &PySSLSocketType} {
		registerStaticType(t)
	}
	PyImport_AppendInittab("_ssl", PyInit__ssl)
}

func sslModuleAddInt(ts *ThreadState, m Value, name string, value int64) int {
	return PyModule_AddIntConstant(ts, m, name, value)
}

func sslmoduleExec(ts *ThreadState, module Value) int {
	state := ssl_get_state(ts)
	if state == nil {
		return -1
	}
	// orochi: the types are static and ready (registerStaticType).
	for _, t := range []*TypeObject{&PySSLContextType, &PySSLMemoryBIOType, &PySSLSessionType, &PySSLCertificateType, &PySSLSocketType} {
		if PyModule_AddType(ts, module, t) < 0 {
			return -1
		}
	}
	for _, ent := range []struct {
		name  string
		value Value
	}{
		{"SSLError", state.PySSLErrorObject},
		{"SSLCertVerificationError", state.PySSLCertVerificationError},
		{"SSLZeroReturnError", state.PySSLZeroReturnError},
		{"SSLWantReadError", state.PySSLWantReadError},
		{"SSLWantWriteError", state.PySSLWantWriteError},
		{"SSLSyscallError", state.PySSLSyscallError},
		{"SSLEOFError", state.PySSLEOFError},
	} {
		if PyModule_AddObjectRef(ts, module, ent.name, ent.value) < 0 {
			return -1
		}
	}

	ints := []struct {
		name  string
		value int64
	}{
		{"CERT_NONE", pySslCertNone}, {"CERT_OPTIONAL", pySslCertOptional}, {"CERT_REQUIRED", pySslCertRequired},
		{"PROTOCOL_SSLv23", pySslVersionTLS}, {"PROTOCOL_TLS", pySslVersionTLS},
		{"PROTOCOL_TLS_CLIENT", pySslVersionTLSClient}, {"PROTOCOL_TLS_SERVER", pySslVersionTLSServer},
		// PROTOCOL_TLSv1 and PROTOCOL_TLSv1_1 are defined unless
		// OPENSSL_NO_TLS1 or OPENSSL_NO_TLS1_METHOD (and the ones of TLS 1.1)
		// are, as HAS_TLSv1 and HAS_TLSv1_1 say here.
		{"PROTOCOL_TLSv1_2", pySslVersionTLS1_2},
		{"PROTO_MINIMUM_SUPPORTED", pyProtoMinimumSupported},
		{"PROTO_MAXIMUM_SUPPORTED", pyProtoMaximumSupported},
		{"PROTO_SSLv3", pyProtoSSLv3}, {"PROTO_TLSv1", pyProtoTLSv1}, {"PROTO_TLSv1_1", pyProtoTLSv1_1},
		{"PROTO_TLSv1_2", pyProtoTLSv1_2}, {"PROTO_TLSv1_3", pyProtoTLSv1_3},
		{"OPENSSL_VERSION_NUMBER", 0x30600040},
		{"OP_ALL", int64(sslOpAll)}, {"OP_NO_SSLv2", int64(sslOpNoSSLv2)}, {"OP_NO_SSLv3", int64(sslOpNoSSLv3)},
		{"OP_NO_TLSv1", int64(sslOpNoTLSv1)}, {"OP_NO_TLSv1_1", int64(sslOpNoTLSv1_1)},
		{"OP_NO_TLSv1_2", int64(sslOpNoTLSv1_2)}, {"OP_NO_TLSv1_3", int64(sslOpNoTLSv1_3)},
		{"OP_CIPHER_SERVER_PREFERENCE", int64(sslOpCipherServerPreference)},
		{"OP_SINGLE_DH_USE", int64(sslOpSingleDHUse)}, {"OP_SINGLE_ECDH_USE", int64(sslOpSingleECDHUse)},
		{"OP_NO_COMPRESSION", int64(sslOpNoCompression)}, {"OP_NO_TICKET", int64(sslOpNoTicket)},
		{"OP_NO_RENEGOTIATION", int64(sslOpNoRenegotiation)}, {"OP_ENABLE_MIDDLEBOX_COMPAT", int64(sslOpEnableMiddleboxCompat)},
		{"OP_LEGACY_SERVER_CONNECT", int64(sslOpLegacyServerConnect)}, {"OP_ENABLE_KTLS", int64(sslOpEnableKTLS)},
		{"OP_IGNORE_UNEXPECTED_EOF", int64(sslOpIgnoreUnexpectedEOF)},
		{"VERIFY_DEFAULT", 0}, {"VERIFY_CRL_CHECK_LEAF", 4}, {"VERIFY_CRL_CHECK_CHAIN", 12},
		{"VERIFY_X509_STRICT", 32}, {"VERIFY_ALLOW_PROXY_CERTS", 64},
		{"VERIFY_X509_TRUSTED_FIRST", 32768}, {"VERIFY_X509_PARTIAL_CHAIN", 524288},
		{"HOSTFLAG_ALWAYS_CHECK_SUBJECT", 1}, {"HOSTFLAG_NO_WILDCARDS", 2},
		{"HOSTFLAG_NO_PARTIAL_WILDCARDS", 4}, {"HOSTFLAG_MULTI_LABEL_WILDCARDS", 8},
		{"HOSTFLAG_SINGLE_LABEL_SUBDOMAINS", 16}, {"HOSTFLAG_NEVER_CHECK_SUBJECT", 32},
		{"ENCODING_PEM", pySslEncodingPEM}, {"ENCODING_DER", pySslEncodingDER},
		{"SSL_ERROR_ZERO_RETURN", 6}, {"SSL_ERROR_WANT_READ", 2}, {"SSL_ERROR_WANT_WRITE", 3},
		{"SSL_ERROR_WANT_X509_LOOKUP", 4}, {"SSL_ERROR_SYSCALL", 5}, {"SSL_ERROR_SSL", 1},
		{"SSL_ERROR_WANT_CONNECT", 7}, {"SSL_ERROR_EOF", 8}, {"SSL_ERROR_INVALID_ERROR_CODE", 10},
	}
	alerts := map[string]int{
		"CLOSE_NOTIFY": 0, "UNEXPECTED_MESSAGE": 10, "BAD_RECORD_MAC": 20,
		"RECORD_OVERFLOW": 22, "DECOMPRESSION_FAILURE": 30, "HANDSHAKE_FAILURE": 40,
		"BAD_CERTIFICATE": 42, "UNSUPPORTED_CERTIFICATE": 43, "CERTIFICATE_REVOKED": 44,
		"CERTIFICATE_EXPIRED": 45, "CERTIFICATE_UNKNOWN": 46, "ILLEGAL_PARAMETER": 47,
		"UNKNOWN_CA": 48, "ACCESS_DENIED": 49, "DECODE_ERROR": 50, "DECRYPT_ERROR": 51,
		"PROTOCOL_VERSION": 70, "INSUFFICIENT_SECURITY": 71, "INTERNAL_ERROR": 80,
		"USER_CANCELLED": 90, "NO_RENEGOTIATION": 100, "UNSUPPORTED_EXTENSION": 110,
		"CERTIFICATE_UNOBTAINABLE": 111, "UNRECOGNIZED_NAME": 112,
		"BAD_CERTIFICATE_STATUS_RESPONSE": 113, "BAD_CERTIFICATE_HASH_VALUE": 114,
		"UNKNOWN_PSK_IDENTITY": 115,
	}
	for _, ent := range ints {
		if sslModuleAddInt(ts, module, ent.name, ent.value) < 0 {
			return -1
		}
	}
	for name, value := range alerts {
		if sslModuleAddInt(ts, module, "ALERT_DESCRIPTION_"+name, int64(value)) < 0 {
			return -1
		}
	}
	boolConstants := []struct {
		name  string
		value bool
	}{
		{"HAS_SNI", true}, {"HAS_TLS_UNIQUE", true}, {"HAS_ECDH", true}, {"HAS_ALPN", true},
		{"HAS_NPN", false}, {"HAS_SSLv2", false}, {"HAS_SSLv3", false},
		{"HAS_TLSv1", false}, {"HAS_TLSv1_1", false}, {"HAS_TLSv1_2", true}, {"HAS_TLSv1_3", true},
		{"HAS_PSK", false}, {"HAS_PSK_TLS13", false}, {"HAS_PHA", false},
	}
	for _, ent := range boolConstants {
		v := Py_False
		if ent.value {
			v = Py_True
		}
		if PyModule_Add(ts, module, ent.name, v) < 0 {
			return -1
		}
	}
	// OPENSSL_VERSION begins with "OpenSSL" and the version of
	// OPENSSL_VERSION_INFO, as OpenSSL's own string does: test_ssl checks
	// that, and urllib3 treats any other library as one that is not OpenSSL.
	if PyModule_AddStringConstant(ts, module, "OPENSSL_VERSION", "OpenSSL 3.6.4 compatible (Go crypto/tls)") < 0 ||
		PyModule_AddStringConstant(ts, module, "_DEFAULT_CIPHERS", "@SECLEVEL=2:ECDH+AESGCM:ECDH+CHACHA20:ECDH+AES:DHE+AES:!aNULL:!eNULL:!aDSS:!SHA1:!AESCCM") < 0 ||
		PyModule_Add(ts, module, "OPENSSL_VERSION_INFO", PyTuple_Pack(MakeInt(3), MakeInt(6), MakeInt(0), MakeInt(4), MakeInt(0))) < 0 ||
		PyModule_Add(ts, module, "_OPENSSL_API_VERSION", PyTuple_Pack(MakeInt(3), MakeInt(6), MakeInt(0), MakeInt(4), MakeInt(0))) < 0 {
		return -1
	}
	return 0
}

// sslmoduleMethods is PySSL_methods; the platform methods (enum_certificates and
// enum_crls on Windows) come after get_default_verify_paths.
var sslmoduleMethods = sslBuildModuleMethods()

func sslBuildModuleMethods() []PyMethodDef {
	methods := []PyMethodDef{
		{MlName: "_test_decode_cert", MlMeth: methO(_ssl__test_decode_cert), MlFlags: METH_O, MlDoc: "_test_decode_cert($module, path, /)\n--\n\n"},
		{MlName: "RAND_add", MlMeth: methFastcall(_ssl_RAND_add), MlFlags: METH_FASTCALL, MlDoc: "RAND_add($module, string, entropy, /)\n--\n\nMix string into the OpenSSL PRNG state.\n\nentropy (a float) is a lower bound on the entropy contained in\nstring.  See RFC 4086."},
		{MlName: "RAND_bytes", MlMeth: methO(_ssl_RAND_bytes), MlFlags: METH_O, MlDoc: "RAND_bytes($module, n, /)\n--\n\nGenerate n cryptographically strong pseudo-random bytes."},
		{MlName: "RAND_status", MlMeth: methNoargs(sslRANDStatus), MlFlags: METH_NOARGS, MlDoc: "RAND_status($module, /)\n--\n\nReturns True if the OpenSSL PRNG has been seeded with enough data and False if not.\n\nIt is necessary to seed the PRNG with RAND_add() on some platforms\nbefore using the ssl() function."},
		{MlName: "get_default_verify_paths", MlMeth: methNoargs(sslGetDefaultVerifyPaths), MlFlags: METH_NOARGS, MlDoc: "get_default_verify_paths($module, /)\n--\n\nReturn search paths and environment vars that are used by SSLContext's set_default_verify_paths() to load default CAs.\n\nThe values are 'cert_file_env', 'cert_file', 'cert_dir_env', 'cert_dir'."},
		{MlName: "get_sigalgs", MlMeth: methNoargs(_ssl_get_sigalgs), MlFlags: METH_NOARGS, MlDoc: "get_sigalgs($module, /)\n--\n\n"},
	}
	methods = append(methods, sslPlatformMethods()...)
	return append(methods,
		PyMethodDef{MlName: "txt2obj", MlMeth: methFastcallKw(_ssl_txt2obj), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: "txt2obj($module, /, txt, name=False)\n--\n\nLookup NID, short name, long name and OID of an ASN1_OBJECT.\n\nBy default objects are looked up by OID. With name=True short and\nlong name are also matched."},
		PyMethodDef{MlName: "nid2obj", MlMeth: methO(_ssl_nid2obj), MlFlags: METH_O, MlDoc: "nid2obj($module, nid, /)\n--\n\nLookup NID, short name, long name and OID of an ASN1_OBJECT by NID."},
	)
}

var sslmoduleDef = PyModuleDef{
	MName: "_ssl",
	MDoc: "Implementation module for SSL socket operations.  See the socket module\n" +
		"for documentation.",
	MMethods: sslmoduleMethods,
	MExec:    sslmoduleExec,
	MSlots:   perInterpreterGILModuleSlots,
}

func PyInit__ssl(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &sslmoduleDef)
}

func sslTuple2(a, b Value) Value { return PyTuple_Pack(a, b) }

func sslStringOrNone(s string, ok bool) Value {
	if !ok {
		return Py_None
	}
	return PyUnicode_FromString(s)
}

func sslParsePositiveInt(v Value) (int, error) {
	if !PyLong_Check(v) {
		return 0, fmt.Errorf("not int")
	}
	n, err := strconv.Atoi(fmt.Sprint(v))
	_ = n
	return 0, err
}

func sslHasTLSServerName(indicator string) bool {
	return strings.TrimSpace(indicator) != ""
}
