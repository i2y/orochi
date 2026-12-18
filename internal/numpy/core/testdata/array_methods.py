# The body of a test script: `mu` is numpy._core._multiarray_umath (see
# core_basic.py). ndarray methods: ravel, flatten, fill, squeeze, swapaxes,
# __array__, __copy__ and __deepcopy__. Dtypes are shown by .str.

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, '!', type(e).__name__, str(e))
    else:
        print(label, '=', r)

def arr(r):
    if type(r).__name__ == 'ndarray':
        return (r.tolist(), r.dtype.str, r.shape, r.strides)
    return (type(r).__name__, r)

def shares(a, b):
    return a.base is b or a.base is b.base and a.base is not None

a = mu.array([[1., 2., 3.], [4., 5., 6.]])
i = mu.array([[1, 2], [3, 4], [5, 6]])
b = mu.array([True, False, True])
t = a.T
s = a[:, ::2]
z = mu.zeros((1, 3, 1))
e = mu.zeros((0, 2))

for name, x in [('a', a), ('i', i), ('b', b), ('t', t), ('s', s), ('z', z), ('e', e)]:
    for order in ['C', 'F', 'A', 'K']:
        show('ravel %s %s' % (name, order), lambda: (lambda r: (arr(r), r.base is not None))(x.ravel(order)))
        show('flatten %s %s' % (name, order), lambda: (lambda r: (arr(r), r.base is None))(x.flatten(order)))
show('ravel default', lambda: arr(a.ravel()))
show('ravel kw', lambda: arr(t.ravel(order='F')))
show('ravel bad order', lambda: a.ravel('X'))
show('ravel too many', lambda: a.ravel('C', 'F'))
show('ravel view', lambda: a.ravel().base is a)
show('ravel copy', lambda: t.ravel().base is t)
show('flatten view', lambda: a.flatten().base is a)

def filled(x, v):
    r = x.fill(v)
    return r, arr(x)
show('fill f 7', lambda: filled(mu.zeros(3), 7))
show('fill f 2.5', lambda: filled(mu.zeros((2, 2)), 2.5))
show('fill i 3.9', lambda: filled(mu.zeros(3, dtype='i8'), 3.9))
show('fill i True', lambda: filled(mu.zeros(3, dtype='i8'), True))
show('fill b 0', lambda: filled(mu.zeros(3, dtype='?'), 2))
show('fill f nan', lambda: filled(mu.zeros(2), float('nan')))
show('fill strided', lambda: (lambda x: (x[::2].fill(-1.0), arr(x)))(mu.zeros(5)))
show('fill transposed', lambda: (lambda x: (x.T.fill(1), arr(x)))(mu.zeros((2, 3), dtype='i8')))
show('fill empty', lambda: filled(mu.zeros(0), 1.0))
show('fill 0d', lambda: filled(mu.array(1.0), 4.0))
show('fill i big', lambda: filled(mu.zeros(2, dtype='i8'), 2**70))
show('fill i str', lambda: filled(mu.zeros(2, dtype='i8'), 'x'))
show('fill no arg', lambda: mu.zeros(2).fill())

show('squeeze z', lambda: arr(z.squeeze()))
show('squeeze z axis 0', lambda: arr(z.squeeze(0)))
show('squeeze z axis -1', lambda: arr(z.squeeze(axis=-1)))
show('squeeze z axis (0, 2)', lambda: arr(z.squeeze((0, 2))))
show('squeeze z axis 1', lambda: z.squeeze(1))
show('squeeze z axis 3', lambda: z.squeeze(3))
show('squeeze z axis dup', lambda: z.squeeze((0, 0)))
show('squeeze z axis float', lambda: z.squeeze(0.5))
show('squeeze z axis None', lambda: arr(z.squeeze(None)))
show('squeeze a', lambda: a.squeeze() is a)
show('squeeze a axis ()', lambda: a.squeeze(()) is a)
show('squeeze 0d axis 0', lambda: arr(mu.array(3.0).squeeze(0)))
show('squeeze 0d axis 1', lambda: mu.array(3.0).squeeze(1))
show('squeeze base', lambda: z.squeeze().base is z)
show('squeeze flags', lambda: arr(mu.zeros((3, 1)).T.squeeze()))
show('squeeze strided', lambda: arr(mu.zeros((4, 1, 3))[::2, :, ::2].squeeze()))

show('swapaxes a', lambda: arr(a.swapaxes(0, 1)))
show('swapaxes a -1', lambda: arr(a.swapaxes(-1, 0)))
show('swapaxes 3d', lambda: arr(mu.zeros((2, 3, 4)).swapaxes(0, 2)))
show('swapaxes same', lambda: arr(a.swapaxes(1, 1)))
show('swapaxes bad', lambda: a.swapaxes(0, 2))
show('swapaxes bad1', lambda: a.swapaxes(-3, 0))
show('swapaxes one arg', lambda: a.swapaxes(0))
show('swapaxes base', lambda: a.swapaxes(0, 1).base is a)

show('__array__', lambda: a.__array__() is a)
show('__array__ dtype same', lambda: a.__array__(a.dtype) is a)
show('__array__ dtype i8', lambda: arr(a.__array__(i.dtype)))
show('__array__ copy True', lambda: (lambda r: (r is a, arr(r)))(a.__array__(copy=True)))
show('__array__ copy False', lambda: a.__array__(copy=False) is a)
show('__array__ copy False cast', lambda: a.__array__(i.dtype, copy=False))
show('__array__ copy None', lambda: a.__array__(copy=None) is a)
show('__array__ bad copy', lambda: a.__array__(copy='x'))

show('__copy__', lambda: (lambda r: (r is a, r.base is None, arr(r)))(a.__copy__()))
show('__copy__ t', lambda: arr(t.__copy__()))
show('__copy__ s', lambda: arr(s.__copy__()))
show('__copy__ arg', lambda: a.__copy__(1))
show('__deepcopy__', lambda: (lambda r: (r is a, r.base is None, arr(r)))(a.__deepcopy__({})))
show('__deepcopy__ t', lambda: arr(t.__deepcopy__(None)))
show('__deepcopy__ no arg', lambda: a.__deepcopy__())
import copy
show('copy.copy', lambda: arr(copy.copy(t)))
show('copy.deepcopy', lambda: arr(copy.deepcopy(i)))
