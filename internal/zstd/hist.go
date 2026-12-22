// Go translation of zstd 1.6.0's lib/compress/hist.c (part of the FSE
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

const HIST_FAST_THRESHOLD = 1500

// HIST_wksp is the workspace of HIST_count_wksp: HIST_WKSP_SIZE_U32 counters.
type HIST_wksp [4][256]uint32

// HIST_add adds the bytes of src to count.
func HIST_add(count *[256]uint32, src []byte) {
	for _, c := range src {
		count[c]++
	}
}

// HIST_count_simple counts the bytes of src into count, whose length is the
// greatest symbol value allowed + 1. It returns the greatest count and the
// greatest symbol value present.
func HIST_count_simple(count []uint32, src []byte) (largestCount, maxSymbolValue uint32) {
	clear(count)
	if len(src) == 0 {
		return 0, 0
	}
	if len(count) >= 256 {
		c := (*[256]uint32)(count)
		for _, b := range src {
			c[b]++
		}
	} else {
		for _, b := range src {
			count[b]++
		}
	}
	return hist_summary(count)
}

// hist_summary returns the greatest count and the greatest symbol present, for
// a histogram that is not empty.
func hist_summary(count []uint32) (largestCount, maxSymbolValue uint32) {
	maxSymbolValue = uint32(len(count)) - 1
	for count[maxSymbolValue] == 0 {
		maxSymbolValue--
	}
	for _, c := range count[:maxSymbolValue+1] {
		if c > largestCount {
			largestCount = c
		}
	}
	return largestCount, maxSymbolValue
}

// HIST_count_parallel_wksp stores the histogram into 4 intermediate tables,
// recombined at the end. This makes better use of out-of-order CPUs, and is
// noticeably faster when some values are heavily repeated.
func HIST_count_parallel_wksp(count []uint32, src []byte, workSpace *HIST_wksp) (largestCount, maxSymbolValue uint32, err ErrorCode) {
	if len(src) == 0 {
		clear(count)
		return 0, 0, 0
	}
	*workSpace = HIST_wksp{}
	counting1, counting2, counting3, counting4 := &workSpace[0], &workSpace[1], &workSpace[2], &workSpace[3]

	// by stripes of 8 bytes
	for len(src) >= 8 {
		c := binary.LittleEndian.Uint64(src)
		src = src[8:]
		counting1[byte(c)]++
		counting2[byte(c>>8)]++
		counting3[byte(c>>16)]++
		counting4[byte(c>>24)]++
		counting1[byte(c>>32)]++
		counting2[byte(c>>40)]++
		counting3[byte(c>>48)]++
		counting4[byte(c>>56)]++
	}

	// finish last symbols
	for _, b := range src {
		counting1[b]++
	}

	for s := range counting1 {
		counting1[s] += counting2[s] + counting3[s] + counting4[s]
	}
	largestCount, maxSymbolValue = hist_summary(counting1[:])
	if int(maxSymbolValue) >= len(count) {
		return 0, 0, Error_maxSymbolValue_tooSmall
	}
	copy(count, counting1[:])
	return largestCount, maxSymbolValue, 0
}

// HIST_countFast_wksp counts the bytes of src, which must all be smaller than
// len(count).
func HIST_countFast_wksp(count []uint32, src []byte, workSpace *HIST_wksp) (largestCount, maxSymbolValue uint32, err ErrorCode) {
	if len(src) < HIST_FAST_THRESHOLD { // heuristic threshold
		largestCount, maxSymbolValue = HIST_count_simple(count, src)
		return largestCount, maxSymbolValue, 0
	}
	return HIST_count_parallel_wksp(count, src, workSpace)
}

// HIST_count_wksp counts the bytes of src into count, whose length is the
// greatest symbol value allowed + 1, and checks that no byte is greater.
func HIST_count_wksp(count []uint32, src []byte, workSpace *HIST_wksp) (largestCount, maxSymbolValue uint32, err ErrorCode) {
	if len(count) < 256 {
		return HIST_count_parallel_wksp(count, src, workSpace)
	}
	return HIST_countFast_wksp(count[:256], src, workSpace)
}
