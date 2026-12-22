package aot

import (
	"strings"
	"testing"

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
		{"print", "def f(n: int):\n" + work + "    print(s)\n    return s\n", 1, ReasonGlobal, 5},
		{"print-in-the-loop", "def f(n: int):\n    s = 0\n    for i in range(n):\n        s += i\n        print(s)\n    return s\n", 1, ReasonGlobal, 5},
		{"nothing-else", "def f(n: int):\n    print(n)\n", -1, ReasonGlobal, 2},
		{"builtins", "def f(a, b, n: int):\n    c = id(a) + hash(b)\n    d = next(iter(b), c)\n    print(callable(a), n * 2)\n    return d, hex(n)\n", -1, ReasonGlobal, 2},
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
