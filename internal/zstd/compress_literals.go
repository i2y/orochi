// Go translation of zstd 1.6.0's lib/compress/zstd_compress_literals.c.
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

// ---- Literals compression - special cases ----

// literalsHeader writes the header of a raw or rle literals section.
func literalsHeader(dst []byte, hType symbolEncodingType, srcSize int) (flSize int) {
	switch {
	case srcSize <= 31: // 2 - 1 - 5
		dst[0] = byte(uint32(hType) + uint32(srcSize<<3))
		return 1
	case srcSize <= 4095: // 2 - 2 - 12
		writeLE16(dst, 0, uint16(uint32(hType)+1<<2+uint32(srcSize<<4)))
		return 2
	default: // 2 - 2 - 20
		writeLE24(dst, 0, uint32(hType)+3<<2+uint32(srcSize<<4))
		return 3
	}
}

func noCompressLiterals(dst, src []byte) (int, ErrorCode) {
	srcSize := len(src)
	flSize := 1
	if srcSize > 31 {
		flSize++
	}
	if srcSize > 4095 {
		flSize++
	}
	if srcSize+flSize > len(dst) {
		return 0, Error_dstSize_tooSmall
	}
	literalsHeader(dst, set_basic, srcSize)
	copy(dst[flSize:], src)
	return srcSize + flSize, 0
}

func allBytesIdentical(src []byte) bool {
	b := src[0]
	for _, c := range src[1:] {
		if c != b {
			return false
		}
	}
	return true
}

// compressRleLiteralsBlock writes the literals section of len(src) times the
// byte src[0].
func compressRleLiteralsBlock(dst, src []byte) (int, ErrorCode) {
	flSize := literalsHeader(dst, set_rle, len(src))
	dst[flSize] = src[0]
	return flSize + 1, 0
}

// minLiteralsToCompress returns minimal amount of literals for literal
// compression to even be attempted. Minimum is made tighter as compression
// strategy increases.
func minLiteralsToCompress(strategy Strategy, huf_repeat HUF_repeat) int {
	// btultra2 : min 8 bytes;
	// then 2x larger for each successive compression strategy
	// max threshold 64 bytes
	if huf_repeat == HUF_repeat_valid {
		return 6
	}
	return 8 << min(9-uint(strategy), 3)
}

// compressLiterals writes the literals section of a block.
func compressLiterals(dst, src []byte, entropyWorkspace *HUF_compress_tables, prevHuf, nextHuf *hufCTables, strategy Strategy, disableLiteralCompression, suspectUncompressible bool) (int, ErrorCode) {
	srcSize := len(src)
	lhSize := 3
	if srcSize >= 1*KB {
		lhSize++
	}
	if srcSize >= 16*KB {
		lhSize++
	}
	singleStream := srcSize < 256
	hType := set_compressed

	// Prepare nextEntropy assuming reusing the existing table
	*nextHuf = *prevHuf

	if disableLiteralCompression {
		return noCompressLiterals(dst, src)
	}

	// if too small, don't even attempt compression (speed opt)
	if srcSize < minLiteralsToCompress(strategy, prevHuf.repeatMode) {
		return noCompressLiterals(dst, src)
	}

	if len(dst) < lhSize+1 {
		return 0, Error_dstSize_tooSmall // not enough space for compression
	}
	repeat := prevHuf.repeatMode
	flags := uint32(0)
	if strategy < lazy && srcSize <= 1024 {
		flags |= HUF_flags_preferRepeat
	}
	if strategy >= HUF_OPTIMAL_DEPTH_THRESHOLD {
		flags |= HUF_flags_optimalDepth
	}
	if suspectUncompressible {
		flags |= HUF_flags_suspectUncompressible
	}

	if repeat == HUF_repeat_valid && lhSize == 3 {
		singleStream = true
	}
	huf_compress := HUF_compress4X_repeat
	if singleStream {
		huf_compress = HUF_compress1X_repeat
	}
	cLitSize, err := huf_compress(dst[lhSize:], src, HUF_SYMBOLVALUE_MAX, LitHufLog, entropyWorkspace, &nextHuf.CTable, &repeat, flags)
	if repeat != HUF_repeat_none {
		// reused the existing table
		hType = set_repeat
	}

	if cLitSize == 0 || cLitSize >= srcSize-minGain(srcSize, strategy) || err != 0 {
		*nextHuf = *prevHuf
		return noCompressLiterals(dst, src)
	}
	if cLitSize == 1 {
		// A return value of 1 signals that the alphabet consists of a single symbol.
		// However, in some rare circumstances, it could be the compressed size (a single byte).
		// For that outcome to have a chance to happen, it's necessary that srcSize < 8.
		// (it's also necessary to not generate statistics).
		// Therefore, in such a case, actively check that all bytes are identical.
		if srcSize >= 8 || allBytesIdentical(src) {
			*nextHuf = *prevHuf
			return compressRleLiteralsBlock(dst, src)
		}
	}

	if hType == set_compressed {
		// using a newly constructed table
		nextHuf.repeatMode = HUF_repeat_check
	}

	// Build header
	switch lhSize {
	case 3: // 2 - 2 - 10 - 10
		lhc := uint32(hType) + bool2u32(!singleStream)<<2 + uint32(srcSize)<<4 + uint32(cLitSize)<<14
		writeLE24(dst, 0, lhc)
	case 4: // 2 - 2 - 14 - 14
		lhc := uint32(hType) + 2<<2 + uint32(srcSize)<<4 + uint32(cLitSize)<<18
		writeLE32(dst, 0, lhc)
	case 5: // 2 - 2 - 18 - 18
		lhc := uint32(hType) + 3<<2 + uint32(srcSize)<<4 + uint32(cLitSize)<<22
		writeLE32(dst, 0, lhc)
		dst[4] = byte(cLitSize >> 10)
	}
	return lhSize + cLitSize, 0
}
