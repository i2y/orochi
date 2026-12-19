// Elementary-function translation layer for NumPy 2.5.5's random code.
//
// This file provides the npy_math-style wrappers required by the translation
// of numpy/random/src/distributions/distributions.c and related files.
//
// Copyright (c) 2005-2025, NumPy Developers.
// All rights reserved. Distributed under the 3-clause BSD license in
// LICENSE.txt and the licenses in LICENSE.md.

package random

import (
	"math"

	"github.com/i2y/orochi/internal/coremath"
)

// orochi: the functions of libm are internal/coremath's, the translation of
// CORE-MATH's correctly rounded functions, where NumPy calls the platform's
// libm (macOS's rounds correctly for all but a small fraction of arguments:
// internal/vm/libm.go). sqrt rounds correctly and fabs, floor, ceil and fmod
// are exact, in Go's math as in libm.

func npy_log(x float64) float64     { return coremath.Log(x) }
func npy_exp(x float64) float64     { return coremath.Exp(x) }
func npy_log1p(x float64) float64   { return coremath.Log1p(x) }
func npy_expm1(x float64) float64   { return coremath.Expm1(x) }
func npy_pow(x, y float64) float64  { return coremath.Pow(x, y) }
func npy_sqrt(x float64) float64    { return math.Sqrt(x) }
func npy_cos(x float64) float64     { return coremath.Cos(x) }
func npy_acos(x float64) float64    { return coremath.Acos(x) }
func npy_fabs(x float64) float64    { return math.Abs(x) }
func npy_floor(x float64) float64   { return math.Floor(x) }
func npy_ceil(x float64) float64    { return math.Ceil(x) }
func npy_fmod(x, y float64) float64 { return math.Mod(x, y) }
func npy_sin(x float64) float64     { return coremath.Sin(x) }
func npy_tan(x float64) float64     { return coremath.Tan(x) }
func npy_atan(x float64) float64    { return coremath.Atan(x) }
func npy_asin(x float64) float64    { return coremath.Asin(x) }

func npy_logf(x float32) float32    { return float32(math.Log(float64(x))) }
func npy_expf(x float32) float32    { return float32(math.Exp(float64(x))) }
func npy_log1pf(x float32) float32  { return float32(math.Log1p(float64(x))) }
func npy_powf(x, y float32) float32 { return float32(math.Pow(float64(x), float64(y))) }
func npy_sqrtf(x float32) float32   { return float32(math.Sqrt(float64(x))) }

func npy_isnan(x float64) bool { return math.IsNaN(x) }

// fma32 is C's fmaf: x*y + z with one rounding, to float32. Go's math.FMA is for
// float64 only. The product of two float32s is exact in float64 (24 + 24 bits), so the
// sum p + z is the only rounding; it is made in round-to-odd (the float64 nearest the
// exact sum, moved by one unit toward it when it is inexact and even), and float64's 53
// bits are more than the 24 + 2 that make its rounding to float32 the correct one. It is
// used only where clang contracts a float32 multiplication into an addition or
// subtraction in the C source.
func fma32(x, y, z float32) float32 {
	p := float64(x) * float64(y) // exact
	s := p + float64(z)
	if s == 0 || math.IsInf(s, 0) || math.IsNaN(s) {
		return float32(s) // exact, or an infinity or NaN as IEEE 754's fma gives it
	}
	// The error of the sum (TwoSum): the exact p + z is s + e.
	b := s - p
	e := (p - (s - b)) + (float64(z) - b)
	if bits := math.Float64bits(s); e != 0 && bits&1 == 0 {
		if (e > 0) == (s > 0) {
			bits++ // away from zero
		} else {
			bits--
		}
		s = math.Float64frombits(bits)
	}
	return float32(s)
}
