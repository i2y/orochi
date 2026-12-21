//go:build !orochi_nossl

// The argument parsing of the Python-visible surface of _ssl: a translation
// of Modules/clinic/_ssl.c.h and Modules/_ssl/clinic/cert.c.h of CPython
// 3.14.6, and of the hand-written getters and setters of Modules/_ssl.c and
// Modules/_ssl/debughelpers.c that parse their value themselves.
//
// Every function here parses its arguments exactly as the generated C does,
// with the same error messages, and calls the implementation (the _impl
// function of the C source, or the function of this package that takes its
// place). The METH_* flags of the method tables (sslmodule.go, sslobjects.go)
// are those of the generated PyMethodDef entries.
//
// orochi: a clinic setter or getter has no Py_BEGIN_CRITICAL_SECTION here (the
// GIL does that). A deleted attribute reaches a setter as a NULL value, as in
// CPython; the setters that parse their value with PyArg_Parse then raise
// "function takes at least one argument", as CPython's do.

package vm

import (
	"strings"
)

// sslUnpackKeywords is the call of _PyArg_UnpackKeywords that clinic
// generates for a METH_FASTCALL|METH_KEYWORDS method: it returns buf, with
// the arguments in the order of parser's keywords and NULL for those that were
// not passed, or nil with an exception set.
func sslUnpackKeywords(ts *ThreadState, args []Value, kwnames *TupleObject, parser *_PyArg_Parser,
	minpos, maxpos, minkw int, buf []Value) []Value {
	nargs := builtinNargs(args, kwnames)
	unpacked := _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, parser, minpos, maxpos, minkw, false, buf)
	if unpacked == nil {
		return nil
	}
	// The fast path returns the caller's own slice, which has no entry for
	// the arguments that were not passed (clinic's code never reads those).
	copy(buf, unpacked)
	for i := len(unpacked); i < len(buf); i++ {
		buf[i] = NULL
	}
	return buf
}

// sslClinicStr converts the str argument arg as clinic does for a
// "const char *" parameter: a TypeError for a non-str, and a ValueError for
// an embedded null character. displayname is "argument" or "argument 'name'".
func sslClinicStr(ts *ThreadState, fname, displayname string, arg Value) (string, bool) {
	if !PyUnicode_Check(arg) {
		_PyArg_BadArgument(ts, fname, displayname, "str", arg)
		return "", false
	}
	s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(arg))
	if !ok {
		return "", false
	}
	if strings.IndexByte(s, 0) >= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
		return "", false
	}
	return s, true
}

// sslClinicBuffer is PyObject_GetBuffer(arg, &view, PyBUF_SIMPLE) of a
// Py_buffer parameter. The caller releases the view.
func sslClinicBuffer(ts *ThreadState, arg Value, view *Py_buffer) bool {
	return PyObject_GetBuffer(ts, arg, view, PyBUF_SIMPLE) == 0
}

/* --- module functions ------------------------------------------------------ */

// _ssl__test_decode_cert is the METH_O function of _ssl._test_decode_cert
// (path: unicode_fs_encoded).
func _ssl__test_decode_cert(ts *ThreadState, module, arg Value) Value {
	var path Value
	if PyUnicode_FSConverter(ts, arg, &path) == 0 {
		return NULL
	}
	return sslTestDecodeCert(ts, PyBytes_AS_STRING(path))
}

// _ssl_RAND_add is the METH_FASTCALL function of _ssl.RAND_add (string as
// view: Py_buffer(accept={str, buffer}), entropy: double).
func _ssl_RAND_add(ts *ThreadState, module Value, args []Value) Value {
	if !_PyArg_CheckPositional(ts, "RAND_add", len(args), 2, 2) {
		return NULL
	}
	var view Py_buffer
	if PyUnicode_Check(args[0]) {
		ptr, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(args[0]))
		if !ok {
			return NULL
		}
		view = Py_buffer{Buf: []byte(ptr), Obj: args[0], Len: len(ptr), Itemsize: 1, Readonly: 1, Ndim: 1}
	} else { // any bytes-like object
		if PyObject_GetBuffer(ts, args[0], &view, PyBUF_SIMPLE) != 0 {
			return NULL
		}
		defer PyBuffer_Release(ts, &view)
	}
	entropy := PyFloat_AsDouble(ts, args[1])
	if entropy == -1.0 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return _ssl_RAND_add_impl(ts, module, &view, entropy)
}

// _ssl_RAND_bytes is the METH_O function of _ssl.RAND_bytes (n: int).
func _ssl_RAND_bytes(ts *ThreadState, module, arg Value) Value {
	n := PyLong_AsInt(ts, arg)
	if n == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return _ssl_RAND_bytes_impl(ts, module, n)
}

var _ssl_txt2obj_parser = _PyArg_Parser{keywords: []string{"txt", "name"}, fname: "txt2obj"}

// _ssl_txt2obj is the METH_FASTCALL|METH_KEYWORDS function of _ssl.txt2obj
// (txt: str, name: bool = False).
func _ssl_txt2obj(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	var buf [2]Value
	unpacked := sslUnpackKeywords(ts, args, kwnames, &_ssl_txt2obj_parser, 1, 2, 0, buf[:])
	if unpacked == nil {
		return NULL
	}
	txt, ok := sslClinicStr(ts, "txt2obj", "argument 'txt'", unpacked[0])
	if !ok {
		return NULL
	}
	name := 0
	if !unpacked[1].IsNULL() {
		name = PyObject_IsTrue(ts, unpacked[1])
		if name < 0 {
			return NULL
		}
	}
	return sslTxt2Obj(ts, txt, name != 0)
}

// _ssl_nid2obj is the METH_O function of _ssl.nid2obj (nid: int).
func _ssl_nid2obj(ts *ThreadState, module, arg Value) Value {
	nid := PyLong_AsInt(ts, arg)
	if nid == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return sslNid2Obj(ts, nid)
}

/* --- _SSLContext ------------------------------------------------------------ */

// _ssl__SSLContext_set_ciphers is the METH_O method set_ciphers
// (cipherlist: str).
func _ssl__SSLContext_set_ciphers(ts *ThreadState, self, arg Value) Value {
	cipherlist, ok := sslClinicStr(ts, "set_ciphers", "argument", arg)
	if !ok {
		return NULL
	}
	return sslContextSetCiphers(ts, self, cipherlist)
}

// _ssl__SSLContext__set_alpn_protocols is the METH_O method
// _set_alpn_protocols (protos: Py_buffer).
func _ssl__SSLContext__set_alpn_protocols(ts *ThreadState, self, arg Value) Value {
	var protos Py_buffer
	if !sslClinicBuffer(ts, arg, &protos) {
		return NULL
	}
	defer PyBuffer_Release(ts, &protos)
	return sslContextSetALPNProtocols(ts, self, protos.Buf[:protos.Len])
}

var _ssl__SSLContext_load_cert_chain_parser = _PyArg_Parser{
	keywords: []string{"certfile", "keyfile", "password"}, fname: "load_cert_chain"}

// _ssl__SSLContext_load_cert_chain is the METH_FASTCALL|METH_KEYWORDS method
// load_cert_chain (certfile: object, keyfile: object = None,
// password: object = None).
func _ssl__SSLContext_load_cert_chain(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var buf [3]Value
	unpacked := sslUnpackKeywords(ts, args, kwnames, &_ssl__SSLContext_load_cert_chain_parser, 1, 3, 0, buf[:])
	if unpacked == nil {
		return NULL
	}
	keyfile, password := Py_None, Py_None
	if !unpacked[1].IsNULL() {
		keyfile = unpacked[1]
	}
	if !unpacked[2].IsNULL() {
		password = unpacked[2]
	}
	return sslContextLoadCertChain(ts, self, unpacked[0], keyfile, password)
}

// _ssl__SSLContext_load_dh_params is the METH_O method load_dh_params
// (path as filepath: object).
func _ssl__SSLContext_load_dh_params(ts *ThreadState, self, filepath Value) Value {
	return sslContextLoadDHParams(ts, self, filepath)
}

var _ssl__SSLContext__wrap_socket_parser = _PyArg_Parser{
	keywords: []string{"sock", "server_side", "server_hostname", "owner", "session"}, fname: "_wrap_socket"}

// _ssl__SSLContext__wrap_socket is the METH_FASTCALL|METH_KEYWORDS method
// _wrap_socket (sock: object(subclass_of=Sock_Type), server_side: bool,
// server_hostname as hostname_obj: object = None, *, owner: object = None,
// session: object = None).
func _ssl__SSLContext__wrap_socket(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var buf [5]Value
	unpacked := sslUnpackKeywords(ts, args, kwnames, &_ssl__SSLContext__wrap_socket_parser, 2, 3, 0, buf[:])
	if unpacked == nil {
		return NULL
	}
	sockstate := socket_get_state(ts)
	if sockstate == nil {
		return NULL
	}
	if !PyObject_TypeCheck(unpacked[0], sockstate.sock_type) {
		_PyArg_BadArgument(ts, "_wrap_socket", "argument 'sock'", sockstate.sock_type.TpName, unpacked[0])
		return NULL
	}
	serverSide := PyObject_IsTrue(ts, unpacked[1])
	if serverSide < 0 {
		return NULL
	}
	hostnameObj, owner, session := Py_None, Py_None, Py_None
	if !unpacked[2].IsNULL() {
		hostnameObj = unpacked[2]
	}
	if !unpacked[3].IsNULL() {
		owner = unpacked[3]
	}
	if !unpacked[4].IsNULL() {
		session = unpacked[4]
	}
	return sslContextWrapSocket(ts, self, unpacked[0], serverSide != 0, hostnameObj, owner, session)
}

var _ssl__SSLContext__wrap_bio_parser = _PyArg_Parser{
	keywords: []string{"incoming", "outgoing", "server_side", "server_hostname", "owner", "session"}, fname: "_wrap_bio"}

// _ssl__SSLContext__wrap_bio is the METH_FASTCALL|METH_KEYWORDS method
// _wrap_bio (incoming: object(subclass_of=PySSLMemoryBIO_Type), outgoing:
// likewise, server_side: bool, server_hostname as hostname_obj: object =
// None, *, owner: object = None, session: object = None).
func _ssl__SSLContext__wrap_bio(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var buf [6]Value
	unpacked := sslUnpackKeywords(ts, args, kwnames, &_ssl__SSLContext__wrap_bio_parser, 3, 4, 0, buf[:])
	if unpacked == nil {
		return NULL
	}
	if !PyObject_TypeCheck(unpacked[0], &PySSLMemoryBIOType) {
		_PyArg_BadArgument(ts, "_wrap_bio", "argument 'incoming'", PySSLMemoryBIOType.TpName, unpacked[0])
		return NULL
	}
	if !PyObject_TypeCheck(unpacked[1], &PySSLMemoryBIOType) {
		_PyArg_BadArgument(ts, "_wrap_bio", "argument 'outgoing'", PySSLMemoryBIOType.TpName, unpacked[1])
		return NULL
	}
	serverSide := PyObject_IsTrue(ts, unpacked[2])
	if serverSide < 0 {
		return NULL
	}
	hostnameObj, owner, session := Py_None, Py_None, Py_None
	if !unpacked[3].IsNULL() {
		hostnameObj = unpacked[3]
	}
	if !unpacked[4].IsNULL() {
		owner = unpacked[4]
	}
	if !unpacked[5].IsNULL() {
		session = unpacked[5]
	}
	return sslContextWrapBIO(ts, self, sslMemoryBIOCast(unpacked[0]), sslMemoryBIOCast(unpacked[1]),
		serverSide != 0, hostnameObj, owner, session)
}

// _ssl__SSLContext_set_ecdh_curve is the METH_O method set_ecdh_curve (name:
// object).
func _ssl__SSLContext_set_ecdh_curve(ts *ThreadState, self, name Value) Value {
	return sslContextSetECDHCurve(ts, self, name)
}

var _ssl__SSLContext_set_psk_client_callback_parser = _PyArg_Parser{
	keywords: []string{"callback"}, fname: "set_psk_client_callback"}

// _ssl__SSLContext_set_psk_client_callback is the METH_FASTCALL|METH_KEYWORDS
// method set_psk_client_callback (callback: object).
func _ssl__SSLContext_set_psk_client_callback(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var buf [1]Value
	unpacked := sslUnpackKeywords(ts, args, kwnames, &_ssl__SSLContext_set_psk_client_callback_parser, 1, 1, 0, buf[:])
	if unpacked == nil {
		return NULL
	}
	return sslContextSetPSKClientCallback(ts, self, unpacked[0])
}

var _ssl__SSLContext_set_psk_server_callback_parser = _PyArg_Parser{
	keywords: []string{"callback", "identity_hint"}, fname: "set_psk_server_callback"}

// _ssl__SSLContext_set_psk_server_callback is the METH_FASTCALL|METH_KEYWORDS
// method set_psk_server_callback (callback: object, identity_hint:
// str(accept={str, NoneType}) = None).
func _ssl__SSLContext_set_psk_server_callback(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var buf [2]Value
	unpacked := sslUnpackKeywords(ts, args, kwnames, &_ssl__SSLContext_set_psk_server_callback_parser, 1, 2, 0, buf[:])
	if unpacked == nil {
		return NULL
	}
	hasHint := false
	identityHint := ""
	if !unpacked[1].IsNULL() && !Is(unpacked[1], Py_None) {
		if !PyUnicode_Check(unpacked[1]) {
			_PyArg_BadArgument(ts, "set_psk_server_callback", "argument 'identity_hint'", "str or None", unpacked[1])
			return NULL
		}
		s, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(unpacked[1]))
		if !ok {
			return NULL
		}
		if strings.IndexByte(s, 0) >= 0 {
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			return NULL
		}
		identityHint, hasHint = s, true
	}
	_ = identityHint
	_ = hasHint
	return sslContextSetPSKServerCallback(ts, self, unpacked[0])
}

/* --- _SSLContext getters and setters ---------------------------------------- */

// The setters that clinic generates call PyArg_Parse(value, "i", ...) and
// the like; CPython 3.14.6 passes the NULL value of a deletion through to
// them, so deleting such an attribute raises PyArg_Parse's TypeError.

func _ssl__SSLContext_verify_mode_set(ts *ThreadState, obj, value Value, closure any) int {
	if value.IsNULL() && sslCannotDelete(ts, obj, "verify_mode") {
		return -1
	}
	var n int
	if !PyArg_Parse(ts, value, "i", &n) {
		return -1
	}
	return sslContextVerifyModeSet(ts, obj, n)
}

func _ssl__SSLContext_verify_flags_set(ts *ThreadState, obj, value Value, closure any) int {
	if value.IsNULL() && sslCannotDelete(ts, obj, "verify_flags") {
		return -1
	}
	var newFlags uint64
	if !PyArg_Parse(ts, value, "k", &newFlags) {
		return -1
	}
	return sslContextVerifyFlagsSet(ts, obj, newFlags)
}

func _ssl__SSLContext_minimum_version_set(ts *ThreadState, obj, value Value, closure any) int {
	if value.IsNULL() && sslCannotDelete(ts, obj, "minimum_version") {
		return -1
	}
	return sslSetMinMaxProtoVersion(ts, obj, value, 0)
}

func _ssl__SSLContext_maximum_version_set(ts *ThreadState, obj, value Value, closure any) int {
	if value.IsNULL() && sslCannotDelete(ts, obj, "maximum_version") {
		return -1
	}
	return sslSetMinMaxProtoVersion(ts, obj, value, 1)
}

func _ssl__SSLContext_num_tickets_set(ts *ThreadState, obj, value Value, closure any) int {
	if value.IsNULL() && sslCannotDelete(ts, obj, "num_tickets") {
		return -1
	}
	var num int64
	if !PyArg_Parse(ts, value, "l", &num) {
		return -1
	}
	return sslContextNumTicketsSet(ts, obj, num)
}

func _ssl__SSLContext_options_set(ts *ThreadState, obj, value Value, closure any) int {
	if value.IsNULL() && sslCannotDelete(ts, obj, "options") {
		return -1
	}
	var newOpts uint64
	if !PyArg_Parse(ts, value, "O&", func(ts *ThreadState, arg Value, addr any) int {
		return _PyLong_UnsignedLongLong_Converter(ts, arg, addr.(*uint64))
	}, &newOpts) {
		return -1
	}
	return sslContextOptionsSet(ts, obj, newOpts)
}

func _ssl__SSLContext__host_flags_set(ts *ThreadState, obj, value Value, closure any) int {
	if value.IsNULL() && sslCannotDelete(ts, obj, "_host_flags") {
		return -1
	}
	var newFlags uint32
	if !PyArg_Parse(ts, value, "I", &newFlags) {
		return -1
	}
	sslContextCast(obj).hostFlags = uint64(newFlags)
	return 0
}

func _ssl__SSLContext_check_hostname_set(ts *ThreadState, obj, value Value, closure any) int {
	if value.IsNULL() && sslCannotDelete(ts, obj, "check_hostname") {
		return -1
	}
	var checkHostname int
	if !PyArg_Parse(ts, value, "p", &checkHostname) {
		return -1
	}
	return sslContextCheckHostnameSet(ts, obj, checkHostname != 0)
}

/* --- MemoryBIO --------------------------------------------------------------- */

// _ssl_MemoryBIO_read is the METH_FASTCALL method read (size as len: int =
// -1, /).
func _ssl_MemoryBIO_read(ts *ThreadState, self Value, args []Value) Value {
	length := -1
	if !_PyArg_CheckPositional(ts, "read", len(args), 0, 1) {
		return NULL
	}
	if len(args) >= 1 {
		length = PyLong_AsInt(ts, args[0])
		if length == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	return _ssl_MemoryBIO_read_impl(ts, self, length)
}

// _ssl_MemoryBIO_write is the METH_O method write (b: Py_buffer, /).
func _ssl_MemoryBIO_write(ts *ThreadState, self, arg Value) Value {
	var b Py_buffer
	if !sslClinicBuffer(ts, arg, &b) {
		return NULL
	}
	defer PyBuffer_Release(ts, &b)
	return _ssl_MemoryBIO_write_impl(ts, self, b.Buf[:b.Len])
}

/* --- Certificate -------------------------------------------------------------- */

var _ssl_Certificate_public_bytes_parser = _PyArg_Parser{keywords: []string{"format"}, fname: "public_bytes"}

// _ssl_Certificate_public_bytes is the METH_FASTCALL|METH_KEYWORDS method
// public_bytes (format: int(c_default="PY_SSL_ENCODING_PEM") = Encoding.PEM).
func _ssl_Certificate_public_bytes(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var buf [1]Value
	unpacked := sslUnpackKeywords(ts, args, kwnames, &_ssl_Certificate_public_bytes_parser, 0, 1, 0, buf[:])
	if unpacked == nil {
		return NULL
	}
	format := pySslEncodingPEM
	if !unpacked[0].IsNULL() {
		format = PyLong_AsInt(ts, unpacked[0])
		if format == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
	}
	return certificatePublicBytes(ts, self, format)
}

/* --- _SSLSocket ---------------------------------------------------------------- */

// _ssl__SSLSocket_getpeercert is the METH_FASTCALL method getpeercert (der as
// binary_mode: bool = False, /).
func _ssl__SSLSocket_getpeercert(ts *ThreadState, self Value, args []Value) Value {
	binaryMode := 0
	if !_PyArg_CheckPositional(ts, "getpeercert", len(args), 0, 1) {
		return NULL
	}
	if len(args) >= 1 {
		binaryMode = PyObject_IsTrue(ts, args[0])
		if binaryMode < 0 {
			return NULL
		}
	}
	return sslSocketGetPeerCert(ts, self, binaryMode != 0)
}

// _ssl__SSLSocket_write is the METH_O method write (b: Py_buffer, /).
func _ssl__SSLSocket_write(ts *ThreadState, self, arg Value) Value {
	var b Py_buffer
	if !sslClinicBuffer(ts, arg, &b) {
		return NULL
	}
	defer PyBuffer_Release(ts, &b)
	return sslSocketWrite(ts, self, b.Buf[:b.Len])
}

// _ssl__SSLSocket_read is the METH_VARARGS method read (size as len:
// Py_ssize_t, [buffer: Py_buffer(accept={rwbuffer})], /).
func _ssl__SSLSocket_read(ts *ThreadState, self Value, args *TupleObject) Value {
	var length int
	var buffer Py_buffer
	groupRight1 := false
	switch len(args.ObItem) {
	case 1:
		if !PyArg_ParseTuple(ts, args, "n:read", &length) {
			return NULL
		}
	case 2:
		if !PyArg_ParseTuple(ts, args, "nw*:read", &length, &buffer) {
			return NULL
		}
		defer PyBuffer_Release(ts, &buffer)
		groupRight1 = true
	default:
		PyErr_SetString(ts, PyExc_TypeError, "_ssl._SSLSocket.read requires 1 to 2 arguments")
		return NULL
	}
	var mem []byte
	if groupRight1 {
		mem = buffer.Buf[:buffer.Len]
	}
	return sslSocketRead(ts, self, length, groupRight1, mem)
}

var _ssl__SSLSocket_get_channel_binding_parser = _PyArg_Parser{keywords: []string{"cb_type"}, fname: "get_channel_binding"}

// _ssl__SSLSocket_get_channel_binding is the METH_FASTCALL|METH_KEYWORDS
// method get_channel_binding (cb_type: str = "tls-unique").
func _ssl__SSLSocket_get_channel_binding(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var buf [1]Value
	unpacked := sslUnpackKeywords(ts, args, kwnames, &_ssl__SSLSocket_get_channel_binding_parser, 0, 1, 0, buf[:])
	if unpacked == nil {
		return NULL
	}
	cbType := "tls-unique"
	if !unpacked[0].IsNULL() {
		var ok bool
		cbType, ok = sslClinicStr(ts, "get_channel_binding", "argument 'cb_type'", unpacked[0])
		if !ok {
			return NULL
		}
	}
	return sslSocketGetChannelBinding(ts, self, cbType)
}

/* --- groups --------------------------------------------------------------- */

// _ssl__SSLContext_set_groups is the METH_O method set_groups (grouplist: str).
func _ssl__SSLContext_set_groups(ts *ThreadState, self, arg Value) Value {
	grouplist, ok := sslClinicStr(ts, "set_groups", "argument", arg)
	if !ok {
		return NULL
	}
	return _ssl__SSLContext_set_groups_impl(ts, self, grouplist)
}

var _ssl__SSLContext_get_groups_parser = _PyArg_Parser{keywords: []string{"include_aliases"}, fname: "get_groups"}

// _ssl__SSLContext_get_groups is the METH_FASTCALL|METH_KEYWORDS method
// get_groups (*, include_aliases: bool = False).
func _ssl__SSLContext_get_groups(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var buf [1]Value
	unpacked := sslUnpackKeywords(ts, args, kwnames, &_ssl__SSLContext_get_groups_parser, 0, 0, 0, buf[:])
	if unpacked == nil {
		return NULL
	}
	includeAliases := false
	if !unpacked[0].IsNULL() {
		truth := PyObject_IsTrue(ts, unpacked[0])
		if truth < 0 {
			return NULL
		}
		includeAliases = truth != 0
	}
	return _ssl__SSLContext_get_groups_impl(ts, self, includeAliases)
}

/* --- signature algorithms --------------------------------------------------- */

// _ssl__SSLContext_set_client_sigalgs is the METH_O method set_client_sigalgs
// (sigalgslist: str).
func _ssl__SSLContext_set_client_sigalgs(ts *ThreadState, self, arg Value) Value {
	sigalgslist, ok := sslClinicStr(ts, "set_client_sigalgs", "argument", arg)
	if !ok {
		return NULL
	}
	return _ssl__SSLContext_set_client_sigalgs_impl(ts, self, sigalgslist)
}

// _ssl__SSLContext_set_server_sigalgs is the METH_O method set_server_sigalgs
// (sigalgslist: str).
func _ssl__SSLContext_set_server_sigalgs(ts *ThreadState, self, arg Value) Value {
	sigalgslist, ok := sslClinicStr(ts, "set_server_sigalgs", "argument", arg)
	if !ok {
		return NULL
	}
	return _ssl__SSLContext_set_server_sigalgs_impl(ts, self, sigalgslist)
}

// _ssl__SSLContext_set_ciphersuites is the METH_O method set_ciphersuites
// (ciphersuites: str).
func _ssl__SSLContext_set_ciphersuites(ts *ThreadState, self, arg Value) Value {
	ciphersuites, ok := sslClinicStr(ts, "set_ciphersuites", "argument", arg)
	if !ok {
		return NULL
	}
	return _ssl__SSLContext_set_ciphersuites_impl(ts, self, ciphersuites)
}
