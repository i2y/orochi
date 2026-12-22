// Go translation of zstd 1.6.0's lib/compress/zstd_lazy.c.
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

import "math/bits"

const (
	LAZY_DDSS_BUCKET_LOG = 2
	kLazySkippingStep    = 8
)

// searchMethod is the way in which the lazy strategies find matches.
type searchMethod uint8

const (
	search_hashChain searchMethod = iota
	search_binaryTree
	search_rowHash
)

// lazySearch holds what the searches of a block need. orochi: C computes these
// at every search, and has a function for each value of dictMode, mls and rowLog.
type lazySearch struct {
	ms     *matchState
	src    []byte // the prefix, to the end of the block
	base   int    // the index of src[0]
	method searchMethod
	mode   dictMode
	mls    uint32
	rowLog uint32

	hashTable  []uint32
	chainTable []uint32
	tagTable   []uint8
	hash       mlsHash
	hashSalt   uint64

	dictLimit    uint32 // the indices below are in ext
	prefixStart  int    // its position in src
	ext          []byte
	dictBase     int
	lowestValid  uint32
	maxDistance  uint32
	isDictionary bool
	nbAttempts   uint32

	// for dictMatchState and dedicatedDictSearch
	dms           *matchState
	dmsHash       mlsHash
	dmsIndexDelta uint32 // the index in this context of an index of dms is this much more
}

func newLazySearch(ms *matchState, iend int, method searchMethod, mode dictMode) lazySearch {
	cParams := &ms.cParams
	s := lazySearch{
		ms:           ms,
		src:          ms.window.prefix[:iend],
		base:         ms.window.base,
		method:       method,
		mode:         mode,
		mls:          min(max(4, cParams.minMatch), 6),
		rowLog:       min(max(4, cParams.searchLog), 6),
		hashTable:    ms.hashTable,
		chainTable:   ms.chainTable,
		dictLimit:    ms.window.dictLimit,
		prefixStart:  int(ms.window.dictLimit) - ms.window.base,
		dictBase:     ms.window.dictBase,
		lowestValid:  ms.window.lowLimit,
		maxDistance:  1 << cParams.windowLog,
		isDictionary: ms.loadedDictEnd != 0,
	}
	if mode == extDict {
		s.ext = ms.window.ext[:int(s.dictLimit)-s.dictBase]
	}
	searchLog := cParams.searchLog
	if method == search_rowHash {
		searchLog = min(searchLog, s.rowLog) // nb of searches is capped at nb entries per row
		s.tagTable = ms.tagTable
		s.hash = newMlsHash(ms.rowHashLog+ROW_HASH_TAG_BITS, s.mls)
		s.hashSalt = ms.hashSalt
	} else {
		s.hash = newMlsHash(cParams.hashLog, s.mls)
	}
	s.nbAttempts = 1 << searchLog
	if mode == dictMatchState || mode == dedicatedDictSearch {
		s.dms = ms.dictMatchState
		s.dmsIndexDelta = s.dictLimit - s.dms.window.end()
		switch {
		case mode == dedicatedDictSearch:
			s.dmsHash = newMlsHash(s.dms.cParams.hashLog-LAZY_DDSS_BUCKET_LOG, s.mls)
		case method == search_rowHash:
			s.dmsHash = newMlsHash(s.dms.rowHashLog+ROW_HASH_TAG_BITS, s.mls)
		default:
			s.dmsHash = newMlsHash(s.dms.cParams.hashLog, s.mls)
		}
	}
	return s
}

// lowLimit returns the lowest index of a match of the index curr.
func (s *lazySearch) lowLimit(curr uint32) uint32 {
	if !s.isDictionary && curr-s.lowestValid > s.maxDistance {
		return curr - s.maxDistance
	}
	return s.lowestValid
}

// noOffBase is the offBase of a search that found nothing.
const noOffBase = 999999999

// searchMax searches for the longest match at ip. It returns its length, which
// is less than 4 if no match is found, and its offBase.
func (s *lazySearch) searchMax(ip int) (int, uint32) {
	switch s.method {
	case search_rowHash:
		return s.rowFindBestMatch(ip)
	case search_hashChain:
		return s.hcFindBestMatch(ip)
	}
	return s.btFindBestMatch(ip)
}

// ---- Binary Tree search ----

func (s *lazySearch) updateDUBT(ip int) {
	ms := s.ms
	hashTable := s.hashTable
	bt := s.chainTable
	btMask := uint32(1)<<(ms.cParams.chainLog-1) - 1
	src := s.src
	hash := s.hash

	target := uint32(ip + s.base)
	for idx := ms.nextToUpdate; idx < target; idx++ {
		h := hash.hash(readLE64(src, int(idx)-s.base)) // assumption : ip + 8 <= iend
		matchIndex := hashTable[h]
		node := bt[2*(idx&btMask):][:2]
		hashTable[h] = idx   // Update Hash Table
		node[0] = matchIndex // update BT like a chain
		node[1] = DUBT_UNSORTED_MARK
	}
	ms.nextToUpdate = target
}

// insertDUBT1 sorts one already inserted but unsorted position.
// assumption : curr >= btlow == (curr - btmask)
// It doesn't fail.
func (s *lazySearch) insertDUBT1(curr uint32, nbCompares, btLow uint32) {
	bt := s.chainTable
	btMask := uint32(1)<<(s.ms.cParams.chainLog-1) - 1
	var commonLengthSmaller, commonLengthLarger int
	dictLimit := s.dictLimit
	in, ip, inBase := s.src, int(curr)-s.base, s.base
	if curr < dictLimit {
		in, ip, inBase = s.ext, int(curr)-s.dictBase, s.dictBase
	}
	iend := len(in)
	node := bt[2*(curr&btMask):][:2]
	smallerPtr, largerPtr := &node[0], &node[1]
	matchIndex := *smallerPtr // this candidate is unsorted : next sorted candidate is reached through *smallerPtr, while *largerPtr contains previous unsorted candidate (which is already saved and can be overwritten)
	var dummy32 uint32        // to be nullified at the end
	windowLow := s.lowestValid
	if curr-windowLow > s.maxDistance {
		windowLow = curr - s.maxDistance
	}

	for ; nbCompares != 0 && matchIndex > windowLow; nbCompares-- {
		next := bt[2*(matchIndex&btMask):][:2]
		matchLength := min(commonLengthSmaller, commonLengthLarger) // guaranteed minimum nb of common bytes
		var segment []byte                                          // the one that has match[matchLength]
		var match int
		// note : all candidates are now supposed sorted,
		// but it's still possible to have nextPtr[1] == DUBT_UNSORTED_MARK
		// when a real index has the same value as DUBT_UNSORTED_MARK

		if matchIndex+uint32(matchLength) >= dictLimit || curr < dictLimit {
			// both in the same segment
			segment, match = in, int(matchIndex)-inBase
			matchLength += count(in, ip+matchLength, in, match+matchLength, iend)
		} else {
			segment, match = s.ext, int(matchIndex)-s.dictBase
			matchLength += count_2segments(in, ip+matchLength, segment, match+matchLength, iend, len(segment), s.prefixStart)
			if matchIndex+uint32(matchLength) >= dictLimit {
				segment, match = s.src, int(matchIndex)-s.base // preparation for next read of match[matchLength]
			}
		}

		if ip+matchLength == iend { // equal : no way to know if inf or sup
			break // drop , to guarantee consistency ; miss a bit of compression, but other solutions can corrupt tree
		}

		if segment[match+matchLength] < in[ip+matchLength] { // necessarily within buffer
			// match is smaller than current
			*smallerPtr = matchIndex          // update smaller idx
			commonLengthSmaller = matchLength // all smaller will now have at least this guaranteed common length
			if matchIndex <= btLow {
				smallerPtr = &dummy32
				break
			} // beyond tree size, stop searching
			smallerPtr = &next[1] // new "candidate" => larger than match, which was smaller than target
			matchIndex = next[1]  // new matchIndex, larger than previous and closer to current
		} else {
			// match is larger than current
			*largerPtr = matchIndex
			commonLengthLarger = matchLength
			if matchIndex <= btLow {
				largerPtr = &dummy32
				break
			} // beyond tree size, stop searching
			largerPtr = &next[0]
			matchIndex = next[0]
		}
	}

	*largerPtr = 0
	*smallerPtr = 0
}

// dubt_findBetterDictMatch searches the tree of the dictionary for a match that
// is better than the one of bestLength and offBase.
func (s *lazySearch) dubt_findBetterDictMatch(ip int, offBase uint32, bestLength int, nbCompares uint32) (int, uint32) {
	src := s.src
	iend := len(src)
	dms := s.dms
	dictMatchIndex := dms.hashTable[s.dmsHash.hash(readLE64(src, ip))]
	curr := uint32(ip + s.base)
	dict := dms.window.prefix
	dictBase := dms.window.base
	dictHighLimit := dms.window.end()
	dictLowLimit := dms.window.lowLimit
	dictIndexDelta := s.lowestValid - dictHighLimit

	dictBt := dms.chainTable
	btMask := uint32(1)<<(dms.cParams.chainLog-1) - 1
	btLow := dictLowLimit
	if btMask < dictHighLimit-dictLowLimit {
		btLow = dictHighLimit - btMask
	}

	var commonLengthSmaller, commonLengthLarger int

	for ; nbCompares != 0 && dictMatchIndex > dictLowLimit; nbCompares-- {
		next := dictBt[2*(dictMatchIndex&btMask):][:2]
		matchLength := min(commonLengthSmaller, commonLengthLarger) // guaranteed minimum nb of common bytes
		segment, match := dict, int(dictMatchIndex)-dictBase
		matchLength += count_2segments(src, ip+matchLength, dict, match+matchLength, iend, len(dict), s.prefixStart)
		if dictMatchIndex+uint32(matchLength) >= dictHighLimit {
			segment, match = src, int(dictMatchIndex+dictIndexDelta)-s.base // to prepare for next usage of match[matchLength]
		}

		if matchLength > bestLength {
			matchIndex := dictMatchIndex + dictIndexDelta
			if 4*(matchLength-bestLength) > int(highbit32(curr-matchIndex+1))-int(highbit32(offBase+1)) {
				bestLength = matchLength
				offBase = OFFSET_TO_OFFBASE(curr - matchIndex)
			}
			if ip+matchLength == iend { // reached end of input : ip[matchLength] is not valid, no way to know if it's larger or smaller than match
				break // drop, to guarantee consistency (miss a little bit of compression)
			}
		}

		if dictMatchIndex <= btLow {
			break
		} // beyond tree size, stop the search
		if segment[match+matchLength] < src[ip+matchLength] {
			commonLengthSmaller = matchLength // all smaller will now have at least this guaranteed common length
			dictMatchIndex = next[1]          // new matchIndex larger than previous (closer to current)
		} else {
			// match is larger than current
			commonLengthLarger = matchLength
			dictMatchIndex = next[0]
		}
	}

	return bestLength, offBase
}

func (s *lazySearch) dubt_findBestMatch(ip int) (int, uint32) {
	ms := s.ms
	src := s.src
	iend := len(src)
	hashTable := s.hashTable
	h := s.hash.hash(readLE64(src, ip))
	matchIndex := hashTable[h]

	curr := uint32(ip + s.base)
	windowLow := s.lowLimit(curr)

	bt := s.chainTable
	btMask := uint32(1)<<(ms.cParams.chainLog-1) - 1
	btLow := uint32(0)
	if btMask < curr {
		btLow = curr - btMask
	}
	unsortLimit := max(btLow, windowLow)

	candidate := bt[2*(matchIndex&btMask):][:2] // the next candidate, and the unsorted mark
	nbCompares := uint32(1) << ms.cParams.searchLog
	nbCandidates := nbCompares
	previousCandidate := uint32(0)

	// reach end of unsorted candidates list
	for matchIndex > unsortLimit && candidate[1] == DUBT_UNSORTED_MARK && nbCandidates > 1 {
		candidate[1] = previousCandidate // the unsortedMark becomes a reversed chain, to move up back to original position
		previousCandidate = matchIndex
		matchIndex = candidate[0]
		candidate = bt[2*(matchIndex&btMask):][:2]
		nbCandidates--
	}

	// nullify last candidate if it's still unsorted
	// simplification, detrimental to compression ratio, beneficial for speed
	if matchIndex > unsortLimit && candidate[1] == DUBT_UNSORTED_MARK {
		candidate[0], candidate[1] = 0, 0
	}

	// batch sort stacked candidates
	matchIndex = previousCandidate
	for matchIndex != 0 { // will end on matchIndex == 0
		nextCandidateIdx := bt[2*(matchIndex&btMask)+1]
		s.insertDUBT1(matchIndex, nbCandidates, unsortLimit)
		matchIndex = nextCandidateIdx
		nbCandidates++
	}

	// find longest match
	var commonLengthSmaller, commonLengthLarger int
	dictLimit := s.dictLimit
	node := bt[2*(curr&btMask):][:2]
	smallerPtr, largerPtr := &node[0], &node[1]
	matchEndIdx := curr + 8 + 1
	var dummy32 uint32 // to be nullified at the end
	bestLength := 0
	offBase := uint32(noOffBase)

	matchIndex = hashTable[h]
	hashTable[h] = curr // Update Hash Table

	for ; nbCompares != 0 && matchIndex > windowLow; nbCompares-- {
		next := bt[2*(matchIndex&btMask):][:2]
		matchLength := min(commonLengthSmaller, commonLengthLarger) // guaranteed minimum nb of common bytes
		segment, match := src, int(matchIndex)-s.base

		if matchIndex+uint32(matchLength) >= dictLimit {
			matchLength += count(src, ip+matchLength, src, match+matchLength, iend)
		} else {
			extMatch := int(matchIndex) - s.dictBase
			matchLength += count_2segments(src, ip+matchLength, s.ext, extMatch+matchLength, iend, len(s.ext), s.prefixStart)
			if matchIndex+uint32(matchLength) < dictLimit { // to prepare for next usage of match[matchLength]
				segment, match = s.ext, extMatch
			}
		}

		if matchLength > bestLength {
			if matchLength > int(matchEndIdx-matchIndex) {
				matchEndIdx = matchIndex + uint32(matchLength)
			}
			if 4*(matchLength-bestLength) > int(highbit32(curr-matchIndex+1))-int(highbit32(offBase)) {
				bestLength = matchLength
				offBase = OFFSET_TO_OFFBASE(curr - matchIndex)
			}
			if ip+matchLength == iend { // equal : no way to know if inf or sup
				if s.mode == dictMatchState {
					nbCompares = 0 // in addition to avoiding checking any
					// further in this loop, make sure we
					// skip checking in the dictionary.
				}
				break // drop, to guarantee consistency (miss a little bit of compression)
			}
		}

		if segment[match+matchLength] < src[ip+matchLength] {
			// match is smaller than current
			*smallerPtr = matchIndex          // update smaller idx
			commonLengthSmaller = matchLength // all smaller will now have at least this guaranteed common length
			if matchIndex <= btLow {
				smallerPtr = &dummy32
				break
			} // beyond tree size, stop the search
			smallerPtr = &next[1] // new "smaller" => larger of match
			matchIndex = next[1]  // new matchIndex larger than previous (closer to current)
		} else {
			// match is larger than current
			*largerPtr = matchIndex
			commonLengthLarger = matchLength
			if matchIndex <= btLow {
				largerPtr = &dummy32
				break
			} // beyond tree size, stop the search
			largerPtr = &next[0]
			matchIndex = next[0]
		}
	}

	*largerPtr = 0
	*smallerPtr = 0

	if s.mode == dictMatchState && nbCompares != 0 {
		bestLength, offBase = s.dubt_findBetterDictMatch(ip, offBase, bestLength, nbCompares)
	}

	ms.nextToUpdate = matchEndIdx - 8 // skip repetitive patterns
	return bestLength, offBase
}

// btFindBestMatch is the tree updater, providing best match.
func (s *lazySearch) btFindBestMatch(ip int) (int, uint32) {
	if uint32(ip+s.base) < s.ms.nextToUpdate {
		return 0, noOffBase // skipped area
	}
	s.updateDUBT(ip)
	return s.dubt_findBestMatch(ip)
}

// ---- Dedicated dict search ----

// dedicatedDictSearch_lazy_loadDictionary is used in creating the dedicated
// dictionary search structure, up to the position ip.
func dedicatedDictSearch_lazy_loadDictionary(ms *matchState, ip int) {
	src := ms.window.prefix
	base := ms.window.base
	target := uint32(ip + base)
	hashTable := ms.hashTable
	chainTable := ms.chainTable
	chainSize := uint32(1) << ms.cParams.chainLog
	idx := ms.nextToUpdate
	minChain := idx
	if chainSize < target-idx {
		minChain = target - chainSize
	}
	const bucketSize = 1 << LAZY_DDSS_BUCKET_LOG
	const cacheSize = bucketSize - 1
	chainAttempts := uint32(1)<<ms.cParams.searchLog - cacheSize
	chainLimit := min(chainAttempts, 255)

	// We know the hashtable is oversized by a factor of bucketSize.
	// We are going to temporarily pretend bucketSize == 1, keeping only a
	// single entry. We will use the rest of the space to construct a temporary
	// chaintable.
	hashLog := ms.cParams.hashLog - LAZY_DDSS_BUCKET_LOG
	tmpHashTable := hashTable
	tmpChainTable := hashTable[1<<hashLog:]
	tmpChainSize := uint32(1<<LAZY_DDSS_BUCKET_LOG-1) << hashLog
	tmpMinChain := idx
	if tmpChainSize < target {
		tmpMinChain = target - tmpChainSize
	}
	hash := newMlsHash(hashLog, ms.cParams.minMatch)

	// fill conventional hash table and conventional chain table
	for ; idx < target; idx++ {
		h := hash.hash(readLE64(src, int(idx)-base))
		if idx >= tmpMinChain {
			tmpChainTable[idx-tmpMinChain] = hashTable[h]
		}
		tmpHashTable[h] = idx
	}

	// sort chains into ddss chain table
	chainPos := uint32(0)
	for hashIdx := range uint32(1) << hashLog {
		var count uint32
		countBeyondMinChain := uint32(0)
		i := tmpHashTable[hashIdx]
		for count = 0; i >= tmpMinChain && count < cacheSize; count++ {
			// skip through the chain to the first position that won't be
			// in the hash cache bucket
			if i < minChain {
				countBeyondMinChain++
			}
			i = tmpChainTable[i-tmpMinChain]
		}
		if count == cacheSize {
			for count = 0; count < chainLimit; {
				if i < minChain {
					if i == 0 {
						break
					}
					countBeyondMinChain++
					if countBeyondMinChain > cacheSize {
						// only allow pulling cacheSize number of entries
						// into the cache or chainTable beyond minChain,
						// to replace the entries pulled out of the
						// chainTable into the cache. This lets us reach
						// back further without increasing the total number
						// of entries in the chainTable, guaranteeing the
						// DDSS chain table will fit into the space
						// allocated for the regular one.
						break
					}
				}
				chainTable[chainPos] = i
				chainPos++
				count++
				if i < tmpMinChain {
					break
				}
				i = tmpChainTable[i-tmpMinChain]
			}
		} else {
			count = 0
		}
		if count != 0 {
			tmpHashTable[hashIdx] = (chainPos-count)<<8 + count
		} else {
			tmpHashTable[hashIdx] = 0
		}
	}

	// move chain pointers into the last entry of each hash bucket
	for hashIdx := uint32(1) << hashLog; hashIdx != 0; {
		hashIdx--
		bucketIdx := hashIdx << LAZY_DDSS_BUCKET_LOG
		chainPackedPointer := tmpHashTable[hashIdx]
		for i := range uint32(cacheSize) {
			hashTable[bucketIdx+i] = 0
		}
		hashTable[bucketIdx+bucketSize-1] = chainPackedPointer
	}

	// fill the buckets of the hash table
	for idx = ms.nextToUpdate; idx < target; idx++ {
		h := hash.hash(readLE64(src, int(idx)-base)) << LAZY_DDSS_BUCKET_LOG
		// Shift hash cache down 1.
		for i := uint32(cacheSize - 1); i != 0; i-- {
			hashTable[h+i] = hashTable[h+i-1]
		}
		hashTable[h] = idx
	}

	ms.nextToUpdate = target
}

// dds_search returns the longest match length found in the dedicated dict search
// structure. If none are longer than the argument ml, then ml will be returned.
func (s *lazySearch) dds_search(ip, ml int, offBase, nbAttempts uint32) (int, uint32) {
	src := s.src
	iLimit := len(src)
	dms := s.dms
	dds := dms.window.prefix
	ddsBase := dms.window.base
	curr := uint32(ip + s.base)
	first := readLE32(src, ip)
	const bucketSize = 1 << LAZY_DDSS_BUCKET_LOG
	bucketLimit := min(nbAttempts, bucketSize-1)
	bucket := dms.hashTable[s.dmsHash.hash(readLE64(src, ip))<<LAZY_DDSS_BUCKET_LOG:][:bucketSize]

	for _, matchIndex := range bucket[:bucketLimit] {
		if matchIndex == 0 {
			return ml, offBase
		}
		match := int(matchIndex) - ddsBase
		if readLE32(dds, match) == first {
			currentMl := count_2segments(src, ip+4, dds, match+4, iLimit, len(dds), s.prefixStart) + 4
			// save best solution
			if currentMl > ml {
				ml = currentMl
				offBase = OFFSET_TO_OFFBASE(curr - (matchIndex + s.dmsIndexDelta))
				if ip+currentMl == iLimit {
					// best possible, avoids read overflow on next attempt
					return ml, offBase
				}
			}
		}
	}

	chainPackedPointer := bucket[bucketSize-1]
	chainIndex := chainPackedPointer >> 8
	chainLength := chainPackedPointer & 0xFF
	chainLimit := min(nbAttempts-bucketLimit, chainLength)
	for _, matchIndex := range dms.chainTable[chainIndex:][:chainLimit] {
		match := int(matchIndex) - ddsBase
		if readLE32(dds, match) == first {
			currentMl := count_2segments(src, ip+4, dds, match+4, iLimit, len(dds), s.prefixStart) + 4
			// save best solution
			if currentMl > ml {
				ml = currentMl
				offBase = OFFSET_TO_OFFBASE(curr - (matchIndex + s.dmsIndexDelta))
				if ip+currentMl == iLimit {
					break // best possible, avoids read overflow on next attempt
				}
			}
		}
	}
	return ml, offBase
}

// ---- Hash Chain ----

// insertAndFindFirstIndex_internal updates chains up to ip (excluded).
// Assumption : always within prefix (i.e. not within extDict)
func insertAndFindFirstIndex_internal(ms *matchState, hash mlsHash, ip int, lazySkipping bool) uint32 {
	hashTable := ms.hashTable
	chainTable := ms.chainTable
	chainMask := uint32(1)<<ms.cParams.chainLog - 1
	src := ms.window.prefix
	base := ms.window.base
	target := uint32(ip + base)

	for idx := ms.nextToUpdate; idx < target; idx++ { // catch up
		h := hash.hash(readLE64(src, int(idx)-base))
		chainTable[idx&chainMask] = hashTable[h]
		hashTable[h] = idx
		// Stop inserting every position when in the lazy skipping mode.
		if lazySkipping {
			break
		}
	}

	ms.nextToUpdate = target
	return hashTable[hash.hash(readLE64(src, ip))]
}

func insertAndFindFirstIndex(ms *matchState, ip int) uint32 {
	return insertAndFindFirstIndex_internal(ms, newMlsHash(ms.cParams.hashLog, ms.cParams.minMatch), ip, false)
}

func (s *lazySearch) hcFindBestMatch(ip int) (int, uint32) {
	ms := s.ms
	src := s.src
	iLimit := len(src)
	chainTable := s.chainTable
	chainSize := uint32(1) << ms.cParams.chainLog
	chainMask := chainSize - 1
	base := s.base
	dictLimit := s.dictLimit
	curr := uint32(ip + base)
	lowLimit := s.lowLimit(curr)
	minChain := uint32(0)
	if curr > chainSize {
		minChain = curr - chainSize
	}
	nbAttempts := s.nbAttempts
	ml := 4 - 1
	offBase := uint32(noOffBase)
	first := readLE32(src, ip)
	last := first // the 4 bytes that end at ip+ml

	// HC4 match finder
	matchIndex := insertAndFindFirstIndex_internal(ms, s.hash, ip, ms.lazySkipping)

	for ; matchIndex >= lowLimit && nbAttempts > 0; nbAttempts-- {
		currentMl := 0
		if matchIndex >= dictLimit {
			match := int(matchIndex) - base
			// read 4B starting from (match + ml + 1 - sizeof(U32))
			if readLE32(src, match+ml-3) == last { // potentially better
				currentMl = count(src, ip, src, match, iLimit)
			}
		} else {
			match := int(matchIndex) - s.dictBase
			if readLE32(s.ext, match) == first { // assumption : matchIndex <= dictLimit-4 (by table construction)
				currentMl = count_2segments(src, ip+4, s.ext, match+4, iLimit, len(s.ext), s.prefixStart) + 4
			}
		}

		// save best solution
		if currentMl > ml {
			ml = currentMl
			offBase = OFFSET_TO_OFFBASE(curr - matchIndex)
			if ip+currentMl == iLimit {
				break // best possible, avoids read overflow on next attempt
			}
			last = readLE32(src, ip+ml-3)
		}

		if matchIndex <= minChain {
			break
		}
		matchIndex = chainTable[matchIndex&chainMask]
	}

	if s.mode == dedicatedDictSearch {
		return s.dds_search(ip, ml, offBase, nbAttempts)
	} else if s.mode == dictMatchState {
		dms := s.dms
		dmsChainTable := dms.chainTable
		dmsChainSize := uint32(1) << dms.cParams.chainLog
		dmsChainMask := dmsChainSize - 1
		dmsLowestIndex := dms.window.dictLimit
		dict := dms.window.prefix
		dmsBase := dms.window.base
		dmsSize := dms.window.end()
		dmsMinChain := uint32(0)
		if dmsSize > dmsChainSize {
			dmsMinChain = dmsSize - dmsChainSize
		}

		matchIndex = dms.hashTable[s.dmsHash.hash(readLE64(src, ip))]

		for ; matchIndex >= dmsLowestIndex && nbAttempts > 0; nbAttempts-- {
			currentMl := 0
			match := int(matchIndex) - dmsBase
			if readLE32(dict, match) == first { // assumption : matchIndex <= dictLimit-4 (by table construction)
				currentMl = count_2segments(src, ip+4, dict, match+4, iLimit, len(dict), s.prefixStart) + 4
			}

			// save best solution
			if currentMl > ml {
				ml = currentMl
				offBase = OFFSET_TO_OFFBASE(curr - (matchIndex + s.dmsIndexDelta))
				if ip+currentMl == iLimit {
					break // best possible, avoids read overflow on next attempt
				}
			}

			if matchIndex <= dmsMinChain {
				break
			}

			matchIndex = dmsChainTable[matchIndex&dmsChainMask]
		}
	}

	return ml, offBase
}

// ---- Row-based matchfinder ----
//
// orochi: C keeps the hashes of the next 8 positions in a cache, to prefetch
// their rows. There is no prefetching here, and the hashes are those that the
// cache would give.

// Constants for row-based hash
const (
	ROW_HASH_TAG_BITS    = 8 // nb bits to use for the tag
	ROW_HASH_TAG_MASK    = 1<<ROW_HASH_TAG_BITS - 1
	ROW_HASH_MAX_ENTRIES = 64 // absolute maximum number of entries per row, for all configurations
)

// saltedHash is hash with the salt of the tag table.
func (h mlsHash) saltedHash(u, salt uint64) uint32 {
	return uint32(((u<<(h.shift&63))*h.prime ^ salt) >> (h.rsh & 63))
}

// row_update_internalImpl updates the hash table with positions starting from
// updateStartIdx until updateEndIdx.
func row_update_internalImpl(ms *matchState, hash mlsHash, updateStartIdx, updateEndIdx, rowLog uint32) {
	hashTable := ms.hashTable
	tagTable := ms.tagTable
	src := ms.window.prefix
	base := ms.window.base
	salt := ms.hashSalt
	rowMask := uint32(1)<<rowLog - 1

	for ; updateStartIdx < updateEndIdx; updateStartIdx++ {
		h := hash.saltedHash(readLE64(src, int(updateStartIdx)-base), salt)
		relRow := h >> ROW_HASH_TAG_BITS << rowLog
		// the next index to insert at (C's ZSTD_row_nextIndex): the head moves
		// backwards, and skips the first position, which holds it
		pos := (uint32(tagTable[relRow]) - 1) & rowMask
		if pos == 0 {
			pos = rowMask
		}
		tagTable[relRow] = uint8(pos)
		tagTable[relRow+pos] = uint8(h)
		hashTable[relRow+pos] = updateStartIdx
	}
}

// row_update_internal inserts the byte at ip into the appropriate position in
// the hash table, and updates ms.nextToUpdate. Skips sections of long matches as
// is necessary.
func row_update_internal(ms *matchState, hash mlsHash, ip int, rowLog uint32, useCache bool) {
	idx := ms.nextToUpdate
	target := uint32(ip + ms.window.base)
	const kSkipThreshold = 384
	const kMaxMatchStartPositionsToUpdate = 96
	const kMaxMatchEndPositionsToUpdate = 32

	if useCache {
		// Only skip positions when using hash cache, i.e.
		// if we are loading a dict, don't skip anything.
		// If we decide to skip, then we only update a set number
		// of positions at the beginning and end of the match.
		if target-idx > kSkipThreshold {
			bound := idx + kMaxMatchStartPositionsToUpdate
			row_update_internalImpl(ms, hash, idx, bound, rowLog)
			idx = target - kMaxMatchEndPositionsToUpdate
		}
	}
	row_update_internalImpl(ms, hash, idx, target, rowLog)
	ms.nextToUpdate = target
}

// row_update is the external wrapper for row_update_internal. Used for filling
// the hashtable during dictionary processing.
func row_update(ms *matchState, ip int) {
	rowLog := min(max(4, ms.cParams.searchLog), 6)
	mls := min(ms.cParams.minMatch, 6) // mls caps out at 6
	hash := newMlsHash(ms.rowHashLog+ROW_HASH_TAG_BITS, mls)
	row_update_internal(ms, hash, ip, rowLog, false /* don't use cache */)
}

// row_match8 returns 8 bits, one for each byte of chunk, set if it is that of
// splat, which has 8 times the same byte.
func row_match8(chunk, splat uint64) uint64 {
	const x01 = 0x0101010101010101
	const x80 = 0x8080808080808080
	const extractMagic = (1<<64 - 1) / 0x7F >> 8
	chunk ^= splat
	chunk = ^((chunk | x80) - x01 | chunk) & x80
	return chunk * extractMagic >> 56
}

// row_getMatchMask returns a mask that has the nth bit set to 1 if the
// newly-computed "tag" matches the hash at the nth position in a row of the
// tagTable. Each row is a circular buffer beginning at the value of "head". So
// we must rotate the "matches" bitfield to match up with the actual layout of
// the entries within the hashTable.
func row_getMatchMask(tagRow []uint8, tag uint8, head uint32) uint64 {
	splat := uint64(tag) * 0x0101010101010101
	switch len(tagRow) {
	case 16:
		m := row_match8(readLE64(tagRow, 0), splat) | row_match8(readLE64(tagRow, 8), splat)<<8
		return uint64(bits.RotateLeft16(uint16(m), -int(head)))
	case 32:
		m := row_match8(readLE64(tagRow, 0), splat) | row_match8(readLE64(tagRow, 8), splat)<<8 |
			row_match8(readLE64(tagRow, 16), splat)<<16 | row_match8(readLE64(tagRow, 24), splat)<<24
		return uint64(bits.RotateLeft32(uint32(m), -int(head)))
	}
	var m uint64
	for i := 56; i >= 0; i -= 8 {
		m = m<<8 | row_match8(readLE64(tagRow, i), splat)
	}
	return bits.RotateLeft64(m, -int(head))
}

// rowFindBestMatch is the row based match finder. The high-level approach is as
// follows:
//   - Figure out where to insert the new entry:
//   - Generate a hash for current input position and split it into a one byte of tag and rowHashLog bits of index.
//   - The hash is salted by a value that changes on every context reset, so when the same table is used
//     we will avoid collisions that would otherwise slow us down by introducing phantom matches.
//   - The hashTable is effectively split into groups or "rows" of 15 or 31 entries of U32, and the index determines
//     which row to insert into.
//   - Determine the correct position within the row to insert the entry into. Each row of 15 or 31 can
//     be considered as a circular buffer with a "head" index that resides in the tagTable (overall 16 or 32 bytes
//     per row).
//   - Efficiently compare the tags in the tagTable to the 1-byte tag calculated for the position and
//     generate a bitfield that we can cycle through to check the collisions in the hash table.
//   - Pick the longest match.
//   - Insert the tag into the equivalent row and position in the tagTable.
//
// orochi: the matches are checked as they are found, where C collects them first.
func (s *lazySearch) rowFindBestMatch(ip int) (int, uint32) {
	ms := s.ms
	src := s.src
	iLimit := len(src)
	base := s.base
	dictLimit := s.dictLimit
	curr := uint32(ip + base)
	lowLimit := s.lowLimit(curr)
	rowLog := s.rowLog
	rowEntries := uint32(1) << rowLog
	rowMask := rowEntries - 1
	nbAttempts := s.nbAttempts
	ml := 4 - 1
	offBase := uint32(noOffBase)

	// Update the hashTable and tagTable up to (but not including) ip
	if !ms.lazySkipping {
		if ms.nextToUpdate != curr {
			row_update_internal(ms, s.hash, ip, rowLog, true /* useCache */)
		}
	} else {
		// Stop inserting every position when in the lazy skipping mode.
		ms.nextToUpdate = curr
	}
	u := readLE64(src, ip)
	first := uint32(u)
	last := first // the 4 bytes that end at ip+ml
	hash := s.hash.saltedHash(u, s.hashSalt)
	ms.hashSaltEntropy += hash // collect salt entropy

	// Get the hash for ip, compute the appropriate row
	relRow := hash >> ROW_HASH_TAG_BITS << rowLog
	row, tagTable := s.hashTable[relRow:][:rowEntries], s.tagTable
	head := uint32(tagTable[relRow]) & rowMask

	var matches uint64
	if rowLog == 4 {
		// orochi: this is row_getMatchMask for 16 entries.
		splat := uint64(uint8(hash)) * 0x0101010101010101
		m := row_match8(readLE64(tagTable, int(relRow)), splat) | row_match8(readLE64(tagTable, int(relRow)+8), splat)<<8
		matches = uint64(bits.RotateLeft16(uint16(m), -int(head)))
	} else {
		matches = row_getMatchMask(tagTable[relRow:][:rowEntries], uint8(hash), head)
	}
	matches &^= 1 << (-head & rowMask & 63) // position 0 has no match, only the head

	// Cycle through the matches, from the nearest one. orochi: C collects them
	// first. The first loop here is for those in the prefix; it has no calls,
	// which keeps its variables in registers.
	prefixLow := max(lowLimit, dictLimit)
	lastAt := ml - 3 - base // what to add to an index for the position of the 4 bytes to compare with last
	for ; matches != 0 && nbAttempts > 0; matches &= matches - 1 {
		matchIndex := row[(head+uint32(bits.TrailingZeros64(matches)))&rowMask]
		if matchIndex < prefixLow {
			break
		}
		nbAttempts--
		// read 4B starting from (match + ml + 1 - sizeof(U32))
		if readLE32(src, int(matchIndex)+lastAt) != last {
			continue
		}
		// potentially better. ip is 8 bytes before iLimit at least.
		match := int(matchIndex) - base
		diff := readLE64(src, match) ^ u
		currentMl := 0
		for diff == 0 {
			currentMl += 8
			if ip+currentMl > iLimit-8 {
				for ip+currentMl < iLimit && src[match+currentMl] == src[ip+currentMl] {
					currentMl++
				}
				break
			}
			diff = readLE64(src, match+currentMl) ^ readLE64(src, ip+currentMl)
		}
		if diff != 0 {
			currentMl += bits.TrailingZeros64(diff) >> 3
		}

		// Save best solution
		if currentMl > ml {
			ml = currentMl
			offBase = OFFSET_TO_OFFBASE(curr - matchIndex)
			if ip+currentMl == iLimit {
				matches = 0
				break // best possible, avoids read overflow on next attempt
			}
			lastAt = ml - 3 - base
			last = readLE32(src, ip+ml-3)
		}
	}
	for ; matches != 0 && nbAttempts > 0; matches &= matches - 1 {
		matchIndex := row[(head+uint32(bits.TrailingZeros64(matches)))&rowMask]
		if matchIndex < lowLimit {
			break
		}
		nbAttempts--
		match := int(matchIndex) - s.dictBase
		if readLE32(s.ext, match) != first { // assumption : matchIndex <= dictLimit-4 (by table construction)
			continue
		}
		currentMl := count_2segments(src, ip+4, s.ext, match+4, iLimit, len(s.ext), s.prefixStart) + 4
		if currentMl > ml {
			ml = currentMl
			offBase = OFFSET_TO_OFFBASE(curr - matchIndex)
			if ip+currentMl == iLimit {
				break // best possible, avoids read overflow on next attempt
			}
		}
	}

	// Speed opt: insert current byte into hashtable too. This allows us to avoid one iteration of the loop
	// in row_update_internal() at the next search.
	pos := (head - 1) & rowMask // as in row_update_internalImpl
	if pos == 0 {
		pos = rowMask
	}
	tagTable[relRow] = uint8(pos)
	tagTable[relRow+pos] = uint8(hash)
	row[pos] = curr
	ms.nextToUpdate = curr + 1

	if s.dms == nil {
		return ml, offBase
	}
	if s.mode == dedicatedDictSearch {
		// cctx hash tables are limited in searches, but allow extra searches into DDS
		if searchLog := ms.cParams.searchLog; searchLog > rowLog {
			nbAttempts += 1 << (searchLog - rowLog)
		}
		return s.dds_search(ip, ml, offBase, nbAttempts)
	}
	return s.rowFindDictMatch(ip, ml, offBase, nbAttempts)
}

// rowFindDictMatch searches the rows of an attached dictionary for a match that
// is longer than ml.
func (s *lazySearch) rowFindDictMatch(ip, ml int, offBase, nbAttempts uint32) (int, uint32) {
	src := s.src
	iLimit := len(src)
	curr := uint32(ip + s.base)
	rowLog := s.rowLog
	rowEntries := uint32(1) << rowLog
	rowMask := rowEntries - 1
	u := readLE64(src, ip)
	first := uint32(u)

	dms := s.dms
	dmsHash := s.dmsHash.hash(u)
	dmsRelRow := dmsHash >> ROW_HASH_TAG_BITS << rowLog
	dmsRow := dms.hashTable[dmsRelRow:][:rowEntries]
	dmsTagRow := dms.tagTable[dmsRelRow:][:rowEntries]
	dmsLowestIndex := dms.window.dictLimit
	dict := dms.window.prefix
	dmsBase := dms.window.base

	head := uint32(dmsTagRow[0]) & rowMask
	for matches := row_getMatchMask(dmsTagRow, uint8(dmsHash), head); matches != 0 && nbAttempts > 0; matches &= matches - 1 {
		matchPos := (head + uint32(bits.TrailingZeros64(matches))) & rowMask
		if matchPos == 0 {
			continue
		}
		matchIndex := dmsRow[matchPos]
		if matchIndex < dmsLowestIndex {
			break
		}
		nbAttempts--
		match := int(matchIndex) - dmsBase
		if readLE32(dict, match) != first {
			continue
		}
		currentMl := count_2segments(src, ip+4, dict, match+4, iLimit, len(dict), s.prefixStart) + 4
		if currentMl > ml {
			ml = currentMl
			offBase = OFFSET_TO_OFFBASE(curr - (matchIndex + s.dmsIndexDelta))
			if ip+currentMl == iLimit {
				break
			}
		}
	}
	return ml, offBase
}

// ---- Common parser - lazy strategy ----

// gain returns the value of a match, for the choice between two.
func gain(matchLength, weight int, offBase uint32) int {
	return matchLength*weight - int(highbit32(offBase))
}

func compressBlock_lazy_generic(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int, method searchMethod, depth int, mode dictMode) int {
	ip := istart
	anchor := istart
	iend := istart + srcSize
	ilimit := iend - 8
	if method == search_rowHash {
		ilimit -= ROW_HASH_CACHE_SIZE
	}
	s := newLazySearch(ms, iend, method, mode)
	src := s.src
	base := uint32(s.base)
	prefixLowestIndex := s.dictLimit
	prefixLowest := s.prefixStart

	offset_1, offset_2 := rep[0], rep[1]
	var offsetSaved1, offsetSaved2 uint32

	isDxS := mode == dictMatchState || mode == dedicatedDictSearch
	var segs segments
	dictLowest := 0
	dictAndPrefixLength := ip - prefixLowest
	if isDxS {
		segs, _ = dictMatchStateSegments(ms, iend, prefixLowestIndex)
		dictLowest = int(s.dms.window.dictLimit) - s.dms.window.base
		dictAndPrefixLength += len(segs.dict) - dictLowest
	}

	// repMatch returns the length of the match of ip and the offset, or 0 if it
	// is less than 4. It is for isDxS.
	repMatch := func(ip int, offset uint32) int {
		repIndex := uint32(ip) + base - offset
		if index_overlap_check(prefixLowestIndex, repIndex) {
			repBase, repMatch := segs.segment(repIndex)
			if readLE32(repBase, repMatch) == readLE32(src, ip) {
				return segs.count(ip+4, repBase, repMatch+4) + 4
			}
		}
		return 0
	}

	if dictAndPrefixLength == 0 {
		ip++
	}
	if mode == noDict {
		curr := uint32(ip) + base
		windowLow := getLowestPrefixIndex(ms, curr, ms.cParams.windowLog)
		maxRep := curr - windowLow
		if offset_2 > maxRep {
			offsetSaved2, offset_2 = offset_2, 0
		}
		if offset_1 > maxRep {
			offsetSaved1, offset_1 = offset_1, 0
		}
	}

	// Reset the lazy skipping state
	ms.lazySkipping = false

	// Match Loop
	for ip < ilimit {
		matchLength := 0
		offBase := uint32(REPCODE1_TO_OFFBASE)
		start := ip + 1

		// check repCode
		if isDxS {
			matchLength = repMatch(ip+1, offset_1)
		} else if offset_1 > 0 && readLE32(src, ip+1-int(offset_1)) == readLE32(src, ip+1) {
			matchLength = count(src, ip+1+4, src, ip+1+4-int(offset_1), iend) + 4
		}

		if matchLength == 0 || depth > 0 {
			// first search (depth 0)
			if ml2, offbaseFound := s.searchMax(ip); ml2 > matchLength {
				matchLength, start, offBase = ml2, ip, offbaseFound
			}

			if matchLength < 4 {
				step := (ip-anchor)>>kSearchStrength + 1 // jump faster over incompressible sections
				ip += step
				// Enter the lazy skipping mode once we are skipping more than 8 bytes at a time.
				// In this mode we stop inserting every position into our tables, and only insert
				// positions that we search, which is one in step positions.
				// The exact cutoff is flexible, I've just chosen a number that is reasonably high,
				// so we minimize the compression ratio loss in "normal" scenarios. This mode gets
				// triggered once we've gone 2KB without finding any matches.
				ms.lazySkipping = step > kLazySkippingStep
				continue
			}

			// let's try to find a better solution
			for depth >= 1 && ip < ilimit {
				ip++
				mlRep := 0
				if isDxS {
					mlRep = repMatch(ip, offset_1)
				} else if offset_1 > 0 && readLE32(src, ip) == readLE32(src, ip-int(offset_1)) {
					mlRep = count(src, ip+4, src, ip+4-int(offset_1), iend) + 4
				}
				if mlRep >= 4 && mlRep*3 > gain(matchLength, 3, offBase)+1 {
					matchLength, offBase, start = mlRep, REPCODE1_TO_OFFBASE, ip
				}
				ml2, ofbCandidate := s.searchMax(ip)
				if ml2 >= 4 && gain(ml2, 4, ofbCandidate) > gain(matchLength, 4, offBase)+4 {
					matchLength, offBase, start = ml2, ofbCandidate, ip
					continue // search a better one
				}

				// let's find an even better one
				if depth == 2 && ip < ilimit {
					ip++
					mlRep := 0
					if isDxS {
						mlRep = repMatch(ip, offset_1)
					} else if offset_1 > 0 && readLE32(src, ip) == readLE32(src, ip-int(offset_1)) {
						mlRep = count(src, ip+4, src, ip+4-int(offset_1), iend) + 4
					}
					if mlRep >= 4 && mlRep*4 > gain(matchLength, 4, offBase)+1 {
						matchLength, offBase, start = mlRep, REPCODE1_TO_OFFBASE, ip
					}
					ml2, ofbCandidate := s.searchMax(ip)
					if ml2 >= 4 && gain(ml2, 4, ofbCandidate) > gain(matchLength, 4, offBase)+7 {
						matchLength, offBase, start = ml2, ofbCandidate, ip
						continue
					}
				}
				break // nothing found : store previous solution
			}

			// catch up
			if OFFBASE_IS_OFFSET(offBase) {
				offset := OFFBASE_TO_OFFSET(offBase)
				segment, match, mStart := src, start-int(offset), prefixLowest // only search for offset within prefix
				if isDxS {
					matchIndex := uint32(start) + base - offset
					segment, match = segs.segment(matchIndex)
					if matchIndex < prefixLowestIndex {
						mStart = dictLowest
					}
				}
				for start > anchor && match > mStart && src[start-1] == segment[match-1] {
					start--
					match--
					matchLength++
				} // catch up
				offset_2 = offset_1
				offset_1 = offset
			}
		}

		// store sequence
		seqStore.storeSeq(start-anchor, src, anchor, offBase, matchLength)
		ip = start + matchLength
		anchor = ip

		// We've found a match, disable lazy skipping mode
		ms.lazySkipping = false

		// check immediate repcode
		for ip <= ilimit {
			if isDxS {
				matchLength = repMatch(ip, offset_2)
				if matchLength == 0 {
					break
				}
			} else {
				if offset_2 == 0 || readLE32(src, ip) != readLE32(src, ip-int(offset_2)) {
					break
				}
				matchLength = count(src, ip+4, src, ip+4-int(offset_2), iend) + 4
			}
			// store sequence
			offset_1, offset_2 = offset_2, offset_1 // swap repcodes
			seqStore.storeSeq(0, src, anchor, REPCODE1_TO_OFFBASE, matchLength)
			ip += matchLength
			anchor = ip
		}
	}

	// save reps for next block
	saveReps(rep, offset_1, offset_2, offsetSaved1, offsetSaved2)

	// Return the last literals size
	return iend - anchor
}

func compressBlock_greedy(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	return compressBlock_lazy_generic(ms, seqStore, rep, istart, srcSize, search_hashChain, 0, noDict)
}

func compressBlock_greedy_dictMatchState(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	return compressBlock_lazy_generic(ms, seqStore, rep, istart, srcSize, search_hashChain, 0, dictMatchState)
}

func compressBlock_greedy_dedicatedDictSearch(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	return compressBlock_lazy_generic(ms, seqStore, rep, istart, srcSize, search_hashChain, 0, dedicatedDictSearch)
}

func compressBlock_greedy_row(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	return compressBlock_lazy_generic(ms, seqStore, rep, istart, srcSize, search_rowHash, 0, noDict)
}

func compressBlock_greedy_dictMatchState_row(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	return compressBlock_lazy_generic(ms, seqStore, rep, istart, srcSize, search_rowHash, 0, dictMatchState)
}

func compressBlock_greedy_dedicatedDictSearch_row(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	return compressBlock_lazy_generic(ms, seqStore, rep, istart, srcSize, search_rowHash, 0, dedicatedDictSearch)
}

func compressBlock_lazy(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	return compressBlock_lazy_generic(ms, seqStore, rep, istart, srcSize, search_hashChain, 1, noDict)
}

func compressBlock_lazy_dictMatchState(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	return compressBlock_lazy_generic(ms, seqStore, rep, istart, srcSize, search_hashChain, 1, dictMatchState)
}

func compressBlock_lazy_dedicatedDictSearch(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	return compressBlock_lazy_generic(ms, seqStore, rep, istart, srcSize, search_hashChain, 1, dedicatedDictSearch)
}

func compressBlock_lazy_row(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	return compressBlock_lazy_generic(ms, seqStore, rep, istart, srcSize, search_rowHash, 1, noDict)
}

func compressBlock_lazy_dictMatchState_row(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	return compressBlock_lazy_generic(ms, seqStore, rep, istart, srcSize, search_rowHash, 1, dictMatchState)
}

func compressBlock_lazy_dedicatedDictSearch_row(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	return compressBlock_lazy_generic(ms, seqStore, rep, istart, srcSize, search_rowHash, 1, dedicatedDictSearch)
}

func compressBlock_lazy2(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	return compressBlock_lazy_generic(ms, seqStore, rep, istart, srcSize, search_hashChain, 2, noDict)
}

func compressBlock_lazy2_dictMatchState(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	return compressBlock_lazy_generic(ms, seqStore, rep, istart, srcSize, search_hashChain, 2, dictMatchState)
}

func compressBlock_lazy2_dedicatedDictSearch(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	return compressBlock_lazy_generic(ms, seqStore, rep, istart, srcSize, search_hashChain, 2, dedicatedDictSearch)
}

func compressBlock_lazy2_row(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	return compressBlock_lazy_generic(ms, seqStore, rep, istart, srcSize, search_rowHash, 2, noDict)
}

func compressBlock_lazy2_dictMatchState_row(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	return compressBlock_lazy_generic(ms, seqStore, rep, istart, srcSize, search_rowHash, 2, dictMatchState)
}

func compressBlock_lazy2_dedicatedDictSearch_row(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	return compressBlock_lazy_generic(ms, seqStore, rep, istart, srcSize, search_rowHash, 2, dedicatedDictSearch)
}

func compressBlock_btlazy2(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	return compressBlock_lazy_generic(ms, seqStore, rep, istart, srcSize, search_binaryTree, 2, noDict)
}

func compressBlock_btlazy2_dictMatchState(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	return compressBlock_lazy_generic(ms, seqStore, rep, istart, srcSize, search_binaryTree, 2, dictMatchState)
}

func compressBlock_lazy_extDict_generic(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int, method searchMethod, depth int) int {
	ip := istart
	anchor := istart
	iend := istart + srcSize
	ilimit := iend - 8
	if method == search_rowHash {
		ilimit -= ROW_HASH_CACHE_SIZE
	}
	s := newLazySearch(ms, iend, method, extDict)
	src := s.src
	base := uint32(s.base)
	dictLimit := s.dictLimit
	prefixStart := s.prefixStart
	segs := extDictSegments(ms, iend, dictLimit)
	dictStart := int(ms.window.lowLimit) - s.dictBase
	windowLog := ms.cParams.windowLog

	offset_1, offset_2 := rep[0], rep[1]

	// repMatch returns the length of the match of ip and the offset, or 0 if it
	// is less than 4.
	repMatch := func(ip int, offset uint32) int {
		curr := uint32(ip) + base
		windowLow := getLowestMatchIndex(ms, curr, windowLog)
		repIndex := curr - offset
		if index_overlap_check(dictLimit, repIndex) && offset <= curr-windowLow { // equivalent to `curr > repIndex >= windowLow`
			repBase, repMatch := segs.segment(repIndex)
			if readLE32(repBase, repMatch) == readLE32(src, ip) {
				return segs.count(ip+4, repBase, repMatch+4) + 4
			}
		}
		return 0
	}

	// Reset the lazy skipping state
	ms.lazySkipping = false

	// init
	if ip == prefixStart {
		ip++
	}

	// Match Loop
	for ip < ilimit {
		offBase := uint32(REPCODE1_TO_OFFBASE)
		start := ip + 1

		// check repCode
		matchLength := repMatch(ip+1, offset_1) // note: we are searching at curr+1

		if matchLength == 0 || depth > 0 {
			// first search (depth 0)
			if ml2, ofbCandidate := s.searchMax(ip); ml2 > matchLength {
				matchLength, start, offBase = ml2, ip, ofbCandidate
			}

			if matchLength < 4 {
				step := (ip - anchor) >> kSearchStrength
				ip += step + 1 // jump faster over incompressible sections
				// Enter the lazy skipping mode once we are skipping more than 8 bytes at a time.
				ms.lazySkipping = step > kLazySkippingStep
				continue
			}

			// let's try to find a better solution
			for depth >= 1 && ip < ilimit {
				ip++
				// check repCode
				repLength := repMatch(ip, offset_1)
				if repLength >= 4 && repLength*3 > gain(matchLength, 3, offBase)+1 {
					matchLength, offBase, start = repLength, REPCODE1_TO_OFFBASE, ip
				}

				// search match, depth 1
				ml2, ofbCandidate := s.searchMax(ip)
				if ml2 >= 4 && gain(ml2, 4, ofbCandidate) > gain(matchLength, 4, offBase)+4 {
					matchLength, offBase, start = ml2, ofbCandidate, ip
					continue // search a better one
				}

				// let's find an even better one
				if depth == 2 && ip < ilimit {
					ip++
					// check repCode
					repLength := repMatch(ip, offset_1)
					if repLength >= 4 && repLength*4 > gain(matchLength, 4, offBase)+1 {
						matchLength, offBase, start = repLength, REPCODE1_TO_OFFBASE, ip
					}

					// search match, depth 2
					ml2, ofbCandidate := s.searchMax(ip)
					if ml2 >= 4 && gain(ml2, 4, ofbCandidate) > gain(matchLength, 4, offBase)+7 {
						matchLength, offBase, start = ml2, ofbCandidate, ip
						continue
					}
				}
				break // nothing found : store previous solution
			}

			// catch up
			if OFFBASE_IS_OFFSET(offBase) {
				offset := OFFBASE_TO_OFFSET(offBase)
				matchIndex := uint32(start) + base - offset
				segment, match := segs.segment(matchIndex)
				mStart := prefixStart
				if matchIndex < dictLimit {
					mStart = dictStart
				}
				for start > anchor && match > mStart && src[start-1] == segment[match-1] {
					start--
					match--
					matchLength++
				} // catch up
				offset_2 = offset_1
				offset_1 = offset
			}
		}

		// store sequence
		seqStore.storeSeq(start-anchor, src, anchor, offBase, matchLength)
		ip = start + matchLength
		anchor = ip

		// We've found a match, disable lazy skipping mode
		ms.lazySkipping = false

		// check immediate repcode
		for ip <= ilimit {
			matchLength = repMatch(ip, offset_2)
			if matchLength == 0 {
				break
			}
			// repcode detected we should take it
			offset_1, offset_2 = offset_2, offset_1 // swap offset history
			seqStore.storeSeq(0, src, anchor, REPCODE1_TO_OFFBASE, matchLength)
			ip += matchLength
			anchor = ip
		}
	}

	// Save reps for next block
	rep[0] = offset_1
	rep[1] = offset_2

	// Return the last literals size
	return iend - anchor
}

func compressBlock_greedy_extDict(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	return compressBlock_lazy_extDict_generic(ms, seqStore, rep, istart, srcSize, search_hashChain, 0)
}

func compressBlock_greedy_extDict_row(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	return compressBlock_lazy_extDict_generic(ms, seqStore, rep, istart, srcSize, search_rowHash, 0)
}

func compressBlock_lazy_extDict(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	return compressBlock_lazy_extDict_generic(ms, seqStore, rep, istart, srcSize, search_hashChain, 1)
}

func compressBlock_lazy_extDict_row(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	return compressBlock_lazy_extDict_generic(ms, seqStore, rep, istart, srcSize, search_rowHash, 1)
}

func compressBlock_lazy2_extDict(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	return compressBlock_lazy_extDict_generic(ms, seqStore, rep, istart, srcSize, search_hashChain, 2)
}

func compressBlock_lazy2_extDict_row(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	return compressBlock_lazy_extDict_generic(ms, seqStore, rep, istart, srcSize, search_rowHash, 2)
}

func compressBlock_btlazy2_extDict(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	return compressBlock_lazy_extDict_generic(ms, seqStore, rep, istart, srcSize, search_binaryTree, 2)
}
