package vm

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

// The helpers of these differential tests (fcDiff and the rest) are in
// floatobject_test.go.

// fcComplexValues are the complex numbers that the tests combine.
var fcComplexValues = []struct{ re, im float64 }{
	{0, 0},
	{math.Copysign(0, -1), math.Copysign(0, -1)},
	{0, 1},
	{1, 2},
	{-1.5, 0.5},
	{3, -4},
	{0.1, -1.0 / 3},
	{1e300, 1e300},
	{5e-324, -5e-324},
	{math.Inf(1), 1},
	{1, math.Inf(-1)},
	{Py_NAN, 0},
	{2, Py_NAN},
}

// fcPyFloat returns a Python expression of the float x.
func fcPyFloat(x float64) string {
	switch {
	case math.IsNaN(x):
		return "float('nan')"
	case math.IsInf(x, 1):
		return "float('inf')"
	case math.IsInf(x, -1):
		return "float('-inf')"
	}
	s := fcFloatRepr(x)
	if !strings.ContainsAny(s, ".e") {
		s += ".0" // a float literal, not an int one: -0.0, not -0
	}
	return s
}

// fcComplexes returns fcComplexValues as operands.
func fcComplexes() []fcValue {
	vs := make([]fcValue, len(fcComplexValues))
	for i, c := range fcComplexValues {
		vs[i] = fcValue{fmt.Sprintf("complex(%s, %s)", fcPyFloat(c.re), fcPyFloat(c.im)), PyComplex_FromDoubles(c.re, c.im)}
	}
	return vs
}

func TestComplexRepr(t *testing.T) {
	ts := newTestThreadState(t)
	values := fcComplexes()
	for _, c := range []struct{ re, im float64 }{
		{1e16, 1e-5}, {-0.0, 1}, {1, math.Copysign(0, -1)}, {0, math.Copysign(0, -1)}, {math.Copysign(0, -1), 0},
		{math.Inf(1), Py_NAN}, {Py_NAN, math.Inf(-1)}, {123456789012345678, 0.1}, {2.5, 1e22}, {-1, -1},
	} {
		values = append(values, fcValue{fmt.Sprintf("complex(%s, %s)", fcPyFloat(c.re), fcPyFloat(c.im)), PyComplex_FromDoubles(c.re, c.im)})
	}
	var cases []fcCase
	for _, x := range values {
		v := x.v
		cases = append(cases,
			fcCase{x.py, func() Value { return v }, 0},
			fcCase{"str(" + x.py + ")", func() Value { return PyObject_Str(ts, v) }, 0},
		)
	}
	fcDiff(t, ts, cases)
}

func TestComplexNew(t *testing.T) {
	// complex() warns (DeprecationWarning), which needs sys.
	ts := newInitializedThreadState(t)
	complexType := typeValue(&PyComplex_Type)
	big, _ := PyLong_FromString(ts, "1"+strings.Repeat("0", 400), 10)
	big = mustOK(t, ts, big)
	call := func(callable Value, args ...Value) func() Value {
		return func() Value { return fcVectorcall(ts, callable, args, nil) }
	}
	callKw := func(callable Value, args []Value, kwnames ...string) func() Value {
		return func() Value { return fcVectorcall(ts, callable, args, kwnames) }
	}
	one, two := MakeInt(1), MakeInt(2)
	f15 := PyFloat_FromDouble(1.5)
	j := PyComplex_FromDoubles(0, 1)
	c12 := PyComplex_FromDoubles(1, 2)
	cases := []fcCase{
		{"complex()", call(complexType), 0},
		{"complex(1)", call(complexType, one), 0},
		{"complex(1.5, 2)", call(complexType, f15, two), 0},
		{"complex(real=1, imag=2)", callKw(complexType, []Value{one, two}, "real", "imag"), 0},
		{"complex(imag=2)", callKw(complexType, []Value{two}, "imag"), 0},
		{"complex(1, imag=2)", callKw(complexType, []Value{one, two}, "imag"), 0},
		{"complex(real=1)", callKw(complexType, []Value{one}, "real"), 0},
		{"complex(1, 2, 3)", call(complexType, one, two, MakeInt(3)), 0},
		{"complex(x=1)", callKw(complexType, []Value{one}, "x"), 0},
		{"complex(1, real=2)", callKw(complexType, []Value{one, two}, "real"), 0},
		{"complex(None)", call(complexType, Py_None), 0},
		{"complex(1, None)", call(complexType, one, Py_None), 0},
		{"complex(b'1')", call(complexType, PyBytes_FromString("1")), 0},
		{"complex('1+2j', 1)", call(complexType, PyUnicode_FromString("1+2j"), one), 0},
		{"complex(1, '2')", call(complexType, one, PyUnicode_FromString("2")), 0},
		{"complex(10**400)", call(complexType, big), 0},
		{"complex(1, 10**400)", call(complexType, one, big), 0},
		{"complex(True, False)", call(complexType, Py_True, Py_False), 0},
		{"complex(1j)", call(complexType, j), 0},
		{"complex(1+2j, 2)", call(complexType, c12, two), 0},
		{"complex(1.5, 1+2j)", call(complexType, f15, c12), 0},
		{"complex(1j, 1j)", call(complexType, j, j), 0},
		{"complex.from_number(1)", func() Value { return fcCall(ts, complexType, "from_number", one) }, 0},
		{"complex.from_number(1.5)", func() Value { return fcCall(ts, complexType, "from_number", f15) }, 0},
		{"complex.from_number(1+2j)", func() Value { return fcCall(ts, complexType, "from_number", c12) }, 0},
		{"complex.from_number('1')", func() Value { return fcCall(ts, complexType, "from_number", PyUnicode_FromString("1")) }, 0},
		{"complex.from_number(10**400)", func() Value { return fcCall(ts, complexType, "from_number", big) }, 0},
		{"(1+2j).real", func() Value { return fcGet(ts, c12, "real") }, 0},
		{"(1+2j).imag", func() Value { return fcGet(ts, c12, "imag") }, 0},
	}
	strs := []string{
		"1+2j", " ( 1+2j ) ", "(1+2j", "1+2j)", "()", "(", ")", "j", "-j", "+j", "J", "1j", "1J", "-1.5e-3-2.5E+3J",
		"1+j", "1-j", "1.5+j", "1e+2+j", "nanj", "-infj", "inf-infj", "nan+nanj", "1e500j", "-1e500+1e500j",
		"1_000+2_0j", "1__0j", "1_j", "", " ", "1 + 2j", "1+ 2j", "j+1", ".j", "1.j", ".5j", "1e5", "-0", "-0j",
		"-0-0j", "1+2", "1+2jj", "1+2j+3j", "infinityj", "-Infinity+NaNj", "١+٢j", " 1j ",
		"1\x00j", "½j", "0x1j",
	}
	for _, s := range strs {
		v := PyUnicode_FromString(s)
		cases = append(cases, fcCase{"complex(" + fcPyStr(s) + ")", func() Value { return fcVectorcall(ts, complexType, []Value{v}, nil) }, 0})
	}
	fcDiff(t, ts, cases)
}

// TestComplexSubclass checks complex's constructor and methods on C, a
// subclass of complex.
func TestComplexSubclass(t *testing.T) {
	ts := newTestThreadState(t)
	complexType := typeValue(&PyComplex_Type)
	C := fcSubclass(t, ts, "C", &PyComplex_Type)
	one, two := MakeInt(1), MakeInt(2)
	cases := []fcCase{
		{"C(1, 2)", func() Value { return fcVectorcall(ts, C, []Value{one, two}, nil) }, 0},
		{"type(C(1, 2)).__name__", func() Value { return fcTypeName(ts, fcVectorcall(ts, C, []Value{one, two}, nil)) }, 0},
		{"type(C(1, 2).__complex__()).__name__", func() Value {
			return fcTypeName(ts, fcCall(ts, fcVectorcall(ts, C, []Value{one, two}, nil), "__complex__"))
		}, 0},
		{"type(C(1, 2).conjugate()).__name__", func() Value {
			return fcTypeName(ts, fcCall(ts, fcVectorcall(ts, C, []Value{one, two}, nil), "conjugate"))
		}, 0},
		{"C(1, 2).__getnewargs__()", func() Value { return fcCall(ts, fcVectorcall(ts, C, []Value{one, two}, nil), "__getnewargs__") }, 0},
		{"type(C.from_number(1)).__name__", func() Value { return fcTypeName(ts, fcCall(ts, C, "from_number", one)) }, 0},
		{"type(+C(1, 2)).__name__", func() Value {
			return fcTypeName(ts, PyNumber_Positive(ts, fcVectorcall(ts, C, []Value{one, two}, nil)))
		}, 0},
		{"complex(C(1, 2))", func() Value {
			return fcVectorcall(ts, complexType, []Value{fcVectorcall(ts, C, []Value{one, two}, nil)}, nil)
		}, 0},
	}
	fcDiff(t, ts, cases)
}

func TestComplexArith(t *testing.T) {
	ts := newTestThreadState(t)
	complexes := fcComplexes()
	floats := fcFloats()
	ints := fcInts(t, ts)
	ops := []string{"+", "-", "*", "/"}
	cases := fcBinaryCases(ts, ops, complexes, complexes)
	cases = append(cases, fcBinaryCases(ts, ops, complexes, floats)...)
	cases = append(cases, fcBinaryCases(ts, ops, floats, complexes)...)
	cases = append(cases, fcBinaryCases(ts, ops, complexes, ints)...)
	cases = append(cases, fcBinaryCases(ts, ops, ints, complexes)...)
	// complex has no //, % and divmod.
	cases = append(cases, fcBinaryCases(ts, []string{"//", "%", "divmod"}, complexes[2:4], []fcValue{complexes[3], floats[2], ints[1]})...)
	cases = append(cases, fcBinaryCases(ts, []string{"//", "%", "divmod"}, []fcValue{floats[2], ints[1]}, complexes[2:4])...)
	for _, x := range complexes {
		v := x.v
		cases = append(cases,
			fcCase{"-" + x.py, func() Value { return PyNumber_Negative(ts, v) }, 0},
			fcCase{"+" + x.py, func() Value { return PyNumber_Positive(ts, v) }, 0},
			fcCase{"abs(" + x.py + ")", func() Value { return PyNumber_Absolute(ts, v) }, 0},
		)
	}
	for _, c := range []struct{ re, im float64 }{
		{1e308, 1e308}, {math.MaxFloat64, 0}, {3e-320, 4e-320}, {math.Inf(-1), Py_NAN}, {Py_NAN, 1},
	} {
		v := PyComplex_FromDoubles(c.re, c.im)
		cases = append(cases, fcCase{fmt.Sprintf("abs(complex(%s, %s))", fcPyFloat(c.re), fcPyFloat(c.im)),
			func() Value { return PyNumber_Absolute(ts, v) }, 0})
	}
	fcDiff(t, ts, cases)
}

func TestComplexPow(t *testing.T) {
	libmDarwinOnly(t)
	ts := newTestThreadState(t)
	bases := []struct{ re, im float64 }{
		{0, 0}, {0, 1}, {1, 1}, {1, 2}, {-1.5, 0.5}, {3, -4}, {0.5, 0}, {-2, 0}, {1e300, 1e300}, {1e-200, 1e-200},
		{math.Inf(1), 0}, {Py_NAN, 0},
	}
	exps := []fcValue{
		{"0", MakeInt(0)}, {"1", MakeInt(1)}, {"2", MakeInt(2)}, {"3", MakeInt(3)}, {"-1", MakeInt(-1)},
		{"-2", MakeInt(-2)}, {"100", MakeInt(100)}, {"-100", MakeInt(-100)}, {"101", MakeInt(101)},
		{"2.0", PyFloat_FromDouble(2)}, {"-3.0", PyFloat_FromDouble(-3)}, {"0.5", PyFloat_FromDouble(0.5)},
		{"-0.5", PyFloat_FromDouble(-0.5)}, {"1j", PyComplex_FromDoubles(0, 1)},
		{"complex(2, 0)", PyComplex_FromDoubles(2, 0)}, {"complex(1, 1)", PyComplex_FromDoubles(1, 1)},
		{"complex(-2, 0.5)", PyComplex_FromDoubles(-2, 0.5)}, {"complex(0, -0.0)", PyComplex_FromDoubles(0, math.Copysign(0, -1))},
	}
	var cases []fcCase
	for _, b := range bases {
		v := PyComplex_FromDoubles(b.re, b.im)
		py := fmt.Sprintf("complex(%s, %s)", fcPyFloat(b.re), fcPyFloat(b.im))
		for _, e := range exps {
			w := e.v
			cases = append(cases, fcCase{fmt.Sprintf("(%s) ** (%s)", py, e.py), func() Value { return PyNumber_Power(ts, v, w, Py_None) }, 2})
		}
	}
	j, three := PyComplex_FromDoubles(0, 1), MakeInt(3)
	two := MakeInt(2)
	cases = append(cases,
		fcCase{"pow(1j, 2, 3)", func() Value { return PyNumber_Power(ts, j, two, three) }, 0},
		fcCase{"pow(2, 1j, 3)", func() Value { return PyNumber_Power(ts, two, j, three) }, 0},
		fcCase{"(-8.0) ** (1/3)", func() Value {
			return PyNumber_Power(ts, PyFloat_FromDouble(-8), PyFloat_FromDouble(1.0/3), Py_None)
		}, 2},
		fcCase{"(-1.0) ** 0.5", func() Value { return PyNumber_Power(ts, PyFloat_FromDouble(-1), PyFloat_FromDouble(0.5), Py_None) }, 2},
		fcCase{"2 ** 1j", func() Value { return PyNumber_Power(ts, two, j, Py_None) }, 2},
		fcCase{"2.5 ** 1j", func() Value { return PyNumber_Power(ts, PyFloat_FromDouble(2.5), j, Py_None) }, 2},
	)
	fcDiff(t, ts, cases)
}

func TestComplexCompare(t *testing.T) {
	ts := newTestThreadState(t)
	complexes := fcComplexes()
	ops := []struct {
		op string
		id int
	}{{"==", Py_EQ}, {"!=", Py_NE}, {"<", Py_LT}}
	odd, _ := PyLong_FromString(ts, "9007199254740993", 10)
	odd = mustOK(t, ts, odd)
	others := append(fcComplexes(),
		fcValue{"1", MakeInt(1)}, fcValue{"0", MakeInt(0)}, fcValue{"1.0", PyFloat_FromDouble(1)},
		fcValue{"float('nan')", PyFloat_FromDouble(Py_NAN)}, fcValue{"2**53+1", odd},
		fcValue{"None", Py_None}, fcValue{"'a'", PyUnicode_FromString("a")}, fcValue{"True", Py_True},
	)
	complexes = append(complexes,
		fcValue{"complex(1, 0)", PyComplex_FromDoubles(1, 0)},
		fcValue{"complex(2**53, 0)", PyComplex_FromDoubles(1<<53, 0)},
		fcValue{"complex(-0.0, 0)", PyComplex_FromDoubles(math.Copysign(0, -1), 0)},
	)
	var cases []fcCase
	for _, x := range complexes {
		for _, y := range others {
			for _, op := range ops {
				v, w, id := x.v, y.v, op.id
				cases = append(cases, fcCase{fmt.Sprintf("(%s) %s (%s)", x.py, op.op, y.py),
					func() Value { return PyObject_RichCompare(ts, v, w, id) }, 0})
				cases = append(cases, fcCase{fmt.Sprintf("(%s) %s (%s)", y.py, op.op, x.py),
					func() Value { return PyObject_RichCompare(ts, w, v, id) }, 0})
			}
		}
	}
	fcDiff(t, ts, cases)
}

func TestComplexMethods(t *testing.T) {
	ts := newTestThreadState(t)
	var cases []fcCase
	for _, x := range fcComplexes() {
		v := x.v
		for _, m := range []string{"conjugate", "__getnewargs__", "__complex__", "__bool__", "__neg__", "__pos__", "__abs__", "__repr__"} {
			cases = append(cases, fcCase{fmt.Sprintf("(%s).%s()", x.py, m), func() Value { return fcCall(ts, v, m) }, 0})
		}
		cases = append(cases,
			fcCase{fmt.Sprintf("(%s).real", x.py), func() Value { return fcGet(ts, v, "real") }, 0},
			fcCase{fmt.Sprintf("(%s).imag", x.py), func() Value { return fcGet(ts, v, "imag") }, 0},
		)
		c := PyComplex_AsCComplex(ts, v)
		if !math.IsNaN(c.real) && !math.IsNaN(c.imag) {
			// hash() of a NaN depends on the object's identity.
			cases = append(cases, fcCase{fmt.Sprintf("hash(%s)", x.py), func() Value { return fcHash(ts, v) }, 0})
		}
	}
	for _, c := range []struct{ re, im float64 }{{-1, 0}, {0, -1}, {math.Inf(1), 0}, {0, math.Inf(-1)}, {1.5, -2.5}, {2, 3}} {
		v := PyComplex_FromDoubles(c.re, c.im)
		cases = append(cases, fcCase{fmt.Sprintf("hash(complex(%s, %s))", fcPyFloat(c.re), fcPyFloat(c.im)),
			func() Value { return fcHash(ts, v) }, 0})
	}
	j := PyComplex_FromDoubles(0, 1)
	cases = append(cases, fcCase{"(1j).conjugate(1)", func() Value { return fcCall(ts, j, "conjugate", MakeInt(1)) }, 0})
	fcDiff(t, ts, cases)
}

// TestComplexCFunctions checks the _Py_c_* functions on values that Python
// code cannot pass them, and their errno results.
func TestComplexCFunctions(t *testing.T) {
	type c = Py_complex
	eq := func(a, b float64) bool {
		return a == b && math.Signbit(a) == math.Signbit(b) || math.IsNaN(a) && math.IsNaN(b)
	}
	tests := []struct {
		name  string
		got   Py_complex
		errno int
		want  Py_complex
		werr  int
	}{}
	add := func(name string, got Py_complex, errno int, want Py_complex, werr int) {
		tests = append(tests, struct {
			name  string
			got   Py_complex
			errno int
			want  Py_complex
			werr  int
		}{name, got, errno, want, werr})
	}
	r, e := _Py_c_quot(c{1, 1}, c{0, 0})
	add("c_quot by 0", r, e, c{0, 0}, EDOM)
	r, e = _Py_c_quot(c{math.Inf(1), 0}, c{1, 1})
	add("c_quot inf", r, e, c{math.Inf(1), math.Inf(-1)}, 0)
	r, e = _Py_c_quot(c{1, 1}, c{math.Inf(1), Py_NAN})
	add("c_quot by inf", r, e, c{0, 0}, 0)
	r, e = _Py_rc_quot(1, c{0, 0})
	add("rc_quot by 0", r, e, c{0, 0}, EDOM)
	r, e = _Py_cr_quot(c{1, 1}, 0)
	add("cr_quot by 0", r, e, c{0, 0}, EDOM)
	r, e = _Py_c_pow(c{0, 0}, c{-1, 0})
	add("c_pow 0**-1", r, e, c{0, 0}, EDOM)
	r, e = _Py_c_pow(c{0, 0}, c{1, 1})
	add("c_pow 0**complex", r, e, c{0, 0}, EDOM)
	r, e = _Py_c_pow(c{1e300, 1e300}, c{2.5, 0})
	add("c_pow overflow", r, e, c{math.Inf(-1), math.Inf(1)}, ERANGE)
	add("c_prod inf*nan", _Py_c_prod(c{math.Inf(1), 0}, c{Py_NAN, Py_NAN}), 0, c{Py_NAN, Py_NAN}, 0)
	add("c_prod inf recovery", _Py_c_prod(c{math.Inf(1), math.Inf(1)}, c{1, 0}), 0, c{math.Inf(1), math.Inf(1)}, 0)
	r, e = c_powi(c{0, 1}, 3)
	add("c_powi", r, e, c{math.Copysign(0, -1), -1}, 0)
	r, e = c_powi(c{0, 2}, -2)
	add("c_powi negative", r, e, c{-0.25, math.Copysign(0, -1)}, 0)
	r, e = c_powi(c{0, 0}, -1)
	add("c_powi 0**-1", r, e, c{0, 0}, EDOM)
	for _, tt := range tests {
		if !eq(tt.got.real, tt.want.real) || !eq(tt.got.imag, tt.want.imag) || tt.errno != tt.werr {
			t.Errorf("%s = %v, errno %d, want %v, errno %d", tt.name, tt.got, tt.errno, tt.want, tt.werr)
		}
	}
	if a, e := _Py_c_abs(c{1.5e308, 1.5e308}); !math.IsInf(a, 1) || e != ERANGE {
		t.Errorf("_Py_c_abs(1.5e308+1.5e308j) = %v, errno %d", a, e)
	}
	if a, e := _Py_c_abs(c{math.Inf(1), Py_NAN}); !math.IsInf(a, 1) || e != 0 {
		t.Errorf("_Py_c_abs(inf+nanj) = %v, errno %d", a, e)
	}
	if a, e := _Py_c_abs(c{Py_NAN, 1}); !math.IsNaN(a) || e != 0 {
		t.Errorf("_Py_c_abs(nan+1j) = %v, errno %d", a, e)
	}
}
