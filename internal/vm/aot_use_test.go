package vm

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/bytecode"
)

// The tests of this package keep compiled code that does not pay: many of them
// make it stop as often as they can. Those of this file switch it off.
func init() { AOTKeep(true) }

// useTest runs functions of aotBenchSource whose compiled code is written by
// hand, with a clock that goes on by tick at each reading and by nothing else.
type useTest struct {
	*attrTest
	now, tick time.Duration
	entered   int // how often compiled code was entered
}

func newUseTest(t *testing.T, name string, f *AOTFunc) *useTest {
	u := &useTest{attrTest: newAttrTest(t), tick: 1}
	stop := AOTUseClock(func() time.Duration { u.now += u.tick; return u.now }, aotUseCount)
	keep, code := AOTKeep(false), aotTestCode
	t.Cleanup(func() {
		stop()
		AOTKeep(keep)
		aotTestCode = code
		aotRegistry.n.Add(-1)
	})
	aotRegistry.n.Add(1) // so that _PyCode_New looks for compiled code
	aotTestCode = func(co *PyCodeObject) *AOTFunc {
		if co.coQualname.goString() == name {
			return f
		}
		return nil
	}
	if entry := f.Entry; entry != nil {
		f.Entry = func(ts *ThreadState, fn *PyFunctionObject, args []Value) Value {
			u.entered++
			return entry(ts, fn, args)
		}
	}
	count := func(enter func(ts *ThreadState, frame *AOTFrame) int) func(ts *ThreadState, frame *AOTFrame) int {
		return func(ts *ThreadState, frame *AOTFrame) int {
			u.entered++
			return enter(ts, frame)
		}
	}
	if f.Start != nil {
		f.Start = count(f.Start)
	}
	for i := range f.Loops {
		f.Loops[i].Enter = count(f.Loops[i].Enter)
	}
	u.run(aotBenchSource)
	return u
}

// call evaluates an expression, whose value has to be want, and returns how
// often compiled code was entered.
func (u *useTest) call(expr, want string) int {
	u.t.Helper()
	before := u.entered
	if got := asStr(PyObject_Repr(u.ts, u.eval(expr))).goString(); got != want {
		u.t.Errorf("%s = %s, want %s", expr, got, want)
	}
	return u.entered - before
}

func (u *useTest) code(name string) *PyCodeObject { return asFunction(u.eval(name)).funcCode }

// sweep is a frame sweep d later.
func (u *useTest) sweep(d time.Duration) {
	u.now += d
	python_sweep_all_frames(u.ts)
}

// useOffAfter is the number of entries until a way is off that loses from the
// start: two looks at the clock, and the timed ones.
var useOffAfter = int(2*aotUseCount - 1 + aotUseSamples)

// TestAOTUseLoop checks when a compiled loop that the interpreter enters at each
// turn goes out of use, and when it comes back.
func TestAOTUseLoop(t *testing.T) {
	for _, tt := range []struct {
		name string
		at   int // where the code leaves, or AOTLoopRefused
		tick time.Duration
		off  bool
	}{
		{"refuses", AOTLoopRefused, 1000, true},
		{"leaves at once", 3, 1, true},
		{"leaves after work", 3, 50, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := &AOTFunc{Loops: []AOTLoop{{Header: 3, Back: []int{7}, Enter: func(ts *ThreadState, frame *AOTFrame) int { return tt.at }}}}
			u := newUseTest(t, "turns", f)
			u.tick = tt.tick
			co := u.code("turns")
			on := func() bool { return co.code[7].Op == opJumpBackwardAOT }
			if n, want := u.call("turns(100)", "100"), 100; n != want || !on() {
				t.Fatalf("%d entries, want %d; on: %v", n, want, on())
			}
			n := u.call("turns(1000)", "1000")
			if !tt.off {
				if n != 1000 || !on() {
					t.Fatalf("%d entries, want 1000; on: %v", n, on())
				}
				return
			}
			if n != useOffAfter-100 || on() || co.code[7] != (bytecode.Instr{Op: bytecode.OpJumpBackward, A: 3}) {
				t.Fatalf("%d entries, want %d; instruction %v", n, useOffAfter-100, co.code[7])
			}
			if n := u.call("turns(1000)", "1000"); n != 0 {
				t.Fatalf("%d entries of a loop that is off", n)
			}
			// Monitoring that comes and goes does not bring it back.
			u.run("import sys\nseen = []\nsys.settrace(lambda *a: seen.append(a[1]))\nturns(3)\nsys.settrace(None)\n")
			if n := u.call("turns(1000)", "1000"); n != 0 || on() {
				t.Fatalf("%d entries after monitoring", n)
			}
			// A sweep does, when its time has come, for another try, and each time
			// after twice the time.
			wait := time.Duration(aotUseWait)
			for range 4 {
				u.sweep(wait * 9 / 10)
				if n := u.call("turns(1000)", "1000"); n != 0 || on() {
					t.Fatalf("%d entries after %v of %v", n, wait*9/10, wait)
				}
				u.sweep(wait / 5)
				if !on() {
					t.Fatalf("off after %v", wait)
				}
				if n := u.call("turns(1000)", "1000"); n != int(aotUseSamples) || on() {
					t.Fatalf("%d entries in the try, want %d; on: %v", n, aotUseSamples, on())
				}
				wait *= 2
			}
			// A loop that pays then stays.
			if tt.at == AOTLoopRefused {
				return
			}
			u.tick = 50
			u.sweep(wait * 2)
			if n := u.call("turns(1000)", "1000"); n != 1000 || !on() {
				t.Fatalf("%d entries, want 1000; on: %v", n, on())
			}
			u.tick = 1
			if n := u.call("turns(10000)", "10000"); n == 10000 || on() {
				t.Fatalf("a loop that pays no more is still on")
			}
			if use := co.coAOTState.loops[0].use; use.wait != aotUseWait {
				t.Errorf("off for %v, want %v", use.wait, time.Duration(aotUseWait))
			}
		})
	}
}

// TestAOTUseEntry checks the same of the calls of a compiled function.
func TestAOTUseEntry(t *testing.T) {
	any1 := []AOTArg{AOTArgAny}
	for _, tt := range []struct {
		name string
		args []AOTArg
		// The result of the entry: that of the call, AOTRefused, or NULL for
		// a stop at its first instruction.
		result func(x Value) Value
		tick   time.Duration
		off    bool
	}{
		{"completes", any1, func(x Value) Value { return MakeInt(x.smallInt() + 1) }, 1, false},
		{"refuses", any1, func(x Value) Value { return AOTRefused }, 1, true},
		{"other kinds", []AOTArg{AOTArgFloat}, nil, 1, true},
		{"stops", any1, func(x Value) Value { return NULL }, 1, true},
		{"stops after work", any1, func(x Value) Value { return NULL }, 50, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var f AOTFunc
			f = AOTFunc{Args: tt.args, Entry: func(ts *ThreadState, fn *PyFunctionObject, args []Value) Value {
				if r := tt.result(args[0]); !r.IsNULL() {
					return r
				}
				r := AOTBefore(ts, &f, 1)
				r.Value(0, args[0])
				return AOTMaterialize(ts, fn)
			}}
			u := newUseTest(t, "f", &f)
			u.tick = tt.tick
			co, calls := u.code("f"), u.code("calls")
			u.call("calls(1000)", "None")
			if off := co.coAOTEntry == aotEntryOff; off != tt.off {
				t.Fatalf("off: %v, want %v", off, tt.off)
			}
			if !tt.off {
				if n := u.call("calls(1000)", "None"); n != 1000 {
					t.Fatalf("%d entries, want 1000", n)
				}
				return
			}
			// The call site calls the interpreter's function as one that was never
			// compiled.
			if n := u.call("calls(1000)", "None"); n != 0 || calls.code[10].Op != bytecode.OpCallPySimple {
				t.Fatalf("%d entries of a function that is off; its site is a %v", n, calls.code[10].Op)
			}
			// From Go, with keywords and with other arguments as well.
			if n := u.call("(list(map(f, [1, 2.5])), f(x=1), f(*[2]))", "([2, 3.5], 2, 3)"); n != 0 {
				t.Fatalf("%d entries of a function that is off", n)
			}
			wait := time.Duration(aotUseWait)
			for range 5 {
				u.sweep(wait * 9 / 10)
				if n := u.call("calls(1000)", "None"); n != 0 {
					t.Fatalf("%d entries after %v of %v", n, wait*9/10, wait)
				}
				u.sweep(wait / 5)
				u.call("calls(1000)", "None")
				if u := co.coAOTState.entry; u.samples != aotUseSamples || !u.off {
					t.Fatalf("%d calls in the try, want %d; off: %v", u.samples, aotUseSamples, u.off)
				}
				wait *= 2
			}
			if calls.code[10].Op != bytecode.OpCallPySimple {
				t.Errorf("the site is a %v", calls.code[10].Op)
			}
			if tt.args[0] != AOTArgFloat {
				return
			}
			// The arguments are now of the kinds that the code was made for.
			tt.result = func(x Value) Value { return MakeFloat(x.inlineFloat() + 1) }
			u.run("def calls_float(n):\n    x = 1.0\n    for i in range(n):\n        x = f(x)\n    return x\n")
			u.sweep(wait * 2)
			if n := u.call("calls_float(1000)", "1001.0"); n != 1000 || co.coAOTEntry != aotEntryOn {
				t.Fatalf("%d entries, want 1000; %d", n, co.coAOTEntry)
			}
		})
	}
}

// TestAOTUseStart is TestAOTUseLoop for the start of a function.
func TestAOTUseStart(t *testing.T) {
	f := &AOTFunc{Start: func(ts *ThreadState, frame *AOTFrame) int { return 1 }}
	u := newUseTest(t, "f", f)
	co := u.code("f")
	if u.call("calls(1000)", "None"); u.entered != useOffAfter || co.code[0].Op != bytecode.OpNop || co.coEntry != 1 {
		t.Fatalf("%d entries, want %d; the first instruction is a %v", u.entered, useOffAfter, co.code[0].Op)
	}
	u.sweep(2 * aotUseWait)
	if co.code[0].Op != opStartAOT || co.coEntry != 0 {
		t.Fatalf("the start is not on again")
	}
	if n := u.call("calls(1000)", "None"); n != int(aotUseSamples) {
		t.Fatalf("%d entries in the try, want %d", n, aotUseSamples)
	}
}

// TestAOTUseSeldom checks that a loop that loses is left alone when it takes no
// time that matters, and that none is timed with a clock that is too coarse.
func TestAOTUseSeldom(t *testing.T) {
	refuse := func(ts *ThreadState, frame *AOTFrame) int { return AOTLoopRefused }
	t.Run("seldom", func(t *testing.T) {
		u := newUseTest(t, "turns", &AOTFunc{Loops: []AOTLoop{{Header: 3, Back: []int{7}, Enter: refuse}}})
		u.tick = time.Duration(aotUseCount)*aotTripCost*aotUseShare + 1
		if n := u.call("turns(100000)", "100000"); n != 100000 {
			t.Fatalf("%d entries, want 100000", n)
		}
	})
	t.Run("coarse", func(t *testing.T) {
		u := newUseTest(t, "turns", &AOTFunc{Loops: []AOTLoop{{Header: 3, Back: []int{7}, Enter: refuse}}})
		n := 0
		aotClock = func() time.Duration { n++; return time.Duration(n/100) * time.Millisecond }
		cost := aotMeasureClock()
		if cost >= 0 {
			t.Fatalf("the cost of a coarse clock is %v", cost)
		}
		aotClock = func() time.Duration { return 1 }
		aotClockCost = func() time.Duration { return cost }
		if n := u.call("turns(100000)", "100000"); n != 100000 {
			t.Fatalf("%d entries, want 100000", n)
		}
	})
	if cost := aotMeasureClock(); cost <= 0 || cost > time.Microsecond {
		t.Errorf("the cost of the clock is %v", cost)
	}
}

// TestAOTUseNested checks the count of loops and calls that run inside one
// another in the frames of one code object.
func TestAOTUseNested(t *testing.T) {
	// down(n) calls itself in its loop: compiled code of the loop leaves at its
	// header, and that of the call at its first instruction.
	src := `
def down(n):
    t = 0
    i = 0
    while i < 3:
        i += 1
        if n:
            t += down(n - 1)
    return t + 1
`
	u := newUseTest(t, "none", &AOTFunc{})
	for _, tick := range []time.Duration{1, 50} {
		var f AOTFunc
		f = AOTFunc{Args: []AOTArg{AOTArgAny}, Entry: func(ts *ThreadState, fn *PyFunctionObject, args []Value) Value {
			r := AOTBefore(ts, &f, 1)
			r.Value(0, args[0])
			return AOTMaterialize(ts, fn)
		}}
		u.tick = tick
		aotTestCode = func(co *PyCodeObject) *AOTFunc {
			if co.coQualname.goString() != "down" {
				return nil
			}
			for pc, in := range co.instructions() {
				if in.Op == bytecode.OpJumpBackward {
					header := int(in.A)
					f.Loops = []AOTLoop{{Header: header, Back: []int{pc}, Enter: func(ts *ThreadState, frame *AOTFrame) int { return header }}}
				}
			}
			return &f
		}
		u.run(src)
		for range 3 {
			u.call("down(7)", fmt.Sprint((6561-1)/2))
		}
		off := u.code("down").coAOTEntry == aotEntryOff
		if off != (tick == 1) {
			t.Errorf("tick %d: the entry is off: %v", tick, off)
		}
		if use := u.code("down").coAOTState.loops[0].use; use.off != (tick == 1) {
			t.Errorf("tick %d: the loop is off: %v", tick, use.off)
		}
	}
}

// TestAOTUseWalked runs programs in walkers (aot_walk_test.go) that go out of
// use and come back at any place: the clock says that what is timed loses or
// pays as chance will have it, and every so many instructions there is a frame
// sweep, later than a way stays off at first.
func TestAOTUseWalked(t *testing.T) {
	if os.Getenv("OROCHI_AOT_WALK") != "" {
		t.Skip("all code runs in walkers")
	}
	random := rand.New(rand.NewPCG(1, 2))
	var now time.Duration
	stop := AOTUseClock(func() time.Duration { now += random.N[time.Duration](8); return now }, 4)
	keep, hook := AOTKeep(false), aotWalkHook
	t.Cleanup(func() {
		stop()
		AOTKeep(keep)
		aotWalkHook = hook
	})
	var off [3]int // the ways that were off at the sweeps: entries, starts, loops
	steps := 0
	aotWalkHook = func(ts *ThreadState) {
		if steps++; steps%200 != 0 {
			return
		}
		now += aotUseWait
		for _, o := range aotEnvOf(ts).off {
			switch o.way {
			case aotWayEntry:
				off[0]++
			case aotWayStart:
				off[1]++
			default:
				off[2]++
			}
		}
		_Py_set_eval_breaker_bit(ts, _PY_FRAME_SWEEP_BIT)
	}
	files := []string{"aot_frames.py", "aot_init.py", "aot_signals.py"}
	for i, name := range files {
		files[i] = filepath.Join("testdata", name)
	}
	programs, err := filepath.Glob(filepath.Join("..", "..", "testdata", "programs", "*.py"))
	if err != nil || len(programs) == 0 {
		t.Fatal("no programs in testdata/programs", err)
	}
	ran := 0
	files = append(files, programs...)
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			checkWalkedProgram(t, file)
			ran++
		})
	}
	t.Logf("%d sweeps; off at them: %d entries, %d starts, %d loops", steps/200, off[0], off[1], off[2])
	if ran == len(files) && (off[0] == 0 || off[1] == 0 || off[2] == 0) {
		t.Error("not every kind of way went out of use")
	}
}

// TestAOTLoopAfterRefusedFirstCall: a function that was read from bytecode and
// whose first call its entry refuses still uses its compiled loop. The
// instructions are not decoded yet when the refusal is counted.
func TestAOTLoopAfterRefusedFirstCall(t *testing.T) {
	loops := 0
	f := &AOTFunc{
		Args:  []AOTArg{AOTArgInt},
		Entry: func(ts *ThreadState, fn *PyFunctionObject, args []Value) Value { return MakeInt(0) },
		Loops: []AOTLoop{{Header: 3, Back: []int{7}, Enter: func(ts *ThreadState, frame *AOTFrame) int {
			loops++
			return AOTLoopRefused
		}}},
	}
	u := newUseTest(t, "turns", f)
	// Only the code object of a larger module refers to its data (codeDataMin).
	u.run("import marshal\nexec(marshal.loads(marshal.dumps(compile('''" + aotBenchSource + "s = '" + strings.Repeat("s", codeDataMin) + "'\n''', 'x', 'exec'))))\n")
	if co := u.code("turns"); co.code != nil {
		t.Fatal("the instructions are decoded before the first call")
	}
	u.call("turns(10.0)", "10")
	if loops != 10 {
		t.Errorf("the compiled loop was entered %d times, want 10", loops)
	}
}

// TestAOTUseSteps checks that a loop goes out of use whose compiled code does
// next to nothing, with a clock that goes on in steps larger than an entry takes.
func TestAOTUseSteps(t *testing.T) {
	u := newUseTest(t, "turns", &AOTFunc{Loops: []AOTLoop{{Header: 3, Back: []int{7}, Enter: func(ts *ThreadState, frame *AOTFrame) int { return 3 }}}})
	fine := time.Duration(0)
	aotClock = func() time.Duration { fine += 7; return fine / 45 * 45 }
	aotClockCost = func() time.Duration { return 5 }
	if u.call("turns(1000)", "1000"); u.code("turns").code[7].Op == opJumpBackwardAOT {
		t.Error("the loop is still on")
	}
}
