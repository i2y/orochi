// Translation of src/binary32/acos/acosf.c of CORE-MATH (doc.go).
//
// Correctly-rounded arc-cosine function for binary32 value.
//
// Copyright (c) 2023 Alexei Sibidanov.
//
// This file is part of the CORE-MATH project
// (https://core-math.gitlabpages.inria.fr/), distributed under the MIT license
// in LICENSE.

package coremath

import "math"

//go:noinline
func acosf_as_special(x float32) float32 {
	var pih, pil float32 = 0x1.921fb6p+1, -0x1p-24
	t := math.Float32bits(x)
	if t == 0x7f<<23 {
		return 0.0 // x=1
	}
	if t == 0x17f<<23 {
		return volatile32(pih) + pil // x=-1
	}
	ax := t << 1
	if ax > uint32(0xff)<<24 {
		return x + x // nan
	}
	return volatile32(0.0) / volatile32(0.0) // to raise FE_INVALID
}

func acosf_poly12(z float64, c *[12]float64) float64 {
	z2 := float64(z * z)
	z4 := float64(z2 * z2)
	c0 := c[0] + float64(z*c[1])
	c2 := c[2] + float64(z*c[3])
	c4 := c[4] + float64(z*c[5])
	c6 := c[6] + float64(z*c[7])
	c8 := c[8] + float64(z*c[9])
	c10 := c[10] + float64(z*c[11])
	c0 += float64(c2 * z2)
	c4 += float64(c6 * z2)
	c8 += float64(z2 * c10)
	c0 += float64(z4 * (c4 + float64(z4*c8)))
	return c0
}

var acosf_b = [16]float64{0x1.fffffffd9ccb8p-1, 0x1.5555c94838007p-3, 0x1.32ded4b7c20fap-4, 0x1.8566df703309ep-5,
	-0x1.980c959bec9a3p-6, 0x1.56fbb04998344p-1, -0x1.403d8e4c49f52p+2, 0x1.b06c3e9f311eap+4,
	-0x1.9ea97c4e2c21fp+6, 0x1.200b8261cc61bp+8, -0x1.2274c2799a5c7p+9, 0x1.a558a59cc19d3p+9,
	-0x1.aca4b6a529ffp+9, 0x1.228744703f813p+9, -0x1.d7dbb0b322228p+7, 0x1.5c2018c0c0105p+5,
}

var acosf_c0 = [12]float64{0x1.555555555529cp-3, 0x1.333333337e0ddp-4, 0x1.6db6db3b4465ep-5, 0x1.f1c72e13ac306p-6,
	0x1.6e89cebe06bc4p-6, 0x1.1c6dcf5289094p-6, 0x1.c6dbbcc7c6315p-7, 0x1.8f8dc2615e996p-7,
	0x1.a5833b7bf15e8p-8, 0x1.43f44ace1665cp-6, -0x1.0fb17df881c73p-6, 0x1.07520c026b2d6p-5,
}

var acosf_c1 = [12]float64{0x1.6a09e667f3bcbp+0, 0x1.e2b7dddff2db9p-4, 0x1.b27247ab42dbcp-6, 0x1.02995cc4e0744p-7,
	0x1.5ffb0276ec8eap-9, 0x1.033885a928decp-10, 0x1.911f2be23f8c7p-12, 0x1.4c3c55d2437fdp-13,
	0x1.af477e1d7b461p-15, 0x1.abd6bdff67dcbp-15, -0x1.1717e86d0fa28p-16, 0x1.6ff526de46023p-16,
}

// Acosf is cr_acosf: the arc-cosine of x, correctly rounded.
func Acosf(x float32) float32 {
	const pi2 = 0x1.921fb54442d18p+0 // approximates pi/2
	o := [...]float64{0, 0x1.921fb54442d18p+1}
	xs := float64(x)
	var r float64
	t := math.Float32bits(x)
	ax := t << 1
	if ax >= 0x7f<<24 {
		return acosf_as_special(x)
	}
	if ax < 0x7ec2a1dc { // |x| < 0x1.c2a1dcp-1
		/* avoid spurious underflow */
		if ax < 0x40000000 { // |x| < 2^-63
			var pi2h, pi2l float32 = 0x1.921fb6p+0, -0x1.777a5cp-25
			return volatile32(pi2h) + pi2l
		}
		b := &acosf_b
		z := xs
		z2 := float64(z * z)
		z4 := float64(z2 * z2)
		z8 := float64(z4 * z4)
		z16 := float64(z8 * z8)
		p0 := (b[0] + float64(z2*b[1])) + float64(z4*(b[2]+float64(z2*b[3])))
		p1 := (b[4] + float64(z2*b[5])) + float64(z4*(b[6]+float64(z2*b[7])))
		p2 := (b[8] + float64(z2*b[9])) + float64(z4*(b[10]+float64(z2*b[11])))
		p3 := (b[12] + float64(z2*b[13])) + float64(z4*(b[14]+float64(z2*b[15])))
		r = float64(z * ((p0 + float64(z8*p1)) + float64(z16*(p2+float64(z8*p3)))))
		ub := float32(0x1.921fb54574191p+0 - r)
		lb := float32(0x1.921fb543118ap+0 - r)
		if ub == lb {
			return ub
		}
	}
	// accurate path
	if ax < 0x7e<<24 {
		if t == 0x328885a3 {
			return volatile32(0x1.921fb6p+0) + 0x1p-25
		}
		if t == 0x39826222 {
			return volatile32(0x1.920f6ap+0) + 0x1p-25
		}
		x2 := float64(xs * xs)
		r = (pi2 - xs) - float64(float64(xs*x2)*acosf_poly12(x2, &acosf_c0))
	} else {
		bx := math.Abs(xs)
		z := 1.0 - bx
		s := math.Copysign(math.Sqrt(z), xs)
		r = o[t>>31] + float64(s*acosf_poly12(z, &acosf_c1))
	}
	return float32(r)
}
