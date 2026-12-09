// Translates Modules/md5module.c of CPython 3.14.6 with
// Modules/clinic/md5module.c.h: the built-in module _md5, which hashlib
// falls back to when it has no _hashlib (orochi has none).
//
// orochi: how this differs from CPython:
//   - MD5 is Go's crypto/md5, with the same results, in place of HACL*'s
//     Hacl_Hash_MD5.c: the HACL* functions that the module calls
//     (Hacl_Hash_MD5_malloc, _copy, _update, _digest) are defined over it
//     below, where C includes their header. HACL*'s update fails with
//     MaximumLengthExceeded past 2**61 - 1 bytes in all, an error code that
//     the module ignores (it would take more than a billion years to get
//     there, says the comment of update); Go's hash keeps hashing.
//   - The type _md5.md5 is a static type, shared by all interpreters
//     (registerStaticType), with CPython's name, slots, flags (without
//     Py_TPFLAGS_HEAPTYPE), size and docstrings. CPython 3.14 makes it a heap
//     type per module object with PyType_FromModuleAndSpec, which orochi
//     does not have yet. So its __flags__ lack Py_TPFLAGS_HEAPTYPE, its
//     __dict__ has no __module__, and every _md5 module object of every
//     interpreter has the same type. Its Go name is MD5type, the name of
//     CPython's static type before it became a heap type.
//   - The module state (MD5State) holds that static type. Each module object
//     has one (PyModule_SetState in md5_exec, where C allocates m_size bytes
//     with the module). PyType_GetModuleState(cls), which cannot find the
//     module of a static type, is md5_get_state_by_cls, which returns
//     md5_static_state, the state that holds the same type.
//   - The C static update is md5_update: sha1module.c and blake2module.c
//     have statics of the same name, and the package is one namespace.
//   - Deallocation, GC traversal and clearing (MD5_traverse, MD5_dealloc,
//     _md5_traverse, _md5_clear, _md5_free) disappear: Go's collector frees
//     the objects and the hash states.
//   - The module's slots Py_mod_multiple_interpreters and Py_mod_gil have
//     no counterpart in orochi's PyModuleDef.

package vm

import (
	"crypto/md5"
	"hash"
)

/* MD5 module */

/* This module provides an interface to the MD5 algorithm */

/* See below for information about the original code this module was
   based upon. Additional work performed by:

   Andrew Kuchling (amk@amk.ca)
   Greg Stein (gstein@lyra.org)
   Trevor Perrin (trevp@trevp.net)

   Copyright (C) 2005-2007   Gregory P. Smith (greg@krypto.org)
   Licensed to PSF under a Contributor Agreement.

*/

/* MD5 objects */

/*[clinic input]
module _md5
class MD5Type "MD5object *" "&PyType_Type"
[clinic start generated code]*/

/* The MD5 block size and message digest sizes, in bytes */

const (
	MD5_BLOCKSIZE  = 64
	MD5_DIGESTSIZE = 16
)

/* --- _hacl/Hacl_Hash_MD5.h (orochi: over crypto/md5) ------------------ */

// Hacl_Hash_MD5_state_t is the state of an MD5 computation (orochi: a Go
// hash; see the header).
type Hacl_Hash_MD5_state_t struct {
	h hash.Hash
}

// Hacl_Hash_MD5_malloc returns the state of a new MD5 computation.
func Hacl_Hash_MD5_malloc() *Hacl_Hash_MD5_state_t {
	return &Hacl_Hash_MD5_state_t{h: md5.New()}
}

// Hacl_Hash_MD5_copy returns a copy of state, or nil when it cannot be
// copied (see hashlib_clone).
func Hacl_Hash_MD5_copy(state *Hacl_Hash_MD5_state_t) *Hacl_Hash_MD5_state_t {
	h := hashlib_clone(state.h, md5.New)
	if h == nil {
		return nil
	}
	return &Hacl_Hash_MD5_state_t{h: h}
}

// Hacl_Hash_MD5_update hashes the chunk_len bytes of chunk.
func Hacl_Hash_MD5_update(state *Hacl_Hash_MD5_state_t, chunk []byte, chunk_len uint32) Hacl_Streaming_Types_error_code {
	state.h.Write(chunk[:chunk_len])
	return Hacl_Streaming_Types_Success
}

// Hacl_Hash_MD5_digest writes the digest of the data hashed so far to
// output, leaving state as it is.
func Hacl_Hash_MD5_digest(state *Hacl_Hash_MD5_state_t, output []byte) {
	copy(output, state.h.Sum(nil))
}

// MD5object is an _md5.md5 object.
type MD5object struct {
	Object
	// Prevents undefined behavior via multiple threads entering the C API.
	hashlib_mutex // bool use_mutex; PyMutex mutex;
	hash_state    *Hacl_Hash_MD5_state_t
}

// _MD5object_CAST is the MD5object that op is.
func _MD5object_CAST(op Value) *MD5object { return cast[MD5object](op.O) }

/* --- Modules/clinic/md5module.c.h -------------------------------------- */

const MD5Type_copy__doc__ = "copy($self, /)\n" +
	"--\n" +
	"\n" +
	"Return a copy of the hash object."

// MD5Type_copy is the parsing of copy()'s arguments that Argument Clinic
// generates.
func MD5Type_copy(ts *ThreadState, self Value, cls *TypeObject, args []Value, kwnames *TupleObject) Value {
	if builtinNargs(args, kwnames) != 0 || (kwnames != nil && len(kwnames.ObItem) != 0) {
		PyErr_SetString(ts, PyExc_TypeError, "copy() takes no arguments")
		return NULL
	}
	return MD5Type_copy_impl(ts, _MD5object_CAST(self), cls)
}

const MD5Type_digest__doc__ = "digest($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the digest value as a bytes object."

// MD5Type_digest is digest().
func MD5Type_digest(ts *ThreadState, self Value) Value {
	return MD5Type_digest_impl(ts, _MD5object_CAST(self))
}

const MD5Type_hexdigest__doc__ = "hexdigest($self, /)\n" +
	"--\n" +
	"\n" +
	"Return the digest value as a string of hexadecimal digits."

// MD5Type_hexdigest is hexdigest().
func MD5Type_hexdigest(ts *ThreadState, self Value) Value {
	return MD5Type_hexdigest_impl(ts, _MD5object_CAST(self))
}

const MD5Type_update__doc__ = "update($self, obj, /)\n" +
	"--\n" +
	"\n" +
	"Update this hash object's state with the provided string."

// MD5Type_update is update(obj).
func MD5Type_update(ts *ThreadState, self, obj Value) Value {
	return_value := NULL

	return_value = MD5Type_update_impl(ts, _MD5object_CAST(self), obj)

	return return_value
}

const _md5_md5__doc__ = "md5($module, /, data=b'', *, usedforsecurity=True, string=None)\n" +
	"--\n" +
	"\n" +
	"Return a new MD5 hash object; optionally initialized with a string."

var _md5_md5__parser = _PyArg_Parser{
	keywords: []string{"data", "usedforsecurity", "string"},
	fname:    "md5",
}

// _md5_md5 is the parsing of md5()'s arguments that Argument Clinic
// generates.
func _md5_md5(ts *ThreadState, module Value, args []Value, kwnames *TupleObject) Value {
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

	args = _PyArg_UnpackKeywords(ts, args, nargs, nil, kwnames, &_md5_md5__parser,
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
	return_value = _md5_md5_impl(ts, module, data, usedforsecurity, string_obj)

exit:
	return return_value
}

/* --- Modules/md5module.c ------------------------------------------------ */

// MD5State is the state of the _md5 module (orochi: see the header).
type MD5State struct {
	md5_type *TypeObject
}

// md5_static_state is the state that md5_get_state_by_cls returns
// (orochi: see the header).
var md5_static_state = MD5State{md5_type: &MD5type}

// md5_get_state returns the state of the module.
func md5_get_state(module Value) *MD5State {
	state := asModule(module).mdState // PyModule_GetState(module)
	return state.(*MD5State)
}

// md5_get_state_by_cls returns the state of the module of the type cls
// (C's PyType_GetModuleState(cls); orochi: see the header).
func md5_get_state_by_cls(cls *TypeObject) *MD5State {
	return &md5_static_state
}

// newMD5object returns a new _md5.md5 object without a hash state.
func newMD5object(st *MD5State) *MD5object {
	md5 := &MD5object{Object: Object{ObType: st.md5_type}} // PyObject_GC_New(MD5object, st->md5_type)
	HASHLIB_INIT_MUTEX(&md5.hashlib_mutex)

	return md5
}

/* Internal methods for a hash object */

// orochi: MD5_traverse and MD5_dealloc disappear (see the header).

/* External methods for a hash object */

/*[clinic input]
MD5Type.copy

    cls: defining_class

Return a copy of the hash object.
[clinic start generated code]*/

func MD5Type_copy_impl(ts *ThreadState, self *MD5object, cls *TypeObject) Value {
	st := md5_get_state_by_cls(cls) // PyType_GetModuleState(cls)

	var newobj *MD5object
	if newobj = newMD5object(st); newobj == nil {
		return NULL
	}

	ENTER_HASHLIB(ts, &self.hashlib_mutex)
	newobj.hash_state = Hacl_Hash_MD5_copy(self.hash_state)
	LEAVE_HASHLIB(&self.hashlib_mutex)
	if newobj.hash_state == nil {
		return PyErr_NoMemory(ts)
	}
	return valueOf(newobj)
}

/*[clinic input]
MD5Type.digest

Return the digest value as a bytes object.
[clinic start generated code]*/

func MD5Type_digest_impl(ts *ThreadState, self *MD5object) Value {
	var digest [MD5_DIGESTSIZE]byte
	ENTER_HASHLIB(ts, &self.hashlib_mutex)
	Hacl_Hash_MD5_digest(self.hash_state, digest[:])
	LEAVE_HASHLIB(&self.hashlib_mutex)
	return PyBytes_FromStringAndSize(string(digest[:MD5_DIGESTSIZE]))
}

/*[clinic input]
MD5Type.hexdigest

Return the digest value as a string of hexadecimal digits.
[clinic start generated code]*/

func MD5Type_hexdigest_impl(ts *ThreadState, self *MD5object) Value {
	var digest [MD5_DIGESTSIZE]byte
	ENTER_HASHLIB(ts, &self.hashlib_mutex)
	Hacl_Hash_MD5_digest(self.hash_state, digest[:])
	LEAVE_HASHLIB(&self.hashlib_mutex)

	const hexdigits = "0123456789abcdef"
	var digest_hex [MD5_DIGESTSIZE * 2]byte
	str := 0
	for i := 0; i < MD5_DIGESTSIZE; i++ {
		byte_ := digest[i]
		digest_hex[str] = hexdigits[byte_>>4]
		str++
		digest_hex[str] = hexdigits[byte_&0x0f]
		str++
	}
	// PyUnicode_FromStringAndSize(digest_hex, sizeof(digest_hex))
	return PyUnicode_FromString(string(digest_hex[:]))
}

// md5_update hashes the len bytes of buf (C's update; orochi: see the
// header).
func md5_update(state *Hacl_Hash_MD5_state_t, buf []byte, len int) {
	/*
	 * Note: we explicitly ignore the error code on the basis that it would
	 * take more than 1 billion years to overflow the maximum admissible length
	 * for MD5 (2^61 - 1).
	 */
	// #if PY_SSIZE_T_MAX > UINT32_MAX
	for uint64(len) > hashlib_UINT32_MAX {
		_ = Hacl_Hash_MD5_update(state, buf, uint32(hashlib_UINT32_MAX))
		len -= int(hashlib_UINT32_MAX)
		buf = buf[hashlib_UINT32_MAX:]
	}
	// #endif
	/* cast to uint32_t is now safe */
	_ = Hacl_Hash_MD5_update(state, buf, uint32(len))
}

/*[clinic input]
MD5Type.update

    obj: object
    /

Update this hash object's state with the provided string.
[clinic start generated code]*/

func MD5Type_update_impl(ts *ThreadState, self *MD5object, obj Value) Value {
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
		md5_update(self.hash_state, buf.Buf, buf.Len)
		PyMutex_Unlock(&self.mutex)
		PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
	} else {
		md5_update(self.hash_state, buf.Buf, buf.Len)
	}

	PyBuffer_Release(ts, &buf)
	return Py_None
}

// MD5_methods are the methods of _md5.md5.
var MD5_methods = []PyMethodDef{
	{MlName: "copy", MlMeth: methMethod(MD5Type_copy), MlFlags: METH_METHOD | METH_FASTCALL | METH_KEYWORDS,
		MlDoc: MD5Type_copy__doc__},
	{MlName: "digest", MlMeth: methNoargs(MD5Type_digest), MlFlags: METH_NOARGS,
		MlDoc: MD5Type_digest__doc__},
	{MlName: "hexdigest", MlMeth: methNoargs(MD5Type_hexdigest), MlFlags: METH_NOARGS,
		MlDoc: MD5Type_hexdigest__doc__},
	{MlName: "update", MlMeth: methO(MD5Type_update), MlFlags: METH_O,
		MlDoc: MD5Type_update__doc__},
}

// MD5_get_block_size is the getter of block_size.
func MD5_get_block_size(ts *ThreadState, self Value, closure any) Value {
	return PyLong_FromLong(MD5_BLOCKSIZE)
}

// MD5_get_name is the getter of name.
func MD5_get_name(ts *ThreadState, self Value, closure any) Value {
	return PyUnicode_FromString("md5") // PyUnicode_FromStringAndSize("md5", 3)
}

// md5_get_digest_size is the getter of digest_size.
func md5_get_digest_size(ts *ThreadState, self Value, closure any) Value {
	return PyLong_FromLong(MD5_DIGESTSIZE)
}

// MD5_getseters are the getters of _md5.md5.
var MD5_getseters = []PyGetSetDef{
	{Name: "block_size", Get: MD5_get_block_size},
	{Name: "name", Get: MD5_get_name},
	{Name: "digest_size", Get: md5_get_digest_size},
}

// MD5type is _md5.md5 (CPython's md5_type_slots and md5_type_spec;
// orochi: a static type, see the header).
var MD5type TypeObject

/* The single module-level function: new() */

/*[clinic input]
_md5.md5

    data: object(c_default="NULL") = b''
    *
    usedforsecurity: bool = True
    string as string_obj: object(c_default="NULL") = None

Return a new MD5 hash object; optionally initialized with a string.
[clinic start generated code]*/

func _md5_md5_impl(ts *ThreadState, module, data Value, usedforsecurity int, string_obj Value) Value {
	var string Value
	if _Py_hashlib_data_argument(ts, &string, data, string_obj) < 0 {
		return NULL
	}

	var new *MD5object
	var buf Py_buffer

	if !string.IsNULL() {
		if GET_BUFFER_VIEW_OR_ERROR(ts, string, &buf) < 0 { // GET_BUFFER_VIEW_OR_ERROUT(string, &buf)
			return NULL
		}
	}

	st := md5_get_state(module)
	if new = newMD5object(st); new == nil {
		if !string.IsNULL() {
			PyBuffer_Release(ts, &buf)
		}
		return NULL
	}

	new.hash_state = Hacl_Hash_MD5_malloc()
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
			md5_update(new.hash_state, buf.Buf, buf.Len)
			PyEval_RestoreThread(_save) // Py_END_ALLOW_THREADS
		} else {
			md5_update(new.hash_state, buf.Buf, buf.Len)
		}
		PyBuffer_Release(ts, &buf)
	}

	return valueOf(new)
}

/* List of functions exported by this module */

// MD5_functions are the functions of the _md5 module.
var MD5_functions = []PyMethodDef{
	{MlName: "md5", MlMeth: methFastcallKw(_md5_md5), MlFlags: METH_FASTCALL | METH_KEYWORDS,
		MlDoc: _md5_md5__doc__},
}

// orochi: _md5_traverse, _md5_clear and _md5_free disappear (see the
// header).

/* Initialize this module. */

// md5_exec fills in the _md5 module. orochi: C makes the heap type from
// md5_type_spec; here the type is static (see the header).
func md5_exec(ts *ThreadState, m Value) int {
	// orochi: the state that C allocates with the module (m_size).
	PyModule_SetState(m, &MD5State{})
	st := md5_get_state(m)

	st.md5_type = &MD5type // PyType_FromModuleAndSpec(m, &md5_type_spec, NULL)

	if PyModule_AddObjectRef(ts, m, "MD5Type", typeValue(st.md5_type)) < 0 {
		return -1
	}
	if PyModule_AddIntConstant(ts, m, "_GIL_MINSIZE", HASHLIB_GIL_MINSIZE) < 0 {
		return -1
	}

	return 0
}

// _md5module is the definition of the _md5 module.
var _md5module = PyModuleDef{
	MName:    "_md5",
	MMethods: MD5_functions,
	MExec:    md5_exec,
}

// PyInit__md5 makes the _md5 module.
func PyInit__md5(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_md5module)
}

func init() {
	// md5_type_slots and md5_type_spec.
	MD5type = TypeObject{
		TpName:      "_md5.md5",
		TpBasicsize: 32, // sizeof(MD5object)
		TpMethods:   MD5_methods,
		TpGetset:    MD5_getseters,
		TpFlags: Py_TPFLAGS_DEFAULT | Py_TPFLAGS_DISALLOW_INSTANTIATION |
			Py_TPFLAGS_IMMUTABLETYPE | Py_TPFLAGS_HAVE_GC,
		layout: layoutOf[MD5object](0),
	}

	registerStaticType(&MD5type)

	PyImport_AppendInittab("_md5", PyInit__md5)
}
