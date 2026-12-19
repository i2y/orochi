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
	// with 0x1p-126f twice (the tiny path and the end).
	literalExceptions["atan2f.go"] = append(literalExceptions["atan2f.go"], "-0x1p-126", "-0x1p-126")
	// offl[] has 2*pi2l, a constant expression of the C: its value is written
	// (doc.go), for 2*pi2l and for -2*pi2l.
	literalExceptions["atan2f.go"] = append(literalExceptions["atan2f.go"], "+0x1.1a62633145c07p-53", "+0x1.1a62633145c07p-53")
}

var atan2fEdges = []float32{
	0, float32(math.Copysign(0, -1)), 1, -1, 0.5, 3, float32(math.Inf(1)), float32(math.Inf(-1)),
	math.Float32frombits(0x7fc00000), math.Float32frombits(0x7fa00000),
	0x1p-149, -0x1p-149, 0x1p-126, 0x0.fffffep-126, 0x1p-100, 0x1p100, 0x1p127, math.MaxFloat32, -math.MaxFloat32,
	0x1p-25, 0x1p25, 0x1p-26, 0x1p26, 0x1p-24, 0x1p24, 0x1p-27, 0x1p27, 0x1p-28, 0x1p28, 0x1p-13, 0x1p13,
	0x1.fffffep-1, 0x1.000002p+0,
}

func atan2fPairs(r *rand.Rand, n int) (ys, xs []float32) {
	add := func(y, x float32) { ys = append(ys, y); xs = append(xs, x) }
	for _, y := range atan2fEdges {
		for _, x := range atan2fEdges {
			add(y, x)
			add(-y, x)
			add(y, -x)
			add(-y, -x)
		}
	}
	sign := func() float32 { return float32(1 - 2*(r.Int()&1)) }
	f := func(lo, hi int) float32 { return float32(math.Ldexp(1+r.Float64(), lo+r.IntN(hi-lo))) * sign() }
	for range n {
		y, x := f(-20, 20), f(-20, 20)
		add(y, x)
		// the ratio y/x at any scale: the fast path, and where |y/x| is 2^27 or more or less
		add(f(-149, 127), f(-149, 127))
		add(y, float32(math.Ldexp(float64(y), r.IntN(120)-60))*(1+0x1p-23*float32(r.IntN(100)))*sign())
		// the subnormals
		add(math.Float32frombits(r.Uint32()&0x807fffff), f(-40, 40))
		add(f(-40, 40), math.Float32frombits(r.Uint32()&0x807fffff))
		add(math.Float32frombits(r.Uint32()&0x807fffff), math.Float32frombits(r.Uint32()&0x807fffff))
		// the y/x around 1, and tiny y/x
		x1 := f(-50, 50)
		add(x1*(1+0x1p-5*float32(2*r.Float64()-1)), x1)
		for _, e := range []float64{-20, -24, -25, -26, -30} {
			add(float32(float64(x1)*math.Ldexp(1+r.Float64(), int(e))), x1)
		}
		// any float32
		add(math.Float32frombits(r.Uint32()), math.Float32frombits(r.Uint32()))
	}
	return ys, xs
}

// atan2f_hardCases is hardCases32(t, "atan2f", 2), except that a value that is
// not a float32 is rounded to the nearest one, as the C's strtof reads it:
// atan2f.wc has 0x1.fffffep-127 (a subnormal's 24 bits), which rounds to
// 2^-126, and hardCases32 refuses it.
func atan2f_hardCases(t *testing.T) [][]float32 {
	t.Helper()
	cases := readWC(t, "testdata/atan2f.wc", 2)
	if *full {
		cases = append(cases, readWC(t, "../../third_party/core-math-src/src/binary32/atan2/atan2f.wc", 2)...)
	}
	cases32 := make([][]float32, len(cases))
	for i, c := range cases {
		cases32[i] = []float32{float32(c[0]), float32(c[1])}
	}
	return cases32
}

func TestAtan2f(t *testing.T) {
	n := 200000
	if testing.Short() {
		n = 20000
	}
	r := rand.New(rand.NewPCG(1, 2))
	ys, xs := atan2fPairs(r, n)
	checkBinary32(t, "Atan2f", Atan2f, ref.Atan2f, ys, xs)
	hc := atan2f_hardCases(t) // y, x (and x, y below)
	hy, hx := make([]float32, len(hc)), make([]float32, len(hc))
	for i, c := range hc {
		hy[i], hx[i] = c[0], c[1]
	}
	checkBinary32(t, "Atan2f on the hard cases", Atan2f, ref.Atan2f, hy, hx)
	checkBinary32(t, "Atan2f on the hard cases, swapped", Atan2f, ref.Atan2f, hx, hy)
}

func TestAtan2fFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	r := rand.New(rand.NewPCG(3, 4))
	ys, xs := atan2fPairs(r, 5000)
	hc := atan2f_hardCases(t)
	for i := 0; i < len(hc); i += 4 {
		ys = append(ys, hc[i][0])
		xs = append(xs, hc[i][1])
	}
	for i := range ys {
		y, x := ys[i], xs[i]
		want := 0
		switch {
		case x != x || y != y:
			// a signaling NaN raises invalid, a quiet NaN nothing
			if x != x && math.Float32bits(x)&(1<<22) == 0 || y != y && math.Float32bits(y)&(1<<22) == 0 {
				want = fpstatus.FPE_INVALID
			}
		case x == 0 || y == 0 || math.IsInf(float64(x), 0) || math.IsInf(float64(y), 0):
			// the multiples of pi, and the zeros
		default:
			// A result that is 2^-126 and is below it before rounding (such as
			// atan2(1, 2^126)) raises underflow on ARM, whose tininess is detected
			// before rounding, and not on x86; wantRangeFlags32 has the rule after
			// rounding.
			if math.Abs(float64(ref.Atan2f(y, x))) == 0x1p-126 {
				continue
			}
			want = wantRangeFlags32(ref.Atan2Big(float64(y), float64(x), 128))
		}
		if got := flagsOf2_32(Atan2f, y, x); got != want {
			t.Errorf("Atan2f(%x, %x) raised %s, want %s", y, x, flagNames(got), flagNames(want))
		}
	}
	t.Logf("%d pairs", len(ys))
}

func BenchmarkAtan2f(b *testing.B) {
	r := rand.New(rand.NewPCG(5, 6))
	ys := make([]float32, 4096)
	xs := make([]float32, 4096)
	for i := range ys {
		ys[i] = float32(-20 + 40*r.Float64())
		xs[i] = float32(-20 + 40*r.Float64())
	}
	for _, f := range []struct {
		name string
		f    func(float32, float32) float32
	}{{"coremath", Atan2f}, {"math", func(y, x float32) float32 { return float32(math.Atan2(float64(y), float64(x))) }}} {
		b.Run(f.name, func(b *testing.B) {
			var s float32
			for i := 0; b.Loop(); i++ {
				s += f.f(ys[i&4095], xs[i&4095])
			}
			fenvSink32 = s
		})
	}
}
