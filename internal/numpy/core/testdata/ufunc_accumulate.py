# The body of a test script: `mu` is numpy._core._multiarray_umath (see
# core_basic.py and ufunc_basic.py). ufunc.accumulate, without and with the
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

f = mu.array([1.5, 2.25, -3.0, 4.0, 0.1, 0.2, 0.3])
i = mu.array([3, -1, 4, 1, -5, 9, 2, 6])
m = mu.array([[1., 2., 3., 4.], [5., 6., 7., 8.], [9., 10., 11., 12.]])
mi = mu.array([[1, 2, 3], [4, 5, 6]])
b = mu.array([True, False, True, True])

# One dimension: no outer iterator
show('add f', lambda: arr(mu.add.accumulate(f)))
show('multiply f', lambda: arr(mu.multiply.accumulate(f)))
show('subtract f', lambda: arr(mu.subtract.accumulate(f)))
show('true_divide f', lambda: arr(mu.true_divide.accumulate(f)))
show('add i', lambda: arr(mu.add.accumulate(i)))
show('multiply i', lambda: arr(mu.multiply.accumulate(i)))
show('subtract i', lambda: arr(mu.subtract.accumulate(i)))
show('logical_or b', lambda: arr(mu.logical_or.accumulate(b)))
show('logical_and b', lambda: arr(mu.logical_and.accumulate(b)))
show('add list', lambda: arr(mu.add.accumulate([1., 2., 3.])))
show('add strided', lambda: arr(mu.add.accumulate(f[::2])))
show('add reversed', lambda: arr(mu.add.accumulate(f[::-1])))
show('add one', lambda: arr(mu.add.accumulate(f[:1])))
show('add empty', lambda: arr(mu.add.accumulate(f[:0])))
show('add axis -1', lambda: arr(mu.add.accumulate(f, axis=-1)))
show('add positional axis', lambda: arr(mu.add.accumulate(f, 0)))

# Two dimensions: the outer iterator with the axis removed
show('add m', lambda: arr(mu.add.accumulate(m)))
show('add m axis 1', lambda: arr(mu.add.accumulate(m, axis=1)))
show('add m axis -1', lambda: arr(mu.add.accumulate(m, axis=-1)))
show('multiply m.T', lambda: arr(mu.multiply.accumulate(m.T)))
show('add m.T axis 1', lambda: arr(mu.add.accumulate(m.T, axis=1)))
show('add m reversed', lambda: arr(mu.add.accumulate(m[::-1, ::-1], axis=1)))
show('add m reversed axis 0', lambda: arr(mu.add.accumulate(m[::-1, ::2], axis=0)))
show('add mi', lambda: arr(mu.add.accumulate(mi)))
show('add mi axis 1', lambda: arr(mu.add.accumulate(mi, axis=1)))
show('add 3d', lambda: arr(mu.add.accumulate(mu.array([[[1, 2], [3, 4]], [[5, 6], [7, 8]]]), axis=1)))
show('add 3d axis 2', lambda: arr(mu.add.accumulate(mu.array([[[1, 2], [3, 4]], [[5, 6], [7, 8]]]), axis=2)))
show('add m empty rows', lambda: arr(mu.add.accumulate(m[:0])))
show('add m empty axis', lambda: arr(mu.add.accumulate(m[:, :0], axis=1)))

# out=
o = mu.array([0., 0., 0., 0., 0., 0., 0.])
show('out', lambda: (arr(mu.add.accumulate(f, out=o)), o.tolist()))
x = mu.array([1., 2., 3., 4.])
show('out=in', lambda: (arr(mu.add.accumulate(x, out=x)), x.tolist()))
y = mu.array([[1., 2.], [3., 4.], [5., 6.]])
show('out=in 2d', lambda: (arr(mu.add.accumulate(y, axis=0, out=y)), y.tolist()))
o2 = mu.array([[0., 0., 0., 0.], [0., 0., 0., 0.], [0., 0., 0., 0.]])
show('out 2d', lambda: (arr(mu.add.accumulate(m, axis=1, out=o2)), o2.tolist()))
show('out ...', lambda: arr(mu.add.accumulate(f, out=...)))
show('out wrong size', lambda: arr(mu.add.accumulate(f, out=mu.array([0., 0.]))))

# Floating-point errors
big = mu.array([1e308, 1e308, -1e308])
show('overflow', lambda: warned(lambda: mu.add.accumulate(big)))
show('overflow 2d', lambda: warned(lambda: mu.multiply.accumulate(mu.array([[1e200, 1e200], [1e200, 1e200]]), axis=1)))
def raising():
    tok = mu._extobj_contextvar.set(mu._make_extobj(over='raise'))
    try:
        mu.add.accumulate(big)
    finally:
        mu._extobj_contextvar.reset(tok)
show('overflow raise', raising)

# Errors
show('scalar', lambda: arr(mu.add.accumulate(mu.array(3.0))))
show('multiple axes', lambda: arr(mu.add.accumulate(m, axis=(0, 1))))
show('axis None', lambda: arr(mu.add.accumulate(m, axis=None)))
show('axis out of range', lambda: arr(mu.add.accumulate(f, axis=1)))
show('bad keyword', lambda: arr(mu.add.accumulate(f, keepdims=True)))
show('unary', lambda: mu.negative.accumulate(f))
show('equal', lambda: arr(mu.equal.accumulate(b)))
