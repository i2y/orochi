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

// TestAOTStrFirst checks the order of a str and a constant of one character as
// compiled code has it.
func TestAOTStrFirst(t *testing.T) {
	ts := listThreadState(t)
	for _, v := range aotTexts(ts) {
		for _, c := range []int32{0, 'a', 'b', 'h', 0xe9, 0xff} {
			first, one := AOTStrFirst(v), AOTStrLen(v) == 1
			w := latin1[c].value()
			if less, equal := first < c, first == c && one; less != (AOTStrCompare(v, w) < 0) || equal != (AOTStrCompare(v, w) == 0) {
				t.Errorf("%s and %s: less %t, equal %t", reprOf(t, ts, v), reprOf(t, ts, w), less, equal)
			}
		}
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

// aotScalars are values of the types that str, format and % of compiled code
// take.
func aotScalars() []Value {
	vs := []Value{Py_None, Py_True, Py_False}
	for _, i := range []int64{0, 1, -1, 7, 9, 10, 11, 65, 99, 100, 101, -100, 12345, 0x1f600, 1e9, 999999999999999999, 1e18, math.MaxInt64, math.MinInt64, math.MinInt64 + 1} {
		vs = append(vs, MakeInt(i))
	}
	for _, x := range []float64{0, math.Copysign(0, -1), 1, -1.5, 0.1, 1e16, 123456789.125, 1e-7, 1e300, 5e-324, math.Inf(1), math.Inf(-1), math.NaN()} {
		vs = append(vs, MakeFloat(x))
	}
	return vs
}

// aotStrOf is str(v) as compiled code makes it.
func aotStrOf(ts *ThreadState, v Value) (Value, bool) {
	switch {
	case Is(v, Py_None):
		return AOTNoneStr(), true
	case PyBool_Check(v):
		return AOTBoolStr(Is(v, Py_True)), true
	case PyFloat_CheckExact(v):
		return AOTFloatStr(ts, PyFloat_AS_DOUBLE(v))
	}
	i, _ := longValue(v)
	return AOTIntStr(i), true
}

func TestAOTStrOfNumbers(t *testing.T) {
	ts := listThreadState(t)
	for i := int64(1); i > 0 && i < math.MaxInt64/10; i *= 10 {
		for _, j := range []int64{i - 1, i, i + 1, -i, 1 - i} {
			got, want := AOTIntStr(j), long_to_decimal_string(ts, MakeInt(j))
			aotSameStr(t, ts, fmt.Sprintf("str(%d)", j), got, true, want)
		}
	}
	for _, v := range aotScalars() {
		name := reprOf(t, ts, v)
		got, ok := aotStrOf(ts, v)
		aotSameStr(t, ts, "str of "+name, got, ok, PyObject_Str(ts, v))
		aotSameStr(t, ts, "repr of "+name, got, ok, PyObject_Repr(ts, v))
		aotSameStr(t, ts, "ascii of "+name, got, ok, PyObject_ASCII(ts, v))
		aotSameStr(t, ts, "format of "+name, got, ok, PyObject_Format(ts, v, NULL))
	}
	for _, v := range aotTexts(ts) {
		name := reprOf(t, ts, v)
		got, ok := AOTStrRepr(ts, v)
		aotSameStr(t, ts, "repr of "+name, got, ok, PyObject_Repr(ts, v), v)
		got, ok = AOTStrASCII(ts, v)
		aotSameStr(t, ts, "ascii of "+name, got, ok, PyObject_ASCII(ts, v), v)
	}
}

// aotSpecs are format specifications, right and wrong ones.
var aotSpecs = []string{
	"0", "00", "1", "01", "2", "12", "012", "99", "100", "0100", "<12", ">12", "^12", "^13", "<012", "12d", "012d", "<12d", "^7d", "05.1f", "012.3f", "<12.3f", "^12.3f", "12.3f", ".0f", ".20f", ".21f", ".99f", "5.f",
	"f", "9f", "12s", ">12s", "^12s", "^13s", "012s", ".2s", "12.3s", ".3d", "1d", "<1", "<", ">", "^", "<d", "12x", "012x",
	"", "d", "5", "05", "<5", ">5", "^5", "*^9", "+", " ", "-", "+d", "05d", "x", "#x", "#010x", "X", "o", "b", "#b", "c", "n", ",", "_", ",d", "_x", "10,",
	"s", "5s", ".2", ".3s", "あ>7", "\U0001f600^8s", ".2f", "8.3f", "08.2f", "+.1f", ",.2f", "e", ".3e", "E", "g", ".4g", "G", "%", ".1%", "z.1f", "#.0f", "=+8", "0>4",
	"q", "5q", "..", ".", "5.d", "99999999999999999999", ".99999999999999999999f", "{}", "<", "\x00<5", "1000",
}

func TestAOTFormatSpec(t *testing.T) {
	ts := listThreadState(t)
	for _, v := range append(aotScalars(), aotTexts(ts)...) {
		for _, spec := range aotSpecs {
			s := PyUnicode_FromString(spec)
			got, ok := AOTFormatSpec(ts, v, s)
			aotSameStr(t, ts, fmt.Sprintf("format(%s, %q)", reprOf(t, ts, v), spec), got, ok, PyObject_Format(ts, v, s), v)
		}
	}
}

func TestAOTStrPercent(t *testing.T) {
	ts := listThreadState(t)
	formats := []string{"", "x", "%", "%%", "%s", "[%s]", "%d", "%5d|", "%-5d|", "%05d", "%x", "%#X", "%o", "%i", "%c", "%r", "%a", "%.2f", "%8.3e", "%g", "%5s", "%.1s", "%s%s", "%s %d", "%(a)s", "%q", "%*d", "あ%s",
		"%d items", "%s;", "-%s-", "%-4s|", "%4s", "%04s", "%-04d", "%0-4d", "%012d", "%-12i|", "%12s%%", "%3d%%", "%.3f", "%.0f", "%9.2f|", "%09.2f", "%-9.2f|", "%.f", "%.20f", "%.21f", "%99d", "%100d", "%.100f", "%5.3d", "%5%", "%-", "%5", "%5.", "%.2", "%d%d", "%s,%d", "%5s|%-5s", "%+d", "% d"}
	for _, format := range formats {
		f := PyUnicode_FromString(format)
		check := func(args Value) {
			got, ok := AOTStrPercent(ts, f, args)
			same := []Value{f, args}
			if PyTuple_CheckExact(args) {
				same = append(same, asTuple(args).ObItem...)
			}
			aotSameStr(t, ts, fmt.Sprintf("%q %% %s", format, reprOf(t, ts, args)), got, ok, PyNumber_Remainder(ts, f, args), same...)
		}
		values := append(aotScalars(), aotTexts(ts)...)
		for _, v := range values {
			check(v)
			check(tupleFromRegs([]Value{v}).value())
			if strings.Contains(format, "*") && PyLong_Check(v) {
				// The width of a result that would take gigabytes.
				if width, big := longValue(v); big == nil && (width > 1000 || width < -1000) {
					continue
				}
			}
			check(tupleFromRegs([]Value{v, MakeInt(5)}).value())
			check(tupleFromRegs([]Value{v, PyUnicode_FromString("")}).value())
		}
	}
	// The repr of other items can run Python code.
	other := tupleFromRegs([]Value{MakeInt(1), tupleFromRegs([]Value{MakeInt(1)}).value()}).value()
	if _, ok := AOTStrPercent(ts, PyUnicode_FromString("%s%s"), other); ok {
		t.Error("a tuple with an item of another type is formatted")
	}
}

func TestAOTStrBuild(t *testing.T) {
	ts := listThreadState(t)
	values := append(aotTexts(ts), MakeInt(0), MakeInt(7), MakeInt(-10), MakeInt(12345), MakeInt(math.MinInt64))
	for _, a := range values {
		for _, b := range values {
			for _, items := range [][]Value{{a, b}, {a, b, a}, {b, a, MakeInt(3), b}} {
				strs := make([]Value, len(items))
				for i, v := range items {
					if strs[i] = v; PyLong_Check(v) {
						strs[i] = long_to_decimal_string(ts, v)
					}
				}
				got, ok := AOTStrBuild(ts, items)
				aotSameStr(t, ts, "an f-string of "+reprOf(t, ts, tupleFromRegs(items).value()), got, ok, _PyUnicode_JoinArray(ts, unicode_empty.value(), strs), items...)
				if asStr(got).kind != asStr(_PyUnicode_JoinArray(ts, unicode_empty.value(), strs)).kind {
					t.Errorf("the kind of %s is %d", reprOf(t, ts, got), asStr(got).kind)
				}
			}
		}
	}
}

func TestAOTStrToNumber(t *testing.T) {
	ts := listThreadState(t)
	texts := aotTexts(ts)
	for _, s := range []string{
		"0", "00", "-0", "+7", "-7", "+", "-", "--7", "+-7", " 7", "7 ", "\t7\n", "1_000", "_1", "1_", "1__0", "123456789012345678", "999999999999999999", "-999999999999999999",
		"1000000000000000000", "9223372036854775807", "-9223372036854775808", "9223372036854775808", "123456789012345678901234567890", "٣٤", "7é", "0x1f", "0b101", "0o17", "1f", "zz", "1.5", "-1.5e3", ".5", "5.", "1e400", "-1e400",
		"1e-400", "nan", "-inf", "Infinity", "infinit", "1_0.5", "1._5", "1e", "٣.٤", " 1.5 ", "0.1", "1e22", "123456789012345678901234567890.5", "7\x00",
	} {
		texts = append(texts, PyUnicode_FromString(s))
	}
	for _, v := range texts {
		name := reprOf(t, ts, v)
		check := func(name string, got int64, ok bool, want Value) {
			t.Helper()
			if PyErr_Occurred(ts) != nil {
				if PyErr_Clear(ts); !want.IsNULL() {
					t.Fatalf("%s: an exception is set", name)
				}
			}
			covered, small := !want.IsNULL(), int64(0)
			if covered {
				i, large := longValue(want)
				small, covered = i, large == nil
			}
			if ok != covered || ok && got != small {
				t.Errorf("%s: %d, %t; the interpreter's is %d, %t", name, got, ok, small, covered)
			}
		}
		got, ok := AOTStrInt(ts, v)
		check("int("+name+")", got, ok, PyNumber_Long(ts, v))
		for _, base := range []int64{-1, 0, 1, 2, 8, 10, 16, 36, 37, math.MaxInt64} {
			got, ok := AOTStrIntBase(ts, v, base)
			check(fmt.Sprintf("int(%s, %d)", name, base), got, ok, long_new_impl(ts, &PyLong_Type, v, MakeInt(base)))
		}
		x, ok := AOTStrFloat(ts, v)
		if PyErr_Occurred(ts) != nil {
			t.Fatalf("float(%s): an exception is set", name)
		}
		want := float_new_impl(ts, &PyFloat_Type, v)
		PyErr_Clear(ts)
		if ok == want.IsNULL() || ok && math.Float64bits(x) != math.Float64bits(PyFloat_AS_DOUBLE(want)) {
			t.Errorf("float(%s): %v, %t", name, x, ok)
		}
	}
}

// TestAOTStrRoom checks that the interpreter's calls raise no RecursionError
// where AOTStrRoom holds: its count is one less than that of compiled code.
func TestAOTStrRoom(t *testing.T) {
	ts := listThreadState(t)
	saved := ts.cRecursionRemaining
	defer func() { ts.cRecursionRemaining = saved }()
	ts.cRecursionRemaining = 9
	if !AOTStrRoom(ts) {
		t.Fatal("no room at 9")
	}
	ts.cRecursionRemaining--
	if AOTStrRoom(ts) {
		t.Fatal("room at 8")
	}
	builtins := PyEval_GetBuiltins(ts)
	for _, v := range append(aotScalars(), aotTexts(ts)...) {
		for _, name := range []string{"repr", "ascii", "str", "format"} {
			f := PyDict_GetItemString(ts, builtins, name)
			if f.IsNULL() {
				t.Fatalf("no builtin %s", name)
			}
			if r := PyObject_CallOneArg(ts, f, v); r.IsNULL() {
				t.Fatalf("%s raises", name)
			}
		}
		if PyObject_Format(ts, v, PyUnicode_FromString("")).IsNULL() || PyNumber_Remainder(ts, PyUnicode_FromString("%s%r"), tupleFromRegs([]Value{v, v}).value()).IsNULL() {
			t.Fatal("format or % raises")
		}
	}
}

// TestAOTStrMethods checks the methods of compiled code next to those of the
// interpreter.
func TestAOTStrMethods(t *testing.T) {
	ts := listThreadState(t)
	texts := aotTexts(ts)
	for _, s := range []string{"ABC", "Hello World", "x1", "_a", "123", "١٢", "½", "\t", "a\nb\r\nc\n", "xxabxx", "-7", "+", "ǆ", "ŉ", "a\tb\tc", "ab cd  ef"} {
		texts = append(texts, PyUnicode_FromString(s))
	}
	for c := range 256 {
		texts = append(texts, latin1[c].value())
	}
	call := func(v Value, name string, args ...Value) Value {
		return PyObject_VectorcallMethod(ts, PyUnicode_InternFromString(ts, name).value(), append([]Value{v}, args...), nil)
	}
	show := func(v Value, name string, args []Value) string {
		return reprOf(t, ts, v) + "." + name + reprOf(t, ts, tupleFromRegs(args).value())
	}
	check := func(got Value, ok bool, v Value, name string, args ...Value) {
		t.Helper()
		aotSameStr(t, ts, show(v, name, args), got, ok, call(v, name, args...), append(args, v)...)
	}
	truth := func(b bool) Value { return PyBool_FromLong(b) }

	tests := []string{"isalpha", "isalnum", "isdigit", "isdecimal", "isnumeric", "isspace", "isupper", "islower", "istitle", "isprintable", "isidentifier", "isascii"}
	plain := map[string]func(ts *ThreadState, v Value) (Value, bool){
		"upper": AOTStrUpper, "lower": AOTStrLower, "title": AOTStrTitle, "capitalize": AOTStrCapitalize, "casefold": AOTStrCaseFold, "swapcase": AOTStrSwapCase,
	}
	bounds := []int64{math.MinInt64, -3, 0, 1, 2, 5, math.MaxInt64}
	for _, v := range texts {
		for i, name := range tests {
			check(truth(AOTStrTest(ts, v, 1<<i)), true, v, name)
		}
		for name, f := range plain {
			got, ok := f(ts, v)
			check(got, ok, v, name)
		}
		for _, ends := range []bool{false, true} {
			got, ok := AOTStrSplitLines(ts, v, ends)
			check(got, ok, v, "splitlines", truth(ends))
		}
		for _, chars := range []Value{Py_None, PyUnicode_FromString(""), PyUnicode_FromString("x "), PyUnicode_FromString("aあ\U0001f600")} {
			check(AOTStrStrip(v, chars), true, v, "strip", chars)
			check(AOTStrStripLeft(v, chars), true, v, "lstrip", chars)
			check(AOTStrStripRight(v, chars), true, v, "rstrip", chars)
		}
		for _, width := range []int64{math.MinInt64, -1, 0, 1, 3, 8, 13, 50, math.MaxInt64} {
			n := MakeInt(width)
			got, ok := AOTStrZeroFill(ts, v, width)
			check(got, ok, v, "zfill", n)
			got, ok = AOTStrExpandTabs(ts, v, width)
			check(got, ok, v, "expandtabs", n)
			for _, fill := range []Value{AOTSpace(), PyUnicode_FromString("é"), PyUnicode_FromString("あ"), PyUnicode_FromString(""), PyUnicode_FromString("ab")} {
				got, ok = AOTStrLeft(ts, v, width, fill)
				check(got, ok, v, "ljust", n, fill)
				got, ok = AOTStrRight(ts, v, width, fill)
				check(got, ok, v, "rjust", n, fill)
				got, ok = AOTStrCenter(ts, v, width, fill)
				check(got, ok, v, "center", n, fill)
			}
		}
	}
	subs := aotTexts(ts)
	subs = append(subs, PyUnicode_FromString("bc"), PyUnicode_FromString("本"), PyUnicode_FromString(","), PyUnicode_FromString(" "), PyUnicode_FromString("xx"))
	for _, v := range texts[:len(texts)-256+20] {
		for _, sub := range subs {
			for _, start := range bounds {
				for _, stop := range bounds {
					a, b := MakeInt(start), MakeInt(stop)
					check(MakeInt(AOTStrCount(v, sub, start, stop)), true, v, "count", sub, a, b)
					check(MakeInt(AOTStrFind(v, sub, start, stop)), true, v, "find", sub, a, b)
					check(MakeInt(AOTStrFindLast(v, sub, start, stop)), true, v, "rfind", sub, a, b)
					check(truth(AOTStrStarts(v, sub, start, stop)), true, v, "startswith", sub, a, b)
					check(truth(AOTStrEnds(v, sub, start, stop)), true, v, "endswith", sub, a, b)
				}
			}
			pair := tupleFromRegs([]Value{PyUnicode_FromString("hel"), sub}).value()
			for _, some := range []Value{pair, emptyTuple.value(), tupleFromRegs([]Value{sub, MakeInt(1)}).value()} {
				b, ok := AOTStrStartsAny(ts, v, some, 0, math.MaxInt64)
				check(truth(b), ok, v, "startswith", some)
				b, ok = AOTStrEndsAny(ts, v, some, 0, math.MaxInt64)
				check(truth(b), ok, v, "endswith", some)
			}
			check(AOTStrRemovePrefix(ts, v, sub), true, v, "removeprefix", sub)
			check(AOTStrRemoveSuffix(ts, v, sub), true, v, "removesuffix", sub)
			got, ok := AOTStrPartition(ts, v, sub)
			check(got, ok, v, "partition", sub)
			got, ok = AOTStrPartitionRight(ts, v, sub)
			check(got, ok, v, "rpartition", sub)
			for _, most := range []int64{math.MinInt64, -1, 0, 1, 2, math.MaxInt64} {
				n := MakeInt(most)
				for _, sep := range []Value{sub, Py_None} {
					got, ok = AOTStrSplit(ts, v, sep, most)
					check(got, ok, v, "split", sep, n)
					got, ok = AOTStrSplitRight(ts, v, sep, most)
					check(got, ok, v, "rsplit", sep, n)
				}
				for _, by := range []Value{subs[0], subs[1], subs[4], subs[7]} {
					got, ok = AOTStrReplace(ts, v, sub, by, most)
					check(got, ok, v, "replace", sub, by, n)
				}
			}
			for _, items := range [][]Value{{}, {v}, {v, sub}, {sub, sub, v}, {v, MakeInt(1)}, {sub, Py_None}} {
				list, tuple := PyList_New(len(items)).value(), tupleFromRegs(items).value()
				copy(PySequence_Fast_ITEMS(list), items)
				got, ok = AOTStrJoin(ts, v, list)
				check(got, ok, v, "join", list)
				got, ok = AOTStrJoin(ts, v, tuple)
				check(got, ok, v, "join", tuple)
			}
			got, ok = AOTStrJoin(ts, v, sub)
			check(got, ok, v, "join", sub)
		}
	}
}

func TestAOTStrFormat(t *testing.T) {
	ts := listThreadState(t)
	formats := []string{"", "x", "{}", "{0}", "{}{}", "{1}{0}", "{:>8}", "{:{}}", "{0:{1}}", "{!r}", "{!s:>5}", "{!a}|", "{!x}", "{{}}", "{{{}}}", "{", "}", "{:", "{!}", "{0}{}", "{:05d}", "{:.2f}|{}",
		"あ{}", "{}😀", "{99}", "{:q}", "{:{}}{}", "{ }", "{-1}"}
	values := append(aotScalars(), aotTexts(ts)...)
	for _, format := range formats {
		f := PyUnicode_FromString(format)
		check := func(args ...Value) {
			got, ok := AOTStrFormat(ts, f, args...)
			want := PyObject_VectorcallMethod(ts, PyUnicode_InternFromString(ts, "format").value(), append([]Value{f}, args...), nil)
			aotSameStr(t, ts, fmt.Sprintf("%q.format%s", format, reprOf(t, ts, tupleFromRegs(args).value())), got, ok, want, append(args, f)...)
		}
		check()
		for _, v := range values {
			check(v)
			check(v, PyUnicode_FromString("9"))
			check(v, MakeInt(7))
		}
	}
	for _, format := range []string{"{a}", "{0.real}", "{0[0]}", "{.imag}", "x{:{0.real}}"} {
		if _, ok := AOTStrFormat(ts, PyUnicode_FromString(format), MakeInt(1)); ok || PyErr_Occurred(ts) != nil {
			t.Errorf("%q is covered", format)
		}
	}
}
