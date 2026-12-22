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
// is not there, and COVER_best_t needs no lock. The garbage collector frees
// the allocations. Only what the fast COVER trainer (fastcover.go) shares with
// the COVER trainer is here, as ZDICT_trainFromBuffer uses the former.

package zstd

import (
	"math"
	"slices"
)

// ZDICT_cover_params_t of zdict.h.
type zdict_cover_params struct {
	k          uint32 // segment size: 0 < k, reasonable range [16, 2048+]
	d          uint32 // dmer size: 0 < d <= k, reasonable range [6, 16]
	steps      uint32 // number of steps, only used for optimization: 0 means default (40)
	splitPoint float64
	zParams    Params
}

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

// COVER_sum returns the sum of the sample sizes.
func COVER_sum(samplesSizes []int) int {
	sum := 0
	for _, size := range samplesSizes {
		sum += size
	}
	return sum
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

// COVER_selectDict finalizes the dictionary and measures it. orochi: C can also
// select a smaller dictionary (the flag shrinkDict), but not when it optimizes
// the parameters of the fast COVER trainer, the only caller here.
func COVER_selectDict(customDictContent []byte, dictBufferCapacity int, samples []byte, samplesSizes []int,
	nbFinalizeSamples, nbCheckSamples int, params *zdict_cover_params, offsets []int) COVER_dictSelection {
	/* Initial dictionary size and compressed size */
	// orochi: the buffer has no more than finalizeDictionary can fill: the
	// header, the padding and the content.
	largestDictbuffer := make([]byte, min(dictBufferCapacity, ZDICT_HBUFFSIZE+int(slices.Max(repStartValue[:]))+len(customDictContent)))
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

	return COVER_dictSelection{dictContent: largestDictbuffer, totalCompressedSize: totalCompressedSize}
}
