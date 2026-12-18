# The body of a test script: `mu` is numpy._core._multiarray_umath (see
# core_basic.py and ufunc_basic.py). The dtype= and signature= arguments of
# ufunc calls and dtype= of reductions.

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

f = mu.array([1.5, 2.5, -3.5])
i = mu.array([1, 2, 3])
b = mu.array([True, False, True])

show('dtype float', lambda: arr(mu.add(i, i, dtype=float)))
show('dtype str', lambda: arr(mu.add(i, i, dtype='f8')))
show('dtype dtype', lambda: arr(mu.multiply(b, b, dtype=mu.dtype('i8'))))
show('dtype None', lambda: arr(mu.add(i, i, dtype=None)))
show('dtype bool', lambda: arr(mu.add(b, b, dtype=bool)))
show('dtype int unsafe', lambda: arr(mu.add(f, f, dtype=int, casting='unsafe')))
def cast_error(f):
    # orochi: the message of a casting error shows dtype reprs, which need
    # numpy's namespace (absent in these scripts); show its fields instead.
    try:
        f()
    except Exception as e:
        return type(e).__name__, e.casting, e.from_.str, e.to.str
show('dtype int safe', lambda: cast_error(lambda: mu.add(f, f, dtype=int)))
show('signature tuple', lambda: arr(mu.add(i, i, signature=(float, float, None))))
show('signature tuple none', lambda: arr(mu.add(i, f, signature=(None, None, None))))
show('signature out only', lambda: arr(mu.add(i, i, signature=(None, None, float))))
show('signature str', lambda: arr(mu.add(i, i, signature='dd->d')))
show('signature str ll', lambda: arr(mu.multiply(b, b, signature='ll->l')))
show('signature bytes', lambda: arr(mu.add(i, i, signature=b'dd->d')))
show('signature less', lambda: arr(mu.less(i, f, signature='dd->?')))
show('signature wrong length', lambda: mu.add(i, i, signature=(float, float)))
show('signature single', lambda: mu.add(i, i, signature=(float,)))
show('signature single none', lambda: mu.add(i, i, signature=(None,)))
show('signature bad str', lambda: mu.add(i, i, signature='dd-d'))
show('signature one char', lambda: mu.add(i, i, signature='d'))
show('signature list', lambda: mu.add(i, i, signature=[float, float, float]))
show('sig and signature', lambda: mu.add(i, i, sig='dd->d', signature='dd->d'))
show('signature and dtype', lambda: mu.add(i, i, signature='dd->d', dtype=float))
show('sig', lambda: arr(mu.add(i, i, sig='dd->d')))
show('dtype bad', lambda: mu.add(i, i, dtype='>f8'))
show('dtype not a dtype', lambda: mu.add(i, i, dtype='blah'))

# Reductions
show('reduce dtype float', lambda: arr(mu.add.reduce(i, dtype=float)))
show('reduce dtype bool', lambda: arr(mu.logical_or.reduce(i, dtype=bool)))
show('reduce dtype int', lambda: arr(mu.add.reduce(b, dtype=int)))
show('accumulate dtype float', lambda: arr(mu.add.accumulate(i, dtype=float)))
show('reduceat dtype float', lambda: arr(mu.add.reduceat(i, [0, 2], dtype=float)))
