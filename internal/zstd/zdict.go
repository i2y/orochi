// Go translation of zstd 1.6.0's lib/dictBuilder/zdict.c and lib/zdict.h.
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
//
// orochi: the messages for the console (notificationLevel) are left out, and
// so is what CPython's module cannot reach: ZDICT_getDictHeaderSize,
// ZDICT_addEntropyTablesFromBuffer and the legacy trainer, with its suffix sort
// (divsufsort.c). A buffer of samples and
// the array of their sizes must agree: the sum of the sizes is at most the
// length of the buffer.

package zstd

import (
	"slices"
)

const (
	DICTSIZE_MIN = 256
)

// Params is ZDICT_params_t.
type Params struct {
	CompressionLevel int    // optimize for a specific zstd compression level; 0 means default
	DictID           uint32 // force dictID value; 0 means auto mode (32-bits random value)
}

const OFFCODE_MAX = 30 /* only applicable to first block */

// eStats holds the counters of ZDICT_analyzeEntropy and EStats_ress_t.
type eStats struct {
	dict      *CDict /* dictionary */
	zc        *CCtx  /* working context */
	workPlace []byte /* must be ZSTD_BLOCKSIZE_MAX allocated */

	countLit         [256]uint32
	offcodeCount     [OFFCODE_MAX + 1]uint32
	matchLengthCount [MaxML + 1]uint32
	litLengthCount   [MaxLL + 1]uint32
}

// zdict_countEStats is ZDICT_countEStats. orochi: the counts of the first
// offsets (repOffsets) are not made, as C does not use what it makes of them.
func zdict_countEStats(esr *eStats, params *parameters, src []byte) {
	blockSizeMax := min(BLOCKSIZE_MAX, 1<<params.cParams.windowLog)

	if len(src) > blockSizeMax {
		src = src[:blockSizeMax] /* protection vs large samples */
	}
	if esr.zc.compressBegin_usingCDict(esr.dict) != 0 {
		return
	}
	cSize, err := esr.zc.compressBlock(esr.workPlace, src)
	if err != 0 {
		return
	}

	if cSize != 0 { /* if == 0; block is not compressible */
		seqStorePtr := &esr.zc.seqStore

		/* literals stats */
		for _, b := range seqStorePtr.litStart[:seqStorePtr.litLen] {
			esr.countLit[b]++
		}

		/* seqStats */
		nbSeq := seqStorePtr.nbSeq
		seqToCodes(seqStorePtr)
		for _, code := range seqStorePtr.ofCode[:nbSeq] {
			esr.offcodeCount[code]++
		}
		for _, code := range seqStorePtr.mlCode[:nbSeq] {
			esr.matchLengthCount[code]++
		}
		for _, code := range seqStorePtr.llCode[:nbSeq] {
			esr.litLengthCount[code]++
		}
	}
}

// zdict_flatLit is ZDICT_flatLit:
// rewrite countLit to contain a mostly flat but still compressible distribution of literals.
// necessary to avoid generating a non-compressible distribution that HUF_writeCTable() cannot encode.
func zdict_flatLit(countLit *[256]uint32) {
	for u := 1; u < 256; u++ {
		countLit[u] = 2
	}
	countLit[0] = 4
	countLit[253] = 1
	countLit[254] = 1
}

func zdict_total(count []uint32) int {
	total := uint32(0)
	for _, c := range count {
		total += c
	}
	return int(total)
}

// zdict_analyzeEntropy is ZDICT_analyzeEntropy. It returns the size of the
// entropy tables at the start of dst.
func zdict_analyzeEntropy(dst []byte, compressionLevel int, src []byte, fileSizes []int, dict []byte) (int, ErrorCode) {
	var hufTable HUF_CTable
	var offcodeNCount [OFFCODE_MAX + 1]int16
	var matchLengthNCount [MaxML + 1]int16
	var litLengthNCount [MaxLL + 1]int16
	offcodeMax := highbit32(uint32(len(dict) + 128*KB))
	huffLog := uint32(11)
	averageSampleSize := COVER_sum(fileSizes) / max(len(fileSizes), 1)

	/* init */
	if offcodeMax > OFFCODE_MAX {
		return 0, Error_dictionaryCreation_failed /* too large dictionary */
	}
	esr := new(eStats)
	for u := range esr.countLit {
		esr.countLit[u] = 1 /* any character must be described */
	}
	for u := range esr.offcodeCount[:offcodeMax+1] {
		esr.offcodeCount[u] = 1
	}
	for u := range esr.matchLengthCount {
		esr.matchLengthCount[u] = 1
	}
	for u := range esr.litLengthCount {
		esr.litLengthCount[u] = 1
	}
	if compressionLevel == 0 {
		compressionLevel = CLEVEL_DEFAULT
	}
	params := getParams(compressionLevel, uint64(averageSampleSize), len(dict))

	esr.dict = createCDict_advanced(dict, dlm_byRef, dct_rawContent, params.cParams)
	if esr.dict == nil {
		return 0, Error_memory_allocation
	}
	esr.zc = CreateCCtx()
	esr.workPlace = make([]byte, BLOCKSIZE_MAX)

	/* collect stats on all samples */
	pos := 0
	for _, size := range fileSizes {
		zdict_countEStats(esr, &params, src[pos:pos+size])
		pos += size
	}

	/* analyze, build stats, starting with literals */
	wksp := new(HUF_buildCTable_wksp_tables)
	maxNbBits, err := HUF_buildCTable_wksp(&hufTable, esr.countLit[:], 255, huffLog, wksp)
	if err != 0 {
		return 0, err
	}
	if maxNbBits == 8 { /* not compressible : will fail on HUF_writeCTable() */
		zdict_flatLit(&esr.countLit) /* replace distribution by a fake "mostly flat but still compressible" distribution, that HUF_writeCTable() can encode */
		maxNbBits, err = HUF_buildCTable_wksp(&hufTable, esr.countLit[:], 255, huffLog, wksp)
		if err != 0 {
			return 0, err
		}
	}
	huffLog = maxNbBits

	offcodeCount := esr.offcodeCount[:]
	Offlog, err := FSE_normalizeCount(offcodeNCount[:], OffFSELog, offcodeCount, zdict_total(offcodeCount[:offcodeMax+1]), offcodeMax, true)
	if err != 0 {
		return 0, err
	}
	mlLog, err := FSE_normalizeCount(matchLengthNCount[:], MLFSELog, esr.matchLengthCount[:], zdict_total(esr.matchLengthCount[:]), MaxML, true)
	if err != 0 {
		return 0, err
	}
	llLog, err := FSE_normalizeCount(litLengthNCount[:], LLFSELog, esr.litLengthCount[:], zdict_total(esr.litLengthCount[:]), MaxLL, true)
	if err != 0 {
		return 0, err
	}

	/* write result to buffer */
	eSize, err := HUF_writeCTable_wksp(dst, &hufTable, 255, huffLog, new(FSE_CTable))
	if err != 0 {
		return 0, err
	}
	ohSize, err := FSE_writeNCount(dst[eSize:], offcodeNCount[:], OFFCODE_MAX, Offlog)
	if err != 0 {
		return 0, err
	}
	eSize += ohSize
	mhSize, err := FSE_writeNCount(dst[eSize:], matchLengthNCount[:], MaxML, mlLog)
	if err != 0 {
		return 0, err
	}
	eSize += mhSize
	lhSize, err := FSE_writeNCount(dst[eSize:], litLengthNCount[:], MaxLL, llLog)
	if err != 0 {
		return 0, err
	}
	eSize += lhSize

	if len(dst)-eSize < 12 {
		return 0, Error_dstSize_tooSmall
	}
	/* at this stage, we don't use the result of "most common first offset",
	 * as the impact of statistics is not properly evaluated */
	writeLE32(dst, eSize+0, repStartValue[0])
	writeLE32(dst, eSize+4, repStartValue[1])
	writeLE32(dst, eSize+8, repStartValue[2])
	return eSize + 12, 0
}

// zdict_dictID returns the dictID of a dictionary with this content.
func zdict_dictID(content []byte, params Params) uint32 {
	if params.DictID != 0 {
		return params.DictID
	}
	randomID := XXH64(content, 0)
	return uint32(randomID%((1<<31)-32768)) + 32768
}

// ZDICT_HBUFFSIZE is HBUFFSIZE, a local constant in C.
const ZDICT_HBUFFSIZE = 256 /* should prove large enough for all entropy headers */

// finalizeDictionary is ZDICT_finalizeDictionary. customDictContent may be a
// part of dictBuffer. It returns the size of the dictionary at the start of
// dictBuffer.
func finalizeDictionary(dictBuffer, customDictContent, samples []byte, samplesSizes []int, params Params) (int, ErrorCode) {
	var header [ZDICT_HBUFFSIZE]byte
	compressionLevel := params.CompressionLevel
	if compressionLevel == 0 {
		compressionLevel = CLEVEL_DEFAULT
	}
	/* The final dictionary content must be at least as large as the largest repcode */
	minContentSize := int(slices.Max(repStartValue[:])) // ZDICT_maxRep

	/* check conditions */
	if len(dictBuffer) < len(customDictContent) {
		return 0, Error_dstSize_tooSmall
	}
	if len(dictBuffer) < DICTSIZE_MIN {
		return 0, Error_dstSize_tooSmall
	}

	/* dictionary header */
	writeLE32(header[:], 0, MAGIC_DICTIONARY)
	writeLE32(header[:], 4, zdict_dictID(customDictContent, params))
	hSize := 8

	/* entropy tables */
	eSize, err := zdict_analyzeEntropy(header[hSize:], compressionLevel, samples, samplesSizes, customDictContent)
	if err != 0 {
		return 0, err
	}
	hSize += eSize

	/* Shrink the content size if it doesn't fit in the buffer */
	if hSize+len(customDictContent) > len(dictBuffer) {
		customDictContent = customDictContent[:len(dictBuffer)-hSize]
	}

	/* Pad the dictionary content with zeros if it is too small */
	paddingSize := 0
	if len(customDictContent) < minContentSize {
		if hSize+minContentSize > len(dictBuffer) {
			return 0, Error_dstSize_tooSmall
		}
		paddingSize = minContentSize - len(customDictContent)
	}

	/* The dictionary consists of the header, optional padding, and the content.
	 * The padding comes before the content because the "best" position in the
	 * dictionary is the last byte.
	 */
	outDictContent := hSize + paddingSize
	dictSize := outDictContent + len(customDictContent)

	/* First copy the customDictContent into its final location.
	 * customDictContent and dictBuffer may overlap, so we must
	 * do this before any other writes into the output buffer.
	 * Then copy the header & padding into the output buffer.
	 */
	copy(dictBuffer[outDictContent:dictSize], customDictContent)
	copy(dictBuffer, header[:hSize])
	clear(dictBuffer[hSize:outDictContent])

	return dictSize, 0
}

// TrainFromBuffer is ZDICT_trainFromBuffer: it trains a dictionary from the
// samples that are one after the other in samples, with the given sizes, and
// returns the size of the dictionary at the start of dictBuffer.
func TrainFromBuffer(dictBuffer, samples []byte, samplesSizes []int) (int, error) {
	params := zdict_fastCover_params{
		d:     8,
		steps: 4,
		/* Use default level since no compression level information is available */
		zParams: Params{CompressionLevel: CLEVEL_DEFAULT},
	}
	size, err := optimizeTrainFromBuffer_fastCover(dictBuffer, samples, samplesSizes, &params)
	return size, err.err()
}

// FinalizeDictionary is ZDICT_finalizeDictionary: it makes a dictionary of
// customDictContent, with the header and the statistics of the samples, and
// returns its size at the start of dictBuffer.
func FinalizeDictionary(dictBuffer, customDictContent, samples []byte, samplesSizes []int, params Params) (int, error) {
	size, err := finalizeDictionary(dictBuffer, customDictContent, samples, samplesSizes, params)
	return size, err.err()
}
