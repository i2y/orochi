// Go translation of zstd 1.6.0's lib/compress/zstd_preSplit.c.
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

const (
	THRESHOLD_PENALTY_RATE = 16
	THRESHOLD_BASE         = THRESHOLD_PENALTY_RATE - 2
	THRESHOLD_PENALTY      = 3

	SPLIT_HASHLENGTH    = 2
	SPLIT_HASHLOG_MAX   = 10
	SPLIT_HASHTABLESIZE = 1 << SPLIT_HASHLOG_MAX

	KNUTH = 0x9e3779b9
)

// ---- Block Splitter ----

// fingerprint is Fingerprint.
type fingerprint struct {
	events   [SPLIT_HASHTABLESIZE]uint32
	nbEvents int
}

// fpStats is FPStats, with the third fingerprint of splitBlock_fromBorders,
// which C puts into the unused part of the two others.
type fpStats struct {
	pastEvents   fingerprint
	newEvents    fingerprint
	middleEvents fingerprint
}

// recordFingerprint counts the hashes of the 2 bytes at every position that is
// a multiple of samplingRate. For hashLog == 8, just take the byte, no hashing.
func recordFingerprint(fp *fingerprint, src []byte, samplingRate int, hashLog uint32) {
	clear(fp.events[:1<<hashLog])
	limit := len(src) - SPLIT_HASHLENGTH + 1
	if hashLog == 8 {
		for n := 0; n < limit; n += samplingRate {
			fp.events[src[n]]++
		}
	} else {
		shift := (32 - hashLog) & 31
		for n := 0; n < limit; n += samplingRate {
			fp.events[uint32(readLE16(src, n))*KNUTH>>shift&(SPLIT_HASHTABLESIZE-1)]++
		}
	}
	fp.nbEvents = limit / samplingRate
}

func abs64(s64 int64) uint64 {
	if s64 < 0 {
		return uint64(-s64)
	}
	return uint64(s64)
}

func fpDistance(fp1, fp2 *fingerprint, hashLog uint32) uint64 {
	distance := uint64(0)
	n1, n2 := int64(fp1.nbEvents), int64(fp2.nbEvents)
	events2 := &fp2.events
	for n, e := range fp1.events[:1<<hashLog] {
		distance += abs64(int64(e)*n2 - int64(events2[n])*n1)
	}
	return distance
}

// compareFingerprints compares newEvents with pastEvents. It returns true when
// they are considered "too different".
func compareFingerprints(ref, newfp *fingerprint, penalty int, hashLog uint32) bool {
	p50 := uint64(ref.nbEvents) * uint64(newfp.nbEvents)
	deviation := fpDistance(ref, newfp, hashLog)
	threshold := p50 * uint64(THRESHOLD_BASE+penalty) / THRESHOLD_PENALTY_RATE
	return deviation >= threshold
}

func mergeEvents(acc, newfp *fingerprint) {
	for n := range acc.events {
		acc.events[n] += newfp.events[n]
	}
	acc.nbEvents += newfp.nbEvents
}

const SPLIT_CHUNKSIZE = 8 << 10

var (
	recordSamplingRates = [4]int{43, 11, 5, 1}
	recordHashParams    = [4]uint32{8, 9, 10, 10}
)

func splitBlock_byChunks(block []byte, level int, fpstats *fpStats) int {
	samplingRate, hashLog := recordSamplingRates[level], recordHashParams[level]
	penalty := THRESHOLD_PENALTY

	fpstats.pastEvents = fingerprint{}
	fpstats.newEvents = fingerprint{}
	recordFingerprint(&fpstats.pastEvents, block[:SPLIT_CHUNKSIZE], samplingRate, hashLog)
	for pos := SPLIT_CHUNKSIZE; pos <= len(block)-SPLIT_CHUNKSIZE; pos += SPLIT_CHUNKSIZE {
		recordFingerprint(&fpstats.newEvents, block[pos:pos+SPLIT_CHUNKSIZE], samplingRate, hashLog)
		if compareFingerprints(&fpstats.pastEvents, &fpstats.newEvents, penalty, hashLog) {
			return pos
		}
		mergeEvents(&fpstats.pastEvents, &fpstats.newEvents)
		if penalty > 0 {
			penalty--
		}
	}
	return len(block)
}

// splitBlock_fromBorders is a very fast strategy :
// compare fingerprint from beginning and end of the block,
// derive from their difference if it's preferable to split in the middle,
// repeat the process a second time, for finer grained decision.
// 3 times did not brought improvements, so I stopped at 2.
// Benefits are good enough for a cheap heuristic.
// More accurate splitting saves more, but speed impact is also more perceptible.
// For better accuracy, use more elaborate variant splitBlock_byChunks.
func splitBlock_fromBorders(block []byte, fpstats *fpStats) int {
	const SEGMENT_SIZE = 512
	pastEvents, newEvents, middleEvents := &fpstats.pastEvents, &fpstats.newEvents, &fpstats.middleEvents
	record := func(fp *fingerprint, src []byte) {
		count := (*[256]uint32)(fp.events[:256])
		clear(count[:])
		HIST_add(count, src)
		fp.nbEvents = SEGMENT_SIZE
	}

	record(pastEvents, block[:SEGMENT_SIZE])
	record(newEvents, block[len(block)-SEGMENT_SIZE:])
	if !compareFingerprints(pastEvents, newEvents, 0, 8) {
		return len(block)
	}

	middle := len(block)/2 - SEGMENT_SIZE/2
	record(middleEvents, block[middle:middle+SEGMENT_SIZE])
	distFromBegin := fpDistance(pastEvents, middleEvents, 8)
	distFromEnd := fpDistance(newEvents, middleEvents, 8)
	const minDistance = SEGMENT_SIZE * SEGMENT_SIZE / 3
	if abs64(int64(distFromBegin)-int64(distFromEnd)) < minDistance {
		return 64 * KB
	}
	if distFromBegin > distFromEnd {
		return 32 * KB
	}
	return 96 * KB
}

// splitBlock is ZSTD_splitBlock: it returns the size of the first block that the
// 128 KB of block should be split into. level is from 0 to 4.
func splitBlock(block []byte, level int, fpstats *fpStats) int {
	if level == 0 {
		return splitBlock_fromBorders(block, fpstats)
	}
	// level >= 1
	return splitBlock_byChunks(block, level-1, fpstats)
}
