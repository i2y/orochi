package vm

import (
	"math"
	"testing"
)

// The differential tests of rangeobject.go: range objects, their methods,
// and the iterators of both kinds (C longs and Python ints), compared with
// CPython 3.14 through bltinT.diff (bltinmodule_test.go).

func TestRange(t *testing.T) {
	b := newBltinT(t)
	ts := b.ts
	i, s, f := MakeInt, bltinStr, MakeFloat
	p2 := bltinPow2
	rng := func(args ...Value) Value { return b.call("range", args...) }
	list := func(v Value) Value {
		if v.IsNULL() {
			return NULL
		}
		return b.call("list", v)
	}
	rev := func(v Value) Value {
		if v.IsNULL() {
			return NULL
		}
		return b.call("reversed", v)
	}
	sl := func(start, stop, step Value) Value { return PySlice_New(start, stop, step) }
	get := func(o, k Value) Value {
		if o.IsNULL() {
			return NULL
		}
		return PyObject_GetItem(ts, o, k)
	}
	eq := func(a, c Value, op int) Value {
		if a.IsNULL() || c.IsNULL() {
			return NULL
		}
		return PyObject_RichCompare(ts, a, c, op)
	}
	hashEq := func(a, c Value) Value {
		ha, hc := b.call("hash", a), b.call("hash", c)
		return eq(ha, hc, Py_EQ)
	}
	// it returns the iterator of the range made of args, after next() n
	// times.
	it := func(n int, args ...Value) Value {
		r := rng(args...)
		if r.IsNULL() {
			return NULL
		}
		v := PyObject_GetIter(ts, r)
		for ; n > 0 && !v.IsNULL(); n-- {
			if PyIter_Next(ts, v).IsNULL() {
				return NULL
			}
		}
		return v
	}
	// setstate is (it.__setstate__(state), list(it)).
	setstate := func(v, state Value) Value {
		return b.seq(func() Value { return b.method(v, "__setstate__", state) }, func() Value { return list(v) })
	}
	none := Py_None
	minus := func(v Value) Value { return PyNumber_Negative(ts, v) }
	b.diff("", []bltinCase{
		{"range(10)", func() Value { return rng(i(10)) }},
		{"range(1, 10, 2)", func() Value { return rng(i(1), i(10), i(2)) }},
		{"range(-5)", func() Value { return rng(i(-5)) }},
		{"range(True)", func() Value { return rng(Py_True) }},
		{"range(2**70)", func() Value { return rng(p2(70)) }},
		{"range(0, 10, 3)[1:]", func() Value { return get(rng(i(0), i(10), i(3)), sl(i(1), none, none)) }},
		{"list(range(1, 10, 3))", func() Value { return list(rng(i(1), i(10), i(3))) }},
		{"list(range(10, 0, -3))", func() Value { return list(rng(i(10), i(0), i(-3))) }},
		{"list(range(0))", func() Value { return list(rng(i(0))) }},
		{"list(range(5, 1))", func() Value { return list(rng(i(5), i(1))) }},
		{"list(range(-3, 3))", func() Value { return list(rng(i(-3), i(3))) }},
		{"len(range(1, 10, 3))", func() Value { return b.call("len", rng(i(1), i(10), i(3))) }},
		{"len(range(10, 0, -3))", func() Value { return b.call("len", rng(i(10), i(0), i(-3))) }},
		{"len(range(2**70))", func() Value { return b.call("len", rng(p2(70))) }},
		{"len(range(0, 2**63, 2))", func() Value { return b.call("len", rng(i(0), p2(63), i(2))) }},
		{"len(range(-2**63, 2**63 - 1))", func() Value { return b.call("len", rng(i(math.MinInt64), i(math.MaxInt64))) }},
		{"range(2**70)[2**69]", func() Value { return get(rng(p2(70)), p2(69)) }},
		{"range(10)[-1]", func() Value { return get(rng(i(10)), i(-1)) }},
		{"range(10)[10]", func() Value { return get(rng(i(10)), i(10)) }},
		{"range(10)[-11]", func() Value { return get(rng(i(10)), i(-11)) }},
		{"range(10)['a']", func() Value { return get(rng(i(10)), s("a")) }},
		{"range(2**70)[-1]", func() Value { return get(rng(p2(70)), i(-1)) }},
		{"range(0, 2**70, 3)[2**65]", func() Value { return get(rng(i(0), p2(70), i(3)), p2(65)) }},
		{"range(10)[True]", func() Value { return get(rng(i(10)), Py_True) }},
		{"range(10)[2**70]", func() Value { return get(rng(i(10)), p2(70)) }},
		{"range(10)[-2**70]", func() Value { return get(rng(i(10)), minus(p2(70))) }},
		{"range(2**70)[-2**71]", func() Value { return get(rng(p2(70)), minus(p2(71))) }},
		{"range(10, 0, -2)[3]", func() Value { return get(rng(i(10), i(0), i(-2)), i(3)) }},
		{"range(10)[2:8:2]", func() Value { return get(rng(i(10)), sl(i(2), i(8), i(2))) }},
		{"range(10)[::-1]", func() Value { return get(rng(i(10)), sl(none, none, i(-1))) }},
		{"range(0, 20, 3)[-3:]", func() Value { return get(rng(i(0), i(20), i(3)), sl(i(-3), none, none)) }},
		{"range(10)[::0]", func() Value { return get(rng(i(10)), sl(none, none, i(0))) }},
		{"range(2**70)[::2**68]", func() Value { return get(rng(p2(70)), sl(none, none, p2(68))) }},
		{"range(10)[5:2]", func() Value { return get(rng(i(10)), sl(i(5), i(2), none)) }},
		{"range(10)[-100:100]", func() Value { return get(rng(i(10)), sl(i(-100), i(100), none)) }},
		{"range(10, 0, -3)[::-2]", func() Value { return get(rng(i(10), i(0), i(-3)), sl(none, none, i(-2))) }},
		{"range(10)['a':]", func() Value { return get(rng(i(10)), sl(s("a"), none, none)) }},
		{"3 in range(10)", func() Value { return b.contains(rng(i(10)), i(3)) }},
		{"3.0 in range(10)", func() Value { return b.contains(rng(i(10)), f(3)) }},
		{"'a' in range(3)", func() Value { return b.contains(rng(i(3)), s("a")) }},
		{"2**70 in range(2**71)", func() Value { return b.contains(rng(p2(71)), p2(70)) }},
		{"True in range(2)", func() Value { return b.contains(rng(i(2)), Py_True) }},
		{"5 in range(0, 10, 2)", func() Value { return b.contains(rng(i(0), i(10), i(2)), i(5)) }},
		{"-1 in range(0, -10, -1)", func() Value { return b.contains(rng(i(0), i(-10), i(-1)), i(-1)) }},
		{"-10 in range(0, -10, -1)", func() Value { return b.contains(rng(i(0), i(-10), i(-1)), i(-10)) }},
		{"9 in range(10, 0, -1)", func() Value { return b.contains(rng(i(10), i(0), i(-1)), i(9)) }},
		{"0 in range(10, 0, -1)", func() Value { return b.contains(rng(i(10), i(0), i(-1)), i(0)) }},
		{"range(10).index(3)", func() Value { return b.method(rng(i(10)), "index", i(3)) }},
		{"range(10).index(10)", func() Value { return b.method(rng(i(10)), "index", i(10)) }},
		{"range(0, 10, 2).index(4)", func() Value { return b.method(rng(i(0), i(10), i(2)), "index", i(4)) }},
		{"range(0, 10, 2).index(3)", func() Value { return b.method(rng(i(0), i(10), i(2)), "index", i(3)) }},
		{"range(10).index(3.0)", func() Value { return b.method(rng(i(10)), "index", f(3)) }},
		{"range(10).index('a')", func() Value { return b.method(rng(i(10)), "index", s("a")) }},
		{"range(10).index()", func() Value { return b.method(rng(i(10)), "index") }},
		{"range(2**70).index(2**69)", func() Value { return b.method(rng(p2(70)), "index", p2(69)) }},
		{"range(10).count(3)", func() Value { return b.method(rng(i(10)), "count", i(3)) }},
		{"range(10).count(3.0)", func() Value { return b.method(rng(i(10)), "count", f(3)) }},
		{"range(10).count(11)", func() Value { return b.method(rng(i(10)), "count", i(11)) }},
		{"range(0) == range(5, 5)", func() Value { return eq(rng(i(0)), rng(i(5), i(5)), Py_EQ) }},
		{"range(0, 10, 2) == range(0, 9, 2)", func() Value { return eq(rng(i(0), i(10), i(2)), rng(i(0), i(9), i(2)), Py_EQ) }},
		{"range(1) == range(1, 2, 5)", func() Value { return eq(rng(i(1)), rng(i(1), i(2), i(5)), Py_EQ) }},
		{"range(0, 1) == range(0, 2, 5)", func() Value { return eq(rng(i(0), i(1)), rng(i(0), i(2), i(5)), Py_EQ) }},
		{"range(10) == range(11)", func() Value { return eq(rng(i(10)), rng(i(11)), Py_EQ) }},
		{"range(3) == [0, 1, 2]", func() Value { return eq(rng(i(3)), b.list(i(0), i(1), i(2)), Py_EQ) }},
		{"range(3) < range(4)", func() Value { return eq(rng(i(3)), rng(i(4)), Py_LT) }},
		{"range(3) != range(3)", func() Value { return eq(rng(i(3)), rng(i(3)), Py_NE) }},
		{"range(0, 3, 2) == range(0, 4, 2)", func() Value { return eq(rng(i(0), i(3), i(2)), rng(i(0), i(4), i(2)), Py_EQ) }},
		{"range(1, 3) == range(2, 4)", func() Value { return eq(rng(i(1), i(3)), rng(i(2), i(4)), Py_EQ) }},
		{"hash(range(0)) == hash(range(5, 5))", func() Value { return hashEq(rng(i(0)), rng(i(5), i(5))) }},
		{"hash(range(1, 2, 5)) == hash(range(1, 2))", func() Value { return hashEq(rng(i(1), i(2), i(5)), rng(i(1), i(2))) }},
		{"hash(range(3))", func() Value { return b.call("hash", rng(i(3))) }},
		{"hash(range(0))", func() Value { return b.call("hash", rng(i(0))) }},
		{"hash(range(7, 8))", func() Value { return b.call("hash", rng(i(7), i(8))) }},
		{"hash(range(2**70))", func() Value { return b.call("hash", rng(p2(70))) }},
		{"bool(range(0))", func() Value { return b.call("bool", rng(i(0))) }},
		{"bool(range(2**70))", func() Value { return b.call("bool", rng(p2(70))) }},
		{"range(1, 10, 2).start", func() Value { return b.attr(rng(i(1), i(10), i(2)), "start") }},
		{"range(1, 10, 2).stop", func() Value { return b.attr(rng(i(1), i(10), i(2)), "stop") }},
		{"range(5).step", func() Value { return b.attr(rng(i(5)), "step") }},
		{"range(True, 3).start", func() Value { return b.attr(rng(Py_True, i(3)), "start") }},
		{"range(1, 10, 2).__reduce__()", func() Value { return b.method(rng(i(1), i(10), i(2)), "__reduce__") }},
		{"range(1, 10, 2).__reversed__().__reduce__()", func() Value {
			return b.method(b.method(rng(i(1), i(10), i(2)), "__reversed__"), "__reduce__")
		}},
		{"range()", func() Value { return rng() }},
		{"range(1, 2, 3, 4)", func() Value { return rng(i(1), i(2), i(3), i(4)) }},
		{"range(1.5)", func() Value { return rng(f(1.5)) }},
		{"range(1, 2, 0)", func() Value { return rng(i(1), i(2), i(0)) }},
		{"range(stop=3)", func() Value { return b.callKw("range", []Value{i(3)}, "stop") }},
		{"range(1, 'a')", func() Value { return rng(i(1), s("a")) }},
		{"range(1, 2, 'a')", func() Value { return rng(i(1), i(2), s("a")) }},
		{"list(reversed(range(1, 10, 3)))", func() Value { return list(rev(rng(i(1), i(10), i(3)))) }},
		{"list(range(2**63 - 2, 2**63 + 1))", func() Value {
			return list(rng(i(math.MaxInt64-1), PyNumber_Add(ts, p2(63), i(1))))
		}},
		{"list(reversed(range(2**63 - 2, 2**63 + 1)))", func() Value {
			return list(rev(rng(i(math.MaxInt64-1), PyNumber_Add(ts, p2(63), i(1)))))
		}},
		{"list(range(-2**63, -2**63 + 3))", func() Value { return list(rng(i(math.MinInt64), i(math.MinInt64+3))) }},
		{"list(reversed(range(-2**63, -2**63 + 3)))", func() Value { return list(rev(rng(i(math.MinInt64), i(math.MinInt64+3)))) }},
		{"list(range(0, -2**63, -2**62))", func() Value { return list(rng(i(0), i(math.MinInt64), i(-1<<62))) }},
		{"list(reversed(range(0, -2**63, -2**62)))", func() Value { return list(rev(rng(i(0), i(math.MinInt64), i(-1<<62)))) }},
		{"list(reversed(range(0, 2**64, 2**62)))", func() Value { return list(rev(rng(i(0), p2(64), i(1<<62)))) }},
		{"list(range(2**64, 2**64 + 3))", func() Value { return list(rng(p2(64), PyNumber_Add(ts, p2(64), i(3)))) }},
		{"list(range(-2**63 - 1, -2**63 + 1))", func() Value {
			return list(rng(PyNumber_Subtract(ts, i(math.MinInt64), i(1)), i(math.MinInt64+1)))
		}},
		{"list(reversed(range(-2**63 - 1, -2**63 + 1)))", func() Value {
			return list(rev(rng(PyNumber_Subtract(ts, i(math.MinInt64), i(1)), i(math.MinInt64+1))))
		}},
		{"list(range(5, 0, -2))", func() Value { return list(rng(i(5), i(0), i(-2))) }},
		{"list(reversed(range(5, 0, -2)))", func() Value { return list(rev(rng(i(5), i(0), i(-2)))) }},
		{"list(range(0, 2**63 - 1, 2**62))", func() Value { return list(rng(i(0), i(math.MaxInt64), i(1<<62))) }},
		{"list(reversed(range(0, 2**63 - 1, 2**62)))", func() Value { return list(rev(rng(i(0), i(math.MaxInt64), i(1<<62)))) }},
		{"list(range(2**63 - 1, -2**63, -2**63))", func() Value { return list(rng(i(math.MaxInt64), i(math.MinInt64), i(math.MinInt64))) }},
		{"list(reversed(range(2**63 - 1, -2**63, -2**63)))", func() Value {
			return list(rev(rng(i(math.MaxInt64), i(math.MinInt64), i(math.MinInt64))))
		}},
		{"list(reversed(range(-2**63, 2**63 - 1, 2**63 - 1)))", func() Value {
			return list(rev(rng(i(math.MinInt64), i(math.MaxInt64), i(math.MaxInt64))))
		}},
		{"list(range(0, 10, 2**70))", func() Value { return list(rng(i(0), i(10), p2(70))) }},
		{"list(reversed(range(0, 10, 2**70)))", func() Value { return list(rev(rng(i(0), i(10), p2(70)))) }},
		{"(lambda it: (next(it), it.__length_hint__()))(iter(range(5)))", func() Value {
			v := it(0, i(5))
			return b.seq(func() Value { return PyIter_Next(ts, v) }, func() Value { return b.method(v, "__length_hint__") })
		}},
		{"(lambda it: (next(it), it.__reduce__()))(iter(range(1, 10, 2)))", func() Value {
			v := it(0, i(1), i(10), i(2))
			return b.seq(func() Value { return PyIter_Next(ts, v) }, func() Value { return b.method(v, "__reduce__") })
		}},
		{"(lambda it: (list(it), it.__reduce__()))(iter(range(1, 10, 2)))", func() Value {
			v := it(0, i(1), i(10), i(2))
			return b.seq(func() Value { return list(v) }, func() Value { return b.method(v, "__reduce__") })
		}},
		{"(lambda it: (it.__setstate__(3), list(it)))(iter(range(5)))", func() Value { return setstate(it(0, i(5)), i(3)) }},
		{"(lambda it: (it.__setstate__(-1), list(it)))(iter(range(5)))", func() Value { return setstate(it(0, i(5)), i(-1)) }},
		{"(lambda it: (it.__setstate__(10), list(it)))(iter(range(5)))", func() Value { return setstate(it(0, i(5)), i(10)) }},
		{"(lambda it: (it.__setstate__(2**70), list(it)))(iter(range(5)))", func() Value { return setstate(it(0, i(5)), p2(70)) }},
		{"iter(range(3)).__setstate__('a')", func() Value { return b.method(it(0, i(3)), "__setstate__", s("a")) }},
		{"(lambda it: (list(it), it.__length_hint__()))(iter(range(3)))", func() Value {
			v := it(0, i(3))
			return b.seq(func() Value { return list(v) }, func() Value { return b.method(v, "__length_hint__") })
		}},
		{"(lambda it: (next(it), it.__length_hint__()))(iter(range(2**64, 2**64 + 5)))", func() Value {
			v := it(0, p2(64), PyNumber_Add(ts, p2(64), i(5)))
			return b.seq(func() Value { return PyIter_Next(ts, v) }, func() Value { return b.method(v, "__length_hint__") })
		}},
		{"(lambda it: (next(it), it.__reduce__()))(iter(range(2**64, 2**64 + 5)))", func() Value {
			v := it(0, p2(64), PyNumber_Add(ts, p2(64), i(5)))
			return b.seq(func() Value { return PyIter_Next(ts, v) }, func() Value { return b.method(v, "__reduce__") })
		}},
		{"(lambda it: (it.__setstate__(2), list(it)))(iter(range(2**64, 2**64 + 5)))", func() Value {
			return setstate(it(0, p2(64), PyNumber_Add(ts, p2(64), i(5))), i(2))
		}},
		{"(lambda it: (it.__setstate__(-5), list(it)))(iter(range(2**64, 2**64 + 2)))", func() Value {
			return setstate(it(0, p2(64), PyNumber_Add(ts, p2(64), i(2))), i(-5))
		}},
		{"(lambda it: (it.__setstate__(2**70), list(it)))(iter(range(2**64, 2**64 + 2)))", func() Value {
			return setstate(it(0, p2(64), PyNumber_Add(ts, p2(64), i(2))), p2(70))
		}},
		{"iter(range(2**64)).__setstate__('a')", func() Value { return b.method(it(0, p2(64)), "__setstate__", s("a")) }},
		{"(lambda it: (list(it), it.__length_hint__(), it.__reduce__()))(iter(range(2**64, 2**64 + 2)))", func() Value {
			v := it(0, p2(64), PyNumber_Add(ts, p2(64), i(2)))
			return b.seq(func() Value { return list(v) }, func() Value { return b.method(v, "__length_hint__") }, func() Value { return b.method(v, "__reduce__") })
		}},
		{"iter(range(2**100)).__length_hint__()", func() Value { return b.method(it(0, p2(100)), "__length_hint__") }},
		{"type(iter(range(3))).__name__", func() Value { return b.attr(typeValue(Py_TYPE(it(0, i(3)))), "__name__") }},
		{"type(iter(range(2**64))).__name__", func() Value { return b.attr(typeValue(Py_TYPE(it(0, p2(64)))), "__name__") }},
		{"type(reversed(range(3))).__name__", func() Value { return b.attr(typeValue(Py_TYPE(rev(rng(i(3))))), "__name__") }},
		{"type(reversed(range(2**64))).__name__", func() Value { return b.attr(typeValue(Py_TYPE(rev(rng(p2(64))))), "__name__") }},
		{"type(iter(range(2**63 - 1, 2**63))).__name__", func() Value {
			return b.attr(typeValue(Py_TYPE(it(0, i(math.MaxInt64), p2(63)))), "__name__")
		}},
		{"iter(range(3)).__reduce__()", func() Value { return b.method(it(0, i(3)), "__reduce__") }},
		{"iter(range(0, -9, -4)).__reduce__()", func() Value { return b.method(it(0, i(0), i(-9), i(-4)), "__reduce__") }},
	})
}
