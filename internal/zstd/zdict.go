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
// so is ZDICT_getDictHeaderSize, which nothing calls. A buffer of samples and
// the array of their sizes must agree: the sum of the sizes is at most the
// length of the buffer.

package zstd

import (
	"slices"
)

const (
	DICTSIZE_MIN    = 256
	CONTENTSIZE_MIN = 128
)

// Params is ZDICT_params_t.
type Params struct {
	CompressionLevel int    // optimize for a specific zstd compression level; 0 means default
	DictID           uint32 // force dictID value; 0 means auto mode (32-bits random value)
}

// zdict_legacy_params is ZDICT_legacy_params_t.
type zdict_legacy_params struct {
	selectivityLevel uint32 // 0 means default; larger => select more => larger dictionary
	zParams          Params
}

/*-**************************************
*  Tuning parameters
****************************************/
const (
	MINRATIO               = 4 /* minimum nb of apparition to be selected in dictionary */
	ZDICT_MAX_SAMPLES_SIZE = 2000 << 20
	ZDICT_MIN_SAMPLES_SIZE = CONTENTSIZE_MIN * MINRATIO
)

/*-*************************************
*  Constants
***************************************/
const (
	DICTLISTSIZE_DEFAULT = 10000

	NOISELENGTH = 32

	g_selectivity_default = 9
)

/*-********************************************************
*  Dictionary training functions
**********************************************************/

// zdict_count is ZDICT_count: it counts the nb of common bytes of b from pIn
// and from pMatch.
// Note : this function presumes end of buffer followed by noisy guard band.
// orochi: it stops at the end of the guard band if that is not noisy enough.
func zdict_count(b []byte, pIn, pMatch int) uint32 {
	pStart := pIn
	for max(pIn, pMatch)+8 <= len(b) {
		diff := readLE64(b, pMatch) ^ readLE64(b, pIn)
		if diff != 0 {
			return uint32(pIn + nbCommonBytes(diff) - pStart)
		}
		pIn += 8
		pMatch += 8
	}
	for max(pIn, pMatch) < len(b) && b[pIn] == b[pMatch] {
		pIn++
		pMatch++
	}
	return uint32(pIn - pStart)
}

type dictItem struct {
	pos     uint32
	length  uint32
	savings uint32
}

const (
	LLIMIT         = 64 /* heuristic determined experimentally */
	MINMATCHLENGTH = 7  /* heuristic determined experimentally */
)

// zdict_analyzePos is ZDICT_analyzePos. suffix0 is the suffix array with one
// element before and one after it.
func zdict_analyzePos(doneMarks []bool, suffix0 []uint32, start uint32, b []byte, minRatio uint32) dictItem {
	var lengthList, cumulLength, savings [LLIMIT]uint32
	suffix := func(i uint32) int { return int(suffix0[i+1]) }
	maxLength := uint32(LLIMIT)
	pos := suffix(start)
	end := start
	var solution dictItem

	/* init */
	doneMarks[pos] = true

	/* trivial repetition cases */
	if readLE16(b, pos+0) == readLE16(b, pos+2) ||
		readLE16(b, pos+1) == readLE16(b, pos+3) ||
		readLE16(b, pos+2) == readLE16(b, pos+4) {
		/* skip and mark segment */
		pattern16 := readLE16(b, pos+4)
		patternEnd := 6
		for readLE16(b, pos+patternEnd) == pattern16 {
			patternEnd += 2
		}
		if b[pos+patternEnd] == b[pos+patternEnd-1] {
			patternEnd++
		}
		for u := 1; u < patternEnd; u++ {
			doneMarks[pos+u] = true
		}
		return solution
	}

	/* look forward */
	for {
		end++
		if zdict_count(b, pos, suffix(end)) < MINMATCHLENGTH {
			break
		}
	}

	/* look backward */
	// suffix(start-1) of start 0 is suffix0[0], which leads into noise.
	for zdict_count(b, pos, int(suffix0[start])) >= MINMATCHLENGTH {
		start--
	}

	/* exit if not found a minimum nb of repetitions */
	if end-start < minRatio {
		for idx := start; idx < end; idx++ {
			doneMarks[suffix(idx)] = true
		}
		return solution
	}

	refinedStart := start
	refinedEnd := end

	for mml := MINMATCHLENGTH; ; mml++ {
		currentChar := byte(0)
		currentCount := uint32(0)
		currentID := refinedStart
		selectedCount := uint32(0)
		selectedID := currentID
		for id := refinedStart; id < refinedEnd; id++ {
			if c := b[suffix(id)+mml]; c != currentChar {
				if currentCount > selectedCount {
					selectedCount = currentCount
					selectedID = currentID
				}
				currentID = id
				currentChar = c
				currentCount = 0
			}
			currentCount++
		}
		if currentCount > selectedCount { /* for last */
			selectedCount = currentCount
			selectedID = currentID
		}

		if selectedCount < minRatio {
			break
		}
		refinedStart = selectedID
		refinedEnd = refinedStart + selectedCount
	}

	/* evaluate gain based on new dict */
	start = refinedStart
	pos = suffix(refinedStart)
	end = start

	/* look forward */
	for {
		end++
		length := min(zdict_count(b, pos, suffix(end)), LLIMIT-1)
		lengthList[length]++
		if length < MINMATCHLENGTH {
			break
		}
	}

	/* look backward */
	for length := uint32(MINMATCHLENGTH); length >= MINMATCHLENGTH && start > 0; {
		length = min(zdict_count(b, pos, suffix(start-1)), LLIMIT-1)
		lengthList[length]++
		if length >= MINMATCHLENGTH {
			start--
		}
	}

	/* largest useful length */
	cumulLength[maxLength-1] = lengthList[maxLength-1]
	for i := int(maxLength - 2); i >= 0; i-- {
		cumulLength[i] = cumulLength[i+1] + lengthList[i]
	}

	u := uint32(LLIMIT - 1)
	for ; u >= MINMATCHLENGTH; u-- {
		if cumulLength[u] >= minRatio {
			break
		}
	}
	maxLength = u

	/* reduce maxLength in case of final into repetitive data */
	l := int(maxLength)
	c := b[pos+l-1]
	for pos+l-2 >= 0 && b[pos+l-2] == c {
		l--
	}
	if l < MINMATCHLENGTH {
		return solution /* skip : no long-enough solution */
	}
	maxLength = uint32(l)

	/* calculate savings */
	savings[5] = 0
	for u := uint32(MINMATCHLENGTH); u <= maxLength; u++ {
		savings[u] = savings[u-1] + lengthList[u]*(u-3)
	}

	solution.pos = uint32(pos)
	solution.length = maxLength
	solution.savings = savings[maxLength]

	/* mark positions done */
	for id := start; id < end; id++ {
		testedPos := suffix(id)
		length := solution.length
		if testedPos != pos {
			length = min(zdict_count(b, pos, testedPos), solution.length)
		}
		for p := testedPos; p < testedPos+int(length); p++ {
			doneMarks[p] = true
		}
	}

	return solution
}

// isIncluded reports whether the length bytes of b from in are also at
// container.
func isIncluded(b []byte, in, container, length int) bool {
	for u := 0; u < length; u++ { /* works because end of buffer is a noisy guard band */
		if b[in+u] != b[container+u] {
			return false
		}
	}
	return true
}

// zdict_tryMerge is ZDICT_tryMerge: it checks if dictItem can be merged, and
// does it if possible. It returns the id of destination elt, 0 if not merged.
func zdict_tryMerge(table []dictItem, elt dictItem, eltNbToSkip uint32, buf []byte) uint32 {
	tableSize := table[0].pos
	eltEnd := elt.pos + elt.length

	/* tail overlap */
	for u := uint32(1); u < tableSize; u++ {
		if u == eltNbToSkip {
			continue
		}
		if table[u].pos > elt.pos && table[u].pos <= eltEnd { /* overlap, existing > new */
			/* append */
			addedLength := table[u].pos - elt.pos
			table[u].length += addedLength
			table[u].pos = elt.pos
			table[u].savings += elt.savings * addedLength / elt.length /* rough approx */
			table[u].savings += elt.length / 8                         /* rough approx bonus */
			elt = table[u]
			/* sort : improve rank */
			for u > 1 && table[u-1].savings < elt.savings {
				table[u] = table[u-1]
				u--
			}
			table[u] = elt
			return u
		}
	}

	/* front overlap */
	for u := uint32(1); u < tableSize; u++ {
		if u == eltNbToSkip {
			continue
		}

		if table[u].pos+table[u].length >= elt.pos && table[u].pos < elt.pos { /* overlap, existing < new */
			/* append */
			addedLength := int32(eltEnd) - int32(table[u].pos+table[u].length) /* note: can be negative */
			table[u].savings += elt.length / 8                                 /* rough approx bonus */
			if addedLength > 0 {                                               /* otherwise, elt fully included into existing */
				table[u].length += uint32(addedLength)
				table[u].savings += elt.savings * uint32(addedLength) / elt.length /* rough approx */
			}
			/* sort : improve rank */
			elt = table[u]
			for u > 1 && table[u-1].savings < elt.savings {
				table[u] = table[u-1]
				u--
			}
			table[u] = elt
			return u
		}

		if readLE64(buf, int(table[u].pos)) == readLE64(buf, int(elt.pos)+1) {
			if isIncluded(buf, int(table[u].pos), int(elt.pos)+1, int(table[u].length)) {
				// MAX of the unsigned difference and 1, as in C.
				addedLength := max(elt.length-table[u].length, 1)
				table[u].pos = elt.pos
				table[u].savings += uint32(uint64(elt.savings) * uint64(addedLength) / uint64(elt.length))
				table[u].length = min(elt.length, table[u].length+1)
				return u
			}
		}
	}

	return 0
}

func zdict_removeDictItem(table []dictItem, id uint32) {
	/* convention : table[0].pos stores nb of elts */
	max := table[0].pos
	if id == 0 {
		return /* protection, should never happen */
	}
	copy(table[id:max-1], table[id+1:max])
	table[0].pos--
}

func zdict_insertDictItem(table []dictItem, elt dictItem, buffer []byte) {
	/* merge if possible */
	mergeId := zdict_tryMerge(table, elt, 0, buffer)
	if mergeId != 0 {
		newMerge := uint32(1)
		for newMerge != 0 {
			newMerge = zdict_tryMerge(table, table[mergeId], mergeId, buffer)
			if newMerge != 0 {
				zdict_removeDictItem(table, mergeId)
			}
			mergeId = newMerge
		}
		return
	}

	/* insert */
	nextElt := min(table[0].pos, uint32(len(table))-1)
	current := nextElt - 1
	for table[current].savings < elt.savings {
		table[current+1] = table[current]
		current--
	}
	table[current+1] = elt
	table[0].pos = nextElt + 1
}

func zdict_dictSize(dictList []dictItem) uint32 {
	dictSize := uint32(0)
	for _, item := range dictList[1:dictList[0].pos] {
		dictSize += item.length
	}
	return dictSize
}

// zdict_trainBuffer_legacy is ZDICT_trainBuffer_legacy. buffer holds
// bufferSize bytes of samples and a noisy guard band.
func zdict_trainBuffer_legacy(dictList []dictItem, buffer []byte, bufferSize int, fileSizes []int, minRatio uint32) ErrorCode {
	minRatio = max(minRatio, MINRATIO)

	/* limit sample set size (divsufsort limitation)*/
	for nbFiles := len(fileSizes); bufferSize > ZDICT_MAX_SAMPLES_SIZE; {
		nbFiles--
		bufferSize -= fileSizes[nbFiles]
	}

	/* sort */
	sorted := make([]int32, bufferSize)
	if divsufsort(buffer[:bufferSize], sorted) != 0 {
		return Error_GENERIC
	}
	suffix0 := make([]uint32, bufferSize+2)
	suffix0[0] = uint32(bufferSize)            /* leads into noise */
	suffix0[bufferSize+1] = uint32(bufferSize) /* leads into noise */
	/* build reverse suffix sort */
	reverseSuffix := make([]uint32, bufferSize)
	for pos, s := range sorted {
		suffix0[pos+1] = uint32(s)
		reverseSuffix[s] = uint32(pos)
	}
	doneMarks := make([]bool, bufferSize+NOISELENGTH) /* + for overflow security */

	for cursor := 0; cursor < bufferSize; {
		if doneMarks[cursor] {
			cursor++
			continue
		}
		solution := zdict_analyzePos(doneMarks, suffix0, reverseSuffix[cursor], buffer, minRatio)
		if solution.length == 0 {
			cursor++
			continue
		}
		zdict_insertDictItem(dictList, solution, buffer)
		cursor += int(solution.length)
	}
	return 0
}

func zdict_fillNoise(buffer []byte) {
	const prime1 uint32 = 2654435761
	const prime2 uint32 = 2246822519
	acc := prime1
	for p := range buffer {
		acc *= prime2
		buffer[p] = byte(acc >> 21)
	}
}

const MAXREPOFFSET = 1024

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

// finalizeDictionary is ZDICT_finalizeDictionary. customDictContent may be a
// part of dictBuffer. It returns the size of the dictionary at the start of
// dictBuffer.
func finalizeDictionary(dictBuffer, customDictContent, samples []byte, samplesSizes []int, params Params) (int, ErrorCode) {
	const HBUFFSIZE = 256 /* should prove large enough for all entropy headers */
	var header [HBUFFSIZE]byte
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

// addEntropyTablesFromBuffer_advanced is
// ZDICT_addEntropyTablesFromBuffer_advanced. The content of the dictionary is
// the last dictContentSize bytes of dictBuffer.
func addEntropyTablesFromBuffer_advanced(dictBuffer []byte, dictContentSize int, samples []byte, samplesSizes []int, params Params) (int, ErrorCode) {
	compressionLevel := params.CompressionLevel
	if compressionLevel == 0 {
		compressionLevel = CLEVEL_DEFAULT
	}
	hSize := 8
	content := dictBuffer[len(dictBuffer)-dictContentSize:]

	/* calculate entropy tables */
	eSize, err := zdict_analyzeEntropy(dictBuffer[hSize:], compressionLevel, samples, samplesSizes, content)
	if err != 0 {
		return 0, err
	}
	hSize += eSize

	/* add dictionary header (after entropy tables) */
	writeLE32(dictBuffer, 0, MAGIC_DICTIONARY)
	writeLE32(dictBuffer, 4, zdict_dictID(content, params))

	if hSize+dictContentSize < len(dictBuffer) {
		copy(dictBuffer[hSize:], content)
	}
	return min(len(dictBuffer), hSize+dictContentSize), 0
}

// trainFromBuffer_unsafe_legacy is ZDICT_trainFromBuffer_unsafe_legacy.
// samples holds samplesBuffSize bytes of samples and a noisy guard band.
func trainFromBuffer_unsafe_legacy(dictBuffer, samples []byte, samplesBuffSize int, samplesSizes []int, params zdict_legacy_params) (int, ErrorCode) {
	dictListSize := max(DICTLISTSIZE_DEFAULT, len(samplesSizes), len(dictBuffer)/16)
	selectivity := params.selectivityLevel
	if selectivity == 0 {
		selectivity = g_selectivity_default
	}
	minRep := uint32(MINRATIO)
	if selectivity <= 30 {
		minRep = uint32(len(samplesSizes)) >> selectivity
	}
	targetDictSize := len(dictBuffer)

	/* checks */
	if len(dictBuffer) < DICTSIZE_MIN {
		return 0, Error_dstSize_tooSmall /* requested dictionary size is too small */
	}
	if samplesBuffSize < ZDICT_MIN_SAMPLES_SIZE {
		return 0, Error_dictionaryCreation_failed /* not enough source to create dictionary */
	}

	/* init */
	dictList := make([]dictItem, dictListSize)
	dictList[0] = dictItem{pos: 1, length: 0, savings: 1<<32 - 1} // ZDICT_initDictItem

	/* build dictionary */
	zdict_trainBuffer_legacy(dictList, samples, samplesBuffSize, samplesSizes, minRep)

	/* create dictionary */
	dictContentSize := int(zdict_dictSize(dictList))
	if dictContentSize < CONTENTSIZE_MIN {
		return 0, Error_dictionaryCreation_failed /* dictionary content too small */
	}

	/* limit dictionary size */
	max := dictList[0].pos /* convention : nb of useful elts within dictList */
	currentSize := 0
	n := uint32(1)
	for ; n < max; n++ {
		if currentSize+int(dictList[n].length) > targetDictSize {
			break
		}
		currentSize += int(dictList[n].length)
	}
	dictList[0].pos = n
	dictContentSize = currentSize

	/* build dict content */
	ptr := len(dictBuffer)
	for _, item := range dictList[1:n] {
		ptr -= int(item.length)
		copy(dictBuffer[ptr:], samples[item.pos:item.pos+item.length])
	}

	return addEntropyTablesFromBuffer_advanced(dictBuffer, dictContentSize, samples, samplesSizes, params.zParams)
}

// trainFromBuffer_legacy is ZDICT_trainFromBuffer_legacy.
// issue : samplesBuffer need to be followed by a noisy guard band.
// work around : duplicate the buffer, and add the noise
func trainFromBuffer_legacy(dictBuffer, samples []byte, samplesSizes []int, params zdict_legacy_params) (int, ErrorCode) {
	sBuffSize := COVER_sum(samplesSizes)
	if sBuffSize < ZDICT_MIN_SAMPLES_SIZE {
		return 0, 0 /* not enough content => no dictionary */
	}

	newBuff := make([]byte, sBuffSize+NOISELENGTH)
	copy(newBuff, samples[:sBuffSize])
	zdict_fillNoise(newBuff[sBuffSize:]) /* guard band, for end of buffer condition */

	return trainFromBuffer_unsafe_legacy(dictBuffer, newBuff, sBuffSize, samplesSizes, params)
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
