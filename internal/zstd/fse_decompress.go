// Go translation of zstd 1.6.0's lib/common/fse_decompress.c: Finite State Entropy
// decoder (https://github.com/Cyan4973/FiniteStateEntropy).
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

// FSE_buildDTable fills the first 1<<tableLog cells of tableDecode from the
// counts of the symbols 0 to len(normalizedCounter)-1, as FSE_readNCount returns
// them.
//
// orochi: C has a second way to spread the symbols, which is faster and gives the
// same table, when no symbol has the count -1. The fast mode, for tables where
// each cell reads at least one bit, is not translated: only the weights of
// Huffman tables use this decoder.
func FSE_buildDTable(tableDecode []FSE_decode, normalizedCounter []int16, tableLog uint32) ErrorCode {
	var symbolNext [FSE_MAX_SYMBOL_VALUE + 1]uint16
	tableSize := uint32(1) << tableLog
	highThreshold := tableSize - 1

	// Init, lay down lowprob symbols
	for s, n := range normalizedCounter {
		if n == -1 {
			tableDecode[highThreshold].symbol = uint8(s)
			highThreshold--
			symbolNext[s] = 1
		} else {
			symbolNext[s] = uint16(n)
		}
	}

	// Spread symbols
	tableMask := tableSize - 1
	step := FSE_TABLESTEP(tableSize)
	position := uint32(0)
	for s, n := range normalizedCounter {
		for i := 0; i < int(n); i++ {
			tableDecode[position].symbol = uint8(s)
			position = (position + step) & tableMask
			for position > highThreshold { // lowprob area
				position = (position + step) & tableMask
			}
		}
	}
	if position != 0 {
		return Error_GENERIC // position must reach all cells once, otherwise normalizedCounter is incorrect
	}

	// Build Decoding table
	for u := range tableDecode[:tableSize] {
		cell := &tableDecode[u]
		nextState := uint32(symbolNext[cell.symbol])
		symbolNext[cell.symbol]++
		cell.nbBits = uint8(tableLog - highbit32(nextState))
		cell.newState = uint16(nextState<<cell.nbBits - tableSize)
	}
	return 0
}

func FSE_decompress_usingDTable(dst, cSrc []byte, dt []FSE_decode, tableLog uint32) (int, ErrorCode) {
	op := 0
	omax := len(dst)
	olimit := omax - 3

	var bitD BIT_DStream
	var state1, state2 FSE_DState

	// Init
	if code := BIT_initDStream(&bitD, cSrc); code != 0 {
		return 0, code
	}
	FSE_initDState(&state1, &bitD, dt, tableLog)
	FSE_initDState(&state2, &bitD, dt, tableLog)
	if BIT_reloadDStream(&bitD) == BIT_DStream_overflow {
		return 0, Error_corruption_detected
	}

	// 4 symbols per loop
	for BIT_reloadDStream(&bitD) == BIT_DStream_unfinished && op < olimit {
		dst[op] = FSE_decodeSymbol(&state1, &bitD)
		dst[op+1] = FSE_decodeSymbol(&state2, &bitD)
		dst[op+2] = FSE_decodeSymbol(&state1, &bitD)
		dst[op+3] = FSE_decodeSymbol(&state2, &bitD)
		op += 4
	}

	// tail
	// note : BIT_reloadDStream(&bitD) >= FSE_DStream_partiallyFilled; Ends at exactly BIT_DStream_completed
	for {
		if op > omax-2 {
			return 0, Error_dstSize_tooSmall
		}
		dst[op] = FSE_decodeSymbol(&state1, &bitD)
		op++
		if BIT_reloadDStream(&bitD) == BIT_DStream_overflow {
			dst[op] = FSE_decodeSymbol(&state2, &bitD)
			op++
			break
		}

		if op > omax-2 {
			return 0, Error_dstSize_tooSmall
		}
		dst[op] = FSE_decodeSymbol(&state2, &bitD)
		op++
		if BIT_reloadDStream(&bitD) == BIT_DStream_overflow {
			dst[op] = FSE_decodeSymbol(&state1, &bitD)
			op++
			break
		}
	}
	return op, 0
}

// The size that C gives to the workspace of HUF_readStats, in bytes, and the size
// of that workspace which a table needs: HUF_READ_STATS_WORKSPACE_SIZE and
// FSE_DECOMPRESS_WKSP_SIZE.
const huf_READ_STATS_WORKSPACE_SIZE = 4 * ((1 + 1<<6) + 1 + (2*HUF_TABLELOG_MAX+1<<6+8+3)/4 + (FSE_MAX_SYMBOL_VALUE+1)/2 + 1)

func fse_DECOMPRESS_WKSP_SIZE(maxTableLog, maxSymbolValue uint32) uint32 {
	return 4 * ((1 + 1<<maxTableLog) + 1 + (2*(maxSymbolValue+1)+1<<maxTableLog+8+3)/4 + (FSE_MAX_SYMBOL_VALUE+1)/2 + 1)
}

// FSE_decompress is FSE_decompress_wksp_bmi2 with the workspace of HUF_readStats:
// maxLog must be at most 6. It returns the number of bytes written to dst.
//
// orochi: the workspace is on the stack. Its size in C is a limit for the largest
// symbol, so the check of it is here too.
func FSE_decompress(dst, cSrc []byte, maxLog uint32) (int, ErrorCode) {
	var ncount [FSE_MAX_SYMBOL_VALUE + 1]int16
	var dtable [1 << 6]FSE_decode

	// normal FSE decoding mode
	maxSymbolValue, tableLog, NCountLength, code := FSE_readNCount(ncount[:], FSE_MAX_SYMBOL_VALUE, cSrc)
	if code != 0 {
		return 0, code
	}
	if tableLog > maxLog {
		return 0, Error_tableLog_tooLarge
	}
	cSrc = cSrc[NCountLength:]

	if fse_DECOMPRESS_WKSP_SIZE(tableLog, maxSymbolValue) > huf_READ_STATS_WORKSPACE_SIZE {
		return 0, Error_tableLog_tooLarge
	}

	if code := FSE_buildDTable(dtable[:], ncount[:maxSymbolValue+1], tableLog); code != 0 {
		return 0, code
	}
	return FSE_decompress_usingDTable(dst, cSrc, dtable[:1<<tableLog], tableLog)
}
