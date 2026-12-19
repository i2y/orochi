// Translation of src/binary32/atan2/atan2f.c of CORE-MATH (doc.go).
//
// Correctly-rounded arctangent function of two binary32 values.
//
// Copyright (c) 2022-2026 Alexei Sibidanov <sibid@uvic.ca> and Paul Zimmermann.
//
// This file is part of the CORE-MATH project
// (https://core-math.gitlabpages.inria.fr/), distributed under the MIT license
// in LICENSE.

package coremath

import "math"

func atan2f_fasttwosum(x, y float64) (s, e float64) {
	s = x + y
	z := s - x
	e = y - z
	return s, e
}

func atan2f_fastsum(xh, xl, yh, yl float64) (sh, e float64) {
	sh, sl := atan2f_fasttwosum(xh, yh)
	e = (xl + yl) + sl
	return sh, e
}

func atan2f_muldd(xh, xl, ch, cl float64) (ahhh, l float64) {
	ahhh = float64(ch * xh)
	l = (float64(ch*xl) + float64(cl*xh)) + math.FMA(ch, xh, -ahhh)
	return ahhh, l
}

func atan2f_polydd(xh, xl float64, n int, c *[40][2]float64) (ch, l float64) {
	i := n - 1
	ch, cl := c[i][0], c[i][1]
	for i--; i >= 0; i-- {
		ch, cl = atan2f_muldd(xh, xl, ch, cl)
		ch, cl = atan2f_fastsum(c[i][0], c[i][1], ch, cl)
	}
	return ch, cl
}

/* for y/x tiny, use Taylor approximation z - z^3/3 where z=y/x */
func atan2f_cr_atan2f_tiny(y, x float32) float32 {
	dy, dx := float64(y), float64(x)
	z := dy / dx
	e := math.FMA(-z, dx, dy)
	/* z * x + e = y thus y/x = z + e/x */
	const c = -0x1.5555555555555p-2 /* -1/3 rounded to nearest */
	zz := float64(z * z)
	cz := float64(c * z)
	e = e/dx + float64(cz*zz)
	t := math.Float64bits(z)
	if t&0xfffffff == 0 { /* boundary case */
		/* If z and e are of same sign (resp. of different signs), we increase
		   (resp. decrease) the significant of t by 1 to avoid a double-rounding
		   issue when rounding t.f to binary32. */
		if float64(z*e) > 0 {
			t++
		} else {
			t--
		}
	}
	return float32(math.Float64frombits(t))
}

var atan2f_cn = [...]float64{0x1p+0, 0x1.40e0698f94c35p+1, 0x1.248c5da347f0dp+1, 0x1.d873386572976p-1, 0x1.46fa40b20f1dp-3,
	0x1.33f5e041eed0fp-7, 0x1.546bbf28667c5p-14,
}

var atan2f_cd = [...]float64{0x1p+0, 0x1.6b8b143a3f6dap+1, 0x1.8421201d18ed5p+1, 0x1.8221d086914ebp+0, 0x1.670657e3a07bap-2,
	0x1.0f4951fd1e72dp-5, 0x1.b3874b8798286p-11,
}

var atan2f_m = [...]float64{0, 1}

const (
	atan2f_pi   = 0x1.921fb54442d18p+1
	atan2f_pi2  = 0x1.921fb54442d18p+0
	atan2f_pi2l = 0x1.1a62633145c07p-54
)

var atan2f_off = [...]float64{0.0, atan2f_pi2, atan2f_pi, atan2f_pi2, math.Copysign(0, -1), -atan2f_pi2, -atan2f_pi, -atan2f_pi2}

var atan2f_offl = [...]float64{0.0, atan2f_pi2l, 0x1.1a62633145c07p-53, atan2f_pi2l, math.Copysign(0, -1), -atan2f_pi2l, -0x1.1a62633145c07p-53, -atan2f_pi2l}

var atan2f_sgn = [...]float64{1, -1}

var atan2f_c = [...][2]float64{
	{0x1p+0, -0x1.f54b39202367p-108}, {-0x1.5555555555555p-2, -0x1.5555555553c5bp-56},
	{0x1.999999999999ap-3, -0x1.999999a03b7b1p-57}, {-0x1.2492492492492p-3, -0x1.249243845da75p-57},
	{0x1.c71c71c71c71cp-4, 0x1.c71758a0994cfp-58}, {-0x1.745d1745d1746p-4, 0x1.773a136088f0cp-59},
	{0x1.3b13b13b13b14p-4, -0x1.80e1a68002b5ap-58}, {-0x1.111111111110fp-4, 0x1.509ec760b1712p-58},
	{0x1.e1e1e1e1e1d9fp-5, 0x1.ac329985f21c6p-59}, {-0x1.af286bca1a4fbp-5, -0x1.733f50c077ddap-59},
	{0x1.861861860df4bp-5, -0x1.e3d7be4c4f7efp-59}, {-0x1.642c8590271acp-5, -0x1.f507c4cd57f3dp-59},
	{0x1.47ae1474e5e95p-5, -0x1.2a2236f400b31p-63}, {-0x1.2f684ba2df0d2p-5, 0x1.c8917e625652ep-60},
	{0x1.1a7b9462444aep-5, 0x1.9f014770ba99ap-59}, {-0x1.08420542dfdf2p-5, -0x1.269b5b87ea3c6p-60},
	{0x1.f07b9d85e9e7ap-6, -0x1.382cb6d9e62aap-63}, {-0x1.d41abbafee9bcp-6, -0x1.e34acb821089ap-60},
	{0x1.bac495a191284p-6, 0x1.71c573cb85acp-60}, {-0x1.a3f05da330b5cp-6, 0x1.89f376cc690d7p-60},
	{0x1.8f0f71dd71f45p-6, 0x1.d9ec721225064p-61}, {-0x1.7b649e65046fbp-6, -0x1.8fdde9c5935eap-61},
	{0x1.67ccaafe6a94ep-6, 0x1.01ecd1b84b532p-61}, {-0x1.528df69730b57p-6, -0x1.d8251501b2b7p-60},
	{0x1.396309aafbd36p-6, 0x1.8bbcce2773e0cp-60}, {-0x1.19fe2fc6ddc6ap-6, -0x1.c40d6f4eeee8bp-61},
	{0x1.e624313891fc1p-7, 0x1.20cc7590c1a1ep-64}, {-0x1.8af3578592d2fp-7, 0x1.de3b15c37f067p-64},
	{0x1.296bd710c7f77p-7, 0x1.5c3e4434f420fp-61}, {-0x1.98784ba29866cp-8, 0x1.3a6200b2f6dc8p-62},
	{0x1.f768a067c89a6p-9, -0x1.ac1c06c977a74p-64}, {-0x1.11f0c2a247746p-9, 0x1.d551cfc3d45bdp-65},
	{0x1.02e03a233033dp-10, -0x1.23564e0d06dbp-69}, {-0x1.a0dc69bc309bfp-12, 0x1.f756430f06439p-72},
	{0x1.177dfa90ec884p-13, -0x1.db3bfc5776783p-67}, {-0x1.2ef944b87e2d2p-15, 0x1.19318d105a999p-71},
	{0x1.fd49cf4251e6ep-18, -0x1.3bf24affec5adp-72}, {-0x1.36fab0b722d3ap-20, 0x1.f3a497841e34ap-75},
	{0x1.ea66b8828c9d9p-24, -0x1.7fefc41e5a088p-79}, {-0x1.767ab6da14ccfp-28, 0x1.418403c6477f4p-84},
}

// Atan2f is cr_atan2f: the angle of the point (x, y), correctly rounded.
func Atan2f(y, x float32) float32 {
	ux, uy := math.Float32bits(x), math.Float32bits(y)
	ax, ay := ux&(^uint32(0)>>1), uy&(^uint32(0)>>1)
	if ay >= 0xff<<23 || ax >= 0xff<<23 { // x or y is nan or inf
		/* we use x+y below so that the invalid exception is set
		   for (x,y) = (qnan,snan) or (snan,qnan) */
		if ay > 0xff<<23 {
			return x + y // case y nan
		}
		if ax > 0xff<<23 {
			return x + y // case x nan
		}
		yinf, xinf := ay == 0xff<<23, ax == 0xff<<23
		if yinf && xinf {
			if ux>>31 != 0 {
				return float32(float64(0x1.2d97c7f3321d2p+1 * atan2f_sgn[uy>>31])) // +/-3pi/4
			}
			return float32(float64(0x1.921fb54442d18p-1 * atan2f_sgn[uy>>31])) // +/-pi/4
		}
		if xinf {
			if ux>>31 != 0 {
				return float32(float64(atan2f_pi * atan2f_sgn[uy>>31]))
			}
			return float32(float64(0.0 * atan2f_sgn[uy>>31]))
		}
		if yinf {
			return float32(float64(atan2f_pi2 * atan2f_sgn[uy>>31]))
		}
	}
	if ay == 0 {
		if ax == 0 {
			i := (uy>>31)*4 + (ux>>31)*2
			if ux>>31 != 0 {
				return float32(atan2f_off[i] + atan2f_offl[i])
			}
			return float32(atan2f_off[i])
		}
		if ux>>31 == 0 {
			return float32(float64(0.0 * atan2f_sgn[uy>>31]))
		}
	}
	var gt uint32
	if ay > ax {
		gt = 1
	}
	i := (uy>>31)*4 + (ux>>31)*2 + gt

	zx, zy := float64(x), float64(y)
	z := (float64(atan2f_m[gt]*zx) + float64(atan2f_m[1-gt]*zy)) / (float64(atan2f_m[gt]*zy) + float64(atan2f_m[1-gt]*zx))
	// z = x/y if |y| > |x|, and z = y/x otherwise
	var r float64
	d := int32(ax) - int32(ay)
	if d < 27<<23 && d > -(27<<23) {
		z2 := float64(z * z)
		z4 := float64(z2 * z2)
		z8 := float64(z4 * z4)
		/* z2 cannot underflow, since for |y|=0x1p-149 and |x|=0x1.fffffep+127
		   we get |z| > 2^-277 thus z2 > 2^-554, but z4 and z8 might underflow,
		   which might give spurious underflow exceptions. */
		cn, cd := &atan2f_cn, &atan2f_cd
		cn0 := cn[0] + float64(z2*cn[1])
		cn2 := cn[2] + float64(z2*cn[3])
		cn4 := cn[4] + float64(z2*cn[5])
		cn6 := cn[6]
		cn0 += float64(z4 * cn2)
		cn4 += float64(z4 * cn6)
		cn0 += float64(z8 * cn4)
		cd0 := cd[0] + float64(z2*cd[1])
		cd2 := cd[2] + float64(z2*cd[3])
		cd4 := cd[4] + float64(z2*cd[5])
		cd6 := cd[6]
		cd0 += float64(z4 * cd2)
		cd4 += float64(z4 * cd6)
		cd0 += float64(z8 * cd4)
		r = cn0 / cd0
	} else {
		r = 1
	}
	z = float64(z * atan2f_sgn[gt])
	r = float64(z*r) + atan2f_off[i]
	if (math.Float64bits(r)+8)&0xfffffff <= 16 {
		/* check tiny y/x */
		if ay < ax && (ax-ay)>>23 >= 25 {
			return atan2f_cr_atan2f_tiny(y, x)
		}
		var zh, zl float64
		if gt == 0 {
			zh = zy / zx
			zl = math.FMA(zh, -zx, zy) / zx
		} else {
			zh = zx / zy
			zl = math.FMA(zh, -zy, zx) / zy
		}
		z2h, z2l := atan2f_muldd(zh, zl, zh, zl)
		ph, pl := atan2f_polydd(z2h, z2l, 40, &atan2f_c)
		zh = float64(zh * atan2f_sgn[gt])
		zl = float64(zl * atan2f_sgn[gt])
		ph, pl = atan2f_muldd(zh, zl, ph, pl)
		sh := ph + atan2f_off[i]
		sl := ((atan2f_off[i] - sh) + ph) + pl + atan2f_offl[i]
		sh, sl = atan2f_fasttwosum(sh, sl)
		th := math.Float64bits(sh)
		if sh+float64(sh*0x1p-60) == sh-float64(sh*0x1p-60) {
			if float64(sh*sl) < 0 {
				if th&0xfffffff == 0 {
					th--
				}
			}
			if float64(sh*sl) > 0 {
				th |= 1
			}
		}
		r = math.Float64frombits(th)
	}
	return float32(r)
}
