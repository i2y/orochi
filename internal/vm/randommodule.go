// Translates Modules/_randommodule.c of CPython 3.14.6 with
// Modules/clinic/_randommodule.c.h: the built-in module _random, the
// Mersenne Twister that the random module's Random class builds on.
//
// orochi: how this differs from CPython:
//   - The type Random is a static type, shared by all interpreters
//     (registerStaticType), with CPython's name, slots, flags (without
//     Py_TPFLAGS_HEAPTYPE), size and docstring. CPython 3.14 makes it a heap
//     type per module object with PyType_FromModuleAndSpec, which orochi
//     does not have yet. So its __flags__ lack Py_TPFLAGS_HEAPTYPE and have
//     the flags that PyType_Ready gives static types (among them
//     Py_TPFLAGS_IMMUTABLETYPE, so its attributes cannot be set), __module__
//     is not in its __dict__, and every _random module object of every
//     interpreter has the same type. The Go name of the type is Random_Type,
//     the name of its spec without _spec (and of CPython's static type
//     before it became a heap type).
//   - The module state (_randomstate) holds the type and int.__abs__, which
//     are the same for every module object (int's dict, which holds
//     __abs__, is shared by the interpreters too), so there is one state,
//     the package's (random_static_state): every module object holds it
//     (PyModule_SetState), and _randomstate_type, which C makes find the
//     state of the module of a type with PyType_GetModuleByDef, returns it.
//     Its int.__abs__ is looked up and saved by the first _random_exec, or
//     by _randomstate_type when a Random is used before any _random module
//     object is made (object.__subclasses__() reaches the static type
//     before its module is imported): random_save_Long___abs__ is the part
//     of _random_exec that both run.
//   - The macros N, M, MATRIX_A, UPPER_MASK and LOWER_MASK are MT_N, MT_M,
//     MT_MATRIX_A, MT_UPPER_MASK and MT_LOWER_MASK, and the static
//     module_doc is random_module_doc: the package is one namespace, and
//     other C files have an N (cmathmodule.c), an UPPER_MASK
//     (unicodectype.c) and a module_doc.
//   - _PyOS_URandomNonblock (Python/bootstrap_hash.c), which reads the OS's
//     random source without blocking, is crypto/rand's Read, which reads the
//     OS's source too. Where the kernel's pool is not ready yet (early at
//     boot on Linux), C reads /dev/urandom without waiting and Go waits for
//     the pool. Read never fails (since Go 1.24 it ends the process if the
//     OS's source does), so random_seed_time_pid's fallback, translated as
//     C has it, does not run.
//   - The arrays of 32-bit words that C passes to _PyLong_AsByteArray and
//     _PyLong_FromByteArray as native-endian bytes (reversing them under
//     PY_BIG_ENDIAN) are byte slices in little-endian order here, which
//     give the same ints.
//   - getrandbits raises MemoryError where its array of words would be past
//     allocTooLarge's bound (8 GiB, for k past 2**36), as C's PyMem_Malloc
//     fails when it cannot allocate the array; Go ends the process instead
//     of failing an allocation. A k that large may succeed in CPython.
//   - The critical sections (@critical_section), reference counting, the
//     type's tp_free, the module's traverse, clear and free functions, and
//     the memory-error paths of the allocations that cannot fail in Go
//     (PyTuple_New, PyLong_From*, the PyMem_Malloc of random_seed's key,
//     whose int already exists) disappear.
//   - The module's slots Py_mod_multiple_interpreters and Py_mod_gil have
//     no counterpart in orochi's PyModuleDef.

/* Random objects */

/* ------------------------------------------------------------------
   The code in this module was based on a download from:
      http://www.math.sci.hiroshima-u.ac.jp/~m-mat/MT/MT2002/emt19937ar.html

   It was modified in 2002 by Raymond Hettinger as follows:

    * the principal computational lines untouched.

    * renamed genrand_res53() to random_random() and wrapped
      in python calling/return code.

    * genrand_uint32() and the helper functions, init_genrand()
      and init_by_array(), were declared static, wrapped in
      Python calling/return code.  also, their global data
      references were replaced with structure references.

    * unused functions from the original were deleted.
      new, original C python code was added to implement the
      Random() interface.

   The following are the verbatim comments from the original code:

   A C-program for MT19937, with initialization improved 2002/1/26.
   Coded by Takuji Nishimura and Makoto Matsumoto.

   Before using, initialize the state by using init_genrand(seed)
   or init_by_array(init_key, key_length).

   Copyright (C) 1997 - 2002, Makoto Matsumoto and Takuji Nishimura,
   All rights reserved.

   Redistribution and use in source and binary forms, with or without
   modification, are permitted provided that the following conditions
   are met:

     1. Redistributions of source code must retain the above copyright
    notice, this list of conditions and the following disclaimer.

     2. Redistributions in binary form must reproduce the above copyright
    notice, this list of conditions and the following disclaimer in the
    documentation and/or other materials provided with the distribution.

     3. The names of its contributors may not be used to endorse or promote
    products derived from this software without specific prior written
    permission.

   THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
   "AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT
   LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR
   A PARTICULAR PURPOSE ARE DISCLAIMED.  IN NO EVENT SHALL THE COPYRIGHT OWNER OR
   CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL,
   EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT LIMITED TO,
   PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE, DATA, OR
   PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY THEORY OF
   LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT (INCLUDING
   NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE OF THIS
   SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.


   Any feedback is very welcome.
   http://www.math.sci.hiroshima-u.ac.jp/~m-mat/MT/emt.html
   email: m-mat @ math.sci.hiroshima-u.ac.jp (remove space)
*/

/* ---------------------------------------------------------------*/

package vm

import (
	"crypto/rand"
	"encoding/binary"
	"math"
	"os"
	"sync"
)

/* Period parameters -- These are all magic.  Don't change. */
const (
	MT_N          = 624
	MT_M          = 397
	MT_MATRIX_A   = 0x9908b0df /* constant vector a */
	MT_UPPER_MASK = 0x80000000 /* most significant w-r bits */
	MT_LOWER_MASK = 0x7fffffff /* least significant r bits */
)

// _randomstate is the state of the _random module.
type _randomstate struct {
	Random_Type  Value
	Long___abs__ Value
}

// random_static_state is the state of every _random module object, and the
// state that _randomstate_type finds (orochi: see the file's comment).
// Its Long___abs__ is set once, under random_static_state_mu, by
// random_save_Long___abs__; nothing else changes it.
var random_static_state = _randomstate{Random_Type: typeValue(&Random_Type)}

// random_static_state_mu guards the Long___abs__ of random_static_state,
// which the interpreters share.
var random_static_state_mu sync.Mutex

// get_random_state returns the state of the module.
func get_random_state(module Value) *_randomstate {
	state := asModule(module).mdState // _PyModule_GetState(module)
	return state.(*_randomstate)
}

// _randomstate_type returns the state of the _random module that defines
// type_ or one of its bases (C's macro, which is
// get_random_state(PyType_GetModuleByDef(type, &_randommodule))), or nil
// with an exception set. orochi: Random_Type is static, so it cannot lead
// to a module object; this is random_static_state, the state of every
// module object, whose int.__abs__ is looked up first if no _random module
// object has been made yet (see the file's comment).
func _randomstate_type(ts *ThreadState, type_ *TypeObject) *_randomstate {
	random_static_state_mu.Lock()
	saved := !random_static_state.Long___abs__.IsNULL()
	random_static_state_mu.Unlock()
	if !saved && random_save_Long___abs__(ts) < 0 {
		return nil
	}
	return &random_static_state
}

// RandomObject is a _random.Random.
type RandomObject struct {
	Object
	index int
	state [MT_N]uint32
}

// RandomObject_CAST returns the RandomObject op refers to.
func RandomObject_CAST(op Value) *RandomObject { return cast[RandomObject](op.O) }

// Random_Type is _random.Random (C's Random_Type_spec; orochi: a static
// type, see the file's comment).
var Random_Type TypeObject

/*[clinic input]
module _random
class _random.Random "RandomObject *" "(PyTypeObject *)_randomstate_type(Py_TYPE(self))->Random_Type"
[clinic start generated code]*/

/* Random methods */

/* generates a random number on [0,0xffffffff]-interval */
func genrand_uint32(self *RandomObject) uint32 {
	var y uint32
	mag01 := [2]uint32{0x0, MT_MATRIX_A}
	/* mag01[x] = x * MATRIX_A  for x=0,1 */
	var mt *[MT_N]uint32

	mt = &self.state
	if self.index >= MT_N { /* generate N words at one time */
		var kk int

		for kk = 0; kk < MT_N-MT_M; kk++ {
			y = (mt[kk] & MT_UPPER_MASK) | (mt[kk+1] & MT_LOWER_MASK)
			mt[kk] = mt[kk+MT_M] ^ (y >> 1) ^ mag01[y&0x1]
		}
		for ; kk < MT_N-1; kk++ {
			y = (mt[kk] & MT_UPPER_MASK) | (mt[kk+1] & MT_LOWER_MASK)
			mt[kk] = mt[kk+(MT_M-MT_N)] ^ (y >> 1) ^ mag01[y&0x1]
		}
		y = (mt[MT_N-1] & MT_UPPER_MASK) | (mt[0] & MT_LOWER_MASK)
		mt[MT_N-1] = mt[MT_M-1] ^ (y >> 1) ^ mag01[y&0x1]

		self.index = 0
	}

	y = mt[self.index]
	self.index++
	y ^= (y >> 11)
	y ^= (y << 7) & 0x9d2c5680
	y ^= (y << 15) & 0xefc60000
	y ^= (y >> 18)
	return y
}

/* random_random is the function named genrand_res53 in the original code;
 * generates a random number on [0,1) with 53-bit resolution; note that
 * 9007199254740992 == 2**53; I assume they're spelling "/2**53" as
 * multiply-by-reciprocal in the (likely vain) hope that the compiler will
 * optimize the division away at compile-time.  67108864 is 2**26.  In
 * effect, a contains 27 random bits shifted left 26, and b fills in the
 * lower 26 bits of the 53-bit numerator.
 * The original code credited Isaku Wada for this algorithm, 2002/01/09.
 */

// _random_Random_random__doc__ is the doc of random.
const _random_Random_random__doc__ = "random($self, /)\n" +
	"--\n" +
	"\n" +
	"random() -> x in the interval [0, 1)."

// _random_Random_random is the Argument Clinic wrapper of random.
func _random_Random_random(ts *ThreadState, self Value) Value {
	return_value := NULL

	return_value = _random_Random_random_impl(ts, RandomObject_CAST(self))

	return return_value
}

/*[clinic input]
@critical_section
_random.Random.random

  self: self(type="RandomObject *")

random() -> x in the interval [0, 1).
[clinic start generated code]*/

func _random_Random_random_impl(ts *ThreadState, self *RandomObject) Value {
	a, b := genrand_uint32(self)>>5, genrand_uint32(self)>>6
	// orochi: a*2**26+b < 2**53 and the products are exact, so the fused
	// multiply-add that Go's spec allows gives C's result.
	return PyFloat_FromDouble((float64(a)*67108864.0 + float64(b)) * (1.0 / 9007199254740992.0))
}

/* initializes mt[N] with a seed */
func init_genrand(self *RandomObject, s uint32) {
	var mti int
	var mt *[MT_N]uint32

	mt = &self.state
	mt[0] = s
	for mti = 1; mti < MT_N; mti++ {
		mt[mti] =
			(1812433253*(mt[mti-1]^(mt[mti-1]>>30)) + uint32(mti))
		/* See Knuth TAOCP Vol2. 3rd Ed. P.106 for multiplier. */
		/* In the previous versions, MSBs of the seed affect   */
		/* only MSBs of the array mt[].                                */
		/* 2002/01/09 modified by Makoto Matsumoto                     */
	}
	self.index = mti
	return
}

/* initialize by an array with array-length */
/* init_key is the array for initializing keys */
/* key_length is its length */
func init_by_array(self *RandomObject, init_key []uint32, key_length uint) {
	var i, j, k uint /* was signed in the original code. RDH 12/16/2002 */
	var mt *[MT_N]uint32

	mt = &self.state
	init_genrand(self, 19650218)
	i = 1
	j = 0
	if MT_N > key_length {
		k = MT_N
	} else {
		k = key_length
	}
	for ; k != 0; k-- {
		mt[i] = (mt[i] ^ ((mt[i-1] ^ (mt[i-1] >> 30)) * 1664525)) +
			init_key[j] + uint32(j) /* non linear */
		i++
		j++
		if i >= MT_N {
			mt[0] = mt[MT_N-1]
			i = 1
		}
		if j >= key_length {
			j = 0
		}
	}
	for k = MT_N - 1; k != 0; k-- {
		mt[i] = (mt[i] ^ ((mt[i-1] ^ (mt[i-1] >> 30)) * 1566083941)) -
			uint32(i) /* non linear */
		i++
		if i >= MT_N {
			mt[0] = mt[MT_N-1]
			i = 1
		}
	}

	mt[0] = 0x80000000 /* MSB is 1; assuring non-zero initial array */
}

/*
 * The rest is Python-specific code, neither part of, nor derived from, the
 * Twister download.
 */

func random_seed_urandom(ts *ThreadState, self *RandomObject) int {
	var key [MT_N]uint32

	// _PyOS_URandomNonblock(key, sizeof(key)); orochi: crypto/rand's Read
	// (see the file's comment) fills the bytes of key, taken in native
	// order as C's memory holds them.
	var buf [MT_N * 4]byte
	if _, err := rand.Read(buf[:]); err != nil {
		PyErr_SetString(ts, PyExc_OSError, err.Error())
		return -1
	}
	for i := range key {
		key[i] = binary.NativeEndian.Uint32(buf[4*i:])
	}
	init_by_array(self, key[:], uint(len(key)))
	return 0
}

func random_seed_time_pid(ts *ThreadState, self *RandomObject) int {
	var now PyTime_t
	if PyTime_Time(ts, &now) < 0 {
		return -1
	}

	var key [5]uint32
	key[0] = uint32(now & 0xffffffff)
	key[1] = uint32(now >> 32)

	// HAVE_GETPID; orochi: os.Getpid is also the process identifier
	// (GetCurrentProcessId) on Windows.
	key[2] = uint32(os.Getpid())

	if PyTime_Monotonic(ts, &now) < 0 {
		return -1
	}
	key[3] = uint32(now & 0xffffffff)
	key[4] = uint32(now >> 32)

	init_by_array(self, key[:], uint(len(key)))
	return 0
}

func random_seed(ts *ThreadState, self *RandomObject, arg Value) int {
	result := -1 /* guilty until proved innocent */
	n := NULL
	var key []uint32
	var buf []byte
	var bits int64
	var keyused uint
	var res int

	if arg.IsNULL() || Is(arg, Py_None) {
		if random_seed_urandom(ts, self) < 0 {
			PyErr_Clear(ts)

			/* Reading system entropy failed, fall back on the worst entropy:
			   use the current time and process identifier. */
			if random_seed_time_pid(ts, self) < 0 {
				return -1
			}
		}
		return 0
	}

	/* This algorithm relies on the number being unsigned.
	 * So: if the arg is a PyLong, use its absolute value.
	 * Otherwise use its hash value, cast to unsigned.
	 */
	if PyLong_CheckExact(arg) {
		n = PyNumber_Absolute(ts, arg)
	} else if PyLong_Check(arg) {
		/* Calling int.__abs__() prevents calling arg.__abs__(), which might
		   return an invalid value. See issue #31478. */
		state := _randomstate_type(ts, Py_TYPE(valueOf(self)))
		if state == nil { // orochi: see _randomstate_type
			goto Done
		}
		n = PyObject_CallOneArg(ts, state.Long___abs__, arg)
	} else {
		hash := PyObject_Hash(ts, arg)
		if hash == -1 {
			goto Done
		}
		n = PyLong_FromSize_t(uint(hash))
	}
	if n.IsNULL() {
		goto Done
	}

	/* Now split n into 32-bit chunks, from the right. */
	bits = _PyLong_NumBits(n)

	/* Figure out how many 32-bit chunks this gives us. */
	if bits == 0 {
		keyused = 1
	} else {
		keyused = uint((bits-1)/32 + 1)
	}

	/* Convert seed to byte sequence. */
	// orochi: key is PyMem_Malloc((size_t)4 * keyused); its bytes are
	// buf, little-endian (see the file's comment).
	key = make([]uint32, keyused)
	buf = make([]byte, 4*keyused)
	res = _PyLong_AsByteArray(ts, n, buf,
		true,  /* little-endian */
		false, /* unsigned */
		true)  /* with exceptions */
	if res == -1 {
		goto Done
	}
	for i := range key {
		key[i] = binary.LittleEndian.Uint32(buf[4*i:])
	}

	init_by_array(self, key, keyused)

	result = 0

Done:
	return result
}

// _random_Random_seed__doc__ is the doc of seed.
const _random_Random_seed__doc__ = "seed($self, n=None, /)\n" +
	"--\n" +
	"\n" +
	"seed([n]) -> None.\n" +
	"\n" +
	"Defaults to use urandom and falls back to a combination\n" +
	"of the current time and the process identifier."

// _random_Random_seed is the Argument Clinic wrapper of seed.
func _random_Random_seed(ts *ThreadState, self Value, args []Value) Value {
	return_value := NULL
	nargs := len(args)
	n := Py_None

	if !_PyArg_CheckPositional(ts, "seed", nargs, 0, 1) {
		goto exit
	}
	if nargs < 1 {
		goto skip_optional
	}
	n = args[0]
skip_optional:
	return_value = _random_Random_seed_impl(ts, RandomObject_CAST(self), n)

exit:
	return return_value
}

/*[clinic input]
@critical_section
_random.Random.seed

  self: self(type="RandomObject *")
  n: object = None
  /

seed([n]) -> None.

Defaults to use urandom and falls back to a combination
of the current time and the process identifier.
[clinic start generated code]*/

func _random_Random_seed_impl(ts *ThreadState, self *RandomObject, n Value) Value {
	if random_seed(ts, self, n) < 0 {
		return NULL
	}
	return Py_None
}

// _random_Random_getstate__doc__ is the doc of getstate.
const _random_Random_getstate__doc__ = "getstate($self, /)\n" +
	"--\n" +
	"\n" +
	"getstate() -> tuple containing the current state."

// _random_Random_getstate is the Argument Clinic wrapper of getstate.
func _random_Random_getstate(ts *ThreadState, self Value) Value {
	return_value := NULL

	return_value = _random_Random_getstate_impl(ts, RandomObject_CAST(self))

	return return_value
}

/*[clinic input]
@critical_section
_random.Random.getstate

  self: self(type="RandomObject *")

getstate() -> tuple containing the current state.
[clinic start generated code]*/

func _random_Random_getstate_impl(ts *ThreadState, self *RandomObject) Value {
	var state *TupleObject
	var element Value
	var i int

	state = PyTuple_New(MT_N + 1)
	for i = 0; i < MT_N; i++ {
		element = PyLong_FromUnsignedLong(uint64(self.state[i]))
		PyTuple_SET_ITEM(state, i, element)
	}
	element = PyLong_FromLong(int64(self.index))
	PyTuple_SET_ITEM(state, i, element)
	return state.value()
}

// _random_Random_setstate__doc__ is the doc of setstate.
const _random_Random_setstate__doc__ = "setstate($self, state, /)\n" +
	"--\n" +
	"\n" +
	"setstate(state) -> None.  Restores generator state."

// _random_Random_setstate is the Argument Clinic wrapper of setstate.
func _random_Random_setstate(ts *ThreadState, self, state Value) Value {
	return_value := NULL

	return_value = _random_Random_setstate_impl(ts, RandomObject_CAST(self), state)

	return return_value
}

/*[clinic input]
@critical_section
_random.Random.setstate

  self: self(type="RandomObject *")
  state: object
  /

setstate(state) -> None.  Restores generator state.
[clinic start generated code]*/

func _random_Random_setstate_impl(ts *ThreadState, self *RandomObject, state Value) Value {
	var i int
	var element uint64
	var index int64
	var new_state [MT_N]uint32

	if !PyTuple_Check(state) {
		PyErr_SetString(ts, PyExc_TypeError,
			"state vector must be a tuple")
		return NULL
	}
	if PyTuple_Size(ts, state) != MT_N+1 {
		PyErr_SetString(ts, PyExc_ValueError,
			"state vector is the wrong size")
		return NULL
	}

	for i = 0; i < MT_N; i++ {
		element = PyLong_AsUnsignedLong(ts, PyTuple_GET_ITEM(asTuple(state), i))
		if element == math.MaxUint64 && PyErr_Occurred(ts) != nil { // (unsigned long)-1
			return NULL
		}
		new_state[i] = uint32(element)
	}

	index = PyLong_AsLong(ts, PyTuple_GET_ITEM(asTuple(state), i))
	if index == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	if index < 0 || index > MT_N {
		PyErr_SetString(ts, PyExc_ValueError, "invalid state")
		return NULL
	}
	self.index = int(index)
	for i = 0; i < MT_N; i++ {
		self.state[i] = new_state[i]
	}

	return Py_None
}

// _random_Random_getrandbits__doc__ is the doc of getrandbits.
const _random_Random_getrandbits__doc__ = "getrandbits($self, k, /)\n" +
	"--\n" +
	"\n" +
	"getrandbits(k) -> x.  Generates an int with k random bits."

// _random_Random_getrandbits is the Argument Clinic wrapper of
// getrandbits.
func _random_Random_getrandbits(ts *ThreadState, self, arg Value) Value {
	return_value := NULL
	var k uint64

	if _PyLong_UInt64_Converter(ts, arg, &k) == 0 {
		goto exit
	}
	return_value = _random_Random_getrandbits_impl(ts, RandomObject_CAST(self), k)

exit:
	return return_value
}

/*[clinic input]
@critical_section
_random.Random.getrandbits

  self: self(type="RandomObject *")
  k: uint64
  /

getrandbits(k) -> x.  Generates an int with k random bits.
[clinic start generated code]*/

func _random_Random_getrandbits_impl(ts *ThreadState, self *RandomObject, k uint64) Value {
	var i, words int
	var r uint32
	var wordarray []byte
	var result Value

	if k == 0 {
		return PyLong_FromLong(0)
	}

	if k <= 32 { /* Fast path */
		return PyLong_FromUnsignedLong(uint64(genrand_uint32(self) >> (32 - k)))
	}

	if (k-1)/32+1 > uint64(maxSsize)/4 {
		return PyErr_NoMemory(ts)
	}
	words = int((k-1)/32 + 1)
	// PyMem_Malloc(words * 4); orochi: past allocTooLarge's bound it fails
	// as C's malloc does (see the file's comment). The words are stored
	// little-endian in the bytes of wordarray.
	if allocTooLarge(words * 4) {
		return PyErr_NoMemory(ts)
	}
	wordarray = make([]byte, words*4)

	/* Fill-out bits of long integer, by 32-bit words, from least significant
	   to most significant. */
	for i = 0; i < words; i, k = i+1, k-32 {
		r = genrand_uint32(self)
		if k < 32 {
			r >>= (32 - k) /* Drop least significant bits */
		}
		binary.LittleEndian.PutUint32(wordarray[4*i:], r) // wordarray[i] = r
	}

	result = _PyLong_FromByteArray(ts, wordarray,
		true /* little-endian */, false /* unsigned */)
	return result
}

// random_init is the Argument Clinic wrapper of __init__, random's
// tp_init.
func random_init(ts *ThreadState, self Value, args *TupleObject, kwargs *DictObject) int {
	return_value := -1
	var base_tp *TypeObject
	seed := NULL

	state := _randomstate_type(ts, Py_TYPE(self))
	if state == nil { // orochi: see _randomstate_type
		goto exit
	}
	base_tp = asType(state.Random_Type)
	if (Py_IS_TYPE(self, base_tp) ||
		isFunc(Py_TYPE(self).TpNew, base_tp.TpNew)) &&
		!_PyArg_NoKeywords(ts, "Random", kwargs) {
		goto exit
	}
	if !_PyArg_CheckPositional(ts, "Random", PyTuple_GET_SIZE(args), 0, 1) {
		goto exit
	}
	if PyTuple_GET_SIZE(args) < 1 {
		goto skip_optional
	}
	seed = PyTuple_GET_ITEM(args, 0)
skip_optional:
	return_value = random_init_impl(ts, RandomObject_CAST(self), seed)

exit:
	return return_value
}

/*[clinic input]
@critical_section
@text_signature "($self, [seed])"
_random.Random.__init__ as random_init

    seed: object = NULL
    /
[clinic start generated code]*/

func random_init_impl(ts *ThreadState, self *RandomObject, seed Value) int {
	return random_seed(ts, self, seed)
}

// random_methods are the methods of Random.
var random_methods = []PyMethodDef{
	{MlName: "random", MlMeth: methNoargs(_random_Random_random), MlFlags: METH_NOARGS,
		MlDoc: _random_Random_random__doc__},
	{MlName: "seed", MlMeth: methFastcall(_random_Random_seed), MlFlags: METH_FASTCALL,
		MlDoc: _random_Random_seed__doc__},
	{MlName: "getstate", MlMeth: methNoargs(_random_Random_getstate), MlFlags: METH_NOARGS,
		MlDoc: _random_Random_getstate__doc__},
	{MlName: "setstate", MlMeth: methO(_random_Random_setstate), MlFlags: METH_O,
		MlDoc: _random_Random_setstate__doc__},
	{MlName: "getrandbits", MlMeth: methO(_random_Random_getrandbits), MlFlags: METH_O,
		MlDoc: _random_Random_getrandbits__doc__},
}

// random_doc is the doc of Random.
const random_doc = "Random() -> create a random number generator with its own internal state."

// random_module_doc is the doc of the module (C's module_doc; orochi: see
// the file's comment).
const random_module_doc = "Module implements the Mersenne Twister random number generator."

// _random_exec fills in the _random module.
func _random_exec(ts *ThreadState, module Value) int {
	// orochi: the state of every module object is the package's (see the
	// file's comment), where C allocates m_size bytes of state for each.
	PyModule_SetState(module, &random_static_state)
	state := get_random_state(module)

	// orochi: C makes the type here, state->Random_Type =
	// PyType_FromModuleAndSpec(module, &Random_Type_spec, NULL); the state
	// holds the static Random_Type.
	if PyModule_AddType(ts, module, asType(state.Random_Type)) < 0 {
		return -1
	}

	return random_save_Long___abs__(ts)
}

// random_save_Long___abs__ is the end of _random_exec, which looks up
// int.__abs__ and saves it in the state, as the Long___abs__ of
// random_static_state; _randomstate_type runs it too (orochi: see the
// file's comment). It returns 0, or -1 with an exception set.
func random_save_Long___abs__(ts *ThreadState) int {
	/* Look up and save int.__abs__, which is needed in random_seed(). */
	longval := PyLong_FromLong(0)

	longtype := PyObject_Type(ts, longval)
	if longtype.IsNULL() {
		return -1
	}

	Long___abs__ := PyObject_GetAttrString(ts, longtype, "__abs__")
	if Long___abs__.IsNULL() {
		return -1
	}
	// orochi: the interpreters share the state, so it keeps the first
	// lookup's object; every lookup finds the same one, the slot wrapper in
	// the dict of int, which they share too.
	random_static_state_mu.Lock()
	if random_static_state.Long___abs__.IsNULL() {
		random_static_state.Long___abs__ = Long___abs__
	}
	random_static_state_mu.Unlock()
	return 0
}

// _randommodule is the definition of the _random module.
var _randommodule = PyModuleDef{
	MName: "_random",
	MDoc:  random_module_doc,
	MExec: _random_exec,
}

// PyInit__random makes the _random module.
func PyInit__random(ts *ThreadState) Value {
	return PyModule_FromDef(ts, &_randommodule)
}

func init() {
	// Random_Type_slots and Random_Type_spec.
	Random_Type = TypeObject{
		TpName:      "_random.Random",
		TpBasicsize: 2520, // sizeof(RandomObject)
		TpDoc:       random_doc,
		TpMethods:   random_methods,
		TpNew:       PyType_GenericNew,
		TpInit:      random_init,
		TpFlags:     Py_TPFLAGS_DEFAULT | Py_TPFLAGS_BASETYPE,
		layout:      layoutOf[RandomObject](0),
	}
	registerStaticType(&Random_Type)

	PyImport_AppendInittab("_random", PyInit__random)
}
