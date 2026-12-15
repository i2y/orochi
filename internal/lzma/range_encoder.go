// SPDX-License-Identifier: 0BSD
//
// Go translation of xz 5.8.5's liblzma rangecoder/range_encoder.h,
// rangecoder/price.h and lzma/fastpos.h.

package lzma

import "math/bits"

const rcSymbolsMax = 53

const (
	rcBit0 = iota
	rcBit1
	rcDirect0
	rcDirect1
	rcFlush
)

type rangeEncoder struct {
	low       uint64
	cacheSize uint64
	rang      uint32
	cache     byte
	outTotal  uint64
	count     int
	pos       int
	symbols   [rcSymbolsMax]uint8
	probs     [rcSymbolsMax]*uint16
}

func (rc *rangeEncoder) reset() {
	rc.low = 0
	rc.cacheSize = 1
	rc.rang = ^uint32(0)
	rc.cache = 0
	rc.outTotal = 0
	rc.count = 0
	rc.pos = 0
}

func (rc *rangeEncoder) forget() { rc.count = 0 }

func (rc *rangeEncoder) bit(prob *uint16, bit uint32) {
	rc.symbols[rc.count] = uint8(bit)
	rc.probs[rc.count] = prob
	rc.count++
}

func (rc *rangeEncoder) bittree(probs []uint16, base int, bitCount uint32, symbol uint32) {
	modelIndex := uint32(1)
	for {
		bitCount--
		bit := (symbol >> bitCount) & 1
		rc.bit(&probs[base+int(modelIndex)], bit)
		modelIndex = (modelIndex << 1) + bit
		if bitCount == 0 {
			return
		}
	}
}

func (rc *rangeEncoder) bittreeReverse(probs []uint16, base int, bitCount uint32, symbol uint32) {
	modelIndex := uint32(1)
	for {
		bit := symbol & 1
		symbol >>= 1
		rc.bit(&probs[base+int(modelIndex)], bit)
		modelIndex = (modelIndex << 1) + bit
		bitCount--
		if bitCount == 0 {
			return
		}
	}
}

func (rc *rangeEncoder) direct(value, bitCount uint32) {
	for {
		bitCount--
		rc.symbols[rc.count] = rcDirect0 + uint8((value>>bitCount)&1)
		rc.count++
		if bitCount == 0 {
			return
		}
	}
}

func (rc *rangeEncoder) flush() {
	for i := 0; i < 5; i++ {
		rc.symbols[rc.count] = rcFlush
		rc.count++
	}
}

func (rc *rangeEncoder) shiftLow(out []byte, outPos *int, outSize int) bool {
	if uint32(rc.low) < 0xff000000 || uint32(rc.low>>32) != 0 {
		for {
			if *outPos == outSize {
				return true
			}
			out[*outPos] = rc.cache + byte(rc.low>>32)
			*outPos++
			rc.outTotal++
			rc.cache = 0xff
			rc.cacheSize--
			if rc.cacheSize == 0 {
				break
			}
		}
		rc.cache = byte(rc.low >> 24)
	}
	rc.cacheSize++
	rc.low = (rc.low & 0x00ffffff) << rcShiftBits
	return false
}

func rcShiftLowDummy(low, cacheSize *uint64, cache *byte, outPos *uint64, outSize uint64) bool {
	if uint32(*low) < 0xff000000 || uint32(*low>>32) != 0 {
		for {
			if *outPos == outSize {
				return true
			}
			*outPos++
			*cache = 0xff
			*cacheSize--
			if *cacheSize == 0 {
				break
			}
		}
		*cache = byte(*low >> 24)
	}
	*cacheSize++
	*low = (*low & 0x00ffffff) << rcShiftBits
	return false
}

func rcShiftLowValues(low, cacheSize uint64, cache byte, outTotal uint64,
	out []byte, outPos, outSize int) (uint64, uint64, byte, uint64, int, bool) {
	if uint32(low) < 0xff000000 || uint32(low>>32) != 0 {
		for {
			if outPos == outSize {
				return low, cacheSize, cache, outTotal, outPos, true
			}
			out[outPos] = cache + byte(low>>32)
			outPos++
			outTotal++
			cache = 0xff
			cacheSize--
			if cacheSize == 0 {
				break
			}
		}
		cache = byte(low >> 24)
	}
	cacheSize++
	low = (low & 0x00ffffff) << rcShiftBits
	return low, cacheSize, cache, outTotal, outPos, false
}

func (rc *rangeEncoder) encode(out []byte, outPos *int, outSize int) bool {
	// Keep the encoder state in locals across the loop. Writing a probability
	// through a pointer otherwise makes the compiler reload every field for
	// every queued bit. This is only a register-allocation version of
	// rc_encode and rc_shift_low; the state transitions are unchanged.
	low, cacheSize, rang, cache := rc.low, rc.cacheSize, rc.rang, rc.cache
	outTotal, pos, count := rc.outTotal, rc.pos, rc.count
	symbols := rc.symbols[:count]
	probs := rc.probs[:count]
	opos := *outPos
	full := false

	for pos < count {
		if rang < rcTopValue {
			low, cacheSize, cache, outTotal, opos, full = rcShiftLowValues(low, cacheSize, cache, outTotal, out, opos, outSize)
			if full {
				goto done
			}
			rang <<= rcShiftBits
		}

		switch symbols[pos] {
		case rcBit0:
			probPtr := probs[pos]
			prob := *probPtr
			rang = (rang >> rcBitModelTotalBits) * uint32(prob)
			prob += (uint16(rcBitModelTotal) - prob) >> rcMoveBits
			*probPtr = prob
		case rcBit1:
			probPtr := probs[pos]
			prob := *probPtr
			bound := uint32(prob) * (rang >> rcBitModelTotalBits)
			low += uint64(bound)
			rang -= bound
			prob -= prob >> rcMoveBits
			*probPtr = prob
		case rcDirect0:
			rang >>= 1
		case rcDirect1:
			rang >>= 1
			low += uint64(rang)
		case rcFlush:
			rang = ^uint32(0)
			for {
				low, cacheSize, cache, outTotal, opos, full = rcShiftLowValues(low, cacheSize, cache, outTotal, out, opos, outSize)
				if full {
					goto done
				}
				pos++
				if pos >= count {
					break
				}
			}
			rc.reset()
			*outPos = opos
			return false
		}
		pos++
	}
	count = 0
	pos = 0

done:
	rc.low, rc.cacheSize, rc.rang, rc.cache = low, cacheSize, rang, cache
	rc.outTotal, rc.pos, rc.count = outTotal, pos, count
	*outPos = opos
	return full
}

func (rc *rangeEncoder) encodeDummy(outLimit uint64) bool {
	low := rc.low
	cacheSize := rc.cacheSize
	rang := rc.rang
	cache := rc.cache
	outPos := rc.outTotal
	pos := rc.pos

	for {
		if rang < rcTopValue {
			if rcShiftLowDummy(&low, &cacheSize, &cache, &outPos, outLimit) {
				return true
			}
			rang <<= rcShiftBits
		}
		if pos == rc.count {
			break
		}

		switch rc.symbols[pos] {
		case rcBit0:
			prob := *rc.probs[pos]
			rang = (rang >> rcBitModelTotalBits) * uint32(prob)
		case rcBit1:
			prob := *rc.probs[pos]
			bound := uint32(prob) * (rang >> rcBitModelTotalBits)
			low += uint64(bound)
			rang -= bound
		case rcDirect0:
			rang >>= 1
		case rcDirect1:
			rang >>= 1
			low += uint64(rang)
		}
		pos++
	}
	for pos = 0; pos < 5; pos++ {
		if rcShiftLowDummy(&low, &cacheSize, &cache, &outPos, outLimit) {
			return true
		}
	}
	return false
}

func (rc *rangeEncoder) pending() uint64 { return rc.cacheSize + 5 - 1 }

var rcPrices = [...]uint8{
	128, 103, 91, 84, 78, 73, 69, 66,
	63, 61, 58, 56, 54, 52, 51, 49,
	48, 46, 45, 44, 43, 42, 41, 40,
	39, 38, 37, 36, 35, 34, 34, 33,
	32, 31, 31, 30, 29, 29, 28, 28,
	27, 26, 26, 25, 25, 24, 24, 23,
	23, 22, 22, 22, 21, 21, 20, 20,
	19, 19, 19, 18, 18, 17, 17, 17,
	16, 16, 16, 15, 15, 15, 14, 14,
	14, 13, 13, 13, 12, 12, 12, 11,
	11, 11, 11, 10, 10, 10, 10, 9,
	9, 9, 9, 8, 8, 8, 8, 7,
	7, 7, 7, 6, 6, 6, 6, 5,
	5, 5, 5, 5, 4, 4, 4, 4,
	3, 3, 3, 3, 3, 2, 2, 2,
	2, 2, 2, 1, 1, 1, 1, 1,
}

const rcMoveReducingBits = 4
const rcInfinityPrice = uint32(1) << 30

func rcBitPrice(prob uint16, bit uint32) uint32 {
	return uint32(rcPrices[(uint32(prob)^((0-bit)&(rcBitModelTotal-1)))>>rcMoveReducingBits])
}
func rcBit0Price(prob uint16) uint32 {
	return uint32(rcPrices[uint32(prob)>>rcMoveReducingBits])
}
func rcBit1Price(prob uint16) uint32 {
	return uint32(rcPrices[(uint32(prob)^(rcBitModelTotal-1))>>rcMoveReducingBits])
}

func rcBittreePrice(probs []uint16, base int, bitLevels uint32, symbol uint32) uint32 {
	price := uint32(0)
	symbol += uint32(1) << bitLevels
	for {
		bit := symbol & 1
		symbol >>= 1
		price += rcBitPrice(probs[base+int(symbol)], bit)
		if symbol == 1 {
			return price
		}
	}
}

func rcBittreeReversePrice(probs []uint16, base int, bitLevels uint32, symbol uint32) uint32 {
	price := uint32(0)
	modelIndex := uint32(1)
	for {
		bit := symbol & 1
		symbol >>= 1
		price += rcBitPrice(probs[base+int(modelIndex)], bit)
		modelIndex = (modelIndex << 1) + bit
		bitLevels--
		if bitLevels == 0 {
			return price
		}
	}
}

func rcDirectPrice(bits uint32) uint32 { return bits << 4 }

func getDistSlot(dist uint32) uint32 {
	if dist <= 4 {
		return dist
	}
	i := uint32(bits.Len32(dist) - 1)
	return i + i + ((dist >> (i - 1)) & 1)
}

func getDistSlot2(dist uint32) uint32 { return getDistSlot(dist) }
