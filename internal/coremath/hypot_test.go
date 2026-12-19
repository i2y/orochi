package coremath

import (
	"bufio"
	"errors"
	"io/fs"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

func init() {
	// The C raises errno for overflow in an #ifdef CORE_MATH_SUPPORT_ERRNO block,
	// which the translation drops (doc.go): its comparison with the infinity.
	// 0x1p-1022 is the C's trig_uf, in the code that raises underflow, which
	// the translation does with raiseUnderflow (fenv.go).
	literalExceptions["hypot.go"] = append(literalExceptions["hypot.go"], "-0x7ff0000000000000", "-0x1p-1022")
}

var (
	hypotQNaN = math.Float64frombits(0x7ff8000000000001)
	hypotSNaN = math.Float64frombits(0x7ff0000000000001)
)

// hypotEdges are pairs of inputs at the edges of hypot's paths and of the range
// of float64.
var hypotEdges = [][2]float64{
	{0, 0}, {math.Copysign(0, -1), 0}, {0, math.Copysign(0, -1)}, {math.Copysign(0, -1), math.Copysign(0, -1)},
	{3, 4}, {-3, 4}, {3, -4}, {4, 3}, {5, 12}, {1, 0}, {0, 1}, {-1, 0}, {0, -2}, {1, 1}, {1, 1e-8}, {1, 0x1p-27}, {1, 0x1p-26},
	{0x1p-1074, 0}, {0, 0x1p-1074}, {0x1p-1074, 0x1p-1074}, {0x1p-1074, 3 * 0x1p-1074}, {3 * 0x1p-1074, 4 * 0x1p-1074},
	{0x1p-1022, 0x1p-1074}, {0x1p-1022, 0x1p-1022}, {0x1.fffffffffffffp-1023, 0x1.fffffffffffffp-1023},
	{0x1.fffffffffffffp-1023, 0x1p-1074}, {0x1.8p-1022, 0x1p-1074}, {0x1.fffffffffffffp-1023, 0},
	{math.MaxFloat64, 0}, {math.MaxFloat64, 1}, {math.MaxFloat64, math.MaxFloat64}, {math.MaxFloat64, 0x1p969},
	{math.MaxFloat64, 0x1p970}, {math.MaxFloat64, 0x1p971}, {math.MaxFloat64, 0x1.fffffffffffffp+970}, {0x1p1023, 0x1p1023},
	{0x1p1023, 0x1p-1074}, {-0x1p1023, 0x1p1023}, {0x1p-1074, math.MaxFloat64},
	{math.Inf(1), 0}, {math.Inf(-1), 1}, {1, math.Inf(1)}, {math.Inf(1), math.Inf(-1)}, {math.Inf(1), hypotQNaN},
	{hypotQNaN, math.Inf(-1)}, {math.Inf(1), -hypotQNaN}, {math.Inf(1), hypotSNaN}, {hypotSNaN, math.Inf(1)},
	{hypotQNaN, 1}, {1, hypotQNaN}, {hypotSNaN, 1}, {1, hypotSNaN}, {hypotQNaN, hypotQNaN}, {hypotQNaN, hypotSNaN},
	{math.NaN(), 0}, {0, math.NaN()},
}

func hypotInputs(n int, seed uint64) (xs, ys []float64) {
	r := rand.New(rand.NewPCG(seed, seed+1))
	add := func(x, y float64) {
		if r.IntN(2) == 0 {
			x = -x
		}
		if r.IntN(2) == 0 {
			y = -y
		}
		if r.IntN(2) == 0 {
			x, y = y, x
		}
		xs, ys = append(xs, x), append(ys, y)
	}
	for _, e := range hypotEdges {
		xs, ys = append(xs, e[0]), append(ys, e[1])
	}
	for range n {
		a := math.Ldexp(1+r.Float64(), r.IntN(60)-30)
		add(a, math.Ldexp(1+r.Float64(), r.IntN(60)-30))                                 // different scales
		add(a, a*(1+math.Ldexp(2*r.Float64()-1, -r.IntN(20))))                           // close to each other
		add(a, a*math.Ldexp(1+r.Float64(), -r.IntN(70)))                                 // y negligible, up to 2^-70
		add(math.Float64frombits(r.Uint64()>>1), math.Float64frombits(r.Uint64()>>1))    // any floats, NaNs included
		add(math.Ldexp(r.Float64(), -1022), math.Ldexp(r.Float64(), -1022))              // both subnormal
		add(math.Ldexp(1+r.Float64(), -1022-r.IntN(30)), math.Ldexp(r.Float64(), -1022)) // subnormal and tiny
		e := r.IntN(2046) - 1022
		add(math.Ldexp(1+r.Float64(), e), math.Ldexp(1+r.Float64(), e-r.IntN(30)))                // any binade
		add(math.Ldexp(1+r.Float64(), 1022-r.IntN(3)), math.Ldexp(1+r.Float64(), 1022-r.IntN(3))) // near overflow
		// Pythagorean triples, whose hypotenuse is exact, and those that need one
		// bit more than a float64 has: a midpoint.
		m, k := uint64(r.IntN(1<<27)+1), uint64(r.IntN(1<<27)+1)
		if m < k {
			m, k = k, m
		}
		x, y := m*m-k*k, 2*m*k
		if uint64(float64(x)) == x && uint64(float64(y)) == y {
			s := math.Ldexp(1, r.IntN(200)-100)
			add(float64(x)*s, float64(y)*s)
		}
	}
	return xs, ys
}

func TestHypot(t *testing.T) {
	n := 20000
	if testing.Short() {
		n = 2000
	}
	xs, ys := hypotInputs(n, 1)
	checkBinary(t, "Hypot", Hypot, ref.Hypot, xs, ys)
	cases := hypotHardCases(t)
	checkBinary(t, "Hypot on the hard cases", Hypot, ref.Hypot, column(cases, 0), column(cases, 1))
}

func TestHypotFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	xs, ys := hypotInputs(2000, 3)
	for i, x := range xs {
		y := ys[i]
		want := 0
		switch {
		case math.IsInf(x, 0) || math.IsInf(y, 0):
			if isSignalingNaN(x) || isSignalingNaN(y) {
				want = fpstatus.FPE_INVALID
			}
		case math.IsNaN(x) || math.IsNaN(y):
			if isSignalingNaN(x) || isSignalingNaN(y) {
				want = fpstatus.FPE_INVALID
			}
		case x == 0 && y == 0:
		default:
			// An exact result, a subnormal one too, raises nothing.
			if v, exact := ref.HypotBig(x, y, 128); !exact {
				want = wantRangeFlags(v)
			}
		}
		if got := flagsOf2(Hypot, x, y); got != want {
			t.Errorf("Hypot(%x, %x) raised %s, want %s", x, y, flagNames(got), flagNames(want))
		}
	}
}

func isSignalingNaN(x float64) bool {
	return math.IsNaN(x) && math.Float64bits(x)&(1<<51) == 0
}

func BenchmarkHypot(b *testing.B) {
	r := rand.New(rand.NewPCG(5, 6))
	xs := make([]float64, 4096)
	ys := make([]float64, 4096)
	for i := range xs {
		xs[i] = -20 + 40*r.Float64()
		ys[i] = -20 + 40*r.Float64()
	}
	for _, f := range []struct {
		name string
		f    func(float64, float64) float64
	}{{"coremath", Hypot}, {"math", math.Hypot}} {
		b.Run(f.name, func(b *testing.B) {
			s := 0.0
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095], ys[i&4095])
			}
			fenvSink = s
		})
	}
}

// hypotHardCases is hardCases(t, "binary64", "hypot", 2) for hypot.wc, whose
// "check sign of 0" section writes the zeros as 0x0, 0x0 and -0x0, which
// parseWCValue does not read (strconv.ParseFloat wants a binary exponent in a
// hexadecimal float): it is readWC with that parse.
func hypotHardCases(t *testing.T) [][]float64 {
	t.Helper()
	paths := []string{filepath.Join("testdata", "hypot.wc")}
	if *full {
		path := filepath.Join("..", "..", "third_party", "core-math-src", "src", "binary64", "hypot", "hypot.wc")
		if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("-coremath.full needs %s (run tools/fetch-core-math.sh)", path)
		}
		paths = append(paths, path)
	}
	var cases [][]float64
	for _, path := range paths {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		sc := bufio.NewScanner(f)
		for line := 1; sc.Scan(); line++ {
			s, _, _ := strings.Cut(sc.Text(), "#")
			fields := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
			if len(fields) == 0 {
				continue
			}
			if len(fields) != 2 {
				t.Fatalf("%s:%d: %d values, want 2", path, line, len(fields))
			}
			c := make([]float64, 2)
			for i, field := range fields {
				if !strings.ContainsAny(field, "pP") && strings.Contains(strings.ToLower(field), "0x") {
					field += "p+0"
				}
				if c[i], err = parseWCValue(field); err != nil {
					t.Fatalf("%s:%d: %v", path, line, err)
				}
			}
			cases = append(cases, c)
		}
		if err := sc.Err(); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	return cases
}
