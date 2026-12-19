// Translation of src/binary64/exp/exp.c of CORE-MATH (doc.go).
//
// Correctly rounded exponential function for binary64 values.
//
// Copyright (c) 2022-2026 Alexei Sibidanov <sibid@uvic.ca>.
//
// This file is part of the CORE-MATH project
// (https://core-math.gitlabpages.inria.fr/), distributed under the MIT license
// in LICENSE.

package coremath

import "math"

// roundeven_finite is math.RoundToEven, which rounds to the nearest integer,
// breaking ties to even, as __builtin_roundeven does.

func exp_fasttwosum(x, y float64) (s, e float64) {
	s = x + y
	z := s - x
	e = y - z
	return s, e
}

func exp_fastsum(xh, xl, yh, yl float64) (sh, e float64) {
	sh, sl := exp_fasttwosum(xh, yh)
	e = (xl + yl) + sl
	return sh, e
}

func exp_muldd(xh, xl, ch, cl float64) (ahhh, l float64) {
	ahhh = float64(ch * xh)
	l = (float64(ch*xl) + float64(cl*xh)) + math.FMA(ch, xh, -ahhh)
	return ahhh, l
}

// exp_FastFMA_DW implements Algorithm 4 from "Extended-Precision FMA under
// Parameterized Double-Word Overlap: Tight Error Bounds and Examples" by
// Claude-Pierre Jeannerod, Mioara Joldes, Nicolas Louvet, Jean-Michel Muller,
// published in the proceedings of Arith 2026,
// https://inria.hal.science/hal-05517451.
//
// The original algorithm is however slower when there is no FMA in hardware.
// To mitigate this slowdown, with respect to the original Algorithm, CORE-MATH
// replaced g = __builtin_fma (ah, bl, f) below by g = ah * bl + f, and
// *l = __builtin_fma (al, bh, g) by *l = al * bh + g, which are compiled with an
// FMA where contraction is on, and here, as nowhere, as a multiplication and an
// addition.
func exp_FastFMA_DW(ah, al, bh, bl, ch, cl float64) (dh, l float64) {
	dh = math.FMA(ah, bh, ch)
	t := ch - dh
	e := math.FMA(ah, bh, t)
	f := e + cl
	// double g = __builtin_fma (ah, bl, f); // original algorithm
	g := float64(ah*bl) + f
	// *l = __builtin_fma (al, bh, g); // original algorithm
	l = float64(al*bh) + g
	// *l is dl in the paper
	return dh, l
}

func exp_opolydd(xh, xl float64, n int, c *[7][2]float64) (ch, l float64) {
	i := n - 1
	ch, cl := c[i][0], c[i][1]
	for i--; i >= 0; i-- {
		ch, cl = exp_FastFMA_DW(xh, xl, ch, cl, c[i][0], c[i][1])
	}
	return ch, cl
}

func exp_as_ldexp(x float64, i int64) float64 {
	return math.Float64frombits(math.Float64bits(x) + uint64(i)<<52)
}

// exp_as_todenormal sets the exponent of a binary64 number to 0 (subnormal
// range).
func exp_as_todenormal(x float64) float64 {
	u := math.Float64bits(x) & (^uint64(0) >> 12)
	// forces the underflow exception
	raiseUnderflow()
	return math.Float64frombits(u)
}

// exp_db is the list of exceptional cases for which the accurate path does not
// yield the correctly-rounded value for at least one rounding mode. This list
// is sorted by increasing first values. Warning: the values will be multiplied
// by 2^ie afterwards.
var exp_db = [...][3]float64{
	{-0x1.8f80e06f3a04cp+4, 0x1.f80aafa92b498p+0, -0x1.191595b7e88edp-106},
	{-0x1.daf3afee51991p+2, 0x1.39c6240f78d7p+0, -0x1.2b74a3833bf1p-105},
	{-0x1.07e05e6e03b83p-2, 0x1.8bb0d03b36f1cp+0, 0x1.ffffffffffffep-54},
	{-0x1.daf693d64fadap-4, 0x1.c7f14af0a08ebp+0, -0x1.2aa7e4ef70195p-108},
	{-0x1.a8f783d749a8fp-4, 0x1.cd8abd4de5c33p+0, 0x1.fffffffffffffp-54},
	{-0x1.40a990279c2cp-6, 0x1.f613a44b93cdcp+0, 0x1.ffffffffffffdp-54},
	{-0x1.a2fefefd580dfp-13, 0x1.ffe5d0bb7eabfp+0, 0x1.81905a57d6a44p-111},
	{-0x1.664716b68a409p-14, 0x1.fff4cde6a0bfbp+0, -0x1.fffffffffffffp-54},
	{-0x1.0401ae48409b5p-28, 0x1.ffffffdf7fca3p-1, 0x1.fffffffffffffp-55},
	{-0x1.ff171507f8ba5p-30, 0x1.fffffff007475p-1, 0x1.fffffffffffffp-55},
	{-0x1.85e60704a3a9cp-30, 0x1.fffffff3d0cfdp-1, -0x1.fffffffffffffp-55},
	{-0x1.4bd46601ae1efp-31, 0x1.fffffffad0ae7p-1, -0x1.fffffffffffffp-55},
	{0x1p-53, 0x1.0000000000001p+0, -0x1.fffffffffffffp-54},
	{0x1.ffff7fffe0001p-36, 0x1.000000001ffffp+0, 0x1.fffffffffffffp-54},
	{0x1.8cd99fffb319cp-34, 0x1.0000000063367p+0, -0x1.fffffffffffffp-54},
	{0x1.413f33fe6ce07p-31, 0x1.00000002827e7p+0, -0x1.fffffffffffffp-54},
	{0x1.f8e165f8388f7p-30, 0x1.00000007e3859p+0, 0x1.fffffffffffffp-54},
	{0x1.282aae3169ee7p-20, 0x1.00001282ab8e7p+0, -0x1.fffffffffffffp-54},
	{0x1.e5ba92aa9b1efp-20, 0x1.00001e5baaf77p+0, 0x1.ffffffffffffep-54},
	{0x1.6a4d1af9cc989p-8, 0x1.016b4df3299d7p+0, 0x1.ffffffffffffep-54},
	{0x1.aca7ae8da5a7bp+0, 0x1.557d4acd7e557p+0, -0x1.fffffffffffffp-54},
}

//go:noinline
func exp_as_exp_database(x, f float64) float64 {
	a, b := 0, len(exp_db)
	// binary search with invariant db[a][0] <= x < db[b][0]
	for a+1 < b {
		m := (a + b) / 2
		if x < exp_db[m][0] {
			b = m
		} else {
			a = m
		}
	}
	// we have a+1=b thus db[a][0] <= x < db[a+1][0]
	if x == exp_db[a][0] {
		return exp_db[a][1] + exp_db[a][2]
	}
	return f
}

// for 0 <= i < 2^6, exp_t0[i] is a double-double approximation of 2^(i/2^6)
// some values are slightly modified with respect to the double-double
// rounding to nearest of 2^(i/2^6) to minimize the number of exceptional cases
// cf optimize() in exp.sage
var exp_t0 = [64][2]float64{
	{0x0p+0, 0x1p+0}, {-0x1.19083535b085cp-56, 0x1.02c9a3e778061p+0},
	{0x1.d73e2a475b466p-55, 0x1.059b0d3158574p+0}, {0x1.186be4bb284fdp-57, 0x1.0874518759bc8p+0},
	{0x1.8a62e4adc610bp-54, 0x1.0b5586cf9890fp+0}, {0x1.03a1727c57b55p-59, 0x1.0e3ec32d3d1a2p+0},
	{-0x1.6c51039449b3ap-54, 0x1.11301d0125b51p+0}, {-0x1.32fbf9af1369ep-54, 0x1.1429aaea92dep+0},
	{-0x1.19041b9d78a76p-55, 0x1.172b83c7d517bp+0}, {0x1.e5b4c7b4968e4p-55, 0x1.1a35beb6fcb75p+0},
	{0x1.e016e00a2643cp-54, 0x1.1d4873168b9aap+0}, {0x1.dc775814a8496p-55, 0x1.2063b88628cd6p+0},
	{0x1.9b07eb6c70572p-54, 0x1.2387a6e756238p+0}, {0x1.2bd339940e9dap-55, 0x1.26b4565e27cddp+0},
	{0x1.612e8afad1255p-55, 0x1.29e9df51fdee1p+0}, {0x1.0024754db41d4p-54, 0x1.2d285a6e4030bp+0},
	{0x1.6f46ad23182e4p-55, 0x1.306fe0a31b715p+0}, {0x1.32721843659a6p-54, 0x1.33c08b26416ffp+0},
	{-0x1.63aeabf42eaep-54, 0x1.371a7373aa9cbp+0}, {-0x1.5e436d661f5dbp-56, 0x1.3a7db34e59ff7p+0},
	{0x1.ada0911f09ebap-55, 0x1.3dea64c123422p+0}, {-0x1.ef3691c309278p-58, 0x1.4160a21f72e2ap+0},
	{0x1.89b7a04ef80dp-59, 0x1.44e086061892dp+0}, {0x1.3c1a3b69062fp-56, 0x1.486a2b5c13cdp+0},
	{0x1.d4397afec42e2p-56, 0x1.4bfdad5362a27p+0}, {-0x1.4b309d25957e3p-54, 0x1.4f9b2769d2ca7p+0},
	{-0x1.07abe1db13cabp-55, 0x1.5342b569d4f82p+0}, {0x1.9bb2c011d93acp-54, 0x1.56f4736b527dap+0},
	{0x1.6324c054647acp-54, 0x1.5ab07dd485429p+0}, {0x1.ba6f93080e65ep-54, 0x1.5e76f15ad2148p+0},
	{-0x1.383c17e40b497p-54, 0x1.6247eb03a5585p+0}, {-0x1.bb60987591c34p-54, 0x1.6623882552225p+0},
	{-0x1.bdd3413b26456p-54, 0x1.6a09e667f3bcdp+0}, {-0x1.bbe3a683c88aap-57, 0x1.6dfb23c651a2fp+0},
	{-0x1.16e4786887a9ap-55, 0x1.71f75e8ec5f74p+0}, {-0x1.0245957316dd4p-54, 0x1.75feb564267c9p+0},
	{-0x1.41577ee04993p-55, 0x1.7a11473eb0187p+0}, {0x1.05d02ba15797ep-56, 0x1.7e2f336cf4e62p+0},
	{-0x1.d4c1dd41532d8p-54, 0x1.82589994cce13p+0}, {-0x1.fc6f89bd4f6bap-54, 0x1.868d99b4492edp+0},
	{0x1.6e9f156864b29p-54, 0x1.8ace5422aa0dbp+0}, {0x1.5cc13a2e3976fp-55, 0x1.8f1ae99157736p+0},
	{-0x1.75fc781b57ebcp-57, 0x1.93737b0cdc5e5p+0}, {-0x1.d185b7c1b85dp-54, 0x1.97d829fde4e5p+0},
	{0x1.c7c46b071f2bep-56, 0x1.9c49182a3f09p+0}, {-0x1.359495d1cd532p-54, 0x1.a0c667b5de565p+0},
	{-0x1.d2f6edb8d41e3p-54, 0x1.a5503b23e255dp+0}, {0x1.0fac90ef7fd32p-54, 0x1.a9e6b5579fdbfp+0},
	{0x1.7a1cd345dcc82p-54, 0x1.ae89f995ad3adp+0}, {-0x1.2805e3084d708p-57, 0x1.b33a2b84f15fbp+0},
	{-0x1.5584f7e54ac3bp-56, 0x1.b7f76f2fb5e47p+0}, {0x1.23dd07a2d9e84p-55, 0x1.bcc1e904bc1d2p+0},
	{0x1.11065895048dep-55, 0x1.c199bdd85529cp+0}, {0x1.2884dff483cadp-54, 0x1.c67f12e57d14bp+0},
	{0x1.503cbd1e949d9p-56, 0x1.cb720dcef9069p+0}, {-0x1.cbc3743797a9cp-54, 0x1.d072d4a07897cp+0},
	{0x1.2ed02d75b3706p-55, 0x1.d5818dcfba487p+0}, {0x1.c2300696db533p-54, 0x1.da9e603db3285p+0},
	{-0x1.1a5cd4f184b5cp-54, 0x1.dfc97337b9b5fp+0}, {0x1.39e8980a9cc9p-55, 0x1.e502ee78b3ff6p+0},
	{-0x1.e9c23179c2894p-54, 0x1.ea4afa2a490dap+0}, {0x1.dc7f486a4b6b1p-54, 0x1.efa1bee615a27p+0},
	{0x1.9d3e12dd8a18dp-54, 0x1.f50765b6e454p+0}, {0x1.74853f3a5931fp-55, 0x1.fa7c1819e90d8p+0},
}

// for 0 <= i < 2^6, exp_t1[i] is a double-double approximation of 2^(i/2^12)
// some values are slightly modified with respect to the double-double
// rounding to nearest of 2^(i/2^6) to minimize the number of exceptional cases
// cf optimize() in exp.sage
var exp_t1 = [64][2]float64{
	{0x0p+0, 0x1p+0}, {0x1.ae8e38c59c72cp-54, 0x1.000b175effdc7p+0},
	{-0x1.7b5d0d58ea8f4p-58, 0x1.00162f3904052p+0}, {0x1.4115cb6b16a8dp-54, 0x1.0021478e11ce6p+0},
	{-0x1.d7c96f201bb2ep-55, 0x1.002c605e2e8cfp+0}, {0x1.84711d4c35eap-54, 0x1.003779a95f959p+0},
	{-0x1.0484245243778p-55, 0x1.0042936faa3d8p+0}, {-0x1.4b237da2025fap-54, 0x1.004dadb113dap+0},
	{-0x1.5e00e62d6b30ep-56, 0x1.0058c86da1c0ap+0}, {0x1.a1d6cedbb948p-54, 0x1.0063e3a559473p+0},
	{-0x1.4acf197a00141p-54, 0x1.006eff583fc3dp+0}, {-0x1.eaf2ea42391a6p-57, 0x1.007a1b865a8cap+0},
	{0x1.da93f90835f7ap-56, 0x1.0085382faef83p+0}, {-0x1.6a79084ab0937p-55, 0x1.00905554425d4p+0},
	{0x1.86364f8fbe8f8p-54, 0x1.009b72f41a12bp+0}, {-0x1.82e8e14e3110bp-55, 0x1.00a6910f3b6fdp+0},
	{-0x1.4f6b2a7609f72p-55, 0x1.00b1afa5abcbfp+0}, {-0x1.e1a258ea8f71ap-56, 0x1.00bcceb7707ecp+0},
	{0x1.4362ca5bc26f2p-56, 0x1.00c7ee448ee02p+0}, {0x1.095a56c919d02p-54, 0x1.00d30e4d0c483p+0},
	{-0x1.406ac4e81a646p-57, 0x1.00de2ed0ee0f5p+0}, {0x1.b5a6902767e08p-54, 0x1.00e94fd0398ep+0},
	{-0x1.91b206085932p-54, 0x1.00f4714af41d3p+0}, {0x1.427068ab22306p-55, 0x1.00ff93412315cp+0},
	{0x1.c1d0660524e08p-54, 0x1.010ab5b2cbd11p+0}, {-0x1.e7bdfb3204be8p-54, 0x1.0115d89ff3a8bp+0},
	{0x1.843aa8b9cbbc6p-55, 0x1.0120fc089ff63p+0}, {-0x1.34104ee7edae8p-56, 0x1.012c1fecd613bp+0},
	{-0x1.2b6aeb6176892p-56, 0x1.0137444c9b5b5p+0}, {0x1.a8cd33b8a1bb3p-56, 0x1.01426927f5278p+0},
	{0x1.2edc08e5da99ap-56, 0x1.014d8e7ee8d2fp+0}, {0x1.57ba2dc7e0c72p-55, 0x1.0158b4517bb88p+0},
	{0x1.b61299ab8cdb8p-54, 0x1.0163da9fb3335p+0}, {-0x1.90565902c5f43p-54, 0x1.016f0169949edp+0},
	{0x1.70fc41c5c2d54p-55, 0x1.017a28af25567p+0}, {0x1.4b9a6e145d76cp-54, 0x1.018550706ab62p+0},
	{-0x1.008eff5142bfap-56, 0x1.019078ad6a19fp+0}, {-0x1.77669f033c7dep-54, 0x1.019ba16628de2p+0},
	{-0x1.09bb78eeead0ap-54, 0x1.01a6ca9aac5f3p+0}, {0x1.371231477ece4p-54, 0x1.01b1f44af9f9ep+0},
	{0x1.5e7626621eb5ap-56, 0x1.01bd1e77170b4p+0}, {-0x1.bc72b100828a4p-54, 0x1.01c8491f08f08p+0},
	{-0x1.ce39cbbab8bbep-57, 0x1.01d37442d507p+0}, {0x1.16996709da2e5p-55, 0x1.01de9fe280ac8p+0},
	{-0x1.c11f5239bf536p-55, 0x1.01e9cbfe113efp+0}, {0x1.e1d4eb5edc6b4p-55, 0x1.01f4f8958c1c6p+0},
	{-0x1.afb99946ee3fp-54, 0x1.020025a8f6a35p+0}, {-0x1.8f06d8a148a32p-54, 0x1.020b533856324p+0},
	{-0x1.2bf310fc54eb8p-55, 0x1.02168143b0281p+0}, {-0x1.c95a035eb4177p-54, 0x1.0221afcb09e3ep+0},
	{-0x1.491793e46834cp-54, 0x1.022cdece68c4fp+0}, {-0x1.3e8d0d9c4908fp-56, 0x1.02380e4dd22adp+0},
	{-0x1.314aa16278aa4p-54, 0x1.02433e494b755p+0}, {0x1.48daf888e965p-55, 0x1.024e6ec0da046p+0},
	{0x1.56dc8046821f4p-55, 0x1.02599fb483385p+0}, {0x1.45b42356b9d46p-54, 0x1.0264d1244c719p+0},
	{-0x1.082ef51b61d7ep-56, 0x1.027003103b10ep+0}, {0x1.2106ed0920a32p-56, 0x1.027b357854772p+0},
	{-0x1.fd4cf26ea5d11p-54, 0x1.0286685c9e059p+0}, {-0x1.09f8775e78085p-54, 0x1.02919bbd1d1d8p+0},
	{0x1.64cbba902ca25p-58, 0x1.029ccf99d720ap+0}, {0x1.4383ef231d208p-54, 0x1.02a803f2d170dp+0},
	{0x1.4a47a505b3a46p-54, 0x1.02b338c811703p+0}, {0x1.e47120223467fp-54, 0x1.02be6e199c811p+0},
}

// exp_accurate_ch: Q = ch[0]*x + ch[1]*x^2 + ... + ch[7]*x^7 approximates
// exp(x)-1 for |x| < 2^-13.528
var exp_accurate_ch = [7][2]float64{
	{0x1p+0, 0},                                     // degree 1
	{0x1p-1, 0x1.712f72ecec2cfp-99},                 // degree 2
	{0x1.5555555555555p-3, 0x1.5555555554d07p-57},   // degree 3
	{0x1.5555555555555p-5, 0x1.55194d28275dap-59},   // degree 4
	{0x1.1111111111111p-7, 0x1.12faa0e1c0f7bp-63},   // degree 5
	{0x1.6c16c16da6973p-10, -0x1.4ba45ab25d2a3p-64}, // degree 6
	{0x1.a01a019eb7f31p-13, -0x1.9091d845ecd36p-67}, // degree 7
}

// exp_as_exp_accurate assumes |x| > 2^-54 since the case |x| <= 0x1p-54 is
// treated directly at the beginning of Exp.
//
//go:noinline
func exp_as_exp_accurate(x float64) float64 {
	ixu := math.Float64bits(x)
	const s = 0x1.71547652b82fep+12
	t := math.RoundToEven(float64(x * s))
	jt := int64(t)
	i0, i1, ie := (jt>>6)&0x3f, jt&0x3f, jt>>12
	t0h, t0l := exp_t0[i0][1], exp_t0[i0][0]
	t1h, t1l := exp_t1[i1][1], exp_t1[i1][0]
	th, tl := exp_muldd(t0h, t0l, t1h, t1l)

	// Use Cody-Waite argument reduction: since |x| < 745, we have |t| < 2^23,
	// thus since l2h is exactly representable on 29 bits, l2h*t is exact.
	const l2h, l2l, l2ll = 0x1.62e42ffp-13, 0x1.718432a1b0e26p-47, 0x1.9ff0342542fc3p-102
	dx, dxl := x-float64(l2h*t), float64(l2l*t)
	dxll := float64(l2ll*t) + math.FMA(l2l, t, -dxl)
	dxh, dxl := exp_fasttwosum(dx, dxl)
	dxl += dxll
	fh, fl := exp_opolydd(dxh, dxl, 7, &exp_accurate_ch)
	fh, fl = exp_muldd(dxh, dxl, fh, fl)
	fh, fl = exp_muldd(fh, fl, th, tl)
	fh, fl = exp_fastsum(th, tl, fh, fl)
	if ixu > 0xc086232bdd7abcd2 {
		// x < -0x1.6232bdd7abcd2p+9
		ixu = uint64(1-ie) << 52 // ix=2^-1022-ie with -1075 <= ie <= -1022
		var e float64
		fh, e = exp_fasttwosum(math.Float64frombits(ixu), fh)
		fl += e
		fh = exp_as_todenormal(fh + fl)
	} else {
		fh, fl = exp_fasttwosum(fh, fl)
		ixu = math.Float64bits(fl)
		d := (ixu + 4) & (^uint64(0) >> 12) // d<=4 due to the single argument x=-0x1.07e05e6e03b83p-2
		if d <= 4 {
			fh = exp_as_exp_database(x, fh)
		}
		fh = exp_as_ldexp(fh, ie)
	}
	return fh
}

// 1 + x*(c0 + c1*x + ... + c3*x^3) is a degree-4 approximation of exp(x) on
// [-log(2)/2^13,log(2)/2^13] with absolute error bounded by 2^-76.173
// according to Sollya
var exp_ch = [4]float64{0x1p+0, 0x1p-1, 0x1.55555557e54ffp-3, 0x1.55555553a12f4p-5}

// Exp is cr_exp: e**x, correctly rounded.
func Exp(x float64) float64 {
	ixu := math.Float64bits(x)
	aix := ixu & (^uint64(0) >> 1)
	// exp(x) rounds to 1 to nearest for |x| <= 0x1p-54
	if aix <= 0x3c90000000000000 { // |x| <= 0x1p-54
		return 1.0 + x
	}
	if aix >= 0x40862e42fefa39f0 { // |x| >= 0x1.62e42fefa39fp+9
		if aix > 0x7ff0000000000000 {
			return x + x // nan
		}
		if aix == 0x7ff0000000000000 { // |x| = inf
			if ixu>>63 != 0 {
				return 0.0 // x = -inf
			}
			return x // x = inf
		}
		if ixu>>63 == 0 { // x >= 0x1.62e42fefa39fp+9
			z := volatile64(0x1p1023)
			return float64(z * z)
		}
		if aix >= 0x40874910d52d3052 { // x <= -0x1.74910d52d3052p+9
			z := volatile64(0x1p-1022)
			return float64(z * z)
		}
	}
	const s = 0x1.71547652b82fep+12
	t := math.RoundToEven(float64(x * s))
	jt := int64(t)
	i0, i1, ie := (jt>>6)&0x3f, jt&0x3f, jt>>12
	t0h, t0l := exp_t0[i0][1], exp_t0[i0][0]
	t1h, t1l := exp_t1[i1][1], exp_t1[i1][0]
	th, tl := exp_muldd(t0h, t0l, t1h, t1l)
	const l2h, l2l = 0x1.62e42ffp-13, 0x1.718432a1b0e26p-47
	// Use Cody-Waite argument reduction: since |x| < 745, we have |t| < 2^23,
	// thus since l2h is exactly representable on 29 bits, l2h*t is exact.
	dx := (x - float64(l2h*t)) + float64(l2l*t)
	dx2 := float64(dx * dx)
	// |dx| < log(2)/2^13 (experimentally)
	ch := &exp_ch
	p := (ch[0] + float64(dx*ch[1])) + float64(dx2*(ch[2]+float64(dx*ch[3])))
	fh, tx := th, float64(th*dx)
	fl := tl + float64(tx*p)
	const eps = 0x1.27p-62
	if ixu > 0xc086232bdd7abcd2 {
		// subnormal case: x < -0x1.6232bdd7abcd2p+9
		ixu = uint64(1-ie) << 52
		var e float64
		fh, e = exp_fasttwosum(math.Float64frombits(ixu), fh)
		fl += e
		ub, lb := fh+(fl+eps), fh+(fl-eps)
		if ub != lb {
			return exp_as_exp_accurate(x)
		}
		fh = exp_as_todenormal(lb)
	} else {
		ub, lb := fh+(fl+eps), fh+(fl-eps)
		if ub != lb {
			return exp_as_exp_accurate(x)
		}
		fh = exp_as_ldexp(lb, ie)
	}
	return fh
}
