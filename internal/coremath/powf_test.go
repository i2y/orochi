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
	literalExceptions["powf.go"] = []string{
		// is_inf, defined and used only with CORE_MATH_SUPPORT_ERRNO
		// ((u.u << 1) >= 0xff000000ull), and the conditions under which
		// cr_powf and as_powf_accurate2 set errno (doc.go): the underflow
		// thresholds 0x1.ffffffp-127, 0x1.fffffep-127 and 0x1p-126 (by
		// rounding mode, from fegetround), and |rr|, |eh| >= 0x1p128 and
		// |res| < 0x1p-126f.
		"-0xff000000", "-0x1.ffffffp-127", "-0x1.fffffep-127", "-0x1p-126", "-0x1p-126",
		"-0x1p+128", "-0x1p+128",
	}
}

var (
	powfSpecialX = []float32{
		0, float32(math.Copysign(0, -1)), 1, -1, 2, -2, 0.5, -0.5, 3, -3, 10, -10,
		float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.NaN()),
		0x1p-149, -0x1p-149, 0x1p-126, 0x1.fffffcp-127, math.MaxFloat32, -math.MaxFloat32,
		1 - 0x1p-24, 1 + 0x1p-23, -(1 - 0x1p-24), -(1 + 0x1p-23), 0x1.6a09e6p-1, 0x1.6a09e6p+0,
		0x1p127, 0x1p-100, 7, 0x1.8p+0, 0x1.4p-3, 0x1.fd12b4p-1,
	}
	powfSpecialY = []float32{
		0, float32(math.Copysign(0, -1)), 1, -1, 2, -2, 0.5, -0.5, 3, -3, 1.5, -1.5, 0.25, 0.75, 15, 16, 17,
		float32(math.Inf(1)), float32(math.Inf(-1)), float32(math.NaN()),
		0x1p24, -0x1p24, 0x1p24 + 2, 0x1p24 - 1, -(0x1p24 - 1), 0x1p30, -0x1p30, 1e30, -1e30, math.MaxFloat32, -math.MaxFloat32,
		0x1p-149, -0x1p-149, 0x1p-30, -0x1p-30, 128, 127, -126, -149, -150, 149, 150, 151, 152,
		0x1p-4, 0x3p-4, -0x1p-5, -0x1.d0b058p+13, -0x1.2ap+7,
	}
)

// add32 appends (x, y) when both are float32s, and (-x, y) too for an
// integer y.
func add32(xs, ys []float32, x, y float64) ([]float32, []float32) {
	fx, fy := float32(x), float32(y)
	if float64(fx) != x || float64(fy) != y || fx == 0 || math.IsInf(x, 0) {
		return xs, ys
	}
	xs, ys = append(xs, fx), append(ys, fy)
	if y == math.Trunc(y) {
		xs, ys = append(xs, -fx), append(ys, fy)
	}
	return xs, ys
}

// powfExactCases returns pairs (x, y) of float32s whose x^y is exact or a
// midpoint between two float32s: integer powers, squares and roots, powers of
// 2, and results in the subnormal range.
func powfExactCases(r *rand.Rand, n int) (xs, ys []float32) {
	oddBelow := func(lim float64) float64 { // an odd integer in [1, lim)
		k := int64(lim) / 2
		if k < 1 {
			return 1
		}
		return float64(2*r.Int64N(k) + 1)
	}
	for range n {
		// m^y on at most 25 bits (a midpoint when it has 25), times 2^(e y).
		y := float64(2 + r.IntN(15))
		m := oddBelow(math.Pow(2, 25/y))
		e := r.IntN(270/int(y)+1) - 145/int(y)
		xs, ys = add32(xs, ys, math.Ldexp(m, e), y)
		// The largest m, with 24 or 25 bits.
		m = math.Floor(math.Pow(2, 25/y))
		if int64(m)%2 == 0 {
			m--
		}
		xs, ys = add32(xs, ys, math.Ldexp(m, r.IntN(10)-5), y)
		// Results in the subnormal range: m^y 2^(e y) with e y >= -149, and
		// e y = -150 (midpoints) for the divisors y of 150.
		xs, ys = add32(xs, ys, math.Ldexp(oddBelow(math.Pow(2, 20/y)), -149/int(y)+r.IntN(2)), y)
		for _, yy := range []float64{2, 3, 5, 6, 10, 15} {
			xs, ys = add32(xs, ys, math.Ldexp(oddBelow(math.Pow(2, 24/yy)), -150/int(yy)), yy)
		}
		// Squares, square roots and the like: x = c^(2^k) 2^(2^k j) and
		// y = +-n/2^k, with x^y = c^(+-n) 2^(+-n j).
		k := 1 + r.IntN(4)
		q := 1 << k
		c := oddBelow(math.Pow(2, 24/float64(q)))
		nn := 2*r.IntN(13) + 1
		j := r.IntN(250/nn+1) - 125/nn
		xs, ys = add32(xs, ys, math.Ldexp(math.Pow(c, float64(q)), q*j), float64(nn)/float64(q))
		xs, ys = add32(xs, ys, math.Ldexp(math.Pow(c, float64(q)), q*j), -float64(nn)/float64(q))
		// Powers of 2: x = 2^e and y with e y an integer.
		e = r.IntN(276) - 149
		if e == 0 {
			e = 1
		}
		g := r.IntN(282) - 151 // the exponent of the result
		xs, ys = add32(xs, ys, math.Ldexp(1, e), float64(g)/float64(e))
		tz := 0
		for ee := e; ee%2 == 0; ee /= 2 {
			tz++
		}
		if tz > 0 {
			d := 1 << r.IntN(tz+1)
			xs, ys = add32(xs, ys, math.Ldexp(1, e), float64(2*r.IntN(150*d/abs(e)+1)+1)/float64(d))
			xs, ys = add32(xs, ys, math.Ldexp(1, e), -float64(2*r.IntN(150*d/abs(e)+1)+1)/float64(d))
		}
	}
	return xs, ys
}

// powfInputs returns random inputs in several ranges, with the special values
// and the exact cases.
func powfInputs(seed uint64, n int) (xs, ys []float32) {
	r := rand.New(rand.NewPCG(seed, seed+1))
	for _, x := range powfSpecialX {
		for _, y := range powfSpecialY {
			xs, ys = append(xs, x), append(ys, y)
		}
	}
	f := func(v float64) float32 { return float32(v) }
	for range n {
		// moderate x and y
		xs, ys = append(xs, f(10*r.Float64())), append(ys, f(40*r.Float64()-20))
		// any positive x, small y
		xs, ys = append(xs, math.Float32frombits(r.Uint32()>>1)), append(ys, f(4*r.Float64()-2))
		// x near 1, large y
		xs, ys = append(xs, f(1+math.Ldexp(2*r.Float64()-1, -r.IntN(24)))), append(ys, f(math.Ldexp(2*r.Float64()-1, r.IntN(40))))
		// x < 0 and y an integer
		xs, ys = append(xs, f(-30*r.Float64())), append(ys, float32(r.IntN(60)-30))
		// any x and y
		xs, ys = append(xs, math.Float32frombits(r.Uint32())), append(ys, math.Float32frombits(r.Uint32()))
		// any x, y of a size that keeps the result near the range
		x := math.Float32frombits(r.Uint32() >> 1)
		if x != 1 && x != 0 && !math.IsInf(float64(x), 0) {
			xs, ys = append(xs, x), append(ys, f((300*r.Float64()-160)/math.Log2(float64(x))))
		}
		// results near overflow, near the smallest normal and in the
		// subnormal range
		for _, t := range []float64{128, -126, -149, -150} {
			x := f(math.Ldexp(1+r.Float64(), r.IntN(40)-20))
			if x == 1 {
				continue
			}
			xs, ys = append(xs, x), append(ys, f(t/math.Log2(float64(x))*(1+0x1p-20*(2*r.Float64()-1))))
		}
		// x^y near 1: |z| < 2^-26 in cr_powf
		xs, ys = append(xs, f(2*r.Float64())), append(ys, f(math.Ldexp(2*r.Float64()-1, -30-r.IntN(100))))
	}
	ex, ey := powfExactCases(r, n/10+10)
	return append(xs, ex...), append(ys, ey...)
}

func TestPowf(t *testing.T) {
	n := 20000
	if testing.Short() {
		n = 2000
	}
	xs, ys := powfInputs(1, n)
	checkBinary32(t, "Powf", Powf, ref.Powf, xs, ys)
	cases := hardCases32(t, "powf", 2)
	checkBinary32(t, "Powf on the hard cases", Powf, ref.Powf, column32(cases, 0), column32(cases, 1))
}

// column32 is column for float32.
func column32(cases [][]float32, i int) []float32 {
	xs := make([]float32, len(cases))
	for j, c := range cases {
		xs[j] = c[i]
	}
	return xs
}

// TestPowfExact checks, on the exact cases and midpoints, that the C's
// is_exact (which decides the rounding test of as_powf_accurate2) agrees with
// the reference, whose exactness test is written independently (ref/pow.go),
// and that the cases cover exact floats, subnormals and midpoints. The inputs
// are those for which cr_powf may call is_exact, with x^y below 2^128 and
// above 2^-151 (z <= 2048 and z >= -2400 in cr_powf); see the orochi notes in
// powf_is_exact for why the others are left out.
func TestPowfExact(t *testing.T) {
	xs, ys := powfExactCases(rand.New(rand.NewPCG(9, 10)), 4000)
	var nbad, nfloat, nsub, nmid, nfrac int
	for i, x := range xs {
		y := ys[i]
		xd, yd := float64(x), float64(y)
		if tt := ref.PowLog2(math.Abs(xd), yd); tt > 129 || tt < -151 {
			continue
		}
		v, exact := ref.PowBig(xd, yd, 128)
		if a := new(big.Float).Abs(v); a.Cmp(big.NewFloat(0x1p128)) >= 0 || a.Cmp(big.NewFloat(0x1p-151)) < 0 {
			continue
		}
		f, acc := v.Float32()
		want := exact && acc == big.Exact
		if got := powf_is_exact(x, y); got != want {
			if nbad++; nbad <= 20 {
				t.Errorf("powf_is_exact(%s, %s) = %v, want %v", hex32(x), hex32(y), got, want)
			}
		}
		// A midpoint between two float32s: exact on 25 bits, which the
		// reference reports as exact (a result of at most 54 bits).
		mid := exact && !want && new(big.Float).SetPrec(25).Set(v).Cmp(v) == 0
		switch {
		case want && math.Abs(float64(f)) < 0x1p-126:
			nsub++
		case want:
			nfloat++
		case mid:
			nmid++
		}
		if want && y != float32(math.Trunc(float64(y))) {
			nfrac++
		}
	}
	if nfloat < 1000 || nsub < 500 || nmid < 1000 || nfrac < 500 {
		t.Errorf("too few cases: %d exact normal, %d exact subnormal, %d midpoints, %d exact with y not an integer", nfloat, nsub, nmid, nfrac)
	}
	t.Logf("%d exact normal, %d exact subnormal, %d midpoints, %d exact with y not an integer", nfloat, nsub, nmid, nfrac)
}

// TestPowfAnnexF checks the special cases of C99 Annex F (F.10.4.4) and IEEE
// 754-2019, the signs of the zeros included, on Powf and on the reference.
func TestPowfAnnexF(t *testing.T) {
	inf, nan, negz := float32(math.Inf(1)), float32(math.NaN()), float32(math.Copysign(0, -1))
	snan := math.Float32frombits(0x7fa00000)
	cases := []struct{ x, y, want float32 }{
		// pow(x, +-0) is 1 for any x, even a quiet NaN
		{nan, 0, 1}, {nan, negz, 1}, {inf, 0, 1}, {-inf, negz, 1}, {0, 0, 1}, {negz, negz, 1}, {-3, 0, 1},
		{snan, 0, nan},
		// pow(+1, y) is 1 for any y, even a quiet NaN
		{1, nan, 1}, {1, inf, 1}, {1, -inf, 1}, {1, -0x1.8p+1, 1}, {1, snan, nan},
		// pow(x, 1) is x, a NaN for a signaling NaN
		{-0x1.8p-149, 1, -0x1.8p-149}, {negz, 1, negz}, {snan, 1, nan},
		// pow(+-0, y) is +-inf for y an odd integer < 0
		{0, -1, inf}, {negz, -1, -inf}, {0, -3, inf}, {negz, -3, -inf}, {negz, -(0x1p24 - 1), -inf},
		// pow(+-0, y) is +inf for y < 0 and not an odd integer
		{0, -2, inf}, {negz, -2, inf}, {negz, -0.5, inf}, {negz, -0x1p24, inf}, {negz, -math.MaxFloat32, inf},
		// pow(+-0, -inf) is +inf
		{0, -inf, inf}, {negz, -inf, inf},
		// pow(+-0, +inf) is +0
		{0, inf, 0}, {negz, inf, 0},
		// pow(+-0, y) is +-0 for y an odd integer > 0
		{0, 3, 0}, {negz, 3, negz}, {negz, 0x1p24 - 1, negz},
		// pow(+-0, y) is +0 for y > 0 and not an odd integer
		{negz, 2, 0}, {negz, 0.5, 0}, {negz, 0x1p-149, 0}, {negz, 0x1p24, 0},
		// pow(-1, +-inf) is 1
		{-1, inf, 1}, {-1, -inf, 1},
		// pow(-1, y) for an integer y
		{-1, 3, -1}, {-1, -0x1p24, 1}, {-1, 0x1p24 - 1, -1},
		// pow(x, y) is a NaN for a finite x < 0 and a finite non-integer y
		{-2, 0.5, nan}, {-1, 0x1.000002p+0, nan}, {-0x1p-149, -0.5, nan}, {-1, 0.5, nan},
		// pow(x, -inf) is +inf for |x| < 1 and +0 for |x| > 1
		{0.5, -inf, inf}, {-0.5, -inf, inf}, {2, -inf, 0}, {-2, -inf, 0},
		{1 - 0x1p-24, -inf, inf}, {-(1 + 0x1p-23), -inf, 0},
		// pow(x, +inf) is +0 for |x| < 1 and +inf for |x| > 1
		{0.5, inf, 0}, {-0.5, inf, 0}, {2, inf, inf}, {-2, inf, inf}, {inf, inf, inf}, {-inf, inf, inf},
		{inf, -inf, 0}, {-inf, -inf, 0},
		// pow(-inf, y) is -0 for y an odd integer < 0, +0 for y < 0 otherwise
		{-inf, -1, negz}, {-inf, -3, negz}, {-inf, -2, 0}, {-inf, -0.5, 0},
		// pow(-inf, y) is -inf for y an odd integer > 0, +inf for y > 0 otherwise
		{-inf, 1, -inf}, {-inf, 3, -inf}, {-inf, 2, inf}, {-inf, 0.5, inf},
		// pow(+inf, y) is +0 for y < 0 and +inf for y > 0
		{inf, -1, 0}, {inf, -0x1p-149, 0}, {inf, 0x1p-149, inf}, {inf, 3, inf},
		// NaNs
		{nan, 2, nan}, {2, nan, nan}, {-1, nan, nan}, {snan, nan, nan}, {nan, snan, nan}, {-1, snan, nan},
		// The signs of results for x < 0 and an integer y
		{-2, 3, -8}, {-2, -3, -0.125}, {-2, 2, 4}, {-0.5, -1, -2}, {-2, 129, -inf}, {-2, 130, inf},
		{-2, -151, negz}, {-2, -152, 0}, {-0.5, 0x1p24, 0}, {-3, 0x1p24 - 1, -inf}, {-2, -149, -0x1p-149},
	}
	for _, c := range cases {
		for _, f := range []struct {
			name string
			f    func(float32, float32) float32
		}{{"Powf", Powf}, {"ref.Powf", ref.Powf}} {
			if got := f.f(c.x, c.y); !sameFloat32(got, c.want) {
				t.Errorf("%s(%s, %s) = %s, want %s", f.name, hex32(c.x), hex32(c.y), hex32(got), hex32(c.want))
			}
		}
	}
}

func isSNaN32(v float32) bool { return v != v && math.Float32bits(v)&(1<<22) == 0 }

// powfWantFlags returns the flags that powf(x, y) raises: invalid for a
// signaling NaN and for x < 0 with y not an integer, divide-by-zero for
// x = +-0 and y < 0 finite, and for a finite result, the flags of its exact
// value (none for an exact result that is a float32).
func powfWantFlags(x, y float32) int {
	xd, yd := float64(x), float64(y)
	switch {
	case x != x || y != y:
		if isSNaN32(x) || isSNaN32(y) {
			return fpstatus.FPE_INVALID
		}
		return 0
	case y == 0 || x == 1 || math.IsInf(xd, 0) || math.IsInf(yd, 0):
		return 0
	case x == 0:
		if y < 0 {
			return fpstatus.FPE_DIVIDEBYZERO
		}
		return 0
	case x < 0 && yd != math.Trunc(yd):
		return fpstatus.FPE_INVALID
	}
	t := ref.PowLog2(math.Abs(xd), yd)
	switch {
	case t > 129:
		return fpstatus.FPE_OVERFLOW
	case t < -151:
		return fpstatus.FPE_UNDERFLOW
	}
	v, exact := ref.PowBig(xd, yd, 128)
	if exact {
		if _, acc := v.Float32(); acc == big.Exact {
			return 0
		}
	}
	return powfRangeFlags32(v)
}

// powfTinyBefore is whether the hardware detects tininess before rounding
// (arm64) rather than after (amd64), which IEEE 754 leaves to the
// implementation: whether converting to float32 the float64 (1 - 2^-30) 2^-126,
// which rounds to 2^-126, raises underflow.
var powfTinyBefore = flagsOf32(func(x float32) float32 {
	return float32(float64(x) * volatile64(1-0x1p-30))
}, 0x1p-126)&fpstatus.FPE_UNDERFLOW != 0

// powfRangeFlags32 is wantRangeFlags32(v) for the inexact result v of Powf or
// Hypotf, whose last operation converts a float64 approximation of v to
// float32 (float res = rr.f in cr_powf and as_powf_accurate2, c = r and
// return t.f in cr_hypotf). Where the hardware detects tininess before
// rounding, that conversion raises underflow when the float64 is below
// 2^-126, even if it rounds to 2^-126: for v in [2^-126 (1 - 2^-25), 2^-126),
// which wantRangeFlags32 (CORE-MATH's rule, after rounding) counts as not
// tiny. The float64 is taken as v rounded to 53 bits: the C's is within a few
// float64 ulps of v, which decides only for v within some 2^-52 of 2^-126.
func powfRangeFlags32(v *big.Float) int {
	if d, _ := v.Float64(); powfTinyBefore && math.Abs(d) < 0x1p-126 {
		return fpstatus.FPE_UNDERFLOW
	}
	return wantRangeFlags32(v)
}

func TestPowfFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	xs, ys := powfInputs(3, 2000)
	cases := hardCases32(t, "powf", 2)
	if len(cases) > 30000 {
		cases = cases[:30000]
	}
	xs, ys = append(xs, column32(cases, 0)...), append(ys, column32(cases, 1)...)
	// Results just below 2^-126, which round to 2^-126: x^y within 2^-25 of
	// 2^-126 below it, for one y in some 200, as a ulp of y moves x^y by about
	// 2^-17.
	r := rand.New(rand.NewPCG(7, 8))
	nwindow := 0
	for range 20000 {
		x := float32(math.Ldexp(1+r.Float64(), r.IntN(20)-10))
		if x == 1 {
			continue
		}
		y := float32((-126 - 0x1p-26) / math.Log2(float64(x)))
		if v, exact := ref.PowBig(float64(x), float64(y), 128); !exact && v.Cmp(big.NewFloat(0x1p-126)) < 0 &&
			v.Cmp(big.NewFloat(0x1p-126*(1-0x1p-25))) >= 0 {
			nwindow++
		}
		xs, ys = append(xs, x), append(ys, y)
	}
	if nwindow < 20 {
		t.Errorf("%d results in [2^-126 (1 - 2^-25), 2^-126), too few", nwindow)
	}
	t.Logf("%d results in [2^-126 (1 - 2^-25), 2^-126)", nwindow)
	snan := math.Float32frombits(0x7f800001)
	for _, v := range []float32{0, 1, 2, -1, 0.5, float32(math.Inf(1)), float32(math.NaN())} {
		xs, ys = append(xs, snan, v), append(ys, v, snan)
	}
	nbad := 0
	for i, x := range xs {
		y := ys[i]
		want := powfWantFlags(x, y)
		if got := flagsOf2_32(Powf, x, y); got != want {
			if nbad++; nbad <= 20 {
				t.Errorf("Powf(%s, %s) raised %s, want %s", hex32(x), hex32(y), flagNames(got), flagNames(want))
			}
		}
	}
	if nbad > 0 {
		t.Errorf("%d of %d inputs raised other flags", nbad, len(xs))
	}
	t.Logf("%d inputs compared", len(xs))
}

func BenchmarkPowf(b *testing.B) {
	r := rand.New(rand.NewPCG(5, 6))
	xs, ys := make([]float32, 4096), make([]float32, 4096)
	for i := range xs {
		xs[i] = float32(10 * r.Float64())
		ys[i] = float32(40*r.Float64() - 20)
	}
	for _, f := range []struct {
		name string
		f    func(float32, float32) float32
	}{{"coremath", Powf}, {"math", func(x, y float32) float32 { return float32(math.Pow(float64(x), float64(y))) }}} {
		b.Run(f.name, func(b *testing.B) {
			s := float32(0)
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095], ys[i&4095])
			}
			fenvSink32 = s
		})
	}
}
