//go:build !orochi_nossl

// Python-visible SSL object types other than SSLContext and MemoryBIO.

package vm

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"weak"
)

// PySSLCertificate is _ssl.Certificate.
type PySSLCertificate struct {
	Object
	cert *x509.Certificate
	hash int64
}

func sslCertificateCast(op Value) *PySSLCertificate { return cast[PySSLCertificate](op.O) }

var PySSLCertificateType TypeObject

func sslNewCertificate(ts *ThreadState, cert *x509.Certificate) Value {
	objv := PyType_GenericAlloc(ts, &PySSLCertificateType, 0)
	if objv.IsNULL() {
		return NULL
	}
	obj := sslCertificateCast(objv)
	obj.cert = cert
	obj.hash = -1
	return objv
}

func certificateRepr(ts *ThreadState, op Value) Value {
	cert := sslCertificateCast(op).cert
	if cert == nil {
		return PyUnicode_FromString("<_ssl.Certificate>")
	}
	// _x509name_print(X509_get_subject_name(cert), 0, XN_FLAG_RFC2253).
	var subject string
	if n, rest, err := sslParseDER(cert.RawSubject); err == nil && len(rest) == 0 {
		if entries, _, ok := sslD2iX509Name(n); ok {
			subject = sslX509NamePrintRFC2253(entries)
		}
	}
	if subject == "" {
		// X509_NAME_print_ex printed nothing, which _x509name_print takes
		// for a failure, with no error on OpenSSL's queue.
		fillAndSetSSLError(ts, nil, NULL, 0, "unknown error (0x0)", "", "", -1, "", 144)
		return NULL
	}
	return PyUnicode_FromString(fmt.Sprintf("<_ssl.Certificate '%s'>", subject))
}

func certificateHash(ts *ThreadState, op Value) Py_hash_t {
	self := sslCertificateCast(op)
	if self.hash == -1 {
		// X509_subject_name_hash, 0 where it fails.
		h, _ := sslX509NameHash(self.cert.RawSubject)
		self.hash = int64(h)
	}
	return self.hash
}

func certificateRichcompare(ts *ThreadState, a, b Value, op int) Value {
	if op != Py_EQ && op != Py_NE {
		return Py_NotImplemented
	}
	if !Py_IS_TYPE(b, &PySSLCertificateType) {
		return Py_NotImplemented
	}
	ca := sslCertificateCast(a).cert
	cb := sslCertificateCast(b).cert
	eq := ca != nil && cb != nil && bytes.Equal(ca.Raw, cb.Raw)
	if op == Py_NE {
		eq = !eq
	}
	return PyBool_FromLong(eq)
}

func certificatePublicBytes(ts *ThreadState, self Value, format int) Value {
	cert := sslCertificateCast(self).cert
	switch format {
	case pySslEncodingPEM:
		return PyUnicode_FromString(string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Raw})))
	case pySslEncodingPEMAux:
		// PEM_write_bio_X509_AUX: the certificate, without trust data, in a
		// TRUSTED CERTIFICATE block.
		return PyUnicode_FromString(string(pem.EncodeToMemory(&pem.Block{Type: "TRUSTED CERTIFICATE", Bytes: cert.Raw})))
	case pySslEncodingDER:
		return PyBytes_FromStringAndSize(string(cert.Raw))
	default:
		PyErr_SetString(ts, PyExc_ValueError, "Unsupported format")
		return NULL
	}
}

func certificateGetInfo(ts *ThreadState, self Value) Value {
	return sslDecodeCertificate(ts, sslCertificateCast(self).cert)
}

// PySSLSession is _ssl.SSLSession. crypto/tls exposes sessions as opaque
// marshalled state; the public attributes are retained separately.
type PySSLSession struct {
	Object
	ctxValue           Value
	goState            *tls.ClientSessionState
	state              []byte
	id                 []byte
	time               int64
	timeout            int64
	ticketLifetimeHint int64
	hasTicket          bool
}

func sslSessionCast(op Value) *PySSLSession { return cast[PySSLSession](op.O) }

var PySSLSessionType TypeObject

func sessionTimeGet(ts *ThreadState, obj Value, closure any) Value {
	return MakeInt(sslSessionCast(obj).time)
}
func sessionTimeoutGet(ts *ThreadState, obj Value, closure any) Value {
	return MakeInt(sslSessionCast(obj).timeout)
}
func sessionTicketLifetimeHintGet(ts *ThreadState, obj Value, closure any) Value {
	return MakeInt(sslSessionCast(obj).ticketLifetimeHint)
}
func sessionIDGet(ts *ThreadState, obj Value, closure any) Value {
	return PyBytes_FromStringAndSize(string(sslSessionCast(obj).id))
}
func sessionHasTicketGet(ts *ThreadState, obj Value, closure any) Value {
	return PyBool_FromLong(sslSessionCast(obj).hasTicket)
}

func sessionRichcompare(ts *ThreadState, left, right Value, op int) Value {
	if !Py_IS_TYPE(left, &PySSLSessionType) || !Py_IS_TYPE(right, &PySSLSessionType) {
		return Py_NotImplemented
	}
	a := sslSessionCast(left)
	b := sslSessionCast(right)
	equal := left.O == right.O || bytes.Equal(a.id, b.id)
	switch op {
	case Py_EQ:
		return PyBool_FromLong(equal)
	case Py_NE:
		return PyBool_FromLong(!equal)
	}
	return Py_NotImplemented
}

// PySSLSocket is the implementation object for both ssl.SSLSocket and
// ssl.SSLObject. CPython likewise uses _ssl._SSLSocket for both.
type PySSLSocket struct {
	Object
	ctxValue       Value
	ownerWeak      weak.Pointer[Object]
	ownerWasSet    bool
	serverHostname Value
	sessionValue   Value
	sessionID      []byte
	socketWeak     weak.Pointer[Object]
	serverSide     bool
	isBIO          bool
	engine         *sslEngine
	inbio          *PySSLMemoryBIO
	outbio         *PySSLMemoryBIO
	shutdownDone   bool
}

func sslSocketCast(op Value) *PySSLSocket { return cast[PySSLSocket](op.O) }

var PySSLSocketType TypeObject

func sslNotYet(ts *ThreadState, self Value, args *TupleObject) Value {
	PyErr_SetString(ts, PyExc_NotImplementedError, "SSL transport is not implemented yet")
	return NULL
}

func sslSocketContextGet(ts *ThreadState, obj Value, closure any) Value {
	return sslSocketCast(obj).ctxValue
}

func sslSocketContextSet(ts *ThreadState, obj, value Value, closure any) int {
	if value.IsNULL() && sslCannotDelete(ts, obj, "context") {
		return -1
	}
	if !PyObject_TypeCheck(value, &PySSLContextType) {
		PyErr_SetString(ts, PyExc_TypeError, "The value must be a SSLContext")
		return -1
	}
	self := sslSocketCast(obj)
	self.ctxValue = value
	if self.engine != nil {
		// SSL_set_SSL_CTX: secrets are logged through the new context.
		self.engine.socketContext.Store(sslContextCast(value))
	}
	return 0
}

// sslSocketOwnerSet is _ssl__SSLSocket_owner_set_impl: the owner is kept as
// a weak reference.
func sslSocketOwnerSet(ts *ThreadState, obj, value Value, closure any) int {
	if value.IsNULL() && sslCannotDelete(ts, obj, "owner") {
		return -1
	}
	wr := PyWeakref_NewRef(ts, value, NULL)
	if wr.IsNULL() {
		return -1
	}
	self := sslSocketCast(obj)
	self.ownerWeak = weak.Make(value.O)
	self.ownerWasSet = true
	return 0
}

func sslSocketServerSideGet(ts *ThreadState, obj Value, closure any) Value {
	return PyBool_FromLong(sslSocketCast(obj).serverSide)
}
func sslSocketServerHostnameGet(ts *ThreadState, obj Value, closure any) Value {
	v := sslSocketCast(obj).serverHostname
	if v.IsNULL() {
		return Py_None
	}
	return v
}
func sslSocketOwnerGet(ts *ThreadState, obj Value, closure any) Value {
	if o := sslSocketCast(obj).ownerWeak.Value(); o != nil {
		return objectValue(o)
	}
	return Py_None
}
func sslSocketSessionGet(ts *ThreadState, obj Value, closure any) Value {
	self := sslSocketCast(obj)
	started := false
	complete := sslConnectionState(self).HandshakeComplete
	if self.engine != nil {
		self.engine.stateMu.Lock()
		started = self.engine.handshakeStarted
		self.engine.stateMu.Unlock()
	}
	v := self.sessionValue
	if !v.IsNULL() && !complete {
		// SSL_get1_session() returns the session that the setter
		// installed, in a new wrapper on every call.
		nv := PyType_GenericAlloc(ts, &PySSLSessionType, 0)
		if nv.IsNULL() {
			return NULL
		}
		sslCopySession(sslSessionCast(nv), sslSessionCast(v))
		return nv
	}
	if self.engine == nil || (!started && !complete) {
		return Py_None
	}
	// SSL_get1_session() returns a fresh reference wrapper even when the
	// session was installed with the session setter before the handshake.
	return sslMakeSessionObject(ts, self)
}

func sslInitObjectTypes() {
	PySSLCertificateType = TypeObject{
		TpName:        "_ssl.Certificate",
		TpBasicsize:   32, // sizeof(PySSLCertificate)
		TpFlags:       Py_TPFLAGS_DEFAULT | Py_TPFLAGS_DISALLOW_INSTANTIATION | Py_TPFLAGS_IMMUTABLETYPE,
		TpRepr:        certificateRepr,
		TpHash:        certificateHash,
		TpRichcompare: certificateRichcompare,
		TpGetattro:    PyObject_GenericGetAttr,
		TpMethods: []PyMethodDef{
			{MlName: "public_bytes", MlMeth: methFastcallKw(_ssl_Certificate_public_bytes), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: "public_bytes($self, /, format=Encoding.PEM)\n--\n\n"},
			{MlName: "get_info", MlMeth: methNoargs(certificateGetInfo), MlFlags: METH_NOARGS, MlDoc: "get_info($self, /)\n--\n\n"},
		},
		layout: layoutOf[PySSLCertificate](0),
	}
	PySSLSessionType = TypeObject{
		TpName:        "_ssl.SSLSession",
		TpBasicsize:   32, // sizeof(PySSLSession)
		TpFlags:       Py_TPFLAGS_DEFAULT | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_DISALLOW_INSTANTIATION,
		TpGetattro:    PyObject_GenericGetAttr,
		TpHash:        PyObject_HashNotImplemented,
		TpRichcompare: sessionRichcompare,
		TpGetset: []PyGetSetDef{
			{Name: "has_ticket", Get: sessionHasTicketGet, Doc: "Does the session contain a ticket?"},
			{Name: "id", Get: sessionIDGet, Doc: "Session ID."},
			{Name: "ticket_lifetime_hint", Get: sessionTicketLifetimeHintGet, Doc: "Ticket life time hint."},
			{Name: "time", Get: sessionTimeGet, Doc: "Session creation time (seconds since epoch)."},
			{Name: "timeout", Get: sessionTimeoutGet, Doc: "Session timeout (delta in seconds)."},
		},
		layout: layoutOf[PySSLSession](0),
	}
	PySSLSocketType = TypeObject{
		TpName:      "_ssl._SSLSocket",
		TpBasicsize: 72, // sizeof(PySSLSocket)
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_HAVE_GC | Py_TPFLAGS_DISALLOW_INSTANTIATION,
		TpGetattro:  PyObject_GenericGetAttr,
		TpMethods: []PyMethodDef{
			{MlName: "do_handshake", MlMeth: methNoargs(sslSocketDoHandshake), MlFlags: METH_NOARGS, MlDoc: "do_handshake($self, /)\n--\n\n"},
			{MlName: "write", MlMeth: methO(_ssl__SSLSocket_write), MlFlags: METH_O, MlDoc: "write($self, b, /)\n--\n\nWrites the bytes-like object b into the SSL object.\n\nReturns the number of bytes written."},
			{MlName: "read", MlMeth: methVarargs(_ssl__SSLSocket_read), MlFlags: METH_VARARGS, MlDoc: "read(size, [buffer])\nRead up to size bytes from the SSL socket."},
			{MlName: "pending", MlMeth: methNoargs(sslSocketPending), MlFlags: METH_NOARGS, MlDoc: "pending($self, /)\n--\n\nReturns the number of already decrypted bytes available for read, pending on the connection."},
			{MlName: "getpeercert", MlMeth: methFastcall(_ssl__SSLSocket_getpeercert), MlFlags: METH_FASTCALL, MlDoc: "getpeercert($self, der=False, /)\n--\n\nReturns the certificate for the peer.\n\nIf no certificate was provided, returns None.  If a certificate was\nprovided, but not validated, returns an empty dictionary.  Otherwise\nreturns a dict containing information about the peer certificate.\n\nIf the optional argument is True, returns a DER-encoded copy of the\npeer certificate, or None if no certificate was provided.  This will\nreturn the certificate even if it wasn't validated."},
			{MlName: "get_channel_binding", MlMeth: methFastcallKw(_ssl__SSLSocket_get_channel_binding), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: "get_channel_binding($self, /, cb_type='tls-unique')\n--\n\nGet channel binding data for current connection.\n\nRaise ValueError if the requested `cb_type` is not supported.\nReturn bytes of the data or None if the data is not available (e.g.\nbefore the handshake).\nOnly 'tls-unique' channel binding data from RFC 5929 is supported."},
			{MlName: "cipher", MlMeth: methNoargs(sslSocketCipher), MlFlags: METH_NOARGS, MlDoc: "cipher($self, /)\n--\n\n"},
			{MlName: "group", MlMeth: methNoargs(_ssl__SSLSocket_group_impl), MlFlags: METH_NOARGS, MlDoc: "group($self, /)\n--\n\n"},
			{MlName: "uses_ktls_for_send", MlMeth: methNoargs(_ssl__SSLSocket_uses_ktls), MlFlags: METH_NOARGS, MlDoc: "uses_ktls_for_send($self, /)\n--\n\nCheck if the Kernel TLS data-path is used for sending."},
			{MlName: "uses_ktls_for_recv", MlMeth: methNoargs(_ssl__SSLSocket_uses_ktls), MlFlags: METH_NOARGS, MlDoc: "uses_ktls_for_recv($self, /)\n--\n\nCheck if the Kernel TLS data-path is used for receiving."},
			{MlName: "sendfile", MlMeth: methFastcall(_ssl__SSLSocket_sendfile), MlFlags: METH_FASTCALL, MlDoc: "sendfile($self, fd, offset, size, flags=0, /)\n--\n\nWrite size bytes from offset in the file descriptor fd to the SSL connection.\n\nThis method uses the zero-copy technique and returns the number of\nbytes written.  It should be called only when Kernel TLS is used for\nsending data in the connection.\n\nThe meaning of flags is platform dependent."},
			{MlName: "client_sigalg", MlMeth: methNoargs(_ssl__SSLSocket_client_sigalg_impl), MlFlags: METH_NOARGS, MlDoc: "client_sigalg($self, /)\n--\n\n"},
			{MlName: "server_sigalg", MlMeth: methNoargs(_ssl__SSLSocket_server_sigalg_impl), MlFlags: METH_NOARGS, MlDoc: "server_sigalg($self, /)\n--\n\n"},
			{MlName: "shared_ciphers", MlMeth: methNoargs(sslSocketSharedCiphers), MlFlags: METH_NOARGS, MlDoc: "shared_ciphers($self, /)\n--\n\n"},
			{MlName: "version", MlMeth: methNoargs(sslSocketVersion), MlFlags: METH_NOARGS, MlDoc: "version($self, /)\n--\n\n"},
			{MlName: "selected_alpn_protocol", MlMeth: methNoargs(sslSocketSelectedALPN), MlFlags: METH_NOARGS, MlDoc: "selected_alpn_protocol($self, /)\n--\n\n"},
			{MlName: "compression", MlMeth: methNoargs(sslSocketCompression), MlFlags: METH_NOARGS, MlDoc: "compression($self, /)\n--\n\n"},
			{MlName: "shutdown", MlMeth: methNoargs(sslSocketShutdown), MlFlags: METH_NOARGS, MlDoc: "shutdown($self, /)\n--\n\nDoes the SSL shutdown handshake with the remote end."},
			{MlName: "verify_client_post_handshake", MlMeth: methNoargs(sslSocketVerifyClientPostHandshake), MlFlags: METH_NOARGS, MlDoc: "verify_client_post_handshake($self, /)\n--\n\nInitiate TLS 1.3 post-handshake authentication"},
			{MlName: "get_unverified_chain", MlMeth: methNoargs(sslSocketGetUnverifiedChain), MlFlags: METH_NOARGS, MlDoc: "get_unverified_chain($self, /)\n--\n\n"},
			{MlName: "get_verified_chain", MlMeth: methNoargs(sslSocketGetVerifiedChain), MlFlags: METH_NOARGS, MlDoc: "get_verified_chain($self, /)\n--\n\n"},
		},
		TpGetset: []PyGetSetDef{
			{Name: "context", Get: sslSocketContextGet, Set: sslSocketContextSet, Doc: "This changes the context associated with the SSLSocket.\n\nThis is typically used from within a callback function set by the\nsni_callback on the SSLContext to change the certificate information\nassociated with the SSLSocket before the cryptographic exchange\nhandshake messages."},
			{Name: "server_side", Get: sslSocketServerSideGet, Doc: "Whether this is a server-side socket."},
			{Name: "server_hostname", Get: sslSocketServerHostnameGet, Doc: "The currently set server hostname (for SNI)."},
			{Name: "owner", Get: sslSocketOwnerGet, Set: sslSocketOwnerSet, Doc: "The Python-level owner of this object.\n\nPassed as \"self\" in servername callback."},
			{Name: "session", Get: sslSocketSessionGet, Set: sslSocketSessionSet, Doc: "The underlying SSLSession object."},
			{Name: "session_reused", Get: sslSocketSessionReusedGet, Doc: "Was the client session reused during handshake?"},
		},
		layout: layoutOf[PySSLSocket](0),
	}
}
