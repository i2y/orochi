package aot

import (
	"slices"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// mustPick picks src and checks the invariants of every accepted
// function's typed form.
func mustPick(t *testing.T, src string) *Report {
	t.Helper()
	rep, err := Pick("t.py", []byte(src))
	if err != nil {
		t.Fatalf("Pick: %v", err)
	}
	for _, f := range rep.Accepted() {
		checkTyped(t, f)
	}
	return rep
}

// mustPickTyped is mustPick that accepts only functions of which the rules
// compile every instruction, to say what they do not.
func mustPickTyped(t *testing.T, src string) *Report {
	t.Helper()
	m, code, err := compileModuleSource("t.py", []byte(src), nil)
	if err != nil {
		t.Fatalf("Pick: %v", err)
	}
	rep := pick("t.py", m, code, nil)
	for _, f := range rep.Accepted() {
		checkTyped(t, f)
	}
	return rep
}

// accepted returns the typed form of qual, which must be accepted with the
// signature sig.
func accepted(t *testing.T, rep *Report, qual, sig string) *Function {
	t.Helper()
	v := rep.Verdict(qual)
	if v == nil {
		t.Fatalf("%s: no verdict in\n%s", qual, rep)
	}
	if !v.Accepted {
		t.Fatalf("%s: rejected [%s] line %d: %s", qual, v.Reason, v.At, v.Message)
	}
	if got := v.Func.Signature(); got != sig {
		t.Errorf("%s: signature %s, want %s", qual, got, sig)
	}
	return v.Func
}

// rejected checks that qual is rejected for reason at line (0: any line).
func rejected(t *testing.T, rep *Report, qual string, reason Reason, line int) {
	t.Helper()
	v := rep.Verdict(qual)
	if v == nil {
		t.Fatalf("%s: no verdict in\n%s", qual, rep)
	}
	if v.Accepted {
		t.Fatalf("%s: accepted %s, want rejected [%s]\n%s", qual, v.Func.Signature(), reason, v.Func.Dump())
	}
	if v.Reason != reason || (line != 0 && v.At != line) {
		t.Errorf("%s: rejected [%s] line %d: %s; want [%s] line %d", qual, v.Reason, v.At, v.Message, reason, line)
	}
}

// instrs returns the indexes of f's reachable instructions of op on line.
func instrs(f *Function, op bytecode.Op, line int) []int {
	var pcs []int
	for pc, in := range f.Code.Instrs {
		if in.Op == op && int(f.Code.Positions[pc].Line) == line && f.Instrs[pc].Reachable {
			pcs = append(pcs, pc)
		}
	}
	return pcs
}

// wantStops checks that every reachable instruction of op on line has
// exactly the stops want, and that there is one.
func wantStops(t *testing.T, f *Function, op bytecode.Op, line int, want ...StopKind) {
	t.Helper()
	pcs := instrs(f, op, line)
	if len(pcs) == 0 {
		t.Fatalf("%s: no reachable %s on line %d\n%s", f.QualName, op, line, f.Dump())
	}
	for _, pc := range pcs {
		if got := f.Instrs[pc].Stops; !slices.Equal(got, want) {
			t.Errorf("%s: %d %s line %d: stops %v, want %v", f.QualName, pc, op, line, got, want)
		}
	}
}

// wantLocals checks the static types of f's locals by name.
func wantLocals(t *testing.T, f *Function, want map[string]Type) {
	t.Helper()
	for name, typ := range want {
		i := slices.Index(f.Code.LocalsPlusNames, name)
		if i < 0 {
			t.Errorf("%s: no local %s", f.QualName, name)
			continue
		}
		if !f.Locals[i].Equal(typ) {
			t.Errorf("%s: local %s: %s, want %s", f.QualName, name, f.Locals[i], typ)
		}
	}
}

// sameTypes reports whether ts and us are the same types in one order.
func sameTypes(ts, us []Type) bool { return slices.EqualFunc(ts, us, Type.Equal) }

var callStops = []StopKind{StopCallee, StopCallError, StopCallResult, StopCallLocals, StopCallBreaker}

// takes reports whether a parameter of type p takes an argument of type arg,
// perhaps after a test.
func takes(arg, p Type) bool { return passes(arg, p) || tested(arg, p) }

// testsArgument reports whether the call tests the type of an argument.
func testsArgument(call *Call) bool {
	for i, p := range call.Func.Params {
		arg := i
		if call.Params != nil {
			if call.Params[i].Kind != SourceArg {
				continue
			}
			arg = call.Params[i].Arg
		}
		if tested(call.Args[arg], p) {
			return true
		}
	}
	return false
}

// checkArgs reports whether the arguments of the call of a function fit the
// parameters: each argument goes to one, and has a type that it takes.
func checkArgs(t *testing.T, call *Call) bool {
	t.Helper()
	if call.Params == nil {
		return slices.EqualFunc(call.Args, call.Func.Params, takes)
	}
	used := make([]int, len(call.Args))
	made := 0
	for i, s := range call.Params {
		p := call.Func.Params[i]
		switch s.Kind {
		case SourceNew:
			made++
			if call.Kind != CallNew || !passes(call.Result, p) && call.Result.Kind != KindNever {
				t.Errorf("the parameter %d: %s is the new object", i, p)
			}
		case SourceArg:
			used[s.Arg]++
			if !takes(call.Args[s.Arg], p) {
				t.Errorf("the argument %d is %s for the parameter %d: %s", s.Arg, call.Args[s.Arg], i, p)
			}
		case SourceRest, SourceKwRest:
			for _, arg := range s.Rest {
				if arg < 0 {
					made++
				} else {
					used[arg]++
				}
			}
			if want := map[SourceKind]Kind{SourceRest: KindTuple, SourceKwRest: KindDict}[s.Kind]; p.Kind != want {
				t.Errorf("the parameter %d is %s for the rest of the arguments", i, p)
			}
		}
	}
	if (made == 1) != (call.Kind == CallNew) {
		t.Errorf("the new object is %d arguments of a %s call", made, call.Kind)
	}
	return len(call.Params) == len(call.Func.Params) && !slices.ContainsFunc(used, func(n int) bool { return n != 1 })
}

// checkTyped checks the invariants that the doc comments of the typed form
// state: every register an instruction reads is set with one type, the
// live temporaries at a stop are set, the stops are ordered, and the call
// and global records are consistent.
func checkTyped(t *testing.T, f *Function) {
	t.Helper()
	co := f.Code
	nlocal := len(co.LocalsPlusNames)
	if len(f.Instrs) != len(co.Instrs) || len(f.Locals) != nlocal {
		t.Fatalf("%s: %d typed instructions for %d, %d locals for %d", f.QualName, len(f.Instrs), len(co.Instrs), len(f.Locals), nlocal)
	}
	nparams := co.ArgCount + co.KwOnlyArgCount
	for _, flag := range []int{coVarargs, coVarkeywords} {
		if co.Flags&flag != 0 {
			nparams++
		}
	}
	if len(f.Params) != nparams {
		t.Errorf("%s: %d params, code has %d", f.QualName, len(f.Params), nparams)
	}
	for i, p := range f.Params {
		if !sameLocal(p, f.Locals[i]) && f.Locals[i].Kind != KindCell {
			t.Errorf("%s: parameter %d: local type %s, param %s", f.QualName, i, f.Locals[i], p)
		}
	}
	if f.Return.Kind != KindNever && !f.Return.Kind.IsData() {
		t.Errorf("%s: return type %s", f.QualName, f.Return)
	}
	// The temporaries that have the value of a local while a comprehension
	// binds it, NULL when the local has none.
	saved := map[int32]bool{}
	for pc := range f.Instrs {
		for _, r := range f.Instrs[pc].info.MayNull {
			saved[r] = true
		}
	}
	for pc, in := range co.Instrs {
		ti := f.Instrs[pc]
		if !ti.Reachable {
			continue
		}
		if len(ti.In) != nlocal+co.NRegs {
			t.Fatalf("%s: %d: %d slots", f.QualName, pc, len(ti.In))
		}
		if ti.info.Class == opLeave {
			if !slices.Equal(ti.Stops, []StopKind{StopRaise}) || len(f.successors(pc)) != 0 {
				t.Errorf("%s: %d: stops %v and successors %v of an instruction that is left to the interpreter", f.QualName, pc, ti.Stops, f.successors(pc))
			}
			for _, r := range ti.Live {
				if ti.In[r].Binding != Set {
					t.Errorf("%s: %d: live temporary r%d at a stop is %s", f.QualName, pc, r, ti.In[r].Binding)
				}
			}
			continue
		}
		if ti.info.Class == opGeneric && ti.rule == nil {
			if n := len(ti.Stops); n < 3 || !slices.Equal(ti.Stops[n-3:], []StopKind{StopCallResult, StopCallLocals, StopCallBreaker}) {
				t.Errorf("%s: %d: stops %v of an instruction that the interpreter's code does", f.QualName, pc, ti.Stops)
			}
			if ti.Call != nil || f.Frameless {
				t.Errorf("%s: %d: call %v, frameless %t of an instruction that the interpreter's code does", f.QualName, pc, ti.Call, f.Frameless)
			}
		}
		reads, _ := bytecode.RegEffects(co, in)
		for _, r := range reads {
			s := ti.In[r]
			if in.Op == bytecode.OpCheckFast {
				if s.Binding != Set && !slices.Equal(ti.Stops, []StopKind{StopUnbound}) {
					t.Errorf("%s: %d CheckFast of a %s local without StopUnbound", f.QualName, pc, s.Binding)
				}
			} else if (s.Binding != Set || s.Type.Kind == KindNever) && !slices.Contains(ti.info.MayNull, in.A) {
				t.Errorf("%s: %d %s reads r%d: %s %s", f.QualName, pc, in.Op, r, s.Binding, s.Type)
			}
			if int(r) < nlocal && s.Binding != Unset && !sameLocal(s.Type, f.Locals[r]) {
				t.Errorf("%s: %d reads local %s as %s, its type is %s", f.QualName, pc, co.LocalsPlusNames[r], s.Type, f.Locals[r])
			}
		}
		for r := 0; r < nlocal; r++ {
			if s := ti.In[r]; s.Binding != Unset && !sameLocal(s.Type, f.Locals[r]) {
				t.Errorf("%s: %d: local %s is %s, its type is %s", f.QualName, pc, co.LocalsPlusNames[r], s.Type, f.Locals[r])
			}
		}
		if len(ti.Stops) > 0 {
			for _, r := range append(append([]int32(nil), ti.Live...), ti.LiveAfter...) {
				if ti.In[r].Binding != Set && !saved[r] {
					t.Errorf("%s: %d: live temporary r%d at a stop is %s", f.QualName, pc, r, ti.In[r].Binding)
				}
			}
		}
		after := false
		for _, s := range ti.Stops {
			if s.After() {
				after = true
			} else if after {
				t.Errorf("%s: %d: stop %s after an after-call stop", f.QualName, pc, s)
			}
		}
		switch in.Op {
		case bytecode.OpCall, bytecode.OpCallKw:
			if ti.info.Class == opGeneric && ti.rule == nil {
				break
			}
			if ti.Call == nil {
				t.Fatalf("%s: %d: Call without a target", f.QualName, pc)
			}
			if ti.Call.explicit() != int(in.C) {
				t.Errorf("%s: %d: %d argument types for %d arguments", f.QualName, pc, len(ti.Call.Args), in.C)
			}
			if ti.Call.Kind == CallMethod || ti.Call.Kind == CallNew && ti.Call.ref != nil {
				first := *ti.Call
				first.Others = nil
				calls := []Call{first}
				for _, o := range ti.Call.Others {
					first.Name, first.Func, first.Params = o.Name, o.Func, o.Params
					calls = append(calls, first)
				}
				for i := range calls {
					if calls[i].Func == nil || !checkArgs(t, &calls[i]) {
						t.Errorf("%s: %d: call of the method %s: callee %v", f.QualName, pc, calls[i].Name, calls[i].Func)
					}
				}
			}
			if ti.Call.Kind == CallFunc {
				if ti.Call.Func == nil || ti.Call.Func.QualName != ti.Call.Name || !checkArgs(t, ti.Call) {
					t.Errorf("%s: %d: call of %s: callee %v", f.QualName, pc, ti.Call.Name, ti.Call.Func)
				}
				if !ti.Call.Result.Equal(ti.Call.Func.Return) {
					t.Errorf("%s: %d: result %s, callee returns %s", f.QualName, pc, ti.Call.Result, ti.Call.Func.Return)
				}
				stops := callStops
				if slices.ContainsFunc(ti.Call.Params, func(s ArgSource) bool { return s.Kind == SourceDefault || s.Kind == SourceKwDefault }) {
					stops = slices.Insert(slices.Clone(callStops), 1, StopDefault)
				}
				if testsArgument(ti.Call) {
					stops = slices.Insert(slices.Clone(stops), len(stops)-len(callStops)+1, StopArgument)
				}
				if !slices.Equal(ti.Stops, stops) {
					t.Errorf("%s: %d: call stops %v, want %v", f.QualName, pc, ti.Stops, stops)
				}
				if !slices.Contains(f.Callees, ti.Call.Name) {
					t.Errorf("%s: %d: %s not in the callees %v", f.QualName, pc, ti.Call.Name, f.Callees)
				}
			}
		case bytecode.OpLoadGlobal:
			stops := []StopKind{StopGlobal}
			if ti.Global != nil && ti.Global.Name == "super" {
				stops = append(stops, StopMethod)
			}
			if ti.Global != nil && ti.Global.Kind == GlobalVar && !ti.Result.Kind.IsAny() {
				stops = append(stops, StopGlobalType)
			}
			if ti.Global == nil || !slices.Equal(ti.Stops, stops) {
				t.Errorf("%s: %d: LoadGlobal %v stops %v", f.QualName, pc, ti.Global, ti.Stops)
			} else if i := slices.IndexFunc(f.Globals, func(g Global) bool { return g.Name == ti.Global.Name }); i < 0 || ti.Global != &f.Globals[i] {
				t.Errorf("%s: %d: global %s not in the function's globals", f.QualName, pc, ti.Global.Name)
			}
		}
	}
}

// TestAcceptedFoldedConstants: an operation of constants whose result is
// outside int64 stops where the folded constant is loaded, and the types go
// on after it. The literal itself is not accepted (TestRejected).
func TestAcceptedFoldedConstants(t *testing.T) {
	rep := mustPickTyped(t, `
def f(a: int) -> int:
    if a > 5:
        return a & ((1 << 64) - 1)
    if a > 4:
        return a + (-(2 ** 63) - 1)
    return a + (-(2 ** 63)) + (2 ** 63 - 1)
def g(a: int) -> int:
    return f(a) + 1
def h(a: int) -> int:
    if a > 5:
        return a & ((1 << 64) - 1)
    return a & 18446744073709551615
`)
	f := accepted(t, rep, "f", "(a: int) -> int")
	wantStops(t, f, bytecode.OpLoadConst, 4, StopIntOverflow)
	wantStops(t, f, bytecode.OpLoadConst, 6, StopIntOverflow)
	wantStops(t, f, bytecode.OpLoadConst, 7)
	accepted(t, rep, "g", "(a: int) -> int")
	if v := rep.Verdict("h"); v == nil || v.Accepted || v.Reason != ReasonConst {
		t.Errorf("h, with a literal outside int64: %v", v)
	}
}

func TestAcceptedFib(t *testing.T) {
	rep := mustPick(t, `
def fib(n: int) -> int:
    if n < 2:
        return n
    return fib(n - 1) + fib(n - 2)
`)
	f := accepted(t, rep, "fib", "(n: int) -> int")
	wantStops(t, f, bytecode.OpLt, 3)
	wantStops(t, f, bytecode.OpSubtract, 5, StopIntOverflow)
	wantStops(t, f, bytecode.OpAdd, 5, StopIntOverflow)
	wantStops(t, f, bytecode.OpLoadGlobal, 5, StopGlobal)
	wantStops(t, f, bytecode.OpCall, 5, callStops...)
	for _, pc := range instrs(f, bytecode.OpCall, 5) {
		if c := f.Instrs[pc].Call; c.Func != f || !c.Result.Equal(TypeInt) {
			t.Errorf("call %d: %+v", pc, c)
		}
	}
	if len(f.Globals) != 1 || f.Globals[0].Name != "fib" || f.Globals[0].Kind != GlobalFunc || f.Globals[0].Func != f {
		t.Errorf("globals %+v", f.Globals)
	}
	if !slices.Equal(f.Callees, []string{"fib"}) {
		t.Errorf("callees %v", f.Callees)
	}
	wantLocals(t, f, map[string]Type{"n": TypeInt})
}

func TestAcceptedFloatLoop(t *testing.T) {
	rep := mustPick(t, `
def total(n: int) -> float:
    s = 0.0
    for i in range(n):
        s += i * 0.5
    return s
`)
	f := accepted(t, rep, "total", "(n: int) -> float")
	wantLocals(t, f, map[string]Type{"n": TypeInt, "s": TypeFloat, "i": TypeInt})
	wantStops(t, f, bytecode.OpCall, 4, StopPendingLocals, StopPendingBreaker)
	wantStops(t, f, bytecode.OpGetIter, 4, StopLongRange)
	wantStops(t, f, bytecode.OpForIter, 4)
	// An int times a constant is no NaN; s and the product may be two.
	wantStops(t, f, bytecode.OpMultiply, 5)
	wantStops(t, f, bytecode.OpInplaceAdd, 5, StopNaN)
	wantStops(t, f, bytecode.OpJumpBackward, 5, StopPendingLocals, StopPendingBreaker)
	call := f.Instrs[instrs(f, bytecode.OpCall, 4)[0]].Call
	if call.Kind != CallBuiltin || call.Name != "range" || call.Result.Kind != KindRange {
		t.Errorf("range call %+v", call)
	}
	if len(f.Globals) != 1 || f.Globals[0].Kind != GlobalBuiltin || f.Globals[0].Name != "range" {
		t.Errorf("globals %+v", f.Globals)
	}
	// The iterator is live, and of one type, at the loop's stops.
	jb := instrs(f, bytecode.OpJumpBackward, 5)[0]
	iter := f.Code.Instrs[instrs(f, bytecode.OpForIter, 4)[0]].B
	if !slices.Contains(f.Instrs[jb].Live, iter) || f.Instrs[jb].In[iter].Type.Kind != KindRangeIter {
		t.Errorf("JumpBackward: live %v, iterator r%d %v", f.Instrs[jb].Live, iter, f.Instrs[jb].In[iter])
	}
}

func TestAcceptedWhile(t *testing.T) {
	rep := mustPick(t, `
def count(n: int) -> int:
    i = 0
    k = 0
    while i < n:
        k += i
        i += 1
    return k

def first_square_above(n: int) -> int:
    i = 0
    while True:
        if i * i > n:
            break
        i += 1
    return i

def halve(x: float) -> float:
    while x > 1.0:
        x /= 2.0
    else:
        x = -x
    return x
`)
	f := accepted(t, rep, "count", "(n: int) -> int")
	wantStops(t, f, bytecode.OpInplaceAdd, 6, StopIntOverflow)
	wantStops(t, f, bytecode.OpInplaceAdd, 7, StopIntOverflow)
	wantStops(t, f, bytecode.OpJumpBackward, 7, StopPendingLocals, StopPendingBreaker)
	wantLocals(t, f, map[string]Type{"i": TypeInt, "k": TypeInt})
	f = accepted(t, rep, "first_square_above", "(n: int) -> int")
	wantStops(t, f, bytecode.OpMultiply, 13, StopIntOverflow)
	f = accepted(t, rep, "halve", "(x: float) -> float")
	wantStops(t, f, bytecode.OpInplaceTrueDivide, 20, StopZeroDivisor)
	wantStops(t, f, bytecode.OpNegative, 22)
}

func TestAcceptedComparisons(t *testing.T) {
	rep := mustPick(t, `
def ordered(a: int, b: int, c: int) -> bool:
    return a < b < c

def between(a: int, x: float, b: int) -> bool:
    return a <= x < b

def same(a: bool, b: int, x: float) -> bool:
    return a == b != x

def nothing(a: int) -> bool:
    return a is None or a == None
`)
	accepted(t, rep, "ordered", "(a: int, b: int, c: int) -> bool")
	accepted(t, rep, "between", "(a: int, x: float, b: int) -> bool")
	accepted(t, rep, "same", "(a: bool, b: int, x: float) -> bool")
	accepted(t, rep, "nothing", "(a: int) -> bool")
}

func TestAcceptedAndOr(t *testing.T) {
	rep := mustPick(t, `
def both(a: int, b: int) -> int:
    return a and b

def either(x: float, y: float) -> float:
    return x or y

def neither(a: bool, b: bool) -> bool:
    return not (a or b)

def pick(c: bool, a: int, b: int) -> int:
    return a if c else b
`)
	accepted(t, rep, "both", "(a: int, b: int) -> int")
	accepted(t, rep, "either", "(x: float, y: float) -> float")
	accepted(t, rep, "neither", "(a: bool, b: bool) -> bool")
	accepted(t, rep, "pick", "(c: bool, a: int, b: int) -> int")
}

func TestAcceptedMath(t *testing.T) {
	rep := mustPick(t, `
import math

def hyp(x: float, y: float) -> float:
    return math.sqrt(x * x + y * y)

def wave(t: float) -> float:
    return math.sin(t) + math.sqrt(t)

def root(n: int) -> float:
    return math.sqrt(n)

def steps(x: float, n: int) -> int:
    return math.floor(x) + math.ceil(n)
`)
	f := accepted(t, rep, "hyp", "(x: float, y: float) -> float")
	wantStops(t, f, bytecode.OpLoadGlobal, 5, StopGlobal)
	wantStops(t, f, bytecode.OpLoadMethod, 5, StopGlobal)
	wantStops(t, f, bytecode.OpCall, 5, StopMathError, StopPendingLocals, StopPendingBreaker)
	wantStops(t, f, bytecode.OpMultiply, 5, StopNaN)
	wantStops(t, f, bytecode.OpAdd, 5, StopNaN)
	if len(f.Globals) != 1 || f.Globals[0].Kind != GlobalMath || !slices.Equal(f.Globals[0].Attrs, []string{"sqrt"}) {
		t.Errorf("globals %+v", f.Globals)
	}
	f = accepted(t, rep, "wave", "(t: float) -> float")
	if len(f.Globals) != 1 || !slices.Equal(f.Globals[0].Attrs, []string{"sin", "sqrt"}) {
		t.Errorf("globals %+v", f.Globals)
	}
	for _, pc := range instrs(f, bytecode.OpCall, 8) {
		if c := f.Instrs[pc].Call; c.Kind != CallMath || !c.Result.Equal(TypeFloat) || !sameTypes(c.Args, []Type{TypeFloat}) {
			t.Errorf("call %d: %+v", pc, c)
		}
	}
	accepted(t, rep, "root", "(n: int) -> float")
	f = accepted(t, rep, "steps", "(x: float, n: int) -> int")
	pcs := instrs(f, bytecode.OpCall, 14)
	if len(pcs) != 2 || !slices.Equal(f.Instrs[pcs[0]].Stops, []StopKind{StopIntConversion, StopPendingLocals, StopPendingBreaker}) ||
		!slices.Equal(f.Instrs[pcs[1]].Stops, []StopKind{StopCRecursion, StopPendingLocals, StopPendingBreaker}) {
		t.Errorf("floor(float), ceil(int) stops:\n%s", f.Dump())
	}
}

func TestAcceptedMutualRecursion(t *testing.T) {
	rep := mustPick(t, `
def is_even(n: int) -> bool:
    if n == 0:
        return True
    return is_odd(n - 1)

def is_odd(n: int) -> bool:
    if n == 0:
        return False
    return is_even(n - 1)

def power(n: int):
    if n > 0:
        return power(n - 1) * 2.0
    return 1.0
`)
	even := accepted(t, rep, "is_even", "(n: int) -> bool")
	odd := accepted(t, rep, "is_odd", "(n: int) -> bool")
	if !slices.Equal(even.Callees, []string{"is_odd"}) || !slices.Equal(odd.Callees, []string{"is_even"}) {
		t.Errorf("callees %v %v", even.Callees, odd.Callees)
	}
	if c := even.Instrs[instrs(even, bytecode.OpCall, 5)[0]].Call; c.Func != odd {
		t.Errorf("is_even calls %v", c.Func)
	}
	// The return type comes from the fixed point: the recursive call's
	// result is float once the base case is known.
	f := accepted(t, rep, "power", "(n: int) -> float")
	wantStops(t, f, bytecode.OpMultiply, 14)
}

func TestAcceptedCall(t *testing.T) {
	rep := mustPick(t, `
def sq(x: float) -> float:
    return x * x

def norm2(a: float, b: float) -> float:
    return sq(a) + sq(b)

def caller(n: int) -> int:
    return later(n) + 1

def later(n: int) -> int:
    return n * 2
`)
	sq := accepted(t, rep, "sq", "(x: float) -> float")
	f := accepted(t, rep, "norm2", "(a: float, b: float) -> float")
	pcs := instrs(f, bytecode.OpCall, 6)
	if len(pcs) != 2 {
		t.Fatalf("calls %v", pcs)
	}
	for _, pc := range pcs {
		c := f.Instrs[pc].Call
		if c.Kind != CallFunc || c.Func != sq || !c.Result.Equal(TypeFloat) || !sameTypes(c.Args, []Type{TypeFloat}) {
			t.Errorf("call %d: %+v", pc, c)
		}
	}
	wantStops(t, f, bytecode.OpAdd, 6, StopNaN)
	// The calls of compiled code have no pending check.
	for _, pc := range pcs {
		if slices.Contains(f.Instrs[pc].Stops, StopPendingLocals) {
			t.Errorf("call %d: stops %v", pc, f.Instrs[pc].Stops)
		}
	}
	// The stop after the first call writes back its live result.
	if after := f.Instrs[pcs[1]].LiveAfter; len(after) != 1 || !f.Instrs[pcs[1]].In[after[0]].Equal(Slot{TypeFloat, Set}) {
		t.Errorf("live after the second call: %v", after)
	}
	f = accepted(t, rep, "caller", "(n: int) -> int")
	if !slices.Equal(f.Callees, []string{"later"}) {
		t.Errorf("callees %v", f.Callees)
	}
}

func TestAcceptedNeverReturns(t *testing.T) {
	rep := mustPick(t, `
def spin(n: int) -> int:
    while True:
        n += 1

def uses_spin(n: int) -> int:
    x = spin(n)
    return x + 1

def unbound(n: int) -> int:
    if False:
        y = 1
    return y
`)
	accepted(t, rep, "spin", "(n: int) -> never")
	f := accepted(t, rep, "uses_spin", "(n: int) -> never")
	call := instrs(f, bytecode.OpCall, 7)[0]
	if f.Instrs[call].Call.Result.Kind != KindNever || f.Instrs[call+1].Reachable {
		t.Errorf("after a call that never returns:\n%s", f.Dump())
	}
	wantLocals(t, f, map[string]Type{"x": {}})
	// y is unbound on every path: the CheckFast always stops.
	f = accepted(t, rep, "unbound", "(n: int) -> never")
	wantStops(t, f, bytecode.OpCheckFast, 13, StopUnbound)
}

func TestAcceptedBuiltins(t *testing.T) {
	rep := mustPick(t, `
def clamp(a: int, lo: int, hi: int) -> int:
    return max(lo, min(a, hi))

def conv(a: int, x: float, b: bool) -> float:
    return float(a) + int(x) + abs(a) + abs(x) + int(b) + bool(x)

def clampf(a: float, lo: float, hi: float) -> float:
    return max(lo, min(a, hi))
`)
	f := accepted(t, rep, "clamp", "(a: int, lo: int, hi: int) -> int")
	wantStops(t, f, bytecode.OpCall, 3, StopPendingLocals, StopPendingBreaker)
	f = accepted(t, rep, "clampf", "(a: float, lo: float, hi: float) -> float")
	wantStops(t, f, bytecode.OpCall, 9, StopCRecursion, StopPendingLocals, StopPendingBreaker)
	f = accepted(t, rep, "conv", "(a: int, x: float, b: bool) -> float")
	var stops [][]StopKind
	for _, pc := range instrs(f, bytecode.OpCall, 6) {
		stops = append(stops, f.Instrs[pc].Stops)
	}
	want := [][]StopKind{
		{StopPendingLocals, StopPendingBreaker},
		{StopIntConversion, StopPendingLocals, StopPendingBreaker},
		{StopIntOverflow, StopPendingLocals, StopPendingBreaker},
		{StopPendingLocals, StopPendingBreaker},
		{StopPendingLocals, StopPendingBreaker},
		{StopPendingLocals, StopPendingBreaker},
	}
	if len(stops) != len(want) {
		t.Fatalf("calls: %v", stops)
	}
	for i := range want {
		if !slices.Equal(stops[i], want[i]) {
			t.Errorf("call %d: stops %v, want %v", i, stops[i], want[i])
		}
	}
}

// TestAcceptedGlobals checks the types and the stops of the variables of the
// module.
func TestAcceptedGlobals(t *testing.T) {
	rep := mustPick(t, `
import math
from math import tau
N = 3
LAST = None
count = 0
name = "a"
sum = 1.5

def f(n: int) -> int:
    return n * N

def g(x: float) -> float:
    return x * math.pi + tau + sum

def h(n: int) -> int:
    global count, name
    count += n
    return count

def last(n: int):
    global LAST
    LAST = n
    return LAST

def other():
    global name
    name = 2
    return name
`)
	load := []StopKind{StopGlobal, StopGlobalType}
	f := accepted(t, rep, "f", "(n: int) -> int")
	wantStops(t, f, bytecode.OpLoadGlobal, 11, load...)
	if len(f.Globals) != 1 || f.Globals[0].Name != "N" || f.Globals[0].Kind != GlobalVar {
		t.Errorf("globals %+v", f.Globals)
	}
	g := accepted(t, rep, "g", "(x: float) -> float")
	wantStops(t, g, bytecode.OpLoadAttr, 14, StopGlobal, StopGlobalType)
	h := accepted(t, rep, "h", "(n: int) -> int")
	wantStops(t, h, bytecode.OpStoreGlobal, 18, StopGlobal)
	accepted(t, rep, "last", "(n: int) -> int | None")
	accepted(t, rep, "other", "() -> object")
}

// TestAcceptedLists checks the types and stops of the operations on lists
// and tuples: the annotations, the reads and stores, len, iteration,
// unpacking, displays, and calls that pass and return them.
func TestAcceptedLists(t *testing.T) {
	rep := mustPick(t, `
def get(xs: list[int], t: tuple[float, ...], i: int) -> float:
    return xs[i] + t[i]

def store(xs: list[bool], i: int, x: float) -> int:
    xs[i] = x
    return len(xs)

def loop(xs: list[float], t: tuple[bool, bool, bool]) -> float:
    s = 0.0
    for x in xs:
        s += x
    for b in t:
        if b:
            s += 1.0
    return s

def unpack(t: tuple[int, int]) -> int:
    a, b = t
    return a - b

def build(a: int, b: int):
    return (a > b, a < b)

def make(a: int, b: int):
    return [a, b]

def call(a: int) -> float:
    xs = make(a, a)
    return xs[0] + get(xs, (a * 0.5,), 0)
`)
	f := accepted(t, rep, "get", "(xs: list[int], t: tuple[float, ...], i: int) -> float")
	wantStops(t, f, bytecode.OpGetItem, 3, StopIndex, StopItemType)
	f = accepted(t, rep, "store", "(xs: list[bool], i: int, x: float) -> int")
	wantStops(t, f, bytecode.OpStoreItem, 6, StopIndex)
	wantStops(t, f, bytecode.OpCall, 7) // len: CALL_LEN has no check of the eval breaker
	f = accepted(t, rep, "loop", "(xs: list[float], t: tuple[bool, bool, bool]) -> float")
	wantStops(t, f, bytecode.OpGetIter, 11)
	wantStops(t, f, bytecode.OpForIter, 11, StopItemType)
	wantStops(t, f, bytecode.OpForIter, 13, StopItemType)
	for _, pc := range instrs(f, bytecode.OpForIter, 11) {
		if r := f.Instrs[pc].Result; !r.Equal(TypeFloat) {
			t.Errorf("the ForIter of a list[float] gives %s", r)
		}
		it := f.Instrs[pc].In[f.Code.Instrs[pc].B].Type
		if !it.Equal(Type{Kind: KindListIter, Elem: &TypeFloat}) {
			t.Errorf("the ForIter of a list[float] reads %s", it)
		}
	}
	f = accepted(t, rep, "unpack", "(t: tuple[int, int]) -> int")
	wantStops(t, f, bytecode.OpUnpackSequence, 19, StopUnpackLength, StopItemType)
	f = accepted(t, rep, "build", "(a: int, b: int) -> tuple[bool, bool]")
	wantStops(t, f, bytecode.OpBuildTuple, 23)
	f = accepted(t, rep, "make", "(a: int, b: int) -> list[int]")
	wantStops(t, f, bytecode.OpBuildList, 26)
	f = accepted(t, rep, "call", "(a: int) -> float")
	wantLocals(t, f, map[string]Type{"xs": ListOf(TypeInt)})
}

// TestAcceptedContainers checks what the analysis knows of the items of the
// containers that the code makes, and the stops of the operations.
func TestAcceptedContainers(t *testing.T) {
	rep := mustPick(t, `
def grown(n: int):
    xs = []
    for i in range(n):
        xs.append(i)
    return xs

def rows(n: int):
    rows = []
    for i in range(n):
        row = []
        for j in range(n):
            row.append(i * 0.5)
        rows.append(row)
    return rows[0][0]

def aliased(n: int) -> int:
    xs = []
    ys = xs
    ys.append(n)
    return xs[0]

def nothing(n: int):
    xs = []
    return xs[n]

def two(c: bool, n: int):
    xs = [n]
    if c:
        xs = [1.5]
    return xs[0]

def rejoined(c: bool, n: int):
    a = []
    b = []
    xs = a
    if c:
        xs = b
    xs.append(n)
    return a[0], b[0]

def apart(n: int):
    a, b = [n], [0.5]
    for x in a:
        n += x
    for x in b:
        n += 1
    return n

def filled(d: dict[int, list[int]]):
    d = {}
    d[1] = []
    d[1].append(2)
    return d

def fill(xs: list[int], n: int) -> None:
    xs[0] = n

def calls(n: int):
    xs = []
    fill(xs, n)
    return xs[0]

def ops(xs: list[int], ys: list[int], d: dict[int, float], s: set[int], t: tuple[int, ...], n: int):
    if xs and not ys and bool(d) and len(s) > 1:
        del xs[0]
    k = xs == ys or n in xs or n in d or n not in s or n in (1, 2)
    d[n] = 0.5
    x = d[n]
    del d[n]
    zs = (xs + ys) * 2
    zs += t
    zs *= 2
    zs[1:n] = xs[n:]
    return zs, t[::-1], xs[:2], [*xs, n], {*s, n}, {**d, n: 1.5}, k, x

def methods(xs: list[int], d: dict[int, float], s: set[int], n: int):
    xs.insert(0, n)
    xs.extend((n, n))
    xs.remove(n)
    xs.reverse()
    xs.sort()
    a = xs.pop() + xs.pop(0) + xs.index(n) + xs.count(n)
    ys = xs.copy()
    xs.clear()
    x = d.setdefault(n, 0.5) + d.pop(n) + d.pop(n, 0.5) + d.get(n, 0.5)
    e = d.copy()
    e.update(d)
    d.clear()
    s.add(n)
    s.discard(n)
    s.remove(n)
    s.update(ys)
    r = s.copy()
    s.clear()
    return a, ys, x, d.get(n), e, r, (n, n).index(n)
`)
	accepted(t, rep, "grown", "(n: int) -> list[int]")
	f := accepted(t, rep, "rows", "(n: int) -> float")
	wantLocals(t, f, map[string]Type{"rows": ListOf(ListOf(TypeFloat)), "row": ListOf(TypeFloat)})
	accepted(t, rep, "aliased", "(n: int) -> int")
	accepted(t, rep, "nothing", "(n: int) -> object")
	f = accepted(t, rep, "two", "(c: bool, n: int) -> object")
	wantStops(t, f, bytecode.OpGetItem, 31, StopIndex)
	accepted(t, rep, "rejoined", "(c: bool, n: int) -> tuple[int, int]")
	accepted(t, rep, "apart", "(n: int) -> int")
	accepted(t, rep, "filled", "(d: dict[int, list[int]]) -> dict[int, list[int]]")
	accepted(t, rep, "calls", "(n: int) -> int")
	f = accepted(t, rep, "ops", "(xs: list[int], ys: list[int], d: dict[int, float], s: set[int], t: tuple[int, ...], n: int) -> "+
		"tuple[list[int], tuple[int, ...], list[int], list[int], set[int], dict[int, float], bool, float]")
	for op, want := range map[bytecode.Op][]StopKind{
		bytecode.OpStoreItem: {StopKey}, bytecode.OpStoreSlice: {StopContainer}, bytecode.OpAdd: {StopContainer},
		bytecode.OpMultiply: {StopContainer}, bytecode.OpInplaceAdd: {StopContainer}, bytecode.OpInplaceMultiply: {StopContainer},
		bytecode.OpEq: {StopContainer}, bytecode.OpNotIn: {StopKey}, bytecode.OpBuildSet: {StopKey}, bytecode.OpListExtend: {StopContainer},
	} {
		for pc, in := range f.Code.Instrs {
			if in.Op == op && !slices.Equal(f.Instrs[pc].Stops, want) {
				t.Errorf("ops: %s has the stops %v, want %v", op, f.Instrs[pc].Stops, want)
			}
		}
	}
	accepted(t, rep, "methods", "(xs: list[int], d: dict[int, float], s: set[int], n: int) -> "+
		"tuple[int, list[int], float, float | None, dict[int, float], set[int], int]")
}

// TestCRecursionStops checks the comparisons that have StopCRecursion: those
// with a bool or None operand, not those of ints and floats, and not the
// identity test of two bools.
func TestCRecursionStops(t *testing.T) {
	rep := mustPick(t, `
def cmps(a: int, b: int, x: float, y: float, p: bool, q: bool) -> int:
    k = 0
    if a < b:
        k = 1
    if x < y:
        k = 2
    if a < x:
        k = 3
    if y >= b:
        k = 4
    if p == q:
        k = 5
    if p < a:
        k = 6
    if x != p:
        k = 7
    if a == None:
        k = 8
    if p is q:
        k = 9
    return k
`)
	f := accepted(t, rep, "cmps", "(a: int, b: int, x: float, y: float, p: bool, q: bool) -> int")
	var got []bool
	for pc, in := range f.Instrs {
		switch f.Code.Instrs[pc].Op {
		case bytecode.OpLt, bytecode.OpLe, bytecode.OpGt, bytecode.OpGe, bytecode.OpEq, bytecode.OpNe, bytecode.OpIs, bytecode.OpIsNot:
			if !in.Reachable {
				continue
			}
			got = append(got, slices.Equal(in.Stops, []StopKind{StopCRecursion}))
			if len(in.Stops) != 0 && !slices.Equal(in.Stops, []StopKind{StopCRecursion}) {
				t.Errorf("instruction %d has stops %v", pc, in.Stops)
			}
		}
	}
	want := []bool{false, false, false, false, true, true, true, true, false}
	if !slices.Equal(got, want) {
		t.Errorf("StopCRecursion of the comparisons %v, want %v:\n%s", got, want, f.Dump())
	}
}

func TestAcceptedDocstringPosonlyReturnAnnotation(t *testing.T) {
	rep := mustPick(t, `
def doc(a: int, /, b: int) -> float:
    "The return annotation is not checked: the type comes from the returns."
    return a + b
`)
	accepted(t, rep, "doc", "(a: int, b: int) -> int")
}

func TestStops(t *testing.T) {
	rep := mustPick(t, `
import math

def floordiv(a: int, b: int) -> int:
    return a // b

def add(a: int, b: int, x: float, y: float) -> float:
    return (a + b) + (x + y)

def power(a: int, b: int, x: float, y: float) -> float:
    return a ** b + x ** y

def root(x: float) -> float:
    return math.sqrt(x)

def last(n: int) -> int:
    for i in range(n):
        v = i
    return v

def div(a: int, b: int, x: float, y: float) -> float:
    return a / b + x / y + x % y + a % b

def shifts(a: int, b: int) -> int:
    return (a << b) + (a >> b) - (-a)

def ranges(a: int, b: int, c: int) -> int:
    k = 0
    for i in range(a, b, c):
        k = i
    return k
`)
	f := accepted(t, rep, "floordiv", "(a: int, b: int) -> int")
	wantStops(t, f, bytecode.OpFloorDivide, 5, StopZeroDivisor, StopIntOverflow)

	f = accepted(t, rep, "add", "(a: int, b: int, x: float, y: float) -> float")
	pcs := instrs(f, bytecode.OpAdd, 8)
	if len(pcs) != 3 || !slices.Equal(f.Instrs[pcs[0]].Stops, []StopKind{StopIntOverflow}) ||
		!slices.Equal(f.Instrs[pcs[1]].Stops, []StopKind{StopNaN}) || len(f.Instrs[pcs[2]].Stops) != 0 {
		t.Errorf("add stops:\n%s", f.Dump())
	}

	f = accepted(t, rep, "power", "(a: int, b: int, x: float, y: float) -> float")
	pcs = instrs(f, bytecode.OpPower, 11)
	if len(pcs) != 2 || !slices.Equal(f.Instrs[pcs[0]].Stops, []StopKind{StopNegativeExponent, StopIntOverflow}) ||
		!slices.Equal(f.Instrs[pcs[1]].Stops, []StopKind{StopNaN, StopFloatPow}) {
		t.Errorf("power stops:\n%s", f.Dump())
	}
	if r := f.Instrs[pcs[0]].Result; !r.Equal(TypeInt) {
		t.Errorf("int ** int on the compiled path: %s", r)
	}

	f = accepted(t, rep, "root", "(x: float) -> float")
	wantStops(t, f, bytecode.OpCall, 14, StopMathError, StopPendingLocals, StopPendingBreaker)

	// v is bound only in the loop: read after it, it may be unbound.
	f = accepted(t, rep, "last", "(n: int) -> int")
	wantStops(t, f, bytecode.OpCheckFast, 19, StopUnbound)
	pc := instrs(f, bytecode.OpCheckFast, 19)[0]
	v := slices.Index(f.Code.LocalsPlusNames, "v")
	if s := f.Instrs[pc].In[v]; !s.Equal(Slot{TypeInt, MaybeSet}) {
		t.Errorf("v before the CheckFast: %+v", s)
	}
	if s := f.Instrs[pc+1].In[v]; !s.Equal(Slot{TypeInt, Set}) {
		t.Errorf("v after the CheckFast: %+v", s)
	}

	f = accepted(t, rep, "div", "(a: int, b: int, x: float, y: float) -> float")
	pcs = instrs(f, bytecode.OpTrueDivide, 22)
	if len(pcs) != 2 || !slices.Equal(f.Instrs[pcs[0]].Stops, []StopKind{StopZeroDivisor, StopWideDivide}) ||
		!slices.Equal(f.Instrs[pcs[1]].Stops, []StopKind{StopZeroDivisor, StopNaN}) {
		t.Errorf("true divide stops:\n%s", f.Dump())
	}
	pcs = instrs(f, bytecode.OpRemainder, 22)
	if len(pcs) != 2 || !slices.Equal(f.Instrs[pcs[0]].Stops, []StopKind{StopZeroDivisor, StopNaN}) ||
		!slices.Equal(f.Instrs[pcs[1]].Stops, []StopKind{StopZeroDivisor}) {
		t.Errorf("remainder stops:\n%s", f.Dump())
	}

	f = accepted(t, rep, "shifts", "(a: int, b: int) -> int")
	wantStops(t, f, bytecode.OpLshift, 25, StopNegativeShift, StopIntOverflow)
	wantStops(t, f, bytecode.OpRshift, 25, StopNegativeShift)
	wantStops(t, f, bytecode.OpNegative, 25, StopIntOverflow)

	f = accepted(t, rep, "ranges", "(a: int, b: int, c: int) -> int")
	wantStops(t, f, bytecode.OpCall, 29, StopRangeZeroStep, StopPendingLocals, StopPendingBreaker)
	wantStops(t, f, bytecode.OpGetIter, 29, StopLongRange)
}

// TestRaises: what only leads to an exception, and what handles one, is no
// reason against a function, and the compiled code stops where it begins.
func TestRaises(t *testing.T) {
	rep := mustPick(t, `
def check(n: int, lo: int) -> int:
    if n < lo:
        raise ValueError(f"{n} is less than {lo!r}")
    assert n != 3, "three"
    return n - lo

def caught(a: int, b: int) -> int:
    try:
        q = a // b
    except ZeroDivisionError as e:
        print(e)
        return -1
    finally:
        a = 0
    return q

def other(a: int, b: int):
    try:
        return a // b
    except ZeroDivisionError:
        return "none"

def in_loop(n: int) -> int:
    k = 0
    for i in range(n):
        try:
            if i == 5:
                raise KeyError(i)
        except KeyError:
            k = "x"
        k += i
    return k

def fail(n: int) -> int:
    raise ValueError(n)

def calls(n: int) -> int:
    if n > 5:
        n = fail(n)
    return n

def always(n: int) -> int:
    n = fail(n)
    return n

def forever(n: int) -> int:
    while True:
        n += 1
        if n > 5:
            raise StopIteration(n)

def two_ways(n: int, x: float) -> int:
    if n > 5:
        k = n
    elif x > 2.0:
        k = n + 1
    else:
        return n
    raise ValueError(k)
`)
	wantRaises := func(f *Function, lines ...int) {
		t.Helper()
		var got []int
		for pc := range f.Instrs {
			if slices.Contains(f.Instrs[pc].Stops, StopRaise) {
				got = append(got, int(f.Code.Positions[pc].Line))
			}
		}
		if !slices.Equal(got, lines) {
			t.Errorf("%s: stops at paths that raise on the lines %v, want %v\n%s", f.QualName, got, lines, f.Dump())
		}
	}
	f := accepted(t, rep, "check", "(n: int, lo: int) -> int")
	wantRaises(f, 4, 5)
	if !f.Frameless {
		t.Errorf("check has a frame")
	}
	// The handler's own types and returns are not the function's.
	f = accepted(t, rep, "caught", "(a: int, b: int) -> int")
	wantRaises(f)
	wantStops(t, f, bytecode.OpFloorDivide, 10, StopZeroDivisor, StopIntOverflow)
	accepted(t, rep, "other", "(a: int, b: int) -> int")
	f = accepted(t, rep, "in_loop", "(n: int) -> int")
	wantRaises(f, 29)
	wantLocals(t, f, map[string]Type{"k": TypeInt})
	// A call of a function that never returns is such a path.
	rejected(t, rep, "fail", ReasonUnsupportedOp, 36)
	wantRaises(accepted(t, rep, "calls", "(n: int) -> int"), 40)
	// A function that never returns has no other path, but for its loops.
	rejected(t, rep, "always", ReasonCalleeRejected, 44)
	wantRaises(accepted(t, rep, "forever", "(n: int) -> never"), 51)
	wantRaises(accepted(t, rep, "two_ways", "(n: int, x: float) -> int"), 55, 57)
}

// TestMathImports checks the names that import functions of math.
func TestMathImports(t *testing.T) {
	rep := mustPick(t, `import math as m
from math import sqrt, floor as down

def f(x: float) -> float:
    return sqrt(x) + m.sin(x)

def g(x: float) -> int:
    return down(x)
`)
	f, g := accepted(t, rep, "f", "(x: float) -> float"), accepted(t, rep, "g", "(x: float) -> int")
	if s := rep.String(); !strings.Contains(s, "reads m.sin math.sqrt;") || !strings.Contains(s, "reads math.floor;") {
		t.Errorf("the report:\n%s", s)
	}
	for _, x := range []struct {
		f    *Function
		name string
		attr string
	}{{f, "sqrt", "sqrt"}, {g, "down", "floor"}} {
		if !slices.ContainsFunc(x.f.Globals, func(g Global) bool {
			return g.Name == x.name && g.Kind == GlobalMathFunc && slices.Equal(g.Attrs, []string{x.attr})
		}) {
			t.Errorf("%s: %s is not math.%s: %+v", x.f.Name, x.name, x.attr, x.f.Globals)
		}
	}
}

// TestStarImports checks what a star import leaves known: the guards of the
// compiled code notice when it binds one of these names. Another name is that
// of a value of which nothing is known, not of a builtin.
func TestStarImports(t *testing.T) {
	rep := mustPick(t, `import math
from os import *

class Point:
    def __init__(self, x: float):
        self.x = x

def root(x: float) -> float:
    return math.sqrt(x)

def twice(x: float) -> float:
    return root(x) * 2

def make(x: float):
    return Point(x).x, len("ab"), sep
`)
	accepted(t, rep, "root", "(x: float) -> float")
	accepted(t, rep, "twice", "(x: float) -> float")
	accepted(t, rep, "make", "(x: float) -> tuple[float, int, object]")
}

// TestAnyOperands checks the operations on values of which nothing is known.
func TestAnyOperands(t *testing.T) {
	rep := mustPick(t, `import math

def both(a, b):
    return a + b

def halves(a, n: int):
    return a / 2, n / a

def with_float(a, x: float):
    return a * x

def with_int(a):
    return a * 2

def mask(a):
    return a & 255

def shifted(a, b):
    return a >> b

def less(a, b):
    return a < b

def is_text(a) -> bool:
    return a == "x"

def is_none(a) -> bool:
    return a != None

def truth(a):
    if a:
        return not a
    return -a

def root(a, b):
    return math.sqrt(a) + math.atan2(b, 1)

def down(a):
    return math.floor(a)

def first(xs: list[float], i):
    return xs[i]

def count(n):
    k = 0
    for i in range(n):
        k += i
    return k

def sizes(a):
    return len(a) + int(a)

def number(a):
    return float(a) + abs(a)

def lowest(a, n: int):
    return min(a, n)

def doubled(x: float | None):
    if x is None:
        return 0.0
    return x * 2

def bits_of_float(x: float | None):
    return x & 1

def joined(a):
    return a + "x"

def inside(a):
    return a in "abc"

def listed(a):
    return a + [1]

def twice(x: float | None):
    return x * 2

def either(c: bool, a: int, x: float):
    return (a if c else x) * 2 * 2 * 2

K = 3
K = "a"

def times_k(n: int):
    return n * K

def inverted(a):
    return ~a
`)
	want := func(name, sig string, op bytecode.Op, line int, stops ...StopKind) {
		t.Helper()
		wantStops(t, accepted(t, rep, name, sig), op, line, stops...)
	}
	want("both", "(a: object, b: object) -> object", bytecode.OpAdd, 4, StopOperand)
	want("halves", "(a: object, n: int) -> tuple[float, float]", bytecode.OpTrueDivide, 7, StopOperand)
	want("with_float", "(a: object, x: float) -> float", bytecode.OpMultiply, 10, StopOperand, StopNaN)
	want("with_int", "(a: object) -> object", bytecode.OpMultiply, 13, StopOperand)
	want("mask", "(a: object) -> int", bytecode.OpAnd, 16, StopOperand)
	want("shifted", "(a: object, b: object) -> int", bytecode.OpRshift, 19, StopOperand, StopNegativeShift)
	want("less", "(a: object, b: object) -> bool", bytecode.OpLt, 22, StopCRecursion, StopOperand)
	want("is_text", "(a: object) -> bool", bytecode.OpEq, 25, StopCRecursion, StopOperand)
	want("is_none", "(a: object) -> bool", bytecode.OpNe, 28, StopCRecursion, StopOperand)
	want("truth", "(a: object) -> object", bytecode.OpNot, 32, StopOperand)
	want("truth", "(a: object) -> object", bytecode.OpNegative, 33, StopOperand)
	want("root", "(a: object, b: object) -> float", bytecode.OpAdd, 36, StopNaN)
	want("down", "(a: object) -> int", bytecode.OpCall, 39, StopOperand, StopCRecursion, StopIntConversion, StopPendingLocals, StopPendingBreaker)
	want("first", "(xs: list[float], i: object) -> float", bytecode.OpGetItem, 42, StopOperand, StopIndex, StopItemType)
	want("count", "(n: object) -> int", bytecode.OpCall, 46, StopOperand, StopPendingLocals, StopPendingBreaker)
	want("sizes", "(a: object) -> int", bytecode.OpAdd, 51, StopIntOverflow)
	want("number", "(a: object) -> float", bytecode.OpAdd, 54, StopOperand, StopNaN)
	want("lowest", "(a: object, n: int) -> object", bytecode.OpCall, 57, StopCRecursion, StopOperand, StopPendingLocals, StopPendingBreaker)
	want("doubled", "(x: float | None) -> float", bytecode.OpMultiply, 62) // where it is no None
	want("twice", "(x: float | None) -> float", bytecode.OpMultiply, 77, StopOperand)
	want("either", "(c: bool, a: int, x: float) -> object", bytecode.OpMultiply, 80, StopOperand)
	want("times_k", "(n: int) -> object", bytecode.OpMultiply, 86, StopOperand)
	rejected(t, rep, "bits_of_float", ReasonOperandTypes, 65)
	want("joined", "(a: object) -> str", bytecode.OpAdd, 68, StopOperand, StopStr)
	want("inside", "(a: object) -> bool", bytecode.OpIn, 71, StopOperand)
	rejected(t, rep, "listed", ReasonOperandTypes, 74)
	rejected(t, rep, "inverted", ReasonMissingAnnotation, 88)
}

// TestRejected has one module per reason. Each rejects the function f at
// the given line.
func TestRejected(t *testing.T) {
	tests := []struct {
		name   string
		src    string
		qual   string
		reason Reason
		line   int
	}{
		// The constructs that are not in v1.
		{"list-of-ranges", "def f(n: int) -> int:\n    xs = [range(n)]\n    return n\n", "f", ReasonOperandTypes, 2},
		{"list-key", "def f(xs: list[int]) -> int:\n    d = {xs: 1}\n    return 1\n", "f", ReasonOperandTypes, 2},
		{"dict-in-set", "def f(d: dict[int, int]) -> int:\n    s = {d}\n    return 1\n", "f", ReasonOperandTypes, 2},
		{"dict-by-list", "def f(d: dict[int, int], xs: list[int]) -> int:\n    return d[xs]\n", "f", ReasonContainer, 2},
		{"set-in-dict", "def f(d: dict[int, int], s: set[int]) -> bool:\n    return s in d\n", "f", ReasonContainer, 2},
		{"slice-by-float", "def f(xs: list[int], x: float) -> int:\n    ys = xs[1:x]\n    return 1\n", "f", ReasonContainer, 2},
		{"slice-of-dict", "def f(d: dict[int, int], n: int) -> int:\n    return d[1:n]\n", "f", ReasonContainer, 2},
		{"slice-store-int", "def f(xs: list[int], n: int) -> int:\n    xs[n:] = n\n    return 1\n", "f", ReasonContainer, 2},
		{"item-delete-tuple", "def f(t: tuple[int, ...]) -> int:\n    del t[0]\n    return 1\n", "f", ReasonContainer, 2},
		{"split-keyword", "def f(s: str) -> int:\n    return len(s.split(maxsplit=1))\n", "f", ReasonCallShape, 2},
		{"strip-int", "def f(s: str, n: int) -> str:\n    return s.strip(n)\n", "f", ReasonBuiltinCall, 2},
		{"encode-other", "def f(s: str) -> bytes:\n    return s.encode('utf-16')\n", "f", ReasonBuiltinCall, 2},
		{"append-two", "def f(xs: list[int]) -> int:\n    xs.append(1, 2)\n    return 1\n", "f", ReasonBuiltinCall, 2},
		{"pop-float", "def f(xs: list[int], x: float) -> int:\n    return xs.pop(x)\n", "f", ReasonBuiltinCall, 2},
		{"set-add-list", "def f(s: set[int], xs: list[int]) -> int:\n    s.add(xs)\n    return 1\n", "f", ReasonBuiltinCall, 2},
		{"list-method", "def f(xs: list[int]) -> int:\n    return xs.__len__()\n", "f", ReasonAttribute, 2},
		{"list-order-tuple", "def f(xs: list[int], t: tuple[int, ...]) -> bool:\n    return xs < t\n", "f", ReasonOperandTypes, 2},
		{"list-add-tuple", "def f(xs: list[int], t: tuple[int, ...]):\n    return xs + t\n", "f", ReasonOperandTypes, 2},
		{"dict-union", "def f(d: dict[int, int]):\n    return d | d\n", "f", ReasonOperandTypes, 2},
		{"subscript-by-float", "def f(xs: list[int], x: float) -> int:\n    return xs[x]\n", "f", ReasonContainer, 2},
		{"tuple-store", "def f(t: tuple[int, ...], i: int) -> int:\n    t[i] = 1\n    return i\n", "f", ReasonContainer, 2},
		{"unpack-int", "def f(n: int) -> int:\n    a, b = n\n    return a\n", "f", ReasonContainer, 2},
		{"len-int", "def f(n: int) -> int:\n    return len(n)\n", "f", ReasonBuiltinCall, 2},
		{"subscript", "def f(n: int) -> int:\n    return n[0]\n", "f", ReasonContainer, 2},
		{"in", "def f(n: int, m: int) -> bool:\n    return n in m\n", "f", ReasonContainer, 2},
		{"bytes", "def f(n: int) -> int:\n    s = b'x' == 'x'\n    return n\n", "f", ReasonOperandTypes, 2},
		{"f-string", "def f(n: list[int]) -> int:\n    s = f'{n}'\n    return 1\n", "f", ReasonString, 2},
		{"attribute", "def f(x: float) -> float:\n    return x.real\n", "f", ReasonAttribute, 2},
		{"method-call", "def f(x: float) -> float:\n    return x.conjugate()\n", "f", ReasonAttribute, 2},
		{"math-function-not-called", "import math\ndef f(x: float) -> float:\n    g = math.sqrt\n    return g(x)\n", "f", ReasonAttribute, 3},
		{"math-other", "import math\ndef f(x: float) -> float:\n    return math.gamma(x)\n", "f", ReasonMathAttr, 3},
		{"math-hypot", "import math\ndef f(x: float, y: float) -> float:\n    return math.hypot(x, y)\n", "f", ReasonMathAttr, 3},
		{"with", "def f(n: int) -> int:\n    with n:\n        pass\n    return n\n", "f", ReasonWith, 2},
		{"global-delete", "G = 0\ndef f(n: int) -> int:\n    global G\n    del G\n    return n\n", "f", ReasonGlobalWrite, 4},
		{"nested-def-with-type-parameters", "def f(n: int) -> int:\n    def g[T](x: T) -> T:\n        return x\n    return n\n", "f", ReasonNested, 2},
		{"nested-class-in-a-cell", "def f(n: int) -> int:\n    class K:\n        m = n\n    return n\n", "f", ReasonClass, 2},
		{"generator-expression-with-a-cell", "def f(n: int) -> int:\n    return sum(i * n for i in range(n))\n", "f", ReasonComp, 2},
		{"call-of-a-nested-generator", "def f(n: int) -> int:\n    def g():\n        yield n\n    g()\n    return n\n", "f", ReasonGenerator, 4},
		{"generator", "def f(n: int) -> int:\n    yield n\n", "f", ReasonGenerator, 1},
		{"async", "async def f(n: int) -> int:\n    return n\n", "f", ReasonAsync, 1},
		{"await", "async def f(n: int) -> int:\n    await n\n    return n\n", "f", ReasonAsync, 1},
		{"comprehension-over-a-cell", "def f(x: int) -> int:\n    g = lambda: x\n    r = [x for x in (1, 2)]\n    return g()\n", "f", ReasonComp, 3},
		{"comprehension-over-a-cell-of-a-local", "def f(n: int) -> int:\n    x = n\n    def g() -> int:\n        return x\n    r = {x: n for x in (1, 2)}\n    return x\n", "f", ReasonComp, 5},
		{"comprehension-with-a-cell", "def f(x: int) -> int:\n    r = [lambda: x for x in (1, 2)]\n    return x\n", "f", ReasonComp, 2},
		{"generator-expression", "def f(n: int) -> int:\n    s = sum(i for i in range(n))\n    return n\n", "f", ReasonComp, 2},
		{"class-statement", "def f(n: int) -> int:\n    class K:\n        pass\n    return n\n", "f", ReasonClass, 2},
		{"class-call", "class K:\n    def __new__(cls): return 1\ndef f(n: int) -> int:\n    k = K()\n    return n\n", "f", ReasonNew, 4},
		{"raise", "def f(n: int) -> int:\n    raise n\n", "f", ReasonUnsupportedOp, 2},
		{"del-local", "def f(n: int) -> int:\n    k = n\n    del k\n    return n\n", "f", ReasonUnsupportedOp, 3},
		{"import", "def f(n: int) -> int:\n    import math\n    return n\n", "f", ReasonUnsupportedOp, 2},
		// The signature.
		{"missing-annotation", "def f(n) -> int:\n    return ~n\n", "f", ReasonMissingAnnotation, 1},
		{"complex-annotation", "def f(n: complex) -> int:\n    return ~n\n", "f", ReasonAnnotation, 1},
		{"bytes-and-int", "def f(n: bytes) -> int:\n    return n + 1\n", "f", ReasonOperandTypes, 2},
		{"generic-annotation", "def f(n: list[str]) -> int:\n    return n + 1\n", "f", ReasonOperandTypes, 2},
		{"dict-annotation", "def f(n: dict[int, int]) -> int:\n    return n + 1\n", "f", ReasonOperandTypes, 2},
		{"bare-list-annotation", "def f(n: list) -> int:\n    return n + 1\n", "f", ReasonOperandTypes, 2},
		{"nested-list-annotation", "def f(n: list[list[int]]) -> int:\n    return n + 1\n", "f", ReasonOperandTypes, 2},
		{"mixed-tuple-annotation", "def f(n: tuple[int, float]) -> int:\n    return n + 1\n", "f", ReasonOperandTypes, 2},
		{"ellipsis-first-annotation", "def f(n: tuple[..., int]) -> int:\n    return ~n\n", "f", ReasonAnnotation, 1},
		{"long-ellipsis-annotation", "def f(n: tuple[int, int, ...]) -> int:\n    return ~n\n", "f", ReasonAnnotation, 1},
		{"list-two-annotation", "def f(n: list[int, int]) -> int:\n    return ~n\n", "f", ReasonAnnotation, 1},
		// The types.
		{"ifexp-two-types", "def f(c: bool, a: int, x: float) -> int:\n    return ~(a if c else x)\n", "f", ReasonOperandTypes, 2},
		{"is-ints", "def f(a: int, b: int) -> bool:\n    return a is b\n", "f", ReasonOperandTypes, 2},
		{"invert-bool", "def f(b: bool) -> int:\n    return ~b\n", "f", ReasonOperandTypes, 2},
		{"shift-float", "def f(x: float) -> float:\n    return x << 1\n", "f", ReasonOperandTypes, 2},
		{"order-none", "def f(a: int) -> bool:\n    return a < None\n", "f", ReasonOperandTypes, 2},
		{"big-int", "def f() -> int:\n    return 100000000000000000000\n", "f", ReasonConst, 2},
		{"complex", "def f() -> float:\n    x = 1j\n    return 1.0\n", "f", ReasonConst, 2},
		// The globals and the calls.
		{"call-arg-types", "def g(x: float) -> float:\n    return x\ndef f(n: int) -> float:\n    return g(n)\n", "f", ReasonCallArgs, 4},
		{"call-arg-count", "def g(x: int) -> int:\n    return x\ndef f(n: int) -> int:\n    return g(n, n)\n", "f", ReasonCallArgs, 4},
		{"call-other-keyword", "def g(x: int) -> int:\n    return x\ndef f(n: int) -> int:\n    return g(y=n)\n", "f", ReasonCallArgs, 4},
		{"call-keyword-twice", "def g(x: int) -> int:\n    return x\ndef f(n: int) -> int:\n    return g(n, x=n)\n", "f", ReasonCallArgs, 4},
		{"call-builtin-keyword", "def f(n: int) -> int:\n    return min(n, key=n)\n", "f", ReasonCallShape, 2},
		{"call-star", "def g(x: int) -> int:\n    return x\ndef f(t: tuple[int, ...]) -> int:\n    return g(*t)\n", "f", ReasonCallShape, 4},
		{"call-number", "def f(n: int) -> int:\n    return n(1)\n", "f", ReasonCallShape, 2},
		{"callee-rejected", "def g(x: int) -> int:\n    return x[0]\ndef f(n: int) -> int:\n    return g(n)\n", "f", ReasonCalleeRejected, 4},
		{"call-list-for-tuple", "def g(t: tuple[int, ...]) -> int:\n    return 1\ndef f(xs: list[int]) -> int:\n    return g(xs)\n", "f", ReasonCallArgs, 4},
		{"shadowed-builtin", "abs = None\ndef f(n: int) -> int:\n    return abs(n)\n", "f", ReasonShadowed, 3},
		{"shadowed-by-global", "def f(n: int) -> int:\n    return max(n, n)\ndef g() -> None:\n    global max\n    max = None\n", "f", ReasonShadowed, 2},
		{"shadowed-by-import", "from os import abs\ndef f(n: int) -> int:\n    return abs(n)\n", "f", ReasonShadowed, 3},
		{"builtins-rebound", "__builtins__ = {}\ndef f(n: int) -> int:\n    return abs(n)\n", "f", ReasonShadowed, 3},
		{"other-builtin", "def f(n: int) -> int:\n    return hex(n)\n", "f", ReasonGlobal, 2},
		{"builtin-three-args", "def f(a: int, b: int, x: float) -> float:\n    return min(a, b, x)\n", "f", ReasonBuiltinCall, 2},
		{"builtin-two-types", "def f(a: int, x: float) -> float:\n    return max(a, x)\n", "f", ReasonBuiltinCall, 2},
		{"range-float", "def f(x: float) -> int:\n    for i in range(x):\n        pass\n    return 1\n", "f", ReasonBuiltinCall, 2},
		{"range-not-iterated", "def f(n: int) -> int:\n    r = range(n)\n    return n\n", "f", ReasonOperandTypes, 2},
		{"star-import", "from math import *\ndef f(x: float) -> float:\n    return sqrt(x)\n", "f", ReasonCallShape, 3},
		{"math-rebound", "import math\nmath = None\ndef f(x: float) -> float:\n    return math.sqrt(x)\n", "f", ReasonMathBinding, 4},
		{"math-twice", "import math\nimport math\ndef f(x: float) -> float:\n    return math.sqrt(x)\n", "f", ReasonMathBinding, 4},
		{"math-other-module", "import cmath as math\ndef f(x: float) -> float:\n    return math.sqrt(x)\n", "f", ReasonMathBinding, 3},
		{"math-not-imported", "def f(x: float) -> float:\n    return math.sqrt(x)\n", "f", ReasonMathBinding, 2},
		{"math-global-write", "import math\ndef g() -> None:\n    global math\n    math = None\ndef f(x: float) -> float:\n    return math.sqrt(x)\n", "f", ReasonMathBinding, 6},
		{"math-alias-rebound", "import math as m\nm = None\ndef f(x: float) -> float:\n    return m.sqrt(x)\n", "f", ReasonGlobal, 4},
		{"math-alias-other", "import cmath as m\ndef f(x: float) -> float:\n    return m.sqrt(x)\n", "f", ReasonGlobal, 3},
		{"from-math-twice", "from math import sqrt\nfrom math import sqrt\ndef f(x: float) -> float:\n    return sqrt(x)\n", "f", ReasonGlobal, 4},
		{"from-math-other", "from math import perm\ndef f(x: int) -> int:\n    return perm(x)\n", "f", ReasonGlobal, 3},
		{"from-cmath", "from cmath import sqrt\ndef f(x: float) -> float:\n    return sqrt(x)\n", "f", ReasonGlobal, 3},
		{"module-variable-of-two-types", "K = 3\nK = 'a'\ndef f(n: int) -> int:\n    return n + ~K\n", "f", ReasonOperandTypes, 4},
		{"def-rebound", "def g(x: int) -> int:\n    return x\ng = None\ndef f(n: int) -> int:\n    return g(n)\n", "f", ReasonGlobalRebound, 5},
		{"def-twice", "def g(x: int) -> int:\n    return x\ndef g(x: int) -> int:\n    return -x\ndef f(n: int) -> int:\n    return g(n)\n", "f", ReasonGlobalRebound, 6},
		{"def-written-by-function", "def g(x: int) -> int:\n    return x\ndef h() -> None:\n    global g\n    g = None\ndef f(n: int) -> int:\n    return g(n)\n", "f", ReasonGlobalRebound, 7},
		{"def-deleted", "def g(x: int) -> int:\n    return x\ndel g\ndef f(n: int) -> int:\n    return g(n)\n", "f", ReasonGlobalRebound, 5},
		{"def-in-loop-variable", "def g(x: int) -> int:\n    return x\nfor g in (): pass\ndef f(n: int) -> int:\n    return g(n)\n", "f", ReasonGlobalRebound, 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rep := mustPickTyped(t, tt.src)
			rejected(t, rep, tt.qual, tt.reason, tt.line)
		})
	}
}

// TestRejectedNested checks the verdicts of every def of a module with
// defs at several depths.
func TestRejectedNested(t *testing.T) {
	rep := mustPickTyped(t, `
def outer(n: int) -> int:
    def inner(m: int) -> int:
        return m + n
    return inner(n)

class C:
    def m(self, n: int) -> int:
        return n
    class D:
        def k(self) -> None:
            pass

def top(n: int) -> int:
    return n
`)
	var got []string
	for _, v := range rep.Verdicts {
		got = append(got, v.QualName+":"+string(v.Reason))
	}
	want := []string{"outer:", "outer.<locals>.inner:", "C.m:", "C.D.k:", "top:"}
	if !slices.Equal(got, want) {
		t.Errorf("verdicts %v, want %v", got, want)
	}
	accepted(t, rep, "top", "(n: int) -> int")
}

// The construct of each accepted operation: a function whose code has the
// operation, from which the table AcceptedOps was built.
var opSamples = map[bytecode.Op]string{
	bytecode.OpNop:                "def f(a: int):\n    return a\n",
	bytecode.OpMakeFunction:       "def f(a: int):\n    def g(b: int):\n        return b\n    return g(a)\n",
	bytecode.OpLoadDeref:          "def o(a: int):\n    def f():\n        return a\n    return f\n",
	bytecode.OpStoreDeref:         "def o(a: int):\n    def f():\n        nonlocal a\n        a = 2\n    return f\n",
	bytecode.OpDeleteDeref:        "def o(a: int):\n    def f():\n        nonlocal a\n        del a\n    return f\n",
	bytecode.OpMove:               "def f(a: int):\n    b = a\n    return b\n",
	bytecode.OpLoadConst:          "def f():\n    return 1.5\n",
	bytecode.OpLoadInt:            "def f():\n    return 5\n",
	bytecode.OpLoadNone:           "def f(a: int):\n    a = a\n",
	bytecode.OpLoadCommonConstant: "def f():\n    return True\n",
	bytecode.OpLoadNull:           "def g(a: int):\n    return a\ndef f(a: int):\n    return g(a)\n",
	bytecode.OpCheckFast:          "def f(a: int):\n    if a:\n        b = 1\n    return b\n",
	bytecode.OpLoadGlobal:         "def g(a: int):\n    return a\ndef f(a: int):\n    return g(a)\n",
	bytecode.OpLoadMethod:         "import math\ndef f(x: float):\n    return math.sqrt(x)\n",
	bytecode.OpLoadAttr:           "class C:\n    x = 1\ndef f(c: C):\n    return c.x\n",
	bytecode.OpStoreAttr:          "class C:\n    x = 1\ndef f(c: C):\n    c.x = 2\n",
	bytecode.OpNegative:           "def f(a: int):\n    return -a\n",
	bytecode.OpIntrinsic1:         "def f(x: float):\n    return +x\n",
	bytecode.OpInvert:             "def f(a: int):\n    return ~a\n",
	bytecode.OpNot:                "def f(a: int):\n    return not a\n",
	bytecode.OpAdd:                "def f(a: int, b: int):\n    return a + b\n",
	bytecode.OpSubtract:           "def f(a: int, b: int):\n    return a - b\n",
	bytecode.OpMultiply:           "def f(a: int, b: int):\n    return a * b\n",
	bytecode.OpTrueDivide:         "def f(a: int, b: int):\n    return a / b\n",
	bytecode.OpFloorDivide:        "def f(a: int, b: int):\n    return a // b\n",
	bytecode.OpRemainder:          "def f(a: int, b: int):\n    return a % b\n",
	bytecode.OpPower:              "def f(a: int, b: int):\n    return a ** b\n",
	bytecode.OpLshift:             "def f(a: int, b: int):\n    return a << b\n",
	bytecode.OpRshift:             "def f(a: int, b: int):\n    return a >> b\n",
	bytecode.OpAnd:                "def f(a: int, b: int):\n    return a & b\n",
	bytecode.OpOr:                 "def f(a: int, b: int):\n    return a | b\n",
	bytecode.OpXor:                "def f(a: int, b: int):\n    return a ^ b\n",
	bytecode.OpInplaceAdd:         "def f(a: int, b: int):\n    a += b\n    return a\n",
	bytecode.OpInplaceSubtract:    "def f(a: int, b: int):\n    a -= b\n    return a\n",
	bytecode.OpInplaceMultiply:    "def f(a: int, b: int):\n    a *= b\n    return a\n",
	bytecode.OpInplaceTrueDivide:  "def f(a: float, b: float):\n    a /= b\n    return a\n",
	bytecode.OpInplaceFloorDivide: "def f(a: int, b: int):\n    a //= b\n    return a\n",
	bytecode.OpInplaceRemainder:   "def f(a: int, b: int):\n    a %= b\n    return a\n",
	bytecode.OpInplacePower:       "def f(a: int, b: int):\n    a **= b\n    return a\n",
	bytecode.OpInplaceLshift:      "def f(a: int, b: int):\n    a <<= b\n    return a\n",
	bytecode.OpInplaceRshift:      "def f(a: int, b: int):\n    a >>= b\n    return a\n",
	bytecode.OpInplaceAnd:         "def f(a: int, b: int):\n    a &= b\n    return a\n",
	bytecode.OpInplaceOr:          "def f(a: int, b: int):\n    a |= b\n    return a\n",
	bytecode.OpInplaceXor:         "def f(a: int, b: int):\n    a ^= b\n    return a\n",
	bytecode.OpLt:                 "def f(a: int, b: int, c: int):\n    return a < b < c\n",
	bytecode.OpLe:                 "def f(a: int, b: int):\n    return a <= b\n",
	bytecode.OpGt:                 "def f(a: int, b: int):\n    return a > b\n",
	bytecode.OpGe:                 "def f(a: int, b: int):\n    return a >= b\n",
	bytecode.OpEq:                 "def f(a: int, b: int):\n    return a == b\n",
	bytecode.OpNe:                 "def f(a: int, b: int):\n    return a != b\n",
	bytecode.OpIs:                 "def f(a: int):\n    return a is None\n",
	bytecode.OpIsNot:              "def f(a: int):\n    return a is not None\n",
	bytecode.OpJump:               "def f(a: int, b: int, c: bool):\n    return (a if c else b) * a * a * a\n",
	bytecode.OpJumpBackward:       "def f(a: int):\n    while a > 0:\n        a -= 1\n    return a\n",
	bytecode.OpJumpIfTrue:         "def f(a: int, b: int):\n    return a or b\n",
	bytecode.OpJumpIfFalse:        "def f(a: int, b: int):\n    return a and b\n",
	bytecode.OpJumpIfNone:         "def f(a: int):\n    x = None\n    if x is not None:\n        return 1\n    return a\n",
	bytecode.OpJumpIfNotNone:      "def f(a: int):\n    x = None\n    if x is None:\n        return 1\n    return a\n",
	bytecode.OpGetIter:            "def f(n: int):\n    k = 0\n    for i in range(n):\n        k += i\n    return k\n",
	bytecode.OpForIter:            "def f(n: int):\n    k = 0\n    for i in range(n):\n        k += i\n    return k\n",
	bytecode.OpStoreGlobal:        "def f(a: int):\n    global x\n    x = a\n",
	bytecode.OpCallKw:             "def g(a: int):\n    return a\ndef f(a: int):\n    return g(a=a)\n",
	bytecode.OpCall:               "def f(a: int, b: int):\n    return min(a, b)\n",
	bytecode.OpIn:                 "def f(a: str, b: str):\n    return a in b\n",
	bytecode.OpNotIn:              "def f(a: str, b: str):\n    return a not in b\n",
	bytecode.OpBinarySlice:        "def f(s: str, i: int):\n    return s[1:i]\n",
	bytecode.OpBuildSlice:         "def f(s: str):\n    return s[::-1]\n",
	bytecode.OpGetItem:            "def f(xs: list[int], i: int):\n    return xs[i]\n",
	bytecode.OpFormatSimple:       "def f(i: int):\n    return f'{i}'\n",
	bytecode.OpFormatWithSpec:     "def f(i: int):\n    return f'{i:5}'\n",
	bytecode.OpConvertValue:       "def f(s: str):\n    return f'{s!r}'\n",
	bytecode.OpBuildString:        "def f(i: int):\n    return f'{i}, {i}'\n",
	bytecode.OpStoreItem:          "def f(xs: list[float], i: int, x: float):\n    xs[i] = x\n",
	bytecode.OpUnpackSequence:     "def f(t: tuple[float, ...]):\n    x, y = t\n    return x * y\n",
	bytecode.OpBuildTuple:         "def f(a: int, b: int):\n    return (a, b)\n",
	bytecode.OpBuildList:          "def f(x: float, y: float):\n    return [x, y]\n",
	bytecode.OpDeleteItem:         "def f(xs: list[int]):\n    del xs[0]\n",
	bytecode.OpListAppend:         "def f(xs: list[int], i: int):\n    return [*xs, i]\n",
	bytecode.OpMapAdd:             "def f(n: int):\n    return {i: n for i in range(n)}\n",
	bytecode.OpSetAdd:             "def f(xs: list[int], i: int):\n    return {*xs, i}\n",
	bytecode.OpStoreSlice:         "def f(xs: list[int], i: int):\n    xs[:i] = xs\n",
	bytecode.OpBuildMap:           "def f(a: int, b: int):\n    return {a: b}\n",
	bytecode.OpBuildSet:           "def f(a: int, b: int):\n    return {a, b}\n",
	bytecode.OpListExtend:         "def f():\n    return [1, 2, 3, 4]\n",
	bytecode.OpSetUpdate:          "def f():\n    return {1, 2, 3, 4}\n",
	bytecode.OpDictUpdate:         "def f(d: dict[int, int], a: int):\n    return {**d, a: a}\n",
	bytecode.OpReturn:             "def f(a: int):\n    return a\n",
	bytecode.OpLoadSuperAttr:      "class A:\n    def f(self): return 1\nclass C(A):\n    def f(self): return super().f()\n",
}

// sameLocal reports whether a local whose type is want can have the type t at
// an instruction: of a container, what is known of the items can change, and
// want is the join of the types that the local has.
func sameLocal(t, want Type) bool { return Join(t, want).Kind == want.Kind }

// TestAcceptedOps compiles the construct of each row of AcceptedOps, finds
// the operation in the disassembly of the function f or C.f, and checks that the
// picker accepts it.
func TestAcceptedOps(t *testing.T) {
	seen := map[bytecode.Op]bool{}
	for _, row := range AcceptedOps {
		if seen[row.Op] {
			t.Errorf("%s twice in AcceptedOps", row.Op)
		}
		seen[row.Op] = true
		if row.Construct == "" || row.Types == "" {
			t.Errorf("%s: no construct or types", row.Op)
		}
		src, ok := opSamples[row.Op]
		if !ok {
			t.Errorf("%s: no sample construct", row.Op)
			continue
		}
		rep := mustPick(t, src)
		name := "f"
		if strings.HasPrefix(src, "def o(") {
			name = "o.<locals>.f"
		}
		v := rep.Verdict(name)
		if v == nil {
			v = rep.Verdict("C.f")
		}
		if v == nil || !v.Accepted {
			t.Errorf("%s: sample rejected: %+v", row.Op, v)
			continue
		}
		dis := v.Func.Code.Disassemble()
		if !strings.Contains(dis, " "+row.Op.String()+" ") {
			t.Errorf("%s: not in the sample's code:\n%s", row.Op, dis)
		}
	}
	if len(opSamples) != len(AcceptedOps) {
		t.Errorf("%d samples for %d accepted operations", len(opSamples), len(AcceptedOps))
	}
}

func TestReportFormat(t *testing.T) {
	rep := mustPick(t, `
def fib(n: int) -> int:
    if n < 2:
        return n
    return fib(n - 1) + fib(n - 2)

def bad(n: int) -> int:
    return n[0]
`)
	want := `t.py: 2 functions, 1 accepted
t.py:2: fib: accepted, frameless (n: int) -> int; reads fib; stops: int64 overflow 3, recursion limit or pending work at a call 2, callee stopped 2
t.py:7: bad: rejected [container] line 8: a subscript of int (only of a list, a tuple or a dict)
`
	if got := rep.String(); got != want {
		t.Errorf("report:\n%s\nwant:\n%s", got, want)
	}
}

func TestSyntaxError(t *testing.T) {
	if _, err := Pick("t.py", []byte("def f(:\n")); err == nil {
		t.Fatal("no error for a syntax error")
	} else if !strings.Contains(err.Error(), "SyntaxError") && !strings.Contains(err.Error(), "invalid syntax") {
		t.Errorf("error %v", err)
	}
}
