package coremath

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

func init() {
	// The C's code of errno, which the translation drops (doc.go), compares
	// with 0x1p-126f twice.
	literalExceptions["sinf.go"] = append(literalExceptions["sinf.go"], "-0x1p-126", "-0x1p-126")
}

// inputs32 returns n random float32s of several kinds, and edges: any float32,
// small and large exponents, and the values near the edges.
func inputs32(n int, seed uint64, edges []float32) []float32 {
	r := rand.New(rand.NewPCG(seed, seed+1))
	xs := append([]float32{}, edges...)
	xs = append(xs, float32(math.Copysign(0, -1)), 0, float32(math.Inf(1)), float32(math.Inf(-1)),
		math.Float32frombits(0x7fc00000), math.Float32frombits(0x7fa00000), math.Float32frombits(0xffa00001),
		math.MaxFloat32, -math.MaxFloat32, math.SmallestNonzeroFloat32, -math.SmallestNonzeroFloat32,
		0x1p-126, -0x1p-126, 0x1.fffffcp-127, -0x1.fffffcp-127)
	for range n {
		xs = append(xs,
			math.Float32frombits(r.Uint32()),                     // any float32
			float32(math.Ldexp(2*r.Float64()-1, -r.IntN(150))),   // down to the subnormals
			float32(math.Ldexp(2*r.Float64()-1, r.IntN(100)-50)), // moderate
			float32(20*r.Float64()-10),                           // |x| < 10
		)
	}
	return xs
}

var sinfEdges = []float32{
	0x1p-25, 0x1.fffffep-26, 0x1.000002p-25, 0x1p-12, 0x1.fffffep-13, 0x1.000002p-12, // paths of small |x|
	0x1p+26, 0x1.fffffep+25, 0x1.000002p+26, 0x1p+28, 0x1.fffffep+27, 0x1p+60, 0x1p+127, // large |x|, rbig
	0x1.33333p+13, 0x1.75b8a2p-1, 0x1.4f0654p+0, 0x1.2d97c8p+3, // the C's database
	-0x1.33333p+13, -0x1.75b8a2p-1, -0x1.4f0654p+0, -0x1.2d97c8p+3,
	math.Float32frombits(0x3f490fdb), math.Float32frombits(0x3fc90fdb), math.Float32frombits(0x40490fdb), // near multiples of pi/4
	1, -1, 2, 3, 0.5,
}

func TestSinf(t *testing.T) {
	checkAll32(t, "Sinf", Sinf, Sin, ref.Sinf)
	checkUnary32(t, "Sinf on the edges", Sinf, ref.Sinf, inputs32(count(5000, 500), 1, sinfEdges))
}

func TestSinfFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	for _, x := range inputs32(count(20000, 2000), 3, sinfEdges) {
		want := 0
		switch {
		case x != x:
			if math.Float32bits(x)&(1<<22) == 0 { // a signaling NaN
				want = fpstatus.FPE_INVALID
			}
		case math.IsInf(float64(x), 0):
			want = fpstatus.FPE_INVALID
		case x == 0:
		default:
			want = wantRangeFlags32(ref.SinBig(float64(x), 64))
		}
		if math.Abs(float64(x)) == 0x1p-126 {
			// fmaf(-x, |x|, x) is |x| (1 - 2^-126) times the sign, tiny before
			// rounding and not after: the hardware decides whether it raises
			// underflow (arm64 does).
			if got := flagsOf32(Sinf, x); got != 0 && got != fpstatus.FPE_UNDERFLOW {
				t.Errorf("Sinf(%x) raised %s, want none or underflow", x, flagNames(got))
			}
			continue
		}
		if got := flagsOf32(Sinf, x); got != want {
			t.Errorf("Sinf(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
}

func benchmark32(b *testing.B, f, g func(float32) float32, lo, hi float64) {
	r := rand.New(rand.NewPCG(5, 6))
	xs := make([]float32, 4096)
	for i := range xs {
		xs[i] = float32(lo + (hi-lo)*r.Float64())
	}
	for _, f := range []struct {
		name string
		f    func(float32) float32
	}{{"coremath", f}, {"math", g}} {
		b.Run(f.name, func(b *testing.B) {
			var s float32
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095])
			}
			fenvSink32 = s
		})
	}
}

func BenchmarkSinf(b *testing.B) {
	benchmark32(b, Sinf, func(x float32) float32 { return float32(math.Sin(float64(x))) }, -10, 10)
}
