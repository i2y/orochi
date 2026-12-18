# The body of a test script: `mu` is numpy._core._multiarray_umath (see
# core_basic.py). ufunc.resolve_dtypes and ufunc._resolve_dtypes_and_context
# (py_resolve_dtypes_generic) for bool, int64 and float64. Dtypes are shown
# by .str, and the errors of numpy._core._exceptions by their type only, as
# the messages of the casting errors show dtype reprs, which need numpy's
# namespace.

def show(label, f):
    try:
        r = f()
    except Exception as e:
        if type(e).__module__ == 'numpy._core._exceptions':
            print(label, '!', type(e).__name__)
        else:
            print(label, '!', type(e).__name__, str(e))
    else:
        print(label, '=', r)

def strs(t):
    return tuple(d.str for d in t)

f8 = mu.array(1.5).dtype
i8 = mu.array(1).dtype
b1 = mu.array(True).dtype
dts = [('f8', f8), ('i8', i8), ('b1', b1), ('int', int), ('float', float)]

binary = ['add', 'subtract', 'multiply', 'divide', 'floor_divide', 'remainder', 'power',
          'maximum', 'fmin', 'less', 'equal', 'greater_equal', 'logical_and', 'logical_or',
          'left_shift']
unary = ['negative', 'absolute', 'sqrt', 'square', 'reciprocal', 'invert']
# Left out: the cases that resolve to the int8, float16 and object loops,
# which are not translated yet.
skip = {('floor_divide', 'b1', 'b1'), ('remainder', 'b1', 'b1'), ('power', 'b1', 'b1'),
        ('left_shift', 'b1', 'b1'), ('less', 'int', 'int'), ('equal', 'int', 'int'),
        ('greater_equal', 'int', 'int'), ('sqrt', 'b1'), ('square', 'b1'), ('reciprocal', 'b1')}
for name in binary:
    uf = getattr(mu, name)
    for xn, x in dts:
        for yn, y in dts:
            if (name, xn, yn) in skip:
                continue
            show('%s %s %s' % (name, xn, yn), lambda: strs(uf.resolve_dtypes((x, y, None))))
for name in unary:
    uf = getattr(mu, name)
    for xn, x in dts:
        if (name, xn) in skip:
            continue
        show('%s %s' % (name, xn), lambda: strs(uf.resolve_dtypes((x, None))))
show('divmod f8 i8', lambda: strs(mu.divmod.resolve_dtypes((f8, i8, None, None))))
show('divmod i8 i8 out', lambda: strs(mu.divmod.resolve_dtypes((i8, i8, i8, None))))

add = mu.add
show('out given', lambda: strs(add.resolve_dtypes((i8, i8, f8))))
show('out given b1', lambda: strs(add.resolve_dtypes((i8, i8, b1))))
show('out given b1 unsafe', lambda: strs(add.resolve_dtypes((i8, i8, b1), casting='unsafe')))
show('out f8 from f8', lambda: strs(add.resolve_dtypes((f8, f8, i8))))
show('out f8 from f8 unsafe', lambda: strs(add.resolve_dtypes((f8, f8, i8), casting='unsafe')))
for c in ['no', 'equiv', 'safe', 'same_kind', 'unsafe']:
    show('casting %s i8 f8' % c, lambda: strs(add.resolve_dtypes((i8, f8, None), casting=c)))
    show('casting %s b1 b1' % c, lambda: strs(add.resolve_dtypes((b1, b1, None), casting=c)))
    show('casting %s i8 i8 f8' % c, lambda: strs(add.resolve_dtypes((i8, i8, f8), casting=c)))
show('casting bad', lambda: add.resolve_dtypes((i8, i8, None), casting='nope'))
show('signature f8', lambda: strs(add.resolve_dtypes((i8, i8, None), signature=(f8, f8, None))))
show('signature str', lambda: strs(add.resolve_dtypes((i8, i8, None), signature='dd->d')))
show('signature ll', lambda: strs(add.resolve_dtypes((f8, f8, None), signature='ll->l')))
show('signature ll unsafe', lambda: strs(add.resolve_dtypes((f8, f8, None), signature='ll->l', casting='unsafe')))
show('signature out only', lambda: strs(add.resolve_dtypes((i8, i8, None), signature=(None, None, f8))))
show('signature tuple types', lambda: strs(add.resolve_dtypes((i8, b1, None), signature=(i8, i8, i8))))
show('signature bad', lambda: add.resolve_dtypes((i8, i8, None), signature=(f8,)))
show('signature bool', lambda: strs(add.resolve_dtypes((b1, b1, None), signature='??->?')))
show('signature less', lambda: strs(mu.less.resolve_dtypes((i8, f8, None), signature=(f8, f8, None))))

show('reduction add i8', lambda: strs(add.resolve_dtypes((None, i8, None), reduction=True)))
show('reduction add b1', lambda: strs(add.resolve_dtypes((None, b1, None), reduction=True)))
show('reduction add f8', lambda: strs(add.resolve_dtypes((None, f8, None), reduction=True)))
show('reduction add i8 f8', lambda: strs(add.resolve_dtypes((f8, i8, None), reduction=True)))
show('reduction add f8 i8', lambda: strs(add.resolve_dtypes((i8, f8, None), reduction=True)))
show('reduction add f8 i8 unsafe', lambda: strs(add.resolve_dtypes((i8, f8, None), reduction=True, casting='unsafe')))
show('reduction multiply b1', lambda: strs(mu.multiply.resolve_dtypes((None, b1, None), reduction=True)))
show('reduction logical_and i8', lambda: strs(mu.logical_and.resolve_dtypes((None, i8, None), reduction=True)))
show('reduction less', lambda: strs(mu.less.resolve_dtypes((None, i8, None), reduction=True)))
show('reduction maximum f8', lambda: strs(mu.maximum.resolve_dtypes((None, f8, None), reduction=True)))
show('reduction signature', lambda: strs(add.resolve_dtypes((None, i8, None), reduction=True, signature=(f8, None, None))))
show('reduction signature out', lambda: add.resolve_dtypes((None, i8, None), reduction=True, signature=(None, None, f8)))
show('reduction out given', lambda: add.resolve_dtypes((None, i8, i8), reduction=True))
show('reduction unary', lambda: mu.negative.resolve_dtypes((None, i8), reduction=True))
show('reduction divmod', lambda: mu.divmod.resolve_dtypes((None, i8, None, None), reduction=True))
show('reduction None second', lambda: add.resolve_dtypes((i8, None, None), reduction=True))
show('reduction False', lambda: add.resolve_dtypes((None, i8, None), reduction=False))
show('reduction 1', lambda: strs(add.resolve_dtypes((None, i8, None), reduction=1)))

show('None input', lambda: add.resolve_dtypes((None, i8, None)))
show('None second input', lambda: add.resolve_dtypes((i8, None, None)))
show('short tuple', lambda: add.resolve_dtypes((i8, i8)))
show('long tuple', lambda: add.resolve_dtypes((i8, i8, None, None)))
show('list', lambda: add.resolve_dtypes([i8, i8, None]))
show('str dtype', lambda: add.resolve_dtypes(('i8', i8, None)))
show('bool type', lambda: add.resolve_dtypes((bool, i8, None)))
show('int int', lambda: strs(add.resolve_dtypes((int, int, None))))
show('float int', lambda: strs(add.resolve_dtypes((float, int, None))))
show('no args', lambda: add.resolve_dtypes())
show('two args', lambda: add.resolve_dtypes((i8, i8, None), 1))
show('dtypes kw', lambda: add.resolve_dtypes(dtypes=(i8, i8, None)))
show('bad kw', lambda: add.resolve_dtypes((i8, i8, None), foo=1))
show('signature positional', lambda: add.resolve_dtypes((i8, i8, None), (f8, f8, None)))
show('logical_and f8 f8', lambda: strs(mu.logical_and.resolve_dtypes((f8, f8, None))))
show('invert f8', lambda: mu.invert.resolve_dtypes((f8, None)))
show('left_shift f8', lambda: mu.left_shift.resolve_dtypes((f8, i8, None)))
show('swapped', lambda: strs(add.resolve_dtypes((i8.newbyteorder(), i8, None))))

def ctx(*a, **k):
    r = add._resolve_dtypes_and_context(*a, **k)
    return (type(r).__name__, len(r), strs(r[0]), type(r[1]).__name__)
show('context', lambda: ctx((i8, f8, None)))
show('context reduction', lambda: ctx((None, i8, None), reduction=True))
show('context error', lambda: ctx((None, i8, None)))
show('context capsule name', lambda: 'numpy_1.24_ufunc_call_info' in repr(add._resolve_dtypes_and_context((i8, i8, None))[1]))
