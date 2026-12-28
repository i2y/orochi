package gentest_test

import "testing"

// TestSmallFunctions checks the calls that have the code of their function in
// place, and the objects whose attributes the code keeps in variables
// (../testdata/gen/small.py): it prints what the interpreter prints, also where
// an attribute has another type, a class changes, or two names have one object.
func TestSmallFunctions(t *testing.T) {
	kernelCompare(t, `
import small
from small import *

Point.__repr__ = lambda self: f'{type(self).__name__}{list(vars(self).items())}'
for c in Line, Counter:
    c.__repr__ = lambda self: f'{type(self).__name__}{list(vars(self).values())}'

def show(name, *args):
    before = [getattr(a, '__name__', None) or repr(a) for a in args]
    try:
        r = repr(getattr(small, name)(*args))
    except Exception as e:
        r = f'{type(e).__name__}: {e}'
        tb = e.__traceback__.tb_next
        while tb:
            r += f' {tb.tb_frame.f_code.co_name}:{tb.tb_lineno}'
            tb = tb.tb_next
    print(name, before, [getattr(a, '__name__', None) or repr(a) for a in args], r)

def points():
    yield Point(1.0, 2.0)
    yield Point(-3.5, 0.25)
    yield Point(1, 2.0)
    yield Point(2, 3)
    yield Point('a', 1.0)
    yield Point(2.0, None)
    p = Point(4.0, 5.0)
    p.z = 1
    yield p
    p = Point(6.0, 7.0)
    del p.x
    yield p
    p = Point(6.0, 7.0)
    del p.y
    p.y = 8.0
    yield p

class Sub(Point):
    def dot(self, o):
        print('dot')
        return 1.5

class Slow(Point):
    def __getattr__(self, name):
        print('get', name)
        return 2.0
    def __init__(self):
        pass

class Props:
    def __init__(self):
        self.log = []
    def __repr__(self):
        return f'Props({self.log})'
    x = property(lambda self: self.log.append('x') or 2.0, lambda self, v: self.log.append(v))
    y = 3.0
    minus = plus = lambda self, o: self
    times = lambda self, k: self
    dot = lambda self, o: 4.0
    norm = lambda self: 5.0

class Reflected(Point):
    # Its method goes first, as its class derives from that of the other operand.
    def __radd__(self, o):
        return Point(-1.0, o.x)

class Unrelated:
    def __radd__(self, o):
        return Point(-2.0, o.y)
    def __repr__(self):
        return 'Unrelated'

def all_points():
    yield from points()
    yield Sub(1.0, 2.0)
    yield Slow()
    yield Props()
    yield None

def each():
    for i in range(3):
        for name in 'distance', 'two_names', 'kept', 'aliases':
            for p in all_points():
                for q in all_points():
                    show(name, p, q)
        for p in all_points():
            for name in 'distance', 'two_names', 'kept', 'aliases':
                show(name, p, p)
            show('chain', p, Point(1.0, 1.0), 2.0)
            show('chain', Point(1.0, 1.0), p, 2)
            for k in 2.0, 0.0, 0, 3, None:
                show('divided', p, Point(1.0, 1.0), k)
            for k in 0, 1, -1, 5:
                show('of_items', p, [1.0, 2.0], k)
            show('in_turn', [p, Point(1.0, 1.0), p])
            show('alternating', [p, Point(1.0, 1.0)], 7)
            show('total_x', [Point(1.0, 1.0), p, p])
            for n in 0, 1, 4:
                show('turns', p, Point(1.0, 0.5), n)
                show('turns', Point(1.0, 0.5), p, n)
            show('added', 2.0, [Point(1.0, 0.5), p, Reflected(1.0, 2.0), p, Unrelated()])
            show('added', 2, [p, Unrelated(), 1.0])
            for r in 0.5, 0.0, 9.0:
                show('hit', Line(p, Point(1.0, 0.5)), Point(0.0, 0.5), r)
                show('hit', Line(Point(1.0, 0.5), p), Point(0.0, 0.5), r)
                show('hit', Line(Point(1.0, 0.5), Point(1.0, 0.5)), p, r)
            show('ends', Line(p, Point(9.0, 9.0)))
each()

def nodes(*keys):
    n = None
    for k in keys:
        n = Node(k, n)
    return n

class Even(Node):
    def is_even(self):
        return True

odd = Node(3, Even(5, Node(4)))
for i in range(3):
    for n in None, nodes(1, 2, 3, 4, 5, 6), nodes('a'), nodes(2.5, 4), nodes(2**70, 2**62), odd, Node(8, 5):
        show('walk', n)
        show('is_red', n)
    n = build(5)
    n.next.seen = 'x'
    show('walk', n)
    n = build(9)
    n.next.next.next = n
    n.next.key = None
    show('walk', n)
    show('walk', build(100))
    for items in [1, 2, 3], [9, 1, 9], [], [2**62, 2**62], ['a'], [1.5]:
        show('counts', Counter(7), items)
        show('counts', Counter('a'), items)
        for k in 0, 2, -1, -4:
            show('item_of', Counter(5), items, k)
    c = Counter(2**63 - 1)
    c.n = 2**63 - 1
    show('counts', c, [0, 1, 1])
    print(c.n)
    show('many', 1)
    show('many', 2**63 - 9)
    show('many', 1.5)

# The object that the function has while another one runs.
def with_frame(p):
    import sys
    f = sys._getframe(1)
    d = f.f_locals['d']
    print(repr(d), d is f.f_locals['d'])
    d.x, d.extra = 50.0, 1
held = []
def with_kept(p):
    import sys
    held.append(sys._getframe(1).f_locals['d'])
    held[-1].y = 9.0
def with_class(p):
    Point.dot = lambda self, o: 7.0
def with_error(p):
    raise ValueError('f')
dot = Point.dot
for i in range(3):
    for f in id, with_frame, with_kept, with_error, id, with_class, id:
        show('called', Point(1.0, 2.0), Point(0.5, 0.5), f)
    show('distance', Point(1.0, 2.0), Point(0.5, 0.5))
    Point.dot = dot
print([repr(h) for h in held], held[0] is held[1])

# Changes of the class.
def again():
    for name, args in [
        ('distance', lambda: (Point(1.0, 2.0), Point(0.5, 0.5))),
        ('hit', lambda: (Line(Point(1.0, 0.5), Point(1.0, 0.5)), Point(0.0, 0.5), 0.5)),
        ('kept', lambda: (Point(1.0, 2.0), Point(3.0, 0.5))),
        ('chain', lambda: (Point(1.0, 2.0), Point(3.0, 0.5), 2.0)),
        ('in_turn', lambda: ([Point(1.0, 2.0), Point(3.0, 0.5)],)),
        ('alternating', lambda: ([Point(1.0, 2.0), Point(3.0, 0.5)], 5)),
        ('turns', lambda: (Point(1.0, 2.0), Point(3.0, 0.5), 3)),
        ('added', lambda: (1.0, [Point(1.0, 2.0), Reflected(3.0, 0.5)])),
    ]:
        try:
            args = args()
        except Exception as e:
            print(name, type(e).__name__, e)
            continue
        show(name, *args)
again()
init, minus = Point.__init__, Point.minus
def other_init(self, x, y):
    init(self, y, x)
def noisy_init(self, x, y):
    print('init', x, y)
    self.x = x
    self.y = y
def getter(self):
    return self.__dict__['x'] + 1.0
def setter(self, v):
    self.__dict__['x'] = v * 2.0
saved = []
def saves(self, o):
    p = Point(self.x - o.x, self.y - o.y)
    saved.append(p)
    return p
changes = [
    ('__init__', other_init), ('__init__', noisy_init), ('minus', saves), ('minus', lambda self, o: self), ('minus', lambda self, o: None),
    ('dot', lambda self, o: self.x), ('x', property(getter, setter)), ('x', property(getter)), ('x', 5.0),
    ('__del__', lambda self: print('del', self.x)), ('__getattribute__', lambda self, n: (n in 'xy' and print('attr', n)) or object.__getattribute__(self, n)),
    ('__setattr__', lambda self, n, v: object.__setattr__(self, n, v + 1.0)), ('__new__', lambda cls, *a: print('new') or object.__new__(cls)),
    ('__eq__', lambda self, o: True), ('__slots__', ('q',)),
]
for name, value in changes:
    print('--', name)
    old = Point.__dict__.get(name)
    setattr(Point, name, value)
    again()
    again()
    if old is None:
        delattr(Point, name)
    else:
        setattr(Point, name, old)
    again()
    if name == '__new__':
        # object.__init__ and object.__new__ are strict about arguments then.
        break
print(len(saved), [repr(p) for p in saved[:4]], len({id(p) for p in saved}))
`)
}

// TestSmallRecursion checks that a call whose function is in place raises the
// RecursionError at the depth where the interpreter does.
func TestSmallRecursion(t *testing.T) {
	kernelCompare(t, `
import sys, small
from small import *

def at(n, f, *args):
    if n:
        return at(n - 1, f, *args)
    return f(*args)

p, q = Point(1.0, 2.0), Point(0.5, 0.25)
line = Line(p, q)
sys.setrecursionlimit(200)
for f, args in [(small.distance, (p, q)), (small.chain, (p, q, 2.0)), (small.kept, (q, p)), (small.hit, (line, q, 0.5)), (small.walk, (build(5),)), (small.build, (3,)), (small.many, (1,))]:
    for k in range(2):
        for n in range(180, 200):
            try:
                r = at(n, f, *args)
                r = 'ok'
            except RecursionError as e:
                r = str(e)[:40]
            print(f.__name__, n, r)
`)
}
