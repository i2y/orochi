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

// logNeighbors returns each x with its predecessor and its successor.
func logNeighbors(xs ...float64) []float64 {
	var out []float64
	for _, x := range xs {
		out = append(out, x, math.Nextafter(x, math.Inf(-1)), math.Nextafter(x, math.Inf(1)))
	}
	return out
}

// logHardCases is hardCases for a function of one argument, whose file of hard
// cases (log.wc) may have a hexadecimal value without an exponent ("0x1"),
// which parseWCValue, and so readWC, rejects: it appends the exponent "p0" and
// leaves the shared helpers as they are.
func logHardCases(t *testing.T, name string) []float64 {
	t.Helper()
	paths := []string{filepath.Join("testdata", name+".wc")}
	if *full {
		path := filepath.Join("..", "..", "third_party", "core-math-src", "src", "binary64", name, name+".wc")
		if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("-coremath.full needs %s (run tools/fetch-core-math.sh)", path)
		}
		paths = append(paths, path)
	}
	var xs []float64
	for _, path := range paths {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		sc := bufio.NewScanner(f)
		for line := 1; sc.Scan(); line++ {
			s, _, _ := strings.Cut(sc.Text(), "#")
			s = strings.TrimSpace(s)
			if s == "" {
				continue
			}
			if strings.Contains(s, "0x") && !strings.ContainsAny(s, "pP") {
				s += "p0"
			}
			x, err := parseWCValue(s)
			if err != nil {
				t.Fatalf("%s:%d: %v", path, line, err)
			}
			xs = append(xs, x)
		}
		if err := sc.Err(); err != nil {
			t.Fatal(err)
		}
		f.Close()
	}
	return xs
}

// logEdges are the inputs at the edges of Log's paths and of the range of
// float64.
var logEdges = append([]float64{
	0, math.Copysign(0, -1), 1, -1, 2, 0.5, math.E, math.Inf(1), math.Inf(-1), math.NaN(),
	0x1p-1074, 0x1p-1073, 0x1.fffffffffffffp-1023, 0x1p-1022, 0x1.0000000000001p-1022, math.MaxFloat64,
	-0x1p-1074, -math.MaxFloat64,
	// the path of x close to 1, which cr_log_tiny computes: 1-1/512 <= x < 1+1/512
	0x1.ffp-1, 0x1.008p+0,
	// the path where x > sqrt(2) is divided by 2
	0x1.6a09e667f3bcdp+0, 0x1.6a09e667f3bccp+0,
	// the hardest to round, of CORE-MATH's comments
	0x1.71f7c59ede8ep+125, 0x1.006b89404c919p+0, 0x1.62a88613629b6p+678,
}, logNeighbors(0x1.ffp-1, 0x1.008p+0, 0x1p-1022, 1, 2, 0x1.6a09e667f3bcdp+0, 0x1.6a09e667f3bcdp-1)...)

func TestLog(t *testing.T) {
	n := 20000
	if testing.Short() {
		n = 2000
	}
	r := rand.New(rand.NewPCG(11, 12))
	xs := append([]float64{}, logEdges...)
	for range n {
		xs = append(xs,
			math.Exp(-745+1455*r.Float64()),                     // the whole range
			1+0x1p-9*(2*r.Float64()-1),                          // the path of x close to 1
			1+math.Ldexp(2*r.Float64()-1, -r.IntN(53)),          // near 1
			0.5+1.5*r.Float64(),                                 // [0.5, 2)
			math.Abs(math.Float64frombits(r.Uint64())),          // any float64
			math.Float64frombits(r.Uint64N(0x0010000000000000)), // subnormal
			math.Ldexp(1+r.Float64(), r.IntN(2046)-1022),        // any exponent
		)
	}
	checkUnary(t, "Log", Log, ref.Log, xs)
	checkUnary(t, "Log on the hard cases", Log, ref.Log, logHardCases(t, "log"))
}

func TestLogFlags(t *testing.T) {
	if !fpstatus.Supported {
		t.Skip("no floating-point flags to read on this platform")
	}
	r := rand.New(rand.NewPCG(13, 14))
	xs := append([]float64{}, logEdges...)
	for range 2000 {
		xs = append(xs, math.Exp(-745+1455*r.Float64()), -math.Exp(-745+1455*r.Float64()),
			math.Float64frombits(r.Uint64()), 1+0x1p-9*(2*r.Float64()-1))
	}
	for _, x := range xs {
		want := 0
		switch {
		case math.IsNaN(x):
			// a quiet NaN raises nothing
		case x < 0:
			want = fpstatus.FPE_INVALID // also -Inf
		case x == 0:
			want = fpstatus.FPE_DIVIDEBYZERO
		}
		// For x > 0 the result is finite and normal or exact (log(1) = 0), so it
		// raises nothing.
		if got := flagsOf(Log, x); got != want {
			t.Errorf("Log(%x) raised %s, want %s", x, flagNames(got), flagNames(want))
		}
	}
	// A signaling NaN raises invalid, and gives a quiet NaN.
	snan := math.Float64frombits(0x7ff0000000000001)
	if got := flagsOf(Log, snan); got != fpstatus.FPE_INVALID {
		t.Errorf("Log(sNaN) raised %s, want invalid", flagNames(got))
	}
}

func BenchmarkLog(b *testing.B) {
	r := rand.New(rand.NewPCG(15, 16))
	xs := make([]float64, 4096)
	for i := range xs {
		xs[i] = math.Exp(-20 + 40*r.Float64())
	}
	for _, f := range []struct {
		name string
		f    func(float64) float64
	}{{"coremath", Log}, {"math", math.Log}} {
		b.Run(f.name, func(b *testing.B) {
			s := 0.0
			for i := 0; b.Loop(); i++ {
				s += f.f(xs[i&4095])
			}
			fenvSink = s
		})
	}
}
