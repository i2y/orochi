# The body of a test script: `mu` is numpy._core._multiarray_umath (see
# core_basic.py). Scalars are shown through .item() and type names, as the
# repr of NumPy scalars is not translated yet.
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

def warned(f):
    with warnings.catch_warnings(record=True) as w:
        warnings.simplefilter('always')
        r = f()
    return arr(r), [(x.category.__name__, str(x.message)) for x in w]

a = mu.array([[1., 2., 3., 4.], [5., 6., 7., 8.], [9., 10., 11., 12.]])
b = mu.array([10., 20., 30., 40.])
c = mu.array([0.5, -1.5, 2.25, 1e300])
i = mu.array([1, 2, 3, -4])
j = mu.array([10, 20, 30, 40])
t = mu.array([True, False, True, False])
u = mu.array([True, True, False, False])
x = mu.array([0.1 * k for k in range(1000)])

# The ufunc objects
for name in ['add', 'subtract', 'multiply', 'divide', 'true_divide', 'equal', 'less',
             'greater', 'logical_and', 'logical_or', 'not_equal', 'less_equal', 'greater_equal']:
    show('ufunc ' + name, lambda: (repr(getattr(mu, name)), getattr(mu, name).__name__,
                                   getattr(mu, name).nin, getattr(mu, name).nout,
                                   getattr(mu, name).nargs, getattr(mu, name).ntypes,
                                   getattr(mu, name).identity, getattr(mu, name).signature,
                                   getattr(mu, name).types))
show('true_divide is divide', lambda: mu.true_divide is mu.divide)
show('type', lambda: (type(mu.add).__name__, type(mu.add).__module__, type(mu.add) is type(mu.less)))

# Same shapes
show('add 1-d', lambda: arr(mu.add(b, c)))
show('add 2-d', lambda: arr(mu.add(a, a)))
show('subtract', lambda: arr(mu.subtract(b, c)))
show('multiply', lambda: arr(mu.multiply(b, c)))
show('divide', lambda: arr(mu.divide(b, c)))
show('add int', lambda: arr(mu.add(i, j)))
show('subtract int', lambda: arr(mu.subtract(i, j)))
show('multiply int', lambda: arr(mu.multiply(i, j)))
show('x + x', lambda: arr(x + x)[0][995:])
show('operators', lambda: (arr(b + c), arr(b - c), arr(b * c), arr(b / c), arr(i + j), arr(i - j), arr(i * j)))

# Python scalars
show('multiply 2', lambda: arr(mu.multiply(a, 2)))
show('multiply 2.5', lambda: arr(mu.multiply(a, 2.5)))
show('a * 2', lambda: arr(a * 2))
show('2 * a', lambda: arr(2 * a))
show('a + 1.5', lambda: arr(a + 1.5))
show('1.5 - a', lambda: arr(1.5 - a))
show('a / 4', lambda: arr(a / 4))
show('i + 1', lambda: arr(i + 1))
show('i * -3', lambda: arr(i * -3))
show('add scalars', lambda: arr(mu.add(1.5, 2.25)))
show('add scalars int', lambda: arr(mu.add(1, 2)))
show('add 0-d', lambda: arr(mu.add(mu.array(1.5), mu.array(2.0))))

# Broadcasting (0-d and same-ndim ones that need no buffer)
show('add 0-d array', lambda: arr(a + mu.array(100.)))
show('column', lambda: arr(a[:, 1] + b[1:]))

# Views
show('slice views', lambda: arr(a[1:] + a[:-1]))
show('strided', lambda: arr(b[::2] + c[1::2]))
show('reversed', lambda: arr(b[::-1] * c))
show('transposed', lambda: arr(a.T + a.T))
show('x[1:] - x[:-1]', lambda: arr(x[1:] - x[:-1])[0][:5])

# Comparisons
show('less', lambda: arr(mu.less(b, c)))
show('less int', lambda: arr(mu.less(i, j)))
show('greater', lambda: arr(mu.greater(b, c)))
show('equal', lambda: arr(mu.equal(b, mu.array([10., 0., 30., 0.]))))
show('a < 5.0', lambda: arr(a < 5.0))
show('a > 5', lambda: arr(a > 5))
show('a == 6', lambda: arr(a == 6.0))
show('i != 2', lambda: arr(i != 2))
show('i <= 2', lambda: arr(i <= 2))
show('i >= 2', lambda: arr(i >= 2))
show('bool ops', lambda: (arr(mu.logical_and(t, u)), arr(mu.logical_or(t, u)), arr(t == u), arr(t < u)))
show('nan compare', lambda: arr(mu.array([float('nan'), 1.0]) < 2.0))

# Outputs
out = mu.empty((4,))
show('out', lambda: (arr(mu.add(b, c, out)), arr(out)))
out2 = mu.empty((4,))
show('out kw', lambda: (mu.add(b, c, out=out2) is out2, arr(out2)))
show('out tuple', lambda: (mu.add(b, c, out=(out2,)) is out2, arr(out2)))
show('in place', lambda: (mu.multiply(out2, 2., out2) is out2, arr(out2)))
bb = mu.array([1., 2., 3., 4.])
def inplace():
    global bb
    v = bb
    bb += 1.0
    bb *= 3
    bb -= c
    bb /= 2.0
    return v is bb, arr(bb)
show('augmented', inplace)

# Floating-point errors
show('divide by zero', lambda: warned(lambda: mu.divide(b, mu.array([0., 1., 0., 2.]))))
show('invalid', lambda: warned(lambda: mu.divide(mu.array([0., 1.]), mu.array([0., 1.]))))
show('overflow', lambda: warned(lambda: mu.multiply(c, c)))
show('errstate dict', lambda: sorted(mu._get_extobj_dict().items(), key=str))
def raising():
    tok = mu._extobj_contextvar.set(mu._make_extobj(divide='raise', invalid='ignore'))
    try:
        r1 = arr(mu.divide(mu.array([0., 1.]), mu.array([0., 1.])))
        r2 = sorted(mu._get_extobj_dict().items(), key=str)
        mu.divide(b, mu.array([0., 1., 0., 2.]))
    finally:
        mu._extobj_contextvar.reset(tok)
    return r1, r2
show('errstate raise', raising)

# Errors
show('too few', lambda: mu.add(b))
show('too many', lambda: mu.add(b, c, out, out))
show('bad kw', lambda: mu.add(b, c, bad=1))
show('bad out', lambda: mu.add(b, c, out=[1, 2, 3, 4]))
show('out twice', lambda: mu.add(b, c, out, out=out))
show('bad out shape', lambda: mu.add(b, c, out=mu.empty((3,))))
show('bad casting', lambda: mu.add(b, c, casting='nope'))
# orochi: the message of the casting error shows dtypes with numpy's
# Python repr, which needs numpy's namespace; only the type is shown.
def out_cast():
    try:
        mu.add(b, c, out=mu.empty((4,), dtype='i8'))
    except TypeError as e:
        return type(e).__name__, e.casting, e.from_.str, e.to.str
show('out cast', out_cast)
show('shape mismatch', lambda: b + mu.array([1., 2., 3.]))
