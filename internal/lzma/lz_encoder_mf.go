// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma lz/lz_encoder_mf.c and
// lz/lz_encoder_hash.h.

package lzma

import (
	"hash/crc32"
	"math"
)

var lzHashTable = crc32.MakeTable(crc32.IEEE)

func hash2Calc(buf []byte, cur int) uint32 {
	return uint32(buf[cur]) | uint32(buf[cur+1])<<8
}

func hash3Calc(mf *matchFinder, cur int) (hash2Value, hashValue uint32) {
	buf := mf.buffer
	temp := lzHashTable[buf[cur]] ^ uint32(buf[cur+1])
	hash2Value = temp & hash2Mask
	temp2 := temp ^ uint32(buf[cur+2])<<8
	hashValue = temp2 & mf.hashMask
	return
}

func hash4Calc(mf *matchFinder, cur int) (hash2Value, hash3Value, hashValue uint32) {
	buf := mf.buffer
	temp := lzHashTable[buf[cur]] ^ uint32(buf[cur+1])
	hash2Value = temp & hash2Mask
	temp2 := temp ^ uint32(buf[cur+2])<<8
	hash3Value = temp2 & hash3Mask
	hashValue = (temp2 ^ (lzHashTable[buf[cur+3]] << 5)) & mf.hashMask
	return
}

// mfHeader implements the header() macro from lz_encoder_mf.c.
func mfHeader(mf *matchFinder, isBT bool, lenMin uint32) (lenLimit uint32, cur int, pos uint32, ok bool) {
	lenLimit = mf.avail()
	if mf.niceLen <= lenLimit {
		lenLimit = mf.niceLen
	} else if lenLimit < lenMin || (isBT && mf.action == SyncFlush) {
		movePending(mf)
		return 0, 0, 0, false
	}
	cur = mf.ptr()
	pos = mf.readPos + mf.offset
	return lenLimit, cur, pos, true
}

func cyclicIndex(cyclicPos, delta, cyclicSize uint32) uint32 {
	idx := cyclicPos - delta
	if delta > cyclicPos {
		idx += cyclicSize
	}
	return idx
}

func matchLenAt(buf []byte, cur, pb int, length, lenLimit uint32) uint32 {
	return memcmplen(buf, cur, pb, length, lenLimit)
}

func hcFindFunc(mf *matchFinder, lenLimit, pos uint32, cur int, curMatch, depth uint32,
	matches []lzMatch, matchesCount uint32, lenBest uint32) uint32 {
	mf.son[mf.cyclicPos] = curMatch
	for {
		delta := pos - curMatch
		if depth == 0 || delta >= mf.cyclicSize {
			return matchesCount
		}
		depth--
		pb := cur - int(delta)
		curMatch = mf.son[cyclicIndex(mf.cyclicPos, delta, mf.cyclicSize)]

		if mf.buffer[pb+int(lenBest)] == mf.buffer[cur+int(lenBest)] && mf.buffer[pb] == mf.buffer[cur] {
			length := matchLenAt(mf.buffer, cur, pb, 1, lenLimit)
			if lenBest < length {
				lenBest = length
				matches[matchesCount].len = length
				matches[matchesCount].dist = delta - 1
				matchesCount++
				if length == lenLimit {
					return matchesCount
				}
			}
		}
	}
}

func hcSkip(mf *matchFinder, curMatch uint32) {
	mf.son[mf.cyclicPos] = curMatch
	movePos(mf)
}

func mfHC3Find(mf *matchFinder, matches []lzMatch) uint32 {
	lenLimit, cur, pos, ok := mfHeader(mf, false, 3)
	if !ok {
		return 0
	}
	hash2Value, hashValue := hash3Calc(mf, cur)
	delta2 := pos - mf.hash[hash2Value]
	curMatch := mf.hash[fix3HashSize+hashValue]
	mf.hash[hash2Value] = pos
	mf.hash[fix3HashSize+hashValue] = pos

	lenBest := uint32(2)
	matchesCount := uint32(0)
	if delta2 < mf.cyclicSize && mf.buffer[cur-int(delta2)] == mf.buffer[cur] {
		lenBest = matchLenAt(mf.buffer, cur-int(delta2), cur, lenBest, lenLimit)
		matches[0].len = lenBest
		matches[0].dist = delta2 - 1
		matchesCount = 1
		if lenBest == lenLimit {
			hcSkip(mf, curMatch)
			return 1
		}
	}
	matchesCount = hcFindFunc(mf, lenLimit, pos, cur, curMatch, mf.depth, matches, matchesCount, lenBest)
	movePos(mf)
	return matchesCount
}

func mfHC3Skip(mf *matchFinder, amount uint32) {
	for amount > 0 {
		amount--
		if mf.avail() < 3 {
			movePending(mf)
			continue
		}
		cur := mf.ptr()
		pos := mf.readPos + mf.offset
		hash2Value, hashValue := hash3Calc(mf, cur)
		curMatch := mf.hash[fix3HashSize+hashValue]
		mf.hash[hash2Value] = pos
		mf.hash[fix3HashSize+hashValue] = pos
		hcSkip(mf, curMatch)
	}
}

func mfHC4Find(mf *matchFinder, matches []lzMatch) uint32 {
	lenLimit, cur, pos, ok := mfHeader(mf, false, 4)
	if !ok {
		return 0
	}
	hash2Value, hash3Value, hashValue := hash4Calc(mf, cur)
	delta2 := pos - mf.hash[hash2Value]
	delta3 := pos - mf.hash[fix3HashSize+hash3Value]
	curMatch := mf.hash[fix4HashSize+hashValue]
	mf.hash[hash2Value] = pos
	mf.hash[fix3HashSize+hash3Value] = pos
	mf.hash[fix4HashSize+hashValue] = pos

	lenBest := uint32(1)
	matchesCount := uint32(0)
	if delta2 < mf.cyclicSize && mf.buffer[cur-int(delta2)] == mf.buffer[cur] {
		lenBest = 2
		matches[0].len = 2
		matches[0].dist = delta2 - 1
		matchesCount = 1
	}
	if delta2 != delta3 && delta3 < mf.cyclicSize && mf.buffer[cur-int(delta3)] == mf.buffer[cur] {
		lenBest = 3
		matches[matchesCount].dist = delta3 - 1
		matchesCount++
		delta2 = delta3
	}
	if matchesCount != 0 {
		lenBest = matchLenAt(mf.buffer, cur-int(delta2), cur, lenBest, lenLimit)
		matches[matchesCount-1].len = lenBest
		if lenBest == lenLimit {
			hcSkip(mf, curMatch)
			return matchesCount
		}
	}
	if lenBest < 3 {
		lenBest = 3
	}
	matchesCount = hcFindFunc(mf, lenLimit, pos, cur, curMatch, mf.depth, matches, matchesCount, lenBest)
	movePos(mf)
	return matchesCount
}

func mfHC4Skip(mf *matchFinder, amount uint32) {
	for amount > 0 {
		amount--
		if mf.avail() < 4 {
			movePending(mf)
			continue
		}
		cur := mf.ptr()
		pos := mf.readPos + mf.offset
		hash2Value, hash3Value, hashValue := hash4Calc(mf, cur)
		curMatch := mf.hash[fix4HashSize+hashValue]
		mf.hash[hash2Value] = pos
		mf.hash[fix3HashSize+hash3Value] = pos
		mf.hash[fix4HashSize+hashValue] = pos
		hcSkip(mf, curMatch)
	}
}

func btFindFunc(mf *matchFinder, lenLimit, pos uint32, cur int, curMatch, depth uint32,
	matches []lzMatch, matchesCount uint32, lenBest uint32) uint32 {
	ptr0 := int(mf.cyclicPos<<1) + 1
	ptr1 := int(mf.cyclicPos << 1)
	len0, len1 := uint32(0), uint32(0)

	for {
		delta := pos - curMatch
		if depth == 0 || delta >= mf.cyclicSize {
			mf.son[ptr0] = 0
			mf.son[ptr1] = 0
			return matchesCount
		}
		depth--
		pair := int(cyclicIndex(mf.cyclicPos, delta, mf.cyclicSize) << 1)
		pb := cur - int(delta)
		length := min(len0, len1)

		if mf.buffer[pb+int(length)] == mf.buffer[cur+int(length)] {
			length = matchLenAt(mf.buffer, cur, pb, length+1, lenLimit)
			if lenBest < length {
				lenBest = length
				matches[matchesCount].len = length
				matches[matchesCount].dist = delta - 1
				matchesCount++
				if length == lenLimit {
					mf.son[ptr1] = mf.son[pair]
					mf.son[ptr0] = mf.son[pair+1]
					return matchesCount
				}
			}
		}

		if mf.buffer[pb+int(length)] < mf.buffer[cur+int(length)] {
			mf.son[ptr1] = curMatch
			ptr1 = pair + 1
			curMatch = mf.son[ptr1]
			len1 = length
		} else {
			mf.son[ptr0] = curMatch
			ptr0 = pair
			curMatch = mf.son[ptr0]
			len0 = length
		}
	}
}

func btSkipFunc(mf *matchFinder, lenLimit, pos uint32, cur int, curMatch, depth uint32, cyclicPos uint32) {
	ptr0 := int(cyclicPos<<1) + 1
	ptr1 := int(cyclicPos << 1)
	len0, len1 := uint32(0), uint32(0)

	for {
		delta := pos - curMatch
		if depth == 0 || delta >= mf.cyclicSize {
			mf.son[ptr0] = 0
			mf.son[ptr1] = 0
			return
		}
		depth--
		pair := int(cyclicIndex(cyclicPos, delta, mf.cyclicSize) << 1)
		pb := cur - int(delta)
		length := min(len0, len1)

		if mf.buffer[pb+int(length)] == mf.buffer[cur+int(length)] {
			length = matchLenAt(mf.buffer, cur, pb, length+1, lenLimit)
			if length == lenLimit {
				mf.son[ptr1] = mf.son[pair]
				mf.son[ptr0] = mf.son[pair+1]
				return
			}
		}

		if mf.buffer[pb+int(length)] < mf.buffer[cur+int(length)] {
			mf.son[ptr1] = curMatch
			ptr1 = pair + 1
			curMatch = mf.son[ptr1]
			len1 = length
		} else {
			mf.son[ptr0] = curMatch
			ptr0 = pair
			curMatch = mf.son[ptr0]
			len0 = length
		}
	}
}

func mfBT2Find(mf *matchFinder, matches []lzMatch) uint32 {
	lenLimit, cur, pos, ok := mfHeader(mf, true, 2)
	if !ok {
		return 0
	}
	hashValue := hash2Calc(mf.buffer, cur)
	curMatch := mf.hash[hashValue]
	mf.hash[hashValue] = pos
	matchesCount := btFindFunc(mf, lenLimit, pos, cur, curMatch, mf.depth, matches, 0, 1)
	movePos(mf)
	return matchesCount
}

func mfBT2Skip(mf *matchFinder, amount uint32) {
	for amount > 0 {
		amount--
		lenLimit, cur, pos, ok := mfHeader(mf, true, 2)
		if !ok {
			continue
		}
		hashValue := hash2Calc(mf.buffer, cur)
		curMatch := mf.hash[hashValue]
		mf.hash[hashValue] = pos
		btSkipFunc(mf, lenLimit, pos, cur, curMatch, mf.depth, mf.cyclicPos)
		movePos(mf)
	}
}

func mfBT3Find(mf *matchFinder, matches []lzMatch) uint32 {
	lenLimit, cur, pos, ok := mfHeader(mf, true, 3)
	if !ok {
		return 0
	}
	hash2Value, hashValue := hash3Calc(mf, cur)
	delta2 := pos - mf.hash[hash2Value]
	curMatch := mf.hash[fix3HashSize+hashValue]
	mf.hash[hash2Value] = pos
	mf.hash[fix3HashSize+hashValue] = pos

	lenBest := uint32(2)
	matchesCount := uint32(0)
	if delta2 < mf.cyclicSize && mf.buffer[cur-int(delta2)] == mf.buffer[cur] {
		lenBest = matchLenAt(mf.buffer, cur, cur-int(delta2), lenBest, lenLimit)
		matches[0].len = lenBest
		matches[0].dist = delta2 - 1
		matchesCount = 1
		if lenBest == lenLimit {
			btSkipFunc(mf, lenLimit, pos, cur, curMatch, mf.depth, mf.cyclicPos)
			movePos(mf)
			return 1
		}
	}
	matchesCount = btFindFunc(mf, lenLimit, pos, cur, curMatch, mf.depth, matches, matchesCount, lenBest)
	movePos(mf)
	return matchesCount
}

func mfBT3Skip(mf *matchFinder, amount uint32) {
	for amount > 0 {
		amount--
		lenLimit, cur, pos, ok := mfHeader(mf, true, 3)
		if !ok {
			continue
		}
		hash2Value, hashValue := hash3Calc(mf, cur)
		curMatch := mf.hash[fix3HashSize+hashValue]
		mf.hash[hash2Value] = pos
		mf.hash[fix3HashSize+hashValue] = pos
		btSkipFunc(mf, lenLimit, pos, cur, curMatch, mf.depth, mf.cyclicPos)
		movePos(mf)
	}
}

func mfBT4Find(mf *matchFinder, matches []lzMatch) uint32 {
	lenLimit, cur, pos, ok := mfHeader(mf, true, 4)
	if !ok {
		return 0
	}
	hash2Value, hash3Value, hashValue := hash4Calc(mf, cur)
	delta2 := pos - mf.hash[hash2Value]
	delta3 := pos - mf.hash[fix3HashSize+hash3Value]
	curMatch := mf.hash[fix4HashSize+hashValue]
	mf.hash[hash2Value] = pos
	mf.hash[fix3HashSize+hash3Value] = pos
	mf.hash[fix4HashSize+hashValue] = pos

	lenBest := uint32(1)
	matchesCount := uint32(0)
	if delta2 < mf.cyclicSize && mf.buffer[cur-int(delta2)] == mf.buffer[cur] {
		lenBest = 2
		matches[0].len = 2
		matches[0].dist = delta2 - 1
		matchesCount = 1
	}
	if delta2 != delta3 && delta3 < mf.cyclicSize && mf.buffer[cur-int(delta3)] == mf.buffer[cur] {
		lenBest = 3
		matches[matchesCount].dist = delta3 - 1
		matchesCount++
		delta2 = delta3
	}
	if matchesCount != 0 {
		lenBest = matchLenAt(mf.buffer, cur, cur-int(delta2), lenBest, lenLimit)
		matches[matchesCount-1].len = lenBest
		if lenBest == lenLimit {
			btSkipFunc(mf, lenLimit, pos, cur, curMatch, mf.depth, mf.cyclicPos)
			movePos(mf)
			return matchesCount
		}
	}
	if lenBest < 3 {
		lenBest = 3
	}
	matchesCount = btFindFunc(mf, lenLimit, pos, cur, curMatch, mf.depth, matches, matchesCount, lenBest)
	movePos(mf)
	return matchesCount
}

func mfBT4Skip(mf *matchFinder, amount uint32) {
	// Keep the moving match-finder state in registers for the whole skip.
	// A match of maximum length can skip 273 positions, and reloading every
	// field through mf for each byte costs more than the tiny position
	// update itself. The state written here is exactly mfHeader plus
	// movePos/movePending; normalization commits mf before calling it.
	cyclicPos := mf.cyclicPos
	readPos := mf.readPos
	offset := mf.offset
	pending := mf.pending
	writePos := mf.writePos
	niceLen := mf.niceLen
	cyclicSize := mf.cyclicSize
	depth := mf.depth
	action := mf.action
	hash := mf.hash
	buffer := mf.buffer
	hashMask := mf.hashMask

	for amount > 0 {
		amount--
		lenLimit := writePos - readPos
		if niceLen <= lenLimit {
			lenLimit = niceLen
		} else if lenLimit < 4 || action == SyncFlush {
			readPos++
			pending++
			continue
		}
		cur := int(readPos)
		pos := readPos + offset

		temp := lzHashTable[buffer[cur]] ^ uint32(buffer[cur+1])
		hash2Value := temp & hash2Mask
		temp2 := temp ^ uint32(buffer[cur+2])<<8
		hash3Value := temp2 & hash3Mask
		hashValue := (temp2 ^ (lzHashTable[buffer[cur+3]] << 5)) & hashMask
		curMatch := hash[fix4HashSize+hashValue]
		hash[hash2Value] = pos
		hash[fix3HashSize+hash3Value] = pos
		hash[fix4HashSize+hashValue] = pos

		btSkipFunc(mf, lenLimit, pos, cur, curMatch, depth, cyclicPos)

		cyclicPos++
		if cyclicPos == cyclicSize {
			cyclicPos = 0
		}
		readPos++
		if readPos+offset == math.MaxUint32 {
			mf.cyclicPos = cyclicPos
			mf.readPos = readPos
			mf.pending = pending
			normalize(mf)
			offset = mf.offset
		}
	}

	mf.cyclicPos = cyclicPos
	mf.readPos = readPos
	mf.pending = pending
}
