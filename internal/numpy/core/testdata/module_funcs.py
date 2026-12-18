# The body of a test script: `mu` is numpy._core._multiarray_umath (see
# core_basic.py). Module functions: asarray, asanyarray, ascontiguousarray,
# asfortranarray, empty_like, copyto and promote_types. Dtypes are shown by
# .str, as their repr needs numpy's namespace (so the casting errors, whose
# messages show dtype reprs, are left out).

import warnings

def warned(f):
    with warnings.catch_warnings(record=True) as w:
        warnings.simplefilter('always')
        r = f()
    return r, [(x.category.__name__, str(x.message)) for x in w]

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

a = mu.array([[1., 2., 3.], [4., 5., 6.]])
i = mu.array([1, 2, 3])
b = mu.array([True, False])
t = a.T
f8 = a.dtype
i8 = i.dtype
b1 = b.dtype

for fname in ['asarray', 'asanyarray', 'ascontiguousarray', 'asfortranarray']:
    fn = getattr(mu, fname)
    show(fname + ' a', lambda: (lambda r: (r is a, arr(r)))(fn(a)))
    show(fname + ' t', lambda: (lambda r: (r is t, arr(r)))(fn(t)))
    show(fname + ' list', lambda: arr(fn([[1, 2], [3, 4]])))
    show(fname + ' scalar', lambda: arr(fn(2.5)))
    show(fname + ' dtype', lambda: arr(fn([1, 2], dtype=f8)))
    show(fname + ' dtype str', lambda: arr(fn([1.5, 2], dtype='i8')))
    show(fname + ' dtype same', lambda: fn(a, dtype=f8) is a)
    show(fname + ' a[:, ::2]', lambda: arr(fn(a[:, ::2])))
    show(fname + ' like', lambda: arr(fn([1], like=None)))
    show(fname + ' no args', lambda: fn())
    show(fname + ' bad kw', lambda: fn([1], foo=1))
for fname in ['asarray', 'asanyarray']:
    fn = getattr(mu, fname)
    show(fname + ' order F', lambda: (lambda r: (r is a, arr(r)))(fn(a, order='F')))
    show(fname + ' order K', lambda: fn(t, order='K') is t)
    show(fname + ' copy True', lambda: (lambda r: (r is a, arr(r)))(fn(a, copy=True)))
    show(fname + ' copy False', lambda: fn(a, copy=False) is a)
    show(fname + ' copy False list', lambda: fn([1, 2], copy=False))
    show(fname + ' copy False cast', lambda: fn(a, dtype=i8, copy=False))
    show(fname + ' device cpu', lambda: fn(a, device='cpu') is a)
    show(fname + ' device bad', lambda: fn(a, device='gpu'))
    show(fname + ' positional order', lambda: arr(fn([[1, 2]], None, 'F')))

show('empty_like shape', lambda: (lambda r: (r.shape, r.strides, r.dtype.str))(mu.empty_like(a)))
show('empty_like t', lambda: (lambda r: (r.shape, r.strides))(mu.empty_like(t)))
show('empty_like t C', lambda: (lambda r: (r.shape, r.strides))(mu.empty_like(t, order='C')))
show('empty_like strided', lambda: (lambda r: (r.shape, r.strides))(mu.empty_like(a[:, ::2])))
show('empty_like permuted', lambda: (lambda r: (r.shape, r.strides))(mu.empty_like(mu.zeros((2, 3, 4)).transpose((1, 0, 2)))))
show('empty_like permuted reversed', lambda: (lambda r: (r.shape, r.strides))(mu.empty_like(mu.zeros((2, 3, 4))[::-1, :, ::2])))
show('empty_like permuted dtype', lambda: (lambda r: (r.shape, r.strides))(mu.empty_like(mu.zeros((2, 3, 4)).transpose((2, 0, 1)), dtype=b1)))
show('empty_like a F', lambda: (lambda r: (r.shape, r.strides))(mu.empty_like(a, order='F')))
show('empty_like dtype', lambda: (lambda r: (r.shape, r.dtype.str))(mu.empty_like(a, dtype=b1)))
show('empty_like dtype str', lambda: (lambda r: (r.shape, r.dtype.str))(mu.empty_like(i, 'f8')))
show('empty_like shape kw', lambda: (lambda r: (r.shape, r.strides, r.dtype.str))(mu.empty_like(a, shape=(4,))))
show('empty_like shape int', lambda: (lambda r: (r.shape, r.strides))(mu.empty_like(t, shape=5)))
show('empty_like shape None', lambda: (lambda r: r.shape)(mu.empty_like(a, shape=None)))
show('empty_like list', lambda: (lambda r: (r.shape, r.dtype.str))(mu.empty_like([[1, 2, 3]])))
show('empty_like scalar', lambda: (lambda r: (r.shape, r.dtype.str))(mu.empty_like(2.0)))
show('empty_like subok', lambda: (lambda r: r.shape)(mu.empty_like(a, subok=False)))
show('empty_like device', lambda: (lambda r: r.shape)(mu.empty_like(a, device='cpu')))
show('empty_like device bad', lambda: mu.empty_like(a, device=1))
show('empty_like no args', lambda: mu.empty_like())

def copied(dst, src, **kw):
    r = mu.copyto(dst, src, **kw)
    return r, arr(dst)
show('copyto same', lambda: copied(mu.zeros(3), mu.array([1., 2., 3.])))
show('copyto bcast', lambda: copied(mu.zeros((2, 3)), mu.array([1., 2., 3.])))
show('copyto scalar', lambda: copied(mu.zeros(3), 5))
show('copyto int scalar into int', lambda: copied(mu.zeros(3, dtype='i8'), 7))
show('copyto int into float', lambda: copied(mu.zeros(3), i))
show('copyto float into int unsafe', lambda: copied(mu.zeros(3, dtype='i8'), mu.array([1.5, 2.5, -3.5]), casting='unsafe'))
show('copyto into bool unsafe', lambda: copied(mu.zeros(3, dtype='?'), mu.array([0, 2, 0]), casting='unsafe'))
show('copyto casting no', lambda: copied(mu.zeros(3), mu.array([1., 2., 3.]), casting='no'))
show('copyto casting bad', lambda: copied(mu.zeros(3), i, casting='bad'))
show('copyto list', lambda: copied(mu.zeros(3), [1, 2, 3]))
show('copyto bad shape', lambda: copied(mu.zeros(3), mu.array([1., 2.])))
show('copyto not array', lambda: mu.copyto([1, 2], i))
show('copyto transposed', lambda: copied(mu.zeros((3, 2)), t))
show('copyto overlap', lambda: (lambda x: (mu.copyto(x[1:], x[:-1]), arr(x)))(mu.array([1., 2., 3., 4.])))
show('copyto where True', lambda: copied(mu.zeros(3), mu.array([1., 2., 3.]), where=True))
show('copyto where False', lambda: copied(mu.zeros(3), mu.array([1., 2., 3.]), where=False))
# [cpu]: the CPU converts NaN to an integer (see ufunc_cast.py).
show('[cpu] copyto nan into int', lambda: warned(lambda: copied(mu.zeros(2, dtype='i8'), float('nan'), casting='unsafe')))

for x, y in [(f8, i8), (i8, b1), (b1, b1), (i8, i8), ('f8', 'i8'), ('?', 'i8'), (float, int), (bool, int), (i8, None), (None, None)]:
    show('promote_types %r %r' % (getattr(x, 'str', x), getattr(y, 'str', y)), lambda: mu.promote_types(x, y).str)
show('promote_types one arg', lambda: mu.promote_types(f8))
show('promote_types bad', lambda: mu.promote_types(f8, 'xyz'))
