package aot

import "testing"

// TestMixedTypes accepts the functions whose locals, temporaries and results
// have different types on different paths. They are of one type where the paths
// meet, one that any object can have.
func TestMixedTypes(t *testing.T) {
	const class = "class C:\n    def __init__(self, n: int):\n        self.n = n\nclass D(C):\n    pass\n"
	tests := []struct {
		name, src string
		want      string // the signature of f
	}{
		{"one-after-the-other", "def f(n: int) -> int:\n    x = 1\n    y = x + n\n    x = 1.5\n    return y if x > 1.0 else n\n", "(n: int) -> int"},
		{"on-two-ways", "def f(n: int):\n    x = 1\n    if n:\n        x = 1.5\n    return x\n", "(n: int) -> object"},
		{"parameter", "def f(n: int):\n    if n > 3:\n        n = n / 2\n    return n\n", "(n: int) -> object"},
		{"none-and-an-int", "def f(xs: list[int]):\n    last = None\n    for x in xs:\n        last = x\n    return last\n", "(xs: list[int]) -> int | None"},
		{"none-and-an-instance", class + "def f(cs: list[C]):\n    last = None\n    for c in cs:\n        if last is None or c.n > last.n:\n            last = c\n    return last\n",
			"(cs: list[C]) -> C | None"},
		{"two-classes", class + "def f(n: int):\n    c = C(n)\n    if n:\n        c = D(n)\n    return c.n\n", "(n: int) -> int"},
		{"and", "def f(a: int, b: float):\n    return a and b\n", "(a: int, b: float) -> object"},
		{"or", "def f(a: int, b: str):\n    return a or b\n", "(a: int, b: str) -> object"},
		{"conditional", "def f(c: bool, a: int):\n    return (a if c else None) is None\n", "(c: bool, a: int) -> bool"},
		{"results", "def f(n: int):\n    if n:\n        return 1\n    return 1.5\n", "(n: int) -> object"},
		{"end-of-the-function", "def f(n: int):\n    if n:\n        return 1\n", "(n: int) -> int | None"},
		{"containers", "def f(n: int):\n    x = [n]\n    if n:\n        x = (n,)\n    return x\n", "(n: int) -> object"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			accepted(t, mustPick(t, tt.src), "f", tt.want)
		})
	}
}
