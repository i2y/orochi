// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma lzma/lzma_encoder.c and
// lzma/lzma_encoder_private.h.

package lzma

import "math"

const (
	opts         = 1 << 12
	loopInputMax = opts + 1
)

type lzmaLengthEncoder struct {
	choice    uint16
	choice2   uint16
	low       [posStatesMax][lenLowSymbols]uint16
	mid       [posStatesMax][lenMidSymbols]uint16
	high      [lenHighSymbols]uint16
	prices    [posStatesMax][lenSymbols]uint32
	tableSize uint32
	counters  [posStatesMax]uint32
}

type lzmaOptimal struct {
	state          uint32
	prev1IsLiteral bool
	prev2          bool
	posPrev2       uint32
	backPrev2      uint32
	price          uint32
	posPrev        uint32
	backPrev       uint32
	backs          [reps]uint32
}

type lzma1Encoder struct {
	rc            rangeEncoder
	uncompSize    uint64
	outLimit      uint64
	uncompSizePtr *uint64
	state         uint32
	reps          [reps]uint32

	matches            [matchLenMax + 1]lzMatch
	matchesCount       uint32
	longestMatchLength uint32
	fastMode           bool
	isInitialized      bool
	isFlushed          bool
	useEOPM            bool
	posMask            uint32
	literalContextBits uint32
	literalMask        uint32
	literal            [literalCodersMax * literalCoderSize]uint16
	isMatch            [states][posStatesMax]uint16
	isRep              [states]uint16
	isRep0             [states]uint16
	isRep1             [states]uint16
	isRep2             [states]uint16
	isRep0Long         [states][posStatesMax]uint16
	distSlot           [distStates][distSlots]uint16
	distSpecial        [fullDistances - distModelEnd]uint16
	distAlign          [alignSize]uint16
	matchLenEncoder    lzmaLengthEncoder
	repLenEncoder      lzmaLengthEncoder
	distSlotPrices     [distStates][distSlots]uint32
	distPrices         [distStates][fullDistances]uint32
	distTableSize      uint32
	matchPriceCount    uint32
	alignPrices        [alignSize]uint32
	alignPriceCount    uint32
	optsEndIndex       uint32
	optsCurrentIndex   uint32
	opts               [opts]lzmaOptimal
}

func lengthUpdatePrices(lc *lzmaLengthEncoder, posState uint32) {
	tableSize := lc.tableSize
	lc.counters[posState] = tableSize
	a0 := rcBit0Price(lc.choice)
	a1 := rcBit1Price(lc.choice)
	b0 := a1 + rcBit0Price(lc.choice2)
	b1 := a1 + rcBit1Price(lc.choice2)
	prices := &lc.prices[posState]
	i := uint32(0)
	for ; i < tableSize && i < lenLowSymbols; i++ {
		prices[i] = a0 + rcBittreePrice(lc.low[posState][:], 0, lenLowBits, i)
	}
	for ; i < tableSize && i < lenLowSymbols+lenMidSymbols; i++ {
		prices[i] = b0 + rcBittreePrice(lc.mid[posState][:], 0, lenMidBits, i-lenLowSymbols)
	}
	for ; i < tableSize; i++ {
		prices[i] = b1 + rcBittreePrice(lc.high[:], 0, lenHighBits, i-lenLowSymbols-lenMidSymbols)
	}
}

func lengthEncode(rc *rangeEncoder, lc *lzmaLengthEncoder, posState, length uint32, fastMode bool) {
	length -= matchLenMin
	if length < lenLowSymbols {
		rc.bit(&lc.choice, 0)
		rc.bittree(lc.low[posState][:], 0, lenLowBits, length)
	} else {
		rc.bit(&lc.choice, 1)
		length -= lenLowSymbols
		if length < lenMidSymbols {
			rc.bit(&lc.choice2, 0)
			rc.bittree(lc.mid[posState][:], 0, lenMidBits, length)
		} else {
			rc.bit(&lc.choice2, 1)
			length -= lenMidSymbols
			rc.bittree(lc.high[:], 0, lenHighBits, length)
		}
	}
	if !fastMode {
		lc.counters[posState]--
		if lc.counters[posState] == 0 {
			lengthUpdatePrices(lc, posState)
		}
	}
}

func literalMatched(rc *rangeEncoder, subcoder []uint16, base int, matchByte, symbol uint32) {
	offset := uint32(0x100)
	symbol += uint32(1) << 8
	for {
		matchByte <<= 1
		matchBit := matchByte & offset
		subcoderIndex := offset + matchBit + (symbol >> 8)
		bit := (symbol >> 7) & 1
		rc.bit(&subcoder[base+int(subcoderIndex)], bit)
		symbol <<= 1
		offset &= ^(matchByte ^ symbol)
		if symbol >= 1<<16 {
			return
		}
	}
}

func literalEncode(coder *lzma1Encoder, mf *matchFinder, position uint32) {
	curByte := mf.buffer[int(mf.readPos-mf.readAhead)]
	idx := literalSubcoderIndex(coder.literalContextBits, coder.literalMask,
		position, mf.buffer[int(mf.readPos-mf.readAhead)-1])
	if coder.state < litStates {
		coder.state = updateLiteralNormal(coder.state)
		coder.rc.bittree(coder.literal[:], idx, 8, uint32(curByte))
	} else {
		coder.state = updateLiteralMatched(coder.state)
		matchByte := uint32(mf.buffer[int(mf.readPos)-int(coder.reps[0])-1-int(mf.readAhead)])
		literalMatched(&coder.rc, coder.literal[:], idx, matchByte, uint32(curByte))
	}
}

func matchEncode(coder *lzma1Encoder, posState, distance, length uint32) {
	coder.state = updateMatch(coder.state)
	lengthEncode(&coder.rc, &coder.matchLenEncoder, posState, length, coder.fastMode)

	distSlot := getDistSlot(distance)
	distState := getDistState(length)
	coder.rc.bittree(coder.distSlot[distState][:], 0, distSlotBits, distSlot)
	if distSlot >= distModelStart {
		footerBits := (distSlot >> 1) - 1
		base := (2 | (distSlot & 1)) << footerBits
		distReduced := distance - base
		if distSlot < distModelEnd {
			coder.rc.bittreeReverse(coder.distSpecial[:], int(base)-int(distSlot)-1,
				footerBits, distReduced)
		} else {
			coder.rc.direct(distReduced>>alignBits, footerBits-alignBits)
			coder.rc.bittreeReverse(coder.distAlign[:], 0, alignBits, distReduced&(alignSize-1))
			coder.alignPriceCount++
		}
	}
	coder.reps[3] = coder.reps[2]
	coder.reps[2] = coder.reps[1]
	coder.reps[1] = coder.reps[0]
	coder.reps[0] = distance
	coder.matchPriceCount++
}

func repMatchEncode(coder *lzma1Encoder, posState, rep, length uint32) {
	if rep == 0 {
		coder.rc.bit(&coder.isRep0[coder.state], 0)
		bit := uint32(0)
		if length != 1 {
			bit = 1
		}
		coder.rc.bit(&coder.isRep0Long[coder.state][posState], bit)
	} else {
		distance := coder.reps[rep]
		coder.rc.bit(&coder.isRep0[coder.state], 1)
		if rep == 1 {
			coder.rc.bit(&coder.isRep1[coder.state], 0)
		} else {
			coder.rc.bit(&coder.isRep1[coder.state], 1)
			coder.rc.bit(&coder.isRep2[coder.state], rep-2)
			if rep == 3 {
				coder.reps[3] = coder.reps[2]
			}
			coder.reps[2] = coder.reps[1]
		}
		coder.reps[1] = coder.reps[0]
		coder.reps[0] = distance
	}
	if length == 1 {
		coder.state = updateShortRep(coder.state)
	} else {
		lengthEncode(&coder.rc, &coder.repLenEncoder, posState, length, coder.fastMode)
		coder.state = updateLongRep(coder.state)
	}
}

func encodeSymbol(coder *lzma1Encoder, mf *matchFinder, back, length, position uint32) {
	posState := position & coder.posMask
	if back == math.MaxUint32 {
		coder.rc.bit(&coder.isMatch[coder.state][posState], 0)
		literalEncode(coder, mf, position)
	} else {
		coder.rc.bit(&coder.isMatch[coder.state][posState], 1)
		if back < reps {
			coder.rc.bit(&coder.isRep[coder.state], 1)
			repMatchEncode(coder, posState, back, length)
		} else {
			coder.rc.bit(&coder.isRep[coder.state], 0)
			matchEncode(coder, posState, back-reps, length)
		}
	}
	mf.readAhead -= length
}

func encodeInit(coder *lzma1Encoder, mf *matchFinder) bool {
	if mf.readPos == mf.readLimit {
		if mf.action == Run {
			return false
		}
	} else {
		mfSkip(mf, 1)
		mf.readAhead = 0
		coder.rc.bit(&coder.isMatch[0][0], 0)
		coder.rc.bittree(coder.literal[:], 0, 8, uint32(mf.buffer[0]))
		coder.uncompSize++
	}
	coder.isInitialized = true
	return true
}

func encodeEOPM(coder *lzma1Encoder, position uint32) {
	posState := position & coder.posMask
	coder.rc.bit(&coder.isMatch[coder.state][posState], 1)
	coder.rc.bit(&coder.isRep[coder.state], 0)
	matchEncode(coder, posState, math.MaxUint32, matchLenMin)
}

func lzmaEncodeCore(coder *lzma1Encoder, mf *matchFinder, out []byte, outPos *int, outSize int, limit uint32) Ret {
	if !coder.isInitialized && !encodeInit(coder, mf) {
		return OK
	}
	if coder.rc.encode(out, outPos, outSize) {
		return OK
	}
	if coder.isFlushed {
		return StreamEnd
	}

	for {
		if limit != math.MaxUint32 &&
			(mf.readPos-mf.readAhead >= limit ||
				uint64(*outPos)+coder.rc.pending() >= lzma2ChunkMax-loopInputMax) {
			break
		}
		if mf.readPos >= mf.readLimit {
			if mf.action == Run {
				return OK
			}
			if mf.readAhead == 0 {
				break
			}
		}

		var length, back uint32
		if coder.fastMode {
			lzmaOptimumFast(coder, mf, &back, &length)
		} else {
			lzmaOptimumNormal(coder, mf, &back, &length, uint32(coder.uncompSize))
		}
		encodeSymbol(coder, mf, back, length, uint32(coder.uncompSize))

		if coder.outLimit != 0 && coder.rc.encodeDummy(coder.outLimit) {
			coder.rc.forget()
			break
		}
		coder.uncompSize += uint64(length)
		if coder.rc.encode(out, outPos, outSize) {
			return OK
		}
	}

	if coder.uncompSizePtr != nil {
		*coder.uncompSizePtr = coder.uncompSize
	}
	if coder.useEOPM {
		encodeEOPM(coder, uint32(coder.uncompSize))
	}
	coder.rc.flush()
	if coder.rc.encode(out, outPos, outSize) {
		coder.isFlushed = true
		return OK
	}
	return StreamEnd
}

func lzmaEncode(coderAny any, mf *matchFinder, out []byte, outPos *int, outSize int) Ret {
	coder := coderAny.(*lzma1Encoder)
	if mf.action == SyncFlush {
		return OptionsError
	}
	return lzmaEncodeCore(coder, mf, out, outPos, outSize, math.MaxUint32)
}

func lzmaSetOutLimit(coderAny any, uncompSize *uint64, outLimit uint64) Ret {
	if outLimit < 6 {
		return BufError
	}
	coder := coderAny.(*lzma1Encoder)
	coder.outLimit = outLimit
	coder.uncompSizePtr = uncompSize
	coder.useEOPM = false
	return OK
}

func isLZMAOptionsValid(options *OptionsLZMA) bool {
	return isLCLPPBValid(options) && options.NiceLen >= matchLenMin &&
		options.NiceLen <= matchLenMax &&
		(options.Mode == ModeFast || options.Mode == ModeNormal)
}

func setLZOptions(lzOptions *lzOptions, options *OptionsLZMA) {
	lzOptions.beforeSize = opts
	lzOptions.dictSize = int(options.DictSize)
	lzOptions.afterSize = loopInputMax
	lzOptions.matchLenMax = matchLenMax
	lzOptions.niceLen = int(max(mfHashBytes(options.MF), options.NiceLen))
	lzOptions.matchFinder = options.MF
	lzOptions.depth = options.Depth
	lzOptions.presetDict = options.PresetDict
	lzOptions.presetDictSize = int(options.PresetDictSize)
}

func lengthEncoderReset(lencoder *lzmaLengthEncoder, numPosStates uint32, fastMode bool) {
	lencoder.choice = probabilityReset
	lencoder.choice2 = probabilityReset
	for posState := uint32(0); posState < numPosStates; posState++ {
		for i := range lencoder.low[posState] {
			lencoder.low[posState][i] = probabilityReset
		}
		for i := range lencoder.mid[posState] {
			lencoder.mid[posState][i] = probabilityReset
		}
	}
	for i := range lencoder.high {
		lencoder.high[i] = probabilityReset
	}
	if !fastMode {
		for posState := uint32(0); posState < numPosStates; posState++ {
			lengthUpdatePrices(lencoder, posState)
		}
	}
}

func lzmaEncoderReset(coder *lzma1Encoder, options *OptionsLZMA) Ret {
	if !isLZMAOptionsValid(options) {
		return OptionsError
	}
	coder.posMask = (uint32(1) << options.PB) - 1
	coder.literalContextBits = options.LC
	coder.literalMask = literalMaskCalc(options.LC, options.LP)
	coder.rc.reset()
	coder.state = stateLitLit
	for i := range coder.reps {
		coder.reps[i] = 0
	}
	literalCoders := literalCoderSize << (options.LC + options.LP)
	for i := 0; i < int(literalCoders); i++ {
		coder.literal[i] = probabilityReset
	}
	for i := 0; i < states; i++ {
		for j := uint32(0); j <= coder.posMask; j++ {
			coder.isMatch[i][j] = probabilityReset
			coder.isRep0Long[i][j] = probabilityReset
		}
		coder.isRep[i] = probabilityReset
		coder.isRep0[i] = probabilityReset
		coder.isRep1[i] = probabilityReset
		coder.isRep2[i] = probabilityReset
	}
	for i := range coder.distSpecial {
		coder.distSpecial[i] = probabilityReset
	}
	for i := 0; i < distStates; i++ {
		for j := range coder.distSlot[i] {
			coder.distSlot[i][j] = probabilityReset
		}
	}
	for i := range coder.distAlign {
		coder.distAlign[i] = probabilityReset
	}
	lengthEncoderReset(&coder.matchLenEncoder, 1<<options.PB, coder.fastMode)
	lengthEncoderReset(&coder.repLenEncoder, 1<<options.PB, coder.fastMode)
	coder.matchPriceCount = math.MaxUint32 / 2
	coder.alignPriceCount = math.MaxUint32 / 2
	coder.optsEndIndex = 0
	coder.optsCurrentIndex = 0
	return OK
}

func lzmaEncoderCreate(existing *any, id uint64, options *OptionsLZMA, lzOptions *lzOptions) Ret {
	coder, _ := (*existing).(*lzma1Encoder)
	if coder == nil {
		coder = &lzma1Encoder{}
		*existing = coder
	}
	switch options.Mode {
	case ModeFast:
		coder.fastMode = true
	case ModeNormal:
		coder.fastMode = false
		if options.DictSize > (uint32(1)<<30)+(uint32(1)<<29) {
			return OptionsError
		}
		logSize := uint32(0)
		for (uint32(1) << logSize) < options.DictSize {
			logSize++
		}
		coder.distTableSize = logSize * 2
		niceLen := max(mfHashBytes(options.MF), options.NiceLen)
		coder.matchLenEncoder.tableSize = niceLen + 1 - matchLenMin
		coder.repLenEncoder.tableSize = niceLen + 1 - matchLenMin
	default:
		return OptionsError
	}
	coder.isInitialized = options.PresetDict != nil && options.PresetDictSize > 0
	coder.isFlushed = false
	coder.uncompSize = 0
	coder.uncompSizePtr = nil
	coder.outLimit = 0
	coder.useEOPM = id == FilterLZMA1
	if id == FilterLZMA1EXT {
		if options.ExtFlags&^uint32(1) != 0 {
			return OptionsError
		}
		coder.useEOPM = options.ExtFlags&1 != 0
	}
	setLZOptions(lzOptions, options)
	return lzmaEncoderReset(coder, options)
}

func lzmaEncoderInitLZ(lz *lzEncoder, id uint64, optionsAny any, lzOptions *lzOptions) Ret {
	options, ok := optionsAny.(*OptionsLZMA)
	if !ok || options == nil {
		return ProgError
	}
	lz.code = lzmaEncode
	lz.setOutLimit = lzmaSetOutLimit
	return lzmaEncoderCreate(&lz.coder, id, options, lzOptions)
}

func lzmaEncoderInit(next *nextCoder, filters []filterInfo) Ret {
	return lzEncoderInit(next, filters, lzmaEncoderInitLZ)
}

func lzmaEncoderMemusage(optionsAny any) uint64 {
	options, ok := optionsAny.(*OptionsLZMA)
	if !ok || !isLZMAOptionsValid(options) {
		return math.MaxUint64
	}
	var lzOptions lzOptions
	setLZOptions(&lzOptions, options)
	usage := lzEncoderMemusage(&lzOptions)
	if usage == math.MaxUint64 {
		return math.MaxUint64
	}
	return 64<<10 + usage
}

func lzmaLCLPPBEncode(options *OptionsLZMA, out *byte) bool {
	if !isLCLPPBValid(options) {
		return true
	}
	*out = byte((options.PB*5+options.LP)*9 + options.LC)
	return false
}

func lzmaPropsEncode(optionsAny any, out []byte) Ret {
	options, ok := optionsAny.(*OptionsLZMA)
	if !ok || options == nil {
		return ProgError
	}
	if lzmaLCLPPBEncode(options, &out[0]) {
		return ProgError
	}
	out[1] = byte(options.DictSize)
	out[2] = byte(options.DictSize >> 8)
	out[3] = byte(options.DictSize >> 16)
	out[4] = byte(options.DictSize >> 24)
	return OK
}

func ModeIsSupported(mode Mode) bool { return mode == ModeFast || mode == ModeNormal }
