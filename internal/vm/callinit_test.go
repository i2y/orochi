package vm

import (
	"context"
	"testing"
	"time"

	"github.com/i2y/orochi/internal/bytecode"
)

// TestCallInitSites: a site that calls classes takes the form of callInit, one
// class or many, while each __init__ binds its arguments to its own parameters,
// and no other site does.
func TestCallInitSites(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `
class Meta(type):
    pass
class Calls(type):
    def __call__(cls, a):
        return a
class A:
    def __init__(self, a): self.a = a
class B(A): pass
class C(metaclass=Meta):
    def __init__(self, a): self.a = a
class S:
    __slots__ = ('a',)
    def __init__(self, a): self.a = a
class D:
    def __init__(self, a, b=1): self.a = a
class V:
    def __init__(self, *a): self.a = a
class N:
    def __new__(cls, a): return object.__new__(cls)
    def __init__(self, a): self.a = a
class E(Exception):
    def __init__(self, a): self.a = a
class M(metaclass=Calls):
    def __init__(self, a): self.a = a
class W:
    __init__ = len
class P: pass
def one(c): return c(1)
def many(cs): return [c(1) for c in cs]
def fresh(f): return type(f)(f.__code__.replace(), globals())
sites = {}
for c in (A, B, C, S, D, V, N, E, M):
    sites[c.__name__] = f = fresh(one)
    for i in range(6): f(c)
sites['all'] = f = fresh(many)
for i in range(6): f([A, B, C, S])
sites['defaults too'] = f = fresh(many)
for i in range(6): f([A, D, V, B])
sites['functions'] = f = fresh(many)
for i in range(6): f([A, lambda a: a, str, B, lambda a: 0])
`); err != "" {
		t.Fatal(err)
	}
	form := func(name string) (op bytecode.Op, kind uint8, known bool) {
		code := asFunction(PyDict_GetItemString(g.ts, g.get("sites"), name)).funcCode
		if framestressBuild && code.coInline == nil {
			return // it drops the caches at each function that is new
		}
		for pc := range code.code {
			if in := &code.code[pc]; in.Op.Base() == bytecode.OpCall && in.C == 1 {
				return in.Op, cacheAt(code, pc).kind, true
			}
		}
		t.Fatalf("%s has no call", name)
		return
	}
	for name, want := range map[string]bool{"A": true, "B": true, "C": true, "S": true, "D": false, "V": false, "N": false, "E": false,
		"M": false, "all": true, "defaults too": true} {
		op, kind, known := form(name)
		if got := op == bytecode.OpCallNative && kind == cacheCallInit; known && got != want {
			t.Errorf("%s: %v with a cache of kind %d, want the form of callInit: %v", name, op, kind, want)
		}
	}
	// A site that was given up has the form for exact functions all the same.
	if op, kind, known := form("functions"); known && (op != bytecode.OpCallPySimple || kind != cacheCallPySimpleMegamorphic) {
		t.Errorf("functions and classes: %v with a cache of kind %d", op, kind)
	}
}

// TestInitOfClass: a class forgets its __init__ with everything that can change
// what a call of the class does.
func TestInitOfClass(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `
import gc
class Base:
    def __init__(self, a): self.a = a
class Other:
    def __init__(self, a): self.b = a
class C(Base): pass
def call():
    for i in range(3): C(1)
def dict_store():
    # the dict of a class, without its __setattr__
    for d in gc.get_referents(Base.__dict__):
        if type(d) is dict: d['__init__'] = Other.__init__
changes = [
    lambda: setattr(C, '__init__', Other.__init__), lambda: delattr(C, '__init__'),
    lambda: setattr(C, '__abstractmethods__', {'m'}), lambda: delattr(C, '__abstractmethods__'),
    lambda: setattr(Base, '__init__', Other.__init__), lambda: setattr(C, '__bases__', (Other,)),
    lambda: setattr(C, '__bases__', (Base,)), lambda: setattr(C, 'x', 1), dict_store,
    lambda: setattr(C, '__new__', lambda cls, a: 1), lambda: delattr(C, '__new__')]
def change(i): changes[i]()
n = len(changes)
`); err != "" {
		t.Fatal(err)
	}
	ts := g.ts
	call := func(name string, args ...Value) {
		t.Helper()
		if PyObject_Vectorcall(ts, g.get(name), args, nil).IsNULL() {
			PyErr_Clear(ts)
		}
	}
	c := asType(g.get("C"))
	for i := range PyLong_AsLong(ts, g.get("n")) {
		call("call")
		// A class with an abstract method is not called, and one that had a
		// __new__ keeps the slot of it, as CPython's does.
		if known, want := c.init != nil, i != 3 && i != 10; known != want {
			t.Errorf("before the change %d: the __init__ is known: %v, want %v", i, known, want)
		}
		if c.init != nil && c.init != asFunction(_PyType_Lookup(ts, c, _Py_ID.__init__)) {
			t.Errorf("before the change %d: not the __init__ of the class", i)
		}
		call("change", PyLong_FromLong(int64(i)))
		if c.init != nil {
			t.Errorf("the change %d left the __init__", i)
		}
	}
}

// TestCallInitWithoutVersions: a class that was changed so often that it takes no
// version tag any more keeps no __init__, and its site stays as it is.
func TestCallInitWithoutVersions(t *testing.T) {
	g := newGILTest(t)
	if err := g.run(g.ts, `
class C:
    def __init__(self, a): self.a = a
def site(a): return C(a).a
for i in range(1100):
    C.x = i
    assert site(i) == i
`); err != "" {
		t.Fatal(err)
	}
	c, code := asType(g.get("C")), asFunction(g.get("site")).funcCode
	check := func() {
		t.Helper()
		if c.TpVersionTag != 0 || c.init != nil {
			t.Errorf("the class has the version %d and its __init__: %v", c.TpVersionTag, c.init != nil)
		}
		if framestressBuild && code.coInline == nil {
			return // it drops the caches at each function that is new
		}
		for pc := range code.code {
			if in := &code.code[pc]; in.Op.Base() == bytecode.OpCall {
				if cache := cacheAt(code, pc); in.Op != bytecode.OpCallNative || cache.kind != cacheCallInit || cache.backoff != 0 {
					t.Errorf("the site: %v, a cache of kind %d, %d misses", in.Op, cache.kind, cache.backoff)
				}
			}
		}
	}
	check()
	if err := g.run(g.ts, "for i in range(5): assert site(i) == i\nC.__init__ = lambda self, a: setattr(self, 'a', -a)\nfor i in range(5): assert site(i) == -i"); err != "" {
		t.Fatal(err)
	}
	check()
}

// TestCallInitCancelled: the end of the context stops an __init__ that a warm
// site has entered, and leaves the frames and the recursion count as they were.
func TestCallInitCancelled(t *testing.T) {
	g := newGILTest(t)
	ts := g.ts
	if err := g.run(ts, `
class C:
    def __init__(self, a):
        self.a = a
        while a: pass
def site(a): return C(a).a
for i in range(10): site(0)
`); err != "" {
		t.Fatal(err)
	}
	frame, left, leftC := ts.currentFrame, ts.pyRecursionRemaining, ts.cRecursionRemaining
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	PyThreadState_WatchContext(ts, ctx, time.Second)
	c := PyThreadState_Cancellation(ts)
	time.AfterFunc(50*time.Millisecond, cancel)
	if res := PyObject_Vectorcall(ts, g.get("site"), []Value{PyLong_FromLong(1)}, nil); !res.IsNULL() || !PyErr_ExceptionMatches(ts, PyExc_KeyboardInterrupt) {
		t.Errorf("the call was not stopped: %v", formatExceptionForPanic(ts))
	}
	PyErr_Clear(ts)
	c.Release()
	PyThreadState_UnwatchContext(ts)
	if ts.currentFrame != frame || ts.pyRecursionRemaining != left || ts.cRecursionRemaining != leftC {
		t.Errorf("after it: the frame is the same: %v, recursion %d, %d, want %d, %d", ts.currentFrame == frame, ts.pyRecursionRemaining, ts.cRecursionRemaining, left, leftC)
	}
	if err := g.run(ts, "for i in range(10): assert site(0) == 0"); err != "" {
		t.Fatal(err)
	}
}
