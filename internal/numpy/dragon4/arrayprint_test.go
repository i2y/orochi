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

import "testing"

// TestArrayprintFloatingFormatCalls translates scalar formatter calls whose
// arguments can be derived directly from FloatingFormat in arrayprint.py and
// whose expected strings appear verbatim in test_arrayprint.py. It does not
// attempt to reproduce NumPy's array layout engine.
func TestArrayprintFloatingFormatCalls(t *testing.T) {
	cases := []struct {
		name string
		got  func() string
		want string
	}{
		// wp = [1.234e1, 1e2, 1e123] in unique mode. FloatingFormat's
		// first pass finds three fractional digits, exponent size three, and
		// then uses precision=3, min_digits=3, trim='k', pad_left=1.
		{"unique wp 1.234e1", func() string {
			return ScientificFloat64(1.234e1, sciOptions(true, 3, 3, TrimModeNone, false, 1, 3))
		}, "1.234e+001"},
		{"unique wp 1e2", func() string {
			return ScientificFloat64(1e2, sciOptions(true, 3, 3, TrimModeNone, false, 1, 3))
		}, "1.000e+002"},
		{"unique wp 1e123", func() string {
			return ScientificFloat64(1e123, sciOptions(true, 3, 3, TrimModeNone, false, 1, 3))
		}, "1.000e+123"},

		// The same array in fixed mode with print precision four.
		{"fixed wp 1.234e1", func() string {
			return ScientificFloat64(1.234e1, sciOptions(false, 4, -1, TrimModeNone, false, 1, 3))
		}, "1.2340e+001"},
		{"fixed wp 1e2", func() string {
			return ScientificFloat64(1e2, sciOptions(false, 4, -1, TrimModeNone, false, 1, 3))
		}, "1.0000e+002"},
		{"fixed wp 1e123", func() string {
			return ScientificFloat64(1e123, sciOptions(false, 4, -1, TrimModeNone, false, 1, 3))
		}, "1.0000e+123"},

		// Powers of ten in unique mode have no fractional digits in the
		// first pass, so precision and min_digits are zero while trim='k'
		// still leaves the decimal point.
		{"unique power 1e0", func() string {
			return ScientificFloat64(1e0, sciOptions(true, 0, 0, TrimModeNone, false, 1, 2))
		}, "1.e+00"},
		{"unique power 1e5", func() string {
			return ScientificFloat64(1e5, sciOptions(true, 0, 0, TrimModeNone, false, 1, 2))
		}, "1.e+05"},
		{"unique power 1e23", func() string {
			return ScientificFloat64(1e23, sciOptions(true, 0, 0, TrimModeNone, false, 1, 2))
		}, "1.e+23"},

		// z = arange(6, dtype=float16)/10 in fixed positional mode. The
		// expected precision-four strings are from test_floatmode.
		{"fixed half z 0.0 precision 4", func() string {
			return PositionalHalf(mustHalfBitsDecimal("0.0"), posOptions(false, true, 4, -1, TrimModeNone, false, -1, -1))
		}, "0.0000"},
		{"fixed half z 0.1 precision 4", func() string {
			return PositionalHalf(mustHalfBitsDecimal("0.1"), posOptions(false, true, 4, -1, TrimModeNone, false, -1, -1))
		}, "0.1000"},
		{"fixed half z 0.2 precision 4", func() string {
			return PositionalHalf(mustHalfBitsDecimal("0.2"), posOptions(false, true, 4, -1, TrimModeNone, false, -1, -1))
		}, "0.2000"},
		{"fixed half z 0.3 precision 4", func() string {
			return PositionalHalf(mustHalfBitsDecimal("0.3"), posOptions(false, true, 4, -1, TrimModeNone, false, -1, -1))
		}, "0.3000"},
		{"fixed half z 0.4 precision 4", func() string {
			return PositionalHalf(mustHalfBitsDecimal("0.4"), posOptions(false, true, 4, -1, TrimModeNone, false, -1, -1))
		}, "0.3999"},
		{"fixed half z 0.5 precision 4", func() string {
			return PositionalHalf(mustHalfBitsDecimal("0.5"), posOptions(false, true, 4, -1, TrimModeNone, false, -1, -1))
		}, "0.5000"},

		// At precision eight the test_floatmode expected strings expose the
		// exact binary16 representation error.
		{"fixed half z 0.1 precision 8", func() string {
			return PositionalHalf(mustHalfBitsDecimal("0.1"), posOptions(false, true, 8, -1, TrimModeNone, false, -1, -1))
		}, "0.09997559"},
		{"fixed half z 0.2 precision 8", func() string {
			return PositionalHalf(mustHalfBitsDecimal("0.2"), posOptions(false, true, 8, -1, TrimModeNone, false, -1, -1))
		}, "0.19995117"},
		{"fixed half z 0.3 precision 8", func() string {
			return PositionalHalf(mustHalfBitsDecimal("0.3"), posOptions(false, true, 8, -1, TrimModeNone, false, -1, -1))
		}, "0.30004883"},
		{"fixed half z 0.4 precision 8", func() string {
			return PositionalHalf(mustHalfBitsDecimal("0.4"), posOptions(false, true, 8, -1, TrimModeNone, false, -1, -1))
		}, "0.39990234"},

		// In unique positional array mode an integral value keeps its
		// decimal point because trim='.' (TrimModeZeros), not because a zero
		// fraction is forced.
		{"unique positional integral", func() string {
			return PositionalFloat64(1, posOptions(true, true, -1, 0, TrimModeZeros, false, 1, 0))
		}, "1."},
	}
	checkFormatCases(t, cases)
}
