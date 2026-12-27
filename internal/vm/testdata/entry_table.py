# What builtins that call Python code do for each way in which that code ends:
# values, exceptions, frames, tracebacks and events, plain and under a trace
# function, a profile function and a tool of sys.monitoring.
import collections, functools, gc, heapq, io, itertools, json, math, operator, re, sys, warnings, zlib

warnings.simplefilter('ignore')


class Boom(Exception):
    pass


def changing(x):
    changing.__code__ = later.__code__
    return x


def later(x): return -x


before = changing.__code__


# --- the ends of a function with one argument and of one with two ---------

def one_ends():
    def value(x): return x
    def constant(x): return 1
    def nothing(x): pass
    def attribute(x): return x.real
    def calls(x): return value(x)
    def builtin(x): return abs(x)
    def default(x, y=5): return x
    def star(*x): return x[0]
    def keyword(x, *, k=1): return x
    def cell(x):
        def inner(): return x
        return inner()
    def raises(x):
        if x == 2: raise Boom(x)
        return x
    def stops(x):
        if x == 2: raise StopIteration(x)
        return x
    def caught(x):
        try:
            raise Boom(x)
        except Boom:
            return x
    def late(x):
        try:
            return x
        finally:
            seen.append(x)
    def collects(x):
        if x == 2: gc.collect()
        return x
    def frames(x):
        f, names = sys._getframe(), []
        while f is not None:
            names.append((f.f_code.co_name, f.f_lineno - f.f_code.co_firstlineno))
            f = f.f_back
        seen.append(names[:3])
        return x
    def current(x):
        seen.append(sorted(f.f_code.co_name for f in sys._current_frames().values()))
        return x
    def keeps(x):
        seen.append(sys._getframe())
        return x
    def locals_(x):
        y = 3
        seen.append(sorted(locals().items()))
        return x
    def deep(x): return deep(x)
    def yields(x): yield x
    async def awaits(x): return x
    def nested(x): return sum(y for y in (x, x)) + max([x], key=value)
    def traces(x):
        sys.settrace(traced)
        return x
    def profiles(x):
        sys.setprofile(profiled)
        return x
    def watches(x):
        if x == 3: tool_on()
        return x
    def quiets(x):
        sys.settrace(None)
        sys.setprofile(None)
        if x == 1 and sys.monitoring.get_tool(TOOL): sys.monitoring.set_events(TOOL, 0)
        return x
    def unbound(x):
        if x == 2: del x
        return x
    def contains(x): return x in D
    def contains_not(x): return x not in (1, 2) and x not in 'abc'
    def contains_raises(x): return x not in odd and x in [1] or [x] in D
    def subscript(x): return D[x]
    def subscript_raises(x): return (3, 1, 2)[x]
    def subscript_missing(x): return missing[x] + odd[x]
    def subscript_str(x): return names['b' * x]
    def equals(x): return (x == odd) + (x != odd) + (odd == x)
    def equals_str(x): return names['b' * x] == 'one' or names['b' * x] != 'two' or x == 'a'
    def equals_raises(x): return x == 'a' or odd == str(x)
    def displays(x): return (x, [x, x], (x,), [])
    def turns_on(x): return x in turning or turning == x or turning[x]
    D = {1: 1, 2: 2, 3: 3, 4: 5, 7: 1}
    names = {'b': 'one', 'bb': 'two', 'bbb': 'three', 'bbbb': 'one'}
    missing = Missing({1: 1})
    odd = Odd()
    turning = Turning()
    seen = []
    return seen, [value, constant, nothing, attribute, calls, builtin, default, star, keyword, cell, raises, stops, caught, late,
                  collects, frames, current, keeps, locals_, deep, yields, awaits, nested, traces, profiles, watches, quiets, changing, unbound, contains, contains_not, contains_raises, subscript, subscript_raises, subscript_missing, subscript_str,
                  equals, equals_str, equals_raises, displays, turns_on,
                  lambda x: x, functools.partial(value), functools.partial(default, y=2), Bound().method, Bound.static, Bound.klass]


class Missing(dict):
    def __missing__(self, key): return -key


class Odd:
    """Comparisons and subscripts that Python code answers, or refuses."""
    __hash__ = None
    def __eq__(self, other):
        if other == '2': raise Boom('equal')
        return 5
    def __ne__(self, other): return 7
    def __contains__(self, x): return x == 3
    def __getitem__(self, x): return x * 2


class Turning:
    """Begins to trace in the middle of an instruction."""
    def __contains__(self, x):
        if x == 3: sys.settrace(traced)
        return x == 1
    def __eq__(self, other):
        if other == 2: tool_on()
        return other == 4
    def __getitem__(self, x):
        sys.setprofile(profiled)
        return x


class Bound:
    def method(self, x): return x
    @staticmethod
    def static(x): return x
    @classmethod
    def klass(cls, x): return x
    def two(self, x, y): return x


def two_ends():
    def value(x, y): return x
    def adds(x, y): return x + y
    def less(x, y): return x < y
    def default(x, y, z=1): return y
    def star(*args): return args[1]
    def raises(x, y):
        if y == 2: raise Boom(x, y)
        return y
    def stops(x, y):
        if y == 2: raise StopIteration
        return y
    def collects(x, y):
        if y == 2: gc.collect()
        return y
    def frames(x, y):
        seen.append((sys._getframe().f_back.f_code.co_name, sys._getframe(1).f_lineno - sys._getframe(1).f_code.co_firstlineno))
        return y
    def deep(x, y): return deep(y, x)
    def yields(x, y): yield x
    seen = []
    return seen, [value, adds, less, default, star, raises, stops, collects, frames, deep, yields, Bound().two]


# --- the builtins that call them -------------------------------------------

L = [3, 1, 2, 4]


def special(name, wrap=lambda f: f):
    """An object whose method name calls f with 1, 2 ... or is f's result."""
    def make(f):
        count = itertools.count(1)
        class C:
            pass
        def method(self, *args):
            return wrap(f(next(count)))
        method.__name__ = name
        setattr(C, name, method)
        return C
    return make


def exact(source):
    """The class of source, whose methods read the global number X themselves."""
    def make(f):
        ns = {'f': f, 'X': itertools.count(1), 'next': next}
        exec(source, ns)
        return ns['C']
    return make


one_calls = {
    'sorted': lambda f: sorted(L, key=f),
    'sorted reverse': lambda f: sorted(L, key=f, reverse=True),
    'sort': lambda f: (l := L[:], l.sort(key=f), l)[2],
    'min': lambda f: min(L, key=f),
    'max': lambda f: max(L, key=f),
    'max args': lambda f: max(1, 2, 3, key=f),
    'map': lambda f: list(map(f, L)),
    'map next': lambda f: [next(m) for m in [map(f, L)] for _ in L],
    'map for': lambda f: [x for x in map(f, L)],
    'filter': lambda f: list(filter(f, L)),
    'filterfalse': lambda f: list(itertools.filterfalse(f, L)),
    'takewhile': lambda f: list(itertools.takewhile(f, L)),
    'dropwhile': lambda f: list(itertools.dropwhile(f, L)),
    'groupby': lambda f: [(k, list(g)) for k, g in itertools.groupby(L, f)],
    'starmap': lambda f: list(itertools.starmap(f, [(x,) for x in L])),
    'partial': lambda f: [functools.partial(f, x)() for x in L],
    'partialmethod': lambda f: type('C', (), {'m': functools.partialmethod(lambda self, x: f(x), 2)})().m(),
    'lru_cache': lambda f: [functools.lru_cache(f)(x) for x in L],
    'cached_property': lambda f: type('C', (), {'p': cached(f)})().p,
    'nsmallest': lambda f: heapq.nsmallest(2, L, key=f),
    'defaultdict': lambda f: collections.defaultdict(lambda: f(2))[1],
    're.sub': lambda f: re.sub('[a-d]', lambda m: str(f(ord(m[0]) - 96)), 'abcde'),
    'json default': lambda f: json.dumps([Boom], default=lambda o: f(2) if o is Boom else 'other'),
    'json hook': lambda f: json.loads('[1, 2, 3]', parse_int=lambda s: f(int(s))),
    'iter sentinel': lambda f: list(itertools.islice(iter(functools.partial(f, 4), 5), 4)),
    'hash': lambda f: hash(special('__hash__')(f)()),
    'dict key': lambda f: {special('__hash__')(f)(): 1 for _ in range(1)} and 1,
    'len': lambda f: len(special('__len__')(f)()),
    'list of len': lambda f: list(special('__iter__', lambda v: iter([v]))(f)()),
    'bool': lambda f: [bool(o) for o in [special('__bool__', bool)(f)()] for _ in L],
    'index': lambda f: [operator.index(o) for o in [special('__index__')(f)()] for _ in L],
    'str': lambda f: [str(o) for o in [special('__str__', str)(f)()] for _ in L],
    'repr in list': lambda f: repr([o for o in [special('__repr__', str)(f)()] for _ in L]),
    'format': lambda f: f'{special("__format__", str)(f)():>3}',
    'contains': lambda f: [1 in o for o in [special('__contains__')(f)()] for _ in L],
    'call': lambda f: list(map(special('__call__')(f)(), L)),
    'getattr': lambda f: getattr(special('__getattr__')(f)(), 'name', None),
    'property': lambda f: [o.p for o in [type('C', (), {'p': property(lambda self: f(2))})()] for _ in L],
    'next': lambda f: list(itertools.islice(exact('class C:\n def __iter__(self): return self\n def __next__(self): return f(next(X))')(f)(), 4)),
    'next in for': lambda f: [x for x, _ in zip(exact('class C:\n def __iter__(self): return self\n def __next__(self): return f(next(X))')(f)(), L)],
    'sum of next': lambda f: sum(exact('class C:\n def __iter__(self): return self\n def __next__(self):\n  x = next(X)\n  if x == 6: raise StopIteration\n  return f(x)')(f)()),
    'getitem': lambda f: list(exact('class C:\n def __getitem__(self, i):\n  if i == 4: raise IndexError\n  return f(i)')(f)()),
    'reversed': lambda f: list(reversed(exact('class C:\n def __len__(self): return 3\n def __getitem__(self, i): return f(i)')(f)())),
    'del': lambda f: sys.getsizeof(special('__sizeof__')(f)()) > 0,
    'init_subclass': lambda f: type('D', (exact('class C:\n def __init_subclass__(cls): f(2)')(f),), {}).__name__,
    'set_name': lambda f: type('D', (), {'x': exact('class C:\n def __set_name__(self, o, n): f(2)')(f)()}).__name__,
}


def cached(f):
    p = functools.cached_property(lambda self: f(2))
    return p


def compared(name):
    def run(f):
        class K:
            def __init__(self, v): self.v = v
            def __repr__(self): return f'K{self.v}'
            def __hash__(self): return 1
        def method(self, other): return f(self.v, other.v)
        setattr(K, name, method)
        ks = [K(v) for v in L]
        if name == '__lt__': return sorted(ks), min(ks)
        if name == '__eq__': return len(set(ks)), K(4) in ks, ks.index(K(1)), len({k: 1 for k in ks}), {ks[0]: 1}.get(K(3))
        return max(ks), ks[0] > ks[1]
    return run


two_calls = {
    'reduce': lambda f: functools.reduce(f, L),
    'reduce initial': lambda f: functools.reduce(f, L, 0),
    'accumulate': lambda f: list(itertools.accumulate(L, f)),
    'map two': lambda f: list(map(f, L, L)),
    'starmap two': lambda f: list(itertools.starmap(f, zip(L, L))),
    'cmp_to_key': lambda f: sorted(L, key=functools.cmp_to_key(f)),
    '__lt__': compared('__lt__'),
    '__gt__': compared('__gt__'),
    '__eq__': compared('__eq__'),
}


# --- generators and what consumes them --------------------------------------

def gen_ends():
    T = (3, 1, 2, 4)
    def plain():
        for x in T: yield x
    def returns():
        for x in T: yield x
        return 7
    def empty():
        return
        yield
    def raises():
        yield 1
        raise Boom('in a generator')
    def stops():
        yield 1
        raise StopIteration(3)
    def delegates():
        yield from T
        yield from plain()
        return (yield from returns())
    def finishes():
        try:
            for x in T: yield x
        finally:
            seen.append('finally')
    def handles():
        for x in T:
            try:
                raise Boom
            except Boom:
                yield x
        seen.append(sys.exception())
    def collects():
        for x in T:
            if x == 1: gc.collect()
            yield x
    def frames():
        for x in T:
            f = sys._getframe()
            seen.append((f.f_back.f_code.co_name, f.f_lineno - f.f_code.co_firstlineno))
            yield x
        del f
    def own():
        g = own_gen[-1]
        yield 1
        try:
            next(g)
        except ValueError as e:
            seen.append(str(e))
        try:
            g.close()
        except ValueError as e:
            seen.append(str(e))
        yield 2
    def own_start():
        g = own()
        own_gen.append(g)
        return g
    def deep():
        yield from deep()
    def inner():
        yield from (sum(y for y in range(x)) for x in T)
    def cells():
        k = 1
        for x in T: yield (lambda: x + k)()
    own_gen = []
    seen = []
    D = {1: 1, 2: 2, 3: 3, 4: 5, (1, 1): 6, (2, 2): 7}
    odd = Odd()
    turning = Turning()
    made = [lambda: (x for x in T), lambda: (x for x in T if x > 1), lambda: (x for x in [1, 2, None]), lambda: (y for x in T for y in range(x)),
            lambda: (x for x in map(lambda v: v, T)), lambda: (1 // x for x in (1, 0)),
            lambda: (D[x] for x in T if x in D), lambda: (D[x, x] for x in T if (x, x) in D), lambda: (x for x in T if x not in (1, 2) and [x] != [3]),
            lambda: ([x] in D for x in T), lambda: (D[x] for x in (1, 9)), lambda: ((x, [x]) for x in T), lambda: (x == odd for x in T), lambda: (turning[x] for x in T if x in turning or x == turning)]
    for i, f in enumerate(made): f.__name__ = f'genexpr{i}'
    return seen, [plain, returns, empty, raises, stops, delegates, finishes, handles, collects, frames, own_start, deep, inner, cells] + made


gen_calls = {
    'sum': sum, 'any': any, 'all': all, 'min': min, 'max': max, 'list': list, 'tuple': tuple, 'sorted': sorted,
    'any false': lambda g: any(x == 9 for x in g),
    'all true': lambda g: all(x != 9 for x in g),
    'set': lambda g: sorted(set(g)), 'frozenset': lambda g: len(frozenset(g)), 'bytes': bytes, 'bytearray': bytearray,
    'dict': lambda g: dict((x, x) for x in g), 'dict comp': lambda g: {x: x for x in g},
    'join': lambda g: ''.join(str(x) for x in g), 'extend': lambda g: (l := [0], l.extend(g), l)[2],
    'update': lambda g: (s := {0}, s.update(g), sorted(s))[2], 'star': lambda g: [*g], 'star call': lambda g: (lambda *a: a)(*g),
    'unpack': lambda g: (lambda a, b, *c: (a, b, c))(*g), 'unpack to': lambda g: unpack(g),
    'deque': lambda g: collections.deque(g, 2), 'Counter': lambda g: sorted(collections.Counter(g).items()),
    'enumerate': lambda g: list(enumerate(g)), 'zip': lambda g: list(zip(g, L)), 'zip second': lambda g: list(zip(L, g)), 'zip longest': lambda g: list(itertools.zip_longest(g, 'ab')),
    'map': lambda g: list(map(abs, g)), 'islice': lambda g: list(itertools.islice(g, 2)), 'chain': lambda g: list(itertools.chain(g, g)),
    'tee': lambda g: [list(t) for t in itertools.tee(g)], 'next': lambda g: [next(g, 'end') for _ in range(6)], 'in': lambda g: (2 in g, list(g)),
    'for': lambda g: [x for x in g], 'send': lambda g: [g.send(None), g.send(None), g.close()], 'throw': lambda g: (next(g), g.throw(KeyError('thrown'))),
    'state': lambda g: (g.gi_frame is None, g.gi_running, g.gi_suspended, next(g, 0), g.gi_suspended, g.gi_frame is None, list(g), g.gi_frame is None),
    'close': lambda g: (next(g, 0), g.close(), next(g, 'closed')), 'stop value': lambda g: stop_value(g), 'heapq.merge': lambda g: list(heapq.merge(g, [1, 5])),
    'fsum': lambda g: math.fsum(g), 'reduce': lambda g: functools.reduce(operator.add, g), 'writelines': lambda g: lines(g),
    'slice assign': lambda g: (l := [0, 1], operator.setitem(l, slice(0, 1), g), l)[2], 'from_iterable': lambda g: list(itertools.chain.from_iterable([g, L])),
}


def consumed(call, g):
    try:
        return call(g)
    finally:
        g.close()  # and not where the last reference goes


def unpack(g):
    a, b, *c = g
    return a, b, c


def stop_value(g):
    while True:
        try:
            next(g)
        except StopIteration as e:
            return e.value


def lines(g):
    f = io.StringIO()
    f.writelines(str(x) for x in g)
    return f.getvalue()


# --- the modes ---------------------------------------------------------------

HERE = sys._getframe().f_code.co_filename
QUIET = {'run', 'traced', 'profiled', 'show', 'stop'}
log = []


def mine(code):
    return code.co_filename == HERE and code.co_name not in QUIET


def traced(frame, event, arg):
    if not mine(frame.f_code): return None
    if len(log) < 200: log.append((event, frame.f_code.co_name, frame.f_lineno - frame.f_code.co_firstlineno, show(arg)))
    return traced


def profiled(frame, event, arg):
    if mine(frame.f_code) and len(log) < 200:
        log.append((event, frame.f_code.co_name, arg.__name__ if event.startswith('c_') else show(arg)))


def show(v):
    if v is None or type(v) in (int, bool): return repr(v)
    if type(v) is str: return repr(re.sub(' at 0x[0-9a-f]+', '', v) if ' at 0x' in v else v)
    if type(v) in (tuple, list, dict, set) and type(v) is not dict: return type(v).__name__ + '(' + ', '.join(show(x) for x in v) + ')'
    if type(v) is dict: return 'dict(' + ', '.join(f'{show(k)}: {show(x)}' for k, x in v.items()) + ')'
    if isinstance(v, BaseException): return type(v).__name__ + ' ' + str(v)[:60]
    return type(v).__name__


TOOL = 3
E = sys.monitoring.events
EVENTS = 'PY_START PY_RESUME PY_RETURN PY_YIELD PY_UNWIND PY_THROW RAISE RERAISE STOP_ITERATION EXCEPTION_HANDLED C_RETURN CALL'.split()


def tool_on():
    if sys.monitoring.get_tool(TOOL): return
    sys.monitoring.use_tool_id(TOOL, 'table')
    mask = 0
    for name in EVENTS:
        if name != 'C_RETURN': mask |= getattr(E, name)
        def callback(code, *args, name=name):
            if mine(code) and len(log) < 200:
                log.append((name, code.co_name) + tuple(show(a) for a in args[1:2]))
        QUIET.add('callback')
        sys.monitoring.register_callback(TOOL, getattr(E, name), callback)
    sys.monitoring.set_events(TOOL, mask)


def tool_off():
    if not sys.monitoring.get_tool(TOOL): return
    sys.monitoring.set_events(TOOL, 0)
    for name in EVENTS: sys.monitoring.register_callback(TOOL, getattr(E, name), None)
    sys.monitoring.free_tool_id(TOOL)


QUIET |= {'tool_on', 'tool_off', 'all_off'}
MODES = {
    'plain': (lambda: None, lambda: None),
    'trace': (lambda: sys.settrace(traced), lambda: sys.settrace(None)),
    'profile': (lambda: sys.setprofile(profiled), lambda: sys.setprofile(None)),
    'monitor': (tool_on, tool_off),
}


def run(mode, what, call, end, seen):
    on, off = MODES[mode]
    log.clear()
    seen.clear()
    changing.__code__ = before
    tb = ()
    on()
    try:
        res = call(end)
    except BaseException as e:
        off()
        all_off()
        res, t = e, e.__traceback__
        tb = []
        while t is not None:
            tb.append(f'{t.tb_frame.f_code.co_name}+{t.tb_lineno - t.tb_frame.f_code.co_firstlineno}')
            t = t.tb_next
        tb = tb[1:4] + tb[-1:] + [e.__context__ is None]
    else:
        off()
        all_off()
    # The first events, and a sum over all of them.
    events = ' '.join(':'.join(map(str, e)) for e in log)
    return f'{show(res)} {show(list(tb))} {seen_text(seen)} {events[:240]} {len(log)} {zlib.crc32(events.encode()):08x}'


def all_off():
    sys.settrace(None)
    sys.setprofile(None)
    if sys.monitoring.get_tool(TOOL): tool_off()


def seen_text(seen):
    parts = []
    for s in seen:
        if type(s).__name__ == 'frame':
            parts.append(f'frame {s.f_code.co_name} {s.f_lineno - s.f_code.co_firstlineno} {s.f_back is None} {show(s.f_locals)}')
        else:
            parts.append(str(s))
    return '[' + '; '.join(parts) + ']'


QUIET |= {'seen_text'}


def settle():
    """Closes the generators that were dropped before, which only CPython does at
    once: where the trace function cannot be called any more, a call of it for one
    of them takes it away, and the recursion ends at another place."""
    for _ in range(3): gc.collect()


def table(mode):
    for calls, ends in (one_calls, one_ends), (two_calls, two_ends), (gen_calls, gen_ends):
        for what, call in calls.items():
            seen, fs = ends()
            for f in fs:
                name = getattr(f, '__name__', None) or 'partial'
                # orochi has a C_RETURN more for the call that ran when the tool began.
                if name in ('profiles', 'watches', 'turns_on', 'genexpr13') and mode == 'trace': continue
                # The error drops the generator inside, which only CPython closes at once.
                if name == 'genexpr11' and what == 'dict' and mode != 'plain': continue
                if name == 'deep' and mode != 'plain': settle()
                for turn in range(2 if name == 'collects' else 3):
                    text = run(mode, what, (lambda f: consumed(call, f())) if ends is gen_ends else call, f, seen)
                    if turn == 0 or text != last: print(mode, '|', what, '|', name, turn, '|', text)
                    last = text


def depths():
    """How deep a function comes that calls itself through each builtin."""
    for what, call in one_calls.items():
        for turn in range(2):
            count = 0
            def again(x):
                nonlocal count
                count += 1
                call(again)
                return x
            try:
                call(again)
            except RecursionError as e:
                print('depth', '|', what, '|', count, e)
            except Exception as e:
                print('depth', '|', what, '|', count, type(e).__name__)
            else:
                print('depth', '|', what, '|', count)
    for what, call in gen_calls.items():
        count = 0
        def gen():
            nonlocal count
            count += 1
            call(gen())
            yield 1
        try:
            call(gen())
        except RecursionError as e:
            print('depth', '|', what, '|', count, e)
        except Exception as e:
            print('depth', '|', what, '|', count, type(e).__name__)


gc.collect()  # else callbacks of importlib, for the locks of the modules above, can come at the limit
sys.setrecursionlimit(200)
depths()
for mode in MODES: table(mode)
