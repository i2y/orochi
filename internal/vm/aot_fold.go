package vm

import (
	"math"
	"sync/atomic"
	"time"
)

// The runtime of the generator expressions that compiled code runs in place of
// their calls; see aotrt/fold.go.
//
// orochi: none of this is CPython's.

// AOTGenexp returns the function of the code object code of a generator
// expression, made in a call of fn, with the given cells. It is that of a
// MAKE_FUNCTION, but for a dict of the globals that could run Python code for
// the lookup of __name__: its __module__ is that of fn then. Only the call of
// the function follows, and Python code cannot see it.
func AOTGenexp(ts *ThreadState, fn *PyFunctionObject, code Value, cells ...*AOTCell) Value {
	co := asCode(code)
	f := &PyFunctionObject{
		Object:       Object{ObType: &PyFunction_Type},
		funcGlobals:  fn.funcGlobals,
		funcBuiltins: fn.funcBuiltins,
		funcName:     co.coName,
		funcQualname: co.coQualname,
		funcCode:     co,
		funcDoc:      valueRef{Py_None.O},
		funcModule:   fn.funcModule,
	}
	if len(cells) > 0 {
		closure := PyTuple_New(len(cells))
		for i, c := range cells {
			closure.ObItem[i] = valueOf(c)
		}
		f.funcClosure = closure
	}
	return valueOf(f)
}

// AOTDrop empties the deopt buffer of ts: the interpreter starts at a place
// before the calls of its records.
func AOTDrop(ts *ThreadState) {
	if ts.aotRec != nil {
		ts.aotRec.clear()
	}
}

// AOTFold is a generator expression that compiled code has in place of its
// calls.
//
// Where the code stops in it, the interpreter does all of it again: what the
// code has done of it was for nothing. That is little beside what the
// interpreter does then. But where the generator expression calls the function
// that it is in, each of the calls that run loses as much. So these stops are
// counted, and after the first one the next aotFoldEntries times that the code
// comes to the generator expression. With aotFoldStops stops before the last of
// them it is off: the code leaves it to the interpreter, until a later frame
// sweep, as what does not pay (aot_use.go).
type AOTFold struct {
	// watched is the number of the interpreters that count. One that has ended
	// can be among them: the others make a call more then.
	watched atomic.Int32
	slot    int // its index in aotEnv.folds; 0 before AOTRegisterFold
}

const (
	aotFoldEntries = 256
	aotFoldStops   = 32
)

// aotFolds is the number of the AOTFolds that were registered, as aotSites.
var aotFolds int

// AOTRegisterFold registers f, as AOTRegisterSite does.
func AOTRegisterFold(f *AOTFold) {
	if f.slot == 0 {
		aotFolds++
		f.slot = aotFolds
	}
}

// aotFoldState is what an interpreter has counted of an AOTFold.
type aotFoldState struct {
	watched, off   bool
	entries, stops int32         // since it is watched, or on again
	wait, due      time.Duration // how long it is off, and until when
}

// AOTFoldWatched reports whether AOTFoldEnter says if the code may go into f:
// where it is false, the code may.
func AOTFoldWatched(f *AOTFold) bool { return f.watched.Load() != 0 }

// AOTFoldEnter reports whether compiled code may go into f, or is to leave it to
// the interpreter.
//
//go:noinline
func AOTFoldEnter(ts *ThreadState, f *AOTFold) bool {
	env := ts.aotEnv
	if env == nil || f.slot >= len(env.folds) {
		return true
	}
	s := &env.folds[f.slot]
	if s.off || !s.watched {
		return !s.off
	}
	if s.entries++; s.entries > aotFoldEntries {
		s.watched, s.wait = false, 0
		f.watched.Add(-1)
	}
	return true
}

// AOTFoldStopped counts a stop of compiled code in f.
//
//go:noinline
func AOTFoldStopped(ts *ThreadState, f *AOTFold) {
	env := aotEnvOf(ts)
	if n := aotFolds + 1; n > len(env.folds) {
		env.folds = append(env.folds, make([]aotFoldState, n-len(env.folds))...)
	}
	s := &env.folds[f.slot]
	if !s.watched {
		s.watched, s.entries, s.stops = true, 0, 0
		f.watched.Add(1)
	}
	if s.stops++; s.stops >= aotFoldStops && !s.off && !aotKeep.Load() {
		s.off, s.wait = true, max(2*s.wait, aotUseWait)
		s.due = aotClock() + s.wait
		env.foldsOff++
	}
}

// retryFolds puts the generator expressions that have been off for their time
// into use again.
func (env *aotEnv) retryFolds() {
	now := aotClock()
	for i := range env.folds {
		if s := &env.folds[i]; s.off && now >= s.due {
			s.off, s.entries, s.stops = false, 0, 0
			env.foldsOff--
		}
	}
}

// AOTUrgent reports whether the eval breaker is set for something else than a
// sweep of the frames, which can wait: Python code cannot tell when it is.
func AOTUrgent(ts *ThreadState) bool {
	return ts.evalBreakerBits.Load()&^_PY_FRAME_SWEEP_BIT != 0
}

// AOTFloatSum is the sum of floats whose rounded one is hi and whose error is lo
// (cs_to_double).
func AOTFloatSum(hi, lo float64) float64 {
	if lo != 0 && !math.IsInf(lo, 0) && !math.IsNaN(lo) {
		return hi + lo
	}
	return hi
}

// AOTSortedItems is sorted(it) of a generator whose items the list v has, which
// nothing else has: it sorts v itself. The list has the room that the guess of
// 8 items of list_extend_iter_lock_held gives it. ok is false where a comparison
// could run Python code.
func AOTSortedItems(ts *ThreadState, v Value) (sorted Value, ok bool) {
	if l := asList(v); l.allocated < 8 {
		items := make([]Value, len(l.ObItem), 8)
		copy(items, l.ObItem)
		l.ObItem, l.allocated = items, 8
	}
	return v, AOTListSort(ts, v, false)
}

// AOTCodeConst returns item i of the constants of the code object code.
func AOTCodeConst(code Value, i int) Value { return asCode(code).coConsts.ObItem[i] }

// AOTEmptySet returns a new set.
func AOTEmptySet(ts *ThreadState) Value { return make_new_set(ts, &PySet_Type, NULL) }
