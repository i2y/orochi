package vm

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
)

// The differential tests of dictobject.go run the same operations in
// CPython 3.14 (runCPython) and in orochi and compare what they print, as
// setobject_test.go does (they share its setCase type and its helpers).
// Dicts iterate in insertion order whatever the hashes, so the reprs and
// lists check the compact table (deletions, resizes, popitem, the
// conversion of a table of str keys into a general one), and __sizeof__
// checks the sizes of the tables CPython would allocate.

// dictPrelude is setPrelude whose r() also prints the notes of an
// exception.
const dictPrelude = `def r(f):
    try:
        print(repr(f()))
    except Exception as e:
        print(f"{type(e).__name__}: {e}" + "".join(f" [note: {n}]" for n in getattr(e, "__notes__", ())))
def do(src):
    exec(src, globals())
`

// dictDiff is setDiff with dictPrelude and dictOutcome.
func dictDiff(t *testing.T, ts *ThreadState, src string, cases []setCase) {
	t.Helper()
	var b strings.Builder
	b.WriteString(dictPrelude)
	b.WriteString(src)
	for _, c := range cases {
		fmt.Fprintf(&b, "r(lambda: %s)\n", c.py)
	}
	out := runCPython(t, b.String())
	want := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(want) != len(cases) {
		t.Fatalf("CPython printed %d lines for %d cases:\n%s", len(want), len(cases), out)
	}
	for i, c := range cases {
		if got := dictOutcome(t, ts, c.fn()); got != want[i] {
			t.Errorf("%s\n got: %s\nwant: %s", c.py, got, want[i])
		}
	}
}

// dictDiff315 is dictDiff whose cases run in CPython 3.15: the behavior
// of the reverse iterators after the insertion of a key, which 3.15
// changed deliberately, compares with it.
func dictDiff315(t *testing.T, ts *ThreadState, src string, cases []setCase) {
	t.Helper()
	var b strings.Builder
	b.WriteString(dictPrelude)
	b.WriteString(src)
	for _, c := range cases {
		fmt.Fprintf(&b, "r(lambda: %s)\n", c.py)
	}
	out := runCPython315(t, b.String())
	want := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(want) != len(cases) {
		t.Fatalf("CPython printed %d lines for %d cases:\n%s", len(want), len(cases), out)
	}
	for i, c := range cases {
		if got := dictOutcome(t, ts, c.fn()); got != want[i] {
			t.Errorf("%s\n got: %s\nwant: %s", c.py, got, want[i])
		}
	}
}

// dictOutcome is setOutcome followed by the notes of the exception.
func dictOutcome(t *testing.T, ts *ThreadState, v Value) string {
	t.Helper()
	if !v.IsNULL() {
		return setOutcome(t, ts, v)
	}
	exc := PyErr_GetRaisedException(ts)
	if exc.IsNULL() {
		t.Fatal("NULL without an exception")
	}
	var notes []string
	if n := PyObject_GetAttr(ts, exc, _Py_ID.__notes__.value()); n.IsNULL() {
		PyErr_Clear(ts)
	} else {
		l := mustOK(t, ts, PySequence_List(ts, n))
		for _, note := range cast[ListObject](l.O).ObItem {
			notes = append(notes, " [note: "+asStr(note).goString()+"]")
		}
	}
	PyErr_SetRaisedException(ts, exc)
	return setOutcome(t, ts, NULL) + strings.Join(notes, "")
}

// dictKV returns the dict of the keys and values kvs (k1, v1, k2, v2, ...),
// set in that order.
func dictKV(t *testing.T, ts *ThreadState, kvs ...Value) Value {
	t.Helper()
	d := PyDict_New()
	for i := 0; i < len(kvs); i += 2 {
		if PyDict_SetItem(ts, d, kvs[i], kvs[i+1]) < 0 {
			t.Fatalf("d[k] = v: %s", formatExceptionForPanic(ts))
		}
	}
	return d
}

// dictPairs returns the list of the tuples (kvs[0], kvs[1]), (kvs[2],
// kvs[3]), ...
func dictPairs(kvs ...Value) Value {
	var items []Value
	for i := 0; i < len(kvs); i += 2 {
		items = append(items, PyTuple_Pack(kvs[i], kvs[i+1]))
	}
	return setList(items...)
}

// dictTuple is the tuple of items, or NULL (with its exception) when one
// of them is NULL.
func dictTuple(items ...Value) Value {
	for _, item := range items {
		if item.IsNULL() {
			return NULL
		}
	}
	return PyTuple_Pack(items...)
}

// dictAssign is "*dst = v" as an expression whose value is None.
func dictAssign(dst *Value, v Value) Value {
	*dst = v
	if v.IsNULL() {
		return NULL
	}
	return Py_None
}

// dictAny reports whether one of vs is NULL: the helpers below return NULL
// (with the exception of the failed step) instead of passing it on.
func dictAny(vs ...Value) bool { return slices.ContainsFunc(vs, Value.IsNULL) }

// dictCall is setCall that returns NULL when an argument is NULL.
func dictCall(ts *ThreadState, obj Value, name string, args ...Value) Value {
	if dictAny(args...) {
		return NULL
	}
	return setCall(ts, obj, name, args...)
}

// dictBinop is f(a, b), or NULL when a or b is NULL.
func dictBinop(ts *ThreadState, f func(*ThreadState, Value, Value) Value, a, b Value) Value {
	if dictAny(a, b) {
		return NULL
	}
	return f(ts, a, b)
}

// dictIter is iter(v).
func dictIter(ts *ThreadState, v Value) Value {
	if v.IsNULL() {
		return NULL
	}
	return PyObject_GetIter(ts, v)
}

// dictTypeOf is type(v).
func dictTypeOf(v Value) Value {
	if v.IsNULL() {
		return NULL
	}
	return typeValue(Py_TYPE(v))
}

// dictNew is dict(*args).
func dictNew(ts *ThreadState, args ...Value) Value {
	if dictAny(args...) {
		return NULL
	}
	return setNew(ts, &PyDict_Type, args...)
}

// dictFromKeys is dict.fromkeys(*args).
func dictFromKeys(ts *ThreadState, args ...Value) Value {
	return dictCall(ts, typeValue(&PyDict_Type), "fromkeys", args...)
}

// dictCallKw is callable(*args, **dict(kvs)), the keywords given as name,
// value, name, value, ...
func dictCallKw(ts *ThreadState, callable Value, args []Value, kvs ...any) Value {
	if callable.IsNULL() || dictAny(args...) {
		return NULL
	}
	kwargs := PyDict_New()
	for i := 0; i < len(kvs); i += 2 {
		if PyDict_SetItem(ts, kwargs, PyUnicode_FromString(kvs[i].(string)), kvs[i+1].(Value)) < 0 {
			return NULL
		}
	}
	return PyObject_VectorcallDict(ts, callable, args, asDict(kwargs))
}

// dictSet is "d[k] = v" as an expression whose value is None.
func dictSet(ts *ThreadState, d, k, v Value) Value {
	if d.IsNULL() || k.IsNULL() || v.IsNULL() {
		return NULL
	}
	if PyObject_SetItem(ts, d, k, v) < 0 {
		return NULL
	}
	return Py_None
}

// dictDel is "del d[k]" as an expression whose value is None.
func dictDel(ts *ThreadState, d, k Value) Value {
	if d.IsNULL() || k.IsNULL() {
		return NULL
	}
	if PyObject_DelItem(ts, d, k) < 0 {
		return NULL
	}
	return Py_None
}

// dictGetItem is d[k].
func dictGetItem(ts *ThreadState, d, k Value) Value {
	if d.IsNULL() || k.IsNULL() {
		return NULL
	}
	return PyObject_GetItem(ts, d, k)
}

// dictNext is next(it), raising StopIteration at the end.
func dictNext(ts *ThreadState, it Value) Value {
	if it.IsNULL() {
		return NULL
	}
	v := PyIter_Next(ts, it)
	if v.IsNULL() && PyErr_Occurred(ts) == nil {
		PyErr_SetNone(ts, PyExc_StopIteration)
	}
	return v
}

// dictList is list(v).
func dictList(ts *ThreadState, v Value) Value {
	if v.IsNULL() {
		return NULL
	}
	return PySequence_List(ts, v)
}

// dictSorted is sorted(v).
func dictSorted(ts *ThreadState, v Value) Value {
	l := dictList(ts, v)
	if l.IsNULL() || PyList_Sort(ts, l) < 0 {
		return NULL
	}
	return l
}

// dictSortedReprs is sorted(map(repr, v)), for sets whose items do not
// compare with each other.
func dictSortedReprs(ts *ThreadState, v Value) Value {
	l := dictList(ts, v)
	if l.IsNULL() {
		return NULL
	}
	var reprs []Value
	for _, item := range cast[ListObject](l.O).ObItem {
		r := PyObject_Repr(ts, item)
		if r.IsNULL() {
			return NULL
		}
		reprs = append(reprs, r)
	}
	return dictSorted(ts, setList(reprs...))
}

// dictHead is list(v)[:n].
func dictHead(ts *ThreadState, v Value, n int) Value {
	l := dictList(ts, v)
	if l.IsNULL() {
		return NULL
	}
	items := cast[ListObject](l.O).ObItem
	return setList(items[:min(n, len(items))]...)
}

// dictTail is list(v)[-n:].
func dictTail(ts *ThreadState, v Value, n int) Value {
	l := dictList(ts, v)
	if l.IsNULL() {
		return NULL
	}
	items := cast[ListObject](l.O).ObItem
	return setList(items[max(len(items)-n, 0):]...)
}

// dictReversed is list(reversed(v)) for a dict or a view v.
func dictReversed(ts *ThreadState, v Value) Value {
	return dictList(ts, dictCall(ts, v, "__reversed__"))
}

// dictPopitems is [d.popitem() for _ in range(n)].
func dictPopitems(ts *ThreadState, d Value, n int) Value {
	var items []Value
	for range n {
		item := dictCall(ts, d, "popitem")
		if item.IsNULL() {
			return NULL
		}
		items = append(items, item)
	}
	return setList(items...)
}

// dictEach calls f for each int of range(start, stop, step) and returns
// None, or NULL as soon as f does.
func dictEach(start, stop, step int64, f func(i int64) Value) Value {
	for i := start; i < stop; i += step {
		if f(i).IsNULL() {
			return NULL
		}
	}
	return Py_None
}

func TestDictIterationOrder(t *testing.T) {
	ts := newTestThreadState(t)
	fromkeys := func(args ...Value) Value { return dictFromKeys(ts, args...) }
	sizeof := func(d Value) Value { return dictCall(ts, d, "__sizeof__") }
	str := PyUnicode_FromString
	ints := setInts(5, 3, 17, -1, 0, 42, 1000, 8, 16, 24, 1<<40, -1<<40, 7, 15, 31, -2, 1<<61-1, 1<<61)
	strs := setStrs("apple", "banana", "cherry", "date", "elderberry", "fig", "grape",
		"x", "y", "z", "", "é", "中文", "\U0001F600")
	mixed := []Value{MakeInt(1), str("a"), MakeFloat(2.5), Py_None,
		PyTuple_Pack(MakeInt(1), MakeInt(2)), Py_True, MakeFloat(1), str("b"),
		MakeInt(-3), mustOK(t, ts, PyFrozenSet_New(ts, setList(setInts(1, 2)...))), MakeInt(0),
		Py_False, PyTuple_Pack(), PyBytes_FromString("xy"), MakeFloat(math.Copysign(0, -1)),
		MakeFloat(0.5)}
	bigKey := func(i int64) Value {
		if i%2 != 0 {
			return MakeInt(i)
		}
		return str(fmt.Sprintf("s%d", i))
	}
	var stack []Value
	for i := range int64(10) {
		stack = append(stack, MakeInt(i), MakeInt(i))
	}
	var strStack []Value
	for _, s := range []string{"a", "b", "c", "d", "e", "f"} {
		strStack = append(strStack, str(s), MakeInt(1))
	}
	var d, u, u2, p, c, c2, big, cl Value
	src := `ints = [5, 3, 17, -1, 0, 42, 1000, 8, 16, 24, 2**40, -2**40, 7, 15, 31, -2, 2**61 - 1, 2**61]
strs = ["apple", "banana", "cherry", "date", "elderberry", "fig", "grape",
        "x", "y", "z", "", "\xe9", "中文", "\U0001F600"]
mixed = [1, "a", 2.5, None, (1, 2), True, 1.0, "b", -3, frozenset([1, 2]), 0,
         False, (), b"xy", -0.0, 0.5]
`
	dictDiff(t, ts, src, []setCase{
		{`dict.fromkeys(ints)`, func() Value { return fromkeys(setList(ints...)) }},
		{`dict.fromkeys(strs, 0)`, func() Value { return fromkeys(setList(strs...), MakeInt(0)) }},
		{`dict.fromkeys(mixed)`, func() Value { return fromkeys(setList(mixed...)) }},
		{`dict(zip(strs, ints))`, func() Value {
			var kvs []Value
			for i := range strs {
				kvs = append(kvs, strs[i], ints[i])
			}
			return dictNew(ts, dictPairs(kvs...))
		}},
		{`do("d = {}\nfor i in range(200): d[i * 7919 % 1000] = i")`, func() Value {
			d = dictNew(ts)
			return dictEach(0, 200, 1, func(i int64) Value { return dictSet(ts, d, MakeInt(i*7919%1000), MakeInt(i)) })
		}},
		{`list(d)[:20]`, func() Value { return dictHead(ts, d, 20) }},
		{`(len(d), d.__sizeof__())`, func() Value { return dictTuple(setLen(ts, d), sizeof(d)) }},
		{`do("for i in range(0, 200, 3): del d[i * 7919 % 1000]")`, func() Value {
			return dictEach(0, 200, 3, func(i int64) Value { return dictDel(ts, d, MakeInt(i*7919%1000)) })
		}},
		{`d`, func() Value { return d }},
		{`(len(d), d.__sizeof__())`, func() Value { return dictTuple(setLen(ts, d), sizeof(d)) }},
		{`do("for i in range(50): d['k%d' % i] = i")`, func() Value {
			return dictEach(0, 50, 1, func(i int64) Value { return dictSet(ts, d, str(fmt.Sprintf("k%d", i)), MakeInt(i)) })
		}},
		{`list(d)[-12:]`, func() Value { return dictTail(ts, d, 12) }},
		{`list(reversed(d))[:12]`, func() Value { return dictHead(ts, dictCall(ts, d, "__reversed__"), 12) }},
		{`(len(d), d.__sizeof__())`, func() Value { return dictTuple(setLen(ts, d), sizeof(d)) }},
		{`do("u = dict.fromkeys(strs)")`, func() Value { return dictAssign(&u, fromkeys(setList(strs...))) }},
		{`u.__sizeof__()`, func() Value { return sizeof(u) }},
		{`do("u[1] = 2")`, func() Value { return dictSet(ts, u, MakeInt(1), MakeInt(2)) }},
		{`u`, func() Value { return u }},
		{`u.__sizeof__()`, func() Value { return sizeof(u) }},
		{`do("u2 = dict.fromkeys(strs)\nfor s in strs[::2]: del u2[s]")`, func() Value {
			if dictAssign(&u2, fromkeys(setList(strs...))).IsNULL() {
				return NULL
			}
			return dictEach(0, int64(len(strs)), 2, func(i int64) Value { return dictDel(ts, u2, strs[i]) })
		}},
		{`u2`, func() Value { return u2 }},
		{`[u2.popitem() for _ in range(3)]`, func() Value { return dictPopitems(ts, u2, 3) }},
		{`do("u2['new'] = 1")`, func() Value { return dictSet(ts, u2, str("new"), MakeInt(1)) }},
		{`u2`, func() Value { return u2 }},
		{`list(reversed(u2))`, func() Value { return dictReversed(ts, u2) }},
		{`u2.__sizeof__()`, func() Value { return sizeof(u2) }},
		{`do("p = dict.fromkeys(range(10))")`, func() Value {
			return dictAssign(&p, fromkeys(setList(setRange(0, 10, 1)...)))
		}},
		{`[p.popitem() for _ in range(3)]`, func() Value { return dictPopitems(ts, p, 3) }},
		{`do("p[100] = 1; del p[0]; p[0] = 0")`, func() Value {
			if dictSet(ts, p, MakeInt(100), MakeInt(1)).IsNULL() || dictDel(ts, p, MakeInt(0)).IsNULL() {
				return NULL
			}
			return dictSet(ts, p, MakeInt(0), MakeInt(0))
		}},
		{`p`, func() Value { return p }},
		{`list(reversed(p.items()))`, func() Value { return dictReversed(ts, dictCall(ts, p, "items")) }},
		{`p.__sizeof__()`, func() Value { return sizeof(p) }},
		{`do("c = dict.fromkeys(range(30))\nfor i in range(25): del c[i]")`, func() Value {
			if dictAssign(&c, fromkeys(setList(setRange(0, 30, 1)...))).IsNULL() {
				return NULL
			}
			return dictEach(0, 25, 1, func(i int64) Value { return dictDel(ts, c, MakeInt(i)) })
		}},
		{`c.copy()`, func() Value { return dictCall(ts, c, "copy") }},
		{`(c.__sizeof__(), c.copy().__sizeof__(), dict(c).__sizeof__())`, func() Value {
			return dictTuple(sizeof(c), sizeof(dictCall(ts, c, "copy")), sizeof(dictNew(ts, c)))
		}},
		{`do("c2 = dict.fromkeys(range(30))\nfor i in range(5): del c2[i]")`, func() Value {
			if dictAssign(&c2, fromkeys(setList(setRange(0, 30, 1)...))).IsNULL() {
				return NULL
			}
			return dictEach(0, 5, 1, func(i int64) Value { return dictDel(ts, c2, MakeInt(i)) })
		}},
		{`(c2.__sizeof__(), c2.copy().__sizeof__(), dict(c2).__sizeof__())`, func() Value {
			return dictTuple(sizeof(c2), sizeof(dictCall(ts, c2, "copy")), sizeof(dictNew(ts, c2)))
		}},
		{`list(c2.copy())[:5]`, func() Value { return dictHead(ts, dictCall(ts, c2, "copy"), 5) }},
		{`do("big = {}\nfor i in range(3000): big[i if i % 2 else 's%d' % i] = i\nfor i in range(0, 3000, 5): del big[i if i % 2 else 's%d' % i]")`, func() Value {
			big = dictNew(ts)
			if dictEach(0, 3000, 1, func(i int64) Value { return dictSet(ts, big, bigKey(i), MakeInt(i)) }).IsNULL() {
				return NULL
			}
			return dictEach(0, 3000, 5, func(i int64) Value { return dictDel(ts, big, bigKey(i)) })
		}},
		{`list(big)[:30]`, func() Value { return dictHead(ts, big, 30) }},
		{`list(big)[-10:]`, func() Value { return dictTail(ts, big, 10) }},
		{`(len(big), big.__sizeof__())`, func() Value { return dictTuple(setLen(ts, big), sizeof(big)) }},
		{`[big.popitem() for _ in range(3)]`, func() Value { return dictPopitems(ts, big, 3) }},
		{`list(big.values())[-5:]`, func() Value { return dictTail(ts, dictCall(ts, big, "values"), 5) }},
		{`({}.__sizeof__(), dict.fromkeys("a").__sizeof__(), dict.fromkeys([1]).__sizeof__(), dict.fromkeys(range(6)).__sizeof__(), dict.fromkeys(range(100)).__sizeof__())`, func() Value {
			return dictTuple(sizeof(dictNew(ts)), sizeof(fromkeys(str("a"))), sizeof(fromkeys(setList(MakeInt(1)))),
				sizeof(fromkeys(setList(setRange(0, 6, 1)...))), sizeof(fromkeys(setList(setRange(0, 100, 1)...))))
		}},
		{`({1: 1, 2: 2, 3: 3}.__sizeof__(), {0: 0, 1: 1, 2: 2, 3: 3, 4: 4, 5: 5, 6: 6, 7: 7, 8: 8, 9: 9}.__sizeof__(), {"a": 1, "b": 1, "c": 1, "d": 1, "e": 1, "f": 1}.__sizeof__())`, func() Value {
			return dictTuple(sizeof(_PyDict_FromItems(ts, stack[2:], 2, stack[3:], 2, 3)),
				sizeof(_PyDict_FromItems(ts, stack, 2, stack[1:], 2, 10)),
				sizeof(_PyDict_FromItems(ts, strStack, 2, strStack[1:], 2, 6)))
		}},
		{`{0: 0, 1: 1, 2: 2, 3: 3, 4: 4, 5: 5, 6: 6, 7: 7, 8: 8, 9: 9}`, func() Value {
			return _PyDict_FromItems(ts, stack, 2, stack[1:], 2, 10)
		}},
		{`dict.fromkeys(set(range(20)))`, func() Value { return fromkeys(PySet_New(ts, setList(setRange(0, 20, 1)...))) }},
		{`dict.fromkeys(frozenset(strs), 1)`, func() Value {
			return fromkeys(PyFrozenSet_New(ts, setList(strs...)), MakeInt(1))
		}},
		{`dict.fromkeys(dict.fromkeys(strs))`, func() Value { return fromkeys(fromkeys(setList(strs...))) }},
		{`(dict.fromkeys(set(range(20))).__sizeof__(), dict.fromkeys(dict.fromkeys(strs)).__sizeof__(), dict.fromkeys(frozenset(strs)).__sizeof__())`, func() Value {
			return dictTuple(sizeof(fromkeys(PySet_New(ts, setList(setRange(0, 20, 1)...)))),
				sizeof(fromkeys(fromkeys(setList(strs...)))),
				sizeof(fromkeys(PyFrozenSet_New(ts, setList(strs...)))))
		}},
		{`do("cl = dict.fromkeys(range(10)); cl.clear(); cl['a'] = 1")`, func() Value {
			if dictAssign(&cl, fromkeys(setList(setRange(0, 10, 1)...))).IsNULL() || dictCall(ts, cl, "clear").IsNULL() {
				return NULL
			}
			return dictSet(ts, cl, str("a"), MakeInt(1))
		}},
		{`(cl, cl.__sizeof__())`, func() Value { return dictTuple(cl, sizeof(cl)) }},
	})
}

func TestDictMethods(t *testing.T) {
	ts := newTestThreadState(t)
	dict := typeValue(&PyDict_Type)
	str := PyUnicode_FromString
	i := MakeInt
	d := dictKV(t, ts, str("a"), i(1), str("b"), i(2), i(3), setList(i(4)))
	get := func(args ...Value) Value { return dictCall(ts, d, "get", args...) }
	src := `d = {"a": 1, "b": 2, 3: [4]}
`
	dictDiff(t, ts, src, []setCase{
		{`d.get("a")`, func() Value { return get(str("a")) }},
		{`d.get("z")`, func() Value { return get(str("z")) }},
		{`d.get("z", 0)`, func() Value { return get(str("z"), i(0)) }},
		{`d.get(3)`, func() Value { return get(i(3)) }},
		{`d.get(3.0)`, func() Value { return get(MakeFloat(3)) }},
		{`d.get([])`, func() Value { return get(setList()) }},
		{`d.get()`, func() Value { return get() }},
		{`d.get(1, 2, 3)`, func() Value { return get(i(1), i(2), i(3)) }},
		{`d.setdefault("c")`, func() Value { return dictCall(ts, d, "setdefault", str("c")) }},
		{`d.setdefault("a", 5)`, func() Value { return dictCall(ts, d, "setdefault", str("a"), i(5)) }},
		{`d.setdefault("e", [])`, func() Value { return dictCall(ts, d, "setdefault", str("e"), setList()) }},
		{`d.setdefault([])`, func() Value { return dictCall(ts, d, "setdefault", setList()) }},
		{`d.setdefault()`, func() Value { return dictCall(ts, d, "setdefault") }},
		{`d`, func() Value { return d }},
		{`d.pop("c")`, func() Value { return dictCall(ts, d, "pop", str("c")) }},
		{`d.pop("zz")`, func() Value { return dictCall(ts, d, "pop", str("zz")) }},
		{`d.pop("zz", 7)`, func() Value { return dictCall(ts, d, "pop", str("zz"), i(7)) }},
		{`d.pop()`, func() Value { return dictCall(ts, d, "pop") }},
		{`d.pop(1, 2, 3)`, func() Value { return dictCall(ts, d, "pop", i(1), i(2), i(3)) }},
		{`{}.pop([])`, func() Value { return dictCall(ts, dictNew(ts), "pop", setList()) }},
		{`{}.pop([], 1)`, func() Value { return dictCall(ts, dictNew(ts), "pop", setList(), i(1)) }},
		{`{1: 2}.pop([])`, func() Value { return dictCall(ts, dictKV(t, ts, i(1), i(2)), "pop", setList()) }},
		{`d.popitem()`, func() Value { return dictCall(ts, d, "popitem") }},
		{`{}.popitem()`, func() Value { return dictCall(ts, dictNew(ts), "popitem") }},
		{`d`, func() Value { return d }},
		{`d.update({"x": 1}, y=2)`, func() Value {
			return dictCallKw(ts, setGetAttr(ts, d, "update"), []Value{dictKV(t, ts, str("x"), i(1))}, "y", i(2))
		}},
		{`d.update([("p", 1), ["q", 2]])`, func() Value {
			return dictCall(ts, d, "update", setList(PyTuple_Pack(str("p"), i(1)), setList(str("q"), i(2))))
		}},
		{`d.update({"m": 1}.items())`, func() Value {
			return dictCall(ts, d, "update", dictCall(ts, dictKV(t, ts, str("m"), i(1)), "items"))
		}},
		{`d.update({"mp": 5}.keys().mapping)`, func() Value {
			return dictCall(ts, d, "update", setGetAttr(ts, dictCall(ts, dictKV(t, ts, str("mp"), i(5)), "keys"), "mapping"))
		}},
		{`d.update(a=10)`, func() Value { return dictCallKw(ts, setGetAttr(ts, d, "update"), nil, "a", i(10)) }},
		{`d`, func() Value { return d }},
		{`d.update([1])`, func() Value { return dictCall(ts, d, "update", setList(i(1))) }},
		{`d.update(["abc"])`, func() Value { return dictCall(ts, d, "update", setList(str("abc"))) }},
		{`d.update([("a", 1), "xyz"])`, func() Value {
			return dictCall(ts, d, "update", setList(PyTuple_Pack(str("a"), i(1)), str("xyz")))
		}},
		{`d.update([("a", 1), ([], 2)])`, func() Value {
			return dictCall(ts, d, "update", setList(PyTuple_Pack(str("a"), i(1)), PyTuple_Pack(setList(), i(2))))
		}},
		{`d.update(1)`, func() Value { return dictCall(ts, d, "update", i(1)) }},
		{`d.update({}, {})`, func() Value { return dictCall(ts, d, "update", dictNew(ts), dictNew(ts)) }},
		{`d.update(**{1: 2})`, func() Value {
			// The keywords reach dict_update as they are, as in
			// cfunction_call.
			return dict_update(ts, d, asTuple(PyTuple_Pack()), asDict(dictKV(t, ts, i(1), i(2))))
		}},
		{`len(d)`, func() Value { return setLen(ts, d) }},
		{`dict.fromkeys("ab")`, func() Value { return dictFromKeys(ts, str("ab")) }},
		{`dict.fromkeys("ab", 0)`, func() Value { return dictFromKeys(ts, str("ab"), i(0)) }},
		{`{}.fromkeys([1])`, func() Value { return dictCall(ts, dictNew(ts), "fromkeys", setList(i(1))) }},
		{`dict.fromkeys()`, func() Value { return dictFromKeys(ts) }},
		{`dict.fromkeys([], 1, 2)`, func() Value { return dictFromKeys(ts, setList(), i(1), i(2)) }},
		{`dict.fromkeys(1)`, func() Value { return dictFromKeys(ts, i(1)) }},
		{`dict.fromkeys([[]])`, func() Value { return dictFromKeys(ts, setList(setList())) }},
		{`d.copy()`, func() Value { return dictCall(ts, d, "copy") }},
		{`d.copy() is d`, func() Value { return setIs(dictCall(ts, d, "copy"), d) }},
		{`d.__contains__("a")`, func() Value { return dictCall(ts, d, "__contains__", str("a")) }},
		{`d.__contains__([])`, func() Value { return dictCall(ts, d, "__contains__", setList()) }},
		{`d.__getitem__("a")`, func() Value { return dictCall(ts, d, "__getitem__", str("a")) }},
		{`d.__getitem__("zz")`, func() Value { return dictCall(ts, d, "__getitem__", str("zz")) }},
		{`d[[]]`, func() Value { return dictGetItem(ts, d, setList()) }},
		{`d[(1, [])]`, func() Value { return dictGetItem(ts, d, PyTuple_Pack(i(1), setList())) }},
		{`[] in d`, func() Value { return setIn(ts, setList(), d) }},
		{`hash({})`, func() Value { return setHashOf(ts, dictNew(ts)) }},
		{`list(d.__reversed__())`, func() Value { return dictReversed(ts, d) }},
		{`dict.__class_getitem__((int, str))`, func() Value {
			return dictCall(ts, dict, "__class_getitem__", PyTuple_Pack(typeValue(&PyLong_Type), typeValue(&PyUnicode_Type)))
		}},
		{`d | {"z": 0}`, func() Value { return dictBinop(ts, PyNumber_Or, d, dictKV(t, ts, str("z"), i(0))) }},
		{`{"z": 0, "a": -1} | d`, func() Value {
			return dictBinop(ts, PyNumber_Or, dictKV(t, ts, str("z"), i(0), str("a"), i(-1)), d)
		}},
		{`d | 1`, func() Value { return dictBinop(ts, PyNumber_Or, d, i(1)) }},
		{`d | [("q", 1)]`, func() Value { return dictBinop(ts, PyNumber_Or, d, dictPairs(str("q"), i(1))) }},
		{`do("d |= [('w', 1)]")`, func() Value {
			r := dictBinop(ts, PyNumber_InPlaceOr, d, dictPairs(str("w"), i(1)))
			if r.IsNULL() {
				return NULL
			}
			d = r
			return Py_None
		}},
		{`d`, func() Value { return d }},
		{`do("d |= 1")`, func() Value {
			if dictBinop(ts, PyNumber_InPlaceOr, d, i(1)).IsNULL() {
				return NULL
			}
			return Py_None
		}},
		{`d == dict(d)`, func() Value { return setCompare(ts, d, dictNew(ts, d), Py_EQ) }},
		{`d != {}`, func() Value { return setCompare(ts, d, dictNew(ts), Py_NE) }},
		{`d < {}`, func() Value { return setCompare(ts, d, dictNew(ts), Py_LT) }},
		{`{1: 1} == {1: 1.0}`, func() Value {
			return setCompare(ts, dictKV(t, ts, i(1), i(1)), dictKV(t, ts, i(1), MakeFloat(1)), Py_EQ)
		}},
		{`{1: 1} == {1: 2}`, func() Value { return setCompare(ts, dictKV(t, ts, i(1), i(1)), dictKV(t, ts, i(1), i(2)), Py_EQ) }},
		{`{1: 1} == {2: 1}`, func() Value { return setCompare(ts, dictKV(t, ts, i(1), i(1)), dictKV(t, ts, i(2), i(1)), Py_EQ) }},
		{`{"a": 1, "b": 2} == {"b": 2, "a": 1}`, func() Value {
			return setCompare(ts, dictKV(t, ts, str("a"), i(1), str("b"), i(2)), dictKV(t, ts, str("b"), i(2), str("a"), i(1)), Py_EQ)
		}},
		{`{1: 1} == [1]`, func() Value { return setCompare(ts, dictKV(t, ts, i(1), i(1)), setList(i(1)), Py_EQ) }},
		{`dict(d, x=1)`, func() Value { return dictCallKw(ts, dict, []Value{d}, "x", i(1)) }},
		{`dict(a=1, b=2)`, func() Value { return dictCallKw(ts, dict, nil, "a", i(1), "b", i(2)) }},
		{`dict([("a", 1)], a=2)`, func() Value { return dictCallKw(ts, dict, []Value{dictPairs(str("a"), i(1))}, "a", i(2)) }},
		{`dict(1, 2)`, func() Value { return dictNew(ts, i(1), i(2)) }},
		{`dict([(1, 2)], [(3, 4)])`, func() Value { return dictNew(ts, dictPairs(i(1), i(2)), dictPairs(i(3), i(4))) }},
		{`dict(1)`, func() Value { return dictNew(ts, i(1)) }},
		{`dict.__new__(dict, 1, 2)`, func() Value { return dictCall(ts, dict, "__new__", dict, i(1), i(2)) }},
		{`d.__init__({"z": 1})`, func() Value { return dictCall(ts, d, "__init__", dictKV(t, ts, str("z"), i(1))) }},
		{`d.__init__(1, 2)`, func() Value { return dictCall(ts, d, "__init__", i(1), i(2)) }},
		{`do("del d['a']")`, func() Value { return dictDel(ts, d, str("a")) }},
		{`do("del d['nope']")`, func() Value { return dictDel(ts, d, str("nope")) }},
		{`do("del d[[]]")`, func() Value { return dictDel(ts, d, setList()) }},
		{`do("d[1] = 'one'")`, func() Value { return dictSet(ts, d, i(1), str("one")) }},
		{`(d[1.0], d[True])`, func() Value { return dictTuple(dictGetItem(ts, d, MakeFloat(1)), dictGetItem(ts, d, Py_True)) }},
		{`do("d[[]] = 1")`, func() Value { return dictSet(ts, d, setList(), i(1)) }},
		{`d`, func() Value { return d }},
		{`d.clear()`, func() Value { return dictCall(ts, d, "clear") }},
		{`(d, len(d), d.__sizeof__())`, func() Value { return dictTuple(d, setLen(ts, d), dictCall(ts, d, "__sizeof__")) }},
	})
}

// TestDictMutatingEq checks the restarts of the lookups when == changes the
// dict, the conversion of the table emptied by == (gh-140551) and errors
// raised by ==, with setobject_test.go's key K.
func TestDictMutatingEq(t *testing.T) {
	ts := newTestThreadState(t)
	if PyType_Ready(ts, &setTestKeyType) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	saved := setTestKeyEq
	t.Cleanup(func() { setTestKeyEq = saved })
	k := func(v int64) Value { return valueOf(&setTestKey{Object: Object{ObType: &setTestKeyType}, v: v}) }
	ks := func(vs ...int64) Value {
		items := make([]Value, len(vs))
		for i, v := range vs {
			items[i] = k(v)
		}
		return setList(items...)
	}
	str := PyUnicode_FromString
	var d Value
	grown := false
	clearFalse := func(a, b Value) Value {
		if dictCall(ts, d, "clear").IsNULL() {
			return NULL
		}
		return Py_False
	}
	delTrue := func(a, b Value) Value {
		if dictDel(ts, d, a).IsNULL() {
			return NULL
		}
		return Py_True
	}
	growFalse := func(a, b Value) Value {
		if !grown {
			grown = true
			if dictCall(ts, d, "update", dictFromKeys(ts, setList(setRange(100, 140, 1)...))).IsNULL() {
				return NULL
			}
		}
		return Py_False
	}
	boom := func(a, b Value) Value {
		PyErr_SetString(ts, PyExc_ValueError, "boom")
		return NULL
	}
	always := func(a, b Value) Value { return Py_True }
	never := func(a, b Value) Value { return Py_False }
	newD := func(eq func(a, b Value) Value) func() Value {
		return func() Value {
			d = dictKV(t, ts, k(1), str("one"))
			setTestKeyEq = eq
			return Py_None
		}
	}
	use := func(eq func(a, b Value) Value) func() Value {
		return func() Value {
			setTestKeyEq = eq
			return Py_None
		}
	}
	src := `class K:
    def __init__(self, v): self.v = v
    def __hash__(self): return 1
    def __eq__(self, other): return eq(self, other)
    def __repr__(self): return "K(%d)" % self.v
def clear_false(a, b):
    d.clear()
    return False
def del_true(a, b):
    del d[a]
    return True
grown = False
def grow_false(a, b):
    global grown
    if not grown:
        grown = True
        d.update(dict.fromkeys(range(100, 140)))
    return False
def boom(a, b):
    raise ValueError("boom")
def always(a, b):
    return True
def never(a, b):
    return False
`
	dictDiff(t, ts, src, []setCase{
		{`do("d = {K(1): 'one'}; eq = clear_false")`, newD(clearFalse)},
		{`do("d[K(2)] = 'two'")`, func() Value { return dictSet(ts, d, k(2), str("two")) }},
		{`(d, d.__sizeof__())`, func() Value { return dictTuple(d, dictCall(ts, d, "__sizeof__")) }},
		{`do("d = {K(1): 'one'}; eq = clear_false")`, newD(clearFalse)},
		{`d.setdefault(K(2), 'x')`, func() Value { return dictCall(ts, d, "setdefault", k(2), str("x")) }},
		{`d`, func() Value { return d }},
		{`do("d = {K(1): 'one'}; eq = clear_false")`, newD(clearFalse)},
		{`d.pop(K(2))`, func() Value { return dictCall(ts, d, "pop", k(2)) }},
		{`do("d = {K(1): 'one'}; eq = clear_false")`, newD(clearFalse)},
		{`d.get(K(2), 'dflt')`, func() Value { return dictCall(ts, d, "get", k(2), str("dflt")) }},
		{`d`, func() Value { return d }},
		{`do("d = {K(1): 'one'}; eq = del_true")`, newD(delTrue)},
		{`K(2) in d`, func() Value { return setIn(ts, k(2), d) }},
		{`d`, func() Value { return d }},
		{`do("d = {K(1): 'one'}; eq = del_true")`, newD(delTrue)},
		{`do("d[K(2)] = 'two'")`, func() Value { return dictSet(ts, d, k(2), str("two")) }},
		{`d`, func() Value { return d }},
		{`do("d = {K(1): 'one'}; eq = grow_false")`, newD(growFalse)},
		{`do("d[K(2)] = 'two'")`, func() Value { return dictSet(ts, d, k(2), str("two")) }},
		{`(len(d), list(d)[:2], list(d)[-2:])`, func() Value {
			return dictTuple(setLen(ts, d), dictHead(ts, d, 2), dictTail(ts, d, 2))
		}},
		{`do("d = {K(1): 'one'}; eq = boom")`, newD(boom)},
		{`do("d[K(2)] = 1")`, func() Value { return dictSet(ts, d, k(2), MakeInt(1)) }},
		{`K(2) in d`, func() Value { return setIn(ts, k(2), d) }},
		{`d.get(K(2))`, func() Value { return dictCall(ts, d, "get", k(2)) }},
		{`d.pop(K(2))`, func() Value { return dictCall(ts, d, "pop", k(2)) }},
		{`d.setdefault(K(2))`, func() Value { return dictCall(ts, d, "setdefault", k(2)) }},
		{`d[K(2)]`, func() Value { return dictGetItem(ts, d, k(2)) }},
		{`do("del d[K(2)]")`, func() Value { return dictDel(ts, d, k(2)) }},
		{`dict.fromkeys([K(1), K(2)])`, func() Value { return dictFromKeys(ts, ks(1, 2)) }},
		{`{K(1): 1} == {K(2): 1}`, func() Value {
			return setCompare(ts, dictKV(t, ts, k(1), MakeInt(1)), dictKV(t, ts, k(2), MakeInt(1)), Py_EQ)
		}},
		{`{K(1): 1} | {K(2): 2}`, func() Value {
			return dictBinop(ts, PyNumber_Or, dictKV(t, ts, k(1), MakeInt(1)), dictKV(t, ts, k(2), MakeInt(2)))
		}},
		{`d.keys() & [K(2)]`, func() Value { return dictBinop(ts, PyNumber_And, dictCall(ts, d, "keys"), ks(2)) }},
		{`(K(2), 1) in d.items()`, func() Value { return setIn(ts, PyTuple_Pack(k(2), MakeInt(1)), dictCall(ts, d, "items")) }},
		{`d`, func() Value { return d }},
		{`do("eq = always")`, use(always)},
		{`dict.fromkeys([K(1), K(2), K(3)])`, func() Value { return dictFromKeys(ts, ks(1, 2, 3)) }},
		{`{K(1): 1} == {K(2): 1}`, func() Value {
			return setCompare(ts, dictKV(t, ts, k(1), MakeInt(1)), dictKV(t, ts, k(2), MakeInt(1)), Py_EQ)
		}},
		{`{K(1): 1}.items() == {K(2): 1}.items()`, func() Value {
			return setCompare(ts, dictCall(ts, dictKV(t, ts, k(1), MakeInt(1)), "items"),
				dictCall(ts, dictKV(t, ts, k(2), MakeInt(1)), "items"), Py_EQ)
		}},
		{`dict([(K(1), 1), (K(2), 2)])`, func() Value { return dictNew(ts, dictPairs(k(1), MakeInt(1), k(2), MakeInt(2))) }},
		{`do("eq = never")`, use(never)},
		{`dict.fromkeys([K(i) for i in range(20)])`, func() Value {
			var vs []int64
			for i := range int64(20) {
				vs = append(vs, i)
			}
			return dictFromKeys(ts, ks(vs...))
		}},
		{`{K(1): 1} == {K(2): 1}`, func() Value {
			return setCompare(ts, dictKV(t, ts, k(1), MakeInt(1)), dictKV(t, ts, k(2), MakeInt(1)), Py_EQ)
		}},
	})
}

func TestDictIterators(t *testing.T) {
	ts := newTestThreadState(t)
	fromkeys := func(n int64) Value { return dictFromKeys(ts, setList(setRange(0, n, 1)...)) }
	str := PyUnicode_FromString
	hint := func(it Value) Value { return dictCall(ts, it, "__length_hint__") }
	var d, it, rit Value
	dictDiff315(t, ts, "", []setCase{
		{`do("d = dict.fromkeys(range(3)); it = iter(d)")`, func() Value {
			if dictAssign(&d, fromkeys(3)).IsNULL() {
				return NULL
			}
			return dictAssign(&it, dictIter(ts, d))
		}},
		{`it.__length_hint__()`, func() Value { return hint(it) }},
		{`next(it)`, func() Value { return dictNext(ts, it) }},
		{`it.__length_hint__()`, func() Value { return hint(it) }},
		{`do("d[10] = 1")`, func() Value { return dictSet(ts, d, MakeInt(10), MakeInt(1)) }},
		{`it.__length_hint__()`, func() Value { return hint(it) }},
		{`next(it)`, func() Value { return dictNext(ts, it) }},
		{`do("del d[10]")`, func() Value { return dictDel(ts, d, MakeInt(10)) }},
		{`next(it)`, func() Value { return dictNext(ts, it) }},
		{`it.__length_hint__()`, func() Value { return hint(it) }},
		{`do("d = dict.fromkeys(range(3)); it = iter(d); next(it); del d[0]; d[3] = None")`, func() Value {
			if dictAssign(&d, fromkeys(3)).IsNULL() || dictAssign(&it, dictIter(ts, d)).IsNULL() ||
				dictNext(ts, it).IsNULL() || dictDel(ts, d, MakeInt(0)).IsNULL() {
				return NULL
			}
			return dictSet(ts, d, MakeInt(3), Py_None)
		}},
		{`[next(it), next(it)]`, func() Value {
			a := dictNext(ts, it)
			if a.IsNULL() {
				return NULL
			}
			b := dictNext(ts, it)
			if b.IsNULL() {
				return NULL
			}
			return setList(a, b)
		}},
		{`next(it)`, func() Value { return dictNext(ts, it) }},
		{`next(it)`, func() Value { return dictNext(ts, it) }},
		{`do("d = {'a': 1, 'b': 2}; it = iter(d.items())")`, func() Value {
			d = dictKV(t, ts, str("a"), MakeInt(1), str("b"), MakeInt(2))
			return dictAssign(&it, dictIter(ts, dictCall(ts, d, "items")))
		}},
		{`next(it)`, func() Value { return dictNext(ts, it) }},
		{`list(it)`, func() Value { return dictList(ts, it) }},
		{`next(it)`, func() Value { return dictNext(ts, it) }},
		{`do("d = {'a': 1, 'b': 2, 'c': 3}; it = iter(d.values()); next(it); del d['b']; d['d'] = 4")`, func() Value {
			d = dictKV(t, ts, str("a"), MakeInt(1), str("b"), MakeInt(2), str("c"), MakeInt(3))
			if dictAssign(&it, dictIter(ts, dictCall(ts, d, "values"))).IsNULL() ||
				dictNext(ts, it).IsNULL() || dictDel(ts, d, str("b")).IsNULL() {
				return NULL
			}
			return dictSet(ts, d, str("d"), MakeInt(4))
		}},
		{`list(it)`, func() Value { return dictList(ts, it) }},
		{`do("d = dict.fromkeys(range(3)); it = iter(d.values()); next(it); del d[0]; d[3] = 'x'")`, func() Value {
			if dictAssign(&d, fromkeys(3)).IsNULL() || dictAssign(&it, dictIter(ts, dictCall(ts, d, "values"))).IsNULL() ||
				dictNext(ts, it).IsNULL() || dictDel(ts, d, MakeInt(0)).IsNULL() {
				return NULL
			}
			return dictSet(ts, d, MakeInt(3), str("x"))
		}},
		{`list(it)`, func() Value { return dictList(ts, it) }},
		{`do("d = dict.fromkeys(range(3)); it = iter(d.items()); next(it); del d[0]; d[3] = 'x'")`, func() Value {
			if dictAssign(&d, fromkeys(3)).IsNULL() || dictAssign(&it, dictIter(ts, dictCall(ts, d, "items"))).IsNULL() ||
				dictNext(ts, it).IsNULL() || dictDel(ts, d, MakeInt(0)).IsNULL() {
				return NULL
			}
			return dictSet(ts, d, MakeInt(3), str("x"))
		}},
		{`list(it)`, func() Value { return dictList(ts, it) }},
		{`do("d = dict.fromkeys(range(5)); del d[0]; del d[1]; rit = reversed(d)")`, func() Value {
			if dictAssign(&d, fromkeys(5)).IsNULL() || dictDel(ts, d, MakeInt(0)).IsNULL() || dictDel(ts, d, MakeInt(1)).IsNULL() {
				return NULL
			}
			return dictAssign(&rit, dictCall(ts, d, "__reversed__"))
		}},
		{`rit.__length_hint__()`, func() Value { return hint(rit) }},
		{`next(rit)`, func() Value { return dictNext(ts, rit) }},
		{`rit.__length_hint__()`, func() Value { return hint(rit) }},
		{`do("d[10] = None; del d[10]")`, func() Value {
			if dictSet(ts, d, MakeInt(10), Py_None).IsNULL() {
				return NULL
			}
			return dictDel(ts, d, MakeInt(10))
		}},
		{`[next(rit) for _ in range(3)]`, func() Value {
			var items []Value
			for range 3 {
				v := dictNext(ts, rit)
				if v.IsNULL() {
					return NULL
				}
				items = append(items, v)
			}
			return setList(items...)
		}},
		{`rit.__length_hint__()`, func() Value { return hint(rit) }},
		{`next(rit)`, func() Value { return dictNext(ts, rit) }},
		{`do("d = dict.fromkeys(range(5)); del d[0]; del d[1]; del d[2]; rit = reversed(d); d[10] = None; del d[10]")`, func() Value {
			if dictAssign(&d, fromkeys(5)).IsNULL() || dictDel(ts, d, MakeInt(0)).IsNULL() ||
				dictDel(ts, d, MakeInt(1)).IsNULL() || dictDel(ts, d, MakeInt(2)).IsNULL() ||
				dictAssign(&rit, dictCall(ts, d, "__reversed__")).IsNULL() ||
				dictSet(ts, d, MakeInt(10), Py_None).IsNULL() {
				return NULL
			}
			return dictDel(ts, d, MakeInt(10))
		}},
		{`list(rit)`, func() Value { return dictList(ts, rit) }},
		{`do("d = dict.fromkeys(range(5)); rit = reversed(d.items()); d[9] = 9")`, func() Value {
			if dictAssign(&d, fromkeys(5)).IsNULL() ||
				dictAssign(&rit, dictCall(ts, dictCall(ts, d, "items"), "__reversed__")).IsNULL() {
				return NULL
			}
			return dictSet(ts, d, MakeInt(9), MakeInt(9))
		}},
		{`next(rit)`, func() Value { return dictNext(ts, rit) }},
		{`list(reversed(dict.fromkeys(range(5), 7).items()))`, func() Value {
			return dictReversed(ts, dictCall(ts, dictFromKeys(ts, setList(setRange(0, 5, 1)...), MakeInt(7)), "items"))
		}},
		{`list(reversed({}))`, func() Value { return dictReversed(ts, dictNew(ts)) }},
		{`list(reversed({}.values()))`, func() Value { return dictReversed(ts, dictCall(ts, dictNew(ts), "values")) }},
		{`do("d = dict.fromkeys('abc'); rit = reversed(d.values()); next(rit); d.popitem(); d['z'] = 1")`, func() Value {
			if dictAssign(&d, dictFromKeys(ts, str("abc"))).IsNULL() ||
				dictAssign(&rit, dictCall(ts, dictCall(ts, d, "values"), "__reversed__")).IsNULL() ||
				dictNext(ts, rit).IsNULL() || dictCall(ts, d, "popitem").IsNULL() {
				return NULL
			}
			return dictSet(ts, d, str("z"), MakeInt(1))
		}},
		{`list(rit)`, func() Value { return dictList(ts, rit) }},
		{`[type(x).__name__ for x in (iter({}), iter({}.values()), iter({}.items()), reversed({}), reversed({}.values()), reversed({}.items()), {}.keys(), {}.values(), {}.items())]`, func() Value {
			e := dictNew(ts)
			var names []Value
			for _, x := range []Value{
				dictIter(ts, e), dictIter(ts, dictCall(ts, e, "values")), dictIter(ts, dictCall(ts, e, "items")),
				dictCall(ts, e, "__reversed__"), dictCall(ts, dictCall(ts, e, "values"), "__reversed__"),
				dictCall(ts, dictCall(ts, e, "items"), "__reversed__"),
				dictCall(ts, e, "keys"), dictCall(ts, e, "values"), dictCall(ts, e, "items"),
			} {
				name := setTypeName(ts, x)
				if name.IsNULL() {
					return NULL
				}
				names = append(names, name)
			}
			return setList(names...)
		}},
	})
}

func TestDictIteratorReduce(t *testing.T) {
	ts := newTestThreadState(t)
	if ts.interp.builtins == nil {
		t.Skip("dict iterators' __reduce__ waits for the builtins module")
	}
	var it, rit Value
	pairs := func() Value { return dictKV(t, ts, MakeInt(1), MakeInt(2), MakeInt(3), MakeInt(4)) }
	dictDiff(t, ts, "", []setCase{
		{`do("it = iter({1: 2, 3: 4}); next(it)")`, func() Value {
			if dictAssign(&it, dictIter(ts, pairs())).IsNULL() || dictNext(ts, it).IsNULL() {
				return NULL
			}
			return Py_None
		}},
		{`it.__reduce__()`, func() Value { return dictCall(ts, it, "__reduce__") }},
		{`list(it)`, func() Value { return dictList(ts, it) }},
		{`it.__reduce__()`, func() Value { return dictCall(ts, it, "__reduce__") }},
		{`do("it = iter({1: 2, 3: 4}.items())")`, func() Value {
			return dictAssign(&it, dictIter(ts, dictCall(ts, pairs(), "items")))
		}},
		{`it.__reduce__()`, func() Value { return dictCall(ts, it, "__reduce__") }},
		{`next(it)`, func() Value { return dictNext(ts, it) }},
		{`do("rit = reversed({1: 2, 3: 4}.values())")`, func() Value {
			return dictAssign(&rit, dictCall(ts, dictCall(ts, pairs(), "values"), "__reversed__"))
		}},
		{`rit.__reduce__()`, func() Value { return dictCall(ts, rit, "__reduce__") }},
		{`next(rit)`, func() Value { return dictNext(ts, rit) }},
	})
}

func TestDictViews(t *testing.T) {
	ts := newTestThreadState(t)
	str := PyUnicode_FromString
	i := MakeInt
	d := dictKV(t, ts, str("a"), i(1), str("b"), i(2), str("c"), i(3))
	e := dictKV(t, ts, str("b"), i(2), str("c"), i(30), str("d"), i(4))
	keys := func(x Value) Value { return dictCall(ts, x, "keys") }
	values := func(x Value) Value { return dictCall(ts, x, "values") }
	items := func(x Value) Value { return dictCall(ts, x, "items") }
	strset := func(xs ...string) Value { return PySet_New(ts, setList(setStrs(xs...)...)) }
	strlist := func(xs ...string) Value { return setList(setStrs(xs...)...) }
	sorted := func(v Value) Value { return dictSorted(ts, v) }
	var k, rd Value
	src := `d = {"a": 1, "b": 2, "c": 3}
e = {"b": 2, "c": 30, "d": 4}
`
	dictDiff(t, ts, src, []setCase{
		{`d.keys()`, func() Value { return keys(d) }},
		{`d.values()`, func() Value { return values(d) }},
		{`d.items()`, func() Value { return items(d) }},
		{`{}.keys()`, func() Value { return keys(dictNew(ts)) }},
		{`len(d.items())`, func() Value { return setLen(ts, items(d)) }},
		{`"a" in d.keys()`, func() Value { return setIn(ts, str("a"), keys(d)) }},
		{`"z" in d.keys()`, func() Value { return setIn(ts, str("z"), keys(d)) }},
		{`[] in d.keys()`, func() Value { return setIn(ts, setList(), keys(d)) }},
		{`("a", 1) in d.items()`, func() Value { return setIn(ts, PyTuple_Pack(str("a"), i(1)), items(d)) }},
		{`("a", 2) in d.items()`, func() Value { return setIn(ts, PyTuple_Pack(str("a"), i(2)), items(d)) }},
		{`("a",) in d.items()`, func() Value { return setIn(ts, PyTuple_Pack(str("a")), items(d)) }},
		{`[] in d.items()`, func() Value { return setIn(ts, setList(), items(d)) }},
		{`([], 1) in d.items()`, func() Value { return setIn(ts, PyTuple_Pack(setList(), i(1)), items(d)) }},
		{`1 in d.values()`, func() Value { return setIn(ts, i(1), values(d)) }},
		{`sorted(d.keys() & e.keys())`, func() Value { return sorted(dictBinop(ts, PyNumber_And, keys(d), keys(e))) }},
		{`sorted(d.keys() | e.keys())`, func() Value { return sorted(dictBinop(ts, PyNumber_Or, keys(d), keys(e))) }},
		{`sorted(d.keys() - e.keys())`, func() Value { return sorted(dictBinop(ts, PyNumber_Subtract, keys(d), keys(e))) }},
		{`sorted(d.keys() ^ e.keys())`, func() Value { return sorted(dictBinop(ts, PyNumber_Xor, keys(d), keys(e))) }},
		{`sorted(d.items() & e.items())`, func() Value { return sorted(dictBinop(ts, PyNumber_And, items(d), items(e))) }},
		{`sorted(d.items() | e.items())`, func() Value { return sorted(dictBinop(ts, PyNumber_Or, items(d), items(e))) }},
		{`sorted(d.items() - e.items())`, func() Value { return sorted(dictBinop(ts, PyNumber_Subtract, items(d), items(e))) }},
		{`sorted(d.items() ^ e.items())`, func() Value { return sorted(dictBinop(ts, PyNumber_Xor, items(d), items(e))) }},
		{`sorted(map(repr, d.keys() ^ e.items()))`, func() Value { return dictSortedReprs(ts, dictBinop(ts, PyNumber_Xor, keys(d), items(e))) }},
		{`sorted(d.keys() & ["a", "zz"])`, func() Value { return sorted(dictBinop(ts, PyNumber_And, keys(d), strlist("a", "zz"))) }},
		{`sorted(["a", "zz"] & d.keys())`, func() Value { return sorted(dictBinop(ts, PyNumber_And, strlist("a", "zz"), keys(d))) }},
		{`sorted({"a", "x"} - d.keys())`, func() Value { return sorted(dictBinop(ts, PyNumber_Subtract, strset("a", "x"), keys(d))) }},
		{`sorted({"a", "x"} ^ d.keys())`, func() Value { return sorted(dictBinop(ts, PyNumber_Xor, strset("a", "x"), keys(d))) }},
		{`sorted(["x"] | d.keys())`, func() Value { return sorted(dictBinop(ts, PyNumber_Or, strlist("x"), keys(d))) }},
		{`sorted(d.keys() & {"a", "b", "q", "r"})`, func() Value { return sorted(dictBinop(ts, PyNumber_And, keys(d), strset("a", "b", "q", "r"))) }},
		{`sorted(d.keys() & {"a"})`, func() Value { return sorted(dictBinop(ts, PyNumber_And, keys(d), strset("a"))) }},
		{`type(d.keys() & {"a"}).__name__`, func() Value { return setTypeName(ts, dictBinop(ts, PyNumber_And, keys(d), strset("a"))) }},
		{`type(d.keys() - d.keys()).__name__`, func() Value { return setTypeName(ts, dictBinop(ts, PyNumber_Subtract, keys(d), keys(d))) }},
		{`d.keys() & 1`, func() Value { return dictBinop(ts, PyNumber_And, keys(d), i(1)) }},
		{`d.keys() - 1`, func() Value { return dictBinop(ts, PyNumber_Subtract, keys(d), i(1)) }},
		{`d.items() ^ 1`, func() Value { return dictBinop(ts, PyNumber_Xor, items(d), i(1)) }},
		{`d.values() & set()`, func() Value { return dictBinop(ts, PyNumber_And, values(d), PySet_New(ts, NULL)) }},
		{`d.keys() == {"a", "b", "c"}`, func() Value { return setCompare(ts, keys(d), strset("a", "b", "c"), Py_EQ) }},
		{`{"a", "b", "c"} == d.keys()`, func() Value { return setCompare(ts, strset("a", "b", "c"), keys(d), Py_EQ) }},
		{`d.keys() == ["a", "b", "c"]`, func() Value { return setCompare(ts, keys(d), strlist("a", "b", "c"), Py_EQ) }},
		{`d.keys() < {"a", "b", "c", "d"}`, func() Value { return setCompare(ts, keys(d), strset("a", "b", "c", "d"), Py_LT) }},
		{`d.keys() <= d.keys()`, func() Value { return setCompare(ts, keys(d), keys(d), Py_LE) }},
		{`d.keys() > {"a"}`, func() Value { return setCompare(ts, keys(d), strset("a"), Py_GT) }},
		{`d.keys() >= e.keys()`, func() Value { return setCompare(ts, keys(d), keys(e), Py_GE) }},
		{`d.keys() != e.keys()`, func() Value { return setCompare(ts, keys(d), keys(e), Py_NE) }},
		{`d.items() == {("a", 1), ("b", 2), ("c", 3)}`, func() Value {
			return setCompare(ts, items(d), PySet_New(ts, dictPairs(str("a"), i(1), str("b"), i(2), str("c"), i(3))), Py_EQ)
		}},
		{`d.items() < e.items()`, func() Value { return setCompare(ts, items(d), items(e), Py_LT) }},
		{`d.values() == d.values()`, func() Value { return setCompare(ts, values(d), values(d), Py_EQ) }},
		{`d.keys() < 1`, func() Value { return setCompare(ts, keys(d), i(1), Py_LT) }},
		{`d.keys().isdisjoint(e.keys())`, func() Value { return dictCall(ts, keys(d), "isdisjoint", keys(e)) }},
		{`d.keys().isdisjoint(["x"])`, func() Value { return dictCall(ts, keys(d), "isdisjoint", strlist("x")) }},
		{`d.items().isdisjoint({("a", 1)})`, func() Value {
			return dictCall(ts, items(d), "isdisjoint", PySet_New(ts, dictPairs(str("a"), i(1))))
		}},
		{`d.keys().isdisjoint(1)`, func() Value { return dictCall(ts, keys(d), "isdisjoint", i(1)) }},
		{`do("k = d.keys()")`, func() Value { return dictAssign(&k, keys(d)) }},
		{`k.isdisjoint(k)`, func() Value { return dictCall(ts, k, "isdisjoint", k) }},
		{`{}.keys().isdisjoint({}.keys())`, func() Value { return dictCall(ts, keys(dictNew(ts)), "isdisjoint", keys(dictNew(ts))) }},
		{`d.keys().mapping`, func() Value { return setGetAttr(ts, keys(d), "mapping") }},
		{`d.items().mapping["a"]`, func() Value { return dictGetItem(ts, setGetAttr(ts, items(d), "mapping"), str("a")) }},
		{`list(reversed(d.keys()))`, func() Value { return dictReversed(ts, keys(d)) }},
		{`list(reversed(d.values()))`, func() Value { return dictReversed(ts, values(d)) }},
		{`list(reversed(d.items()))`, func() Value { return dictReversed(ts, items(d)) }},
		{`do("rd = {}; rd['self'] = rd; rd['k'] = rd.keys(); rd['v'] = rd.values(); rd['i'] = rd.items()")`, func() Value {
			rd = dictNew(ts)
			if dictSet(ts, rd, str("self"), rd).IsNULL() || dictSet(ts, rd, str("k"), keys(rd)).IsNULL() ||
				dictSet(ts, rd, str("v"), values(rd)).IsNULL() {
				return NULL
			}
			return dictSet(ts, rd, str("i"), items(rd))
		}},
		{`rd`, func() Value { return rd }},
		{`rd.keys()`, func() Value { return keys(rd) }},
		{`rd.values()`, func() Value { return values(rd) }},
		{`rd.items()`, func() Value { return items(rd) }},
		{`[rd]`, func() Value { return setList(rd) }},
	})
}

func TestDictSubclass(t *testing.T) {
	ts := newTestThreadState(t)
	str := PyUnicode_FromString
	i := MakeInt
	builtin := func(ml *PyMethodDef) Value { return PyCFunction_NewEx(ml, NULL, NULL) }
	missing := builtin(&PyMethodDef{MlName: "missing", MlFlags: METH_O,
		MlMeth: methO(func(ts *ThreadState, self, key Value) Value {
			return PyTuple_Pack(PyUnicode_FromString("missing"), key)
		})})
	raising := builtin(&PyMethodDef{MlName: "raising", MlFlags: METH_O,
		MlMeth: methO(func(ts *ThreadState, self, key Value) Value {
			PyErr_SetString(ts, PyExc_LookupError, "nope")
			return NULL
		})})
	onlyA := builtin(&PyMethodDef{MlName: "keys", MlFlags: METH_NOARGS,
		MlMeth: methNoargs(func(ts *ThreadState, self Value) Value { return setList(PyUnicode_FromString("a")) })})
	iterA := builtin(&PyMethodDef{MlName: "iter", MlFlags: METH_NOARGS,
		MlMeth: methNoargs(func(ts *ThreadState, self Value) Value {
			return dictIter(ts, setList(PyUnicode_FromString("a")))
		})})
	newType := func(name string, ns ...Value) Value {
		return mustOK(t, ts, PyObject_Vectorcall(ts, typeValue(&PyType_Type),
			[]Value{str(name), PyTuple_Pack(typeValue(&PyDict_Type)), dictKV(t, ts, ns...)}, nil))
	}
	D := newType("D", str("__missing__"), missing)
	D2 := newType("D2", str("keys"), onlyA, str("__iter__"), iterA)
	D3 := newType("D3", str("keys"), onlyA)
	D4 := newType("D4", str("__missing__"), raising)
	D5 := newType("D5", str("__missing__"), Py_None)
	call := func(cls Value, args ...Value) Value { return PyObject_Vectorcall(ts, cls, args, nil) }
	ab := func(cls Value) Value { return dictCallKw(ts, cls, nil, "a", i(1), "b", i(2)) }
	src := `def raising(k):
    raise LookupError("nope")
D = type("D", (dict,), {"__missing__": staticmethod(lambda k: ("missing", k))})
D2 = type("D2", (dict,), {"keys": staticmethod(lambda: ["a"]), "__iter__": staticmethod(lambda: iter(["a"]))})
D3 = type("D3", (dict,), {"keys": staticmethod(lambda: ["a"])})
D4 = type("D4", (dict,), {"__missing__": staticmethod(raising)})
D5 = type("D5", (dict,), {"__missing__": None})
`
	dictDiff(t, ts, src, []setCase{
		{`D()["x"]`, func() Value { return dictGetItem(ts, call(D), str("x")) }},
		{`D(a=1)["a"]`, func() Value { return dictGetItem(ts, dictCallKw(ts, D, nil, "a", i(1)), str("a")) }},
		{`D(a=1)`, func() Value { return dictCallKw(ts, D, nil, "a", i(1)) }},
		{`D().get("x")`, func() Value { return dictCall(ts, call(D), "get", str("x")) }},
		{`"x" in D()`, func() Value { return setIn(ts, str("x"), call(D)) }},
		{`D4()["x"]`, func() Value { return dictGetItem(ts, call(D4), str("x")) }},
		{`D5()["x"]`, func() Value { return dictGetItem(ts, call(D5), str("x")) }},
		{`type(D(a=1).copy()).__name__`, func() Value { return setTypeName(ts, dictCall(ts, dictCallKw(ts, D, nil, "a", i(1)), "copy")) }},
		{`D.fromkeys("ab")`, func() Value { return dictCall(ts, D, "fromkeys", str("ab")) }},
		{`type(D.fromkeys("ab")).__name__`, func() Value { return setTypeName(ts, dictCall(ts, D, "fromkeys", str("ab"))) }},
		{`type(D.fromkeys({"a": 1})).__name__`, func() Value {
			return setTypeName(ts, dictCall(ts, D, "fromkeys", dictKV(t, ts, str("a"), i(1))))
		}},
		{`D(a=1) == {"a": 1}`, func() Value {
			return setCompare(ts, dictCallKw(ts, D, nil, "a", i(1)), dictKV(t, ts, str("a"), i(1)), Py_EQ)
		}},
		{`D(a=1) | {"b": 2}`, func() Value {
			return dictBinop(ts, PyNumber_Or, dictCallKw(ts, D, nil, "a", i(1)), dictKV(t, ts, str("b"), i(2)))
		}},
		{`type(D(a=1) | {"b": 2}).__name__`, func() Value {
			return setTypeName(ts, dictBinop(ts, PyNumber_Or, dictCallKw(ts, D, nil, "a", i(1)), dictKV(t, ts, str("b"), i(2))))
		}},
		{`type({"b": 2} | D(a=1)).__name__`, func() Value {
			return setTypeName(ts, dictBinop(ts, PyNumber_Or, dictKV(t, ts, str("b"), i(2)), dictCallKw(ts, D, nil, "a", i(1))))
		}},
		{`D({"a": 1}, b=2)`, func() Value { return dictCallKw(ts, D, []Value{dictKV(t, ts, str("a"), i(1))}, "b", i(2)) }},
		{`D(1)`, func() Value { return call(D, i(1)) }},
		{`D([1])`, func() Value { return call(D, setList(i(1))) }},
		{`D(1, 2)`, func() Value { return call(D, i(1), i(2)) }},
		{`dict(D2(a=1, b=2))`, func() Value { return dictNew(ts, ab(D2)) }},
		{`dict(D3(a=1, b=2))`, func() Value { return dictNew(ts, ab(D3)) }},
		{`{"z": 0}.update(D2(a=1, b=2))`, func() Value { return dictCall(ts, dictKV(t, ts, str("z"), i(0)), "update", ab(D2)) }},
		{`(lambda x: (x.update(D2(a=1, b=2)), x)[1])({"z": 0})`, func() Value {
			x := dictKV(t, ts, str("z"), i(0))
			if dictCall(ts, x, "update", ab(D2)).IsNULL() {
				return NULL
			}
			return x
		}},
		{`dict(D2(a=1, b=2).items())`, func() Value { return dictNew(ts, dictCall(ts, ab(D2), "items")) }},
		{`D2(a=1, b=2).copy()`, func() Value { return dictCall(ts, ab(D2), "copy") }},
		{`list(D2(a=1, b=2))`, func() Value { return dictList(ts, ab(D2)) }},
		{`D2(a=1, b=2) == {"a": 1, "b": 2}`, func() Value {
			return setCompare(ts, ab(D2), dictKV(t, ts, str("a"), i(1), str("b"), i(2)), Py_EQ)
		}},
	})
}

func TestDictDocs(t *testing.T) {
	ts := newTestThreadState(t)
	dict := typeValue(&PyDict_Type)
	e := dictNew(ts)
	keysType := dictTypeOf(dictCall(ts, e, "keys"))
	itemsType := dictTypeOf(dictCall(ts, e, "items"))
	valuesType := dictTypeOf(dictCall(ts, e, "values"))
	attr := func(v Value, names ...string) Value { return setGetAttr(ts, v, names...) }
	dictDiff(t, ts, "", []setCase{
		{`dict.__doc__`, func() Value { return attr(dict, "__doc__") }},
		{`dict.__text_signature__`, func() Value { return attr(dict, "__text_signature__") }},
		{`dict.get.__doc__`, func() Value { return attr(dict, "get", "__doc__") }},
		{`dict.get.__text_signature__`, func() Value { return attr(dict, "get", "__text_signature__") }},
		{`dict.pop.__doc__`, func() Value { return attr(dict, "pop", "__doc__") }},
		{`dict.pop.__text_signature__`, func() Value { return attr(dict, "pop", "__text_signature__") }},
		{`dict.fromkeys.__doc__`, func() Value { return attr(dict, "fromkeys", "__doc__") }},
		{`dict.fromkeys.__text_signature__`, func() Value { return attr(dict, "fromkeys", "__text_signature__") }},
		{`dict.update.__doc__`, func() Value { return attr(dict, "update", "__doc__") }},
		{`dict.update.__text_signature__`, func() Value { return attr(dict, "update", "__text_signature__") }},
		{`dict.__getitem__.__doc__`, func() Value { return attr(dict, "__getitem__", "__doc__") }},
		{`dict.__getitem__.__text_signature__`, func() Value { return attr(dict, "__getitem__", "__text_signature__") }},
		{`dict.__contains__.__doc__`, func() Value { return attr(dict, "__contains__", "__doc__") }},
		{`dict.__class_getitem__.__doc__`, func() Value { return attr(dict, "__class_getitem__", "__doc__") }},
		{`dict.__sizeof__.__doc__`, func() Value { return attr(dict, "__sizeof__", "__doc__") }},
		{`dict.__reversed__.__doc__`, func() Value { return attr(dict, "__reversed__", "__doc__") }},
		{`dict.popitem.__doc__`, func() Value { return attr(dict, "popitem", "__doc__") }},
		{`dict.setdefault.__doc__`, func() Value { return attr(dict, "setdefault", "__doc__") }},
		{`dict.keys.__doc__`, func() Value { return attr(dict, "keys", "__doc__") }},
		{`dict.items.__doc__`, func() Value { return attr(dict, "items", "__doc__") }},
		{`dict.values.__doc__`, func() Value { return attr(dict, "values", "__doc__") }},
		{`dict.copy.__doc__`, func() Value { return attr(dict, "copy", "__doc__") }},
		{`dict.clear.__doc__`, func() Value { return attr(dict, "clear", "__doc__") }},
		{`type({}.keys()).isdisjoint.__doc__`, func() Value { return attr(keysType, "isdisjoint", "__doc__") }},
		{`type({}.keys()).__reversed__.__doc__`, func() Value { return attr(keysType, "__reversed__", "__doc__") }},
		{`type({}.items()).__reversed__.__doc__`, func() Value { return attr(itemsType, "__reversed__", "__doc__") }},
		{`type({}.values()).__reversed__.__doc__`, func() Value { return attr(valuesType, "__reversed__", "__doc__") }},
		{`type({}.keys()).mapping.__doc__`, func() Value { return attr(keysType, "mapping", "__doc__") }},
		{`iter({}).__length_hint__.__doc__`, func() Value { return attr(dictIter(ts, e), "__length_hint__", "__doc__") }},
		{`iter({}).__reduce__.__doc__`, func() Value { return attr(dictIter(ts, e), "__reduce__", "__doc__") }},
		{`(dict.__hash__, type({}.keys()).__hash__, type({}.values()).__hash__ is object.__hash__)`, func() Value {
			return dictTuple(attr(dict, "__hash__"), attr(keysType, "__hash__"),
				setIs(attr(valuesType, "__hash__"), attr(typeValue(&PyBaseObject_Type), "__hash__")))
		}},
		{`[bool(dict.__flags__ & f) for f in (1 << 6, 1 << 10, 1 << 14, 1 << 22, 1 << 29)]`, func() Value {
			flags := attr(dict, "__flags__")
			if flags.IsNULL() {
				return NULL
			}
			n, _ := longValue(flags)
			var bits []Value
			for _, f := range []int64{1 << 6, 1 << 10, 1 << 14, 1 << 22, 1 << 29} {
				bits = append(bits, PyBool_FromLong(n&f != 0))
			}
			return setList(bits...)
		}},
	})
}

// TestDictTypeDicts checks the names in the __dict__ of the types, made
// from their method tables, getsets and slots (add_operators).
func TestDictTypeDicts(t *testing.T) {
	ts := newTestThreadState(t)
	dict := typeValue(&PyDict_Type)
	e := dictNew(ts)
	keysType := dictTypeOf(dictCall(ts, e, "keys"))
	itemsType := dictTypeOf(dictCall(ts, e, "items"))
	valuesType := dictTypeOf(dictCall(ts, e, "values"))
	sortedDict := func(t Value) Value { return dictSorted(ts, setGetAttr(ts, t, "__dict__")) }
	dictDiff(t, ts, "", []setCase{
		{`sorted(dict.__dict__)`, func() Value { return sortedDict(dict) }},
		{`sorted(type({}.keys()).__dict__)`, func() Value { return sortedDict(keysType) }},
		{`sorted(type({}.items()).__dict__)`, func() Value { return sortedDict(itemsType) }},
		{`sorted(type({}.values()).__dict__)`, func() Value { return sortedDict(valuesType) }},
		{`sorted(type(iter({})).__dict__)`, func() Value { return sortedDict(dictTypeOf(dictIter(ts, e))) }},
		{`sorted(type(reversed({})).__dict__)`, func() Value { return sortedDict(dictTypeOf(dictCall(ts, e, "__reversed__"))) }},
	})
}

// TestDictCAPI checks the dict API of Include/dictobject.h,
// Include/cpython/dictobject.h and Include/internal/pycore_dict.h that
// Python code cannot reach.
func TestDictCAPI(t *testing.T) {
	ts := newTestThreadState(t)
	str := PyUnicode_FromString
	i := MakeInt
	check := func(what string, ok bool) {
		t.Helper()
		if !ok {
			t.Errorf("%s", what)
		}
	}
	noErr := func(what string) {
		t.Helper()
		if PyErr_Occurred(ts) != nil {
			t.Errorf("%s: unexpected exception %s", what, formatExceptionForPanic(ts))
		}
	}
	raised := func(what string, exc *TypeObject, msg string) {
		t.Helper()
		e := PyErr_GetRaisedException(ts)
		if e.IsNULL() {
			t.Errorf("%s: no exception", what)
			return
		}
		got := Py_TYPE(e).TpName + ": " + asStr(mustOK(t, ts, PyObject_Str(ts, e))).goString()
		want := exc.TpName + ": " + msg
		if got != want {
			t.Errorf("%s: got %s, want %s", what, got, want)
		}
	}
	repr := func(v Value) string { return reprOf(t, ts, v) }

	d := dictKV(t, ts, str("a"), i(1), str("b"), i(2))
	var v Value

	// PyDict_GetItemRef, PyDict_GetItemWithError, PyDict_GetItem.
	check("GetItemRef present", PyDict_GetItemRef(ts, d, str("a"), &v) == 1 && Is(v, i(1)))
	check("GetItemRef missing", PyDict_GetItemRef(ts, d, str("z"), &v) == 0 && v.IsNULL())
	noErr("GetItemRef missing")
	check("GetItemRef unhashable", PyDict_GetItemRef(ts, d, setList(), &v) == -1 && v.IsNULL())
	raised("GetItemRef unhashable", PyExc_TypeError, "cannot use 'list' as a dict key (unhashable type: 'list')")
	check("GetItemRef non-dict", PyDict_GetItemRef(ts, i(1), str("a"), &v) == -1)
	raised("GetItemRef non-dict", PyExc_SystemError, "bad argument to internal function")
	check("GetItemWithError missing", PyDict_GetItemWithError(ts, d, str("z")).IsNULL())
	noErr("GetItemWithError missing")
	PyErr_SetString(ts, PyExc_ValueError, "pending")
	check("GetItem keeps the exception", Is(PyDict_GetItem(ts, d, str("b")), i(2)))
	raised("GetItem keeps the exception", PyExc_ValueError, "pending")
	check("GetItem non-dict", PyDict_GetItem(ts, i(1), str("a")).IsNULL())
	noErr("GetItem non-dict")
	check("GetItemString", Is(PyDict_GetItemString(ts, d, "a"), i(1)))
	check("GetItemStringRef", PyDict_GetItemStringRef(ts, d, "b", &v) == 1 && Is(v, i(2)))
	check("_PyDict_GetItemStringWithError", Is(_PyDict_GetItemStringWithError(ts, d, "a"), i(1)))
	check("_PyDict_GetItemWithError", Is(_PyDict_GetItemWithError(ts, d, str("b")), i(2)))

	// PyDict_SetDefaultRef, PyDict_SetDefault.
	check("SetDefaultRef inserts", PyDict_SetDefaultRef(ts, d, str("c"), i(3), &v) == 0 && Is(v, i(3)))
	check("SetDefaultRef present", PyDict_SetDefaultRef(ts, d, str("c"), i(4), &v) == 1 && Is(v, i(3)))
	check("SetDefaultRef nil result", PyDict_SetDefaultRef(ts, d, str("c"), i(4), nil) == 1)
	check("SetDefault", Is(PyDict_SetDefault(ts, d, str("a"), i(9)), i(1)))
	check("SetDefaultRef empty", PyDict_SetDefaultRef(ts, PyDict_New(), str("x"), i(1), &v) == 0 && Is(v, i(1)))
	check("SetDefaultRef unhashable", PyDict_SetDefaultRef(ts, d, setList(), i(1), &v) == -1 && v.IsNULL())
	raised("SetDefaultRef unhashable", PyExc_TypeError, "cannot use 'list' as a dict key (unhashable type: 'list')")

	// PyDict_Pop, PyDict_PopString, _PyDict_Pop.
	check("Pop present", PyDict_Pop(ts, d, str("c"), &v) == 1 && Is(v, i(3)))
	check("Pop missing", PyDict_Pop(ts, d, str("c"), &v) == 0 && v.IsNULL())
	noErr("Pop missing")
	check("Pop nil result", PyDict_Pop(ts, d, str("zz"), nil) == 0)
	check("Pop empty unhashable", PyDict_Pop(ts, PyDict_New(), setList(), &v) == 0)
	noErr("Pop empty unhashable")
	check("Pop unhashable", PyDict_Pop(ts, d, setList(), &v) == -1)
	raised("Pop unhashable", PyExc_TypeError, "cannot use 'list' as a dict key (unhashable type: 'list')")
	check("Pop non-dict", PyDict_Pop(ts, i(1), str("a"), &v) == -1)
	raised("Pop non-dict", PyExc_SystemError, "bad argument to internal function")
	check("SetItemString", PyDict_SetItemString(ts, d, "s", i(5)) == 0)
	check("ContainsString", PyDict_ContainsString(ts, d, "s") == 1 && PyDict_ContainsString(ts, d, "t") == 0)
	check("PopString", PyDict_PopString(ts, d, "s", &v) == 1 && Is(v, i(5)))
	check("PopString missing", PyDict_PopString(ts, d, "s", &v) == 0 && v.IsNULL())
	check("_PyDict_Pop default", Is(_PyDict_Pop(ts, d, str("zz"), i(7)), i(7)))
	check("_PyDict_Pop no default", _PyDict_Pop(ts, d, str("zz"), NULL).IsNULL())
	raised("_PyDict_Pop no default", PyExc_KeyError, "'zz'")
	check("DelItemString", PyDict_DelItemString(ts, d, "b") == 0 && PyDict_DelItemString(ts, d, "b") == -1)
	raised("DelItemString missing", PyExc_KeyError, "'b'")
	check("after pops", repr(d) == "{'a': 1}")

	// PyDict_Next, _PyDict_Next.
	n := dictKV(t, ts, str("x"), i(1), i(2), i(3), str("y"), i(4))
	PyDict_DelItem(ts, n, i(2))
	var keys []string
	var key, value Value
	var hash Py_hash_t
	for pos := 0; _PyDict_Next(n, &pos, &key, &value, &hash); {
		keys = append(keys, repr(key)+":"+repr(value))
		check("_PyDict_Next hash", hash == PyObject_Hash(ts, key))
	}
	check("PyDict_Next order "+strings.Join(keys, " "), strings.Join(keys, " ") == "'x':1 'y':4")
	check("PyDict_Next non-dict", !PyDict_Next(i(1), new(int), &key, &value))
	check("PyDict_Next past the end", !PyDict_Next(n, func() *int { p := 10; return &p }(), &key, &value))

	// PyDict_Merge, _PyDict_MergeUniq, PyDict_Update, PyDict_MergeFromSeq2.
	a := dictKV(t, ts, str("x"), i(1))
	check("Merge 0", PyDict_Merge(ts, a, dictKV(t, ts, str("x"), i(2), str("y"), i(3)), 0) == 0 && repr(a) == "{'x': 1, 'y': 3}")
	check("Merge 1", PyDict_Merge(ts, a, dictKV(t, ts, str("x"), i(2)), 1) == 0 && repr(a) == "{'x': 2, 'y': 3}")
	var dupkey Value
	dupkey = NULL
	check("MergeUniq", _PyDict_MergeUniq(ts, a, dictKV(t, ts, str("z"), i(0), str("y"), i(4)), &dupkey) == -2)
	check("MergeUniq dupkey", !dupkey.IsNULL() && repr(dupkey) == "'y'")
	check("MergeUniq no exception", PyErr_Occurred(ts) == nil)
	check("MergeUniq inserted before the duplicate", repr(a) == "{'x': 2, 'y': 3, 'z': 0}")
	proxy := mustOK(t, ts, PyDictProxy_New(ts, dictKV(t, ts, str("x"), i(5))))
	dupkey = NULL
	check("MergeUniq mapping", _PyDict_MergeUniq(ts, a, proxy, &dupkey) == -2)
	check("MergeUniq mapping dupkey", !dupkey.IsNULL() && repr(dupkey) == "'x'")
	check("MergeUniq mapping no exception", PyErr_Occurred(ts) == nil)
	check("Merge 0 mapping", PyDict_Merge(ts, a, proxy, 0) == 0 && repr(a) == "{'x': 2, 'y': 3, 'z': 0}")
	check("Update mapping", PyDict_Update(ts, a, proxy) == 0 && repr(a) == "{'x': 5, 'y': 3, 'z': 0}")
	check("Merge non-dict", PyDict_Merge(ts, i(1), a, 1) == -1)
	raised("Merge non-dict", PyExc_SystemError, "bad argument to internal function")
	check("MergeFromSeq2 0", PyDict_MergeFromSeq2(ts, a, dictPairs(str("x"), i(0), str("w"), i(9)), 0) == 0 &&
		repr(a) == "{'x': 5, 'y': 3, 'z': 0, 'w': 9}")

	// PyDict_Keys, PyDict_Values, PyDict_Items, PyDict_Copy, PyDict_Size.
	check("Keys", repr(PyDict_Keys(a)) == "['x', 'y', 'z', 'w']")
	check("Values", repr(PyDict_Values(a)) == "[5, 3, 0, 9]")
	check("Items", repr(PyDict_Items(a)) == "[('x', 5), ('y', 3), ('z', 0), ('w', 9)]")
	check("Copy", repr(mustOK(t, ts, PyDict_Copy(ts, a))) == repr(a))
	check("Copy non-dict", PyDict_Copy(ts, i(1)).IsNULL())
	raised("Copy non-dict", PyExc_SystemError, "bad argument to internal function")
	check("Size", PyDict_Size(ts, a) == 4 && PyDict_GET_SIZE(asDict(a)) == 4)
	check("Size non-dict", PyDict_Size(ts, i(1)) == -1)
	raised("Size non-dict", PyExc_SystemError, "bad argument to internal function")

	// PyDict_Contains, the _KnownHash functions, PyDict_DelItem.
	h := PyObject_Hash(ts, str("y"))
	check("Contains", PyDict_Contains(ts, a, str("y")) == 1 && PyDict_Contains(ts, a, str("q")) == 0)
	check("Contains unhashable", PyDict_Contains(ts, a, setList()) == -1)
	raised("Contains unhashable", PyExc_TypeError, "cannot use 'list' as a dict key (unhashable type: 'list')")
	check("_PyDict_Contains_KnownHash", _PyDict_Contains_KnownHash(ts, a, str("y"), h) == 1)
	check("_PyDict_GetItem_KnownHash", Is(_PyDict_GetItem_KnownHash(ts, a, str("y"), h), i(3)))
	check("_PyDict_SetItem_KnownHash", _PyDict_SetItem_KnownHash(ts, a, str("y"), i(33), h) == 0 &&
		Is(PyDict_GetItemWithError(ts, a, str("y")), i(33)))
	check("_PyDict_DelItem_KnownHash", _PyDict_DelItem_KnownHash(ts, a, str("y"), h) == 0 &&
		_PyDict_DelItem_KnownHash(ts, a, str("y"), h) == -1)
	raised("_PyDict_DelItem_KnownHash missing", PyExc_KeyError, "'y'")
	check("DelItem unhashable", PyDict_DelItem(ts, a, setList()) == -1)
	raised("DelItem unhashable", PyExc_TypeError, "cannot use 'list' as a dict key (unhashable type: 'list')")
	check("SetItem non-dict", PyDict_SetItem(ts, i(1), str("a"), i(1)) == -1)
	raised("SetItem non-dict", PyExc_SystemError, "bad argument to internal function")
	check("_PyDict_LookupIndex", _PyDict_LookupIndex(ts, asDict(a), str("z")) == 2 &&
		_PyDict_LookupIndex(ts, asDict(a), str("q")) == DKIX_EMPTY)
	check("dictGetStr", Is(dictGetStr(ts, asDict(a), asStr(str("w"))), i(9)) && dictGetStr(ts, asDict(a), asStr(str("q"))).IsNULL())

	// _PyDict_DelItemIf, _PyDict_SetItem_LockHeld.
	isOne := func(ts *ThreadState, value Value, arg any) int {
		if Is(value, arg.(Value)) {
			return 1
		}
		return 0
	}
	f := dictKV(t, ts, str("p"), i(1), str("q"), i(2))
	check("DelItemIf deletes", _PyDict_DelItemIf(ts, f, str("p"), isOne, i(1)) == 1)
	check("DelItemIf keeps", _PyDict_DelItemIf(ts, f, str("q"), isOne, i(1)) == 0)
	check("DelItemIf missing", _PyDict_DelItemIf(ts, f, str("p"), isOne, i(1)) == 0)
	check("DelItemIf", repr(f) == "{'q': 2}")
	check("_PyDict_SetItem_LockHeld set", _PyDict_SetItem_LockHeld(ts, asDict(f), str("r"), i(3)) == 0)
	check("_PyDict_SetItem_LockHeld delete", _PyDict_SetItem_LockHeld(ts, asDict(f), str("q"), NULL) == 0)
	check("_PyDict_SetItem_LockHeld", repr(f) == "{'r': 3}")

	// _PyDict_LoadGlobal.
	globals := asDict(dictKV(t, ts, str("x"), i(1)))
	builtins := asDict(dictKV(t, ts, str("x"), i(10), str("y"), i(2)))
	loadGlobal1, _ := _PyDict_LoadGlobal(ts, globals, builtins, str("x"))
	check("LoadGlobal globals", Is(loadGlobal1, i(1)))
	loadGlobal2, _ := _PyDict_LoadGlobal(ts, globals, builtins, str("y"))
	check("LoadGlobal builtins", Is(loadGlobal2, i(2)))
	loadGlobal3, _ := _PyDict_LoadGlobal(ts, globals, builtins, str("z"))
	check("LoadGlobal missing", loadGlobal3.IsNULL())
	noErr("LoadGlobal missing")

	// _PyDict_FromItems, _PyDict_NewPresized, the sizes.
	stack := []Value{str("k1"), i(1), str("k2"), i(2), str("k3"), i(3)}
	check("FromItems", repr(_PyDict_FromItems(ts, stack, 2, stack[1:], 2, 3)) == "{'k1': 1, 'k2': 2, 'k3': 3}")
	check("FromItems empty", repr(_PyDict_FromItems(ts, nil, 1, nil, 1, 0)) == "{}")
	pre := _PyDict_NewPresized(100)
	check("NewPresized", PyDict_GET_SIZE(asDict(pre)) == 0 && DK_LOG_SIZE(asDict(pre).maKeys) == 8 &&
		!DK_IS_UNICODE(asDict(pre).maKeys))
	check("NewPresized small", asDict(_PyDict_NewPresized(5)).maKeys == Py_EMPTY_KEYS)
	check("NewPresized large", DK_LOG_SIZE(asDict(_PyDict_NewPresized(1<<20)).maKeys) == 17)
	check("SizeOf empty", _PyDict_SizeOf(asDict(PyDict_New())) == 48)
	check("SizeOf presized", _PyDict_SizeOf(asDict(pre)) == 48+32+(1<<9)+170*24)
	check("KeysSize", _PyDict_KeysSize(asDict(dictKV(t, ts, str("a"), i(1))).maKeys) == 32+8+5*16)

	// _PyDict_HasOnlyStringKeys, _PyDictKeys_StringLookup.
	check("HasOnlyStringKeys str", _PyDict_HasOnlyStringKeys(asDict(dictKV(t, ts, str("a"), i(1)))))
	check("HasOnlyStringKeys int", !_PyDict_HasOnlyStringKeys(asDict(dictKV(t, ts, str("a"), i(1), i(1), i(1)))))
	g := dictKV(t, ts, str("a"), i(1), i(1), i(1))
	PyDict_DelItem(ts, g, i(1))
	check("HasOnlyStringKeys general table of strs", !DK_IS_UNICODE(asDict(g).maKeys) && _PyDict_HasOnlyStringKeys(asDict(g)))
	check("StringLookup", _PyDictKeys_StringLookup(asDict(d).maKeys, str("a")) == 0 &&
		_PyDictKeys_StringLookup(asDict(d).maKeys, str("nope")) == DKIX_EMPTY &&
		_PyDictKeys_StringLookup(asDict(d).maKeys, i(1)) == DKIX_ERROR &&
		_PyDictKeys_StringLookup(asDict(g).maKeys, str("a")) == DKIX_ERROR)

	// _PyObject_IsInstanceDictEmpty.
	C := mustOK(t, ts, PyObject_Vectorcall(ts, typeValue(&PyType_Type),
		[]Value{str("C"), PyTuple_Pack(), PyDict_New()}, nil))
	obj := mustOK(t, ts, PyObject_Vectorcall(ts, C, nil, nil))
	check("IsInstanceDictEmpty new", _PyObject_IsInstanceDictEmpty(obj))
	check("setattr", PyObject_SetAttr(ts, obj, str("x"), i(1)) == 0)
	check("IsInstanceDictEmpty set", !_PyObject_IsInstanceDictEmpty(obj))
	check("delattr", PyObject_SetAttr(ts, obj, str("x"), NULL) == 0)
	check("IsInstanceDictEmpty deleted", _PyObject_IsInstanceDictEmpty(obj))
	check("IsInstanceDictEmpty int", _PyObject_IsInstanceDictEmpty(i(1)))

	// PyDict_Clear.
	PyDict_Clear(i(1))
	PyDict_Clear(a)
	check("Clear", PyDict_GET_SIZE(asDict(a)) == 0 && asDict(a).maKeys == Py_EMPTY_KEYS)
	check("Clear empty keys untouched", Py_EMPTY_KEYS.dkNentries == 0 && Py_EMPTY_KEYS.dkUsable == 0 &&
		slices.Equal(Py_EMPTY_KEYS.dkIndices8, []int8{-1, -1, -1, -1, -1, -1, -1, -1}))
}

// TestDictLookupSameHash checks the probes of str keys past entries of the
// key's hash that hold other strs: strs whose cached hashes are set equal
// take one chain of slots, so a lookup passes such entries, deleted ones
// and equal strs that are other objects before it finds its key or an
// empty slot. The keys of a table of str keys, and of a table of mixed
// keys, are probed, and the strs are looked up by the stored objects and
// by equal ones.
func TestDictLookupSameHash(t *testing.T) {
	ts := newTestThreadState(t)
	const hash = 12345
	// str returns a new str s whose cached hash is hash. Each s has two
	// characters: the strs of one character are singletons of the process,
	// which a forced hash would leave wrong for every later test.
	str := func(s string) Value {
		v := PyUnicode_FromString(s)
		asStr(v).hash = hash
		return v
	}
	for _, mixed := range []bool{false, true} {
		d := PyDict_New()
		names := []string{"kp", "kq", "kr", "ks"}
		stored := make([]Value, len(names))
		for i, s := range names {
			stored[i] = str(s)
			if PyDict_SetItem(ts, d, stored[i], MakeInt(int64(i))) < 0 {
				t.Fatalf("SetItem %s: %s", s, formatExceptionForPanic(ts))
			}
		}
		if mixed {
			PyDict_SetItem(ts, d, MakeInt(hash), Py_None)
		}
		if k := asDict(d).maKeys.dkKind; (k == DICT_KEYS_GENERAL) != mixed {
			t.Fatalf("mixed=%v: the table's kind is %d", mixed, k)
		}
		if PyDict_DelItem(ts, d, stored[1]) < 0 {
			t.Fatalf("DelItem: %s", formatExceptionForPanic(ts))
		}
		var v Value
		for i, s := range names {
			want := 1
			if i == 1 {
				want = 0
			}
			equal := str(s)
			if Is(equal, stored[i]) {
				t.Fatalf("PyUnicode_FromString(%q) gave the stored str", s)
			}
			for _, key := range []Value{stored[i], equal} {
				got := PyDict_GetItemRef(ts, d, key, &v)
				if got != want || want == 1 && !Is(v, MakeInt(int64(i))) || want == 0 && !v.IsNULL() {
					t.Errorf("mixed=%v: GetItemRef %q = %d, %s; want %d", mixed, s, got, reprOf(t, ts, v), want)
				}
			}
		}
		if got := PyDict_GetItemRef(ts, d, str("kt"), &v); got != 0 || !v.IsNULL() {
			t.Errorf("mixed=%v: GetItemRef of a missing key = %d, %s", mixed, got, reprOf(t, ts, v))
		}
		if PyErr_Occurred(ts) != nil {
			t.Errorf("mixed=%v: unexpected exception %s", mixed, formatExceptionForPanic(ts))
		}
	}
}
