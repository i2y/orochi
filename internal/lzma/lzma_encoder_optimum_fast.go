// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma lzma/lzma_encoder_optimum_fast.c.

package lzma

import "math"

func changePair(smallDist, bigDist uint32) bool { return bigDist>>7 > smallDist }

func notEqual16(buf []byte, a, b int) bool {
	return buf[a] != buf[b] || buf[a+1] != buf[b+1]
}

func lzmaOptimumFast(coder *lzma1Encoder, mf *matchFinder, backRes, lenRes *uint32) {
	niceLen := mf.niceLen
	var lenMain uint32
	var matchesCount uint32
	if mf.readAhead == 0 {
		lenMain = mfFind(mf, &matchesCount, coder.matches[:])
	} else {
		lenMain = coder.longestMatchLength
		matchesCount = coder.matchesCount
	}

	bufPos := mf.ptr() - 1
	bufAvail := min(mf.avail()+1, matchLenMax)
	if bufAvail < 2 {
		*backRes = math.MaxUint32
		*lenRes = 1
		return
	}

	repLen := uint32(0)
	repIndex := uint32(0)
	for i := uint32(0); i < reps; i++ {
		bufBack := bufPos - int(coder.reps[i]) - 1
		if notEqual16(mf.buffer, bufPos, bufBack) {
			continue
		}
		length := matchLenAt(mf.buffer, bufPos, bufBack, 2, bufAvail)
		if length >= niceLen {
			*backRes = i
			*lenRes = length
			mfSkip(mf, length-1)
			return
		}
		if length > repLen {
			repIndex = i
			repLen = length
		}
	}

	if lenMain >= niceLen {
		*backRes = coder.matches[matchesCount-1].dist + reps
		*lenRes = lenMain
		mfSkip(mf, lenMain-1)
		return
	}

	backMain := uint32(0)
	if lenMain >= 2 {
		backMain = coder.matches[matchesCount-1].dist
		for matchesCount > 1 && lenMain == coder.matches[matchesCount-2].len+1 {
			if !changePair(coder.matches[matchesCount-2].dist, backMain) {
				break
			}
			matchesCount--
			lenMain = coder.matches[matchesCount-1].len
			backMain = coder.matches[matchesCount-1].dist
		}
		if lenMain == 2 && backMain >= 0x80 {
			lenMain = 1
		}
	}

	if repLen >= 2 {
		if repLen+1 >= lenMain ||
			(repLen+2 >= lenMain && backMain > 1<<9) ||
			(repLen+3 >= lenMain && backMain > 1<<15) {
			*backRes = repIndex
			*lenRes = repLen
			mfSkip(mf, repLen-1)
			return
		}
	}

	if lenMain < 2 || bufAvail <= 2 {
		*backRes = math.MaxUint32
		*lenRes = 1
		return
	}

	coder.longestMatchLength = mfFind(mf, &coder.matchesCount, coder.matches[:])
	if coder.longestMatchLength >= 2 {
		newDist := coder.matches[coder.matchesCount-1].dist
		if (coder.longestMatchLength >= lenMain && newDist < backMain) ||
			(coder.longestMatchLength == lenMain+1 && !changePair(backMain, newDist)) ||
			coder.longestMatchLength > lenMain+1 ||
			(coder.longestMatchLength+1 >= lenMain && lenMain >= 3 && changePair(newDist, backMain)) {
			*backRes = math.MaxUint32
			*lenRes = 1
			return
		}
	}

	bufPos++
	limit := max(uint32(2), lenMain-1)
	for i := uint32(0); i < reps; i++ {
		back := bufPos - int(coder.reps[i]) - 1
		same := true
		for j := uint32(0); j < limit; j++ {
			if mf.buffer[bufPos+int(j)] != mf.buffer[back+int(j)] {
				same = false
				break
			}
		}
		if same {
			*backRes = math.MaxUint32
			*lenRes = 1
			return
		}
	}

	*backRes = backMain + reps
	*lenRes = lenMain
	mfSkip(mf, lenMain-2)
}
