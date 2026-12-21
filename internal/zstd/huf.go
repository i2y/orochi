// Go translation of zstd 1.6.0's lib/common/huf.h: huffman codec, part of the New
// Generation Entropy library (https://github.com/Cyan4973/FiniteStateEntropy).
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

const HUF_BLOCKSIZE_MAX = 128 * 1024 // maximum input size for a single block compressed with HUF_compress

const (
	HUF_TABLELOG_MAX         = 12 // max runtime value of tableLog
	HUF_TABLELOG_DEFAULT     = 11 // default tableLog value when none specified
	HUF_SYMBOLVALUE_MAX      = 255
	HUF_TABLELOG_ABSOLUTEMAX = 12 // absolute limit of HUF_MAX_TABLELOG
)

const HUF_CTABLEBOUND = 129

// HUF_BLOCKBOUND is only true when incompressible is pre-filtered with fast
// heuristic.
func HUF_BLOCKBOUND(size int) int { return size + size>>8 + 8 }

func HUF_COMPRESSBOUND(size int) int { return HUF_CTABLEBOUND + HUF_BLOCKBOUND(size) }

// HUF_CElt is a cell of the compression table: a table for maxSymbolValue has
// maxSymbolValue+2 cells, of which the first is its header.
type HUF_CElt uint64

const HUF_CTABLE_SIZE_ST = HUF_SYMBOLVALUE_MAX + 2

// HUF_DTable is the decompression table.
//
// orochi: in C it is an array of U32: a header (DTableDesc), then cells of two
// bytes (HUF_DEltX1) or of four (HUF_DEltX2). Here each kind of cell has an array
// of its own, of the size of the largest table (HUF_TABLELOG_MAX). A cell of x1
// is byte<<8 | nbBits, one of x2 is length<<24 | nbBits<<16 | sequence, the
// value of the C struct read as a little-endian number. The field maxTableLog of
// the header is always ZSTD_HUFFDTABLE_CAPACITY_LOG, which is HUF_TABLELOG_MAX.
type HUF_DTable struct {
	tableType uint8 // 0: x1, 1: x2
	tableLog  uint8
	x1        [1 << HUF_TABLELOG_MAX]uint16
	x2        [1 << HUF_TABLELOG_MAX]uint32
}

// The bits of the argument flags. orochi: HUF_flags_bmi2, HUF_flags_disableAsm
// and HUF_flags_disableFast select code that is not translated.
const (
	// If set: test possible table depths to find the one that produces the
	// smallest header + encoded size. If unset: use heuristic to find the table
	// depth.
	HUF_flags_optimalDepth = 1 << 1
	// If set: if the previous table can encode the input, always reuse the
	// previous table. If unset: if the previous table can encode the input, reuse
	// the previous table if it results in a smaller output.
	HUF_flags_preferRepeat = 1 << 2
	// If set: sample the input and check if the sample is uncompressible, if it is
	// then don't attempt to compress. If unset: always histogram the entire input.
	HUF_flags_suspectUncompressible = 1 << 3
)

const HUF_OPTIMAL_DEPTH_THRESHOLD = btultra

// HUF_repeat tells if the table of the previous block can be used again.
type HUF_repeat uint8

const (
	HUF_repeat_none  HUF_repeat = iota // cannot use the previous table
	HUF_repeat_check                   // can use the previous table but it must be checked
	HUF_repeat_valid                   // can use the previous table and it is assumed to be valid
)
