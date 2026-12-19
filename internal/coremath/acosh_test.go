package coremath

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

// acoshEdges are the inputs at the edges of Acosh's paths and of the range of
// float64, and the exceptional cases of its database.
var acoshEdges = append([]float64{
	0, math.Copysign(0, -1), 1, -1, 2, 0.5, -0.5, math.Inf(1), math.Inf(-1), math.NaN(),
	0x1p-1074, -0x1p-1074, math.MaxFloat64, -math.MaxFloat64,
	// the thresholds of the branches
	0x1.1e83e425aee63p+0, 0x1.bfp+6, 0x1.71p+9, 0x1.01p+15, 0x1.ap+31, 0x1p26, 0x1p52, 0x1p53, 0x1p1023,
	1 + 0x1p-52, 1 + 0x1p-51, 1 + 0x1p-20, 1 + 0x1p-10,
	0x1.00a800422847ap+0,
	// the database of as_acosh_database
	0x1.5bff041b260fep+0, 0x1.9efdca62b700ap+0, 0x1.a5bf3acfde4b2p+0, 0x1.45ea160ddc71fp+7,
	0x1.2a686e4b567cep+10, 0x1.cb62eec26bd78p+15, 0x1.3bf8009648dcp+16,
}, logNeighbors(1, 0x1.1e83e425aee63p+0, 0x1.bfp+6, 0x1.71p+9, 0x1.01p+15, 0x1.ap+31, 0x1p26, 0x1p52, 0x1p1023)...)

func TestAcosh(t *testing.T) {
	n := 20000
	if quick() {
		n = 2000
	}
	r := rand.New(rand.NewPCG(61, 62))
	xs := append([]float64{}, acoshEdges...)
	for range n {
		xs = append(xs,
			1+math.Ldexp(r.Float64(), -r.IntN(53)),      // near 1
			1+r.Float64()*0.2,                           // the first branch and its end
			1+math.Ldexp(r.Float64(), r.IntN(14)),       // [1, 2^14]
			math.Ldexp(1+r.Float64(), r.IntN(1024)),     // any exponent
			math.Abs(math.Float64frombits(r.Uint64())),  // any float64
			-1+2*r.Float64(),                            // (-1, 1), invalid
			-math.Abs(math.Float64frombits(r.Uint64())), // negative, invalid
		)
	}
	checkUnary(t, "Acosh", Acosh, ref.Acosh, xs)
	checkUnary(t, "Acosh on the hard cases", Acosh, ref.Acosh, column(hardCases(t, "binary64", "acosh", 1), 0))
}

func TestAcoshFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	r := rand.New(rand.NewPCG(63, 64))
	xs := append([]float64{}, acoshEdges...)
	for range count(2000, 300) {
		xs = append(xs, 1+math.Ldexp(r.Float64(), -r.IntN(53)), math.Ldexp(1+r.Float64(), r.IntN(1024)),
			math.Float64frombits(r.Uint64()), -1+2*r.Float64())
	}
	for _, x := range xs {
		want := 0
		switch {
		case math.IsNaN(x):
			want = logNaNFlags(x)
		case x == 1, math.IsInf(x, 1):
			// acosh(1) = 0 and +Inf raise nothing
		case x < 1:
			want = fpstatus.FPE_INVALID // also -Inf
		default:
			want = wantRangeFlags(ref.AcoshBig(x, 128)) // the result is normal: none
		}
		if got := flagsOf(Acosh, x); got != want {
			t.Errorf("Acosh(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
	// A signaling NaN raises invalid, and gives a quiet NaN.
	snan := math.Float64frombits(0x7ff0000000000001)
	if got := flagsOf(Acosh, snan); got != fpstatus.FPE_INVALID {
		t.Errorf("Acosh(sNaN) raised %s, want invalid", flagNames(got))
	}
}

func BenchmarkAcosh(b *testing.B) {
	r := rand.New(rand.NewPCG(65, 66))
	xs := make([]float64, 4096)
	for i := range xs {
		xs[i] = 1 + 20*r.Float64()
	}
	for _, f := range []struct {
		name string
		f    func(float64) float64
	}{{"coremath", Acosh}, {"math", math.Acosh}} {
		b.Run(f.name, func(b *testing.B) {
			s := 0.0
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095])
			}
			fenvSink = s
		})
	}
}
