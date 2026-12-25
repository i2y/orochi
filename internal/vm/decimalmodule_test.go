package vm

// Tests of the _decimal module: Python programs that use decimal run
// with orochi and with CPython 3.14, whose outputs must be the same.
// (A copy of zlibmodule_test.go's harness.)

import (
	"bytes"
	"fmt"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
)

// decimalStartupImports reports whether the start-up installs the import
// system, so that a program run by runOrochi imports decimal.
var decimalStartupImports = sync.OnceValue(func() bool {
	_, _, status := runOrochi("import decimal\n")
	return status == 0
})

// checkDecimalProgram runs src, which imports decimal, with orochi and
// with CPython 3.14 and fails the test when their standard output or
// error differ.
func checkDecimalProgram(t *testing.T, src string) {
	t.Helper()
	if decimalStartupImports() {
		checkSameAsCPython(t, src)
		return
	}
	wantOut, wantErr, _ := runCPythonFull(t, src)
	gotOut, gotErr := runDecimalProgram(t, src)
	if gotOut != wantOut {
		t.Errorf("stdout differs:\n%s", lineDiff(gotOut, wantOut))
	}
	if gotErr != wantErr {
		t.Errorf("stderr differs:\n%s", lineDiff(gotErr, wantErr))
	}
}

// runDecimalProgram runs src in the __main__ module of a new interpreter
// whose sys.modules has _decimal and _thread (see checkDecimalProgram),
// and returns what it wrote to the standard output and error.
func runDecimalProgram(t *testing.T, src string) (string, string) {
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
		for _, m := range []struct {
			name string
			init func(*ThreadState) Value
		}{{"_decimal", PyInit__decimal}, {"_thread", PyInit__thread}} {
			mod := m.init(ts)
			if mod.IsNULL() || _PyImport_SetModuleString(ts, m.name, mod) < 0 {
				failure = "module " + m.name + ": " + formatExceptionForPanic(ts)
				return
			}
		}
		PyRun_SimpleStringFlags(ts, []byte(src), nil)
		Py_FinalizeEx(ts)
	}()
	if failure != "" {
		t.Fatalf("%s\nstdout:\n%s\nstderr:\n%s", failure, stdout.String(), stderr.String())
	}
	return stdout.String(), stderr.String()
}

// decimalPrelude defines show(label, f), which prints the label and the
// repr of f()'s result, or the type and message of its exception.
const decimalPrelude = `import decimal
from decimal import Decimal, Context, localcontext, getcontext, setcontext

def show(label, f):
    try:
        print(label, repr(f()))
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

`

func TestDecimalArithmeticRoundingModes(t *testing.T) {
	checkDecimalProgram(t, decimalPrelude+`
for rounding in ['ROUND_HALF_EVEN','ROUND_HALF_UP','ROUND_HALF_DOWN','ROUND_UP',
                 'ROUND_DOWN','ROUND_CEILING','ROUND_FLOOR','ROUND_05UP']:
    c = Context(prec=5, rounding=rounding)
    for a, b in [('2.500001','3'), ('9.99999','1.00001'), ('1','3'), ('-7.5','2')]:
        for op in ['add','subtract','multiply','divide']:
            show(rounding+':'+op+':'+a+','+b, lambda c=c,a=a,b=b,op=op: getattr(c,op)(Decimal(a),Decimal(b)))
`)
}

func TestDecimalArithmeticPrecisions(t *testing.T) {
	checkDecimalProgram(t, decimalPrelude+`
for prec in [1, 2, 9, 19, 28, 38, 100]:
    c = Context(prec=prec)
    show('p%d:div' % prec, lambda c=c: c.divide(Decimal(1), Decimal(7)))
    show('p%d:mul' % prec, lambda c=c: c.multiply(Decimal('123456789012345678901234567890'), Decimal('98765432109876543210987654321')))
    show('p%d:add' % prec, lambda c=c: c.add(Decimal('1e-50'), Decimal('1e50')))
    show('p%d:sqrt' % prec, lambda c=c: c.sqrt(Decimal(2)))
`)
}

func TestDecimalHugeTinyExponents(t *testing.T) {
	checkDecimalProgram(t, decimalPrelude+`
show('huge', lambda: Decimal('1e999999999') + Decimal('1e-999999999'))
show('huge2', lambda: Decimal('9.999e999999999') * Decimal('9.999e999999999'))
show('tiny', lambda: Decimal('1e-999999999') * Decimal('1e-999999999'))
show('etiny', lambda: Decimal('1e-999999999') / Decimal('1e28'))
show('clamp', lambda: Context(prec=3, Emax=5, clamp=1).plus(Decimal('1.23e5')))
show('maxprec', lambda: Decimal('1e999999999999999999'))
show('maxemax', lambda: Decimal('1e1000000000000000000'))
show('subnorm', lambda: Context(prec=3, Emin=-2).divide(Decimal('1e-1'), Decimal('1e4')))
`)
}

func TestDecimalNaNInf(t *testing.T) {
	checkDecimalProgram(t, decimalPrelude+`
for s in ['NaN', '-NaN', 'sNaN', '-sNaN', 'NaN123', 'sNaN456', 'NaN0', 'NaN007', 'Infinity', '-Infinity']:
    d = Decimal(s)
    print(s, '->', str(d), repr(d))
    show(s+':add', lambda d=d: d + 1)
    show(s+':mul0', lambda d=d: d * 0)
    show(s+':copyabs', lambda d=d: d.copy_abs())
show('inf-inf', lambda: Decimal('Infinity') - Decimal('Infinity'))
show('inf/inf', lambda: Decimal('Infinity') / Decimal('Infinity'))
show('0*inf', lambda: Decimal(0) * Decimal('Infinity'))
show('snan-quiet', lambda: Decimal('sNaN') + Decimal(1))
show('nan-payload-add', lambda: Decimal('NaN12') + Decimal('NaN34'))
show('nan-payload-int', lambda: Decimal('NaN12') + 3)
`)
}

func TestDecimalSignalsTraps(t *testing.T) {
	checkDecimalProgram(t, decimalPrelude+`
from decimal import InvalidOperation, DivisionByZero, Overflow, Underflow, Subnormal, Inexact, Rounded, Clamped, FloatOperation
c = Context()
print('default traps', sorted(s.__name__ for s in c.traps if c.traps[s]))
show('div0-trapped', lambda: Decimal(1) / Decimal(0))
show('inv-trapped', lambda: Decimal('Infinity') - Decimal('Infinity'))
c.traps[InvalidOperation] = False
setcontext(c)
show('inv-untrapped', lambda: Decimal('Infinity') - Decimal('Infinity'))
print('flag set', bool(getcontext().flags[InvalidOperation]))
getcontext().clear_flags()
print('flag cleared', not bool(getcontext().flags[InvalidOperation]))
show('div0-untrapped', lambda: Context(traps={DivisionByZero: 0}).divide(Decimal(1), Decimal(0)))
show('ovf', lambda: Context(Emax=2).multiply(Decimal('9e2'), Decimal(10)))
c2 = Context(Emax=2)
c2.traps[Overflow] = False
show('ovf-untrapped', lambda c2=c2: c2.multiply(Decimal('9e2'), Decimal(10)))
show('float-op', lambda: Decimal(1) + 1.5)
show('float-op-ctx', lambda: Context().add(Decimal(1), 1.5))
`)
}

func TestDecimalQuantizeIntegral(t *testing.T) {
	checkDecimalProgram(t, decimalPrelude+`
from decimal import ROUND_HALF_EVEN, ROUND_HALF_UP, ROUND_DOWN, ROUND_UP, ROUND_CEILING, ROUND_FLOOR, ROUND_05UP, ROUND_HALF_DOWN
show('q1', lambda: Decimal('1.23456789').quantize(Decimal('0.01')))
show('q2', lambda: Decimal('1.5').quantize(Decimal('1')))
show('q3', lambda: Decimal('2.5').quantize(Decimal('1')))
show('q4', lambda: Decimal('0.5').quantize(Decimal('1'), rounding=ROUND_HALF_UP))
show('q5', lambda: Decimal('-0.5').quantize(Decimal('1'), rounding=ROUND_CEILING))
show('q6', lambda: Decimal('1e5').quantize(Decimal('0.001')))
show('qerr', lambda: Decimal('123456').quantize(Decimal('0.01')))
show('qnan', lambda: Decimal('NaN').quantize(Decimal('1')))
show('qinf', lambda: Decimal('Inf').quantize(Decimal('1')))
show('qinf2', lambda: Decimal('Inf').quantize(Decimal('Inf')))
for mode in [ROUND_HALF_EVEN, ROUND_HALF_UP, ROUND_HALF_DOWN, ROUND_UP, ROUND_DOWN, ROUND_CEILING, ROUND_FLOOR, ROUND_05UP]:
    for v in ['2.5', '3.5', '-2.5', '2.5001', '2.4999', '0.5', '1.05']:
        show('ti:%s:%s' % (mode, v), lambda mode=mode, v=v: Decimal(v).to_integral_value(rounding=mode))
show('exact', lambda: Decimal('1.1').to_integral_exact())
show('round2', lambda: round(Decimal('123.456'), 2))
show('roundneg', lambda: round(Decimal('123.456'), -2))
show('round0', lambda: round(Decimal('123.5')))
show('floor', lambda: Decimal('-1.5').__floor__())
show('ceil', lambda: Decimal('-1.5').__ceil__())
`)
}

func TestDecimalTranscendentals(t *testing.T) {
	checkDecimalProgram(t, decimalPrelude+`
for prec in [9, 28, 50]:
    c = Context(prec=prec)
    for v in ['2', '0.5', '10', '0']:
        show('sqrt:%d:%s' % (prec, v), lambda c=c, v=v: c.sqrt(Decimal(v)))
        show('exp:%d:%s' % (prec, v), lambda c=c, v=v: c.exp(Decimal(v)))
        show('ln:%d:%s' % (prec, v), lambda c=c, v=v: c.ln(Decimal(v)))
        show('log10:%d:%s' % (prec, v), lambda c=c, v=v: c.log10(Decimal(v)))
show('pow1', lambda: Decimal(2) ** Decimal('0.5'))
show('pow2', lambda: Decimal(2) ** -3)
show('pow3', lambda: Decimal('1.5') ** 10)
show('pow4', lambda: pow(Decimal(2), Decimal(10), 100))
show('pow5', lambda: Decimal('-2') ** Decimal('0.5'))
show('powint', lambda: Context().power(Decimal(2), 100))
show('expneg', lambda: Decimal('-100').exp())
show('lnbig', lambda: Decimal('1e100').ln())
show('ln0', lambda: Decimal(0).ln())
show('lnneg', lambda: Decimal(-1).ln())
`)
}

func TestDecimalComparisons(t *testing.T) {
	checkDecimalProgram(t, decimalPrelude+`
from fractions import Fraction
pairs = [(Decimal('1.5'), 1), (Decimal('1.5'), 2), (Decimal('1.5'), 1.5),
         (Decimal('0.5'), 0.5), (Decimal('NaN'), 1), (Decimal('Infinity'), 1e308),
         (Decimal('1'), Fraction(1,1)), (Decimal('0.5'), Fraction(1,2)),
         (Decimal('0.3'), Fraction(3,10)), (Decimal('2'), Fraction(4,2))]
for a, b in pairs:
    for op in ['<','<=','==','!=','>','>=']:
        show('%r %s %r' % (a,op,b), lambda a=a,b=b,op=op: eval('a '+op+' b'))
show('mixed-eq', lambda: Decimal('1.0') == 1)
show('mixed-float', lambda: Decimal('0.1') < 0.2)
show('total', lambda: Decimal('-NaN').compare_total(Decimal('1')))
show('total2', lambda: Decimal('1.0').compare_total(Decimal('1.00')))
show('total3', lambda: Decimal('-0').compare_total(Decimal('0')))
show('sig', lambda: Decimal('1').compare_signal(Decimal('NaN')))
show('totalsorted', lambda: sorted([Decimal('2'), Decimal('NaN'), Decimal('-Inf'), Decimal('0')], key=lambda d: d.compare_total(d)))
`)
}

func TestDecimalHash(t *testing.T) {
	checkDecimalProgram(t, decimalPrelude+`
from fractions import Fraction
for v in ['0', '1', '-1', '1.0', '100', '0.5', '-0.5', '12345678901234567890']:
    d = Decimal(v)
    print(v, hash(d) == hash(int(d)) if v.find('.') < 0 else hash(d), hash(d))
print('floathash', hash(Decimal('0.5')) == hash(0.5), hash(Decimal('1.5')) == hash(1.5))
print('frachash', hash(Decimal('0.5')) == hash(Fraction(1,2)))
print('useinset', len({Decimal('1'), 1, Decimal('1.0'), 1.0, Fraction(1,1)}))
print('hashnan-noraise', isinstance(hash(Decimal('NaN')), int))
print('hashnan-payload', isinstance(hash(Decimal('NaN123')), int))
show('hashsnan', lambda: hash(Decimal('sNaN')))
print('hashinf', hash(Decimal('Infinity')) == hash(float('inf')))
print('hashneginf', hash(Decimal('-Infinity')) == hash(float('-inf')))
print('hashnegzero', hash(Decimal('-0')) == hash(0))
`)
}

func TestDecimalStrReprFormat(t *testing.T) {
	checkDecimalProgram(t, decimalPrelude+`
for v in ['0', '-0', '0.00', '-0.0', '1', '123456789012345678901234567890',
          '0.000001', '1E-7', '1E+7', '123.456', '-123.456', '1.2300',
          'NaN', 'sNaN12', 'Infinity', '-Infinity', '1e-999999999']:
    d = Decimal(v)
    print(v, '|', str(d), '|', repr(d), '|', d.to_eng_string())
c = Context(capitals=0)
setcontext(c)
print('caps0', str(Decimal('1E+5')), repr(Decimal('Infinity')), Decimal('1e5').to_eng_string())
setcontext(Context())
specs = ['', '.2f', '010.2f', ',.2f', '+.1e', '.3E', '.2g', '5', '<5', '^6', '=6',
         '.2%', 'f', '010f', ',f', '0=+10', '*>8', '*<8', '*^8', ',', '.0f',
         '.1f', '.3g', '.0e', '>+10', '01>10', '.1%', '.2f', 'z.1f', ' ,.2f', '+.0e']
for spec in specs:
    for v in ['12.345', '-12.345', '0', '-0', '1234567.891', '0.000012345']:
        show('fmt:%s:%s' % (spec, v), lambda spec=spec, v=v: format(Decimal(v), spec))
show('fmtE', lambda: format(Decimal('1.5'), 'E'))
show('fmtF', lambda: format(Decimal('Inf'), 'f'))
show('fmtnan', lambda: format(Decimal('NaN'), '010f'))
show('fmtsnan', lambda: format(Decimal('-sNaN'), '+f'))
show('fmtbad', lambda: format(Decimal('1'), 'xyzzy'))
show('fmtwidth', lambda: format(Decimal('12345'), '20,.2f'))
show('fmtzero', lambda: format(Decimal('-123.45'), '010.2f'))
`)
}

func TestDecimalPickleCopy(t *testing.T) {
	checkDecimalProgram(t, decimalPrelude+`
import pickle, copy
for proto in range(pickle.HIGHEST_PROTOCOL + 1):
    for v in ['0', '-0', '12.34', '-3.141590000', '1e-999', 'Infinity', 'NaN', '-NaN123']:
        d = Decimal(v)
        e = pickle.loads(pickle.dumps(d, proto))
        print(proto, v, str(e), type(e).__name__, d.compare_total(e) == 0)
d = Decimal('12.34')
print('copy', copy.copy(d) is d, copy.deepcopy(d) == d)
show('deepcopymemo', lambda: copy.deepcopy(d, {}))
show('reduce', lambda: d.__reduce__())
c = Context(prec=5)
show('ctxreduce', lambda: pickle.loads(pickle.dumps(c)).prec)
show('ctxrt', lambda: pickle.loads(pickle.dumps(c)))
`)
}

func TestDecimalContextBehavior(t *testing.T) {
	checkDecimalProgram(t, decimalPrelude+`
c = getcontext()
print('prec', c.prec, type(c.prec).__name__)
print('copy-same', c.copy() is c)
c2 = c.copy()
c2.prec = 5
print('copy-indep', c.prec != c2.prec)
with localcontext() as lc:
    lc.prec = 9
    print('inside', getcontext().prec, getcontext() is lc)
print('restored', getcontext().prec)
with localcontext(Context(prec=7)) as lc2:
    print('inside2', getcontext().prec)
print('restored2', getcontext().prec)
with localcontext(prec=11, rounding='ROUND_FLOOR') as lc3:
    print('inside3', getcontext().prec, getcontext().rounding)
print('restored3', getcontext().prec)
import contextvars
def worker():
    with localcontext() as wc:
        wc.prec = 42
        print('worker', getcontext().prec)
import threading
th = threading.Thread(target=worker)
th.start(); th.join()
print('main-unafected', getcontext().prec)
show('setcontext-bad', lambda: setcontext(42))
show('ctx-badkw', lambda: Context(prec=-1))
show('ctx-emax-bad', lambda: Context(Emax=-1))
show('ctx-rounding-bad', lambda: Context(rounding='BOGUS'))
show('ctx-create', lambda: Context(prec=5).create_decimal('1.23456789'))
show('ctx-create-str', lambda: Context(prec=5).create_decimal('99999'))
show('apply', lambda: Context(prec=5)._apply(Decimal('1.23456789')))
print('repr', repr(Context()))
print('etiny-etop', Context(prec=5, Emin=-10, Emax=10).Etiny(), Context(prec=5, Emin=-10, Emax=10).Etop())
`)
}

func TestDecimalConstructorsErrors(t *testing.T) {
	checkDecimalProgram(t, decimalPrelude+`
show('tuple1', lambda: Decimal((0, (1,2,3), -2)))
show('tuple2', lambda: Decimal((1, (4,5,6), 3)))
show('tuple3', lambda: Decimal((0, (), 0)))
show('tuple-nan', lambda: Decimal((0, (1,2), 'n')))
show('tuple-inf', lambda: Decimal((1, (), 'F')))
show('tuple-badsign', lambda: Decimal((2, (1,), 0)))
show('tuple-badtype', lambda: Decimal((0, [1,2], 0)))
show('tuple-baddigit', lambda: Decimal((0, (1,'x'), 0)))
show('tuple-long', lambda: Decimal((0, (1,2), 0, 0)))
show('int', lambda: Decimal(123456789012345678901234567890))
show('negint', lambda: Decimal(-42))
show('float', lambda: Decimal(0.1))
show('float2', lambda: Decimal(1.1))
show('float-inf', lambda: Decimal(float('inf')))
show('float-nan', lambda: Decimal(float('nan')))
show('str-underscore', lambda: Decimal('1_000.5'))
show('str-space', lambda: Decimal('  12.5  '))
show('str-bad', lambda: Decimal('xyz'))
show('str-empty', lambda: Decimal(''))
show('str-dot', lambda: Decimal('.'))
show('str-exp-bad', lambda: Decimal('1e'))
show('str-nan-full', lambda: Decimal('-nan'))
show('str-inf-full', lambda: Decimal('INFINITY'))
show('str-snan', lambda: Decimal('snan42'))
show('bool', lambda: Decimal(True))
show('none', lambda: Decimal(None))
show('list', lambda: Decimal([]))
show('dec', lambda: Decimal(Decimal('1.5')))
show('ctx-construct', lambda: Decimal('1.23456789', Context(prec=3)))
show('trunc-input', lambda: Decimal('1e999999999999999999999'))
show('huge-payload', lambda: Decimal('NaN' + '1' * 100))
class D(Decimal):
    pass
show('subclass', lambda: D('1.5') + D('2.5'))
show('subclass-type', lambda: type(D('1') + D('2')).__name__)
show('subclass-conv', lambda: Decimal(D('3.5')))
`)
}

func TestDecimalMiscOps(t *testing.T) {
	checkDecimalProgram(t, decimalPrelude+`
show('logand', lambda: Decimal('101').logical_and(Decimal('110')))
show('logor', lambda: Decimal('101').logical_or(Decimal('110')))
show('logxor', lambda: Decimal('101').logical_xor(Decimal('110')))
show('loginv', lambda: Decimal('101').logical_invert())
show('logbad', lambda: Decimal('102').logical_and(Decimal('1')))
show('rotate', lambda: Decimal('12345').rotate(2))
show('rotneg', lambda: Decimal('12345').rotate(-1))
show('shift', lambda: Decimal('12345').shift(2))
show('shiftneg', lambda: Decimal('12345').shift(-2))
show('scaleb', lambda: Decimal('1.5').scaleb(3))
show('scaleb2', lambda: Decimal('1.5').scaleb(-3))
show('logb', lambda: Decimal('123.45').logb())
show('logb0', lambda: Decimal('0').logb())
show('nclass', lambda: Decimal('-1.5e-10').number_class())
show('nclass0', lambda: Decimal('0').number_class())
show('adjusted', lambda: Decimal('123.45').adjusted())
show('min', lambda: Decimal('1').min(Decimal('NaN')))
show('max', lambda: Decimal('1').max(Decimal('NaN')))
show('minmag', lambda: Decimal('-2').min_mag(Decimal('1')))
show('maxmag', lambda: Decimal('-2').max_mag(Decimal('1')))
show('nextplus', lambda: Decimal('1').next_plus())
show('nextminus', lambda: Decimal('1').next_minus())
show('nexttoward', lambda: Decimal('1').next_toward(Decimal('2')))
show('nextinf', lambda: Decimal('Infinity').next_plus())
show('fma', lambda: Decimal('2').fma(Decimal('3'), Decimal('4')))
show('fmainf', lambda: Decimal('0').fma(Decimal('Inf'), Decimal('1')))
show('canon', lambda: Decimal('1.5').canonical())
show('sameq', lambda: Decimal('1.5').same_quantum(Decimal('2.5')))
show('sameq2', lambda: Decimal('1.5').same_quantum(Decimal('2.50')))
show('copyneg', lambda: Decimal('1.5').copy_negate())
show('copysign', lambda: Decimal('1.5').copy_sign(Decimal('-1')))
show('comparenan', lambda: Decimal('1').compare(Decimal('NaN')))
show('radix', lambda: Decimal(1).radix())
show('isnormal', lambda: Decimal('1').is_normal())
show('issubnormal', lambda: Context(prec=3, Emin=-1).divide(Decimal('0.1'), Decimal(1000)).is_subnormal())
show('conj', lambda: Decimal('1.5').conjugate())
show('pos', lambda: +Decimal('1.234567891234567891234567891'))
show('neg', lambda: -Decimal('1.5'))
show('absv', lambda: abs(Decimal('-1.5')))
show('intconv', lambda: int(Decimal('-1.5')))
show('floatconv', lambda: float(Decimal('1.5')))
show('complexconv', lambda: complex(Decimal('1.5')))
show('trunc', lambda: Decimal('-1.5').__trunc__())
show('realimag', lambda: (Decimal('1.5').real, Decimal('1.5').imag))
show('asratio', lambda: Decimal('0.5').as_integer_ratio())
show('asratio2', lambda: Decimal('-1.25').as_integer_ratio())
show('astuple', lambda: Decimal('-12.30').as_tuple())
show('astuple0', lambda: Decimal('0').as_tuple())
show('fromfloat', lambda: Decimal.from_float(0.1))
show('fromfloat-type', lambda: type(Decimal.from_float(0.5)).__name__)
show('divmod', lambda: divmod(Decimal('7'), Decimal('2')))
show('mod', lambda: Decimal('7') % Decimal('2'))
show('modneg', lambda: Decimal('-7') % Decimal('2'))
show('remnear', lambda: Decimal('7').remainder_near(Decimal('2')))
show('round-half-arith', lambda: Decimal('0.5') / Decimal('2'))
show('mixed-int-arith', lambda: Decimal('1.5') + 2)
show('mixed-rint-arith', lambda: 2 + Decimal('1.5'))
show('mixed-float-arith', lambda: Decimal('1.5') + 0.5)
show('bool-of', lambda: bool(Decimal('0.0')))
show('bool-nan', lambda: bool(Decimal('NaN')))
`)
}

// The argument parsers of _decimal.c pass no function name, so arity and
// keyword errors name no function.
func TestDecimalArgumentErrorMessages(t *testing.T) {
	checkDecimalProgram(t, decimalPrelude+`
d = Decimal('1.5')
c = Context(prec=5)
for label, f in [
    ('Decimal-many', lambda: Decimal(1, None, 3)),
    ('Decimal-kw', lambda: Decimal(foo=1)),
    ('Context-many', lambda: Context(1, 2, 3, 4, 5, 6, 7, 8, 9)),
    ('Context-kw', lambda: Context(foo=1)),
    ('Context-dup', lambda: Context(1, prec=2)),
    ('localcontext-many', lambda: localcontext(1, 2, 3, 4, 5, 6, 7, 8, 9, 10)),
    ('localcontext-kw', lambda: localcontext(foo=1)),
    ('create-many', lambda: c.create_decimal(1, 2)),
    ('format-none', lambda: d.__format__()),
    ('format-many', lambda: d.__format__(1, 2, 3)),
    ('round-many', lambda: d.__round__(1, 2)),
    ('compare-none', lambda: d.compare()),
    ('compare-kw', lambda: d.compare(Decimal(1), rounding='ROUND_UP')),
    ('compare-dup', lambda: d.compare(Decimal(1), other=Decimal(2))),
    ('same_quantum-many', lambda: d.same_quantum(1, 2, 3)),
    ('normalize-many', lambda: d.normalize(1, 2)),
    ('normalize-kw', lambda: d.normalize(foo=1)),
    ('to_integral-many', lambda: d.to_integral(1, 2, 3)),
    ('to_integral_exact-kw', lambda: d.to_integral_exact(foo=1)),
    ('to_integral_value-kw', lambda: d.to_integral_value(foo=1)),
    ('quantize-none', lambda: d.quantize()),
    ('quantize-many', lambda: d.quantize(1, 2, 3, 4)),
    ('quantize-kw', lambda: d.quantize(1, foo=1)),
    ('ctx-quantize-1', lambda: c.quantize(1)),
    ('ctx-power-none', lambda: c.power()),
    ('ctx-power-kw', lambda: c.power(1, 2, foo=3)),
    ('ctx-add-1', lambda: c.add(1)),
    ('ctx-fma-2', lambda: c.fma(1, 2)),
    ('sqrt-many', lambda: d.sqrt(1, 2)),
    ('max-none', lambda: d.max()),
    ('fma-1', lambda: d.fma(1)),
    ('is_normal-many', lambda: d.is_normal(1, 2)),
    ('number_class-kw', lambda: d.number_class(foo=1)),
    ('to_eng_string-many', lambda: d.to_eng_string(1, 2)),
    ('copy_sign-none', lambda: d.copy_sign()),
    ('compare_total-none', lambda: d.compare_total()),
]:
    show(label, f)
`)
}

// Context.power(a, b, None) is a two-argument power, as in _decimal.c.
func TestDecimalContextPowerNoneModulo(t *testing.T) {
	checkDecimalProgram(t, decimalPrelude+`
c = Context(prec=5)
show('pos-none', lambda: c.power(2, 10, None))
show('kw-none', lambda: c.power(2, 10, modulo=None))
show('kw-names', lambda: c.power(a=Decimal(3), b=Decimal(2), modulo=None))
show('mod', lambda: c.power(2, 10, 7))
show('mod-kw', lambda: c.power(2, 10, modulo=7))
show('mod-bad', lambda: c.power(2, 10, 'x'))
show('mod-float', lambda: c.power(2, 10, 1.5))
show('pow-none', lambda: pow(Decimal(2), 10, None))
show('pow-mod', lambda: pow(Decimal(2), 10, 7))
`)
}

// Decimal.__complex__ is complex(float(self), 0).
func TestDecimalComplex(t *testing.T) {
	checkDecimalProgram(t, decimalPrelude+`
import cmath
for v in ['1.5', '-0', '0', '1e400', '-1e400', 'Infinity', '-Infinity', 'NaN', '-NaN', 'NaN123', '1e-400', '123456789012345678901234567890']:
    show('complex-' + v, lambda v=v: complex(Decimal(v)))
    show('dunder-' + v, lambda v=v: Decimal(v).__complex__())
show('snan', lambda: complex(Decimal('sNaN')))
show('snan-dunder', lambda: Decimal('sNaN').__complex__())
show('args', lambda: Decimal(1).__complex__(1))
show('type', lambda: type(Decimal('2.5').__complex__()).__name__)
show('imag', lambda: complex(Decimal('2.5')).imag)
show('two-arg', lambda: complex(Decimal('2.5'), 1))
show('cmath', lambda: cmath.sqrt(Decimal('-4')))
show('cmath-phase', lambda: cmath.phase(Decimal('-4')))
show('has', lambda: hasattr(Decimal, '__complex__'))
class Sub(Decimal): pass
show('sub', lambda: complex(Sub('7.25')))
`)
}

// Decimal.__reduce__ builds the string with dec_str, so it follows the
// current context's capitals.
func TestDecimalReduceCapitals(t *testing.T) {
	checkDecimalProgram(t, decimalPrelude+`
import pickle, copy
d = Decimal('1e5')
show('default', lambda: d.__reduce__())
with localcontext() as ctx:
    ctx.capitals = 0
    show('lower', lambda: d.__reduce__())
    show('lower-str', lambda: str(d))
    show('lower-repr', lambda: repr(d))
    show('lower-nan', lambda: Decimal('NaN123').__reduce__())
    show('lower-inf', lambda: Decimal('-Infinity').__reduce__())
    show('lower-sub', lambda: type(d.__reduce__()[1][0]).__name__)
    show('lower-rt', lambda: pickle.loads(pickle.dumps(d)))
    show('lower-copy', lambda: copy.copy(d))
    class Sub(Decimal): pass
    show('lower-subtype', lambda: Sub('1.5e-7').__reduce__())
    show('lower-pickle-sub', lambda: type(pickle.loads(pickle.dumps(Sub('1.5e-7')))).__name__)
show('after', lambda: d.__reduce__())
for proto in range(pickle.HIGHEST_PROTOCOL + 1):
    show('proto%d' % proto, lambda: pickle.loads(pickle.dumps(Decimal('-1.5E+30'), proto)))
`)
}

// Decimal.quantize validates the rounding before it converts the exponent
// operand, as dec_mpd_qquantize does.
func TestDecimalQuantizeErrorOrder(t *testing.T) {
	checkDecimalProgram(t, decimalPrelude+`
d = Decimal('1.2345')
c = Context(prec=3)
show('both-bad', lambda: d.quantize('x', rounding='bogus'))
show('rounding-bad', lambda: d.quantize(Decimal('0.1'), rounding='bogus'))
show('rounding-int', lambda: d.quantize(Decimal('0.1'), rounding=1))
show('exp-bad', lambda: d.quantize('x'))
show('exp-float', lambda: d.quantize(1.5))
show('exp-none', lambda: d.quantize(None, rounding='ROUND_UP'))
show('positional', lambda: d.quantize(1.5, 'bogus'))
show('ctx-bad', lambda: d.quantize(Decimal('0.1'), context=1))
show('ctx-bad-both', lambda: d.quantize('x', 'bogus', 3))
show('ok', lambda: d.quantize(Decimal('0.01'), rounding='ROUND_UP'))
show('ok-kw', lambda: d.quantize(exp=Decimal('0.01'), rounding='ROUND_DOWN', context=c))
show('ok-int', lambda: d.quantize(1))
show('ctx-method', lambda: c.quantize(d, Decimal('0.01')))
show('ctx-method-bad', lambda: c.quantize(d, 'x'))
`)
}

// Decimal.__sizeof__ is the instance size plus the coefficient words that
// do not fit the four static words of the object.
func TestDecimalSizeof(t *testing.T) {
	checkDecimalProgram(t, decimalPrelude+`
for v in ['0', '1', '-1.5', '1e-400', 'NaN', 'sNaN', 'Infinity', 'NaN123', '9' * 19, '9' * 57, '9' * 76,
          '9' * 77, '9' * 95, '9' * 96, '1.' + '1' * 150, '1' * 400]:
    show('sizeof-%s' % v[:12], lambda v=v: Decimal(v).__sizeof__())
class Sub(Decimal): pass
show('sub', lambda: Sub('1.5').__sizeof__())
show('sub-long', lambda: Sub('9' * 77).__sizeof__())
show('basicsize', lambda: (Decimal.__basicsize__, Context.__basicsize__, type(localcontext()).__basicsize__))
show('unbound', lambda: Decimal.__sizeof__(Decimal('3.25')))
show('sum', lambda: (Decimal('1.5') + Decimal('2.5')).__sizeof__())
show('div', lambda: Context(prec=100).divide(1, 3).__sizeof__())
`)
}

// The types the module creates from specs have __module__ in their dicts.
func TestDecimalTypeModuleAttribute(t *testing.T) {
	checkDecimalProgram(t, decimalPrelude+`
c = getcontext()
for t in [Decimal, Context, type(c.flags).__bases__[0], type(localcontext()), decimal.DecimalTuple,
          decimal.DecimalException, decimal.Overflow, decimal.InvalidOperation, decimal.FloatOperation]:
    print(t.__name__, t.__module__, t.__qualname__, '__module__' in vars(t), repr(t))
show('dict-module', lambda: (vars(Decimal)['__module__'], vars(Context)['__module__']))
class Sub(Decimal): pass
show('sub', lambda: (Sub.__module__, '__module__' in vars(Sub), Sub.__qualname__))
`)
}

// __format__: the format string is a C string for libmpdec (an embedded
// NUL ends it, a leading NUL is the fill character), the override dict is
// validated as mpd_validate_lconv does, and the deprecated 'N' type warns
// with the 3.14 message.
func TestDecimalFormatCStringsAndOverride(t *testing.T) {
	checkDecimalProgram(t, decimalPrelude+`
import warnings
v = Decimal('1234567.891')
for spec in ['10\x00', '>\x00', '.2f\x00junk', '\x00>10.2f\x00junk', '\x00>10.2f', '\x00<10.2f', '\x00^10.2f',
             '\x00=10.2f', '\x00>10,.2f', '\x00', '\x00f', '\x00\x00', '\x00,', 'a\x00', '\x00\x00>10', '\x00>10\x00f',
             '€>12.2f', '\ud800', '\x00\ud800']:
    show('fmt-%r' % spec, lambda spec=spec: format(v, spec))
    show('fmt-neg-%r' % spec, lambda spec=spec: format(-v, spec))
show('nan-fill', lambda: format(Decimal('NaN'), '\x00>10'))
show('inf-fill', lambda: format(Decimal('-Inf'), '\x00=10'))
for o in [{}, {'decimal_point': ','}, {'decimal_point': ',', 'thousands_sep': '.', 'grouping': '\3\3'},
          {'decimal_point': '', 'thousands_sep': '', 'grouping': ''}, {'decimal_point': 'abcd'},
          {'decimal_point': 'abcde'}, {'thousands_sep': 'abcd'}, {'thousands_sep': 'abcde'}, {'thousands_sep': ''},
          {'decimal_point': 1}, {'thousands_sep': 1}, {'grouping': 1}, {'grouping': b'\3'}, {'grouping': [3]},
          {'grouping': '\xff'}, {'grouping': '\x7f'}, {'grouping': '\x80'}, {'grouping': '\x03\x00\x03'},
          {'grouping': '\x00'}, {'decimal_point': '€', 'thousands_sep': 'é', 'grouping': '\3'},
          {'decimal_point': '\ud800'}, {'decimal_point': None}, {'foo': 1}, {'decimal_point': '\x00'},
          {'decimal_point': 'a\x00b'}, {'thousands_sep': ',', 'grouping': '\x03'}, [], None, 1, 'x']:
    # (libmpdec counts a multi-character separator as one character
    # when it pads.)
    for spec in ['f', ',.2f', 'n', '020,.2f', '\x00^20,.2f', '*^20n', '*>30,.2f', '030n']:
        show('override-%s-%r' % (spec.replace('\x00', 'NUL'), o), lambda spec=spec, o=o: v.__format__(spec, o))
w = Decimal('123456789' * 40)
for g in ['\x7f', '\3\x7f', '\x7f\3', '\xff', '\3\xff', '\x80', '\x7e']:
    for spec in ['n', '0450n', '450n']:
        show('long-%s-%r' % (spec, g), lambda spec=spec, g=g: w.__format__(spec, {'thousands_sep': ',', 'grouping': g}))
show('arity', lambda: v.__format__('f', {}, 1))
show('nostr', lambda: v.__format__(1))
show('bytes', lambda: v.__format__(b'f'))
show('kw', lambda: v.__format__(format_spec='f'))
for spec in ['N', '.2N', '10N', ',N', 'nN', 'n']:
    with warnings.catch_warnings(record=True) as w:
        warnings.simplefilter('always')
        show('N-%s' % spec, lambda spec=spec: format(v, spec))
        print([(x.category.__name__, str(x.message)) for x in w])
`)
}

// Decimal.imag is an exact Decimal even for a subclass; the other results
// of the methods keep the exact type too.
func TestDecimalImagTypeOfSubclass(t *testing.T) {
	checkDecimalProgram(t, decimalPrelude+`
class Sub(Decimal):
    pass
s = Sub('12.5')
show('imag', lambda: (s.imag, type(s.imag).__name__))
show('real', lambda: (s.real, type(s.real).__name__, s.real is s))
show('conjugate', lambda: (type(s.conjugate()).__name__, s.conjugate() is s))
show('canonical', lambda: type(s.canonical()).__name__)
show('abs', lambda: type(abs(s)).__name__)
show('copy_abs', lambda: type(s.copy_abs()).__name__)
show('radix', lambda: type(s.radix()).__name__)
show('max', lambda: type(s.max(1)).__name__)
show('ctx-radix', lambda: type(Context().radix()).__name__)
show('imag-plain', lambda: (Decimal('3').imag, type(Decimal('3').imag).__name__))
`)
}

// Decimal.as_integer_ratio reduces with the int GCD, so long coefficients
// are fast.
func TestDecimalAsIntegerRatioLong(t *testing.T) {
	checkDecimalProgram(t, decimalPrelude+`
import random
rng = random.Random(7)
decimal.getcontext().prec = 100000
for n in (5, 50, 500, 5000, 30000):
    d = Decimal('-1.' + ''.join(rng.choice('0123456789') for _ in range(n)))
    num, den = d.as_integer_ratio()
    print(n, num.bit_length(), den.bit_length(), num % 1000003, den % 1000003, num < 0)
for s in ['0.5', '-0.5', '12.50', '1e3', '-1e-3', '0e5', '-0', '1.1', '25e-2', '3.14159']:
    show('ratio-' + s, lambda s=s: Decimal(s).as_integer_ratio())
`)
}

// TestDecimalSignalDictInit checks the items of a signal dict whose
// __bool__ calls __init__ of the dict, which takes its flags. CPython
// crashes there.
func TestDecimalSignalDictInit(t *testing.T) {
	checkRaisesHere(t, `
import _decimal
class B:
    def __bool__(self):
        traps.__init__()
        return True
def t(f, *args):
    try: print(f(*args))
    except Exception as e: print(type(e).__name__, e)
c = _decimal.Context()
traps = c.traps
t(traps.__setitem__, _decimal.Inexact, B())
t(len, traps)
t(c.divide, 1, 4)
c = _decimal.Context()
traps = c.traps
d = dict(traps)
d[_decimal.Inexact] = B()
t(lambda: traps == d)
t(lambda: traps != d)
`, `ValueError invalid signal dict
ValueError invalid signal dict
0.25
ValueError invalid signal dict
ValueError invalid signal dict
`)
	checkSameAsCPython(t, `
import _decimal
c = _decimal.Context()
f = c.flags
print(f.__init__(1, a=2), len(c.traps), f'{type(f).__init__}'[:55])
for g in lambda: f[_decimal.Inexact], lambda: f.__setitem__(_decimal.Inexact, 1), lambda: len(f), lambda: list(f), \
        f.copy, lambda: repr(f), lambda: f == dict(c.traps), lambda: f != c.traps, lambda: f < c.traps, \
        lambda: c.traps == f, lambda: c.traps < f, lambda: f == f, lambda: c, lambda: c.divide(1, 3), c.copy:
    try: print(g())
    except Exception as e: print(type(e).__name__, e)
c.flags = c.traps
print(c.flags == c.traps, c.flags == dict(c.traps), c.flags != dict(c.traps))
`)
}

// TestDecimalStateFails checks the import of _decimal with other modules in
// the place of those that it takes its base classes and functions from.
func TestDecimalStateFails(t *testing.T) {
	const prologue = `
import sys, types, collections, collections.abc, numbers
def fail(name, **attributes):
    saved = sys.modules[name]
    module = types.ModuleType(name)
    vars(module).update(attributes)
    sys.modules[name] = module
    try: import _decimal
    except Exception as e: print(type(e).__name__, e)
    else: print('imported')
    sys.modules[name] = saved
`
	checkSameAsCPython(t, prologue+`
fail('collections', abc=collections.abc)
fail('collections', abc=collections.abc, namedtuple=5)
fail('collections.abc')
fail('collections.abc', MutableMapping=5)
fail('numbers')
fail('numbers', Rational=5, Number=5)
import _decimal
print(_decimal.Decimal(1) / 4, _decimal.Decimal(1) == 1)
`)
	// CPython takes any object for the type and crashes.
	checkRaisesHere(t, prologue+`
fail('collections', abc=collections.abc, namedtuple=lambda *args: 5)
class Meta(type):
    def __new__(cls, *args): return 5
fail('collections.abc', MutableMapping=type.__new__(Meta, 'M', (), {}))
import _decimal
print(_decimal.Decimal(1) / 4, _decimal.Decimal(1) == 1)
`, `TypeError collections.namedtuple() must return a type, not int
TypeError SignalDict must be a type, not int
0.25 True
`)
}

// TestDecimalLargestPrecision: operations whose result has as many digits as
// the precision raise MemoryError with the largest one.
func TestDecimalLargestPrecision(t *testing.T) {
	checkDecimalProgram(t, decimalPrelude+`
import decimal
c = Context(prec=decimal.MAX_PREC, Emax=decimal.MAX_EMAX, Emin=decimal.MIN_EMIN)
for f in c.logical_invert, c.next_plus, c.next_minus, c.sqrt:
    for x in 0, 1, 2, 10:
        if f == c.logical_invert or x == 2:
            show(f.__name__ + str(x), lambda: f(x))
for x in '-1', '1.5', 'inf', 'nan':
    show('invert ' + x, lambda: c.logical_invert(Decimal(x)))
show('invert of a method', lambda: Decimal(1).logical_invert(context=c))
show('shift', lambda: c.shift(1, 10 ** 17))
show('rotate', lambda: c.rotate(1, 10 ** 17))
show('divide', lambda: c.divide(1, 3))
show('quantize', lambda: c.quantize(1, Decimal('1e-' + str(10 ** 17))))
`)
}
