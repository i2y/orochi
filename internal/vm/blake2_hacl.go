// Translates Modules/_hacl/Hacl_Hash_Blake2b.c and
// Modules/_hacl/Hacl_Hash_Blake2s.c of CPython 3.14.6, HACL*'s portable
// BLAKE2b and BLAKE2s (C that KaRaMeL generates from verified F* code), with
// the parts of the headers they use: Hacl_Hash_Blake2b.h,
// Hacl_Hash_Blake2s.h, internal/Hacl_Hash_Blake2b.h,
// internal/Hacl_Hash_Blake2s.h, internal/Hacl_Impl_Blake2_Constants.h,
// Hacl_Streaming_Types.h and internal/Hacl_Streaming_Types.h, and the
// KaRaMeL helpers they call (load64_le, store64_le, load32_le and store32_le
// of include/krml/lowstar_endianness.h; FStar_UInt128_uint128 and its
// functions of include/krml/FStar_UInt128_Verified.h; Lib_Memzero0_memzero
// of lib_memzero0.h). The _blake2 module (blake2module.go) hashes with them;
// the other hash modules use the error codes and algorithms of
// Hacl_Streaming_Types.h.
//
// orochi: how this differs from the C:
//   - Only the functions that the _blake2 module calls, and the functions
//     that they call, are translated: of each file update_block,
//     update_multi, update_last, finish, malloc_raw,
//     malloc_with_params_and_key, update, digest, info and copy. The others
//     (init, update_key, update_blocks, the one-shot update, malloc_with_key,
//     malloc, index_of_state, reset_raw, reset_with_key_and_params,
//     reset_with_key, reset, hash_with_key, hash_with_key_and_params) are
//     left out, and free disappears: Go's collector frees the states.
//   - The SIMD versions of the same functions (Hacl_Hash_Blake2b_Simd256.c,
//     Hacl_Hash_Blake2s_Simd128.c), which compute the same results, are not
//     translated (see blake2module.go).
//   - The static functions of the two files have the same names; here those
//     of Hacl_Hash_Blake2b.c start with blake2b_ and those of
//     Hacl_Hash_Blake2s.c with blake2s_.
//   - Pointers into arrays are slices of them. The loops that KaRaMeL
//     unrolls (KRML_MAYBE_FOR4 and the like) are for loops, without their
//     temporaries (uint64_t *os = ...; uint64_t x = ...; os[i] = x;).
//   - KRML_HOST_CALLOC and KRML_HOST_MALLOC are make and new, which do not
//     return nil, so the checks for NULL after them never succeed; they are
//     kept as in C. KRML_HOST_FREE disappears.
//   - FStar_UInt128_uint128 is the struct of FStar_UInt128_Verified.h; the C
//     compiler may use unsigned __int128 instead, with the same results.
//   - Lib_Memzero0_memzero, which clears secrets so that the C compiler
//     cannot leave the stores out, is clear, which Go's compiler might leave
//     out where the array is not used again.
//   - KRML_HOST_EPRINTF and KRML_HOST_EXIT of the unreachable branches are a
//     panic with the same message.

// The notice of Modules/_hacl/Hacl_Hash_Blake2b.c (the other files of Modules/_hacl that this file translates carry the same notice):
/* MIT License
 *
 * Copyright (c) 2016-2022 INRIA, CMU and Microsoft Corporation
 * Copyright (c) 2022-2023 HACL* Contributors
 *
 * Permission is hereby granted, free of charge, to any person obtaining a copy
 * of this software and associated documentation files (the "Software"), to deal
 * in the Software without restriction, including without limitation the rights
 * to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
 * copies of the Software, and to permit persons to whom the Software is
 * furnished to do so, subject to the following conditions:
 *
 * The above copyright notice and this permission notice shall be included in all
 * copies or substantial portions of the Software.
 *
 * THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
 * IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
 * FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
 * AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
 * LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
 * OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
 * SOFTWARE.
 */

// The notice of include/krml/lowstar_endianness.h and FStar_UInt128_Verified.h (Modules/_hacl):
/* Copyright (c) INRIA and Microsoft Corporation. All rights reserved.
   Licensed under the Apache 2.0 and MIT Licenses. */

package vm

import (
	"encoding/binary"
)

/* --- Hacl_Streaming_Types.h -------------------------------------------- */

// Spec_Hash_Definitions_hash_alg is a hash algorithm of HACL*.
type Spec_Hash_Definitions_hash_alg uint8

const (
	Spec_Hash_Definitions_SHA2_224 Spec_Hash_Definitions_hash_alg = 0
	Spec_Hash_Definitions_SHA2_256 Spec_Hash_Definitions_hash_alg = 1
	Spec_Hash_Definitions_SHA2_384 Spec_Hash_Definitions_hash_alg = 2
	Spec_Hash_Definitions_SHA2_512 Spec_Hash_Definitions_hash_alg = 3
	Spec_Hash_Definitions_SHA1     Spec_Hash_Definitions_hash_alg = 4
	Spec_Hash_Definitions_MD5      Spec_Hash_Definitions_hash_alg = 5
	Spec_Hash_Definitions_Blake2S  Spec_Hash_Definitions_hash_alg = 6
	Spec_Hash_Definitions_Blake2B  Spec_Hash_Definitions_hash_alg = 7
	Spec_Hash_Definitions_SHA3_256 Spec_Hash_Definitions_hash_alg = 8
	Spec_Hash_Definitions_SHA3_224 Spec_Hash_Definitions_hash_alg = 9
	Spec_Hash_Definitions_SHA3_384 Spec_Hash_Definitions_hash_alg = 10
	Spec_Hash_Definitions_SHA3_512 Spec_Hash_Definitions_hash_alg = 11
	Spec_Hash_Definitions_Shake128 Spec_Hash_Definitions_hash_alg = 12
	Spec_Hash_Definitions_Shake256 Spec_Hash_Definitions_hash_alg = 13
)

// Hacl_Streaming_Types_error_code is the result of HACL*'s streaming
// functions.
type Hacl_Streaming_Types_error_code uint8

const (
	Hacl_Streaming_Types_Success               Hacl_Streaming_Types_error_code = 0
	Hacl_Streaming_Types_InvalidAlgorithm      Hacl_Streaming_Types_error_code = 1
	Hacl_Streaming_Types_InvalidLength         Hacl_Streaming_Types_error_code = 2
	Hacl_Streaming_Types_MaximumLengthExceeded Hacl_Streaming_Types_error_code = 3
	Hacl_Streaming_Types_OutOfMemory           Hacl_Streaming_Types_error_code = 4
)

/* --- internal/Hacl_Streaming_Types.h ----------------------------------- */

// Hacl_Streaming_Types_optional tells whether an option has a value.
type Hacl_Streaming_Types_optional uint8

const (
	Hacl_Streaming_Types_None Hacl_Streaming_Types_optional = 0
	Hacl_Streaming_Types_Some Hacl_Streaming_Types_optional = 1
)

// Hacl_Streaming_Types_two_pointers is the work vector (fst) and the hash
// (snd) of a BLAKE2b state.
type Hacl_Streaming_Types_two_pointers struct {
	fst []uint64
	snd []uint64
}

/* --- include/krml/lowstar_endianness.h --------------------------------- */

// load64_le reads the little-endian uint64 at the start of b.
func load64_le(b []byte) uint64 { return binary.LittleEndian.Uint64(b) }

// store64_le writes i at the start of b, little-endian.
func store64_le(b []byte, i uint64) { binary.LittleEndian.PutUint64(b, i) }

// load32_le reads the little-endian uint32 at the start of b.
func load32_le(b []byte) uint32 { return binary.LittleEndian.Uint32(b) }

// store32_le writes i at the start of b, little-endian.
func store32_le(b []byte, i uint32) { binary.LittleEndian.PutUint32(b, i) }

/* --- include/krml/FStar_UInt128_Verified.h ----------------------------- */

// FStar_UInt128_uint128 is an unsigned 128-bit integer.
type FStar_UInt128_uint128 struct {
	low  uint64
	high uint64
}

// FStar_UInt128_constant_time_carry is the carry of the addition whose
// low word is a, b being one of its terms.
func FStar_UInt128_constant_time_carry(a, b uint64) uint64 {
	return (a ^ ((a ^ b) | ((a - b) ^ b))) >> 63
}

// FStar_UInt128_carry is FStar_UInt128_constant_time_carry.
func FStar_UInt128_carry(a, b uint64) uint64 {
	return FStar_UInt128_constant_time_carry(a, b)
}

// FStar_UInt128_add_mod is a + b modulo 2**128.
func FStar_UInt128_add_mod(a, b FStar_UInt128_uint128) FStar_UInt128_uint128 {
	var lit FStar_UInt128_uint128
	lit.low = a.low + b.low
	lit.high = a.high + b.high + FStar_UInt128_carry(a.low+b.low, b.low)
	return lit
}

// FStar_UInt128_add_u64_shift_right is (hi:lo) >> s for 0 < s < 64, the
// low word.
func FStar_UInt128_add_u64_shift_right(hi, lo uint64, s uint32) uint64 {
	lo1 := lo >> s
	hi1 := hi << (64 - s)
	return lo1 + hi1
}

// FStar_UInt128_add_u64_shift_right_respec is
// FStar_UInt128_add_u64_shift_right, or lo when s is 0.
func FStar_UInt128_add_u64_shift_right_respec(hi, lo uint64, s uint32) uint64 {
	if s == 0 {
		return lo
	}
	return FStar_UInt128_add_u64_shift_right(hi, lo, s)
}

// FStar_UInt128_shift_right_small is a >> s for s < 64.
func FStar_UInt128_shift_right_small(a FStar_UInt128_uint128, s uint32) FStar_UInt128_uint128 {
	var lit FStar_UInt128_uint128
	lit.low = FStar_UInt128_add_u64_shift_right_respec(a.high, a.low, s)
	lit.high = a.high >> s
	return lit
}

// FStar_UInt128_shift_right_large is a >> s for 64 <= s < 128.
func FStar_UInt128_shift_right_large(a FStar_UInt128_uint128, s uint32) FStar_UInt128_uint128 {
	var lit FStar_UInt128_uint128
	lit.low = a.high >> (s - 64)
	lit.high = 0
	return lit
}

// FStar_UInt128_shift_right is a >> s.
func FStar_UInt128_shift_right(a FStar_UInt128_uint128, s uint32) FStar_UInt128_uint128 {
	if s < 64 { // FStar_UInt128_u32_64
		return FStar_UInt128_shift_right_small(a, s)
	} else {
		return FStar_UInt128_shift_right_large(a, s)
	}
}

// FStar_UInt128_uint64_to_uint128 is a as a 128-bit integer.
func FStar_UInt128_uint64_to_uint128(a uint64) FStar_UInt128_uint128 {
	return FStar_UInt128_uint128{low: a, high: 0}
}

// FStar_UInt128_uint128_to_uint64 is a modulo 2**64.
func FStar_UInt128_uint128_to_uint64(a FStar_UInt128_uint128) uint64 {
	return a.low
}

/* --- internal/Hacl_Impl_Blake2_Constants.h ----------------------------- */

var Hacl_Hash_Blake2b_sigmaTable = [160]uint32{
	0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 14, 10, 4, 8, 9, 15,
	13, 6, 1, 12, 0, 2, 11, 7, 5, 3, 11, 8, 12, 0, 5, 2, 15, 13, 10, 14, 3, 6,
	7, 1, 9, 4, 7, 9, 3, 1, 13, 12, 11, 14, 2, 6, 5, 10, 4, 0, 15, 8, 9, 0,
	5, 7, 2, 4, 10, 15, 14, 1, 11, 12, 6, 8, 3, 13, 2, 12, 6, 10, 0, 11, 8, 3,
	4, 13, 7, 5, 15, 14, 1, 9, 12, 5, 1, 15, 14, 13, 4, 10, 0, 7, 6, 3, 9, 2,
	8, 11, 13, 11, 7, 14, 12, 1, 3, 9, 5, 0, 15, 4, 8, 6, 2, 10, 6, 15, 14, 9,
	11, 3, 0, 8, 12, 2, 13, 7, 1, 4, 10, 5, 10, 2, 8, 4, 7, 6, 1, 5, 15, 11,
	9, 14, 3, 12, 13,
}

var Hacl_Hash_Blake2b_ivTable_S = [8]uint32{
	0x6A09E667, 0xBB67AE85, 0x3C6EF372, 0xA54FF53A, 0x510E527F, 0x9B05688C, 0x1F83D9AB,
	0x5BE0CD19,
}

var Hacl_Hash_Blake2b_ivTable_B = [8]uint64{
	0x6A09E667F3BCC908, 0xBB67AE8584CAA73B, 0x3C6EF372FE94F82B, 0xA54FF53A5F1D36F1,
	0x510E527FADE682D1, 0x9B05688C2B3E6C1F, 0x1F83D9ABFB41BD6B, 0x5BE0CD19137E2179,
}

/* --- Hacl_Hash_Blake2b.h ----------------------------------------------- */

// Hacl_Hash_Blake2b_blake2_params are the parameters of a BLAKE2b or
// BLAKE2s hash.
type Hacl_Hash_Blake2b_blake2_params struct {
	digest_length uint8
	key_length    uint8
	fanout        uint8
	depth         uint8
	leaf_length   uint32
	node_offset   uint64
	node_depth    uint8
	inner_length  uint8
	salt          []byte
	personal      []byte
}

// Hacl_Hash_Blake2b_index is the key length, the digest length and the
// last_node flag of a BLAKE2b or BLAKE2s state.
type Hacl_Hash_Blake2b_index struct {
	key_length    uint8
	digest_length uint8
	last_node     bool
}

const (
	HACL_HASH_BLAKE2B_BLOCK_BYTES    = 128
	HACL_HASH_BLAKE2B_OUT_BYTES      = 64
	HACL_HASH_BLAKE2B_KEY_BYTES      = 64
	HACL_HASH_BLAKE2B_SALT_BYTES     = 16
	HACL_HASH_BLAKE2B_PERSONAL_BYTES = 16
)

/* --- internal/Hacl_Hash_Blake2b.h -------------------------------------- */

// Hacl_Hash_Blake2b_params_and_key are the parameters and the key of a
// BLAKE2b or BLAKE2s state.
type Hacl_Hash_Blake2b_params_and_key struct {
	fst *Hacl_Hash_Blake2b_blake2_params
	snd []byte
}

// Hacl_Hash_Blake2b_block_state_t is the key length (fst), the digest
// length (snd), the last_node flag (thd), the work vector and the hash (f3)
// of a BLAKE2b state.
type Hacl_Hash_Blake2b_block_state_t struct {
	fst uint8
	snd uint8
	thd bool
	f3  Hacl_Streaming_Types_two_pointers
}

// Hacl_Hash_Blake2b_state_t is the state of a BLAKE2b computation: the
// block state, the buffer of the last block and the number of bytes hashed
// (a block of them the key, if there is one).
type Hacl_Hash_Blake2b_state_t struct {
	block_state Hacl_Hash_Blake2b_block_state_t
	buf         []byte
	total_len   uint64
}

/* --- Hacl_Hash_Blake2b.c ----------------------------------------------- */

// blake2b_update_block is update_block of Hacl_Hash_Blake2b.c: it
// compresses the 128-byte block d into hash with the work vector wv; flag
// marks the last block, last_node the last node of a tree, and totlen is the
// number of bytes hashed up to the end of d.
func blake2b_update_block(wv, hash []uint64, flag, last_node bool, totlen FStar_UInt128_uint128, d []byte) {
	var m_w [16]uint64
	for i := uint32(0); i < 16; i++ { // KRML_MAYBE_FOR16
		bj := d[i*8:]
		u := load64_le(bj)
		m_w[i] = u
	}
	var mask [4]uint64
	var wv_14 uint64
	if flag {
		wv_14 = 0xFFFFFFFFFFFFFFFF
	} else {
		wv_14 = 0
	}
	var wv_15 uint64
	if last_node {
		wv_15 = 0xFFFFFFFFFFFFFFFF
	} else {
		wv_15 = 0
	}
	mask[0] = FStar_UInt128_uint128_to_uint64(totlen)
	mask[1] = FStar_UInt128_uint128_to_uint64(FStar_UInt128_shift_right(totlen, 64))
	mask[2] = wv_14
	mask[3] = wv_15
	copy(wv[:16], hash[:16])
	wv3 := wv[12:]
	for i := 0; i < 4; i++ { // KRML_MAYBE_FOR4
		wv3[i] = wv3[i] ^ mask[i]
	}
	for i0 := uint32(0); i0 < 12; i0++ { // KRML_MAYBE_FOR12
		start_idx := i0 % 10 * 16
		var m_st [16]uint64
		r0 := m_st[0:]
		r1 := m_st[4:]
		r20 := m_st[8:]
		r30 := m_st[12:]
		s0 := Hacl_Hash_Blake2b_sigmaTable[start_idx+0]
		s1 := Hacl_Hash_Blake2b_sigmaTable[start_idx+1]
		s2 := Hacl_Hash_Blake2b_sigmaTable[start_idx+2]
		s3 := Hacl_Hash_Blake2b_sigmaTable[start_idx+3]
		s4 := Hacl_Hash_Blake2b_sigmaTable[start_idx+4]
		s5 := Hacl_Hash_Blake2b_sigmaTable[start_idx+5]
		s6 := Hacl_Hash_Blake2b_sigmaTable[start_idx+6]
		s7 := Hacl_Hash_Blake2b_sigmaTable[start_idx+7]
		s8 := Hacl_Hash_Blake2b_sigmaTable[start_idx+8]
		s9 := Hacl_Hash_Blake2b_sigmaTable[start_idx+9]
		s10 := Hacl_Hash_Blake2b_sigmaTable[start_idx+10]
		s11 := Hacl_Hash_Blake2b_sigmaTable[start_idx+11]
		s12 := Hacl_Hash_Blake2b_sigmaTable[start_idx+12]
		s13 := Hacl_Hash_Blake2b_sigmaTable[start_idx+13]
		s14 := Hacl_Hash_Blake2b_sigmaTable[start_idx+14]
		s15 := Hacl_Hash_Blake2b_sigmaTable[start_idx+15]
		uu____0 := m_w[s2]
		uu____1 := m_w[s4]
		uu____2 := m_w[s6]
		r0[0] = m_w[s0]
		r0[1] = uu____0
		r0[2] = uu____1
		r0[3] = uu____2
		uu____3 := m_w[s3]
		uu____4 := m_w[s5]
		uu____5 := m_w[s7]
		r1[0] = m_w[s1]
		r1[1] = uu____3
		r1[2] = uu____4
		r1[3] = uu____5
		uu____6 := m_w[s10]
		uu____7 := m_w[s12]
		uu____8 := m_w[s14]
		r20[0] = m_w[s8]
		r20[1] = uu____6
		r20[2] = uu____7
		r20[3] = uu____8
		uu____9 := m_w[s11]
		uu____10 := m_w[s13]
		uu____11 := m_w[s15]
		r30[0] = m_w[s9]
		r30[1] = uu____9
		r30[2] = uu____10
		r30[3] = uu____11
		x := m_st[0:]
		y := m_st[4:]
		z := m_st[8:]
		w := m_st[12:]
		a := uint32(0)
		b0 := uint32(1)
		c0 := uint32(2)
		d10 := uint32(3)
		wv_a0 := wv[a*4:]
		wv_b0 := wv[b0*4:]
		for i := 0; i < 4; i++ {
			wv_a0[i] = wv_a0[i] + wv_b0[i]
		}
		for i := 0; i < 4; i++ {
			wv_a0[i] = wv_a0[i] + x[i]
		}
		wv_a1 := wv[d10*4:]
		wv_b1 := wv[a*4:]
		for i := 0; i < 4; i++ {
			wv_a1[i] = wv_a1[i] ^ wv_b1[i]
		}
		r10 := wv_a1
		for i := 0; i < 4; i++ {
			x1 := r10[i]
			x10 := x1>>32 | x1<<32
			r10[i] = x10
		}
		wv_a2 := wv[c0*4:]
		wv_b2 := wv[d10*4:]
		for i := 0; i < 4; i++ {
			wv_a2[i] = wv_a2[i] + wv_b2[i]
		}
		wv_a3 := wv[b0*4:]
		wv_b3 := wv[c0*4:]
		for i := 0; i < 4; i++ {
			wv_a3[i] = wv_a3[i] ^ wv_b3[i]
		}
		r12 := wv_a3
		for i := 0; i < 4; i++ {
			x1 := r12[i]
			x10 := x1>>24 | x1<<40
			r12[i] = x10
		}
		wv_a4 := wv[a*4:]
		wv_b4 := wv[b0*4:]
		for i := 0; i < 4; i++ {
			wv_a4[i] = wv_a4[i] + wv_b4[i]
		}
		for i := 0; i < 4; i++ {
			wv_a4[i] = wv_a4[i] + y[i]
		}
		wv_a5 := wv[d10*4:]
		wv_b5 := wv[a*4:]
		for i := 0; i < 4; i++ {
			wv_a5[i] = wv_a5[i] ^ wv_b5[i]
		}
		r13 := wv_a5
		for i := 0; i < 4; i++ {
			x1 := r13[i]
			x10 := x1>>16 | x1<<48
			r13[i] = x10
		}
		wv_a6 := wv[c0*4:]
		wv_b6 := wv[d10*4:]
		for i := 0; i < 4; i++ {
			wv_a6[i] = wv_a6[i] + wv_b6[i]
		}
		wv_a7 := wv[b0*4:]
		wv_b7 := wv[c0*4:]
		for i := 0; i < 4; i++ {
			wv_a7[i] = wv_a7[i] ^ wv_b7[i]
		}
		r14 := wv_a7
		for i := 0; i < 4; i++ {
			x1 := r14[i]
			x10 := x1>>63 | x1<<1
			r14[i] = x10
		}
		r15 := wv[4:]
		r21 := wv[8:]
		r31 := wv[12:]
		r110 := r15
		x00 := r110[1]
		x10 := r110[2]
		x20 := r110[3]
		x30 := r110[0]
		r110[0] = x00
		r110[1] = x10
		r110[2] = x20
		r110[3] = x30
		r111 := r21
		x01 := r111[2]
		x11 := r111[3]
		x21 := r111[0]
		x31 := r111[1]
		r111[0] = x01
		r111[1] = x11
		r111[2] = x21
		r111[3] = x31
		r112 := r31
		x02 := r112[3]
		x12 := r112[0]
		x22 := r112[1]
		x32 := r112[2]
		r112[0] = x02
		r112[1] = x12
		r112[2] = x22
		r112[3] = x32
		a0 := uint32(0)
		b := uint32(1)
		c := uint32(2)
		d1 := uint32(3)
		wv_a := wv[a0*4:]
		wv_b8 := wv[b*4:]
		for i := 0; i < 4; i++ {
			wv_a[i] = wv_a[i] + wv_b8[i]
		}
		for i := 0; i < 4; i++ {
			wv_a[i] = wv_a[i] + z[i]
		}
		wv_a8 := wv[d1*4:]
		wv_b9 := wv[a0*4:]
		for i := 0; i < 4; i++ {
			wv_a8[i] = wv_a8[i] ^ wv_b9[i]
		}
		r16 := wv_a8
		for i := 0; i < 4; i++ {
			x1 := r16[i]
			x13 := x1>>32 | x1<<32
			r16[i] = x13
		}
		wv_a9 := wv[c*4:]
		wv_b10 := wv[d1*4:]
		for i := 0; i < 4; i++ {
			wv_a9[i] = wv_a9[i] + wv_b10[i]
		}
		wv_a10 := wv[b*4:]
		wv_b11 := wv[c*4:]
		for i := 0; i < 4; i++ {
			wv_a10[i] = wv_a10[i] ^ wv_b11[i]
		}
		r17 := wv_a10
		for i := 0; i < 4; i++ {
			x1 := r17[i]
			x13 := x1>>24 | x1<<40
			r17[i] = x13
		}
		wv_a11 := wv[a0*4:]
		wv_b12 := wv[b*4:]
		for i := 0; i < 4; i++ {
			wv_a11[i] = wv_a11[i] + wv_b12[i]
		}
		for i := 0; i < 4; i++ {
			wv_a11[i] = wv_a11[i] + w[i]
		}
		wv_a12 := wv[d1*4:]
		wv_b13 := wv[a0*4:]
		for i := 0; i < 4; i++ {
			wv_a12[i] = wv_a12[i] ^ wv_b13[i]
		}
		r18 := wv_a12
		for i := 0; i < 4; i++ {
			x1 := r18[i]
			x13 := x1>>16 | x1<<48
			r18[i] = x13
		}
		wv_a13 := wv[c*4:]
		wv_b14 := wv[d1*4:]
		for i := 0; i < 4; i++ {
			wv_a13[i] = wv_a13[i] + wv_b14[i]
		}
		wv_a14 := wv[b*4:]
		wv_b := wv[c*4:]
		for i := 0; i < 4; i++ {
			wv_a14[i] = wv_a14[i] ^ wv_b[i]
		}
		r19 := wv_a14
		for i := 0; i < 4; i++ {
			x1 := r19[i]
			x13 := x1>>63 | x1<<1
			r19[i] = x13
		}
		r113 := wv[4:]
		r2 := wv[8:]
		r3 := wv[12:]
		r11 := r113
		x03 := r11[3]
		x13 := r11[0]
		x23 := r11[1]
		x33 := r11[2]
		r11[0] = x03
		r11[1] = x13
		r11[2] = x23
		r11[3] = x33
		r114 := r2
		x04 := r114[2]
		x14 := r114[3]
		x24 := r114[0]
		x34 := r114[1]
		r114[0] = x04
		r114[1] = x14
		r114[2] = x24
		r114[3] = x34
		r115 := r3
		x0 := r115[1]
		x1 := r115[2]
		x2 := r115[3]
		x3 := r115[0]
		r115[0] = x0
		r115[1] = x1
		r115[2] = x2
		r115[3] = x3
	}
	s0 := hash[0:]
	s1 := hash[4:]
	r0 := wv[0:]
	r1 := wv[4:]
	r2 := wv[8:]
	r3 := wv[12:]
	for i := 0; i < 4; i++ {
		s0[i] = s0[i] ^ r0[i]
	}
	for i := 0; i < 4; i++ {
		s0[i] = s0[i] ^ r2[i]
	}
	for i := 0; i < 4; i++ {
		s1[i] = s1[i] ^ r1[i]
	}
	for i := 0; i < 4; i++ {
		s1[i] = s1[i] ^ r3[i]
	}
}

// Hacl_Hash_Blake2b_update_multi compresses the nb 128-byte blocks of
// blocks into hash, prev bytes having been hashed before them.
func Hacl_Hash_Blake2b_update_multi(len uint32, wv, hash []uint64, prev FStar_UInt128_uint128, blocks []byte, nb uint32) {
	_ = len // KRML_MAYBE_UNUSED_VAR(len)
	for i := uint32(0); i < nb; i++ {
		totlen := FStar_UInt128_add_mod(prev,
			FStar_UInt128_uint64_to_uint128(uint64((i+1)*128)))
		b := blocks[i*128:]
		blake2b_update_block(wv, hash, false, false, totlen, b)
	}
}

// Hacl_Hash_Blake2b_update_last compresses the last rem bytes of the len
// bytes of d, padded with zeros, into hash as the last block, prev bytes
// having been hashed before d.
func Hacl_Hash_Blake2b_update_last(len uint32, wv, hash []uint64, last_node bool, prev FStar_UInt128_uint128, rem uint32, d []byte) {
	var b [128]byte
	last := d[len-rem:]
	copy(b[:rem], last[:rem])
	totlen := FStar_UInt128_add_mod(prev, FStar_UInt128_uint64_to_uint128(uint64(len)))
	blake2b_update_block(wv, hash, true, last_node, totlen, b[:])
	clear(b[:]) // Lib_Memzero0_memzero(b, 128U, uint8_t, void *)
}

// Hacl_Hash_Blake2b_finish writes the first nn bytes of the digest that
// hash holds to output.
func Hacl_Hash_Blake2b_finish(nn uint32, output []byte, hash []uint64) {
	var b [64]byte
	first := b[0:]
	second := b[32:]
	row0 := hash[0:]
	row1 := hash[4:]
	for i := uint32(0); i < 4; i++ {
		store64_le(first[i*8:], row0[i])
	}
	for i := uint32(0); i < 4; i++ {
		store64_le(second[i*8:], row1[i])
	}
	final := b[:]
	copy(output[:nn], final[:nn])
	clear(b[:]) // Lib_Memzero0_memzero(b, 64U, uint8_t, void *)
}

// option___uint8_t___uint8_t___bool_____uint64_t_____uint64_t___ is a
// BLAKE2b block state, if there is one.
type option___uint8_t___uint8_t___bool_____uint64_t_____uint64_t___ struct {
	tag Hacl_Streaming_Types_optional
	v   Hacl_Hash_Blake2b_block_state_t
}

// blake2b_malloc_raw is malloc_raw of Hacl_Hash_Blake2b.c: it returns a
// new BLAKE2b state with the parameters and the key of key.
func blake2b_malloc_raw(kk Hacl_Hash_Blake2b_index, key Hacl_Hash_Blake2b_params_and_key) *Hacl_Hash_Blake2b_state_t {
	buf := make([]byte, 128) // KRML_HOST_CALLOC(128U, sizeof (uint8_t))
	if buf == nil {
		return nil
	}
	buf1 := buf
	wv0 := make([]uint64, 16) // KRML_HOST_CALLOC(16U, sizeof (uint64_t))
	var block_state option___uint8_t___uint8_t___bool_____uint64_t_____uint64_t___
	if wv0 == nil {
		block_state = option___uint8_t___uint8_t___bool_____uint64_t_____uint64_t___{
			tag: Hacl_Streaming_Types_None,
		}
	} else {
		b := make([]uint64, 16) // KRML_HOST_CALLOC(16U, sizeof (uint64_t))
		if b == nil {
			block_state = option___uint8_t___uint8_t___bool_____uint64_t_____uint64_t___{
				tag: Hacl_Streaming_Types_None,
			}
		} else {
			block_state = option___uint8_t___uint8_t___bool_____uint64_t_____uint64_t___{
				tag: Hacl_Streaming_Types_Some,
				v: Hacl_Hash_Blake2b_block_state_t{
					fst: kk.key_length,
					snd: kk.digest_length,
					thd: kk.last_node,
					f3:  Hacl_Streaming_Types_two_pointers{fst: wv0, snd: b},
				},
			}
		}
	}
	if block_state.tag == Hacl_Streaming_Types_None {
		return nil
	}
	if block_state.tag == Hacl_Streaming_Types_Some {
		block_state1 := block_state.v
		k_ := Hacl_Streaming_Types_Some
		switch k_ {
		case Hacl_Streaming_Types_None:
			return nil
		case Hacl_Streaming_Types_Some:
			kk10 := kk.key_length
			var ite uint32
			if kk10 != 0 {
				ite = 128
			} else {
				ite = 0
			}
			s := Hacl_Hash_Blake2b_state_t{block_state: block_state1, buf: buf1, total_len: uint64(ite)}
			p := new(Hacl_Hash_Blake2b_state_t) // KRML_HOST_MALLOC(sizeof (Hacl_Hash_Blake2b_state_t))
			if p != nil {
				*p = s
			}
			if p == nil {
				return nil
			}
			p1 := key.fst
			kk1 := p1.key_length
			nn := p1.digest_length
			last_node := block_state1.thd
			i := Hacl_Hash_Blake2b_index{key_length: kk1, digest_length: nn, last_node: last_node}
			h := block_state1.f3.snd
			kk20 := uint32(i.key_length)
			k_2 := key.snd
			if !(kk20 == 0) {
				sub_b := buf1[kk20:]
				clear(sub_b[:128-kk20]) // memset(sub_b, 0U, (128U - kk20) * sizeof (uint8_t))
				copy(buf1[:kk20], k_2[:kk20])
			}
			pv := *p1
			var tmp [8]uint64
			r0 := h[0:]
			r1 := h[4:]
			r2 := h[8:]
			r3 := h[12:]
			iv0 := Hacl_Hash_Blake2b_ivTable_B[0]
			iv1 := Hacl_Hash_Blake2b_ivTable_B[1]
			iv2 := Hacl_Hash_Blake2b_ivTable_B[2]
			iv3 := Hacl_Hash_Blake2b_ivTable_B[3]
			iv4 := Hacl_Hash_Blake2b_ivTable_B[4]
			iv5 := Hacl_Hash_Blake2b_ivTable_B[5]
			iv6 := Hacl_Hash_Blake2b_ivTable_B[6]
			iv7 := Hacl_Hash_Blake2b_ivTable_B[7]
			r2[0] = iv0
			r2[1] = iv1
			r2[2] = iv2
			r2[3] = iv3
			r3[0] = iv4
			r3[1] = iv5
			r3[2] = iv6
			r3[3] = iv7
			kk2 := pv.key_length
			nn1 := pv.digest_length
			for i0 := uint32(0); i0 < 2; i0++ { // KRML_MAYBE_FOR2
				os := tmp[4:]
				bj := pv.salt[i0*8:]
				os[i0] = load64_le(bj)
			}
			for i0 := uint32(0); i0 < 2; i0++ { // KRML_MAYBE_FOR2
				os := tmp[6:]
				bj := pv.personal[i0*8:]
				os[i0] = load64_le(bj)
			}
			tmp[0] = uint64(nn1) ^
				(uint64(kk2)<<8 ^
					(uint64(pv.fanout)<<16 ^
						(uint64(pv.depth)<<24 ^ uint64(pv.leaf_length)<<32)))
			tmp[1] = pv.node_offset
			tmp[2] = uint64(pv.node_depth) ^ uint64(pv.inner_length)<<8
			tmp[3] = 0
			tmp0 := tmp[0]
			tmp1 := tmp[1]
			tmp2 := tmp[2]
			tmp3 := tmp[3]
			tmp4 := tmp[4]
			tmp5 := tmp[5]
			tmp6 := tmp[6]
			tmp7 := tmp[7]
			iv0_ := iv0 ^ tmp0
			iv1_ := iv1 ^ tmp1
			iv2_ := iv2 ^ tmp2
			iv3_ := iv3 ^ tmp3
			iv4_ := iv4 ^ tmp4
			iv5_ := iv5 ^ tmp5
			iv6_ := iv6 ^ tmp6
			iv7_ := iv7 ^ tmp7
			r0[0] = iv0_
			r0[1] = iv1_
			r0[2] = iv2_
			r0[3] = iv3_
			r1[0] = iv4_
			r1[1] = iv5_
			r1[2] = iv6_
			r1[3] = iv7_
			return p
		default:
			panic("KaRaMeL incomplete match") // KRML_HOST_EXIT(253U)
		}
	}
	panic("KaRaMeL abort: unreachable (pattern matches are exhaustive in F*)") // KRML_HOST_EXIT(255U)
}

// General-purpose allocation function that gives control over all
// Blake2 parameters, including the key. Further resettings of the state SHALL be
// done with `reset_with_params_and_key`, and SHALL feature the exact same values
// for the `key_length` and `digest_length` fields as passed here. In other words,
// once you commit to a digest and key length, the only way to change these
// parameters is to allocate a new object.
//
// The caller must satisfy the following requirements.
//   - The length of the key k MUST match the value of the field key_length in the
//     parameters.
//   - The key_length must not exceed 32 for S, 64 for B.
//   - The digest_length must not exceed 32 for S, 64 for B.
func Hacl_Hash_Blake2b_malloc_with_params_and_key(p *Hacl_Hash_Blake2b_blake2_params, last_node bool, k []byte) *Hacl_Hash_Blake2b_state_t {
	pv := *p
	i1 := Hacl_Hash_Blake2b_index{key_length: pv.key_length, digest_length: pv.digest_length, last_node: last_node}
	return blake2b_malloc_raw(i1, Hacl_Hash_Blake2b_params_and_key{fst: p, snd: k})
}

// Update function; 0 = success, 1 = max length exceeded
func Hacl_Hash_Blake2b_update(state *Hacl_Hash_Blake2b_state_t, chunk []byte, chunk_len uint32) Hacl_Streaming_Types_error_code {
	s := *state
	total_len := s.total_len
	if uint64(chunk_len) > 0xffffffffffffffff-total_len {
		return Hacl_Streaming_Types_MaximumLengthExceeded
	}
	var sz uint32
	if total_len%uint64(128) == 0 && total_len > 0 {
		sz = 128
	} else {
		sz = uint32(total_len % uint64(128))
	}
	if chunk_len <= 128-sz {
		s1 := *state
		block_state1 := s1.block_state
		buf := s1.buf
		total_len1 := s1.total_len
		var sz1 uint32
		if total_len1%uint64(128) == 0 && total_len1 > 0 {
			sz1 = 128
		} else {
			sz1 = uint32(total_len1 % uint64(128))
		}
		buf2 := buf[sz1:]
		copy(buf2, chunk[:chunk_len])
		total_len2 := total_len1 + uint64(chunk_len)
		*state = Hacl_Hash_Blake2b_state_t{
			block_state: block_state1,
			buf:         buf,
			total_len:   total_len2,
		}
	} else if sz == 0 {
		s1 := *state
		block_state1 := s1.block_state
		buf := s1.buf
		total_len1 := s1.total_len
		var sz1 uint32
		if total_len1%uint64(128) == 0 && total_len1 > 0 {
			sz1 = 128
		} else {
			sz1 = uint32(total_len1 % uint64(128))
		}
		if !(sz1 == 0) {
			prevlen := total_len1 - uint64(sz1)
			acc := block_state1.f3
			wv := acc.fst
			hash := acc.snd
			nb := uint32(1)
			Hacl_Hash_Blake2b_update_multi(128,
				wv,
				hash,
				FStar_UInt128_uint64_to_uint128(prevlen),
				buf,
				nb)
		}
		var ite uint32
		if uint64(chunk_len)%uint64(128) == 0 && uint64(chunk_len) > 0 {
			ite = 128
		} else {
			ite = uint32(uint64(chunk_len) % uint64(128))
		}
		n_blocks := (chunk_len - ite) / 128
		data1_len := n_blocks * 128
		data2_len := chunk_len - data1_len
		data1 := chunk
		data2 := chunk[data1_len:]
		acc := block_state1.f3
		wv := acc.fst
		hash := acc.snd
		nb := data1_len / 128
		Hacl_Hash_Blake2b_update_multi(data1_len,
			wv,
			hash,
			FStar_UInt128_uint64_to_uint128(total_len1),
			data1,
			nb)
		dst := buf
		copy(dst, data2[:data2_len])
		*state = Hacl_Hash_Blake2b_state_t{
			block_state: block_state1,
			buf:         buf,
			total_len:   total_len1 + uint64(chunk_len),
		}
	} else {
		diff := 128 - sz
		chunk1 := chunk
		chunk2 := chunk[diff:]
		s1 := *state
		block_state10 := s1.block_state
		buf0 := s1.buf
		total_len10 := s1.total_len
		var sz10 uint32
		if total_len10%uint64(128) == 0 && total_len10 > 0 {
			sz10 = 128
		} else {
			sz10 = uint32(total_len10 % uint64(128))
		}
		buf2 := buf0[sz10:]
		copy(buf2, chunk1[:diff])
		total_len2 := total_len10 + uint64(diff)
		*state = Hacl_Hash_Blake2b_state_t{
			block_state: block_state10,
			buf:         buf0,
			total_len:   total_len2,
		}
		s10 := *state
		block_state1 := s10.block_state
		buf := s10.buf
		total_len1 := s10.total_len
		var sz1 uint32
		if total_len1%uint64(128) == 0 && total_len1 > 0 {
			sz1 = 128
		} else {
			sz1 = uint32(total_len1 % uint64(128))
		}
		if !(sz1 == 0) {
			prevlen := total_len1 - uint64(sz1)
			acc := block_state1.f3
			wv := acc.fst
			hash := acc.snd
			nb := uint32(1)
			Hacl_Hash_Blake2b_update_multi(128,
				wv,
				hash,
				FStar_UInt128_uint64_to_uint128(prevlen),
				buf,
				nb)
		}
		var ite uint32
		if uint64(chunk_len-diff)%uint64(128) == 0 && uint64(chunk_len-diff) > 0 {
			ite = 128
		} else {
			ite = uint32(uint64(chunk_len-diff) % uint64(128))
		}
		n_blocks := (chunk_len - diff - ite) / 128
		data1_len := n_blocks * 128
		data2_len := chunk_len - diff - data1_len
		data1 := chunk2
		data2 := chunk2[data1_len:]
		acc := block_state1.f3
		wv := acc.fst
		hash := acc.snd
		nb := data1_len / 128
		Hacl_Hash_Blake2b_update_multi(data1_len,
			wv,
			hash,
			FStar_UInt128_uint64_to_uint128(total_len1),
			data1,
			nb)
		dst := buf
		copy(dst, data2[:data2_len])
		*state = Hacl_Hash_Blake2b_state_t{
			block_state: block_state1,
			buf:         buf,
			total_len:   total_len1 + uint64(chunk_len-diff),
		}
	}
	return Hacl_Streaming_Types_Success
}

// Digest function. This function expects the `output` array to hold
// at least `digest_length` bytes, where `digest_length` was determined by your
// choice of `malloc` function. Concretely, if you used `malloc` or
// `malloc_with_key`, then the expected length is 32 for S, or 64 for B (default
// digest length). If you used `malloc_with_params_and_key`, then the expected
// length is whatever you chose for the `digest_length` field of your parameters.
// For convenience, this function returns `digest_length`. When in doubt, callers
// can pass an array of size HACL_BLAKE2B_32_OUT_BYTES, then use the return value
// to see how many bytes were actually written.
func Hacl_Hash_Blake2b_digest(s *Hacl_Hash_Blake2b_state_t, dst []byte) uint8 {
	block_state0 := (*s).block_state
	last_node0 := block_state0.thd
	nn0 := block_state0.snd
	kk0 := block_state0.fst
	i1 := Hacl_Hash_Blake2b_index{key_length: kk0, digest_length: nn0, last_node: last_node0}
	scrut := *s
	block_state := scrut.block_state
	buf_ := scrut.buf
	total_len := scrut.total_len
	var r uint32
	if total_len%uint64(128) == 0 && total_len > 0 {
		r = 128
	} else {
		r = uint32(total_len % uint64(128))
	}
	buf_1 := buf_
	var wv0 [16]uint64
	var b [16]uint64
	tmp_block_state := Hacl_Hash_Blake2b_block_state_t{
		fst: i1.key_length,
		snd: i1.digest_length,
		thd: i1.last_node,
		f3:  Hacl_Streaming_Types_two_pointers{fst: wv0[:], snd: b[:]},
	}
	src_b := block_state.f3.snd
	dst_b := tmp_block_state.f3.snd
	copy(dst_b[:16], src_b[:16])
	prev_len := total_len - uint64(r)
	var ite uint32
	if r%128 == 0 && r > 0 {
		ite = 128
	} else {
		ite = r % 128
	}
	buf_last := buf_1[r-ite:]
	buf_multi := buf_1
	acc0 := tmp_block_state.f3
	wv1 := acc0.fst
	hash0 := acc0.snd
	nb := uint32(0)
	Hacl_Hash_Blake2b_update_multi(0,
		wv1,
		hash0,
		FStar_UInt128_uint64_to_uint128(prev_len),
		buf_multi,
		nb)
	prev_len_last := total_len - uint64(r)
	acc := tmp_block_state.f3
	last_node1 := tmp_block_state.thd
	wv := acc.fst
	hash := acc.snd
	Hacl_Hash_Blake2b_update_last(r,
		wv,
		hash,
		last_node1,
		FStar_UInt128_uint64_to_uint128(prev_len_last),
		r,
		buf_last)
	nn1 := tmp_block_state.snd
	Hacl_Hash_Blake2b_finish(uint32(nn1), dst, tmp_block_state.f3.snd)
	block_state1 := (*s).block_state
	last_node := block_state1.thd
	nn := block_state1.snd
	kk := block_state1.fst
	return Hacl_Hash_Blake2b_index{key_length: kk, digest_length: nn, last_node: last_node}.digest_length
}

// Hacl_Hash_Blake2b_info returns the key length, the digest length and the
// last_node flag of s.
func Hacl_Hash_Blake2b_info(s *Hacl_Hash_Blake2b_state_t) Hacl_Hash_Blake2b_index {
	block_state := (*s).block_state
	last_node := block_state.thd
	nn := block_state.snd
	kk := block_state.fst
	return Hacl_Hash_Blake2b_index{key_length: kk, digest_length: nn, last_node: last_node}
}

// Copying. This preserves all parameters.
func Hacl_Hash_Blake2b_copy(state *Hacl_Hash_Blake2b_state_t) *Hacl_Hash_Blake2b_state_t {
	scrut := *state
	block_state0 := scrut.block_state
	buf0 := scrut.buf
	total_len0 := scrut.total_len
	last_node := block_state0.thd
	nn := block_state0.snd
	kk1 := block_state0.fst
	i := Hacl_Hash_Blake2b_index{key_length: kk1, digest_length: nn, last_node: last_node}
	buf := make([]byte, 128) // KRML_HOST_CALLOC(128U, sizeof (uint8_t))
	if buf == nil {
		return nil
	}
	copy(buf, buf0[:128])
	wv0 := make([]uint64, 16) // KRML_HOST_CALLOC(16U, sizeof (uint64_t))
	var block_state option___uint8_t___uint8_t___bool_____uint64_t_____uint64_t___
	if wv0 == nil {
		block_state = option___uint8_t___uint8_t___bool_____uint64_t_____uint64_t___{
			tag: Hacl_Streaming_Types_None,
		}
	} else {
		b := make([]uint64, 16) // KRML_HOST_CALLOC(16U, sizeof (uint64_t))
		if b == nil {
			block_state = option___uint8_t___uint8_t___bool_____uint64_t_____uint64_t___{
				tag: Hacl_Streaming_Types_None,
			}
		} else {
			block_state = option___uint8_t___uint8_t___bool_____uint64_t_____uint64_t___{
				tag: Hacl_Streaming_Types_Some,
				v: Hacl_Hash_Blake2b_block_state_t{
					fst: i.key_length,
					snd: i.digest_length,
					thd: i.last_node,
					f3:  Hacl_Streaming_Types_two_pointers{fst: wv0, snd: b},
				},
			}
		}
	}
	if block_state.tag == Hacl_Streaming_Types_None {
		return nil
	}
	if block_state.tag == Hacl_Streaming_Types_Some {
		block_state1 := block_state.v
		src_b := block_state0.f3.snd
		dst_b := block_state1.f3.snd
		copy(dst_b[:16], src_b[:16])
		k_ := Hacl_Streaming_Types_Some
		switch k_ {
		case Hacl_Streaming_Types_None:
			return nil
		case Hacl_Streaming_Types_Some:
			s := Hacl_Hash_Blake2b_state_t{block_state: block_state1, buf: buf, total_len: total_len0}
			p := new(Hacl_Hash_Blake2b_state_t) // KRML_HOST_MALLOC(sizeof (Hacl_Hash_Blake2b_state_t))
			if p != nil {
				*p = s
			}
			if p == nil {
				return nil
			}
			return p
		default:
			panic("KaRaMeL incomplete match") // KRML_HOST_EXIT(253U)
		}
	}
	panic("KaRaMeL abort: unreachable (pattern matches are exhaustive in F*)") // KRML_HOST_EXIT(255U)
}

/* --- Hacl_Hash_Blake2s.h ----------------------------------------------- */

const (
	HACL_HASH_BLAKE2S_BLOCK_BYTES    = 64
	HACL_HASH_BLAKE2S_OUT_BYTES      = 32
	HACL_HASH_BLAKE2S_KEY_BYTES      = 32
	HACL_HASH_BLAKE2S_SALT_BYTES     = 8
	HACL_HASH_BLAKE2S_PERSONAL_BYTES = 8
)

/* --- internal/Hacl_Hash_Blake2s.h -------------------------------------- */

// K____uint32_t___uint32_t_ is the work vector (fst) and the hash (snd) of
// a BLAKE2s state.
type K____uint32_t___uint32_t_ struct {
	fst []uint32
	snd []uint32
}

// Hacl_Hash_Blake2s_block_state_t is the key length (fst), the digest
// length (snd), the last_node flag (thd), the work vector and the hash (f3)
// of a BLAKE2s state.
type Hacl_Hash_Blake2s_block_state_t struct {
	fst uint8
	snd uint8
	thd bool
	f3  K____uint32_t___uint32_t_
}

// Hacl_Hash_Blake2s_state_t is the state of a BLAKE2s computation: the
// block state, the buffer of the last block and the number of bytes hashed
// (a block of them the key, if there is one).
type Hacl_Hash_Blake2s_state_t struct {
	block_state Hacl_Hash_Blake2s_block_state_t
	buf         []byte
	total_len   uint64
}

/* --- Hacl_Hash_Blake2s.c ----------------------------------------------- */

// blake2s_update_block is update_block of Hacl_Hash_Blake2s.c: it
// compresses the 64-byte block d into hash with the work vector wv; flag
// marks the last block, last_node the last node of a tree, and totlen is the
// number of bytes hashed up to the end of d.
func blake2s_update_block(wv, hash []uint32, flag, last_node bool, totlen uint64, d []byte) {
	var m_w [16]uint32
	for i := uint32(0); i < 16; i++ { // KRML_MAYBE_FOR16
		bj := d[i*4:]
		u := load32_le(bj)
		m_w[i] = u
	}
	var mask [4]uint32
	var wv_14 uint32
	if flag {
		wv_14 = 0xFFFFFFFF
	} else {
		wv_14 = 0
	}
	var wv_15 uint32
	if last_node {
		wv_15 = 0xFFFFFFFF
	} else {
		wv_15 = 0
	}
	mask[0] = uint32(totlen)
	mask[1] = uint32(totlen >> 32)
	mask[2] = wv_14
	mask[3] = wv_15
	copy(wv[:16], hash[:16])
	wv3 := wv[12:]
	for i := 0; i < 4; i++ { // KRML_MAYBE_FOR4
		wv3[i] = wv3[i] ^ mask[i]
	}
	for i0 := uint32(0); i0 < 10; i0++ { // KRML_MAYBE_FOR10
		start_idx := i0 % 10 * 16
		var m_st [16]uint32
		r0 := m_st[0:]
		r1 := m_st[4:]
		r20 := m_st[8:]
		r30 := m_st[12:]
		s0 := Hacl_Hash_Blake2b_sigmaTable[start_idx+0]
		s1 := Hacl_Hash_Blake2b_sigmaTable[start_idx+1]
		s2 := Hacl_Hash_Blake2b_sigmaTable[start_idx+2]
		s3 := Hacl_Hash_Blake2b_sigmaTable[start_idx+3]
		s4 := Hacl_Hash_Blake2b_sigmaTable[start_idx+4]
		s5 := Hacl_Hash_Blake2b_sigmaTable[start_idx+5]
		s6 := Hacl_Hash_Blake2b_sigmaTable[start_idx+6]
		s7 := Hacl_Hash_Blake2b_sigmaTable[start_idx+7]
		s8 := Hacl_Hash_Blake2b_sigmaTable[start_idx+8]
		s9 := Hacl_Hash_Blake2b_sigmaTable[start_idx+9]
		s10 := Hacl_Hash_Blake2b_sigmaTable[start_idx+10]
		s11 := Hacl_Hash_Blake2b_sigmaTable[start_idx+11]
		s12 := Hacl_Hash_Blake2b_sigmaTable[start_idx+12]
		s13 := Hacl_Hash_Blake2b_sigmaTable[start_idx+13]
		s14 := Hacl_Hash_Blake2b_sigmaTable[start_idx+14]
		s15 := Hacl_Hash_Blake2b_sigmaTable[start_idx+15]
		uu____0 := m_w[s2]
		uu____1 := m_w[s4]
		uu____2 := m_w[s6]
		r0[0] = m_w[s0]
		r0[1] = uu____0
		r0[2] = uu____1
		r0[3] = uu____2
		uu____3 := m_w[s3]
		uu____4 := m_w[s5]
		uu____5 := m_w[s7]
		r1[0] = m_w[s1]
		r1[1] = uu____3
		r1[2] = uu____4
		r1[3] = uu____5
		uu____6 := m_w[s10]
		uu____7 := m_w[s12]
		uu____8 := m_w[s14]
		r20[0] = m_w[s8]
		r20[1] = uu____6
		r20[2] = uu____7
		r20[3] = uu____8
		uu____9 := m_w[s11]
		uu____10 := m_w[s13]
		uu____11 := m_w[s15]
		r30[0] = m_w[s9]
		r30[1] = uu____9
		r30[2] = uu____10
		r30[3] = uu____11
		x := m_st[0:]
		y := m_st[4:]
		z := m_st[8:]
		w := m_st[12:]
		a := uint32(0)
		b0 := uint32(1)
		c0 := uint32(2)
		d10 := uint32(3)
		wv_a0 := wv[a*4:]
		wv_b0 := wv[b0*4:]
		for i := 0; i < 4; i++ {
			wv_a0[i] = wv_a0[i] + wv_b0[i]
		}
		for i := 0; i < 4; i++ {
			wv_a0[i] = wv_a0[i] + x[i]
		}
		wv_a1 := wv[d10*4:]
		wv_b1 := wv[a*4:]
		for i := 0; i < 4; i++ {
			wv_a1[i] = wv_a1[i] ^ wv_b1[i]
		}
		r10 := wv_a1
		for i := 0; i < 4; i++ {
			x1 := r10[i]
			x10 := x1>>16 | x1<<16
			r10[i] = x10
		}
		wv_a2 := wv[c0*4:]
		wv_b2 := wv[d10*4:]
		for i := 0; i < 4; i++ {
			wv_a2[i] = wv_a2[i] + wv_b2[i]
		}
		wv_a3 := wv[b0*4:]
		wv_b3 := wv[c0*4:]
		for i := 0; i < 4; i++ {
			wv_a3[i] = wv_a3[i] ^ wv_b3[i]
		}
		r12 := wv_a3
		for i := 0; i < 4; i++ {
			x1 := r12[i]
			x10 := x1>>12 | x1<<20
			r12[i] = x10
		}
		wv_a4 := wv[a*4:]
		wv_b4 := wv[b0*4:]
		for i := 0; i < 4; i++ {
			wv_a4[i] = wv_a4[i] + wv_b4[i]
		}
		for i := 0; i < 4; i++ {
			wv_a4[i] = wv_a4[i] + y[i]
		}
		wv_a5 := wv[d10*4:]
		wv_b5 := wv[a*4:]
		for i := 0; i < 4; i++ {
			wv_a5[i] = wv_a5[i] ^ wv_b5[i]
		}
		r13 := wv_a5
		for i := 0; i < 4; i++ {
			x1 := r13[i]
			x10 := x1>>8 | x1<<24
			r13[i] = x10
		}
		wv_a6 := wv[c0*4:]
		wv_b6 := wv[d10*4:]
		for i := 0; i < 4; i++ {
			wv_a6[i] = wv_a6[i] + wv_b6[i]
		}
		wv_a7 := wv[b0*4:]
		wv_b7 := wv[c0*4:]
		for i := 0; i < 4; i++ {
			wv_a7[i] = wv_a7[i] ^ wv_b7[i]
		}
		r14 := wv_a7
		for i := 0; i < 4; i++ {
			x1 := r14[i]
			x10 := x1>>7 | x1<<25
			r14[i] = x10
		}
		r15 := wv[4:]
		r21 := wv[8:]
		r31 := wv[12:]
		r110 := r15
		x00 := r110[1]
		x10 := r110[2]
		x20 := r110[3]
		x30 := r110[0]
		r110[0] = x00
		r110[1] = x10
		r110[2] = x20
		r110[3] = x30
		r111 := r21
		x01 := r111[2]
		x11 := r111[3]
		x21 := r111[0]
		x31 := r111[1]
		r111[0] = x01
		r111[1] = x11
		r111[2] = x21
		r111[3] = x31
		r112 := r31
		x02 := r112[3]
		x12 := r112[0]
		x22 := r112[1]
		x32 := r112[2]
		r112[0] = x02
		r112[1] = x12
		r112[2] = x22
		r112[3] = x32
		a0 := uint32(0)
		b := uint32(1)
		c := uint32(2)
		d1 := uint32(3)
		wv_a := wv[a0*4:]
		wv_b8 := wv[b*4:]
		for i := 0; i < 4; i++ {
			wv_a[i] = wv_a[i] + wv_b8[i]
		}
		for i := 0; i < 4; i++ {
			wv_a[i] = wv_a[i] + z[i]
		}
		wv_a8 := wv[d1*4:]
		wv_b9 := wv[a0*4:]
		for i := 0; i < 4; i++ {
			wv_a8[i] = wv_a8[i] ^ wv_b9[i]
		}
		r16 := wv_a8
		for i := 0; i < 4; i++ {
			x1 := r16[i]
			x13 := x1>>16 | x1<<16
			r16[i] = x13
		}
		wv_a9 := wv[c*4:]
		wv_b10 := wv[d1*4:]
		for i := 0; i < 4; i++ {
			wv_a9[i] = wv_a9[i] + wv_b10[i]
		}
		wv_a10 := wv[b*4:]
		wv_b11 := wv[c*4:]
		for i := 0; i < 4; i++ {
			wv_a10[i] = wv_a10[i] ^ wv_b11[i]
		}
		r17 := wv_a10
		for i := 0; i < 4; i++ {
			x1 := r17[i]
			x13 := x1>>12 | x1<<20
			r17[i] = x13
		}
		wv_a11 := wv[a0*4:]
		wv_b12 := wv[b*4:]
		for i := 0; i < 4; i++ {
			wv_a11[i] = wv_a11[i] + wv_b12[i]
		}
		for i := 0; i < 4; i++ {
			wv_a11[i] = wv_a11[i] + w[i]
		}
		wv_a12 := wv[d1*4:]
		wv_b13 := wv[a0*4:]
		for i := 0; i < 4; i++ {
			wv_a12[i] = wv_a12[i] ^ wv_b13[i]
		}
		r18 := wv_a12
		for i := 0; i < 4; i++ {
			x1 := r18[i]
			x13 := x1>>8 | x1<<24
			r18[i] = x13
		}
		wv_a13 := wv[c*4:]
		wv_b14 := wv[d1*4:]
		for i := 0; i < 4; i++ {
			wv_a13[i] = wv_a13[i] + wv_b14[i]
		}
		wv_a14 := wv[b*4:]
		wv_b := wv[c*4:]
		for i := 0; i < 4; i++ {
			wv_a14[i] = wv_a14[i] ^ wv_b[i]
		}
		r19 := wv_a14
		for i := 0; i < 4; i++ {
			x1 := r19[i]
			x13 := x1>>7 | x1<<25
			r19[i] = x13
		}
		r113 := wv[4:]
		r2 := wv[8:]
		r3 := wv[12:]
		r11 := r113
		x03 := r11[3]
		x13 := r11[0]
		x23 := r11[1]
		x33 := r11[2]
		r11[0] = x03
		r11[1] = x13
		r11[2] = x23
		r11[3] = x33
		r114 := r2
		x04 := r114[2]
		x14 := r114[3]
		x24 := r114[0]
		x34 := r114[1]
		r114[0] = x04
		r114[1] = x14
		r114[2] = x24
		r114[3] = x34
		r115 := r3
		x0 := r115[1]
		x1 := r115[2]
		x2 := r115[3]
		x3 := r115[0]
		r115[0] = x0
		r115[1] = x1
		r115[2] = x2
		r115[3] = x3
	}
	s0 := hash[0:]
	s1 := hash[4:]
	r0 := wv[0:]
	r1 := wv[4:]
	r2 := wv[8:]
	r3 := wv[12:]
	for i := 0; i < 4; i++ {
		s0[i] = s0[i] ^ r0[i]
	}
	for i := 0; i < 4; i++ {
		s0[i] = s0[i] ^ r2[i]
	}
	for i := 0; i < 4; i++ {
		s1[i] = s1[i] ^ r1[i]
	}
	for i := 0; i < 4; i++ {
		s1[i] = s1[i] ^ r3[i]
	}
}

// Hacl_Hash_Blake2s_update_multi compresses the nb 64-byte blocks of
// blocks into hash, prev bytes having been hashed before them.
func Hacl_Hash_Blake2s_update_multi(len uint32, wv, hash []uint32, prev uint64, blocks []byte, nb uint32) {
	_ = len // KRML_MAYBE_UNUSED_VAR(len)
	for i := uint32(0); i < nb; i++ {
		totlen := prev + uint64((i+1)*64)
		b := blocks[i*64:]
		blake2s_update_block(wv, hash, false, false, totlen, b)
	}
}

// Hacl_Hash_Blake2s_update_last compresses the last rem bytes of the len
// bytes of d, padded with zeros, into hash as the last block, prev bytes
// having been hashed before d.
func Hacl_Hash_Blake2s_update_last(len uint32, wv, hash []uint32, last_node bool, prev uint64, rem uint32, d []byte) {
	var b [64]byte
	last := d[len-rem:]
	copy(b[:rem], last[:rem])
	totlen := prev + uint64(len)
	blake2s_update_block(wv, hash, true, last_node, totlen, b[:])
	clear(b[:]) // Lib_Memzero0_memzero(b, 64U, uint8_t, void *)
}

// Hacl_Hash_Blake2s_finish writes the first nn bytes of the digest that
// hash holds to output.
func Hacl_Hash_Blake2s_finish(nn uint32, output []byte, hash []uint32) {
	var b [32]byte
	first := b[0:]
	second := b[16:]
	row0 := hash[0:]
	row1 := hash[4:]
	for i := uint32(0); i < 4; i++ {
		store32_le(first[i*4:], row0[i])
	}
	for i := uint32(0); i < 4; i++ {
		store32_le(second[i*4:], row1[i])
	}
	final := b[:]
	copy(output[:nn], final[:nn])
	clear(b[:]) // Lib_Memzero0_memzero(b, 32U, uint8_t, void *)
}

// option___uint8_t___uint8_t___bool_____uint32_t_____uint32_t___ is a
// BLAKE2s block state, if there is one.
type option___uint8_t___uint8_t___bool_____uint32_t_____uint32_t___ struct {
	tag Hacl_Streaming_Types_optional
	v   Hacl_Hash_Blake2s_block_state_t
}

// blake2s_malloc_raw is malloc_raw of Hacl_Hash_Blake2s.c: it returns a
// new BLAKE2s state with the parameters and the key of key.
func blake2s_malloc_raw(kk Hacl_Hash_Blake2b_index, key Hacl_Hash_Blake2b_params_and_key) *Hacl_Hash_Blake2s_state_t {
	buf := make([]byte, 64) // KRML_HOST_CALLOC(64U, sizeof (uint8_t))
	if buf == nil {
		return nil
	}
	buf1 := buf
	wv0 := make([]uint32, 16) // KRML_HOST_CALLOC(16U, sizeof (uint32_t))
	var block_state option___uint8_t___uint8_t___bool_____uint32_t_____uint32_t___
	if wv0 == nil {
		block_state = option___uint8_t___uint8_t___bool_____uint32_t_____uint32_t___{
			tag: Hacl_Streaming_Types_None,
		}
	} else {
		b := make([]uint32, 16) // KRML_HOST_CALLOC(16U, sizeof (uint32_t))
		if b == nil {
			block_state = option___uint8_t___uint8_t___bool_____uint32_t_____uint32_t___{
				tag: Hacl_Streaming_Types_None,
			}
		} else {
			block_state = option___uint8_t___uint8_t___bool_____uint32_t_____uint32_t___{
				tag: Hacl_Streaming_Types_Some,
				v: Hacl_Hash_Blake2s_block_state_t{
					fst: kk.key_length,
					snd: kk.digest_length,
					thd: kk.last_node,
					f3:  K____uint32_t___uint32_t_{fst: wv0, snd: b},
				},
			}
		}
	}
	if block_state.tag == Hacl_Streaming_Types_None {
		return nil
	}
	if block_state.tag == Hacl_Streaming_Types_Some {
		block_state1 := block_state.v
		k_ := Hacl_Streaming_Types_Some
		switch k_ {
		case Hacl_Streaming_Types_None:
			return nil
		case Hacl_Streaming_Types_Some:
			kk10 := kk.key_length
			var ite uint32
			if kk10 != 0 {
				ite = 64
			} else {
				ite = 0
			}
			s := Hacl_Hash_Blake2s_state_t{block_state: block_state1, buf: buf1, total_len: uint64(ite)}
			p := new(Hacl_Hash_Blake2s_state_t) // KRML_HOST_MALLOC(sizeof (Hacl_Hash_Blake2s_state_t))
			if p != nil {
				*p = s
			}
			if p == nil {
				return nil
			}
			p1 := key.fst
			kk1 := p1.key_length
			nn := p1.digest_length
			last_node := block_state1.thd
			i := Hacl_Hash_Blake2b_index{key_length: kk1, digest_length: nn, last_node: last_node}
			h := block_state1.f3.snd
			kk2 := uint32(i.key_length)
			k_2 := key.snd
			if !(kk2 == 0) {
				sub_b := buf1[kk2:]
				clear(sub_b[:64-kk2]) // memset(sub_b, 0U, (64U - kk2) * sizeof (uint8_t))
				copy(buf1[:kk2], k_2[:kk2])
			}
			pv := *p1
			var tmp [8]uint32
			r0 := h[0:]
			r1 := h[4:]
			r2 := h[8:]
			r3 := h[12:]
			iv0 := Hacl_Hash_Blake2b_ivTable_S[0]
			iv1 := Hacl_Hash_Blake2b_ivTable_S[1]
			iv2 := Hacl_Hash_Blake2b_ivTable_S[2]
			iv3 := Hacl_Hash_Blake2b_ivTable_S[3]
			iv4 := Hacl_Hash_Blake2b_ivTable_S[4]
			iv5 := Hacl_Hash_Blake2b_ivTable_S[5]
			iv6 := Hacl_Hash_Blake2b_ivTable_S[6]
			iv7 := Hacl_Hash_Blake2b_ivTable_S[7]
			r2[0] = iv0
			r2[1] = iv1
			r2[2] = iv2
			r2[3] = iv3
			r3[0] = iv4
			r3[1] = iv5
			r3[2] = iv6
			r3[3] = iv7
			for i0 := uint32(0); i0 < 2; i0++ { // KRML_MAYBE_FOR2
				os := tmp[4:]
				bj := pv.salt[i0*4:]
				os[i0] = load32_le(bj)
			}
			for i0 := uint32(0); i0 < 2; i0++ { // KRML_MAYBE_FOR2
				os := tmp[6:]
				bj := pv.personal[i0*4:]
				os[i0] = load32_le(bj)
			}
			tmp[0] = uint32(pv.digest_length) ^
				(uint32(pv.key_length)<<8 ^
					(uint32(pv.fanout)<<16 ^ uint32(pv.depth)<<24))
			tmp[1] = pv.leaf_length
			tmp[2] = uint32(pv.node_offset)
			tmp[3] = uint32(pv.node_offset>>32) ^
				(uint32(pv.node_depth)<<16 ^ uint32(pv.inner_length)<<24)
			tmp0 := tmp[0]
			tmp1 := tmp[1]
			tmp2 := tmp[2]
			tmp3 := tmp[3]
			tmp4 := tmp[4]
			tmp5 := tmp[5]
			tmp6 := tmp[6]
			tmp7 := tmp[7]
			iv0_ := iv0 ^ tmp0
			iv1_ := iv1 ^ tmp1
			iv2_ := iv2 ^ tmp2
			iv3_ := iv3 ^ tmp3
			iv4_ := iv4 ^ tmp4
			iv5_ := iv5 ^ tmp5
			iv6_ := iv6 ^ tmp6
			iv7_ := iv7 ^ tmp7
			r0[0] = iv0_
			r0[1] = iv1_
			r0[2] = iv2_
			r0[3] = iv3_
			r1[0] = iv4_
			r1[1] = iv5_
			r1[2] = iv6_
			r1[3] = iv7_
			return p
		default:
			panic("KaRaMeL incomplete match") // KRML_HOST_EXIT(253U)
		}
	}
	panic("KaRaMeL abort: unreachable (pattern matches are exhaustive in F*)") // KRML_HOST_EXIT(255U)
}

// General-purpose allocation function that gives control over all
// Blake2 parameters, including the key. Further resettings of the state SHALL be
// done with `reset_with_params_and_key`, and SHALL feature the exact same values
// for the `key_length` and `digest_length` fields as passed here. In other words,
// once you commit to a digest and key length, the only way to change these
// parameters is to allocate a new object.
//
// The caller must satisfy the following requirements.
//   - The length of the key k MUST match the value of the field key_length in the
//     parameters.
//   - The key_length must not exceed 32 for S, 64 for B.
//   - The digest_length must not exceed 32 for S, 64 for B.
func Hacl_Hash_Blake2s_malloc_with_params_and_key(p *Hacl_Hash_Blake2b_blake2_params, last_node bool, k []byte) *Hacl_Hash_Blake2s_state_t {
	pv := *p
	i1 := Hacl_Hash_Blake2b_index{key_length: pv.key_length, digest_length: pv.digest_length, last_node: last_node}
	return blake2s_malloc_raw(i1, Hacl_Hash_Blake2b_params_and_key{fst: p, snd: k})
}

// Update function; 0 = success, 1 = max length exceeded
func Hacl_Hash_Blake2s_update(state *Hacl_Hash_Blake2s_state_t, chunk []byte, chunk_len uint32) Hacl_Streaming_Types_error_code {
	s := *state
	total_len := s.total_len
	if uint64(chunk_len) > 0xffffffffffffffff-total_len {
		return Hacl_Streaming_Types_MaximumLengthExceeded
	}
	var sz uint32
	if total_len%uint64(64) == 0 && total_len > 0 {
		sz = 64
	} else {
		sz = uint32(total_len % uint64(64))
	}
	if chunk_len <= 64-sz {
		s1 := *state
		block_state1 := s1.block_state
		buf := s1.buf
		total_len1 := s1.total_len
		var sz1 uint32
		if total_len1%uint64(64) == 0 && total_len1 > 0 {
			sz1 = 64
		} else {
			sz1 = uint32(total_len1 % uint64(64))
		}
		buf2 := buf[sz1:]
		copy(buf2, chunk[:chunk_len])
		total_len2 := total_len1 + uint64(chunk_len)
		*state = Hacl_Hash_Blake2s_state_t{
			block_state: block_state1,
			buf:         buf,
			total_len:   total_len2,
		}
	} else if sz == 0 {
		s1 := *state
		block_state1 := s1.block_state
		buf := s1.buf
		total_len1 := s1.total_len
		var sz1 uint32
		if total_len1%uint64(64) == 0 && total_len1 > 0 {
			sz1 = 64
		} else {
			sz1 = uint32(total_len1 % uint64(64))
		}
		if !(sz1 == 0) {
			prevlen := total_len1 - uint64(sz1)
			acc := block_state1.f3
			wv := acc.fst
			hash := acc.snd
			nb := uint32(1)
			Hacl_Hash_Blake2s_update_multi(64, wv, hash, prevlen, buf, nb)
		}
		var ite uint32
		if uint64(chunk_len)%uint64(64) == 0 && uint64(chunk_len) > 0 {
			ite = 64
		} else {
			ite = uint32(uint64(chunk_len) % uint64(64))
		}
		n_blocks := (chunk_len - ite) / 64
		data1_len := n_blocks * 64
		data2_len := chunk_len - data1_len
		data1 := chunk
		data2 := chunk[data1_len:]
		acc := block_state1.f3
		wv := acc.fst
		hash := acc.snd
		nb := data1_len / 64
		Hacl_Hash_Blake2s_update_multi(data1_len, wv, hash, total_len1, data1, nb)
		dst := buf
		copy(dst, data2[:data2_len])
		*state = Hacl_Hash_Blake2s_state_t{
			block_state: block_state1,
			buf:         buf,
			total_len:   total_len1 + uint64(chunk_len),
		}
	} else {
		diff := 64 - sz
		chunk1 := chunk
		chunk2 := chunk[diff:]
		s1 := *state
		block_state10 := s1.block_state
		buf0 := s1.buf
		total_len10 := s1.total_len
		var sz10 uint32
		if total_len10%uint64(64) == 0 && total_len10 > 0 {
			sz10 = 64
		} else {
			sz10 = uint32(total_len10 % uint64(64))
		}
		buf2 := buf0[sz10:]
		copy(buf2, chunk1[:diff])
		total_len2 := total_len10 + uint64(diff)
		*state = Hacl_Hash_Blake2s_state_t{
			block_state: block_state10,
			buf:         buf0,
			total_len:   total_len2,
		}
		s10 := *state
		block_state1 := s10.block_state
		buf := s10.buf
		total_len1 := s10.total_len
		var sz1 uint32
		if total_len1%uint64(64) == 0 && total_len1 > 0 {
			sz1 = 64
		} else {
			sz1 = uint32(total_len1 % uint64(64))
		}
		if !(sz1 == 0) {
			prevlen := total_len1 - uint64(sz1)
			acc := block_state1.f3
			wv := acc.fst
			hash := acc.snd
			nb := uint32(1)
			Hacl_Hash_Blake2s_update_multi(64, wv, hash, prevlen, buf, nb)
		}
		var ite uint32
		if uint64(chunk_len-diff)%uint64(64) == 0 && uint64(chunk_len-diff) > 0 {
			ite = 64
		} else {
			ite = uint32(uint64(chunk_len-diff) % uint64(64))
		}
		n_blocks := (chunk_len - diff - ite) / 64
		data1_len := n_blocks * 64
		data2_len := chunk_len - diff - data1_len
		data1 := chunk2
		data2 := chunk2[data1_len:]
		acc := block_state1.f3
		wv := acc.fst
		hash := acc.snd
		nb := data1_len / 64
		Hacl_Hash_Blake2s_update_multi(data1_len, wv, hash, total_len1, data1, nb)
		dst := buf
		copy(dst, data2[:data2_len])
		*state = Hacl_Hash_Blake2s_state_t{
			block_state: block_state1,
			buf:         buf,
			total_len:   total_len1 + uint64(chunk_len-diff),
		}
	}
	return Hacl_Streaming_Types_Success
}

// Digest function. This function expects the `output` array to hold
// at least `digest_length` bytes, where `digest_length` was determined by your
// choice of `malloc` function. Concretely, if you used `malloc` or
// `malloc_with_key`, then the expected length is 32 for S, or 64 for B (default
// digest length). If you used `malloc_with_params_and_key`, then the expected
// length is whatever you chose for the `digest_length` field of your parameters.
// For convenience, this function returns `digest_length`. When in doubt, callers
// can pass an array of size HACL_BLAKE2S_32_OUT_BYTES, then use the return value
// to see how many bytes were actually written.
func Hacl_Hash_Blake2s_digest(s *Hacl_Hash_Blake2s_state_t, dst []byte) uint8 {
	block_state0 := (*s).block_state
	last_node0 := block_state0.thd
	nn0 := block_state0.snd
	kk0 := block_state0.fst
	i1 := Hacl_Hash_Blake2b_index{key_length: kk0, digest_length: nn0, last_node: last_node0}
	scrut := *s
	block_state := scrut.block_state
	buf_ := scrut.buf
	total_len := scrut.total_len
	var r uint32
	if total_len%uint64(64) == 0 && total_len > 0 {
		r = 64
	} else {
		r = uint32(total_len % uint64(64))
	}
	buf_1 := buf_
	var wv0 [16]uint32
	var b [16]uint32
	tmp_block_state := Hacl_Hash_Blake2s_block_state_t{
		fst: i1.key_length,
		snd: i1.digest_length,
		thd: i1.last_node,
		f3:  K____uint32_t___uint32_t_{fst: wv0[:], snd: b[:]},
	}
	src_b := block_state.f3.snd
	dst_b := tmp_block_state.f3.snd
	copy(dst_b[:16], src_b[:16])
	prev_len := total_len - uint64(r)
	var ite uint32
	if r%64 == 0 && r > 0 {
		ite = 64
	} else {
		ite = r % 64
	}
	buf_last := buf_1[r-ite:]
	buf_multi := buf_1
	acc0 := tmp_block_state.f3
	wv1 := acc0.fst
	hash0 := acc0.snd
	nb := uint32(0)
	Hacl_Hash_Blake2s_update_multi(0, wv1, hash0, prev_len, buf_multi, nb)
	prev_len_last := total_len - uint64(r)
	acc := tmp_block_state.f3
	last_node1 := tmp_block_state.thd
	wv := acc.fst
	hash := acc.snd
	Hacl_Hash_Blake2s_update_last(r, wv, hash, last_node1, prev_len_last, r, buf_last)
	nn1 := tmp_block_state.snd
	Hacl_Hash_Blake2s_finish(uint32(nn1), dst, tmp_block_state.f3.snd)
	block_state1 := (*s).block_state
	last_node := block_state1.thd
	nn := block_state1.snd
	kk := block_state1.fst
	return Hacl_Hash_Blake2b_index{key_length: kk, digest_length: nn, last_node: last_node}.digest_length
}

// Hacl_Hash_Blake2s_info returns the key length, the digest length and the
// last_node flag of s.
func Hacl_Hash_Blake2s_info(s *Hacl_Hash_Blake2s_state_t) Hacl_Hash_Blake2b_index {
	block_state := (*s).block_state
	last_node := block_state.thd
	nn := block_state.snd
	kk := block_state.fst
	return Hacl_Hash_Blake2b_index{key_length: kk, digest_length: nn, last_node: last_node}
}

// Copying. This preserves all parameters.
func Hacl_Hash_Blake2s_copy(state *Hacl_Hash_Blake2s_state_t) *Hacl_Hash_Blake2s_state_t {
	scrut := *state
	block_state0 := scrut.block_state
	buf0 := scrut.buf
	total_len0 := scrut.total_len
	last_node := block_state0.thd
	nn := block_state0.snd
	kk1 := block_state0.fst
	i := Hacl_Hash_Blake2b_index{key_length: kk1, digest_length: nn, last_node: last_node}
	buf := make([]byte, 64) // KRML_HOST_CALLOC(64U, sizeof (uint8_t))
	if buf == nil {
		return nil
	}
	copy(buf, buf0[:64])
	wv0 := make([]uint32, 16) // KRML_HOST_CALLOC(16U, sizeof (uint32_t))
	var block_state option___uint8_t___uint8_t___bool_____uint32_t_____uint32_t___
	if wv0 == nil {
		block_state = option___uint8_t___uint8_t___bool_____uint32_t_____uint32_t___{
			tag: Hacl_Streaming_Types_None,
		}
	} else {
		b := make([]uint32, 16) // KRML_HOST_CALLOC(16U, sizeof (uint32_t))
		if b == nil {
			block_state = option___uint8_t___uint8_t___bool_____uint32_t_____uint32_t___{
				tag: Hacl_Streaming_Types_None,
			}
		} else {
			block_state = option___uint8_t___uint8_t___bool_____uint32_t_____uint32_t___{
				tag: Hacl_Streaming_Types_Some,
				v: Hacl_Hash_Blake2s_block_state_t{
					fst: i.key_length,
					snd: i.digest_length,
					thd: i.last_node,
					f3:  K____uint32_t___uint32_t_{fst: wv0, snd: b},
				},
			}
		}
	}
	if block_state.tag == Hacl_Streaming_Types_None {
		return nil
	}
	if block_state.tag == Hacl_Streaming_Types_Some {
		block_state1 := block_state.v
		src_b := block_state0.f3.snd
		dst_b := block_state1.f3.snd
		copy(dst_b[:16], src_b[:16])
		k_ := Hacl_Streaming_Types_Some
		switch k_ {
		case Hacl_Streaming_Types_None:
			return nil
		case Hacl_Streaming_Types_Some:
			s := Hacl_Hash_Blake2s_state_t{block_state: block_state1, buf: buf, total_len: total_len0}
			p := new(Hacl_Hash_Blake2s_state_t) // KRML_HOST_MALLOC(sizeof (Hacl_Hash_Blake2s_state_t))
			if p != nil {
				*p = s
			}
			if p == nil {
				return nil
			}
			return p
		default:
			panic("KaRaMeL incomplete match") // KRML_HOST_EXIT(253U)
		}
	}
	panic("KaRaMeL abort: unreachable (pattern matches are exhaustive in F*)") // KRML_HOST_EXIT(255U)
}
