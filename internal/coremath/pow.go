// Translation of src/binary64/pow/pow.c of CORE-MATH (doc.go).
//
// Correctly-rounded power function for two binary64 values.
//
// Copyright (c) 2022-2025 CERN and Inria
// Authors: Tom Hubrecht and Paul Zimmermann
//
// This file is part of the CORE-MATH project
// (https://core-math.gitlabpages.inria.fr/), distributed under the MIT license
// in LICENSE.

package coremath

import (
	"fmt"
	"math"
	"math/bits"

	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

// For reference, the files in this directory were copied from the private
// git repository gitlab.inria.fr:zimmerma/core-math-power.git, branch
// two_step, revision f153eb68, before edition in the CORE-MATH git
// repository.

// References:
//   [1] Note on FastTwoSum with Directed Rounding, Paul Zimmermann,
//       https://hal.inria.fr/hal-03798376/, 2022.
//   [2] An efficient rounding boundary test for pow(x,y) in double precision,
//       Christoph Lauter, Vincent Lefevre,
//       https://hal-ens-lyon.archives-ouvertes.fr/ensl-00169409, 2007.
//   [3] Arrondi correct de fonctions mathematiques, Fonctions univariees et
//       bivariees, certification et automatisation, Christoph Quirin Lauter,
//       PhD thesis, 2008, in french,
//       http://www.ens-lyon.fr/LIP/Pub/Rapports/PhD/PhD2008/PhD2008-07.pdf
//   [4] An efficient rounding boundary test for pow(x,y) in double precision,
//       Christoph Lauter, Vincent Lefevre, IEEE Transactions on Computers,
//       volume 58, number 2, 197-207, 2009.
//   [5] Towards a correctly-rounded and fast power function in binary64
//       arithmetic, Tom Hubrecht, Claude-Pierre Jeannerod, Paul Zimmermann,
//       ARITH 2023 - 30th IEEE Symposium on Computer Arithmetic, 2023.
//       Detailed version (with full proofs) available at
//       https://inria.hal.science/hal-04159652.
//   [6] On Ziv's rounding test, F. De Dinechin, C. Lauter, J.-M. Muller,
//       S. Torres, ACM Trans. Math. Soft., volume 39, number 3, 2013.
//
//   This code corresponds to reference [5].

// POW_ITERATION is 15 (its default): ENABLE_FP, ENABLE_ZIV2, ENABLE_EXACT and
// ENABLE_ZIV3 are all on, and the code of each is kept. FAST is not defined
// (CORE_MATH_NOCHECK_UNDERFLOW is not), so the code under #ifndef FAST is
// kept, and the code under #ifdef FAST is dropped.

// FLAG_T is the C's fexcept_t of the flags inexact and underflow; here the
// flags of fpstatus, of which only underflow is kept, as inexact is not checked
// (doc.go). The C's code for x86 reads the same flags with _mm_getcsr.

func pow_get_flag() int {
	return fpstatus.GetFloatstatus()
}

// return non-zero if underflow is set, where flag is the result of get_flag()
// without calling fegetexceptflag again
func pow_test_underflow(flag int) bool {
	return flag&fpstatus.FPE_UNDERFLOW != 0
}

// clear underflow
func pow_clear_underflow() {
	// fpstatus clears the four flags together: the others are raised again.
	if flag := fpstatus.GetFloatstatus(); flag&fpstatus.FPE_UNDERFLOW != 0 {
		fpstatus.ClearFloatstatus()
		if flag&fpstatus.FPE_DIVIDEBYZERO != 0 {
			fpstatus.SetFloatstatusDivbyzero()
		}
		if flag&fpstatus.FPE_OVERFLOW != 0 {
			fpstatus.SetFloatstatusOverflow()
		}
		if flag&fpstatus.FPE_INVALID != 0 {
			fpstatus.SetFloatstatusInvalid()
		}
	}
}

// pow_set_flag is fesetexceptflag (&flag, FE_INEXACT | FE_UNDERFLOW): the
// underflow flag is set back to its state in flag.
func pow_set_flag(flag int) {
	if pow_test_underflow(flag) {
		fpstatus.SetFloatstatusUnderflow()
	} else {
		pow_clear_underflow()
	}
}

// pow_raise_divbyzero is feraiseexcept(FE_DIVBYZERO): a division of 1 by 0.
func pow_raise_divbyzero() {
	fenvSink = 1 / volatile64(0)
}

// pow_raise_invalid is feraiseexcept(FE_INVALID): the division 0 / 0.
func pow_raise_invalid() {
	z := volatile64(0)
	fenvSink = z / z
}

// polynomial approximations of exp(z)

// Given z such that |z| < 2^-12.905,
// this routine puts in qh+ql an approximation of exp(z) such that
//
// | (qh+ql) / exp(z) - 1 | < 2^-64.902632
//
// and |ql| <= 2^-51.999. See Lemma 6 from reference [5].
func pow_q_1(z float64) (qh, ql float64) {
	var q, h0, h1, l1 float64

	q = math.FMA(pow_Q_1[4], z, pow_Q_1[3])

	q = math.FMA(q, z, pow_Q_1[2])

	h0 = math.FMA(q, z, pow_Q_1[1])

	h1, l1 = pow_a_mul(z, h0)

	return pow_fast_sum(pow_Q_1[0], h1, l1)
}

// Given |y| < 0.00016923 < 2^-12.52, put in r an approximation of exp(y),
// with relative error bounded by 2^-122.29.
func pow_q_2(r, y *pow_dint64_t) {
	pow_mul_dint_11(r, y, &pow_Q_2[0])
	// |y| < 2^-12.52 and |Q_2[0]| < 2^-12.29 thus |r| < 2^-24.81;
	// mul_dint_11() is exact, and the low part of Q_2[0] is 0,
	// but we ignore y.lo * Q_2[0], which is bounded by
	// ulp64(2^-12.52)*2^-12.29 < 2^-88.29
	pow_add_dint_11(r, &pow_Q_2[1], r)
	// |Q_2[1]| < 2^-9.49 and |r_in| < 2^-24.81 thus |r| < 2^-9.48;
	// the rounding error on add_dint_11() is bounded by 2 ulps,
	// thus < 2^-72. We also ignore the low part of r_in, which is
	// bounded by ulp64(2^-24.81) = 2^-88.
	// The total error on r is thus < 2^-88.29 + 2^-72 + 2^-88 < 2^-71.99.
	// This error is multiplied by y^6 below, thus contributes to at most
	// err1 = 2^-71.99*y^6 < 2^-147.16

	pow_mul_dint_11(r, y, r)
	// |y| < 2^-12.52 and |r_in| < 2^-9.48 thus |r| < 2^-22.00;
	// mul_dint_11() is exact;
	// we ignore y * low(r_in) < 2^-12.52*ulp64(2^-9.48) = 2^-85.52;
	// we also ignore low(y) * r_in < ulp64(2^-12.52)*2^-9.48 = 2^-85.48
	pow_add_dint_11(r, &pow_Q_2[2], r)
	// |Q_2[2]| < 2^-6.90 and |r_in| < 2^-22.00 thus |r| < 2^-6.89;
	// the rounding error on add_dint_11() is bounded by 2 ulps,
	// thus < 2^-69. We also ignore the low part of r_in, which is
	// bounded by ulp64(2^-22.00-eps) = 2^-86.
	// The total error on r is thus < 2^-85.52+2^-85.48+2^-69+2^-86 < 2^-68.99.
	// This error is multiplied by y^5 below, thus contributes to at most
	// err2 = 2^-68.99*y^5 < 2^-131.64

	pow_mul_dint_11(r, y, r)
	// |y| < 2^-12.52 and |r_in| < 2^-6.89 thus |r| < 2^-19.41;
	// mul_dint_11() is exact;
	// we ignore y * low(r_in) < 2^-12.52*ulp64(2^-6.89) = 2^-82.52;
	// we also ignore low(y) * r_in < ulp64(2^-12.52)*2^-6.89 = 2^-82.89
	pow_add_dint(r, &pow_Q_2[3], r)
	// |Q_2[3]| < 2^-4.58 and |r_in| < 2^-19.41 thus |r| < 2^-4.57;
	// the rounding error on add_dint() is bounded by 2 ulps,
	// thus < 2^-131.
	// The total error on r is thus < 2^-82.52+2^-82.89+2^-131 < 2^-81.69.
	// This error is multiplied by y^4 below, thus contributes to at most
	// err3 = 2^-81.69*y^4 < 2^-131.80

	pow_mul_dint(r, y, r)
	// |y| < 2^-12.52 and |r_in| < 2^-4.57 thus |r| < 2^-17.09;
	// the rounding error of mul_dint() is bounded by 6 ulps,
	// thus < 2^-142.41
	pow_add_dint(r, &pow_Q_2[4], r)
	// |Q_2[4]| < 2^-2.58 and |r_in| < 2^-17.09 thus |r| < 2^-2.57;
	// the rounding error on add_dint() is bounded by 2 ulps,
	// thus < 2^-129.
	// The total error on r is thus < 2^-142.41+2^-129 < 2^-128.99.
	// This error is multiplied by y^3 below, thus contributes to at most
	// err4 = 2^-128.99*y^3 < 2^-166.57

	pow_mul_dint(r, y, r)
	// |y| < 2^-12.52 and |r_in| < 2^-2.57 thus |r| < 2^-15.09;
	// the rounding error of mul_dint() is bounded by 6 ulps,
	// thus < 2^-140.41
	pow_add_dint(r, &pow_Q_2[5], r)
	// |Q_2[5]| < 2^-0.99 and |r_in| < 2^-15.09 thus |r| < 2^-0.98;
	// the rounding error on add_dint() is bounded by 2 ulps,
	// thus < 2^-127.
	// The total error on r is thus < 2^-140.41+2^-127 < 2^-126.99.
	// This error is multiplied by y^2 below, thus contributes to at most
	// err5 = 2^-126.99*y^2 < 2^-152.04

	pow_mul_dint(r, y, r)
	// |y| < 2^-12.52 and |r_in| < 2^-0.98 thus |r| < 2^-13.50;
	// the rounding error of mul_dint() is bounded by 6 ulps,
	// thus < 2^-138.41
	pow_add_dint(r, &pow_Q_2[6], r)
	// |Q_2[6]| < 1.01 and |r_in| < 2^-13.50 thus |r| < 1.02;
	// the rounding error on add_dint() is bounded by 2 ulps,
	// thus < 2^-126.
	// The total error on r is thus < 2^-138.41+2^-126 < 2^-125.99.
	// This error is multiplied by y below, thus contributes to at most
	// err6 = 2^-125.99*y < 2^-138.51

	pow_mul_dint(r, y, r)
	// |y| < 2^-12.52 and |r_in| < 1.02 thus |r| < 2^-12.49;
	// the rounding error of mul_dint() is bounded by 6 ulps,
	// thus < 2^-137.41
	pow_add_dint(r, &pow_Q_2[7], r)
	// |Q_2[7]| < 1 and |r_in| < 2^-12.49 thus |r| < 1.01;
	// the rounding error on add_dint() is bounded by 2 ulps,
	// thus < 2^-126.
	// The total error on r is thus err7 < 2^-137.41+2^-126 < 2^-125.99.

	// Total absolute errors:
	// err1 < 2^-147.16
	// err2 < 2^-131.64
	// err3 < 2^-131.80
	// err4 < 2^-166.57
	// err5 < 2^-152.04
	// err6 < 2^-138.51
	// err7 < 2^-125.99
	// Total err1+...+err7 < 2^-125.93. Since |y| < 0.00016923, this translates
	// into a relative error < 2^-125.93/exp(-0.00016923) < 2^-125.92.
	// We also have the approximation error from the Sollya polynomial,
	// which is bounded by 2^-122.415 (relative).
	// The total relative error is thus bounded with e1=2^-125.92 and
	// e2=2^-122.415 by (1+e1)*(1+e2)-1 < 2^-122.29.
}

// Given |y| < 0.00016923 < 2^-12.52, put in r an approximation of exp(y),
// with 0.999830 < r < 1.000170, absolute/relative error bounded by 2^-241.11.
// The error analysis is from the analyze_q3() function in the accompanying
// file qint.sage.
func pow_q_3(r, y *pow_qint64_t) {
	// the absolute error from the Sollya polynomial is at most 2^-242.181

	// the coefficients of degree 13 and 14 (Q_3[0-1]) have 64 bits only

	pow_mul_qint_11(r, y, &pow_Q_3[0])
	// here |y| < 0.00016923 and |Q_3[0]| < 2^-36.34 thus |r| < 2^-48.86;
	// mul_qint_11() is exact (providing a 128-bit product), but we ignore
	// the low part of y, which contributes to at most ulp64(y)*Q_3[0]
	// < 2^-112.34.
	pow_add_qint_22(r, &pow_Q_3[1], r)
	// here |Q_3[1]| < 2^-32.53 and |r_in| < 2^-48.86, thus |r| < 2^-32.52;
	// the rounding error of add_qint_22() is bounded by 2 ulps_128, thus 2^-159;
	// the low part of Q_3[1] is 0, but we ignore the low part of r_in, which
	// contributes to at most ulp128(r_in) = 2^-176.
	// The total error on for the two above instructions is thus bounded by
	// 2^-112.34 + 2^-159 + 2^-176 < 2^-112.34.
	// This error is multiplied by y^13 below, thus contributes to at most
	// err1 < 2^-275.21 (confirmed by analyze_q3()).

	// the coefficients of degree 8 to 12 (Q_3[2-6]) have 128 bits only

	for k := 2; k < 7; k++ {
		pow_mul_qint_22(r, y, r)
		// mul_qint_22() is exact (with a 256-bit result), but we might ignore
		// as input y*low(r) and low(y)*r, which accounts for y*ulp128(r_in)
		// + ulp128(y)*r
		pow_add_qint_22(r, &pow_Q_3[k], r)
		// the rounding error in add_qint_22() is less than 2 ulps_128,
		// we have no ignored part of Q_3[k],
		// but we ignore the low 128 bits from r_in,
		// and the error of these two instructions is multiplied by y^(15-k)
	}

	// the coefficients of degree 0 to 7 (Q_3[7-14]) have 256 bits,
	// thus we use the full add_qint() routine to add them, but for
	// the larger degrees, we truncate to 3 limbs

	for k := 7; k < 12; k++ {
		pow_mul_qint_33(r, y, r)
		// the rounding error of mul_qint_33() is at most 6 ulps(256),
		// and we ignore as input y*low(r) and low(y)*r,
		// which accounts for y*ulp192(r_in) + ulp192(y)*r
		pow_add_qint(r, &pow_Q_3[k], r)
		// the rounding error of add_qint() is bounded by 2 ulps(256)
	}

	for k := 12; k < 15; k++ {
		pow_mul_qint(r, y, r)
		// the rounding error of mul_qint() is at most 14 ulps, and there is
		// no ignored part
		pow_add_qint(r, &pow_Q_3[k], r)
		// the rounding error of add_qint() is bounded by 2 ulps(256)
	}

	// The function analyze_q3() from the accompanying qint.sage file gives
	// a total absolute error bounded by 2^-241.113. Since r > exp(-0.00016923),
	// this corresponds to a relative error < 2^-241.113/exp(-0.00016923)
	// < 2^-241.11.
}

// polynomial approximations of log(1+x)

// Given |z| <= 33*2^-13, with z an integer multiple of 2^-61,
// this routine puts in ph+pl an approximation of log(1+z)-z such that
//
// | ph + pl - (log(1 + z) - z) | < 2^-75.492
//
// with |ph| < 2^-16.9, |pl| < 2^-25.446.
// Moreover if z<>0, and assuming further |z| < 32*2^-13, the relative error
// satisfies:
//
// | (z + ph + pl) / log(1+z) - 1 | < 2^-67.441
//
// See Lemma 2 from reference [5].
func pow_p_1(z float64) (ph, pl float64) {
	wh, wl := pow_a_mul(z, z)
	t := math.FMA(pow_P_1[5], z, pow_P_1[4])
	u := math.FMA(pow_P_1[3], z, pow_P_1[2])
	v := math.FMA(pow_P_1[1], z, pow_P_1[0])
	u = math.FMA(t, wh, u)
	v = math.FMA(u, wh, v)
	u = float64(v * wh)
	ph = float64(-0.5 * wh)
	pl = math.FMA(u, z, -0.5*wl)
	return ph, pl
}

// Approximation for the second iteration
// Return in r an approximation of log(1+z) for |z| <= 2^-13
// The low part of z is assumed to be 0.
// with relative error bounded by 2^-124.82 and absolute error by 2^-137.95
// The coefficients of degree 6 to 9 (P_2[0] to P_2[3]) have precision 64 bits only.
// For the error analysis, see the analyze_p2() function in the
// accompanying dint.sage file.
func pow_p_2(r, z *pow_dint64_t) {
	// the error analysis below first consider the absolute error, then we
	// switch to the relative error after the final multiplication by z
	pow_mul_dint_11(r, z, &pow_P_2[0])
	// here |z| <= 2^-13 and |P_2[0]| < 2^-3.16 thus |r| < 2^-16.16;
	// mul_dint_11() is exact (the low part of z and P_2[0] is 0),
	// but we ignore the low part of r below, which contributes to
	// at most ulp64(2^-16.16) < 2^-80.
	pow_add_dint_11(r, &pow_P_2[1], r)
	// here |P_2[1]| < 2^-2.99 and |r_in| < 2^-16.16, thus |r| < 2^-2.98;
	// the rounding error of add_dint_11() is bounded by 2 ulps_64, thus 2^-65;
	// the low part of P_2[1] is 0, but we ignore the low part of r_in (see
	// above).
	// The total error for the two above instructions is thus bounded by
	// 2^-80+2^-65 < 2^-64.99. This error is multiplied by z^7
	// below (not counting the final multiplication by z),
	// thus contributes to at most err1 < 2^-155.99.

	pow_mul_dint_11(r, z, r)
	// here |z| <= 2^-13 and |r_in| < 2^-2.98 thus |r| < 2^-15.98;
	// mul_dint_11() is exact (the low part of z and r_in is 0)
	pow_add_dint_11(r, &pow_P_2[2], r)
	// here |P_2[2]| < 2^-2.80 and |r_in| < 2^-15.98, thus |r| < 2^-2.79;
	// the rounding error of add_dint_11() is bounded by 2 ulps_64, thus 2^-65;
	// the low part of P_2[2] is 0, but we ignore the low part of r_in, which
	// contributes to at most ulp_64(2^-15.98) < 2^-79.
	// The total error for the two above instructions is thus bounded by
	// 2^-65+2^-79 < 2^-64.99. This error is multiplied by z^6
	// below (not counting the final multiplication by z),
	// thus contributes to at most err2 < 2^-142.99.

	pow_mul_dint_11(r, z, r)
	// here |z| <= 2^-13 and |r_in| < 2^-2.79 thus |r| < 2^-15.79;
	// mul_dint_11() is exact (the low part of z and r_in is 0)
	pow_add_dint_11(r, &pow_P_2[3], r)
	// here |P_2[3]| < 2^-2.58 and |r_in| < 2^-15.79, thus |r| < 2^-2.57;
	// the rounding error of add_dint_11() is bounded by 2 ulps_64, thus 2^-65;
	// the low part of P_2[3] is 0, but we ignore the low part of r_in, which
	// contributes to at most ulp_64(2^-15.79) < 2^-79.
	// The total error for the two above instructions is thus bounded by
	// 2^-65+2^-79 < 2^-64.99. This error is multiplied by z^5
	// below (not counting the final multiplication by z),
	// thus contributes to at most err3 < 2^-129.99.

	pow_mul_dint_11(r, z, r)
	// here |z| <= 2^-13 and |r_in| < 2^-2.57 thus |r| < 2^-15.57;
	// mul_dint_11() is exact (the low part of z and r_in is 0)
	pow_add_dint(r, &pow_P_2[4], r)
	// here |P_2[4]| < 2^-2.32 and |r_in| < 2^-15.57, thus |r| < 2^-2.31;
	// the rounding error of add_dint() is bounded by 2 ulps_128, thus 2^-129.
	// The total error for the two above instructions is thus bounded by 2^-129.
	// This error is multiplied by z^4 below (not counting the final
	// multiplication by z), thus contributes to at most err4 < 2^-181.

	pow_mul_dint_21(r, r, z)
	// here |z| <= 2^-13 and |r_in| < 2^-2.31 thus |r| < 2^-15.31;
	// the rounding error of mul_dint_21() is bounded by 2 ulps, thus 2^-142.
	pow_add_dint(r, &pow_P_2[5], r)
	// here |P_2[5]| < 2^-1.999 and |r_in| < 2^-15.31, thus |r| < 2^-1.99;
	// the rounding error of add_dint() is bounded by 2 ulps_128, thus 2^-128.
	// The total error for the two above instructions is thus bounded by
	// 2^-142+2^-128 < 2^-127.99. This error is multiplied by z^3
	// below (not counting the final multiplication by z),
	// thus contributes to at most err5 < 2^-166.99.

	pow_mul_dint_21(r, r, z)
	// here |z| <= 2^-13 and |r_in| < 2^-1.99 thus |r| < 2^-14.99;
	// the rounding error of mul_dint_21() is bounded by 2 ulps, thus 2^-141.
	pow_add_dint(r, &pow_P_2[6], r)
	// here |P_2[6]| < 2^-1.58 and |r_in| < 2^-14.99, thus |r| < 2^-1.57;
	// the rounding error of add_dint() is bounded by 2 ulps_128, thus 2^-128.
	// The total error for the two above instructions is thus bounded by
	// 2^-141+2^-128 < 2^-127.99. This error is multiplied by z^2
	// below (not counting the final multiplication by z),
	// thus contributes to at most err6 < 2^-153.99.

	pow_mul_dint_21(r, r, z)
	// here |z| <= 2^-13 and |r_in| < 2^-1.57 thus |r| < 2^-14.57;
	// the rounding error of mul_dint_21() is bounded by 2 ulps, thus 2^-141.
	pow_add_dint(r, &pow_P_2[7], r)
	// here |P_2[7]| < 2^-1 and |r_in| < 2^-14.57, thus |r| < 2^-0.99;
	// the rounding error of add_dint() is bounded by 2 ulps_128, thus 2^-127.
	// The total error for the two above instructions is thus bounded by
	// 2^-141+2^-127 < 2^-126.99. This error is multiplied by z
	// below (not counting the final multiplication by z),
	// thus contributes to at most err7 < 2^-133.99.

	pow_mul_dint_21(r, r, z)
	// here |z| <= 2^-13 and |r_in| < 2^-0.99 thus |r| < 2^-13.99;
	// the rounding error of mul_dint_21() is bounded by 6 ulps, thus 2^-140.
	pow_add_dint(r, &pow_P_2[8], r)
	// here P_2[8] = 1 and |r_in| < 2^-13.99, thus |r| < 1.0001;
	// the rounding error of add_dint() is bounded by 2 ulps_128, thus 2^-126.
	// The total error for the two above instructions is thus bounded by
	// err8 = 2^-140+2^-126 < 2^-125.99.

	// Maximal absolute error on r up to here:
	// err1 < 2^-155.99
	// err2 < 2^-142.99
	// err3 < 2^-129.99
	// err4 < 2^-181
	// err5 < 2^-166.99
	// err6 < 2^-153.99
	// err7 < 2^-133.99
	// err8 < 2^-125.99
	// Total absolute error < err1+...+err8 < 2^-125.89.
	// We now transform this into relative error, knowing that
	// |r| >= 1 - 2^-13.99, this gives a relative error < 2^-125.88
	// (2^-125.90 with analyze_p2()).

	pow_mul_dint_21(r, r, z)
	// We bound both the absolute and relative error.
	//
	// Absolute error:
	// here |z| <= 2^-13 and |r_in| < 1.01 thus |r| < 2^-12.98;
	// the rounding error of mul_dint_21() is bounded by 2 ulps, thus 2^-139.
	// We add the previous total absolute error on r_in multiplied by z,
	// which gives 2^-139+2^-125.88*2^-13 < 2^-137.93
	// (2^-137.95 with analyze_p2()).
	//
	// The relative error on the Sollya polynomial is bounded by
	// eps0 = 2^-128.316.
	// The relative error on r_in is bounded by eps1=2^-125.88
	// and the error from mul_dint_21 is bounded by 2 ulps
	// (which yields a relative error less than eps2=2*2^-127).
	// This yields a relative error on r less than:
	// |(1 + eps0) * (1 + eps1) * (1 + eps2) - 1| < 2^-124.80
	// (2^-124.82 with analyze_p2()).
}

// Approximation of log(1+z) for the last iteration, with |z| <= 2^-13
// and z having only its upper limb being non-zero.
// For the error analysis, see function analyze_p3() in accompanying file
// qint.sage.
// Maximal relative error: 2^-252.66, maximal absolute error: 2^-265.67,
// and |r| < 0.0001221.
func pow_p_3(r, z *pow_qint64_t) {
	pow_mul_qint_11(r, &pow_P_3[0], z) // coefficient of degree 18
	// here |P_3[0]| < 2^-4.16 and |z| <= 2^-13 thus |r| < 2^-17.16;
	// mul_qint_11() is exact giving a 128-bit product
	// (note that P_3[0] and z have only their upper limb non-zero).
	pow_add_qint_22(r, &pow_P_3[1], r) // coefficient of degree 17
	// here |P_3[1]| < 2^-4.08 and |r_in| < 2^-17.16, thus |r| < 2^-4.07;
	// the rounding error of add_qint_22() is bounded by 2 ulps_128, thus 2^-131;
	// and the low part of P_3[1] is 0.
	// The total error for the two above instructions is thus bounded by
	// 2^-131. This error is multiplied by z^16
	// below (not counting the final multiplication by z),
	// thus contributes to at most err1 < 2^-339.

	// the coefficients of degree 15-16 (P_3[2] to P_3[3]) have two non-zero
	// limbs
	for k := 2; k < 4; k++ {
		pow_mul_qint_11(r, r, z)
		// mul_qint_11() is exact (giving a 128-bit product), but we ignore
		// as input (r_in->hl)*z, which accounts for ulp64(r_in)*z
		pow_add_qint_22(r, &pow_P_3[k], r)
		// the rounding error in add_qint_22() is less than 2 ulps_128,
		// and the error of these two instructions is multiplied by z^(17-k)
		// (not counting the final multiplication by z).
	}

	// the coefficients of degree 11-14 (P_3[4] to P_3[7]) have two non-zero
	// limbs
	for k := 4; k < 8; k++ {
		pow_mul_qint_21(r, r, z)
		// mul_qint_21() is exact (giving a 192-bit product), but we ignore the
		// "lh" limb of r in add_qint_22() below, which accounts for ulp128(r)
		pow_add_qint_22(r, &pow_P_3[k], r)
		// the rounding error in add_qint_22() is less than 2 ulps_128,
		// and the error of these two instructions is multiplied by z^(17-k)
		// (not counting the final multiplication by z).
	}

	// the coefficients of degree 5-10 (P_3[8] to P_3[13]) have full 256-bit
	// accuracy
	for k := 8; k < 14; k++ {
		pow_mul_qint_31(r, r, z)
		// mul_qint_31() is exact, but we ignore in input the 4th
		// limb of r, which accounts for ulp192(r_in)*z (except for k=8
		// since r was computed by add_qint_22() above, and we already took
		// into account the truncated part of r)
		pow_add_qint(r, &pow_P_3[k], r)
		// the rounding error in add_qint() is less than 2 ulps_256,
		// and the error of these two instructions is multiplied by z^(17-k)
		// (not counting the final multiplication by z).
	}

	for k := 14; k < 18; k++ {
		pow_mul_qint_41(r, r, z)
		// mul_qint_41() has an error < 2 ulps
		pow_add_qint(r, &pow_P_3[k], r)
		// the rounding error in add_qint() is less than 2 ulps_256,
		// and the error of these two instructions is multiplied by z^(17-k)
		// (not counting the final multiplication by z).
	}

	// The total absolute error up to here is bounded by 2^-253.92 (see
	// function analyze_p3 in accompanyng file qint.sage).
	// We have r > 0.99993896, thus the relative error is bounded by
	// 2^-253.92/0.99993896 < 2^-253.91.

	// since the polynomial has zero constant coefficient, we multiply by z
	pow_mul_qint_41(r, r, z)
	// We bound both the absolute and relative error.
	//
	// Absolute error:
	// here |z| <= 2^-13 and |r_in| < 1.01 thus |r| < 2^-12.98;
	// the rounding error of mul_qint_41() is bounded by 2 ulps, thus 2^-267.
	// We add the previous total absolute error on r_in multiplied by z,
	// which gives 2^-267+2^-253.92*2^-13 < 2^-265.95.
	// The absolute error on the Sollya polynomial is bounded by 2^-268.1653.
	// This yields a total absolute < 2^-265.95+2^-268.1653 < 2^-265.66.
	// (The analyze_p3() routine in the accompanying file yields 2^-265.67.)
	//
	// The relative error on the Sollya polynomial is bounded by
	// eps0 = 2^-255.0786,
	// the relative error on r_in is bounded by eps1=2^-253.91
	// and the error from mul_dint_41 is bounded by 2 ulps
	// (which yields a relative error less than eps2=2*2^-255).
	// This yields a relative error on r less than:
	// |(1 + eps0) * (1 + eps1) * (1 + eps2) - 1| < 2^-252.65.
	// (The analyze_p3() routine in the accompanying file yields 2^-252.66.)
}

var pow_cy = [2]float64{1.0, 0.5}
var pow_cm = [2]uint64{44, 45}

// Given 2^-1074 <= x <= 0x1.fffffffffffffp+1023, this routine puts in h+l
// an approximation of log(x) such that |l| < 2^-23.89*|h| and
//
// | h + l - log(x) | <= elog * |log x|
//
// with elog = 2^-73.527  if x < 1/sqrt(2) or sqrt(2) < x,
// and  elog = 2^-67.0544 if 1/sqrt(2) < x < sqrt(2)
// (note that x cannot equal 1/sqrt(2) nor sqrt(2)).
//
// See Lemma 4 from reference [5].
func pow_log_1(x float64) (h, l float64, cancel int) {
	_x := math.Float64bits(x)
	_m := _x & (^uint64(0) >> 12)
	_e := int64((_x >> 52) & 0x7ff)

	var _t uint64

	if _e != 0 {
		_t = _m | (0x3ff << 52)
		_m += 1 << 52
		_e -= 0x3ff
	} else { // x is a subnormal double
		k := uint32(bits.LeadingZeros64(_m) - 11)

		_e = -0x3fe - int64(k)
		_m <<= k
		_t = _m | (0x3ff << 52)
	}

	// now |x| = 2^_e*_t = 2^(_e-52)*m with 1 <= _t < 2,
	// and 2^52 <= _m < 2^53

	//   log(x) = log(t) + E * log(2)
	t := math.Float64frombits(_t)

	// Find the lookup index
	var i uint64

	// If m > sqrt(2) we divide it by 2 so ensure 1/sqrt(2) < t < sqrt(2)
	c := pow_b2u(_m >= 0x16a09e667f3bcd)

	_e += int64(c)
	E := float64(_e)
	i = _m >> pow_cm[c] // i/2^8 <= t < (i+1)/2^8
	// when c=1, we have 0x16a09e667f3bcd <= m < 2^53, thus 90 <= i <= 127;
	// when c=0, we have 2^52 <= m < 0x16a09e667f3bcd, thus 128 <= i <= 181
	t = float64(t * pow_cy[c])
	// now 0x1.6a09e667f3bcdp-1 <= t < 0x1.6a09e667f3bcdp+0,
	// and log(x) = E * log(2) + log(t)

	r := pow__INVERSE[i-181]
	l1 := pow__LOG_INV[i-181][0]
	l2 := pow__LOG_INV[i-181][1]

	z := math.FMA(r, t, -1.0)

	const LOG2_H = 0x1.62e42fefa38p-1
	const LOG2_L = 0x1.ef35793c7673p-45

	var th, tl float64
	th = math.FMA(E, LOG2_H, l1)
	tl = math.FMA(E, LOG2_L, l2)

	h, l = pow_fast_sum(th, z, tl)
	ph, pl := pow_p_1(z)
	h, l = pow_fast_sum(h, ph, l+pl)

	if _e == 0 && math.Abs(l) > math.Abs(h)*0x1p-24 {
		h, l = pow_fast_two_sum(h, l)
		return h, l, 1
	}

	return h, l, 0
}

// Put in r an approximation of log(x), with relative error bounded by
// 2^-122.88.
func pow_log_2(r, x *pow_dint64_t) {
	E := x.ex
	var i, j uint16

	// x = 2^(E-63) * hi

	// find the 1st lookup index i = floor(x*2^7)
	if x.hi > 0xb504f333f9de6484 { // hi/2^63 > sqrt(2)
		E++
		i = uint16(x.hi >> (63 + 1 - 7)) // the +1 accounts for the division x/2
	} else {
		i = uint16(x.hi >> (63 - 7))
	}

	// now 90 <= i <= 181

	x.ex = x.ex - E

	// now sqrt(2)/2 < x < sqrt(2)

	var z pow_dint64_t
	pow_mul_dint_11(&z, x, &pow__INVERSE_2_1[i-90]) // exact
	// The low limb of z is zero, since x has 53 significant bits, and
	// _INVERSE_2_1[i-90] has 9 significant bits, thus the product fits
	// in 64 bits. We have 0.9921875 <= z <= 1.0078125 here.

	// find the 2nd lookup index j = floor(x*2^13)
	j = uint16(z.hi >> (63 - 13 - z.ex))

	pow_mul_dint_11(&z, &z, &pow__INVERSE_2_2[j-8128]) // exact
	// here z.lo might be non-zero
	// we have 0.9998779296875 <= z <= 1.0001220703125 here

	// subtract 1, since 1/2 < z < 2 this is exact
	pow_add_dint(&z, &pow_M_ONE, &z)

	// _INVERSE_2_2[j-8128] has at most 14 significant bits, thus in principle
	// before the subtraction of 1, z might have up to 53+9+14 = 76 significant
	// bits. However for sqrt(2)/2 < x < 1, since x has 53 significant
	// bits, x is an integer multiple of 2^-53; then _INVERSE_2_1[i-90] is an
	// integer multiple of 2^-8, then x*_INVERSE_2_1[i-90] is an integer multiple
	// of 2^-61. If 1 <= x < sqrt(2), x is an integer multiple of 2^-52 and
	// _INVERSE_2_1[i-90] an integer multiple of 2^-9, thus again
	// x*_INVERSE_2_1[i-90] an integer multiple of 2^-61.
	// Now _INVERSE_2_2[j-8128] is an integer multiple of 2^-14, thus
	// z0 := x*_INVERSE_2_1[i-90]*_INVERSE_2_2[j-8128] is an integer multiple of
	// 2^-61*2^-14=2^-75.
	// Write z0 = 1 + t*2^-75 with t integer.
	// Since 0.9998779296875 <= z0 <= 1.0001220703125, we deduce |t| <= 2^62,
	// thus z0-1 is exactly representable on 64 bits.

	// now |z| <= 0.0001220703125 = 2^-13

	// E*log(2)
	pow_mul_dint_int64(r, &pow_LOG2, E)
	// The rounding error in mul_dint_int64() is at most 1 ulp.
	// Since |E| <= 1074, this is at most ulp(1074*log(2))=2^-118,
	// and |r| <= 1074*log(2) < 2^9.55.
	// We also have the approximation error on log(2), which is < 2^-129.97,
	// and multiplied by |E| <= 1074, thus < 2^-119.90.
	// This yields an absolute error < 2^-118+2^-119.90 < 2^-117.65.
	// The relative rounding error in mul_dint_int64() is bounded by 1 ulp thus
	// 2^-127, and that on log(2) is bounded by 1/2 ulp thus 2^-128, which
	// yields (1+2^-127)*(1+2^-128)-1 < 2^-126.41.

	var p pow_dint64_t

	pow_p_2(&p, &z) // relative error < 2^-124.82, absolute error < 2^-137.95,
	// and |p| < 0.0001221

	pow_add_dint(&p, &pow__LOG_INV_2_2[j-8128], &p)
	// here we have |_LOG_INV_2_2[j-8128]| < 2^-6.99 and |p_in| < 0.0001221,
	// thus |p| < 2^-6.96, and the rounding error of add_dint() is bounded
	// by 2 ulps, thus < 2^-133 (absolute) and < 2^-126 (relative).

	pow_add_dint(&p, &pow__LOG_INV_2_1[i-90], &p)
	// here we have |_LOG_INV_2_1[i-90]| < 2^-1.51 and |p_in| < 2^-6.96,
	// thus |p| < 2^-1.47, and the rounding error of add_dint() is bounded
	// by 2 ulps, thus < 2^-128 (absolute) and < 2^-126 (relative).

	pow_add_dint(r, &p, r)
	// here |p| < 2^-1.47 and |r_in| < 2^9.55, thus |r| < 2^9.56.
	// The rounding error of add_dint() is bounded is bounded by 2 ulps,
	// thus < 2^-117 (absolute) or 2^-126 (relative).

	// We have the following rounding errors:
	// (a) rounding error on E*log(2) which is bounded by 2^-117.65 (absolute)
	//     and 2^-126.41 (relative)
	// (b) error on p_2() bounded by 2^-137.95 (absolute) and 2^-124.82 (relative)
	// (c1) approximation error on _LOG_INV_2_1[i-90],
	//     bounded by 2^-130 (absolute) and 2^-128 (relative)
	// (c2) approximation error on _LOG_INV_2_2[j-8128],
	//     bounded by 2^-136 (absolute) and 2^-128 (relative)
	// (d1) rounding error on _LOG_INV_2_1[i-90]+p, bounded by 2^-128 (absolute)
	//      and 2^-126 (relative)
	// (d2) rounding error on _LOG_INV_2_2[j-8128]+p, bounded by 2^-133 (absolute)
	//      and 2^-126 (relative)
	// (e) rounding error on p + r, bounded by 2^-117 (absolute) and 2^-126
	//     (relative)
	// We distinguish two cases here: E<>0 and E=0.
	//
	// If E<>0, then |r_in| > 2^-0.53 and |p| < 2^-1.47, thus |r| > 2^-1.59.
	// The absolute errors (b), (c1), (c2), (d1), (d2) are bounded by
	// 2^-137.95 + 2^-130 + 2^-136 + 2^-128 + 2^-133 < 2^-127.63, which thus
	// converts to 2^-127.63/2^-1.59 < 2^-126.04 as relative error.
	// Together with the relative error (a) e1=2^-126.41 on E*log(2) and
	// (e) e2=2^-126 on p+r, this yields with e3=2^-126.04:
	// |(1+e1)*(1+e2)*(1+e3)-1| < 2^-124.55.
	//
	// If E=0, then the rounding error (a) on E*log(2) vanishes, and likewise
	// the rounding error (e) on p + r, since r=0. We further distinguish two
	// cases: either i <> {127, 127}, or 127 <= i <= 128.
	//
	// If E=0 and i <> {127, 128}: the errors (a) and (e) vanish since r=0.
	// Using interval arithmetic to analyze each of the possible (i,j) pairs,
	// using the fact that the errors (c1) and (c2) are bounded by 1/2 ulp
	// of the corresponding values, and that the errors (d1) and (d2) are
	// bounded by 2 ulps of the corresponding result, we find (see routine
	// max_rel_err_p2_case1 in the accompanying file dint.sage) that the
	// maximal relative error is bounded by 2^-123.89, obtained for i=126
	// and j=8256.
	//
	// If E=0 and (i=127 or i=128), then we have _INVERSE_2_1[i-90]=1 thus
	// _LOG_INV_2_1[i-90]=0, and the errors (c1) and (d1) also vanish.
	// It only remains errors (b), (c2) and (d2). We further distinguish
	// two sub-cases: either j <> {8191, 8192}, or 8191 <= j <= 8192.
	//
	// If E=0, i in {127,128} and j <> {8191, 8192}, then using the same method
	// as in case E=0 and i <> {127, 128}, we find that the relative error
	// is bounded by 2^-122.88 (attained for j=8193). See routine
	// max_rel_err_p2_case2() in the accompanying file dint.sage.
	//
	// It remains the case E=0, i in {127,128} and j in {8191, 8192}. In this
	// case the errors (c2) and (d2) are also zero, it only remains error (b),
	// which is bounded by 2^-124.82 (relative).
	//
	// In summary, the relative error is bounded:
	// * if E<>0, by 2^-124.55
	// * if E=0 and i <> {127, 128}, by 2^-123.89
	// * if E=0, i in {127, 128}, j <> {8191, 8192}, by 2^-122.88
	// * if E=0, i in {127, 128}, j in {8191, 8192}, by 2^-124.82
	//
	// In all cases, the relative error is bounded by 2^-122.88,
	// where the largest bound comes from the case E=0, i in {127, 128},
	// and j <> {8191, 8192}.
}

// put in r an approximation of log(x), with relative error < 2^-250.74
func pow_log_3(r, x *pow_qint64_t) {
	E := x.ex

	// Find the lookup index: upper 8 bits of x
	var i, j uint16

	// x = 2^(E-63) * hh

	if x.hh > 0xb504f333f9de6484 {
		E++
		i = uint16(x.hh >> (63 + 1 - 7)) // the +1 accounts for the division x/2
	} else {
		i = uint16(x.hh >> (63 - 7))
	}

	// now 90 <= i <= 181

	x.ex = x.ex - E

	// now sqrt(2)/2 < x < sqrt(2)

	var z pow_qint64_t
	pow_mul_qint(&z, x, &pow__INVERSE_3_1[i-90])
	// The above operation is exact since x has 53 significant bits,
	// and _INVERSE_3_1[i - 90] has 9 significant bits.
	// We have 0.9921875 <= z <= 1.0078125.

	// find the 2nd lookup index j = floor(x*2^13)
	j = uint16(z.hh >> (63 - 13 - z.ex))

	pow_mul_qint(&z, &z, &pow__INVERSE_3_2[j-8128]) // exact
	// here z.hl might be non-zero
	// we have 0.9998779296875 <= z <= 1.0001220703125 here

	// subtract 1, since 1/2 < z < 2 this is exact
	pow_add_qint(&z, &pow_M_ONE_Q, &z)
	// z fits into 64 bits (same analysis as in log_2)

	// now |z| <= 0.0001220703125 = 2^-13

	// E*log(2)
	pow_mul_qint_2(r, E, &pow_LOG2_Q)
	// The rounding error in mul_qint_2() is at most 2 ulps.
	// Since |E| <= 1074, this is at most 2*ulp_256(1074*log(2))=2^-245,
	// and |r| <= 1074*log(2) < 2^9.55.
	// We also have the approximation error on log(2), which is < 2^-256.14,
	// and multiplied by |E| <= 1074, thus < 2^-246.07.
	// This yields an absolute error < 2^-245+2^-246.07 < 2^-244.43.
	// The relative rounding error in mul_qint_2() is bounded by 2 ulps thus
	// 2^-254, and that on log(2) is bounded by 1/2 ulp thus 2^-256, which
	// yields (1+2^-254)*(1+2^-256)-1 < 2^-253.67.

	var p pow_qint64_t
	pow_p_3(&p, &z) // relative error < 2^-252.66, and |p| < 0.0001221

	// We have to accumulate r which approximates E*log(2),
	// _LOG_INV_3_1[i-90] which approximates -log(_INVERSE_3_1[i-90]),
	// _LOG_INV_3_2[j-8128] which approximates -log(_INVERSE_3_2[i-8128]),
	// and p which approximates log (z). We start by the smallest
	// values to minimize the rounding error.

	pow_add_qint(&p, &pow__LOG_INV_3_2[j-8128], &p)
	// here we have |_LOG_INV_3_2[j-8128]| < 0.0078432 and |p_in| < 0.0001221,
	// thus |p| < 0.0079653, and the rounding error of add_qint() is bounded
	// by 2 ulps, thus < 2^-261 (absolute) and 2^-254 (relative).

	pow_add_qint(&p, &pow__LOG_INV_3_1[i-90], &p)
	// here we have |_LOG_INV_3_1[i-90]| < 0.34945 and |p_in| < 0.0079653,
	// thus |p| < 0.3574153, and the rounding error of add_qint() is bounded
	// by 2 ulps, thus < 2^-256 (absolute) and 2^-254 (relative).

	pow_add_qint(r, &p, r)
	// here |p| < 0.3574153 and |r_in| < 2^9.55, thus |r| < 2^9.56.
	// The rounding error of add_qint() is bounded by 2 ulps,
	// thus < 2^-245 (absolute) or 2^-254 (relative).

	// We have the following rounding errors:
	// (a) rounding error on E*log(2) which is bounded by 2^-244.43 (absolute)
	//     and 2^-253.67 (relative)
	// (b) error on p_3() bounded by 2^-265.67 (absolute) and 2^-252.66 (rel)
	// (c1) approximation error on _LOG_INV_3_1[i-90], bounded by 2^-258
	//     (absolute) and 2^-256 (relative) [1/2 ulp]
	// (c2) approximation error on _LOG_INV_3_2[j-8128], bounded by 2^-263
	//     (absolute) and 2^-256 (relative) [1/2 ulp]
	// (d1) rounding error on _LOG_INV_3_1[i-90] + p, bounded by 2^-256
	//      (absolute) and 2^-254 (relative)
	// (d2) rounding error on _LOG_INV_3_2[j-8128] + p, bounded by 2^-261
	//      (absolute) and 2^-254 (relative)
	// (e) rounding error on p + r, bounded by 2^-245 (absolute) and
	//     2^-254 (relative)
	// We distinguish two cases here: E<>0 and E=0.
	//
	// If E<>0, then |r_in| > 0.69314 and |p| < 0.3574153, thus |r| > 0.33572.
	// The absolute errors (b), (c1), (c2), (d1), (d2) are bounded by
	// 2^-265.67 + 2^-258 + 2^-263 + 2^-256 + 2^-261 < 2^-255.63, which thus
	// converts to 2^-255.63/0.33572 < 2^-254.05 as relative error.
	// Together with the relative error e1=2^-253.67 on E*log(2) and e2=2^-254
	// on p+r, this yields with e3=2^-254.05:
	// |(1+e1)*(1+e2)*(1+e3)-1| < 2^-252.31.
	//
	// If E=0, then the rounding error (a) on E*log(2) vanishes, and likewise
	// the rounding error (e) on p + r, since r=0. We further distinguish two
	// cases: either i <> {127, 127}, or 127 <= i <= 128.
	//
	// If E=0 and i <> {127, 128}: the errors (a) and (e) vanish since r=0.
	// Using interval arithmetic to analyze each of the possible (i,j) pairs,
	// using the fact that the errors (c1) and (c2) are bounded by 1/2 ulp
	// of the corresponding values, and that the errors (d1) and (d2) are
	// bounded by 2 ulps of the corresponding result, we find (see routine
	// max_rel_err_p3_case1 in the accompanying file qint.sage) that the
	// maximal relative error is bounded by 2^-251.88, obtained for i=126
	// and j=8256.
	//
	// If E=0 and (i=127 or i=128), then we have _INVERSE_3_1[i-90]=1 thus
	// _LOG_INV_3_1[i-90]=0, and the errors (c1) and (d1) also vanish.
	// It only remains errors (b), (c2) and (d2). We further distinguish
	// two sub-cases: either j <> {8191, 8192}, or 8191 <= j <= 8192.
	//
	// If E=0, i in {127,128} and j <> {8191, 8192}, then using the same method
	// as in case E=0 and i <> {127, 128}, we find that the relative error
	// is bounded by 2^-250.74 (attained for j=8193). See routine
	// max_rel_err_p3_case2() in the accompanying file dint.sage.
	//
	// It remains the case E=0, i in {127,128} and j in {8191, 8192}. In this
	// case the errors (c2) and (d2) are also zero, it only remains error (b),
	// which is bounded by 2^-252.66 (relative).
	//
	// In summary, the relative error is bounded:
	// * if E<>0, by 2^-252.31
	// * if E=0 and i <> {127, 128}, by 2^-251.88
	// * if E=0, i in {127, 128}, j <> {8191, 8192}, by 2^-250.74
	// * if E=0, i in {127, 128}, j in {8191, 8192}, by 2^-252.66
	//
	// In all cases, the relative error is bounded by 2^-250.74
	// where the largest bound comes from the case E=0, i in {127, 128},
	// and j <> {8191, 8192}.
}

const (
	pow_RHO0 = -0x1.74910ee4e8a27p+9
	// pow_RHO1 was -0x1.577453f1799a6p+9.
	// We increase the initial value of RHO1 to avoid spurious underflow in
	// the result value el. However, it is not possible to obtain a lower
	// bound on |el| from the input value rh, thus this modified value of RHO1
	// is obtained experimentally.
	pow_RHO1 = -0x1.483b8cca421afp+9
	pow_RHO2 = 0x1.62e42e709a95bp+9
	pow_RHO3 = 0x1.62e4316ea5df9p+9

	pow_INVLOG2 = 0x1.71547652b82fep+12

	pow_LOG2H = 0x1.62e42fefa39efp-13
	pow_LOG2L = 0x1.abc9e3b39803fp-68
)

// Given RHO1 <= rh <= RHO2, |rl/rh| < 2^-23.8899 and |rl| < 2^-14.4187,
// this routine computes an approximation eh+el of exp(rh+rl) such that:
//
// | (eh+el) / exp(rh+rl) - 1 | < 2^-63.78597.
//
// Moreover |el/eh| <= 2^-49.2999.
//
// See Lemma 7 from reference [5].
//
// The result eh+el is multiplied by s (which is +1 or -1),
// where s=-1 can only happen when x < 0 and y is an integer.
func pow_exp_1(rh, rl, s float64) (eh, el float64) {
	// Section 7.12.17 from the C standard (N3220) says: "Relational operators
	// may raise the "invalid" floating-point exception when argument
	// values are NaNs". We thus first check rh != rh to detect NaNs,
	// hoping this will not raise invalid.
	if rh != rh || rh > pow_RHO2 {
		// again, first check rh == rh to detect NaNs
		if rh == rh && rh > pow_RHO3 {
			// If rh > RHO3, we are sure there is overflow,
			// For s=1 we return eh = el = DBL_MAX, which yields
			// res_min = res_max = +Inf for rounding up or to nearest,
			// and res_min = res_max = DBL_MAX for rounding down or toward zero,
			// which will yield the correct rounding.
			// For s=-1 we return eh = el = -DBL_MAX, which similarly gives
			// res_min = res_max = -Inf or res_min = res_max = -DBL_MAX,
			// which is the correct rounding.

			eh = float64(0x1.fffffffffffffp+1023 * s)
			el = float64(0x1.fffffffffffffp+1023 * s)
		} else {
			// If RHO2 < rh <= RHO3, we are in the intermediate region
			// where there might be overflow or not, thus we set eh = el = NaN,
			// which will set res_min = res_max = NaN, the comparison
			// res_min == res_max will fail: we defer to the 2nd phase.
			eh = math.NaN()
			el = eh
		}
		return eh, el
	}

	if rh < pow_RHO1 {
		if rh < pow_RHO0 {
			eh = float64(+0.0 * s)
			el = float64(0x1p-1074 * (0.5 * s))
			// For s=1, we have eh=el=+0 except for rounding up,
			// thus res_min=+0 or -0, res_max=+0 in the main code,
			// the rounding test succeeds, and we return res_max which is the
			// expected result in the underflow case.
			// For s=1 and rounding up, we have eh=+0, el=2^-1074,
			// thus res_min = res_max = 2^-1074, which is the expected result too.
			// For s=-1, we have eh=el=-0 except for rounding down,
			// thus res_min=-0 or +0, res_max=-0 in the main code,
			// the rounding test succeeds, and we return res_max which is the
			// expected result in the underflow case.
			// For s=-1 and rounding down, we have eh=-0, el=-2^-1074,
			// thus res_min = res_max = -2^-1074, which is the expected result too.
		} else { // RHO0 <= rh < RHO1 or s < 0: we defer to the 2nd phase
			eh = math.NaN()
			el = eh
		}
		return eh, el
	}

	// Note: if the rounding mode is to nearest, we can save about 2 cycles
	// (on an i7-8700) by replacing the computation of k by the following
	// classical trick:
	// const double magic = 0x1.8p+52;
	// double k = __builtin_fma (rh, INVLOG2, magic) - magic;
	k := math.RoundToEven(float64(rh * pow_INVLOG2))

	var zh, zl float64
	zh = math.FMA(pow_LOG2H, -k, rh)
	zl = math.FMA(pow_LOG2L, -k, rl)

	K := int64(k) // Note: k is an integer, this is just a conversion.
	M := (K >> 12) + 0x3ff
	i2 := (K >> 6) & 0x3f
	i1 := K & 0x3f

	t1h, t1l, t2h, t2l := pow_T1[i2][0], pow_T1[i2][1], pow_T2[i1][0], pow_T2[i1][1]
	eh, el = pow_d_mul(t2h, t2l, t1h, t1l)

	qh, ql := pow_q_1(zh + zl)

	eh, el = pow_d_mul(eh, el, qh, ql)

	// we should have 1 < M < 2047 here, since we filtered out
	// potential underflow/overflow cases at the beginning of this function

	_d := math.Float64frombits(uint64(M) << 52)
	_d = float64(_d * s)
	eh = float64(eh * _d)
	el = float64(el * _d)
	return eh, el
}

// put in r an approximation of exp(x), for |x| < 744.45,
// with relative error < 2^-121.70
func pow_exp_2(r, x *pow_dint64_t) {
	var K, y pow_dint64_t

	if x.ex >= 10 { // underflow or overflow
		pow_cp_dint(r, x)
		if x.sgn == 0x1 {
			r.ex = -1076
		} else {
			r.ex = 1025
		}
		r.sgn = 0
		return
	}

	// the following multiplication does not need to be fully accurate,
	// since it is only used to round x*2^12/log(2) to the nearest integer k
	pow_mul_dint_11(&K, x, &pow_LOG2_INV)
	// mul_dint_11() is exact, assuming the low part of x is zero, but it is not
	// here, thus we ignore low(x)*LOG2_INV < ulp64(744.45)*LOG2_INV < 2^-41.47.
	// Since LOG2_INV approximates 2^12/log(2) with absolute error < 2^-52.96
	// and |x| < 744.45, the error from LOG2_INV is bounded by 2^-43.41.
	// This gives a total error < 2^-41.13. This error is multiplied by LOG2
	// below, and divided by 2^12, thus yields an error < 2^-53.65 on K in
	// the add_dint() call.

	k := pow_dint_toi(&K) // k = trunc(K) [rounded towards zero, exact]

	// |k| <= 4399162

	// the following multiplication needs to be fully accurate, since we need
	// to compute x - k*log(2)/2^12 to full accuracy
	pow_mul_dint_int64(&K, &pow_LOG2, k)
	// The rounding error of mul_dint_int64() is bounded by 6 ulps, thus since
	// |K| <= 4399162*log(2) < 3049267, the error on K is bounded by 2^-103.41.
	// This error is divided by 2^12 below, thus yields < 2^-115.41.
	K.ex -= 12
	K.sgn = pow_b2u(K.sgn == 0)

	pow_add_dint(&y, x, &K) // exact because Sterbenz theorem applies
	// If all computations were exact above, we would have
	// K = -(x/log(2)-eps/2^12)*log(2) with |eps| < 1 and eps of the same
	// sign as x, thus x+K = eps*log(2)/2^12, and thus |y| < log(2)/2^12,
	// with y of same sign as x.
	// But we have a total rounded error < 2^-53.65 + 2^-115.41 < 2^-53.64
	// thus |y| < log(2)/2^12 + 2^-53.64 < 0.00016923.

	M := k >> 12
	i2 := (k >> 6) & 0x3f
	i1 := k & 0x3f

	pow_q_2(r, &y) // relative error bounded by 2^-122.29, with |r| < 1.0002

	pow_mul_dint(r, &pow_T1_2[i2], r)
	// the rounding error of mul_dint() is bounded by 6 ulps, which translates
	// into 6*2^-127 for the relative error;
	// the approximation error for T1_2[i2] is bounded by 2^-128 relatively.

	pow_mul_dint(r, &pow_T2_2[i1], r)
	// the rounding error of mul_dint() is bounded by 6 ulps, which translates
	// into 6*2^-127 for the relative error;
	// the approximation error for T2_2[i2] is bounded by 2^-128 relatively.

	// Total relative errors:
	// 2^-122.29 from q_2()
	// 6*2^-127 and 2^-128 from the multiplication by T1_2[i2]
	// 6*2^-127 and 2^-128 from the multiplication by T2_2[i1].
	// With e1=2^-122.29, e2=6*2^-127 and e3=2^-128, this gives:
	// (1+e1)*(1+e2)^2*(1+e3)^2 - 1 < 2^-121.70.

	r.ex = r.ex + M // exact
}

// put in r an approximation of exp(x), for |x| < 1024,
// with relative error < 2^-241.10
func pow_exp_3(r, x *pow_qint64_t) {
	var K, y pow_qint64_t

	// the following multiplication does not need to be fully accurate,
	// since it is only used to round x*2^12/log(2) to the nearest integer k
	pow_mul_qint_11(&K, x, &pow_LOG2_INV_Q)
	// mul_qint_11() is exact, assuming the low part of x is zero, but it is not
	// here, thus we ignore low(x)*LOG2_INV_Q < ulp64(744.45)*LOG2_INV_Q
	// < 2^-41.47.
	// Since LOG2_INV_Q approximates 2^12/log(2) with absolute error < 2^-52.96
	// and |x| < 744.45, the error from LOG2_INV_Q is bounded by 2^-43.41.
	// This gives a total error < 2^-41.47 + 2^-43.41 < 2^-41.13. This error is
	// multiplied by LOG2_Q below, thus yields an error < 2^-53.65 on K in
	// the add_qint() call.

	k := pow_qint_toi(&K) // k = trunc(K) [rounded towards zero, exact]

	// |k| <= 4399162

	// the following multiplication needs to be fully accurate, since we need
	// to compute x - k*log(2)/2^12 to full accuracy
	pow_mul_qint_2(&K, k, &pow_LOG2_Q)
	// The rounding error of mul_qint_2() is bounded by 2 ulps, thus since
	// |K| <= 4399162*log(2) < 3049267, the error on K is bounded by 2^-233.
	// This error is divided by 2^12 below, thus yields < 2^-245.
	K.ex -= 12
	K.sgn = pow_b2u(K.sgn == 0)

	pow_add_qint(&y, x, &K) // exact because Sterbenz theorem applies
	// If all computations were exact above, we would have
	// K = -(x/log(2)-eps/2^12)*log(2) with |eps| < 1 and eps of the same
	// sign as x, thus x+K = eps*log(2)/2^12, and thus |y| < log(2)/2^12,
	// with y of same sign as x.
	// But we have a total rounded error < 2^-53.65 + 2^-245 < 2^-53.64
	// thus |y| < log(2)/2^12 + 2^-53.64 < 0.00016923.

	M := k >> 12
	i2 := (k >> 6) & 0x3f
	i1 := k & 0x3f

	pow_q_3(r, &y) // relative error bounded by 2^-241.11, with |r| < 1.0002

	pow_mul_qint(r, &pow_T1_3[i2], r)
	// the rounding error of mul_qint() is bounded by 14 ulps, which translates
	// into 14*2^-255 for the relative error;
	// the approximation error for T1_3[i2] is bounded by 2^-256 relatively.

	pow_mul_qint(r, &pow_T2_3[i1], r)
	// the rounding error of mul_qint() is bounded by 14 ulps, which translates
	// into 14*2^-127 for the relative error;
	// the approximation error for T2_3[i2] is bounded by 2^-128 relatively.

	// Total relative errors:
	// 2^-241.11 from q_3()
	// 14*2^-255 and 2^-256 from the multiplication by T1_3[i2]
	// 14*2^-255 and 2^-256 from the multiplication by T2_3[i1].
	// With e1=2^-241.11, e2=14*2^-255 and e3=2^-256, this gives:
	// (1+e1)*(1+e2)^2*(1+e3)^2 - 1 < 2^-241.10.

	r.ex = r.ex + M // exact
}

// The following are pairs (m,y) from the set S defined in [4]
// such that m^y is not exact nor a midpoint, but is at relative
// distance < 2^-112.55 from an exact value or a midpoint.
// All these values should fail the 2nd rounding test, and thus enter
// the exact_pow() routine.
//
// Note: in [4] the 2nd part of the set S is (x,y) = (m,2^F*n)
// for F integer, -5 <= F < 0, n odd integer, 3 <= n <= 34, m odd integer.
// We believe it should be read instead:
// (x,y) = (2^E*m,2^F*n) for E,F integers, -5 <= F < 0, n odd integer,
// 3 <= n <= 34, m odd integer.
// The bound 35 from [2,3] was improved to 34 in [4].
//
// All these inputs are in the F < 0 case.
//
// The last entry is the denominator q of y as exact rational.
// If (x,y) is a worst case, any (2^(j*q)*x,y) is also one.
// For some x=2^E*n with n odd, if E is not divisible by q=2^-F,
// then no E+j*q will be, so the corresponding entry will be rejected
// by the "check that E is divisible by 2^-F" test.
// The only remaining one is the first one, where 2^-F divides E.

// Computes x^y and returns 1 if the result fits into 54 bits, i.e. computes
// exactly x^y for exact and midpoint cases.
// Implements Algorithm detectRoundingBoundaryCase from [4].
// Requires that the relative error between x^y and the approximation z of
// x^y is less than 2^-117: z = x^y * (1 + eps) with |eps| < 2^-117.
// Can return 1 only when (x,y) are in the set S from [4]:
// (a) either y is an integer, 2 <= y <= 34, or
// (b) x=2^E*m with m odd and y = 2^F*n with -5 <= F < 0, n odd, 3 <= n <= 34
// exact is non-zero iff x^y is exactly representable in binary64.
// Note: [2] says 2 <= y <= 35 and 3 <= n <= 35, but the value 35 is not
// possible, since 3^35 has 56 bits.
func pow_exact_pow(r *float64, x, y float64, z *pow_dint64_t, exact bool) bool {
	_s := int64(1)
	if z.sgn != 0 {
		_s = -1
	}

	// Check if |x| = 2^E
	E, m := pow_extract(x) // x = 2^E*m with m odd

	// x is a power of 2
	if m == 1 {
		G := float64(float64(E) * y)

		if pow_is_int(G) {
			if z.sgn != 0 {
				*r = -1.0
			} else {
				*r = 1.0
			}
			var g int64
			if G <= -1075 { // underflow
				*r = float64(float64(float64(_s)*0x1p-1074) * 0.5)
				g = -1075
			} else if 1024 <= G { // overflow
				*r = float64(float64(_s)*0x1p1023) + float64(float64(_s)*0x1p1023)
				g = 1024
			} else {
				g = int64(G)
				*r = pow_pow2(*r, g)
			}
			_ = g // the C uses g only to set errno (CORE_MATH_SUPPORT_ERRNO)
			return true
		}
		return false
	}

	if y < 0.0 || y > 34.0 {
		return false
	}

	F, n := pow_extract(y) // y = 2^F*n with n odd

	// since y <= 34, if F >= 0, we have 2^F*n <= 34

	if n > 34 || F < -5 {
		return false
	}

	if F < 0 { // case (b)
		// check that E is divisible by 2^-F
		if uint64(E)&(^uint64(0)>>(64+F)) != 0 {
			return false
		}

		g := int64(uint64(E>>-F) * n) // since F < 0, the shift by -F is ok
		// g = E*y
		G, k := pow_round_54(z) // z is rounded to k*2^G

		// In case exact=0, check condition at line 2 from [4]:
		// if |2^G*k-z| >= 2^-116*z, then return false
		// This test is not needed if the relative error from
		// the 2nd phase is less than 2^-116, since if |2^G*k-z| >= 2^-116*z
		// the rounding test from the 2nd phase did succeed.
		if !exact {
			cnt := bits.LeadingZeros64(uint64(k))
			d := pow_dint64_t{hi: uint64(k) << cnt, lo: 0, ex: G + 63 - int64(cnt),
				sgn: 1 - z.sgn}
			pow_add_dint(&d, z, &d) // exact by Sterbenz theorem
			// multiply d by 2^116
			d.ex += 116
			// compare in absolute value with z
			if pow_cmp_dint_abs(&d, z) >= 0 {
				return false
			}
		}

		if G > g {
			return false
		}

		// The following code is used when k is a multiple of a power of 2,
		// to reduce to 2^X*r with odd r. It checks whether k is an odd number
		// multiplied by 2^(g-G).
		if uint64(k)&^(^uint64(1)<<(g-G)) == uint64(1)<<(g-G) {
			*r = float64((k >> (g - G)) * _s)
			*r = pow_pow2(*r, g)
			return true // goto end
		}
		return false
	}

	// case (a)

	// no overflow in n << F since 2^F*n <= 34
	t := n << F
	k := int64(1)

	// Compute k = m^t which should fit into 54 bits.
	// Invariant: k*m^t
	for t != 0 {
		if t&0x1 != 0 {
			// k = m * k;
			hi, lo := bits.Mul64(m, uint64(k))
			if hi != 0 || lo > math.MaxInt64 { // m*k overflows
				return false
			}
			k = int64(lo)
		}
		t = t >> 1
		// m *= m;
		if t != 0 {
			hi, lo := bits.Mul64(m, m)
			if hi != 0 { // m*m overflows
				return false
			}
			m = lo
		}
	}

	// check k has at most 54 bits
	if k>>54 != 0 {
		return false
	}

	*r = float64(k * _s)
	G := E * int64(n<<F)
	*r = pow_pow2(*r, G)

	// end: (the C sets errno there, with CORE_MATH_SUPPORT_ERRNO)

	return true
}

// xmax[y] for 1<=y<=33 is the largest odd m such that m^y fits in 53 bits
var pow_xmax = [...]uint64{0, 0xffffffffffffffff,
	94906265, 208063, 9741, 1551, 455, 189, 97,
	59, 39, 27, 21, 15, 13, 11, 9, 7, 7, 5, 5,
	5, 5, 4, 3, 3, 3, 3, 3, 3, 3, 3, 3, 3}

// return non-zero if x^y is exact (and exactly representable as a double)
func pow_is_exact(x, y float64) bool {
	// All cases such that x^y might be exact are:
	// (a) |x| = 1
	// (b) y integer, 0 <= y <= 33
	// (c) y<0: x=1 or (x=2^e and |y|=n*2^-k with 2^k dividing e)
	// (d) y>0: y=n*2^f with -5 <= f <= -1 and 1 <= n <= 33
	// In cases (b)-(d), the low 42 bits of the encoding of y are zero,
	// thus we use that for an early exit test.

	v, w := math.Float64bits(x), math.Float64bits(y)
	if (v<<1) != 0x7fe0000000000000 &&
		(w<<22) != 0 {
		return false
	}

	if (v << 1) == 0x7fe0000000000000 { // |x| = 1
		return true
	}

	if y >= 0 && pow_is_int(y) {
		// let x = m*2^e with m an odd integer, x^y is exact when
		// - y = 0 or y = 1
		// - m = 1 or -1 and -1074 <= e*y < 1024
		// - if |x| is not a power of 2, 2 <= y <= 33 and
		//   m^y should fit in 53 bits
		m := v & 0xfffffffffffff
		e := int64((v<<1)>>53) - 0x433
		if e >= -1074 {
			m |= 0x10000000000000
		} else { // subnormal numbers
			e++
		}
		t := bits.TrailingZeros64(m)
		m = m >> t
		e += int64(t)
		// For normal numbers, we have x = m*2^e.
		if y == 0 || y == 1 {
			return true
		}
		if m == 1 {
			return y <= 1074 && -1074 <= y*float64(e) && y*float64(e) < 1024
		}
		// now for y < 0 or 33 < y it cannot be exact
		if y < 0 || 33 < y {
			return false
		}
		// now 2 <= y <= 33
		y_int := int(y)
		if m > pow_xmax[y_int] {
			return false
		}
		// |x^y| = m^y * 2^(e*y)
		my := m * m
		for i := 2; i < y_int; i++ {
			my = my * m
		}
		// my = m^y
		t = 64 - bits.LeadingZeros64(my)
		// 2^(t-1) <= m^y < 2^t thus 2^(e*y + t - 1) <= |x^y| < 2^(e*y + t)
		ez := e*int64(y_int) + int64(t)
		if ez <= -1074 || 1024 < ez {
			return false
		}
		// since m is odd, x^y is an odd multiple of 2^(e*y)
		return e*int64(y_int) >= -1074
	}

	n := w & 0xfffffffffffff
	f := int64((w<<1)>>53) - 0x433
	if f >= -1074 {
		n |= 0x10000000000000
	} else { // subnormal numbers
		f++
	}
	t := bits.TrailingZeros64(n)
	n = n >> t
	f += int64(t)
	// |y| = n*2^f with n odd

	m := v & 0xfffffffffffff
	e := int64((v<<1)>>53) - 0x433
	if e >= -1074 {
		m |= 0x10000000000000
	} else { // subnormal numbers
		e++
	}
	t = bits.TrailingZeros64(m)
	m = m >> t
	e += int64(t)
	// |x| = m*2^e with m odd

	// if y < 0 and y is not an integer, the only case where x^y might be
	// exact is when x = 2^e and n*e*2^f is an integer
	if y < 0 {
		if m != 1 {
			return false
		}
		// now e <> 0 since the case |x|=1 has already been treated
		var ez int64
		if f >= 0 {
			// if f >= 12, since n*e <> 0, (n*e)<<f cannot be in [-1074,1024)
			if f < 12 {
				ez = int64((-n * uint64(e)) << f)
			} else {
				ez = 1024
			}
		} else { // f < 0 thus 2^-f should divide e
			t = bits.TrailingZeros64(uint64(e))
			if -f > int64(t) {
				return false // 2^-f does not divide e
			}
			ez = int64(uint64(-e>>(-f)) * n)
		}
		return -1074 <= ez && ez < 1024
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
		dm := float64(m)
		s := math.Round(math.Sqrt(dm))
		if float64(s*s) != dm {
			return false
		}
		// The above call of sqrt() might set the inexact flag, but in case
		// it happens, m is not a square, thus x^y cannot be exact.
		m = uint64(s) // m remains odd (square root of an odd number)
	}

	// Now |x^y| = (m*2^e)^n with m, n odd integers
	// now for 33 < n it cannot be exact, unless m=1
	if m > 1 {
		if 33 < n {
			return false
		}
		// now n <= 33
		if m > pow_xmax[n] {
			return false
		}
	}
	// |x^y| = m^n * 2^(e*n) with m odd
	my, n0 := m, n
	for ; n0 > 1; n0-- {
		my = my * m
	}
	// |x^y| = my * 2^(e*n)
	t = 64 - bits.LeadingZeros64(my) // number of significant bits of m^n
	// x^y is an odd multiple of 2^(e*n) thus we should have e*n >= -1074,
	// we also have 2^(t-1) <= m^n thus 2^(e*n+t-1) <= |x^y| < 2^(e*n+t)
	// and we need e*n+t <= 1024
	return -1074 <= e*int64(int32(n)) && e*int64(int32(n))+int64(t) <= 1024
}

var pow_cs = [2]float64{1.0, -1.0}

// The error bounds 2^-63.797 and 2^-57.579 are those from Algorithm
// phase_1 from reference [5].
var pow_err = [2]float64{0x1.27p-64, // 2^-63.797 < 0x1.27p-64
	0x1.57p-58, // 2^-57.579 < 0x1.57p-58
}

// Pow is cr_pow: x**y, correctly rounded.
func Pow(x, y float64) float64 {
	s := 1.0 // sign of the result
	x0 := x  // original value of x

	_x := math.Float64bits(x)
	_y := math.Float64bits(y)

	if _x >= 0x7ff0000000000000 || _y >= 0x7ff0000000000000 {

		if math.IsNaN(x) {
			// IEEE 754-2019: pow(x,+/-0) = 1 if x is not a signaling NaN
			if y == 0.0 && !pow_is_signaling(x) {
				return 1.0
			}

			// pow(sNaN, y) = qNaN. This is implicit in IEEE 754-2019,
			// Section 7.2: "the default result of an operation that signals the
			// invalid operation exception shall be a quiet NaN" and "These
			// operations are: a) any general-computational operation on a signaling
			// NaN".
			//
			// Moreover, in 6.2.3:
			// "An operation that propagates a NaN operand to its result and has a
			// single NaN as an input should produce a NaN with the payload of the
			// input NaN if representable in the destination format. If two or more
			// inputs are NaN, then the payload of the resulting NaN should be
			// identical to the payload of one of the input NaNs if representable in
			// the destination format. This standard does not specify which of the
			// input NaNs will provide the payload."
			//
			// Returning x + y has the double effect to quiet the signaling bit
			// and to raise the invalid exception if x=sNaN or y=sNaN.
			return x + y
		}

		if math.IsNaN(y) {
			// IEEE 754-2019: pow(1,y) = 1 for any y (even a quiet NaN)
			if x == 1.0 && !pow_is_signaling(y) {
				return 1.0
			}

			// pow(x, sNaN) = qNaN (see above)
			return y + y
		}

		switch _x {

		// x = +inf
		case 0x7ff0000000000000:
			if y == 0.0 {
				return 1.0
			}

			if y < 0.0 {
				return 0.0
			}

			if y > 0.0 {
				return math.Inf(1)
			}

		// x = -inf
		case 0xfff0000000000000:

			// first check y=+/-inf since is_int uses roundeven_finite
			// which might raise spurious invalid for Inf input
			if _y == 0x7ff0000000000000 {
				return y // -Inf^Inf = Inf
			}

			if _y == 0xfff0000000000000 {
				return +0.0 // -Inf^-Inf = +0
			}

			// y is an odd integer
			if pow_is_int(y) && !pow_is_int(float64(y*0.5)) {

				// y is a negative odd integer
				if y < 0.0 {
					return math.Copysign(0, -1)
				}

				// y is a positive odd integer
				return math.Inf(-1)
			}

			// y is a negative even integer or is negative non-integer
			if y < 0.0 {
				return 0.0
			}

			// y is a positive even integer or is positive non-integer
			if y > 0.0 {
				return math.Inf(1)
			}
		}

		switch _y {

		// y = +inf
		case 0x7ff0000000000000:
			if x == 0.0 {
				return 0.0
			}

			if x == -1.0 || x == 1.0 {
				return 1.0
			}

			if -1.0 < x && x < 1.0 {
				return 0.0
			}

			if x < -1.0 || 1.0 < x {
				return math.Inf(1)
			}

		// y = -inf
		case 0xfff0000000000000:
			if x == 0.0 {
				return math.Inf(1)
			}

			if x == -1.0 || x == 1.0 {
				return 1.0
			}

			if -1.0 < x && x < 1.0 {
				return math.Inf(1)
			}

			if x < -1.0 || 1.0 < x {
				return 0.0
			}
		}
	} // From now on, x and y are finite values

	// first deal with the case x <= 0
	if x <= 0.0 {
		// pow(x,+/-0) is 1 if x is not a signaling NaN.
		if y == 0.0 {
			return 1.0
		}

		switch _x {

		// x = +0.0
		case 0x0:

			// y is an odd integer
			if pow_is_int(y) && !pow_is_int(float64(y*0.5)) {

				// y is a negative odd integer
				if y < 0.0 {
					pow_raise_divbyzero()
					return math.Inf(1)
				}

				// y is a positive odd integer
				return 0.0
			}

			// y is positive (non-integer or a positive even integer)
			if y > 0.0 {
				return 0.0
			}

			// y is negative, finite and an even integer or a non-integer
			pow_raise_divbyzero()
			return math.Inf(1)

		// x = -0.0
		case 0x8000000000000000:

			// y is an odd integer
			if pow_is_int(y) && !pow_is_int(float64(y*0.5)) {

				// y is a negative odd integer
				if y < 0.0 {
					pow_raise_divbyzero()
					return math.Inf(-1)
				}

				// y is a positive odd integer
				return math.Copysign(0, -1)
			}

			// y is positive (non-integer or a positive even integer)
			if y > 0.0 {
				return 0.0
			}

			// y is negative, finite and an even integer or a non-integer
			pow_raise_divbyzero()
			return math.Inf(1)

		}

		if !pow_is_int(y) {
			pow_raise_invalid()
			return math.NaN()
		}

		// set sign to 1 for y even, to -1 for y odd
		y_parity := 0
		if math.Abs(y) < 0x1p53 {
			y_parity = int(int64(y) & 0x1)
		}
		s = pow_cs[y_parity]

		// Set x to |x| for the rest of the computation
		x = -x
	} // end of case x <= 0

	// This is Algorithm phase_1 from reference [5].
	var res_h, res_l float64

	var lh, ll float64

	flag := pow_get_flag()
	u0 := pow_test_underflow(flag)

	// approximate log(x)
	lh, ll, cancel := pow_log_1(x)

	// We should avoid a spurious underflow/overflow in y*log(x).
	// Underflow: for x<>1, the smallest absolute value of log(x) is obtained
	// for x=1-2^-53, with |log(x)| ~ 2^-53. Thus to avoid a spurious underflow
	// we require |y| >= 2^-969.
	// Overflow: the largest absolute value of log(x) is obtained for x=2^-1074,
	// with |log(x)| < 745. Thus to avoid a spurious overflow we require
	// |y| < 2^1014.
	ey := int((_y >> 52) & 0x7ff)
	if ey < 0x36 || ey >= 0x7f5 {
		lh = math.NaN()
		ll = lh
	}

	// approximate y * log(x)
	rh, rl := pow_s_mul(y, lh, ll)

	// We prove in Lemma 5 from reference [5] that if the exact product y*lh
	// satisfies 2^-969 <= |y*lh| <= 709.7827, then 2^-970 <= |rh| <= 709.79,
	// |rl| <= 2^-14.4187, |rl/rh| <= 2^-23.8899, |rh+rl| <= 709.79 and:
	//
	// |rh + rl - y log(x)| <= emul
	//
	// with emul = 2^-63.799 if x is not in (1/sqrt(2), sqrt(2))
	// and  emul = 2^-57.580 if 1/sqrt(2) < x < sqrt(2)

	res_h, res_l = pow_exp_1(rh, rl, s) // 1 <= res_h < 2
	// See Lemma 7 from reference [5] for the error analysis of exp_1().

	// avoid a spurious underflow: if |rh| < 2^-511, then exp(rh+rl) will
	// round to 1
	_rh := math.Float64bits(rh)
	if ((_rh >> 52) & 0x7ff) < 0x200 {
		pow_set_flag(flag)
	}

	var res_min, res_max float64
	res_min = res_h + math.FMA(pow_err[cancel], -res_h, res_l)
	res_max = res_h + math.FMA(pow_err[cancel], res_h, res_l)
	// if res_h < 0, we have res_max < res_min, but since we only check
	// equality between res_min and res_max, it does not matter

	exact := pow_is_exact(x, y)
	if exact {
		// restore inexact flag
		pow_set_flag(flag)
	}

	// restore underflow flag
	if !u0 && res_h == res_h && math.Abs(res_h) >= 0x1p-1022 {
		pow_clear_underflow()
	}

	if res_min == res_max {
		// when res_min * ex is in the subnormal range, exp_1() returns NaN
		// to avoid double-rounding issues
		return res_max
	}
	// the idea of returning res_max instead of res_min is due to Laurent
	// Thery: it is better in case of underflow since res_max = +0 always.

	// Easy cases
	if y == 1.0 {
		return float64(s * x)
	}

	if y == 2.0 {
		z := float64(x * x)
		return z
	}

	if y == 0.5 {
		return math.Sqrt(x)
	}

	if y == 0.0 {
		return 1.0
	}

	var rd bool // used in the 2nd and 3rd phases

	// Second iteration of rounding
	var X, Y pow_dint64_t
	pow_dint_fromd(&X, x) // exact: |x| = 2^(X->ex-63) * X->hi (X->lo = 0)
	pow_dint_fromd(&Y, y) // exact: |y| = 2^(Y->ex-63) * Y->hi (Y->lo = 0)

	X.sgn = 0x0 // force the sign of X to +1

	var R pow_dint64_t
	pow_log_2(&R, &X) // relative error bounded by 2^-122.88

	pow_mul_dint_21(&R, &R, &Y)
	// The rounding error of mul_dint_21() is bounded by 2 ulps, which is at most
	// 2*2^-127 in terms of relative error. Thus the relative error on R is
	// bounded by (1+e1)*(1+e2)-1 with e1=2^-122.88 and e2=2*2^-127,
	// which gives: R = y*log|x| * (1+eps1) with |eps1| < 2^-122.72

	pow_exp_2(&R, &R) // relative error < 2^-121.70:
	// R = exp(R_in) * (1+eps2) with |eps2| < 2^-121.70

	// We thus have R = |x|^y * exp(y*log|x|*eps1) * (1+eps2).
	// Since y*log|x| < 744.45, we have |y*log|x|*eps1| < 744.45*2^-122.72
	// < eps3 = 2^-113.179 thus the relative error is bounded by
	// exp(eps3)*(1+eps2)-1 < 2^-113.17.
	// This corresponds to an error of at most 2^-113.17*2^128 < 29126 ulps.

	// Remark: since eps3 = 2^-113.179, it would suffice to get about 113 bits
	// of accuracy in exp_2(). We tried to reduce the degree of the minimax
	// polynomial in q_2() from 7 to 6, or to use only 64 bits for the degree-3
	// coefficient, but in both cases the accuracy was too small.

	// Rounding test

	// 2^R.ex <= R < 2^(R.ex+1)

	// case R < 2^-1075: underflow case
	if R.ex < -1075 {
		return float64(0.5 * (s * 0x1p-1074))
	}

	if R.ex < -1022 { // subnormal case
		// for x^y = 2^-1022, we can have R < 2^-1022 here

		// -1075 <= R.ex <= -1023 thus 2^-1075 <= R < 2^-1022
		ex := uint64(-(1022 + R.ex)) // 1 <= ex <= 53
		// the significand has to be shifted right by ex bits
		m := R.lo>>(10+ex) | R.hi<<(54-ex)

		// We always have underflow when ex >= 2. However for ex=1,
		// where 2^-1023 <= R < 2^-1022, we might not have underflow
		// for rounding up if R >= 2^-1022 - 2^-1075, and for rounding
		// to nearest for R >= 2^-1022 - 2^-1076.

		// In principle, the bound 28 which holds for the normal case below
		// should be replaced by ceil(28/2^ex) since the relative error bound
		// is the same as for the normal case, but since the round bit is 'shifted'
		// by 'ex' bits to the left, we get 'ex' extra bits after the round bit.
		// Since ex>=1 we replace 28 by 14.

		rd = m+14 > (2 * 14)

	} else {
		const ERR_BND_2 = 28
		lo := R.lo>>10 | R.hi<<54
		// lo contains the 64 bits after the round bit
		rd = lo+ERR_BND_2 > (2 * ERR_BND_2)
		// The value 28 comes from floor(29126/2^10): rd is 0 when lo <= 28 or
		// lo >= 2^64 - 28, which means that the approximation R is at distance
		// < 29*2^10 = 29696 ulps of a rounding boundary
	}

	R.sgn = pow_b2u(s == -1.0)

	if rd {
		// dint_tod should deal with underflow/overflow/errno issues
		return pow_dint_tod(&R, exact)
	}

	// Detect rounding boundary cases
	var e float64

	if pow_exact_pow(&e, x0, y, &R, exact) {
		return e
	}

	// Note: exact and midpoint cases should be filtered by
	// exact_pow() above, and should not enter the 2nd iteration.
	// Thus check.sh might fail when POW_ITERATION | 2 == 0
	// or POW_ITERATION | 4 == 0.

	// Hard to round cases
	var qX, qY pow_qint64_t
	pow_qint_fromd(&qX, x) // exact
	pow_qint_fromd(&qY, y) // exact

	qX.sgn = 0x0 // force the sign of X to +1

	var qR pow_qint64_t
	pow_log_3(&qR, &qX) // relative error bounded by 2^-250.74

	pow_mul_qint_41(&qR, &qR, &qY)
	// The rounding error of mul_qint_41() is bounded by 2 ulps, which is at most
	// 2*2^-255 in terms of relative error. Thus the relative error on qR is
	// bounded by (1+e1)*(1+e2)-1 with e1=2^-250.74 and e2=2*2^-255,
	// which gives a relative error less than 2^-250.59:
	// qR = y*log|x| * (1+eps1) with |eps1| < 2^-250.59

	// If |qR| >= 1024 we have underflow/overflow
	if qR.ex >= 10 {
		// to avoid clang bug 157395, we use if (a) return b; else return c;
		// instead of return (a) ? b : c, where both b and c are evaluated
		if qR.sgn == 0 {
			return volatile64(0x1p1023) + 0x1p1023
		} else {
			return float64(volatile64(0x1p-1074) * 0.5)
		}
	}

	var qZ pow_qint64_t
	pow_exp_3(&qZ, &qR) // relative error < 2^-241.10:
	// qZ = exp(qR) * (1+eps2) with |eps2| < 2^-241.10

	// We thus have qZ = |x|^y * exp(y*log|x|*eps1) * (1+eps2).
	// Since y*log|x| < 744.45, we have |y*log|x|*eps1| < 744.45*2^-250.59
	// < eps3 = 2^-241.049 thus the relative error is bounded by
	// exp(eps3)*(1+eps2)-1 < 2^-240.07.
	// This corresponds to an error of at most 2^-240.07*2^256 < 62433 ulps.

	// extra rounding test
	const ERR_BND_3 = 60 // floor(62433/2^10)
	r1 := qZ.hh<<54 | qZ.hl>>10
	r2 := qZ.hl<<54 | qZ.lh>>10
	r3 := qZ.lh<<54 | qZ.ll>>10
	rd = !((r1 == 0 && r2 == 0 && r3 <= ERR_BND_3) ||
		(^r1 == 0 && ^r2 == 0 && r3+(2*ERR_BND_3) <= ERR_BND_3))

	if rd {
		qZ.sgn = pow_b2u(s == -1.0)
		qZ.ll = qZ.ll >> 10 << 10 // qZ.ll & (~0ull << 10)

		return pow_qint_tod(&qZ)
	}

	// We can end up here for x^y very close to 1. For |qR| < 2^-55,
	// we have 1-2^-54 < exp(qR) < 1+2^-53, thus exp(qR) rounds either
	// to nextbelow(1), to 1 or to nextabove(1).
	if qR.ex < -56 { // the upper limb h of qR encodes h/2^63, thus a number
		// in [1, 2)
		if qR.sgn == 0x0 {
			return volatile64(1.0) + 0x1p-100
		}
		return volatile64(1.0) - 0x1p-100
	}

	// The C prints the message below and exits.
	panic(fmt.Sprintf("Unexpected worst-case found.\n"+
		"Please report to core-math@inria.fr:\n"+
		"Worst-case of pow found: x,y=%x,%x\n", x, y))
}
