package gentest_test

import (
	"testing"

	"github.com/i2y/orochi/internal/aot/gentest"
)

// gettersPrelude makes the objects of TestGetters.
const gettersPrelude = `
import struct, sys, traceback
import getters
from getters import *

log = []

def show(name, call):
    try:
        r = call()
        r = 'f' + struct.pack('<d', r).hex() if type(r) is float else type(r).__name__ + ' ' + (repr(r) if type(r) in (int, str, float, bool) else '')
    except RecursionError as e:
        r = 'raises RecursionError ' + str(e)
    except Exception as e:
        r = 'raises ' + ''.join(traceback.format_exception(e))
    print(name, r, log)
    log.clear()

# Classes that the compiler does not know.
class Own(Base):
    @property
    def twice(self): log.append('twice'); return -self.v
    @property
    def size(self): log.append('size'); return 'size'
class Plain(Base):
    twice = 7
    size = checked = 2.5
class Shadow(Base):
    # A property goes before the attribute of the object.
    def __init__(self, v): super().__init__(v); self.__dict__.update(twice='own', size='own', checked='own')
class Late(Base):
    def __getattr__(self, name): log.append(name); return 77
class Hooked(Base):
    def __getattribute__(self, name): log.append(name); return object.__getattribute__(self, name)
class Method(Base):
    def twice(self): return 1
    def size(self): return 2
class Descr(Base):
    class D:
        def __get__(self, o, t): log.append('get'); return 3
        def __set__(self, o, v): log.append(v)
    twice = size = checked = D()
class Slots(Derived):
    __slots__ = ('twice',)
class Duck:
    v, other, twice, size, checked, chain, ratio, deep, text, settable = 1, None, 2, 3, 4, 5, 6.0, 7, '8', 9
class Empty: pass

def objects():
    for cls in (Base, Derived, Own, Plain, Shadow, Late, Hooked, Method, Descr, Slots):
        for v in (3, -4, 0, 2**62, 2**70, 1.5, 'x'):
            yield cls(v)
    yield Base(1, Base(2)); yield Base(1, Derived(2)); yield Base(1, Own(2)); yield Base(1, 5)
    b = Base(1); del b.v; yield b
    yield Duck(); yield Empty(); yield None; yield 5

names = (twice, size, ratio, chain, text, settable, in_place, tried, of_other)
def all_calls():
    for o in objects():
        for f in names:
            show(f.__name__, lambda: f(o))
        show('reader', lambda: reader(o, 1))
        show('in_loop', lambda: in_loop(o, 5))
        show('over', lambda: over([o, Base(1), Derived(2), o]))
`

// TestGetters reads properties in compiled code: of the classes that it expects
// and of others.
func TestGetters(t *testing.T) {
	prog := gettersPrelude + `
for i in range(2):
    all_calls()
    show('deep', lambda: deep(Base(30)))
    show('in_loop', lambda: in_loop(Base(1), 300))
`
	want, c := kernelCompare(t, prog)
	for _, n := range forced {
		compareMixed(t, prog, want, n)
	}
	mods, reports := pickCorpus(t)
	for i, m := range mods {
		if m.Name != gentest.GettersModule {
			continue
		}
		for _, fn := range reports[i].Accepted() {
			if name := fn.QualName; c.entries[funcIndex(m.Name+"."+name)] == 0 {
				t.Errorf("the compiled code of %s did not run", name)
			}
		}
	}
}

// TestGetterChanges replaces properties and their getters while they are in use,
// also while one runs.
func TestGetterChanges(t *testing.T) {
	kernelCompare(t, gettersPrelude+`
def few():
    for o in (Base(3), Derived(4), Base(-1)):
        for f in names: show(f.__name__, lambda: f(o))
        show('in_loop', lambda: in_loop(o, 5))
few(); few()
get = lambda self: log.append('new') or 5
p = Base.__dict__['twice']
for v in (property(get), property(), property(None, get), 5, get, staticmethod(get), classmethod(get), property(Derived.size.fget), property(len), property(Base.size.fget, get)):
    print('--', type(v).__name__)
    Base.twice = v
    few(); few()
    Base.twice = p
    few()
print('-- again')
fget = p.fget
p.__init__(get); few(); few()
p.__init__(Base.size.fget); few(); few()
p.__init__(None); few()
p.__init__(fget); few()
print('-- code')
code = fget.__code__
fget.__code__ = Base.size.fget.__code__; few()
fget.__code__ = code; few()
print('-- deleted')
del Base.twice; few(); Base.twice = p; few()
del Derived.size; few()

# A getter that replaces itself, or the class of the object, while it runs.
class V(int):
    def __mul__(self, k): what(self); return 6
def swap(v): log.append('swap'); Base.twice = 5
def become(v): log.append('become'); o.__class__ = Duck2
def fail(v): 1 / 0
class Duck2(Base):
    twice = size = checked = 1
def frames(v):
    f = sys._getframe(1)
    seen = []
    while f: seen.append((f.f_code.co_name, f.f_lineno, sorted(f.f_locals) if f.f_code.co_name != '<module>' else 0)); f = f.f_back
    log.append(seen)
for what in (swap, become, fail, frames):
    for f in (twice, chain, reader, in_loop, tried):
        for _ in range(3):
            o = Base(V(2))
            show(f.__name__, lambda: f(o, 3) if f in (reader, in_loop) else f(o))
            Base.twice = p
`)
}

// TestGetterRecursion lets a getter read itself up to the limit of the Python
// calls: it has to be the same depth. Not up to that of the C recursion: how much
// of it the interpreter needs depends on what the cache of its instruction holds.
func TestGetterRecursion(t *testing.T) {
	kernelCompare(t, gettersPrelude+`
def deepest(below):
    low, high, why = 1, below, None
    while low < high:
        n = (low + high) // 2
        try: deep(Base(n))
        except RecursionError as e: high, why = n, str(e)
        else: low = n + 1
    return low, why
def inside(k, call):
    return call() if k == 0 else inside(k - 1, call)
for limit, below in [(300, 1000), (1000, 3000)]:
    sys.setrecursionlimit(limit)
    print(limit, deepest(below))
    print(limit, inside(150, lambda: deepest(below)))
    print(limit, sorted([0], key=lambda x: print(deepest(below))))
`)
}
