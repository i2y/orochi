package aot

import (
	"math/big"
	"testing"

	"github.com/i2y/orochi/internal/ast"
	"github.com/i2y/orochi/internal/bytecode"
	"github.com/i2y/orochi/internal/pyimports"
)

// TestDefs checks which defs the picker takes, wherever they stand and
// whatever their parameters are, and the types of the parameters.
func TestDefs(t *testing.T) {
	tests := []struct{ name, src, qual, sig string }{
		{"method", "class K:\n    def f(self, n: int) -> int:\n        return n\n", "K.f", "(self: K, n: int) -> int"},
		{"method-annotated", "class K:\n    def f(self: int) -> int:\n        return self\n", "K.f", "(self: int) -> int"},
		{"method-of-nested-class", "class K:\n    class L:\n        def f(self):\n            return self\n", "K.L.f", "(self: K.L) -> K.L"},
		{"method-of-class-in-function", "def g():\n    class K:\n        def f(self): pass\n", "g.<locals>.K.f", "(self: g.<locals>.K) -> None"},
		{"method-without-self", "class K:\n    def f() -> int:\n        return 1\n", "K.f", "() -> int"},
		{"method-other-self", "class K:\n    def f(this, other):\n        return other\n", "K.f", "(this: K, other: object) -> object"},
		{"static-method", "class K:\n    @staticmethod\n    def f(n: int, m) -> int:\n        return n\n", "K.f", "(n: int, m: object) -> int"},
		{"class-method", "class K:\n    @classmethod\n    def f(cls):\n        return cls\n", "K.f", "(cls: object) -> object"},
		{"property", "class K:\n    @property\n    def f(self):\n        return self\n", "K.f", "(self: K) -> K"},
		{"new", "class K:\n    def __new__(cls, n: int):\n        return n\n", "K.__new__", "(cls: object, n: int) -> int"},
		{"function-in-method", "class K:\n    def f(self):\n        def g(self):\n            return self\n", "K.f.<locals>.g", "(self: object) -> object"},
		{"decorated", "def d(g):\n    return g\n@d\n@d\ndef f(n: int) -> int:\n    return n\n", "f", "(n: int) -> int"},
		{"in-if", "if True:\n    def f(n: int) -> int:\n        return n\n", "f", "(n: int) -> int"},
		{"in-try", "try:\n    pass\nexcept OSError:\n    def f(n: int) -> int:\n        return n\n", "f", "(n: int) -> int"},
		{"in-function", "def g(n: int):\n    def f(m: int) -> int:\n        return m\n    return n\n", "g.<locals>.f", "(m: int) -> int"},
		{"type-parameters", "def f[T](n: int) -> int:\n    return n\n", "f", "(n: int) -> int"},
		{"defaults", "def f(a: int, b: int = 1) -> int:\n    return a + b\n", "f", "(a: int, b: int) -> int"},
		{"defaults-by-position", "def f(a: int = 1, /) -> int:\n    return a\n", "f", "(a: int) -> int"},
		{"varargs", "def f(*args: int) -> int:\n    return 1\n", "f", "(args: tuple[int, ...]) -> int"},
		{"kwargs", "def f(**kw: int) -> int:\n    return 1\n", "f", "(kw: dict[str, int]) -> int"},
		{"kwonly", "def f(a: int, *, b: int) -> int:\n    return a\n", "f", "(a: int, b: int) -> int"},
		{"no-annotation", "def f(a, b: int):\n    return b\n", "f", "(a: object, b: int) -> int"},
		{"other-annotation", "def f(a: complex, b: list[complex]):\n    return a\n", "f", "(a: object, b: list[object]) -> object"},
		{"bytes-annotation", "def f(a: bytes, b: list[bytearray]):\n    return a\n", "f", "(a: bytes, b: list[bytearray]) -> bytes"},
		{"none-annotation", "def f(a: None):\n    return a\n", "f", "(a: object) -> object"},
		{"quoted-annotation", "def f(a: 'int'):\n    return a\n", "f", "(a: int) -> int"},
		{"dotted-annotation", "import builtins\ndef f(a: builtins.int):\n    return a\n", "f", "(a: int) -> int"},
		{"class-annotation", "class K: pass\ndef f(a: K, b: 'K | None'):\n    return a\n", "f", "(a: K, b: K | None) -> K"},
		{"annotations", "from typing import Optional as O\nclass K: pass\ndef f(a: list[K], b: dict[str, list[int]], c: O[K], d: 'K | None', e: tuple[int, str]):\n    pass\n", "f",
			"(a: list[K], b: dict[str, list[int]], c: K | None, d: K | None, e: tuple[int, str]) -> None"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			accepted(t, mustPick(t, tt.src), tt.qual, tt.sig)
		})
	}
}

// TestCallsOfDefs checks which defs a call of the name reaches, and what an
// argument may be.
func TestCallsOfDefs(t *testing.T) {
	tests := []struct {
		name, src string
		reason    Reason // of f; "" where it is accepted
		sig       string
	}{
		{"any-object", "def g(x):\n    return x\ndef f(n: int):\n    return g(n)\n", "", "(n: int) -> int"},
		{"any-object-of-any-object", "def g(x):\n    return x\ndef f(n):\n    return g(n)\n", "", "(n: object) -> object"},
		{"any-object-list", "def g(x, y):\n    return y is None\ndef f(xs: list[int]):\n    return g(xs, None)\n", "", "(xs: list[int]) -> bool"},
		{"object-for-int", "def g(x: int):\n    return x\ndef f(n):\n    return g(n)\n", "", "(n: object) -> int"},
		{"optional-for-int", "def g(x: int):\n    return x\ndef f(n: int | None):\n    return g(n)\n", "", "(n: int | None) -> int"},
		{"float-for-int", "def g(x: int):\n    return x\ndef f(n: float):\n    return g(n)\n", ReasonCallArgs, ""},
		{"optional-float-for-int", "def g(x: int):\n    return x\ndef f(n: float | None):\n    return g(n)\n", ReasonCallArgs, ""},
		{"all-arguments", "def g(x: int, y: int = 2):\n    return x + y\ndef f(n: int):\n    return g(n, n)\n", "", "(n: int) -> int"},
		{"default-used", "def g(x: int, y: int = 2):\n    return x + y\ndef f(n: int):\n    return g(n)\n", "", "(n: int) -> int"},
		{"default-of-another-type", "def g(x: int, y: int = None):\n    return x\ndef f(n: int):\n    return g(n)\n", ReasonCallArgs, ""},
		{"default-expression", "def g(x: int, y: int = len('a')):\n    return x + y\ndef f(n: int):\n    return g(n)\n", "", "(n: int) -> int"},
		{"no-default", "def g(x: int, y: int):\n    return x + y\ndef f(n: int):\n    return g(n)\n", ReasonCallArgs, ""},
		{"keyword", "def g(x: int, y):\n    return x\ndef f(n: int):\n    return g(y=None, x=n)\n", "", "(n: int) -> int"},
		{"keyword-only", "def g(x: int, *, y: int = 2):\n    return x\ndef f(n: int):\n    return g(n)\n", "", "(n: int) -> int"},
		{"keyword-only-by-position", "def g(x: int, *, y: int = 2):\n    return x\ndef f(n: int):\n    return g(n, n)\n", ReasonCallArgs, ""},
		{"varargs", "def g(*x):\n    return x\ndef f(n: int):\n    return g(n)\n", "", "(n: int) -> tuple[object, ...]"},
		{"in-if", "if __debug__:\n    def g(x: int):\n        return x\ndef f(n: int):\n    return g(n)\n", "", "(n: int) -> int"},
		{"in-if-and-else", "if __name__:\n    def g(x: int):\n        return x\nelse:\n    def g(x: int):\n        return -x\ndef f(n: int):\n    return g(n)\n", ReasonGlobalRebound, ""},
		{"decorated", "def d(g):\n    return g\n@d\ndef g(x: int):\n    return x\ndef f(n: int):\n    return g(n)\n", "", "(n: int) -> int"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rep := mustPick(t, tt.src)
			if tt.reason == "" {
				accepted(t, rep, "f", tt.sig)
				return
			}
			v := rep.Verdict("f")
			if v.Accepted || v.Reason != tt.reason {
				t.Errorf("f: accepted %v, reason %s (%s), want %s", v.Accepted, v.Reason, v.Message, tt.reason)
			}
		})
	}
}

// TestDefaults checks the constants of defaults.
func TestDefaults(t *testing.T) {
	m, _, err := pyimports.Compile("t.py", []byte("def f(p=1, /, a=-2, b=-0.0, *, c, d=None, e=True, g='x', h=b'y', i=2**70, j=-9223372036854775808, k=9223372036854775808, l=(), m=x, n=~1, **kw): pass\n"), nil)
	if err != nil {
		t.Fatal(err)
	}
	sig := signature(m.Body[0].(*ast.FunctionDef).Args)
	want := []struct {
		name string
		kind paramKind
		c    string // the constant, "-" for a parameter without a default, "?" for a default that is none
	}{
		{"p", paramPosOnly, "1"}, {"a", paramPlain, "-2"}, {"b", paramPlain, "-0"}, {"c", paramKwOnly, "-"}, {"d", paramKwOnly, "None"},
		{"e", paramKwOnly, "true"}, {"g", paramKwOnly, `"x"`}, {"h", paramKwOnly, `b"y"`}, {"i", paramKwOnly, "?"},
		{"j", paramKwOnly, "-9223372036854775808"}, {"k", paramKwOnly, "9223372036854775808 big"}, {"l", paramKwOnly, "?"}, {"m", paramKwOnly, "?"},
		{"n", paramKwOnly, "?"}, {"kw", paramKwargs, "-"},
	}
	if len(sig) != len(want) {
		t.Fatalf("%d parameters, want %d", len(sig), len(want))
	}
	for i, w := range want {
		p := &sig[i]
		got := "-"
		if p.value != nil {
			got = "?"
			if c, ok := p.constant(); ok {
				got = defaultText(c)
			}
		}
		if p.name != w.name || p.kind != w.kind || got != w.c {
			t.Errorf("parameter %d: %s of kind %d with the default %s, want %+v", i, p.name, p.kind, got, w)
		}
	}
}

func defaultText(c bytecode.Const) string {
	switch c.Kind {
	case bytecode.ConstNone:
		return "None"
	case bytecode.ConstBool:
		if c.Bool {
			return "true"
		}
		return "false"
	case bytecode.ConstFloat:
		return new(big.Float).SetFloat64(c.Float).String()
	case bytecode.ConstInt:
		if c.Big != nil {
			return c.Big.String() + " big"
		}
		return big.NewInt(c.Int).String()
	}
	return constText(c)
}
