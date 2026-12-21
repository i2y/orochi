package vm

import (
	"fmt"
	"math"
	"math/big"
	"strings"
	"testing"
)

// The differential tests of formatter_unicode.go, unicode_percent.go and
// unicode_format_string.go run the same formatting in CPython 3.14
// (runCPython) and in orochi, calling the formatters directly, and
// compare what they print: the result, with the code points of each str
// escaped (show), or the type and message of the exception raised.

// fmtCase is one line of a differential test: py is a Python expression,
// whose outcome r() prints in CPython, and fn computes the same in
// orochi.
type fmtCase struct {
	py string
	fn func() Value
}

// fmtPrelude defines r(), which prints the outcome of a case, and show()
// and esc(), which render its value with only ASCII characters.
const fmtPrelude = `import _string
def esc(s):
    out = []
    for c in s:
        o = ord(c)
        if c == '\\':
            out.append('\\\\')
        elif 0x20 <= o < 0x7f:
            out.append(c)
        elif o < 0x100:
            out.append('\\x%02x' % o)
        elif o < 0x10000:
            out.append('\\u%04x' % o)
        else:
            out.append('\\U%08x' % o)
    return ''.join(out)
def show(v):
    if isinstance(v, str):
        return "'" + esc(v) + "'"
    if v is None or isinstance(v, int):
        return repr(v)
    if isinstance(v, tuple):
        return '(' + ', '.join(map(show, v)) + ')'
    if isinstance(v, list):
        return '[' + ', '.join(map(show, v)) + ']'
    return '?' + type(v).__name__
def r(f):
    try:
        print(show(f()))
    except Exception as e:
        print(f"{type(e).__name__}: {esc(str(e))}")
`

// fmtDiff runs the cases in CPython and compares each line it prints with
// the outcome of the case in orochi.
func fmtDiff(t *testing.T, ts *ThreadState, cases []fmtCase) {
	t.Helper()
	fmtDiffRun(t, ts, cases, runCPython)
}

// fmtDiff315 is fmtDiff against CPython 3.15, for the behaviors that
// 3.15 changed deliberately (the messages of printf-style formatting).
func fmtDiff315(t *testing.T, ts *ThreadState, cases []fmtCase) {
	t.Helper()
	fmtDiffRun(t, ts, cases, runCPython315)
}

// fmtDiffRun is fmtDiff with the CPython output of run.
func fmtDiffRun(t *testing.T, ts *ThreadState, cases []fmtCase, run func(testing.TB, string) string) {
	t.Helper()
	var b strings.Builder
	b.WriteString(fmtPrelude)
	for _, c := range cases {
		fmt.Fprintf(&b, "r(lambda: %s)\n", c.py)
	}
	out := run(t, b.String())
	want := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(want) != len(cases) {
		t.Fatalf("CPython printed %d lines for %d cases:\n%s", len(want), len(cases), out)
	}
	for i, c := range cases {
		if got := fmtOutcome(t, ts, c.fn()); got != want[i] {
			t.Errorf("%s\n got: %s\nwant: %s", c.py, got, want[i])
		}
	}
}

// fmtOutcome is what r() prints for the result v: show(v), or the type and
// message of the exception raised when v is NULL.
func fmtOutcome(t *testing.T, ts *ThreadState, v Value) string {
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
		return Py_TYPE(exc).TpName + ": " + fmtEsc(asStr(msg))
	}
	if PyErr_Occurred(ts) != nil {
		t.Fatalf("a result with an exception set: %s", formatExceptionForPanic(ts))
	}
	return fmtShow(t, ts, v)
}

// fmtShow is show(v) of fmtPrelude.
func fmtShow(t *testing.T, ts *ThreadState, v Value) string {
	t.Helper()
	var items []Value
	var open, close string
	switch {
	case PyUnicode_Check(v):
		return "'" + fmtEsc(asStr(v)) + "'"
	case Is(v, Py_None) || PyLong_Check(v):
		return reprOf(t, ts, v)
	case PyTuple_Check(v):
		items, open, close = asTuple(v).ObItem, "(", ")"
	case PyList_Check(v):
		items, open, close = asList(v).ObItem, "[", "]"
	default:
		return "?" + Py_TYPE(v).TpName
	}
	parts := make([]string, len(items))
	for i, item := range items {
		parts[i] = fmtShow(t, ts, item)
	}
	return open + strings.Join(parts, ", ") + close
}

// fmtEsc is esc(s) of fmtPrelude.
func fmtEsc(s *StrObject) string {
	var b strings.Builder
	for i := range PyUnicode_GET_LENGTH(s) {
		c := PyUnicode_READ_CHAR(s, i)
		switch {
		case c == '\\':
			b.WriteString(`\\`)
		case 0x20 <= c && c < 0x7f:
			b.WriteRune(c)
		case c < 0x100:
			fmt.Fprintf(&b, `\x%02x`, c)
		case c < 0x10000:
			fmt.Fprintf(&b, `\u%04x`, c)
		default:
			fmt.Fprintf(&b, `\U%08x`, c)
		}
	}
	return b.String()
}

// fmtQuote returns the Python literal of the str s.
func fmtQuote(s string) string {
	var b strings.Builder
	b.WriteByte('\'')
	for _, c := range s {
		switch {
		case c == '\\' || c == '\'':
			b.WriteByte('\\')
			b.WriteRune(c)
		case 0x20 <= c && c < 0x7f:
			b.WriteRune(c)
		case c < 0x100:
			fmt.Fprintf(&b, `\x%02x`, c)
		case c < 0x10000:
			fmt.Fprintf(&b, `\u%04x`, c)
		default:
			fmt.Fprintf(&b, `\U%08x`, c)
		}
	}
	b.WriteByte('\'')
	return b.String()
}

// The values of the cases.

func fmtS(s string) Value       { return PyUnicode_FromString(s) }
func fmtI(i int64) Value        { return MakeInt(i) }
func fmtF(f float64) Value      { return PyFloat_FromDouble(f) }
func fmtC(re, im float64) Value { return PyComplex_FromDoubles(re, im) }
func fmtT(items ...Value) Value { return PyTuple_Pack(items...) }
func fmtPow2(n uint, neg bool) Value { // (-)2**n
	x := new(big.Int).Lsh(big.NewInt(1), n)
	if neg {
		x.Neg(x)
	}
	return PyLong_FromBig(x)
}

// fmtD returns the dict of the keys and values kv.
func fmtD(t *testing.T, ts *ThreadState, kv ...Value) Value {
	t.Helper()
	d := PyDict_New()
	for i := 0; i < len(kv); i += 2 {
		if PyDict_SetItem(ts, d, kv[i], kv[i+1]) != 0 {
			t.Fatalf("PyDict_SetItem: %s", formatExceptionForPanic(ts))
		}
	}
	return d
}

// fmtList returns the list of items.
func fmtList(ts *ThreadState, items []Value) Value {
	l := valueOf(PyList_New(0))
	for _, item := range items {
		if PyList_Append(ts, l, item) != 0 {
			return NULL
		}
	}
	return l
}

// fmtFormat is format(v, spec) for a str, int, float or complex v: the
// __format__ of its type.
func fmtFormat(ts *ThreadState, v Value, spec string) Value {
	s := fmtS(spec)
	switch {
	case PyUnicode_Check(v):
		// str.__format__ (unicode___format___impl).
		var writer PyUnicodeWriter
		_PyUnicodeWriter_Init(&writer)
		if _PyUnicode_FormatAdvancedWriter(ts, &writer, v, s, 0, PyUnicode_GET_LENGTH(asStr(s))) == -1 {
			_PyUnicodeWriter_Dealloc(&writer)
			return NULL
		}
		return _PyUnicodeWriter_Finish(ts, &writer)
	case PyFloat_Check(v):
		return float___format__(ts, v, s)
	case PyComplex_Check(v):
		return complex___format__(ts, v, s)
	default:
		return int___format__(ts, v, s)
	}
}

// fmtSpecs returns the cases format(pyv, spec) for each spec, where v is
// the value of the Python expression pyv.
func fmtSpecs(ts *ThreadState, pyv string, v Value, specs ...string) []fmtCase {
	cases := make([]fmtCase, len(specs))
	for i, spec := range specs {
		cases[i] = fmtCase{"format(" + pyv + ", " + fmtQuote(spec) + ")", func() Value { return fmtFormat(ts, v, spec) }}
	}
	return cases
}

func TestFormatterUnicodeStr(t *testing.T) {
	ts := newTestThreadState(t)
	var cases []fmtCase
	cases = append(cases, fmtSpecs(ts, "'abc'", fmtS("abc"),
		"", "10", ">10", "^10", "<10", "*^9", "é>6", "Ā<5", "\U0001F600^7",
		".2", "10.2", "^10.1", ".0", ".5", "s", "10s", ">10s", "05", "=^7", "x<", "<", ">", "^",
		"3", "2", ".3", ".,", "._", ".,s", "._s", "0.1",
		// errors
		"+5", " 5", "-5", "+", "z5", "z", "#5", "#", "=5", "0=5", "=",
		"d", "x", "c", "%", "n", "\u0080", "é", "\U0001F600", "ss", "éé", "10ss",
		",", "_", ",s", "_s", ",_", "_,", "10,_s", ".", ".s", "10.",
		"99999999999999999999", ".99999999999999999999", "9223372036854775807", ".,_", "._,",
	)...)
	cases = append(cases, fmtSpecs(ts, "'\\u65e5\\u672c'", fmtS("日本"), "^6", ">4", ".1", "=^7", "*<3", "")...)
	cases = append(cases, fmtSpecs(ts, "'\\U0001f600'", fmtS("\U0001F600"), ">3", "*<3", ".0", "é^4", "")...)
	cases = append(cases, fmtSpecs(ts, "'\\xe9'", fmtS("é"), "*^5", "\U0001F600>3", ".0", "")...)
	cases = append(cases, fmtSpecs(ts, "''", fmtS(""), "", "5", ".0", "*^3", "s")...)
	fmtDiff(t, ts, cases)
}

func TestFormatterUnicodeInt(t *testing.T) {
	ts := newTestThreadState(t)
	var cases []fmtCase
	cases = append(cases, fmtSpecs(ts, "1234567", fmtI(1234567),
		"", "d", ",", "_", ",d", "_d", "15,", "015,", "0=15", "+", " ", "-", "+d", "-d", " d",
		"b", "o", "x", "X", "#b", "#o", "#x", "#X", "_b", "_x", "_o", "_X", "#_x", "#_X", "#012x", "#012_x",
		"#020_b", "n", "15n", "015n", "*<12", "*^12", "*>12", "*=+12", "=+12,", "^+12_", "0=+15_",
		".2f", "e", "%", ",.2f", "g", "_.1f", "E", "G", "015.2f", ".0%", "#.0f", ",.,f", "015_.3_f",
		"é>12", "\U0001F600^13,",
	)...)
	cases = append(cases, fmtSpecs(ts, "-1234567", fmtI(-1234567),
		",", "#x", "#X", "=+12,", "^+12_", "012", "012,", "#012x", "#012_x", "b", "c", "015_.2f", " ", "+",
		"0=15", "015", "*=15,",
	)...)
	cases = append(cases, fmtSpecs(ts, "0", fmtI(0), "", "#x", "#o", "#b", "+", " ", "c", ",", "010,", "z", "n", "e")...)
	cases = append(cases, fmtSpecs(ts, "65", fmtI(65),
		"c", ">5c", "<5c", "^5c", "*^5c", "05c", "=5c", "+c", "#c", ",c", "_c", " c", "-c")...)
	cases = append(cases, fmtSpecs(ts, "0x1f600", fmtI(0x1F600), "c", ">3c", "*<3c")...)
	cases = append(cases, fmtSpecs(ts, "0xe9", fmtI(0xE9), "c", "^3c")...)
	cases = append(cases, fmtSpecs(ts, "0x110000", fmtI(0x110000), "c")...)
	cases = append(cases, fmtSpecs(ts, "-1", fmtI(-1), "c", "x", "#b")...)
	cases = append(cases, fmtSpecs(ts, "2**70", fmtPow2(70, false),
		"c", ",", "_x", "#b", "e", "d", "x", "40", "=+40,", "n", "%")...)
	cases = append(cases, fmtSpecs(ts, "-2**100", fmtPow2(100, true), "#x", ",", "_o", "#X", "060_")...)
	cases = append(cases, fmtSpecs(ts, "2**64", fmtPow2(64, false), "_b", "#_b", "#_o")...)
	cases = append(cases, fmtSpecs(ts, "0xabcdef", fmtI(0xabcdef),
		"_X", "#_X", "#014_X", "X", "#X", "\U0001F600>12_X", "\u0100=+14_x", "\u00e9^15,")...)
	cases = append(cases, fmtSpecs(ts, "-0xabcdef", fmtI(-0xabcdef), "#014_X", "_X", "\U0001F600=+14_X")...)
	cases = append(cases, fmtSpecs(ts, "2**1100", fmtPow2(1100, false), "e", "f", "g")...)
	cases = append(cases, fmtSpecs(ts, "42",
		fmtI(42),
		// errors
		".2", ".2d", "z", "zd", "s", ",b", ",x", ",X", ",o", ",c", "_n", ",n", ".,d", ".,", "._b",
		"\u0080", "é", "dd", "99999999999999999999", ".2147483648f", "10.0%",
		"r", "a", "",
		// odd but valid
		"0", "00", "+0", "=10", "=^10", "^=10", "010d", "+010d", "-010d", " 010d", "#010b", "#010o",
		"#d", "#n", "_d", "_X",
	)...)
	cases = append(cases, fmtSpecs(ts, "True", Py_True, "", "d", ">5", "x", "c", "f", "s")...)
	cases = append(cases, fmtSpecs(ts, "False", Py_False, "", "#x", "^5")...)
	fmtDiff(t, ts, cases)
}

func TestFormatterUnicodeFloat(t *testing.T) {
	ts := newTestThreadState(t)
	var cases []fmtCase
	cases = append(cases, fmtSpecs(ts, "1234567.891", fmtF(1234567.891),
		"", "f", ".3f", "e", "E", ".2e", "g", "G", ".3g", "%", ".1%", ",", "_", ",.2f", "_.3f",
		"015,.2f", "+.2f", " .2f", "=+15.2f", "*^15.3e", "n", ".3n", "20", "<20", "^20",
		".,f", "._f", ",.6_f", "_.7,f", ".4_", ".,e", ".,g", ".,", "._", ",._f", "_.,f", ".1,",
		"#.0f", "#g", ".0", ".5", "z", "z.2f", "0", "020", "020,", "020_.2f", "#.0e", ".0e", "F",
		"025,._f", "^25,.8_", "-", "+", " ",
	)...)
	cases = append(cases, fmtSpecs(ts, "-1234567.891", fmtF(-1234567.891),
		"\u0100^16.2f", "\U0001F600=+16,.1f", "\u00e9<16_.1e", "\U0001F600^20,.6_f")...)
	cases = append(cases, fmtSpecs(ts, "1.5", fmtF(1.5),
		"", "#", "#.3g", "+%", "=", "z", "10", "010", "<010", "0<10", "*=10",
		// errors
		"d", "c", "x", "_x", ",x", ",b", ".,n", ",n", ".,_f", "._,f", ".2147483648f", ".99999999999999999999f",
		"é", "ff", "s", "r", "b", "o", "X", "\u0080",
	)...)
	cases = append(cases, fmtSpecs(ts, "-0.0", fmtF(math.Copysign(0, -1)),
		"", "z", "z.1f", "+", "f", "e", "g", "%", "z%", "z.0e", "z,", " ", "z ", "z+")...)
	cases = append(cases, fmtSpecs(ts, "-0.0001", fmtF(-0.0001), "z.2f", ".2f", "z.0e", "z.1%", "", "z", "z.3g")...)
	cases = append(cases, fmtSpecs(ts, "float('inf')", fmtF(math.Inf(1)),
		"", "f", "F", "e", "+", "010", "010f", "=+10", ",", "z", "n", "%", "E", "G", "#", "#.3")...)
	cases = append(cases, fmtSpecs(ts, "float('-inf')", fmtF(math.Inf(-1)), "", "010", "E", "^10", "z")...)
	cases = append(cases, fmtSpecs(ts, "float('nan')", fmtF(math.NaN()), "", "F", "+", "010", "=10", "z", "%", ",")...)
	cases = append(cases, fmtSpecs(ts, "1e100", fmtF(1e100), "", ",", ",.2f", "n", "g", "_.3e", ",.0f", ".,f")...)
	cases = append(cases, fmtSpecs(ts, "1e-7", fmtF(1e-7), "", "g", "n", ".2%", "f", ".10,f", "._g")...)
	cases = append(cases, fmtSpecs(ts, "0.1", fmtF(0.1), ".17", ".17f", ".0f", ".0%", "", ".1")...)
	cases = append(cases, fmtSpecs(ts, "123456789.0", fmtF(123456789.0), ",.0f", "_.0f", ",.0e", "", ",", ".3_")...)
	cases = append(cases, fmtSpecs(ts, "1.0", fmtF(1.0), "", ".0", ".1", "g", "#g", "#.0f", "n", "%")...)
	cases = append(cases, fmtSpecs(ts, "0.5", fmtF(0.5), ".0f", ".0%", ".0e", ".0g")...)
	cases = append(cases, fmtSpecs(ts, "12345.6789", fmtF(12345.6789), ".3n", ".10n", ",.10g", ".12,f")...)
	cases = append(cases, fmtSpecs(ts, "1e16", fmtF(1e16), "", ".0", ",", "_g")...)
	fmtDiff(t, ts, cases)
}

func TestFormatterUnicodeComplex(t *testing.T) {
	ts := newTestThreadState(t)
	var cases []fmtCase
	cases = append(cases, fmtSpecs(ts, "1+2j", fmtC(1, 2),
		"", ".2f", "e", "g", ">20", "^20.3f", "+", " .2f", "n", "_.3f", "*<20", "z.1f", ",", "E", "G",
		".0f", "#.0f", "#g", "-", " ", "é^20", "20", ".5", ".0",
		// errors
		"010", "=10", "0>10", "0", "%", "d", "c", "x", ".2147483648f", "é", "ff", ",x", ".,n",
	)...)
	cases = append(cases, fmtSpecs(ts, "1j", fmtC(0, 1), "", ".2f", "+.2f", "+", ">5", "g", " ", "^9")...)
	cases = append(cases, fmtSpecs(ts, "complex(-0.0, 1.0)", fmtC(math.Copysign(0, -1), 1), "", "z", "+", "z.1f")...)
	cases = append(cases, fmtSpecs(ts, "0j", fmtC(0, 0), "", "+", "z", "f")...)
	cases = append(cases, fmtSpecs(ts, "complex(-0.0, -0.0)", fmtC(math.Copysign(0, -1), math.Copysign(0, -1)), "", "z", "zf")...)
	cases = append(cases, fmtSpecs(ts, "-1-1j", fmtC(-1, -1), "", ".1f", "z.1f", "+")...)
	cases = append(cases, fmtSpecs(ts, "1234.5+5678.25j", fmtC(1234.5, 5678.25), ",", "_", ",.2f", ".,f", "_.6_f", "n", "30,")...)
	cases = append(cases, fmtSpecs(ts, "complex(float('inf'), float('nan'))", fmtC(math.Inf(1), math.NaN()), "", "F", "+", "e")...)
	cases = append(cases, fmtSpecs(ts, "complex(1e100, -1e-100)", fmtC(1e100, -1e-100), "", "e", ".3g")...)
	fmtDiff(t, ts, cases)
}

func TestFormatterUnicodeMethods(t *testing.T) {
	ts := newTestThreadState(t)
	doc := func(def *PyMethodDef) func() Value {
		return func() Value { return fmtS(def.MlDoc) }
	}
	fmtDiff(t, ts, []fmtCase{
		{"(5).__format__(1)", func() Value { return int___format__(ts, fmtI(5), fmtI(1)) }},
		{"(1.5).__format__(None)", func() Value { return float___format__(ts, fmtF(1.5), Py_None) }},
		{"(1j).__format__(())", func() Value { return complex___format__(ts, fmtC(0, 1), fmtT()) }},
		{"(5).__format__('>4')", func() Value { return int___format__(ts, fmtI(5), fmtS(">4")) }},
		{"(1.5).__format__('')", func() Value { return float___format__(ts, fmtF(1.5), fmtS("")) }},
		{"(1j).__format__('')", func() Value { return complex___format__(ts, fmtC(0, 1), fmtS("")) }},
		// The docstrings, signature included.
		{"'__format__' + int.__format__.__text_signature__ + '\\n--\\n\\n' + int.__format__.__doc__", doc(&INT___FORMAT___METHODDEF)},
		{"'__format__' + float.__format__.__text_signature__ + '\\n--\\n\\n' + float.__format__.__doc__", doc(&FLOAT___FORMAT___METHODDEF)},
		{"'__format__' + complex.__format__.__text_signature__ + '\\n--\\n\\n' + complex.__format__.__doc__", doc(&COMPLEX___FORMAT___METHODDEF)},
	})
	for _, def := range []*PyMethodDef{&INT___FORMAT___METHODDEF, &FLOAT___FORMAT___METHODDEF, &COMPLEX___FORMAT___METHODDEF} {
		if def.MlName != "__format__" || def.MlFlags != METH_O {
			t.Errorf("%s: flags %#x", def.MlName, def.MlFlags)
		}
	}
}
