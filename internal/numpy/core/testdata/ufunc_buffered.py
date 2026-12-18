# The body of a test script: `mu` is numpy._core._multiarray_umath (see
# core_basic.py and ufunc_basic.py). The operations here go through the
# iterator's buffers: broadcasting, and reductions along axes.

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

a = mu.array([[1., 2., 3., 4.], [5., 6., 7., 8.], [9., 10., 11., 12.]])
b = mu.array([10., 20., 30., 40.])
col = mu.array([[100.], [200.], [300.]])
i = mu.array([[1, 2, 3], [4, 5, 6]])
j = mu.array([10, 20, 30])

# Broadcasting
show('a + b', lambda: arr(a + b))
show('b + a', lambda: arr(b + a))
show('a * col', lambda: arr(a * col))
show('col + b', lambda: arr(col + b))
show('mu.add(a, b)', lambda: arr(mu.add(a, b)))
show('a < b', lambda: arr(a < mu.array([2., 6., 11., 13.])))
show('i - j', lambda: arr(i - j))
show('i * j', lambda: arr(i * j))
show('a.T + col.T', lambda: arr(a.T + col.T))
show('a[:, ::2] + b[::2]', lambda: arr(a[:, ::2] + b[::2]))
show('a[::-1] - b', lambda: arr(a[::-1] - b))
show('out broadcast', lambda: (lambda o: (mu.add(a, b, out=o) is o, arr(o)))(mu.empty((3, 4))))
big = mu.array([[0.5 * (r * 1000 + c) for c in range(1000)] for r in range(20)])
row = mu.array([0.25 * c for c in range(1000)])
show('big + row', lambda: arr(mu.add.reduce(big + row, axis=None)))

# Reductions along axes (with the identity)
show('add axis 0', lambda: arr(mu.add.reduce(a, axis=0)))
show('add axis 1', lambda: arr(mu.add.reduce(a, axis=1)))
show('add axis 1 keepdims', lambda: arr(mu.add.reduce(a, axis=1, keepdims=True)))
show('add axes (0, 1)', lambda: arr(mu.add.reduce(a, axis=(0, 1))))
show('add axis ()', lambda: arr(mu.add.reduce(a, axis=())))
show('multiply axis 0', lambda: arr(mu.multiply.reduce(a, axis=0)))
show('add T axis 1', lambda: arr(mu.add.reduce(a.T, axis=1)))
show('add int axis 0', lambda: arr(mu.add.reduce(i, axis=0)))
show('add initial', lambda: arr(mu.add.reduce(a, axis=0, initial=1000.0)))
show('add out', lambda: (lambda o: (mu.add.reduce(a, axis=1, out=o) is o, arr(o)))(mu.empty((3,))))
show('add empty', lambda: arr(mu.add.reduce(mu.empty((0, 3)), axis=0)))
show('add empty all', lambda: arr(mu.add.reduce(mu.empty((0,)))))
show('big axis 0', lambda: arr(mu.add.reduce(big, axis=0))[0][::97])
show('big axis 1', lambda: arr(mu.add.reduce(big, axis=1)))

show('logical_and axis 0', lambda: arr(mu.logical_and.reduce(mu.array([[True, False], [True, True]]), axis=0)))
