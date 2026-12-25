package vm

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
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
	// code is that of the function that is compiled, with the registers of its
	// temporaries.
	var code []bytecode.Instr
	leaveAt := func(pc int) func(ts *ThreadState, fn *PyFunctionObject, args []Value) Value {
		return func(ts *ThreadState, fn *PyFunctionObject, args []Value) Value {
			r := AOTBefore(ts, &f, pc)
			r.Value(0, args[0])
			if pc == 3 {
				r.Int(int(code[pc].A), args[0].smallInt()+1)
			}
			return AOTMaterialize(ts, fn)
		}
	}
	turnsLoop := func(work func(regs []Value) int) []AOTLoop {
		return []AOTLoop{{Header: 3, Back: []int{7}, Enter: func(ts *ThreadState, frame *AOTFrame) int { return work(frame.localsplus) }}}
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
			frame.localsplus[code[3].A] = MakeInt(frame.localsplus[0].smallInt() + 1)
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
				return 8
			}
			regs[1] = MakeInt(i + 1)
			return 7
		})}},
		{"loop/completes", "turns", "turns", AOTFunc{Loops: turnsLoop(func(regs []Value) int {
			i, n := regs[1].smallInt(), regs[0].smallInt()
			for i < n {
				i++
			}
			regs[1] = MakeInt(i)
			return 8
		})}},
		{"inner/interpreted", "", "nested", AOTFunc{}},
		{"inner/completes", "nested", "nested", AOTFunc{Loops: []AOTLoop{{Header: 14, Back: []int{16}, Enter: func(ts *ThreadState, frame *AOTFrame) int {
			regs := frame.localsplus
			i, step, n, ok := AOTRangeIterFields(regs[code[14].B])
			if !ok {
				return AOTLoopRefused
			}
			t, j := regs[1].smallInt(), regs[3].smallInt()
			for ; n > 0; n-- {
				j = i
				i += step
				t += j
			}
			AOTSetRangeIterFields(regs[code[14].B], i, 0)
			regs[1], regs[3] = MakeInt(t), MakeInt(j)
			return 17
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
					code = co.instructions()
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

// genericLoop is compiled code for the last loop of a function, "for i in
// range(n)", whose body has no jumps. It counts the turns itself and runs each
// instruction of the body as a generic operation, but with quick the calls of id
// and isinstance without the frame. It adds the turns to *turns.
func genericLoop(b *testing.B, co *PyCodeObject, turns *int64, quick bool) []AOTLoop {
	code := co.instructions()
	back := len(code) - 1
	for code[back].Op != bytecode.OpJumpBackward {
		back--
	}
	header := int(code[back].A)
	next := code[header]
	if next.Op != bytecode.OpForIter {
		b.Fatalf("the loop begins with %v", next.Op)
	}
	calls := make([]AOTBuiltin, back-header)
	return []AOTLoop{{Header: header, Back: []int{back}, Enter: func(ts *ThreadState, frame *AOTFrame) int {
		regs := frame.localsplus
		i, step, n, ok := AOTRangeIterFields(regs[next.B])
		if !ok {
			return AOTLoopRefused
		}
		for ; n > 0; n-- {
			*turns++
			regs[next.A] = MakeInt(i)
			i += step
			for pc := header + 1; pc < back; pc++ {
				if quick && quickCall(ts, regs, &co.code[pc], &calls[pc-header]) {
					continue
				}
				frame.instrPtr = pc
				switch co.code[pc].Op {
				case bytecode.OpCall, bytecode.OpCallPySimple, bytecode.OpCallLen, bytecode.OpCallNative:
					ok = !AOTCall(ts, frame, pc).IsNULL()
				default:
					ok = AOTExec(ts, frame, pc)
				}
				if !ok {
					b.Fatal(formatExceptionForPanic(ts))
				}
			}
			if !AOTGoOn(ts, frame) || AOTBreaker(ts) {
				AOTSetRangeIterFields(regs[next.B], i, n-1)
				return back
			}
		}
		AOTSetRangeIterFields(regs[next.B], i, 0)
		return back + 1
	}}}
}

// quickCall makes the call in as compiled code does without the frame, if in is
// one of id or isinstance for which it can. *callee is what the first turn finds
// that it calls, as compiled code knows it from its guards.
func quickCall(ts *ThreadState, regs []Value, in *bytecode.Instr, callee *AOTBuiltin) (ok bool) {
	if in.Op != bytecode.OpCall && in.Op != bytecode.OpCallNative {
		return false
	}
	if *callee == 0 {
		*callee = AOTBuiltinLen // for all others
		for _, f := range []AOTBuiltin{AOTBuiltinID, AOTBuiltinIsinstance} {
			if AOTIsBuiltin(regs[in.B], f) {
				*callee = f
			}
		}
	}
	args := regs[in.B+2:]
	switch *callee {
	case AOTBuiltinID:
		var v Value
		if v, ok = AOTID(ts, args[0]); ok {
			regs[in.A] = v
		}
	case AOTBuiltinIsinstance:
		var r bool
		if r, ok = AOTIsInstanceOf(ts, args[0], args[1]); ok {
			regs[in.A] = PyBool_FromLong(r)
		}
	}
	return ok
}

// BenchmarkAOTGeneric measures statements in a loop of the interpreter and as
// generic operations of a compiled loop, which must not take longer: most of a
// program whose types nobody knows are such operations.
func BenchmarkAOTGeneric(b *testing.B) {
	for _, v := range []struct{ name, stmt string }{
		{"move", "x = i"}, {"int-add", "x = k + i"}, {"float-mul", "x = a * b"}, {"compare", "x = a < b"}, {"concat", "x = st + st"},
		{"list-get", "x = li[k]"}, {"list-set", "li[k] = i"}, {"dict-get", "x = di[k]"}, {"dict-set", "di[k] = i"},
		{"attr-get", "x = ob.x"}, {"attr-set", "ob.x = i"}, {"property", "x = ob.p"}, {"global", "x = G"},
		{"len", "x = len(li)"}, {"builtin", "x = abs(k)"}, {"append", "li.append(i)"}, {"str-method", "x = st.upper()"},
		{"function", "x = g(i)"}, {"default", "x = g2(i)"}, {"method", "x = ob.m(i)"}, {"class", "x = C(i)"},
		{"list", "x = [i]"}, {"tuple", "x = (i, k)"}, {"format", "x = f'{i}'"},
		{"id", "x = id(ob)"}, {"isinstance", "x = isinstance(i, C)"}, {"isinstance-tuple", "x = isinstance(ob, (int, str, C))"},
	} {
		src := `
def g(x): return x
def g2(x, y=1): return x
class C:
    def __init__(self, x): self.x = x
    def m(self, x): return x
    @property
    def p(self): return 1
G = 1
def loop(n):
    a, b, k, ob, li, di, st = 1.5, 2.5, 3, C(1), list(range(100)), {i: i for i in range(100)}, 'abc'
    for i in range(n):
        ` + v.stmt + "\n"
		hows := []string{"interpreted", "generic"}
		if v.name == "id" || strings.HasPrefix(v.name, "isinstance") {
			hows = append(hows, "quick")
		}
		for _, how := range hows {
			compiled := how != "interpreted"
			b.Run(v.name+"/"+how, func(b *testing.B) {
				a := newAttrTest(b)
				var turns int64
				before := aotTestCode
				defer func() { aotTestCode = before; aotRegistry.n.Add(-1) }()
				aotRegistry.n.Add(1)
				aotTestCode = func(co *PyCodeObject) *AOTFunc {
					if !compiled || co.coQualname.goString() != "loop" {
						return nil
					}
					return &AOTFunc{Path: "x", Qualname: "loop", Loops: genericLoop(b, co, &turns, how == "quick")}
				}
				a.run(src)
				a.eval("loop(1000)")
				b.ResetTimer()
				a.eval(fmt.Sprintf("loop(%d)", b.N))
				if compiled != (turns > int64(b.N)/2) {
					b.Fatalf("%d of %d turns in compiled code", turns, b.N)
				}
			})
		}
	}
}
