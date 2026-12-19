package coremath

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

func init() {
	// The C's j = y/x + (2 + 1/128.) is a constant expression added at run time:
	// the sum 2 + 1/128 is written as its value, 0x1.01p+1 (doc.go).
	literalExceptions["atan2.go"] = append(literalExceptions["atan2.go"], "+0x1.01p+01")
}

// atan2Edges are values at the edges of atan2's paths and of the range of
// float64: the infinities, the zeros, the ends of the ranges, the powers of 2
// where |y/x| is 2^53 or 2^-53 (the accurate path starts), and the exceptional
// cases of tint.h.
var atan2Edges = []float64{
	0, math.Copysign(0, -1), 1, -1, 0.5, 3, math.Inf(1), math.Inf(-1), math.NaN(),
	0x1p-1074, -0x1p-1074, 0x1p-1022, 0x0.fffffffffffffp-1022, 0x1p-917, 0x1p-916, 0x1p1022, 0x1p1023,
	math.MaxFloat64, -math.MaxFloat64, 0x1p-53, 0x1p53, 0x1p-52, 0x1p52, 0x1p-54, 0x1p54, 0x1p-27, 0x1p-96, 0x1p96,
	0x1.d12ed0af1a27fp-27, 0x1.d12ed0af1a27fp-27 + 0x1p-80,
	0x1.8000000000003p-51, 0x1.0000000000003p+0, // exceptional cases of tint.h, as y and x
	0x1.7fffffffffffdp-51, 0x1.ffffffffffffap-1,
	0x1.f8000000000bdp-46, 0x1.c0000000000fcp-1,
}

func atan2Pairs(r *rand.Rand, n int) (ys, xs []float64) {
	add := func(y, x float64) { ys = append(ys, y); xs = append(xs, x) }
	for _, y := range atan2Edges {
		for _, x := range atan2Edges {
			add(y, x)
			add(-y, x)
			add(y, -x)
			add(-y, -x)
		}
	}
	sign := func() float64 { return float64(1 - 2*(r.Int()&1)) }
	for range n {
		y := math.Ldexp(1+r.Float64(), r.IntN(40)-20) * sign()
		x := math.Ldexp(1+r.Float64(), r.IntN(40)-20) * sign()
		add(y, x)
		// the ratio y/x at any scale: the fast path, and where y/x is 2^53 or more
		add(math.Ldexp(1+r.Float64(), r.IntN(2000)-1000)*sign(), math.Ldexp(1+r.Float64(), r.IntN(2000)-1000)*sign())
		add(y, math.Ldexp(y, r.IntN(120)-60)*(1+0x1p-52*float64(r.IntN(1000)))*sign())
		// the subnormals
		add(math.Ldexp(r.Float64(), -1022)*sign(), math.Ldexp(1+r.Float64(), r.IntN(80)-40)*sign())
		add(math.Ldexp(1+r.Float64(), r.IntN(80)-40)*sign(), math.Ldexp(r.Float64(), -1022)*sign())
		add(math.Ldexp(r.Float64(), -1022)*sign(), math.Ldexp(r.Float64(), -1022)*sign())
		// the y/x around 1 (the range of the tables), and tiny y/x
		x1 := math.Ldexp(1+r.Float64(), r.IntN(100)-50) * sign()
		add(x1*(1+0x1p-5*(2*r.Float64()-1)), x1)
		add(x1*0x1p-30*(1+r.Float64()), x1)
		add(x1*0x1p-60*(1+r.Float64()), x1)
		add(x1*0x1p-100*(1+r.Float64()), x1)
		// any float64
		add(math.Float64frombits(r.Uint64()), math.Float64frombits(r.Uint64()))
	}
	return ys, xs
}

func TestAtan2(t *testing.T) {
	n := 20000
	if testing.Short() {
		n = 2000
	}
	r := rand.New(rand.NewPCG(1, 2))
	ys, xs := atan2Pairs(r, n)
	checkBinary(t, "Atan2", Atan2, ref.Atan2, ys, xs)
	hc := hardCases(t, "binary64", "atan2", 2) // y, x
	checkBinary(t, "Atan2 on the hard cases", Atan2, ref.Atan2, column(hc, 0), column(hc, 1))
}

func TestAtan2Flags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	r := rand.New(rand.NewPCG(3, 4))
	ys, xs := atan2Pairs(r, 1000)
	hc := hardCases(t, "binary64", "atan2", 2)
	for i := 0; i < len(hc); i += 4 {
		ys = append(ys, hc[i][0])
		xs = append(xs, hc[i][1])
	}
	for i := range ys {
		y, x := ys[i], xs[i]
		want := 0
		switch {
		case math.IsNaN(x) || math.IsNaN(y):
			// a signaling NaN raises invalid, a quiet NaN nothing
			if math.IsNaN(x) && math.Float64bits(x)&(1<<51) == 0 || math.IsNaN(y) && math.Float64bits(y)&(1<<51) == 0 {
				want = fpstatus.FPE_INVALID
			}
		case x == 0 || y == 0 || math.IsInf(x, 0) || math.IsInf(y, 0):
			// the multiples of pi, and the zeros
		default:
			// A result that is 2^-1022 and is below it before rounding (such as
			// atan2(1, 2^1022)) raises underflow on ARM, whose tininess is detected
			// before rounding (the hardware's fma and division raise it, as in the C),
			// and not on x86; wantRangeFlags has the rule after rounding.
			if math.Abs(ref.Atan2(y, x)) == 0x1p-1022 {
				continue
			}
			want = wantRangeFlags(ref.Atan2Big(y, x, 128))
		}
		if got := flagsOf2(Atan2, y, x); got != want {
			t.Errorf("Atan2(%x, %x) raised %s, want %s", y, x, flagNames(got), flagNames(want))
		}
	}
	t.Logf("%d pairs", len(ys))
}

// TestAtan2KeepsFlags checks that the accurate path, which saves the flags of
// its caller as the C's feholdexcept and feupdateenv do, gives them back.
func TestAtan2KeepsFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	r := rand.New(rand.NewPCG(7, 8))
	ys, xs := atan2Pairs(r, 200)
	hc := hardCases(t, "binary64", "atan2", 2)
	for i := 0; i < len(hc); i += 8 {
		ys = append(ys, hc[i][0])
		xs = append(xs, hc[i][1])
	}
	for i := range ys {
		y, x := ys[i], xs[i]
		if math.IsNaN(x) || math.IsNaN(y) || x == 0 || y == 0 || math.IsInf(x, 0) || math.IsInf(y, 0) ||
			math.Abs(ref.Atan2(y, x)) == 0x1p-1022 {
			continue
		}
		want := fpstatus.FPE_DIVIDEBYZERO | fpstatus.FPE_INVALID | wantRangeFlags(ref.Atan2Big(y, x, 128))
		var b fpstatus.Barrier
		fpstatus.ClearFloatstatusBarrier(&b)
		fpstatus.SetFloatstatusDivbyzero()
		fpstatus.SetFloatstatusInvalid()
		fenvSink = Atan2(y, x)
		if got := fpstatus.GetFloatstatusBarrier(&b); got != want {
			t.Errorf("Atan2(%x, %x) after divide-by-zero and invalid raised %s, want %s", y, x, flagNames(got), flagNames(want))
		}
	}
}

func BenchmarkAtan2(b *testing.B) {
	r := rand.New(rand.NewPCG(5, 6))
	ys := make([]float64, 4096)
	xs := make([]float64, 4096)
	for i := range ys {
		ys[i] = -20 + 40*r.Float64()
		xs[i] = -20 + 40*r.Float64()
	}
	for _, f := range []struct {
		name string
		f    func(float64, float64) float64
	}{{"coremath", Atan2}, {"math", math.Atan2}} {
		b.Run(f.name, func(b *testing.B) {
			s := 0.0
			for i := 0; b.Loop(); i++ {
				s += f.f(ys[i&4095], xs[i&4095])
			}
			fenvSink = s
		})
	}
}
