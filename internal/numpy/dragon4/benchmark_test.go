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

func benchmarkValues() []struct {
	name  string
	value float64
} {
	return []struct {
		name  string
		value float64
	}{
		{"0.1", 0.1},
		{"1e300", 1e300},
		{"1/3", 1.0 / 3.0},
		{"123456.789", 123456.789},
	}
}

func BenchmarkPositionalFloat64Unique(b *testing.B) {
	opt := defaultPosOptions()
	for _, tc := range benchmarkValues() {
		b.Run(tc.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if PositionalFloat64(tc.value, opt) == "" {
					b.Fatal("empty result")
				}
			}
		})
	}
}

func BenchmarkScientificFloat64Unique(b *testing.B) {
	opt := defaultSciOptions()
	for _, tc := range benchmarkValues() {
		b.Run(tc.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if ScientificFloat64(tc.value, opt) == "" {
					b.Fatal("empty result")
				}
			}
		})
	}
}
