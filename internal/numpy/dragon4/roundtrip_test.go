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
	"math/rand"
	"strconv"
	"strings"
	"testing"
)

func scientificDigits(s string) (string, bool) {
	if strings.HasPrefix(s, "+") || strings.HasPrefix(s, "-") {
		s = s[1:]
	}
	epos := strings.IndexAny(s, "eE")
	if epos >= 0 {
		s = s[:epos]
	}
	if strings.ContainsAny(s, "infa") {
		return "", false
	}
	s = strings.ReplaceAll(s, ".", "")
	for _, c := range s {
		if c < '0' || c > '9' {
			return "", false
		}
	}
	return s, true
}

// TestUniqueFloat64RandomRoundTrip checks 100,000 deterministic non-NaN
// bit patterns. strconv is used only as an independent shortest-round-trip
// oracle and parser here; the implementation itself never uses it to produce
// digits.
func TestUniqueFloat64RandomRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(0x4a17b2c9))
	opt := defaultSciOptions()
	tested := 0
	infinities := 0
	for tested < 100000 {
		bits := rng.Uint64()
		v := math.Float64frombits(bits)
		if math.IsNaN(v) {
			continue
		}
		got := ScientificFloat64(v, opt)
		if got == "" {
			t.Fatalf("empty output for bits %#x", bits)
		}
		if math.IsInf(v, 0) {
			want := "inf"
			if math.IsInf(v, -1) {
				want = "-inf"
			}
			if got != want {
				t.Fatalf("bits %#x: got %q, want %q", bits, got, want)
			}
			infinities++
			tested++
			continue
		}

		wantDigits, ok := scientificDigits(strconv.FormatFloat(v, 'e', -1, 64))
		if !ok {
			t.Fatalf("could not extract strconv digits for bits %#x", bits)
		}
		gotDigits, ok := scientificDigits(got)
		if !ok {
			t.Fatalf("could not extract dragon digits from %q for bits %#x", got, bits)
		}
		if gotDigits != wantDigits {
			t.Fatalf("bits %#x (%v): dragon digits %q (from %q), strconv shortest digits %q",
				bits, v, gotDigits, got, wantDigits)
		}
		parsed, err := strconv.ParseFloat(got, 64)
		if err != nil {
			t.Fatalf("bits %#x: output %q did not parse: %v", bits, got, err)
		}
		if math.Float64bits(parsed) != bits {
			t.Fatalf("bits %#x: output %q round-tripped to %#x", bits, got, math.Float64bits(parsed))
		}
		tested++
	}
	t.Logf("checked %d non-NaN float64 bit patterns (%d infinities)", tested, infinities)
}

// TestUniqueFloat32RandomRoundTrip is the float32 counterpart of
// TestUniqueFloat64RandomRoundTrip.
func TestUniqueFloat32RandomRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(0x51f32aa5))
	opt := defaultSciOptions()
	tested := 0
	infinities := 0
	for tested < 100000 {
		bits := uint32(rng.Uint64())
		v := math.Float32frombits(bits)
		if math.IsNaN(float64(v)) {
			continue
		}
		got := ScientificFloat32(v, opt)
		if got == "" {
			t.Fatalf("empty output for bits %#x", bits)
		}
		if math.IsInf(float64(v), 0) {
			want := "inf"
			if math.IsInf(float64(v), -1) {
				want = "-inf"
			}
			if got != want {
				t.Fatalf("bits %#x: got %q, want %q", bits, got, want)
			}
			infinities++
			tested++
			continue
		}

		wantDigits, ok := scientificDigits(strconv.FormatFloat(float64(v), 'e', -1, 32))
		if !ok {
			t.Fatalf("could not extract strconv digits for bits %#x", bits)
		}
		gotDigits, ok := scientificDigits(got)
		if !ok {
			t.Fatalf("could not extract dragon digits from %q for bits %#x", got, bits)
		}
		if gotDigits != wantDigits {
			t.Fatalf("bits %#x (%v): dragon digits %q (from %q), strconv shortest digits %q",
				bits, v, gotDigits, got, wantDigits)
		}
		parsed, err := strconv.ParseFloat(got, 32)
		if err != nil {
			t.Fatalf("bits %#x: output %q did not parse: %v", bits, got, err)
		}
		if math.Float32bits(float32(parsed)) != bits {
			t.Fatalf("bits %#x: output %q round-tripped to %#x", bits, got, math.Float32bits(float32(parsed)))
		}
		tested++
	}
	t.Logf("checked %d non-NaN float32 bit patterns (%d infinities)", tested, infinities)
}

// TestUniqueHalfExhaustiveRoundTrip formats every one of the 65,536 binary16
// bit patterns. NaNs must format as "nan" and infinities as "inf"/-inf;
// every finite pattern is parsed back exactly with the exact rational parser
// in testutil_test.go.
func TestUniqueHalfExhaustiveRoundTrip(t *testing.T) {
	opt := defaultSciOptions()
	finite := 0
	for bits32 := 0; bits32 <= 0xffff; bits32++ {
		bits := uint16(bits32)
		got := ScientificHalf(bits, opt)
		if got == "" {
			t.Fatalf("empty output for bits %#x", bits)
		}
		exp := bits & 0x7fff
		if exp >= 0x7c00 {
			if exp == 0x7c00 {
				want := "inf"
				if bits&0x8000 != 0 {
					want = "-inf"
				}
				if got != want {
					t.Fatalf("bits %#x: got %q, want %q", bits, got, want)
				}
			} else if got != "nan" {
				t.Fatalf("bits %#x: got %q, want nan", bits, got)
			}
			continue
		}

		parsed, ok := halfBitsFromDecimal(got)
		if !ok {
			t.Fatalf("bits %#x: output %q could not be parsed", bits, got)
		}
		if parsed != bits {
			v := float32FromHalfBits(bits)
			pv := float32FromHalfBits(parsed)
			t.Fatalf("bits %#x (%v): output %q round-tripped to %#x (%v)", bits, v, got, parsed, pv)
		}
		finite++
	}
	if finite != 0x7c00*2 {
		t.Fatalf("checked %d finite values, want %d", finite, 0x7c00*2)
	}
	t.Logf("formatted all 65536 half bit patterns; checked %d finite round-trips", finite)
}

// TestUniqueRoundTripEdges adds bit patterns that uniform random tests rarely
// encounter: zeroes, subnormals, min/max normals, powers of two, and values
// with unequal margins.
func TestUniqueRoundTripEdges(t *testing.T) {
	f64edges := []uint64{
		0, 1 << 63, 1, 1<<63 | 1,
		0x000fffffffffffff, 0x0010000000000000,
		0x7fefffffffffffff, 0x3ff0000000000000,
		0x4000000000000000, 0x4340000000000000,
		0x4690000000000000,
	}
	for _, bits := range f64edges {
		v := math.Float64frombits(bits)
		got := ScientificFloat64(v, defaultSciOptions())
		gotDigits, gotOK := scientificDigits(got)
		wantDigits, wantOK := scientificDigits(strconv.FormatFloat(v, 'e', -1, 64))
		if !gotOK || !wantOK || gotDigits != wantDigits {
			t.Errorf("float64 bits %#x: output %q digits %q, want %q", bits, got, gotDigits, wantDigits)
		}
		parsed, err := strconv.ParseFloat(got, 64)
		if err != nil || math.Float64bits(parsed) != bits {
			t.Errorf("float64 bits %#x: output %q round-trip bits %#x, err %v", bits, got, math.Float64bits(parsed), err)
		}
	}

	f32edges := []uint32{
		0, 1 << 31, 1, 1<<31 | 1,
		0x007fffff, 0x00800000, 0x7f7fffff,
		0x3f800000, 0x40000000, 0x4b000000, 0x5a000000,
	}
	for _, bits := range f32edges {
		v := math.Float32frombits(bits)
		got := ScientificFloat32(v, defaultSciOptions())
		gotDigits, gotOK := scientificDigits(got)
		wantDigits, wantOK := scientificDigits(strconv.FormatFloat(float64(v), 'e', -1, 32))
		if !gotOK || !wantOK || gotDigits != wantDigits {
			t.Errorf("float32 bits %#x: output %q digits %q, want %q", bits, got, gotDigits, wantDigits)
		}
		parsed, err := strconv.ParseFloat(got, 32)
		if err != nil || math.Float32bits(float32(parsed)) != bits {
			t.Errorf("float32 bits %#x: output %q round-trip bits %#x, err %v", bits, got, math.Float32bits(float32(parsed)), err)
		}
	}
}
