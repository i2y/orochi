package vm

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"testing"
)

// The differential tests of longobject.go and longobject_format.go run the
// same operations in CPython 3.15 (runCPython) and in orochi and compare
// what they print: the repr of the result, or the type and message of the
// exception raised. The C API functions without a Python name are compared
// through CPython's _testcapi and _testlimitedcapi modules.

// longCase is one line of a differential test: py is a Python expression,
// whose outcome r() prints in CPython, and fn computes the same in orochi.
type longCase struct {
	py string
	fn func() Value
}

// longPrelude defines r(), which prints the outcome of a case; withlim(),
// which runs f under sys.set_int_max_str_digits(n); nb(), which runs
// PyLong_AsNativeBytes; and MyInt, a subclass of int.
const longPrelude = `import sys
try:
    import _testcapi, _testlimitedcapi
except ImportError:
    pass
def r(f):
    try:
        print(repr(f()))
    except Exception as e:
        print(f"{type(e).__name__}: {e}")
def withlim(n, f):
    old = sys.get_int_max_str_digits()
    sys.set_int_max_str_digits(n)
    try:
        return f()
    finally:
        sys.set_int_max_str_digits(old)
def M(o, name):
    # The bound method, as PyObject_GetAttrString returns it: called through
    # it, errors name the type of o (bool.bit_length()), where o.name(...)
    # names the type that defines the method (int.bit_length()).
    return getattr(o, name)
def nb(v, n, flags):
    buf = bytearray(n)
    res = _testcapi.pylong_asnativebytes(v, buf, n, flags)
    return (res, bytes(buf))
MyInt = type('MyInt', (int,), {})
`

// longDiff runs the statements src and then the cases in CPython, a batch
// at a time, and compares each line it prints with the outcome of the case
// in orochi.
func longDiff(t *testing.T, ts *ThreadState, src string, cases []longCase) {
	t.Helper()
	longDiffRun(t, ts, src, cases, runCPython)
}

// longDiffRun is longDiff with the CPython of run, for the cases whose
// behavior 3.15 changed deliberately.
func longDiffRun(t *testing.T, ts *ThreadState, src string, cases []longCase, run func(testing.TB, string) string) {
	t.Helper()
	const batch = 1500
	for start := 0; start < len(cases); start += batch {
		part := cases[start:min(start+batch, len(cases))]
		var b strings.Builder
		b.WriteString(longPrelude)
		b.WriteString(src)
		for _, c := range part {
			fmt.Fprintf(&b, "r(lambda: %s)\n", c.py)
		}
		t.Logf("%d cases", len(part))
		out := run(t, b.String())
		want := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
		if len(want) != len(part) {
			t.Fatalf("CPython printed %d lines for %d cases", len(want), len(part))
		}
		for i, c := range part {
			if got := longOutcome(t, ts, c.fn()); got != want[i] {
				t.Errorf("%s\n got: %s\nwant: %s", c.py, longClip(got), longClip(want[i]))
			}
		}
	}
}

// longClip shortens a long outcome for a failure message.
func longClip(s string) string {
	if len(s) > 300 {
		return s[:300] + fmt.Sprintf("... (%d bytes)", len(s))
	}
	return s
}

// longOutcome is what r() prints for the result v: its repr, or the type
// and message of the exception raised when v is NULL or its repr fails. A
// NULL without an exception, or a result with one set, gives a string in
// angle brackets that no case expects.
func longOutcome(t *testing.T, ts *ThreadState, v Value) string {
	t.Helper()
	if !v.IsNULL() {
		if PyErr_Occurred(ts) != nil {
			return "<a result with an exception set: " + formatExceptionForPanic(ts) + ">"
		}
		longCheckInline(t, v)
		v = PyObject_Repr(ts, v)
	}
	if v.IsNULL() {
		exc := PyErr_GetRaisedException(ts)
		if exc.IsNULL() {
			return "<NULL without an exception>"
		}
		msg := PyObject_Str(ts, exc)
		if msg.IsNULL() {
			return "<str() of the exception failed: " + formatExceptionForPanic(ts) + ">"
		}
		return Py_TYPE(exc).TpName + ": " + asStr(msg).goString()
	}
	return asStr(v).goString()
}

// longCheckInline checks the representation of the exact ints in v and in
// its items when v is a tuple: an exact int whose value fits in an int64 is
// held in a Value, never in a LongObject.
func longCheckInline(t *testing.T, v Value) {
	t.Helper()
	if PyTuple_Check(v) {
		for _, item := range asTuple(v).ObItem {
			longCheckInline(t, item)
		}
		return
	}
	if PyLong_CheckExact(v) && v.O != smallIntObject {
		if b := asLong(v).big; b == nil || b.IsInt64() {
			t.Errorf("the int %v fits in an int64 but is a LongObject", longBig(v))
		}
	}
}

// pyStr returns a Python literal of the str s.
func pyStr(s string) string { return strconv.QuoteToASCII(s) }

// pyBytes returns a Python literal of the bytes s.
func pyBytes(s string) string {
	var b strings.Builder
	b.WriteString("b'")
	for i := 0; i < len(s); i++ {
		fmt.Fprintf(&b, "\\x%02x", s[i])
	}
	b.WriteString("'")
	return b.String()
}

// longValues returns the ints that the Python expressions exprs evaluate to
// in CPython, made in orochi from their hexadecimal digits; True and False
// are the bools.
func longValues(t *testing.T, exprs []string) []Value {
	t.Helper()
	var b strings.Builder
	for _, e := range exprs {
		fmt.Fprintf(&b, "print(hex(%s))\n", e)
	}
	out := strings.Fields(runCPython(t, b.String()))
	if len(out) != len(exprs) {
		t.Fatalf("CPython printed %d values for %d expressions", len(out), len(exprs))
	}
	vals := make([]Value, len(exprs))
	for i, h := range out {
		switch exprs[i] {
		case "True":
			vals[i] = Py_True
			continue
		case "False":
			vals[i] = Py_False
			continue
		}
		vals[i] = longFromHex(t, h)
	}
	return vals
}

// longFromHex returns the int of the Python hex() string h.
func longFromHex(t *testing.T, h string) Value {
	t.Helper()
	neg := strings.HasPrefix(h, "-")
	h = strings.TrimPrefix(strings.TrimPrefix(h, "-"), "0x")
	z, ok := new(big.Int).SetString(h, 16)
	if !ok {
		t.Fatalf("bad hex %q", h)
	}
	if neg {
		z.Neg(z)
	}
	return PyLong_FromBig(z)
}

// longPyList returns the Python statement that defines name as the list of
// the expressions exprs.
func longPyList(name string, exprs []string) string {
	return name + " = [" + strings.Join(exprs, ", ") + "]\n"
}

// longHelper calls Python objects from orochi's side of a test.
type longHelper struct {
	t  *testing.T
	ts *ThreadState
}

// call calls fn with the positional arguments args and then the keyword
// arguments named kw, whose values end args.
func (h longHelper) call(fn Value, args []Value, kw ...string) Value {
	var kwnames *TupleObject
	if len(kw) > 0 {
		names := make([]Value, len(kw))
		for i, k := range kw {
			names[i] = PyUnicode_FromString(k)
		}
		kwnames = asTuple(PyTuple_Pack(names...))
	}
	return PyObject_Vectorcall(h.ts, fn, args, kwnames)
}

// meth calls the method name of self.
func (h longHelper) meth(self Value, name string, args []Value, kw ...string) Value {
	m := PyObject_GetAttrString(h.ts, self, name)
	if m.IsNULL() {
		return NULL
	}
	return h.call(m, args, kw...)
}

// attr returns self.name.
func (h longHelper) attr(self Value, name string) Value {
	return PyObject_GetAttrString(h.ts, self, name)
}

// strLen returns len(str(v)), or NULL when v is NULL or str() fails.
func (h longHelper) strLen(v Value) Value {
	if v.IsNULL() {
		return NULL
	}
	s := PyObject_Str(h.ts, v)
	if s.IsNULL() {
		return NULL
	}
	return MakeInt(int64(PyUnicode_GET_LENGTH(asStr(s))))
}

// format returns _PyLong_Format(v, base), or NULL when v is NULL.
func (h longHelper) format(v Value, base int) Value {
	if v.IsNULL() {
		return NULL
	}
	return _PyLong_Format(h.ts, v, base)
}

// withLimit runs f with the interpreter's digit limit n, as withlim() does.
func (h longHelper) withLimit(n int, f func() Value) func() Value {
	return func() Value {
		old := h.ts.interp.intMaxStrDigits
		h.ts.interp.intMaxStrDigits = n
		defer func() { h.ts.interp.intMaxStrDigits = old }()
		return f()
	}
}

// list returns the list of items, made by calling list.
func (h longHelper) list(items ...Value) Value {
	h.t.Helper()
	return mustOK(h.t, h.ts, h.call(typeValue(&PyList_Type), []Value{PyTuple_Pack(items...)}))
}

// intType is int.
func (h longHelper) intType() Value { return typeValue(&PyLong_Type) }

// myInt returns MyInt, the subclass of int that longPrelude defines.
func (h longHelper) myInt() Value {
	h.t.Helper()
	return mustOK(h.t, h.ts, h.call(typeValue(&PyType_Type), []Value{
		PyUnicode_FromString("MyInt"), PyTuple_Pack(typeValue(&PyLong_Type)), PyDict_New(),
	}))
}

// longDec returns the int of the decimal string s, made with math/big.
func longDec(s string) Value {
	z, ok := new(big.Int).SetString(s, 10)
	if !ok {
		panic("bad decimal " + s)
	}
	return PyLong_FromBig(z)
}

// longPow2 returns 2**n.
func longPow2(n uint) Value { return PyLong_FromBig(new(big.Int).Lsh(big.NewInt(1), n)) }

// TestLongFromStringDiff compares int(s) and int(s, base) of strs and bytes:
// prefixes, signs, underscores, whitespace, Unicode digits and spaces, NULs,
// invalid literals and their messages.
func TestLongFromStringDiff(t *testing.T) {
	ts := newTestThreadState(t)
	h := longHelper{t, ts}
	strs := []string{
		"0", "-0", "+0", "00", "000", "0_0", "00_0", "0_7", "007", "010", "1_000",
		"1__000", "_1", "1_", "_", "__", "1_2_3", " 12 ", "\t+12\n", "\v\f\r12\x1c",
		"- 12", "+-1", "--1", "+", "-", "", " ", "12a", "1e5", "1.5", "1 2",
		"0x1f", "0X1F", "-0x10", "0x_1f", "0x1f_", "0x__1f", "0x", "0x_", "0x 1",
		"0 x1", "0xg", "0o17", "0O17", "+0o10", "0o8", "0o", "0b101", "0B101",
		"-0b1", "0b_101", "0b__101", "0_b101", "0b2", "0b", "z", "Z", "zz", "Zz9",
		"10", "9", "35", "١٢", "١_٢", "1١2", "๑",
		"\U0001d7ce\U0001d7cf", "०१२", " 12 ", "１２",
		"12é", "é12", " ", "　-7　", "1\x002", "1\x00", "\x001",
		"7\x7f", "\x7f7", " \t\n 7 \t\n ", "9223372036854775807", "9223372036854775808",
		"-9223372036854775808", "-9223372036854775809", "18446744073709551615",
		"18446744073709551616", "1" + strings.Repeat("0", 30), "-" + strings.Repeat("9", 100),
		strings.Repeat("1", 64), "0b" + strings.Repeat("1", 100), "0x" + strings.Repeat("f", 40),
		"0o" + strings.Repeat("7", 40), "1" + strings.Repeat("_0", 40), strings.Repeat("z", 30),
		"0x" + strings.Repeat("0", 50) + "1", strings.Repeat("0", 50) + "1",
		strings.Repeat("1", 210) + "x", " " + strings.Repeat("١", 250) + "?",
	}
	bases := []int{-1, 0, 2, 3, 8, 10, 16, 32, 36}
	var cases []longCase
	for _, s := range strs {
		u := PyUnicode_FromString(s)
		bs := PyBytes_FromString(s)
		for _, base := range bases {
			if base < 0 {
				cases = append(cases,
					longCase{"int(" + pyStr(s) + ")", func() Value { return h.call(h.intType(), []Value{u}) }},
					longCase{"int(" + pyBytes(s) + ")", func() Value { return h.call(h.intType(), []Value{bs}) }})
				continue
			}
			b := MakeInt(int64(base))
			cases = append(cases,
				longCase{fmt.Sprintf("int(%s, %d)", pyStr(s), base), func() Value { return h.call(h.intType(), []Value{u, b}) }},
				longCase{fmt.Sprintf("int(%s, %d)", pyBytes(s), base), func() Value { return h.call(h.intType(), []Value{bs, b}) }})
		}
	}
	for _, s := range []string{"\xff", "12\xff", "\xc3", "1\xc3\xa9", strings.Repeat("1", 199) + "\xc3\xa9"} {
		bs := PyBytes_FromString(s)
		cases = append(cases,
			longCase{"int(" + pyBytes(s) + ")", func() Value { return h.call(h.intType(), []Value{bs}) }},
			longCase{"int(" + pyBytes(s) + ", 0)", func() Value { return h.call(h.intType(), []Value{bs, MakeInt(0)}) }})
	}

	ten := PyUnicode_FromString("10")
	cases = append(cases, []longCase{
		{"int()", func() Value { return h.call(h.intType(), nil) }},
		{"int('10', 1)", func() Value { return h.call(h.intType(), []Value{ten, MakeInt(1)}) }},
		{"int('10', 37)", func() Value { return h.call(h.intType(), []Value{ten, MakeInt(37)}) }},
		{"int('10', -1)", func() Value { return h.call(h.intType(), []Value{ten, MakeInt(-1)}) }},
		{"int('10', 2**100)", func() Value { return h.call(h.intType(), []Value{ten, longPow2(100)}) }},
		{"int('10', -2**100)", func() Value {
			return h.call(h.intType(), []Value{ten, PyNumber_Negative(ts, longPow2(100))})
		}},
		{"int('10', '2')", func() Value { return h.call(h.intType(), []Value{ten, PyUnicode_FromString("2")}) }},
		{"int('10', 2.0)", func() Value { return h.call(h.intType(), []Value{ten, PyFloat_FromDouble(2)}) }},
		{"int('10', True)", func() Value { return h.call(h.intType(), []Value{ten, Py_True}) }},
		{"int('10', None)", func() Value { return h.call(h.intType(), []Value{ten, Py_None}) }},
		{"int('10', base=16)", func() Value { return h.call(h.intType(), []Value{ten, MakeInt(16)}, "base") }},
		{"int('0x10', base=0)", func() Value {
			return h.call(h.intType(), []Value{PyUnicode_FromString("0x10"), MakeInt(0)}, "base")
		}},
		{"int(base=10)", func() Value { return h.call(h.intType(), []Value{MakeInt(10)}, "base") }},
		{"int(x='10')", func() Value { return h.call(h.intType(), []Value{ten}, "x") }},
		{"int('10', 2, base=3)", func() Value { return h.call(h.intType(), []Value{ten, MakeInt(2), MakeInt(3)}, "base") }},
		{"int('1', 2, 3)", func() Value { return h.call(h.intType(), []Value{ten, MakeInt(2), MakeInt(3)}) }},
		{"int(12, 10)", func() Value { return h.call(h.intType(), []Value{MakeInt(12), MakeInt(10)}) }},
		{"int(12.5, 10)", func() Value { return h.call(h.intType(), []Value{PyFloat_FromDouble(12.5), MakeInt(10)}) }},
		{"int(None)", func() Value { return h.call(h.intType(), []Value{Py_None}) }},
		{"int(12.9)", func() Value { return h.call(h.intType(), []Value{PyFloat_FromDouble(12.9)}) }},
		{"int(-12.9)", func() Value { return h.call(h.intType(), []Value{PyFloat_FromDouble(-12.9)}) }},
		{"int(1e300)", func() Value { return h.call(h.intType(), []Value{PyFloat_FromDouble(1e300)}) }},
		{"int(float('inf'))", func() Value { return h.call(h.intType(), []Value{PyFloat_FromDouble(math.Inf(1))}) }},
		{"int(float('nan'))", func() Value { return h.call(h.intType(), []Value{PyFloat_FromDouble(math.NaN())}) }},
		{"int(True)", func() Value { return h.call(h.intType(), []Value{Py_True}) }},
		{"type(int(True))", func() Value { return typeValue(Py_TYPE(h.call(h.intType(), []Value{Py_True}))) }},
		{"int(2**100)", func() Value { return h.call(h.intType(), []Value{longPow2(100)}) }},
		{"int(())", func() Value { return h.call(h.intType(), []Value{PyTuple_Pack()}) }},
	}...)
	longDiff(t, ts, "", cases)
}

// TestLongDigitLimitDiff compares the checks of sys.set_int_max_str_digits
// in both directions, including the quick pre-check of str() and the
// conversions of more than 1000 digits, which CPython's _pylong module
// does without the exact check.
func TestLongDigitLimitDiff(t *testing.T) {
	ts := newTestThreadState(t)
	h := longHelper{t, ts}
	parse := func(s string, base int) func() Value {
		return func() Value {
			return h.call(h.intType(), []Value{PyUnicode_FromString(s), MakeInt(int64(base))})
		}
	}
	pow := func(x, y int64) Value { return PyNumber_Power(ts, MakeInt(x), MakeInt(y), Py_None) }
	shl := func(n int64) Value { return PyNumber_Lshift(ts, MakeInt(1), MakeInt(n)) }
	cases := []longCase{
		{"len(str(int('1'*4300)))", func() Value { return h.strLen(parse(strings.Repeat("1", 4300), 10)()) }},
		{"int('1'*4301)", parse(strings.Repeat("1", 4301), 10)},
		{"len(str(int('-' + '1'*4300)))", func() Value { return h.strLen(parse("-"+strings.Repeat("1", 4300), 10)()) }},
		{"int(' '*5000 + '1'*10 + ' '*5000)", parse(strings.Repeat(" ", 5000)+strings.Repeat("1", 10)+strings.Repeat(" ", 5000), 10)},
		{"int('0'*4301)", parse(strings.Repeat("0", 4301), 10)},
		{"int('1_'*4300 + '1')", parse(strings.Repeat("1_", 4300)+"1", 10)},
		{"len(str(int('1_'*4299 + '1')))", func() Value { return h.strLen(parse(strings.Repeat("1_", 4299)+"1", 10)()) }},
		{"len(hex(int('f'*5000, 16)))", func() Value { return h.strLen(h.format(parse(strings.Repeat("f", 5000), 16)(), 16)) }},
		{"int('1'*4301, 36)", parse(strings.Repeat("1", 4301), 36)},
		{"int('1'*4301, 32).bit_length()", func() Value {
			v := parse(strings.Repeat("1", 4301), 32)()
			if v.IsNULL() {
				return NULL
			}
			return h.meth(v, "bit_length", nil)
		}},
		{"int('1'*4301, 0)", parse(strings.Repeat("1", 4301), 0)},
		{"int(b'1'*4301)", func() Value {
			return h.call(h.intType(), []Value{PyBytes_FromString(strings.Repeat("1", 4301))})
		}},
		{"withlim(0, lambda: len(str(int('7'*10000))))", h.withLimit(0, func() Value { return h.strLen(parse(strings.Repeat("7", 10000), 10)()) })},
		{"withlim(0, lambda: int('9'*7000) % 1000003)", h.withLimit(0, func() Value {
			return PyNumber_Remainder(ts, parse(strings.Repeat("9", 7000), 10)(), MakeInt(1000003))
		})},
		{"withlim(640, lambda: int('1'*641))", h.withLimit(640, parse(strings.Repeat("1", 641), 10))},
		{"withlim(640, lambda: len(str(int('1'*640))))", h.withLimit(640, func() Value { return h.strLen(parse(strings.Repeat("1", 640), 10)()) })},
		{"str(10**4300)", func() Value { return PyObject_Str(ts, pow(10, 4300)) }},
		{"repr(10**4300)", func() Value { return PyObject_Repr(ts, pow(10, 4300)) }},
		{"len(str(10**4299))", func() Value { return h.strLen(pow(10, 4299)) }},
		{"len(str(-10**4299))", func() Value { return h.strLen(PyNumber_Negative(ts, pow(10, 4299))) }},
		{"str(2**14300)", func() Value { return PyObject_Str(ts, pow(2, 14300)) }},
		{"str(2**20000)", func() Value { return PyObject_Str(ts, pow(2, 20000)) }},
		{"withlim(10000, lambda: len(str(1<<33599)))", h.withLimit(10000, func() Value { return h.strLen(shl(33599)) })},
		{"withlim(10000, lambda: len(str(1<<33600)))", h.withLimit(10000, func() Value { return h.strLen(shl(33600)) })},
		{"withlim(9000, lambda: len(str(1<<29999)))", h.withLimit(9000, func() Value { return h.strLen(shl(29999)) })},
		{"withlim(9000, lambda: len(str(1<<30000)))", h.withLimit(9000, func() Value { return h.strLen(shl(30000)) })},
		{"withlim(1000, lambda: len(str(-(10**999))))", h.withLimit(1000, func() Value { return h.strLen(PyNumber_Negative(ts, pow(10, 999))) })},
		{"withlim(1000, lambda: str(10**1000))", h.withLimit(1000, func() Value { return PyObject_Str(ts, pow(10, 1000)) })},
		{"withlim(0, lambda: len(str(1 << 100000)))", h.withLimit(0, func() Value { return h.strLen(shl(100000)) })},
		{"withlim(0, lambda: len(str(-(7 ** 20000))))", h.withLimit(0, func() Value { return h.strLen(PyNumber_Negative(ts, pow(7, 20000))) })},
	}
	longDiff(t, ts, "", cases)
}

// longExprs are the operands of the differential tests: zero, the edges of
// CPython's compact ints and of int64, huge ints, and the bools.
var longExprs = []string{
	"0", "1", "-1", "2", "-2", "3", "-7", "10", "255", "-256", "2**30-1", "2**30",
	"-2**30", "2**31", "2**53+1", "2**62", "2**63-1", "-2**63", "2**63", "-2**63-1",
	"2**64-1", "2**64", "-2**64", "3**40", "-3**41", "10**25", "2**100",
	"-(2**100)+1", "7**100", "-(10**60)-3", "2**1000", "-(3**700)", "True", "False",
}

// TestLongFormatDiff compares repr(), str(), bin(), oct() and hex().
func TestLongFormatDiff(t *testing.T) {
	ts := newTestThreadState(t)
	h := longHelper{t, ts}
	vals := longValues(t, longExprs)
	var cases []longCase
	for i, v := range vals {
		x := fmt.Sprintf("V[%d]", i)
		cases = append(cases,
			longCase{"repr(" + x + ")", func() Value { return PyObject_Repr(ts, v) }},
			longCase{"str(" + x + ")", func() Value { return PyObject_Str(ts, v) }},
			longCase{"bin(" + x + ")", func() Value { return h.format(v, 2) }},
			longCase{"oct(" + x + ")", func() Value { return h.format(v, 8) }},
			longCase{"hex(" + x + ")", func() Value { return h.format(v, 16) }},
			longCase{"int.__repr__(" + x + ")", func() Value { return long_to_decimal_string(ts, v) }},
		)
	}
	longDiff(t, ts, longPyList("V", longExprs), cases)

	// The writers produce the strings _PyLong_Format does.
	for _, v := range vals {
		for _, base := range []int{2, 8, 10, 16} {
			want := asStr(mustOK(t, ts, _PyLong_Format(ts, v, base))).goString()
			var w PyUnicodeWriter
			w.WriteASCII(ts, "<")
			if _PyLong_FormatWriter(ts, &w, v, base, true) < 0 {
				t.Fatal(formatExceptionForPanic(ts))
			}
			if got := asStr(w.Finish(ts)).goString(); got != "<"+want {
				t.Errorf("_PyLong_FormatWriter(%s, %d) = %q, want %q", want, base, got, "<"+want)
			}
			got := _PyLong_FormatBytesWriter(ts, []byte("<"), v, base, true)
			if string(got) != "<"+want {
				t.Errorf("_PyLong_FormatBytesWriter(%s, %d) = %q, want %q", want, base, got, "<"+want)
			}
			if base != 10 {
				var w PyUnicodeWriter
				_PyLong_FormatWriter(ts, &w, v, base, false)
				if got, want := asStr(w.Finish(ts)).goString(), strings.Replace(want, "0"+string("box"[base/8]), "", 1); got != want {
					t.Errorf("_PyLong_FormatWriter(%s, %d, no prefix) = %q, want %q", want, base, got, want)
				}
			}
		}
	}
}

// longBinops are the binary operators of TestLongArithDiff, with the
// functions of the number protocol that apply them.
var longBinops = []struct {
	op string
	fn func(ts *ThreadState, a, b Value) Value
}{
	{"+", PyNumber_Add},
	{"-", PyNumber_Subtract},
	{"*", PyNumber_Multiply},
	{"//", PyNumber_FloorDivide},
	{"%", PyNumber_Remainder},
	{"/", PyNumber_TrueDivide},
	{"&", PyNumber_And},
	{"|", PyNumber_Or},
	{"^", PyNumber_Xor},
	{"<", func(ts *ThreadState, a, b Value) Value { return PyObject_RichCompare(ts, a, b, Py_LT) }},
	{"<=", func(ts *ThreadState, a, b Value) Value { return PyObject_RichCompare(ts, a, b, Py_LE) }},
	{"==", func(ts *ThreadState, a, b Value) Value { return PyObject_RichCompare(ts, a, b, Py_EQ) }},
	{"!=", func(ts *ThreadState, a, b Value) Value { return PyObject_RichCompare(ts, a, b, Py_NE) }},
	{">", func(ts *ThreadState, a, b Value) Value { return PyObject_RichCompare(ts, a, b, Py_GT) }},
	{">=", func(ts *ThreadState, a, b Value) Value { return PyObject_RichCompare(ts, a, b, Py_GE) }},
}

// TestLongArithDiff compares the binary operators and divmod() on every
// pair of operands.
func TestLongArithDiff(t *testing.T) {
	ts := newTestThreadState(t)
	vals := longValues(t, longExprs)
	var cases []longCase
	for i, a := range vals {
		for j, b := range vals {
			x, y := fmt.Sprintf("V[%d]", i), fmt.Sprintf("V[%d]", j)
			for _, op := range longBinops {
				cases = append(cases, longCase{x + " " + op.op + " " + y, func() Value { return op.fn(ts, a, b) }})
			}
			cases = append(cases, longCase{"divmod(" + x + ", " + y + ")", func() Value { return PyNumber_Divmod(ts, a, b) }})
		}
	}
	longDiff(t, ts, longPyList("V", longExprs), cases)
}

// TestLongMixedDiff compares the binary operators, divmod() and pow() of
// ints with floats and with objects that are neither numbers nor sequences
// (None, Ellipsis): the int slots
// return NotImplemented, and the float slots or the error of the number
// protocol give the result.
func TestLongMixedDiff(t *testing.T) {
	ts := newTestThreadState(t)
	ints := []string{"0", "1", "-7", "2**53+1", "2**63", "-(2**100)", "10**400", "True"}
	vals := longValues(t, ints)
	others := []struct {
		py string
		v  Value
	}{
		{"1.5", PyFloat_FromDouble(1.5)}, {"-2.0", PyFloat_FromDouble(-2)}, {"0.0", PyFloat_FromDouble(0)},
		{"float('inf')", PyFloat_FromDouble(math.Inf(1))}, {"float('nan')", PyFloat_FromDouble(math.NaN())},
		{"9007199254740992.0", PyFloat_FromDouble(1 << 53)}, {"None", Py_None}, {"...", Py_Ellipsis},
	}
	var cases []longCase
	for i, a := range vals {
		x := fmt.Sprintf("V[%d]", i)
		for _, o := range others {
			for _, op := range longBinops {
				cases = append(cases,
					longCase{x + " " + op.op + " " + o.py, func() Value { return op.fn(ts, a, o.v) }},
					longCase{o.py + " " + op.op + " " + x, func() Value { return op.fn(ts, o.v, a) }})
			}
			cases = append(cases,
				longCase{"divmod(" + x + ", " + o.py + ")", func() Value { return PyNumber_Divmod(ts, a, o.v) }},
				longCase{"pow(" + x + ", " + o.py + ")", func() Value { return PyNumber_Power(ts, a, o.v, Py_None) }},
				longCase{"pow(" + o.py + ", " + x + ")", func() Value { return PyNumber_Power(ts, o.v, a, Py_None) }},
				longCase{"pow(" + x + ", 2, " + o.py + ")", func() Value { return PyNumber_Power(ts, a, MakeInt(2), o.v) }})
		}
	}
	longDiff(t, ts, longPyList("V", ints), cases)
}

// TestLongTrueDivideDiff compares int / int where the rounding matters:
// halfway cases, subnormal results, underflow, overflow and signed zeros.
func TestLongTrueDivideDiff(t *testing.T) {
	ts := newTestThreadState(t)
	pairs := [][2]string{
		{"1", "3"}, {"-1", "3"}, {"0", "-5"}, {"-0", "5"}, {"0", "2**2000"}, {"0", "-(2**2000)"},
		{"2**53+1", "1"}, {"2**54+3", "2"}, {"2**54+2", "1"}, {"2**54+6", "1"},
		{"2**1100", "3"}, {"-(2**1100)", "3"}, {"1", "2**1100"}, {"-1", "2**1100"},
		{"1", "2**1074"}, {"1", "2**1075"}, {"3", "2**1076"}, {"-3", "2**1076"},
		{"1", "2**1022"}, {"2**1023 + 1", "2**2045"}, {"10**400", "10**399"},
		{"3**700", "2**1100"}, {"2**1024 - 2**970", "1"}, {"2**1024 - 2**969", "1"},
		{"2**1024 - 2**969 - 1", "1"}, {"2**1025", "2"}, {"2**1025 - 1", "2"},
		{"10**308 * 2", "1"}, {"10**309", "10"}, {"1", "0"}, {"0", "0"}, {"2**100", "0"},
		{"2**60 + 1", "2**60"}, {"2**200 + 1", "2**200"}, {"-(2**200) - 1", "2**147"},
		{"7**300", "3**400"}, {"-(7**300)", "-(3**400)"}, {"2**1080", "2**3"},
		{"(2**53 + 1) * 2**1000", "2**1000"}, {"(2**53 + 3) * 2**1000", "2**1000"},
		{"2**64 - 1", "2**64"}, {"2**64 + 1", "2**64 - 1"}, {"6", "-4"}, {"-2**63", "-1"},
		{"2**63", "2**63 - 1"}, {"1", "3**1000"}, {"3**1000", "3**1000 + 1"},
	}
	var exprs []string
	for _, p := range pairs {
		exprs = append(exprs, p[0], p[1])
	}
	vals := longValues(t, exprs)
	var cases []longCase
	for i := range pairs {
		a, b := vals[2*i], vals[2*i+1]
		cases = append(cases, longCase{
			fmt.Sprintf("V[%d] / V[%d]", 2*i, 2*i+1),
			func() Value { return PyNumber_TrueDivide(ts, a, b) },
		})
	}
	longDiff(t, ts, longPyList("V", exprs), cases)
}

// TestLongPowDiff compares pow() with and without a modulus: negative
// exponents, modular inverses, negative and unit moduli, and the errors.
func TestLongPowDiff(t *testing.T) {
	ts := newTestThreadState(t)
	bases := []string{"0", "1", "-1", "2", "-3", "7", "10", "2**64+1", "-(10**30)", "2**1000"}
	exps := []string{"0", "1", "2", "3", "5", "63", "64", "100", "-1", "-2", "-64", "10**20", "2**64"}
	mods := []string{"1", "-1", "2", "7", "-7", "12", "10**9+7", "2**64", "-(2**61-1)", "0", "3**50"}
	exprs := append(append(append([]string{}, bases...), exps...), mods...)
	vals := longValues(t, exprs)
	bv, ev, mv := vals[:len(bases)], vals[len(bases):len(bases)+len(exps)], vals[len(bases)+len(exps):]
	var cases []longCase
	for i, b := range bv {
		for j, e := range ev {
			x, y := fmt.Sprintf("V[%d]", i), fmt.Sprintf("V[%d]", len(bases)+j)
			// Without a modulus, skip the results too large to compute.
			if exps[j] == "10**20" || exps[j] == "2**64" {
				if bases[i] != "0" && bases[i] != "1" && bases[i] != "-1" {
					continue
				}
			}
			cases = append(cases, longCase{"pow(" + x + ", " + y + ")", func() Value {
				return PyNumber_Power(ts, b, e, Py_None)
			}})
			for k, m := range mv {
				z := fmt.Sprintf("V[%d]", len(bases)+len(exps)+k)
				cases = append(cases, longCase{"pow(" + x + ", " + y + ", " + z + ")", func() Value {
					return PyNumber_Power(ts, b, e, m)
				}})
			}
		}
	}
	cases = append(cases, []longCase{
		{"pow(2, 3, 5.0)", func() Value { return PyNumber_Power(ts, MakeInt(2), MakeInt(3), PyFloat_FromDouble(5)) }},
		{"pow(2, -1, 5.0)", func() Value { return PyNumber_Power(ts, MakeInt(2), MakeInt(-1), PyFloat_FromDouble(5)) }},
		{"pow(2.0, 3, 5)", func() Value { return PyNumber_Power(ts, PyFloat_FromDouble(2), MakeInt(3), MakeInt(5)) }},
		{"pow(2, 0.5)", func() Value { return PyNumber_Power(ts, MakeInt(2), PyFloat_FromDouble(0.5), Py_None) }},
		{"pow(-8, -1)", func() Value { return PyNumber_Power(ts, MakeInt(-8), MakeInt(-1), Py_None) }},
		{"pow(3**700, -1)", func() Value {
			return PyNumber_Power(ts, PyNumber_Power(ts, MakeInt(3), MakeInt(700), Py_None), MakeInt(-1), Py_None)
		}},
		{"pow(True, 2)", func() Value { return PyNumber_Power(ts, Py_True, MakeInt(2), Py_None) }},
		{"pow(2, True, 3)", func() Value { return PyNumber_Power(ts, MakeInt(2), Py_True, MakeInt(3)) }},
	}...)
	longDiff(t, ts, longPyList("V", exprs), cases)
}

// TestLongShiftDiff compares << and >> with small, huge and negative
// shift counts.
func TestLongShiftDiff(t *testing.T) {
	ts := newTestThreadState(t)
	shifts := []string{"0", "1", "2", "29", "30", "31", "59", "62", "63", "64", "65", "100", "1000",
		"-1", "-(2**100)", "2**62", "2**63-1", "2**63", "2**64", "2**100", "True"}
	exprs := append(append([]string{}, longExprs...), shifts...)
	vals := longValues(t, exprs)
	var cases []longCase
	for i, a := range vals[:len(longExprs)] {
		for j, s := range vals[len(longExprs):] {
			x, y := fmt.Sprintf("V[%d]", i), fmt.Sprintf("V[%d]", len(longExprs)+j)
			// The huge left shifts fail at once in CPython too: its
			// long_alloc refuses more than MAX_LONG_DIGITS digits, and
			// malloc() refuses the digits of 1 << 2**62.
			cases = append(cases,
				longCase{x + " >> " + y, func() Value { return PyNumber_Rshift(ts, a, s) }},
				longCase{x + " << " + y, func() Value { return PyNumber_Lshift(ts, a, s) }})
		}
	}
	longDiff(t, ts, longPyList("V", exprs), cases)
}

// TestLongUnaryDiff compares the unary operators, hash(), float(), bool(),
// int(), the methods and the attributes of ints.
func TestLongUnaryDiff(t *testing.T) {
	ts := newTestThreadState(t)
	h := longHelper{t, ts}
	exprs := append(append([]string{}, longExprs...),
		"2**61-1", "2**61", "-(2**61)", "-(2**61-1)", "2**61-2", "-(2**61)+1", "2**122", "15",
		"25", "-15", "-25", "125", "-125", "123456", "-123456", "5", "-5", "10**50+5*10**24",
		"2**1024", "2**1024-2**970", "2**1024-2**969", "2**1024-2**969-1", "-(2**1023)", "2**53-1")
	vals := longValues(t, exprs)
	unaries := []struct {
		py string
		fn func(v Value) Value
	}{
		{"-%s", func(v Value) Value { return PyNumber_Negative(ts, v) }},
		{"+%s", func(v Value) Value { return PyNumber_Positive(ts, v) }},
		{"abs(%s)", func(v Value) Value { return PyNumber_Absolute(ts, v) }},
		{"hash(%s)", func(v Value) Value {
			x := PyObject_Hash(ts, v)
			if x == -1 {
				return NULL
			}
			return MakeInt(int64(x))
		}},
		{"float(%s)", func(v Value) Value { return PyNumber_Float(ts, v) }},
		{"bool(%s)", func(v Value) Value { return PyBool_FromLong(PyObject_IsTrue(ts, v) != 0) }},
		{"int(%s)", func(v Value) Value { return PyNumber_Long(ts, v) }},
		{"type(int(%s))", func(v Value) Value { return typeValue(Py_TYPE(PyNumber_Long(ts, v))) }},
		{"M(%s, '__index__')()", func(v Value) Value { return h.meth(v, "__index__", nil) }},
		{"M(%s, 'bit_length')()", func(v Value) Value { return h.meth(v, "bit_length", nil) }},
		{"M(%s, 'bit_count')()", func(v Value) Value { return h.meth(v, "bit_count", nil) }},
		{"M(%s, 'as_integer_ratio')()", func(v Value) Value { return h.meth(v, "as_integer_ratio", nil) }},
		{"M(%s, 'is_integer')()", func(v Value) Value { return h.meth(v, "is_integer", nil) }},
		{"M(%s, '__sizeof__')()", func(v Value) Value { return h.meth(v, "__sizeof__", nil) }},
		{"M(%s, 'conjugate')()", func(v Value) Value { return h.meth(v, "conjugate", nil) }},
		{"M(%s, '__trunc__')()", func(v Value) Value { return h.meth(v, "__trunc__", nil) }},
		{"M(%s, '__floor__')()", func(v Value) Value { return h.meth(v, "__floor__", nil) }},
		{"M(%s, '__ceil__')()", func(v Value) Value { return h.meth(v, "__ceil__", nil) }},
		{"M(%s, '__getnewargs__')()", func(v Value) Value { return h.meth(v, "__getnewargs__", nil) }},
		{"%s.real", func(v Value) Value { return h.attr(v, "real") }},
		{"%s.imag", func(v Value) Value { return h.attr(v, "imag") }},
		{"%s.numerator", func(v Value) Value { return h.attr(v, "numerator") }},
		{"%s.denominator", func(v Value) Value { return h.attr(v, "denominator") }},
		{"M(%s, '__round__')()", func(v Value) Value { return h.meth(v, "__round__", nil) }},
		{"M(%s, '__round__')(None)", func(v Value) Value { return h.meth(v, "__round__", []Value{Py_None}) }},
		{"M(%s, '__round__')(3)", func(v Value) Value { return h.meth(v, "__round__", []Value{MakeInt(3)}) }},
		{"M(%s, '__round__')(0)", func(v Value) Value { return h.meth(v, "__round__", []Value{MakeInt(0)}) }},
		{"M(%s, '__round__')(-1)", func(v Value) Value { return h.meth(v, "__round__", []Value{MakeInt(-1)}) }},
		{"M(%s, '__round__')(-2)", func(v Value) Value { return h.meth(v, "__round__", []Value{MakeInt(-2)}) }},
		{"M(%s, '__round__')(-25)", func(v Value) Value { return h.meth(v, "__round__", []Value{MakeInt(-25)}) }},
		{"M(%s, '__round__')(-400)", func(v Value) Value { return h.meth(v, "__round__", []Value{MakeInt(-400)}) }},
		{"M(%s, '__round__')(True)", func(v Value) Value { return h.meth(v, "__round__", []Value{Py_True}) }},
		{"M(%s, '__round__')(1.5)", func(v Value) Value { return h.meth(v, "__round__", []Value{PyFloat_FromDouble(1.5)}) }},
		{"M(%s, '__round__')(1, 2)", func(v Value) Value { return h.meth(v, "__round__", []Value{MakeInt(1), MakeInt(2)}) }},
		{"M(%s, '__round__')(ndigits=1)", func(v Value) Value { return h.meth(v, "__round__", []Value{MakeInt(1)}, "ndigits") }},
		{"M(%s, 'bit_length')(1)", func(v Value) Value { return h.meth(v, "bit_length", []Value{MakeInt(1)}) }},
	}
	var cases []longCase
	for i, v := range vals {
		x := fmt.Sprintf("V[%d]", i)
		for _, u := range unaries {
			cases = append(cases, longCase{fmt.Sprintf(u.py, x), func() Value { return u.fn(v) }})
		}
	}
	cases = append(cases, []longCase{
		{"int.__round__(True, ndigits=1)", func() Value {
			return h.call(h.attr(h.intType(), "__round__"), []Value{Py_True, MakeInt(1)}, "ndigits")
		}},
		{"int.bit_length(True, 1)", func() Value {
			return h.call(h.attr(h.intType(), "bit_length"), []Value{Py_True, MakeInt(1)})
		}},
		{"int.bit_length(1.5)", func() Value {
			return h.call(h.attr(h.intType(), "bit_length"), []Value{PyFloat_FromDouble(1.5)})
		}},
		{"int.real.__get__(5)", func() Value { return h.meth(h.attr(h.intType(), "real"), "__get__", []Value{MakeInt(5)}) }},
		{"int.__doc__", func() Value { return h.attr(h.intType(), "__doc__") }},
		{"int.to_bytes.__doc__", func() Value { return h.attr(h.attr(h.intType(), "to_bytes"), "__doc__") }},
		{"int.from_bytes.__doc__", func() Value { return h.attr(h.attr(h.intType(), "from_bytes"), "__doc__") }},
		{"int.__round__.__text_signature__", func() Value {
			return h.attr(h.attr(h.intType(), "__round__"), "__text_signature__")
		}},
		{"int.bit_count.__doc__", func() Value { return h.attr(h.attr(h.intType(), "bit_count"), "__doc__") }},
		{"int.conjugate.__doc__", func() Value { return h.attr(h.attr(h.intType(), "conjugate"), "__doc__") }},
		{"int.real.__doc__", func() Value { return h.attr(h.attr(h.intType(), "real"), "__doc__") }},
		{"int.__basicsize__", func() Value { return h.attr(h.intType(), "__basicsize__") }},
		{"int.__itemsize__", func() Value { return h.attr(h.intType(), "__itemsize__") }},
		{"int.__flags__ & (1 << 24 | 1 << 22 | 1 << 10)", func() Value {
			return PyNumber_And(ts, h.attr(h.intType(), "__flags__"), MakeInt(1<<24|1<<22|1<<10))
		}},
		{"bool.__basicsize__", func() Value { return h.attr(typeValue(&PyBool_Type), "__basicsize__") }},
		{"True.__sizeof__()", func() Value { return h.meth(Py_True, "__sizeof__", nil) }},
	}...)
	longDiff(t, ts, longPyList("V", exprs), cases)
}

// TestLongToFromBytesDiff compares int.to_bytes() and int.from_bytes().
func TestLongToFromBytesDiff(t *testing.T) {
	ts := newTestThreadState(t)
	h := longHelper{t, ts}
	exprs := append(append([]string{}, longExprs...),
		"127", "128", "-128", "-129", "32767", "32768", "-32768", "-32769", "2**63+5", "-(2**64)+1",
		"-(2**8)", "-(2**16)", "-(2**72)")
	vals := longValues(t, exprs)
	little, big := PyUnicode_FromString("little"), PyUnicode_FromString("big")
	var cases []longCase
	for i, v := range vals {
		x := fmt.Sprintf("V[%d]", i)
		for _, n := range []int{0, 1, 2, 3, 8, 9, 16, 130} {
			nv := MakeInt(int64(n))
			cases = append(cases,
				longCase{fmt.Sprintf("%s.to_bytes(%d)", x, n), func() Value { return h.meth(v, "to_bytes", []Value{nv}) }},
				longCase{fmt.Sprintf("%s.to_bytes(%d, 'little')", x, n), func() Value {
					return h.meth(v, "to_bytes", []Value{nv, little})
				}},
				longCase{fmt.Sprintf("%s.to_bytes(%d, 'big', signed=True)", x, n), func() Value {
					return h.meth(v, "to_bytes", []Value{nv, big, Py_True}, "signed")
				}},
				longCase{fmt.Sprintf("%s.to_bytes(%d, byteorder='little', signed=True)", x, n), func() Value {
					return h.meth(v, "to_bytes", []Value{nv, little, Py_True}, "byteorder", "signed")
				}},
			)
		}
		cases = append(cases,
			longCase{x + ".to_bytes()", func() Value { return h.meth(v, "to_bytes", nil) }},
			longCase{x + ".to_bytes(signed=True)", func() Value { return h.meth(v, "to_bytes", []Value{Py_True}, "signed") }},
			longCase{x + ".to_bytes(length=4, byteorder='little')", func() Value {
				return h.meth(v, "to_bytes", []Value{MakeInt(4), little}, "length", "byteorder")
			}},
		)
	}
	five := MakeInt(5)
	cases = append(cases, []longCase{
		{"(5).to_bytes(-1)", func() Value { return h.meth(five, "to_bytes", []Value{MakeInt(-1)}) }},
		{"(5).to_bytes(2, 'middle')", func() Value {
			return h.meth(five, "to_bytes", []Value{MakeInt(2), PyUnicode_FromString("middle")})
		}},
		{"(5).to_bytes(2, 1)", func() Value { return h.meth(five, "to_bytes", []Value{MakeInt(2), MakeInt(1)}) }},
		{"(5).to_bytes(2.0)", func() Value { return h.meth(five, "to_bytes", []Value{PyFloat_FromDouble(2)}) }},
		{"(5).to_bytes(2**64)", func() Value { return h.meth(five, "to_bytes", []Value{longPow2(64)}) }},
		{"(5).to_bytes(2, 'big', True)", func() Value {
			return h.meth(five, "to_bytes", []Value{MakeInt(2), big, Py_True})
		}},
		{"(5).to_bytes(2, signed=[])", func() Value {
			return h.meth(five, "to_bytes", []Value{MakeInt(2), h.list()}, "signed")
		}},
		{"(5).to_bytes(2, sign=True)", func() Value {
			return h.meth(five, "to_bytes", []Value{MakeInt(2), Py_True}, "sign")
		}},
		{"(-1).to_bytes(0, signed=True)", func() Value {
			return h.meth(MakeInt(-1), "to_bytes", []Value{MakeInt(0), Py_True}, "signed")
		}},
		{"True.to_bytes(2, 'little')", func() Value { return h.meth(Py_True, "to_bytes", []Value{MakeInt(2), little}) }},
	}...)

	byteStrs := []string{"", "\x00", "\x01", "\x7f", "\x80", "\xff", "\x00\x01", "\x01\x00", "\xff\xff",
		"\x80\x00", "\x00\x80", "\xff\x7f", "\x7f\xff", "\x01\x02\x03\x04\x05\x06\x07\x08",
		"\x80\x00\x00\x00\x00\x00\x00\x00", "\x7f\xff\xff\xff\xff\xff\xff\xff",
		"\xff\xff\xff\xff\xff\xff\xff\xff", "\x00\x00\x00\x00\x00\x00\x00\x00\x01",
		"\xff\x00\x00\x00\x00\x00\x00\x00\x00", "\x80\x00\x00\x00\x00\x00\x00\x00\x00",
		strings.Repeat("\xff", 20), strings.Repeat("\x00", 19) + "\x80",
		"\x80" + strings.Repeat("\x00", 15), strings.Repeat("\x12\x34\x56", 30),
	}
	intType := h.intType()
	for _, s := range byteStrs {
		bs := PyBytes_FromString(s)
		lit := pyBytes(s)
		cases = append(cases,
			longCase{"int.from_bytes(" + lit + ")", func() Value { return h.meth(intType, "from_bytes", []Value{bs}) }},
			longCase{"int.from_bytes(" + lit + ", 'little')", func() Value {
				return h.meth(intType, "from_bytes", []Value{bs, little})
			}},
			longCase{"int.from_bytes(" + lit + ", signed=True)", func() Value {
				return h.meth(intType, "from_bytes", []Value{bs, Py_True}, "signed")
			}},
			longCase{"int.from_bytes(" + lit + ", 'little', signed=True)", func() Value {
				return h.meth(intType, "from_bytes", []Value{bs, little, Py_True}, "signed")
			}},
			longCase{"int.from_bytes(bytes=" + lit + ", byteorder='big')", func() Value {
				return h.meth(intType, "from_bytes", []Value{bs, big}, "bytes", "byteorder")
			}},
			longCase{"bool.from_bytes(" + lit + ")", func() Value {
				return h.meth(typeValue(&PyBool_Type), "from_bytes", []Value{bs})
			}},
		)
	}
	cases = append(cases, []longCase{
		{"int.from_bytes([1, 2, 255])", func() Value {
			return h.meth(intType, "from_bytes", []Value{h.list(MakeInt(1), MakeInt(2), MakeInt(255))})
		}},
		{"int.from_bytes((1, 2), 'little')", func() Value {
			return h.meth(intType, "from_bytes", []Value{PyTuple_Pack(MakeInt(1), MakeInt(2)), little})
		}},
		{"int.from_bytes([256])", func() Value {
			return h.meth(intType, "from_bytes", []Value{h.list(MakeInt(256))})
		}},
		{"int.from_bytes('ab')", func() Value { return h.meth(intType, "from_bytes", []Value{PyUnicode_FromString("ab")}) }},
		{"int.from_bytes(5)", func() Value { return h.meth(intType, "from_bytes", []Value{MakeInt(5)}) }},
		{"int.from_bytes(b'\\x01', 'middle')", func() Value {
			return h.meth(intType, "from_bytes", []Value{PyBytes_FromString("\x01"), PyUnicode_FromString("middle")})
		}},
		{"int.from_bytes(b'\\x01', b'big')", func() Value {
			return h.meth(intType, "from_bytes", []Value{PyBytes_FromString("\x01"), PyBytes_FromString("big")})
		}},
		{"int.from_bytes()", func() Value { return h.meth(intType, "from_bytes", nil) }},
		{"int.from_bytes(byteorder='big')", func() Value { return h.meth(intType, "from_bytes", []Value{big}, "byteorder") }},
		{"int.from_bytes(b'\\x01', 'big', True)", func() Value {
			return h.meth(intType, "from_bytes", []Value{PyBytes_FromString("\x01"), big, Py_True})
		}},
		{"(7).from_bytes(b'\\x02')", func() Value { return h.meth(MakeInt(7), "from_bytes", []Value{PyBytes_FromString("\x02")}) }},
		{"type(int.from_bytes(b'\\x01' * 9))", func() Value {
			return typeValue(Py_TYPE(h.meth(intType, "from_bytes", []Value{PyBytes_FromString(strings.Repeat("\x01", 9))})))
		}},
	}...)
	longDiffRun(t, ts, longPyList("V", exprs), cases, runCPython)
}

// TestLongBytesOfEveryLength compares int.to_bytes() and int.from_bytes() for
// the lengths around whole words, with carries that run through words of zeros,
// and for random values and lengths.
func TestLongBytesOfEveryLength(t *testing.T) {
	checkSameAsCPython(t, `
import random

def show(f, *args, **kwargs):
    try:
        return f(*args, **kwargs)
    except (OverflowError, ValueError) as e:
        return type(e).__name__, str(e)

def check(v, n, order, signed):
    b = show(v.to_bytes, n, order, signed=signed)
    if type(b) is bytes:
        assert int.from_bytes(b, order, signed=signed) == v, (v, n, order, signed)
        b = b.hex()
    print(order, signed, n, hex(v), b)

values = [0, 1, -1, 0x0123456789abcdef0123456789abcdef0123456789abcdef, 0xff << 64, 0x80 << 120]
for bits in (56, 63, 64, 65, 71, 72, 120, 127, 128, 129, 191, 192, 193):
    values += [(1 << bits) - 1, 1 << bits, (1 << bits) + 1]
values += [-v for v in values]
for order in ("little", "big"):
    for signed in (False, True):
        for n in (*range(0, 35), 63, 64, 65):
            for v in values:
                check(v, n, order, signed)

patterns = [b"\x00", b"\xff", b"\x80", b"\x7f", bytes(range(1, 32)), bytes(8) + b"\xff", b"\xff" * 8 + b"\x00", bytes(15) + b"\x80"]
for p in patterns:
    for n in range(0, 42):
        b = (p * (n // len(p) + 1))[:n]
        print(n, p.hex(), [hex(int.from_bytes(b, order, signed=signed)) for order in ("little", "big") for signed in (False, True)])

r = random.Random(1)
for _ in range(1500):
    bits = r.randrange(0, 700)
    v = r.getrandbits(bits) << r.choice((0, 0, 8, 64, 130))
    if r.random() < 0.5:
        v = -v
    # Lengths from too small by two bytes to too large by twenty.
    n = max(0, v.bit_length() // 8 + r.randrange(-2, 20))
    check(v, n, r.choice(("little", "big")), r.random() < 0.7)
    b = r.randbytes(r.randrange(0, 90))
    print(b.hex(), [hex(int.from_bytes(b, order, signed=signed)) for order in ("little", "big") for signed in (False, True)])
`)
}

// TestLongSubclassDiff compares the ints of a subclass of int and of bool.
func TestLongSubclassDiff(t *testing.T) {
	ts := newTestThreadState(t)
	h := longHelper{t, ts}
	myInt := h.myInt()
	mk := func(args ...Value) func() Value { return func() Value { return h.call(myInt, args) } }
	typeName := func(v Value) Value {
		if v.IsNULL() {
			return NULL
		}
		return PyUnicode_FromString(Py_TYPE(v).TpName)
	}
	big100 := longPow2(100)
	cases := []longCase{
		{"MyInt()", mk()},
		{"MyInt(5)", mk(MakeInt(5))},
		{"type(MyInt(5)).__name__", func() Value { return typeName(mk(MakeInt(5))()) }},
		{"MyInt('ff', 16)", mk(PyUnicode_FromString("ff"), MakeInt(16))},
		{"MyInt(b' -12 ')", mk(PyBytes_FromString(" -12 "))},
		{"MyInt(2**100)", mk(big100)},
		{"MyInt(-2**100) // 3", func() Value { return PyNumber_FloorDivide(ts, mk(PyNumber_Negative(ts, big100))(), MakeInt(3)) }},
		{"MyInt(12.7)", mk(PyFloat_FromDouble(12.7))},
		{"MyInt(True)", mk(Py_True)},
		{"MyInt('12', base=8)", func() Value {
			return h.call(myInt, []Value{PyUnicode_FromString("12"), MakeInt(8)}, "base")
		}},
		{"MyInt('x')", mk(PyUnicode_FromString("x"))},
		{"MyInt(base=2)", func() Value { return h.call(myInt, []Value{MakeInt(2)}, "base") }},
		{"type(MyInt(5) + 1).__name__", func() Value { return typeName(PyNumber_Add(ts, mk(MakeInt(5))(), MakeInt(1))) }},
		{"type(+MyInt(5)).__name__", func() Value { return typeName(PyNumber_Positive(ts, mk(MakeInt(5))())) }},
		{"type(-MyInt(5)).__name__", func() Value { return typeName(PyNumber_Negative(ts, mk(MakeInt(5))())) }},
		{"type(abs(MyInt(5))).__name__", func() Value { return typeName(PyNumber_Absolute(ts, mk(MakeInt(5))())) }},
		{"type(MyInt(5).__index__()).__name__", func() Value { return typeName(h.meth(mk(MakeInt(5))(), "__index__", nil)) }},
		{"type(MyInt(5).real).__name__", func() Value { return typeName(h.attr(mk(MakeInt(5))(), "real")) }},
		{"type(MyInt(5).__round__()).__name__", func() Value { return typeName(h.meth(mk(MakeInt(5))(), "__round__", nil)) }},
		{"type(MyInt(5).__getnewargs__()[0]).__name__", func() Value {
			args := h.meth(mk(MakeInt(5))(), "__getnewargs__", nil)
			if args.IsNULL() {
				return NULL
			}
			return typeName(asTuple(args).ObItem[0])
		}},
		{"MyInt(2**100) == 2**100", func() Value { return PyObject_RichCompare(ts, mk(big100)(), big100, Py_EQ) }},
		{"hash(MyInt(-1))", func() Value { return MakeInt(int64(PyObject_Hash(ts, mk(MakeInt(-1))()))) }},
		{"MyInt(7).__sizeof__()", func() Value { return h.meth(mk(MakeInt(7))(), "__sizeof__", nil) }},
		{"MyInt(2**100).__sizeof__()", func() Value { return h.meth(mk(big100)(), "__sizeof__", nil) }},
		{"MyInt.from_bytes(b'\\x01\\x00')", func() Value {
			return h.meth(myInt, "from_bytes", []Value{PyBytes_FromString("\x01\x00")})
		}},
		{"type(MyInt.from_bytes(b'\\x01')).__name__", func() Value {
			return typeName(h.meth(myInt, "from_bytes", []Value{PyBytes_FromString("\x01")}))
		}},
		{"(MyInt(6) * MyInt(7), MyInt(6) << 100, MyInt(-6) >> 1, ~MyInt(6), MyInt(6) / MyInt(4))", func() Value {
			a, b := mk(MakeInt(6))(), mk(MakeInt(7))()
			return PyTuple_Pack(PyNumber_Multiply(ts, a, b), PyNumber_Lshift(ts, a, MakeInt(100)),
				PyNumber_Rshift(ts, mk(MakeInt(-6))(), MakeInt(1)), PyNumber_Invert(ts, a),
				PyNumber_TrueDivide(ts, a, mk(MakeInt(4))()))
		}},
		{"(True + True, True * 3, -True, ~False if False else 0, True // 1, True & 1, True | False, True ^ True)", func() Value {
			return PyTuple_Pack(PyNumber_Add(ts, Py_True, Py_True), PyNumber_Multiply(ts, Py_True, MakeInt(3)),
				PyNumber_Negative(ts, Py_True), MakeInt(0), PyNumber_FloorDivide(ts, Py_True, MakeInt(1)),
				PyNumber_And(ts, Py_True, MakeInt(1)), PyNumber_Or(ts, Py_True, Py_False), PyNumber_Xor(ts, Py_True, Py_True))
		}},
		{"(True.real, False.imag, True.numerator, True.denominator, True.bit_length(), True.as_integer_ratio())", func() Value {
			return PyTuple_Pack(h.attr(Py_True, "real"), h.attr(Py_False, "imag"), h.attr(Py_True, "numerator"),
				h.attr(Py_True, "denominator"), h.meth(Py_True, "bit_length", nil), h.meth(Py_True, "as_integer_ratio", nil))
		}},
		{"(hash(True), hash(False), float(True), int(True), str(False), True.__round__(-1))", func() Value {
			return PyTuple_Pack(MakeInt(int64(PyObject_Hash(ts, Py_True))), MakeInt(int64(PyObject_Hash(ts, Py_False))),
				PyNumber_Float(ts, Py_True), PyNumber_Long(ts, Py_True), PyObject_Str(ts, Py_False),
				h.meth(Py_True, "__round__", []Value{MakeInt(-1)}))
		}},
	}
	longDiff(t, ts, "", cases)
}

// TestLongCAPIDiff compares the C API conversions through CPython's
// _testcapi and _testlimitedcapi.
func TestLongCAPIDiff(t *testing.T) {
	ts := newTestThreadState(t)
	if strings.TrimSpace(runCPython(t, "try:\n import _testcapi, _testlimitedcapi\n print(1)\nexcept ImportError:\n print(0)")) != "1" {
		t.Skip("CPython has no _testcapi")
	}
	exprs := append(append([]string{}, longExprs...),
		"2**31-1", "2**31", "-2**31", "-2**31-1", "2**32-1", "2**32", "-(2**32)", "2**63+5",
		"2**64+5", "-(2**64)-5", "2**127", "-(2**127)", "2**128-1", "-(2**72)+3", "0x7f", "0x80",
		"-0x80", "-0x81", "0xff", "0x100", "0x7fff", "0x8000", "-0x8000", "-0x8001", "0xffff",
		"0x10000", "0x7fffffff", "-0x80000000", "0xffffffff", "-0x80000001")
	vals := longValues(t, exprs)
	others := []struct {
		py string
		v  Value
	}{
		{"1.5", PyFloat_FromDouble(1.5)}, {"'7'", PyUnicode_FromString("7")}, {"()", PyTuple_Pack()},
	}
	type capi struct {
		py string
		fn func(v Value) Value
		// ints only: the orochi function takes ints, not objects with
		// __index__.
		intsOnly bool
	}
	u64 := func(x uint64, fail bool) Value {
		if fail && PyErr_Occurred(ts) != nil {
			return NULL
		}
		return PyLong_FromUnsignedLongLong(x)
	}
	i64 := func(x int64) Value {
		if x == -1 && PyErr_Occurred(ts) != nil {
			return NULL
		}
		return MakeInt(x)
	}
	funcs := []capi{
		{"_testlimitedcapi.PyLong_AsInt(%s)", func(v Value) Value { return i64(int64(PyLong_AsInt(ts, v))) }, false},
		{"_testlimitedcapi.pylong_aslong(%s)", func(v Value) Value { return i64(PyLong_AsLong(ts, v)) }, false},
		{"_testlimitedcapi.pylong_aslongandoverflow(%s)", func(v Value) Value {
			x, overflow := PyLong_AsLongAndOverflow(v)
			return PyTuple_Pack(MakeInt(x), MakeInt(int64(overflow)))
		}, true},
		{"_testlimitedcapi.pylong_aslonglong(%s)", func(v Value) Value { return i64(PyLong_AsLongLong(ts, v)) }, false},
		{"_testlimitedcapi.pylong_aslonglongandoverflow(%s)", func(v Value) Value {
			x, overflow := PyLong_AsLongLongAndOverflow(ts, v)
			if x == -1 && PyErr_Occurred(ts) != nil {
				return NULL
			}
			return PyTuple_Pack(MakeInt(x), MakeInt(int64(overflow)))
		}, false},
		{"_testlimitedcapi.pylong_as_ssize_t(%s)", func(v Value) Value { return i64(int64(PyLong_AsSsize_t(ts, v))) }, false},
		{"_testlimitedcapi.pylong_asunsignedlong(%s)", func(v Value) Value {
			x := PyLong_AsUnsignedLong(ts, v)
			return u64(x, x == math.MaxUint64)
		}, false},
		{"_testlimitedcapi.pylong_asunsignedlonglong(%s)", func(v Value) Value {
			x := PyLong_AsUnsignedLongLong(ts, v)
			return u64(x, x == math.MaxUint64)
		}, false},
		{"_testlimitedcapi.pylong_as_size_t(%s)", func(v Value) Value {
			x := PyLong_AsSize_t(ts, v)
			return u64(uint64(x), x == math.MaxUint)
		}, false},
		{"_testlimitedcapi.pylong_asunsignedlongmask(%s)", func(v Value) Value {
			x := PyLong_AsUnsignedLongMask(ts, v)
			return u64(x, x == math.MaxUint64)
		}, false},
		{"_testlimitedcapi.pylong_asunsignedlonglongmask(%s)", func(v Value) Value {
			x := PyLong_AsUnsignedLongLongMask(ts, v)
			return u64(x, x == math.MaxUint64)
		}, false},
		{"_testlimitedcapi.pylong_asdouble(%s)", func(v Value) Value {
			x := PyLong_AsDouble(ts, v)
			if x == -1 && PyErr_Occurred(ts) != nil {
				return NULL
			}
			return PyFloat_FromDouble(x)
		}, false},
		{"_testlimitedcapi.pylong_asint32(%s)", func(v Value) Value {
			var x int32
			if PyLong_AsInt32(ts, v, &x) < 0 {
				return NULL
			}
			return PyLong_FromInt32(x)
		}, false},
		{"_testlimitedcapi.pylong_asuint32(%s)", func(v Value) Value {
			var x uint32
			if PyLong_AsUInt32(ts, v, &x) < 0 {
				return NULL
			}
			return PyLong_FromUInt32(x)
		}, false},
		{"_testlimitedcapi.pylong_asint64(%s)", func(v Value) Value {
			var x int64
			if PyLong_AsInt64(ts, v, &x) < 0 {
				return NULL
			}
			return PyLong_FromInt64(x)
		}, false},
		{"_testlimitedcapi.pylong_asuint64(%s)", func(v Value) Value {
			var x uint64
			if PyLong_AsUInt64(ts, v, &x) < 0 {
				return NULL
			}
			return PyLong_FromUInt64(x)
		}, false},
		{"_testcapi.pylong_getsign(%s)", func(v Value) Value {
			var sign int
			if PyLong_GetSign(ts, v, &sign) < 0 {
				return NULL
			}
			return MakeInt(int64(sign))
		}, false},
		{"_testcapi.pylong_ispositive(%s)", func(v Value) Value { return i64(int64(PyLong_IsPositive(ts, v))) }, false},
		{"_testcapi.pylong_isnegative(%s)", func(v Value) Value { return i64(int64(PyLong_IsNegative(ts, v))) }, false},
		{"_testcapi.pylong_iszero(%s)", func(v Value) Value { return i64(int64(PyLong_IsZero(ts, v))) }, false},
	}
	var cases []longCase
	for _, f := range funcs {
		for i, v := range vals {
			cases = append(cases, longCase{fmt.Sprintf(f.py, fmt.Sprintf("V[%d]", i)), func() Value { return f.fn(v) }})
		}
		if !f.intsOnly {
			for _, o := range others {
				cases = append(cases, longCase{fmt.Sprintf(f.py, o.py), func() Value { return f.fn(o.v) }})
			}
		}
	}

	// PyLong_AsNativeBytes and PyLong_FromNativeBytes.
	flagsList := []int{-1, 0, 1, 3, 4, 5, 8, 9, 16, 17, 4 | 16, 8 | 16, 1 | 4 | 8 | 16}
	for i, v := range vals {
		for _, n := range []int{0, 1, 2, 3, 4, 7, 8, 9, 16, 17} {
			for _, flags := range flagsList {
				cases = append(cases, longCase{fmt.Sprintf("nb(V[%d], %d, %d)", i, n, flags), func() Value {
					buf := make([]byte, n)
					res := PyLong_AsNativeBytes(ts, v, buf, flags)
					if res < 0 {
						return NULL
					}
					return PyTuple_Pack(MakeInt(int64(res)), PyBytes_FromString(string(buf)))
				}})
			}
		}
	}
	for _, o := range others {
		for _, flags := range []int{-1, 0, 16} {
			cases = append(cases, longCase{fmt.Sprintf("nb(%s, 8, %d)", o.py, flags), func() Value {
				buf := make([]byte, 8)
				res := PyLong_AsNativeBytes(ts, o.v, buf, flags)
				if res < 0 {
					return NULL
				}
				return PyTuple_Pack(MakeInt(int64(res)), PyBytes_FromString(string(buf)))
			}})
		}
	}
	for _, s := range []string{"", "\x01", "\x80", "\xff", "\x01\x02", "\xff\x7f", "\x00\x80",
		"\x01\x02\x03\x04\x05\x06\x07\x08", "\xff\xff\xff\xff\xff\xff\xff\xff", strings.Repeat("\x80", 12)} {
		for _, flags := range []int{-1, 0, 1, 3, 4, 5} {
			for _, signed := range []int{0, 1} {
				cases = append(cases, longCase{
					fmt.Sprintf("_testcapi.pylong_fromnativebytes(%s, %d, %d, %d)", pyBytes(s), len(s), flags, signed),
					func() Value {
						if signed != 0 {
							return PyLong_FromNativeBytes(ts, []byte(s), flags)
						}
						return PyLong_FromUnsignedNativeBytes(ts, []byte(s), flags)
					}})
			}
		}
	}

	// PyLong_FromString's end pointer and errors, and
	// PyLong_FromUnicodeObject's bases.
	for _, s := range []string{"  12  ", "12abc", "0x_1f", "0b", "1_000 ", "-0", "\xff", "1\xc3",
		"12\x0034", "1\xe9", strings.Repeat("1", 300) + "x", strings.Repeat("1", 199) + "\xc3\xa9",
		strings.Repeat("\xc3\xa9", 150), "\xed\xa0\x80", "\xf0\x9f", "\xf4\x90\x80\x80", "\xe0\x80", "\xc3("} {
		for _, base := range []int{0, 10, 16, 1, 37} {
			cases = append(cases, longCase{
				fmt.Sprintf("_testlimitedcapi.pylong_fromstring(%s, %d)", pyBytes(s), base),
				func() Value {
					v, end := PyLong_FromString(ts, s, base)
					if v.IsNULL() {
						return NULL
					}
					return PyTuple_Pack(v, MakeInt(int64(end)))
				}})
		}
	}
	for _, s := range []string{"12", " 0x1f ", "١", "z", "1\x002"} {
		for _, base := range []int{0, 1, 2, 36, 37, -5} {
			cases = append(cases, longCase{
				fmt.Sprintf("_testcapi.pylong_fromunicodeobject(%s, %d)", pyStr(s), base),
				func() Value { return PyLong_FromUnicodeObject(ts, PyUnicode_FromString(s), base) }})
		}
	}
	longDiff(t, ts, longPyList("V", exprs), cases)
}

// TestLongConverters checks the Argument Clinic converters of unsigned C
// types, and the C API functions with no CPython test function.
func TestLongConverters(t *testing.T) {
	ts := newTestThreadState(t)
	check := func(name string, ok int, want string) {
		t.Helper()
		got := "ok"
		if ok == 0 {
			got = longOutcome(t, ts, NULL)
		}
		if got != want {
			t.Errorf("%s: got %s, want %s", name, got, want)
		}
	}
	var u16 uint16
	var u32 uint32
	var u64 uint64
	var u8 uint8
	var uz uint
	check("unsigned short 65535", _PyLong_UnsignedShort_Converter(ts, MakeInt(65535), &u16), "ok")
	if u16 != 65535 {
		t.Errorf("unsigned short: %d", u16)
	}
	check("unsigned short 65536", _PyLong_UnsignedShort_Converter(ts, MakeInt(65536), &u16),
		"OverflowError: Python int too large for C unsigned short")
	check("unsigned short -1", _PyLong_UnsignedShort_Converter(ts, MakeInt(-1), &u16),
		"ValueError: Cannot convert negative int")
	check("unsigned int 2**32-1", _PyLong_UnsignedInt_Converter(ts, MakeInt(1<<32-1), &u32), "ok")
	if u32 != 1<<32-1 {
		t.Errorf("unsigned int: %d", u32)
	}
	check("unsigned int 2**32", _PyLong_UnsignedInt_Converter(ts, MakeInt(1<<32), &u32),
		"OverflowError: Python int too large for C unsigned int")
	check("unsigned long 2**64-1", _PyLong_UnsignedLong_Converter(ts, PyLong_FromUnsignedLong(math.MaxUint64), &u64), "ok")
	if u64 != math.MaxUint64 {
		t.Errorf("unsigned long: %d", u64)
	}
	check("unsigned long long 2**64", _PyLong_UnsignedLongLong_Converter(ts, longPow2(64), &u64),
		"OverflowError: Python int too large for C unsigned long long")
	check("size_t 'x'", _PyLong_Size_t_Converter(ts, PyUnicode_FromString("x"), &uz),
		"TypeError: 'str' object cannot be interpreted as an integer")
	check("size_t 7", _PyLong_Size_t_Converter(ts, MakeInt(7), &uz), "ok")
	if uz != 7 {
		t.Errorf("size_t: %d", uz)
	}
	check("uint8 255", _PyLong_UInt8_Converter(ts, MakeInt(255), &u8), "ok")
	check("uint8 256", _PyLong_UInt8_Converter(ts, MakeInt(256), &u8), "OverflowError: Python int too large for C uint8_t")
	check("uint16 65536", _PyLong_UInt16_Converter(ts, MakeInt(65536), &u16), "OverflowError: Python int too large for C uint16_t")
	check("uint32 True", _PyLong_UInt32_Converter(ts, Py_True, &u32), "ok")
	if u32 != 1 {
		t.Errorf("uint32: %d", u32)
	}
	check("uint64 2**64-1", _PyLong_UInt64_Converter(ts, PyLong_FromUnsignedLong(math.MaxUint64), &u64), "ok")

	// The constructors of C integers.
	for _, c := range []struct {
		v    Value
		want string
	}{
		{PyLong_FromUnsignedLong(math.MaxUint64), "18446744073709551615"},
		{PyLong_FromUnsignedLongLong(1 << 63), "9223372036854775808"},
		{PyLong_FromSize_t(math.MaxUint), "18446744073709551615"},
		{PyLong_FromSsize_t(math.MinInt), "-9223372036854775808"},
		{PyLong_FromLongLong(math.MinInt64), "-9223372036854775808"},
		{PyLong_FromInt32(math.MinInt32), "-2147483648"},
		{PyLong_FromUInt32(math.MaxUint32), "4294967295"},
		{PyLong_FromUInt64(math.MaxUint64), "18446744073709551615"},
		{_PyLong_FromByteArray(ts, []byte{0xff, 0xff}, true, true), "-1"},
		{_PyLong_FromByteArray(ts, []byte{0x00, 0x80}, true, true), "-32768"},
		{_PyLong_FromByteArray(ts, []byte{0x80, 0, 0, 0, 0, 0, 0, 0, 0}, false, true), "-2361183241434822606848"},
		{_PyLong_GCD(ts, longDec("-12345678901234567890123"), longDec("987654321987654321")), "3"},
		{_PyLong_GCD(ts, MakeInt(math.MinInt64), MakeInt(0)), "9223372036854775808"},
		{_PyLong_GCD(ts, MakeInt(0), MakeInt(0)), "0"},
		{_PyLong_GCD(ts, MakeInt(-12), MakeInt(18)), "6"},
		{_PyLong_DivmodNear(ts, MakeInt(25), MakeInt(10)), "(2, 5)"},
		{_PyLong_DivmodNear(ts, MakeInt(35), MakeInt(10)), "(4, -5)"},
		{_PyLong_DivmodNear(ts, MakeInt(-25), MakeInt(10)), "(-2, -5)"},
		{_PyLong_DivmodNear(ts, MakeInt(25), MakeInt(-10)), "(-2, 5)"},
		{_PyLong_DivmodNear(ts, MakeInt(26), MakeInt(-10)), "(-3, -4)"},
		{_PyLong_Rshift(ts, MakeInt(-5), 1), "-3"},
		{_PyLong_Lshift(ts, MakeInt(-5), 64), "-92233720368547758080"},
		{_PyLong_Copy(Py_True), "1"},
	} {
		if got := longOutcome(t, ts, c.v); got != c.want {
			t.Errorf("got %s, want %s", got, c.want)
		}
	}
	if got := longOutcome(t, ts, _PyLong_DivmodNear(ts, PyFloat_FromDouble(1), MakeInt(2))); got != "TypeError: non-integer arguments in division" {
		t.Errorf("_PyLong_DivmodNear of a float: %s", got)
	}
	if !PyLong_CheckExact(_PyLong_Copy(Py_True)) {
		t.Error("_PyLong_Copy(True) is not an exact int")
	}
	for _, c := range []struct {
		v                       Value
		sign                    int
		zero, negative, positve bool
	}{
		{MakeInt(0), 0, true, false, false},
		{MakeInt(-3), -1, false, true, false},
		{longPow2(70), 1, false, false, true},
		{PyNumber_Negative(ts, longPow2(70)), -1, false, true, false},
		{Py_True, 1, false, false, true},
		{Py_False, 0, true, false, false},
	} {
		if _PyLong_Sign(c.v) != c.sign || _PyLong_IsZero(c.v) != c.zero ||
			_PyLong_IsNegative(c.v) != c.negative || _PyLong_IsPositive(c.v) != c.positve {
			t.Errorf("sign of %s", longOutcome(t, ts, c.v))
		}
	}
}

// TestPyLongAsInt checks PyLong_AsInt, which other files call with this
// signature.
func TestPyLongAsInt(t *testing.T) {
	ts := newTestThreadState(t)
	var asInt func(ts *ThreadState, obj Value) int = PyLong_AsInt
	for _, c := range []struct {
		v    Value
		want int
		err  string
	}{
		{MakeInt(math.MaxInt32), math.MaxInt32, ""},
		{MakeInt(math.MinInt32), math.MinInt32, ""},
		{MakeInt(math.MaxInt32 + 1), -1, "OverflowError: Python int too large to convert to C int"},
		{MakeInt(math.MinInt32 - 1), -1, "OverflowError: Python int too large to convert to C int"},
		{longPow2(100), -1, "OverflowError: Python int too large to convert to C int"},
		{Py_True, 1, ""},
		{PyFloat_FromDouble(1), -1, "TypeError: 'float' object cannot be interpreted as an integer"},
	} {
		got := asInt(ts, c.v)
		err := ""
		if PyErr_Occurred(ts) != nil {
			err = longOutcome(t, ts, NULL)
		}
		if got != c.want || err != c.err {
			t.Errorf("PyLong_AsInt: got %d, %q; want %d, %q", got, err, c.want, c.err)
		}
	}
}

// TestLongMemoryGuard checks that the operations that would make an int of
// more than maxLongBits bits raise MemoryError, where CPython's allocation
// fails, instead of ending the process.
func TestLongMemoryGuard(t *testing.T) {
	ts := newTestThreadState(t)
	h := longHelper{t, ts}
	huge := longPow2(40)
	for _, c := range []struct {
		name string
		fn   func() Value
	}{
		{"2 ** 2**40", func() Value { return PyNumber_Power(ts, MakeInt(2), huge, Py_None) }},
		{"3 ** 2**64", func() Value { return PyNumber_Power(ts, MakeInt(3), longPow2(64), Py_None) }},
		{"1 << 2**40", func() Value { return PyNumber_Lshift(ts, MakeInt(1), huge) }},
		{"(5).to_bytes(2**40)", func() Value { return h.meth(MakeInt(5), "to_bytes", []Value{huge}) }},
		{"round(5, -2**40)", func() Value {
			return h.meth(MakeInt(5), "__round__", []Value{PyNumber_Negative(ts, huge)})
		}},
	} {
		if got := longOutcome(t, ts, c.fn()); got != "MemoryError: " {
			t.Errorf("%s: %s", c.name, got)
		}
	}
	if got := longOutcome(t, ts, PyNumber_Lshift(ts, MakeInt(1), longDec("9223372036854775807"))); got != "OverflowError: too many digits in integer" {
		t.Errorf("1 << 2**63-1: %s", got)
	}
}
