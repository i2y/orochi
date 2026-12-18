// Translation of the bounded-integer functions in
// numpy/random/src/distributions/distributions.c and the scalar range
// arithmetic of numpy/random/_bounded_integers.pyx.in in NumPy 2.5.5.
//
// Copyright (c) 2005-2025, NumPy Developers.
// All rights reserved. Distributed under the 3-clause BSD license in
// LICENSE.txt and the licenses in LICENSE.md.

package random

import "math/bits"

// Interval translates random_interval. It returns a random integer in the
// closed interval [0, max].
func Interval(bitgenState BitGen, max uint64) uint64 {
	if max == 0 {
		return 0
	}

	mask := max

	// Smallest bit mask >= max.
	mask |= mask >> 1
	mask |= mask >> 2
	mask |= mask >> 4
	mask |= mask >> 8
	mask |= mask >> 16
	mask |= mask >> 32

	// Search a random value in [0..mask] <= max.
	if max <= 0xffffffff {
		for {
			value := uint64(nextUint32(bitgenState) & uint32(mask))
			if value <= max {
				return value
			}
		}
	}
	for {
		value := nextUint64(bitgenState) & mask
		if value <= max {
			return value
		}
	}
}

func genMask(max uint64) uint64 {
	mask := max
	mask |= mask >> 1
	mask |= mask >> 2
	mask |= mask >> 4
	mask |= mask >> 8
	mask |= mask >> 16
	mask |= mask >> 32
	return mask
}

// Generate 16 bit random numbers using a 32 bit buffer.
func bufferedUint16(bitgenState BitGen, bcnt *int, buf *uint32) uint16 {
	if *bcnt == 0 {
		*buf = nextUint32(bitgenState)
		*bcnt = 1
	} else {
		*buf >>= 16
		*bcnt--
	}
	return uint16(*buf)
}

// Generate 8 bit random numbers using a 32 bit buffer.
func bufferedUint8(bitgenState BitGen, bcnt *int, buf *uint32) uint8 {
	if *bcnt == 0 {
		*buf = nextUint32(bitgenState)
		*bcnt = 3
	} else {
		*buf >>= 8
		*bcnt--
	}
	return uint8(*buf)
}

func boundedMaskedUint64(bitgenState BitGen, rng, mask uint64) uint64 {
	for {
		val := nextUint64(bitgenState) & mask
		if val <= rng {
			return val
		}
	}
}

func bufferedBoundedMaskedUint32(bitgenState BitGen, rng, mask uint32, bcnt *int, buf *uint32) uint32 {
	// The buffer and count are not used here but are retained so this
	// function mirrors the uint8 and uint16 functions.
	_, _ = bcnt, buf
	for {
		val := nextUint32(bitgenState) & mask
		if val <= rng {
			return val
		}
	}
}

func bufferedBoundedMaskedUint16(bitgenState BitGen, rng, mask uint16, bcnt *int, buf *uint32) uint16 {
	for {
		val := bufferedUint16(bitgenState, bcnt, buf) & mask
		if val <= rng {
			return val
		}
	}
}

func bufferedBoundedMaskedUint8(bitgenState BitGen, rng, mask uint8, bcnt *int, buf *uint32) uint8 {
	for {
		val := bufferedUint8(bitgenState, bcnt, buf) & mask
		if val <= rng {
			return val
		}
	}
}

func bufferedBoundedBool(bitgenState BitGen, off, rng, mask bool, bcnt *int, buf *uint32) bool {
	_ = mask
	if !rng {
		return off
	}
	if *bcnt == 0 {
		*buf = nextUint32(bitgenState)
		*bcnt = 31
	} else {
		*buf >>= 1
		*bcnt--
	}
	return (*buf & 0x00000001) != 0
}

func boundedLemireUint64(bitgenState BitGen, rng uint64) uint64 {
	// Uses Lemire's algorithm - https://arxiv.org/abs/1805.10941.
	//
	// Precondition: rng is not 0xFFFFFFFFFFFFFFFF, matching the assert in C.
	rngExcl := rng + 1

	// Generate a scaled random number.
	hi, leftover := bits.Mul64(nextUint64(bitgenState), rngExcl)

	// Rejection sampling to remove any bias.
	if leftover < rngExcl {
		// rngExcl is a simple upper bound for threshold.
		threshold := (^uint64(0) - rng) % rngExcl
		for leftover < threshold {
			hi, leftover = bits.Mul64(nextUint64(bitgenState), rngExcl)
		}
	}
	return hi
}

func bufferedBoundedLemireUint32(bitgenState BitGen, rng uint32, bcnt *int, buf *uint32) uint32 {
	// Uses Lemire's algorithm - https://arxiv.org/abs/1805.10941.
	// The buffer and count are unused, as in C.
	_, _ = bcnt, buf

	// Precondition: rng is not 0xFFFFFFFF, matching the assert in C.
	rngExcl := rng + 1

	// Generate a scaled random number.
	m := uint64(nextUint32(bitgenState)) * uint64(rngExcl)

	// Rejection sampling to remove any bias.
	leftover := uint32(m)
	if leftover < rngExcl {
		// rngExcl is a simple upper bound for threshold.
		threshold := (^uint32(0) - rng) % rngExcl
		for leftover < threshold {
			m = uint64(nextUint32(bitgenState)) * uint64(rngExcl)
			leftover = uint32(m)
		}
	}
	return uint32(m >> 32)
}

func bufferedBoundedLemireUint16(bitgenState BitGen, rng uint16, bcnt *int, buf *uint32) uint16 {
	// Uses Lemire's algorithm - https://arxiv.org/abs/1805.10941.
	// Precondition: rng is not 0xFFFF, matching the assert in C.
	rngExcl := rng + 1

	// Generate a scaled random number.
	m := uint32(bufferedUint16(bitgenState, bcnt, buf)) * uint32(rngExcl)

	// Rejection sampling to remove any bias.
	leftover := uint16(m)
	if leftover < rngExcl {
		// rngExcl is a simple upper bound for threshold.
		threshold := (^uint16(0) - rng) % rngExcl
		for leftover < threshold {
			m = uint32(bufferedUint16(bitgenState, bcnt, buf)) * uint32(rngExcl)
			leftover = uint16(m)
		}
	}
	return uint16(m >> 16)
}

func bufferedBoundedLemireUint8(bitgenState BitGen, rng uint8, bcnt *int, buf *uint32) uint8 {
	// Uses Lemire's algorithm - https://arxiv.org/abs/1805.10941.
	// Precondition: rng is not 0xFF, matching the assert in C.
	rngExcl := rng + 1

	// Generate a scaled random number.
	m := uint16(bufferedUint8(bitgenState, bcnt, buf)) * uint16(rngExcl)

	// Rejection sampling to remove any bias.
	leftover := uint8(m)
	if leftover < rngExcl {
		// rngExcl is a simple upper bound for threshold.
		threshold := (^uint8(0) - rng) % rngExcl
		for leftover < threshold {
			m = uint16(bufferedUint8(bitgenState, bcnt, buf)) * uint16(rngExcl)
			leftover = uint8(m)
		}
	}
	return uint8(m >> 8)
}

// BoundedUint64 translates random_bounded_uint64. It returns a random value
// in the closed interval [off, off+rng], with unsigned wraparound as in C.
func BoundedUint64(bitgenState BitGen, off, rng, mask uint64, useMasked bool) uint64 {
	if rng == 0 {
		return off
	} else if rng <= 0xffffffff {
		// Call 32-bit generator if range in 32-bit.
		if rng == 0xffffffff {
			// The 32-bit Lemire method does not handle rng=0xFFFFFFFF.
			return off + uint64(nextUint32(bitgenState))
		}
		if useMasked {
			return off + uint64(bufferedBoundedMaskedUint32(bitgenState, uint32(rng), uint32(mask), nil, nil))
		}
		return off + uint64(bufferedBoundedLemireUint32(bitgenState, uint32(rng), nil, nil))
	} else if rng == 0xffffffffffffffff {
		// Lemire64 doesn't support inclusive rng = 0xFFFFFFFFFFFFFFFF.
		return off + nextUint64(bitgenState)
	}
	if useMasked {
		return off + boundedMaskedUint64(bitgenState, rng, mask)
	}
	return off + boundedLemireUint64(bitgenState, rng)
}

// BufferedBoundedUint32 translates random_buffered_bounded_uint32.
func BufferedBoundedUint32(bitgenState BitGen, off, rng, mask uint32, useMasked bool, bcnt *int, buf *uint32) uint32 {
	if rng == 0 {
		return off
	} else if rng == 0xffffffff {
		// Lemire32 doesn't support inclusive rng = 0xFFFFFFFF.
		return off + nextUint32(bitgenState)
	}
	if useMasked {
		return off + bufferedBoundedMaskedUint32(bitgenState, rng, mask, bcnt, buf)
	}
	return off + bufferedBoundedLemireUint32(bitgenState, rng, bcnt, buf)
}

// BufferedBoundedUint16 translates random_buffered_bounded_uint16.
func BufferedBoundedUint16(bitgenState BitGen, off, rng, mask uint16, useMasked bool, bcnt *int, buf *uint32) uint16 {
	if rng == 0 {
		return off
	} else if rng == 0xffff {
		// Lemire16 doesn't support inclusive rng = 0xFFFF.
		return off + bufferedUint16(bitgenState, bcnt, buf)
	}
	if useMasked {
		return off + bufferedBoundedMaskedUint16(bitgenState, rng, mask, bcnt, buf)
	}
	return off + bufferedBoundedLemireUint16(bitgenState, rng, bcnt, buf)
}

// BufferedBoundedUint8 translates random_buffered_bounded_uint8.
func BufferedBoundedUint8(bitgenState BitGen, off, rng, mask uint8, useMasked bool, bcnt *int, buf *uint32) uint8 {
	if rng == 0 {
		return off
	} else if rng == 0xff {
		// Lemire8 doesn't support inclusive rng = 0xFF.
		return off + bufferedUint8(bitgenState, bcnt, buf)
	}
	if useMasked {
		return off + bufferedBoundedMaskedUint8(bitgenState, rng, mask, bcnt, buf)
	}
	return off + bufferedBoundedLemireUint8(bitgenState, rng, bcnt, buf)
}

// BufferedBoundedBool translates random_buffered_bounded_bool.
func BufferedBoundedBool(bitgenState BitGen, off, rng, mask bool, useMasked bool, bcnt *int, buf *uint32) bool {
	_ = useMasked
	return bufferedBoundedBool(bitgenState, off, rng, mask, bcnt, buf)
}

// BoundedUint64Fill translates random_bounded_uint64_fill.
func BoundedUint64Fill(bitgenState BitGen, off, rng uint64, useMasked bool, out []uint64) {
	if rng == 0 {
		for i := range out {
			out[i] = off
		}
	} else if rng <= 0xffffffff {
		// Call 32-bit generator if range in 32-bit.
		if rng == 0xffffffff {
			for i := range out {
				out[i] = off + uint64(nextUint32(bitgenState))
			}
		} else {
			buf := uint32(0)
			bcnt := 0

			if useMasked {
				// Smallest bit mask >= max.
				mask := genMask(rng)
				for i := range out {
					out[i] = off + uint64(bufferedBoundedMaskedUint32(bitgenState, uint32(rng), uint32(mask), &bcnt, &buf))
				}
			} else {
				for i := range out {
					out[i] = off + uint64(bufferedBoundedLemireUint32(bitgenState, uint32(rng), &bcnt, &buf))
				}
			}
		}
	} else if rng == 0xffffffffffffffff {
		// Lemire64 doesn't support rng = 0xFFFFFFFFFFFFFFFF.
		for i := range out {
			out[i] = off + nextUint64(bitgenState)
		}
	} else {
		if useMasked {
			// Smallest bit mask >= max.
			mask := genMask(rng)
			for i := range out {
				out[i] = off + boundedMaskedUint64(bitgenState, rng, mask)
			}
		} else {
			for i := range out {
				out[i] = off + boundedLemireUint64(bitgenState, rng)
			}
		}
	}
}

// BoundedUint32Fill translates random_bounded_uint32_fill.
func BoundedUint32Fill(bitgenState BitGen, off, rng uint32, useMasked bool, out []uint32) {
	buf := uint32(0)
	bcnt := 0

	if rng == 0 {
		for i := range out {
			out[i] = off
		}
	} else if rng == 0xffffffff {
		// Lemire32 doesn't support rng = 0xFFFFFFFF.
		for i := range out {
			out[i] = off + nextUint32(bitgenState)
		}
	} else {
		if useMasked {
			// Smallest bit mask >= max.
			mask := uint32(genMask(uint64(rng)))
			for i := range out {
				out[i] = off + bufferedBoundedMaskedUint32(bitgenState, rng, mask, &bcnt, &buf)
			}
		} else {
			for i := range out {
				out[i] = off + bufferedBoundedLemireUint32(bitgenState, rng, &bcnt, &buf)
			}
		}
	}
}

// BoundedUint16Fill translates random_bounded_uint16_fill.
func BoundedUint16Fill(bitgenState BitGen, off, rng uint16, useMasked bool, out []uint16) {
	buf := uint32(0)
	bcnt := 0

	if rng == 0 {
		for i := range out {
			out[i] = off
		}
	} else if rng == 0xffff {
		// Lemire16 doesn't support rng = 0xFFFF.
		for i := range out {
			out[i] = off + bufferedUint16(bitgenState, &bcnt, &buf)
		}
	} else {
		if useMasked {
			// Smallest bit mask >= max.
			mask := uint16(genMask(uint64(rng)))
			for i := range out {
				out[i] = off + bufferedBoundedMaskedUint16(bitgenState, rng, mask, &bcnt, &buf)
			}
		} else {
			for i := range out {
				out[i] = off + bufferedBoundedLemireUint16(bitgenState, rng, &bcnt, &buf)
			}
		}
	}
}

// BoundedUint8Fill translates random_bounded_uint8_fill.
func BoundedUint8Fill(bitgenState BitGen, off, rng uint8, useMasked bool, out []uint8) {
	buf := uint32(0)
	bcnt := 0

	if rng == 0 {
		for i := range out {
			out[i] = off
		}
	} else if rng == 0xff {
		// Lemire8 doesn't support rng = 0xFF.
		for i := range out {
			out[i] = off + bufferedUint8(bitgenState, &bcnt, &buf)
		}
	} else {
		if useMasked {
			// Smallest bit mask >= max.
			mask := uint8(genMask(uint64(rng)))
			for i := range out {
				out[i] = off + bufferedBoundedMaskedUint8(bitgenState, rng, mask, &bcnt, &buf)
			}
		} else {
			for i := range out {
				out[i] = off + bufferedBoundedLemireUint8(bitgenState, rng, &bcnt, &buf)
			}
		}
	}
}

// BoundedBoolFill translates random_bounded_bool_fill.
func BoundedBoolFill(bitgenState BitGen, off, rng bool, useMasked bool, out []bool) {
	_ = useMasked
	mask := false
	buf := uint32(0)
	bcnt := 0

	for i := range out {
		out[i] = bufferedBoundedBool(bitgenState, off, rng, mask, &bcnt, &buf)
	}
}

// Multinomial translates random_multinomial. pix must have length d and mnix
// must have length at least d; the C function trusts its caller for these
// preconditions.
func Multinomial(bitgenState BitGen, n int64, mnix []int64, pix []float64, d int, binomial *BinomialState) {
	remainingP := 1.0
	dn := n
	for j := 0; j < d-1; j++ {
		mnix[j] = Binomial(bitgenState, pix[j]/remainingP, dn, binomial)
		dn = dn - mnix[j]
		if dn <= 0 {
			break
		}
		remainingP -= pix[j]
	}
	if dn > 0 {
		mnix[d-1] = dn
	}
}
