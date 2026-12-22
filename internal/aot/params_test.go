package aot_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/aot"
	"github.com/i2y/orochi/internal/aotprofile"
)

// profileOptions returns the options with the profile p. The hash of every
// function is "h", but for those whose name ends in _changed.
func profileOptions(p *aotprofile.Profile) aot.ProgramOptions {
	opts := unitProgramOptions()
	opts.Types = p
	opts.CodeHashes = func(path string, src []byte) (map[aot.FuncKey][]string, error) {
		hashes := make(map[aot.FuncKey][]string)
		class := ""
		for i, line := range strings.Split(string(src), "\n") {
			if name, ok := strings.CutPrefix(line, "class "); ok {
				class = strings.TrimRight(name, ":") + "."
			} else if line != "" && line[0] != ' ' {
				class = ""
			}
			if name, ok := strings.CutPrefix(strings.TrimSpace(line), "def "); ok {
				name = class + name[:strings.IndexByte(name, '(')]
				hash := "h"
				if strings.HasSuffix(name, "_changed") {
					hash = "other"
				}
				hashes[aot.FuncKey{QualName: name, FirstLineNo: i + 1}] = []string{hash}
			}
		}
		return hashes, nil
	}
	return opts
}

// recorded is the profile of app.py that the lines of calls describe: the
// function, the number of the calls and the types of the arguments.
func recorded(calls string) *aotprofile.Profile {
	p := &aotprofile.Profile{}
	byName := make(map[string]*aotprofile.Function)
	for _, line := range strings.Split(strings.TrimSpace(calls), "\n") {
		name, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
		f := byName[name]
		if f == nil {
			f = &aotprofile.Function{Path: "app.py", Name: name, Hash: "h"}
			byName[name] = f
			p.Functions = append(p.Functions, f)
		}
		count, rest, _ := strings.Cut(rest, " ")
		call := aotprofile.Call{Args: make(map[string]string)}
		fmt.Sscan(count, &call.Count)
		for _, arg := range strings.Split(rest, "; ") {
			param, typ, _ := strings.Cut(arg, "=")
			call.Args[param] = typ
		}
		f.Calls = append(f.Calls, call)
	}
	return p
}

func pickSource(t *testing.T, src string, opts aot.ProgramOptions) *aot.Program {
	t.Helper()
	path := filepath.Join(t.TempDir(), "app.py")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	prog, err := aot.PickProgram(path, opts)
	if err != nil {
		t.Fatal(err)
	}
	return prog
}

// TestGuessedParams checks which types the parameters without annotations get
// from a profile. want has a line for each function: its signature, or - when
// it is rejected.
func TestGuessedParams(t *testing.T) {
	for _, test := range []struct{ name, src, calls, want string }{
		{"one type", `
def f(x, y):
    return x + y
`, "f 3 x=int; y=float", "f(x: int, y: float) -> float"},
		{"the most frequent", `
def f(x):
    return x + 1
`, "f 3 x=int\nf 9 x=float\nf 2 x=str", "f(x: float) -> float"},
		{"equal ones count together", `
def f(x):
    return x + 1
`, "f 9 x=str\nf 5 x=int\nf 5 x=int", "f(x: int) -> int"},
		{"more than an annotation", `
def f(x: float, y: int):
    return x + y
`, "f 3 x=int; y=int", "f(x: int, y: int) -> int"},
		{"an int past int64 is any object", `
def f(x):
    return x + 1
`, "f 3 x=bigint | int", "f(x: object) -> object"},
		{"a function that does not compile with the guess", `
def f(x, y, n: int):
    return n if x is y else 0
`, "f 3 x=int; y=float; n=int", "f(x: object, y: object, n: int) -> int"},
		{"a call with another type, for any object", `
def same(x):
    return x
def f(x: float):
    return same(x)
`, "same 9 x=int", "same(x: object) -> object\nf(x: float) -> object"},
		{"a call with another type, which does not compile", `
def inv(x):
    return ~x
def f(x: float):
    return inv(x)
def g(x: int):
    return inv(x)
`, "inv 9 x=int", "inv(x: int) -> int\n-\ng(x: int) -> int"},
		{"a call with another type, for any number", `
def inc(x):
    return x + 1
def f(x: float):
    return inc(x)
def g(x: int):
    return inc(x)
`, "inc 9 x=int", "inc(x: object) -> object\nf(x: float) -> object\ng(x: int) -> object"},
		{"a call with another type for one of two", `
def f(x, n):
    if n == 0:
        return x
    return f(1.5, n - 1)
`, "f 9 x=int; n=int", "f(x: object, n: int) -> object"},
		{"a call with another type leaves nothing of the guess", `
def f(x: float):
    return x
def g(y: float):
    return f(y)
`, "f 9 x=int", "f(x: float) -> float\ng(y: float) -> float"},
		{"a call with another type in the module's code", `
def f(x):
    return x + 1
f(1.5)
`, "f 9 x=int", "f(x: int) -> int"},
		{"a caller of a function that does not compile with the guess", `
def g(x, y, n: int):
    return n if x is y else 0
def f(a, n: int):
    g(1, 2.5, n)
    return a + 1
`, "g 3 x=int; y=float; n=int\nf 3 a=int; n=int", "g(x: object, y: object, n: int) -> int\nf(a: int, n: int) -> int"},
		{"recursion", `
def fib(n):
    return n if n < 2 else fib(n - 1) + fib(n - 2)
`, "fib 9 n=int", "fib(n: int) -> int"},
		{"items", `
def total(xs, i):
    t = 0.0
    for x in xs:
        t += x
    return t + xs[i]
`, "total 1 xs=list[float]; i=int", "total(xs: list[float], i: int) -> float"},
		{"items of several types", `
def total(xs):
    t = 0.0
    for x in xs:
        t += x
    return t
`, "total 1 xs=list[float | int]", "total(xs: list[object]) -> float"},
		{"a name that is no parameter and one that was never seen", `
def f(x, y):
    return x + 1
`, "f 1 x=int; z=int", "f(x: int, y: object) -> int"},
		{"self stays", `
class A:
    def f(self, n):
        return n + 1
`, "A.f 1 self=app.py:B; n=int", "A.f(self: __main__:A, n: int) -> int"},
		{"a name that is private to its class", `
class A:
    def f(self, __n):
        return __n + 1
`, "A.f 1 self=app.py:A; _A__n=int", "A.f(self: __main__:A, _A__n: int) -> int"},
		{"a function that changed", `
def f_changed(x):
    return x + 1
`, "f_changed 1 x=int", "f_changed(x: object) -> object"},
		{"no entry", `
def f(x):
    return x + 1
`, "g 1 x=int", "f(x: object) -> object"},
	} {
		t.Run(test.name, func(t *testing.T) {
			prog := pickSource(t, test.src, profileOptions(recorded(test.calls)))
			var got []string
			for _, v := range prog.Modules[0].Report.Verdicts {
				if !v.Accepted {
					got = append(got, "-")
					continue
				}
				got = append(got, v.QualName+v.Func.Signature())
			}
			if strings.Join(got, "\n") != test.want {
				t.Errorf("picked\n%s\nwant\n%s\n%s", strings.Join(got, "\n"), test.want, prog)
			}
		})
	}
}

// TestInferredParams checks the types that the calls in the program give the
// parameters.
func TestInferredParams(t *testing.T) {
	tests := []struct {
		name, src string
		want      string // the accepted functions, and the names of the others
	}{
		{"recursion", "def fib(n):\n    if n < 2:\n        return n\n    return fib(n - 1) + fib(n - 2)\nprint(fib(30))\n", "fib(n: int) -> int"},
		{"chain", "def h(x):\n    return x * 2\ndef g(x):\n    return h(x)\ndef f():\n    return g(1.5)\nf()\n", "h(x: float) -> float; g(x: float) -> float; f() -> float"},
		{"through-a-rejected-function", "def g(x):\n    return x + 1\ndef f(n):\n    print(n)\n    return g(n)\nf(3)\n", "g(x: int) -> int; f"},
		{"through-a-handler", "def g(x):\n    return x + 1\ndef f(n):\n    try:\n        return g(n)\n    except ValueError:\n        pass\nf(3)\n", "g(x: int) -> int; f(n: int) -> int"},
		// f returns after an exception only, by its control flow and by the
		// types.
		{"result-of-a-handler", "def g(x):\n    return x + 1\ndef f(n):\n    while True:\n        try:\n            n = n // 2 + 7 % n\n        except ZeroDivisionError:\n            break\n    return n * 1.5\ng(f(3))\n", "g(x: float) -> float; f(n: int) -> float"},
		{"result-of-the-handler-of-a-call", "def g(x):\n    return x + 1\ndef h(n):\n    raise ValueError(n)\ndef f(n):\n    try:\n        return h(n)\n    except ValueError:\n        return n * 1.5\ng(f(3))\n", "g(x: float) -> float; h; f"},
		{"through-a-function-that-does-not-compile", "def g(x):\n    return x + 1\ndef f(n):\n    x = 1\n    if n:\n        x = 1.5\n    return g(n) + ~x\nf(3)\n", "g(x: int) -> int; f"},
		{"two-types", "def f(x):\n    return x\nf(1)\nf(1.5)\n", "f(x: object) -> object"},
		{"none-and-a-type", "def f(x):\n    return x is None\nf(None)\nf(1)\n", "f(x: int | None) -> bool"},
		{"none-alone", "def f(x):\n    return x is None\nf(None)\n", "f(x: object) -> bool"},
		{"unknown-and-a-type", "def f(x):\n    return x + 1\nf(int(input()))\nf(2)\n", "f(x: int) -> int"},
		{"after-a-call-of-an-unknown", "def g(x):\n    return x + 1\ndef f():\n    g(int(input()))\n    return g(2)\nf()\n", "g(x: int) -> int; f() -> int"},
		{"no-call", "def f(x):\n    return x\n", "f(x: object) -> object"},
		{"no-call-and-a-default", "def f(x, n=2, m=None):\n    return n\n", "f(x: object, n: int, m: object) -> int"},
		{"default-of-a-call", "def f(x, n=2):\n    return x * n\nf(1.5)\n", "f(x: float, n: int) -> float"},
		{"default-and-another-type", "def f(x, n=2):\n    return x * n\nf(1.5)\nf(1.5, n=0.5)\n", "f(x: float, n: object) -> float"},
		{"unused-default", "def f(x, n=''):\n    return x * n\nf(1.5, 2)\nf(3.5, 2)\n", "f(x: float, n: int) -> float"},
		{"used-default-of-another-type", "def f(x, n=''):\n    return x * n\nf(1.5, 2)\nf(3)\n", "f(x: object, n: object) -> object"},
		{"keywords", "def f(x, *, y):\n    return x * y\nf(y=1.5, x=2)\n", "f(x: int, y: float) -> float"},
		{"rest", "def f(x, *rest):\n    return x + 1\nf(1, 2.5, None)\n", "f(x: int, rest: tuple[object, ...]) -> int"},
		{"annotation", "def f(x: float, y):\n    return x * y\nf(1, 2)\n", "f(x: float, y: int) -> float"},
		{"list", "def f(xs):\n    return xs[0]\nf([1, 2])\n", "f(xs: list[int]) -> int"},
		{"mutual-recursion", "def even(n):\n    return True if n == 0 else odd(n - 1)\ndef odd(n):\n    return False if n == 0 else even(n - 1)\neven(10)\n", "even(n: int) -> bool; odd(n: int) -> bool"},
		{"only-each-other", "def f(n):\n    return g(n)\ndef g(n):\n    return f(n)\n", "f(n: object) -> never; g(n: object) -> never"},
		{"call-with-an-unknown-from-compiled-code", "def g(x):\n    return x + 1\ndef f(y):\n    g(1)\n    return g(y)\n", "g(x: int) -> int; f(y: object) -> int"},
		// f does not compile, with its guess or without. What the others are
		// called with follows from the guess all the same.
		{"what-follows-from-a-guess-that-does-not-help", "class V:\n    def __init__(self, x):\n        self.x = x\ndef scale(v, k):\n    return V(v.x * k)\ndef f(t):\n    import os\n    return t\ndef g(v, t):\n    return scale(v, f(t))\ng(scale(V(1.5), 0.5), 2.5)\n",
			"V.__init__(self: __main__:V, x: float) -> None; scale(v: __main__:V, k: float) -> __main__:V; f; g"},
		// scale gets ints and floats, so that what it passes to V can be both.
		{"ints-and-floats-through-another-function", "class V:\n    def __init__(self, x):\n        self.x = x\n    def scale(self, k):\n        return V(-(k * self.x))\ndef f():\n    return V(1).scale(0.5).scale(2)\nf()\n",
			"V.__init__(self: __main__:V, x: object) -> None; V.scale(self: __main__:V, k: object) -> __main__:V; f() -> __main__:V"},
		// What a container holds follows from the stores of all the code that
		// finds it in one place.
		{"items-of-an-attribute", "class T:\n    def __init__(self, n):\n        self.n = n\nclass P:\n    def __init__(self):\n        self.ts = []\n    def add(self, t):\n        for u in self.ts:\n            if u is t:\n                return\n        self.ts.append(t)\n    def total(self):\n        n = 0\n        for t in self.ts:\n            n += t.n\n        return n\np = P()\np.add(T(1))\np.total()\n",
			"T.__init__(self: __main__:T, n: int) -> None; P.__init__(self: __main__:P) -> None; P.add(self: __main__:P, t: __main__:T) -> None; P.total(self: __main__:P) -> int"},
		{"items-of-items-of-an-attribute", "class P:\n    def __init__(self):\n        self.d = {}\n    def add(self, k, x):\n        self.d.setdefault(k, []).append(x)\n    def first(self, k):\n        return self.d[k][0]\np = P()\np.add(1, 1.5)\np.first(1)\n",
			"P.__init__(self: __main__:P) -> None; P.add(self: __main__:P, k: int, x: float) -> None; P.first(self: __main__:P, k: int) -> float"},
		{"items-of-a-variable", "seen = []\ndef note(x):\n    seen.append(x)\ndef total():\n    n = 0\n    for x in seen:\n        n += x\n    return n\nnote(2)\ntotal()\n",
			"note(x: int) -> None; total() -> int"},
		{"items-of-an-argument", "def fill(out, n):\n    for i in range(n):\n        out.append(i * 0.5)\ndef total(xs):\n    n = 0.0\n    for x in xs:\n        n += x\n    return n\ndef f(n):\n    xs = []\n    fill(xs, n)\n    return total(xs)\nf(3)\n",
			"fill(out: list[float], n: int) -> None; total(xs: list[float]) -> float; f(n: int) -> float"},
		{"items-of-an-argument-in-an-attribute", "def put(out, x):\n    out.append(x)\nclass P:\n    def __init__(self):\n        self.xs = []\n    def f(self):\n        put(self.xs, 1)\n        return self.xs[0]\nP().f()\n",
			"put(out: list[int], x: int) -> None; P.__init__(self: __main__:P) -> None; P.f(self: __main__:P) -> int"},
		{"a-callee-that-stores-nothing-says-nothing", "def size(xs):\n    return len(xs)\ndef f():\n    xs = [1]\n    ys = [1.5]\n    size(xs)\n    size(ys)\n    return xs[0] + ys[0]\nf()\n",
			"size(xs: list[object]) -> int; f() -> float"},
		// A parameter that only gets None is any object for the function. The
		// attribute holds what the others store there, or None.
		{"attribute-that-starts-as-an-argument-of-None", "class N:\n    def __init__(self, v, next):\n        self.v = v\n        self.next = next\ndef f():\n    a = N(1, None)\n    a.next = N(2, None)\n    n = 0\n    while a is not None:\n        n += a.v\n        a = a.next\n    return n\nf()\n",
			"N.__init__(self: __main__:N, v: int, next: object) -> None; f() -> int"},
		{"items-that-nobody-stores", "class P:\n    def __init__(self):\n        self.xs = []\n        self.n = 1\n    def f(self):\n        for x in self.xs:\n            self.n = x\n        return self.xs\nP().f()\n",
			"P.__init__(self: __main__:P) -> None; P.f(self: __main__:P) -> list[object]"},
		{"call-with-an-unknown-of-a-function-for-any-object", "def g(x):\n    return x\ndef f(y):\n    g(1)\n    return g(y)\n", "g(x: int) -> int; f(y: object) -> int"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := pickSource(t, tt.src, unitProgramOptions())
			var got []string
			for _, v := range p.Modules[0].Report.Verdicts {
				if v.Accepted {
					got = append(got, v.QualName+v.Func.Signature())
				} else {
					got = append(got, v.QualName)
				}
			}
			if got := strings.Join(got, "; "); got != tt.want {
				t.Errorf("%s\nwant %s\n%s", got, tt.want, p)
			}
		})
	}
}

func TestStaleTypes(t *testing.T) {
	src := `
def moved(x):
    return x + 1
def f_changed(x):
    return x + 1
`
	p := recorded("moved 1 x=int\nf_changed 1 x=int\ngone 1 x=int")
	for _, f := range p.Functions {
		f.Line = 77
	}
	p.Functions = append(p.Functions, &aotprofile.Function{Path: "other.py", Name: "f", Hash: "h"})
	prog := pickSource(t, src, profileOptions(p))
	if got := fmt.Sprint(prog.Stale); got != "[{app.py f_changed 77} {app.py gone 77}]" {
		t.Errorf("the stale entries are %s", got)
	}
	requireAccepted(t, prog, "app.py", "moved")
	if !strings.Contains(prog.String(), "functions that changed since their types were recorded:\napp.py:77: f_changed\napp.py:77: gone\n") {
		t.Errorf("the report does not name the stale entries:\n%s", prog)
	}

	path := filepath.Join(t.TempDir(), "app.py")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := aot.PickProgram(path, profileOptions(recorded("moved 1 x=list["))); err == nil || !strings.Contains(err.Error(), `"list["`) {
		t.Errorf("a type that cannot be read: %v", err)
	}
}
