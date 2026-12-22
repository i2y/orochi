package gentest_test

import (
	"testing"

	"github.com/i2y/orochi/internal/aot/gentest"
)

// objectsPrelude makes the objects of TestObjects: those that the code of
// objs expects, of each class and with each history that changes where an
// attribute is, and others that have the attributes in another way or not at
// all.
const objectsPrelude = `
import struct, traceback, types
import objs
from objs import *

M = 2**63 - 1

def fmt(v, depth=0):
    if type(v) is float:
        return 'f' + struct.pack('<d', v).hex()
    if isinstance(v, (list, tuple)):
        return type(v).__name__ + '[' + ', '.join(fmt(x, depth) for x in v) + ']'
    if v is None or isinstance(v, (int, str)) or depth > 2:
        return type(v).__name__ + ' ' + (repr(v) if isinstance(v, (int, str)) else '')
    return state(v, depth + 1)

NAMES = ('x', 'y', 'z', 'n', 'up', 'tags', 'extra', 'first', 'second', 'a', 'b', 'c', 'next', 'value',
         'count', 'ratio', 'flag', 'none', 'kind', 'label', 'unit')

def state(o, depth=0):
    parts = [type(o).__name__]
    for name in NAMES:
        try:
            v = object.__getattribute__(o, name)
        except AttributeError:
            continue
        parts.append(name + '=' + fmt(v, depth))
    d = getattr(o, '__dict__', None) if depth == 0 and type(o) is not Unhashed else None
    if d is not None:
        parts.append(' '.join(map(str, d)))
    return '(' + ' '.join(parts) + ')'

def show(name, call, *objects):
    try:
        r = fmt(call())
    except Exception as e:
        r = 'raises ' + ''.join(traceback.format_exception(e))
    print(name, r, *[fmt(o) for o in objects])

class Prop(Vec):
    @property
    def x(self): return 5.0
    @x.setter
    def x(self, v): self.__dict__['set'] = v; log.append(v)

class ReadOnly(Vec):
    @property
    def y(self): return 6.0
    def __init__(self): self.x = 1.0; self.n = 2; self.up = None

class GetAttr(Vec):
    def __init__(self): pass
    def __getattr__(self, name): log.append(name); return 3.0

class GetAttribute(Vec):
    def __getattribute__(self, name): return object.__getattribute__(self, name)

class SetAttr(Vec):
    def __setattr__(self, name, v): log.append(name); object.__setattr__(self, name, v)

class Descr:
    def __init__(self, v): self.v = v
    def __get__(self, o, t): log.append('get'); return self.v
    def __set__(self, o, v): log.append('set'); self.v = v

class HasDescr(Vec):
    x = Descr(4.0)

class SlotVec:
    __slots__ = ('x', 'y', 'n', 'up', 'tags', '__dict__')
    def __init__(self): self.x = 1.5; self.y = 2.5; self.n = 3; self.up = None

class Duck:
    pass

class ClassOnly:
    x = 1.0; y = 2.0; n = 1; up = None; a = 1; b = 2.0; next = None

class IntVec(int):
    pass

class Unhashed(Vec):
    __hash__ = None

log = []

def objects():
    v = Vec(1.0, 2.0, 3)
    yield v
    yield Vec(1.0, 2.0)
    v = Vec(-0.0, float('inf')); v.up = Vec(9.0, 8.0); v.up.up = v; yield v
    v = Vec3(1.0, 2.0, 3.0); yield v
    # Ints where floats are expected, bools, strs, big ints, None.
    yield Vec(1, 2)
    yield Vec(True, 2.0)
    yield Vec('a', 'b')
    yield Vec(1.0, 2.0, M)
    yield Vec(1.0, 2.0, 2**70)
    yield Vec(None, None, None)
    # Other orders and other attributes.
    v = Vec.__new__(Vec); v.y = 1.0; v.x = 2.0; v.n = 1; yield v
    v = Vec(1.0, 2.0); v.extra = 5; v.first = 1; yield v
    v = Vec(1.0, 2.0); v.kind = 'own'; v.unit = 2.0; yield v
    yield Vec.__new__(Vec)
    v = Vec(1.0, 2.0); del v.x; yield v
    v = Vec(1.0, 2.0); del v.x; v.x = 7.0; yield v
    v = Vec(1.0, 2.0); del v.n; yield v
    # A dict of its own.
    v = Vec(1.0, 2.0); v.__dict__; yield v
    v = Vec(1.0, 2.0); v.__dict__['x'] = 8.0; yield v
    v = Vec(1.0, 2.0); v.__dict__ = {'x': 1.0, 'y': 1.0, 'n': 1, 'up': None}; yield v
    v = Vec(1.0, 2.0); v.__dict__.clear(); yield v
    v = Vec(1.0, 2.0); v.__dict__[5] = 6; yield v
    v = Vec(1.0, 2.0)
    for i in range(40):
        setattr(v, 'attr%d' % i, i)
    yield v
    yield Prop(1.0, 2.0)
    yield ReadOnly()
    yield GetAttr()
    yield GetAttribute(1.0, 2.0)
    yield SetAttr(1.0, 2.0)
    yield HasDescr(1.0, 2.0)
    yield SlotVec()
    yield Unhashed(1.0, 2.0)
    d = Duck(); d.x = 1.0; d.y = 2.0; d.n = 3; d.up = d; d.a = 5; d.b = 1.0; d.next = None; yield d
    yield Duck()
    yield types.SimpleNamespace(x=1.0, y=2.0, n=1, up=None, a=1, b=2.0, next=None)
    yield ClassOnly()
    yield ClassOnly
    yield IntVec(5)
    yield None
    yield 5
    yield 'str'
    v = Vec(1.0, 2.0); v.__class__ = Vec3; yield v
    v = Vec3(1.0, 2.0, 3.0); v.__class__ = Vec; yield v
    s = Slots(1, 2.0); s.next = s; yield s
    yield Slots(1, 2)
    yield Slots(M, 0.5)
    yield Slots.__new__(Slots)
    s = Slots(1, 2.0); del s.a; yield s
    s = SlotsAndDict(3, 4.0); yield s
    s = SlotsAndDict(3, 4.0); s.c = 1.5; yield s
    s = SlotsAndDict(3, 4.0); s.__dict__['a'] = 'shadowed'; yield s
`

// TestObjects reads and writes the attributes of objects in compiled code: of
// the ones that it expects and of others, one kind of object at a time and
// mixed, and changes the classes while the code is in use.
func TestObjects(t *testing.T) {
	_, c := kernelCompare(t, objectsPrelude+`
METHODS = [
    (Vec, 'length2'), (Vec, 'move', 0.5, -1.0), (Vec, 'scale', 2.0), (Vec, 'reset'), (Vec, 'set_extra', 4),
    (Vec, 'set_two', 6), (Vec, 'constants'), (Vec, 'swap'), (Vec, 'parent'), (Vec, 'tag', 0), (Vec, 'put_tag', 0, 9),
    (Vec3, 'sum3'), (Slots, 'total'), (Slots, 'bump', 2), (Slots, 'bump', M), (Slots, 'after'), (SlotsAndDict, 'both'),
    (Late, 'fill', 2, 0.5, True), (Late, 'read'), (Late, 'is_empty'), (Late, 'missing'),
    (Slots, '__init__', 7, 0.5), (Node, '__init__', 1, None),
    (Vec, '__init__', 1.5, 2.0), (Vec, '__init__', 1.5, 2.0, 3), (Vec3, '__init__', 1.0, 2.0, 3.0),
]
FUNCTIONS = [(chain,), (grand,), (total,), (count_down,), (store_objects, 5), (fill_many,)]
PAIRS = [dot, add_to, same_twice, swap_next]

def all_objects(rounds):
    for cls, name, *args in METHODS:
        f = getattr(cls, name)
        for _ in range(rounds):
            for o in objects():
                if name == 'put_tag' and not hasattr(o, 'tags'):
                    continue
                show(name, lambda: f(o, *args), o)
    for f, *args in FUNCTIONS:
        for o in objects():
            if f is count_down and getattr(o, 'n', 0) in (M, 2**70) or f is total and getattr(o, 'next', None) is o:
                continue
            show(f.__name__, lambda: f(o, *args), o)
    for f in PAIRS:
        for o, p in zip(objects(), list(objects())[::-1]):
            show(f.__name__, lambda: f(o, p), o, p)
            q = Vec(1.0, 2.0) if f is not swap_next else Slots(1, 2.0)
            show(f.__name__, lambda: f(q, o), q, o)
            show(f.__name__, lambda: f(o, q), q, o)
            show(f.__name__, lambda: f(o, o), o)
    for o in objects():
        for first in (True, False):
            show('two_paths', lambda: two_paths(o, Vec(1.0, 2.0), first), o)
            show('two_paths', lambda: two_paths(Vec(1.0, 2.0), o, first), o)
    print(log)
    log.clear()

all_objects(2)
show('none_x', none_x)
show('none_store', none_store)

# The same objects again and again: the code has what it knows of them.
v, w = Vec(1.0, 2.0), Vec3(1.0, 2.0, 3.0)
s, d = Slots(1, 2.0), SlotsAndDict(1, 2.0)
for i in range(50):
    v.move(1.0, 2.0); w.move(1.0, 2.0); w.scale(0.5); v.set_extra(i); v.swap(); d.bump(i); s.bump(1); d.both()
    show('again', lambda: (v.length2(), w.length2(), w.sum3(), dot(v, w), dot(w, v), s.total(), d.total(), v.constants()), v, w, s, d)
head = None
for i in range(100):
    head = Node(i, head)
show('total', lambda: total(head))

# The classes change.
Vec.kind = 2.5
show('kind', lambda: (v.constants(), w.constants()))
Vec3.kind = 9
show('kind', lambda: (v.constants(), w.constants()))
v.kind = 1
show('kind', lambda: (v.constants(), w.constants()))
Vec.label = None
show('label', lambda: (v.constants(), w.constants()))
del Vec.unit, Vec.label
show('no label', lambda: v.constants())
show('no label', lambda: w.constants())
Vec.x = property(lambda self: 10.0, lambda self, x: log.append(x))
show('x is a property', lambda: (v.length2(), w.length2(), v.move(1.0, 1.0), w.reset()), v, w)
del Vec.x
show('x is none', lambda: (v.length2(), w.length2(), v.move(1.0, 1.0), w.reset()), v, w)
Vec.n = 100
u = Vec(1.0, 2.0); del u.n
show('n of the class', lambda: (u.move(1.0, 1.0), u.set_extra(1)), u)
Vec.__setattr__ = lambda self, name, x: log.append((name, x))
show('setattr', lambda: (v.move(1.0, 1.0), v.scale(1.0), v.set_extra(2)), v)
del Vec.__setattr__
Vec.__getattribute__ = lambda self, name: 1.0 if name in 'xy' else object.__getattribute__(self, name)
show('getattribute', lambda: (v.length2(), v.move(1.0, 1.0)))
del Vec.__getattribute__
Vec3.__getattr__ = lambda self, name: (log.append(name), 2.0)[1]
del w.z
show('getattr', lambda: (w.sum3(), w.length2()))
slot = Slots.a
Slots.a = 5
show('a is no slot', lambda: s.total())
show('a is no slot', lambda: s.bump(1))
Slots.a = Slots.b
show('a is another slot', lambda: (s.total(), s.bump(1)))
Slots.a = slot
show('a is a slot', lambda: (s.total(), s.bump(1)))
v.__class__ = Vec3
show('class', lambda: (v.length2(), v.constants(), v.sum3()))
print(log)
log.clear()
all_objects(1)
`)
	mods, reports := pickCorpus(t)
	for i, m := range mods {
		if m.Name != gentest.ObjectsModule {
			continue
		}
		for _, fn := range reports[i].Accepted() {
			if n := c.entries[funcIndex(m.Name+"."+fn.QualName)]; n == 0 {
				t.Errorf("the compiled code of %s did not run", fn.QualName)
			}
		}
	}
}

// TestObjectsNoStops runs the code on the objects that it expects: nothing is
// left to the interpreter.
func TestObjectsNoStops(t *testing.T) {
	_, c := kernelCompare(t, `
from objs import *

class More(Vec):
    pass

v, w, m = Vec(1.0, 2.0), Vec3(1.0, 2.0, 3.0), More(0.5, 0.25)
v.kind = 1
w.up = v
v.up = w
v.tags = [1, 2]
m.tags = [3]
s, d = Slots(1, 2.0), SlotsAndDict(1, 2.0)
s.next = d
late = Late()
total_ = 0.0
for i in range(200):
    for o in (v, w, m):
        o.move(1.0, 2.0)
        o.scale(0.5)
        o.set_extra(i)
        o.set_two(i)
        o.swap()
        o.put_tag(0, i)
        total_ += o.length2() + o.constants() + o.tag(0) + dot(o, v) + dot(v, o)
        add_to(o, v)
        same_twice(v, o)
        o.y = 1.0
        total_ += two_paths(o, v, i % 2 == 0)
        fill_many(o)
        o.n = 5
        total_ += count_down(o)
        o.reset() if o is m else None
    v.up = w
    total_ += w.sum3() + chain(v) + grand(v)
    for o in (s, d):
        total_ += o.total() + o.bump(1)
        o.after()
    d.both()
    swap_next(s, d)
    late.fill(i, 0.5, i % 2 == 0)
    total_ += late.read() + late.is_empty()
print(total_)
`)
	names := 0
	mods, reports := pickCorpus(t)
	for i, m := range mods {
		if m.Name != gentest.ObjectsModule {
			continue
		}
		for _, fn := range reports[i].Accepted() {
			name := m.Name + "." + fn.QualName
			at := funcIndex(name)
			if c.entries[at] < 50 {
				continue
			}
			names++
			if c.stops[at] != 0 {
				t.Errorf("%s: %d stops in %d runs: %v", name, c.stops[at], c.entries[at], c.kinds[at])
			}
		}
	}
	if names < 25 {
		t.Errorf("only %d functions ran", names)
	}
}
