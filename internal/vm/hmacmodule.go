// Translates Modules/hmacmodule.c of CPython 3.15.3 with
// Modules/clinic/hmacmodule.c.h: the built-in module _hmac, which hmac falls
// back to when _hashlib does not have the digest (BLAKE2) or is missing.
//
// orochi: how this differs from CPython:
//   - The HMAC of HACL* (Hacl_HMAC.c, Hacl_Streaming_HMAC.c) is
//     hashopenssl_hmac (hashopenssl.go), the two hashes of RFC 2104, over
//     Go's crypto packages and, for BLAKE2, over blake2_hacl.go. The results
//     are the same. HACL*'s update fails with MaximumLengthExceeded past
//     2**61 - 1 bytes in all (2**125 - 1 for some digests), which no program
//     reaches; Go's hashes keep hashing. So the error codes of HACL* and
//     _hacl_convert_errno disappear, except for a hash that cannot be copied
//     (MemoryError, which is not expected; see hashlib_clone).
//   - HMAC_Hash_Kind, narrow_hmac_hash_kind and the detection of the CPU
//     features choose between HACL*'s implementations of BLAKE2, which give
//     the same results; there is one here.
//   - The type _hmac.HMAC is a static type, as the types of the other hash
//     modules are (see md5module.go), so its __flags__ lack
//     Py_TPFLAGS_HEAPTYPE and its __dict__ has no __module__.
//   - The table of the digests (hinfo_table) never changes, so the module
//     objects share one.
//   - The functions compute_md5 ... compute_blake2b_32, whose code
//     HACL_HMAC_COMPUTE_NAMED_DIGEST and Argument Clinic repeat for each
//     digest, are one function per entry of py_hmac_static_hinfo.
//   - Deallocation and GC traversal disappear.

package vm

import (
	"hash"
	"math"
	"strings"
)

// --- Reusable error messages ------------------------------------------------

func hmac_set_invalid_key_length_error(ts *ThreadState) {
	PyErr_Format(ts, PyExc_OverflowError, "key length exceeds %u", uint32(math.MaxUint32))
}

func hmac_set_invalid_msg_length_error(ts *ThreadState) {
	PyErr_Format(ts, PyExc_OverflowError, "message length exceeds %u", uint32(math.MaxUint32))
}

// --- HMAC underlying hash function static information -----------------------

// hmac_blake2b is BLAKE2b with a digest of 64 bytes and no key, as a Go
// hash (HACL*'s Blake2B_32).
type hmac_blake2b struct{ s *Hacl_Hash_Blake2b_state_t }

// hmac_blake2_params are the parameters of a BLAKE2 hash of digest_size
// bytes without a key, salt or personalization, for salts of salt_size bytes.
func hmac_blake2_params(digest_size uint8, salt_size int) *Hacl_Hash_Blake2b_blake2_params {
	return &Hacl_Hash_Blake2b_blake2_params{
		digest_length: digest_size, fanout: 1, depth: 1,
		salt: make([]byte, salt_size), personal: make([]byte, salt_size),
	}
}

func hmac_new_blake2b() hash.Hash {
	h := &hmac_blake2b{}
	h.Reset()
	return h
}

func (h *hmac_blake2b) Write(p []byte) (int, error) {
	n := len(p)
	for uint64(len(p)) > hashlib_UINT32_MAX {
		Hacl_Hash_Blake2b_update(h.s, p, uint32(hashlib_UINT32_MAX))
		p = p[hashlib_UINT32_MAX:]
	}
	Hacl_Hash_Blake2b_update(h.s, p, uint32(len(p)))
	return n, nil
}

func (h *hmac_blake2b) Sum(b []byte) []byte {
	var digest [64]byte
	Hacl_Hash_Blake2b_digest(h.s, digest[:])
	return append(b, digest[:]...)
}

func (h *hmac_blake2b) Reset() {
	h.s = Hacl_Hash_Blake2b_malloc_with_params_and_key(hmac_blake2_params(64, 16), false, nil)
}

func (h *hmac_blake2b) Size() int      { return 64 }
func (h *hmac_blake2b) BlockSize() int { return 128 }

// Clone returns a copy of the state (hash.Cloner).
func (h *hmac_blake2b) Clone() (hash.Cloner, error) {
	return &hmac_blake2b{s: Hacl_Hash_Blake2b_copy(h.s)}, nil
}

// hmac_blake2s is BLAKE2s with a digest of 32 bytes and no key, as a Go
// hash (HACL*'s Blake2S_32).
type hmac_blake2s struct{ s *Hacl_Hash_Blake2s_state_t }

func hmac_new_blake2s() hash.Hash {
	h := &hmac_blake2s{}
	h.Reset()
	return h
}

func (h *hmac_blake2s) Write(p []byte) (int, error) {
	n := len(p)
	for uint64(len(p)) > hashlib_UINT32_MAX {
		Hacl_Hash_Blake2s_update(h.s, p, uint32(hashlib_UINT32_MAX))
		p = p[hashlib_UINT32_MAX:]
	}
	Hacl_Hash_Blake2s_update(h.s, p, uint32(len(p)))
	return n, nil
}

func (h *hmac_blake2s) Sum(b []byte) []byte {
	var digest [32]byte
	Hacl_Hash_Blake2s_digest(h.s, digest[:])
	return append(b, digest[:]...)
}

func (h *hmac_blake2s) Reset() {
	h.s = Hacl_Hash_Blake2s_malloc_with_params_and_key(hmac_blake2_params(32, 8), false, nil)
}

func (h *hmac_blake2s) Size() int      { return 32 }
func (h *hmac_blake2s) BlockSize() int { return 64 }

// Clone returns a copy of the state (hash.Cloner).
func (h *hmac_blake2s) Clone() (hash.Cloner, error) {
	return &hmac_blake2s{s: Hacl_Hash_Blake2s_copy(h.s)}, nil
}

/*
 * HMAC underlying hash function static information.
 */

// py_hmac_hinfo is what the module knows about a digest.
type py_hmac_hinfo struct {
	/*
	 * Name of the hash function used by the HACL* HMAC module.
	 *
	 * This name may differ from the hashlib names. For instance,
	 * SHA-2/224 is named "sha2_224" instead of "sha224" as it is
	 * done by 'hashlib'.
	 */
	name         string
	display_name string // hashlib preferred name (hashlib_name, or else name)
	// algo makes the hash, and has its digest and block sizes.
	algo *hashopenssl_algo
}

/* Static information used to construct the hash table. */
var py_hmac_static_hinfo = []*py_hmac_hinfo{
	/* MD5 */
	{name: "md5", display_name: "md5", algo: py_hashtable["md5"]},
	/* SHA-1 */
	{name: "sha1", display_name: "sha1", algo: py_hashtable["sha1"]},
	/* SHA-2 family */
	{name: "sha2_224", display_name: "sha224", algo: py_hashtable["sha224"]},
	{name: "sha2_256", display_name: "sha256", algo: py_hashtable["sha256"]},
	{name: "sha2_384", display_name: "sha384", algo: py_hashtable["sha384"]},
	{name: "sha2_512", display_name: "sha512", algo: py_hashtable["sha512"]},
	/* SHA-3 family */
	{name: "sha3_224", display_name: "sha3_224", algo: py_hashtable["sha3_224"]},
	{name: "sha3_256", display_name: "sha3_256", algo: py_hashtable["sha3_256"]},
	{name: "sha3_384", display_name: "sha3_384", algo: py_hashtable["sha3_384"]},
	{name: "sha3_512", display_name: "sha3_512", algo: py_hashtable["sha3_512"]},
	/* Blake family */
	{name: "blake2s_32", display_name: "blake2s", algo: &hashopenssl_algo{py_name: "blake2s", size: 32, block_size: 64, newHash: hmac_new_blake2s}},
	{name: "blake2b_32", display_name: "blake2b", algo: &hashopenssl_algo{py_name: "blake2b", size: 64, block_size: 128, newHash: hmac_new_blake2b}},
}

// py_hmac_hinfo_table maps the names of the digests, HACL*'s and hashlib's,
// to their entries (hinfo_table; orochi: see the header).
var py_hmac_hinfo_table = func() map[string]*py_hmac_hinfo {
	table := make(map[string]*py_hmac_hinfo)
	for _, e := range py_hmac_static_hinfo {
		table[e.name] = e
		table[e.display_name] = e
	}
	return table
}()

// --- HMAC module state ------------------------------------------------------

type hmacmodule_state struct {
	unknown_hash_error Value
	/* HMAC object type */
	hmac_type *TypeObject
	/* interned strings */
	str_lower Value
}

func get_hmacmodule_state(module Value) *hmacmodule_state {
	state := asModule(module).mdState // PyModule_GetState(module)
	return state.(*hmacmodule_state)
}

// --- HMAC Object ------------------------------------------------------------

// HMACObject is an _hmac.HMAC object.
type HMACObject struct {
	Object
	// Guard against race conditions during incremental update().
	mutex PyMutex
	// Hash function information
	info *py_hmac_hinfo
	// HMAC HACL* internal state.
	state *hashopenssl_hmac
}

// HMACObject_CAST is the HMACObject that op is.
func HMACObject_CAST(op Value) *HMACObject { return cast[HMACObject](op.O) }

/*
 * Find the corresponding HMAC hash function static information by its name.
 *
 * On error, propagate the exception, set 'info' to NULL and return -1.
 *
 * If no correspondence exists, set 'info' to NULL and return 0.
 * Otherwise, set 'info' to the deduced information and return 1.
 */
func hmac_find_hash_info_by_name(ts *ThreadState, state *hmacmodule_state, name Value) (info *py_hmac_hinfo, rc int) {
	utf8name, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(name))
	if !ok {
		return nil, -1
	}
	if info = hmac_find_hash_info_by_utf8name(utf8name); info != nil {
		return info, 1
	}

	// try to find an alternative using the lowercase name
	lower := PyObject_CallMethodNoArgs(ts, name, state.str_lower)
	if lower.IsNULL() {
		return nil, -1
	}
	if !PyUnicode_Check(lower) { // PyUnicode_AsUTF8
		_ = PyErr_BadArgument(ts)
		return nil, -1
	}
	utf8lower, ok := PyUnicode_AsUTF8AndCheck(ts, asStr(lower))
	if !ok {
		return nil, -1
	}
	if info = hmac_find_hash_info_by_utf8name(utf8lower); info != nil {
		return info, 1
	}
	return nil, 0
}

// hmac_find_hash_info_by_utf8name returns the entry of name, or nil. C
// compares the names with strcmp, so a name ends at its first null character.
func hmac_find_hash_info_by_utf8name(name string) *py_hmac_hinfo {
	name, _, _ = strings.Cut(name, "\x00")
	return py_hmac_hinfo_table[name]
}

/*
 * Find the corresponding HMAC hash function static information.
 *
 * If nothing can be found or if an error occurred, return NULL
 * with an exception set. Otherwise return a non-NULL object.
 */
func hmac_find_hash_info(ts *ThreadState, state *hmacmodule_state, hash_info_ref Value) *py_hmac_hinfo {
	var info *py_hmac_hinfo
	rc := 0
	// NOTE(picnixz): For now, we only support named algorithms.
	// In the future, we need to decide whether 'hashlib.openssl_md5'
	// would make sense as an alias to 'md5' and how to remove OpenSSL.
	if PyUnicode_Check(hash_info_ref) {
		info, rc = hmac_find_hash_info_by_name(ts, state, hash_info_ref)
	}
	if rc < 0 {
		return nil
	}
	if rc == 0 {
		// HASHLIB_UNSUPPORTED_ALGORITHM
		PyErr_Format(ts, asType(state.unknown_hash_error),
			"unsupported hash algorithm %S", hash_info_ref)
		return nil
	}
	return info
}

// --- HMAC object ------------------------------------------------------------

const _hmac_new__doc__ = "new($module, /, key, msg=None, digestmod=None)\n" +
	"--\n" +
	"\n" +
	"Return a new HMAC object."

var _hmac_new__parser = _PyArg_Parser{
	keywords: []string{"key", "msg", "digestmod"},
	fname:    "new",
}

// _hmac_new is the parsing of new()'s arguments that Argument Clinic
// generates.
func _hmac_new(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_hmac_new__parser,
		1 /*minpos*/, 3 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if args == nil {
		return NULL
	}
	// orochi: the arguments that were not given are NULL in args.
	msgobj, hash_info_ref := NULL, NULL
	if len(args) > 1 {
		msgobj = args[1]
	}
	if len(args) > 2 {
		hash_info_ref = args[2]
	}
	return _hmac_new_impl(ts, module, args[0], msgobj, hash_info_ref)
}

func _hmac_new_impl(ts *ThreadState, module, keyobj, msgobj, hash_info_ref Value) Value {
	state := get_hmacmodule_state(module)
	if hash_info_ref.IsNULL() {
		PyErr_SetString(ts, PyExc_TypeError,
			"new() missing 1 required argument 'digestmod'")
		return NULL
	}

	info := hmac_find_hash_info(ts, state, hash_info_ref)
	if info == nil {
		return NULL
	}

	self := &HMACObject{Object: Object{ObType: state.hmac_type}, info: info}
	// Create the HACL* internal state with the given key.
	var key Py_buffer
	if GET_BUFFER_VIEW_OR_ERROR(ts, keyobj, &key) < 0 {
		return NULL
	}
	// Technically speaking, we could hash the key to make it small
	// but it would require to call the hash functions ourselves and
	// not rely on HACL* implementation anymore. As such, we explicitly
	// reject keys that do not fit on 32 bits until HACL* handles them.
	if uint64(key.Len) > math.MaxUint32 {
		PyBuffer_Release(ts, &key)
		hmac_set_invalid_key_length_error(ts)
		return NULL
	}
	self.state = hashopenssl_hmac_new(info.algo, key.Buf[:key.Len])
	PyBuffer_Release(ts, &key)
	// Feed the internal state the initial message if any.
	if !msgobj.IsNULL() && !Is(msgobj, Py_None) {
		var msg Py_buffer
		if GET_BUFFER_VIEW_OR_ERROR(ts, msgobj, &msg) < 0 {
			return NULL
		}
		/* Do not use self->mutex here as this is the constructor
		 * where it is not yet possible to have concurrent access. */
		if msg.Len > HASHLIB_GIL_MINSIZE { // HASHLIB_EXTERNAL_INSTRUCTIONS_UNLOCKED
			_save := PyEval_SaveThread(ts)
			self.state.Write(msg.Buf[:msg.Len])
			PyEval_RestoreThread(_save)
		} else {
			self.state.Write(msg.Buf[:msg.Len])
		}
		PyBuffer_Release(ts, &msg)
	}
	return valueOf(self)
}

const _hmac_HMAC_copy__doc__ = "copy($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a copy (\"clone\") of the HMAC object."

// _hmac_HMAC_copy is copy().
func _hmac_HMAC_copy(ts *ThreadState, op Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	if builtinNargs(args, kwnames) != 0 || (kwnames != nil && len(kwnames.ObItem) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "copy() takes no arguments")
		return NULL
	}
	self := HMACObject_CAST(op)
	copy := &HMACObject{Object: Object{ObType: cls}}

	PyMutex_Lock(ts, &self.mutex) // HASHLIB_ACQUIRE_LOCK
	/* copy hash information */
	copy.info = self.info
	/* copy internal state */
	copy.state = self.state.clone()
	PyMutex_Unlock(&self.mutex) // HASHLIB_RELEASE_LOCK

	if copy.state == nil {
		return PyErr_NoMemory(ts)
	}
	return valueOf(copy)
}

const _hmac_HMAC_update__doc__ = "update($self, /, msg)\n" +
	"--\n" +
	"\n" +
	"Update the HMAC object with the given message."

var _hmac_HMAC_update__parser = _PyArg_Parser{
	keywords: []string{"msg"},
	fname:    "update",
}

// _hmac_HMAC_update is update(msg).
func _hmac_HMAC_update(ts *ThreadState, op Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_hmac_HMAC_update__parser,
		1 /*minpos*/, 1 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if args == nil {
		return NULL
	}
	self := HMACObject_CAST(op)
	var msg Py_buffer
	if GET_BUFFER_VIEW_OR_ERROR(ts, args[0], &msg) < 0 { // GET_BUFFER_VIEW_OR_ERROUT
		return NULL
	}
	if msg.Len > HASHLIB_GIL_MINSIZE { // HASHLIB_EXTERNAL_INSTRUCTIONS_LOCKED
		_save := PyEval_SaveThread(ts)
		// orochi: no thread state is attached here (C: no current one).
		PyMutex_Lock(nil, &self.mutex)
		self.state.Write(msg.Buf[:msg.Len])
		PyMutex_Unlock(&self.mutex)
		PyEval_RestoreThread(_save)
	} else {
		PyMutex_Lock(ts, &self.mutex)
		self.state.Write(msg.Buf[:msg.Len])
		PyMutex_Unlock(&self.mutex)
	}
	PyBuffer_Release(ts, &msg)
	return Py_None
}

/*
 * Compute the HMAC-HASH digest from the internal HACL* state.
 *
 * Return nil with an exception set on failure.
 *
 * Note: this function may raise a MemoryError.
 */
func hmac_digest_compute_locked(ts *ThreadState, self *HMACObject) []byte {
	PyMutex_Lock(ts, &self.mutex)
	digest := self.state.Sum()
	PyMutex_Unlock(&self.mutex)
	if digest == nil {
		_ = PyErr_NoMemory(ts)
	}
	return digest
}

const _hmac_HMAC_digest__doc__ = "digest($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the digest of the bytes passed to the update() method so far.\n" +
	"\n" +
	"This method may raise a MemoryError."

// _hmac_HMAC_digest is digest().
func _hmac_HMAC_digest(ts *ThreadState, op Value) Value {
	digest := hmac_digest_compute_locked(ts, HMACObject_CAST(op))
	if digest == nil {
		return NULL
	}
	return PyBytes_FromStringAndSize(string(digest))
}

const _hmac_HMAC_hexdigest__doc__ = "hexdigest($self, /)\n" +
	"--\n" +
	"\n" +
	"Return hexadecimal digest of the bytes passed to the update() method so far.\n" +
	"\n" +
	"This may be used to exchange the value safely in email or other\n" +
	"non-binary environments.\n" +
	"\n" +
	"This method may raise a MemoryError."

// _hmac_HMAC_hexdigest is hexdigest().
func _hmac_HMAC_hexdigest(ts *ThreadState, op Value) Value {
	digest := hmac_digest_compute_locked(ts, HMACObject_CAST(op))
	if digest == nil {
		return NULL
	}
	return _Py_strhex(ts, digest)
}

func _hmac_HMAC_name_get(ts *ThreadState, op Value, closure any) Value {
	return PyUnicode_FromString("hmac-" + HMACObject_CAST(op).info.display_name)
}

func _hmac_HMAC_block_size_get(ts *ThreadState, op Value, closure any) Value {
	return PyLong_FromUInt32(uint32(HMACObject_CAST(op).info.algo.block_size))
}

func _hmac_HMAC_digest_size_get(ts *ThreadState, op Value, closure any) Value {
	return PyLong_FromUInt32(uint32(HMACObject_CAST(op).info.algo.size))
}

func HMACObject_repr(ts *ThreadState, op Value) Value {
	return PyUnicode_FromFormat(ts, "<%s HMAC object @ %p>", HMACObject_CAST(op).info.display_name, op)
}

var HMACObject_methods = []PyMethodDef{
	{MlName: "copy", MlMeth: methMethod(_hmac_HMAC_copy), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _hmac_HMAC_copy__doc__},
	{MlName: "update", MlMeth: methFastcallKw(_hmac_HMAC_update), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _hmac_HMAC_update__doc__},
	{MlName: "digest", MlMeth: methNoargs(_hmac_HMAC_digest), MlFlags: METH_NOARGS,
		MlDoc: _hmac_HMAC_digest__doc__},
	{MlName: "hexdigest", MlMeth: methNoargs(_hmac_HMAC_hexdigest), MlFlags: METH_NOARGS,
		MlDoc: _hmac_HMAC_hexdigest__doc__},
}

var HMACObject_getsets = []PyGetSetDef{
	{Name: "name", Get: _hmac_HMAC_name_get},
	{Name: "block_size", Get: _hmac_HMAC_block_size_get},
	{Name: "digest_size", Get: _hmac_HMAC_digest_size_get},
}

// HMAC_Type is _hmac.HMAC (HMAC_Type_spec; orochi: a static type, see the
// header).
var HMAC_Type TypeObject

// --- One-shot HMAC-HASH interface -------------------------------------------

const _hmac_compute_digest__doc__ = "compute_digest($module, /, key, msg, digest)\n" +
	"--\n" +
	"\n"

var _hmac_compute_digest__parser = _PyArg_Parser{
	keywords: []string{"key", "msg", "digest"},
	fname:    "compute_digest",
}

// _hmac_compute_digest is compute_digest(key, msg, digest).
func _hmac_compute_digest(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_hmac_compute_digest__parser,
		3 /*minpos*/, 3 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if args == nil {
		return NULL
	}
	info := hmac_find_hash_info(ts, get_hmacmodule_state(module), args[2])
	if info == nil {
		return NULL
	}
	return hmac_compute_named_digest(ts, info, args[0], args[1])
}

/*
 * Obtain a view for 'key' and 'msg', storing it in 'keyview' and 'msgview'.
 *
 * Return 0 on success; otherwise set an exception and return -1.
 *
 * The length of the key and message buffers must not exceed UINT32_MAX,
 * lest an OverflowError is raised. The Python implementation takes care
 * of dispatching to the OpenSSL implementation in this case.
 */
func hmac_get_buffer_views(ts *ThreadState, key Value, keyview *Py_buffer, msg Value, msgview *Py_buffer) int {
	if GET_BUFFER_VIEW_OR_ERROR(ts, key, keyview) < 0 {
		return -1
	}
	if uint64(keyview.Len) > math.MaxUint32 {
		PyBuffer_Release(ts, keyview)
		hmac_set_invalid_key_length_error(ts)
		return -1
	}
	if GET_BUFFER_VIEW_OR_ERROR(ts, msg, msgview) < 0 {
		PyBuffer_Release(ts, keyview)
		return -1
	}
	if uint64(msgview.Len) > math.MaxUint32 {
		PyBuffer_Release(ts, msgview)
		PyBuffer_Release(ts, keyview)
		hmac_set_invalid_msg_length_error(ts)
		return -1
	}
	return 0
}

/*
 * One-shot HMAC-HASH using the given HACL_HID.
 */
func hmac_compute_named_digest(ts *ThreadState, info *py_hmac_hinfo, key, msg Value) Value {
	var keyview, msgview Py_buffer
	if hmac_get_buffer_views(ts, key, &keyview, msg, &msgview) < 0 {
		return NULL
	}
	m := hashopenssl_hmac_new(info.algo, keyview.Buf[:keyview.Len])
	m.Write(msgview.Buf[:msgview.Len])
	// The computation ends here, so its outer hash needs no copy.
	m.outer.Write(m.inner.Sum(nil))
	out := m.outer.Sum(nil)
	PyBuffer_Release(ts, &msgview)
	PyBuffer_Release(ts, &keyview)
	return PyBytes_FromStringAndSize(string(out))
}

// --- HMAC module methods ----------------------------------------------------

// hmacmodule_compute_method is the entry of compute_<name>(key, msg), of the
// digest that py_hmac_static_hinfo calls hacl_name.
func hmacmodule_compute_method(name, hacl_name string) PyMethodDef {
	info := py_hmac_hinfo_table[hacl_name]
	fname := "compute_" + name
	return PyMethodDef{
		MlName: fname,
		MlMeth: methFastcall(func(ts *ThreadState, module Value, args []Value) Value {
			if !_PyArg_CheckPositional(ts, fname, len(args), 2, 2) {
				return NULL
			}
			return hmac_compute_named_digest(ts, info, args[0], args[1])
		}),
		MlFlags: METH_FASTCALL,
		MlDoc:   fname + "($module, key, msg, /)\n--\n\n",
	}
}

var hmacmodule_methods = []PyMethodDef{
	{MlName: "new", MlMeth: methFastcallKw(_hmac_new), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _hmac_new__doc__},
	/* one-shot dispatcher */
	{MlName: "compute_digest", MlMeth: methFastcallKw(_hmac_compute_digest), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _hmac_compute_digest__doc__},
	/* one-shot methods */
	hmacmodule_compute_method("md5", "md5"),
	hmacmodule_compute_method("sha1", "sha1"),
	hmacmodule_compute_method("sha224", "sha2_224"),
	hmacmodule_compute_method("sha256", "sha2_256"),
	hmacmodule_compute_method("sha384", "sha2_384"),
	hmacmodule_compute_method("sha512", "sha2_512"),
	hmacmodule_compute_method("sha3_224", "sha3_224"),
	hmacmodule_compute_method("sha3_256", "sha3_256"),
	hmacmodule_compute_method("sha3_384", "sha3_384"),
	hmacmodule_compute_method("sha3_512", "sha3_512"),
	hmacmodule_compute_method("blake2s_32", "blake2s_32"),
	hmacmodule_compute_method("blake2b_32", "blake2b_32"),
}

// --- HMAC module initialization and finalization functions ------------------

func hmacmodule_exec(ts *ThreadState, module Value) int {
	// orochi: the state that C allocates with the module (m_size).
	state := &hmacmodule_state{}
	PyModule_SetState(module, state)

	state.unknown_hash_error = PyErr_NewException(ts, "_hmac.UnknownHashError", typeValue(PyExc_ValueError), nil)
	if state.unknown_hash_error.IsNULL() {
		return -1
	}
	if PyModule_AddObjectRef(ts, module, "UnknownHashError", state.unknown_hash_error) < 0 {
		return -1
	}
	state.hmac_type = &HMAC_Type // PyType_FromModuleAndSpec(module, &HMAC_Type_spec, NULL)
	if PyModule_AddType(ts, module, state.hmac_type) < 0 {
		return -1
	}
	state.str_lower = PyUnicode_FromString("lower")
	return PyModule_AddIntConstant(ts, module, "_GIL_MINSIZE", HASHLIB_GIL_MINSIZE)
}

var _hmacmodule = PyModuleDef{
	MName:    "_hmac",
	MMethods: hmacmodule_methods,
	MExec:    hmacmodule_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__hmac makes the _hmac module.
func PyInit__hmac(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_hmacmodule)
}

func init() {
	HMAC_Type = TypeObject{
		TpName:      "_hmac.HMAC",
		TpBasicsize: 72, // sizeof(HMACObject)
		TpRepr:      HMACObject_repr,
		TpMethods:   HMACObject_methods,
		TpGetset:    HMACObject_getsets,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_DISALLOW_INSTANTIATION |
			Py_TPFLAGS_IMMUTABLETYPE,
		layout: layoutOf[HMACObject](0),
	}

	registerStaticType(&HMAC_Type)

	PyImport_AppendInittab("_hmac", PyInit__hmac)
}
