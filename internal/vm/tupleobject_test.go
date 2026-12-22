package vm

import (
	"math"
	"strings"
	"testing"
)

// The differential tests of tupleobject.go, run as those of listobject.go
// (setDiff of setobject_test.go).

func TestTupleHashRepr(t *testing.T) {
	ts := listThreadState(t)
	i := MakeInt
	str := PyUnicode_FromString
	tp := PyTuple_Pack
	var ints []Value
	for j := int64(0); j < 100; j++ {
		ints = append(ints, i(j))
	}
	l := setList()
	rec := tp(l)
	if PyList_Append(ts, l, rec) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	cached := tp(i(1), str("x"), MakeFloat(2.5))
	src := `tl = []
rec = (tl,)
tl.append(rec)
cached = (1, 'x', 2.5)
`
	setDiff(t, ts, src, []setCase{
		{`hash(())`, func() Value { return setHashOf(ts, tp()) }},
		{`hash((1,))`, func() Value { return setHashOf(ts, tp(i(1))) }},
		{`hash((1, 2, 3))`, func() Value { return setHashOf(ts, tp(i(1), i(2), i(3))) }},
		{`hash((-1,))`, func() Value { return setHashOf(ts, tp(i(-1))) }},
		{`hash((-2,))`, func() Value { return setHashOf(ts, tp(i(-2))) }},
		{`hash((1.5, None, True, -0.0))`, func() Value {
			return setHashOf(ts, tp(MakeFloat(1.5), Py_None, Py_True, MakeFloat(math.Copysign(0, -1))))
		}},
		{`hash(('a', 'b'))`, func() Value { return setHashOf(ts, tp(str("a"), str("b"))) }},
		{`hash(('',))`, func() Value { return setHashOf(ts, tp(str(""))) }},
		{`hash(((1, 2), (3, 4)))`, func() Value { return setHashOf(ts, tp(tp(i(1), i(2)), tp(i(3), i(4)))) }},
		{`hash(((),))`, func() Value { return setHashOf(ts, tp(tp())) }},
		{`hash((2**61 - 1, 2**61, -2**61))`, func() Value {
			b := listBig(ts, 61)
			return setHashOf(ts, tp(PyNumber_Subtract(ts, b, i(1)), b, listNeg(ts, b)))
		}},
		{`hash((2**100,))`, func() Value { return setHashOf(ts, tp(listBig(ts, 100))) }},
		{`hash(tuple(range(100)))`, func() Value { return setHashOf(ts, tp(ints...)) }},
		{`hash((frozenset(), frozenset([1, 2])))`, func() Value {
			return setHashOf(ts, tp(setNew(ts, &PyFrozenSet_Type), setNew(ts, &PyFrozenSet_Type, setList(i(1), i(2)))))
		}},
		{`hash(([],))`, func() Value { return setHashOf(ts, tp(setList())) }},
		{`hash((1, ([],)))`, func() Value { return setHashOf(ts, tp(i(1), tp(setList()))) }},
		{`hash(cached)`, func() Value { return setHashOf(ts, cached) }},
		{`hash(cached)`, func() Value { return setHashOf(ts, cached) }},
		{`()`, func() Value { return tp() }},
		{`(1,)`, func() Value { return tp(i(1)) }},
		{`(1, 'a', (2.5, None), [3])`, func() Value { return tp(i(1), str("a"), tp(MakeFloat(2.5), Py_None), setList(i(3))) }},
		{`((),)`, func() Value { return tp(tp()) }},
		{`rec`, func() Value { return rec }},
		{`tl`, func() Value { return l }},
		{`str((1, 'x'))`, func() Value { return PyObject_Str(ts, tp(i(1), str("x"))) }},
		{`().__sizeof__()`, func() Value { return setCall(ts, tp(), "__sizeof__") }},
		{`(1, 2, 3).__sizeof__()`, func() Value { return setCall(ts, tp(i(1), i(2), i(3)), "__sizeof__") }},
	})
}

func TestTupleOperations(t *testing.T) {
	ts := listThreadState(t)
	i := MakeInt
	str := PyUnicode_FromString
	tp := PyTuple_Pack
	nan := MakeFloat(math.NaN())
	tt := tp(i(0), i(1), i(2), i(3), i(4), i(5))
	u := tp(i(1), i(2), i(3), i(2), i(1))
	cmp := func(a, b Value, op int) func() Value {
		return func() Value { return setCompare(ts, a, b, op) }
	}
	get := func(key Value) func() Value {
		return func() Value { return PyObject_GetItem(ts, tt, key) }
	}
	sl := listSlice
	big := listBig(ts, 100)
	src := `nan = float('nan')
t = (0, 1, 2, 3, 4, 5)
u = (1, 2, 3, 2, 1)
`
	setDiff(t, ts, src, []setCase{
		{`(1, 2) < (1, 3)`, cmp(tp(i(1), i(2)), tp(i(1), i(3)), Py_LT)},
		{`(1, 2) == (1, 2.0)`, cmp(tp(i(1), i(2)), tp(i(1), MakeFloat(2)), Py_EQ)},
		{`(1,) < (1, 2)`, cmp(tp(i(1)), tp(i(1), i(2)), Py_LT)},
		{`() == ()`, cmp(tp(), tp(), Py_EQ)},
		{`(1, 'a') < (1, 2)`, cmp(tp(i(1), str("a")), tp(i(1), i(2)), Py_LT)},
		{`(1, 'a') != (1, 2)`, cmp(tp(i(1), str("a")), tp(i(1), i(2)), Py_NE)},
		{`(1,) == [1]`, cmp(tp(i(1)), setList(i(1)), Py_EQ)},
		{`(1,) < [1]`, cmp(tp(i(1)), setList(i(1)), Py_LT)},
		{`(1, 2) != (1, 2, 3)`, cmp(tp(i(1), i(2)), tp(i(1), i(2), i(3)), Py_NE)},
		{`(nan,) == (nan,)`, cmp(tp(nan), tp(nan), Py_EQ)},
		{`(nan,) <= (nan,)`, cmp(tp(nan), tp(nan), Py_LE)},
		{`(1, 2) >= (1, 2)`, cmp(tp(i(1), i(2)), tp(i(1), i(2)), Py_GE)},
		{`(2,) > (1, 5)`, cmp(tp(i(2)), tp(i(1), i(5)), Py_GT)},
		{`u.index(2)`, func() Value { return setCall(ts, u, "index", i(2)) }},
		{`u.index(2, 2)`, func() Value { return setCall(ts, u, "index", i(2), i(2)) }},
		{`u.index(2, -2)`, func() Value { return setCall(ts, u, "index", i(2), i(-2)) }},
		{`u.index(2, 0, 1)`, func() Value { return setCall(ts, u, "index", i(2), i(0), i(1)) }},
		{`u.index(1, -10)`, func() Value { return setCall(ts, u, "index", i(1), i(-10)) }},
		{`u.index(1, 1, -10)`, func() Value { return setCall(ts, u, "index", i(1), i(1), i(-10)) }},
		{`u.index(1, 1, 100)`, func() Value { return setCall(ts, u, "index", i(1), i(1), i(100)) }},
		{`u.index(1, 2**100)`, func() Value { return setCall(ts, u, "index", i(1), big) }},
		{`u.index(1, None)`, func() Value { return setCall(ts, u, "index", i(1), Py_None) }},
		{`u.index()`, func() Value { return setCall(ts, u, "index") }},
		{`u.index(9)`, func() Value { return setCall(ts, u, "index", i(9)) }},
		{`u.count(2)`, func() Value { return setCall(ts, u, "count", i(2)) }},
		{`u.count(9)`, func() Value { return setCall(ts, u, "count", i(9)) }},
		{`u.count()`, func() Value { return setCall(ts, u, "count") }},
		{`(nan, 1, nan).count(nan)`, func() Value { return setCall(ts, tp(nan, i(1), nan), "count", nan) }},
		{`(1, 2.0, True).count(1)`, func() Value { return setCall(ts, tp(i(1), MakeFloat(2), Py_True), "count", i(1)) }},
		{`2 in u`, func() Value { return setIn(ts, i(2), u) }},
		{`9 in u`, func() Value { return setIn(ts, i(9), u) }},
		{`nan in (nan,)`, func() Value { return setIn(ts, nan, tp(nan)) }},
		{`len(u)`, func() Value { return setLen(ts, u) }},
		{`t[2]`, get(i(2))},
		{`t[-1]`, get(i(-1))},
		{`t[6]`, get(i(6))},
		{`t[-7]`, get(i(-7))},
		{`t['a']`, get(str("a"))},
		{`t[2**100]`, get(big)},
		{`t[1:4]`, get(sl(i(1), i(4), NULL))},
		{`t[::-2]`, get(sl(NULL, NULL, i(-2)))},
		{`t[4:1:-1]`, get(sl(i(4), i(1), i(-1)))},
		{`t[-100:100:2]`, get(sl(i(-100), i(100), i(2)))},
		{`t[::0]`, get(sl(NULL, NULL, i(0)))},
		{`t[:] is t`, func() Value { return setIs(PyObject_GetItem(ts, tt, sl(NULL, NULL, NULL)), tt) }},
		{`t[0:6:1] is t`, func() Value { return setIs(PyObject_GetItem(ts, tt, sl(i(0), i(6), i(1))), tt) }},
		{`t[3:3] is tuple()`, func() Value { return setIs(PyObject_GetItem(ts, tt, sl(i(3), i(3), NULL)), tp()) }},
		{`t[::-1][::-1] == t`, func() Value {
			r := PyObject_GetItem(ts, tt, sl(NULL, NULL, i(-1)))
			if r.IsNULL() {
				return NULL
			}
			return setCompare(ts, PyObject_GetItem(ts, r, sl(NULL, NULL, i(-1))), tt, Py_EQ)
		}},
		{`t.__getitem__(slice(1, 3))`, func() Value { return setCall(ts, tt, "__getitem__", sl(i(1), i(3), NULL)) }},
		{`(1,) + (2, 3)`, func() Value { return PyNumber_Add(ts, tp(i(1)), tp(i(2), i(3))) }},
		{`(1,) + [2]`, func() Value { return PyNumber_Add(ts, tp(i(1)), setList(i(2))) }},
		{`() + [2]`, func() Value { return PyNumber_Add(ts, tp(), setList(i(2))) }},
		{`() + t is t`, func() Value { return setIs(PyNumber_Add(ts, tp(), tt), tt) }},
		{`t + () is t`, func() Value { return setIs(PyNumber_Add(ts, tt, tp()), tt) }},
		{`() + () is tuple()`, func() Value { return setIs(PyNumber_Add(ts, tp(), tp()), tp()) }},
		{`(1, 2) * 3`, func() Value { return PyNumber_Multiply(ts, tp(i(1), i(2)), i(3)) }},
		{`3 * (7,)`, func() Value { return PyNumber_Multiply(ts, i(3), tp(i(7))) }},
		{`(1, 2) * 0`, func() Value { return PyNumber_Multiply(ts, tp(i(1), i(2)), i(0)) }},
		{`(1, 2) * -1 is tuple()`, func() Value { return setIs(PyNumber_Multiply(ts, tp(i(1), i(2)), i(-1)), tp()) }},
		{`t * 1 is t`, func() Value { return setIs(PyNumber_Multiply(ts, tt, i(1)), tt) }},
		{`() * 5 is tuple()`, func() Value { return setIs(PyNumber_Multiply(ts, tp(), i(5)), tp()) }},
		{`(1,) * (2**62)`, func() Value { return PyNumber_Multiply(ts, tp(i(1)), listBig(ts, 62)) }},
		{`(1,) * (2**59)`, func() Value { return PyNumber_Multiply(ts, tp(i(1)), listBig(ts, 59)) }},
		{`(1, 2) * (2**62)`, func() Value { return PyNumber_Multiply(ts, tp(i(1), i(2)), listBig(ts, 62)) }},
		{`(1,) * 2**100`, func() Value { return PyNumber_Multiply(ts, tp(i(1)), big) }},
		{`(1,) * 'x'`, func() Value { return PyNumber_Multiply(ts, tp(i(1)), str("x")) }},
		{`t.__getnewargs__()`, func() Value { return setCall(ts, tt, "__getnewargs__") }},
		{`t.__getnewargs__()[0] is t`, func() Value {
			r := setCall(ts, tt, "__getnewargs__")
			if r.IsNULL() {
				return NULL
			}
			return setIs(asTuple(r).ObItem[0], tt)
		}},
		{`().__getnewargs__()`, func() Value { return setCall(ts, tp(), "__getnewargs__") }},
	})
}

func TestTupleTypeAndIterator(t *testing.T) {
	ts := listThreadState(t)
	i := MakeInt
	str := PyUnicode_FromString
	tp := PyTuple_Pack
	tt := typeValue(&PyTuple_Type)
	u := tp(i(1), i(2), i(3))
	var it Value
	call := func(name string, args ...Value) func() Value {
		return func() Value { return setCall(ts, it, name, args...) }
	}
	newIt := func(setstate ...Value) func() Value {
		return func() Value {
			it = PyObject_GetIter(ts, u)
			if len(setstate) > 0 {
				return setCall(ts, it, "__setstate__", setstate[0])
			}
			return Py_None
		}
	}
	d := PyDict_New()
	T := PyObject_Vectorcall(ts, typeValue(&PyType_Type), []Value{str("T"), tp(tt), d}, nil)
	if T.IsNULL() {
		t.Fatal(formatExceptionForPanic(ts))
	}
	var tv Value
	attr := func(names ...string) func() Value {
		return func() Value { return setGetAttr(ts, tt, names...) }
	}
	cases := []setCase{
		{`tuple()`, func() Value { return setNew(ts, &PyTuple_Type) }},
		{`tuple() is tuple()`, func() Value { return setIs(setNew(ts, &PyTuple_Type), tp()) }},
		{`tuple([1, 2])`, func() Value { return setNew(ts, &PyTuple_Type, setList(i(1), i(2))) }},
		{`tuple('ab')`, func() Value { return setNew(ts, &PyTuple_Type, str("ab")) }},
		{`tuple(x=1)`, func() Value { return setNewKw(ts, tt, "x", i(1)) }},
		{`tuple([1], x=1)`, func() Value { return setNewKw(ts, tt, "x", i(1), setList(i(1))) }},
		{`tuple(1)`, func() Value { return setNew(ts, &PyTuple_Type, i(1)) }},
		{`tuple(1, 2)`, func() Value { return setNew(ts, &PyTuple_Type, i(1), i(2)) }},
		{`tuple(u) is u`, func() Value { return setIs(setNew(ts, &PyTuple_Type, u), u) }},
		{`tuple.__new__(tuple, [1, 2])`, func() Value { return setCall(ts, tt, "__new__", tt, setList(i(1), i(2))) }},
		{`tuple.__new__(tuple)`, func() Value { return setCall(ts, tt, "__new__", tt) }},
		{`tuple.__new__(tuple, [1], x=1)`, func() Value {
			return setNewKw(ts, setGetAttr(ts, tt, "__new__"), "x", i(1), tt, setList(i(1)))
		}},
		{`tuple.__new__(tuple, 1, 2)`, func() Value { return setCall(ts, tt, "__new__", tt, i(1), i(2)) }},
		{`tuple.__new__(T, [5, 6])`, func() Value { return setCall(ts, tt, "__new__", T, setList(i(5), i(6))) }},
		{`do("tv = T([1, 2])")`, func() Value {
			tv = PyObject_Vectorcall(ts, T, []Value{setList(i(1), i(2))}, nil)
			if tv.IsNULL() {
				return NULL
			}
			return Py_None
		}},
		{`tv`, func() Value { return tv }},
		{`type(tv).__name__`, func() Value { return setTypeName(ts, tv) }},
		{`T()`, func() Value { return PyObject_Vectorcall(ts, T, nil, nil) }},
		{`T() is tuple()`, func() Value { return setIs(PyObject_Vectorcall(ts, T, nil, nil), tp()) }},
		{`T(x=1)`, func() Value { return setNewKw(ts, T, "x", i(1)) }},
		{`T(1, 2)`, func() Value { return PyObject_Vectorcall(ts, T, []Value{i(1), i(2)}, nil) }},
		{`type(tv[:]).__name__`, func() Value { return setTypeName(ts, PyObject_GetItem(ts, tv, listSlice(NULL, NULL, NULL))) }},
		{`tv[:] is tv`, func() Value { return setIs(PyObject_GetItem(ts, tv, listSlice(NULL, NULL, NULL)), tv) }},
		{`type(tv * 1).__name__`, func() Value { return setTypeName(ts, PyNumber_Multiply(ts, tv, i(1))) }},
		{`type(tv + ()).__name__`, func() Value { return setTypeName(ts, PyNumber_Add(ts, tv, tp())) }},
		{`type(() + tv).__name__`, func() Value { return setTypeName(ts, PyNumber_Add(ts, tp(), tv)) }},
		{`tv == (1, 2)`, func() Value { return setCompare(ts, tv, tp(i(1), i(2)), Py_EQ) }},
		{`hash(tv) == hash((1, 2))`, func() Value {
			return setCompare(ts, setHashOf(ts, tv), setHashOf(ts, tp(i(1), i(2))), Py_EQ)
		}},
		{`tv.__getnewargs__()`, func() Value { return setCall(ts, tv, "__getnewargs__") }},
		{`type(tv.__getnewargs__()[0]).__name__`, func() Value {
			r := setCall(ts, tv, "__getnewargs__")
			if r.IsNULL() {
				return NULL
			}
			return setTypeName(ts, asTuple(r).ObItem[0])
		}},
		{`do("it = iter(u)")`, newIt()},
		{`next(it)`, func() Value { return listNext(ts, it) }},
		{`it.__length_hint__()`, call("__length_hint__")},
		{`it.__reduce__()`, call("__reduce__")},
		{`list(it)`, func() Value { return PySequence_List(ts, it) }},
		{`it.__length_hint__()`, call("__length_hint__")},
		{`it.__reduce__()`, call("__reduce__")},
		{`next(it, 'done')`, func() Value { return listNext(ts, it) }},
		{`it.__setstate__(1)`, call("__setstate__", i(1))},
		{`next(it, 'done')`, func() Value { return listNext(ts, it) }},
		{`do("it = iter(u); it.__setstate__(-5)")`, newIt(i(-5))},
		{`it.__reduce__()`, call("__reduce__")},
		{`next(it, 'done')`, func() Value { return listNext(ts, it) }},
		{`do("it = iter(u); it.__setstate__(10)")`, newIt(i(10))},
		{`it.__length_hint__()`, call("__length_hint__")},
		{`it.__reduce__()`, call("__reduce__")},
		{`next(it, 'done')`, func() Value { return listNext(ts, it) }},
		{`do("it = iter(u); it.__setstate__(2)")`, newIt(i(2))},
		{`list(it)`, func() Value { return PySequence_List(ts, it) }},
		{`it.__setstate__('x')`, call("__setstate__", str("x"))},
		{`type(iter(())).__name__`, func() Value { return setTypeName(ts, PyObject_GetIter(ts, tp())) }},
		{`list(iter(()))`, func() Value { return PySequence_List(ts, PyObject_GetIter(ts, tp())) }},
		{`iter(()).__reduce__.__doc__`, func() Value { return setGetAttr(ts, PyObject_GetIter(ts, tp()), "__reduce__", "__doc__") }},
		{`tuple[int, ...]`, func() Value { return PyObject_GetItem(ts, tt, tp(typeValue(&PyLong_Type), Py_Ellipsis)) }},
		{`tuple[()]`, func() Value { return PyObject_GetItem(ts, tt, tp()) }},
		{`tuple.__doc__`, attr("__doc__")},
		{`tuple.__text_signature__`, attr("__text_signature__")},
		{`tuple.__basicsize__`, attr("__basicsize__")},
		{`tuple.__itemsize__`, attr("__itemsize__")},
		{`tuple.__flags__ & (1 << 26 | 1 << 5 | 1 << 10 | 1 << 22)`, func() Value {
			return MakeInt(int64(PyTuple_Type.TpFlags & (Py_TPFLAGS_TUPLE_SUBCLASS | Py_TPFLAGS_SEQUENCE |
				Py_TPFLAGS_BASETYPE | _Py_TPFLAGS_MATCH_SELF)))
		}},
	}
	for _, m := range []string{"index", "count", "__getnewargs__", "__class_getitem__"} {
		cases = append(cases,
			setCase{`tuple.` + m + `.__doc__`, attr(m, "__doc__")},
			setCase{`tuple.` + m + `.__text_signature__`, attr(m, "__text_signature__")})
	}
	setDiff(t, ts, "u = (1, 2, 3)\nT = type('T', (tuple,), {})\n", cases)
}

// TestTupleCAPI checks the tuple C API that Python code cannot reach.
func TestTupleCAPI(t *testing.T) {
	ts := listThreadState(t)
	i := MakeInt
	exc := func() string {
		t.Helper()
		e := PyErr_GetRaisedException(ts)
		if e.IsNULL() {
			t.Fatal("no exception")
		}
		return Py_TYPE(e).TpName + ": " + asStr(mustOK(t, ts, PyObject_Str(ts, e))).goString()
	}
	u := PyTuple_Pack(i(1), i(2), i(3))
	l := setList(i(1))
	if PyTuple_Pack().O != emptyTuple.value().O || PyTuple_New(0) != emptyTuple {
		t.Errorf("the empty tuple is not a singleton")
	}
	if got := PyTuple_Size(ts, u); got != 3 {
		t.Errorf("PyTuple_Size = %d", got)
	}
	if PyTuple_Size(ts, l) != -1 || !strings.Contains(exc(), "SystemError") {
		t.Errorf("PyTuple_Size(list)")
	}
	if got := PyTuple_GetItem(ts, u, 3); !got.IsNULL() || exc() != "IndexError: tuple index out of range" {
		t.Errorf("PyTuple_GetItem(u, 3)")
	}
	if got := PyTuple_GetItem(ts, u, -1); !got.IsNULL() || exc() != "IndexError: tuple index out of range" {
		t.Errorf("PyTuple_GetItem(u, -1)")
	}
	if got := PyTuple_GetItem(ts, l, 0); !got.IsNULL() || !strings.Contains(exc(), "SystemError") {
		t.Errorf("PyTuple_GetItem(list)")
	}
	n := PyTuple_New(2).value()
	if PyTuple_SetItem(ts, n, 2, i(0)) != -1 || exc() != "IndexError: tuple assignment index out of range" {
		t.Errorf("PyTuple_SetItem(n, 2)")
	}
	if PyTuple_SetItem(ts, n, 0, i(5)) != 0 || PyTuple_SetItem(ts, n, 1, i(6)) != 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	if got := reprOf(t, ts, n); got != "(5, 6)" {
		t.Errorf("n = %s", got)
	}
	if got := reprOf(t, ts, PyTuple_GetSlice(ts, u, -5, 2)); got != "(1, 2)" {
		t.Errorf("PyTuple_GetSlice(u, -5, 2) = %s", got)
	}
	if got := PyTuple_GetSlice(ts, u, 0, 100); !Is(got, u) {
		t.Errorf("PyTuple_GetSlice(u, 0, 100) is not u")
	}
	if got := PyTuple_GetSlice(ts, l, 0, 1); !got.IsNULL() || !strings.Contains(exc(), "SystemError") {
		t.Errorf("PyTuple_GetSlice(list)")
	}

	v := PyTuple_Pack(i(1), i(2), i(3), i(4))
	if _PyTuple_Resize(ts, &v, 6) != 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	asTuple(v).ObItem[4], asTuple(v).ObItem[5] = i(5), i(6)
	if got := reprOf(t, ts, v); got != "(1, 2, 3, 4, 5, 6)" {
		t.Errorf("after _PyTuple_Resize(v, 6): %s", got)
	}
	if _PyTuple_Resize(ts, &v, 2) != 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	if got := reprOf(t, ts, v); got != "(1, 2)" {
		t.Errorf("after _PyTuple_Resize(v, 2): %s", got)
	}
	if _PyTuple_Resize(ts, &v, 3) != 0 || !asTuple(v).ObItem[2].IsNULL() {
		t.Errorf("_PyTuple_Resize(v, 3) did not add a NULL item")
	}
	asTuple(v).ObItem[2] = i(3)
	if _PyTuple_Resize(ts, &v, 0) != 0 || !Is(v, emptyTuple.value()) {
		t.Errorf("_PyTuple_Resize(v, 0) is not ()")
	}
	if _PyTuple_Resize(ts, &v, 2) != 0 || Is(v, emptyTuple.value()) || len(asTuple(v).ObItem) != 2 {
		t.Errorf("_PyTuple_Resize((), 2)")
	}
	if got := reprOf(t, ts, emptyTuple.value()); got != "()" {
		t.Errorf("() = %s", got)
	}
	for _, c := range []struct {
		v    Value
		size int
		want string
	}{
		{PyTuple_Pack(i(1), i(2)), -1, "SystemError"},
		{PyTuple_Pack(i(1), i(2)), maxSsize, "MemoryError"},
		{emptyTuple.value(), -1, "SystemError"},
		{emptyTuple.value(), maxSsize, "MemoryError"},
	} {
		if _PyTuple_Resize(ts, &c.v, c.size) != -1 || !c.v.IsNULL() || !strings.Contains(exc(), c.want) {
			t.Errorf("_PyTuple_Resize to %d does not raise %s", c.size, c.want)
		}
	}
	w := l
	if _PyTuple_Resize(ts, &w, 1) != -1 || !w.IsNULL() || !strings.Contains(exc(), "SystemError") {
		t.Errorf("_PyTuple_Resize(list)")
	}
	x := PyTuple_Pack(i(1))
	if _PyTuple_Resize(ts, &x, -1) != -1 || !x.IsNULL() {
		t.Errorf("_PyTuple_Resize(x, -1)")
	} else {
		exc()
	}

	items := []Value{i(7), i(8)}
	stolen := _PyTuple_FromArraySteal(items)
	if got := reprOf(t, ts, stolen); got != "(7, 8)" {
		t.Errorf("_PyTuple_FromArraySteal = %s", got)
	}
	if !Is(_PyTuple_FromArraySteal(nil), emptyTuple.value()) {
		t.Errorf("_PyTuple_FromArraySteal(nil) is not ()")
	}
	src := []Value{i(1), i(2)}
	cp := _PyTuple_FromArray(src)
	src[0] = i(9)
	if got := reprOf(t, ts, cp.value()); got != "(1, 2)" {
		t.Errorf("_PyTuple_FromArray shares its source: %s", got)
	}
	if got := PyTuple_New(3); len(got.ObItem) != 3 || got.obHash != -1 || !got.ObItem[0].IsNULL() {
		t.Errorf("PyTuple_New(3)")
	}
	if emptyTuple.obHash != _PyTuple_HASH_EMPTY || PyObject_Hash(ts, emptyTuple.value()) != 5740354900026072187 {
		t.Errorf("hash(()) = %d", PyObject_Hash(ts, emptyTuple.value()))
	}
}
