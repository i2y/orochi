package coremath

import (
	"math"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

func init() {
	// asinhf.c has 0x1p-126 twice in its code under CORE_MATH_SUPPORT_ERRNO (the
	// tests of the underflow that sets errno), which the Go leaves out (doc.go:
	// errno is not set).
	literalExceptions["asinhf.go"] = append(literalExceptions["asinhf.go"], "-0x1p-126", "-0x1p-126")
}

var asinhfEdges = append(append([]float32{}, hyperfStandardEdges...), hyperfNeighbors(
	0x3e815667, 0x39ddb3d7, // the thresholds of the polynomials
	0x3f800000, 0x7f800000, 0x7f7fffff,
)...)

func TestAsinhf(t *testing.T) {
	checkAll32(t, "Asinhf", Asinhf, Asinh, ref.Asinhf)
}

func TestAsinhfFlags(t *testing.T) {
	n := 20000
	if testing.Short() {
		n = 2000
	}
	tinyBefore := tinyBeforeRounding
	hyperfCheckFlags(t, "Asinhf", Asinhf, func(x float32) int {
		d := float64(x)
		switch {
		case x != x:
			return hyperfNaNFlags(x)
		case math.IsInf(d, 0) || x == 0:
			return 0
		}
		if math.Abs(d) == 0x1p-126 && tinyBefore {
			return fpstatus.FPE_UNDERFLOW // see tinyBeforeRounding
		}
		return wantRangeFlags32(ref.AsinhBig(d, 128))
	}, hyperfInputs(asinhfEdges, n, 27))
}

func BenchmarkAsinhf(b *testing.B) { hyperfBenchmark(b, Asinhf, math.Asinh, -8, 8) }
