package vm

import (
	"math"
	"testing"
)

// The builtins of compiled code that go through an iterable, next to the
// interpreter's: the results, the size of the lists, and what is left of an
// iterator.
func TestAOTBuiltinsOfIterables(t *testing.T) {
	ts := listThreadState(t)
	call := func(typ Value, args ...Value) Value { return PyObject_Vectorcall(ts, typ, args, nil) }
	must := func(v Value) Value {
		if v.IsNULL() {
			t.Fatal(formatExceptionForPanic(ts))
		}
		return v
	}
	builtin := func(name string) Value { return must(_PyEval_GetBuiltin(ts, PyUnicode_InternFromString(ts, name))) }
	iter := func(v Value) Value { return must(PyObject_GetIter(ts, v)) }
	list := func(items ...Value) Value { return listFromSlice(items).value() }
	ints := func(xs ...int64) Value { return listFromSlice(setInts(xs...)).value() }
	str := func(s string) Value { return PyUnicode_FromString(s) }
	dict := func(keys ...Value) Value {
		d := PyDict_New()
		for i, k := range keys {
			PyDict_SetItem(ts, d, k, MakeInt(int64(i)))
		}
		PyDict_DelItem(ts, d, keys[0])
		return d
	}
	rng := func(args ...Value) Value { return must(call(typeValue(&PyRange_Type), args...)) }
	many := make([]int64, 3000)
	for i := range many {
		many[i] = int64(i * 7 % 1000)
	}
	f := func(xs ...float64) Value {
		vs := make([]Value, len(xs))
		for i, x := range xs {
			vs[i] = MakeFloat(x)
		}
		return list(vs...)
	}
	// changed is an iterator of a dict of two keys, after the first of them,
	// which is no longer in the dict and another one is.
	changed := func() Value {
		d := PyDict_New()
		PyDict_SetItem(ts, d, MakeInt(1), MakeInt(1))
		PyDict_SetItem(ts, d, MakeInt(2), MakeInt(2))
		it := iter(d)
		PyIter_Next(ts, it)
		PyDict_DelItem(ts, d, MakeInt(1))
		PyDict_SetItem(ts, d, MakeInt(3), MakeInt(3))
		return it
	}
	key := listTestKeyReady(t, ts)
	k1, k2 := key(3, 4), key(1, 4)
	makers := map[string]func() Value{
		"empty":            func() Value { return list() },
		"one":              func() Value { return ints(3) },
		"ints":             func() Value { return ints(3, 1, 2, -5, 1) },
		"many":             func() Value { return ints(many...) },
		"tuple":            func() Value { return PyTuple_Pack(MakeInt(2), Py_True, MakeInt(1)) },
		"floats":           func() Value { return f(0.1, 0.2, 0.3, 1e16, 1, -1e16) },
		"zeros":            func() Value { return f(math.Copysign(0, -1)) },
		"mixed":            func() Value { return list(MakeInt(1<<53+1), MakeFloat(0.5), MakeInt(1<<60+1), MakeFloat(-3)) },
		"bool after float": func() Value { return list(MakeFloat(0.5), Py_True, MakeFloat(1)) },
		"special":          func() Value { return f(math.Inf(1), 1, math.NaN()) },
		"infs":             func() Value { return f(math.Inf(1), math.Inf(-1)) },
		"big":              func() Value { return ints(math.MaxInt64, 1) },
		"low":              func() Value { return ints(math.MinInt64, -1) },
		"strs":             func() Value { return list(str("b"), str("a"), str("é")) },
		"none":             func() Value { return list(Py_None, MakeInt(1)) },
		"pairs":            func() Value { return list(PyTuple_Pack(str("b"), MakeInt(1)), PyTuple_Pack(str("a"), MakeInt(2))) },
		"keys":             func() Value { return list(k1, k2) },
		"lists":            func() Value { return list(list(), list()) },
		"dict":             func() Value { return dict(setInts(5, 3, 9, 1, 1025)...) },
		"dict of strs":     func() Value { return dict(str("x"), str("z"), str("y")) },
		"dict.keys":        func() Value { return AOTDictKeys(ts, dict(setInts(5, 3, 9)...)) },
		"dict.values":      func() Value { return AOTDictValues(ts, dict(setInts(5, 3, 9)...)) },
		"dict.items":       func() Value { return AOTDictItems(ts, dict(setInts(5, 3, 9)...)) },
		"set":              func() Value { return make_new_set(ts, &PySet_Type, ints(5, 1, 1025)) },
		"frozenset":        func() Value { return make_new_frozenset(ts, &PyFrozenSet_Type, ints(5, 1, 1025)) },
		"str":              func() Value { return str("hello") },
		"wide":             func() Value { return str("日本é") },
		"no str":           func() Value { return str("") },
		"range":            func() Value { return rng(MakeInt(5)) },
		"no range":         func() Value { return rng(MakeInt(0)) },
		"odd range":        func() Value { return rng(MakeInt(9), MakeInt(-9), MakeInt(-3)) },
		"long range":       func() Value { return rng(MakeInt(10000)) },
		"list iter":        func() Value { return iter(ints(4, 2, 3)) },
		"used iter":        func() Value { it := iter(ints(4, 2, 3)); PyIter_Next(ts, it); return it },
		"done iter":        func() Value { it := iter(ints(4)); PyIter_Next(ts, it); PyIter_Next(ts, it); return it },
		"dict iter":        func() Value { return iter(dict(setInts(5, 3, 9)...)) },
		"str iter":         func() Value { return iter(str("ab")) },
		"enumerate":        func() Value { return call(typeValue(&PyEnum_Type), ints(many...)) },
		"zip":              func() Value { return call(typeValue(&PyZip_Type), str("abc"), rng(MakeInt(7))) },
		"reversed":         func() Value { return must(listCallKw(ts, ints(1, 2, 3), "__reversed__", nil, nil)) },
		// Iterators whose later steps are the interpreter's.
		"numbers past int64": func() Value {
			return call(typeValue(&PyEnum_Type), str("abcd"), MakeInt(math.MaxInt64-2))
		},
		"enumerate of these": func() Value {
			return call(typeValue(&PyEnum_Type), call(typeValue(&PyEnum_Type), str("abcd"), MakeInt(math.MaxInt64-2)))
		},
		"zip of a changed dict": func() Value { return call(typeValue(&PyZip_Type), ints(10), changed()) },
		"enumerate of it": func() Value {
			return call(typeValue(&PyEnum_Type), call(typeValue(&PyZip_Type), ints(10), changed()))
		},
		"changed dict": func() Value { return changed() },
	}
	others := map[string]bool{"numbers past int64": true, "enumerate of these": true, "zip of a changed dict": true, "enumerate of it": true, "changed dict": true}
	// drained is the list of what an enumerate or a zip gives.
	drained := func(v Value, ok bool) (Value, bool) {
		if !ok {
			return NULL, false
		}
		l := PySequence_List(ts, v)
		PyErr_Clear(ts)
		return l, !l.IsNULL()
	}
	sorted, sum := builtin("sorted"), builtin("sum")
	ops := map[string]struct {
		fast   func(v Value) (Value, bool)
		interp func(v Value) Value
		// partial says that compiled code leaves some of the iterables to the
		// interpreter.
		partial bool
	}{
		"list": {func(v Value) (Value, bool) { return AOTListOf(ts, v) },
			func(v Value) Value { return call(typeValue(&PyList_Type), v) }, false},
		"tuple": {func(v Value) (Value, bool) { return AOTTupleOf(ts, v) },
			func(v Value) Value { return call(typeValue(&PyTuple_Type), v) }, false},
		"set": {func(v Value) (Value, bool) { return AOTSetFrom(ts, v) },
			func(v Value) Value { return call(typeValue(&PySet_Type), v) }, true},
		"dict": {func(v Value) (Value, bool) {
			if v.O.ObType != &PyDict_Type {
				return AOTDictOfPairs(ts, v)
			}
			return AOTDictFrom(ts, v)
		}, func(v Value) Value { return call(typeValue(&PyDict_Type), v) }, true},
		"sorted": {func(v Value) (Value, bool) { return AOTSorted(ts, v, false) },
			func(v Value) Value { return call(sorted, v) }, true},
		"sum": {func(v Value) (Value, bool) { return AOTSum(ts, v, MakeInt(0)) },
			func(v Value) Value { return call(sum, v) }, true},
		"sum from 1<<53": {func(v Value) (Value, bool) { return AOTSum(ts, v, MakeInt(1<<53)) },
			func(v Value) Value { return call(sum, v, MakeInt(1<<53)) }, true},
		"sum from 0.5": {func(v Value) (Value, bool) { return AOTSum(ts, v, MakeFloat(0.5)) },
			func(v Value) Value { return call(sum, v, MakeFloat(0.5)) }, true},
		"enumerate": {func(v Value) (Value, bool) { return drained(AOTEnumerate(ts, v, -2)) },
			func(v Value) Value { return PySequence_List(ts, call(typeValue(&PyEnum_Type), v, MakeInt(-2))) }, false},
		"zip": {func(v Value) (Value, bool) { return drained(AOTZip(ts, v, str("abcdefgh"))) },
			func(v Value) Value {
				return PySequence_List(ts, call(typeValue(&PyZip_Type), v, str("abcdefgh")))
			}, false},
	}
	done := map[string]int{}
	for name, mk := range makers {
		for opName, op := range ops {
			if name == "changed dict" && (opName == "enumerate" || opName == "zip") {
				// These are made, and drained raises.
				continue
			}
			a, b := mk(), mk()
			got, ok := op.fast(a)
			if PyErr_Occurred(ts) != nil {
				t.Fatalf("%s of %s: an exception is set", opName, name)
			}
			want := op.interp(b)
			raised := want.IsNULL()
			PyErr_Clear(ts)
			switch {
			case ok:
				done[opName]++
			case AOTBreaker(ts):
				// A long range is the interpreter's then, which looks at the
				// eval breaker.
			case !raised && !op.partial && !others[name]:
				t.Errorf("%s of %s: not done", opName, name)
			}
			if !ok {
				// The interpreter begins again.
				got = op.interp(a)
				if got.IsNULL() != raised {
					t.Errorf("%s of %s: not done, and then the interpreter does something else", opName, name)
					continue
				}
				PyErr_Clear(ts)
			}
			if raised {
				if ok {
					t.Errorf("%s of %s: done, and the interpreter raises", opName, name)
				}
				continue
			}
			x, y := got, want
			if want.O.ObType == &PySet_Type {
				x, y = PySequence_List(ts, got), PySequence_List(ts, want)
			}
			if !aotSameDeep(x, y) {
				t.Errorf("%s of %s: %s, want %s", opName, name, reprOf(t, ts, got), reprOf(t, ts, want))
			}
			if x, y := _PySys_GetSizeOf(ts, got), _PySys_GetSizeOf(ts, want); want.O.ObType == &PyDict_Type && x != y {
				t.Errorf("%s of %s: a dict of %d bytes, want %d", opName, name, x, y)
			}
			if want.O.ObType == &PyList_Type && asList(got).allocated != asList(want).allocated {
				t.Errorf("%s of %s: a list for %d items, want %d", opName, name, asList(got).allocated, asList(want).allocated)
			}
			if aotIsIter(a) {
				if x, y := PySequence_List(ts, a), PySequence_List(ts, b); !aotSameDeep(x, y) {
					t.Errorf("%s of %s left %s, want %s", opName, name, reprOf(t, ts, x), reprOf(t, ts, y))
				}
			}
		}
	}
	for opName := range ops {
		if done[opName] < 10 && opName != "dict" || done[opName] < 2 {
			t.Errorf("%s: compiled code does only %d of the iterables", opName, done[opName])
		}
	}
}

// aotSameDeep is aotSameValue for two values that were made one by one: it
// compares lists, tuples and dicts item by item, and floats by their bits.
func aotSameDeep(a, b Value) bool {
	if a.O == nil || b.O == nil {
		return a.O == b.O
	}
	if a.O == floatObject && b.O == floatObject {
		return a.N == b.N
	}
	if a.O.ObType == &PyLong_Type && b.O.ObType == &PyLong_Type {
		return long_compare(a, b) == 0
	}
	if a.O.ObType == &PyDict_Type && b.O.ObType == &PyDict_Type {
		var i, j int
		var k, v, l, w Value
		for _PyDict_Next(a, &i, &k, &v, nil) {
			if !_PyDict_Next(b, &j, &l, &w, nil) || !aotSameDeep(k, l) || !aotSameDeep(v, w) {
				return false
			}
		}
		return !_PyDict_Next(b, &j, &l, &w, nil)
	}
	if typ := a.O.ObType; typ == b.O.ObType && (typ == &PyList_Type || typ == &PyTuple_Type) {
		x, y := aotItems(a), aotItems(b)
		if len(x) != len(y) {
			return false
		}
		for i := range x {
			if !aotSameDeep(x[i], y[i]) {
				return false
			}
		}
		return true
	}
	return aotSameValue(a, b)
}

// TestAOTRangeReversed compares the fields of the iterators of reversed ranges
// with what the interpreter's iterator gives.
func TestAOTRangeReversed(t *testing.T) {
	ts := listThreadState(t)
	ints := []int64{0, 1, -1, 2, 7, -10, math.MaxInt64, math.MaxInt64 - 3, math.MinInt64, math.MinInt64 + 3, 1 << 40}
	fast := 0
	for _, start := range ints {
		for _, stop := range ints {
			for _, step := range ints {
				if step == 0 {
					continue
				}
				r := AOTRangeOf(ts, start, stop, step)
				it := range_reverse(ts, r)
				if it.IsNULL() {
					t.Fatal(formatExceptionForPanic(ts))
				}
				next, by, length, ok := AOTRangeReversed(ts, start, stop, step)
				if ok != (it.O.ObType == &PyRangeIter_Type) {
					t.Errorf("range(%d, %d, %d): ok is %t", start, stop, step, ok)
				}
				if !ok {
					continue
				}
				fast++
				other := AOTRangeIterOf(next, by, length)
				for range 4 {
					x, y := PyIter_Next(ts, it), PyIter_Next(ts, other)
					if !aotSameValue(x, y) {
						t.Errorf("range(%d, %d, %d) reversed gives another int", start, stop, step)
					}
					if x.IsNULL() {
						break
					}
				}
			}
		}
	}
	if fast < 100 {
		t.Errorf("only %d of the iterators are of int64s", fast)
	}
}

// TestAOTIterBack takes a step of each iterator back whose item compiled code
// tests after it.
func TestAOTIterBack(t *testing.T) {
	ts := listThreadState(t)
	d := PyDict_New()
	for i := range int64(5) {
		PyDict_SetItem(ts, d, MakeInt(i), MakeInt(i*i))
	}
	PyDict_DelItem(ts, d, MakeInt(1))
	l := listFromSlice(setInts(4, 2, 9)).value()
	s := make_new_set(ts, &PySet_Type, l)
	for name, mk := range map[string]func() Value{
		"keys":     func() Value { return dictiter_new(asDict(d), &PyDictIterKey_Type) },
		"values":   func() Value { return dictiter_new(asDict(d), &PyDictIterValue_Type) },
		"items":    func() Value { return dictiter_new(asDict(d), &PyDictIterItem_Type) },
		"set":      func() Value { return set_iter(ts, s) },
		"reversed": func() Value { return AOTListReversed(ts, l) },
	} {
		a, b := mk(), mk()
		for steps := 0; ; steps++ {
			if _, state := AOTNext(ts, a); state == AOTIterItem {
				AOTIterBack(a)
			}
			x, state := AOTNext(ts, a)
			y := PyIter_Next(ts, b)
			if y.IsNULL() {
				if state != AOTIterEnd || steps < 3 {
					t.Errorf("%s: state %d after %d steps", name, state, steps)
				}
				break
			}
			if state != AOTIterItem || !aotSameDeep(x, y) {
				t.Fatalf("%s: %v in state %d, want %s", name, x, state, reprOf(t, ts, y))
			}
			if h, w := PyObject_LengthHint(ts, a, -1), PyObject_LengthHint(ts, b, -1); h != w {
				t.Errorf("%s: %d items left, want %d", name, h, w)
			}
		}
	}
}
