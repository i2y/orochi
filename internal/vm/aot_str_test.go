package vm

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

// The tests of the operations of compiled code on strs make each one next to
// the function of the interpreter, on equal operands. A result must be equal,
// and the same object where the interpreter's is an operand or a shared str;
// where the operation reports that it does not cover the operands, the
// interpreter must raise.

// aotTexts are strs of each width of characters, with surrogates, and the
// ones that the interpreter shares.
func aotTexts(ts *ThreadState) []Value {
	var vs []Value
	for _, s := range []string{
		"", "a", "b", "é", "あ", "\U0001f600", "\xed\xa0\x80", "ab", "aé", "aあ", "a\U0001f600b", "hello world", "a,b,,c",
		"  x\ty \n", "日本語日本", "abcabcabc", "\x00", "-12", "Straße", "ǅΣ", strings.Repeat("xy", 40), strings.Repeat("あ", 40),
	} {
		vs = append(vs, PyUnicode_FromString(s))
	}
	// Equal strs that are other objects, one of them with room after it.
	joined := PyUnicode_Concat(ts, PyUnicode_Concat(ts, vs[11], vs[7]), vs[7])
	return append(vs, joined, PyUnicode_Concat(ts, vs[1], vs[2]))
}

// aotIsShared reports whether v is a str that the interpreter does not make
// anew.
func aotIsShared(v Value) bool {
	s := asStr(v)
	return s == unicode_empty || len(s.data) == 1 && s == latin1[s.data[0]]
}

// aotSameStr checks that the result got of name, which is covered when ok,
// is what the interpreter's result want is, for the operands args.
func aotSameStr(t *testing.T, ts *ThreadState, name string, got Value, ok bool, want Value, args ...Value) {
	t.Helper()
	if want.IsNULL() {
		PyErr_Clear(ts)
		if ok {
			t.Errorf("%s: %s, and the interpreter raises", name, reprOf(t, ts, got))
		}
		return
	}
	switch {
	case !ok:
		t.Errorf("%s: not covered", name)
	case PyErr_Occurred(ts) != nil:
		t.Fatalf("%s: an exception is set", name)
	case Py_TYPE(got) != Py_TYPE(want) || reprOf(t, ts, got) != reprOf(t, ts, want):
		t.Errorf("%s: %s, want %s", name, reprOf(t, ts, got), reprOf(t, ts, want))
	case PyUnicode_Check(want) && aotIsShared(want) != aotIsShared(got):
		t.Errorf("%s: shared %t, want %t", name, aotIsShared(got), aotIsShared(want))
	}
	for i, a := range args {
		if Is(got, a) != Is(want, a) {
			t.Errorf("%s: is operand %d: %t, want %t", name, i, Is(got, a), Is(want, a))
		}
	}
}

func TestAOTStrItems(t *testing.T) {
	ts := listThreadState(t)
	bounds := []int64{math.MinInt64, math.MinInt64 + 1, -41, -5, -3, -2, -1, 0, 1, 2, 4, 9, 40, 100, math.MaxInt64}
	for _, v := range aotTexts(ts) {
		repr := reprOf(t, ts, v)
		n := int64(PyUnicode_GET_LENGTH(asStr(v)))
		if AOTStrLen(v) != n || AOTStrTruth(v) != (n != 0) {
			t.Errorf("%s: length %d, truth %t", repr, AOTStrLen(v), AOTStrTruth(v))
		}
		for _, i := range bounds {
			got, ok := AOTStrItem(ts, v, i)
			aotSameStr(t, ts, fmt.Sprintf("%s[%d]", repr, i), got, ok, unicode_subscript(ts, v, MakeInt(i)), v)
			for _, j := range bounds {
				want := unicode_subscript(ts, v, PySlice_New(MakeInt(i), MakeInt(j), NULL))
				aotSameStr(t, ts, fmt.Sprintf("%s[%d:%d]", repr, i, j), AOTStrSub(v, i, j), true, want, v)
				for _, step := range []int64{math.MinInt64, -3, -1, 0, 1, 2, math.MaxInt64} {
					got, ok := AOTStrSlice(ts, v, i, j, step)
					want := unicode_subscript(ts, v, PySlice_New(MakeInt(i), MakeInt(j), MakeInt(step)))
					aotSameStr(t, ts, fmt.Sprintf("%s[%d:%d:%d]", repr, i, j, step), got, ok, want, v)
				}
			}
		}
		for _, step := range []int64{-2, -1, 1, 3} {
			got, ok := AOTStrSlice(ts, v, AOTSliceStart(step), AOTSliceStop(step), step)
			want := unicode_subscript(ts, v, PySlice_New(Py_None, Py_None, MakeInt(step)))
			aotSameStr(t, ts, fmt.Sprintf("%s[::%d]", repr, step), got, ok, want, v)
		}
	}
}

func TestAOTStrIter(t *testing.T) {
	ts := listThreadState(t)
	for _, v := range aotTexts(ts) {
		repr := reprOf(t, ts, v)
		it := unicode_iter(ts, v)
		index := int64(0)
		for {
			// The iterator of the interpreter that compiled code writes back.
			mine := AOTStrIter(v, index)
			if a, b := reprOf(t, ts, unicodeiter_reduce(ts, mine)), reprOf(t, ts, unicodeiter_reduce(ts, it)); a != b || mine.O.ObType != it.O.ObType {
				t.Errorf("%s at %d: the iterator %s, want %s", repr, index, a, b)
			}
			seq, i, ok := AOTStrIterFields(it)
			if !ok || !Is(seq, v) || i != index {
				t.Errorf("%s at %d: the fields %s, %d, %t", repr, index, reprOf(t, ts, seq), i, ok)
			}
			got, ok := AOTStrNext(ts, v, index)
			want := it.O.ObType.TpIternext(ts, it)
			if want.IsNULL() {
				if ok {
					t.Errorf("%s at %d: %s after the end", repr, index, reprOf(t, ts, got))
				}
				break
			}
			aotSameStr(t, ts, fmt.Sprintf("%s at %d", repr, index), got, ok, want)
			index++
		}
		if _, ok := AOTStrNext(ts, v, -1); ok {
			t.Errorf("%s: an item of an exhausted iterator", repr)
		}
		for _, ended := range []Value{it, AOTStrIter(v, -1)} {
			if seq, i, ok := AOTStrIterFields(ended); !ok || !seq.IsNULL() || i != -1 {
				t.Errorf("%s: the fields %d, %t of an exhausted iterator", repr, i, ok)
			}
			if !ended.O.ObType.TpIternext(ts, ended).IsNULL() {
				t.Errorf("%s: an exhausted iterator goes on", repr)
			}
		}
	}
	if _, _, ok := AOTStrIterFields(AOTListIter(PyList_New(0).value(), 0)); ok {
		t.Error("the fields of a list iterator")
	}
}

func TestAOTStrPairs(t *testing.T) {
	ts := listThreadState(t)
	texts := aotTexts(ts)
	for _, a := range texts {
		for _, b := range texts {
			name := reprOf(t, ts, a) + " and " + reprOf(t, ts, b)
			got, ok := AOTStrConcat(ts, a, b)
			aotSameStr(t, ts, name+": +", got, ok, PyUnicode_Concat(ts, a, b), a, b)
			for op := Py_LT; op <= Py_GE; op++ {
				c := AOTStrCompare(a, b)
				r := map[int]bool{Py_LT: c < 0, Py_LE: c <= 0, Py_EQ: c == 0, Py_NE: c != 0, Py_GT: c > 0, Py_GE: c >= 0}[op]
				if want := Is(PyUnicode_RichCompare(ts, a, b, op), Py_True); r != want {
					t.Errorf("%s: comparison %d is %t", name, op, r)
				}
			}
			if AOTStrEq(a, b) != (AOTStrCompare(a, b) == 0) {
				t.Errorf("%s: == is %t", name, AOTStrEq(a, b))
			}
			if s := asStr(a); s.kind == PyUnicode_1BYTE_KIND && AOTStrIs(b, s.data) != AOTStrEq(a, b) {
				t.Errorf("%s: == of a constant is %t", name, AOTStrIs(b, s.data))
			}
			has := PyUnicode_Contains(ts, a, b) == 1
			if AOTStrHas(ts, a, b) != has {
				t.Errorf("%s: in is %t", name, !has)
			}
			if s := asStr(a); s.ascii {
				var bits [2]uint64
				for _, c := range []byte(s.data) {
					bits[c/64] |= 1 << (c % 64)
				}
				if AOTStrHasByte(ts, a, b, bits[0], bits[1]) != has {
					t.Errorf("%s: in of a constant is %t", name, !has)
				}
			}
		}
		for _, n := range []int64{math.MinInt64, -1, 0, 1, 2, 7, 1 << 62, math.MaxInt64} {
			got, ok := AOTStrRepeat(ts, a, n)
			aotSameStr(t, ts, fmt.Sprintf("%s * %d", reprOf(t, ts, a), n), got, ok, unicode_repeat(ts, a, int(n)), a)
		}
	}
}

func TestAOTChr(t *testing.T) {
	ts := listThreadState(t)
	for _, i := range []int64{math.MinInt64, -1, 0, 'a', 127, 128, 255, 256, 0xd800, 0xffff, 0x10000, 0x10ffff, 0x110000, 1 << 32, math.MaxInt64} {
		got, ok := AOTChr(ts, i)
		aotSameStr(t, ts, fmt.Sprintf("chr(%d)", i), got, ok, builtin_chr(ts, NULL, MakeInt(i)))
	}
}
