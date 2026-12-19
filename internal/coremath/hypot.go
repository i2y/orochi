// Translation of src/binary64/hypot/hypot.c of CORE-MATH (doc.go).
//
// Correctly-rounded Euclidean distance function (hypot) for binary64 values.
//
// Copyright (c) 2022-2026 Alexei Sibidanov <sibid@uvic.ca>.
//
// This file is part of the CORE-MATH project
// (https://core-math.gitlabpages.inria.fr/), distributed under the MIT license
// in LICENSE.

package coremath

import (
	"math"
	"math/bits"
)

// The C saves the flags (get_flags) and, when the result is exact, restores
// them (set_flags) to clear the inexact flag that the computation has raised.
// inexact is not checked (doc.go), and the computation raises no other flag,
// so the flags are neither saved nor restored.

func hypot_fasttwosum(x, y float64) (s, e float64) {
	s = x + y
	z := s - x
	e = y - z
	return s, e
}

func hypot_b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// hypot_as_hypot_denorm deals with the case where both x and y are subnormal.
// a is the encoding of x, and b is the encoding of y.
// We assume x >= y > 0 thus 2^52 > a >= b > 0.
func hypot_as_hypot_denorm(a, b uint64) float64 {
	af, bf := float64(int64(a)), float64(int64(b))
	underflow := false
	// af and bf are x and y multiplied by 2^1074, thus integers
	a <<= 1
	b <<= 1
	rm := uint64(math.Sqrt(float64(af*af) + float64(bf*bf)))
	tm := int64(rm << 1)
	D := int64(a*a + b*b - uint64(tm)*uint64(tm))
	// D = a^2+b^2 - tm^2
	for D > 2*tm { // tm too small
		D -= 2*tm + 1 // (tm+1)^2 = tm^2 + 2*tm + 1
		tm++
	}
	for D < 0 { // tm too large
		D += 2*tm - 1 // (tm-1)^2 = tm^2 - 2*tm + 1
		tm--
	}
	// tm = floor(sqrt(a^2+b^2)) and 0 <= D = a^2+b^2 - tm^2 < 2*tm+1
	// if D=0 and tm is even, the result is exact
	// if D=0 and tm is odd, the result is a midpoint
	rb := tm & 1   // round bit for rm
	rb2 := D >= tm // round bit for tm
	sb := D != 0   // sticky bit for rm
	/* We cannot have rb=1 and sb=0 (midpoint case) in the subnormal range.
	   Indeed, this would mean x=a*2^-1074, y=b*2^-1074, z=(k+1/2)*2^-1074
	   with a, b, k integers and x^2+y^2=z^2. This would imply
	   a^2+b^2 = (k+1/2)^2 which is impossible: the left-hand side is an
	   integer, while the right-hand side is 1/4 mod 1.
	   Thus the only possible cases are:
	   rb=0, sb=0: exact case
	   rb=0, sb=1
	   rb=1, sb=1
	*/
	rm = uint64(tm >> 1) // truncate the low bit
	underflow = rm < 0x10000000000000
	if sb { // non-exact case
		op := volatile64(1.0) + 0x1p-54
		om := volatile64(1.0) - 0x1p-54
		if op == om { // rounding to nearest
			rm += uint64(rb)
			// we have no underflow when rm is now 2^52 and rb2 != 0
			if rm>>52 != 0 && rb2 {
				underflow = false
			}
		} else if op > 1.0 { // rounding upwards
			rm++
			// we have no underflow when rm is now 2^52 and tm was odd
			if rm>>52 != 0 && tm&1 != 0 {
				underflow = false
			}
		}
		if underflow { // trigger underflow exception _after_ rounding for inexact results
			raiseUnderflow()
		}
	}
	// else the result is exact, and we have no underflow
	return math.Float64frombits(rm)
}

// hypot_as_hypot_hard: here the square root is refined by Newton iterations:
// x^2+y^2 is exact and fits in a 128-bit integer, so the approximation is
// squared (which also fits in a 128-bit integer), compared and adjusted if
// necessary using the exact value of x^2+y^2.
func hypot_as_hypot_hard(x, y float64) float64 {
	op := volatile64(1.0) + 0x1p-54
	om := volatile64(1.0) - 0x1p-54
	xi, yi := math.Float64bits(x), math.Float64bits(y)
	bm := (xi & (^uint64(0) >> 12)) | uint64(1)<<52
	lm := (yi & (^uint64(0) >> 12)) | uint64(1)<<52
	be := int(xi >> 52)
	le := int(yi >> 52)
	ri := math.Float64bits(math.Sqrt(float64(x*x) + float64(y*y)))
	const bs = 2
	rm := ri & (^uint64(0) >> 12)
	re := int(ri>>52) - 0x3ff
	rm |= uint64(1) << 52
	for i := 0; i < 3; i++ {
		if rm == uint64(1)<<52 {
			rm = ^uint64(0) >> 11
			re--
		} else {
			rm--
		}
	}
	bm <<= bs
	m2 := bm * bm
	de := be - le
	ls := bs - de
	if ls >= 0 {
		lm <<= ls
		m2 += lm * lm
	} else {
		lm2hi, lm2lo := bits.Mul64(lm, lm) // lm2 = (u128)lm*lm
		ls *= 2
		// m2 += lm2 >> -ls, since ls < 0 the shift by -ls is legitimate, and 0 < -ls < 64
		m2 += lm2lo>>(-ls) | lm2hi<<(64+ls)
		// m2 |= !!(lm2 << (128 + ls)): the bits of lm2 shifted out by the first shift
		if lm2lo<<(64+ls) != 0 {
			m2 |= 1
		}
	}
	k := bs + re
	var D int64
	for {
		rm += 1 + uint64(hypot_b2i(rm >= uint64(1)<<53))
		tm := rm << k
		rm2 := tm * tm
		D = int64(m2 - rm2)
		if !(D > 0) {
			break
		}
	}
	if D != 0 {
		if op == om {
			tm := (rm << k) - uint64(1)<<(k-hypot_b2i(rm <= uint64(1)<<53))
			D = int64(m2 - tm*tm)
			if D != 0 {
				rm += uint64(D >> 63)
			} else {
				rm -= rm & (uint64(1) << (1 - hypot_b2i(rm <= uint64(1)<<53)))
			}
		} else {
			rm -= uint64(hypot_b2i(op == 1) << hypot_b2i(rm > uint64(1)<<53))
		}
	}
	if rm >= uint64(1)<<53 {
		rm >>= 1
		re++
	}

	e := int64(be - 1 + re)
	return math.Float64frombits(uint64(e<<52) + rm)
}

// hypot_as_hypot_overflow is the case hypot(x,y) >= 2^1024.
func hypot_as_hypot_overflow() float64 {
	z := volatile64(0x1.fffffffffffffp1023)
	f := z + z
	return f
}

// Hypot is cr_hypot: sqrt(x^2 + y^2), correctly rounded.
func Hypot(x, y float64) float64 {
	xi, yi := math.Float64bits(x), math.Float64bits(y)
	const emsk = uint64(0x7ff) << 52
	ex, ey := xi&emsk, yi&emsk
	/* emsk corresponds to the upper bits of NaN and Inf (apart the sign bit) */
	x, y = math.Abs(x), math.Abs(y)
	if ex == emsk || ey == emsk {
		/* Either x or y is NaN or Inf */
		wx, wy, wm := xi<<1, yi<<1, emsk<<1
		ninf := (wx == wm) != (wy == wm)
		nqnn := (wx>>52 == 0xfff) != (wy>>52 == 0xfff)
		/* ninf is 1 when only one of x and y is +/-Inf
		   nqnn is 1 when only one of x and y is qNaN
		   IEEE 754 says that hypot(+/-Inf,qNaN)=hypot(qNaN,+/-Inf)=+Inf. */
		if ninf && nqnn {
			if wx == wm {
				return float64(x * x)
			}
			return float64(y * y)
		}
		return x + y /* inf, nan */
	}
	// now both x and y are finite (neither NaN nor Inf)
	u, v := y, x
	if x > y {
		u, v = x, y
	}
	xd, yd := math.Float64bits(u), math.Float64bits(v)
	ey = yd
	if ey>>52 == 0 { // y is subnormal
		if ey == 0 {
			return math.Float64frombits(xd)
		}
		ex = xd
		if ex>>52 == 0 { // x is subnormal too
			/* we can't have x=0 here since then y=0 because 0<=y<=x,
			   and the case y=0 was tested above */
			return hypot_as_hypot_denorm(ex, ey)
		}
		nz := bits.LeadingZeros64(ey)
		ey <<= nz - 11
		ey &= ^uint64(0) >> 12
		ey -= uint64(nz-12) << 52
		yd = ey
	}
	de := xd - yd
	if de > uint64(27)<<52 {
		r := math.FMA(0x1p-27, v, u)
		return r
	}
	off := int64(uint64(0x3ff)<<52) - int64(xd&emsk)
	xd += uint64(off)
	yd += uint64(off)
	x = math.Float64frombits(xd)
	y = math.Float64frombits(yd)
	x2 := float64(x * x)
	dx2 := math.FMA(x, x, -x2)
	y2 := float64(y * y)
	dy2 := math.FMA(y, y, -y2)
	r2 := x2 + y2
	ir2 := 0.5 / r2
	dr2 := ((x2 - r2) + y2) + (dx2 + dy2)
	th := math.Sqrt(r2)
	rsqrt := float64(th * ir2)
	dz := dr2 - math.FMA(th, th, -r2)
	tl := float64(rsqrt * dz)
	th, tl = hypot_fasttwosum(th, tl)
	thd := math.Float64bits(th)
	tld := math.Float64bits(math.Abs(tl))
	ex = thd
	ey = tld
	ex &= uint64(0x7ff) << 52
	aidr := ey + uint64(0x3fe)<<52 - ex
	mid := (aidr - 0x3c90000000000000 + 16) >> 5
	midm := (aidr - 0x3c80000000000000 + 16) >> 5
	if mid == 0 || midm == 0 || aidr < 0x39b0000000000000 || aidr > 0x3c9fffffffffff80 {
		thd = math.Float64bits(hypot_as_hypot_hard(x, y))
	}
	thd -= uint64(off)
	if thd >= uint64(0x7ff)<<52 {
		return hypot_as_hypot_overflow()
	}
	return math.Float64frombits(thd)
}
