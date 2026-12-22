//go:build !orochi_nossl

// Parts of this file are translated to Go, with changes, from these files of
// OpenSSL 3.6:
//   ssl/t1_lib.c
//     Copyright 1995-2026 The OpenSSL Project Authors. All Rights Reserved.
//   ssl/ssl_cert.c
//     Copyright 1995-2026 The OpenSSL Project Authors. All Rights Reserved.
//     Copyright (c) 2002, Oracle and/or its affiliates. All rights reserved
//   ssl/ssl_rsa.c
//     Copyright The OpenSSL Project Authors
// Licensed under the Apache License 2.0; its text is in section 3.9 of
// THIRD_PARTY_NOTICES.md.

// SSLContext certificate stores, private keys and cipher configuration.

package vm

import (
	"crypto"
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
	if errno, ok := sandboxErrno(err); ok {
		// orochi: a denial of the sandbox (sandbox.go).
		return errno
	}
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
	PyErr_SetFromErrnoWithFilename(ts, PyExc_OSError, sslGoErrno(err), filename)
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

// sslLoadPrivateKey reads the private key of keyData, decrypting it with
// password, as SSL_CTX_use_PrivateKey_file does: the first key of the
// PEM data, in the encodings crypto/tls's X509KeyPair takes.
func sslLoadPrivateKey(keyData []byte, password []byte) (crypto.Signer, error) {
	for _, b := range sslPEMBlocks(keyData) {
		switch b.Type {
		case "PRIVATE KEY", "RSA PRIVATE KEY", "EC PRIVATE KEY", "ENCRYPTED PRIVATE KEY":
			enc := b.Type == "ENCRYPTED PRIVATE KEY" || x509.IsEncryptedPEMBlock(b)
			if enc && len(password) == 0 {
				return nil, errors.New("PEM lib")
			}
			plain, _, err := sslDecryptEncryptedPrivateKey(b, password)
			if err != nil {
				return nil, errors.New("PEM lib")
			}
			block, _ := pem.Decode(plain)
			if block == nil {
				return nil, errors.New("PEM lib")
			}
			var key any
			if key, err = x509.ParsePKCS1PrivateKey(block.Bytes); err != nil {
				if key, err = x509.ParsePKCS8PrivateKey(block.Bytes); err != nil {
					if key, err = x509.ParseECPrivateKey(block.Bytes); err != nil {
						return nil, errors.New("PEM lib")
					}
				}
			}
			switch key := key.(type) {
			case *rsa.PrivateKey, *ecdsa.PrivateKey, ed25519.PrivateKey:
				return key.(crypto.Signer), nil
			}
			return nil, errors.New("PEM lib")
		}
	}
	return nil, errors.New("PEM lib")
}

// sslCertSlot is a CERT_PKEY of OpenSSL's CERT: the certificate chain and
// the private key of one key type (ssl_cert_lookup_by_pkey), either of
// which can be missing. A server offers the slots that have both.
type sslCertSlot struct {
	kind  string
	chain [][]byte
	leaf  *x509.Certificate
	key   crypto.Signer
}

// sslPublicKeyKind is the slot of a public key: one for RSA, one for all
// EC curves and one for Ed25519.
func sslPublicKeyKind(pub crypto.PublicKey) string {
	switch pub.(type) {
	case *rsa.PublicKey:
		return "rsa"
	case *ecdsa.PublicKey:
		return "ecdsa"
	case ed25519.PublicKey:
		return "ed25519"
	}
	return "unknown"
}

// sslKeyMatches is X509_check_private_key without its errors: whether key
// is the private key of the public key pub.
func sslKeyMatches(pub crypto.PublicKey, key crypto.Signer) bool {
	eq, ok := pub.(interface{ Equal(crypto.PublicKey) bool })
	return ok && eq.Equal(key.Public())
}

// slot returns the slot of kind, which it adds when the context has none.
func (ctx *PySSLContext) slot(kind string) *sslCertSlot {
	for _, sl := range ctx.certSlots {
		if sl.kind == kind {
			return sl
		}
	}
	sl := &sslCertSlot{kind: kind}
	ctx.certSlots = append(ctx.certSlots, sl)
	return sl
}

// syncCertificates makes the certificates that connections use those of
// the slots that have a chain and a key, the current one (c->key) last.
func (ctx *PySSLContext) syncCertificates(current *sslCertSlot) {
	ctx.certificates = nil
	var last []tls.Certificate
	for _, sl := range ctx.certSlots {
		if sl.chain == nil || sl.key == nil {
			continue
		}
		c := tls.Certificate{Certificate: sl.chain, PrivateKey: sl.key, Leaf: sl.leaf}
		if sl == current {
			last = append(last, c)
			continue
		}
		ctx.certificates = append(ctx.certificates, c)
	}
	ctx.certificates = append(ctx.certificates, last...)
	ctx.hasCertificate = len(ctx.certificates) != 0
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
	data, err := read_all(ts, f) // with the GIL released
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
		fillAndSetSSLError(ts, state, NULL, 108, "no start line", "PEM", "NO_START_LINE", -1, "", 5038)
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
	// orochi: sandboxReadFile releases the GIL, as C does around
	// SSL_CTX_use_certificate_chain_file and SSL_CTX_use_PrivateKey_file.
	certData, err := sandboxReadFile(ts, certpath)
	if err != nil {
		sslRaiseGoOSErrorFilename(ts, err, certpath)
		return NULL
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
		sslRaiseOSSLErr(ts, e, 4680)
		return NULL
	}
	keyData := certData
	if hasKeyfile {
		keyData, err = sandboxReadFile(ts, keypath)
		if err != nil {
			sslRaiseGoOSErrorFilename(ts, err, keypath)
			return NULL
		}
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
	state := ssl_get_state(ts)
	if len(certDERs) == 0 {
		fillAndSetSSLError(ts, state, NULL, 524297, "PEM lib", "SSL", "", -1, "", 4701)
		return NULL
	}
	leaf, err := x509.ParseCertificate(certDERs[0])
	if err != nil {
		fillAndSetSSLError(ts, state, NULL, 524297, "PEM lib", "SSL", "", -1, "", 4701)
		return NULL
	}
	key, err := sslLoadPrivateKey(keyData, passwordBytes)
	if err != nil {
		fillAndSetSSLError(ts, state, NULL, 524297, "PEM lib", "SSL", "", -1, "", 4701)
		return NULL
	}
	switch ctx.useCertificateAndKey(certDERs, leaf, key) {
	case "KEY_VALUES_MISMATCH":
		fillAndSetSSLError(ts, state, NULL, 116, "key values mismatch", "X509", "KEY_VALUES_MISMATCH", -1, "", 4701)
		return NULL
	case "NO_CERTIFICATE_ASSIGNED":
		fillAndSetSSLError(ts, state, NULL, 177, "no certificate assigned", "SSL", "NO_CERTIFICATE_ASSIGNED", -1, "", 4710)
		return NULL
	}
	return Py_None
}

// useCertificateAndKey sets a certificate chain and its private key as
// load_cert_chain does, and returns the reason of its failure, "" if none.
// SSL_CTX_use_certificate_chain_file puts the chain in the slot of its key
// type (ssl_set_cert), dropping the slot's private key when it does not
// match the new certificate. SSL_CTX_use_PrivateKey_file puts the key in
// the slot of its type (ssl_set_pkey), whose certificate, if any, must be
// the key's (X509_check_private_key), and makes that slot the current one;
// SSL_CTX_check_private_key then needs a certificate there. What a failing
// step leaves stays, as in OpenSSL.
func (ctx *PySSLContext) useCertificateAndKey(chain [][]byte, leaf *x509.Certificate, key crypto.Signer) string {
	ctx.mu.Lock()
	defer ctx.mu.Unlock()
	certSlot := ctx.slot(sslPublicKeyKind(leaf.PublicKey))
	certSlot.chain, certSlot.leaf = chain, leaf
	if certSlot.key != nil && !sslKeyMatches(leaf.PublicKey, certSlot.key) {
		certSlot.key = nil
	}
	keySlot := ctx.slot(sslPublicKeyKind(key.Public()))
	if keySlot.chain != nil && !sslKeyMatches(keySlot.leaf.PublicKey, key) {
		ctx.syncCertificates(certSlot)
		return "KEY_VALUES_MISMATCH"
	}
	keySlot.key = key
	ctx.syncCertificates(keySlot)
	if keySlot.chain == nil {
		return "NO_CERTIFICATE_ASSIGNED"
	}
	return ""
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
// left to sslContextLoadCertChain.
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
		fillAndSetSSLError(ts, state, NULL, 0, e.msg, "", "", -1, "", 4848)
		return -1
	}
	sslRaiseOSSLErr(ts, e.last, 4861)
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
		var err error
		sb := ts.interp.sandbox
		var cafile *sslBIO
		if hasCafile && (sb != nil || ts.cancel != nil) {
			// orochi: the reads of a file that is a FIFO or a device wait.
			// They have the thread state here.
			cafile, err = sslReadFile(ts, PyBytes_AS_STRING(cafileBytes))
		}
		_save := PyEval_SaveThread(ts) // PySSL_BEGIN_ALLOW_THREADS
		if hasCafile && err == nil {
			/* SSL_CTX_load_verify_file: X509_LOOKUP_load_file_ex */
			var inf []*sslX509Info
			if cafile == nil {
				cafile, err = sslOpenFile(PyBytes_AS_STRING(cafileBytes))
			}
			if err == nil {
				inf, err = sslReadX509Info(cafile)
			}
			st.mu.Lock()
			st.hasFile = true
			st.addX509InfoLocked(inf)
			st.mu.Unlock()
		}
		if err == nil && hasCapath {
			/* SSL_CTX_load_verify_dir: X509_LOOKUP_add_dir */
			// orochi: in a sandbox, each directory needs a Read entry
			// now, and its files are read in the sandbox later.
			if sb != nil {
				for _, d := range strings.Split(PyBytes_AS_STRING(capathBytes), string(sslListSeparator())) {
					if d == "" {
						continue
					}
					if e := sb.exists(d, true); e != nil {
						if _, denied := sandboxErrno(e); denied {
							err = e
							break
						}
					}
				}
			}
			if err == nil {
				st.mu.Lock()
				err = st.addDirLookupLocked(PyBytes_AS_STRING(capathBytes), sb)
				st.mu.Unlock()
			}
		}
		PyEval_RestoreThread(_save) // PySSL_END_ALLOW_THREADS
		if err != nil {
			if e, ok := err.(*sslOSSLErr); ok {
				sslRaiseOSSLErr(ts, e, 4982)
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
	_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
	st.setDefaultPaths()
	PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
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
	id        uint16
	name      string
	goName    string
	protocol  string
	bits      int
	aead      bool
	symmetric string
	digest    string
	kea       string
	auth      string
	// insecure marks the suites of tls.InsecureCipherSuites: crypto/tls
	// implements them, but not safely enough to enable (no forward
	// secrecy, or CBC with SHA-256 without the countermeasures to Lucky13
	// that OpenSSL has), so orochi never does, whatever the rule.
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

// sslSelectCiphers is the cipher list of a rule string, as OpenSSL builds
// it (sslCipherList), less the ciphers crypto/tls does not implement and
// those it implements insecurely (sslCipherInfo.insecure). TLS 1.3 suites
// are not in it.
func sslSelectCiphers(rule string) []sslCipherInfo {
	ids, _, ok := sslCipherList(rule, 0)
	if !ok {
		return nil
	}
	out := []sslCipherInfo{}
	for _, id := range ids {
		for _, c := range sslCipherCatalog[3:] {
			if c.id == id && c.goName != "" && !c.insecure {
				out = append(out, c)
				break
			}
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
	// SSL_CIPHER_description names the version with
	// ssl_protocol_to_string, which says "TLSv1" for TLS 1.0, where
	// SSL_CIPHER_get_version says "TLSv1.0".
	version := c.protocol
	if version == "TLSv1.0" {
		version = "TLSv1"
	}
	return fmt.Sprintf("%-30s %-7s Kx=%-9sAu=%-6sEnc=%-23sMac=%s", c.name, version, kx, au, enc, mac)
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

// sslCipherRuleSecLevel follows ssl_create_cipher_list through a cipher
// string for its "@SECLEVEL=n" commands, which set the security level of
// the context (c->sec_level) as they are met, whether or not the cipher
// string is accepted in the end. It returns the level and whether the
// rules parse.
func sslCipherRuleSecLevel(rule string, level int) (int, bool) {
	_, level, ok := sslCipherList(rule, level)
	return level, ok
}

// sslContextSetCiphers is SSL_CTX_set_cipher_list. A rule string that
// parses replaces the cipher list even when it selects no TLS 1.2 cipher,
// which is still an error (SSL_R_NO_CIPHER_MATCH); one that does not
// parse leaves the list alone.
func sslContextSetCiphers(ts *ThreadState, self Value, rule string) Value {
	ctx := sslContextCast(self)
	ctx.mu.Lock()
	ids, level, parsed := sslCipherList(rule, ctx.securityLevel)
	ctx.securityLevel = level
	if parsed {
		ctx.cipherString = rule
	}
	ctx.mu.Unlock()
	if !parsed || len(ids) == 0 {
		state := ssl_get_state(ts)
		PyErr_SetString(ts, sslErrorType(state, state.PySSLErrorObject), "No cipher can be selected.")
		return NULL
	}
	return Py_None
}

func sslContextGetCiphers(ts *ThreadState, self Value) Value {
	ctx := sslContextCast(self)
	ctx.mu.Lock()
	rule := ctx.cipherString
	suites, suitesSet := ctx.ciphersuites, ctx.ciphersuitesSet
	ctx.mu.Unlock()
	selected := sslSelectCiphers(rule)
	out := make([]Value, 0, len(selected)+3)
	if !suitesSet {
		for _, c := range sslCipherCatalog[:3] {
			out = append(out, sslCipherDict(ts, c))
		}
	}
	for _, id := range suites {
		out = append(out, sslTLS13SuiteDict(ts, id))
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
