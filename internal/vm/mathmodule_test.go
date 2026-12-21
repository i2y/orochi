package vm

import (
	"bufio"
	"bytes"
	"fmt"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/cpytest"
)

// The tests of mathmodule.go and of the functions it added to libm.go.
// Most are differential: a Python program that uses the math module runs
// in CPython 3.14 and in a orochi interpreter whose sys.modules has the
// module (runMathProgram), and they must print the same. A line that
// starts with a number n other than 0 holds a result of the platform's
// libm, which orochi rounds correctly and macOS's libm may not: its
// floats may differ from CPython's by n units in the last place.

// mathPrelude defines r(tol, f), which prints tol and the outcome of f():
// the repr of its result (with the sign of a NaN), or the type and message
// of the exception it raises.
const mathPrelude = `import math
INF = math.inf
NAN = math.nan
def show(v):
    if type(v) is float:
        if v != v:
            return '-nan' if math.copysign(1.0, v) < 0 else 'nan'
        return repr(v)
    if type(v) is tuple:
        return '(' + ', '.join([show(x) for x in v]) + ')'
    if type(v) is int or type(v) is bool:
        return repr(v)
    return type(v).__name__ + ' ' + repr(v)
def r(tol, f):
    try:
        v = f()
    except Exception as e:
        print(tol, type(e).__name__ + ': ' + str(e))
        return
    print(tol, show(v))
class F(float): pass
class N(int): pass
`

// mathTolerances are the ulps by which orochi's results of each libm
// function may differ from CPython's on macOS, where macOS's libm is not
// correctly rounded: the largest differences measured on random arguments
// (TestMathLibmRates; see libm.go), a little more for erf and erfc, whose
// largest errors on macOS were 3 and 6 ulps on other samples. lgamma's
// differences come from 1 ulp of sin or cos and grow without bound near
// its zeros, where the result cancels.
var mathTolerances = map[string]int{
	"acos": 1, "acosh": 1, "asin": 1, "asinh": 1, "atan": 1, "atan2": 1,
	"atanh": 1, "cbrt": 1, "cos": 1, "cosh": 1, "erf": 3, "erfc": 6,
	"exp": 1, "exp2": 1, "expm1": 1, "gamma": 3, "lgamma": 16, "log": 1,
	"log10": 1, "log1p": 1, "log2": 1, "pow": 1, "sin": 1, "sinh": 1,
	"tan": 2, "tanh": 1,
}

// mathTolerancesPy is mathTolerances as a Python dict named TOL.
func mathTolerancesPy() string {
	var names []string
	for name := range mathTolerances {
		names = append(names, name)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString("TOL = {")
	for _, name := range names {
		fmt.Fprintf(&b, "%q: %d, ", name, mathTolerances[name])
	}
	b.WriteString("}\n")
	return b.String()
}

// runMathProgram runs src in the __main__ module of a new interpreter
// whose sys.modules has math, and returns what it wrote to the standard
// output and error. A panic of the interpreter fails the test.
func runMathProgram(t *testing.T, src string) (string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	var failure string
	func() {
		defer func() {
			if r := recover(); r != nil {
				failure = fmt.Sprintf("panic: %v\n%s", r, debug.Stack())
			}
		}()
		var config PyConfig
		PyConfig_InitIsolatedConfig(&config)
		config.Stdin = strings.NewReader("")
		config.Stdout = &stdout
		config.Stderr = &stderr
		config.WriteBytecode = 0
		ts, status := Py_InitializeFromConfig(&config)
		if _PyStatus_EXCEPTION(status) {
			failure = fmt.Sprintf("start-up: %s: %s\n%s", status.Func, status.ErrMsg, stderr.String())
			return
		}
		mod := PyInit_math(ts)
		if mod.IsNULL() || _PyImport_SetModuleString(ts, "math", mod) < 0 {
			failure = "module math: " + formatExceptionForPanic(ts)
			return
		}
		PyRun_SimpleStringFlags(ts, []byte(src), nil)
		Py_FinalizeEx(ts)
	}()
	if failure != "" {
		t.Fatalf("%s\nstdout:\n%s\nstderr:\n%s", failure, stdout.String(), stderr.String())
	}
	return stdout.String(), stderr.String()
}

// checkMathProgram runs mathPrelude and src in CPython and in orochi and
// compares what they print, line by line: a line of r() whose tolerance
// is n may differ in its floats by n ulps.
func checkMathProgram(t *testing.T, src string) {
	t.Helper()
	checkMathProgramOracle(t, src, false)
}

// checkMathProgram315 is checkMathProgram against CPython 3.15.
func checkMathProgram315(t *testing.T, src string) {
	t.Helper()
	checkMathProgramOracle(t, src, true)
}

// checkMathProgramOracle is checkMathProgram against CPython 3.14, or
// against CPython 3.15 when oracle315 is true.
func checkMathProgramOracle(t *testing.T, src string, oracle315 bool) {
	t.Helper()
	src = mathPrelude + mathTolerancesPy() + src
	var wantOut, wantErr string
	var wantStatus int
	if oracle315 {
		wantOut, wantErr, wantStatus = runCPython315Full(t, src)
	} else {
		wantOut, wantErr, wantStatus = runCPythonFull(t, src)
	}
	if wantStatus != 0 {
		t.Fatalf("CPython exited with %d:\n%s", wantStatus, wantErr)
	}
	gotOut, gotErr := runMathProgram(t, src)
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
	}
	got := strings.Split(gotOut, "\n")
	want := strings.Split(wantOut, "\n")
	if len(got) != len(want) {
		t.Errorf("%d lines, want %d:\n%s", len(got), len(want), lineDiff(gotOut, wantOut))
		return
	}
	failed, near := 0, 0
	for i := range want {
		if got[i] == want[i] {
			continue
		}
		tol, rest, _ := strings.Cut(want[i], " ")
		n, err := strconv.Atoi(tol)
		gtol, grest, _ := strings.Cut(got[i], " ")
		if err == nil && n > 0 && gtol == tol && fcNear(grest, rest, n) {
			near++
			continue
		}
		if failed++; failed <= 40 {
			t.Errorf("line %d:\n got: %s\nwant: %s", i+1, got[i], want[i])
		}
	}
	if failed > 40 {
		t.Errorf("%d of %d lines differ", failed, len(want))
	}
	t.Logf("%d lines, %d of them within the tolerance of the platform's libm", len(want), near)
}

// libmDarwinOnly skips the tests whose results are those of the C
// library's libm where it is not Apple's: orochi's libm functions return
// macOS's results on every platform (libm.go), and glibc's and the UCRT's
// differ from them in the last bit of some results, in the signs of NaNs
// and in the errno they set (glibc's cos(inf) sets EDOM, which makes the
// complex ** of CPython raise ZeroDivisionError).
func libmDarwinOnly(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("the results are those of Apple's libm")
	}
}

// TestMathModule checks the module's attributes: its constants, the
// names it defines and their docs.
func TestMathModule(t *testing.T) {
	checkMathProgram315(t, `
print(math.__name__, repr(math.__doc__))
print([k for k in sorted(dir(math)) if not k.startswith('__')])
for k in ['pi', 'e', 'tau', 'inf', 'nan']:
    r(0, lambda: getattr(math, k))
    r(0, lambda: getattr(math, k).hex())
for k in sorted(dir(math)):
    f = getattr(math, k)
    if callable(f):
        print(k, repr(f.__doc__), repr(f.__text_signature__), f.__name__, repr(f))
`)
}

// TestMathInittab checks that the module is in the table of built-in
// modules, which its init function adds it to.
func TestMathInittab(t *testing.T) {
	for _, e := range PyImport_Inittab {
		if e.name == "math" && e.initfunc != nil {
			return
		}
	}
	t.Error("math is not in PyImport_Inittab")
}

// TestMathSpecialValues runs every function of one or two floats on
// zeros, infinities, NaNs, subnormals, huge values, ints (also too large
// for a float) and bools.
func TestMathSpecialValues(t *testing.T) {
	libmDarwinOnly(t)
	checkMathProgram(t, `
EXACT = [0.0, -0.0, INF, -INF, NAN, -NAN]
OTHER = [1.0, -1.0, 0.5, -0.5, 2.0, -2.0, 1.5, -1.5, 5e-324, -5e-324,
         2.2250738585072014e-308, -2.2250738585072014e-308, 1e-310,
         1.7976931348623157e308, -1.7976931348623157e308, 1e-300, -1e-300,
         1e300, 0.1, 30.0, -30.0, 710.0, -745.5, 1e16, -1e22, 3, -3, 0, -7,
         True, False, 10**20, 10**400, -10**400, 2**1024 - 2**970,
         2**1024 - 2**971, 1e-17, 0.75, 27.0, 4.0, 100.0, 171.5, -171.5,
         -0.5000000000000001, 1e-20, -1e-20, 0.9999999999999999,
         1.0000000000000002, 6.0, -6.0, 26.5, 28.0, 2.5e-16, 22.5]
NAMES = ['acos', 'acosh', 'asin', 'asinh', 'atan', 'atanh', 'cbrt', 'ceil',
         'cos', 'cosh', 'degrees', 'erf', 'erfc', 'exp', 'exp2', 'expm1',
         'fabs', 'floor', 'frexp', 'gamma', 'isfinite', 'isinf', 'isnan',
         'lgamma', 'log', 'log10', 'log1p', 'log2', 'modf', 'radians', 'sin',
         'sinh', 'sqrt', 'tan', 'tanh', 'trunc', 'ulp']
for name in NAMES:
    f = getattr(math, name)
    for x in EXACT:
        r(0, lambda: f(x))
    for x in OTHER:
        r(TOL.get(name, 0), lambda: f(x))
PAIRS = [0.0, -0.0, 1.0, -1.0, 2.5, -2.5, 0.5, INF, -INF, NAN, -NAN, 5e-324,
         1e308, -1e308, 3, -2, 1e-310, 7.0, 10**400, True]
for name in ['atan2', 'copysign', 'fmod', 'remainder', 'pow', 'hypot',
             'nextafter', 'isclose', 'log', 'dist']:
    f = getattr(math, name)
    for x in PAIRS:
        for y in PAIRS:
            if name == 'dist':
                r(0, lambda: f([x], [y]))
                r(0, lambda: f((x, 1.0), (0.5, y)))
            else:
                r(TOL.get(name, 0), lambda: f(x, y))
for x in PAIRS + [2.0**-1074, 1.5, 1e-320]:
    for i in [0, 1, -1, 2, 1023, 1024, -1022, -1074, -1075, -1076, 2098,
              10**30, -10**30, True, 2**63, -2**63, 2**64]:
        r(0, lambda: math.ldexp(x, i))
for x in [0.0, -0.0, 1.0, -1.0, 2.0, 0.5, INF, -INF, NAN, -NAN, 5e-324, 1.7976931348623157e308]:
    for y in [0.0, -0.0, 1.0, -1.0, 2.0, INF, -INF, NAN, 5e-324, 1e308]:
        for z in [0.0, -0.0, 1.0, -1.0, INF, -INF, NAN, -NAN, 5e-324]:
            r(0, lambda: math.fma(x, y, z))
`)
}

// TestMathErrors checks the exceptions and their messages: argument
// counts and types, domain and range errors, __index__, __float__ and the
// special methods of trunc, floor and ceil.
func TestMathErrors(t *testing.T) {
	libmDarwinOnly(t)
	// The messages of __index__ and __float__ that return the wrong type
	// are 3.15's (abstract.c names the type).
	checkMathProgram315(t, `
x = -1.1
for f in [math.sqrt, math.log, math.log2, math.log10, math.log1p, math.acosh,
          math.atanh, math.asin, math.acos, math.gamma, math.lgamma]:
    r(0, lambda: f(x))
r(0, lambda: math.log(123, x))
r(0, lambda: math.log(x, 123))
r(0, lambda: math.log(-123))
r(0, lambda: math.log(0))
r(0, lambda: math.log(-10**400))
r(0, lambda: math.log(10**400, 0))
r(0, lambda: math.log(10, 1))
r(0, lambda: math.log(1, 1))
r(0, lambda: math.log2(0))
r(0, lambda: math.log10(-10**400))
r(0, lambda: math.gamma(-123))
r(0, lambda: math.gamma(0.0))
r(0, lambda: math.gamma(-0.0))
r(0, lambda: math.lgamma(-2.0))
r(0, lambda: math.gamma(171.7))
r(0, lambda: math.gamma(-171.7))
r(0, lambda: math.gamma(1e-320))
r(0, lambda: math.atanh(1.0))
r(0, lambda: math.atanh(-1))
r(0, lambda: math.log1p(-1))
r(0, lambda: math.exp(1000))
r(0, lambda: math.exp2(1024))
r(0, lambda: math.expm1(710))
r(0, lambda: math.sinh(711))
r(0, lambda: math.cosh(-711))
r(0, lambda: math.pow(0.0, -1.0))
r(0, lambda: math.pow(-0.0, -3.0))
r(0, lambda: math.pow(-2.0, 0.5))
r(0, lambda: math.pow(10.0, 400.0))
r(0, lambda: math.pow(-10.0, 401.0))
r(0, lambda: math.fmod(INF, 1.0))
r(0, lambda: math.fmod(1.0, 0.0))
r(0, lambda: math.remainder(INF, 1.0))
r(0, lambda: math.remainder(1.0, 0.0))
r(0, lambda: math.atan2(1.0))
r(0, lambda: math.atan2(1.0, 2.0, 3.0))
r(0, lambda: math.atan2('spam', 1.0))
r(0, lambda: math.atan2(1.0, 'spam'))
r(0, lambda: math.exp('spam'))
r(0, lambda: math.erf('spam'))
r(0, lambda: math.sqrt(None))
r(0, lambda: math.sqrt(1j))
r(0, lambda: math.sqrt(10**400))
r(0, lambda: math.sqrt())
r(0, lambda: math.sqrt(1, 2))
r(0, lambda: math.pow(1.0))
r(0, lambda: math.pow(1.0, 2.0, 3.0))
r(0, lambda: math.ldexp(1.0))
r(0, lambda: math.ldexp(1.0, 2.0))
r(0, lambda: math.ldexp('a', 2))
r(0, lambda: math.ldexp(1e308, 10))
r(0, lambda: math.fma(1.0, 2.0))
r(0, lambda: math.fma(1.0, 2.0, 'c'))
r(0, lambda: math.fma(INF, 0.0, 1.0))
r(0, lambda: math.fma(1e308, 10.0, 0.0))
r(0, lambda: math.fma(INF, 1.0, -INF))
r(0, lambda: math.fmod(1.0))
r(0, lambda: math.frexp())
r(0, lambda: math.frexp('a'))
r(0, lambda: math.modf(None))
r(0, lambda: math.log())
r(0, lambda: math.log(1, 2, 3))
r(0, lambda: math.log('a'))
r(0, lambda: math.log(2, 'a'))
r(0, lambda: math.log2('a'))
r(0, lambda: math.hypot('a'))
r(0, lambda: math.hypot(1, 'a'))
r(0, lambda: math.hypot(x=1))
r(0, lambda: math.dist([1], [1, 2]))
r(0, lambda: math.dist(1, 2))
r(0, lambda: math.dist([1], 2))
r(0, lambda: math.dist(['a'], [1]))
r(0, lambda: math.dist([1], ['a']))
r(0, lambda: math.dist([1]))
r(0, lambda: math.dist(p=[1], q=[2]))
r(0, lambda: math.isclose(1))
r(0, lambda: math.isclose(1, 2, 3))
r(0, lambda: math.isclose(1, 1, rel_tol=-1e-100))
r(0, lambda: math.isclose(1, 1, rel_tol=1e-100, abs_tol=-1e10))
r(0, lambda: math.isclose(1, 1, spam=1))
r(0, lambda: math.isclose(a=1, b=1.0000000001))
r(0, lambda: math.isclose(1, 2, abs_tol=1))
r(0, lambda: math.isclose(1, 1.1, rel_tol=0.1))
r(0, lambda: math.isclose(1, 1.1, 0.1))
r(0, lambda: math.isclose('a', 1))
r(0, lambda: math.isclose(1, 1, rel_tol='a'))
r(0, lambda: math.isclose(1, 1, abs_tol='a'))
r(0, lambda: math.isclose(INF, INF))
r(0, lambda: math.isclose(INF, -INF))
r(0, lambda: math.isclose(NAN, NAN))
r(0, lambda: math.isclose(INF, 1e308, rel_tol=INF))
r(0, lambda: math.prod())
r(0, lambda: math.prod([1], 2))
r(0, lambda: math.prod([1, 2], start=3))
r(0, lambda: math.prod([1, 2], spam=3))
r(0, lambda: math.prod(1))
r(0, lambda: math.prod(iterable=[1]))
r(0, lambda: math.nextafter(1.0))
r(0, lambda: math.nextafter(1.0, 2.0, 3))
r(0, lambda: math.nextafter(1.0, 2.0, steps=-1))
r(0, lambda: math.nextafter(1.0, 2.0, steps=2.5))
r(0, lambda: math.nextafter(1.0, 2.0, steps='a'))
r(0, lambda: math.nextafter(1.0, 2.0, spam=1))
r(0, lambda: math.nextafter('a', 2.0))
r(0, lambda: math.nextafter(x=1.0, y=2.0))
r(0, lambda: math.ulp('a'))
r(0, lambda: math.factorial(2.5))
r(0, lambda: math.factorial(5.0))
r(0, lambda: math.factorial('5'))
r(0, lambda: math.factorial(-1))
r(0, lambda: math.factorial(-10**100))
r(0, lambda: math.factorial(10**100))
r(0, lambda: math.factorial(2**63))
r(0, lambda: math.isqrt(-1))
r(0, lambda: math.isqrt(-10**100))
r(0, lambda: math.isqrt(2.0))
r(0, lambda: math.isqrt('a'))
r(0, lambda: math.perm())
r(0, lambda: math.perm(1, 2, 3))
r(0, lambda: math.perm(-1, 2))
r(0, lambda: math.perm(1, -2))
r(0, lambda: math.perm(1.0, 2))
r(0, lambda: math.perm(1, 2.0))
r(0, lambda: math.perm(10, 2**63))
r(0, lambda: math.perm(10**30, 2**64))
r(0, lambda: math.perm(-1))
r(0, lambda: math.comb(1))
r(0, lambda: math.comb(-1, 2))
r(0, lambda: math.comb(1, -2))
r(0, lambda: math.comb(1.0, 2))
r(0, lambda: math.comb(1, 'a'))
r(0, lambda: math.comb(10**30, 2**64))
r(0, lambda: math.comb(2**80, 2**70))
r(0, lambda: math.gcd(1.5))
r(0, lambda: math.gcd(1, 2.5))
r(0, lambda: math.gcd(1, 2, 'a'))
r(0, lambda: math.lcm('a'))
r(0, lambda: math.lcm(1, 2.5))
r(0, lambda: math.lcm(0, 2.5))
r(0, lambda: math.trunc())
r(0, lambda: math.trunc('a'))
r(0, lambda: math.trunc(None))
r(0, lambda: math.floor('a'))
r(0, lambda: math.ceil([]))
r(0, lambda: math.floor(INF))
r(0, lambda: math.ceil(-INF))
r(0, lambda: math.trunc(NAN))
r(0, lambda: math.floor(NAN))
r(0, lambda: math.fsum())
r(0, lambda: math.fsum(1))
r(0, lambda: math.fsum(['spam']))
r(0, lambda: math.fsum([1e308, 1e308]))
r(0, lambda: math.fsum([INF, -INF]))
r(0, lambda: math.fsum([10**1000]))
r(0, lambda: math.fsum([1.0, INF]))
r(0, lambda: math.fsum([NAN, 1.0]))
r(0, lambda: math.fsum([INF, NAN, -INF]))
r(0, lambda: math.sumprod())
r(0, lambda: math.sumprod([]))
r(0, lambda: math.sumprod([], [], []))
r(0, lambda: math.sumprod(None, [10]))
r(0, lambda: math.sumprod([10], None))
r(0, lambda: math.sumprod(['x'], [1.0]))
r(0, lambda: math.sumprod([10, 20], [30]))
r(0, lambda: math.sumprod([10], [20, 30]))
r(0, lambda: math.sumprod([10**1000], [1.0]))
r(0, lambda: math.sumprod([1.0], [10**1000]))
r(0, lambda: math.sumprod(['abc', 3], [5, 10]))
r(0, lambda: math.sumprod([5, 10], ['abc', 3]))
r(0, lambda: math.radians())
r(0, lambda: math.degrees('a'))
r(0, lambda: math.isnan('a'))
r(0, lambda: math.isinf(None))
r(0, lambda: math.isfinite(10**400))
r(0, lambda: math.copysign(1.0))
r(0, lambda: math.cbrt(x=1))

def bad_iter():
    yield 1.0
    raise ZeroDivisionError
r(0, lambda: math.fsum(bad_iter()))
def raise_after(n):
    for i in range(n):
        yield i
    raise RuntimeError('after')
r(0, lambda: math.sumprod(range(10), raise_after(5)))
r(0, lambda: math.sumprod(raise_after(5), range(10)))
r(0, lambda: math.prod(raise_after(3)))
r(0, lambda: math.prod(raise_after(3), start=1.0))
r(0, lambda: math.prod(raise_after(3), start='a'))

class I:
    def __init__(self, v): self.v = v
    def __index__(self): return self.v
class BadI:
    def __index__(self): return 'x'
class Fl:
    def __init__(self, v): self.v = v
    def __float__(self): return self.v
class BadFl:
    def __float__(self): raise RuntimeError('float')
class T:
    def __trunc__(self): return 'trunc'
    def __floor__(self): return 'floor'
    def __ceil__(self): return 'ceil'
class BadT:
    def __trunc__(self): raise RuntimeError('trunc')
    def __floor__(self): raise RuntimeError('floor')
    def __ceil__(self): raise RuntimeError('ceil')
class F(float): pass
class N(int): pass
class FT(float):
    def __floor__(self): return 'FT floor'
    def __ceil__(self): return 'FT ceil'
    def __trunc__(self): return 'FT trunc'
for v in [I(5), I(-5), I(10**30), BadI(), Fl(2.5), Fl(-0.0), Fl(10**400), BadFl(),
          T(), BadT(), F(2.5), F(-2.5), N(7), N(-7), FT(1.5), True, False, 2**70,
          -2**70, 'x', None]:
    for name in ['sqrt', 'sin', 'floor', 'ceil', 'trunc', 'factorial', 'isqrt',
                 'exp', 'log', 'log2', 'log10', 'frexp', 'modf', 'gamma', 'fabs',
                 'isnan', 'ulp', 'erf', 'degrees']:
        r(TOL.get(name, 0), lambda: getattr(math, name)(v))
    r(0, lambda: math.gcd(v, 12))
    r(0, lambda: math.lcm(12, v))
    r(0, lambda: math.comb(v, 2))
    r(0, lambda: math.perm(10, v))
    r(0, lambda: math.perm(v))
    r(0, lambda: math.ldexp(1.5, v))
    r(0, lambda: math.nextafter(1.0, 2.0, steps=v))
    r(0, lambda: math.hypot(v, 1.0))
    r(0, lambda: math.dist([v], [1.0]))
    r(0, lambda: math.fsum([v, 1.0]))
    r(0, lambda: math.prod([v, 2]))
    r(0, lambda: math.prod([2.0, v]))
    r(0, lambda: math.prod([2, 3], start=v))
    r(0, lambda: math.sumprod([v], [2]))
    r(0, lambda: math.sumprod([1.5], [v]))
    r(0, lambda: math.isclose(v, 1.0))
    r(0, lambda: math.copysign(v, -1.0))
    r(0, lambda: math.atan2(v, 1.0))
    r(0, lambda: math.fma(v, 2.0, 1.0))
    r(0, lambda: math.log(8, v))
`)
}

// TestMathIntegers checks the functions of ints, on big ones too.
func TestMathIntegers(t *testing.T) {
	checkMathProgram(t, `
def digest(v):
    if type(v) is int and v.bit_length() > 2000:
        return ('big', v.bit_length(), v % (2**61 - 1), v % 10**20)
    return v
def q(f):
    try:
        print(0, repr(digest(f())))
    except Exception as e:
        print(0, type(e).__name__ + ': ' + str(e))
for n in list(range(0, 130)) + [170, 171, 200, 255, 256, 257, 1000, 1001, 5000, 20000, True, False]:
    q(lambda: math.factorial(n))
SMALL_K = [0, 1, 2, 3, 4, 5, 8, 13, 14, 20, 21, 25, 34, 35, 60, 67, 68, 100, 127, 128, 1000]
for n in list(range(0, 70)) + [100, 127, 128, 129, 1000]:
    for k in SMALL_K + [n // 2, n - 1, n, n + 1, -1]:
        q(lambda: math.comb(n, k))
        q(lambda: math.perm(n, k))
# Large n: only results of a reasonable size (comb(n, n - k) is comb(n, k)).
for n in [2**31, 2**32 + 3, 2**62 + 5, 2**63 - 1, 2**64 + 1, 10**20, 10**30, 2**100 + 7]:
    for k in SMALL_K + [n - 1, n - 2, n - 1000, n, n + 1]:
        q(lambda: math.comb(n, k))
    for k in SMALL_K + [n + 1, 2**63, 2**64 + 5]:
        q(lambda: math.perm(n, k))
    if n >= 2**64:
        q(lambda: math.comb(n, n // 2))
    q(lambda: math.comb(n, 2**63))
for n in [0, 1, 5, 20, 21, 25, 100]:
    q(lambda: math.perm(n))
    q(lambda: math.perm(n, None))
q(lambda: math.comb(10**30, 10**30 - 3))
q(lambda: math.comb(2**70, 2))
q(lambda: math.comb(2**70, 3))
q(lambda: math.perm(2**64 + 1, 3))
q(lambda: math.perm(2**70, 2))
q(lambda: math.comb(10**20, 10**20 + 1))
q(lambda: math.comb(10**20, 5))
q(lambda: math.perm(4000, 2000))
q(lambda: math.comb(4000, 2000))
q(lambda: math.comb(2**40, 30))
q(lambda: math.perm(2**40, 30))
q(lambda: math.comb(67, 33))
q(lambda: math.comb(68, 34))
q(lambda: math.comb(3329022, 3))
q(lambda: math.comb(3329023, 3))
q(lambda: math.perm(2642246, 3))
q(lambda: math.perm(2642247, 3))
q(lambda: math.perm(4294967296, 2))
q(lambda: math.perm(4294967297, 2))
q(lambda: math.comb(4294967296, 2))
q(lambda: math.comb(4294967297, 2))
q(lambda: math.comb(N(10), N(3)))
q(lambda: math.comb(True, True))
for n in list(range(0, 300)) + [2**32 - 1, 2**32, 2**52 + 1, 2**62 - 1, 2**62, 2**63, 2**64 - 1, 2**64, 2**64 + 1, 10**30, 10**100, 2**1000, 2**1000 - 1, 3**1000, 10**1000 + 12345, True]:
    q(lambda: math.isqrt(n))
for a, b in [(0, 0), (1, 0), (0, 1), (-1, 0), (12, 18), (-12, 18), (12, -18), (2**100, 2**60 * 3), (10**40 + 1, 10**30 + 7),
             (3**200, 6**150), (True, 2), (7, 7), (2**64 - 1, 2**64 + 1), (-2**63, 2**63)]:
    q(lambda: math.gcd(a, b))
    q(lambda: math.lcm(a, b))
for args in [(), (5,), (-5,), (0,), (12, 18, 27), (12, 18, 0), (4, 6, 8, 10), (2**100, 2**80, 2**90), (1, 2**200, 3), (0, 0, 0), (-4, -6), (True,)]:
    q(lambda: math.gcd(*args))
    q(lambda: math.lcm(*args))
for args, kw in [(([],), {}), (([], ), {'start': 5}), ((range(1, 30),), {}), ((range(1, 100),), {}),
                 (([2, 3, 4],), {'start': 2.5}), (([2.5, 3.5],), {}), (([2.5, 3],), {}), (([3, 2.5],), {}),
                 (([2**62, 2, 3],), {}), (([2**62, 4],), {}), (([-2**63, 1],), {}), (([-2**63, -1],), {}),
                 (([2**63],), {}), (([2**63, 2.0],), {}), (([1.5, 2**80],), {}), (([1e308, 10],), {}),
                 (([1e308, 1e10],), {}), (([True, True, 3],), {}), (([2, 'ab'],), {}), ((['ab', 3],), {}),
                 (([3],), {'start': 'ab'}), (([],), {'start': 'ab'}), (([1, 2],), {'start': 1.5}),
                 (([1.5, 2],), {'start': 2**70}), (([2, 3],), {'start': None}), (([N(3), 4],), {}),
                 (([F(1.5), 2.0],), {}), (([4, F(2.5)],), {}), (([1j, 2],), {}),
                 ((iter([3, 4, 5]),), {'start': -1}), (([0.0, INF],), {}), (([NAN, 0],), {}),
                 (([2**31, 2**31, 2**31],), {}), (([3037000500, 3037000500],), {}), (([3037000499, 3037000499],), {})]:
    q(lambda: math.prod(*args, **kw))
`)
}

// TestMathSums checks fsum, sumprod, hypot and dist, which are exact or
// nearly so: on the cases of test_math.py and on pseudorandom values that
// a generator written in Python makes in both interpreters.
func TestMathSums(t *testing.T) {
	checkMathProgram(t, `
from_hex = float.fromhex
seed = [12345]
def rnd():
    s = seed[0]
    s = (s * 6364136223846793005 + 1442695040888963407) % 2**64
    seed[0] = s
    return (s >> 11) / 2**53

def msum(iterable):
    mant_dig = 53
    etiny = -1021 - mant_dig
    tmant, texp = 0, 0
    for x in iterable:
        mant, exp = math.frexp(x)
        mant, exp = int(math.ldexp(mant, mant_dig)), exp - mant_dig
        if texp > exp:
            tmant <<= texp-exp
            texp = exp
        else:
            mant <<= exp-texp
        tmant += mant
    tail = max(len(bin(abs(tmant)))-2 - mant_dig, etiny - texp)
    if tail > 0:
        h = 1 << (tail-1)
        tmant = tmant // (2*h) + bool(tmant & h and tmant & 3*h-1)
        texp += tail
    return math.ldexp(tmant, texp)

test_values = [
    [], [0.0], [-0.0], [-0.0, -0.0], [0.0, -0.0],
    [1e100, 1.0, -1e100, 1e-100, 1e50, -1.0, -1e50],
    [1e100, 1.0, -1e100, 1e-100, 1e50, -1, -1e50],
    [2.0**53, -0.5, -2.0**-54],
    [2.0**53, 1.0, 2.0**-100],
    [2.0**53+10.0, 1.0, 2.0**-100],
    [2.0**53-4.0, 0.5, 2.0**-54],
    [1./n for n in range(1, 1001)],
    [(-1.)**n/n for n in range(1, 1001)],
    [1e16, 1., 1e-16],
    [1e16-2., 1.-2.**-53, -(1e16-2.), -(1.-2.**-53)],
    [2.**n - 2.**(n+50) + 2.**(n+52) for n in range(-1074, 972, 2)] + [-2.**1022],
    [1e308, -1e308, 1e308],
    [5e-324, 5e-324, -1e-323],
    [True, 2, 3.5, 2**60],
]
terms = [1.7**i for i in range(1001)]
test_values.append([terms[i+1] - terms[i] for i in range(1000)] + [-terms[1000]])
for vals in test_values:
    r(0, lambda: math.fsum(vals))
    r(0, lambda: math.fsum(iter(vals)))
    r(0, lambda: math.fsum(vals) == msum(vals))
for j in range(300):
    vals = [7, 1e100, -7, -1e100, -9e-20, 8e-20] * 3
    s = 0
    for i in range(60):
        w = (rnd() - 0.5) * rnd() * 4
        v = w * w * w * w * w * w * w - s
        s += v
        vals.append(v)
    for i in range(len(vals) - 1, 0, -1):
        k = int(rnd() * (i + 1))
        vals[i], vals[k] = vals[k], vals[i]
    r(0, lambda: math.fsum(vals))
    r(0, lambda: math.fsum(vals) == msum(vals))

sumprod = math.sumprod
for p, q in [(iter([10, 20, 30]), (1, 2, 3)), ([1.5, 2.5], [3.5, 4.5]), ([], []), ([-1], [1.]),
             ([1.], [-1]), ((10, 20, 30), (30, 20, 10)), ((1.5, -2.5), (-2.5, 1.5)), ((2.5, 10), (10, 2.5)),
             ([10**20], [1]), ([1], [10**20]), ([10**10], [10**10]), ([10**7]*10**3, [10**7]*10**3),
             ([10.1, INF], [20.2, 30.3]), ([10.1, INF], [INF, 30.3]), ([10.1, INF], [INF, INF]),
             ([10.1, -INF], [20.2, 30.3]), ([10.1, INF], [-INF, INF]), ([10.1, NAN], [20.2, 30.3]),
             ([10.1, INF], [NAN, 30.3]), ([10.1, INF], [20.3, NAN]), ((-5, -5, 10), (1.5, 4611686018427387904, 2305843009213693952)),
             ([0.1] * 10, [1] * 10), ([0.1] * 20, [True, False] * 10), ([True, False] * 10, [0.1] * 20),
             ([1.0, 10E100, 1.0, -10E100], [1.0]*4), ([2**62, 2**62, 3], [2, 2, 2]), ([2**63, 1], [1, 1]),
             ([-2**63, -1], [1, 1]), ([3037000500], [3037000500]), ([1.5, 2], [N(3), 4]), ([F(1.5), 2.0], [2, 3]),
             ([1e308, 1e308], [10.0, -10.0]), ([1e308, -1e308, 1.0], [2.0, 2.0, 1.0]), ([1, 2.5, 3], [4, 5, 6.5]),
             ([2**53, 1.0, -2**53], [1.0, 1.0, 1.0]), ([1j, 2], [3, 4]), ([2, 1j], [3.5, 4])]:
    r(0, lambda: sumprod(p, q))
for j in range(300):
    n = 1 + int(rnd() * 12)
    xs = [(rnd() - 0.5) * 2.0 ** int(rnd() * 120 - 60) for i in range(n)]
    ys = [(rnd() - 0.5) * 2.0 ** int(rnd() * 120 - 60) for i in range(n)]
    xs.append(-math.fsum([0.0]) + xs[0])
    ys.append(-ys[0])
    r(0, lambda: sumprod(xs, ys))
    ints = [int(rnd() * 2**40) - 2**39 for i in range(n)]
    r(0, lambda: sumprod(xs, ints))
    r(0, lambda: sumprod(ints, ints))
    r(0, lambda: sumprod(ints, xs))

hypot = math.hypot
for args in [(), (0.0,), (-0.0,), (3.0, 4.0), (3, 4), (-3.0, 4.0), (1.0, 2.0, 3.0, 4.0), (INF, NAN), (NAN, INF),
             (NAN, 1.0), (-INF, 2.0), (1e308, 1e308), (1e308, 1e308, 1e308), (5e-324, 5e-324), (5e-324, 1e-310),
             (2.2250738585072014e-308, 5e-324), (1e-300, 1e-300), (True, False, 3), (12345678901234567890, 1),
             (1.0,) * 20, tuple(range(1, 40)), (0.0, 0.0, 0.0), (0.0, -0.0), (1e-320, 1e-321, 1e-322)]:
    r(0, lambda: hypot(*args))
for j in range(1500):
    n = 2 + int(rnd() * 5)
    scale = 2.0 ** int(rnd() * 2000 - 1000)
    args = [(rnd() - 0.5) * scale * 2.0 ** int(rnd() * 20) for i in range(n)]
    r(0, lambda: hypot(*args))
    r(0, lambda: hypot(*args[::-1]))
    r(0, lambda: math.dist(args, [0.5 * a for a in args]))
for p, q in [((), ()), ((1.0,), (2.0,)), ((1, 2, 3), (4, 5, 6)), ([1.0, 2.0], iter([3.0, 4.0])), ((INF, 1), (1, 1)),
             ((NAN, 1), (INF, 2)), ((1e308, -1e308), (-1e308, 1e308)), ((True, False), (False, True)),
             (range(10), range(10, 0, -1)), ((F(1.5),), (N(3),))]:
    r(0, lambda: math.dist(p, q))
`)
}

// TestMathOthers checks the functions that are exact: frexp, ldexp, modf,
// fmod, remainder, copysign, nextafter, ulp, fma, isclose, degrees and
// radians, and trunc, floor and ceil, on the cases of test_math.py and on
// pseudorandom values.
func TestMathOthers(t *testing.T) {
	checkMathProgram(t, `
from_hex = float.fromhex
seed = [987654321]
def rnd():
    s = seed[0]
    s = (s * 6364136223846793005 + 1442695040888963407) % 2**64
    seed[0] = s
    return s
def rfloat():
    s = rnd()
    b = s & (2**64 - 1)
    m = b & (2**52 - 1)
    e = (b >> 52) & 2047
    if e == 2047:
        e = 2046
    x = math.ldexp(1.0 + m / 2**52, e - 1023) if e else math.ldexp(m, -1074)
    return -x if b >> 63 else x
for j in range(1500):
    x, y = rfloat(), rfloat()
    if j % 3 == 1:
        y = x * (rnd() % 1000 + 0.5) / 7.0
    if j % 3 == 2:
        y = math.ldexp(x, -(rnd() % 60))
    r(0, lambda: math.fmod(x, y))
    r(0, lambda: math.remainder(x, y))
    r(0, lambda: math.remainder(y, x))
    r(0, lambda: math.frexp(x))
    r(0, lambda: math.modf(x))
    r(0, lambda: math.modf(y))
    r(0, lambda: math.ldexp(x, rnd() % 4200 - 2100))
    r(0, lambda: math.copysign(x, y))
    r(0, lambda: math.nextafter(x, y))
    r(0, lambda: math.nextafter(x, y, steps=rnd() % 2**(rnd() % 64)))
    r(0, lambda: math.ulp(x))
    r(0, lambda: math.fma(x, y, rfloat()))
    r(0, lambda: math.fma(x, from_hex('0x1.8p0'), -x * 1.5))
    r(0, lambda: math.isclose(x, y))
    r(0, lambda: math.isclose(x, x * (1 + 1e-10)))
    r(0, lambda: math.degrees(x))
    r(0, lambda: math.radians(x))
    r(0, lambda: math.trunc(x / 2**900))
    r(0, lambda: math.floor(x / 2**990))
    r(0, lambda: math.ceil(-x / 2**990))
for x, y in [(6.0, 4.0), (-6.0, 4.0), (6.0, -4.0), (-6.0, -4.0), (5.0, 2.0), (7.0, 2.0), (-5.0, 2.0), (3.0, 1e-300),
             (1e300, 3.0), (5e-324, 5e-324), (1e-310, 3e-310), (from_hex('0x1.fffffffffffffp+1023'), 3.0),
             (2.0, from_hex('0x1.0000000000001p+1')), (from_hex('0x1.8p-1074'), from_hex('0x1p-1074'))]:
    r(0, lambda: math.remainder(x, y))
    r(0, lambda: math.fmod(x, y))
for a, b, c in [('0x1.694adde428b44p-1', '0x1.371b0d64caed7p-1', '0x1.f347e7b8deab8p-4'),
                ('0x1.605401ccc6ad6p-2', '0x1.ce3a40bf56640p-2', '0x1.96e3bf7bf2e20p-2'),
                ('0x1.e5abd653a67d4p-2', '0x1.a2e400209b3e6p-1', '0x1.a90051422ce13p-1'),
                ('0x1p-500', '0x1p-550', '0x1p-1000'),
                ('0x1.ffffffc000000p+511', '0x1.0000002000000p+512', '0x0.0000000000001p-1022'),
                ('0x1.ae565943785f9p+512', '0x1.3094665de9db8p+512', '-0x1.fffffffffffffp+1023')]:
    a, b, c = from_hex(a), from_hex(b), from_hex(c)
    r(0, lambda: math.fma(a, b, c))
    r(0, lambda: math.fma(a, b, -c))
    r(0, lambda: math.fma(a - b, a + b, -c))
    r(0, lambda: math.fma(b - a, a + b, c))
values = [-INF, -1e300, -2.3, -1e-300, -0.0, 0.0, 1e-300, 2.3, 1e300, INF, NAN]
for a in values:
    for b in values:
        for c in [-INF, -2.3, -0.0, 0.0, 2.3, INF, NAN]:
            r(0, lambda: math.fma(a, b, c))
tiny = 1e-300
for a, b, c in [(tiny, tiny, 0.0), (tiny, -tiny, 0.0), (-tiny, tiny, -0.0), (2.0, 2.0, -4.0), (-2.0, 2.0, 4.0),
                (from_hex('0x1p512'), from_hex('0x1p512'), 0.0), (from_hex('0x1p512'), from_hex('0x1p511'), 0.0),
                (from_hex('0x1p512'), from_hex('0x1p511'), from_hex('0x1p1023')),
                (from_hex('0x1p512'), from_hex('0x1p512'), -from_hex('0x1p1023')),
                (from_hex('0x1p-50') - 1.0, from_hex('0x1p-50') + 1.0, 1.0)]:
    r(0, lambda: math.fma(a, b, c))
for x, y, steps in [(1.0, 1.0, 0), (1.0, 2.0, 0), (0.0, 1.0, 1), (0.0, -1.0, 1), (-0.0, 0.0, 1), (0.0, -0.0, 1),
                    (5e-324, -5e-324, 1), (5e-324, -5e-324, 2), (5e-324, -5e-324, 3), (-5e-324, 5e-324, 2),
                    (1.0, INF, 2**64), (1.0, -INF, 2**64), (1.0, INF, 10**30), (-1.0, INF, 2**64 - 1),
                    (INF, 0.0, 1), (-INF, 0.0, 1), (NAN, 1.0, 1), (1.0, NAN, 1), (NAN, NAN, 0), (2.0, 1.0, 2**52),
                    (1.0, 2.0, 2**52 - 1), (1e308, INF, 10**20), (from_hex('0x1.fffffffffffffp+1023'), INF, 1),
                    (1.0, 1.0, 5), (1.0, 3.0, True), (-1.0, 1.0, 2**62 + 2**52 * 1023)]:
    r(0, lambda: math.nextafter(x, y, steps=steps))
    r(0, lambda: math.nextafter(x, y))
for x in [0.0, -0.0, 5e-324, 1e-310, 2.2250738585072014e-308, 1.0, -1.0, 2.0, 1e300, from_hex('0x1.fffffffffffffp+1023'), INF, -INF, NAN, 3, 10**300]:
    r(0, lambda: math.ulp(x))
    r(0, lambda: math.frexp(x))
    r(0, lambda: math.modf(x))
for x in [0.5, 1.5, 2.5, -0.5, -1.5, 1e16 + 2, -1e300, 4.5e15 + 0.5, from_hex('0x1.fffffffffffffp+52'), 1 - 2**-53, -0.0, 7, 10**30, True]:
    r(0, lambda: math.floor(x))
    r(0, lambda: math.ceil(x))
    r(0, lambda: math.trunc(x))
for a, b in [(1.0, 1.0 + 1e-9), (1.0, 1.0 + 1.1e-9), (0.0, 1e-300), (1e-8, 0.0), (1e-300, 0.0), (2, 2), (1, 2),
             (1e308, -1e308), (1e-310, 2e-310)]:
    r(0, lambda: math.isclose(a, b))
    r(0, lambda: math.isclose(a, b, rel_tol=0.0))
    r(0, lambda: math.isclose(a, b, abs_tol=1e-9))
    r(0, lambda: math.isclose(a, b, rel_tol=1.0, abs_tol=0.0))
    r(0, lambda: math.isclose(a=a, b=b, abs_tol=1e-300, rel_tol=1e-300))
`)
}

// TestMathLogs checks log, log2 and log10 on ints too large for a float,
// where loghelper computes the logarithm itself.
func TestMathLogs(t *testing.T) {
	libmDarwinOnly(t)
	checkMathProgram(t, `
for n in [1, 2, 3, 10, 2**53 + 1, 2**64, 10**22, 10**23, 2**1023, 2**1024, 2**1024 + 1, 10**308, 10**309, 3**700,
          2**10000, 10**1000, 7**5000 + 1, 2**100000 - 1, True, N(2**2000)]:
    r(TOL['log'], lambda: math.log(n))
    r(TOL['log'], lambda: math.log2(n))
    r(TOL['log'], lambda: math.log10(n))
    r(TOL['log'], lambda: math.log(n, 2))
    r(TOL['log'], lambda: math.log(n, 10**400))
    r(TOL['log'], lambda: math.log(n, 0.5))
    r(TOL['log'], lambda: math.log(2.5, n))
for k in range(0, 1100, 7):
    r(0, lambda: math.log2(2**k))
    r(0, lambda: math.log2(2.0**(k - 1074)))
for k in range(0, 23):
    r(0, lambda: math.log10(10**k))
    r(0, lambda: math.log10(float(10**k)))
for x in [0.5, 1e-300, 5e-324, 1.5, 7.0, 1e300, 1.7976931348623157e308]:
    r(TOL['log'], lambda: math.log(x))
    r(TOL['log'], lambda: math.log(x, 3))
    r(TOL['log'], lambda: math.log(x, 1.5))
    r(TOL['log'], lambda: math.log1p(x))
    r(TOL['log'], lambda: math.log1p(-x / 2))
`)
}

// TestMathIEEE754 runs the examples of Lib/test/mathdata/ieee754.txt, the
// doctest of the special values.
func TestMathIEEE754(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(testLibDir(), "test", "mathdata", "ieee754.txt"))
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	b.WriteString("G = {}\n")
	var example []string
	flush := func() {
		if example == nil {
			return
		}
		src := strings.Join(example, "\n") + "\n"
		fmt.Fprintf(&b, "try:\n    exec(compile(%q, '<ieee754>', 'single'), G)\nexcept Exception as e:\n    print(0, type(e).__name__ + ': ' + str(e))\n", src)
		example = nil
	}
	n := 0
	for line := range strings.SplitSeq(string(data), "\n") {
		switch {
		case strings.HasPrefix(line, ">>> "):
			flush()
			example = []string{line[4:]}
			n++
		case strings.HasPrefix(line, "... ") && example != nil:
			example = append(example, line[4:])
		default:
			flush()
		}
	}
	flush()
	if n < 50 {
		t.Fatalf("%d examples in ieee754.txt", n)
	}
	checkMathProgram(t, b.String())
}

// mathEnv calls the math module's functions through the C API.
type mathEnv struct {
	t   *testing.T
	ts  *ThreadState
	mod Value
	fns map[string]Value
}

func newMathEnv(t *testing.T) *mathEnv {
	ts := newInitializedThreadState(t)
	return &mathEnv{t: t, ts: ts, mod: mustOK(t, ts, PyInit_math(ts)), fns: map[string]Value{}}
}

// call calls math.name on float arguments and returns the bits of its
// result, or the name of the exception it raises.
func (e *mathEnv) call(name string, args ...float64) (uint64, string) {
	f, ok := e.fns[name]
	if !ok {
		f = mustOK(e.t, e.ts, PyObject_GetAttrString(e.ts, e.mod, name))
		e.fns[name] = f
	}
	vals := make([]Value, len(args))
	for i, a := range args {
		vals[i] = PyFloat_FromDouble(a)
	}
	v := PyObject_Vectorcall(e.ts, f, vals, nil)
	if v.IsNULL() {
		exc := PyErr_GetRaisedException(e.ts)
		if exc.IsNULL() {
			e.t.Fatalf("math.%s%v: NULL without an exception", name, args)
		}
		return 0, Py_TYPE(exc).TpName
	}
	if !PyFloat_CheckExact(v) {
		e.t.Fatalf("math.%s%v returned a %s", name, args, Py_TYPE(v).TpName)
	}
	return math.Float64bits(PyFloat_AS_DOUBLE(v)), ""
}

// runCPythonInput runs src with CPython 3.14 with input as its standard
// input and returns its standard output.
func runCPythonInput(t *testing.T, src, input string) string {
	t.Helper()
	cmd := exec.Command(cpython(t), "-P", "-s", "-B", "-c", src)
	cmd.Env = cpytest.Env()
	cmd.Stdin = strings.NewReader(input)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("python3: %v\n%s", err, stderr.String())
	}
	return string(out)
}

// mathCallScript reads lines of a function name and the bits of its float
// arguments, in hex, and prints the bits of math's result, or the name of
// the exception it raises.
const mathCallScript = `import math, struct, sys
def f(h): return struct.unpack('<d', struct.pack('<Q', int(h, 16)))[0]
for line in sys.stdin:
    p = line.split()
    try:
        v = getattr(math, p[0])(*[f(a) for a in p[1:]])
        print('%016x' % struct.unpack('<Q', struct.pack('<d', v))[0])
    except Exception as e:
        print(type(e).__name__)
`

// mathCallInput is the input of mathCallScript for the cases.
func mathCallInput(cases []mathCase) string {
	var in strings.Builder
	for _, c := range cases {
		in.WriteString(c.fn)
		for _, a := range c.args {
			fmt.Fprintf(&in, " %016x", math.Float64bits(a))
		}
		in.WriteString("\n")
	}
	return in.String()
}

// mathCase is a call of a function of the math module on floats.
type mathCase struct {
	fn   string
	args []float64
}

// mathStats are the results of mathCompare for one function: of n calls,
// how many results differ from CPython's, by how many ulps at most, and
// the arguments of the first that differs by the most.
type mathStats struct {
	n, differ, maxULP int
	worst             []float64
}

// mathCompare calls the cases in CPython and in orochi and returns, by
// function, how many results differ, and by how many ulps at most. A
// result that differs otherwise (an exception, a NaN, a sign, a zero or
// an infinity) fails the test.
func mathCompare(t *testing.T, e *mathEnv, cases []mathCase) map[string]*mathStats {
	t.Helper()
	out := strings.Split(strings.TrimSuffix(runCPythonInput(t, mathCallScript, mathCallInput(cases)), "\n"), "\n")
	if len(out) != len(cases) {
		t.Fatalf("CPython printed %d lines for %d cases", len(out), len(cases))
	}
	stats := map[string]*mathStats{}
	bad := 0
	for i, c := range cases {
		st := stats[c.fn]
		if st == nil {
			st = &mathStats{}
			stats[c.fn] = st
		}
		st.n++
		got, gotExc := e.call(c.fn, c.args...)
		want, err := strconv.ParseUint(out[i], 16, 64)
		wantExc := ""
		if err != nil {
			wantExc = out[i]
		}
		if gotExc != "" || wantExc != "" {
			if gotExc != wantExc {
				if bad++; bad <= 20 {
					t.Errorf("math.%s%v: got %s, want %s", c.fn, c.args, mathShow(got, gotExc), mathShow(want, wantExc))
				}
			}
			continue
		}
		if got == want {
			continue
		}
		g, w := math.Float64frombits(got), math.Float64frombits(want)
		if math.IsNaN(g) || math.IsNaN(w) || math.IsInf(g, 0) || math.IsInf(w, 0) || g == 0 || w == 0 ||
			math.Signbit(g) != math.Signbit(w) {
			if bad++; bad <= 20 {
				t.Errorf("math.%s%v: got %s, want %s", c.fn, c.args, mathShow(got, ""), mathShow(want, ""))
			}
			continue
		}
		d := int(got&^(1<<63)) - int(want&^(1<<63))
		if d < 0 {
			d = -d
		}
		st.differ++
		if d > st.maxULP {
			st.maxULP, st.worst = d, c.args
		}
	}
	return stats
}

// mathShow is a result of mathCompare for a message.
func mathShow(bits uint64, exc string) string {
	if exc != "" {
		return exc
	}
	return fmt.Sprintf("%v (%#016x)", math.Float64frombits(bits), bits)
}

// mathGen makes a pseudorandom argument.
type mathGen func(r *rand.Rand) float64

// mathUniform makes arguments uniform in [lo, hi].
func mathUniform(lo, hi float64) mathGen {
	return func(r *rand.Rand) float64 { return lo + (hi-lo)*r.Float64() }
}

// mathExponent makes arguments with a random significand and an exponent
// in [elo, ehi], positive, or of either sign when neg.
func mathExponent(elo, ehi int, neg bool) mathGen {
	return func(r *rand.Rand) float64 {
		x := math.Ldexp(1+float64(r.Uint64()>>12)*0x1p-52, elo+r.IntN(ehi-elo+1))
		if neg && r.IntN(2) == 0 {
			x = -x
		}
		return x
	}
}

// mathShift makes the arguments of g plus c.
func mathShift(c float64, g mathGen) mathGen {
	return func(r *rand.Rand) float64 { return c + g(r) }
}

// mathNearOne makes arguments in (-1, 1) near 1 or -1.
func mathNearOne(r *rand.Rand) float64 {
	x := 1 - mathExponent(-53, -1, false)(r)
	if r.IntN(2) == 0 {
		x = -x
	}
	return x
}

// mathIntegral makes the integers in [lo, hi) as floats.
func mathIntegral(lo, hi int) mathGen {
	return func(r *rand.Rand) float64 { return float64(lo + r.IntN(hi-lo)) }
}

// mathPick makes the arguments of one of gens, picked at random.
func mathPick(r *rand.Rand, gens []mathGen) float64 { return gens[r.IntN(len(gens))](r) }

// mathArgs are the arguments of each function: the ranges where it is
// defined, and its edges.
var mathArgs = map[string][]mathGen{
	"sin":   {mathUniform(-10, 10), mathExponent(-27, 1023, true)},
	"tan":   {mathUniform(-10, 10), mathExponent(-27, 1023, true)},
	"asin":  {mathUniform(-1, 1), mathNearOne, mathExponent(-27, -1, true)},
	"atan":  {mathUniform(-2, 2), mathExponent(-27, 1023, true)},
	"sinh":  {mathUniform(-720, 720), mathExponent(-30, 5, true), mathUniform(-3, 3)},
	"tanh":  {mathUniform(-25, 25), mathExponent(-30, 1, true), mathUniform(-3, 3)},
	"asinh": {mathUniform(-3, 3), mathExponent(-30, 1023, true)},
	"acosh": {mathShift(1, mathExponent(-52, 10, false)), mathExponent(0, 1023, false), mathUniform(1, 3)},
	"atanh": {mathUniform(-1, 1), mathNearOne, mathExponent(-30, -1, true)},
	"exp":   {mathUniform(-750, 710), mathUniform(-2, 2), mathExponent(-60, 0, true)},
	"exp2":  {mathUniform(-1080, 1024), mathUniform(-2, 2), mathExponent(-60, 0, true)},
	"expm1": {mathUniform(-40, 80), mathExponent(-60, 0, true), mathUniform(700, 710)},
	"log":   {mathExponent(-1074, 1023, false), mathShift(1, mathExponent(-52, -1, true)), mathUniform(0, 4)},
	"log1p": {mathUniform(-1, 1), mathExponent(-60, 1000, false), mathShift(-1, mathExponent(-53, -1, false))},
	"sqrt":  {mathExponent(-1074, 1023, false)},
	"cbrt":  {mathUniform(-10, 10), mathExponent(-1074, 1023, true)},
	"erf":   {mathUniform(-6, 6), mathExponent(-1074, 0, true), mathUniform(-2.5, 2.5)},
	"erfc":  {mathUniform(-6, 28), mathUniform(-1, 3), mathUniform(26, 27.3), mathExponent(-60, 0, true)},
	"gamma": {mathUniform(-180, 180), mathUniform(-5, 5), mathExponent(-60, 2, true)},
	"lgamma": {mathUniform(-180, 180), mathUniform(-5, 5), mathExponent(-60, 2, true),
		mathExponent(-1074, 1023, true)},
	// The functions of two floats: both arguments, and the exponents of pow.
	"xy":       {mathUniform(-10, 10), mathExponent(-1074, 1023, true)},
	"pow":      {mathUniform(0, 10), mathExponent(-20, 20, false)},
	"exponent": {mathUniform(-50, 50), mathIntegral(-30, 30), mathExponent(-30, 10, true)},
}

// mathArg makes an argument of fn: of the function whose arguments it
// shares, for cos, acos, cosh, log2 and log10.
func mathArg(r *rand.Rand, fn string) float64 {
	alias := map[string]string{"cos": "sin", "acos": "asin", "cosh": "sinh", "log2": "log", "log10": "log"}
	if a, ok := alias[fn]; ok {
		fn = a
	}
	return mathPick(r, mathArgs[fn])
}

// mathLibmFunctions are the functions of one float that call the
// platform's libm, or are made of its functions (gamma and lgamma).
var mathLibmFunctions = []string{
	"sin", "cos", "tan", "asin", "acos", "atan", "sinh", "cosh", "tanh", "asinh", "acosh", "atanh",
	"exp", "exp2", "expm1", "log", "log2", "log10", "log1p", "sqrt", "cbrt", "erf", "erfc", "gamma", "lgamma",
}

// mathMaxRates are the largest rates (in percent) at which orochi's
// results may differ from CPython's on macOS: those measured (see
// libm.go), with some room.
var mathMaxRates = map[string]float64{
	"sin": 6, "cos": 6, "tan": 50, "asin": 4, "acos": 20, "atan": 4, "sinh": 0.5, "cosh": 0.5, "tanh": 0.5,
	"asinh": 25, "acosh": 25, "atanh": 20, "exp": 0.5, "exp2": 0.5, "expm1": 1, "log": 0.2, "log2": 0.2,
	"log10": 0.2, "log1p": 0.2, "sqrt": 0, "cbrt": 12, "erf": 50, "erfc": 45, "gamma": 2, "lgamma": 1,
	"atan2": 1, "pow": 0.5, "hypot": 0, "fmod": 0, "remainder": 0,
}

// TestMathLibmRates measures, on pseudorandom arguments, how often
// orochi's results of the functions that call the platform's libm differ
// from CPython's (macOS's libm), and checks that they differ by at most
// mathTolerances ulps and not much more often than measured.
func TestMathLibmRates(t *testing.T) {
	libmDarwinOnly(t)
	cpython(t)
	e := newMathEnv(t)
	r := rand.New(rand.NewPCG(1, 2))
	const perFunction = 4000
	var cases []mathCase
	for _, fn := range mathLibmFunctions {
		for range perFunction {
			cases = append(cases, mathCase{fn, []float64{mathArg(r, fn)}})
		}
	}
	for range perFunction {
		x, y := mathArg(r, "xy"), mathArg(r, "xy")
		cases = append(cases, mathCase{"atan2", []float64{x, y}}, mathCase{"hypot", []float64{x, y}},
			mathCase{"fmod", []float64{x, y}}, mathCase{"remainder", []float64{x, y}})
		cases = append(cases, mathCase{"pow", []float64{mathArg(r, "pow"), mathArg(r, "exponent")}})
	}
	stats := mathCompare(t, e, cases)
	var names []string
	for fn := range stats {
		names = append(names, fn)
	}
	sort.Strings(names)
	for _, fn := range names {
		st := stats[fn]
		rate := 100 * float64(st.differ) / float64(st.n)
		t.Logf("%-9s %5d calls: %4d differ from CPython (%6.3f%%), by %d ulp at most%s",
			fn, st.n, st.differ, rate, st.maxULP, mathWorst(st))
		if st.maxULP > mathTolerances[fn] {
			t.Errorf("math.%s differs from CPython by %d ulps, more than %d", fn, st.maxULP, mathTolerances[fn])
		}
		if rate > mathMaxRates[fn] {
			t.Errorf("math.%s differs from CPython in %.3f%% of the results, more than %g%%", fn, rate, mathMaxRates[fn])
		}
	}
}

// mathWorst names the arguments of the result that differs the most.
func mathWorst(st *mathStats) string {
	if st.worst == nil {
		return ""
	}
	var s []string
	for _, a := range st.worst {
		s = append(s, strconv.FormatFloat(a, 'x', -1, 64))
	}
	return " (at " + strings.Join(s, ", ") + ")"
}

// mathRefScript prints the correctly rounded results of libm functions
// for the lines of its input (a function name and a hex float), computed
// with decimal arithmetic, as bits: an oracle independent of any libm.
const mathRefScript = `import math, struct, sys
from decimal import Decimal as D, getcontext, localcontext, ROUND_HALF_EVEN
getcontext().prec = 70
def bits(x): return '%016x' % struct.unpack('<Q', struct.pack('<d', x))[0]
def compute_pi():
    with localcontext() as c:
        c.prec = 430
        lasts, t, s, n, na, d, da = 0, D(3), 3, 1, 0, 0, 24
        while s != lasts:
            lasts = s
            n, na = n+na, na+8
            d, da = d+da, da+32
            t = (t * n) / d
            s += t
        return +s
PI = compute_pi()
with localcontext() as c:
    c.prec = 420
    SQRTPI = PI.sqrt()
LN2 = D(2).ln()
def series(x, start):
    with localcontext() as c:
        c.prec += 5
        i, lasts, s, fact, num, sign = start, 0, (x if start else D(1)), 1, (x if start else D(1)), 1
        while s != lasts:
            lasts = s
            i += 2
            fact *= i * (i-1)
            num *= x * x
            sign *= -1
            s += num / fact * sign
    return +s
def tan_ref(x):
    with localcontext() as c:
        c.prec = 420
        h = PI / 2
        k = (D(x) / h).to_integral_value(rounding=ROUND_HALF_EVEN)
        rr = D(x) - k * h
    s, co = series(rr, 1), series(rr, 0)
    return s / co if int(k) % 2 == 0 else -co / s
def atan_dec(X):
    with localcontext() as c:
        c.prec += 10
        neg = X < 0
        X = abs(X)
        inv = X > 1
        if inv: X = 1 / X
        m = 0
        while X > D('0.01'):
            X = X / (1 + (1 + X * X).sqrt())
            m += 1
        s, t, n, X2 = X, X, 1, X * X
        while True:
            t = -t * X2
            n += 2
            term = t / n
            if term == 0 or abs(term) < abs(s) * D(10) ** (-c.prec - 2): break
            s += term
        s = s * (2 ** m)
        if inv: s = PI / 2 - s
        if neg: s = -s
    return +s
def asin_ref(x):
    X = D(x)
    if abs(X) == 1: return PI / 2 * (1 if X > 0 else -1)
    with localcontext() as c:
        c.prec += 10
        v = X / ((1 - X) * (1 + X)).sqrt()
    return atan_dec(v)
def acos_ref(x):
    with localcontext() as c:
        c.prec += 30
        X = D(x)
        if X == 0: return PI / 2
        a = atan_dec(((1 - X) * (1 + X)).sqrt() / X)
        if X < 0: a = PI + a
    return +a
def erf_series(X, prec):
    with localcontext() as c:
        c.prec = prec
        z = 2 * X * X
        term = D(1); s = D(1); n = 0
        while True:
            n += 1
            term = term * z / (2 * n + 1)
            s += term
            if term < s * D(10) ** (-prec - 2): break
        return 2 * X / SQRTPI * (-X * X).exp() * s
def erf_ref(x):
    X = D(x)
    if abs(X) > 7: return D(1) if X > 0 else D(-1)
    r = erf_series(abs(X), 80)
    return r if X > 0 else -r
def erfc_ref(x):
    X = D(x)
    if X > 0:
        if X > 28: return D(0)
        prec = 80 + int(float(X) ** 2 / 2.3)
        with localcontext() as c:
            c.prec = prec
            return 1 - erf_series(X, prec)
    if X < -7: return D(2)
    return 1 + erf_series(-X, 80)
def prec_for(x):
    return 80 + max(0, int(-math.log10(abs(x))))
def expm1_ref(x):
    with localcontext() as c:
        c.prec = prec_for(x)
        return D(x).exp() - 1
def sinh_ref(x):
    with localcontext() as c:
        c.prec = prec_for(x)
        e = D(x).exp()
        return (e - 1 / e) / 2
def cosh_ref(x):
    e = D(x).exp()
    return (e + 1 / e) / 2
def tanh_ref(x):
    with localcontext() as c:
        c.prec = prec_for(x)
        e = (2 * D(x)).exp()
        return (e - 1) / (e + 1)
def asinh_ref(x):
    with localcontext() as c:
        c.prec = 700
        a = abs(D(x))
        r = (a + (a * a + 1).sqrt()).ln()
    return r if x > 0 else -r
def acosh_ref(x):
    with localcontext() as c:
        c.prec = 700
        X = D(x)
        return (X + (X * X - 1).sqrt()).ln()
def atanh_ref(x):
    with localcontext() as c:
        c.prec = 120
        X = D(x)
        return ((1 + X) / (1 - X)).ln() / 2
def cbrt_ref(x):
    a = abs(D(x))
    with localcontext() as c:
        c.prec = 80
        y = (a.ln() / 3).exp()
        for _ in range(4):
            y = y - (y * y * y - a) / (3 * y * y)
    return y if x > 0 else -y
def log1p_ref(x):
    with localcontext() as c:
        c.prec = 400
        return (1 + D(x)).ln()
def exp2_ref(x):
    with localcontext() as c:
        c.prec = 90
        return (D(x) * LN2).exp()
REF = {'tan': tan_ref, 'asin': asin_ref, 'acos': acos_ref, 'atan': lambda x: atan_dec(D(x)), 'erf': erf_ref,
       'erfc': erfc_ref, 'expm1': expm1_ref, 'sinh': sinh_ref, 'cosh': cosh_ref, 'tanh': tanh_ref,
       'asinh': asinh_ref, 'acosh': acosh_ref, 'atanh': atanh_ref, 'cbrt': cbrt_ref, 'log1p': log1p_ref,
       'exp2': exp2_ref, 'log2': lambda x: D(x).ln() / LN2, 'log10': lambda x: D(x).log10()}
for line in sys.stdin:
    fn, a = line.split()
    print(bits(float(REF[fn](float.fromhex(a)))))
`

// TestMathLibmCorrectlyRounded checks the functions that the math module
// added to libm.go against correctly rounded results that CPython computes
// with decimal arithmetic, independent of any libm.
func TestMathLibmCorrectlyRounded(t *testing.T) {
	cpython(t)
	fns := map[string]func(float64) float64{
		"tan": libm_tan, "asin": libm_asin, "acos": libm_acos, "atan": libm_atan, "erf": libm_erf,
		"erfc": libm_erfc, "expm1": libm_expm1, "sinh": libm_sinh, "cosh": libm_cosh, "tanh": libm_tanh,
		"asinh": libm_asinh, "acosh": libm_acosh, "atanh": libm_atanh, "cbrt": libm_cbrt, "log1p": libm_log1p,
		"exp2": libm_exp2, "log2": libm_log2, "log10": libm_log10,
	}
	var names []string
	for fn := range fns {
		names = append(names, fn)
	}
	sort.Strings(names)
	r := rand.New(rand.NewPCG(3, 4))
	const perFunction = 400
	var in strings.Builder
	var cases []mathCase
	for _, fn := range names {
		for n := 0; n < perFunction; {
			// Finite nonzero results only; and not erfc's subnormal ones,
			// which are 0 from 27.2 up as macOS's are.
			x := mathArg(r, fn)
			y := fns[fn](x)
			if math.IsNaN(y) || math.IsInf(y, 0) || y == 0 || (fn == "erfc" && x > 26.5) {
				continue
			}
			cases = append(cases, mathCase{fn, []float64{x}})
			fmt.Fprintf(&in, "%s %s\n", fn, strconv.FormatFloat(x, 'x', -1, 64))
			n++
		}
	}
	sc := bufio.NewScanner(strings.NewReader(runCPythonInput(t, mathRefScript, in.String())))
	bad := map[string]int{}
	total, i := 0, 0
	for sc.Scan() {
		c := cases[i]
		i++
		want, err := strconv.ParseUint(sc.Text(), 16, 64)
		if err != nil {
			t.Fatalf("reference of %s(%v): %q", c.fn, c.args[0], sc.Text())
		}
		got := math.Float64bits(fns[c.fn](c.args[0]))
		if got != want {
			total++
			if bad[c.fn]++; bad[c.fn] <= 3 {
				t.Errorf("libm_%s(%v [%#x]) = %v, want %v", c.fn, c.args[0], math.Float64bits(c.args[0]), math.Float64frombits(got), math.Float64frombits(want))
			}
		}
	}
	if i != len(cases) {
		t.Fatalf("%d references for %d cases", i, len(cases))
	}
	t.Logf("%d functions, %d arguments each: %d results differ from the correctly rounded ones", len(names), perFunction, total)
}

// mathLibmDifferences are the known differences of the libm functions
// from CPython on special values, with their reasons. The test fails when
// one of them stops differing, so that it can be removed.
var mathLibmDifferences = map[string]string{}

// TestMathLibmSpecialValues checks the results of the libm functions, of
// nextafter and of fma on special values bit for bit (NaN payloads and
// signs included) against macOS's libm, as CPython returns them.
func TestMathLibmSpecialValues(t *testing.T) {
	libmDarwinOnly(t)
	cpython(t)
	e := newMathEnv(t)
	args := []uint64{0, 1 << 63, 0x7ff0000000000000, 0xfff0000000000000, 0x7ff8000000000000, 0xfff8000000000000,
		0x7ff8000000000123, 0xfff8000000000123, 0x7ff0000000000001, 1, 0x8000000000000001, 0x0010000000000000,
		0x8010000000000000, 0x7fefffffffffffff, 0xffefffffffffffff, 0x3ff0000000000000, 0xbff0000000000000,
		0x4000000000000000, 0xc000000000000000, 0x3fe0000000000000, 0xbfe0000000000000}
	var cases []mathCase
	for _, fn := range mathLibmFunctions {
		for _, a := range args {
			cases = append(cases, mathCase{fn, []float64{math.Float64frombits(a)}})
		}
	}
	for _, a := range args {
		for _, b := range args {
			cases = append(cases, mathCase{"nextafter", []float64{math.Float64frombits(a), math.Float64frombits(b)}})
			for _, c := range args[:9] {
				cases = append(cases, mathCase{"fma", []float64{math.Float64frombits(a), math.Float64frombits(b), math.Float64frombits(c)}})
			}
		}
	}
	out := strings.Split(strings.TrimSuffix(runCPythonInput(t, mathCallScript, mathCallInput(cases)), "\n"), "\n")
	if len(out) != len(cases) {
		t.Fatalf("CPython printed %d lines for %d cases", len(out), len(cases))
	}
	bad := 0
	known := map[string]bool{}
	for i, c := range cases {
		got, exc := e.call(c.fn, c.args...)
		g := exc
		if exc == "" {
			g = fmt.Sprintf("%016x", got)
		}
		var hex []string
		for _, a := range c.args {
			hex = append(hex, fmt.Sprintf("%016x", math.Float64bits(a)))
		}
		call := c.fn + "(" + strings.Join(hex, ", ") + ")"
		if _, ok := mathLibmDifferences[call]; ok {
			known[call] = g != out[i]
			continue
		}
		if g == out[i] {
			continue
		}
		// Finite results of the other arguments may differ by the ulps of
		// the platform's libm; zeros, infinities, NaNs and exceptions not.
		want, err := strconv.ParseUint(out[i], 16, 64)
		if exc == "" && err == nil {
			x, y := math.Float64frombits(got), math.Float64frombits(want)
			if !math.IsNaN(x) && !math.IsNaN(y) && !math.IsInf(x, 0) && !math.IsInf(y, 0) && x != 0 && y != 0 &&
				math.Signbit(x) == math.Signbit(y) {
				d := int(got&^(1<<63)) - int(want&^(1<<63))
				if d >= -mathTolerances[c.fn] && d <= mathTolerances[c.fn] {
					continue
				}
			}
		}
		if bad++; bad <= 30 {
			t.Errorf("math.%s: got %s, want %s", call, g, out[i])
		}
	}
	for call, reason := range mathLibmDifferences {
		if !known[call] {
			t.Errorf("math.%s now gives CPython's result; remove it from mathLibmDifferences (%s)", call, reason)
		}
	}
	t.Logf("%d cases", len(cases))
}

// TestMathTestcases runs the cases of Lib/test/mathdata/math_testcases.txt
// in CPython and in orochi and compares the results; it also counts how
// many of orochi's equal the correctly rounded results the file gives.
func TestMathTestcases(t *testing.T) {
	libmDarwinOnly(t)
	cpython(t)
	data, err := os.ReadFile(filepath.Join(testLibDir(), "test", "mathdata", "math_testcases.txt"))
	if err != nil {
		t.Fatal(err)
	}
	e := newMathEnv(t)
	var cases []mathCase
	var expected []string
	for line := range strings.SplitSeq(string(data), "\n") {
		if i := strings.Index(line, "--"); i >= 0 {
			line = line[:i]
		}
		lhs, rhs, ok := strings.Cut(line, "->")
		if !ok {
			continue
		}
		f := strings.Fields(lhs)
		x, err := strconv.ParseFloat(f[2], 64)
		if err != nil {
			t.Fatalf("argument of %q: %v", line, err)
		}
		if math.IsNaN(x) {
			x = Py_NAN // float('nan'), where Go's NaN has a payload
		}
		cases = append(cases, mathCase{f[1], []float64{x}})
		expected = append(expected, strings.Fields(rhs)[0])
	}
	if len(cases) < 400 {
		t.Fatalf("%d cases in math_testcases.txt", len(cases))
	}
	stats := mathCompare(t, e, cases)
	var names []string
	for fn := range stats {
		names = append(names, fn)
	}
	sort.Strings(names)
	exact := map[string]int{}
	for i, c := range cases {
		got, exc := e.call(c.fn, c.args...)
		want, err := strconv.ParseFloat(expected[i], 64)
		g := math.Float64frombits(got)
		if exc == "" && err == nil && (math.Float64bits(want) == got || math.IsNaN(want) && math.IsNaN(g)) {
			exact[c.fn]++
		}
	}
	for _, fn := range names {
		st := stats[fn]
		t.Logf("%-7s %3d cases: %3d differ from CPython (by %d ulp at most%s), %3d equal the file's result",
			fn, st.n, st.differ, st.maxULP, mathWorst(st), exact[fn])
		if st.maxULP > mathTolerances[fn] {
			t.Errorf("math.%s differs from CPython by %d ulps, more than %d", fn, st.maxULP, mathTolerances[fn])
		}
	}
}
