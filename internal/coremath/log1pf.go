// Translation of src/binary32/log1p/log1pf.c of CORE-MATH (doc.go).
//
// Correctly-rounded biased argument natural logarithm function for binary32 value.
//
// Copyright (c) 2023-2026 Alexei Sibidanov <sibid@uvic.ca>.
//
// This file is part of the CORE-MATH project
// (https://core-math.gitlabpages.inria.fr/), distributed under the MIT license
// in LICENSE.

package coremath

import "math"

//go:noinline
func log1pf_as_special(x float32) float32 {
	tu := math.Float32bits(x)
	if tu == 0xbf800000 { // +0.0
		return float32(volatile32(-1.0) / volatile32(0.0)) // to raise FE_DIVBYZERO
	}
	if tu == 0x7f800000 {
		return x // +inf
	}
	ax := tu << 1
	if ax > 0xff000000 {
		return x + x // nan
	}
	return float32(volatile32(0.0) / volatile32(0.0)) // to raise FE_INVALID
}

// the reciprocal 1/(1+(j+0.5)/32) is rounded to 23 bits
var log1pf_x0 = [...]float64{
	0x1.f81f80p-1, 0x1.e9131cp-1, 0x1.dae608p-1, 0x1.cd8568p-1, 0x1.c0e070p-1, 0x1.b4e81cp-1,
	0x1.a98ef8p-1, 0x1.9ec8e8p-1, 0x1.948b10p-1, 0x1.8acb90p-1, 0x1.818180p-1, 0x1.78a4c8p-1,
	0x1.702e04p-1, 0x1.681680p-1, 0x1.605818p-1, 0x1.58ed24p-1, 0x1.51d080p-1, 0x1.4afd6cp-1,
	0x1.446f88p-1, 0x1.3e22ccp-1, 0x1.381380p-1, 0x1.323e34p-1, 0x1.2c9fb4p-1, 0x1.27350cp-1,
	0x1.21fb78p-1, 0x1.1cf06cp-1, 0x1.181180p-1, 0x1.135c80p-1, 0x1.0ecf58p-1, 0x1.0a6810p-1,
	0x1.0624dcp-1, 0x1.020408p-1,
}

// the logarithm of the reciprocal is offset by 0x1.7654p-37 so log1p_fast(x) - log1p(x) > 0
var log1pf_lix = [...]float64{
	0x1.fc0b0b1599ce4p-7, 0x1.77457a64a42abp-5, 0x1.341d74627847dp-4, 0x1.a926d8a568810p-4,
	0x1.0d77e8cd667aap-3, 0x1.44d2b38d15679p-3, 0x1.7ab886a16b2b3p-3, 0x1.af3c9b686996dp-3,
	0x1.e27075e30cc37p-3, 0x1.0a3250a767d98p-2, 0x1.229423bd2662ep-2, 0x1.3a64c596c3292p-2,
	0x1.51aadd530e505p-2, 0x1.686c85e9e0177p-2, 0x1.7eaf7df859caep-2, 0x1.94793ee2403b3p-2,
	0x1.a9cec5a9cf512p-2, 0x1.beb4d3baa086fp-2, 0x1.d32fe2a03d8b5p-2, 0x1.e744257d97431p-2,
	0x1.faf58cf7bdfe7p-2, 0x1.0723e6d1e5599p-1, 0x1.109f3b52ec2f3p-1, 0x1.19ee6a7693fc5p-1,
	0x1.23130d9c03597p-1, 0x1.2c0e9cc4604f1p-1, 0x1.34e28bd9e5837p-1, 0x1.3d9028a72cd5fp-1,
	0x1.4618b9c1dd52dp-1, 0x1.4e7d825b8d20bp-1, 0x1.56bf9fab56a02p-1, 0x1.5ee02ab258ccap-1,
}
var log1pf_b = [...]float64{
	0x1p+0, -0x1p-1, 0x1.5555555556f6bp-2, -0x1.00000000029b9p-2,
	0x1.9999988d176e4p-3, -0x1.55555418889a7p-3, 0x1.24adeca50e2bcp-3, -0x1.001ba33bf57cfp-3,
}
var log1pf_c = [...]float64{
	0x1.ffffffe1eac82p-1, -0x1.ffffff7da1724p-2, 0x1.5564d8fa59d0cp-2, -0x1.001219d3dba2ap-2,
}

// Log1pf is cr_log1pf: log(1 + x), correctly rounded to float32.
func Log1pf(x float32) float32 {
	z := float64(x)
	ux := math.Float32bits(x)
	if ux >= 0xbf800000 {
		return log1pf_as_special(x) // x<=-1, x=-inf, x=-nan
	}
	ax := ux & (^uint32(0) >> 1)
	if ax >= 0x7f800000 {
		return log1pf_as_special(x) // x=+inf, x=+nan
	}
	if ax < 0x3c880000 { // |x| < 0x1.1p-6
		if ax < 0x33000000 { // |x| < 0x1p-25
			if ax == 0 {
				return x
			}
			res := fmaf32(x, -x, x)
			return res
		}
		z2 := float64(z * z)
		z4 := float64(z2 * z2)
		p12 := log1pf_b[1] + float64(z*log1pf_b[2])
		p34 := log1pf_b[3] + float64(z*log1pf_b[4])
		p67 := log1pf_b[6] + float64(z*log1pf_b[7])
		p567 := log1pf_b[5] + float64(z*p67)
		f := float64(z2 * (p12 + float64(z2*p34) + float64(z4*p567)))
		rf := z + f
		ru := math.Float64bits(rf)
		if ru&0xfffffff == 0 {
			rf += float64(0x1p14 * (f + (z - rf)))
		}
		return float32(rf)
	}
	tp := z + 1.0
	tpu := math.Float64bits(tp)
	e := int(tpu>>52) - 0x3ff
	m52 := tpu & (^uint64(0) >> 12)
	j := uint((tpu >> (52 - 5)) & 31)
	xd := math.Float64frombits(m52 | uint64(0x3ff)<<52)
	z = float64(xd*log1pf_x0[j]) - 1 // z is exact for x<0x1.0cp+30
	const ln2 = 0x1.62e42fefa39efp-1
	z2 := float64(z * z)
	q01 := log1pf_c[0] + float64(z*log1pf_c[1])
	q23 := log1pf_c[2] + float64(z*log1pf_c[3])
	r := (float64(ln2*float64(e)) + log1pf_lix[j]) + float64(z*(q01+float64(z2*q23)))
	const eps = 2.1555e-11
	ub := float32(r)
	lb := float32(r - eps)
	if ub != lb {
		z4 := float64(z2 * z2)
		p12 := log1pf_b[1] + float64(z*log1pf_b[2])
		p34 := log1pf_b[3] + float64(z*log1pf_b[4])
		p67 := log1pf_b[6] + float64(z*log1pf_b[7])
		p567 := log1pf_b[5] + float64(z*p67)
		f := float64(z2 * (p12 + float64(z2*p34) + float64(z4*p567)))
		lj := log1pf_lix[j] - 0x1.7654p-37 // subtract the offset
		const ln2l = 0x1.7f7d1cf79abcap-20
		const ln2h = 0x1.62e4p-1
		Lh := float64(ln2h * float64(e))
		Ll := float64(ln2l * float64(e))
		Ll += z
		rh := Lh + lj
		rl := ((Lh - rh) + lj) + (Ll + f)
		fh := float32(rh + rl)
		Fl := (rh - float64(fh)) + rl
		fl := float32(Fl)
		tfl := float32(fl * 2.0)
		if (fh+tfl)-fh == tfl {
			d := float32(Fl - float64(fl))
			cf := float32(math.Copysign(0.5, float64(d)))
			af := math.Float32frombits(math.Float32bits(fl) &^ (1 << 31))
			fl += float32(cf * af)
		}
		ub = fh + fl
	}
	return ub
}
