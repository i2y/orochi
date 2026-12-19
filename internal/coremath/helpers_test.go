package coremath

import (
	"bufio"
	"errors"
	"flag"
	"io/fs"
	"math"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

var full = flag.Bool("coremath.full", false,
	"also check every hard case of third_party/core-math-src (tools/fetch-core-math.sh), which is slow")

// hardCases returns the inputs of the sample testdata/<name>.wc, and with
// -coremath.full those of third_party/core-math-src/src/<dir>/<name>/<name>.wc,
// each of arity values.
func hardCases(t *testing.T, dir, name string, arity int) [][]float64 {
	t.Helper()
	cases := readWC(t, filepath.Join("testdata", name+".wc"), arity)
	if *full {
		path := filepath.Join("..", "..", "third_party", "core-math-src", "src", dir, name, name+".wc")
		if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("-coremath.full needs %s (run tools/fetch-core-math.sh)", path)
		}
		cases = append(cases, readWC(t, path, arity)...)
	}
	return cases
}

// readWC reads a file of CORE-MATH's hard cases: an entry a line, its values
// separated by commas or spaces, and comments after '#'.
func readWC(t *testing.T, path string, arity int) [][]float64 {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var cases [][]float64
	sc := bufio.NewScanner(f)
	for line := 1; sc.Scan(); line++ {
		s, _, _ := strings.Cut(sc.Text(), "#")
		fields := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
		if len(fields) == 0 {
			continue
		}
		if len(fields) != arity {
			t.Fatalf("%s:%d: %d values, want %d", path, line, len(fields), arity)
		}
		c := make([]float64, arity)
		for i, field := range fields {
			if c[i], err = parseWCValue(field); err != nil {
				t.Fatalf("%s:%d: %v", path, line, err)
			}
		}
		cases = append(cases, c)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return cases
}

// parseWCValue parses a value of a file of hard cases: a number as
// strconv.ParseFloat reads it, a hexadecimal one without its exponent, as C
// reads 0x0, or a NaN, [+-]snan or [+-]nan.
func parseWCValue(s string) (float64, error) {
	var bits uint64
	switch u := strings.ToLower(strings.TrimLeft(s, "+-")); {
	case u == "snan":
		bits = 0x7ff4000000000000
	case u == "nan":
		bits = 0x7ff8000000000000
	case strings.HasPrefix(u, "0x") && !strings.Contains(u, "p"):
		return strconv.ParseFloat(s+"p0", 64)
	default:
		return strconv.ParseFloat(s, 64)
	}
	if strings.HasPrefix(s, "-") {
		bits |= 1 << 63
	}
	return math.Float64frombits(bits), nil
}

// column returns the i-th value of each case.
func column(cases [][]float64, i int) []float64 {
	xs := make([]float64, len(cases))
	for j, c := range cases {
		xs[j] = c[i]
	}
	return xs
}

func sameFloat(a, b float64) bool {
	return math.Float64bits(a) == math.Float64bits(b) || math.IsNaN(a) && math.IsNaN(b)
}

// parallel calls f(i) for each i < n on all the CPUs.
func parallel(n int, f func(i int)) {
	var wg sync.WaitGroup
	workers := runtime.GOMAXPROCS(0)
	for w := 0; w < workers; w++ {
		wg.Go(func() {
			for i := w; i < n; i += workers {
				f(i)
			}
		})
	}
	wg.Wait()
}

// checkUnary compares got with want, the reference, on xs, and reports the
// first differences.
func checkUnary(t *testing.T, what string, got, want func(float64) float64, xs []float64) {
	t.Helper()
	check(t, what, len(xs), func(i int) string {
		x := xs[i]
		if g, w := got(x), want(x); !sameFloat(g, w) {
			return hex64(x) + ": " + hex64(g) + ", want " + hex64(w)
		}
		return ""
	})
}

// checkBinary is checkUnary for the functions of two arguments, on the pairs
// (xs[i], ys[i]).
func checkBinary(t *testing.T, what string, got, want func(float64, float64) float64, xs, ys []float64) {
	t.Helper()
	check(t, what, len(xs), func(i int) string {
		x, y := xs[i], ys[i]
		if g, w := got(x, y), want(x, y); !sameFloat(g, w) {
			return hex64(x) + ", " + hex64(y) + ": " + hex64(g) + ", want " + hex64(w)
		}
		return ""
	})
}

// checkUnary32 is checkUnary for float32.
func checkUnary32(t *testing.T, what string, got, want func(float32) float32, xs []float32) {
	t.Helper()
	check(t, what, len(xs), func(i int) string {
		x := xs[i]
		if g, w := got(x), want(x); !sameFloat32(g, w) {
			return hex32(x) + ": " + hex32(g) + ", want " + hex32(w)
		}
		return ""
	})
}

// check calls diff(i) for each i < n on all the CPUs, and reports the first of
// the differences it returns.
func check(t *testing.T, what string, n int, diff func(i int) string) {
	t.Helper()
	var mu sync.Mutex
	var bad []string
	nbad := 0
	parallel(n, func(i int) {
		if d := diff(i); d != "" {
			mu.Lock()
			nbad++
			if len(bad) < 20 {
				bad = append(bad, d)
			}
			mu.Unlock()
		}
	})
	if nbad > 0 {
		t.Errorf("%s: %d of %d values differ from the correctly rounded ones:\n%s", what, nbad, n, strings.Join(bad, "\n"))
	}
	t.Logf("%s: %d values compared", what, n)
}

func hex64(x float64) string { return strconv.FormatFloat(x, 'x', -1, 64) }
func hex32(x float32) string { return strconv.FormatFloat(float64(x), 'x', -1, 32) }

func sameFloat32(a, b float32) bool {
	return math.Float32bits(a) == math.Float32bits(b) || a != a && b != b
}

// flagsOf returns the flags that f(x) raises, of FPE_OVERFLOW, FPE_UNDERFLOW,
// FPE_INVALID and FPE_DIVIDEBYZERO.
func flagsOf(f func(float64) float64, x float64) int {
	var b fpstatus.Barrier
	fpstatus.ClearFloatstatusBarrier(&b)
	fenvSink = f(x)
	return fpstatus.GetFloatstatusBarrier(&b)
}

// flagsOf2 is flagsOf for the functions of two arguments.
func flagsOf2(f func(float64, float64) float64, x, y float64) int {
	var b fpstatus.Barrier
	fpstatus.ClearFloatstatusBarrier(&b)
	fenvSink = f(x, y)
	return fpstatus.GetFloatstatusBarrier(&b)
}

var fenvSink32 float32

// flagsOf32 is flagsOf for float32.
func flagsOf32(f func(float32) float32, x float32) int {
	var b fpstatus.Barrier
	fpstatus.ClearFloatstatusBarrier(&b)
	fenvSink32 = f(x)
	return fpstatus.GetFloatstatusBarrier(&b)
}

// wantRangeFlags returns the flags of IEEE 754 for an inexact result whose
// exact value is v: overflow if v rounded to 53 bits, with an exponent range
// without bounds, is 2^1024 or more in magnitude, and underflow if it is
// below 2^-1022 (CORE-MATH's rule, "underflow after rounding").
func wantRangeFlags(v *big.Float) int {
	r := new(big.Float).SetPrec(53).Abs(v)
	switch {
	case r.Sign() == 0: // exact
		return 0
	case r.MantExp(nil) > 1024:
		return fpstatus.FPE_OVERFLOW
	case r.MantExp(nil) <= -1022:
		return fpstatus.FPE_UNDERFLOW
	}
	return 0
}

func flagNames(f int) string {
	var s []string
	for _, n := range []struct {
		bit  int
		name string
	}{{fpstatus.FPE_DIVIDEBYZERO, "divide-by-zero"}, {fpstatus.FPE_OVERFLOW, "overflow"},
		{fpstatus.FPE_UNDERFLOW, "underflow"}, {fpstatus.FPE_INVALID, "invalid"}} {
		if f&n.bit != 0 {
			s = append(s, n.name)
		}
	}
	if len(s) == 0 {
		return "none"
	}
	return strings.Join(s, ", ")
}
