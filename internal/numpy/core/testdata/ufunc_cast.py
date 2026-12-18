# The body of a test script: `mu` is numpy._core._multiarray_umath (see
# core_basic.py and ufunc_basic.py). The operations here cast between
# bool, int64 and float64: in the iterator's buffers, in the copies of
# operands, and in assignments. A casting error is shown by its type and
# attributes, as its str needs the repr of a dtype, which needs numpy's
# namespace.
import warnings

def show(label, f):
    try:
        r = f()
    except Exception as e:
        if hasattr(e, 'casting'):
            print(label, '!', type(e).__name__, e.casting, e.from_.str, e.to.str,
                  getattr(e, 'in_i', None), getattr(e, 'out_i', None))
        else:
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
    return r, [(x.category.__name__, str(x.message)) for x in w]

def into(o, f):
    r = f(o)
    return (r is o, arr(o))

nan = float('nan')
inf = float('inf')
bo = mu.array([True, False, True])
i = mu.array([1, 2, 3])
f = mu.array([0.5, 1.5, 2.5])
fi = mu.array([1.0, -2.0, 3.0])
i2 = mu.array([[1, 2, 3], [4, 5, 6]])
f2 = mu.array([[0.5, 1.5, 2.5], [3.5, 4.5, 5.5]])
bo2 = mu.array([[True, False], [True, True], [False, False]])
big_i = mu.array(list(range(10000)))
big_f = mu.array([0.25 * k for k in range(10000)])

# Reductions of bool to int64
show('add.reduce bool', lambda: arr(mu.add.reduce(bo)))
show('multiply.reduce bool', lambda: arr(mu.multiply.reduce(bo)))
show('multiply.reduce bool all', lambda: arr(mu.multiply.reduce(mu.array([True, True]))))
show('add.reduce bool axis 0', lambda: arr(mu.add.reduce(bo2, axis=0)))
show('add.reduce bool axis 1', lambda: arr(mu.add.reduce(bo2, axis=1)))
show('add.reduce bool dtype f8', lambda: arr(mu.add.reduce(bo, dtype='f8')))
show('add.reduce int dtype f8', lambda: arr(mu.add.reduce(i2, axis=1, dtype='f8')))
show('add.reduce big int f8', lambda: arr(mu.add.reduce(big_i, dtype='f8')))

# Mixed operands
show('i + 1.5', lambda: arr(i + 1.5))
show('1.5 + i', lambda: arr(1.5 + i))
show('i / 2', lambda: arr(i / 2))
show('i / i', lambda: arr(i / mu.array([2, 4, 8])))
show('f + i', lambda: arr(f + i))
show('i + f', lambda: arr(i + f))
show('f * bo', lambda: arr(f * bo))
show('i - bo', lambda: arr(i - bo))
show('bo + bo', lambda: arr(bo + bo))
show('f + 1', lambda: arr(f + 1))
show('f + True', lambda: arr(f + True))
show('i2 + f', lambda: arr(i2 + f))
show('f2 * i', lambda: arr(f2 * i))
show('i2.T + f2.T', lambda: arr(i2.T + f2.T))
show('i2[:, ::2] + f2[:, ::2]', lambda: arr(i2[:, ::2] + f2[:, ::2]))
show('big_i + big_f', lambda: arr(mu.add.reduce(big_i + big_f)))
show('big_i * 0.5', lambda: arr(mu.add.reduce(big_i * 0.5)))

# Comparisons and logic with casts
show('less i 2.5', lambda: arr(mu.less(i, 2.5)))
show('less f i', lambda: arr(mu.less(f, i)))
show('equal i f', lambda: arr(mu.equal(fi, mu.array([1, -2, 4]))))
show('greater_equal bo f', lambda: arr(mu.greater_equal(bo, f)))
show('logical_and i f', lambda: arr(mu.logical_and(mu.array([0, 1, 2]), mu.array([1.0, 0.0, nan]))))
show('logical_or i bo', lambda: arr(mu.logical_or(mu.array([0, 0, 2]), mu.array([True, False, False]))))

# Outputs of another dtype
show('out unsafe f8->i8', lambda: into(mu.zeros(3, dtype='i8'), lambda o: mu.add(f, f, out=o, casting='unsafe')))
show('out unsafe neg', lambda: into(mu.zeros(3, dtype='i8'), lambda o: mu.subtract(f * -1.0, f, out=o, casting='unsafe')))
show('out f8->?', lambda: into(mu.zeros(3, dtype='?'), lambda o: mu.subtract(f, 0.5, out=o, casting='unsafe')))
show('out i8->f8', lambda: into(mu.zeros(3), lambda o: mu.add(i, i, out=o)))
show('out ?->i8', lambda: into(mu.zeros(3, dtype='i8'), lambda o: mu.logical_and(bo, True, out=o, casting='unsafe')))
show('out same_kind error', lambda: mu.add(f, f, out=mu.zeros(3, dtype='i8')))
show('out same_kind i8->?', lambda: mu.add(i, i, out=mu.zeros(3, dtype='?')))
show('out casting no', lambda: mu.add(i, i, out=mu.zeros(3), casting='no'))
show('input casting no', lambda: mu.add(i, f, casting='no'))
show('input casting equiv', lambda: mu.add(i, f, casting='equiv'))
show('input casting safe', lambda: arr(mu.add(i, f, casting='safe')))
show('same_value ok', lambda: into(mu.zeros(3, dtype='i8'), lambda o: mu.add(fi, fi, out=o, casting='same_value')))
show('same_value fails', lambda: mu.add(f, f, out=mu.zeros(3, dtype='i8'), casting='same_value'))
show('out 2d broadcast', lambda: into(mu.zeros((2, 3), dtype='i8'), lambda o: mu.multiply(f2, 2.0, out=o, casting='unsafe')))
show('out transposed', lambda: into(mu.zeros((3, 2), dtype='i8').T, lambda o: mu.add(f2, i, out=o, casting='unsafe')))

# Floating-point errors of casts. C leaves the conversion of NaN, an infinity or an
# out-of-range float to an integer undefined, and NumPy gives what the CPU's conversion
# instruction gives: the cases marked [cpu] are compared on arm64 only (core_test.go).
show('[cpu] nan to int', lambda: warned(lambda: into(mu.zeros(3, dtype='i8'),
     lambda o: mu.add(mu.array([nan, 1.0, 2.0]), 0.0, out=o, casting='unsafe'))))
show('[cpu] inf to int', lambda: warned(lambda: into(mu.zeros(3, dtype='i8'),
     lambda o: mu.add(mu.array([inf, -inf, 2.0]), 0.0, out=o, casting='unsafe'))))
show('[cpu] big to int', lambda: warned(lambda: into(mu.zeros(2, dtype='i8'),
     lambda o: mu.multiply(mu.array([1e300, -1e300]), 1.0, out=o, casting='unsafe'))))
show('nan to bool', lambda: warned(lambda: into(mu.zeros(2, dtype='?'),
     lambda o: mu.add(mu.array([nan, 0.0]), 0.0, out=o, casting='unsafe'))))
show('int to float', lambda: warned(lambda: arr(mu.array([2**62 + 1, -(2**63)]) + 0.0)))

# Assignments that cast
def setitem(a, k, v):
    a[k] = v
    return arr(a)
show('setitem f8 <- i8', lambda: setitem(mu.zeros(3), slice(None), i))
show('setitem i8 <- f8', lambda: setitem(mu.zeros(3, dtype='i8'), slice(None), f))
show('setitem ? <- f8', lambda: setitem(mu.zeros(3, dtype='?'), slice(None), mu.array([0.0, -0.5, nan])))
show('setitem i8 <- f8 2d', lambda: setitem(mu.zeros((2, 3), dtype='i8'), slice(None), f2))
show('setitem f8 <- ? bcast', lambda: setitem(mu.zeros((2, 3)), slice(None), bo))
show('[cpu] setitem i8 <- nan', lambda: warned(lambda: setitem(mu.zeros(3, dtype='i8'), slice(None), mu.array([nan, 1.5, -2.5]))))

# Temporary copies of iterator operands
x = mu.array([1., 2., 3., 4.])
show('reduceat in place', lambda: (lambda r: (arr(r), arr(x)))(mu.add.reduceat(x, [0, 1, 2, 3], out=x)))
y = mu.array([1., 2., 3., 4.])
show('reduceat overlap', lambda: (lambda r: (arr(r), arr(y)))(mu.add.reduceat(y, [0, 2], out=y[1:3])))
show('accumulate out f8', lambda: into(mu.zeros(3), lambda o: mu.add.accumulate(i, out=o)))
show('accumulate out i8', lambda: warned(lambda: into(mu.zeros(3, dtype='i8'),
     lambda o: mu.add.accumulate(f, out=o))))
show('accumulate out i8 dtype f8', lambda: into(mu.zeros(3, dtype='i8'),
     lambda o: mu.add.accumulate(f, out=o, dtype='f8')))
show('accumulate dtype f8', lambda: arr(mu.add.accumulate(i, dtype='f8')))
show('reduceat out i8', lambda: into(mu.zeros(2, dtype='i8'),
     lambda o: mu.add.reduceat(f, [0, 2], out=o)))
show('reduce out i8', lambda: into(mu.zeros((), dtype='i8'),
     lambda o: mu.add.reduce(f, out=o)))
show('reduce out ? axis 0', lambda: into(mu.zeros(3, dtype='?'),
     lambda o: mu.add.reduce(f2, axis=0, out=o)))
