//go:build !orochi_nossl

// Informational methods of _ssl sockets and context callback attributes.

package vm

import (
	"crypto/rand"
	"crypto/tls"
	"time"
)

func sslConnectionState(obj *PySSLSocket) tls.ConnectionState {
	if obj.engine == nil {
		return tls.ConnectionState{}
	}
	obj.engine.stateMu.Lock()
	st := obj.engine.state
	obj.engine.stateMu.Unlock()
	return st
}

// sslInitFinished is SSL_is_init_finished: the handshake is complete and
// no fatal error has put the connection back in init since.
func sslInitFinished(obj *PySSLSocket) bool {
	if obj.engine == nil {
		return false
	}
	obj.engine.stateMu.Lock()
	defer obj.engine.stateMu.Unlock()
	return obj.engine.state.HandshakeComplete && !obj.engine.failed
}

func sslSocketGetPeerCert(ts *ThreadState, self Value, binary bool) Value {
	obj := sslSocketCast(self)
	st := sslConnectionState(obj)
	if !sslInitFinished(obj) {
		PyErr_SetString(ts, PyExc_ValueError, "handshake not done yet")
		return NULL
	}
	if len(st.PeerCertificates) == 0 {
		return Py_None
	}
	cert := st.PeerCertificates[0]
	if binary {
		return PyBytes_FromStringAndSize(string(cert.Raw))
	}
	ctx := sslContextCast(obj.ctxValue)
	if ctx.verifyMode == pySslCertNone {
		d := PyDict_New()
		return d
	}
	return sslDecodeCertificate(ts, cert)
}

// sslSocketGetVerifiedChain is get_verified_chain: the chain
// ssl_verify_internal built (SSL_get0_verified_chain), also when the
// verification failed; None when the peer's certificate was not verified.
func sslSocketGetVerifiedChain(ts *ThreadState, self Value) Value {
	obj := sslSocketCast(self)
	obj.engine.stateMu.Lock()
	chain := obj.engine.verifiedChain
	obj.engine.stateMu.Unlock()
	if chain == nil {
		return Py_None
	}
	lst := PyList_New(len(chain))
	for i, cert := range chain {
		PyList_SET_ITEM(lst, i, sslNewCertificate(ts, cert))
	}
	return lst.value()
}

func sslSocketGetUnverifiedChain(ts *ThreadState, self Value) Value {
	obj := sslSocketCast(self)
	st := sslConnectionState(obj)
	if len(st.PeerCertificates) == 0 {
		return Py_None
	}
	if obj.serverSide {
		// A server keeps the client's chain (SSL_get_peer_cert_chain) only
		// once it passed verification (tls_process_client_certificate);
		// a client keeps the server's whatever the verification gave.
		obj.engine.stateMu.Lock()
		rejected := obj.engine.verifyResult != X509_V_OK
		obj.engine.stateMu.Unlock()
		if rejected {
			return Py_None
		}
	}
	certs := st.PeerCertificates
	if obj.serverSide && st.DidResume {
		// A session that a ticket resumed holds the peer certificate only,
		// so SSL_get_peer_cert_chain is NULL and the list is the peer
		// certificate alone, where crypto/tls keeps the chain the client
		// sent.
		certs = certs[:1]
	}
	lst := PyList_New(len(certs))
	for i, cert := range certs {
		PyList_SET_ITEM(lst, i, sslNewCertificate(ts, cert))
	}
	return lst.value()
}

func sslCipherByID(id uint16) (sslCipherInfo, bool) {
	for _, c := range sslCipherCatalog {
		if c.id == id {
			return c, true
		}
	}
	return sslCipherInfo{}, false
}

// sslCipherTuple is cipher_to_tuple: the name, SSL_CIPHER_get_version
// ("TLSv1.0" for a cipher of TLS 1.0, unlike ssl_protocol_to_string) and
// the bits of c.
func sslCipherTuple(ts *ThreadState, c sslCipherInfo) Value {
	return PyTuple_Pack(PyUnicode_FromString(c.name), PyUnicode_FromString(c.protocol), MakeInt(int64(c.bits)))
}

func sslSocketCipher(ts *ThreadState, self Value) Value {
	// SSL_get_current_cipher: the session's cipher, which a handshake
	// that failed keeps once it was set.
	obj := sslSocketCast(self)
	st := sslConnectionState(obj)
	if st.CipherSuite == 0 || !st.HandshakeComplete && !obj.engine.handshakeCipherSet(st) {
		return Py_None
	}
	c, ok := sslCipherByID(st.CipherSuite)
	if !ok {
		return Py_None
	}
	return sslCipherTuple(ts, c)
}

func sslSocketSharedCiphers(ts *ThreadState, self Value) Value {
	obj := sslSocketCast(self)
	if !obj.serverSide || obj.engine == nil {
		return Py_None
	}
	obj.engine.stateMu.Lock()
	ids := append([]uint16(nil), obj.engine.clientCiphers...)
	obj.engine.stateMu.Unlock()
	if len(ids) == 0 {
		return Py_None
	}
	// SSL_get_shared_ciphers intersects what the client offered with what
	// the server has enabled, keeping the client's preference order. TLS 1.3
	// suites are always enabled on both sides. A nil serverCipherIDs means
	// the server accepts crypto/tls's default TLS 1.2 suite set, which is
	// the same universe the client side of this implementation offers.
	enabled := obj.engine.serverCipherIDs
	vals := make([]Value, 0, len(ids))
	for _, id := range ids {
		c, ok := sslCipherByID(id)
		if !ok {
			continue
		}
		if c.protocol != "TLSv1.3" && enabled != nil && !enabled[id] {
			continue
		}
		vals = append(vals, sslCipherTuple(ts, c))
	}
	lst := PyList_New(len(vals))
	for i, v := range vals {
		PyList_SET_ITEM(lst, i, v)
	}
	return lst.value()
}

func sslSocketVersion(ts *ThreadState, self Value) Value {
	obj := sslSocketCast(self)
	st := sslConnectionState(obj)
	if !sslInitFinished(obj) {
		return Py_None
	}
	switch st.Version {
	case tls.VersionTLS12:
		return PyUnicode_FromString("TLSv1.2")
	case tls.VersionTLS13:
		return PyUnicode_FromString("TLSv1.3")
	default:
		return Py_None
	}
}

func sslSocketSelectedALPN(ts *ThreadState, self Value) Value {
	st := sslConnectionState(sslSocketCast(self))
	if !st.HandshakeComplete || st.NegotiatedProtocol == "" {
		return Py_None
	}
	return PyUnicode_FromString(st.NegotiatedProtocol)
}

func sslSocketCompression(ts *ThreadState, self Value) Value {
	return Py_None
}

func sslSocketGetChannelBinding(ts *ThreadState, self Value, cbtype string) Value {
	if cbtype != "tls-unique" {
		PyErr_Format(ts, PyExc_ValueError, "'%s' channel binding type not implemented", cbtype)
		return NULL
	}
	st := sslConnectionState(sslSocketCast(self))
	if !st.HandshakeComplete || st.Version == tls.VersionTLS13 || len(st.TLSUnique) == 0 {
		return Py_None
	}
	return PyBytes_FromStringAndSize(string(st.TLSUnique))
}

func sslSocketVerifyClientPostHandshake(ts *ThreadState, self Value) Value {
	PyErr_SetString(ts, PyExc_NotImplementedError, "Post-handshake auth is not supported by your OpenSSL version.")
	return NULL
}

func sslSocketSessionSet(ts *ThreadState, obj, value Value, closure any) int {
	self := sslSocketCast(obj)
	if value.IsNULL() && sslCannotDelete(ts, obj, "session") {
		return -1
	}
	if !Py_IS_TYPE(value, &PySSLSessionType) {
		PyErr_SetString(ts, PyExc_TypeError, "Value is not a SSLSession.")
		return -1
	}
	sess := sslSessionCast(value)
	if !sess.ctxValue.IsNULL() && sess.ctxValue.O != self.ctxValue.O {
		PyErr_SetString(ts, PyExc_ValueError, "Session refers to a different SSLContext.")
		return -1
	}
	if self.serverSide {
		PyErr_SetString(ts, PyExc_ValueError, "Cannot set session for server-side SSLSocket.")
		return -1
	}
	if sslInitFinished(self) {
		PyErr_SetString(ts, PyExc_ValueError, "Cannot set session after handshake.")
		return -1
	}
	self.sessionValue = value
	if self.engine != nil && self.engine.sessionCache != nil {
		self.engine.sessionCache.setPending(sess.goState)
	}
	return 0
}

func sslSocketSessionReusedGet(ts *ThreadState, obj Value, closure any) Value {
	self := sslSocketCast(obj)
	st := sslConnectionState(self)
	return PyBool_FromLong(st.DidResume)
}

// sslCopySession makes dst wrap the session that src wraps.
func sslCopySession(dst, src *PySSLSession) {
	dst.ctxValue = src.ctxValue
	dst.goState = src.goState
	dst.state = src.state
	dst.id = src.id
	dst.time = src.time
	dst.timeout = src.timeout
	dst.ticketLifetimeHint = src.ticketLifetimeHint
	dst.hasTicket = src.hasTicket
}

func sslMakeSessionObject(ts *ThreadState, obj *PySSLSocket) Value {
	v := PyType_GenericAlloc(ts, &PySSLSessionType, 0)
	if v.IsNULL() {
		return NULL
	}
	s := sslSessionCast(v)
	s.ctxValue = obj.ctxValue
	s.time = time.Now().Unix()
	s.timeout = 7200
	s.ticketLifetimeHint = 0
	if obj.engine != nil && obj.engine.sessionCache != nil {
		s.goState = obj.engine.sessionCache.getLatest()
	}
	s.hasTicket = false
	if s.goState != nil {
		ticket, _, _ := s.goState.ResumptionState()
		s.hasTicket = len(ticket) != 0
		if s.hasTicket {
			s.ticketLifetimeHint = 7200
		}
		if len(ticket) >= 32 {
			s.id = append([]byte(nil), ticket[:32]...)
		}
	}
	st := sslConnectionState(obj)
	if st.DidResume && !obj.sessionValue.IsNULL() && Py_IS_TYPE(obj.sessionValue, &PySSLSessionType) {
		// A resumed connection has the session the client offered. In
		// TLS 1.2 a new ticket goes into that session; in TLS 1.3 it
		// comes with a new session (tls_process_new_session_ticket).
		prior := sslSessionCast(obj.sessionValue)
		if st.Version >= tls.VersionTLS13 {
			if s.goState == nil || s.goState == prior.goState {
				sslCopySession(s, prior)
			}
		} else if len(prior.id) != 0 {
			s.id = append([]byte(nil), prior.id...)
		}
	}
	if obj.serverSide && st.HandshakeComplete {
		obj.engine.stateMu.Lock()
		ticket := obj.engine.ticketExpected
		obj.engine.stateMu.Unlock()
		if st.Version < tls.VersionTLS13 && !st.DidResume && ticket {
			// A new TLS 1.2 session for which the server issues a ticket
			// has no id (ssl_generate_session_id).
			s.id = nil
			return v
		}
		// OpenSSL exposes a server session id. crypto/tls uses stateless tickets
		// and does not expose its internal identity; report a stable per-object
		// random-looking id rather than the TLS finished message.
		if len(obj.sessionID) == 0 {
			id := make([]byte, 32)
			if _, err := rand.Read(id); err == nil {
				obj.sessionID = id
			}
		}
		s.id = append([]byte(nil), obj.sessionID...)
	}
	return v
}

func sslContextSNICallbackGet(ts *ThreadState, obj Value, closure any) Value {
	v := sslContextCast(obj).sniCallback
	if v.IsNULL() {
		return Py_None
	}
	return v
}

// sslContextSNICallbackSet is _ssl__SSLContext_sni_callback_set_impl.
func sslContextSNICallbackSet(ts *ThreadState, obj, value Value, closure any) int {
	if value.IsNULL() && sslCannotDelete(ts, obj, "sni_callback") {
		return -1
	}
	ctx := sslContextCast(obj)
	if ctx.protocol == pySslVersionTLSClient {
		PyErr_SetString(ts, PyExc_ValueError, "sni_callback cannot be set on TLS_CLIENT context")
		return -1
	}
	// A deleted attribute (NULL) is not callable, and not None.
	if value.IsNULL() || !PyCallable_Check(value) {
		ctx.sniCallback = NULL
		ctx.sniSet.Store(false)
		if value.IsNULL() || !Is(value, Py_None) {
			PyErr_SetString(ts, PyExc_TypeError, "not a callable object")
			return -1
		}
		return 0
	}
	ctx.sniCallback = value
	ctx.sniSet.Store(true)
	return 0
}

func sslContextKeylogFilenameGet(ts *ThreadState, obj Value, closure any) Value {
	ctx := sslContextCast(obj)
	if ctx.keylogFilename.IsNULL() {
		return Py_None
	}
	return ctx.keylogFilename
}

// sslContextKeylogFilenameSet is _PySSLContext_set_keylog_filename.
func sslContextKeylogFilenameSet(ts *ThreadState, obj, value Value, closure any) int {
	ctx := sslContextCast(obj)
	if value.IsNULL() && sslCannotDelete(ts, obj, "keylog_filename") {
		return -1
	}
	// Reset variables and callback first
	ctx.keylogFilename = NULL
	sslKeylogMu.Lock()
	old := ctx.keylogFile
	ctx.keylogFile = nil
	sslKeylogMu.Unlock()
	if old != nil {
		_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
		old.Close()
		PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
	}
	if Is(value, Py_None) {
		// None disables the callback
		return 0
	}
	// Py_fopen() also checks that arg is of proper type.
	f, _ := Py_fopen(ts, value, "a")
	if f == nil {
		return -1
	}
	// orochi: 3.15 closes the FILE when BIO_new_fp cannot allocate its BIO
	// ("Can't malloc memory for keylog file"); an *os.File has no BIO to
	// allocate, so that failure cannot happen here.
	ctx.keylogFilename = value
	// Write a header for seekable, empty files (this excludes pipes).
	_save := PyEval_SaveThread(ts) // PySSL_BEGIN_ALLOW_THREADS
	if st, err := f.Stat(); err == nil && st.Mode().IsRegular() && st.Size() == 0 {
		_, _ = f.WriteString("# TLS secrets log file, generated by OpenSSL / Python\n")
	}
	PyEval_RestoreThread(_save) // PySSL_END_ALLOW_THREADS
	sslKeylogMu.Lock()
	ctx.keylogFile = f
	sslKeylogMu.Unlock()
	return 0
}

// sslContextMsgCallbackGet is _PySSLContext_get_msg_callback.
func sslContextMsgCallbackGet(ts *ThreadState, obj Value, closure any) Value {
	ctx := sslContextCast(obj)
	if ctx.msgCallback.IsNULL() {
		return Py_None
	}
	return ctx.msgCallback
}

// sslContextMsgCallbackSet is _PySSLContext_set_msg_callback. The callback is
// stored and returned by the getter, but never called: crypto/tls has no hook
// that reports the handshake messages (OpenSSL's SSL_CTX_set_msg_callback), so
// there is nothing to call it with, and no exception of it for a handshake to
// raise or chain (_PySSL_msg_callback and the SSL calls of 3.15 do).
func sslContextMsgCallbackSet(ts *ThreadState, obj, value Value, closure any) int {
	ctx := sslContextCast(obj)
	if value.IsNULL() {
		PyErr_Format(ts, PyExc_AttributeError, "attribute '_msg_callback' of '%.100s' objects cannot be deleted", Py_TYPE(obj).TpName)
		return -1
	}
	// A value that is not callable leaves the callback as it was.
	if !Is(value, Py_None) && !PyCallable_Check(value) {
		PyErr_SetString(ts, PyExc_TypeError, "not a callable object")
		return -1
	}
	if Is(value, Py_None) {
		ctx.msgCallback = NULL
	} else {
		ctx.msgCallback = value
	}
	return 0
}
