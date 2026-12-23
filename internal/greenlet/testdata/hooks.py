# Python code that an operation of the interpreter calls switches to another
# greenlet in the middle of the operation, and back.
import collections, functools, gc, heapq, io, itertools, json, operator, re, sys, threading, weakref
from greenlet import greenlet, getcurrent, GreenletExit

main = getcurrent()
away = 0


def switch(name="?"):
    """Gives the thread to main, which gives it back later."""
    if getcurrent() is not main:
        return main.switch(name)


def interleave(*functions):
    """Runs functions in greenlets, each until its next switch in turn."""
    gs = [greenlet(f) for f in functions]
    results = [None] * len(gs)
    n = 0
    while not all(g.dead for g in gs):
        for i, g in enumerate(gs):
            if not g.dead:
                try:
                    results[i] = g.switch()
                except Exception as e:
                    results[i] = type(e).__name__, str(e)
                n += 1
        if n > 1000:
            return "too long"
    return n, results


class Item:
    def __init__(self, n):
        self.n = n

    def __repr__(self):
        switch()
        return "Item(%d)" % self.n

    def __hash__(self):
        switch()
        return self.n % 3

    def __eq__(self, other):
        switch()
        return self.n == other.n

    def __lt__(self, other):
        switch()
        return self.n < other.n

    def __add__(self, other):
        switch()
        return Item(self.n + other.n)

    def __index__(self):
        switch()
        return self.n

    def __bool__(self):
        switch()
        return self.n != 0

    def __reduce__(self):
        switch()
        return Item, (self.n,)


items = [Item(i) for i in (5, 3, 9, 1, 7)]
shared = list(items)
shared_dict = {}


def fill(d, *keys):
    for k in keys:
        d[Item(k)] = k
    return sorted(d.values())


def recursive():
    l = [Item(1)]
    l.append(l)
    return repr(l)


def reduces():
    import pickle
    return [i.n for i in pickle.loads(pickle.dumps(items))]


print("sorted", interleave(*[lambda: [i.n for i in sorted(items)]] * 3))
print("sort of one list", interleave(lambda: shared.sort(), lambda: len(shared), lambda: shared.sort()))
print("dict", interleave(*[lambda: fill({}, 1, 4, 7, 1)] * 3))
print("one dict", interleave(*[lambda k=k: fill(shared_dict, k, k + 3, k + 6) and None for k in range(3)]), sorted(shared_dict.values()))
print("set", interleave(*[lambda: len({Item(1), Item(4), Item(1)})] * 3))
print("repr", interleave(recursive, recursive, lambda: repr({1: items})))
print("sum", interleave(*[lambda: sum(items, Item(0)).n] * 2))
print("max", interleave(*[lambda: max(items).n] * 2))
print("range", interleave(*[lambda: list(range(Item(1), Item(4)))] * 2))
print("bytes", interleave(*[lambda: bytes(items)] * 2))
print("any", interleave(*[lambda: any([Item(0), Item(0), Item(1)])] * 2))
print("heap", interleave(*[lambda: [i.n for i in heapq.nsmallest(3, items)]] * 2))
print("pickle", interleave(reduces, reduces))
print("in", interleave(*[lambda: Item(7) in items] * 2))
print("index", interleave(*[lambda: [1, 2, 3, 4][Item(2)]] * 2))
print("groupby", interleave(*[lambda: [(k.n, len(list(g))) for k, g in itertools.groupby([Item(1), Item(1), Item(2)])]] * 2))
print("compare", interleave(*[lambda: [Item(1), Item(2)] < [Item(1), Item(3)]] * 2))
print("re", interleave(*[lambda: re.sub("a", lambda m: switch() or "b", "banana")] * 3))
print("json", interleave(*[lambda: json.dumps([Item(1), {"a": Item(2)}], default=lambda i: switch() or i.n)] * 3))
print("json hook", interleave(*[lambda: json.loads('[{"a": {"b": 1}}, {"a": 2}]', object_hook=lambda d: switch() or len(d))] * 3))
print("reduce", interleave(*[lambda: functools.reduce(lambda a, b: switch() or a + b, range(5))] * 2))
print("print", interleave(*[lambda: print(*items[:2], file=io.StringIO())] * 2))

print("- a class is made")


class Meta(type):
    def __new__(cls, name, bases, ns, **kw):
        switch()
        return super().__new__(cls, name, bases, ns)

    @classmethod
    def __prepare__(cls, name, bases):
        switch()
        return {}


class Descriptor:
    def __set_name__(self, owner, name):
        switch()
        self.name = owner.__name__, name


def makes(name):
    ns = {}
    exec("class %s(metaclass=Meta):\n    d = Descriptor()\n    e = Descriptor()" % name, globals(), ns)
    return ns[name].d.name, ns[name].e.name


print(interleave(*[lambda n=n: makes(n) for n in "ABC"]))

print("- generators, contexts and exceptions")


def generator():
    try:
        while True:
            switch()
            yield len(sys.exc_info())
    except GeneratorExit:
        switch()
        raise


def generates():
    g = generator()
    values = [next(g), next(g)]
    g.close()
    return values


one = generator()
print(interleave(generates, generates))
print(interleave(lambda: next(one), lambda: next(one), lambda: one.close()))


def handles(n):
    try:
        raise KeyError(n)
    except KeyError:
        switch()
        try:
            raise ValueError(n)
        except ValueError as e:
            switch()
            return repr(e.__context__), repr(sys.exception())


print(interleave(*[lambda n=n: handles(n) for n in range(3)]), sys.exception())

print("- the audit hook")
audited = []


def hook(event, args):
    if event == "test.event":
        audited.append((args, switch()))


sys.addaudithook(hook)
print(interleave(*[lambda n=n: sys.audit("test.event", n) for n in range(3)]), audited)

print("- __del__ and the callbacks of weak references")


class Drop:
    def __init__(self, name):
        self.name = name

    def __del__(self):
        dropped.append((self.name, switch("del " + self.name)))


dropped = []


def drops(name):
    d = Drop(name)
    ref = weakref.ref(d, lambda r: dropped.append(("callback " + name, switch())))
    del d
    for i in range(3):
        gc.collect()
    refs.append(ref)
    return name


refs = []
interleave(*[lambda n=n: drops(n) for n in "abc"])
for i in range(3):
    gc.collect()
print(sorted(dropped))

print("- lru_cache, cached_property and locks")
calls = []


@functools.lru_cache(2)
def cached(n):
    calls.append(n)
    switch()
    return n * 2


print(interleave(*[lambda n=n: cached(n % 2) for n in range(4)]), calls, cached.cache_info())


class Cached:
    @functools.cached_property
    def value(self):
        switch()
        return 5


c = Cached()
print(interleave(*[lambda: c.value] * 2), vars(c))
lock = threading.RLock()


def locks():
    with lock:
        switch()
        with lock:
            switch()
    return "done"


print(interleave(locks, locks), lock.acquire(blocking=False))
lock.release()

print("- files")


class Raw(io.RawIOBase):
    def __init__(self):
        self.data = []

    def writable(self):
        return True

    def readable(self):
        return True

    def readinto(self, b):
        switch()
        b[:1] = b"x"
        return 1

    def write(self, b):
        switch()
        self.data.append(bytes(b))
        return len(b)


def writes(f, data):
    f.write(data)
    f.flush()
    return data


r = Raw()
print(interleave(*[lambda n=n: writes(io.BufferedWriter(r), b"%d" % n) for n in range(3)]), r.data)
print(interleave(*[lambda: io.BufferedReader(Raw()).read(3)] * 2))
f = io.BufferedWriter(Raw())
print(interleave(*[lambda: writes(f, b"abc")] * 2))
t = io.TextIOWrapper(io.BufferedWriter(Raw()))
print(interleave(*[lambda: writes(t, "abc")] * 2)[0])
print("end")
