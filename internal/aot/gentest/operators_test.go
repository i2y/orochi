package gentest_test

import (
	"testing"

	"github.com/i2y/orochi/internal/aot/gentest"
)

// operatorsPrelude makes the operands of TestOperators.
const operatorsPrelude = `
import struct, sys, traceback
import opers
from opers import *

log = []

def fmt(v):
    if type(v) is float:
        return 'f' + struct.pack('<d', v).hex()
    if type(v) is tuple:
        return '(' + ', '.join(map(fmt, v)) + ')'
    if isinstance(v, Vec):
        return type(v).__name__ + fmt((v.x, v.y))
    if type(v) in (int, str, bool, list) or v is None or v is NotImplemented:
        return type(v).__name__ + ' ' + repr(v)
    return type(v).__name__

def show(name, call):
    try:
        r = fmt(call())
    except RecursionError as e:
        r = 'raises RecursionError ' + str(e)
    except Exception as e:
        r = 'raises ' + ''.join(traceback.format_exception(e))
    print(name, r, log)
    log.clear()

# Classes that the compiler does not know.
class Reflected(Vec):
    # On the right of a Vec these go first.
    def __radd__(self, other): log.append('radd'); return 'radd'
    def __rsub__(self, other): log.append('rsub'); return NotImplemented
    def __eq__(self, other): log.append('eq'); return NotImplemented
    def __gt__(self, other): log.append('gt'); return [1]
    def __le__(self, other): log.append('le'); raise ValueError('le')
class Same(Vec):
    pass
class Lazy(Vec):
    def __add__(self, other): log.append('add'); return NotImplemented
    def __mul__(self, k): log.append('mul'); return (k,)
    def __neg__(self): log.append('neg'); return NotImplemented
class Right:
    x = y = 1.0
    def __radd__(self, other): log.append('right'); return type(other).__name__
    def __rmul__(self, other): log.append('right mul'); return other
    def __rtruediv__(self, other): log.append('right div'); return NotImplemented
    def __eq__(self, other): log.append('right eq'); return 'eq'
    def __gt__(self, other): log.append('right gt'); return 0
class Duck:
    x = y = 2.0
class Metric(float):
    def __rmul__(self, other): log.append('metric'); return -1.0
    def __radd__(self, other): log.append('metric add'); return -2.0
class Listed(Vec):
    def __len__(self): log.append('len'); return 0
    def __iter__(self): return iter([1, 2])
class InDict(Any):
    # Operators do not look at the object's own attributes.
    def __init__(self, r): self.r = r; self.__add__ = lambda other: 'own'; self.__eq__ = lambda other: 'own'
class Hooked(Any):
    def __getattribute__(self, name): log.append(name); return object.__getattribute__(self, name)
class Number(Bits, int):
    # A float does the operation with an int itself.
    def __new__(cls, n): return int.__new__(cls, n)
class Fraction(Bits, float):
    def __new__(cls, n): return float.__new__(cls, n)
class Sequence(Any, list):
    pass
class Truth:
    def __init__(self, v): self.v = v
    def __bool__(self): log.append('bool'); return self.v

def vecs():
    return [Vec(1.0, 2.0), Vec(1.0, 2.0), Vec(-3.0, 0.0), Vec(1, 2), Near(1.0, 2.0, 0.5), Near(1.25, 2.0, 0.5), Reflected(1.0, 2.0),
            Same(1.0, 2.0), Lazy(1.0, 2.0), Listed(1.0, 2.0)]

def anys():
    return [Any(NotImplemented), Any(None), Any(5), Any(2.5), Any(True), Any('s'), Any([1]), Any(Truth(False)), Any(Truth(True)),
            InDict(NotImplemented), InDict(7), Hooked(8), Sequence(NotImplemented), Sequence(9)]

def others():
    return [1, 2.5, True, None, 'text', [1, 2], (1.0,), {}, Right(), Duck(), Metric(2.0), Vec(1.0, 2.0), Any(NotImplemented), Any(3), object()]

def vec_calls():
    for a in vecs():
        for b in vecs():
            for f in (vec_add, vec_sub, vec_eq, vec_cmp, tried):
                show(f.__name__, lambda: f(a, b))
            show('vec_mixed', lambda: vec_mixed(a, b, 0.5))
        for b in others():
            for f in (vec_add, vec_sub, vec_eq, vec_cmp, vec_scale, vec_div, tried):
                show(f.__name__, lambda: f(a, b))
        for k in (0.0, 0.5, 3, float('nan')):
            show('vec_scale', lambda: vec_scale(a, k))
            show('vec_div', lambda: vec_div(a, k))
        show('vec_scaled', lambda: vec_scaled(a))
        show('vec_neg', lambda: vec_neg(a))
    for a in (None, 1, Right(), Duck()):
        for f in (vec_add, vec_sub, vec_eq, vec_cmp, tried):
            show(f.__name__, lambda: f(a, Vec(1.0, 1.0)))
        show('vec_neg', lambda: vec_neg(a))
        show('vec_scaled', lambda: vec_scaled(a))
    show('vec_walk', lambda: vec_walk(200))

def any_calls():
    for a in anys():
        for b in others() + anys():
            for f in (any_add, any_mul, any_eq, any_lt):
                show(f.__name__, lambda: f(a, b))
        for f in (any_neg, int_add_any, float_lt_any, str_add_any, none_eq_any, list_add_any):
            show(f.__name__, lambda: f(a))
    for a in (1, 2.5, None, Vec(1.0, 2.0), Metric(1.0)):
        for f in (any_neg, int_add_any, float_lt_any, str_add_any, none_eq_any, list_add_any):
            show(f.__name__, lambda: f(a))

def bits_calls():
    for n in (0, 5, -9, 2**62, 2**70):
        for k in (0, 3, 64, 2**65):
            show('bits', lambda: bits(Bits(n), k))
            show('bits_cmp', lambda: bits_cmp(Bits(n), k))
    for a in (Bits(3), Number(3), Fraction(3), Any(1), 4, 2.5):
        show('float_mul_bits', lambda: float_mul_bits(a))
`

// TestOperators does the operators of instances in compiled code: of the classes
// that it expects and of others, on both sides.
func TestOperators(t *testing.T) {
	prog := operatorsPrelude + `
for i in range(2):
    vec_calls(); any_calls(); bits_calls()
    for f in (deep_add, deep_eq, deep_mul):
        show(f.__name__, lambda: f(Deep(), 40))
`
	want, c := kernelCompare(t, prog)
	for _, n := range forced {
		compareMixed(t, prog, want, n)
	}
	mods, reports := pickCorpus(t)
	for i, m := range mods {
		if m.Name != gentest.OperatorsModule {
			continue
		}
		for _, fn := range reports[i].Accepted() {
			if c.entries[funcIndex(m.Name+"."+fn.QualName)] == 0 {
				t.Errorf("the compiled code of %s did not run", fn.QualName)
			}
		}
	}
}

// TestOperatorChanges replaces the methods of operators while they are in use,
// also while one runs.
func TestOperatorChanges(t *testing.T) {
	kernelCompare(t, operatorsPrelude+`
def few():
    a, b, n = Vec(1.0, 2.0), Vec(3.0, 4.0), Near(1.0, 2.0, 0.5)
    for f, *args in [(vec_add, a, b), (vec_add, a, n), (vec_add, n, a), (vec_sub, a, b), (vec_scale, a, 2.0), (vec_scaled, a), (vec_neg, a),
                     (vec_eq, a, b), (vec_eq, a, n), (vec_cmp, a, b), (vec_div, a, 0.0), (vec_div, a, 2.0), (vec_mixed, a, b, 0.5), (vec_walk, 5),
                     (any_add, Any(4), a), (any_add, Any(NotImplemented), a), (int_add_any, Any(4)), (tried, a, b)]:
        show(f.__name__, lambda: f(*args))

def keep(name): return lambda self, *args: log.append(name) or 1.0
few(); few()
for cls, name, v in [
    (Vec, '__add__', keep('add')), (Vec, '__add__', None), (Vec, '__add__', lambda self, other: NotImplemented), (Vec, '__add__', staticmethod(lambda *a: len(a))),
    (Vec, '__radd__', keep('radd')), (Near, '__radd__', keep('near radd')), (Near, '__radd__', None), (Near, '__add__', Vec.__add__),
    (Vec, '__add__', Near.__add__), (Vec, '__add__', Any.__add__), (Vec, '__sub__', Vec.__add__), (Vec, '__mul__', keep('mul')), (Vec, '__rmul__', keep('rmul')), (Vec, '__neg__', keep('neg')),
    (Vec, '__neg__', None), (Vec, '__eq__', keep('eq')), (Vec, '__eq__', None), (Vec, '__eq__', object.__eq__), (Vec, '__lt__', keep('lt')),
    (Vec, '__gt__', keep('gt')), (Vec, '__iadd__', keep('iadd')), (Any, '__add__', keep('any add')), (Any, '__radd__', None),
]:
    print('--', cls.__name__, name)
    old = cls.__dict__.get(name, few)
    setattr(cls, name, v)
    few(); few()
    if old is few: delattr(cls, name)
    else: setattr(cls, name, old)
    few()
for cls, name in [(Vec, '__add__'), (Near, '__radd__'), (Near, '__eq__'), (Vec, '__eq__'), (Vec, '__neg__'), (Any, '__add__')]:
    print('-- without', cls.__name__, name)
    old = cls.__dict__[name]
    delattr(cls, name)
    few(); few()
    setattr(cls, name, old)
    few()
code = Vec.__add__.__code__
Vec.__add__.__code__ = Vec.__sub__.__code__
few()
Vec.__add__.__code__ = code
few()

# A method that replaces itself, or the class of an operand, while it runs.
class Switch:
    def __init__(self, what): self.what = what
    @property
    def x(self): self.what(self); return 1.0
    y = 2.0
def swap(o):
    log.append('swap')
    Vec.__add__ = lambda self, other: NotImplemented
def become(o):
    log.append('become')
    o.__class__ = Duck
add = Vec.__add__
for what in (swap, become):
    for i in range(3):
        o = Switch(what)
        show('vec_add', lambda: vec_add(Vec(1.0, 1.0), o))
        show('vec_add', lambda: vec_add(Vec(1.0, 1.0), o))
        Vec.__add__ = add
def frames(o):
    f = sys._getframe(1)
    names = []
    while f: names.append((f.f_code.co_name, f.f_lineno)); f = f.f_back
    log.append(names)
show('vec_add', lambda: vec_add(Vec(1.0, 1.0), Switch(frames)))
show('vec_mixed', lambda: vec_mixed(Vec(1.0, 1.0), Switch(frames), 0.5))
`)
}

// TestOperatorRecursion lets the methods of operators call themselves up to the
// limit of the Python calls, and to that of the C recursion, which the
// interpreter counts for them and not for other methods: it has to be the same
// depth.
func TestOperatorRecursion(t *testing.T) {
	kernelCompare(t, operatorsPrelude+`
def deepest(f, below):
    # The first depth that raises, and what.
    low, high = 1, below
    while low < high:
        n = (low + high) // 2
        try: f(Deep(), n)
        except RecursionError as e: high, why = n, str(e)
        else: low = n + 1
    return low, why
def inside(k, call):
    return call() if k == 0 else inside(k - 1, call)
for limit, below in [(300, 1000), (1000, 3000), (40000, 30000)]:
    sys.setrecursionlimit(limit)
    for f in (deep_add, deep_eq, deep_mul):
        print(limit, f.__name__, deepest(f, below))
        print(limit, f.__name__, inside(150, lambda: deepest(f, below)))
        print(limit, f.__name__, sorted([0], key=lambda x: print(deepest(f, below))))
`)
}
