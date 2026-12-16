//go:build !orochi_nossl

// SSLContext certificate stores, private keys and cipher configuration.

package vm

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/des"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/pbkdf2"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"math"
	"os"
	"strings"
	"syscall"
)

func sslKeywordValues(ts *ThreadState, fname string, args *TupleObject, kwargs *DictObject, names []string, minargs int) ([]Value, bool) {
	vals := make([]Value, len(names))
	for i := range vals {
		vals[i] = Py_None
	}
	if len(args.ObItem) > len(names) {
		PyErr_Format(ts, PyExc_TypeError, "%s() takes at most %d arguments (%d given)", fname, len(names), len(args.ObItem))
		return nil, false
	}
	copy(vals, args.ObItem)
	if kwargs != nil {
		pos := 0
		var key, value Value
		for PyDict_Next(kwargs.value(), &pos, &key, &value) {
			if !PyUnicode_Check(key) {
				PyErr_Format(ts, PyExc_TypeError, "keywords must be strings")
				return nil, false
			}
			ks := PyUnicode_AsUTF8(asStr(key))
			idx := -1
			for i, n := range names {
				if n == ks {
					idx = i
					break
				}
			}
			if idx < 0 {
				PyErr_Format(ts, PyExc_TypeError, "%s() got an unexpected keyword argument '%s'", fname, ks)
				return nil, false
			}
			if idx < len(args.ObItem) {
				PyErr_Format(ts, PyExc_TypeError, "%s() got multiple values for argument '%s'", fname, ks)
				return nil, false
			}
			vals[idx] = value
		}
	}
	for i := 0; i < minargs; i++ {
		if vals[i].IsNULL() {
			PyErr_Format(ts, PyExc_TypeError, "%s() missing required argument '%s'", fname, names[i])
			return nil, false
		}
	}
	return vals, true
}

func sslFSPath(ts *ThreadState, v Value, what string) (string, bool) {
	var bytesv Value
	if PyUnicode_FSConverter(ts, v, &bytesv) == 0 {
		if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			PyErr_Clear(ts)
			PyErr_Format(ts, PyExc_TypeError, "%s should be a valid filesystem path", what)
		}
		return "", false
	}
	s, ok := PyBytes_AsString(ts, bytesv)
	if !ok {
		return "", false
	}
	return s, true
}

// sslGoErrno returns the errno that a Go file error carries.
func sslGoErrno(err error) int {
	errno := int(syscall.EINVAL)
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		if en, ok := pathErr.Err.(syscall.Errno); ok {
			errno = int(en)
		}
	} else if en, ok := err.(syscall.Errno); ok {
		errno = int(en)
	} else if errors.Is(err, fs.ErrNotExist) {
		errno = int(syscall.ENOENT)
	} else if errors.Is(err, fs.ErrPermission) {
		errno = int(syscall.EACCES)
	}
	return errno
}

// sslRaiseGoOSError is PyErr_SetFromErrno(PyExc_OSError) for err's errno.
func sslRaiseGoOSError(ts *ThreadState, err error) {
	PyErr_SetFromErrno(ts, PyExc_OSError, sslGoErrno(err))
}

func sslRaiseGoOSErrorFilename(ts *ThreadState, err error, filename string) {
	PyErr_SetFromErrnoWithFilenameObject(ts, PyExc_OSError, sslGoErrno(err), PyUnicode_FromString(filename))
}

// sslPwinfoSet is _pwinfo_set: the bytes of a str, bytes or bytearray
// password, or a TypeError with badTypeError.
func sslPwinfoSet(ts *ThreadState, password Value, badTypeError string) ([]byte, bool) {
	var data []byte
	if PyUnicode_Check(password) {
		b := PyUnicode_AsUTF8String(ts, password)
		if b.IsNULL() {
			return nil, false
		}
		s, _ := PyBytes_AsString(ts, b)
		data = []byte(s)
	} else if PyBytes_Check(password) {
		s, ok := PyBytes_AsString(ts, password)
		if !ok {
			return nil, false
		}
		data = []byte(s)
	} else if PyByteArray_Check(password) {
		data = append([]byte(nil), PyByteArray_AsString(password)...)
	} else {
		PyErr_SetString(ts, PyExc_TypeError, badTypeError)
		return nil, false
	}
	if len(data) > math.MaxInt32 {
		PyErr_Format(ts, PyExc_ValueError, "password cannot be longer than %d bytes", math.MaxInt32)
		return nil, false
	}
	return data, true
}

// sslPasswordFor is _password_callback: the password OpenSSL asks for when a
// key is encrypted, from the callable or the password that was validated
// when load_cert_chain began (fixed, when callback is NULL).
func sslPasswordFor(ts *ThreadState, callback Value, fixed []byte) ([]byte, bool) {
	const pemBufsize = 1024
	password := fixed
	if !callback.IsNULL() {
		ret := PyObject_CallNoArgs(ts, callback)
		if ret.IsNULL() {
			return nil, false
		}
		var ok bool
		password, ok = sslPwinfoSet(ts, ret, "password callback must return a string")
		if !ok {
			return nil, false
		}
	}
	if len(password) > pemBufsize {
		PyErr_Format(ts, PyExc_ValueError, "password cannot be longer than %d bytes", pemBufsize)
		return nil, false
	}
	return password, true
}

func sslPEMBlocks(data []byte) []*pem.Block {
	var out []*pem.Block
	for {
		var b *pem.Block
		b, data = pem.Decode(data)
		if b == nil {
			return out
		}
		out = append(out, b)
	}
}

func sslDERInt(n *sslDERNode) int {
	v := 0
	for _, c := range n.content {
		v = v<<8 | int(c)
	}
	return v
}

func sslHashForOID(oid string) func() hash.Hash {
	switch oid {
	case "1.2.840.113549.2.7":
		return sha1.New
	case "1.2.840.113549.2.9":
		return sha256.New
	case "1.2.840.113549.2.10":
		return sha512.New384
	case "1.2.840.113549.2.11":
		return sha512.New
	case "1.2.840.113549.2.8":
		return sha256.New224
	default:
		return nil
	}
}

func sslDecryptPBES2(params *sslDERNode, encrypted, password []byte) ([]byte, error) {
	parts, err := sslDERChildren(params.content)
	if err != nil || len(parts) != 2 {
		return nil, errors.New("bad PBES2 parameters")
	}
	kdfParts, err := sslDERChildren(parts[0].content)
	if err != nil || len(kdfParts) < 2 {
		return nil, errors.New("bad PBKDF2 algorithm")
	}
	kdfOID, _ := sslDecodeOID(kdfParts[0].content)
	if kdfOID != "1.2.840.113549.1.5.12" {
		return nil, errors.New("unsupported PBES2 KDF")
	}
	kdfParamParts, err := sslDERChildren(kdfParts[1].content)
	if err != nil || len(kdfParamParts) < 2 {
		return nil, errors.New("bad PBKDF2 parameters")
	}
	salt := kdfParamParts[0].content
	iterations := sslDERInt(kdfParamParts[1])
	keyLen := 0
	prfOID := "1.2.840.113549.2.7" // hmacWithSHA1 default
	for _, p := range kdfParamParts[2:] {
		if p.tag == 2 {
			keyLen = sslDERInt(p)
		} else if p.tag == 16 {
			prfParts, err := sslDERChildren(p.content)
			if err == nil && len(prfParts) != 0 {
				prfOID, _ = sslDecodeOID(prfParts[0].content)
			}
		}
	}
	h := sslHashForOID(prfOID)
	if h == nil {
		return nil, errors.New("unsupported PBKDF2 PRF")
	}
	encParts, err := sslDERChildren(parts[1].content)
	if err != nil || len(encParts) < 1 {
		return nil, errors.New("bad encryption scheme")
	}
	encOID, _ := sslDecodeOID(encParts[0].content)
	iv := []byte(nil)
	if len(encParts) > 1 {
		iv = encParts[1].content
	}
	need := 0
	var newBlock func([]byte) (cipher.Block, error)
	switch encOID {
	case "2.16.840.1.101.3.4.1.2":
		need = 16
		newBlock = func(key []byte) (cipher.Block, error) { return aes.NewCipher(key) }
	case "2.16.840.1.101.3.4.1.22":
		need = 24
		newBlock = func(key []byte) (cipher.Block, error) { return aes.NewCipher(key) }
	case "2.16.840.1.101.3.4.1.42":
		need = 32
		newBlock = func(key []byte) (cipher.Block, error) { return aes.NewCipher(key) }
	case "1.2.840.113549.3.7":
		need = 24
		newBlock = func(key []byte) (cipher.Block, error) { return des.NewTripleDESCipher(key) }
	default:
		return nil, errors.New("unsupported PBES2 cipher")
	}
	if keyLen == 0 {
		keyLen = need
	}
	if keyLen != need || len(iv) != newBlockSize(newBlock, keyLen) {
		return nil, errors.New("bad PBES2 key or IV")
	}
	key, err := pbkdf2.Key(h, string(password), salt, iterations, keyLen)
	if err != nil {
		return nil, err
	}
	block, err := newBlock(key)
	if err != nil {
		return nil, err
	}
	if len(encrypted) == 0 || len(encrypted)%block.BlockSize() != 0 {
		return nil, errors.New("bad encrypted data")
	}
	plain := append([]byte(nil), encrypted...)
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(plain, plain)
	pad := int(plain[len(plain)-1])
	if pad == 0 || pad > block.BlockSize() || pad > len(plain) {
		return nil, errors.New("bad decrypt")
	}
	for _, c := range plain[len(plain)-pad:] {
		if int(c) != pad {
			return nil, errors.New("bad decrypt")
		}
	}
	return plain[:len(plain)-pad], nil
}

func newBlockSize(f func([]byte) (cipher.Block, error), keyLen int) int {
	b, err := f(make([]byte, keyLen))
	if err != nil {
		return 0
	}
	return b.BlockSize()
}

func sslDecryptEncryptedPrivateKey(block *pem.Block, password []byte) ([]byte, string, error) {
	if block.Type == "ENCRYPTED PRIVATE KEY" {
		top, rest, err := sslParseDER(block.Bytes)
		if err != nil || len(rest) != 0 {
			return nil, "", errors.New("bad encrypted private key")
		}
		parts, err := sslDERChildren(top.content)
		if err != nil || len(parts) != 2 {
			return nil, "", errors.New("bad encrypted private key")
		}
		algParts, err := sslDERChildren(parts[0].content)
		if err != nil || len(algParts) < 2 {
			return nil, "", errors.New("bad encrypted private key")
		}
		oid, _ := sslDecodeOID(algParts[0].content)
		if oid != "1.2.840.113549.1.5.13" {
			return nil, "", errors.New("unsupported encrypted private key")
		}
		plain, err := sslDecryptPBES2(algParts[1], parts[1].content, password)
		if err != nil {
			return nil, "", err
		}
		if _, err := x509.ParsePKCS8PrivateKey(plain); err != nil {
			return nil, "", errors.New("bad decrypt")
		}
		return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: plain}), "PRIVATE KEY", nil
	}
	if x509.IsEncryptedPEMBlock(block) {
		plain, err := x509.DecryptPEMBlock(block, password)
		if err != nil {
			return nil, "", err
		}
		return pem.EncodeToMemory(&pem.Block{Type: block.Type, Bytes: plain}), block.Type, nil
	}
	return pem.EncodeToMemory(block), block.Type, nil
}

func sslKeyBlocksEncrypted(blocks []*pem.Block) bool {
	for _, b := range blocks {
		if b.Type == "ENCRYPTED PRIVATE KEY" || x509.IsEncryptedPEMBlock(b) {
			return true
		}
	}
	return false
}

func sslLoadCertChain(ctx *PySSLContext, certDERs [][]byte, keyData []byte, password []byte) (tls.Certificate, error) {
	var certPEM bytes.Buffer
	for _, der := range certDERs {
		certPEM.Write(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	}
	if certPEM.Len() == 0 {
		return tls.Certificate{}, errors.New("PEM lib")
	}
	var keyPEM bytes.Buffer
	for _, b := range sslPEMBlocks(keyData) {
		switch b.Type {
		case "PRIVATE KEY", "RSA PRIVATE KEY", "EC PRIVATE KEY", "ENCRYPTED PRIVATE KEY":
			enc := b.Type == "ENCRYPTED PRIVATE KEY" || x509.IsEncryptedPEMBlock(b)
			if enc && len(password) == 0 {
				return tls.Certificate{}, errors.New("PEM lib")
			}
			plain, typ, err := sslDecryptEncryptedPrivateKey(b, password)
			if err != nil {
				return tls.Certificate{}, errors.New("PEM lib")
			}
			_ = typ
			keyPEM.Write(plain)
		}
	}
	if keyPEM.Len() == 0 {
		return tls.Certificate{}, errors.New("PEM lib")
	}
	cert, err := tls.X509KeyPair(certPEM.Bytes(), keyPEM.Bytes())
	if err != nil {
		if strings.Contains(err.Error(), "private key does not match") || strings.Contains(err.Error(), "does not match") {
			return tls.Certificate{}, errors.New("KEY_VALUES_MISMATCH")
		}
		return tls.Certificate{}, errors.New("PEM lib")
	}
	if len(cert.Certificate) != 0 {
		cert.Leaf, _ = x509.ParseCertificate(cert.Certificate[0])
	}
	return cert, nil
}

func sslCertKeyKind(cert tls.Certificate) string {
	switch cert.PrivateKey.(type) {
	case *rsa.PrivateKey:
		return "rsa"
	case *ecdsa.PrivateKey:
		return "ecdsa"
	case ed25519.PrivateKey:
		return "ed25519"
	}
	return "unknown"
}

func sslContextLoadDHParams(ts *ThreadState, self, filepath Value) Value {
	// crypto/tls never negotiates ephemeral-DH ciphersuites, so parameters
	// can have no observable effect on connections. What remains observable
	// is the file validation itself: read the PEM "DH PARAMETERS" block and
	// check that it is a DER sequence of integers, as OpenSSL's
	// PEM_read_bio_DHparams does.
	f, _ := Py_fopen(ts, filepath, "rb")
	if f == nil {
		return NULL
	}
	data, err := io.ReadAll(f)
	f.Close()
	if err != nil {
		PyErr_SetFromErrnoWithFilenameObject(ts, PyExc_OSError, sslGoErrno(err), filepath)
		return NULL
	}
	state := ssl_get_state(ts)
	var block *pem.Block
	for _, b := range sslPEMBlocks(data) {
		if b.Type == "DH PARAMETERS" {
			block = b
			break
		}
	}
	valid := false
	if block != nil {
		if top, rest, err := sslParseDER(block.Bytes); err == nil && len(rest) == 0 && top.tag == 16 && top.constructed {
			if children, err := sslDERChildren(top.content); err == nil && len(children) >= 2 {
				valid = true
				for _, c := range children {
					if c.tag != 2 || c.constructed {
						valid = false
					}
				}
			}
		}
	}
	if !valid {
		fillAndSetSSLError(ts, state, NULL, 0, "no start line", "PEM", "NO_START_LINE", -1, "", 4472)
		return NULL
	}
	return Py_None
}

func sslContextLoadCertChain(ts *ThreadState, self, certfile, keyfile, password Value) Value {
	var certfileBytes, keyfileBytes Value
	hasKeyfile := !Is(keyfile, Py_None)
	if PyUnicode_FSConverter(ts, certfile, &certfileBytes) == 0 {
		if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			PyErr_SetString(ts, PyExc_TypeError, "certfile should be a valid filesystem path")
		}
		return NULL
	}
	if hasKeyfile && PyUnicode_FSConverter(ts, keyfile, &keyfileBytes) == 0 {
		if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			PyErr_SetString(ts, PyExc_TypeError, "keyfile should be a valid filesystem path")
		}
		return NULL
	}
	// The password is checked before any file is read; a callable is only
	// called when OpenSSL needs the password of an encrypted key.
	callback, fixed := NULL, []byte(nil)
	if !Is(password, Py_None) {
		if PyCallable_Check(password) {
			callback = password
		} else {
			var ok bool
			fixed, ok = sslPwinfoSet(ts, password, "password should be a string or callable")
			if !ok {
				return NULL
			}
		}
	}
	certpath := PyBytes_AS_STRING(certfileBytes)
	keypath := certpath
	if hasKeyfile {
		keypath = PyBytes_AS_STRING(keyfileBytes)
	}
	certData, err := os.ReadFile(certpath)
	if err != nil {
		sslRaiseGoOSError(ts, err)
		return NULL
	}
	keyData := certData
	if hasKeyfile {
		keyData, err = os.ReadFile(keypath)
		if err != nil {
			sslRaiseGoOSError(ts, err)
			return NULL
		}
	}
	// SSL_CTX_use_certificate_chain_file sets the certificate and adds
	// the chain before the key is read; ssl_security_cert refuses keys
	// below the security level of the context.
	ctx0 := sslContextCast(self)
	ctx0.mu.Lock()
	secLevel := ctx0.securityLevel
	ctx0.mu.Unlock()
	certDERs, e := sslUseCertificateChainSecurity(certData, secLevel)
	if e != nil {
		sslRaiseOSSLErr(ts, e, 4163)
		return NULL
	}
	var passwordBytes []byte
	if sslKeyBlocksEncrypted(sslPEMBlocks(keyData)) && !Is(password, Py_None) {
		var ok bool
		passwordBytes, ok = sslPasswordFor(ts, callback, fixed)
		if !ok {
			return NULL
		}
	}
	ctx := sslContextCast(self)
	cert, err := sslLoadCertChain(ctx, certDERs, keyData, passwordBytes)
	if err != nil {
		state := ssl_get_state(ts)
		if err.Error() == "KEY_VALUES_MISMATCH" {
			fillAndSetSSLError(ts, state, state.PySSLCertVerificationError, 0, "key values mismatch", "SSL", "KEY_VALUES_MISMATCH", -1, "", 4198)
		} else {
			fillAndSetSSLError(ts, state, NULL, 524297, "PEM lib", "SSL", "", -1, "", 4184)
		}
		return NULL
	}
	ctx.mu.Lock()
	// OpenSSL keeps one certificate per key type in a context: loading a
	// second chain with a different key kind adds it (server picks using
	// the peer's signature algorithms), while a chain of the same kind
	// replaces the previous one.
	replaced := false
	for i, existing := range ctx.certificates {
		if sslCertKeyKind(existing) == sslCertKeyKind(cert) {
			ctx.certificates[i] = cert
			replaced = true
		}
	}
	if !replaced {
		ctx.certificates = append(ctx.certificates, cert)
	}
	ctx.hasCertificate = true
	ctx.mu.Unlock()
	return Py_None
}

// sslSecurityCertKey is ssl_security_cert_key with the default security
// callback (ssl_security_default_callback) of a context at level.
func sslSecurityCertKey(x *sslX509, level int) bool {
	if level <= 0 {
		return true
	}
	if level > len(sslMinbitsTable) {
		level = len(sslMinbitsTable)
	}
	secbits := -1
	if x.pkey != nil {
		secbits = sslPKeySecurityBits(x.pkey)
	}
	return secbits >= sslMinbitsTable[level-1]
}

// sslUseCertificateChainSecurity is the reading and security part of
// use_certificate_chain_file (ssl/ssl_rsa.c): the first certificate must
// read (PEM_read_bio_X509_AUX, else ERR_R_PEM_LIB) and pass
// ssl_security_cert (SSL_R_EE_KEY_TOO_SMALL); then each chain certificate
// is read with PEM_read_bio_X509 until the end of the data, and must pass
// ssl_security_cert (SSL_R_CA_KEY_TOO_SMALL). A read that stops at
// anything but PEM_R_NO_START_LINE fails with that error. The result is
// the DER of the certificate and its chain; setting them with the key is
// left to sslLoadCertChain.
func sslUseCertificateChainSecurity(certData []byte, level int) ([][]byte, *sslOSSLErr) {
	bp := &sslBIO{data: certData}
	x, _ := sslPEMReadBioX509(bp, true)
	if x == nil {
		return nil, errSSLPEMLib
	}
	if !sslSecurityCertKey(x, level) {
		return nil, errSSLEEKeyTooSmall
	}
	ders := [][]byte{x.der}
	for {
		ca, err := sslPEMReadBioX509(bp, false)
		if ca == nil {
			/* When the while loop ends, it's usually just EOF. */
			if e, ok := err.(*sslOSSLErr); ok && e != errPEMNoStartLine {
				return nil, e
			}
			return ders, nil
		}
		if !sslSecurityCertKey(ca, level) {
			return nil, errSSLCAKeyTooSmall
		}
		ders = append(ders, ca.der)
	}
}

// sslRaiseOSSLErr raises the SSLError _setSSLError(state, NULL, 0, ...)
// raises for the last OpenSSL error e.
func sslRaiseOSSLErr(ts *ThreadState, e *sslOSSLErr, line int) {
	state := ssl_get_state(ts)
	fillAndSetSSLError(ts, state, NULL, e.reason, e.text, e.lib, e.name, -1, "", line)
}

// _ssl__SSLContext_load_verify_locations_parser is the _PyArg_Parser of
// load_verify_locations (Modules/clinic/_ssl.c.h).
var _ssl__SSLContext_load_verify_locations_parser = _PyArg_Parser{
	keywords: []string{"cafile", "capath", "cadata"}, fname: "load_verify_locations"}

// _ssl__SSLContext_load_verify_locations is the METH_FASTCALL|METH_KEYWORDS
// method load_verify_locations (cafile: object = None, capath: object =
// None, cadata: object = None).
func _ssl__SSLContext_load_verify_locations(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var buf [3]Value
	unpacked := sslUnpackKeywords(ts, args, kwnames, &_ssl__SSLContext_load_verify_locations_parser, 0, 3, 0, buf[:])
	if unpacked == nil {
		return NULL
	}
	vals := [3]Value{Py_None, Py_None, Py_None}
	for i := range vals {
		if !unpacked[i].IsNULL() {
			vals[i] = unpacked[i]
		}
	}
	return sslContextLoadVerifyLocations(ts, self, vals[0], vals[1], vals[2])
}

// sslAddCACerts is _add_ca_certs of Modules/_ssl.c: 0 on success, -1 with
// an exception set.
func sslAddCACerts(ts *ThreadState, ctx *PySSLContext, data []byte, pem bool) int {
	if len(data) <= 0 {
		PyErr_SetString(ts, PyExc_ValueError, "Empty certificate data")
		return -1
	}
	if len(data) > 1<<31-1 {
		PyErr_SetString(ts, PyExc_OverflowError, "Certificate data is too long.")
		return -1
	}
	st := ctx.store
	st.mu.Lock()
	e := st.addCACertsLocked(data, pem)
	st.mu.Unlock()
	if e == nil {
		return 0
	}
	if e.msg != "" {
		state := ssl_get_state(ts)
		fillAndSetSSLError(ts, state, NULL, 0, e.msg, "", "", -1, "", 4282)
		return -1
	}
	sslRaiseOSSLErr(ts, e.last, 4295)
	return -1
}

// sslContextLoadVerifyLocations is
// _ssl__SSLContext_load_verify_locations_impl.
func sslContextLoadVerifyLocations(ts *ThreadState, self, cafile, capath, cadata Value) Value {
	ctx := sslContextCast(self)
	hasCafile := !Is(cafile, Py_None)
	hasCapath := !Is(capath, Py_None)
	hasCadata := !Is(cadata, Py_None)
	if !hasCafile && !hasCapath && !hasCadata {
		PyErr_SetString(ts, PyExc_TypeError, "cafile, capath and cadata cannot be all omitted")
		return NULL
	}
	var cafileBytes, capathBytes Value
	if hasCafile && PyUnicode_FSConverter(ts, cafile, &cafileBytes) == 0 {
		if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			PyErr_SetString(ts, PyExc_TypeError, "cafile should be a valid filesystem path")
		}
		return NULL
	}
	if hasCapath && PyUnicode_FSConverter(ts, capath, &capathBytes) == 0 {
		if PyErr_ExceptionMatches(ts, PyExc_TypeError) {
			PyErr_SetString(ts, PyExc_TypeError, "capath should be a valid filesystem path")
		}
		return NULL
	}

	/* validate cadata type and load cadata */
	if hasCadata {
		if PyUnicode_Check(cadata) {
			cadataASCII := PyUnicode_AsASCIIString(ts, cadata)
			if cadataASCII.IsNULL() {
				if PyErr_ExceptionMatches(ts, PyExc_UnicodeEncodeError) {
					PyErr_SetString(ts, PyExc_TypeError, "cadata should be an ASCII string or a bytes-like object")
				}
				return NULL
			}
			if sslAddCACerts(ts, ctx, []byte(PyBytes_AS_STRING(cadataASCII)), true) == -1 {
				return NULL
			}
		} else if PyObject_CheckBuffer(cadata) {
			data, ok := bytesLikeBytes(ts, cadata)
			if !ok {
				return NULL
			}
			if sslAddCACerts(ts, ctx, data, false) == -1 {
				return NULL
			}
		} else {
			PyErr_SetString(ts, PyExc_TypeError, "cadata should be an ASCII string or a bytes-like object")
			return NULL
		}
	}

	/* load cafile or capath: SSL_CTX_load_verify_locations */
	if hasCafile || hasCapath {
		st := ctx.store
		st.mu.Lock()
		var err error
		if hasCafile {
			/* SSL_CTX_load_verify_file: X509_LOOKUP_load_file_ex */
			st.hasFile = true
			_, err = st.loadCertCRLFileLocked(PyBytes_AS_STRING(cafileBytes))
		}
		if err == nil && hasCapath {
			/* SSL_CTX_load_verify_dir: X509_LOOKUP_add_dir */
			err = st.addDirLookupLocked(PyBytes_AS_STRING(capathBytes))
		}
		st.mu.Unlock()
		if err != nil {
			if e, ok := err.(*sslOSSLErr); ok {
				sslRaiseOSSLErr(ts, e, 4416)
			} else {
				sslRaiseGoOSError(ts, err)
			}
			return NULL
		}
	}
	return Py_None
}

// sslContextSetDefaultVerifyPaths is
// _ssl__SSLContext_set_default_verify_paths_impl:
// SSL_CTX_set_default_verify_paths, which does not fail.
func sslContextSetDefaultVerifyPaths(ts *ThreadState, self Value) Value {
	st := sslContextCast(self).store
	st.mu.Lock()
	st.setDefaultPathsLocked()
	st.mu.Unlock()
	return Py_None
}

// sslStoreCertDict is _decode_certificate of a store certificate.
func sslStoreCertDict(ts *ThreadState, x *sslX509) Value {
	v := sslDecodeCertificate(ts, &x509.Certificate{Raw: x.der})
	if v.IsNULL() && PyErr_Occurred(ts) == nil {
		state := ssl_get_state(ts)
		fillAndSetSSLError(ts, state, NULL, 0, "unable to decode certificate", "", "", -1, "", 0)
	}
	return v
}

var _ssl__SSLContext_get_ca_certs_parser = _PyArg_Parser{keywords: []string{"binary_form"}, fname: "get_ca_certs"}

// _ssl__SSLContext_get_ca_certs is the METH_FASTCALL|METH_KEYWORDS method
// get_ca_certs (binary_form: bool = False).
func _ssl__SSLContext_get_ca_certs(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	var buf [1]Value
	unpacked := sslUnpackKeywords(ts, args, kwnames, &_ssl__SSLContext_get_ca_certs_parser, 0, 1, 0, buf[:])
	if unpacked == nil {
		return NULL
	}
	binary := false
	if !unpacked[0].IsNULL() {
		truth := PyObject_IsTrue(ts, unpacked[0])
		if truth < 0 {
			return NULL
		}
		binary = truth != 0
	}
	return sslContextGetCACerts(ts, self, binary)
}

// sslContextGetCACerts is _ssl__SSLContext_get_ca_certs_impl: the
// certificates of the store that X509_check_ca accepts, in the order of
// the store's objects.
func sslContextGetCACerts(ts *ThreadState, self Value, binary bool) Value {
	st := sslContextCast(self).store
	st.mu.Lock()
	objs := st.objectsLocked()
	st.mu.Unlock()
	rlist := PyList_New(0)
	for _, obj := range objs {
		if obj.typ != x509LUX509 {
			continue
		}
		cert := obj.x509
		if cert.X509CheckCA() == 0 {
			continue
		}
		var ci Value
		if binary {
			ci = PyBytes_FromStringAndSize(string(cert.der))
		} else {
			ci = sslStoreCertDict(ts, cert)
		}
		if ci.IsNULL() {
			return NULL
		}
		if PyList_Append(ts, rlist.value(), ci) == -1 {
			return NULL
		}
	}
	return rlist.value()
}

// sslContextCertStoreStats is _ssl__SSLContext_cert_store_stats_impl.
func sslContextCertStoreStats(ts *ThreadState, self Value) Value {
	st := sslContextCast(self).store
	x509count, crl, ca := 0, 0, 0
	st.mu.Lock()
	for _, obj := range st.objs {
		switch obj.typ {
		case x509LUX509:
			x509count++
			if obj.x509.X509CheckCA() != 0 {
				ca++
			}
		case x509LUCRL:
			crl++
		}
	}
	st.mu.Unlock()
	d := PyDict_New()
	PyDict_SetItemString(ts, d, "x509", MakeInt(int64(x509count)))
	PyDict_SetItemString(ts, d, "crl", MakeInt(int64(crl)))
	PyDict_SetItemString(ts, d, "x509_ca", MakeInt(int64(ca)))
	return d
}

// ---- cipher rules ---------------------------------------------------------

type sslCipherInfo struct {
	id           uint16
	name         string
	goName       string
	protocol     string
	bits         int
	aead         bool
	symmetric    string
	digest       string
	kea          string
	auth         string
	insecure     bool
	rsaTransport bool
}

var sslCipherCatalog = []sslCipherInfo{
	{id: 0x1302, name: "TLS_AES_256_GCM_SHA384", protocol: "TLSv1.3", bits: 256, aead: true, symmetric: "aes-256-gcm", kea: "kx-any", auth: "auth-any"},
	{id: 0x1303, name: "TLS_CHACHA20_POLY1305_SHA256", protocol: "TLSv1.3", bits: 256, aead: true, symmetric: "chacha20-poly1305", kea: "kx-any", auth: "auth-any"},
	{id: 0x1301, name: "TLS_AES_128_GCM_SHA256", protocol: "TLSv1.3", bits: 128, aead: true, symmetric: "aes-128-gcm", kea: "kx-any", auth: "auth-any"},
	{id: 0xc02c, name: "ECDHE-ECDSA-AES256-GCM-SHA384", goName: "TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384", protocol: "TLSv1.2", bits: 256, aead: true, symmetric: "aes-256-gcm", kea: "kx-ecdhe", auth: "auth-ecdsa"},
	{id: 0xc030, name: "ECDHE-RSA-AES256-GCM-SHA384", goName: "TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384", protocol: "TLSv1.2", bits: 256, aead: true, symmetric: "aes-256-gcm", kea: "kx-ecdhe", auth: "auth-rsa"},
	{id: 0xc02b, name: "ECDHE-ECDSA-AES128-GCM-SHA256", goName: "TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256", protocol: "TLSv1.2", bits: 128, aead: true, symmetric: "aes-128-gcm", kea: "kx-ecdhe", auth: "auth-ecdsa"},
	{id: 0xc02f, name: "ECDHE-RSA-AES128-GCM-SHA256", goName: "TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256", protocol: "TLSv1.2", bits: 128, aead: true, symmetric: "aes-128-gcm", kea: "kx-ecdhe", auth: "auth-rsa"},
	{id: 0xcca9, name: "ECDHE-ECDSA-CHACHA20-POLY1305", goName: "TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256", protocol: "TLSv1.2", bits: 256, aead: true, symmetric: "chacha20-poly1305", kea: "kx-ecdhe", auth: "auth-ecdsa"},
	{id: 0xcca8, name: "ECDHE-RSA-CHACHA20-POLY1305", goName: "TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256", protocol: "TLSv1.2", bits: 256, aead: true, symmetric: "chacha20-poly1305", kea: "kx-ecdhe", auth: "auth-rsa"},
	{id: 0xc023, name: "ECDHE-ECDSA-AES128-SHA256", goName: "TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA256", protocol: "TLSv1.2", bits: 128, symmetric: "aes-128-cbc", digest: "sha256", kea: "kx-ecdhe", auth: "auth-ecdsa", insecure: true},
	{id: 0xc027, name: "ECDHE-RSA-AES128-SHA256", goName: "TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA256", protocol: "TLSv1.2", bits: 128, symmetric: "aes-128-cbc", digest: "sha256", kea: "kx-ecdhe", auth: "auth-rsa", insecure: true},
	{id: 0xc009, name: "ECDHE-ECDSA-AES128-SHA", goName: "TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA", protocol: "TLSv1.0", bits: 128, symmetric: "aes-128-cbc", digest: "sha1", kea: "kx-ecdhe", auth: "auth-ecdsa"},
	{id: 0xc013, name: "ECDHE-RSA-AES128-SHA", goName: "TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA", protocol: "TLSv1.0", bits: 128, symmetric: "aes-128-cbc", digest: "sha1", kea: "kx-ecdhe", auth: "auth-rsa"},
	{id: 0xc00a, name: "ECDHE-ECDSA-AES256-SHA", goName: "TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA", protocol: "TLSv1.0", bits: 256, symmetric: "aes-256-cbc", digest: "sha1", kea: "kx-ecdhe", auth: "auth-ecdsa"},
	{id: 0xc014, name: "ECDHE-RSA-AES256-SHA", goName: "TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA", protocol: "TLSv1.0", bits: 256, symmetric: "aes-256-cbc", digest: "sha1", kea: "kx-ecdhe", auth: "auth-rsa"},
	{id: 0x009c, name: "AES128-GCM-SHA256", goName: "TLS_RSA_WITH_AES_128_GCM_SHA256", protocol: "TLSv1.2", bits: 128, aead: true, symmetric: "aes-128-gcm", kea: "kx-rsa", auth: "auth-rsa", insecure: true, rsaTransport: true},
	{id: 0x009d, name: "AES256-GCM-SHA384", goName: "TLS_RSA_WITH_AES_256_GCM_SHA384", protocol: "TLSv1.2", bits: 256, aead: true, symmetric: "aes-256-gcm", kea: "kx-rsa", auth: "auth-rsa", insecure: true, rsaTransport: true},
	{id: 0x003c, name: "AES128-SHA256", goName: "TLS_RSA_WITH_AES_128_CBC_SHA256", protocol: "TLSv1.2", bits: 128, symmetric: "aes-128-cbc", digest: "sha256", kea: "kx-rsa", auth: "auth-rsa", insecure: true, rsaTransport: true},
	{id: 0x002f, name: "AES128-SHA", goName: "TLS_RSA_WITH_AES_128_CBC_SHA", protocol: "SSLv3", bits: 128, symmetric: "aes-128-cbc", digest: "sha1", kea: "kx-rsa", auth: "auth-rsa", insecure: true, rsaTransport: true},
	{id: 0x0035, name: "AES256-SHA", goName: "TLS_RSA_WITH_AES_256_CBC_SHA", protocol: "SSLv3", bits: 256, symmetric: "aes-256-cbc", digest: "sha1", kea: "kx-rsa", auth: "auth-rsa", insecure: true, rsaTransport: true},
}

var sslCipherMasterOrder = []string{
	"ECDHE-ECDSA-AES256-GCM-SHA384", "ECDHE-RSA-AES256-GCM-SHA384",
	"ECDHE-ECDSA-CHACHA20-POLY1305", "ECDHE-RSA-CHACHA20-POLY1305",
	"ECDHE-ECDSA-AES128-GCM-SHA256", "ECDHE-RSA-AES128-GCM-SHA256",
	"ECDHE-ECDSA-AES128-SHA256", "ECDHE-RSA-AES128-SHA256",
	"ECDHE-ECDSA-AES256-SHA", "ECDHE-RSA-AES256-SHA",
	"ECDHE-ECDSA-AES128-SHA", "ECDHE-RSA-AES128-SHA",
	"AES256-GCM-SHA384", "AES128-GCM-SHA256",
	"AES256-SHA256", "AES128-SHA256", "AES256-SHA", "AES128-SHA",
}

func sslCipherSelectionOrder() []sslCipherInfo {
	rank := make(map[string]int)
	for i, name := range sslCipherMasterOrder {
		rank[name] = i
	}
	entries := append([]sslCipherInfo(nil), sslCipherCatalog[3:]...)
	for i := 0; i < len(entries); i++ {
		for j := i + 1; j < len(entries); j++ {
			if rank[entries[j].name] < rank[entries[i].name] {
				entries[i], entries[j] = entries[j], entries[i]
			}
		}
	}
	return entries
}

func sslCipherMatches(c sslCipherInfo, term string) bool {
	upper := strings.ToUpper(term)
	name := strings.ToUpper(c.name)
	goName := strings.ToUpper(c.goName)
	if upper == name || (goName != "" && upper == goName) {
		return true
	}
	if c.protocol == "TLSv1.3" {
		// TLS 1.3 suites are not controlled by OpenSSL cipher strings.
		return false
	}
	switch upper {
	case "ALL":
		return !strings.Contains(name, "NULL")
	case "DEFAULT":
		return false // expanded by the caller
	case "COMPLEMENTOFDEFAULT":
		return false // handled by the caller
	case "HIGH":
		return c.bits >= 128
	case "MEDIUM", "LOW", "EXP", "EXPORT":
		return false
	case "AES":
		return strings.Contains(c.symmetric, "aes")
	case "AES128":
		return strings.Contains(c.symmetric, "aes-128")
	case "AES256":
		return strings.Contains(c.symmetric, "aes-256")
	case "AESGCM":
		return strings.Contains(c.symmetric, "gcm")
	case "AESCCM":
		return false
	case "CHACHA20":
		return strings.Contains(c.symmetric, "chacha20")
	case "ECDHE", "EECDH", "ECDH":
		return c.kea == "kx-ecdhe"
	case "ECDSA":
		return c.auth == "auth-ecdsa"
	case "RSA":
		return c.auth == "auth-rsa" || c.rsaTransport
	case "ARSA":
		return c.auth == "auth-rsa"
	case "KRSA":
		return c.rsaTransport
	case "DHE", "EDH", "KEDH", "DSS", "ADH", "AECDH", "PSK", "SRP", "CAMELLIA", "ARIA":
		return false
	case "ANULL":
		return false
	case "ENULL", "NULL":
		return strings.Contains(name, "NULL")
	case "SHA1", "SHA":
		return c.digest == "sha1"
	case "SHA256":
		return c.digest == "sha256" || strings.HasSuffix(name, "SHA256")
	case "SHA384":
		return c.digest == "sha384" || strings.HasSuffix(name, "SHA384")
	case "SSLV3":
		return c.protocol == "SSLv3"
	case "TLSV1":
		return c.protocol == "TLSv1.0"
	case "TLSV1.2":
		return c.protocol == "TLSv1.2"
	}
	return false
}

func sslCipherMatchesAll(c sslCipherInfo, token string) bool {
	parts := strings.Split(token, "+")
	for _, part := range parts {
		if part == "" || !sslCipherMatches(c, part) {
			return false
		}
	}
	return true
}

func sslExpandCipherToken(token string) []string {
	switch strings.ToUpper(token) {
	case "DEFAULT":
		return []string{"ALL", "!aNULL", "!eNULL", "!SSLv2", "!LOW", "!EXP"}
	case "COMPLEMENTOFDEFAULT":
		return []string{"ALL", "-HIGH", "-AES", "-CHACHA20"}
	default:
		return []string{token}
	}
}

func sslSelectCiphers(rule string) []sslCipherInfo {
	// ssl_create_cipher_list: a rule that starts with "DEFAULT" applies the
	// default list first and then whatever follows the seven characters,
	// so "DEFAULT@SECLEVEL=1" is "DEFAULT" and "@SECLEVEL=1".
	if strings.HasPrefix(rule, "DEFAULT") {
		rule = "DEFAULT:" + strings.TrimPrefix(rule[7:], ":")
	}
	var selected []sslCipherInfo
	deleted := make(map[uint16]bool)
	add := func(c sslCipherInfo, end bool) {
		if c.protocol == "TLSv1.3" || deleted[c.id] {
			return
		}
		for i, old := range selected {
			if old.id == c.id {
				if end {
					selected = append(selected[:i], selected[i+1:]...)
					selected = append(selected, c)
				}
				return
			}
		}
		selected = append(selected, c)
	}
	remove := func(c sslCipherInfo, permanent bool) {
		for i, old := range selected {
			if old.id == c.id {
				selected = append(selected[:i], selected[i+1:]...)
				break
			}
		}
		if permanent {
			deleted[c.id] = true
		}
	}
	for _, raw := range strings.FieldsFunc(rule, func(r rune) bool { return r == ':' || r == ',' || r == ' ' }) {
		if raw == "" {
			continue
		}
		if strings.HasPrefix(raw, "@SECLEVEL=") {
			continue
		}
		op := byte(0)
		token := raw
		if strings.HasPrefix(raw, "!") || strings.HasPrefix(raw, "-") || strings.HasPrefix(raw, "+") {
			op = raw[0]
			token = raw[1:]
		}
		for _, expanded := range sslExpandCipherToken(token) {
			expop := op
			exptok := expanded
			if op == 0 && (strings.HasPrefix(expanded, "!") || strings.HasPrefix(expanded, "-")) {
				expop = expanded[0]
				exptok = expanded[1:]
			}
			for _, c := range sslCipherSelectionOrder() {
				if !sslCipherMatchesAll(c, exptok) {
					continue
				}
				switch expop {
				case '!':
					remove(c, true)
				case '-':
					remove(c, false)
				case '+':
					add(c, true)
				default:
					add(c, false)
				}
			}
		}
	}
	out := selected[:0]
	for _, c := range selected {
		if c.goName != "" {
			out = append(out, c)
		}
	}
	return out
}

func sslCipherDescription(c sslCipherInfo) string {
	kx := strings.TrimPrefix(c.kea, "kx-")
	au := strings.TrimPrefix(c.auth, "auth-")
	switch kx {
	case "ecdhe":
		kx = "ECDH"
	case "rsa":
		kx = "RSA"
	}
	switch au {
	case "ecdsa":
		au = "ECDSA"
	case "rsa":
		au = "RSA"
	}
	enc := ""
	mac := "AEAD"
	if c.aead {
		switch c.symmetric {
		case "aes-128-gcm":
			enc = "AESGCM(128)"
		case "aes-256-gcm":
			enc = "AESGCM(256)"
		case "chacha20-poly1305":
			enc = "CHACHA20/POLY1305(256)"
		}
	} else {
		enc = fmt.Sprintf("AES(%d)", c.bits)
		mac = strings.ToUpper(c.digest)
	}
	if c.protocol == "TLSv1.3" {
		kx, au = "any", "any"
	}
	return fmt.Sprintf("%-30s %-7s Kx=%-9sAu=%-6sEnc=%-23sMac=%s", c.name, c.protocol, kx, au, enc, mac)
}

func sslCipherDict(ts *ThreadState, c sslCipherInfo) Value {
	d := PyDict_New()
	set := func(k string, v Value) { PyDict_SetItemString(ts, d, k, v) }
	set("id", MakeInt(int64(0x3000000|int(c.id))))
	set("name", PyUnicode_FromString(c.name))
	set("protocol", PyUnicode_FromString(c.protocol))
	set("description", PyUnicode_FromString(sslCipherDescription(c)))
	set("strength_bits", MakeInt(int64(c.bits)))
	set("alg_bits", MakeInt(int64(c.bits)))
	set("aead", PyBool_FromLong(c.aead))
	set("symmetric", PyUnicode_FromString(c.symmetric))
	if c.digest == "" || c.aead {
		set("digest", Py_None)
	} else {
		set("digest", PyUnicode_FromString(c.digest))
	}
	set("kea", PyUnicode_FromString(c.kea))
	set("auth", PyUnicode_FromString(c.auth))
	return d
}

// sslCipherRuleSecLevel follows ssl_create_cipher_list and
// ssl_cipher_process_rulestr (ssl/ssl_ciph.c) through a cipher string for
// its "@SECLEVEL=n" commands, which set the security level of the context
// (c->sec_level) as they are met, whether or not the cipher string is
// accepted in the end. It returns the level and whether the rules parse.
// The other rules are matched by sslSelectCiphers; every alias of a
// multi-part rule ("A+B") is taken as known here.
func sslCipherRuleSecLevel(rule string, level int) (int, bool) {
	isSep := func(c byte) bool { return c == ':' || c == ' ' || c == ';' || c == ',' }
	at := func(l int) byte {
		if l < len(rule) {
			return rule[l]
		}
		return 0
	}
	process := func(r string) bool {
		retval := true
		l := 0
		// the C string ends at its first NUL
		if k := strings.IndexByte(r, 0); k >= 0 {
			r = r[:k]
		}
		rule = r
		for {
			ch := at(l)
			if ch == 0 {
				break /* done */
			}
			special := false
			switch ch {
			case '-', '+', '!':
				l++
			case '@':
				special = true
				l++
			}
			if isSep(ch) {
				l++
				continue
			}
			var buf string
			for {
				start := l
				ch = at(l)
				for ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch >= 'a' && ch <= 'z' || ch == '-' || ch == '_' || ch == '.' || ch == '=' {
					l++
					ch = at(l)
				}
				if l == start {
					/* SSL_R_INVALID_COMMAND */
					return false
				}
				buf = rule[start:l]
				if special {
					break
				}
				/* check for multi-part specification */
				if ch != '+' {
					break
				}
				l++
			}
			if special {
				if len(buf) == 10 && strings.HasPrefix(buf, "SECLEVEL=") {
					n := int(buf[9]) - '0'
					if n < 0 || n > 5 {
						retval = false
					} else {
						level = n
					}
				} else if !(len(buf) == 8 && buf == "STRENGTH") {
					retval = false
				}
				for at(l) != 0 && !isSep(at(l)) {
					l++
				}
			}
			if at(l) == 0 {
				break /* done */
			}
		}
		return retval
	}
	ruleP := rule
	ok := true
	if strings.HasPrefix(ruleP, "DEFAULT") {
		ruleP = ruleP[7:]
		if strings.HasPrefix(ruleP, ":") {
			ruleP = ruleP[1:]
		}
	}
	if ruleP != "" {
		ok = process(ruleP)
	}
	return level, ok
}

func sslContextSetCiphers(ts *ThreadState, self Value, rule string) Value {
	ctx := sslContextCast(self)
	ctx.mu.Lock()
	level, parsed := sslCipherRuleSecLevel(rule, ctx.securityLevel)
	ctx.securityLevel = level
	ctx.mu.Unlock()
	selected := sslSelectCiphers(rule)
	if !parsed || len(selected) == 0 {
		state := ssl_get_state(ts)
		PyErr_SetString(ts, sslErrorType(state, state.PySSLErrorObject), "No cipher can be selected.")
		return NULL
	}
	ctx.mu.Lock()
	ctx.cipherString = rule
	ctx.mu.Unlock()
	return Py_None
}

func sslContextGetCiphers(ts *ThreadState, self Value) Value {
	ctx := sslContextCast(self)
	ctx.mu.Lock()
	rule := ctx.cipherString
	ctx.mu.Unlock()
	selected := sslSelectCiphers(rule)
	out := make([]Value, 0, len(selected)+3)
	for _, c := range sslCipherCatalog[:3] {
		out = append(out, sslCipherDict(ts, c))
	}
	for _, c := range selected {
		out = append(out, sslCipherDict(ts, c))
	}
	lst := PyList_New(len(out))
	for i, v := range out {
		PyList_SET_ITEM(lst, i, v)
	}
	return lst.value()
}

func sslSelectedCipherIDs(ctx *PySSLContext) []uint16 {
	selected := sslSelectCiphers(ctx.cipherString)
	ids := make([]uint16, 0, len(selected))
	for _, c := range selected {
		if c.goName != "" {
			ids = append(ids, c.id)
		}
	}
	return ids
}
