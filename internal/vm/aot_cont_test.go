package vm

import (
	"fmt"
	"math"
	"slices"
	"testing"
)

// The tests of the operations of compiled code on containers make each one
// next to the function of the interpreter, on equal operands. Where the
// operation reports that it does not cover the operands, it must have changed
// nothing, and the interpreter must raise there or need a comparison that can
// run Python code.

// aotPool are values of every kind that the comparisons and the hashes tell
// apart. The last one is of a type of its own, whose == is a function.
func aotPool(t *testing.T, ts *ThreadState) []Value {
	t.Helper()
	str := func(s string) Value { return PyUnicode_FromString(s) }
	big := func(e int64) Value { return listBig(ts, e) }
	near := PyNumber_Add(ts, big(70), MakeInt(1))
	vs := []Value{
		MakeInt(0), MakeInt(1), MakeInt(-1), MakeInt(5), MakeInt(1<<53 + 1), MakeInt(math.MaxInt64), MakeInt(math.MinInt64),
		big(63), big(70), near, listNeg(ts, big(70)),
		MakeFloat(0), MakeFloat(math.Copysign(0, -1)), MakeFloat(1), MakeFloat(0.5), MakeFloat(-0.5), MakeFloat(5), MakeFloat(1 << 53),
		MakeFloat(1 << 63), MakeFloat(math.Ldexp(1, 70)), MakeFloat(-math.Ldexp(1, 70)), MakeFloat(1e300),
		MakeFloat(math.Inf(1)), MakeFloat(math.Inf(-1)), MakeFloat(math.NaN()), MakeFloat(math.Float64frombits(0x7ff8000000000123)),
		Py_True, Py_False, Py_None,
		str(""), str("a"), str("ab"), str("b"), str("é"), str("aé"), str("日本"), str("\U0001f600"), str("5"),
		PyBytes_FromString(""), PyBytes_FromString("a"), PyBytes_FromString("b\xff"),
		tuple_get_empty().value(),
	}
	scalars := slices.Clone(vs)
	for _, v := range []Value{scalars[1], scalars[24], str("a"), Py_None, near} {
		vs = append(vs,
			PyTuple_Pack(v), PyTuple_Pack(v, v), PyTuple_Pack(MakeInt(1), v), PyTuple_Pack(MakeInt(1), PyTuple_Pack(v, MakeInt(2))),
			listFromSlice([]Value{v}).value(), listFromSlice([]Value{MakeInt(1), v}).value())
	}
	vs = append(vs, PyList_New(0).value(), PyTuple_Pack(PyList_New(0).value()), PyDict_New())
	// Objects that are equal to themselves only, and frozensets.
	object := func() Value { return PyObject_CallNoArgs(ts, typeValue(&PyBaseObject_Type)) }
	frozen := func(items ...Value) Value { return PyFrozenSet_New(ts, listFromSlice(items).value()) }
	plain, set := object(), frozen(str("a"), MakeInt(1))
	vs = append(vs, plain, object(), typeValue(&PyLong_Type), typeValue(&PyBaseObject_Type), PyTuple_Pack(MakeInt(1), plain), PyTuple_Pack(MakeInt(1), object()),
		listFromSlice([]Value{plain}).value(), set, frozen(str("a"), MakeInt(2)), frozen(MakeInt(2)), PyTuple_Pack(set, Py_True))
	return append(vs, listTestKeyReady(t, ts)(3, 4))
}

// aotKnown reports whether v is a value whose comparisons run no Python code,
// or a container of such values. Those of a frozenset are the comparisons of its
// items.
func aotKnown(v Value) bool {
	switch aotClassOf(v) {
	case aotOther:
		return aotClassOfRest(v) == aotPlain
	case aotTuple, aotList:
		for _, x := range aotItems(v) {
			if !aotKnown(x) {
				return false
			}
		}
	}
	return true
}

func TestAOTCompareSafe(t *testing.T) {
	ts := listThreadState(t)
	pool := aotPool(t, ts)
	covered := 0
	for _, a := range pool {
		for _, b := range pool {
			for op := Py_LT; op <= Py_GE; op++ {
				name := fmt.Sprintf("%s and %s with op %d", reprOf(t, ts, a), reprOf(t, ts, b), op)
				r, ok := AOTCompareSafe(ts, op, a, b)
				if PyErr_Occurred(ts) != nil {
					t.Fatalf("%s: an exception is set", name)
				}
				want := PyObject_RichCompare(ts, a, b, op)
				if want.IsNULL() {
					PyErr_Clear(ts)
					if ok {
						t.Errorf("%s: %t, and the interpreter raises", name, r)
					}
					continue
				}
				if ok {
					covered++
					if !PyBool_Check(want) || Is(want, Py_True) != r {
						t.Errorf("%s: %t, want %s", name, r, reprOf(t, ts, want))
					}
					continue
				}
				if aotKnown(a) && aotKnown(b) {
					t.Errorf("%s: not covered", name)
				}
			}
			same, ok := AOTSame(ts, a, b)
			want := PyObject_RichCompareBool(ts, a, b, Py_EQ)
			if ok && b2i(same) != want {
				t.Errorf("%s same as %s: %t, want %d", reprOf(t, ts, a), reprOf(t, ts, b), same, want)
			}
		}
		h, ok := aotHash(ts, a)
		want := PyObject_Hash(ts, a)
		if want == -1 {
			PyErr_Clear(ts)
		}
		if ok && h != want || !ok && aotKnown(a) && want != -1 {
			t.Errorf("hash(%s): %d, %t, want %d", reprOf(t, ts, a), h, ok, want)
		}
	}
	if covered < len(pool)*len(pool) {
		t.Errorf("only %d comparisons are covered", covered)
	}
}

// Whether two frozensets are equal, their items say, whose comparison can run
// Python code: only those of different lengths, and a frozenset and itself, are
// compared.
func TestAOTCompareFrozensets(t *testing.T) {
	ts := listThreadState(t)
	frozen := func(items ...int64) Value { return PyFrozenSet_New(ts, listFromSlice(setInts(items...)).value()) }
	set := frozen(1, 2)
	for _, tt := range []struct {
		other    Value
		same, ok bool
	}{{set, true, true}, {frozen(1), false, true}, {frozen(1, 2), false, false}, {frozen(1, 3), false, false}, {MakeInt(1), false, true}} {
		if same, ok := AOTSame(ts, set, tt.other); same != tt.same || ok != tt.ok {
			t.Errorf("%s and %s: %t, %t", reprOf(t, ts, set), reprOf(t, ts, tt.other), same, ok)
		}
	}
}

// With the option -b, a comparison of bytes and a str or an int is a warning.
func TestAOTCompareBytesWarning(t *testing.T) {
	ts := listThreadState(t)
	config := _Py_GetConfig(ts)
	defer func(old int) { config.BytesWarning = old }(config.BytesWarning)
	for _, v := range []Value{PyUnicode_FromString(""), MakeInt(0), Py_None} {
		for warn, want := range []bool{true, false} {
			config.BytesWarning = warn
			if r, ok := AOTCompareSafe(ts, Py_EQ, PyBytes_FromString(""), v); r || ok != want {
				t.Errorf("b'' == %s with -b %d: %t, %t", reprOf(t, ts, v), warn, r, ok)
			}
		}
	}
}

// A comparison of containers that hold themselves, or that are deeper than
// the operations go, is the interpreter's.
func TestAOTCompareDeep(t *testing.T) {
	ts := listThreadState(t)
	nested := func(depth int) Value {
		v := PyTuple_Pack(MakeInt(1))
		for range depth {
			v = PyTuple_Pack(v)
		}
		return v
	}
	for depth := range 2 * aotMaxDepth {
		eq, ok := AOTCompareSafe(ts, Py_EQ, nested(depth), nested(depth))
		if ok != (depth < aotMaxDepth) || ok && !eq {
			t.Errorf("== at depth %d: %t, %t", depth, eq, ok)
		}
		if _, ok := aotHash(ts, nested(depth)); ok != (depth < aotMaxDepth-1) {
			t.Errorf("hash at depth %d: %t", depth, ok)
		}
	}
	self := func() Value {
		l := listFromSlice([]Value{NULL})
		l.ObItem[0] = l.value()
		return l.value()
	}
	if _, ok := AOTCompareSafe(ts, Py_EQ, self(), self()); ok {
		t.Error("two lists that hold themselves are compared")
	}
	// Near the limit of the recursion, where the interpreter can raise.
	room := ts.cRecursionRemaining
	ts.cRecursionRemaining = 3
	_, ok := AOTCompareSafe(ts, Py_EQ, nested(1), nested(1))
	ts.cRecursionRemaining = room
	if ok {
		t.Error("two tuples are compared without room for the recursion")
	}
}

// aotListState is what a program can see of a list: its items, by identity,
// and the size of its array.
type aotListState struct {
	allocated int
	items     []Value
}

func aotStateOf(v Value) aotListState {
	l := asList(v)
	return aotListState{l.allocated, slices.Clone(l.ObItem)}
}

func (s aotListState) equal(u aotListState) bool {
	return s.allocated == u.allocated && slices.EqualFunc(s.items, u.items, Is)
}

// aotListOp is an operation of compiled code on a list, with the same
// operation of the interpreter. A result is a Value, or None for none.
type aotListOp struct {
	name   string
	fast   func(ts *ThreadState, v Value) (Value, bool)
	interp func(ts *ThreadState, v Value) Value
}

// aotListCase says which operation on which list a message is about.
type aotListCase struct {
	op, list string
	extra    int
	x        Value
	ij       [2]int64
	other    int
}

func (c aotListCase) String() string {
	return fmt.Sprintf("%s of %s with %d more, x %s, %d:%d, other %d", c.op, c.list, c.extra, formatForTest(c.x), c.ij[0], c.ij[1], c.other)
}

func formatForTest(v Value) string {
	if aotClassOf(v) == aotStr {
		return asStr(v).goString()
	}
	return fmt.Sprintf("%s %#x", Py_TYPE(v).TpName, v.N)
}

func aotOnly(ok bool) (Value, bool) { return Py_None, ok }

func aotListOps(x Value, i, j int64, other Value) []aotListOp {
	ix := MakeInt(i)
	slice := func(step Value) Value { return listSlice(ix, MakeInt(j), step) }
	del := func(ts *ThreadState, v, key Value) Value { return listNone(PyObject_DelItem(ts, v, key)) }
	set := func(ts *ThreadState, v, key, w Value) Value { return listNone(PyObject_SetItem(ts, v, key, w)) }
	method := func(name string, args ...Value) func(ts *ThreadState, v Value) Value {
		return func(ts *ThreadState, v Value) Value { return listCallKw(ts, v, name, args, nil) }
	}
	ops := []aotListOp{
		{"append", func(ts *ThreadState, v Value) (Value, bool) { return aotOnly(AOTListPush(ts, v, x)) }, method("append", x)},
		{"pop", func(ts *ThreadState, v Value) (Value, bool) {
			w, ok := AOTListItem(v, i)
			return w, ok && AOTListPop(ts, v, i)
		}, method("pop", ix)},
		{"del", func(ts *ThreadState, v Value) (Value, bool) { return aotOnly(AOTListDelete(ts, v, i)) },
			func(ts *ThreadState, v Value) Value { return del(ts, v, ix) }},
		{"insert", func(ts *ThreadState, v Value) (Value, bool) { return aotOnly(AOTListInsert(ts, v, i, x)) }, method("insert", ix, x)},
		{"extend", func(ts *ThreadState, v Value) (Value, bool) { return aotOnly(AOTListExtend(ts, v, other)) }, method("extend", other)},
		{"extend itself", func(ts *ThreadState, v Value) (Value, bool) { return aotOnly(AOTListExtend(ts, v, v)) },
			func(ts *ThreadState, v Value) Value { return listCallKw(ts, v, "extend", []Value{v}, nil) }},
		{"clear", func(ts *ThreadState, v Value) (Value, bool) { AOTListClear(v); return Py_None, true }, method("clear")},
		{"reverse", func(ts *ThreadState, v Value) (Value, bool) { AOTListReverse(v); return Py_None, true }, method("reverse")},
		{"remove", func(ts *ThreadState, v Value) (Value, bool) { return aotOnly(AOTListRemove(ts, v, x)) }, method("remove", x)},
		{"index", func(ts *ThreadState, v Value) (Value, bool) { n, ok := AOTSeqIndex(ts, v, x); return MakeInt(n), ok }, method("index", x)},
		{"count", func(ts *ThreadState, v Value) (Value, bool) { n, ok := AOTSeqCount(ts, v, x); return MakeInt(n), ok }, method("count", x)},
		{"in", func(ts *ThreadState, v Value) (Value, bool) {
			r, ok := AOTSeqHas(ts, v, x)
			return PyBool_FromLong(r), ok
		},
			func(ts *ThreadState, v Value) Value {
				r := PySequence_Contains(ts, v, x)
				if r < 0 {
					return NULL
				}
				return PyBool_FromLong(r != 0)
			}},
		{"sort", func(ts *ThreadState, v Value) (Value, bool) { return aotOnly(AOTListSort(ts, v, false)) }, method("sort")},
		{"sort reversed", func(ts *ThreadState, v Value) (Value, bool) { return aotOnly(AOTListSort(ts, v, true)) },
			func(ts *ThreadState, v Value) Value {
				return listCallKw(ts, v, "sort", nil, []string{"reverse"}, Py_True)
			}},
		{"sorted", func(ts *ThreadState, v Value) (Value, bool) { return AOTSorted(ts, v, false) },
			func(ts *ThreadState, v Value) Value { return dictSorted(ts, v) }},
		{"slice", func(ts *ThreadState, v Value) (Value, bool) { return AOTListSlice(ts, v, i, j, 1) },
			func(ts *ThreadState, v Value) Value { return PyObject_GetItem(ts, v, slice(Py_None)) }},
		{"slice by 2", func(ts *ThreadState, v Value) (Value, bool) { return AOTListSlice(ts, v, i, j, 2) },
			func(ts *ThreadState, v Value) Value { return PyObject_GetItem(ts, v, slice(MakeInt(2))) }},
		{"slice by -1", func(ts *ThreadState, v Value) (Value, bool) { return AOTListSlice(ts, v, i, j, -1) },
			func(ts *ThreadState, v Value) Value { return PyObject_GetItem(ts, v, slice(MakeInt(-1))) }},
		{"store slice", func(ts *ThreadState, v Value) (Value, bool) { return aotOnly(AOTListSetSlice(ts, v, i, j, other)) },
			func(ts *ThreadState, v Value) Value { return set(ts, v, slice(Py_None), other) }},
		{"store itself", func(ts *ThreadState, v Value) (Value, bool) { return aotOnly(AOTListSetSlice(ts, v, i, j, v)) },
			func(ts *ThreadState, v Value) Value { return set(ts, v, slice(Py_None), v) }},
		{"store steps", func(ts *ThreadState, v Value) (Value, bool) { return aotOnly(AOTListSetSteps(ts, v, i, j, 2, other)) },
			func(ts *ThreadState, v Value) Value { return set(ts, v, slice(MakeInt(2)), other) }},
		{"store steps back", func(ts *ThreadState, v Value) (Value, bool) { return aotOnly(AOTListSetSteps(ts, v, i, j, -1, other)) },
			func(ts *ThreadState, v Value) Value { return set(ts, v, slice(MakeInt(-1)), other) }},
		{"store itself back", func(ts *ThreadState, v Value) (Value, bool) { return aotOnly(AOTListSetSteps(ts, v, i, j, -1, v)) },
			func(ts *ThreadState, v Value) Value { return set(ts, v, slice(MakeInt(-1)), v) }},
		{"store by 1", func(ts *ThreadState, v Value) (Value, bool) { return aotOnly(AOTListSetSteps(ts, v, i, j, 1, other)) },
			func(ts *ThreadState, v Value) Value { return set(ts, v, slice(MakeInt(1)), other) }},
		{"del slice", func(ts *ThreadState, v Value) (Value, bool) { return aotOnly(AOTListDelSlice(ts, v, i, j)) },
			func(ts *ThreadState, v Value) Value { return del(ts, v, slice(Py_None)) }},
		{"repeat", func(ts *ThreadState, v Value) (Value, bool) { return AOTListRepeat(ts, v, i) },
			func(ts *ThreadState, v Value) Value { return PyNumber_Multiply(ts, v, ix) }},
		{"repeat in place", func(ts *ThreadState, v Value) (Value, bool) { return aotOnly(AOTListRepeatInPlace(ts, v, i)) },
			func(ts *ThreadState, v Value) Value {
				if PyNumber_InPlaceMultiply(ts, v, ix).IsNULL() {
					return NULL
				}
				return Py_None
			}},
	}
	if PyList_CheckExact(other) {
		ops = append(ops, aotListOp{"concat", func(ts *ThreadState, v Value) (Value, bool) { return AOTListConcat(ts, v, other) },
			func(ts *ThreadState, v Value) Value { return PyNumber_Add(ts, v, other) }})
	}
	return ops
}

func TestAOTListOps(t *testing.T) {
	ts := listThreadState(t)
	key := listTestKeyReady(t, ts)
	str := func(s string) Value { return PyUnicode_FromString(s) }
	many := func(n int, f func(i int64) Value) []Value {
		vs := make([]Value, n)
		for i, x := range listLCG(n, 100, int64(n)) {
			vs[i] = f(x)
		}
		return vs
	}
	lists := map[string][]Value{
		"empty": nil, "one": {MakeInt(5)}, "two": {MakeInt(5), MakeInt(1)},
		"ints":     many(40, MakeInt),
		"many":     many(2100, MakeInt),
		"floats":   append(many(20, func(i int64) Value { return MakeFloat(float64(i) / 8) }), MakeFloat(math.NaN()), MakeFloat(0), MakeFloat(math.Copysign(0, -1))),
		"numbers":  {MakeInt(3), MakeFloat(2.5), Py_True, listBig(ts, 80), MakeInt(-7), MakeFloat(3)},
		"strs":     many(30, func(i int64) Value { return str(fmt.Sprint("s", i)) }),
		"wide":     {str("é"), str("b"), str("日本"), str("a")},
		"tuples":   many(30, func(i int64) Value { return PyTuple_Pack(MakeInt(i%5), str(fmt.Sprint(i))) }),
		"mixed":    {MakeInt(1), str("a"), Py_None, MakeInt(5)},
		"nones":    {Py_None, Py_None},
		"lengths":  {PyTuple_Pack(MakeInt(1)), PyTuple_Pack(MakeInt(1), Py_None), PyTuple_Pack(MakeInt(1), MakeInt(2))},
		"unknown":  {MakeInt(5), key(1, 1), MakeInt(1)},
		"unknowns": {key(2, 1), key(1, 2)},
	}
	others := []Value{PyList_New(0).value(), listFromSlice([]Value{MakeInt(7), str("x")}).value(), PyTuple_Pack(Py_None), listFromSlice(many(50, MakeInt)).value()}
	done, left := map[string]int{}, map[string]int{}
	for name, items := range lists {
		for _, extra := range []int{0, 3} {
			// A list with room for extra items, and one without.
			list := func() Value {
				l := PyList_New(0)
				l.ObItem = append(make([]Value, 0, len(items)+extra), items...)
				l.allocated = len(items) + extra
				return l.value()
			}
			for _, x := range []Value{MakeInt(5), str("s7"), MakeFloat(5), key(1, 1)} {
				for _, ij := range [][2]int64{{0, 1}, {1, 3}, {-1, 100}, {3, 1}, {-2, -1}, {2, 2}, {100, 0}, {-100, 100}, {math.MinInt64, math.MaxInt64}} {
					if name == "many" && ij[0] == 100 {
						ij[0] = 9
					}
					for k, other := range others {
						for _, op := range aotListOps(x, ij[0], ij[1], other) {
							where := aotListCase{op.name, name, extra, x, ij, k}
							a, b := list(), list()
							before := aotStateOf(a)
							got, ok := op.fast(ts, a)
							if PyErr_Occurred(ts) != nil {
								t.Fatalf("%s: an exception is set", where)
							}
							want := op.interp(ts, b)
							raised := want.IsNULL()
							if raised {
								PyErr_Clear(ts)
							}
							if !ok {
								left[op.name]++
								if s := aotStateOf(a); !s.equal(before) && !(op.name == "sort" || op.name == "sort reversed") {
									t.Errorf("%s: not done, and the list is %v, not %v", where, s, before)
								}
								if !raised && name != "unknown" && name != "unknowns" && name != "lengths" && aotKnown(x) {
									t.Errorf("%s: not done", where)
								}
								continue
							}
							done[op.name]++
							if raised {
								t.Errorf("%s: done, and the interpreter raises", where)
								continue
							}
							if g, w := aotStateOf(a), aotStateOf(b); !g.equal(w) {
								t.Errorf("%s: the list is\n%v, want\n%v", where, g, w)
							}
							if PyList_CheckExact(got) && PyList_CheckExact(want) {
								if g, w := aotStateOf(got), aotStateOf(want); !g.equal(w) {
									t.Errorf("%s: the result is\n%v, want\n%v", where, g, w)
								}
							} else if !Is(got, want) {
								t.Errorf("%s: %s, want %s", where, reprOf(t, ts, got), reprOf(t, ts, want))
							}
						}
					}
				}
			}
		}
	}
	for _, op := range aotListOps(Py_None, 0, 0, PyList_New(0).value()) {
		if done[op.name] == 0 {
			t.Errorf("%s was never done", op.name)
		}
	}
	for _, name := range []string{"pop", "del", "remove", "index", "count", "in", "sort", "sorted"} {
		if left[name] == 0 {
			t.Errorf("%s was never left to the interpreter", name)
		}
	}
}

func TestAOTTupleOps(t *testing.T) {
	ts := listThreadState(t)
	tuples := []Value{tuple_get_empty().value(), PyTuple_Pack(MakeInt(5)), PyTuple_Pack(MakeInt(1), Py_None, MakeInt(3)),
		tupleFromSlice(setInts(1, 2, 3, 4, 5, 6, 7)).value()}
	check := func(name string, v, got Value, ok bool, want Value) {
		t.Helper()
		if want.IsNULL() {
			t.Fatalf("%s: %s", name, formatExceptionForPanic(ts))
		}
		if !ok {
			t.Errorf("%s: not done", name)
		} else if Is(want, v) != Is(got, v) || !slices.EqualFunc(asTuple(got).ObItem, asTuple(want).ObItem, Is) {
			t.Errorf("%s: %s, want %s", name, reprOf(t, ts, got), reprOf(t, ts, want))
		}
	}
	for _, v := range tuples {
		for _, i := range []int64{0, 1, -1, 3, 100, -100, math.MinInt64, math.MaxInt64} {
			for _, j := range []int64{0, 2, -1, 100, -100, math.MaxInt64, math.MinInt64} {
				for _, step := range []int64{1, 2, -1, -3} {
					got, ok := AOTTupleSlice(ts, v, i, j, step)
					check(fmt.Sprintf("%s[%d:%d:%d]", reprOf(t, ts, v), i, j, step), v, got, ok,
						PyObject_GetItem(ts, v, listSlice(MakeInt(i), MakeInt(j), MakeInt(step))))
				}
			}
		}
		for _, n := range []int64{-1, 0, 1, 3} {
			got, ok := AOTTupleRepeat(ts, v, n)
			check(fmt.Sprintf("%s * %d", reprOf(t, ts, v), n), v, got, ok, PyNumber_Multiply(ts, v, MakeInt(n)))
		}
		for _, w := range tuples {
			got, ok := AOTTupleConcat(ts, v, w)
			check(fmt.Sprintf("%s + %s", reprOf(t, ts, v), reprOf(t, ts, w)), v, got, ok, PyNumber_Add(ts, v, w))
		}
	}
}
