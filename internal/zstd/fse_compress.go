// Go translation of zstd 1.6.0's lib/compress/fse_compress.c (part of the FSE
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

const (
	fse_ctableStateMask = 1<<MaxFSELog - 1
	fse_ctableSymbolMsk = 63
)

// FSE_buildCTable_wksp builds ct from normalizedCounter, which holds
// maxSymbolValue+1 entries. tableLog is at most MaxFSELog and
// maxSymbolValue is at most MaxSeq.
func FSE_buildCTable_wksp(ct *FSE_CTable, normalizedCounter []int16, maxSymbolValue, tableLog uint32) ErrorCode {
	tableSize := uint32(1) << tableLog
	tableMask := tableSize - 1
	step := FSE_TABLESTEP(tableSize)
	maxSV1 := maxSymbolValue + 1

	if tableLog > MaxFSELog || maxSymbolValue > MaxSeq {
		return Error_tableLog_tooLarge
	}
	normalizedCounter = normalizedCounter[:maxSV1]

	var cumul [MaxSeq + 2]uint16
	var tableSymbol [1 << MaxFSELog]uint8
	highThreshold := tableSize - 1

	// CTable header
	ct.tableLog = uint16(tableLog)
	ct.maxSymbolValue = uint16(maxSymbolValue)

	// For explanations on how to distribute symbol values over the table :
	// https://fastcompression.blogspot.fr/2014/02/fse-distributing-symbol-values.html

	// symbol start positions
	cumul[0] = 0
	for u, n := range normalizedCounter {
		if n == -1 { // Low proba symbol
			cumul[u+1] = cumul[u] + 1
			tableSymbol[highThreshold&fse_ctableStateMask] = uint8(u)
			highThreshold--
		} else {
			cumul[u+1] = cumul[u] + uint16(n)
		}
	}
	cumul[maxSV1] = uint16(tableSize + 1)

	// Spread symbols
	if highThreshold == tableSize-1 {
		// Case for no low prob count symbols. orochi: C lays down 8 bytes at a
		// time in a second table first; the positions are the same.
		position := uint32(0)
		for s, n := range normalizedCounter {
			for i := int16(0); i < n; i++ {
				tableSymbol[position&fse_ctableStateMask] = uint8(s)
				position = (position + step) & tableMask
			}
		}
	} else {
		position := uint32(0)
		for symbol, freq := range normalizedCounter {
			for nbOccurrences := int16(0); nbOccurrences < freq; nbOccurrences++ {
				tableSymbol[position&fse_ctableStateMask] = uint8(symbol)
				position = (position + step) & tableMask
				for position > highThreshold {
					position = (position + step) & tableMask // Low proba area
				}
			}
		}
	}

	// Build table
	for u, s := range tableSymbol[:tableSize] {
		ct.stateTable[cumul[s]&fse_ctableStateMask] = uint16(tableSize + uint32(u)) // sorted by symbol order; gives next state value
		cumul[s]++
	}

	// Build Symbol Transformation Table
	total := uint32(0)
	for s, n := range normalizedCounter {
		tt := &ct.symbolTT[s]
		switch n {
		case 0:
			// filling nonetheless, for compatibility with FSE_getMaxNbBits()
			tt.deltaNbBits = ((tableLog + 1) << 16) - (1 << tableLog)
		case -1, 1:
			tt.deltaNbBits = (tableLog << 16) - (1 << tableLog)
			tt.deltaFindState = int32(total - 1)
			total++
		default:
			maxBitsOut := tableLog - highbit32(uint32(n)-1)
			minStatePlus := uint32(n) << maxBitsOut
			tt.deltaNbBits = (maxBitsOut << 16) - minStatePlus
			tt.deltaFindState = int32(total - uint32(n))
			total += uint32(n)
		}
	}
	return 0
}

// FSE NCount encoding

// FSE_NCountWriteBound returns the maximum possible size of an NCount header.
func FSE_NCountWriteBound(maxSymbolValue, tableLog uint32) int {
	if maxSymbolValue == 0 {
		return FSE_NCOUNTBOUND // maxSymbolValue==0 ? use default
	}
	return int(((maxSymbolValue+1)*tableLog+
		4+ // bitCount initialized at 4
		2)/8 + // first two symbols may use one additional bit each
		1 + // round up to whole nb bytes
		2) // additional two bytes for bitstream flush
}

func FSE_writeNCount_generic(header []byte, normalizedCounter []int16, maxSymbolValue, tableLog uint32) (int, ErrorCode) {
	out := 0
	oend := len(header)
	tableSize := int32(1) << tableLog
	alphabetSize := maxSymbolValue + 1
	previousIs0 := false
	symbol := uint32(0)

	// Table Size
	bitStream := tableLog - FSE_MIN_TABLELOG
	bitCount := int32(4)

	// Init
	remaining := tableSize + 1 // +1 for extra accuracy
	threshold := tableSize
	nbBits := int32(tableLog) + 1

	for symbol < alphabetSize && remaining > 1 { // stops at 1
		if previousIs0 {
			start := symbol
			for symbol < alphabetSize && normalizedCounter[symbol] == 0 {
				symbol++
			}
			if symbol == alphabetSize {
				break // incorrect distribution
			}
			for symbol >= start+24 {
				start += 24
				bitStream += 0xFFFF << uint32(bitCount)
				if out > oend-2 {
					return 0, Error_dstSize_tooSmall // Buffer overflow
				}
				binary.LittleEndian.PutUint16(header[out:], uint16(bitStream))
				out += 2
				bitStream >>= 16
			}
			for symbol >= start+3 {
				start += 3
				bitStream += 3 << uint32(bitCount)
				bitCount += 2
			}
			bitStream += (symbol - start) << uint32(bitCount)
			bitCount += 2
			if bitCount > 16 {
				if out > oend-2 {
					return 0, Error_dstSize_tooSmall // Buffer overflow
				}
				binary.LittleEndian.PutUint16(header[out:], uint16(bitStream))
				out += 2
				bitStream >>= 16
				bitCount -= 16
			}
		}
		{
			count := int32(normalizedCounter[symbol])
			symbol++
			max := (2*threshold - 1) - remaining
			if count < 0 {
				remaining += count
			} else {
				remaining -= count
			}
			count++ // +1 for extra accuracy
			if count >= threshold {
				count += max // [0..max[ [max..threshold[ (...) [threshold+max 2*threshold[
			}
			bitStream += uint32(count) << uint32(bitCount)
			bitCount += nbBits
			if count < max {
				bitCount--
			}
			previousIs0 = count == 1
			if remaining < 1 {
				return 0, Error_GENERIC
			}
			for remaining < threshold {
				nbBits--
				threshold >>= 1
			}
		}
		if bitCount > 16 {
			if out > oend-2 {
				return 0, Error_dstSize_tooSmall // Buffer overflow
			}
			binary.LittleEndian.PutUint16(header[out:], uint16(bitStream))
			out += 2
			bitStream >>= 16
			bitCount -= 16
		}
	}

	if remaining != 1 {
		return 0, Error_GENERIC // incorrect normalized distribution
	}

	// flush remaining bitStream
	if out > oend-2 {
		return 0, Error_dstSize_tooSmall // Buffer overflow
	}
	binary.LittleEndian.PutUint16(header[out:], uint16(bitStream))
	out += int(bitCount+7) / 8
	return out, 0
}

// FSE_writeNCount writes normalizedCounter in compact form into buffer.
// orochi: C skips the checks of the buffer when it is at least as long as
// FSE_NCountWriteBound; here they are always made.
func FSE_writeNCount(buffer []byte, normalizedCounter []int16, maxSymbolValue, tableLog uint32) (int, ErrorCode) {
	if tableLog > FSE_MAX_TABLELOG {
		return 0, Error_tableLog_tooLarge // Unsupported
	}
	if tableLog < FSE_MIN_TABLELOG {
		return 0, Error_GENERIC // Unsupported
	}
	return FSE_writeNCount_generic(buffer, normalizedCounter, maxSymbolValue, tableLog)
}

// FSE Compression Code

// FSE_minTableLog provides the minimum logSize to safely represent a
// distribution.
func FSE_minTableLog(srcSize int, maxSymbolValue uint32) uint32 {
	minBitsSrc := highbit32(uint32(srcSize)) + 1
	minBitsSymbols := highbit32(maxSymbolValue) + 2
	return min(minBitsSrc, minBitsSymbols)
}

func FSE_optimalTableLog_internal(maxTableLog uint32, srcSize int, maxSymbolValue, minus uint32) uint32 {
	maxBitsSrc := highbit32(uint32(srcSize-1)) - minus
	tableLog := maxTableLog
	minBits := FSE_minTableLog(srcSize, maxSymbolValue)
	if tableLog == 0 {
		tableLog = FSE_DEFAULT_TABLELOG
	}
	if maxBitsSrc < tableLog {
		tableLog = maxBitsSrc // Accuracy can be reduced
	}
	if minBits > tableLog {
		tableLog = minBits // Need a minimum to safely represent all symbol values
	}
	if tableLog < FSE_MIN_TABLELOG {
		tableLog = FSE_MIN_TABLELOG
	}
	if tableLog > FSE_MAX_TABLELOG {
		tableLog = FSE_MAX_TABLELOG
	}
	return tableLog
}

func FSE_optimalTableLog(maxTableLog uint32, srcSize int, maxSymbolValue uint32) uint32 {
	return FSE_optimalTableLog_internal(maxTableLog, srcSize, maxSymbolValue, 2)
}

// FSE_normalizeM2 is a secondary normalization method, to be used when the
// primary method fails.
func FSE_normalizeM2(norm []int16, tableLog uint32, count []uint32, total uint64, maxSymbolValue uint32, lowProbCount int16) ErrorCode {
	const NOT_YET_ASSIGNED = -2
	distributed := uint32(0)

	// Init
	lowThreshold := uint32(total >> tableLog)
	lowOne := uint32((total * 3) >> (tableLog + 1))

	for s := uint32(0); s <= maxSymbolValue; s++ {
		if count[s] == 0 {
			norm[s] = 0
			continue
		}
		if count[s] <= lowThreshold {
			norm[s] = lowProbCount
			distributed++
			total -= uint64(count[s])
			continue
		}
		if count[s] <= lowOne {
			norm[s] = 1
			distributed++
			total -= uint64(count[s])
			continue
		}
		norm[s] = NOT_YET_ASSIGNED
	}
	toDistribute := uint32(1)<<tableLog - distributed

	if toDistribute == 0 {
		return 0
	}

	if total/uint64(toDistribute) > uint64(lowOne) {
		// risk of rounding to zero
		lowOne = uint32((total * 3) / uint64(toDistribute*2))
		for s := uint32(0); s <= maxSymbolValue; s++ {
			if norm[s] == NOT_YET_ASSIGNED && count[s] <= lowOne {
				norm[s] = 1
				distributed++
				total -= uint64(count[s])
			}
		}
		toDistribute = uint32(1)<<tableLog - distributed
	}

	if distributed == maxSymbolValue+1 {
		// all values are pretty poor;
		// probably incompressible data (should have already been detected);
		// find max, then give all remaining points to max
		maxV, maxC := uint32(0), uint32(0)
		for s := uint32(0); s <= maxSymbolValue; s++ {
			if count[s] > maxC {
				maxV = s
				maxC = count[s]
			}
		}
		norm[maxV] += int16(toDistribute)
		return 0
	}

	if total == 0 {
		// all of the symbols were low enough for the lowOne or lowThreshold
		for s := uint32(0); toDistribute > 0; s = (s + 1) % (maxSymbolValue + 1) {
			if norm[s] > 0 {
				toDistribute--
				norm[s]++
			}
		}
		return 0
	}

	vStepLog := uint64(62 - tableLog)
	mid := uint64(1)<<(vStepLog-1) - 1
	rStep := ((uint64(1)<<vStepLog)*uint64(toDistribute) + mid) / uint64(uint32(total)) // scale on remaining
	tmpTotal := mid
	for s := uint32(0); s <= maxSymbolValue; s++ {
		if norm[s] == NOT_YET_ASSIGNED {
			end := tmpTotal + uint64(count[s])*rStep
			sStart := uint32(tmpTotal >> vStepLog)
			sEnd := uint32(end >> vStepLog)
			weight := sEnd - sStart
			if weight < 1 {
				return Error_GENERIC
			}
			norm[s] = int16(weight)
			tmpTotal = end
		}
	}
	return 0
}

var fse_rtbTable = [8]uint32{0, 473195, 504333, 520860, 550000, 700000, 750000, 830000}

// FSE_normalizeCount normalizes counts so that sum(count) == 1<<tableLog. It
// returns the table log.
func FSE_normalizeCount(normalizedCounter []int16, tableLog uint32, count []uint32, total int, maxSymbolValue uint32, useLowProbCount bool) (uint32, ErrorCode) {
	// Sanity checks
	if tableLog == 0 {
		tableLog = FSE_DEFAULT_TABLELOG
	}
	if tableLog < FSE_MIN_TABLELOG {
		return 0, Error_GENERIC // Unsupported size
	}
	if tableLog > FSE_MAX_TABLELOG {
		return 0, Error_tableLog_tooLarge // Unsupported size
	}
	if tableLog < FSE_minTableLog(total, maxSymbolValue) {
		return 0, Error_GENERIC // Too small tableLog, compression potentially impossible
	}

	lowProbCount := int16(1)
	if useLowProbCount {
		lowProbCount = -1
	}
	scale := uint64(62 - tableLog)
	step := uint64(1) << 62 / uint64(uint32(total)) // <== here, one division !
	vStep := uint64(1) << (scale - 20)
	stillToDistribute := int32(1) << tableLog
	largest := uint32(0)
	largestP := int16(0)
	lowThreshold := uint32(uint64(total) >> tableLog)

	for s := uint32(0); s <= maxSymbolValue; s++ {
		c := count[s]
		if int(c) == total {
			return 0, 0 // rle special case
		}
		if c == 0 {
			normalizedCounter[s] = 0
			continue
		}
		if c <= lowThreshold {
			normalizedCounter[s] = lowProbCount
			stillToDistribute--
		} else {
			proba := int16((uint64(c) * step) >> scale)
			if proba < 8 {
				restToBeat := vStep * uint64(fse_rtbTable[proba])
				if uint64(c)*step-uint64(proba)<<scale > restToBeat {
					proba++
				}
			}
			if proba > largestP {
				largestP = proba
				largest = s
			}
			normalizedCounter[s] = proba
			stillToDistribute -= int32(proba)
		}
	}
	if -stillToDistribute >= int32(normalizedCounter[largest]>>1) {
		// corner case, need another normalization method
		if err := FSE_normalizeM2(normalizedCounter, tableLog, count, uint64(total), maxSymbolValue, lowProbCount); err != 0 {
			return 0, err
		}
	} else {
		normalizedCounter[largest] += int16(stillToDistribute)
	}
	return tableLog, 0
}

// FSE_buildCTable_rle builds a fake FSE_CTable, for rle input (always same
// symbol).
func FSE_buildCTable_rle(ct *FSE_CTable, symbolValue uint8) {
	// header
	ct.tableLog = 0
	ct.maxSymbolValue = uint16(symbolValue)

	// Build table
	ct.stateTable[0] = 0
	ct.stateTable[1] = 0 // just in case

	// Build Symbol Transformation Table
	ct.symbolTT[symbolValue&fse_ctableSymbolMsk] = FSE_symbolCompressionTransform{}
}

// FSE_compress_usingCTable compresses src into dst, and returns the size of
// the result, or 0 if it does not fit. orochi: C has a second version for a dst
// that is long enough, which does not check for overflow of the buffer; its
// result is the same.
func FSE_compress_usingCTable(dst, src []byte, ct *FSE_CTable) int {
	var bitC BIT_CStream
	var CState1, CState2 FSE_CState

	// init
	if len(src) <= 2 {
		return 0
	}
	if err := BIT_initCStream(&bitC, dst); err != 0 {
		return 0 // not enough space available to write a bitstream
	}

	ip := len(src)
	if ip&1 != 0 {
		FSE_initCState2(&CState1, ct, uint32(src[ip-1]))
		FSE_initCState2(&CState2, ct, uint32(src[ip-2]))
		FSE_encodeSymbol(&bitC, &CState1, uint32(src[ip-3]))
		ip -= 3
		BIT_flushBits(&bitC)
	} else {
		FSE_initCState2(&CState2, ct, uint32(src[ip-1]))
		FSE_initCState2(&CState1, ct, uint32(src[ip-2]))
		ip -= 2
	}

	// join to mod 4
	if (len(src)-2)&2 != 0 { // test bit 2
		FSE_encodeSymbol(&bitC, &CState2, uint32(src[ip-1]))
		FSE_encodeSymbol(&bitC, &CState1, uint32(src[ip-2]))
		ip -= 2
		BIT_flushBits(&bitC)
	}

	// 4 encoding per loop
	for ip > 0 {
		FSE_encodeSymbol(&bitC, &CState2, uint32(src[ip-1]))
		FSE_encodeSymbol(&bitC, &CState1, uint32(src[ip-2]))
		FSE_encodeSymbol(&bitC, &CState2, uint32(src[ip-3]))
		FSE_encodeSymbol(&bitC, &CState1, uint32(src[ip-4]))
		ip -= 4
		BIT_flushBits(&bitC)
	}

	FSE_flushCState(&bitC, &CState2)
	FSE_flushCState(&bitC, &CState1)
	return BIT_closeCStream(&bitC)
}
