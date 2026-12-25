package vm

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

// aotDictState is what a program can see of a dict: its entries in their
// order, the deleted ones too, and the size of its table.
type aotDictState struct {
	used, log2, entries, usable int
	kind                        DictKeysKind
	items                       []Value
}

func aotDictStateOf(v Value) aotDictState {
	d := asDict(v)
	dk := d.maKeys
	s := aotDictState{d.maUsed, int(dk.dkLog2Size), int(dk.dkNentries), int(dk.dkUsable), dk.dkKind, nil}
	for i := range int(dk.dkNentries) {
		s.items = append(s.items, dk.key(i), dk.slot(i).meValue)
	}
	return s
}

// aotSameValue reports whether two results are the same: the same objects, or
// strs, tuples, lists, dicts and sets with the same contents.
func aotSameValue(a, b Value) bool {
	switch {
	case a.O == nil || b.O == nil:
		return a.O == b.O
	case Is(a, b):
		return true
	case a.O.ObType != b.O.ObType:
		return false
	}
	switch a.O.ObType {
	case &PyUnicode_Type:
		return unicode_eq(asStr(a), asStr(b))
	case &PyTuple_Type, &PyList_Type:
		return aotSameItems(aotItems(a), aotItems(b))
	case &PyDict_Type:
		x, y := aotDictStateOf(a), aotDictStateOf(b)
		return x.used == y.used && x.log2 == y.log2 && x.entries == y.entries && x.usable == y.usable && x.kind == y.kind && aotSameItems(x.items, y.items)
	case &PySet_Type, &PyFrozenSet_Type:
		x, y := asSet(a), asSet(b)
		if x.used != y.used || x.fill != y.fill || x.mask != y.mask {
			return false
		}
		for i, e := range x.table {
			if e.key.hash() != y.table[i].key.hash() || !aotSameValue(e.key.value(), y.table[i].key.value()) {
				return false
			}
		}
		return true
	}
	return false
}

func aotSameItems(a, b []Value) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !aotSameValue(a[i], b[i]) {
			return false
		}
	}
	return true
}

func TestAOTDictOps(t *testing.T) {
	ts := listThreadState(t)
	pool := aotPool(t, ts)
	str := func(s string) Value { return PyUnicode_FromString(s) }
	store := func(d, k, v Value) {
		t.Helper()
		if PyDict_SetItem(ts, d, k, v) != 0 {
			t.Fatal(formatExceptionForPanic(ts))
		}
	}
	var words []Value
	for _, w := range []string{"a", "ab", "b", "日本"} {
		words = append(words, str(w), str(w+"!"))
	}
	// The makers of the dicts, each called twice for each operation.
	dicts := map[string]func() Value{
		"empty": PyDict_New,
		"strs": func() Value {
			d := PyDict_New()
			for i := 0; i < len(words); i += 2 {
				store(d, words[i], words[i+1])
			}
			return d
		},
		"ints": func() Value {
			d := PyDict_New()
			for i := range int64(5) {
				store(d, MakeInt(i), MakeInt(-i))
			}
			return d
		},
		// Every key of the pool that has a hash, with holes.
		"all": func() Value {
			d := PyDict_New()
			for i, k := range pool[:len(pool)-1] {
				if PyDict_SetItem(ts, d, k, MakeInt(int64(i))) != 0 {
					PyErr_Clear(ts)
				}
			}
			for _, i := range []int{1, 13, 30} {
				if PyDict_DelItem(ts, d, pool[i]) != 0 {
					PyErr_Clear(ts)
				}
			}
			return d
		},
		"full": func() Value {
			d := PyDict_New()
			for i := range int64(341) {
				store(d, MakeInt(i*1024), Py_None)
			}
			return d
		},
	}
	type op struct {
		name   string
		fast   func(d Value) (Value, bool)
		interp func(d Value) Value
	}
	method := func(name string, args ...Value) func(d Value) Value {
		return func(d Value) Value { return listCallKw(ts, d, name, args, nil) }
	}
	ops := func(k, v, other Value) []op {
		return []op{
			{"get", func(d Value) (Value, bool) {
				w, found, ok := AOTDictFind(ts, d, k)
				if !found {
					w = v
				}
				return w, ok
			}, method("get", k, v)},
			{"item", func(d Value) (Value, bool) { w, found, ok := AOTDictFind(ts, d, k); return w, ok && found },
				func(d Value) Value { return PyObject_GetItem(ts, d, k) }},
			{"store", func(d Value) (Value, bool) { return aotOnly(AOTDictStore(ts, d, k, v)) },
				func(d Value) Value { return listNone(PyObject_SetItem(ts, d, k, v)) }},
			{"delete", func(d Value) (Value, bool) { return aotOnly(AOTDictDelete(ts, d, k)) },
				func(d Value) Value { return listNone(PyObject_DelItem(ts, d, k)) }},
			{"update", func(d Value) (Value, bool) { return aotOnly(AOTDictUpdate(ts, d, other)) }, method("update", other)},
			{"update itself", func(d Value) (Value, bool) { return aotOnly(AOTDictUpdate(ts, d, d)) },
				func(d Value) Value { return listCallKw(ts, d, "update", []Value{d}, nil) }},
			{"clear", func(d Value) (Value, bool) { return aotOnly(AOTDictClear(d)) }, method("clear")},
			{"copy", func(d Value) (Value, bool) { return AOTDictCopy(ts, d) }, method("copy")},
			{"display", func(d Value) (Value, bool) { return AOTDictOf(ts, k, v, MakeInt(1), k, k, Py_None) },
				func(d Value) Value {
					e := PyDict_New()
					for _, kv := range [][2]Value{{k, v}, {MakeInt(1), k}, {k, Py_None}} {
						if PyDict_SetItem(ts, e, kv[0], kv[1]) != 0 {
							return NULL
						}
					}
					return e
				}},
		}
	}
	keys := append([]Value{str("new"), str("a"), str("日本"), MakeInt(3), MakeInt(1024), MakeInt(77)}, pool...)
	done, left := map[string]int{}, map[string]int{}
	for name, mk := range dicts {
		for otherName, mkOther := range dicts {
			if otherName == "full" {
				continue
			}
			for ki, k := range keys {
				if ki > 8 && otherName != "ints" {
					// The other dict matters for update alone.
					break
				}
				for _, op := range ops(k, str("value"), mkOther()) {
					where := func() string {
						return fmt.Sprintf("%s of %s with %s and %s", op.name, name, reprOf(t, ts, k), otherName)
					}
					a, b := mk(), mk()
					before := aotDictStateOf(a)
					got, ok := op.fast(a)
					if PyErr_Occurred(ts) != nil {
						t.Fatalf("%s: an exception is set", where())
					}
					want := op.interp(b)
					raised := want.IsNULL()
					if raised {
						PyErr_Clear(ts)
					}
					if !ok {
						left[op.name]++
						if !aotSameItems(aotDictStateOf(a).items, before.items) {
							t.Errorf("%s: not done, and the dict changed", where())
						}
						if !raised && aotKnown(k) && name != "all" && otherName != "all" {
							t.Errorf("%s: not done", where())
						}
						continue
					}
					done[op.name]++
					if raised {
						t.Errorf("%s: done, and the interpreter raises", where())
					} else if !aotSameValue(got, want) {
						t.Errorf("%s: %s, want %s", where(), reprOf(t, ts, got), reprOf(t, ts, want))
					} else if !aotSameValue(a, b) {
						t.Errorf("%s: the dict is\n%s, want\n%s", where(), reprOf(t, ts, a), reprOf(t, ts, b))
					}
				}
			}
		}
	}
	for _, op := range ops(Py_None, Py_None, PyDict_New()) {
		if done[op.name] == 0 {
			t.Errorf("%s was never done", op.name)
		}
	}
	for _, name := range []string{"get", "item", "store", "delete", "display"} {
		if left[name] == 0 {
			t.Errorf("%s was never left to the interpreter", name)
		}
	}
}

// aotTestKey is a key with an __eq__ of its own and the hash v.
type aotTestKey struct {
	Object
	v Py_hash_t
}

var (
	aotTestKeyType     TypeObject
	aotTestKeyCompares int
)

func init() {
	aotTestKeyType = TypeObject{
		TpName:      "aotTestKey",
		TpBasicsize: 24,
		TpFlags:     Py_TPFLAGS_DEFAULT,
		TpHash:      func(ts *ThreadState, self Value) Py_hash_t { return cast[aotTestKey](self.O).v },
		TpRichcompare: func(ts *ThreadState, a, b Value, op int) Value {
			aotTestKeyCompares++
			return Py_NotImplemented
		},
		layout: layoutOf[aotTestKey](0),
	}
	registerStaticType(&aotTestKeyType)
}

// A key whose == can run Python code and that has the hash of the key that is
// looked up stops the operation; one of another hash does not matter.
func TestAOTDictCollision(t *testing.T) {
	ts := listThreadState(t)
	if aotTestKeyType.TpFlags&Py_TPFLAGS_READY == 0 && PyType_Ready(ts, &aotTestKeyType) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	const hash = 77
	key := valueOf(&aotTestKey{Object: Object{ObType: &aotTestKeyType}, v: hash})
	d, s := PyDict_New(), make_new_set(ts, &PySet_Type, NULL)
	if PyDict_SetItem(ts, d, key, Py_None) != 0 || set_add_key(ts, asSet(s), key) != 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	same, other := MakeInt(hash), MakeInt(hash+1)
	compares := aotTestKeyCompares
	if _, _, ok := AOTDictFind(ts, d, same); ok {
		t.Error("the lookup of a key with the hash of an unknown key is done")
	}
	if AOTDictStore(ts, d, same, Py_None) || AOTDictDelete(ts, d, same) {
		t.Error("a dict changed after a comparison with an unknown key")
	}
	if _, ok := AOTSetHas(ts, s, same); ok || AOTSetPut(ts, s, same) {
		t.Error("the set compared an unknown key")
	}
	if _, ok := AOTSetDiscard(ts, s, same); ok {
		t.Error("the set removed a key after a comparison with an unknown key")
	}
	if _, found, ok := AOTDictFind(ts, d, other); found || !ok || !AOTDictStore(ts, d, other, Py_None) || !AOTSetPut(ts, s, other) {
		t.Error("an unknown key of another hash stops an operation")
	}
	if AOTDictUpdate(ts, d, d); asDict(d).maUsed != 2 || asSet(s).used != 2 {
		t.Errorf("%d keys and %d elements, want 2", asDict(d).maUsed, asSet(s).used)
	}
	e := PyDict_New()
	if AOTDictUpdate(ts, e, d) || AOTDictUpdate(ts, d, dictOfInt(ts, hash)) || asDict(e).maUsed != 0 || asDict(d).maUsed != 2 {
		t.Error("an update with an unknown key is done")
	}
	if aotTestKeyCompares != compares {
		t.Errorf("%d comparisons were made", aotTestKeyCompares-compares)
	}
	if PyDict_Contains(ts, d, same) != 0 || aotTestKeyCompares == compares {
		t.Error("the interpreter does not compare the keys, so the test shows nothing")
	}
}

// dictOfInt is {i: None}.
func dictOfInt(ts *ThreadState, i int64) Value {
	d := PyDict_New()
	PyDict_SetItem(ts, d, MakeInt(i), Py_None)
	return d
}

func TestAOTSetOps(t *testing.T) {
	ts := listThreadState(t)
	pool := aotPool(t, ts)
	sets := map[string][]Value{"empty": nil, "ints": setInts(1, 2, 3, 1024, 2048), "full": setInts(listRange(0, 76, 1)...), "all": nil}
	for _, k := range pool[:len(pool)-1] {
		if PyObject_Hash(ts, k) == -1 {
			PyErr_Clear(ts)
			continue
		}
		sets["all"] = append(sets["all"], k)
	}
	for name, items := range sets {
		mk := func() Value {
			s := make_new_set(ts, &PySet_Type, listFromSlice(append([]Value{Py_None}, items...)).value())
			if s.IsNULL() || set_discard_key(ts, asSet(s), Py_None) < 0 {
				t.Fatal(formatExceptionForPanic(ts))
			}
			return s
		}
		// more are items to add: k and some ints, in a list or a set.
		more := func(k Value, set bool) Value {
			l := listFromSlice(append(setInts(7, 1, 1025, 4097), k)).value()
			if PyObject_Hash(ts, k) == -1 {
				PyErr_Clear(ts)
				set = false
			}
			if set {
				return make_new_set(ts, &PySet_Type, l)
			}
			return l
		}
		for _, k := range pool {
			for _, op := range []struct {
				name   string
				fast   func(s Value) (Value, bool)
				interp func(s Value) Value
			}{
				{"add", func(s Value) (Value, bool) { return aotOnly(AOTSetPut(ts, s, k)) },
					func(s Value) Value { return listNone(set_add_key(ts, asSet(s), k)) }},
				{"in", func(s Value) (Value, bool) { r, ok := AOTSetHas(ts, s, k); return PyBool_FromLong(r), ok },
					func(s Value) Value {
						if r := set_contains_key(ts, asSet(s), k); r >= 0 {
							return PyBool_FromLong(r != 0)
						}
						return NULL
					}},
				{"discard", func(s Value) (Value, bool) { r, ok := AOTSetDiscard(ts, s, k); return PyBool_FromLong(r), ok },
					func(s Value) Value {
						if r := set_discard_key(ts, asSet(s), k); r >= 0 {
							return PyBool_FromLong(r != 0)
						}
						return NULL
					}},
				{"clear", func(s Value) (Value, bool) { AOTSetClear(s); return Py_None, true },
					func(s Value) Value { return set_clear(ts, s) }},
				{"update list", func(s Value) (Value, bool) { return aotOnly(AOTSetUpdate(ts, s, more(k, false))) },
					func(s Value) Value { return listNone(set_update_internal(ts, asSet(s), more(k, false))) }},
				{"update set", func(s Value) (Value, bool) { return aotOnly(AOTSetUpdate(ts, s, more(k, true))) },
					func(s Value) Value { return listNone(set_update_internal(ts, asSet(s), more(k, true))) }},
				{"copy", func(s Value) (Value, bool) { return AOTSetFrom(ts, s) },
					func(s Value) Value { return make_new_set(ts, &PySet_Type, s) }},
				{"display", func(s Value) (Value, bool) { return AOTSetOf(ts, append(items[:len(items):len(items)], k)...) },
					func(s Value) Value {
						return make_new_set(ts, &PySet_Type, tupleFromSlice(append(items[:len(items):len(items)], k)).value())
					}},
			} {
				a, b := mk(), mk()
				got, ok := op.fast(a)
				if PyErr_Occurred(ts) != nil {
					t.Fatalf("%s of %s with %s: an exception is set", op.name, name, reprOf(t, ts, k))
				}
				want := op.interp(b)
				raised := want.IsNULL()
				if raised {
					PyErr_Clear(ts)
				}
				if !ok {
					if strings.HasPrefix(op.name, "update") {
						// Some of the items may be in the set: the interpreter
						// begins again.
						if again := op.interp(a); again.IsNULL() != raised || !aotSameValue(a, b) {
							t.Errorf("%s of %s with %s: %s after the interpreter went on, want %s", op.name, name,
								reprOf(t, ts, k), reprOf(t, ts, a), reprOf(t, ts, b))
						}
						PyErr_Clear(ts)
						continue
					}
					if !aotSameValue(a, mk()) {
						t.Errorf("%s of %s with %s: not done, and the set changed", op.name, name, reprOf(t, ts, k))
					}
					if !raised && aotKnown(k) {
						t.Errorf("%s of %s with %s: not done", op.name, name, reprOf(t, ts, k))
					}
				} else if raised || !aotSameValue(got, want) || !aotSameValue(a, b) {
					t.Errorf("%s of %s with %s: %s and %s, want %s and %s", op.name, name, reprOf(t, ts, k),
						reprOf(t, ts, got), reprOf(t, ts, a), setOutcome(t, ts, want), reprOf(t, ts, b))
				}
			}
		}
	}
}

// The steps of the iterators, until their ends and past them, next to those of
// the interpreter's.
func TestAOTIterators(t *testing.T) {
	ts := listThreadState(t)
	iter := func(v Value) Value {
		it := PyObject_GetIter(ts, v)
		if it.IsNULL() {
			t.Fatal(formatExceptionForPanic(ts))
		}
		return it
	}
	call := func(typ *TypeObject, args ...Value) Value {
		v := PyObject_Vectorcall(ts, typeValue(typ), args, nil)
		if v.IsNULL() {
			t.Fatal(formatExceptionForPanic(ts))
		}
		return v
	}
	list := func() Value { return listFromSlice([]Value{MakeInt(4), Py_None, MakeFloat(2)}).value() }
	dict := func() Value {
		d := PyDict_New()
		for i := range int64(4) {
			PyDict_SetItem(ts, d, MakeInt(i), MakeInt(i*i))
		}
		PyDict_DelItem(ts, d, MakeInt(1))
		return d
	}
	view := func(name string) Value { return listCallKw(ts, dict(), name, nil, nil) }
	set := func() Value { return make_new_set(ts, &PySet_Type, list()) }
	rng := func(n int64) Value { return AOTRangeIter(5, -2, n) }
	str := PyUnicode_FromString
	makers := map[string]func() Value{
		"list": func() Value { return iter(list()) }, "tuple": func() Value { return iter(PyTuple_Pack(Py_None, Py_True)) },
		"range": func() Value { return rng(3) }, "dict": func() Value { return iter(dict()) },
		"keys": func() Value { return iter(view("keys")) }, "values": func() Value { return iter(view("values")) },
		"items": func() Value { return iter(view("items")) }, "set": func() Value { return iter(set()) },
		"frozenset": func() Value { return iter(make_new_frozenset(ts, &PyFrozenSet_Type, list())) },
		"str":       func() Value { return iter(str("abc")) }, "wide": func() Value { return iter(str("日本é")) },
		"reversed":            func() Value { return listCallKw(ts, list(), "__reversed__", nil, nil) },
		"enumerate":           func() Value { return call(&PyEnum_Type, list()) },
		"enumerate from 7":    func() Value { return call(&PyEnum_Type, str("ab"), MakeInt(7)) },
		"enumerate items":     func() Value { return call(&PyEnum_Type, view("items")) },
		"enumerate enumerate": func() Value { return call(&PyEnum_Type, call(&PyEnum_Type, set())) },
		"zip":                 func() Value { return call(&PyZip_Type, list(), str("abcd")) },
		"zip shorter":         func() Value { return call(&PyZip_Type, list(), str("a")) },
		"zip of three":        func() Value { return call(&PyZip_Type, rng(5), dict(), set()) },
		"zip of one":          func() Value { return call(&PyZip_Type, list()) },
		"zip twice":           func() Value { it := iter(str("abcde")); return call(&PyZip_Type, it, it) },
	}
	for name, mk := range makers {
		a, b, c := mk(), mk(), mk()
		_, _, state := AOTPairNext(ts, mk())
		pairs := state != AOTIterStop
		for i := range 8 {
			got, state := AOTNext(ts, a)
			want := PyIter_Next(ts, b)
			if PyErr_Occurred(ts) != nil {
				t.Fatalf("%s: %s", name, formatExceptionForPanic(ts))
			}
			if want.IsNULL() != (state == AOTIterEnd) || state == AOTIterStop || !aotSameValue(got, want) {
				t.Errorf("%s, step %d: %v in state %d, want %v", name, i, got, state, want)
			}
			if !pairs {
				continue
			}
			x, y, state := AOTPairNext(ts, c)
			if want.IsNULL() != (state == AOTIterEnd) || state == AOTIterItem && !aotSameValue(PyTuple_Pack(x, y), want) {
				t.Errorf("%s, step %d of pairs: %v, %v in state %d, want %v", name, i, x, y, state, want)
			}
		}
	}

	// Another key in the place of one that the iterator took.
	for _, v := range []func(d Value) Value{iter, func(d Value) Value { return call(&PyEnum_Type, d) }, func(d Value) Value { return call(&PyZip_Type, d, list()) }} {
		d := dictOfInt(ts, 1)
		it := v(d)
		_, first := AOTNext(ts, it)
		PyDict_DelItem(ts, d, MakeInt(1))
		PyDict_SetItem(ts, d, MakeInt(2), Py_None)
		if _, state := AOTNext(ts, it); first != AOTIterItem || state != AOTIterStop {
			t.Errorf("%s of a dict with another key: states %d and %d", Py_TYPE(it).TpName, first, state)
		}
		if v := PyIter_Next(ts, it); !v.IsNULL() || PyErr_Occurred(ts) == nil {
			t.Errorf("the interpreter does not raise: %s", reprOf(t, ts, v))
		}
		PyErr_Clear(ts)
	}

	// A dict or a set that changes: the step is the interpreter's, and
	// nothing is done before it.
	d, s := dict(), set()
	for name, v := range map[string]Value{"dict": iter(d), "items": iter(listCallKw(ts, d, "items", nil, nil)), "set": iter(s),
		"enumerate": call(&PyEnum_Type, d), "zip": call(&PyZip_Type, list(), d), "zip set": call(&PyZip_Type, list(), s)} {
		if _, state := AOTNext(ts, v); state != AOTIterItem {
			t.Fatalf("%s: state %d", name, state)
		}
		used := asDict(d).maUsed
		asDict(d).maUsed++
		asSet(s).used++
		_, state := AOTNext(ts, v)
		_, _, pair := AOTPairNext(ts, v)
		asDict(d).maUsed = used
		asSet(s).used--
		if state != AOTIterStop || pair != AOTIterStop {
			t.Errorf("%s changed: states %d and %d", name, state, pair)
		}
		got, state := AOTNext(ts, v)
		if state != AOTIterItem {
			t.Errorf("%s: after the stop, %v in state %d", name, got, state)
		}
	}
}

// TestAOTComparisonRoom compares, searches and looks up where one more count in
// the recursion of C code raises: compiled code must stop there, and only there,
// where the interpreter raises.
func TestAOTComparisonRoom(t *testing.T) {
	ts := newInitializedThreadState(t)
	big, _ := PyLong_FromString(ts, "18446744073709551616", 10)
	values := []Value{MakeInt(3), MakeInt(4), MakeInt(math.MinInt64), big, MakeFloat(3), MakeFloat(1 << 63), MakeFloat(-(1 << 63) * 1.5), Py_True, Py_None,
		PyUnicode_FromString("a"), PyUnicode_FromString("bc")}
	saved := ts.cRecursionRemaining
	defer func() { ts.cRecursionRemaining = saved }()
	// The count of compiled code is one more than the interpreter's.
	interpreter := func(f func() Value) (Value, bool) {
		ts.cRecursionRemaining = 1
		r := f()
		ts.cRecursionRemaining = saved
		if !r.IsNULL() {
			return r, true
		}
		raised := PyErr_ExceptionMatches(ts, PyExc_RecursionError)
		PyErr_Clear(ts)
		return r, !raised
	}
	name := func(v Value) string { return asStr(PyObject_Repr(ts, v)).goString() }
	truth := func(i int) Value {
		if i < 0 {
			return NULL
		}
		return PyBool_FromLong(i != 0)
	}
	check := func(what string, a, b Value, compiled func() (Value, bool), f func() Value) {
		t.Helper()
		want, free := interpreter(f)
		ts.cRecursionRemaining = 2
		got, ok := compiled()
		ts.cRecursionRemaining = saved
		if ok != free || ok && !Is(got, want) {
			t.Errorf("%s of %s and %s: compiled %v, interpreted %v", what, name(a), name(b), ok, free)
		}
	}
	has := func(r, ok bool) (Value, bool) { return PyBool_FromLong(r), ok }
	for _, a := range values {
		for _, b := range values {
			check("==", a, b, func() (Value, bool) {
				r, ok := AOTCompareSafe(ts, Py_EQ, a, b)
				return PyBool_FromLong(r), ok && AOTCompareOpRoom(ts, a, b)
			}, func() Value { return richCompareSlow(ts, a, b, Py_EQ) })
			list := AOTBuildList(b)
			check("in a list", a, b, func() (Value, bool) { return has(AOTSeqHas(ts, list, a)) }, func() Value { return truth(PySequence_Contains(ts, list, a)) })
			if a.O == b.O && a.O == smallIntObject || Is(a, b) || aotClassOf(a) == aotNumber && aotClassOf(b) == aotNumber {
				check("min", a, b, func() (Value, bool) {
					r, ok := AOTCompareSafe(ts, Py_LT, b, a)
					return PyBool_FromLong(r), ok && AOTMinMaxRoom(ts, b, a)
				}, func() Value { return truth(PyObject_RichCompareBool(ts, b, a, Py_LT)) })
			}
			set := PySet_New(ts, list)
			check("in a set", a, b, func() (Value, bool) { return has(AOTSetHas(ts, set, a)) }, func() Value { return truth(PySequence_Contains(ts, set, a)) })
			dict := PyDict_New()
			PyDict_SetItem(ts, dict, b, Py_None)
			check("in a dict", a, b, func() (Value, bool) {
				_, found, ok := AOTDictFind(ts, dict, a)
				return PyBool_FromLong(found), ok
			}, func() Value { return truth(PySequence_Contains(ts, dict, a)) })
		}
	}
}
