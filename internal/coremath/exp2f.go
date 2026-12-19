// Translation of src/binary32/exp2/exp2f.c of CORE-MATH (doc.go).
//
// Correctly-rounded 2^x function for binary32 value.
//
// Copyright (c) 2023-2025 Alexei Sibidanov.
//
// This file is part of the CORE-MATH project
// (https://core-math.gitlabpages.inria.fr/), distributed under the MIT license
// in LICENSE.

package coremath

import "math"

// exp2f_as_special deals with x=nan, x < -149 and x >= 128.
func exp2f_as_special(x float32) float32 {
	tu := math.Float32bits(x)
	ux := tu << 1
	if ux >= 0xff<<24 { // x is inf or nan
		if ux > 0xff<<24 {
			return x + x // x = nan
		}
		ir := [...]float32{float32(math.Inf(1)), 0.0}
		return ir[tu>>31] // x = +-inf
	}
	if tu >= 0xc3150000 { // x < -149
		z := float64(x)
		y := 0x1p-149 + float64((z+149)*0x1p-150)
		y = math.Max(y, 0x1p-151)
		r := float32(y)
		return r
	}
	// now x >= 128
	r := float32(volatile32(0x1p127) * volatile32(0x1p127))
	return r
}

var exp2f_tb = [...]float64{
	0x1.0000000000000p+0, 0x1.02c9a3e778061p+0, 0x1.059b0d3158574p+0, 0x1.0874518759bc8p+0,
	0x1.0b5586cf9890fp+0, 0x1.0e3ec32d3d1a2p+0, 0x1.11301d0125b51p+0, 0x1.1429aaea92de0p+0,
	0x1.172b83c7d517bp+0, 0x1.1a35beb6fcb75p+0, 0x1.1d4873168b9aap+0, 0x1.2063b88628cd6p+0,
	0x1.2387a6e756238p+0, 0x1.26b4565e27cddp+0, 0x1.29e9df51fdee1p+0, 0x1.2d285a6e4030bp+0,
	0x1.306fe0a31b715p+0, 0x1.33c08b26416ffp+0, 0x1.371a7373aa9cbp+0, 0x1.3a7db34e59ff7p+0,
	0x1.3dea64c123422p+0, 0x1.4160a21f72e2ap+0, 0x1.44e086061892dp+0, 0x1.486a2b5c13cd0p+0,
	0x1.4bfdad5362a27p+0, 0x1.4f9b2769d2ca7p+0, 0x1.5342b569d4f82p+0, 0x1.56f4736b527dap+0,
	0x1.5ab07dd485429p+0, 0x1.5e76f15ad2148p+0, 0x1.6247eb03a5585p+0, 0x1.6623882552225p+0,
	0x1.6a09e667f3bcdp+0, 0x1.6dfb23c651a2fp+0, 0x1.71f75e8ec5f74p+0, 0x1.75feb564267c9p+0,
	0x1.7a11473eb0187p+0, 0x1.7e2f336cf4e62p+0, 0x1.82589994cce13p+0, 0x1.868d99b4492edp+0,
	0x1.8ace5422aa0dbp+0, 0x1.8f1ae99157736p+0, 0x1.93737b0cdc5e5p+0, 0x1.97d829fde4e50p+0,
	0x1.9c49182a3f090p+0, 0x1.a0c667b5de565p+0, 0x1.a5503b23e255dp+0, 0x1.a9e6b5579fdbfp+0,
	0x1.ae89f995ad3adp+0, 0x1.b33a2b84f15fbp+0, 0x1.b7f76f2fb5e47p+0, 0x1.bcc1e904bc1d2p+0,
	0x1.c199bdd85529cp+0, 0x1.c67f12e57d14bp+0, 0x1.cb720dcef9069p+0, 0x1.d072d4a07897cp+0,
	0x1.d5818dcfba487p+0, 0x1.da9e603db3285p+0, 0x1.dfc97337b9b5fp+0, 0x1.e502ee78b3ff6p+0,
	0x1.ea4afa2a490dap+0, 0x1.efa1bee615a27p+0, 0x1.f50765b6e4540p+0, 0x1.fa7c1819e90d8p+0,
}

// Exp2f is cr_exp2f: 2**x, correctly rounded to float32.
func Exp2f(x float32) float32 {
	tu := math.Float32bits(x)
	if tu&0xffff == 0 { // x maybe integer
		k := int((tu>>23)&0xff) - 127 // 2^k <= |x| < 2^(k+1)
		if k >= 0 && k < 9 && (tu<<(9+k)) == 0 {
			// x integer, with 1 <= |x| < 2^9
			msk := int32(tu) >> 31
			mi := ((tu & 0x7fffff) | (1 << 23)) >> (23 - k)
			m := int32((mi^uint32(msk))-uint32(msk)) + 127
			if m > 0 && m < 255 {
				return math.Float32frombits(uint32(m) << 23)
			} else if m <= 0 && m > -23 {
				/* If f(x) underflows but is exact, no underflow exception should be
				   raised (cf IEEE 754-2019). */
				return math.Float32frombits(1 << (22 + m))
			}
		}
	}
	ux := tu << 1
	if ux >= 0x86000000 || ux < 0x65000000 {
		// |x| >= 128 or x=nan or |x| < 0x1p-26
		if ux < 0x65000000 {
			return 1.0 + x // |x| < 0x1p-26
		}
		// if x < -149 or 128 <= x we call as_special()
		if !(tu >= 0xc3000000 && tu < 0xc3150000) {
			return exp2f_as_special(x)
		}
	}
	const offd = 0x1.8p46
	xd := float64(x)
	h := xd - ((xd + offd) - offd)
	h2 := float64(h * h)
	uf := x + 0x1.8p17
	u := math.Float32bits(uf)
	svu := math.Float64bits(exp2f_tb[u&0x3f])
	svu += uint64(u>>6) << 52
	sv := math.Float64frombits(svu)
	exp2f_b := [...]float64{1, 0x1.62e42fef4c4e7p-1, 0x1.ebfd1b232f475p-3, 0x1.c6b19384ecd93p-5}
	p := (exp2f_b[0] + float64(h*exp2f_b[1])) + float64(h2*(exp2f_b[2]+float64(h*exp2f_b[3])))
	r := float64(sv * p)
	const eps = 0x1.3d8p-33
	ub := float32(r)
	lb := float32(r - float64(r*eps))
	if ub != lb {
		if ux <= 0x79e7526e {
			if tu == 0x3b429d37 {
				return 0x1.00870ap+0
			}
			if tu == 0xbcf3a937 {
				return 0x1.f58d62p-1
			}
			if tu == 0xb8d3d026 {
				return 0x1.fff6d2p-1
			}
		}
		exp2f_c := [...]float64{
			0x1.62e42fefa39efp-1, 0x1.ebfbdff82c58fp-3, 0x1.c6b08d702e0edp-5, 0x1.3b2ab6fb92e5ep-7,
			0x1.5d886e6d54203p-10, 0x1.430976b8ce6efp-13,
		}
		p01 := exp2f_c[0] + float64(h*exp2f_c[1])
		p23 := exp2f_c[2] + float64(h*exp2f_c[3])
		p45 := exp2f_c[4] + float64(h*exp2f_c[5])
		p = p01 + float64(h2*(p23+float64(h2*p45)))
		r = sv + float64(float64(sv*h)*p)
		ub = float32(r)
	}
	return ub
}
