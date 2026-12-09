package vm

import (
	"math"
	"testing"
)

// fmtCall returns the case format.format(pyCall), whose positional
// arguments are args and keyword arguments kwargs (keys and values) in
// orochi.
func fmtCall(t *testing.T, ts *ThreadState, format, pyCall string, args []Value, kwargs ...Value) fmtCase {
	return fmtCase{fmtQuote(format) + ".format(" + pyCall + ")", func() Value {
		var kw *DictObject
		if kwargs != nil {
			kw = asDict(fmtD(t, ts, kwargs...))
		}
		return do_string_format(ts, fmtS(format), asTuple(fmtT(args...)), kw)
	}}
}

// fmtMap returns the case format.format_map(pyMapping), whose mapping is
// mapping in orochi.
func fmtMap(ts *ThreadState, format, pyMapping string, mapping Value) fmtCase {
	return fmtCase{fmtQuote(format) + ".format_map(" + pyMapping + ")", func() Value {
		return do_string_format_map(ts, fmtS(format), mapping)
	}}
}

// fmtArgs returns its arguments, the positional arguments of a case.
func fmtArgs(args ...Value) []Value { return args }

func TestUnicodeFormatStringFields(t *testing.T) {
	ts := newTestThreadState(t)
	d := func(kv ...Value) Value { return fmtD(t, ts, kv...) }
	a := fmtS("a")
	var zeroTo20 []Value
	for i := range 20 {
		zeroTo20 = append(zeroTo20, fmtI(int64(i)))
	}
	fmtDiff(t, ts, []fmtCase{
		fmtCall(t, ts, "", "", nil),
		fmtCall(t, ts, "abc", "", nil),
		fmtCall(t, ts, "{}", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "{} {}", "1, 2", fmtArgs(fmtI(1), fmtI(2))),
		fmtCall(t, ts, "{0} {1} {0}", "'a', 'b'", fmtArgs(fmtS("a"), fmtS("b"))),
		fmtCall(t, ts, "{1}{0}", "1, 2", fmtArgs(fmtI(1), fmtI(2))),
		fmtCall(t, ts, "{a}", "a=1", nil, a, fmtI(1)),
		fmtCall(t, ts, "{a} {}", "1, a=2", fmtArgs(fmtI(1)), a, fmtI(2)),
		fmtCall(t, ts, "{a}{0}{a}", "'x', a='y'", fmtArgs(fmtS("x")), a, fmtS("y")),
		fmtCall(t, ts, "{0[0]}", "(5, 6)", fmtArgs(fmtT(fmtI(5), fmtI(6)))),
		fmtCall(t, ts, "{0[1]}", "(5, 6)", fmtArgs(fmtT(fmtI(5), fmtI(6)))),
		fmtCall(t, ts, "{0[a]}", "{'a': 1}", fmtArgs(d(a, fmtI(1)))),
		fmtCall(t, ts, "{0.real}", "3+4j", fmtArgs(fmtC(3, 4))),
		fmtCall(t, ts, "{0.imag:>6}", "3+4j", fmtArgs(fmtC(3, 4))),
		fmtCall(t, ts, "{0[0][1]}", "((1, 2),)", fmtArgs(fmtT(fmtT(fmtI(1), fmtI(2))))),
		fmtCall(t, ts, "{.real}", "5", fmtArgs(fmtI(5))),
		fmtCall(t, ts, "{[0]}", "(7,)", fmtArgs(fmtT(fmtI(7)))),
		fmtCall(t, ts, "{a[1]}", "a=(1, 2)", nil, a, fmtT(fmtI(1), fmtI(2))),
		fmtCall(t, ts, "{0[-1]}", "{'-1': 'x'}", fmtArgs(d(fmtS("-1"), fmtS("x")))),
		fmtCall(t, ts, "{0[ 1]}", "{' 1': 'y'}", fmtArgs(d(fmtS(" 1"), fmtS("y")))),
		fmtCall(t, ts, "{0[1]}", "{1: 'x'}", fmtArgs(d(fmtI(1), fmtS("x")))),
		fmtCall(t, ts, "{0[a.b]}", "{'a.b': 1}", fmtArgs(d(fmtS("a.b"), fmtI(1)))),
		fmtCall(t, ts, "{0[a[b]}", "{'a[b': 1}", fmtArgs(d(fmtS("a[b"), fmtI(1)))),
		fmtCall(t, ts, "{0[}]}", "{'}': 1}", fmtArgs(d(fmtS("}"), fmtI(1)))),
		fmtCall(t, ts, "{0[:]}", "{':': 1}", fmtArgs(d(fmtS(":"), fmtI(1)))),
		fmtCall(t, ts, "{0[!]}", "{'!': 1}", fmtArgs(d(fmtS("!"), fmtI(1)))),
		fmtCall(t, ts, "{0[\u0661\u0662]}", "list(range(20))", fmtArgs(fmtList(ts, zeroTo20))),
		fmtCall(t, ts, "{\u0661}", "'a', 'b'", fmtArgs(fmtS("a"), fmtS("b"))),
		fmtCall(t, ts, "{\u540d}", "\u540d=1", nil, fmtS("\u540d"), fmtI(1)),
		fmtCall(t, ts, "{}", "None", fmtArgs(Py_None)),
		fmtCall(t, ts, "{:>5}|", "None", fmtArgs(Py_None)),
		fmtCall(t, ts, "{}", "True", fmtArgs(Py_True)),
		fmtCall(t, ts, "{:d}", "True", fmtArgs(Py_True)),
		// Escapes.
		fmtCall(t, ts, "{{}}", "", nil),
		fmtCall(t, ts, "{{{0}}}", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "a}}b", "", nil),
		fmtCall(t, ts, "}}{{", "", nil),
		fmtCall(t, ts, "{{0}}", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "x{{{{y", "", nil),
		// Non-ASCII formats and arguments.
		fmtCall(t, ts, "{}\u00e9{}", "'\\u65e5', 1", fmtArgs(fmtS("\u65e5"), fmtI(1))),
		fmtCall(t, ts, "{0:\u00e9^7}", "'ab'", fmtArgs(fmtS("ab"))),
		fmtCall(t, ts, "{0:\U0001F600>4}", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "\U0001F600{}\U0001F600", "'\\xe9'", fmtArgs(fmtS("\u00e9"))),
		fmtCall(t, ts, "\u0100{}", "'x'", fmtArgs(fmtS("x"))),
	})
}

func TestUnicodeFormatStringSpecs(t *testing.T) {
	ts := newTestThreadState(t)
	w, p := fmtS("w"), fmtS("p")
	fmtDiff(t, ts, []fmtCase{
		fmtCall(t, ts, "{!r}", "'a'", fmtArgs(fmtS("a"))),
		fmtCall(t, ts, "{!s}", "1.5", fmtArgs(fmtF(1.5))),
		fmtCall(t, ts, "{!a}", "'\\xe9'", fmtArgs(fmtS("\u00e9"))),
		fmtCall(t, ts, "{0!r:>10}", "'a'", fmtArgs(fmtS("a"))),
		fmtCall(t, ts, "{!r}", "5", fmtArgs(fmtI(5))),
		fmtCall(t, ts, "{!s:^7}", "5", fmtArgs(fmtI(5))),
		fmtCall(t, ts, "{0!s:}", "5", fmtArgs(fmtI(5))),
		fmtCall(t, ts, "{:>5}", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "{:{}}", "1, 5", fmtArgs(fmtI(1), fmtI(5))),
		fmtCall(t, ts, "{:{}{}}", "1, '>', 5", fmtArgs(fmtI(1), fmtS(">"), fmtI(5))),
		fmtCall(t, ts, "{0:{1}}", "'abc', 's'", fmtArgs(fmtS("abc"), fmtS("s"))),
		fmtCall(t, ts, "{:{w}.{p}f}", "3.14159, w=10, p=2", fmtArgs(fmtF(3.14159)), w, fmtI(10), p, fmtI(2)),
		fmtCall(t, ts, "{:,}", "1234567", fmtArgs(fmtI(1234567))),
		fmtCall(t, ts, "{:%}", "0.5", fmtArgs(fmtF(0.5))),
		fmtCall(t, ts, "{0:}", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "{:}", "'x'", fmtArgs(fmtS("x"))),
		fmtCall(t, ts, "{:.2f}|{:+e}|{:#x}", "1.5, 2.5, 255", fmtArgs(fmtF(1.5), fmtF(2.5), fmtI(255))),
		fmtCall(t, ts, "{:^10.2f}", "1+2j", fmtArgs(fmtC(1, 2))),
		fmtCall(t, ts, "{:{}}", "'x', ''", fmtArgs(fmtS("x"), fmtS(""))),
		fmtCall(t, ts, "{:{{}}}", "'x'", fmtArgs(fmtS("x"))),
		fmtCall(t, ts, "{:}}}", "'x'", fmtArgs(fmtS("x"))),
		fmtCall(t, ts, "{0:{1}}", "5, None", fmtArgs(fmtI(5), Py_None)),
		fmtCall(t, ts, "{0:{1}}", "1.5, '.3'", fmtArgs(fmtF(1.5), fmtS(".3"))),
		fmtCall(t, ts, "{:{}>{}}", "'a', '\\u65e5', 4", fmtArgs(fmtS("a"), fmtS("\u65e5"), fmtI(4))),
		fmtCall(t, ts, "{:n}", "1234567", fmtArgs(fmtI(1234567))),
		fmtCall(t, ts, "{:.3}", "float('inf')", fmtArgs(fmtF(math.Inf(1)))),
		// errors
		fmtCall(t, ts, "{0:{1:{2}}}", "'abc', 's', ''", fmtArgs(fmtS("abc"), fmtS("s"), fmtS(""))),
		fmtCall(t, ts, "{:{:{}}}", "1, 2, 3", fmtArgs(fmtI(1), fmtI(2), fmtI(3))),
		fmtCall(t, ts, "{0:d}", "'x'", fmtArgs(fmtS("x"))),
		fmtCall(t, ts, "{:099999999999999999999}", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "{:>5}", "[]", fmtArgs(fmtList(ts, nil))),
		fmtCall(t, ts, "{0!x}", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "{0!\u00e9}", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "{0! }", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "{0!\x7f}", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "{0!rr}", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "{0!r", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "{0!r:", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "{0!", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "{0!}", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "{0:", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "{0:{", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "{0:{}", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "{0:{1}", "1, 2", fmtArgs(fmtI(1), fmtI(2))),
		fmtCall(t, ts, "{0:}}", "1", fmtArgs(fmtI(1))),
	})
}

func TestUnicodeFormatStringErrors(t *testing.T) {
	ts := newTestThreadState(t)
	d := func(kv ...Value) Value { return fmtD(t, ts, kv...) }
	fmtDiff(t, ts, []fmtCase{
		fmtCall(t, ts, "{", "", nil),
		fmtCall(t, ts, "}", "", nil),
		fmtCall(t, ts, "abc{", "", nil),
		fmtCall(t, ts, "abc}", "", nil),
		fmtCall(t, ts, "}abc", "", nil),
		fmtCall(t, ts, "a}b", "", nil),
		fmtCall(t, ts, "{}}", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "a{0", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "{0[}", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "{0[0}", "[1]", fmtArgs(fmtList(ts, []Value{fmtI(1)}))),
		fmtCall(t, ts, "{0]}", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "{0.}", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "{0[]}", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "{0..real}", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "{0[0]x}", "(1,)", fmtArgs(fmtT(fmtI(1)))),
		fmtCall(t, ts, "{0[0]}x", "(1,)", fmtArgs(fmtT(fmtI(1)))),
		fmtCall(t, ts, "{a{}", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "{0}{}", "1, 2", fmtArgs(fmtI(1), fmtI(2))),
		fmtCall(t, ts, "{}{0}", "1, 2", fmtArgs(fmtI(1), fmtI(2))),
		fmtCall(t, ts, "{a}{}{0}", "1, 2, a=3", fmtArgs(fmtI(1), fmtI(2)), fmtS("a"), fmtI(3)),
		fmtCall(t, ts, "{}{:{0}}", "1, 2", fmtArgs(fmtI(1), fmtI(2))),
		fmtCall(t, ts, "{0:{}}", "1, 2", fmtArgs(fmtI(1), fmtI(2))),
		fmtCall(t, ts, "{2}", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "{}", "", nil),
		fmtCall(t, ts, "{} {} {}", "1, 2", fmtArgs(fmtI(1), fmtI(2))),
		fmtCall(t, ts, "{99999999999999999999}", "", nil),
		fmtCall(t, ts, "{9223372036854775807}", "", nil),
		fmtCall(t, ts, "{x}", "", nil),
		fmtCall(t, ts, "{x}", "y=1", nil, fmtS("y"), fmtI(1)),
		fmtCall(t, ts, "{0.foo}", "1", fmtArgs(fmtI(1))),
		fmtCall(t, ts, "{0[5]}", "(1,)", fmtArgs(fmtT(fmtI(1)))),
		fmtCall(t, ts, "{0[a]}", "(1,)", fmtArgs(fmtT(fmtI(1)))),
		fmtCall(t, ts, "{0[1]}", "{'1': 'x'}", fmtArgs(d(fmtS("1"), fmtS("x")))),
		fmtCall(t, ts, "{0[0]}", "1", fmtArgs(fmtI(1))),
	})
}

func TestUnicodeFormatStringMap(t *testing.T) {
	ts := newTestThreadState(t)
	d := func(kv ...Value) Value { return fmtD(t, ts, kv...) }
	a := fmtS("a")
	fmtDiff(t, ts, []fmtCase{
		fmtMap(ts, "{a}", "{'a': 1}", d(a, fmtI(1))),
		fmtMap(ts, "{a.real}{a[0]}", "{'a': (5,)}", d(a, fmtT(fmtI(5)))),
		fmtMap(ts, "{a:>{a}}", "{'a': 3}", d(a, fmtI(3))),
		fmtMap(ts, "abc", "{}", d()),
		fmtMap(ts, "abc", "()", fmtT()),
		fmtMap(ts, "{}", "{}", d()),
		fmtMap(ts, "{0}", "{0: 1}", d(fmtI(0), fmtI(1))),
		fmtMap(ts, "{a}", "{}", d()),
		fmtMap(ts, "{a}", "(1,)", fmtT(fmtI(1))),
		fmtMap(ts, "{a}", "[]", fmtList(ts, nil)),
		fmtMap(ts, "{", "{}", d()),
	})
}

// fmtParser is list(_string.formatter_parser(s)).
func fmtParser(ts *ThreadState, s Value) Value {
	it := formatter_parser(ts, NULL, s)
	if it.IsNULL() {
		return NULL
	}
	var items []Value
	for {
		item := Py_TYPE(it).TpIternext(ts, it)
		if item.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				return NULL
			}
			return fmtList(ts, items)
		}
		items = append(items, item)
	}
}

// fmtSplit is (first, list(rest)) of _string.formatter_field_name_split(s).
func fmtSplit(ts *ThreadState, s Value) Value {
	t := formatter_field_name_split(ts, NULL, s)
	if t.IsNULL() {
		return NULL
	}
	first, rest := PyTuple_GET_ITEM(asTuple(t), 0), PyTuple_GET_ITEM(asTuple(t), 1)
	var items []Value
	for {
		item := Py_TYPE(rest).TpIternext(ts, rest)
		if item.IsNULL() {
			if PyErr_Occurred(ts) != nil {
				return NULL
			}
			return fmtT(first, fmtList(ts, items))
		}
		items = append(items, item)
	}
}

func TestStringModule(t *testing.T) {
	ts := newTestThreadState(t)
	var cases []fmtCase
	for _, s := range []string{
		"", "abc", "{}", "{0}", "{0:>5}", "{!r}", "{a.b[c]!s:{d}}", "x{{y", "x}}y", "a{0}b{1:x}c",
		"{:}", "{0:}", "{!r:}", "{0!x}", "{0[}]}", "{0:{1:{2}}}", "\u00e9{\u65e5!a:\U0001F600^9}",
		"{{}}", "{{{}}}", "}}", "{{",
		// errors, some after the first items
		"{", "}", "a{", "a}b", "{0!", "{0!xy}", "{0!r", "{0:{", "{0", "{a{}", "ab{0}c{",
	} {
		cases = append(cases, fmtCase{"list(_string.formatter_parser(" + fmtQuote(s) + "))", func() Value {
			return fmtParser(ts, fmtS(s))
		}})
	}
	for _, s := range []string{
		"", "a", "0", "a.b", "a[0]", "a[b].c[1][x]", "0.x", ".x", "[0]", "a[ 1]", "a[-1]", "\u0661\u0662",
		"a[\u0661]", "9223372036854775807", "a[9223372036854775807]", "a.\u00e9[\U0001F600]", "a[b.c]",
		// errors, some after the first items
		"a.", "a[", "a[0]x", "a[]", "a..b", "a[0].", "99999999999999999999", "a[99999999999999999999]",
	} {
		cases = append(cases, fmtCase{"(lambda t: (t[0], list(t[1])))(_string.formatter_field_name_split(" + fmtQuote(s) + "))", func() Value {
			return fmtSplit(ts, fmtS(s))
		}})
	}
	cases = append(cases,
		fmtCase{"_string.formatter_parser(5)", func() Value { return formatter_parser(ts, NULL, fmtI(5)) }},
		fmtCase{"_string.formatter_field_name_split(None)", func() Value { return formatter_field_name_split(ts, NULL, Py_None) }},
		fmtCase{"(type(_string.formatter_parser('')).__name__, type(_string.formatter_field_name_split('')[1]).__name__)", func() Value {
			return fmtT(fmtS(Py_TYPE(formatter_parser(ts, NULL, fmtS(""))).TpName),
				fmtS(Py_TYPE(PyTuple_GET_ITEM(asTuple(formatter_field_name_split(ts, NULL, fmtS(""))), 1)).TpName))
		}},
		fmtCase{"(_string.__name__, _string.__doc__, _string.formatter_parser.__doc__, _string.formatter_field_name_split.__doc__)", func() Value {
			m := PyInit__string(ts)
			if m.IsNULL() {
				return NULL
			}
			var items []Value
			for _, path := range [][]string{{"__name__"}, {"__doc__"}, {"formatter_parser", "__doc__"}, {"formatter_field_name_split", "__doc__"}} {
				v := m
				for _, name := range path {
					if v = PyObject_GetAttrString(ts, v, name); v.IsNULL() {
						return NULL
					}
				}
				items = append(items, v)
			}
			return fmtT(items...)
		}},
	)
	fmtDiff(t, ts, cases)
}
