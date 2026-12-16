package vm

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The tests of cmathmodule.go. TestCmathTestCases runs the test data of
// CPython's Lib/test/mathdata/cmath_testcases.txt as test_cmath.py's
// test_specific_values does. TestCmathDifferential runs Python programs in
// orochi and in CPython 3.14 and compares what they print.

// cmathTestCase is one line of cmath_testcases.txt.
type cmathTestCase struct {
	id, fn         string
	ar, ai, er, ei float64
	flags          []string
}

// parseCmathTestFile parses fname as test_math.py's parse_testfile does:
// lines that start with -- and blank lines are ignored, and every other
// line is "id fn arg_real arg_imag -> exp_real exp_imag [flag]*".
func parseCmathTestFile(t *testing.T, fname string) []cmathTestCase {
	t.Helper()
	data, err := os.ReadFile(fname)
	if err != nil {
		t.Fatal(err)
	}
	var cases []cmathTestCase
	for lineno, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "--") || strings.TrimSpace(line) == "" {
			continue
		}
		lhs, rhs, ok := strings.Cut(line, "->")
		if !ok {
			t.Fatalf("line %d has no ->: %q", lineno+1, line)
		}
		l := strings.Fields(lhs)
		r := strings.Fields(rhs)
		if len(l) != 4 || len(r) < 2 {
			t.Fatalf("line %d: %q", lineno+1, line)
		}
		floats := make([]float64, 4)
		for i, s := range []string{l[2], l[3], r[0], r[1]} {
			v, err := strconv.ParseFloat(s, 64)
			if err != nil {
				t.Fatalf("line %d, %q: %v", lineno+1, s, err)
			}
			if math.IsNaN(v) {
				v = Py_NAN // Python float('nan'), where Go's NaN has a payload
			}
			floats[i] = v
		}
		cases = append(cases, cmathTestCase{
			id: l[0], fn: l[1],
			ar: floats[0], ai: floats[1], er: floats[2], ei: floats[3],
			flags: r[2:],
		})
	}
	return cases
}

// cmathEnv calls the cmath module's functions through the C API.
type cmathEnv struct {
	t   *testing.T
	ts  *ThreadState
	mod Value
	fns map[string]Value
}

func newCmathEnv(t *testing.T) *cmathEnv {
	ts := newTestThreadState(t)
	return &cmathEnv{t: t, ts: ts, mod: mustOK(t, ts, PyInit_cmath(ts)), fns: map[string]Value{}}
}

// call calls cmath.name on the arguments and returns its result, or the
// name of the exception it raises.
func (e *cmathEnv) call(name string, args ...Value) (Value, string) {
	f, ok := e.fns[name]
	if !ok {
		f = mustOK(e.t, e.ts, PyObject_GetAttrString(e.ts, e.mod, name))
		e.fns[name] = f
	}
	v := PyObject_Vectorcall(e.ts, f, args, nil)
	if v.IsNULL() {
		exc := PyErr_GetRaisedException(e.ts)
		if exc.IsNULL() {
			e.t.Fatalf("cmath.%s: NULL without an exception", name)
		}
		return NULL, Py_TYPE(exc).TpName
	}
	return v, ""
}

// callCase calls the function of c on its input and returns the real and
// imaginary parts of its result as test_cmath.py's wrappers give them:
// rect gets the two parts as separate floats, and polar's tuple becomes a
// complex number. The string is the exception the function raises.
func (e *cmathEnv) callCase(c cmathTestCase) (float64, float64, string) {
	var v Value
	var exc string
	if c.fn == "rect" {
		v, exc = e.call(c.fn, PyFloat_FromDouble(c.ar), PyFloat_FromDouble(c.ai))
	} else {
		v, exc = e.call(c.fn, PyComplex_FromDoubles(c.ar, c.ai))
	}
	if exc != "" {
		return 0, 0, exc
	}
	if c.fn == "polar" {
		if !PyTuple_CheckExact(v) || len(asTuple(v).ObItem) != 2 {
			e.t.Fatalf("cmath.%s returned a %s, not a pair", c.fn, Py_TYPE(v).TpName)
		}
		items := asTuple(v).ObItem
		if !PyFloat_CheckExact(items[0]) || !PyFloat_CheckExact(items[1]) {
			e.t.Fatalf("cmath.%s returned non-float items", c.fn)
		}
		return PyFloat_AS_DOUBLE(items[0]), PyFloat_AS_DOUBLE(items[1]), ""
	}
	if !PyComplex_CheckExact(v) {
		e.t.Fatalf("cmath.%s returned a %s, not a complex", c.fn, Py_TYPE(v).TpName)
	}
	z := asComplex(v).cval
	return z.real, z.imag, ""
}

func cmathHasFlag(flags []string, flag string) bool {
	for _, f := range flags {
		if f == flag {
			return true
		}
	}
	return false
}

// cmathAlmostEqual is test_cmath.py's rAssertAlmostEqual with its default
// rel_err of 2e-15: "" when actual is close enough to expected, else a
// failure message. The default abs_err is 5e-323; the real part of log and
// log10 gets 2e-15 there, as in test_specific_values.
func cmathAlmostEqual(expected, actual, absErr float64) string {
	const relErr = 2e-15
	if math.IsNaN(expected) {
		if math.IsNaN(actual) {
			return ""
		}
		return fmt.Sprintf("%v should be nan", actual)
	}
	if math.IsInf(expected, 0) {
		if expected == actual {
			return ""
		}
		return fmt.Sprintf("finite result where infinity expected: expected %v, got %v", expected, actual)
	}
	if expected == 0 && actual == 0 {
		if math.Copysign(1, expected) != math.Copysign(1, actual) {
			return fmt.Sprintf("zero has wrong sign: expected %v, got %v", expected, actual)
		}
	}
	absoluteError := math.Abs(actual - expected)
	if absoluteError <= math.Max(absErr, relErr*math.Abs(expected)) {
		return ""
	}
	return fmt.Sprintf("%v and %v are not sufficiently close", expected, actual)
}

// TestCmathTestCases runs every case of CPython's cmath_testcases.txt and
// checks it as CPython's test_specific_values does: divide-by-zero and
// invalid become ValueError, overflow becomes OverflowError, the
// ignore-real-sign and ignore-imag-sign flags drop the sign of that part,
// and finite parts are close with the same relative and absolute errors.
func TestCmathTestCases(t *testing.T) {
	cases := parseCmathTestFile(t, filepath.Join("..", "..", "third_party", "cpython-src", "Lib", "test", "mathdata", "cmath_testcases.txt"))
	if len(cases) < 1000 {
		t.Fatalf("%d cases in cmath_testcases.txt", len(cases))
	}
	e := newCmathEnv(t)
	failed := 0
	for _, c := range cases {
		fail := func(format string, args ...any) {
			if failed++; failed <= 40 {
				args = append([]any{c.id, c.fn, c.ar, c.ai}, args...)
				t.Errorf("%s: %s(complex(%v, %v)): "+format, args...)
			}
		}
		if cmathHasFlag(c.flags, "divide-by-zero") || cmathHasFlag(c.flags, "invalid") {
			_, _, exc := e.callCase(c)
			if exc == "ValueError" {
				continue
			}
			if exc == "" {
				fail("ValueError not raised")
			} else {
				fail("ValueError not raised; got %s", exc)
			}
			continue
		}
		if cmathHasFlag(c.flags, "overflow") {
			_, _, exc := e.callCase(c)
			if exc == "OverflowError" {
				continue
			}
			if exc == "" {
				fail("OverflowError not raised")
			} else {
				fail("OverflowError not raised; got %s", exc)
			}
			continue
		}

		are, aim, exc := e.callCase(c)
		if exc != "" {
			fail("unexpected %s", exc)
			continue
		}
		er, ei := c.er, c.ei
		if cmathHasFlag(c.flags, "ignore-real-sign") {
			are, er = math.Abs(are), math.Abs(er)
		}
		if cmathHasFlag(c.flags, "ignore-imag-sign") {
			aim, ei = math.Abs(aim), math.Abs(ei)
		}
		realAbsErr := 5e-323
		if c.fn == "log" || c.fn == "log10" {
			realAbsErr = 2e-15
		}
		if msg := cmathAlmostEqual(er, are, realAbsErr); msg != "" {
			fail("real part: %s (expected %v, got %v)", msg, er, are)
		}
		if msg := cmathAlmostEqual(ei, aim, 5e-323); msg != "" {
			fail("imaginary part: %s (expected %v, got %v)", msg, ei, aim)
		}
	}
	if failed > 40 {
		t.Errorf("%d cases failed", failed)
	}
	t.Logf("%d cases", len(cases))
}

// cmathDiffException permits one output line of TestCmathDifferential to
// differ from CPython's, for the libm reason named; ulps is the largest
// permitted difference of each finite result component. These exceptions
// exist only because orochi's libm.go rounds correctly where macOS's
// arm64 libm (whose results CPython returns) does not; every entry must
// say which libm function causes the difference. The test fails when an
// entry is not needed, so the list stays minimal.
type cmathDiffException struct {
	reason string
	ulps   int
}

var cmathDifferentialExceptions = map[string]cmathDiffException{}

// cmathDifferentialProgram prints the repr and an exact, sign-of-NaN-aware
// encoding of the results of cmath's functions over a grid of special and
// ordinary values, the conversion and argument errors, the keywords of
// isclose, the constants and the docstrings. Every line starts with a
// stable identifier.
const cmathDifferentialProgram = `import cmath, math
INF = math.inf
NAN = math.nan

def encf(x):
    if x != x:
        return '-nan' if math.copysign(1.0, x) < 0 else 'nan'
    return x.hex()

def enc(v):
    if type(v) is float:
        return 'F:' + encf(v)
    if type(v) is complex:
        return 'C:' + encf(v.real) + '|' + encf(v.imag)
    if type(v) is tuple:
        return 'T:' + '|'.join(enc(x) for x in v)
    if type(v) is bool:
        return 'B:' + repr(v)
    return 'O:' + type(v).__name__ + ':' + repr(v)

def r(label, f):
    try:
        v = f()
    except Exception as e:
        print(label + '\tX\t' + type(e).__name__ + ': ' + str(e))
    else:
        print(label + '\tR\t' + repr(v) + '\t' + enc(v))

VALUES = [0.0, -0.0, INF, -INF, NAN, -NAN, 5e-324, -5e-324,
          1e-300, -1e-300,
          1.015625*2.0**1023, -(1.015625*2.0**1023),
          0.25, -0.25]
UNARY = ['acos', 'acosh', 'asin', 'asinh', 'atan', 'atanh', 'cos', 'cosh',
         'exp', 'log', 'log10', 'sin', 'sinh', 'sqrt', 'tan', 'tanh',
         'phase', 'polar']
for name in UNARY:
    f = getattr(cmath, name)
    for i, x in enumerate(VALUES):
        for j, y in enumerate(VALUES):
            z = complex(x, y)
            r(name + '_' + str(i) + '_' + str(j), lambda f=f, z=z: f(z))

RVALUES = [0.0, -0.0, 1.0, -1.0, 0.5, INF, -INF, NAN, 1e300, 1e-300,
           1.7976931348623157e308]
PVALUES = [0.0, -0.0, cmath.pi/2, -cmath.pi/2, cmath.pi, -cmath.pi, 0.5,
           INF, -INF, NAN, 1e300, 1e-300]
for i, x in enumerate(RVALUES):
    for j, y in enumerate(PVALUES):
        r('rect_' + str(i) + '_' + str(j), lambda x=x, y=y: cmath.rect(x, y))

ZVALUES = [complex(0.0, 0.0), complex(0.0, -0.0), complex(-0.0, 0.0),
           complex(-0.0, -0.0), complex(1.0, 0.0), complex(-1.0, 0.0),
           complex(-1.0, -0.0), complex(2.3, -0.5), complex(-2.3, 0.5),
           complex(INF, 1.0), complex(-INF, -1.0), complex(NAN, 1.0),
           complex(1.0, NAN), complex(1e300, -1e-300)]
BASES = [2.0, 10.0, 0.5, 1.0, -1.0, 0.0, -0.0, INF, NAN,
         complex(1.0, 1.0), complex(-1.0, 0.0), complex(-1.0, -0.0),
         complex(0.0, 1.0), complex(0.0, -1.0), 5e-324, 1e300]
for i, z in enumerate(ZVALUES):
    for j, base in enumerate(BASES):
        r('logbase_' + str(i) + '_' + str(j), lambda z=z, base=base: cmath.log(z, base))

CLOSE_PAIRS = [(complex(1.0, 1.0), complex(1.0, 1.0)),
               (complex(1.0, 1.0), complex(1.000000000001, 1.0)),
               (complex(1.0, 1.0), complex(1.0, 1.000000000001)),
               (complex(-1.0, 1.0), complex(-1.000000000001, 1.0)),
               (complex(0.001, -0.001), complex(0.001, 0.001)),
               (complex(0.0, 0.001), complex(0.0, 0.0)),
               (complex(INF, 0.0), complex(INF, 0.0)),
               (complex(INF, 0.0), complex(-INF, 0.0)),
               (complex(INF, 0.0), complex(0.0, INF)),
               (complex(NAN, 0.0), complex(NAN, 0.0)),
               (complex(1e300, 1e300), complex(1e300, 1e300)),
               (2, 2.0), (True, 1.0)]
for i, ab in enumerate(CLOSE_PAIRS):
    a, b = ab
    r('isclose_' + str(i), lambda a=a, b=b: cmath.isclose(a, b))
for i, ab in enumerate(CLOSE_PAIRS[:8]):
    a, b = ab
    r('isclose_rel_' + str(i), lambda a=a, b=b: cmath.isclose(a, b, rel_tol=1e-12))
    r('isclose_abs_' + str(i), lambda a=a, b=b: cmath.isclose(a, b, abs_tol=2e-3))
    r('isclose_both_' + str(i), lambda a=a, b=b: cmath.isclose(a, b, rel_tol=0.0, abs_tol=2e-3))

cx_arg = complex(4.419414439, 1.497100113)
flt_arg = -6.131677725
class MyComplex:
    def __init__(self, value): self.value = value
    def __complex__(self): return self.value
class SomeException(Exception): pass
class MyComplexException:
    def __complex__(self): raise SomeException('boom')
class NeitherComplexNorFloat(object): pass
class Index:
    def __int__(self): return 2
    def __index__(self): return 2
class BadIndex:
    def __index__(self): return 2.0
class MyInt:
    def __int__(self): return 2
class FloatAndComplex:
    def __float__(self): return flt_arg
    def __complex__(self): return cx_arg
class JustFloat:
    def __float__(self): return flt_arg
class BadFloat:
    def __float__(self): return 'not a float'
class FloatException:
    def __float__(self): raise SomeException('float boom')
CONVERSIONS = [('complexmethod', MyComplex(cx_arg)),
               ('floatandcomplex', FloatAndComplex()), ('justfloat', JustFloat()),
               ('index', Index()), ('badindex', BadIndex()), ('neither', NeitherComplexNorFloat()),
               ('myint', MyInt()), ('badcomplex', MyComplex('not complex')),
               ('complexraises', MyComplexException()), ('badfloat', BadFloat()),
               ('floatraises', FloatException()), ('string', '1j'), ('none', None)]
for name in ['acos', 'exp', 'sqrt', 'tanh', 'phase', 'polar', 'isfinite', 'isinf', 'isnan']:
    f = getattr(cmath, name)
    for cname, obj in CONVERSIONS:
        r('convert_' + name + '_' + cname, lambda f=f, obj=obj: f(obj))

for name in UNARY:
    f = getattr(cmath, name)
    r('args_' + name + '_none', lambda f=f: f())
    r('args_' + name + '_two', lambda f=f: f(1, 2))
    r('args_' + name + '_str', lambda f=f: f('1j'))
r('args_log_none', lambda: cmath.log())
r('args_log_three', lambda: cmath.log(1, 2, 3))
r('args_log_kw', lambda: cmath.log(1, base=2))
r('args_log_badbase', lambda: cmath.log(1, 'x'))
r('args_rect_none', lambda: cmath.rect())
r('args_rect_one', lambda: cmath.rect(1))
r('args_rect_three', lambda: cmath.rect(1, 2, 3))
r('args_rect_kw', lambda: cmath.rect(1, phi=2))
r('args_rect_str', lambda: cmath.rect('1', 2))
r('args_rect_complex', lambda: cmath.rect(1+0j, 2))
r('args_rect_complexmethod', lambda: cmath.rect(MyComplex(cx_arg), 0.0))
r('args_rect_conversions', lambda: cmath.rect(JustFloat(), Index()))
r('args_isclose_none', lambda: cmath.isclose())
r('args_isclose_one', lambda: cmath.isclose(1))
r('args_isclose_threepos', lambda: cmath.isclose(1, 1, 0.1))
r('args_isclose_unknownkw', lambda: cmath.isclose(1, 1, tolerance=0.1))
r('args_isclose_dupkw', lambda: cmath.isclose(1, 1, rel_tol=0.1, **{'rel_tol': 0.2}))
r('args_isclose_badcomplex', lambda: cmath.isclose('1j', 1))
r('args_isclose_relbadcomplex', lambda: cmath.isclose(1j, 1j, rel_tol=1j))
r('args_isclose_absbadcomplex', lambda: cmath.isclose(1j, 1j, abs_tol=1j))
r('args_isclose_relstr', lambda: cmath.isclose(1j, 1j, rel_tol='x'))
r('args_isclose_relnegative', lambda: cmath.isclose(1, 1, rel_tol=-1e-9))
r('args_isclose_absnegative', lambda: cmath.isclose(1, 1, abs_tol=-1e-9))
r('args_isclose_bothnegative', lambda: cmath.isclose(1, 1, rel_tol=-1e-9, abs_tol=-1e-9))
r('args_isclose_tolfloat', lambda: cmath.isclose(1, 1, rel_tol=JustFloat(), abs_tol=Index()))
r('args_isclose_tolinfnan', lambda: cmath.isclose(1, 1, rel_tol=INF, abs_tol=NAN))
r('args_isclose_tolnan', lambda: cmath.isclose(1, 1, rel_tol=NAN, abs_tol=NAN))

print('module_doc\t' + repr(cmath.__doc__))
print('module_names\t' + repr([k for k in sorted(dir(cmath)) if not k.startswith('__')]))
for k in ['pi', 'e', 'tau', 'inf', 'infj', 'nan', 'nanj']:
    v = getattr(cmath, k)
    print('constant_' + k + '\t' + repr(v) + '\t' + enc(v))
for k in ['acos', 'acosh', 'asin', 'asinh', 'atan', 'atanh', 'cos', 'cosh',
          'exp', 'isclose', 'isfinite', 'isinf', 'isnan', 'log', 'log10',
          'phase', 'polar', 'rect', 'sin', 'sinh', 'sqrt', 'tan', 'tanh']:
    f = getattr(cmath, k)
    print('doc_' + k + '\t' + repr(f.__doc__) + '\t' + repr(f.__text_signature__) + '\t' + f.__name__ + '\t' + repr(f))
`

// cmathLineID is the identifier of an output line of
// cmathDifferentialProgram.
func cmathLineID(line string) string {
	id, _, _ := strings.Cut(line, "\t")
	return id
}

// cmathParseEncodedFloat parses encf's output: a NaN with its sign, an
// infinity, or the exact hexadecimal representation of a float.
func cmathParseEncodedFloat(s string) (float64, bool) {
	s = strings.TrimPrefix(s, "F:")
	switch s {
	case "nan":
		return math.Float64frombits(0x7ff8000000000000), true
	case "-nan":
		return math.Float64frombits(0xfff8000000000000), true
	}
	v, err := strconv.ParseFloat(s, 64)
	return v, err == nil
}

// cmathEncodedULPs returns the components of enc's output, or false when
// it is not the encoding of a float, complex or tuple of floats.
func cmathEncodedULPs(s string) ([]float64, bool) {
	kind, rest, ok := strings.Cut(s, ":")
	if !ok || (kind != "F" && kind != "C" && kind != "T") {
		return nil, false
	}
	var fields []string
	if kind == "F" {
		fields = []string{s}
	} else {
		fields = strings.Split(rest, "|")
	}
	vals := make([]float64, 0, len(fields))
	for _, f := range fields {
		v, ok := cmathParseEncodedFloat(f)
		if !ok {
			return nil, false
		}
		vals = append(vals, v)
	}
	return vals, true
}

// cmathFloatsNear reports whether got and want are the same special value
// or finite floats of the same sign at most ulps units in the last place
// apart. Zeros differ when their signs differ.
func cmathFloatsNear(got, want float64, ulps int) bool {
	gb, wb := math.Float64bits(got), math.Float64bits(want)
	if gb == wb {
		return true
	}
	if math.IsNaN(got) || math.IsNaN(want) || math.IsInf(got, 0) || math.IsInf(want, 0) ||
		got == 0 || want == 0 || math.Signbit(got) != math.Signbit(want) {
		return false
	}
	d := int(gb&^(1<<63)) - int(wb&^(1<<63))
	if d < 0 {
		d = -d
	}
	return d <= ulps
}

// cmathNearLine reports whether two lines that differ only in the results
// of libm are close enough for a listed exception. They must be successful
// results of the same shape, with every float component special-identical
// or within the entry's ulp tolerance; exception text, types, booleans and
// object representations never have a tolerance.
func cmathNearLine(got, want string, ulps int) bool {
	g := strings.Split(got, "\t")
	w := strings.Split(want, "\t")
	if len(g) != 4 || len(w) != 4 || g[0] != w[0] || g[1] != "R" || w[1] != "R" {
		return false
	}
	gv, gok := cmathEncodedULPs(g[3])
	wv, wok := cmathEncodedULPs(w[3])
	if !gok || !wok || len(gv) != len(wv) {
		return false
	}
	// The type tags of the encoded values must be the same.
	if strings.HasPrefix(g[3], "F:") != strings.HasPrefix(w[3], "F:") ||
		strings.HasPrefix(g[3], "C:") != strings.HasPrefix(w[3], "C:") ||
		strings.HasPrefix(g[3], "T:") != strings.HasPrefix(w[3], "T:") {
		return false
	}
	for i := range gv {
		if !cmathFloatsNear(gv[i], wv[i], ulps) {
			return false
		}
	}
	return true
}

// checkCmathDifferential runs src in CPython and in orochi and compares
// their output line by line. Lines in cmathDifferentialExceptions may
// differ only within their documented libm tolerance.
func checkCmathDifferential(t *testing.T, src string) {
	t.Helper()
	wantOut, wantErr, wantStatus := runCPythonFull(t, src)
	if wantStatus != 0 {
		t.Fatalf("CPython exited with %d:\n%s", wantStatus, wantErr)
	}
	gotOut, gotErr, gotStatus := runOrochi(src)
	if gotStatus != 0 {
		t.Errorf("orochi exited with %d; stderr:\n%s", gotStatus, gotErr)
	}
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
	}
	got := strings.Split(gotOut, "\n")
	want := strings.Split(wantOut, "\n")
	if len(got) != len(want) {
		t.Errorf("%d lines, want %d:\n%s", len(got), len(want), lineDiff(gotOut, wantOut))
		return
	}
	used := map[string]bool{}
	failed, near := 0, 0
	for i := range want {
		if got[i] == want[i] {
			continue
		}
		id := cmathLineID(want[i])
		exc, ok := cmathDifferentialExceptions[id]
		if ok {
			ulps := exc.ulps
			if ulps == 0 {
				ulps = 1
			}
			if cmathNearLine(got[i], want[i], ulps) {
				used[id] = true
				near++
				continue
			}
		}
		if failed++; failed <= 40 {
			t.Errorf("line %d (%s):\n got: %s\nwant: %s", i+1, id, got[i], want[i])
		}
	}
	if failed > 40 {
		t.Errorf("%d of %d lines differ", failed, len(want))
	}
	for id, exc := range cmathDifferentialExceptions {
		if !used[id] {
			t.Errorf("%s no longer differs from CPython; remove its exception (%s)", id, exc.reason)
		}
	}
	t.Logf("%d lines, %d documented libm differences", len(want), near)
}

// TestCmathDifferential compares cmath's observable behavior with
// CPython's: numerical results (reprs, signs of zeros and NaNs), argument
// conversion and errors, keywords, constants and documentation.
func TestCmathDifferential(t *testing.T) {
	libmDarwinOnly(t)
	checkCmathDifferential(t, cmathDifferentialProgram)
}

// TestCmathInittab checks that the module is in the table of built-in
// modules, which its init function adds it to.
func TestCmathInittab(t *testing.T) {
	for _, e := range PyImport_Inittab {
		if e.name == "cmath" && e.initfunc != nil {
			return
		}
	}
	t.Error("cmath is not in PyImport_Inittab")
}
