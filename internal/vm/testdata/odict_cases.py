import collections, pickle, copy, sys, weakref
O = collections.OrderedDict
print(O, O.__module__, O.__mro__, type(O.__dict__['keys']).__name__)
od = O([('a', 1), ('b', 2)], c=3)
od['d'] = 4
print(od, list(od), list(od.keys()), list(od.values()), list(od.items()), len(od))
print(list(reversed(od)), list(reversed(od.keys())), list(reversed(od.values())), list(reversed(od.items())))
od.move_to_end('a'); print(list(od))
od.move_to_end('a', last=False); print(list(od))
print(od.popitem(), od.popitem(last=False), od)
print(od.pop('b'), od.pop('zz', 9), od.setdefault('x', 5), od.setdefault('c'), od)
del od['x']; print(od, 'x' in od, od.get('c'))
print(O.fromkeys('abc'), O.fromkeys('ab', value=0))
a = O(a=1, b=2); b = O(b=2, a=1); print(a == b, a == dict(b), dict(b) == a, a != b)
print(a | {'z': 1}, {'z': 1} | a)
a |= [('q', 1)]; print(a)
c = a.copy(); print(c, type(c), c == a)
print(pickle.loads(pickle.dumps(a)) == a, copy.deepcopy(a))
print(a.__reduce__()[0], a.__reduce__()[1:3])
it = iter(a); print(type(it).__name__, next(it), it.__reduce__())
class S(O):
    pass
s = S(a=1); s.attr = 5; print(s, s.__dict__, S.__dict__.get('__dict__'))
r = weakref.ref(a); print(r() is a)
x = O(); x['self'] = x; print(x)
try:
    for k in a: a['new'] = 1
except RuntimeError as e: print('RuntimeError', e)
try:
    for k in a: a.move_to_end(k)
except RuntimeError as e: print('RuntimeError', e)
try: O().popitem()
except KeyError as e: print('KeyError', e)
try: O(1, 2)
except TypeError as e: print('TypeError', e)
try: O().update(1, 2)
except TypeError as e: print('TypeError', e)
try: O().move_to_end('nope')
except KeyError as e: print('KeyError', e)
print(O.__basicsize__, O.__dictoffset__, O.__weakrefoffset__, type(iter(O())).__basicsize__)
print(sys.getsizeof(O()) - sys.getsizeof({}), O().__sizeof__(), O(a=1).__sizeof__())
print(O.setdefault.__text_signature__, O.pop.__doc__.splitlines()[0], O.keys.__doc__, O.__init__.__text_signature__)
d = O.fromkeys(range(100)); 
for i in range(0, 100, 3): del d[i]
d[1000] = 1; print(list(d)[:5], list(d)[-3:], len(d))
print(repr(O(a=O(b=1))))

# Subclasses: overridden __setitem__ and __getitem__ are used by update,
# setdefault, copy and the | operators.
class Logged(O):
    def __setitem__(self, k, v):
        print('set', k, v)
        super().__setitem__(k, v)
    def __getitem__(self, k):
        print('get', k)
        return super().__getitem__(k)
lg = Logged([('a', 1)])
lg.update({'b': 2}, c=3)
print(lg.setdefault('a', 0), lg.setdefault('z', 26))
print(lg.copy(), type(lg | {'q': 0}).__name__, Logged.fromkeys('xy'))
lg |= {'w': 1}
print(lg.pop('w'), lg.popitem(), lg)

# update() with every kind of argument and its errors
u = O()
class KeysOnly:
    def keys(self): return ['k1', 'k2']
    def __getitem__(self, k): return k.upper()
class ItemsOnly:
    def items(self): return [('i1', 1)]
u.update(KeysOnly()); u.update(ItemsOnly()); u.update([('p', 1), ['q', 2]]); u.update(x=1)
print(u)
for bad in ([1], [(1,)], [(1, 2, 3)], 5, [[]]):
    try:
        u.update(bad)
    except Exception as e:
        print(type(e).__name__, e)
try:
    u.update({}, {})
except TypeError as e:
    print('TypeError', e)

# mutation during iteration, through each kind of iterator
for maker in (iter, lambda d: iter(d.values()), lambda d: iter(d.items()), reversed):
    d = O.fromkeys('abc')
    it = maker(d)
    next(it)
    d['z'] = 1
    try:
        next(it)
    except RuntimeError as e:
        print('RuntimeError', e)
    try:
        next(it)
    except Exception as e:
        print(type(e).__name__, e)
    except StopIteration:
        print('stop')
d = O.fromkeys('abc'); it = iter(d); next(it); del d['b']; d['b'] = 1
try:
    print(list(it))
except RuntimeError as e:
    print('RuntimeError', e)
d = O.fromkeys('abc'); it = iter(d); next(it); d.move_to_end('a')
try:
    print(list(it))
except RuntimeError as e:
    print('RuntimeError', e)

# dict methods called directly bypass the linked list
d = O.fromkeys('ab')
dict.__setitem__(d, 'c', 3)
print(len(d), dict(d), list(d.keys()))
try:
    print(list(d))
except RuntimeError as e:
    print('RuntimeError', e)
d = O.fromkeys('abc')
dict.__delitem__(d, 'b')
print(len(d))
try:
    print(list(d))
except Exception as e:
    print(type(e).__name__, e)

# colliding hashes, deletions and many resizes keep the order
class H:
    def __init__(self, n, h): self.n, self.h = n, h
    def __hash__(self): return self.h
    def __eq__(self, o): return isinstance(o, H) and self.n == o.n
    def __repr__(self): return 'H%d' % self.n
hs = [H(i, i % 3) for i in range(12)]
d = O((h, i) for i, h in enumerate(hs))
for h in hs[1::2]:
    del d[h]
d[H(100, 1)] = 'x'
d.move_to_end(hs[0])
print(list(d), d[hs[2]], d.get(H(4, 1)))
big = O()
for i in range(2000):
    big[i] = i
    if i % 3 == 0:
        del big[i // 2]
print(len(big), list(big)[:8], list(big)[-4:], next(reversed(big)))

# equality is order-sensitive only between OrderedDicts
print(O(a=1, b=2) == O(b=2, a=1), O(a=1, b=2) == {'b': 2, 'a': 1}, O(a=1) != O(a=1))
class BadEq:
    def __hash__(self): return 1
    def __eq__(self, o): raise ValueError('boom')
try:
    print(O([(BadEq(), 1)]) == O([(BadEq(), 1)]))
except ValueError as e:
    print('ValueError', e)
print(O.__or__(O(), 1), O.__ror__(O(), 1))

# pickling: subclass state, partially consumed iterators, every protocol
class P(O):
    pass
p = P(a=1, b=2); p.extra = 'x'
for proto in range(pickle.HIGHEST_PROTOCOL + 1):
    q = pickle.loads(pickle.dumps(p, proto))
    print(proto, type(q).__name__, q, q.extra)
it = iter(O(a=1, b=2, c=3)); next(it)
print(it.__reduce__(), list(pickle.loads(pickle.dumps(it))))
it = iter(O(a=1).items()); print(it.__reduce__())
print(copy.copy(p), copy.copy(p).extra)

# views
v = O(a=1, b=2)
print(v.keys() & {'a'}, v.items() | {('c', 3)}, 'a' in v.keys(), ('a', 1) in v.items(), len(v.values()))
print(repr(v.keys()), repr(v.values()), repr(v.items()))
print(list(reversed(O().keys())), list(reversed(O())))
print(v.keys().mapping, type(v.keys()).__mro__)

# setdefault/pop keyword arguments and their errors
print(v.setdefault(key='n', default=7), v.pop(key='n'), v.pop('zz', default=None))
for call in (lambda: v.pop(), lambda: v.pop(1, 2, 3), lambda: v.setdefault(), lambda: v.move_to_end(),
             lambda: v.popitem(1, 2), lambda: v.popitem(last=[]) , lambda: O.fromkeys(),
             lambda: v.move_to_end('a', last=[]), lambda: v.pop('missing'), lambda: v.pop([])):
    try:
        print(call())
    except Exception as e:
        print(type(e).__name__, e)
print(v)

# gc referents: odict_traverse and odictiter_traverse
import gc
g = O(a=1, b=[2])
print(gc.get_referents(g))
g.x = 5
print(gc.get_referents(g))
gs = S(k='v'); gs.y = 1
print(gc.get_referents(gs))
print(gc.is_tracked(O()), gc.is_tracked(iter(g)))
print(gc.get_referents(iter(g)), gc.get_referents(g.keys()))
