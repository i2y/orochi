package coremath

import (
	"math"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

func init() {
	literalExceptions["sin.go"] = []string{
		// In the C's code under CORE_MATH_SUPPORT_ERRNO, which sets errno
		// (doc.go): the test of underflow of tiny x, |res| < 0x1p-1022, and
		// that of an infinity, au == 0x7ffull<<53.
		"-0x1p-1022", "-0x7ff",
	}
}

// sinCosEdges are the inputs at the edges of the paths of sin.c and cos.c and
// of the range of float64, and near multiples of pi/2.
func sinCosEdges() []float64 {
	xs := []float64{
		0, math.Copysign(0, -1), 1, -1, 0.5, math.Inf(1), math.Inf(-1), math.NaN(),
		0x1p-1074, 0x1p-1022, 0x1.fffffffffffffp-1023, 0x1.0000000000001p-1022,
		math.MaxFloat64,
		0x1p-27, 0x1.fffffffffffffp-28, // cos: the tiny path, below 2^-27
		0x1p-26, 0x1.fffffffffffffp-27, // sin: the tiny path, below 2^-26
		0x1p-16, 0x1.fffffffffffffp-17, // sin: the small accurate path
		0x1p31, 0x1.fffffffffffffp+30, // the reduction of large arguments
		// cos: the exceptions of cos_large_accurate
		0x1.8000000000009p-23, 0x1.8000000000024p-22, 0x1.800000000009p-21, 0x1.20000000000f3p-20,
		// the failures of the fast path of large arguments with a smaller eps
		0x1.54a9ad28f0a25p+225, 0x1.64dd7934d0fdfp+953,
		// the float64 closest to a multiple of pi/2
		0x1.6ac5b262ca1ffp+849, // 6381956970095103 * 2^797
	}
	// Each biased exponent from that of 2^-28 to the largest, which covers each
	// shift of the tables of the reductions (reduce_large and
	// reduce_large_acc, f = 0 and the others, i = -1 and the others).
	for e := 1023 - 28; e <= 2046; e++ {
		x := math.Float64frombits(uint64(e) << 52)
		xs = append(xs, x, math.Nextafter(x, 0), math.Float64frombits(uint64(e)<<52|0xfffffffffffff))
	}
	n := len(xs)
	for _, x := range xs[:n] {
		xs = append(xs, -x)
	}
	return xs
}

// piMultiples returns the float64s nearest to k pi/4 for small k and for
// huge k, and their neighbors.
func piMultiples(r *rand.Rand, n int) []float64 {
	var ms []float64
	for k := 1; k <= 4096; k++ {
		ms = append(ms, float64(k))
	}
	for range n {
		ms = append(ms, math.Ldexp(math.Floor(math.Ldexp(1+r.Float64(), 52)), r.IntN(1022-52)))
	}
	var xs []float64
	for _, m := range ms {
		x := ref.SinCosPiMultiple(m)
		xs = append(xs, x, math.Nextafter(x, 0), math.Nextafter(x, math.Inf(1)), -x)
	}
	return xs
}

// sinCosInputs are the random inputs of TestSin and TestCos.
func sinCosInputs(seed uint64, n int) []float64 {
	r := rand.New(rand.NewPCG(seed, seed+1))
	xs := sinCosEdges()
	for range n {
		xs = append(xs,
			4*math.Pi*(r.Float64()-0.5),                  // [-2pi, 2pi]
			math.Ldexp(2*r.Float64()-1, 20),              // up to 2^20
			math.Float64frombits(r.Uint64()),             // any float64
			math.Ldexp(1+r.Float64(), r.IntN(2098)-1074), // every exponent
			math.Ldexp(2*r.Float64()-1, -r.IntN(32)),     // near 0
			math.Ldexp(2*r.Float64()-1, 31+r.IntN(4)),    // near 2^31
			-math.Ldexp(1+r.Float64(), 1000+r.IntN(24)),  // huge
		)
	}
	return append(xs, piMultiples(r, n/8)...)
}

func TestSin(t *testing.T) {
	n := 20000
	if quick() {
		n = 2000
	}
	checkUnary(t, "Sin", Sin, ref.Sin, sinCosInputs(1, n))
	checkUnary(t, "Sin on the hard cases", Sin, ref.Sin, column(hardCases(t, "binary64", "sin", 1), 0))

	// The accurate paths alone, which the fast paths rarely reach, on random
	// inputs of their ranges: they round correctly too.
	r := rand.New(rand.NewPCG(7, 8))
	var large, small []float64
	for range n / 4 {
		large = append(large, math.Ldexp(1+r.Float64(), -16+r.IntN(1040)), 4*math.Pi*(r.Float64()-0.5))
		small = append(small, math.Ldexp(2*r.Float64()-1, -16-r.IntN(11)))
	}
	large = append(large, piMultiples(r, n/16)...)
	for i, x := range large {
		if math.Abs(x) < 0x1p-16 {
			large[i] = math.Copysign(0x1p-16, x)
		}
	}
	checkUnary(t, "sin_sin_large_accurate", sin_sin_large_accurate, ref.Sin, large)
	checkUnary(t, "sin_sin_small_accurate", sin_sin_small_accurate, ref.Sin, small)

	// The NaNs that the C returns: the default quiet NaN, whatever x.
	for _, x := range []float64{math.Inf(1), math.Inf(-1), math.Float64frombits(0x7ff0000000000001),
		math.Float64frombits(0xfff8000000000123), math.NaN()} {
		if got := math.Float64bits(Sin(x)); got != 0x7ff8000000000000 {
			t.Errorf("Sin(%#x) = %#x, want 0x7ff8000000000000", math.Float64bits(x), got)
		}
	}
}

func TestSinFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	r := rand.New(rand.NewPCG(3, 4))
	xs := sinCosEdges()
	for range count(2000, 300) {
		xs = append(xs, math.Float64frombits(r.Uint64()), math.Ldexp(2*r.Float64()-1, -1000-r.IntN(80)))
	}
	tinyBefore := sinTininessBeforeRounding()
	for _, x := range xs {
		want := 0
		switch {
		case x == 0 || math.IsNaN(x) && !isSignaling(x):
		case math.IsInf(x, 0) || math.IsNaN(x):
			want = fpstatus.FPE_INVALID
		case math.Abs(x) == 0x1p-1022 && tinyBefore:
			// The C's fma(x, -0x1p-54, x), whose exact value is below
			// 2^-1022 and which rounds to x, raises underflow on the
			// hardware that detects tininess before rounding (arm64), not
			// on that which detects it after rounding (amd64), as
			// CORE-MATH's comment and wantRangeFlags assume.
			want = fpstatus.FPE_UNDERFLOW
		default:
			want = wantRangeFlags(ref.SinBig(x, 128))
		}
		if got := flagsOf(Sin, x); got != want {
			t.Errorf("Sin(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
	// A signaling NaN raises invalid, and gives a quiet NaN.
	snan := math.Float64frombits(0x7ff0000000000001)
	if got := flagsOf(Sin, snan); got != fpstatus.FPE_INVALID {
		t.Errorf("Sin(sNaN) raised %s, want invalid", flagNames(got))
	}
}

// isSignaling reports whether a NaN is signaling: its quiet bit is clear.
func isSignaling(x float64) bool { return math.Float64bits(x)&(1<<51) == 0 }

// sinTininessBeforeRounding reports whether the hardware detects tininess
// before rounding, as arm64 does, rather than after rounding, as amd64 does:
// whether a product whose exact value, (1 - 2^-104) 2^-1022, is below 2^-1022
// and rounds to 2^-1022, raises underflow.
func sinTininessBeforeRounding() bool {
	f := func(x float64) float64 { return float64(volatile64(x) * 0x1.ffffffffffffep-1023) }
	return flagsOf(f, 0x1.0000000000001p0)&fpstatus.FPE_UNDERFLOW != 0
}

func benchmarkUnary(b *testing.B, fs []struct {
	name string
	f    func(float64) float64
}, xs []float64) {
	for _, f := range fs {
		b.Run(f.name, func(b *testing.B) {
			s := 0.0
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095])
			}
			fenvSink = s
		})
	}
}

// sinCosBenchInputs are 4096 inputs in [-10, 10] and, with large, of every
// exponent from 2^31 to 2^1023.
func sinCosBenchInputs(large bool) []float64 {
	r := rand.New(rand.NewPCG(5, 6))
	xs := make([]float64, 4096)
	for i := range xs {
		if large {
			xs[i] = math.Ldexp(1+r.Float64(), 31+r.IntN(993))
		} else {
			xs[i] = -10 + 20*r.Float64()
		}
	}
	return xs
}

func BenchmarkSin(b *testing.B) {
	fs := []struct {
		name string
		f    func(float64) float64
	}{{"coremath", Sin}, {"math", math.Sin}}
	b.Run("moderate", func(b *testing.B) { benchmarkUnary(b, fs, sinCosBenchInputs(false)) })
	b.Run("large", func(b *testing.B) { benchmarkUnary(b, fs, sinCosBenchInputs(true)) })
}
