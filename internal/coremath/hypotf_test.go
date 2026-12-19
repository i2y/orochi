package coremath

import (
	"math"
	"math/big"
	"math/bits"
	"math/rand/v2"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

func init() {
	literalExceptions["hypotf.go"] = []string{
		// The conditions under which cr_hypotf sets errno, with
		// CORE_MATH_SUPPORT_ERRNO (doc.go): v.u > 0x7f7fffffu (twice) and
		// r >= 0x1p128 for overflow, and the underflow thresholds
		// 0x1.ffffffp-127, 0x1.fffffep-127 and 0x1p-126 (by rounding mode, from
		// fegetround).
		"-0x7f7fffff", "-0x7f7fffff", "-0x1p+128",
		"-0x1.ffffffp-127", "-0x1.fffffep-127", "-0x1p-126",
	}
}

// hypotfExactCases returns pairs (x, y) of float32s whose hypot is exact or a
// midpoint between two float32s: Pythagorean triples, scaled into the whole
// range (the subnormals included), and hypot(x, 0).
func hypotfExactCases(r *rand.Rand, n int) (xs, ys []float32) {
	add := func(a, b float64, e int) {
		x, y := float32(math.Ldexp(a, e)), float32(math.Ldexp(b, e))
		if float64(x) != math.Ldexp(a, e) || float64(y) != math.Ldexp(b, e) || math.IsInf(float64(x), 0) || math.IsInf(float64(y), 0) {
			return
		}
		xs, ys = append(xs, x, -y, y), append(ys, y, x, -x)
	}
	for range n {
		// (m^2 - n^2, 2mn, m^2 + n^2): the hypotenuse has up to 25 bits, a
		// midpoint when it has 25 and is odd.
		m := 2 + r.Int64N(5800)
		k := 1 + r.Int64N(m-1)
		a, b := float64(m*m-k*k), float64(2*m*k)
		add(a, b, r.IntN(300)-170)
		// m = k + 1: a = 2k+1 and b = 2k(k+1) are float32s, and for
		// 2897 <= k <= 4095 the hypotenuse 2k^2+2k+1 is an odd number of 25
		// bits, a midpoint.
		k = 2897 + r.Int64N(1199)
		add(float64(2*k+1), float64(2*k*(k+1)), r.IntN(300)-170)
		// small triples scaled into the subnormal range
		m = 2 + r.Int64N(60)
		k = 1 + r.Int64N(m-1)
		c := m*m + k*k
		add(float64(m*m-k*k), float64(2*m*k), -149+r.IntN(max(1, 126-149+150-bitLen(c))))
		// hypot(x, 0) = |x|
		x := math.Float32frombits(r.Uint32() &^ (1 << 31))
		if x == x && !math.IsInf(float64(x), 0) {
			xs, ys = append(xs, x, 0, -x), append(ys, 0, -x, float32(math.Copysign(0, -1)))
		}
	}
	return xs, ys
}

func bitLen(c int64) int { return 64 - bits.LeadingZeros64(uint64(c)) }

// hypotfInputs returns random inputs in several ranges, the special values and
// the edges of the C's paths, and the exact cases.
func hypotfInputs(seed uint64, n int) (xs, ys []float32) {
	r := rand.New(rand.NewPCG(seed, seed+1))
	inf, nan := float32(math.Inf(1)), float32(math.NaN())
	snan := math.Float32frombits(0x7fa00000)
	special := []float32{0, float32(math.Copysign(0, -1)), 1, -1, 3, 4, inf, -inf, nan, -nan, snan,
		0x1p-149, 0x1p-126, 0x1.fffffcp-127, math.MaxFloat32, -math.MaxFloat32, 0x1p127, 0x1p-13, 0x1.fffffep-13}
	for _, x := range special {
		for _, y := range special {
			xs, ys = append(xs, x), append(ys, y)
		}
	}
	for range n {
		// any x and y
		xs, ys = append(xs, math.Float32frombits(r.Uint32())), append(ys, math.Float32frombits(r.Uint32()))
		// x and y of close exponents
		e := r.IntN(270) - 145
		xs, ys = append(xs, float32(math.Ldexp(r.Float64(), e))), append(ys, float32(math.Ldexp(r.Float64(), e+r.IntN(5)-2)))
		// y near x*2^-12, the edge of the C's first path
		x := float32(math.Ldexp(1+r.Float64(), r.IntN(250)-125))
		y := float32(float64(x) * 0x1.fffffep-13 * (1 + 0x1p-20*(2*r.Float64()-1)))
		xs, ys = append(xs, x), append(ys, y)
		// results near the largest float32 and near the smallest normal
		for _, t := range []float64{0x1.fffffep127, 0x1p-126} {
			a := r.Float64() * math.Pi / 2
			xs, ys = append(xs, float32(t*math.Cos(a))), append(ys, float32(t*math.Sin(a)))
		}
	}
	ex, ey := hypotfExactCases(r, n/10+10)
	return append(xs, ex...), append(ys, ey...)
}

func TestHypotf(t *testing.T) {
	n := 50000
	if testing.Short() {
		n = 5000
	}
	xs, ys := hypotfInputs(1, n)
	checkBinary32(t, "Hypotf", Hypotf, ref.Hypotf, xs, ys)
	cases := hardCases32(t, "hypotf", 2)
	checkBinary32(t, "Hypotf on the hard cases", Hypotf, ref.Hypotf, column32(cases, 0), column32(cases, 1))
}

// TestHypotfSpecial checks the special cases of C99 Annex F (F.10.4.3) and
// the exact cases, on Hypotf and on the reference, and that the exact cases
// cover exact results, subnormal ones and midpoints.
func TestHypotfSpecial(t *testing.T) {
	inf, nan, negz := float32(math.Inf(1)), float32(math.NaN()), float32(math.Copysign(0, -1))
	snan := math.Float32frombits(0x7fa00000)
	cases := []struct{ x, y, want float32 }{
		{0, 0, 0}, {negz, negz, 0}, {negz, 0, 0}, {-3, 0, 3}, {negz, -0x1p-149, 0x1p-149},
		{inf, nan, inf}, {nan, -inf, inf}, {-inf, 2, inf}, {inf, snan, nan}, {snan, inf, nan},
		{nan, 1, nan}, {1, nan, nan}, {snan, 1, nan},
		{3, 4, 5}, {-0x3p-149, 0x4p-149, 0x5p-149}, {0x1.8p127, 0x1p+128 - 0x1p104, inf},
		{math.MaxFloat32, math.MaxFloat32, inf}, {math.MaxFloat32, 1, math.MaxFloat32},
		// 5793, 16779424 -> 16779425, a midpoint: rounds to the even 16779424
		{5793, 16779424, 16779424},
	}
	for _, c := range cases {
		for _, f := range []struct {
			name string
			f    func(float32, float32) float32
		}{{"Hypotf", Hypotf}, {"ref.Hypotf", ref.Hypotf}} {
			if got := f.f(c.x, c.y); !sameFloat32(got, c.want) {
				t.Errorf("%s(%s, %s) = %s, want %s", f.name, hex32(c.x), hex32(c.y), hex32(got), hex32(c.want))
			}
		}
	}
	xs, ys := hypotfExactCases(rand.New(rand.NewPCG(9, 10)), 4000)
	var nexact, nsub, nmid int
	for i, x := range xs {
		v, exact := ref.HypotBig(float64(x), float64(ys[i]), 128)
		if !exact {
			continue
		}
		switch f, acc := v.Float32(); {
		case acc != big.Exact:
			nmid++
		case math.Abs(float64(f)) < 0x1p-126:
			nsub++
		default:
			nexact++
		}
	}
	if nexact < 1000 || nsub < 500 || nmid < 1000 {
		t.Errorf("too few cases: %d exact normal, %d exact subnormal, %d midpoints", nexact, nsub, nmid)
	}
	t.Logf("%d exact normal, %d exact subnormal, %d midpoints", nexact, nsub, nmid)
}

// hypotfWantFlags returns the flags that hypotf(x, y) raises: invalid for a
// signaling NaN, and for a finite result, the flags of its exact value (none
// for an exact result that is a float32).
func hypotfWantFlags(x, y float32) int {
	switch {
	case isSNaN32(x) || isSNaN32(y):
		return fpstatus.FPE_INVALID
	case x != x || y != y || math.IsInf(float64(x), 0) || math.IsInf(float64(y), 0) || x == 0 && y == 0:
		return 0
	}
	v, exact := ref.HypotBig(float64(x), float64(y), 128)
	if exact {
		if _, acc := v.Float32(); acc == big.Exact {
			return 0
		}
	}
	return wantRangeFlags32Conv(v)
}

func TestHypotfFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	xs, ys := hypotfInputs(3, 5000)
	cases := hardCases32(t, "hypotf", 2)
	xs, ys = append(xs, column32(cases, 0)...), append(ys, column32(cases, 1)...)
	nbad := 0
	for i, x := range xs {
		y := ys[i]
		want := hypotfWantFlags(x, y)
		if got := flagsOf2_32(Hypotf, x, y); got != want {
			if nbad++; nbad <= 20 {
				t.Errorf("Hypotf(%s, %s) raised %s, want %s", hex32(x), hex32(y), flagNames(got), flagNames(want))
			}
		}
	}
	if nbad > 0 {
		t.Errorf("%d of %d inputs raised other flags", nbad, len(xs))
	}
	t.Logf("%d inputs compared", len(xs))
}

func BenchmarkHypotf(b *testing.B) {
	r := rand.New(rand.NewPCG(5, 6))
	xs, ys := make([]float32, 4096), make([]float32, 4096)
	for i := range xs {
		xs[i] = float32(math.Ldexp(r.Float64(), r.IntN(40)-20))
		ys[i] = float32(math.Ldexp(r.Float64(), r.IntN(40)-20))
	}
	for _, f := range []struct {
		name string
		f    func(float32, float32) float32
	}{{"coremath", Hypotf}, {"math", func(x, y float32) float32 { return float32(math.Hypot(float64(x), float64(y))) }}} {
		b.Run(f.name, func(b *testing.B) {
			s := float32(0)
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095], ys[i&4095])
			}
			fenvSink32 = s
		})
	}
}
