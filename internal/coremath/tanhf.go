// Translation of src/binary32/tanh/tanhf.c of CORE-MATH (doc.go).
//
// Correctly-rounded hyperbolic tangent function for binary32 value.
//
// Copyright (c) 2022-2025 Alexei Sibidanov.
//
// This file is part of the CORE-MATH project
// (https://core-math.gitlabpages.inria.fr/), distributed under the MIT license
// in LICENSE.

package coremath

import "math"

var tanhf_cn = [...]float64{0x1p+0, 0x1.30877b8b72d33p-3, 0x1.694aa09ae9e5ep-8, 0x1.4101377abb729p-14,
	0x1.e0392b1db0018p-22, 0x1.2533756e546f7p-30, 0x1.d62e5abe6ae8ap-41, 0x1.b06be534182dep-54,
}

var tanhf_cd = [...]float64{0x1p+0, 0x1.ed99131b0ebeap-2, 0x1.0d27ed6c95a69p-5, 0x1.7cbdaca0e9fccp-11,
	0x1.b4e60b892578ep-18, 0x1.a6f707c5c71abp-26, 0x1.35a8b6e2cd94cp-35, 0x1.ca8230677aa01p-47,
}

// Tanhf returns the hyperbolic tangent of x, rounded correctly.
func Tanhf(x float32) float32 {
	z := float64(x)
	ux := math.Float32bits(x)
	e := int((ux >> 23) & 0xff)
	if e == 0xff {
		if ux<<9 != 0 {
			return x + x // x = nan
		}
		ir := [...]float32{1.0, -1.0}
		return ir[ux>>31] // x = +-inf
	}
	if e < 115 { // |x| < 2^-13
		if e < 102 { // |x| < 2^-26
			if ux<<1 == 0 {
				return x
			}
			return fmaf32(-x, float32(math.Abs(z)), x)
		}
		x2 := float32(x * x)
		return fmaf32(x, float32(-0x1.555556p-2*x2), x)
	}
	if ux<<1 > 0x41102cb3<<1 {
		sign := ux & (1 << 31)
		// copysignf(1.0f, x) - copysignf(0x1p-25f, x)
		one := math.Float32frombits(math.Float32bits(volatile32(1)) | sign)
		tiny := math.Float32frombits(math.Float32bits(volatile32(0x1p-25)) | sign)
		return one - tiny
	}
	z2 := float64(z * z)
	z4 := float64(z2 * z2)
	z8 := float64(z4 * z4)
	n0 := tanhf_cn[0] + float64(z2*tanhf_cn[1])
	n2 := tanhf_cn[2] + float64(z2*tanhf_cn[3])
	n4 := tanhf_cn[4] + float64(z2*tanhf_cn[5])
	n6 := tanhf_cn[6] + float64(z2*tanhf_cn[7])
	n0 += float64(z4 * n2)
	n4 += float64(z4 * n6)
	n0 += float64(z8 * n4)
	d0 := tanhf_cd[0] + float64(z2*tanhf_cd[1])
	d2 := tanhf_cd[2] + float64(z2*tanhf_cd[3])
	d4 := tanhf_cd[4] + float64(z2*tanhf_cd[5])
	d6 := tanhf_cd[6] + float64(z2*tanhf_cd[7])
	d0 += float64(z4 * d2)
	d4 += float64(z4 * d6)
	d0 += float64(z8 * d4)
	r := float64(z*n0) / d0
	return float32(r)
}
