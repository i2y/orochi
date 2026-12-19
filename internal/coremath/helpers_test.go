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

// hardCases32 is hardCases for the float32 function name, as "powf", whose
// hard cases CORE-MATH keeps in src/binary32/<name without its f>/<name>.wc:
// those of testdata/<name>.wc, and with -coremath.full those of CORE-MATH's
// file too. Each value is rounded to a float32, as the C's strtof reads it:
// the files have values with more bits than a float32 has, such as the
// subnormal 0x1.fffffep-127, which rounds to 2^-126. The float64 of a value
// of the files is exact (none has more than 53 bits), so that its rounding to
// float32 is the only one.
func hardCases32(t *testing.T, name string, arity int) [][]float32 {
	t.Helper()
	cases := readWC(t, filepath.Join("testdata", name+".wc"), arity)
	if *full {
		path := filepath.Join("..", "..", "third_party", "core-math-src", "src", "binary32", strings.TrimSuffix(name, "f"), name+".wc")
		if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("-coremath.full needs %s (run tools/fetch-core-math.sh)", path)
		}
		cases = append(cases, readWC(t, path, arity)...)
	}
	cases32 := make([][]float32, len(cases))
	for i, c := range cases {
		cases32[i] = make([]float32, arity)
		for j, v := range c {
			cases32[i][j] = float32(v)
		}
	}
	return cases32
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
	case strings.HasSuffix(u, "f") && (strings.Contains(u, "p") || !strings.HasPrefix(u, "0x") && u[0] >= '0' && u[0] <= '9'):
		// A C float constant, as 0x1.03ac88p+24f of binary32/pow/powf.wc.
		return strconv.ParseFloat(s[:len(s)-1], 64)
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

// checkAll32 compares got, a function of float32, with its correctly rounded
// values on the float32s: all 2^32 of them with -coremath.full, and otherwise
// 2^20 evenly spaced ones and the edges. The value of most inputs comes from
// oracle, a float64 function whose error is far below 2^16 float64 ulps, best
// coremath's own function of float64, which rounds correctly (Go's math.Acos,
// for one, errs by about 2^22 ulps near 1): y = oracle(x) rounds to the same
// float32 as the exact value when y is more than 2^16 ulps away from the
// midpoints between that float32 and its neighbours, the overflow threshold
// 2^128 - 2^103 being one. A NaN or an infinity from oracle is the result. The
// other inputs are given to ref, the correctly rounded reference (slow). An
// oracle that errs more makes the check fail, not pass.
func checkAll32(t *testing.T, what string, got func(float32) float32, oracle func(float64) float64, ref func(float32) float32) {
	t.Helper()
	step := uint64(1) << 12
	if *full {
		step = 1
	}
	n := (uint64(1)<<32 + step - 1) / step
	edges := []float32{0, float32(math.Copysign(0, -1)), float32(math.Inf(1)), float32(math.Inf(-1)),
		math.Float32frombits(0x7fc00000), math.Float32frombits(0x7fa00000), math.MaxFloat32, -math.MaxFloat32,
		math.SmallestNonzeroFloat32, -math.SmallestNonzeroFloat32, 0x1p-126, -0x1p-126, 1, -1}
	inputs := n + uint64(len(edges))
	want := func(x float32) (float32, bool) {
		y := oracle(float64(x))
		if math.IsNaN(y) || math.IsInf(y, 0) {
			return float32(y), false
		}
		r := float32(y)
		guard := 0x1p16 * (math.Nextafter(math.Abs(y), math.Inf(1)) - math.Abs(y))
		// The midpoints between r and its neighbours. The rounding to float32
		// overflows from 2^128 - 2^103, the midpoint between MaxFloat32 and
		// 2^128, which the conversion of y rounds as the other midpoints.
		var mids [2]float64
		if math.IsInf(float64(r), 0) {
			mids = [2]float64{math.Copysign(0x1p128-0x1p103, y), math.Copysign(0x1p128-0x1p103, y)}
		} else {
			for i, sign := range []int{-1, 1} {
				nb := float64(math.Nextafter32(r, float32(math.Inf(sign))))
				if math.IsInf(nb, 0) {
					nb = math.Copysign(0x1p128, nb)
				}
				mids[i] = (float64(r) + nb) / 2
			}
		}
		for _, mid := range mids {
			if math.Abs(y-mid) <= guard {
				return ref(x), true
			}
		}
		return r, false
	}
	workers := uint64(runtime.GOMAXPROCS(0))
	var mu sync.Mutex
	var bad []string
	var nbad, refCalls uint64
	var wg sync.WaitGroup
	for w := range workers {
		wg.Go(func() {
			var localBad []string
			var localN, localRef uint64
			for i := w; i < inputs; i += workers {
				var x float32
				if i < n {
					x = math.Float32frombits(uint32(i * step))
				} else {
					x = edges[i-n]
				}
				g := got(x)
				wv, usedRef := want(x)
				if usedRef {
					localRef++
				}
				if !sameFloat32(g, wv) {
					localN++
					if len(localBad) < 20 {
						localBad = append(localBad, hex32(x)+": "+hex32(g)+", want "+hex32(wv))
					}
				}
			}
			mu.Lock()
			nbad += localN
			refCalls += localRef
			bad = append(bad, localBad...)
			mu.Unlock()
		})
	}
	wg.Wait()
	if nbad > 0 {
		t.Errorf("%s: %d of %d values differ from the correctly rounded ones:\n%s", what, nbad, inputs, strings.Join(bad[:min(len(bad), 20)], "\n"))
	}
	t.Logf("%s: %d values compared, %d of them with the reference", what, inputs, refCalls)
}

// checkBinary32 is checkBinary for float32.
func checkBinary32(t *testing.T, what string, got, want func(float32, float32) float32, xs, ys []float32) {
	t.Helper()
	check(t, what, len(xs), func(i int) string {
		x, y := xs[i], ys[i]
		if g, w := got(x, y), want(x, y); !sameFloat32(g, w) {
			return hex32(x) + ", " + hex32(y) + ": " + hex32(g) + ", want " + hex32(w)
		}
		return ""
	})
}

// flagsOf2_32 is flagsOf2 for float32.
func flagsOf2_32(f func(float32, float32) float32, x, y float32) int {
	var b fpstatus.Barrier
	fpstatus.ClearFloatstatusBarrier(&b)
	fenvSink32 = f(x, y)
	return fpstatus.GetFloatstatusBarrier(&b)
}

// wantRangeFlags32 is wantRangeFlags for float32: overflow if v rounded to 24
// bits, with an exponent range without bounds, is 2^128 or more in magnitude,
// and underflow if it is below 2^-126 (CORE-MATH's rule, "underflow after
// rounding"). For inexact results only: whether a result is exact is for the
// caller to know, as a reference's value of finite precision cannot tell (that
// of asinf(2^-149) at 64 bits is 2^-149).
func wantRangeFlags32(v *big.Float) int {
	r := new(big.Float).SetPrec(24).SetMode(big.ToNearestEven).Set(v)
	switch {
	case r.Sign() == 0:
		return 0
	case r.MantExp(nil) > 128:
		return fpstatus.FPE_OVERFLOW
	case r.MantExp(nil) <= -126:
		return fpstatus.FPE_UNDERFLOW
	}
	return 0
}

// tinyBeforeRounding is whether the hardware detects tininess before rounding
// (arm64) rather than after (amd64), which IEEE 754 leaves to the
// implementation: whether converting to float32 the float64 (1 - 2^-30) 2^-126,
// which rounds to 2^-126, raises underflow.
var tinyBeforeRounding = flagsOf32(func(x float32) float32 {
	return float32(float64(x) * volatile64(1-0x1p-30))
}, 0x1p-126)&fpstatus.FPE_UNDERFLOW != 0

// tinyBeforeRounding64 is tinyBeforeRounding for float64: whether the product
// (1 + 2^-52) (1 - 2^-52) 2^-1022 = (1 - 2^-104) 2^-1022, which rounds to
// 2^-1022, raises underflow.
var tinyBeforeRounding64 = flagsOf(func(x float64) float64 {
	return float64(volatile64(x) * 0x1.ffffffffffffep-1023)
}, 0x1.0000000000001p0)&fpstatus.FPE_UNDERFLOW != 0

// TestTininessProbes checks that the operations of tinyBeforeRounding and
// tinyBeforeRounding64 tell where the hardware detects tininess: the exact
// value of each is below the smallest normal number, and rounds to it even
// with an unbounded exponent, so that it is tiny before rounding and not tiny
// after. A value that its precision represents below the smallest normal
// number, such as 2^-1022 (1 - 2^-53), is tiny after rounding too, and raises
// underflow on both kinds of hardware.
func TestTininessProbes(t *testing.T) {
	for _, c := range []struct {
		name     string
		x, y     float64
		prec     uint
		smallest float64
	}{
		{"tinyBeforeRounding", 0x1p-126, 1 - 0x1p-30, 24, 0x1p-126},
		{"tinyBeforeRounding64", 0x1.0000000000001p0, 0x1.ffffffffffffep-1023, 53, 0x1p-1022},
	} {
		exact := new(big.Float).SetPrec(128).Mul(big.NewFloat(c.x), big.NewFloat(c.y))
		rounded := new(big.Float).SetPrec(c.prec).SetMode(big.ToNearestEven).Set(exact)
		if exact.Cmp(big.NewFloat(c.smallest)) >= 0 || rounded.Cmp(big.NewFloat(c.smallest)) != 0 {
			t.Errorf("%s: %x * %x = %s rounds to %s: not tiny before rounding and not after", c.name, c.x, c.y,
				exact.Text('p', 0), rounded.Text('p', 0))
		}
	}
}

// wantRangeFlags32Conv is wantRangeFlags32(v) for an inexact result whose last rounding
// is that of a float64 approximation of v to float32, by a conversion (the C's
// return of a double as a float) or by Fmaf. Where the hardware detects
// tininess before rounding, that rounding raises underflow when the float64 is
// below 2^-126, even if it rounds to 2^-126: for v in [2^-126 (1 - 2^-25),
// 2^-126), which wantRangeFlags32 (CORE-MATH's rule, after rounding) counts as
// not tiny. The float64 is taken as v rounded to 53 bits: the C's is within a
// few float64 ulps of v, which decides only for v within some 2^-52 of 2^-126.
func wantRangeFlags32Conv(v *big.Float) int {
	if d, _ := v.Float64(); tinyBeforeRounding && math.Abs(d) < 0x1p-126 && d != 0 {
		return fpstatus.FPE_UNDERFLOW
	}
	return wantRangeFlags32(v)
}
