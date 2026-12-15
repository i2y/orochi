// SPDX-License-Identifier: 0BSD
//
// Go translation of the non-resumable mode of xz 5.8.5's liblzma
// lzma/lzma_decoder.c (lzma_decode). It decodes whole symbols with the range
// decoder state in local variables while the input has at least
// lzmaInRequired+1 bytes left, as the C code does with HAVE_SMALL unset; the
// resumable loop in lzma_decoder.go takes over when the input or the
// dictionary limit runs short. Both read the same bit stream.

package lzma

import "math"

// lzmaInRequired is LZMA_IN_REQUIRED: the most input one symbol can use.
const lzmaInRequired = 20

// Exit codes of decodeFast.
const (
	fastSlow  = iota // go on in the resumable loop
	fastCopy         // dict.repeat reached the limit with length bytes left
	fastEOPM         // the end-of-payload distance was decoded
	fastError        // data error
)

// fastRegs is the decoder state that decodeFast takes and gives back.
type fastRegs struct {
	ip                                    int
	state, rep0, rep1, rep2, rep3, length uint32
}

// rcBit is rc_normalize followed by rc_bit for the probability *p.
func rcBit(rng, code uint32, in []byte, ip int, p *uint16) (uint32, uint32, int, uint32) {
	if rng < rcTopValue {
		rng <<= rcShiftBits
		code = code<<rcShiftBits | uint32(in[ip])
		ip++
	}
	bound := (rng >> rcBitModelTotalBits) * uint32(*p)
	if code < bound {
		*p += uint16((rcBitModelTotal - uint32(*p)) >> rcMoveBits)
		return bound, code, ip, 0
	}
	*p -= *p >> rcMoveBits
	return rng - bound, code - bound, ip, 1
}

// rcNorm is rc_normalize.
func rcNorm(rng, code uint32, in []byte, ip int) (uint32, uint32, int) {
	if rng < rcTopValue {
		rng <<= rcShiftBits
		code = code<<rcShiftBits | uint32(in[ip])
		ip++
	}
	return rng, code, ip
}

// rcBitBL is rc_bit for a normalized range without a branch on the bit.
func rcBitBL(rng, code uint32, p *uint16) (uint32, uint32, uint32) {
	prob := int32(*p)
	bound := (rng >> rcBitModelTotalBits) * uint32(prob)
	var bit uint32
	if code >= bound {
		bit = 1
	}
	mask := -bit
	*p = uint16(prob - ((prob - int32(2017&^mask)) >> rcMoveBits))
	return bound + (mask & (rng - bound - bound)), code - bound&mask, bit
}

// rcDirect is rc_normalize followed by rc_direct for one bit.
func rcDirect(rng, code uint32, in []byte, ip int, dest uint32) (uint32, uint32, int, uint32) {
	if rng < rcTopValue {
		rng <<= rcShiftBits
		code = code<<rcShiftBits | uint32(in[ip])
		ip++
	}
	rng >>= 1
	code -= rng
	mask := uint32(0) - (code >> 31)
	code += rng & mask
	return rng, code, ip, (dest << 1) + mask + 1
}

// lenDecodeFast is len_decode_fast: the length of a match, from MATCH_LEN_MIN.
func lenDecodeFast(ld *lzmaLengthDecoder, posState, rng, code uint32, in []byte, ip int) (uint32, uint32, int, uint32) {
	var bit, symbol uint32
	rng, code, ip, bit = rcBit(rng, code, in, ip, &ld.choice)
	if bit == 0 {
		symbol = 1
		low := &ld.low[posState]
		for i := 0; i < lenLowBits; i++ {
			rng, code, ip = rcNorm(rng, code, in, ip)
			rng, code, bit = rcBitBL(rng, code, &low[symbol])
			symbol = symbol<<1 + bit
		}
		return rng, code, ip, symbol - lenLowSymbols + matchLenMin
	}
	rng, code, ip, bit = rcBit(rng, code, in, ip, &ld.choice2)
	if bit == 0 {
		symbol = 1
		mid := &ld.mid[posState]
		for i := 0; i < lenMidBits; i++ {
			rng, code, ip = rcNorm(rng, code, in, ip)
			rng, code, bit = rcBitBL(rng, code, &mid[symbol])
			symbol = symbol<<1 + bit
		}
		return rng, code, ip, symbol - lenMidSymbols + matchLenMin + lenLowSymbols
	}
	symbol = 1
	for i := 0; i < lenHighBits; i++ {
		rng, code, ip = rcNorm(rng, code, in, ip)
		rng, code, bit = rcBitBL(rng, code, &ld.high[symbol])
		symbol = symbol<<1 + bit
	}
	return rng, code, ip, symbol - lenHighSymbols + matchLenMin + lenLowSymbols + lenMidSymbols
}

// decodeFast decodes symbols while in[ip] is before fastEnd and the
// dictionary is not full. It stores the range decoder state in c.rc and the
// rest in r.
func (c *lzma1Decoder) decodeFast(d *dict, in []byte, fastEnd int, r *fastRegs) int {
	rng, code := c.rc.rang, c.rc.code
	ip := r.ip
	state, rep0, rep1, rep2, rep3 := r.state, r.rep0, r.rep1, r.rep2, r.rep3
	length := r.length
	posMask := c.posMask
	exit := fastSlow

	for ip < fastEnd && d.pos != d.limit {
		posState := uint32(d.pos) & posMask
		var bit uint32

		rng, code, ip, bit = rcBit(rng, code, in, ip, &c.isMatch[state][posState])
		if bit == 0 {
			// Literal.
			base := literalSubcoderIndex(c.literalContextBits, c.literalMask, uint32(d.pos), d.get0())
			probs := c.literal[base : base+literalCoderSize]
			symbol := uint32(1)
			if state < litStates {
				state = updateLiteralNormal(state)
				for symbol < 1<<8 {
					rng, code, ip = rcNorm(rng, code, in, ip)
					rng, code, bit = rcBitBL(rng, code, &probs[symbol])
					symbol = symbol<<1 + bit
				}
			} else {
				state = updateLiteralMatched(state)
				matchByte := uint32(d.get(rep0)) << 1
				offset := uint32(0x100)
				for symbol < 1<<8 {
					matchBit := matchByte & offset
					rng, code, ip = rcNorm(rng, code, in, ip)
					rng, code, bit = rcBitBL(rng, code, &probs[offset+matchBit+symbol])
					if bit == 0 {
						offset &^= matchBit
					} else {
						offset &= matchBit
					}
					symbol = symbol<<1 + bit
					matchByte <<= 1
				}
			}
			d.put(byte(symbol))
			continue
		}

		rng, code, ip, bit = rcBit(rng, code, in, ip, &c.isRep[state])
		if bit == 0 {
			// Simple match.
			state = updateMatch(state)
			rep3, rep2, rep1 = rep2, rep1, rep0
			rng, code, ip, length = lenDecodeFast(&c.matchLenDecoder, posState, rng, code, in, ip)

			slotProbs := &c.distSlot[getDistState(length)]
			slot := uint32(1)
			for i := 0; i < distSlotBits; i++ {
				rng, code, ip = rcNorm(rng, code, in, ip)
				rng, code, bit = rcBitBL(rng, code, &slotProbs[slot])
				slot = slot<<1 + bit
			}
			slot -= distSlots

			if slot < distModelStart {
				rep0 = slot
			} else {
				limit := (slot >> 1) - 1
				rep0 = 2 + (slot & 1)
				if slot < distModelEnd {
					rep0 <<= limit
					base := int(rep0) - int(slot) - 1
					symbol := uint32(1)
					for offset := uint32(0); offset < limit; offset++ {
						rng, code, ip = rcNorm(rng, code, in, ip)
						rng, code, bit = rcBitBL(rng, code, &c.posSpecial[base+int(symbol)])
						symbol = symbol<<1 + bit
						if bit != 0 {
							rep0 += uint32(1) << offset
						}
					}
				} else {
					for limit -= alignBits; limit > 0; limit-- {
						rng, code, ip, rep0 = rcDirect(rng, code, in, ip, rep0)
					}
					rep0 <<= alignBits
					symbol := uint32(0)
					for offset := uint32(1); offset < alignSize; offset <<= 1 {
						rng, code, ip = rcNorm(rng, code, in, ip)
						rng, code, bit = rcBitBL(rng, code, &c.posAlign[offset+symbol])
						if bit != 0 {
							symbol += offset
						}
					}
					rep0 += symbol
					if rep0 == math.MaxUint32 {
						exit = fastEOPM
						break
					}
				}
			}
			if !d.isDistanceValid(int(rep0)) {
				exit = fastError
				break
			}
		} else {
			// Repeated match.
			if !d.isDistanceValid(0) {
				exit = fastError
				break
			}
			rng, code, ip, bit = rcBit(rng, code, in, ip, &c.isRep0[state])
			if bit == 0 {
				rng, code, ip, bit = rcBit(rng, code, in, ip, &c.isRep0Long[state][posState])
				if bit == 0 {
					state = updateShortRep(state)
					d.put(d.get(rep0))
					continue
				}
			} else {
				rng, code, ip, bit = rcBit(rng, code, in, ip, &c.isRep1[state])
				if bit == 0 {
					rep0, rep1 = rep1, rep0
				} else {
					rng, code, ip, bit = rcBit(rng, code, in, ip, &c.isRep2[state])
					if bit == 0 {
						rep0, rep1, rep2 = rep2, rep0, rep1
					} else {
						rep0, rep1, rep2, rep3 = rep3, rep0, rep1, rep2
					}
				}
			}
			state = updateLongRep(state)
			rng, code, ip, length = lenDecodeFast(&c.repLenDecoder, posState, rng, code, in, ip)
		}

		if d.repeat(rep0, &length) {
			exit = fastCopy
			break
		}
	}

	c.rc.rang, c.rc.code = rng, code
	r.ip = ip
	r.state, r.rep0, r.rep1, r.rep2, r.rep3, r.length = state, rep0, rep1, rep2, rep3, length
	return exit
}
