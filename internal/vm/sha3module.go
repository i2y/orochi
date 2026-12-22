// Translates Modules/sha3module.c of CPython 3.15.3 with
// Modules/clinic/sha3module.c.h: the built-in module _sha3 (SHA3-224,
// SHA3-256, SHA3-384, SHA3-512, SHAKE128 and SHAKE256), which hashlib uses
// when it has no _hashlib (hashopenssl.go).
//
// orochi: how this differs from CPython:
//   - SHA-3 and SHAKE are Go's crypto/sha3, with the same results, in place
//     of HACL*'s Hacl_Hash_SHA3.c: the HACL* functions that the module calls
//     (Hacl_Hash_SHA3_malloc, _copy, _update, _digest, _squeeze, _block_len,
//     _hash_len, _is_shake) are defined over it below, where C includes
//     their header, with HACL*'s tables of block and hash lengths (block_len
//     and hash_len of Hacl_Hash_SHA3.c, which are hacl_sha3_block_len and
//     hacl_sha3_hash_len here). As HACL*'s, the digest and squeeze functions
//     leave the state as it is: they finish a copy of it (a SHAKE is copied
//     through its binary marshaling, as Go's SHAKE has no Clone). HACL*'s
//     update fails with MaximumLengthExceeded past 2**64 - 1 bytes in all,
//     an error code that the module ignores (it would take more than a
//     billion years to get there, says the comment of sha3_update); Go's
//     hashes keep hashing.
//   - The types _sha3.sha3_224, sha3_256, sha3_384, sha3_512, shake_128 and
//     shake_256 are static types, shared by all interpreters
//     (registerStaticType), with CPython's names, slots, flags, sizes and
//     docstrings. CPython makes them heap types per module object with
//     PyType_FromModuleAndSpec. They stand for those heap types (see
//     specSlots of TypeObject): Python code sees the __flags__ and the
//     __module__ of heap types, but every _sha3 module object of every
//     interpreter has the same types. Their Go names are SHA3_224type,
//     SHA3_256type, SHA3_384type, SHA3_512type, SHAKE128type and
//     SHAKE256type, the names of CPython's static types before they became
//     heap types.
//   - The module state (SHA3State) holds those static types. Each module
//     object has one (PyModule_SetState in _sha3_exec, where C allocates
//     m_size bytes with the module). _PyType_GetModuleState(type), which
//     cannot find the module of a static type, is sha3_get_state_by_cls,
//     which returns sha3_static_state, the state that holds the same types.
//   - Deallocation, GC traversal and clearing (SHA3_clear, SHA3_dealloc,
//     SHA3_traverse, _sha3_traverse, _sha3_clear, _sha3_free) disappear:
//     Go's collector frees the objects and the hash states, and a hash
//     object refers to no other object, so its Py_tp_clear slot has nothing
//     to break.

package vm

import (
	"crypto/sha3"
)

/* SHA3 module
 *
 * This module provides an interface to the SHA3 algorithm
 *
 * See below for information about the original code this module was
 * based upon. Additional work performed by:
 *
 *  Andrew Kuchling (amk@amk.ca)
 *  Greg Stein (gstein@lyra.org)
 *  Trevor Perrin (trevp@trevp.net)
 *  Gregory P. Smith (greg@krypto.org)
 *
 * Copyright (C) 2012-2022  Christian Heimes (christian@python.org)
 * Licensed to PSF under a Contributor Agreement.
 *
 */

const SHA3_MAX_DIGESTSIZE = 64 /* 64 Bytes (512 Bits) for 224 to 512 */

// SHA3State is the state of the _sha3 module (orochi: see the header).
type SHA3State struct {
	sha3_224_type  *TypeObject
	sha3_256_type  *TypeObject
	sha3_384_type  *TypeObject
	sha3_512_type  *TypeObject
	shake_128_type *TypeObject
	shake_256_type *TypeObject
}

// sha3_static_state is the state that sha3_get_state_by_cls returns
// (orochi: see the header).
var sha3_static_state = SHA3State{
	sha3_224_type:  &SHA3_224type,
	sha3_256_type:  &SHA3_256type,
	sha3_384_type:  &SHA3_384type,
	sha3_512_type:  &SHA3_512type,
	shake_128_type: &SHAKE128type,
	shake_256_type: &SHAKE256type,
}

// sha3_get_state returns the state of the module.
func sha3_get_state(module Value) *SHA3State {
	state := asModule(module).mdState // PyModule_GetState(module)
	return state.(*SHA3State)
}

// sha3_get_state_by_cls returns the state of the module of the type cls
// (C's _PyType_GetModuleState(cls); orochi: see the header).
func sha3_get_state_by_cls(cls *TypeObject) *SHA3State {
	return &sha3_static_state
}

/*[clinic input]
module _sha3
class _sha3.sha3_224 "SHA3object *" "&SHA3_224typ"
class _sha3.sha3_256 "SHA3object *" "&SHA3_256typ"
class _sha3.sha3_384 "SHA3object *" "&SHA3_384typ"
class _sha3.sha3_512 "SHA3object *" "&SHA3_512typ"
class _sha3.shake_128 "SHA3object *" "&SHAKE128type"
class _sha3.shake_256 "SHA3object *" "&SHAKE256type"
[clinic start generated code]*/

/* The structure for storing SHA3 info */

/* --- _hacl/Hacl_Hash_SHA3.h (orochi: over crypto/sha3) ---------------- */

// Hacl_Hash_SHA3_state_t is the state of a SHA-3 or SHAKE computation
// (orochi: a Go hash; see the header).
type Hacl_Hash_SHA3_state_t struct {
	a     Spec_Hash_Definitions_hash_alg
	sha3  *sha3.SHA3  // for SHA3_224 through SHA3_512
	shake *sha3.SHAKE // for Shake128 and Shake256
}

// hacl_sha3_block_len is the block length (the rate) of the algorithm a in
// bytes (block_len of Hacl_Hash_SHA3.c).
func hacl_sha3_block_len(a Spec_Hash_Definitions_hash_alg) uint32 {
	switch a {
	case Spec_Hash_Definitions_SHA3_224:
		return 144
	case Spec_Hash_Definitions_SHA3_256:
		return 136
	case Spec_Hash_Definitions_SHA3_384:
		return 104
	case Spec_Hash_Definitions_SHA3_512:
		return 72
	case Spec_Hash_Definitions_Shake128:
		return 168
	case Spec_Hash_Definitions_Shake256:
		return 136
	default:
		panic("KaRaMeL incomplete match") // KRML_HOST_EXIT(253U)
	}
}

// hacl_sha3_hash_len is the length of the digest of the algorithm a in
// bytes (hash_len of Hacl_Hash_SHA3.c), which the SHAKE algorithms do not
// have.
func hacl_sha3_hash_len(a Spec_Hash_Definitions_hash_alg) uint32 {
	switch a {
	case Spec_Hash_Definitions_SHA3_224:
		return 28
	case Spec_Hash_Definitions_SHA3_256:
		return 32
	case Spec_Hash_Definitions_SHA3_384:
		return 48
	case Spec_Hash_Definitions_SHA3_512:
		return 64
	default:
		panic("KaRaMeL incomplete match") // KRML_HOST_EXIT(253U)
	}
}

// Hacl_Hash_SHA3_get_alg is the algorithm of the state s.
func Hacl_Hash_SHA3_get_alg(s *Hacl_Hash_SHA3_state_t) Spec_Hash_Definitions_hash_alg {
	return s.a
}

// Hacl_Hash_SHA3_malloc returns the state of a new computation of the
// algorithm a.
func Hacl_Hash_SHA3_malloc(a Spec_Hash_Definitions_hash_alg) *Hacl_Hash_SHA3_state_t {
	s := &Hacl_Hash_SHA3_state_t{a: a}
	switch a {
	case Spec_Hash_Definitions_SHA3_224:
		s.sha3 = sha3.New224()
	case Spec_Hash_Definitions_SHA3_256:
		s.sha3 = sha3.New256()
	case Spec_Hash_Definitions_SHA3_384:
		s.sha3 = sha3.New384()
	case Spec_Hash_Definitions_SHA3_512:
		s.sha3 = sha3.New512()
	case Spec_Hash_Definitions_Shake128:
		s.shake = sha3.NewSHAKE128()
	case Spec_Hash_Definitions_Shake256:
		s.shake = sha3.NewSHAKE256()
	default:
		panic("KaRaMeL incomplete match") // KRML_HOST_EXIT(253U)
	}
	return s
}

// hacl_sha3_copy_shake returns a copy of the SHAKE s of the algorithm a, or
// nil when it cannot be copied (orochi: through its binary marshaling, see
// the header).
func hacl_sha3_copy_shake(a Spec_Hash_Definitions_hash_alg, s *sha3.SHAKE) *sha3.SHAKE {
	b, err := s.MarshalBinary()
	if err != nil {
		return nil
	}
	c := Hacl_Hash_SHA3_malloc(a).shake
	if c.UnmarshalBinary(b) != nil {
		return nil
	}
	return c
}

// Hacl_Hash_SHA3_copy returns a copy of state, or nil when it cannot be
// copied.
func Hacl_Hash_SHA3_copy(state *Hacl_Hash_SHA3_state_t) *Hacl_Hash_SHA3_state_t {
	s := &Hacl_Hash_SHA3_state_t{a: state.a}
	if state.shake != nil {
		if s.shake = hacl_sha3_copy_shake(state.a, state.shake); s.shake == nil {
			return nil
		}
		return s
	}
	h, err := state.sha3.Clone()
	if err != nil {
		return nil
	}
	s.sha3 = h.(*sha3.SHA3)
	return s
}

// Hacl_Hash_SHA3_update hashes the chunk_len bytes of chunk.
func Hacl_Hash_SHA3_update(state *Hacl_Hash_SHA3_state_t, chunk []byte, chunk_len uint32) Hacl_Streaming_Types_error_code {
	if state.shake != nil {
		state.shake.Write(chunk[:chunk_len])
	} else {
		state.sha3.Write(chunk[:chunk_len])
	}
	return Hacl_Streaming_Types_Success
}

// Hacl_Hash_SHA3_digest writes the digest of the data hashed so far to
// output, leaving state as it is; a SHAKE algorithm has no digest of a
// fixed length (InvalidAlgorithm).
func Hacl_Hash_SHA3_digest(state *Hacl_Hash_SHA3_state_t, output []byte) Hacl_Streaming_Types_error_code {
	a1 := Hacl_Hash_SHA3_get_alg(state)
	if a1 == Spec_Hash_Definitions_Shake128 || a1 == Spec_Hash_Definitions_Shake256 {
		return Hacl_Streaming_Types_InvalidAlgorithm
	}
	copy(output, state.sha3.Sum(nil))
	return Hacl_Streaming_Types_Success
}

// Hacl_Hash_SHA3_squeeze writes the first l bytes of the output of the
// SHAKE algorithm of s for the data hashed so far to dst, leaving s as it
// is; another algorithm fails with InvalidAlgorithm, and l == 0 with
// InvalidLength.
func Hacl_Hash_SHA3_squeeze(s *Hacl_Hash_SHA3_state_t, dst []byte, l uint32) Hacl_Streaming_Types_error_code {
	a1 := Hacl_Hash_SHA3_get_alg(s)
	if !(a1 == Spec_Hash_Definitions_Shake128 || a1 == Spec_Hash_Definitions_Shake256) {
		return Hacl_Streaming_Types_InvalidAlgorithm
	}
	if l == 0 {
		return Hacl_Streaming_Types_InvalidLength
	}
	// orochi: HACL*'s digest_ finishes a copy of the state; so does this.
	c := hacl_sha3_copy_shake(a1, s.shake)
	if c == nil {
		panic("orochi: cannot copy a SHAKE state")
	}
	c.Read(dst[:l])
	return Hacl_Streaming_Types_Success
}

// Hacl_Hash_SHA3_block_len is the block length (the rate) of the algorithm
// of s in bytes.
func Hacl_Hash_SHA3_block_len(s *Hacl_Hash_SHA3_state_t) uint32 {
	a1 := Hacl_Hash_SHA3_get_alg(s)
	return hacl_sha3_block_len(a1)
}

// Hacl_Hash_SHA3_hash_len is the length of the digest of the algorithm of s
// in bytes.
func Hacl_Hash_SHA3_hash_len(s *Hacl_Hash_SHA3_state_t) uint32 {
	a1 := Hacl_Hash_SHA3_get_alg(s)
	return hacl_sha3_hash_len(a1)
}

// Hacl_Hash_SHA3_is_shake reports whether the algorithm of s is a SHAKE.
func Hacl_Hash_SHA3_is_shake(s *Hacl_Hash_SHA3_state_t) bool {
	uu____0 := Hacl_Hash_SHA3_get_alg(s)
	return uu____0 == Spec_Hash_Definitions_Shake128 || uu____0 == Spec_Hash_Definitions_Shake256
}

// SHA3object is an object of one of the types of _sha3.
type SHA3object struct {
	Object
	// Prevents undefined behavior via multiple threads entering the C API.
	hashlib_mutex // bool use_mutex; PyMutex mutex;
	hash_state    *Hacl_Hash_SHA3_state_t
}

// _SHA3object_CAST is the SHA3object that op is.
func _SHA3object_CAST(op Value) *SHA3object { return cast[SHA3object](op.O) }

/* --- Modules/clinic/sha3module.c.h ------------------------------------- */

const py_sha3_new__doc__ = "sha3_224(data=b'', *, usedforsecurity=True, string=None)\n" +
	"--\n" +
	"\n" +
	"Return a new SHA3 hash object."

var py_sha3_new__parser = _PyArg_Parser{
	keywords: []string{"data", "usedforsecurity", "string"},
	fname:    "sha3_224",
}

// py_sha3_new is the tp_new of the types of _sha3: the parsing of their
// arguments that Argument Clinic generates.
func py_sha3_new(ts *ThreadState, type_ *TypeObject, args *TupleObject, kwargs *DictObject) Value {
	return_value := NULL
	var argsbuf [3]Value
	var fastargs []Value
	nargs := len(args.ObItem)
	noptargs := nargs - 0
	if kwargs != nil {
		noptargs += PyDict_GET_SIZE(kwargs)
	}
	data_obj := NULL
	usedforsecurity := 1
	string := NULL

	fastargs = _PyArg_UnpackKeywords(ts, args.ObItem, nargs, kwargs, nil, &py_sha3_new__parser,
		0 /*minpos*/, 1 /*maxpos*/, 0 /*minkw*/, false /*varpos*/, argsbuf[:])
	if fastargs == nil {
		goto exit
	}
	if noptargs == 0 {
		goto skip_optional_pos
	}
	if !fastargs[0].IsNULL() {
		data_obj = fastargs[0]
		noptargs--
		if noptargs == 0 {
			goto skip_optional_pos
		}
	}
skip_optional_pos:
	if noptargs == 0 {
		goto skip_optional_kwonly
	}
	if !fastargs[1].IsNULL() {
		usedforsecurity = PyObject_IsTrue(ts, fastargs[1])
		if usedforsecurity < 0 {
			goto exit
		}
		noptargs--
		if noptargs == 0 {
			goto skip_optional_kwonly
		}
	}
	string = fastargs[2]
skip_optional_kwonly:
	return_value = py_sha3_new_impl(ts, type_, data_obj, usedforsecurity, string)

exit:
	return return_value
}

const _sha3_sha3_224_copy__doc__ = "copy($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a copy of the hash object."

// _sha3_sha3_224_copy is the parsing of copy()'s arguments that Argument
// Clinic generates.
func _sha3_sha3_224_copy(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	if builtinNargs(args, kwnames) != 0 || (kwnames != nil && len(kwnames.ObItem) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "copy() takes no arguments")
		return NULL
	}
	return _sha3_sha3_224_copy_impl(ts, _SHA3object_CAST(self), cls)
}

const _sha3_sha3_224_digest__doc__ = "digest($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the digest value as a bytes object."

// _sha3_sha3_224_digest is digest().
func _sha3_sha3_224_digest(ts *ThreadState, self Value) Value {
	return _sha3_sha3_224_digest_impl(ts, _SHA3object_CAST(self))
}

const _sha3_sha3_224_hexdigest__doc__ = "hexdigest($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the digest value as a string of hexadecimal digits."

// _sha3_sha3_224_hexdigest is hexdigest().
func _sha3_sha3_224_hexdigest(ts *ThreadState, self Value) Value {
	return _sha3_sha3_224_hexdigest_impl(ts, _SHA3object_CAST(self))
}

const _sha3_sha3_224_update__doc__ = "update($self, data, /)\n" +
	"--\n" +
	"\n" +
	"Update this hash object's state with the provided bytes-like object."

// _sha3_sha3_224_update is update(data).
func _sha3_sha3_224_update(ts *ThreadState, self, data Value) Value {
	return_value := NULL

	return_value = _sha3_sha3_224_update_impl(ts, _SHA3object_CAST(self), data)

	return return_value
}

const _sha3_shake_128_digest__doc__ = "digest($self, /, length)\n" +
	"--\n" +
	"\n" +
	"Return the digest value as a bytes object."

var _sha3_shake_128_digest__parser = _PyArg_Parser{
	keywords: []string{"length"},
	fname:    "digest",
}

// _sha3_shake_128_digest is the parsing of digest()'s arguments that
// Argument Clinic generates.
func _sha3_shake_128_digest(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var length int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_sha3_shake_128_digest__parser,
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
	return_value = _sha3_shake_128_digest_impl(ts, _SHA3object_CAST(self), length)

exit:
	return return_value
}

const _sha3_shake_128_hexdigest__doc__ = "hexdigest($self, /, length)\n" +
	"--\n" +
	"\n" +
	"Return the digest value as a string of hexadecimal digits."

var _sha3_shake_128_hexdigest__parser = _PyArg_Parser{
	keywords: []string{"length"},
	fname:    "hexdigest",
}

// _sha3_shake_128_hexdigest is the parsing of hexdigest()'s arguments that
// Argument Clinic generates.
func _sha3_shake_128_hexdigest(ts *ThreadState, self Value, args []Value, kwnames *TupleObject) Value {
	return_value := NULL
	nargs := builtinNargs(args, kwnames)
	var argsbuf [1]Value
	var length int

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_sha3_shake_128_hexdigest__parser,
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
	return_value = _sha3_shake_128_hexdigest_impl(ts, _SHA3object_CAST(self), length)

exit:
	return return_value
}

/* --- Modules/sha3module.c ----------------------------------------------- */

// newSHA3object returns a new object of the type, without a hash state.
func newSHA3object(type_ *TypeObject) *SHA3object {
	newobj := &SHA3object{Object: Object{ObType: type_}} // PyObject_GC_New(SHA3object, type)
	HASHLIB_INIT_MUTEX(&newobj.hashlib_mutex)

	return newobj
}

// sha3_update hashes the len bytes of buf.
func sha3_update(state *Hacl_Hash_SHA3_state_t, buf []byte, len int) {
	/*
	 * Note: we explicitly ignore the error code on the basis that it would
	 * take more than 1 billion years to overflow the maximum admissible length
	 * for SHA-3 (2^64 - 1).
	 */
	// #if PY_SSIZE_T_MAX > UINT32_MAX
	for uint64(len) > hashlib_UINT32_MAX {
		_ = Hacl_Hash_SHA3_update(state, buf, uint32(hashlib_UINT32_MAX))
		len -= int(hashlib_UINT32_MAX)
		buf = buf[hashlib_UINT32_MAX:]
	}
	// #endif
	/* cast to uint32_t is now safe */
	_ = Hacl_Hash_SHA3_update(state, buf, uint32(len))
}

/*[clinic input]
@classmethod
_sha3.sha3_224.__new__ as py_sha3_new

    data as data_obj: object(c_default="NULL") = b''
    *
    usedforsecurity: bool = True
    string: object(c_default="NULL") = None

Return a new SHA3 hash object.
[clinic start generated code]*/

func py_sha3_new_impl(ts *ThreadState, type_ *TypeObject, data_obj Value, usedforsecurity int, string Value) Value {
	var data Value
	if _Py_hashlib_data_argument(ts, &data, data_obj, string) < 0 {
		return NULL
	}

	buf := Py_buffer{Buf: nil, Obj: NULL}
	state := sha3_get_state_by_cls(type_) // _PyType_GetModuleState(type)
	self := newSHA3object(type_)
	if self == nil {
		goto error
	}

	if type_ == state.sha3_224_type {
		self.hash_state = Hacl_Hash_SHA3_malloc(Spec_Hash_Definitions_SHA3_224)
	} else if type_ == state.sha3_256_type {
		self.hash_state = Hacl_Hash_SHA3_malloc(Spec_Hash_Definitions_SHA3_256)
	} else if type_ == state.sha3_384_type {
		self.hash_state = Hacl_Hash_SHA3_malloc(Spec_Hash_Definitions_SHA3_384)
	} else if type_ == state.sha3_512_type {
		self.hash_state = Hacl_Hash_SHA3_malloc(Spec_Hash_Definitions_SHA3_512)
	} else if type_ == state.shake_128_type {
		self.hash_state = Hacl_Hash_SHA3_malloc(Spec_Hash_Definitions_Shake128)
	} else if type_ == state.shake_256_type {
		self.hash_state = Hacl_Hash_SHA3_malloc(Spec_Hash_Definitions_Shake256)
	} else {
		PyErr_BadInternalCall(ts)
		goto error
	}

	if self.hash_state == nil {
		PyErr_NoMemory(ts)
		goto error
	}

	if !data.IsNULL() {
		if GET_BUFFER_VIEW_OR_ERROR(ts, data, &buf) < 0 { // GET_BUFFER_VIEW_OR_ERROR(data, &buf, goto error)
			goto error
		}
		if buf.Len >= HASHLIB_GIL_MINSIZE {
			/* We do not initialize self->lock here as this is the constructor
			 * where it is not yet possible to have concurrent access. */
			_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
			sha3_update(self.hash_state, buf.Buf, buf.Len)
			PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
		} else {
			sha3_update(self.hash_state, buf.Buf, buf.Len)
		}
	}

	PyBuffer_Release(ts, &buf)

	return valueOf(self)

error:
	if !data.IsNULL() && !buf.Obj.IsNULL() {
		PyBuffer_Release(ts, &buf)
	}
	return NULL
}

/* Internal methods for a hash object */

// orochi: SHA3_clear, SHA3_dealloc and SHA3_traverse disappear (see the
// header).

/* External methods for a hash object */

/*[clinic input]
_sha3.sha3_224.copy

    cls: defining_class

Return a copy of the hash object.
[clinic start generated code]*/

func _sha3_sha3_224_copy_impl(ts *ThreadState, self *SHA3object, cls *TypeObject) Value {
	var newobj *SHA3object

	if newobj = newSHA3object(cls); newobj == nil {
		return NULL
	}
	ENTER_HASHLIB(ts, &self.hashlib_mutex)
	newobj.hash_state = Hacl_Hash_SHA3_copy(self.hash_state)
	LEAVE_HASHLIB(&self.hashlib_mutex)
	if newobj.hash_state == nil {
		return PyErr_NoMemory(ts)
	}
	return valueOf(newobj)
}

/*[clinic input]
_sha3.sha3_224.digest

Return the digest value as a bytes object.
[clinic start generated code]*/

func _sha3_sha3_224_digest_impl(ts *ThreadState, self *SHA3object) Value {
	var digest [SHA3_MAX_DIGESTSIZE]byte
	// This function errors out if the algorithm is SHAKE. Here, we know this
	// not to be the case, and therefore do not perform error checking.
	ENTER_HASHLIB(ts, &self.hashlib_mutex)
	_ = Hacl_Hash_SHA3_digest(self.hash_state, digest[:])
	LEAVE_HASHLIB(&self.hashlib_mutex)
	return PyBytes_FromStringAndSize(string(digest[:Hacl_Hash_SHA3_hash_len(self.hash_state)]))
}

/*[clinic input]
_sha3.sha3_224.hexdigest

Return the digest value as a string of hexadecimal digits.
[clinic start generated code]*/

func _sha3_sha3_224_hexdigest_impl(ts *ThreadState, self *SHA3object) Value {
	var digest [SHA3_MAX_DIGESTSIZE]byte
	ENTER_HASHLIB(ts, &self.hashlib_mutex)
	_ = Hacl_Hash_SHA3_digest(self.hash_state, digest[:])
	LEAVE_HASHLIB(&self.hashlib_mutex)
	return _Py_strhex(ts, digest[:Hacl_Hash_SHA3_hash_len(self.hash_state)])
}

/*[clinic input]
_sha3.sha3_224.update

    data: object
    /

Update this hash object's state with the provided bytes-like object.
[clinic start generated code]*/

func _sha3_sha3_224_update_impl(ts *ThreadState, self *SHA3object, data Value) Value {
	var buf Py_buffer

	if GET_BUFFER_VIEW_OR_ERROR(ts, data, &buf) < 0 { // GET_BUFFER_VIEW_OR_ERROUT(data, &buf)
		return NULL
	}

	if !self.use_mutex && buf.Len >= HASHLIB_GIL_MINSIZE {
		self.use_mutex = true
	}
	if self.use_mutex {
		_save := PyEval_SaveThread(ts) // Py_BEGIN_ALLOW_THREADS
		// orochi: no thread state is attached here (C: no current one).
		PyMutex_LockFlags(ts, &self.mutex, _PY_LOCK_DETACHED)
		sha3_update(self.hash_state, buf.Buf, buf.Len)
		PyMutex_Unlock(&self.mutex)
		PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
	} else {
		sha3_update(self.hash_state, buf.Buf, buf.Len)
	}

	PyBuffer_Release(ts, &buf)
	return Py_None
}

// SHA3_methods are the methods of the SHA-3 types.
var SHA3_methods = []PyMethodDef{
	{MlName: "copy", MlMeth: methMethod(_sha3_sha3_224_copy), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _sha3_sha3_224_copy__doc__},
	{MlName: "digest", MlMeth: methNoargs(_sha3_sha3_224_digest), MlFlags: METH_NOARGS,
		MlDoc: _sha3_sha3_224_digest__doc__},
	{MlName: "hexdigest", MlMeth: methNoargs(_sha3_sha3_224_hexdigest), MlFlags: METH_NOARGS,
		MlDoc: _sha3_sha3_224_hexdigest__doc__},
	{MlName: "update", MlMeth: methO(_sha3_sha3_224_update), MlFlags: METH_O,
		MlDoc: _sha3_sha3_224_update__doc__},
}

// SHA3_get_block_size is the getter of block_size.
func SHA3_get_block_size(ts *ThreadState, op Value, closure any) Value {
	self := _SHA3object_CAST(op)
	rate := Hacl_Hash_SHA3_block_len(self.hash_state)
	return PyLong_FromLong(int64(rate))
}

// SHA3_get_name is the getter of name.
func SHA3_get_name(ts *ThreadState, self Value, closure any) Value {
	type_ := Py_TYPE(self)

	state := sha3_get_state_by_cls(type_) // _PyType_GetModuleState(type)

	if type_ == state.sha3_224_type {
		return PyUnicode_FromString("sha3_224")
	} else if type_ == state.sha3_256_type {
		return PyUnicode_FromString("sha3_256")
	} else if type_ == state.sha3_384_type {
		return PyUnicode_FromString("sha3_384")
	} else if type_ == state.sha3_512_type {
		return PyUnicode_FromString("sha3_512")
	} else if type_ == state.shake_128_type {
		return PyUnicode_FromString("shake_128")
	} else if type_ == state.shake_256_type {
		return PyUnicode_FromString("shake_256")
	} else {
		PyErr_BadInternalCall(ts)
		return NULL
	}
}

// SHA3_get_digest_size is the getter of digest_size.
func SHA3_get_digest_size(ts *ThreadState, op Value, closure any) Value {
	// Preserving previous behavior: variable-length algorithms return 0
	self := _SHA3object_CAST(op)
	if Hacl_Hash_SHA3_is_shake(self.hash_state) {
		return PyLong_FromLong(0)
	} else {
		return PyLong_FromLong(int64(Hacl_Hash_SHA3_hash_len(self.hash_state)))
	}
}

// SHA3_get_capacity_bits is the getter of _capacity_bits.
func SHA3_get_capacity_bits(ts *ThreadState, op Value, closure any) Value {
	self := _SHA3object_CAST(op)
	rate := Hacl_Hash_SHA3_block_len(self.hash_state) * 8
	capacity := 1600 - int(rate)
	return PyLong_FromLong(int64(capacity))
}

// SHA3_get_rate_bits is the getter of _rate_bits.
func SHA3_get_rate_bits(ts *ThreadState, op Value, closure any) Value {
	self := _SHA3object_CAST(op)
	rate := Hacl_Hash_SHA3_block_len(self.hash_state) * 8
	return PyLong_FromLong(int64(rate))
}

// SHA3_get_suffix is the getter of _suffix.
func SHA3_get_suffix(ts *ThreadState, self Value, closure any) Value {
	suffix := [2]byte{0x06, 0}
	return PyBytes_FromStringAndSize(string(suffix[:1]))
}

// SHA3_getseters are the getters of the SHA-3 types.
var SHA3_getseters = []PyGetSetDef{
	{Name: "block_size", Get: SHA3_get_block_size},
	{Name: "name", Get: SHA3_get_name},
	{Name: "digest_size", Get: SHA3_get_digest_size},
	{Name: "_capacity_bits", Get: SHA3_get_capacity_bits},
	{Name: "_rate_bits", Get: SHA3_get_rate_bits},
	{Name: "_suffix", Get: SHA3_get_suffix},
}

// SHA3_TYPE_SLOTS and SHA3_TYPE_SPEC: see SHA3_TYPE in init.

// Using _PyType_GetModuleState() on these types is safe since they
// cannot be subclassed: it does not have the Py_TPFLAGS_BASETYPE flag.

const sha3_224__doc__ = "sha3_224([data], *, usedforsecurity=True) -> SHA3 object\n" +
	"\n" +
	"Return a new SHA3 hash object with a hashbit length of 28 bytes."

const sha3_256__doc__ = "sha3_256([data], *, usedforsecurity=True) -> SHA3 object\n" +
	"\n" +
	"Return a new SHA3 hash object with a hashbit length of 32 bytes."

const sha3_384__doc__ = "sha3_384([data], *, usedforsecurity=True) -> SHA3 object\n" +
	"\n" +
	"Return a new SHA3 hash object with a hashbit length of 48 bytes."

const sha3_512__doc__ = "sha3_512([data], *, usedforsecurity=True) -> SHA3 object\n" +
	"\n" +
	"Return a new SHA3 hash object with a hashbit length of 64 bytes."

// SHA3_224type, SHA3_256type, SHA3_384type and SHA3_512type are
// _sha3.sha3_224, sha3_256, sha3_384 and sha3_512 (CPython's
// sha3_224_slots and sha3_224_spec through sha3_512_slots and
// sha3_512_spec; orochi: static types, see the header).
var (
	SHA3_224type TypeObject
	SHA3_256type TypeObject
	SHA3_384type TypeObject
	SHA3_512type TypeObject
)

// sha3_shake_check_digest_length checks that the length of a SHAKE digest
// is below 1 << 29. It returns 0, or -1 with an exception set.
func sha3_shake_check_digest_length(ts *ThreadState, length int) int {
	if uint(length) >= (1 << 29) {
		/*
		 * Raise OverflowError to match the semantics of OpenSSL SHAKE
		 * when the digest length exceeds the range of a 'Py_ssize_t';
		 * the exception message will however be different in this case.
		 */
		PyErr_SetString(ts, PyExc_OverflowError, "digest length is too large")
		return -1
	}
	return 0
}

/*[clinic input]
_sha3.shake_128.digest

    length: Py_ssize_t(allow_negative=False)

Return the digest value as a bytes object.
[clinic start generated code]*/

func _sha3_shake_128_digest_impl(ts *ThreadState, self *SHA3object, length int) Value {
	if sha3_shake_check_digest_length(ts, length) < 0 {
		return NULL
	}

	/*
	 * Hacl_Hash_SHA3_squeeze() fails if the algorithm is not SHAKE,
	 * or if the length is 0. In the latter case, we follow OpenSSL's
	 * behavior and return an empty digest, without raising an error.
	 */
	if length == 0 {
		return PyBytes_FromStringAndSize("")
	}

	buffer := make([]byte, length) // PyBytesWriter_Create(length)

	ENTER_HASHLIB(ts, &self.hashlib_mutex)
	_ = Hacl_Hash_SHA3_squeeze(self.hash_state, buffer, uint32(length))
	LEAVE_HASHLIB(&self.hashlib_mutex)

	return PyBytes_FromStringAndSize(string(buffer))
}

/*[clinic input]
_sha3.shake_128.hexdigest

    length: Py_ssize_t(allow_negative=False)

Return the digest value as a string of hexadecimal digits.
[clinic start generated code]*/

func _sha3_shake_128_hexdigest_impl(ts *ThreadState, self *SHA3object, length int) Value {
	if sha3_shake_check_digest_length(ts, length) < 0 {
		return NULL
	}

	/* See _sha3_shake_128_digest_impl() for the fast path rationale. */
	if length == 0 {
		return PyUnicode_FromString("")
	}

	buffer := make([]byte, length) // PyMem_Malloc(length)

	ENTER_HASHLIB(ts, &self.hashlib_mutex)
	_ = Hacl_Hash_SHA3_squeeze(self.hash_state, buffer, uint32(length))
	LEAVE_HASHLIB(&self.hashlib_mutex)

	return _Py_strhex(ts, buffer)
}

// SHAKE_get_digest_size is the getter of digest_size.
func SHAKE_get_digest_size(ts *ThreadState, self Value, closure any) Value {
	return PyLong_FromLong(0)
}

// SHAKE_get_suffix is the getter of _suffix.
func SHAKE_get_suffix(ts *ThreadState, self Value, closure any) Value {
	suffix := [2]byte{0x1f, 0}
	return PyBytes_FromStringAndSize(string(suffix[:1]))
}

// SHAKE_getseters are the getters of the SHAKE types.
var SHAKE_getseters = []PyGetSetDef{
	{Name: "block_size", Get: SHA3_get_block_size},
	{Name: "name", Get: SHA3_get_name},
	{Name: "digest_size", Get: SHAKE_get_digest_size},
	{Name: "_capacity_bits", Get: SHA3_get_capacity_bits},
	{Name: "_rate_bits", Get: SHA3_get_rate_bits},
	{Name: "_suffix", Get: SHAKE_get_suffix},
}

// SHAKE_methods are the methods of the SHAKE types.
var SHAKE_methods = []PyMethodDef{
	{MlName: "copy", MlMeth: methMethod(_sha3_sha3_224_copy), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _sha3_sha3_224_copy__doc__},
	{MlName: "digest", MlMeth: methFastcallKw(_sha3_shake_128_digest), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _sha3_shake_128_digest__doc__},
	{MlName: "hexdigest", MlMeth: methFastcallKw(_sha3_shake_128_hexdigest), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _sha3_shake_128_hexdigest__doc__},
	{MlName: "update", MlMeth: methO(_sha3_sha3_224_update), MlFlags: METH_O,
		MlDoc: _sha3_sha3_224_update__doc__},
}

const shake_128__doc__ = "shake_128([data], *, usedforsecurity=True) -> SHAKE object\n" +
	"\n" +
	"Return a new SHAKE hash object."

const shake_256__doc__ = "shake_256([data], *, usedforsecurity=True) -> SHAKE object\n" +
	"\n" +
	"Return a new SHAKE hash object."

// SHAKE128type and SHAKE256type are _sha3.shake_128 and shake_256
// (CPython's SHAKE128slots and SHAKE128_spec, SHAKE256slots and
// SHAKE256_spec; orochi: static types, see the header).
var (
	SHAKE128type TypeObject
	SHAKE256type TypeObject
)

// orochi: _sha3_traverse, _sha3_clear and _sha3_free disappear (see the
// header).

// _sha3_exec fills in the _sha3 module. orochi: C's init_sha3type(type,
// typespec) makes the heap type from typespec and adds it to the module;
// here the types are static (see the header), and PyModule_AddType adds
// them.
func _sha3_exec(ts *ThreadState, m Value) int {
	// orochi: the state that C allocates with the module (m_size).
	PyModule_SetState(m, &SHA3State{})
	st := sha3_get_state(m)

	init_sha3type := func(type_ **TypeObject, typespec *TypeObject) int {
		*type_ = typespec // PyType_FromModuleAndSpec(m, &typespec, NULL)
		if PyModule_AddType(ts, m, *type_) < 0 {
			return -1
		}
		return 0
	}

	if init_sha3type(&st.sha3_224_type, &SHA3_224type) < 0 {
		return -1
	}
	if init_sha3type(&st.sha3_256_type, &SHA3_256type) < 0 {
		return -1
	}
	if init_sha3type(&st.sha3_384_type, &SHA3_384type) < 0 {
		return -1
	}
	if init_sha3type(&st.sha3_512_type, &SHA3_512type) < 0 {
		return -1
	}
	if init_sha3type(&st.shake_128_type, &SHAKE128type) < 0 {
		return -1
	}
	if init_sha3type(&st.shake_256_type, &SHAKE256type) < 0 {
		return -1
	}

	if PyModule_AddStringConstant(ts, m, "implementation", "HACL") < 0 {
		return -1
	}
	if PyModule_AddIntConstant(ts, m, "_GIL_MINSIZE", HASHLIB_GIL_MINSIZE) < 0 {
		return -1
	}

	return 0
}

/* Initialize this module. */

// _sha3module is the definition of the _sha3 module.
var _sha3module = PyModuleDef{
	MName:  "_sha3",
	MExec:  _sha3_exec,
	MSlots: perInterpreterGILModuleSlots,
}

// PyInit__sha3 makes the _sha3 module.
func PyInit__sha3(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_sha3module)
}

// SHA3_TYPE is the type that SHA3_TYPE_SLOTS(type_slots_obj, type_doc,
// type_methods, type_getseters) and SHA3_TYPE_SPEC(type_spec_obj,
// type_name, type_slots) describe.
func SHA3_TYPE(type_name, type_doc string, type_methods []PyMethodDef, type_getseters []PyGetSetDef) TypeObject {
	return TypeObject{
		TpName:      "_sha3." + type_name,
		specSlots:   true,
		TpBasicsize: 48, // sizeof(SHA3object)
		TpDoc:       type_doc,
		TpMethods:   type_methods,
		TpGetset:    type_getseters,
		TpNew:       py_sha3_new,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_IMMUTABLETYPE |
			Py_TPFLAGS_HAVE_GC,
		layout: layoutOf[SHA3object](0),
	}
}

func init() {
	SHA3_224type = SHA3_TYPE("sha3_224", sha3_224__doc__, SHA3_methods, SHA3_getseters)
	SHA3_256type = SHA3_TYPE("sha3_256", sha3_256__doc__, SHA3_methods, SHA3_getseters)
	SHA3_384type = SHA3_TYPE("sha3_384", sha3_384__doc__, SHA3_methods, SHA3_getseters)
	SHA3_512type = SHA3_TYPE("sha3_512", sha3_512__doc__, SHA3_methods, SHA3_getseters)
	SHAKE128type = SHA3_TYPE("shake_128", shake_128__doc__, SHAKE_methods, SHAKE_getseters)
	SHAKE256type = SHA3_TYPE("shake_256", shake_256__doc__, SHAKE_methods, SHAKE_getseters)

	registerStaticType(&SHA3_224type)
	registerStaticType(&SHA3_256type)
	registerStaticType(&SHA3_384type)
	registerStaticType(&SHA3_512type)
	registerStaticType(&SHAKE128type)
	registerStaticType(&SHAKE256type)

	PyImport_AppendInittab("_sha3", PyInit__sha3)
}
