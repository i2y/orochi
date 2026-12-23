package cryptography

import (
	"bytes"
	"crypto"
	"crypto/aes"
	"crypto/cipher"
	"crypto/des"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"

	"github.com/i2y/orochi/internal/vm"
)

const (
	oidRSA    = "1.2.840.113549.1.1.1"
	oidRSAPSS = "1.2.840.113549.1.1.10"

	oidPBES2        = "1.2.840.113549.1.5.13"
	oidPBKDF2       = "1.2.840.113549.1.5.12"
	oidHMACSHA1     = "1.2.840.113549.2.7"
	oidHMACSHA256   = "1.2.840.113549.2.9"
	oidAES256CBC    = "2.16.840.1.101.3.4.1.42"
	oidPKCS12PBE    = "1.2.840.113549.1.12.1." // and a number
	oidPKCS5v1      = "1.2.840.113549.1.5."    // and a number
	pbkdf2Rounds    = 2048                     // OpenSSL's PKCS5_DEFAULT_ITER
	longestPassword = 1023
)

// otherKeys are the algorithms of keys that the original loads and this module
// does not.
var otherKeys = map[string]string{
	"1.2.840.10045.2.1":    "EC",
	"1.2.840.10040.4.1":    "DSA",
	"1.2.840.113549.1.3.1": "DH",
	"1.2.840.10046.2.1":    "DH",
	"1.3.101.110":          "X25519",
	"1.3.101.111":          "X448",
	"1.3.101.112":          "Ed25519",
	"1.3.101.113":          "Ed448",
}

func unsupportedKey(ts *TS, name string) Value {
	reason := "UNSUPPORTED_PUBLIC_KEY_ALGORITHM"
	if name == "EC" {
		reason = "UNSUPPORTED_ELLIPTIC_CURVE"
	}
	return unsupported(ts, name+" keys are not supported by this backend.", reason)
}

func malformedKey(ts *TS, err error) Value {
	return valueError(ts, "Could not deserialize key data. The data may be in an incorrect format, it may be encrypted with an "+
		"unsupported algorithm, or it may be an unsupported key type (e.g. EC curves with explicit parameters). "+
		"Details: ASN.1 parsing error: "+err.Error())
}

func badPEM(ts *TS, err error) Value {
	return valueError(ts, "Unable to load PEM file. See https://cryptography.io/en/latest/faq/#why-can-t-i-import-my-pem-file "+
		"for more details. "+err.Error())
}

/* ----- reading */

// readPKCS1 reads an RSAPrivateKey.
func readPKCS1(data []byte) (*privateNumbers, error) {
	d := &der{rest: data}
	s := d.sequence()
	if v := s.uint(); s.err == nil && v.Sign() != 0 {
		s.fail(errInvalidValue)
	}
	k := &privateNumbers{}
	for _, n := range []**big.Int{&k.public.n, &k.public.e, &k.d, &k.p, &k.q, &k.dmp1, &k.dmq1, &k.iqmp} {
		*n = s.uint()
	}
	if err := s.end(); err != nil {
		return nil, err
	}
	return k, d.end()
}

// algorithm reads an AlgorithmIdentifier and returns its parameters.
func (d *der) algorithm() (oid string, params *der) {
	s := d.sequence()
	oid = s.oid()
	d.err = s.err
	return oid, s
}

// checkRSAParams checks the parameters of an RSA key's algorithm: none or NULL,
// or for RSASSA-PSS any.
func checkRSAParams(oid string, params *der) error {
	if oid == oidRSAPSS {
		return params.err
	}
	params.null()
	return params.end()
}

// readPKCS8 reads a PrivateKeyInfo. other is the name of the algorithm of a
// key that is not RSA.
func readPKCS8(data []byte) (k *privateNumbers, other string, err error) {
	d := &der{rest: data}
	s := d.sequence()
	if v := s.uint(); s.err == nil && v.Sign() != 0 {
		s.fail(errInvalidValue)
	}
	oid, params := s.algorithm()
	key := s.element(tagOctetString)
	if s.peek(0xa0) {
		s.next() // the attributes
	}
	if err := s.end(); err != nil {
		return nil, "", err
	}
	if err := d.end(); err != nil {
		return nil, "", err
	}
	if name := otherKeys[oid]; name != "" {
		return nil, name, nil
	}
	if oid != oidRSA && oid != oidRSAPSS {
		return nil, "", errInvalidValue
	}
	if err := checkRSAParams(oid, params); err != nil {
		return nil, "", err
	}
	k, err = readPKCS1(key)
	return k, "", err
}

// readPublicPKCS1 reads an RSAPublicKey.
func readPublicPKCS1(data []byte) (*publicKey, error) {
	d := &der{rest: data}
	s := d.sequence()
	k := &publicKey{s.uint(), s.uint()}
	if err := s.end(); err != nil {
		return nil, err
	}
	return k, d.end()
}

// loadSPKI loads a SubjectPublicKeyInfo. err is the error of a text that is
// none, for which no exception is set.
func loadSPKI(ts *TS, data []byte) (key Value, err error) {
	d := &der{rest: data}
	s := d.sequence()
	oid, params := s.algorithm()
	bits := s.element(tagBitString)
	if s.err == nil && len(bits) == 0 {
		s.fail(errInvalidValue)
	}
	if err := s.end(); err != nil {
		return vm.NULL, err
	}
	if err := d.end(); err != nil {
		return vm.NULL, err
	}
	if name := otherKeys[oid]; name != "" {
		return unsupportedKey(ts, name), nil
	}
	if oid != oidRSA && oid != oidRSAPSS {
		return valueError(ts, "Unknown key type: "+oid), nil
	}
	if err := checkRSAParams(oid, params); err != nil {
		return malformedKey(ts, err), nil
	}
	if bits[0] != 0 {
		return malformedKey(ts, errInvalidValue), nil
	}
	k, err := readPublicPKCS1(bits[1:])
	if err != nil {
		return malformedKey(ts, err), nil
	}
	return newPublicKey(ts, k), nil
}

/* ----- encrypted keys */

const (
	passwordMissing = "Password was not given but private key is encrypted"
	passwordUnused  = "Password was given but private key is not encrypted."
	passwordWrong   = "Incorrect password, could not decrypt key"
)

// pbkdf2Hashes are the hashes of the PRFs of PBKDF2, HMACs.
var pbkdf2Hashes = map[string]crypto.Hash{
	oidHMACSHA1:           crypto.SHA1,
	"1.2.840.113549.2.8":  crypto.SHA224,
	oidHMACSHA256:         crypto.SHA256,
	"1.2.840.113549.2.10": crypto.SHA384,
	"1.2.840.113549.2.11": crypto.SHA512,
}

type blockCipher struct {
	keySize int
	new     func(key []byte) (cipher.Block, error)
}

var pbes2Ciphers = map[string]blockCipher{
	"2.16.840.1.101.3.4.1.2":  {16, aes.NewCipher},
	"2.16.840.1.101.3.4.1.22": {24, aes.NewCipher},
	oidAES256CBC:              {32, aes.NewCipher},
	"1.2.840.113549.3.7":      {24, des.NewTripleDESCipher},
}

func unsupportedEncryption(ts *TS, oid string) []byte {
	unsupported(ts, "Keys encrypted with "+oid+" are not supported by this backend.", "UNSUPPORTED_SERIALIZATION")
	return nil
}

// decryptPKCS8 decrypts an EncryptedPrivateKeyInfo, or returns nil with an
// exception set. An empty password is none.
func decryptPKCS8(ts *TS, data, password []byte) []byte {
	d := &der{rest: data}
	s := d.sequence()
	oid, params := s.algorithm()
	encrypted := s.element(tagOctetString)
	if err := s.end(); err != nil {
		malformedKey(ts, err)
		return nil
	}
	if err := d.end(); err != nil {
		malformedKey(ts, err)
		return nil
	}
	if len(password) == 0 {
		typeError(ts, passwordMissing)
		return nil
	}
	if oid != oidPBES2 {
		if strings.HasPrefix(oid, oidPKCS12PBE) || strings.HasPrefix(oid, oidPKCS5v1) {
			return unsupportedEncryption(ts, oid)
		}
		valueError(ts, "Unknown key encryption algorithm: "+oid)
		return nil
	}

	p := params.sequence()
	kdf, kdfParams := p.algorithm()
	scheme, schemeParams := p.algorithm()
	iv := schemeParams.element(tagOctetString)
	for _, err := range []error{p.end(), params.end(), schemeParams.end()} {
		if err != nil {
			malformedKey(ts, err)
			return nil
		}
	}
	if kdf != oidPBKDF2 {
		return unsupportedEncryption(ts, kdf)
	}
	c, ok := pbes2Ciphers[scheme]
	if !ok {
		return unsupportedEncryption(ts, scheme)
	}
	k := kdfParams.sequence()
	salt := k.element(tagOctetString)
	rounds := k.small()
	size := c.keySize
	if k.peek(tagInteger) {
		size = k.small()
	}
	prf := oidHMACSHA1
	if k.peek(tagSequence) {
		var prfParams *der
		prf, prfParams = k.algorithm()
		prfParams.null()
		if err := prfParams.end(); err != nil {
			k.fail(err)
		}
	}
	if err := k.end(); err == nil && (rounds < 1 || size != c.keySize) {
		k.fail(errInvalidValue)
	}
	if err := errors.Join(k.err, kdfParams.end()); err != nil {
		malformedKey(ts, errInvalidValue)
		return nil
	}
	hash, ok := pbkdf2Hashes[prf]
	if !ok {
		return unsupportedEncryption(ts, prf)
	}
	key, ok := vm.PBKDF2(ts, hash.New, password, salt, rounds, size)
	if !ok {
		return nil
	}
	block, err := c.new(key)
	if err != nil || len(iv) != block.BlockSize() {
		malformedKey(ts, errInvalidValue)
		return nil
	}
	plain, ok := decryptCBC(block, iv, encrypted)
	if !ok {
		valueError(ts, passwordWrong)
		return nil
	}
	return plain
}

// decryptCBC decrypts and takes the PKCS #7 padding off.
func decryptCBC(block cipher.Block, iv, encrypted []byte) ([]byte, bool) {
	size := block.BlockSize()
	if len(encrypted) == 0 || len(encrypted)%size != 0 {
		return nil, false
	}
	plain := make([]byte, len(encrypted))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(plain, encrypted)
	n := int(plain[len(plain)-1])
	if n == 0 || n > size {
		return nil, false
	}
	for _, c := range plain[len(plain)-n:] {
		if int(c) != n {
			return nil, false
		}
	}
	return plain[:len(plain)-n], true
}

// encryptPKCS8 encrypts a PrivateKeyInfo as OpenSSL does by default: PBES2
// with PBKDF2, HMAC-SHA256 and AES-256-CBC. It returns nil with an exception
// set on failure.
func encryptPKCS8(ts *TS, plain, password []byte) []byte {
	random := make([]byte, 32)
	rand.Read(random)
	salt, iv := random[:16], random[16:]
	key, ok := vm.PBKDF2(ts, crypto.SHA256.New, password, salt, pbkdf2Rounds, 32)
	if !ok {
		return nil
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		valueError(ts, err.Error())
		return nil
	}
	n := aes.BlockSize - len(plain)%aes.BlockSize
	padded := append(slices.Clone(plain), bytes.Repeat([]byte{byte(n)}, n)...)
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(padded, padded)
	return element(tagSequence,
		element(tagSequence, oidElement(oidPBES2), element(tagSequence,
			element(tagSequence, oidElement(oidPBKDF2), element(tagSequence,
				element(tagOctetString, salt), smallInteger(pbkdf2Rounds),
				element(tagSequence, oidElement(oidHMACSHA256), null))),
			element(tagSequence, oidElement(oidAES256CBC), element(tagOctetString, iv)))),
		element(tagOctetString, padded))
}

// decryptPEM decrypts the block of a key in OpenSSL's traditional format, or
// returns nil with an exception set. The block has a header Proc-Type.
func decryptPEM(ts *TS, b *pemBlock, password []byte) []byte {
	fail := func(text string) []byte {
		valueError(ts, text)
		return nil
	}
	if v, _ := b.header("Proc-Type"); v != "4,ENCRYPTED" {
		return fail("Proc-Type PEM header is not valid, key could not be decrypted.")
	}
	info, ok := b.header("DEK-Info")
	if !ok {
		return fail("Encrypted PEM doesn't have a DEK-Info header.")
	}
	if len(password) == 0 {
		typeError(ts, passwordMissing)
		return nil
	}
	name, ivText, ok := strings.Cut(info, ",")
	if !ok {
		return fail("Encrypted PEM's DEK-Info header is not valid.")
	}
	iv, err := hex.DecodeString(ivText)
	size := aes.BlockSize
	switch name {
	case "AES-128-CBC", "AES-256-CBC":
	case "DES-EDE3-CBC":
		size = des.BlockSize
	default:
		return fail("Key encrypted with unknown cipher.")
	}
	if err != nil {
		return fail("DEK-Info IV is not valid hex")
	}
	if len(iv) < 8 {
		return fail("DEK-Info IV must be at least 8 bytes")
	}
	if len(iv) != size {
		return fail(passwordWrong)
	}
	plain, err := x509.DecryptPEMBlock(&pem.Block{Type: b.tag, Headers: map[string]string{"DEK-Info": info}, Bytes: b.data}, password)
	if err != nil {
		return fail(passwordWrong)
	}
	return plain
}

/* ----- the functions of openssl.keys */

// passwordArg returns the password; given is false for None.
func passwordArg(ts *TS, v Value) (password []byte, given, ok bool) {
	if isNone(v) {
		return nil, false, true
	}
	password, ok = bufferArg(ts, v, "password")
	return password, true, ok
}

func loadDERPrivate(ts *TS, args []Value) Value {
	data, ok := bufferArg(ts, args[0], "data")
	if !ok {
		return vm.NULL
	}
	password, given, ok := passwordArg(ts, args[1])
	if !ok {
		return vm.NULL
	}
	k, other, err := readPKCS8(data)
	if err != nil {
		if k, err = readPKCS1(data); err == nil {
			other = ""
		}
	}
	encrypted := err != nil
	if encrypted {
		plain := decryptPKCS8(ts, data, password)
		if plain == nil {
			return vm.NULL
		}
		if k, other, err = readPKCS8(plain); err != nil {
			return malformedKey(ts, err)
		}
	}
	return finishPrivate(ts, k, other, given && !encrypted)
}

func finishPrivate(ts *TS, k *privateNumbers, other string, unusedPassword bool) Value {
	if unusedPassword {
		typeError(ts, passwordUnused)
		return vm.NULL
	}
	if other != "" {
		return unsupportedKey(ts, other)
	}
	key := k.key(ts, invalidKey)
	if key == nil {
		return vm.NULL
	}
	return newPrivateKey(ts, key)
}

func loadPEMPrivate(ts *TS, args []Value) Value {
	data, ok := bufferArg(ts, args[0], "data")
	if !ok {
		return vm.NULL
	}
	password, given, ok := passwordArg(ts, args[1])
	if !ok {
		return vm.NULL
	}
	b, err := findPEM(data, func(tag string) bool {
		switch tag {
		case "PRIVATE KEY", "ENCRYPTED PRIVATE KEY", "RSA PRIVATE KEY", "EC PRIVATE KEY", "DSA PRIVATE KEY":
			return true
		}
		return false
	})
	if err != nil {
		return badPEM(ts, err)
	}
	if b == nil {
		return valueError(ts, "Valid PEM but no BEGIN/END delimiters for a private key found. Are you sure this is a private key?")
	}
	encrypted := true
	plain := b.data
	if b.tag == "ENCRYPTED PRIVATE KEY" {
		plain = decryptPKCS8(ts, plain, password)
	} else if _, encrypted = b.header("Proc-Type"); encrypted {
		plain = decryptPEM(ts, b, password)
	}
	if plain == nil {
		return vm.NULL
	}
	var k *privateNumbers
	other := ""
	switch b.tag {
	case "RSA PRIVATE KEY":
		k, err = readPKCS1(plain)
	case "EC PRIVATE KEY":
		other = "EC"
	case "DSA PRIVATE KEY":
		other = "DSA"
	default:
		k, other, err = readPKCS8(plain)
	}
	if err != nil {
		return malformedKey(ts, err)
	}
	return finishPrivate(ts, k, other, given && !encrypted)
}

func loadDERPublic(ts *TS, args []Value) Value {
	data, ok := bufferArg(ts, args[0], "data")
	if !ok {
		return vm.NULL
	}
	key, err := loadSPKI(ts, data)
	if err == nil {
		return key
	}
	// It is not a SubjectPublicKeyInfo: it may be an RSAPublicKey.
	k, err2 := readPublicPKCS1(data)
	if err2 != nil {
		return malformedKey(ts, err)
	}
	return newPublicKey(ts, k)
}

func loadPEMPublic(ts *TS, args []Value) Value {
	data, ok := bufferArg(ts, args[0], "data")
	if !ok {
		return vm.NULL
	}
	b, err := findPEM(data, func(tag string) bool { return tag == "PUBLIC KEY" || tag == "RSA PUBLIC KEY" })
	if err != nil {
		return badPEM(ts, err)
	}
	if b == nil {
		return valueError(ts, "Valid PEM but no BEGIN PUBLIC KEY/END PUBLIC KEY delimiters. Are you sure this is a public key?")
	}
	if b.tag == "RSA PUBLIC KEY" {
		// Some programs write a SubjectPublicKeyInfo under this name.
		if k, err := readPublicPKCS1(b.data); err == nil {
			return newPublicKey(ts, k)
		}
	}
	key, err := loadSPKI(ts, b.data)
	if err != nil {
		return malformedKey(ts, err)
	}
	return key
}

func init() {
	private := func(name string, f func(ts *TS, args []Value) Value) {
		s := sig(name, "(data, password, backend=None, *, unsafe_skip_rsa_key_validation=False)", 2,
			"data", "password", "backend", "unsafe_skip_rsa_key_validation")
		s.keywordOnly = 3
		addFunction("openssl.keys", s, f)
	}
	private("load_der_private_key", loadDERPrivate)
	private("load_pem_private_key", loadPEMPrivate)
	addFunction("openssl.keys", sig("load_der_public_key", "(data, backend=None)", 1, "data", "backend"), loadDERPublic)
	addFunction("openssl.keys", sig("load_pem_public_key", "(data, backend=None)", 1, "data", "backend"), loadPEMPublic)
}

/* ----- writing */

func writePKCS1(k *rsa.PrivateKey) []byte {
	return element(tagSequence, smallInteger(0), integer(k.N), smallInteger(int64(k.E)), integer(k.D), integer(k.Primes[0]),
		integer(k.Primes[1]), integer(k.Precomputed.Dp), integer(k.Precomputed.Dq), integer(k.Precomputed.Qinv))
}

func rsaAlgorithm() []byte { return element(tagSequence, oidElement(oidRSA), null) }

func writePKCS8(k *rsa.PrivateKey) []byte {
	return element(tagSequence, smallInteger(0), rsaAlgorithm(), element(tagOctetString, writePKCS1(k)))
}

func writePublicPKCS1(k *publicKey) []byte { return element(tagSequence, integer(k.n), integer(k.e)) }

func writeSPKI(k *publicKey) []byte {
	return element(tagSequence, rsaAlgorithm(), element(tagBitString, []byte{0}, writePublicPKCS1(k)))
}

const serializationModule = "hazmat.primitives._serialization"

// enumName returns the name of v, a member of the enum of the package's
// serialization module, or "" with TypeError set.
func enumName(ts *TS, v Value, param, enum string) string {
	is, ok := isInstance(ts, v, serializationModule, enum)
	if !ok {
		return ""
	}
	if !is {
		typeError(ts, "%s must be an item from the %s enum", param, enum)
		return ""
	}
	name, _ := textAttr(ts, v, "name")
	return name
}

// encryptionPassword returns the password of the encryption, empty for none.
func encryptionPassword(ts *TS, encryption Value, format string) (password []byte, ok bool) {
	is := func(class string) bool {
		var yes bool
		if ok {
			yes, ok = isInstance(ts, encryption, serializationModule, class)
		}
		return yes
	}
	ok = true
	if !is("KeySerializationEncryption") {
		if ok {
			typeError(ts, "Encryption algorithm must be a KeySerializationEncryption instance")
		}
		return nil, false
	}
	if is("NoEncryption") {
		return nil, true
	}
	usable := is("BestAvailableEncryption")
	if !usable && is("_KeySerializationEncryption") {
		of := vm.PyObject_GetAttrString(ts, encryption, "_format")
		if of.IsNULL() {
			return nil, false
		}
		name := enumName(ts, of, "format", "PrivateFormat")
		if name == "" {
			return nil, false
		}
		usable = name == format && format == "OpenSSH"
	}
	if !ok {
		return nil, false
	}
	if !usable {
		valueError(ts, "Unsupported encryption type")
		return nil, false
	}
	v := vm.PyObject_GetAttrString(ts, encryption, "password")
	if v.IsNULL() {
		return nil, false
	}
	if password, ok = bytesArg(ts, v, "password"); !ok {
		return nil, false
	}
	if len(password) > longestPassword {
		valueError(ts, fmt.Sprintf("Passwords longer than %d bytes are not supported by this backend", longestPassword))
		return nil, false
	}
	return password, true
}

func privateBytes(ts *TS, self Value, args []Value) Value {
	encoding := enumName(ts, args[0], "encoding", "Encoding")
	if encoding == "" {
		return vm.NULL
	}
	format := enumName(ts, args[1], "format", "PrivateFormat")
	if format == "" {
		return vm.NULL
	}
	password, ok := encryptionPassword(ts, args[2], format)
	if !ok {
		return vm.NULL
	}
	key := vm.ObjectOf[rsaPrivateObject](self).key
	inPEM := encoding == "PEM"
	switch format {
	case "PKCS8":
		if !inPEM && encoding != "DER" {
			return valueError(ts, "Unsupported encoding for PKCS8")
		}
		tag, out := "PRIVATE KEY", writePKCS8(key)
		if len(password) != 0 {
			tag = "ENCRYPTED PRIVATE KEY"
			if out = encryptPKCS8(ts, out, password); out == nil {
				return vm.NULL
			}
		}
		if inPEM {
			out = writePEM(tag, "", out)
		}
		return newBytes(out)
	case "TraditionalOpenSSL":
		const tag = "RSA PRIVATE KEY"
		out := writePKCS1(key)
		switch {
		case !inPEM && encoding != "DER":
			return valueError(ts, "format is invalid with this key")
		case len(password) == 0 && inPEM:
			return newBytes(writePEM(tag, "", out))
		case len(password) == 0:
			return newBytes(out)
		case !inPEM:
			return valueError(ts, "Encryption is not supported for DER encoded traditional OpenSSL keys")
		}
		b, err := x509.EncryptPEMBlock(rand.Reader, tag, out, password, x509.PEMCipherAES256)
		if err != nil {
			return valueError(ts, err.Error())
		}
		name, iv, _ := strings.Cut(b.Headers["DEK-Info"], ",")
		headers := "Proc-Type: 4,ENCRYPTED\nDEK-Info: " + name + "," + strings.ToUpper(iv) + "\n\n"
		return newBytes(writePEM(tag, headers, b.Bytes))
	case "OpenSSH":
		if !inPEM {
			return valueError(ts, "OpenSSH private key format can only be used with PEM encoding")
		}
		return callSSH(ts, "_serialize_ssh_private_key", self, newBytes(password), args[2])
	}
	return valueError(ts, "format is invalid with this key")
}

// callSSH calls a function of the package's module ssh, which writes OpenSSH's
// formats in Python.
func callSSH(ts *TS, name string, args ...Value) Value {
	f := attrOf(ts, "hazmat.primitives.serialization.ssh", name)
	if f.IsNULL() {
		return vm.NULL
	}
	return vm.PyObject_CallFunctionObjArgs(ts, f, args...)
}

func publicBytes(ts *TS, self Value, args []Value) Value {
	encoding := enumName(ts, args[0], "encoding", "Encoding")
	if encoding == "" {
		return vm.NULL
	}
	format := enumName(ts, args[1], "format", "PublicFormat")
	if format == "" {
		return vm.NULL
	}
	key := vm.ObjectOf[rsaPublicObject](self).key
	var tag string
	var out []byte
	switch format {
	case "SubjectPublicKeyInfo":
		tag, out = "PUBLIC KEY", writeSPKI(key)
	case "PKCS1":
		tag, out = "RSA PUBLIC KEY", writePublicPKCS1(key)
	case "OpenSSH":
		if encoding != "OpenSSH" {
			return valueError(ts, "OpenSSH format must be used with OpenSSH encoding")
		}
		return callSSH(ts, "serialize_ssh_public_key", self)
	default:
		return valueError(ts, "format is invalid with this key")
	}
	switch encoding {
	case "PEM":
		return newBytes(writePEM(tag, "", out))
	case "DER":
		return newBytes(out)
	}
	return valueError(ts, format+" works only with PEM or DER encoding")
}
