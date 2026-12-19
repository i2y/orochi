package coremath

import (
	"math"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

func init() {
	// atanhf.c has 0x1p-126 in its code under CORE_MATH_SUPPORT_ERRNO (the test of
	// the underflow that sets errno), which the Go leaves out (doc.go: errno is
	// not set).
	literalExceptions["atanhf.go"] = append(literalExceptions["atanhf.go"], "-0x1p-126")
}

var atanhfEdges = append(append([]float32{}, hyperfStandardEdges...), hyperfNeighbors(
	0x3d180000, 0x3f800000, 0x39b89ba2, // the thresholds of the paths, and 1
	0x3f7fffff, 0x3f000000, 0x3e800000,
)...)

func TestAtanhf(t *testing.T) {
	checkAll32(t, "Atanhf", Atanhf, Atanh, ref.Atanhf)
}

func TestAtanhfFlags(t *testing.T) {
	n := 20000
	if testing.Short() {
		n = 2000
	}
	hyperfCheckFlags(t, "Atanhf", Atanhf, func(x float32) int {
		d := float64(x)
		switch {
		case x != x:
			return hyperfNaNFlags(x)
		case x == 0:
			return 0
		case math.Abs(d) == 1:
			return fpstatus.FPE_DIVIDEBYZERO
		case math.Abs(d) > 1:
			return fpstatus.FPE_INVALID // also +-Inf
		}
		return wantRangeFlags32(ref.AtanhBig(d, 128))
	}, hyperfInputs(atanhfEdges, n, 31))
}

func BenchmarkAtanhf(b *testing.B) { hyperfBenchmark(b, Atanhf, math.Atanh, -1, 1) }
