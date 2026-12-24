//go:build darwin || linux

package vm

import (
	"context"
	"math/big"
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/mpdec"
)

// The operations on large Decimals of these tests: a name, a function and its
// arguments.
const decimalOperations = `
import _decimal, _operator as operator
from _decimal import Decimal as D, Context
contexts = []
def context(prec):
    contexts.append(Context(prec=prec, Emax=_decimal.MAX_EMAX, Emin=_decimal.MIN_EMIN))
    return contexts[-1]
c = context(3 * 10 ** 6)
_decimal.setcontext(c)
def state(name, f, *args):
    'The operands of an operation, and all contexts with their flags.'
    return [repr(x) if isinstance(x, D) else x for x in (getattr(f, '__self__', None), *args)] + list(map(repr, contexts))
def number(n, last='7', digits='8301946275'): return D(digits * (n // 10) + last)
def exact(f, *args):
    'What f returns, without the flags that it sets.'
    with _decimal.localcontext(_decimal.Context(prec=_decimal.MAX_PREC, Emax=_decimal.MAX_EMAX, Emin=_decimal.MIN_EMIN)):
        return f(*args)
N = 2 * 10 ** 7
text = '8301946275' * (N // 10)
a, b, half, most = D(text), D(text[1:] + '3'), D(text[:N // 2]), D(text[:-10 ** 6])
a.adjusted(), b.adjusted()
bits = D('1011001110' * (N // 10))
tiny = a.scaleb(-N, context(_decimal.MAX_PREC))
p = context(_decimal.MAX_PREC)
c4, c5 = context(5 * 10 ** 4), context(10 ** 5)
odd = number(10 ** 5 - 10)

# More than ten seconds each, without the interrupt.
slow = [
    ('sqrt', c.sqrt, D(2)),
    ('exp', c4.exp, D(2)),
    ('ln', c4.ln, D(2)),
    ('log10', c4.log10, D(3)),
    ('power', c4.power, D(2), D('0.3')),
    ('pow', pow, D(3), D(10) ** 9 + D('0.5')),
    ('power of an int', context(10 ** 7).power, number(3 * 10 ** 6), D(10 ** 11 + 1)),
    ('powmod', c5.power, odd, odd - 2, odd - 4),
    ('powmod of small numbers', context(50).power, D(3), D('1e1000000000'), D(7)),
    ('remainder', p.remainder, a, number(3 * 10 ** 6)),
    ('divmod', p.divmod, a, number(3 * 10 ** 6)),
    ('divide', context(N).divide, a, number(3 * 10 ** 6)),
    ('int', int, a),
    ('as_integer_ratio', tiny.as_integer_ratio),
]
# These take less.
short = [
    ('mul', operator.mul, a, b), ('square', p.multiply, a, a), ('mul with an int', operator.mul, a, 10 ** 25),
    ('add', operator.add, a, b), ('sub', operator.sub, half, a),
    ('div', operator.truediv, a, D(7)), ('floordiv', operator.floordiv, a, a - D(5)), ('mod', operator.mod, a, most), ('__divmod__', divmod, a, most),
    ('fma', p.fma, a, half, b), ('neg', operator.neg, a), ('pos', operator.pos, a), ('abs', abs, a),
    ('normalize', p.normalize, D(text + '0' * 100)), ('_apply', c._apply, a), ('create_decimal', c.create_decimal, a),
    ('scaleb', c.scaleb, a, 5), ('next_plus', c.next_plus, a), ('next_minus', c.next_minus, a), ('next_toward', c.next_toward, a, b),
    ('max', c.max, a, b), ('min_mag', a.min_mag, b), ('remainder_near', p.remainder_near, a, half),
    ('compare', p.compare, a, D(text + '.000000')), ('equal', operator.eq, D(text), D(text + '.000000')), ('compare_total', a.compare_total, D(text + '.000000')),
    ('compare_total_mag', p.compare_total_mag, a, D(text + '.000000')),
    ('and', p.logical_and, bits, bits), ('or', bits.logical_or, bits, p), ('invert', context(N).logical_invert, bits), ('invert of 0', context(N).logical_invert, D(0)),
    ('shift', context(N).shift, a, 12345), ('shift right', context(N).shift, a, -12345), ('rotate', a.rotate, 12345, context(N)),
    ('str', str, a), ('repr', repr, a), ('to_eng_string', a.to_eng_string), ('to_sci_string', c.to_sci_string, a), ('as_tuple', a.as_tuple), ('hash', hash, a), ('float', float, tiny),
    ('__reduce__', a.__reduce__),
    ('Decimal of a str', D, text), ('Decimal of a str with a point', D, text + '.' + text), ('Decimal with underscores', D, '1_' + text), ('Decimal of other digits', D, '\u0661' + text),
    ('create_decimal of a str', context(100).create_decimal, text), ('sNaN', p.create_decimal, 'sNaN' + text), ('Decimal of a tuple', D, (0, (1, 2) * 10 ** 6, 5)),
    ('Decimal of an int', D, exact(int, D('1e%d' % 10 ** 6))),
    ('format f', format, D(1), '.%df' % N), ('format of an exponent', format, D('1e%d' % N), 'f'), ('format with separators', format, a, ',f'),
    ('format with a width', format, D(1), '*^%d' % N), ('format with zeros', format, D(1), '0%d,' % N), ('format e', format, a, '.%de' % (N - 5)),
    ('round to an int', round, a.scaleb(-9)), ('trunc', a.scaleb(-9).__trunc__),
]
# These may end before the first check.
quick = [
    ('quantize', p.quantize, D(1), D('1e-%d' % N)),
    ('quantize of a method', tiny.quantize, D('1e-10000'), None, p),
    ('round', round, tiny, 5),
    ('to_integral_value', a.scaleb(-9).to_integral_value),
    ('to_integral_exact', a.scaleb(-9).to_integral_exact),
    ('to_integral', p.to_integral_value, tiny + 1),
    ('floor', tiny.__floor__),
]
for x in contexts:
    x.clear_flags()
    x.flags[_decimal.Subnormal] = True # one that has to stay
def works():
    x = c4.copy(); x.prec = 50
    assert str(x.sqrt(D(2))) == '1.4142135623730950488016887242096980785696718753769', x.sqrt(D(2))
    assert x.power(3, 1000, 7) == 4 and x.exp(0) == 1 and hash(D('2.5')) == hash(2.5) and x.remainder(3, 2) == 1
    assert str(D('1.25') * 4 + 7) == '12.00' and format(D(12345), ',.2f') == '12,345.00' and int(D('1e20')) == 10 ** 20
    x = _decimal.getcontext()
    assert x is c
    for x in contexts:
        x.clear_flags(); x.flags[_decimal.Subnormal] = True
`

// callOperation calls a function of decimalOperations in a Run that ends inside the
// operation: at the check after the given number of checks, or at the first one, with
// 0, as the context of the Run is done before the call. It returns the result.
func callOperation(t *testing.T, ts *ThreadState, op Value, checks int64) Value {
	t.Helper()
	items := asTuple(op).ObItem
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	PyThreadState_WatchContext(ts, ctx, time.Hour)
	defer func() {
		PyThreadState_SetMaxSteps(ts, 0, nil)
		PyThreadState_Cancellation(ts).Release()
		PyThreadState_UnwatchContext(ts)
	}()
	if checks > 0 {
		PyThreadState_SetMaxSteps(ts, checks, nil) // a check is a step
	} else {
		cancel()
		for !PyThreadState_CancelPending(ts) {
			time.Sleep(time.Millisecond)
		}
	}
	return PyObject_Call(ts, items[1], asTuple(PyTuple_Pack(items[2:]...)), nil)
}

// TestDecimalInterrupted: the end of a Run ends each operation on large Decimals,
// without an effect. An operation that does not check goes on for hours.
func TestDecimalInterrupted(t *testing.T) {
	g := newGILTest(t)
	ts := g.ts
	if err := g.run(ts, decimalOperations); err != "" {
		t.Fatal(err)
	}
	for list, places := range map[string][]int64{"slow": {1, 9, 70}, "short": {0}, "quick": {0}} {
		for _, op := range asList(g.get(list)).ObItem {
			name := asStr(asTuple(op).ObItem[0]).goString()
			t.Run(name, func(t *testing.T) {
				state := func() Value { return mustOK(t, ts, PyObject_Call(ts, g.get("state"), asTuple(op), nil)) }
				for _, checks := range places {
					before := state()
					if res := callOperation(t, ts, op, checks); !res.IsNULL() {
						if list == "quick" {
							t.Log("no check")
							continue
						}
						t.Fatalf("the operation returned a %s", Py_TYPE(res).TpName)
					}
					if !PyErr_ExceptionMatches(ts, PyExc_KeyboardInterrupt) {
						t.Errorf("the operation raised %s", formatExceptionForPanic(ts))
					}
					PyErr_Clear(ts)
					if PyObject_RichCompareBool(ts, before, state(), Py_EQ) != 1 {
						t.Errorf("stopped after %d checks, the operation changed an operand or a context", checks)
					}
				}
				if err := g.run(ts, "works()"); err != "" {
					t.Error(err)
					PyErr_Clear(ts)
				}
			})
		}
	}
}

// TestDecimalInterruptedMemory: an interrupted operation leaves no memory.
func TestDecimalInterruptedMemory(t *testing.T) {
	g := newGILTest(t)
	ts := g.ts
	if err := g.run(ts, decimalOperations); err != "" {
		t.Fatal(err)
	}
	heap := func() uint64 {
		var m runtime.MemStats
		runtime.GC()
		runtime.GC()
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	pass := func() {
		for _, op := range asList(g.get("slow")).ObItem {
			if res := callOperation(t, ts, op, 20); !res.IsNULL() {
				t.Errorf("an operation returned a %s", Py_TYPE(res).TpName)
			}
			PyErr_Clear(ts)
		}
	}
	// The first passes fill the cache of the transform's tables.
	pass()
	pass()
	before := heap()
	for range 5 {
		pass()
	}
	if after := heap(); after > before+8<<20 {
		t.Errorf("%d MB in use before, %d MB after", before>>20, after>>20)
	} else {
		t.Logf("%d kB in use before, %d kB after", before>>10, after>>10)
	}
}

// TestDecimalSignals: a handler that raises ends an operation, and after one
// that does not, which may use and change the context, the operation goes on to
// its result. Each check finds a signal: the handler sends the next one. One of eight
// calls the function handler of the program.
func TestDecimalSignals(t *testing.T) {
	g := newGILTest(t)
	ts := g.ts
	run := func(src string) {
		t.Helper()
		if err := g.run(ts, src); err != "" {
			t.Fatal(err)
		}
	}
	signals := 0
	if PyDict_SetItemString(ts, g.globals, "again", PyCFunction_NewEx(&PyMethodDef{MlName: "again", MlFlags: METH_VARARGS, MlMeth: methVarargs(func(ts *ThreadState, _ Value, args *TupleObject) Value {
		if signals++; signals%8 == 0 {
			if res := PyObject_Call(ts, g.get("handler"), args, nil); res.IsNULL() {
				return NULL
			}
		}
		if Is(g.get("signals"), Py_True) {
			PyErr_SetInterrupt(ts.interp)
		}
		return Py_None
	})}, NULL, NULL)) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	run(`
import _signal, _decimal
from _decimal import Decimal as D
old = _signal.getsignal(_signal.SIGINT)
def context(prec): return _decimal.Context(prec=prec, Emax=_decimal.MAX_EMAX, Emin=_decimal.MIN_EMIN)
c = context(3000)
_decimal.setcontext(c)
x, y = D('8301946275' * 40000), D('123456789' * 20000)
def work():
    m = c.copy(); m.prec = 300000
    return [c.exp(D(2)), c.ln(x), c.power(D(3), D('0.7')), m.sqrt(D(2)), m.multiply(x, y), m.divide(x, y), m.remainder(x, y), int(x), str(x), D(str(y)), hash(+x), c.power(x, 65537)]
want = work()
c.clear_flags()
calls, signals = 0, True
def handler(signum, frame):
    global calls
    calls += 1
    prec, c.prec = c.prec, 5
    if calls % 2: D(1) / D(3); D(2).sqrt()
    c.prec = prec
_signal.signal(_signal.SIGINT, again)
`)
	defer run("_signal.signal(_signal.SIGINT, old or _signal.SIG_DFL)")
	PyErr_SetInterrupt(ts.interp)
	run("got = work(); signals = False")
	run("assert got == want and calls > 100, (calls, [i for i, v in enumerate(want) if got[i] != v])")
	t.Logf("%d signals", signals)

	run(`
class Stop(Exception): pass
def handler(signum, frame):
    global calls
    calls += 1
    if calls == 20: raise Stop
big = context(3 * 10 ** 6)
c.clear_flags(); big.clear_flags()
calls, signals = 0, True
`)
	PyErr_SetInterrupt(ts.interp)
	run(`
try: big.sqrt(D(2))
except Stop as e: signals = False
else: raise AssertionError(calls)
assert not any(big.flags.values()) and not any(c.flags.values())
`)
}

// TestDecimalLongResults: the operations on large Decimals have the results
// of CPython, at the sizes where they begin to check and where their pieces
// end.
func TestDecimalLongResults(t *testing.T) {
	checkSameAsCPython(t, `
import hashlib, random, sys
from decimal import *
sys.set_int_max_str_digits(0)
r = random.Random(7)
def show(*a):
    print(*[hashlib.sha256(s.encode()).hexdigest()[:16] if len(s) > 60 else s for s in map(str, a)])
def number(n):
    s = ''.join(r.choice(r.choice(('0123456789', '9', '0'))) * r.randrange(1, 40) for _ in range(n // 10 + 1))
    s = str(r.randrange(1, 10)) + s[:n - 1]
    return Decimal((r.randrange(2), tuple(map(int, s)) if n < 5000 else (1,), 0)) if n < 5000 else Decimal(r.choice('+-') + s)
def flags(c):
    f = sorted(k.__name__ for k, v in c.flags.items() if v); c.clear_flags(); return f
def ops(c, x, y, z):
    yield c.add, x, y; yield c.subtract, x, z; yield c.multiply, x, y; yield c.divide, x, z; yield c.divide, z, x
    yield c.divide_int, x, z; yield c.remainder, x, z; yield c.remainder_near, x, z; yield c.divmod, x, z; yield c.fma, x, z, y
    yield c.compare, x, y; yield c.max, x, y; yield c.min_mag, x, y; yield c.quantize, x, z; yield c.plus, x; yield c.minus, y; yield c.abs, z
    yield c.normalize, x; yield c.to_integral_exact, y; yield c.next_plus, z; yield c.next_minus, z; yield c.next_toward, z, x
    yield c.shift, x, c.prec // 3; yield c.shift, x, -(c.prec // 3); yield c.rotate, x, c.prec // 3; yield c.scaleb, x, 17
    yield c.create_decimal, str(y); yield c.to_sci_string, x; yield c.to_eng_string, z
    yield hash, x; yield hash, z; yield x.compare_total, y; yield format, x, ',f'; yield format, z, '.5e'; yield int, y
for n in 1, 5, 19, 20, 38, 300, 2000, 4096, 9000, 14000, 30000, 57000, 100000, 200000:
    x, y, z = number(n), number(n), number(n // 2 + 1)
    x, y, z = (Context(prec=MAX_PREC, Emax=MAX_EMAX, Emin=MIN_EMIN).scaleb(v, -r.randrange(n)) for v in (x, y, z))
    for prec in n // 2 + 3, n + 7:
        c = Context(prec=prec, rounding=r.choice((ROUND_HALF_EVEN, ROUND_UP, ROUND_FLOOR, ROUND_05UP)), Emax=MAX_EMAX, Emin=MIN_EMIN, traps=[])
        for f, *a in ops(c, x, y, z):
            v = f(*a)
            show(n, prec, getattr(f, '__name__', f), *(v if isinstance(v, tuple) else (v,)), flags(c))
        if n <= 30000: show('sqrt', c.sqrt(abs(x)), flags(c), c.sqrt(c.multiply(z, z)), flags(c))
        if n <= 2000:
            small = z.scaleb(-z.adjusted(), Context(prec=MAX_PREC, Emax=MAX_EMAX, Emin=MIN_EMIN))
            show('exp', c.exp(small), flags(c), c.ln(abs(small)), flags(c), c.log10(abs(z)), flags(c), c.power(abs(small), small), flags(c), c.power(x, 77), flags(c))
bits = Decimal(''.join(r.choice('01') for _ in range(600000))); more = Decimal('1' * 550001)
c = Context(prec=590000, Emax=MAX_EMAX, Emin=MIN_EMIN, traps=[])
show(c.logical_and(bits, more), c.logical_or(bits, more), c.logical_xor(bits, more), c.logical_invert(bits), c.logical_invert(0), c.logical_and(bits, bits + 2), flags(c))
for n in 524287, 524288, 622591, 622592, 622593, 1245185:
    s = ''.join(r.choice('0123456789') for _ in range(50)) * (n // 50 + 1); s = '7' + s[:n - 1]
    x = Decimal(s); y = Decimal('-' + s[::-1].replace('0', '1', 1) + '.5e-7')
    c = Context(prec=n - 9, Emax=MAX_EMAX, Emin=MIN_EMIN, traps=[])
    show(n, x, y, c.add(x, y), c.subtract(y, x), c.multiply(x, 10 ** 30 + 7), c.divide(y, 7), +x == x, c.plus(y), c.quantize(y, Decimal('1e-3')), c.shift(x, -1), hash(x), hash(y), flags(c))
    show(c.divide_int(x, x - 1), c.remainder(x, x - 1), x < x + 1, x == Decimal(s + '.000'), Decimal(('1_' + s)), x.as_tuple() == Decimal(s).as_tuple(), format(x, ',.3f'), format(Decimal(5), '.%df' % n), format(Decimal('5e%d' % n), 'f'), format(x, '>%d' % (n + 9)))
    show(Decimal((1, (1, 2, 3) * (n // 3), 4)), c.create_decimal('NaN' + s), c.create_decimal('nan' + s[:n - 20]), flags(c), c.fma(x, 3, y), c.next_plus(x), c.normalize(Decimal(s + '000')), round(y, 2) if n < 0 else 0)
    for bad in s + 'x', s + '.1.2', s + 'e', s + 'e5e5', 'nan' + s + 'x':
        show(c.create_decimal(bad), flags(c))
m = Context(prec=400, Emax=MAX_EMAX, Emin=MIN_EMIN)
for n in 100, 255, 256, 390:
    x, y, z = (abs(number(n)) + 1 for _ in range(3))
    with localcontext(m):
        show(n, pow(x, y, z), pow(3, Decimal('1e300'), 7), pow(-x, y, z), m.power(x, Decimal(12345)))
`)
}

// TestDecimalFromRadix: the int of a Decimal is made of its words.
func TestDecimalFromRadix(t *testing.T) {
	ts := newTestThreadState(t)
	r := rand.New(rand.NewPCG(8, 9))
	for _, n := range []int{1, 2, longPieceRadix, longPieceRadix + 1, 2 * longPieceRadix, 2*longPieceRadix + 1, 7 * longPieceRadix, 9000} {
		words := make([]uint64, n)
		var digits strings.Builder
		for i := n - 1; i >= 0; i-- {
			words[i] = r.Uint64N(mpdec.MPD_RADIX)
			if i != n-1 && r.IntN(3) == 0 {
				words[i] = 0
			}
			text := new(big.Int).SetUint64(words[i]).String()
			digits.WriteString(strings.Repeat("0", mpdec.MPD_RDIGITS-len(text)) + text)
		}
		w := &longWork{ts: ts}
		if got := w.fromRadix(words); got.Cmp(longParse(digits.String(), 10)) != 0 {
			t.Errorf("%d words give another int", n)
		}
	}
}
