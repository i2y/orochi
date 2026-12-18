# The body of a test script: `mu` is numpy._core._multiarray_umath (see
# core_basic.py and ufunc_basic.py). __array_ufunc__ overrides
# (override.c) and ndarray.__array_ufunc__.

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, '!', type(e).__name__, str(e))
    else:
        print(label, '=', r)

def norm(v):
    if type(v).__name__ == 'ndarray':
        return ('ndarray', v.tolist())
    if type(v) is tuple:
        return tuple(norm(x) for x in v)
    if type(v) is dict:
        return {k: norm(v[k]) for k in sorted(v)}
    if isinstance(v, (A, B, C)):
        return type(v).__name__
    return v

class A:
    def __array_ufunc__(self, ufunc, method, *inputs, **kwargs):
        return ('A', ufunc.__name__, method, norm(inputs), norm(kwargs))

class B(A):
    def __array_ufunc__(self, ufunc, method, *inputs, **kwargs):
        return ('B', ufunc.__name__, method, norm(inputs), norm(kwargs))

class C:
    def __array_ufunc__(self, ufunc, method, *inputs, **kwargs):
        return NotImplemented

class Opt:
    __array_ufunc__ = None

class Defer:
    # Defers to the other operand's __array_ufunc__ by going to ndarray's.
    def __array_ufunc__(self, ufunc, method, *inputs, **kwargs):
        inputs = tuple(mu.array([1., 2.]) if isinstance(x, Defer) else x for x in inputs)
        return mu.ndarray.__array_ufunc__(None, ufunc, method, *inputs, **kwargs)

a = mu.array([1., 2.])
o = mu.array([0., 0.])

show('call', lambda: mu.add(A(), a))
show('call right', lambda: mu.add(a, A()))
show('kwargs', lambda: mu.add(a, A(), out=o, casting='unsafe', sig='dd->d'))
show('out positional', lambda: mu.add(a, a, o, A()) if False else mu.add(a, A(), o))
show('out override', lambda: mu.add(a, a, out=A()))
show('out tuple', lambda: mu.add(a, a, out=(A(),)))
show('where override', lambda: mu.add(a, a, out=o, where=A()))
show('subclass first', lambda: mu.add(A(), B()))
show('both', lambda: mu.multiply(B(), A()))
show('not implemented then A', lambda: mu.add(C(), A()))
show('reduce', lambda: mu.add.reduce(A()))
show('reduce positional', lambda: mu.add.reduce(A(), 0, None, None, False))
show('reduce initial', lambda: mu.add.reduce(A(), axis=None, initial=3.0, keepdims=True))
show('accumulate', lambda: mu.add.accumulate(A(), 0, float))
show('reduceat', lambda: mu.add.reduceat(A(), [0, 1], 0))
show('operator', lambda: a + A())
show('operator right', lambda: A() * a)
show('opt out', lambda: mu.add(a, Opt()))
show('opt out operator', lambda: a + Opt())
show('ndarray method', lambda: mu.ndarray.__array_ufunc__(a, mu.add, '__call__', a, a).tolist())
show('ndarray method reduce', lambda: mu.array(mu.ndarray.__array_ufunc__(a, mu.add, 'reduce', a, axis=0)).tolist())
show('ndarray method override', lambda: mu.ndarray.__array_ufunc__(a, mu.add, '__call__', a, A()))
show('ndarray method out override', lambda: mu.ndarray.__array_ufunc__(a, mu.add, '__call__', a, a, out=(A(),)))
show('ndarray method short', lambda: mu.ndarray.__array_ufunc__(a, mu.add))
show('defer', lambda: mu.add(Defer(), a).tolist())
show('is ndarray method', lambda: mu.ndarray.__array_ufunc__ is mu.ndarray.__dict__['__array_ufunc__'])
# orochi: when every __array_ufunc__ returns NotImplemented, the TypeError's
# message comes from numpy._core._internal, which needs the numpy package
# (absent in these scripts); it is not compared here.
