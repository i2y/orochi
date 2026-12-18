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
	"math/big"
	"strconv"
	"testing"
)

func bigIntToMathBig(v *bigInt) *big.Int {
	out := new(big.Int)
	for i := int(v.length) - 1; i >= 0; i-- {
		out.Lsh(out, 32)
		out.Add(out, new(big.Int).SetUint64(uint64(v.blocks[i])))
	}
	return out
}

// TestBigIntPow10 verifies every bit of the translated power-of-ten table
// against math/big. math/big is used only as test infrastructure; the dragon4
// implementation itself contains no dependency on it.
func TestBigIntPow10(t *testing.T) {
	exponents := []uint32{0, 1, 2, 3, 7, 8, 9, 15, 16, 17, 31, 32, 33, 63, 64, 65,
		100, 127, 128, 129, 149, 255, 256, 257, 309, 511, 512, 513,
		1023, 1024, 1025, 1074, 2047, 2048, 2049, 4095, 4096, 4097, 8191}
	for _, exponent := range exponents {
		t.Run(strconv.Itoa(int(exponent)), func(t *testing.T) {
			var got, temp bigInt
			bigInt_Pow10(&got, exponent, &temp)
			want := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(exponent)), nil)
			if gotBig := bigIntToMathBig(&got); gotBig.Cmp(want) != 0 {
				t.Fatalf("10^%d mismatch", exponent)
			}
		})
	}
}

func TestBigIntSet2xUint64(t *testing.T) {
	cases := []struct {
		hi, lo uint64
		length uint32
		blocks []uint32
	}{
		{0, 0, 0, nil},
		{0, 1, 1, []uint32{1}},
		{0, 0x1_00000001, 2, []uint32{1, 1}},
		{1, 0x1_00000001, 3, []uint32{1, 1, 1}},
		{0x1_00000001, 0x1_00000001, 4, []uint32{1, 1, 1, 1}},
	}
	for _, tc := range cases {
		var got bigInt
		bigInt_Set_2x_uint64(&got, tc.hi, tc.lo)
		if got.length != tc.length {
			t.Fatalf("hi=%x lo=%x: length %d, want %d", tc.hi, tc.lo, got.length, tc.length)
		}
		for i, want := range tc.blocks {
			if got.blocks[i] != want {
				t.Fatalf("hi=%x lo=%x: block %d is %#x, want %#x", tc.hi, tc.lo, i, got.blocks[i], want)
			}
		}
	}
	if logBase2_128(0, 0x8000000000000000) != 63 || logBase2_128(0x8000000000000000, 1) != 127 {
		t.Fatal("logBase2_128 mismatch")
	}
}
