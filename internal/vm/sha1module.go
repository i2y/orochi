// Translates Modules/sha1module.c of CPython 3.14.6 with
// Modules/clinic/sha1module.c.h: the built-in module _sha1, which hashlib
// falls back to when it has no _hashlib (orochi has none).
//
// orochi: how this differs from CPython:
//   - SHA-1 is Go's crypto/sha1, with the same results, in place of HACL*'s
//     Hacl_Hash_SHA1.c: the HACL* functions that the module calls
//     (Hacl_Hash_SHA1_malloc, _copy, _update, _digest) are defined over it
//     below, where C includes their header. HACL*'s update fails with
//     MaximumLengthExceeded past 2**61 - 1 bytes in all, an error code that
//     the module ignores (it would take more than a billion years to get
//     there, says the comment of update); Go's hash keeps hashing.
//   - The type _sha1.sha1 is a static type, shared by all interpreters
//     (registerStaticType), with CPython's name, slots, flags (without
//     Py_TPFLAGS_HEAPTYPE), size and docstrings. CPython 3.14 makes it a heap
//     type per module object with PyType_FromModuleAndSpec, which orochi
//     does not have yet. So its __flags__ lack Py_TPFLAGS_HEAPTYPE, its
//     __dict__ has no __module__, and every _sha1 module object of every
//     interpreter has the same type. Its Go name is SHA1type, the name of
//     CPython's static type before it became a heap type.
//   - The module state (SHA1State) holds that static type. Each module object
//     has one (PyModule_SetState in _sha1_exec, where C allocates m_size
//     bytes with the module). _PyType_GetModuleState(cls), which cannot find
//     the module of a static type, is sha1_get_state_by_cls, which returns
//     sha1_static_state, the state that holds the same type.
//   - The field lock of SHA1object (a PyThread_type_lock that nothing uses)
//     is left out; __basicsize__ keeps C's size, which counts it.
//   - The C static update is sha1_update: md5module.c and blake2module.c
//     have statics of the same name, and the package is one namespace.
//   - Deallocation, GC traversal and clearing (SHA1_traverse, SHA1_dealloc,
//     _sha1_traverse, _sha1_clear, _sha1_free) disappear: Go's collector
//     frees the objects and the hash states.
//   - The module's slots Py_mod_multiple_interpreters and Py_mod_gil have
//     no counterpart in orochi's PyModuleDef.

package vm

import (
	"crypto/sha1"
	"hash"
)

/* SHA1 module */

/* This module provides an interface to the SHA1 algorithm */

/* See below for information about the original code this module was
   based upon. Additional work performed by:

   Andrew Kuchling (amk@amk.ca)
   Greg Stein (gstein@lyra.org)
   Trevor Perrin (trevp@trevp.net)

   Copyright (C) 2005-2007   Gregory P. Smith (greg@krypto.org)
   Licensed to PSF under a Contributor Agreement.

*/

/* SHA1 objects */

/*[clinic input]
module _sha1
class SHA1Type "SHA1object *" "&PyType_Type"
[clinic start generated code]*/

/* The SHA1 block size and message digest sizes, in bytes */

const (
	SHA1_BLOCKSIZE  = 64
	SHA1_DIGESTSIZE = 20
)

/* --- _hacl/Hacl_Hash_SHA1.h (orochi: over crypto/sha1) ---------------- */

// Hacl_Hash_SHA1_state_t is the state of a SHA-1 computation (orochi: a Go
// hash; see the header).
type Hacl_Hash_SHA1_state_t struct {
	h hash.Hash
}

// Hacl_Hash_SHA1_malloc returns the state of a new SHA-1 computation.
func Hacl_Hash_SHA1_malloc() *Hacl_Hash_SHA1_state_t {
	return &Hacl_Hash_SHA1_state_t{h: sha1.New()}
}

// Hacl_Hash_SHA1_copy returns a copy of state, or nil when it cannot be
// copied (see hashlib_clone).
func Hacl_Hash_SHA1_copy(state *Hacl_Hash_SHA1_state_t) *Hacl_Hash_SHA1_state_t {
	h := hashlib_clone(state.h, sha1.New)
	if h == nil {
		return nil
	}
	return &Hacl_Hash_SHA1_state_t{h: h}
}

// Hacl_Hash_SHA1_update hashes the chunk_len bytes of chunk.
func Hacl_Hash_SHA1_update(state *Hacl_Hash_SHA1_state_t, chunk []byte, chunk_len uint32) Hacl_Streaming_Types_error_code {
	state.h.Write(chunk[:chunk_len])
	return Hacl_Streaming_Types_Success
}

// Hacl_Hash_SHA1_digest writes the digest of the data hashed so far to
// output, leaving state as it is.
func Hacl_Hash_SHA1_digest(state *Hacl_Hash_SHA1_state_t, output []byte) {
	copy(output, state.h.Sum(nil))
}

// SHA1object is a _sha1.sha1 object.
type SHA1object struct {
	Object
	// Prevents undefined behavior via multiple threads entering the C API.
	hashlib_mutex // bool use_mutex; PyMutex mutex;
	// orochi: PyThread_type_lock lock; is left out (see the header).
	hash_state *Hacl_Hash_SHA1_state_t
}

// _SHA1object_CAST is the SHA1object that op is.
func _SHA1object_CAST(op Value) *SHA1object { return cast[SHA1object](op.O) }

/* --- Modules/clinic/sha1module.c.h ------------------------------------- */

const SHA1Type_copy__doc__ = "copy($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a copy of the hash object."

// SHA1Type_copy is the parsing of copy()'s arguments that Argument Clinic
// generates.
func SHA1Type_copy(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	if builtinNargs(args, kwnames) != 0 || (kwnames != nil && len(kwnames.ObItem) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "copy() takes no arguments")
		return NULL
	}
	return SHA1Type_copy_impl(ts, _SHA1object_CAST(self), cls)
}

const SHA1Type_digest__doc__ = "digest($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the digest value as a bytes object."

// SHA1Type_digest is digest().
func SHA1Type_digest(ts *ThreadState, self Value) Value {
	return SHA1Type_digest_impl(ts, _SHA1object_CAST(self))
}

const SHA1Type_hexdigest__doc__ = "hexdigest($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the digest value as a string of hexadecimal digits."

// SHA1Type_hexdigest is hexdigest().
func SHA1Type_hexdigest(ts *ThreadState, self Value) Value {
	return SHA1Type_hexdigest_impl(ts, _SHA1object_CAST(self))
}

const SHA1Type_update__doc__ = "update($self, obj, /)\n" +
	"--\n" +
	"\n" +
	"Update this hash object's state with the provided string."

// SHA1Type_update is update(obj).
func SHA1Type_update(ts *ThreadState, self, obj Value) Value {
	return_value := NULL

	return_value = SHA1Type_update_impl(ts, _SHA1object_CAST(self), obj)

	return return_value
}

const _sha1_sha1__doc__ = "sha1($module, /, data=b'', *, usedforsecurity=True, string=None)\n" +
	"--\n" +
	"\n" +
	"Return a new SHA1 hash object; optionally initialized with a string."

var _sha1_sha1__parser = _PyArg_Parser{
	keywords: []string{"data", "usedforsecurity", "string"},
	fname:    "sha1",
}

// _sha1_sha1 is the parsing of sha1()'s arguments that Argument Clinic
// generates.
func _sha1_sha1(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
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

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_sha1_sha1__parser,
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
	return_value = _sha1_sha1_impl(ts, module, data, usedforsecurity, string_obj)

exit:
	return return_value
}

/* --- Modules/sha1module.c ----------------------------------------------- */

// SHA1State is the state of the _sha1 module (orochi: see the header).
type SHA1State struct {
	sha1_type *TypeObject
}

// sha1_static_state is the state that sha1_get_state_by_cls returns
// (orochi: see the header).
var sha1_static_state = SHA1State{sha1_type: &SHA1type}

// sha1_get_state returns the state of the module.
func sha1_get_state(module Value) *SHA1State {
	state := asModule(module).mdState // PyModule_GetState(module)
	return state.(*SHA1State)
}

// sha1_get_state_by_cls returns the state of the module of the type cls
// (C's _PyType_GetModuleState(cls); orochi: see the header).
func sha1_get_state_by_cls(cls *TypeObject) *SHA1State {
	return &sha1_static_state
}

// newSHA1object returns a new _sha1.sha1 object without a hash state.
func newSHA1object(st *SHA1State) *SHA1object {
	sha := &SHA1object{Object: Object{ObType: st.sha1_type}} // PyObject_GC_New(SHA1object, st->sha1_type)
	HASHLIB_INIT_MUTEX(&sha.hashlib_mutex)

	return sha
}

/* Internal methods for a hash object */

// orochi: SHA1_traverse and SHA1_dealloc disappear (see the header).

/* External methods for a hash object */

/*[clinic input]
SHA1Type.copy

    cls: defining_class

Return a copy of the hash object.
[clinic start generated code]*/

func SHA1Type_copy_impl(ts *ThreadState, self *SHA1object, cls *TypeObject) Value {
	st := sha1_get_state_by_cls(cls) // _PyType_GetModuleState(cls)

	var newobj *SHA1object
	if newobj = newSHA1object(st); newobj == nil {
		return NULL
	}

	ENTER_HASHLIB(ts, &self.hashlib_mutex)
	newobj.hash_state = Hacl_Hash_SHA1_copy(self.hash_state)
	LEAVE_HASHLIB(&self.hashlib_mutex)
	if newobj.hash_state == nil {
		return PyErr_NoMemory(ts)
	}
	return valueOf(newobj)
}

/*[clinic input]
SHA1Type.digest

Return the digest value as a bytes object.
[clinic start generated code]*/

func SHA1Type_digest_impl(ts *ThreadState, self *SHA1object) Value {
	var digest [SHA1_DIGESTSIZE]byte
	ENTER_HASHLIB(ts, &self.hashlib_mutex)
	Hacl_Hash_SHA1_digest(self.hash_state, digest[:])
	LEAVE_HASHLIB(&self.hashlib_mutex)
	return PyBytes_FromStringAndSize(string(digest[:SHA1_DIGESTSIZE]))
}

/*[clinic input]
SHA1Type.hexdigest

Return the digest value as a string of hexadecimal digits.
[clinic start generated code]*/

func SHA1Type_hexdigest_impl(ts *ThreadState, self *SHA1object) Value {
	var digest [SHA1_DIGESTSIZE]byte
	ENTER_HASHLIB(ts, &self.hashlib_mutex)
	Hacl_Hash_SHA1_digest(self.hash_state, digest[:])
	LEAVE_HASHLIB(&self.hashlib_mutex)
	return _Py_strhex(ts, digest[:SHA1_DIGESTSIZE])
}

// sha1_update hashes the len bytes of buf (C's update; orochi: see the
// header).
func sha1_update(state *Hacl_Hash_SHA1_state_t, buf []byte, len int) {
	/*
	 * Note: we explicitly ignore the error code on the basis that it would
	 * take more than 1 billion years to overflow the maximum admissible length
	 * for SHA-1 (2^61 - 1).
	 */
	// #if PY_SSIZE_T_MAX > UINT32_MAX
	for uint64(len) > hashlib_UINT32_MAX {
		_ = Hacl_Hash_SHA1_update(state, buf, uint32(hashlib_UINT32_MAX))
		len -= int(hashlib_UINT32_MAX)
		buf = buf[hashlib_UINT32_MAX:]
	}
	// #endif
	/* cast to uint32_t is now safe */
	_ = Hacl_Hash_SHA1_update(state, buf, uint32(len))
}

/*[clinic input]
SHA1Type.update

    obj: object
    /

Update this hash object's state with the provided string.
[clinic start generated code]*/

func SHA1Type_update_impl(ts *ThreadState, self *SHA1object, obj Value) Value {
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
		PyMutex_Lock(nil, &self.mutex)
		sha1_update(self.hash_state, buf.Buf, buf.Len)
		PyMutex_Unlock(&self.mutex)
		PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
	} else {
		sha1_update(self.hash_state, buf.Buf, buf.Len)
	}

	PyBuffer_Release(ts, &buf)
	return Py_None
}

// SHA1_methods are the methods of _sha1.sha1.
var SHA1_methods = []PyMethodDef{
	{MlName: "copy", MlMeth: methMethod(SHA1Type_copy), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS,
		MlDoc: SHA1Type_copy__doc__},
	{MlName: "digest", MlMeth: methNoargs(SHA1Type_digest), MlFlags: METH_NOARGS,
		MlDoc: SHA1Type_digest__doc__},
	{MlName: "hexdigest", MlMeth: methNoargs(SHA1Type_hexdigest), MlFlags: METH_NOARGS,
		MlDoc: SHA1Type_hexdigest__doc__},
	{MlName: "update", MlMeth: methO(SHA1Type_update), MlFlags: METH_O,
		MlDoc: SHA1Type_update__doc__},
}

// SHA1_get_block_size is the getter of block_size.
func SHA1_get_block_size(ts *ThreadState, self Value, closure any) Value {
	return PyLong_FromLong(SHA1_BLOCKSIZE)
}

// SHA1_get_name is the getter of name.
func SHA1_get_name(ts *ThreadState, self Value, closure any) Value {
	return PyUnicode_FromString("sha1") // PyUnicode_FromStringAndSize("sha1", 4)
}

// sha1_get_digest_size is the getter of digest_size.
func sha1_get_digest_size(ts *ThreadState, self Value, closure any) Value {
	return PyLong_FromLong(SHA1_DIGESTSIZE)
}

// SHA1_getseters are the getters of _sha1.sha1.
var SHA1_getseters = []PyGetSetDef{
	{Name: "block_size", Get: SHA1_get_block_size},
	{Name: "name", Get: SHA1_get_name},
	{Name: "digest_size", Get: sha1_get_digest_size},
}

// SHA1type is _sha1.sha1 (CPython's sha1_type_slots and sha1_type_spec;
// orochi: a static type, see the header).
var SHA1type TypeObject

/* The single module-level function: new() */

/*[clinic input]
_sha1.sha1

    data: object(c_default="NULL") = b''
    *
    usedforsecurity: bool = True
    string as string_obj: object(c_default="NULL") = None

Return a new SHA1 hash object; optionally initialized with a string.
[clinic start generated code]*/

func _sha1_sha1_impl(ts *ThreadState, module, data Value, usedforsecurity int, string_obj Value) Value {
	var new *SHA1object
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

	st := sha1_get_state(module)
	if new = newSHA1object(st); new == nil {
		if !string.IsNULL() {
			PyBuffer_Release(ts, &buf)
		}
		return NULL
	}

	new.hash_state = Hacl_Hash_SHA1_malloc()

	if new.hash_state == nil {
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
			sha1_update(new.hash_state, buf.Buf, buf.Len)
			PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
		} else {
			sha1_update(new.hash_state, buf.Buf, buf.Len)
		}
		PyBuffer_Release(ts, &buf)
	}

	return valueOf(new)
}

/* List of functions exported by this module */

// SHA1_functions are the functions of the _sha1 module.
var SHA1_functions = []PyMethodDef{
	{MlName: "sha1", MlMeth: methFastcallKw(_sha1_sha1), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _sha1_sha1__doc__},
}

// orochi: _sha1_traverse, _sha1_clear and _sha1_free disappear (see the
// header).

// _sha1_exec fills in the _sha1 module. orochi: C makes the heap type from
// sha1_type_spec; here the type is static (see the header).
func _sha1_exec(ts *ThreadState, module Value) int {
	// orochi: the state that C allocates with the module (m_size).
	PyModule_SetState(module, &SHA1State{})
	st := sha1_get_state(module)

	st.sha1_type = &SHA1type // PyType_FromModuleAndSpec(module, &sha1_type_spec, NULL)
	if PyModule_AddObjectRef(ts, module,
		"SHA1Type",
		typeValue(st.sha1_type)) < 0 {
		return -1
	}
	if PyModule_AddIntConstant(ts, module,
		"_GIL_MINSIZE",
		HASHLIB_GIL_MINSIZE) < 0 {
		return -1
	}

	return 0
}

/* Initialize this module. */

// _sha1module is the definition of the _sha1 module.
var _sha1module = PyModuleDef{
	MName:    "_sha1",
	MMethods: SHA1_functions,
	MExec:    _sha1_exec,
}

// PyInit__sha1 makes the _sha1 module.
func PyInit__sha1(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_sha1module)
}

func init() {
	// sha1_type_slots and sha1_type_spec.
	SHA1type = TypeObject{
		TpName:      "_sha1.sha1",
		TpBasicsize: 40, // sizeof(SHA1object), with its unused lock
		TpMethods:   SHA1_methods,
		TpGetset:    SHA1_getseters,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_DISALLOW_INSTANTIATION |
			Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_HAVE_GC,
		layout: layoutOf[SHA1object](0),
	}

	registerStaticType(&SHA1type)

	PyImport_AppendInittab("_sha1", PyInit__sha1)
}
