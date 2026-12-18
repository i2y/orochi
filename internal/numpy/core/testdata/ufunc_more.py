# The body of a test script: `mu` is numpy._core._multiarray_umath (see
# core_basic.py and ufunc_basic.py). More inner loops of bool, int64 and
# float64: the unary loops, floor_divide, remainder, divmod, power, the
# minimum and maximum family and the bitwise ones, through the ufuncs and the
# ndarray operators, with the floating-point warnings they give.
import warnings

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, '!', type(e).__name__, str(e))
    else:
        print(label, '=', r)

def arr(r):
    if type(r) is tuple:
        return tuple(arr(x) for x in r)
    if type(r).__name__ == 'ndarray':
        return (r.tolist(), r.dtype.str, r.shape, r.strides)
    return (type(r).__name__, mu.array(r).tolist())

def warned(f):
    with warnings.catch_warnings(record=True) as w:
        warnings.simplefilter('always')
        r = f()
    return arr(r), [(x.category.__name__, str(x.message)) for x in w]

nan = float('nan')
inf = float('inf')
big = 2**63 - 1
small = -2**63
f = mu.array([0.5, -1.5, 2.25, -0.0, 0.0, 3.0, -7.5, 1e300])
fs = mu.array([nan, inf, -inf, 1.0, -2.0])
i = mu.array([1, -2, 3, -4, 0, 7, big, small])
d = mu.array([3, 3, -3, -3, 5, -1, 2, -1])
b = mu.array([True, False, True, False])
c = mu.array([True, True, False, False])
f2 = mu.array([[1.0, -2.0, 3.0], [-4.0, 5.0, nan]])
i2 = mu.array([[1, -2, 3], [-4, 5, 6]])
x = mu.array([0.25 * k - 30.0 for k in range(300)])
xi = mu.array([k - 150 for k in range(300)])

# Unary loops
for name in ['negative', 'positive', 'absolute', 'square', 'reciprocal', 'logical_not',
             'sign', 'conjugate']:
    show(name + ' f', lambda: warned(lambda: getattr(mu, name)(f)))
    show(name + ' fs', lambda: warned(lambda: getattr(mu, name)(fs)))
    # 1/0 of the int64 reciprocal is an infinity, which the CPU converts (see '[cpu]').
    show(('[cpu] ' if name == 'reciprocal' else '') + name + ' i', lambda: warned(lambda: getattr(mu, name)(i)))
    if name in ('negative', 'positive', 'absolute', 'logical_not'):
        # (the other loops of bool inputs are those of int8, not translated yet)
        show(name + ' b', lambda: warned(lambda: getattr(mu, name)(b)))
show('sqrt f', lambda: warned(lambda: mu.sqrt(f)))
show('sqrt fs', lambda: warned(lambda: mu.sqrt(fs)))
show('sqrt i', lambda: warned(lambda: mu.sqrt(mu.array([4, 9, 2]))))
show('invert i', lambda: warned(lambda: mu.invert(i)))
show('invert b', lambda: warned(lambda: mu.invert(b)))
show('invert f', lambda: warned(lambda: mu.invert(f)))
show('[cpu] reciprocal i0', lambda: warned(lambda: mu.reciprocal(mu.array([1, 2, -1, 0]))))
show('negative 2d', lambda: warned(lambda: mu.negative(f2)))
show('absolute strided', lambda: warned(lambda: mu.absolute(x[::7])))
show('square big', lambda: warned(lambda: mu.square(mu.array([1e200, 3.0]))))
show('negative out', lambda: (lambda o: (warned(lambda: mu.negative(f, out=o)), arr(o)))(mu.zeros(8)))
show('negative inplace', lambda: (lambda a: (mu.negative(a, out=a) is a, arr(a)))(mu.array([1.0, -2.0])))

# Binary loops
for name in ['floor_divide', 'remainder', 'fmod', 'divmod', 'power', 'maximum', 'minimum',
             'fmax', 'fmin', 'bitwise_and', 'bitwise_or', 'bitwise_xor', 'left_shift',
             'right_shift', 'logical_and', 'logical_or', 'logical_xor']:
    show(name + ' i d', lambda: warned(lambda: getattr(mu, name)(i, d)))
    show(name + ' f f', lambda: warned(lambda: getattr(mu, name)(f, mu.array([2.0, 0.5, -0.0, 3.0, -2.0, 0.0, inf, nan]))))
    show(name + ' fs fs', lambda: warned(lambda: getattr(mu, name)(fs, mu.array([2.0, 2.0, -inf, nan, 0.0]))))
    if name in ('maximum', 'minimum', 'fmax', 'fmin', 'bitwise_and', 'bitwise_or',
                'bitwise_xor', 'logical_and', 'logical_or', 'logical_xor'):
        show(name + ' b c', lambda: warned(lambda: getattr(mu, name)(b, c)))
    show(name + ' i2 3', lambda: warned(lambda: getattr(mu, name)(i2, 3)))
    # (a power with an inexact result is left out: npy_pow is Go's math.Pow)
    show(name + ' f2 -2.5', lambda: warned(lambda: getattr(mu, name)(f2, -2.0 if name == 'power' else -2.5)))

show('floor_divide i 0', lambda: warned(lambda: mu.floor_divide(i, 0)))
show('floor_divide min -1', lambda: warned(lambda: mu.floor_divide(mu.array([small, 5]), -1)))
show('remainder i 0', lambda: warned(lambda: mu.remainder(i, 0)))
show('remainder min -1', lambda: warned(lambda: mu.remainder(mu.array([small, 5]), -1)))
show('divmod i 0', lambda: warned(lambda: mu.divmod(i, 0)))
show('divmod min -1', lambda: warned(lambda: mu.divmod(mu.array([small, 5]), -1)))
show('floor_divide f 0', lambda: warned(lambda: mu.floor_divide(f, 0.0)))
show('remainder f 0', lambda: warned(lambda: mu.remainder(f, 0.0)))
show('divmod f 0', lambda: warned(lambda: mu.divmod(f, 0.0)))
show('divmod f inf', lambda: warned(lambda: mu.divmod(mu.array([1.0, -1.0, 0.0, -0.0]), inf)))
show('divmod f -inf', lambda: warned(lambda: mu.divmod(mu.array([1.0, -1.0, 0.0, -0.0]), -inf)))
show('divmod fs', lambda: warned(lambda: mu.divmod(fs, 3.0)))
show('divmod x', lambda: warned(lambda: mu.divmod(x, 1.75)))
show('floor_divide x', lambda: warned(lambda: mu.add.reduce(mu.floor_divide(x, -0.3))))
show('remainder x', lambda: warned(lambda: mu.add.reduce(mu.remainder(x, -0.3))))
show('divmod xi', lambda: warned(lambda: mu.add.reduce(mu.divmod(xi, 7)[1])))
show('divmod out', lambda: (lambda q, r: (warned(lambda: mu.divmod(i, d, out=(q, r))), arr(q), arr(r)))(mu.zeros(8, dtype='i8'), mu.zeros(8, dtype='i8')))

show('power i 3', lambda: warned(lambda: mu.power(i, 3)))
show('power i 0', lambda: warned(lambda: mu.power(i, 0)))
show('power i 1', lambda: warned(lambda: mu.power(i, 1)))
show('power i 2', lambda: warned(lambda: mu.power(i, 2)))
show('power i 63', lambda: warned(lambda: mu.power(mu.array([2, -2, 1, -1]), 63)))
show('power i -1', lambda: warned(lambda: mu.power(i, -1)))
show('power i arr neg', lambda: warned(lambda: mu.power(mu.array([2, 3]), mu.array([2, -1]))))
show('power i arr', lambda: warned(lambda: mu.power(mu.array([2, 3, -3, 5, 0]), mu.array([10, 3, 3, 0, 0]))))
for e in [2.0, -1.0, 0.0, 0.5, 1.0, 3.0, -2.0, 4.0]:
    show('power f %r' % e, lambda: warned(lambda: mu.power(mu.array([4.0, 0.25, 2.0, 0.0, -0.0, -4.0, inf, nan]), e)))
show('power f arr', lambda: warned(lambda: mu.power(mu.array([2.0, 2.0, 0.0, -1.0, 2.0, 1.0, 1.0]),
                                                 mu.array([10.0, -3.0, -1.0, 0.5, 1e308, nan, inf]))))
show('power underflow', lambda: warned(lambda: mu.power(mu.array([2.0, 1000.0]), mu.array([-1075.0, -1000.0]))))

show('maximum reduce f', lambda: warned(lambda: mu.maximum.reduce(f)))
show('maximum reduce fs', lambda: warned(lambda: mu.maximum.reduce(fs)))
show('minimum reduce fs', lambda: warned(lambda: mu.minimum.reduce(fs)))
show('fmax reduce fs', lambda: warned(lambda: mu.fmax.reduce(fs)))
show('fmin reduce fs', lambda: warned(lambda: mu.fmin.reduce(fs)))
show('maximum reduce i', lambda: warned(lambda: mu.maximum.reduce(i)))
show('minimum reduce i', lambda: warned(lambda: mu.minimum.reduce(i)))
show('maximum reduce b', lambda: warned(lambda: mu.maximum.reduce(b)))
show('minimum reduce b', lambda: warned(lambda: mu.minimum.reduce(b)))
show('maximum reduce x', lambda: warned(lambda: mu.maximum.reduce(x)))
show('minimum reduce axis', lambda: warned(lambda: mu.minimum.reduce(f2, axis=0)))
show('fmax reduce axis 1', lambda: warned(lambda: mu.fmax.reduce(f2, axis=1)))
show('maximum zeros', lambda: warned(lambda: mu.maximum(mu.array([0.0, -0.0]), mu.array([-0.0, 0.0]))))
show('fmin zeros', lambda: warned(lambda: mu.fmin(mu.array([0.0, -0.0]), mu.array([-0.0, 0.0]))))
show('bitwise_and reduce', lambda: warned(lambda: mu.bitwise_and.reduce(mu.array([7, 6, 14]))))
show('bitwise_or reduce', lambda: warned(lambda: mu.bitwise_or.reduce(mu.array([1, 2, 8]))))
show('bitwise_xor reduce', lambda: warned(lambda: mu.bitwise_xor.reduce(mu.array([1, 3, 8]))))
show('floor_divide reduce', lambda: warned(lambda: mu.floor_divide.reduce(mu.array([100, 3, -2]))))
show('left_shift counts', lambda: warned(lambda: mu.left_shift(mu.array([1, -1, 5, 3]), mu.array([63, 64, 70, -1]))))
show('right_shift counts', lambda: warned(lambda: mu.right_shift(mu.array([-8, 8, small, 3]), mu.array([1, 64, 70, -1]))))

# Operators
show('-f', lambda: warned(lambda: -f))
show('+f', lambda: warned(lambda: +f))
show('-i', lambda: warned(lambda: -i))
show('-b', lambda: warned(lambda: -b))
show('abs(i)', lambda: warned(lambda: abs(i)))
show('abs(f)', lambda: warned(lambda: abs(f)))
show('i // 2', lambda: warned(lambda: i // 2))
show('i // 0', lambda: warned(lambda: i // 0))
show('f // 0.5', lambda: warned(lambda: f // 0.5))
show('i % -3', lambda: warned(lambda: i % -3))
show('f % 1.25', lambda: warned(lambda: f % 1.25))
show('divmod(i, 2)', lambda: warned(lambda: divmod(i, 2)))
show('divmod(f, 0.0)', lambda: warned(lambda: divmod(f, 0.0)))
show('divmod(f, 2.5)', lambda: warned(lambda: divmod(f, 2.5)))
show('f ** 2', lambda: warned(lambda: f ** 2))
show('f ** -1', lambda: warned(lambda: f ** -1))
show('f ** 0.5', lambda: warned(lambda: f ** 0.5))
show('f ** 0', lambda: warned(lambda: f ** 0))
show('f ** 3', lambda: warned(lambda: f ** 3))
show('i ** 3', lambda: warned(lambda: i ** 3))
show('i ** 2', lambda: warned(lambda: i ** 2))
show('i ** -1', lambda: warned(lambda: i ** -1))
show('i ** 0.5', lambda: warned(lambda: mu.array([4, 9]) ** 0.5))
show('~i', lambda: warned(lambda: ~i))
show('~b', lambda: warned(lambda: ~b))
show('b & c', lambda: warned(lambda: b & c))
show('b | c', lambda: warned(lambda: b | c))
show('b ^ c', lambda: warned(lambda: b ^ c))
show('i & d', lambda: warned(lambda: i & d))
show('i | 8', lambda: warned(lambda: i | 8))
show('i ^ -1', lambda: warned(lambda: i ^ -1))
show('i << 70', lambda: warned(lambda: i << 70))
show('i << 3', lambda: warned(lambda: i << 3))
show('i >> 1', lambda: warned(lambda: i >> 1))
show('i >> 64', lambda: warned(lambda: i >> 64))
show('b << 1', lambda: warned(lambda: b << 1))
show('f & 1', lambda: warned(lambda: f & 1))

def inplace(a, op):
    r = op(a)
    return r is a, arr(a)
show('i //= 2', lambda: inplace(mu.array([7, -7]), lambda a: a.__ifloordiv__(2)))
show('i %= 3', lambda: inplace(mu.array([7, -7]), lambda a: a.__imod__(3)))
show('i **= 2', lambda: inplace(mu.array([7, -7]), lambda a: a.__ipow__(2)))
show('f **= 2', lambda: inplace(mu.array([1.5, -3.0]), lambda a: a.__ipow__(2)))
show('i <<= 2', lambda: inplace(mu.array([7, -7]), lambda a: a.__ilshift__(2)))
show('i &= 6', lambda: inplace(mu.array([7, -7]), lambda a: a.__iand__(6)))
show('b |= c', lambda: inplace(mu.array([True, False, False, False]), lambda a: a.__ior__(c)))
