# The body of a test script: `mu` is numpy._core._multiarray_umath (see
# core_basic.py and ufunc_basic.py). __array_wrap__ of inputs and outputs
# (arraywrap.c).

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

class Wrapper:
    # Not an array: has __array__ and __array_wrap__.
    def __init__(self, a):
        self.a = a
    def __array__(self, dtype=None, copy=None):
        return self.a
    def __array_wrap__(self, arr, context=None, return_scalar=False):
        name = None if context is None else context[0].__name__
        n = None if context is None else len(context[1])
        i = None if context is None else context[2]
        return ('wrapped', arr.tolist(), name, n, i, return_scalar)

class OldWrapper(Wrapper):
    def __array_wrap__(self, arr):
        return ('old', arr.tolist())

class CtxWrapper(Wrapper):
    def __array_wrap__(self, arr, context):
        return ('ctx', arr.tolist(), context[2])

class Priority(Wrapper):
    __array_priority__ = 10.0
    def __array_wrap__(self, arr, context=None, return_scalar=False):
        return ('priority', arr.tolist())

class BadWrapper(Wrapper):
    def __array_wrap__(self, arr, context=None, return_scalar=False):
        raise ValueError('no')

a = mu.array([1., 2., 3.])
w = Wrapper(mu.array([10., 20., 30.]))
show('wrap add', lambda: mu.add(w, a))
show('wrap add right', lambda: mu.add(a, w))
show('wrap 0-d', lambda: mu.add(Wrapper(mu.array(2.0)), 1.0))
show('wrap less', lambda: mu.less(w, a))
show('wrap reduce', lambda: mu.add.reduce(w))
show('wrap accumulate', lambda: mu.add.accumulate(w))
show('old wrapper', lambda: warned(lambda: mu.add(OldWrapper(a), a)))
show('ctx wrapper', lambda: warned(lambda: mu.add(CtxWrapper(a), a)))
show('old wrapper reduce', lambda: warned(lambda: mu.add.reduce(OldWrapper(a))))
show('priority', lambda: mu.add(w, Priority(a)))
show('bad wrapper', lambda: mu.add(BadWrapper(a), a))
o = mu.array([0., 0., 0.])
show('out wins', lambda: (mu.add(w, a, out=o) is o, o.tolist()))
show('subok False', lambda: mu.add(w, a, subok=False).tolist())
