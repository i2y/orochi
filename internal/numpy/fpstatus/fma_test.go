// The flags of math.FMA against the C fma() that clang's fused products stand for (NumPy 2.5.5).

package fpstatus

import (
	"math"
	"runtime"
	"testing"

	"golang.org/x/sys/cpu"
)

// internal/numpy/DESIGN.md puts math.FMA where clang fuses a product and a sum, and
// float64(x*y) where it does not. These tests check that the flags are the ones that
// C's fma() (macOS's libm, measured with a C program built by clang on arm64) and the
// separate operations raise.

//go:noinline
func fma(x, y, z float64) float64 { return math.FMA(x, y, z) }

//go:noinline
func unfused(x, y, z float64) float64 { return float64(x*y) + z }

func flagsOf(f func()) int {
	var b Barrier
	ClearFloatstatusBarrier(&b)
	f()
	return GetFloatstatusBarrier(&b)
}

func TestFMAFlags(t *testing.T) {
	skipUnsupported(t)
	if runtime.GOARCH == "amd64" && !cpu.X86.HasFMA {
		t.Skip("this CPU has no FMA instruction: math.FMA computes in software, which raises no flags")
	}
	inf, nan := math.Inf(1), math.NaN()
	// IEEE 754 leaves it to the implementation whether 0 * inf + a quiet NaN raises
	// invalid: ARM's fused multiply-add raises it, x86's does not.
	invalidWithNaN := FPE_INVALID
	if runtime.GOARCH == "amd64" {
		invalidWithNaN = 0
	}
	cases := []struct {
		x, y, z float64
		want    int // the flags of the CPU's fused multiply-add (on arm64, those of macOS's fma())
	}{
		{math.MaxFloat64, 2, -math.MaxFloat64, 0}, // the product is not rounded: no overflow
		{math.MaxFloat64, 2, 1, FPE_OVERFLOW},
		{math.MaxFloat64, 2, inf, 0},
		{math.MaxFloat64, 2, nan, 0},
		{math.MaxFloat64, math.MaxFloat64, 0, FPE_OVERFLOW},
		{5e-324, 5e-324, 0, FPE_UNDERFLOW},
		{inf, 0, 1, FPE_INVALID},
		{0, inf, nan, invalidWithNaN},
		{nan, 1, 1, 0},
		{1, 2, 3, 0},
	}
	for _, c := range cases {
		x, y, z := c.x, c.y, c.z
		if got := flagsOf(func() { sink = fma(x, y, z) }); got != c.want {
			t.Errorf("FMA(%g, %g, %g): flags %d, want %d", x, y, z, got, c.want)
		}
	}
	// A product that feeds a sum, wrapped in float64() and so not fused: the product
	// overflows by itself, and the sum is then inf - max.
	if got := flagsOf(func() { sink = unfused(math.MaxFloat64, 2, -math.MaxFloat64) }); got != FPE_OVERFLOW {
		t.Errorf("unfused: flags %d, want overflow", got)
	}
}

var sink float64
