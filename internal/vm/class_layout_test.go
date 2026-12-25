package vm

import (
	"fmt"
	"strings"
	"testing"
)

// TestClassesShareTheirLayout checks which classes have the layout of their base or
// of another class with the same static base.
func TestClassesShareTheirLayout(t *testing.T) {
	_, failure := marshalInterpreter(t, func(ts *ThreadState) {
		if PyRun_SimpleStringFlags(ts, []byte(`
import collections
class A: pass
class B: pass
class ASub(A): pass
class ASlot(A): __slots__ = 'x',
class ASlotSub(ASlot): pass
class NoDict: __slots__ = ()
class NoDict2: __slots__ = ()
class NoDictSub(NoDict): pass
class Weak: __slots__ = '__weakref__',
class Dict: __slots__ = '__dict__',
class Slot: __slots__ = 'x',
class Slot2: __slots__ = 'x',
class D(dict): pass
class D2(dict): pass
class E(Exception): pass
class E2(Exception): pass
class E3(ValueError): pass
class M(type): pass
class M2(type): pass
class P(collections.namedtuple('Q', 'x y')): pass
Q = P.__base__
R = collections.namedtuple('R', 'z')
class PSub(P): pass
class QBare(Q): __slots__ = ()
class T(tuple): pass
`), nil) != 0 {
			t.Fatal("the program raised")
		}
		of := func(name string) *layout {
			t.Helper()
			v := PyObject_GetAttrString(ts, PyImport_AddModule(ts, "__main__"), name)
			if v.IsNULL() {
				t.Fatalf("no class %s", name)
			}
			return asType(v).layout
		}
		for _, c := range []struct {
			a, b string
			want bool
		}{
			{"A", "B", true}, {"ASub", "A", true}, {"ASlot", "A", false}, {"ASlotSub", "ASlot", true},
			{"NoDict2", "NoDict", true}, {"NoDict", "A", false}, {"NoDictSub", "NoDict", false},
			{"Weak", "A", false}, {"Dict", "A", false}, {"Weak", "Dict", false}, {"Weak", "NoDict", false},
			{"Slot", "Slot2", false}, {"Slot", "NoDict", false}, {"D", "D2", true}, {"D", "A", false},
			{"E", "E2", true}, {"M", "M2", true}, {"M", "A", false}, {"PSub", "P", true}, {"QBare", "Q", true},
			{"P", "Q", false}, {"R", "Q", true}, {"T", "P", false}, {"T", "D", false},
		} {
			if got := of(c.a) == of(c.b); got != c.want {
				t.Errorf("%s has the layout of %s: %t, want %t", c.a, c.b, got, c.want)
			}
		}
		for key, l := range ts.interp.classLayouts {
			if l.dictOffset != key.dictOffset || l.weaklistOffset != key.weaklistOffset || l.nslots != 0 || l.bare != key.bare || l == key.base || l.host != nil {
				t.Errorf("the layout %+v is kept for %+v", *l, key)
			}
		}
	})
	if failure != "" {
		t.Error(failure)
	}
}

// TestLayoutsOfClassesRandom compares objects of random classes with and without
// __slots__, __dict__ and __weakref__ with CPython: their attributes and weak
// references, and which changes of a class and of its bases are allowed.
func TestLayoutsOfClassesRandom(t *testing.T) {
	for seed := range 8 {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			src := fmt.Sprintf("seed = %d\n", seed) + layoutsProgram
			checkSameAsCPython(t, src)
			if out, stderr, _ := runOrochi(src); !strings.HasSuffix(out, "end\n") {
				t.Errorf("the program did not reach its end:\n%s", stderr)
			}
		})
	}
}

const layoutsProgram = `
import collections, copy, random, weakref
r = random.Random(seed)
Point = collections.namedtuple('Point', 'x y')
static = [object, object, object, int, str, list, tuple, dict, set, Exception, OSError, type, collections.deque, collections.OrderedDict, Point]
args = {int: (3,), str: ('ab',), list: ([1],), tuple: ((1, 2),), dict: ({1: 2},), set: ({1},), type: ('made', (), {}), Point: (1, 2)}
classes = []

def make(k):
    bases = r.sample(classes[-9:], min(len(classes), r.choice((0, 1, 1, 1, 2))))
    if not bases or r.random() < .2: bases.append(r.choice(static))
    body = {}
    if r.random() < .6:
        body['__slots__'] = tuple(r.sample(['a', 'b', 'c', '__dict__', '__weakref__'], r.choice((0, 0, 1, 1, 2, 3))))
    if r.random() < .2: body['a'] = 'of the class'
    metas = [c for c in classes if issubclass(c, type)] + [type] * 5
    try: classes.append(r.choice(metas)('C%d' % k, tuple(bases), body))
    except (TypeError, ValueError) as e: print('make', type(e).__name__, str(e).partition('\n')[0])

def new(cls):
    if issubclass(cls, Point): return cls(1, 2)
    for c in cls.__mro__:
        if c in args: return cls(*args[c])
    return cls()

def tried(f, *a):
    try: v = f(*a)
    except Exception as e: return type(e).__name__ + ': ' + str(e)
    return v if type(v) in (int, str, bool, type(None), dict, list, tuple) else type(v).__name__

def own(o):
    d = getattr(o, '__dict__', None)
    return d if type(d) is dict else None

def check(cls):
    try: o = new(cls)
    except Exception as e:
        print(cls.__name__, type(e).__name__)
        return
    line = [cls.__name__, cls.__basicsize__, cls.__itemsize__, cls.__dictoffset__, cls.__weakrefoffset__, cls.__base__.__name__]
    for n in r.sample('abcd', 4):
        line += [n, tried(setattr, o, n, n * 2), tried(getattr, o, n)]
    line.append(tried(lambda: weakref.ref(o)() is o))
    if not isinstance(o, type): line.append(own(o))
    other = r.choice(classes)
    line += [other.__name__, tried(setattr, o, '__class__', other), type(o).__name__]
    line += [tried(getattr, o, n) for n in 'abcd']
    if not isinstance(o, type): line.append(own(o))
    line.append(tried(lambda: weakref.ref(o)() is o))
    n = r.choice('abcd')
    line += [tried(delattr, o, n), tried(getattr, o, n)]
    print(line)

for k in range(12): make(k)
for step in range(80):
    x = r.random()
    if x < .4: make(12 + step)
    elif x < .55:
        cls = r.choice(classes)
        print('bases', cls.__name__, tried(setattr, cls, '__bases__', tuple(r.sample(classes + [object], r.choice((1, 1, 2))))))
    for cls in r.sample(classes, 3): check(cls)
print('end')
`
