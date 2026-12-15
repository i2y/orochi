// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma lzma/lzma_encoder_optimum_normal.c.

package lzma

import "math"

func updateLiteralOptimum(state uint32) uint32 {
	if state <= stateShortRepLitLit {
		return stateLitLit
	}
	if state <= stateLitShortRep {
		return state - 3
	}
	return state - 6
}

func getLiteralPrice(coder *lzma1Encoder, pos, prevByte uint32, matchMode bool, matchByte, symbol uint32) uint32 {
	base := literalSubcoderIndex(coder.literalContextBits, coder.literalMask, pos, byte(prevByte))
	price := uint32(0)
	if !matchMode {
		return rcBittreePrice(coder.literal[:], base, 8, symbol)
	}
	offset := uint32(0x100)
	symbol += uint32(1) << 8
	for {
		matchByte <<= 1
		matchBit := matchByte & offset
		subcoderIndex := offset + matchBit + (symbol >> 8)
		bit := (symbol >> 7) & 1
		price += rcBitPrice(coder.literal[base+int(subcoderIndex)], bit)
		symbol <<= 1
		offset &= ^(matchByte ^ symbol)
		if symbol >= 1<<16 {
			return price
		}
	}
}

func getLenPrice(lencoder *lzmaLengthEncoder, length, posState uint32) uint32 {
	return lencoder.prices[posState][length-matchLenMin]
}

func getShortRepPrice(coder *lzma1Encoder, state, posState uint32) uint32 {
	return rcBit0Price(coder.isRep0[state]) + rcBit0Price(coder.isRep0Long[state][posState])
}

func getPureRepPrice(coder *lzma1Encoder, repIndex, state, posState uint32) uint32 {
	if repIndex == 0 {
		return rcBit0Price(coder.isRep0[state]) + rcBit1Price(coder.isRep0Long[state][posState])
	}
	price := rcBit1Price(coder.isRep0[state])
	if repIndex == 1 {
		price += rcBit0Price(coder.isRep1[state])
	} else {
		price += rcBit1Price(coder.isRep1[state])
		price += rcBitPrice(coder.isRep2[state], repIndex-2)
	}
	return price
}

func getRepPrice(coder *lzma1Encoder, repIndex, length, state, posState uint32) uint32 {
	return getLenPrice(&coder.repLenEncoder, length, posState) +
		getPureRepPrice(coder, repIndex, state, posState)
}

func getDistLenPrice(coder *lzma1Encoder, dist, length, posState uint32) uint32 {
	distState := getDistState(length)
	var price uint32
	if dist < fullDistances {
		price = coder.distPrices[distState][dist]
	} else {
		distSlot := getDistSlot2(dist)
		price = coder.distSlotPrices[distState][distSlot] + coder.alignPrices[dist&(alignSize-1)]
	}
	return price + getLenPrice(&coder.matchLenEncoder, length, posState)
}

func fillDistPrices(coder *lzma1Encoder) {
	for distState := uint32(0); distState < distStates; distState++ {
		for distSlot := uint32(0); distSlot < coder.distTableSize; distSlot++ {
			coder.distSlotPrices[distState][distSlot] = rcBittreePrice(
				coder.distSlot[distState][:], 0, distSlotBits, distSlot)
		}
		for distSlot := uint32(distModelEnd); distSlot < coder.distTableSize; distSlot++ {
			coder.distSlotPrices[distState][distSlot] += rcDirectPrice(((distSlot >> 1) - 1) - alignBits)
		}
		for i := uint32(0); i < distModelStart; i++ {
			coder.distPrices[distState][i] = coder.distSlotPrices[distState][i]
		}
	}
	for i := uint32(distModelStart); i < fullDistances; i++ {
		distSlot := getDistSlot(i)
		footerBits := (distSlot >> 1) - 1
		base := (2 | (distSlot & 1)) << footerBits
		price := rcBittreeReversePrice(coder.distSpecial[:], int(base)-int(distSlot)-1,
			footerBits, i-base)
		for distState := uint32(0); distState < distStates; distState++ {
			coder.distPrices[distState][i] = price + coder.distSlotPrices[distState][distSlot]
		}
	}
	coder.matchPriceCount = 0
}

func fillAlignPrices(coder *lzma1Encoder) {
	for i := uint32(0); i < alignSize; i++ {
		coder.alignPrices[i] = rcBittreeReversePrice(coder.distAlign[:], 0, alignBits, i)
	}
	coder.alignPriceCount = 0
}

func makeLiteral(optimal *lzmaOptimal) {
	optimal.backPrev = math.MaxUint32
	optimal.prev1IsLiteral = false
}

func makeShortRep(optimal *lzmaOptimal) {
	optimal.backPrev = 0
	optimal.prev1IsLiteral = false
}

func isShortRepOptimal(optimal *lzmaOptimal) bool { return optimal.backPrev == 0 }

func backward(coder *lzma1Encoder, lenRes, backRes *uint32, cur uint32) {
	coder.optsEndIndex = cur
	posMem := coder.opts[cur].posPrev
	backMem := coder.opts[cur].backPrev

	for {
		if coder.opts[cur].prev1IsLiteral {
			makeLiteral(&coder.opts[posMem])
			coder.opts[posMem].posPrev = posMem - 1
			if coder.opts[cur].prev2 {
				coder.opts[posMem-1].prev1IsLiteral = false
				coder.opts[posMem-1].posPrev = coder.opts[cur].posPrev2
				coder.opts[posMem-1].backPrev = coder.opts[cur].backPrev2
			}
		}

		posPrev := posMem
		backCur := backMem
		backMem = coder.opts[posPrev].backPrev
		posMem = coder.opts[posPrev].posPrev
		coder.opts[posPrev].backPrev = backCur
		coder.opts[posPrev].posPrev = cur
		cur = posPrev
		if cur == 0 {
			break
		}
	}

	coder.optsCurrentIndex = coder.opts[0].posPrev
	*lenRes = coder.opts[0].posPrev
	*backRes = coder.opts[0].backPrev
}

func helper1(coder *lzma1Encoder, mf *matchFinder, backRes, lenRes *uint32, position uint32) uint32 {
	niceLen := mf.niceLen
	var lenMain, matchesCount uint32
	if mf.readAhead == 0 {
		lenMain = mfFind(mf, &matchesCount, coder.matches[:])
	} else {
		lenMain = coder.longestMatchLength
		matchesCount = coder.matchesCount
	}

	bufAvail := min(mf.avail()+1, matchLenMax)
	if bufAvail < 2 {
		*backRes = math.MaxUint32
		*lenRes = 1
		return math.MaxUint32
	}
	bufPos := mf.ptr() - 1

	var repLens [reps]uint32
	repMaxIndex := 0
	for i := 0; i < reps; i++ {
		bufBack := bufPos - int(coder.reps[i]) - 1
		if notEqual16(mf.buffer, bufPos, bufBack) {
			repLens[i] = 0
			continue
		}
		repLens[i] = matchLenAt(mf.buffer, bufPos, bufBack, 2, bufAvail)
		if repLens[i] > repLens[repMaxIndex] {
			repMaxIndex = i
		}
	}

	if repLens[repMaxIndex] >= niceLen {
		*backRes = uint32(repMaxIndex)
		*lenRes = repLens[repMaxIndex]
		mfSkip(mf, *lenRes-1)
		return math.MaxUint32
	}
	if lenMain >= niceLen {
		*backRes = coder.matches[matchesCount-1].dist + reps
		*lenRes = lenMain
		mfSkip(mf, lenMain-1)
		return math.MaxUint32
	}

	currentByte := uint32(mf.buffer[bufPos])
	matchByte := uint32(mf.buffer[bufPos-int(coder.reps[0])-1])
	if lenMain < 2 && currentByte != matchByte && repLens[repMaxIndex] < 2 {
		*backRes = math.MaxUint32
		*lenRes = 1
		return math.MaxUint32
	}

	coder.opts[0].state = coder.state
	posState := position & coder.posMask
	coder.opts[1].price = rcBit0Price(coder.isMatch[coder.state][posState]) +
		getLiteralPrice(coder, position, uint32(mf.buffer[bufPos-1]),
			coder.state >= litStates, matchByte, currentByte)
	makeLiteral(&coder.opts[1])

	matchPrice := rcBit1Price(coder.isMatch[coder.state][posState])
	repMatchPrice := matchPrice + rcBit1Price(coder.isRep[coder.state])
	if matchByte == currentByte {
		shortRepPrice := repMatchPrice + getShortRepPrice(coder, coder.state, posState)
		if shortRepPrice < coder.opts[1].price {
			coder.opts[1].price = shortRepPrice
			makeShortRep(&coder.opts[1])
		}
	}

	lenEnd := max(lenMain, repLens[repMaxIndex])
	if lenEnd < 2 {
		*backRes = coder.opts[1].backPrev
		*lenRes = 1
		return math.MaxUint32
	}
	coder.opts[1].posPrev = 0
	for i := 0; i < reps; i++ {
		coder.opts[0].backs[i] = coder.reps[i]
	}
	for length := lenEnd; length >= 2; length-- {
		coder.opts[length].price = rcInfinityPrice
		if length == 2 {
			break
		}
	}

	for i := uint32(0); i < reps; i++ {
		repLen := repLens[i]
		if repLen < 2 {
			continue
		}
		price := repMatchPrice + getPureRepPrice(coder, i, coder.state, posState)
		for {
			curAndLenPrice := price + getLenPrice(&coder.repLenEncoder, repLen, posState)
			if curAndLenPrice < coder.opts[repLen].price {
				coder.opts[repLen].price = curAndLenPrice
				coder.opts[repLen].posPrev = 0
				coder.opts[repLen].backPrev = i
				coder.opts[repLen].prev1IsLiteral = false
			}
			repLen--
			if repLen < 2 {
				break
			}
		}
	}

	normalMatchPrice := matchPrice + rcBit0Price(coder.isRep[coder.state])
	length := uint32(2)
	if repLens[0] >= 2 {
		length = repLens[0] + 1
	}
	if length <= lenMain {
		i := uint32(0)
		for length > coder.matches[i].len {
			i++
		}
		for {
			dist := coder.matches[i].dist
			curAndLenPrice := normalMatchPrice + getDistLenPrice(coder, dist, length, posState)
			if curAndLenPrice < coder.opts[length].price {
				coder.opts[length].price = curAndLenPrice
				coder.opts[length].posPrev = 0
				coder.opts[length].backPrev = dist + reps
				coder.opts[length].prev1IsLiteral = false
			}
			if length == coder.matches[i].len {
				i++
				if i == matchesCount {
					break
				}
			}
			length++
		}
	}
	return lenEnd
}

func helper2(coder *lzma1Encoder, repDistances *[reps]uint32, buf []byte, bufPos int, lenEnd uint32,
	position, cur, niceLen, bufAvailFull uint32) uint32 {
	matchesCount := coder.matchesCount
	newLen := coder.longestMatchLength
	posPrev := coder.opts[cur].posPrev
	var state uint32

	if coder.opts[cur].prev1IsLiteral {
		posPrev--
		if coder.opts[cur].prev2 {
			state = coder.opts[coder.opts[cur].posPrev2].state
			if coder.opts[cur].backPrev2 < reps {
				state = updateLongRep(state)
			} else {
				state = updateMatch(state)
			}
		} else {
			state = coder.opts[posPrev].state
		}
		state = updateLiteralOptimum(state)
	} else {
		state = coder.opts[posPrev].state
	}

	if posPrev == cur-1 {
		if isShortRepOptimal(&coder.opts[cur]) {
			state = updateShortRep(state)
		} else {
			state = updateLiteralOptimum(state)
		}
	} else {
		var pos uint32
		if coder.opts[cur].prev1IsLiteral && coder.opts[cur].prev2 {
			posPrev = coder.opts[cur].posPrev2
			pos = coder.opts[cur].backPrev2
			state = updateLongRep(state)
		} else {
			pos = coder.opts[cur].backPrev
			if pos < reps {
				state = updateLongRep(state)
			} else {
				state = updateMatch(state)
			}
		}

		if pos < reps {
			repDistances[0] = coder.opts[posPrev].backs[pos]
			i := uint32(1)
			for ; i <= pos; i++ {
				repDistances[i] = coder.opts[posPrev].backs[i-1]
			}
			for ; i < reps; i++ {
				repDistances[i] = coder.opts[posPrev].backs[i]
			}
		} else {
			repDistances[0] = pos - reps
			for i := uint32(1); i < reps; i++ {
				repDistances[i] = coder.opts[posPrev].backs[i-1]
			}
		}
	}

	coder.opts[cur].state = state
	for i := 0; i < reps; i++ {
		coder.opts[cur].backs[i] = repDistances[i]
	}
	curPrice := coder.opts[cur].price

	currentByte := uint32(buf[bufPos])
	matchByte := uint32(buf[bufPos-int(repDistances[0])-1])
	posState := position & coder.posMask

	curAnd1Price := curPrice + rcBit0Price(coder.isMatch[state][posState]) +
		getLiteralPrice(coder, position, uint32(buf[bufPos-1]),
			state >= litStates, matchByte, currentByte)

	nextIsLiteral := false
	if curAnd1Price < coder.opts[cur+1].price {
		coder.opts[cur+1].price = curAnd1Price
		coder.opts[cur+1].posPrev = cur
		makeLiteral(&coder.opts[cur+1])
		nextIsLiteral = true
	}

	matchPrice := curPrice + rcBit1Price(coder.isMatch[state][posState])
	repMatchPrice := matchPrice + rcBit1Price(coder.isRep[state])

	if matchByte == currentByte &&
		!(coder.opts[cur+1].posPrev < cur && coder.opts[cur+1].backPrev == 0) {
		shortRepPrice := repMatchPrice + getShortRepPrice(coder, state, posState)
		if shortRepPrice <= coder.opts[cur+1].price {
			coder.opts[cur+1].price = shortRepPrice
			coder.opts[cur+1].posPrev = cur
			makeShortRep(&coder.opts[cur+1])
			nextIsLiteral = true
		}
	}

	if bufAvailFull < 2 {
		return lenEnd
	}
	bufAvail := min(bufAvailFull, niceLen)

	if !nextIsLiteral && matchByte != currentByte {
		bufBack := bufPos - int(repDistances[0]) - 1
		limit := min(bufAvailFull, niceLen+1)
		lenTest := matchLenAt(buf, bufPos, bufBack, 1, limit) - 1
		if lenTest >= 2 {
			state2 := updateLiteralOptimum(state)
			posStateNext := (position + 1) & coder.posMask
			nextRepMatchPrice := curAnd1Price +
				rcBit1Price(coder.isMatch[state2][posStateNext]) +
				rcBit1Price(coder.isRep[state2])
			offset := cur + 1 + lenTest
			for lenEnd < offset {
				lenEnd++
				coder.opts[lenEnd].price = rcInfinityPrice
			}
			curAndLenPrice := nextRepMatchPrice +
				getRepPrice(coder, 0, lenTest, state2, posStateNext)
			if curAndLenPrice < coder.opts[offset].price {
				coder.opts[offset].price = curAndLenPrice
				coder.opts[offset].posPrev = cur + 1
				coder.opts[offset].backPrev = 0
				coder.opts[offset].prev1IsLiteral = true
				coder.opts[offset].prev2 = false
			}
		}
	}

	startLen := uint32(2)
	for repIndex := uint32(0); repIndex < reps; repIndex++ {
		bufBack := bufPos - int(repDistances[repIndex]) - 1
		if notEqual16(buf, bufPos, bufBack) {
			continue
		}
		lenTest := matchLenAt(buf, bufPos, bufBack, 2, bufAvail)
		for lenEnd < cur+lenTest {
			lenEnd++
			coder.opts[lenEnd].price = rcInfinityPrice
		}
		lenTestTemp := lenTest
		price := repMatchPrice + getPureRepPrice(coder, repIndex, state, posState)
		for {
			curAndLenPrice := price + getLenPrice(&coder.repLenEncoder, lenTest, posState)
			if curAndLenPrice < coder.opts[cur+lenTest].price {
				coder.opts[cur+lenTest].price = curAndLenPrice
				coder.opts[cur+lenTest].posPrev = cur
				coder.opts[cur+lenTest].backPrev = repIndex
				coder.opts[cur+lenTest].prev1IsLiteral = false
			}
			lenTest--
			if lenTest < 2 {
				break
			}
		}
		lenTest = lenTestTemp
		if repIndex == 0 {
			startLen = lenTest + 1
		}

		lenTest2 := lenTest + 1
		limit := min(bufAvailFull, lenTest2+niceLen)
		if lenTest2 < limit {
			lenTest2 = matchLenAt(buf, bufPos, bufBack, lenTest2, limit)
		}
		lenTest2 -= lenTest + 1
		if lenTest2 >= 2 {
			state2 := updateLongRep(state)
			posStateNext := (position + lenTest) & coder.posMask
			curAndLenLiteralPrice := price +
				getLenPrice(&coder.repLenEncoder, lenTest, posState) +
				rcBit0Price(coder.isMatch[state2][posStateNext]) +
				getLiteralPrice(coder, position+lenTest,
					uint32(buf[bufPos+int(lenTest)-1]), true,
					uint32(buf[bufBack+int(lenTest)]), uint32(buf[bufPos+int(lenTest)]))

			state2 = updateLiteralOptimum(state2)
			posStateNext = (position + lenTest + 1) & coder.posMask
			nextRepMatchPrice := curAndLenLiteralPrice +
				rcBit1Price(coder.isMatch[state2][posStateNext]) +
				rcBit1Price(coder.isRep[state2])
			offset := cur + lenTest + 1 + lenTest2
			for lenEnd < offset {
				lenEnd++
				coder.opts[lenEnd].price = rcInfinityPrice
			}
			curAndLenPrice := nextRepMatchPrice +
				getRepPrice(coder, 0, lenTest2, state2, posStateNext)
			if curAndLenPrice < coder.opts[offset].price {
				coder.opts[offset].price = curAndLenPrice
				coder.opts[offset].posPrev = cur + lenTest + 1
				coder.opts[offset].backPrev = 0
				coder.opts[offset].prev1IsLiteral = true
				coder.opts[offset].prev2 = true
				coder.opts[offset].posPrev2 = cur
				coder.opts[offset].backPrev2 = repIndex
			}
		}
	}

	if newLen > bufAvail {
		newLen = bufAvail
		matchesCount = 0
		for newLen > coder.matches[matchesCount].len {
			matchesCount++
		}
		coder.matches[matchesCount].len = newLen
		matchesCount++
	}

	if newLen >= startLen {
		normalMatchPrice := matchPrice + rcBit0Price(coder.isRep[state])
		for lenEnd < cur+newLen {
			lenEnd++
			coder.opts[lenEnd].price = rcInfinityPrice
		}
		i := uint32(0)
		for startLen > coder.matches[i].len {
			i++
		}
		for lenTest := startLen; ; lenTest++ {
			curBack := coder.matches[i].dist
			curAndLenPrice := normalMatchPrice +
				getDistLenPrice(coder, curBack, lenTest, posState)
			if curAndLenPrice < coder.opts[cur+lenTest].price {
				coder.opts[cur+lenTest].price = curAndLenPrice
				coder.opts[cur+lenTest].posPrev = cur
				coder.opts[cur+lenTest].backPrev = curBack + reps
				coder.opts[cur+lenTest].prev1IsLiteral = false
			}

			if lenTest == coder.matches[i].len {
				bufBack := bufPos - int(curBack) - 1
				lenTest2 := lenTest + 1
				limit := min(bufAvailFull, lenTest2+niceLen)
				if lenTest2 < limit {
					lenTest2 = matchLenAt(buf, bufPos, bufBack, lenTest2, limit)
				}
				lenTest2 -= lenTest + 1
				if lenTest2 >= 2 {
					state2 := updateMatch(state)
					posStateNext := (position + lenTest) & coder.posMask
					curAndLenLiteralPrice := curAndLenPrice +
						rcBit0Price(coder.isMatch[state2][posStateNext]) +
						getLiteralPrice(coder, position+lenTest,
							uint32(buf[bufPos+int(lenTest)-1]), true,
							uint32(buf[bufBack+int(lenTest)]), uint32(buf[bufPos+int(lenTest)]))

					state2 = updateLiteralOptimum(state2)
					posStateNext = (posStateNext + 1) & coder.posMask
					nextRepMatchPrice := curAndLenLiteralPrice +
						rcBit1Price(coder.isMatch[state2][posStateNext]) +
						rcBit1Price(coder.isRep[state2])
					offset := cur + lenTest + 1 + lenTest2
					for lenEnd < offset {
						lenEnd++
						coder.opts[lenEnd].price = rcInfinityPrice
					}
					curAndLenPrice = nextRepMatchPrice +
						getRepPrice(coder, 0, lenTest2, state2, posStateNext)
					if curAndLenPrice < coder.opts[offset].price {
						coder.opts[offset].price = curAndLenPrice
						coder.opts[offset].posPrev = cur + lenTest + 1
						coder.opts[offset].backPrev = 0
						coder.opts[offset].prev1IsLiteral = true
						coder.opts[offset].prev2 = true
						coder.opts[offset].posPrev2 = cur
						coder.opts[offset].backPrev2 = curBack + reps
					}
				}
				i++
				if i == matchesCount {
					break
				}
			}
		}
	}
	return lenEnd
}

func lzmaOptimumNormal(coder *lzma1Encoder, mf *matchFinder, backRes, lenRes *uint32, position uint32) {
	if coder.optsEndIndex != coder.optsCurrentIndex {
		*lenRes = coder.opts[coder.optsCurrentIndex].posPrev - coder.optsCurrentIndex
		*backRes = coder.opts[coder.optsCurrentIndex].backPrev
		coder.optsCurrentIndex = coder.opts[coder.optsCurrentIndex].posPrev
		return
	}

	if mf.readAhead == 0 {
		if coder.matchPriceCount >= 1<<7 {
			fillDistPrices(coder)
		}
		if coder.alignPriceCount >= alignSize {
			fillAlignPrices(coder)
		}
	}

	lenEnd := helper1(coder, mf, backRes, lenRes, position)
	if lenEnd == math.MaxUint32 {
		return
	}
	var repDistances [reps]uint32
	copy(repDistances[:], coder.reps[:])

	cur := uint32(1)
	for ; cur < lenEnd; cur++ {
		coder.longestMatchLength = mfFind(mf, &coder.matchesCount, coder.matches[:])
		if coder.longestMatchLength >= mf.niceLen {
			break
		}
		lenEnd = helper2(coder, &repDistances, mf.buffer, mf.ptr()-1, lenEnd,
			position+cur, cur, mf.niceLen, min(mf.avail()+1, opts-1-cur))
	}
	backward(coder, lenRes, backRes, cur)
}
