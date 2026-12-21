// Go translation of zstd 1.6.0's lib/compress/zstd_ldm.c.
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
	LDM_BUCKET_SIZE_LOG    = 4
	LDM_MIN_MATCH_LENGTH   = 64
	LDM_HASH_RLOG          = 7
	LDM_DEFAULT_WINDOW_LOG = WINDOWLOG_LIMIT_DEFAULT
)

// ldmRollingHashState is ldmRollingHashState_t.
type ldmRollingHashState struct {
	rolling  uint64
	stopMask uint64
}

// init initializes the rolling hash state such that it will honor the settings
// in params.
func (state *ldmRollingHashState) init(params *ldmParams) {
	maxBitsInMask := min(params.minMatchLength, 64)
	hashRateLog := params.hashRateLog

	state.rolling = 1<<32 - 1

	// The choice of the splitting criterion is subject to two conditions:
	//   1. it has to trigger on average every 2^(hashRateLog) bytes;
	//   2. ideally, it has to depend on a window of minMatchLength bytes.
	//
	// In the gear hash algorithm, bit n depends on the last n bytes;
	// so in order to obtain a good quality splitting criterion it is
	// preferable to use bits with high weight.
	//
	// To match condition 1 we use a mask with hashRateLog bits set
	// and, because of the previous remark, we make sure these bits
	// have the highest possible weight while still respecting
	// condition 2.
	if hashRateLog > 0 && hashRateLog <= maxBitsInMask {
		state.stopMask = (1<<hashRateLog - 1) << (maxBitsInMask - hashRateLog)
	} else {
		// In this degenerate case we simply honor the hash rate.
		state.stopMask = 1<<hashRateLog - 1
	}
}

// reset feeds data, the first minMatchLength bytes, into the hash without
// registering any splits. This effectively resets the hash state. This is used
// when skipping over data, either at the beginning of a block, or skipping
// sections.
func (state *ldmRollingHashState) reset(data []byte) {
	hash := state.rolling
	for _, b := range data {
		hash = hash<<1 + ldm_gearTab[b]
	}
	state.rolling = hash
}

// feed registers in the splits array all the split points found in data. It
// terminates when either all the data has been processed or LDM_BATCH_SIZE
// splits are present in the splits array. It returns the number of bytes
// processed, and the number of splits.
func (state *ldmRollingHashState) feed(data []byte, splits *[LDM_BATCH_SIZE]int) (int, int) {
	hash := state.rolling
	mask := state.stopMask
	numSplits := 0
	for n, b := range data {
		hash = hash<<1 + ldm_gearTab[b]
		if hash&mask == 0 {
			splits[numSplits] = n + 1
			numSplits++
			if numSplits == LDM_BATCH_SIZE {
				state.rolling = hash
				return n + 1, numSplits
			}
		}
	}
	state.rolling = hash
	return len(data), numSplits
}

// ldm_adjustParameters sets hashRateLog, if it is not set, to its default value
// based on windowLog and params.hashLog.
//
// Ensures that params.bucketSizeLog is <= params.hashLog (setting it to
// params.hashLog if it is not).
//
// Ensures that the minMatchLength >= targetLength during optimal parsing.
func ldm_adjustParameters(params *ldmParams, cParams *compressionParameters) {
	params.windowLog = cParams.windowLog
	if params.hashRateLog == 0 {
		if params.hashLog > 0 {
			// if params->hashLog is set, derive hashRateLog from it
			if params.windowLog > params.hashLog {
				params.hashRateLog = params.windowLog - params.hashLog
			}
		} else {
			// mapping from [fast, rate7] to [btultra2, rate4]
			params.hashRateLog = 7 - uint32(cParams.strategy)/3
		}
	}
	if params.hashLog == 0 {
		if params.windowLog <= params.hashRateLog {
			params.hashLog = HASHLOG_MIN
		} else {
			params.hashLog = min(max(HASHLOG_MIN, params.windowLog-params.hashRateLog), HASHLOG_MAX)
		}
	}
	if params.minMatchLength == 0 {
		params.minMatchLength = LDM_MIN_MATCH_LENGTH
		if cParams.strategy >= btultra {
			params.minMatchLength /= 2
		}
	}
	if params.bucketSizeLog == 0 {
		params.bucketSizeLog = min(max(LDM_BUCKET_SIZE_LOG, uint32(cParams.strategy)), LDM_BUCKETSIZELOG_MAX)
	}
	params.bucketSizeLog = min(params.bucketSizeLog, params.hashLog)
}

// ldm_getMaxNbSeq returns an upper bound on the number of sequences that can be
// produced by the long distance matcher, or 0 if LDM is disabled.
func ldm_getMaxNbSeq(params ldmParams, maxChunkSize int) int {
	if params.enableLdm != ps_enable {
		return 0
	}
	return maxChunkSize / int(params.minMatchLength)
}

// insertEntry inserts the entry with corresponding hash into the hash table.
func (ls *ldmState) insertEntry(hash uint32, entry ldmEntry, bucketSizeLog uint32) {
	offset := ls.bucketOffsets[hash]
	ls.hashTable[int(hash)<<bucketSizeLog+int(offset)] = entry
	ls.bucketOffsets[hash] = uint8((uint32(offset) + 1) & (1<<bucketSizeLog - 1))
}

// ldm_countBackwardsMatch returns the number of bytes that match backwards
// before pIn of in and pMatch of m.
//
// We count only bytes where pMatch >= pMatchBase and pIn >= pAnchor.
func ldm_countBackwardsMatch(in []byte, pIn, pAnchor int, m []byte, pMatch, pMatchBase int) int {
	matchLength := 0
	for pIn > pAnchor && pMatch > pMatchBase && in[pIn-1] == m[pMatch-1] {
		pIn--
		pMatch--
		matchLength++
	}
	return matchLength
}

// ldm_fillFastTables fills the relevant tables for the fast and dfast
// strategies. This is similar to loadDictionaryContent.
//
// The tables for the other strategies are filled within their block compressors.
func ldm_fillFastTables(ms *matchState, iend int) {
	switch ms.cParams.strategy {
	case fast:
		fillHashTable(ms, iend, dtlm_fast, tfp_forCCtx)
	case dfast:
		fillDoubleHashTable(ms, iend, dtlm_fast, tfp_forCCtx)
	}
}

// ldm_fillHashTable fills the table with the positions of the window from ip to
// iend.
func ldm_fillHashTable(ls *ldmState, ip, iend int, params *ldmParams) {
	minMatchLength := int(params.minMatchLength)
	bucketSizeLog := params.bucketSizeLog
	hBits := params.hashLog - bucketSizeLog
	src := ls.window.prefix
	istart := ip
	splits := &ls.splitIndices

	var hashState ldmRollingHashState
	hashState.init(params)
	for ip < iend {
		hashed, numSplits := hashState.feed(src[ip:iend], splits)

		for _, s := range splits[:numSplits] {
			if ip+s >= istart+minMatchLength {
				split := ip + s - minMatchLength
				xxhash := XXH64(src[split:split+minMatchLength], 0)
				hash := uint32(xxhash) & (1<<hBits - 1)
				entry := ldmEntry{offset: uint32(split + ls.window.base), checksum: uint32(xxhash >> 32)}
				ls.insertEntry(hash, entry, bucketSizeLog)
			}
		}

		ip += hashed
	}
}

// ldm_limitTableUpdate sets ms.nextToUpdate to a position corresponding closer
// to anchor if it is far way (after a long match, only update tables a limited
// amount).
func ldm_limitTableUpdate(ms *matchState, anchor int) {
	curr := uint32(anchor + ms.window.base)
	if curr > ms.nextToUpdate+1024 {
		ms.nextToUpdate = curr - min(512, curr-ms.nextToUpdate-1024)
	}
}

// ldm_generateSequences_internal returns the number of literals after the last
// sequence.
func ldm_generateSequences_internal(ls *ldmState, rawSeqStore *rawSeqStore, params *ldmParams, istart, srcSize int) (int, ErrorCode) {
	// LDM parameters
	extDict := ls.window.hasExtDict()
	minMatchLength := int(params.minMatchLength)
	bucketSizeLog := params.bucketSizeLog
	entsPerBucket := 1 << bucketSizeLog
	hBits := params.hashLog - bucketSizeLog
	// Prefix and extDict parameters
	dictLimit := ls.window.dictLimit
	lowestIndex := dictLimit
	base := ls.window.base
	var dict []byte
	var dictBase, dictStart int
	if extDict {
		lowestIndex = ls.window.lowLimit
		dictBase = ls.window.dictBase
		dictStart = int(lowestIndex) - dictBase
		dict = ls.window.ext[:int(dictLimit)-dictBase]
	}
	lowPrefix := int(dictLimit) - base
	// Input bounds
	iend := istart + srcSize
	ilimit := iend - HASH_READ_SIZE
	src := ls.window.prefix[:iend]
	// Input positions
	anchor := istart
	ip := istart
	// Arrays for staged-processing
	splits := &ls.splitIndices
	candidates := &ls.matchCandidates

	if srcSize < minMatchLength {
		return iend - anchor, 0
	}

	// Initialize the rolling hash state with the first minMatchLength bytes
	var hashState ldmRollingHashState
	hashState.init(params)
	hashState.reset(src[ip : ip+minMatchLength])
	ip += minMatchLength

	for ip < ilimit {
		hashed, numSplits := hashState.feed(src[ip:ilimit], splits)

		for n, s := range splits[:numSplits] {
			split := ip + s - minMatchLength
			xxhash := XXH64(src[split:split+minMatchLength], 0)
			hash := uint32(xxhash) & (1<<hBits - 1)

			candidates[n] = ldmMatchCandidate{
				split:    split,
				hash:     hash,
				checksum: uint32(xxhash >> 32),
				bucket:   int(hash) << bucketSizeLog,
			}
		}

		for n := range candidates[:numSplits] {
			var forwardMatchLength, backwardMatchLength, bestMatchLength int
			split := candidates[n].split
			checksum := candidates[n].checksum
			hash := candidates[n].hash
			bucket := ls.hashTable[candidates[n].bucket:][:entsPerBucket]
			bestEntry := -1

			newEntry := ldmEntry{offset: uint32(split + base), checksum: checksum}

			// If a split point would generate a sequence overlapping with
			// the previous one, we merely register it in the hash table and
			// move on
			if split < anchor {
				ls.insertEntry(hash, newEntry, bucketSizeLog)
				continue
			}

			for i := range bucket {
				cur := &bucket[i]
				if cur.checksum != checksum || cur.offset <= lowestIndex {
					continue
				}
				var curForwardMatchLength, curBackwardMatchLength int
				if cur.offset < dictLimit { // in the extDict
					pMatch := int(cur.offset) - dictBase
					curForwardMatchLength = count_2segments(src, split, dict, pMatch, iend, len(dict), lowPrefix)
					if curForwardMatchLength < minMatchLength {
						continue
					}
					curBackwardMatchLength = ldm_countBackwardsMatch(src, split, anchor, dict, pMatch, dictStart)
				} else {
					pMatch := int(cur.offset) - base
					curForwardMatchLength = count(src, split, src, pMatch, iend)
					if curForwardMatchLength < minMatchLength {
						continue
					}
					curBackwardMatchLength = ldm_countBackwardsMatch(src, split, anchor, src, pMatch, lowPrefix)
					if extDict && pMatch-curBackwardMatchLength == lowPrefix {
						// even with the backwards match spanning 2 different segments
						curBackwardMatchLength += ldm_countBackwardsMatch(src, split-curBackwardMatchLength, anchor, dict, len(dict), dictStart)
					}
				}
				curTotalMatchLength := curForwardMatchLength + curBackwardMatchLength

				if curTotalMatchLength > bestMatchLength {
					bestMatchLength = curTotalMatchLength
					forwardMatchLength = curForwardMatchLength
					backwardMatchLength = curBackwardMatchLength
					bestEntry = i
				}
			}

			// No match found -- insert an entry into the hash table
			// and process the next candidate match
			if bestEntry < 0 {
				ls.insertEntry(hash, newEntry, bucketSizeLog)
				continue
			}

			// Match found
			offset := newEntry.offset - bucket[bestEntry].offset
			mLength := forwardMatchLength + backwardMatchLength

			// Out of sequence storage
			if rawSeqStore.size == len(rawSeqStore.seq) {
				return 0, Error_dstSize_tooSmall
			}
			rawSeqStore.seq[rawSeqStore.size] = rawSeq{
				litLength:   uint32(split - backwardMatchLength - anchor),
				matchLength: uint32(mLength),
				offset:      offset,
			}
			rawSeqStore.size++

			// Insert the current entry into the hash table --- it must be
			// done after the previous block to avoid clobbering bestEntry
			ls.insertEntry(hash, newEntry, bucketSizeLog)

			anchor = split + forwardMatchLength

			// If we find a match that ends after the data that we've hashed
			// then we have a repeating, overlapping, pattern. E.g. all zeros.
			// If one repetition of the pattern matches our `stopMask` then all
			// repetitions will. We don't need to insert them all into out table,
			// only the first one. So skip over overlapping matches.
			// This is a major speed boost (20x) for compressing a single byte
			// repeated, when that byte ends up in the table.
			if anchor > ip+hashed {
				hashState.reset(src[anchor-minMatchLength : anchor])
				// Continue the outer loop at anchor (ip + hashed == anchor).
				ip = anchor - hashed
				break
			}
		}

		ip += hashed
	}

	return iend - anchor, 0
}

// ldm_reduceTable reduces table indexes by reducerValue.
func ldm_reduceTable(table []ldmEntry, reducerValue uint32) {
	for u := range table {
		if table[u].offset < reducerValue {
			table[u].offset = 0
		} else {
			table[u].offset -= reducerValue
		}
	}
}

// ldm_generateSequences generates the sequences using the long distance match
// finder: long range matching sequences in sequences, which parse a prefix of
// the source. sequences must be large enough to store every sequence, which can
// be checked with ldm_getMaxNbSeq.
//
// NOTE: The user must have called window.update() for all of the input they
// have, even if they pass it to ldm_generateSequences in chunks.
// NOTE: This function returns an error if it runs out of space to store
// sequences.
func ldm_generateSequences(ls *ldmState, sequences *rawSeqStore, params *ldmParams, istart, srcSize int) ErrorCode {
	maxDist := uint32(1) << params.windowLog
	iend := istart + srcSize
	const kMaxChunkSize = 1 << 20
	leftoverSize := 0

	// The input could be very large (in zstdmt), so it must be broken up into
	// chunks to enforce the maximum distance and handle overflow correction.
	for chunkStart := istart; chunkStart < iend && sequences.size < len(sequences.seq); chunkStart += kMaxChunkSize {
		chunkEnd := min(chunkStart+kMaxChunkSize, iend)
		chunkSize := chunkEnd - chunkStart
		prevSize := sequences.size

		// 1. Perform overflow correction if necessary.
		if ls.window.needOverflowCorrection(0, maxDist, ls.loadedDictEnd, uint32(chunkStart+ls.window.base), uint32(chunkEnd+ls.window.base)) {
			correction := ls.window.correctOverflow(0 /* cycleLog */, maxDist, uint32(chunkStart+ls.window.base))
			ldm_reduceTable(ls.hashTable[:1<<params.hashLog], correction)
			// invalidate dictionaries on overflow correction
			ls.loadedDictEnd = 0
		}
		// 2. We enforce the maximum offset allowed.
		//
		// kMaxChunkSize should be small enough that we don't lose too much of
		// the window through early invalidation.
		//
		// NOTE: Because of dictionaries + sequence splitting we MUST make sure
		// that any offset used is valid at the END of the sequence, since it may
		// be split into two sequences. This condition holds when using
		// window.enforceMaxDist(), but if we move to checking offsets
		// against maxDist directly, we'll have to carefully handle that case.
		ls.window.enforceMaxDist(uint32(chunkEnd+ls.window.base), maxDist, &ls.loadedDictEnd, nil)
		// 3. Generate the sequences for the chunk, and get newLeftoverSize.
		newLeftoverSize, err := ldm_generateSequences_internal(ls, sequences, params, chunkStart, chunkSize)
		if err != 0 {
			return err
		}
		// 4. We add the leftover literals from previous iterations to the first
		//    newly generated sequence, or add the `newLeftoverSize` if none are
		//    generated.
		// Prepend the leftover literals from the last call
		if prevSize < sequences.size {
			sequences.seq[prevSize].litLength += uint32(leftoverSize)
			leftoverSize = newLeftoverSize
		} else {
			leftoverSize += chunkSize
		}
	}
	return 0
}

// ldm_skipSequences skips past srcSize bytes worth of sequences in rawSeqStore.
// Avoids emitting matches less than minMatch bytes.
// Must be called for data that is not passed to ldm_blockCompress.
func ldm_skipSequences(rawSeqStore *rawSeqStore, srcSize int, minMatch uint32) {
	left := uint32(srcSize)
	for left > 0 && rawSeqStore.pos < rawSeqStore.size {
		seq := &rawSeqStore.seq[rawSeqStore.pos]
		if left <= seq.litLength {
			// Skip past srcSize literals
			seq.litLength -= left
			return
		}
		left -= seq.litLength
		seq.litLength = 0
		if left < seq.matchLength {
			// Skip past the first srcSize of the match
			seq.matchLength -= left
			if seq.matchLength < minMatch {
				// The match is too short, omit it
				if rawSeqStore.pos+1 < rawSeqStore.size {
					rawSeqStore.seq[rawSeqStore.pos+1].litLength += seq.matchLength
				}
				rawSeqStore.pos++
			}
			return
		}
		left -= seq.matchLength
		seq.matchLength = 0
		rawSeqStore.pos++
	}
}

// maybeSplitSequence : if the sequence length is longer than remaining then the
// sequence is split between this block and the next.
//
// Returns the current sequence to handle, or if the rest of the block should
// be literals, it returns a sequence with offset == 0.
func maybeSplitSequence(rawSeqStore *rawSeqStore, remaining, minMatch uint32) rawSeq {
	sequence := rawSeqStore.seq[rawSeqStore.pos]
	// Likely: No partial sequence
	if remaining >= sequence.litLength+sequence.matchLength {
		rawSeqStore.pos++
		return sequence
	}
	// Cut the sequence short (offset == 0 ==> rest is literals).
	if remaining <= sequence.litLength {
		sequence.offset = 0
	} else if remaining < sequence.litLength+sequence.matchLength {
		sequence.matchLength = remaining - sequence.litLength
		if sequence.matchLength < minMatch {
			sequence.offset = 0
		}
	}
	// Skip past `remaining` bytes for the future sequences.
	ldm_skipSequences(rawSeqStore, int(remaining), minMatch)
	return sequence
}

// ldm_skipRawSeqStoreBytes moves forward in rawSeqStore by nbBytes, updating
// fields 'pos' and 'posInSequence'.
// Not to be used in conjunction with ldm_skipSequences.
// Must be called for data with is not passed to ldm_blockCompress.
func ldm_skipRawSeqStoreBytes(rawSeqStore *rawSeqStore, nbBytes int) {
	currPos := uint32(rawSeqStore.posInSequence + nbBytes)
	for currPos != 0 && rawSeqStore.pos < rawSeqStore.size {
		currSeq := rawSeqStore.seq[rawSeqStore.pos]
		if currPos >= currSeq.litLength+currSeq.matchLength {
			currPos -= currSeq.litLength + currSeq.matchLength
			rawSeqStore.pos++
		} else {
			rawSeqStore.posInSequence = int(currPos)
			break
		}
	}
	if currPos == 0 || rawSeqStore.pos == rawSeqStore.size {
		rawSeqStore.posInSequence = 0
	}
}

// ldm_blockCompress compresses a block using the predefined sequences, along
// with a secondary block compressor. The literals section of every sequence is
// passed to the secondary block compressor, and those sequences are interspersed
// with the predefined sequences. Returns the length of the last literals.
// Updates rawSeqStore.pos to indicate how many sequences have been consumed.
// rawSeqStore.seq may also be updated to split the last sequence between two
// blocks.
//
// NOTE: The source must be at most the maximum block size, but the predefined
// sequences can be any size, and may be longer than the block. In the case that
// they are longer than the block, the last sequences may need to be split into
// two. We handle that case correctly, and update rawSeqStore appropriately.
func ldm_blockCompress(rawSeqStore *rawSeqStore, ms *matchState, seqStore *seqStore, rep *[REP_NUM]uint32, useRowMatchFinder paramSwitch, istart, srcSize int) int {
	cParams := &ms.cParams
	minMatch := cParams.minMatch
	blockCompressor := selectBlockCompressor(cParams.strategy, useRowMatchFinder, ms.dictMode())
	// Input bounds
	iend := istart + srcSize
	src := ms.window.prefix[:iend]
	// Input positions
	ip := istart

	// If using opt parser, use LDMs only as candidates rather than always accepting them
	if cParams.strategy >= btopt {
		ms.ldmSeqStore = rawSeqStore
		lastLLSize := blockCompressor(ms, seqStore, rep, istart, srcSize)
		ldm_skipRawSeqStoreBytes(rawSeqStore, srcSize)
		return lastLLSize
	}

	// Loop through each sequence and apply the block compressor to the literals
	for rawSeqStore.pos < rawSeqStore.size && ip < iend {
		// maybeSplitSequence updates rawSeqStore->pos
		sequence := maybeSplitSequence(rawSeqStore, uint32(iend-ip), minMatch)
		// End signal
		if sequence.offset == 0 {
			break
		}

		// Fill tables for block compressor
		ldm_limitTableUpdate(ms, ip)
		ldm_fillFastTables(ms, ip)
		// Run the block compressor
		newLitLength := blockCompressor(ms, seqStore, rep, ip, int(sequence.litLength))
		ip += int(sequence.litLength)
		// Update the repcodes
		rep[2] = rep[1]
		rep[1] = rep[0]
		rep[0] = sequence.offset
		// Store the sequence
		seqStore.storeSeq(newLitLength, src, ip-newLitLength, OFFSET_TO_OFFBASE(sequence.offset), int(sequence.matchLength))
		ip += int(sequence.matchLength)
	}
	// Fill the tables for the block compressor
	ldm_limitTableUpdate(ms, ip)
	ldm_fillFastTables(ms, ip)
	// Compress the last literals
	return blockCompressor(ms, seqStore, rep, ip, iend-ip)
}

var ldm_gearTab = [256]uint64{
	0xf5b8f72c5f77775c, 0x84935f266b7ac412, 0xb647ada9ca730ccc, 0xb065bb4b114fb1de,
	0x34584e7e8c3a9fd0, 0x4e97e17c6ae26b05, 0x3a03d743bc99a604, 0xcecd042422c4044f,
	0x76de76c58524259e, 0x9c8528f65badeaca, 0x86563706e2097529, 0x2902475fa375d889,
	0xafb32a9739a5ebe6, 0xce2714da3883e639, 0x21eaf821722e69e, 0x37b628620b628,
	0x49a8d455d88caf5, 0x8556d711e6958140, 0x4f7ae74fc605c1f, 0x829f0c3468bd3a20,
	0x4ffdc885c625179e, 0x8473de048a3daf1b, 0x51008822b05646b2, 0x69d75d12b2d1cc5f,
	0x8c9d4a19159154bc, 0xc3cc10f4abbd4003, 0xd06ddc1cecb97391, 0xbe48e6e7ed80302e,
	0x3481db31cee03547, 0xacc3f67cdaa1d210, 0x65cb771d8c7f96cc, 0x8eb27177055723dd,
	0xc789950d44cd94be, 0x934feadc3700b12b, 0x5e485f11edbdf182, 0x1e2e2a46fd64767a,
	0x2969ca71d82efa7c, 0x9d46e9935ebbba2e, 0xe056b67e05e6822b, 0x94d73f55739d03a0,
	0xcd7010bdb69b5a03, 0x455ef9fcd79b82f4, 0x869cb54a8749c161, 0x38d1a4fa6185d225,
	0xb475166f94bbe9bb, 0xa4143548720959f1, 0x7aed4780ba6b26ba, 0xd0ce264439e02312,
	0x84366d746078d508, 0xa8ce973c72ed17be, 0x21c323a29a430b01, 0x9962d617e3af80ee,
	0xab0ce91d9c8cf75b, 0x530e8ee6d19a4dbc, 0x2ef68c0cf53f5d72, 0xc03a681640a85506,
	0x496e4e9f9c310967, 0x78580472b59b14a0, 0x273824c23b388577, 0x66bf923ad45cb553,
	0x47ae1a5a2492ba86, 0x35e304569e229659, 0x4765182a46870b6f, 0x6cbab625e9099412,
	0xddac9a2e598522c1, 0x7172086e666624f2, 0xdf5003ca503b7837, 0x88c0c1db78563d09,
	0x58d51865acfc289d, 0x177671aec65224f1, 0xfb79d8a241e967d7, 0x2be1e101cad9a49a,
	0x6625682f6e29186b, 0x399553457ac06e50, 0x35dffb4c23abb74, 0x429db2591f54aade,
	0xc52802a8037d1009, 0x6acb27381f0b25f3, 0xf45e2551ee4f823b, 0x8b0ea2d99580c2f7,
	0x3bed519cbcb4e1e1, 0xff452823dbb010a, 0x9d42ed614f3dd267, 0x5b9313c06257c57b,
	0xa114b8008b5e1442, 0xc1fe311c11c13d4b, 0x66e8763ea34c5568, 0x8b982af1c262f05d,
	0xee8876faaa75fbb7, 0x8a62a4d0d172bb2a, 0xc13d94a3b7449a97, 0x6dbbba9dc15d037c,
	0xc786101f1d92e0f1, 0xd78681a907a0b79b, 0xf61aaf2962c9abb9, 0x2cfd16fcd3cb7ad9,
	0x868c5b6744624d21, 0x25e650899c74ddd7, 0xba042af4a7c37463, 0x4eb1a539465a3eca,
	0xbe09dbf03b05d5ca, 0x774e5a362b5472ba, 0x47a1221229d183cd, 0x504b0ca18ef5a2df,
	0xdffbdfbde2456eb9, 0x46cd2b2fbee34634, 0xf2aef8fe819d98c3, 0x357f5276d4599d61,
	0x24a5483879c453e3, 0x88026889192b4b9, 0x28da96671782dbec, 0x4ef37c40588e9aaa,
	0x8837b90651bc9fb3, 0xc164f741d3f0e5d6, 0xbc135a0a704b70ba, 0x69cd868f7622ada,
	0xbc37ba89e0b9c0ab, 0x47c14a01323552f6, 0x4f00794bacee98bb, 0x7107de7d637a69d5,
	0x88af793bb6f2255e, 0xf3c6466b8799b598, 0xc288c616aa7f3b59, 0x81ca63cf42fca3fd,
	0x88d85ace36a2674b, 0xd056bd3792389e7, 0xe55c396c4e9dd32d, 0xbefb504571e6c0a6,
	0x96ab32115e91e8cc, 0xbf8acb18de8f38d1, 0x66dae58801672606, 0x833b6017872317fb,
	0xb87c16f2d1c92864, 0xdb766a74e58b669c, 0x89659f85c61417be, 0xc8daad856011ea0c,
	0x76a4b565b6fe7eae, 0xa469d085f6237312, 0xaaf0365683a3e96c, 0x4dbb746f8424f7b8,
	0x638755af4e4acc1, 0x3d7807f5bde64486, 0x17be6d8f5bbb7639, 0x903f0cd44dc35dc,
	0x67b672eafdf1196c, 0xa676ff93ed4c82f1, 0x521d1004c5053d9d, 0x37ba9ad09ccc9202,
	0x84e54d297aacfb51, 0xa0b4b776a143445, 0x820d471e20b348e, 0x1874383cb83d46dc,
	0x97edeec7a1efe11c, 0xb330e50b1bdc42aa, 0x1dd91955ce70e032, 0xa514cdb88f2939d5,
	0x2791233fd90db9d3, 0x7b670a4cc50f7a9b, 0x77c07d2a05c6dfa5, 0xe3778b6646d0a6fa,
	0xb39c8eda47b56749, 0x933ed448addbef28, 0xaf846af6ab7d0bf4, 0xe5af208eb666e49,
	0x5e6622f73534cd6a, 0x297daeca42ef5b6e, 0x862daef3d35539a6, 0xe68722498f8e1ea9,
	0x981c53093dc0d572, 0xfa09b0bfbf86fbf5, 0x30b1e96166219f15, 0x70e7d466bdc4fb83,
	0x5a66736e35f2a8e9, 0xcddb59d2b7c1baef, 0xd6c7d247d26d8996, 0xea4e39eac8de1ba3,
	0x539c8bb19fa3aff2, 0x9f90e4c5fd508d8, 0xa34e5956fbaf3385, 0x2e2f8e151d3ef375,
	0x173691e9b83faec1, 0xb85a8d56bf016379, 0x8382381267408ae3, 0xb90f901bbdc0096d,
	0x7c6ad32933bcec65, 0x76bb5e2f2c8ad595, 0x390f851a6cf46d28, 0xc3e6064da1c2da72,
	0xc52a0c101cfa5389, 0xd78eaf84a3fbc530, 0x3781b9e2288b997e, 0x73c2f6dea83d05c4,
	0x4228e364c5b5ed7, 0x9d7a3edf0da43911, 0x8edcfeda24686756, 0x5e7667a7b7a9b3a1,
	0x4c4f389fa143791d, 0xb08bc1023da7cddc, 0x7ab4be3ae529b1cc, 0x754e6132dbe74ff9,
	0x71635442a839df45, 0x2f6fb1643fbe52de, 0x961e0a42cf7a8177, 0xf3b45d83d89ef2ea,
	0xee3de4cf4a6e3e9b, 0xcd6848542c3295e7, 0xe4cee1664c78662f, 0x9947548b474c68c4,
	0x25d73777a5ed8b0b, 0xc915b1d636b7fc, 0x21c2ba75d9b0d2da, 0x5f6b5dcf608a64a1,
	0xdcf333255ff9570c, 0x633b922418ced4ee, 0xc136dde0b004b34a, 0x58cc83b05d4b2f5a,
	0x5eb424dda28e42d2, 0x62df47369739cd98, 0xb4e0b42485e4ce17, 0x16e1f0c1f9a8d1e7,
	0x8ec3916707560ebf, 0x62ba6e2df2cc9db3, 0xcbf9f4ff77d83a16, 0x78d9d7d07d2bbcc4,
	0xef554ce1e02c41f4, 0x8d7581127eccf94d, 0xa9b53336cb3c8a05, 0x38c42c0bf45c4f91,
	0x640893cdf4488863, 0x80ec34bc575ea568, 0x39f324f5b48eaa40, 0xe9d9ed1f8eff527f,
	0x9224fc058cc5a214, 0xbaba00b04cfe7741, 0x309a9f120fcf52af, 0xa558f3ec65626212,
	0x424bec8b7adabe2f, 0x41622513a6aea433, 0xb88da2d5324ca798, 0xd287733b245528a4,
	0x9a44697e6d68aec3, 0x7b1093be2f49bb28, 0x50bbec632e3d8aad, 0x6cd90723e1ea8283,
	0x897b9e7431b02bf3, 0x219efdcb338a7047, 0x3b0311f0a27c0656, 0xdb17bf91c0db96e7,
	0x8cd4fd6b4e85a5b2, 0xfab071054ba6409d, 0x40d6fe831fa9dfd9, 0xaf358debad7d791e,
	0xeb8d0e25a65e3e58, 0xbbcbd3df14e08580, 0xcf751f27ecdab2b, 0x2b4da14f2613d8f4,
}
