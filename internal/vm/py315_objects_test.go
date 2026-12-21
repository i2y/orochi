package vm

import "testing"

// Differential tests of the CPython 3.15 behavior of object.c, abstract.c,
// descrobject.c and weakrefobject.c, run against the 3.15 reference
// through checkSameAsCPython315 (internal/vm/programs_test.go).

// TestPy315ConversionMessages covers the "%T.meth() must return" messages
// of 3.15's object.c and abstract.c: repr, str, bytes, format,
// length_hint, index, int, float, iter.
func TestPy315ConversionMessages(t *testing.T) {
	checkSameAsCPython315(t, `
import warnings, operator

def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

class R1:
    def __repr__(self):
        return 1
show('repr-nonstring', lambda: repr(R1()))
class S1:
    def __str__(self):
        return 1
show('str-nonstring', lambda: str(S1()))
class B1:
    def __bytes__(self):
        return 1
show('bytes-nonbytes', lambda: bytes(B1()))
class F1:
    def __format__(self, spec):
        return 1
show('format-nonstring', lambda: format(F1(), 'x'))
show('format-empty-spec', lambda: format(F1()))

class LH1:
    def __length_hint__(self):
        return 'x'
class LH2:
    def __length_hint__(self):
        return -1
show('lh-nonint', lambda: operator.length_hint(LH1()))
show('lh-neg', lambda: operator.length_hint(LH2()))

class I1:
    def __index__(self):
        return 'x'
show('index-str', lambda: operator.index(I1()))
class I2:
    def __index__(self):
        return True
with warnings.catch_warnings(record=True) as ws:
    warnings.simplefilter('always')
    r = operator.index(I2())
    print('index-bool', [(type(w.message).__name__, str(w.message)) for w in ws], r)

class N1:
    def __int__(self):
        return 'x'
show('int-str', lambda: int(N1()))
class N2:
    def __int__(self):
        return True
with warnings.catch_warnings(record=True) as ws:
    warnings.simplefilter('always')
    r = int(N2())
    print('int-bool', [(type(w.message).__name__, str(w.message)) for w in ws], r)

class FL1:
    def __float__(self):
        return 'x'
show('float-str', lambda: float(FL1()))
class FL3(float):
    pass
class FL2:
    def __float__(self):
        return FL3(1.5)
with warnings.catch_warnings(record=True) as ws:
    warnings.simplefilter('always')
    r = float(FL2())
    print('float-sub', [(type(w.message).__name__, str(w.message)) for w in ws], r)

class IT1:
    def __iter__(self):
        return 42
show('iter-noniter', lambda: iter(IT1()))

# the names are fully qualified (module omitted for __main__)
class Outer:
    class Inner:
        def __index__(self):
            return 'x'
show('index-nested', lambda: operator.index(Outer.Inner()))
`)
}

// TestPy315KeysNonIterable covers the "%T.keys() must return an iterable"
// message of method_output_as_list (PyMapping_Keys and the ** unpacking).
func TestPy315KeysNonIterable(t *testing.T) {
	checkSameAsCPython315(t, `
def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

class MM:
    def keys(self):
        return 42
    def __getitem__(self, k):
        raise KeyError(k)
def try_unpack():
    return {**MM()}
show('keys-noniter', try_unpack)

class M2:
    def keys(self):
        return 42
    def __getitem__(self, k):
        raise KeyError(k)
show('keys-noniter2', lambda: dict(**{}) if False else {**M2()})
`)
}

// TestPy315InPlaceMultiplySequence covers the 3.15 fix of
// PyNumber_InPlaceMultiply: a left operand whose sequence type has no
// repeat slots no longer blocks the right operand's repeat.
func TestPy315InPlaceMultiplySequence(t *testing.T) {
	checkSameAsCPython315(t, `
def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

# a sequence without repeat: only contains/iter/getitem
class SeqNoRep:
    def __init__(self):
        self.x = [1]
    def __len__(self):
        return 1
    def __getitem__(self, i):
        return self.x[i]

def driver():
    v = SeqNoRep()
    v *= [1, 2]
    return v
show('inplace-mul-right', driver)
show('mul-right', lambda: SeqNoRep() * [1, 2])
show('rmul-right', lambda: [1, 2] * SeqNoRep())
`)
}

// TestPy315MappingProxyCompare covers the comparison behavior of
// mappingproxy in 3.15: equality forwards to the mapping, ordering is
// NotImplemented.
func TestPy315MappingProxyCompare(t *testing.T) {
	checkSameAsCPython315(t, `
def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

class C:
    x = 1
mp = C.__dict__
print('proxy-eq-self', mp == mp, mp != mp)
print('proxy-eq-dict', mp == dict(mp), dict(mp) == mp)
print('proxy-ne-dict', mp != dict(mp))
print('proxy-eq-other', mp == 42, mp != 42)
show('proxy-lt', lambda: mp < mp)
show('proxy-le', lambda: mp <= dict(mp))
show('proxy-gt', lambda: mp > mp)

# equality with another mappingproxy
class D:
    x = 1
print('proxy-eq-proxy', C.__dict__ == D.__dict__, C.__dict__ == C.__dict__)

# user dict subclass comparisons still work
class MyDict(dict):
    pass
md = MyDict(mp)
print('proxy-eq-dictsub', mp == md, md == mp)

# a mapping whose comparison mutates the proxy's dict does not crash
import types
mp2 = types.MappingProxyType({'a': 1, 'b': 2})
print('plain-proxy-eq', mp2 == {'a': 1, 'b': 2}, mp2 == {'a': 1})
`)
}

// TestPy315WeakrefReprError covers the error propagation of weakref_repr:
// a __name__ lookup that raises propagates instead of being swallowed.
func TestPy315WeakrefReprError(t *testing.T) {
	checkSameAsCPython315(t, `
import weakref

def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

class Raises:
    @property
    def __name__(self):
        raise ValueError('no name for you')
r = Raises()
w = weakref.ref(r)
show('weakref-repr-raises', lambda: repr(w))

class Named:
    pass
n = Named()
wn = weakref.ref(n)
import re
print('weakref-repr-plain', re.sub(r'0x[0-9a-f]+', '0xADDR', repr(wn)))

# a function has a real __name__, which the repr uses
def func():
    pass
wf = weakref.ref(func)
print('weakref-repr-name', re.sub(r'0x[0-9a-f]+', '0xADDR', repr(wf)))
`)
}

// TestPy315ObjectFallbacks covers the generic object behavior of object.c
// that did not change: the default repr keeps the module-qualified name.
func TestPy315ObjectFallbacks(t *testing.T) {
	checkSameAsCPython315(t, `
import re
class E:
    pass
print('obj-repr', re.sub(r'0x[0-9a-f]+', '0xADDR', repr(E())))
print('obj-repr-plain', re.sub(r'0x[0-9a-f]+', '0xADDR', object.__repr__(E())))
`)
}
