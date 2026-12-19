// Translation of src/binary32/pow/powf.c of CORE-MATH (doc.go).
//
// Correctly-rounded power function for binary32 values.
//
// Copyright (c) 2022-2025 Alexei Sibidanov and Paul Zimmermann
//
// This file is part of the CORE-MATH project
// (https://core-math.gitlabpages.inria.fr/), distributed under the MIT license
// in LICENSE.

package coremath

import (
	"math"
	"math/bits"
)

// roundeven_finite is __builtin_roundeven, math.RoundToEven.

func powf_is_signalingf(x float32) bool {
	u := math.Float32bits(x)
	// To keep the following comparison simple, toggle the quiet/signaling bit,
	// so that it is set for sNaNs. This is inverse to IEEE 754-2008 (as well as
	// common practice for IEEE 754-1985).
	u ^= 0x00400000
	// We have to compare for greater (instead of greater or equal), because x's
	// significand being all-zero designates infinity not NaN.
	return (u & 0x7fffffff) > 0x7fc00000
}

func powf_muldd(xh, xl, ch, cl float64) (float64, float64) {
	ahlh, alhh, ahhh := float64(ch*xl), float64(cl*xh), float64(ch*xh)
	ahhl := math.FMA(ch, xh, -ahhh)
	ahhl += alhh + ahlh
	ch = ahhh + ahhl
	l := (ahhh - ch) + ahhl
	return ch, l
}

func powf_mulddd(xh, xl, ch float64) (float64, float64) {
	ahlh, ahhh := float64(ch*xl), float64(ch*xh)
	ahhl := math.FMA(ch, xh, -ahhh)
	ahhl += ahlh
	ch = ahhh + ahhl
	l := (ahhh - ch) + ahhl
	return ch, l
}

func powf_polydd(xh, xl float64, n int, c [][2]float64) (float64, float64) {
	i := n - 1
	ch, cl := c[i][0], c[i][1]
	for i--; i >= 0; i-- {
		ch, cl = powf_muldd(xh, xl, ch, cl)
		th := ch + c[i][0]
		tl := (c[i][0] - th) + ch
		ch = th
		cl += tl + c[i][1]
	}
	return ch, cl
}

func powf_isint(y0 float32) bool {
	wy := math.Float32bits(y0)
	ey := int((wy>>23)&0xff) - 127
	s := ey + 9
	if ey >= 0 {
		if s >= 32 {
			return true
		}
		return wy<<s == 0
	}
	if wy<<1 == 0 {
		return true
	}
	return false
}

func powf_isodd(y0 float32) bool {
	wy := math.Float32bits(y0)
	ey := int((wy>>23)&0xff) - 127
	s := ey + 9
	odd := false
	if ey >= 0 {
		if s < 32 && wy<<s == 0 {
			odd = (wy>>(32-s))&1 != 0
		}
		if s == 32 {
			odd = wy&1 != 0
		}
	}
	return odd
}

// get_flag and set_flag save and restore the inexact flag (FE_INEXACT, or
// the whole MXCSR on x86), so that an exact result does not raise it. doc.go
// leaves inexact out (CORE_MATH_CHECK_INEXACT is off), so they keep nothing,
// and the other flags are not touched by set_flag in the C either.

func powf_get_flag() int {
	return 0
}

func powf_set_flag(flag int) {
	_ = flag
}

// xmax[y] for 1<=y<=15 is the largest odd m such that m^y fits in 24 bits
var powf_xmax = [...]uint32{0, 0xffffff, 4095, 255, 63, 27, 15, 9,
	7, 5, 5, 3, 3, 3, 3, 3}

// return non-zero if x^y is exact (and exactly representable as a float)
func powf_is_exact(x, y float32) bool {
	// All cases such that x^y might be exact are:
	// (a) |x| = 1
	// (b) y integer, 0 <= y <= 15
	//     (where 15 is the largest integer k such that 3^k fits in 24 bits)
	// (c) y<0: x=1 or (x=2^e and |y|=n*2^-k with 2^k dividing e)
	// (d) y>0: y=n*2^f with -4 <= f <= -1 and 1 <= n <= 15
	// In cases (b)-(d), the low 16 bits of the encoding of y are zero,
	// thus we use that for an early exit test.
	// (For case (c), x=0x1p+1 and y=-0x1.2ap+7, only 16 low bits of the
	// encoding of y are zero.)

	v, w := math.Float32bits(x), math.Float32bits(y)
	if (v<<1) != 0x7f000000 && // |x| <> 1
		(w<<(32-16)) != 0 {
		return false
	}

	if (v << 1) == 0x7f000000 { // |x| = 1
		return true
	}

	if y >= 0 && powf_isint(y) {
		// let x = m*2^e with m an odd integer, x^y is exact when
		// - y = 0 or y = 1
		// - m = 1 or -1 and -149 <= e*y < 128
		// - if |x| is not a power of 2, 2 <= y <= 15 and
		//   m^y should fit in 24 bits
		m := v & 0x7fffff // low 23 bits of significand
		e := int32((v<<1)>>24) - 0x96
		if e >= -149 {
			m |= 0x800000
		} else { // subnormal numbers
			e++
		}
		t := bits.TrailingZeros32(m)
		m = m >> t
		e += int32(t)
		// For normal numbers, we have x = m*2^e.
		if y == 0 || y == 1 {
			return true
		}
		if m == 1 {
			return -149 <= y*float32(e) && y*float32(e) < 128
		}
		// now for y < 0 or 15 < y it cannot be exact
		if y < 0 || 15 < y {
			return false
		}
		// now 2 <= y <= 15
		y_int := int32(y)
		if m > powf_xmax[y_int] {
			return false
		}
		// |x^y| = m^y * 2^(e*y)
		my := uint64(m * m)
		for i := int32(2); i < y_int; i++ {
			my = my * uint64(m)
		}
		// my = m^y
		// orochi: the C counts the bits of m here, not those of my (m^y), so
		// that ez is too small and a result of 2^128 or more may pass the test
		// below; cr_powf calls is_exact only for x^y <= 2^128 (z <= 2048),
		// where the exact results are float32s, so that it does not matter.
		t = 32 - bits.LeadingZeros32(m)
		// 2^(t-1) <= m^y < 2^t thus 2^(e*y + t - 1) <= |x^y| < 2^(e*y + t)
		ez := e*y_int + int32(t)
		if ez <= -149 || 128 < ez {
			return false
		}
		// since m is odd, x^y is an odd multiple of 2^(e*y)
		return e*y_int >= -149
	}

	n := w & 0x7fffff
	f := int32((w<<1)>>24) - 0x96
	if f >= -149 {
		n |= 0x800000
	} else { // subnormal numbers
		f++
	}
	t := bits.TrailingZeros32(n)
	n = n >> t
	f += int32(t)
	// |y| = n*2^f with n odd

	m := v & 0x7fffff
	e := int32((v<<1)>>24) - 0x96
	if e >= -149 {
		m |= 0x800000
	} else { // subnormal numbers
		e++
	}
	t = bits.TrailingZeros32(m)
	m = m >> t
	e += int32(t)
	// |x| = m*2^e with m odd

	// if y < 0, the only cases where x^y might be exact are:
	// * if y = -n*2^f with f >= 0
	// * if y = -n*2^f with f < 0, if x = 2^e with 2^(-f) dividing e
	if y < 0 {
		var ez int32
		if m != 1 {
			return false
		}
		// now x = 2^e
		// orochi: the shifts by f overflow an int32 (undefined in C) only for
		// |e*y| far above 150, which cr_powf does not pass (|z| <= 2400).
		if f >= 0 {
			if e >= 0 {
				ez = -(e << f) * int32(n)
			} else {
				ez = (-e << f) * int32(n)
			}
		} else {
			// y = -n*2^f thus k = -f
			// now e <> 0
			t = bits.TrailingZeros32(uint32(e))
			if -f > int32(t) {
				return false // 2^k does not divide e
			}
			ez = (-e >> (-f)) * int32(n)
		}
		return -149 <= ez && ez < 128
	}

	// now y > 0, y is not a integer, y = n*2^f with n odd and f < 0.
	// Since x^(n*2^f) = (x^(2^f))^n, and n is odd, necessarily
	// x is an exact (2^k)th power with k=-f.
	// This implies x is a square. Since x = m*2^e with m odd,
	// necessarily m is a square, and e is even.
	for ; f != 0; f++ {
		// try to extract a square from m*2^e
		if e&1 != 0 {
			return false
		}
		e = e / 2
		dm := float32(m)
		// __builtin_sqrtf, correctly rounded from the float64 square root
		// (53 >= 2*24 + 2), and __builtin_roundf, exact in float64
		s := float32(math.Round(float64(float32(math.Sqrt(float64(dm))))))
		if s*s != dm {
			return false
		}
		// The above call of sqrtf() might set the inexact flag, but in case
		// it happens, m is not a square, thus x^y cannot be exact.
		m = uint32(s)
	}

	// Now |x^y| = (m*2^e)^n with m, n odd integers
	// now for 15 < n it cannot be exact, unless m=1
	if m > 1 {
		if 15 < n {
			return false
		}
		// now n <= 15
		if m > powf_xmax[n] {
			return false
		}
	}
	// |x^y| = m^n * 2^(e*n) with m odd
	my, n0 := m, n
	for ; n0 > 1; n0-- {
		my = my * m
	}
	// |x^y| = my * 2^(e*n)
	t = 32 - bits.LeadingZeros32(my) // number of significant bits of m^n
	// x^y is an odd multiple of 2^(e*n) thus we should have e*n >= -149,
	// we also have 2^(t-1) <= m^n thus 2^(e*n+t-1) <= |x^y| < 2^(e*n+t)
	// and we need e*n+t <= 128
	return -149 <= e*int32(n) && e*int32(n)+int32(t) <= 128
}

var powf_ix = [...]float64{
	0x1p+0, 0x1.f07c1f07cp-1, 0x1.e1e1e1e1ep-1, 0x1.d41d41d42p-1,
	0x1.c71c71c72p-1, 0x1.bacf914c2p-1, 0x1.af286bca2p-1, 0x1.a41a41a42p-1,
	0x1.99999999ap-1, 0x1.8f9c18f9cp-1, 0x1.861861862p-1, 0x1.7d05f417dp-1,
	0x1.745d1745dp-1, 0x1.6c16c16c1p-1, 0x1.642c8590bp-1, 0x1.5c9882b93p-1,
	0x1.555555555p-1, 0x1.4e5e0a72fp-1, 0x1.47ae147aep-1, 0x1.414141414p-1,
	0x1.3b13b13b1p-1, 0x1.3521cfb2bp-1, 0x1.2f684bda1p-1, 0x1.29e4129e4p-1,
	0x1.249249249p-1, 0x1.1f7047dc1p-1, 0x1.1a7b9611ap-1, 0x1.15b1e5f75p-1,
	0x1.111111111p-1, 0x1.0c9714fbdp-1, 0x1.084210842p-1, 0x1.041041041p-1, 0x1p-1,
}

var powf_lix = [...][2]float64{
	{0x0p+0, 0x0p+0}, {-0x1.6cp-5, 0x1.4b229b87f3f89p-15},
	{-0x1.66p-4, -0x1.fb7d654235799p-15}, {-0x1.08p-3, -0x1.8b119b2c9c87bp-12},
	{-0x1.5cp-3, -0x1.a39fa6533294dp-19}, {-0x1.acp-3, -0x1.ebc5b663dd4b8p-12},
	{-0x1.fcp-3, 0x1.f4a37fe0fa46fp-14}, {-0x1.24p-2, -0x1.01eac33103e6bp-12},
	{-0x1.4ap-2, 0x1.61ed0d15725ep-12}, {-0x1.6ep-2, -0x1.10e6ceb499ba9p-13},
	{-0x1.92p-2, 0x1.115db8ada837dp-12}, {-0x1.b4p-2, -0x1.fafdce266d7aep-12},
	{-0x1.d6p-2, -0x1.d4f80cd19906fp-12}, {-0x1.f8p-2, 0x1.5ea5ccd0a7396p-12},
	{0x1.e8p-2, -0x1.0500d67fe62ebp-13}, {0x1.c8p-2, 0x1.9dc2d41aa4626p-14},
	{0x1.a8p-2, 0x1.ff2e2ff321344p-11}, {0x1.8ap-2, 0x1.130157f4c3a3ep-11},
	{0x1.6cp-2, 0x1.61ed0cad929ccp-11}, {0x1.5p-2, -0x1.2089a632d7949p-11},
	{0x1.32p-2, 0x1.7fdc6dfb2d21ap-11}, {0x1.16p-2, 0x1.380a6c36088f3p-11},
	{0x1.f6p-3, -0x1.3ab7dc7ba81acp-18}, {0x1.cp-3, -0x1.cc2c0061ef1a2p-14},
	{0x1.8ap-3, 0x1.130157c97bbep-12}, {0x1.56p-3, 0x1.ee14ff34c4128p-14},
	{0x1.22p-3, 0x1.b5b854c4fde69p-12}, {0x1.ep-4, 0x1.635d1df7cb0b5p-13},
	{0x1.7ep-4, -0x1.3f6d2636c101ep-13}, {0x1.1cp-4, -0x1.33567f1b193a4p-14},
	{0x1.78p-5, -0x1.8d66c5313a71dp-14}, {0x1.74p-6, 0x1.f7430ee200ep-17}, {0x0p+0, 0x0p+0},
}

var powf_c = [...]float64{0x1.71547652b82fep+0, -0x1.71547652b82fep-1, 0x1.ec709dc3a2d0bp-2, -0x1.71547652bc4a9p-2,
	0x1.2776c441b72ep-2, -0x1.ec709bdf453ecp-3, 0x1.a6406efd4b877p-3, -0x1.717d824a520f7p-3}

var powf_ce = [...]float64{0x1.62e42fefa398bp-5, 0x1.ebfbdff84555ap-11, 0x1.c6b08d4ad86d3p-17,
	0x1.3b2ad1b1716a2p-23, 0x1.5d7472718ce9dp-30, 0x1.4a1d7f457ac56p-37}

var powf_tb = [...]float64{0x1p+0, 0x1.0b5586cf9890fp+0, 0x1.172b83c7d517bp+0, 0x1.2387a6e756238p+0,
	0x1.306fe0a31b715p+0, 0x1.3dea64c123422p+0, 0x1.4bfdad5362a27p+0, 0x1.5ab07dd485429p+0,
	0x1.6a09e667f3bcdp+0, 0x1.7a11473eb0187p+0, 0x1.8ace5422aa0dbp+0, 0x1.9c49182a3f09p+0,
	0x1.ae89f995ad3adp+0, 0x1.c199bdd85529cp+0, 0x1.d5818dcfba487p+0, 0x1.ea4afa2a490dap+0}

// powf_fabsf is __builtin_fabsf.
func powf_fabsf(x float32) float32 {
	return math.Float32frombits(math.Float32bits(x) &^ (1 << 31))
}

// powf_copysignf is __builtin_copysignf.
func powf_copysignf(x, y float32) float32 {
	return math.Float32frombits(math.Float32bits(x)&^(1<<31) | math.Float32bits(y)&(1<<31))
}

// Powf is cr_powf: x**y, correctly rounded. The static tables of cr_powf are
// powf_ix, powf_lix, powf_c, powf_ce and powf_tb.
func Powf(x0, y0 float32) float32 {
	flag := powf_get_flag() // volatile FLAG_T in the C
	x, y := float64(x0), float64(y0)
	tx, ty := math.Float64bits(x), math.Float64bits(y)
	xsgn := 0
	if tx<<1 == 0x3ff<<53 { // |x|=1
		if tx>>63 != 0 { // x=-1
			if (ty << 1) > 0x7ff<<53 {
				return y0 + y0 // y=nan
			}
			if powf_isint(y0) {
				if powf_isodd(y0) {
					return x0
				}
				return -x0
			}
			return float32((x - x) / (x - x)) // NaN /  (-1)^y for non-integer y, should raise 'Invalid operation' exception.
		}
		if powf_is_signalingf(y0) { // 1^y = 1 except for y = sNaN
			return x0 + y0
		}
		return x0
	}
	if ty<<1 == 0 {
		if powf_is_signalingf(x0) { // x^0 = 1 except for x = sNaN
			return x0 + y0
		}
		return 1.0
	}
	if ty == (0x3ff << 52) {
		if powf_is_signalingf(x0) { // x^1 = x except for x = sNaN
			return x0 + y0
		}
		return x0
	}
	if (ty << 1) >= 0x7ff<<53 { // y=Inf/NaN
		// the case |x|=1 was already checked above
		if (tx << 1) > 0x7ff<<53 {
			return x0 + y0 // x=NaN
		}
		if (ty << 1) == 0x7ff<<53 {
			if ((tx << 1) < (0x3ff << 53)) != (ty>>63 != 0) {
				return 0
			} else {
				return float32(math.Inf(1))
			}
		}
		return x0 + y0
	}
	if tx >= 0x7ff<<52 { // x is Inf, NaN or less than 0
		if (tx << 1) == 0x7ff<<53 { // x is +Inf or -Inf
			if !powf_isodd(y0) {
				x0 = powf_fabsf(x0)
			}
			if ty>>63 != 0 {
				return 1 / x0
			} else {
				return x0
			}
		}
		if (tx << 1) > 0x7ff<<53 {
			return x0 + x0 // x is NaN
		}
		if tx > 0x7ff<<52 { // x <= 0
			xsgn = 1
			if !powf_isint(y0) && x != 0 {
				return float32((x - x) / (x - x)) // NaN, should raise 'Invalid operation' exception.
			}
		}
	}
	if tx<<1 == 0 { // x=+0 or -0
		if ty>>63 != 0 { // y < 0
			if powf_isodd(y0) {
				return 1.0 / powf_copysignf(0.0, x0)
			} else {
				return 1.0 / volatile32(0.0)
			}
		} else { // y > 0
			if powf_isodd(y0) {
				return float32(powf_copysignf(1.0, x0) * 0.0)
			} else {
				return 0.0
			}
		}
	}
	m := tx & (^uint64(0) >> 12)
	e := int((tx>>52)&0x7ff) - 0x3ff
	j := int((m + (1 << (52 - 6))) >> (52 - 5))
	k := 0
	if j > 13 {
		k = 1
	}
	e += k
	xd := math.Float64frombits(m | 0x3ff<<52)
	z := math.FMA(xd, powf_ix[j], -1.0)
	z2 := float64(z * z)
	z4 := float64(z2 * z2)
	c6 := powf_c[6] + float64(z*powf_c[7])
	c4 := powf_c[4] + float64(z*powf_c[5])
	c2 := powf_c[2] + float64(z*powf_c[3])
	c0 := powf_c[0] + float64(z*powf_c[1])
	c0 += float64(z2 * c2)
	c4 += float64(z2 * c6)
	c0 += float64(z4 * c4)
	l := float64(z*c0) - powf_lix[j][1]
	y = float64(y * 16)
	zt := float64((float64(e) - powf_lix[j][0]) * y)
	z = float64(l*y) + zt
	if z > 2048 {
		if powf_isodd(y0) {
			return float32(powf_copysignf(0x1p127, x0) * 0x1p127)
		} else {
			return float32(volatile32(0x1p127) * 0x1p127)
		}
	}
	if z < -2400 {
		if powf_isodd(y0) {
			return float32(powf_copysignf(0x1p-126, x0) * 0x1p-126)
		} else {
			// Warning: the expression 0x1p-126f*0x1p-126f should be evaluated
			// at run time, with the current rounding mode, and not constant folded
			// at compile time. See the comment about -frounding-math in README.
			return float32(volatile32(0x1p-126) * 0x1p-126)
		}
	}
	if math.Abs(z) < 0x1p-26 {
		return float32(1.0 + z)
	}
	ia := math.Floor(z)
	h := math.FMA(l, y, zt-ia)
	il := int64(ia)
	jl := il & 0xf
	el := il - jl
	el >>= 4
	s := powf_tb[jl]
	su := math.Float64frombits(uint64(el+0x3ff) << 52)
	s = float64(s * su)
	h2 := float64(h * h)
	c0 = powf_ce[0] + float64(h*powf_ce[1])
	c2 = powf_ce[2] + float64(h*powf_ce[3])
	c4 = powf_ce[4] + float64(h*powf_ce[5])
	c0 += float64(h2 * (c2 + float64(h2*c4)))
	w := float64(s * h)
	rr := s + float64(w*c0)
	// with off=467, fails for x,y=0x1.fd12b4p-1,-0x1.d0b058p+13 and RNDZ
	off := uint64(468)
	if ((math.Float64bits(rr) + off) & 0xfffffff) <= 2*off {
		return powf_as_powf_accurate2(x0, y0, powf_is_exact(x0, y0), flag)
	}
	if xsgn != 0 && powf_isodd(y0) {
		rr = -rr
	}
	res := float32(rr)
	return res
}

// The static tables of as_powf_accurate2: o, ch and ce, with the prefix
// powf_acc_, as cr_powf has a table ce too.
var powf_acc_o = [...]float64{1, 2}

var powf_acc_ch = [...][2]float64{{0x1.71547652b82fep+1, 0x1.777d0ffda2b89p-55}, {0x1.ec709dc3a03fdp-1, 0x1.d27f04ff73b3ap-55},
	{0x1.2776c50ef9bfep-1, 0x1.e4b514251d0ecp-55}, {0x1.a61762a7aded9p-2, 0x1.de632dc7f6998p-57},
	{0x1.484b13d7c02aep-2, 0x1.a320ec342ddb3p-56}, {0x1.0c9a84993fd48p-2, -0x1.e6425ce9a74a4p-57},
	{0x1.c68f568d8beafp-3, -0x1.03a175487feabp-57}, {0x1.89f3b14657dfbp-3, 0x1.f04a3acf0bcf7p-57},
	{0x1.5b9ad2f2d12ap-3, -0x1.68fdff6815a6fp-58}, {0x1.3702165b88acbp-3, 0x1.45b052ace6c8ep-60},
	{0x1.1998f60f2f005p-3, -0x1.79a94f62fb524p-57}, {0x1.f9bc428e30809p-4, -0x1.51f063387e47p-59},
	{0x1.1ac0ab871296ap-3, 0x1.2ba6a2e1a625bp-57},
}

var powf_acc_ce = [...][2]float64{{0x1p+0, 0x1.f7d70599926c4p-98}, {0x1.62e42fefa39efp-1, 0x1.abc9e3b39856bp-56},
	{0x1.ebfbdff82c58fp-3, -0x1.5e43a540c283dp-57}, {0x1.c6b08d704a0cp-5, -0x1.d3316277451e6p-59},
	{0x1.3b2ab6fba4e77p-7, 0x1.4e66003ba7f85p-62}, {0x1.5d87fe78a6731p-10, 0x1.07183d46a9697p-66},
	{0x1.430912f86c787p-13, 0x1.bc81afca4c93p-67}, {0x1.ffcbfc588b0c7p-17, -0x1.e63f6f0116f4cp-71},
	{0x1.62c0223a5c826p-20, -0x1.30542d98ea4a5p-74}, {0x1.b5253d395e7c6p-24, -0x1.9285a132ce05ep-80},
	{0x1.e4cf5158b7b01p-28, -0x1.9ac1facae1b88p-83}, {0x1.e8cac7351a7a8p-32, -0x1.4fb82adebd76bp-91},
	{0x1.c3bd65182746dp-36, 0x1.84ad0689d30ep-91}, {0x1.8161931d765c3p-40, -0x1.254c6535279cep-95},
	{0x1.314943a26c9e2p-44, -0x1.f4f2fdc14fb82p-98}, {0x1.c36e53b459602p-49, 0x1.f0d06a5a63c41p-103},
	{0x1.397637b3876a4p-53, -0x1.5632c551ae458p-107}, {0x1.98fbfefdddb51p-58, -0x1.fd134923d52b4p-115}}

// when is_exact is non-zero, flag is the original inexact flag
func powf_as_powf_accurate2(x0, y0 float32, is_exact bool, flag int) float32 {
	x, y := float64(x0), float64(y0)
	t := math.Float64bits(x)
	e := int((t>>52)&0x7ff) - 0x3ff
	xsgn := t >> 63
	t &= ^uint64(0) >> 12
	k := 0
	if t > 0x6a09e667f3bcd {
		k = 1
	}
	e += k
	t |= 0x3ff << 52
	x = math.Float64frombits(t)
	xm, xp := x-powf_acc_o[k], x+powf_acc_o[k]
	zh := xm / xp
	zl := math.FMA(zh, -xp, xm) / xp
	z2h, z2l := powf_muldd(zh, zl, zh, zl)
	z2h, z2l = powf_polydd(z2h, z2l, 13, powf_acc_ch[:])
	zh, zl = powf_muldd(zh, zl, z2h, z2l)
	zh, zl = powf_mulddd(zh, zl, y)
	ey := float64(float64(e) * y)
	eh := ey + zh
	el := ((ey - eh) + zh) + zl
	ee := math.RoundToEven(eh)
	eh -= ee
	eh, el = powf_polydd(eh, el, 18, powf_acc_ce[:])
	r := math.Float64frombits(uint64(0x3ff+int64(ee)) << 52)
	ll, lh := el, math.Float64bits(eh)
	if (!is_exact && (lh&0xfffffff) == 0) || (is_exact && ((lh+1)&0xfffffff) <= 2) {
		if math.Abs(ll) > 0x1p-91 {
			if el < 0 {
				lh--
				eh = math.Float64frombits(lh)
			} else {
				lh++
				eh = math.Float64frombits(lh)
			}
		}
	}
	eh = float64(eh * r)
	if xsgn != 0 && powf_isodd(y0) {
		eh = -eh
	}
	res := float32(eh)
	if is_exact {
		powf_set_flag(flag)
	}
	return res
}
