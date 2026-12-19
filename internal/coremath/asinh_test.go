package coremath

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

func init() {
	// asinh.c has 0x1p-1022 in its code under CORE_MATH_SUPPORT_ERRNO (the test of
	// the underflow that sets errno), which the Go leaves out (doc.go: errno is
	// not set).
	literalExceptions["asinh.go"] = append(literalExceptions["asinh.go"], "-0x1p-1022")
}

// asinhTinyBefore reports whether the hardware detects tininess before
// rounding (arm64) rather than after (x86), which IEEE 754 leaves to the
// implementation. It is the flag of a product whose exact value is just below
// 2^-1022 and rounds to 2^-1022, as fma(-2^-60, x, x) for x = 2^-1022 does in
// asinh: tiny before rounding, not tiny after.
func asinhTinyBefore() bool {
	return flagsOf(func(z float64) float64 { return float64(z * volatile64(1-0x1p-53)) }, 0x1p-1022) == fpstatus.FPE_UNDERFLOW
}

// asinhNeg returns each x with its opposite.
func asinhNeg(xs []float64) []float64 {
	out := append([]float64{}, xs...)
	for _, x := range xs {
		out = append(out, -x)
	}
	return out
}

// asinhEdges are the inputs at the edges of Asinh's paths and of the range of
// float64, and the exceptional cases of its database.
var asinhEdges = asinhNeg(append([]float64{
	0, 1, 2, 0.5, math.Inf(1), math.NaN(),
	0x1p-1074, 0x1p-1073, 0x1.fffffffffffffp-1023, 0x1p-1022, 0x1.0000000000001p-1022, math.MaxFloat64,
	// the branches of the polynomials, and the case where asinh(x) rounds to x
	0x1.7137449123ef7p-26, 0x1.ap-26, 0x1p-12, 0x1.3p-6, 0x1.bp-4, 0x1p-2, 1, 0x1p26, 0x1p52, 0x1p53,
	0x1.019bcf56d16f7p-4, 0x1.eece8f7802fbp+468,
	// the database of as_asinh_database
	0x1.00f9476450863p-2, 0x1.1f0a79315b287p-2, 0x1.2b9618ff7acb7p-2, 0x1.389ef683f3aa7p-2,
	0x1.3b07e0c779ddap-2, 0x1.48441df33b6d3p-2, 0x1.687bd068c1c1ep-2, 0x1.8740c4453a056p-2,
	0x1.891acda11167ep-2, 0x1.bafc3479fc9ccp-2, 0x1.c59869f17b483p-2, 0x1.c8be879787986p-2,
	0x1.e73b46abb01e1p-2, 0x1.ed6236da268bp-2, 0x1.f399ebafc1951p-2, 0x1.f70975ab0d471p-2,
	0x1.fbdd4a37760b7p-2, 0x1.fee72efb4bfddp-2, 0x1.02339d6bdb741p-1, 0x1.09e7c831b1a23p-1,
	0x1.16d32c862fc3bp-1, 0x1.857954132083dp-1, 0x1.8a5c3b60f7e11p-1, 0x1.9740eb419dd04p-1,
	0x1.a16d9cc06011ap-1, 0x1.bb635be2213d1p-1, 0x1.d4b21ebf542fp-1, 0x1.7b8516ffd2406p+0,
	0x1.9295b9116e2e2p+0, 0x1.fedc65e32714p+0, 0x1.57e377b3f0b4bp+1, 0x1.6056b06a21918p+3,
	0x1.843e1b5e5979cp+4, 0x1.fee8f69c4cd25p+10, 0x1.0fbc6c02b1c9p+24,
}, logNeighbors(0x1.7137449123ef7p-26, 0x1.ap-26, 0x1p-12, 0x1.3p-6, 0x1.bp-4, 0x1p-2, 1, 0x1p26, 0x1p52, 0x1p-1022)...))

func TestAsinh(t *testing.T) {
	n := 20000
	if quick() {
		n = 2000
	}
	r := rand.New(rand.NewPCG(51, 52))
	xs := append([]float64{}, asinhEdges...)
	for range n {
		x := math.Ldexp(2*r.Float64()-1, -r.IntN(1075)) // near 0, down to the subnormals
		xs = append(xs, x,
			math.Ldexp(2*r.Float64()-1, -r.IntN(30)),
			math.Ldexp(2*r.Float64()-1, r.IntN(60)-6),
			math.Float64frombits(r.Uint64()),                         // any float64
			-math.Float64frombits(r.Uint64N(0x0010000000000000)),     // subnormal
			math.Ldexp(2*r.Float64()-1, r.IntN(2046)-1022),           // any exponent
			(2*r.Float64()-1)*0x1.bp-4*(1+0x1p-20*(2*r.Float64()-1)), // around the first threshold
		)
	}
	checkUnary(t, "Asinh", Asinh, ref.Asinh, xs)
	checkUnary(t, "Asinh on the hard cases", Asinh, ref.Asinh, column(hardCases(t, "binary64", "asinh", 1), 0))
}

func TestAsinhFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	r := rand.New(rand.NewPCG(53, 54))
	xs := append([]float64{}, asinhEdges...)
	for range count(2000, 300) {
		xs = append(xs, math.Ldexp(2*r.Float64()-1, -r.IntN(1075)), math.Float64frombits(r.Uint64()),
			math.Float64frombits(r.Uint64N(0x0010000000000000)))
	}
	tinyBefore := asinhTinyBefore()
	for _, x := range xs {
		want := 0
		if math.IsNaN(x) {
			want = logNaNFlags(x)
		} else if !math.IsInf(x, 0) && x != 0 {
			want = wantRangeFlags(ref.AsinhBig(x, 128))
			if math.Abs(x) == 0x1p-1022 && tinyBefore {
				want = fpstatus.FPE_UNDERFLOW // see asinhTinyBefore
			}
		}
		if got := flagsOf(Asinh, x); got != want {
			t.Errorf("Asinh(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
	// A signaling NaN raises invalid, and gives a quiet NaN.
	snan := math.Float64frombits(0x7ff0000000000001)
	if got := flagsOf(Asinh, snan); got != fpstatus.FPE_INVALID {
		t.Errorf("Asinh(sNaN) raised %s, want invalid", flagNames(got))
	}
}

func BenchmarkAsinh(b *testing.B) {
	r := rand.New(rand.NewPCG(55, 56))
	xs := make([]float64, 4096)
	for i := range xs {
		xs[i] = -20 + 40*r.Float64()
	}
	for _, f := range []struct {
		name string
		f    func(float64) float64
	}{{"coremath", Asinh}, {"math", math.Asinh}} {
		b.Run(f.name, func(b *testing.B) {
			s := 0.0
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095])
			}
			fenvSink = s
		})
	}
}
