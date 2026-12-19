// Translation of src/binary64/cbrt/cbrt.c of CORE-MATH (doc.go).
//
// Correctly-rounded cubic root of binary64 value.
//
// Copyright (c) 2021-2022 Alexei Sibidanov.
//
// This file is part of the CORE-MATH project
// (https://core-math.gitlabpages.inria.fr/), distributed under the MIT license
// in LICENSE.

package coremath

import (
	"math"
	"math/bits"
)

// The C reads the rounding mode, to take care of the directed ones, and the
// flags, which it restores at the end when the result is exact (the
// computation has raised inexact). Go has only the rounding to nearest, so the
// code for the other modes is dropped (rm is 0), and inexact is not checked
// (doc.go), so the flags need not be restored.

// Cbrt is cr_cbrt: the cube root of x, correctly rounded.
func Cbrt(x float64) float64 {
	escale := [3]float64{1.0, 0x1.428a2f98d728bp+0 /* 2^(1/3) */, 0x1.965fea53d6e3dp+0 /* 2^(2/3) */}
	// the polynomial c0+c1*x+c2*x^2+c3*x^3 approximates x^(1/3) on [1,2]
	// with maximal error < 9.2e-5 (attained at x=2)
	c := [...]float64{0x1.1b0babccfef9cp-1, 0x1.2c9a3e94d1da5p-1, -0x1.4dc30b1a1ddbap-3, 0x1.7a8d3e4ec9b07p-6}
	const u0, u1 = 0x1.5555555555555p-2, 0x1.c71c71c71c71cp-3
	rsc := [...]float64{1, -1, 0.5, -0.5, 0.25, -0.25}
	off := [...]float64{0x1p-53, 0, 0, 0}
	// rm=0 for rounding to nearest
	const rm = 0
	hx := math.Float64bits(x)
	mant := hx & ((^uint64(0)) >> 12)
	sign := hx >> 63
	e := uint32(hx>>52) & 0x7ff
	if (e+1)&0x7ff < 2 {
		ix := hx & ((^uint64(0)) >> 1)
		if e == 0x7ff || ix == 0 {
			return x + x /* 0, inf, nan: we return x + x instead of simply x,
			   to that for x a signaling NaN, it correctly triggers
			   the invalid exception. */
		}
		nz := bits.LeadingZeros64(ix) - 11 /* subnormal */
		mant <<= nz
		mant &= (^uint64(0)) >> 12
		e -= uint32(nz - 1)
	}
	e += 3072
	cvt1 := mant | uint64(0x3ff)<<52
	cvt5 := cvt1
	et, it := e/3, e%3
	/* 2^(3k+it) <= x < 2^(3k+it+1), with 0 <= it <= 3 */
	cvt5 += uint64(int64(it) << 52)
	cvt5 |= sign << 63
	zz := math.Float64frombits(cvt5)
	/* cbrt(x) = cbrt(zz)*2^(et-1365) where 1 <= |zz| < 8 */
	isc := math.Float64bits(escale[it])
	isc |= sign << 63
	cvt2 := math.Float64frombits(isc)
	z := math.Float64frombits(cvt1)
	/* cbrt(zz) = cbrt(z)*isc, where isc encodes 1, 2^(1/3) or 2^(2/3),
	   and 1 <= z < 2 */
	r := 1 / z
	rr := float64(r * rsc[uint64(it)<<1|sign])
	z2 := float64(z * z)
	c0 := c[0] + float64(z*c[1])
	c2 := c[2] + float64(z*c[3])
	y := c0 + float64(z2*c2)
	y2 := float64(y * y)
	/* y is an approximation of z^(1/3) */
	h := float64(y2*float64(y*r)) - 1
	/* h determines the error between y and z^(1/3) */
	y -= float64(float64(h*y) * (u0 - float64(u1*h)))
	/* The correction y -= (h*y)*(u0 - u1*h) corresponds to a cubic variant
	   of Newton's method, with the function f(y) = 1-z/y^3. */
	y = float64(y * cvt2)
	/* Now y is an approximation of zz^(1/3),
	   and rr an approximation of 1/zz. We now perform another iteration of
	   Newton-Raphson, this time with a linear approximation only. */
	y2 = float64(y * y)
	y2l := math.FMA(y, y, -y2)
	/* y2 + y2l = y^2 exactly */
	y3 := float64(y2 * y)
	y3l := math.FMA(y, y2, -y3) + float64(y*y2l)
	/* y3 + y3l approximates y^3 with about 106 bits of accuracy */
	h = float64(((y3 - zz) + y3l) * rr)
	dy := float64(h * (y * u0))
	/* the approximation of zz^(1/3) is y - dy */
	y1 := y - dy
	dy = (y - y1) - dy
	/* the approximation of zz^(1/3) is now y1 + dy, where |dy| < 1/2 ulp(y)
	   (for rounding to nearest) */
	ady := math.Abs(dy)
	/* For directed roundings, ady0 is tiny when dy is tiny, or ady0 is near
	   from ulp(1);
	   for rounding to nearest, ady0 is tiny when dy is near from 1/2 ulp(1),
	   or from 3/2 ulp(1). */
	ady0 := math.Abs(ady - off[rm])
	ady1 := math.Abs(ady - (0x1p-52 + off[rm]))
	if ady0 < 0x1p-75 || ady1 < 0x1p-75 {
		y2 = float64(y1 * y1)
		y2l = math.FMA(y1, y1, -y2)
		y3 = float64(y2 * y1)
		y3l = math.FMA(y1, y2, -y3) + float64(y1*y2l)
		h = float64(((y3 - zz) + y3l) * rr)
		dy = float64(h * (y1 * u0))
		y = y1 - dy
		dy = (y1 - y) - dy
		y1 = y
		ady = math.Abs(dy)
		ady0 = math.Abs(ady - off[rm])
		ady1 = math.Abs(ady - (0x1p-52 + off[rm]))
		if ady0 < 0x1p-98 || ady1 < 0x1p-98 {
			azz := math.Abs(zz)
			if azz == 0x1.9b78223aa307cp+1 { // ~ 0x1.79d15d0e8d59b80000000000000ffc3dp+0
				y1 = math.Copysign(0x1.79d15d0e8d59cp+0, zz)
			}
			if azz == 0x1.a202bfc89ddffp+2 { // ~ 0x1.de87aa837820e80000000000001c0f08p+0
				y1 = math.Copysign(0x1.de87aa837820fp+0, zz)
			}
			// The C's list wlist of the cases of the directed roundings (rm > 0)
			// is dropped.
		}
	}
	cvt3 := math.Float64bits(y1)
	cvt3 += uint64(et-342-1023) << 52
	m0 := int64(cvt3 << 30)
	m1 := m0 >> 63
	if uint64(m0^m1) <= 1<<30 {
		cvt4 := math.Float64bits(y1)
		cvt4 = (cvt4 + 1<<15) & 0xffffffffffff0000
		if math.Abs((math.Float64frombits(cvt4)-y1)-dy) < 0x1p-60 || math.Abs(zz) == 1.0 {
			cvt3 = (cvt3 + 1<<15) & 0xffffffffffff0000
		}
	}
	return math.Float64frombits(cvt3)
}
