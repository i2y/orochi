package aot

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/bytecode"
)

// TestGenericInstructions accepts functions in whose compiled code the
// interpreter's code does some instructions, where the rest is worth it.
func TestGenericInstructions(t *testing.T) {
	// Typed code that takes time, and a loop, which has Go of its own.
	const (
		work = "    s = n * 3 + n * 5 - n * 7\n    s += n * 11 - n * 13 + n * 17\n    s -= n * 19 - n * 23 + n * 29\n"
		loop = "    s = 0\n    for i in range(n):\n        s += i * n\n"
	)
	tests := []struct {
		name, src string
		generic   int    // the instructions of f that the interpreter's code does, or -1 when f is rejected
		reason    Reason // of the first of them
		line      int
	}{
		{"import", "def f(n: int):\n    import sys\n" + work + "    return s\n", 1, ReasonUnsupportedOp, 2},
		{"import-before-a-loop", "def f(n: int):\n    import sys, os\n" + loop + "    return s\n", -1, ReasonUnsupportedOp, 2},
		{"from-import", "def f(n: int):\n    from sys import path, argv\n" + work + "    return s, argv\n", 3, ReasonUnsupportedOp, 2},
		{"unreachable", "def f(n: int):\n    import sys\n    if n is None:\n        return n.bit_length()\n" + work + "    return s\n", 1, ReasonUnsupportedOp, 2},
		{"print", "def f(n: int):\n" + work + "    print(s)\n    return s\n", 1, ReasonGlobal, 5},
		{"print-in-the-loop", "def f(n: int):\n    s = 0\n    for i in range(n):\n        s += i\n        print(s)\n    return s\n", 1, ReasonGlobal, 5},
		{"nothing-else", "def f(n: int):\n    print(n)\n", -1, ReasonGlobal, 2},
		{"builtins", "def f(a, b, n: int):\n    c = id(a) + hash(b)\n    d = next(iter(b), c)\n    print(callable(a), n * 2)\n    return d, hex(n)\n", -1, ReasonBuiltinCall, 2},
		{"builtins-in-a-loop", "def f(a, n: int):\n    out = []\n    for x in a:\n        out.append(repr(x))\n        n += 1\n    return out, n\n", -1, ReasonBuiltinCall, 4},
		{"calls-in-a-loop", "def f(a, n: int):\n    for x in a:\n        print(x)\n        x.go(n)\n    return n\n", -1, ReasonGlobal, 3},
		{"call", "def g(n):\n    yield n\ndef f(n: int):\n" + work + "    return g(s)\n", 1, ReasonCalleeRejected, 7},
		{"with", "def f(n: int, c):\n    with c:\n" + strings.ReplaceAll(work, "    s", "        s") + "    return s\n", 4, ReasonWith, 2},
		{"delete", "def f(n: int):\n" + work + "    k = s\n    del k\n    return s\n", 1, ReasonUnsupportedOp, 6},
		{"big-constant", "def f(n: int):\n" + work + "    return s + 1208925819614629174706176\n", 1, ReasonConst, 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rep := mustPick(t, tt.src)
			v := rep.Verdict("f")
			if tt.generic < 0 {
				if v.Accepted {
					t.Fatalf("accepted:\n%s", v.Func.Dump())
				}
			} else if !v.Accepted {
				t.Fatalf("rejected: %s: %s (line %d)", v.Reason, v.Message, v.At)
			} else {
				if v.Func.Frameless {
					t.Error("the interpreter's code has no frame to work on")
				}
				if v.Interpreted != tt.generic {
					t.Errorf("%d generic instructions, want %d\n%s", v.Interpreted, tt.generic, v.Func.Dump())
				}
			}
			if v.Reason != tt.reason || v.At != tt.line {
				t.Errorf("[%s] line %d: %s; want [%s] line %d", v.Reason, v.At, v.Message, tt.reason, tt.line)
			}
		})
	}
}

// TestLoopAfterBranches has loops over what is a list on the short way to the loop
// and any object on the long one. The analysis comes to the loop when it has seen
// both, so that the iterator is that of any object: with the list alone it would
// be that of a list first, and the register would have one or the other.
func TestLoopAfterBranches(t *testing.T) {
	rep := mustPick(t, `
def after_if(items: list, other: object, many: bool):
    chosen = list(items)
    if many:
        chosen = other
    n = 0
    for v in chosen:
        n += 1
    return n
def after_loop(items: list, other: object, many: int):
    chosen = list(items)
    for i in range(many):
        if i > 3:
            chosen = other
    n = 0
    for v in chosen:
        n += 1
    return n
`)
	for _, name := range []string{"after_if", "after_loop"} {
		if v := rep.Verdict(name); !v.Accepted || v.Interpreted != 0 {
			t.Errorf("%s: accepted %t with %d generic instructions, [%s] line %d: %s", name, v.Accepted, v.Interpreted, v.Reason, v.At, v.Message)
		}
	}
}

// TestLoopsWithCells compiles the loops of functions with variables that a
// function inside them has too, and those of the inner function, with the types
// of what the code gives the variables.
func TestLoopsWithCells(t *testing.T) {
	rep := mustPick(t, `
def reads(items, limit: int):
    n = 0
    for x in items:
        if limit > 3:
            n += limit * 2
    exec("pass")
    return n, lambda: limit
def writes(count: int):
    total = 0
    for i in range(count):
        total += i * i
    exec("pass")
    return lambda: total
def outer(count: int):
    total = 0
    def inner():
        nonlocal total
        for i in range(count):
            total += i * i
        exec("pass")
    inner()
    return total
reads([1], 2), writes(3), outer(4)
`)
	want := map[string]int{"reads": 1, "writes": 1, "outer.<locals>.inner": 1}
	for _, l := range rep.Loops {
		if !l.Worth {
			t.Errorf("the loop of %s in line %d is not worth its Go", l.Key.QualName, l.Line)
		}
		for pc, ti := range l.Func.Instrs {
			if op := l.Func.Code.Instrs[pc].Op; ti.Reachable && op == bytecode.OpLoadDeref && len(ti.info.Writes) > 0 && ti.info.Writes[0].Type.Kind != KindInt {
				t.Errorf("%s: a variable in a cell is %s", l.Key.QualName, ti.info.Writes[0].Type)
			}
		}
		want[l.Key.QualName]--
	}
	for name, n := range want {
		if n != 0 {
			t.Errorf("%s: %d loops too few", name, n)
		}
	}
}

// TestUnknownBits has the interpreter do &, | and ^ in a loop when nothing is
// known of both operands, which can be sets: as ints they would stop the loop in
// each turn. Beside an int, an operand is one.
func TestUnknownBits(t *testing.T) {
	rep := mustPick(t, `
def sets(pairs: list):
    seen = pairs[0]
    n = 0
    for x in pairs:
        seen |= x
        n += len(seen & x) * 2 + len(seen ^ x)
    exec("pass")
    return seen, n
def masks(items: list):
    n = 0
    for x in items:
        n += (x & 255) * 2 + (1 ^ x)
    exec("pass")
    return n
sets([{1}]), masks([1])
`)
	want := map[string]int{"sets": 3, "masks": 0}
	seen := 0
	for _, l := range rep.Loops {
		name := l.Key.QualName
		if !l.Worth {
			t.Errorf("the loop of %s is not worth its Go\n%s", name, l.Func.Dump())
		}
		seen++
		generic, bits := 0, 0
		for pc, ti := range l.Func.Instrs {
			switch binaryBase(l.Func.Code.Instrs[pc].Op) {
			case bytecode.OpAnd, bytecode.OpOr, bytecode.OpXor:
				if !ti.Reachable {
					continue
				}
				bits++
				if ti.info.Class == opGeneric {
					generic++
				} else if ti.Result.Kind != KindInt {
					t.Errorf("%s: an operation on bits gives %s", name, ti.Result)
				}
			}
		}
		if generic != want[name] || bits == 0 {
			t.Errorf("%s: %d of %d operations on bits are the interpreter's, want %d", name, generic, bits, want[name])
		}
	}
	if seen != 2 {
		t.Errorf("%d loops, want 2", seen)
	}
}

// TestGenericCallees has a function that calls one with generic instructions
// call its compiled code, and one that calls one without compiled code have the
// interpreter's code make the call, with the type of its result.
func TestGenericCallees(t *testing.T) {
	const src = `
def slow(n: int):
    exec("pass")
    return n + 1
def some(n: int):
    import sys
    return (n + 1) * (n - 1) + (n + 2) * (n - 2) + (n + 3) * (n - 3)
def calls(n: int):
    return some(n) + 1
def both(n: int):
    return (n + 1) * (n - 1) + (n + 2) * (n - 2) + (n + 3) * (n - 3) + some(n) + slow(n)
def only(n: int):
    return slow(n)
`
	rep := mustPick(t, src)
	for name, want := range map[string]int{"slow": -1, "some": 1, "calls": 0, "both": 1, "only": -1} {
		v := rep.Verdict(name)
		if v.Accepted != (want >= 0) || v.Accepted && v.Interpreted != want {
			t.Errorf("%s: accepted %t with %d generic instructions, want %d: %s %s", name, v.Accepted, v.Interpreted, want, v.Reason, v.Message)
		}
	}
	both := accepted(t, rep, "both", "(n: int) -> int")
	calls := instrs(both, bytecode.OpCall, 11)
	if len(calls) != 2 {
		t.Fatalf("%d calls", len(calls))
	}
	if ti := both.Instrs[calls[0]]; ti.Call == nil || ti.Call.Func != rep.Verdict("some").Func || ti.Result.Kind != KindInt {
		t.Errorf("the call of some is %+v", ti)
	}
	if ti := both.Instrs[calls[1]]; ti.Call != nil || ti.info.Class != opGeneric || ti.Result.Kind != KindInt {
		t.Errorf("the call of slow is %+v", ti)
	}

	every, err := PickEvery("t.py", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range every.Verdicts {
		if !v.Accepted {
			t.Errorf("%s: PickEvery rejects it: %s %s", v.QualName, v.Reason, v.Message)
		} else {
			checkTyped(t, v.Func)
		}
	}
	want := "t.py:2: slow: accepted (n: int) -> int; reads exec; stops: "
	if s := every.String(); !strings.Contains(s, want) || !strings.Contains(s, "; interpreted: 1, [global] line 3: ") {
		t.Errorf("the report of slow is not %s...:\n%s", want, s)
	}
}

// TestGenericCalleeThatNeverReturns has a function call, on the way to an
// exception, a method that is taken never to return until it is seen that it does
// not compile: the function is analyzed again then, though its code had no call.
func TestGenericCalleeThatNeverReturns(t *testing.T) {
	const src = `
class Parser(Holder, Container):

    def parse(self, args=None, namespace=None):
        if argv:
            if self.exit_on_error:
                self.error(msg)
            else:
                raise Failure(None, msg)

    def exit(self, status=0, message=None):
        system.exit(status)

    def error(self, message):
        fmt = translate('%(prog)s: error: %(message)s\n')
        self.exit(2, fmt % args)
`
	rep := mustPick(t, src)
	for _, name := range []string{"Parser.parse", "Parser.exit", "Parser.error"} {
		if v := rep.Verdict(name); v == nil {
			t.Errorf("no verdict on %s", name)
		}
	}
}

// TestGenericMethodOfNone has a function that calls a method of what another
// method of the program returns, which is None as far as the program goes.
func TestGenericMethodOfNone(t *testing.T) {
	const src = `
class Case:
    def fetch(self, path):
        self.path = path

    def check(self, x):
        y = x @ x
        response = self.fetch(y)
        response.rethrow()
        return y
`
	if v := mustPick(t, src).Verdict("Case.check"); v == nil {
		t.Error("no verdict on Case.check")
	}
}

// overrides has two methods in several classes: those of area compile, but
// for one that only raises, and one of those of name does not.
const overrides = `
class Shape:
    def __init__(self, x: int):
        self.x = x
    def area(self) -> int:
        raise NotImplementedError("area")
    def name(self) -> int:
        raise NotImplementedError("name")
class Square(Shape):
    def area(self) -> int:
        return self.x * self.x
    def name(self) -> int:
        return self.x
class Other(Shape):
    def area(self) -> int:
        return self.x * 3
    def name(self) -> int:
        exec("pass")
        return self.x
`

// checkOverrides checks the calls of area and name on the line of f: that of
// area is typed, and what the interpreter's code finds is called for name.
func checkOverrides(t *testing.T, f *Function, line int) {
	t.Helper()
	calls := instrs(f, bytecode.OpCall, line)
	if len(calls) != 2 {
		t.Fatalf("%d calls\n%s", len(calls), f.Dump())
	}
	if ti := f.Instrs[calls[0]]; ti.Call == nil || len(ti.Call.Callees()) != 2 {
		t.Errorf("the call of area is %+v", ti)
	}
	if ti := f.Instrs[calls[1]]; ti.Call != nil || ti.info.Class != opGeneric {
		t.Errorf("the call of name is %+v", ti)
	}
}

// TestGenericOverrides has a function with generic instructions call a method
// that several classes have: its compiled code, where all of them compile but
// those that only raise, and else what the interpreter's code finds.
func TestGenericOverrides(t *testing.T) {
	const src = overrides + `
def f(a: Shape, n: int):
    import sys
    s = n * 3 + n * 5 - n * 7 + n * 11 - n * 13 + n * 17 - n * 19 + n * 23 - n * 29 + n * 31
    return s + a.area() + a.name()
`
	rep := mustPick(t, src)
	f := accepted(t, rep, "f", "(a: Shape, n: int) -> int")
	checkOverrides(t, f, 24)
	if v := rep.Verdict("f"); v.Interpreted != 3 { // the import, the method and its call
		t.Errorf("%d generic instructions\n%s", v.Interpreted, f.Dump())
	}
}

// TestGenericIterations has code with generic instructions, of a function and of
// a loop, iterate over an object of which nothing is known with the interpreter's
// code, as it can be a generator, and over a list in its typed form. Code without
// a frame leaves a generator to the interpreter.
func TestGenericIterations(t *testing.T) {
	const src = `
def f(a, n: int):
    import sys
    s = n * 3 + n * 5 - n * 7 + n * 11 - n * 13 + n * 17
    for x in a:
        s += n
    for i in [n, s]:
        s += i
    return s
def plain(a, n: int):
    for x in a:
        n += 1
    return n
def gen(a, n: int):
    s = 0
    while s < n:
        for x in a:
            for i in range(n):
                s += i * n
    yield s
`
	rep := mustPick(t, src)
	generic := func(f *Function, op bytecode.Op, line int, want bool) {
		t.Helper()
		pcs := instrs(f, op, line)
		if len(pcs) == 0 {
			t.Errorf("%s: no %s on line %d\n%s", f.QualName, op, line, f.Dump())
		}
		for _, pc := range pcs {
			if ti := f.Instrs[pc]; (ti.info.Class == opGeneric && ti.rule == nil) != want || want && slices.Contains(ti.Stops, StopContainer) {
				t.Errorf("%s: %s on line %d has the stops %v\n%s", f.QualName, op, line, ti.Stops, f.Dump())
			}
		}
	}
	f := accepted(t, rep, "f", "(a: object, n: int) -> int")
	for _, op := range []bytecode.Op{bytecode.OpGetIter, bytecode.OpForIter} {
		generic(f, op, 5, true)
		generic(f, op, 7, false)
	}
	plain := accepted(t, rep, "plain", "(a: object, n: int) -> int")
	wantStops(t, plain, bytecode.OpGetIter, 11, StopContainer)
	wantStops(t, plain, bytecode.OpForIter, 11, StopContainer)
	var lines []int
	for _, l := range rep.Loops {
		if l.Func.QualName == "gen" {
			lines = append(lines, l.Line)
			if l.Line == 17 {
				generic(l.Func, bytecode.OpForIter, 17, true)
				generic(l.Func, bytecode.OpForIter, 18, false)
			}
		}
	}
	if !slices.Contains(lines, 17) {
		t.Errorf("gen has compiled loops on the lines %v", lines)
	}
}

// TestLoopOverrides is TestGenericOverrides for a loop.
func TestLoopOverrides(t *testing.T) {
	const src = overrides + `
def f(shapes: list[Shape], n: int):
    s = 0
    for a in shapes:
        s += a.area() * n - a.name()
    return s
`
	rep := mustPick(t, src)
	if len(rep.Loops) != 1 {
		t.Fatalf("%d loops", len(rep.Loops))
	}
	checkOverrides(t, rep.Loops[0].Func, 24)
}

// TestGenericBranches rejects a function with a generic instruction whose typed
// ones are enough for all its branches together, but not for those that one
// call runs.
func TestGenericBranches(t *testing.T) {
	const branches = `
def f(n: int, c: int):
    print(n)
    if c == 1:
        return n * 3 + 1
    if c == 2:
        return n * 5 + 2
    if c == 3:
        return n * 7 + 3
    return 0
`
	if v := mustPick(t, branches).Verdict("f"); v.Accepted {
		t.Errorf("accepted:\n%s", v.Func.Dump())
	}
	straight := strings.NewReplacer("    if c == 1:\n        return", "    x =", "    if c == 2:\n        return", "    y =", "    if c == 3:\n        return", "    z =", "return 0", "return x + y + z").Replace(branches)
	if v := mustPick(t, straight).Verdict("f"); !v.Accepted || v.Interpreted != 1 {
		t.Errorf("rejected: %s: %s\n%s", v.Reason, v.Message, straight)
	}
}

// TestLoopOfEmptyList has an inner loop read the items of a list into which
// nothing is stored: its analysis ends.
func TestLoopOfEmptyList(t *testing.T) {
	const src = `
def f(n: int, g):
    a = []
    s = set()
    for i, p in enumerate(a):
        for j in range(i + 1, n):
            if g(p, a[j]):
                s.add(j)
    return s
`
	done := make(chan error)
	go func() {
		_, err := Pick("t.py", []byte(src))
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(time.Minute):
		t.Fatal("the analysis of the loop does not end")
	}
}

// TestManyRegisters refuses a function for whose states the analysis would take
// hundreds of megabytes, as one with thousands of locals.
func TestManyRegisters(t *testing.T) {
	for _, tt := range []struct {
		locals   int
		accepted bool
	}{{300, true}, {1200, false}} {
		var src strings.Builder
		src.WriteString("def f(n: int):\n")
		for i := range tt.locals {
			fmt.Fprintf(&src, "    x%d = n * %d\n", i, i)
		}
		src.WriteString("    return x0\n")
		v := mustPick(t, src.String()).Verdict("f")
		if v.Accepted != tt.accepted || !tt.accepted && !strings.Contains(v.Message, "registers") {
			t.Errorf("%d locals: accepted %t: %s", tt.locals, v.Accepted, v.Message)
		}
	}
}
