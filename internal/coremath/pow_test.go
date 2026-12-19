package coremath

import (
	"math"
	"math/big"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

func init() {
	literalExceptions["pow.go"] = []string{
		// #define ENABLE_FP (POW_ITERATION & 0x1) and the like: POW_ITERATION is
		// 15, every iteration is on, and the code is kept without the tests.
		"-0x1", "-0x2", "-0x4", "-0x8",
		// The conditions under which the C sets errno, with
		// CORE_MATH_SUPPORT_ERRNO (doc.go): |x| >= 0x1p512 and
		// |x| < 0x1p-511 for y = 2, |*r| < 0x1p-1022 in exact_pow and
		// |res_max| < 0x1p-1022 in the fast path.
		"-0x1p+512", "-0x1p-511", "-0x1p-1022", "-0x1p-1022",
	}
	literalExceptions["pow_h.go"] = []string{
		// The condition under which dint_tod sets errno (r.f == 0x1p+1 &&
		// e.f == 0x1p+1023), with CORE_MATH_SUPPORT_ERRNO (doc.go).
		"-0x1p+01", "-0x1p+1023",
		// The results of dint_tod_subnormal and qint_tod for the directed
		// rounding modes, FE_DOWNWARD and FE_UPWARD (doc.go).
		"-0x1p-1074", "-0x1p-1074", "-0x1p-1074", "-0x1p-1074",
	}
}

// powSpecialX and powSpecialY are the values whose pairs cover the special
// cases of Annex F, the edges of the C's paths and the range of float64.
var (
	powSpecialX = []float64{
		0, math.Copysign(0, -1), 1, -1, 2, -2, 0.5, -0.5, 3, -3, 10, -10,
		math.Inf(1), math.Inf(-1), math.NaN(), math.Float64frombits(0xfff8000000000000),
		0x1p-1074, -0x1p-1074, 0x1p-1022, 0x1.fffffffffffffp-1023, math.MaxFloat64, -math.MaxFloat64,
		1 - 0x1p-53, 1 + 0x1p-52, -(1 - 0x1p-53), -(1 + 0x1p-52), 0x1.6a09e667f3bccp-1, 0x1.6a09e667f3bcdp+0,
		0x1p-1, 0x1p+1023, 0x1p-1000, 7, 0x1.8p+0, 0x1.4p-3,
	}
	powSpecialY = []float64{
		0, math.Copysign(0, -1), 1, -1, 2, -2, 0.5, -0.5, 3, -3, 1.5, -1.5, 0.25, 0.75, 33, 34, 35,
		math.Inf(1), math.Inf(-1), math.NaN(),
		0x1p53, -0x1p53, 0x1p53 + 2, 0x1p53 - 1, -(0x1p53 - 1), 0x1p60, -0x1p60, 1e300, -1e300, math.MaxFloat64, -math.MaxFloat64,
		0x1p-1074, -0x1p-1074, 0x1p-969, 0x1p-970, 0x1.fffffffffffffp-970, -0x1p-969,
		0x1p1014, 0x1.fffffffffffffp+1013, -0x1p1014, 1074, 1075, -1074, -1075, 1024, 1023, -1022, 1076, 1077,
		0x1p-5, 0x3p-5, -0x1p-6, 0x1p-12,
	}
)

// powExactCases returns pairs (x, y) whose x^y is exact or a midpoint between
// two float64s: integer powers, squares and roots, powers of 2, and results in
// the subnormal range.
func powExactCases(r *rand.Rand, n int) (xs, ys []float64) {
	add := func(x, y float64) {
		if !math.IsInf(x, 0) && x != 0 {
			xs, ys = append(xs, x), append(ys, y)
			if isOddIntTest(y) || y == math.Trunc(y) {
				xs, ys = append(xs, -x), append(ys, y)
			}
		}
	}
	oddBelow := func(lim float64) float64 { // an odd integer in [1, lim)
		k := int64(lim) / 2
		if k < 1 {
			return 1
		}
		return float64(2*r.Int64N(k) + 1)
	}
	for range n {
		// m^y with m^y on at most 54 bits (a midpoint when it has 54), times
		// 2^(e y).
		y := float64(2 + r.IntN(33))
		m := oddBelow(math.Pow(2, 54/y))
		e := r.IntN(2000/int(y)+1) - 1000/int(y)
		add(math.Ldexp(m, e), y)
		// The largest m, with 53 or 54 bits.
		m = math.Floor(math.Pow(2, 54/y))
		if int64(m)%2 == 0 {
			m--
		}
		add(math.Ldexp(m, r.IntN(20)-10), y)
		// Results in the subnormal range: m^y 2^(e y) with e y >= -1074, or
		// e y = -1075 (midpoints) for y = 5, 25 and 43.
		e = -1074 / int(y)
		add(math.Ldexp(oddBelow(math.Pow(2, 40/y)), e+r.IntN(2)), y)
		for _, yy := range []float64{5, 25, 43} {
			add(math.Ldexp(oddBelow(math.Pow(2, 50/yy)), -1075/int(yy)), yy)
		}
		// Squares, square roots and the like: x = c^(2^k) 2^(2^k j) and
		// y = n/2^k, with x^y = c^n 2^(n j).
		k := 1 + r.IntN(5)
		q := 1 << k
		c := oddBelow(math.Pow(2, 53/float64(q)))
		j := r.IntN(2000/q+1) - 1000/q
		nn := 2*r.IntN(17) + 1
		add(math.Ldexp(math.Pow(c, float64(q)), q*j), float64(nn)/float64(q))
		add(math.Ldexp(math.Pow(c, float64(q)), q*j), -float64(nn)/float64(q))
		// Powers of 2: x = 2^e and y with e y an integer.
		e = r.IntN(2148) - 1074
		if e == 0 {
			e = 1
		}
		g := r.IntN(2100) - 1076 // the exponent of the result
		add(math.Ldexp(1, e), float64(g)/float64(e))
		tz := 0
		for ee := e; ee%2 == 0; ee /= 2 {
			tz++
		}
		if tz > 0 {
			d := 1 << r.IntN(tz+1)
			add(math.Ldexp(1, e), float64(2*r.IntN(1100*d/abs(e)+1)+1)/float64(d))
			add(math.Ldexp(1, e), -float64(2*r.IntN(1100*d/abs(e)+1)+1)/float64(d))
		}
	}
	return xs, ys
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func isOddIntTest(y float64) bool {
	return y == math.Trunc(y) && math.Abs(y) < 0x1p53 && int64(y)%2 != 0
}

// powInputs returns random inputs in several ranges, with the special values
// and the exact cases.
func powInputs(seed uint64, n int) (xs, ys []float64) {
	r := rand.New(rand.NewPCG(seed, seed+1))
	for _, x := range powSpecialX {
		for _, y := range powSpecialY {
			xs, ys = append(xs, x), append(ys, y)
		}
	}
	for range n {
		// moderate x and y
		xs, ys = append(xs, 10*r.Float64()), append(ys, 100*r.Float64()-50)
		// any positive x, small y
		xs, ys = append(xs, math.Float64frombits(r.Uint64()>>1)), append(ys, 4*r.Float64()-2)
		// x near 1, large y
		xs, ys = append(xs, 1+math.Ldexp(2*r.Float64()-1, -r.IntN(53))), append(ys, math.Ldexp(2*r.Float64()-1, r.IntN(70)))
		// x < 0 and y an integer
		xs, ys = append(xs, -100*r.Float64()), append(ys, float64(r.IntN(400)-200))
		// any x and y
		xs, ys = append(xs, math.Float64frombits(r.Uint64())), append(ys, math.Float64frombits(r.Uint64()))
		// any x, y of a size that keeps the result in range
		x := math.Float64frombits(r.Uint64() >> 1)
		xs, ys = append(xs, x), append(ys, (2200*r.Float64()-1100)/math.Log2(x))
		// results near overflow, near the smallest normal and in the
		// subnormal range
		for _, t := range []float64{1024, -1022, -1074, -1075} {
			x := math.Ldexp(1+r.Float64(), r.IntN(100)-50)
			if x == 1 {
				continue
			}
			xs, ys = append(xs, x), append(ys, t/math.Log2(x)*(1+0x1p-30*(2*r.Float64()-1)))
		}
		// tiny y, and y near 2^-969 (the C's threshold for the fast path)
		xs, ys = append(xs, 2*r.Float64()), append(ys, math.Ldexp(2*r.Float64()-1, -900-r.IntN(174)))
	}
	ex, ey := powExactCases(r, n/10+10)
	return append(xs, ex...), append(ys, ey...)
}

// powHardCases is hardCases(t, "binary64", "pow", 2), except that with
// -coremath.full the full file is read from a copy in which a hexadecimal
// value with no exponent gets the exponent p0: the full pow.wc has one, the
// integer 0x7109a7224ff4d (under "additional worst cases"), which C's strtod
// reads, but strconv.ParseFloat (parseWCValue in helpers_test.go) does not.
func powHardCases(t *testing.T) [][]float64 {
	t.Helper()
	if !*full {
		return hardCases(t, "binary64", "pow", 2)
	}
	cases := readWC(t, filepath.Join("testdata", "pow.wc"), 2)
	path := filepath.Join("..", "..", "third_party", "core-math-src", "src", "binary64", "pow", "pow.wc")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("-coremath.full needs %s (run tools/fetch-core-math.sh): %v", path, err)
	}
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		s, _, _ := strings.Cut(line, "#")
		fields := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
		for j, f := range fields {
			if l := strings.ToLower(f); strings.Contains(l, "0x") && !strings.Contains(l, "p") {
				fields[j] = f + "p0"
			}
		}
		lines[i] = strings.Join(fields, ",")
	}
	cp := filepath.Join(t.TempDir(), "pow.wc")
	if err := os.WriteFile(cp, []byte(strings.Join(lines, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	return append(cases, readWC(t, cp, 2)...)
}

func TestPow(t *testing.T) {
	n := 20000
	if testing.Short() {
		n = 2000
	}
	xs, ys := powInputs(1, n)
	checkBinary(t, "Pow", Pow, ref.Pow, xs, ys)
	cases := powHardCases(t)
	checkBinary(t, "Pow on the hard cases", Pow, ref.Pow, column(cases, 0), column(cases, 1))
}

// TestPowExact checks, on the exact cases and midpoints, that the C's
// is_exact (which decides whether pow keeps the inexact flag) agrees with the
// reference, whose exactness test is written independently (ref/pow.go), and
// that the cases cover exact floats, subnormals and midpoints.
func TestPowExact(t *testing.T) {
	xs, ys := powExactCases(rand.New(rand.NewPCG(9, 10)), 2000)
	var nbad, nfloat, nsub, nmid, nfrac int
	for i, x := range xs {
		y := ys[i]
		if tt := ref.PowLog2(math.Abs(x), y); tt > 1025 || tt < -1077 {
			continue
		}
		v, exact := ref.PowBig(x, y, 128)
		_, acc := v.Float64()
		want := exact && acc == big.Exact
		if got := pow_is_exact(math.Abs(x), y); got != want {
			if nbad++; nbad <= 20 {
				t.Errorf("pow_is_exact(%x, %x) = %v, want %v", math.Abs(x), y, got, want)
			}
		}
		switch {
		case want && math.Abs(Pow(x, y)) < 0x1p-1022:
			nsub++
		case want:
			nfloat++
		case exact:
			nmid++
		}
		if exact && y != math.Trunc(y) {
			nfrac++
		}
	}
	if nfloat < 1000 || nsub < 1000 || nmid < 1000 || nfrac < 1000 {
		t.Errorf("too few cases: %d exact normal, %d exact subnormal, %d midpoints, %d with y not an integer", nfloat, nsub, nmid, nfrac)
	}
	t.Logf("%d exact normal, %d exact subnormal, %d midpoints, %d with y not an integer", nfloat, nsub, nmid, nfrac)
}

// TestPowAnnexF checks the special cases of C99 Annex F (F.10.4.4) and IEEE
// 754-2019, the signs of the zeros included, on Pow and on the reference.
func TestPowAnnexF(t *testing.T) {
	inf, nan, negz := math.Inf(1), math.NaN(), math.Copysign(0, -1)
	snan := math.Float64frombits(0x7ff4000000000000)
	cases := []struct{ x, y, want float64 }{
		// pow(x, +-0) is 1 for any x, even a quiet NaN
		{nan, 0, 1}, {nan, negz, 1}, {inf, 0, 1}, {-inf, negz, 1}, {0, 0, 1}, {negz, negz, 1}, {-3, 0, 1},
		{snan, 0, nan},
		// pow(+1, y) is 1 for any y, even a quiet NaN
		{1, nan, 1}, {1, inf, 1}, {1, -inf, 1}, {1, -0x1.8p+1, 1}, {1, snan, nan},
		// pow(+-0, y) is +-inf for y an odd integer < 0
		{0, -1, inf}, {negz, -1, -inf}, {0, -3, inf}, {negz, -3, -inf}, {negz, -(0x1p53 - 1), -inf},
		// pow(+-0, y) is +inf for y < 0 and not an odd integer
		{0, -2, inf}, {negz, -2, inf}, {negz, -0.5, inf}, {negz, -0x1p53, inf}, {negz, -math.MaxFloat64, inf},
		// pow(+-0, -inf) is +inf
		{0, -inf, inf}, {negz, -inf, inf},
		// pow(+-0, +inf) is +0
		{0, inf, 0}, {negz, inf, 0},
		// pow(+-0, y) is +-0 for y an odd integer > 0
		{0, 3, 0}, {negz, 3, negz}, {negz, 1, negz}, {negz, 0x1p53 - 1, negz},
		// pow(+-0, y) is +0 for y > 0 and not an odd integer
		{negz, 2, 0}, {negz, 0.5, 0}, {negz, 0x1p-1074, 0}, {negz, 0x1p53, 0},
		// pow(-1, +-inf) is 1
		{-1, inf, 1}, {-1, -inf, 1},
		// pow(x, y) is a NaN for a finite x < 0 and a finite non-integer y
		{-2, 0.5, nan}, {-1, 0x1.0000000000001p+0, nan}, {-0x1p-1074, -0.5, nan},
		// pow(x, -inf) is +inf for |x| < 1 and +0 for |x| > 1
		{0.5, -inf, inf}, {-0.5, -inf, inf}, {2, -inf, 0}, {-2, -inf, 0},
		{1 - 0x1p-53, -inf, inf}, {-(1 + 0x1p-52), -inf, 0},
		// pow(x, +inf) is +0 for |x| < 1 and +inf for |x| > 1
		{0.5, inf, 0}, {-0.5, inf, 0}, {2, inf, inf}, {-2, inf, inf}, {inf, inf, inf}, {-inf, inf, inf},
		{inf, -inf, 0}, {-inf, -inf, 0},
		// pow(-inf, y) is -0 for y an odd integer < 0, +0 for y < 0 otherwise
		{-inf, -1, negz}, {-inf, -3, negz}, {-inf, -2, 0}, {-inf, -0.5, 0},
		// pow(-inf, y) is -inf for y an odd integer > 0, +inf for y > 0 otherwise
		{-inf, 1, -inf}, {-inf, 3, -inf}, {-inf, 2, inf}, {-inf, 0.5, inf},
		// pow(+inf, y) is +0 for y < 0 and +inf for y > 0
		{inf, -1, 0}, {inf, -0x1p-1074, 0}, {inf, 0x1p-1074, inf}, {inf, 3, inf},
		// NaNs
		{nan, 1, nan}, {2, nan, nan}, {-1, nan, nan}, {snan, nan, nan}, {nan, snan, nan},
		// The signs of results for x < 0 and an integer y
		{-2, 3, -8}, {-2, -3, -0.125}, {-2, 2, 4}, {-0.5, -1, -2}, {-2, 1075, -inf}, {-2, 1076, inf},
		{-2, -1075, negz}, {-2, -1076, 0}, {-0.5, 0x1p53, 0}, {-3, 0x1p53 - 1, -inf},
	}
	for _, c := range cases {
		for _, f := range []struct {
			name string
			f    func(float64, float64) float64
		}{{"Pow", Pow}, {"ref.Pow", ref.Pow}} {
			if got := f.f(c.x, c.y); !sameFloat(got, c.want) {
				t.Errorf("%s(%v, %v) = %v, want %v", f.name, c.x, c.y, got, c.want)
			}
		}
	}
}

// powWantFlags returns the flags that pow(x, y) raises: invalid for a
// signaling NaN and for x < 0 with y not an integer, divide-by-zero for
// x = +-0 and y < 0 finite, and for a finite result, the flags of its exact
// value (none for an exact result that is a float64).
func powWantFlags(x, y float64) int {
	isSNaN := func(v float64) bool { return math.IsNaN(v) && math.Float64bits(v)&(1<<51) == 0 }
	switch {
	case math.IsNaN(x) || math.IsNaN(y):
		if isSNaN(x) || isSNaN(y) {
			return fpstatus.FPE_INVALID
		}
		return 0
	case y == 0 || x == 1 || math.IsInf(x, 0) || math.IsInf(y, 0):
		return 0
	case x == 0:
		if y < 0 {
			return fpstatus.FPE_DIVIDEBYZERO
		}
		return 0
	case x < 0 && y != math.Trunc(y):
		return fpstatus.FPE_INVALID
	}
	t := ref.PowLog2(math.Abs(x), y)
	switch {
	case t > 1025:
		return fpstatus.FPE_OVERFLOW
	case t < -1077:
		return fpstatus.FPE_UNDERFLOW
	}
	v, exact := ref.PowBig(x, y, 128)
	if exact {
		if _, acc := v.Float64(); acc == big.Exact {
			return 0
		}
	}
	return wantRangeFlags(v)
}

func TestPowFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	xs, ys := powInputs(3, 2000)
	cases := hardCases(t, "binary64", "pow", 2)
	if len(cases) > 20000 {
		cases = cases[:20000]
	}
	xs, ys = append(xs, column(cases, 0)...), append(ys, column(cases, 1)...)
	snan := math.Float64frombits(0x7ff0000000000001)
	for _, v := range []float64{0, 1, 2, -1, 0.5, math.Inf(1), math.NaN()} {
		xs, ys = append(xs, snan, v), append(ys, v, snan)
	}
	nbad := 0
	for i, x := range xs {
		y := ys[i]
		want := powWantFlags(x, y)
		if got := flagsOf2(Pow, x, y); got != want {
			if nbad++; nbad <= 20 {
				t.Errorf("Pow(%x, %x) raised %s, want %s", x, y, flagNames(got), flagNames(want))
			}
		}
	}
	if nbad > 0 {
		t.Errorf("%d of %d inputs raised other flags", nbad, len(xs))
	}
	t.Logf("%d inputs compared", len(xs))
}

func BenchmarkPow(b *testing.B) {
	r := rand.New(rand.NewPCG(5, 6))
	xs, ys := make([]float64, 4096), make([]float64, 4096)
	for i := range xs {
		xs[i] = 10 * r.Float64()
		ys[i] = 40*r.Float64() - 20
	}
	for _, f := range []struct {
		name string
		f    func(float64, float64) float64
	}{{"coremath", Pow}, {"math", math.Pow}} {
		b.Run(f.name, func(b *testing.B) {
			s := 0.0
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095], ys[i&4095])
			}
			fenvSink = s
		})
	}
}
