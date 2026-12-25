package vm

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// TestSlotsAreSharedWithTheBase checks which classes share the method suites of
// their base, and that an assignment to one of them leaves what others share as it
// is.
func TestSlotsAreSharedWithTheBase(t *testing.T) {
	_, failure := marshalInterpreter(t, func(ts *ThreadState) {
		run := func(src string) {
			t.Helper()
			if PyRun_SimpleStringFlags(ts, []byte(src), nil) != 0 {
				t.Fatalf("the program raised:\n%s", src)
			}
		}
		class := func(name string) *TypeObject {
			t.Helper()
			v := PyObject_GetAttrString(ts, PyImport_AddModule(ts, "__main__"), name)
			if v.IsNULL() {
				t.Fatalf("no class %s", name)
			}
			return asType(v)
		}
		shares := func(a, b string, want bool) {
			t.Helper()
			if got := class(a).TypeSlots == class(b).TypeSlots; got != want {
				t.Errorf("%s shares the suites of %s: %t, want %t", a, b, got, want)
			}
		}
		run(`
class Plain: x = 1
class Sub(Plain): y = 2
class Len:
    def __len__(self): return 1
class LenSub(Len):
    def __len__(self): return 2
class LenSubSub(LenSub): pass
class More(Len):
    def __bool__(self): return False
class Dict(dict): pass
class DictSub(Dict):
    def update(self): pass
class Mixed(Plain, Len): pass
class Meta(type): pass
class MetaSub(Meta): pass
class Meta2(type):
    def __len__(self): return 3
class WithMeta(metaclass=Meta2): pass
class Error(Exception): pass
class Set(Len):
    def __setitem__(self, k, v): pass
del Set.__setitem__
class SetSub(Set): pass
`)
		for _, name := range []string{"Plain", "Sub", "Error", "WithMeta"} {
			if class(name).TypeSlots != &emptyTypeSlots {
				t.Errorf("%s has suites of its own", name)
			}
		}
		// (A direct subclass of a static type can fill more slots than its base: the
		// __len__ of dict fills both mp_length and sq_length of a subclass.)
		shares("DictSub", "Dict", true)
		shares("MetaSub", "Meta", true)
		shares("LenSub", "Len", true)
		shares("LenSubSub", "Len", true)
		shares("More", "Len", false)
		shares("Mixed", "Len", true)
		shares("SetSub", "Set", true)
		shares("Set", "Len", false)
		dict := *PyDict_Type.pointers()

		// The base changes: the classes with a method of their own keep the slot.
		run("del Len.__len__")
		if class("Len").MpLength != nil || class("Mixed").MpLength != nil || class("LenSub").MpLength == nil || class("LenSubSub").MpLength == nil {
			t.Error("del Len.__len__ has reached the wrong classes")
		}
		shares("LenSubSub", "LenSub", true)
		// A subclass changes: the base keeps its slots.
		run("LenSubSub.__add__ = DictSub.__len__ = MetaSub.__add__ = lambda *a: 5")
		shares("DictSub", "Dict", false)
		shares("MetaSub", "Meta", false)
		if class("Meta").NbAdd != nil || isFunc(class("Dict").MpLength, slot_mp_length) || class("LenSubSub").NbAdd == nil || class("LenSub").NbAdd != nil || PyType_Type.NbAdd != nil || *PyDict_Type.pointers() != dict {
			t.Error("an assignment to a subclass has changed its base")
		}
		// A class without a slot gets one, and its subclass too.
		run("Plain.__getitem__ = lambda self, i: i\nassert Sub()[7] == 7 and Mixed()[8] == 8 and not hasattr(Error, '__getitem__')")
		if *emptyTypeSlots.pointers() != (slotPointers{}) || !emptyTypeSlots.shared {
			t.Error("the empty suites have been written to")
		}
	})
	if failure != "" {
		t.Error(failure)
	}
}

// TestSlotsOfUnfinishedClass uses a class that a program has although
// type.__new__ has raised before the class was ready: it was in its __class__ cell
// already. It has no slot at all.
func TestSlotsOfUnfinishedClass(t *testing.T) {
	src := `
import types
def unfinished(base, **ns):
    cell = types.CellType()
    try: type('C', (base,), {**ns, '__slots__': (), '__classcell__': cell, '__classdictcell__': 5})
    except TypeError as e: print(e)
    return cell.cell_contents
class Q: __slots__ = ()
class I(int): __slots__ = ()
class L(list): __slots__ = ()
for x, C in (Q(), unfinished(object)), (I(3), unfinished(int, __add__=int.__add__)), (L([1]), unfinished(list)):
    x.__class__ = C
    for f in (lambda: x + 1, lambda: 1 + x, lambda: -x, lambda: bool(x), lambda: 1 if x else 2, lambda: len(x),
              lambda: x[0], lambda: x[0:1], lambda: 1 in x, lambda: memoryview(x), lambda: x @ x, lambda: x()):
        try: print(f())
        except TypeError as e: print(e)
    def store(): x[0] = 1
    def delete(): del x[0]
    async def wait(): await x
    def awaited(): wait().send(None)
    for f in store, delete, awaited:
        try: print(f())
        except TypeError as e: print(e)
# The class as the base of another, whose metaclass has an MRO of its own.
class M(type):
    def mro(c): return order(c)
C = unfinished(object)
for order in lambda c: [c, object], lambda c: [c, C, object]:
    T = M('T', (C,), {'__len__': lambda s: 3})
    print([k.__name__ for k in T.__mro__])
    T.__add__ = lambda a, b: 'sum'
    try: print(T())
    except TypeError as e: print(e)
print('end')
`
	checkSameAsCPython(t, src)
	if out, stderr, _ := runOrochi(src); !strings.HasSuffix(out, "end\n") {
		t.Errorf("the program did not reach its end:\n%s", stderr)
	}
}

// TestSlotsAreWrittenThroughOwnSlots looks for assignments to a slot of the suites
// that do not go through OwnSlots: they would change every type that shares them.
func TestSlotsAreWrittenThroughOwnSlots(t *testing.T) {
	write := regexp.MustCompile(`[\w)\]]\.(Nb|Sq|Mp|Am|Bf)[A-Z]\w* (=|,.* =) `)
	n := 0
	err := filepath.WalkDir("..", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
			return err
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		n++
		for i, line := range strings.Split(string(src), "\n") {
			if write.MatchString(line) && !strings.Contains(line, "OwnSlots()") {
				t.Errorf("%s:%d writes a slot without OwnSlots: %s", path, i+1, strings.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil || n < 500 {
		t.Fatalf("%d files read: %v", n, err)
	}
}

// slotClassesWorkload makes classes with static bases, gives them special methods
// and takes them away again.
const slotClassesWorkload = `
import collections, decimal
bases = (object, int, str, list, dict, tuple, set, type, Exception, collections.deque, collections.OrderedDict, decimal.Decimal)
for n in range(20):
    for base in bases:
        class C(base): pass
        class D(C): pass
        class E(C):
            def __getitem__(self, i): return ('E', i)
        length = '__len__' in dir(base)
        for cls in C, D:
            C.__getitem__ = lambda self, i: ('C', i)
            C.__matmul__ = lambda self, other: 'matmul'
            assert cls.__getitem__(None, 1) == ('C', 1)
            if base is not type and base is not decimal.Decimal:
                assert cls()[n] == ('C', n) and cls() @ 1 == 'matmul' and E()[n] == ('E', n)
            del C.__getitem__, C.__matmul__
            assert not hasattr(cls, '__matmul__') and ('__len__' in dir(cls)) == length
        assert E.__getitem__(None, 2) == ('E', 2)
assert [1, 2][0] == 1 and {1: 2}[1] == 2 and len('abc') == 3 and not hasattr(int, '__matmul__')
`

// TestSlotsOfStaticTypesInParallel checks that classes that share the suites of the
// static types do not write to them, also not when several interpreters make such
// classes at once.
func TestSlotsOfStaticTypesInParallel(t *testing.T) {
	initStaticTypes()
	describe := func() map[*TypeObject]string {
		all := map[*TypeObject]string{}
		for _, typ := range staticDictTypes {
			all[typ] = fmt.Sprintf("%p %x %t", typ.TypeSlots, *typ.pointers(), typ.TypeSlots.shared)
			if !typ.TypeSlots.shared {
				t.Errorf("the suites of %s are not shared", typ.TpName)
			}
		}
		return all
	}
	before := describe()
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := runIsolatedProgram(slotClassesWorkload); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	for typ, now := range describe() {
		if now != before[typ] {
			t.Errorf("the suites of %s have changed from %s to %s", typ.TpName, before[typ], now)
		}
	}
}

// TestSlotsInsidePyTypeReady compares objects of a class that PyType_Ready has not
// ended with CPython: the __eq__ of a key of its dict, which looks for __eq__ and
// __hash__ there, uses the class or raises.
func TestSlotsInsidePyTypeReady(t *testing.T) {
	checkSameAsCPython(t, `
import types
class I(int): __slots__ = ()
class L(list): __slots__ = ()
class T(tuple): __slots__ = ()
def tried(f, *a):
    try: return f(*a)
    except Exception as e: return type(e).__name__, str(e)
def use(C, x):
    print(tried(setattr, x, '__class__', C), type(x).__name__)
    for f in (len, abs, int, list, bytes, lambda x: x * 2, lambda x: 'a' * x, lambda x: x[0], lambda x: 1 in x, lambda x: x + 1, lambda x: x @ 1):
        print(tried(f, x))
    C.__matmul__ = lambda self, other: 'matmul'
    print(tried(lambda: x @ 1))
for name in '__eq__', '__hash__':
    for raises in False, True:
        for make in lambda: I(3), lambda: L([1, 2]), lambda: T((1, 2)):
            cell = types.CellType()
            seen = []
            class Key(str):
                def __hash__(self): return hash(name)
                def __eq__(self, other):
                    if not seen and other == name:
                        try: C = cell.cell_contents
                        except ValueError: return False
                        seen.append(C)
                        if raises: raise KeyError(name)
                        use(C, make())
                    return False
            print(name, raises, tried(lambda: type('C', type(make()).__bases__, {'__slots__': (), '__classcell__': cell, Key('k'): 1}).__name__))
            use(seen[0], make())
`)
}

// TestSlotsOfClassesRandom compares what operators do with objects of random
// classes with CPython, while special methods are assigned, replaced and deleted,
// bases are replaced and objects change their class.
func TestSlotsOfClassesRandom(t *testing.T) {
	for seed := range 12 {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			src := fmt.Sprintf("seed = %d\n", seed) + slotsProgram
			checkSameAsCPython(t, src)
			if out, stderr, _ := runOrochi(src); !strings.HasSuffix(out, "end\n") {
				t.Errorf("the program did not reach its end:\n%s", stderr)
			}
		})
	}
}

const slotsProgram = `
import collections, itertools, operator, random, re
r = random.Random(seed)
binary = 'add sub mul matmul truediv floordiv mod divmod pow lshift rshift and or xor'.split()
names = ['__%s__' % n for n in binary] + ['__r%s__' % n for n in binary] + ['__i%s__' % n for n in binary if n != 'divmod']
names += ('__len__ __bool__ __getitem__ __setitem__ __delitem__ __contains__ __neg__ __pos__ __abs__ __invert__ __int__ '
          '__float__ __index__ __await__ __aiter__ __anext__ __buffer__ __release_buffer__ __iter__ __next__ __call__ '
          '__hash__ __eq__ __str__').split() * 2
results = {'__len__': 2, '__bool__': False, '__contains__': True, '__int__': 4, '__float__': 2.5, '__index__': 1,
           '__setitem__': None, '__delitem__': None, '__hash__': 11, '__eq__': True, '__str__': 'str'}

def method(tag, name):
    if name == '__next__': # every iteration ends
        rest = [1, 2, 3]
        def next(self): return rest.pop() if rest else iter(()).__next__()
        return next
    if name == '__getitem__':
        return lambda self, i: '%s: %s' % (tag, i) if i != 3 else ()[i]
    if name == '__buffer__':
        return lambda self, flags: memoryview(b'xyz')
    if name in ('__await__', '__iter__', '__aiter__') and r.random() < .7:
        return lambda self: iter(())
    if name in results and r.random() < .8:
        value = results[name]
        return lambda self, *a: value
    if r.random() < .1:
        return lambda self, *a: NotImplemented
    return lambda self, *a: '%s of %s' % (name, tag)

# Methods of built-in types: slot wrappers, which can give a class the slot itself.
wrappers = [(c, n) for c in (int, float, str, bytes, list, tuple, dict, set, collections.deque) for n in names if n in vars(c)]

def value(tag, name):
    x = r.random()
    if name in ('__getitem__', '__next__') and x > .78: x = 0
    if x < .7: return method(tag, name)
    if x < .76: return None
    if x < .78: return 5
    if x < .8: return staticmethod(lambda *a: 'static')
    if x < .82: return classmethod(lambda cls, *a: 'class method')
    if x < .84: return property(lambda self: lambda *a: 'property')
    same = [getattr(c, n) for c, n in wrappers if n == name]
    if same and x < .97: return r.choice(same)
    return getattr(*r.choice(wrappers))

def shown(v):
    if isinstance(v, (tuple, list)) and type(v) in (tuple, list): return [shown(x) for x in v]
    if type(v) in (int, float, str, bytes, bool, type(None), type(NotImplemented)): return re.sub('0x[0-9a-fA-F]+', '0x', repr(v))
    return type(v).__name__

def tried(f, *a):
    try: return shown(f(*a))
    except Exception as e: return type(e).__name__ + ': ' + re.sub(r'0x[0-9a-fA-F]+', '0x', str(e))

def awaited(x):
    async def f(): return await x
    c = f()
    try: c.send(None)
    except StopIteration as e: return e.value
    finally: c.close()
    return 'waits'

def setitem(x): x[0] = 1
def delitem(x): del x[0]
unary = [len, bool, int, float, operator.index, operator.neg, operator.pos, abs, operator.inv, lambda x: x[0], lambda x: x['k'], lambda x: x[0:1],
         setitem, delitem, lambda x: 0 in x, lambda x: 'k' in x, lambda x: bytes(memoryview(x)), awaited, aiter, anext, lambda x: x(), lambda x: hash(x) == 11, str, iter, next, lambda x: list(itertools.islice(x, 5)),
         lambda x: pow(x, 2, 3), lambda x: pow(2, x, 3), lambda x: pow(2, 3, x)]
pairs = [operator.add, operator.sub, operator.mul, operator.matmul, operator.truediv, operator.floordiv, operator.mod, divmod, operator.pow,
         operator.lshift, operator.rshift, operator.and_, operator.or_, operator.xor, operator.eq]
pairs += [operator.iadd, operator.isub, operator.imul, operator.imatmul, operator.itruediv, operator.ifloordiv, operator.imod, operator.ipow,
          operator.ilshift, operator.irshift, operator.iand, operator.ior, operator.ixor, operator.concat, operator.iconcat]

args = {int: (3,), float: (1.5,), str: ('ab',), bytes: (b'ab',), list: ([1, 2],), tuple: ((1, 2),), dict: ({0: 1},), set: ({0, 1},), collections.deque: ([1, 2],)}
def new(cls):
    if isinstance(cls, type) and issubclass(cls, type): return cls('made', (), {})
    for c in cls.__mro__:
        if c in args: return cls(*args[c])
    return cls()

class Meta(type): pass
class Meta2(Meta):
    def __len__(cls): return 9
    def __or__(cls, other): return 'or of the metaclass'
metas = [type, type, type, Meta, Meta2]
classes = []

def make(k):
    bases = r.sample(classes[-6:], min(len(classes), r.choice((0, 1, 1, 1, 2)))) if classes else []
    if r.random() < .4: bases.append(r.choice([object, int, float, str, bytes, list, tuple, dict, set, collections.deque]))
    body = {n: value('C%d' % k, n) for n in r.sample(names, r.choice((0, 0, 1, 2, 5)))}
    if r.random() < .1: body['__slots__'] = ()
    try: classes.append(r.choice(metas)('C%d' % k, tuple(bases), body))
    except TypeError as e: print('make', type(e).__name__, str(e).partition('\n')[0])

def check(cls):
    line = [cls.__name__]
    try: new(cls)
    except Exception as e:
        print(line, tried(new, cls))
        return
    for f in unary: line.append(tried(lambda: f(new(cls))))
    other = r.choice(classes)
    for f in pairs:
        line.append(tried(lambda: f(new(cls), 1)))
        line.append(tried(lambda: f(1, new(cls))))
        line.append(tried(lambda: f(new(cls), new(other))))
    line += [tried(len, cls), tried(lambda: cls | int), tried(lambda: cls[0])]
    print(line)

for k in range(8): make(k)
for step in range(60):
    x = r.random()
    if x < .1: make(8 + step)
    cls = r.choice(classes)
    name = r.choice(names)
    own = [n for n in names if n in vars(cls)]
    if x < .5: print(step, 'set', cls.__name__, name, tried(setattr, cls, name, value('new %d' % step, name)))
    elif x < .75 and own:
        name = r.choice(own)
        print(step, 'delete', cls.__name__, name, tried(delattr, cls, name))
    elif x < .85: print(step, 'bases', cls.__name__, tried(setattr, cls, '__bases__', tuple(r.sample(classes, r.choice((1, 1, 2))))))
    elif x < .9:
        o = r.choice(classes)
        print(step, 'class', tried(lambda: setattr(new(cls), '__class__', o)))
    elif x < .95: print(step, 'metaclass', name, tried(setattr, r.choice((Meta, Meta2)), name, value('Meta', name)))
    for c in {cls: 0, r.choice(classes): 0}: check(c)
print([c.__name__ for c in classes], [[b.__name__ for b in c.__mro__] for c in classes])
print('end')
`
