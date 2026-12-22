package vm

import (
	"math"
	"testing"
)

// The differential tests of enumobject.go: enumerate and reversed,
// compared with CPython 3.14 through bltinT.diff (bltinmodule_test.go).
// Their subclasses and the sequences written in Python are in
// TestBuiltinIterators.

func TestEnumerate(t *testing.T) {
	b := newBltinT(t)
	ts := b.ts
	i, s := MakeInt, bltinStr
	list := func(v Value) Value {
		if v.IsNULL() {
			return NULL
		}
		return b.call("list", v)
	}
	enum := func(args ...Value) Value { return b.call("enumerate", args...) }
	enumKw := func(args []Value, kwnames ...string) Value { return b.callKw("enumerate", args, kwnames...) }
	// reduced is (next(e), e.__reduce__()[1][1]) for the enumerate e.
	reduced := func(e Value) Value {
		return b.seq(func() Value { return PyIter_Next(ts, e) },
			func() Value { return b.item(b.item(b.method(e, "__reduce__"), 1), 1) })
	}
	b.diff("", []bltinCase{
		{"list(enumerate('ab'))", func() Value { return list(enum(s("ab"))) }},
		{"list(enumerate('ab', 5))", func() Value { return list(enum(s("ab"), i(5))) }},
		{"list(enumerate('ab', start=-1))", func() Value { return list(enumKw([]Value{s("ab"), i(-1)}, "start")) }},
		{"list(enumerate('ab', 2**63 - 1))", func() Value { return list(enum(s("ab"), i(math.MaxInt64))) }},
		{"list(enumerate('ab', 2**63 - 2))", func() Value { return list(enum(s("ab"), i(math.MaxInt64-1))) }},
		{"list(enumerate('abc', -2**63))", func() Value { return list(enum(s("abc"), i(math.MinInt64))) }},
		{"list(enumerate('ab', 2**70))", func() Value { return list(enum(s("ab"), bltinPow2(70))) }},
		{"list(enumerate('ab', True))", func() Value { return list(enum(s("ab"), Py_True)) }},
		{"list(enumerate([], 3))", func() Value { return list(enum(b.list(), i(3))) }},
		{"list(enumerate(iterable='ab'))", func() Value { return list(enumKw([]Value{s("ab")}, "iterable")) }},
		{"list(enumerate(start=1, iterable='ab'))", func() Value { return list(enumKw([]Value{i(1), s("ab")}, "start", "iterable")) }},
		{"enumerate()", func() Value { return enum() }},
		{"enumerate('a', 1, 2)", func() Value { return enum(s("a"), i(1), i(2)) }},
		{"enumerate('a', x=1)", func() Value { return enumKw([]Value{s("a"), i(1)}, "x") }},
		{"enumerate('a', start=1, x=1)", func() Value { return enumKw([]Value{s("a"), i(1), i(1)}, "start", "x") }},
		{"enumerate('a', start=1, iterable='b')", func() Value { return enumKw([]Value{s("a"), i(1), s("b")}, "start", "iterable") }},
		{"enumerate('a', iterable='b')", func() Value { return enumKw([]Value{s("a"), s("b")}, "iterable") }},
		{"enumerate(iterable='a', start=2, x=1)", func() Value {
			return enumKw([]Value{s("a"), i(2), i(1)}, "iterable", "start", "x")
		}},
		{"enumerate(start=2)", func() Value { return enumKw([]Value{i(2)}, "start") }},
		{"enumerate('ab', start=1.5)", func() Value { return enumKw([]Value{s("ab"), MakeFloat(1.5)}, "start") }},
		{"enumerate('ab', 'x')", func() Value { return enum(s("ab"), s("x")) }},
		{"enumerate(1)", func() Value { return enum(i(1)) }},
		{"(lambda e: (next(e), e.__reduce__()[1][1]))(enumerate([1, 2], 3))", func() Value { return reduced(enum(b.list(i(1), i(2)), i(3))) }},
		{"(lambda e: (next(e), e.__reduce__()[1][1]))(enumerate([1, 2], 2**70))", func() Value {
			return reduced(enum(b.list(i(1), i(2)), bltinPow2(70)))
		}},
		{"(lambda e: (next(e), e.__reduce__()[1][1]))(enumerate([1, 2], 2**63 - 1))", func() Value {
			return reduced(enum(b.list(i(1), i(2)), i(math.MaxInt64)))
		}},
		{"enumerate([1]).__reduce__()[0]", func() Value { return b.item(b.method(enum(b.list(i(1))), "__reduce__"), 0) }},
		{"len(enumerate([1]).__reduce__())", func() Value { return b.call("len", b.method(enum(b.list(i(1))), "__reduce__")) }},
		{"enumerate.__class_getitem__(int)", func() Value {
			return b.method(b.get("enumerate"), "__class_getitem__", b.get("int"))
		}},
		{"next(enumerate([]))", func() Value { return b.call("next", enum(b.list())) }},
	})
}

func TestReversed(t *testing.T) {
	b := newBltinT(t)
	ts := b.ts
	i, s := MakeInt, bltinStr
	list := func(v Value) Value {
		if v.IsNULL() {
			return NULL
		}
		return b.call("list", v)
	}
	rev := func(args ...Value) Value { return b.call("reversed", args...) }
	t3 := func() Value { return b.tuple(i(1), i(2), i(3)) }
	b.diff("", []bltinCase{
		{"list(reversed([1, 2, 3]))", func() Value { return list(rev(b.list(i(1), i(2), i(3)))) }},
		{"list(reversed('abc'))", func() Value { return list(rev(s("abc"))) }},
		{"list(reversed(range(5)))", func() Value { return list(rev(b.call("range", i(5)))) }},
		{"list(reversed((1, 2)))", func() Value { return list(rev(b.tuple(i(1), i(2)))) }},
		{"list(reversed(()))", func() Value { return list(rev(b.tuple())) }},
		{"list(reversed(b'ab'))", func() Value { return list(rev(bltinBytes("ab"))) }},
		{"reversed(1)", func() Value { return rev(i(1)) }},
		{"reversed({1})", func() Value { return rev(b.call("set", b.list(i(1)))) }},
		{"reversed([1], [2])", func() Value { return rev(b.list(i(1)), b.list(i(2))) }},
		{"reversed()", func() Value { return rev() }},
		{"reversed(seq=[1])", func() Value { return b.callKw("reversed", []Value{b.list(i(1))}, "seq") }},
		{"reversed((1, 2, 3)).__length_hint__()", func() Value { return b.method(rev(t3()), "__length_hint__") }},
		{"(lambda rv: (next(rv), rv.__reduce__()))(reversed((1, 2, 3)))", func() Value {
			rv := rev(t3())
			return b.seq(func() Value { return PyIter_Next(ts, rv) }, func() Value { return b.method(rv, "__reduce__") })
		}},
		{"(lambda rv: (rv.__setstate__(0), list(rv)))(reversed((1, 2, 3)))", func() Value {
			rv := rev(t3())
			return b.seq(func() Value { return b.method(rv, "__setstate__", i(0)) }, func() Value { return list(rv) })
		}},
		{"(lambda rv: (list(rv), rv.__reduce__()))(reversed((1,)))", func() Value {
			rv := rev(b.tuple(i(1)))
			return b.seq(func() Value { return list(rv) }, func() Value { return b.method(rv, "__reduce__") })
		}},
		{"(lambda rv: (rv.__setstate__(10), list(rv)))(reversed((1, 2, 3)))", func() Value {
			rv := rev(t3())
			return b.seq(func() Value { return b.method(rv, "__setstate__", i(10)) }, func() Value { return list(rv) })
		}},
		{"(lambda rv: (rv.__setstate__(-5), list(rv)))(reversed((1, 2)))", func() Value {
			rv := rev(b.tuple(i(1), i(2)))
			return b.seq(func() Value { return b.method(rv, "__setstate__", i(-5)) }, func() Value { return list(rv) })
		}},
		{"(lambda rv: (list(rv), rv.__setstate__(1), list(rv)))(reversed((1, 2)))", func() Value {
			rv := rev(b.tuple(i(1), i(2)))
			return b.seq(func() Value { return list(rv) }, func() Value { return b.method(rv, "__setstate__", i(1)) }, func() Value { return list(rv) })
		}},
		{"(lambda rv: (list(rv), rv.__length_hint__()))(reversed((1, 2)))", func() Value {
			rv := rev(b.tuple(i(1), i(2)))
			return b.seq(func() Value { return list(rv) }, func() Value { return b.method(rv, "__length_hint__") })
		}},
		{"reversed((1,)).__setstate__('a')", func() Value { return b.method(rev(b.tuple(i(1))), "__setstate__", s("a")) }},
		{"reversed((1,)).__setstate__(2**70)", func() Value { return b.method(rev(b.tuple(i(1))), "__setstate__", bltinPow2(70)) }},
		{"type(reversed((1,))).__name__", func() Value { return b.attr(typeValue(Py_TYPE(rev(b.tuple(i(1))))), "__name__") }},
	})
}

// TestReversedReentrant runs a reversed object to its end from the
// __getitem__ or the __len__ of its sequence and then uses what
// __reduce__ gives. Its tuple held no object where the sequence was.
func TestReversedReentrant(t *testing.T) {
	src := `
def t(f, *args):
    try: r = f(*args)
    except Exception as e: print(type(e).__name__, e)
    else: print(r)
class S:
    armed = None
    def end(self):
        it, S.armed = S.armed, None
        if it: print('in', list(it))
    def __len__(self): self.end(); return 4
    def __getitem__(self, i): self.end(); return i
def again(it):
    f, args, *state = it.__reduce__()
    r = f(*args)
    if state: r.__setstate__(*state)
    return list(r)
for f in next, lambda it: it.__setstate__(2):
    for g in again, lambda it: it.__length_hint__(), next, list:
        it = reversed(S())
        S.armed = it
        t(f, it); t(g, it); t(next, it, 'end'); t(again, it)
`
	runOrochiInChild(t, 0, src)
	checkSameAsCPython(t, src)
}
