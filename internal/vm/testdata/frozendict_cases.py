# The frozendict cases of CPython 3.15.3's Lib/test/test_dict.py (the
# FrozenDictTests class and FrozenDictMappingTests of mapping_tests.py),
# as a plain script without unittest and test.support: every check prints
# its outcome, and a differential test compares the output of the two
# interpreters.

def check(label, fn):
    try:
        print(label, repr(fn()))
    except Exception as e:
        print(label, type(e).__name__ + ":", e)

class FrozenDict(frozendict):
    pass

class FrozenDictSlots(frozendict):
    __slots__ = ('slot_attr',)

# --- test_constructor ---
d = frozendict(a=1, b=2, c=3)
d.__init__(x=1)
print("init-no-effect", d == frozendict(a=1, b=2, c=3))
check("dict-init-on-frozen", lambda: dict.__init__(d, x=1))
d2 = frozendict(d)
print("identity", d2 is d)
d2 = FrozenDict(d)
print("subclass-copy", d2 is not d, d2 == d, type(d2).__name__)

# --- test_copy ---
d = frozendict(x=1, y=2)
print("copy-exact", d.copy() is d)
d = FrozenDict(x=1, y=2)
d2 = d.copy()
print("copy-subclass", d2 is not d, d2 == frozendict(x=1, y=2), type(d2) is frozendict)

# --- test_merge ---
print("merge1", frozendict(x=1) | frozendict(y=2) == frozendict({'x': 1, 'y': 2}))
print("merge2", frozendict(x=1) | dict(y=2) == frozendict({'x': 1, 'y': 2}))
print("merge3", frozendict(x=1, y=2) | frozendict(y=5) == frozendict({'x': 1, 'y': 5}))
print("merge4", type(FrozenDict(x=1, y=2) | FrozenDict(y=5)).__name__,
      FrozenDict(x=1, y=2) | FrozenDict(y=5) == frozendict({'x': 1, 'y': 5}))
fd = frozendict(x=1, y=2)
print("merge-identity", (fd | frozendict()) is fd, (fd | {}) is fd, (frozendict() | fd) is fd)
fd = FrozenDict(x=1, y=2)
print("merge-subclass", fd | frozendict() == fd, fd | {} == fd, frozendict() | fd == fd)
a = frozendict({"a": 1})
b = frozendict({"b": 2})
print("merge-hash", hash(a | b) == hash(frozendict({"a": 1, "b": 2})))

# --- test_update ---
d = frozendict(x=1)
copy = d
d |= frozendict(y=2)
print("ior", copy is not d, d == frozendict({'x': 1, 'y': 2}), copy == frozendict({'x': 1}))

# --- test_items_xor ---
res = frozendict(a=1, b=2).items() ^ frozendict(b=2, c=3).items()
print("items-xor", res == {('a', 1), ('c', 3)})

# --- test_repr ---
print("repr-empty", repr(frozendict()))
print("repr", repr(frozendict(x=1, y=2)))
print("repr-subclass", repr(FrozenDict(x=1, y=2)))

# --- test_hash ---
print("hash-order", hash(frozendict(x=1, y=2)) == hash(frozendict(y=2, x=1)))
cases = [
    frozendict(a=False, b=True, c=True),
    frozendict(a=True, b=False, c=True),
    frozendict(a=True, b=True, c=False),
    frozendict({False: "a", "b": True, "c": True}),
    frozendict({"a": "b", False: True, True: "c"}),
]
hashes = {hash(fd) for fd in cases}
print("hash-pairs", len(hashes) == len(cases), len(hashes))
fd = frozendict(x=[1], y=[2])
check("hash-unhashable", lambda: hash(fd))

# --- test_hash_deeply_nested, shallow enough for both implementations ---
fd = frozendict({0: 0})
for _ in range(2000):
    fd = frozendict({0: fd})
check("hash-nested", lambda: isinstance(hash(fd), int))

# deep enough that both raise RecursionError; the message beyond the type
# depends on the machine stack, so only its end is compared
fd = frozendict({0: 0})
for _ in range(500000):
    fd = frozendict({0: fd})
try:
    hash(fd)
    print("hash-deep no-error")
except RecursionError as e:
    print("hash-deep RecursionError", str(e).endswith("while hashing a frozendict"))
except Exception as e:
    print("hash-deep", type(e).__name__)

# --- test_hash_cpython: hash(frozendict) is hash(frozenset(fd.items())) ---
for fd in (
    frozendict(),
    frozendict(x=1, y=2),
    frozendict(y=2, x=1),
    frozendict(a=False, b=True, c=True),
    frozendict.fromkeys('abc'),
):
    print("hash-invariant", hash(fd) == hash(frozenset(fd.items())))

# --- test_fromkeys ---
print("fromkeys", frozendict.fromkeys('abc') == frozendict(a=None, b=None, c=None))
created = frozendict(x=1)
class FrozenDictSubclass(frozendict):
    def __new__(cls, *args, **kwargs):
        if args or kwargs:
            return super().__new__(cls, *args, **kwargs)
        else:
            return created

fd = FrozenDictSubclass.fromkeys("abc")
print("fromkeys-sub1", fd == frozendict(x=1, a=None, b=None, c=None), type(fd).__name__,
      created == frozendict(x=1))
fd = FrozenDictSubclass.fromkeys(frozendict(y=2))
print("fromkeys-sub2", fd == frozendict(x=1, y=None), type(fd).__name__,
      created == frozendict(x=1))

class DictSubclass(dict):
    def __new__(cls, *args, **kwargs):
        if args or kwargs:
            return super().__new__(cls, *args, **kwargs)
        else:
            return created

fd = DictSubclass.fromkeys("abc")
print("fromkeys-dictsub", fd == frozendict(x=1, a=None, b=None, c=None), type(fd).__name__,
      created == frozendict(x=1))

class FrozenDictSubclass2(frozendict):
    pass

fd = FrozenDictSubclass2.fromkeys("abc")
print("fromkeys-sub3", fd == frozendict(a=None, b=None, c=None), type(fd).__name__)

# --- test_pickle ---
import pickle
for proto in range(pickle.HIGHEST_PROTOCOL + 1):
    for label, fd in (
        ("empty", frozendict()),
        ("plain", frozendict(x=1, y=2)),
        ("sub", FrozenDict(x=1, y=2)),
        ("slots", FrozenDictSlots(x=1, y=2)),
    ):
        if type(fd) == FrozenDict:
            fd.attr = 123
        if type(fd) == FrozenDictSlots:
            fd.slot_attr = 456
        try:
            p = pickle.dumps(fd, proto)
            fd2 = pickle.loads(p)
            extra = ""
            if type(fd) == FrozenDict:
                extra = " attr=" + str(getattr(fd2, 'attr', None))
            if type(fd) == FrozenDictSlots:
                extra = " slot=" + str(getattr(fd2, 'slot_attr', None))
            print("pickle", proto, label, fd2 == fd, type(fd2).__name__ + extra)
        except Exception as e:
            print("pickle", proto, label, type(e).__name__ + ":", e)

# --- test_pickle_iter ---
fd = frozendict(c=1, b=2, a=3, d=4, e=5, f=6)
for method_name in (None, 'keys', 'values', 'items'):
    if method_name is not None:
        meth = getattr(fd, method_name)
    else:
        meth = lambda: fd
    expected = list(meth())[1:]
    for proto in range(pickle.HIGHEST_PROTOCOL + 1):
        try:
            it = iter(meth())
            next(it)
            p = pickle.dumps(it, proto)
            unpickled = pickle.loads(p)
            print("pickle-iter", method_name, proto, list(unpickled) == expected, list(it) == expected)
        except Exception as e:
            print("pickle-iter", method_name, proto, type(e).__name__ + ":", e)

# --- test_unhashable_key ---
d = frozendict(a=1)
key = [1, 2, 3]
check("unhashable-in", lambda: key in d)
check("unhashable-getitem", lambda: d[key])
check("unhashable-get", lambda: d.get(key))

class HashError:
    def __hash__(self):
        raise KeyError('error')

key2 = HashError()
check("hasherror-in", lambda: key2 in d)
check("hasherror-getitem", lambda: d[key2])
check("hasherror-get", lambda: d.get(key2))

# --- FrozenDictMappingTests (mapping_tests.BasicTestImmutableMappingProtocol) ---
reference = {"1": "2", "key1": "value1", "key2": (1, 2, 3)}
refcopy = reference.copy()
key, value = refcopy.popitem()
other = {key: value}
key, value = refcopy.popitem()
inmapping = {key: value}

p = frozendict()
p1 = dict(p)
d = frozendict(reference)
# indexing
print("map-index", all(d[k] == v for k, v in reference.items()))
knownkey = list(other.keys())[0]
check("map-index-missing", lambda: d[knownkey])
# len
print("map-len", len(p) == 0, len(d) == len(reference))
# contains
print("map-in", all(k in d for k in reference), all(k not in d for k in other))
# cmp
print("map-cmp", p == p, d == d, p != d, d != p)
# bool
print("map-bool", bool(p) == False, bool(d) == True)
# iters
def check_iterandlist(label, it, lst, ref):
    x = list(it)
    print(label, hasattr(it, '__next__'), hasattr(it, '__iter__'), set(x) == set(lst) == set(ref))
check_iterandlist("map-keys-iter", iter(d.keys()), list(d.keys()), reference.keys())
check_iterandlist("map-dict-iter", iter(d), list(d.keys()), reference.keys())
check_iterandlist("map-values-iter", iter(d.values()), list(d.values()), reference.values())
check_iterandlist("map-items-iter", iter(d.items()), list(d.items()), reference.items())
# get
key, value = next(iter(d.items()))
knownkey, knownvalue = next(iter(other.items()))
print("map-get", d.get(key, knownvalue) == value, d.get(knownkey, knownvalue) == knownvalue, knownkey not in d)
# constructor
print("map-constructor", frozendict() == frozendict())
# keys/values/items argument errors
print("map-keys", list(frozendict().keys()) == [])
check("map-keys-arg", lambda: d.keys(None))
check("map-values-arg", lambda: d.values(None))
check("map-items-arg", lambda: d.items(None))
print("map-len-empty", len(frozendict()) == 0)
check("map-getitem-noarg", lambda: d.__getitem__())
print("map-get-empty", frozendict().get(list(other.keys())[0]) is None,
      frozendict().get(list(other.keys())[0], 3) == 3)
