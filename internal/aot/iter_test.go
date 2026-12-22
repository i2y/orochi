package aot

import "testing"

// iterForms are the tests of TestForms for the rules of iter.go.
var iterForms = []formTest{
	{"dict-iteration", "def f(d: dict[str, int]):\n    n = 0\n    for k in d:\n        n += d[k]\n    return n\n", "f",
		[]string{"GetIter(dict[str, int]) -> dict iterator[str]", "ForIter(dict iterator[str]) -> str"}, "int"},
	{"items-pair", "def f(d: dict[str, int]):\n    n = 0\n    for k, v in d.items():\n        n += v\n    return n\n", "f",
		[]string{"GetIter(items view[tuple[str, int]]) -> items iterator[tuple[str, int]]", "ForIter(items iterator[tuple[str, int]]) -> pair[str, int]", "UnpackSequence(pair[str, int]) -> str, int"}, "int"},
	{"items-learned", "def f(xs: list[int]):\n    d = {}\n    t = 0\n    for i in range(3):\n        for k, v in d.items():\n            t += k * v\n        d[i] = i\n    return t\n", "f",
		[]string{"ForIter(items iterator[tuple[int, int]]) -> pair[int, int]", "UnpackSequence(pair[int, int]) -> int, int", "Multiply(int, int) -> int"}, "int"},
	{"items-tuple", "def f(d: dict[str, int]):\n    n = 0\n    for kv in d.items():\n        n += kv[1]\n    return n\n", "f",
		[]string{"ForIter(items iterator[tuple[str, int]]) -> tuple[str, int]"}, "int"},
	{"enumerate", "def f(xs: list[float]):\n    t = 0.0\n    for i, x in enumerate(xs, 1):\n        t += i * x\n    return t\n", "f",
		[]string{"Call(builtin enumerate, NULL, list[float], int) -> enumerate of a sequence[tuple[int, float]]", "UnpackSequence(pair[int, float]) -> int, float"}, "float"},
	{"enumerate-of-zip", "def f(xs: list[int], ys: list[float]):\n    t = 0.0\n    for i, (x, y) in enumerate(zip(xs, ys)):\n        t += i * x * y\n    return t\n", "f",
		[]string{"UnpackSequence(pair[int, tuple[int, float]]) -> int, tuple[int, float]", "UnpackSequence(tuple[int, float]) -> int, float"}, "float"},
	{"zip-of-three", "def f(xs: list[int], s: str):\n    n = 0\n    for x, y, c in zip(xs, xs, s):\n        n += x * y\n    return n\n", "f",
		[]string{"ForIter(zip iterator[tuple[int, int, str]]) -> tuple[int, int, str]"}, "int"},
	{"reversed-range", "def f(n: int):\n    t = 0\n    for i in reversed(range(n)):\n        t += i\n    return t\n", "f",
		[]string{"Call(builtin reversed, NULL, range) -> range iterator", "ForIter(range iterator) -> int"}, "int"},
	{"list-of-items", "def f(d: dict[str, int]):\n    return list(d.items())\n", "f",
		[]string{"Call(builtin list, NULL, items view[tuple[str, int]]) -> list[tuple[str, int]]"}, "list[tuple[str, int]]"},
	{"empty-set", "def f(xs: list[int]):\n    seen = set()\n    for x in xs:\n        seen.add(x)\n    return seen\n", "f",
		[]string{"Call(builtin set, NULL) -> set[int]"}, "set[int]"},
	{"dict-of-zip", "def f(ks: list[str], xs: list[int]):\n    return dict(zip(ks, xs))\n", "f",
		[]string{"Call(builtin dict, NULL, zip of sequences[tuple[str, int]]) -> dict[str, int]"}, "dict[str, int]"},
}

// TestRejectedIterators checks the calls of the builtin types that iter.go
// leaves to the interpreter.
func TestRejectedIterators(t *testing.T) {
	for _, tt := range []struct {
		name, src string
		reason    Reason
		line      int
	}{
		{"enumerate-from-a-float", "def f(xs: list[int]):\n    for i, x in enumerate(xs, 1.5):\n        pass\n    return 1\n", ReasonBuiltinCall, 2},
		{"enumerate-nothing", "def f(n: int):\n    for i, x in enumerate():\n        pass\n    return n\n", ReasonBuiltinCall, 2},
		{"list-of-an-int", "def f(n: int):\n    return list(n)\n", ReasonBuiltinCall, 2},
		{"list-of-two", "def f(xs: list[int]):\n    return list(xs, xs)\n", ReasonBuiltinCall, 2},
		{"set-of-lists", "def f(xs: list[list[int]]):\n    return set(xs)\n", ReasonBuiltinCall, 2},
		{"dict-of-ints", "def f(xs: list[int]):\n    return dict(xs)\n", ReasonBuiltinCall, 2},
		{"reversed-tuple", "def f(t: tuple[int, ...]):\n    for x in reversed(t):\n        pass\n    return 1\n", ReasonBuiltinCall, 2},
		{"rebound", "list = 1\ndef f(xs: list[int]):\n    return list(xs)\n", ReasonCallShape, 3},
	} {
		t.Run(tt.name, func(t *testing.T) { rejected(t, mustPickTyped(t, tt.src), "f", tt.reason, tt.line) })
	}
}
