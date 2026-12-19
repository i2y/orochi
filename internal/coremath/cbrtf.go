// Translation of src/binary32/cbrt/cbrtf.c of CORE-MATH (doc.go).
//
// Correctly-rounded cubic root of binary32 value.
//
// Copyright (c) 2023 Alexei Sibidanov.
//
// This file is part of the CORE-MATH project
// (https://core-math.gitlabpages.inria.fr/), distributed under the MIT license
// in LICENSE.

package coremath

import (
	"math"
	"math/bits"
)

// The C saves the flags (get_rounding_mode, fegetexceptflag of FE_ALL_EXCEPT)
// and restores them (set_flags, fesetexceptflag) when the result is exact, but
// only under CORE_MATH_CHECK_INEXACT, which is off by default: the point is to
// leave inexact unraised for an exact result. Inexact is not checked (doc.go),
// so the code is dropped. It would not need the fenv functions of fenv.go
// either: between the save and the restore, the computation raises no flag but
// inexact. It is on doubles of a magnitude between 2^-50 and 2^43 (z is in
// [1, 2), r0 and f are of a magnitude of 1, and the scale cvt2.f is a power of
// 2 times a constant, in the range of 2^-342 to 2^342 that the double holds),
// so it neither overflows nor underflows nor divides by zero, none of its
// operands is a NaN or an infinity, and ub and lb, the conversions of r to
// float32, are in the range of float32, as the cube root of a float32 is.
// (The invalid exception of x + x for a signaling NaN is raised before the
// save, and the return of x + x is not an exact case.)

// Cbrtf is cr_cbrtf: the cube root of x, correctly rounded.
func Cbrtf(x float32) float32 {
	escale := [3]float64{1.0, 0x1.428a2f98d728bp+0 /* 2^(1/3) */, 0x1.965fea53d6e3dp+0 /* 2^(2/3) */}
	u := math.Float32bits(x)
	au, sgn := u<<1, u>>31
	e := au >> 24
	if au < 1<<24 || au >= 0xff<<24 {
		if au >= 0xff<<24 {
			return x + x /* inf, nan */
		}
		if au == 0 {
			return x /* +-0 */
		}
		nz := bits.LeadingZeros32(au) - 7 /* subnormal */
		au <<= nz
		e -= uint32(nz - 1)
	}
	mant := au & 0xffffff
	cvt1u := uint64(mant)<<28 | uint64(0x3ff)<<52
	e += 899
	et, it := e/3, e%3
	isc := math.Float64bits(escale[it])
	isc += uint64(et-342) << 52
	isc |= uint64(sgn) << 63
	cvt2f := math.Float64frombits(isc)
	c := [...]float64{0x1.2319d352ea5d5p-1, 0x1.67ad8ee258d1ap-1, -0x1.9342edf9cbad9p-2, 0x1.b6388fc510a75p-3,
		-0x1.6002455599e2fp-4, 0x1.7b096936192c4p-6, -0x1.e5577187e8bf8p-9, 0x1.169ef81d6c34ep-12}
	z := math.Float64frombits(cvt1u)
	r0 := -0x1.9931c6c2d19d1p-6 / z
	z2 := float64(z * z)
	z4 := float64(z2 * z2)
	f := ((c[0] + float64(z*c[1])) + float64(z2*(c[2]+float64(z*c[3])))) + float64(z4*((c[4]+float64(z*c[5]))+float64(z2*(c[6]+float64(z*c[7]))))) + r0
	r := float64(f * cvt2f)
	ub := float32(r)
	lb := float32(r - float64(cvt2f*1.4182e-9))
	if ub == lb {
		return ub
	}
	const u0 = -0x1.ab16ec65d138fp+3
	h := float64(f*f*f) - z
	f -= float64(f * r0 * u0 * h)
	r = float64(f * cvt2f)
	cvt1u = math.Float64bits(r)
	ub = float32(r)
	m0 := int64(cvt1u << 19)
	m1 := m0 >> 63
	if (m0 ^ m1) < int64(1)<<31 {
		cvt1u = (cvt1u + uint64(1)<<31) & 0xffffffff00000000
		ub = float32(math.Float64frombits(cvt1u))
	}
	return ub
}
