# The body of a test script: the script of the goal of the core's first step
# (`mu` is numpy._core._multiarray_umath, imported by the test's prelude).
#
# orochi: the goal's last line prints mu.array([True, False]).dtype, whose
# str() runs numpy._core._dtype.__str__ and needs numpy's Python layer
# (numpy.void, numpy.object_, numpy.bool, numpy.datetime64, ...), which these
# scripts run without; it prints the dtype's .str and .kind instead.
from numpy._core import _multiarray_umath as mu
a = mu.array([[1.5, 2.0, 3.25], [4.0, 5.0, 6.0]])
b = mu.array([10, 20, 30])                    # int64
c = a + b                                     # broadcasting, int64 -> float64
d = mu.multiply(a, 2)                         # Python int as a weak scalar (NEP 50)
e = a[:, 1:]                                  # a view: shape, strides, offset
f = mu.less(a, 3.0)                           # bool result
s = mu.add.reduce(a, axis=None)               # float64 pairwise summation, bit-exact
t = mu.add.reduce(b)                          # int64
print(c.tolist(), d.dtype.str, e.strides, f.tolist(), repr(float(s)), int(t))
bd = mu.array([True, False]).dtype
print((bd.str, bd.kind), a.shape, a.ndim, a.itemsize, a.nbytes, a.T.strides)
