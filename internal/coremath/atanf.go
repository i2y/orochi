// Translation of src/binary32/atan/atanf.c of CORE-MATH (doc.go).
//
// Correctly-rounded arc-tangent of binary32 value.
//
// Copyright (c) 2022-2025 Alexei Sibidanov.
//
// This file is part of the CORE-MATH project
// (https://core-math.gitlabpages.inria.fr/), distributed under the MIT license
// in LICENSE.

package coremath

import "math"

var atanf_cn = [...]float64{0x1.51eccde075d67p-2, 0x1.a76bb5637f2f2p-1, 0x1.81e0eed20de88p-1,
	0x1.376c8ca67d11dp-2, 0x1.aec7b69202ac6p-5, 0x1.9561899acc73ep-9,
	0x1.bf9fa5b67e6p-16,
}

var atanf_cd = [...]float64{0x1.51eccde075d66p-2, 0x1.dfbdd7b392d28p-1, 0x1p+0,
	0x1.fd22bf0e89b54p-2, 0x1.d91ff8b576282p-4, 0x1.653ea99fc9bbp-7,
	0x1.1e7fcc202340ap-12,
}

// Atanf is cr_atanf: the arc-tangent of x, correctly rounded.
func Atanf(x float32) float32 {
	const pi2 = 0x1.921fb54442d18p+0
	t := math.Float32bits(x)
	e := int(t>>23) & 0xff
	gt := e >= 127
	ta := t & 0x7fffffff
	if ta >= 0x4c700518 { // |x| >= 0x1.e00a3p+25
		if ta > 0x7f800000 {
			return x + x // nan
		}
		return float32(math.Copysign(pi2, float64(x))) // inf or |x| >= 0x1.e00a3p+25
	}
	if e < 127-13 { // |x| < 2^-13
		if e < 127-25 { // |x| < 2^-25
			if t<<1 == 0 {
				return x
			}
			res := fmaf32(-x, float32(math.Abs(float64(x))), x)
			return res
		}
		return fmaf32(float32(-0x1.5555555555555p-2*x), float32(x*x), x)
	}
	/* now |x| >= 0x1p-13 */
	z := float64(x)
	if gt {
		z = 1 / z /* gt is non-zero for |x| >= 1 */
	}
	z2 := float64(z * z)
	z4 := float64(z2 * z2)
	z8 := float64(z4 * z4)
	/* polynomials generated using rminimax
	   (https://gitlab.inria.fr/sfilip/rminimax) with the following command:
	   ./ratapprox --function="atan(x)" --dom=[0.000122070,1] --num=[x,x^3,x^5,x^7,x^9,x^11,x^13] --den=[1,x^2,x^4,x^6,x^8,x^10,x^12] --output=atanf.sollya --log
	   (see output atanf.sollya)
	   The coefficient cd[0] was slightly reduced from the original value
	   0x1.51eccde075d67p-2 to avoid an exceptional case for |x| = 0x1.1ad646p-4
	   and rounding to nearest.
	*/
	cn, cd := &atanf_cn, &atanf_cd
	cn0 := cn[0] + float64(z2*cn[1])
	cn2 := cn[2] + float64(z2*cn[3])
	cn4 := cn[4] + float64(z2*cn[5])
	cn6 := cn[6]
	cn0 += float64(z4 * cn2)
	cn4 += float64(z4 * cn6)
	cn0 += float64(z8 * cn4)
	cn0 = float64(cn0 * z)
	cd0 := cd[0] + float64(z2*cd[1])
	cd2 := cd[2] + float64(z2*cd[3])
	cd4 := cd[4] + float64(z2*cd[5])
	cd6 := cd[6]
	cd0 += float64(z4 * cd2)
	cd4 += float64(z4 * cd6)
	cd0 += float64(z8 * cd4)
	r := cn0 / cd0
	if !gt {
		return float32(r) /* for |x| < 1, (float) r is correctly rounded */
	}

	const PI_OVER2_H = 0x1.9p0
	const PI_OVER2_L = 0x1.0fdaa22168c23p-7
	/* now r approximates atan(1/x), we use atan(x) + atan(1/x) = sign(x)*pi/2,
	   where PI_OVER2_H + PI_OVER2_L approximates pi/2.
	   With sign(z)*L + (-r + sign(z)*H), it fails for x=0x1.98c252p+12 and
	   rounding upward.
	   With sign(z)*PI - r, where PI is a double approximation of pi to nearest,
	   it fails for x=0x1.ddf9f6p+0 and rounding upward. */
	r = (math.Copysign(PI_OVER2_L, z) - r) + math.Copysign(PI_OVER2_H, z)
	return float32(r)
}
