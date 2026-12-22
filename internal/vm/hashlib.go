// Translates Modules/hashlib.h of CPython 3.15.3: the code that the built-in
// hash modules (md5module.go, sha1module.go, sha2module.go, sha3module.go,
// blake2module.go) share: the buffer checks of their update methods and
// constructors, the lock of a hash object, HASHLIB_GIL_MINSIZE and the
// handling of the data and string arguments of their constructors.
//
// orochi: how this differs from CPython:
//   - The macros become functions. GET_BUFFER_VIEW_OR_ERROR returns -1 with
//     an exception set where C runs its erraction, which the caller then runs
//     (return NULL for GET_BUFFER_VIEW_OR_ERROUT, goto error, ...).
//   - The two fields that the macros ENTER_HASHLIB, LEAVE_HASHLIB and
//     HASHLIB_INIT_MUTEX use (bool use_mutex; PyMutex mutex;) are the
//     struct hashlib_mutex, which the objects of the hash modules embed, so
//     that their fields are still self.use_mutex and self.mutex. orochi has
//     a GIL, so HASHLIB_INIT_MUTEX is the branch of the build with the GIL
//     (use_mutex starts false).
//   - The hash modules compute MD5, SHA-1, SHA-2 and SHA-3 with Go's
//     crypto packages in place of HACL* (Modules/_hacl), which have the same
//     results; each module file defines the HACL* functions it calls over
//     them. A HACL* copy function becomes hashlib_clone here.
//   - hashlib_UINT32_MAX, which is not in hashlib.h, is UINT32_MAX for the
//     loops of the hash modules that pass HACL* at most UINT32_MAX bytes at
//     a time.

package vm

import (
	"encoding"
	"hash"
	"math"
)

/* Common code for use by all hashlib related modules. */

/*
 * Given a PyObject* obj, fill in the Py_buffer* viewp with the result
 * of PyObject_GetBuffer.  Sets an exception and issues the erraction
 * on any errors, e.g. 'return NULL' or 'goto error'.
 */

// GET_BUFFER_VIEW_OR_ERROR fills in viewp with the result of
// PyObject_GetBuffer(obj, viewp, PyBUF_SIMPLE). It returns 0, or -1 with an
// exception set, where C runs its erraction (orochi: see the header).
// GET_BUFFER_VIEW_OR_ERROUT(obj, viewp) is
// GET_BUFFER_VIEW_OR_ERROR(obj, viewp, return NULL).
func GET_BUFFER_VIEW_OR_ERROR(ts *ThreadState, obj Value, viewp *Py_buffer) int {
	if PyUnicode_Check(obj) {
		PyErr_SetString(ts, PyExc_TypeError,
			"Strings must be encoded before hashing")
		return -1 // erraction
	}
	if !PyObject_CheckBuffer(obj) {
		PyErr_SetString(ts, PyExc_TypeError,
			"object supporting the buffer API required")
		return -1 // erraction
	}
	if PyObject_GetBuffer(ts, obj, viewp, PyBUF_SIMPLE) == -1 {
		return -1 // erraction
	}
	if viewp.Ndim > 1 {
		PyErr_SetString(ts, PyExc_BufferError,
			"Buffer must be single dimension")
		PyBuffer_Release(ts, viewp)
		return -1 // erraction
	}
	return 0
}

/*
 * Helper code to synchronize access to the hash object when the GIL is
 * released around a CPU consuming hashlib operation. All code paths that
 * access a mutable part of obj must be enclosed in an ENTER_HASHLIB /
 * LEAVE_HASHLIB block or explicitly acquire and release the lock inside
 * a PY_BEGIN / END_ALLOW_THREADS block if they wish to release the GIL for
 * an operation.
 *
 * These only drop the GIL if the lock acquisition itself is likely to
 * block. Thus the non-blocking acquire gating the GIL release for a
 * blocking lock acquisition. The intent of these macros is to surround
 * the assumed always "fast" operations that you aren't releasing the
 * GIL around.  Otherwise use code similar to what you see in hash
 * function update() methods.
 */

// hashlib_mutex is the fields use_mutex and mutex of the objects of the hash
// modules, which embed it (orochi: see the header).
type hashlib_mutex struct {
	// Prevents undefined behavior via multiple threads entering the C API.
	use_mutex bool
	mutex     PyMutex
}

// ENTER_HASHLIB locks the hash object obj, if it uses its mutex. ts is the
// thread state of the caller.
func ENTER_HASHLIB(ts *ThreadState, obj *hashlib_mutex) {
	if obj.use_mutex {
		PyMutex_Lock(ts, &obj.mutex)
	}
}

// LEAVE_HASHLIB unlocks the hash object obj, if it uses its mutex.
func LEAVE_HASHLIB(obj *hashlib_mutex) {
	if obj.use_mutex {
		PyMutex_Unlock(&obj.mutex)
	}
}

// HASHLIB_INIT_MUTEX initializes the mutex of a new hash object (the branch
// of the build with the GIL: orochi has one).
func HASHLIB_INIT_MUTEX(obj *hashlib_mutex) {
	obj.mutex = PyMutex{}
	obj.use_mutex = false
}

/* TODO(gpshead): We should make this a module or class attribute
 * to allow the user to optimize based on the platform they're using. */

// HASHLIB_GIL_MINSIZE is the size of data from which the hash modules
// release the GIL while they hash it.
const HASHLIB_GIL_MINSIZE = 2048

// hashlib_UINT32_MAX is C's UINT32_MAX in the loops of the hash modules that
// pass HACL* at most UINT32_MAX bytes at a time (C compiles them where
// PY_SSIZE_T_MAX > UINT32_MAX). orochi: a variable, not a constant, so that
// the loops also compile where int has 32 bits, where they never run.
var hashlib_UINT32_MAX uint64 = math.MaxUint32

// _Py_hashlib_data_argument sets *res to the data argument of a hash
// constructor, given as data or as string. It returns 1 when there is one, 0
// when there is none (*res is NULL), and -1 with an exception set when both
// are given, or when the DeprecationWarning of string is an error.
func _Py_hashlib_data_argument(ts *ThreadState, res *Value, data, string Value) int {
	if !data.IsNULL() && string.IsNULL() {
		// called as H(data) or H(data=...)
		*res = data
		return 1
	} else if data.IsNULL() && !string.IsNULL() {
		// called as H(string=...)
		if PyErr_WarnEx(ts, PyExc_DeprecationWarning,
			"the 'string' keyword parameter is deprecated since "+
				"Python 3.15 and slated for removal in Python 3.19; "+
				"use the 'data' keyword parameter or pass the data "+
				"to hash as a positional argument instead", 1) < 0 {
			*res = NULL
			return -1
		}
		*res = string
		return 1
	} else if data.IsNULL() && string.IsNULL() {
		// fast path when no data is given
		*res = NULL
		return 0
	} else {
		// called as H(data=..., string)
		*res = NULL
		PyErr_SetString(ts, PyExc_TypeError,
			"'data' and 'string' are mutually exclusive "+
				"and support for 'string' keyword parameter "+
				"is slated for removal in a future version.")
		return -1
	}
}

// hashlib_clone returns a copy of the state of the Go hash h, or nil when it
// cannot be copied. orochi: the copy functions of HACL* (Hacl_Hash_MD5_copy
// and the others) over Go's hashes, which clone through hash.Cloner (Go
// 1.25), or else through their binary marshaling into fresh(), a new hash of
// the same function (as with GOFIPS140=v1.0.0, whose hashes may not clone).
// HACL*'s copy functions return NULL only when they cannot allocate, where
// the hash modules raise MemoryError; Go's allocator does not fail, and
// the hashes of the standard library can always be marshaled, so the nil
// result is not expected.
func hashlib_clone(h hash.Hash, fresh func() hash.Hash) hash.Hash {
	if c, ok := h.(hash.Cloner); ok {
		if h2, err := c.Clone(); err == nil {
			return h2
		}
	}
	m, ok := h.(encoding.BinaryMarshaler)
	if !ok {
		return nil
	}
	b, err := m.MarshalBinary()
	if err != nil {
		return nil
	}
	h2 := fresh()
	u, ok := h2.(encoding.BinaryUnmarshaler)
	if !ok || u.UnmarshalBinary(b) != nil {
		return nil
	}
	return h2
}
