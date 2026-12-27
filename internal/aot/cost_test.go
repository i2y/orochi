package aot

import (
	"cmp"
	"testing"
)

const costSource = `import enum
class C:
    def __init__(self, v):
        self.v = v
    @property
    def p(self):
        return self.v
    @property
    def q(self):
        return self.v
    @q.setter
    def q(self, v):
        self.v = v
    @classmethod
    def make(cls, v):
        return cls(v)
class Color(enum.Enum):
    RED = 1
def gen(n):
    yield n
def rejected(n):
    async def g(): pass
    with open(n) as h: pass
    return h
`

// TestCosts checks which loops are left to the interpreter, as a call of Python
// code in each turn costs them more than the rest saves, and which are not.
func TestCosts(t *testing.T) {
	for _, tt := range []struct {
		name, src string
		worth     bool
	}{
		{"typed", "    for i in range(n):\n        s += i & 7\n", true},
		{"builtin", "    for i in range(n):\n        s += len(str(i)) & 7\n", true},
		{"function", "    for i in range(n):\n        s += i\n        rejected(i)\n", false},
		{"function-in-much", "    for i in range(n):\n        s = ((s + i) * 3 & 1023) + (i ^ s) - (i | 3) + (s << 1 & 255)\n        rejected(i)\n", true},
		{"property", "    c = C(1)\n    for i in range(n):\n        c.q\n", false},
		{"compiled-property", "    c = C(1)\n    for i in range(n):\n        c.p\n", true},
		{"class-method", "    for i in range(n):\n        s += i\n        C.make(i)\n", false},
		{"generator", "    for i in gen(n):\n        s += 1\n", false},
		{"generator-expression", "    for i in range(n):\n        if any(x == i for x in xs):\n            s += 1\n", false},
		{"enumeration", "    for i in range(n):\n        k = Color.RED\n        if k == Color.RED:\n            s += 1\n", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rep := mustPick(t, costSource+"def f(n: int, xs: list[int]):\n    s = 0\n"+tt.src+"    return s\n")
			seen := false
			for _, l := range rep.Loops {
				if l.Key.QualName != "f" {
					continue
				}
				if seen = true; l.Worth != tt.worth {
					t.Errorf("worth: %v (%d), want %v\n%s", l.Worth, l.saves(), tt.worth, l.Func.Dump())
				}
			}
			if !seen {
				t.Error("no loop")
			}
		})
	}
}

// TestSmall checks of which functions the interpreter does not call the compiled
// code.
func TestSmall(t *testing.T) {
	for _, tt := range []struct {
		name, src string
		small     bool
	}{
		{"nothing", "def f(x: int):\n    return x\n", true},
		{"negative", "def f(x):\n    return -x\n", true},
		{"one-sum", "def f(x: int, y: int):\n    return x + y\n", true},
		{"attributes", "class C:\n    def __init__(self, v: int):\n        self.v = v\n    def f(self):\n        return self.v + self.v + self.v\n", true},
		{"builtin", "def f(x: int, y: int):\n    return max(x, y)\n", false},
		{"many-sums", "def f(x: int, y: int):\n    return (x + y) * (x - y) + (x & 3) - (y | 1) + x * 2\n", false},
		{"sums-after-a-check", "def f(x: int, y: int):\n    if x < 0:\n        raise ValueError(x)\n    return (x + y) * (x - y) + (x & 3) + x * 2\n", false},
		{"loop", "def f(n: int):\n    s = 0\n    for i in range(n):\n        s += i\n    return s\n", false},
		{"recursion", "def f(n: int) -> int:\n    return n if n < 2 else f(n - 1) + f(n - 2)\n", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rep := mustPick(t, tt.src)
			v := cmp.Or(rep.Verdict("f"), rep.Verdict("C.f"))
			if v == nil || v.Func == nil {
				t.Fatal("f is not accepted")
			}
			if small := v.Func.small(); small != tt.small {
				t.Errorf("small: %v (%v), want %v", small, v.Func.gain(make([]bool, len(v.Func.Instrs)), nil), tt.small)
			}
		})
	}
}

// TestEnumerationIsAnObject checks that a class that is an enumeration is loaded
// as any object, since its metaclass has a __call__ and attributes of its own.
func TestEnumerationIsAnObject(t *testing.T) {
	rep := mustPick(t, costSource+"def f(n: int):\n    s = 0\n    for i in range(n):\n        s = (s + i) * 3 & 1023\n        s += (i ^ s) - (i | 3) + (s << 1 & 255)\n        s += Color.RED.value\n        C(i)\n    return s\n")
	kinds := map[string]GlobalKind{}
	for _, l := range rep.Loops {
		for _, g := range l.Func.Globals {
			kinds[g.Name] = g.Kind
		}
	}
	if kinds["Color"] == GlobalClass {
		t.Error("Color is a global of the kind class")
	}
	if kinds["C"] != GlobalClass {
		t.Errorf("C is a global of the kind %v", kinds["C"])
	}
}
