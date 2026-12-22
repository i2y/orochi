// Translates Python/pyhash.c and the hash secret of Python/bootstrap_hash.c
// of CPython 3.15.3: SipHash-1-3 over the bytes of str and bytes, and the
// hashes of numbers.

package vm

import (
	"crypto/rand"
	"encoding/binary"
	"math"
	"math/bits"
	"sync"
	"unsafe"
)

// The modulus of numeric hashes: hash(x) == hash(y) whenever x == y for
// numbers of different types (Include/cpython/pyhash.h).
const (
	_PyHASH_BITS       = 61
	_PyHASH_MODULUS    = (1 << _PyHASH_BITS) - 1
	_PyHASH_INF        = 314159
	_PyHASH_IMAG       = 1000003
	_PyHASH_MULTIPLIER = 1000003
)

// hashSecret is the key of SipHash (CPython's
// _Py_HashSecret_t: 24 bytes, of which SipHash uses the first 16).
type hashSecret struct {
	k0, k1 uint64
}

// hashSecretOnce guards the setting of _Py_HashSecret (CPython's
// _Py_HashSecret_Initialized; orochi: runs in several goroutines may start at
// the same time).
var hashSecretOnce sync.Once

// _Py_HashRandomization_Init sets the hash secret as config says, unless an
// earlier run of the process has set it. orochi: rand.Read does not fail.
func _Py_HashRandomization_Init(config *PyConfig) PyStatus {
	hashSecretOnce.Do(func() {
		_Py_HashSecret = newHashSecret(config.UseHashSeed != 0, uint32(config.HashSeed))
	})
	return _PyStatus_OK()
}

// newHashSecret returns the hash secret for the seed: random when
// useSeed is false, all zero for seed 0, else the bytes of CPython's LCG,
// so that hashes are CPython's under the same PYTHONHASHSEED.
func newHashSecret(useSeed bool, seed uint32) hashSecret {
	var secret [24]byte
	if useSeed {
		if seed != 0 {
			lcg_urandom(seed, secret[:])
		}
	} else {
		rand.Read(secret[:])
	}
	return hashSecret{
		k0: binary.LittleEndian.Uint64(secret[0:8]),
		k1: binary.LittleEndian.Uint64(secret[8:16]),
	}
}

// lcg_urandom fills buffer as CPython does for a PYTHONHASHSEED.
func lcg_urandom(x0 uint32, buffer []byte) {
	x := x0
	for i := range buffer {
		x *= 214013
		x += 2531011
		// modulo 2 ^ (8 * sizeof(int))
		buffer[i] = byte((x >> 16) & 0xff)
	}
}

// _Py_KeyedHash is siphash13 with the key key, for _imp.source_hash.
func _Py_KeyedHash(key uint64, src string) uint64 {
	return siphash13(key, 0, src)
}

// PyKeyedHash is _Py_KeyedHash for orochi's build-time generators.
func PyKeyedHash(key uint64, src string) uint64 {
	return _Py_KeyedHash(key, src)
}

// The notice of the SipHash code of Python/pyhash.c:
// **************************************************************************
// <MIT License>
// Copyright (c) 2013  Marek Majkowski <marek@popcount.org>
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to deal
// in the Software without restriction, including without limitation the rights
// to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
// copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
// OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN
// THE SOFTWARE.
// </MIT License>
//
// Original location:
//    https://github.com/majek/csiphash/
//
// Solution inspired by code from:
//    Samuel Neves (supercop/crypto_auth/siphash24/little)
//    djb (supercop/crypto_auth/siphash24/little2)
//    Jean-Philippe Aumasson (https://131002.net/siphash/siphash24.c)
//
// Modified for Python by Christian Heimes:
//    - C89 / MSVC compatibility
//    - _rotl64() on Windows
//    - letoh64() fallback

func siphash13(k0, k1 uint64, src string) uint64 {
	srcSz := len(src)
	b := uint64(srcSz) << 56
	v0 := k0 ^ 0x736f6d6570736575
	v1 := k1 ^ 0x646f72616e646f6d
	v2 := k0 ^ 0x6c7967656e657261
	v3 := k1 ^ 0x7465646279746573

	singleRound := func() {
		v0 += v1
		v2 += v3
		v1 = bits.RotateLeft64(v1, 13) ^ v0
		v3 = bits.RotateLeft64(v3, 16) ^ v2
		v0 = bits.RotateLeft64(v0, 32)
		v2 += v1
		v0 += v3
		v1 = bits.RotateLeft64(v1, 17) ^ v2
		v3 = bits.RotateLeft64(v3, 21) ^ v0
		v2 = bits.RotateLeft64(v2, 32)
	}

	i := 0
	for ; srcSz-i >= 8; i += 8 {
		mi := uint64(src[i]) | uint64(src[i+1])<<8 | uint64(src[i+2])<<16 | uint64(src[i+3])<<24 |
			uint64(src[i+4])<<32 | uint64(src[i+5])<<40 | uint64(src[i+6])<<48 | uint64(src[i+7])<<56
		v3 ^= mi
		singleRound()
		v0 ^= mi
	}
	var t uint64
	for j := 0; i+j < srcSz; j++ {
		t |= uint64(src[i+j]) << (8 * j)
	}
	b |= t

	v3 ^= b
	singleRound()
	v0 ^= b
	v2 ^= 0xff
	singleRound()
	singleRound()
	singleRound()

	// modified
	return (v0 ^ v1) ^ (v2 ^ v3)
}

// Py_HashBuffer hashes the bytes b (CPython's _Py_HashBytes).
func Py_HashBuffer(secret *hashSecret, b string) Py_hash_t {
	// We make the hash of the empty string be 0, rather than using
	// (prefix ^ suffix), since this slightly obfuscates the hash secret.
	if len(b) == 0 {
		return 0
	}
	x := Py_hash_t(siphash13(secret.k0, secret.k1, b))
	if x == -1 {
		return -2
	}
	return x
}

// _Py_HashDouble returns the hash of the float v. inst is the float object,
// whose identity hashes a NaN.
func _Py_HashDouble(inst Value, v float64) Py_hash_t {
	if math.IsInf(v, 0) || math.IsNaN(v) {
		if math.IsInf(v, 0) {
			if v > 0 {
				return _PyHASH_INF
			}
			return -_PyHASH_INF
		}
		return genericHash(inst)
	}
	m, e := math.Frexp(v)
	sign := uint64(1)
	if m < 0 {
		sign = ^uint64(0) // -1
		m = -m
	}
	// process 28 bits at a time; this should work well both for binary and
	// hexadecimal floating point.
	var x uint64
	for m != 0 {
		x = ((x << 28) & _PyHASH_MODULUS) | x>>(_PyHASH_BITS-28)
		m *= 268435456.0 // 2**28
		e -= 28
		y := uint64(m) // pull out integer part
		m -= float64(y)
		x += y
		if x >= _PyHASH_MODULUS {
			x -= _PyHASH_MODULUS
		}
	}
	// adjust for the exponent; first reduce it modulo _PyHASH_BITS
	if e >= 0 {
		e = e % _PyHASH_BITS
	} else {
		e = _PyHASH_BITS - 1 - ((-1 - e) % _PyHASH_BITS)
	}
	x = ((x << e) & _PyHASH_MODULUS) | x>>(_PyHASH_BITS-e)
	x = x * sign
	if x == ^uint64(0) {
		x = ^uint64(0) - 1 // -2
	}
	return Py_hash_t(x)
}

// _Py_HashPointer hashes an address as CPython does: rotated by 4 bits, as
// the low bits of an aligned pointer are zero.
func _Py_HashPointer(p unsafe.Pointer) Py_hash_t { return hashPointerBits(uintptr(p)) }

// hashPointerBits is _Py_HashPointer for the bits of an address.
func hashPointerBits(p uintptr) Py_hash_t {
	y := uint64(p)
	// bottom 3 or 4 bits are likely to be 0; rotate y by 4 to avoid
	// excessive hash collisions for dicts and sets
	y = bits.RotateLeft64(y, -4)
	x := Py_hash_t(y)
	if x == -1 {
		x = -2
	}
	return x
}

// PyHash_FuncDef is the definition of a hash function. orochi: the function
// itself is Py_HashBuffer.
type PyHash_FuncDef struct {
	name      string
	hash_bits int
	seed_bits int
}

// PyHash_Func is the definition of SipHash-1-3, the hash of this file.
var PyHash_Func = PyHash_FuncDef{"siphash13", 64, 128}

// PyHash_GetFuncDef returns the hash function definition.
func PyHash_GetFuncDef() *PyHash_FuncDef { return &PyHash_Func }

// PyObject_GenericHash returns the identity hash of obj (object.__hash__).
func PyObject_GenericHash(ts *ThreadState, obj Value) Py_hash_t { return genericHash(obj) }

// genericHash returns the identity hash of obj. orochi: a Go object's
// address is stable (the collector does not move objects); a value held in
// N hashes by its bits.
func genericHash(obj Value) Py_hash_t {
	if obj.O == smallIntObject || obj.O == floatObject {
		x := Py_hash_t(obj.N)
		if x == -1 {
			x = -2
		}
		return x
	}
	return _Py_HashPointer(unsafe.Pointer(obj.O))
}
