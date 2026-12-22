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

import "encoding/binary"

// spreadSymbols is the first part of FSE_buildDTable_internal and of
// ZSTD_buildFSETable_body: it puts the symbol of each of the 1<<tableLog cells of
// a decoding table into symbols, and the first state of each symbol into
// symbolNext. normalizedCounter has the counts of the symbols 0 to
// len(normalizedCounter)-1, as FSE_readNCount returns them.
func spreadSymbols(symbols *[1 << MaxFSELog]uint8, symbolNext []uint16, normalizedCounter []int16, tableLog uint32) {
	tableSize := uint32(1) << (tableLog & 31)
	tableMask := tableSize - 1
	step := FSE_TABLESTEP(tableSize)

	// Init, lay down lowprob symbols
	highThreshold := tableSize - 1
	symbolNext = symbolNext[:len(normalizedCounter)]
	for s, n := range normalizedCounter {
		if n == -1 {
			symbols[highThreshold&(1<<MaxFSELog-1)] = uint8(s)
			highThreshold--
			n = 1
		}
		symbolNext[s] = uint16(n)
	}

	position := uint32(0)
	if highThreshold == tableSize-1 {
		// First lay down the symbols in order, 8 bytes at a time: nearly all symbols
		// of small tables have counts <= 8, so this has few branch misses.
		var spread [1<<MaxFSELog + 8]uint8
		pos, sv := 0, uint64(0)
		for _, n := range normalizedCounter {
			binary.LittleEndian.PutUint64(spread[pos:], sv)
			for i := 8; i < int(n); i += 8 {
				binary.LittleEndian.PutUint64(spread[pos+i:], sv)
			}
			pos += int(n)
			sv += 0x0101010101010101
		}
		// Now spread those positions across the table.
		for s := uint32(0); s < tableSize; s += 2 {
			symbols[position&(1<<MaxFSELog-1)] = spread[s&(1<<MaxFSELog-1)]
			symbols[(position+step)&tableMask&(1<<MaxFSELog-1)] = spread[(s+1)&(1<<MaxFSELog-1)]
			position = (position + 2*step) & tableMask
		}
		return
	}
	for s, n := range normalizedCounter {
		for range n {
			symbols[position&(1<<MaxFSELog-1)] = uint8(s)
			position = (position + step) & tableMask
			for position > highThreshold { // lowprob area
				position = (position + step) & tableMask
			}
		}
	}
}

// fseDTable is the decoding table of FSE_decompress. A cell is the value of the C
// struct FSE_decode_t, read as a little-endian number: newState (16 bits), symbol
// (8), nbBits (8).
type fseDTable [1 << 6]uint32

// FSE_buildDTable fills the first 1<<tableLog cells of dt. It cannot fail, as
// FSE_readNCount has checked the counts.
//
// orochi: the fast mode of C, for tables where each cell reads at least one bit,
// is not translated.
func FSE_buildDTable(dt *fseDTable, normalizedCounter []int16, tableLog uint32) {
	var symbolNext [FSE_MAX_SYMBOL_VALUE + 1]uint16
	var symbols [1 << MaxFSELog]uint8
	spreadSymbols(&symbols, symbolNext[:], normalizedCounter, tableLog)
	tableSize := uint32(1) << (tableLog & 31)
	for u, symbol := range symbols[:tableSize] {
		nextState := uint32(symbolNext[symbol])
		symbolNext[symbol]++
		nbBits := tableLog - highbit32(nextState)
		dt[u&(1<<6-1)] = nextState<<(nbBits&31) - tableSize | uint32(symbol)<<16 | nbBits<<24
	}
}

// FSE_decompress_usingDTable is FSE_decompress_usingDTable_generic.
//
// orochi: the bit stream is in local variables here. A value of n bits is read as
// w>>1>>(63-n), which is 0 for n == 0.
func FSE_decompress_usingDTable(dst, cSrc []byte, dt *fseDTable, tableLog uint32) (int, ErrorCode) {
	op := 0
	omax := len(dst)

	// Init
	var bitD BIT_DStream
	if code := BIT_initDStream(&bitD, cSrc); code != 0 {
		return 0, code
	}
	state1 := uint32(BIT_readBits(&bitD, tableLog))
	BIT_reloadDStream(&bitD)
	state2 := uint32(BIT_readBits(&bitD, tableLog))
	BIT_reloadDStream(&bitD)
	if BIT_reloadDStream(&bitD) == BIT_DStream_overflow {
		return 0, Error_corruption_detected
	}
	bitContainer, bitsConsumed, ptr := bitD.bitContainer, bitD.bitsConsumed, bitD.ptr

	// 4 symbols per loop
	for ptr >= bitContainerSize && op+4 < omax {
		ptr -= int(bitsConsumed >> 3)
		bitsConsumed &= 7
		bitContainer = binary.LittleEndian.Uint64(cSrc[ptr:])
		w := bitContainer << bitsConsumed
		d := (*[4]byte)(dst[op:])

		D0 := dt[state1&(1<<6-1)]
		nb0 := D0 >> 24
		state1 = D0&0xFFFF + uint32(w>>1>>((63-nb0)&63))
		w <<= nb0 & 63
		D1 := dt[state2&(1<<6-1)]
		nb1 := D1 >> 24
		state2 = D1&0xFFFF + uint32(w>>1>>((63-nb1)&63))
		w <<= nb1 & 63
		D2 := dt[state1&(1<<6-1)]
		nb2 := D2 >> 24
		state1 = D2&0xFFFF + uint32(w>>1>>((63-nb2)&63))
		w <<= nb2 & 63
		D3 := dt[state2&(1<<6-1)]
		nb3 := D3 >> 24
		state2 = D3&0xFFFF + uint32(w>>1>>((63-nb3)&63))

		d[0], d[1], d[2], d[3] = byte(D0>>16), byte(D1>>16), byte(D2>>16), byte(D3>>16)
		bitsConsumed += nb0 + nb1 + nb2 + nb3
		op += 4
	}

	// tail
	for {
		if op > omax-2 {
			return 0, Error_dstSize_tooSmall
		}
		if ptr > 0 { // BIT_reloadDStream
			nbBytes := min(int(bitsConsumed>>3), ptr)
			ptr -= nbBytes
			bitsConsumed -= uint32(nbBytes) * 8
			bitContainer = binary.LittleEndian.Uint64(cSrc[ptr:])
		}
		D := dt[state1&(1<<6-1)]
		nb := D >> 24
		dst[op] = byte(D >> 16)
		op++
		bitsConsumed += nb
		if bitsConsumed > 64 { // BIT_DStream_overflow: the state after this symbol has no meaning
			dst[op] = byte(dt[state2&(1<<6-1)] >> 16)
			return op + 1, 0
		}
		// the two states take turns
		state1, state2 = state2, D&0xFFFF+uint32(bitContainer<<((bitsConsumed-nb)&63)>>1>>((63-nb)&63))
	}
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
	var dtable fseDTable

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

	FSE_buildDTable(&dtable, ncount[:maxSymbolValue+1], tableLog)
	return FSE_decompress_usingDTable(dst, cSrc, &dtable, tableLog)
}
