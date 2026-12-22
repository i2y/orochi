// Go translation of zstd 1.6.0's lib/compress/huf_compress.c (part of the FSE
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

// nodeElt is nodeElt.
type nodeElt struct {
	count  uint32
	parent uint16
	byte   uint8
	nbBits uint8
}

// HUF_CTable is a table of HUF_CElt with its header, HUF_CTableHeader. The bits
// [0, 8) of an element are the number of bits, and the value is in the upper
// bits.
type HUF_CTable struct {
	ct             [HUF_SYMBOLVALUE_MAX + 1]HUF_CElt
	tableLog       uint32
	maxSymbolValue uint32
}

// HUF_compressWeights is the same as FSE_compress, but dedicated to huff0's
// weights compression. All elements within weightTable are supposed to be <=
// HUF_TABLELOG_MAX.
func HUF_compressWeights(dst, weightTable []byte, ctable *FSE_CTable) (int, ErrorCode) {
	const MAX_FSE_TABLELOG_FOR_HUFF_HEADER = 6
	var count [HUF_TABLELOG_MAX + 1]uint32
	var norm [HUF_TABLELOG_MAX + 1]int16

	// init conditions
	wtSize := len(weightTable)
	if wtSize <= 1 {
		return 0, 0 // Not compressible
	}

	// Scan input and build symbol stats
	maxCount, maxSymbolValue := HIST_count_simple(count[:], weightTable) // never fails
	if int(maxCount) == wtSize {
		return 1, 0 // only a single symbol in src : rle
	}
	if maxCount == 1 {
		return 0, 0 // each symbol present maximum once => not compressible
	}

	tableLog := FSE_optimalTableLog(MAX_FSE_TABLELOG_FOR_HUFF_HEADER, wtSize, maxSymbolValue)
	if _, err := FSE_normalizeCount(norm[:], tableLog, count[:], wtSize, maxSymbolValue, false); err != 0 {
		return 0, err
	}

	// Write table description header
	hSize, err := FSE_writeNCount(dst, norm[:], maxSymbolValue, tableLog)
	if err != 0 {
		return 0, err
	}

	// Compress
	if err := FSE_buildCTable_wksp(ctable, norm[:], maxSymbolValue, tableLog); err != 0 {
		return 0, err
	}
	cSize := FSE_compress_usingCTable(dst[hSize:], weightTable, ctable)
	if cSize == 0 {
		return 0, 0 // not enough space for compressed data
	}
	return hSize + cSize, 0
}

func HUF_getNbBits(elt HUF_CElt) uint32 { return uint32(elt & 0xFF) }

// HUF_setValue adds a value to an element that has its number of bits.
func HUF_setValue(elt *HUF_CElt, value uint32) {
	if nbBits := HUF_getNbBits(*elt); nbBits > 0 {
		*elt |= HUF_CElt(value) << (64 - nbBits)
	}
}

// HUF_writeCTable_wksp saves CTable into dst.
func HUF_writeCTable_wksp(dst []byte, CTable *HUF_CTable, maxSymbolValue, huffLog uint32, wksp *FSE_CTable) (int, ErrorCode) {
	var bitsToWeight [HUF_TABLELOG_MAX + 1]uint8 // precomputed conversion table
	var huffWeight [HUF_SYMBOLVALUE_MAX + 1]uint8

	// check conditions
	if maxSymbolValue > HUF_SYMBOLVALUE_MAX {
		return 0, Error_maxSymbolValue_tooLarge
	}

	// convert to weight
	bitsToWeight[0] = 0
	for n := uint32(1); n < huffLog+1; n++ {
		bitsToWeight[n] = uint8(huffLog + 1 - n)
	}
	for n, elt := range CTable.ct[:maxSymbolValue] {
		huffWeight[n] = bitsToWeight[HUF_getNbBits(elt)]
	}

	// attempt weights compression by FSE
	if len(dst) < 1 {
		return 0, Error_dstSize_tooSmall
	}
	hSize, err := HUF_compressWeights(dst[1:], huffWeight[:maxSymbolValue], wksp)
	if err != 0 {
		return 0, err
	}
	if hSize > 1 && hSize < int(maxSymbolValue/2) { // FSE compressed
		dst[0] = byte(hSize)
		return hSize + 1, 0
	}

	// write raw values as 4-bits (max : 15)
	if maxSymbolValue > 256-128 {
		return 0, Error_GENERIC // should not happen : likely means source cannot be compressed
	}
	if int((maxSymbolValue+1)/2)+1 > len(dst) {
		return 0, Error_dstSize_tooSmall // not enough space within dst buffer
	}
	dst[0] = byte(128 /*special case*/ + (maxSymbolValue - 1))
	huffWeight[maxSymbolValue] = 0
	for n := uint32(0); n < maxSymbolValue; n += 2 {
		dst[n/2+1] = huffWeight[n]<<4 + huffWeight[n+1]
	}
	return int((maxSymbolValue+1)/2) + 1, 0
}

// HUF_readCTable loads a CTable saved with HUF_writeCTable. It returns the
// number of bytes read, the greatest symbol value of the table, and whether a
// symbol has the weight 0.
func HUF_readCTable(CTable *HUF_CTable, maxSymbolValueLimit uint32, src []byte) (readSize int, maxSymbolValue uint32, hasZeroWeights bool, err ErrorCode) {
	var huffWeight [HUF_SYMBOLVALUE_MAX + 1]uint8
	var rankVal [HUF_TABLELOG_MAX + 1]uint32
	ct := &CTable.ct

	// get symbol weights
	nbSymbols, tableLog, readSize, err := HUF_readStats(huffWeight[:], &rankVal, src)
	if err != 0 {
		return 0, 0, false, err
	}
	hasZeroWeights = rankVal[0] > 0

	// check result
	if tableLog > HUF_TABLELOG_MAX {
		return 0, 0, false, Error_tableLog_tooLarge
	}
	if nbSymbols > maxSymbolValueLimit+1 {
		return 0, 0, false, Error_maxSymbolValue_tooSmall
	}

	maxSymbolValue = nbSymbols - 1
	CTable.tableLog = tableLog
	CTable.maxSymbolValue = maxSymbolValue

	// fill nbBits
	for n, w := range huffWeight[:nbSymbols] {
		if w != 0 {
			ct[n] = HUF_CElt(uint8(tableLog + 1 - uint32(w)))
		} else {
			ct[n] = 0
		}
	}

	// fill val
	var nbPerRank [HUF_TABLELOG_MAX + 2]uint16 // support w=0=>n=tableLog+1
	var valPerRank [HUF_TABLELOG_MAX + 2]uint16
	for _, elt := range ct[:nbSymbols] {
		nbPerRank[HUF_getNbBits(elt)]++
	}
	// determine stating value per rank
	valPerRank[tableLog+1] = 0 // for w==0
	minVal := uint16(0)
	for n := tableLog; n > 0; n-- { // start at n=tablelog <-> w=1
		valPerRank[n] = minVal // get starting value within each rank
		minVal += nbPerRank[n]
		minVal >>= 1
	}
	// assign value within rank, symbol order
	for n := range ct[:nbSymbols] {
		r := HUF_getNbBits(ct[n])
		HUF_setValue(&ct[n], uint32(valPerRank[r]))
		valPerRank[r]++
	}
	return readSize, maxSymbolValue, hasZeroWeights, 0
}

// HUF_getNbBitsFromCTable reads nbBits from the table for symbolValue.
func HUF_getNbBitsFromCTable(CTable *HUF_CTable, symbolValue uint32) uint32 {
	if symbolValue > CTable.maxSymbolValue {
		return 0
	}
	return HUF_getNbBits(CTable.ct[symbolValue])
}

// HUF_setMaxHeight tries to enforce targetNbBits on the Huffman tree described
// in huffNode, which is sorted from the most frequent to the rarest symbol.
//
// It attempts to convert all nodes with nbBits > targetNbBits to employ
// targetNbBits instead. Then it adjusts the tree so that it remains a valid
// canonical Huffman tree. It returns the maximum number of bits of the Huffman
// tree after adjustment.
func HUF_setMaxHeight(huffNode []nodeElt, lastNonNull, targetNbBits uint32) uint32 {
	largestBits := uint32(huffNode[lastNonNull].nbBits)
	// early exit : no elt > targetNbBits, so the tree is already valid.
	if largestBits <= targetNbBits {
		return largestBits
	}

	// there are several too large elements (at least >= 2)
	totalCost := int32(0)
	baseCost := uint32(1) << (largestBits - targetNbBits)
	n := int(lastNonNull)

	// Adjust any ranks > targetNbBits to targetNbBits.
	// Compute totalCost, which is how far the sum of the ranks is
	// we are over 2^largestBits after adjust the offending ranks.
	for n >= 0 && uint32(huffNode[n].nbBits) > targetNbBits {
		totalCost += int32(baseCost - 1<<(largestBits-uint32(huffNode[n].nbBits)))
		huffNode[n].nbBits = uint8(targetNbBits)
		n--
	}
	// n stops at huffNode[n].nbBits <= targetNbBits
	// n end at index of smallest symbol using < targetNbBits
	// orochi: huffNode[-1] exists in C, and its nbBits is 0.
	for n >= 0 && uint32(huffNode[n].nbBits) == targetNbBits {
		n--
	}

	// renorm totalCost from 2^largestBits to 2^targetNbBits
	// note : totalCost is necessarily a multiple of baseCost
	totalCost >>= largestBits - targetNbBits

	// repay normalized cost
	const noSymbol = 0xF0F0F0F0
	var rankLast [HUF_TABLELOG_MAX + 2]uint32

	// Get pos of last (smallest = lowest cum. count) symbol per rank
	for i := range rankLast {
		rankLast[i] = noSymbol
	}
	currentNbBits := targetNbBits
	for pos := n; pos >= 0; pos-- {
		if uint32(huffNode[pos].nbBits) >= currentNbBits {
			continue
		}
		currentNbBits = uint32(huffNode[pos].nbBits) // < targetNbBits
		rankLast[targetNbBits-currentNbBits] = uint32(pos)
	}

	for totalCost > 0 {
		// Try to reduce the next power of 2 above totalCost because we
		// gain back half the rank.
		nBitsToDecrease := highbit32(uint32(totalCost)) + 1
		for ; nBitsToDecrease > 1; nBitsToDecrease-- {
			highPos := rankLast[nBitsToDecrease]
			lowPos := rankLast[nBitsToDecrease-1]
			if highPos == noSymbol {
				continue
			}
			// Decrease highPos if no symbols of lowPos or if it is
			// not cheaper to remove 2 lowPos than highPos.
			if lowPos == noSymbol {
				break
			}
			highTotal := huffNode[highPos].count
			lowTotal := 2 * huffNode[lowPos].count
			if highTotal <= lowTotal {
				break
			}
		}
		// only triggered when no more rank 1 symbol left => find closest one (note : there is necessarily at least one !)
		for nBitsToDecrease <= HUF_TABLELOG_MAX && rankLast[nBitsToDecrease] == noSymbol {
			nBitsToDecrease++
		}
		// Increase the number of bits to gain back half the rank cost.
		totalCost -= 1 << (nBitsToDecrease - 1)
		huffNode[rankLast[nBitsToDecrease]].nbBits++

		// Fix up the new rank.
		// If the new rank was empty, this symbol is now its smallest.
		// Otherwise, this symbol will be the largest in the new rank so no adjustment.
		if rankLast[nBitsToDecrease-1] == noSymbol {
			rankLast[nBitsToDecrease-1] = rankLast[nBitsToDecrease]
		}
		// Fix up the old rank.
		// If the symbol was at position 0, meaning it was the highest weight symbol in the tree,
		// it must be the only symbol in its rank, so the old rank now has no symbols.
		// Otherwise, since the Huffman nodes are sorted by count, the previous position is now
		// the smallest node in the rank. If the previous position belongs to a different rank,
		// then the rank is now empty.
		if rankLast[nBitsToDecrease] == 0 { // special case, reached largest symbol
			rankLast[nBitsToDecrease] = noSymbol
		} else {
			rankLast[nBitsToDecrease]--
			if uint32(huffNode[rankLast[nBitsToDecrease]].nbBits) != targetNbBits-nBitsToDecrease {
				rankLast[nBitsToDecrease] = noSymbol // this rank is now empty
			}
		}
	}

	// If we've removed too much weight, then we have to add it back.
	// To avoid overshooting again, we only adjust the smallest rank.
	// We take the largest nodes from the lowest rank 0 and move them
	// to rank 1.
	for totalCost < 0 { // Sometimes, cost correction overshoot
		// special case : no rank 1 symbol (using targetNbBits-1);
		// let's create one from largest rank 0 (using targetNbBits).
		if rankLast[1] == noSymbol {
			for n >= 0 && uint32(huffNode[n].nbBits) == targetNbBits {
				n--
			}
			huffNode[n+1].nbBits--
			rankLast[1] = uint32(n + 1)
			totalCost++
			continue
		}
		huffNode[rankLast[1]+1].nbBits--
		rankLast[1]++
		totalCost++
	}

	return targetNbBits
}

type rankPos struct {
	base uint16
	curr uint16
}

// Number of buckets available for HUF_sort
const RANK_POSITION_TABLE_SIZE = 192

// HUF_buildCTable_wksp_tables is HUF_buildCTable_wksp_tables.
type HUF_buildCTable_wksp_tables struct {
	huffNodeTbl  [2 * (HUF_SYMBOLVALUE_MAX + 1)]nodeElt
	rankPosition [RANK_POSITION_TABLE_SIZE]rankPos
}

// RANK_POSITION_DISTINCT_COUNT_CUTOFF is the cutoff point in HUF_sort buckets
// for which we use log2 bucketing.
// Strategy is to use as many buckets as possible for representing distinct
// counts while using the remainder to represent all "large" counts.
//
// To satisfy this requirement for 192 buckets, we can do the following:
// Let buckets 0-166 represent distinct counts of [0, 166]
// Let buckets 166 to 192 represent all remaining counts up to RANK_POSITION_MAX_COUNT_LOG using log2 bucketing.
const (
	RANK_POSITION_MAX_COUNT_LOG         = 32
	RANK_POSITION_LOG_BUCKETS_BEGIN     = (RANK_POSITION_TABLE_SIZE - 1) - RANK_POSITION_MAX_COUNT_LOG - 1 // == 158
	RANK_POSITION_DISTINCT_COUNT_CUTOFF = RANK_POSITION_LOG_BUCKETS_BEGIN + 7                              // == 165: + highbit32(RANK_POSITION_LOG_BUCKETS_BEGIN)
)

// HUF_getIndex returns the appropriate bucket index for a given count. See the
// definition of RANK_POSITION_DISTINCT_COUNT_CUTOFF for explanation of
// bucketing strategy.
func HUF_getIndex(count uint32) uint32 {
	if count < RANK_POSITION_DISTINCT_COUNT_CUTOFF {
		return count
	}
	return highbit32(count) + RANK_POSITION_LOG_BUCKETS_BEGIN
}

// HUF_insertionSort sorts by descending order.
func HUF_insertionSort(huffNode []nodeElt) {
	for i := 1; i < len(huffNode); i++ {
		key := huffNode[i]
		j := i - 1
		for j >= 0 && huffNode[j].count < key.count {
			huffNode[j+1] = huffNode[j]
			j--
		}
		huffNode[j+1] = key
	}
}

// HUF_quickSortPartition is the pivot helper function for quicksort.
func HUF_quickSortPartition(arr []nodeElt, low, high int) int {
	// Simply select rightmost element as pivot. "Better" selectors like
	// median-of-three don't experimentally appear to have any benefit.
	pivot := arr[high].count
	i := low - 1
	for j := low; j < high; j++ {
		if arr[j].count > pivot {
			i++
			arr[i], arr[j] = arr[j], arr[i]
		}
	}
	arr[i+1], arr[high] = arr[high], arr[i+1]
	return i + 1
}

// HUF_simpleQuickSort is a classic quicksort by descending with partially
// iterative calls to reduce worst case callstack size.
func HUF_simpleQuickSort(arr []nodeElt, low, high int) {
	const kInsertionSortThreshold = 8
	if high-low < kInsertionSortThreshold {
		if low <= high {
			HUF_insertionSort(arr[low : high+1])
		}
		return
	}
	for low < high {
		idx := HUF_quickSortPartition(arr, low, high)
		if idx-low < high-idx {
			HUF_simpleQuickSort(arr, low, idx-1)
			low = idx + 1
		} else {
			HUF_simpleQuickSort(arr, idx+1, high)
			high = idx - 1
		}
	}
}

// HUF_sort sorts the symbols [0, maxSymbolValue] by count[symbol] in decreasing
// order. This is a typical bucket sorting strategy that uses either quicksort
// or insertion sort to sort each bucket. Only the members count and byte of
// huffNode are filled.
func HUF_sort(huffNode []nodeElt, count []uint32, maxSymbolValue uint32, rankPosition *[RANK_POSITION_TABLE_SIZE]rankPos) {
	count = count[:maxSymbolValue+1]

	// Compute base and set curr to base.
	// For symbol s let lowerRank = HUF_getIndex(count[n]) and rank = lowerRank + 1.
	// See HUF_getIndex to see bucketing strategy.
	// We attribute each symbol to lowerRank's base value, because we want to know where
	// each rank begins in the output, so for rank R we want to count ranks R+1 and above.
	*rankPosition = [RANK_POSITION_TABLE_SIZE]rankPos{}
	for _, c := range count {
		rankPosition[HUF_getIndex(c)].base++
	}

	// Set up the rankPosition table
	for n := RANK_POSITION_TABLE_SIZE - 1; n > 0; n-- {
		rankPosition[n-1].base += rankPosition[n].base
		rankPosition[n-1].curr = rankPosition[n-1].base
	}

	// Insert each symbol into their appropriate bucket, setting up rankPosition table.
	for n, c := range count {
		r := HUF_getIndex(c) + 1
		pos := rankPosition[r].curr
		rankPosition[r].curr++
		huffNode[pos].count = c
		huffNode[pos].byte = uint8(n)
	}

	// Sort each bucket.
	for n := RANK_POSITION_DISTINCT_COUNT_CUTOFF; n < RANK_POSITION_TABLE_SIZE-1; n++ {
		bucketStartIdx := int(rankPosition[n].base)
		bucketSize := int(rankPosition[n].curr) - bucketStartIdx
		if bucketSize > 1 {
			HUF_simpleQuickSort(huffNode[bucketStartIdx:], 0, bucketSize-1)
		}
	}
}

const STARTNODE = HUF_SYMBOLVALUE_MAX + 1

// HUF_buildTree takes the huffNode array sorted by HUF_sort and builds an
// unlimited-depth Huffman tree in this array. huffNode0[1:] is C's huffNode. It
// returns the smallest node in the Huffman tree (by count).
func HUF_buildTree(huffNode0 []nodeElt, maxSymbolValue uint32) int {
	huffNode := huffNode0[1:]
	// init for parents
	nonNullRank := int(maxSymbolValue)
	for huffNode[nonNullRank].count == 0 {
		nonNullRank--
	}
	nodeNb := STARTNODE
	lowS := nonNullRank
	nodeRoot := nodeNb + lowS - 1
	lowN := nodeNb
	huffNode[nodeNb].count = huffNode[lowS].count + huffNode[lowS-1].count
	huffNode[lowS].parent = uint16(nodeNb)
	huffNode[lowS-1].parent = uint16(nodeNb)
	nodeNb++
	lowS -= 2
	for n := nodeNb; n <= nodeRoot; n++ {
		huffNode[n].count = 1 << 30
	}
	huffNode0[0].count = 1 << 31 // fake entry, strong barrier

	// create parents
	for nodeNb <= nodeRoot {
		var n1, n2 int
		if huffNode0[lowS+1].count < huffNode[lowN].count {
			n1 = lowS
			lowS--
		} else {
			n1 = lowN
			lowN++
		}
		if huffNode0[lowS+1].count < huffNode[lowN].count {
			n2 = lowS
			lowS--
		} else {
			n2 = lowN
			lowN++
		}
		huffNode[nodeNb].count = huffNode[n1].count + huffNode[n2].count
		huffNode[n1].parent = uint16(nodeNb)
		huffNode[n2].parent = uint16(nodeNb)
		nodeNb++
	}

	// distribute weights (unlimited tree height)
	huffNode[nodeRoot].nbBits = 0
	for n := nodeRoot - 1; n >= STARTNODE; n-- {
		huffNode[n].nbBits = huffNode[huffNode[n].parent].nbBits + 1
	}
	for n := 0; n <= nonNullRank; n++ {
		huffNode[n].nbBits = huffNode[huffNode[n].parent].nbBits + 1
	}
	return nonNullRank
}

// HUF_buildCTableFromTree builds the CTable given the Huffman tree in
// huffNode. nonNullRank is the last and smallest node in the Huffman tree, and
// maxNbBits is the exact maximum number of bits used in the Huffman tree.
func HUF_buildCTableFromTree(CTable *HUF_CTable, huffNode []nodeElt, nonNullRank int, maxSymbolValue, maxNbBits uint32) {
	ct := &CTable.ct
	// fill result into ctable (val, nbBits)
	var nbPerRank, valPerRank [HUF_TABLELOG_MAX + 1]uint16
	alphabetSize := int(maxSymbolValue + 1)
	for n := range huffNode[:nonNullRank+1] {
		nbPerRank[huffNode[n].nbBits]++
	}
	// determine starting value per rank
	minVal := uint16(0)
	for n := int(maxNbBits); n > 0; n-- {
		valPerRank[n] = minVal // get starting value within each rank
		minVal += nbPerRank[n]
		minVal >>= 1
	}
	for n := range huffNode[:alphabetSize] {
		ct[huffNode[n].byte] = HUF_CElt(huffNode[n].nbBits) // push nbBits per symbol, symbol order
	}
	for n := range ct[:alphabetSize] {
		r := HUF_getNbBits(ct[n])
		HUF_setValue(&ct[n], uint32(valPerRank[r])) // assign value within rank, symbol order
		valPerRank[r]++
	}
	CTable.tableLog = maxNbBits
	CTable.maxSymbolValue = maxSymbolValue
}

// HUF_buildCTable_wksp builds a table from the histogram of the source, and
// returns the maximum number of bits of a symbol.
func HUF_buildCTable_wksp(CTable *HUF_CTable, count []uint32, maxSymbolValue, maxNbBits uint32, wksp *HUF_buildCTable_wksp_tables) (uint32, ErrorCode) {
	huffNode0 := wksp.huffNodeTbl[:]
	huffNode := huffNode0[1:]

	// safety checks
	if maxNbBits == 0 {
		maxNbBits = HUF_TABLELOG_DEFAULT
	}
	if maxSymbolValue > HUF_SYMBOLVALUE_MAX {
		return 0, Error_maxSymbolValue_tooLarge
	}
	clear(huffNode0)

	// sort, decreasing order
	HUF_sort(huffNode, count, maxSymbolValue, &wksp.rankPosition)

	// build tree
	nonNullRank := HUF_buildTree(huffNode0, maxSymbolValue)

	// determine and enforce maxTableLog
	maxNbBits = HUF_setMaxHeight(huffNode, uint32(nonNullRank), maxNbBits)
	if maxNbBits > HUF_TABLELOG_MAX {
		return 0, Error_GENERIC // check fit into table
	}

	HUF_buildCTableFromTree(CTable, huffNode, nonNullRank, maxSymbolValue, maxNbBits)
	return maxNbBits, 0
}

func HUF_estimateCompressedSize(CTable *HUF_CTable, count []uint32, maxSymbolValue uint32) int {
	nbBits := 0
	ct := CTable.ct[:maxSymbolValue+1]
	count = count[:len(ct)]
	for s, elt := range ct {
		nbBits += int(HUF_getNbBits(elt)) * int(count[s])
	}
	return nbBits >> 3
}

// HUF_validateCTable tells if CTable has a code for each symbol of count.
func HUF_validateCTable(CTable *HUF_CTable, count []uint32, maxSymbolValue uint32) bool {
	if CTable.maxSymbolValue < maxSymbolValue {
		return false
	}
	bad := false
	for s := uint32(0); s <= maxSymbolValue; s++ {
		bad = bad || count[s] != 0 && HUF_getNbBits(CTable.ct[s]) == 0
	}
	return !bad
}

// Huffman uses its own BIT_CStream implementation. There are three major
// differences from BIT_CStream:
//  1. An element is the pair (nbBits, value) in the format of HUF_CElt.
//  2. The bit container is built from the upper bits and right shifted. E.g. to
//     add a new value of N bits you right shift the bit container by N, then or
//     in the new value into the N upper bits.
//  3. C's bitstream has two bit containers, and merges the second into the
//     first. orochi: here there is one, and the stream is the same.

// HUF_compress1X_usingCTable compresses src into dst as one stream, and returns
// the size, or 0 if it does not fit. orochi: C chooses the number of symbols
// between two flushes by the table log, and does not check for overflow of the
// buffer where dst is long enough. The bits that come out are the same.
func HUF_compress1X_usingCTable(dst, src []byte, CTable *HUF_CTable) int {
	ct := &CTable.ct

	// init
	if len(dst) <= 8 {
		return 0 // not enough space to compress
	}
	endPtr := len(dst) - 8
	ptr := 0
	bitContainer := uint64(0)
	bitPos := uint(0)

	n := len(src)
	if tableLog := CTable.tableLog; len(dst) >= (n*int(tableLog))>>3+8 && tableLog <= 11 {
		// The output has room for every flush, so ptr needs no check.
		// 5 symbols of 11 bits, and 7 bits that a flush can leave, fit into
		// the container.
		for n%5 != 0 {
			n--
			elt := uint64(ct[src[n]])
			nb := uint(elt & 0xFF)
			bitContainer = bitContainer>>(nb&63) | elt&^0xFF
			bitPos += nb
		}
		if bitPos > 0 {
			binary.LittleEndian.PutUint64(dst[ptr:], bitContainer>>((64-bitPos)&63))
			ptr += int(bitPos >> 3)
			bitPos &= 7
		}
		for ; n > 0; n -= 5 {
			s := src[n-5 : n : n]
			_ = s[4]
			e0, e1, e2, e3, e4 := uint64(ct[s[4]]), uint64(ct[s[3]]), uint64(ct[s[2]]), uint64(ct[s[1]]), uint64(ct[s[0]])
			// The low bits of the elements that are not masked are shifted
			// out before the flush, or are below the bits that it writes.
			bitContainer = bitContainer>>(e0&63) | e0
			bitContainer = bitContainer>>(e1&63) | e1
			bitContainer = bitContainer>>(e2&63) | e2
			bitContainer = bitContainer>>(e3&63) | e3
			bitContainer = bitContainer>>(e4&63) | e4&^0xFF
			bitPos += uint(e0+e1+e2+e3+e4) & 0xFF
			binary.LittleEndian.PutUint64(dst[ptr:], bitContainer>>((64-bitPos)&63))
			ptr += int(bitPos >> 3)
			bitPos &= 7
		}
	} else {
		for n > 0 {
			for i := 0; i < 4 && n > 0; i++ {
				n--
				elt := uint64(ct[src[n]])
				nb := uint(elt & 0xFF)
				bitContainer = bitContainer>>(nb&63) | elt&^0xFF
				bitPos += nb
			}
			binary.LittleEndian.PutUint64(dst[ptr:], bitContainer>>((64-bitPos)&63))
			ptr = min(ptr+int(bitPos>>3), endPtr)
			bitPos &= 7
		}
	}

	// HUF_closeCStream
	bitContainer = bitContainer>>1 | 1<<63 // end mark
	bitPos++
	binary.LittleEndian.PutUint64(dst[ptr:], bitContainer>>((64-bitPos)&63))
	ptr = min(ptr+int(bitPos>>3), endPtr)
	bitPos &= 7
	if ptr >= endPtr {
		return 0 // overflow detected
	}
	if bitPos > 0 {
		return ptr + 1
	}
	return ptr
}

// HUF_compress4X_usingCTable compresses src into dst as 4 streams, and returns
// the size, or 0 if it does not fit.
func HUF_compress4X_usingCTable(dst, src []byte, CTable *HUF_CTable) int {
	segmentSize := (len(src) + 3) / 4 // first 3 segments
	if len(dst) < 6+1+1+1+8 {
		return 0 // minimum space to compress successfully
	}
	if len(src) < 12 {
		return 0 // no saving possible : too small input
	}
	op := 6 // jumpTable

	for i := 0; i < 3; i++ {
		cSize := HUF_compress1X_usingCTable(dst[op:], src[:segmentSize], CTable)
		if cSize == 0 || cSize > 65535 {
			return 0
		}
		writeLE16(dst, 2*i, uint16(cSize))
		op += cSize
		src = src[segmentSize:]
	}
	cSize := HUF_compress1X_usingCTable(dst[op:], src, CTable)
	if cSize == 0 || cSize > 65535 {
		return 0
	}
	return op + cSize
}

// HUF_nbStreams is HUF_nbStreams_e.
type HUF_nbStreams bool

const (
	HUF_singleStream HUF_nbStreams = false
	HUF_fourStreams  HUF_nbStreams = true
)

// HUF_compressCTable_internal compresses src into dst[op:] and returns the size
// from the start of dst, or 0 if there is no gain.
func HUF_compressCTable_internal(dst []byte, op int, src []byte, nbStreams HUF_nbStreams, CTable *HUF_CTable) int {
	var cSize int
	if nbStreams == HUF_singleStream {
		cSize = HUF_compress1X_usingCTable(dst[op:], src, CTable)
	} else {
		cSize = HUF_compress4X_usingCTable(dst[op:], src, CTable)
	}
	if cSize == 0 {
		return 0 // uncompressible
	}
	op += cSize
	// check compressibility
	if op >= len(src)-1 {
		return 0
	}
	return op
}

// HUF_compress_tables is HUF_compress_tables_t, the workspace of
// HUF_compress_internal.
type HUF_compress_tables struct {
	count  [HUF_SYMBOLVALUE_MAX + 1]uint32
	CTable HUF_CTable
	// orochi: a union in C.
	buildCTable_wksp HUF_buildCTable_wksp_tables
	writeCTable_wksp FSE_CTable
	hist_wksp        HIST_wksp
}

const (
	SUSPECT_INCOMPRESSIBLE_SAMPLE_SIZE  = 4096
	SUSPECT_INCOMPRESSIBLE_SAMPLE_RATIO = 10 // Must be >= 2
)

func HUF_cardinality(count []uint32, maxSymbolValue uint32) uint32 {
	cardinality := uint32(0)
	for _, c := range count[:maxSymbolValue+1] {
		if c != 0 {
			cardinality++
		}
	}
	return cardinality
}

func HUF_minTableLog(symbolCardinality uint32) uint32 { return highbit32(symbolCardinality) + 1 }

func HUF_optimalTableLog(maxTableLog uint32, srcSize int, maxSymbolValue uint32, wksp *HUF_compress_tables, table *HUF_CTable, count []uint32, flags uint32) uint32 {
	if flags&HUF_flags_optimalDepth == 0 {
		// cheap evaluation, based on FSE
		return FSE_optimalTableLog_internal(maxTableLog, srcSize, maxSymbolValue, 1)
	}

	// orochi: C uses the rest of the workspace, which has the same use: it has
	// room for each header.
	var dst [512]byte
	symbolCardinality := HUF_cardinality(count, maxSymbolValue)
	minTableLog := HUF_minTableLog(symbolCardinality)
	optSize := uint64(1<<64 - 2)
	optLog := maxTableLog

	// Search until size increases
	for optLogGuess := minTableLog; optLogGuess <= maxTableLog; optLogGuess++ {
		maxBits, err := HUF_buildCTable_wksp(table, count, maxSymbolValue, optLogGuess, &wksp.buildCTable_wksp)
		if err != 0 {
			continue
		}
		if maxBits < optLogGuess && optLogGuess > minTableLog {
			break
		}
		hSize, err := HUF_writeCTable_wksp(dst[:], table, maxSymbolValue, maxBits, &wksp.writeCTable_wksp)
		if err != 0 {
			continue
		}
		newSize := uint64(HUF_estimateCompressedSize(table, count, maxSymbolValue) + hSize)
		if newSize > optSize+1 {
			break
		}
		if newSize < optSize {
			optSize = newSize
			optLog = optLogGuess
		}
	}
	return optLog
}

// HUF_compress_internal compresses src into dst. The size 0 means that src is
// not compressible, and 1 that it is a single symbol, which is written to dst.
// oldHufTable and repeat describe the table of the previous block, and are
// changed to the one that is used.
func HUF_compress_internal(dst, src []byte, maxSymbolValue, huffLog uint32, nbStreams HUF_nbStreams, table *HUF_compress_tables, oldHufTable *HUF_CTable, repeat *HUF_repeat, flags uint32) (int, ErrorCode) {
	srcSize := len(src)

	// checks & inits
	if srcSize == 0 {
		return 0, 0 // Uncompressed
	}
	if len(dst) == 0 {
		return 0, 0 // cannot fit anything within dst budget
	}
	if srcSize > HUF_BLOCKSIZE_MAX {
		return 0, Error_srcSize_wrong // current block size limit
	}
	if huffLog > HUF_TABLELOG_MAX {
		return 0, Error_tableLog_tooLarge
	}
	if maxSymbolValue > HUF_SYMBOLVALUE_MAX {
		return 0, Error_maxSymbolValue_tooLarge
	}
	if maxSymbolValue == 0 {
		maxSymbolValue = HUF_SYMBOLVALUE_MAX
	}
	if huffLog == 0 {
		huffLog = HUF_TABLELOG_DEFAULT
	}

	// Heuristic : If old table is valid, use it for small inputs
	if flags&HUF_flags_preferRepeat != 0 && *repeat == HUF_repeat_valid {
		return HUF_compressCTable_internal(dst, 0, src, nbStreams, oldHufTable), 0
	}

	// If uncompressible data is suspected, do a smaller sampling first
	if flags&HUF_flags_suspectUncompressible != 0 && srcSize >= SUSPECT_INCOMPRESSIBLE_SAMPLE_SIZE*SUSPECT_INCOMPRESSIBLE_SAMPLE_RATIO {
		largestBegin, _ := HIST_count_simple(table.count[:maxSymbolValue+1], src[:SUSPECT_INCOMPRESSIBLE_SAMPLE_SIZE])
		largestEnd, _ := HIST_count_simple(table.count[:maxSymbolValue+1], src[srcSize-SUSPECT_INCOMPRESSIBLE_SAMPLE_SIZE:])
		largestTotal := largestBegin + largestEnd
		if largestTotal <= ((2*SUSPECT_INCOMPRESSIBLE_SAMPLE_SIZE)>>7)+4 {
			return 0, 0 // heuristic : probably not compressible enough
		}
	}

	// Scan input and build symbol stats
	largest, maxSymbolValue, err := HIST_count_wksp(table.count[:maxSymbolValue+1], src, &table.hist_wksp)
	if err != 0 {
		return 0, err
	}
	if int(largest) == srcSize {
		dst[0] = src[0]
		return 1, 0 // single symbol, rle
	}
	if int(largest) <= (srcSize>>7)+4 {
		return 0, 0 // heuristic : probably not compressible enough
	}

	// Check validity of previous table
	if *repeat == HUF_repeat_check && !HUF_validateCTable(oldHufTable, table.count[:], maxSymbolValue) {
		*repeat = HUF_repeat_none
	}
	// Heuristic : use existing table for small inputs
	if flags&HUF_flags_preferRepeat != 0 && *repeat != HUF_repeat_none {
		return HUF_compressCTable_internal(dst, 0, src, nbStreams, oldHufTable), 0
	}

	// Build Huffman Tree
	huffLog = HUF_optimalTableLog(huffLog, srcSize, maxSymbolValue, table, &table.CTable, table.count[:], flags)
	huffLog, err = HUF_buildCTable_wksp(&table.CTable, table.count[:], maxSymbolValue, huffLog, &table.buildCTable_wksp)
	if err != 0 {
		return 0, err
	}

	// Write table description header
	hSize, err := HUF_writeCTable_wksp(dst, &table.CTable, maxSymbolValue, huffLog, &table.writeCTable_wksp)
	if err != 0 {
		return 0, err
	}
	// Check if using previous huffman table is beneficial
	if *repeat != HUF_repeat_none {
		oldSize := HUF_estimateCompressedSize(oldHufTable, table.count[:], maxSymbolValue)
		newSize := HUF_estimateCompressedSize(&table.CTable, table.count[:], maxSymbolValue)
		if oldSize <= hSize+newSize || hSize+12 >= srcSize {
			return HUF_compressCTable_internal(dst, 0, src, nbStreams, oldHufTable), 0
		}
	}

	// Use the new huffman table
	if hSize+12 >= srcSize {
		return 0, 0
	}
	*repeat = HUF_repeat_none
	*oldHufTable = table.CTable // Save new table
	return HUF_compressCTable_internal(dst, hSize, src, nbStreams, &table.CTable), 0
}

func HUF_compress1X_repeat(dst, src []byte, maxSymbolValue, huffLog uint32, workSpace *HUF_compress_tables, hufTable *HUF_CTable, repeat *HUF_repeat, flags uint32) (int, ErrorCode) {
	return HUF_compress_internal(dst, src, maxSymbolValue, huffLog, HUF_singleStream, workSpace, hufTable, repeat, flags)
}

// HUF_compress4X_repeat compresses input using 4 streams, reusing an existing
// Huffman compression table where that is better.
func HUF_compress4X_repeat(dst, src []byte, maxSymbolValue, huffLog uint32, workSpace *HUF_compress_tables, hufTable *HUF_CTable, repeat *HUF_repeat, flags uint32) (int, ErrorCode) {
	return HUF_compress_internal(dst, src, maxSymbolValue, huffLog, HUF_fourStreams, workSpace, hufTable, repeat, flags)
}
