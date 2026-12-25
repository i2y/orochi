package vm

import "testing"

// TestMethodFormsSameAsCPython runs properties and x[i] with a __getitem__ in
// Python at hot sites: with each outcome, with functions that need more than an
// exact call, with classes and functions that change while the function runs, with
// one class at a site and with many, and under a trace function, a profile function
// and tools of sys.monitoring that come and go.
func TestMethodFormsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import hashlib, sys, traceback

def closed(x):
    def __getitem__(self, i): return x, i
    return __getitem__

class P:
    def __init__(self, v): self.v = v
    @property
    def plain(self): return self.v
    @property
    def raises(self):
        x = self.v
        raise KeyError(x)
    @property
    def gone(self): raise AttributeError('gone', name='wanted', obj=0) # else a new site adds them, and a warm one does not
    @property
    def gen(self): yield self.v
    @property
    def nested(self): return self.plain + self[1] + self[self.plain]
    @property
    def where(self):
        f = sys._getframe()
        return f.f_code.co_name, f.f_lineno, f.f_back.f_code.co_name, f.f_back.f_lineno, f.f_back.f_back.f_code.co_name
    @property
    def cell(self):
        x = self.v
        return (lambda: x)()
    @property
    def deep(self): return self.deep
    @property
    def none(self): pass
    @property
    def changes(self):
        global count
        count += 1
        if count % 10 == 3: P.changes = property(lambda self: ('another', self.v))
        if count % 10 == 7: P.changes.fget.__code__ = (lambda self: ('its code', self.v)).__code__
        return self.v
    first_changes = changes
    def __getitem__(self, i):
        if i == 'raises': raise IndexError(i)
        return i
class Sub(P):
    plain = property(lambda self: -self.v)
    def __getitem__(self, i): return super().__getitem__(i), i
class Hook(P):
    def __getattr__(self, name): return 'hook', name
class Default:
    def __init__(self, v): self.v = v
    @property
    def plain(self, more=5): return self.v, more
    def __getitem__(self, i, j=3): return i, j
class Star(Default):
    plain = property(lambda *a: len(a))
    def __getitem__(self, *a): return a
class KwOnly(Default):
    def __getitem__(self, i, *, k=4): return i, k
class Gen(Default):
    def __getitem__(self, i): yield i
class Closed(Default):
    __getitem__ = closed('x')
class Slots:
    __slots__ = ('v',)
    def __init__(self, v): self.v = v
    @property
    def plain(self): return self.v
    def __getitem__(self, i): return self.v, i
class Changes(Default):
    def __getitem__(self, i):
        if i % 10 == 3: Changes.__getitem__ = lambda self, i: ('another', i)
        if i % 10 == 7:
            Changes.__getitem__ = first
            first.__code__ = first.__code__.replace(co_name='renamed')
        return i
first = Changes.__getitem__

def outcome(f, *a):
    try: r = f(*a)
    except RecursionError as e: return 'RecursionError ' + str(e)
    except Exception as e: return ''.join(traceback.format_exception(e))
    return flat(r)
def flat(r):
    if type(r) is tuple: return tuple(map(flat, r))
    return list(r) if type(r).__name__ == 'generator' else r

# The sites: each loops over one load.
def plain(o, i): return o.plain
def raises(o, i): return o.raises
def gone(o, i): return o.gone
def gen(o, i): return o.gen
def nested(o, i): return o.nested
def where(o, i): return o.where
def cell(o, i): return o.cell
def none(o, i): return o.none
def changes(o, i): return o.changes
def item(o, i): return o[i]
def item_raises(o, i): return o['raises']
def last(o): return o[0]
def two(o, i): return o.plain, o[i], o[i + 1]
def jumps(o, i):
    if o.plain: return 'true'
    return 'false'
def loops(o, n):
    r = 0
    for i in range(n): r += o.v; o.plain; o[i]
    return r

out = []
def table(n):
    global count
    count = 0
    P.changes, Changes.__getitem__ = P.first_changes, first
    for site in plain, raises, gone, gen, nested, where, cell, none, changes, item, item_raises, two, jumps:
        for cls in (P, Sub, Hook) if site not in (plain, item, two, jumps) else (P, Sub, Default, Star, KwOnly, Gen, Closed, Slots, Changes, Hook):
            o = cls(7)
            for i in range(n): out.append((site.__name__, cls.__name__, i, outcome(site, o, i)))
    # sites that meet many classes
    many = [c(k) for k, c in enumerate((P, Sub, Default, Star, Slots, Hook, Closed, KwOnly))]
    for k in 2, 3, 8:
        for i in range(n):
            o = many[i % k]
            out.append((outcome(two, o, i), outcome(jumps, o, i)))
    out.append((outcome(last, P(1)), loops(P(2), n), loops(Slots(3), n)))

def show(what):
    text = '\n'.join(map(str, out))
    print(what, len(out), hashlib.sha256(text.encode()).hexdigest()[:16])
    if len(out) < 40: print(text)
    out.clear()

for n in 3, 50, 3000: table(n); show(f'{n} turns')
print(outcome(raises, P(1), 0)); print(outcome(gone, P(1), 0)); print(outcome(item_raises, Sub(1), 0)); print(outcome(gone, Hook(1), 0))

# recursion, caught where it ends
def recursion(o):
    depth = 0
    class R:
        @property
        def p(self):
            nonlocal depth
            depth += 1
            return self.p
        def __getitem__(self, i): return self[i + 1]
    for i in range(3):
        depth = 0
        a = outcome(lambda: R().p)
        b = outcome(lambda: R()[0])
        print(a, '|', b, depth > 500)
recursion(None)

# events
mine = plain.__code__.co_filename
def tracer(frame, event, arg):
    if frame.f_code.co_filename != mine: return None
    out.append((frame.f_code.co_name, event, frame.f_lineno, arg if type(arg) in (int, str) else type(arg).__name__))
    return tracer
o, s = P(3), Sub(4)
def hot(o, n):
    for i in range(n):
        o.plain
        o[i]
def profiler(frame, event, arg):
    if frame.f_code.co_filename == mine and event in ('call', 'return'): out.append((frame.f_code.co_name, event, frame.f_lineno))
hot(o, 50)
for n in 2, 100:
    sys.settrace(tracer); hot(o, n); hot(s, n); sys.settrace(None); show(f'traced {n}')
    hot(o, n)
    sys.setprofile(profiler); hot(o, n); hot(s, n); sys.setprofile(None); show(f'profiled {n}')
mon = sys.monitoring
E = mon.events
mon.use_tool_id(3, 'test')
for event in 'PY_START', 'PY_RETURN', 'CALL', 'LINE', 'PY_UNWIND', 'RAISE':
    def callback(code, *args, event=event):
        if code.co_filename == mine and code.co_name != 'callback':
            out.append((event, code.co_name, args[0] if event == 'LINE' else [a for a in args[1:] if type(a) in (int, str)]))
    mon.register_callback(3, getattr(E, event), callback)
def comes(o, n):
    for i in range(n):
        if i % 7 == 3: mon.set_events(3, E.PY_START | E.PY_RETURN | E.CALL | E.LINE | E.PY_UNWIND | E.RAISE)
        o.plain
        o[i]
        if i % 7 == 5: mon.set_events(3, 0)
for n in 8, 200:
    for x in o, s: comes(x, n); mon.set_events(3, 0)
    show(f'monitored {n}')
class On:
    "turns the tool on and off in the function itself"
    @property
    def p(self): mon.set_events(3, E.PY_START | E.PY_RETURN | E.LINE); return 1
    def __getitem__(self, i): mon.set_events(3, 0); return i
def inside(o, n):
    for i in range(n):
        o.p
        o[i]
inside(On(), 100); show('inside')
mon.free_tool_id(3)

# a line that the tracer jumps to, away from the load
def jump(o):
    r = []
    for i in range(4):
        r.append(i)
        r.append(o.plain)
        r.append('after')
    return r
def jumper(frame, event, arg):
    if frame.f_code is not jump.__code__: return None
    if event == 'line' and frame.f_lineno == jump.__code__.co_firstlineno + 4: frame.f_lineno += 1
    return jumper
jump(o); sys.settrace(jumper); r = jump(o); sys.settrace(None); print(r, jump(o))
print(P.plain.fget.__code__.co_code == (P.plain.fget.__code__.replace()).co_code)
`)
}
