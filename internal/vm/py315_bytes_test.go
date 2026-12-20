// Differential tests of the bytes-like object behavior of CPython 3.15,
// while most of the tree still compares with CPython 3.14.

package vm

import "testing"

const py315BytesPrelude = `
def show(label, f, *args, **kwargs):
    try:
        r = f(*args, **kwargs)
    except BaseException as e:
        print(label, '!', type(e).__name__, str(e))
    else:
        print(label, type(r).__name__, repr(r))

def fmt(f, args):
    return f % args

class I:
    def __init__(self, v): self.v = v
    def __index__(self): return self.v
`

// TestPy315ByteArrayTakeBytes checks take_bytes: None, positive and
// negative counts, canonicalization in the IndexError, mutation during
// __index__, exports, subclasses, identity of one-byte results and the
// allocation that remains.
func TestPy315ByteArrayTakeBytes(t *testing.T) {
	checkSameAsCPython315(t, py315BytesPrelude+`
xbyte = b'x'
for n in [None, 0, 1, 3, 6, 7, -1, -6, -7]:
    b = bytearray(b'abcdef')
    def call(b=b, n=n):
        return b.take_bytes() if n is None else b.take_bytes(n)
    show(('take', n), call)
    print('state', n, bytes(b), b.__alloc__(), b.__sizeof__())

for label, n in [('True', True), ('False', False), ('I2', I(2)), ('I-2', I(-2)), ('1.5', 1.5), ('str1', '1')]:
    b = bytearray(b'abcdef')
    show(('conv', label), lambda b=b, n=n: b.take_bytes(n))

class ResizeIndex:
    def __init__(self, b, mode, result):
        self.b, self.mode, self.result = b, mode, result
    def __index__(self):
        if self.mode == 'clear': self.b.clear()
        elif self.mode == 'extend': self.b.extend(b'zzzz')
        else: self.b.take_bytes(2)
        return self.result

for mode in ['clear', 'extend', 'take']:
    for n in [1, -1, 10, -10]:
        b = bytearray(b'abcdef')
        x = ResizeIndex(b, mode, n)
        show(('mutate', mode, n), lambda b=b, x=x: (b.take_bytes(x), bytes(b)))

class RaiseIndex:
    def __index__(self): raise KeyError('inside')
show('indexraise', lambda: bytearray(b'abc').take_bytes(RaiseIndex()))
show('hugeindex', lambda: bytearray(b'abc').take_bytes(2**100))
show('minindex', lambda: bytearray(b'abc').take_bytes(-2**63))

b = bytearray(b'abcdef')
m = memoryview(b)
show('exported', lambda: b.take_bytes(2))
print('export-state', bytes(b))
m.release()
show('released', lambda: (b.take_bytes(2), bytes(b), b.__alloc__()))

class BA(bytearray): pass
b = BA(b'abc')
show('subclass', lambda: (type(b.take_bytes(1)).__name__, bytes(b)))

for size, n in [(1, None), (1, 0), (1, 1), (2, 1), (3, 1), (3, 2), (10, 4), (10, 5)]:
    b = bytearray(b'x' * size)
    r = b.take_bytes() if n is None else b.take_bytes(n)
    print('identity', size, n, len(r), r is xbyte, bytes(b), b.__alloc__(), b.__sizeof__())
`)
}

// TestPy315ByteArrayReprAndAllocation checks the bytes-style smart-quote
// repr, the 3.15 backing-storage sizes, clearing and failed re-initialization.
func TestPy315ByteArrayReprAndAllocation(t *testing.T) {
	checkSameAsCPython315(t, py315BytesPrelude+`
for data in [b'', b"'", b'"', b"'\"", b"\\'\n\x00\x7f"]:
    print('repr', repr(bytearray(data)), repr(data))
class BA(bytearray): pass
print('subrepr', repr(BA(b"'\"")))

for n in [0, 1, 2, 8, 9, 100]:
    b = bytearray(b'x' * n)
    print('alloc', n, b.__alloc__(), b.__sizeof__())
for op in ['append', 'clear', 'delprefix', 'delmid', 'resize0', 'resize5']:
    b = bytearray(b'x' * 100)
    if op == 'append': b.append(1)
    elif op == 'clear': b.clear()
    elif op == 'delprefix': del b[:50]
    elif op == 'delmid': del b[25:75]
    elif op == 'resize0': b.resize(0)
    else: b.resize(5)
    print('allocop', op, len(b), b.__alloc__(), b.__sizeof__())

for data in [b'', b'abc']:
    b = bytearray(data)
    m = memoryview(b)
    show(('init-exported', len(data)), lambda b=b: b.__init__(b'x'))
    print('init-export-state', len(data), bytes(b))
    m.release()
for values in [[65, 300], [300], (65, -1), [65, 'x']]:
    b = bytearray(b'abc')
    show(('reinit', values), lambda b=b, values=values: b.__init__(values))
    print('reinit-state', values, bytes(b), b.__alloc__())
`)
}

// TestPy315BytesReplaceKeyword checks the keyword count of bytes.replace
// and bytearray.replace, including positional-only old/new and duplicates.
func TestPy315BytesReplaceKeyword(t *testing.T) {
	checkSameAsCPython315(t, py315BytesPrelude+`
print('sig', bytes.replace.__text_signature__, bytearray.replace.__text_signature__)
show('bytes-count', b'aaaa'.replace, b'a', b'b', count=2)
show('bytes-count-index', b'aaaa'.replace, b'a', b'b', count=I(1))
show('bytes-count-negative', b'aaaa'.replace, b'a', b'b', count=-2)
show('bytes-count-zero', b'aaaa'.replace, b'a', b'b', count=0)
show('bytes-pos', b'aaaa'.replace, b'a', b'b', 2)
show('ba-count', bytearray(b'aaaa').replace, b'a', b'b', count=2)
show('old-keyword', b'aaaa'.replace, old=b'a', new=b'b')
show('duplicate', b'aaaa'.replace, b'a', b'b', 1, count=2)
show('bad-count', b'aaaa'.replace, b'a', b'b', count='x')
show('huge-count', b'aaaa'.replace, b'a', b'b', count=2**100)
`)
}

// TestPy315FromHexAndHexWidth checks the fromhex end-of-input fixes and
// Py_ssize_t conversion of bytes_per_sep in bytes.hex and bytearray.hex.
func TestPy315FromHexAndHexWidth(t *testing.T) {
	checkSameAsCPython315(t, py315BytesPrelude+`
for s in ['', ' ', '0', '0 ', '00 ', '00  ', '0 0', '0\\t', '0\\nx', 'ab cd  ', 'ab c']:
    show(('fromhex', repr(s)), bytes.fromhex, s)
    show(('ba-fromhex', repr(s)), bytearray.fromhex, s)
for n in [1, 2, -2, 2**31, 2**63 - 1, -2**31, -2**63]:
    show(('hex', n), lambda n=n: b'abcdef'.hex(':', n))
    show(('bahex', n), lambda n=n: bytearray(b'abcdef').hex(':', n))
show('hex-huge-over', lambda: b'abcdef'.hex(':', 2**63))
show('hex-index', lambda: b'abcdef'.hex(':', I(-2)))
`)
}

// TestPy315BytesPercentDiagnostics checks the rewritten percent-formatting
// argument positions, mapping-key errors, width and precision overflow and
// conversion diagnostics of bytes % args (and thereby bytearray % args).
func TestPy315BytesPercentDiagnostics(t *testing.T) {
	checkSameAsCPython315(t, py315BytesPrelude+`
for fmtargs in [
    (b'%d', ()), (b'%d', (1, 2)), (b'%s', (b'a', b'b')),
    (b'%d', (b'x',)), (b'%x', (1.2,)), (b'%f', ('x',)),
    (b'%c', (300,)), (b'%c', (b'ab',)), (b'%b', (1,)),
    (b'%*d', ('x', 1)), (b'%.*f', ('x', 1.2)), (b'%*d', 3),
    (b'%*d', (2**100, 1)), (b'%*d', (-2**63, 1)), (b'%.*f', (2**100, 1.2)),
    (b'%999999999999999999999999d', (1,)), (b'%.999999999999999999999999f', (1.2,)),
    (b'%', (1,)), (b'%q', (1,)), (b'%?', (1,)), (b"%'", (1,)), (b'%\x01', (1,)),
    (b'abc%?', (1,)), (b'abc%\xff', (1,)), (b'%A', (1,)), (b'%1', (1,)),
    (b'', (1,)), (b'x', (1,)), (b'%%', (1,)),
]:
    show(('fmt', fmtargs[0], fmtargs[1]), fmt, *fmtargs)

D = {b'x': 1, b'y': 2.5, b'b': b'z'}
for fmtargs in [
    (b'%(x)d', D), (b'%(x)d %(y).1f', D), (b'%(x)d %d', D),
    (b'%(x)*d', D), (b'%(x).*f', D), (b'%(missing)d', D),
    (b'%(x)q', D), (b'%(x)', D), (b'%(x', D),
    (b'%((x))d', {b'(x)': 4}), (b'%(x)c', {b'x': 300}),
    (b'%(x)b', {b'x': 1}), (b'%(b)s', D), (b'%(x)d', (1,)),
    (b'%d', {'x': 1}),
]:
    show(('mapfmt', fmtargs[0], fmtargs[1]), fmt, *fmtargs)

class Bad:
    def __bytes__(self): return 'not bytes'
class Raises:
    def __bytes__(self): raise KeyError('inside')
for obj in [Bad(), Raises(), object()]:
    show(('percent-bytes', type(obj).__name__), lambda obj=obj: b'%b' % obj)
    show(('constructor-bytes', type(obj).__name__), bytes, obj)
show('ba-percent', lambda: bytearray(b'%d') % (1,))
`)
}

// TestPy315IntSmallCache checks the visible edges of the -5..1024 small
// int cache through sys.getrefcount's immortality, and int identity.
func TestPy315IntSmallCache(t *testing.T) {
	checkSameAsCPython315(t, py315BytesPrelude+`
import sys
big = 3 << 30
for n in [-6, -5, 0, 255, 256, 257, 1023, 1024, 1025, 5000]:
    print('refcount', n, sys.getrefcount(n) >= big)
x = 1000
y = int('1000')
print('identity-1000', x is y)
x = 2000
y = int('2000')
print('identity-2000-type', type(x is y).__name__)
`)
}

// TestPy315IntToBytesEdges checks to_bytes's negative-length error of the
// clinic conversion, the huge-length overflow errors and the byteorder and
// signed edges.
func TestPy315IntToBytesEdges(t *testing.T) {
	checkSameAsCPython315(t, py315BytesPrelude+`
for n in [-1, -2**63, 0, 1, 2]:
    show(('tobytes-len', n), lambda n=n: (255).to_bytes(n, 'big'))
show('tobytes-huge', lambda: (1).to_bytes(2**63 - 1, 'big'))
show('tobytes-over-pos', lambda: (1).to_bytes(2**63, 'big'))
show('tobytes-over-neg', lambda: (1).to_bytes(-2**63 - 1, 'big'))
show('tobytes-index-neg', lambda: (1).to_bytes(I(-1), 'big'))
show('tobytes-index-ok', lambda: (1).to_bytes(I(2), 'big'))
show('tobytes-kw', lambda: (255).to_bytes(length=2, byteorder='little'))
show('tobytes-signed-kw', lambda: (-1).to_bytes(1, 'big', signed=True))
show('tobytes-signed-pos', lambda: (-1).to_bytes(1, 'big', True))
show('tobytes-bad-order', lambda: (1).to_bytes(1, 'middle'))
show('tobytes-order-type', lambda: (1).to_bytes(1, 5))
show('tobytes-too-big', lambda: (256).to_bytes(1, 'big'))
show('tobytes-neg-unsigned', lambda: (-1).to_bytes(1, 'big'))
show('tobytes-length-str', lambda: (1).to_bytes('x', 'big'))
`)
}

// TestPy315IntFromBytesBuffer checks from_bytes's use of the buffer
// protocol: non-contiguous buffers fail, contiguous ones and bytes-like
// objects work, and __bytes__ is only a fallback.
func TestPy315IntFromBytesBuffer(t *testing.T) {
	checkSameAsCPython315(t, py315BytesPrelude+`
m = memoryview(b'\\x01\\x02\\x03\\x04')
show('noncontig', lambda: int.from_bytes(m[::2], 'big'))
show('contig', lambda: int.from_bytes(m[1:3], 'big'))
show('ba', lambda: int.from_bytes(bytearray(b'\\x01\\x02'), 'big'))
show('list', lambda: int.from_bytes([1, 2], 'big'))
show('tuple', lambda: int.from_bytes((1, 2), 'big'))
show('bytes', lambda: int.from_bytes(b'\\x01\\x02', 'big'))
show('str', lambda: int.from_bytes('ab', 'big'))
show('empty', lambda: int.from_bytes(b'', 'big'))
show('signed', lambda: int.from_bytes(b'\\xff', 'big', signed=True))
show('little', lambda: int.from_bytes(b'\\x01\\x02', 'little'))
class B:
    def __bytes__(self): return b'\\x01\\x02'
show('dunder', lambda: int.from_bytes(B(), 'big'))
class Bad:
    def __bytes__(self): return 'x'
show('bad-dunder', lambda: int.from_bytes(Bad(), 'big'))
class Raises:
    def __bytes__(self): raise KeyError('x')
show('raises', lambda: int.from_bytes(Raises(), 'big'))
class MI(int): pass
show('subclass', lambda: type(MI.from_bytes(b'\\x01', 'big')).__name__)
show('nomemory', lambda: int.from_bytes(memoryview(b'abcd').cast('i'), 'big'))
`)
}

// TestPy315SliceClassGetitem checks slice.__class_getitem__.
func TestPy315SliceClassGetitem(t *testing.T) {
	checkSameAsCPython315(t, py315BytesPrelude+`
for expr, f in [
    ('one', lambda: slice[int]),
    ('two', lambda: slice[int, bytes]),
    ('three', lambda: slice[int, bytes, int]),
    ('repr', lambda: repr(slice[int, bytes])),
    ('type', lambda: type(slice[int])),
    ('eq', lambda: slice[int] == slice[int]),
    ('none', lambda: slice[None]),
]:
    show(expr, f)
`)
}

// TestPy315MemoryviewComplex checks the complex formats Zf and Zd of
// memoryview: casting, reading, writing, equality and the error messages.
func TestPy315MemoryviewComplex(t *testing.T) {
	checkSameAsCPython315(t, py315BytesPrelude+`
import array
show('cast-zf', lambda: memoryview(b'\\x00'*8).cast('Zf').tolist())
show('cast-zd', lambda: memoryview(b'\\x00'*16).cast('Zd').tolist())
show('cast-zf-at', lambda: memoryview(b'\\x00'*8).cast('@Zf').format)
show('cast-zf-shape', lambda: memoryview(b'\\x00'*16).cast('Zf', [2]).tolist())
show('cast-zf-mult', lambda: memoryview(b'\\x00'*7).cast('Zf'))
show('cast-z-alone', lambda: memoryview(b'\\x00'*8).cast('Z'))
show('cast-zx', lambda: memoryview(b'\\x00'*8).cast('Zx'))
show('cast-zff', lambda: memoryview(b'\\x00'*8).cast('Zff'))
show('cast-zz', lambda: memoryview(b'\\x00'*8).cast('ZZf'))
show('cast-nonbyte-zf', lambda: memoryview(array.array('i', [1, 2])).cast('Zf'))
show('cast-zf-to-b', lambda: memoryview(array.array('Zf', [1+2j])).cast('B').tolist())
def arrmv(fmt, vals):
    a = array.array(fmt, vals)
    return memoryview(a)
show('format-zd', lambda: arrmv('Zd', [1.5+2.5j]).format)
show('getitem-zd', lambda: arrmv('Zd', [1.5+2.5j])[0])
show('tolist-zd', lambda: arrmv('Zd', [1.5+2.5j, 3+4j]).tolist())
def mv_set(fmt, v):
    a = array.array(fmt, [0j if fmt[0] == 'Z' else 0])
    memoryview(a)[0] = v
    return a.tolist()
show('set-complex', lambda: mv_set('Zd', 2+3j))
show('set-float', lambda: mv_set('Zd', 1.5))
show('set-int', lambda: mv_set('Zd', 2))
show('set-str', lambda: mv_set('Zd', 'x'))
show('set-zf-complex', lambda: mv_set('Zf', 2+3j))
show('set-zf-overflow', lambda: mv_set('Zf', 1e300))
def mv_nan():
    a = array.array('Zd', [complex(float('nan'), 0)])
    m = memoryview(a)
    return m == m
show('nan-eq-self', mv_nan)
def mv_eq(a1, a2):
    return memoryview(a1) == memoryview(a2)
show('eq-zf-zd', lambda: mv_eq(array.array('Zf', [1+2j]), array.array('Zd', [1+2j])))
show('eq-zd-same', lambda: mv_eq(array.array('Zd', [1+2j]), array.array('Zd', [1+2j])))
show('eq-zd-diff', lambda: mv_eq(array.array('Zd', [1+2j]), array.array('Zd', [1+3j])))
show('hash-zf', lambda: hash(memoryview(bytes(array.array('Zf', [1+2j]).tobytes())).cast('Zf')))
show('hex-zf', lambda: memoryview(array.array('Zf', [1+2j])).hex())
`)
}

// TestPy315MemoryviewE checks the half-float format e of memoryview.
func TestPy315MemoryviewE(t *testing.T) {
	checkSameAsCPython315(t, py315BytesPrelude+`
import array
def arrmv(fmt, vals):
    a = array.array(fmt, vals)
    return memoryview(a)
show('format-e', lambda: arrmv('e', [1.5]).format)
show('getitem-e', lambda: arrmv('e', [1.5])[0])
show('tolist-e', lambda: arrmv('e', [1.5, 2.5, float('inf'), float('nan')]).tolist())
show('cast-e', lambda: memoryview(b'\\x00'*4).cast('e').tolist())
def mv_set(v):
    a = array.array('e', [0])
    memoryview(a)[0] = v
    return a.tolist()
show('set-float', lambda: mv_set(1.5))
show('set-int', lambda: mv_set(2))
show('set-str', lambda: mv_set('x'))
show('set-overflow', lambda: mv_set(1e300))
show('set-nan', lambda: mv_set(float('nan')))
show('eq-e-e', lambda: memoryview(array.array('e', [1.5])) == memoryview(array.array('e', [1.5])))
`)
}

// TestPy315ArrayNewTypecodes checks array's typecodes e, Zf and Zd, the
// tuple type of array.typecodes and the constructor validation.
func TestPy315ArrayNewTypecodes(t *testing.T) {
	checkSameAsCPython315(t, py315BytesPrelude+`
import array
show('typecodes', lambda: array.typecodes)
show('typecodes-type', lambda: type(array.typecodes).__name__)
show('e-list', lambda: array.array('e', [1.5, 2.5]).tolist())
show('e-roundtrip', lambda: array.array('e', [0.1]).tolist())
show('e-inf-nan', lambda: array.array('e', [float('inf'), float('nan'), float('-inf')]).tolist())
show('e-small', lambda: array.array('e', [1e-8]).tolist())
show('e-overflow', lambda: array.array('e', [70000]))
show('e-neg-overflow', lambda: array.array('e', [-70000]))
show('e-itemsize', lambda: array.array('e').itemsize)
show('e-repr', lambda: repr(array.array('e', [1.5])))
show('e-empty-repr', lambda: repr(array.array('e')))
show('zf-list', lambda: array.array('Zf', [1.5+2.5j]).tolist())
show('zf-repr', lambda: repr(array.array('Zf', [1.5+2.5j])))
show('zf-empty-repr', lambda: repr(array.array('Zf')))
show('zd-list', lambda: array.array('Zd', [complex(float('inf'), float('nan'))]).tolist())
show('zd-itemsize', lambda: array.array('Zd').itemsize)
show('zf-itemsize', lambda: array.array('Zf').itemsize)
show('bad-multi', lambda: array.array('bb'))
show('bad-zx', lambda: array.array('Zx'))
show('bad-z', lambda: array.array('Z'))
show('bad-empty', lambda: array.array(''))
show('bad-int', lambda: array.array(98))
show('bad-bytes', lambda: array.array(b'b'))
def arrset(fmt, v):
    a = array.array(fmt, [0j if fmt[0] == 'Z' else 0])
    a[0] = v
    return a.tolist()
show('e-set-int', lambda: arrset('e', 5))
show('e-set-complex', lambda: arrset('e', 1+2j))
show('zf-set-float', lambda: arrset('Zf', 1.5))
show('zf-set-int', lambda: arrset('Zf', 2))
show('zf-set-str', lambda: arrset('Zf', 'x'))
show('zf-set-bool', lambda: arrset('Zf', True))
show('zd-init-floats', lambda: array.array('Zd', [1.5, 2]).tolist())
show('e-init-bad', lambda: array.array('e', ['x']))
show('zf-init-bad', lambda: array.array('Zf', ['x']))
def bswap(fmt, vals):
    a = array.array(fmt, vals)
    a.byteswap()
    return a.tobytes().hex()
show('e-byteswap', lambda: bswap('e', [1.5]))
show('zf-byteswap-hex', lambda: bswap('Zf', [1.5+2.5j]))
show('zd-byteswap-hex', lambda: bswap('Zd', [1.5+2.5j]))
show('iter-zd', lambda: list(array.array('Zd', [1+2j, 3+4j])))
show('len-zf', lambda: len(array.array('Zf', [1+2j, 3+4j])))
def frombs(fmt, h):
    a = array.array(fmt)
    a.frombytes(bytes.fromhex(h))
    return a.tolist()
show('zf-frombytes', lambda: frombs('Zf', '0000c03f00000040'))
show('e-frombytes', lambda: frombs('e', '003e0040'))
show('tobytes-zf', lambda: array.array('Zf', [1.5+2j]).tobytes().hex())
show('zd-concat', lambda: (array.array('Zd', [1j]) + array.array('Zd', [2j])).tolist())
show('zf-repeat', lambda: (array.array('Zf', [1+2j]) * 2).tolist())
`)
}

// TestPy315ArrayPickle checks pickling and the array reconstructor of the
// new typecodes.
func TestPy315ArrayPickle(t *testing.T) {
	checkSameAsCPython315(t, py315BytesPrelude+`
import array, pickle
from array import _array_reconstructor
for proto in range(0, 6):
    show(('pickle-zf', proto), lambda proto=proto: pickle.loads(pickle.dumps(array.array('Zf', [1.5+2.5j]), proto)).tolist())
    show(('pickle-e', proto), lambda proto=proto: pickle.loads(pickle.dumps(array.array('e', [1.5]), proto)).tolist())
    show(('pickle-zd', proto), lambda proto=proto: pickle.loads(pickle.dumps(array.array('Zd', [1+2j]), proto)).tolist())
show('recon-zf-le', lambda: _array_reconstructor(array.array, 'Zf', 22, bytes.fromhex('0000c03f00000040')).tolist())
show('recon-zf-be', lambda: _array_reconstructor(array.array, 'Zf', 23, bytes.fromhex('3fc0000040000000')).tolist())
show('recon-zd-le', lambda: _array_reconstructor(array.array, 'Zd', 24, bytes.fromhex('000000000000f83f0000000000000040')).tolist())
show('recon-zd-be', lambda: _array_reconstructor(array.array, 'Zd', 25, bytes.fromhex('3ff80000000000004000000000000000')).tolist())
show('recon-e-le', lambda: _array_reconstructor(array.array, 'e', 26, bytes.fromhex('003e')).tolist())
show('recon-e-be', lambda: _array_reconstructor(array.array, 'e', 27, bytes.fromhex('3e00')).tolist())
show('recon-bad-code', lambda: _array_reconstructor(array.array, 'Zf', 99, b'\\x00'*8))
show('recon-int-typecode', lambda: _array_reconstructor(array.array, 98, 0, b''))
show('recon-bad-typecode', lambda: _array_reconstructor(array.array, 'zz', 0, b''))
show('recon-e-empty', lambda: _array_reconstructor(array.array, 'e', 26, b'').tolist())
`)
}

// TestPy315StructComplex checks the Zf and Zd formats of struct in every
// byte order.
func TestPy315StructComplex(t *testing.T) {
	checkSameAsCPython315(t, py315BytesPrelude+`
import struct
for fmt in ['Zf', 'Zd', '@Zf', '@Zd', '=Zf', '=Zd', '<Zf', '<Zd', '>Zf', '>Zd', '!Zf', '!Zd']:
    show(('pack', fmt), lambda fmt=fmt: struct.pack(fmt, 1.5+2.5j).hex())
    show(('size', fmt), lambda fmt=fmt: struct.calcsize(fmt))
    show(('roundtrip', fmt), lambda fmt=fmt: struct.unpack(fmt, struct.pack(fmt, 1.5+2.5j)))
show('size-2zf', lambda: struct.calcsize('2Zf'))
show('roundtrip-2zd', lambda: struct.unpack('2Zd', struct.pack('2Zd', 1+2j, 3+4j)))
show('mixed', lambda: struct.unpack('iZf', struct.pack('iZf', 7, 1+2j)))
show('align-czf', lambda: struct.calcsize('@cZf'))
show('align-czd', lambda: struct.calcsize('@cZd'))
show('align-ezd', lambda: struct.calcsize('@cZdc'))
show('pack-int', lambda: struct.pack('Zd', 1).hex())
show('pack-float', lambda: struct.pack('Zf', 1.5).hex())
show('pack-bool', lambda: struct.pack('Zf', True).hex())
show('pack-str', lambda: struct.pack('Zf', 'x'))
show('pack-none', lambda: struct.pack('Zd', None))
show('pack-nan-inf', lambda: struct.unpack('Zf', struct.pack('Zf', complex(float('nan'), float('inf')))))
show('pack-zf-overflow', lambda: struct.pack('Zf', 1e300))
show('pack-zf-overflow-imag', lambda: struct.pack('Zf', complex(0, 1e300)))
show('bad-z', lambda: struct.calcsize('Z'))
show('bad-zx', lambda: struct.calcsize('Zx'))
show('bad-zz', lambda: struct.calcsize('ZZf'))
show('zff-is-zf-plus-f', lambda: struct.calcsize('Zff'))
show('zdd-is-zd-plus-d', lambda: struct.calcsize('Zdd'))
show('unpack-zff', lambda: struct.unpack('Zff', struct.pack('Zff', 1+2j, 3.5)))
show('eq-F', lambda: struct.pack('Zf', 1+2j) == struct.pack('F', 1+2j))
show('eq-D', lambda: struct.pack('Zd', 1+2j) == struct.pack('D', 1+2j))
show('count-before', lambda: struct.unpack('2Zf', struct.pack('2Zf', 1j, 2j)))
show('s-after-z', lambda: struct.calcsize('Zf4s'))
show('whitespace', lambda: struct.calcsize(' Zf  Zd'))
show('zero-count', lambda: struct.calcsize('0Zf'))
show('zero-count-roundtrip', lambda: struct.unpack('0Zf', b''))
class C:
    def __complex__(self): return 3+4j
show('pack-dunder', lambda: struct.pack('Zf', C()).hex())
class F:
    def __float__(self): return 1.5
show('pack-float-dunder', lambda: struct.pack('Zf', F()).hex())
show('iter-unpack', lambda: list(struct.iter_unpack('Zf', struct.pack('2Zf', 1j, 2j))))
show('unpack-from', lambda: struct.unpack_from('Zd', b'xx' + struct.pack('Zd', 1+2j), 2))
show('unpack-from-neg', lambda: struct.unpack_from('Zd', b'xx' + struct.pack('Zd', 1+2j), -16))
def packinto():
    buf = bytearray(20)
    struct.pack_into('Zf', buf, 4, 1+2j)
    return buf.hex()
show('pack-into', packinto)
def packinto_neg():
    buf = bytearray(20)
    struct.pack_into('Zf', buf, -8, 1+2j)
    return buf.hex()
show('pack-into-neg', packinto_neg)
s = struct.Struct('Zf')
show('struct-obj-pack', lambda: s.pack(1+2j).hex())
show('struct-obj-format', lambda: s.format)
show('struct-obj-size', lambda: s.size)
show('struct-obj-unpack', lambda: s.unpack(s.pack(1+2j)))
`)
}

// TestPy315StructHalfInit checks the checks of a half-initialized Struct
// and the deprecation warnings of its construction.
func TestPy315StructHalfInit(t *testing.T) {
	checkSameAsCPython315(t, py315BytesPrelude+`
import warnings, struct
def showc(label, f):
    with warnings.catch_warnings(record=True) as ws:
        warnings.simplefilter('always')
        try:
            r = f()
            for w in ws: print(label, 'warn', w.category.__name__, str(w.message))
            print(label, 'ok', repr(r))
        except BaseException as e:
            for w in ws: print(label, 'warn', w.category.__name__, str(w.message))
            print(label, 'err', type(e).__name__, str(e))
showc('noargs', lambda: struct.Struct())
showc('twoargs', lambda: struct.Struct('i', 'x'))
showc('kwarg', lambda: struct.Struct(format='i').size)
def halfinit_pack():
    s = struct.Struct.__new__(struct.Struct)
    return s.pack(1)
showc('halfinit-pack', halfinit_pack)
def halfinit_fmt():
    s = struct.Struct.__new__(struct.Struct)
    return s.format
showc('halfinit-format', halfinit_fmt)
def halfinit_size():
    s = struct.Struct.__new__(struct.Struct)
    return s.size
showc('halfinit-size', halfinit_size)
def halfinit_repr():
    s = struct.Struct.__new__(struct.Struct)
    return repr(s)
showc('halfinit-repr', halfinit_repr)
def halfinit_unpack():
    s = struct.Struct.__new__(struct.Struct)
    return s.unpack(b'')
showc('halfinit-unpack', halfinit_unpack)
def halfinit_unpackfrom():
    s = struct.Struct.__new__(struct.Struct)
    return s.unpack_from(b'')
showc('halfinit-unpackfrom', halfinit_unpackfrom)
def halfinit_iter():
    s = struct.Struct.__new__(struct.Struct)
    return list(s.iter_unpack(b''))
showc('halfinit-iter', halfinit_iter)
def halfinit_sizeof():
    s = struct.Struct.__new__(struct.Struct)
    return s.__sizeof__()
showc('halfinit-sizeof', halfinit_sizeof)
def halfinit_init():
    s = struct.Struct.__new__(struct.Struct)
    s.__init__('i')
    return s.size
showc('halfinit-init', halfinit_init)
def reinit_same():
    s = struct.Struct('i')
    s.__init__('i')
    return s.size
showc('reinit-same', reinit_same)
def reinit_diff():
    s = struct.Struct('i')
    s.__init__('q')
    return s.size
showc('reinit-diff', reinit_diff)
def newinit_diff():
    s = struct.Struct.__new__(struct.Struct, 'i')
    s.__init__('q')
    return s.size
showc('newinit-diff', newinit_diff)
showc('badtype', lambda: struct.Struct(5))
showc('nonascii', lambda: struct.Struct('é'))
showc('bytes-fmt', lambda: struct.Struct(b'i').size)
showc('bytes-format-attr', lambda: struct.Struct(b'i').format)
showc('pack-noargs', lambda: struct.pack())
showc('calcsize-nonascii', lambda: struct.calcsize('ié'))
showc('embedded-null', lambda: struct.calcsize('i\\x00i'))
def subclass_test():
    class S(struct.Struct):
        pass
    return S('i').size
showc('subclass', subclass_test)
showc('struct-repr', lambda: repr(struct.Struct('ii')))
showc('struct-repr-zf', lambda: repr(struct.Struct('Zf')))
`)
}

// TestPy315StructPackIntoArgs checks the argument errors of pack_into,
// which the clinic conversion of 3.15 changed.
func TestPy315StructPackIntoArgs(t *testing.T) {
	checkSameAsCPython315(t, py315BytesPrelude+`
import struct
s = struct.Struct('i')
show('missing-both', lambda: s.pack_into())
show('missing-offset', lambda: s.pack_into(bytearray(4)))
show('extra', lambda: s.pack_into(bytearray(4), 0, 1, 2))
show('ok', lambda: s.pack_into(bytearray(4), 0, 1))
show('mod-noargs', lambda: struct.pack_into())
show('mod-format-only', lambda: struct.pack_into('i'))
show('mod-no-offset', lambda: struct.pack_into('i', bytearray(4)))
show('mod-ok', lambda: struct.pack_into('i', bytearray(4), 0, 3))
show('mod-bytes-fmt', lambda: struct.pack_into(b'i', bytearray(4), 0, 3))
show('bad-buffer', lambda: s.pack_into(b'xx', 0, 1))
show('bad-offset', lambda: s.pack_into(bytearray(4), 'x', 1))
show('neg-offset-nospace', lambda: struct.pack_into('i', bytearray(4), -2, 1))
show('neg-offset-outofrange', lambda: struct.pack_into('i', bytearray(4), -100, 1))
show('pack-noargs-mod', lambda: struct.pack())
show('zero-p', lambda: struct.pack('0p', b'x'))
show('p-count', lambda: struct.pack('5p', b'xy'))
`)
}
