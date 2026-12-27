package vm

import (
	"fmt"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/bytecode"
)

const trialSource = `def ranged(it, n):
    for i in it:
        pass
    return n
`

// trialLoop returns the header of the loop of ranged and the jump back to it.
func trialLoop(t *testing.T) (header, back int) {
	a := newAttrTest(t)
	a.run(trialSource)
	co := asFunction(a.eval("ranged")).funcCode
	for pc, in := range co.instructions() {
		if in.Op == bytecode.OpJumpBackward {
			return int(in.A), pc
		}
	}
	t.Fatal("no loop")
	return 0, 0
}

// TestAOTTrial checks that a loop over a range, a list, ... stays in use when
// its turns take less time with the compiled code than without it, and else not.
// The clock goes on by 100 at each jump back, so that a turn of the interpreter
// takes that.
func TestAOTTrial(t *testing.T) {
	header, back := trialLoop(t)
	for _, tt := range []struct {
		name string
		// The turns that the compiled code makes before it leaves, and the time
		// that they take.
		turns int
		took  time.Duration
		off   bool
	}{
		{"leaves at once", 0, 0, true},
		{"leaves at once after work", 0, 30, true},
		{"is slow", 3, 370, true},
		{"is as fast", 3, 270, false},
		{"is fast", 10, 50, false},
	} {
		for _, it := range []string{"range(N)", "[0] * N", "(0,) * N", "'a' * N", "bytes(N)"} {
			t.Run(tt.name+"/"+it, func(t *testing.T) {
				var u *useTest
				f := &AOTFunc{Loops: []AOTLoop{{Header: header, Back: []int{back}, Enter: func(ts *ThreadState, frame *AOTFrame) int {
					iter := aotLoopIter(frame, cast[PyCodeObject](frame.fExecutable), header)
					for range tt.turns {
						if _, left, _ := aotIterAt(iter); left > 1 && PyIter_Next(ts, iter).IsNULL() {
							t.Error("the iterator ended too early")
						}
					}
					u.now += tt.took
					return header
				}}}}
				u = newUseTest(t, "ranged", f)
				u.tick = 100
				u.run(trialSource + "N = 40000\n")
				u.call("ranged("+it+", 5)", "5")
				if off := u.code("ranged").code[back].Op != opJumpBackwardAOT; off != tt.off {
					t.Errorf("off: %v, want %v", off, tt.off)
				}
			})
		}
	}
}

// TestAOTTrialOver checks a trial whose loop runs over something else later: over
// an iterator that does not tell how far it is, and over many short ones.
func TestAOTTrialOver(t *testing.T) {
	header, back := trialLoop(t)
	f := &AOTFunc{Loops: []AOTLoop{{Header: header, Back: []int{back}, Enter: func(ts *ThreadState, frame *AOTFrame) int { return header }}}}
	u := newUseTest(t, "ranged", f)
	u.tick = 100
	u.run(trialSource)
	co := u.code("ranged")
	limit := int(2 * aotUseCount)
	u.call(fmt.Sprintf("ranged(range(%d), 1)", limit+20), "1")
	l := &co.coAOTState.loops[0]
	if l.trial == nil {
		t.Fatal("no trial")
	}
	u.call("ranged({i: 0 for i in range(9)}, 1)", "1")
	if l.trial != nil || l.use.timing && l.use.samples == 0 {
		t.Errorf("a trial of a loop over a dict: %v", l.trial)
	}
	u.call("[ranged(range(3), 1) for i in range(5000)][0]", "1")
	if co.code[back].Op == opJumpBackwardAOT {
		t.Error("a loop of short runs that loses is still on")
	}
}

// TestAOTIterAt compares what aotIterAt says with the iteration.
func TestAOTIterAt(t *testing.T) {
	a := newAttrTest(t)
	for _, src := range []string{"range(5)", "range(9, -1, -2)", "[1, 2, 3, 4, 5]", "(1, 2, 3, 4, 5)", "'abcde'", "'abc\u3042e'", "b'abcde'"} {
		iter := PyObject_GetIter(a.ts, a.eval(src))
		first, _, ok := aotIterAt(iter)
		for i := range int64(5) {
			if pos, left, ok2 := aotIterAt(iter); !ok || !ok2 || pos-first != i || left != 5-i {
				t.Errorf("%s after %d steps: %d, %d left, %v", src, i, pos-first, left, ok2)
			}
			if PyIter_Next(a.ts, iter).IsNULL() {
				t.Fatalf("%s ended after %d steps", src, i)
			}
		}
		if _, left, _ := aotIterAt(iter); left != 0 {
			t.Errorf("%s: %d left at its end", src, left)
		}
	}
	for _, src := range []string{"{1: 2}", "{1}", "zip([1], [2])", "(x for x in [1])"} {
		if _, _, ok := aotIterAt(PyObject_GetIter(a.ts, a.eval(src))); ok {
			t.Errorf("%s tells how far it is", src)
		}
	}
}
