package pydantic

import (
	"bytes"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

// strconvJSONFloat is appendJSONFloat with the digits of strconv.
func strconvJSONFloat(b []byte, v float64) []byte {
	if abs := math.Abs(v); abs >= 1e-5 && abs < 1<<53 {
		b = strconv.AppendFloat(b, v, 'f', -1, 64)
		if math.Trunc(v) == v {
			b = append(b, '.', '0')
		}
		return b
	}
	return appendJSONFloat(b, v)
}

func TestJSONFloatDigits(t *testing.T) {
	var got, want []byte
	failed := 0
	check := func(v float64) {
		if v != v || math.IsInf(v, 0) || failed > 20 {
			return
		}
		got, want = appendJSONFloat(got[:0], v), strconvJSONFloat(want[:0], v)
		if !bytes.Equal(got, want) {
			failed++
			t.Errorf("%x: got %s, want %s", v, got, want)
		}
	}
	around := func(v float64) {
		down, up := v, v
		for range 4 {
			check(up)
			check(-down)
			up, down = math.Nextafter(up, math.Inf(1)), math.Nextafter(down, 0)
		}
	}
	for e := -20; e <= 60; e++ {
		around(math.Ldexp(1, e))
		for _, m := range []float64{3, 5, 7, 1<<51 + 1, 1<<52 - 1, 1<<53 - 1, 1<<53 - 2} {
			around(math.Ldexp(m/(1<<52), e))
		}
	}
	for e := -8; e <= 18; e++ {
		for d := 1; d <= 9; d++ {
			around(float64(d) * math.Pow10(e))
		}
	}
	r := rand.New(rand.NewPCG(1, 2))
	for range 1_000_000 {
		// Any mantissa, with an exponent of the range that has its own code.
		check(math.Float64frombits(r.Uint64()&(1<<63|1<<52-1) | uint64(1023-18+r.IntN(73))<<52))
	}
	for range 300_000 {
		check(float64(r.Int64N(1<<40)) / math.Pow10(r.IntN(12))) // few digits
		check(math.Ldexp(float64(r.Int64N(1<<53)), -r.IntN(30))) // often half way
	}
}

func TestJSONInt(t *testing.T) {
	check := func(v int64) {
		if got, want := string(appendJSONInt(nil, v)), strconv.FormatInt(v, 10); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
	for p, v := 0, int64(1); p < 19; p, v = p+1, v*10 {
		for d := int64(-2); d <= 2; d++ {
			check(v + d)
			check(-v - d)
			check(v*9 + d)
		}
	}
	check(math.MaxInt64)
	check(math.MinInt64)
	for i := range int64(2000) {
		check(i)
	}
	r := rand.New(rand.NewPCG(3, 4))
	for range 200_000 {
		check(int64(r.Uint64()) >> r.IntN(64))
	}
}

// TestJSONUnits compares the text of the units of a str with that of its UTF-8,
// which other code writes.
func TestJSONUnits(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	pick := func(most rune) rune {
		for {
			c := rune(r.Uint32()) & (1<<(1+r.IntN(21)) - 1)
			if c <= most && (c < 0xd800 || c >= 0xe000) {
				return c
			}
		}
	}
	for i := range 40_000 {
		n := r.IntN(100)
		var one []uint8
		var two []uint16
		var four []uint32
		var texts [3]strings.Builder
		for range n {
			a, b, c := pick(0xff), pick(0xffff), pick(utf8.MaxRune)
			one, two, four = append(one, uint8(a)), append(two, uint16(b)), append(four, uint32(c))
			texts[0].WriteRune(a)
			texts[1].WriteRune(b)
			texts[2].WriteRune(c)
		}
		ascii := i&1 != 0
		start := make([]byte, r.IntN(20), 20+r.IntN(300))
		check := func(got []byte, ok bool, text string) {
			w := jsonWriter{buf: bytes.Clone(start), ascii: ascii}
			w.str(text)
			if !ok || !bytes.Equal(got, w.buf) {
				t.Fatalf("%q, ascii %v: got %q, want %q", text, ascii, got, w.buf)
			}
		}
		got, ok := appendJSONUnits(bytes.Clone(start), one, ascii)
		check(got, ok, texts[0].String())
		got, ok = appendJSONUnits(slices.Clip(bytes.Clone(start)), two, ascii)
		check(got, ok, texts[1].String())
		got, ok = appendJSONUnits(start, four, ascii)
		check(got, ok, texts[2].String())
	}
	for i := range 70 {
		units := make([]uint16, 70)
		units[i] = 0xd800 + uint16(r.IntN(0x800))
		if _, ok := appendJSONUnits(nil, units, false); ok {
			t.Errorf("a surrogate at %d is text", i)
		}
	}
}

func BenchmarkJSONUnits(b *testing.B) {
	units := []uint8("Stra\xdfe in M\xfcnchen, \xfcber der Br\xfccke")
	wide := []uint16{0x65e5, 0x672c, 0x8a9e, 0x306e, 0x6587, 0x7ae0, 0x3001, 0x7b2c, '1', '2', 0x7ae0}
	var buf []byte
	b.Run("latin", func(b *testing.B) {
		for b.Loop() {
			buf, _ = appendJSONUnits(buf[:0], units, false)
		}
	})
	b.Run("wide", func(b *testing.B) {
		for b.Loop() {
			buf, _ = appendJSONUnits(buf[:0], wide, false)
		}
	})
}
