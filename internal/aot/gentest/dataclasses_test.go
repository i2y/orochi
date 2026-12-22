package gentest_test

import (
	"testing"

	"github.com/i2y/orochi/internal/aot/gentest"
)

// dataPrelude calls the functions of the module datas.
const dataPrelude = `
import gc, sys, traceback, weakref
import datas
from datas import *

log = []

def fmt(v):
    if isinstance(v, list): return '[' + ', '.join(map(fmt, v)) + ']'
    if hasattr(v, '__dict__'): return f'{type(v).__qualname__} {v!r} {list(v.__dict__.items())}'
    return type(v).__name__ + ' ' + repr(v)

def show(name, call):
    try:
        r = fmt(call())
    except RecursionError:
        r = 'raises RecursionError'
    except Exception as e:
        r = 'raises ' + ''.join(traceback.format_exception(e))
    print(name, r, log)
    log.clear()

# The interpreter makes the objects of these classes.
def frozen(x): return Frozen(x).x
def listed(x): return len(Listed(x).items) + Listed(x).x
def posted(x): return Posted(x).x + Posted(x, 5).x

def all_calls():
    for x, y in [(1.0, 2.0), (1, 'a'), (None, [1]), (float('inf'), -0.0), (2**70, True)]:
        show('point', lambda: point(x, y))
        show('point_default', lambda: point_default(x))
        show('point_keywords', lambda: point_keywords(x))
        show('quiet', lambda: quiet(x))
        show('caught', lambda: caught(x))
    for i in (0, 1, -7, 2**70, 2.5, 'a'):
        show('order', lambda: order(i, 1.5))
        show('order_keywords', lambda: order_keywords(i))
        show('express', lambda: express(i))
        show('loose', lambda: loose(i if i != 2**70 else 9))
        show('many', lambda: many(i if i != 2**70 else 9))
        show('frozen', lambda: frozen(i))
        show('listed', lambda: listed(i))
        show('posted', lambda: posted(i))
    show('empty', empty)
    show('deep_points', lambda: deep_points(100))
    a, b = point(1.0, 2.0), point(1.0, 2.0)
    print(a == b, a is b, vars(a) is vars(b), order_keywords(1) < order_keywords(2))
    a.z = 1; del b.x
    print(vars(a), vars(b), vars(point(3.0, 4.0)))
`

// TestDataClasses calls data classes in compiled code.
func TestDataClasses(t *testing.T) {
	prog := dataPrelude + "all_calls(); all_calls()\n"
	want, c := kernelCompare(t, prog)
	for _, n := range forced {
		compareMixed(t, prog, want, n)
	}
	mods, reports := pickCorpus(t)
	for i, m := range mods {
		if m.Name != gentest.DataModule {
			continue
		}
		for _, fn := range reports[i].Accepted() {
			if c.entries[funcIndex(m.Name+"."+fn.QualName)] == 0 {
				t.Errorf("the compiled code of %s did not run", fn.QualName)
			}
		}
	}
}

// TestDataClassChanges changes the classes and what dataclass made for them
// while compiled code calls them.
func TestDataClassChanges(t *testing.T) {
	kernelCompare(t, dataPrelude+`
def few():
    show('point', lambda: point(1.0, 2.0))
    show('point_default', lambda: point_default(1.0))
    show('point_keywords', lambda: point_keywords(1.0))
    show('quiet', lambda: quiet(3.0))
    show('order', lambda: order(3, 1.5))
    show('empty', empty)
def swap(cls, name, v):
    print('--', cls.__name__, name)
    old = cls.__dict__.get(name, few)
    setattr(cls, name, v)
    few(); few()
    if old is few: delattr(cls, name)
    else: setattr(cls, name, old)
    few()
few()
def init(self, x, y=9.0): self.x = y; self.y = x; log.append('init')
def turned(self, y, x=9.0): self.y = y; self.x = x
def less(self, x, y=9.0): self.x = x
def more(self, x, y=9.0): self.x = x; self.y = y; self.z = 3
def same(self, x, y=9.0): self.x = x; self.y = y
def other(this, x, y=9.0): this.x = x; this.y = y
def result(self, x, y=9.0): self.x = x; self.y = y; return 1
def keyword(self, x, *, y=9.0): self.x = x; self.y = y
def rest(self, x, y=9.0, *args): self.x = x; self.y = y
def both(self, x, y=9.0): self.x = x; self.y = x
def generator(self, x, y=9.0): self.x = x; self.y = y; yield
for f in (init, turned, less, more, same, other, result, keyword, rest, both, generator, None, object.__init__, staticmethod(same)):
    swap(Point, '__init__', f)
class Data:
    def __set__(self, o, v): log.append(v)
    def __get__(self, o, cls): return 7.0
class Get:
    def __get__(self, o, cls): return 8.0
swap(Point, 'x', Data()); swap(Point, 'x', Get()); swap(Point, 'x', 5.0); swap(Point, 'x', property(lambda self: 6.0)); swap(Point, 'y', 1)
swap(Point, '__setattr__', lambda self, name, v: log.append(name) or object.__setattr__(self, name, v))
swap(Point, '__del__', lambda self: None)
swap(Point, '__getattr__', lambda self, name: 1.0)
swap(Quiet, '__init__', same)
swap(Empty, '__init__', lambda self: log.append('empty'))
f = Point.__init__
print(f.__defaults__)
f.__defaults__ = (0.25,); few()
f.__defaults__ = (1.5, 0.25); few()
f.__defaults__ = (4, 1.5, 0.25); few()
f.__defaults__ = (5, 4, 1.5, 0.25); few()
f.__defaults__ = None; few()
f.__defaults__ = (0.5,); few()
code = f.__code__
f.__code__ = turned.__code__; few()
f.__code__ = code; few()
f.__kwdefaults__ = {'y': 3.0}; few()

# The lines of __init__ are seen by who asks for them.
mon = sys.monitoring
mon.use_tool_id(3, 'tool')
mon.register_callback(3, mon.events.LINE, lambda code, line: log.append((code.co_name, line)))
mon.set_local_events(3, code, mon.events.LINE)
few()
mon.set_local_events(3, code, 0)
few()
mon.free_tool_id(3)
def tracer(frame, event, arg):
    log.append((frame.f_code.co_name, event))
    return tracer
def traced(call):
    sys.settrace(tracer)
    try: return call()
    finally: sys.settrace(None)
show('traced', lambda: traced(lambda: point_default(1.0)))
few()

# The names of the module.
point_class = datas.Point
datas.Point = Quiet; few()
datas.Point = lambda x, y=2.0: (x, y); few()
del datas.Point; few()
datas.Point = point_class; few()
# Many attributes, and objects that live on.
for i in range(40): setattr(Point, f'a{i}', i)
few()
p = point(1.0, 2.0)
r = weakref.ref(p)
print(r() is p, sys.getsizeof(p) == sys.getsizeof(Point(1.0, 2.0)))
del p; gc.collect(); print(r())
class Sub(Point):
    pass
p = point(1.0, 2.0); p.__class__ = Sub; print(p); few()
swap(Point, '__new__', lambda cls, *args: log.append('new') or object.__new__(cls))
`)
}

// TestDataClassRecursion makes objects of data classes at the end of the
// recursion: the __init__ that runs without a frame counts.
func TestDataClassRecursion(t *testing.T) {
	kernelCompare(t, dataPrelude+`
def deepest(below):
    low, high = 1, below
    while low < high:
        n = (low + high) // 2
        try: deep_points(n)
        except RecursionError as e: high = n
        else: low = n + 1
    return low
for limit in (200, 1000, 5000):
    sys.setrecursionlimit(limit)
    print(limit, deepest(limit + 10), [deepest(limit + 10)], sorted([1], key=lambda x: print(deepest(limit + 10))))
`)
}
