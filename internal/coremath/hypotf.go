// Translation of src/binary32/hypot/hypotf.c of CORE-MATH (doc.go).
//
// Correctly-rounded Euclidean distance function (hypot) for binary32 values.
//
// Copyright (c) 2022-2025 Alexei Sibidanov.
//
// This file is part of the CORE-MATH project
// (https://core-math.gitlabpages.inria.fr/), distributed under the MIT license
// in LICENSE.

package coremath

import "math"

// Hypotf is cr_hypotf: sqrt(x^2 + y^2), correctly rounded.
func Hypotf(x, y float32) float32 {
	ax, ay := hypotf_fabsf(x), hypotf_fabsf(y)
	tx, ty := math.Float32bits(ax), math.Float32bits(ay)
	if tx >= (0xff<<23) || ty >= (0xff<<23) {
		// either x or y is Inf or NaN
		snan_x := tx > (0xff<<23) && (tx>>22)&1 == 0
		snan_y := ty > (0xff<<23) && (ty>>22)&1 == 0
		if snan_x || snan_y {
			return x + y // will return qNaN
		}
		if tx == (0xff << 23) {
			return ax
		}
		if ty == (0xff << 23) {
			return ay
		}
		return ax + ay
	}
	// __builtin_fmaxf and __builtin_fminf: neither is a NaN here, and both are
	// >= +0.
	at := max(ax, ay)
	var c float32
	ay = min(ax, ay)
	xd, yd := float64(at), float64(ay)
	x2, y2 := float64(xd*xd), float64(yd*yd)
	r2 := x2 + y2
	if yd < xd*0x1.fffffep-13 {
		// Since xd<=0x1.fffffep127, we have
		// yd < 0x1.fffffep127*0x1.fffffep-13=0x1.fffffc000002p+115,
		// thus sqrt(xd^2+yd^2) < 0x1.fffffefffffcdp+127 < 2^128,
		// thus for rounding towards zero or downwards, overflow cannot happen.
		c = fmaf32(0x1p-13, ay, at)
		return c
	}
	r := math.Sqrt(r2)
	t := math.Float64bits(r)
	c = float32(r)
	if t > 0x47efffffe0000000 { // t > 0x1.fffffep+127
		return c
	}
	if ((t + 1) & 0xfffffff) > 2 {
		return c
	}
	cd := float64(c)
	if (float64(cd*cd)-x2)-y2 == 0.0 {
		return c
	}
	ir2, dr2 := 0.5/r2, (x2-r2)+y2
	rs := float64(r * ir2)
	dz := dr2 - math.FMA(r, r, -r2)
	dr := float64(rs * dz)
	rh := r + dr
	rl := dr + (r - rh)
	t = math.Float64bits(rh)
	if (t & 0xfffffff) == 0 {
		if rl > 0.0 {
			t += 1
		}
		if rl < 0.0 {
			t -= 1
		}
	}
	return float32(math.Float64frombits(t))
}

// hypotf_fabsf is __builtin_fabsf.
func hypotf_fabsf(x float32) float32 {
	return math.Float32frombits(math.Float32bits(x) &^ (1 << 31))
}
