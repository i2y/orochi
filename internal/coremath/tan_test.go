package coremath

import (
	"math"
	"math/big"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

func init() {
	literalExceptions["tan.go"] = []string{
		// In the C's code under CORE_MATH_SUPPORT_ERRNO, which sets errno
		// (doc.go): the test of underflow of tiny x, |x| < 0x1p-1022.
		"-0x1p-1022",
	}
}

// tanEdges are the inputs at the edges of the paths of tan.c, with those of
// sin.c and cos.c.
func tanEdges() []float64 {
	xs := sinCosEdges()
	for _, x := range []float64{
		0x1.d12ed0af1a27ep-27, 0x1.d12ed0af1a27fp-27, // the tiny path
		0x1.7137449123ef6p-26,                      // the bound of reduce_fast
		0x1.921fb54442d17p+2, 0x1.921fb54442d18p+2, // reduce_fast: below 2pi or above
		0x1p52, 0x1.fffffffffffffp+51, // reduce_fast: e <= 1074 or above
		0x1.0000000001defp+51,   // reduce_fast's FIXME
		0x1.61a3db8c8d129p+1023, // the cancellation in 0x1p-11 - h of tan_fast
		0x1.6ac5b262ca1ffp+851,  // the worst case of reduce
		// the exceptions of tan_accurate
		0x1.dffffffffff1fp-22, 0x1.dfffffffffc7cp-21,
	} {
		xs = append(xs, x, -x)
	}
	return xs
}

func TestTan(t *testing.T) {
	n := 20000
	if quick() {
		n = 2000
	}
	xs := append(tanEdges(), sinCosInputs(21, n)...)
	checkUnary(t, "Tan", Tan, ref.Tan, xs)
	checkUnary(t, "Tan on the hard cases", Tan, ref.Tan, column(hardCases(t, "binary64", "tan", 1), 0))

	// The accurate path alone, which the fast path rarely reaches, on random
	// inputs of its range (|x| > 0x1.d12ed0af1a27ep-27): it rounds correctly
	// too.
	r := rand.New(rand.NewPCG(23, 24))
	var acc []float64
	for range n / 4 {
		acc = append(acc, math.Ldexp(1+r.Float64(), -26+r.IntN(1050)), 4*math.Pi*(r.Float64()-0.5))
	}
	acc = append(acc, piMultiples(r, n/16)...)
	acc = append(acc, tanEdges()...)
	var in []float64
	for _, x := range acc {
		if math.Abs(x) > 0x1.d12ed0af1a27ep-27 && !math.IsInf(x, 0) && !math.IsNaN(x) {
			in = append(in, x)
		}
	}
	checkUnary(t, "tan_tan_accurate", tan_tan_accurate, ref.Tan, in)

	// The NaNs that the C returns: x + x for a NaN, x - x for an infinity.
	for _, c := range [][2]uint64{
		{0x7ff0000000000000, 0}, {0xfff0000000000000, 0}, // inf - inf: below
		{0x7ff0000000000001, 0x7ff8000000000001}, {0xfff8000000000123, 0xfff8000000000123},
	} {
		got, x := math.Float64bits(Tan(math.Float64frombits(c[0]))), math.Float64frombits(c[0])
		// The sign of the default NaN of inf - inf is that of the hardware
		// (arm64: positive, amd64: negative): compare with the same
		// operation.
		want := c[1]
		if math.IsInf(x, 0) {
			v := volatile64(x)
			want = math.Float64bits(v - v)
		}
		if got != want {
			t.Errorf("Tan(%#x) = %#x, want %#x", c[0], got, want)
		}
	}
}

func TestTanFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	r := rand.New(rand.NewPCG(25, 26))
	xs := tanEdges()
	for range count(2000, 300) {
		xs = append(xs, math.Float64frombits(r.Uint64()), math.Ldexp(2*r.Float64()-1, -1000-r.IntN(80)))
	}
	xs = append(xs, piMultiples(r, 100)...)
	for _, x := range xs {
		want := 0
		switch {
		case x == 0 || math.IsNaN(x) && !isSignaling(x):
		case math.IsInf(x, 0) || math.IsNaN(x):
			want = fpstatus.FPE_INVALID
		default:
			// The C's fma(x, 0x1p-54, x) of the tiny path is above |x|, so
			// there is no case of tininess before rounding as for sin.
			want = wantRangeFlags(ref.TanBig(x, 128))
		}
		if got := flagsOf(Tan, x); got != want {
			t.Errorf("Tan(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
	// A signaling NaN raises invalid, and gives a quiet NaN.
	snan := math.Float64frombits(0x7ff0000000000001)
	if got := flagsOf(Tan, snan); got != fpstatus.FPE_INVALID {
		t.Errorf("Tan(sNaN) raised %s, want invalid", flagNames(got))
	}
}

func BenchmarkTan(b *testing.B) {
	fs := []struct {
		name string
		f    func(float64) float64
	}{{"coremath", Tan}, {"math", math.Tan}}
	b.Run("moderate", func(b *testing.B) { benchmarkUnary(b, fs, sinCosBenchInputs(false)) })
	b.Run("large", func(b *testing.B) { benchmarkUnary(b, fs, sinCosBenchInputs(true)) })
}

// TestTanSetDD checks tan_set_dd on its own, as its branch for c1 = 0 needs a
// reduced argument below 2^-64, which no float64 gives (none is closer than
// 2^-60.888 to a multiple of pi/2): h + l is c1/2^64 + c0/2^128 truncated,
// with a relative error below 2^-104.
func TestTanSetDD(t *testing.T) {
	r := rand.New(rand.NewPCG(27, 28))
	type pair struct{ c1, c0 uint64 }
	cases := []pair{{0, 0}, {0, 1}, {0, 2}, {0, 3}, {1, 0}, {1, 1}, {^uint64(0), ^uint64(0)}, {0, ^uint64(0)}}
	for range 20000 {
		c1, c0 := r.Uint64()>>r.IntN(64), r.Uint64()>>r.IntN(64)
		cases = append(cases, pair{c1, c0}, pair{0, c0}, pair{c1, 0})
	}
	for _, c := range cases {
		h, l := tan_set_dd(c.c1, c.c0)
		v := new(big.Float).SetPrec(256).SetUint64(c.c1)
		v.SetMantExp(v, 64)
		v.Add(v, new(big.Float).SetUint64(c.c0))
		v.SetMantExp(v, -128)
		s := new(big.Float).SetPrec(256).SetFloat64(h)
		s.Add(s, new(big.Float).SetFloat64(l))
		d := new(big.Float).SetPrec(256).Sub(v, s)
		bound := new(big.Float).SetPrec(256).SetMantExp(v, -104)
		if d.Sign() < 0 || v.Sign() != 0 && d.Cmp(bound) >= 0 || v.Sign() == 0 && (h != 0 || l != 0) {
			t.Errorf("set_dd(%#x, %#x) = %x + %x, want %v truncated", c.c1, c.c0, h, l, v.Text('x', 40))
		}
	}
}
