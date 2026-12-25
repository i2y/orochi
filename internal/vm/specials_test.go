package vm

import (
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// TestSpecialMethodsSameAsCPython runs len() and the truth of an object with a
// __len__ and a __bool__ in Python: at each kind of site, with each kind of method and
// value, with one class at a site and with many, with classes and functions that
// change while the method runs, and under a trace function, a profile function and
// tools of sys.monitoring, which also come and go in the method.
func TestSpecialMethodsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import hashlib, sys, traceback

class Index:
    def __init__(self, v): self.v = v
    def __index__(self): return self.v
def closed(x):
    def method(self): return x
    return method
def default(self, x=2): return x
def star(*a): return len(a)
def gen(self): yield 1
def raises(self): raise KeyError('here')
def recurses(self): return len(self)
def recurses2(self): return bool(self)
def where(self):
    f = sys._getframe()
    places.add((f.f_code.co_name, f.f_lineno, f.f_back.f_code.co_name, f.f_back.f_lineno, f.f_back.f_back.f_code.co_name))
    return 1
def rebinds(self):
    self = None
    return 'text'
class Callable:
    def __call__(self, *a): return len(a) + 1
places = set()
values = 3, 0, -1, True, False, None, 2**62, 2**70, -2**70, 1.0, 'x', Index(4), Index(0), Index(-1), Index('y')
methods = {f'returns {v if type(v) is not Index else (Index, v.v)}': (lambda v: lambda self: v)(v) for v in values}
methods |= dict(closed=closed(2), default=default, star=star, gen=gen, raises=raises, recurses=recurses, recurses2=recurses2,
    none=None, static=staticmethod(lambda: 5), cls=classmethod(lambda c: 6), callable=Callable(), builtin=list.__len__, prop=property(lambda self: lambda: 7),
    rebinds=rebinds)

def outcome(f, *a):
    try: r = f(*a)
    except RecursionError as e: return 'RecursionError ' + str(e)
    except Exception as e: return ''.join(traceback.format_exception(e))
    return list(r) if type(r).__name__ == 'generator' else r

# The sites: each has one use.
def length(o): return len(o)
def length_line(o):
    n = len(
        o)
    return n + 1
def if_(o):
    if o: return 'true'
    return 'false'
def ifnot(o):
    if not o: return 'false'
    return 'true'
def not_(o): return not o
def notnot(o): return not not o
def bool_(o): return bool(o)
def or_(o): return (o or 'other') == 'other'
def and_(o): return (o and 'other') == 'other'
def ternary(o): return 1 if o else 2
def while_(o):
    n = 0
    while o:
        n += 1
        if n > 2: break
    else: return 'else', n
    return n
def assert_(o): assert o; return 'passed'
def comp(o): return [i for i in range(3) if o]
def chain(o): return [i for i in range(3) if i and o and len(o)]
def guard(o):
    match 1:
        case 1 if o: return 'case'
    return 'no case'
class Eq:
    def __init__(self, o): self.o = o
    def __eq__(self, x): return self.o
    def __lt__(self, x): return self.o
def compared(o):
    if Eq(o) == 1: return 'true'
    return 'false'
def compared2(o):
    if Eq(o) < 1 < 2: return 'true'
    return 'false'
def in_(o): return 1 in [Eq(o)]
sites = length, length_line, if_, ifnot, not_, notnot, bool_, or_, and_, ternary, while_, assert_, comp, chain, guard, compared, compared2, in_

out = []
def show(what):
    text = '\n'.join(map(str, out))
    print(what, len(out), hashlib.sha256(text.encode()).hexdigest()[:16])
    if len(out) < 40: print(text)
    out.clear()
def classes(m):
    "the ways to have the method m"
    yield type('Len', (), {'__len__': m})
    yield type('Bool', (), {'__bool__': m})
    yield type('Both', (), {'__bool__': m, '__len__': lambda self: 1})
    yield type('Both2', (), {'__bool__': lambda self: False, '__len__': m})
    yield type('Sub', (type('Base', (), {'__len__': m, '__slots__': ()}),), {})
    yield type('List', (list,), {'__len__': m})
    yield type('Int', (int,), {'__bool__': m})
def table(n, each):
    for name, m in methods.items():
        for cls in classes(m):
            o = cls()
            for site in sites:
                if 'recurses' in name and n > 3: continue
                for i in range(each): out.append((site.__name__, cls.__name__, name, i, outcome(site, o)))
table(3, 3); show('3 turns')
for i in range(200):
    for site in sites:
        for m in methods['returns 3'], methods['returns 0'], methods['returns True'], methods['returns False']:
            for cls in classes(m): out.append(outcome(site, cls()))
show('many classes')
def hot(o, n):
    r = 0
    for i in range(n):
        if o: r += 1
        if not o: r += 2
        r += len(o)
        x = not o
        r += x
    return r
class Both:
    def __init__(self, n): self.n = n
    def __len__(self): return self.n
    def __bool__(self): return self.n > 1
class Len:
    def __init__(self, n): self.n = n
    def __len__(self): return self.n
for n in 3, 50, 3000:
    for o in Both(1), Both(5), Len(0), Len(7), [], [1], 'a', (), {}, {1: 2}: print(n, hot(o, n))
for m in 'returns -1', 'returns None', 'raises', 'returns 1.0', 'rebinds':
    for cls in classes(methods[m]): print(outcome(length_line, cls())); print(outcome(if_, cls()))
W = type('W', (), {'__len__': where}); hot(W(), 60); [site(W()) for site in sites for i in range(3)]; print(sorted(places))

# a class that changes in the method
class Changes:
    def __len__(self):
        global count
        count += 1
        if count % 10 == 3: Changes.__len__ = lambda self: 100
        if count % 10 == 5: Changes.__bool__ = lambda self: False
        if count % 10 == 7: first.__code__ = first.__code__.replace(co_name='renamed')
        if count % 10 == 9: self.__class__ = Len
        return count % 4
first = Changes.__len__
def change(n):
    global count
    count = 0
    for i in range(n):
        o = Changes(); o.n = i % 3
        for k in range(4): out.append((i, bool(o), not o, len(o), if_(o)))
        if i % 3 == 0:
            Changes.__len__ = first
            if '__bool__' in vars(Changes): del Changes.__bool__
change(300); show('changes')
o = Len(3); o.__len__ = lambda: 8; o.__bool__ = lambda: False; print(len(o), if_(o))
class Meta(type):
    def __len__(cls): return 4
    def __bool__(cls): return False
class M(metaclass=Meta): pass
print([(length(M), if_(M), length([1]), if_([1])) for i in range(5)])

# recursion through the instruction
class R:
    def __init__(self, n): self.n = n
    def __len__(self): return 0 if not self.n else len(R(self.n - 1)) + 1
    def __bool__(self): return True if not self.n else not R(self.n - 1)
print([len(R(n)) for n in (0, 1, 5, 200)], [bool(R(n)) for n in (0, 1, 2, 201)])

# events
mine = hot.__code__.co_filename
def tracer(frame, event, arg):
    if frame.f_code.co_filename != mine: return None
    out.append((frame.f_code.co_name, event, frame.f_lineno, arg if type(arg) in (int, str) else type(arg).__name__))
    return tracer
def profiler(frame, event, arg):
    if frame.f_code.co_filename == mine:
        out.append((frame.f_code.co_name, event, frame.f_lineno, arg.__name__ if event.startswith('c_') else None))
os = Both(3), Both(0), Len(2), Len(0)
for o in os: hot(o, 50)
for n in 2, 60:
    for o in os: sys.settrace(tracer); hot(o, n); sys.settrace(None); hot(o, n)
    show(f'traced {n}')
    for o in os: sys.setprofile(profiler); hot(o, n); sys.setprofile(None); hot(o, n)
    show(f'profiled {n}')
mon = sys.monitoring
E = mon.events
mon.use_tool_id(3, 'test')
all_events = 0
for event in 'PY_START', 'PY_RETURN', 'CALL', 'C_RETURN', 'LINE', 'BRANCH_LEFT', 'BRANCH_RIGHT', 'JUMP':
    def callback(code, *args, event=event):
        if code.co_filename != mine or code.co_name in ('callback', 'watch'): return
        if event == 'LINE' or event.startswith('BRANCH'): what = args[0] if event == 'LINE' else None
        else: what = [a for a in args[1:] if type(a) in (int, str)] if event != 'CALL' else getattr(args[1], '__name__', None)
        out.append((event, code.co_name, what))
    mon.register_callback(3, getattr(E, event), callback)
    if event != 'C_RETURN': all_events |= getattr(E, event)
def watch(on): mon.set_events(3, all_events if on else 0)
for n in 5, 100:
    for o in os: watch(True); hot(o, n); watch(False); hot(o, n)
    show(f'monitored {n}')
class On:
    "a tool comes and goes in the methods"
    def __len__(self):
        global count
        count += 1
        watch(count % 7 in (2, 3))
        return count % 3
    def __bool__(self):
        global count
        count += 1
        watch(count % 5 in (2, 3))
        return count % 3 == 0
class OnLen(On): pass
del On.__bool__
class OnBool:
    __bool__ = lambda self: On.__len__(self) != 1
    __len__ = On.__len__
for o in On(), OnBool():
    count = 0
    hot(o, 100); watch(False); show('inside')
class Raises:
    "a callback that raises at the branch"
    def __bool__(self): watch(True); return True
def bad(code, *a):
    if code is branch.__code__: raise ValueError('from the callback')
def branch(o):
    try:
        if o: x = [o]
        else: x = (o,)
        return len(x)
    except ValueError as e: return str(e), e.__traceback__.tb_lineno - branch.__code__.co_firstlineno
for event in E.BRANCH_LEFT, E.BRANCH_RIGHT: mon.register_callback(3, event, bad)
for i in range(4): r = outcome(branch, Raises()); watch(False); print(r)
mon.free_tool_id(3)
class T:
    "a trace function that comes in the method"
    def __bool__(self): sys.settrace(tracer); sys._getframe(1).f_trace = tracer; return True
    def __len__(self): sys.settrace(tracer); sys._getframe(1).f_trace = tracer; return 2
def turned(o):
    if o:
        a = 1
    n = len(o)
    return n
for i in range(3): turned(T()); sys.settrace(None)
show('trace comes')
`)
}

// TestSpecialSitesKeepNothing: a site that has met a class with special methods in
// Python, or several, and then lists, ints and strs, has the instructions of one that has met only
// these, and nothing is left of the trip on which an instruction enters a method.
func TestSpecialSitesKeepNothing(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `
def sites(): # each time with code of its own
    ns = {}
    exec("""
def item(x, k):
    for i in range(100): x[k]
def length(x, k):
    for i in range(100): len(x)
def truth(x, k):
    for i in range(100):
        if x: i = 1
        if not x: i = not x
        while x: break
        i = bool(x)
""", ns)
    return ns['item'], ns['length'], ns['truth']
class C:
    def __getitem__(self, i): return i
    def __len__(self): return 3
class D(C):
    def __bool__(self): return False
class E(C):
    def __len__(self): raise KeyError
    __getitem__ = __bool__ = lambda *a: E.__len__(a)
def run(sites, *objects):
    for x, k in objects:
        for f in sites:
            try: f(x, k)
            except (KeyError, IndexError): pass
clean, met, met3 = sites(), sites(), sites()
mixed = ([1, 2], 0), ((1, 2), 1), ({3: 4}, 3), ('ab', 0), ([], 0), ({}, 1)
run(met, (C(), 0))
run(met3, (C(), 0), (D(), 0), (E(), 0))
for s in clean, met, met3: run(s, *mixed)
(item, length, truth), (item2, length2, truth2), (item3, length3, truth3) = clean, met, met3
`); err != "" {
		t.Fatal(err)
	}
	for _, name := range []string{"item", "length", "truth"} {
		clean := asFunction(g.get(name)).funcCode
		for _, n := range []string{"2", "3"} { // one class, and three
			met, seen := asFunction(g.get(name+n)).funcCode, 0
			for pc := range clean.code {
				want, got := clean.code[pc].Op, met.code[pc].Op
				switch instrBaseOp(clean, &clean.code[pc], pc) {
				case bytecode.OpGetItem, bytecode.OpCall, bytecode.OpNot, bytecode.OpToBool, bytecode.OpJumpIfTrue, bytecode.OpJumpIfFalse:
					seen++
					if got != want {
						t.Errorf("%s: the instruction %d is %s after the classes, and %s without them", name+n, pc, got, want)
					}
				}
				if got == bytecode.OpEnterSpecial {
					t.Errorf("%s: the instruction %d has remained %s", name+n, pc, got)
				}
			}
			if seen == 0 {
				t.Errorf("%s: no instruction to compare", name+n)
			}
		}
	}
}

// TestSpecialMethodRefused: an instruction whose method cannot be entered, here at the
// recursion limit, is the driver's, which raises the error. It is not tried again.
func TestSpecialMethodRefused(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `
class C:
    def __getitem__(self, i): return self[i]
    def __len__(self): return len(self)
class T:
    def __bool__(self): return not self
got = []
for f in (lambda: C()[0]), (lambda: len(C())), (lambda: not C()), (lambda: not T()):
    for i in range(3):
        try: f()
        except RecursionError: got.append(i)
assert got == [0, 1, 2] * 4, got
`); err != "" {
		t.Fatal(err)
	}
}

// TestSpecialMethodsKeepOperands: a method that an instruction has entered writes the
// variables that are the operands of that instruction, through f_locals. What the
// instruction does after the method, the reflected method and the text of an error, is
// done with the operands that it has started with.
func TestSpecialMethodsKeepOperands(t *testing.T) {
	checkSameAsCPython(t, `
import sys
class L:
    def __add__(self, o):
        if n[0]: sys._getframe(1).f_locals[n[0]] = 'changed'
        return NotImplemented
    def __eq__(self, o): return L.__add__(self, o) if 0 else self.eq(o)
    def eq(self, o):
        if n[0]: sys._getframe(2).f_locals[n[0]] = 'changed'
        return NotImplemented
    def __bool__(self):
        if n[0]: sys._getframe(1).f_locals[n[0]] = 'changed'
        return 5
    def __len__(self):
        if n[0]: sys._getframe(1).f_locals[n[0]] = 'changed'
        return -1
    def __getitem__(self, i):
        if n[0]: sys._getframe(1).f_locals[n[0]] = 'changed'
        return type(i).__name__
class R:
    def __radd__(self, o):
        if n[0]: sys._getframe(1).f_locals[n[0]] = 'changed'
        return type(self).__name__, type(o).__name__
    def __eq__(self, o): return 'eq', type(self).__name__, type(o).__name__
n = [None]
def add(a, b): r = a + b; return r, type(a).__name__, type(b).__name__
def iadd(a, b): c = a; a += b; return a, type(c).__name__, type(b).__name__
def eq(a, b): r = a == b; return r, type(a).__name__, type(b).__name__
def branch(a, b):
    if a == b: return 'yes', type(a).__name__
    return 'no'
def truth(a, b): r = not a; return r
def length(a, b): r = len(a); return r
def item(a, b): r = a[b]; return r, type(a).__name__, type(b).__name__
def gen(a, b): yield a + b; yield type(a).__name__
for f in add, iadd, eq, branch, truth, length, item, lambda a, b: list(gen(a, b)):
    for x, y in (L(), R()), (L(), 1), (1, R()), (L(), L()):
        for w in None, 'a', 'b':
            for i in range(4):
                n[0] = w if i != 1 else None
                try: r = f(x, y)
                except Exception as e: r = type(e).__name__, str(e)
                print(f.__name__, type(x).__name__, type(y).__name__, w, i, r)
`)
}

// TestSpecialMethodsChange: the class of the object, its methods, its bases and its
// metaclass change while a method that an instruction has entered runs, and methods of
// other kinds (generators, coroutines, closures, with defaults, with other arguments,
// no functions) are at the same places.
func TestSpecialMethodsChange(t *testing.T) {
	checkSameAsCPython(t, `
import sys
class D:
    def __bool__(self): return 7
    def __len__(self): return -3
    def __getitem__(self, i): return 'D', i
class M(type):
    def __bool__(cls): return 9
    def __len__(cls): return 2
    def __getitem__(cls, i): return cls.__name__, i
class M2(M):
    def __bool__(cls): return 8
def use(what, x, k=0):
    try:
        if what == 'not': return not x
        if what == 'len': return len(x)
        if what == 'item': return x[k]
        if x: return 'true'
        return 'false'
    except Exception as e: return type(e).__name__, str(e)
def show(name, make, *whats):
    for i in range(4): print(name, i, [(w, use(w, make())) for w in whats])
all4 = 'if', 'not', 'len', 'item'
def bodies():
    class C:
        def __bool__(self): self.__class__ = D; return 5
        def __len__(self): self.__class__ = D; return -1
        def __getitem__(self, i): self.__class__ = D; return 'C', type(self).__name__
    show('class of the object', C, *all4)
    class C:
        def __bool__(self): C.__bool__ = lambda self: 'other'; return 5
        def __len__(self): del C.__len__; return -1
        def __getitem__(self, i): C.__getitem__ = lambda self, i: 'other'; return 'first'
    show('methods', C, *all4)
    class B:
        def __bool__(self): return 'B'
        def __len__(self): return 3
        def __getitem__(self, i): return 'B', i
    class C(B):
        def __bool__(self): C.__bases__ = D,; del C.__bool__; return 5
        def __getitem__(self, i): C.__name__ = 'Renamed'; del C.__getitem__; return i
    show('bases', C, *all4)
    class C(metaclass=M): pass
    show('metaclass', lambda: C, *all4)
    C.__class__ = M2
    show('metaclass changed', lambda: C, *all4)
    class C:
        def __bool__(self): del C.__bool__; C.__len__ = lambda self: 0; raise KeyError('x')
    show('raises', C, 'if', 'not', 'len')
bodies()
class G:
    def __getitem__(self, i): yield i; yield 'second'
class A:
    async def __getitem__(self, i): return i
class AG:
    async def __getitem__(self, i): yield i
class Closed:
    def __init__(self): pass
def closed(v):
    class C:
        def __getitem__(self, i): return v, i
        def __len__(self): return v
        def __bool__(self): return v
    return C()
for i in range(4):
    print(list(use('item', G(), i)))
    c = use('item', A(), i)
    try: c.send(None)
    except StopIteration as e: print(type(c).__name__, e.value)
    print(type(use('item', AG(), i)).__name__)
    print([use(w, closed(2)) for w in all4], [use(w, closed(True)) for w in all4])
class Default:
    def __getitem__(self, i, j=4): return i, j
    def __len__(self, k=6): return k
    def __bool__(*a): return len(a) == 1
class Keyword:
    def __getitem__(self, i, *, j=4): return i, j
class Few:
    def __getitem__(self): return 1
    def __len__(self, more): return 1
    def __bool__(): return True
class Static:
    __getitem__ = staticmethod(lambda i: ('static', i))
    __len__ = classmethod(lambda c: len(c.__name__))
    __bool__ = staticmethod(lambda: True)
class NoneThere: __getitem__ = __len__ = __bool__ = None
for c in Default, Keyword, Few, Static, NoneThere: show(c.__name__, c, *all4)
# a write through f_locals while the instruction is one that has entered nothing, and then one that has
class W:
    def __init__(self, n): self.n = n
    def __bool__(self):
        f = sys._getframe(1)
        if self.n: f.f_locals['x'] = [W(self.n - 1), (), 'text'][self.n % 3]; f.f_locals['x'] = {}
        return self.n if self.n % 2 else bool(self.n)
def again(x):
    out = []
    for n in 3, 2, 0, 4, 1, 5, 2, 7:
        x = W(n)
        try: out.append(not x)
        except TypeError as e: out.append(str(e))
        out.append(type(x).__name__)
        x = W(n)
        try:
            if x: out.append('true')
        except TypeError as e: out.append(str(e))
        out.append(type(x).__name__)
    return out
for i in range(3): print(again(None))
`)
}

// TestSpecialMethodsLookupChangesClass: the lookup of a special method runs the __eq__
// of a key in the dict of a base, which modifies the class, or writes the variable
// that holds the object. The class does not keep the method that the lookup finds,
// which is the old one, and the instruction goes on with its object.
func TestSpecialMethodsLookupChangesClass(t *testing.T) {
	checkSameAsCPython(t, `
import sys
def item(x): return x[0]
def length(x): return len(x)
def jump(x): return True if x else False
def neg(x): return not x
def twice(x): return not not x
def init(x): return type(x)().made
def key(name, act):
    class Key:
        on = False
        def __hash__(self): return hash(name)
        def __eq__(self, other):
            if Key.on and other == name:
                Key.on = False
                act(sys._getframe(1))
            return False
    return Key
def make(name, value, act):
    Key = key(name, act)
    A = type('A', (), {Key(): 1})
    B = type('B', (), {name: value, 'made': 'nothing'})
    return Key, B, type('T', (A, B), {})
def old_init(self): self.made = 'old'
def new_init(self): self.made = 'new'
rows = [('__getitem__', item, lambda self, i: 'old', lambda self, i: 'new'),
        ('__len__', length, lambda self: 1, lambda self: 2),
        ('__len__', jump, lambda self: 1, lambda self: 0),
        ('__bool__', jump, lambda self: True, lambda self: False),
        ('__bool__', neg, lambda self: True, lambda self: False),
        ('__bool__', twice, lambda self: True, lambda self: False),
        ('__init__', init, old_init, new_init)]
for name, use, old, new in rows:
    def act(frame):
        setattr(T, name, new)
        getattr(T, 'nothing', None)   # has T take a version again
    Key, B, T = make(name, old, act)
    x = T()
    print(name, use.__name__, {use(x) for i in range(5)}, end=' ')
    B.other = 1
    Key.on = True
    use(x)
    print(Key.on, [use(x) for i in range(5)])

class Empty:
    def __len__(self): return 0
for use in jump, neg, twice:
    def act(frame): frame.f_locals['x'] = Empty()
    Key, B, T = make('__bool__', lambda self: True, act)
    x = T()
    for i in range(5): use(x)
    B.other = 1
    Key.on = True
    print(use.__name__, use(x), Key.on, use(x))
`)
}
