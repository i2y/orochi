// Translates Modules/_hashopenssl.c of CPython 3.15.3 with
// Modules/clinic/_hashopenssl.c.h: the built-in module _hashlib, which
// hashlib and hmac use for its hash objects, HMAC objects, pbkdf2_hmac,
// scrypt and compare_digest.
//
// orochi: how this differs from CPython:
//   - Go's crypto packages replace OpenSSL's EVP: crypto/md5, crypto/sha1,
//     crypto/sha256, crypto/sha512 and crypto/sha3 for the digests,
//     crypto/hmac for HMAC, crypto/pbkdf2 for PKCS #5, crypto/subtle for
//     compare_digest. scrypt is scrypt.go's (OpenSSL's EVP_PBE_scrypt), with
//     the parameter checks and error reasons of OpenSSL 3.
//   - The module presents an OpenSSL 3 build without the digests that Go's
//     standard library lacks: MD5-SHA1, RIPEMD-160, SM3, the Keccak digests
//     and the NULL digest. Their names are unsupported, as in a libcrypto
//     built without them: UnsupportedDigestmodError for new(), hmac_new()
//     and hmac_digest(), and openssl_md_meth_names lacks them. BLAKE2
//     (blake2b512, blake2s256) is in hashopenssl_blake2.go.
//   - OpenSSL's lookup of a digest by name (EVP_MD_fetch) is a table of the
//     names (case-insensitively) and OIDs of the digests that Go has. The
//     errors of OpenSSL's error queue that the module shows as
//     "[lib] reason" are written out where they arise.
//   - The types _hashlib.HASH, HASHXOF and HMAC are static types, shared by
//     all interpreters (registerStaticType), with CPython's name, slots,
//     flags, size and docstrings. CPython makes them heap types per module
//     object with PyType_FromSpec. They stand for those heap types (see
//     specSlots of TypeObject): Python code sees the __flags__ and the
//     __module__ of heap types, but every _hashlib module object has the same
//     types. The exception UnsupportedDigestmodError and the _constructors
//     table belong to the module object, as in CPython.
//   - Deallocation (EVP_dealloc, _hmac_dealloc), GC traversal and clearing
//     (hashlib_traverse, hashlib_clear, hashlib_free) disappear: Go's
//     collector frees the objects and the hash states.
//   - EVP_MD_CTX_copy is a Go hash's Clone (hashlib_clone), or the binary
//     marshaling of a SHAKE, which has no Clone.
//   - A XOF digest of a length for which Go cannot allocate raises
//     MemoryError (allocTooLarge), as C's failed allocation does.
//   - Only the build with the GIL: the objects hold the mutex of hashlib.h
//     and take it when a large update releases the GIL (use_mutex).

package vm

import (
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha3"
	"crypto/sha512"
	"crypto/subtle"
	"hash"
	"math"
	"strings"
)

const (
	hashopenssl_INT_MAX = math.MaxInt32
	// EVP_MAX_MD_SIZE is the size of the largest digest of OpenSSL's
	// (SHA-512 and SHA3-512).
	hashopenssl_EVP_MAX_MD_SIZE = 64
)

/* hash alias map and fast lookup
 *
 * Map between Python's preferred names and OpenSSL internal names.
 */

// hashopenssl_algo is a digest that the module has: py_hashentry_t of C
// with what OpenSSL knows about the digest (its size, block size, whether it
// is an XOF, and the names that EVP_MD_fetch resolves to it) and the Go
// functions that make its hash.
type hashopenssl_algo struct {
	py_name  string
	py_alias string // "" for none
	// ossl_names are the names, in lower case, and the OIDs that
	// EVP_MD_fetch accepts for the digest (providers/implementations/include/
	// prov/names.h of OpenSSL 3).
	ossl_names []string
	size       int // EVP_MD_size: -1 for an XOF
	block_size int // EVP_MD_block_size
	xof        bool
	newHash    func() hash.Hash
	newXOF     func() *sha3.SHAKE
}

var py_hashes = []*hashopenssl_algo{
	/* md5 */
	{py_name: "md5", py_alias: "MD5", ossl_names: []string{"md5", "ssl3-md5", "1.2.840.113549.2.5"},
		size: 16, block_size: 64, newHash: md5.New},
	/* sha1 */
	{py_name: "sha1", py_alias: "SHA1", ossl_names: []string{"sha1", "sha-1", "ssl3-sha1", "1.3.14.3.2.26"},
		size: 20, block_size: 64, newHash: sha1.New},
	/* sha2 family */
	{py_name: "sha224", py_alias: "SHA224", ossl_names: []string{"sha2-224", "sha-224", "sha224", "2.16.840.1.101.3.4.2.4"},
		size: 28, block_size: 64, newHash: sha256.New224},
	{py_name: "sha256", py_alias: "SHA256", ossl_names: []string{"sha2-256", "sha-256", "sha256", "2.16.840.1.101.3.4.2.1"},
		size: 32, block_size: 64, newHash: sha256.New},
	{py_name: "sha384", py_alias: "SHA384", ossl_names: []string{"sha2-384", "sha-384", "sha384", "2.16.840.1.101.3.4.2.2"},
		size: 48, block_size: 128, newHash: sha512.New384},
	{py_name: "sha512", py_alias: "SHA512", ossl_names: []string{"sha2-512", "sha-512", "sha512", "2.16.840.1.101.3.4.2.3"},
		size: 64, block_size: 128, newHash: sha512.New},
	/* truncated sha2 */
	{py_name: "sha512_224", py_alias: "SHA512_224", ossl_names: []string{"sha2-512/224", "sha-512/224", "sha512-224", "2.16.840.1.101.3.4.2.5"},
		size: 28, block_size: 128, newHash: sha512.New512_224},
	{py_name: "sha512_256", py_alias: "SHA512_256", ossl_names: []string{"sha2-512/256", "sha-512/256", "sha512-256", "2.16.840.1.101.3.4.2.6"},
		size: 32, block_size: 128, newHash: sha512.New512_256},
	/* sha3 */
	{py_name: "sha3_224", ossl_names: []string{"sha3-224", "2.16.840.1.101.3.4.2.7"},
		size: 28, block_size: 144, newHash: func() hash.Hash { return sha3.New224() }},
	{py_name: "sha3_256", ossl_names: []string{"sha3-256", "2.16.840.1.101.3.4.2.8"},
		size: 32, block_size: 136, newHash: func() hash.Hash { return sha3.New256() }},
	{py_name: "sha3_384", ossl_names: []string{"sha3-384", "2.16.840.1.101.3.4.2.9"},
		size: 48, block_size: 104, newHash: func() hash.Hash { return sha3.New384() }},
	{py_name: "sha3_512", ossl_names: []string{"sha3-512", "2.16.840.1.101.3.4.2.10"},
		size: 64, block_size: 72, newHash: func() hash.Hash { return sha3.New512() }},
	/* sha3 shake */
	{py_name: "shake_128", ossl_names: []string{"shake-128", "shake128", "2.16.840.1.101.3.4.2.11"},
		size: -1, block_size: 168, xof: true, newXOF: sha3.NewSHAKE128},
	{py_name: "shake_256", ossl_names: []string{"shake-256", "shake256", "2.16.840.1.101.3.4.2.12"},
		size: -1, block_size: 136, xof: true, newXOF: sha3.NewSHAKE256},
	/* blake2 digest */
	{py_name: "blake2s", py_alias: "blake2s256", ossl_names: []string{"blake2s-256", "blake2s256", "1.3.6.1.4.1.1722.12.2.2.8"},
		size: 32, block_size: 64, newHash: hashopenssl_blake2s_new},
	{py_name: "blake2b", py_alias: "blake2b512", ossl_names: []string{"blake2b-512", "blake2b512", "1.3.6.1.4.1.1722.12.2.1.16"},
		size: 64, block_size: 128, newHash: hashopenssl_blake2b_new},
}

// py_hashtable maps py_name and py_alias to the entry (the _Py_hashtable_t
// of C; it never changes, so every module object shares it).
var py_hashtable = func() map[string]*hashopenssl_algo {
	ht := make(map[string]*hashopenssl_algo)
	for _, h := range py_hashes {
		ht[h.py_name] = h
		if h.py_alias != "" {
			ht[h.py_alias] = h
		}
	}
	return ht
}()

// ossl_fetch_table maps the lower-case names and OIDs that EVP_MD_fetch
// accepts to the entry.
var ossl_fetch_table = func() map[string]*hashopenssl_algo {
	ht := make(map[string]*hashopenssl_algo)
	for _, h := range py_hashes {
		for _, n := range h.ossl_names {
			ht[n] = h
		}
	}
	return ht
}()

// Errors of OpenSSL's error queue that the module shows (raise_ssl_error
// formats them as "[library] reason").
const (
	hashopenssl_err_unsupported = "[digital envelope routines] unsupported"
	hashopenssl_err_xof         = "[Provider routines] xof digests not allowed"
)

/* Module state */

// _hashlibstate is the state of the _hashlib module (C's _hashlibstate;
// orochi: the types are static, see the header).
type _hashlibstate struct {
	constructs                  Value
	unsupported_digestmod_error Value
}

// get_hashlib_state returns the state of the module.
func get_hashlib_state(module Value) *_hashlibstate {
	state := asModule(module).mdState // PyModule_GetState(module)
	return state.(*_hashlibstate)
}

// EVPobject is a _hashlib.HASH or HASHXOF object.
type EVPobject struct {
	Object
	// Prevents undefined behavior via multiple threads entering the C API.
	hashlib_mutex // bool use_mutex; PyMutex mutex; /* OpenSSL context lock */
	algo          *hashopenssl_algo
	h             hash.Hash   // the state of a digest of a fixed length
	xof           *sha3.SHAKE // the state of a XOF
}

// _EVPobject_CAST is the EVPobject that op is.
func _EVPobject_CAST(op Value) *EVPobject { return cast[EVPobject](op.O) }

// hashopenssl_hmac is the state of an HMAC computation (RFC 2104; OpenSSL's
// HMAC_CTX). orochi: crypto/hmac's HMAC clones only over hashes that clone
// themselves, which SHA-3 does not once crypto/hmac has unwrapped it, and
// HMAC_CTX_copy must copy every digest; so the objects hold the two hashes
// themselves, as crypto/hmac does (the key padded with ipad is in inner,
// with opad in outer), and clone them. The single-shot hmac_digest, which
// never copies, is crypto/hmac's.
type hashopenssl_hmac struct {
	algo         *hashopenssl_algo
	inner, outer hash.Hash
}

// hashopenssl_hmac_new returns the HMAC of the digest algo with the key.
func hashopenssl_hmac_new(algo *hashopenssl_algo, key []byte) *hashopenssl_hmac {
	m := &hashopenssl_hmac{algo: algo, inner: algo.newHash(), outer: algo.newHash()}
	block_size := algo.block_size
	if len(key) > block_size {
		// If key is too big, hash it.
		m.outer.Write(key)
		key = m.outer.Sum(nil)
		m.outer.Reset()
	}
	ipad := make([]byte, block_size)
	opad := make([]byte, block_size)
	copy(ipad, key)
	copy(opad, key)
	for i := range ipad {
		ipad[i] ^= 0x36
		opad[i] ^= 0x5c
	}
	m.inner.Write(ipad)
	m.outer.Write(opad)
	return m
}

// Write hashes p into the message.
func (m *hashopenssl_hmac) Write(p []byte) { m.inner.Write(p) }

// Sum returns the MAC of the message so far, leaving the state as it is
// (HMAC_Final of a copy of the context).
func (m *hashopenssl_hmac) Sum() []byte {
	inner := m.inner.Sum(nil)
	outer := hashlib_clone(m.outer, m.algo.newHash)
	if outer == nil {
		return nil
	}
	outer.Write(inner)
	return outer.Sum(nil)
}

// clone returns a copy of the state, or nil when it cannot be copied.
func (m *hashopenssl_hmac) clone() *hashopenssl_hmac {
	inner := hashlib_clone(m.inner, m.algo.newHash)
	outer := hashlib_clone(m.outer, m.algo.newHash)
	if inner == nil || outer == nil {
		return nil
	}
	return &hashopenssl_hmac{algo: m.algo, inner: inner, outer: outer}
}

// HMACobject is a _hashlib.HMAC object.
type HMACobject struct {
	Object
	// Prevents undefined behavior via multiple threads entering the C API.
	hashlib_mutex // bool use_mutex; PyMutex mutex; /* HMAC context lock */
	algo          *hashopenssl_algo
	h             *hashopenssl_hmac // HMAC_CTX
}

// _HMACobject_CAST is the HMACobject that op is.
func _HMACobject_CAST(op Value) *HMACobject { return cast[HMACobject](op.O) }

/*[clinic input]
module _hashlib
class _hashlib.HASH "EVPobject *" "((_hashlibstate *)PyModule_GetState(module))->EVPtype"
class _hashlib.HASHXOF "EVPobject *" "((_hashlibstate *)PyModule_GetState(module))->EVPXOFtype"
class _hashlib.HMAC "HMACobject *" "((_hashlibstate *)PyModule_GetState(module))->HMACtype"
[clinic start generated code]*/

/* Set an exception of given type using the given OpenSSL error. */

// hashopenssl_queue_key is the key, in the dict of the thread state, of the
// "unsupported" error that a failed EVP_MD_fetch leaves in OpenSSL's error
// queue (raise_unsupported_algorithm_impl only peeks at it, so it stays
// there until a function that clears the queue runs). orochi: the queue of C
// is one per thread and holds any error; the module's messages depend only
// on this one, so the thread keeps just that.
const hashopenssl_queue_key = "_hashlib.error_queue_unsupported"

// hashopenssl_queue_has_unsupported reports whether the queue of the thread
// holds the "unsupported" error.
func hashopenssl_queue_has_unsupported(ts *ThreadState) bool {
	d := PyThreadState_GetDict(ts)
	return !d.IsNULL() && !PyDict_GetItemString(ts, d, hashopenssl_queue_key).IsNULL()
}

// hashopenssl_queue_set_unsupported puts the "unsupported" error in the
// queue of the thread.
func hashopenssl_queue_set_unsupported(ts *ThreadState) {
	if d := PyThreadState_GetDict(ts); !d.IsNULL() {
		_ = PyDict_SetItemString(ts, d, hashopenssl_queue_key, Py_True)
	}
}

// hashopenssl_queue_clear is ERR_clear_error(); it returns whether the
// queue held the "unsupported" error.
func hashopenssl_queue_clear(ts *ThreadState) bool {
	if !hashopenssl_queue_has_unsupported(ts) {
		return false
	}
	_ = PyDict_DelItemString(ts, PyThreadState_GetDict(ts), hashopenssl_queue_key)
	return true
}

// raise_ssl_error sets an exception of the given type with what OpenSSL
// 3's error queue held in C: msg, a "[library] reason" text, or the
// fallback message when the queue was empty (msg is ""). Like C's, it
// clears the queue, and it shows the error that a failed fetch left there
// when msg is "".
func raise_ssl_error(ts *ThreadState, exc *TypeObject, msg, fallback string) {
	if hashopenssl_queue_clear(ts) && msg == "" {
		msg = hashopenssl_err_unsupported
	}
	if msg == "" {
		msg = fallback
	}
	PyErr_SetString(ts, exc, msg)
}

// raise_unsupported_algorithm_impl sets an exception of the type exc for an
// algorithm that is not supported: text, with the library of the error that
// is in OpenSSL's queue when there is one (the ERR_R_UNSUPPORTED case of C,
// which leaves the queue as it is), and else alone.
func raise_unsupported_algorithm_impl(ts *ThreadState, exc *TypeObject, text string) {
	if hashopenssl_queue_has_unsupported(ts) {
		PyErr_SetString(ts, exc, "[digital envelope routines] "+text)
		return
	}
	PyErr_SetString(ts, exc, text)
}

// raise_unsupported_algorithm_error sets the exception for a digestmod that
// is not supported (HASHLIB_UNSUPPORTED_ALGORITHM).
func raise_unsupported_algorithm_error(ts *ThreadState, module, digestmod Value) {
	state := get_hashlib_state(module)
	text := PyObject_Str(ts, digestmod)
	if text.IsNULL() {
		return
	}
	str, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(text))
	if !ok {
		return
	}
	raise_unsupported_algorithm_impl(ts, asType(state.unsupported_digestmod_error),
		"unsupported hash algorithm "+str)
}

// raise_unsupported_str_algorithm_error sets the exception for the name of
// an algorithm that is not supported (HASHLIB_UNSUPPORTED_STR_ALGORITHM).
func raise_unsupported_str_algorithm_error(ts *ThreadState, module Value, name string) {
	state := get_hashlib_state(module)
	raise_unsupported_algorithm_impl(ts, asType(state.unsupported_digestmod_error),
		"unsupported hash algorithm "+name)
}

/*
 * Set an exception with a generic default message after an error occurred.
 *
 * It can also be used without previous calls to SSL built-in functions,
 * in which case a generic error message is provided.
 */

// notify_ssl_error_occurred sets ValueError with the error of OpenSSL's
// queue, or the message that the caller gives when the queue is empty.
func notify_ssl_error_occurred(ts *ThreadState, message string) {
	raise_ssl_error(ts, PyExc_ValueError, "", message)
}

// notify_ssl_error_occurred_in is notify_ssl_error_occurred for the failure
// of the OpenSSL function funcname.
func notify_ssl_error_occurred_in(ts *ThreadState, funcname string) {
	raise_ssl_error(ts, PyExc_ValueError, "", "error in OpenSSL function "+funcname+"()")
}

// py_digest_name returns the name of the digest.
func py_digest_name(md *hashopenssl_algo) Value {
	return PyUnicode_FromString(md.py_name)
}

// asciiLower returns s with the ASCII letters in lower case (the case
// folding of OpenSSL's name map).
func asciiLower(s string) string {
	for i := 0; i < len(s); i++ {
		if c := s[i]; 'A' <= c && c <= 'Z' {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				if 'A' <= b[j] && b[j] <= 'Z' {
					b[j] += 'a' - 'A'
				}
			}
			return string(b)
		}
	}
	return s
}

// py_digest_by_name returns the digest of the name, or nil with an
// exception set. (C gets an EVP_MD by name and purpose; usedforsecurity
// changes nothing without OpenSSL's FIPS provider.)
func py_digest_by_name(ts *ThreadState, module Value, name string) *hashopenssl_algo {
	if entry, ok := py_hashtable[name]; ok {
		return entry
	}
	// Fall back for looking up an unindexed OpenSSL specific name.
	// OpenSSL's names are case-insensitive, and the lookup ignores spaces
	// at the end of a name.
	if entry, ok := ossl_fetch_table[asciiLower(strings.TrimRight(name, " "))]; ok {
		return entry
	}
	// The failed fetch leaves an "unsupported" error in OpenSSL's queue.
	hashopenssl_queue_set_unsupported(ts)
	raise_unsupported_str_algorithm_error(ts, module, name)
	return nil
}

/* Get digest EVP from object
 *
 * * string
 * * _hashopenssl builtin function
 *
 * on error returns NULL with exception set.
 */

// py_digest_by_digestmod returns the digest that digestmod, a name or a
// constructor of the module, gives, or nil with an exception set.
func py_digest_by_digestmod(ts *ThreadState, module, digestmod Value) *hashopenssl_algo {
	var name_obj Value

	if PyUnicode_Check(digestmod) {
		name_obj = digestmod
	} else {
		state := get_hashlib_state(module)
		// borrowed ref
		name_obj = PyDict_GetItemWithError(ts, state.constructs, digestmod)
	}
	if name_obj.IsNULL() {
		if PyErr_Occurred(ts) == nil {
			raise_unsupported_algorithm_error(ts, module, digestmod)
		}
		return nil
	}

	// A program can change the dict: `_constructors | x` passes it to
	// x.__ror__.
	if !PyUnicode_Check(name_obj) { // PyUnicode_AsUTF8
		PyErr_BadArgument(ts)
		return nil
	}
	name, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(name_obj))
	if !ok {
		return nil
	}
	// C's const char *name ends at the first NUL.
	if i := strings.IndexByte(name, 0); i >= 0 {
		name = name[:i]
	}

	return py_digest_by_name(ts, module, name)
}

// newEVPobject returns a new object of the type, without a hash state.
func newEVPobject(type_ *TypeObject) *EVPobject {
	retval := &EVPobject{Object: Object{ObType: type_}} // PyObject_New(EVPobject, type)
	HASHLIB_INIT_MUTEX(&retval.hashlib_mutex)
	return retval
}

// EVP_hash hashes the bytes of buf into the state of self.
func EVP_hash(self *EVPobject, buf []byte) {
	if self.xof != nil {
		self.xof.Write(buf)
	} else {
		self.h.Write(buf)
	}
}

/* Internal methods for a hash object */

// orochi: EVP_dealloc disappears (see the header).

// hashopenssl_copy_shake returns a copy of the SHAKE s, or nil when it
// cannot be copied (orochi: through its binary marshaling).
func hashopenssl_copy_shake(algo *hashopenssl_algo, s *sha3.SHAKE) *sha3.SHAKE {
	b, err := s.MarshalBinary()
	if err != nil {
		return nil
	}
	c := algo.newXOF()
	if c.UnmarshalBinary(b) != nil {
		return nil
	}
	return c
}

// locked_EVP_MD_CTX_copy copies the hash state of self into new_ctx_p,
// which is nil when the copy fails (EVP_MD_CTX_copy returning 0).
func locked_EVP_MD_CTX_copy(ts *ThreadState, new_ctx_p *EVPobject, self *EVPobject) bool {
	ENTER_HASHLIB(ts, &self.hashlib_mutex)
	defer LEAVE_HASHLIB(&self.hashlib_mutex)
	new_ctx_p.algo = self.algo
	if self.xof != nil {
		new_ctx_p.xof = hashopenssl_copy_shake(self.algo, self.xof)
		return new_ctx_p.xof != nil
	}
	new_ctx_p.h = hashlib_clone(self.h, self.algo.newHash)
	return new_ctx_p.h != nil
}

/* External methods for a hash object */

/*[clinic input]
_hashlib.HASH.copy as EVP_copy

Return a copy of the hash object.
[clinic start generated code]*/

const EVP_copy__doc__ = "copy($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a copy of the hash object."

func EVP_copy(ts *ThreadState, self Value) Value {
	return EVP_copy_impl(ts, _EVPobject_CAST(self))
}

func EVP_copy_impl(ts *ThreadState, self *EVPobject) Value {
	var newobj *EVPobject

	if newobj = newEVPobject(self.ObType); newobj == nil {
		return NULL
	}

	if !locked_EVP_MD_CTX_copy(ts, newobj, self) {
		notify_ssl_error_occurred_in(ts, "EVP_MD_CTX_copy")
		return NULL
	}
	return valueOf(newobj)
}

// EVP_final returns the digest of the data hashed into self so far, leaving
// self as it is (the copy of the context that C finalizes: Go's Sum does not
// change the state), or nil for a XOF, whose digest has no length (OpenSSL's
// EVP_DigestFinal fails).
func EVP_final(ts *ThreadState, self *EVPobject) []byte {
	if self.h == nil {
		return nil
	}
	ENTER_HASHLIB(ts, &self.hashlib_mutex)
	defer LEAVE_HASHLIB(&self.hashlib_mutex)
	return self.h.Sum(nil)
}

/*[clinic input]
_hashlib.HASH.digest as EVP_digest

Return the digest value as a bytes object.
[clinic start generated code]*/

const EVP_digest__doc__ = "digest($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the digest value as a bytes object."

func EVP_digest(ts *ThreadState, self Value) Value {
	return EVP_digest_impl(ts, _EVPobject_CAST(self))
}

func EVP_digest_impl(ts *ThreadState, self *EVPobject) Value {
	digest := EVP_final(ts, self)
	if digest == nil {
		notify_ssl_error_occurred_in(ts, "EVP_DigestFinal")
		return NULL
	}
	return bytesFromSlice(digest)
}

/*[clinic input]
_hashlib.HASH.hexdigest as EVP_hexdigest

Return the digest value as a string of hexadecimal digits.
[clinic start generated code]*/

const EVP_hexdigest__doc__ = "hexdigest($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the digest value as a string of hexadecimal digits."

func EVP_hexdigest(ts *ThreadState, self Value) Value {
	return EVP_hexdigest_impl(ts, _EVPobject_CAST(self))
}

func EVP_hexdigest_impl(ts *ThreadState, self *EVPobject) Value {
	digest := EVP_final(ts, self)
	if digest == nil {
		notify_ssl_error_occurred_in(ts, "EVP_DigestFinal")
		return NULL
	}
	return _Py_strhex(ts, digest)
}

/*[clinic input]
_hashlib.HASH.update as EVP_update

    obj: object
    /

Update this hash object's state with the provided string.
[clinic start generated code]*/

const EVP_update__doc__ = "update($self, obj, /)\n" +
	"--\n" +
	"\n" +
	"Update this hash object's state with the provided string."

func EVP_update(ts *ThreadState, self, obj Value) Value {
	return_value := NULL

	return_value = EVP_update_impl(ts, _EVPobject_CAST(self), obj)

	return return_value
}

func EVP_update_impl(ts *ThreadState, self *EVPobject, obj Value) Value {
	var view Py_buffer

	if GET_BUFFER_VIEW_OR_ERROR(ts, obj, &view) < 0 { // GET_BUFFER_VIEW_OR_ERROUT(obj, &view)
		return NULL
	}

	if !self.use_mutex && view.Len >= HASHLIB_GIL_MINSIZE {
		self.use_mutex = true
	}
	if self.use_mutex {
		_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
		// orochi: no thread state is attached here (C: no current one).
		PyMutex_LockFlags(ts, &self.mutex, _PY_LOCK_DETACHED)
		EVP_hash(self, view.Buf[:view.Len])
		PyMutex_Unlock(&self.mutex)
		PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
	} else {
		EVP_hash(self, view.Buf[:view.Len])
	}

	PyBuffer_Release(ts, &view)
	return Py_None
}

// EVP_methods are the methods of _hashlib.HASH.
var EVP_methods = []PyMethodDef{
	{MlName: "update", MlMeth: methO(EVP_update), MlFlags: METH_O, MlDoc: EVP_update__doc__},
	{MlName: "digest", MlMeth: methNoargs(EVP_digest), MlFlags: METH_NOARGS, MlDoc: EVP_digest__doc__},
	{MlName: "hexdigest", MlMeth: methNoargs(EVP_hexdigest), MlFlags: METH_NOARGS, MlDoc: EVP_hexdigest__doc__},
	{MlName: "copy", MlMeth: methNoargs(EVP_copy), MlFlags: METH_NOARGS, MlDoc: EVP_copy__doc__},
}

// EVP_get_block_size is the getter of block_size.
func EVP_get_block_size(ts *ThreadState, op Value, closure any) Value {
	self := _EVPobject_CAST(op)
	return PyLong_FromLong(int64(self.algo.block_size))
}

// EVP_get_digest_size is the getter of digest_size.
func EVP_get_digest_size(ts *ThreadState, op Value, closure any) Value {
	self := _EVPobject_CAST(op)
	return PyLong_FromLong(int64(self.algo.size))
}

// EVP_get_name is the getter of name.
func EVP_get_name(ts *ThreadState, op Value, closure any) Value {
	self := _EVPobject_CAST(op)
	if self.algo == nil {
		notify_ssl_error_occurred(ts, "missing EVP_MD for HASH context")
		return NULL
	}
	return py_digest_name(self.algo)
}

// EVP_getseters are the getters of _hashlib.HASH.
var EVP_getseters = []PyGetSetDef{
	{Name: "digest_size", Get: EVP_get_digest_size},
	{Name: "block_size", Get: EVP_get_block_size},
	// C's entry has PyDoc_STR("algorithm name.") in the closure field, not
	// the doc: the getter has no docstring.
	{Name: "name", Get: EVP_get_name},
}

// EVP_repr is the repr of a hash object.
func EVP_repr(ts *ThreadState, self Value) Value {
	name := EVP_get_name(ts, self, nil)
	if name.IsNULL() {
		return NULL
	}
	return PyUnicode_FromFormat(ts, "<%U %T object @ %p>", name, self, self)
}

const hashtype_doc = "HASH(name, string=b'')\n" +
	"--\n" +
	"\n" +
	"A hash is an object used to calculate a checksum of a string of information.\n" +
	"\n" +
	"Methods:\n" +
	"\n" +
	"update() -- updates the current digest with an additional string\n" +
	"digest() -- return the current digest value\n" +
	"hexdigest() -- return the current digest as a string of hexadecimal digits\n" +
	"copy() -- return a copy of the current hash object\n" +
	"\n" +
	"Attributes:\n" +
	"\n" +
	"name -- the hash algorithm being used by this object\n" +
	"digest_size -- number of bytes in this hashes output"

// EVPtype is _hashlib.HASH (CPython's EVPtype_slots and EVPtype_spec;
// orochi: a static type, see the header).
var EVPtype TypeObject

/*[clinic input]
_hashlib.HASHXOF.digest as EVPXOF_digest

  length: Py_ssize_t(allow_negative=False)

Return the digest value as a bytes object.
[clinic start generated code]*/

const EVPXOF_digest__doc__ = "digest($self, /, length)\n" +
	"--\n" +
	"\n" +
	"Return the digest value as a bytes object."

var EVPXOF_digest__parser = _PyArg_Parser{
	keywords: []string{"length"},
	fname:    "digest",
}

// EVPXOF_digest is the parsing of digest()'s arguments that Argument Clinic
// generates.
func EVPXOF_digest(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var length int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &EVPXOF_digest__parser,
		1 /*minpos*/, 1 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if args == nil {
		goto exit
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[0])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		length = ival
		if length < 0 {
			PyErr_SetString(ts, PyExc_ValueError,
				"length cannot be negative")
			goto exit
		}
	}
	return_value = EVPXOF_digest_impl(ts, _EVPobject_CAST(self), length)

exit:
	return return_value
}

// EVPXOF_squeeze writes length bytes of the output of the XOF of self to
// out, leaving self as it is, or reports false when the copy fails.
func EVPXOF_squeeze(ts *ThreadState, self *EVPobject, out []byte) bool {
	temp := &EVPobject{}
	if !locked_EVP_MD_CTX_copy(ts, temp, self) {
		return false
	}
	if len(out) > 0 {
		temp.xof.Read(out)
	}
	return true
}

func EVPXOF_digest_impl(ts *ThreadState, self *EVPobject, length int) Value {
	if length == 0 {
		return PyBytes_FromStringAndSize("")
	}

	retval := PyBytes_FromStringAndSizeNULL(ts, length)

	if retval.IsNULL() {
		return NULL
	}

	if !EVPXOF_squeeze(ts, self, bytesData(retval)) {
		notify_ssl_error_occurred_in(ts, "EVP_DigestFinalXOF")
		return NULL
	}
	return retval
}

/*[clinic input]
_hashlib.HASHXOF.hexdigest as EVPXOF_hexdigest

    length: Py_ssize_t(allow_negative=False)

Return the digest value as a string of hexadecimal digits.
[clinic start generated code]*/

const EVPXOF_hexdigest__doc__ = "hexdigest($self, /, length)\n" +
	"--\n" +
	"\n" +
	"Return the digest value as a string of hexadecimal digits."

var EVPXOF_hexdigest__parser = _PyArg_Parser{
	keywords: []string{"length"},
	fname:    "hexdigest",
}

// EVPXOF_hexdigest is the parsing of hexdigest()'s arguments that Argument
// Clinic generates.
func EVPXOF_hexdigest(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var length int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &EVPXOF_hexdigest__parser,
		1 /*minpos*/, 1 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if args == nil {
		goto exit
	}
	{
		ival := -1
		iobj := _PyNumber_Index(ts, args[0])
		if !iobj.IsNULL() {
			ival = PyLong_AsSsize_t(ts, iobj)
		}
		if ival == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		length = ival
		if length < 0 {
			PyErr_SetString(ts, PyExc_ValueError,
				"length cannot be negative")
			goto exit
		}
	}
	return_value = EVPXOF_hexdigest_impl(ts, _EVPobject_CAST(self), length)

exit:
	return return_value
}

func EVPXOF_hexdigest_impl(ts *ThreadState, self *EVPobject, length int) Value {
	if length == 0 {
		return PyUnicode_FromString("")
	}

	// orochi: PyMem_Malloc(length) fails for one past what Go allocates.
	if allocTooLarge(length) || allocTooLarge(2*length) {
		return PyErr_NoMemory(ts)
	}
	digest := make([]byte, length) // PyMem_Malloc(length)

	/* Get the raw (binary) digest value */
	if !EVPXOF_squeeze(ts, self, digest) {
		notify_ssl_error_occurred_in(ts, "EVP_DigestFinalXOF")
		return NULL
	}

	return _Py_strhex(ts, digest)
}

// EVPXOF_methods are the methods of _hashlib.HASHXOF.
var EVPXOF_methods = []PyMethodDef{
	{MlName: "digest", MlMeth: methFastcallKw(EVPXOF_digest), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: EVPXOF_digest__doc__},
	{MlName: "hexdigest", MlMeth: methFastcallKw(EVPXOF_hexdigest), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: EVPXOF_hexdigest__doc__},
}

// EVPXOF_get_digest_size is the getter of digest_size of a XOF.
func EVPXOF_get_digest_size(ts *ThreadState, self Value, closure any) Value {
	return PyLong_FromLong(0)
}

// EVPXOF_getseters are the getters of _hashlib.HASHXOF.
var EVPXOF_getseters = []PyGetSetDef{
	{Name: "digest_size", Get: EVPXOF_get_digest_size},
}

const hashxoftype_doc = "HASHXOF(name, string=b'')\n" +
	"--\n" +
	"\n" +
	"A hash is an object used to calculate a checksum of a string of information.\n" +
	"\n" +
	"Methods:\n" +
	"\n" +
	"update() -- updates the current digest with an additional string\n" +
	"digest(length) -- return the current digest value\n" +
	"hexdigest(length) -- return the current digest as a string of hexadecimal digits\n" +
	"copy() -- return a copy of the current hash object\n" +
	"\n" +
	"Attributes:\n" +
	"\n" +
	"name -- the hash algorithm being used by this object\n" +
	"digest_size -- number of bytes in this hashes output"

// EVPXOFtype is _hashlib.HASHXOF (CPython's EVPXOFtype_slots and
// EVPXOFtype_spec; orochi: a static type, see the header).
var EVPXOFtype TypeObject

// _hashlib_HASH returns a new hash object of the named digest, which hashes
// the data data_obj holds (NULL for none).
func _hashlib_HASH(ts *ThreadState, module Value, digestname string, data_obj Value,
	usedforsecurity int) Value {
	var view Py_buffer
	var digest *hashopenssl_algo
	var type_ *TypeObject
	var self *EVPobject

	if !data_obj.IsNULL() {
		if GET_BUFFER_VIEW_OR_ERROR(ts, data_obj, &view) < 0 { // GET_BUFFER_VIEW_OR_ERROUT(data_obj, &view)
			return NULL
		}
	}

	digest = py_digest_by_name(ts, module, digestname)
	if digest == nil {
		goto exit
	}

	if digest.xof {
		type_ = &EVPXOFtype
	} else {
		type_ = &EVPtype
	}

	self = newEVPobject(type_)
	if self == nil {
		goto exit
	}

	// EVP_DigestInit_ex
	self.algo = digest
	if digest.xof {
		self.xof = digest.newXOF()
	} else {
		self.h = digest.newHash()
	}

	if view.Buf != nil && view.Len != 0 {
		if view.Len >= HASHLIB_GIL_MINSIZE {
			/* We do not initialize self->lock here as this is the constructor
			 * where it is not yet possible to have concurrent access. */
			_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
			EVP_hash(self, view.Buf[:view.Len])
			PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
		} else {
			EVP_hash(self, view.Buf[:view.Len])
		}
	}

exit:
	if !data_obj.IsNULL() {
		PyBuffer_Release(ts, &view)
	}

	if self == nil {
		return NULL
	}
	return valueOf(self)
}

// CALL_HASHLIB_NEW is the macro of the constructors: the data given as data
// or as string, then _hashlib_HASH.
func CALL_HASHLIB_NEW(ts *ThreadState, module Value, name string, data, string_ Value, usedforsecurity int) Value {
	var data_obj Value
	if _Py_hashlib_data_argument(ts, &data_obj, data, string_) < 0 {
		return NULL
	}
	return _hashlib_HASH(ts, module, name, data_obj, usedforsecurity)
}

/* The module-level function: new() */

/*[clinic input]
_hashlib.new

    name: str
    data: object(c_default="NULL") = b''
    *
    usedforsecurity: bool = True
    string: object(c_default="NULL") = None

Return a new hash object using the named algorithm.

An optional string argument may be provided and will be
automatically hashed.

The MD5 and SHA1 algorithms are always supported.
[clinic start generated code]*/

const _hashlib_new__doc__ = "new($module, /, name, data=b'', *, usedforsecurity=True, string=None)\n" +
	"--\n" +
	"\n" +
	"Return a new hash object using the named algorithm.\n" +
	"\n" +
	"An optional string argument may be provided and will be\n" +
	"automatically hashed.\n" +
	"\n" +
	"The MD5 and SHA1 algorithms are always supported."

var _hashlib_new__parser = _PyArg_Parser{
	keywords: []string{"name", "data", "usedforsecurity", "string"},
	fname:    "new",
}

// _hashlib_new is the parsing of new()'s arguments that Argument Clinic
// generates.
func _hashlib_new(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [4]Value
	noptargs := nargs - 1
	if kwnames != nil {
		noptargs += len(kwnames.ObItem)
	}
	var name string
	data := NULL
	usedforsecurity := 1
	string_ := NULL

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_hashlib_new__parser,
		1 /*minpos*/, 2 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if args == nil {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "new", "argument 'name'", "str", args[0])
		goto exit
	}
	{
		var ok bool
		name, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[0]))
		if !ok {
			goto exit
		}
		if strings.IndexByte(name, 0) >= 0 {
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[1].IsNULL() {
		data = args[1]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
skip_optional_pos:
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[2].IsNULL() {
		usedforsecurity = PyObject_IsTrue(ts, args[2])
		if usedforsecurity < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	string_ = args[3]
skip_optional_kwonly:
	return_value = _hashlib_new_impl(ts, module, name, data, usedforsecurity, string_)

exit:
	return return_value
}

func _hashlib_new_impl(ts *ThreadState, module Value, name string, data Value,
	usedforsecurity int, string_ Value) Value {
	return CALL_HASHLIB_NEW(ts, module, name, data, string_, usedforsecurity)
}

// hashopenssl_constructor is one of the functions openssl_md5 ...
// openssl_shake_256 (clinic's _HASHLIB_OPENSSL_MD5_METHODDEF and the
// others): the name of the digest, and the docstring of the function.
type hashopenssl_constructor struct {
	name string // the digest, as the module names it
	desc string // "a md5 hash object", ...
}

var hashopenssl_constructors = []hashopenssl_constructor{
	{"md5", "a md5 hash object"},
	{"sha1", "a sha1 hash object"},
	{"sha224", "a sha224 hash object"},
	{"sha256", "a sha256 hash object"},
	{"sha384", "a sha384 hash object"},
	{"sha512", "a sha512 hash object"},
	{"sha3_224", "a sha3-224 hash object"},
	{"sha3_256", "a sha3-256 hash object"},
	{"sha3_384", "a sha3-384 hash object"},
	{"sha3_512", "a sha3-512 hash object"},
	{"shake_128", "a shake-128 variable hash object"},
	{"shake_256", "a shake-256 variable hash object"},
}

/*[clinic input]
_hashlib.openssl_md5

    data: object(c_default="NULL") = b''
    *
    usedforsecurity: bool = True
    string: object(c_default="NULL") = None

Returns a md5 hash object; optionally initialized with a string

[clinic start generated code]*/

// hashopenssl_constructor_def returns the method definition of
// openssl_<name> (_hashlib.openssl_md5 and the others), which Argument
// Clinic generates once for each.
func hashopenssl_constructor_def(c hashopenssl_constructor) PyMethodDef {
	fname := "openssl_" + c.name
	parser := &_PyArg_Parser{
		keywords: []string{"data", "usedforsecurity", "string"},
		fname:    fname,
	}
	fn := func(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
		return_value := NULL
		nargs := builtinNargs(args, kwnames)
		var argsbuf [3]Value
		noptargs := nargs - 0
		if kwnames != nil {
			noptargs += len(kwnames.ObItem)
		}
		data := NULL
		usedforsecurity := 1
		string_ := NULL

		args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, parser,
			0 /*minpos*/, 1 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
		if args == nil {
			goto exit
		}
		if noptargs == 0 {
			goto skip_optional_pos
		}
		if !args[0].IsNULL() {
			data = args[0]
			noptargs--
			if noptargs == 0 {
				goto skip_optional_pos
			}
		}
	skip_optional_pos:
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
		if !args[1].IsNULL() {
			usedforsecurity = PyObject_IsTrue(ts, args[1])
			if usedforsecurity < 0 {
				goto exit
			}
			noptargs--
			if noptargs == 0 {
				goto skip_optional_kwonly
			}
		}
		string_ = args[2]
	skip_optional_kwonly:
		return_value = CALL_HASHLIB_NEW(ts, module, c.name, data, string_, usedforsecurity)

	exit:
		return return_value
	}
	// Argument Clinic wraps the signature of the longer names.
	sig := fname + "($module, /, data=b'', *, usedforsecurity=True, string=None)\n"
	if len(fname) >= len("openssl_sha224") {
		sig = fname + "($module, /, data=b'', *, usedforsecurity=True,\n" +
			strings.Repeat(" ", len(fname)+1) + "string=None)\n"
	}
	doc := sig +
		"--\n" +
		"\n" +
		"Returns " + c.desc + "; optionally initialized with a string"
	return PyMethodDef{MlName: fname, MlMeth: methFastcallKw(fn), MlFlags: METH_FASTCALL | METH_KEYWORDS, MlDoc: doc}
}

/*[clinic input]
_hashlib.pbkdf2_hmac as pbkdf2_hmac

    hash_name: str
    password: Py_buffer
    salt: Py_buffer
    iterations: long
    dklen as dklen_obj: object = None

Password based key derivation function 2 (PKCS #5 v2.0) with HMAC as pseudorandom function.
[clinic start generated code]*/

const pbkdf2_hmac__doc__ = "pbkdf2_hmac($module, /, hash_name, password, salt, iterations,\n" +
	"            dklen=None)\n" +
	"--\n" +
	"\n" +
	"Password based key derivation function 2 (PKCS #5 v2.0) with HMAC as pseudorandom function."

var pbkdf2_hmac__parser = _PyArg_Parser{
	keywords: []string{"hash_name", "password", "salt", "iterations", "dklen"},
	fname:    "pbkdf2_hmac",
}

// pbkdf2_hmac is the parsing of pbkdf2_hmac()'s arguments that Argument
// Clinic generates.
func pbkdf2_hmac(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [5]Value
	noptargs := nargs - 4
	if kwnames != nil {
		noptargs += len(kwnames.ObItem)
	}
	var hash_name string
	var password Py_buffer
	var salt Py_buffer
	var iterations int64
	dklen_obj := Py_None

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &pbkdf2_hmac__parser,
		4 /*minpos*/, 5 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if args == nil {
		goto exit
	}
	if !PyUnicode_Check(args[0]) {
		_PyArg_BadArgument(ts, "pbkdf2_hmac", "argument 'hash_name'", "str", args[0])
		goto exit
	}
	{
		var ok bool
		hash_name, ok = PyUnicode_AsUTF8AndCheck(ts, asStr(args[0]))
		if !ok {
			goto exit
		}
		if strings.IndexByte(hash_name, 0) >= 0 {
			PyErr_SetString(ts, PyExc_ValueError, "embedded null character")
			goto exit
		}
	}
	if PyObject_GetBuffer(ts, args[1], &password, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[2], &salt, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	iterations = PyLong_AsLong(ts, args[3])
	if iterations == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	dklen_obj = args[4]
skip_optional_pos:
	return_value = pbkdf2_hmac_impl(ts, module, hash_name, &password, &salt, iterations, dklen_obj)

exit:
	/* Cleanup for password */
	if !password.Obj.IsNULL() {
		PyBuffer_Release(ts, &password)
	}
	/* Cleanup for salt */
	if !salt.Obj.IsNULL() {
		PyBuffer_Release(ts, &salt)
	}

	return return_value
}

func pbkdf2_hmac_impl(ts *ThreadState, module Value, hash_name string,
	password, salt *Py_buffer, iterations int64, dklen_obj Value) Value {
	key_obj := NULL
	var dklen int64

	digest := py_digest_by_name(ts, module, hash_name)
	if digest == nil {
		goto end
	}

	if password.Len > hashopenssl_INT_MAX {
		PyErr_SetString(ts, PyExc_OverflowError,
			"password is too long.")
		goto end
	}

	if salt.Len > hashopenssl_INT_MAX {
		PyErr_SetString(ts, PyExc_OverflowError,
			"salt is too long.")
		goto end
	}

	if iterations < 1 {
		PyErr_SetString(ts, PyExc_ValueError,
			"iteration value must be greater than 0.")
		goto end
	}
	if iterations > hashopenssl_INT_MAX {
		PyErr_SetString(ts, PyExc_OverflowError,
			"iteration value is too great.")
		goto end
	}

	if Is(dklen_obj, Py_None) {
		dklen = int64(digest.size) // EVP_MD_size(digest)
	} else {
		dklen = PyLong_AsLong(ts, dklen_obj)
		if dklen == -1 && PyErr_Occurred(ts) != nil {
			goto end
		}
	}
	if dklen < 1 {
		PyErr_SetString(ts, PyExc_ValueError,
			"key length must be greater than 0.")
		goto end
	}
	if dklen > hashopenssl_INT_MAX {
		/* INT_MAX is always smaller than dkLen max (2^32 - 1) * hLen */
		PyErr_SetString(ts, PyExc_OverflowError,
			"key length is too great.")
		goto end
	}

	if digest.xof {
		// PKCS5_PBKDF2_HMAC fails: the provider does not take a XOF.
		raise_ssl_error(ts, PyExc_ValueError, hashopenssl_err_xof, "")
		goto end
	}
	if allocTooLarge(int(dklen)) {
		return PyErr_NoMemory(ts)
	}

	{
		var key []byte
		var err error
		stop := kdfStop(ts)            // orochi: a Run's cancellation ends it (scrypt.go)
		_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
		key, err = pbkdf2Key(digest.newHash, string(password.Buf[:password.Len]),
			salt.Buf[:salt.Len], int(iterations), int(dklen), stop)
		PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS

		if err == errKDFStopped {
			if PyErr_CheckSignals(ts) == 0 {
				return pbkdf2_hmac_impl(ts, module, hash_name, password, salt, iterations, dklen_obj)
			}
			goto end
		}
		if err != nil {
			notify_ssl_error_occurred_in(ts, "PKCS5_PBKDF2_HMAC")
			goto end
		}
		key_obj = bytesFromSlice(key)
	}

end:
	return key_obj
}

/*[clinic input]
_hashlib.scrypt

    password: Py_buffer
    *
    salt: Py_buffer
    n: unsigned_long
    r: unsigned_long
    p: unsigned_long
    maxmem: long = 0
    dklen: long = 64


scrypt password-based key derivation function.
[clinic start generated code]*/

const _hashlib_scrypt__doc__ = "scrypt($module, /, password, *, salt, n, r, p, maxmem=0, dklen=64)\n" +
	"--\n" +
	"\n" +
	"scrypt password-based key derivation function."

var _hashlib_scrypt__parser = _PyArg_Parser{
	keywords: []string{"password", "salt", "n", "r", "p", "maxmem", "dklen"},
	fname:    "scrypt",
}

// _hashlib_scrypt is the parsing of scrypt()'s arguments that Argument
// Clinic generates.
func _hashlib_scrypt(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [7]Value
	noptargs := nargs - 5
	if kwnames != nil {
		noptargs += len(kwnames.ObItem)
	}
	var password Py_buffer
	var salt Py_buffer
	var n, r, p uint64
	var maxmem int64 = 0
	var dklen int64 = 64

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_hashlib_scrypt__parser,
		1 /*minpos*/, 1 /*maxpos*/, 4 /*minkw*/, false /*varpos*/, argsbuf[:])
	if args == nil {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[0], &password, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[1], &salt, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	if _PyLong_UnsignedLong_Converter(ts, args[2], &n) == 0 {
		goto exit
	}
	if _PyLong_UnsignedLong_Converter(ts, args[3], &r) == 0 {
		goto exit
	}
	if _PyLong_UnsignedLong_Converter(ts, args[4], &p) == 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !args[5].IsNULL() {
		maxmem = PyLong_AsLong(ts, args[5])
		if maxmem == -1 && PyErr_Occurred(ts) != nil {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	dklen = PyLong_AsLong(ts, args[6])
	if dklen == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
skip_optional_kwonly:
	return_value = _hashlib_scrypt_impl(ts, module, &password, &salt, n, r, p, maxmem, dklen)

exit:
	/* Cleanup for password */
	if !password.Obj.IsNULL() {
		PyBuffer_Release(ts, &password)
	}
	/* Cleanup for salt */
	if !salt.Obj.IsNULL() {
		PyBuffer_Release(ts, &salt)
	}

	return return_value
}

func _hashlib_scrypt_impl(ts *ThreadState, module Value, password, salt *Py_buffer,
	n, r, p uint64, maxmem, dklen int64) Value {
	if password.Len > hashopenssl_INT_MAX {
		PyErr_SetString(ts, PyExc_OverflowError,
			"password is too long")
		return NULL
	}

	if salt.Len > hashopenssl_INT_MAX {
		PyErr_SetString(ts, PyExc_OverflowError,
			"salt is too long")
		return NULL
	}

	if n < 2 || n&(n-1) != 0 {
		PyErr_SetString(ts, PyExc_ValueError,
			"n must be a power of 2")
		return NULL
	}

	if maxmem < 0 || maxmem > hashopenssl_INT_MAX {
		PyErr_Format(ts, PyExc_ValueError,
			"maxmem must be positive and at most %d",
			hashopenssl_INT_MAX)
		return NULL
	}

	if dklen < 1 || dklen > hashopenssl_INT_MAX {
		PyErr_Format(ts, PyExc_ValueError,
			"dklen must be at least 1 and at most %d",
			hashopenssl_INT_MAX)
		return NULL
	}

	/* let OpenSSL validate the rest */
	if reason := scryptCheck(n, r, p, uint64(maxmem)); reason != "" {
		if reason == scryptInvalid {
			raise_ssl_error(ts, PyExc_ValueError, "",
				"invalid parameter combination for n, r, p, and maxmem")
		} else {
			raise_ssl_error(ts, PyExc_ValueError, "[digital envelope routines] "+reason, "")
		}
		return NULL
	}
	if allocTooLarge(int(dklen)) {
		return PyErr_NoMemory(ts)
	}

	// The parameters are valid: N*r*128 bytes of V fit in maxmem (INT_MAX),
	// and r and p are small.
	var key []byte
	var err error
	for {
		stop := kdfStop(ts)            // orochi: a Run's cancellation ends it (scrypt.go)
		_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
		key, err = scryptKey(password.Buf[:password.Len], salt.Buf[:salt.Len],
			int(n), int(r), int(p), int(dklen), stop)
		PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
		if err != errKDFStopped {
			break
		}
		if PyErr_CheckSignals(ts) != 0 {
			return NULL
		}
		// The interrupt waits for the end of the import lock: begin again.
	}

	if err != nil {
		notify_ssl_error_occurred_in(ts, "EVP_PBE_scrypt")
		return NULL
	}
	return bytesFromSlice(key)
}

/* Fast HMAC for hmac.digest()
 */

/*[clinic input]
_hashlib.hmac_digest as _hashlib_hmac_singleshot

    key: Py_buffer
    msg: Py_buffer
    digest: object

Single-shot HMAC.
[clinic start generated code]*/

const _hashlib_hmac_singleshot__doc__ = "hmac_digest($module, /, key, msg, digest)\n" +
	"--\n" +
	"\n" +
	"Single-shot HMAC."

var _hashlib_hmac_singleshot__parser = _PyArg_Parser{
	keywords: []string{"key", "msg", "digest"},
	fname:    "hmac_digest",
}

// _hashlib_hmac_singleshot is the parsing of hmac_digest()'s arguments that
// Argument Clinic generates.
func _hashlib_hmac_singleshot(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	var key Py_buffer
	var msg Py_buffer
	var digest Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_hashlib_hmac_singleshot__parser,
		3 /*minpos*/, 3 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if args == nil {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[0], &key, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[1], &msg, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	digest = args[2]
	return_value = _hashlib_hmac_singleshot_impl(ts, module, &key, &msg, digest)

exit:
	/* Cleanup for key */
	if !key.Obj.IsNULL() {
		PyBuffer_Release(ts, &key)
	}
	/* Cleanup for msg */
	if !msg.Obj.IsNULL() {
		PyBuffer_Release(ts, &msg)
	}

	return return_value
}

func _hashlib_hmac_singleshot_impl(ts *ThreadState, module Value, key, msg *Py_buffer,
	digest Value) Value {
	if key.Len > hashopenssl_INT_MAX {
		PyErr_SetString(ts, PyExc_OverflowError,
			"key is too long.")
		return NULL
	}
	if msg.Len > hashopenssl_INT_MAX {
		PyErr_SetString(ts, PyExc_OverflowError,
			"msg is too long.")
		return NULL
	}

	evp := py_digest_by_digestmod(ts, module, digest)
	if evp == nil {
		return NULL
	}
	if evp.xof {
		// HMAC() fails for a XOF: use a better default error message.
		raise_unsupported_algorithm_error(ts, module, digest)
		return NULL
	}

	var md []byte
	_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
	mac := hmac.New(evp.newHash, key.Buf[:key.Len])
	mac.Write(msg.Buf[:msg.Len])
	md = mac.Sum(nil)
	PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS

	return bytesFromSlice(md)
}

/* OpenSSL-based HMAC implementation
 */

/*[clinic input]
_hashlib.hmac_new

    key: Py_buffer
    msg as msg_obj: object(c_default="NULL") = b''
    digestmod: object(c_default="NULL") = None

Return a new hmac object.
[clinic start generated code]*/

const _hashlib_hmac_new__doc__ = "hmac_new($module, /, key, msg=b'', digestmod=None)\n" +
	"--\n" +
	"\n" +
	"Return a new hmac object."

var _hashlib_hmac_new__parser = _PyArg_Parser{
	keywords: []string{"key", "msg", "digestmod"},
	fname:    "hmac_new",
}

// _hashlib_hmac_new is the parsing of hmac_new()'s arguments that Argument
// Clinic generates.
func _hashlib_hmac_new(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := nargs - 1
	if kwnames != nil {
		noptargs += len(kwnames.ObItem)
	}
	var key Py_buffer
	msg_obj := NULL
	digestmod := NULL

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_hashlib_hmac_new__parser,
		1 /*minpos*/, 3 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if args == nil {
		goto exit
	}
	if PyObject_GetBuffer(ts, args[0], &key, PyBUF_SIMPLE) != 0 {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !args[1].IsNULL() {
		msg_obj = args[1]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
	digestmod = args[2]
skip_optional_pos:
	return_value = _hashlib_hmac_new_impl(ts, module, &key, msg_obj, digestmod)

exit:
	/* Cleanup for key */
	if !key.Obj.IsNULL() {
		PyBuffer_Release(ts, &key)
	}

	return return_value
}

func _hashlib_hmac_new_impl(ts *ThreadState, module Value, key *Py_buffer, msg_obj, digestmod Value) Value {
	if key.Len > hashopenssl_INT_MAX {
		PyErr_SetString(ts, PyExc_OverflowError,
			"key is too long.")
		return NULL
	}

	if digestmod.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError,
			"Missing required parameter 'digestmod'.")
		return NULL
	}

	digest := py_digest_by_digestmod(ts, module, digestmod)
	if digest == nil {
		return NULL
	}

	// HMAC_Init_ex fails for a XOF: use a better default error message.
	if digest.xof {
		raise_unsupported_algorithm_error(ts, module, digestmod)
		return NULL
	}

	self := &HMACobject{Object: Object{ObType: &HMACtype}} // PyObject_New(HMACobject, state->HMACtype)
	self.algo = digest
	self.h = hashopenssl_hmac_new(digest, key.Buf[:key.Len])
	HASHLIB_INIT_MUTEX(&self.hashlib_mutex)

	if !msg_obj.IsNULL() && !Is(msg_obj, Py_None) {
		if !_hmac_update(ts, self, msg_obj) {
			return NULL
		}
	}
	return valueOf(self)
}

/* helper functions */

// locked_HMAC_CTX_copy returns a copy of the HMAC state of self, or nil.
func locked_HMAC_CTX_copy(ts *ThreadState, self *HMACobject) *hashopenssl_hmac {
	ENTER_HASHLIB(ts, &self.hashlib_mutex)
	defer LEAVE_HASHLIB(&self.hashlib_mutex)
	return self.h.clone()
}

// _hmac_update updates the HMAC of self with the bytes-like obj. It returns
// false with an exception set.
func _hmac_update(ts *ThreadState, self *HMACobject, obj Value) bool {
	var view Py_buffer

	if GET_BUFFER_VIEW_OR_ERROR(ts, obj, &view) < 0 { // GET_BUFFER_VIEW_OR_ERROR(obj, &view, return 0)
		return false
	}

	if !self.use_mutex && view.Len >= HASHLIB_GIL_MINSIZE {
		self.use_mutex = true
	}
	if self.use_mutex {
		_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
		// orochi: no thread state is attached here (C: no current one).
		PyMutex_LockFlags(ts, &self.mutex, _PY_LOCK_DETACHED)
		self.h.Write(view.Buf[:view.Len])
		PyMutex_Unlock(&self.mutex)
		PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
	} else {
		self.h.Write(view.Buf[:view.Len])
	}

	PyBuffer_Release(ts, &view)
	return true
}

/*[clinic input]
_hashlib.HMAC.copy

Return a copy ("clone") of the HMAC object.
[clinic start generated code]*/

const _hashlib_HMAC_copy__doc__ = "copy($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a copy (\"clone\") of the HMAC object."

func _hashlib_HMAC_copy(ts *ThreadState, self Value) Value {
	return _hashlib_HMAC_copy_impl(ts, _HMACobject_CAST(self))
}

func _hashlib_HMAC_copy_impl(ts *ThreadState, self *HMACobject) Value {
	ctx := locked_HMAC_CTX_copy(ts, self)
	if ctx == nil {
		notify_ssl_error_occurred_in(ts, "EVP_MAC_CTX_dup")
		return NULL
	}

	retval := &HMACobject{Object: Object{ObType: self.ObType}} // PyObject_New(HMACobject, Py_TYPE(self))
	retval.algo = self.algo
	retval.h = ctx
	HASHLIB_INIT_MUTEX(&retval.hashlib_mutex)

	return valueOf(retval)
}

// orochi: _hmac_dealloc disappears (see the header).

// _hmac_repr is the repr of an HMAC object.
func _hmac_repr(ts *ThreadState, op Value) Value {
	self := _HMACobject_CAST(op)
	digest_name := py_digest_name(self.algo)
	if digest_name.IsNULL() {
		return NULL
	}
	return PyUnicode_FromFormat(ts, "<%U HMAC object @ %p>", digest_name, op)
}

/*[clinic input]
_hashlib.HMAC.update
    msg: object

Update the HMAC object with msg.
[clinic start generated code]*/

const _hashlib_HMAC_update__doc__ = "update($self, /, msg)\n" +
	"--\n" +
	"\n" +
	"Update the HMAC object with msg."

var _hashlib_HMAC_update__parser = _PyArg_Parser{
	keywords: []string{"msg"},
	fname:    "update",
}

// _hashlib_HMAC_update is the parsing of update()'s arguments that Argument
// Clinic generates.
func _hashlib_HMAC_update(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var msg Value

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_hashlib_HMAC_update__parser,
		1 /*minpos*/, 1 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if args == nil {
		goto exit
	}
	msg = args[0]
	return_value = _hashlib_HMAC_update_impl(ts, _HMACobject_CAST(self), msg)

exit:
	return return_value
}

func _hashlib_HMAC_update_impl(ts *ThreadState, self *HMACobject, msg Value) Value {
	if !_hmac_update(ts, self, msg) {
		return NULL
	}
	return Py_None
}

// _hmac_digest returns the digest of the data hashed into self so far, or nil.
func _hmac_digest(ts *ThreadState, self *HMACobject) []byte {
	ENTER_HASHLIB(ts, &self.hashlib_mutex)
	digest := self.h.Sum() // HMAC_Final of a copy of the context
	LEAVE_HASHLIB(&self.hashlib_mutex)
	if digest == nil {
		notify_ssl_error_occurred_in(ts, "EVP_MAC_final")
		return nil
	}
	return digest
}

/*[clinic input]
_hashlib.HMAC.digest
Return the digest of the bytes passed to the update() method so far.
[clinic start generated code]*/

const _hashlib_HMAC_digest__doc__ = "digest($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the digest of the bytes passed to the update() method so far."

func _hashlib_HMAC_digest(ts *ThreadState, self Value) Value {
	return _hashlib_HMAC_digest_impl(ts, _HMACobject_CAST(self))
}

func _hashlib_HMAC_digest_impl(ts *ThreadState, self *HMACobject) Value {
	digest := _hmac_digest(ts, self)
	if digest == nil {
		return NULL
	}
	return bytesFromSlice(digest)
}

/*[clinic input]
_hashlib.HMAC.hexdigest

Return hexadecimal digest of the bytes passed to the update() method so far.

This may be used to exchange the value safely in email or other
non-binary environments.
[clinic start generated code]*/

const _hashlib_HMAC_hexdigest__doc__ = "hexdigest($self, /)\n" +
	"--\n" +
	"\n" +
	"Return hexadecimal digest of the bytes passed to the update() method so far.\n" +
	"\n" +
	"This may be used to exchange the value safely in email or other\n" +
	"non-binary environments."

func _hashlib_HMAC_hexdigest(ts *ThreadState, self Value) Value {
	return _hashlib_HMAC_hexdigest_impl(ts, _HMACobject_CAST(self))
}

func _hashlib_HMAC_hexdigest_impl(ts *ThreadState, self *HMACobject) Value {
	digest := _hmac_digest(ts, self)
	if digest == nil {
		return NULL
	}
	return _Py_strhex(ts, digest)
}

// _hashlib_hmac_get_digest_size is the getter of digest_size of an HMAC.
func _hashlib_hmac_get_digest_size(ts *ThreadState, op Value, closure any) Value {
	self := _HMACobject_CAST(op)
	return PyLong_FromLong(int64(self.algo.size))
}

// _hashlib_hmac_get_block_size is the getter of block_size of an HMAC.
func _hashlib_hmac_get_block_size(ts *ThreadState, op Value, closure any) Value {
	self := _HMACobject_CAST(op)
	return PyLong_FromLong(int64(self.algo.block_size))
}

// _hashlib_hmac_get_name is the getter of name of an HMAC.
func _hashlib_hmac_get_name(ts *ThreadState, op Value, closure any) Value {
	self := _HMACobject_CAST(op)
	return PyUnicode_FromFormat(ts, "hmac-%U", py_digest_name(self.algo))
}

// HMAC_methods are the methods of _hashlib.HMAC.
var HMAC_methods = []PyMethodDef{
	{MlName: "update", MlMeth: methFastcallKw(_hashlib_HMAC_update), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _hashlib_HMAC_update__doc__},
	{MlName: "digest", MlMeth: methNoargs(_hashlib_HMAC_digest), MlFlags: METH_NOARGS,
		MlDoc: _hashlib_HMAC_digest__doc__},
	{MlName: "hexdigest", MlMeth: methNoargs(_hashlib_HMAC_hexdigest), MlFlags: METH_NOARGS,
		MlDoc: _hashlib_HMAC_hexdigest__doc__},
	{MlName: "copy", MlMeth: methNoargs(_hashlib_HMAC_copy), MlFlags: METH_NOARGS,
		MlDoc: _hashlib_HMAC_copy__doc__},
}

// HMAC_getset are the getters of _hashlib.HMAC.
var HMAC_getset = []PyGetSetDef{
	{Name: "digest_size", Get: _hashlib_hmac_get_digest_size},
	{Name: "block_size", Get: _hashlib_hmac_get_block_size},
	{Name: "name", Get: _hashlib_hmac_get_name},
}

const hmactype_doc = "The object used to calculate HMAC of a message.\n" +
	"\n" +
	"Methods:\n" +
	"\n" +
	"update() -- updates the current digest with an additional string\n" +
	"digest() -- return the current digest value\n" +
	"hexdigest() -- return the current digest as a string of hexadecimal digits\n" +
	"copy() -- return a copy of the current hash object\n" +
	"\n" +
	"Attributes:\n" +
	"\n" +
	"name -- the name, including the hash algorithm used by this object\n" +
	"digest_size -- number of bytes in digest() output\n"

// HMACtype is _hashlib.HMAC (CPython's HMACtype_slots and HMACtype_spec;
// orochi: a static type, see the header).
var HMACtype TypeObject

/* Ask OpenSSL for a list of supported ciphers, filling in a Python set. */

// hashlib_md_meth_names adds openssl_md_meth_names, the frozenset of the
// names of the digests, to the module (C asks OpenSSL for the digests of its
// providers: the digests of the module's table).
func hashlib_md_meth_names(ts *ThreadState, module Value) int {
	set := PyFrozenSet_New(ts, NULL)
	if set.IsNULL() {
		return -1
	}
	for _, h := range py_hashes {
		py_name := py_digest_name(h)
		if PySet_Add(ts, set, py_name) != 0 {
			return -1
		}
	}
	return PyModule_Add(ts, module, "openssl_md_meth_names", set)
}

/*[clinic input]
_hashlib.get_fips_mode -> int

Determine the OpenSSL FIPS mode of operation.

For OpenSSL 3.0.0 and newer it returns the state of the default provider
in the default OSSL context. It's not quite the same as FIPS_mode() but
good enough for unittests.

Effectively any non-zero return value indicates FIPS mode;
values other than 1 may have additional significance.
[clinic start generated code]*/

const _hashlib_get_fips_mode__doc__ = "get_fips_mode($module, /)\n" +
	"--\n" +
	"\n" +
	"Determine the OpenSSL FIPS mode of operation.\n" +
	"\n" +
	"For OpenSSL 3.0.0 and newer it returns the state of the default provider\n" +
	"in the default OSSL context. It's not quite the same as FIPS_mode() but\n" +
	"good enough for unittests.\n" +
	"\n" +
	"Effectively any non-zero return value indicates FIPS mode;\n" +
	"values other than 1 may have additional significance."

func _hashlib_get_fips_mode(ts *ThreadState, module Value) Value {
	return_value := NULL

	_return_value := _hashlib_get_fips_mode_impl(ts, module)
	if _return_value == -1 && PyErr_Occurred(ts) != nil {
		goto exit
	}
	return_value = PyLong_FromLong(int64(_return_value))

exit:
	return return_value
}

func _hashlib_get_fips_mode_impl(ts *ThreadState, module Value) int {
	// EVP_default_properties_is_fips_enabled(NULL): orochi has no FIPS
	// provider.
	return 0
}

// hashopenssl_tscmp compares a and b, in the time that depends on the length of b.
func hashopenssl_tscmp(a, b []byte, len_a, len_b int) int {
	/* loop count depends on length of b. Might leak very little timing
	 * information if sizes are different.
	 */
	length := len_b
	left := a
	right := b
	result := 0

	if len_a != length {
		left = b
		result = 1
	}

	// CRYPTO_memcmp
	if subtle.ConstantTimeCompare(left[:length], right[:length]) != 1 {
		result |= 1
	}

	if result == 0 {
		return 1
	}
	return 0
}

/* NOTE: Keep in sync with _operator.c implementation. */

/*[clinic input]
_hashlib.compare_digest

    a: object
    b: object
    /

Return 'a == b'.

This function uses an approach designed to prevent
timing analysis, making it appropriate for cryptography.

a and b must both be of the same type: either str (ASCII only),
or any bytes-like object.

Note: If a and b are of different lengths, or if an error occurs,
a timing attack could theoretically reveal information about the
types and lengths of a and b--but not their values.
[clinic start generated code]*/

const _hashlib_compare_digest__doc__ = "compare_digest($module, a, b, /)\n" +
	"--\n" +
	"\n" +
	"Return 'a == b'.\n" +
	"\n" +
	"This function uses an approach designed to prevent\n" +
	"timing analysis, making it appropriate for cryptography.\n" +
	"\n" +
	"a and b must both be of the same type: either str (ASCII only),\n" +
	"or any bytes-like object.\n" +
	"\n" +
	"Note: If a and b are of different lengths, or if an error occurs,\n" +
	"a timing attack could theoretically reveal information about the\n" +
	"types and lengths of a and b--but not their values."

func _hashlib_compare_digest(ts *ThreadState, module Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)

	if !_PyArg_CheckPositional(ts, "compare_digest", nargs, 2, 2) {
		goto exit
	}
	return_value = _hashlib_compare_digest_impl(ts, module, args[0], args[1])

exit:
	return return_value
}

func _hashlib_compare_digest_impl(ts *ThreadState, module, a, b Value) Value {
	var rc int

	/* ASCII unicode string */
	if PyUnicode_Check(a) && PyUnicode_Check(b) {
		if !PyUnicode_IS_ASCII(asStr(a)) || !PyUnicode_IS_ASCII(asStr(b)) {
			PyErr_SetString(ts, PyExc_TypeError,
				"comparing strings with non-ASCII characters is "+
					"not supported")
			return NULL
		}

		rc = hashopenssl_tscmp(PyUnicode_DATA(asStr(a)),
			PyUnicode_DATA(asStr(b)),
			PyUnicode_GET_LENGTH(asStr(a)),
			PyUnicode_GET_LENGTH(asStr(b)))
	} else {
		/* fallback to buffer interface for bytes, bytearray and other */
		var view_a Py_buffer
		var view_b Py_buffer

		if !PyObject_CheckBuffer(a) && !PyObject_CheckBuffer(b) {
			PyErr_Format(ts, PyExc_TypeError,
				"unsupported operand types(s) or combination of types: "+
					"'%.100s' and '%.100s'",
				Py_TYPE(a).TpName, Py_TYPE(b).TpName)
			return NULL
		}

		if PyObject_GetBuffer(ts, a, &view_a, PyBUF_SIMPLE) == -1 {
			return NULL
		}
		if view_a.Ndim > 1 {
			PyErr_SetString(ts, PyExc_BufferError,
				"Buffer must be single dimension")
			PyBuffer_Release(ts, &view_a)
			return NULL
		}

		if PyObject_GetBuffer(ts, b, &view_b, PyBUF_SIMPLE) == -1 {
			PyBuffer_Release(ts, &view_a)
			return NULL
		}
		if view_b.Ndim > 1 {
			PyErr_SetString(ts, PyExc_BufferError,
				"Buffer must be single dimension")
			PyBuffer_Release(ts, &view_a)
			PyBuffer_Release(ts, &view_b)
			return NULL
		}

		rc = hashopenssl_tscmp(view_a.Buf, view_b.Buf, view_a.Len, view_b.Len)

		PyBuffer_Release(ts, &view_a)
		PyBuffer_Release(ts, &view_b)
	}

	return PyBool_FromLong(rc != 0)
}

/* List of functions exported by this module */

// EVP_functions are the functions of the _hashlib module.
var EVP_functions = func() []PyMethodDef {
	defs := []PyMethodDef{
		{MlName: "new", MlMeth: methFastcallKw(_hashlib_new), MlFlags: METH_FASTCALL | METH_KEYWORDS,
			MlDoc: _hashlib_new__doc__},
		{MlName: "pbkdf2_hmac", MlMeth: methFastcallKw(pbkdf2_hmac), MlFlags: METH_FASTCALL | METH_KEYWORDS,
			MlDoc: pbkdf2_hmac__doc__},
		{MlName: "scrypt", MlMeth: methFastcallKw(_hashlib_scrypt), MlFlags: METH_FASTCALL | METH_KEYWORDS,
			MlDoc: _hashlib_scrypt__doc__},
		{MlName: "get_fips_mode", MlMeth: methNoargs(_hashlib_get_fips_mode), MlFlags: METH_NOARGS,
			MlDoc: _hashlib_get_fips_mode__doc__},
		{MlName: "compare_digest", MlMeth: methFastcall(_hashlib_compare_digest), MlFlags: METH_FASTCALL,
			MlDoc: _hashlib_compare_digest__doc__},
		{MlName: "hmac_digest", MlMeth: methFastcallKw(_hashlib_hmac_singleshot), MlFlags: METH_FASTCALL | METH_KEYWORDS,
			MlDoc: _hashlib_hmac_singleshot__doc__},
		{MlName: "hmac_new", MlMeth: methFastcallKw(_hashlib_hmac_new), MlFlags: METH_FASTCALL | METH_KEYWORDS,
			MlDoc: _hashlib_hmac_new__doc__},
	}
	for _, c := range hashopenssl_constructors {
		defs = append(defs, hashopenssl_constructor_def(c))
	}
	return defs
}()

/* Initialize this module. */

// orochi: hashlib_traverse, hashlib_clear and hashlib_free disappear (see
// the header).

/* Py_mod_exec functions */

// hashlib_init_hashtable is C's hashtable of the digests, which orochi
// builds once (py_hashtable).

// hashlib_init_evptype adds the type HASH to the module (orochi: the type
// is static, see the header).
func hashlib_init_evptype(ts *ThreadState, module Value) int {
	if PyModule_AddType(ts, module, &EVPtype) < 0 {
		return -1
	}
	return 0
}

// hashlib_init_evpxoftype adds the type HASHXOF, a subtype of HASH.
func hashlib_init_evpxoftype(ts *ThreadState, module Value) int {
	if PyModule_AddType(ts, module, &EVPXOFtype) < 0 {
		return -1
	}
	return 0
}

// hashlib_init_hmactype adds the type HMAC.
func hashlib_init_hmactype(ts *ThreadState, module Value) int {
	if PyModule_AddType(ts, module, &HMACtype) < 0 {
		return -1
	}
	return 0
}

func hashlib_init_constructors(ts *ThreadState, module Value) int {
	/* Create dict from builtin openssl_hash functions to name
	 * {_hashlib.openssl_sha256: "sha256", ...}
	 */
	state := get_hashlib_state(module)

	mdef := PyModule_GetDef(ts, module)
	if mdef == nil {
		return -1
	}

	state.constructs = PyDict_New()
	if state.constructs.IsNULL() {
		return -1
	}

	for i := range mdef.MMethods {
		fdef := &mdef.MMethods[i]
		if !strings.HasPrefix(fdef.MlName, "openssl_") {
			continue
		}
		name_obj := PyUnicode_FromString(fdef.MlName[8:])
		if name_obj.IsNULL() {
			return -1
		}
		fn := PyObject_GetAttrString(ts, module, fdef.MlName)
		if fn.IsNULL() {
			return -1
		}
		if PyDict_SetItem(ts, state.constructs, fn, name_obj) < 0 {
			return -1
		}
	}

	return PyModule_Add(ts, module, "_constructors",
		PyDictProxy_New(ts, state.constructs))
}

func hashlib_exception(ts *ThreadState, module Value) int {
	state := get_hashlib_state(module)
	state.unsupported_digestmod_error = PyErr_NewException(ts,
		"_hashlib.UnsupportedDigestmodError", typeValue(PyExc_ValueError), nil)
	if state.unsupported_digestmod_error.IsNULL() {
		return -1
	}
	if PyModule_AddObjectRef(ts, module, "UnsupportedDigestmodError",
		state.unsupported_digestmod_error) < 0 {
		return -1
	}
	return 0
}

func hashlib_constants(ts *ThreadState, module Value) int {
	if PyModule_AddIntConstant(ts, module, "_GIL_MINSIZE",
		HASHLIB_GIL_MINSIZE) < 0 {
		return -1
	}
	return 0
}

// hashlib_exec runs the Py_mod_exec functions of the module in the order of
// C's hashlib_slots.
func hashlib_exec(ts *ThreadState, module Value) int {
	// orochi: the state that C allocates with the module (m_size).
	PyModule_SetState(module, &_hashlibstate{})
	for _, f := range []func(*ThreadState, Value) int{
		hashlib_init_evptype,
		hashlib_init_evpxoftype,
		hashlib_init_hmactype,
		hashlib_md_meth_names,
		hashlib_init_constructors,
		hashlib_exception,
		hashlib_constants,
	} {
		if f(ts, module) < 0 {
			return -1
		}
	}
	return 0
}

// _hashlibmodule is the definition of the _hashlib module.
var _hashlibmodule PyModuleDef

// PyInit__hashlib makes the _hashlib module.
func PyInit__hashlib(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_hashlibmodule)
}

func init() {
	const staticFlags = Py_TPFLAGS_DEFAULT | Py_TPFLAGS_DISALLOW_INSTANTIATION | Py_TPFLAGS_IMMUTABLETYPE

	// EVPtype_slots and EVPtype_spec.
	EVPtype = TypeObject{
		TpName:      "_hashlib.HASH",
		specSlots:   true,
		TpBasicsize: 32, // sizeof(EVPobject)
		TpRepr:      EVP_repr,
		TpDoc:       hashtype_doc,
		TpMethods:   EVP_methods,
		TpGetset:    EVP_getseters,
		TpFlags:     staticFlags | Py_TPFLAGS_BASETYPE,
		layout:      layoutOf[EVPobject](0),
	}
	// EVPXOFtype_slots and EVPXOFtype_spec: C makes it with
	// PyType_FromSpecWithBases(&EVPXOFtype_spec, EVPtype).
	EVPXOFtype = TypeObject{
		TpName:      "_hashlib.HASHXOF",
		specSlots:   true,
		TpBasicsize: 32, // sizeof(EVPobject)
		TpBase:      &EVPtype,
		TpDoc:       hashxoftype_doc,
		TpMethods:   EVPXOF_methods,
		TpGetset:    EVPXOF_getseters,
		TpFlags:     staticFlags | Py_TPFLAGS_BASETYPE,
		layout:      layoutOf[EVPobject](0),
	}
	// HMACtype_slots and HMACtype_spec.
	HMACtype = TypeObject{
		TpName:      "_hashlib.HMAC",
		specSlots:   true,
		TpBasicsize: 40, // sizeof(HMACobject)
		TpDoc:       hmactype_doc,
		TpRepr:      _hmac_repr,
		TpMethods:   HMAC_methods,
		TpGetset:    HMAC_getset,
		TpFlags:     staticFlags,
		layout:      layoutOf[HMACobject](0),
	}

	registerStaticType(&EVPtype)
	registerStaticType(&EVPXOFtype)
	registerStaticType(&HMACtype)

	_hashlibmodule = PyModuleDef{
		MName:    "_hashlib",
		MDoc:     "OpenSSL interface for hashlib module",
		MMethods: EVP_functions,
		MExec:    hashlib_exec,
		MSlots:   perInterpreterGILModuleSlots,
	}

	PyImport_AppendInittab("_hashlib", PyInit__hashlib)
}
