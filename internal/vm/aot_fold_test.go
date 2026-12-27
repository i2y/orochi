package vm

import (
	"testing"
	"time"
)

// TestAOTFoldOff checks when compiled code leaves a generator expression in
// place to the interpreter: after so many stops in it, and until the frame sweep
// that follows its time; and when nothing is counted any more.
func TestAOTFoldOff(t *testing.T) {
	ts := newTestThreadState(t)
	now := time.Duration(1)
	defer AOTUseClock(func() time.Duration { return now }, 4)()
	defer AOTKeep(AOTKeep(false))
	f, other := new(AOTFold), new(AOTFold)
	AOTRegisterFold(f)
	AOTRegisterFold(other)

	enter := func(want bool, n int) {
		t.Helper()
		for i := range n {
			if got := !AOTFoldWatched(f) || AOTFoldEnter(ts, f); got != want {
				t.Fatalf("the code may go in: %t at try %d, want %t", got, i, want)
			}
		}
	}
	stop := func(n int) {
		t.Helper()
		for range n {
			enter(true, 1)
			AOTFoldStopped(ts, f)
		}
	}
	watched := func(want int32) {
		t.Helper()
		if got := f.watched.Load(); got != want {
			t.Fatalf("%d interpreters count, want %d", got, want)
		}
	}

	enter(true, 3)
	watched(0)
	stop(aotFoldStops - 1)
	watched(1)
	enter(true, 1)
	stop(1)
	enter(false, 1000)
	if AOTFoldWatched(other) {
		t.Error("the stops of one count for the other")
	}

	env := aotEnvOf(ts)
	env.drop()
	enter(false, 1) // its time is not over
	now += aotUseWait
	env.drop()
	enter(true, 1)

	// It loses again: twice the time.
	stop(aotFoldStops)
	enter(false, 1)
	now += aotUseWait
	env.drop()
	enter(false, 1)
	now += aotUseWait
	env.drop()
	enter(true, 1)

	// Now it pays: fewer stops than that in so many tries.
	stop(aotFoldStops - 1)
	enter(true, aotFoldEntries)
	watched(0)
	if env.foldsOff != 0 {
		t.Errorf("%d are off", env.foldsOff)
	}
	stop(aotFoldStops)
	enter(false, 1)
	if s := &env.folds[f.slot]; s.wait != aotUseWait {
		t.Errorf("it is off for %v at first, want %v", s.wait, aotUseWait)
	}

	// What the tests set keeps it.
	now += aotUseWait
	env.drop()
	AOTKeep(true)
	stop(3 * aotFoldStops)
	enter(true, 1)
}
