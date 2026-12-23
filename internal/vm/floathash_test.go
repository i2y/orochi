package vm

import (
	"math"
	"math/rand/v2"
	"testing"
)

// hashDoubleC is _Py_HashDouble of a finite v as C computes it, 28 bits of the
// fraction at a time.
func hashDoubleC(v float64) Py_hash_t {
	m, e := math.Frexp(v)
	sign := uint64(1)
	if m < 0 {
		sign = ^uint64(0) // -1
		m = -m
	}
	var x uint64
	for m != 0 {
		x = ((x << 28) & _PyHASH_MODULUS) | x>>(_PyHASH_BITS-28)
		m *= 268435456.0 // 2**28
		e -= 28
		y := uint64(m)
		m -= float64(y)
		x += y
		if x >= _PyHASH_MODULUS {
			x -= _PyHASH_MODULUS
		}
	}
	if e >= 0 {
		e = e % _PyHASH_BITS
	} else {
		e = _PyHASH_BITS - 1 - ((-1 - e) % _PyHASH_BITS)
	}
	x = ((x << e) & _PyHASH_MODULUS) | x>>(_PyHASH_BITS-e)
	x = x * sign
	if x == ^uint64(0) {
		x = ^uint64(0) - 1 // -2
	}
	return Py_hash_t(x)
}

// TestHashDouble compares _Py_HashDouble with C's way for every exponent with
// the mantissas at the ends and for random numbers.
func TestHashDouble(t *testing.T) {
	check := func(bits uint64) {
		t.Helper()
		v := math.Float64frombits(bits)
		if math.IsInf(v, 0) || math.IsNaN(v) {
			return
		}
		if got, want := _Py_HashDouble(MakeFloat(v), v), hashDoubleC(v); got != want {
			t.Fatalf("hash of %g (%#x): %d, want %d", v, bits, got, want)
		}
	}
	for e := uint64(0); e < 1<<12; e++ {
		for _, m := range []uint64{0, 1, 2, 3, 1 << 51, 1<<52 - 2, 1<<52 - 1} {
			check(e<<52 | m)
		}
	}
	r := rand.New(rand.NewPCG(1, 2))
	for range 1000000 {
		check(r.Uint64())
		check(math.Float64bits(float64(r.Int64() >> r.IntN(63))))
	}
}
