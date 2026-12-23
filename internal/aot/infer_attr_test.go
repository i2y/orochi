package aot

import (
	"slices"
	"testing"
)

// attributeForms are the tests of TestForms for the attributes of objects.
var attributeForms = []formTest{
	{"attribute-stored", "class C:\n    def __init__(self, a: int, b):\n        self.a = a\n        self.b = b\n        self.c = 1.5\ndef f(c: C):\n    return c.a, c.b, c.c\n", "f",
		[]string{"LoadAttr(C) -> int", "LoadAttr(C) -> object", "LoadAttr(C) -> float"}, "tuple[int, object, float]"},
	{"attribute-later", "class C:\n    def get(self):\n        return self.n\n    def put(self, n: int):\n        self.n = n\n", "C.get",
		[]string{"LoadAttr(C) -> int"}, "int"},
	{"attribute-of-itself", "class C:\n    def grow(self):\n        self.n = self.n + 1\n        return self.n\n    def put(self):\n        self.n = 0\n", "C.grow",
		[]string{"LoadAttr(C) -> int", "Add(int, int) -> int", "StoreAttr(C, int)", "LoadAttr(C) -> int"}, "int"},
	{"attribute-of-two-types", "class C:\n    def __init__(self):\n        self.n = 0\n    def put(self):\n        self.n = 'a'\ndef f(c: C):\n    return c.n\n", "f",
		[]string{"LoadAttr(C) -> object"}, "object"},
	{"attribute-or-none", "class C:\n    def __init__(self):\n        self.next = None\n    def put(self, c: C):\n        self.next = c\ndef f(c: C):\n    return c.next.next\n", "f",
		[]string{"LoadAttr(C) -> C | None", "LoadAttr(C | None) -> C | None"}, "C | None"},
	{"attribute-only-none", "class C:\n    def __init__(self):\n        self.next = None\ndef f(c: C):\n    return c.next\n", "f",
		[]string{"LoadAttr(C) -> object"}, "object"},
	{"attribute-from-nowhere", "class C:\n    pass\ndef f(c: C):\n    return c.x\n", "f",
		[]string{"LoadAttr(C) -> object generic"}, "object"},
	{"attribute-declared", "class C:\n    x: float\n    xs: list[int]\n    def __init__(self, x):\n        self.x = x\n        self.xs = []\ndef f(c: C):\n    return c.x, c.xs\n", "f",
		[]string{"LoadAttr(C) -> float", "LoadAttr(C) -> list[int]"}, "tuple[float, list[int]]"},
	{"attribute-declared-none", "class C:\n    x: None = None\n    y: None\n    def f(self):\n        return self.x, self.y\n", "C.f",
		[]string{"LoadAttr(C) -> None", "LoadAttr(C) -> None"}, "tuple[None, None]"},
	{"attribute-of-a-class", "class C:\n    n = 5\n    def f(self):\n        return self.n\n", "C.f",
		[]string{"LoadAttr(C) -> int"}, "int"},
	{"method-as-a-value", "class C:\n    def g(self): pass\n    def f(self):\n        return self.g\n", "C.f",
		[]string{"LoadAttr(C) -> object generic"}, "object"},
	{"property", "class C:\n    @property\n    def g(self): return 1\n    def f(self):\n        self.g = 1\n        return self.g\n", "C.f",
		[]string{"StoreAttr(C, int) generic", "LoadAttr(C) -> object generic"}, "object"},
	{"property-by-a-call", "class C:\n    def __init__(self):\n        self._n = 1\n    def get(self): return self._n\n    def put(self, n): self._n = n\n    n = property(get, put)\ndef f(c: C):\n    c.n = 1\n    return c.n, c._n\n", "f",
		[]string{"StoreAttr(C, int) generic", "LoadAttr(C) -> object generic", "LoadAttr(C) -> object"}, "tuple[object, object]"},
	{"property-of-a-derived-class", "class A:\n    def __init__(self):\n        self.n = 1\n        self.m = 2\nclass B(A):\n    def get(self): return 'b'\n    def put(self, n): pass\n    n = property(get, put)\ndef f(a: A):\n    return a.n, a.m\n", "f",
		[]string{"LoadAttr(A) -> object generic", "LoadAttr(A) -> int"}, "tuple[object, int]"},
	// The last assignment of the class statement counts.
	{"property-replaced", "class C:\n    def get(self): return 1\n    n = property(get)\n    n = 2\ndef f(c: C):\n    return c.n\n", "f",
		[]string{"LoadAttr(C) -> object"}, "object"},
	{"getattr", "class C:\n    def __init__(self):\n        self.x = 1\n    def __getattr__(self, name): return 1\ndef f(c: C):\n    c.x = 1\n    return c.x\n", "f",
		[]string{"StoreAttr(C, int)", "LoadAttr(C) -> object generic"}, "object"},
	{"setattr", "class C:\n    x = 1\n    def __setattr__(self, name, v): pass\ndef f(c: C):\n    c.x = 1\n    return c.x\n", "f",
		[]string{"StoreAttr(C, int) generic", "LoadAttr(C) -> int"}, "int"},

	// Bases, derived classes, and the classes that these mix in.
	{"attribute-of-a-base", "class A:\n    def __init__(self):\n        self.x = 1\nclass B(A):\n    def f(self):\n        return self.x\n", "B.f",
		[]string{"LoadAttr(B) -> int"}, "int"},
	{"attribute-of-a-derived-class", "class A:\n    def f(self):\n        return self.x\nclass B(A):\n    def __init__(self):\n        self.x = 1\nclass C(A):\n    x = 2.5\n", "A.f",
		[]string{"LoadAttr(A) -> object"}, "object"},
	{"attribute-of-a-sibling", "class A:\n    pass\nclass B(A):\n    def f(self):\n        self.x = 1\n        return self.x\nclass C(A):\n    x = 2.5\n", "B.f",
		[]string{"LoadAttr(B) -> int"}, "int"},
	{"attribute-of-a-mixin", "class M:\n    def __init__(self):\n        self.x = 1\nclass A:\n    def f(self):\n        return self.x\nclass B(A, M):\n    pass\n", "A.f",
		[]string{"LoadAttr(A) -> int"}, "int"},

	// Stores into objects of which nothing is known.
	{"attribute-of-any-object", "class C:\n    def __init__(self):\n        self.x = 1\n        self.y = 2\nclass D:\n    x = 1\n    y = 2\ndef put(o, v):\n    o.x = 1.5\n    o.y = v\ndef f(c: C):\n    return c.x, c.y\n", "f",
		[]string{"LoadAttr(C) -> object", "LoadAttr(C) -> int"}, "tuple[object, int]"},
	// Only C has an attribute x, so o is one, and y gets any object.
	{"attribute-of-a-guessed-object", "class C:\n    def __init__(self):\n        self.x = 1\n        self.y = 2\ndef put(o, v):\n    o.x = 1.5\n    o.y = v\ndef f(c: C):\n    return c.x, c.y\n", "f",
		[]string{"LoadAttr(C) -> object", "LoadAttr(C) -> object"}, "tuple[object, object]"},

	{"attribute-of-none", "def f():\n    v = None\n    v.x = 1\n    return v.x\n", "f",
		[]string{"StoreAttr(None, int)"}, "never"},
	{"optional", "class C:\n    x = 1\ndef f(c: C | None):\n    a = c.x\n    return a, c\n", "f",
		[]string{"LoadAttr(C | None) -> int", "BuildTuple(int, C) -> tuple[int, C]"}, "tuple[int, C]"},
}

// TestFieldRounds checks that the types of attributes start again from
// nothing in each round of the analysis.
func TestFieldRounds(t *testing.T) {
	unit := analyzed(t, "m.py", []byte("class C:\n    def __init__(self):\n        self.x = 1\n    def f(self):\n        return self.x, self.y\n"))
	table := unit.mi.classes
	c := table.classes["C"]
	c.attr("x").stored = TypeObject
	table.loose["x"] = &attribute{stored: TypeStr}
	fixedPoint([]*pickUnit{unit}, table)
	if typ, ok := c.field("x"); !ok || typ.Kind != KindInt {
		t.Errorf("C.x: %s, %v", typ, ok)
	}
	if _, ok := c.field("y"); ok {
		t.Error("C.y, which nothing stores, has a type")
	}
	if !slices.Equal(table.order, []*class{c}) {
		t.Errorf("classes: %s", classNames(table.order))
	}
}
