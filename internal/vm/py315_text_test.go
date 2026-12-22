// Differential tests of the text and bytes code that CPython 3.15.3 changed
// in Objects/bytesobject.c, Objects/bytearrayobject.c, Python/pystrtod.c and
// Modules/_struct.c, and of the other 3.15.3 changes of that code that the
// translation already follows.

package vm

import "testing"

const py315TextPrelude = `
def show(label, f, *args, **kwargs):
    try:
        r = f(*args, **kwargs)
    except BaseException as e:
        print(label, '!', type(e).__name__, str(e))
    else:
        print(label, type(r).__name__, repr(r))
`

// TestPy315BytesOneByteSingleton checks that the bytes of one byte that a
// buffer, a tuple, a struct and a bytearray give are the cached character,
// as CPython 3.15.3 finishes its PyBytesWriter with
// PyBytes_FromStringAndSize(small_buffer, size).
func TestPy315BytesOneByteSingleton(t *testing.T) {
	checkSameAsCPython(t, py315TextPrelude+`
import struct
class Buf:
    def __buffer__(self, flags):
        return memoryview(b'A')
for label, f in [
    ('tuple', lambda: bytes((97,))),
    ('tuple256', lambda: bytes((255,))),
    ('tuple0', lambda: bytes(())),
    ('tuple2', lambda: bytes((97, 98))),
    ('list', lambda: bytes([97])),
    ('iter', lambda: bytes(iter([97]))),
    ('bytearray', lambda: bytes(bytearray(b'a'))),
    ('bytearray0', lambda: bytes(bytearray())),
    ('bytearray2', lambda: bytes(bytearray(b'ab'))),
    ('memoryview', lambda: bytes(memoryview(b'a'))),
    ('memoryview step', lambda: bytes(memoryview(b'ab')[::2])),
    ('memoryview bytearray', lambda: bytes(memoryview(bytearray(b'a')))),
    ('memoryview cast', lambda: bytes(memoryview(b'\x01\x00').cast('H'))),
    ('buffer', lambda: bytes(Buf())),
    ('fromhex', lambda: bytes.fromhex('61')),
    ('bytearray fromhex', lambda: bytes(bytearray.fromhex('61'))),
    ('struct c', lambda: struct.pack('c', b'A')),
    ('struct B', lambda: struct.pack('B', 65)),
    ('struct s', lambda: struct.pack('1s', b'A')),
    ('struct ?', lambda: struct.pack('?', True)),
    ('struct 2', lambda: struct.pack('2B', 1, 2)),
    ('struct empty', lambda: struct.pack('')),
    ('Struct', lambda: struct.Struct('<B').pack(7)),
]:
    try:
        a, b = f(), f()
    except BaseException as e:
        print(label, '!', type(e).__name__, e)
        continue
    print(label, type(a).__name__, a, a is b)
`)
}

// TestPy315ByteArrayPickleIdentity is the identity of the one-byte bytes
// that pickling a bytearray goes through: the second of two equal
// bytearrays refers to the memo entry of the first one's bytes.
func TestPy315ByteArrayPickleIdentity(t *testing.T) {
	checkSameAsCPython(t, `
import pickle
for proto in range(6):
    data = [bytearray(b'a'), bytearray(b'a'), bytearray(b'ab'), bytearray(b'ab'), bytearray(), bytearray()]
    s = pickle.dumps(data, proto)
    print(proto, s.hex(), pickle.loads(s) == data)
`)
}

// TestPy315FloatPrecisionTooBig checks the ValueError of
// PyOS_double_to_string for a precision within 1024 of INT_MAX, which
// float, complex, % and bytes % formatting reach, and the precisions that
// stay below the limit.
func TestPy315FloatPrecisionTooBig(t *testing.T) {
	checkSameAsCPython(t, py315TextPrelude+`
def short(f):
    def g():
        r = f()
        return (len(r), r[:12])
    return g
for code in 'eEfFgG%':
    for prec in (2147483647, 2147482624, 2147483646, 2147482625):
        spec = '.%d%s' % (prec, code)
        show(('float', spec), lambda: format(1.5, spec))
        show(('int', spec), lambda: format(3, spec))
        show(('complex', spec), lambda: format(1+2j, spec))
        show(('pct', spec), lambda: ('%' + spec) % 1.5 if code not in 'F%' else '%' + spec)
        show(('bytes pct', spec), lambda: (b'%' + spec[:-1].encode() + code.encode()) % 1.5 if code in 'eEfFgG' else b'')
        show(('format method', spec), lambda: '{:{}}'.format(1.5, spec))
        show(('fstring', spec), lambda: f'{1.5:{spec}}')
show('small', short(lambda: format(1.5, '.1000f')))
show('small g', lambda: format(1.5, '.1000g'))
show('width', lambda: format(1.5, '.3f'))
`)
}

// TestPy315ByteArrayExtendGrowth checks bytearray.extend with iterables
// whose length hint is smaller than their length: C 3.15.3 grows its
// temporary bytearray by len >> 1 (no extra byte), which leaves the
// capacity unchanged at one byte.
func TestPy315ByteArrayExtendGrowth(t *testing.T) {
	checkSameAsCPython(t, py315TextPrelude+`
class Hint:
    def __init__(self, n, items):
        self.n, self.items = n, items
    def __iter__(self):
        return iter(self.items)
    def __length_hint__(self):
        return self.n

for hint in (0, 1, 2, 3, 5, 32):
    for count in (0, 1, 2, 3, 4, 5, 7, 10, 40, 300):
        def f(hint=hint, count=count):
            b = bytearray(b'x')
            b.extend(Hint(hint, [i & 255 for i in range(count)]))
            return bytes(b), b.__alloc__(), b.__sizeof__()
        show(('extend', hint, count), f)
        def g(hint=hint, count=count):
            b = bytearray()
            b.extend(Hint(hint, [i & 255 for i in range(count)]))
            return bytes(b), b.__alloc__()
        show(('extend empty', hint, count), g)

show('generator', lambda: (lambda b: (b.extend(x for x in range(300)), len(b), b.__alloc__()))(bytearray()))
show('map', lambda: (lambda b: (b.extend(map(lambda x: x & 255, range(7))), bytes(b)))(bytearray(b'ab')))
show('bad item', lambda: bytearray().extend([1, 300]))
show('bad item 1', lambda: bytearray().extend(iter([1, 'a'])))
show('str', lambda: bytearray().extend('ab'))
`)
}

// TestPy315ByteArraySetsliceReentrant checks gh-153578: a buffer argument
// whose __buffer__ resizes the bytearray while the buffer is acquired.
func TestPy315ByteArraySetsliceReentrant(t *testing.T) {
	checkSameAsCPython(t, py315TextPrelude+`
class Evil:
    def __init__(self, resize):
        self.resize = resize
    def __buffer__(self, flags):
        self.resize()
        return memoryview(b'ABCDEFGH')

def clear_case():
    b = bytearray(b'x' * 100)
    b.extend(Evil(b.clear))
    return bytes(b)
show('clear', clear_case)

def shrink_case():
    b = bytearray(b'x' * 100)
    b.extend(Evil(lambda: b.__delitem__(slice(30, None))))
    return bytes(b)
show('shrink', shrink_case)

def grow_case():
    b = bytearray(b'x' * 10)
    b.extend(Evil(lambda: b.extend(b'y' * 100)))
    return bytes(b)
show('grow', grow_case)

def slice_case(lo, hi, size, newsize):
    b = bytearray(b'x' * size)
    def resize():
        del b[newsize:]
        b.extend(b'z' * max(0, newsize - len(b)))
    b[lo:hi] = Evil(resize)
    return bytes(b)
for lo, hi in [(0, 0), (5, 9), (50, 60), (90, 100), (100, 100), (3, 3)]:
    for newsize in (0, 4, 20, 100, 150):
        show(('slice', lo, hi, newsize), slice_case, lo, hi, 100, newsize)

def iadd_case():
    b = bytearray(b'x' * 100)
    b += Evil(b.clear)
    return bytes(b)
show('iadd', iadd_case)
`)
}

// TestPy315TextAlreadyPorted keeps the 3.15.3 behaviors that the Go code
// translates already: the str and bytes % formatting messages, the new
// struct and array type codes, the codec name normalization, str.maketrans
// of a frozendict, json's array_hook and the signal dictionaries of a
// decimal context.
func TestPy315TextAlreadyPorted(t *testing.T) {
	checkSameAsCPython(t, py315TextPrelude+`
import _codecs, codecs, array, json, struct, encodings
cases = [('%d', 'a'), ('%c', 300000000), ('%c', 'ab'), ('%*d', (2**70, 1)), ('%.*d', (2**70, 1)),
         ('%(a)*d', {'a': 1}), ('%y', 1), ('%', 1), ('%d %d', (1,)), ('%d', (1, 2)),
         ('%x', 1.5), ('%(a', {'a': 1}), ("%'", 1), ('%s %(a)s', {'a': 1}), ('%99999999999999999999d', 1)]
for f, a in cases:
    show(('str %', f, a), lambda: f % a)
    show(('bytes %', f, a), lambda: f.encode() % (a if not isinstance(a, dict) else {k.encode(): v for k, v in a.items()}))
show('struct Zd', lambda: struct.pack('<Zd', 1+2j))
show('struct calcsize', lambda: [struct.calcsize(x) for x in ('Zf', 'Zd', '>Zd', '2Zf')])
show('struct nonascii', lambda: struct.Struct('\xe9'))
show('array Zf', lambda: array.array('Zf', [1+2j, 3]))
show('array e', lambda: array.array('e', [1.5, 2]).tobytes())
show('array typecodes', lambda: array.typecodes)
show('norm', lambda: [encodings.normalize_encoding(x) for x in ('UTF 8', 'a--b', 'a.b', 'Ab-Cd')])
show('_norm', lambda: _codecs._normalize_encoding('Foo  Bar--baz'))
seen = []
codecs.register(lambda name: seen.append(name))
for n in ('UTF 8x', 'Foo_Bar-Baz', 'foo bar'):
    try: codecs.lookup(n)
    except LookupError: pass
print(seen)
show('maketrans frozendict', lambda: str.maketrans(frozendict({97: 'b'})))
show('maketrans list', lambda: str.maketrans([1]))
show('json array_hook', lambda: json.loads('[1,[2]]', array_hook=tuple))
show('json frozendict', lambda: json.dumps(frozendict({'a': 1})))
show('scanstring', lambda: __import__('_json').scanstring(b'"a"', 1))
show('bytes replace kw', lambda: b'aaa'.replace(b'a', b'b', count=1))
show('bytearray replace kw', lambda: bytearray(b'aaa').replace(b'a', b'b', count=1))
show('hex big sep', lambda: b'abc'.hex(':', 2**40))
show('hex too big sep', lambda: b'abc'.hex(':', 2**63))
show('fromhex', lambda: [bytes.fromhex(x) for x in ('61 ', ' 6 1')])
show('fromhex odd', lambda: bytes.fromhex('6'))
show('bytearray repr', lambda: repr(bytearray(b"a'b")))
show('bytearray init exports', lambda: (lambda b: (memoryview(b), b.__init__(b'x')))(bytearray(b'abc')))
`)
}
