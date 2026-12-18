# The body of a test script: `mu` is numpy._core._multiarray_umath (see
# core_basic.py and ufunc_basic.py). ufunc.outer.

import numpy
if not hasattr(numpy, 'matrix'):
    # orochi: the scripts run without the numpy package, whose
    # numpy.matrix ufunc.outer checks for; a stand-in class.
    class matrix:
        pass
    numpy.matrix = matrix

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, '!', type(e).__name__, str(e))
    else:
        print(label, '=', r)

def arr(r):
    if type(r).__name__ == 'ndarray':
        return (r.tolist(), r.dtype.str, r.shape)
    return (type(r).__name__, mu.array(r).tolist())

a = mu.array([1., 2., 3.])
b = mu.array([10., 20.])
i = mu.array([[1, 2], [3, 4]])

show('add outer', lambda: arr(mu.add.outer(a, b)))
show('multiply outer', lambda: arr(mu.multiply.outer(b, a)))
show('outer 2d', lambda: arr(mu.multiply.outer(i, mu.array([1, 10]))))
show('outer lists', lambda: arr(mu.subtract.outer([1, 2], [3., 4., 5.])))
show('outer scalar', lambda: arr(mu.add.outer(2.0, a)))
show('outer scalars', lambda: arr(mu.add.outer(2, 3)))
show('less outer', lambda: arr(mu.less.outer(a, a)))
show('outer out', lambda: arr(mu.add.outer(a, b, out=mu.array([[0.] * 2] * 3))))
show('outer dtype', lambda: arr(mu.add.outer(i[0], i[1], dtype=float)))
show('outer strided', lambda: arr(mu.add.outer(a[::2], a[::-1])))
show('outer one arg', lambda: mu.add.outer(a))
show('outer three args', lambda: mu.add.outer(a, a, a))
show('outer keyword args', lambda: mu.add.outer(a, b=a))
show('outer too many dims', lambda: mu.add.outer(mu.array([1.]).reshape((1,) * 40), mu.array([1.]).reshape((1,) * 30)))
m = numpy.matrix([[1.]]) if hasattr(numpy.matrix, 'A') else numpy.matrix()
show('outer matrix first', lambda: mu.add.outer(m, a))
show('outer matrix second', lambda: mu.add.outer(a, m))
show('unary outer', lambda: mu.negative.outer(a, a))
