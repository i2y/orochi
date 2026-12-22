package vm

import (
	"math"
	"math/rand/v2"
	"testing"
)

// TestAOTFastMath1 compares the math functions of one float for frameless code
// with those of the math module: the bits of the results, and that ok is false
// where the module raises.
func TestAOTFastMath1(t *testing.T) {
	ts := newInitializedThreadState(t)
	xs := []float64{
		0, 0.5, 1, 1.5, math.Pi, 1e-9, 1e-310, 5e-324, 20, 171.7, 708, 709.78, 709.79, 710, 745, 746, 1024, 1e16, 1e308,
		math.MaxFloat64, math.Inf(1), math.NaN(), math.Float64frombits(0x7ff8000000000123), math.Float64frombits(0x7ff0000000000001),
	}
	rng := rand.New(rand.NewPCG(1, 2))
	for range 3000 {
		xs = append(xs, math.Float64frombits(rng.Uint64()), rng.NormFloat64()*10)
	}
	for m := AOTMath(1); m < aotNumMath; m++ {
		e := &aotMathTable[m]
		if e.how != aotMath1 && e.how != aotMath1a && e.how != aotMathLog1 {
			continue
		}
		for i := range 2 * len(xs) {
			x := xs[i/2]
			if i%2 == 1 {
				x = math.Copysign(x, -1)
			}
			var want Value
			if e.o != nil {
				want = e.o(ts, NULL, MakeFloat(x))
			} else {
				want = e.fast(ts, NULL, []Value{MakeFloat(x)})
			}
			got, ok := AOTFastMath1(ts, m, x)
			if want.IsNULL() {
				PyErr_Clear(ts)
				if ok {
					t.Errorf("function %d of %v = %v, where math raises", m, x, got)
				}
			} else if w := PyFloat_AS_DOUBLE(want); !ok || math.Float64bits(got) != math.Float64bits(w) {
				t.Errorf("function %d of %v (%#x) = %v, %v, want %v", m, x, math.Float64bits(x), got, ok, w)
			}
		}
	}
}
