# The body of a test script: `mu` is numpy._core._multiarray_umath (see
# core_basic.py and ufunc_basic.py). ufunc.reduceat, without and with the
# outer iterator.

import warnings

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, '!', type(e).__name__, str(e))
    else:
        print(label, '=', r)

def warned(f):
    with warnings.catch_warnings(record=True) as w:
        warnings.simplefilter('always')
        r = f()
    return arr(r), [(x.category.__name__, str(x.message)) for x in w]

def arr(r):
    if type(r).__name__ == 'ndarray':
        return (r.tolist(), r.dtype.str, r.shape, r.strides)
    return (type(r).__name__, mu.array(r).tolist())

f = mu.array([0.5, 1.25, 2.0, 3.0, 4.5, 5.0, 6.25, 7.0])
i = mu.array([0, 1, 2, 3, 4, 5, 6, 7])
m = mu.array([[1., 2., 3., 4.], [5., 6., 7., 8.], [9., 10., 11., 12.]])
mi = mu.array([[1, 2, 3, 4], [5, 6, 7, 8]])
b = mu.array([True, False, True, True, False])

# One dimension: no outer iterator
show('add f', lambda: arr(mu.add.reduceat(f, [0, 4, 1, 5])))
show('add f list', lambda: arr(mu.add.reduceat([1., 2., 3., 4.], [0, 2])))
show('add i', lambda: arr(mu.add.reduceat(i, [0, 4, 1, 5])))
show('multiply i', lambda: arr(mu.multiply.reduceat(i, [1, 3, 5])))
show('subtract f', lambda: arr(mu.subtract.reduceat(f, [0, 3, 3, 7])))
show('decreasing', lambda: arr(mu.add.reduceat(i, [5, 2, 6, 0])))
show('one index', lambda: arr(mu.add.reduceat(f, [2])))
show('index array', lambda: arr(mu.add.reduceat(f, mu.array([0, 2, 4]))))
show('strided', lambda: arr(mu.add.reduceat(f[::2], [0, 1, 3])))
show('reversed', lambda: arr(mu.add.reduceat(f[::-1], [0, 2])))
show('logical_or b', lambda: arr(mu.logical_or.reduceat(b, [0, 1, 4])))
show("no indices", lambda: arr(mu.add.reduceat(f, [])))

# Two dimensions: the outer iterator
show('add m axis 0', lambda: arr(mu.add.reduceat(m, [0, 2])))
show('add m axis 1', lambda: arr(mu.add.reduceat(m, [0, 3, 1], axis=1)))
show('add m.T', lambda: arr(mu.add.reduceat(m.T, [0, 1, 3])))
show('multiply mi axis 1', lambda: arr(mu.multiply.reduceat(mi, [0, 2], axis=1)))
show('add m reversed', lambda: arr(mu.add.reduceat(m[::-1, ::-1], [1, 0], axis=1)))
show('add m empty rows', lambda: arr(mu.add.reduceat(m[:0], [0, 1], axis=1)))

# out=
o = mu.array([0., 0., 0.])
show('out', lambda: (arr(mu.add.reduceat(f, [0, 3, 6], out=o)), o.tolist()))
# orochi: out=in (an overlap the iterator copies, NPY_ITER_COPY_IF_OVERLAP)
# waits for the iterator's temporary copies.
show('out ...', lambda: arr(mu.add.reduceat(f, [0, 3], out=...)))
show('out wrong size', lambda: arr(mu.add.reduceat(f, [0, 3], out=mu.array([0., 0., 0.]))))

# Floating-point errors
show('overflow', lambda: warned(lambda: mu.multiply.reduceat(mu.array([1e200, 1e200, 2.0]), [0, 2])))

# Errors
show('out of bounds', lambda: arr(mu.add.reduceat(f, [0, 8])))
show('negative', lambda: arr(mu.add.reduceat(f, [-1])))
show('2-d indices', lambda: arr(mu.add.reduceat(f, [[0, 1]])))
show('scalar', lambda: arr(mu.add.reduceat(mu.array(3.0), [0])))
show('multiple axes', lambda: arr(mu.add.reduceat(m, [0], axis=(0, 1))))
show('missing indices', lambda: arr(mu.add.reduceat(f)))
show('keyword indices', lambda: arr(mu.add.reduceat(f, indices=[0, 2])))
show('bad keyword', lambda: arr(mu.add.reduceat(f, [0], keepdims=True)))
