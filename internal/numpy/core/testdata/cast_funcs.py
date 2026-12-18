# The body of a test script: `mu` is numpy._core._multiarray_umath (see
# core_basic.py). Module functions can_cast and result_type for bool, int64
# and float64. Dtypes are shown by .str.

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, '!', type(e).__name__, str(e))
    else:
        print(label, '=', r)

def dstr(d):
    return d.str if hasattr(d, 'str') else (type(d).__name__, d)

a = mu.array([1.5, 2.5])
i = mu.array([1, 2, 3])
b = mu.array([True, False])
f8, i8, b1 = a.dtype, i.dtype, b.dtype
fs, is_, bs = a[0], i[0], b[0]
a0, i0, b0 = mu.array(1.5), mu.array(7), mu.array(True)
froms = [('f8', f8), ('i8', i8), ('b1', b1), ("'f8'", 'f8'), ("'i8'", 'i8'), ("'?'", '?'),
         ('float', float), ('int', int), ('bool', bool),
         ('a', a), ('i', i), ('b', b), ('a0', a0), ('i0', i0), ('b0', b0),
         ('fs', fs), ('is', is_), ('bs', bs)]
tos = [('f8', f8), ('i8', i8), ('b1', b1)]
castings = ['no', 'equiv', 'safe', 'same_kind', 'unsafe']

for fn, fv in froms:
    for tn, tv in tos:
        show('can_cast %s %s' % (fn, tn), lambda: mu.can_cast(fv, tv))
        show('can_cast %s %s all' % (fn, tn), lambda: [mu.can_cast(fv, tv, c) for c in castings])
show('can_cast kw', lambda: mu.can_cast(from_=i8, to=f8, casting='no'))
show('can_cast kw casting', lambda: mu.can_cast(i8, f8, casting='same_kind'))
show('can_cast to str', lambda: mu.can_cast(i8, 'f8'))
show('can_cast to type', lambda: mu.can_cast(f8, int))
show('can_cast to None', lambda: mu.can_cast(i8, None))
show('can_cast from None', lambda: mu.can_cast(None, i8))
show('can_cast python int', lambda: mu.can_cast(1, i8))
show('can_cast python float', lambda: mu.can_cast(1.5, f8))
show('can_cast python bool', lambda: mu.can_cast(True, b1))
show('can_cast bad casting', lambda: mu.can_cast(i8, f8, 'nope'))
show('can_cast casting int', lambda: mu.can_cast(i8, f8, 1))
show('can_cast bad to', lambda: mu.can_cast(i8, 'xyz'))
show('can_cast bad from', lambda: mu.can_cast('xyz', i8))
show('can_cast list', lambda: mu.can_cast([1, 2], i8))
show('can_cast one arg', lambda: mu.can_cast(i8))
show('can_cast no args', lambda: mu.can_cast())
show('can_cast too many', lambda: mu.can_cast(i8, f8, 'safe', 1))
show('can_cast bad kw', lambda: mu.can_cast(i8, f8, foo=1))
show('can_cast swapped', lambda: mu.can_cast(i8.newbyteorder(), i8, 'no'))
show('can_cast swapped equiv', lambda: mu.can_cast(i8.newbyteorder(), i8, 'equiv'))

rvals = [('f8', f8), ('i8', i8), ('b1', b1), ("'f8'", 'f8'), ("'i8'", 'i8'), ("'?'", '?'),
         ('float', float), ('int', int), ('bool', bool),
         ('a', a), ('i', i), ('b', b), ('a0', a0), ('i0', i0), ('b0', b0),
         ('fs', fs), ('is', is_), ('bs', bs), ('1', 1), ('1.5', 1.5), ('True', True),
         ('2**62', 2**62)]
for xn, xv in rvals:
    show('result_type %s' % xn, lambda: dstr(mu.result_type(xv)))
for xn, xv in rvals:
    for yn, yv in rvals:
        show('result_type %s %s' % (xn, yn), lambda: dstr(mu.result_type(xv, yv)))
show('result_type three', lambda: dstr(mu.result_type(b, 1, 1.5)))
show('result_type four', lambda: dstr(mu.result_type(b1, i, True, b0)))
show('result_type same obj', lambda: dstr(mu.result_type(i, i, i)))
show('result_type no args', lambda: mu.result_type())
show('result_type None', lambda: dstr(mu.result_type(None)))
show('result_type None i8', lambda: dstr(mu.result_type(None, i8)))
show('result_type bad', lambda: mu.result_type('xyz'))
show('result_type swapped', lambda: dstr(mu.result_type(i8.newbyteorder())))
show('result_type swapped pair', lambda: dstr(mu.result_type(i8.newbyteorder(), i8)))
