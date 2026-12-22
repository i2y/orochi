//go:build darwin || linux

// Tests of the array module (arraymodule.go), whose programs run with
// orochi and with CPython 3.15 (checkSameAsCPython), which must print
// the same.

package vm

import "testing"

// arrayPrelude defines the helpers of the array tests: show prints what
// a call returns or the exception it raises.
const arrayPrelude = `import array
def show(f, *args):
    try:
        r = f(*args)
    except Exception as e:
        print(type(e).__name__, e)
    else:
        print(repr(r))
`

// TestArrayModule compares the module's attributes, the type's interface
// and the errors of construction with CPython's.
func TestArrayModule(t *testing.T) {
	checkSameAsCPython(t, arrayPrelude+`
print(sorted(k for k in vars(array) if not k.startswith('__')))
print(array.typecodes, array.ArrayType is array.array, array._array_reconstructor is array._array_reconstructor)
print(repr(array.__doc__))
t = array.array
print(t.__name__, t.__module__, repr(t.__doc__), repr(t.__text_signature__))
print(repr(t.typecode.__doc__), repr(t.itemsize.__doc__))
show(array.array)
show(array.array, 'x')
show(array.array, 'i', 5)
show(array.array, b'i')
show(array.array, 'i', 'abc')
show(array.array, 'i', b'abc')
show(array.array, 'b', [300])
show(array.array, 'B', [-1])
a = array.array('i', [1, 2])
print(type(a), repr(a), a.typecode, a.itemsize)
`)
}

// TestArrayItems compares the arithmetic type codes: their item sizes,
// what they take and store, and the errors of out-of-range values.
func TestArrayItems(t *testing.T) {
	checkSameAsCPython(t, arrayPrelude+`
import sys
print([(c, array.array(c).itemsize) for c in array.typecodes])
show(array.array, 'u')
a = array.array('u', 'xy\\u20ac')
print(a, a.tolist(), a.tounicode())
show(array.array, 'u', b'bytes')
for c in 'bhBH':
    print(c, array.array(c).itemsize)
    a = array.array(c, [1, -1] if c in 'bh' else [1, 255])
    print(a.tolist())
    show(array.array, c, [2 ** (8 * array.array(c).itemsize)])
    show(array.array, c, [-1] if c.isupper() else [-(2 ** (8 * array.array(c).itemsize))])
for c in 'ilLqQ':
    a = array.array(c, [0, 1, 200 if c.isupper() else -1])
    if c.isupper():
        show(array.array, c, [0, 1, -1])
    print(c, a.itemsize, a.tolist())
print(array.array('f', [1.5, -2.25]).tolist())
print(array.array('d', [1.5, -2.25]).tolist())
a = array.array('w', 'xy\\u20ac')
print(a, a.tolist(), a.tounicode(), a.itemsize)
show(array.array, 'w', ['x'])
b = array.array('i', [1, 2, 3])
show(array.array, 'i', b)
show(array.array, 'i', memoryview(b))
show(array.array, 'i', array.array('d', [1.5]))
show(array.array, 'd', array.array('i', [1, 2]))
show(array.array, 'h', b'\x00\x01')
`)
}

// TestArrayOperations compares the operations of arrays: indexing,
// slicing, the methods, concatenation and repetition, comparison,
// iteration and the buffer.
func TestArrayOperations(t *testing.T) {
	checkSameAsCPython(t, arrayPrelude+`
a = array.array('i', [1, 2, 3, 4, 5])
print(a[0], a[-1], a[1:3], a[::-1], len(a), bytes(a).hex())
a[1] = 9
print(a)
a[1:3] = array.array('i', [7, 8, 9])
print(a, len(a))
del a[0]
del a[::2]
print(a)
show(lambda: a.__setitem__(0, 1.5))
show(lambda: a.__setitem__(slice(None), [1, 2]))
show(lambda: a.__setitem__(0, 'x'))
a = array.array('i', [1, 2])
a.append(3)
a.extend([4, 5])
a.extend(array.array('i', [6]))
print(a, a.count(4), a.index(5))
a.insert(0, 0)
print(a.pop(), a.pop(0), a)
a.remove(4)
print(a)
show(a.remove, 99)
show(a.index, 99)
print(a.index(3, 1), )
b = array.array('i', [1])
b.reverse()
print(b, b + a, a + array.array('i'), a * 2, 2 * a)
show(lambda: a + array.array('d'))
show(lambda: a + [1])
print(array.array('i', [1]) == array.array('i', [1]), array.array('i', [1]) < array.array('i', [2]),
      array.array('i', [1]) == array.array('d', [1]), array.array('i') == b'')
c = array.array('i')
print(c, bool(c), bool(a))
print([x * x for x in a])
print(list(iter(a)), [i for i in reversed(a)])
it = iter(a)
print(next(it), next(it), list(it))
show(a.fromlist, [1, 2])
x = array.array('i')
x.fromlist([3, 4])
print(x)
show(x.fromlist, 'xy')
`)
}

// TestArrayBuffer compares the buffer protocol of arrays and the bytes
// conversions: frombytes/tobytes, frombytes' copies, byteswap,
// fromunicode/tounicode and the memoryview over an array.
func TestArrayBuffer(t *testing.T) {
	checkSameAsCPython(t, arrayPrelude+`
a = array.array('i', [1, 2, 3])
m = memoryview(a)
print(m.format, m.itemsize, len(m), bytes(m) == a.tobytes())
print(a.tobytes() == bytes(a), bytes(a).hex())
b = array.array('i')
b.frombytes(a.tobytes())
print(b, b == a, type(bytes(a)))
c = array.array('h', [1, 2])
c.byteswap()
print(c.tolist(), bytes(c).hex())
c.byteswap()
print(c.tolist())
d = array.array('b', [1, 2, 3])
d.byteswap()
print(d.tolist())
show(array.array('i', [1]).byteswap)
u = array.array('u')
u.fromunicode('abc\\u20ac')
print(u.tolist(), u.tounicode(), len(u))
show(u.fromunicode, b'x')
print(array.array('u', 'xy').tobytes().hex())
m[0] = 9
print(a[0], a)
n = memoryview(array.array('d', [1.5]))
print(n[0])
s = array.array('i', [1, 2, 3])
v = memoryview(s)[1:]
print(v.format, len(v), v[0])
show(s.clear)
v.release()
s.clear()
show(len, s)
`)
}

// TestArrayReduce compares the reconstruction interface: reduce and
// _array_reconstructor, and array's resize behavior through insert/pop
// and the errors of bad indices.
func TestArrayReduce(t *testing.T) {
	checkSameAsCPython(t, arrayPrelude+`
a = array.array('i', [1, 2, 3])
r = a.__reduce_ex__(3)
print(len(r), r[0] is array._array_reconstructor, r[1][0] is array.array, r[1][1:], r[2:])
print(len(r))
a2 = array.array('i', [5, 6])
r2 = a2.__reduce_ex__(2)
print(len(r2), r2[1:])
show(array._array_reconstructor)
show(array._array_reconstructor, array.array, 'i')
show(array._array_reconstructor, array.array, 'q', 3)
show(array._array_reconstructor, array.array, 'q', 3, b'')
show(array._array_reconstructor, array.array, 'i', 8, b'\x01\x00\x00\x00')
import copy
print(copy.copy(a), copy.copy(a) == a, copy.copy(a) is a)
print(copy.deepcopy(a) == a)
c = array.array('i', [10, 20, 30, 40])
show(lambda: c[10])
show(lambda: c[-5])
print(c[-4], c[3])
show(c.insert, 'x', 1)
c.insert(100, 1)
print(c)
show(array.array('i', [1]).count, 'x')
`)
}

// TestArrayNaN tests that an item of an array or a memoryview that is a NaN
// equals nothing, itself included: C makes a new float of it for each
// comparison.
func TestArrayNaN(t *testing.T) {
	checkSameAsCPython(t, `import array
nan = float('nan')
for tc in 'efd':
    a = array.array(tc, [1.0, nan]); b = array.array(tc, [1.0, nan])
    print(tc, a == b, a != b, a < b, a <= b, a > b, a >= b, a == a, a != a)
    x = a[1]
    print(x in a, nan in a, a.count(x), a.count(1.0))
    for f in (a.index, a.remove):
        try: print(f(x))
        except ValueError as e: print(e)
    m, n = memoryview(a), memoryview(b)
    print(m == n, m == m, m.count(x), m.count(1), m.index(1.0))
    try: print(m.index(x))
    except ValueError as e: print(e)
    print(array.array('d', [nan]) == array.array('f', [nan]), array.array('d', [0.5]) == array.array('f', [0.5]))
for tc in ('Zf', 'Zd'):
    a = array.array(tc, [1.0, complex(nan, 0)]); b = array.array(tc, a)
    print(tc, a == b, a != b, a[1] in a, a.count(a[1]))
`)
}
