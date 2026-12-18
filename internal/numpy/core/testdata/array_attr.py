# The body of a test script: `mu` is numpy._core._multiarray_umath (see
# core_basic.py and ufunc_basic.py). Objects with __array__
# (PyArray_FromArrayAttr_int).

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
    return r, [(x.category.__name__, str(x.message)) for x in w]

def arr(r):
    return (r.tolist(), r.dtype.str, r.shape)

calls = []

class Full:
    def __init__(self, a):
        self.a = a
    def __array__(self, dtype=None, copy=None):
        calls.append((None if dtype is None else dtype.str, copy))
        return self.a

class NoCopy:
    def __init__(self, a):
        self.a = a
    def __array__(self, dtype=None):
        calls.append(('nocopy', None if dtype is None else dtype.str))
        return self.a

class NotArray:
    def __array__(self, dtype=None, copy=None):
        return [1, 2]

class Raises:
    def __array__(self, dtype=None, copy=None):
        raise RuntimeError('boom')

base = mu.array([1., 2., 3.])

def run(f):
    calls.clear()
    r = f()
    return r, list(calls)

show('array', lambda: run(lambda: arr(mu.array(Full(base)))))
show('array copy False', lambda: run(lambda: arr(mu.array(Full(base), copy=False))))
show('array copy None', lambda: run(lambda: arr(mu.array(Full(base), copy=None))))
show('array dtype', lambda: run(lambda: arr(mu.array(Full(base), dtype='f8'))))
show('array copy True is', lambda: run(lambda: mu.array(Full(base)) is base))
show('in a list', lambda: run(lambda: arr(mu.array([Full(base), Full(base)]))))
show('no copy kw', lambda: warned(lambda: run(lambda: arr(mu.array(NoCopy(base))))))
show('no copy kw copy False', lambda: warned(lambda: run(lambda: arr(mu.array(NoCopy(base), copy=False)))))
show('no copy kw copy None', lambda: run(lambda: arr(mu.array(NoCopy(base), copy=None))))
show('not an array', lambda: mu.array(NotArray()))
show('raises', lambda: mu.array(Raises()))
show('ufunc', lambda: run(lambda: arr(mu.add(Full(base), 1.0))))
# orochi: mu.array(Full), the class itself, gives an object array, which
# is not translated yet.
