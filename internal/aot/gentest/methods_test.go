package gentest_test

import (
	"strings"
	"testing"

	"github.com/i2y/orochi/internal/aot/gentest"
)

// methodsPrelude makes the objects of TestMethods, and calls the functions of
// meths on all of them.
const methodsPrelude = `
import builtins, gc, struct, sys, traceback, types, weakref
import meths
from meths import *

log = []

def fmt(v):
    if type(v) is float:
        return 'f' + struct.pack('<d', v).hex()
    if type(v) in (tuple, list):
        return type(v).__name__ + '[' + ', '.join(map(fmt, v)) + ']'
    if v is None or type(v) in (int, str, bool, dict):
        return type(v).__name__ + ' ' + repr(v)
    return state(v)

def state(o):
    if type(o) in (type, Meta):
        return 'class ' + o.__name__
    parts = [type(o).__name__]
    for name in ('name', 'scale', 'side', 'r', 'h', 'n', 'step', 'v', 'a', 'kw', 'total', 'depth'):
        try:
            v = object.__getattribute__(o, name)
        except AttributeError:
            continue
        parts.append(name + '=' + (fmt(v) if type(v) in (float, int, str, dict, bool) or v is None else type(v).__name__))
    return '(' + ' '.join(parts) + ')'

def show(name, call, *objects):
    try:
        r = fmt(call())
    except RecursionError:
        r = 'raises RecursionError'
    except Exception as e:
        r = 'raises ' + format_exception(e)
    print(name, r, *[fmt(o) for o in objects])

def format_exception(e, real={'super': super, 'isinstance': isinstance}):
    # The standard library gets the builtins that a program has replaced.
    names = vars(builtins)
    replaced = {name: names.get(name) for name in real if names.get(name) is not real[name]}
    names.update({name: real[name] for name in replaced})
    try:
        return ''.join(traceback.format_exception(e))
    finally:
        for name, v in replaced.items():
            if v is None: del names[name]
            else: names[name] = v

# Classes that the compiler does not know.
class Meta(type):
    def __call__(cls, *args): log.append('Meta'); return super().__call__(*args)
    def __instancecheck__(cls, x): log.append('check'); return True
class HasMeta(Square, metaclass=Meta):
    pass
class Hexagon(Shape):
    sides = 6
    def __init__(self, a): super().__init__('hexagon', 1.5); self.a = a
    def area(self): return self.a * 2.5
class Plain(Square):
    pass
class Lambda(Square):
    area = lambda self: 1
    grow = lambda self, k: log.append(k)
class Prop(Square):
    @property
    def area(self): log.append('area'); return lambda: 8.0
class GetAttr(Shape):
    def __init__(self): self.scale = 1.0
    def __getattr__(self, name): log.append(name); return lambda *args: 9.0
class GetAttribute(Square):
    def __getattribute__(self, name): log.append(name); return object.__getattribute__(self, name)
class Static(Circle):
    @staticmethod
    def area(): return 2.5
class ClassMethod(Circle):
    @classmethod
    def area(cls): return cls.__name__
    @classmethod
    def clamp(cls, x, lo=0.0, hi=1.0): return x, lo, hi
class Callable(Rect):
    class area:
        def __new__(cls): return 11.0
class Duck:
    scale = 1.0
    def area(self): return 6.5
    def grow(self, k): return 'grown'
    def describe(self): return 'duck'
    def corners(self): return -1
    def clamp(self, x=5): return x
class Slots(Shape):
    __slots__ = ('area',)
    def __init__(self): self.area = lambda: 12.0; self.scale = 3.0
class FakeClass:
    # isinstance() believes it.
    @property
    def __class__(self): log.append('__class__'); return Square

class Lazy(Strict):
    def __init__(self, n): self.n = n
    def need(self, k): log.append('need'); return Strict.need(self, k) if k != 3 else 1 / 0
class Slow(Stricter):
    def __init__(self, n): super().__init__(n); self.need = lambda k: {}[k]

class Middling(Step):
    def cost(self, k): log.append('middling'); return super().cost(k) * 3.0
class Further(Detail, Middling):
    pass

def shapes():
    yield Shape('s')
    yield Shape('s', 2.5)
    yield Square(2.0)
    yield Square(3)
    yield Square(None)
    yield Circle(1.0)
    yield Circle(1.0, scale=0.5)
    yield Rect(2.0, 3.0)
    yield Shadow(1.0)
    yield Hexagon(2.0)
    yield Plain(2.0)
    yield Lambda(2.0)
    yield Prop(2.0)
    yield GetAttr()
    yield GetAttribute(2.0)
    yield Static(2.0)
    yield ClassMethod(2.0)
    yield Callable(2.0, 3.0)
    yield HasMeta(2.0)
    yield Duck()
    yield Slots()
    yield FakeClass()
    # An attribute of the object hides the method.
    s = Square(2.0); s.area = lambda: 'own'; yield s
    s = Circle(2.0); s.grow = Square.area; yield s
    s = Rect(2.0, 1.0); s.clamp = lambda *args, **kw: (args, kw); yield s
    # Objects with a dict, another class, without attributes.
    s = Square(2.0); s.__dict__; yield s
    s = Square(2.0); s.__dict__ = {'side': 3.0, 'scale': 1.0}; yield s
    s = Square(2.0); s.__dict__['area'] = 5; yield s
    s = Square(2.0); s.__class__ = Circle; yield s
    s = Circle(2.0); s.__class__ = Plain; yield s
    yield Square.__new__(Square)
    yield Empty()
    yield from (None, 5, 2.5, 'str', [1], Square, Shape)

def nodes():
    yield from (Node(), IntNode(5), IntNode(None), FloatNode(1.5), LoopNode(4), LoopNode(None), Left(), Middle(), Other(), Bottom())
    class Local(Middle):
        def value(self): return 'local'
        def path(self): return super().path() + 1000
    yield Local()
    n = IntNode(7); n.value = lambda: 'own'; yield n
    yield from (Shape('s'), None, 5)

def counters():
    yield from (Counter(), Counter(3), Counter(2, 1, 1), Counter(1.5), Counter(2**62), Counter.__new__(Counter))
    class More(Counter):
        def next(self): log.append('next'); return super().next() + 1
    yield More(2)

SHAPES = [(area,), (describe, 2.0), (describe, 2), (chained,), (clamped,), (which,), (call_or_not, True), (call_or_not, False),
          (base_call, 0.5), (unknown_area,), (unknown_set, 2.0), (unknown_set, None), (unknown_next, 2)]
METHODS = [(Shape.describe,), (Shape.grown, 3.0), (Shape.clamped,), (Square.grow, 1.0), (Square.area,), (Rect.area,), (Shadow.corners,),
           (Shape.corners,)]

def all_calls(rounds=1):
    for f, *args in SHAPES + METHODS:
        for _ in range(rounds):
            for o in shapes():
                show(f.__qualname__, lambda: f(o, *args), o)
    for f in (value, value_twice, path, Middle.path, Bottom.path):
        for _ in range(rounds):
            for o in nodes():
                show(f.__qualname__, lambda: f(o), o)
    for _ in range(rounds):
        for o in (Step('s'), Plan('p', 1), Detail(2), Further(3), Shape('s'), None, 5, Detail):
            for x in (0.5, 2, None):
                show('step_cost', lambda: step_cost(o, x), o)
                show('Plan.cost', lambda: Plan.cost(o, x), o)
                show('Detail.cost', lambda: Detail.cost(o, x), o)
        for o in counters():
            for times in (0, 3, True, -1):
                show('run', lambda: run(o, times), o)
                show('unknown_next', lambda: unknown_next(o, times), o)
        for x in (1.0, 2, True, None, 'a', 1e308):
            for f in (make_square, make_circle, make_counter, make_options, make_no_options, make_filled, with_keywords, Square, Circle, Empty, Filled):
                show(f.__name__, lambda: f(x))
            show('make_rect', lambda: make_rect(x, 2.0))
            show('make_rect', lambda: make_rect(2.0, x))
        for x in (0, 1, 5, -1, 2.0):
            show('make_tree', lambda: make_tree(x))
            show('sum_areas', lambda: sum_areas(x))
            show('tried_new', lambda: tried_new(x))
            show('detail', lambda: detail(x, 0.5))
            show('Rejected', lambda: (Rejected(x).args, Named('n', x).args, Bare().args))
            show('Both', lambda: Both(x).args)
            show('Divided', lambda: Divided(x, 2).args)
            show('rejected', lambda: rejected(x))
            show('Detail', lambda: (Detail(x).name, Plan(x, x).cost(0.25)))
        for n, k in [(5, 3), (5, 5), (5, 6), (0, 1), (5.5, 1), (5, 'a')]:
            for s in (Strict(n), Stricter(n + 1), Lazy(n), Slow(n + 1)):
                show('tried_need', lambda: tried_need(s, k), s)
                show('need_or_raise', lambda: need_or_raise(s, k), s)
        show('make_empty', make_empty)
        show('none_method', none_method)
        show('number_is', lambda: number_is(1, 2.0))
    print(log)
    log.clear()
`

// methodCounts checks that every compiled function of meths ran.
func methodCounts(t *testing.T, c counts) {
	t.Helper()
	mods, reports := pickCorpus(t)
	for i, m := range mods {
		if m.Name != gentest.MethodsModule {
			continue
		}
		for _, fn := range reports[i].Accepted() {
			if c.entries[funcIndex(m.Name+"."+fn.QualName)] == 0 {
				t.Errorf("the compiled code of %s did not run", fn.QualName)
			}
		}
	}
}

// TestMethods calls classes and methods in compiled code: of the classes that
// it expects and of others, in all orders.
func TestMethods(t *testing.T) {
	prog := methodsPrelude + "all_calls(2)\n"
	want, c := kernelCompare(t, prog)
	methodCounts(t, c)
	for _, n := range forced {
		compareMixed(t, prog, want, n)
	}
}

// changesProgram changes the classes, their methods and the names that the
// calls depend on while the code is in use, and puts them back.
const changesProgram = `
class Swap:
    # Puts another value in the place of the attribute name of o.
    def __init__(self, o, name, v): self.o, self.name, self.v = o, name, v
    def __enter__(self):
        self.old = self.o.__dict__.get(self.name, self)
        if self.v is Swap: delattr(self.o, self.name)
        else: setattr(self.o, self.name, self.v)
    def __exit__(self, *exc):
        if self.old is self: delattr(self.o, self.name)
        else: setattr(self.o, self.name, self.old)

def few():
    # The same calls again and again, of objects that are new and of old ones.
    for s in (made(Shape, 's', 2.0), made(Square, 2.0), made(Circle, 1.0), made(Rect, 2.0, 3.0), made(Shadow, 1.0), old_square, old_circle, old_rect):
        show('area', lambda: area(s), s)
        show('describe', lambda: describe(s, 1.5), s)
        show('chained', lambda: chained(s), s)
        show('clamped', lambda: clamped(s), s)
        show('which', lambda: which(s))
        show('base_call', lambda: base_call(s, 0.5), s)
        show('unknown_area', lambda: unknown_area(s), s)
        show('unknown_set', lambda: unknown_set(s, 1.5), s)
    for n in (IntNode(5), FloatNode(1.5), LoopNode(4), Middle(), Other(), Bottom()):
        show('value', lambda: (value(n), value_twice(n)))
        show('path', lambda: path(n))
    show('run', lambda: run(Counter(2), 3))
    show('detail', lambda: detail(2, 0.5))
    show('make', lambda: (make_square(2.0), make_circle(1.0), make_rect(1.0, 2.0), make_counter(3), make_options(5), make_filled(4),
                          make_empty(), make_tree(3), sum_areas(3), with_keywords(2.0)))
    for f in (make_square, make_circle, make_empty, make_filled, make_tree, make_counter):
        show(f.__name__, lambda: f(2))
    print(log)
    log.clear()

def made(cls, *args):
    try: return cls(*args)
    except Exception as e: return type(e).__name__

old_square, old_circle, old_rect = Square(1.0), Circle(2.0), Rect(1.0, 2.0)

def returns_five(self, *args): self.side = 1.0; self.scale = 1.0; return 5
def raises(self, *args, **kw): raise ValueError(args)
def frames(self, *args):
    f = sys._getframe(1)
    log.append((f.f_code.co_qualname, f.f_lineno))
    return 1.5
class OtherSuper:
    def __init__(self, *args): log.append(len(args))
    def grow(self, k): log.append(k)
    def area(self): return 0.25
    def path(self): return 7
def new(cls, *args, **kw): log.append('new'); return object.__new__(cls)
def newer(cls, *args, **kw): return 5
def clamp(x, lo=1.0, hi=2.0): return x, lo, hi
def init(self, *args, **kw): self.name = 'n'; self.scale = 4.0; self.side = 5.0; self.r = 6.0; self.h = 7.0
`

// TestExceptionInit makes exceptions of classes whose __init__ calls that of a
// builtin one, in compiled code.
func TestExceptionInit(t *testing.T) {
	prog := methodsPrelude + `
def made(cls, *args):
    def call():
        e = cls(*args)
        d = {k: v for k, v in e.__dict__.items()}
        return repr((type(e).__name__, e.args, d, str(e), e.__cause__, e.__context__))
    show(cls.__name__, call)
class More(Rejected):
    def __init__(self, code): super().__init__(code * 2)
class Mixed(Both, KeyError):
    pass
class Other(Rejected, RuntimeError):
    args = 5
# The __init__ of this base does more.
class Failed(OSError):
    def __init__(self, code): super().__init__(code, 'failed')
class Mid(Exception):
    def __init__(self, *args): log.append(args); super().__init__('mid', *args)
class Between(Rejected, Mid):
    pass
class New(Rejected):
    def __new__(cls, code): return super().__new__(cls, 'new')
def every():
    for cls in (Rejected, Both, More, Mixed, Other, Between, New, Failed):
        for code in (1, 2.5, None, 'a', 2**70):
            made(cls, code)
    made(Named, 'n'); made(Named, 'n', 1, 2); made(Named, 5); made(Bare); made(Bare, 1); made(Divided, 7, 2); made(Divided, 7, 0); made(Divided, 'a', 1)
    show('rejected', lambda: rejected(20))
    show('again', lambda: (e := Rejected(1), e.__init__(2), e.args, e.code))
    show('other', lambda: Rejected.__init__(ValueError(1), 5))
    show('none', lambda: Rejected.__init__(None, 5))
    show('raise', lambda: (_ for _ in ()).throw(Both(3)))
every(); every()
Rejected.__bases__ = (Mid,)
every(); every()
Rejected.__bases__ = (Exception,)
every()
Mid.__init__ = Exception.__init__
every()
class Slot(Exception): __init__ = OSError.__init__
Rejected.__bases__ = (Slot,)
every()
Rejected.__bases__ = (Exception,)
every()
`
	want, _ := kernelCompare(t, prog)
	for _, n := range forced {
		compareMixed(t, prog, want, n)
	}
}

// TestMethodChanges replaces methods and names while they are in use.
func TestMethodChanges(t *testing.T) {
	parts := []string{`
    (Shape, 'area', lambda self: 'replaced'), (Square, 'area', frames), (Square, 'area', raises), (Rect, 'area', Swap),
    (Square, 'area', Circle.area), (Square, 'area', staticmethod(lambda: 3)), (Circle, 'area', property(lambda self: lambda: 4)),
    (Square, 'area', None), (Circle, 'area', 5), (Shape, 'grow', raises), (Square, 'grow', Swap), (Shape, 'grown', frames),
    (Shape, 'clamp', clamp), (Shape, 'clamp', staticmethod(clamp)), (Shape, 'clamp', classmethod(clamp)), (Square, 'clamp', staticmethod(clamp)),
    (Shape, 'sides', 9), (Square, 'sides', None),
`, `
    (Square, '__init__', init), (Square, '__init__', returns_five), (Square, '__init__', raises), (Square, '__init__', Swap),
    (Shape, '__init__', init), (Shape, '__init__', returns_five), (Shape, '__init__', frames), (Counter, '__init__', init),
    (Filled, '__init__', returns_five), (Tree, '__init__', init), (Circle, '__init__', lambda self, r, scale=1.0: init(self)),
    (Square, '__new__', new), (Square, '__new__', newer), (Shape, '__new__', new), (Empty, '__new__', newer), (Empty, '__init__', init),
    (Empty, '__init__', returns_five),
`, `
    (Square, '__getattribute__', lambda self, name: object.__getattribute__(self, name)),
    (Square, '__getattr__', lambda self, name: name), (Square, '__setattr__', lambda self, name, v: object.__setattr__(self, name, v)),
    (Node, 'value', frames), (IntNode, 'value', FloatNode.value), (LoopNode, 'value', IntNode.value), (Left, 'path', frames),
    (Middle, 'path', Swap), (Other, 'path', Swap), (Counter, 'next', frames), (Counter, 'down', lambda self, k: k),
    (Tree, 'count', frames), (Filled, 'get', frames),
`, `
    (meths, 'Square', Circle), (meths, 'Square', make_circle), (meths, 'Square', Meta), (meths, 'Square', HasMeta), (meths, 'Square', None),
    (meths, 'Shape', Square), (meths, 'Shape', HasMeta), (meths, 'Shape', (Square, Circle)), (meths, 'Shape', Swap),
    (meths, 'Counter', lambda *args: old_square), (meths, 'Tree', Empty), (meths, 'Empty', Shape),
`, `
    (meths, 'super', OtherSuper), (meths, 'super', lambda *args: old_rect), (meths, 'super', 5),
    (builtins, 'super', OtherSuper), (builtins, 'super', Swap), (Square, 'super', OtherSuper), (Shadow, 'super', OtherSuper),
    (meths, 'isinstance', lambda x, c: log.append(c is meths.Square) or True), (builtins, 'isinstance', lambda x, c: False),
    (meths, 'range', lambda n: [1, 2]),
    (meths, 'Plan', Detail), (meths, 'Plan', Step), (meths, 'Plan', None), (Step, 'cost', frames), (Plan, 'cost', Swap), (Step, '__init__', init),
`}
	for _, changes := range parts {
		kernelCompare(t, methodsPrelude+changesProgram+`
few(); few()
for o, name, v in [`+changes+`]:
    print('--', o.__name__, name, getattr(v, '__name__', None))
    with Swap(o, name, v):
        few()
        few()
    few()
`)
	}
}

// TestMethodFunctionChanges changes the functions, the cell of super() and
// the bases of classes.
func TestMethodFunctionChanges(t *testing.T) {
	kernelCompare(t, methodsPrelude+changesProgram+`
few(); few()
def attr(f, name, v):
    print('--', f.__qualname__, name)
    old = getattr(f, name)
    setattr(f, name, v)
    few(); few()
    setattr(f, name, old)
    few()
attr(Square.area, '__code__', (lambda self: 2).__code__)
attr(Shape.__init__, '__code__', init.__code__)
attr(Shape.__init__, '__defaults__', (7.5,))
attr(Shape.__init__, '__defaults__', None)
attr(Shape.__init__, '__defaults__', ('a', 7.5))
attr(Circle.__init__, '__kwdefaults__', {'scale': 0.5})
attr(Circle.__init__, '__kwdefaults__', None)
attr(Shape.clamp, '__defaults__', (0.0, 1))
attr(Counter.__init__, '__defaults__', (2.5,))

# The cell __class__ of super().
cell = Square.grow.__closure__[0]
for v in (Rect, Shape, Circle, int, 5):
    print('-- cell', v)
    cell.cell_contents = v
    few(); few()
del cell.cell_contents
few(); few()
cell.cell_contents = Square
few()

class Base:
    def path(self): return 5
    def value(self): return 6
Left.__bases__ = (Base,)
few(); few()
Left.__bases__ = (Node,)
few()
`)
}

// TestMethodsFirst replaces names before the first call, and between two
// calls.
func TestMethodsFirst(t *testing.T) {
	for _, change := range []string{
		"builtins.super = Fake", "meths.super = Fake", "Square.super = Fake", "builtins.isinstance = lambda x, c: 'yes'",
		"meths.isinstance = lambda x, c: 'yes'", "meths.Square = Fake", "meths.Shape = Fake", "Shape.__init__ = Fake", "Square.area = Fake",
		"Shape.clamp = Fake",
	} {
		for _, prog := range []string{change, "calls()\n" + change, "calls(); calls()\n" + change} {
			kernelCompare(t, methodsPrelude+`
class Fake:
    def __init__(self, *args): log.append(len(args))
    def __getattr__(self, name): log.append(name); return lambda *args, **kw: 1.5
def calls():
    for f, *args in [(make_square, 2.0), (make_rect, 1.0, 2.0), (which, old), (area, old), (path, Bottom()), (clamped, old), (chained, old),
                     (sum_areas, 2), (base_call, old, 1.0), (with_keywords, 3.0), (number_is, 1, 1.0), (describe, Shadow(2.0), 1.0)]:
        show(f.__name__, lambda: f(*args))
    print(log)
Rect(1.0, 2.0)
old = Square(2.0)
Shadow = lambda v, s=Shadow(2.0): s
`+prog+"\ncalls()\ncalls()\n")
			if t.Failed() {
				t.Fatalf("after %s", strings.ReplaceAll(prog, "\n", "; "))
			}
		}
	}
}

// TestMethodRecursion calls methods and constructors in themselves up to the
// limit of the recursion, and lets them raise deep inside.
func TestMethodRecursion(t *testing.T) {
	kernelCompare(t, methodsPrelude+`
def depth_of(f):
    try:
        f()
    except RecursionError as e:
        return len(traceback.extract_tb(e.__traceback__)), str(e)
    return 'returned'

for limit in (60, 150, 400):
    sys.setrecursionlimit(limit)
    for k in (limit - 30, limit - 10, limit - 9, limit - 8, limit - 7, limit - 6, limit - 5, limit - 4, limit - 3, limit - 2, limit, limit + 50):
        print(limit, k, depth_of(lambda: Counter(1).down(k)), depth_of(lambda: run(Counter(1), k)))
        print(limit, k, depth_of(lambda: Counter.down(Counter(1), k)))
    sys.setrecursionlimit(1000)
    print(depth_of(lambda: Tree(6).count()))

class Bad(Counter):
    def next(self):
        raise KeyError(self.n)
show('bad', lambda: run(Bad(), 2))

class Deep(Tree):
    def __init__(self, depth):
        super().__init__(depth)
        if depth == 0: raise ValueError(sys._getframe(1).f_code.co_name)
meths.Tree = Deep
show('deep', lambda: make_tree(3))
meths.Tree = Tree
show('deep', lambda: make_tree(3))
t = Tree(4)
t.left.right.left = 5
show('five', t.count)
t.left.right.left = Shape('x')
show('shape', t.count)
`)
}

// TestMethodObjects looks at the objects that compiled constructors make:
// weak references, finalizers, dicts, copies.
func TestMethodObjects(t *testing.T) {
	kernelCompare(t, methodsPrelude+`
import copy, pickle
for i in range(3):
    for o in (make_square(2.0), make_rect(1.0, 2.0), make_circle(1.0), make_empty(), make_options(3), make_no_options(3), Counter(2), Tree(1), Filled(3)):
        d = getattr(o, '__dict__', None)
        print(type(o).__name__, sorted(d) if isinstance(o, Tree) else d, gc.is_tracked(o))
        print(fmt(copy.copy(o)), fmt(pickle.loads(pickle.dumps(o))))
        if not isinstance(o, Counter): o.extra = 5
        print(sorted(getattr(o, '__dict__', ())))
s = make_square(2.0)
s.b = 1; s.a = 2
print(list(s.__dict__), vars(make_square(1.0)))
r = weakref.ref(s)
print(r() is s)

# Finalizers of objects whose __init__ raises or not.
def init(self, side):
    super(Square, self).__init__('f')
    self.side = side
    if side > 1: raise ValueError(side)
old_init, Square.__init__ = Square.__init__, init
Square.__del__ = lambda self: log.append('del')
for x in (1.0, 2.0, 3.0):
    show('finalized', lambda: make_square(x))
del Square.__del__
Square.__init__ = old_init

def register(self, side):
    # The object is seen before the call of the class returns.
    log.append(self)
    self.side = side
    self.scale = 1.0
Square.__init__ = register
show('registered', lambda: make_square(4.0) is log[-1])
Square.__init__ = old_init
show('again', lambda: make_square(4.0))
`)
}
