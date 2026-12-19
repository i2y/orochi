// Translation of src/binary32/tan/tanf.c of CORE-MATH (doc.go).
//
// Correctly-rounded tangent of binary32 value.
//
// Copyright (c) 2022-2025 Alexei Sibidanov.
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

// argument reduction
// for |z| < 2^28, return r such that 2/pi*x = q + r
func tanf_rltl(z float32) (r float64, q int) {
	x := float64(z)
	/* The constants in idh, idl approximate 2/pi. Since idh is representable
	   on 28 bits, and x on 24 bits, idh is exact */
	idl := float64(-0x1.b1bbead603d8bp-32 * x)
	idh := float64(0x1.45f306ep-1 * x)
	id := math.RoundToEven(idh)
	return (idh - id) + idl, int(int64(id))
}

var tanf_ipi = [...]uint64{0xfe5163abdebbc562, 0xdb6295993c439041, 0xfc2757d1f534ddc0, 0xa2f9836e4e441529}

// argument reduction
// same as rltl, but for |x| >= 2^28
//
//go:noinline
func tanf_rbig(u uint32) (z float64, q int) {
	e := int(u>>23) & 0xff
	var i int32
	m := uint64(u&(^uint32(0)>>9)) | 1<<23
	p0hi, _ := bits.Mul64(m, tanf_ipi[0])
	p1hi, p1lo := bits.Mul64(m, tanf_ipi[1])
	p1lo, c := bits.Add64(p1lo, p0hi, 0) // p1 += p0>>64
	p1hi += c
	p2hi, p2lo := bits.Mul64(m, tanf_ipi[2])
	p2lo, c = bits.Add64(p2lo, p1hi, 0) // p2 += p1>>64
	p2hi += c
	p3hi, p3lo := bits.Mul64(m, tanf_ipi[3])
	p3lo, c = bits.Add64(p3lo, p2hi, 0) // p3 += p2>>64
	p3hi += c
	p3h, p3l, p2l, p1l := p3hi, p3lo, p2lo, p1lo
	var a int64
	k := e - 127
	s := k - 23
	/* in cr_tanf(), rbig() is called in the case 127+28 <= e < 0xff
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

var tanf_cn = [...]float64{0x1.921fb54442d18p+0, -0x1.fd226e573289fp-2, 0x1.b7a60c8dac9f6p-6, -0x1.725beb40f33e5p-13}

var tanf_cd = [...]float64{0x1p+0, -0x1.2395347fb829dp+0, 0x1.2313660f29c36p-3, -0x1.9a707ab98d1c1p-9}

var tanf_s = [...]float64{0, 1}

var tanf_st = [...]struct{ arg, rh, rl float32 }{
	{0x1.143ec4p+0, 0x1.ddf9f6p+0, -0x1.891d24p-52},
	{0x1.ada6aap+27, 0x1.e80304p-3, 0x1.419f46p-58},
	{0x1.af61dap+48, 0x1.60d1c8p-2, -0x1.2d6c3ap-55},
	{0x1.0088bcp+52, 0x1.ca1edp+0, 0x1.f6053p-53},
	{0x1.f90dfcp+72, 0x1.597f9cp-1, 0x1.925978p-53},
	{0x1.cc4e22p+85, -0x1.f33584p+1, 0x1.d7254ap-51},
	{0x1.a6ce12p+86, -0x1.c5612ep-1, -0x1.26c33ep-53},
	{0x1.6a0b76p+102, -0x1.e42a1ep+0, -0x1.1dc906p-52},
}

// Tanf is cr_tanf: the tangent of x, correctly rounded.
func Tanf(x float32) float32 {
	t := math.Float32bits(x)
	e := int(t>>23) & 0xff
	var i int
	var z float64
	if e < 127+28 { // |x| < 2^28
		if e < 115 { // |x| < 2^-13
			if e < 102 { // |x| < 2^-26
				return fmaf32(x, float32(math.Abs(float64(x))), x)
			}
			x2 := float32(x * x)
			return fmaf32(x, float32(0x1.555556p-2*x2), x)
		}
		z, i = tanf_rltl(x)
	} else if e < 0xff {
		z, i = tanf_rbig(t)
	} else {
		if t<<9 != 0 {
			return x + x // nan
		}
		return volatile32(0.0) / volatile32(0.0) // inf: feraiseexcept(FE_INVALID), returns a NaN
	}
	z2 := float64(z * z)
	z4 := float64(z2 * z2)
	n := tanf_cn[0] + float64(z2*tanf_cn[1])
	n2 := tanf_cn[2] + float64(z2*tanf_cn[3])
	n += float64(z4 * n2)
	d := tanf_cd[0] + float64(z2*tanf_cd[1])
	d2 := tanf_cd[2] + float64(z2*tanf_cd[3])
	d += float64(z4 * d2)
	n = float64(n * z)
	s0, s1 := tanf_s[i&1], tanf_s[1-(i&1)]
	r1 := (float64(n*s1) - float64(d*s0)) / (float64(n*s0) + float64(d*s1))
	tail := (math.Float64bits(r1) + 7) & (^uint64(0) >> 35)
	if tail <= 14 {
		ax := t & (^uint32(0) >> 1)
		sgn := t >> 31
		for j := 0; j < 8; j++ {
			if math.Float32bits(tanf_st[j].arg) == ax {
				if sgn != 0 {
					return -tanf_st[j].rh - tanf_st[j].rl
				}
				return tanf_st[j].rh + tanf_st[j].rl
			}
		}
	}
	return float32(r1)
}
