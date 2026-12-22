// Translates Modules/sha2module.c of CPython 3.15.3 with
// Modules/clinic/sha2module.c.h: the built-in module _sha2 (SHA-224,
// SHA-256, SHA-384 and SHA-512), which hashlib falls back to when it has no
// _hashlib (hashopenssl.go), and which random imports (from _sha2 import
// sha512).
//
// orochi: how this differs from CPython:
//   - SHA-2 is Go's crypto/sha256 and crypto/sha512, with the same results,
//     in place of HACL*'s Hacl_Hash_SHA2.c: the HACL* functions that the
//     module calls (Hacl_Hash_SHA2_malloc_224, _256, _384, _512, _copy_256,
//     _copy_512, _update_256, _update_512, _digest_256, _digest_512) are
//     defined over them below, where C includes their header. As in HACL*, a
//     SHA-224 state is a 256 state and a SHA-384 state a 512 state; their
//     digest functions write the digest of the state's own function (28 or
//     48 bytes), of which the module returns digestsize bytes, as it returns
//     the first digestsize bytes of HACL*'s. HACL*'s update fails with
//     MaximumLengthExceeded past 2**61 - 1 (256) or 2**125 - 1 (512) bytes
//     in all, an error code that the module ignores (it would take more than
//     a billion years to get there, says the comment of update_256); Go's
//     hashes keep hashing.
//   - The types _sha2.SHA224Type, SHA256Type, SHA384Type and SHA512Type are
//     static types, shared by all interpreters (registerStaticType), with
//     CPython's names, slots, flags, sizes and docstrings. CPython makes
//     them heap types per module object with PyType_FromModuleAndSpec. They
//     stand for those heap types (see specSlots of TypeObject): Python code
//     sees the __flags__ and the __module__ of heap types, but every _sha2
//     module object of every interpreter has the same types. Their Go names
//     are SHA224type, SHA256type, SHA384type and SHA512type, the names of
//     CPython's static types before they became heap types.
//   - The module state (sha2_state) holds those static types. Each module
//     object has one (PyModule_SetState in sha2_exec, where C allocates
//     m_size bytes with the module). _PyType_GetModuleState(cls), which
//     cannot find the module of a static type, is sha2_get_state_by_cls,
//     which returns sha2_static_state, the state that holds the same types.
//   - Deallocation, GC traversal and clearing (SHA2_traverse,
//     SHA256_dealloc, SHA512_dealloc, _sha2_traverse, _sha2_clear,
//     _sha2_free) disappear: Go's collector frees the objects and the hash
//     states.

package vm

import (
	"crypto/sha256"
	"crypto/sha512"
	"hash"
)

/* SHA2 module */

/* This provides an interface to NIST's SHA2 224, 256, 384, & 512 Algorithms */

/* See below for information about the original code this module was
   based upon. Additional work performed by:

   Andrew Kuchling (amk@amk.ca)
   Greg Stein (gstein@lyra.org)
   Trevor Perrin (trevp@trevp.net)
   Jonathan Protzenko (jonathan@protzenko.fr)

   Copyright (C) 2005-2007   Gregory P. Smith (greg@krypto.org)
   Licensed to PSF under a Contributor Agreement.

*/

/* SHA objects */

/*[clinic input]
module _sha2
class SHA256Type "SHA256object *" "&PyType_Type"
class SHA512Type "SHA512object *" "&PyType_Type"
[clinic start generated code]*/

/* The SHA block sizes and maximum message digest sizes, in bytes */

const (
	SHA256_BLOCKSIZE  = 64
	SHA256_DIGESTSIZE = 32
	SHA512_BLOCKSIZE  = 128
	SHA512_DIGESTSIZE = 64
)

/* Our SHA2 implementations defer to the HACL* verified library. */

/* --- _hacl/Hacl_Hash_SHA2.h (orochi: over crypto/sha256, sha512) ------ */

// Hacl_Hash_SHA2_state_t_256 is the state of a SHA-224 or SHA-256
// computation (orochi: a Go hash; see the header).
type Hacl_Hash_SHA2_state_t_256 struct {
	h     hash.Hash
	fresh func() hash.Hash // a new hash of the same function, for hashlib_clone
}

// Hacl_Hash_SHA2_state_t_512 is the state of a SHA-384 or SHA-512
// computation (orochi: a Go hash; see the header).
type Hacl_Hash_SHA2_state_t_512 struct {
	h     hash.Hash
	fresh func() hash.Hash // a new hash of the same function, for hashlib_clone
}

// Hacl_Hash_SHA2_malloc_224 returns the state of a new SHA-224 computation.
func Hacl_Hash_SHA2_malloc_224() *Hacl_Hash_SHA2_state_t_256 {
	return &Hacl_Hash_SHA2_state_t_256{h: sha256.New224(), fresh: sha256.New224}
}

// Hacl_Hash_SHA2_malloc_256 returns the state of a new SHA-256 computation.
func Hacl_Hash_SHA2_malloc_256() *Hacl_Hash_SHA2_state_t_256 {
	return &Hacl_Hash_SHA2_state_t_256{h: sha256.New(), fresh: sha256.New}
}

// Hacl_Hash_SHA2_malloc_384 returns the state of a new SHA-384 computation.
func Hacl_Hash_SHA2_malloc_384() *Hacl_Hash_SHA2_state_t_512 {
	return &Hacl_Hash_SHA2_state_t_512{h: sha512.New384(), fresh: sha512.New384}
}

// Hacl_Hash_SHA2_malloc_512 returns the state of a new SHA-512 computation.
func Hacl_Hash_SHA2_malloc_512() *Hacl_Hash_SHA2_state_t_512 {
	return &Hacl_Hash_SHA2_state_t_512{h: sha512.New(), fresh: sha512.New}
}

// Hacl_Hash_SHA2_copy_256 returns a copy of state, or nil when it cannot be
// copied (see hashlib_clone).
func Hacl_Hash_SHA2_copy_256(state *Hacl_Hash_SHA2_state_t_256) *Hacl_Hash_SHA2_state_t_256 {
	h := hashlib_clone(state.h, state.fresh)
	if h == nil {
		return nil
	}
	return &Hacl_Hash_SHA2_state_t_256{h: h, fresh: state.fresh}
}

// Hacl_Hash_SHA2_copy_512 returns a copy of state, or nil when it cannot be
// copied (see hashlib_clone).
func Hacl_Hash_SHA2_copy_512(state *Hacl_Hash_SHA2_state_t_512) *Hacl_Hash_SHA2_state_t_512 {
	h := hashlib_clone(state.h, state.fresh)
	if h == nil {
		return nil
	}
	return &Hacl_Hash_SHA2_state_t_512{h: h, fresh: state.fresh}
}

// Hacl_Hash_SHA2_update_256 hashes the input_len bytes of input.
func Hacl_Hash_SHA2_update_256(state *Hacl_Hash_SHA2_state_t_256, input []byte, input_len uint32) Hacl_Streaming_Types_error_code {
	state.h.Write(input[:input_len])
	return Hacl_Streaming_Types_Success
}

// Hacl_Hash_SHA2_update_512 hashes the input_len bytes of input.
func Hacl_Hash_SHA2_update_512(state *Hacl_Hash_SHA2_state_t_512, input []byte, input_len uint32) Hacl_Streaming_Types_error_code {
	state.h.Write(input[:input_len])
	return Hacl_Streaming_Types_Success
}

// Hacl_Hash_SHA2_digest_256 writes the digest of the data hashed so far to
// output, leaving state as it is (orochi: the digest of the state's own
// function, see the header).
func Hacl_Hash_SHA2_digest_256(state *Hacl_Hash_SHA2_state_t_256, output []byte) {
	copy(output, state.h.Sum(nil))
}

// Hacl_Hash_SHA2_digest_512 writes the digest of the data hashed so far to
// output, leaving state as it is (orochi: the digest of the state's own
// function, see the header).
func Hacl_Hash_SHA2_digest_512(state *Hacl_Hash_SHA2_state_t_512, output []byte) {
	copy(output, state.h.Sum(nil))
}

// TODO: Get rid of int digestsize in favor of Hacl state info?

// SHA256object is a _sha2.SHA224Type or _sha2.SHA256Type object.
type SHA256object struct {
	Object
	digestsize int
	// Prevents undefined behavior via multiple threads entering the C API.
	hashlib_mutex // bool use_mutex; PyMutex mutex;
	state         *Hacl_Hash_SHA2_state_t_256
}

// SHA512object is a _sha2.SHA384Type or _sha2.SHA512Type object.
type SHA512object struct {
	Object
	digestsize int
	// Prevents undefined behavior via multiple threads entering the C API.
	hashlib_mutex // bool use_mutex; PyMutex mutex;
	state         *Hacl_Hash_SHA2_state_t_512
}

// _SHA256object_CAST is the SHA256object that op is.
func _SHA256object_CAST(op Value) *SHA256object { return cast[SHA256object](op.O) }

// _SHA512object_CAST is the SHA512object that op is.
func _SHA512object_CAST(op Value) *SHA512object { return cast[SHA512object](op.O) }

/* --- Modules/clinic/sha2module.c.h ------------------------------------- */

const SHA256Type_copy__doc__ = "copy($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a copy of the hash object."

// SHA256Type_copy is the parsing of copy()'s arguments that Argument Clinic
// generates.
func SHA256Type_copy(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	if builtinNargs(args, kwnames) != 0 || (kwnames != nil && len(kwnames.ObItem) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "copy() takes no arguments")
		return NULL
	}
	return SHA256Type_copy_impl(ts, _SHA256object_CAST(self), cls)
}

const SHA512Type_copy__doc__ = "copy($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a copy of the hash object."

// SHA512Type_copy is the parsing of copy()'s arguments that Argument Clinic
// generates.
func SHA512Type_copy(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	if builtinNargs(args, kwnames) != 0 || (kwnames != nil && len(kwnames.ObItem) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "copy() takes no arguments")
		return NULL
	}
	return SHA512Type_copy_impl(ts, _SHA512object_CAST(self), cls)
}

const SHA256Type_digest__doc__ = "digest($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the digest value as a bytes object."

// SHA256Type_digest is digest().
func SHA256Type_digest(ts *ThreadState, self Value) Value {
	return SHA256Type_digest_impl(ts, _SHA256object_CAST(self))
}

const SHA512Type_digest__doc__ = "digest($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the digest value as a bytes object."

// SHA512Type_digest is digest().
func SHA512Type_digest(ts *ThreadState, self Value) Value {
	return SHA512Type_digest_impl(ts, _SHA512object_CAST(self))
}

const SHA256Type_hexdigest__doc__ = "hexdigest($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the digest value as a string of hexadecimal digits."

// SHA256Type_hexdigest is hexdigest().
func SHA256Type_hexdigest(ts *ThreadState, self Value) Value {
	return SHA256Type_hexdigest_impl(ts, _SHA256object_CAST(self))
}

const SHA512Type_hexdigest__doc__ = "hexdigest($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the digest value as a string of hexadecimal digits."

// SHA512Type_hexdigest is hexdigest().
func SHA512Type_hexdigest(ts *ThreadState, self Value) Value {
	return SHA512Type_hexdigest_impl(ts, _SHA512object_CAST(self))
}

const SHA256Type_update__doc__ = "update($self, obj, /)\n" +
	"--\n" +
	"\n" +
	"Update this hash object's state with the provided string."

// SHA256Type_update is update(obj).
func SHA256Type_update(ts *ThreadState, self, obj Value) Value {
	return_value := NULL

	return_value = SHA256Type_update_impl(ts, _SHA256object_CAST(self), obj)

	return return_value
}

const SHA512Type_update__doc__ = "update($self, obj, /)\n" +
	"--\n" +
	"\n" +
	"Update this hash object's state with the provided string."

// SHA512Type_update is update(obj).
func SHA512Type_update(ts *ThreadState, self, obj Value) Value {
	return_value := NULL

	return_value = SHA512Type_update_impl(ts, _SHA512object_CAST(self), obj)

	return return_value
}

const _sha2_sha256__doc__ = "sha256($module, /, data=b'', *, usedforsecurity=True, string=None)\n" +
	"--\n" +
	"\n" +
	"Return a new SHA-256 hash object; optionally initialized with a string."

var _sha2_sha256__parser = _PyArg_Parser{
	keywords: []string{"data", "usedforsecurity", "string"},
	fname:    "sha256",
}

// _sha2_sha256 is the parsing of sha256()'s arguments that Argument Clinic
// generates.
func _sha2_sha256(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := nargs - 0
	if kwnames != nil {
		noptargs += len(kwnames.ObItem)
	}
	data := NULL
	usedforsecurity := 1
	string_obj := NULL

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_sha2_sha256__parser,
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
	string_obj = args[2]
skip_optional_kwonly:
	return_value = _sha2_sha256_impl(ts, module, data, usedforsecurity, string_obj)

exit:
	return return_value
}

const _sha2_sha224__doc__ = "sha224($module, /, data=b'', *, usedforsecurity=True, string=None)\n" +
	"--\n" +
	"\n" +
	"Return a new SHA-224 hash object; optionally initialized with a string."

var _sha2_sha224__parser = _PyArg_Parser{
	keywords: []string{"data", "usedforsecurity", "string"},
	fname:    "sha224",
}

// _sha2_sha224 is the parsing of sha224()'s arguments that Argument Clinic
// generates.
func _sha2_sha224(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := nargs - 0
	if kwnames != nil {
		noptargs += len(kwnames.ObItem)
	}
	data := NULL
	usedforsecurity := 1
	string_obj := NULL

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_sha2_sha224__parser,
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
	string_obj = args[2]
skip_optional_kwonly:
	return_value = _sha2_sha224_impl(ts, module, data, usedforsecurity, string_obj)

exit:
	return return_value
}

const _sha2_sha512__doc__ = "sha512($module, /, data=b'', *, usedforsecurity=True, string=None)\n" +
	"--\n" +
	"\n" +
	"Return a new SHA-512 hash object; optionally initialized with a string."

var _sha2_sha512__parser = _PyArg_Parser{
	keywords: []string{"data", "usedforsecurity", "string"},
	fname:    "sha512",
}

// _sha2_sha512 is the parsing of sha512()'s arguments that Argument Clinic
// generates.
func _sha2_sha512(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := nargs - 0
	if kwnames != nil {
		noptargs += len(kwnames.ObItem)
	}
	data := NULL
	usedforsecurity := 1
	string_obj := NULL

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_sha2_sha512__parser,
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
	string_obj = args[2]
skip_optional_kwonly:
	return_value = _sha2_sha512_impl(ts, module, data, usedforsecurity, string_obj)

exit:
	return return_value
}

const _sha2_sha384__doc__ = "sha384($module, /, data=b'', *, usedforsecurity=True, string=None)\n" +
	"--\n" +
	"\n" +
	"Return a new SHA-384 hash object; optionally initialized with a string."

var _sha2_sha384__parser = _PyArg_Parser{
	keywords: []string{"data", "usedforsecurity", "string"},
	fname:    "sha384",
}

// _sha2_sha384 is the parsing of sha384()'s arguments that Argument Clinic
// generates.
func _sha2_sha384(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [3]Value
	noptargs := nargs - 0
	if kwnames != nil {
		noptargs += len(kwnames.ObItem)
	}
	data := NULL
	usedforsecurity := 1
	string_obj := NULL

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_sha2_sha384__parser,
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
	string_obj = args[2]
skip_optional_kwonly:
	return_value = _sha2_sha384_impl(ts, module, data, usedforsecurity, string_obj)

exit:
	return return_value
}

/* --- Modules/sha2module.c ----------------------------------------------- */

/* We shall use run-time type information in the remainder of this module to
 * tell apart SHA2-224 and SHA2-256 */

// sha2_state is the state of the _sha2 module (orochi: see the header).
type sha2_state struct {
	sha224_type *TypeObject
	sha256_type *TypeObject
	sha384_type *TypeObject
	sha512_type *TypeObject
}

// sha2_static_state is the state that sha2_get_state_by_cls returns
// (orochi: see the header).
var sha2_static_state = sha2_state{
	sha224_type: &SHA224type,
	sha256_type: &SHA256type,
	sha384_type: &SHA384type,
	sha512_type: &SHA512type,
}

// sha2_get_state returns the state of the module.
func sha2_get_state(module Value) *sha2_state {
	state := asModule(module).mdState // _PyModule_GetState(module)
	return state.(*sha2_state)
}

// sha2_get_state_by_cls returns the state of the module of the type cls
// (C's _PyType_GetModuleState(cls); orochi: see the header).
func sha2_get_state_by_cls(cls *TypeObject) *sha2_state {
	return &sha2_static_state
}

// SHA256copy copies the hash of src to dest. It returns 0, or -1 with an
// exception set.
func SHA256copy(ts *ThreadState, src, dest *SHA256object) int {
	dest.digestsize = src.digestsize
	dest.state = Hacl_Hash_SHA2_copy_256(src.state)
	if dest.state == nil {
		PyErr_NoMemory(ts)
		return -1
	}
	return 0
}

// SHA512copy copies the hash of src to dest. It returns 0, or -1 with an
// exception set.
func SHA512copy(ts *ThreadState, src, dest *SHA512object) int {
	dest.digestsize = src.digestsize
	dest.state = Hacl_Hash_SHA2_copy_512(src.state)
	if dest.state == nil {
		PyErr_NoMemory(ts)
		return -1
	}
	return 0
}

// newSHA224object returns a new _sha2.SHA224Type object without a hash
// state.
func newSHA224object(state *sha2_state) *SHA256object {
	sha := &SHA256object{Object: Object{ObType: state.sha224_type}} // PyObject_GC_New(SHA256object, state->sha224_type)
	HASHLIB_INIT_MUTEX(&sha.hashlib_mutex)

	return sha
}

// newSHA256object returns a new _sha2.SHA256Type object without a hash
// state.
func newSHA256object(state *sha2_state) *SHA256object {
	sha := &SHA256object{Object: Object{ObType: state.sha256_type}} // PyObject_GC_New(SHA256object, state->sha256_type)
	HASHLIB_INIT_MUTEX(&sha.hashlib_mutex)

	return sha
}

// newSHA384object returns a new _sha2.SHA384Type object without a hash
// state.
func newSHA384object(state *sha2_state) *SHA512object {
	sha := &SHA512object{Object: Object{ObType: state.sha384_type}} // PyObject_GC_New(SHA512object, state->sha384_type)
	HASHLIB_INIT_MUTEX(&sha.hashlib_mutex)

	return sha
}

// newSHA512object returns a new _sha2.SHA512Type object without a hash
// state.
func newSHA512object(state *sha2_state) *SHA512object {
	sha := &SHA512object{Object: Object{ObType: state.sha512_type}} // PyObject_GC_New(SHA512object, state->sha512_type)
	HASHLIB_INIT_MUTEX(&sha.hashlib_mutex)

	return sha
}

/* Internal methods for our hash objects. */

// orochi: SHA2_traverse, SHA256_dealloc and SHA512_dealloc disappear (see
// the header).

/* HACL* takes a uint32_t for the length of its parameter, but Py_ssize_t can be
 * 64 bits so we loop in <4gig chunks when needed. */

// update_256 hashes the len bytes of buf.
func update_256(state *Hacl_Hash_SHA2_state_t_256, buf []byte, len int) {
	/*
	 * Note: we explicitly ignore the error code on the basis that it would
	 * take more than 1 billion years to overflow the maximum admissible length
	 * for SHA-2-256 (2^61 - 1).
	 */
	// #if PY_SSIZE_T_MAX > UINT32_MAX
	for uint64(len) > hashlib_UINT32_MAX {
		_ = Hacl_Hash_SHA2_update_256(state, buf, uint32(hashlib_UINT32_MAX))
		len -= int(hashlib_UINT32_MAX)
		buf = buf[hashlib_UINT32_MAX:]
	}
	// #endif
	/* cast to uint32_t is now safe */
	_ = Hacl_Hash_SHA2_update_256(state, buf, uint32(len))
}

// update_512 hashes the len bytes of buf.
func update_512(state *Hacl_Hash_SHA2_state_t_512, buf []byte, len int) {
	/*
	 * Note: we explicitly ignore the error code on the basis that it would
	 * take more than 1 billion years to overflow the maximum admissible length
	 * for SHA-2-512 (2^64 - 1).
	 */
	// #if PY_SSIZE_T_MAX > UINT32_MAX
	for uint64(len) > hashlib_UINT32_MAX {
		_ = Hacl_Hash_SHA2_update_512(state, buf, uint32(hashlib_UINT32_MAX))
		len -= int(hashlib_UINT32_MAX)
		buf = buf[hashlib_UINT32_MAX:]
	}
	// #endif
	/* cast to uint32_t is now safe */
	_ = Hacl_Hash_SHA2_update_512(state, buf, uint32(len))
}

/* External methods for our hash objects */

/*[clinic input]
SHA256Type.copy

    cls:defining_class

Return a copy of the hash object.
[clinic start generated code]*/

func SHA256Type_copy_impl(ts *ThreadState, self *SHA256object, cls *TypeObject) Value {
	var rc int
	var newobj *SHA256object
	state := sha2_get_state_by_cls(cls) // _PyType_GetModuleState(cls)
	if Py_IS_TYPE(valueOf(self), state.sha256_type) {
		if newobj = newSHA256object(state); newobj == nil {
			return NULL
		}
	} else {
		if newobj = newSHA224object(state); newobj == nil {
			return NULL
		}
	}

	ENTER_HASHLIB(ts, &self.hashlib_mutex)
	rc = SHA256copy(ts, self, newobj)
	LEAVE_HASHLIB(&self.hashlib_mutex)
	if rc < 0 {
		return NULL
	}
	return valueOf(newobj)
}

/*[clinic input]
SHA512Type.copy

    cls: defining_class

Return a copy of the hash object.
[clinic start generated code]*/

func SHA512Type_copy_impl(ts *ThreadState, self *SHA512object, cls *TypeObject) Value {
	var rc int
	var newobj *SHA512object
	state := sha2_get_state_by_cls(cls) // _PyType_GetModuleState(cls)

	if Py_IS_TYPE(valueOf(self), state.sha512_type) {
		if newobj = newSHA512object(state); newobj == nil {
			return NULL
		}
	} else {
		if newobj = newSHA384object(state); newobj == nil {
			return NULL
		}
	}

	ENTER_HASHLIB(ts, &self.hashlib_mutex)
	rc = SHA512copy(ts, self, newobj)
	LEAVE_HASHLIB(&self.hashlib_mutex)
	if rc < 0 {
		return NULL
	}
	return valueOf(newobj)
}

/*[clinic input]
SHA256Type.digest

Return the digest value as a bytes object.
[clinic start generated code]*/

func SHA256Type_digest_impl(ts *ThreadState, self *SHA256object) Value {
	var digest [SHA256_DIGESTSIZE]byte
	ENTER_HASHLIB(ts, &self.hashlib_mutex)
	// HACL* performs copies under the hood so that self->state remains valid
	// after this call.
	Hacl_Hash_SHA2_digest_256(self.state, digest[:])
	LEAVE_HASHLIB(&self.hashlib_mutex)
	return PyBytes_FromStringAndSize(string(digest[:self.digestsize]))
}

/*[clinic input]
SHA512Type.digest

Return the digest value as a bytes object.
[clinic start generated code]*/

func SHA512Type_digest_impl(ts *ThreadState, self *SHA512object) Value {
	var digest [SHA512_DIGESTSIZE]byte
	ENTER_HASHLIB(ts, &self.hashlib_mutex)
	// HACL* performs copies under the hood so that self->state remains valid
	// after this call.
	Hacl_Hash_SHA2_digest_512(self.state, digest[:])
	LEAVE_HASHLIB(&self.hashlib_mutex)
	return PyBytes_FromStringAndSize(string(digest[:self.digestsize]))
}

/*[clinic input]
SHA256Type.hexdigest

Return the digest value as a string of hexadecimal digits.
[clinic start generated code]*/

func SHA256Type_hexdigest_impl(ts *ThreadState, self *SHA256object) Value {
	var digest [SHA256_DIGESTSIZE]byte
	ENTER_HASHLIB(ts, &self.hashlib_mutex)
	Hacl_Hash_SHA2_digest_256(self.state, digest[:])
	LEAVE_HASHLIB(&self.hashlib_mutex)
	return _Py_strhex(ts, digest[:self.digestsize])
}

/*[clinic input]
SHA512Type.hexdigest

Return the digest value as a string of hexadecimal digits.
[clinic start generated code]*/

func SHA512Type_hexdigest_impl(ts *ThreadState, self *SHA512object) Value {
	var digest [SHA512_DIGESTSIZE]byte
	ENTER_HASHLIB(ts, &self.hashlib_mutex)
	Hacl_Hash_SHA2_digest_512(self.state, digest[:])
	LEAVE_HASHLIB(&self.hashlib_mutex)
	return _Py_strhex(ts, digest[:self.digestsize])
}

/*[clinic input]
SHA256Type.update

    obj: object
    /

Update this hash object's state with the provided string.
[clinic start generated code]*/

func SHA256Type_update_impl(ts *ThreadState, self *SHA256object, obj Value) Value {
	var buf Py_buffer

	if GET_BUFFER_VIEW_OR_ERROR(ts, obj, &buf) < 0 { // GET_BUFFER_VIEW_OR_ERROUT(obj, &buf)
		return NULL
	}

	if !self.use_mutex && buf.Len >= HASHLIB_GIL_MINSIZE {
		self.use_mutex = true
	}
	if self.use_mutex {
		_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
		// orochi: no thread state is attached here (C: no current one).
		PyMutex_LockFlags(ts, &self.mutex, _PY_LOCK_DETACHED)
		update_256(self.state, buf.Buf, buf.Len)
		PyMutex_Unlock(&self.mutex)
		PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
	} else {
		update_256(self.state, buf.Buf, buf.Len)
	}

	PyBuffer_Release(ts, &buf)
	return Py_None
}

/*[clinic input]
SHA512Type.update

    obj: object
    /

Update this hash object's state with the provided string.
[clinic start generated code]*/

func SHA512Type_update_impl(ts *ThreadState, self *SHA512object, obj Value) Value {
	var buf Py_buffer

	if GET_BUFFER_VIEW_OR_ERROR(ts, obj, &buf) < 0 { // GET_BUFFER_VIEW_OR_ERROUT(obj, &buf)
		return NULL
	}

	if !self.use_mutex && buf.Len >= HASHLIB_GIL_MINSIZE {
		self.use_mutex = true
	}
	if self.use_mutex {
		_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
		// orochi: no thread state is attached here (C: no current one).
		PyMutex_LockFlags(ts, &self.mutex, _PY_LOCK_DETACHED)
		update_512(self.state, buf.Buf, buf.Len)
		PyMutex_Unlock(&self.mutex)
		PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
	} else {
		update_512(self.state, buf.Buf, buf.Len)
	}

	PyBuffer_Release(ts, &buf)
	return Py_None
}

// SHA256_methods are the methods of _sha2.SHA224Type and SHA256Type.
var SHA256_methods = []PyMethodDef{
	{MlName: "copy", MlMeth: methMethod(SHA256Type_copy), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS,
		MlDoc: SHA256Type_copy__doc__},
	{MlName: "digest", MlMeth: methNoargs(SHA256Type_digest), MlFlags: METH_NOARGS,
		MlDoc: SHA256Type_digest__doc__},
	{MlName: "hexdigest", MlMeth: methNoargs(SHA256Type_hexdigest), MlFlags: METH_NOARGS,
		MlDoc: SHA256Type_hexdigest__doc__},
	{MlName: "update", MlMeth: methO(SHA256Type_update), MlFlags: METH_O,
		MlDoc: SHA256Type_update__doc__},
}

// SHA512_methods are the methods of _sha2.SHA384Type and SHA512Type.
var SHA512_methods = []PyMethodDef{
	{MlName: "copy", MlMeth: methMethod(SHA512Type_copy), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS,
		MlDoc: SHA512Type_copy__doc__},
	{MlName: "digest", MlMeth: methNoargs(SHA512Type_digest), MlFlags: METH_NOARGS,
		MlDoc: SHA512Type_digest__doc__},
	{MlName: "hexdigest", MlMeth: methNoargs(SHA512Type_hexdigest), MlFlags: METH_NOARGS,
		MlDoc: SHA512Type_hexdigest__doc__},
	{MlName: "update", MlMeth: methO(SHA512Type_update), MlFlags: METH_O,
		MlDoc: SHA512Type_update__doc__},
}

// SHA256_get_block_size is the getter of block_size.
func SHA256_get_block_size(ts *ThreadState, self Value, closure any) Value {
	return PyLong_FromLong(SHA256_BLOCKSIZE)
}

// SHA512_get_block_size is the getter of block_size.
func SHA512_get_block_size(ts *ThreadState, self Value, closure any) Value {
	return PyLong_FromLong(SHA512_BLOCKSIZE)
}

// SHA256_get_digest_size is the getter of digest_size.
func SHA256_get_digest_size(ts *ThreadState, op Value, closure any) Value {
	self := _SHA256object_CAST(op)
	return PyLong_FromLong(int64(self.digestsize))
}

// SHA512_get_digest_size is the getter of digest_size.
func SHA512_get_digest_size(ts *ThreadState, op Value, closure any) Value {
	self := _SHA512object_CAST(op)
	return PyLong_FromLong(int64(self.digestsize))
}

// SHA256_get_name is the getter of name.
func SHA256_get_name(ts *ThreadState, op Value, closure any) Value {
	self := _SHA256object_CAST(op)
	if self.digestsize == 28 {
		return PyUnicode_FromString("sha224") // PyUnicode_FromStringAndSize("sha224", 6)
	}
	return PyUnicode_FromString("sha256") // PyUnicode_FromStringAndSize("sha256", 6)
}

// SHA512_get_name is the getter of name.
func SHA512_get_name(ts *ThreadState, op Value, closure any) Value {
	self := _SHA512object_CAST(op)
	if self.digestsize == 64 {
		return PyUnicode_FromString("sha512") // PyUnicode_FromStringAndSize("sha512", 6)
	}
	return PyUnicode_FromString("sha384") // PyUnicode_FromStringAndSize("sha384", 6)
}

// SHA256_getseters are the getters of _sha2.SHA224Type and SHA256Type.
var SHA256_getseters = []PyGetSetDef{
	{Name: "block_size", Get: SHA256_get_block_size},
	{Name: "name", Get: SHA256_get_name},
	{Name: "digest_size", Get: SHA256_get_digest_size},
}

// SHA512_getseters are the getters of _sha2.SHA384Type and SHA512Type.
var SHA512_getseters = []PyGetSetDef{
	{Name: "block_size", Get: SHA512_get_block_size},
	{Name: "name", Get: SHA512_get_name},
	{Name: "digest_size", Get: SHA512_get_digest_size},
}

// Using _PyType_GetModuleState() on these types is safe since they
// cannot be subclassed: they don't have the Py_TPFLAGS_BASETYPE flag.

// SHA224type, SHA256type, SHA384type and SHA512type are
// _sha2.SHA224Type, SHA256Type, SHA384Type and SHA512Type (CPython's
// sha256_types_slots, sha512_type_slots and sha224_type_spec through
// sha512_type_spec; orochi: static types, see the header).
var (
	SHA224type TypeObject
	SHA256type TypeObject
	SHA384type TypeObject
	SHA512type TypeObject
)

/* The module-level constructors. */

/*[clinic input]
_sha2.sha256

    data: object(c_default="NULL") = b''
    *
    usedforsecurity: bool = True
    string as string_obj: object(c_default="NULL") = None

Return a new SHA-256 hash object; optionally initialized with a string.
[clinic start generated code]*/

func _sha2_sha256_impl(ts *ThreadState, module, data Value, usedforsecurity int, string_obj Value) Value {
	var buf Py_buffer
	var string Value
	if _Py_hashlib_data_argument(ts, &string, data, string_obj) < 0 {
		return NULL
	}

	if !string.IsNULL() {
		if GET_BUFFER_VIEW_OR_ERROR(ts, string, &buf) < 0 { // GET_BUFFER_VIEW_OR_ERROUT(string, &buf)
			return NULL
		}
	}

	state := sha2_get_state(module)

	var new *SHA256object
	if new = newSHA256object(state); new == nil {
		if !string.IsNULL() {
			PyBuffer_Release(ts, &buf)
		}
		return NULL
	}

	new.state = Hacl_Hash_SHA2_malloc_256()
	new.digestsize = 32

	if new.state == nil {
		if !string.IsNULL() {
			PyBuffer_Release(ts, &buf)
		}
		return PyErr_NoMemory(ts)
	}
	if !string.IsNULL() {
		if buf.Len >= HASHLIB_GIL_MINSIZE {
			/* We do not initialize self->lock here as this is the constructor
			 * where it is not yet possible to have concurrent access. */
			_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
			update_256(new.state, buf.Buf, buf.Len)
			PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
		} else {
			update_256(new.state, buf.Buf, buf.Len)
		}
		PyBuffer_Release(ts, &buf)
	}

	return valueOf(new)
}

/*[clinic input]
_sha2.sha224

    data: object(c_default="NULL") = b''
    *
    usedforsecurity: bool = True
    string as string_obj: object(c_default="NULL") = None

Return a new SHA-224 hash object; optionally initialized with a string.
[clinic start generated code]*/

func _sha2_sha224_impl(ts *ThreadState, module, data Value, usedforsecurity int, string_obj Value) Value {
	var buf Py_buffer
	var string Value
	if _Py_hashlib_data_argument(ts, &string, data, string_obj) < 0 {
		return NULL
	}

	if !string.IsNULL() {
		if GET_BUFFER_VIEW_OR_ERROR(ts, string, &buf) < 0 { // GET_BUFFER_VIEW_OR_ERROUT(string, &buf)
			return NULL
		}
	}

	state := sha2_get_state(module)
	var new *SHA256object
	if new = newSHA224object(state); new == nil {
		if !string.IsNULL() {
			PyBuffer_Release(ts, &buf)
		}
		return NULL
	}

	new.state = Hacl_Hash_SHA2_malloc_224()
	new.digestsize = 28

	if new.state == nil {
		if !string.IsNULL() {
			PyBuffer_Release(ts, &buf)
		}
		return PyErr_NoMemory(ts)
	}
	if !string.IsNULL() {
		if buf.Len >= HASHLIB_GIL_MINSIZE {
			/* We do not initialize self->lock here as this is the constructor
			 * where it is not yet possible to have concurrent access. */
			_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
			update_256(new.state, buf.Buf, buf.Len)
			PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
		} else {
			update_256(new.state, buf.Buf, buf.Len)
		}
		PyBuffer_Release(ts, &buf)
	}

	return valueOf(new)
}

/*[clinic input]
_sha2.sha512

    data: object(c_default="NULL") = b''
    *
    usedforsecurity: bool = True
    string as string_obj: object(c_default="NULL") = None

Return a new SHA-512 hash object; optionally initialized with a string.
[clinic start generated code]*/

func _sha2_sha512_impl(ts *ThreadState, module, data Value, usedforsecurity int, string_obj Value) Value {
	var new *SHA512object
	var buf Py_buffer
	var string Value
	if _Py_hashlib_data_argument(ts, &string, data, string_obj) < 0 {
		return NULL
	}

	state := sha2_get_state(module)

	if !string.IsNULL() {
		if GET_BUFFER_VIEW_OR_ERROR(ts, string, &buf) < 0 { // GET_BUFFER_VIEW_OR_ERROUT(string, &buf)
			return NULL
		}
	}

	if new = newSHA512object(state); new == nil {
		if !string.IsNULL() {
			PyBuffer_Release(ts, &buf)
		}
		return NULL
	}

	new.state = Hacl_Hash_SHA2_malloc_512()
	new.digestsize = 64

	if new.state == nil {
		if !string.IsNULL() {
			PyBuffer_Release(ts, &buf)
		}
		return PyErr_NoMemory(ts)
	}
	if !string.IsNULL() {
		if buf.Len >= HASHLIB_GIL_MINSIZE {
			/* We do not initialize self->lock here as this is the constructor
			 * where it is not yet possible to have concurrent access. */
			_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
			update_512(new.state, buf.Buf, buf.Len)
			PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
		} else {
			update_512(new.state, buf.Buf, buf.Len)
		}
		PyBuffer_Release(ts, &buf)
	}

	return valueOf(new)
}

/*[clinic input]
_sha2.sha384

    data: object(c_default="NULL") = b''
    *
    usedforsecurity: bool = True
    string as string_obj: object(c_default="NULL") = None

Return a new SHA-384 hash object; optionally initialized with a string.
[clinic start generated code]*/

func _sha2_sha384_impl(ts *ThreadState, module, data Value, usedforsecurity int, string_obj Value) Value {
	var new *SHA512object
	var buf Py_buffer
	var string Value
	if _Py_hashlib_data_argument(ts, &string, data, string_obj) < 0 {
		return NULL
	}

	state := sha2_get_state(module)

	if !string.IsNULL() {
		if GET_BUFFER_VIEW_OR_ERROR(ts, string, &buf) < 0 { // GET_BUFFER_VIEW_OR_ERROUT(string, &buf)
			return NULL
		}
	}

	if new = newSHA384object(state); new == nil {
		if !string.IsNULL() {
			PyBuffer_Release(ts, &buf)
		}
		return NULL
	}

	new.state = Hacl_Hash_SHA2_malloc_384()
	new.digestsize = 48

	if new.state == nil {
		if !string.IsNULL() {
			PyBuffer_Release(ts, &buf)
		}
		return PyErr_NoMemory(ts)
	}
	if !string.IsNULL() {
		if buf.Len >= HASHLIB_GIL_MINSIZE {
			/* We do not initialize self->lock here as this is the constructor
			 * where it is not yet possible to have concurrent access. */
			_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
			update_512(new.state, buf.Buf, buf.Len)
			PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
		} else {
			update_512(new.state, buf.Buf, buf.Len)
		}
		PyBuffer_Release(ts, &buf)
	}

	return valueOf(new)
}

/* List of functions exported by this module */

// SHA2_functions are the functions of the _sha2 module.
var SHA2_functions = []PyMethodDef{
	{MlName: "sha256", MlMeth: methFastcallKw(_sha2_sha256), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _sha2_sha256__doc__},
	{MlName: "sha224", MlMeth: methFastcallKw(_sha2_sha224), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _sha2_sha224__doc__},
	{MlName: "sha512", MlMeth: methFastcallKw(_sha2_sha512), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _sha2_sha512__doc__},
	{MlName: "sha384", MlMeth: methFastcallKw(_sha2_sha384), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _sha2_sha384__doc__},
}

// orochi: _sha2_traverse, _sha2_clear and _sha2_free disappear (see the
// header).

/* Initialize this module. */

// sha2_exec fills in the _sha2 module. orochi: C makes the heap types from
// their specs; here the types are static (see the header).
func sha2_exec(ts *ThreadState, module Value) int {
	// orochi: the state that C allocates with the module (m_size).
	PyModule_SetState(module, &sha2_state{})
	state := sha2_get_state(module)

	state.sha224_type = &SHA224type // PyType_FromModuleAndSpec(module, &sha224_type_spec, NULL)
	state.sha256_type = &SHA256type // PyType_FromModuleAndSpec(module, &sha256_type_spec, NULL)
	state.sha384_type = &SHA384type // PyType_FromModuleAndSpec(module, &sha384_type_spec, NULL)
	state.sha512_type = &SHA512type // PyType_FromModuleAndSpec(module, &sha512_type_spec, NULL)

	if PyModule_AddType(ts, module, state.sha224_type) < 0 {
		return -1
	}
	if PyModule_AddType(ts, module, state.sha256_type) < 0 {
		return -1
	}
	if PyModule_AddType(ts, module, state.sha384_type) < 0 {
		return -1
	}
	if PyModule_AddType(ts, module, state.sha512_type) < 0 {
		return -1
	}

	if PyModule_AddIntConstant(ts, module,
		"_GIL_MINSIZE",
		HASHLIB_GIL_MINSIZE) < 0 {
		return -1
	}

	return 0
}

// _sha2module is the definition of the _sha2 module.
var _sha2module = PyModuleDef{
	MName:    "_sha2",
	MMethods: SHA2_functions,
	MExec:    sha2_exec,
	MSlots:   perInterpreterGILModuleSlots,
}

// PyInit__sha2 makes the _sha2 module.
func PyInit__sha2(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_sha2module)
}

func init() {
	// sha224_type_spec, with sha256_types_slots.
	SHA224type = TypeObject{
		TpName:      "_sha2.SHA224Type",
		specSlots:   true,
		TpBasicsize: 32, // sizeof(SHA256object)
		TpMethods:   SHA256_methods,
		TpGetset:    SHA256_getseters,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_DISALLOW_INSTANTIATION |
			Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_HAVE_GC,
		layout: layoutOf[SHA256object](0),
	}

	// sha256_type_spec, with sha256_types_slots.
	SHA256type = TypeObject{
		TpName:      "_sha2.SHA256Type",
		specSlots:   true,
		TpBasicsize: 32, // sizeof(SHA256object)
		TpMethods:   SHA256_methods,
		TpGetset:    SHA256_getseters,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_DISALLOW_INSTANTIATION |
			Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_HAVE_GC,
		layout: layoutOf[SHA256object](0),
	}

	// sha384_type_spec, with sha512_type_slots.
	SHA384type = TypeObject{
		TpName:      "_sha2.SHA384Type",
		specSlots:   true,
		TpBasicsize: 32, // sizeof(SHA512object)
		TpMethods:   SHA512_methods,
		TpGetset:    SHA512_getseters,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_DISALLOW_INSTANTIATION |
			Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_HAVE_GC,
		layout: layoutOf[SHA512object](0),
	}

	// sha512_type_spec, with sha512_type_slots.
	SHA512type = TypeObject{
		TpName:      "_sha2.SHA512Type",
		specSlots:   true,
		TpBasicsize: 32, // sizeof(SHA512object)
		TpMethods:   SHA512_methods,
		TpGetset:    SHA512_getseters,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_DISALLOW_INSTANTIATION |
			Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_HAVE_GC,
		layout: layoutOf[SHA512object](0),
	}

	registerStaticType(&SHA224type)
	registerStaticType(&SHA256type)
	registerStaticType(&SHA384type)
	registerStaticType(&SHA512type)

	PyImport_AppendInittab("_sha2", PyInit__sha2)
}
