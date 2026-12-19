package vm

import (
	"bufio"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/coremath"
	"github.com/i2y/orochi/internal/coremath/ref"
)

// TestLibmMatchesCoremath checks that the functions of libm.go give the values
// of internal/coremath, the translation of CORE-MATH: both round correctly,
// so they agree on every argument. The arguments are random ones and the
// samples of CORE-MATH's hard cases in internal/coremath/testdata. NaN
// results compare only as NaNs: libm.go returns macOS's NaNs, and coremath
// the NaNs of the hardware's operations, as CORE-MATH's C does.
func TestLibmMatchesCoremath(t *testing.T) {
	unary := []struct {
		name          string
		libm, cm, ref func(float64) float64
	}{
		{"exp", libm_exp, coremath.Exp, ref.Exp},
		{"exp2", libm_exp2, coremath.Exp2, ref.Exp2},
		{"expm1", libm_expm1, coremath.Expm1, ref.Expm1},
		{"log", libm_log, coremath.Log, ref.Log},
		{"log2", libm_log2, coremath.Log2, ref.Log2},
		{"log10", libm_log10, coremath.Log10, ref.Log10},
		{"log1p", libm_log1p, coremath.Log1p, ref.Log1p},
		{"cbrt", libm_cbrt, coremath.Cbrt, ref.Cbrt},
		{"sin", libm_sin, coremath.Sin, ref.Sin},
		{"cos", libm_cos, coremath.Cos, ref.Cos},
		{"atan", libm_atan, coremath.Atan, ref.Atan},
		{"asin", libm_asin, coremath.Asin, ref.Asin},
		{"acos", libm_acos, coremath.Acos, ref.Acos},
		{"tan", libm_tan, coremath.Tan, ref.Tan},
		{"sinh", libm_sinh, coremath.Sinh, ref.Sinh},
		{"cosh", libm_cosh, coremath.Cosh, ref.Cosh},
		{"tanh", libm_tanh, coremath.Tanh, ref.Tanh},
		{"asinh", libm_asinh, coremath.Asinh, ref.Asinh},
		{"acosh", libm_acosh, coremath.Acosh, ref.Acosh},
		{"atanh", libm_atanh, coremath.Atanh, ref.Atanh},
		{"erf", libm_erf, coremath.Erf, ref.Erf},
		{"erfc", libm_erfc, coremath.Erfc, ref.Erfc},
	}
	r := rand.New(rand.NewPCG(7, 8))
	var random []float64
	for range 1 << 14 {
		random = append(random, math.Float64frombits(r.Uint64()), -750+1500*r.Float64(),
			math.Ldexp(2*r.Float64()-1, -r.IntN(60)), 1e3*(2*r.Float64()-1))
	}
	for _, f := range unary {
		xs := append(coremathHardCases(t, f.name), random...)
		bad := 0
		for _, x := range xs {
			if f.name == "erfc" && x >= 27.2 {
				continue // libm_erfc is 0 there, as macOS's erfc
			}
			a, b := f.libm(x), f.cm(x)
			if math.Float64bits(a) != math.Float64bits(b) && !(math.IsNaN(a) && math.IsNaN(b)) {
				if bad++; bad <= 10 {
					t.Errorf("%s(%x): libm.go %x, coremath %x, correctly rounded %x", f.name, x, a, b, f.ref(x))
				}
			}
		}
		if bad > 0 {
			t.Errorf("%s: %d of %d values differ", f.name, bad, len(xs))
		} else {
			t.Logf("%s: %d values agree", f.name, len(xs))
		}
	}
}

// TestLibmMatchesCoremath2 is TestLibmMatchesCoremath for the functions of two
// arguments.
func TestLibmMatchesCoremath2(t *testing.T) {
	binary := []struct {
		name          string
		libm, cm, ref func(float64, float64) float64
	}{
		{"atan2", libm_atan2, coremath.Atan2, ref.Atan2},
		{"pow", libm_pow, coremath.Pow, ref.Pow},
	}
	r := rand.New(rand.NewPCG(9, 10))
	var random [][2]float64
	for range 1 << 15 {
		random = append(random, [2]float64{math.Float64frombits(r.Uint64()), math.Float64frombits(r.Uint64())},
			[2]float64{1e3 * (2*r.Float64() - 1), 1e3 * (2*r.Float64() - 1)})
	}
	for _, f := range binary {
		cases := random
		for _, row := range coremathHardCasesN(t, f.name, 2) {
			cases = append(cases, [2]float64{row[0], row[1]})
		}
		bad := 0
		for _, c := range cases {
			a, b := f.libm(c[0], c[1]), f.cm(c[0], c[1])
			if math.Float64bits(a) != math.Float64bits(b) && !(math.IsNaN(a) && math.IsNaN(b)) {
				if bad++; bad <= 10 {
					t.Errorf("%s(%x, %x): libm.go %x, coremath %x, correctly rounded %x", f.name, c[0], c[1], a, b, f.ref(c[0], c[1]))
				}
			}
		}
		if bad > 0 {
			t.Errorf("%s: %d of %d values differ", f.name, bad, len(cases))
		} else {
			t.Logf("%s: %d values agree", f.name, len(cases))
		}
	}
}

// coremathHardCases returns the inputs of internal/coremath/testdata/<name>.wc
// of a function of one argument.
func coremathHardCases(t *testing.T, name string) []float64 {
	t.Helper()
	var xs []float64
	for _, row := range coremathHardCasesN(t, name, 1) {
		xs = append(xs, row[0])
	}
	return xs
}

// coremathHardCasesN returns the rows of n values of
// internal/coremath/testdata/<name>.wc, separated by commas or spaces, with
// comments after '#'.
func coremathHardCasesN(t *testing.T, name string, n int) [][]float64 {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "coremath", "testdata", name+".wc"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var rows [][]float64
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		s, _, _ := strings.Cut(sc.Text(), "#")
		fields := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
		if len(fields) == 0 {
			continue
		}
		if len(fields) != n {
			t.Fatalf("%s.wc: %q has %d values, want %d", name, s, len(fields), n)
		}
		row := make([]float64, n)
		for i, v := range fields {
			switch u := strings.ToLower(strings.TrimLeft(v, "+-")); {
			case u == "snan" || u == "nan":
				row[i] = math.NaN()
				continue
			case strings.HasPrefix(u, "0x") && !strings.Contains(u, "p"):
				v += "p0" // C reads 0x1 without an exponent
			}
			if row[i], err = strconv.ParseFloat(v, 64); err != nil {
				t.Fatalf("%s.wc: %v", name, err)
			}
		}
		rows = append(rows, row)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return rows
}
