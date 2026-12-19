// Translation of src/binary32/cos/cosf.c of CORE-MATH (doc.go).
//
// Correctly-rounded cosine of binary32 value.
//
// Copyright (c) 2022-2023 Alexei Sibidanov.
//
// This file is part of the CORE-MATH project
// (https://core-math.gitlabpages.inria.fr/), distributed under the MIT license
// in LICENSE.

package coremath

import (
	"math"
	"math/bits"
)

// roundeven_finite is math.RoundToEven, which rounds to the nearest integer,
// breaking ties to even, as __builtin_roundeven does.

var cosf_ipi = [...]uint64{0xfe5163abdebbc562, 0xdb6295993c439041, 0xfc2757d1f534ddc0, 0xa2f9836e4e441529}

//go:noinline
func cosf_rbig(u uint32) (z float64, q int) {
	e := int(u>>23) & 0xff
	var i int32
	m := uint64(u&(^uint32(0)>>9)) | 1<<23
	p0hi, _ := bits.Mul64(m, cosf_ipi[0])
	p1hi, p1lo := bits.Mul64(m, cosf_ipi[1])
	p1lo, c := bits.Add64(p1lo, p0hi, 0) // p1 += p0>>64
	p1hi += c
	p2hi, p2lo := bits.Mul64(m, cosf_ipi[2])
	p2lo, c = bits.Add64(p2lo, p1hi, 0) // p2 += p1>>64
	p2hi += c
	p3hi, p3lo := bits.Mul64(m, cosf_ipi[3])
	p3lo, c = bits.Add64(p3lo, p2hi, 0) // p3 += p2>>64
	p3hi += c
	p3h, p3l, p2l, p1l := p3hi, p3lo, p2lo, p1lo
	var a int64
	k := e - 124
	s := k - 23
	/* in cr_cosf(), rbig() is called in the case 127+28 <= e < 0xff
	   thus 155 <= e <= 254, which yields 28 <= k <= 127 and 5 <= s <= 104 */
	if s < 64 {
		i = int32(p3h<<s | p3l>>(64-s))
		a = int64(p3l<<s | p2l>>(64-s))
	} else if s == 64 {
		i = int32(p3l)
		a = int64(p2l)
	} else { /* s > 64 */
		i = int32(p3l<<(s-64) | p2l>>(128-s))
		a = int64(p2l<<(s-64) | p1l>>(128-s))
	}
	sgn := int32(u) >> 31
	sm := a >> 63
	i -= int32(sm)
	z = float64(float64(a^int64(sgn)) * 0x1p-64)
	i = (i ^ sgn) - sgn
	return z, int(i)
}

func cosf_rltl(z float32) (r float64, q int) {
	x := float64(z)
	idl := float64(-0x1.b1bbead603d8bp-29 * x)
	idh := float64(0x1.45f306ep+2 * x)
	id := math.RoundToEven(idh)
	Q := math.Float64bits(0x1.8p52 + id)
	return (idh - id) + idl, int(int32(uint32(Q)))
}

func cosf_rltl0(x float64) (r float64, q int) {
	idh := float64(0x1.45f306dc9c883p+2 * x)
	id := math.RoundToEven(idh)
	Q := math.Float64bits(0x1.8p52 + id)
	return idh - id, int(int32(uint32(Q)))
}

var cosf_st = [...]struct{ arg, rh, rl float32 }{
	{0x1.2d97c8p+2, 0x1.99bc5cp-27, -0x1p-52},
	{0x1.4555p+51, 0x1.115d7ep-1, -0x1p-26},
	{0x1.48a858p+54, 0x1.f48148p-2, 0x1p-27},
	{0x1.3170fp+63, 0x1.fe2976p-1, 0x1p-26},
	{0x1.2b9622p+67, 0x1.f0285ep-1, -0x1p-26},
}

//go:noinline
func cosf_as_cosf_database(x float32, r float64) float32 {
	ax := math.Float32bits(x) & (^uint32(0) >> 1)
	for i := range cosf_st {
		if math.Float32bits(cosf_st[i].arg) == ax {
			return cosf_st[i].rh + cosf_st[i].rl
		}
	}
	return float32(r)
}

var cosf_b = [...]float64{0x1.3bd3cc9be45dcp-6, -0x1.03c1f081b0833p-14, 0x1.55d3c6fc9ac1fp-24, -0x1.e1d3ff281b40dp-35}

var cosf_a = [...]float64{0x1.921fb54442d17p-3, -0x1.4abbce6256a39p-10, 0x1.466bc5a518c16p-19, -0x1.32bdc61074ff6p-29}

var cosf_tb = [...]float64{0x1p+0, 0x1.f6297cff75cbp-1, 0x1.d906bcf328d46p-1, 0x1.a9b66290ea1a3p-1,
	0x1.6a09e667f3bcdp-1, 0x1.1c73b39ae68c8p-1, 0x1.87de2a6aea963p-2, 0x1.8f8b83c69a60bp-3,
	0x0p+0, -0x1.8f8b83c69a60bp-3, -0x1.87de2a6aea963p-2, -0x1.1c73b39ae68c8p-1,
	-0x1.6a09e667f3bcdp-1, -0x1.a9b66290ea1a3p-1, -0x1.d906bcf328d46p-1, -0x1.f6297cff75cbp-1,
	-0x1p+0, -0x1.f6297cff75cbp-1, -0x1.d906bcf328d46p-1, -0x1.a9b66290ea1a3p-1,
	-0x1.6a09e667f3bcdp-1, -0x1.1c73b39ae68c8p-1, -0x1.87de2a6aea963p-2, -0x1.8f8b83c69a60bp-3,
	0x0p+0, 0x1.8f8b83c69a60bp-3, 0x1.87de2a6aea963p-2, 0x1.1c73b39ae68c8p-1,
	0x1.6a09e667f3bcdp-1, 0x1.a9b66290ea1a3p-1, 0x1.d906bcf328d46p-1, 0x1.f6297cff75cbp-1,
}

//go:noinline
func cosf_as_cosf_big(x float32) float32 {
	t := math.Float32bits(x)
	ax := t << 1
	if ax >= uint32(0xff)<<24 { // nan or +-inf
		if ax<<8 != 0 {
			return x + x // nan
		}
		return volatile32(0.0) / volatile32(0.0) // to raise FE_INVALID
	}
	z, ia := cosf_rbig(t)
	z2 := float64(z * z)
	z4 := float64(z2 * z2)
	aa := (cosf_a[0] + float64(z2*cosf_a[1])) + float64(z4*(cosf_a[2]+float64(z2*cosf_a[3])))
	bb := (cosf_b[0] + float64(z2*cosf_b[1])) + float64(z4*(cosf_b[2]+float64(z2*cosf_b[3])))
	s0, c0 := cosf_tb[(ia+8)&31], cosf_tb[ia&31]
	r := c0 + float64(z*(float64(aa*s0)-float64(bb*float64(z*c0))))
	tail := (math.Float64bits(r) + 6) & (^uint64(0) >> 36)
	if tail <= 12 {
		return cosf_as_cosf_database(x, r)
	}
	return float32(r)
}

// Cosf is cr_cosf: the cosine of x, correctly rounded.
func Cosf(x float32) float32 {
	t := math.Float32bits(x)
	ax := t << 1
	var ia int
	z0 := float64(x)
	var z float64
	if ax > 0x99000000 || ax < 0x74000000 {
		// |x| > 0x1p+26 or |x| < 0x1p-11
		if ax < 0x74000000 { // |x| < 0x1p-11
			/* For |x| < 2^-11, cos(x) rounds to the same value as 1-x^2/2
			   for all rounding modes. However, __builtin_fmaf (x/2, -x, 1.0f)
			   would raise a spurious underflow for x/2, which the following
			   formula avoids. */
			return float32(0.5 * fmaf32(x, -x, 2.0))
		}
		return cosf_as_cosf_big(x) // |x| > 0x1p+26
	}
	if ax < 0x82a41896 {
		if ax == 0x812d97c8 {
			return cosf_as_cosf_database(x, 0.0)
		}
		z, ia = cosf_rltl0(z0)
	} else {
		z, ia = cosf_rltl(x)
	}
	z2 := float64(z * z)
	z4 := float64(z2 * z2)
	aa := (cosf_a[0] + float64(z2*cosf_a[1])) + float64(z4*(cosf_a[2]+float64(z2*cosf_a[3])))
	bb := (cosf_b[0] + float64(z2*cosf_b[1])) + float64(z4*(cosf_b[2]+float64(z2*cosf_b[3])))
	c0, s0 := cosf_tb[ia&31], cosf_tb[(ia+8)&31]
	r := (c0 + float64(aa*float64(z*s0))) - float64(bb*float64(z2*c0))
	return float32(r)
}
