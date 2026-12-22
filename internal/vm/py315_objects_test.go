package vm

import "testing"

// Differential tests of the CPython 3.15 behavior of object.c, abstract.c,
// descrobject.c and weakrefobject.c, run against CPython 3.15
// through checkSameAsCPython (internal/vm/programs_test.go).

// TestPy315ConversionMessages covers the "%T.meth() must return" messages
// of 3.15's object.c and abstract.c: repr, str, bytes, format,
// length_hint, index, int, float, iter.
func TestPy315ConversionMessages(t *testing.T) {
	checkSameAsCPython(t, `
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
	checkSameAsCPython(t, `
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
	checkSameAsCPython(t, `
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
	checkSameAsCPython(t, `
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
	checkSameAsCPython(t, `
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
	checkSameAsCPython(t, `
import re
class E:
    pass
print('obj-repr', re.sub(r'0x[0-9a-f]+', '0xADDR', repr(E())))
print('obj-repr-plain', re.sub(r'0x[0-9a-f]+', '0xADDR', object.__repr__(E())))
`)
}

// TestListDelItemShrinkSameAsCPython checks del l[i], whose size change goes
// through list_resize in 3.15 (3.14 left the allocated size as it was): a
// list of at most 32 allocated slots is not shrunk, a larger one is once
// it is under half of its allocation; sys.getsizeof shows the allocation.
func TestListDelItemShrinkSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys

def run(n, idx):
    l = list(range(n))
    sizes = [sys.getsizeof(l)]
    while l:
        del l[idx % len(l)]
        sizes.append(sys.getsizeof(l))
    return sizes

for n in (1, 2, 5, 8, 16, 25, 32, 33, 40, 64, 65, 100, 257):
    for idx in (0, -1, 7):
        print(n, idx, run(n, idx))

# the contents stay right while the list shrinks
l = list(range(50))
for i in range(0, 50, 3):
    del l[min(i, len(l) - 1)]
print(l, sys.getsizeof(l))

# errors
for f in (lambda: [].__delitem__(0), lambda: [1].__delitem__(1), lambda: [1].__delitem__(-2)):
    try:
        f()
    except Exception as e:
        print(type(e).__name__, e)
`)
}

// TestListSmallNotShrunkSameAsCPython checks that a list whose allocation
// is at most 32 slots keeps it however few items are left (gh-158592), and
// grows again from the kept allocation: the growth pattern shows in
// sys.getsizeof.
func TestListSmallNotShrunkSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys

l = []
trace = []
for i in range(80):
    l.append(i)
    trace.append(sys.getsizeof(l))
print(trace)
while len(l) > 1:
    l.pop()
    trace.append(sys.getsizeof(l))
print(trace[80:])
for k in range(0, 75, 5):
    l.extend(range(k))
    del l[1:]
    print(k, sys.getsizeof(l))
l = list(range(40))
del l[3:]
print(sys.getsizeof(l))
l = list(range(40))
del l[::2]
print(sys.getsizeof(l))
l = list(range(40))
l[:] = [1]
print(sys.getsizeof(l))
l = list(range(40))
l[5:35] = []
print(sys.getsizeof(l))
l = [0] * 20
l[3:3] = [1] * 40
print(sys.getsizeof(l), len(l))
l.clear()
print(sys.getsizeof(l))
`)
}

// TestListSortRunsSameAsCPython checks the minrun of list.sort, which 3.15
// computes with the running remainder of listlen / 2**e instead of the
// single value of 3.14: the number and the order of the comparisons show
// the lengths of the runs it makes.
func TestListSortRunsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
class K:
    count = 0
    def __init__(self, v):
        self.v = v
    def __lt__(self, other):
        K.count += 1
        return self.v < other.v

def lcg(n, mod, seed):
    out = []
    x = seed
    for _ in range(n):
        x = (x * 1103515245 + 12345) % 2147483648
        out.append(x % mod)
    return out

for n in (0, 1, 2, 31, 63, 64, 65, 66, 100, 127, 128, 129, 130, 191, 255, 256, 257, 300, 513, 1000, 1025, 2049):
    for mod, seed in ((n + 1, 1), (7, 2), (10 ** 6, 3)):
        data = lcg(n, mod, seed)
        K.count = 0
        keys = [K(v) for v in data]
        keys.sort()
        ok = [k.v for k in keys] == sorted(data)
        c1 = K.count
        K.count = 0
        keys = [K(v) for v in data]
        keys.sort(reverse=True)
        print(n, mod, ok, c1, K.count)

# partly ordered input: natural runs shorter and longer than minrun
data = list(range(100)) + list(range(50, 0, -1)) + list(range(200))
K.count = 0
keys = [K(v) for v in data]
keys.sort()
print(K.count, [k.v for k in keys] == sorted(data))
`)
}

// TestRangeIteratorMethodsSameAsCPython checks the methods of the iterators
// of range, which 3.15 defines with Argument Clinic: the signature of
// __setstate__ names its parameter state, and each method has a
// signature in its docstring.
func TestRangeIteratorMethodsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import pickle

def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__ + ':', e)

for name, it in (("range", iter(range(5))), ("longrange", iter(range(2 ** 70, 2 ** 70 + 5)))):
    tp = type(it)
    print(name, tp.__name__)
    for m in ("__length_hint__", "__reduce__", "__setstate__"):
        f = getattr(tp, m)
        print(name, m, repr(f.__doc__), f.__text_signature__)
    show(name + " hint-arg", lambda: it.__length_hint__(1))
    show(name + " reduce-arg", lambda: it.__reduce__(1))
    show(name + " setstate-none", lambda: it.__setstate__())
    show(name + " setstate-two", lambda: it.__setstate__(1, 2))
    show(name + " setstate-kw", lambda: it.__setstate__(state=1))
    show(name + " setstate-str", lambda: it.__setstate__("a"))
    show(name + " setstate-1", lambda: (it.__setstate__(1), list(it)))
    show(name + " pickle", lambda: list(pickle.loads(pickle.dumps(iter(range(3))))))
`)
}

// TestOSErrorENOTCAPABLESameAsCPython checks the errno that Objects/
// exceptions.c maps to PermissionError where the platform defines
// ENOTCAPABLE (macOS does, with 107), besides the others of its table.
func TestOSErrorENOTCAPABLESameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import errno

names = {}
for code in sorted(errno.errorcode):
    names[code] = type(OSError(code, "x")).__name__
print(names)
print(type(OSError(107, "x")).__name__, getattr(errno, "ENOTCAPABLE", None))
print(type(OSError(errno.EPERM, "x")).__name__, type(OSError(errno.ETIMEDOUT, "x")).__name__)
`)
}
