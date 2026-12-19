package coremath

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

func init() {
	// erfc_ldexp, which stands for glibc's ldexp (it raises underflow), scales
	// by 2^-54. The C's 0x1p-1022 of the errno code that the translation does not
	// set (doc.go) is matched by the one of erfc_ldexp's test of the normal range.
	literalExceptions["erfc.go"] = append(literalExceptions["erfc.go"], "+0x1p-54")
}

// erfcEdges are the inputs at the edges of erfc's paths and of the range of
// float64.
var erfcEdges = []float64{
	0, math.Copysign(0, -1), 1, -1, 0.5, math.Inf(1), math.Inf(-1), math.NaN(),
	0x1p-1074, -0x1p-1074, 0x1p-1022, 0x1p-60, -0x1p-60,
	0x1.c5bf891b4ef69p-55, 0x1.c5bf891b4ef6ap-55, 0x1.c5bf891b4ef6bp-55, // erfc rounds to 1 below
	0x1.c5bf891b4ef69p-54, 0x1.c5bf891b4ef6ap-54, 0x1.c5bf891b4ef6bp-54,
	0x1.7744f8f74e94ap+2, 0x1.7744f8f74e94bp+2, 0x1.7744f8f74e94cp+2, // erfc rounds to 2 for x <= -this
	0x1.e861fbb24c00ap-2, 0x1.e861fbb24c009p-2, 0x1.e861fbb24c00bp-2,
	0x1.713786d9c7c09p+1, 0x1.713786d9c7c08p+1, 0x1.713786d9c7c0ap+1, // THRESHOLD1
	0x1.b59ffb450828cp+0, 0x1.b59ffb450828bp+0, 0x1.b59ffb450828dp+0,
	0x1.9db1bb14e15cap+4, 0x1.9db1bb14e15c9p+4, 0x1.9db1bb14e15cbp+4, // the asymptotic path with no hard underflow
	0x1.a8b12fc6e4892p+4, 0x1.a8b12fc6e4891p+4, 0x1.a8b12fc6e4893p+4, // the start of underflow
	0x1.a8f7bfbd15495p+4,                                             // the exception with a subnormal result
	0x1.b39dc41e48bfcp+4, 0x1.b39dc41e48bfdp+4, 0x1.b39dc41e48bfep+4, // erfc rounds to 0 from here
	28, 30, 100, 1e10, math.MaxFloat64, 6, -6, 1.5, 2, 3, 5, 10, 20,
	0x1.fd5d9d8c9ef66p-1, 0x1.589bbd3ae5489p+0, 0x1.af08ae30c9364p+0, -0x1.cea935ba73f4cp-32, -0x1.f9a4a209ca0e4p+0, // exceptions
}

func TestErfc(t *testing.T) {
	n := 8000
	if quick() {
		n = 500
	}
	r := rand.New(rand.NewPCG(1, 2))
	xs := append([]float64{}, erfcEdges...)
	for _, x := range erfcEdges {
		xs = append(xs, -x)
	}
	for range n {
		xs = append(xs,
			-1+31*r.Float64(),                          // the range of the C's paths, positive
			12*r.Float64()-6,                           // around 0
			math.Ldexp(2*r.Float64()-1, -r.IntN(70)),   // near 0
			math.Ldexp(2*r.Float64()-1, -r.IntN(1074)), // near 0, subnormals included
			math.Float64frombits(r.Uint64()),           // any float64
			26.4+1.1*r.Float64(),                       // the subnormal results and the end of the range
			-5.9+0.1*r.Float64(),                       // around where erfc rounds to 2
			1.7+2*r.Float64(),                          // around THRESHOLD1 and the start of the asymptotic path
		)
	}
	checkUnary(t, "Erfc", Erfc, ref.Erfc, xs)
	checkUnary(t, "Erfc on the hard cases", Erfc, ref.Erfc, column(hardCases(t, "binary64", "erfc", 1), 0))
}

func TestErfcFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	r := rand.New(rand.NewPCG(3, 4))
	xs := append([]float64{}, erfcEdges...)
	for range count(2000, 100) {
		xs = append(xs, -1+31*r.Float64(), 26.4+1.1*r.Float64(), 12*r.Float64()-6, math.Ldexp(2*r.Float64()-1, -r.IntN(1074)),
			math.Float64frombits(r.Uint64()))
	}
	for _, x := range xs {
		for _, x := range []float64{x, -x} {
			want := 0
			switch {
			case math.IsNaN(x):
				if math.Float64bits(x)&(1<<51) == 0 { // a signaling NaN
					want = fpstatus.FPE_INVALID
				}
			case math.IsInf(x, 0) || x == 0 || x < -6.5:
			case x >= 0x1.b39dc41e48bfdp+4: // the result is 0, and underflow is raised
				want = fpstatus.FPE_UNDERFLOW
			default:
				// A result that is 2^-1022 and is below it before rounding raises
				// underflow on ARM (tininess before rounding) and not on x86.
				if math.Abs(ref.Erfc(x)) == 0x1p-1022 {
					continue
				}
				want = wantRangeFlags(ref.ErfcBig(x, 128))
			}
			if got := flagsOf(Erfc, x); got != want {
				t.Errorf("Erfc(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
			}
		}
	}
}

func BenchmarkErfc(b *testing.B) {
	r := rand.New(rand.NewPCG(5, 6))
	xs := make([]float64, 4096)
	for i := range xs {
		xs[i] = -5 + 10*r.Float64()
	}
	for _, f := range []struct {
		name string
		f    func(float64) float64
	}{{"coremath", Erfc}, {"math", math.Erfc}} {
		b.Run(f.name, func(b *testing.B) {
			s := 0.0
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095])
			}
			fenvSink = s
		})
	}
}
