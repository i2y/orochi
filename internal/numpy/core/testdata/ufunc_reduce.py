# The body of a test script: `mu` is numpy._core._multiarray_umath (see
# core_basic.py and ufunc_basic.py).
import warnings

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
    return (type(r).__name__, mu.array(r).tolist())

# Pairwise summation: bit-exact sums of inexact values, at the sizes where
# the blocking of the pairwise sum changes (8, 128 and beyond).
def values(n, seed):
    v, out = seed, []
    for _ in range(n):
        v = (v * 1103515245 + 12345) % 2147483648
        out.append((v / 2147483648.0 - 0.5) * 10.0 ** ((v >> 8) % 7 - 3))
    return out

for n in [1, 2, 3, 7, 8, 9, 15, 16, 17, 127, 128, 129, 255, 256, 257, 1000, 1023, 1024, 1025, 4096, 100000]:
    x = mu.array(values(n, n))
    show('add.reduce %d' % n, lambda: arr(mu.add.reduce(x)))
    show('add.reduce strided %d' % n, lambda: arr(mu.add.reduce(x[::3])))
    show('add.reduce reversed %d' % n, lambda: arr(mu.add.reduce(x[::-1])))

x = mu.array([0.1 * k for k in range(1000)])
show('sum 0.1k', lambda: arr(mu.add.reduce(x)))
show('sum slice', lambda: arr(mu.add.reduce(x[1:])))
show('multiply.reduce', lambda: arr(mu.multiply.reduce(mu.array([1.5, 2.0, -3.0, 0.25]))))
show('subtract.reduce', lambda: arr(mu.subtract.reduce(mu.array([10.0, 1.0, 2.0, 3.0]))))
show('int add.reduce', lambda: arr(mu.add.reduce(mu.array([1, 2, 3, 4, 5]))))
show('int multiply.reduce', lambda: arr(mu.multiply.reduce(mu.array([1, 2, 3, 4, 5]))))
# orochi: bool add.reduce casts to int64 in the iterator (not translated yet).
show('logical_and.reduce', lambda: arr(mu.logical_and.reduce(mu.array([True, False, True]))))
show('logical_or.reduce', lambda: arr(mu.logical_or.reduce(mu.array([False, False, True]))))
show('single', lambda: arr(mu.subtract.reduce(mu.array([4.5]))))
show('2-d axis None', lambda: arr(mu.add.reduce(mu.array([[1., 2.], [3., 4.]]), axis=None)))
show('2-d int axis None', lambda: arr(mu.add.reduce(mu.array([[1, 2], [3, 4]]), axis=None)))
m = mu.array([[1., 2., 3.], [4., 5., 7.], [10., 20., 40.]])
show('subtract axis 0', lambda: arr(mu.subtract.reduce(m, axis=0)))
show('subtract axis 1', lambda: arr(mu.subtract.reduce(m, axis=1)))
show('subtract axis -1 keepdims', lambda: arr(mu.subtract.reduce(m, axis=-1, keepdims=True)))
show('subtract axis 0 keepdims', lambda: arr(mu.subtract.reduce(m, axis=0, keepdims=True)))
show('subtract T axis 0', lambda: arr(mu.subtract.reduce(m.T, axis=0)))
show('subtract out', lambda: (lambda o: (mu.subtract.reduce(m, axis=1, out=o) is o, arr(o)))(mu.empty((3,))))
show('subtract out wrong ndim', lambda: mu.subtract.reduce(m, axis=1, out=mu.empty((3, 1))))
show('subtract multi axes', lambda: mu.subtract.reduce(m, axis=(0, 1)))
show('0-d', lambda: arr(mu.add.reduce(mu.array(5.0))))
show('list', lambda: arr(mu.add.reduce([1.0, 2.0, 3.5])))
with warnings.catch_warnings(record=True) as w:
    warnings.simplefilter('always')
    r = arr(mu.add.reduce(mu.array([1e308, 1e308])))
    print('overflow warning =', r, [(x.category.__name__, str(x.message)) for x in w])

# Errors
show('no args', lambda: mu.add.reduce())
show('bad kw', lambda: mu.add.reduce(x, bad=1))
show('bad axis', lambda: mu.add.reduce(x, axis=1))
show('dup axis', lambda: mu.add.reduce(mu.array([[1., 2.]]), axis=(0, 0)))
show('too many', lambda: mu.add.reduce(x, 0, None, None, False, 0, True, 1))
show('by name and position', lambda: mu.add.reduce(x, 0, axis=0))
show('subtract empty', lambda: mu.subtract.reduce(mu.array([1.0])[:0]))
show('less.reduce', lambda: arr(mu.less.reduce(mu.array([1., 2.]))))
