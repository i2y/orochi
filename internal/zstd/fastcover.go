// Go translation of zstd 1.6.0's lib/dictBuilder/fastcover.c.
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
// orochi: as in cover.go, the messages for the console and the thread pool are
// left out.

package zstd

import (
	"math"
	"slices"

	"github.com/i2y/orochi/internal/bigarray"
)

// zdict_fastCover_params is ZDICT_fastCover_params_t of zdict.h.
type zdict_fastCover_params struct {
	k                       uint32 // segment size: 0 < k, reasonable range [16, 2048+]
	d                       uint32 // dmer size: 0 < d <= k, reasonable range [6, 16]
	f                       uint32 // log of size of frequency array: 0 < f <= 31, 0 means default (20)
	steps                   uint32 // number of steps, only used for optimization: 0 means default (40)
	splitPoint              float64
	accel                   uint32 // acceleration level: 0 < accel <= 10, 0 means default (1)
	shrinkDict              bool
	shrinkDictMaxRegression uint32
	zParams                 Params
}

/*-*************************************
*  Constants
***************************************/

// There are 32bit indexes used to ref samples, so limit samples size to 4GB.
const (
	FASTCOVER_MAX_SAMPLES_SIZE   = math.MaxUint32
	FASTCOVER_MAX_F              = 31
	FASTCOVER_MAX_ACCEL          = 10
	FASTCOVER_DEFAULT_SPLITPOINT = 0.75
	DEFAULT_F                    = 20
	DEFAULT_ACCEL                = 1
)

/*-*************************************
* Hash Functions
***************************************/

// FASTCOVER_hashPtrToIndex hashes the d-byte value at index i of p and mod 2^f
// into the frequency vector.
func FASTCOVER_hashPtrToIndex(p []byte, i uint32, f, d uint32) uint64 {
	if d == 6 {
		return uint64(hash6(readLE64(p, int(i)), f))
	}
	return uint64(hash8(readLE64(p, int(i)), f))
}

/*-*************************************
* Acceleration
***************************************/

type FASTCOVER_accel struct {
	finalize uint32 // percentage of training samples used for ZDICT_finalizeDictionary
	skip     uint32 // number of dmer skipped between each dmer counted in computeFrequency
}

var FASTCOVER_defaultAccelParameters = [FASTCOVER_MAX_ACCEL + 1]FASTCOVER_accel{
	{100, 0}, /* accel = 0, should not happen because accel = 0 defaults to accel = 1 */
	{100, 0}, /* accel = 1 */
	{50, 1},  /* accel = 2 */
	{34, 2},  /* accel = 3 */
	{25, 3},  /* accel = 4 */
	{20, 4},  /* accel = 5 */
	{17, 5},  /* accel = 6 */
	{14, 6},  /* accel = 7 */
	{13, 7},  /* accel = 8 */
	{11, 8},  /* accel = 9 */
	{10, 9},  /* accel = 10 */
}

/*-*************************************
* Context
***************************************/

type FASTCOVER_ctx struct {
	samples        []byte
	offsets        []int
	samplesSizes   []int
	nbTrainSamples int
	nbTestSamples  int
	nbDmers        int
	freqs          []uint32
	d              uint32
	f              uint32
	accelParams    FASTCOVER_accel
}

/*-*************************************
*  Helper functions
***************************************/

// FASTCOVER_selectSegment selects the best segment in an epoch.
// Segments of are scored according to the function:
//
// Let F(d) be the frequency of all dmers with hash value d.
// Let S_i be hash value of the dmer at position i of segment S which has length k.
//
//	Score(S) = F(S_1) + F(S_2) + ... + F(S_{k-d+1})
//
// Once the dmer with hash value d is in the dictionary we set F(d) = 0.
func FASTCOVER_selectSegment(ctx *FASTCOVER_ctx, freqs []uint32, begin, end uint32,
	parameters *zdict_cover_params, segmentFreqs []uint16) COVER_segment {
	/* Constants */
	k := parameters.k
	d := parameters.d
	f := ctx.f
	dmersInK := k - d + 1

	/* Try each segment (activeSegment) and save the best (bestSegment) */
	var bestSegment COVER_segment

	/* Reset the activeDmers in the segment */
	/* The activeSegment starts at the beginning of the epoch. */
	activeSegment := COVER_segment{begin: begin, end: begin}

	/* Slide the activeSegment through the whole epoch.
	 * Save the best segment in bestSegment.
	 */
	for activeSegment.end < end {
		/* Get hash value of current dmer */
		idx := FASTCOVER_hashPtrToIndex(ctx.samples, activeSegment.end, f, d)

		/* Add frequency of this index to score if this is the first occurrence of index in active segment */
		if segmentFreqs[idx] == 0 {
			activeSegment.score += freqs[idx]
		}
		/* Increment end of segment and segmentFreqs*/
		activeSegment.end++
		segmentFreqs[idx]++
		/* If the window is now too large, drop the first position */
		if activeSegment.end-activeSegment.begin == dmersInK+1 {
			/* Get hash value of the dmer to be eliminated from active segment */
			delIndex := FASTCOVER_hashPtrToIndex(ctx.samples, activeSegment.begin, f, d)
			segmentFreqs[delIndex]--
			/* Subtract frequency of this index from score if this is the last occurrence of this index in active segment */
			if segmentFreqs[delIndex] == 0 {
				activeSegment.score -= freqs[delIndex]
			}
			/* Increment start of segment */
			activeSegment.begin++
		}

		/* If this segment is the best so far save it */
		if activeSegment.score > bestSegment.score {
			bestSegment = activeSegment
		}
	}

	/* Zero out rest of segmentFreqs array */
	for activeSegment.begin < end {
		delIndex := FASTCOVER_hashPtrToIndex(ctx.samples, activeSegment.begin, f, d)
		segmentFreqs[delIndex]--
		activeSegment.begin++
	}

	/*  Zero the frequency of hash value of each dmer covered by the chosen segment. */
	for pos := bestSegment.begin; pos != bestSegment.end; pos++ {
		freqs[FASTCOVER_hashPtrToIndex(ctx.samples, pos, f, d)] = 0
	}

	return bestSegment
}

func FASTCOVER_checkParameters(parameters *zdict_cover_params, maxDictSize int, f, accel uint32) bool {
	/* k, d, and f are required parameters */
	if parameters.d == 0 || parameters.k == 0 {
		return false
	}
	/* d has to be 6 or 8 */
	if parameters.d != 6 && parameters.d != 8 {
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
	/* 0 < f <= FASTCOVER_MAX_F*/
	if f > FASTCOVER_MAX_F || f == 0 {
		return false
	}
	/* 0 < splitPoint <= 1 */
	if parameters.splitPoint <= 0 || parameters.splitPoint > 1 {
		return false
	}
	/* 0 < accel <= 10 */
	if accel > 10 || accel == 0 {
		return false
	}
	return true
}

// FASTCOVER_computeFrequency calculates the frequency of the hash value of
// each dmer in ctx.samples.
func FASTCOVER_computeFrequency(freqs []uint32, ctx *FASTCOVER_ctx) {
	f := ctx.f
	d := ctx.d
	skip := int(ctx.accelParams.skip)
	readLength := max(int(d), 8)
	for i := 0; i < ctx.nbTrainSamples; i++ {
		start := ctx.offsets[i] /* start of current dmer */
		currSampleEnd := ctx.offsets[i+1]
		for start+readLength <= currSampleEnd {
			freqs[FASTCOVER_hashPtrToIndex(ctx.samples, uint32(start), f, d)]++
			start += skip + 1
		}
	}
}

// FASTCOVER_ctx_init prepares a context for dictionary building.
// The context is only dependent on the parameter d and can be used multiple
// times.
func FASTCOVER_ctx_init(samples []byte, samplesSizes []int, d uint32, splitPoint float64, f uint32,
	accelParams FASTCOVER_accel) (*FASTCOVER_ctx, ErrorCode) {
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
	if totalSamplesSize < readLength || totalSamplesSize >= FASTCOVER_MAX_SAMPLES_SIZE {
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

	/* Check the training set can hold at least one dmer, otherwise nbDmers underflows below */
	if trainingSamplesSize < readLength {
		return nil, Error_srcSize_wrong
	}

	ctx := &FASTCOVER_ctx{
		samples:        samples,
		samplesSizes:   samplesSizes,
		nbTrainSamples: nbTrainSamples,
		nbTestSamples:  nbTestSamples,
		nbDmers:        trainingSamplesSize - readLength + 1,
		d:              d,
		f:              f,
		accelParams:    accelParams,
	}

	/* The offsets of each file */
	ctx.offsets = COVER_offsets(samplesSizes)

	/* Initialize frequency array of size 2^f */
	ctx.freqs = make([]uint32, 1<<f)
	FASTCOVER_computeFrequency(ctx.freqs, ctx)

	return ctx, 0
}

// FASTCOVER_buildDictionary builds the dictionary from the prepared context.
// It returns the index of its first byte in dict, which is filled from the
// back.
func FASTCOVER_buildDictionary(ctx *FASTCOVER_ctx, freqs []uint32, dict []byte,
	parameters *zdict_cover_params, segmentFreqs []uint16) int {
	tail := len(dict)
	/* Divide the data into epochs. We will select one segment from each epoch. */
	epochs := COVER_computeEpochs(uint32(len(dict)), uint32(ctx.nbDmers), parameters.k, 1)
	const maxZeroScoreRun = 10
	zeroScoreRun := 0
	/* Loop through the epochs until there are no more segments or the dictionary
	 * is full.
	 */
	for epoch := uint32(0); tail > 0; epoch = (epoch + 1) % epochs.num {
		epochBegin := epoch * epochs.size
		epochEnd := epochBegin + epochs.size
		/* Select a segment */
		segment := FASTCOVER_selectSegment(ctx, freqs, epochBegin, epochEnd, parameters, segmentFreqs)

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

// FASTCOVER_tryParameters tries a set of parameters and updates the COVER_best
// with the results.
func FASTCOVER_tryParameters(ctx *FASTCOVER_ctx, best *COVER_best, dictBufferCapacity int, parameters *zdict_cover_params) {
	/* Initialize array to keep track of frequency of dmer within activeSegment */
	segmentFreqs := make([]uint16, 1<<ctx.f)
	/* Allocate space for hash table, dict, and freqs */
	dict := make([]byte, dictBufferCapacity)
	/* Copy the frequencies because we need to modify them */
	freqs := slices.Clone(ctx.freqs)
	/* Build the dictionary */
	tail := FASTCOVER_buildDictionary(ctx, freqs, dict, parameters, segmentFreqs)
	nbFinalizeSamples := ctx.nbTrainSamples * int(ctx.accelParams.finalize) / 100
	selection := COVER_selectDict(dict[tail:], dictBufferCapacity, ctx.samples, ctx.samplesSizes,
		nbFinalizeSamples, ctx.nbTrainSamples, parameters, ctx.offsets)
	COVER_best_finish(best, parameters, selection)
}

func FASTCOVER_convertToCoverParams(fastCoverParams *zdict_fastCover_params) zdict_cover_params {
	return zdict_cover_params{
		k:          fastCoverParams.k,
		d:          fastCoverParams.d,
		steps:      fastCoverParams.steps,
		splitPoint: fastCoverParams.splitPoint,
		zParams:    fastCoverParams.zParams,
		shrinkDict: fastCoverParams.shrinkDict,
	}
}

func FASTCOVER_convertToFastCoverParams(coverParams *zdict_cover_params, fastCoverParams *zdict_fastCover_params,
	f, accel uint32) {
	fastCoverParams.k = coverParams.k
	fastCoverParams.d = coverParams.d
	fastCoverParams.steps = coverParams.steps
	fastCoverParams.splitPoint = coverParams.splitPoint
	fastCoverParams.f = f
	fastCoverParams.accel = accel
	fastCoverParams.zParams = coverParams.zParams
	fastCoverParams.shrinkDict = coverParams.shrinkDict
}

// trainFromBuffer_fastCover is ZDICT_trainFromBuffer_fastCover. It returns the
// size of the dictionary at the start of dictBuffer.
func trainFromBuffer_fastCover(dictBuffer, samples []byte, samplesSizes []int, parameters zdict_fastCover_params) (int, ErrorCode) {
	/* Assign splitPoint and f if not provided */
	parameters.splitPoint = 1.0
	if parameters.f == 0 {
		parameters.f = DEFAULT_F
	}
	if parameters.accel == 0 {
		parameters.accel = DEFAULT_ACCEL
	}
	/* Convert to cover parameter */
	coverParams := FASTCOVER_convertToCoverParams(&parameters)
	/* Checks */
	if !FASTCOVER_checkParameters(&coverParams, len(dictBuffer), parameters.f, parameters.accel) {
		return 0, Error_parameter_outOfBound
	}
	if len(samplesSizes) == 0 {
		return 0, Error_srcSize_wrong
	}
	if len(dictBuffer) < DICTSIZE_MIN {
		return 0, Error_dstSize_tooSmall
	}
	/* Assign corresponding FASTCOVER_accel to accelParams*/
	accelParams := FASTCOVER_defaultAccelParameters[parameters.accel]
	/* Initialize context */
	ctx, err := FASTCOVER_ctx_init(samples, samplesSizes, coverParams.d, parameters.splitPoint,
		parameters.f, accelParams)
	if err != 0 {
		return 0, err
	}
	/* Build the dictionary */
	/* Initialize array to keep track of frequency of dmer within activeSegment */
	segmentFreqs := make([]uint16, 1<<parameters.f)
	tail := FASTCOVER_buildDictionary(ctx, ctx.freqs, dictBuffer, &coverParams, segmentFreqs)
	nbFinalizeSamples := ctx.nbTrainSamples * int(ctx.accelParams.finalize) / 100
	return finalizeDictionary(dictBuffer, dictBuffer[tail:], samples, samplesSizes[:nbFinalizeSamples], coverParams.zParams)
}

// optimizeTrainFromBuffer_fastCover is ZDICT_optimizeTrainFromBuffer_fastCover.
// It stores the parameters that it selects in parameters.
func optimizeTrainFromBuffer_fastCover(dictBuffer, samples []byte, samplesSizes []int, parameters *zdict_fastCover_params) (int, ErrorCode) {
	/* constants */
	splitPoint := parameters.splitPoint
	if splitPoint <= 0.0 {
		splitPoint = FASTCOVER_DEFAULT_SPLITPOINT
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
	f := parameters.f
	if f == 0 {
		f = DEFAULT_F
	}
	accel := parameters.accel
	if accel == 0 {
		accel = DEFAULT_ACCEL
	}
	/* Checks */
	if splitPoint <= 0 || splitPoint > 1 {
		return 0, Error_parameter_outOfBound
	}
	if accel == 0 || accel > FASTCOVER_MAX_ACCEL {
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
	// orochi: the arrays that C allocates for each set of parameters.
	if bigarray.Refused(10<<f + 3*len(dictBuffer)) {
		return 0, Error_memory_allocation
	}
	kStepSize := max((kMaxK-kMinK)/kSteps, 1)
	/* Initialization */
	var best COVER_best
	COVER_best_init(&best)
	coverParams := FASTCOVER_convertToCoverParams(parameters)
	accelParams := FASTCOVER_defaultAccelParameters[accel]
	/* Loop through d first because each new value needs a new context */
	for d := kMinD; d <= kMaxD; d += 2 {
		/* Initialize the context for this value of d */
		ctx, err := FASTCOVER_ctx_init(samples, samplesSizes, d, splitPoint, f, accelParams)
		if err != 0 {
			return 0, err
		}
		/* Loop through k reusing the same context */
		for k := kMinK; k <= kMaxK; k += kStepSize {
			/* Prepare the arguments */
			data := coverParams
			data.k = k
			data.d = d
			data.splitPoint = splitPoint
			data.steps = kSteps
			data.shrinkDict = false
			/* Check the parameters */
			if !FASTCOVER_checkParameters(&data, len(dictBuffer), f, accel) {
				continue
			}
			FASTCOVER_tryParameters(ctx, &best, len(dictBuffer), &data)
		}
	}
	/* Fill the output buffer and parameters with output of the best parameters */
	if best.dict == nil {
		return 0, Error_GENERIC
	}
	FASTCOVER_convertToFastCoverParams(&best.parameters, parameters, f, accel)
	return copy(dictBuffer, best.dict), 0
}
