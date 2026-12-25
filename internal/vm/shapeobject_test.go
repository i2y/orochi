//go:build darwin || linux

package vm

import (
	"testing"

	"github.com/i2y/orochi/internal/bytecode"
)

// The programs of this file exercise the Python-visible semantics of
// shape-stored instance attributes. They are differential rather than
// white-box tests: shape storage must be invisible except in speed.

const shapeTestPrelude = `
def show(label, fn):
    try:
        print(label, fn())
    except Exception as e:
        print(label, type(e).__name__, str(e))
`

func TestShapeAttributesAndOrder(t *testing.T) {
	checkSameAsCPython(t, shapeTestPrelude+`
class C:
    pass

a = C()
b = C()
for i in range(40):
    setattr(a, 'a' + str(i), i)
print('many-first-last', a.a0, a.a17, a.a39)
print('many-order', list(a.__dict__.keys())[:4], list(a.__dict__.keys())[-4:], len(a.__dict__))
b.a39 = 390
b.a0 = 300
print('shared-independent', list(b.__dict__.items()), 'a0' in b.__dict__, a.a0)

c = C()
c.x = 1
c.y = 2
c.z = 3
del c.y
print('delete-order', list(c.__dict__.items()))
c.y = 4
print('reinsert-order', list(c.__dict__.items()))
show('delete-missing', lambda: c.__delattr__('missing'))
print('after-error-order', list(c.__dict__.items()))

d = C()
d.x = 1
d.y = 2
v = vars(d)
print('vars-same', v is d.__dict__, v is vars(d))
v['z'] = 3
print('vars-mutate', d.z, list(d.__dict__.items()))
del v['x']
show('vars-delete-read', lambda: d.x)
print('vars-delete-order', list(d.__dict__.items()))
`)
}

func TestShapeDictAccessAndReplacement(t *testing.T) {
	checkSameAsCPython(t, shapeTestPrelude+`
class C:
    pass

c = C()
c.x = 1
c.y = 2
d = c.__dict__
print('materialize', d, list(d.items()))
d['x'] = 10
d['w'] = 3
print('dict-mutated', c.x, c.w, list(c.__dict__.items()))

c.__dict__ = {'r': 5}
show('replaced-old', lambda: c.x)
print('replaced-new', c.r, list(c.__dict__.items()))
c.z = 6
print('after-replacement-store', list(c.__dict__.items()))
show('replace-non-dict', lambda: setattr(c, '__dict__', []))
show('delete-dict', lambda: delattr(c, '__dict__'))
print('after-delete-dict', list(c.__dict__.items()))

odd = C()
odd.__dict__ = {1: 'one', 'x': 2}
print('non-string-keys', odd.x, odd.__dict__[1], list(odd.__dict__.items()))
`)
}

func TestShapeSlotsAndDescriptors(t *testing.T) {
	checkSameAsCPython(t, shapeTestPrelude+`
class S:
    __slots__ = ('x', 'y')

s = S()
s.x = 1
print('slot', s.x)
show('slot-no-dict-store', lambda: setattr(s, 'z', 2))
show('slot-no-dict-read', lambda: s.__dict__)
del s.x
show('slot-delete-read', lambda: s.x)

class SD:
    __slots__ = ('x', '__dict__')

sd = SD()
sd.x = 'slot'
sd.other = 'shape'
print('slot-and-dict', sd.x, sd.other, list(sd.__dict__.items()))
sd.__dict__['x'] = 'dict'
print('slot-beats-dict', sd.x, sd.__dict__['x'])

class NonData:
    def __get__(self, obj, owner):
        return 'nondata'

class Data:
    def __get__(self, obj, owner):
        return 'data-get'
    def __set__(self, obj, value):
        obj.__dict__['stored'] = value
    def __delete__(self, obj):
        obj.__dict__['deleted'] = True

class D:
    nd = NonData()
    data = Data()

d = D()
print('nondatainitial', d.nd)
d.nd = 'instance'
print('nondata-shadowed', d.nd, list(d.__dict__.items()))
d.__dict__['data'] = 'hidden'
print('data-wins-read', d.data)
d.data = 'through-setter'
print('data-wins-store', d.__dict__['stored'], d.__dict__['data'])
del d.data
print('data-wins-delete', d.__dict__['deleted'])
`)
}

func TestShapeOverridesAndClassShadowing(t *testing.T) {
	checkSameAsCPython(t, shapeTestPrelude+`
class GA:
    def __getattr__(self, name):
        return 'fallback-' + name

g = GA()
g.real = 1
print('getattr', g.real, g.missing)

class GA2:
    def __getattribute__(self, name):
        if name == 'x':
            return 'intercepted'
        return object.__getattribute__(self, name)

g2 = GA2()
g2.x = 1
print('getattribute', g2.x, object.__getattribute__(g2, 'x'))

class SA:
    def __setattr__(self, name, value):
        if name == 'blocked':
            raise RuntimeError('blocked')
        object.__setattr__(self, name, value * 2)

sa = SA()
sa.x = 3
print('setattr', sa.x, sa.__dict__['x'])
show('setattr-override', lambda: setattr(sa, 'blocked', 1))

class Shadow:
    x = 'class'

h = Shadow()
print('class-initial', h.x)
h.x = 'instance'
print('shadowed', h.x, Shadow.x, list(h.__dict__.items()))
del h.x
print('unshadowed', h.x)
Shadow.x = 'changed'
print('class-changed', h.x)
del Shadow.x
show('class-deleted', lambda: h.x)
`)
}

// TestShapeStorageSharedKeysMaxSize checks that shape storage holds at most
// SHARED_KEYS_MAX_SIZE attributes of an instance: the next one gives it a
// real dict with every attribute in order, as CPython's full shared keys do.
func TestShapeStorageSharedKeysMaxSize(t *testing.T) {
	ts := newInitializedThreadState(t)
	run := func(src string) {
		t.Helper()
		if PyRun_SimpleStringFlags(ts, []byte(src), nil) != 0 {
			t.Fatalf("%q failed", src)
		}
	}
	get := func(name string) Value {
		t.Helper()
		v := PyObject_GetAttrString(ts, PyImport_AddModule(ts, "__main__"), name)
		if v.IsNULL() {
			t.Fatalf("no %s", name)
		}
		return v
	}
	run("class C:\n    pass\nc = C()\nfor i in range(30):\n    setattr(c, 'a%d' % i, i)\n")
	ext, ok := instanceShapeStorage(get("c"))
	if !ok || ext.shape.count != SHARED_KEYS_MAX_SIZE {
		t.Fatalf("after %d attributes: shape storage %v", SHARED_KEYS_MAX_SIZE, ok)
	}
	run("c.a30 = 30\n")
	if _, ok := instanceShapeStorage(get("c")); ok {
		t.Fatal("shape storage after the attribute past the limit")
	}
	run("assert list(vars(c).items()) == [('a%d' % i, i) for i in range(31)], vars(c)\n" +
		"c.a0 = 'x'\nassert c.a0 == 'x' and c.a30 == 30\n")
}

// TestInstanceDictHintCachesSameAsCPython warms the dict-hint caches of
// loads, method loads and stores (CPython's LOAD_ATTR_WITH_HINT and
// STORE_ATTR_WITH_HINT) on instances with real dicts, then changes what
// their guards cover: the entry's value, its deletion, a resize of the dict,
// a new __dict__, a descriptor added to the class, shadowing, other types at
// the same site, a key that is not a str, and an uninterned name.
func TestInstanceDictHintCachesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, shapeTestPrelude+`
class C:
    pass

def reads(o):
    return [o.a0, o.a29, o.a30, o.a39]

w = C()
for i in range(40):
    setattr(w, 'a%d' % i, i)
for _ in range(5):
    r = reads(w)
print('wide', r, list(w.__dict__)[:3], list(w.__dict__)[-3:], len(vars(w)))
print('hasattr', hasattr(w, 'a35'), hasattr(w, 'b'))
del w.a30
show('deleted', lambda: reads(w))
w.a30 = 'back'
print('readded', reads(w), list(w.__dict__)[-1])

class D:
    k = 'class-k'
    def m(self):
        return 'method'

def get_x(o):
    return o.x
def get_k(o):
    return o.k
def set_x(o, v):
    o.x = v
def call_cb(o):
    return o.cb()

d = D()
d.__dict__.update(x=1, k='inst-k', cb=lambda: 'cb')
for _ in range(5):
    r = (get_x(d), get_k(d), call_cb(d), d.m())
print('dict-backed', r)
for i in range(5):
    set_x(d, i)
print('stored', get_x(d), d.__dict__['x'])
d.__dict__['x'] = 'via-dict'
print('replaced', get_x(d))
del d.__dict__['k']
print('k-deleted', get_k(d))
del d.x
show('x-deleted', lambda: get_x(d))
set_x(d, 'set-again')
print('x-set-again', get_x(d), list(d.__dict__))
for i in range(100):
    d.__dict__['z%d' % i] = i
print('resized', get_x(d), get_k(d))
for i in range(100):
    del d.__dict__['z%d' % i]
print('shrunk', get_x(d), list(d.__dict__))
d.__dict__ = {'x': 'new-dict', 'cb': lambda: 'cb2'}
print('new-dict', get_x(d), call_cb(d))
set_x(d, 'stored-new')
print('store-new-dict', list(d.__dict__.items())[:1])
D.x = property(lambda self: 'property', lambda self, v: print('setter', v))
print('property', get_x(d))
set_x(d, 'through-setter')
del D.x
print('property-removed', get_x(d))
D.y = 'class-y'
def set_y(o, v):
    o.y = v
for i in range(3):
    set_y(d, i)
print('store-shadow', d.y, D.y)

class E:
    pass
e = E()
e.__dict__.update(x='e')
f = C()
f.x = 'f'
for _ in range(3):
    r = [get_x(o) for o in (d, e, f)]
print('poly', r)
for o in (d, e, f):
    set_x(o, 'p')
print('poly-store', [get_x(o) for o in (d, e, f)])
e.__dict__[1] = 'one'
print('general-keys', get_x(e))
set_x(e, 'general-store')
print('general-store', get_x(e), list(e.__dict__.items()))
name = ''.join(['x'])
e2 = E()
e2.__dict__[name] = 'uninterned'
print('uninterned', get_x(e2))
set_x(e2, 'u2')
print('uninterned-store', get_x(e2), list(e2.__dict__.items()))
`)
}

// TestMethodWithDictCachesSameAsCPython checks the method and class
// attribute loads from instances whose attributes are in a real dict
// (cacheAttrMethodWithDict and cacheAttrClassWithDict, CPython's
// LOAD_ATTR_METHOD_WITH_VALUES and LOAD_ATTR_NONDESCRIPTOR_WITH_VALUES):
// cached while the dict has no entry of the name, then shadowed through the
// instance, its __dict__, vars() and an assigned dict, unshadowed, with
// tables of other keys, uninterned names, more than SHARED_KEYS_MAX_SIZE
// attributes, deepcopy, and sites that see shape storage and dicts.
func TestMethodWithDictCachesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, shapeTestPrelude+`
import copy

class D:
    k = 'class-k'
    def m(self):
        return 'method'
    def n(self, a, b=2):
        return ('n', a, b)

def dict_backed(**kw):
    o = D()
    o.__dict__.update(kw)
    return o

def call_m(o):
    return o.m()
def call_n(o):
    return o.n(1)
def get_k(o):
    return o.k
def get_m(o):
    return o.m
def kinds(o):
    return (call_m(o), call_n(o), get_k(o), type(get_m(o)).__name__)

d = dict_backed(x=1, y=2)
for _ in range(40):
    r = kinds(d)
print('cached', r)
d.m = lambda: 'instance'
d.k = 'instance-k'
print('shadowed', kinds(d))
del d.m, d.k
print('unshadowed', kinds(d))
d.__dict__['m'] = lambda: 'via __dict__'
vars(d)['k'] = 'via vars'
print('via-dict', call_m(d), get_k(d))
del d.__dict__['m'], d.__dict__['k']
print('deleted', kinds(d))
d.__dict__ = {'m': lambda: 'assigned dict'}
print('assigned', call_m(d), get_k(d))
d.__dict__ = {}
print('empty dict', kinds(d))
d.__dict__[1] = 'int key'
print('general keys', kinds(d))
d.__dict__.pop(1)
name = ''.join(['m'])
d.__dict__[name] = lambda: 'uninterned'
print('uninterned', call_m(d), call_n(d))
del d.__dict__[name]
for i in range(100):
    d.__dict__['z%d' % i] = i
print('resized', kinds(d))
for i in range(100):
    del d.__dict__['z%d' % i]
print('shrunk', kinds(d))

class Dsub(dict):
    def __getitem__(self, key):
        return 'getitem'
e = D()
e.__dict__ = Dsub(x=1)
print('dict subclass', kinds(e))
e.__dict__['m'] = lambda: 'subclass entry'
print('dict subclass entry', call_m(e))

w = D()
for i in range(40):
    setattr(w, 'a%d' % i, i)
for _ in range(5):
    r = kinds(w)
print('wide', r)
w.m = lambda: 'wide instance'
print('wide shadowed', call_m(w))

p = D()
p.x = 1
c = copy.deepcopy(p)
for _ in range(5):
    r = [kinds(o) for o in (p, c, d)]
print('mixed', r)
c.m = lambda: 'copy instance'
print('mixed shadowed', [call_m(o) for o in (p, c, d)])
p.m = lambda: 'shape instance'
print('shape shadowed', [call_m(o) for o in (p, c, d)])
def call_m3(o):
    return o.m()
p2 = D()
p2.x = 2
c2 = copy.deepcopy(p2)
for _ in range(5):
    call_m3(c2)
q = D()
q.m = lambda: 'shape q'
print('shape after dict', call_m3(q), call_m3(c2), call_m3(D()), call_m3(c))
def get_m3(o):
    return o.m
def get_k3(o):
    return o.k
for _ in range(5):
    get_m3(c2)
    get_k3(c2)
q.k = 'shape k'
print('shape after dict attr', get_m3(q)(), get_k3(q), get_m3(c2)(), get_k3(c2))

D.m = lambda self: 'new class m'
D.k = 'new class k'
print('class changed', kinds(d), kinds(c))
del D.m
show('class m deleted', lambda: call_m(d))
D.m = property(lambda self: lambda: 'property m')
print('property', call_m(d), call_m(p))

class S:
    __slots__ = ('a', '__dict__')
    def m(self):
        return 'slots m'
s = S()
s.a = 1
s.__dict__.update(b=2)
for _ in range(5):
    r = call_m(s)
print('slots', r)
s.m = lambda: 'slots instance'
print('slots shadowed', call_m(s))
`)
}

// TestAttrCacheBackoffAfterFailedPlans checks the backoff of attribute
// caches whose plans fail, CPython's adaptive_counter_backoff after a failed
// specialization. Sites that cannot be cached (__getattr__, a method of an
// instance whose class defines __getattribute__, __setattr__) give the full
// protocol's result on every execution while they back off, and the same
// sites are cached once
// they see cacheable objects and the backoff expires. A constructor call,
// whose cache shares the backoff fields, is not affected.
func TestAttrCacheBackoffAfterFailedPlans(t *testing.T) {
	ts := newInitializedThreadState(t)
	evalSpecializeTestModule(t, ts, `
class Hooked:
    def __init__(self):
        self.__dict__['n'] = 0
    def __getattribute__(self, name):
        return object.__getattribute__(self, name)
    def __getattr__(self, name):
        self.__dict__['n'] += 1
        return self.n
    def __setattr__(self, name, value):
        self.__dict__[name] = value * 2
    def m(self):
        return 'm'

class Plain:
    def __init__(self):
        self.x = 'x'
        self.y = 0
    def m(self):
        return 'plain-m'

def load(o):
    return o.x
def call(o):
    return o.m()
def store(o, v):
    o.y = v
def make():
    return Plain()

hooked = Hooked()
hooked.__dict__['k'] = 1
plain = Plain()
`)
	main := PyImport_AddModule(ts, "__main__")
	get := func(name string) Value {
		t.Helper()
		v := PyObject_GetAttrString(ts, main, name)
		if v.IsNULL() {
			t.Fatalf("no %s: %s", name, formatExceptionForPanic(ts))
		}
		return v
	}
	site := func(fn string, op bytecode.Op) *inlineCache {
		t.Helper()
		code := asFunction(get(fn)).funcCode
		// The inline caches are made when a frame first runs the code.
		codeReady(nil, code)
		for pc, in := range code.code {
			if in.Op == op {
				return cacheAt(code, pc)
			}
		}
		t.Fatalf("%s has no %s", fn, op)
		return nil
	}
	callFn := func(fn string, args ...Value) Value {
		t.Helper()
		res := PyObject_Vectorcall(ts, get(fn), args, nil)
		if res.IsNULL() {
			t.Fatalf("%s: %s", fn, formatExceptionForPanic(ts))
		}
		return res
	}
	loadCache := site("load", bytecode.OpLoadAttr)
	callCache := site("call", bytecode.OpLoadMethod)
	storeCache := site("store", bytecode.OpStoreAttr)

	hooked, plain := get("hooked"), get("plain")
	const failing = 300
	for i := 1; i <= failing; i++ {
		if got := PyLong_AsLong(ts, callFn("load", hooked)); got != int64(i) {
			t.Fatalf("load %d through __getattr__ = %d", i, got)
		}
		callFn("store", hooked, PyLong_FromLong(int64(i)))
		if got := PyLong_AsLong(ts, PyObject_GetAttrString(ts, hooked, "y")); got != int64(2*i) {
			t.Fatalf("store %d through __setattr__ left %d", i, got)
		}
		if i == failing/2 {
			// A shadowing entry in the instance dict, while the site backs off.
			evalSpecializeTestModule(t, ts, "hooked.__dict__['m'] = lambda: 'shadow'\n")
		}
		want := "m"
		if i >= failing/2 {
			want = "shadow"
		}
		if got := PyUnicode_AsUTF8(asStr(callFn("call", hooked))); got != want {
			t.Fatalf("call %d = %q, want %q", i, got, want)
		}
		if i == 4 {
			// The first and the third execution planned; the second and the
			// fourth backed off.
			for name, c := range map[string]*inlineCache{"load": loadCache, "call": callCache, "store": storeCache} {
				if c.kind != cacheEmpty || c.backoffShift != 2 || c.backoff != 2 {
					t.Errorf("%s after 4 executions: kind %d, backoff %d, shift %d; want plans at 1 and 3 only", name, c.kind, c.backoff, c.backoffShift)
				}
			}
		}
	}
	for name, c := range map[string]*inlineCache{"load": loadCache, "call": callCache, "store": storeCache} {
		if c.kind != cacheEmpty {
			t.Errorf("%s was cached after %d failed plans: kind %d", name, failing, c.kind)
		}
	}

	// The longest backoff is 2**7-1 executions.
	for i := range 200 {
		if got := PyUnicode_AsUTF8(asStr(callFn("load", plain))); got != "x" {
			t.Fatalf("plain load %d = %q", i, got)
		}
		if got := PyUnicode_AsUTF8(asStr(callFn("call", plain))); got != "plain-m" {
			t.Fatalf("plain call %d = %q", i, got)
		}
		callFn("store", plain, PyLong_FromLong(int64(i)))
		if got := PyLong_AsLong(ts, PyObject_GetAttrString(ts, plain, "y")); got != int64(i) {
			t.Fatalf("plain store %d left %d", i, got)
		}
	}
	for name, c := range map[string]*inlineCache{"load": loadCache, "call": callCache, "store": storeCache} {
		if c.kind == cacheEmpty {
			t.Errorf("%s is not cached after the backoff", name)
		} else if c.backoffShift != 1 {
			t.Errorf("%s: backoff shift %d after its first fill, want 1", name, c.backoffShift)
		}
	}

	// A constructor call (CALL_ALLOC_AND_ENTER_INIT) fills its cache on the
	// first call: the backoff of its empty cache counts calls of other
	// kinds, not failed plans.
	makeCache := site("make", bytecode.OpCall)
	for range 3 {
		callFn("make")
	}
	if makeCache.kind != cacheCallInit {
		t.Errorf("constructor call cache kind %d, want cacheCallInit", makeCache.kind)
	}
}
