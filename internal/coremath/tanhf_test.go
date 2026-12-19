package coremath

import (
	"math"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

func init() {
	// tanhf.c has 0x1p-126 twice in its code under CORE_MATH_SUPPORT_ERRNO (the
	// tests of the underflow that sets errno), which the Go leaves out (doc.go:
	// errno is not set).
	literalExceptions["tanhf.go"] = append(literalExceptions["tanhf.go"], "-0x1p-126", "-0x1p-126")
}

var tanhfEdges = append(append([]float32{}, hyperfStandardEdges...), hyperfNeighbors(
	0x41102cb3,                         // the threshold of 1 - 2^-25
	0x39000000, 0x32800000, 0x31000000, // 2^-13, 2^-26 and the exponents around
	0x3a000000, 0x3f800000, 0x41b00000, // 2^-11, 1, 22
)...)

func TestTanhf(t *testing.T) {
	checkAll32(t, "Tanhf", Tanhf, Tanh, ref.Tanhf)
}

func TestTanhfFlags(t *testing.T) {
	n := 20000
	if testing.Short() {
		n = 2000
	}
	tinyBefore := tinyBeforeRounding
	hyperfCheckFlags(t, "Tanhf", Tanhf, func(x float32) int {
		d := float64(x)
		switch {
		case x != x:
			return hyperfNaNFlags(x)
		case math.IsInf(d, 0) || x == 0:
			return 0
		case math.Abs(d) >= 22:
			return 0 // inexact only
		}
		if math.Abs(d) == 0x1p-126 && tinyBefore {
			return fpstatus.FPE_UNDERFLOW // see tinyBeforeRounding
		}
		return wantRangeFlags32(ref.TanhBig(d, 128))
	}, hyperfInputs(tanhfEdges, n, 25))
}

func BenchmarkTanhf(b *testing.B) { hyperfBenchmark(b, Tanhf, math.Tanh, -4, 4) }
