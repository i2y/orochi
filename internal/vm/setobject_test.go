package vm

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
)

// The differential tests of setobject.go run the same operations in
// CPython 3.15 with PYTHONHASHSEED=0 (runCPython) and in orochi, whose hash
// secret TestMain fixes the same way, and compare what they print. Sets
// iterate in CPython's order only when the hash table is CPython's, so the
// reprs check the probing, resizing, dummies and pop's finger.

// setCase is one line of a differential test: py is a Python expression,
// whose outcome r() prints in CPython (its repr, or the type and message of
// the exception it raises), and fn computes the same in orochi.
type setCase struct {
	py string
	fn func() Value
}

// setPrelude defines r(), which prints the outcome of a case, and do(),
// which runs statements as an expression whose value is None.
const setPrelude = `import operator
def r(f):
    try:
        print(repr(f()))
    except Exception as e:
        print(f"{type(e).__name__}: {e}")
def do(src):
    exec(src, globals())
`

// setDiff runs the statements src and then the cases in CPython, and
// compares each line it prints with the outcome of the case in orochi.
func setDiff(t *testing.T, ts *ThreadState, src string, cases []setCase) {
	t.Helper()
	setDiffRun(t, ts, src, cases, runCPython)
}

// setDiffRun is setDiff with the CPython output of run.
func setDiffRun(t *testing.T, ts *ThreadState, src string, cases []setCase, run func(testing.TB, string) string) {
	t.Helper()
	var b strings.Builder
	b.WriteString(setPrelude)
	b.WriteString(src)
	for _, c := range cases {
		fmt.Fprintf(&b, "r(lambda: %s)\n", c.py)
	}
	out := run(t, b.String())
	want := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(want) != len(cases) {
		t.Fatalf("CPython printed %d lines for %d cases:\n%s", len(want), len(cases), out)
	}
	for i, c := range cases {
		if got := setOutcome(t, ts, c.fn()); got != want[i] {
			t.Errorf("%s\n got: %s\nwant: %s", c.py, got, want[i])
		}
	}
}

// setOutcome is what r() prints for the result v: its repr, or the type and
// message of the exception raised when v is NULL.
func setOutcome(t *testing.T, ts *ThreadState, v Value) string {
	t.Helper()
	if v.IsNULL() {
		exc := PyErr_GetRaisedException(ts)
		if exc.IsNULL() {
			t.Fatal("NULL without an exception")
		}
		msg := PyObject_Str(ts, exc)
		if msg.IsNULL() {
			t.Fatalf("str() of the exception: %s", formatExceptionForPanic(ts))
		}
		return Py_TYPE(exc).TpName + ": " + asStr(msg).goString()
	}
	if PyErr_Occurred(ts) != nil {
		t.Fatalf("a result with an exception set: %s", formatExceptionForPanic(ts))
	}
	return reprOf(t, ts, v)
}

// setInts returns the ints xs.
func setInts(xs ...int64) []Value {
	vs := make([]Value, len(xs))
	for i, x := range xs {
		vs[i] = MakeInt(x)
	}
	return vs
}

// setStrs returns the strs xs.
func setStrs(xs ...string) []Value {
	vs := make([]Value, len(xs))
	for i, x := range xs {
		vs[i] = PyUnicode_FromString(x)
	}
	return vs
}

// setRange returns the ints of range(start, stop, step).
func setRange(start, stop, step int64) []Value {
	var vs []Value
	for i := start; i < stop; i += step {
		vs = append(vs, MakeInt(i))
	}
	return vs
}

// setReversed returns the items in reverse order.
func setReversed(items []Value) []Value {
	r := slices.Clone(items)
	slices.Reverse(r)
	return r
}

// setList returns a new list of items.
func setList(items ...Value) Value {
	return listFromSlice(append([]Value(nil), items...)).value()
}

// setDictFromKeys is dict.fromkeys(keys).
func setDictFromKeys(t *testing.T, ts *ThreadState, keys []Value) Value {
	t.Helper()
	d := PyDict_New()
	for _, k := range keys {
		if PyDict_SetItem(ts, d, k, Py_None) < 0 {
			t.Fatalf("dict.fromkeys: %s", formatExceptionForPanic(ts))
		}
	}
	return d
}

// setCall is obj.name(*args).
func setCall(ts *ThreadState, obj Value, name string, args ...Value) Value {
	if obj.IsNULL() {
		return NULL
	}
	return PyObject_CallMethodObjArgs(ts, obj, internedValue(ts, name), args...)
}

// setNew is t(*args).
func setNew(ts *ThreadState, t *TypeObject, args ...Value) Value {
	return PyObject_Vectorcall(ts, typeValue(t), args, nil)
}

// setNewKw is t(*args, **{name: value}).
func setNewKw(ts *ThreadState, callable Value, name string, value Value, args ...Value) Value {
	kwargs := PyDict_New()
	if PyDict_SetItem(ts, kwargs, PyUnicode_FromString(name), value) < 0 {
		return NULL
	}
	return PyObject_VectorcallDict(ts, callable, args, asDict(kwargs))
}

// setGetAttr is v.name1.name2...
func setGetAttr(ts *ThreadState, v Value, names ...string) Value {
	for _, name := range names {
		if v.IsNULL() {
			return NULL
		}
		v = PyObject_GetAttr(ts, v, internedValue(ts, name))
	}
	return v
}

// setBool turns the result of a predicate (1, 0, or -1 with an exception
// set) into True, False or NULL.
func setBool(r int) Value {
	if r < 0 {
		return NULL
	}
	return PyBool_FromLong(r != 0)
}

// setIn is "key in container".
func setIn(ts *ThreadState, key, container Value) Value {
	if key.IsNULL() || container.IsNULL() {
		return NULL
	}
	return setBool(PySequence_Contains(ts, container, key))
}

// setHashOf is hash(v).
func setHashOf(ts *ThreadState, v Value) Value {
	if v.IsNULL() {
		return NULL
	}
	h := PyObject_Hash(ts, v)
	if h == -1 {
		return NULL
	}
	return MakeInt(int64(h))
}

// setLen is len(v).
func setLen(ts *ThreadState, v Value) Value {
	if v.IsNULL() {
		return NULL
	}
	n := PyObject_Size(ts, v)
	if n < 0 {
		return NULL
	}
	return MakeInt(int64(n))
}

// setIs is "a is b" for a result a that may be NULL.
func setIs(a, b Value) Value {
	if a.IsNULL() {
		return NULL
	}
	return PyBool_FromLong(Is(a, b))
}

// setTypeName is type(v).__name__.
func setTypeName(ts *ThreadState, v Value) Value {
	if v.IsNULL() {
		return NULL
	}
	return setGetAttr(ts, typeValue(Py_TYPE(v)), "__name__")
}

// setCompare is "a op b".
func setCompare(ts *ThreadState, a, b Value, op int) Value {
	if a.IsNULL() || b.IsNULL() {
		return NULL
	}
	return PyObject_RichCompare(ts, a, b, op)
}

// setPops is [s.pop() for _ in range(n)].
func setPops(ts *ThreadState, s Value, n int) Value {
	var items []Value
	for range n {
		v := setCall(ts, s, "pop")
		if v.IsNULL() {
			return NULL
		}
		items = append(items, v)
	}
	return setList(items...)
}

// setEach calls f for each item and returns None, or NULL as soon as f
// does.
func setEach(items []Value, f func(Value) Value) Value {
	for _, item := range items {
		if f(item).IsNULL() {
			return NULL
		}
	}
	return Py_None
}

func TestSetIterationOrder(t *testing.T) {
	ts := newTestThreadState(t)
	ints := setInts(5, 3, 17, -1, 0, 42, 1000, 8, 16, 24, 1<<40, -1<<40, 7, 15, 31, -2, 1<<61-1, 1<<61)
	strs := setStrs("apple", "banana", "cherry", "date", "elderberry", "fig", "grape",
		"x", "y", "z", "", "é", "中文", "\U0001F600")
	mixed := []Value{MakeInt(1), PyUnicode_FromString("a"), MakeFloat(2.5), Py_None,
		PyTuple_Pack(MakeInt(1), MakeInt(2)), Py_True, MakeFloat(1), PyUnicode_FromString("b"),
		MakeInt(-3), mustOK(t, ts, PyFrozenSet_New(ts, setList(setInts(1, 2)...))), MakeInt(0),
		Py_False, PyTuple_Pack(), PyBytes_FromString("xy"), MakeFloat(math.Copysign(0, -1)),
		MakeFloat(0.5)}
	add := func(s Value) func(Value) Value {
		return func(v Value) Value { return setCall(ts, s, "add", v) }
	}
	discard := func(s Value) func(Value) Value {
		return func(v Value) Value { return setCall(ts, s, "discard", v) }
	}
	var s, ks, u, v, w, p, q, big Value
	var bigItems []Value
	for i := int64(0); i < 3000; i++ {
		if i%2 != 0 {
			bigItems = append(bigItems, MakeInt(i))
		} else {
			bigItems = append(bigItems, PyUnicode_FromString(fmt.Sprintf("s%d", i)))
		}
	}
	var everyFifth []Value
	for i := 0; i < 3000; i += 5 {
		everyFifth = append(everyFifth, bigItems[i])
	}
	src := `ints = [5, 3, 17, -1, 0, 42, 1000, 8, 16, 24, 2**40, -2**40, 7, 15, 31, -2, 2**61 - 1, 2**61]
strs = ["apple", "banana", "cherry", "date", "elderberry", "fig", "grape",
        "x", "y", "z", "", "\xe9", "中文", "\U0001F600"]
mixed = [1, "a", 2.5, None, (1, 2), True, 1.0, "b", -3, frozenset([1, 2]), 0,
         False, (), b"xy", -0.0, 0.5]
`
	setDiff(t, ts, src, []setCase{
		{`set(ints)`, func() Value { return setNew(ts, &PySet_Type, setList(ints...)) }},
		{`set(reversed(ints))`, func() Value {
			return setNew(ts, &PySet_Type, setList(setReversed(ints)...))
		}},
		{`set(strs)`, func() Value { return setNew(ts, &PySet_Type, setList(strs...)) }},
		{`set(reversed(strs))`, func() Value {
			return setNew(ts, &PySet_Type, setList(setReversed(strs)...))
		}},
		{`set(mixed)`, func() Value { return setNew(ts, &PySet_Type, setList(mixed...)) }},
		{`frozenset(mixed)`, func() Value { return setNew(ts, &PyFrozenSet_Type, setList(mixed...)) }},
		{`set(dict.fromkeys(strs))`, func() Value {
			return setNew(ts, &PySet_Type, setDictFromKeys(t, ts, strs))
		}},
		{`frozenset(dict.fromkeys(ints))`, func() Value {
			return setNew(ts, &PyFrozenSet_Type, setDictFromKeys(t, ts, ints))
		}},
		{`set(frozenset(strs))`, func() Value {
			return setNew(ts, &PySet_Type, setNew(ts, &PyFrozenSet_Type, setList(strs...)))
		}},
		{`do("s = set()\nfor i in range(200): s.add(i * 7919 % 1000)")`, func() Value {
			s = setNew(ts, &PySet_Type)
			var items []Value
			for i := int64(0); i < 200; i++ {
				items = append(items, MakeInt(i*7919%1000))
			}
			return setEach(items, add(s))
		}},
		{`s`, func() Value { return s }},
		{`do("ks = set()\nfor i in range(100): ks.add('k%d' % i)")`, func() Value {
			ks = setNew(ts, &PySet_Type)
			var items []Value
			for i := range 100 {
				items = append(items, PyUnicode_FromString(fmt.Sprintf("k%d", i)))
			}
			return setEach(items, add(ks))
		}},
		{`ks`, func() Value { return ks }},
		{`do("u = set(range(50))\nfor i in range(0, 50, 3): u.discard(i)")`, func() Value {
			u = setNew(ts, &PySet_Type, setList(setRange(0, 50, 1)...))
			return setEach(setRange(0, 50, 3), discard(u))
		}},
		{`u`, func() Value { return u }},
		{`(len(u), u.__sizeof__())`, func() Value {
			return PyTuple_Pack(setLen(ts, u), setCall(ts, u, "__sizeof__"))
		}},
		{`set(u)`, func() Value { return setNew(ts, &PySet_Type, u) }},
		{`frozenset(u)`, func() Value { return setNew(ts, &PyFrozenSet_Type, u) }},
		{`do("for i in range(100, 130): u.add(i)")`, func() Value {
			return setEach(setRange(100, 130, 1), add(u))
		}},
		{`u`, func() Value { return u }},
		{`do("for i in range(0, 50, 3): u.add(i)")`, func() Value {
			return setEach(setRange(0, 50, 3), add(u))
		}},
		{`u`, func() Value { return u }},
		{`do("v = set(strs)\nfor x in strs: v.discard(x)\nfor x in reversed(strs): v.add(x)")`, func() Value {
			v = setNew(ts, &PySet_Type, setList(strs...))
			if setEach(strs, discard(v)).IsNULL() {
				return NULL
			}
			return setEach(setReversed(strs), add(v))
		}},
		{`v`, func() Value { return v }},
		{`do("w = set()\nfor i in range(8): w.add(i * 8)\nfor i in range(8):\n    w.discard(i * 8)\n    w.add(i * 8 + 1)")`, func() Value {
			w = setNew(ts, &PySet_Type)
			if setEach(setRange(0, 64, 8), add(w)).IsNULL() {
				return NULL
			}
			for i := int64(0); i < 8; i++ {
				if setCall(ts, w, "discard", MakeInt(i*8)).IsNULL() ||
					setCall(ts, w, "add", MakeInt(i*8+1)).IsNULL() {
					return NULL
				}
			}
			return Py_None
		}},
		{`w`, func() Value { return w }},
		{`do("p = set(range(30))")`, func() Value {
			p = setNew(ts, &PySet_Type, setList(setRange(0, 30, 1)...))
			return Py_None
		}},
		{`[p.pop() for _ in range(10)]`, func() Value { return setPops(ts, p, 10) }},
		{`p`, func() Value { return p }},
		{`p.update(range(5))`, func() Value { return setCall(ts, p, "update", setList(setRange(0, 5, 1)...)) }},
		{`[p.pop() for _ in range(3)]`, func() Value { return setPops(ts, p, 3) }},
		{`p`, func() Value { return p }},
		{`do("q = set(['a', 'b', 'c'])")`, func() Value {
			q = setNew(ts, &PySet_Type, setList(setStrs("a", "b", "c")...))
			return Py_None
		}},
		{`[q.pop() for _ in range(3)]`, func() Value { return setPops(ts, q, 3) }},
		{`q.pop()`, func() Value { return setCall(ts, q, "pop") }},
		{`do("big = set()\nfor i in range(3000): big.add(i if i % 2 else 's%d' % i)\nfor i in range(0, 3000, 5): big.discard(i if i % 2 else 's%d' % i)")`, func() Value {
			big = setNew(ts, &PySet_Type)
			if setEach(bigItems, add(big)).IsNULL() {
				return NULL
			}
			return setEach(everyFifth, discard(big))
		}},
		{`list(big)[:60]`, func() Value {
			l := PySequence_List(ts, big)
			if l.IsNULL() {
				return NULL
			}
			return setList(cast[ListObject](l.O).ObItem[:60]...)
		}},
		{`list(big)[-20:]`, func() Value {
			l := PySequence_List(ts, big)
			if l.IsNULL() {
				return NULL
			}
			items := cast[ListObject](l.O).ObItem
			return setList(items[len(items)-20:]...)
		}},
		{`(len(big), big.__sizeof__())`, func() Value {
			return PyTuple_Pack(setLen(ts, big), setCall(ts, big, "__sizeof__"))
		}},
		{`hash(frozenset(big))`, func() Value { return setHashOf(ts, setNew(ts, &PyFrozenSet_Type, big)) }},
		{`[big.pop() for _ in range(5)]`, func() Value { return setPops(ts, big, 5) }},
	})
}

func TestSetOperations(t *testing.T) {
	ts := newTestThreadState(t)
	var a, b, c, d, e, f, g, x Value
	src := `a = set(range(10))
b = frozenset(range(5, 15))
c = [3, 4, 100]
d = dict.fromkeys([1, 2, 300])
`
	a = mustOK(t, ts, setNew(ts, &PySet_Type, setList(setRange(0, 10, 1)...)))
	b = mustOK(t, ts, setNew(ts, &PyFrozenSet_Type, setList(setRange(5, 15, 1)...)))
	c = setList(setInts(3, 4, 100)...)
	d = setDictFromKeys(t, ts, setInts(1, 2, 300))
	set1 := func(xs ...int64) Value { return setNew(ts, &PySet_Type, setList(setInts(xs...)...)) }
	frozen1 := func(xs ...int64) Value { return setNew(ts, &PyFrozenSet_Type, setList(setInts(xs...)...)) }
	rangeList := func(start, stop int64) Value { return setList(setRange(start, stop, 1)...) }
	setDiff(t, ts, src, []setCase{
		{`a | b`, func() Value { return PyNumber_Or(ts, a, b) }},
		{`b | a`, func() Value { return PyNumber_Or(ts, b, a) }},
		{`a & b`, func() Value { return PyNumber_And(ts, a, b) }},
		{`b & a`, func() Value { return PyNumber_And(ts, b, a) }},
		{`a - b`, func() Value { return PyNumber_Subtract(ts, a, b) }},
		{`b - a`, func() Value { return PyNumber_Subtract(ts, b, a) }},
		{`a ^ b`, func() Value { return PyNumber_Xor(ts, a, b) }},
		{`b ^ a`, func() Value { return PyNumber_Xor(ts, b, a) }},
		{`a | a`, func() Value { return PyNumber_Or(ts, a, a) }},
		{`a & a`, func() Value { return PyNumber_And(ts, a, a) }},
		{`a - a`, func() Value { return PyNumber_Subtract(ts, a, a) }},
		{`a ^ a`, func() Value { return PyNumber_Xor(ts, a, a) }},
		{`a.union(b, c, "xy")`, func() Value { return setCall(ts, a, "union", b, c, PyUnicode_FromString("xy")) }},
		{`a.union()`, func() Value { return setCall(ts, a, "union") }},
		{`a.union(a)`, func() Value { return setCall(ts, a, "union", a) }},
		{`b.union(d)`, func() Value { return setCall(ts, b, "union", d) }},
		{`a.intersection(b, c)`, func() Value { return setCall(ts, a, "intersection", b, c) }},
		{`a.intersection()`, func() Value { return setCall(ts, a, "intersection") }},
		{`a.intersection(c)`, func() Value { return setCall(ts, a, "intersection", c) }},
		{`a.intersection(range(100, -1, -1))`, func() Value {
			return setCall(ts, a, "intersection", setList(setReversed(setRange(0, 101, 1))...))
		}},
		{`b.intersection(d)`, func() Value { return setCall(ts, b, "intersection", d) }},
		{`a.difference(b, c)`, func() Value { return setCall(ts, a, "difference", b, c) }},
		{`a.difference(d)`, func() Value { return setCall(ts, a, "difference", d) }},
		{`set(range(100)).difference(d)`, func() Value {
			return setCall(ts, setNew(ts, &PySet_Type, rangeList(0, 100)), "difference", d)
		}},
		{`set(range(100)).difference(b)`, func() Value {
			return setCall(ts, setNew(ts, &PySet_Type, rangeList(0, 100)), "difference", b)
		}},
		{`a.difference()`, func() Value { return setCall(ts, a, "difference") }},
		{`a.difference(c, d, a)`, func() Value { return setCall(ts, a, "difference", c, d, a) }},
		{`a.symmetric_difference(b)`, func() Value { return setCall(ts, a, "symmetric_difference", b) }},
		{`a.symmetric_difference(c)`, func() Value { return setCall(ts, a, "symmetric_difference", c) }},
		{`a.symmetric_difference(d)`, func() Value { return setCall(ts, a, "symmetric_difference", d) }},
		{`b.symmetric_difference(c)`, func() Value { return setCall(ts, b, "symmetric_difference", c) }},
		{`a.isdisjoint(b)`, func() Value { return setCall(ts, a, "isdisjoint", b) }},
		{`a.isdisjoint([100, 200])`, func() Value { return setCall(ts, a, "isdisjoint", setList(setInts(100, 200)...)) }},
		{`a.isdisjoint(set([100]))`, func() Value { return setCall(ts, a, "isdisjoint", set1(100)) }},
		{`a.isdisjoint(a)`, func() Value { return setCall(ts, a, "isdisjoint", a) }},
		{`set().isdisjoint(set())`, func() Value {
			empty := setNew(ts, &PySet_Type)
			return setCall(ts, empty, "isdisjoint", empty)
		}},
		{`a.isdisjoint(d)`, func() Value { return setCall(ts, a, "isdisjoint", d) }},
		{`a.issubset(range(20))`, func() Value { return setCall(ts, a, "issubset", rangeList(0, 20)) }},
		{`a.issubset(range(5))`, func() Value { return setCall(ts, a, "issubset", rangeList(0, 5)) }},
		{`a.issubset(b)`, func() Value { return setCall(ts, a, "issubset", b) }},
		{`a.issuperset([1, 2])`, func() Value { return setCall(ts, a, "issuperset", setList(setInts(1, 2)...)) }},
		{`a.issuperset([1, 20])`, func() Value { return setCall(ts, a, "issuperset", setList(setInts(1, 20)...)) }},
		{`a.issuperset(b)`, func() Value { return setCall(ts, a, "issuperset", b) }},
		{`a.issuperset(frozenset([1, 2]))`, func() Value { return setCall(ts, a, "issuperset", frozen1(1, 2)) }},
		{`a == set(range(10))`, func() Value { return setCompare(ts, a, setNew(ts, &PySet_Type, rangeList(0, 10)), Py_EQ) }},
		{`a == frozenset(range(10))`, func() Value {
			return setCompare(ts, a, setNew(ts, &PyFrozenSet_Type, rangeList(0, 10)), Py_EQ)
		}},
		{`a == b`, func() Value { return setCompare(ts, a, b, Py_EQ) }},
		{`a != b`, func() Value { return setCompare(ts, a, b, Py_NE) }},
		{`a != set(range(10))`, func() Value { return setCompare(ts, a, setNew(ts, &PySet_Type, rangeList(0, 10)), Py_NE) }},
		{`a <= set(range(20))`, func() Value { return setCompare(ts, a, setNew(ts, &PySet_Type, rangeList(0, 20)), Py_LE) }},
		{`a < a`, func() Value { return setCompare(ts, a, a, Py_LT) }},
		{`a <= a`, func() Value { return setCompare(ts, a, a, Py_LE) }},
		{`a > set([1])`, func() Value { return setCompare(ts, a, set1(1), Py_GT) }},
		{`a >= frozenset([1, 2])`, func() Value { return setCompare(ts, a, frozen1(1, 2), Py_GE) }},
		{`a > a`, func() Value { return setCompare(ts, a, a, Py_GT) }},
		{`a < b`, func() Value { return setCompare(ts, a, b, Py_LT) }},
		{`frozenset([1, 2]) == frozenset([1, 3])`, func() Value { return setCompare(ts, frozen1(1, 2), frozen1(1, 3), Py_EQ) }},
		{`a == [1]`, func() Value { return setCompare(ts, a, setList(setInts(1)...), Py_EQ) }},
		{`a != [1]`, func() Value { return setCompare(ts, a, setList(setInts(1)...), Py_NE) }},
		{`3 in a`, func() Value { return setIn(ts, MakeInt(3), a) }},
		{`30 in a`, func() Value { return setIn(ts, MakeInt(30), a) }},
		{`3.0 in b`, func() Value { return setIn(ts, MakeFloat(3), b) }},
		{`frozenset([1]) in set([frozenset([1])])`, func() Value {
			return setIn(ts, frozen1(1), setNew(ts, &PySet_Type, setList(frozen1(1))))
		}},
		{`set([1]) in set([frozenset([1])])`, func() Value {
			return setIn(ts, set1(1), setNew(ts, &PySet_Type, setList(frozen1(1))))
		}},
		{`set([1]) in frozenset([frozenset([1])])`, func() Value {
			return setIn(ts, set1(1), setNew(ts, &PyFrozenSet_Type, setList(frozen1(1))))
		}},
		{`set([2]) in set([frozenset([1])])`, func() Value {
			return setIn(ts, set1(2), setNew(ts, &PySet_Type, setList(frozen1(1))))
		}},
		{`a.__contains__(3)`, func() Value { return setCall(ts, a, "__contains__", MakeInt(3)) }},
		{`a.__contains__(set([1]))`, func() Value { return setCall(ts, a, "__contains__", set1(1)) }},
		{`b.__contains__(5)`, func() Value { return setCall(ts, b, "__contains__", MakeInt(5)) }},
		{`do("x = set([frozenset([1, 2]), frozenset([3])])")`, func() Value {
			x = setNew(ts, &PySet_Type, setList(frozen1(1, 2), frozen1(3)))
			return Py_None
		}},
		{`x.remove(set([1, 2]))`, func() Value { return setCall(ts, x, "remove", set1(1, 2)) }},
		{`x.discard(set([3]))`, func() Value { return setCall(ts, x, "discard", set1(3)) }},
		{`x.discard(set([4]))`, func() Value { return setCall(ts, x, "discard", set1(4)) }},
		{`x`, func() Value { return x }},
		{`x.remove(set([4]))`, func() Value { return setCall(ts, x, "remove", set1(4)) }},
		{`do("e = set(range(10))")`, func() Value {
			e = setNew(ts, &PySet_Type, rangeList(0, 10))
			return Py_None
		}},
		{`operator.ior(e, b) is e`, func() Value { return setIs(PyNumber_InPlaceOr(ts, e, b), e) }},
		{`e`, func() Value { return e }},
		{`operator.isub(e, set([3, 4, 100])) is e`, func() Value {
			return setIs(PyNumber_InPlaceSubtract(ts, e, set1(3, 4, 100)), e)
		}},
		{`e`, func() Value { return e }},
		{`operator.iand(e, set(range(5, 50))) is e`, func() Value {
			return setIs(PyNumber_InPlaceAnd(ts, e, setNew(ts, &PySet_Type, rangeList(5, 50))), e)
		}},
		{`e`, func() Value { return e }},
		{`operator.ixor(e, set([0, 1, 2, 99, 5])) is e`, func() Value {
			return setIs(PyNumber_InPlaceXor(ts, e, set1(0, 1, 2, 99, 5)), e)
		}},
		{`e`, func() Value { return e }},
		{`operator.ixor(e, e) is e`, func() Value { return setIs(PyNumber_InPlaceXor(ts, e, e), e) }},
		{`e`, func() Value { return e }},
		{`do("f = frozenset([1, 2]); g = operator.ior(f, set([3]))")`, func() Value {
			f = frozen1(1, 2)
			g = PyNumber_InPlaceOr(ts, f, set1(3))
			if g.IsNULL() {
				return NULL
			}
			return Py_None
		}},
		{`(g, g is f)`, func() Value { return PyTuple_Pack(g, PyBool_FromLong(Is(g, f))) }},
		{`operator.isub(f, set([1])) is f`, func() Value { return setIs(PyNumber_InPlaceSubtract(ts, f, set1(1)), f) }},
		{`f`, func() Value { return f }},
		{`a.copy()`, func() Value { return setCall(ts, a, "copy") }},
		{`a.copy() is a`, func() Value { return setIs(setCall(ts, a, "copy"), a) }},
		{`b.copy() is b`, func() Value { return setIs(setCall(ts, b, "copy"), b) }},
		{`frozenset(b) is b`, func() Value { return setIs(setNew(ts, &PyFrozenSet_Type, b), b) }},
		{`frozenset(a) == a`, func() Value { return setCompare(ts, setNew(ts, &PyFrozenSet_Type, a), a, Py_EQ) }},
		{`do("x = set(range(5))")`, func() Value {
			x = setNew(ts, &PySet_Type, rangeList(0, 5))
			return Py_None
		}},
		{`x.update([10, 11], set([20]), d, "ab")`, func() Value {
			return setCall(ts, x, "update", setList(setInts(10, 11)...), set1(20), d, PyUnicode_FromString("ab"))
		}},
		{`x`, func() Value { return x }},
		{`x.update()`, func() Value { return setCall(ts, x, "update") }},
		{`x.update(x)`, func() Value { return setCall(ts, x, "update", x) }},
		{`x.intersection_update(range(15), set(range(1, 30)))`, func() Value {
			return setCall(ts, x, "intersection_update", rangeList(0, 15), setNew(ts, &PySet_Type, rangeList(1, 30)))
		}},
		{`x`, func() Value { return x }},
		{`x.intersection_update()`, func() Value { return setCall(ts, x, "intersection_update") }},
		{`x`, func() Value { return x }},
		{`x.difference_update([10], set([11]))`, func() Value {
			return setCall(ts, x, "difference_update", setList(MakeInt(10)), set1(11))
		}},
		{`x`, func() Value { return x }},
		{`x.symmetric_difference_update([1, 2, 50])`, func() Value {
			return setCall(ts, x, "symmetric_difference_update", setList(setInts(1, 2, 50)...))
		}},
		{`x`, func() Value { return x }},
		{`x.symmetric_difference_update(d)`, func() Value { return setCall(ts, x, "symmetric_difference_update", d) }},
		{`x`, func() Value { return x }},
		{`x.symmetric_difference_update(b)`, func() Value { return setCall(ts, x, "symmetric_difference_update", b) }},
		{`x`, func() Value { return x }},
		{`x.symmetric_difference_update(x)`, func() Value { return setCall(ts, x, "symmetric_difference_update", x) }},
		{`x`, func() Value { return x }},
		{`do("x = set(range(100)); x.intersection_update([1, 2])")`, func() Value {
			x = setNew(ts, &PySet_Type, rangeList(0, 100))
			return setCall(ts, x, "intersection_update", setList(setInts(1, 2)...))
		}},
		{`(x, x.__sizeof__())`, func() Value { return PyTuple_Pack(x, setCall(ts, x, "__sizeof__")) }},
		{`do("x = set([1]); x.intersection_update(range(100))")`, func() Value {
			x = set1(1)
			return setCall(ts, x, "intersection_update", rangeList(0, 100))
		}},
		{`(x, x.__sizeof__())`, func() Value { return PyTuple_Pack(x, setCall(ts, x, "__sizeof__")) }},
		{`do("x = set(range(100)); x.difference_update(range(0, 100, 2))")`, func() Value {
			x = setNew(ts, &PySet_Type, rangeList(0, 100))
			return setCall(ts, x, "difference_update", setList(setRange(0, 100, 2)...))
		}},
		{`(x, x.__sizeof__())`, func() Value { return PyTuple_Pack(x, setCall(ts, x, "__sizeof__")) }},
		{`do("x = set(range(5)); x.difference_update(set(range(100)))")`, func() Value {
			x = setNew(ts, &PySet_Type, rangeList(0, 5))
			return setCall(ts, x, "difference_update", setNew(ts, &PySet_Type, rangeList(0, 100)))
		}},
		{`(x, x.__sizeof__())`, func() Value { return PyTuple_Pack(x, setCall(ts, x, "__sizeof__")) }},
		{`x.clear()`, func() Value { return setCall(ts, x, "clear") }},
		{`(x, len(x))`, func() Value { return PyTuple_Pack(x, setLen(ts, x)) }},
		{`(len(a), len(b), len(set()))`, func() Value {
			return PyTuple_Pack(setLen(ts, a), setLen(ts, b), setLen(ts, setNew(ts, &PySet_Type)))
		}},
		{`(set().__sizeof__(), set(range(10)).__sizeof__(), frozenset(range(1000)).__sizeof__())`, func() Value {
			return PyTuple_Pack(setCall(ts, setNew(ts, &PySet_Type), "__sizeof__"),
				setCall(ts, setNew(ts, &PySet_Type, rangeList(0, 10)), "__sizeof__"),
				setCall(ts, setNew(ts, &PyFrozenSet_Type, rangeList(0, 1000)), "__sizeof__"))
		}},
	})
}

func TestSetErrors(t *testing.T) {
	ts := newTestThreadState(t)
	one := func() Value { return setNew(ts, &PySet_Type, setList(MakeInt(1))) }
	emptyList := func() Value { return setList() }
	setDiff(t, ts, "", []setCase{
		{`set([[]])`, func() Value { return setNew(ts, &PySet_Type, setList(emptyList())) }},
		{`frozenset([1, {}])`, func() Value { return setNew(ts, &PyFrozenSet_Type, setList(MakeInt(1), PyDict_New())) }},
		{`set().pop()`, func() Value { return setCall(ts, setNew(ts, &PySet_Type), "pop") }},
		{`set([1]).remove(2)`, func() Value { return setCall(ts, one(), "remove", MakeInt(2)) }},
		{`set([1]).remove((1, 2))`, func() Value { return setCall(ts, one(), "remove", PyTuple_Pack(MakeInt(1), MakeInt(2))) }},
		{`set([1]).remove([])`, func() Value { return setCall(ts, one(), "remove", emptyList()) }},
		{`set([1]).discard([])`, func() Value { return setCall(ts, one(), "discard", emptyList()) }},
		{`set([1]).add(set())`, func() Value { return setCall(ts, one(), "add", setNew(ts, &PySet_Type)) }},
		{`[] in set([1])`, func() Value { return setIn(ts, emptyList(), one()) }},
		{`[] in frozenset([1])`, func() Value {
			return setIn(ts, emptyList(), setNew(ts, &PyFrozenSet_Type, setList(MakeInt(1))))
		}},
		{`set([1]).__contains__([])`, func() Value { return setCall(ts, one(), "__contains__", emptyList()) }},
		{`hash(set())`, func() Value { return setHashOf(ts, setNew(ts, &PySet_Type)) }},
		{`hash(frozenset([1, []]))`, func() Value {
			return setHashOf(ts, setNew(ts, &PyFrozenSet_Type, setList(MakeInt(1), emptyList())))
		}},
		{`set.__hash__ is None`, func() Value { return setIs(setGetAttr(ts, typeValue(&PySet_Type), "__hash__"), Py_None) }},
		{`set(1)`, func() Value { return setNew(ts, &PySet_Type, MakeInt(1)) }},
		{`set(1, 2)`, func() Value { return setNew(ts, &PySet_Type, MakeInt(1), MakeInt(2)) }},
		{`frozenset(1, 2)`, func() Value { return setNew(ts, &PyFrozenSet_Type, MakeInt(1), MakeInt(2)) }},
		{`set(iterable=[1])`, func() Value {
			return setNewKw(ts, typeValue(&PySet_Type), "iterable", setList(MakeInt(1)))
		}},
		{`frozenset(iterable=[1])`, func() Value {
			return setNewKw(ts, typeValue(&PyFrozenSet_Type), "iterable", setList(MakeInt(1)))
		}},
		{`set([1]).__init__(1, 2)`, func() Value { return setCall(ts, one(), "__init__", MakeInt(1), MakeInt(2)) }},
		{`set([1]).__init__(iterable=[1])`, func() Value {
			return setNewKw(ts, setGetAttr(ts, one(), "__init__"), "iterable", setList(MakeInt(1)))
		}},
		{`set([1]).update(1)`, func() Value { return setCall(ts, one(), "update", MakeInt(1)) }},
		{`set([1]).union([2], 1)`, func() Value { return setCall(ts, one(), "union", setList(MakeInt(2)), MakeInt(1)) }},
		{`set([1]).isdisjoint(1)`, func() Value { return setCall(ts, one(), "isdisjoint", MakeInt(1)) }},
		{`set([1]).issubset(1)`, func() Value { return setCall(ts, one(), "issubset", MakeInt(1)) }},
		{`set([1]).issuperset(1)`, func() Value { return setCall(ts, one(), "issuperset", MakeInt(1)) }},
		{`set([1]).difference(1)`, func() Value { return setCall(ts, one(), "difference", MakeInt(1)) }},
		{`set([1]).symmetric_difference(1)`, func() Value { return setCall(ts, one(), "symmetric_difference", MakeInt(1)) }},
		{`set([1]).intersection([[]])`, func() Value { return setCall(ts, one(), "intersection", setList(emptyList())) }},
		{`set([1]).difference([[]])`, func() Value { return setCall(ts, one(), "difference", setList(emptyList())) }},
		{`set([1]).isdisjoint([[]])`, func() Value { return setCall(ts, one(), "isdisjoint", setList(emptyList())) }},
		{`set([1]).issuperset([[]])`, func() Value { return setCall(ts, one(), "issuperset", setList(emptyList())) }},
		{`set([1]).symmetric_difference_update([[]])`, func() Value {
			return setCall(ts, one(), "symmetric_difference_update", setList(emptyList()))
		}},
		{`set([1]) < [1]`, func() Value { return setCompare(ts, one(), setList(MakeInt(1)), Py_LT) }},
		{`set([1]) & [1]`, func() Value { return PyNumber_And(ts, one(), setList(MakeInt(1))) }},
		{`[1] - set([1])`, func() Value { return PyNumber_Subtract(ts, setList(MakeInt(1)), one()) }},
		{`operator.ior(set([1]), [2])`, func() Value { return PyNumber_InPlaceOr(ts, one(), setList(MakeInt(2))) }},
		{`set([1]).pop(1)`, func() Value { return setCall(ts, one(), "pop", MakeInt(1)) }},
		{`set([1]).add()`, func() Value { return setCall(ts, one(), "add") }},
		{`set.add(frozenset([1]), 2)`, func() Value {
			return PyObject_Vectorcall(ts, setGetAttr(ts, typeValue(&PySet_Type), "add"),
				[]Value{setNew(ts, &PyFrozenSet_Type, setList(MakeInt(1))), MakeInt(2)}, nil)
		}},
		{`frozenset([1]).add`, func() Value { return setGetAttr(ts, setNew(ts, &PyFrozenSet_Type, setList(MakeInt(1))), "add") }},
	})
}

func TestSetIterator(t *testing.T) {
	ts := newTestThreadState(t)
	var s, it, s2, it2, it3 Value
	setDiff(t, ts, "", []setCase{
		{`do("s = set([1, 2, 3]); it = iter(s)")`, func() Value {
			s = setNew(ts, &PySet_Type, setList(setInts(1, 2, 3)...))
			it = PyObject_GetIter(ts, s)
			if it.IsNULL() {
				return NULL
			}
			return Py_None
		}},
		{`type(it).__name__`, func() Value { return setTypeName(ts, it) }},
		{`iter(it) is it`, func() Value { return setIs(PyObject_GetIter(ts, it), it) }},
		{`it.__length_hint__()`, func() Value { return setCall(ts, it, "__length_hint__") }},
		{`next(it)`, func() Value { return PyIter_Next(ts, it) }},
		{`it.__length_hint__()`, func() Value { return setCall(ts, it, "__length_hint__") }},
		{`s.add(4)`, func() Value { return setCall(ts, s, "add", MakeInt(4)) }},
		{`it.__length_hint__()`, func() Value { return setCall(ts, it, "__length_hint__") }},
		{`next(it)`, func() Value { return PyIter_Next(ts, it) }},
		{`s.discard(4)`, func() Value { return setCall(ts, s, "discard", MakeInt(4)) }},
		{`next(it)`, func() Value { return PyIter_Next(ts, it) }},
		{`it.__length_hint__()`, func() Value { return setCall(ts, it, "__length_hint__") }},
		{`do("it2 = iter(frozenset(['a', 'b', 'c']))")`, func() Value {
			it2 = PyObject_GetIter(ts, setNew(ts, &PyFrozenSet_Type, setList(setStrs("a", "b", "c")...)))
			if it2.IsNULL() {
				return NULL
			}
			return Py_None
		}},
		{`list(it2)`, func() Value { return PySequence_List(ts, it2) }},
		{`it2.__length_hint__()`, func() Value { return setCall(ts, it2, "__length_hint__") }},
		{`list(it2)`, func() Value { return PySequence_List(ts, it2) }},
		{`do("s2 = set([1, 2]); it3 = iter(s2); next(it3); s2.discard(2); s2.add(5)")`, func() Value {
			s2 = setNew(ts, &PySet_Type, setList(setInts(1, 2)...))
			it3 = PyObject_GetIter(ts, s2)
			if it3.IsNULL() || PyIter_Next(ts, it3).IsNULL() {
				return NULL
			}
			if setCall(ts, s2, "discard", MakeInt(2)).IsNULL() {
				return NULL
			}
			return setCall(ts, s2, "add", MakeInt(5))
		}},
		{`list(it3)`, func() Value { return PySequence_List(ts, it3) }},
		{`list(iter(set()))`, func() Value { return PySequence_List(ts, PyObject_GetIter(ts, setNew(ts, &PySet_Type))) }},
		{`list(set(range(20, 0, -1)))`, func() Value {
			return PySequence_List(ts, setNew(ts, &PySet_Type, setList(setReversed(setRange(1, 21, 1))...)))
		}},
	})
}

func TestSetSubclass(t *testing.T) {
	ts := newTestThreadState(t)
	// The classes get the __module__ that the class statements of src
	// get from the globals of __main__: type() called from Go, with no
	// frame, sets none, and %T in set_unhashable_type's message reads it
	// (CPython's type_module raises AttributeError without one).
	newType := func(name string, base *TypeObject) Value {
		ns := PyDict_New()
		if PyDict_SetItemString(ts, ns, "__module__", PyUnicode_FromString("__main__")) < 0 {
			t.Fatal(formatExceptionForPanic(ts))
		}
		return mustOK(t, ts, PyObject_Vectorcall(ts, typeValue(&PyType_Type),
			[]Value{PyUnicode_FromString(name), PyTuple_Pack(typeValue(base)), ns}, nil))
	}
	S := newType("S", &PySet_Type)
	F := newType("F", &PyFrozenSet_Type)
	call := func(cls Value, args ...Value) Value { return PyObject_Vectorcall(ts, cls, args, nil) }
	ints := func(xs ...int64) Value { return setList(setInts(xs...)...) }
	src := `S = type("S", (set,), {})
F = type("F", (frozenset,), {})
`
	setDiff(t, ts, src, []setCase{
		{`S([1, 2])`, func() Value { return call(S, ints(1, 2)) }},
		{`S()`, func() Value { return call(S) }},
		{`F([1])`, func() Value { return call(F, ints(1)) }},
		{`F()`, func() Value { return call(F) }},
		{`S([1, 2]) | set([3])`, func() Value { return PyNumber_Or(ts, call(S, ints(1, 2)), PySet_New(ts, ints(3))) }},
		{`type(S([1, 2]) | set([3])).__name__`, func() Value {
			return setTypeName(ts, PyNumber_Or(ts, call(S, ints(1, 2)), PySet_New(ts, ints(3))))
		}},
		{`type(set([3]) - S([1, 2])).__name__`, func() Value {
			return setTypeName(ts, PyNumber_Subtract(ts, PySet_New(ts, ints(3)), call(S, ints(1, 2))))
		}},
		{`S([1, 2]).copy()`, func() Value { return setCall(ts, call(S, ints(1, 2)), "copy") }},
		{`F([1, 2]).copy()`, func() Value { return setCall(ts, call(F, ints(1, 2)), "copy") }},
		{`type(F([1]) & F([1])).__name__`, func() Value {
			return setTypeName(ts, PyNumber_And(ts, call(F, ints(1)), call(F, ints(1))))
		}},
		{`F([1]).union([2])`, func() Value { return setCall(ts, call(F, ints(1)), "union", ints(2)) }},
		{`frozenset(F([1]))`, func() Value { return setNew(ts, &PyFrozenSet_Type, call(F, ints(1))) }},
		{`S(iterable=[1])`, func() Value { return setNewKw(ts, S, "iterable", ints(1)) }},
		{`F(iterable=[1])`, func() Value { return setNewKw(ts, F, "iterable", ints(1)) }},
		{`S(1, 2)`, func() Value { return call(S, MakeInt(1), MakeInt(2)) }},
		{`F(1, 2)`, func() Value { return call(F, MakeInt(1), MakeInt(2)) }},
		{`S([1, 2]) == set([1, 2])`, func() Value { return setCompare(ts, call(S, ints(1, 2)), PySet_New(ts, ints(1, 2)), Py_EQ) }},
		{`set([F([1]), frozenset([1])])`, func() Value {
			return setNew(ts, &PySet_Type, setList(call(F, ints(1)), PyFrozenSet_New(ts, ints(1))))
		}},
		{`hash(F([1, 2])) == hash(frozenset([1, 2]))`, func() Value {
			return setCompare(ts, setHashOf(ts, call(F, ints(1, 2))), setHashOf(ts, PyFrozenSet_New(ts, ints(1, 2))), Py_EQ)
		}},
		{`set([1]) in set([F([1])])`, func() Value {
			return setIn(ts, PySet_New(ts, ints(1)), setNew(ts, &PySet_Type, setList(call(F, ints(1)))))
		}},
		{`S([2]) in set([frozenset([2])])`, func() Value {
			return setIn(ts, call(S, ints(2)), setNew(ts, &PySet_Type, setList(PyFrozenSet_New(ts, ints(2)))))
		}},
		{`S().__sizeof__()`, func() Value { return setCall(ts, call(S), "__sizeof__") }},
	})
}

func TestFrozenSetHash(t *testing.T) {
	ts := newTestThreadState(t)
	frozen := func(items ...Value) Value { return setNew(ts, &PyFrozenSet_Type, setList(items...)) }
	strs := setStrs("apple", "banana", "cherry", "date", "x", "", "é")
	var fd Value
	src := `strs = ["apple", "banana", "cherry", "date", "x", "", "\xe9"]
`
	setDiff(t, ts, src, []setCase{
		{`hash(frozenset())`, func() Value { return setHashOf(ts, frozen()) }},
		{`hash(frozenset([1, 2, 3]))`, func() Value { return setHashOf(ts, frozen(setInts(1, 2, 3)...)) }},
		{`hash(frozenset([3, 2, 1]))`, func() Value { return setHashOf(ts, frozen(setInts(3, 2, 1)...)) }},
		{`hash(frozenset([-1]))`, func() Value { return setHashOf(ts, frozen(MakeInt(-1))) }},
		{`hash(frozenset(strs))`, func() Value { return setHashOf(ts, frozen(strs...)) }},
		{`hash(frozenset([frozenset([1]), frozenset([2])]))`, func() Value {
			return setHashOf(ts, frozen(frozen(MakeInt(1)), frozen(MakeInt(2))))
		}},
		{`hash(frozenset([frozenset(), frozenset([frozenset()])]))`, func() Value {
			return setHashOf(ts, frozen(frozen(), frozen(frozen())))
		}},
		{`hash(frozenset(range(100)))`, func() Value { return setHashOf(ts, frozen(setRange(0, 100, 1)...)) }},
		{`hash(frozenset(range(0, 2**20, 4099)))`, func() Value { return setHashOf(ts, frozen(setRange(0, 1<<20, 4099)...)) }},
		{`do("fd = frozenset(range(20)) - frozenset([3, 5, 7])")`, func() Value {
			fd = PyNumber_Subtract(ts, frozen(setRange(0, 20, 1)...), frozen(setInts(3, 5, 7)...))
			if fd.IsNULL() {
				return NULL
			}
			return Py_None
		}},
		{`(fd, hash(fd))`, func() Value { return PyTuple_Pack(fd, setHashOf(ts, fd)) }},
		{`hash(fd) == hash(frozenset(sorted(fd)))`, func() Value {
			sorted := PySequence_List(ts, fd)
			if sorted.IsNULL() {
				return NULL
			}
			items := cast[ListObject](sorted.O).ObItem
			slices.SortFunc(items, func(x, y Value) int {
				a, _ := longValue(x)
				b, _ := longValue(y)
				return int(a - b)
			})
			return setCompare(ts, setHashOf(ts, fd), setHashOf(ts, frozen(items...)), Py_EQ)
		}},
		{`hash(frozenset([1, 2])) == hash(frozenset([1.0, 2.0]))`, func() Value {
			return setCompare(ts, setHashOf(ts, frozen(setInts(1, 2)...)),
				setHashOf(ts, frozen(MakeFloat(1), MakeFloat(2))), Py_EQ)
		}},
	})
}

func TestSetReduce(t *testing.T) {
	ts := newTestThreadState(t)
	if _PyType_Lookup(ts, &PyBaseObject_Type, _Py_ID.__getstate__).IsNULL() {
		t.Skip("set.__reduce__ waits for object.__getstate__ (typeobject.go)")
	}
	if ts.interp.builtins == nil {
		t.Skip("set_iterator.__reduce__ waits for the builtins module")
	}
	var it Value
	setDiff(t, ts, "", []setCase{
		{`set([1, 2]).__reduce__()`, func() Value {
			return setCall(ts, setNew(ts, &PySet_Type, setList(setInts(1, 2)...)), "__reduce__")
		}},
		{`frozenset(["a"]).__reduce__()`, func() Value {
			return setCall(ts, setNew(ts, &PyFrozenSet_Type, setList(setStrs("a")...)), "__reduce__")
		}},
		{`do("it = iter(set([1, 2, 3])); next(it)")`, func() Value {
			it = PyObject_GetIter(ts, setNew(ts, &PySet_Type, setList(setInts(1, 2, 3)...)))
			if it.IsNULL() || PyIter_Next(ts, it).IsNULL() {
				return NULL
			}
			return Py_None
		}},
		{`it.__reduce__()`, func() Value { return setCall(ts, it, "__reduce__") }},
		{`list(it)`, func() Value { return PySequence_List(ts, it) }},
		{`it.__reduce__()`, func() Value { return setCall(ts, it, "__reduce__") }},
	})
}

func TestSetDocs(t *testing.T) {
	ts := newTestThreadState(t)
	set := typeValue(&PySet_Type)
	frozen := typeValue(&PyFrozenSet_Type)
	setDiff(t, ts, "", []setCase{
		{`set.__doc__`, func() Value { return setGetAttr(ts, set, "__doc__") }},
		{`set.__text_signature__`, func() Value { return setGetAttr(ts, set, "__text_signature__") }},
		{`frozenset.__doc__`, func() Value { return setGetAttr(ts, frozen, "__doc__") }},
		{`set.pop.__doc__`, func() Value { return setGetAttr(ts, set, "pop", "__doc__") }},
		{`set.discard.__doc__`, func() Value { return setGetAttr(ts, set, "discard", "__doc__") }},
		{`set.union.__text_signature__`, func() Value { return setGetAttr(ts, set, "union", "__text_signature__") }},
		{`set.add.__text_signature__`, func() Value { return setGetAttr(ts, set, "add", "__text_signature__") }},
		{`frozenset.copy.__doc__`, func() Value { return setGetAttr(ts, frozen, "copy", "__doc__") }},
		{`set.__sizeof__.__doc__`, func() Value { return setGetAttr(ts, set, "__sizeof__", "__doc__") }},
		{`iter(set()).__length_hint__.__doc__`, func() Value {
			return setGetAttr(ts, PyObject_GetIter(ts, setNew(ts, &PySet_Type)), "__length_hint__", "__doc__")
		}},
		{`[n for n in sorted(set.__dict__) if not n.startswith("__")]`, func() Value {
			return setMethodNames(ts, &PySet_Type)
		}},
		{`[n for n in sorted(frozenset.__dict__) if not n.startswith("__")]`, func() Value {
			return setMethodNames(ts, &PyFrozenSet_Type)
		}},
	})
}

// setMethodNames is the sorted names in the dict of t that do not start
// with "__".
func setMethodNames(ts *ThreadState, t *TypeObject) Value {
	names := PySequence_List(ts, setGetAttr(ts, typeValue(t), "__dict__"))
	if names.IsNULL() {
		return NULL
	}
	var out []string
	for _, n := range cast[ListObject](names.O).ObItem {
		if s := asStr(n).goString(); !strings.HasPrefix(s, "__") {
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return setList(setStrs(out...)...)
}

// setTestKey is a key whose hash is 1 and whose == runs setTestKeyEq: the
// class K of the Python side of TestSetMutatingEq, as the tests cannot run
// Python code in orochi yet.
type setTestKey struct {
	Object
	v int64
}

var (
	setTestKeyType TypeObject
	setTestKeyEq   func(a, b Value) Value
)

func setTestKey_hash(ts *ThreadState, self Value) Py_hash_t { return 1 }

func setTestKey_richcompare(ts *ThreadState, a, b Value, op int) Value {
	if op != Py_EQ || !Py_IS_TYPE(b, &setTestKeyType) {
		return Py_NotImplemented
	}
	return setTestKeyEq(a, b)
}

func setTestKey_repr(ts *ThreadState, self Value) Value {
	return PyUnicode_FromFormat(ts, "K(%d)", cast[setTestKey](self.O).v)
}

func init() {
	setTestKeyType = TypeObject{
		TpName:        "K",
		TpBasicsize:   24,
		TpRepr:        setTestKey_repr,
		TpHash:        setTestKey_hash,
		TpFlags:       Py_TPFLAGS_DEFAULT,
		TpRichcompare: setTestKey_richcompare,
		layout:        layoutOf[setTestKey](0),
	}
}

// TestSetMutatingEq checks the restarts of set_lookkey and set_add_entry
// when == changes the set, and errors raised by ==.
func TestSetMutatingEq(t *testing.T) {
	ts := newTestThreadState(t)
	if PyType_Ready(ts, &setTestKeyType) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	k := func(v int64) Value { return valueOf(&setTestKey{Object: Object{ObType: &setTestKeyType}, v: v}) }
	ksList := func(vs ...int64) Value {
		items := make([]Value, len(vs))
		for i, v := range vs {
			items[i] = k(v)
		}
		return setList(items...)
	}
	var s Value
	grown := false
	clearFalse := func(a, b Value) Value {
		if setCall(ts, s, "clear").IsNULL() {
			return NULL
		}
		return Py_False
	}
	discardTrue := func(a, b Value) Value {
		if setCall(ts, s, "discard", a).IsNULL() {
			return NULL
		}
		return Py_True
	}
	growFalse := func(a, b Value) Value {
		if !grown {
			grown = true
			if setCall(ts, s, "update", setList(setRange(100, 140, 1)...)).IsNULL() {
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
	newS := func(eq func(a, b Value) Value) func() Value {
		return func() Value {
			s = setNew(ts, &PySet_Type, ksList(1))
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
	upTo20 := func() Value {
		var vs []int64
		for i := range int64(20) {
			vs = append(vs, i)
		}
		return ksList(vs...)
	}
	src := `class K:
    def __init__(self, v): self.v = v
    def __hash__(self): return 1
    def __eq__(self, other): return eq(self, other)
    def __repr__(self): return "K(%d)" % self.v
def clear_false(a, b):
    s.clear()
    return False
def discard_true(a, b):
    s.discard(a)
    return True
grown = False
def grow_false(a, b):
    global grown
    if not grown:
        grown = True
        s.update(range(100, 140))
    return False
def boom(a, b):
    raise ValueError("boom")
def always(a, b):
    return True
def never(a, b):
    return False
`
	setDiff(t, ts, src, []setCase{
		{`do("s = set([K(1)]); eq = clear_false")`, newS(clearFalse)},
		{`s.add(K(2))`, func() Value { return setCall(ts, s, "add", k(2)) }},
		{`s`, func() Value { return s }},
		{`do("s = set([K(1)]); eq = discard_true")`, newS(discardTrue)},
		{`s.add(K(2))`, func() Value { return setCall(ts, s, "add", k(2)) }},
		{`s`, func() Value { return s }},
		{`do("s = set([K(1)]); eq = discard_true")`, newS(discardTrue)},
		{`K(2) in s`, func() Value { return setIn(ts, k(2), s) }},
		{`s`, func() Value { return s }},
		{`do("s = set([K(1)]); eq = discard_true")`, newS(discardTrue)},
		{`s.remove(K(2))`, func() Value { return setCall(ts, s, "remove", k(2)) }},
		{`s`, func() Value { return s }},
		{`do("s = set([K(1)]); eq = grow_false")`, newS(growFalse)},
		{`s.add(K(2))`, func() Value { return setCall(ts, s, "add", k(2)) }},
		{`s`, func() Value { return s }},
		{`do("s = set([K(1)]); eq = boom")`, newS(boom)},
		{`s.add(K(2))`, func() Value { return setCall(ts, s, "add", k(2)) }},
		{`K(2) in s`, func() Value { return setIn(ts, k(2), s) }},
		{`s.discard(K(2))`, func() Value { return setCall(ts, s, "discard", k(2)) }},
		{`s.remove(K(2))`, func() Value { return setCall(ts, s, "remove", k(2)) }},
		{`set([K(1), K(2)])`, func() Value { return setNew(ts, &PySet_Type, ksList(1, 2)) }},
		{`frozenset([K(1)]) | set([K(2)])`, func() Value {
			return PyNumber_Or(ts, setNew(ts, &PyFrozenSet_Type, ksList(1)), setNew(ts, &PySet_Type, ksList(2)))
		}},
		{`set([K(1)]) == set([K(2)])`, func() Value {
			return setCompare(ts, setNew(ts, &PySet_Type, ksList(1)), setNew(ts, &PySet_Type, ksList(2)), Py_EQ)
		}},
		{`s`, func() Value { return s }},
		{`do("eq = always")`, use(always)},
		{`set([K(1), K(2), K(3)])`, func() Value { return setNew(ts, &PySet_Type, ksList(1, 2, 3)) }},
		{`K(9) in frozenset([K(1)])`, func() Value { return setIn(ts, k(9), setNew(ts, &PyFrozenSet_Type, ksList(1))) }},
		{`set([K(1)]) == set([K(2)])`, func() Value {
			return setCompare(ts, setNew(ts, &PySet_Type, ksList(1)), setNew(ts, &PySet_Type, ksList(2)), Py_EQ)
		}},
		{`set([K(1), K(2)]).symmetric_difference([K(3)])`, func() Value {
			return setCall(ts, setNew(ts, &PySet_Type, ksList(1, 2)), "symmetric_difference", ksList(3))
		}},
		{`do("eq = never")`, use(never)},
		{`set([K(1), K(2), K(3)])`, func() Value { return setNew(ts, &PySet_Type, ksList(1, 2, 3)) }},
		{`set([K(i) for i in range(20)])`, func() Value { return setNew(ts, &PySet_Type, upTo20()) }},
		{`frozenset([K(i) for i in range(20)]) | set([K(20)])`, func() Value {
			return PyNumber_Or(ts, setNew(ts, &PyFrozenSet_Type, upTo20()), setNew(ts, &PySet_Type, ksList(20)))
		}},
		{`K(9) in frozenset([K(1)])`, func() Value { return setIn(ts, k(9), setNew(ts, &PyFrozenSet_Type, ksList(1))) }},
		{`len(set([K(i) for i in range(20)]) - set([K(3)]))`, func() Value {
			return setLen(ts, PyNumber_Subtract(ts, setNew(ts, &PySet_Type, upTo20()), setNew(ts, &PySet_Type, ksList(3))))
		}},
	})
}

// TestSetCAPI checks the set API of Include/setobject.h.
func TestSetCAPI(t *testing.T) {
	ts := newTestThreadState(t)
	wantError := func(what string, typ *TypeObject, msg string) {
		t.Helper()
		exc := PyErr_GetRaisedException(ts)
		if exc.IsNULL() {
			t.Errorf("%s: no exception", what)
			return
		}
		if !Py_IS_TYPE(exc, typ) {
			t.Errorf("%s: %s, want %s", what, Py_TYPE(exc).TpName, typ.TpName)
		}
		if msg != "" {
			if got := asStr(mustOK(t, ts, PyObject_Str(ts, exc))).goString(); got != msg {
				t.Errorf("%s: %q, want %q", what, got, msg)
			}
		}
	}
	list := setList(MakeInt(1))

	s := mustOK(t, ts, PySet_New(ts, NULL))
	if !PyAnySet_Check(s) || !PyAnySet_CheckExact(s) || !PySet_Check(s) || !PySet_CheckExact(s) ||
		PyFrozenSet_Check(s) || PyFrozenSet_CheckExact(s) {
		t.Error("the checks of a set")
	}
	if n := PySet_Size(ts, s); n != 0 {
		t.Errorf("PySet_Size(set()) = %d", n)
	}
	for i := int64(0); i < 10; i++ {
		if PySet_Add(ts, s, MakeInt(i*3)) != 0 {
			t.Fatalf("PySet_Add: %s", formatExceptionForPanic(ts))
		}
	}
	if n := PySet_Size(ts, s); n != 10 || PySet_GET_SIZE(s) != 10 {
		t.Errorf("PySet_Size = %d, PySet_GET_SIZE = %d, want 10", n, PySet_GET_SIZE(s))
	}
	if r := PySet_Contains(ts, s, MakeInt(9)); r != 1 {
		t.Errorf("PySet_Contains(9) = %d", r)
	}
	if r := PySet_Contains(ts, s, MakeInt(10)); r != 0 {
		t.Errorf("PySet_Contains(10) = %d", r)
	}
	if r := PySet_Contains(ts, s, list); r != -1 {
		t.Errorf("PySet_Contains([1]) = %d", r)
	}
	wantError("PySet_Contains([1])", PyExc_TypeError, "cannot use 'list' as a set element (unhashable type: 'list')")
	if r := PySet_Discard(ts, s, MakeInt(9)); r != 1 {
		t.Errorf("PySet_Discard(9) = %d", r)
	}
	if r := PySet_Discard(ts, s, MakeInt(9)); r != 0 {
		t.Errorf("PySet_Discard(9) again = %d", r)
	}
	if got := reprOf(t, ts, s); got != "{0, 3, 6, 12, 15, 18, 21, 24, 27}" {
		t.Errorf("the set is %s", got)
	}

	// _PySet_NextEntry visits the elements in the order of iteration,
	// with their hashes.
	var keys []Value
	pos := 0
	var key Value
	var hash Py_hash_t
	for _PySet_NextEntry(s, &pos, &key, &hash) {
		if h := PyObject_Hash(ts, key); h != hash {
			t.Errorf("_PySet_NextEntry: the hash of %s is %d, want %d", reprOf(t, ts, key), hash, h)
		}
		keys = append(keys, key)
	}
	if got, want := reprOf(t, ts, setList(keys...)), reprOf(t, ts, PySequence_List(ts, s)); got != want {
		t.Errorf("_PySet_NextEntry: %s, want %s", got, want)
	}
	pos = 0
	keys = keys[:0]
	for _PySet_NextEntryRef(s, &pos, &key, &hash) {
		keys = append(keys, key)
	}
	if len(keys) != 9 {
		t.Errorf("_PySet_NextEntryRef visited %d elements", len(keys))
	}

	if v := mustOK(t, ts, PySet_Pop(ts, s)); reprOf(t, ts, v) != "0" {
		t.Errorf("PySet_Pop = %s, want 0", reprOf(t, ts, v))
	}
	if PySet_Clear(ts, s) != 0 || PySet_Size(ts, s) != 0 {
		t.Error("PySet_Clear")
	}
	if _PySet_Update(ts, s, setList(setStrs("a", "b")...)) != 0 || PySet_Size(ts, s) != 2 {
		t.Errorf("_PySet_Update: %s", formatExceptionForPanic(ts))
	}
	if v := PySet_Pop(ts, mustOK(t, ts, PySet_New(ts, NULL))); !v.IsNULL() {
		t.Error("PySet_Pop(set()) did not fail")
	}
	wantError("PySet_Pop(set())", PyExc_KeyError, "'pop from an empty set'")

	// A new frozenset can be filled with PySet_Add.
	f := mustOK(t, ts, PyFrozenSet_New(ts, NULL))
	if !PyAnySet_Check(f) || !PyAnySet_CheckExact(f) || PySet_Check(f) || PySet_CheckExact(f) ||
		!PyFrozenSet_Check(f) || !PyFrozenSet_CheckExact(f) {
		t.Error("the checks of a frozenset")
	}
	if PySet_Add(ts, f, MakeInt(5)) != 0 || PySet_Size(ts, f) != 1 {
		t.Errorf("PySet_Add(frozenset()): %s", formatExceptionForPanic(ts))
	}
	if r := PySet_Contains(ts, f, MakeInt(5)); r != 1 {
		t.Errorf("PySet_Contains(frozenset([5]), 5) = %d", r)
	}
	// PySet_Contains, unlike the in operator, does not look a set up as a
	// frozenset.
	g := mustOK(t, ts, PyFrozenSet_New(ts, setList(f)))
	if r := PySet_Contains(ts, g, mustOK(t, ts, PySet_New(ts, setList(MakeInt(5))))); r != -1 {
		t.Errorf("PySet_Contains(frozenset([frozenset([5])]), set([5])) = %d", r)
	}
	wantError("PySet_Contains with a set", PyExc_TypeError, "cannot use 'set' as a set element (unhashable type: 'set')")
	if r := _PySet_Contains(ts, asSet(g), mustOK(t, ts, PySet_New(ts, setList(MakeInt(5))))); r != 1 {
		t.Errorf("_PySet_Contains(frozenset([frozenset([5])]), set([5])) = %d", r)
	}

	// The functions that take only sets refuse frozensets and others.
	if PySet_Size(ts, list) != -1 {
		t.Error("PySet_Size([1]) did not fail")
	}
	wantError("PySet_Size([1])", PyExc_SystemError, "")
	if PySet_Clear(ts, f) != -1 {
		t.Error("PySet_Clear(frozenset) did not fail")
	}
	wantError("PySet_Clear(frozenset)", PyExc_SystemError, "")
	if PySet_Discard(ts, f, MakeInt(5)) != -1 {
		t.Error("PySet_Discard(frozenset) did not fail")
	}
	wantError("PySet_Discard(frozenset)", PyExc_SystemError, "")
	if !PySet_Pop(ts, f).IsNULL() {
		t.Error("PySet_Pop(frozenset) did not fail")
	}
	wantError("PySet_Pop(frozenset)", PyExc_SystemError, "")
	if _PySet_Update(ts, f, list) != -1 {
		t.Error("_PySet_Update(frozenset) did not fail")
	}
	wantError("_PySet_Update(frozenset)", PyExc_SystemError, "")
	if PySet_Add(ts, list, MakeInt(1)) != -1 {
		t.Error("PySet_Add([1]) did not fail")
	}
	wantError("PySet_Add([1])", PyExc_SystemError, "")
	if PySet_Contains(ts, list, MakeInt(1)) != -1 {
		t.Error("PySet_Contains([1]) did not fail")
	}
	wantError("PySet_Contains([1], 1)", PyExc_SystemError, "")
	if PyAnySet_Check(list) || PySet_Check(list) || PyFrozenSet_Check(list) {
		t.Error("a list passes a check of sets")
	}
}

// The static types of the tests are readied with the others, before any
// interpreter runs (static_shared.go).
func init() {
	registerStaticType(&setTestKeyType)
}

// TestSetLookupRestarts looks up a key in sets that each __eq__ changes, so
// that the search starts again 100000 times, with a small limit of the
// stack: the lookup called itself for each start.
func TestSetLookupRestarts(t *testing.T) {
	src := `
class K:
    def __hash__(self): return 1
    def __eq__(self, other):
        global n
        n += 1
        if n < 100000:
            s.clear()
            s.add(K())
        return False
for f in lambda: K() in s, lambda: s.discard(K()), lambda: s.add(K()), lambda: s.remove(K()):
    n = 0
    s = {K()}
    try: print(f(), end=' ')
    except KeyError: print('KeyError', end=' ')
    print(n, len(s))
`
	stdout, stderr := runOrochiInChild(t, 8<<20, src)
	if stderr != "" {
		t.Fatalf("got:\n%s%.2000s", stdout, stderr)
	}
	checkSameAsCPython(t, src)
}
