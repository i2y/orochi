// Tests of bytesobject.go: the bytes type, its iterator, bytes % args and
// the PyBytes_* C API. The Python programs run with orochi and with
// CPython 3.14 (checkSameAsCPython), which must print the same; the C API
// tests compare with the results of CPython's own tests or of the
// functions of CPython that call the same C code.

package vm

import (
	"fmt"
	"math"
	"strings"
	"testing"
)

// bytesTestPrelude defines the helpers of the programs of the bytes
// tests: show(f, *args, **kwargs) prints the type and the repr of f's
// result, or "!" with the type and the message of the exception it
// raised; I(v) is an object whose __index__ returns v; BS is a subclass
// of bytes.
const bytesTestPrelude = `
def show(f, *a, **k):
    try:
        r = f(*a, **k)
    except BaseException as e:
        print('!', type(e).__name__, e)
    else:
        print(type(r).__name__, repr(r))

class I:
    def __init__(self, v): self.v = v
    def __index__(self): return self.v
    def __repr__(self): return 'I(%r)' % self.v
class BS(bytes): pass
`

// TestBytesConstruct checks bytes() and bytes.__new__: from nothing, an
// integer (with the errors of negative and huge counts), lists, tuples,
// iterators and other iterables, str with an encoding, buffers and
// __bytes__, and the errors of each, also for a subclass. Left out:
// unknown encodings, whose LookupError says that no codec search function
// is registered (the encodings package needs the import system).
func TestBytesConstruct(t *testing.T) {
	checkSameAsCPython(t, bytesTestPrelude+`
class B:
    def __bytes__(self): return b'from __bytes__'
class BB:
    def __bytes__(self): return BS(b'sub')
class BN:
    def __bytes__(self): return 'not bytes'
class BI:
    def __bytes__(self): return b'bytes wins'
    def __index__(self): return 3
class BE:
    def __bytes__(self): raise KeyError('inside __bytes__')
class IterOnly:
    def __iter__(self): return iter([1, 2, 3])
class BadIter:
    def __iter__(self): raise ValueError('boom')
class LenHint:
    def __iter__(self): return iter(range(5))
    def __length_hint__(self): return 1000
class BadHint:
    def __iter__(self): return iter(range(5))
    def __length_hint__(self): raise RuntimeError('hint')
class IdxErr:
    def __index__(self): raise ZeroDivisionError('idx')
class Seq:
    def __getitem__(self, i):
        if i < 3: return i + 65
        raise IndexError(i)

show(bytes)
show(bytes, 0)
show(bytes, 5)
show(bytes, -1)
show(bytes, I(3))
show(bytes, I(-1))
show(bytes, IdxErr())
show(bytes, 2**63)
show(bytes, -2**63)
show(bytes, 2**62)
show(bytes, True)
show(bytes, [1, 2, 255])
show(bytes, [256])
show(bytes, [-1])
show(bytes, [2**64])
show(bytes, [I(65)])
show(bytes, ['a'])
show(bytes, [1.5])
show(bytes, [None])
show(bytes, (1, 2))
show(bytes, (256,))
show(bytes, ('x',))
show(bytes, ())
show(bytes, [])
show(bytes, list(range(256)) * 3)
show(bytes, range(5))
show(bytes, range(250, 257))
show(bytes, iter([1, 2]))
show(bytes, IterOnly())
show(bytes, BadIter())
show(bytes, LenHint())
show(bytes, BadHint())
show(bytes, Seq())
show(bytes, (x for x in [104, 105]))
show(bytes, (x for x in [104, 1000]))
show(bytes, (x for x in range(1000)))
show(bytes, (x % 256 for x in range(3000)))
show(bytes, {1: 2, 3: 4})
show(bytes, {300})
show(bytes, 'abc')
show(bytes, 'abc', 'ascii')
show(bytes, 'abc', 'ascii', 'strict')
show(bytes, '\xe9', 'ascii')
show(bytes, '\xe9', 'ascii', 'ignore')
show(bytes, '\xe9', 'ascii', 'replace')
show(bytes, '\xe9', 'latin-1')
show(bytes, '\xe9', 'utf-8')
show(bytes, 'abc', encoding='utf-8')
show(bytes, 'abc', errors='strict')
show(bytes, 1, 'ascii')
show(bytes, b'x', 'ascii')
show(bytes, encoding='ascii')
show(bytes, errors='strict')
show(bytes, encoding='ascii', errors='strict')
show(bytes, 1, errors='strict')
show(bytes, 'x', 'ascii', '')
show(bytes, 'x', 1)
show(bytes, 'x', 'ascii', 1)
show(bytes, 'x', 'a\0b')
show(bytes, b'abc')
show(bytes, BS(b'abc'))
show(bytes, B())
show(bytes, BB())
show(bytes, BN())
show(bytes, BI())
show(bytes, BE())
show(bytes, 1.5)
show(bytes, None)
show(bytes, object())
show(bytes, 1, 2, 3, 4)
show(bytes, source=b'x')
show(bytes, b'x', source=b'y')
show(bytes, sourc=b'x')
show(BS, b'abc')
show(BS, 3)
show(BS)
show(BS, [65, 66])
show(BS, B())
show(BS, 'x', 'ascii')
x = b'abc'
print(bytes(x) is x, type(bytes(BS(b'q'))) is bytes)
print(BS(b'abc') == b'abc', hash(BS(b'abc')) == hash(b'abc'))
bs = BS(b'abc'); bs.attr = 1; print(bs.attr, bs.__dict__)
show(bytes.__new__, bytes, 3)
show(bytes.__new__, BS, b'xyz')
show(bytes.__new__, int, b'xyz')
show(bytes.__new__)
show(bytes.__bytes__, b'x')
show(bytes.__bytes__, BS(b'x'))
y = b'xyz'
print(y.__bytes__() is y, type(BS(b'q').__bytes__()))
show(bytes.fromhex, '41 42')
show(BS.fromhex, '41 42')
`)
}

// TestBytesConstructMutation checks bytes() of a list whose items grow,
// shrink or change it from __index__ while it is read (_PyBytes_FromList
// reads the size of the list again for each item), the errors of the
// items of lists, tuples and iterators, and the length hints of
// iterables.
func TestBytesConstructMutation(t *testing.T) {
	checkSameAsCPython(t, bytesTestPrelude+`
lst = []
class Grow:
    def __index__(self):
        if len(lst) < 600:
            lst.append(Grow())
        return 65
lst.append(Grow())
show(lambda: len(bytes(lst)))
lst2 = [1, 2, 3]
class Shrink:
    def __index__(self):
        lst2.clear()
        return 5
lst2[0] = Shrink()
show(bytes, lst2)
lst3 = [1, 2, 3]
class Swap:
    def __index__(self):
        lst3[1] = 'x'
        return 7
lst3[0] = Swap()
show(bytes, lst3)
class Raise:
    def __index__(self):
        raise KeyError('k')
show(bytes, [1, Raise()])
show(bytes, (1, Raise()))
show(bytes, iter([1, Raise()]))
class Big:
    def __index__(self):
        return 2**100
show(bytes, [Big()])
show(bytes, (Big(),))
show(bytes, iter([Big()]))
def gen():
    yield 1
    raise StopIteration
show(bytes, gen())
def gen2():
    yield 1
    raise ValueError('in gen')
show(bytes, gen2())
class HintBig:
    def __iter__(self): return iter([1, 2])
    def __length_hint__(self): return 10**6
show(bytes, HintBig())
class HintNeg:
    def __iter__(self): return iter([1, 2])
    def __length_hint__(self): return -1
show(bytes, HintNeg())
class HintBad:
    def __iter__(self): return iter([1, 2])
    def __length_hint__(self): return 'x'
show(bytes, HintBad())
`)
}

// TestBytesConsumers checks bytes as other code takes them: iteration
// (the iterator, unpacking, sorted, sum), hashing of a subclass,
// int.from_bytes (PyObject_Bytes of bytes, lists, tuples, iterators and
// __bytes__), str(bytes, encoding) and the bytes that str.encode makes.
func TestBytesConsumers(t *testing.T) {
	checkSameAsCPython(t, bytesTestPrelude+`
class B:
    def __bytes__(self): return b'\x01\x02'
show(lambda: list(reversed(b'abc')))
show(lambda: sorted(b'cab'))
show(lambda: (max(b'abc'), min(b'abc'), sum(b'abc')))
def unpack():
    a, b = b'xy'
    return a, b
show(unpack)
show(lambda: [*b'ab', *BS(b'c')])
show(lambda: dict.fromkeys(b'aa'))
show(lambda: {b'a': 1}[BS(b'a')])
show(lambda: b'abc'.__iter__().__next__())
show(int.from_bytes, b'\x01\x00', 'big')
show(int.from_bytes, b'\x01\x00', 'little')
show(int.from_bytes, [1, 0], 'big')
show(int.from_bytes, (1, 0), 'big', signed=True)
show(int.from_bytes, B(), 'big')
show(int.from_bytes, 'x', 'big')
show(int.from_bytes, [256], 'big')
show(int.from_bytes, iter([255, 255]), 'big', signed=True)
show(lambda: (256).to_bytes(2, 'big'))
show(str, b'abc', 'ascii')
show(str, b'\xff', 'utf-8', 'replace')
show(str, BS(b'xyz'), 'latin-1')
show(str, b'abc', 'ascii', 'strict', 1)
show(lambda: b'abc'.decode().encode())
show(lambda: 'h\xe9llo'.encode('latin-1'))
show(lambda: 'h\xe9llo'.encode('ascii'))
show(lambda: 'h\xe9llo'.encode('ascii', 'xmlcharrefreplace'))
show(lambda: hash(b'abc') == hash(BS(b'abc')))
show(lambda: {b'x', BS(b'x')})
show(lambda: b'%b' % B())
`)
}

// TestBytesMemoryview checks the buffer protocol with memoryview as the
// exporter: bytes() of strided, reversed, empty, cast and
// multi-dimensional views (PyBuffer_ToContiguous), and the methods, the
// operators and % formatting with views as their arguments, where the
// views that are not C-contiguous fail with BufferError or TypeError as
// in CPython (bytearray's are in bytearrayobject_test.go).
func TestBytesMemoryview(t *testing.T) {
	checkSameAsCPython(t, bytesTestPrelude+`
m = memoryview(b'abcdef')
show(bytes, m)
show(bytes, m[::2])
show(bytes, m[::-1])
show(bytes, m[1:5:3])
show(bytes, m[3:3])
show(bytes, m.cast('H'))
show(bytes, m.cast('B', (2, 3)))
show(bytes, m.cast('H', (3, 1)))
show(lambda: bytes(m.cast('B', (2, 3))[1]))
show(bytes, m.toreadonly())
show(lambda: b'-'.join([m, m[::2], b'x']))
show(lambda: b'-'.join([m[::2]]))
show(lambda: b''.join([m]))
show(lambda: m[::2].tobytes())
show(lambda: b'abc' + m)
show(lambda: b'abc' + m[::2])
show(lambda: m + b'abc')
show(lambda: b'abcdef' == m)
show(lambda: b'abcdef'.find(m[1:3]))
show(lambda: b'abcdef'.find(m[::2]))
show(lambda: b'abcdef'.count(memoryview(b'c')))
show(lambda: memoryview(b'c') in b'abc')
show(lambda: m[::2] in b'abc')
show(lambda: b'abcdef'.startswith(m[:2]))
show(lambda: b'abcdef'.endswith((b'x', m[4:])))
show(lambda: b'abcdef'.split(m[2:3]))
show(lambda: b'abcdef'.split(m[::2]))
show(lambda: b'abcdef'.strip(m[:1]))
show(lambda: b'abcdef'.replace(m[1:2], m[::-1]))
show(lambda: [bytes(x) for x in b'abcdef'.partition(memoryview(b'cd'))])
show(lambda: b'abcdef'.partition(memoryview(b'cd'))[1].obj)
show(lambda: b'abcdef'.translate(None, m[::2]))
show(lambda: b'abcdef'.translate(None, memoryview(b'ace')))
show(lambda: bytes.maketrans(memoryview(b'ab'), memoryview(b'xy'))[97:99])
show(lambda: b'abcdef'.removeprefix(memoryview(b'ab')))
show(lambda: b'abcdef'.removesuffix(m[::2]))
show(lambda: b'<%b>' % m)
show(lambda: b'<%b>' % m[::2])
show(lambda: b'<%s>' % m[::-1])
show(lambda: b'<%c>' % memoryview(b'z'))
show(lambda: b'abcdef'.center(10, memoryview(b'*')))
show(lambda: bytes.fromhex('61 62').hex(memoryview(b':')))
show(lambda: b'abcdef'.hex(m[:1]))
show(lambda: int.from_bytes(m[::2], 'big'))
show(lambda: str(m[::2], 'ascii'))
show(lambda: str(m, 'ascii'))
show(lambda: b'abcdef'.decode() == m.tobytes().decode())
show(lambda: (b'%a' % m).startswith(b'<memory at 0x'))
show(lambda: hash(b'abc') == hash(memoryview(b'abc')))
mm = memoryview(b'\x01\x02\x03\x04').cast('i')
show(bytes, mm)
show(lambda: len(mm))
show(lambda: b'%b' % mm)
`)
}

// TestBytesBasics checks repr and str, comparisons, hashes (with
// PYTHONHASHSEED=0), len, concatenation, repetition (with its
// OverflowError and MemoryError), the in operator, indexing and slicing,
// the iterator with __length_hint__, __reduce__ and __setstate__,
// __sizeof__, __getnewargs__ and the type's attributes.
func TestBytesBasics(t *testing.T) {
	checkSameAsCPython(t, bytesTestPrelude+`
print([repr(bytes([i])) for i in range(256)])
print(repr(b''), repr(b"'"), repr(b'"'), repr(b'\'"'), repr(b'a\'b"c'), repr(b'\x00\x7f\x80\xff\t\n\r\\'))
print(str(b'abc'), str(BS(b"'")), repr(BS(b'x')), ascii(b'\xff'), format(b'ab'), '%s|%r' % (b'x', b'y'))
show(format, b'ab', 'x')
print(b'a' < b'b', b'abc' <= b'abd', b'' < b'a', b'abc' == b'abc', b'abc' != b'abd', b'b' > b'abc', b'ab' >= b'ab')
print(b'a' == 'a', b'a' != 'a', b'a' == 97, b'abc' == BS(b'abc'), BS(b'a') < b'b')
print(b'\xff' > b'\x00', b'a\x00' > b'a', b'\x80' < b'\x7f')
show(lambda: b'a' < 'a')
show(lambda: b'a' <= 1)
show(lambda: b'a' > None)
show(lambda: b'a' >= [])
print(hash(b''), hash(b'a'), hash(b'ab'), hash(b'abc'), hash(b'\x00' * 100), hash(bytes(range(256))), hash(b'x' * 1000))
print(hash(BS(b'abc')) == hash(b'abc'), hash(b'abc') == hash('abc'))
print(len(b''), len(b'abc'), len(BS(b'xy')))
show(lambda: b'a' + b'b')
show(lambda: b'' + b'')
show(lambda: b'a' + BS(b'b'))
show(lambda: BS(b'a') + b'b')
show(lambda: b'a' + 'b')
show(lambda: b'a' + 1)
show(lambda: 'a' + b'b')
show(lambda: b'a' + [])
x = b'abc'
e = b''
print(x + e is x, e + x is x, BS(b'q') + e == b'q', type(BS(b'q') + e))
show(lambda: b'ab' * 3)
show(lambda: b'ab' * 0)
show(lambda: b'ab' * -1)
show(lambda: 3 * b'ab')
show(lambda: b'ab' * I(2))
show(lambda: b'' * 2**100)
show(lambda: b'ab' * 2**100)
show(lambda: b'ab' * 2**62)
show(lambda: b'a' * 2**62)
show(lambda: b'a' * (2**53 + 1))
show(lambda: b'ab' * 1.5)
show(lambda: b'ab' * 'x')
a = b'a'
print(x * 1 is x, BS(b'r') * 1 == b'r', type(BS(b'r') * 1), (a * 1) is a)
print(len(b'abc' * 1000), (b'xy' * 5000).count(b'xy'), (b'abc' * 7)[-4:])
show(lambda: 97 in b'abc')
show(lambda: 0 in b'abc')
show(lambda: 256 in b'abc')
show(lambda: -1 in b'abc')
show(lambda: 2**100 in b'abc')
show(lambda: -2**100 in b'abc')
show(lambda: b'bc' in b'abc')
show(lambda: b'' in b'abc')
show(lambda: b'' in b'')
show(lambda: b'abcd' in b'abc')
show(lambda: 'a' in b'abc')
show(lambda: I(97) in b'abc')
show(lambda: 1.5 in b'abc')
show(lambda: None in b'abc')
show(lambda: True in b'\x01')
for i in (0, 1, 2, -1, -3, 3, -4, 2**100, -2**100, I(1), True):
    show(lambda: x[i])
for i in ('a', 1.0, None):
    show(lambda: x[i])
s = b'abcdefgh'
for sl in [slice(1, 4), slice(None, None, 2), slice(None, None, -1), slice(5, 1, -2), slice(-100, 100), slice(100, None),
           slice(None, None, 3), slice(1, 1), slice(3, 1), slice(None, None, -3), slice(-1, -9, -1), slice(2**100, None),
           slice(None, -2**100), slice(None, None, 2**100), slice(None, None, -2**100), slice(I(1), I(5), I(2))]:
    show(lambda: s[sl])
show(lambda: s[::0])
show(lambda: s['a':])
show(lambda: s[1:2:'x'])
print(s[:] is s, s[0:8:1] is s, s[0:1] is s[0:1], s[::8] is s[::8], s[1:1] is e, s[::-1][::-1] == s)
print(type(BS(b'abc')[:]), BS(b'abc')[:] is BS(b'abc'))
it = iter(b'abc')
print(type(it).__name__, type(it).__qualname__, type(it).__module__)
print(next(it), it.__length_hint__(), list(it), it.__length_hint__())
show(next, it)
it = iter(b'abc')
next(it)
r = it.__reduce__()
print(r[0] is iter, r[1:], type(r[1][0]))
show(it.__setstate__, 0)
print(list(it))
show(it.__reduce__)
it = iter(b'abcdef')
show(it.__setstate__, -5)
print(next(it))
show(it.__setstate__, 100)
print(list(it), it.__length_hint__())
show(it.__setstate__, 'x')
it = iter(b'abc')
it.__setstate__(1)
print(list(it))
print(list(iter(BS(b'xy'))), type(iter(BS(b'xy'))).__name__)
show(lambda: type(iter(b''))())
print(b''.__sizeof__(), b'abc'.__sizeof__(), bytes.__sizeof__(b'abcd'), (b'x' * 100).__sizeof__())
print(b'abc'.__getnewargs__(), BS(b'x').__getnewargs__(), type(BS(b'x').__getnewargs__()[0]))
show(lambda: bytes[int])
print(bytes.__basicsize__, bytes.__itemsize__, bytes.__flags__ & (1 << 27) != 0, bytes.__base__, bytes.__mro__)
print(type(iter(b'')).__basicsize__, type(iter(b'')).__itemsize__)
print(BS.__basicsize__, BS.__itemsize__)
print(BS(b'abcd').__sizeof__())
show(lambda: 5 % b'x')
show(lambda: b'%d' % 5)
print(bytes.__mod__(b'%d', 7), bytes.__rmod__(b'%d', 7))
show(bytes.__mod__, 'x', 1)
print(bool(b''), bool(b'\x00'))
import sys
print(sys.getsizeof(b'') == b''.__sizeof__())
`)
}

// TestBytesFormat checks bytes % args (_PyBytes_FormatEx): every
// conversion with its flags, widths and precisions (also *), the mapping
// keys, the errors, and the MemoryError and ValueError of huge widths.
func TestBytesFormat(t *testing.T) {
	checkSameAsCPython(t, bytesTestPrelude+`
class F:
    def __float__(self): return 2.5
class N:
    def __int__(self): return 7
class B:
    def __bytes__(self): return b'from __bytes__'
class BN:
    def __bytes__(self): return 1
class R:
    def __repr__(self): return 'R\xe9pr'
class Ix(int): pass
class Fx(float): pass
class M:
    def __getitem__(self, k): return k * 2

cases = [
 (b'%s', b'abc'), (b'%s', BS(b'x')), (b'%s', B()), (b'%s', 'str'), (b'%b', b'abc'), (b'%s', 1), (b'%s', BN()),
 (b'%s', None), (b'%s', ()), (b'%s', ((1,),)), (b'%s', [b'x']),
 (b'%r', '\xe9'), (b'%a', '\xe9'), (b'%r', b'x'), (b'%a', [1, '\xe9']), (b'%r', R()), (b'%a', R()), (b'%r', '\U0001f600'),
 (b'%c', 65), (b'%c', b'A'), (b'%c', 256), (b'%c', -1), (b'%c', b'AB'), (b'%c', b''), (b'%c', 'A'), (b'%c', I(65)), (b'%c', 1.5),
 (b'%c', 2**100), (b'%c', BS(b'Z')), (b'%c', True),
 (b'%d', 5), (b'%d', -5), (b'%d', 2**100), (b'%d', -2**100), (b'%d', 1.9), (b'%d', -1.9), (b'%d', '1'), (b'%d', True), (b'%i', 5), (b'%u', 5),
 (b'%d', I(5)), (b'%d', N()), (b'%d', F()), (b'%d', Ix(3)), (b'%d', Fx(3.7)), (b'%d', float('inf')), (b'%d', float('nan')), (b'%d', 1e300),
 (b'%x', 255), (b'%X', 255), (b'%#x', 255), (b'%#X', 255), (b'%o', 8), (b'%#o', 8), (b'%x', -255), (b'%#x', -255), (b'%x', 1.5),
 (b'%x', I(255)), (b'%x', Ix(255)), (b'%x', N()), (b'%o', -8), (b'%#o', 0), (b'%#x', 0), (b'%x', 2**64), (b'%#X', -2**64), (b'%X', True),
 (b'%e', 1.5), (b'%E', 1.5e100), (b'%f', 1.5), (b'%F', float('inf')), (b'%f', float('-inf')), (b'%g', 1e-5), (b'%G', 1e20), (b'%f', float('nan')),
 (b'%F', float('nan')), (b'%.3f', 3.14159), (b'%10.3f', -3.14159), (b'%-10.3f|', 3.1), (b'%+f', 1.0), (b'% f', 1.0), (b'%#g', 1.0), (b'%#.0f', 1.0),
 (b'%.0f', 2.5), (b'%.0e', 1.0), (b'%#.0e', 1.0), (b'%g', 1e16), (b'%g', 123456789.0), (b'%.20g', 0.1), (b'%.200f', 1.0), (b'%f', 'x'), (b'%f', 10**400),
 (b'%f', I(5)), (b'%f', F()), (b'%f', 5), (b'%e', -0.0), (b'%010.2f', -1.5), (b'%-010.2f|', -1.5), (b'%+010.2e', 1.5), (b'%r', 1.5),
 (b'%5d', 42), (b'%-5d|', 42), (b'%05d', 42), (b'%05d', -42), (b'%+d', 42), (b'% d', 42), (b'%+ d', 42), (b'% +d', 42), (b'%.5d', 42),
 (b'%8.5d', -42), (b'%-08d|', 42), (b'%#08x', 255), (b'%#-8x|', 255), (b'%0#8o', 8), (b'%+x', 255), (b'% x', 255), (b'%.5x', 255),
 (b'%#.5x', 255), (b'%#10.5X', 255), (b'%-#10.5o|', 8), (b'%0-5d|', 3), (b'%.0d', 0), (b'%.d', 5), (b'%5.d|', 5),
 (b'%*d', (5, 42)), (b'%-*d|', (5, 42)), (b'%*d', (-5, 42)), (b'%.*f', (2, 3.14159)), (b'%*.*f', (8, 2, 3.14159)), (b'%*d', ('x', 1)),
 (b'%.*d', ('x', 1)), (b'%*d', (2**63, 1)), (b'%.*d', (2**63, 1)), (b'%.*d', (-3, 1)), (b'%*d', (I(5), 1)), (b'%*s', (3, b'a')), (b'%*', (3,)),
 (b'%(a)s %(b)d', {b'a': b'x', b'b': 5}), (b'%(a)s', {'a': b'x'}), (b'%(a)s', 5), (b'%(a', {b'a': 1}), (b'%(a)*d', {b'a': 1}),
 (b'%(a)s', {b'a': b'1'}), (b'%(a)s %%', {b'a': b'1'}), (b'%(a)d %(a)x', {b'a': 255}), (b'%((a))s', {b'(a)': b'p'}), (b'%()s', {b'': b'e'}),
 (b'%s %(a)s', {b'a': 1}), (b'%(a)s %s', {b'a': b'1'}), (b'%(a)s', M()), (b'%s', M()), (b'abc', M()),
 (b'%%', ()), (b'%d %d', (1,)), (b'%d', (1, 2)), (b'%', ()), (b'%z', 1), (b'abc', 5), (b'abc', ()), (b'abc', {}), (b'abc', []), (b'abc', b'x'),
 (b'abc', 'x'), (b'%s', (b'a',)), (b'%5s|', b'ab'), (b'%-5s|', b'ab'), (b'%.1s', b'abc'), (b'%5.1s|', b'abc'), (b'%5c|', 65), (b'%-5c|', 65),
 (b'%5r|', 'a'), (b'%.2r', 'abc'), (b'%5a|', '\xe9'), (b'%ld', 5), (b'%hd', 5), (b'%Ld', 5), (b'%lld', 5), (b'%lx', 255),
 (b'%\xff', 1), (b'%5\xff', 1), (b'%.\xff', 1), (b'%(a)\xff', {'a': 1}), (b'%(a)\xff', {b'a': 1}), (b'%5%', ()), (b'%-%', ()),
 (b'%99999999999999999999d', 1), (b'%9223372036854775807d', 1), (b'%.2147483648d', 1),
 (b'%*d', (2**62, 1)), (b'%c%c%c', (1, 2, 3)), (b'%s%s', (b'a', b'b')), (b'\x00%d\x00', 5), (b'%d\x00%s', (1, b'\x00')),
 (b'%s', BS(b'')), (b'%x' * 100, tuple(range(100))), (b'%(x)s' * 3, {b'x': b'ab'}),
 (b'%s', b'x' * 1000), (b'%1000d', 1), (b'%-1000s|', b'x'), (b'%.1000f', 1.0),
]
for fmt, args in cases:
    show(lambda: fmt % args)
show(lambda: b'%s' % type)
print(b'%s' % (b'a',) == b'a', BS(b'%d') % 3, type(BS(b'%d') % 3))
`)
}

// TestBytesHex checks bytes.hex (pystrhex.go) with every kind of
// separator and of bytes_per_sep and their errors, and bytes.fromhex
// (_PyBytes_FromHex) with whitespace, errors and subclasses whose
// __new__ or __init__ sees the result.
func TestBytesHex(t *testing.T) {
	checkSameAsCPython(t, bytesTestPrelude+`

for t in (b'', b'\x00', b'\xff', b'\xb9\x01\xef', bytes(range(16)), bytes(range(0, 256, 17))):
    print(t.hex(), end=' | ')
    for sep in (':', b'-', ' ', b'\x00', BS(b'_')):
        for n in (1, 2, 3, -1, -2, -3, 0, 100, -100, 2**31 - 1, -2**31):
            print(t.hex(sep, n), end=' ')
    print()
show(b'ab'.hex, '::')
show(b'ab'.hex, '')
show(b'ab'.hex, b'')
show(b'ab'.hex, '\xe9')
show(b'ab'.hex, '€')
show(b'ab'.hex, '\U0001f600')
show(b'ab'.hex, b'\xff')
show(b'ab'.hex, b'\x80')
show(b'ab'.hex, 1)
show(b'ab'.hex, [1])
show(b'ab'.hex, ['a'])
show(b'ab'.hex, (1,))
show(b'ab'.hex, ':', 2**31)
show(b'ab'.hex, ':', -2**31 - 1)
show(b'ab'.hex, ':', 'x')
show(b'ab'.hex, ':', 1.5)
show(b'ab'.hex, ':', I(1))
show(b'abc'.hex, sep=':', bytes_per_sep=2)
show(b'abc'.hex, bytes_per_sep=2)
show(b'abc'.hex, sep=None)
show(b'abc'.hex, ':', 1, 2)
show(b'abc'.hex, sepp=':')
show(b''.hex, '::')
show(b''.hex, 1)
show(BS(b'\x01').hex)
for s in ('', ' ', '41', '41 42', ' 41 42 ', '4142', '41\t42\n43\x0b44\x0c45\r46', 'a', '4', '41 4', '41 4 2', '4x', 'x4', 'gg',
          '\xe9', '41\xe9', '41€', '41 \U0001f600', '0A0b', 'B9 01EF', '41  ', '  ', '41\x00', '\x00',
          '41\x1c42', '41\x85', ' 4', '4 ', '41 4 ', '41\t', '\t'):
    show(bytes.fromhex, s)
for b in (b'', b'41', b' 41 42 ', b'4', b'41 4', b'\xe9', b'4x', b'41\x00', b'41 ', BS(b'4142')):
    show(bytes.fromhex, b)
show(bytes.fromhex, 1)
show(bytes.fromhex, None)
show(bytes.fromhex, ['41'])
show(bytes.fromhex)
show(bytes.fromhex, '41', '42')
show(bytes.fromhex, string='41')
show(BS.fromhex, '4142')
print(type(BS.fromhex('41')))
class BI(bytes):
    def __new__(cls, value):
        print('BI.__new__', repr(value))
        return bytes.__new__(cls, value + b'!')
show(BI.fromhex, '4142')
print(type(BI.fromhex('41')))
class BR(bytes):
    def __init__(self, value):
        print('BR.__init__', repr(value))
show(BR.fromhex, '43')
show(b'x'.fromhex, '41')
show(bytes.fromhex.__self__)
`)
}

// TestBytesWarning checks the BytesWarning of comparisons with str and
// int and of str(bytes) when bytes_warning is set (-b), with an "error"
// filter, as -bb makes it: what CPython's -bb prints for these
// expressions. (orochi's -bb itself needs the warnings module, which the
// import system cannot import yet.) Without -b nothing warns
// (TestBytesBasics).
func TestBytesWarning(t *testing.T) {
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

	b := PyBytes_FromString("a")
	for _, c := range []struct {
		what string
		v    func() Value
		want string
	}{
		{"b'a' == 'a'", func() Value { return bytes_richcompare(ts, b, PyUnicode_FromString("a"), Py_EQ) }, "BytesWarning: Comparison between bytes and string"},
		{"'a' != b'a'", func() Value { return bytes_richcompare(ts, PyUnicode_FromString("a"), b, Py_NE) }, "BytesWarning: Comparison between bytes and string"},
		{"b'a' == 97", func() Value { return bytes_richcompare(ts, b, MakeInt(97), Py_EQ) }, "BytesWarning: Comparison between bytes and int"},
		{"b'a' != True", func() Value { return bytes_richcompare(ts, b, Py_True, Py_NE) }, "BytesWarning: Comparison between bytes and int"},
		{"b'a' < 'a'", func() Value { return bytes_richcompare(ts, b, PyUnicode_FromString("a"), Py_LT) }, "NotImplemented"},
		{"b'a' == 1.5", func() Value { return bytes_richcompare(ts, b, PyFloat_FromDouble(1.5), Py_EQ) }, "NotImplemented"},
		{"b'a' == b'a'", func() Value { return bytes_richcompare(ts, b, PyBytes_FromString("a"), Py_EQ) }, "True"},
		{"str(b'a')", func() Value { return PyObject_Str(ts, b) }, "BytesWarning: str() on a bytes instance"},
		{"repr(b'a')", func() Value { return PyObject_Repr(ts, b) }, `"b'a'"`},
	} {
		if got := bytesResult(t, ts, c.v()); got != c.want {
			t.Errorf("%s with bytes_warning: %s, want %s", c.what, got, c.want)
		}
	}
	config.BytesWarning = 0
	if got := bytesResult(t, ts, PyObject_Str(ts, b)); got != `"b'a'"` {
		t.Errorf("str(b'a') without bytes_warning: %s", got)
	}
}

// TestBytesDocs checks the docstrings and text signatures of the
// attributes of bytes and of its iterator, and dir() of both. Left out:
// __buffer__, which needs the slot of bf_getbuffer in typeslots.go.
func TestBytesDocs(t *testing.T) {
	checkSameAsCPython(t, `
for name in sorted(bytes.__dict__):
    if name == '__buffer__':
        continue
    obj = bytes.__dict__[name]
    print(name, type(obj).__name__, repr(getattr(obj, '__doc__', None)), repr(getattr(obj, '__text_signature__', None)))
it = type(iter(b''))
for name in sorted(it.__dict__):
    obj = it.__dict__[name]
    print('it', name, type(obj).__name__, repr(getattr(obj, '__doc__', None)), repr(getattr(obj, '__text_signature__', None)))
print(repr(bytes.__doc__), repr(bytes.__text_signature__), repr(it.__doc__))
print(sorted(n for n in dir(bytes) if n != '__buffer__'))
print(sorted(dir(iter(b''))))
`)
}

// bytesResult formats v: repr(v), or the type and the message of the
// exception raised when v is NULL.
func bytesResult(t *testing.T, ts *ThreadState, v Value) string {
	t.Helper()
	if v.IsNULL() {
		return bytesException(t, ts)
	}
	return reprOf(t, ts, v)
}

// bytesException returns the type and the message of the exception
// raised ("Type: message"), and clears it.
func bytesException(t *testing.T, ts *ThreadState) string {
	t.Helper()
	exc := PyErr_GetRaisedException(ts)
	if exc.IsNULL() {
		t.Fatal("no exception raised")
	}
	s := PyObject_Str(ts, exc)
	if s.IsNULL() {
		t.Fatalf("str() of the exception: %s", formatExceptionForPanic(ts))
	}
	return Py_TYPE(exc).TpName + ": " + asStr(s).goString()
}

// TestBytesFromFormat checks PyBytes_FromFormat with the cases of
// CPython's test_bytes.FromFormat... (Lib/test/test_bytes.py,
// test_from_format, which calls the C function through ctypes): the
// conversions, the minimum and maximum integers of each size, the ignored
// width, the precision of %s, %%, the invalid formats that are copied, and
// the OverflowError of %c.
func TestBytesFromFormat(t *testing.T) {
	ts := newTestThreadState(t)
	var x int
	ptr := &x
	obj := PyBytes_FromString("obj")
	for _, c := range []struct {
		format string
		args   []any
		want   string
	}{
		{"format", nil, "b'format'"},
		{"Hello %s !", []any{"world"}, "b'Hello world !'"},
		{"c=%c", []any{0}, `b'c=\x00'`},
		{"c=%c", []any{int('@')}, "b'c=@'"},
		{"c=%c", []any{255}, `b'c=\xff'`},
		{"d=%d ld=%ld zd=%zd", []any{int32(1), int64(2), 3}, "b'd=1 ld=2 zd=3'"},
		{"d=%d ld=%ld zd=%zd", []any{int32(-1), int64(-2), -3}, "b'd=-1 ld=-2 zd=-3'"},
		{"u=%u lu=%lu zu=%zu", []any{uint32(123), uint64(456), uint(789)}, "b'u=123 lu=456 zu=789'"},
		{"i=%i", []any{123}, "b'i=123'"},
		{"i=%i", []any{-123}, "b'i=-123'"},
		{"x=%x", []any{0xabc}, "b'x=abc'"},
		{"ptr=%p", []any{ptr}, fmt.Sprintf("b'ptr=%p'", ptr)},
		{"ptr=%p", []any{obj}, fmt.Sprintf("b'ptr=%p'", obj.O)},
		{"s=%s", []any{"cstr"}, "b's=cstr'"},
		{"%d", []any{int32(math.MinInt32)}, "b'-2147483648'"},
		{"%d", []any{int32(math.MaxInt32)}, "b'2147483647'"},
		{"%ld", []any{int64(math.MinInt64)}, "b'-9223372036854775808'"},
		{"%ld", []any{int64(math.MaxInt64)}, "b'9223372036854775807'"},
		{"%lu", []any{uint64(math.MaxUint64)}, "b'18446744073709551615'"},
		{"%zd", []any{math.MinInt}, "b'-9223372036854775808'"},
		{"%zd", []any{math.MaxInt}, "b'9223372036854775807'"},
		{"%zu", []any{uint(math.MaxUint)}, "b'18446744073709551615'"},
		// An int is a C int for %d, %i, %u and %x.
		{"%d %i %u %x", []any{1 << 32, -1 << 32, -1, -1}, "b'0 0 4294967295 ffffffff'"},
		// width and precision (width is currently ignored)
		{"%5s", []any{"a"}, "b'a'"},
		{"%.3s", []any{"abcdef"}, "b'abc'"},
		{"%.10s|%-5d|%05x", []any{"abc", 42, 255}, "b'abc|42|ff'"},
		// '%%' formatter
		{"%%", nil, "b'%'"},
		{"[%%]", nil, "b'[%]'"},
		{"%%%c", []any{int('_')}, "b'%_'"},
		{"%%s", nil, "b'%s'"},
		// Invalid formats and partial formatting
		{"%", nil, "b'%'"},
		{"x=%i y=%", []any{2, 3}, "b'x=2 y=%'"},
		{"a%yb%d", []any{1}, "b'a%yb%d'"},
		{"a%lxb", []any{1}, "b'a%lxb'"},
		// %c must raise OverflowError for values not in the range [0; 255]
		{"%c", []any{-1}, "OverflowError: PyBytes_FromFormatV(): %c format expects an integer in range [0; 255]"},
		{"%c", []any{256}, "OverflowError: PyBytes_FromFormatV(): %c format expects an integer in range [0; 255]"},
		// empty strings
		{"", nil, "b''"},
		{"%s", []any{""}, "b''"},
		// C strings end at their NUL, the format too
		{"%s|", []any{"a\x00b"}, "b'a|'"},
		{"ab\x00%d", []any{1}, "b'ab'"},
		// past the writer's small buffer
		{strings.Repeat("x", 600) + "%d", []any{7}, "b'" + strings.Repeat("x", 600) + "7'"},
		{"<%s>", []any{strings.Repeat("ab", 400)}, "b'<" + strings.Repeat("ab", 400) + ">'"},
		{strings.Repeat("%d", 300), func() []any {
			a := make([]any, 300)
			for i := range a {
				a[i] = i
			}
			return a
		}(), func() string {
			var b strings.Builder
			for i := 0; i < 300; i++ {
				fmt.Fprint(&b, i)
			}
			return "b'" + b.String() + "'"
		}()},
	} {
		got := bytesResult(t, ts, PyBytes_FromFormat(ts, c.format, c.args...))
		if got != c.want {
			t.Errorf("PyBytes_FromFormat(%q, %v):\n got %s\nwant %s", c.format, c.args, got, c.want)
		}
	}
}

// TestBytesCAPI checks the rest of the C API of bytesobject.go: the
// accessors and their errors, PyBytes_Repr, PyBytes_Concat,
// PyBytes_ConcatAndDel, _PyBytes_Resize, PyBytes_Join, _PyBytes_Find and
// _PyBytes_ReverseFind, PyBytes_FromObject and PyObject_Bytes, with the
// results of the C functions.
func TestBytesCAPI(t *testing.T) {
	ts := newTestThreadState(t)
	b := func(s string) Value { return PyBytes_FromString(s) }
	check := func(what, got, want string) {
		t.Helper()
		if got != want {
			t.Errorf("%s:\n got %s\nwant %s", what, got, want)
		}
	}

	// The accessors.
	check("PyBytes_Size(b'abc')", fmt.Sprint(PyBytes_Size(ts, b("abc"))), "3")
	check("PyBytes_Size(1)", fmt.Sprint(PyBytes_Size(ts, MakeInt(1))), "-1")
	check("PyBytes_Size(1) raises", bytesException(t, ts), "TypeError: expected bytes, int found")
	if s, ok := PyBytes_AsString(ts, b("a\x00b")); !ok || s != "a\x00b" {
		t.Errorf("PyBytes_AsString(b'a\\x00b') = %q, %v", s, ok)
	}
	if _, ok := PyBytes_AsString(ts, PyUnicode_FromString("x")); ok {
		t.Error("PyBytes_AsString('x') succeeded")
	} else {
		check("PyBytes_AsString('x') raises", bytesException(t, ts), "TypeError: expected bytes, str found")
	}
	var s string
	var n int
	check("PyBytes_AsStringAndSize(b'a\\x00b', &s, &n)", fmt.Sprint(PyBytes_AsStringAndSize(ts, b("a\x00b"), &s, &n), " ", strings.ReplaceAll(s, "\x00", "\\0"), " ", n), "0 a\\0b 3")
	check("PyBytes_AsStringAndSize(b'ab', &s, NULL)", fmt.Sprint(PyBytes_AsStringAndSize(ts, b("ab"), &s, nil), " ", s), "0 ab")
	check("PyBytes_AsStringAndSize(b'a\\x00b', &s, NULL)", fmt.Sprint(PyBytes_AsStringAndSize(ts, b("a\x00b"), &s, nil)), "-1")
	check("PyBytes_AsStringAndSize(b'a\\x00b', &s, NULL) raises", bytesException(t, ts), "ValueError: embedded null byte")
	check("PyBytes_AsStringAndSize(1.5, &s, &n)", fmt.Sprint(PyBytes_AsStringAndSize(ts, PyFloat_FromDouble(1.5), &s, &n)), "-1")
	check("PyBytes_AsStringAndSize(1.5, &s, &n) raises", bytesException(t, ts), "TypeError: expected bytes, float found")
	check("PyBytes_AsStringAndSize(b'', NULL, &n)", fmt.Sprint(PyBytes_AsStringAndSize(ts, b(""), nil, &n)), "-1")
	if exc := bytesException(t, ts); !strings.HasPrefix(exc, "SystemError: ") || !strings.HasSuffix(exc, "bad argument to internal function") {
		t.Errorf("PyBytes_AsStringAndSize(b'', NULL, &n) raises %s", exc)
	}
	check("PyBytes_FromStringAndSizeNULL(-1)", bytesResult(t, ts, PyBytes_FromStringAndSizeNULL(ts, -1)), "SystemError: Negative size passed to PyBytes_FromStringAndSize")
	check("PyBytes_FromStringAndSizeNULL(1 << 40)", bytesResult(t, ts, PyBytes_FromStringAndSizeNULL(ts, 1<<40)), "MemoryError: ")
	check("PyBytes_FromStringAndSizeNULL(PY_SSIZE_T_MAX)", bytesResult(t, ts, PyBytes_FromStringAndSizeNULL(ts, math.MaxInt)), "OverflowError: byte string is too large")
	if v := PyBytes_FromStringAndSizeNULL(ts, 0); !Is(v, bytes_get_empty()) {
		t.Error("PyBytes_FromStringAndSize(NULL, 0) is not the empty singleton")
	}
	if !Is(b("q"), b("q")) || !Is(bytesCopy([]byte("q")), b("q")) || Is(b("qq"), b("qq")) {
		t.Error("the single-byte objects are not singletons")
	}

	// PyBytes_Repr with and without smartquotes.
	for _, c := range []struct {
		s           string
		smartquotes int
		want        string
	}{
		{"abc", 1, `b'abc'`},
		{"'", 1, `b"'"`},
		{"'", 0, `b'\''`},
		{`'"`, 1, `b'\'"'`},
		{`"`, 0, `b'"'`},
		{"\x00\t\n\r\\\x7f\x80\xff ~", 1, `b'\x00\t\n\r\\\x7f\x80\xff ~'`},
	} {
		r := PyBytes_Repr(ts, b(c.s), c.smartquotes)
		got := bytesResult(t, ts, r)
		if !r.IsNULL() {
			got = asStr(r).goString()
		}
		check(fmt.Sprintf("PyBytes_Repr(%q, %d)", c.s, c.smartquotes), got, c.want)
	}

	// PyBytes_Concat and PyBytes_ConcatAndDel.
	v := b("ab")
	PyBytes_Concat(ts, &v, b("cd"))
	check("PyBytes_Concat(b'ab', b'cd')", bytesResult(t, ts, v), "b'abcd'")
	PyBytes_ConcatAndDel(ts, &v, b("e"))
	check("PyBytes_ConcatAndDel(b'abcd', b'e')", bytesResult(t, ts, v), "b'abcde'")
	PyBytes_Concat(ts, &v, PyUnicode_FromString("f"))
	if !v.IsNULL() {
		t.Error("PyBytes_Concat with a str left *pv")
	}
	check("PyBytes_Concat(b'abcde', 'f') raises", bytesException(t, ts), "TypeError: can't concat str to bytes")
	v = NULL
	PyBytes_Concat(ts, &v, b("x"))
	if !v.IsNULL() || PyErr_Occurred(ts) != nil {
		t.Error("PyBytes_Concat with *pv NULL changed something")
	}
	v = b("x")
	PyBytes_Concat(ts, &v, NULL)
	if !v.IsNULL() || PyErr_Occurred(ts) != nil {
		t.Error("PyBytes_Concat with w NULL did not clear *pv")
	}

	// _PyBytes_Resize.
	for _, c := range []struct {
		s    string
		size int
		want string
	}{
		{"abcdef", 3, "b'abc'"},
		{"abc", 5, `b'abc\x00\x00'`},
		{"abc", 3, "b'abc'"},
		{"", 2, `b'\x00\x00'`},
		{"abc", 0, "b''"},
		{"abc", -1, "SystemError"},
		{"abc", 1 << 40, "MemoryError: "},
	} {
		v := b(c.s)
		rc := _PyBytes_Resize(ts, &v, c.size)
		var got string
		if rc < 0 {
			if !v.IsNULL() {
				t.Errorf("_PyBytes_Resize(%q, %d) failed and left *pv", c.s, c.size)
			}
			got = bytesException(t, ts)
			if c.want == "SystemError" && strings.HasPrefix(got, "SystemError: ") {
				got = "SystemError"
			}
		} else {
			got = bytesResult(t, ts, v)
			if hash := get_ob_shash(asBytes(v)); hash != -1 && c.size != len(c.s) && c.size != 0 {
				t.Errorf("_PyBytes_Resize(%q, %d) kept the hash %d", c.s, c.size, hash)
			}
		}
		check(fmt.Sprintf("_PyBytes_Resize(%q, %d)", c.s, c.size), got, c.want)
	}
	v = PyUnicode_FromString("abc")
	if _PyBytes_Resize(ts, &v, 1) != -1 || !v.IsNULL() {
		t.Error("_PyBytes_Resize of a str did not fail")
	} else if exc := bytesException(t, ts); !strings.HasPrefix(exc, "SystemError: ") {
		t.Errorf("_PyBytes_Resize of a str raised %s", exc)
	}
	// The hash of a resized object is computed again.
	v = b("hashme")
	PyObject_Hash(ts, v)
	_PyBytes_Resize(ts, &v, 4)
	check("hash(_PyBytes_Resize(b'hashme', 4))", fmt.Sprint(PyObject_Hash(ts, v)), fmt.Sprint(PyObject_Hash(ts, b("hash"))))

	// PyBytes_Join.
	list := func(items ...Value) Value {
		l := PyList_New(len(items))
		for i, it := range items {
			PyList_SET_ITEM(l, i, it)
		}
		return l.value()
	}
	check("PyBytes_Join(b', ', [b'a', b'b'])", bytesResult(t, ts, PyBytes_Join(ts, b(", "), list(b("a"), b("b")))), "b'a, b'")
	check("PyBytes_Join(b'', [])", bytesResult(t, ts, PyBytes_Join(ts, b(""), list())), "b''")
	check("PyBytes_Join(b'-', [b'a', 1])", bytesResult(t, ts, PyBytes_Join(ts, b("-"), list(b("a"), MakeInt(1)))), "TypeError: sequence item 1: expected a bytes-like object, int found")
	check("PyBytes_Join(b'-', 5)", bytesResult(t, ts, PyBytes_Join(ts, b("-"), MakeInt(5))), "TypeError: can only join an iterable")
	check("PyBytes_Join('-', [])", bytesResult(t, ts, PyBytes_Join(ts, PyUnicode_FromString("-"), list())), "TypeError: sep: expected bytes, got str")
	if PyBytes_Join(ts, NULL, list()).IsNULL() {
		if exc := bytesException(t, ts); !strings.HasPrefix(exc, "SystemError: ") {
			t.Errorf("PyBytes_Join(NULL, []) raised %s", exc)
		}
	} else {
		t.Error("PyBytes_Join(NULL, []) succeeded")
	}
	only := b("only")
	if !Is(PyBytes_Join(ts, b("-"), list(only)), only) {
		t.Error("PyBytes_Join(b'-', [x]) is not x")
	}

	// _PyBytes_Find and _PyBytes_ReverseFind.
	for _, c := range []struct {
		haystack, needle string
		offset           int
		find, rfind      int
	}{
		{"abcabc", "bc", 0, 1, 4},
		{"abcabc", "bc", 10, 11, 14},
		{"abcabc", "", 3, 3, 9},
		{"abc", "abcd", 0, -1, -1},
		{"abc", "c", 0, 2, 2},
		{"abc", "abc", 5, 5, 5},
		{"aaaa", "aa", 0, 0, 2},
		{"", "", 0, 0, 0},
		{"xyz", "q", 0, -1, -1},
		{strings.Repeat("ab", 100) + "abc", "abc", 0, 200, 200},
	} {
		check(fmt.Sprintf("_PyBytes_Find(%q, %q, %d)", c.haystack, c.needle, c.offset),
			fmt.Sprint(_PyBytes_Find([]byte(c.haystack), []byte(c.needle), c.offset)), fmt.Sprint(c.find))
		check(fmt.Sprintf("_PyBytes_ReverseFind(%q, %q, %d)", c.haystack, c.needle, c.offset),
			fmt.Sprint(_PyBytes_ReverseFind([]byte(c.haystack), []byte(c.needle), c.offset)), fmt.Sprint(c.rfind))
	}

	// PyBytes_FromObject and PyObject_Bytes.
	tuple := tupleFromSlice([]Value{MakeInt(104), MakeInt(105)}).value()
	check("PyBytes_FromObject(b'x')", bytesResult(t, ts, PyBytes_FromObject(ts, b("x"))), "b'x'")
	check("PyBytes_FromObject([104, 105])", bytesResult(t, ts, PyBytes_FromObject(ts, list(MakeInt(104), MakeInt(105)))), "b'hi'")
	check("PyBytes_FromObject((104, 105))", bytesResult(t, ts, PyBytes_FromObject(ts, tuple)), "b'hi'")
	check("PyBytes_FromObject([256])", bytesResult(t, ts, PyBytes_FromObject(ts, list(MakeInt(256)))), "ValueError: bytes must be in range(0, 256)")
	check("PyBytes_FromObject('x')", bytesResult(t, ts, PyBytes_FromObject(ts, PyUnicode_FromString("x"))), "TypeError: cannot convert 'str' object to bytes")
	check("PyBytes_FromObject(5)", bytesResult(t, ts, PyBytes_FromObject(ts, MakeInt(5))), "TypeError: cannot convert 'int' object to bytes")
	x := b("same")
	if !Is(PyBytes_FromObject(ts, x), x) || !Is(PyObject_Bytes(ts, x), x) {
		t.Error("PyBytes_FromObject(b) or PyObject_Bytes(b) is not b")
	}
	check("PyObject_Bytes(NULL)", bytesResult(t, ts, PyObject_Bytes(ts, NULL)), "b'<NULL>'")
	check("PyObject_Bytes(5)", bytesResult(t, ts, PyObject_Bytes(ts, MakeInt(5))), "TypeError: cannot convert 'int' object to bytes")
	check("PyObject_Bytes([1])", bytesResult(t, ts, PyObject_Bytes(ts, list(MakeInt(1)))), `b'\x01'`)
}

// TestBytesWriter checks the _PyBytesWriter: writes that stay in the
// small buffer and writes past it, overallocation, Finish of nothing,
// and the MemoryError of a size past PY_SSIZE_T_MAX.
func TestBytesWriter(t *testing.T) {
	ts := newTestThreadState(t)
	for _, overallocate := range []int{0, 1} {
		var w _PyBytesWriter
		_PyBytesWriter_Init(&w)
		str := _PyBytesWriter_Alloc(ts, &w, 10)
		if str != 0 || w.use_small_buffer == 0 || w.allocated != 512 {
			t.Fatalf("_PyBytesWriter_Alloc: str %d, small buffer %d, allocated %d", str, w.use_small_buffer, w.allocated)
		}
		w.overallocate = overallocate
		// The caller writes the bytes it allocated itself.
		copy(_PyBytesWriter_AsString(&w)[str:], "0123456789")
		str += 10
		var want strings.Builder
		want.WriteString("0123456789")
		for i := 0; i < 200; i++ {
			chunk := fmt.Sprintf("<%d>", i)
			str = _PyBytesWriter_WriteBytes(ts, &w, str, []byte(chunk))
			if str < 0 {
				t.Fatal(formatExceptionForPanic(ts))
			}
			want.WriteString(chunk)
		}
		if w.use_small_buffer != 0 {
			t.Errorf("overallocate %d: still in the small buffer after %d bytes", overallocate, str)
		}
		if overallocate != 0 && w.allocated <= w.min_size {
			t.Errorf("overallocate 1: allocated %d for %d bytes", w.allocated, w.min_size)
		}
		if overallocate == 0 && w.allocated != w.min_size {
			t.Errorf("overallocate 0: allocated %d for %d bytes", w.allocated, w.min_size)
		}
		got := _PyBytesWriter_Finish(ts, &w, str)
		if got.IsNULL() || PyBytes_AS_STRING(got) != want.String() {
			t.Errorf("overallocate %d: _PyBytesWriter_Finish = %s", overallocate, bytesResult(t, ts, got))
		}
	}

	var w _PyBytesWriter
	_PyBytesWriter_Init(&w)
	str := _PyBytesWriter_Alloc(ts, &w, 0)
	if got := _PyBytesWriter_Finish(ts, &w, str); !Is(got, bytes_get_empty()) {
		t.Errorf("_PyBytesWriter_Finish of nothing = %s", bytesResult(t, ts, got))
	}

	_PyBytesWriter_Init(&w)
	str = _PyBytesWriter_Alloc(ts, &w, 3)
	str = _PyBytesWriter_WriteBytes(ts, &w, str, "abc")
	if got := _PyBytesWriter_Finish(ts, &w, str); got.IsNULL() || PyBytes_AS_STRING(got) != "abc" {
		t.Errorf("_PyBytesWriter_Finish of the small buffer = %s", bytesResult(t, ts, got))
	}

	_PyBytesWriter_Init(&w)
	str = _PyBytesWriter_Alloc(ts, &w, 10)
	if got := _PyBytesWriter_Prepare(ts, &w, str, math.MaxInt-5); got != -1 {
		t.Errorf("_PyBytesWriter_Prepare past PY_SSIZE_T_MAX = %d", got)
	} else if exc := bytesException(t, ts); exc != "MemoryError: " {
		t.Errorf("_PyBytesWriter_Prepare past PY_SSIZE_T_MAX raised %s", exc)
	}
	_PyBytesWriter_Init(&w)
	str = _PyBytesWriter_Alloc(ts, &w, 10)
	if got := _PyBytesWriter_Prepare(ts, &w, str, 1<<40); got != -1 {
		t.Errorf("_PyBytesWriter_Prepare of 1 TiB = %d", got)
	} else if exc := bytesException(t, ts); exc != "MemoryError: " {
		t.Errorf("_PyBytesWriter_Prepare of 1 TiB raised %s", exc)
	}

	// _PyBytes_Repeat with the source inside the destination.
	dest := make([]byte, 10)
	copy(dest, "ab")
	_PyBytes_Repeat(dest, 9, dest[:2], 2)
	if string(dest) != "ababababa\x00" {
		t.Errorf("_PyBytes_Repeat = %q", dest)
	}
	dest = make([]byte, 4)
	_PyBytes_Repeat(dest, 4, "x", 1)
	if string(dest) != "xxxx" {
		t.Errorf("_PyBytes_Repeat of one byte = %q", dest)
	}
}

// bytesEscapeCases are the inputs of TestBytesDecodeEscape with their
// error handlers ("" for NULL).
var bytesEscapeCases = []struct {
	s, errors string
}{
	{"", "strict"},
	{"abc", "strict"},
	{`\n\t\r\a\b\f\v\0\\\'\"`, "strict"},
	{`\x41\x4a\x4A`, "strict"},
	{`\101\7\77\777`, "strict"},
	{`\400`, "strict"},
	{`\q`, "strict"},
	{`\8\9`, "strict"},
	{`\N{DIGIT ONE}\u0041\U00000041`, "strict"},
	{"\xff\\xff", "strict"},
	{"a\\\nb", "strict"},
	{`\`, "strict"},
	{`\`, "ignore"},
	{`\x`, "strict"},
	{`\x`, "ignore"},
	{`\x`, "replace"},
	{`\x`, ""},
	{`\x4`, "strict"},
	{`\x4`, "ignore"},
	{`\x4`, "replace"},
	{`\x4g`, "strict"},
	{`\x4g`, "ignore"},
	{`\x4g`, "replace"},
	{`ab\xzz`, "replace"},
	{`\x`, "unknown"},
	{`\q\x4`, "ignore"},
	{`\777\q`, "strict"},
	{strings.Repeat(`\x41`, 300) + strings.Repeat("b", 300), "strict"},
}

// TestBytesDecodeEscape checks PyBytes_DecodeEscape against CPython's
// _codecs.escape_decode, which calls it: the bytes decoded, the
// exceptions, and the DeprecationWarning of an invalid escape (raised
// with an "error" filter).
func TestBytesDecodeEscape(t *testing.T) {
	var py strings.Builder
	py.WriteString("import _codecs, warnings\ncases = [\n")
	for _, c := range bytesEscapeCases {
		errors := "None"
		if c.errors != "" {
			errors = fmt.Sprintf("%q", c.errors)
		}
		fmt.Fprintf(&py, "    (bytes.fromhex(%q), %s),\n", fmt.Sprintf("%x", c.s), errors)
	}
	py.WriteString(`]
for s, errors in cases:
    with warnings.catch_warnings(record=True) as w:
        warnings.simplefilter('always')
        try:
            r = _codecs.escape_decode(s, errors)[0]
        except BaseException as e:
            print(type(e).__name__ + ': ' + str(e))
        else:
            print(repr(r))
    for x in w:
        print('warning ' + x.category.__name__ + ': ' + str(x.message))
`)
	want := runCPython(t, py.String())

	w := newWarnTest(t)
	ts := w.ts
	filter := func(action string) {
		t.Helper()
		f := tupleFromSlice([]Value{PyUnicode_FromString(action), Py_None, typeValue(PyExc_Warning), Py_None, MakeInt(0)}).value()
		if msg := w.setFilter(f); msg != "ok" {
			t.Fatal(msg)
		}
		// warnings.simplefilter: the registries forget what they saw.
		for _, name := range []string{"_acquire_lock", "_filters_mutated_lock_held", "_release_lock"} {
			if w.call(name, nil).IsNULL() {
				t.Fatal(w.exception())
			}
		}
	}
	if msg := w.insertFilter(tupleFromSlice([]Value{PyUnicode_FromString("ignore"), Py_None, typeValue(PyExc_Warning), Py_None, MakeInt(0)}).value()); msg != "ok" {
		t.Fatal(msg)
	}
	var got strings.Builder
	for _, c := range bytesEscapeCases {
		errors := cstring{}
		if c.errors != "" {
			errors = cstr(c.errors)
		}
		filter("ignore")
		got.WriteString(bytesResult(t, ts, PyBytes_DecodeEscape(ts, c.s, errors, 0, cstring{})) + "\n")
		filter("error")
		if PyBytes_DecodeEscape(ts, c.s, errors, 0, cstring{}).IsNULL() {
			if exc := bytesException(t, ts); strings.HasPrefix(exc, "DeprecationWarning: ") {
				got.WriteString("warning " + exc + "\n")
			}
		}
	}
	if got.String() != want {
		t.Errorf("PyBytes_DecodeEscape differs from _codecs.escape_decode:\n%s", lineDiff(got.String(), want))
	}
}
