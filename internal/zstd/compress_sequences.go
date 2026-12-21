// Go translation of zstd 1.6.0's lib/compress/zstd_compress_sequences.c.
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

// kInverseProbabilityLog256 is the -log2(x / 256) lookup table for x in [0, 256).
// If x == 0: Return 0
// Else: Return floor(-log2(x / 256) * 256)
var kInverseProbabilityLog256 = [256]uint16{
	0, 2048, 1792, 1642, 1536, 1453, 1386, 1329, 1280, 1236, 1197, 1162,
	1130, 1100, 1073, 1047, 1024, 1001, 980, 960, 941, 923, 906, 889,
	874, 859, 844, 830, 817, 804, 791, 779, 768, 756, 745, 734,
	724, 714, 704, 694, 685, 676, 667, 658, 650, 642, 633, 626,
	618, 610, 603, 595, 588, 581, 574, 567, 561, 554, 548, 542,
	535, 529, 523, 517, 512, 506, 500, 495, 489, 484, 478, 473,
	468, 463, 458, 453, 448, 443, 438, 434, 429, 424, 420, 415,
	411, 407, 402, 398, 394, 390, 386, 382, 377, 373, 370, 366,
	362, 358, 354, 350, 347, 343, 339, 336, 332, 329, 325, 322,
	318, 315, 311, 308, 305, 302, 298, 295, 292, 289, 286, 282,
	279, 276, 273, 270, 267, 264, 261, 258, 256, 253, 250, 247,
	244, 241, 239, 236, 233, 230, 228, 225, 222, 220, 217, 215,
	212, 209, 207, 204, 202, 199, 197, 194, 192, 190, 187, 185,
	182, 180, 178, 175, 173, 171, 168, 166, 164, 162, 159, 157,
	155, 153, 151, 149, 146, 144, 142, 140, 138, 136, 134, 132,
	130, 128, 126, 123, 121, 119, 117, 115, 114, 112, 110, 108,
	106, 104, 102, 100, 98, 96, 94, 93, 91, 89, 87, 85,
	83, 82, 80, 78, 76, 74, 73, 71, 69, 67, 66, 64,
	62, 61, 59, 57, 55, 54, 52, 50, 49, 47, 46, 44,
	42, 41, 39, 37, 36, 34, 33, 31, 30, 28, 26, 25,
	23, 22, 20, 19, 17, 16, 14, 13, 11, 10, 8, 7,
	5, 4, 2, 1,
}

// defaultPolicy is ZSTD_DefaultPolicy_e: whether the default tables can be used.
type defaultPolicy bool

const (
	defaultDisallowed defaultPolicy = false
	defaultAllowed    defaultPolicy = true
)

// useLowProbCount returns true if we should use ncount=-1 else we should
// use ncount=1 for low probability symbols instead.
func useLowProbCount(nbSeq int) bool {
	// Heuristic: This should cover most blocks <= 16K and
	// start to fade out after 16K to about 32K depending on
	// compressibility.
	return nbSeq >= 2048
}

// nCountCost returns the cost in bytes of encoding the normalized count header.
// Returns an error if any of the helper functions return an error.
func nCountCost(count []uint32, maxSymbol uint32, nbSeq int, FSELog uint32) (int, ErrorCode) {
	var wksp [FSE_NCOUNTBOUND]byte
	var norm [MaxSeq + 1]int16
	tableLog := FSE_optimalTableLog(FSELog, nbSeq, maxSymbol)
	if _, err := FSE_normalizeCount(norm[:], tableLog, count, nbSeq, maxSymbol, useLowProbCount(nbSeq)); err != 0 {
		return 0, err
	}
	return FSE_writeNCount(wksp[:], norm[:], maxSymbol, tableLog)
}

// entropyCost returns the cost in bits of encoding the distribution described
// by count using the entropy bound.
func entropyCost(count []uint32, maxSymbol uint32, total int) uint64 {
	cost := uint32(0)
	for _, c := range count[:maxSymbol+1] {
		norm := uint32(uint64(256*c) / uint64(total))
		if c != 0 && norm == 0 {
			norm = 1
		}
		cost += c * uint32(kInverseProbabilityLog256[norm&255])
	}
	return uint64(cost >> 8)
}

// errorCost is the size_t that C's ERROR(GENERIC) is: a cost greater than all
// the others.
const errorCost = 1<<64 - 1

// fseBitCost returns the cost in bits of encoding the distribution in count
// using ctable. Returns errorCost if ctable cannot represent all the symbols in
// count.
func fseBitCost(ctable *FSE_CTable, count []uint32, maxSymbol uint32) uint64 {
	const kAccuracyLog = 8
	cost := uint64(0)
	if uint32(ctable.maxSymbolValue) < maxSymbol {
		return errorCost
	}
	tableLog := uint32(ctable.tableLog)
	badCost := (tableLog + 1) << kAccuracyLog
	for s := uint32(0); s <= maxSymbol; s++ {
		if count[s] == 0 {
			continue
		}
		bitCost := FSE_bitCost(&ctable.symbolTT, tableLog, s, kAccuracyLog)
		if bitCost >= badCost {
			return errorCost
		}
		cost += uint64(count[s]) * uint64(bitCost)
	}
	return cost >> kAccuracyLog
}

// crossEntropyCost returns the cost in bits of encoding the distribution in
// count using the table described by norm. The max symbol support by norm is
// assumed >= max. norm must be valid for every symbol with non-zero probability
// in count.
func crossEntropyCost(norm []int16, accuracyLog uint32, count []uint32, maxSymbol uint32) uint64 {
	shift := 8 - accuracyLog
	cost := uint64(0)
	for s := uint32(0); s <= maxSymbol; s++ {
		normAcc := uint32(1)
		if norm[s] != -1 {
			normAcc = uint32(norm[s])
		}
		norm256 := normAcc << shift
		cost += uint64(count[s] * uint32(kInverseProbabilityLog256[norm256&255]))
	}
	return cost >> 8
}

func selectEncodingType(repeatMode *FSE_repeat, count []uint32, maxSymbol uint32, mostFrequent, nbSeq int, FSELog uint32, prevCTable *FSE_CTable, defaultNorm []int16, defaultNormLog uint32, isDefaultAllowed defaultPolicy, strategy Strategy) symbolEncodingType {
	if mostFrequent == nbSeq {
		*repeatMode = FSE_repeat_none
		if isDefaultAllowed == defaultAllowed && nbSeq <= 2 {
			// Prefer set_basic over set_rle when there are 2 or fewer symbols,
			// since RLE uses 1 byte, but set_basic uses 5-6 bits per symbol.
			// If basic encoding isn't possible, always choose RLE.
			return set_basic
		}
		return set_rle
	}
	if strategy < lazy {
		if isDefaultAllowed == defaultAllowed {
			const staticFse_nbSeq_max = 1000
			mult := 10 - int(strategy)
			const baseLog = 3
			dynamicFse_nbSeq_min := ((1 << defaultNormLog) * mult) >> baseLog // 28-36 for offset, 56-72 for lengths
			if *repeatMode == FSE_repeat_valid && nbSeq < staticFse_nbSeq_max {
				return set_repeat
			}
			if nbSeq < dynamicFse_nbSeq_min || mostFrequent < nbSeq>>(defaultNormLog-1) {
				// The format allows default tables to be repeated, but it isn't useful.
				// When using simple heuristics to select encoding type, we don't want
				// to confuse these tables with dictionaries. When running more careful
				// analysis, we don't need to waste time checking both repeating tables
				// and default tables.
				*repeatMode = FSE_repeat_none
				return set_basic
			}
		}
	} else {
		basicCost := uint64(errorCost)
		if isDefaultAllowed == defaultAllowed {
			basicCost = crossEntropyCost(defaultNorm, defaultNormLog, count, maxSymbol)
		}
		repeatCost := uint64(errorCost)
		if *repeatMode != FSE_repeat_none {
			repeatCost = fseBitCost(prevCTable, count, maxSymbol)
		}
		NCountCost, err := nCountCost(count, maxSymbol, nbSeq, FSELog)
		compressedCost := uint64(NCountCost)<<3 + entropyCost(count, maxSymbol, nbSeq)
		if err != 0 {
			// orochi: C asserts that there is no error; without assertions, the
			// code of the error is a size here.
			compressedCost = -uint64(err)<<3 + entropyCost(count, maxSymbol, nbSeq)
		}

		if basicCost <= repeatCost && basicCost <= compressedCost {
			*repeatMode = FSE_repeat_none
			return set_basic
		}
		if repeatCost <= compressedCost {
			return set_repeat
		}
	}
	*repeatMode = FSE_repeat_check
	return set_compressed
}

// buildCTable builds nextCTable for the codes codeTable, and writes its
// description to dst. It returns the size of the description.
func buildCTable(dst []byte, nextCTable *FSE_CTable, FSELog uint32, encodingType symbolEncodingType, count []uint32, maxSymbol uint32, codeTable []uint8, defaultNorm []int16, defaultNormLog, defaultMax uint32, prevCTable *FSE_CTable) (int, ErrorCode) {
	nbSeq := len(codeTable)
	switch encodingType {
	case set_rle:
		FSE_buildCTable_rle(nextCTable, uint8(maxSymbol))
		if len(dst) == 0 {
			return 0, Error_dstSize_tooSmall // not enough space
		}
		dst[0] = codeTable[0]
		return 1, 0
	case set_repeat:
		*nextCTable = *prevCTable
		return 0, 0
	case set_basic:
		if err := FSE_buildCTable_wksp(nextCTable, defaultNorm, defaultMax, defaultNormLog); err != 0 { // note : could be pre-calculated
			return 0, err
		}
		return 0, 0
	case set_compressed:
		var norm [MaxSeq + 1]int16
		nbSeq_1 := nbSeq
		tableLog := FSE_optimalTableLog(FSELog, nbSeq, maxSymbol)
		if last := codeTable[nbSeq-1]; count[last] > 1 {
			count[last]--
			nbSeq_1--
		}
		if _, err := FSE_normalizeCount(norm[:], tableLog, count, nbSeq_1, maxSymbol, useLowProbCount(nbSeq_1)); err != 0 {
			return 0, err // FSE_normalizeCount failed
		}
		NCountSize, err := FSE_writeNCount(dst, norm[:], maxSymbol, tableLog) // overflow protected
		if err != 0 {
			return 0, err // FSE_writeNCount failed
		}
		if err := FSE_buildCTable_wksp(nextCTable, norm[:], maxSymbol, tableLog); err != 0 {
			return 0, err // FSE_buildCTable_wksp failed
		}
		return NCountSize, 0
	}
	return 0, Error_GENERIC // impossible to reach
}

// encodeSequences writes the bitstream of the sequences, whose codes are
// mlCodeTable, ofCodeTable and llCodeTable, to dst. orochi: the encoding of a
// symbol (FSE_encodeSymbol) and the additions of bits are written out here, on
// local variables.
func encodeSequences(dst []byte, CTable_MatchLength *FSE_CTable, mlCodeTable []uint8, CTable_OffsetBits *FSE_CTable, ofCodeTable []uint8, CTable_LitLength *FSE_CTable, llCodeTable []uint8, sequences []seqDef) (int, ErrorCode) {
	var stateMatchLength, stateOffsetBits, stateLitLength FSE_CState

	if len(dst) <= bitContainerSize {
		return 0, Error_dstSize_tooSmall // not enough space remaining
	}
	endPtr := len(dst) - bitContainerSize
	ptr := 0

	nbSeq := len(sequences)
	mlCodeTable = mlCodeTable[:nbSeq]
	ofCodeTable = ofCodeTable[:nbSeq]
	llCodeTable = llCodeTable[:nbSeq]

	// first symbols
	last := nbSeq - 1
	FSE_initCState2(&stateMatchLength, CTable_MatchLength, uint32(mlCodeTable[last]))
	FSE_initCState2(&stateOffsetBits, CTable_OffsetBits, uint32(ofCodeTable[last]))
	FSE_initCState2(&stateLitLength, CTable_LitLength, uint32(llCodeTable[last]))
	mlState, ofState, llState := stateMatchLength.value, stateOffsetBits.value, stateLitLength.value

	bitContainer := BIT_getLowerBits(uint64(sequences[last].litLength), uint32(LL_bits[llCodeTable[last]]))
	bitPos := uint32(LL_bits[llCodeTable[last]])
	bitContainer |= BIT_getLowerBits(uint64(sequences[last].mlBase), uint32(ML_bits[mlCodeTable[last]])) << (bitPos & 63)
	bitPos += uint32(ML_bits[mlCodeTable[last]])
	bitContainer |= BIT_getLowerBits(uint64(sequences[last].offBase), uint32(ofCodeTable[last])) << (bitPos & 63)
	bitPos += uint32(ofCodeTable[last])
	// BIT_flushBits
	binary.LittleEndian.PutUint64(dst[ptr:], bitContainer)
	ptr = min(ptr+int(bitPos>>3), endPtr)
	bitContainer >>= bitPos &^ 7 & 63
	bitPos &= 7

	for n := nbSeq - 2; n >= 0; n-- {
		seq := sequences[n]
		llCode := llCodeTable[n] & 63
		ofCode := ofCodeTable[n] & 63
		mlCode := mlCodeTable[n] & 63
		llBits := uint32(LL_bits[llCode])
		ofBits := uint32(ofCode)
		mlBits := uint32(ML_bits[mlCode])

		// 7 bits can be left from the last flush; the three states add
		// at most OffFSELog + MLFSELog + LLFSELog bits.
		tt := &CTable_OffsetBits.symbolTT[ofCode]
		nb := (ofState + tt.deltaNbBits) >> 16
		bitContainer |= uint64(ofState&(1<<(nb&31)-1)) << (bitPos & 63)
		bitPos += nb
		ofState = uint32(CTable_OffsetBits.stateTable[(int32(ofState>>(nb&31))+tt.deltaFindState)&fse_ctableStateMask])

		tt = &CTable_MatchLength.symbolTT[mlCode]
		nb = (mlState + tt.deltaNbBits) >> 16
		bitContainer |= uint64(mlState&(1<<(nb&31)-1)) << (bitPos & 63)
		bitPos += nb
		mlState = uint32(CTable_MatchLength.stateTable[(int32(mlState>>(nb&31))+tt.deltaFindState)&fse_ctableStateMask])

		tt = &CTable_LitLength.symbolTT[llCode]
		nb = (llState + tt.deltaNbBits) >> 16
		bitContainer |= uint64(llState&(1<<(nb&31)-1)) << (bitPos & 63)
		bitPos += nb
		llState = uint32(CTable_LitLength.stateTable[(int32(llState>>(nb&31))+tt.deltaFindState)&fse_ctableStateMask])

		if ofBits+mlBits+llBits >= 64-7-(LLFSELog+MLFSELog+OffFSELog) {
			binary.LittleEndian.PutUint64(dst[ptr:], bitContainer)
			ptr = min(ptr+int(bitPos>>3), endPtr)
			bitContainer >>= bitPos &^ 7 & 63
			bitPos &= 7
		}
		bitContainer |= uint64(uint32(seq.litLength)&(1<<(llBits&31)-1)) << (bitPos & 63)
		bitPos += llBits
		bitContainer |= uint64(uint32(seq.mlBase)&(1<<(mlBits&31)-1)) << (bitPos & 63)
		bitPos += mlBits
		if ofBits+mlBits+llBits > 56 {
			binary.LittleEndian.PutUint64(dst[ptr:], bitContainer)
			ptr = min(ptr+int(bitPos>>3), endPtr)
			bitContainer >>= bitPos &^ 7 & 63
			bitPos &= 7
		}
		bitContainer |= uint64(seq.offBase&(1<<(ofBits&31)-1)) << (bitPos & 63)
		bitPos += ofBits
		binary.LittleEndian.PutUint64(dst[ptr:], bitContainer)
		ptr = min(ptr+int(bitPos>>3), endPtr)
		bitContainer >>= bitPos &^ 7 & 63
		bitPos &= 7
	}

	blockStream := BIT_CStream{bitContainer: bitContainer, bitPos: bitPos, ptr: ptr, endPtr: endPtr, buf: dst}
	stateMatchLength.value, stateOffsetBits.value, stateLitLength.value = mlState, ofState, llState
	FSE_flushCState(&blockStream, &stateMatchLength)
	FSE_flushCState(&blockStream, &stateOffsetBits)
	FSE_flushCState(&blockStream, &stateLitLength)

	streamSize := BIT_closeCStream(&blockStream)
	if streamSize == 0 {
		return 0, Error_dstSize_tooSmall // not enough space
	}
	return streamSize, 0
}
