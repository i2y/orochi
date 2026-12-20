package vm

import (
	"math"
	"math/big"
	"strings"
	"testing"
)

// The differential tests of listobject.go run the same operations in
// CPython 3.14 (runCPython) and in orochi, through setDiff of
// setobject_test.go, and compare what they print: the repr of each result,
// or the type and message of the exception it raises. The sorts log every
// comparison their keys make, so that the tests check timsort's order of
// comparisons (runs, binary insertion, galloping, merges), not only its
// result.

// listPrelude defines, on the Python side, the key class K, whose < logs
// its comparisons and runs hook, the generator of the test data and the
// summaries of sorts.
const listPrelude = `log = []
hook = None
class K:
    __slots__ = ('v', 't')
    def __init__(self, v, t):
        self.v = v
        self.t = t
    def __lt__(self, other):
        log.append((self.v, self.t, other.v, other.t))
        if hook is not None:
            hook(self, other)
        return self.v < other.v
    def __repr__(self):
        if self.v == -99:
            raise ValueError('bad repr')
        return f'K({self.v}, {self.t})'
def lcg(n, m, seed):
    out = []
    x = seed
    for _ in range(n):
        x = (x * 1103515245 + 12345) % 2147483648
        out.append(x % m)
    return out
def checksum():
    c = 0
    for a, b, x, y in log:
        c = (c * 1000003 + a * 7 + b * 13 + x * 17 + y * 19) % (2**61 - 1)
    return c
def sortlog(vs, **kw):
    global log
    log = []
    L = [K(v, i) for i, v in enumerate(vs)]
    L.sort(**kw)
    return (len(log), checksum(), [k.t for k in L])
def sortlogkey(vs, **kw):
    global log
    log = []
    L = list(range(len(vs)))
    L.sort(key=lambda i: K(vs[i], i), **kw)
    return (len(log), checksum(), L)
def nearly_sorted():
    a = list(range(500))
    a[10], a[400] = a[400], a[10]
    a[250:260] = reversed(a[250:260])
    return a
`

// listTestKey is the key K of listPrelude: its < compares v, logs the
// comparison in listTestKeyLog and runs listTestKeyHook, as the tests cannot
// run Python code in orochi yet.
type listTestKey struct {
	Object
	v, t int64
}

var (
	listTestKeyType TypeObject
	listTestKeyLog  [][4]int64
	listTestKeyHook func(a, b Value) Value
)

func listTestKey_richcompare(ts *ThreadState, a, b Value, op int) Value {
	if op != Py_LT || !Py_IS_TYPE(b, &listTestKeyType) {
		return Py_NotImplemented
	}
	ka, kb := cast[listTestKey](a.O), cast[listTestKey](b.O)
	listTestKeyLog = append(listTestKeyLog, [4]int64{ka.v, ka.t, kb.v, kb.t})
	if listTestKeyHook != nil && listTestKeyHook(a, b).IsNULL() {
		return NULL
	}
	return PyBool_FromLong(ka.v < kb.v)
}

func listTestKey_repr(ts *ThreadState, self Value) Value {
	k := cast[listTestKey](self.O)
	if k.v == -99 {
		PyErr_SetString(ts, PyExc_ValueError, "bad repr")
		return NULL
	}
	return PyUnicode_FromFormat(ts, "K(%d, %d)", k.v, k.t)
}

func init() {
	listTestKeyType = TypeObject{
		TpName:        "K",
		TpBasicsize:   32,
		TpRepr:        listTestKey_repr,
		TpFlags:       Py_TPFLAGS_DEFAULT,
		TpRichcompare: listTestKey_richcompare,
		layout:        layoutOf[listTestKey](0),
	}
}

// listTestKeyReady readies the type of the keys K, and returns K(v, t).
func listTestKeyReady(t *testing.T, ts *ThreadState) func(v, tag int64) Value {
	t.Helper()
	if listTestKeyType.TpFlags&Py_TPFLAGS_READY == 0 && PyType_Ready(ts, &listTestKeyType) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	listTestKeyHook = nil
	t.Cleanup(func() { listTestKeyHook = nil })
	return func(v, tag int64) Value {
		return valueOf(&listTestKey{Object: Object{ObType: &listTestKeyType}, v: v, t: tag})
	}
}

// listThreadState returns a new thread state whose interpreter has the
// builtins module, which the iterators' __reduce__ reads (iter, reversed).
func listThreadState(t *testing.T) *ThreadState {
	t.Helper()
	ts := newTestThreadState(t)
	mod := _PyBuiltin_Init(ts)
	if mod.IsNULL() {
		t.Fatalf("_PyBuiltin_Init: %s", formatExceptionForPanic(ts))
	}
	ts.interp.builtins = _PyModule_GetDict(mod)
	return ts
}

// listLCG is lcg(n, m, seed) of listPrelude.
func listLCG(n int, m, seed int64) []int64 {
	out := make([]int64, n)
	x := seed
	for i := range out {
		x = (x*1103515245 + 12345) % 2147483648
		out[i] = x % m
	}
	return out
}

// listInt64s returns the ints xs.
func listInt64s(xs []int64) []Value {
	return setInts(xs...)
}

// listRange is list(range(start, stop, step)) as int64s.
func listRange(start, stop, step int64) []int64 {
	var out []int64
	if step > 0 {
		for i := start; i < stop; i += step {
			out = append(out, i)
		}
	} else {
		for i := start; i > stop; i += step {
			out = append(out, i)
		}
	}
	return out
}

// listRepeat is [v] * n as int64s.
func listRepeat(v int64, n int) []int64 {
	out := make([]int64, n)
	for i := range out {
		out[i] = v
	}
	return out
}

// listConcat concatenates the int64 slices.
func listConcat(parts ...[]int64) []int64 {
	var out []int64
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// listNearlySorted is nearly_sorted() of listPrelude.
func listNearlySorted() []int64 {
	a := listRange(0, 500, 1)
	a[10], a[400] = a[400], a[10]
	for i, j := 250, 259; i < j; i, j = i+1, j-1 {
		a[i], a[j] = a[j], a[i]
	}
	return a
}

// listLogChecksum is checksum() of listPrelude, over listTestKeyLog.
func listLogChecksum() Value {
	mod := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 61), big.NewInt(1))
	c := new(big.Int)
	for _, e := range listTestKeyLog {
		c.Mul(c, big.NewInt(1000003))
		c.Add(c, big.NewInt(e[0]*7+e[1]*13+e[2]*17+e[3]*19))
		c.Mod(c, mod)
	}
	return MakeInt(c.Int64())
}

// listCallKw is obj.name(*args, **dict(zip(names, values))).
func listCallKw(ts *ThreadState, obj Value, name string, args []Value, names []string, values ...Value) Value {
	if obj.IsNULL() {
		return NULL
	}
	meth := PyObject_GetAttr(ts, obj, internedValue(ts, name))
	if meth.IsNULL() {
		return NULL
	}
	var kwnames *TupleObject
	if len(names) > 0 {
		ks := make([]Value, len(names))
		for i, n := range names {
			ks[i] = internedValue(ts, n)
		}
		kwnames = tupleFromSlice(ks)
	}
	all := append(append([]Value(nil), args...), values...)
	return PyObject_Vectorcall(ts, meth, all, kwnames)
}

// listFunc returns a built-in function that calls f with its argument.
func listFunc(name string, f func(arg Value) Value) Value {
	def := &PyMethodDef{MlName: name, MlFlags: METH_O,
		MlMeth: methO(func(ts *ThreadState, self, arg Value) Value { return f(arg) })}
	return PyCFunction_NewEx(def, NULL, NULL)
}

// listNext is next(it, 'done').
func listNext(ts *ThreadState, it Value) Value {
	if it.IsNULL() {
		return NULL
	}
	v := PyIter_Next(ts, it)
	if v.IsNULL() && PyErr_Occurred(ts) == nil {
		return PyUnicode_FromString("done")
	}
	return v
}

// listNone turns the status of a C API call (0, or -1 with an exception
// set) into None or NULL.
func listNone(r int) Value {
	if r < 0 {
		return NULL
	}
	return Py_None
}

// listSlice is slice(start, stop, step); NULL stands for None.
func listSlice(start, stop, step Value) Value {
	none := func(v Value) Value {
		if v.IsNULL() {
			return Py_None
		}
		return v
	}
	return PySlice_New(none(start), none(stop), none(step))
}

// listBig is 2**e.
func listBig(ts *ThreadState, e int64) Value {
	return PyNumber_Lshift(ts, MakeInt(1), MakeInt(e))
}

// listNeg is -v.
func listNeg(ts *ThreadState, v Value) Value {
	return PyNumber_Negative(ts, v)
}

func TestListSortComparisons(t *testing.T) {
	ts := listThreadState(t)
	k := listTestKeyReady(t, ts)
	sortlog := func(vs []int64, names []string, values ...Value) Value {
		listTestKeyLog = nil
		items := make([]Value, len(vs))
		for i, v := range vs {
			items[i] = k(v, int64(i))
		}
		l := listFromSlice(items).value()
		if listCallKw(ts, l, "sort", nil, names, values...).IsNULL() {
			return NULL
		}
		tags := make([]Value, len(vs))
		for i, it := range asList(l).ObItem {
			tags[i] = MakeInt(cast[listTestKey](it.O).t)
		}
		return PyTuple_Pack(MakeInt(int64(len(listTestKeyLog))), listLogChecksum(), setList(tags...))
	}
	sortlogkey := func(vs []int64, names []string, values ...Value) Value {
		listTestKeyLog = nil
		key := listFunc("key", func(arg Value) Value {
			i, _ := longValue(arg)
			return k(vs[i], i)
		})
		items := make([]Value, len(vs))
		for i := range vs {
			items[i] = MakeInt(int64(i))
		}
		l := listFromSlice(items).value()
		if listCallKw(ts, l, "sort", nil, append([]string{"key"}, names...),
			append([]Value{key}, values...)...).IsNULL() {
			return NULL
		}
		return PyTuple_Pack(MakeInt(int64(len(listTestKeyLog))), listLogChecksum(), l)
	}
	rev := []string{"reverse"}
	setDiff(t, ts, listPrelude, []setCase{
		{`sortlog([])`, func() Value { return sortlog(nil, nil) }},
		{`sortlog([5])`, func() Value { return sortlog([]int64{5}, nil) }},
		{`sortlog(lcg(20, 100, 1))`, func() Value { return sortlog(listLCG(20, 100, 1), nil) }},
		{`sortlog(lcg(64, 10, 2))`, func() Value { return sortlog(listLCG(64, 10, 2), nil) }},
		{`sortlog(lcg(65, 10, 2))`, func() Value { return sortlog(listLCG(65, 10, 2), nil) }},
		{`sortlog(lcg(300, 50, 3))`, func() Value { return sortlog(listLCG(300, 50, 3), nil) }},
		{`sortlog(lcg(2000, 2000, 4))`, func() Value { return sortlog(listLCG(2000, 2000, 4), nil) }},
		{`sortlog(lcg(1000, 5, 5))`, func() Value { return sortlog(listLCG(1000, 5, 5), nil) }},
		{`sortlog(lcg(5000, 1000000, 7))`, func() Value { return sortlog(listLCG(5000, 1000000, 7), nil) }},
		{`sortlog(list(range(300, 0, -1)))`, func() Value { return sortlog(listRange(300, 0, -1), nil) }},
		{`sortlog([3]*50 + [2]*50 + [1]*50)`, func() Value {
			return sortlog(listConcat(listRepeat(3, 50), listRepeat(2, 50), listRepeat(1, 50)), nil)
		}},
		{`sortlog(list(range(0, 600, 2)) + list(range(1, 600, 2)))`, func() Value {
			return sortlog(listConcat(listRange(0, 600, 2), listRange(1, 600, 2)), nil)
		}},
		{`sortlog(list(range(300, 900)) + list(range(0, 300)))`, func() Value {
			return sortlog(listConcat(listRange(300, 900, 1), listRange(0, 300, 1)), nil)
		}},
		{`sortlog(list(range(1000)) + list(range(500, 600)))`, func() Value {
			return sortlog(listConcat(listRange(0, 1000, 1), listRange(500, 600, 1)), nil)
		}},
		{`sortlog(list(range(100)) * 8)`, func() Value {
			var vs []int64
			for range 8 {
				vs = append(vs, listRange(0, 100, 1)...)
			}
			return sortlog(vs, nil)
		}},
		{`sortlog(nearly_sorted())`, func() Value { return sortlog(listNearlySorted(), nil) }},
		{`sortlog([5, 5, 4, 4, 4, 3, 3, 2, 2, 2, 1, 6, 7, 7, 0])`, func() Value {
			return sortlog([]int64{5, 5, 4, 4, 4, 3, 3, 2, 2, 2, 1, 6, 7, 7, 0}, nil)
		}},
		{`sortlog([2, 2, 2, 1, 0, 9, 8])`, func() Value { return sortlog([]int64{2, 2, 2, 1, 0, 9, 8}, nil) }},
		{`sortlog([1, 2, 2, 2, 1, 5, 4])`, func() Value { return sortlog([]int64{1, 2, 2, 2, 1, 5, 4}, nil) }},
		{`sortlog([3, 2, 3, 4, 1])`, func() Value { return sortlog([]int64{3, 2, 3, 4, 1}, nil) }},
		{`sortlog(lcg(300, 50, 3), reverse=True)`, func() Value {
			return sortlog(listLCG(300, 50, 3), rev, Py_True)
		}},
		{`sortlog(lcg(2000, 2000, 4), reverse=True)`, func() Value {
			return sortlog(listLCG(2000, 2000, 4), rev, Py_True)
		}},
		{`sortlog([3]*50 + [2]*50 + [1]*50, reverse=1)`, func() Value {
			return sortlog(listConcat(listRepeat(3, 50), listRepeat(2, 50), listRepeat(1, 50)), rev, MakeInt(1))
		}},
		{`sortlog(lcg(30, 5, 6), reverse=0)`, func() Value { return sortlog(listLCG(30, 5, 6), rev, MakeInt(0)) }},
		{`sortlogkey(lcg(20, 100, 1))`, func() Value { return sortlogkey(listLCG(20, 100, 1), nil) }},
		{`sortlogkey(lcg(100, 30, 6))`, func() Value { return sortlogkey(listLCG(100, 30, 6), nil) }},
		{`sortlogkey(lcg(127, 30, 6))`, func() Value { return sortlogkey(listLCG(127, 30, 6), nil) }},
		{`sortlogkey(lcg(128, 30, 6))`, func() Value { return sortlogkey(listLCG(128, 30, 6), nil) }},
		{`sortlogkey(lcg(2000, 2000, 4))`, func() Value { return sortlogkey(listLCG(2000, 2000, 4), nil) }},
		{`sortlogkey(lcg(1000, 5, 5))`, func() Value { return sortlogkey(listLCG(1000, 5, 5), nil) }},
		{`sortlogkey(list(range(300, 900)) + list(range(0, 300)))`, func() Value {
			return sortlogkey(listConcat(listRange(300, 900, 1), listRange(0, 300, 1)), nil)
		}},
		{`sortlogkey(lcg(300, 50, 3), reverse=True)`, func() Value {
			return sortlogkey(listLCG(300, 50, 3), rev, Py_True)
		}},
	})
}

func TestListSortTypes(t *testing.T) {
	ts := listThreadState(t)
	sorted := func(items ...Value) Value {
		l := setList(items...)
		if setCall(ts, l, "sort").IsNULL() {
			return NULL
		}
		return l
	}
	var a Value
	assign := func(items ...Value) func() Value {
		return func() Value {
			a = setList(items...)
			return Py_None
		}
	}
	sortA := func() Value { return setCall(ts, a, "sort") }
	str := PyUnicode_FromString
	nan := MakeFloat(math.NaN())
	big70 := listBig(ts, 70)
	big65 := listBig(ts, 65)
	setDiff(t, ts, listPrelude+"nan = float('nan')\n", []setCase{
		{`sorted(lcg(300, 1000, 11))`, func() Value { return sorted(listInt64s(listLCG(300, 1000, 11))...) }},
		{`sorted([2**70, -5, 3, -2**65, 0, 2**30, -2**30, 2**30 - 1, 1 - 2**30])`, func() Value {
			return sorted(big70, MakeInt(-5), MakeInt(3), listNeg(ts, big65), MakeInt(0),
				MakeInt(1<<30), MakeInt(-1<<30), MakeInt(1<<30-1), MakeInt(1-1<<30))
		}},
		{`sorted([x * 1.5 - 100 for x in lcg(100, 200, 12)])`, func() Value {
			var items []Value
			for _, x := range listLCG(100, 200, 12) {
				items = append(items, MakeFloat(float64(x)*1.5-100))
			}
			return sorted(items...)
		}},
		{`sorted([3.0, nan, 1.0, nan, 2.0, 0.5, -0.0, 0.0, -1.5, nan, 7.25])`, func() Value {
			return sorted(MakeFloat(3), nan, MakeFloat(1), nan, MakeFloat(2), MakeFloat(0.5),
				MakeFloat(math.Copysign(0, -1)), MakeFloat(0), MakeFloat(-1.5), nan, MakeFloat(7.25))
		}},
		{`sorted(['b', 'a', '\xe9', 'ab', '', 'B', 'aa', 'a\x00', '\xff', 'ba'])`, func() Value {
			return sorted(str("b"), str("a"), str("é"), str("ab"), str(""), str("B"), str("aa"),
				str("a\x00"), str("ÿ"), str("ba"))
		}},
		{`sorted(['中', 'a', '€', 'z', '\U0001F600', '\xe9'])`, func() Value {
			return sorted(str("中"), str("a"), str("€"), str("z"), str("\U0001F600"), str("é"))
		}},
		{`sorted([(2, 'b'), (1, 'z'), (2, 'a'), (1, 'a', 0), (1, 'a'), (2,)])`, func() Value {
			return sorted(PyTuple_Pack(MakeInt(2), str("b")), PyTuple_Pack(MakeInt(1), str("z")),
				PyTuple_Pack(MakeInt(2), str("a")), PyTuple_Pack(MakeInt(1), str("a"), MakeInt(0)),
				PyTuple_Pack(MakeInt(1), str("a")), PyTuple_Pack(MakeInt(2)))
		}},
		{`sorted([('b', 2), ('a', 3), ('b', 1), ('a', 1)])`, func() Value {
			return sorted(PyTuple_Pack(str("b"), MakeInt(2)), PyTuple_Pack(str("a"), MakeInt(3)),
				PyTuple_Pack(str("b"), MakeInt(1)), PyTuple_Pack(str("a"), MakeInt(1)))
		}},
		{`sorted([((1, 2), 3), ((1, 1), 4), ((0, 9), 1), ((1, 1), 2)])`, func() Value {
			return sorted(PyTuple_Pack(PyTuple_Pack(MakeInt(1), MakeInt(2)), MakeInt(3)),
				PyTuple_Pack(PyTuple_Pack(MakeInt(1), MakeInt(1)), MakeInt(4)),
				PyTuple_Pack(PyTuple_Pack(MakeInt(0), MakeInt(9)), MakeInt(1)),
				PyTuple_Pack(PyTuple_Pack(MakeInt(1), MakeInt(1)), MakeInt(2)))
		}},
		{`sorted([(1.5, 'x'), (0.5, 'y'), (1.5, 'a')])`, func() Value {
			return sorted(PyTuple_Pack(MakeFloat(1.5), str("x")), PyTuple_Pack(MakeFloat(0.5), str("y")),
				PyTuple_Pack(MakeFloat(1.5), str("a")))
		}},
		{`sorted([(2**70, 1), (3, 2), (2**70, 0)])`, func() Value {
			return sorted(PyTuple_Pack(big70, MakeInt(1)), PyTuple_Pack(MakeInt(3), MakeInt(2)),
				PyTuple_Pack(big70, MakeInt(0)))
		}},
		{`sorted([(1, 2), (), (0,), (1,)])`, func() Value {
			return sorted(PyTuple_Pack(MakeInt(1), MakeInt(2)), PyTuple_Pack(), PyTuple_Pack(MakeInt(0)),
				PyTuple_Pack(MakeInt(1)))
		}},
		{`sorted([1, 0.5, 2, 1.5, True, 0, False])`, func() Value {
			return sorted(MakeInt(1), MakeFloat(0.5), MakeInt(2), MakeFloat(1.5), Py_True, MakeInt(0), Py_False)
		}},
		{`sorted([[2, 1], [1, 3], [1], [2, 0]])`, func() Value {
			return sorted(setList(setInts(2, 1)...), setList(setInts(1, 3)...), setList(setInts(1)...),
				setList(setInts(2, 0)...))
		}},
		{`do("a = [1, 'a', 2]")`, assign(MakeInt(1), str("a"), MakeInt(2))},
		{`a.sort()`, sortA},
		{`a`, func() Value { return a }},
		{`do("a = [3, 1, None, 2]")`, assign(MakeInt(3), MakeInt(1), Py_None, MakeInt(2))},
		{`a.sort()`, sortA},
		{`a`, func() Value { return a }},
		{`do("a = [(1, 'a'), (1, 2)]")`, assign(PyTuple_Pack(MakeInt(1), str("a")), PyTuple_Pack(MakeInt(1), MakeInt(2)))},
		{`a.sort()`, sortA},
		{`do("a = [5, 4, 3, 2, 1, 2.5, 'x', 0]")`, assign(MakeInt(5), MakeInt(4), MakeInt(3), MakeInt(2), MakeInt(1),
			MakeFloat(2.5), str("x"), MakeInt(0))},
		{`a.sort()`, sortA},
		{`a`, func() Value { return a }},
		{`do("a = [5, 4, 3, 2, 1, 2.5, 'x', 0]")`, assign(MakeInt(5), MakeInt(4), MakeInt(3), MakeInt(2), MakeInt(1),
			MakeFloat(2.5), str("x"), MakeInt(0))},
		{`a.sort(reverse=True)`, func() Value { return listCallKw(ts, a, "sort", nil, []string{"reverse"}, Py_True) }},
		{`a`, func() Value { return a }},
		{`[].sort(1)`, func() Value { return setCall(ts, setList(), "sort", MakeInt(1)) }},
		{`[].sort(foo=1)`, func() Value { return listCallKw(ts, setList(), "sort", nil, []string{"foo"}, MakeInt(1)) }},
		{`[].sort(key=None, reverse=False)`, func() Value {
			return listCallKw(ts, setList(), "sort", nil, []string{"key", "reverse"}, Py_None, Py_False)
		}},
		{`[2, 1].sort(key=None, key2=1)`, func() Value {
			return listCallKw(ts, setList(setInts(2, 1)...), "sort", nil, []string{"key", "key2"}, Py_None, MakeInt(1))
		}},
		{`do("a = [1, 3, 2]")`, assign(setInts(1, 3, 2)...)},
		{`a.sort(reverse=[1])`, func() Value {
			return listCallKw(ts, a, "sort", nil, []string{"reverse"}, setList(MakeInt(1)))
		}},
		{`a`, func() Value { return a }},
		{`a.sort(key=3)`, func() Value { return listCallKw(ts, a, "sort", nil, []string{"key"}, MakeInt(3)) }},
		{`do("a = [1]")`, assign(MakeInt(1))},
		{`a.sort(key=3)`, func() Value { return listCallKw(ts, a, "sort", nil, []string{"key"}, MakeInt(3)) }},
		{`do("a = []")`, assign()},
		{`a.sort(key=3)`, func() Value { return listCallKw(ts, a, "sort", nil, []string{"key"}, MakeInt(3)) }},
	})
}

func TestListSortMutation(t *testing.T) {
	ts := listThreadState(t)
	k := listTestKeyReady(t, ts)
	var L Value
	assign := func(items ...Value) func() Value {
		return func() Value {
			L = setList(items...)
			return Py_None
		}
	}
	keys := func(vs []int64) Value {
		items := make([]Value, len(vs))
		for i, v := range vs {
			items[i] = k(v, int64(i))
		}
		return setList(items...)
	}
	tags := func() Value {
		var out []Value
		for _, it := range asList(L).ObItem {
			out = append(out, MakeInt(cast[listTestKey](it.O).t))
		}
		return setList(out...)
	}
	grow := func(a, b Value) Value {
		listTestKeyHook = nil
		return setCall(ts, L, "append", k(0, -1))
	}
	clear_ := func(a, b Value) Value {
		listTestKeyHook = nil
		return setCall(ts, L, "clear")
	}
	n := 0
	boomAt := func(at int) func(a, b Value) Value {
		return func(a, b Value) Value {
			n++
			if n == at {
				PyErr_SetString(ts, PyExc_ValueError, "boom")
				return NULL
			}
			return Py_None
		}
	}
	var seen []Value
	peek := func(a, b Value) Value {
		r := PyObject_Repr(ts, L)
		if r.IsNULL() {
			return NULL
		}
		seen = append(seen, PyTuple_Pack(MakeInt(int64(PyObject_Size(ts, L))), r))
		return Py_None
	}
	with := func(vs []int64, hook func(a, b Value) Value) func() Value {
		return func() Value {
			L = keys(vs)
			n = 0
			listTestKeyHook = hook
			return Py_None
		}
	}
	badkey := listFunc("badkey", func(x Value) Value {
		if v, _ := longValue(x); v == 1 {
			PyErr_SetString(ts, PyExc_ValueError, "bad key")
			return NULL
		}
		return x
	})
	growkey := listFunc("growkey", func(x Value) Value {
		if setCall(ts, L, "append", x).IsNULL() {
			return NULL
		}
		return x
	})
	var szs []Value
	sizekey := listFunc("sizekey", func(x Value) Value {
		sz := setCall(ts, L, "__sizeof__")
		if sz.IsNULL() {
			return NULL
		}
		szs = append(szs, sz)
		return x
	})
	initkey := listFunc("initkey", func(x Value) Value {
		if setCall(ts, L, "__init__", setList(setInts(7, 8)...)).IsNULL() {
			return NULL
		}
		return x
	})
	keyBoomAt := func(at int) Value {
		return listFunc("kboom", func(x Value) Value {
			n++
			if n == at {
				PyErr_SetString(ts, PyExc_ValueError, "boom")
				return NULL
			}
			v, _ := longValue(x)
			return k(v%13, v)
		})
	}
	src := listPrelude + `def grow(a, b):
    global hook
    hook = None
    L.append(K(0, -1))
def clear_(a, b):
    global hook
    hook = None
    L.clear()
n = 0
def boom_at(k):
    def f(a, b):
        global n
        n += 1
        if n == k:
            raise ValueError('boom')
    return f
seen = []
def peek(a, b):
    seen.append((len(L), repr(L)))
def with_(vs, h):
    global L, n, hook
    L = [K(v, i) for i, v in enumerate(vs)]
    n = 0
    hook = h
def tags():
    return [k.t for k in L]
def badkey(x):
    if x == 1:
        raise ValueError('bad key')
    return x
def growkey(x):
    L.append(x)
    return x
szs = []
def sizekey(x):
    szs.append(L.__sizeof__())
    return x
def initkey(x):
    L.__init__([7, 8])
    return x
def key_boom_at(k):
    def f(x):
        global n
        n += 1
        if n == k:
            raise ValueError('boom')
        return K(x % 13, x)
    return f
`
	setDiff(t, ts, src, []setCase{
		{`with_(lcg(40, 7, 8), grow)`, with(listLCG(40, 7, 8), grow)},
		{`L.sort()`, func() Value { return setCall(ts, L, "sort") }},
		{`tags()`, tags},
		{`with_(lcg(40, 7, 8), clear_)`, with(listLCG(40, 7, 8), clear_)},
		{`L.sort()`, func() Value { return setCall(ts, L, "sort") }},
		{`tags()`, tags},
		{`with_(lcg(300, 50, 9), boom_at(1))`, with(listLCG(300, 50, 9), boomAt(1))},
		{`L.sort()`, func() Value { return setCall(ts, L, "sort") }},
		{`tags()`, tags},
		{`with_(lcg(300, 50, 9), boom_at(37))`, with(listLCG(300, 50, 9), boomAt(37))},
		{`L.sort()`, func() Value { return setCall(ts, L, "sort") }},
		{`tags()`, tags},
		{`with_(lcg(300, 50, 9), boom_at(500))`, with(listLCG(300, 50, 9), boomAt(500))},
		{`L.sort()`, func() Value { return setCall(ts, L, "sort") }},
		{`tags()`, tags},
		{`with_(lcg(300, 50, 9), boom_at(2000))`, with(listLCG(300, 50, 9), boomAt(2000))},
		{`L.sort(reverse=True)`, func() Value { return listCallKw(ts, L, "sort", nil, []string{"reverse"}, Py_True) }},
		{`tags()`, tags},
		{`with_(list(range(1000)) + list(range(500, 600)), boom_at(150))`, with(
			listConcat(listRange(0, 1000, 1), listRange(500, 600, 1)), boomAt(150))},
		{`L.sort()`, func() Value { return setCall(ts, L, "sort") }},
		{`tags()`, tags},
		{`with_(list(range(0, 600, 2)) + list(range(1, 600, 2)), boom_at(400))`, with(
			listConcat(listRange(0, 600, 2), listRange(1, 600, 2)), boomAt(400))},
		{`L.sort()`, func() Value { return setCall(ts, L, "sort") }},
		{`tags()`, tags},
		{`with_([3, 1, 2], peek)`, with([]int64{3, 1, 2}, peek)},
		{`L.sort()`, func() Value { return setCall(ts, L, "sort") }},
		{`seen`, func() Value { return setList(seen...) }},
		{`with_([], None)`, with(nil, nil)},
		{`do("L = [3, 0, 1, 2]")`, assign(setInts(3, 0, 1, 2)...)},
		{`L.sort(key=badkey)`, func() Value { return listCallKw(ts, L, "sort", nil, []string{"key"}, badkey) }},
		{`L`, func() Value { return L }},
		{`do("L = [3, 0, 2]")`, assign(setInts(3, 0, 2)...)},
		{`L.sort(key=growkey)`, func() Value { return listCallKw(ts, L, "sort", nil, []string{"key"}, growkey) }},
		{`L`, func() Value { return L }},
		{`do("L = list((3, 0, 2))")`, func() Value {
			L = setNew(ts, &PyList_Type, PyTuple_Pack(setInts(3, 0, 2)...))
			if L.IsNULL() {
				return NULL
			}
			return Py_None
		}},
		{`L.__sizeof__()`, func() Value { return setCall(ts, L, "__sizeof__") }},
		{`L.sort(key=growkey)`, func() Value { return listCallKw(ts, L, "sort", nil, []string{"key"}, growkey) }},
		{`(L, L.__sizeof__())`, func() Value { return PyTuple_Pack(L, setCall(ts, L, "__sizeof__")) }},
		{`L.append(1)`, func() Value { return setCall(ts, L, "append", MakeInt(1)) }},
		{`(L, L.__sizeof__())`, func() Value { return PyTuple_Pack(L, setCall(ts, L, "__sizeof__")) }},
		{`do("L = [3, 0, 2]")`, assign(setInts(3, 0, 2)...)},
		{`L.sort(key=sizekey)`, func() Value { return listCallKw(ts, L, "sort", nil, []string{"key"}, sizekey) }},
		{`szs`, func() Value { return setList(szs...) }},
		{`L`, func() Value { return L }},
		{`do("L = [3, 0, 2]")`, assign(setInts(3, 0, 2)...)},
		{`L.sort(key=initkey)`, func() Value { return listCallKw(ts, L, "sort", nil, []string{"key"}, initkey) }},
		{`L`, func() Value { return L }},
		{`do("L = list(range(300)); n = 0")`, func() Value {
			n = 0
			return assign(setRange(0, 300, 1)...)()
		}},
		{`L.sort(key=key_boom_at(150))`, func() Value {
			return listCallKw(ts, L, "sort", nil, []string{"key"}, keyBoomAt(150))
		}},
		{`L == list(range(300))`, func() Value { return setCompare(ts, L, setList(setRange(0, 300, 1)...), Py_EQ) }},
		{`do("L = lcg(200, 1000, 10); n = -10000")`, func() Value {
			n = -10000
			return assign(listInt64s(listLCG(200, 1000, 10))...)()
		}},
		{`L.sort(key=key_boom_at(0))`, func() Value {
			return listCallKw(ts, L, "sort", nil, []string{"key"}, keyBoomAt(0))
		}},
		{`L`, func() Value { return L }},
		{`do("L = lcg(200, 1000, 10); n = -10000")`, func() Value {
			n = -10000
			return assign(listInt64s(listLCG(200, 1000, 10))...)()
		}},
		{`L.sort(key=key_boom_at(0), reverse=True)`, func() Value {
			return listCallKw(ts, L, "sort", nil, []string{"key", "reverse"}, keyBoomAt(0), Py_True)
		}},
		{`L`, func() Value { return L }},
	})
}

func TestListSubscript(t *testing.T) {
	ts := listThreadState(t)
	a := setList(setRange(0, 10, 1)...)
	get := func(key Value) Value {
		if key.IsNULL() {
			return NULL
		}
		return PyObject_GetItem(ts, a, key)
	}
	sl := listSlice
	i := MakeInt
	big := listBig(ts, 100)
	nbig := listNeg(ts, big)
	setDiff315(t, ts, "a = list(range(10))\n", []setCase{
		{`a[3]`, func() Value { return get(i(3)) }},
		{`a[-1]`, func() Value { return get(i(-1)) }},
		{`a[-10]`, func() Value { return get(i(-10)) }},
		{`a[10]`, func() Value { return get(i(10)) }},
		{`a[-11]`, func() Value { return get(i(-11)) }},
		{`a[True]`, func() Value { return get(Py_True) }},
		{`a[2**100]`, func() Value { return get(big) }},
		{`a['x']`, func() Value { return get(PyUnicode_FromString("x")) }},
		{`a[1.0]`, func() Value { return get(MakeFloat(1)) }},
		{`a[2:5]`, func() Value { return get(sl(i(2), i(5), NULL)) }},
		{`a[:]`, func() Value { return get(sl(NULL, NULL, NULL)) }},
		{`a[:] is a`, func() Value { return setIs(get(sl(NULL, NULL, NULL)), a) }},
		{`a[::2]`, func() Value { return get(sl(NULL, NULL, i(2))) }},
		{`a[1::3]`, func() Value { return get(sl(i(1), NULL, i(3))) }},
		{`a[::-1]`, func() Value { return get(sl(NULL, NULL, i(-1))) }},
		{`a[7:2:-2]`, func() Value { return get(sl(i(7), i(2), i(-2))) }},
		{`a[-3:]`, func() Value { return get(sl(i(-3), NULL, NULL)) }},
		{`a[:-3]`, func() Value { return get(sl(NULL, i(-3), NULL)) }},
		{`a[5:2]`, func() Value { return get(sl(i(5), i(2), NULL)) }},
		{`a[-100:100]`, func() Value { return get(sl(i(-100), i(100), NULL)) }},
		{`a[::0]`, func() Value { return get(sl(NULL, NULL, i(0))) }},
		{`a[2**100:]`, func() Value { return get(sl(big, NULL, NULL)) }},
		{`a[:-2**100]`, func() Value { return get(sl(NULL, nbig, NULL)) }},
		{`a[::2**100]`, func() Value { return get(sl(NULL, NULL, big)) }},
		{`a[::-2**100]`, func() Value { return get(sl(NULL, NULL, nbig)) }},
		{`a[-2**100:2**100:3]`, func() Value { return get(sl(nbig, big, i(3))) }},
		{`a[None:None:-1]`, func() Value { return get(sl(Py_None, Py_None, i(-1))) }},
		{`a['a':]`, func() Value { return get(sl(PyUnicode_FromString("a"), NULL, NULL)) }},
		{`a[8:100:3]`, func() Value { return get(sl(i(8), i(100), i(3))) }},
		{`a.__getitem__(slice(1, 3))`, func() Value { return setCall(ts, a, "__getitem__", sl(i(1), i(3), NULL)) }},
		{`a.__getitem__(4)`, func() Value { return setCall(ts, a, "__getitem__", i(4)) }},
		{`a.__getitem__()`, func() Value { return setCall(ts, a, "__getitem__") }},
		{`[][0:0]`, func() Value { return PyObject_GetItem(ts, setList(), sl(i(0), i(0), NULL)) }},
		{`[][0]`, func() Value { return PyObject_GetItem(ts, setList(), i(0)) }},
	})
}

func TestListAssSubscript(t *testing.T) {
	ts := listThreadState(t)
	var a, b Value
	reset := func() Value {
		a = setList(setRange(0, 10, 1)...)
		return Py_None
	}
	set := func(key, v Value) Value {
		if key.IsNULL() || v.IsNULL() {
			return NULL
		}
		return listNone(PyObject_SetItem(ts, a, key, v))
	}
	del := func(key Value) Value {
		if key.IsNULL() {
			return NULL
		}
		return listNone(PyObject_DelItem(ts, a, key))
	}
	sl := listSlice
	i := MakeInt
	str := PyUnicode_FromString
	pa := func() Value { return a }
	setDiff(t, ts, "def reset():\n    global a\n    a = list(range(10))\n", []setCase{
		{`reset()`, reset},
		{`do("a[2:4] = [9, 9, 9]")`, func() Value { return set(sl(i(2), i(4), NULL), setList(setInts(9, 9, 9)...)) }},
		{`a`, pa},
		{`do("a[1:1] = 'xy'")`, func() Value { return set(sl(i(1), i(1), NULL), str("xy")) }},
		{`a`, pa},
		{`do("a[:] = a")`, func() Value { return set(sl(NULL, NULL, NULL), a) }},
		{`a`, pa},
		{`do("a[1:3] = a")`, func() Value { return set(sl(i(1), i(3), NULL), a) }},
		{`a`, pa},
		{`reset()`, reset},
		{`do("a[::-1] = a")`, func() Value { return set(sl(NULL, NULL, i(-1)), a) }},
		{`a`, pa},
		{`do("a[::2] = [1, 2]")`, func() Value { return set(sl(NULL, NULL, i(2)), setList(setInts(1, 2)...)) }},
		{`do("a[::2] = 5")`, func() Value { return set(sl(NULL, NULL, i(2)), i(5)) }},
		{`do("a[1:2] = 5")`, func() Value { return set(sl(i(1), i(2), NULL), i(5)) }},
		{`do("a[::2] = 'abcde'")`, func() Value { return set(sl(NULL, NULL, i(2)), str("abcde")) }},
		{`a`, pa},
		{`do("a[5:2] = [7]")`, func() Value { return set(sl(i(5), i(2), NULL), setList(i(7))) }},
		{`a`, pa},
		{`do("a[20:30] = [1, 2]")`, func() Value { return set(sl(i(20), i(30), NULL), setList(setInts(1, 2)...)) }},
		{`a`, pa},
		{`do("a[-3:] = []")`, func() Value { return set(sl(i(-3), NULL, NULL), setList()) }},
		{`a`, pa},
		{`reset()`, reset},
		{`do("a[::-3] = 'abcd'")`, func() Value { return set(sl(NULL, NULL, i(-3)), str("abcd")) }},
		{`a`, pa},
		{`do("a[2:8:2] = []")`, func() Value { return set(sl(i(2), i(8), i(2)), setList()) }},
		{`do("a[8:2:2] = []")`, func() Value { return set(sl(i(8), i(2), i(2)), setList()) }},
		{`a`, pa},
		{`do("a[::1] = [5, 6]")`, func() Value { return set(sl(NULL, NULL, i(1)), setList(setInts(5, 6)...)) }},
		{`a`, pa},
		{`do("a[1:3] = iter('pqr')")`, func() Value { return set(sl(i(1), i(3), NULL), PyObject_GetIter(ts, str("pqr"))) }},
		{`a`, pa},
		{`do("a[0:0] = (1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12)")`, func() Value {
			return set(sl(i(0), i(0), NULL), PyTuple_Pack(setRange(1, 13, 1)...))
		}},
		{`a`, pa},
		{`do("a[0:12] = ()")`, func() Value { return set(sl(i(0), i(12), NULL), PyTuple_Pack()) }},
		{`a`, pa},
		{`reset()`, reset},
		{`do("del a[::3]")`, func() Value { return del(sl(NULL, NULL, i(3))) }},
		{`a`, pa},
		{`reset()`, reset},
		{`do("del a[::-2]")`, func() Value { return del(sl(NULL, NULL, i(-2))) }},
		{`a`, pa},
		{`reset()`, reset},
		{`do("del a[1:8:3]")`, func() Value { return del(sl(i(1), i(8), i(3))) }},
		{`a`, pa},
		{`reset()`, reset},
		{`do("del a[8:1:-3]")`, func() Value { return del(sl(i(8), i(1), i(-3))) }},
		{`a`, pa},
		{`do("del a[5:2]")`, func() Value { return del(sl(i(5), i(2), NULL)) }},
		{`a`, pa},
		{`do("del a[5:2:-1]")`, func() Value { return del(sl(i(5), i(2), i(-1))) }},
		{`a`, pa},
		{`do("del a[-2:]")`, func() Value { return del(sl(i(-2), NULL, NULL)) }},
		{`a`, pa},
		{`do("del a[::0]")`, func() Value { return del(sl(NULL, NULL, i(0))) }},
		{`do("del a[:]")`, func() Value { return del(sl(NULL, NULL, NULL)) }},
		{`a`, pa},
		{`reset()`, reset},
		{`do("a[3] = 'x'")`, func() Value { return set(i(3), str("x")) }},
		{`do("a[-1] = 'y'")`, func() Value { return set(i(-1), str("y")) }},
		{`a`, pa},
		{`do("a[10] = 1")`, func() Value { return set(i(10), i(1)) }},
		{`do("a[-11] = 1")`, func() Value { return set(i(-11), i(1)) }},
		{`do("del a[-11]")`, func() Value { return del(i(-11)) }},
		{`do("del a[0]")`, func() Value { return del(i(0)) }},
		{`do("del a[-1]")`, func() Value { return del(i(-1)) }},
		{`a`, pa},
		{`do("a['x'] = 1")`, func() Value { return set(str("x"), i(1)) }},
		{`do("del a['x']")`, func() Value { return del(str("x")) }},
		{`do("a[2**100] = 1")`, func() Value { return set(listBig(ts, 100), i(1)) }},
		{`a.__sizeof__()`, func() Value { return setCall(ts, a, "__sizeof__") }},
		{`do("b = list(range(100)); del b[::2]")`, func() Value {
			b = setList(setRange(0, 100, 1)...)
			return listNone(PyObject_DelItem(ts, b, sl(NULL, NULL, i(2))))
		}},
		{`(b, b.__sizeof__())`, func() Value { return PyTuple_Pack(b, setCall(ts, b, "__sizeof__")) }},
		{`do("del b[10:]")`, func() Value { return listNone(PyObject_DelItem(ts, b, sl(i(10), NULL, NULL))) }},
		{`(b, b.__sizeof__())`, func() Value { return PyTuple_Pack(b, setCall(ts, b, "__sizeof__")) }},
		{`do("b[2:3] = range(40)")`, func() Value {
			return listNone(PyObject_SetItem(ts, b, sl(i(2), i(3), NULL), setList(setRange(0, 40, 1)...)))
		}},
		{`(len(b), b.__sizeof__())`, func() Value { return PyTuple_Pack(setLen(ts, b), setCall(ts, b, "__sizeof__")) }},
		{`do("b[1:45] = []")`, func() Value {
			return listNone(PyObject_SetItem(ts, b, sl(i(1), i(45), NULL), setList()))
		}},
		{`(b, b.__sizeof__())`, func() Value { return PyTuple_Pack(b, setCall(ts, b, "__sizeof__")) }},
	})
}

func TestListMethods(t *testing.T) {
	ts := listThreadState(t)
	var a Value
	pa := func() Value { return a }
	i := MakeInt
	str := PyUnicode_FromString
	nan := MakeFloat(math.NaN())
	call := func(name string, args ...Value) func() Value {
		return func() Value { return setCall(ts, a, name, args...) }
	}
	assign := func(items ...Value) func() Value {
		return func() Value {
			a = setList(items...)
			return Py_None
		}
	}
	d := PyDict_New()
	for _, kv := range [][2]Value{{str("x"), i(1)}, {str("y"), i(2)}} {
		if PyDict_SetItem(ts, d, kv[0], kv[1]) < 0 {
			t.Fatal(formatExceptionForPanic(ts))
		}
	}
	big := listBig(ts, 100)
	setDiff(t, ts, "nan = float('nan')\nd = {'x': 1, 'y': 2}\n", []setCase{
		{`do("a = [1, 2, 3]")`, assign(setInts(1, 2, 3)...)},
		{`a.insert(0, 'x')`, call("insert", i(0), str("x"))},
		{`a.insert(-1, 'y')`, call("insert", i(-1), str("y"))},
		{`a.insert(100, 'z')`, call("insert", i(100), str("z"))},
		{`a.insert(-100, 'w')`, call("insert", i(-100), str("w"))},
		{`a`, pa},
		{`a.insert(1.5, 0)`, call("insert", MakeFloat(1.5), i(0))},
		{`a.insert(2**100, 0)`, call("insert", big, i(0))},
		{`a.insert(0)`, call("insert", i(0))},
		{`a.insert(0, 1, 2)`, call("insert", i(0), i(1), i(2))},
		{`a.insert(True, 'b')`, call("insert", Py_True, str("b"))},
		{`a`, pa},
		{`a.append(9)`, call("append", i(9))},
		{`a.append()`, call("append")},
		{`a`, pa},
		{`a.pop()`, call("pop")},
		{`a.pop(0)`, call("pop", i(0))},
		{`a.pop(-2)`, call("pop", i(-2))},
		{`a.pop(5)`, call("pop", i(5))},
		{`a.pop(-6)`, call("pop", i(-6))},
		{`a.pop('x')`, call("pop", str("x"))},
		{`a.pop(1, 2)`, call("pop", i(1), i(2))},
		{`a.pop(2**100)`, call("pop", big)},
		{`a`, pa},
		{`[].pop()`, func() Value { return setCall(ts, setList(), "pop") }},
		{`[].pop(7)`, func() Value { return setCall(ts, setList(), "pop", i(7)) }},
		{`[5].pop()`, func() Value { return setCall(ts, setList(i(5)), "pop") }},
		{`do("a = [1, 2, 3, 2, 1, 1.0, True]")`, assign(i(1), i(2), i(3), i(2), i(1), MakeFloat(1), Py_True)},
		{`a.remove(2)`, call("remove", i(2))},
		{`a`, pa},
		{`a.remove(99)`, call("remove", i(99))},
		{`a.remove()`, call("remove")},
		{`a.index(3)`, call("index", i(3))},
		{`a.index(1, 1)`, call("index", i(1), i(1))},
		{`a.index(1, -2)`, call("index", i(1), i(-2))},
		{`a.index(3, 0, 2)`, call("index", i(3), i(0), i(2))},
		{`a.index(3, 0, -3)`, call("index", i(3), i(0), i(-3))},
		{`a.index(3, -100, 100)`, call("index", i(3), i(-100), i(100))},
		{`a.index(3, None)`, call("index", i(3), Py_None)},
		{`a.index(3, 2**100)`, call("index", i(3), big)},
		{`a.index(3, -2**100)`, call("index", i(3), listNeg(ts, big))},
		{`a.index(3, 0, 2**100)`, call("index", i(3), i(0), big)},
		{`a.index(3, 'x')`, call("index", i(3), str("x"))},
		{`a.index()`, call("index")},
		{`a.index(1, 2, 3, 4)`, call("index", i(1), i(2), i(3), i(4))},
		{`a.index(99)`, call("index", i(99))},
		{`a.count(1)`, call("count", i(1))},
		{`a.count(99)`, call("count", i(99))},
		{`a.count()`, call("count")},
		{`[nan, 1, nan].count(nan)`, func() Value { return setCall(ts, setList(nan, i(1), nan), "count", nan) }},
		{`[nan, 1, nan].index(nan)`, func() Value { return setCall(ts, setList(nan, i(1), nan), "index", nan) }},
		{`[nan].remove(nan)`, func() Value { return setCall(ts, setList(nan), "remove", nan) }},
		{`nan in [nan]`, func() Value { return setIn(ts, nan, setList(nan)) }},
		{`a.reverse()`, call("reverse")},
		{`a`, pa},
		{`a.copy()`, call("copy")},
		{`a.copy() is a`, func() Value { return setIs(setCall(ts, a, "copy"), a) }},
		{`a.clear()`, call("clear")},
		{`a`, pa},
		{`a.reverse()`, call("reverse")},
		{`a`, pa},
		{`a.extend([1, 2])`, call("extend", setList(setInts(1, 2)...))},
		{`a.extend((3, 4))`, call("extend", PyTuple_Pack(setInts(3, 4)...))},
		{`a.extend({7, 5, 6})`, call("extend", setNew(ts, &PySet_Type, setList(setInts(7, 5, 6)...)))},
		{`a.extend(frozenset({8}))`, call("extend", setNew(ts, &PyFrozenSet_Type, setList(i(8))))},
		{`a.extend(d)`, call("extend", d)},
		{`a.extend(d.keys())`, call("extend", setCall(ts, d, "keys"))},
		{`a.extend(d.values())`, call("extend", setCall(ts, d, "values"))},
		{`a.extend(d.items())`, call("extend", setCall(ts, d, "items"))},
		{`a.extend('ab')`, call("extend", str("ab"))},
		{`a.extend(iter([0]))`, call("extend", PyObject_GetIter(ts, setList(i(0))))},
		{`a.extend({})`, call("extend", PyDict_New())},
		{`a.extend(set())`, call("extend", setNew(ts, &PySet_Type))},
		{`a`, pa},
		{`a.extend(5)`, call("extend", i(5))},
		{`a.extend(None)`, call("extend", Py_None)},
		{`do("a = [1, 2]")`, assign(setInts(1, 2)...)},
		{`a.extend(a)`, func() Value { return setCall(ts, a, "extend", a) }},
		{`a`, pa},
		{`[] + []`, func() Value { return PyNumber_Add(ts, setList(), setList()) }},
		{`a + [3]`, func() Value { return PyNumber_Add(ts, a, setList(i(3))) }},
		{`a + (3,)`, func() Value { return PyNumber_Add(ts, a, PyTuple_Pack(i(3))) }},
		{`a + 'x'`, func() Value { return PyNumber_Add(ts, a, str("x")) }},
		{`a * 2`, func() Value { return PyNumber_Multiply(ts, a, i(2)) }},
		{`2 * a`, func() Value { return PyNumber_Multiply(ts, i(2), a) }},
		{`a * 0`, func() Value { return PyNumber_Multiply(ts, a, i(0)) }},
		{`a * -1`, func() Value { return PyNumber_Multiply(ts, a, i(-1)) }},
		{`[5] * 4`, func() Value { return PyNumber_Multiply(ts, setList(i(5)), i(4)) }},
		{`a * 'x'`, func() Value { return PyNumber_Multiply(ts, a, str("x")) }},
		{`a * 2**100`, func() Value { return PyNumber_Multiply(ts, a, big) }},
		{`[0] * (2**62)`, func() Value { return PyNumber_Multiply(ts, setList(i(0)), listBig(ts, 62)) }},
		{`[0, 1] * (2**62)`, func() Value { return PyNumber_Multiply(ts, setList(i(0), i(1)), listBig(ts, 62)) }},
		{`[0] * (2**60)`, func() Value { return PyNumber_Multiply(ts, setList(i(0)), listBig(ts, 60)) }},
		{`[] * (2**62)`, func() Value { return PyNumber_Multiply(ts, setList(), listBig(ts, 62)) }},
		{`do("a += (3, 4)")`, func() Value {
			r := PyNumber_InPlaceAdd(ts, a, PyTuple_Pack(i(3), i(4)))
			if r.IsNULL() {
				return NULL
			}
			a = r
			return Py_None
		}},
		{`a`, pa},
		{`do("a += 5")`, func() Value { return PyNumber_InPlaceAdd(ts, a, i(5)) }},
		{`do("a *= 3")`, func() Value {
			r := PyNumber_InPlaceMultiply(ts, a, i(3))
			if r.IsNULL() {
				return NULL
			}
			a = r
			return Py_None
		}},
		{`(a, a.__sizeof__())`, func() Value { return PyTuple_Pack(a, setCall(ts, a, "__sizeof__")) }},
		{`do("a *= 2**62")`, func() Value { return PyNumber_InPlaceMultiply(ts, a, listBig(ts, 62)) }},
		{`a.__imul__(1) is a`, func() Value {
			r := PyNumber_InPlaceMultiply(ts, a, i(1))
			if r.IsNULL() {
				return NULL
			}
			return setIs(r, a)
		}},
		{`a`, pa},
		{`do("a *= 0")`, func() Value {
			r := PyNumber_InPlaceMultiply(ts, a, i(0))
			if r.IsNULL() {
				return NULL
			}
			a = r
			return Py_None
		}},
		{`(a, a.__sizeof__())`, func() Value { return PyTuple_Pack(a, setCall(ts, a, "__sizeof__")) }},
		{`do("a = [1, 2, 3]")`, assign(setInts(1, 2, 3)...)},
		{`2 in a`, func() Value { return setIn(ts, i(2), a) }},
		{`9 in a`, func() Value { return setIn(ts, i(9), a) }},
		{`len(a)`, func() Value { return setLen(ts, a) }},
		{`list(a.__reversed__())`, func() Value {
			r := setCall(ts, a, "__reversed__")
			if r.IsNULL() {
				return NULL
			}
			return PySequence_List(ts, r)
		}},
		{`a.__init__('xy')`, call("__init__", str("xy"))},
		{`a`, pa},
		{`a.__init__()`, call("__init__")},
		{`a`, pa},
		{`a.__init__(1, 2)`, call("__init__", i(1), i(2))},
		{`a.__init__(5)`, call("__init__", i(5))},
		{`a`, pa},
		{`do("a = [1, 2]")`, assign(setInts(1, 2)...)},
		{`a.__init__(a)`, func() Value { return setCall(ts, a, "__init__", a) }},
		{`a`, pa},
		{`do("a = [1, 2]")`, assign(setInts(1, 2)...)},
		{`a.__init__(iter(a))`, func() Value {
			it := PyObject_GetIter(ts, a)
			if it.IsNULL() {
				return NULL
			}
			return setCall(ts, a, "__init__", it)
		}},
		{`a`, pa},
	})
}

func TestListCompareRepr(t *testing.T) {
	ts := listThreadState(t)
	k := listTestKeyReady(t, ts)
	i := MakeInt
	str := PyUnicode_FromString
	nan := MakeFloat(math.NaN())
	l := func(items ...Value) Value { return setList(items...) }
	cmp := func(a, b Value, op int) func() Value {
		return func() Value { return setCompare(ts, a, b, op) }
	}
	b := l(i(1))
	if PyList_Append(ts, b, b) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	c := l(b, b)
	tl := l()
	tt := PyTuple_Pack(tl)
	if PyList_Append(ts, tl, tt) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	b3 := l(i(1), k(-99, 0))
	src := listPrelude + `nan = float('nan')
b = [1]
b.append(b)
c = [b, b]
tl = []
tt = (tl,)
tl.append(tt)
b3 = [1, K(-99, 0)]
`
	setDiff(t, ts, src, []setCase{
		{`[1, 2] == [1, 2]`, cmp(l(i(1), i(2)), l(i(1), i(2)), Py_EQ)},
		{`[1, 2] != [1, 2, 3]`, cmp(l(i(1), i(2)), l(i(1), i(2), i(3)), Py_NE)},
		{`[1, 2] < [1, 3]`, cmp(l(i(1), i(2)), l(i(1), i(3)), Py_LT)},
		{`[1] < [1, 0]`, cmp(l(i(1)), l(i(1), i(0)), Py_LT)},
		{`[1, 0] <= [1]`, cmp(l(i(1), i(0)), l(i(1)), Py_LE)},
		{`[2] > [1, 9]`, cmp(l(i(2)), l(i(1), i(9)), Py_GT)},
		{`[] >= []`, cmp(l(), l(), Py_GE)},
		{`[1, 'a'] < [1, 2]`, cmp(l(i(1), str("a")), l(i(1), i(2)), Py_LT)},
		{`[1, 'a'] == [1, 2]`, cmp(l(i(1), str("a")), l(i(1), i(2)), Py_EQ)},
		{`[1, 'a'] < [1, 2, 3]`, cmp(l(i(1), str("a")), l(i(1), i(2), i(3)), Py_LT)},
		{`[1] == (1,)`, cmp(l(i(1)), PyTuple_Pack(i(1)), Py_EQ)},
		{`[1] < (1,)`, cmp(l(i(1)), PyTuple_Pack(i(1)), Py_LT)},
		{`[nan] == [nan]`, cmp(l(nan), l(nan), Py_EQ)},
		{`[nan] < [nan]`, cmp(l(nan), l(nan), Py_LT)},
		{`[[1, 2], 3] < [[1, 2], 4]`, cmp(l(l(i(1), i(2)), i(3)), l(l(i(1), i(2)), i(4)), Py_LT)},
		{`[]`, func() Value { return l() }},
		{`[1, 'a', [2.5, None], (3,)]`, func() Value { return l(i(1), str("a"), l(MakeFloat(2.5), Py_None), PyTuple_Pack(i(3))) }},
		{`b`, func() Value { return b }},
		{`c`, func() Value { return c }},
		{`tl`, func() Value { return tl }},
		{`tt`, func() Value { return tt }},
		{`repr(b3)`, func() Value { return PyObject_Repr(ts, b3) }},
		{`do("b3.pop()")`, func() Value {
			if setCall(ts, b3, "pop").IsNULL() {
				return NULL
			}
			return Py_None
		}},
		{`b3`, func() Value { return b3 }},
		{`repr([K(3, 4), K(-99, 1)])`, func() Value { return PyObject_Repr(ts, l(k(3, 4), k(-99, 1))) }},
		{`repr((K(-99, 1),))`, func() Value { return PyObject_Repr(ts, PyTuple_Pack(k(-99, 1))) }},
		{`[K(3, 4), (K(5, 6),)]`, func() Value { return l(k(3, 4), PyTuple_Pack(k(5, 6))) }},
		{`str([1, 'x'])`, func() Value { return PyObject_Str(ts, l(i(1), str("x"))) }},
		{`hash([])`, func() Value { return setHashOf(ts, l()) }},
	})
}

func TestListSizeof(t *testing.T) {
	ts := listThreadState(t)
	i := MakeInt
	str := PyUnicode_FromString
	sizeof := func(v Value) Value { return setCall(ts, v, "__sizeof__") }
	appendSizes := func() Value {
		a := setList()
		out := []Value{sizeof(a)}
		for j := range int64(20) {
			if setCall(ts, a, "append", i(j)).IsNULL() {
				return NULL
			}
			out = append(out, sizeof(a))
		}
		for range 20 {
			if setCall(ts, a, "pop").IsNULL() {
				return NULL
			}
			out = append(out, sizeof(a))
		}
		return setList(out...)
	}
	insertSizes := func() Value {
		a := setList()
		var out []Value
		for j := range int64(30) {
			if setCall(ts, a, "insert", i(0), i(j)).IsNULL() {
				return NULL
			}
			out = append(out, sizeof(a))
		}
		for j := 0; j < 30; j += 3 {
			if PyObject_DelItem(ts, a, listSlice(NULL, i(3), NULL)) < 0 {
				return NULL
			}
			out = append(out, sizeof(a))
		}
		return setList(out...)
	}
	x := i(1)
	src := `def append_sizes():
    a = []
    out = [a.__sizeof__()]
    for i in range(20):
        a.append(i)
        out.append(a.__sizeof__())
    for i in range(20):
        a.pop()
        out.append(a.__sizeof__())
    return out
def insert_sizes():
    a = []
    out = []
    for i in range(30):
        a.insert(0, i)
        out.append(a.__sizeof__())
    for i in range(0, 30, 3):
        del a[:3]
        out.append(a.__sizeof__())
    return out
x = 1
`
	setDiff(t, ts, src, []setCase{
		{`[].__sizeof__()`, func() Value { return sizeof(setList()) }},
		{`append_sizes()`, appendSizes},
		{`insert_sizes()`, insertSizes},
		{`[x, x, x].__sizeof__()`, func() Value { return sizeof(setList(x, x, x)) }},
		{`list((1, 2, 3)).__sizeof__()`, func() Value {
			return sizeof(setNew(ts, &PyList_Type, PyTuple_Pack(setInts(1, 2, 3)...)))
		}},
		{`list([1, 2, 3, 4, 5]).__sizeof__()`, func() Value {
			return sizeof(setNew(ts, &PyList_Type, setList(setInts(1, 2, 3, 4, 5)...)))
		}},
		{`list(range(10)).__sizeof__()`, func() Value {
			return sizeof(setNew(ts, &PyList_Type, setNew(ts, &PyRange_Type, i(10))))
		}},
		{`list('abc').__sizeof__()`, func() Value { return sizeof(setNew(ts, &PyList_Type, str("abc"))) }},
		{`list({1, 2, 3}).__sizeof__()`, func() Value {
			return sizeof(setNew(ts, &PyList_Type, setNew(ts, &PySet_Type, setList(setInts(1, 2, 3)...))))
		}},
		{`list(iter([1, 2, 3])).__sizeof__()`, func() Value {
			return sizeof(setNew(ts, &PyList_Type, PyObject_GetIter(ts, setList(setInts(1, 2, 3)...))))
		}},
		{`([0] * 5).__sizeof__()`, func() Value { return sizeof(PyNumber_Multiply(ts, setList(i(0)), i(5))) }},
		{`([0, 1] * 5).__sizeof__()`, func() Value { return sizeof(PyNumber_Multiply(ts, setList(i(0), i(1)), i(5))) }},
		{`([1, 2] + [3]).__sizeof__()`, func() Value { return sizeof(PyNumber_Add(ts, setList(i(1), i(2)), setList(i(3)))) }},
		{`[1, 2, 3, 4, 5, 6, 7][1:4].__sizeof__()`, func() Value {
			return sizeof(PyObject_GetItem(ts, setList(setRange(1, 8, 1)...), listSlice(i(1), i(4), NULL)))
		}},
		{`[1, 2, 3, 4, 5, 6, 7][::2].__sizeof__()`, func() Value {
			return sizeof(PyObject_GetItem(ts, setList(setRange(1, 8, 1)...), listSlice(NULL, NULL, i(2))))
		}},
		{`[1, 2, 3].copy().__sizeof__()`, func() Value { return sizeof(setCall(ts, setList(setInts(1, 2, 3)...), "copy")) }},
	})
}

func TestListIterators(t *testing.T) {
	ts := listThreadState(t)
	i := MakeInt
	a := setList(setInts(1, 2, 3)...)
	var it, r Value
	call := func(v *Value, name string, args ...Value) func() Value {
		return func() Value { return setCall(ts, *v, name, args...) }
	}
	newIt := func(setstate ...Value) func() Value {
		return func() Value {
			it = PyObject_GetIter(ts, a)
			if len(setstate) > 0 {
				return setCall(ts, it, "__setstate__", setstate[0])
			}
			return Py_None
		}
	}
	newRev := func(setstate ...Value) func() Value {
		return func() Value {
			r = setCall(ts, a, "__reversed__")
			if len(setstate) > 0 {
				return setCall(ts, r, "__setstate__", setstate[0])
			}
			return Py_None
		}
	}
	setDiff(t, ts, "a = [1, 2, 3]\n", []setCase{
		{`do("it = iter(a)")`, newIt()},
		{`next(it)`, func() Value { return listNext(ts, it) }},
		{`it.__length_hint__()`, call(&it, "__length_hint__")},
		{`it.__reduce__()`, call(&it, "__reduce__")},
		{`a.append(4)`, func() Value { return setCall(ts, a, "append", i(4)) }},
		{`list(it)`, func() Value { return PySequence_List(ts, it) }},
		{`next(it, 'done')`, func() Value { return listNext(ts, it) }},
		{`it.__length_hint__()`, call(&it, "__length_hint__")},
		{`it.__reduce__()`, call(&it, "__reduce__")},
		{`it.__setstate__(0)`, call(&it, "__setstate__", i(0))},
		{`next(it, 'done')`, func() Value { return listNext(ts, it) }},
		{`do("it = iter(a); it.__setstate__(-5)")`, newIt(i(-5))},
		{`it.__length_hint__()`, call(&it, "__length_hint__")},
		{`it.__reduce__()`, call(&it, "__reduce__")},
		{`next(it, 'done')`, func() Value { return listNext(ts, it) }},
		{`do("it = iter(a); it.__setstate__(10)")`, newIt(i(10))},
		{`it.__length_hint__()`, call(&it, "__length_hint__")},
		{`it.__reduce__()`, call(&it, "__reduce__")},
		{`next(it, 'done')`, func() Value { return listNext(ts, it) }},
		{`do("it = iter(a); it.__setstate__(2)")`, newIt(i(2))},
		{`list(it)`, func() Value { return PySequence_List(ts, it) }},
		{`do("it = iter(a); next(it); next(it); a.clear()")`, func() Value {
			it = PyObject_GetIter(ts, a)
			listNext(ts, it)
			listNext(ts, it)
			return setCall(ts, a, "clear")
		}},
		{`it.__length_hint__()`, call(&it, "__length_hint__")},
		{`next(it, 'done')`, func() Value { return listNext(ts, it) }},
		{`it.__setstate__('x')`, call(&it, "__setstate__", PyUnicode_FromString("x"))},
		{`do("a.extend([1, 2, 3, 4])")`, func() Value { return setCall(ts, a, "extend", setList(setInts(1, 2, 3, 4)...)) }},
		{`do("ri = reversed(a)")`, newRev()},
		{`next(ri)`, func() Value { return listNext(ts, r) }},
		{`ri.__length_hint__()`, call(&r, "__length_hint__")},
		{`ri.__reduce__()`, call(&r, "__reduce__")},
		{`do("a.pop(); a.pop()")`, func() Value {
			if setCall(ts, a, "pop").IsNULL() || setCall(ts, a, "pop").IsNULL() {
				return NULL
			}
			return Py_None
		}},
		{`ri.__length_hint__()`, call(&r, "__length_hint__")},
		{`next(ri, 'done')`, func() Value { return listNext(ts, r) }},
		{`ri.__length_hint__()`, call(&r, "__length_hint__")},
		{`ri.__reduce__()`, call(&r, "__reduce__")},
		{`next(ri, 'done')`, func() Value { return listNext(ts, r) }},
		{`ri.__setstate__(1)`, call(&r, "__setstate__", i(1))},
		{`do("ri = reversed(a); ri.__setstate__(-7)")`, newRev(i(-7))},
		{`ri.__length_hint__()`, call(&r, "__length_hint__")},
		{`next(ri, 'done')`, func() Value { return listNext(ts, r) }},
		{`do("ri = reversed(a); ri.__setstate__(99)")`, newRev(i(99))},
		{`ri.__length_hint__()`, call(&r, "__length_hint__")},
		{`list(ri)`, func() Value { return PySequence_List(ts, r) }},
		{`do("ri = reversed(a); ri.__setstate__(0)")`, newRev(i(0))},
		{`list(ri)`, func() Value { return PySequence_List(ts, r) }},
		{`type(iter([])).__name__`, func() Value { return setTypeName(ts, PyObject_GetIter(ts, setList())) }},
		{`type(reversed([])).__name__`, func() Value { return setTypeName(ts, setCall(ts, setList(), "__reversed__")) }},
		{`iter([]).__length_hint__.__doc__`, func() Value {
			return setGetAttr(ts, PyObject_GetIter(ts, setList()), "__length_hint__", "__doc__")
		}},
		{`iter([]).__setstate__.__doc__`, func() Value {
			return setGetAttr(ts, PyObject_GetIter(ts, setList()), "__setstate__", "__doc__")
		}},
		{`reversed([]).__reduce__.__doc__`, func() Value {
			return setGetAttr(ts, setCall(ts, setList(), "__reversed__"), "__reduce__", "__doc__")
		}},
	})
}

func TestListTypeAndDocs(t *testing.T) {
	ts := listThreadState(t)
	lt := typeValue(&PyList_Type)
	attr := func(names ...string) func() Value {
		return func() Value { return setGetAttr(ts, lt, names...) }
	}
	var cases []setCase
	for _, m := range []string{"__getitem__", "__reversed__", "__sizeof__", "clear", "copy", "append",
		"insert", "extend", "pop", "remove", "index", "count", "reverse", "sort", "__class_getitem__"} {
		cases = append(cases,
			setCase{`list.` + m + `.__doc__`, attr(m, "__doc__")},
			setCase{`list.` + m + `.__text_signature__`, attr(m, "__text_signature__")})
	}
	cases = append(cases,
		setCase{`list.__doc__`, attr("__doc__")},
		setCase{`list.__text_signature__`, attr("__text_signature__")},
		setCase{`list.__hash__`, attr("__hash__")},
		setCase{`list.__basicsize__`, attr("__basicsize__")},
		setCase{`list.__itemsize__`, attr("__itemsize__")},
		setCase{`list.__flags__ & (1 << 25 | 1 << 5 | 1 << 10 | 1 << 22)`, func() Value {
			return MakeInt(int64(PyList_Type.TpFlags & (Py_TPFLAGS_LIST_SUBCLASS | Py_TPFLAGS_SEQUENCE |
				Py_TPFLAGS_BASETYPE | _Py_TPFLAGS_MATCH_SELF)))
		}},
		setCase{`list[int]`, func() Value { return PyObject_GetItem(ts, lt, typeValue(&PyLong_Type)) }},
		setCase{`list[int, str]`, func() Value {
			return PyObject_GetItem(ts, lt, PyTuple_Pack(typeValue(&PyLong_Type), typeValue(&PyUnicode_Type)))
		}},
		setCase{`list()`, func() Value { return setNew(ts, &PyList_Type) }},
		setCase{`list('abc')`, func() Value { return setNew(ts, &PyList_Type, PyUnicode_FromString("abc")) }},
		setCase{`list(range(3))`, func() Value { return setNew(ts, &PyList_Type, setNew(ts, &PyRange_Type, MakeInt(3))) }},
		setCase{`list({'a': 1, 'b': 2}.items())`, func() Value {
			d := PyDict_New()
			PyDict_SetItem(ts, d, PyUnicode_FromString("a"), MakeInt(1))
			PyDict_SetItem(ts, d, PyUnicode_FromString("b"), MakeInt(2))
			items := setCall(ts, d, "items")
			if items.IsNULL() {
				return NULL
			}
			return setNew(ts, &PyList_Type, items)
		}},
		setCase{`list(x=1)`, func() Value { return setNewKw(ts, lt, "x", MakeInt(1)) }},
		setCase{`list([1], x=1)`, func() Value { return setNewKw(ts, lt, "x", MakeInt(1), setList(MakeInt(1))) }},
		setCase{`list(1, 2)`, func() Value { return setNew(ts, &PyList_Type, MakeInt(1), MakeInt(2)) }},
		setCase{`list(5)`, func() Value { return setNew(ts, &PyList_Type, MakeInt(5)) }},
		setCase{`list.__new__(list, 1, 2, x=3)`, func() Value {
			return setNewKw(ts, setGetAttr(ts, lt, "__new__"), "x", MakeInt(3), lt, MakeInt(1), MakeInt(2))
		}},
		setCase{`type([]) is list`, func() Value { return setIs(typeValue(Py_TYPE(setList())), lt) }},
	)
	setDiff(t, ts, "", cases)
}

// TestListCAPI checks the list C API that Python code cannot reach.
func TestListCAPI(t *testing.T) {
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
	l := setList(setInts(1, 2, 3)...)
	tup := PyTuple_Pack(i(1))

	if got := PyList_Size(ts, l); got != 3 {
		t.Errorf("PyList_Size = %d", got)
	}
	if got := PyList_Size(ts, tup); got != -1 || !strings.Contains(exc(), "SystemError") {
		t.Errorf("PyList_Size(tuple) = %d", got)
	}
	if got := PyList_GetItem(ts, l, 3); !got.IsNULL() || exc() != "IndexError: list index out of range" {
		t.Errorf("PyList_GetItem(l, 3) = %v", got)
	}
	if got := PyList_GetItem(ts, l, -1); !got.IsNULL() || exc() != "IndexError: list index out of range" {
		t.Errorf("PyList_GetItem(l, -1) = %v", got)
	}
	if got := PyList_GetItemRef(ts, tup, 0); !got.IsNULL() || exc() != "TypeError: expected a list" {
		t.Errorf("PyList_GetItemRef(tuple)")
	}
	if got := PyList_GetItemRef(ts, l, 5); !got.IsNULL() || exc() != "IndexError: list index out of range" {
		t.Errorf("PyList_GetItemRef(l, 5)")
	}
	if got := _PyList_GetItemRef(asList(l), 5); !got.IsNULL() || PyErr_Occurred(ts) != nil {
		t.Errorf("_PyList_GetItemRef(l, 5)")
	}
	if PyList_SetItem(ts, l, 3, i(9)) != -1 || exc() != "IndexError: list assignment index out of range" {
		t.Errorf("PyList_SetItem(l, 3)")
	}
	if PyList_SetItem(ts, l, 0, i(9)) != 0 || PyList_Insert(ts, l, -1, i(8)) != 0 || PyList_Append(ts, l, i(7)) != 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	if PyList_Append(ts, l, NULL) != -1 || !strings.Contains(exc(), "SystemError") {
		t.Errorf("PyList_Append(NULL)")
	}
	if PyList_Insert(ts, tup, 0, i(1)) != -1 || !strings.Contains(exc(), "SystemError") {
		t.Errorf("PyList_Insert(tuple)")
	}
	if got := reprOf(t, ts, l); got != "[9, 2, 8, 3, 7]" {
		t.Errorf("l = %s", got)
	}
	if got := reprOf(t, ts, PyList_GetSlice(ts, l, -5, 100)); got != "[9, 2, 8, 3, 7]" {
		t.Errorf("PyList_GetSlice(l, -5, 100) = %s", got)
	}
	if got := reprOf(t, ts, PyList_GetSlice(ts, l, 3, 1)); got != "[]" {
		t.Errorf("PyList_GetSlice(l, 3, 1) = %s", got)
	}
	if PyList_SetSlice(ts, l, 1, 3, NULL) != 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	if got := reprOf(t, ts, l); got != "[9, 3, 7]" {
		t.Errorf("after PyList_SetSlice(l, 1, 3, NULL): %s", got)
	}
	if PyList_SetSlice(ts, l, math.MaxInt, math.MaxInt, setList(setInts(4, 5)...)) != 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	if PyList_Sort(ts, l) != 0 || PyList_Reverse(ts, l) != 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	if got := reprOf(t, ts, l); got != "[9, 7, 5, 4, 3]" {
		t.Errorf("after sort and reverse: %s", got)
	}
	if PyList_Sort(ts, tup) != -1 || !strings.Contains(exc(), "SystemError") {
		t.Errorf("PyList_Sort(tuple)")
	}
	if got := reprOf(t, ts, PyList_AsTuple(ts, l)); got != "(9, 7, 5, 4, 3)" {
		t.Errorf("PyList_AsTuple = %s", got)
	}
	if PyList_Extend(ts, l, PyTuple_Pack(i(1), i(2))) != 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	if got := reprOf(t, ts, _PyList_AsTupleAndClear(asList(l))); got != "(9, 7, 5, 4, 3, 1, 2)" {
		t.Errorf("_PyList_AsTupleAndClear = %s", got)
	}
	if got := reprOf(t, ts, l); got != "[]" || asList(l).ObItem != nil {
		t.Errorf("after _PyList_AsTupleAndClear: %s", got)
	}
	if got := _PyList_AsTupleAndClear(asList(l)); !Is(got, emptyTuple.value()) {
		t.Errorf("_PyList_AsTupleAndClear([]) is not ()")
	}
	if got := _PyList_Extend(ts, asList(l), setList(setInts(6, 5)...)); !Is(got, Py_None) {
		t.Errorf("_PyList_Extend = %v", got)
	}
	if PyList_Clear(ts, l) != 0 || PyList_GET_SIZE(asList(l)) != 0 {
		t.Errorf("PyList_Clear")
	}
	if PyList_Extend(ts, tup, l) != -1 || !strings.Contains(exc(), "SystemError") {
		t.Errorf("PyList_Extend(tuple)")
	}
	if got := reprOf(t, ts, _PyList_SliceSubscript(ts, setList(setInts(1, 2, 3, 4)...), listSlice(NULL, NULL, i(-2)))); got != "[4, 2]" {
		t.Errorf("_PyList_SliceSubscript = %s", got)
	}
	if got := PyList_New(0); got.ObItem != nil || got.allocated != 0 {
		t.Errorf("PyList_New(0) = %v, %d", got.ObItem, got.allocated)
	}
	if got := PyList_New(4); len(got.ObItem) != 4 || got.allocated != 4 || !got.ObItem[3].IsNULL() {
		t.Errorf("PyList_New(4)")
	}
}

// The static types of the tests are readied with the others, before any
// interpreter runs (static_shared.go).
func init() {
	registerStaticType(&listTestKeyType)
}
