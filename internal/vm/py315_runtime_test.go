package vm

import "testing"

// runtimeShow defines show(), which prints what a call returns or raises,
// so that the programs below compare results and error messages with
// CPython's.
const runtimeShow = `
def show(label, f, *a, **k):
    try:
        r = f(*a, **k)
    except BaseException as e:
        print(label, 'raises', type(e).__name__, e)
    else:
        print(label, 'returns', repr(r))
`

func TestRuntimeGCStatsFields(t *testing.T) {
	checkSameAsCPython(t, runtimeShow+`
import gc
st = gc.get_stats()
print(len(st))
for d in st:
    print(list(d), [type(v).__name__ for v in d.values()])
infos = []
def cb(phase, info):
    infos.append((phase, dict(info)))
gc.callbacks.append(cb)
gc.collect(0)
gc.callbacks.remove(cb)
for phase, info in infos[:2]:
    print(phase, list(info), [type(v).__name__ for v in info.values()], info['generation'])
print(gc.get_stats()[0]['duration'] > 0.0)
`)
}

func TestRuntimeAbcInstanceCheckWithoutClass(t *testing.T) {
	checkSameAsCPython(t, runtimeShow+`
import abc, collections.abc

class A(abc.ABC):
    pass

class NoClass:
    @property
    def __class__(self):
        raise AttributeError('no class here')

class BadClass:
    @property
    def __class__(self):
        raise ValueError('bad class')

class Sized2:
    def __len__(self):
        return 0
    @property
    def __class__(self):
        raise AttributeError('x')

show('A', isinstance, NoClass(), A)
show('A bad', isinstance, BadClass(), A)
show('Sized', isinstance, Sized2(), collections.abc.Sized)
show('Hashable', isinstance, NoClass(), collections.abc.Hashable)
show('A.__instancecheck__', A.__instancecheck__, NoClass())
show('object', isinstance, NoClass(), object)
`)
}

func TestRuntimeDequeCopyMaxlen(t *testing.T) {
	checkSameAsCPython(t, runtimeShow+`
import collections, copy

class D(collections.deque):
    pass

for n in (0, 5, 2**31 - 1, 2**31, 2**32 + 7, 2**40, 2**62):
    d = collections.deque([1, 2, 3], maxlen=n)
    show('copy %d' % n, lambda: copy.copy(d).maxlen)
    show('dunder %d' % n, lambda: d.__copy__().maxlen)
    e = D([1, 2], maxlen=n)
    show('sub %d' % n, lambda: (type(copy.copy(e)).__name__, copy.copy(e).maxlen, list(copy.copy(e))))
show('nomax', lambda: copy.copy(collections.deque([1])).maxlen)
`)
}

func TestRuntimeCSVDialectAttributeErrors(t *testing.T) {
	checkSameAsCPython(t, runtimeShow+`
import csv

class Partial:
    delimiter = ';'
    quotechar = '"'
    lineterminator = '\n'
    quoting = csv.QUOTE_MINIMAL
    skipinitialspace = False
    strict = False

class Missing:
    delimiter = ';'

class Boom:
    delimiter = ';'
    @property
    def doublequote(self):
        raise RuntimeError('boom doublequote')

class BoomLast:
    delimiter = ';'
    quotechar = '"'
    @property
    def strict(self):
        raise KeyError('boom strict')

class AttrErr:
    delimiter = ';'
    @property
    def escapechar(self):
        raise AttributeError('absent')

def mk(dialect, **kw):
    r = csv.reader([], dialect, **kw)
    d = r.dialect
    return (d.delimiter, d.doublequote, d.escapechar, d.quotechar, d.quoting, d.skipinitialspace, d.strict)

show('partial', mk, Partial())
show('missing', mk, Missing())
show('boom', mk, Boom())
show('boom last', mk, BoomLast())
show('attr err', mk, AttrErr())
show('boom with kw', mk, Boom(), doublequote=False)
show('writer boom', csv.writer, [], Boom())
show('register', csv.register_dialect, 'xx', Boom())
`)
}

func TestRuntimeNamespaceOrdering(t *testing.T) {
	checkSameAsCPython(t, runtimeShow+`
import types
from types import SimpleNamespace as NS

a, b = NS(x=1), NS(x=2)
for name, f in (('lt', lambda: a < b), ('le', lambda: a <= b), ('gt', lambda: a > b),
                ('ge', lambda: a >= b), ('eq', lambda: a == NS(x=1)), ('ne', lambda: a != b),
                ('eq other', lambda: a == {'x': 1}), ('lt dict', lambda: a < {'x': 2}),
                ('lt empty', lambda: NS() < NS()), ('ge empty', lambda: NS() >= NS())):
    show(name, f)

class Sub(NS):
    pass

show('sub lt', lambda: Sub(x=1) < a)
show('sub eq', lambda: Sub(x=1) == a)
show('sub ne', lambda: Sub(x=1) != a)
class Rev:
    def __gt__(self, other):
        return 'reflected gt'
    def __ge__(self, other):
        return 'reflected ge'
show('refl lt', lambda: a < Rev())
show('refl le', lambda: a <= Rev())
`)
}

func TestRuntimeOpcodeNoSpecializationFT(t *testing.T) {
	checkSameAsCPython(t, runtimeShow+`
import _opcode
print(hasattr(_opcode, 'ENABLE_SPECIALIZATION_FT'))
print('ENABLE_SPECIALIZATION' in dir(_opcode), 'ENABLE_SPECIALIZATION_FT' in dir(_opcode))
show('attr', lambda: _opcode.ENABLE_SPECIALIZATION_FT)
print([n for n in dir(_opcode) if n.startswith('ENABLE')])
`)
}

func TestRuntimeCellDoc(t *testing.T) {
	checkSameAsCPython(t, runtimeShow+`
import types
print(repr(types.CellType.__doc__))
print(repr(types.CellType.__text_signature__))
def f():
    x = 1
    return lambda: x
c = f().__closure__[0]
print(repr(type(c).__doc__))
`)
}

func TestRuntimeInterpConfigSurrogate(t *testing.T) {
	checkSameAsCPython(t, runtimeShow+`
import _interpreters as I

def create_with(**kw):
    cfg = I.new_config('isolated')
    for k, v in kw.items():
        setattr(cfg, k, v)
    interp = I.create(cfg)
    I.destroy(interp)
    return 'created'

show('lone surrogate', create_with, gil='\ud800')
show('trailing surrogate', create_with, gil='own\ud800')
show('low surrogate', create_with, gil='\udfff')
show('int', create_with, gil=5)
show('own', create_with, gil='own')
show('bogus', create_with, gil='bogus')
show('empty', create_with, gil='')
`)
}
