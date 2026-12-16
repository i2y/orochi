package vm

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"testing"
)

// The differential tests of floatobject.go, complexobject.go and
// pystrtod.go evaluate Python expressions in CPython 3.14 (runCPython) and
// do the same through the C API in orochi, and compare what r() prints:
// the repr of the result, or the type and message of the exception. A
// float's repr is the shortest string that reads back as it, so comparing
// reprs compares results bit for bit, except for the sign of a NaN.

// fcCase is one line of a differential test: py is a Python expression,
// and fn computes the same in orochi. When ulps is not 0, the result is
// one of the platform's libm (pow, exp, log, sin, cos, atan2), which
// orochi rounds correctly and CPython's libm may not: each float in it
// may then differ from CPython's by ulps units in the last place.
type fcCase struct {
	py   string
	fn   func() Value
	ulps int
}

// fcPrelude defines r(), which prints the outcome of a case, and F and C,
// subclasses of float and complex.
const fcPrelude = `def r(f):
    try:
        print(repr(f()))
    except Exception as e:
        print(f"{type(e).__name__}: {e}")
F = type('F', (float,), {})
C = type('C', (complex,), {})
`

// fcDiff runs the cases in CPython and in orochi and compares the lines
// they print.
func fcDiff(t *testing.T, ts *ThreadState, cases []fcCase) {
	t.Helper()
	want := runCPythonChunked(t, len(cases), func(lo, hi int) string {
		var b strings.Builder
		b.WriteString(fcPrelude)
		for _, c := range cases[lo:hi] {
			fmt.Fprintf(&b, "r(lambda: %s)\n", c.py)
		}
		return b.String()
	})
	if len(want) != len(cases) {
		t.Fatalf("CPython printed %d lines for %d cases:\n%s", len(want), len(cases), strings.Join(want, "\n"))
	}
	failed, near := 0, 0
	for i, c := range cases {
		got := fcOutcome(t, ts, c.fn())
		switch {
		case got == want[i]:
		case fcNear(got, want[i], c.ulps):
			near++
			t.Logf("%s\n got: %s\nwant: %s (the platform's libm)", c.py, got, want[i])
		default:
			if failed++; failed <= 40 {
				t.Errorf("%s\n got: %s\nwant: %s", c.py, got, want[i])
			}
		}
	}
	if failed > 40 {
		t.Errorf("%d of %d cases differ", failed, len(cases))
	}
	if near > 0 {
		t.Logf("%d of %d cases differ from CPython's in the last bits of a result of the platform's libm", near, len(cases))
	}
}

// fcOutcome is what r() prints for the result v: its repr, or the type and
// message of the exception raised when v is NULL.
func fcOutcome(t *testing.T, ts *ThreadState, v Value) string {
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
		return Py_TYPE(exc).TpName + ": " + asStr(msg).goString()
	}
	if PyErr_Occurred(ts) != nil {
		t.Fatalf("a result with an exception set: %s", formatExceptionForPanic(ts))
	}
	return reprOf(t, ts, v)
}

// fcNear reports whether got and want are the reprs of floats or complex
// numbers whose parts differ by at most ulps units in the last place.
func fcNear(got, want string, ulps int) bool {
	if ulps == 0 {
		return false
	}
	g, ok1 := fcParseNumber(got)
	w, ok2 := fcParseNumber(want)
	if !ok1 || !ok2 || len(g) != len(w) {
		return false
	}
	for i := range g {
		x, y := g[i], w[i]
		switch {
		case math.IsNaN(x) || math.IsNaN(y):
			if !math.IsNaN(x) || !math.IsNaN(y) {
				return false
			}
		case math.IsInf(x, 0) || math.IsInf(y, 0) || x == 0 || y == 0:
			if x != y || math.Signbit(x) != math.Signbit(y) {
				return false
			}
		default:
			if math.Signbit(x) != math.Signbit(y) {
				return false
			}
			d := int64(math.Float64bits(math.Abs(x))) - int64(math.Float64bits(math.Abs(y)))
			if d < -int64(ulps) || d > int64(ulps) {
				return false
			}
		}
	}
	return true
}

// fcParseNumber parses the repr of a float, or of a complex number into
// its real and imaginary parts.
func fcParseNumber(s string) ([]float64, bool) {
	if x, err := strconv.ParseFloat(s, 64); err == nil {
		return []float64{x}, true
	}
	if !strings.HasSuffix(s, "j") && !strings.HasSuffix(s, "j)") {
		return nil, false
	}
	re, im := "0", strings.TrimSuffix(s, "j")
	if strings.HasPrefix(s, "(") {
		body := strings.TrimSuffix(strings.TrimPrefix(s, "("), "j)")
		// The sign of the imaginary part: the last + or - that does not
		// start the string or follow an e.
		k := -1
		for i := len(body) - 1; i > 0; i-- {
			if (body[i] == '+' || body[i] == '-') && body[i-1] != 'e' {
				k = i
				break
			}
		}
		if k < 0 {
			return nil, false
		}
		re, im = body[:k], body[k:]
	}
	x, err1 := strconv.ParseFloat(re, 64)
	y, err2 := strconv.ParseFloat(im, 64)
	if err1 != nil || err2 != nil {
		return nil, false
	}
	return []float64{x, y}, true
}

// fcValue is an operand: its Python source and its value in orochi.
type fcValue struct {
	py string
	v  Value
}

// fcFloatValues are the floats that the tests combine.
var fcFloatValues = []struct {
	py string
	x  float64
}{
	{"0.0", 0},
	{"-0.0", math.Copysign(0, -1)},
	{"1.0", 1},
	{"-1.0", -1},
	{"0.5", 0.5},
	{"-2.5", -2.5},
	{"3.0", 3},
	{"0.1", 0.1},
	{"1/3", 1.0 / 3},
	{"-7.25", -7.25},
	{"1e16", 1e16},
	{"1e-05", 1e-05},
	{"5e-324", 5e-324},
	{"1e300", 1e300},
	{"1.7976931348623157e308", math.MaxFloat64},
	{"9007199254740992.0", 1 << 53},
	{"123456.789", 123456.789},
	{"float('inf')", math.Inf(1)},
	{"float('-inf')", math.Inf(-1)},
	{"float('nan')", Py_NAN},
}

// fcFloats returns fcFloatValues as operands.
func fcFloats() []fcValue {
	vs := make([]fcValue, len(fcFloatValues))
	for i, f := range fcFloatValues {
		vs[i] = fcValue{f.py, PyFloat_FromDouble(f.x)}
	}
	return vs
}

// fcInts returns the ints that the tests combine with floats and complex
// numbers.
func fcInts(t *testing.T, ts *ThreadState) []fcValue {
	t.Helper()
	ints := []struct{ py, dec string }{
		{"0", "0"},
		{"1", "1"},
		{"-1", "-1"},
		{"2", "2"},
		{"-3", "-3"},
		{"2**53+1", "9007199254740993"},
		{"-2**63", "-9223372036854775808"},
		{"10**400", "1" + strings.Repeat("0", 400)},
	}
	vs := make([]fcValue, len(ints))
	for i, n := range ints {
		v, _ := PyLong_FromString(ts, n.dec, 10)
		vs[i] = fcValue{n.py, mustOK(t, ts, v)}
	}
	return vs
}

// fcBinaryOps are the binary operations of the arithmetic tests: a Python
// operator, or divmod.
var fcBinaryOps = []struct {
	op string
	fn func(ts *ThreadState, v, w Value) Value
}{
	{"+", PyNumber_Add},
	{"-", PyNumber_Subtract},
	{"*", PyNumber_Multiply},
	{"/", PyNumber_TrueDivide},
	{"//", PyNumber_FloorDivide},
	{"%", PyNumber_Remainder},
	{"**", func(ts *ThreadState, v, w Value) Value { return PyNumber_Power(ts, v, w, Py_None) }},
	{"divmod", PyNumber_Divmod},
}

// fcBinaryCases returns the cases of the operations ops on each pair of
// xs and ys.
func fcBinaryCases(ts *ThreadState, ops []string, xs, ys []fcValue) []fcCase {
	var cases []fcCase
	for _, x := range xs {
		for _, y := range ys {
			for _, op := range fcBinaryOps {
				if !fcContains(ops, op.op) {
					continue
				}
				py := fmt.Sprintf("(%s) %s (%s)", x.py, op.op, y.py)
				if op.op == "divmod" {
					py = fmt.Sprintf("divmod(%s, %s)", x.py, y.py)
				}
				fn, v, w := op.fn, x.v, y.v
				ulps := 0
				if op.op == "**" {
					ulps = 2
				}
				cases = append(cases, fcCase{py, func() Value { return fn(ts, v, w) }, ulps})
			}
		}
	}
	return cases
}

func fcContains(xs []string, x string) bool {
	for _, y := range xs {
		if x == y {
			return true
		}
	}
	return false
}

// fcCompareOps are the rich comparisons.
var fcCompareOps = []struct {
	op string
	id int
}{
	{"<", Py_LT}, {"<=", Py_LE}, {"==", Py_EQ}, {"!=", Py_NE}, {">", Py_GT}, {">=", Py_GE},
}

// fcCompareCases returns the cases of the rich comparisons of each pair of
// xs and ys.
func fcCompareCases(ts *ThreadState, xs, ys []fcValue) []fcCase {
	var cases []fcCase
	for _, x := range xs {
		for _, y := range ys {
			for _, op := range fcCompareOps {
				v, w, id := x.v, y.v, op.id
				cases = append(cases, fcCase{
					fmt.Sprintf("(%s) %s (%s)", x.py, op.op, y.py),
					func() Value { return PyObject_RichCompare(ts, v, w, id) },
					0,
				})
			}
		}
	}
	return cases
}

// fcCall calls obj.name(*args).
func fcCall(ts *ThreadState, obj Value, name string, args ...Value) Value {
	return fcCallKw(ts, obj, name, args, nil)
}

// fcCallKw calls obj.name(*args) where the last len(kwnames) arguments are
// passed by keyword.
func fcCallKw(ts *ThreadState, obj Value, name string, args []Value, kwnames []string) Value {
	if obj.IsNULL() {
		return NULL
	}
	m := PyObject_GetAttrString(ts, obj, name)
	if m.IsNULL() {
		return NULL
	}
	return fcVectorcall(ts, m, args, kwnames)
}

// fcVectorcall calls callable(*args) where the last len(kwnames) arguments
// are passed by keyword.
func fcVectorcall(ts *ThreadState, callable Value, args []Value, kwnames []string) Value {
	var kw *TupleObject
	if len(kwnames) > 0 {
		names := make([]Value, len(kwnames))
		for i, n := range kwnames {
			names[i] = PyUnicode_FromString(n)
		}
		kw = asTuple(PyTuple_Pack(names...))
	}
	return PyObject_Vectorcall(ts, callable, args, kw)
}

// fcGet returns obj.name.
func fcGet(ts *ThreadState, obj Value, name string) Value {
	if obj.IsNULL() {
		return NULL
	}
	return PyObject_GetAttrString(ts, obj, name)
}

// fcTypeName returns type(v).__name__, or NULL when v is NULL.
func fcTypeName(ts *ThreadState, v Value) Value {
	if v.IsNULL() {
		return NULL
	}
	return fcGet(ts, typeValue(Py_TYPE(v)), "__name__")
}

// fcHash returns hash(v).
func fcHash(ts *ThreadState, v Value) Value {
	h := PyObject_Hash(ts, v)
	if h == -1 && PyErr_Occurred(ts) != nil {
		return NULL
	}
	return PyLong_FromLongLong(h)
}

// fcSubclass returns type(name, (base,), {}).
func fcSubclass(t *testing.T, ts *ThreadState, name string, base *TypeObject) Value {
	t.Helper()
	args := []Value{PyUnicode_FromString(name), PyTuple_Pack(typeValue(base)), PyDict_New()}
	return mustOK(t, ts, PyObject_Vectorcall(ts, typeValue(&PyType_Type), args, nil))
}

// fcPyStr returns a Python literal of the str s.
func fcPyStr(s string) string {
	var b strings.Builder
	b.WriteByte('\'')
	for _, r := range s {
		switch {
		case r == '\'' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r < 0x20 || r == 0x7f:
			fmt.Fprintf(&b, "\\x%02x", r)
		case r < 0x80:
			b.WriteRune(r)
		case r <= 0xffff:
			fmt.Fprintf(&b, "\\u%04x", r)
		default:
			fmt.Fprintf(&b, "\\U%08x", r)
		}
	}
	b.WriteByte('\'')
	return b.String()
}

// fcPyBytes returns a Python literal of the bytes s.
func fcPyBytes(s string) string {
	var b strings.Builder
	b.WriteString("b'")
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\'' || c == '\\':
			b.WriteByte('\\')
			b.WriteByte(c)
		case c < 0x20 || c >= 0x7f:
			fmt.Fprintf(&b, "\\x%02x", c)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('\'')
	return b.String()
}

func TestFloatRepr(t *testing.T) {
	ts := newTestThreadState(t)
	literals := []string{
		"0.0", "-0.0", "1.0", "-1.5", "0.1", "0.3", "2.675", "1e16", "9999999999999998.0",
		"1e-05", "0.0001", "1.5e-07", "1e22", "1e23", "123456789012345678.0", "4.35", "5e-324",
		"1e-310", "2.2250738585072014e-308", "1.7976931348623157e308", "9.999999999999999e22",
		"0.30000000000000004", "1234567.0", "100.0", "1e+100", "3.141592653589793",
	}
	var cases []fcCase
	for _, lit := range literals {
		x, err := strconv.ParseFloat(lit, 64)
		if err != nil {
			t.Fatal(err)
		}
		v := PyFloat_FromDouble(x)
		cases = append(cases,
			fcCase{lit, func() Value { return v }, 0},
			fcCase{"str(" + lit + ")", func() Value { return PyObject_Str(ts, v) }, 0},
		)
	}
	for _, f := range fcFloats() {
		v := f.v
		cases = append(cases, fcCase{"str(" + f.py + ")", func() Value { return PyObject_Str(ts, v) }, 0})
	}
	fcDiff(t, ts, cases)
}

func TestFloatFromString(t *testing.T) {
	ts := newTestThreadState(t)
	strs := []string{
		"0", "-0", "+0.0", "1", "  1.5  ", "\t-2.5e3\n", "1_000.000_1", "1__0", "_1", "1_", "1e1_0",
		"1_e10", "0x10", "", " ", ".", ".5", "5.", "-.5e-3", "e5", "1e", "1e+", "1.5e+308", "1.8e308",
		"-1.8e308", "1e-400", "2.4703282292062328e-324", "2.4703282292062327e-324",
		"4.9406564584124654e-324", "1.7976931348623158e308", "1.7976931348623159e308",
		"inf", "-inf", "+INF", "Infinity", "-iNfInItY", "infinit", "infinityy", "nan", "-NaN", "+nan",
		"nan(1)", "nanx", "1.5j", "1,5", "١٢٣", " 1.5 ", "1 ",
		"١.٢", "１２３", "1e١", "1\x00", "\U0001d7ce", "½",
		"12345678901234567890123456789", "0." + strings.Repeat("0", 400) + "1",
		"1" + strings.Repeat("0", 400), strings.Repeat("1", 1000), "1" + strings.Repeat("0", 330) + "e-330",
		"0.000000000000000000000000000000000000000000000000000000000000000000000000000000001e81",
		"9007199254740993", "9007199254740993.0000000000000000000001", "1e-324", "3e-324",
		"é", "\U0001f600", strings.Repeat("x", 300),
	}
	var cases []fcCase
	for _, s := range strs {
		v := PyUnicode_FromString(s)
		cases = append(cases, fcCase{"float(" + fcPyStr(s) + ")", func() Value {
			return fcVectorcall(ts, typeValue(&PyFloat_Type), []Value{v}, nil)
		}, 0})
	}
	for _, s := range []string{"1.5", " 2 ", "1_0", "x", "", "\xff", "inf", "1e500", "-0x1", "\x001"} {
		v := PyBytes_FromString(s)
		cases = append(cases, fcCase{"float(" + fcPyBytes(s) + ")", func() Value {
			return fcVectorcall(ts, typeValue(&PyFloat_Type), []Value{v}, nil)
		}, 0})
	}
	fcDiff(t, ts, cases)
}

func TestFloatNew(t *testing.T) {
	ts := newTestThreadState(t)
	floatType := typeValue(&PyFloat_Type)
	big, _ := PyLong_FromString(ts, "1"+strings.Repeat("0", 400), 10)
	big = mustOK(t, ts, big)
	odd, _ := PyLong_FromString(ts, "9007199254740993", 10)
	odd = mustOK(t, ts, odd)
	call := func(callable Value, args ...Value) func() Value {
		return func() Value { return fcVectorcall(ts, callable, args, nil) }
	}
	callKw := func(callable Value, args []Value, kwnames ...string) func() Value {
		return func() Value { return fcVectorcall(ts, callable, args, kwnames) }
	}
	f15 := PyFloat_FromDouble(1.5)
	cases := []fcCase{
		{"float()", call(floatType), 0},
		{"float(1, 2)", call(floatType, MakeInt(1), MakeInt(2)), 0},
		{"float(x=1)", callKw(floatType, []Value{MakeInt(1)}, "x"), 0},
		{"float(10**400)", call(floatType, big), 0},
		{"float(-10**400)", func() Value { return fcVectorcall(ts, floatType, []Value{PyNumber_Negative(ts, big)}, nil) }, 0},
		{"float(True)", call(floatType, Py_True), 0},
		{"float(2**53+1)", call(floatType, odd), 0},
		{"float(-7)", call(floatType, MakeInt(-7)), 0},
		{"float(-0.0)", call(floatType, PyFloat_FromDouble(math.Copysign(0, -1))), 0},
		{"float(None)", call(floatType, Py_None), 0},
		{"float(1j)", call(floatType, PyComplex_FromDoubles(0, 1)), 0},
		{"float(object())", func() Value {
			return fcVectorcall(ts, floatType, []Value{PyObject_CallNoArgs(ts, typeValue(&PyBaseObject_Type))}, nil)
		}, 0},
		{"float.from_number(1)", func() Value { return fcCall(ts, floatType, "from_number", MakeInt(1)) }, 0},
		{"float.from_number(1.5)", func() Value { return fcCall(ts, floatType, "from_number", f15) }, 0},
		{"float.from_number(True)", func() Value { return fcCall(ts, floatType, "from_number", Py_True) }, 0},
		{"float.from_number('1')", func() Value { return fcCall(ts, floatType, "from_number", PyUnicode_FromString("1")) }, 0},
		{"float.from_number(10**400)", func() Value { return fcCall(ts, floatType, "from_number", big) }, 0},
		{"float.from_number(1j)", func() Value { return fcCall(ts, floatType, "from_number", PyComplex_FromDoubles(0, 1)) }, 0},
		{"float.__getformat__('double')", func() Value { return fcCall(ts, floatType, "__getformat__", PyUnicode_FromString("double")) }, 0},
		{"float.__getformat__('float')", func() Value { return fcCall(ts, floatType, "__getformat__", PyUnicode_FromString("float")) }, 0},
		{"float.__getformat__('int')", func() Value { return fcCall(ts, floatType, "__getformat__", PyUnicode_FromString("int")) }, 0},
		{"float.__getformat__(1)", func() Value { return fcCall(ts, floatType, "__getformat__", MakeInt(1)) }, 0},
		{"(1.5).__getnewargs__()", func() Value { return fcCall(ts, f15, "__getnewargs__") }, 0},
		{"(1.5).real", func() Value { return fcGet(ts, f15, "real") }, 0},
		{"(1.5).imag", func() Value { return fcGet(ts, f15, "imag") }, 0},
	}
	fcDiff(t, ts, cases)
}

// TestFloatSubclass checks float's constructor and methods on F, a
// subclass of float.
func TestFloatSubclass(t *testing.T) {
	ts := newTestThreadState(t)
	F := fcSubclass(t, ts, "F", &PyFloat_Type)
	call := func(callable Value, args ...Value) func() Value {
		return func() Value { return fcVectorcall(ts, callable, args, nil) }
	}
	callKw := func(callable Value, args []Value, kwnames ...string) func() Value {
		return func() Value { return fcVectorcall(ts, callable, args, kwnames) }
	}
	f15 := PyFloat_FromDouble(1.5)
	cases := []fcCase{
		{"F(1.5)", call(F, f15), 0},
		{"F('2.5')", call(F, PyUnicode_FromString("2.5")), 0},
		{"F()", call(F), 0},
		{"F(x=1)", callKw(F, []Value{MakeInt(1)}, "x"), 0},
		{"type(F(1.5)).__name__", func() Value { return fcTypeName(ts, fcVectorcall(ts, F, []Value{f15}, nil)) }, 0},
		{"F(1.5).__getnewargs__()", func() Value { return fcCall(ts, fcVectorcall(ts, F, []Value{f15}, nil), "__getnewargs__") }, 0},
		{"type(F(1.5).__float__()).__name__", func() Value {
			return fcTypeName(ts, fcCall(ts, fcVectorcall(ts, F, []Value{f15}, nil), "__float__"))
		}, 0},
		{"type(F(1.5).conjugate()).__name__", func() Value {
			return fcTypeName(ts, fcCall(ts, fcVectorcall(ts, F, []Value{f15}, nil), "conjugate"))
		}, 0},
		{"type(+F(1.5)).__name__", func() Value {
			return fcTypeName(ts, PyNumber_Positive(ts, fcVectorcall(ts, F, []Value{f15}, nil)))
		}, 0},
		{"type(F.fromhex('0x1p1')).__name__", func() Value {
			return fcTypeName(ts, fcCall(ts, F, "fromhex", PyUnicode_FromString("0x1p1")))
		}, 0},
		{"F.fromhex('0x1p1')", func() Value { return fcCall(ts, F, "fromhex", PyUnicode_FromString("0x1p1")) }, 0},
		{"type(F.from_number(2)).__name__", func() Value { return fcTypeName(ts, fcCall(ts, F, "from_number", MakeInt(2))) }, 0},
	}
	fcDiff(t, ts, cases)
}

func TestFloatArith(t *testing.T) {
	ts := newTestThreadState(t)
	floats := fcFloats()
	ints := fcInts(t, ts)
	all := []string{"+", "-", "*", "/", "//", "%", "**", "divmod"}
	cases := fcBinaryCases(ts, all, floats, floats)
	cases = append(cases, fcBinaryCases(ts, all, floats, ints)...)
	cases = append(cases, fcBinaryCases(ts, all, ints, floats)...)
	two, three, five := PyFloat_FromDouble(2), MakeInt(3), MakeInt(5)
	x := PyFloat_FromDouble(-2.5)
	cases = append(cases,
		fcCase{"pow(2.0, 3, 5)", func() Value { return PyNumber_Power(ts, two, three, five) }, 0},
		fcCase{"-(-2.5)", func() Value { return PyNumber_Negative(ts, x) }, 0},
		fcCase{"+(-2.5)", func() Value { return PyNumber_Positive(ts, x) }, 0},
		fcCase{"abs(-2.5)", func() Value { return PyNumber_Absolute(ts, x) }, 0},
	)
	fcDiff(t, ts, cases)
}

func TestFloatPow(t *testing.T) {
	ts := newTestThreadState(t)
	bases := []float64{0, math.Copysign(0, -1), 1, -1, 2, -2, 0.5, -0.5, 10, -10, 1e-300, 1e300, 7.5, -7.5,
		math.Inf(1), math.Inf(-1), Py_NAN, 1.0000001, 0.9999999}
	exps := []float64{0, math.Copysign(0, -1), 1, -1, 2, -2, 3, -3, 0.5, -0.5, 1.5, 53, 1024, -1074, 1e300,
		-1e300, 2.5, math.Inf(1), math.Inf(-1), Py_NAN, 9007199254740993, 1e16 + 1}
	var cases []fcCase
	for _, b := range bases {
		for _, e := range exps {
			v, w := PyFloat_FromDouble(b), PyFloat_FromDouble(e)
			cases = append(cases, fcCase{
				fmt.Sprintf("float(%s) ** float(%s)", fcPyStr(fcFloatRepr(b)), fcPyStr(fcFloatRepr(e))),
				func() Value { return PyNumber_Power(ts, v, w, Py_None) },
				2,
			})
		}
	}
	fcDiff(t, ts, cases)
}

// fcFloatRepr returns a string that float() reads back as x.
func fcFloatRepr(x float64) string {
	switch {
	case math.IsNaN(x):
		return "nan"
	case math.IsInf(x, 1):
		return "inf"
	case math.IsInf(x, -1):
		return "-inf"
	}
	return strconv.FormatFloat(x, 'g', -1, 64)
}

func TestFloatCompare(t *testing.T) {
	ts := newTestThreadState(t)
	floats := fcFloats()
	ints := fcInts(t, ts)
	more := []struct{ py, dec string }{
		{"2**53", "9007199254740992"},
		{"2**63", "9223372036854775808"},
		{"2**1024", new(big.Int).Lsh(big.NewInt(1), 1024).String()},
		{"-2**1024", new(big.Int).Neg(new(big.Int).Lsh(big.NewInt(1), 1024)).String()},
		{"123456", "123456"},
	}
	for _, n := range more {
		v, _ := PyLong_FromString(ts, n.dec, 10)
		ints = append(ints, fcValue{n.py, mustOK(t, ts, v)})
	}
	floats = append(floats,
		fcValue{"123456.0", PyFloat_FromDouble(123456)},
		fcValue{"123456.5", PyFloat_FromDouble(123456.5)},
		fcValue{"9223372036854775808.0", PyFloat_FromDouble(1 << 63)},
		fcValue{"-9223372036854775808.0", PyFloat_FromDouble(-(1 << 63))},
	)
	cases := fcCompareCases(ts, floats, floats)
	cases = append(cases, fcCompareCases(ts, floats, ints)...)
	cases = append(cases, fcCompareCases(ts, ints, floats)...)
	x := PyFloat_FromDouble(1)
	cases = append(cases,
		fcCase{"1.0 == 'a'", func() Value { return PyObject_RichCompare(ts, x, PyUnicode_FromString("a"), Py_EQ) }, 0},
		fcCase{"1.0 < 'a'", func() Value { return PyObject_RichCompare(ts, x, PyUnicode_FromString("a"), Py_LT) }, 0},
		fcCase{"1.0 == None", func() Value { return PyObject_RichCompare(ts, x, Py_None, Py_EQ) }, 0},
		fcCase{"1.0 == True", func() Value { return PyObject_RichCompare(ts, x, Py_True, Py_EQ) }, 0},
	)
	fcDiff(t, ts, cases)
}

func TestFloatMethods(t *testing.T) {
	ts := newTestThreadState(t)
	values := fcFloats()
	for _, lit := range []string{"2.5", "3.5", "-0.5", "1.5", "2.675", "0.125", "1e22", "1e-300", "4.35",
		"1234.5678", "-1e-320", "0.875", "1e15", "6e15", "2.0**52+0.5", "2.0**-1074*3"} {
		var x float64
		switch lit {
		case "2.0**52+0.5":
			x = 1<<52 + 0.5
		case "2.0**-1074*3":
			x = 3 * 5e-324
		default:
			var err error
			if x, err = strconv.ParseFloat(lit, 64); err != nil {
				t.Fatal(err)
			}
		}
		values = append(values, fcValue{lit, PyFloat_FromDouble(x)})
	}
	noArgs := []string{"hex", "is_integer", "as_integer_ratio", "conjugate", "__trunc__", "__floor__",
		"__ceil__", "__round__", "__int__", "__float__", "__neg__", "__pos__", "__abs__", "__bool__",
		"__getnewargs__", "__repr__"}
	ndigits := []int64{0, 1, 2, 3, -1, -2, 15, 16, 17, 22, 308, 309, 322, 323, 324, -307, -308, -309, 400, -400}
	var cases []fcCase
	for _, x := range values {
		v := x.v
		for _, m := range noArgs {
			cases = append(cases, fcCase{fmt.Sprintf("(%s).%s()", x.py, m), func() Value { return fcCall(ts, v, m) }, 0})
		}
		cases = append(cases,
			fcCase{fmt.Sprintf("(%s).__round__(None)", x.py), func() Value { return fcCall(ts, v, "__round__", Py_None) }, 0},
			fcCase{fmt.Sprintf("(%s).real", x.py), func() Value { return fcGet(ts, v, "real") }, 0},
			fcCase{fmt.Sprintf("(%s).imag", x.py), func() Value { return fcGet(ts, v, "imag") }, 0},
		)
		for _, n := range ndigits {
			cases = append(cases, fcCase{fmt.Sprintf("(%s).__round__(%d)", x.py, n),
				func() Value { return fcCall(ts, v, "__round__", MakeInt(n)) }, 0})
		}
		if !math.IsNaN(PyFloat_AS_DOUBLE(v)) {
			// hash(nan) depends on the object's identity.
			cases = append(cases, fcCase{fmt.Sprintf("hash(%s)", x.py), func() Value { return fcHash(ts, v) }, 0})
		}
	}
	huge, _ := PyLong_FromString(ts, "1"+strings.Repeat("0", 40), 10)
	huge = mustOK(t, ts, huge)
	x := PyFloat_FromDouble(2.5)
	cases = append(cases,
		fcCase{"(2.5).__round__('a')", func() Value { return fcCall(ts, x, "__round__", PyUnicode_FromString("a")) }, 0},
		fcCase{"(2.5).__round__(1.0)", func() Value { return fcCall(ts, x, "__round__", PyFloat_FromDouble(1)) }, 0},
		fcCase{"(2.5).__round__(10**40)", func() Value { return fcCall(ts, x, "__round__", huge) }, 0},
		fcCase{"(2.5).__round__(-10**40)", func() Value { return fcCall(ts, x, "__round__", PyNumber_Negative(ts, huge)) }, 0},
		fcCase{"(2.5).__round__(1, 2)", func() Value { return fcCall(ts, x, "__round__", MakeInt(1), MakeInt(2)) }, 0},
		fcCase{"(2.5).hex(1)", func() Value { return fcCall(ts, x, "hex", MakeInt(1)) }, 0},
		fcCase{"(2.5).is_integer(1)", func() Value { return fcCall(ts, x, "is_integer", MakeInt(1)) }, 0},
	)
	fcDiff(t, ts, cases)
}

func TestFloatFromhex(t *testing.T) {
	ts := newTestThreadState(t)
	strs := []string{
		"0x1p0", "0X1.8P+1", " 0x.8p1 ", "-0x1p-1074", "0x1p-1075", "0x1.0000000000001p-1075", "0x3p-1076",
		"0x1.fffffffffffff8p1023", "0x1.fffffffffffff7ffp1023", "0x1.fffffffffffffp1023", "0x.0000000000001p-1022",
		"inf", "-Infinity", "nan", "-NAN", "0x", "x", "", "0x1p", "0x1.p1", "0x.p1", "1", "1.5", "0x1_0",
		"0x1p+99999999999999999999", "0x1p-99999999999999999999", "0x0p99999999", "  0x1p0  \n", "0x1p0 x",
		"0x1.000000000000080000000000000000000000001p0", "0x1.00000000000008p0", "0x1.00000000000018p0",
		"0x" + strings.Repeat("0", 300) + "1p0", "0x1" + strings.Repeat("0", 300) + "p-1200",
		"0x1.ffffffffffffffp1023", "+0x1.5p-2", "0xap0", "0XFFp-8", "-0x0p0", "0x1.8", "0x.8", "1p4",
		"0x1p1023", "0x1p1024", "0x1p-1022", "0x1p-1023", "0x0.0000000000001p-1022", "infinit",
		" 0x1p0", "0x١p0",
	}
	floatType := typeValue(&PyFloat_Type)
	var cases []fcCase
	for _, s := range strs {
		v := PyUnicode_FromString(s)
		cases = append(cases, fcCase{"float.fromhex(" + fcPyStr(s) + ")", func() Value { return fcCall(ts, floatType, "fromhex", v) }, 0})
	}
	for _, f := range fcFloats() {
		v := f.v
		// hex() and fromhex() are inverses.
		cases = append(cases, fcCase{fmt.Sprintf("float.fromhex((%s).hex())", f.py), func() Value {
			h := fcCall(ts, v, "hex")
			if h.IsNULL() {
				return NULL
			}
			return fcCall(ts, floatType, "fromhex", h)
		}, 0})
	}
	cases = append(cases, fcCase{"float.fromhex(1)", func() Value { return fcCall(ts, floatType, "fromhex", MakeInt(1)) }, 0})
	fcDiff(t, ts, cases)
}

func TestFloatDoubleToString(t *testing.T) {
	ts := newTestThreadState(t)
	values := []float64{0, math.Copysign(0, -1), 1, -1, 0.5, 1.0 / 3, 123.456, 1e16, 1e-5, 5e-324, math.MaxFloat64,
		1e22, 0.1, 2.5, 1234567, 9.5, 0.05, -0.000123456789, 999999.5, 0.00001234, math.Inf(1), math.Inf(-1), Py_NAN}
	codes := []byte{'e', 'f', 'g', 'E', 'F', 'G'}
	precisions := []int{0, 1, 3, 6, 17, 25}
	flagSets := []struct {
		py    string
		flags int
	}{{"", 0}, {"#", Py_DTSF_ALT}, {"+", Py_DTSF_SIGN}, {"+#", Py_DTSF_SIGN | Py_DTSF_ALT}}
	var cases []fcCase
	for _, x := range values {
		for _, code := range codes {
			for _, prec := range precisions {
				for _, f := range flagSets {
					x, code, prec, flags := x, code, prec, f.flags
					cases = append(cases, fcCase{
						fmt.Sprintf("'%%%s.%d%c' %% float(%s)", f.py, prec, code, fcPyStr(fcFloatRepr(x))),
						func() Value {
							s, ok := PyOS_double_to_string(ts, x, code, prec, flags, nil)
							if !ok {
								return NULL
							}
							return PyUnicode_FromString(s)
						},
						0,
					})
				}
			}
		}
		// 'r' is repr(); Py_DTSF_ADD_DOT_0 adds the ".0" of an integral
		// value.
		x := x
		cases = append(cases, fcCase{fmt.Sprintf("repr(float(%s))", fcPyStr(fcFloatRepr(x))), func() Value {
			s, ok := PyOS_double_to_string(ts, x, 'r', 0, Py_DTSF_ADD_DOT_0, nil)
			if !ok {
				return NULL
			}
			return PyUnicode_FromString(s)
		}, 0})
		cases = append(cases, fcCase{fmt.Sprintf("repr(float(%s)).removesuffix('.0')", fcPyStr(fcFloatRepr(x))), func() Value {
			s, ok := PyOS_double_to_string(ts, x, 'r', 0, 0, nil)
			if !ok {
				return NULL
			}
			return PyUnicode_FromString(s)
		}, 0})
	}
	fcDiff(t, ts, cases)
}

// TestFloatStringToDouble checks PyOS_string_to_double's end offsets and
// overflow handling, which float() does not show.
func TestFloatStringToDouble(t *testing.T) {
	ts := newTestThreadState(t)
	tests := []struct {
		s        string
		overflow bool // pass OverflowError as overflow_exception
		x        float64
		end      int
		err      string
	}{
		{"1.5", false, 1.5, 3, ""},
		{"1.5abc", false, 1.5, 3, ""},
		{"  1.5", false, -1, 0, "ValueError: could not convert string to float: '  1.5'"},
		{"1e500", false, math.Inf(1), 5, ""},
		{"-1e500", false, math.Inf(-1), 6, ""},
		{"1e500", true, -1, 0, "OverflowError: value too large to convert to float: '1e500'"},
		{"1e-500", true, 0, 6, ""},
		{"inf", true, math.Inf(1), 3, ""},
		{"-infinityx", false, math.Inf(-1), 9, ""},
		{"nan", false, math.NaN(), 3, ""},
		{"x", false, -1, 0, "ValueError: could not convert string to float: 'x'"},
		{"", false, -1, 0, "ValueError: could not convert string to float: ''"},
		{"0x10", false, 0, 1, ""},
		{"1_0", false, 1, 1, ""},
	}
	for _, tt := range tests {
		var exc *TypeObject
		if tt.overflow {
			exc = PyExc_OverflowError
		}
		end := 0
		x := PyOS_string_to_double(ts, tt.s, &end, exc)
		if tt.err != "" {
			if x != -1 || PyErr_Occurred(ts) == nil {
				t.Errorf("PyOS_string_to_double(%q) = %v, want an error", tt.s, x)
				PyErr_Clear(ts)
				continue
			}
			if got := fcOutcome(t, ts, NULL); got != tt.err {
				t.Errorf("PyOS_string_to_double(%q): %s, want %s", tt.s, got, tt.err)
			}
			continue
		}
		if PyErr_Occurred(ts) != nil {
			t.Errorf("PyOS_string_to_double(%q): %s", tt.s, fcOutcome(t, ts, NULL))
			continue
		}
		if !(x == tt.x && math.Signbit(x) == math.Signbit(tt.x) || math.IsNaN(x) && math.IsNaN(tt.x)) || end != tt.end {
			t.Errorf("PyOS_string_to_double(%q) = %v, end %d, want %v, end %d", tt.s, x, end, tt.x, tt.end)
		}
	}
	// endptr NULL: the whole string must be used.
	if x := PyOS_string_to_double(ts, "2.5", nil, nil); x != 2.5 || PyErr_Occurred(ts) != nil {
		t.Errorf("PyOS_string_to_double(\"2.5\", NULL) = %v", x)
	}
	if x := PyOS_string_to_double(ts, "2.5x", nil, nil); x != -1 || PyErr_Occurred(ts) == nil {
		t.Errorf("PyOS_string_to_double(\"2.5x\", NULL) = %v, want an error", x)
	} else if got := fcOutcome(t, ts, NULL); got != "ValueError: could not convert string to float: '2.5x'" {
		t.Errorf("PyOS_string_to_double(\"2.5x\", NULL): %s", got)
	}
}
