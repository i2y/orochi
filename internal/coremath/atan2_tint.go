// Translation of src/binary64/atan2/tint.h of CORE-MATH (doc.go).
//
// Fast 192-bit arithmetic routines.
//
// Copyright (c) 2023-2024 Paul Zimmermann and Alexei Sibidanov
//
// This file is part of the CORE-MATH project
// (https://core-math.gitlabpages.inria.fr/), distributed under the MIT license
// in LICENSE.
//
// The C's u128 (unsigned __int128, or _BitInt(128)) is a pair of uint64s, h:m
// for the C's _h (m is its low half, as the C's union lays it out on a
// little-endian processor), and the operations on it are those of math/bits.
// The C's print_tint, which is for debugging, is not translated.

package coremath

import (
	"math"
	"math/bits"
	"strconv"
)

// the following represent (-1)^sgn*(h/2^64+m/2^128+l/2^192)*2^ex
// we have either h=m=l=0 to represent +0 or -0
// or the most significant bit of h is 1
type atan2_tint_t struct {
	h, m, l uint64
	ex      int64
	sgn     uint64
}

// ZERO is a tint_t representation of 0
var atan2_ZERO = atan2_tint_t{h: 0, m: 0, l: 0, ex: -1076, sgn: 0}

// ONE is a tint_t representation of 1
var atan2_ONE = atan2_tint_t{
	h: 0x8000000000000000, m: 0, l: 0, ex: 1, sgn: 0}

// PI is a tint_t representation of pi, with error < 2^-196.96
var atan2_PI = atan2_tint_t{
	h: 0xc90fdaa22168c234, m: 0xc4c6628b80dc1cd1, l: 0x29024e088a67cc74,
	ex: 2, sgn: 0}

// PI2 is a tint_t representation of pi/2, with error < 2^-197.96
var atan2_PI2 = atan2_tint_t{
	h: 0xc90fdaa22168c234, m: 0xc4c6628b80dc1cd1, l: 0x29024e088a67cc74,
	ex: 1, sgn: 0}

// Copy a tint_t value
func atan2_cp_tint(r, a *atan2_tint_t) {
	*r = *a
}

func atan2_is_normalized(a *atan2_tint_t) int {
	if a.h == 0 && a.m == 0 && a.l == 0 {
		return 1
	}
	return int(a.h >> 63)
}

// Multiply two tint_t numbers, with error < 10 ulps or 2^-187.67 * |r|
// Overlap between r and a or b is allowed
func atan2_mul_tint(r, a, b *atan2_tint_t) {
	r.ex = a.ex + b.ex
	r.sgn = a.sgn ^ b.sgn

	// ah, am, al, bh, bm, bl are the C's u128 values of one limb, and rh,
	// rm1, rm2, rl1, rl2, rl3 are the products of two limbs: hi:lo.
	ah, am, al := a.h, a.m, a.l
	bh, bm, bl := b.h, b.m, b.l
	rhH, rhL := bits.Mul64(ah, bh)
	rm1H, rm1L := bits.Mul64(ah, bm)
	rm2H, rm2L := bits.Mul64(am, bh)
	rl1H, _ := bits.Mul64(ah, bl)
	rl2H, _ := bits.Mul64(am, bm)
	rl3H, _ := bits.Mul64(al, bh)
	var h, l, cm, c uint64
	r.h = rhH
	r.m = rhL // cast to low 64 bits
	// accumulate rm1
	r.l = rm1L // cast to low 64 bits
	h = rm1H
	r.m, c = bits.Add64(r.m, h, 0)
	r.h += c // no overflow possible
	// accumulate rm2
	l = rm2L // cast to low 64 bits
	h = rm2H
	r.l, cm = bits.Add64(r.l, l, 0) // carry at r->m
	r.m, c = bits.Add64(r.m, h, 0)
	r.h += c // no overflow possible
	// accumulate rl1+rl2+rl3
	rlLo, c1 := bits.Add64(rl1H, rl2H, 0)
	rlLo, c2 := bits.Add64(rlLo, rl3H, 0)
	l = rlLo      // cast to low 64 bits
	cm += c1 + c2 // rl1 >> 64
	r.l, c = bits.Add64(r.l, l, 0)
	cm += c // carry at r->m
	// accumulate cm
	r.m, c = bits.Add64(r.m, cm, 0)
	r.h += c

	/* Note: if one of the operands was zero, then r->h = r->m = r->l = 0,
	   and the normalization keeps r=0. */
	if r.h>>63 == 0 { // normalize
		r.h = (r.h << 1) | (r.m >> 63)
		r.m = (r.m << 1) | (r.l >> 63)
		r.l = r.l << 1
		r.ex--
	}

	/* We ignored the following terms, denoting B=2^64, related to r->l:
	   am*bl + al*bm <= 2*(B-1)^2/B^2 = 2 - 4/B + 2/B^2
	   al*bl <= (B-1)^2/B^3 = 1/B - 2/B^2 + 1/B^3
	   And we truncated rl1+rl2+rl3:
	   low(rl1) + low(rl2) + low(rl3) <= 3*(B-1)/B = 3-3/B
	   This sums up to: 5 - 6/B + 1/B^3 < 5
	   thus the rounding error is bounded by 5 ulps,
	   and after normalization by 10 ulps. */
}

// Return non-zero if a = 0
func atan2_tint_zero_p(a *atan2_tint_t) int {
	if a.h == 0 {
		return 1
	}
	return 0
}

func atan2_cmp(a, b int64) int {
	return atan2_b2i(a > b) - atan2_b2i(a < b)
}

func atan2_cmpu64(a, b uint64) int {
	return atan2_b2i(a > b) - atan2_b2i(a < b)
}

// atan2_cmpu128 compares the u128 values ah:am and bh:bm.
func atan2_cmpu128(ah, am, bh, bm uint64) int {
	if c := atan2_cmpu64(ah, bh); c != 0 {
		return c
	}
	return atan2_cmpu64(am, bm)
}

// atan2_b2i is the C's conversion of a comparison to int.
func atan2_b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Compare the absolute values of a and b
// Return -1 if |a| < |b|
// Return  0 if |a| = |b|
// Return +1 if |a| > |b|
func atan2_cmp_tint_abs(a, b *atan2_tint_t) int {
	if atan2_tint_zero_p(a) != 0 {
		if atan2_tint_zero_p(b) != 0 {
			return 0
		}
		return -1
	}
	if atan2_tint_zero_p(b) != 0 {
		return +1
	}
	c := atan2_cmp(a.ex, b.ex)
	if c != 0 {
		return c
	}
	// now a->ex = b->ex
	c = atan2_cmpu128(a.h, a.m, b.h, b.m)
	if c != 0 {
		return c
	}
	return atan2_cmpu64(a.l, b.l)
}

// shift right by k bits (only deal with the significand)
func atan2_rshift(a, b *atan2_tint_t, k int) {
	// the C's b->_h is bh:bm, and the C reads it again after writing a->_h
	// when a = b, which add_tint and the others never ask
	bh, bm, bl := b.h, b.m, b.l
	if k == 0 {
		a.h, a.m = bh, bm
		a.l = bl
	} else if k < 64 {
		a.h, a.m = bh>>k, (bm>>k)|(bh<<(64-k))
		a.l = (bm << (64 - k)) | (bl >> k)
	} else if k == 64 {
		a.h, a.m = 0, bh
		a.l = bm
	} else if k < 128 {
		a.h, a.m = 0, bh>>(k-64)
		a.l = (bm >> (k - 64)) | (bh << (128 - k))
	} else if k < 192 {
		a.h, a.m = 0, 0
		a.l = bh >> (k - 128)
	} else {
		a.h, a.m, a.l = 0, 0, 0
	}
}

// shift left by k bits (only deal with the significand)
func atan2_lshift(a, b *atan2_tint_t, k int) {
	bh, bm, bl := b.h, b.m, b.l
	if k == 0 {
		a.h, a.m = bh, bm
		a.l = bl
	} else if k < 64 {
		a.h, a.m = (bh<<k)|(bm>>(64-k)), (bm<<k)|(bl>>(64-k))
		a.l = bl << k
	} else if k == 64 {
		a.h, a.m = bm, bl
		a.l = 0
	} else if k < 128 {
		a.h, a.m = (bm<<(k-64))|(bl>>(128-k)), bl<<(k-64)
		a.l = 0
	} else if k < 192 {
		a.h, a.m = bl<<(k-128), 0
		a.l = 0
	} else {
		a.h, a.m, a.l = 0, 0, 0
	}
}

// Add two tint_t values, with error bounded by 2 ulps
func atan2_add_tint(r, a, b *atan2_tint_t) {
	switch atan2_cmp_tint_abs(a, b) {
	case 0: // |a| = |b|, return 0 or 2*a (exact)
		if a.sgn^b.sgn != 0 {
			atan2_cp_tint(r, &atan2_ZERO)
			return
		}
		atan2_cp_tint(r, a)
		r.ex++
		return

	case -1: // |a| < |b|
		// swap operands
		a, b = b, a
		// fall through the case |a| > |b|
	}

	// From now on, |a| > |b| thus a->ex >= b->ex
	var t atan2_tint_t
	sh := uint64(a.ex - b.ex)
	atan2_rshift(&t, b, int(sh))

	if a.sgn^b.sgn != 0 { // opposite signs, it's a subtraction
		var borrow uint64
		t.l, borrow = bits.Sub64(a.l, t.l, 0)
		t.m, borrow = bits.Sub64(a.m, t.m, borrow)
		t.h, _ = bits.Sub64(a.h, t.h, borrow)
		var ex uint64
		if t.h != 0 {
			ex = uint64(bits.LeadingZeros64(t.h))
		} else if t.m != 0 {
			ex = 64 + uint64(bits.LeadingZeros64(t.m))
		} else {
			ex = 128 + uint64(bits.LeadingZeros64(t.l))
		}
		if ex <= 1 || sh == 0 {
			/* The maximal error of 1 ulp for the neglected low part of b is shifted
			   by ex bits, thus contributes to < 2 ulps. And for sh=0, there is no
			   neglected low part of b, thus the subtraction is exact. */
			atan2_lshift(r, &t, int(ex))
			r.ex = a.ex - int64(ex)
		} else { // ex >= 2 and sh >= 1
			/* Since we had a cancellation of ex bits with the neglected low part
			   of b, we'll have a cancellation of at least ex bits if we don't
			   neglect the low part of b, thus we can shift left a and b/2^sh by
			   ex bits, and subtract. This case (ex >= 2) can only occur when sh=1,
			   since for sh>=2 we have (up to the exponent) a >= 1 and b < 0.5,
			   thus a-b >= 0.5, and the exponent decrease ex is at most 1. */
			atan2_lshift(&t, b, int(ex-sh))
			atan2_lshift(r, a, int(ex))
			t.l, borrow = bits.Sub64(r.l, t.l, 0)
			t.m, borrow = bits.Sub64(r.m, t.m, borrow)
			t.h, _ = bits.Sub64(r.h, t.h, borrow)
			var ex1 uint64
			if t.h != 0 {
				ex1 = uint64(bits.LeadingZeros64(t.h))
			} else if t.m != 0 {
				ex1 = 64 + uint64(bits.LeadingZeros64(t.m))
			} else {
				ex1 = 128 + uint64(bits.LeadingZeros64(t.l))
			}
			atan2_lshift(r, &t, int(ex1))
			r.ex = a.ex - int64(ex+ex1)
			/* Since we shifted b left in this case, there is no neglected bit of b,
			   and the subtraction is exact. */
		}
	} else { // same signs, it's an addition
		// save values of ah, al in case r=a
		ah, am, al := a.h, a.m, a.l
		aex := a.ex
		var cl, cm, ch uint64
		r.l, cl = bits.Add64(al, t.l, 0)
		r.m, cm = bits.Add64(am, t.m, cl)
		r.h, ch = bits.Add64(ah, t.h, cm)
		// up to here, the maximal error is < ulp(r) [shifted part of b]
		if ch != 0 { // can be at most 1
			r.ex = aex + 1
			r.l = (r.m << 63) | (r.l >> 1)
			r.m = (r.h << 63) | (r.m >> 1)
			r.h = (ch << 63) | (r.h >> 1)
			/* the maximal error from the shifted part of b is now < 1/2 ulp(r),
			   and in addition the low bit of r->_l that disappeared might give
			   1/2 ulp(r), thus the total error is still < ulp(r) */
		} else {
			r.ex = aex
		}
		// in the addition case, the error is bounded by ulp(r)
	}
	r.sgn = a.sgn
}

// a <- x, assuming x is not NaN, Inf or 0
// This operation is exact
func atan2_tint_fromd(a *atan2_tint_t, x float64) {
	u := math.Float64bits(x)
	a.sgn = u >> 63
	ax := u & 0x7fffffffffffffff
	e := int64(ax >> 52)
	if e != 0 { // normal
		// 1 has e=0x3ff
		a.ex = e - 0x3fe
		a.h = (uint64(1) << 63) | (ax << 11)
	} else { // subnormal
		// 2^-1074 has ax=1
		e = int64(bits.LeadingZeros64(ax))
		a.ex = -0x3f2 - e
		a.h = ax << e
	}
	a.m, a.l = 0, 0
}

// copied from ../exp/exp.c
func atan2_as_ldexp(x float64, i int64) float64 {
	return math.Float64frombits(math.Float64bits(x) + uint64(i)<<52)
}

/*
deal with exceptional cases that would give

	"Unexpected worst-case found".
	Return zero if no exception is found, otherwise the correctly-rounded
	value.
*/
func atan2_exceptions(y, x float64) float64 {
	T := [...][2]float64{

		{0x1.8000000000003p-51, 0x1.0000000000003p+0},
		{0x1.7fffffffffffdp-51, 0x1.ffffffffffffap-1},
		{0x1.dffffffffffe2p-49, 0x1.3ffffffffffe2p-1},
		{0x1.4ffffffffffebp-48, 0x1.bffffffffffd6p-1},
		{0x1.e00000000000fp-50, 0x1.400000000000fp-1},
		{0x1.dffffffffffb5p-47, 0x1.fffffffffff88p-1},
		{0x1.b00000000001bp-49, 0x1.200000000001bp-1},
		{0x1.800000000000cp-50, 0x1.000000000000cp-1},
		{0x1.2000000000012p-48, 0x1.8000000000024p-1},
		{0x1.8000000000006p-51, 0x1.0000000000006p-1},
		{0x1.7fffffffffff4p-49, 0x1.fffffffffffe8p-1},
		{0x1.2000000000009p-49, 0x1.8000000000012p-1},
		{0x1.e00000000001ep-49, 0x1.400000000001ep-1},
		{0x1.1fffffffffff7p-49, 0x1.7ffffffffffeep-1},
		{0x1.affffffffffe5p-49, 0x1.1ffffffffffe5p-1},
		{0x1.7fffffffffffap-50, 0x1.ffffffffffff4p-1},
		{0x1.1ffffffffffeep-48, 0x1.7ffffffffffdcp-1},
		{0x1.7ffffffffffe8p-48, 0x1.fffffffffffdp-1},
		{0x1.1ffffffffffe5p-47, 0x1.fffffffffffb8p-1},
		{0x1.dfffffffffff1p-50, 0x1.3fffffffffff1p-1},
		{0x1.5000000000015p-48, 0x1.c00000000002ap-1},
		{0x1.200000000001bp-48, 0x1.0000000000024p-1},
		{0x1.8000000000018p-49, 0x1.0000000000018p-1},
		{0x1.e00000000004bp-48, 0x1.000000000003cp-1},
		{0x1.1ffffffffff94p-45, 0x1.ffffffffffeep-1},
		{0x1.7ffffffffffap-46, 0x1.fffffffffff4p-1},
		{0x1.dffffffffff88p-47, 0x1.3ffffffffff88p-1},
		{0x1.07fffffffffbep-46, 0x1.5ffffffffff7cp-1},
		{0x1.07fffffffffdfp-47, 0x1.5ffffffffffbep-1},
		{0x1.0800000000021p-47, 0x1.6000000000042p-1},
		{0x1.0800000000042p-46, 0x1.6000000000084p-1},
		{0x1.1ffffffffffb8p-46, 0x1.7ffffffffff7p-1},
		{0x1.1ffffffffffcap-46, 0x1.fffffffffff7p-1},
		{0x1.1ffffffffffdcp-47, 0x1.7ffffffffffb8p-1},
		{0x1.2000000000024p-47, 0x1.8000000000048p-1},
		{0x1.2000000000036p-47, 0x1.0000000000048p-1},
		{0x1.2000000000048p-46, 0x1.800000000009p-1},
		{0x1.200000000006cp-46, 0x1.000000000009p-1},
		{0x1.37fffffffffb2p-46, 0x1.9ffffffffff64p-1},
		{0x1.37fffffffffd9p-47, 0x1.9ffffffffffb2p-1},
		{0x1.3800000000027p-47, 0x1.a00000000004ep-1},
		{0x1.380000000004ep-46, 0x1.a00000000009cp-1},
		{0x1.4ffffffffffacp-46, 0x1.bffffffffff58p-1},
		{0x1.4ffffffffffd6p-47, 0x1.bffffffffffacp-1},
		{0x1.500000000002ap-47, 0x1.c000000000054p-1},
		{0x1.5000000000054p-46, 0x1.c0000000000a8p-1},
		{0x1.67fffffffff79p-46, 0x1.3ffffffffff4cp-1},
		{0x1.67fffffffffa6p-46, 0x1.dffffffffff4cp-1},
		{0x1.67fffffffffd3p-47, 0x1.dffffffffffa6p-1},
		{0x1.680000000002dp-47, 0x1.e00000000005ap-1},
		{0x1.680000000005ap-46, 0x1.e0000000000b4p-1},
		{0x1.6800000000087p-46, 0x1.40000000000b4p-1},
		{0x1.7ffffffffffdp-47, 0x1.fffffffffffap-1},
		{0x1.800000000003p-48, 0x1.000000000003p-1},
		{0x1.800000000006p-47, 0x1.000000000006p-1},
		{0x1.97fffffffffcdp-48, 0x1.0ffffffffffcdp-1},
		{0x1.9800000000033p-48, 0x1.1000000000033p-1},
		{0x1.affffffffff5ep-46, 0x1.7ffffffffff28p-1},
		{0x1.affffffffff94p-47, 0x1.1ffffffffff94p-1},
		{0x1.affffffffffafp-47, 0x1.7ffffffffff94p-1},
		{0x1.affffffffffcap-48, 0x1.1ffffffffffcap-1},
		{0x1.b000000000036p-48, 0x1.2000000000036p-1},
		{0x1.b000000000051p-47, 0x1.800000000006cp-1},
		{0x1.b00000000006cp-47, 0x1.200000000006cp-1},
		{0x1.b0000000000a2p-46, 0x1.80000000000d8p-1},
		{0x1.c7fffffffffc7p-48, 0x1.2ffffffffffc7p-1},
		{0x1.c800000000039p-48, 0x1.3000000000039p-1},
		{0x1.dffffffffff6ap-46, 0x1.fffffffffff1p-1},
		{0x1.dffffffffffc4p-48, 0x1.3ffffffffffc4p-1},
		{0x1.e00000000003cp-48, 0x1.400000000003cp-1},
		{0x1.e000000000078p-47, 0x1.4000000000078p-1},
		{0x1.e000000000096p-47, 0x1.0000000000078p-1},
		{0x1.f7fffffffff43p-46, 0x1.bffffffffff04p-1},
		{0x1.f7fffffffffc1p-48, 0x1.4ffffffffffc1p-1},
		{0x1.f80000000003fp-48, 0x1.500000000003fp-1},
		{0x1.f8000000000bdp-46, 0x1.c0000000000fcp-1},
	}
	/* When y is subnormal, we scale y,x by 2^64 to be in the normal range,
	   so that we can compare significands. */
	subnormal := atan2_b2i(math.Abs(y) < 0x1p-1022)
	scale := [...]float64{1.0, 0x1p+64}
	vy, vx := math.Float64bits(float64(y*scale[subnormal])), math.Float64bits(float64(x*scale[subnormal]))
	for i := range T {
		yi, xi := math.Float64bits(T[i][0]), math.Float64bits(T[i][1])
		dy, dx := vy-yi, vx-xi
		/* Exceptional cases only occur for x > 0, with y of any sign, in that
		   case atan2(y,x) is near zero. */
		if x > 0 && (dy<<12) == 0 && (dx<<12) == 0 && (dy<<1) == (dx<<1) {
			/* in all cases above, the correctly-rounded value is given by y/x,
			   whatever the rounding mode */
			return y / x
		}
	}
	return 0
}

const atan2_MASK53 = 0x1fffffffffffff

// convert a to a double with correct rouding
// If err=0, we are converting a double value.
// Otherwise, err is a bound in ulps on the maximal error on a->l
// y,x are the inputs of atan2 (in case we can't round correctly)
func atan2_tint_tod(a *atan2_tint_t, err uint64, y, x float64) float64 {
	if a.ex >= 1025 { // overflow: |a| >= 2^1024
		// the sums overflow at run time, and raise the flags
		if a.sgn != 0 {
			return -volatile64(0x1p1023) - 0x1p1023
		}
		return volatile64(0x1p1023) + 0x1p1023
	}
	if a.ex <= -1074 { // underflow: |a| < 2^-1074
		// the products are inexact and tiny at run time, and raise the flags
		if a.ex < -1074 { // |a| < 2^-1075
			if a.sgn != 0 {
				return float64(-volatile64(0x1p-1074) * 0.5)
			}
			return float64(volatile64(0x1p-1074) * 0.5)
		}
		// 2^-1075 <= |a| < 2^-1074
		mid := a.h == (uint64(1)<<63) && a.m == 0 && a.l == 0
		// if mid, |a| = 2^-1075
		f := 0.75
		if mid {
			f = 0.5
		}
		if a.sgn != 0 {
			return float64(-volatile64(0x1p-1074) * f)
		}
		return float64(volatile64(0x1p-1074) * f)
	}
	hh, mm, ll := a.h, a.m, a.l
	ex := int(a.ex)
	low := hh & 0x7ff // low 11 bits from a->h
	/* We can't determine the correct rounding when:
	   (a) a->m = 0 and the low 10 bits of a->h are zero and a->l < err
	   (b) a->m = 111...111 and the low 10 bits of a->h are 1 and
	       a->l > 2^64 - err */
	if mm == 0 || ^mm == 0 {
		if (mm == 0 && (low == 0 || low == 0x400) && ll < err) ||
			(^mm == 0 && (low == 0x3ff || low == 0x7ff) && ^ll < err) {
			ret := atan2_exceptions(y, x)
			if ret != 0 {
				return ret
			}
			panic("Unexpected worst-case found, please report to core-math@inria.fr:\n" +
				"Worst-case of atan2 found: y,x=" + strconv.FormatFloat(y, 'x', -1, 64) + "," +
				strconv.FormatFloat(x, 'x', -1, 64))
		}
	}
	if ex <= -1022 { // subnormal case
		sh := -1021 - ex // 1 <= sh <= 52
		ll = (mm << (64 - sh)) | (ll >> sh) | uint64(atan2_b2i(ll > 0))
		mm = (hh << (64 - sh)) | (mm >> sh)
		hh = hh >> sh
		low = hh & 0x7ff
		ex += sh
	}
	h := float64(hh >> 11) // significant bits from a->h
	var l float64
	/* If err=0, we are converting a double value, thus low=0, and the
	   conversion is exact. */
	if err == 0 {
		l = 0
	} else if low < 0x400 {
		l = 0.25 // round to zero
	} else if low > 0x400 {
		l = 0.75 // round away
	} else { // low = 0x400
		if mm == 0 && ll == 0 {
			l = 0.5 // middle case
		} else {
			l = 0.75 // round away
		}
	}
	S := [2]float64{1.0, -1.0}
	s := S[a.sgn]
	h = math.FMA(l, s, float64(s*h))
	h = float64(h * 0x1p-52)
	// now -1021 <= ex <= 1024, thus 2^(ex-1) does not underflow/overflow
	return float64(h * atan2_as_ldexp(1.0, int64(ex-1)))
}

/*
Put in r an approximation of 1/A, assuming A is not zero.

	Assuming 1 <= r <= 2, the absolute error is bounded by 2^-103.9.
	In terms of ulp, it is bounded by 2^87.1 * ulp(r).
*/
func atan2_inv_tint(r, A *atan2_tint_t) {
	var q atan2_tint_t
	a := atan2_tint_tod(A, 0, 0, 0) // exact
	// To simplify the error analysis, we assume 0.5 <= a < 1
	subnormal := math.Abs(a) < 0x1p-1022
	if subnormal {
		a = float64(a * 0x1p53)
	}
	atan2_tint_fromd(r, 1.0/a) // accurate to about 53 bits
	if subnormal {
		r.ex += 53
	}
	/* We have 1 <= r <= 2, with |r - 1/a| < ulp(r) = 2^-52. */
	/* We use Newton's iteration: r1 = r0 + r0*(1-a*r0).
	   Let e0 = 1-a*r0 and e1 = 1-a*r1 then we have e1 = e0^2.
	   Since a < 1 and |r - 1/a| < 2^-52 we have e0 < 2^-52 thus e1 < 2^-104.
	*/
	atan2_mul_tint(&q, A, r) // approximates a*r
	/* The rounding error in mul_tint is bounded by 10 ulps (on 192 bits),
	   and a*r < 2, thus we have |q - ar| < 10*2^-191 < 2^-187.
	   This error is multiplied by r below, thus contributes to < 2^-186. */
	q.sgn = 1 - q.sgn                  // -a*r
	atan2_add_tint(&q, &atan2_ONE, &q) // approximates 1-a*r
	/* The rounding error in add_tint is bounded by 2 ulps (on 192 bits),
	   and we have |round(1-a*r)| < 2^-51 thus this is bounded by 2*2^-243
	   = 2^-242. This error is multiplied by r below, thus contributes to
	   < 2^-241. */
	atan2_mul_tint(&q, r, &q) // approximates r*(1-a*r)
	/* Since |q_in| < 2^-51 and r <= 2, we have |q| < 2^-50, and the rounding
	   error on mul_tint is bounded by 10 ulps (on 192 bits), it is bounded
	   by 10*2^-242 < 2^-238. */
	atan2_add_tint(r, r, &q)
	/* The rounding error in add_tint is bounded by 2 ulps (on 192 bits),
	   and we have |r| <= 2, thus it is bounded by 2*2^-191 = 2^-190. */

	/* The total error on r is bounded by:
	* 2^-104 for the mathematical error
	* 2^-186 + 2^-241 + 2^-238 + 2^-190 < 2^-185 for the rounding errors,
	thus by 2^-103.9.
	Since 1 <= r <= 2, this is bounded by 2^87.1 * ulp(r). */
}

/*
Put in r an approximation of b/a, assuming a is not zero,

	with relative error bounded by 2^-185.53.
*/
func atan2_div_tint(r, b, a *atan2_tint_t) {
	var Y, Z atan2_tint_t
	// to simplify the error analysis, we assume 0.5 <= a, b < 1
	atan2_inv_tint(&Y, a)    // |Y - 1/a| < 2^-103.9, with Y <= 2
	atan2_mul_tint(r, &Y, b) // r approximates b/a
	/* The rounding error of mul_tint is at most 10 ulps, thus since r <= 2
	   this corresponds to < 2^187: |r - Y*b| < 2^187. Now |Y - 1/a|,
	   thus |r - b/a| <= |r - Y*b| + b*|Y-1/a| < 2^187 + 2^-103.9 < 2^-103.89. */
	/* We use Karp-Markstein's trick: r1 = r0 + y*(b-a*r0).
	   Let e0 = b-a*r0 and e1 = b-a*r1, we have e1 = e0*(1-a*y).
	   Since |Y - 1/a| < 2^-103.9 and a < 1 we have |1-a*y| < 2^-103.9.
	   Since |r - b/a| < 2^-103.89 and a < 1 we have |e0| < 2^-103.89.
	   This gives |e1| < 2^-103.89 * 2^-103.9 < 2^-207. */
	atan2_mul_tint(&Z, a, r) // approximates a*r
	/* We have |z| <= 2 and the rounding error is bounded by 10 ulps,
	   thus < 2^-187.67. This error is multiplied by Y <= 2 below,
	   thus contributes to < 2^-186.67. */
	Z.sgn = 1 - Z.sgn         // -a*r
	atan2_add_tint(&Z, b, &Z) // approximates b-a*r
	/* Since |b-a*r| < 2^-103.89, and |Zin-ar| < 2^-186.67, we have
	   |b-Zin| < 2^-103.89 + 2^-186.67 < 2^-103.88, thus since the
	   rounding error is at most 2 ulps, it is < 2*2^-295 = 2^-294.
	   This error is multiplied by Y <= 2 below, thus contributes to < 2^-293. */
	atan2_mul_tint(&Z, &Y, &Z) // approximates y*(b-a*r)
	/* Since Y <= 2 and |Zin| < 2^-103.88, we have |Z| < 2^-102.88.
	   The rounding error of mul_tint is thus bounded by 10*ulp(2^-102.88)
	   = 10 * 2^-294 < 2^-290.67. */
	atan2_add_tint(r, r, &Z)
	/* Since r <= 2, and the rounding error is bounded by 2 ulps,
	   it is bounded by 2 * ulp(1.5) = 2 * 2^-191 = 2^-190. */

	/* The total error is bounded by:
	* 2^-207 for the mathematical error e1
	* 2^-186.67 + 2^-293 + 2^-290.67 + 2^-190
	This gives a bound of 2^-186.53 for 1/2 <= r <= 2,
	thus a relative error < 2^185.53. */
}

// same as div_tint, taking doubles, same relative error bound of 2^185.53
func atan2_div_tint_d(r *atan2_tint_t, b, a float64) {
	var A, B atan2_tint_t

	atan2_tint_fromd(&A, a)
	atan2_tint_fromd(&B, b)
	atan2_div_tint(r, &B, &A)
}
