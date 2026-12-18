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
	"math/big"
)

func npy_log(x float64) float64     { return math.Log(x) }
func npy_exp(x float64) float64     { return math.Exp(x) }
func npy_log1p(x float64) float64   { return math.Log1p(x) }
func npy_expm1(x float64) float64   { return math.Expm1(x) }
func npy_pow(x, y float64) float64  { return math.Pow(x, y) }
func npy_sqrt(x float64) float64    { return math.Sqrt(x) }
func npy_cos(x float64) float64     { return math.Cos(x) }
func npy_acos(x float64) float64    { return math.Acos(x) }
func npy_fabs(x float64) float64    { return math.Abs(x) }
func npy_floor(x float64) float64   { return math.Floor(x) }
func npy_ceil(x float64) float64    { return math.Ceil(x) }
func npy_fmod(x, y float64) float64 { return math.Mod(x, y) }
func npy_sin(x float64) float64     { return math.Sin(x) }
func npy_tan(x float64) float64     { return math.Tan(x) }
func npy_atan(x float64) float64    { return math.Atan(x) }
func npy_asin(x float64) float64    { return math.Asin(x) }

func npy_logf(x float32) float32    { return float32(math.Log(float64(x))) }
func npy_expf(x float32) float32    { return float32(math.Exp(float64(x))) }
func npy_log1pf(x float32) float32  { return float32(math.Log1p(float64(x))) }
func npy_powf(x, y float32) float32 { return float32(math.Pow(float64(x), float64(y))) }
func npy_sqrtf(x float32) float32   { return float32(math.Sqrt(float64(x))) }

func npy_isnan(x float64) bool { return math.IsNaN(x) }

// fma32 computes a fused float32 multiply-add. Go exposes hardware-style FMA
// only for float64, so use exact arbitrary-precision arithmetic and round once
// to float32. This helper is used only where clang contracts a float32
// multiplication into an addition or subtraction in the C source.
func fma32(a, b, c float32) float32 {
	if math.IsNaN(float64(a)) || math.IsNaN(float64(b)) || math.IsNaN(float64(c)) {
		return float32(math.NaN())
	}
	// big.Float cannot represent infinities. These cases follow IEEE fused
	// multiply-add behavior.
	aInf, bInf, cInf := math.IsInf(float64(a), 0), math.IsInf(float64(b), 0), math.IsInf(float64(c), 0)
	if aInf || bInf {
		if a == 0 || b == 0 {
			return float32(math.NaN())
		}
		sign := 1.0
		if math.Signbit(float64(a)) != math.Signbit(float64(b)) {
			sign = -1
		}
		if cInf && math.Signbit(float64(c)) != (sign < 0) {
			return float32(math.NaN())
		}
		return float32(math.Inf(int(sign)))
	}
	if cInf {
		return c
	}

	const prec = 1024
	fa := new(big.Float).SetPrec(prec).SetFloat64(float64(a))
	fb := new(big.Float).SetPrec(prec).SetFloat64(float64(b))
	fc := new(big.Float).SetPrec(prec).SetFloat64(float64(c))
	fa.Mul(fa, fb)
	fa.Add(fa, fc)
	out, _ := fa.Float32()
	return out
}
