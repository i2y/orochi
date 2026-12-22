// Go translation of zstd 1.6.0's lib/common/zstd_internal.h, lib/common/mem.h
// and lib/common/bits.h.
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

import (
	"encoding/binary"
	"math/bits"
	"unsafe"
)

// ---- zstd_internal.h: common constants ----

const OPT_NUM = 1 << 12

const REP_NUM = 3 // number of repcodes

var repStartValue = [REP_NUM]uint32{1, 4, 8}

const (
	KB = 1 << 10
	MB = 1 << 20
	GB = 1 << 30
)

const WINDOWLOG_ABSOLUTEMIN = 10

var (
	fcs_fieldSize = [4]int{0, 2, 4, 8}
	did_fieldSize = [4]int{0, 1, 2, 4}
)

const (
	FRAMEIDSIZE       = 4 // size of the magic number
	BLOCKHEADERSIZE   = 3
	blockHeaderSize   = BLOCKHEADERSIZE
	FRAMECHECKSUMSIZE = 4
)

// blockType is blockType_e.
type blockType uint8

const (
	bt_raw blockType = iota
	bt_rle
	bt_compressed
	bt_reserved
)

const (
	MIN_SEQUENCES_SIZE         = 1     // nbSeq==0
	MIN_CBLOCK_SIZE            = 1 + 1 // litCSize, RLE or RAW; for a non-null block
	MIN_LITERALS_FOR_4_STREAMS = 6
)

// symbolEncodingType is SymbolEncodingType_e.
type symbolEncodingType uint8

const (
	set_basic symbolEncodingType = iota
	set_rle
	set_compressed
	set_repeat
)

const (
	LONGNBSEQ = 0x7F00

	MINMATCH = 3

	Litbits       = 8
	LitHufLog     = 11
	MaxLit        = 1<<Litbits - 1
	MaxML         = 52
	MaxLL         = 35
	DefaultMaxOff = 28
	MaxOff        = 31
	MaxSeq        = MaxML // max(MaxLL, MaxML); MaxOff < MaxLL, MaxML
	MLFSELog      = 9
	LLFSELog      = 9
	OffFSELog     = 8
	MaxFSELog     = 9
	MaxMLBits     = 16
	MaxLLBits     = 16

	MAX_HUF_HEADER_SIZE = 128 // header + <= 127 byte tree description
	// Each table cannot take more than #symbols * FSELog bits.
	MAX_FSE_HEADERS_SIZE = ((MaxML+1)*MLFSELog + (MaxLL+1)*LLFSELog + (MaxOff+1)*OffFSELog + 7) / 8
)

const (
	LL_defaultNormLog = 6
	ML_defaultNormLog = 6
	OF_defaultNormLog = 5
)

var LL_bits = [MaxLL + 1]uint8{
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	1, 1, 1, 1, 2, 2, 3, 3,
	4, 6, 7, 8, 9, 10, 11, 12,
	13, 14, 15, 16,
}

var LL_defaultNorm = [MaxLL + 1]int16{
	4, 3, 2, 2, 2, 2, 2, 2,
	2, 2, 2, 2, 2, 1, 1, 1,
	2, 2, 2, 2, 2, 2, 2, 2,
	2, 3, 2, 1, 1, 1, 1, 1,
	-1, -1, -1, -1,
}

var ML_bits = [MaxML + 1]uint8{
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	0, 0, 0, 0, 0, 0, 0, 0,
	1, 1, 1, 1, 2, 2, 3, 3,
	4, 4, 5, 7, 8, 9, 10, 11,
	12, 13, 14, 15, 16,
}

var ML_defaultNorm = [MaxML + 1]int16{
	1, 4, 3, 2, 2, 2, 2, 2,
	2, 1, 1, 1, 1, 1, 1, 1,
	1, 1, 1, 1, 1, 1, 1, 1,
	1, 1, 1, 1, 1, 1, 1, 1,
	1, 1, 1, 1, 1, 1, 1, 1,
	1, 1, 1, 1, 1, 1, -1, -1,
	-1, -1, -1, -1, -1,
}

var OF_defaultNorm = [DefaultMaxOff + 1]int16{
	1, 1, 1, 1, 1, 1, 2, 2,
	2, 1, 1, 1, 1, 1, 1, 1,
	1, 1, 1, 1, 1, 1, 1, 1,
	-1, -1, -1, -1, -1,
}

const (
	WILDCOPY_OVERLENGTH = 32
	WILDCOPY_VECLEN     = 16
)

// limitCopy is ZSTD_limitCopy.
func limitCopy(dst, src []byte) int { return copy(dst, src) }

// frameSizeInfo is ZSTD_frameSizeInfo.
type frameSizeInfo struct {
	nbBlocks          int
	compressedSize    int
	decompressedBound uint64
}

// blockProperties is blockProperties_t.
type blockProperties struct {
	blockType blockType
	lastBlock bool
	origSize  uint32
}

// ---- mem.h ----
//
// The functions take a slice and the index of the first byte. An access beyond
// the length of the slice panics.

func readLE16(b []byte, i int) uint16 { return binary.LittleEndian.Uint16(b[i:]) }
func readLE24(b []byte, i int) uint32 {
	return uint32(binary.LittleEndian.Uint16(b[i:])) | uint32(b[i+2])<<16
}

// readLE32 and readLE64 are as binary.LittleEndian's functions for b[i:], in
// fewer instructions: the bounds of the first and of the last byte are checked,
// and no slice is made.
func readLE32(b []byte, i int) uint32 {
	_, _ = b[i], b[i+3]
	return binary.LittleEndian.Uint32((*[4]byte)(unsafe.Add(unsafe.Pointer(unsafe.SliceData(b)), i))[:])
}
func readLE64(b []byte, i int) uint64 {
	_, _ = b[i], b[i+7]
	return binary.LittleEndian.Uint64((*[8]byte)(unsafe.Add(unsafe.Pointer(unsafe.SliceData(b)), i))[:])
}

func writeLE16(b []byte, i int, v uint16) { binary.LittleEndian.PutUint16(b[i:], v) }
func writeLE24(b []byte, i int, v uint32) {
	binary.LittleEndian.PutUint16(b[i:], uint16(v))
	b[i+2] = byte(v >> 16)
}
func writeLE32(b []byte, i int, v uint32) { binary.LittleEndian.PutUint32(b[i:], v) }
func writeLE64(b []byte, i int, v uint64) { binary.LittleEndian.PutUint64(b[i:], v) }

// ---- bits.h ----
//
// Like the C functions, these have no use for the value 0.

func countTrailingZeros32(val uint32) uint32 { return uint32(bits.TrailingZeros32(val)) }
func countLeadingZeros32(val uint32) uint32  { return uint32(bits.LeadingZeros32(val)) }
func countTrailingZeros64(val uint64) uint32 { return uint32(bits.TrailingZeros64(val)) }
func countLeadingZeros64(val uint64) uint32  { return uint32(bits.LeadingZeros64(val)) }

// nbCommonBytes is ZSTD_NbCommonBytes for a difference of two little-endian
// 64-bit words.
func nbCommonBytes(val uint64) int { return bits.TrailingZeros64(val) >> 3 }

// highbit32 is ZSTD_highbit32: the position of the highest bit set.
func highbit32(val uint32) uint32 { return uint32(bits.Len32(val)) - 1 }

func rotateRight_U64(value uint64, count uint32) uint64 {
	return bits.RotateLeft64(value, -int(count))
}
func rotateRight_U32(value uint32, count uint32) uint32 {
	return bits.RotateLeft32(value, -int(count))
}
func rotateRight_U16(value uint16, count uint32) uint16 {
	return bits.RotateLeft16(value, -int(count))
}
