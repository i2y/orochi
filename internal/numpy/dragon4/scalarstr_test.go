// This file translates portions of numpy/_core/src/multiarray/dragon4.c from NumPy 2.5.5.
//
// Copyright (c) 2014 Ryan Juckett
//
// Permission is hereby granted, free of charge, to any person obtaining a copy
// of this software and associated documentation files (the "Software"), to
// deal in the Software without restriction, including without limitation the
// rights to use, copy, modify, merge, publish, distribute, sublicense, and/or
// sell copies of the Software, and to permit persons to whom the Software is
// furnished to do so, subject to the following conditions:
//
// The above copyright notice and this permission notice shall be included in
// all copies or substantial portions of the Software.
//
// THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
// IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
// FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
// AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
// LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING
// FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS
// IN THE SOFTWARE.
//
// This file contains a modified version of Ryan Juckett's Dragon4
// implementation, obtained from https://www.ryanjuckett.com,
// which has been ported from C++ to C and which has
// modifications specific to printing floats in numpy.
//
// Ryan Juckett's original code was under the Zlib license; he gave numpy
// permission to include it under the MIT license instead.

package dragon4

import (
	"math"
	"testing"
)

func scalarPositionalOptions() *Options {
	return posOptions(true, false, -1, -1, TrimModeLeaveOneZero, false, -1, -1)
}

func scalarScientificOptions() *Options {
	return sciOptions(true, -1, -1, TrimModeDptZeros, false, -1, -1)
}

// scalarStrHalf reproduces the current (post-legacy-2.2) positional/scientific
// choice in halftype_str/repr in scalartypes.c.src. This is test scaffolding
// for the scalar-facing expectations; it is not part of the dragon4 API.
func scalarStrHalf(bits uint16) string {
	v := float32FromHalfBits(bits)
	abs := math.Abs(float64(v))
	if abs == 0 || (abs < 1e3 && abs >= 1e-4) {
		return PositionalHalf(bits, scalarPositionalOptions())
	}
	return ScientificHalf(bits, scalarScientificOptions())
}

// scalarStrFloat32 reproduces floattype_str/repr's choice in scalartypes.c.src.
func scalarStrFloat32(v float32) string {
	abs := math.Abs(float64(v))
	if math.IsNaN(float64(v)) || v == 0 || (abs < 1e6 && abs >= 1e-4) {
		return PositionalFloat32(v, scalarPositionalOptions())
	}
	return ScientificFloat32(v, scalarScientificOptions())
}

// scalarStrFloat64 reproduces doubletype_str/repr's choice in scalartypes.c.src.
func scalarStrFloat64(v float64) string {
	abs := math.Abs(v)
	if math.IsNaN(v) || v == 0 || (abs < 1e16 && abs >= 1e-4) {
		return PositionalFloat64(v, scalarPositionalOptions())
	}
	return ScientificFloat64(v, scalarScientificOptions())
}

// The legacy='2.2' mode in NumPy 2.5.5 keeps the 1e16 positional cutoff for
// half and single as well as double.
func scalarStrHalfLegacy22(bits uint16) string {
	v := float32FromHalfBits(bits)
	abs := math.Abs(float64(v))
	if v == 0 || (abs < 1e16 && abs >= 1e-4) {
		return PositionalHalf(bits, scalarPositionalOptions())
	}
	return ScientificHalf(bits, scalarScientificOptions())
}

func scalarStrFloat32Legacy22(v float32) string {
	abs := math.Abs(float64(v))
	if math.IsNaN(float64(v)) || v == 0 || (abs < 1e16 && abs >= 1e-4) {
		return PositionalFloat32(v, scalarPositionalOptions())
	}
	return ScientificFloat32(v, scalarScientificOptions())
}

// TestScalarStr translates TestRealScalars.test_str for the three in-scope
// floating-point types.
func TestScalarStr(t *testing.T) {
	values := []struct {
		name     string
		halfBits uint16
		f32      float32
		f64      float64
		want     string
	}{
		{"zero", 0x0000, 0, 0, "0.0"},
		{"negative zero", 0x8000, float32(math.Copysign(0, -1)), math.Copysign(0, -1), "-0.0"},
		{"one", 0x3c00, 1, 1, "1.0"},
		{"minus one", 0xbc00, -1, -1, "-1.0"},
		{"infinity", 0x7c00, float32(math.Inf(1)), math.Inf(1), "inf"},
		{"minus infinity", 0xfc00, float32(math.Inf(-1)), math.Inf(-1), "-inf"},
		{"nan", 0x7e00, float32(math.NaN()), math.NaN(), "nan"},
	}
	for _, tc := range values {
		t.Run(tc.name, func(t *testing.T) {
			if got := scalarStrHalf(tc.halfBits); got != tc.want {
				t.Errorf("float16 got %q, want %q", got, tc.want)
			}
			if got := scalarStrFloat32(tc.f32); got != tc.want {
				t.Errorf("float32 got %q, want %q", got, tc.want)
			}
			if got := scalarStrFloat64(tc.f64); got != tc.want {
				t.Errorf("float64 got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestScalarCutoffs translates the explicitly reproducible expectations of
// TestRealScalars.test_scalar_cutoffs. In Python that test compares against
// str(float(v)); these strings are Python 3's corresponding results.
func TestScalarCutoffs(t *testing.T) {
	cases := []struct {
		name string
		in   float64
		want string
	}{
		{"significant digits integer", 1.12345678901234567890, "1.1234567890123457"},
		{"significant digits fraction", 0.0112345678901234567890, "0.011234567890123457"},
		{"scientific lower boundary", 1e-5, "1e-05"},
		{"positional lower boundary", 1e-4, "0.0001"},
		{"positional upper boundary", 1e15, "1000000000000000.0"},
		{"scientific upper boundary", 1e16, "1e+16"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := scalarStrFloat64(tc.in); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestGH28679 translates TestRealScalars.test_gh_28679 for half and single.
func TestGH28679(t *testing.T) {
	cases := []struct {
		name string
		got  func() string
		want string
	}{
		{"half -0.000099", func() string { return scalarStrHalf(mustHalfBitsDecimal("-0.000099")) }, "-9.9e-05"},
		{"half 0.0001", func() string { return scalarStrHalf(mustHalfBitsDecimal("0.0001")) }, "0.0001"},
		{"half 999", func() string { return scalarStrHalf(mustHalfBitsDecimal("999")) }, "999.0"},
		{"half -1000", func() string { return scalarStrHalf(mustHalfBitsDecimal("-1000")) }, "-1e+03"},
		{"single 0.000099", func() string { return scalarStrFloat32(mustParseFloat32("0.000099")) }, "9.9e-05"},
		{"single -0.000100001", func() string { return scalarStrFloat32(mustParseFloat32("-0.000100001")) }, "-0.000100001"},
		{"single 999999", func() string { return scalarStrFloat32(mustParseFloat32("999999")) }, "999999.0"},
		{"single -1000000", func() string { return scalarStrFloat32(mustParseFloat32("-1000000")) }, "-1e+06"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.got(); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestLegacy22Mode translates the in-scope cases in
// TestRealScalars.test_legacy_2_2_mode.
func TestLegacy22Mode(t *testing.T) {
	cases := []struct {
		name string
		got  func() string
		want string
	}{
		{"half 65504", func() string { return scalarStrHalfLegacy22(mustHalfBitsDecimal("65504")) }, "65500.0"},
		{"single 1e15", func() string { return scalarStrFloat32Legacy22(mustParseFloat32("1e15")) }, "1000000000000000.0"},
		{"single 1e16", func() string { return scalarStrFloat32Legacy22(mustParseFloat32("1e16")) }, "1e+16"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.got(); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

// TestPrintFloatTypes translates the real-valued parts of test_float_types,
// test_nan_inf_float, and test_float_type_print from test_print.py.
func TestPrintFloatTypes(t *testing.T) {
	for _, tc := range []struct {
		x    float64
		want string
	}{
		{0, "0.0"},
		{1, "1.0"},
		{-1, "-1.0"},
		{1e20, "1e+20"},
	} {
		if got := scalarStrFloat32(float32(tc.x)); got != tc.want {
			t.Errorf("float32(%v): got %q, want Python-compatible %q", tc.x, got, tc.want)
		}
		if got := scalarStrFloat64(tc.x); got != tc.want {
			t.Errorf("float64(%v): got %q, want Python-compatible %q", tc.x, got, tc.want)
		}
	}

	if got := scalarStrFloat32(mustParseFloat32("1e16")); got != "1e+16" {
		t.Errorf("float32(1e16): got %q, want %q", got, "1e+16")
	}
	if got := scalarStrFloat64(1e16); got != "1e+16" {
		t.Errorf("float64(1e16): got %q, want %q", got, "1e+16")
	}

	for _, tc := range []struct {
		f32  float32
		f64  float64
		want string
	}{
		{float32(math.Inf(1)), math.Inf(1), "inf"},
		{float32(math.Inf(-1)), math.Inf(-1), "-inf"},
		{float32(math.NaN()), math.NaN(), "nan"},
	} {
		if got := scalarStrFloat32(tc.f32); got != tc.want {
			t.Errorf("float32 special: got %q, want %q", got, tc.want)
		}
		if got := scalarStrFloat64(tc.f64); got != tc.want {
			t.Errorf("float64 special: got %q, want %q", got, tc.want)
		}
	}
}

// TestFormatFloatExamples translates the examples in arrayprint.py's
// format_float_positional and format_float_scientific docstrings.
func TestFormatFloatExamples(t *testing.T) {
	cases := []struct {
		name string
		got  func() string
		want string
	}{
		{"scientific float32 pi", func() string {
			return ScientificFloat32(mustParseFloat32("3.141592653589793"), defaultSciOptions())
		}, "3.1415927e+00"},
		{"scientific exact float32 1.23e24", func() string {
			return ScientificFloat32(mustParseFloat32("1.23e24"), exactSciOptions(15))
		}, "1.230000071797338e+24"},
		{"scientific exp digits 4", func() string {
			return ScientificFloat32(mustParseFloat32("1.23e24"), sciOptions(true, -1, -1, TrimModeNone, false, -1, 4))
		}, "1.23e+0024"},
		{"positional float32 pi", func() string {
			return PositionalFloat32(mustParseFloat32("3.141592653589793"), defaultPosOptions())
		}, "3.1415927"},
		{"positional float16 pi", func() string {
			return PositionalHalf(mustHalfBitsDecimal("3.141592653589793"), defaultPosOptions())
		}, "3.14"},
		{"positional float16 0.3", func() string {
			return PositionalHalf(mustHalfBitsDecimal("0.3"), defaultPosOptions())
		}, "0.3"},
		{"positional exact float16 0.3", func() string {
			return PositionalHalf(mustHalfBitsDecimal("0.3"), exactPosOptions(10))
		}, "0.3000488281"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.got(); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
