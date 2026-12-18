# The body of a test script: `mu` is numpy._core._multiarray_umath (see
# core_basic.py). ndarray subclasses written in Python: the calls of their
# __array_finalize__ (PyArray_NewFromDescr_int), ndarray.__array_finalize__,
# ndarray.__array_wrap__ and view(type=...).

calls = []

class S(mu.ndarray):
    def __array_finalize__(self, obj):
        calls.append((type(self).__name__, type(obj).__name__,
                      self.shape, obj.shape if obj is not None else None))

class T(S):
    pass

class N(mu.ndarray):
    __array_finalize__ = None

class P(mu.ndarray):
    pass

class R(mu.ndarray):
    def __array_finalize__(self, obj):
        raise KeyError('from finalize')

class B(mu.ndarray):
    def __array_finalize__(self, obj):
        calls.append(('B', self.base is obj, self.flags.owndata))

a = mu.array([[1., 2., 3.], [4., 5., 6.]])
i = mu.array([1, 2, 3])
b = mu.array([True, False, True])

def t(label, g):
    del calls[:]
    try:
        r = g()
    except Exception as e:
        print(label, '!', type(e).__name__, str(e), calls)
    else:
        if type(r).__name__ in ('S', 'T', 'N', 'P', 'R', 'B', 'ndarray'):
            print(label, '=', type(r).__name__, r.tolist(), r.dtype.str, r.shape, calls)
        elif hasattr(r, 'dtype'):
            v = {'f': float, 'i': int, 'b': bool}[r.dtype.kind](r)
            print(label, '=', type(r).__name__, v, r.dtype.str, calls)
        else:
            print(label, '=', type(r).__name__, r, calls)

s = a.view(S)
si = i.view(S)
sb = b.view(S)
tt = a.view(T)
t('view S', lambda: a.view(S))
t('view type=S', lambda: a.view(type=S))
t('view S i', lambda: i.view(S))
t('view S b', lambda: b.view(S))
t('view T', lambda: a.view(T))
t('view twice', lambda: a.view(S, S))
t('view dtype and type', lambda: a.view(S, type=S))
t('view bad type', lambda: a.view(type=int))
t('view ndarray', lambda: s.view(mu.ndarray))
t('view self', lambda: s.view())
t('view T of S', lambda: s.view(T))
t('slice', lambda: s[0])
t('slice2', lambda: s[:, ::2])
t('slice i', lambda: si[1:])
t('slice b', lambda: sb[::2])
t('index scalar', lambda: s[0, 1])
t('index 0d', lambda: s[0, 1, ...])
t('newaxis', lambda: s[None])
t('T attr', lambda: s.T)
t('transpose', lambda: s.transpose())
t('reshape', lambda: s.reshape(3, 2))
t('reshape -1', lambda: s.reshape(-1))
t('reshape T copy', lambda: s.T.reshape(6))
t('ravel', lambda: s.ravel())
t('ravel F', lambda: s.ravel('F'))
t('flatten', lambda: s.flatten())
t('copy', lambda: s.copy())
t('__copy__', lambda: s.__copy__())
t('squeeze', lambda: s[None].squeeze())
t('swapaxes', lambda: s.swapaxes(0, 1))
t('add', lambda: mu.add(s, 1))
t('add i', lambda: mu.add(si, si))
t('add mixed', lambda: mu.add(a, s))
t('add T S', lambda: mu.add(s, tt))
t('neg', lambda: -s)
t('operator add', lambda: s + 1.5)
t('multiply b', lambda: mu.multiply(sb, sb))
t('add out', lambda: mu.add(s, 1, out=mu.empty((2, 3))))
t('reduce', lambda: mu.add.reduce(s, axis=0))
t('reduce all', lambda: mu.add.reduce(s, axis=None))
t('add subok False', lambda: mu.add(s, 1, subok=False))
t('asarray', lambda: mu.asarray(s))
t('asanyarray', lambda: mu.asanyarray(s))
t('ascontiguousarray', lambda: mu.ascontiguousarray(s))
t('empty_like', lambda: (lambda r: (type(r).__name__, r.shape))(mu.empty_like(s)))
t('empty_like subok False', lambda: (lambda r: (type(r).__name__, r.shape))(mu.empty_like(s, subok=False)))
t('empty_like F', lambda: (lambda r: (type(r).__name__, r.strides))(mu.empty_like(s.T)))
t('array_finalize direct', lambda: a.__array_finalize__(None))
t('array_finalize direct obj', lambda: a.__array_finalize__(a))
t('array_finalize no arg', lambda: a.__array_finalize__())
t('array_finalize is method', lambda: mu.ndarray.__array_finalize__ is P.__array_finalize__)
t('array_wrap', lambda: s.__array_wrap__(a))
t('array_wrap same', lambda: s.__array_wrap__(s) is s)
t('array_wrap ndarray', lambda: a.__array_wrap__(s))
t('array_wrap 0d scalar', lambda: a.__array_wrap__(mu.array(2.5), None, True))
t('array_wrap 0d', lambda: a.__array_wrap__(mu.array(2.5), None, False))
t('array_wrap 0d S', lambda: s.__array_wrap__(mu.array(2.5), None, True))
t('array_wrap not array', lambda: a.__array_wrap__(1))
t('array_wrap no arg', lambda: a.__array_wrap__())
t('N', lambda: a.view(N))
t('P', lambda: a.view(P)[0])
t('R', lambda: a.view(R))
t('B', lambda: a.view(B))
t('B slice', lambda: a.view(B)[1:])
t('flags of S', lambda: (s.flags.owndata, s.flags.writeable, s.base is a))
t('ufunc reduce out S', lambda: mu.add(a, a, out=a.copy().view(S)))
