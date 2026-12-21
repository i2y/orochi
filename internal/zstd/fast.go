// Go translation of zstd 1.6.0's lib/compress/zstd_fast.c.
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

func fillHashTableForCDict(ms *matchState, end int, dtlm dictTableLoadMethod) {
	hashTable := ms.hashTable
	h := newMlsHash(ms.cParams.hashLog+SHORT_CACHE_TAG_BITS, ms.cParams.minMatch)
	src := ms.window.prefix
	base := uint32(ms.window.base)
	iend := end - HASH_READ_SIZE
	const fastHashFillStep = 3

	// Always insert every fastHashFillStep position into the hash table.
	// Insert the other positions if their hash entry is empty.
	for ip := int(ms.nextToUpdate - base); ip+fastHashFillStep < iend+2; ip += fastHashFillStep {
		curr := uint32(ip) + base
		writeTaggedIndex(hashTable, h.hash(readLE64(src, ip)), curr)

		if dtlm == dtlm_fast {
			continue
		}
		// Only load extra positions for dtlm_full
		for p := 1; p < fastHashFillStep; p++ {
			hashAndTag := h.hash(readLE64(src, ip+p))
			if hashTable[hashAndTag>>SHORT_CACHE_TAG_BITS] == 0 { // not yet filled
				writeTaggedIndex(hashTable, hashAndTag, curr+uint32(p))
			}
		}
	}
}

func fillHashTableForCCtx(ms *matchState, end int, dtlm dictTableLoadMethod) {
	hashTable := ms.hashTable
	h := newMlsHash(ms.cParams.hashLog, ms.cParams.minMatch)
	src := ms.window.prefix
	base := uint32(ms.window.base)
	iend := end - HASH_READ_SIZE
	const fastHashFillStep = 3

	// Always insert every fastHashFillStep position into the hash table.
	// Insert the other positions if their hash entry is empty.
	for ip := int(ms.nextToUpdate - base); ip+fastHashFillStep < iend+2; ip += fastHashFillStep {
		curr := uint32(ip) + base
		hashTable[h.hash(readLE64(src, ip))] = curr
		if dtlm == dtlm_fast {
			continue
		}
		// Only load extra positions for dtlm_full
		for p := 1; p < fastHashFillStep; p++ {
			hash := h.hash(readLE64(src, ip+p))
			if hashTable[hash] == 0 { // not yet filled
				hashTable[hash] = curr + uint32(p)
			}
		}
	}
}

// fillHashTable fills the hash table from nextToUpdate to the position end.
func fillHashTable(ms *matchState, end int, dtlm dictTableLoadMethod, tfp tableFillPurpose) {
	if tfp == tfp_forCDict {
		fillHashTableForCDict(ms, end, dtlm)
	} else {
		fillHashTableForCCtx(ms, end, dtlm)
	}
}

// saveReps gives the repcodes for the next block to a block compressor without
// a dictMatchState.
//
// When the repcodes are outside of the prefix, we set them to zero before the loop.
// When the offsets are still zero, we need to restore them after the block to have a correct
// repcode history. If only one offset was invalid, it is easy. The tricky case is when both
// offsets were invalid. We need to figure out which offset to refill with.
//   - If both offsets are zero they are in the same order.
//   - If both offsets are non-zero, we won't restore the offsets from offsetSaved[12].
//   - If only one is zero, we need to decide which offset to restore.
//   - If offset1 is non-zero, then offset2 must be offsetSaved1.
//   - It is impossible for offset2 to be non-zero.
//
// So if offset1 started invalid (offsetSaved1 != 0) and became valid (offset1 != 0), then
// set rep[0] = offset1 and rep[1] = offsetSaved1.
func saveReps(rep *[REP_NUM]uint32, offset1, offset2, offsetSaved1, offsetSaved2 uint32) {
	if offsetSaved1 != 0 && offset1 != 0 {
		offsetSaved2 = offsetSaved1
	}
	if offset1 == 0 {
		offset1 = offsetSaved1
	}
	if offset2 == 0 {
		offset2 = offsetSaved2
	}
	rep[0] = offset1
	rep[1] = offset2
}

// compressBlock_fast is the fast strategy without a dictionary.
//
// If you squint hard enough (and ignore repcodes), the search operation at any
// given position is broken into 4 stages:
//
//  1. Hash   (map position to hash value via input read)
//  2. Lookup (map hash val to index via hashtable read)
//  3. Load   (map index to value at that position via input read)
//  4. Compare
//
// Each of these steps involves a memory read at an address which is computed
// from the previous step. This means these steps must be sequenced and their
// latencies are cumulative.
//
// Rather than do 1->2->3->4 sequentially for a single position before moving
// onto the next, this implementation interleaves these operations across the
// next few positions:
//
//	R = Repcode Read & Compare
//	H = Hash
//	T = Table Lookup
//	M = Match Read & Compare
//
//	Pos | Time -->
//	----+-------------------
//	N   | ... M
//	N+1 | ...   TM
//	N+2 |    R H   T M
//	N+3 |         H    TM
//	N+4 |           R H   T M
//	N+5 |                H   ...
//	N+6 |                  R ...
//
// This is very much analogous to the pipelining of execution in a CPU. And just
// like a CPU, we have to dump the pipeline when we find a match (i.e., take a
// branch).
//
// When this happens, we throw away our current state, and do the following prep
// to re-enter the loop:
//
//	Pos | Time -->
//	----+-------------------
//	N   | H T
//	N+1 |  H
//
// This is also the work we do at the beginning to enter the loop initially.
func compressBlock_fast(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	cParams := &ms.cParams
	h := newMlsHash(cParams.hashLog, cParams.minMatch)
	hashTable := ms.hashTable[:1<<cParams.hashLog]
	stepSize := max(int(cParams.targetLength), 1) + 1 // min 2
	base := uint32(ms.window.base)
	iend := istart + srcSize
	src := ms.window.prefix[:iend]
	endIndex := uint32(iend) + base
	prefixStartIndex := getLowestPrefixIndex(ms, endIndex, cParams.windowLog)
	prefixStart := int(prefixStartIndex - base)
	ilimit := iend - HASH_READ_SIZE

	anchor := istart
	ip0 := istart

	rep_offset1 := rep[0]
	rep_offset2 := rep[1]
	var offsetSaved1, offsetSaved2 uint32

	const kStepIncr = 1 << (kSearchStrength - 1)

	if ip0 == prefixStart {
		ip0++
	}
	{
		curr := uint32(ip0) + base
		windowLow := getLowestPrefixIndex(ms, curr, cParams.windowLog)
		maxRep := curr - windowLow
		if rep_offset2 > maxRep {
			offsetSaved2, rep_offset2 = rep_offset2, 0
		}
		if rep_offset1 > maxRep {
			offsetSaved1, rep_offset1 = rep_offset1, 0
		}
	}

	// start each op
	for {
		// ip0 and ip1 are always adjacent. The targetLength skipping and
		// uncompressibility acceleration is applied to every other position,
		// matching the behavior of #1562. step therefore represents the gap
		// between pairs of positions, from ip0 to ip2 or ip1 to ip3.
		step := stepSize
		nextStep := ip0 + kStepIncr

		// calculate positions, ip0 - anchor == 0, so we skip step calc
		ip1 := ip0 + 1
		ip2 := ip0 + step
		ip3 := ip2 + 1

		if ip3 >= ilimit {
			break
		}

		// orochi: u0 and u1 hold the 8 bytes at ip0 and ip1, of which the hash
		// and the comparison take what they need.
		u0 := readLE64(src, ip0)
		u1 := readLE64(src, ip1)
		hash0 := h.hash(u0)
		hash1 := h.hash(u1)

		matchIdx := hashTable[hash0]

		var current0, offcode uint32
		var match0, mLength int
		found := false // a match at matchIdx, and not the repcode
		for {
			u2 := readLE64(src, ip2)

			// write back hash table entry
			current0 = uint32(ip0) + base
			hashTable[hash0] = current0

			// check repcode at ip[2]
			if rep_offset1 > 0 && uint32(u2) == readLE32(src, ip2-int(rep_offset1)) {
				ip0 = ip2
				match0 = ip0 - int(rep_offset1)
				mLength = 4
				if src[ip0-1] == src[match0-1] {
					ip0--
					match0--
					mLength++
				}
				offcode = REPCODE1_TO_OFFBASE

				// Write next hash table entry: it's already calculated.
				// This write is known to be safe because ip1 is before the
				// repcode (ip2).
				hashTable[hash1] = uint32(ip1) + base
				break
			}

			if matchIdx >= prefixStartIndex && uint32(u0) == readLE32(src, int(matchIdx-base)) {
				// Write next hash table entry (it's already calculated).
				// This write is known to be safe because the ip1 == ip0 + 1,
				// so searching will resume after ip1
				hashTable[hash1] = uint32(ip1) + base
				found = true
				break
			}

			// lookup ip[1]
			matchIdx = hashTable[hash1]

			// hash ip[2]
			hash0 = hash1
			hash1 = h.hash(u2)

			// advance to next positions
			ip0 = ip1
			ip1 = ip2
			ip2 = ip3
			u0 = u1
			u1 = u2

			// write back hash table entry
			current0 = uint32(ip0) + base
			hashTable[hash0] = current0

			if matchIdx >= prefixStartIndex && uint32(u0) == readLE32(src, int(matchIdx-base)) {
				// Write next hash table entry, since it's already calculated
				if step <= 4 {
					// Avoid writing an index if it's >= position where search will resume.
					// The minimum possible match has length 4, so search can resume at ip0 + 4.
					hashTable[hash1] = uint32(ip1) + base
				}
				found = true
				break
			}

			// lookup ip[1]
			matchIdx = hashTable[hash1]

			// hash ip[2]
			hash0 = hash1
			u0 = u1
			u1 = readLE64(src, ip2)
			hash1 = h.hash(u1)

			// advance to next positions
			ip0 = ip1
			ip1 = ip2
			ip2 = ip0 + step
			ip3 = ip1 + step

			// calculate step
			if ip2 >= nextStep {
				step++
				nextStep += kStepIncr
			}
			if ip3 >= ilimit {
				goto cleanup
			}
		}

		if found { // Requires: ip0, idx
			// Compute the offset code.
			match0 = int(matchIdx - base)
			rep_offset2 = rep_offset1
			rep_offset1 = uint32(ip0 - match0)
			offcode = OFFSET_TO_OFFBASE(rep_offset1)
			mLength = 4

			// Count the backwards match length.
			for ip0 > anchor && match0 > prefixStart && src[ip0-1] == src[match0-1] {
				ip0--
				match0--
				mLength++
			}
		}

		// match: requires ip0, match0, offcode

		// Count the forward length.
		mLength += count(src, ip0+mLength, src, match0+mLength, iend)

		seqStore.storeSeq(ip0-anchor, src, anchor, offcode, mLength)

		ip0 += mLength
		anchor = ip0

		// Fill table and check for immediate repcode.
		if ip0 <= ilimit {
			// Fill Table
			hashTable[h.hash(readLE64(src, int(current0-base)+2))] = current0 + 2 // here because current+2 could be > iend-8
			hashTable[h.hash(readLE64(src, ip0-2))] = uint32(ip0-2) + base

			if rep_offset2 > 0 { // rep_offset2==0 means rep_offset2 is invalidated
				for ip0 <= ilimit && readLE32(src, ip0) == readLE32(src, ip0-int(rep_offset2)) {
					// store sequence
					rLength := count(src, ip0+4, src, ip0+4-int(rep_offset2), iend) + 4
					rep_offset1, rep_offset2 = rep_offset2, rep_offset1 // swap rep_offset2 <=> rep_offset1
					hashTable[h.hash(readLE64(src, ip0))] = uint32(ip0) + base
					ip0 += rLength
					seqStore.storeSeq(0 /*litLen*/, src, anchor, REPCODE1_TO_OFFBASE, rLength)
					anchor = ip0
				}
			}
		}
	}

cleanup:
	// Note that there are probably still a couple positions one could search.
	// However, it seems to be a meaningful performance hit to try to search
	// them. So let's not.

	// save reps for next block
	saveReps(rep, rep_offset1, rep_offset2, offsetSaved1, offsetSaved2)

	// Return the last literals size
	return iend - anchor
}

func compressBlock_fast_dictMatchState(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	cParams := &ms.cParams
	h := newMlsHash(cParams.hashLog, cParams.minMatch)
	hashTable := ms.hashTable[:1<<cParams.hashLog]
	// support stepSize of 0
	stepSize := max(int(cParams.targetLength), 1)
	base := uint32(ms.window.base)
	iend := istart + srcSize
	src := ms.window.prefix[:iend]
	ip0 := istart
	ip1 := ip0 + stepSize
	anchor := istart
	prefixStartIndex := ms.window.dictLimit
	prefixStart := int(prefixStartIndex - base)
	ilimit := iend - HASH_READ_SIZE
	offset_1, offset_2 := rep[0], rep[1]

	dms := ms.dictMatchState
	dictHashTable := dms.hashTable[:1<<dms.cParams.hashLog]
	dictStartIndex := dms.window.dictLimit
	dictBase := uint32(dms.window.base)
	dict := dms.window.prefix
	dictStart := int(dictStartIndex - dictBase)
	dictEnd := len(dict)
	dictIndexDelta := prefixStartIndex - dms.window.end()
	dictAndPrefixLength := istart - prefixStart + dictEnd - dictStart
	dictH := newMlsHash(dms.cParams.hashLog+SHORT_CACHE_TAG_BITS, cParams.minMatch)

	// repMatch4 tells if the 4 bytes u are those of the index repIndex.
	repMatch4 := func(repIndex, u uint32) bool {
		if !index_overlap_check(prefixStartIndex, repIndex) {
			return false
		}
		if repIndex < prefixStartIndex {
			return readLE32(dict, int(repIndex-dictIndexDelta-dictBase)) == u
		}
		return readLE32(src, int(repIndex-base)) == u
	}
	// repLength returns the length of the match of ip and repIndex.
	repLength := func(ip int, repIndex uint32) int {
		if repIndex < prefixStartIndex {
			return count_2segments(src, ip+4, dict, int(repIndex-dictIndexDelta-dictBase)+4, iend, dictEnd, prefixStart) + 4
		}
		return count(src, ip+4, src, int(repIndex-base)+4, iend) + 4
	}

	// init
	if dictAndPrefixLength == 0 {
		ip0++
	}

	// Outer search loop
outer:
	for ip1 <= ilimit { // repcode check at (ip0 + 1) is safe because ip0 < ip1
		var mLength int
		u0 := readLE64(src, ip0)
		hash0 := h.hash(u0)

		dictHashAndTag0 := dictH.hash(u0)
		dictMatchIndexAndTag := dictHashTable[dictHashAndTag0>>SHORT_CACHE_TAG_BITS]
		dictTagsMatch := comparePackedTags(dictMatchIndexAndTag, dictHashAndTag0)

		matchIndex := hashTable[hash0]
		curr := uint32(ip0) + base
		step := stepSize
		const kStepIncr = 1 << kSearchStrength
		nextStep := ip0 + kStepIncr

		// Inner search loop
		for {
			repIndex := curr + 1 - offset_1
			u1 := readLE64(src, ip1)
			hash1 := h.hash(u1)
			dictHashAndTag1 := dictH.hash(u1)
			hashTable[hash0] = curr // update hash table

			if repMatch4(repIndex, uint32(u0>>8)) {
				mLength = repLength(ip0+1, repIndex)
				ip0++
				seqStore.storeSeq(ip0-anchor, src, anchor, REPCODE1_TO_OFFBASE, mLength)
				break
			}

			if dictTagsMatch {
				// Found a possible dict match
				dictMatchIndex := dictMatchIndexAndTag >> SHORT_CACHE_TAG_BITS
				dictMatch := int(dictMatchIndex - dictBase)
				if dictMatchIndex > dictStartIndex && readLE32(dict, dictMatch) == uint32(u0) {
					// To replicate extDict parse behavior, we only use dict matches when the normal matchIndex is invalid
					if matchIndex <= prefixStartIndex {
						offset := curr - dictMatchIndex - dictIndexDelta
						mLength = count_2segments(src, ip0+4, dict, dictMatch+4, iend, dictEnd, prefixStart) + 4
						for ip0 > anchor && dictMatch > dictStart && src[ip0-1] == dict[dictMatch-1] {
							ip0--
							dictMatch--
							mLength++
						} // catch up
						offset_2 = offset_1
						offset_1 = offset
						seqStore.storeSeq(ip0-anchor, src, anchor, OFFSET_TO_OFFBASE(offset), mLength)
						break
					}
				}
			}

			if matchIndex >= prefixStartIndex && uint32(u0) == readLE32(src, int(matchIndex-base)) {
				// found a regular match of size >= 4
				match := int(matchIndex - base)
				offset := uint32(ip0 - match)
				mLength = count(src, ip0+4, src, match+4, iend) + 4
				for ip0 > anchor && match > prefixStart && src[ip0-1] == src[match-1] {
					ip0--
					match--
					mLength++
				} // catch up
				offset_2 = offset_1
				offset_1 = offset
				seqStore.storeSeq(ip0-anchor, src, anchor, OFFSET_TO_OFFBASE(offset), mLength)
				break
			}

			// Prepare for next iteration
			dictMatchIndexAndTag = dictHashTable[dictHashAndTag1>>SHORT_CACHE_TAG_BITS]
			dictTagsMatch = comparePackedTags(dictMatchIndexAndTag, dictHashAndTag1)
			matchIndex = hashTable[hash1]

			if ip1 >= nextStep {
				step++
				nextStep += kStepIncr
			}
			ip0 = ip1
			ip1 = ip1 + step
			if ip1 > ilimit {
				break outer
			}

			curr = uint32(ip0) + base
			hash0 = hash1
			u0 = u1
		} // end inner search loop

		// match found
		ip0 += mLength
		anchor = ip0

		if ip0 <= ilimit {
			// Fill Table
			hashTable[h.hash(readLE64(src, int(curr-base)+2))] = curr + 2 // here because curr+2 could be > iend-8
			hashTable[h.hash(readLE64(src, ip0-2))] = uint32(ip0-2) + base

			// check immediate repcode
			for ip0 <= ilimit {
				current2 := uint32(ip0) + base
				repIndex2 := current2 - offset_2
				if !repMatch4(repIndex2, readLE32(src, ip0)) {
					break
				}
				repLength2 := repLength(ip0, repIndex2)
				offset_1, offset_2 = offset_2, offset_1 // swap offset_2 <=> offset_1
				seqStore.storeSeq(0, src, anchor, REPCODE1_TO_OFFBASE, repLength2)
				hashTable[h.hash(readLE64(src, ip0))] = current2
				ip0 += repLength2
				anchor = ip0
			}
		}

		// Prepare for next iteration
		ip1 = ip0 + stepSize
	}

	// save reps for next block
	rep[0] = offset_1
	rep[1] = offset_2

	// Return the last literals size
	return iend - anchor
}

func compressBlock_fast_extDict(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	cParams := &ms.cParams
	h := newMlsHash(cParams.hashLog, cParams.minMatch)
	hashTable := ms.hashTable[:1<<cParams.hashLog]
	// support stepSize of 0
	stepSize := max(int(cParams.targetLength), 1) + 1
	base := uint32(ms.window.base)
	dictBase := uint32(ms.window.dictBase)
	iend := istart + srcSize
	src := ms.window.prefix[:iend]
	anchor := istart
	endIndex := uint32(iend) + base
	lowLimit := getLowestMatchIndex(ms, endIndex, cParams.windowLog)
	dictStartIndex := lowLimit
	dictStart := int(dictStartIndex - dictBase)
	prefixStartIndex := max(ms.window.dictLimit, lowLimit)
	prefixStart := int(prefixStartIndex - base)
	ilimit := iend - 8
	offset_1, offset_2 := rep[0], rep[1]
	var offsetSaved1, offsetSaved2 uint32

	// switch to "regular" variant if extDict is invalidated due to maxDistance
	if prefixStartIndex == dictStartIndex {
		return compressBlock_fast(ms, seqStore, rep, istart, srcSize)
	}
	dictEnd := int(prefixStartIndex - dictBase)
	dict := ms.window.ext[:dictEnd]

	// segment returns the segment that has the index idx, and its position there.
	segment := func(idx uint32) ([]byte, int) {
		if idx < prefixStartIndex {
			return dict, int(idx - dictBase)
		}
		return src, int(idx - base)
	}

	ip0 := istart
	{
		curr := uint32(ip0) + base
		maxRep := curr - dictStartIndex
		if offset_2 >= maxRep {
			offsetSaved2, offset_2 = offset_2, 0
		}
		if offset_1 >= maxRep {
			offsetSaved1, offset_1 = offset_1, 0
		}
	}

	const kStepIncr = 1 << (kSearchStrength - 1)

	// start each op
	for {
		step := stepSize
		nextStep := ip0 + kStepIncr

		// calculate positions, ip0 - anchor == 0, so we skip step calc
		ip1 := ip0 + 1
		ip2 := ip0 + step
		ip3 := ip2 + 1

		if ip3 >= ilimit {
			break
		}

		u0 := readLE64(src, ip0)
		u1 := readLE64(src, ip1)
		hash0 := h.hash(u0)
		hash1 := h.hash(u1)

		idx := hashTable[hash0]

		var current0, offcode uint32
		var mLength, match0 int
		var matchBase []byte // the segment of match0
		found := false       // a match at idx, and not the repcode
		for {
			u2 := readLE64(src, ip2)
			{ // load repcode match for ip[2]
				repIndex := uint32(ip2) + base - offset_1

				// write back hash table entry
				current0 = uint32(ip0) + base
				hashTable[hash0] = current0

				if prefixStartIndex-repIndex >= 4 && // intentional underflow
					offset_1 > 0 {
					// check repcode at ip[2]
					matchBase, match0 = segment(repIndex)
					if readLE32(matchBase, match0) == uint32(u2) {
						ip0 = ip2
						mLength = 4
						if src[ip0-1] == matchBase[match0-1] {
							ip0--
							match0--
							mLength++
						}
						offcode = REPCODE1_TO_OFFBASE
						break
					}
				}
			}

			// check match at ip[0]
			if idx >= dictStartIndex {
				matchBase, match0 = segment(idx)
				if readLE32(matchBase, match0) == uint32(u0) {
					found = true // found a match!
					break
				}
			}

			// lookup ip[1]
			idx = hashTable[hash1]

			// hash ip[2]
			hash0 = hash1
			hash1 = h.hash(u2)

			// advance to next positions
			ip0 = ip1
			ip1 = ip2
			ip2 = ip3
			u0 = u1
			u1 = u2

			// write back hash table entry
			current0 = uint32(ip0) + base
			hashTable[hash0] = current0

			// check match at ip[0]
			if idx >= dictStartIndex {
				matchBase, match0 = segment(idx)
				if readLE32(matchBase, match0) == uint32(u0) {
					found = true // found a match!
					break
				}
			}

			// lookup ip[1]
			idx = hashTable[hash1]

			// hash ip[2]
			hash0 = hash1
			u0 = u1
			u1 = readLE64(src, ip2)
			hash1 = h.hash(u1)

			// advance to next positions
			ip0 = ip1
			ip1 = ip2
			ip2 = ip0 + step
			ip3 = ip1 + step

			// calculate step
			if ip2 >= nextStep {
				step++
				nextStep += kStepIncr
			}
			if ip3 >= ilimit {
				goto cleanup
			}
		}

		if found { // Requires: ip0, idx, matchBase, match0
			// Compute the offset code.
			offset_2 = offset_1
			offset_1 = current0 - idx
			offcode = OFFSET_TO_OFFBASE(offset_1)
			mLength = 4

			// Count the backwards match length.
			lowMatch := prefixStart
			if idx < prefixStartIndex {
				lowMatch = dictStart
			}
			for ip0 > anchor && match0 > lowMatch && src[ip0-1] == matchBase[match0-1] {
				ip0--
				match0--
				mLength++
			}
		}

		// match: requires ip0, match0, offcode, matchBase

		// Count the forward length.
		mLength += count_2segments(src, ip0+mLength, matchBase, match0+mLength, iend, len(matchBase), prefixStart)

		seqStore.storeSeq(ip0-anchor, src, anchor, offcode, mLength)

		ip0 += mLength
		anchor = ip0

		// write next hash table entry
		if ip1 < ip0 {
			hashTable[hash1] = uint32(ip1) + base
		}

		// Fill table and check for immediate repcode.
		if ip0 <= ilimit {
			// Fill Table
			hashTable[h.hash(readLE64(src, int(current0-base)+2))] = current0 + 2 // here because current+2 could be > iend-8
			hashTable[h.hash(readLE64(src, ip0-2))] = uint32(ip0-2) + base

			for ip0 <= ilimit {
				repIndex2 := uint32(ip0) + base - offset_2
				if !(index_overlap_check(prefixStartIndex, repIndex2) && offset_2 > 0) {
					break
				}
				repBase, repMatch2 := segment(repIndex2)
				if readLE32(repBase, repMatch2) != readLE32(src, ip0) {
					break
				}
				repLength2 := count_2segments(src, ip0+4, repBase, repMatch2+4, iend, len(repBase), prefixStart) + 4
				offset_1, offset_2 = offset_2, offset_1 // swap offset_2 <=> offset_1
				seqStore.storeSeq(0 /*litlen*/, src, anchor, REPCODE1_TO_OFFBASE, repLength2)
				hashTable[h.hash(readLE64(src, ip0))] = uint32(ip0) + base
				ip0 += repLength2
				anchor = ip0
			}
		}
	}

cleanup:
	// Note that there are probably still a couple positions we could search.
	// However, it seems to be a meaningful performance hit to try to search
	// them. So let's not.

	// save reps for next block
	saveReps(rep, offset_1, offset_2, offsetSaved1, offsetSaved2)

	// Return the last literals size
	return iend - anchor
}
