package cryptography

import (
	"bytes"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/binary"
	"math"
	"math/big"

	"github.com/i2y/orochi/internal/vm"
)

/* ----- the keys */

// publicKey is a public key with any numbers that the original takes. crypto/rsa
// takes fewer: usable says which.
type publicKey struct{ n, e *big.Int }

func (k *publicKey) size() int { return (k.n.BitLen() + 7) / 8 }

// The bounds of crypto/rsa.
const (
	minKeyBits      = 1024
	maxExponentBits = 31
	// maxKeyBits is OpenSSL's bound: a longer key only takes time.
	maxKeyBits = 16384
)

// usable returns the key for crypto/rsa, or nil with UnsupportedAlgorithm set.
func (k *publicKey) usable(ts *TS) *rsa.PublicKey {
	switch {
	case k.n.BitLen() < minKeyBits:
		unsupported(ts, "RSA keys of less than 1024 bits are not supported by this backend.", "UNSUPPORTED_PUBLIC_KEY_ALGORITHM")
	case k.n.BitLen() > maxKeyBits:
		unsupported(ts, "RSA keys of more than 16384 bits are not supported by this backend.", "UNSUPPORTED_PUBLIC_KEY_ALGORITHM")
	case k.e.BitLen() > maxExponentBits:
		unsupported(ts, "RSA keys with a public exponent of more than 31 bits are not supported by this backend.", "UNSUPPORTED_PUBLIC_KEY_ALGORITHM")
	case k.e.Bit(0) == 0 || k.e.Cmp(big.NewInt(3)) < 0:
		unsupported(ts, "RSA keys with this public exponent are not supported by this backend.", "UNSUPPORTED_PUBLIC_KEY_ALGORITHM")
	default:
		return &rsa.PublicKey{N: k.n, E: int(k.e.Int64())}
	}
	return nil
}

type rsaPublicObject struct {
	vm.Object
	key *publicKey
}

type rsaPrivateObject struct {
	vm.Object
	key *rsa.PrivateKey // validated, with its precomputed values
}

func (o *rsaPrivateObject) public() *publicKey {
	return &publicKey{o.key.N, big.NewInt(int64(o.key.E))}
}

func newPublicKey(ts *TS, key *publicKey) Value {
	v, o := newObject[rsaPublicObject](ts, classRSAPublicKey)
	if o != nil {
		o.key = key
	}
	return v
}

func newPrivateKey(ts *TS, key *rsa.PrivateKey) Value {
	v, o := newObject[rsaPrivateObject](ts, classRSAPrivateKey)
	if o != nil {
		o.key = key
	}
	return v
}

const invalidKey = "Invalid private key"

// privateNumbers are the numbers of a private key.
type privateNumbers struct {
	p, q, d, dmp1, dmq1, iqmp *big.Int
	public                    publicKey
}

// key returns the key for crypto/rsa, which checks that the numbers belong
// together, or nil with an exception set. product is the text of the error when
// p*q is not the modulus.
func (n *privateNumbers) key(ts *TS, product string) *rsa.PrivateKey {
	if n.public.e.BitLen() > maxExponentBits {
		unsupported(ts, "RSA keys with a public exponent of more than 31 bits are not supported by this backend.", "UNSUPPORTED_PUBLIC_KEY_ALGORITHM")
		return nil
	}
	if n.public.n.BitLen() > maxKeyBits {
		unsupported(ts, "RSA keys of more than 16384 bits are not supported by this backend.", "UNSUPPORTED_PUBLIC_KEY_ALGORITHM")
		return nil
	}
	key := &rsa.PrivateKey{
		PublicKey:   rsa.PublicKey{N: n.public.n, E: int(n.public.e.Int64())},
		D:           n.d,
		Primes:      []*big.Int{n.p, n.q},
		Precomputed: rsa.PrecomputedValues{Dp: n.dmp1, Dq: n.dmq1, Qinv: n.iqmp},
	}
	key.Precompute()
	if err := key.Validate(); err != nil {
		text := invalidKey
		one := big.NewInt(1)
		if err.Error() == "crypto/rsa: p * q != n" || n.p.Cmp(one) <= 0 || n.q.Cmp(one) <= 0 {
			text = product
		}
		valueError(ts, text)
		return nil
	}
	return key
}

func generateRSA(ts *TS, args []Value) Value {
	e, ok := indexArg(ts, args[0], "public_exponent", math.MaxUint32)
	if !ok {
		return vm.NULL
	}
	bits, ok := indexArg(ts, args[1], "key_size", math.MaxUint32)
	if !ok {
		return vm.NULL
	}
	if e != 65537 {
		return unsupported(ts, "This backend makes RSA keys with the public exponent 65537 only.", "UNSUPPORTED_PUBLIC_KEY_ALGORITHM")
	}
	if bits < minKeyBits || bits > maxKeyBits {
		return unsupported(ts, "This backend makes RSA keys of 1024 to 16384 bits only.", "UNSUPPORTED_PUBLIC_KEY_ALGORITHM")
	}
	type result struct {
		key *rsa.PrivateKey
		err error
	}
	made := make(chan result, 1)
	if !vm.RunInterruptible(ts, func() {
		key, err := rsa.GenerateKey(rand.Reader, bits)
		made <- result{key, err}
	}) {
		return vm.NULL
	}
	r := <-made
	if r.err != nil {
		return valueError(ts, "The key could not be made.")
	}
	return newPrivateKey(ts, r.key)
}

/* ----- paddings */

const (
	paddingModule = "hazmat.primitives.asymmetric.padding"
	hashesModule  = "hazmat.primitives.hashes"
)

// paddingOf returns the name of the padding's class, or "" with an exception
// set when it is no padding. Other paddings than the three have their own name.
func paddingOf(ts *TS, padding Value) (kind, name string) {
	is, ok := isInstance(ts, padding, "hazmat.primitives._asymmetric", "AsymmetricPadding")
	if !ok {
		return "", ""
	}
	if !is {
		typeError(ts, "Padding must be an instance of AsymmetricPadding.")
		return "", ""
	}
	if name, ok = textAttr(ts, padding, "name"); !ok {
		return "", ""
	}
	for _, kind := range []string{"PKCS1v15", "PSS", "OAEP"} {
		if is, ok := isInstance(ts, padding, paddingModule, kind); !ok {
			return "", ""
		} else if is {
			return kind, name
		}
	}
	return "other", name
}

// mgf1Hash returns the algorithm object of the MGF1 of the padding.
func mgf1Hash(ts *TS, padding Value) Value {
	mgf := vm.PyObject_GetAttrString(ts, padding, "_mgf")
	if mgf.IsNULL() {
		return vm.NULL
	}
	is, ok := isInstance(ts, mgf, paddingModule, "MGF1")
	if !ok {
		return vm.NULL
	}
	if !is {
		return unsupported(ts, "Only MGF1 is supported.", "UNSUPPORTED_MGF")
	}
	return vm.PyObject_GetAttrString(ts, mgf, "_algorithm")
}

func oaepHash(id crypto.Hash) bool {
	switch id {
	case crypto.SHA1, crypto.SHA224, crypto.SHA256, crypto.SHA384, crypto.SHA512:
		return true
	}
	return false
}

// oaepOptions returns the parameters of an OAEP padding, or nil with an
// exception set.
func oaepOptions(ts *TS, padding Value) *rsa.OAEPOptions {
	mgfAlgorithm := mgf1Hash(ts, padding)
	if mgfAlgorithm.IsNULL() {
		return nil
	}
	algorithm := vm.PyObject_GetAttrString(ts, padding, "_algorithm")
	if algorithm.IsNULL() {
		return nil
	}
	label := vm.PyObject_GetAttrString(ts, padding, "_label")
	if label.IsNULL() {
		return nil
	}
	mgf, _ := digestOf(ts, mgfAlgorithm)
	if mgf == nil {
		// A hash that the module does not have is one that OAEP does not take.
		if !clearUnsupported(ts) {
			return nil
		}
		mgf = &digest{}
	}
	main, _ := digestOf(ts, algorithm)
	if main == nil {
		if !clearUnsupported(ts) {
			return nil
		}
		main = &digest{}
	}
	if !oaepHash(mgf.id) || !oaepHash(main.id) {
		unsupported(ts, "This combination of padding and hash algorithm is not supported", "UNSUPPORTED_PADDING")
		return nil
	}
	o := &rsa.OAEPOptions{Hash: main.id, MGFHash: mgf.id}
	if !isNone(label) {
		if !vm.PyBytes_Check(label) && !vm.PyByteArray_Check(label) {
			typeError(ts, "'%s' object cannot be converted to '`bytes` or `bytearray`'", typeName(label))
			return nil
		}
		var ok bool
		if o.Label, ok = bufferArg(ts, label, "label"); !ok {
			return nil
		}
	}
	return o
}

// clearUnsupported clears UnsupportedAlgorithm. It returns false when another
// exception is set.
func clearUnsupported(ts *TS) bool {
	exc := vm.PyErr_GetRaisedException(ts)
	is, ok := isInstance(ts, exc, "exceptions", "UnsupportedAlgorithm")
	if ok && !is {
		vm.PyErr_SetRaisedException(ts, exc)
	}
	return ok && is
}

/* ----- encryption */

func rsaEncrypt(ts *TS, self Value, args []Value) Value {
	plain, ok := bytesArg(ts, args[0], "plaintext")
	if !ok {
		return vm.NULL
	}
	kind, name := paddingOf(ts, args[1])
	var oaep *rsa.OAEPOptions
	switch kind {
	case "":
		return vm.NULL
	case "PKCS1v15":
	case "OAEP":
		if oaep = oaepOptions(ts, args[1]); oaep == nil {
			return vm.NULL
		}
	default:
		return unsupported(ts, name+" is not supported by this backend.", "UNSUPPORTED_PADDING")
	}
	key := vm.ObjectOf[rsaPublicObject](self).key.usable(ts)
	if key == nil {
		return vm.NULL
	}
	var out []byte
	var err error
	if oaep != nil {
		out, err = rsa.EncryptOAEPWithOptions(rand.Reader, key, plain, oaep)
	} else {
		out, err = rsa.EncryptPKCS1v15(rand.Reader, key, plain)
	}
	if err != nil {
		return valueError(ts, "Encryption failed")
	}
	return newBytes(out)
}

// decryptionFailed is the only error of a ciphertext of the right length.
const decryptionFailed = "Decryption failed"

func rsaDecrypt(ts *TS, self Value, args []Value) Value {
	ciphertext, ok := bytesArg(ts, args[0], "ciphertext")
	if !ok {
		return vm.NULL
	}
	kind, name := paddingOf(ts, args[1])
	o := vm.ObjectOf[rsaPrivateObject](self)
	switch kind {
	case "":
		return vm.NULL
	case "PKCS1v15":
		if !checkDecrypt(ts, o, ciphertext) {
			return vm.NULL
		}
		out, ok := decryptPKCS1v15(o.key, ciphertext)
		if !ok {
			return valueError(ts, decryptionFailed)
		}
		return newBytes(out)
	case "OAEP":
		opts := oaepOptions(ts, args[1])
		if opts == nil || !checkDecrypt(ts, o, ciphertext) {
			return vm.NULL
		}
		out, err := o.key.Decrypt(nil, ciphertext, opts)
		if err != nil {
			return valueError(ts, decryptionFailed)
		}
		return newBytes(out)
	}
	return unsupported(ts, name+" is not supported by this backend.", "UNSUPPORTED_PADDING")
}

func checkDecrypt(ts *TS, o *rsaPrivateObject, ciphertext []byte) bool {
	if o.public().usable(ts) == nil {
		return false
	}
	if len(ciphertext) != o.key.Size() {
		valueError(ts, "Ciphertext length must be equal to key size.")
		return false
	}
	return true
}

// decryptPKCS1v15 decrypts as OpenSSL 3.2 and later do: a ciphertext whose
// padding is wrong has a message too, which depends on the key and the
// ciphertext only, so that the caller cannot tell it from another (implicit
// rejection, draft-irtf-cfrg-rsa-guidance). It returns false only for a
// ciphertext that is not smaller than the modulus, which everyone can see.
func decryptPKCS1v15(key *rsa.PrivateKey, ciphertext []byte) ([]byte, bool) {
	if new(big.Int).SetBytes(ciphertext).Cmp(key.N) >= 0 {
		return nil, false
	}
	// The replacement is made for each ciphertext, so that the time does not
	// tell whether it is used.
	replacement := rejectionMessage(key, ciphertext)
	out, err := rsa.DecryptPKCS1v15(nil, key, ciphertext)
	if err != nil {
		out = replacement
	}
	return out, true
}

func rejectionMessage(key *rsa.PrivateKey, ciphertext []byte) []byte {
	k := key.Size()
	d := sha256.Sum256(key.D.FillBytes(make([]byte, k)))
	mac := hmac.New(sha256.New, d[:])
	mac.Write(ciphertext)
	derived := mac.Sum(nil)

	// The length is the last of 128 candidates that leaves room for the
	// padding.
	longest := k - 2 - 8
	mask := longest
	for shift := 1; shift < 16; shift <<= 1 {
		mask |= mask >> shift
	}
	candidates := rejectionPRF(derived, "length", 256)
	length := 0
	for i := 0; i < len(candidates); i += 2 {
		c := int(binary.BigEndian.Uint16(candidates[i:])) & mask
		// All ones when c is smaller than longest: no branch on c.
		less := (c - longest) >> 63
		length = length&^less | c&less
	}
	return rejectionPRF(derived, "message", k)[k-length:]
}

// rejectionPRF returns n bytes for the label.
func rejectionPRF(key []byte, label string, n int) []byte {
	out := make([]byte, 0, n+sha256.Size)
	for i := 0; len(out) < n; i++ {
		mac := hmac.New(sha256.New, key)
		mac.Write(binary.BigEndian.AppendUint16(nil, uint16(i)))
		mac.Write([]byte(label))
		mac.Write(binary.BigEndian.AppendUint16(nil, uint16(n*8)))
		out = mac.Sum(out)
	}
	return out[:n]
}

/* ----- signatures */

// message is what is signed: a digest and its hash.
type message struct {
	id     crypto.Hash
	digest []byte
}

// signedMessage hashes data with the algorithm, or takes data as the digest for
// a Prehashed. It returns nil with an exception set.
func signedMessage(ts *TS, data []byte, algorithm Value) *message {
	prehashed, ok := isInstance(ts, algorithm, "hazmat.primitives.asymmetric.utils", "Prehashed")
	if !ok {
		return nil
	}
	if prehashed {
		if algorithm = vm.PyObject_GetAttrString(ts, algorithm, "_algorithm"); algorithm.IsNULL() {
			return nil
		}
	}
	d, name := digestOf(ts, algorithm)
	if d == nil {
		return nil
	}
	if d.id == 0 {
		unsupported(ts, name+" is not supported by this backend for RSA signing.", "UNSUPPORTED_HASH")
		return nil
	}
	if prehashed {
		if len(data) != d.id.Size() {
			valueError(ts, "The provided data must be the same length as the hash algorithm's digest size.")
			return nil
		}
		return &message{d.id, data}
	}
	h := d.new()
	h.Write(data)
	return &message{d.id, h.Sum(nil)}
}

const (
	saltAuto   = -1
	saltMax    = -2
	saltDigest = -3
)

// pssSalt returns the salt length of a PSS padding for the hash id: a number
// or saltAuto, saltMax or saltDigest. ok is false with an exception set, also
// when crypto/rsa does not have the combination.
func pssSalt(ts *TS, padding Value, id crypto.Hash) (salt int, ok bool) {
	algorithm := mgf1Hash(ts, padding)
	if algorithm.IsNULL() {
		return 0, false
	}
	mgf, _ := digestOf(ts, algorithm)
	if mgf == nil {
		return 0, false
	}
	if mgf.id != id {
		unsupported(ts, "This backend supports PSS only with the message's hash as the hash of MGF1.", "UNSUPPORTED_MGF")
		return 0, false
	}
	v := vm.PyObject_GetAttrString(ts, padding, "_salt_length")
	if v.IsNULL() {
		return 0, false
	}
	for name, special := range map[string]int{"_Auto": saltAuto, "_MaxLength": saltMax, "_DigestLength": saltDigest} {
		if is, ok := isInstance(ts, v, paddingModule, name); !ok {
			return 0, false
		} else if is {
			return special, true
		}
	}
	n, ok := indexArg(ts, v, "", math.MaxInt32)
	if !ok {
		return 0, false
	}
	if n == 0 {
		// crypto/rsa reads 0 as "any length".
		unsupported(ts, "This backend does not support PSS with an empty salt.", "UNSUPPORTED_PADDING")
		return 0, false
	}
	return n, true
}

const tooLong = "Digest or salt length too long for key size. Use a larger key or shorter salt length if you are specifying a PSS salt"

func rsaSign(ts *TS, self Value, args []Value) Value {
	data, ok := bufferArg(ts, args[0], "data")
	if !ok {
		return vm.NULL
	}
	kind, name := paddingOf(ts, args[1])
	if kind == "" {
		return vm.NULL
	}
	m := signedMessage(ts, data, args[2])
	if m == nil {
		return vm.NULL
	}
	o := vm.ObjectOf[rsaPrivateObject](self)
	key := o.key
	var out []byte
	var err error
	switch kind {
	case "PKCS1v15":
		if o.public().usable(ts) == nil {
			return vm.NULL
		}
		out, err = rsa.SignPKCS1v15(nil, key, m.id, m.digest)
	case "PSS":
		salt, ok := pssSalt(ts, args[1], m.id)
		if !ok || o.public().usable(ts) == nil {
			return vm.NULL
		}
		most := (key.N.BitLen()-1+7)/8 - m.id.Size() - 2
		switch salt {
		case saltAuto:
			return valueError(ts, "PSS salt length can only be set to Auto when verifying")
		case saltMax:
			salt = most
		case saltDigest:
			salt = m.id.Size()
		}
		if salt > most {
			return valueError(ts, tooLong)
		}
		if salt == 0 {
			return unsupported(ts, "This backend does not support PSS with an empty salt.", "UNSUPPORTED_PADDING")
		}
		out, err = rsa.SignPSS(rand.Reader, key, m.id, m.digest, &rsa.PSSOptions{SaltLength: salt})
	default:
		return unsupported(ts, name+" is not supported by this backend.", "UNSUPPORTED_PADDING")
	}
	if err != nil {
		return valueError(ts, tooLong)
	}
	return newBytes(out)
}

func invalidSignature(ts *TS) Value { return raise(ts, "InvalidSignature") }

func rsaVerify(ts *TS, self Value, args []Value) Value {
	signature, ok := bufferArg(ts, args[0], "signature")
	if !ok {
		return vm.NULL
	}
	data, ok := bufferArg(ts, args[1], "data")
	if !ok {
		return vm.NULL
	}
	kind, name := paddingOf(ts, args[2])
	if kind == "" {
		return vm.NULL
	}
	m := signedMessage(ts, data, args[3])
	if m == nil {
		return vm.NULL
	}
	o := vm.ObjectOf[rsaPublicObject](self)
	var err error
	switch kind {
	case "PKCS1v15":
		key := o.key.usable(ts)
		if key == nil {
			return vm.NULL
		}
		err = rsa.VerifyPKCS1v15(key, m.id, m.digest, signature)
	case "PSS":
		salt, ok := pssSalt(ts, args[2], m.id)
		if !ok {
			return vm.NULL
		}
		key := o.key.usable(ts)
		if key == nil {
			return vm.NULL
		}
		switch salt {
		case saltAuto:
			salt = rsa.PSSSaltLengthAuto
		case saltMax:
			if salt = (key.N.BitLen()-1+7)/8 - m.id.Size() - 2; salt <= 0 {
				return invalidSignature(ts)
			}
		case saltDigest:
			salt = m.id.Size()
		}
		err = rsa.VerifyPSS(key, m.id, m.digest, signature, &rsa.PSSOptions{SaltLength: salt})
	default:
		return unsupported(ts, name+" is not supported by this backend.", "UNSUPPORTED_PADDING")
	}
	if err != nil {
		return invalidSignature(ts)
	}
	return vm.Py_None
}

// rsaRecover returns what a PKCS #1 v1.5 signature signs. Everything here is
// public.
func rsaRecover(ts *TS, self Value, args []Value) Value {
	signature, ok := bufferArg(ts, args[0], "signature")
	if !ok {
		return vm.NULL
	}
	prehashed, ok := isInstance(ts, args[2], "hazmat.primitives.asymmetric.utils", "Prehashed")
	if !ok {
		return vm.NULL
	}
	if prehashed {
		typeError(ts, "Prehashed is only supported in the sign and verify methods. It cannot be used with recover_data_from_signature.")
		return vm.NULL
	}
	kind, name := paddingOf(ts, args[1])
	if kind == "" {
		return vm.NULL
	}
	if kind == "PSS" {
		if mgf1Hash(ts, args[1]).IsNULL() {
			return vm.NULL
		}
		if isNone(args[2]) {
			typeError(ts, "Expected instance of hashes.HashAlgorithm.")
			return vm.NULL
		}
	}
	if kind != "PKCS1v15" {
		return unsupported(ts, name+" is not supported for the RSA signature operation", "UNSUPPORTED_PADDING")
	}
	var d *digest
	if !isNone(args[2]) {
		var hashName string
		if d, hashName = digestOf(ts, args[2]); d == nil {
			return vm.NULL
		}
		if d.id == 0 {
			return unsupported(ts, hashName+" is not supported by this backend for RSA signing.", "UNSUPPORTED_HASH")
		}
	}
	key := vm.ObjectOf[rsaPublicObject](self).key.usable(ts)
	if key == nil {
		return vm.NULL
	}
	s := new(big.Int).SetBytes(signature)
	if len(signature) != key.Size() || s.Cmp(key.N) >= 0 {
		return invalidSignature(ts)
	}
	em := s.Exp(s, big.NewInt(int64(key.E)), key.N).FillBytes(make([]byte, key.Size()))
	// 00 01 FF..FF 00 and the data, with at least eight FF.
	if em[0] != 0 || em[1] != 1 {
		return invalidSignature(ts)
	}
	rest := bytes.TrimLeft(em[2:], "\xff")
	if len(em)-2-len(rest) < 8 || len(rest) == 0 || rest[0] != 0 {
		return invalidSignature(ts)
	}
	rest = rest[1:]
	if d == nil {
		return newBytes(rest)
	}
	// VerifyPKCS1v15 knows the prefix of each hash: with the digest that the
	// data ends with, it checks all that is before it.
	n := d.id.Size()
	if len(rest) < n || rsa.VerifyPKCS1v15(key, d.id, rest[len(rest)-n:], signature) != nil {
		return invalidSignature(ts)
	}
	return newBytes(rest[len(rest)-n:])
}

/* ----- the numbers */

type publicNumbersObject struct {
	vm.Object
	e, n Value // ints
}

type privateNumbersObject struct {
	vm.Object
	// numbers are p, q, d, dmp1, dmq1 and iqmp, ints, and public the public
	// numbers.
	numbers [6]Value
	public  Value
}

func newPublicNumbers(ts *TS, key *publicKey) Value {
	v, o := newObject[publicNumbersObject](ts, classRSAPublicNumbers)
	if o != nil {
		o.e, o.n = vm.PyLong_FromBig(key.e), vm.PyLong_FromBig(key.n)
	}
	return v
}

func newPrivateNumbers(ts *TS, key *rsa.PrivateKey) Value {
	public := newPublicNumbers(ts, &publicKey{key.N, big.NewInt(int64(key.E))})
	if public.IsNULL() {
		return vm.NULL
	}
	v, o := newObject[privateNumbersObject](ts, classRSAPrivateNumbers)
	if o != nil {
		for i, n := range []*big.Int{key.Primes[0], key.Primes[1], key.D, key.Precomputed.Dp, key.Precomputed.Dq, key.Precomputed.Qinv} {
			o.numbers[i] = vm.PyLong_FromBig(n)
		}
		o.public = public
	}
	return v
}

// check returns the key of the numbers, or nil with ValueError
// set.
func (o *publicNumbersObject) check(ts *TS) *publicKey {
	n, okN := vm.PyLong_AsBigCopy(o.n)
	e, okE := vm.PyLong_AsBigCopy(o.e)
	three := big.NewInt(3)
	switch {
	case !okN || !okE:
		return nil
	case n.Cmp(three) < 0:
		valueError(ts, "n must be >= 3.")
	case e.Cmp(three) < 0 || e.Cmp(n) >= 0:
		valueError(ts, "e must be >= 3 and < n.")
	default:
		return &publicKey{n, e}
	}
	return nil
}

func publicNumbersKey(ts *TS, self Value, _ []Value) Value {
	key := vm.ObjectOf[publicNumbersObject](self).check(ts)
	if key == nil {
		return vm.NULL
	}
	return newPublicKey(ts, key)
}

func privateNumbersKey(ts *TS, self Value, _ []Value) Value {
	o := vm.ObjectOf[privateNumbersObject](self)
	pub := vm.ObjectOf[publicNumbersObject](o.public)
	var v [8]*big.Int
	for i, n := range append(o.numbers[:], pub.e, pub.n) {
		var ok bool
		if v[i], ok = vm.PyLong_AsBigCopy(n); !ok {
			return vm.NULL
		}
		if v[i].Sign() < 0 {
			vm.PyErr_SetString(ts, vm.PyExc_OverflowError, "can't convert negative int to unsigned")
			return vm.NULL
		}
	}
	e, n := v[6], v[7]
	if n.Cmp(big.NewInt(3)) < 0 {
		return valueError(ts, "modulus must be >= 3.")
	}
	for i, name := range []string{"p", "q", "private_exponent", "dmp1", "dmq1", "iqmp"} {
		if v[i].Cmp(n) >= 0 {
			return valueError(ts, name+" must be < modulus.")
		}
	}
	if e.Cmp(big.NewInt(3)) < 0 || e.Cmp(n) >= 0 {
		return valueError(ts, "public_exponent must be >= 3 and < modulus.")
	}
	if e.Bit(0) == 0 {
		return valueError(ts, "public_exponent must be odd.")
	}
	if v[3].Bit(0) == 0 {
		return valueError(ts, "dmp1 must be odd.")
	}
	if v[4].Bit(0) == 0 {
		return valueError(ts, "dmq1 must be odd.")
	}
	key := (&privateNumbers{p: v[0], q: v[1], d: v[2], dmp1: v[3], dmq1: v[4], iqmp: v[5], public: publicKey{n, e}}).key(ts, "p*q must equal modulus.")
	if key == nil {
		return vm.NULL
	}
	return newPrivateKey(ts, key)
}

func sameInts(ts *TS, a, b []Value) bool {
	for i := range a {
		x, _ := vm.PyLong_AsBigCopy(a[i])
		y, _ := vm.PyLong_AsBigCopy(b[i])
		if x == nil || y == nil || x.Cmp(y) != 0 {
			return false
		}
	}
	return true
}

func samePublicNumbers(ts *TS, a, b Value) bool {
	x, y := vm.ObjectOf[publicNumbersObject](a), vm.ObjectOf[publicNumbersObject](b)
	return sameInts(ts, []Value{x.e, x.n}, []Value{y.e, y.n})
}

/* ----- the classes */

var classRSAPrivateKey, classRSAPublicKey, classRSAPrivateNumbers, classRSAPublicNumbers *classSpec

func itself(_ *TS, self Value) Value { return self }

func init() {
	addFunction("openssl.rsa", sig("generate_private_key", "(public_exponent, key_size)", 0, "public_exponent", "key_size"), generateRSA)

	keySize := func(n *big.Int) Value { return vm.PyLong_FromLong(int64(n.BitLen())) }
	classRSAPrivateKey = addClass(&classSpec{
		in: "openssl.rsa", name: "RSAPrivateKey", layout: vm.LayoutOf[rsaPrivateObject](0), basicsize: 24,
		slots: func(t *vm.TypeObject) {
			t.TpMethods = []vm.PyMethodDef{
				*method(sig("RSAPrivateKey.sign", "($self, data, padding, algorithm)", 0, "data", "padding", "algorithm"), rsaSign),
				*method(sig("RSAPrivateKey.decrypt", "($self, ciphertext, padding)", 0, "ciphertext", "padding"), rsaDecrypt),
				noargs("public_key", func(ts *TS, self Value) Value { return newPublicKey(ts, vm.ObjectOf[rsaPrivateObject](self).public()) }),
				noargs("private_numbers", func(ts *TS, self Value) Value {
					return newPrivateNumbers(ts, vm.ObjectOf[rsaPrivateObject](self).key)
				}),
				*method(sig("RSAPrivateKey.private_bytes", "($self, encoding, format, encryption_algorithm)", 0,
					"encoding", "format", "encryption_algorithm"), privateBytes),
				noargs("__copy__", itself),
			}
			t.TpGetset = []vm.PyGetSetDef{getter("key_size", func(o *rsaPrivateObject) Value { return keySize(o.key.N) })}
		},
	})
	classRSAPublicKey = addClass(&classSpec{
		in: "openssl.rsa", name: "RSAPublicKey", layout: vm.LayoutOf[rsaPublicObject](0), basicsize: 24,
		slots: func(t *vm.TypeObject) {
			t.TpHash = vm.PyObject_HashNotImplemented
			t.TpRichcompare = compareEqual(func(_ *TS, a, b Value) bool {
				x, y := vm.ObjectOf[rsaPublicObject](a).key, vm.ObjectOf[rsaPublicObject](b).key
				return x.n.Cmp(y.n) == 0 && x.e.Cmp(y.e) == 0
			})
			t.TpMethods = []vm.PyMethodDef{
				*method(sig("RSAPublicKey.verify", "($self, signature, data, padding, algorithm)", 0,
					"signature", "data", "padding", "algorithm"), rsaVerify),
				*method(sig("RSAPublicKey.encrypt", "($self, plaintext, padding)", 0, "plaintext", "padding"), rsaEncrypt),
				*method(sig("RSAPublicKey.recover_data_from_signature", "($self, signature, padding, algorithm)", 0,
					"signature", "padding", "algorithm"), rsaRecover),
				noargs("public_numbers", func(ts *TS, self Value) Value { return newPublicNumbers(ts, vm.ObjectOf[rsaPublicObject](self).key) }),
				*method(sig("RSAPublicKey.public_bytes", "($self, encoding, format)", 0, "encoding", "format"), publicBytes),
				noargs("__copy__", itself),
			}
			t.TpGetset = []vm.PyGetSetDef{getter("key_size", func(o *rsaPublicObject) Value { return keySize(o.key.n) })}
		},
	})

	const numbersModule = "cryptography.hazmat.primitives.asymmetric.rsa"
	classRSAPublicNumbers = addClass(&classSpec{
		in: "openssl.rsa", name: "RSAPublicNumbers", module: numbersModule,
		layout: vm.LayoutOf[publicNumbersObject](0), basicsize: 32, textSignature: "(e, n)",
		slots: func(t *vm.TypeObject) {
			t.TpNew = newFunc(sig("RSAPublicNumbers.__new__", "", 0, "e", "n"), func(ts *TS, args []Value) Value {
				for i, name := range []string{"e", "n"} {
					if !vm.PyLong_Check(args[i]) {
						convertError(ts, args[i], name, "PyInt")
						return vm.NULL
					}
				}
				v, o := newObject[publicNumbersObject](ts, classRSAPublicNumbers)
				if o != nil {
					o.e, o.n = args[0], args[1]
				}
				return v
			})
			t.TpRepr = func(ts *TS, self Value) Value {
				o := vm.ObjectOf[publicNumbersObject](self)
				e, n := vm.PyObject_Str(ts, o.e), vm.NULL
				if !e.IsNULL() {
					n = vm.PyObject_Str(ts, o.n)
				}
				if n.IsNULL() {
					return vm.NULL
				}
				et, _ := vm.PyUnicode_AsGoString(e)
				nt, _ := vm.PyUnicode_AsGoString(n)
				return vm.PyUnicode_FromString("<RSAPublicNumbers(e=" + et + ", n=" + nt + ")>")
			}
			t.TpHash = func(ts *TS, self Value) vm.Py_hash_t {
				o := vm.ObjectOf[publicNumbersObject](self)
				return vm.PyObject_Hash(ts, vm.PyTuple_Pack(o.e, o.n, vm.PyLong_FromLong(1)))
			}
			t.TpRichcompare = compareEqual(samePublicNumbers)
			t.TpMethods = []vm.PyMethodDef{*method(sig("RSAPublicNumbers.public_key", "($self, backend=None)", 1, "backend"), publicNumbersKey)}
			t.TpMembers = []vm.PyMemberDef{
				member("e", func(o *publicNumbersObject) Value { return o.e }),
				member("n", func(o *publicNumbersObject) Value { return o.n }),
			}
		},
	})
	classRSAPrivateNumbers = addClass(&classSpec{
		in: "openssl.rsa", name: "RSAPrivateNumbers", module: numbersModule,
		layout: vm.LayoutOf[privateNumbersObject](0), basicsize: 72, textSignature: "(p, q, d, dmp1, dmq1, iqmp, public_numbers)",
		slots: func(t *vm.TypeObject) {
			names := []string{"p", "q", "d", "dmp1", "dmq1", "iqmp"}
			t.TpNew = newFunc(sig("RSAPrivateNumbers.__new__", "", 0, append(names[:6:6], "public_numbers")...), func(ts *TS, args []Value) Value {
				for i, name := range names {
					if !vm.PyLong_Check(args[i]) {
						convertError(ts, args[i], name, "PyInt")
						return vm.NULL
					}
				}
				if !isExactly(ts, args[6], classRSAPublicNumbers) {
					convertError(ts, args[6], "public_numbers", "RSAPublicNumbers")
					return vm.NULL
				}
				v, o := newObject[privateNumbersObject](ts, classRSAPrivateNumbers)
				if o != nil {
					copy(o.numbers[:], args)
					o.public = args[6]
				}
				return v
			})
			t.TpHash = func(ts *TS, self Value) vm.Py_hash_t {
				o := vm.ObjectOf[privateNumbersObject](self)
				return vm.PyObject_Hash(ts, vm.PyTuple_Pack(append(o.numbers[:6:6], o.public)...))
			}
			t.TpRichcompare = compareEqual(func(ts *TS, a, b Value) bool {
				x, y := vm.ObjectOf[privateNumbersObject](a), vm.ObjectOf[privateNumbersObject](b)
				return sameInts(ts, x.numbers[:], y.numbers[:]) && samePublicNumbers(ts, x.public, y.public)
			})
			key := sig("RSAPrivateNumbers.private_key", "($self, backend=None, *, unsafe_skip_rsa_key_validation=False)", 2,
				"backend", "unsafe_skip_rsa_key_validation")
			key.keywordOnly = 1
			t.TpMethods = []vm.PyMethodDef{*method(key, privateNumbersKey)}
			t.TpMembers = []vm.PyMemberDef{member("public_numbers", func(o *privateNumbersObject) Value { return o.public })}
			for i, name := range names {
				t.TpMembers = append(t.TpMembers, member(name, func(o *privateNumbersObject) Value { return o.numbers[i] }))
			}
		},
	})
}
