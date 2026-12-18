# The body of a test script: `mu` is numpy._core._multiarray_umath (see
# core_basic.py). The flags object of flagsobject.c: ndarray.flags, its
# getters, mapping keys, repr, == and the errors of its setters that do not
# reach ndarray.setflags.
import warnings

def show(label, f):
    try:
        r = f()
    except Exception as e:
        print(label, '!', type(e).__name__, str(e))
    else:
        print(label, '=', r)

a = mu.array([[1., 2., 3.], [4., 5., 6.]])
attrs = ['contiguous', 'c_contiguous', 'f_contiguous', 'fortran', 'writebackifcopy',
         'owndata', 'aligned', 'writeable', '_writeable_no_warn', 'fnc', 'forc',
         'behaved', 'carray', 'farray', 'num']
keys = ['C', 'F', 'W', 'B', 'O', 'A', 'X', 'CA', 'FA', 'FNC', 'FORC', 'CARRAY',
        'FARRAY', 'FORTRAN', 'BEHAVED', 'OWNDATA', 'ALIGNED', 'WRITEABLE',
        'CONTIGUOUS', 'C_CONTIGUOUS', 'F_CONTIGUOUS', 'WRITEBACKIFCOPY']
arrays = [('a', a), ('t', a.T), ('s', a[:, ::2]), ('row', a[0]), ('col', a[:, 0]),
          ('z', mu.zeros((1, 3, 1))), ('e', mu.zeros((0, 2))), ('0d', mu.array(2.5)),
          ('i', mu.array([1, 2, 3])), ('b', mu.array([True, False])),
          ('ravel', a.ravel()), ('ravelF', a.ravel('F')), ('F', mu.empty_like(a, order='F')),
          ('sq', mu.zeros((1, 3)).squeeze()), ('sw', a.swapaxes(0, 1))]
for name, x in arrays:
    f = x.flags
    show('flags %s attrs' % name, lambda: [getattr(f, n) for n in attrs])
    show('flags %s keys' % name, lambda: [f[k] for k in keys])
    show('flags %s repr' % name, lambda: repr(f))
    show('flags %s str' % name, lambda: str(f) == repr(f))

f = a.flags
show('type name', lambda: type(f).__name__)
show('type module', lambda: type(f).__module__)
show('new each time', lambda: a.flags is a.flags)
show('eq same', lambda: a.flags == a.flags)
show('eq copy', lambda: a.flags == a.copy().flags)
show('eq view', lambda: a.flags == a[:].flags)
show('ne view', lambda: a.flags != a[:].flags)
show('eq T', lambda: a.flags == a.T.flags)
show('ne T', lambda: a.flags != a.T.flags)
show('eq other', lambda: a.flags == 1)
show('ne other', lambda: a.flags != 'x')
show('lt', lambda: a.flags < a.flags)
show('hash', lambda: hash(f))
show('bytes key', lambda: f[b'C'])
show('bytes key long', lambda: f[b'WRITEBACKIFCOPY'])
show('lower key', lambda: f['c'])
show('bad key', lambda: f['Q'])
show('long key', lambda: f['WRITEBACKIFCOPYXX'])
show('empty key', lambda: f[''])
show('int key', lambda: f[0])
show('non-ascii key', lambda: f['\xe9'])
show('_warn_on_write get', lambda: f._warn_on_write)
show('unknown attr', lambda: f.nothing)

def setattr_(o, n, v):
    setattr(o, n, v)
    return 'ok'

def setitem(o, k, v):
    o[k] = v
    return 'ok'

def delattr_(o, n):
    delattr(o, n)
    return 'ok'

def delitem(o, k):
    del o[k]
    return 'ok'

show('set contiguous', lambda: setattr_(f, 'contiguous', True))
show('set num', lambda: setattr_(f, 'num', 1))
show('del writeable', lambda: delattr_(f, 'writeable'))
show('del aligned', lambda: delattr_(f, 'aligned'))
show('del writebackifcopy', lambda: delattr_(f, 'writebackifcopy'))
show('del _warn_on_write', lambda: delattr_(f, '_warn_on_write'))
show('del item W', lambda: delitem(f, 'W'))
show('set item Q', lambda: setitem(f, 'Q', True))
show('set item C', lambda: setitem(f, 'C', True))
show('set item int', lambda: setitem(f, 0, True))
show('set item non-ascii', lambda: setitem(f, '\xe9', True))
show('clear _warn_on_write', lambda: setattr_(f, '_warn_on_write', False))

FlagsType = type(f)
show('flagsobj()', lambda: repr(FlagsType()))
show('flagsobj() num', lambda: FlagsType().num)
show('flagsobj(a)', lambda: FlagsType(a) == a.flags)
show('flagsobj(T)', lambda: FlagsType(a.T).num)
show('flagsobj(1)', lambda: FlagsType(1).num)
show('flagsobj(1, 2)', lambda: FlagsType(1, 2))
g = FlagsType()
show('scalar set writeable', lambda: setattr_(g, 'writeable', True))
show('scalar set aligned', lambda: setattr_(g, 'aligned', False))
show('scalar set writebackifcopy', lambda: setattr_(g, 'writebackifcopy', False))
show('scalar set item W', lambda: setitem(g, 'W', True))
show('scalar set item A', lambda: setitem(g, 'ALIGNED', True))
show('scalar set item X', lambda: setitem(g, b'X', True))

w = mu.zeros(3)
show('set _warn_on_write', lambda: setattr_(w.flags, '_warn_on_write', True))
show('warn repr', lambda: repr(w.flags))
show('warn num', lambda: w.flags.num == w.flags['C'] * 0 + w.flags.num)
show('warn view keeps', lambda: 'WARN_ON_WRITE' in repr(w[1:].flags))
for n in ['writeable', 'behaved', 'carray', '_writeable_no_warn', 'aligned']:
    def get(n=n):
        with warnings.catch_warnings(record=True) as ws:
            warnings.simplefilter('always')
            r = getattr(w.flags, n)
        return r, [(x.category.__name__, str(x.message)) for x in ws]
    show('warn get ' + n, get)
for k in ['W', 'B', 'CA', 'A']:
    def get(k=k):
        with warnings.catch_warnings(record=True) as ws:
            warnings.simplefilter('always')
            r = w.flags[k]
        return r, [(x.category.__name__, str(x.message)) for x in ws]
    show('warn key ' + k, get)
def warn_error():
    with warnings.catch_warnings():
        warnings.simplefilter('error')
        return w.flags.writeable
show('warn as error', warn_error)

# ndarray.setflags (array_setflags) and the flags setters that call it.
def state(x):
    fl = x.flags
    return (fl.writeable, fl.aligned, fl.writebackifcopy, fl.owndata, fl.num)

def setflags(x, *args, **kw):
    r = x.setflags(*args, **kw)
    return r, state(x)

def fresh():
    return mu.array([[1., 2., 3.], [4., 5., 6.]])

x = fresh()
show('setflags none', lambda: setflags(x))
show('setflags write False', lambda: setflags(x, False))
show('setflags write True', lambda: setflags(x, True))
show('setflags write=0', lambda: setflags(x, write=0))
show('setflags write=1', lambda: setflags(x, write=1))
show('setflags align False', lambda: setflags(x, None, False))
show('setflags align True', lambda: setflags(x, align=True))
show('setflags uic False', lambda: setflags(x, uic=False))
show('setflags uic True', lambda: setflags(x, uic=True))
show('setflags all', lambda: setflags(x, False, False, False))
show('setflags all back', lambda: setflags(x, True, True, False))
show('setflags too many', lambda: x.setflags(1, 2, 3, 4))
show('setflags bad kw', lambda: x.setflags(foo=1))

class Bad:
    def __bool__(self):
        raise ZeroDivisionError('bool')
show('setflags bad write', lambda: setflags(x, Bad()))
show('setflags bad align', lambda: setflags(x, None, Bad()))
show('setflags bad uic', lambda: setflags(x, None, None, Bad()))
show('after bad', lambda: state(x))

x = fresh()
v = x[:, 1:]
show('view readonly', lambda: setflags(v, False))
show('view writeable again', lambda: setflags(v, True))
x.setflags(write=False)
v = x[0]
show('view of readonly', lambda: state(v))
show('view of readonly set True', lambda: setflags(v, True))
show('view of readonly after', lambda: state(v))
show('base set True', lambda: setflags(x, True))
show('view of base now', lambda: setflags(v, True))
w = x[1]
show('view of view', lambda: setflags(w[1:], False))
y = fresh()
y.setflags(write=False)
vv = y[:]
vv2 = vv[1:]
show('chain readonly', lambda: setflags(vv2, True))

def assign(x):
    x[0] = 7.5
    return x.tolist()

x = fresh()
x.flags.writeable = False
show('attr writeable False', lambda: state(x))
show('assign readonly', lambda: assign(x))
show('fill readonly', lambda: x.fill(1))
show('copyto readonly', lambda: mu.copyto(x, 1.5))
show('ufunc out readonly', lambda: mu.add(x, 1, out=x))
x.flags.writeable = True
show('attr writeable True', lambda: (state(x), assign(x)))
x.flags['W'] = False
show('item W False', lambda: state(x))
x.flags['WRITEABLE'] = True
show('item WRITEABLE True', lambda: state(x))
x.flags.aligned = False
show('attr aligned False', lambda: state(x))
x.flags['A'] = True
show('item A True', lambda: state(x))
show('attr writebackifcopy True', lambda: setattr_(x.flags, 'writebackifcopy', True))
show('attr writebackifcopy False', lambda: (setattr_(x.flags, 'writebackifcopy', False), state(x)))
show('item X True', lambda: setitem(x.flags, 'X', True))
show('stale flags object', lambda: (lambda f: (x.setflags(write=False), f.writeable, x.flags.writeable))(x.flags))
x.setflags(write=True)

w = mu.zeros(3)
w.flags._warn_on_write = True
show('warn then setflags True', lambda: (setflags(w, True), 'WARN_ON_WRITE' in repr(w.flags)))
w.flags._warn_on_write = True
show('warn then setflags False', lambda: (setflags(w, False), 'WARN_ON_WRITE' in repr(w.flags)))
show('warn set on readonly', lambda: setattr_(w.flags, '_warn_on_write', True))
for name, x in [('i', mu.array([1, 2, 3])), ('b', mu.array([True, False])), ('0d', mu.array(1.5)),
                ('e', mu.zeros((0, 3))), ('T', fresh().T)]:
    show('setflags %s' % name, lambda: [setflags(x, False), setflags(x, True), setflags(x, None, False), setflags(x, None, True)])
