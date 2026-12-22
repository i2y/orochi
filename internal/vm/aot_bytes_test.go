package vm

import (
	"fmt"
	"math"
	"testing"
)

// The tests of the operations of compiled code on bytes and bytearrays are as
// those on strs (aot_str_test.go).

// aotByteStrings are bytes and equal bytearrays, one of which has dropped bytes
// at its start.
func aotByteStrings(ts *ThreadState) []Value {
	var vs []Value
	for _, s := range []string{"", "a", "\x00", "\xff", "ab", "abcabcabc", "hello world", "a,b,,c", "\xe3\x81\x82", "\xe3\x81", "é\xe9", "\xed\xa0\x80", "0123456789012345678901234567890123456789"} {
		vs = append(vs, PyBytes_FromString(s), PyByteArray_FromStringAndSize(ts, []byte(s), len(s)))
	}
	cut := PyByteArray_FromStringAndSize(ts, []byte("xxhello"), 7)
	PySequence_DelSlice(ts, cut, 0, 2)
	return append(vs, cut)
}

// aotListOf returns a new list of the items.
func aotListOf(ts *ThreadState, items ...Value) Value {
	return PySequence_List(ts, tupleFromRegs(items).value())
}

// aotSameBytes checks a result as aotSameStr does.
func aotSameBytes(t *testing.T, ts *ThreadState, name string, got Value, ok bool, want Value, args ...Value) {
	t.Helper()
	aotSameStr(t, ts, name, got, ok, want, args...)
	if ok && !want.IsNULL() && PyBytes_CheckExact(want) && len(asBytes(want).obSval) == 1 && Is(want, bytesCopy(aotOctets(want))) != Is(got, bytesCopy(aotOctets(want))) {
		t.Errorf("%s: another object for one byte", name)
	}
}

func TestAOTBytes(t *testing.T) {
	ts := listThreadState(t)
	all := aotByteStrings(ts)
	name := func(format string, args ...any) string {
		shown := make([]any, len(args))
		for i, a := range args {
			shown[i] = a
			if v, ok := a.(Value); ok {
				shown[i] = reprOf(t, ts, v)
			}
		}
		return fmt.Sprintf(format, shown...)
	}
	// same checks an int or a bool.
	same := func(what string, got, ok any, want Value) {
		t.Helper()
		var v Value
		switch got := got.(type) {
		case int64:
			v = MakeInt(got)
		case bool:
			v = PyBool_FromLong(got)
		}
		aotSameStr(t, ts, what, v, ok.(bool), want)
	}
	bounds := []int64{math.MinInt64, -41, -3, -1, 0, 1, 2, 7, 40, math.MaxInt64}
	for _, v := range all {
		size := AOTBytesLen
		item := AOTBytesItem
		if PyByteArray_CheckExact(v) {
			size, item = AOTByteArrayLen, AOTByteArrayItem
		}
		same(name("len(%s)", v), size(v), true, MakeInt(int64(PyObject_Size(ts, v))))
		for _, i := range bounds {
			got, ok := item(v, i)
			same(name("%s[%d]", v, i), got, ok, PyObject_GetItem(ts, v, MakeInt(i)))
			r, ok := AOTBytesRepeat(ts, v, min(i, 100))
			aotSameBytes(t, ts, name("%s * %d", v, min(i, 100)), r, ok, PyNumber_Multiply(ts, v, MakeInt(min(i, 100))), v)
			has, ok := AOTBytesHasInt(v, i)
			r = NULL
			if n := PySequence_Contains(ts, v, MakeInt(i)); n >= 0 {
				r = PyBool_FromLong(n != 0)
			}
			same(name("%d in %s", i, v), has, ok, r)
			for _, j := range bounds {
				for _, step := range []int64{math.MinInt64, -2, -1, 1, 2, 3, math.MaxInt64} {
					got, ok := AOTBytesSlice(ts, v, i, j, step)
					aotSameBytes(t, ts, name("%s[%d:%d:%d]", v, i, j, step), got, ok, PyObject_GetItem(ts, v, PySlice_New(MakeInt(i), MakeInt(j), MakeInt(step))), v)
				}
			}
		}
		if _, ok := AOTBytesSlice(ts, v, 0, 1, 0); ok {
			t.Error("a step of 0 is covered")
		}
		for encoding, codec := range []string{"utf-8", "ascii", "latin-1"} {
			got, ok := AOTBytesDecode(ts, v, encoding)
			aotSameStr(t, ts, name("%s.decode(%s)", v, codec), got, ok, PyObject_CallMethodOneArg(ts, v, PyUnicode_FromString("decode"), PyUnicode_FromString(codec)))
		}
		for _, w := range all {
			got, ok := AOTBytesConcat(ts, v, w)
			aotSameBytes(t, ts, name("%s + %s", v, w), got, ok, PyNumber_Add(ts, v, w), v, w)
			same(name("%s == %s", v, w), AOTBytesEq(v, w), true, PyObject_RichCompare(ts, v, w, Py_EQ))
			same(name("%s < %s", v, w), AOTBytesCompare(v, w) < 0, true, PyObject_RichCompare(ts, v, w, Py_LT))
			same(name("%s >= %s", v, w), AOTBytesCompare(v, w) >= 0, true, PyObject_RichCompare(ts, v, w, Py_GE))
			same(name("%s in %s", w, v), AOTBytesHas(v, w), true, PyBool_FromLong(PySequence_Contains(ts, v, w) == 1))
			for _, i := range bounds {
				for _, j := range bounds {
					call := func(method string) Value {
						return PyObject_CallMethodObjArgs(ts, v, PyUnicode_FromString(method), w, MakeInt(i), MakeInt(j))
					}
					same(name("%s.find(%s, %d, %d)", v, w, i, j), AOTBytesFind(v, w, i, j), true, call("find"))
					same(name("%s.rfind(%s, %d, %d)", v, w, i, j), AOTBytesFindLast(v, w, i, j), true, call("rfind"))
					same(name("%s.count(%s, %d, %d)", v, w, i, j), AOTBytesCount(v, w, i, j), true, call("count"))
					same(name("%s.startswith(%s, %d, %d)", v, w, i, j), AOTBytesStarts(v, w, i, j), true, call("startswith"))
					same(name("%s.endswith(%s, %d, %d)", v, w, i, j), AOTBytesEnds(v, w, i, j), true, call("endswith"))
				}
			}
			for _, items := range [][]Value{{}, {w}, {v, w}, {w, w, w}, {w, PyUnicode_FromString("a")}} {
				for _, seq := range []Value{tupleFromRegs(items).value(), aotListOf(ts, items...)} {
					if PyBytes_CheckExact(v) {
						got, ok := AOTBytesJoin(ts, v, seq)
						aotSameBytes(t, ts, name("%s.join(%s)", v, seq), got, ok, PyBytes_Join(ts, v, seq), w)
					}
				}
			}
		}
	}
	for encoding, codec := range []string{"utf-8", "ascii", "latin-1"} {
		for _, v := range aotTexts(ts) {
			got, ok := AOTStrEncode(ts, v, encoding)
			aotSameBytes(t, ts, name("%s.encode(%s)", v, codec), got, ok, PyObject_CallMethodOneArg(ts, v, PyUnicode_FromString("encode"), PyUnicode_FromString(codec)))
		}
	}
}

// TestAOTBytesOf checks bytes(x) and bytearray(x).
func TestAOTBytesOf(t *testing.T) {
	ts := listThreadState(t)
	large, _ := PyLong_FromString(ts, "99999999999999999999", 10)
	args := append(aotByteStrings(ts), MakeInt(0), MakeInt(3), MakeInt(-1), Py_True, large, aotListOf(ts), emptyTuple.value(),
		aotListOf(ts, MakeInt(1), Py_True, MakeInt(255)), tupleFromRegs([]Value{MakeInt(0), MakeInt(256)}).value(), aotListOf(ts, MakeInt(-1)))
	for _, x := range args {
		got, ok := AOTBytesOf(ts, x)
		aotSameBytes(t, ts, "bytes("+reprOf(t, ts, x)+")", got, ok, PyObject_CallOneArg(ts, valueOf(&PyBytes_Type), x), x)
		got, ok = AOTByteArrayOf(ts, x)
		aotSameBytes(t, ts, "bytearray("+reprOf(t, ts, x)+")", got, ok, PyObject_CallOneArg(ts, valueOf(&PyByteArray_Type), x), x)
	}
	// An item that the interpreter would call.
	if _, ok := AOTBytesOf(ts, aotListOf(ts, MakeFloat(1))); ok || PyErr_Occurred(ts) != nil {
		t.Error("a list of a float is covered")
	}
}

// TestAOTByteArray checks what changes a bytearray, one step after the other on
// two equal ones, and that nothing changes the size while a memoryview is
// there.
func TestAOTByteArray(t *testing.T) {
	ts := listThreadState(t)
	a, b := PyByteArray_FromStringAndSize(ts, nil, 0), PyByteArray_FromStringAndSize(ts, nil, 0)
	call := func(name string, args ...Value) Value {
		return PyObject_CallMethodObjArgs(ts, b, PyUnicode_FromString(name), args...)
	}
	check := func(what string, ok bool, want Value) {
		t.Helper()
		if raises := want.IsNULL(); ok == raises {
			t.Errorf("%s: %t, and the interpreter raises %t", what, ok, raises)
		}
		PyErr_Clear(ts)
		if x, y := reprOf(t, ts, a), reprOf(t, ts, b); x != y {
			t.Fatalf("%s: %s, want %s", what, x, y)
		}
	}
	for round := range 40 {
		for _, i := range []int64{int64(round), 255, 256, -1} {
			check("append", AOTByteArrayAppend(ts, a, i), call("append", MakeInt(i)))
		}
		for _, v := range []Value{PyBytes_FromString(""), PyBytes_FromString("some bytes"), PyByteArray_FromStringAndSize(ts, []byte("more"), 4)} {
			check("extend", AOTByteArrayExtend(ts, a, v), call("extend", v))
		}
		for _, i := range []int64{0, -1, 5, 1000000, -1000000} {
			got, known := AOTByteArrayItem(a, i)
			ok := AOTByteArrayPop(ts, a, i)
			want := call("pop", MakeInt(i))
			if ok != known || ok && !want.IsNULL() && !Is(MakeInt(got), want) {
				t.Errorf("pop(%d): %d", i, got)
			}
			check("pop", ok, want)
			for _, x := range []int64{7, 256, -1} {
				want := Py_None
				if PyObject_SetItem(ts, b, MakeInt(i), MakeInt(x)) < 0 {
					want = NULL
				}
				check("store", AOTByteArrayStore(a, i, x), want)
			}
		}
	}
	view := PyMemoryView_FromObject(ts, a)
	before := reprOf(t, ts, a)
	if AOTByteArrayAppend(ts, a, 1) || AOTByteArrayExtend(ts, a, PyBytes_FromString("x")) || AOTByteArrayClear(ts, a) || AOTByteArrayExtend(ts, a, a) {
		t.Error("the size changes with a memoryview")
	}
	if AOTByteArrayPop(ts, a, 0) || PyErr_Occurred(ts) != nil || reprOf(t, ts, a) != before {
		t.Error("pop with a memoryview")
	}
	if !AOTByteArrayStore(a, 0, 1) {
		t.Error("no store with a memoryview")
	}
	PyObject_CallMethodNoArgs(ts, view, PyUnicode_FromString("release"))
	check("clear", AOTByteArrayClear(ts, a), call("clear"))
	check("pop", false, call("pop"))
}

// TestAOTBytesIter checks the iterators, whose steps the interpreter goes on
// with.
func TestAOTBytesIter(t *testing.T) {
	ts := listThreadState(t)
	for _, v := range aotByteStrings(ts) {
		next := AOTBytesNext
		if PyByteArray_CheckExact(v) {
			next = AOTByteArrayNext
		}
		it := PyObject_GetIter(ts, v)
		for index := int64(0); ; index++ {
			seq, at, ok := AOTBytesIterFields(it)
			if !ok || !Is(seq, v) || at != index {
				t.Fatalf("%s: fields %d, %t", reprOf(t, ts, v), at, ok)
			}
			rest := reprOf(t, ts, PySequence_List(ts, AOTBytesIter(v, index)))
			own := PyObject_GetIter(ts, v)
			AOTSetBytesIterIndex(own, index)
			if got := reprOf(t, ts, PySequence_List(ts, own)); got != rest {
				t.Errorf("%s at %d: %s and %s", reprOf(t, ts, v), index, rest, got)
			}
			got, more := next(v, index)
			want := PyIter_Next(ts, it)
			if more == want.IsNULL() || more && !Is(MakeInt(got), want) {
				t.Fatalf("%s at %d: %d, %t", reprOf(t, ts, v), index, got, more)
			}
			if !more {
				break
			}
		}
		if seq, at, ok := AOTBytesIterFields(it); !ok || !seq.IsNULL() || at != -1 {
			t.Errorf("%s: exhausted: %d, %t", reprOf(t, ts, v), at, ok)
		}
		done := AOTBytesIter(v, -1)
		if r := PyIter_Next(ts, done); !r.IsNULL() {
			t.Error("an exhausted iterator goes on")
		}
	}
	if _, _, ok := AOTBytesIterFields(MakeInt(1)); ok {
		t.Error("an int is an iterator")
	}
}

// TestAOTBytesMethods checks the methods of bytes that make other ones.
func TestAOTBytesMethods(t *testing.T) {
	ts := listThreadState(t)
	var all []Value
	for _, v := range append(aotByteStrings(ts), PyBytes_FromString(" a\tB  c\n"), PyBytes_FromString("a\nb\r\nc\r"), PyBytes_FromString("aXbXc"), PyBytes_FromString("X"), PyBytes_FromString(" ")) {
		if PyBytes_CheckExact(v) {
			all = append(all, v)
		}
	}
	for _, v := range all {
		call := func(name string, args ...Value) Value {
			return PyObject_CallMethodObjArgs(ts, v, PyUnicode_FromString(name), args...)
		}
		// same compares the types, the values, and which objects are v or are
		// shared.
		same := func(name string, got Value, ok bool, want Value, args ...Value) {
			t.Helper()
			what := fmt.Sprintf("%s.%s%s", reprOf(t, ts, v), name, reprOf(t, ts, tupleFromRegs(args).value()))
			if want.IsNULL() {
				if PyErr_Clear(ts); ok {
					t.Errorf("%s does not raise", what)
				}
				return
			}
			if !ok || PyErr_Occurred(ts) != nil {
				t.Fatalf("%s is not covered", what)
			}
			if got.O.ObType != want.O.ObType || reprOf(t, ts, got) != reprOf(t, ts, want) || Is(got, v) != Is(want, v) {
				t.Errorf("%s: %s, want %s", what, reprOf(t, ts, got), reprOf(t, ts, want))
			}
		}
		strip := func(name string, f func(*ThreadState, Value, Value) Value, set Value) {
			same(name, f(ts, v, set), true, call(name, set), set)
		}
		strips := func(set Value) {
			strip("strip", AOTBytesStrip, set)
			strip("lstrip", AOTBytesStripLeft, set)
			strip("rstrip", AOTBytesStripRight, set)
		}
		splits := func(sep Value) {
			for _, most := range []int64{-1, 0, 1, 2, 100} {
				got, ok := AOTBytesSplit(ts, v, sep, most)
				same("split", got, ok, call("split", sep, MakeInt(most)), sep, MakeInt(most))
				got, ok = AOTBytesSplitRight(ts, v, sep, most)
				same("rsplit", got, ok, call("rsplit", sep, MakeInt(most)), sep, MakeInt(most))
			}
		}
		strips(Py_None)
		splits(Py_None)
		got, ok := AOTBytesUpper(ts, v)
		same("upper", got, ok, call("upper"))
		got, ok = AOTBytesLower(ts, v)
		same("lower", got, ok, call("lower"))
		got, ok = AOTBytesHex(ts, v)
		same("hex", got, ok, call("hex"))
		for _, ends := range []bool{false, true} {
			got, ok := AOTBytesSplitLines(ts, v, ends)
			same("splitlines", got, ok, call("splitlines", PyBool_FromLong(ends)), PyBool_FromLong(ends))
		}
		for _, w := range all {
			strips(w)
			splits(w)
			strip("removeprefix", AOTBytesRemovePrefix, w)
			strip("removesuffix", AOTBytesRemoveSuffix, w)
			got, ok := AOTBytesPartition(ts, v, w)
			same("partition", got, ok, call("partition", w), w)
			got, ok = AOTBytesPartitionRight(ts, v, w)
			same("rpartition", got, ok, call("rpartition", w), w)
			for _, new := range []string{"", "Y", "long"} {
				for _, most := range []int64{-1, 0, 1, 5} {
					new := PyBytes_FromString(new)
					got, ok := AOTBytesReplace(ts, v, w, new, most)
					same("replace", got, ok, call("replace", w, new, MakeInt(most)), w, new, MakeInt(most))
				}
			}
		}
	}
}
