// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma lzma/lzma_decoder.c. This is the
// resumable mode, which can stop between any two bits when the input or the
// dictionary runs out; lzma_decoder_fast.go has the non-resumable mode that
// runs while enough input is left. Both decode the same bit stream.

package lzma

import "math"

const rcShiftBits = 8
const rcTopValue uint32 = 1 << 24
const rcBitModelTotalBits = 11
const rcBitModelTotal uint32 = 1 << rcBitModelTotalBits
const rcMoveBits = 5
const probabilityReset = uint16(rcBitModelTotal >> 1)

const (
	posStatesMax = 1 << PBMax
	states       = 12
	litStates    = 7
)

const (
	stateLitLit = iota
	stateMatchLitLit
	stateRepLitLit
	stateShortRepLitLit
	stateMatchLit
	stateRepLit
	stateShortRepLit
	stateLitMatch
	stateLitLongRep
	stateLitShortRep
	stateNonlitMatch
	stateNonlitRep
)

const (
	literalCoderSize  = 0x300
	literalCodersMax  = 1 << LCLPMax
	matchLenMin       = 2
	lenLowBits        = 3
	lenLowSymbols     = 1 << lenLowBits
	lenMidBits        = 3
	lenMidSymbols     = 1 << lenMidBits
	lenHighBits       = 8
	lenHighSymbols    = 1 << lenHighBits
	lenSymbols        = lenLowSymbols + lenMidSymbols + lenHighSymbols
	matchLenMax       = matchLenMin + lenSymbols - 1
	distStates        = 4
	distSlotBits      = 6
	distSlots         = 1 << distSlotBits
	distModelStart    = 4
	distModelEnd      = 14
	fullDistancesBits = distModelEnd / 2
	fullDistances     = 1 << fullDistancesBits
	alignBits         = 4
	alignSize         = 1 << alignBits
	reps              = 4
)

func isLCLPPBValid(options *OptionsLZMA) bool {
	return options != nil && options.LC <= LCLPMax && options.LP <= LCLPMax &&
		options.LC+options.LP <= LCLPMax && options.PB <= PBMax
}

func literalMaskCalc(lc, lp uint32) uint32 {
	return (uint32(0x100) << lp) - (uint32(0x100) >> lc)
}

func literalSubcoderIndex(lc, literalMask, pos uint32, prevByte byte) int {
	return int(3 * ((((pos << 8) + uint32(prevByte)) & literalMask) << lc))
}

func getDistState(length uint32) uint32 {
	if length < distStates+matchLenMin {
		return length - matchLenMin
	}
	return distStates - 1
}

func updateLiteralNormal(state uint32) uint32 {
	if state <= stateShortRepLitLit {
		return stateLitLit
	}
	return state - 3
}

func updateLiteralMatched(state uint32) uint32 {
	if state <= stateLitShortRep {
		return state - 3
	}
	return state - 6
}

func updateMatch(state uint32) uint32 {
	if state < litStates {
		return stateLitMatch
	}
	return stateNonlitMatch
}

func updateLongRep(state uint32) uint32 {
	if state < litStates {
		return stateLitLongRep
	}
	return stateNonlitRep
}

func updateShortRep(state uint32) uint32 {
	if state < litStates {
		return stateLitShortRep
	}
	return stateNonlitRep
}

type rangeDecoder struct {
	rang          uint32
	code          uint32
	initBytesLeft uint32
}

func (rc *rangeDecoder) reset() {
	rc.rang = math.MaxUint32
	rc.code = 0
	rc.initBytesLeft = 5
}

func (rc *rangeDecoder) readInit(in []byte, inPos *int, inSize int) Ret {
	for rc.initBytesLeft > 0 {
		if *inPos == inSize {
			return OK
		}
		if rc.initBytesLeft == 5 && in[*inPos] != 0 {
			return DataError
		}
		rc.code = (rc.code << 8) | uint32(in[*inPos])
		*inPos++
		rc.initBytesLeft--
	}
	return StreamEnd
}

func (rc *rangeDecoder) normalize(in []byte, inPos *int, inSize int) bool {
	if rc.rang < rcTopValue {
		if *inPos == inSize {
			return false
		}
		rc.rang <<= rcShiftBits
		rc.code = (rc.code << rcShiftBits) | uint32(in[*inPos])
		*inPos++
	}
	return true
}

func (rc *rangeDecoder) bit(prob *uint16, in []byte, inPos *int, inSize int) (uint32, bool) {
	if !rc.normalize(in, inPos, inSize) {
		return 0, false
	}
	bound := (rc.rang >> rcBitModelTotalBits) * uint32(*prob)
	if rc.code < bound {
		rc.rang = bound
		*prob += uint16((rcBitModelTotal - uint32(*prob)) >> rcMoveBits)
		return 0, true
	}
	rc.rang -= bound
	rc.code -= bound
	*prob -= *prob >> rcMoveBits
	return 1, true
}

func (rc *rangeDecoder) directBit(dest *uint32, in []byte, inPos *int, inSize int) bool {
	if !rc.normalize(in, inPos, inSize) {
		return false
	}
	rc.rang >>= 1
	rc.code -= rc.rang
	bound := uint32(0) - (rc.code >> 31)
	rc.code += rc.rang & bound
	*dest = (*dest << 1) + bound + 1
	return true
}

func (rc *rangeDecoder) isFinished() bool { return rc.code == 0 }

type lzmaLengthDecoder struct {
	choice  uint16
	choice2 uint16
	low     [posStatesMax][lenLowSymbols]uint16
	mid     [posStatesMax][lenMidSymbols]uint16
	high    [lenHighSymbols]uint16
}

func (ld *lzmaLengthDecoder) reset(numPosStates uint32) {
	ld.choice = probabilityReset
	ld.choice2 = probabilityReset
	for posState := uint32(0); posState < numPosStates; posState++ {
		for i := 0; i < 1<<lenLowBits; i++ {
			ld.low[posState][i] = probabilityReset
		}
		for i := 0; i < 1<<lenMidBits; i++ {
			ld.mid[posState][i] = probabilityReset
		}
	}
	for i := range ld.high {
		ld.high[i] = probabilityReset
	}
}

const (
	seqNormalize = iota
	seqIsMatch
	seqLiteral
	seqLiteralMatched
	seqLiteralWrite
	seqIsRep
	seqMatchLenChoice
	seqMatchLenChoice2
	seqMatchLenBittree
	seqDistSlot
	seqDistModel
	seqDirect
	seqAlign
	seqEOPM
	seqIsRep0
	seqShortrep
	seqIsRep0Long
	seqIsRep1
	seqIsRep2
	seqRepLenChoice
	seqRepLenChoice2
	seqRepLenBittree
	seqCopy
)

type lzma1Decoder struct {
	literal [literalCodersMax * literalCoderSize]uint16

	isMatch    [states][posStatesMax]uint16
	isRep      [states]uint16
	isRep0     [states]uint16
	isRep1     [states]uint16
	isRep2     [states]uint16
	isRep0Long [states][posStatesMax]uint16

	distSlot   [distStates][distSlots]uint16
	posSpecial [fullDistances - distModelEnd]uint16
	posAlign   [alignSize]uint16

	matchLenDecoder lzmaLengthDecoder
	repLenDecoder   lzmaLengthDecoder

	rc    rangeDecoder
	state uint32
	rep0  uint32
	rep1  uint32
	rep2  uint32
	rep3  uint32

	posMask            uint32
	literalContextBits uint32
	literalMask        uint32

	uncompressedSize uint64
	allowEOPM        bool
	eopmIsValid      bool

	sequence int

	// State of an incomplete symbol. probsIndex is the integer equivalent
	// of C's probability *probs when it points into pos_special; lenWhich
	// selects the active length probability tree.
	symbol     uint32
	limit      uint32
	offset     uint32
	length     uint32
	probsIndex int
	lenWhich   int
}

func (c *lzma1Decoder) reset(options *OptionsLZMA) {
	c.posMask = (uint32(1) << options.PB) - 1
	coders := literalCoderSize << (options.LC + options.LP)
	for i := 0; i < coders; i++ {
		c.literal[i] = probabilityReset
	}
	c.literalContextBits = options.LC
	c.literalMask = literalMaskCalc(options.LC, options.LP)

	c.state = stateLitLit
	c.rep0, c.rep1, c.rep2, c.rep3 = 0, 0, 0, 0
	c.rc.reset()

	for i := 0; i < states; i++ {
		for j := uint32(0); j <= c.posMask; j++ {
			c.isMatch[i][j] = probabilityReset
			c.isRep0Long[i][j] = probabilityReset
		}
		c.isRep[i] = probabilityReset
		c.isRep0[i] = probabilityReset
		c.isRep1[i] = probabilityReset
		c.isRep2[i] = probabilityReset
	}
	for i := 0; i < distStates; i++ {
		for j := range c.distSlot[i] {
			c.distSlot[i][j] = probabilityReset
		}
	}
	for i := range c.posSpecial {
		c.posSpecial[i] = probabilityReset
	}
	for i := range c.posAlign {
		c.posAlign[i] = probabilityReset
	}

	numPosStates := uint32(1) << options.PB
	c.matchLenDecoder.reset(numPosStates)
	c.repLenDecoder.reset(numPosStates)

	c.sequence = seqIsMatch
	c.symbol = 0
	c.limit = 0
	c.offset = 0
	c.length = 0
	c.probsIndex = 0
	c.lenWhich = 0
}

func (c *lzma1Decoder) setUncompressed(size uint64, allowEOPM bool) {
	c.uncompressedSize = size
	c.allowEOPM = allowEOPM
	c.eopmIsValid = size == VLIUnknown
}

// lenProbs returns the probability for the active length bittree node.
func (c *lzma1Decoder) lenProb(posState uint32) *uint16 {
	ld := &c.matchLenDecoder
	if c.lenWhich >= 2 {
		ld = &c.repLenDecoder
	}
	switch c.lenWhich {
	case 0, 2:
		return &ld.low[posState][c.symbol]
	case 1, 3:
		return &ld.mid[posState][c.symbol]
	default:
		return &ld.high[c.symbol]
	}
}

func lzmaDecode(coderAny any, d *dict, in []byte, inPos *int, inSize int) Ret {
	coder := coderAny.(*lzma1Decoder)
	if ret := coder.rc.readInit(in, inPos, inSize); ret != StreamEnd {
		return ret
	}

	dictStart := d.pos
	state := coder.state
	rep0, rep1, rep2, rep3 := coder.rep0, coder.rep1, coder.rep2, coder.rep3
	posMask := coder.posMask
	symbol := coder.symbol
	limit := coder.limit
	offset := coder.offset
	length := coder.length
	probsIndex := coder.probsIndex
	lenWhich := coder.lenWhich
	literalMask := coder.literalMask
	literalContextBits := coder.literalContextBits
	posState := uint32(d.pos) & posMask
	ret := OK

	mightFinishWithoutEOPM := false
	if coder.uncompressedSize != VLIUnknown && coder.uncompressedSize <= uint64(d.limit-d.pos) {
		d.limit = d.pos + int(coder.uncompressedSize)
		mightFinishWithoutEOPM = true
	}

	// The non-resumable mode may run while a symbol's worth of input is
	// certain to be there (rc_to_local computes the same limit).
	fastEnd := *inPos
	if inSize-*inPos > lzmaInRequired {
		fastEnd = inSize - lzmaInRequired
	}

	for {
		if coder.sequence == seqIsMatch && *inPos < fastEnd && d.pos != d.limit {
			regs := fastRegs{ip: *inPos, state: state, rep0: rep0, rep1: rep1, rep2: rep2, rep3: rep3, length: length}
			exit := coder.decodeFast(d, in, fastEnd, &regs)
			*inPos = regs.ip
			state, rep0, rep1, rep2, rep3, length = regs.state, regs.rep0, regs.rep1, regs.rep2, regs.rep3, regs.length
			switch exit {
			case fastCopy:
				coder.sequence = seqCopy
				goto out
			case fastEOPM:
				if !coder.eopmIsValid {
					ret = DataError
					goto out
				}
				coder.sequence = seqEOPM
			case fastError:
				ret = DataError
				goto out
			}
		}

		posState = uint32(d.pos) & posMask

		switch coder.sequence {
		case seqNormalize:
			if !coder.rc.normalize(in, inPos, inSize) {
				goto out
			}
			coder.sequence = seqIsMatch
			continue

		case seqIsMatch:
			if mightFinishWithoutEOPM && d.pos == d.limit {
				if !coder.rc.normalize(in, inPos, inSize) {
					coder.sequence = seqNormalize
					goto out
				}
				if coder.rc.isFinished() {
					ret = StreamEnd
					goto out
				}
				if !coder.allowEOPM {
					ret = DataError
					goto out
				}
				coder.eopmIsValid = true
			}

			bit, ok := coder.rc.bit(&coder.isMatch[state][posState], in, inPos, inSize)
			if !ok {
				coder.sequence = seqIsMatch
				goto out
			}
			if bit == 0 {
				idx := literalSubcoderIndex(literalContextBits, literalMask, uint32(d.pos), d.get0())
				probsIndex = idx
				symbol = 1
				if state < litStates {
					state = updateLiteralNormal(state)
					coder.sequence = seqLiteral
				} else {
					state = updateLiteralMatched(state)
					length = uint32(d.get(rep0)) << 1
					offset = 0x100
					coder.sequence = seqLiteralMatched
				}
			} else {
				coder.sequence = seqIsRep
			}
			continue

		case seqLiteral:
			for symbol < 1<<8 {
				bit, ok := coder.rc.bit(&coder.literal[probsIndex+int(symbol)], in, inPos, inSize)
				if !ok {
					goto save
				}
				symbol = (symbol << 1) + bit
			}
			coder.sequence = seqLiteralWrite
			continue

		case seqLiteralMatched:
			for symbol < 1<<8 {
				matchBit := length & offset
				subcoderIndex := offset + matchBit + symbol
				bit, ok := coder.rc.bit(&coder.literal[probsIndex+int(subcoderIndex)], in, inPos, inSize)
				if !ok {
					goto save
				}
				if bit == 0 {
					offset &^= matchBit
				} else {
					offset &= matchBit
				}
				symbol = (symbol << 1) + bit
				length <<= 1
			}
			coder.sequence = seqLiteralWrite
			continue

		case seqLiteralWrite:
			if d.putSafe(byte(symbol)) {
				coder.sequence = seqLiteralWrite
				goto out
			}
			coder.sequence = seqIsMatch
			continue

		case seqIsRep:
			bit, ok := coder.rc.bit(&coder.isRep[state], in, inPos, inSize)
			if !ok {
				coder.sequence = seqIsRep
				goto out
			}
			if bit == 0 {
				state = updateMatch(state)
				rep3, rep2, rep1 = rep2, rep1, rep0
				length = matchLenMin
				lenWhich = 0
				coder.sequence = seqMatchLenChoice
			} else {
				if !d.isDistanceValid(0) {
					ret = DataError
					goto out
				}
				coder.sequence = seqIsRep0
			}
			continue

		case seqMatchLenChoice, seqRepLenChoice:
			ld := &coder.matchLenDecoder
			baseSeq := seqMatchLenChoice
			whichBase := 0
			if coder.sequence == seqRepLenChoice {
				ld = &coder.repLenDecoder
				baseSeq = seqRepLenChoice
				whichBase = 2
			}
			bit, ok := coder.rc.bit(&ld.choice, in, inPos, inSize)
			if !ok {
				coder.sequence = baseSeq
				goto saveLen
			}
			if bit == 0 {
				lenWhich = whichBase
				limit = lenLowSymbols
				length = matchLenMin
			} else {
				coder.sequence = baseSeq + 1
				lenWhich = whichBase + 10 // marker while choice2 is pending
				continue
			}
			symbol = 1
			coder.sequence = baseSeq + 2
			continue

		case seqMatchLenChoice2, seqRepLenChoice2:
			ld := &coder.matchLenDecoder
			baseSeq := seqMatchLenChoice
			whichBase := 0
			if coder.sequence == seqRepLenChoice2 {
				ld = &coder.repLenDecoder
				baseSeq = seqRepLenChoice
				whichBase = 2
			}
			bit, ok := coder.rc.bit(&ld.choice2, in, inPos, inSize)
			if !ok {
				coder.sequence = baseSeq + 1
				goto saveLen
			}
			if bit == 0 {
				lenWhich = whichBase + 1
				limit = lenMidSymbols
				length = matchLenMin + lenLowSymbols
			} else {
				lenWhich = whichBase + 4 // high
				limit = lenHighSymbols
				length = matchLenMin + lenLowSymbols + lenMidSymbols
			}
			symbol = 1
			coder.sequence = baseSeq + 2
			continue

		case seqMatchLenBittree, seqRepLenBittree:
			baseSeq := seqMatchLenBittree
			if coder.sequence == seqRepLenBittree {
				baseSeq = seqRepLenBittree
			}
			// lenWhich values 0/1 are match low/mid and 2/3 rep low/mid;
			// 4/6 are high trees.
			for symbol < limit {
				var prob *uint16
				switch lenWhich {
				case 0:
					prob = &coder.matchLenDecoder.low[posState][symbol]
				case 1:
					prob = &coder.matchLenDecoder.mid[posState][symbol]
				case 2:
					prob = &coder.repLenDecoder.low[posState][symbol]
				case 3:
					prob = &coder.repLenDecoder.mid[posState][symbol]
				case 4:
					prob = &coder.matchLenDecoder.high[symbol]
				default:
					prob = &coder.repLenDecoder.high[symbol]
				}
				bit, ok := coder.rc.bit(prob, in, inPos, inSize)
				if !ok {
					coder.sequence = baseSeq
					goto saveLen
				}
				symbol = (symbol << 1) + bit
			}
			length += symbol - limit
			if baseSeq == seqMatchLenBittree {
				probsIndex = 0
				symbol = 1
				coder.sequence = seqDistSlot
			} else {
				coder.sequence = seqCopy
			}
			continue

		case seqDistSlot:
			probRow := &coder.distSlot[getDistState(length)]
			for symbol < distSlots {
				bit, ok := coder.rc.bit(&probRow[symbol], in, inPos, inSize)
				if !ok {
					goto save
				}
				symbol = (symbol << 1) + bit
			}
			symbol -= distSlots
			if symbol < distModelStart {
				rep0 = symbol
			} else {
				limit = (symbol >> 1) - 1
				rep0 = 2 + (symbol & 1)
				if symbol < distModelEnd {
					rep0 <<= limit
					probsIndex = int(rep0) - int(symbol) - 1
					symbol = 1
					offset = 0
					coder.sequence = seqDistModel
					continue
				}
				limit -= alignBits
				coder.sequence = seqDirect
				continue
			}
			if !d.isDistanceValid(int(rep0)) {
				ret = DataError
				goto out
			}
			coder.sequence = seqCopy
			continue

		case seqDistModel:
			for {
				bit, ok := coder.rc.bit(&coder.posSpecial[probsIndex+int(symbol)], in, inPos, inSize)
				if !ok {
					goto save
				}
				symbol = (symbol << 1) + bit
				if bit != 0 {
					rep0 += uint32(1) << offset
				}
				offset++
				if offset >= limit {
					break
				}
			}
			if !d.isDistanceValid(int(rep0)) {
				ret = DataError
				goto out
			}
			coder.sequence = seqCopy
			continue

		case seqDirect:
			for limit > 0 {
				if !coder.rc.directBit(&rep0, in, inPos, inSize) {
					goto save
				}
				limit--
			}
			rep0 <<= alignBits
			symbol = 0
			offset = 1
			coder.sequence = seqAlign
			continue

		case seqAlign:
			for offset < alignSize {
				idx := offset + symbol
				bit, ok := coder.rc.bit(&coder.posAlign[idx], in, inPos, inSize)
				if !ok {
					goto save
				}
				if bit != 0 {
					symbol += offset
				}
				offset <<= 1
			}
			rep0 += symbol
			if rep0 == math.MaxUint32 {
				if !coder.eopmIsValid {
					ret = DataError
					goto out
				}
				coder.sequence = seqEOPM
				continue
			}
			if !d.isDistanceValid(int(rep0)) {
				ret = DataError
				goto out
			}
			coder.sequence = seqCopy
			continue

		case seqEOPM:
			if !coder.rc.normalize(in, inPos, inSize) {
				goto out
			}
			if coder.rc.isFinished() {
				ret = StreamEnd
			} else {
				ret = DataError
			}
			goto out

		case seqIsRep0:
			bit, ok := coder.rc.bit(&coder.isRep0[state], in, inPos, inSize)
			if !ok {
				coder.sequence = seqIsRep0
				goto out
			}
			if bit == 0 {
				coder.sequence = seqIsRep0Long
			} else {
				coder.sequence = seqIsRep1
			}
			continue

		case seqIsRep0Long:
			bit, ok := coder.rc.bit(&coder.isRep0Long[state][posState], in, inPos, inSize)
			if !ok {
				coder.sequence = seqIsRep0Long
				goto out
			}
			if bit == 0 {
				state = updateShortRep(state)
				coder.sequence = seqShortrep
			} else {
				state = updateLongRep(state)
				length = matchLenMin
				lenWhich = 2
				coder.sequence = seqRepLenChoice
			}
			continue

		case seqShortrep:
			if d.putSafe(d.get(rep0)) {
				coder.sequence = seqShortrep
				goto out
			}
			coder.sequence = seqIsMatch
			continue

		case seqIsRep1:
			bit, ok := coder.rc.bit(&coder.isRep1[state], in, inPos, inSize)
			if !ok {
				coder.sequence = seqIsRep1
				goto out
			}
			if bit == 0 {
				distance := rep1
				rep1 = rep0
				rep0 = distance
			} else {
				coder.sequence = seqIsRep2
				continue
			}
			state = updateLongRep(state)
			length = matchLenMin
			lenWhich = 2
			coder.sequence = seqRepLenChoice
			continue

		case seqIsRep2:
			bit, ok := coder.rc.bit(&coder.isRep2[state], in, inPos, inSize)
			if !ok {
				coder.sequence = seqIsRep2
				goto out
			}
			if bit == 0 {
				distance := rep2
				rep2 = rep1
				rep1 = rep0
				rep0 = distance
			} else {
				distance := rep3
				rep3 = rep2
				rep2 = rep1
				rep1 = rep0
				rep0 = distance
			}
			state = updateLongRep(state)
			length = matchLenMin
			lenWhich = 2
			coder.sequence = seqRepLenChoice
			continue

		case seqCopy:
			if d.repeat(rep0, &length) {
				coder.sequence = seqCopy
				goto out
			}
			coder.sequence = seqIsMatch
			continue
		}
	}

saveLen:
	coder.lenWhich = lenWhich
save:
	coder.symbol = symbol
	coder.limit = limit
	coder.offset = offset
	coder.length = length
	coder.probsIndex = probsIndex
out:
	coder.state = state
	coder.rep0 = rep0
	coder.rep1 = rep1
	coder.rep2 = rep2
	coder.rep3 = rep3
	if coder.sequence != seqMatchLenChoice && coder.sequence != seqMatchLenChoice2 &&
		coder.sequence != seqMatchLenBittree && coder.sequence != seqRepLenChoice &&
		coder.sequence != seqRepLenChoice2 && coder.sequence != seqRepLenBittree {
		coder.lenWhich = lenWhich
	}
	coder.symbol = symbol
	coder.limit = limit
	coder.offset = offset
	coder.length = length
	coder.probsIndex = probsIndex

	if coder.uncompressedSize != VLIUnknown {
		coder.uncompressedSize -= uint64(d.pos - dictStart)
		if coder.uncompressedSize == 0 && ret == OK &&
			(coder.sequence == seqLiteralWrite || coder.sequence == seqShortrep || coder.sequence == seqCopy) {
			ret = DataError
		}
	}

	if ret == StreamEnd {
		coder.rc.reset()
		coder.sequence = seqIsMatch
	}
	return ret
}

func lzmaDecoderCreate(lz *lzDecoder, options *OptionsLZMA, lzOptions *lzOptions) Ret {
	if lz.coder == nil {
		coder := &lzma1Decoder{}
		lz.coder = coder
		lz.code = lzmaDecode
		lz.reset = func(coderAny any, optionsAny any) {
			coderAny.(*lzma1Decoder).reset(optionsAny.(*OptionsLZMA))
		}
		lz.setUncompressed = func(coderAny any, size uint64, allowEOPM bool) {
			coderAny.(*lzma1Decoder).setUncompressed(size, allowEOPM)
		}
	}
	lzOptions.dictSize = int(options.DictSize)
	lzOptions.presetDict = options.PresetDict
	lzOptions.presetDictSize = int(options.PresetDictSize)
	return OK
}

func lzmaDecoderInitLZ(lz *lzDecoder, id uint64, optionsAny any, lzOptions *lzOptions) Ret {
	options := optionsAny.(*OptionsLZMA)
	if !isLCLPPBValid(options) {
		return ProgError
	}
	uncompSize := uint64(VLIUnknown)
	allowEOPM := true
	if id == FilterLZMA1EXT {
		if options.ExtFlags&^uint32(1) != 0 {
			return OptionsError
		}
		uncompSize = uint64(options.ExtSizeLow) + uint64(options.ExtSizeHigh)<<32
		allowEOPM = options.ExtFlags&1 != 0 || uncompSize == VLIUnknown
	}
	if ret := lzmaDecoderCreate(lz, options, lzOptions); ret != OK {
		return ret
	}
	coder := lz.coder.(*lzma1Decoder)
	coder.reset(options)
	coder.setUncompressed(uncompSize, allowEOPM)
	return OK
}

func lzmaDecoderInit(next *nextCoder, filters []filterInfo) Ret {
	return lzDecoderInit(next, filters, lzmaDecoderInitLZ)
}

func lzmaLCLPPBDecode(options *OptionsLZMA, b byte) bool {
	if b > (4*5+4)*9+8 {
		return true
	}
	options.PB = uint32(b) / (9 * 5)
	b -= byte(options.PB * 9 * 5)
	options.LP = uint32(b) / 9
	options.LC = uint32(b) - options.LP*9
	return options.LC+options.LP > LCLPMax
}

func lzmaDecoderMemusageNoCheck(options any) uint64 {
	opt := options.(*OptionsLZMA)
	// sizeof(lzma_lzma1_decoder) is 28352 bytes on a 64-bit target.
	return 28352 + lzDecoderMemusage(int(opt.DictSize))
}

func czeroLzmaDecoder() *lzma1Decoder { return &lzma1Decoder{} }

func lzmaDecoderMemusage(options any) uint64 {
	opt, ok := options.(*OptionsLZMA)
	if !ok || !isLCLPPBValid(opt) {
		return math.MaxUint64
	}
	return lzmaDecoderMemusageNoCheck(options)
}

func lzmaPropsDecode(props []byte) (any, Ret) {
	if len(props) != 5 {
		return nil, OptionsError
	}
	opt := &OptionsLZMA{}
	if lzmaLCLPPBDecode(opt, props[0]) {
		return nil, OptionsError
	}
	opt.DictSize = uint32(props[1]) | uint32(props[2])<<8 | uint32(props[3])<<16 | uint32(props[4])<<24
	return opt, OK
}
