# The body of a test script: `mu` is numpy._core._multiarray_umath (see
# core_basic.py and ufunc_basic.py). The where= argument of ufunc calls and
# of ufunc.reduce (masked strided loops).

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
        return (r.tolist(), r.dtype.str, r.shape)
    return (type(r).__name__, mu.array(r).tolist())

def warned(f):
    with warnings.catch_warnings(record=True) as w:
        warnings.simplefilter('always')
        r = f()
    return r, [(x.category.__name__, str(x.message)) for x in w]

a = mu.array([1., 2., 3., 4., 5., 6.])
b = mu.array([10., 20., 30., 40., 50., 60.])
m = mu.array([True, False, True, True, False, False])
i = mu.array([1, 2, 3, 4, 5, 6])

def into(f):
    o = mu.array([-1., -1., -1., -1., -1., -1.])
    r = f(o)
    return arr(r), o.tolist(), r is o

# Calls
show('add out where', lambda: into(lambda o: mu.add(a, b, out=o, where=m)))
show('multiply out where list', lambda: into(lambda o: mu.multiply(a, b, out=o, where=[True, True, False, False, True, False])))
show('where True', lambda: arr(mu.add(a, b, where=True)))
show('where all', lambda: into(lambda o: mu.add(a, b, out=o, where=mu.array([True] * 6))))
show('where none', lambda: into(lambda o: mu.add(a, b, out=o, where=mu.array([False] * 6))))
show('where False', lambda: into(lambda o: mu.add(a, b, out=o, where=False)))
show('where broadcast', lambda: arr(mu.add(mu.array([[1., 2., 3.], [4., 5., 6.]]), 1.0,
                                            out=mu.array([[0., 0., 0.], [0., 0., 0.]]),
                                            where=mu.array([True, False, True]))))
show('where strided', lambda: into(lambda o: mu.subtract(a, b, out=o, where=mu.array([True, False] * 6)[::2])))
show('where reversed', lambda: into(lambda o: mu.add(a, b, out=o, where=m[::-1])))
# orochi: a where= mask of int64 fails the safe cast to bool with a TypeError
# whose message holds dtype reprs, which need numpy's namespace (absent in
# these scripts), so it is not compared here.
show('less where', lambda: arr(mu.less(a, b, out=mu.array([False] * 6), where=m)))
show('int where', lambda: arr(mu.add(i, i, out=mu.array([0] * 6), where=m)))
show('where long', lambda: arr(mu.add.reduce(mu.add(mu.array([1.0] * 3000), 1.0,
                                             out=mu.array([0.0] * 3000),
                                             where=mu.array([True, False, False] * 1000)))))
show('divide warn where', lambda: warned(lambda: arr(mu.divide(a, mu.array([0., 1., 0., 1., 0., 1.]),
                                                               out=mu.array([0.] * 6), where=m))))
show('where bad shape', lambda: arr(mu.add(a, b, out=mu.array([0.] * 6), where=mu.array([True, False]))))

# Reductions
show('reduce where', lambda: arr(mu.add.reduce(a, where=m)))
show('reduce where none', lambda: arr(mu.add.reduce(a, where=False)))
show('multiply reduce where', lambda: arr(mu.multiply.reduce(a, where=m)))
show('reduce where 2d', lambda: arr(mu.add.reduce(mu.array([[1., 2., 3.], [4., 5., 6.]]), axis=0,
                                                  where=mu.array([[True, False, True], [False, False, True]]))))
show('reduce where axis 1', lambda: arr(mu.add.reduce(mu.array([[1., 2., 3.], [4., 5., 6.]]), axis=1,
                                                      where=mu.array([True, False, True]))))
show('reduce where initial', lambda: arr(mu.add.reduce(a, where=m, initial=100.0)))
show('int reduce where', lambda: arr(mu.add.reduce(i, where=m)))
show('reduce where no identity', lambda: arr(mu.maximum.reduce(a, where=m)))
show('logical_and reduce where', lambda: arr(mu.logical_and.reduce(mu.array([True, False, True]), where=mu.array([True, False, True]))))
