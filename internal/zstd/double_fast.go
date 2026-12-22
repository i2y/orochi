// Go translation of zstd 1.6.0's lib/compress/zstd_double_fast.c.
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

func fillDoubleHashTableForCDict(ms *matchState, end int, dtlm dictTableLoadMethod) {
	hashLarge := ms.hashTable
	hL := newMlsHash(ms.cParams.hashLog+SHORT_CACHE_TAG_BITS, 8)
	hashSmall := ms.chainTable
	hS := newMlsHash(ms.cParams.chainLog+SHORT_CACHE_TAG_BITS, ms.cParams.minMatch)
	src := ms.window.prefix
	base := uint32(ms.window.base)
	iend := end - HASH_READ_SIZE
	const fastHashFillStep = 3

	// Always insert every fastHashFillStep position into the hash tables.
	// Insert the other positions into the large hash table if their entry
	// is empty.
	for ip := int(ms.nextToUpdate - base); ip+fastHashFillStep-1 <= iend; ip += fastHashFillStep {
		curr := uint32(ip) + base
		for i := range fastHashFillStep {
			u := readLE64(src, ip+i)
			lgHashAndTag := hL.hash(u)
			if i == 0 {
				writeTaggedIndex(hashSmall, hS.hash(u), curr)
			}
			if i == 0 || hashLarge[lgHashAndTag>>SHORT_CACHE_TAG_BITS] == 0 {
				writeTaggedIndex(hashLarge, lgHashAndTag, curr+uint32(i))
			}
			// Only load extra positions for dtlm_full
			if dtlm == dtlm_fast {
				break
			}
		}
	}
}

func fillDoubleHashTableForCCtx(ms *matchState, end int, dtlm dictTableLoadMethod) {
	hashLarge := ms.hashTable
	hL := newMlsHash(ms.cParams.hashLog, 8)
	hashSmall := ms.chainTable
	hS := newMlsHash(ms.cParams.chainLog, ms.cParams.minMatch)
	src := ms.window.prefix
	base := uint32(ms.window.base)
	iend := end - HASH_READ_SIZE
	const fastHashFillStep = 3

	// Always insert every fastHashFillStep position into the hash tables.
	// Insert the other positions into the large hash table if their entry
	// is empty.
	for ip := int(ms.nextToUpdate - base); ip+fastHashFillStep-1 <= iend; ip += fastHashFillStep {
		curr := uint32(ip) + base
		for i := range fastHashFillStep {
			u := readLE64(src, ip+i)
			lgHash := hL.hash(u)
			if i == 0 {
				hashSmall[hS.hash(u)] = curr
			}
			if i == 0 || hashLarge[lgHash] == 0 {
				hashLarge[lgHash] = curr + uint32(i)
			}
			// Only load extra positions for dtlm_full
			if dtlm == dtlm_fast {
				break
			}
		}
	}
}

// fillDoubleHashTable fills the hash tables from nextToUpdate to the position
// end.
func fillDoubleHashTable(ms *matchState, end int, dtlm dictTableLoadMethod, tfp tableFillPurpose) {
	if tfp == tfp_forCDict {
		fillDoubleHashTableForCDict(ms, end, dtlm)
	} else {
		fillDoubleHashTableForCCtx(ms, end, dtlm)
	}
}

func compressBlock_doubleFast(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	cParams := &ms.cParams
	hashLong := ms.hashTable[:1<<cParams.hashLog]
	hL := newMlsHash(cParams.hashLog, 8)
	hashSmall := ms.chainTable[:1<<cParams.chainLog]
	hS := newMlsHash(cParams.chainLog, cParams.minMatch)
	base := uint32(ms.window.base)
	anchor := istart
	iend := istart + srcSize
	src := ms.window.prefix[:iend]
	endIndex := uint32(iend) + base
	// presumes that, if there is a dictionary, it must be using Attach mode
	prefixLowestIndex := getLowestPrefixIndex(ms, endIndex, cParams.windowLog)
	prefixLowest := int(prefixLowestIndex - base)
	ilimit := iend - HASH_READ_SIZE
	offset_1, offset_2 := rep[0], rep[1]
	var offsetSaved1, offsetSaved2 uint32

	// how many positions to search before increasing step size
	const kStepIncr = 1 << kSearchStrength

	ip := istart // the current position

	// init
	if ip == prefixLowest {
		ip++
	}
	{
		current := uint32(ip) + base
		windowLow := getLowestPrefixIndex(ms, current, cParams.windowLog)
		maxRep := current - windowLow
		if offset_2 > maxRep {
			offsetSaved2, offset_2 = offset_2, 0
		}
		if offset_1 > maxRep {
			offsetSaved1, offset_1 = offset_1, 0
		}
	}

	// Outer Loop: one iteration per match found and stored
	for {
		var mLength int
		var curr uint32
		step := 1                  // the current step size
		nextStep := ip + kStepIncr // the position at which to increment the step size if no match is found
		ip1 := ip + step           // the next position

		if ip1 > ilimit {
			break
		}

		u0 := readLE64(src, ip) // the 8 bytes at ip
		hl0 := hL.hash(u0)      // the long hash at ip
		idxl0 := hashLong[hl0]  // the long match index for ip

		// Inner Loop: one iteration per search / position
		for {
			hs0 := hS.hash(u0)
			idxs0 := hashSmall[hs0]
			curr = uint32(ip) + base

			hashLong[hl0] = curr
			hashSmall[hs0] = curr // update hash tables

			// check noDict repcode
			if offset_1 > 0 && readLE32(src, ip+1-int(offset_1)) == uint32(u0>>8) {
				mLength = count(src, ip+1+4, src, ip+1+4-int(offset_1), iend) + 4
				ip++
				seqStore.storeSeq(ip-anchor, src, anchor, REPCODE1_TO_OFFBASE, mLength)
				break
			}

			u1 := readLE64(src, ip1) // the 8 bytes at ip1
			hl1 := hL.hash(u1)       // the long hash at ip1
			var match int

			// check prefix long match
			if idxl0 >= prefixLowestIndex && readLE64(src, int(idxl0-base)) == u0 {
				match = int(idxl0 - base)
				mLength = count(src, ip+8, src, match+8, iend) + 8
			} else {
				idxl1 := hashLong[hl1] // the long match index for ip1

				// check prefix short match
				if !(idxs0 >= prefixLowestIndex && readLE32(src, int(idxs0-base)) == uint32(u0)) {
					if ip1 >= nextStep {
						step++
						nextStep += kStepIncr
					}
					ip = ip1
					ip1 += step

					u0 = u1
					hl0 = hl1
					idxl0 = idxl1
					if ip1 > ilimit {
						goto cleanup
					}
					continue
				}

				// short match found: let's check for a longer one
				match = int(idxs0 - base)
				mLength = count(src, ip+4, src, match+4, iend) + 4

				// check long match at +1 position
				if idxl1 > prefixLowestIndex && readLE64(src, int(idxl1-base)) == u1 {
					matchl1 := int(idxl1 - base)
					l1len := count(src, ip1+8, src, matchl1+8, iend) + 8
					if l1len > mLength {
						// use the long match instead
						ip = ip1
						mLength = l1len
						match = matchl1
					}
				}
			}
			offset := uint32(ip - match)
			for ip > anchor && match > prefixLowest && src[ip-1] == src[match-1] {
				ip--
				match--
				mLength++
			} // catch up

			// match found: requires ip, offset, mLength
			offset_2 = offset_1
			offset_1 = offset

			if step < 4 {
				// It is unsafe to write this value back to the hashtable when ip1 is
				// greater than or equal to the new ip we will have after we're done
				// processing this match. Rather than perform that test directly
				// (ip1 >= ip + mLength), which costs speed in practice, we do a simpler
				// more predictable test. The minmatch even if we take a short match is
				// 4 bytes, so as long as step, the distance between ip and ip1
				// (initially) is less than 4, we know ip1 < new ip.
				hashLong[hl1] = uint32(ip1) + base
			}

			seqStore.storeSeq(ip-anchor, src, anchor, OFFSET_TO_OFFBASE(offset), mLength)
			break
		}

		// match stored
		ip += mLength
		anchor = ip

		if ip <= ilimit {
			// Complementary insertion
			// done after iLimit test, as candidates could be > iend-8
			indexToInsert := curr + 2
			u := readLE64(src, int(indexToInsert-base))
			hashLong[hL.hash(u)] = indexToInsert
			hashLong[hL.hash(readLE64(src, ip-2))] = uint32(ip-2) + base
			hashSmall[hS.hash(u)] = indexToInsert
			hashSmall[hS.hash(readLE64(src, ip-1))] = uint32(ip-1) + base

			// check immediate repcode
			for ip <= ilimit && offset_2 > 0 {
				u := readLE64(src, ip)
				if uint32(u) != readLE32(src, ip-int(offset_2)) {
					break
				}
				// store sequence
				rLength := count(src, ip+4, src, ip+4-int(offset_2), iend) + 4
				offset_1, offset_2 = offset_2, offset_1 // swap offset_2 <=> offset_1
				hashSmall[hS.hash(u)] = uint32(ip) + base
				hashLong[hL.hash(u)] = uint32(ip) + base
				seqStore.storeSeq(0, src, anchor, REPCODE1_TO_OFFBASE, rLength)
				ip += rLength
				anchor = ip
			}
		}
	}

cleanup:
	// save reps for next block
	saveReps(rep, offset_1, offset_2, offsetSaved1, offsetSaved2)

	// Return the last literals size
	return iend - anchor
}

func compressBlock_doubleFast_dictMatchState(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	cParams := &ms.cParams
	hashLong := ms.hashTable[:1<<cParams.hashLog]
	hL := newMlsHash(cParams.hashLog, 8)
	hashSmall := ms.chainTable[:1<<cParams.chainLog]
	hS := newMlsHash(cParams.chainLog, cParams.minMatch)
	ip := istart
	anchor := istart
	iend := istart + srcSize
	endIndex := uint32(iend + ms.window.base)
	// presumes that, if there is a dictionary, it must be using Attach mode
	prefixLowestIndex := getLowestPrefixIndex(ms, endIndex, cParams.windowLog)
	ilimit := iend - HASH_READ_SIZE
	offset_1, offset_2 := rep[0], rep[1]

	segs, dictIndexDelta := dictMatchStateSegments(ms, iend, prefixLowestIndex)
	base, src, dict, prefixLowest := segs.base, segs.src, segs.dict, segs.prefixStart

	dms := ms.dictMatchState
	dictHashLong := dms.hashTable[:1<<dms.cParams.hashLog]
	dictHashSmall := dms.chainTable[:1<<dms.cParams.chainLog]
	dictStartIndex := dms.window.dictLimit
	dictBase := uint32(dms.window.base)
	dictStart := int(dictStartIndex - dictBase)
	dictHL := newMlsHash(dms.cParams.hashLog+SHORT_CACHE_TAG_BITS, 8)
	dictHS := newMlsHash(dms.cParams.chainLog+SHORT_CACHE_TAG_BITS, cParams.minMatch)
	dictAndPrefixLength := ip - prefixLowest + len(dict) - dictStart

	// catchUp extends a match backwards, down to the position low of match.
	catchUp := func(segment []byte, match, low int) (n int) {
		for ip > anchor && match > low && src[ip-1] == segment[match-1] {
			ip--
			match--
			n++
		}
		return n
	}

	// init
	if dictAndPrefixLength == 0 {
		ip++
	}

	// Main Search Loop
	for ip < ilimit { // < instead of <=, because repcode check at (ip+1)
		var mLength int
		var offset uint32
		u := readLE64(src, ip)
		h2 := hL.hash(u)
		h := hS.hash(u)
		dictHashAndTagL := dictHL.hash(u)
		dictHashAndTagS := dictHS.hash(u)
		dictMatchIndexAndTagL := dictHashLong[dictHashAndTagL>>SHORT_CACHE_TAG_BITS]
		dictMatchIndexAndTagS := dictHashSmall[dictHashAndTagS>>SHORT_CACHE_TAG_BITS]
		dictTagsMatchL := comparePackedTags(dictMatchIndexAndTagL, dictHashAndTagL)
		dictTagsMatchS := comparePackedTags(dictMatchIndexAndTagS, dictHashAndTagS)
		curr := uint32(ip) + base
		matchIndexL := hashLong[h2]
		matchIndexS := hashSmall[h]
		repIndex := curr + 1 - offset_1
		hashLong[h2] = curr
		hashSmall[h] = curr // update hash tables

		// check repcode
		if index_overlap_check(prefixLowestIndex, repIndex) {
			repBase, repMatch := segs.segment(repIndex)
			if readLE32(repBase, repMatch) == uint32(u>>8) {
				mLength = segs.count(ip+1+4, repBase, repMatch+4) + 4
				ip++
				seqStore.storeSeq(ip-anchor, src, anchor, REPCODE1_TO_OFFBASE, mLength)
				goto match_stored
			}
		}

		if matchIndexL >= prefixLowestIndex && readLE64(src, int(matchIndexL-base)) == u {
			// check prefix long match
			matchLong := int(matchIndexL - base)
			mLength = count(src, ip+8, src, matchLong+8, iend) + 8
			offset = uint32(ip - matchLong)
			mLength += catchUp(src, matchLong, prefixLowest)
			goto match_found
		} else if dictTagsMatchL {
			// check dictMatchState long match
			dictMatchIndexL := dictMatchIndexAndTagL >> SHORT_CACHE_TAG_BITS
			dictMatchL := int(dictMatchIndexL - dictBase)
			if dictMatchIndexL > dictStartIndex && readLE64(dict, dictMatchL) == u {
				mLength = segs.count(ip+8, dict, dictMatchL+8) + 8
				offset = curr - dictMatchIndexL - dictIndexDelta
				mLength += catchUp(dict, dictMatchL, dictStart)
				goto match_found
			}
		}

		if matchIndexS > prefixLowestIndex {
			// short match candidate
			if readLE32(src, int(matchIndexS-base)) != uint32(u) {
				ip += (ip-anchor)>>kSearchStrength + 1
				continue
			}
		} else {
			found := false
			if dictTagsMatchS {
				// check dictMatchState short match
				dictMatchIndexS := dictMatchIndexAndTagS >> SHORT_CACHE_TAG_BITS
				matchIndexS = dictMatchIndexS + dictIndexDelta
				found = dictMatchIndexS > dictStartIndex && readLE32(dict, int(dictMatchIndexS-dictBase)) == uint32(u)
			}
			if !found {
				ip += (ip-anchor)>>kSearchStrength + 1
				continue
			}
		}

		// search next long
		{
			u1 := readLE64(src, ip+1)
			hl3 := hL.hash(u1)
			dictHashAndTagL3 := dictHL.hash(u1)
			matchIndexL3 := hashLong[hl3]
			dictMatchIndexAndTagL3 := dictHashLong[dictHashAndTagL3>>SHORT_CACHE_TAG_BITS]
			dictTagsMatchL3 := comparePackedTags(dictMatchIndexAndTagL3, dictHashAndTagL3)
			hashLong[hl3] = curr + 1

			// check prefix long +1 match
			if matchIndexL3 >= prefixLowestIndex && readLE64(src, int(matchIndexL3-base)) == u1 {
				matchL3 := int(matchIndexL3 - base)
				mLength = count(src, ip+9, src, matchL3+8, iend) + 8
				ip++
				offset = uint32(ip - matchL3)
				mLength += catchUp(src, matchL3, prefixLowest)
				goto match_found
			} else if dictTagsMatchL3 {
				// check dict long +1 match
				dictMatchIndexL3 := dictMatchIndexAndTagL3 >> SHORT_CACHE_TAG_BITS
				dictMatchL3 := int(dictMatchIndexL3 - dictBase)
				if dictMatchIndexL3 > dictStartIndex && readLE64(dict, dictMatchL3) == u1 {
					mLength = segs.count(ip+1+8, dict, dictMatchL3+8) + 8
					ip++
					offset = curr + 1 - dictMatchIndexL3 - dictIndexDelta
					mLength += catchUp(dict, dictMatchL3, dictStart)
					goto match_found
				}
			}
		}

		// if no long +1 match, explore the short match we found
		{
			segment, match := segs.segment(matchIndexS)
			low := prefixLowest
			if matchIndexS < prefixLowestIndex {
				low = dictStart
			}
			mLength = segs.count(ip+4, segment, match+4) + 4
			offset = curr - matchIndexS
			mLength += catchUp(segment, match, low)
		}

	match_found:
		offset_2 = offset_1
		offset_1 = offset

		seqStore.storeSeq(ip-anchor, src, anchor, OFFSET_TO_OFFBASE(offset), mLength)

	match_stored:
		// match found
		ip += mLength
		anchor = ip

		if ip <= ilimit {
			// Complementary insertion
			// done after iLimit test, as candidates could be > iend-8
			indexToInsert := curr + 2
			u := readLE64(src, int(indexToInsert-base))
			hashLong[hL.hash(u)] = indexToInsert
			hashLong[hL.hash(readLE64(src, ip-2))] = uint32(ip-2) + base
			hashSmall[hS.hash(u)] = indexToInsert
			hashSmall[hS.hash(readLE64(src, ip-1))] = uint32(ip-1) + base

			// check immediate repcode
			for ip <= ilimit {
				current2 := uint32(ip) + base
				repIndex2 := current2 - offset_2
				if !index_overlap_check(prefixLowestIndex, repIndex2) {
					break
				}
				repBase, repMatch2 := segs.segment(repIndex2)
				u := readLE64(src, ip)
				if readLE32(repBase, repMatch2) != uint32(u) {
					break
				}
				repLength2 := segs.count(ip+4, repBase, repMatch2+4) + 4
				offset_1, offset_2 = offset_2, offset_1 // swap offset_2 <=> offset_1
				seqStore.storeSeq(0, src, anchor, REPCODE1_TO_OFFBASE, repLength2)
				hashSmall[hS.hash(u)] = current2
				hashLong[hL.hash(u)] = current2
				ip += repLength2
				anchor = ip
			}
		}
	} // for ip < ilimit

	// save reps for next block
	rep[0] = offset_1
	rep[1] = offset_2

	// Return the last literals size
	return iend - anchor
}

func compressBlock_doubleFast_extDict(ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, istart, srcSize int) int {
	cParams := &ms.cParams
	hashLong := ms.hashTable[:1<<cParams.hashLog]
	hL := newMlsHash(cParams.hashLog, 8)
	hashSmall := ms.chainTable[:1<<cParams.chainLog]
	hS := newMlsHash(cParams.chainLog, cParams.minMatch)
	ip := istart
	anchor := istart
	iend := istart + srcSize
	ilimit := iend - 8
	endIndex := uint32(iend + ms.window.base)
	dictStartIndex := getLowestMatchIndex(ms, endIndex, cParams.windowLog)
	prefixStartIndex := max(ms.window.dictLimit, dictStartIndex)
	offset_1, offset_2 := rep[0], rep[1]

	// if extDict is invalidated due to maxDistance, switch to "regular" variant
	if prefixStartIndex == dictStartIndex {
		return compressBlock_doubleFast(ms, seqStore, rep, istart, srcSize)
	}
	segs := extDictSegments(ms, iend, prefixStartIndex)
	base, src, prefixStart := segs.base, segs.src, segs.prefixStart
	dictStart := int(dictStartIndex - segs.dictBase)

	// Search Loop
	for ip < ilimit { // < instead of <=, because (ip+1)
		u := readLE64(src, ip)
		hSmall := hS.hash(u)
		matchIndex := hashSmall[hSmall]
		hLong := hL.hash(u)
		matchLongIndex := hashLong[hLong]

		curr := uint32(ip) + base
		repIndex := curr + 1 - offset_1 // offset_1 expected <= curr +1
		hashSmall[hSmall] = curr
		hashLong[hLong] = curr // update hash table

		mLength := 0
		if index_overlap_check(prefixStartIndex, repIndex) &&
			offset_1 <= curr+1-dictStartIndex { // note: we are searching at curr+1
			repBase, repMatch := segs.segment(repIndex)
			if readLE32(repBase, repMatch) == uint32(u>>8) {
				mLength = segs.count(ip+1+4, repBase, repMatch+4) + 4
				ip++
				seqStore.storeSeq(ip-anchor, src, anchor, REPCODE1_TO_OFFBASE, mLength)
			}
		}
		if mLength == 0 {
			var segment []byte // of the match
			var match int
			var foundIndex, offset uint32
			if matchLongIndex > dictStartIndex {
				segment, match = segs.segment(matchLongIndex)
				if readLE64(segment, match) == u {
					foundIndex = matchLongIndex
					mLength = segs.count(ip+8, segment, match+8) + 8
					offset = curr - matchLongIndex
				}
			}
			if mLength == 0 && matchIndex > dictStartIndex {
				segment, match = segs.segment(matchIndex)
				if readLE32(segment, match) == uint32(u) {
					u1 := readLE64(src, ip+1)
					h3 := hL.hash(u1)
					matchIndex3 := hashLong[h3]
					hashLong[h3] = curr + 1
					if matchIndex3 > dictStartIndex {
						segment3, match3 := segs.segment(matchIndex3)
						if readLE64(segment3, match3) == u1 {
							segment, match = segment3, match3
							foundIndex = matchIndex3
							mLength = segs.count(ip+9, segment, match+8) + 8
							ip++
							offset = curr + 1 - matchIndex3
						}
					}
					if mLength == 0 {
						foundIndex = matchIndex
						mLength = segs.count(ip+4, segment, match+4) + 4
						offset = curr - matchIndex
					}
				}
			}
			if mLength == 0 {
				ip += (ip-anchor)>>kSearchStrength + 1
				continue
			}
			low := prefixStart
			if foundIndex < prefixStartIndex {
				low = dictStart
			}
			for ip > anchor && match > low && src[ip-1] == segment[match-1] {
				ip--
				match--
				mLength++
			} // catch up
			offset_2 = offset_1
			offset_1 = offset
			seqStore.storeSeq(ip-anchor, src, anchor, OFFSET_TO_OFFBASE(offset), mLength)
		}

		// move to next sequence start
		ip += mLength
		anchor = ip

		if ip <= ilimit {
			// Complementary insertion
			// done after iLimit test, as candidates could be > iend-8
			indexToInsert := curr + 2
			u := readLE64(src, int(indexToInsert-base))
			hashLong[hL.hash(u)] = indexToInsert
			hashLong[hL.hash(readLE64(src, ip-2))] = uint32(ip-2) + base
			hashSmall[hS.hash(u)] = indexToInsert
			hashSmall[hS.hash(readLE64(src, ip-1))] = uint32(ip-1) + base

			// check immediate repcode
			for ip <= ilimit {
				current2 := uint32(ip) + base
				repIndex2 := current2 - offset_2
				if !(index_overlap_check(prefixStartIndex, repIndex2) && offset_2 <= current2-dictStartIndex) {
					break
				}
				repBase, repMatch2 := segs.segment(repIndex2)
				u := readLE64(src, ip)
				if readLE32(repBase, repMatch2) != uint32(u) {
					break
				}
				repLength2 := segs.count(ip+4, repBase, repMatch2+4) + 4
				offset_1, offset_2 = offset_2, offset_1 // swap offset_2 <=> offset_1
				seqStore.storeSeq(0, src, anchor, REPCODE1_TO_OFFBASE, repLength2)
				hashSmall[hS.hash(u)] = current2
				hashLong[hL.hash(u)] = current2
				ip += repLength2
				anchor = ip
			}
		}
	}

	// save reps for next block
	rep[0] = offset_1
	rep[1] = offset_2

	// Return the last literals size
	return iend - anchor
}
