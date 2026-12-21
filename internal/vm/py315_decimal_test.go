package vm

import "testing"

// Differential tests of the methods of _decimal against CPython 3.15, whose
// clinic wrappers (clinic/_decimal.c.h) give 114 of them the calling
// convention METH_METHOD | METH_FASTCALL | METH_KEYWORDS. The module is
// imported directly: orochi's decimal.py is the one of 3.14.

// TestPy315DecimalMethodTables compares, for every method of Decimal and
// Context, the type of the bound method (a builtin_method for the methods
// that take their defining class, whose __doc__ is None), its __doc__ and
// its __text_signature__, unbound and bound, then the module functions and
// the docstrings of the types of the module.
func TestPy315DecimalMethodTables(t *testing.T) {
	checkSameAsCPython315(t, `
import _decimal
from _decimal import Decimal, Context

def desc(o):
    return (type(o).__name__, o.__doc__ is None, getattr(o, '__text_signature__', 'noattr'))

c = Context()
x = Decimal('1.5')
for owner, inst in ((Decimal, x), (Context, c)):
    print(owner.__name__, sorted(owner.__dict__))
    for name in sorted(owner.__dict__):
        raw = owner.__dict__[name]
        unbound = getattr(owner, name)
        bound = getattr(inst, name)
        print(owner.__name__, name, type(raw).__name__, desc(unbound), desc(bound))
        if hasattr(raw, '__text_signature__') or hasattr(unbound, '__text_signature__'):
            print('  doc', repr(raw.__doc__) if hasattr(raw, '__doc__') else None, repr(unbound.__doc__), repr(bound.__doc__))
for name in ('getcontext', 'setcontext', 'localcontext', 'IEEEContext', '__getattr__'):
    f = getattr(_decimal, name)
    print('module', name, desc(f), repr(f.__doc__), repr(f.__text_signature__))
for t in (Decimal, Context, type(c.flags).__mro__[1], type(_decimal.localcontext()), _decimal.DecimalTuple):
    print('type', t.__name__, repr(t.__doc__), repr(t.__text_signature__), t.__module__, t.__qualname__)
print(repr(Decimal.__new__.__doc__), repr(Context.__init__.__doc__), repr(Context.__init__.__text_signature__))
for t in (Decimal, Context, type(_decimal.localcontext())):
    print(t.__name__, sorted(k for k in t.__dict__ if k.startswith('__')))
`)
}

// TestPy315DecimalMethodCalls calls every method of Decimal and Context
// with valid arguments, with too few, too many and unexpected keyword
// arguments, unbound and with another self, and the clinic keyword forms,
// the class methods, __format__, __round__, divmod and create_decimal.
func TestPy315DecimalMethodCalls(t *testing.T) {
	checkSameAsCPython315(t, `
import _decimal
from _decimal import Decimal, Context

def show(label, f):
    try:
        r = f()
    except BaseException as e:
        print(label, 'EXC', type(e).__name__, e)
    else:
        print(label, type(r).__name__, r if not isinstance(r, Decimal) else str(r))

D = Decimal
x = D('1.5')
o = D('0.25')
t = D('2')
cx = Context(prec=9)

# valid arguments of each method of Decimal: positional, keyword
DEC = {
    'exp': ((), {}), 'ln': ((), {}), 'log10': ((), {}), 'next_minus': ((), {}), 'next_plus': ((), {}),
    'normalize': ((), {}), 'sqrt': ((), {}), 'logb': ((), {}), 'logical_invert': ((D('101'),), {}) ,
    'number_class': ((), {}), 'to_eng_string': ((), {}), 'is_normal': ((), {}), 'is_subnormal': ((), {}),
    'to_integral': ((), {}), 'to_integral_exact': ((), {}), 'to_integral_value': (('ROUND_UP',), {}),
    'compare': ((o,), {}), 'compare_signal': ((o,), {}), 'max': ((o,), {}), 'max_mag': ((o,), {}),
    'min': ((o,), {}), 'min_mag': ((o,), {}), 'next_toward': ((o,), {}), 'remainder_near': ((o,), {}),
    'compare_total': ((o,), {}), 'compare_total_mag': ((o,), {}), 'copy_sign': ((o,), {}),
    'same_quantum': ((o,), {}), 'logical_and': ((D('101'),), {}), 'logical_or': ((D('101'),), {}),
    'logical_xor': ((D('101'),), {}), 'rotate': ((D(1),), {}), 'scaleb': ((D(2),), {}), 'shift': ((D(1),), {}),
    'quantize': ((D('0.1'),), {}), 'fma': ((o, t), {}),
    'is_canonical': ((), {}), 'is_finite': ((), {}), 'is_infinite': ((), {}), 'is_nan': ((), {}),
    'is_qnan': ((), {}), 'is_snan': ((), {}), 'is_signed': ((), {}), 'is_zero': ((), {}),
    'adjusted': ((), {}), 'canonical': ((), {}), 'conjugate': ((), {}), 'radix': ((), {}),
    'copy_abs': ((), {}), 'copy_negate': ((), {}), 'as_tuple': ((), {}), 'as_integer_ratio': ((), {}),
    '__copy__': ((), {}), '__deepcopy__': (({},), {}), '__format__': (('.3f',), {}), '__reduce__': ((), {}),
    '__round__': ((), {}), '__ceil__': ((), {}), '__floor__': ((), {}), '__trunc__': ((), {}),
    '__complex__': ((), {}), '__sizeof__': ((), {}),
}
# Context methods
d1, d2, d3 = D('1.5'), D('2.25'), D('3')
CTX = {}
for n in ('abs', 'exp', 'ln', 'log10', 'minus', 'next_minus', 'next_plus', 'normalize', 'plus', 'to_integral',
          'to_integral_exact', 'to_integral_value', 'sqrt', 'is_canonical', 'is_finite', 'is_infinite', 'is_nan',
          'is_normal', 'is_qnan', 'is_signed', 'is_snan', 'is_subnormal', 'is_zero', '_apply', 'canonical',
          'copy_abs', 'copy_decimal', 'copy_negate', 'logb', 'number_class', 'to_sci_string', 'to_eng_string'):
    CTX[n] = ((d1,), {})
CTX['logical_invert'] = ((D('101'),), {})
for n in ('add', 'compare', 'compare_signal', 'divide', 'divide_int', 'divmod', 'max', 'max_mag', 'min', 'min_mag',
          'multiply', 'next_toward', 'quantize', 'remainder', 'remainder_near', 'subtract', 'compare_total',
          'compare_total_mag', 'copy_sign', 'same_quantum'):
    CTX[n] = ((d1, d2), {})
for n in ('logical_and', 'logical_or', 'logical_xor'):
    CTX[n] = ((D('101'), D('110')), {})
for n in ('rotate', 'scaleb', 'shift'):
    CTX[n] = ((d1 if n == 'scaleb' else D('123'), D(1)), {})
CTX['power'] = ((d1, d2), {})
CTX['fma'] = ((d1, d2, d3), {})
for n in ('Etiny', 'Etop', 'radix', 'clear_flags', 'clear_traps', 'copy', '__copy__', '__reduce__'):
    CTX[n] = ((), {})
CTX['create_decimal'] = (('1.234',), {})
CTX['create_decimal_from_float'] = ((1.25,), {})

def run(owner, inst, table):
    names = sorted(k for k, v in owner.__dict__.items()
                   if type(v).__name__ == 'method_descriptor')
    missing = [n for n in names if n not in table]
    extra = [n for n in table if n not in names]
    print(owner.__name__, 'missing', missing, 'extra', extra)
    for n in names:
        if n not in table:
            continue
        args, kw = table[n]
        m = getattr(inst, n)
        show('%s.%s ok' % (owner.__name__, n), lambda: m(*args, **kw))
        if args:
            show('%s.%s few' % (owner.__name__, n), lambda: m(*args[:-1]))
        show('%s.%s none' % (owner.__name__, n), lambda: m())
        show('%s.%s many' % (owner.__name__, n), lambda: m(*args, 1, 2, 3, 4, 5, 6))
        show('%s.%s one-more' % (owner.__name__, n), lambda: m(*args, 1))
        show('%s.%s badkw' % (owner.__name__, n), lambda: m(*args, zzz=1))
        show('%s.%s badkw-only' % (owner.__name__, n), lambda: m(zzz=1))
        show('%s.%s unbound-none' % (owner.__name__, n), lambda: getattr(owner, n)())
        show('%s.%s unbound-ok' % (owner.__name__, n), lambda: getattr(owner, n)(inst, *args))
        show('%s.%s unbound-wrongself' % (owner.__name__, n), lambda: getattr(owner, n)(object(), *args))

run(Decimal, x, DEC)
run(Context, cx, CTX)
# keyword forms of the clinic parameters
for n, kw in (('exp', dict(context=cx)), ('compare', dict(other=o, context=cx)), ('fma', dict(other=o, third=t, context=cx)),
              ('quantize', dict(exp=D('0.1'), rounding='ROUND_UP', context=cx)), ('to_integral_value', dict(rounding='ROUND_UP', context=cx)),
              ('to_integral', dict(context=cx)), ('is_normal', dict(context=cx)), ('number_class', dict(context=cx)),
              ('exp', dict(context=5)), ('compare', dict(other=o, context='x')), ('quantize', dict(exp=o, rounding='nope')),
              ('exp', dict(context=None)), ('max', dict(other=1, context=None)), ('copy_sign', dict(other=1.5)),
              ('compare_total', dict(other='1')), ('same_quantum', dict(other=2, context=cx))):
    show('kw ' + n + repr(sorted(kw)), lambda: getattr(x, n)(**kw))
for n, a, kw in (('power', (d1, 2), {}), ('power', (d1,), dict(b=2)), ('power', (), dict(a=d1, b=2, modulo=None)),
                 ('power', (D(3), 2, 5), {}), ('power', (D(3), 2), dict(modulo=5)), ('power', (d1, 'x'), {})):
    show('ctx %s%r%r' % (n, a, sorted(kw)), lambda: getattr(cx, n)(*a, **kw))
# classmethods
for n in ('from_float', 'from_number'):
    f = getattr(Decimal, n)
    show(n + ' ok', lambda: f(1.5))
    show(n + ' kw', lambda: f(f=1.5) if n == 'from_float' else f(number=1))
    show(n + ' none', lambda: f())
    show(n + ' two', lambda: f(1, 2))
    show(n + ' bad', lambda: f('1'))
    class Sub(Decimal): pass
    show(n + ' sub', lambda: type(getattr(Sub, n)(1)).__name__)
    show(n + ' sub-inst', lambda: type(getattr(Sub(3), n)(1)).__name__)
show('format kw', lambda: x.__format__(format_spec='f'))
show('format int', lambda: x.__format__(1))
show('format override', lambda: x.__format__('n', {'decimal_point': ',', 'thousands_sep': '.', 'grouping': '\3'}))
show('format override bad', lambda: x.__format__('n', 1))
show('format 3', lambda: x.__format__('f', {}, 1))
show('round ok', lambda: [x.__round__(), x.__round__(1), D('15').__round__(-1)])
show('round none', lambda: x.__round__(None))
show('round str', lambda: x.__round__('1'))
show('round kw', lambda: x.__round__(ndigits=1))
show('round big', lambda: x.__round__(2**100))
show('round builtin', lambda: [round(x), round(x, 0), round(x, None)])
show('deepcopy kw', lambda: x.__deepcopy__(memo={}))
show('deepcopy none', lambda: x.__deepcopy__())
show('divmod kw', lambda: cx.divmod(x=d1, y=d2))
show('divmod ok', lambda: cx.divmod(d1, d2))
show('create_decimal kw', lambda: cx.create_decimal(num=1))
show('create_decimal many', lambda: cx.create_decimal(1, 2))
show('create_decimal none', lambda: cx.create_decimal())
show('create_decimal big', lambda: cx.create_decimal('123456789012345'))
`)
}

// TestPy315DecimalContextPredicates checks the Context predicates
// is_finite, is_infinite, is_nan, is_qnan, is_snan, is_signed, is_zero and
// the other is_ methods with Decimals, ints and wrong types.
func TestPy315DecimalContextPredicates(t *testing.T) {
	checkSameAsCPython315(t, `
from _decimal import Decimal, Context
import _decimal

def show(label, f):
    try:
        r = f()
    except BaseException as e:
        print(label, 'EXC', type(e).__name__, e)
    else:
        print(label, type(r).__name__, r)

for n in ('is_finite', 'is_infinite', 'is_nan', 'is_qnan', 'is_snan', 'is_signed', 'is_zero', 'is_normal', 'is_subnormal', 'is_canonical'):
    m = getattr(Context(), n)
    print(n, type(m).__name__, m.__doc__ is None, m.__text_signature__, Context.__dict__[n].__text_signature__)

class Odd:
    def __repr__(self): return 'Odd()'
vals = [Decimal('1.5'), Decimal('0'), Decimal('-0'), Decimal('NaN'), Decimal('-NaN'), Decimal('sNaN'), Decimal('Infinity'),
        Decimal('-Infinity'), Decimal('1E-1000000'), Decimal('1E+100'), 0, 1, -7, 10**30, True,
        1.5, '1', None, 1j, Odd(), (1,), [1]]
c = Context(prec=5, Emin=-10, Emax=10)
for name in ('is_finite', 'is_infinite', 'is_nan', 'is_qnan', 'is_snan', 'is_signed', 'is_zero',
             'is_normal', 'is_subnormal', 'is_canonical'):
    f = getattr(c, name)
    for v in vals:
        show('%s(%r)' % (name, v), lambda: f(v))
    show(name + ' kw', lambda: f(x=1))
    show(name + ' none', lambda: f())
    show(name + ' two', lambda: f(1, 2))
    show(name + ' badkw', lambda: f(1, y=2))
    d = Decimal('1.5')
    if name not in ('is_canonical',):
        g = getattr(d, name, None)
        if g:
            show('D.' + name, lambda: g())
`)
}

// TestPy315DecimalIEEEContext checks that IEEEContext converts bits as
// Argument Clinic's Py_ssize_t converter does: __index__ is used, anything
// else is a TypeError of the converter.
func TestPy315DecimalIEEEContext(t *testing.T) {
	checkSameAsCPython315(t, `
from _decimal import Decimal, Context
import _decimal

def show(label, f):
    try:
        r = f()
    except BaseException as e:
        print(label, 'EXC', type(e).__name__, e)
    else:
        print(label, type(r).__name__, r)

# IEEEContext
class Idx:
    def __init__(self, v): self.v = v
    def __index__(self): return self.v
class IdxStr:
    def __index__(self): return 'x'
class Int:
    def __int__(self): return 64
class Boom:
    def __index__(self): raise KeyError('boom')
for label, v in (('str', '3'), ('str64', '64'), ('idx64', Idx(64)), ('idx0', Idx(0)), ('idxneg', Idx(-32)), ('idxbig', Idx(2**100)),
                 ('idxstr', IdxStr()), ('int', Int()), ('boom', Boom()), ('float', 64.0), ('none', None), ('true', True), ('bytes', b'64'),
                 ('32', 32), ('64', 64), ('96', 96), ('128', 128), ('160', 160), ('512', 512), ('544', 544), ('0', 0), ('33', 33), ('-1', -1),
                 ('max', 2**63 - 1), ('min', -2**63), ('over', 2**63), ('int32', 2**31), ('int32-1', 2**31 - 1), ('list', [32])):
    show('IEEEContext ' + label, lambda: _decimal.IEEEContext(v).prec)
show('IEEEContext none', lambda: _decimal.IEEEContext())
show('IEEEContext kw', lambda: _decimal.IEEEContext(bits=32))
show('IEEEContext two', lambda: _decimal.IEEEContext(32, 1))
show('IEEEContext repr', lambda: repr(_decimal.IEEEContext(64)))
`)
}

// TestPy315DecimalContextCopyReduce checks the messages of Context.copy,
// __copy__ and __reduce__ for positional and keyword arguments.
func TestPy315DecimalContextCopyReduce(t *testing.T) {
	checkSameAsCPython315(t, `
from _decimal import Decimal, Context
import _decimal

def show(label, f):
    try:
        r = f()
    except BaseException as e:
        print(label, 'EXC', type(e).__name__, e)
    else:
        print(label, type(r).__name__, r)

# Context.__copy__ and __reduce__
import copy, pickle
cc = Context(prec=7, rounding='ROUND_UP', Emin=-9, Emax=9, capitals=0, clamp=1, flags=[_decimal.Inexact], traps=[_decimal.Overflow])
for name in ('__copy__', '__reduce__', 'copy'):
    m = getattr(cc, name)
    show(name + ' ok', lambda: repr(m()) if name == 'copy' else str(type(m()).__name__))
    show(name + ' pos', lambda: m(1))
    show(name + ' pos2', lambda: m(1, 2))
    show(name + ' kw', lambda: m(a=1))
    show(name + ' kw2', lambda: m(a=1, b=2))
    show(name + ' posandkw', lambda: m(1, a=1))
    show(name + ' unbound', lambda: getattr(Context, name)(cc, 1))
    show(name + ' unboundkw', lambda: getattr(Context, name)(cc, a=1))
show('copy.copy', lambda: repr(copy.copy(cc)))
show('copy.deepcopy', lambda: repr(copy.deepcopy(cc)))
show('pickle', lambda: repr(pickle.loads(pickle.dumps(cc))))
show('reduce value', lambda: repr(cc.__reduce__()))
`)
}

// TestPy315DecimalSignalDictMixin checks the slots of SignalDictMixin: C's
// spec gives it signaldict_init and no tp_new, so its dict has __init__ and
// not __new__, a bare instance is an invalid signal dict, and __init__
// detaches the flags of a context.
func TestPy315DecimalSignalDictMixin(t *testing.T) {
	checkSameAsCPython315(t, `
import decimal
S = type(decimal.getcontext().flags).__mro__[1]
print(S.__name__, sorted(S.__dict__))
print(S.__init__ is object.__init__, S.__new__ is object.__new__)
s = S(1, 2, x=3)
for f in (repr, len, list):
    try:
        print(f(s))
    except Exception as e:
        print(type(e).__name__, e)
c = decimal.Context()
c.flags.__init__()
try:
    print(repr(c.flags))
except Exception as e:
    print(type(e).__name__, e)
print(c.traps[decimal.InvalidOperation])
`)
}

// TestPy315DecimalContextManagerType checks that the type of
// localcontext() cannot be instantiated, as its spec says.
func TestPy315DecimalContextManagerType(t *testing.T) {
	checkSameAsCPython315(t, `
import decimal
M = type(decimal.localcontext())
print(M.__name__, sorted(M.__dict__))
for args in [(), (1,), (decimal.Context(),)]:
    try:
        M(*args)
    except TypeError as e:
        print(type(e).__name__, e)
`)
}
