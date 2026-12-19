// Translation of src/binary32/expm1/expm1f.c of CORE-MATH (doc.go).
//
// Correctly-rounded exponential function biased by 1 for binary32 value.
//
// Copyright (c) 2022-2025 Alexei Sibidanov.
//
// This file is part of the CORE-MATH project
// (https://core-math.gitlabpages.inria.fr/), distributed under the MIT license
// in LICENSE.

package coremath

import "math"

// roundeven_finite is math.RoundToEven, which rounds to the nearest integer,
// breaking ties to even, as __builtin_roundeven does.

var expm1f_c = [...]float64{
	1, 0x1.62e42fef4c4e7p-6, 0x1.ebfd1b232f475p-13, 0x1.c6b19384ecd93p-20,
}
var expm1f_ch = [...]float64{
	0x1.62e42fefa39efp-6, 0x1.ebfbdff82c58fp-13, 0x1.c6b08d702e0edp-20, 0x1.3b2ab6fb92e5ep-27,
	0x1.5d886e6d54203p-35, 0x1.430976b8ce6efp-43,
}
var expm1f_td = [...]float64{
	0x1p+0, 0x1.059b0d3158574p+0, 0x1.0b5586cf9890fp+0, 0x1.11301d0125b51p+0,
	0x1.172b83c7d517bp+0, 0x1.1d4873168b9aap+0, 0x1.2387a6e756238p+0, 0x1.29e9df51fdee1p+0,
	0x1.306fe0a31b715p+0, 0x1.371a7373aa9cbp+0, 0x1.3dea64c123422p+0, 0x1.44e086061892dp+0,
	0x1.4bfdad5362a27p+0, 0x1.5342b569d4f82p+0, 0x1.5ab07dd485429p+0, 0x1.6247eb03a5585p+0,
	0x1.6a09e667f3bcdp+0, 0x1.71f75e8ec5f74p+0, 0x1.7a11473eb0187p+0, 0x1.82589994cce13p+0,
	0x1.8ace5422aa0dbp+0, 0x1.93737b0cdc5e5p+0, 0x1.9c49182a3f09p+0, 0x1.a5503b23e255dp+0,
	0x1.ae89f995ad3adp+0, 0x1.b7f76f2fb5e47p+0, 0x1.c199bdd85529cp+0, 0x1.cb720dcef9069p+0,
	0x1.d5818dcfba487p+0, 0x1.dfc97337b9b5fp+0, 0x1.ea4afa2a490dap+0, 0x1.f50765b6e454p+0,
}

// Expm1f is cr_expm1f: e**x - 1, correctly rounded to float32.
func Expm1f(x float32) float32 {
	const iln2 = 0x1.71547652b82fep+5
	const big = 0x1.8p52
	ux := math.Float32bits(x)
	z := float64(x)
	ax := ux << 1
	if ax < 0x7c400000 { // |x| < 0.15625
		if ax < 0x676a09e8 { // |x| < 0x1.6a09e8p-24
			if ax == 0x0 {
				return x // x = +-0
			}
			res := fmaf32(float32(math.Abs(float64(x))), 0x1p-25, x)
			return res
		}
		expm1f_b := [...]float64{
			0x1.fffffffffffc2p-2, 0x1.55555555555fep-3, 0x1.555555559767fp-5, 0x1.1111111098dc1p-7,
			0x1.6c16bca988aa9p-10, 0x1.a01a07658483fp-13, 0x1.a05b04d2c3503p-16, 0x1.71de3a960b5e3p-19,
		}
		z2 := float64(z * z)
		z4 := float64(z2 * z2)
		p01 := expm1f_b[0] + float64(z*expm1f_b[1])
		p23 := expm1f_b[2] + float64(z*expm1f_b[3])
		p45 := expm1f_b[4] + float64(z*expm1f_b[5])
		p67 := expm1f_b[6] + float64(z*expm1f_b[7])
		p := (p01 + float64(z2*p23)) + float64(z4*(p45+float64(z2*p67)))
		r := z + float64(z2*p)
		return float32(r)
	}
	if ax >= 0x8562e430 { // |x| >= 0x1.62e43p+6 ~ 88.72
		if ax > (0xff << 24) {
			return x + x // nan
		}
		if ux>>31 != 0 { // x < 0
			if ax == (0xff << 24) {
				return -1.0
			}
			/* The expression -1.0f + 0x1p-26f should be evaluated at run
			   time, with the current rounding mode, and not constant folded at
			   compile time. See the comment about -frounding-math in README.
			   Also, the expression -1.0f + 0x1p-26f is valid on a larger range:
			   for x < -0x1.154244p+4 for rndn, and for x < -0x1.0a2b22p+4 for
			   directed roundings. But this would need a different test for
			   x > 0 and x < 0. */
			return -1.0
		}
		if ax == (0xff << 24) {
			return float32(x * x) // +/-inf
		}
		return float32(0x1.fffffep127 * x)
	}
	a := float64(iln2 * z)
	ia := math.RoundToEven(a)
	h := a - ia
	h2 := float64(h * h)
	uf := ia + big
	u := math.Float64bits(uf)
	c2 := expm1f_c[2] + float64(h*expm1f_c[3])
	c0 := expm1f_c[0] + float64(h*expm1f_c[1])
	sv := math.Float64frombits(math.Float64bits(expm1f_td[u&0x1f]) + ((u >> 5) << 52))
	r := float64((c0+float64(h2*c2))*sv) - 1.0
	ub := float32(r)
	lb := float32(r - float64(sv*0x1.3b3p-33))
	if ub != lb {
		if ux > 0xc18aa123 { // x < -17.32
			return -1.0
		}
		const iln2h = 0x1.7154765p+5
		const iln2l = 0x1.5c17f0bbbe88p-26
		s := sv
		h = (float64(iln2h*z) - ia) + float64(iln2l*z)
		h2 = float64(h * h)
		w := float64(s * h)
		p01 := expm1f_ch[0] + float64(h*expm1f_ch[1])
		p23 := expm1f_ch[2] + float64(h*expm1f_ch[3])
		p45 := expm1f_ch[4] + float64(h*expm1f_ch[5])
		p := p01 + float64(h2*(p23+float64(h2*p45)))
		r = (s - 1) + float64(w*p)
		ub = float32(r)
	}
	return ub
}
