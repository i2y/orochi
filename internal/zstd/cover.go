// Go translation of zstd 1.6.0's lib/dictBuilder/cover.c and
// lib/dictBuilder/cover.h.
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
// so is the thread pool: the parameter nbThreads, which CPython does not set,
// is not there, and COVER_best_t needs no lock. Allocations do not fail, and
// the garbage collector frees them.

package zstd

import (
	"bytes"
	"cmp"
	"math"
	"slices"
	"sort"
)

/* *****************************************************************************
 * Constructs a dictionary using a heuristic based on the following paper:
 *
 * Liao, Petri, Moffat, Wirth
 * Effective Construction of Relative Lempel-Ziv Dictionaries
 * Published in WWW 2016.
 *
 * Adapted from code originally written by Giuseppe Ottaviano.
 ******************************************************************************/

// ZDICT_cover_params_t of zdict.h.
type zdict_cover_params struct {
	k                       uint32 // segment size: 0 < k, reasonable range [16, 2048+]
	d                       uint32 // dmer size: 0 < d <= k, reasonable range [6, 16]
	steps                   uint32 // number of steps, only used for optimization: 0 means default (40)
	splitPoint              float64
	shrinkDict              bool
	shrinkDictMaxRegression uint32
	zParams                 Params
}

/*-*************************************
*  Constants
***************************************/

// There are 32bit indexes used to ref samples, so limit samples size to 4GB.
const (
	COVER_MAX_SAMPLES_SIZE   = math.MaxUint32
	COVER_DEFAULT_SPLITPOINT = 1.0
)

/*-*************************************
*  cover.h
***************************************/

// COVER_best saves the best parameters and dictionary.
type COVER_best struct {
	dict           []byte
	parameters     zdict_cover_params
	compressedSize uint64
}

// COVER_segment is a range in the source as well as the score of the segment.
type COVER_segment struct {
	begin uint32
	end   uint32
	score uint32
}

// COVER_epoch_info holds the number of epochs and size of each epoch.
type COVER_epoch_info struct {
	num  uint32
	size uint32
}

// COVER_dictSelection is the result of the dictionary selection function. Its
// err is C's error code in totalCompressedSize.
type COVER_dictSelection struct {
	dictContent         []byte
	totalCompressedSize uint64
	err                 ErrorCode
}

/*-*************************************
* Hash table
***************************************
* A small specialized hash map for storing activeDmers.
* The map does not resize, so if it becomes full it will loop forever.
* Thus, the map must be large enough to store every value.
* The map implements linear probing and keeps its load less than 0.5.
 */

const MAP_EMPTY_VALUE = math.MaxUint32

type COVER_map_pair struct {
	key   uint32
	value uint32
}

type COVER_map struct {
	data     []COVER_map_pair
	sizeLog  uint32
	sizeMask uint32
}

// COVER_map_clear clears the map.
func COVER_map_clear(m *COVER_map) {
	for i := range m.data {
		m.data[i] = COVER_map_pair{MAP_EMPTY_VALUE, MAP_EMPTY_VALUE}
	}
}

// COVER_map_init initializes a map of the given size. The map is only
// guaranteed to be large enough to hold size elements.
func COVER_map_init(m *COVER_map, size uint32) {
	m.sizeLog = highbit32(size) + 2
	m.sizeMask = 1<<m.sizeLog - 1
	m.data = make([]COVER_map_pair, 1<<m.sizeLog)
	COVER_map_clear(m)
}

const COVER_prime4bytes uint32 = 2654435761

// COVER_map_hash is the internal hash function.
func COVER_map_hash(m *COVER_map, key uint32) uint32 {
	return (key * COVER_prime4bytes) >> (32 - m.sizeLog)
}

// COVER_map_index returns the index that a key should be placed into.
func COVER_map_index(m *COVER_map, key uint32) uint32 {
	for i := COVER_map_hash(m, key); ; i = (i + 1) & m.sizeMask {
		pos := &m.data[i]
		if pos.value == MAP_EMPTY_VALUE {
			return i
		}
		if pos.key == key {
			return i
		}
	}
}

// COVER_map_at returns the pointer to the value for key.
// If key is not in the map, it is inserted and the value is set to 0.
// The map must not be full.
func COVER_map_at(m *COVER_map, key uint32) *uint32 {
	pos := &m.data[COVER_map_index(m, key)]
	if pos.value == MAP_EMPTY_VALUE {
		pos.key = key
		pos.value = 0
	}
	return &pos.value
}

// COVER_map_remove deletes key from the map if present.
func COVER_map_remove(m *COVER_map, key uint32) {
	i := COVER_map_index(m, key)
	del := &m.data[i]
	shift := uint32(1)
	if del.value == MAP_EMPTY_VALUE {
		return
	}
	for i = (i + 1) & m.sizeMask; ; i = (i + 1) & m.sizeMask {
		pos := &m.data[i]
		/* If the position is empty we are done */
		if pos.value == MAP_EMPTY_VALUE {
			del.value = MAP_EMPTY_VALUE
			return
		}
		/* If pos can be moved to del do so */
		if (i-COVER_map_hash(m, pos.key))&m.sizeMask >= shift {
			del.key = pos.key
			del.value = pos.value
			del = pos
			shift = 1
		} else {
			shift++
		}
	}
}

/*-*************************************
* Context
***************************************/

type COVER_ctx struct {
	samples        []byte
	offsets        []int
	samplesSizes   []int
	nbTrainSamples int
	nbTestSamples  int
	suffix         []uint32
	freqs          []uint32
	dmerAt         []uint32
	d              uint32
}

/*-*************************************
*  Helper functions
***************************************/

// COVER_sum returns the sum of the sample sizes.
func COVER_sum(samplesSizes []int) int {
	sum := 0
	for _, size := range samplesSizes {
		sum += size
	}
	return sum
}

// COVER_cmp returns a negative number if the dmer at lp is less than the dmer
// at rp, 0 if they are equal and a positive number otherwise.
func COVER_cmp(ctx *COVER_ctx, lp, rp uint32) int {
	d := int(ctx.d)
	return bytes.Compare(ctx.samples[lp:][:d], ctx.samples[rp:][:d])
}

// COVER_cmp8 is a faster version for d <= 8.
func COVER_cmp8(ctx *COVER_ctx, lp, rp uint32) int {
	mask := ^uint64(0) >> (64 - 8*ctx.d)
	lhs := readLE64(ctx.samples, int(lp)) & mask
	rhs := readLE64(ctx.samples, int(rp)) & mask
	return cmp.Compare(lhs, rhs)
}

// COVER_stableSort is stableSort with COVER_strict_cmp and COVER_strict_cmp8:
// ties are broken by the position, so the order is total and the kind of sort
// does not matter.
func COVER_stableSort(ctx *COVER_ctx) {
	cover_cmp := COVER_cmp
	if ctx.d <= 8 {
		cover_cmp = COVER_cmp8
	}
	slices.SortFunc(ctx.suffix, func(lp, rp uint32) int {
		if result := cover_cmp(ctx, lp, rp); result != 0 {
			return result
		}
		return cmp.Compare(lp, rp)
	})
}

// COVER_groupBy groups the sorted suffixes into groups with equivalent values
// and calls COVER_group for each group.
func COVER_groupBy(ctx *COVER_ctx) {
	cover_cmp := COVER_cmp
	if ctx.d <= 8 {
		cover_cmp = COVER_cmp8
	}
	count := len(ctx.suffix)
	for ptr := 0; ptr < count; {
		grpEnd := ptr + 1
		for grpEnd < count && cover_cmp(ctx, ctx.suffix[ptr], ctx.suffix[grpEnd]) == 0 {
			grpEnd++
		}
		COVER_group(ctx, ptr, grpEnd)
		ptr = grpEnd
	}
}

/*-*************************************
*  Cover functions
***************************************/

// COVER_group is called on each group of positions with the same dmer.
// Counts the frequency of each dmer and saves it in the suffix array.
// Fills ctx.dmerAt.
func COVER_group(ctx *COVER_ctx, group, groupEnd int) {
	/* The dmerId is how we will reference this dmer.
	 * This allows us to map the whole dmer space to a much smaller space, the
	 * size of the suffix array.
	 */
	dmerId := uint32(group)
	/* Count the number of samples this dmer shows up in */
	freq := uint32(0)
	/* Details */
	offsets := ctx.offsets[:len(ctx.samplesSizes)]
	/* Once the position >= curSampleEnd this occurrence of the dmer is in a
	 * different sample than the last.
	 */
	curSampleEnd := ctx.offsets[0]
	for grpPtr := group; grpPtr != groupEnd; grpPtr++ {
		pos := ctx.suffix[grpPtr]
		/* Save the dmerId for this position so we can get back to it. */
		ctx.dmerAt[pos] = dmerId
		/* Dictionaries only help for the first reference to the dmer.
		 * After that zstd can reference the match from the previous reference.
		 * So only count each dmer once for each sample it is in.
		 */
		if int(pos) < curSampleEnd {
			continue
		}
		freq++
		/* Binary search to find the end of the sample the position is in.
		 * In the common case that grpPtr + 1 == groupEnd we can skip the binary
		 * search because the loop is over.
		 */
		if grpPtr+1 != groupEnd {
			// COVER_lower_bound. orochi: where C finds no offset that is not
			// less, it reads the one after the last, the total size.
			i := sort.SearchInts(offsets, int(pos))
			curSampleEnd = ctx.offsets[len(ctx.samplesSizes)-len(offsets)+i]
			offsets = offsets[min(i+1, len(offsets)):]
		}
	}
	/* At this point we are never going to look at this segment of the suffix
	 * array again.  We take advantage of this fact to save memory.
	 * We store the frequency of the dmer in the first position of the group,
	 * which is dmerId.
	 */
	ctx.suffix[dmerId] = freq
}

// COVER_selectSegment selects the best segment in an epoch.
// Segments of are scored according to the function:
//
// Let F(d) be the frequency of dmer d.
// Let S_i be the dmer at position i of segment S which has length k.
//
//	Score(S) = F(S_1) + F(S_2) + ... + F(S_{k-d+1})
//
// Once the dmer d is in the dictionary we set F(d) = 0.
func COVER_selectSegment(ctx *COVER_ctx, freqs []uint32, activeDmers *COVER_map,
	begin, end uint32, parameters *zdict_cover_params) COVER_segment {
	/* Constants */
	dmersInK := parameters.k - parameters.d + 1
	/* Try each segment (activeSegment) and save the best (bestSegment) */
	var bestSegment COVER_segment
	/* Reset the activeDmers in the segment */
	COVER_map_clear(activeDmers)
	/* The activeSegment starts at the beginning of the epoch. */
	activeSegment := COVER_segment{begin: begin, end: begin}
	/* Slide the activeSegment through the whole epoch.
	 * Save the best segment in bestSegment.
	 */
	for activeSegment.end < end {
		/* The dmerId for the dmer at the next position */
		newDmer := ctx.dmerAt[activeSegment.end]
		/* The entry in activeDmers for this dmerId */
		newDmerOcc := COVER_map_at(activeDmers, newDmer)
		/* If the dmer isn't already present in the segment add its score. */
		if *newDmerOcc == 0 {
			/* The paper suggest using the L-0.5 norm, but experiments show that it
			 * doesn't help.
			 */
			activeSegment.score += freqs[newDmer]
		}
		/* Add the dmer to the segment */
		activeSegment.end++
		*newDmerOcc++

		/* If the window is now too large, drop the first position */
		if activeSegment.end-activeSegment.begin == dmersInK+1 {
			delDmer := ctx.dmerAt[activeSegment.begin]
			delDmerOcc := COVER_map_at(activeDmers, delDmer)
			activeSegment.begin++
			*delDmerOcc--
			/* If this is the last occurrence of the dmer, subtract its score */
			if *delDmerOcc == 0 {
				COVER_map_remove(activeDmers, delDmer)
				activeSegment.score -= freqs[delDmer]
			}
		}

		/* If this segment is the best so far save it */
		if activeSegment.score > bestSegment.score {
			bestSegment = activeSegment
		}
	}
	/* Trim off the zero frequency head and tail from the segment. */
	newBegin := bestSegment.end
	newEnd := bestSegment.begin
	for pos := bestSegment.begin; pos != bestSegment.end; pos++ {
		if freqs[ctx.dmerAt[pos]] != 0 {
			newBegin = min(newBegin, pos)
			newEnd = pos + 1
		}
	}
	bestSegment.begin = newBegin
	bestSegment.end = newEnd
	/* Zero out the frequency of each dmer covered by the chosen segment. */
	for pos := bestSegment.begin; pos != bestSegment.end; pos++ {
		freqs[ctx.dmerAt[pos]] = 0
	}
	return bestSegment
}

// COVER_checkParameters checks the validity of the parameters.
func COVER_checkParameters(parameters *zdict_cover_params, maxDictSize int) bool {
	/* k and d are required parameters */
	if parameters.d == 0 || parameters.k == 0 {
		return false
	}
	/* k <= maxDictSize */
	if int(parameters.k) > maxDictSize {
		return false
	}
	/* d <= k */
	if parameters.d > parameters.k {
		return false
	}
	/* 0 < splitPoint <= 1 */
	if parameters.splitPoint <= 0 || parameters.splitPoint > 1 {
		return false
	}
	return true
}

// COVER_ctx_init prepares a context for dictionary building.
// The context is only dependent on the parameter d and can be used multiple
// times.
func COVER_ctx_init(samples []byte, samplesSizes []int, d uint32, splitPoint float64) (*COVER_ctx, ErrorCode) {
	nbSamples := len(samplesSizes)
	totalSamplesSize := COVER_sum(samplesSizes)
	/* Split samples into testing and training sets */
	nbTrainSamples := nbSamples
	nbTestSamples := nbSamples
	trainingSamplesSize := totalSamplesSize
	if splitPoint < 1.0 {
		nbTrainSamples = int(uint32(float64(nbSamples) * splitPoint))
		nbTestSamples = nbSamples - nbTrainSamples
		trainingSamplesSize = COVER_sum(samplesSizes[:nbTrainSamples])
	}
	readLength := max(int(d), 8)
	/* Checks */
	if totalSamplesSize < readLength || totalSamplesSize >= COVER_MAX_SAMPLES_SIZE {
		return nil, Error_srcSize_wrong
	}
	/* The training set must be large enough for the partial suffix array */
	if trainingSamplesSize < readLength {
		return nil, Error_srcSize_wrong
	}
	/* Check if there are at least 5 training samples */
	if nbTrainSamples < 5 {
		return nil, Error_srcSize_wrong
	}
	/* Check if there's testing sample */
	if nbTestSamples < 1 {
		return nil, Error_srcSize_wrong
	}
	ctx := &COVER_ctx{
		samples:        samples,
		samplesSizes:   samplesSizes,
		nbTrainSamples: nbTrainSamples,
		nbTestSamples:  nbTestSamples,
		d:              d,
	}
	/* Partial suffix array */
	suffixSize := trainingSamplesSize - readLength + 1
	ctx.suffix = make([]uint32, suffixSize)
	/* Maps index to the dmerID */
	ctx.dmerAt = make([]uint32, suffixSize)
	/* The offsets of each file */
	ctx.offsets = COVER_offsets(samplesSizes)

	/* suffix is a partial suffix array.
	 * It only sorts suffixes by their first parameters.d bytes.
	 * Ties are broken by position, so each group is sorted by input position.
	 */
	for i := range ctx.suffix {
		ctx.suffix[i] = uint32(i)
	}
	COVER_stableSort(ctx)
	/* For each dmer group (group of positions with the same first d bytes):
	 * 1. For each position we set dmerAt[position] = dmerID.  The dmerID is
	 *    (groupBeginPtr - suffix).  This allows us to go from position to
	 *    dmerID so we can look up values in freq.
	 * 2. We calculate how many samples the dmer occurs in and save it in
	 *    freqs[dmerId].
	 */
	COVER_groupBy(ctx)
	ctx.freqs = ctx.suffix
	ctx.suffix = nil
	return ctx, 0
}

// COVER_offsets returns the start of each sample, and the end of the last.
func COVER_offsets(samplesSizes []int) []int {
	offsets := make([]int, len(samplesSizes)+1)
	for i, size := range samplesSizes {
		offsets[i+1] = offsets[i] + size
	}
	return offsets
}

// COVER_computeEpochs computes the number of epochs and the size of each epoch.
// We will make sure that each epoch gets at least 10 * k bytes.
//
// The COVER algorithms divide the data up into epochs of equal size and
// select one segment from each epoch.
//
// maxDictSize is the maximum allowed dictionary size, nbDmers the number of
// dmers we are training on, k the parameter k (segment size) and passes the
// target number of passes over the dmer corpus. More passes means a better
// dictionary.
func COVER_computeEpochs(maxDictSize, nbDmers, k, passes uint32) COVER_epoch_info {
	minEpochSize := k * 10
	var epochs COVER_epoch_info
	epochs.num = max(1, maxDictSize/k/passes)
	epochs.size = nbDmers / epochs.num
	if epochs.size >= minEpochSize {
		return epochs
	}
	epochs.size = min(minEpochSize, nbDmers)
	epochs.num = nbDmers / epochs.size
	return epochs
}

// COVER_buildDictionary builds the dictionary from the prepared context. It
// returns the index of its first byte in dict, which is filled from the back.
func COVER_buildDictionary(ctx *COVER_ctx, freqs []uint32, activeDmers *COVER_map,
	dict []byte, parameters *zdict_cover_params) int {
	tail := len(dict)
	/* Divide the data into epochs. We will select one segment from each epoch. */
	epochs := COVER_computeEpochs(uint32(len(dict)), uint32(len(freqs)), parameters.k, 4)
	maxZeroScoreRun := max(10, min(100, epochs.num>>3))
	zeroScoreRun := uint32(0)
	/* Loop through the epochs until there are no more segments or the dictionary
	 * is full.
	 */
	for epoch := uint32(0); tail > 0; epoch = (epoch + 1) % epochs.num {
		epochBegin := epoch * epochs.size
		epochEnd := epochBegin + epochs.size
		/* Select a segment */
		segment := COVER_selectSegment(ctx, freqs, activeDmers, epochBegin, epochEnd, parameters)
		/* If the segment covers no dmers, then we are out of content.
		 * There may be new content in other epochs, for continue for some time.
		 */
		if segment.score == 0 {
			zeroScoreRun++
			if zeroScoreRun >= maxZeroScoreRun {
				break
			}
			continue
		}
		zeroScoreRun = 0
		/* Trim the segment if necessary and if it is too small then we are done */
		segmentSize := min(int(segment.end-segment.begin+parameters.d-1), tail)
		if segmentSize < int(parameters.d) {
			break
		}
		/* We fill the dictionary from the back to allow the best segments to be
		 * referenced with the smallest offsets.
		 */
		tail -= segmentSize
		copy(dict[tail:tail+segmentSize], ctx.samples[segment.begin:])
	}
	return tail
}

// trainFromBuffer_cover is ZDICT_trainFromBuffer_cover. It returns the size of
// the dictionary at the start of dictBuffer.
func trainFromBuffer_cover(dictBuffer, samples []byte, samplesSizes []int, parameters zdict_cover_params) (int, ErrorCode) {
	parameters.splitPoint = 1.0
	/* Checks */
	if !COVER_checkParameters(&parameters, len(dictBuffer)) {
		return 0, Error_parameter_outOfBound
	}
	if len(samplesSizes) == 0 {
		return 0, Error_srcSize_wrong
	}
	if len(dictBuffer) < DICTSIZE_MIN {
		return 0, Error_dstSize_tooSmall
	}
	/* Initialize context and activeDmers */
	ctx, err := COVER_ctx_init(samples, samplesSizes, parameters.d, parameters.splitPoint)
	if err != 0 {
		return 0, err
	}
	var activeDmers COVER_map
	COVER_map_init(&activeDmers, parameters.k-parameters.d+1)

	tail := COVER_buildDictionary(ctx, ctx.freqs, &activeDmers, dictBuffer, &parameters)
	return finalizeDictionary(dictBuffer, dictBuffer[tail:], samples, samplesSizes, parameters.zParams)
}

// COVER_checkTotalCompressedSize checks the total compressed size of a
// dictionary.
func COVER_checkTotalCompressedSize(parameters *zdict_cover_params, samplesSizes []int, samples []byte,
	offsets []int, nbTrainSamples int, dict []byte) (uint64, ErrorCode) {
	first := 0
	if parameters.splitPoint < 1.0 {
		first = nbTrainSamples
	}
	/* Allocate dst with enough space to compress the maximum sized sample */
	maxSampleSize := 0
	for _, size := range samplesSizes[first:] {
		maxSampleSize = max(maxSampleSize, size)
	}
	dst := make([]byte, CompressBound(maxSampleSize))
	/* Create the cctx and cdict */
	cctx := CreateCCtx()
	cdict := CreateCDict(dict, parameters.zParams.CompressionLevel)
	if cdict == nil {
		return 0, Error_GENERIC
	}
	/* Compress each sample and sum their sizes (or error) */
	totalCompressedSize := uint64(len(dict))
	for i := first; i < len(samplesSizes); i++ {
		size, err := cctx.compress_usingCDict(dst, samples[offsets[i]:offsets[i+1]], cdict)
		if err != 0 {
			return 0, err
		}
		totalCompressedSize += uint64(size)
	}
	return totalCompressedSize, 0
}

// COVER_best_init initializes the COVER_best.
func COVER_best_init(best *COVER_best) {
	*best = COVER_best{compressedSize: math.MaxUint64}
}

// COVER_best_finish is called when a set of parameters has been tried, both on
// error or success. If this dictionary is the best so far save it and its
// parameters.
func COVER_best_finish(best *COVER_best, parameters *zdict_cover_params, selection COVER_dictSelection) {
	/* If the new dictionary is better */
	if selection.err == 0 && selection.totalCompressedSize < best.compressedSize {
		/* Save the dictionary, parameters, and size */
		best.dict = selection.dictContent
		best.parameters = *parameters
		best.compressedSize = selection.totalCompressedSize
	}
}

// COVER_dictSelectionError is a COVER_dictSelection with an error.
func COVER_dictSelectionError(err ErrorCode) COVER_dictSelection {
	return COVER_dictSelection{err: err}
}

// COVER_selectDict finalizes the dictionary and selects one based on whether
// or not the shrink-dict flag was enabled. If enabled the dictionary used is
// the smallest dictionary within a specified regression of the compressed size
// from the largest dictionary.
func COVER_selectDict(customDictContent []byte, dictBufferCapacity int, samples []byte, samplesSizes []int,
	nbFinalizeSamples, nbCheckSamples int, params *zdict_cover_params, offsets []int) COVER_dictSelection {
	regressionTolerance := float64(params.shrinkDictMaxRegression)/100.0 + 1.00

	/* Initial dictionary size and compressed size */
	largestDictbuffer := make([]byte, dictBufferCapacity)
	largestDict, err := finalizeDictionary(largestDictbuffer, customDictContent,
		samples, samplesSizes[:nbFinalizeSamples], params.zParams)
	if err != 0 {
		return COVER_dictSelectionError(err)
	}
	largestDictbuffer = largestDictbuffer[:largestDict]

	totalCompressedSize, err := COVER_checkTotalCompressedSize(params, samplesSizes,
		samples, offsets, nbCheckSamples, largestDictbuffer)
	if err != 0 {
		return COVER_dictSelectionError(err)
	}

	largest := COVER_dictSelection{dictContent: largestDictbuffer, totalCompressedSize: totalCompressedSize}
	if !params.shrinkDict {
		return largest
	}

	candidateDictBuffer := make([]byte, dictBufferCapacity)
	for candidateContentSize := DICTSIZE_MIN; candidateContentSize < len(customDictContent); candidateContentSize *= 2 {
		candidateDict, err := finalizeDictionary(candidateDictBuffer,
			customDictContent[len(customDictContent)-candidateContentSize:],
			samples, samplesSizes[:nbFinalizeSamples], params.zParams)
		if err != 0 {
			return COVER_dictSelectionError(err)
		}

		totalCompressedSize, err = COVER_checkTotalCompressedSize(params, samplesSizes,
			samples, offsets, nbCheckSamples, candidateDictBuffer[:candidateDict])
		if err != 0 {
			return COVER_dictSelectionError(err)
		}

		if float64(totalCompressedSize) <= float64(largest.totalCompressedSize)*regressionTolerance {
			return COVER_dictSelection{dictContent: candidateDictBuffer[:candidateDict], totalCompressedSize: totalCompressedSize}
		}
	}
	return largest
}

// COVER_tryParameters tries a set of parameters and updates the COVER_best
// with the results.
func COVER_tryParameters(ctx *COVER_ctx, best *COVER_best, dictBufferCapacity int, parameters *zdict_cover_params) {
	/* Allocate space for hash table, dict, and freqs */
	var activeDmers COVER_map
	COVER_map_init(&activeDmers, parameters.k-parameters.d+1)
	dict := make([]byte, dictBufferCapacity)
	/* Copy the frequencies because we need to modify them */
	freqs := slices.Clone(ctx.freqs)
	/* Build the dictionary */
	tail := COVER_buildDictionary(ctx, freqs, &activeDmers, dict, parameters)
	selection := COVER_selectDict(dict[tail:], dictBufferCapacity, ctx.samples, ctx.samplesSizes,
		ctx.nbTrainSamples, ctx.nbTrainSamples, parameters, ctx.offsets)
	COVER_best_finish(best, parameters, selection)
}

// optimizeTrainFromBuffer_cover is ZDICT_optimizeTrainFromBuffer_cover. It
// stores the parameters that it selects in parameters.
func optimizeTrainFromBuffer_cover(dictBuffer, samples []byte, samplesSizes []int, parameters *zdict_cover_params) (int, ErrorCode) {
	/* constants */
	splitPoint := parameters.splitPoint
	if splitPoint <= 0.0 {
		splitPoint = COVER_DEFAULT_SPLITPOINT
	}
	kMinD, kMaxD := parameters.d, parameters.d
	if parameters.d == 0 {
		kMinD, kMaxD = 6, 8
	}
	kMinK, kMaxK := parameters.k, parameters.k
	if parameters.k == 0 {
		kMinK, kMaxK = 50, 2000
	}
	kSteps := parameters.steps
	if kSteps == 0 {
		kSteps = 40
	}

	/* Checks */
	if splitPoint <= 0 || splitPoint > 1 {
		return 0, Error_parameter_outOfBound
	}
	if kMinK < kMaxD || kMaxK < kMinK {
		return 0, Error_parameter_outOfBound
	}
	if len(samplesSizes) == 0 {
		return 0, Error_srcSize_wrong
	}
	if len(dictBuffer) < DICTSIZE_MIN {
		return 0, Error_dstSize_tooSmall
	}
	kStepSize := max((kMaxK-kMinK)/kSteps, 1)
	/* Initialization */
	var best COVER_best
	COVER_best_init(&best)
	/* Loop through d first because each new value needs a new context */
	for d := kMinD; d <= kMaxD; d += 2 {
		/* Initialize the context for this value of d */
		ctx, err := COVER_ctx_init(samples, samplesSizes, d, splitPoint)
		if err != 0 {
			return 0, err
		}
		/* Loop through k reusing the same context */
		for k := kMinK; k <= kMaxK; k += kStepSize {
			/* Prepare the arguments */
			data := *parameters
			data.k = k
			data.d = d
			data.splitPoint = splitPoint
			data.steps = kSteps
			data.shrinkDict = false
			/* Check the parameters */
			if !COVER_checkParameters(&data, len(dictBuffer)) {
				continue
			}
			COVER_tryParameters(ctx, &best, len(dictBuffer), &data)
		}
	}
	/* Fill the output buffer and parameters with output of the best parameters */
	if best.dict == nil {
		return 0, Error_GENERIC
	}
	*parameters = best.parameters
	return copy(dictBuffer, best.dict), 0
}
