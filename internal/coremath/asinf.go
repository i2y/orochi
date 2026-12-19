// Translation of src/binary32/asin/asinf.c of CORE-MATH (doc.go).
//
// Correctly-rounded arc-sine function for binary32 value.
//
// Copyright (c) 2023 Alexei Sibidanov.
//
// This file is part of the CORE-MATH project
// (https://core-math.gitlabpages.inria.fr/), distributed under the MIT license
// in LICENSE.

package coremath

import "math"

//go:noinline
func asinf_as_special(x float32) float32 {
	t := math.Float32bits(x)
	ax := t << 1
	if ax > uint32(0xff)<<24 {
		return x + x // nan
	}
	return volatile32(0.0) / volatile32(0.0) // to raise FE_INVALID
}

func asinf_poly12(z float64, c *[12]float64) float64 {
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

// asinf_copysign is copysignf.
func asinf_copysign(x, y float32) float32 {
	return math.Float32frombits(math.Float32bits(x)&^(1<<31) | math.Float32bits(y)&(1<<31))
}

var asinf_b = [16]float64{0x1.0000000000005p+0, 0x1.55557aeca105dp-3, 0x1.3314ec3db7d12p-4, 0x1.775738a5a6f92p-5,
	0x1.5d5f7ce1c8538p-8, 0x1.605c6d58740fp-2, -0x1.5728b732d73c6p+1, 0x1.f152170f151ebp+3,
	-0x1.f962ea3ca992ep+5, 0x1.71971e17375ap+7, -0x1.860512b4ba23p+8, 0x1.26a3b8d4bdb14p+9,
	-0x1.36f2ea5698b51p+9, 0x1.b3d722aebfa2ep+8, -0x1.6cf89703b1289p+7, 0x1.1518af6a65e2dp+5,
}

var asinf_c0 = [12]float64{0x1.555555555529cp-3, 0x1.333333337e0ddp-4, 0x1.6db6db3b4465ep-5, 0x1.f1c72e13ac306p-6,
	0x1.6e89cebe06bc4p-6, 0x1.1c6dcf5289094p-6, 0x1.c6dbbcc7c6315p-7, 0x1.8f8dc2615e996p-7,
	0x1.a5833b7bf15e8p-8, 0x1.43f44ace1665cp-6, -0x1.0fb17df881c73p-6, 0x1.07520c026b2d6p-5,
}

var asinf_c1 = [12]float64{0x1.6a09e667f3bcbp+0, 0x1.e2b7dddff2db9p-4, 0x1.b27247ab42dbcp-6, 0x1.02995cc4e0744p-7,
	0x1.5ffb0276ec8eap-9, 0x1.033885a928decp-10, 0x1.911f2be23f8c7p-12, 0x1.4c3c55d2437fdp-13,
	0x1.af477e1d7b461p-15, 0x1.abd6bdff67dcbp-15, -0x1.1717e86d0fa28p-16, 0x1.6ff526de46023p-16,
}

// Asinf is cr_asinf: the arc-sine of x, correctly rounded.
func Asinf(x float32) float32 {
	const pi2 = 0x1.921fb54442d18p+0
	xs := float64(x)
	var r float64
	t := math.Float32bits(x)
	ax := t << 1
	if ax > 0x7f<<24 {
		return asinf_as_special(x)
	}
	if ax < 0x7ec29000 { // |x| < 0x1.7d83a6p+0
		if ax < 115<<24 { // |x| < 0x1p-12
			return fmaf32(x, 0x1p-25, x)
		}
		b := &asinf_b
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
		ub := float32(r)
		lb := float32(r - float64(z*0x1.efa8ebp-31))
		if ub == lb {
			return ub
		}
	}
	if ax < 0x7e<<24 {
		z := xs
		z2 := float64(z * z)
		c0 := asinf_poly12(z2, &asinf_c0)
		r = z + float64(float64(z*z2)*c0)
	} else {
		if ax == 0x7e55688a {
			return asinf_copysign(0x1.75b8a2p-1, x) + asinf_copysign(0x1p-26, x)
		}
		if ax == 0x7e107434 {
			return asinf_copysign(0x1.1f4b64p-1, x) + asinf_copysign(0x1p-26, x)
		}
		bx := math.Abs(xs)
		z := 1.0 - bx
		s := math.Sqrt(z)
		r = pi2 - float64(s*asinf_poly12(z, &asinf_c1))
		r = math.Copysign(r, xs)
	}
	return float32(r)
}
