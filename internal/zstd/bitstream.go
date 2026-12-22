// Go translation of zstd 1.6.0's lib/common/bitstream.h (part of the FSE
// library, https://github.com/Cyan4973/FiniteStateEntropy).
//
// Copyright (c) Meta Platforms, Inc. and affiliates.
// All rights reserved.
//
// This source code is licensed under both the BSD-style license (found in the
// LICENSE file in the root directory of this source tree) and the GPLv2 (found
// in the COPYING file in the root directory of this source tree).
// You may select, at your option, one of the above-listed licenses.
//
// orochi selects the BSD-style license; it is the file LICENSE of this folder.

package zstd

import "encoding/binary"

// ---- bitStream encoding (write forward) ----
//
// A critical property of these streams is that they encode and decode in
// reverse direction: the first bit sequence that is added is the last to be
// read.

// BIT_CStream is BIT_CStream_t: ptr and endPtr are indices of buf, whose first
// byte is C's startPtr.
type BIT_CStream struct {
	bitContainer uint64
	bitPos       uint32
	ptr          int
	endPtr       int
	buf          []byte
}

const bitContainerSize = 8 // sizeof(BitContainerType)

// BIT_initCStream starts a stream in dst, which must be longer than
// bitContainerSize. The stream never writes outside of dst.
func BIT_initCStream(bitC *BIT_CStream, dst []byte) ErrorCode {
	bitC.bitContainer = 0
	bitC.bitPos = 0
	bitC.buf = dst
	bitC.ptr = 0
	bitC.endPtr = len(dst) - bitContainerSize
	if len(dst) <= bitContainerSize {
		return Error_dstSize_tooSmall
	}
	return 0
}

// BIT_getLowerBits is BIT_getLowerBits, for nbBits < 32.
func BIT_getLowerBits(bitContainer uint64, nbBits uint32) uint64 {
	return bitContainer & (1<<(nbBits&63) - 1)
}

// BIT_addBits adds up to 31 bits. It does not check for register overflow.
func BIT_addBits(bitC *BIT_CStream, value uint64, nbBits uint32) {
	bitC.bitContainer |= BIT_getLowerBits(value, nbBits) << (bitC.bitPos & 63)
	bitC.bitPos += nbBits
}

// BIT_addBitsFast works only if all the bits of value above nbBits are 0.
func BIT_addBitsFast(bitC *BIT_CStream, value uint64, nbBits uint32) {
	bitC.bitContainer |= value << (bitC.bitPos & 63)
	bitC.bitPos += nbBits
}

// BIT_flushBitsFast writes the whole bytes of the register. It does not check
// for overflow of the buffer. orochi: where C would write outside of the
// buffer, this panics.
func BIT_flushBitsFast(bitC *BIT_CStream) {
	nbBytes := bitC.bitPos >> 3
	binary.LittleEndian.PutUint64(bitC.buf[bitC.ptr:], bitC.bitContainer)
	bitC.ptr += int(nbBytes)
	bitC.bitPos &= 7
	bitC.bitContainer >>= (nbBytes * 8) & 63
}

// BIT_flushBits is the safe version of BIT_flushBitsFast. It does not signal
// buffer overflow, which BIT_closeCStream reveals.
func BIT_flushBits(bitC *BIT_CStream) {
	nbBytes := bitC.bitPos >> 3
	binary.LittleEndian.PutUint64(bitC.buf[bitC.ptr:], bitC.bitContainer)
	bitC.ptr = min(bitC.ptr+int(nbBytes), bitC.endPtr)
	bitC.bitPos &= 7
	bitC.bitContainer >>= (nbBytes * 8) & 63
}

// BIT_closeCStream returns the size of the stream in bytes, or 0 if it could
// not fit into the buffer.
func BIT_closeCStream(bitC *BIT_CStream) int {
	BIT_addBitsFast(bitC, 1, 1) // endMark
	BIT_flushBits(bitC)
	if bitC.ptr >= bitC.endPtr {
		return 0 // overflow detected
	}
	if bitC.bitPos > 0 {
		return bitC.ptr + 1
	}
	return bitC.ptr
}

// ---- bitStream decoding (read backward) ----

// BIT_DStream is BIT_DStream_t: ptr is an index of buf, whose first byte is
// C's start; limitPtr is bitContainerSize.
type BIT_DStream struct {
	bitContainer uint64
	bitsConsumed uint32
	ptr          int
	buf          []byte
}

// BIT_DStream_status is the result of BIT_reloadDStream.
type BIT_DStream_status uint8

const (
	BIT_DStream_unfinished  BIT_DStream_status = 0 // fully refilled
	BIT_DStream_endOfBuffer BIT_DStream_status = 1 // still some bits left in bitstream
	BIT_DStream_completed   BIT_DStream_status = 2 // bitstream entirely consumed, bit-exact
	BIT_DStream_overflow    BIT_DStream_status = 3 // user requested more bits than present in bitstream
)

// BIT_initDStream initializes a stream over src, which must have the exact size
// of the bitstream.
func BIT_initDStream(bitD *BIT_DStream, src []byte) ErrorCode {
	srcSize := len(src)
	if srcSize < 1 {
		*bitD = BIT_DStream{}
		return Error_srcSize_wrong
	}
	bitD.buf = src
	lastByte := src[srcSize-1]
	if srcSize >= bitContainerSize { // normal case
		bitD.ptr = srcSize - bitContainerSize
		bitD.bitContainer = binary.LittleEndian.Uint64(src[bitD.ptr:])
		if lastByte == 0 {
			bitD.bitsConsumed = 0
			return Error_GENERIC // endMark not present
		}
		bitD.bitsConsumed = 8 - highbit32(uint32(lastByte))
		return 0
	}
	bitD.ptr = 0
	bitD.bitContainer = 0
	for i, c := range src {
		bitD.bitContainer |= uint64(c) << (uint(i) * 8)
	}
	if lastByte == 0 {
		bitD.bitsConsumed = 0
		return Error_corruption_detected // endMark not present
	}
	bitD.bitsConsumed = 8 - highbit32(uint32(lastByte)) + uint32(bitContainerSize-srcSize)*8
	return 0
}

// BIT_lookBits provides the next nbBits bits (at most 31) from the local
// register, which is not modified. If the register has fewer bits, the
// bitstream is corrupted and the result has no meaning.
func BIT_lookBits(bitD *BIT_DStream, nbBits uint32) uint64 {
	return bitD.bitContainer >> ((64 - bitD.bitsConsumed - nbBits) & 63) & (1<<(nbBits&63) - 1)
}

// BIT_lookBitsFast works only if nbBits >= 1.
func BIT_lookBitsFast(bitD *BIT_DStream, nbBits uint32) uint64 {
	return bitD.bitContainer << (bitD.bitsConsumed & 63) >> ((64 - nbBits) & 63)
}

func BIT_skipBits(bitD *BIT_DStream, nbBits uint32) { bitD.bitsConsumed += nbBits }

// BIT_readBits reads (consumes) the next nbBits bits.
func BIT_readBits(bitD *BIT_DStream, nbBits uint32) uint64 {
	value := BIT_lookBits(bitD, nbBits)
	bitD.bitsConsumed += nbBits
	return value
}

// BIT_readBitsFast works only if nbBits >= 1.
func BIT_readBitsFast(bitD *BIT_DStream, nbBits uint32) uint64 {
	value := BIT_lookBitsFast(bitD, nbBits)
	bitD.bitsConsumed += nbBits
	return value
}

// BIT_reloadDStream refills the register from the buffer. It never reads
// outside of the buffer. When the status is BIT_DStream_unfinished, the register
// has at least 57 bits.
func BIT_reloadDStream(bitD *BIT_DStream) BIT_DStream_status {
	if bitD.bitsConsumed <= 64 && bitD.ptr >= bitContainerSize { // BIT_reloadDStream_internal
		bitD.ptr -= int(bitD.bitsConsumed >> 3)
		bitD.bitsConsumed &= 7
		bitD.bitContainer = binary.LittleEndian.Uint64(bitD.buf[bitD.ptr:])
		return BIT_DStream_unfinished
	}
	return BIT_reloadDStream_slow(bitD)
}

func BIT_reloadDStream_slow(bitD *BIT_DStream) BIT_DStream_status {
	// note : once in overflow mode, a bitstream remains in this mode until it's reset
	if bitD.bitsConsumed > 64 {
		// orochi: C lets ptr point to a word of zeros here. All that matters is
		// that it is not the start of the buffer.
		bitD.ptr = -1
		return BIT_DStream_overflow
	}
	if bitD.ptr == 0 {
		// reached end of bitStream => no update
		if bitD.bitsConsumed < 64 {
			return BIT_DStream_endOfBuffer
		}
		return BIT_DStream_completed
	}
	// start < ptr < limitPtr => cautious update
	nbBytes := int(bitD.bitsConsumed >> 3)
	result := BIT_DStream_unfinished
	if nbBytes > bitD.ptr {
		nbBytes = bitD.ptr
		result = BIT_DStream_endOfBuffer
	}
	bitD.ptr -= nbBytes
	bitD.bitsConsumed -= uint32(nbBytes) * 8
	bitD.bitContainer = binary.LittleEndian.Uint64(bitD.buf[bitD.ptr:])
	return result
}

// BIT_endOfDStream tells if the stream has exactly reached its end (all bits
// consumed).
func BIT_endOfDStream(bitD *BIT_DStream) bool {
	return bitD.ptr == 0 && bitD.bitsConsumed == 64
}
