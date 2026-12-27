package aotrt

import (
	"math"

	"github.com/i2y/orochi/internal/vm"
)

// A generator expression that a builtin consumes at once, as in
//
//	sum(x * x for x in xs)
//
// is code in place of the call of its function. Where that code stops, the
// interpreter does all of it again, from the call on: it has done nothing that
// other code can see.

// Genexp returns the function of the code object code of a generator expression,
// made in a call of fn, with the given cells, for the interpreter: compiled code
// makes it where it stops.
func Genexp(ts *Thread, fn *Function, code Value, cells ...*Cell) Value {
	return vm.AOTGenexp(ts, fn, code, cells...)
}

// Drop forgets the records of a frameless function that stopped, where the
// interpreter goes on at a place before its call.
func Drop(ts *Thread) { vm.AOTDrop(ts) }

// Fold is a generator expression in place: the code counts how often it stops in
// it, and leaves it to the interpreter where that is too often.
type Fold = vm.AOTFold

// RegisterFold registers a Fold, before any code runs.
func RegisterFold(f *Fold) { vm.AOTRegisterFold(f) }

// FoldWatched reports whether FoldEnter is to be asked before the code goes into
// f.
func FoldWatched(f *Fold) bool { return vm.AOTFoldWatched(f) }

// FoldEnter reports whether the code may go into f.
func FoldEnter(ts *Thread, f *Fold) bool { return vm.AOTFoldEnter(ts, f) }

// FoldStopped counts a stop in f.
func FoldStopped(ts *Thread, f *Fold) { vm.AOTFoldStopped(ts, f) }

// Urgent reports whether there is pending work that Python code can tell from
// none. The loops of a generator expression go on for a while when there is
// other work (Breaker).
func Urgent(ts *Thread) bool { return vm.AOTUrgent(ts) }

// Abs is the absolute value of x.
func Abs(x float64) float64 { return math.Abs(x) }

// FloatSum is the result of a sum of floats: hi is the rounded sum, and lo what
// the roundings have lost.
func FloatSum(hi, lo float64) float64 { return vm.AOTFloatSum(hi, lo) }

// NewIterOfAny is IterOfAny for an object that is no iterator: ok is false for
// one, whose items are gone when the interpreter begins again.
func NewIterOfAny(ts *Thread, v Value) (Value, bool) { return vm.AOTNewIterOfAny(ts, v) }

// SortedItems is sorted(it) of a generator whose items the list v has, which the
// code has made for them. ok is false where a comparison could run Python code.
func SortedItems(ts *Thread, v Value) (sorted Value, ok bool) { return vm.AOTSortedItems(ts, v) }

// CodeConst returns item i of the constants of the code object code.
func CodeConst(code Value, i int) Value { return vm.AOTCodeConst(code, i) }

// EmptySet returns a new set.
func EmptySet(ts *Thread) Value { return vm.AOTEmptySet(ts) }
