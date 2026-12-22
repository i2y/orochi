// Tests of object.__sizeof__ (typeobject.go), which counts the items of a
// variable-size object as C does, with Py_SIZE. The Python programs run
// with orochi and with CPython, which must print the same; the
// nodes of a hamt, which Python code cannot reach, are compared with the
// sizes C gives them.

package vm

import "testing"

// TestObjectSizeof compares object.__sizeof__ of the objects of the
// variable-size types: ints and bools (whose tag C reads as ob_size), bytes
// and tuples (whose size is their own, whatever __len__ says), structseqs,
// memoryviews, types, frames, generators, coroutines and code objects.
func TestObjectSizeof(t *testing.T) {
	// py315: the small-int cache of 3.15 (-5 to 1024) makes the size of
	// the ints it holds bigger (they are the immortal objects of the
	// cache); the sizes of the int instances compare with 3.15 only.
	checkSameAsCPython(t, `
def sz(x):
    return object.__sizeof__(x)
for v in [0, 1, 5, -1, -5, -6, 256, 257, 1000, 2**30-1, 2**30, -(2**30), 2**60,
          -(2**60), 2**100, -(2**100), True, False]:
    print(v, sz(v), v.__sizeof__())
class I(int): pass
for v in [0, 5, -5, 1000, 2**30, -(2**100)]:
    print('I', v, sz(I(v)), I(v).__sizeof__())
print(sz(int('7')), sz(int('300')), sz(2**8), sz(-(2**2)))
print(sz(int.from_bytes(b'\x05', 'big')), sz(I(5) + 0), sz(-I(5)), sz(abs(I(-5))))
`)
	// The rest compares with 3.15 too: 3.15's PyTypeObject has
	// _tp_iteritem, so the type objects are 8 bytes bigger.
	checkSameAsCPython(t, `
import sys
def sz(x):
    return object.__sizeof__(x)
class B(bytes):
    def __len__(self): return 1000
class B2(bytes):
    def __len__(self): raise ValueError
print(sz(b''), b'ab'.__sizeof__(), B(b'ab').__sizeof__(), B2(b'ab').__sizeof__(), B.__basicsize__)
class T(tuple):
    def __len__(self): return 50
print((1, 2, 3).__sizeof__(), ().__sizeof__(), T((1, 2)).__sizeof__(), T.__basicsize__)
print(sys.version_info.__sizeof__(), sys.float_info.__sizeof__(),
      sys.int_info.__sizeof__(), sys.hash_info.__sizeof__(), sys.thread_info.__sizeof__())
print(memoryview(b'abcd').__sizeof__(), memoryview(b'').__sizeof__(),
      memoryview(bytes(12)).cast('B', [3, 4]).__sizeof__(), memoryview(b'a').cast('B', ()).__sizeof__())
class Sl: __slots__ = ('a', 'b')
class Sl2: __slots__ = ('a', '__dict__', '__weakref__')
class NoSl: pass
class Meta(type): pass
class WithMeta(metaclass=Meta): __slots__ = ('x',)
print(sz(int), sz(Sl), sz(Sl2), sz(NoSl), sz(WithMeta), sz(type(sys.version_info)), sz(type(sys.flags)))
def f[T, *Ts, **P](): pass
print([sz(type(p)) for p in f.__type_params__])
P = f.__type_params__[2]
print(sz(type(P.args)), sz(type(P.kwargs)))
type X = int
print(sz(type(X)))
def g(): yield 1
print(sz(g()) == type(g()).__basicsize__, sz(sys._getframe()) == type(sys._getframe()).__basicsize__)
async def c(): pass
co = c()
print(sz(co) == type(co).__basicsize__)
co.close()
async def ag(): yield 1
print(sz(ag()) == type(ag()).__basicsize__)
code = g.__code__
print((sz(code) - type(code).__basicsize__) % type(code).__itemsize__, sz(code) > type(code).__basicsize__)
`)
}

// TestObjectSizeofFlags315 compares sys.flags.__sizeof__ against CPython
// 3.15, whose sys.flags counts lazy_imports among its fields.
func TestObjectSizeofFlags315(t *testing.T) {
	checkSameAsCPython(t, `
import sys
print(sys.flags.__sizeof__())
`)
}

// TestObjectSizeofSre compares object.__sizeof__ of the objects of _sre:
// a pattern counts its code, a match its marks, a template its items.
func TestObjectSizeofSre(t *testing.T) {
	checkSreProgram(t, srePrelude+`
p = _sre.compile('(a)(?P<n>b)?', 32, [14, 8, 1, 1, 2, 1, 0, 97, 0, 17, 0, 16, 97, 17, 1, 23, 9, 0, 1, 17, 2, 16, 98, 17, 3, 18, 1], 2, {'n': 2}, (None, None, 'n'))
m = p.match('ab')
tm = _sre.template(p, ['x', 1, 'y'])
tm2 = _sre.template(p, ['x', 1, 'y', 2, ''])
print(p.__sizeof__(), m.__sizeof__(), object.__sizeof__(tm), object.__sizeof__(tm2))
print(type(p).__basicsize__, type(p).__itemsize__, type(m).__basicsize__, type(m).__itemsize__,
      type(tm).__basicsize__, type(tm).__itemsize__)
`, sreEnv())
}

// TestObjectSizeofHamt checks object.__sizeof__ of the nodes of a hamt:
// C's tp_basicsize of a bitmap or collision node (32) and 8 bytes for each
// item, of which a bitmap node has two for each of its keys and a
// collision node two for each of the keys whose hashes collide.
func TestObjectSizeofHamt(t *testing.T) {
	ts := newTestThreadState(t)
	sizeof := func(n *PyHamtNode) int64 {
		t.Helper()
		v := object___sizeof__(ts, valueOf(n))
		if v.IsNULL() {
			t.Fatalf("object.__sizeof__ failed: %s", formatExceptionForPanic(ts))
		}
		return PyLong_AsLongLong(ts, v)
	}
	assoc := func(h *PyHamtObject, keys ...int64) *PyHamtObject {
		t.Helper()
		for _, k := range keys {
			if h = _PyHamt_Assoc(ts, h, MakeInt(k), Py_None); h == nil {
				t.Fatalf("_PyHamt_Assoc failed: %s", formatExceptionForPanic(ts))
			}
		}
		return h
	}

	// Three keys in different slots of the root, a bitmap node.
	h := assoc(_PyHamt_New(ts), 1, 2, 3)
	if !Py_IS_TYPE(valueOf(h.hRoot), &_PyHamt_BitmapNode_Type) {
		t.Fatalf("root is a %s", Py_TYPE(valueOf(h.hRoot)).TpName)
	}
	if got := sizeof(h.hRoot); got != 32+6*8 {
		t.Errorf("bitmap node of 3 keys: %d, want %d", got, 32+6*8)
	}

	// -1 and -2 have the same hash: the root holds a collision node.
	h = assoc(_PyHamt_New(ts), -1, -2)
	root := cast[PyHamtNode_Bitmap](&h.hRoot.Object)
	if got := sizeof(h.hRoot); got != 32+2*8 {
		t.Errorf("bitmap node of a collision node: %d, want %d", got, 32+2*8)
	}
	if len(root.bArray) != 2 || !root.bArray[0].IsNULL() ||
		!Py_IS_TYPE(root.bArray[1], &_PyHamt_CollisionNode_Type) {
		t.Fatalf("root holds %v", root.bArray)
	}
	if got := sizeof(cast[PyHamtNode](root.bArray[1].O)); got != 32+4*8 {
		t.Errorf("collision node of 2 keys: %d, want %d", got, 32+4*8)
	}
}

// TestTypeSizeof compares type.__sizeof__ with CPython's: static types
// (sizeof(PyTypeObject)), and heap types, where the keys that the dicts of the
// instances share in CPython count (typeobject.go's type___sizeof__).
func TestTypeSizeof(t *testing.T) {
	checkSameAsCPython(t, `
import enum, sys, types
print(type.__sizeof__(int), type.__sizeof__(type), type.__sizeof__(str), type.__sizeof__(bytes),
      type.__sizeof__(tuple), type.__sizeof__(list), type.__sizeof__(dict))
class Sl: __slots__ = ('a', 'b')
class Sl2: __slots__ = ()
class Sub(Sl): __slots__ = ('c',)
print(type.__sizeof__(Sl), type.__sizeof__(Sl2), type.__sizeof__(Sub))
class Plain: pass
class Derived(Plain): __slots__ = ()
class WithDict: __slots__ = ('__dict__',)
class WithWeakref: __slots__ = ('__weakref__',)
class SlotsAndDict(Sl): pass
class Int(int): pass
class Tuple(tuple): pass
class Dict(dict): pass
class Error(Exception): pass
class Meta(type): pass
class Made(metaclass=Meta): pass
class Color(enum.Enum): red = 1
for c in (Plain, Derived, WithDict, WithWeakref, SlotsAndDict, Int, Tuple, Dict, Error, Meta, Made, Color,
          types.SimpleNamespace):
    print(c.__name__, type.__sizeof__(c), sys.getsizeof(c))
Plain().x = 1
print(sys.getsizeof(Plain))
`)
}

// TestSlotDunderMethods calls a class's dunder methods through every kind of
// slot function of typeslots.go (SLOT0, SLOT1, SLOT1BINFULL with the
// reflected method of a subclass that overrides it, rich comparisons, the
// async slots), which pass the method's name as a static string.
func TestSlotDunderMethods(t *testing.T) {
	checkSameAsCPython(t, `
class N:
    def __init__(self, v): self.v = v
    def __repr__(self): return 'N(%r)' % (self.v,)
    def __neg__(self): return 'neg'
    def __pos__(self): return 'pos'
    def __abs__(self): return 'abs'
    def __invert__(self): return 'invert'
    def __index__(self): return 7
    def __int__(self): return 8
    def __float__(self): return 9.5
    def __str__(self): return 'str'
    def __next__(self): return 'next'
    def __getitem__(self, k): return ('item', k)
for name in ('add', 'sub', 'mul', 'matmul', 'mod', 'divmod', 'pow', 'lshift', 'rshift',
             'and', 'xor', 'or', 'floordiv', 'truediv'):
    setattr(N, '__%s__' % name, lambda self, o, name=name: (name, self.v, o))
    setattr(N, '__r%s__' % name, lambda self, o, name=name: ('r' + name, self.v, o))
    setattr(N, '__i%s__' % name, lambda self, o, name=name: ('i' + name, self.v, o))
for name in ('lt', 'le', 'eq', 'ne', 'gt', 'ge'):
    setattr(N, '__%s__' % name, lambda self, o, name=name: (name, self.v, o))
class M(N):
    def __radd__(self, o): return ('M.radd', self.v, o)
a, m = N(1), M(2)
print(-a, +a, abs(a), ~a, [10, 20, 30, 40, 50, 60, 70, 80][a], int(a), float(a), str(a), next(a), a[3])
print(a + 1, 1 + a, a - 1, 1 - a, a * 2, 2 * a, a @ 3, 3 @ a, a % 4, 4 % a, divmod(a, 5), divmod(5, a))
print(pow(a, 2), pow(2, a), a << 1, 1 << a, a >> 1, 1 >> a, a & 1, 1 & a, a ^ 1, 1 ^ a, a | 1, 1 | a)
print(a // 2, 2 // a, a / 2, 2 / a)
print(a + m, m + a, m + 1, 1 + m)
print(a < 1, a <= 1, a == 1, a != 1, a > 1, a >= 1, 1 < a, 1 == a)
x = N(5)
for op in ('+=', '-=', '*=', '@=', '%=', '**=', '<<=', '>>=', '&=', '^=', '|=', '//=', '/='):
    y = x
    exec('y %s 1' % op)
    print(op, y)
import asyncio
class A:
    def __init__(self): self.n = 0
    def __await__(self): return iter(())
    def __aiter__(self): return self
    async def __anext__(self):
        self.n += 1
        if self.n > 3:
            raise StopAsyncIteration
        return self.n
class NoAwait:
    __await__ = None
class Plain: pass
async def main():
    await A()
    out = [z async for z in A()]
    for obj in (NoAwait(), Plain()):
        try:
            await obj
        except TypeError:
            out.append('TypeError')
    try:
        async for z in Plain():
            pass
    except TypeError:
        out.append('TypeError')
    return out
print(asyncio.run(main()))
`)
}

// TestSlotCallRecursion: an instance whose class's __call__ is an instance
// of the class calls itself without a Python frame. CPython counts each call
// of slot_tp_call (through _PyObject_MakeTpCall) and raises RecursionError;
// orochi overflowed the Go stack and died.
func TestSlotCallRecursion(t *testing.T) {
	checkSameAsCPython(t, `
class A(object):
    pass
A.__call__ = A()
try:
    A()()
except RecursionError:
    print('RecursionError')
class B:
    def __call__(self, n):
        return self(n - 1) if n else 'done'
print(B()(300))
`)
}

// TestObjectTextSignature: object's doc starts with the signature "object()",
// so object.__text_signature__ is '()' and inspect.signature() of a class
// that defines neither __init__ nor __new__ is (). orochi gave None, and
// inspect.signature raised ValueError.
func TestObjectTextSignature(t *testing.T) {
	checkSameAsCPython(t, `
import inspect
print(repr(object.__text_signature__), repr(object.__doc__[:20]))
class T: pass
print(inspect.signature(T), inspect.signature(object))
class U(T):
    def f(self): pass
print(inspect.signature(U))
`)
}

// TestSetClassImmutableType checks object.__class__'s setter: assignment
// is refused when either class is immutable, a static type or a heap type
// such as _asyncio.Future, and allowed between mutable classes and between
// ModuleType subtypes, as CPython 3.14 does.
func TestSetClassImmutableType(t *testing.T) {
	checkSameAsCPython(t, `
import array, asyncio, collections, functools, types

def attempt(label, obj, cls):
    try:
        obj.__class__ = cls
        print(label, 'assigned', type(obj).__name__)
    except TypeError as e:
        print(label, 'TypeError', e)

class F(asyncio.Future): pass
class G(asyncio.Future): pass
loop = asyncio.new_event_loop()
attempt('future to subclass', loop.create_future(), F)
attempt('subclass to subclass', F(loop=loop), G)
loop.close()

class MyInt(int): pass
attempt('int', 1, MyInt)
attempt('int back', MyInt(1), int)

class A: pass
class B: pass
attempt('mutable', A(), B)

class M(types.ModuleType): pass
attempt('module', types.ModuleType('m'), M)

class D(collections.OrderedDict): pass
attempt('OrderedDict', collections.OrderedDict(), D)

class P(functools.partial): pass
attempt('partial', functools.partial(print), P)

class Arr(array.array): pass
attempt('array', array.array('b'), Arr)
`)
}

// TestTypeSetattrNameNotStr checks that type.__setattr__ and __delattr__
// refuse an immutable type before they look at the name.
func TestTypeSetattrNameNotStr(t *testing.T) {
	checkSameAsCPython(t, `
def show(f, *a, **k):
    try:
        print('ok', repr(f(*a, **k)))
    except BaseException as e:
        print(type(e).__name__, e)

class K: pass
class BadRepr:
    def __repr__(self): return 3
class S(str): pass

for o in (int, str, type, BaseException, type(len), K):
    for n in (1, None, 'zz', b'x', K, BadRepr(), S('q'), ()):
        show(type.__setattr__, o, n, 1)
        show(type.__delattr__, o, n)
for o in (K(), 5, 'a'):
    for n in (1, None, 'zz'):
        show(object.__setattr__, o, n, 1)
        show(object.__delattr__, o, n)
show(type.__setattr__, int, 1)
show(type.__delattr__, int)
`)
}
