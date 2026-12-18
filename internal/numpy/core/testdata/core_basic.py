# The body of a test script: `mu` is numpy._core._multiarray_umath. The Go
# test runs it under orochi after a prelude of stub numpy packages; the
# oracle script (../tools/gen_expected.py) runs it under NumPy itself.

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, '!', type(e).__name__, str(e))
    else:
        print(label, '=', r)

def dt(d):
    return (d.str, d.kind, d.char, d.num, d.itemsize, d.alignment, d.byteorder,
            d.isbuiltin, d.isnative, d.flags, d.hasobject, d.names, d.fields,
            d.shape, d.ndim, d.subdtype, d.metadata, d.type.__name__, type(d).__name__,
            d.descr)

# dtypes
# orochi: names such as 'float64' are looked up in numpy's sctypeDict, which
# needs numpy's Python namespace (not in these tests).
for spec in ['f8', '<f8', '>f8', '=f8', '|f8', 'd', float, 'i8', '<i8', 'l', int,
             '?', 'b1', bool, None, b'f8']:
    show('dtype %r' % (spec,), lambda: dt(mu.dtype(spec)))
for spec in ['f3', 'x', '', 'int0', '<', 'i9', 'f16']:
    show('dtype error %r' % (spec,), lambda: mu.dtype(spec))
show('dtype is', lambda: (mu.dtype('f8') is mu.dtype(float), mu.dtype('<i8') is mu.dtype(int),
                          mu.dtype('=f8') is mu.dtype('f8'), mu.dtype('>f8') is mu.dtype('>f8')))
show('dtype eq', lambda: (mu.dtype('f8') == 'f8', mu.dtype('f8') == mu.dtype('>f8'), mu.dtype('f8') != 'i8',
                          mu.dtype('i8') == int, mu.dtype('?') == bool, mu.dtype('f8') == 'not a dtype',
                          mu.dtype('f8') == None))
show('dtype hash', lambda: (hash(mu.dtype('f8')) == hash(mu.dtype('d')),
                            hash(mu.dtype('i8')) == hash(mu.dtype(int)),
                            hash(mu.dtype('f8')) == hash(mu.dtype('i8'))))
show('dtype newbyteorder', lambda: (mu.dtype('f8').newbyteorder().str, mu.dtype('>f8').newbyteorder('=').str,
                                    mu.dtype('?').newbyteorder().str, mu.dtype('i8').newbyteorder('S').byteorder))
show('dtype bool', lambda: bool(mu.dtype('f8')))
show('dtype class', lambda: (type(mu.dtype('f8')).__name__, type(mu.dtype('f8')).__mro__[1].__name__,
                             type(mu.dtype('i8')).__mro__[1].__name__, type(mu.dtype('?')).__mro__[1].__name__,
                             type(mu.dtype('f8'))() is mu.dtype('f8')))
show('dtype base', lambda: mu.dtype('f8').base is mu.dtype('f8'))

# arrays
a = mu.array([[1.0, 2.0, 3.0], [4.0, 5.0, 6.0]])
def arr(x):
    return (x.tolist(), x.shape, x.strides, x.ndim, x.size, x.itemsize, x.nbytes, x.dtype.str)
show('a', lambda: arr(a))
show('a.base', lambda: a.base is None)
show('ints', lambda: arr(mu.array([1, 2, 3])))
show('bools', lambda: arr(mu.array([True, False])))
show('mixed', lambda: arr(mu.array([1, 2.5, True])))
show('intbool', lambda: arr(mu.array([[1], [True]])))
show('scalar', lambda: arr(mu.array(3.5)))
show('scalar int', lambda: arr(mu.array(7)))
show('empty list', lambda: arr(mu.array([])))
show('nested empty', lambda: arr(mu.array([[], []])))
show('tuple', lambda: arr(mu.array((1.0, (2.0)))))
show('dtype f8', lambda: arr(mu.array([1, 2], dtype='f8')))
show('dtype i8', lambda: arr(mu.array([1.5, 2.7, -3.9], dtype='i8')))
show('dtype ?', lambda: arr(mu.array([0, 1, 2], dtype=bool)))
show('dtype float', lambda: arr(mu.array([True, False], dtype=float)))
show('big int i8', lambda: mu.array([2**63], dtype='i8'))
show('ragged', lambda: mu.array([[1, 2], [3]]))
show('seq in item', lambda: mu.array([[1.0, 2.0]], dtype='f8').__setitem__(0, [[1, 2]]))
show('ndmin', lambda: arr(mu.array([1.0, 2.0], ndmin=3)))
show('copy False', lambda: mu.array([1, 2], copy=False))
show('same', lambda: mu.array(a, copy=False) is a)
show('copied', lambda: (mu.array(a) is a, arr(mu.array(a))))
show('from array dtype', lambda: arr(mu.array(a, dtype='f8')))
show('order F', lambda: arr(mu.array([[1, 2], [3, 4]], order='F')))
show('empty', lambda: (lambda e: (e.shape, e.strides, e.dtype.str))(mu.empty((2, 3))))
show('empty i8', lambda: (lambda e: (e.shape, e.strides, e.dtype.str))(mu.empty(4, dtype='i8')))
show('empty F', lambda: (lambda e: (e.shape, e.strides))(mu.empty((2, 3, 4), order='F')))
show('zeros', lambda: arr(mu.zeros((2, 2))))
show('zeros ?', lambda: arr(mu.zeros(3, dtype='?')))
show('zeros 0', lambda: arr(mu.zeros((0, 3))))
show('zeros neg', lambda: mu.zeros(-1))
show('zeros None', lambda: mu.zeros(None))
show('zeros order', lambda: mu.zeros(2, order='K'))
show('zeros bad order', lambda: mu.zeros(2, order='Q'))
show('zeros device', lambda: mu.zeros(2, device='gpu'))

# items and scalars
show('item', lambda: (mu.array([[5.5]]).item(), mu.array([1, 2, 3]).item(1), a.item(4), a.item(1, 2), a.item((0, 1))))
show('item err', lambda: a.item())
show('item err2', lambda: a.item(6))
show('item err3', lambda: a.item(1, 2, 3))
x = a[1, 2]
show('scalar f8', lambda: (type(x).__name__, float(x), isinstance(x, float)))
y = mu.array([1, 2, 3])[2]
show('scalar i8', lambda: (type(y).__name__, int(y), repr(y), str(y), float(y), bool(y), [10, 20, 30, 40][y]))
z = mu.array([True, False])[0]
show('scalar ?', lambda: (type(z).__name__, repr(z), str(z), bool(z), int(z), z is mu.array([True])[0]))
show('scalar mro', lambda: ([t.__name__ for t in type(x).__mro__], [t.__name__ for t in type(y).__mro__],
                            [t.__name__ for t in type(z).__mro__]))

# indexing
b = mu.array([[0, 1, 2, 3], [4, 5, 6, 7], [8, 9, 10, 11]])
show('b[1]', lambda: arr(b[1]))
show('b[-1]', lambda: arr(b[-1]))
show('b[1:]', lambda: arr(b[1:]))
show('b[:, 1]', lambda: arr(b[:, 1]))
show('b[::2, ::-1]', lambda: arr(b[::2, ::-1]))
show('b[..., 0]', lambda: arr(b[..., 0]))
show('b[None]', lambda: arr(b[None]))
show('b[1, None, 1:3]', lambda: arr(b[1, None, 1:3]))
show('b[5:]', lambda: arr(b[5:]))
show('b[...]', lambda: (arr(b[...]), b[...] is b, b[...].base is b))
show('b[1:].base', lambda: b[1:].base is b)
show('b[1:][1:].base', lambda: b[1:][1:].base is b)
show('b[3]', lambda: b[3])
show('b[1, 4]', lambda: b[1, 4])
show('b[1, 2, 3]', lambda: b[1, 2, 3])
show('b[..., ...]', lambda: b[..., ...])
show('b[1.0]', lambda: b[1.0])
show('b[a]', lambda: b[mu.array([1.0])])
show('0d[()]', lambda: (float(mu.array(2.5)[()]), type(mu.array(2.5)[()]).__name__))
show('0d[...]', lambda: arr(mu.array(2.5)[...]))
show('len', lambda: (len(b), len(b[0])))
show('len 0d', lambda: len(mu.array(1.0)))
show('iter', lambda: [r.tolist() for r in b])
c = mu.zeros((3, 4))
c[1] = 5
c[2, 1:3] = [7, 8]
c[0, -1] = 9.5
c[:, 0] = mu.array([1.0, 2.0, 3.0])
show('assign', lambda: c.tolist())
d = mu.zeros(4, dtype='i8')
d[1] = 3.9
d[2:] = True
show('assign i8', lambda: d.tolist())
show('assign err', lambda: c.__setitem__(5, 1))
show('assign err2', lambda: c.__setitem__((0, slice(None)), [1, 2]))
show('assign err3', lambda: c.__setitem__(0, 'abc'))
show('assign view', lambda: (lambda v: (v.__setitem__(0, 42.0), b.tolist()[0])[1])(b[0]))
v = b[1:, 1:]
v[0, 0] = 100
show('view write', lambda: b.tolist())

# shapes
e = mu.array([[1, 2, 3], [4, 5, 6]])
show('T', lambda: arr(e.T))
show('T.base', lambda: e.T.base is e)
show('transpose', lambda: (arr(e.transpose()), arr(e.transpose(1, 0)), arr(e.transpose((1, 0)))))
show('transpose err', lambda: e.transpose(0, 0))
show('transpose err2', lambda: e.transpose(0))
show('transpose err3', lambda: e.transpose(0, 2))
show('reshape', lambda: (arr(e.reshape(3, 2)), arr(e.reshape((6,))), arr(e.reshape(-1)), arr(e.reshape(1, -1, 2))))
show('reshape F', lambda: arr(e.reshape(3, 2, order='F')))
show('reshape T', lambda: arr(e.T.reshape(6)))
show('reshape view', lambda: e.reshape(3, 2).base is e)
show('reshape err', lambda: e.reshape(4))
show('reshape err2', lambda: e.reshape(-1, -1))
show('reshape None', lambda: (e.reshape(None).shape, e.reshape(None) is e, e.reshape(None).base is e))
show('reshape K', lambda: e.reshape(6, order='K'))
show('copy', lambda: (arr(e.copy()), e.copy() is e, e.copy().base is None))
show('copy F', lambda: arr(e.copy(order='F')))
show('copy T', lambda: arr(e.T.copy()))
show('astype', lambda: arr(e.astype('i8')))
show('3d', lambda: arr(mu.zeros((2, 3, 4)).transpose(2, 0, 1)))
