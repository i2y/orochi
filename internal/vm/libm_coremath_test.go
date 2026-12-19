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
			a, b := f.libm(x), f.cm(x)
			if math.Float64bits(a) != math.Float64bits(b) && !(math.IsNaN(a) && math.IsNaN(b)) {
				if bad++; bad <= 10 {
					t.Errorf("%s(%x): libm.go %x, coremath %x, correctly rounded %x", f.name, x, a, b, f.ref(x))
				}
			}
		}
		if bad > 0 {
			t.Errorf("%s: %d of %d values differ", f.name, bad, len(xs))
		}
	}
}

// coremathHardCases returns the inputs of internal/coremath/testdata/<name>.wc,
// one value a line, with comments after '#'.
func coremathHardCases(t *testing.T, name string) []float64 {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "coremath", "testdata", name+".wc"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var xs []float64
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		s, _, _ := strings.Cut(sc.Text(), "#")
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		switch strings.TrimLeft(s, "+-") {
		case "snan", "nan":
			xs = append(xs, math.NaN())
			continue
		}
		x, err := strconv.ParseFloat(s, 64)
		if err != nil {
			t.Fatalf("%s.wc: %v", name, err)
		}
		xs = append(xs, x)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return xs
}
