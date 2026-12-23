package aotrt

import "github.com/i2y/orochi/internal/vm"

// Builtins over the items of an iterable, and some of numbers. ok is false,
// with nothing done, where the builtin would run Python code or raise.

// SumRange is sum(range(lo, hi, step), start), an int64.
func SumRange(lo, hi, step, start int64) (r int64, ok bool) {
	return vm.AOTSumRange(lo, hi, step, start)
}

// MinOf is min(v, default=other), without a default when other is the zero
// Value.
func MinOf(ts *Thread, v, other Value) (r Value, ok bool) { return vm.AOTMinOf(ts, v, other) }

// MaxOf is max(v, default=other).
func MaxOf(ts *Thread, v, other Value) (r Value, ok bool) { return vm.AOTMaxOf(ts, v, other) }

// AnyOf is any(v).
func AnyOf(ts *Thread, v Value) (r, ok bool) { return vm.AOTAnyOf(ts, v) }

// AllOf is all(v).
func AllOf(ts *Thread, v Value) (r, ok bool) { return vm.AOTAllOf(ts, v) }

// Divmod is divmod(a, b), a tuple.
func Divmod(ts *Thread, a, b Value) (r Value, ok bool) { return vm.AOTDivmod(ts, a, b) }

// Round is round(x), an int64.
func Round(x float64) (r int64, ok bool) { return vm.AOTRound(x) }

// RoundDigits is round(x, n).
func RoundDigits(ts *Thread, x float64, n int64) (r float64, ok bool) {
	return vm.AOTRoundDigits(ts, x, n)
}

// PowMod is pow(a, b, m), for b >= 0 and m > 0.
func PowMod(a, b, m int64) (r int64, ok bool) { return vm.AOTPowMod(a, b, m) }

// IsInstance is isinstance(v, t) of the builtin type t.
func IsInstance(ts *Thread, v Value, t Builtin) (r, ok bool) { return vm.AOTIsInstance(ts, v, t) }

// IsInstanceOf is isinstance(v, cls) of any object cls, and ID is id(v). ok is
// false, with nothing done, where Python code may run or an exception is raised.
func IsInstanceOf(ts *Thread, v, cls Value) (r, ok bool) { return vm.AOTIsInstanceOf(ts, v, cls) }
func ID(ts *Thread, v Value) (r Value, ok bool)          { return vm.AOTID(ts, v) }
