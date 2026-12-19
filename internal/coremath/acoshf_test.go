package coremath

import (
	"math"
	"testing"

	"github.com/i2y/orochi/internal/coremath/ref"
	"github.com/i2y/orochi/internal/numpy/fpstatus"
)

func init() {
	// acoshf.c has no 0x7fc00001 (the payload of __builtin_nanf("<1")), which the
	// Go writes as the bits of that NaN.
	literalExceptions["acoshf.go"] = append(literalExceptions["acoshf.go"], "+0x7fc00001")
}

var acoshfEdges = append(append([]float32{}, hyperfStandardEdges...), hyperfNeighbors(
	0x3f800000, 0x3f99db23, 0x7f800000, 0x7f7fffff,
)...)

func TestAcoshf(t *testing.T) {
	checkAll32(t, "Acoshf", Acoshf, Acosh, ref.Acoshf)
}

func TestAcoshfFlags(t *testing.T) {
	n := 20000
	if testing.Short() {
		n = 2000
	}
	hyperfCheckFlags(t, "Acoshf", Acoshf, func(x float32) int {
		d := float64(x)
		switch {
		case x != x:
			return hyperfNaNFlags(x)
		case x < 1:
			return fpstatus.FPE_INVALID // also -Inf
		case x == 1 || math.IsInf(d, 1):
			return 0
		}
		return wantRangeFlags32(ref.AcoshBig(d, 128))
	}, hyperfInputs(acoshfEdges, n, 29))
}

func BenchmarkAcoshf(b *testing.B) { hyperfBenchmark(b, Acoshf, math.Acosh, 1, 9) }
