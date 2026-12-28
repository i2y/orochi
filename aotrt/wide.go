package aotrt

import (
	"math/bits"

	"github.com/i2y/orochi/internal/vm"
)

// Wide is an int of two words: what a sum or a product of two int64s is before
// an operation brings it back into one, as in a * b % m.
type Wide struct {
	Hi int64
	Lo uint64
}

// WideInt is the int i.
func WideInt(i int64) Wide { return Wide{i >> 63, uint64(i)} }

// WideMul is a * b.
func WideMul(a, b int64) Wide {
	hi, lo := bits.Mul64(uint64(a), uint64(b))
	return Wide{int64(hi) - a>>63&b - b>>63&a, lo}
}

// Add is w + i. The sum is of fewer than 128 bits, as those of all methods
// are for what the compiler joins.
func (w Wide) Add(i int64) Wide {
	lo, carry := bits.Add64(w.Lo, uint64(i), 0)
	return Wide{w.Hi + i>>63 + int64(carry), lo}
}

// Sub is w - i.
func (w Wide) Sub(i int64) Wide {
	lo, borrow := bits.Sub64(w.Lo, uint64(i), 0)
	return Wide{w.Hi - i>>63 - int64(borrow), lo}
}

// Neg is -w.
func (w Wide) Neg() Wide {
	lo, borrow := bits.Sub64(0, w.Lo, 0)
	return Wide{-w.Hi - int64(borrow), lo}
}

// Lsh is w << n, for a w of 64 bits and an n from 0 to 63.
func (w Wide) Lsh(n int64) Wide {
	return Wide{w.Hi<<(uint64(n)&63) | int64(w.Lo>>1>>(63-uint64(n)&63)), w.Lo << (uint64(n) & 63)}
}

// Rsh is w >> n, for an n from 0 to 63.
func (w Wide) Rsh(n int64) Wide {
	return Wide{w.Hi >> (uint64(n) & 63), w.Lo>>(uint64(n)&63) | uint64(w.Hi)<<1<<(63-uint64(n)&63)}
}

// And is w & i.
func (w Wide) And(i int64) Wide { return Wide{w.Hi & (i >> 63), w.Lo & uint64(i)} }

// Or is w | i.
func (w Wide) Or(i int64) Wide { return Wide{w.Hi | i>>63, w.Lo | uint64(i)} }

// Xor is w ^ i.
func (w Wide) Xor(i int64) Wide { return Wide{w.Hi ^ i>>63, w.Lo ^ uint64(i)} }

// Int returns w as an int64, and whether it is one.
func (w Wide) Int() (int64, bool) { return int64(w.Lo), w.Hi == int64(w.Lo)>>63 }

// Mod is w % m, for an m that is not zero.
func (w Wide) Mod(m int64) int64 {
	d := uint64(m)
	if m < 0 {
		d = -d
	}
	neg := w.Hi < 0
	if neg {
		w = w.Neg()
	}
	_, r := bits.Div64(uint64(w.Hi)%d, w.Lo, d)
	if r != 0 && neg != (m < 0) {
		r = d - r
	}
	if m < 0 {
		r = -r
	}
	return int64(r)
}

// Uint is the int u.
func Uint(u uint64) Value {
	if i := int64(u); i >= 0 {
		return Int(i)
	}
	return vm.AOTUint(u)
}

// Word returns the int v, and whether it is one from 0 to 1<<64 - 1.
func Word(v Value) (uint64, bool) {
	if i, ok := AsInt(v); ok && i >= 0 {
		return uint64(i), true
	}
	return vm.AOTWord(v)
}

// LowWord returns v modulo 1<<64, and whether it is an int.
func LowWord(v Value) (uint64, bool) {
	if i, ok := AsInt(v); ok {
		return uint64(i), true
	}
	return vm.AOTLowWord(v)
}
