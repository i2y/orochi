// Translation of src/binary32/sinh/sinhf.c of CORE-MATH (doc.go).
//
// Correctly-rounded hyperbolic sine function for binary32 value.
//
// Copyright (c) 2022-2025 Alexei Sibidanov.
//
// This file is part of the CORE-MATH project
// (https://core-math.gitlabpages.inria.fr/), distributed under the MIT license
// in LICENSE.

package coremath

import "math"

var sinhf_c = [...]float64{1, 0x1.62e42fef4c4e7p-6, 0x1.ebfd1b232f475p-13, 0x1.c6b19384ecd93p-20}

var sinhf_ch = [...]float64{1, 0x1.62e42fefa39efp-6, 0x1.ebfbdff82c58fp-13, 0x1.c6b08d702e0edp-20, 0x1.3b2ab6fb92e5ep-27,
	0x1.5d886e6d54203p-35, 0x1.430976b8ce6efp-43,
}

var sinhf_tb = [...]uint64{0x3fe0000000000000, 0x3fe059b0d3158574, 0x3fe0b5586cf9890f, 0x3fe11301d0125b51,
	0x3fe172b83c7d517b, 0x3fe1d4873168b9aa, 0x3fe2387a6e756238, 0x3fe29e9df51fdee1,
	0x3fe306fe0a31b715, 0x3fe371a7373aa9cb, 0x3fe3dea64c123422, 0x3fe44e086061892d,
	0x3fe4bfdad5362a27, 0x3fe5342b569d4f82, 0x3fe5ab07dd485429, 0x3fe6247eb03a5585,
	0x3fe6a09e667f3bcd, 0x3fe71f75e8ec5f74, 0x3fe7a11473eb0187, 0x3fe82589994cce13,
	0x3fe8ace5422aa0db, 0x3fe93737b0cdc5e5, 0x3fe9c49182a3f090, 0x3fea5503b23e255d,
	0x3feae89f995ad3ad, 0x3feb7f76f2fb5e47, 0x3fec199bdd85529c, 0x3fecb720dcef9069,
	0x3fed5818dcfba487, 0x3fedfc97337b9b5f, 0x3feea4afa2a490da, 0x3fef50765b6e4540,
}

// Sinhf returns the hyperbolic sine of x, rounded correctly.
func Sinhf(x float32) float32 {
	const iln2 = 0x1.71547652b82fep+5
	z := float64(x)
	ux := math.Float32bits(x) << 1
	if ux > 0x8565a9f8 { // |x| > 0x1.65a9f8p+6
		sgn := float32(math.Copysign(2, z))
		if ux >= 0xff000000 {
			if ux<<8 != 0 {
				return x + x // nan
			}
			return x // +-inf
		}
		return float32(sgn * 0x1.fffffep127)
	}
	if ux < 0x7c000000 { // |x| < 0.125
		if ux <= 0x74250bfe { // |x| <= 0x1.250bfep-11
			if ux < 0x66000000 { // |x| < 0x1p-24
				return fmaf32(x, float32(math.Abs(z)), x)
			}
			if ux == 0x74250bfe {
				sgn := float32(math.Copysign(1, z))
				return float32(sgn*0x1.250bfep-11) + float32(sgn*0x1p-36)
			}
			return float32(float32(x*0x1.555556p-3)*float32(x*x)) + x
		}
		cp := [...]float64{0x1.5555555555555p-3, 0x1.11111111146e1p-7, 0x1.a01a00930dda6p-13, 0x1.71f92198aa6e9p-19}
		z2 := float64(z * z)
		z4 := float64(z2 * z2)
		return float32(z + float64(float64(z2*z)*((cp[0]+float64(z2*cp[1]))+float64(z4*(cp[2]+float64(z2*(cp[3])))))))
	}
	a := float64(iln2 * z)
	ia := math.RoundToEven(a)
	h := a - ia
	h2 := float64(h * h)
	jp := int64(math.Float64bits(ia + 0x1.8p52))
	jm := -jp
	sp := math.Float64frombits(sinhf_tb[jp&31] + uint64(jp>>5)<<52)
	sm := math.Float64frombits(sinhf_tb[jm&31] + uint64(jm>>5)<<52)
	te := sinhf_c[0] + float64(h2*sinhf_c[2])
	to := sinhf_c[1] + float64(h2*sinhf_c[3])
	rp := float64(sp * (te + float64(h*to)))
	rm := float64(sm * (te - float64(h*to)))
	r := rp - rm
	ub := float32(r)
	lb := float32(r - float64(1.52e-10*r))
	if ub != lb {
		const iln2h = 0x1.7154765p+5
		const iln2l = 0x1.5c17f0bbbe88p-26
		h = (float64(iln2h*z) - ia) + float64(iln2l*z)
		h2 = float64(h * h)
		te = (sinhf_ch[0] + float64(h2*sinhf_ch[2])) + float64(float64(h2*h2)*(sinhf_ch[4]+float64(h2*sinhf_ch[6])))
		to = sinhf_ch[1] + float64(h2*(sinhf_ch[3]+float64(h2*sinhf_ch[5])))
		r = float64(sp*(te+float64(h*to))) - float64(sm*(te-float64(h*to)))
		ub = float32(r)
	}
	return ub
}
