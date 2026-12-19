package coremath

import (
	"math"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

var coshfEdges = append(append([]float32{}, hyperfStandardEdges...), hyperfNeighbors(
	0x3f800000>>1<<1, 0x42b2d4fc, // 1, the overflow threshold of the result
	0x3e000000, 0x3a000000, 0x33800000, // 0.125, 2^-11, 2^-24
	0x42b2d4fc>>1, 0x435c0000,
)...)

func TestCoshf(t *testing.T) {
	checkAll32(t, "Coshf", Coshf, Cosh, ref.Coshf)
}

func TestCoshfFlags(t *testing.T) {
	n := 20000
	if testing.Short() {
		n = 2000
	}
	hyperfCheckFlags(t, "Coshf", Coshf, func(x float32) int {
		d := float64(x)
		switch {
		case x != x:
			return hyperfNaNFlags(x)
		case math.IsInf(d, 0):
			return 0
		case x == 0:
			return 0
		case math.Abs(d) > 100:
			return fpstatus.FPE_OVERFLOW
		}
		return wantRangeFlags32(ref.CoshBig(d, 128))
	}, hyperfInputs(coshfEdges, n, 23))
}

func BenchmarkCoshf(b *testing.B) { hyperfBenchmark(b, Coshf, math.Cosh, -8, 8) }
