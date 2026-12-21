// Tests of bytearrayobject.go: the bytearray type, its iterator,
// bytearray % args, the bytearray branches of other files (bytes %
// formatting, the stringlib padding, ord, sum, compile, int, float) and
// the PyByteArray_* C API. The Python programs run with orochi and with
// CPython 3.15 (checkSameAsCPython), which must print the same; the C API
// tests compare with the results of the C functions.

package vm

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

// byteArrayTestPrelude adds to bytesTestPrelude: BA, a subclass of
// bytearray; alloc(b), which shows the size, __alloc__ and __sizeof__
// minus the basic size of b; setitem(b, i, v) and delitem(b, i), which do
// b[i] = v and del b[i] and return b.
const byteArrayTestPrelude = bytesTestPrelude + `
class BA(bytearray): pass
def alloc(b):
    return (len(b), b.__alloc__(), b.__sizeof__() - bytearray().__sizeof__())
def setitem(b, i, v):
    b[i] = v
    return b
def delitem(b, i):
    del b[i]
    return b
`

// TestByteArrayConstruct checks bytearray() and bytearray.__init__: from
// nothing, a count (with the errors of negative and huge counts and the
// fallback of an __index__ that raises TypeError), exact and other lists
// and tuples, iterators and other iterables, str with an encoding,
// buffers, the errors of each and of the keyword arguments, and a second
// __init__ of an existing bytearray, also while it is exported.
func TestByteArrayConstruct(t *testing.T) {
	checkSameAsCPython(t, byteArrayTestPrelude+`
class B:
    def __bytes__(self): return b'from __bytes__'
class IterOnly:
    def __iter__(self): return iter([1, 2, 3])
class BadIter:
    def __iter__(self): raise ValueError('boom')
class IdxErr:
    def __index__(self): raise ZeroDivisionError('idx')
class IdxType:
    def __index__(self): raise TypeError('no index')
    def __iter__(self): return iter([7, 8])
class IdxTypeOnly:
    def __index__(self): raise TypeError('no index')
class Seq:
    def __getitem__(self, i):
        if i < 3: return i + 65
        raise IndexError(i)
class L(list): pass
class T(tuple): pass
class Int(int): pass
def gen_err():
    yield 1
    raise KeyError('in generator')

show(bytearray)
show(bytearray, 0)
show(bytearray, 5)
show(bytearray, -1)
show(bytearray, I(3))
show(bytearray, I(-1))
show(bytearray, IdxErr())
show(bytearray, IdxType())
show(bytearray, IdxTypeOnly())
show(bytearray, 2**63)
show(bytearray, -2**63)
show(bytearray, True)
show(bytearray, [1, 2, 255])
show(bytearray, [256])
show(bytearray, [-1])
show(bytearray, [2**64])
show(bytearray, [I(65), 66])
show(bytearray, [65, I(66)])
show(bytearray, [65, Int(66)])
show(bytearray, ['a'])
show(bytearray, [65, 'a'])
show(bytearray, [1.5])
show(bytearray, [None])
show(bytearray, (1, 2))
show(bytearray, (256,))
show(bytearray, ('x',))
show(bytearray, ())
show(bytearray, [])
show(bytearray, L([1, 2]))
show(bytearray, T((3, 4)))
show(bytearray, L([1, 'x']))
show(bytearray, list(range(256)) * 3)
show(bytearray, range(5))
show(bytearray, range(250, 257))
show(bytearray, iter([1, 2]))
show(bytearray, IterOnly())
show(bytearray, BadIter())
show(bytearray, Seq())
show(bytearray, (x for x in [104, 105]))
show(bytearray, (x for x in [104, 1000]))
show(bytearray, (x % 256 for x in range(3000)))
show(bytearray, gen_err())
show(bytearray, {1: 2, 3: 4})
show(bytearray, {300})
show(bytearray, 'abc')
show(bytearray, 'abc', 'ascii')
show(bytearray, 'abc', 'ascii', 'strict')
show(bytearray, '\xe9', 'ascii')
show(bytearray, '\xe9', 'ascii', 'ignore')
show(bytearray, '\xe9', 'latin-1')
show(bytearray, '\xe9', 'utf-8')
show(bytearray, '', 'utf-8')
show(bytearray, 'abc', encoding='utf-8')
show(bytearray, 'abc', errors='strict')
show(bytearray, source='abc', encoding='utf-8')
show(bytearray, source=b'abc')
show(bytearray, source=3)
show(bytearray, 1, 'ascii')
show(bytearray, b'x', 'ascii')
show(bytearray, b'x', errors='strict')
show(bytearray, encoding='ascii')
show(bytearray, errors='strict')
show(bytearray, encoding='ascii', errors='strict')
show(bytearray, 'x', 'ascii', 'strict', 'extra')
show(bytearray, foo=1)
show(bytearray, 'x', encoding=1)
show(bytearray, 'x', 'ascii', errors=1)
show(bytearray, 'x', 'a\0b')
show(bytearray, b'abc')
show(bytearray, BS(b'abc'))
show(bytearray, bytearray(b'abc'))
show(bytearray, BA(b'abc'))
show(bytearray, memoryview(b'abcdef'))
show(bytearray, memoryview(b'abcdef')[::2])
show(bytearray, memoryview(b'abcdef')[::-1])
show(bytearray, memoryview(b'abcdef').cast('B', (2, 3)))
show(bytearray, memoryview(b'\x01\x00\x02\x00').cast('H'))
show(bytearray, B())
show(bytearray, 1.5)
show(bytearray, None)
show(BA)
show(BA, b'xyz')
show(BA, 3)
show(BA, 'x', 'ascii')
show(lambda: type(BA(b'q')))

b = bytearray(b'abcdef')
show(b.__init__, b'xy')
print(b, alloc(b))
show(b.__init__)
print(b, alloc(b))
show(b.__init__, 4)
print(b)
show(b.__init__, [1, 2, 3])
print(b)
show(b.__init__, 'é', 'utf-8')
print(b)
show(b.__init__, 'x')
print(b)
show(b.__init__, [1, 2, 'x'])
print(b)
b = bytearray(b'abc')
m = memoryview(b)
show(b.__init__, b'x')
show(b.__init__)
print(b)
m.release()
show(b.__init__, b'q')
print(b)
b = bytearray(b'abc')
show(b.__init__, b)
print(b)
b = bytearray(b'abc')
show(b.__init__, iter(b))
print(b)
`)
}

// TestByteArrayItems checks indexing, item assignment and deletion,
// slicing with every kind of step, slice assignment from bytes, buffers,
// iterables and the bytearray itself (also extended slices and insertion
// at an empty slice), slice deletion (also of extended slices, and at the
// start, where the bytearray advances its logical start), and the errors
// of each.
func TestByteArrayItems(t *testing.T) {
	checkSameAsCPython(t, byteArrayTestPrelude+`
b = bytearray(b'abcdefgh')
for i in (0, 3, -1, -8, 8, -9, I(2), True, 2**63, -2**63, 'x', 1.5, None):
    show(lambda: b[i])
for s in (slice(None), slice(2, 5), slice(5, 2), slice(None, None, 2), slice(None, None, -1),
          slice(1, None, 3), slice(-3, None), slice(-100, 100), slice(6, 1, -2), slice(None, None, 7),
          slice(I(1), I(4)), slice(0, 0), slice(2**100, None), slice(None, None, 0), slice('a', None)):
    show(lambda: b[s])
show(lambda: type(BA(b'xyz')[1:]))

for i, v in ((0, 65), (-1, 0), (7, 255), (8, 1), (-9, 1), (0, 256), (0, -1), (0, 'a'), (0, b'a'),
             (0, I(66)), (I(1), 67), ('x', 1), (2**63, 1), (0, 2**64), (1.5, 1), (0, 1.5), (0, None)):
    show(lambda: setitem(bytearray(b'abcdefgh'), i, v))
for i in (0, -1, 3, 8, -9, I(2), 'x', 2**63):
    show(lambda: delitem(bytearray(b'abcdefgh'), i))

class Shrink:
    def __init__(self, b): self.b = b
    def __index__(self):
        self.b.clear()
        return 65
x = bytearray(b'abc')
show(lambda: setitem(x, 2, Shrink(x)))
x = bytearray(b'abc')
show(lambda: setitem(x, slice(2, 3), [Shrink(x)]))

for s, v in ((slice(1, 3), b'XYZ'), (slice(1, 3), b''), (slice(None), b'new'), (slice(5, 2), b'ins'),
             (slice(None, None, 2), b'....'), (slice(None, None, 2), b'.'), (slice(None, None, -1), b'87654321'),
             (slice(1, 6, 2), bytearray(b'xyz')), (slice(1, 3), [65, 66, 67]), (slice(1, 3), (x for x in b'gen')),
             (slice(1, 3), 5), (slice(1, 3), 'ab'), (slice(1, 3), 1.5), (slice(1, 3), None),
             (slice(1, 3), memoryview(b'mv')), (slice(1, 3), memoryview(b'abcd')[::2]),
             (slice(1, 3), [256]), (slice(1, 3), ['x']), (slice(8, 8), b'end'), (slice(0, 0), b'start'),
             (slice(100, 200), b'far'), (slice(-100, -50), b'before'), (slice(2, 6, 2), []),
             (slice(2, 6, 2), b'xyz'), (slice(None, None, -3), b'xyz'), (slice(0, 8, 1), b'')):
    show(lambda: setitem(bytearray(b'abcdefgh'), s, v))
x = bytearray(b'abcdefgh')
show(lambda: setitem(x, slice(2, 4), x))
x = bytearray(b'abcdefgh')
show(lambda: setitem(x, slice(None), x))
x = bytearray(b'abcdefgh')
show(lambda: setitem(x, slice(None, None, -1), x))
x = bytearray(b'abcdefgh')
show(lambda: setitem(x, slice(None, None, 2), x[::2]))
for s in (slice(1, 3), slice(None), slice(5, 2), slice(None, None, 2), slice(None, None, -2),
          slice(1, None, 3), slice(None, None, 3), slice(7, 0, -3), slice(0, 0, 2), slice(100, None),
          slice(-3, None), slice(0, 1), slice(0, 7), slice(2, 2), slice(None, None, 9), slice(None, None, -9)):
    show(lambda: delitem(bytearray(b'abcdefgh'), s))

x = bytearray(b'0123456789' * 3)
for k in range(6):
    del x[:4]
    print(x, alloc(x))
x[0:0] = b'ab'
print(x, alloc(x))
x.append(65)
print(x, alloc(x))
x = bytearray(b'0123456789' * 3)
del x[:25]
print(x, alloc(x))
x = bytearray(b'0123456789' * 3)
del x[-25:]
print(x, alloc(x))
x = bytearray(b'0123456789' * 3)
del x[2:27]
print(x, alloc(x))
x = bytearray(b'0123456789')
x[2:3] = b'abcdefghij' * 3
print(x, alloc(x))
x[1:40] = b''
print(x, alloc(x))
`)
}

// TestByteArrayResize checks the methods and operators that change the
// size: append, extend (also with the bytearray itself, iterators with
// a length hint, str and errors in the middle), insert, pop, remove,
// clear, resize, +=, *=, + and *, the allocation sizes they leave
// (__alloc__ and __sizeof__, which follow C's growth strategy), and the
// BufferError of each while a memoryview exports the bytearray.
func TestByteArrayResize(t *testing.T) {
	checkSameAsCPython(t, byteArrayTestPrelude+`
class LenHint:
    def __iter__(self): return iter(range(65, 70))
    def __length_hint__(self): return 1000
class BadHint:
    def __iter__(self): return iter(range(5))
    def __length_hint__(self): raise RuntimeError('hint')
def gen_err():
    yield 65
    raise KeyError('in generator')

b = bytearray()
sizes = [alloc(b)]
for i in range(100):
    b.append(i)
    sizes.append(alloc(b))
print(sizes)
sizes = []
for i in range(100):
    b.pop()
    sizes.append(alloc(b))
print(sizes)
b = bytearray()
sizes = []
for n in (1, 2, 5, 8, 9, 10, 16, 17, 100, 113, 114, 50, 49, 25, 24, 0, 3):
    b.resize(n)
    sizes.append(alloc(b))
print(sizes, b)
b = bytearray(b'abc')
for n in (1, 2, 3, 10, 100, 1000):
    c = bytearray(b'x' * n)
    sizes = [alloc(c)]
    c += b'y'
    sizes.append(alloc(c))
    c.extend(b'z' * n)
    sizes.append(alloc(c))
    c *= 3
    sizes.append(alloc(c))
    print(n, sizes)

for args in ((65,), (256,), (-1,), (I(66),), ('a',), (b'a',), (1.5,), ()):
    b = bytearray(b'xy')
    show(b.append, *args)
    print(b)
for arg in (b'abc', bytearray(b'abc'), memoryview(b'abc'), memoryview(b'abcdef')[::2], [65, 66], (67,),
            range(68, 70), iter([70]), (x for x in [71, 72]), 'str', ['x'], [256], 5, None, 1.5,
            LenHint(), BadHint(), gen_err(), [], b'', {75: 1}):
    b = bytearray(b'xy')
    show(b.extend, arg)
    print(b)
b = bytearray(b'xy')
show(b.extend, b)
print(b)
b = bytearray(b'xy')
show(b.extend, iter(b))
print(b)
b = bytearray(b'xy')
show(b.extend, BA(b'sub'))
print(b, alloc(b))
for args in ((0, 65), (-1, 66), (-100, 67), (100, 68), (1, 256), (1, -1), ('a', 1), (1, 'a'), (I(1), I(65)),
             (2**63, 65), (-2**63, 65), (1,), (1, 2, 3), (1.5, 65)):
    b = bytearray(b'xyz')
    show(b.insert, *args)
    print(b)
for args in ((), (0,), (-1,), (1,), (3,), (-4,), (I(1),), ('a',), (2**63,), (1, 2), (1.5,)):
    b = bytearray(b'xyz')
    show(b.pop, *args)
    print(b)
show(bytearray().pop)
show(bytearray().pop, 0)
for args in ((121,), (120,), (97,), (256,), (-1,), (I(122),), ('y',), (b'y',), ()):
    b = bytearray(b'xyzy')
    show(b.remove, *args)
    print(b)
for args in ((0,), (2,), (5,), (-1,), (I(4),), ('a',), (2**63,), (1.5,), (None,), ()):
    b = bytearray(b'xyz')
    show(b.resize, *args)
    print(b, len(b))
b = bytearray(b'xyz')
show(b.clear)
print(b, alloc(b))
show(b.clear, 1)

def iadd(b, v):
    b += v
    return b
def imul(b, v):
    b *= v
    return b
for v in (b'abc', bytearray(b'de'), memoryview(b'fg'), memoryview(b'abcd')[::2], [1], 'str', 1, None, b''):
    show(lambda: iadd(bytearray(b'xy'), v))
x = bytearray(b'xy')
show(lambda: iadd(x, x))
print(x)
for v in (3, 0, -1, 1, I(2), True, 2**62, 2**63, 'x', 1.5, None):
    show(lambda: imul(bytearray(b'xy'), v))
x = bytearray(b'xy')
y = x
x *= 1
print(x is y)
x *= 2
print(x is y, x)
for a, c in ((bytearray(b'xy'), b'z'), (bytearray(b'xy'), bytearray(b'z')), (bytearray(b'xy'), memoryview(b'z')),
             (bytearray(b'xy'), [1]), (bytearray(b'xy'), 'z'), (bytearray(b'xy'), 1), (b'z', bytearray(b'xy')),
             (memoryview(b'z'), bytearray(b'xy')), ('z', bytearray(b'xy')), (bytearray(), bytearray()),
             (BA(b'p'), b'q'), (b'q', BA(b'p'))):
    show(lambda: a + c)
for a, c in ((bytearray(b'xy'), 3), (3, bytearray(b'xy')), (bytearray(b'xy'), 0), (bytearray(b'xy'), -2),
             (bytearray(b'xy'), I(2)), (bytearray(b'xy'), 2**62), (bytearray(b'xy'), 2**63), (bytearray(b'xy'), 'a'),
             (bytearray(b'xy'), 1.5), (BA(b'p'), 2), (bytearray(), 5)):
    show(lambda: a * c)

b = bytearray(b'abcdef')
m = memoryview(b)
ops = [
    ('append', lambda: b.append(1)),
    ('extend', lambda: b.extend(b'xy')),
    ('extend empty', lambda: b.extend(b'')),
    ('extend list', lambda: b.extend([1])),
    ('insert', lambda: b.insert(0, 1)),
    ('pop', lambda: b.pop()),
    ('remove', lambda: b.remove(97)),
    ('remove missing', lambda: b.remove(1)),
    ('clear', lambda: b.clear()),
    ('resize', lambda: b.resize(3)),
    ('resize same', lambda: b.resize(6)),
    ('iadd', lambda: iadd(b, b'x')),
    ('iadd empty', lambda: iadd(b, b'')),
    ('imul', lambda: imul(b, 2)),
    ('imul 1', lambda: imul(b, 1)),
    ('del item', lambda: delitem(b, 0)),
    ('del slice', lambda: delitem(b, slice(0, 2))),
    ('del empty slice', lambda: delitem(b, slice(2, 2))),
    ('del extended', lambda: delitem(b, slice(None, None, 2))),
    ('del empty extended', lambda: delitem(b, slice(0, 0, 2))),
    ('set slice grow', lambda: setitem(b, slice(0, 1), b'xx')),
    ('set slice shrink', lambda: setitem(b, slice(0, 2), b'x')),
    ('set slice same', lambda: setitem(b, slice(0, 2), b'XY')),
    ('set extended', lambda: setitem(b, slice(None, None, 2), b'123')),
    ('set item', lambda: setitem(b, 5, 70)),
    ('init', lambda: b.__init__(b'q')),
    ('init empty', lambda: b.__init__()),
    ('reverse', lambda: b.reverse()),
]
for name, f in ops:
    print(name, end=' ')
    show(f)
print(b)
m.release()
b.append(1)
print(b)
`)
}

// TestByteArrayMethods checks the methods that bytearray shares with
// bytes through bytes_methods.go, with bytearray, bytes and buffer
// arguments, their results (new bytearrays, never the bytearray itself,
// and bytearrays for a subclass) and their errors.
func TestByteArrayMethods(t *testing.T) {
	checkSameAsCPython(t, byteArrayTestPrelude+`
hay = bytearray(b'abcabcabcXabc')
for m in ('find', 'rfind', 'index', 'rindex', 'count'):
    for sub in (b'abc', bytearray(b'a'), memoryview(b'c'), 88, I(98), b'', b'zz', 256, 'a', 1.5, hay):
        for r in ((), (1,), (-3,), (2, 8), (8, 2), (None, 5), (I(1), I(9)), (2**100,), (0, 'x')):
            show(getattr(hay, m), sub, *r)
    show(getattr(hay, m))
    show(getattr(hay, m), b'a', 1, 2, 3)
for m in ('startswith', 'endswith'):
    for arg in (b'abc', bytearray(b'abc'), memoryview(b'Xabc'), (b'x', bytearray(b'abc')), (), b'', 'abc', 97, (b'a', 1), [b'a']):
        for r in ((), (1,), (-4,), (0, 3), (I(9),)):
            show(getattr(hay, m), arg, *r)
for v in (b'abc', bytearray(b'ab'), memoryview(b'Xabc'), b'', b'zz', 'ab', 1):
    show(hay.removeprefix, v)
    show(hay.removesuffix, v)
print(hay.removeprefix(b'') is hay, hay.removesuffix(b'q') is hay)
show(hay.translate, None)
show(hay.translate, None, b'ab')
show(hay.translate, bytearray.maketrans(b'abc', b'xyz'))
show(hay.translate, bytearray(range(256))[::-1])
show(hay.translate, bytearray.maketrans(b'abc', b'xyz'), b'X')
show(hay.translate, bytearray.maketrans(b'abc', b'xyz'), delete=bytearray(b'a'))
show(hay.translate, None, delete=memoryview(b'bc'))
show(hay.translate, b'short')
show(hay.translate, 'x' * 256)
show(hay.translate, None, 'a')
show(hay.translate)
show(hay.translate, table=None)
show(bytearray().translate, None, b'a')
show(bytearray().translate, bytes(range(256)))
print(hay.translate(None) is hay)
show(bytearray.maketrans, b'abc', bytearray(b'xyz'))
show(bytearray.maketrans, b'ab', b'xyz')
show(bytearray.maketrans, 'ab', 'xy')
show(bytearray.maketrans, b'ab')
show(lambda: bytearray.maketrans(b'a', b'b') == bytes.maketrans(b'a', b'b'))
show(lambda: type(bytearray(b'').maketrans(b'a', b'b')))
for args in ((b'abc', b'Z'), (b'abc', b'Z', 1), (b'abc', b'Z', 0), (b'abc', b'Z', -1), (b'', b'-'), (b'', b'-', 3),
             (b'a', b''), (b'X', b'xyz'), (b'q', b'r'), (bytearray(b'b'), memoryview(b'B')), ('a', b'b'),
             (b'a', b'b', 'x'), (b'a', b'b', I(2)), (b'a',), (b'a', b'bb', 2**63), (b'abc', b'abc')):
    show(hay.replace, *args)
print(hay.replace(b'q', b'r') is hay, hay.replace(b'a', b'a', 0) is hay)

s = bytearray(b'  a b\tc\n\nd  ')
for args in ((), (None,), (None, 1), (b' ',), (bytearray(b' '), 2), (memoryview(b'b'),), (b'',), ('a',), (1,), (b' ', -1), (b' ', 'x')):
    show(s.split, *args)
    show(s.rsplit, *args)
show(s.split, sep=b'b', maxsplit=0)
show(s.rsplit, maxsplit=1)
show(s.split, x=1)
print(bytearray(b'abc').split()[0] is not None, type(BA(b'a b').split()[0]))
x = bytearray(b'abc')
print(x.split()[0] is x, x.split(b'z')[0] is x, x.rsplit()[0] is x)
for sep in (b'b', bytearray(b'c'), memoryview(b'a'), b'z', b'', 'b', 1, b'abc'):
    show(x.partition, sep)
    show(x.rpartition, sep)
print([y is x for y in x.partition(b'z')], [y is x for y in x.rpartition(b'z')])
print([type(y) for y in BA(b'abc').partition(b'b')])
for it in ([b'a', bytearray(b'b'), memoryview(b'c')], [], [b'x'], [b'a', 'b'], [1], (bytearray(b'q') for _ in range(3)),
           [memoryview(b'abcd')[::2]], 5):
    show(bytearray(b'-').join, it)
    show(bytearray(b'').join, it)
show(bytes.join, b'-', [bytearray(b'a'), b'b'])
y = bytearray(b'-')
print(y.join([]) is y, y.join([b'x']) is y)
class Mut:
    def __init__(self, b): self.b = b
    def __iter__(self):
        yield b'a'
        self.b.extend(b'zzz')
        yield b'b'
y = bytearray(b'-')
show(y.join, Mut(y))
print(y)
for args in ((), (None,), (b' ',), (bytearray(b' d'),), (memoryview(b' '),), (b'',), ('a',), (1,), (b' ', b' ')):
    show(s.strip, *args)
    show(s.lstrip, *args)
    show(s.rstrip, *args)
print(x.strip() is x, x.lstrip() is x, x.rstrip(b'z') is x)
for m in ('center', 'ljust', 'rjust'):
    for args in ((7,), (7, b'*'), (7, bytearray(b'*')), (7, bytearray(b'**')), (7, bytearray(b'')), (7, b'**'),
                 (7, '*'), (7, 42), (2,), (-1,), (I(5),), ('a',), (7, memoryview(b'*'))):
        show(getattr(x, m), *args)
print(x.center(3) is x, x.ljust(1) is x, x.rjust(0) is x)
for args in ((5,), (2,), (-1,), (I(6),), ('a',)):
    show(bytearray(b'-12').zfill, *args)
    show(bytearray(b'+ab').zfill, *args)
    show(bytearray(b'').zfill, *args)
print(x.zfill(3) is x)
t = bytearray(b'a\tbc\td\n\tef\r\tg')
for args in ((), (4,), (0,), (-1,), (1,), (I(3),), ('a',)):
    show(t.expandtabs, *args)
show(t.expandtabs, tabsize=2)
print(x.expandtabs() is x)
for v in (b'a\nb\r\nc\rd', b'\n', b'', b'x', b'a\n\nb\n'):
    v = bytearray(v)
    show(v.splitlines)
    show(v.splitlines, True)
    show(v.splitlines, keepends=1)
show(x.splitlines, 1, 2)
for v in (b'hello World', b'HELLO', b'hello', b'Hello World', b'123', b'abc123', b' \t\n', b'', b'\x80abc', b'aBc DeF'):
    v = bytearray(v)
    print([getattr(v, m)() for m in ('capitalize', 'swapcase', 'title', 'upper', 'lower')],
          [getattr(v, m)() for m in ('isalnum', 'isalpha', 'isascii', 'isdigit', 'islower', 'isspace', 'istitle', 'isupper')])
print(x.upper() is x, x.lower() is x, type(BA(b'a').upper()))
for args in ((), ('ascii',), ('utf-8', 'strict'), ('latin-1',), ('ascii', 'ignore'), ('ascii', 'replace')):
    show(bytearray(b'abc\xe9').decode, *args)
show(bytearray(b'abc').decode, encoding='ascii')
show(bytearray(b'abc').decode, errors='strict')
show(bytearray(b'abc').decode, 1)
show(bytearray(b'abc').decode, 'utf-8', 1)
show(bytearray(b'abc').decode, 'a\0b')
show(bytearray(b'\xe9').decode)
`)
}

// TestByteArrayHex checks hex() and fromhex(): separators, bytes per
// separator, the errors of each, fromhex of bytearray, of a subclass and
// of an instance, and hex() of a bytearray that the separator's __len__
// empties.
func TestByteArrayHex(t *testing.T) {
	checkSameAsCPython(t, byteArrayTestPrelude+`
v = bytearray(b'\xb9\x01\xef\x00\xff')
for args in ((), (':',), (b':',), (bytearray(b'-'),), (':', 2), (':', -2), (':', 0), (':', 10), ('::',), ('',),
             (1,), ('\xe9',), (':', 'x'), (':', 2**40)):
    show(v.hex, *args)
show(v.hex, sep='_', bytes_per_sep=3)
show(bytearray().hex)
show(bytearray().hex, ':')
for s in ('B9 01EF', '', ' ', 'b9 01 ef ', '0', 'zz', 'b9 0', 'b9\t01', ' 01', '01 \n', 'b9\x00', b'01 02', bytearray(b'0a'), 1):
    show(bytearray.fromhex, s)
show(BA.fromhex, '41 42')
show(lambda: type(BA.fromhex('41')))
show(bytearray(b'x').fromhex, '43')
show(bytearray.fromhex)
class Sep(str):
    def __len__(self):
        b.clear()
        return 1
b = bytearray(b'abcdef')
show(b.hex, Sep(':'), 2)
print(b)
`)
}

// TestByteArrayFormat checks bytearray % args and the bytearray branches
// of bytes % args: %s, %b, %c and %r with bytearray arguments, a
// bytearray as the args (which is not a mapping), dicts, the results'
// type and the errors.
func TestByteArrayFormat(t *testing.T) {
	checkSameAsCPython(t, byteArrayTestPrelude+`
f = bytearray(b'%s|%b|%c|%r|%a|%d|%x|%5.2f|%%')
show(lambda: f % (bytearray(b'ba'), bytearray(b'q'), bytearray(b'c'), bytearray(b'r'), b'a', 42, 255, 3.14159))
show(lambda: type(f % (b'', b'', 1, 1, 1, 1, 1, 1)))
show(lambda: type(BA(b'%s') % b'x'))
show(lambda: bytearray(b'%s') % bytearray(b'whole'))
show(lambda: b'%s' % bytearray(b'whole'))
show(lambda: b'%s %s' % (bytearray(b'a'), BA(b'b')))
show(lambda: b'%c' % bytearray(b'ab'))
show(lambda: b'%c' % bytearray(b''))
show(lambda: bytearray(b'%c') % bytearray(b'z'))
show(lambda: bytearray(b'%c') % (bytearray(b'z'),))
show(lambda: b'%b' % memoryview(bytearray(b'mv')))
show(lambda: bytearray(b'%(a)s-%(b)d') % {b'a': bytearray(b'x'), b'b': 7})
show(lambda: bytearray(b'%(a)s') % {'a': 1})
show(lambda: bytearray(b'%s %s') % (1,))
show(lambda: bytearray(b'%s') % (1, 2))
show(lambda: bytearray(b'%d') % 'x')
show(lambda: bytearray(b'%y') % 1)
show(lambda: bytearray(b'abc') % ())
show(lambda: bytearray(b'abc') % 5)
show(lambda: bytearray(b'') % ())
show(lambda: bytearray(b'%s') % 'str')
show(lambda: bytearray(b'%a') % 'é')
show(lambda: bytearray(b'%-10s|') % b'pad')
show(lambda: bytearray(b'%10b|') % bytearray(b'pad'))
show(lambda: bytearray(b'\xff%s\x00') % b'\x80')
show(lambda: 5 % bytearray(b'x'))
show(lambda: bytearray(b'%s') % bytearray(b'x' * 1000) == b'x' * 1000)
x = bytearray(b'%s')
show(lambda: x % x)
class Grow:
    def __bytes__(self):
        x.extend(b'zzz')
        return b'g'
x = bytearray(b'%b%b')
show(lambda: x % (Grow(), Grow()))
print(x)
`)
}

// TestByteArrayCompare checks comparisons with bytes, bytearray,
// memoryview, str and int (and their BytesWarning-free results without
// -b), containment, hash() and the type's __hash__.
func TestByteArrayCompare(t *testing.T) {
	checkSameAsCPython(t, byteArrayTestPrelude+`
a = bytearray(b'abc')
ops = [('==', lambda x, y: x == y), ('!=', lambda x, y: x != y), ('<', lambda x, y: x < y),
       ('<=', lambda x, y: x <= y), ('>', lambda x, y: x > y), ('>=', lambda x, y: x >= y)]
for other in (b'abc', b'abd', b'ab', b'abcd', b'', bytearray(b'abc'), bytearray(b'abb'), BA(b'abc'), BS(b'abc'),
              memoryview(b'abc'), memoryview(b'abcd')[::2], memoryview(b'\x80'), 'abc', 97, None, [97, 98, 99],
              bytearray(b'\x80'), bytearray(b'ab\x00')):
    label = ('memoryview', other.tobytes(), other.strides) if type(other) is memoryview else other
    print(repr(label), [(n, show(f, a, other), show(f, other, a)) and n for n, f in ops])
print(bytearray(b'\xff') > bytearray(b'\x01'), bytearray() < bytearray(b'\x00'), bytearray(b'a') == bytearray(b'a'))
for v in (98, b'bc', bytearray(b'ca'), memoryview(b'ab'), b'', 256, -1, 'a', 1.5, I(99), [98], None):
    show(lambda: v in a)
show(hash, bytearray())
show(hash, BA(b'x'))
print(bytearray.__hash__, BA.__hash__)
show(lambda: {bytearray()})
`)
}

// TestByteArrayIter checks the iterator: its items, its length hint,
// __reduce__ and __setstate__ (also of an exhausted iterator), and a
// bytearray that changes while it is iterated.
func TestByteArrayIter(t *testing.T) {
	checkSameAsCPython(t, byteArrayTestPrelude+`
b = bytearray(b'xyz')
it = iter(b)
print(type(it).__name__, it.__length_hint__(), it.__reduce__())
print(next(it), it.__length_hint__(), it.__reduce__())
print(list(it), it.__length_hint__(), it.__reduce__())
show(next, it)
show(it.__setstate__, 0)
print(it.__reduce__(), it.__length_hint__())
it = iter(b)
for state in (1, 0, 3, 10, -1, -5, I(2), 'x', 2**63):
    show(it.__setstate__, state)
    print(it.__reduce__(), it.__length_hint__())
it = iter(b)
it.__setstate__(2)
print(list(it))
b = bytearray(b'abc')
it = iter(b)
out = []
for c in it:
    out.append(c)
    if len(out) < 5:
        b.append(c + 1)
print(out, b)
b = bytearray(b'abcdef')
it = iter(b)
next(it); next(it); next(it)
del b[1:]
print(it.__length_hint__(), list(it), it.__reduce__())
show(iter(BA(b'q')).__next__)
print(list(reversed(bytearray(b'abc'))), sorted(bytearray(b'cab')), max(bytearray(b'cab')), bytearray(b'ab')[::-1])
print(type(iter(bytearray())) is type(iter(BA())), iter(bytearray()).__iter__() is not None)
`)
}

// TestByteArrayRepr checks repr() and str(): the quotes, the escapes of
// every byte value, a subclass's name, and an empty bytearray.
func TestByteArrayRepr(t *testing.T) {
	checkSameAsCPython(t, byteArrayTestPrelude+`
for v in (b'', b"'", b'"', b'\'"', b'"\'', b'a\'b"c', b'\\', b'\t\n\r\x00\x0b\x7f\x80\xff ~', bytes(range(256))):
    print(repr(bytearray(v)), str(bytearray(v)), repr(BA(v)))
class Long(bytearray): pass
Long.__name__ = 'Q' * 300
print(repr(Long(b'x')))
print(repr(bytearray(b'x' * 1000))[-20:], len(repr(bytearray(b'\xff' * 1000))))
print(f'{bytearray(b"f")}', '%s %r' % (bytearray(b's'), bytearray(b'r')), ascii(bytearray(b'\xe9')))
`)
}

// TestByteArrayReduce checks __reduce__ and __reduce_ex__ of every
// protocol: latin-1 str arguments below protocol 3, bytes from 3 on, the
// empty bytearray, and the state of an instance with attributes. The
// bytearrays are of a subclass that caches __slotnames__: object's
// __getstate__ asks copyreg for the slot names of a class that does not
// cache them, and orochi's start-up cannot import copyreg yet (it does
// not install the import system).
func TestByteArrayReduce(t *testing.T) {
	checkSameAsCPython(t, byteArrayTestPrelude+`
class R(bytearray):
    __slotnames__ = []
for v in (R(b'abc\xe9\x00'), R(), R(b'\xff' * 3)):
    print(v.__reduce__())
    for proto in range(6):
        print(proto, v.__reduce_ex__(proto))
v = R(b'q')
v.attr = [1]
print(v.__reduce__(), v.__reduce_ex__(1), v.__reduce_ex__(4))
show(v.__reduce_ex__, 'x')
show(v.__reduce_ex__, 2**40)
show(v.__reduce_ex__, 1, 2)
show(v.__reduce_ex__, I(3))
show(v.__reduce__, 1)
cls, args, state = v.__reduce_ex__(3)
w = cls(*args)
w.__dict__.update(state)
print(w, w.attr, type(w))
cls, args, state = v.__reduce_ex__(0)
w = cls(*args)
print(w)
class R2(bytearray):
    __slotnames__ = []
    def __getstate__(self): return ('custom', bytes(self))
print(R2(b'z').__reduce_ex__(2), R2(b'z').__reduce_ex__(3))
`)
}

// TestByteArrayType checks the type: its docstrings, text signatures and
// attributes (also of the iterator), dir(), the size attributes, its
// classmethod and staticmethod, subclassing with __init__ and new
// attributes, and match statements, where bytearray matches itself
// (_Py_TPFLAGS_MATCH_SELF).
func TestByteArrayType(t *testing.T) {
	checkSameAsCPython(t, byteArrayTestPrelude+`
for name in sorted(bytearray.__dict__):
    obj = bytearray.__dict__[name]
    print(name, type(obj).__name__, repr(getattr(obj, '__doc__', None)), repr(getattr(obj, '__text_signature__', None)))
it = type(iter(bytearray()))
for name in sorted(it.__dict__):
    obj = it.__dict__[name]
    print('it', name, type(obj).__name__, repr(getattr(obj, '__doc__', None)), repr(getattr(obj, '__text_signature__', None)))
print(repr(bytearray.__doc__), repr(bytearray.__text_signature__), repr(it.__doc__))
print(sorted(dir(bytearray)))
print(sorted(dir(iter(bytearray()))))
print(bytearray.__basicsize__, bytearray.__itemsize__, it.__basicsize__, bytearray.__mro__, it.__mro__)
print(bytearray.__name__, bytearray.__qualname__, bytearray.__module__, it.__name__, it.__qualname__, it.__module__)
print(bytearray.__flags__ & (1 << 10), bytearray.__flags__ & (1 << 22), bytearray.__flags__ & (1 << 8))
print(bytearray.__new__ is object.__new__, bytearray.__init__ is object.__init__)
show(bytearray.__init__, 1)
show(bytearray.__init__, b'x')
show(bytearray.__len__, b'x')
print(bytearray.fromhex.__self__, type(bytearray.__dict__['fromhex']).__name__, type(bytearray.__dict__['maketrans']).__name__)
class Sub(bytearray):
    def __init__(self, n):
        super().__init__(b'x' * n)
        self.n = n
s = Sub(3)
print(s, s.n, len(s), s + s, type(s + s), type(s * 2), type(s[:]), type(s.copy()))
s.append(65)
print(s, s.n, s.__sizeof__() - Sub(0).__sizeof__())
class Slots(bytearray):
    __slots__ = ('a',)
x = Slots(b'q')
x.a = 1
print(x, x.a)
show(lambda: setattr(x, 'b', 2))
for v in (bytearray(b'ab'), BA(b'cd'), b'ef', 'gh', [1]):
    match v:
        case bytearray(x):
            print('bytearray', repr(x), x is v)
        case bytes(x):
            print('bytes', repr(x))
        case _:
            print('other', repr(v))
match bytearray(b'ab'):
    case bytearray(b'ab'):
        print('matches equal')
match bytearray(b'ab'):
    case [97, 98]:
        print('sequence pattern')
    case _:
        print('not a sequence pattern')
`)
}

// TestByteArrayElsewhere checks the bytearray branches of other files:
// ord(), sum(), compile(), exec() and eval() of bytearray sources, int()
// and float() of bytearrays and other buffers (PyNumber_Long,
// PyFloat_FromString), int() with a base, the padding methods of bytes
// with a bytearray fill byte, and struct's 's' and 'p' codes.
func TestByteArrayElsewhere(t *testing.T) {
	checkSameAsCPython(t, byteArrayTestPrelude+`
for v in (bytearray(b'a'), bytearray(b'\xff'), bytearray(b''), bytearray(b'ab'), BA(b'z')):
    show(ord, v)
show(sum, [], bytearray())
show(sum, [bytearray(b'a')], bytearray(b''))
show(sum, [], BA())
show(lambda: eval(bytearray(b'1 + 2')))
show(lambda: eval(bytearray(b'1\x002')))
show(lambda: eval(memoryview(b'3 * 4')))
show(lambda: eval(memoryview(b'3 * 4')[::2]))
show(lambda: compile(bytearray(b'x = 5'), '<ba>', 'exec').co_filename)
g = {}
exec(bytearray(b'y = 7\nz = y * 2'), g)
print(g['y'], g['z'])
show(lambda: exec(bytearray(b'# coding: latin-1\nw = "\xe9"'), g) or g['w'])
show(lambda: exec(bytearray(b'w = "\xc3\xa9"'), g) or g['w'])
for v in (bytearray(b'12'), bytearray(b' -7 '), bytearray(b'1_000'), bytearray(b'x'), bytearray(b''), bytearray(b'1\x002'),
          memoryview(b'34'), memoryview(b'12345')[::2], memoryview(b'5').cast('B', (1,)), BA(b'9'),
          memoryview(bytearray(b'42')), bytearray(b'\xe9')):
    show(int, v)
    show(float, v)
for v, base in ((bytearray(b'ff'), 16), (bytearray(b'0x1F'), 0), (bytearray(b'z'), 36), (bytearray(b'12'), 2),
                (BA(b'777'), 8), (memoryview(b'12'), 10), (bytearray(b' 1_0 '), 0), (bytearray(b'q' * 300), 10)):
    show(int, v, base)
for v in (bytearray(b'1.5'), bytearray(b' 2e3 '), bytearray(b'inf'), bytearray(b'-nan'), bytearray(b'1_0.5'),
          bytearray(b'1.5x'), memoryview(b'0.25'), bytearray(b'\xff')):
    show(float, v)
for m in ('center', 'ljust', 'rjust'):
    show(getattr(b'ab', m), 6, bytearray(b'#'))
    show(getattr(b'ab', m), 6, bytearray(b'##'))
    show(getattr(b'ab', m), 6, bytearray(b''))
show(lambda: b'%c' % bytearray(b'q'))
show(lambda: b'%c' % bytearray(b'qq'))
show(lambda: b'%(k)s' % bytearray(b'x'))
show(lambda: b'%s' % (bytearray(b'x'),))
`)
}

// TestByteArrayWarning checks the BytesWarning of str(bytearray) and of
// comparisons with str when bytes_warning is set (-b), with an "error"
// filter, as -bb makes it (see TestBytesWarning).
func TestByteArrayWarning(t *testing.T) {
	w := newWarnTest(t)
	ts := w.ts
	filter := tupleFromSlice([]Value{PyUnicode_FromString("error"), Py_None, typeValue(PyExc_BytesWarning), Py_None, MakeInt(0)}).value()
	if msg := w.insertFilter(filter); msg != "ok" {
		t.Fatal(msg)
	}
	config := _Py_GetConfig(ts)
	saved := config.BytesWarning
	config.BytesWarning = 2
	defer func() { config.BytesWarning = saved }()

	b := PyByteArray_FromStringAndSize(ts, []byte("a"), 1)
	for _, c := range []struct {
		what string
		v    func() Value
		want string
	}{
		{"bytearray(b'a') == 'a'", func() Value { return bytearray_richcompare(ts, b, PyUnicode_FromString("a"), Py_EQ) }, "BytesWarning: Comparison between bytearray and string"},
		{"'a' != bytearray(b'a')", func() Value { return bytearray_richcompare(ts, PyUnicode_FromString("a"), b, Py_NE) }, "BytesWarning: Comparison between bytearray and string"},
		{"bytearray(b'a') < 'a'", func() Value { return bytearray_richcompare(ts, b, PyUnicode_FromString("a"), Py_LT) }, "NotImplemented"},
		{"bytearray(b'a') == 97", func() Value { return bytearray_richcompare(ts, b, MakeInt(97), Py_EQ) }, "NotImplemented"},
		{"bytearray(b'a') == b'a'", func() Value { return bytearray_richcompare(ts, b, PyBytes_FromString("a"), Py_EQ) }, "True"},
		{"str(bytearray(b'a'))", func() Value { return PyObject_Str(ts, b) }, "BytesWarning: str() on a bytearray instance"},
		{"repr(bytearray(b'a'))", func() Value { return PyObject_Repr(ts, b) }, `"bytearray(b'a')"`},
	} {
		if got := bytesResult(t, ts, c.v()); got != c.want {
			t.Errorf("%s with bytes_warning: %s, want %s", c.what, got, c.want)
		}
	}
	config.BytesWarning = 0
	if got := bytesResult(t, ts, PyObject_Str(ts, b)); got != `"bytearray(b'a')"` {
		t.Errorf("str(bytearray(b'a')) without bytes_warning: %s", got)
	}
}

// byteArrayInvariant reports what breaks the invariants of the bytearray
// v: ob_bytes of ob_alloc bytes, the bytes inside it with the trailing
// NUL after them, and nothing allocated for a bytearray that never had
// bytes.
func byteArrayInvariant(v Value) string {
	o := _PyByteArray_CAST(v)
	wantLen := 0
	if o.ob_alloc > 0 {
		wantLen = o.ob_alloc + 1 // the payload, plus the trailing NUL byte
	}
	switch {
	case len(o.ob_bytes) != wantLen:
		return fmt.Sprintf("len(ob_bytes) %d != ob_alloc %d + 1", len(o.ob_bytes), o.ob_alloc)
	case o.ob_alloc == 0 && (o.ob_size != 0 || o.ob_start != 0):
		return fmt.Sprintf("nothing allocated for size %d, start %d", o.ob_size, o.ob_start)
	case o.ob_alloc > 0 && o.ob_start+o.ob_size > o.ob_alloc:
		return fmt.Sprintf("start %d + size %d > alloc %d", o.ob_start, o.ob_size, o.ob_alloc)
	case o.ob_alloc > 0 && o.ob_bytes[o.ob_start+o.ob_size] != 0:
		return "no trailing NUL"
	}
	return ""
}

// TestByteArrayCAPI checks the C API: PyByteArray_FromStringAndSize (with
// NULL, and its errors), PyByteArray_FromObject,
// _PyByteArray_FromBufferObject, PyByteArray_Concat, PyByteArray_Resize
// and the accessors, the export count of the buffer protocol, and the
// invariants of the memory (the trailing NUL) after each.
func TestByteArrayCAPI(t *testing.T) {
	ts := newTestThreadState(t)
	check := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s:\n got %s\nwant %s", what, got, want)
		}
	}
	inv := func(what string, v Value) {
		t.Helper()
		if !v.IsNULL() && PyByteArray_Check(v) {
			if msg := byteArrayInvariant(v); msg != "" {
				t.Errorf("%s: %s", what, msg)
			}
		}
	}

	v := PyByteArray_FromStringAndSize(ts, []byte("abcdef"), 3)
	check("PyByteArray_FromStringAndSize(\"abcdef\", 3)", bytesResult(t, ts, v), "bytearray(b'abc')")
	inv("PyByteArray_FromStringAndSize", v)
	check("__alloc__", fmt.Sprint(_PyByteArray_CAST(v).ob_alloc), "3")
	v = PyByteArray_FromStringAndSize(ts, nil, 4)
	check("PyByteArray_FromStringAndSize(NULL, 4)", bytesResult(t, ts, v), "bytearray(b'\\x00\\x00\\x00\\x00')")
	inv("PyByteArray_FromStringAndSize(NULL, 4)", v)
	v = PyByteArray_FromStringAndSize(ts, nil, 0)
	if o := _PyByteArray_CAST(v); o.ob_bytes != nil || o.ob_alloc != 0 || len(PyByteArray_AS_STRING(v)) != 0 {
		t.Errorf("PyByteArray_FromStringAndSize(NULL, 0): ob_bytes %v, ob_alloc %d", o.ob_bytes, o.ob_alloc)
	}
	check("PyByteArray_FromStringAndSize(NULL, -1)", bytesResult(t, ts, PyByteArray_FromStringAndSize(ts, nil, -1)), "SystemError: Negative size passed to PyByteArray_FromStringAndSize")
	check("PyByteArray_FromStringAndSize(NULL, PY_SSIZE_T_MAX)", bytesResult(t, ts, PyByteArray_FromStringAndSize(ts, nil, math.MaxInt)), "OverflowError: byte string is too large")
	check("PyByteArray_FromStringAndSize(NULL, 1 << 40)", bytesResult(t, ts, PyByteArray_FromStringAndSize(ts, nil, 1<<40)), "MemoryError: ")

	v = PyByteArray_FromStringAndSize(ts, []byte("hello"), 5)
	check("PyByteArray_Size", fmt.Sprint(PyByteArray_Size(v)), "5")
	check("PyByteArray_AsString", string(PyByteArray_AsString(v)), "hello")
	check("PyByteArray_GET_SIZE", fmt.Sprint(PyByteArray_GET_SIZE(v)), "5")
	for _, c := range []struct {
		size  int
		want  string
		alloc int
	}{
		{5, "bytearray(b'hello')", 5},
		{3, "bytearray(b'hel')", 5},
		{2, "bytearray(b'he')", 5},
		{10, "bytearray(b'he\\x00\\x00\\x00\\x00\\x00\\x00\\x00\\x00')", 10},
		{11, "bytearray(b'he\\x00\\x00\\x00\\x00\\x00\\x00\\x00\\x00\\x00')", 18},
		{0, "bytearray(b'')", 0},
		{-1, "ValueError: Can only resize to positive sizes, got -1", 0},
		{math.MaxInt, "MemoryError: ", 0},
		{1 << 40, "MemoryError: ", 0},
	} {
		got := "ok"
		if PyByteArray_Resize(ts, v, c.size) < 0 {
			got = bytesException(t, ts)
		} else {
			// The bytes past the old size are the caller's to write;
			// orochi's are zeros.
			got = bytesResult(t, ts, v)
		}
		check(fmt.Sprintf("PyByteArray_Resize(%d)", c.size), got, c.want)
		check(fmt.Sprintf("ob_alloc after PyByteArray_Resize(%d)", c.size), fmt.Sprint(_PyByteArray_CAST(v).ob_alloc), fmt.Sprint(c.alloc))
		inv(fmt.Sprintf("PyByteArray_Resize(%d)", c.size), v)
	}

	v = PyByteArray_FromStringAndSize(ts, []byte("0123456789"), 10)
	if bytearray_ass_subscript(ts, v, PySlice_New(NULL, MakeInt(4), NULL), NULL) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	check("del b[:4]", bytesResult(t, ts, v), "bytearray(b'456789')")
	check("ob_start after del b[:4]", fmt.Sprint(_PyByteArray_CAST(v).ob_start), "4")
	inv("del b[:4]", v)
	if PyByteArray_Resize(ts, v, 7) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	check("resize after del b[:4]", bytesResult(t, ts, v), "bytearray(b'456789\\x00')")
	check("ob_start after resize", fmt.Sprint(_PyByteArray_CAST(v).ob_start), "0")
	inv("resize after del b[:4]", v)

	src := PyList_New(0).value()
	PyList_Append(ts, src, MakeInt(1))
	PyList_Append(ts, src, MakeInt(255))
	check("PyByteArray_FromObject([1, 255])", bytesResult(t, ts, PyByteArray_FromObject(ts, src)), "bytearray(b'\\x01\\xff')")
	check("PyByteArray_FromObject(1.5)", bytesResult(t, ts, PyByteArray_FromObject(ts, PyFloat_FromDouble(1.5))), "TypeError: cannot convert 'float' object to bytearray")
	check("_PyByteArray_FromBufferObject(b'xyz')", bytesResult(t, ts, _PyByteArray_FromBufferObject(ts, PyBytes_FromString("xyz"))), "bytearray(b'xyz')")
	check("_PyByteArray_FromBufferObject('xyz')", bytesResult(t, ts, _PyByteArray_FromBufferObject(ts, PyUnicode_FromString("xyz"))), "TypeError: a bytes-like object is required, not 'str'")

	a := PyByteArray_FromStringAndSize(ts, []byte("ab"), 2)
	for _, c := range []struct {
		x, y Value
		want string
	}{
		{a, PyBytes_FromString("cd"), "bytearray(b'abcd')"},
		{PyBytes_FromString("cd"), a, "bytearray(b'cdab')"},
		{a, a, "bytearray(b'abab')"},
		{PyBytes_FromString(""), PyBytes_FromString(""), "bytearray(b'')"},
		{a, MakeInt(1), "TypeError: can't concat int to bytearray"},
		{PyUnicode_FromString("x"), a, "TypeError: can't concat bytearray to str"},
	} {
		r := PyByteArray_Concat(ts, c.x, c.y)
		check("PyByteArray_Concat", bytesResult(t, ts, r), c.want)
		inv("PyByteArray_Concat", r)
	}
	check("exports after PyByteArray_Concat", fmt.Sprint(_PyByteArray_CAST(a).ob_exports), "0")

	var view Py_buffer
	if PyObject_GetBuffer(ts, a, &view, PyBUF_WRITABLE) < 0 {
		t.Fatal(formatExceptionForPanic(ts))
	}
	check("exports with a view", fmt.Sprint(_PyByteArray_CAST(a).ob_exports), "1")
	view.Buf[0] = 'X'
	check("a write through the view", bytesResult(t, ts, a), "bytearray(b'Xb')")
	check("PyByteArray_Resize while exported", fmt.Sprint(PyByteArray_Resize(ts, a, 5)), "-1")
	check("PyByteArray_Resize while exported raises", bytesException(t, ts), "BufferError: Existing exports of data: object cannot be re-sized")
	check("PyByteArray_Resize to the same size while exported", fmt.Sprint(PyByteArray_Resize(ts, a, 2)), "0")
	PyBuffer_Release(ts, &view)
	check("exports after the release", fmt.Sprint(_PyByteArray_CAST(a).ob_exports), "0")
	check("PyByteArray_Resize after the release", fmt.Sprint(PyByteArray_Resize(ts, a, 5)), "0")
	check("bytearray_getbuffer(NULL view)", fmt.Sprint(bytearray_getbuffer(ts, a, nil, PyBUF_SIMPLE)), "-1")
	check("bytearray_getbuffer(NULL view) raises", bytesException(t, ts), "BufferError: bytearray_getbuffer: view==NULL argument is obsolete")
	if exc := bytesResult(t, ts, bytearray_iter(ts, PyBytes_FromString(""))); !strings.HasPrefix(exc, "SystemError: ") || !strings.HasSuffix(exc, "bad argument to internal function") {
		t.Errorf("bytearray_iter(b'') raises %s", exc)
	}
}

// TestByteArrayWriter checks _PyBytesWriter with use_bytearray: writes
// that stay in the small buffer, writes past it (the bytearray grows with
// PyByteArray_Resize), and Finish of nothing and of the small buffer, which
// give bytearrays.
func TestByteArrayWriter(t *testing.T) {
	ts := newTestThreadState(t)
	var w _PyBytesWriter
	_PyBytesWriter_Init(&w)
	w.use_bytearray = 1
	str := _PyBytesWriter_Alloc(ts, &w, 10)
	copy(_PyBytesWriter_AsString(&w)[str:], "0123456789")
	str += 10
	var want strings.Builder
	want.WriteString("0123456789")
	for i := 0; i < 300; i++ {
		chunk := fmt.Sprintf("<%d>", i)
		str = _PyBytesWriter_WriteBytes(ts, &w, str, []byte(chunk))
		if str < 0 {
			t.Fatal(formatExceptionForPanic(ts))
		}
		want.WriteString(chunk)
	}
	if w.use_small_buffer != 0 || !PyByteArray_CheckExact(w.buffer) {
		t.Fatalf("the writer's buffer is not a bytearray after %d bytes", str)
	}
	got := _PyBytesWriter_Finish(ts, &w, str)
	if got.IsNULL() || !PyByteArray_CheckExact(got) || string(PyByteArray_AS_STRING(got)) != want.String() {
		t.Errorf("_PyBytesWriter_Finish = %s", bytesResult(t, ts, got))
	} else if msg := byteArrayInvariant(got); msg != "" {
		t.Errorf("_PyBytesWriter_Finish: %s", msg)
	}

	for _, s := range []string{"", "abc"} {
		_PyBytesWriter_Init(&w)
		w.use_bytearray = 1
		str = _PyBytesWriter_Alloc(ts, &w, len(s))
		str = _PyBytesWriter_WriteBytes(ts, &w, str, s)
		got = _PyBytesWriter_Finish(ts, &w, str)
		if got.IsNULL() || !PyByteArray_CheckExact(got) || string(PyByteArray_AS_STRING(got)) != s {
			t.Errorf("_PyBytesWriter_Finish of %q in the small buffer = %s", s, bytesResult(t, ts, got))
		}
	}
}

// TestBufferAlignment checks that the buffers of bytearray and array.array
// objects start at a multiple of 8, empty ones too, as those of C's
// allocators do (gh-140557).
func TestBufferAlignment(t *testing.T) {
	ts := newInitializedThreadState(t)
	d := PyDict_New()
	PyDict_SetItemString(ts, d, "__builtins__", mustOK(t, ts, PyImport_ImportModule(ts, "builtins")))
	for _, expr := range []string{
		"[bytearray(n) for n in range(40)]",
		"[bytearray(b'x' * n) for n in range(40)]",
		"[bytearray(range(n)) for n in range(40)]",
		"[__import__('array').array(c, [1] * n) for c in 'bBhHiIlLqQfd' for n in range(12)]",
	} {
		list := mustOK(t, ts, PyRun_StringFlags(ts, []byte(expr), Py_eval_input, d, d, nil))
		for i, v := range asList(list).ObItem {
			var view Py_buffer
			if PyObject_GetBuffer(ts, v, &view, PyBUF_SIMPLE) < 0 {
				t.Fatalf("%s: item %d has no buffer", expr, i)
			}
			if p := uintptr(bufStart(&view)); p == 0 || p%8 != 0 {
				t.Errorf("%s: the buffer of item %d, of %d bytes, is at %#x", expr, i, view.Len, p)
			}
			PyBuffer_Release(ts, &view)
		}
	}
}
