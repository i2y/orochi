package aot

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/pyimports"
)

// analyzed returns the unit of the module src after the fixed point.
func analyzed(t *testing.T, filename string, src []byte) *pickUnit {
	t.Helper()
	m, code, err := pyimports.Compile(filename, src, nil)
	if err != nil {
		t.Fatalf("%s: %v", filename, err)
	}
	unit := preparePickUnit(filename, m, code, nil, nil)
	analyzePickUnits([]*pickUnit{unit})
	return unit
}

// codeNamed returns the analysis of the code object with that qualname.
func codeNamed(t *testing.T, unit *pickUnit, qualname string) *analysis {
	t.Helper()
	for _, c := range unit.cands {
		if c.code.QualName == qualname {
			a := newAnalysis(unit.mi, c)
			a.run()
			return a
		}
	}
	t.Fatalf("no code object %s", qualname)
	return nil
}

// forms lists the instructions that the analysis reaches, except the Nops:
// the operation, the types of the registers that it reads, those that it
// writes, and generic or leave.
func forms(a *analysis) []string {
	var out []string
	a.each(func(pc int, in []aval, f *form) {
		ins := a.co.Instrs[pc]
		if ins.Op == bytecode.OpNop {
			return
		}
		var b strings.Builder
		b.WriteString(ins.Op.String())
		sep := "("
		reads, _ := bytecode.RegEffects(a.co, ins)
		for _, r := range reads {
			b.WriteString(sep + in[r].describe())
			sep = ", "
		}
		if sep == ", " {
			b.WriteString(")")
		}
		if ws := append(slices.Clone(f.Writes), f.Next...); len(ws) > 0 {
			sep = " -> "
			for _, w := range ws {
				v := aval{typ: w.Type, unbound: slices.Contains(f.MayNull, w.Reg)}
				b.WriteString(sep + v.describe())
				sep = ", "
			}
		}
		if f.Class != opTyped {
			fmt.Fprintf(&b, " %s", f.Class)
		}
		out = append(out, b.String())
	})
	return out
}

type formTest struct {
	name, src, code string
	// want are forms that the listing has in this order, and ret is the
	// type that the code returns.
	want []string
	ret  string
}

func TestForms(t *testing.T) {
	tests := []formTest{
		{"generic", "def f(a, b: int):\n    return a @ b\n", "f",
			[]string{"MatrixMultiply(object, int) -> object generic", "Return(object)"}, "object"},
		{"any-operand", "def f(a, b: int):\n    return a + b\n", "f",
			[]string{"Add(object, int) -> object", "Return(object)"}, "object"},
		{"attribute", "def f(a, b: int):\n    a.x = b\n    return a.x\n", "f",
			[]string{"StoreAttr(object, int) generic", "LoadAttr(object) -> object generic", "Return(object)"}, "object"},
		{"method", "def f(a, b: int):\n    return a.m(b)\n", "f",
			[]string{"LoadMethod(object) -> object, self slot generic", "Move(int) -> int", "Call(object, self slot, int) -> object generic"}, "object"},
		{"known-results", "def f(a: int, b: int):\n    x = not len\n    y = a in b\n    return (x, y)\n", "f",
			[]string{"Not(builtin len) -> bool generic", "In(int, int) -> bool generic", "BuildTuple(bool, bool) -> tuple[bool, bool]"}, "tuple[bool, bool]"},
		{"known-results-of-any", "def f(a, b):\n    x = not a\n    y = a in b\n    return (x, y)\n", "f",
			[]string{"Not(object) -> bool", "In(object, object) -> bool", "BuildTuple(bool, bool) -> tuple[bool, bool]"}, "tuple[bool, bool]"},
		{"containers", "def f(a: int, b: str):\n    return [a, b], {a: b}, {b}, (a, b)\n", "f",
			[]string{"BuildList(int, str) -> list[object]", "BuildMap(int, str) -> dict[int, str]", "BuildSet(str) -> set[str]", "BuildTuple(int, str) -> tuple[int, str]"},
			"tuple[list[object], dict[int, str], set[str], tuple[int, str]]"},
		{"constants", "def f():\n    return ('a', (1, 2.5), None)\n", "f",
			[]string{"LoadConst -> tuple[str, tuple[int, float], None]"}, "tuple[str, tuple[int, float], None]"},
		{"big-literal", "def f():\n    return 100000000000000000000\n", "f",
			[]string{"LoadConst -> object"}, "object"},

		// Paths that meet.
		{"two-types", "def f(a: bool):\n    if a:\n        x = 1\n    else:\n        x = 'a'\n    a = (x, x)\n    return a\n", "f",
			[]string{"Move(int or str) -> object", "BuildTuple(object, object) -> tuple[object, object]"}, "tuple[object, object]"},
		{"int-or-none", "def f(a: bool):\n    if a:\n        return 1\n    return None\n", "f", nil, "int | None"},
		{"loop-widens", "def f(xs):\n    n = 0\n    for x in xs:\n        n = n + x\n    return n\n", "f",
			[]string{"ForIter(object iterator[object]) -> object", "Add(int or object, object) -> object", "Return(int or object)"}, "object"},

		// Locals that are unbound.
		{"del", "def f(a: int):\n    x = a\n    del x\n    x = 1.5\n    return x\n", "f",
			[]string{"DeleteFast(int) -> unbound generic", "Move(float) -> float", "Return(float)"}, "float"},
		{"comprehension", "def f(xs: list[int]):\n    return [x + 1 for x in xs]\n", "f",
			[]string{"Move(unbound) -> unbound", "ForIter(list iterator[int]) -> int", "ListAppend(list[int], int)", "Move(unbound) -> unbound"}, "list[int]"},

		// Exceptions: what a handler assigns is not joined into the code after
		// it, unless only handlers lead there.
		{"try", "def f(d, k):\n    try:\n        x = 1\n        d[k]\n    except KeyError:\n        x = 'a'\n    return x\n", "f",
			[]string{"GetItem(object, object) -> object", "Return(int)", "PushExcInfo(object) -> object leave", "LoadConst -> str", "Return(str)"}, "int"},
		{"only-handler", "def f(d, k):\n    try:\n        return d[k]\n    except KeyError:\n        n = 5\n    n += 1\n    return n\n", "f",
			[]string{"InplaceAdd(int, int) -> int", "Return(int)"}, "object"},
		{"raise", "def f(a: int):\n    if a < 0:\n        raise ValueError('a')\n    return a\n", "f",
			[]string{"Raise(object) leave", "Return(int)"}, "int"},
		{"with", "def f(lock, a: int):\n    with lock:\n        b = a + 1\n    return b\n", "f",
			[]string{"LoadSpecial(object) -> object, self slot generic", "Add(int, int) -> int", "Return(int)"}, "int"},

		// Generators, closures and other code objects.
		{"generator", "def f(n: int):\n    for i in range(n):\n        x = yield i\n    return x\n", "f",
			[]string{"ForIter(range iterator) -> int", "Yield(int) -> object leave"}, "object"},
		{"cell", "def f(a: int):\n    b = 1\n    def g():\n        return a + b\n    return g\n", "f",
			[]string{"StoreDeref(int, cell)", "BuildTuple(cell, cell) -> tuple[object, ...]", "MakeFunction(tuple[object, ...]) -> a function f.<locals>.g"}, "a function f.<locals>.g"},
		{"call-of-a-def", "def f(a: int):\n    def g(x, y=2):\n        return a + x * y\n    return g(a, y=3) + g(1)\n", "f",
			[]string{"MakeFunction(tuple[int], tuple[object, ...]) -> a function f.<locals>.g", "CallKw(a function f.<locals>.g, NULL, int, int, tuple[str, ...]) -> int", "Call(a function f.<locals>.g, NULL, int) -> int"}, "int"},
		{"call-of-a-lambda", "def f(a: int):\n    g = lambda x: x * 1.5\n    return g(a)\n", "f",
			[]string{"MakeFunction -> a function f.<locals>.<lambda>", "Call(a function f.<locals>.<lambda>, NULL, int) -> float"}, "float"},
		{"container-in-a-cell", "def f(xs: list[int]):\n    out = []\n    def add(x):\n        out.append(x * 1.5)\n    for x in xs:\n        add(x)\n    return out\n", "f",
			[]string{"StoreDeref(list[never], cell)", "LoadDeref(cell) -> list[float]"}, "list[float]"},
		{"function-in-a-parameter", "def apply(g, x):\n    return g(x)\ndef f(a: int):\n    return apply(lambda x: x + a, 2)\n", "apply",
			[]string{"Call(a function f.<locals>.<lambda>, NULL, int) -> int"}, "int"},
		{"function-of-two-defs", "def apply(g, x):\n    return g(x)\ndef f(a: int):\n    return apply(lambda x: x + a, 2)\ndef h(a: int):\n    return apply(lambda x: x - a, 2)\n", "apply",
			[]string{"Call(object, NULL, int) -> object generic"}, "object"},
		{"free", "def f(a: int):\n    b = 1\n    def g():\n        return a + b\n    return g\n", "f.<locals>.g",
			[]string{"LoadDeref(cell) -> int", "LoadDeref(cell) -> int", "Add(int, int) -> int"}, "int"},
		{"free-of-two-types", "def f(a: int):\n    def g():\n        return a\n    def h():\n        nonlocal a\n        a = 1.5\n    return g, h\n", "f.<locals>.g",
			[]string{"LoadDeref(cell) -> object"}, "object"},
		{"free-of-a-call", "def f(a):\n    b = a * 2\n    def g():\n        def h():\n            return b\n        return h\n    return g\nf(1.5)\n", "f.<locals>.g.<locals>.h",
			[]string{"LoadDeref(cell) -> float"}, "float"},
		{"lambda", "f = lambda x, *y: (x, y)\n", "<lambda>",
			[]string{"BuildTuple(object, tuple[object, ...]) -> tuple[object, tuple[object, ...]]"}, "tuple[object, tuple[object, ...]]"},
		{"class-body", "class K:\n    n = 1\n    m = n\n", "K",
			[]string{"StoreName(int) generic", "LoadName -> object generic"}, "None"},

		// The variables of the module.
		{"module", "n = 10\nx = 0.5\nfor i in range(n):\n    x = x * 2\n", "<module>",
			[]string{"LoadName -> builtin range", "LoadName -> int generic", "Call(builtin range, NULL, int) -> range", "ForIter(range iterator) -> int", "LoadName -> float generic", "Multiply(float, int) -> float", "StoreName(float) generic"}, "None"},
		{"variable", "N = 10\ndef f(a: int):\n    return a * N\n", "f",
			[]string{"LoadGlobal -> int", "Multiply(int, int) -> int"}, "int"},
		{"variable-of-two", "N = 10\ndef g():\n    global N\n    N = 'a'\ndef f():\n    return N\n", "f",
			[]string{"LoadGlobal -> object"}, "object"},
		{"variable-from-call", "def g(a: int):\n    return a * 1.5\nN = g(1)\ndef f():\n    return N\n", "f",
			[]string{"LoadGlobal -> float"}, "float"},
		{"variable-of-itself", "N = 0\ndef f():\n    global N\n    N = N + 1\n    return N\n", "f",
			[]string{"LoadGlobal -> int", "Add(int, int) -> int", "StoreGlobal(int)"}, "int"},
		{"variable-never-given", "def g():\n    global N\n    raise ValueError\n    N = 1\ndef f():\n    return N\n", "f",
			[]string{"LoadGlobal -> object generic"}, "object"},

		// Calls of functions that are not typed throughout.
		{"callee", "def g(a) -> int:\n    return len(a)\ndef h(a):\n    return [a], 1.5\ndef f(a):\n    return h(a)\n", "f",
			[]string{"LoadGlobal -> function h", "Call(function h, NULL, object) -> tuple[list[object], float]"}, "tuple[list[object], float]"},
		{"call-generator", "def g():\n    yield 1\ndef f():\n    return g()\n", "f",
			[]string{"LoadGlobal -> function g", "Call(function g, NULL) -> object generic"}, "object"},
		{"never-returns", "def g():\n    raise ValueError\ndef f():\n    g()\n    return 1\n", "f",
			[]string{"Call(function g, NULL)"}, "never"},
	}
	for _, tt := range slices.Concat(tests, attributeForms, objectForms, iterForms) {
		t.Run(tt.name, func(t *testing.T) {
			a := codeNamed(t, analyzed(t, "m.py", []byte(tt.src)), tt.code)
			got := forms(a)
			rest := got
			for _, w := range tt.want {
				i := slices.Index(rest, w)
				if i < 0 {
					t.Errorf("no %q (in this order) in:\n%s", w, strings.Join(got, "\n"))
					break
				}
				rest = rest[i+1:]
			}
			if s := a.ret.String(); s != tt.ret {
				t.Errorf("returns %s, want %s", s, tt.ret)
			}
		})
	}
}

// TestFixedPoint analyzes modules of the standard library and checks what the
// solver leaves: going through a block once more changes no state, and no
// fact that another analysis reads.
func TestFixedPoint(t *testing.T) {
	for _, name := range []string{
		"_pydecimal", "argparse", "ast", "asyncio/base_events", "collections/__init__", "contextlib", "csv", "dataclasses",
		"difflib", "email/_header_value_parser", "enum", "fractions", "functools", "heapq", "inspect", "json/decoder",
		"random", "re/_parser", "statistics", "string/__init__", "tarfile", "textwrap", "typing", "unittest/mock", "uuid",
	} {
		t.Run(name, func(t *testing.T) {
			src, err := os.ReadFile("../../stdlib/lib/" + name + ".py")
			if err != nil {
				t.Fatal(err)
			}
			unit := analyzed(t, name+".py", src)
			for _, c := range unit.cands {
				if c.within {
					continue // the code around it has it in place
				}
				a := newAnalysis(unit.mi, c)
				a.run()
				if ret := Join(c.ret, a.ret); !ret.Equal(c.ret) {
					t.Errorf("%s returns %s, and %s before", c.code.QualName, a.ret, c.ret)
				}
				s := newSolver(a)
				for _, rare := range []bool{false, true} {
					s.rare = rare
					for i := range a.graph.blocks {
						if b := &a.graph.blocks[i]; b.in != nil && (rare || !b.rare) {
							s.step(b)
						}
					}
				}
				if b := s.pop(); b != nil {
					t.Errorf("%s: the state before instruction %d changes", c.code.QualName, b.start)
				}
				p := unit.mi.picker
				a.each(func(pc int, in []aval, f *form) {
					a.gifts(pc, in, f, func(g gift) { p.take(unit.mi.classes, &g) })
				})
				if len(p.queue) != 0 {
					t.Errorf("%s: the type of a variable or of an attribute changes", c.code.QualName)
				}
			}
		})
	}
}

// TestEndOfLoopKeepsVariable: the end of a loop gives its variable no value, so the code before the loop
// has to know that the one from before it is read later.
func TestEndOfLoopKeepsVariable(t *testing.T) {
	for after, want := range map[string]bool{"x": true, "xs": false} {
		unit := analyzed(t, "loop.py", []byte("def f(xs, x):\n    for x in xs: pass\n    return "+after+"\n"))
		a := newAnalysis(unit.mi, unit.cands[0])
		a.run()
		if got := a.reads(&a.graph.blocks[0], 1); got != want {
			t.Errorf("return %s: x is read later: %t", after, got)
		}
	}
}
