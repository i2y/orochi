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

func npy_logf(x float32) float32    { return coremath.Logf(x) }
func npy_expf(x float32) float32    { return coremath.Expf(x) }
func npy_log1pf(x float32) float32  { return coremath.Log1pf(x) }
func npy_powf(x, y float32) float32 { return coremath.Powf(x, y) }
func npy_sqrtf(x float32) float32   { return float32(math.Sqrt(float64(x))) }

func npy_isnan(x float64) bool { return math.IsNaN(x) }

// fma32 is C's fmaf: internal/coremath's Fmaf (Go's math.FMA is for float64
// only). It is used only where clang contracts a float32 multiplication into an
// addition or subtraction in the C source.
func fma32(x, y, z float32) float32 { return coremath.Fmaf(x, y, z) }
