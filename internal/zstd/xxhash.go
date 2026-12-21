// Go translation of the XXH64 functions of zstd 1.6.0's lib/common/xxhash.h.
//
// xxHash - Extremely Fast Hash algorithm
// Header File
// Copyright (c) Yann Collet - Meta Platforms, Inc
//
// This source code is licensed under both the BSD-style license (found in the
// LICENSE file in the root directory of this source tree) and the GPLv2 (found
// in the COPYING file in the root directory of this source tree).
// You may select, at your option, one of the above-listed licenses.
//
// orochi selects the BSD-style license; it is the file LICENSE of this folder.

package zstd

import (
	"encoding/binary"
	"math/bits"
)

const (
	XXH_PRIME64_1 uint64 = 0x9E3779B185EBCA87
	XXH_PRIME64_2 uint64 = 0xC2B2AE3D27D4EB4F
	XXH_PRIME64_3 uint64 = 0x165667B19E3779F9
	XXH_PRIME64_4 uint64 = 0x85EBCA77C2B2AE63
	XXH_PRIME64_5 uint64 = 0x27D4EB2F165667C5
)

// XXH64_state is XXH64_state_t.
type XXH64_state struct {
	total_len uint64
	v         [4]uint64
	mem64     [32]byte
	memsize   int
}

func XXH64_round(acc, input uint64) uint64 {
	return bits.RotateLeft64(acc+input*XXH_PRIME64_2, 31) * XXH_PRIME64_1
}

func XXH64_mergeRound(acc, val uint64) uint64 {
	return (acc^XXH64_round(0, val))*XXH_PRIME64_1 + XXH_PRIME64_4
}

func XXH64_avalanche(hash uint64) uint64 {
	hash ^= hash >> 33
	hash *= XXH_PRIME64_2
	hash ^= hash >> 29
	hash *= XXH_PRIME64_3
	return hash ^ hash>>32
}

// XXH64_finalize processes the last bytes, fewer than 32.
func XXH64_finalize(hash uint64, p []byte) uint64 {
	for len(p) >= 8 {
		hash ^= XXH64_round(0, binary.LittleEndian.Uint64(p))
		hash = bits.RotateLeft64(hash, 27)*XXH_PRIME64_1 + XXH_PRIME64_4
		p = p[8:]
	}
	if len(p) >= 4 {
		hash ^= uint64(binary.LittleEndian.Uint32(p)) * XXH_PRIME64_1
		hash = bits.RotateLeft64(hash, 23)*XXH_PRIME64_2 + XXH_PRIME64_3
		p = p[4:]
	}
	for _, c := range p {
		hash ^= uint64(c) * XXH_PRIME64_5
		hash = bits.RotateLeft64(hash, 11) * XXH_PRIME64_1
	}
	return XXH64_avalanche(hash)
}

func XXH64_converge(v *[4]uint64) uint64 {
	h64 := bits.RotateLeft64(v[0], 1) + bits.RotateLeft64(v[1], 7) + bits.RotateLeft64(v[2], 12) + bits.RotateLeft64(v[3], 18)
	h64 = XXH64_mergeRound(h64, v[0])
	h64 = XXH64_mergeRound(h64, v[1])
	h64 = XXH64_mergeRound(h64, v[2])
	return XXH64_mergeRound(h64, v[3])
}

// XXH64_stripes consumes the whole 32-byte stripes of p and returns the rest.
func XXH64_stripes(v *[4]uint64, p []byte) []byte {
	v1, v2, v3, v4 := v[0], v[1], v[2], v[3]
	for len(p) >= 32 {
		v1 = XXH64_round(v1, binary.LittleEndian.Uint64(p[0:8]))
		v2 = XXH64_round(v2, binary.LittleEndian.Uint64(p[8:16]))
		v3 = XXH64_round(v3, binary.LittleEndian.Uint64(p[16:24]))
		v4 = XXH64_round(v4, binary.LittleEndian.Uint64(p[24:32]))
		p = p[32:]
	}
	v[0], v[1], v[2], v[3] = v1, v2, v3, v4
	return p
}

// XXH64 is the hash of input.
func XXH64(input []byte, seed uint64) uint64 {
	h64 := seed + XXH_PRIME64_5
	rest := input
	if len(input) >= 32 {
		v := [4]uint64{seed + XXH_PRIME64_1 + XXH_PRIME64_2, seed + XXH_PRIME64_2, seed, seed - XXH_PRIME64_1}
		rest = XXH64_stripes(&v, input)
		h64 = XXH64_converge(&v)
	}
	return XXH64_finalize(h64+uint64(len(input)), rest)
}

func XXH64_reset(state *XXH64_state, seed uint64) {
	*state = XXH64_state{}
	state.v = [4]uint64{seed + XXH_PRIME64_1 + XXH_PRIME64_2, seed + XXH_PRIME64_2, seed, seed - XXH_PRIME64_1}
}

func XXH64_update(state *XXH64_state, input []byte) {
	state.total_len += uint64(len(input))
	if state.memsize+len(input) < 32 { // fill in tmp buffer
		state.memsize += copy(state.mem64[state.memsize:], input)
		return
	}
	if state.memsize != 0 { // tmp buffer is full
		input = input[copy(state.mem64[state.memsize:], input):]
		XXH64_stripes(&state.v, state.mem64[:])
		state.memsize = 0
	}
	input = XXH64_stripes(&state.v, input)
	state.memsize = copy(state.mem64[:], input)
}

func XXH64_digest(state *XXH64_state) uint64 {
	h64 := state.v[2] /*seed*/ + XXH_PRIME64_5
	if state.total_len >= 32 {
		h64 = XXH64_converge(&state.v)
	}
	return XXH64_finalize(h64+state.total_len, state.mem64[:state.total_len&31])
}
