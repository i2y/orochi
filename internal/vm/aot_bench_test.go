package vm

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/coremath"
)

// BenchmarkAOTCheck measures the check of the names that compiled code depends
// on: at each entry, and where something that a check looked at has changed.
func BenchmarkAOTCheck(b *testing.B) {
	a := newAttrTest(b)
	for i := range 30 {
		a.run(fmt.Sprintf("N%d = %d", i, i))
	}
	a.run("def f(): pass\n")
	fn := asFunction(a.eval("f"))
	for _, n := range []int{1, 5, 30} {
		k := &AOTClosure{Path: "bench.py"}
		for i := range n {
			k.Globals = append(k.Globals, &AOTGlobal{Kind: AOTGlobalInt, Path: "bench.py", Name: fmt.Sprintf("N%d", i), Int: int64(i)})
		}
		AOTRegisterClosure(k)
		b.Run(fmt.Sprintf("names=%d", n), func(b *testing.B) {
			for b.Loop() {
				if !AOTCheck(a.ts, fn, k) {
					b.Fatal("the check failed")
				}
			}
		})
		b.Run(fmt.Sprintf("names=%d/changed", n), func(b *testing.B) {
			for b.Loop() {
				aotChanged(a.ts)
				if !AOTCheck(a.ts, fn, k) {
					b.Fatal("the check failed")
				}
			}
		})
	}
}

// BenchmarkAOTMath measures the math functions that compiled code calls.
func BenchmarkAOTMath(b *testing.B) {
	ts := newInitializedThreadState(b)
	for _, m := range []struct {
		name string
		m    AOTMath
		go_  func(float64) float64
	}{
		{"sin", AOTMathSin, coremath.Sin}, {"cos", AOTMathCos, coremath.Cos}, {"exp", AOTMathExp, coremath.Exp}, {"fabs", AOTMathFabs, math.Abs},
		{"log", AOTMathLog, coremath.Log}, {"atan", AOTMathAtan, coremath.Atan},
	} {
		b.Run(m.name, func(b *testing.B) {
			x := 0.1
			for b.Loop() {
				r, ok := AOTFastMath1(ts, m.m, x)
				if !ok {
					b.Fatal(r)
				}
				if x += 0.001; x > 3 {
					x = 0.1
				}
			}
		})
		b.Run(m.name+"/alone", func(b *testing.B) {
			x, sum := 0.1, 0.0
			for b.Loop() {
				sum += m.go_(x)
				if x += 0.001; x > 3 {
					x = 0.1
				}
			}
			if sum == 0 {
				b.Fatal(sum)
			}
		})
	}
}

// aotBenchSource are functions for which the benchmarks bind Go that enters,
// leaves or refuses in one way each.
const aotBenchSource = `
def f(x):
    return x + 1

def calls(n):
    for i in range(n):
        f(i)

def turns(n):
    i = 0
    while i < n:
        i += 1
    return i

def nested(n):
    t = 0
    for i in range(n):
        for j in range(4):
            t += j
    return t
`

// BenchmarkAOTEntry measures what it costs the interpreter to enter compiled
// code and to go on after it: calls of a function of one instruction, and the
// turns of a loop of one, whose compiled code does all of the work, none, or
// refuses. In those with "off" in their names, compiled code that does not pay
// goes out of use.
func BenchmarkAOTEntry(b *testing.B) {
	any1 := []AOTArg{AOTArgAny}
	var f AOTFunc
	leaveAt := func(pc int) func(ts *ThreadState, fn *PyFunctionObject, args []Value) Value {
		return func(ts *ThreadState, fn *PyFunctionObject, args []Value) Value {
			r := AOTBefore(ts, &f, pc)
			r.Value(0, args[0])
			if pc == 3 {
				r.Int(1, args[0].smallInt()+1)
			}
			return AOTMaterialize(ts, fn)
		}
	}
	turnsLoop := func(work func(regs []Value) int) []AOTLoop {
		return []AOTLoop{{Header: 3, Back: []int{8}, Enter: func(ts *ThreadState, frame *AOTFrame) int { return work(frame.localsplus) }}}
	}
	for _, v := range []struct {
		name, name1, call string // name1 is the function that is compiled
		f                 AOTFunc
	}{
		{"call/interpreted", "", "calls", AOTFunc{}},
		{"call/completes", "f", "calls", AOTFunc{Args: any1, Entry: func(ts *ThreadState, fn *PyFunctionObject, args []Value) Value {
			return MakeInt(args[0].smallInt() + 1)
		}}},
		{"call/refuses", "f", "calls", AOTFunc{Args: any1, Entry: func(ts *ThreadState, fn *PyFunctionObject, args []Value) Value { return AOTRefused }}},
		{"call/other-kind", "f", "calls", AOTFunc{Args: []AOTArg{AOTArgFloat}, Entry: func(ts *ThreadState, fn *PyFunctionObject, args []Value) Value { return NULL }}},
		{"call/leaves-first", "f", "calls", AOTFunc{Args: any1, Entry: leaveAt(1)}},
		{"call/leaves-first/off", "f", "calls", AOTFunc{Args: any1, Entry: leaveAt(1)}},
		{"call/leaves-last", "f", "calls", AOTFunc{Args: any1, Entry: leaveAt(3)}},
		{"call/leaves-framed", "f", "calls", AOTFunc{Args: any1, Entry: func(ts *ThreadState, fn *PyFunctionObject, args []Value) Value {
			frame := AOTPush(ts, fn)
			frame.localsplus[0] = args[0]
			return AOTContinue(ts, frame, 1)
		}}},
		{"start/completes", "f", "calls", AOTFunc{Start: func(ts *ThreadState, frame *AOTFrame) int {
			frame.localsplus[1] = MakeInt(frame.localsplus[0].smallInt() + 1)
			return 3
		}}},
		{"start/refuses", "f", "calls", AOTFunc{Start: func(ts *ThreadState, frame *AOTFrame) int { return AOTLoopRefused }}},
		{"loop/interpreted", "", "turns", AOTFunc{}},
		{"loop/refuses", "turns", "turns", AOTFunc{Loops: turnsLoop(func([]Value) int { return AOTLoopRefused })}},
		{"loop/leaves", "turns", "turns", AOTFunc{Loops: turnsLoop(func([]Value) int { return 3 })}},
		{"loop/leaves/off", "turns", "turns", AOTFunc{Loops: turnsLoop(func([]Value) int { return 3 })}},
		{"loop/one-turn", "turns", "turns", AOTFunc{Loops: turnsLoop(func(regs []Value) int {
			i, n := regs[1].smallInt(), regs[0].smallInt()
			if i >= n {
				return 9
			}
			regs[1] = MakeInt(i + 1)
			return 8
		})}},
		{"loop/completes", "turns", "turns", AOTFunc{Loops: turnsLoop(func(regs []Value) int {
			i, n := regs[1].smallInt(), regs[0].smallInt()
			for i < n {
				i++
			}
			regs[1] = MakeInt(i)
			return 9
		})}},
		{"inner/interpreted", "", "nested", AOTFunc{}},
		{"inner/completes", "nested", "nested", AOTFunc{Loops: []AOTLoop{{Header: 15, Back: []int{19}, Enter: func(ts *ThreadState, frame *AOTFrame) int {
			regs := frame.localsplus
			i, step, n, ok := AOTRangeIterFields(regs[4])
			if !ok {
				return AOTLoopRefused
			}
			t, j := regs[1].smallInt(), regs[3].smallInt()
			for ; n > 0; n-- {
				j = i
				i += step
				t += j
			}
			AOTSetRangeIterFields(regs[4], i, 0)
			regs[1], regs[3] = MakeInt(t), MakeInt(j)
			return 20
		}}}}},
	} {
		b.Run(v.name, func(b *testing.B) {
			a := newAttrTest(b)
			f = v.f
			f.Path, f.Qualname = "x", v.name1
			before, keep := aotTestCode, AOTKeep(!strings.HasSuffix(v.name, "/off"))
			defer func() { aotTestCode = before; AOTKeep(keep); aotRegistry.n.Add(-1) }()
			aotRegistry.n.Add(1)
			aotTestCode = func(co *PyCodeObject) *AOTFunc {
				if co.coQualname.goString() == v.name1 {
					return &f
				}
				return nil
			}
			a.run(aotBenchSource)
			a.eval(v.call + "(1000)")
			b.ResetTimer()
			a.eval(fmt.Sprintf("%s(%d)", v.call, b.N))
		})
	}
}
