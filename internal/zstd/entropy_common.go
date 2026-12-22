// Go translation of zstd 1.6.0's lib/common/entropy_common.c: common functions of
// New Generation Entropy library (https://github.com/Cyan4973/FiniteStateEntropy).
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

// FSE_readNCount reads the header of an FSE table from headerBuffer:
// normalizedCounter must have room for maxSV+1 counts, where maxSV is the largest
// symbol value allowed. It returns the largest symbol value found, the table
// log, and the size of the header.
//
// orochi: C stores the first two results through the pointers that carry the
// limits. When there is an error, they have no use.
func FSE_readNCount(normalizedCounter []int16, maxSV uint32, headerBuffer []byte) (maxSymbolValue, tableLog uint32, size int, code ErrorCode) {
	hbSize := len(headerBuffer)
	if hbSize < 8 {
		// This function only works when hbSize >= 8
		var buffer [8]byte
		copy(buffer[:], headerBuffer)
		maxSymbolValue, tableLog, size, code = FSE_readNCount(normalizedCounter, maxSV, buffer[:])
		if code != 0 {
			return 0, 0, 0, code
		}
		if size > hbSize {
			return 0, 0, 0, Error_corruption_detected
		}
		return maxSymbolValue, tableLog, size, 0
	}

	// init
	maxSV1 := maxSV + 1
	normalizedCounter = normalizedCounter[:maxSV1]
	clear(normalizedCounter) // all symbols not present in NCount have a frequency of 0
	ip := 0
	iend := hbSize
	charnum := uint32(0)
	previous0 := false
	bitStream := readLE32(headerBuffer, ip)
	nbBits := int(bitStream&0xF) + FSE_MIN_TABLELOG // extract tableLog
	if nbBits > FSE_TABLELOG_ABSOLUTE_MAX {
		return 0, 0, 0, Error_tableLog_tooLarge
	}
	bitStream >>= 4
	bitCount := 4
	tableLog = uint32(nbBits)
	remaining := 1<<nbBits + 1
	threshold := 1 << nbBits
	nbBits++

	for {
		if previous0 {
			// Count the number of repeats. Each time the 2-bit repeat code is 0b11
			// there is another repeat.
			// Avoid UB by setting the high bit to 1.
			repeats := countTrailingZeros32(^bitStream|0x80000000) >> 1
			for repeats >= 12 {
				charnum += 3 * 12
				if ip <= iend-7 {
					ip += 3
				} else {
					bitCount -= 8 * (iend - 7 - ip)
					bitCount &= 31
					ip = iend - 4
				}
				bitStream = readLE32(headerBuffer, ip) >> bitCount
				repeats = countTrailingZeros32(^bitStream|0x80000000) >> 1
			}
			charnum += 3 * repeats
			bitStream >>= 2 * repeats
			bitCount += 2 * int(repeats)

			// Add the final repeat which isn't 0b11.
			charnum += bitStream & 3
			bitCount += 2

			// This is an error, but break and return an error at the end.
			if charnum >= maxSV1 {
				break
			}

			// We don't need to set the normalized count to 0 because we already
			// cleared the whole buffer.

			if ip <= iend-7 || ip+bitCount>>3 <= iend-4 {
				ip += bitCount >> 3
				bitCount &= 7
			} else {
				bitCount -= 8 * (iend - 4 - ip)
				bitCount &= 31
				ip = iend - 4
			}
			bitStream = readLE32(headerBuffer, ip) >> bitCount
		}

		max := 2*threshold - 1 - remaining
		var count int
		if bitStream&uint32(threshold-1) < uint32(max) {
			count = int(bitStream & uint32(threshold-1))
			bitCount += nbBits - 1
		} else {
			count = int(bitStream & uint32(2*threshold-1))
			if count >= threshold {
				count -= max
			}
			bitCount += nbBits
		}

		count-- // extra accuracy
		if count >= 0 {
			remaining -= count
		} else {
			remaining += count
		}
		normalizedCounter[charnum] = int16(count)
		charnum++
		previous0 = count == 0

		if remaining < threshold {
			if remaining <= 1 {
				break
			}
			nbBits = int(highbit32(uint32(remaining))) + 1
			threshold = 1 << (nbBits - 1)
		}
		if charnum >= maxSV1 {
			break
		}

		if ip <= iend-7 || ip+bitCount>>3 <= iend-4 {
			ip += bitCount >> 3
			bitCount &= 7
		} else {
			bitCount -= 8 * (iend - 4 - ip)
			bitCount &= 31
			ip = iend - 4
		}
		bitStream = readLE32(headerBuffer, ip) >> bitCount
	}
	if remaining != 1 {
		return 0, 0, 0, Error_corruption_detected
	}
	// Only possible when there are too many zeros.
	if charnum > maxSV1 {
		return 0, 0, 0, Error_maxSymbolValue_tooSmall
	}
	if bitCount > 32 {
		return 0, 0, 0, Error_corruption_detected
	}
	ip += (bitCount + 7) >> 3
	return charnum - 1, tableLog, ip, 0
}

// HUF_readStats reads a compact Huffman tree, saved by HUF_writeCTable.
// huffWeight is the destination buffer. It returns the number of symbols, the
// table log and the size read from src.
//
// Note : needed by HUF_readCTable and HUF_readDTableX?.
func HUF_readStats(huffWeight []byte, rankStats *[HUF_TABLELOG_MAX + 1]uint32, src []byte) (nbSymbols, tableLog uint32, size int, code ErrorCode) {
	srcSize := len(src)
	hwSize := len(huffWeight)
	if srcSize == 0 {
		return 0, 0, 0, Error_srcSize_wrong
	}
	iSize := int(src[0])
	var oSize int
	if iSize >= 128 { // special header
		oSize = iSize - 127
		iSize = (oSize + 1) / 2
		if iSize+1 > srcSize {
			return 0, 0, 0, Error_srcSize_wrong
		}
		if oSize >= hwSize {
			return 0, 0, 0, Error_corruption_detected
		}
		for n := 0; n < oSize; n += 2 {
			huffWeight[n] = src[1+n/2] >> 4
			huffWeight[n+1] = src[1+n/2] & 15
		}
	} else { // header compressed with FSE (normal case)
		if iSize+1 > srcSize {
			return 0, 0, 0, Error_srcSize_wrong
		}
		// max (hwSize-1) values decoded, as last one is implied
		oSize, code = FSE_decompress(huffWeight[:hwSize-1], src[1:1+iSize], 6)
		if code != 0 {
			return 0, 0, 0, code
		}
	}

	// collect weight stats
	*rankStats = [HUF_TABLELOG_MAX + 1]uint32{}
	weightTotal := uint32(0)
	for _, w := range huffWeight[:oSize] {
		if w > HUF_TABLELOG_MAX {
			return 0, 0, 0, Error_corruption_detected
		}
		rankStats[w]++
		weightTotal += 1 << w >> 1
	}
	if weightTotal == 0 {
		return 0, 0, 0, Error_corruption_detected
	}

	// get last non-null symbol weight (implied, total must be 2^n)
	tableLog = highbit32(weightTotal) + 1
	if tableLog > HUF_TABLELOG_MAX {
		return 0, 0, 0, Error_corruption_detected
	}
	// determine last weight
	rest := uint32(1)<<tableLog - weightTotal
	verif := uint32(1) << highbit32(rest)
	lastWeight := highbit32(rest) + 1
	if verif != rest {
		return 0, 0, 0, Error_corruption_detected // last value must be a clean power of 2
	}
	huffWeight[oSize] = byte(lastWeight)
	rankStats[lastWeight]++

	// check tree construction validity: at least 2 elts of rank 1, must be even
	if rankStats[1] < 2 || rankStats[1]&1 != 0 {
		return 0, 0, 0, Error_corruption_detected
	}

	return uint32(oSize + 1), tableLog, iSize + 1, 0
}
