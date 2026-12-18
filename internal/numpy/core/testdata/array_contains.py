# The body of a test script: `mu` is numpy._core._multiarray_umath (see
# core_basic.py). `x in arr` (array_contains: (arr == x).any(), through
# PyArray_CheckAxis, PyArray_Ravel and logical_or.reduce).

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, '!', type(e).__name__)
    else:
        print(label, '=', r)

a = mu.array([[1.5, 2.0, 3.25], [4.0, 5.0, 6.0]])
i = mu.array([[1, 2], [3, 4]])
b = mu.array([True, False])

show('float in', lambda: 2.0 in a)
show('float not in', lambda: 7.0 in a)
show('int in float', lambda: 5 in a)
show('row in', lambda: [4.0, 5.0, 6.0] in a)
show('broadcast row in', lambda: [9.0, 9.0, 6.0] in a)
show('int in', lambda: 4 in i)
show('not in', lambda: 5 not in i)
show('bool in', lambda: False in b)
show('true in int', lambda: True in i)
show('transposed in', lambda: 3 in i.T)
show('strided in', lambda: 6.0 in a[:, ::2])
show('reversed in', lambda: 1.5 in a[::-1, ::-1])
show('0-d in', lambda: 3 in mu.array(3))
show('empty in', lambda: 1 in mu.array([]))
show('nan in', lambda: float('nan') in mu.array([float('nan')]))
show('bad shape', lambda: [1, 2, 3] in i)
show('ravel view unchanged', lambda: (3 in a[:, 1:], a.tolist()))
show('flexible', lambda: (mu.flexible.__module__, mu.flexible.__name__, [c.__name__ for c in mu.flexible.__mro__]))
