// Tests of object.__sizeof__ (typeobject.go), which counts the items of a
// variable-size object as C does, with Py_SIZE. The Python programs run
// with orochi and with CPython 3.14, which must print the same; the
// nodes of a hamt, which Python code cannot reach, are compared with the
// sizes C gives them.

package vm

import "testing"

// TestObjectSizeof compares object.__sizeof__ of the objects of the
// variable-size types: ints and bools (whose tag C reads as ob_size), bytes
// and tuples (whose size is their own, whatever __len__ says), structseqs,
// memoryviews, types, frames, generators, coroutines and code objects.
func TestObjectSizeof(t *testing.T) {
	checkSameAsCPython(t, `
import sys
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
class B(bytes):
    def __len__(self): return 1000
class B2(bytes):
    def __len__(self): raise ValueError
print(sz(b''), b'ab'.__sizeof__(), B(b'ab').__sizeof__(), B2(b'ab').__sizeof__(), B.__basicsize__)
class T(tuple):
    def __len__(self): return 50
print((1, 2, 3).__sizeof__(), ().__sizeof__(), T((1, 2)).__sizeof__(), T.__basicsize__)
print(sys.version_info.__sizeof__(), sys.flags.__sizeof__(), sys.float_info.__sizeof__(),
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

// TestTypeSizeof compares type.__sizeof__ with CPython's for the types
// whose sizes agree: static types (sizeof(PyTypeObject)) and heap types
// with __slots__, whose keys CPython does not cache. A class with a dict
// differs: CPython adds the _PyDict_KeysSize of ht_cached_keys, which has
// no counterpart in orochi (typeobject.go's type___sizeof__).
func TestTypeSizeof(t *testing.T) {
	checkSameAsCPython(t, `
import sys
print(type.__sizeof__(int), type.__sizeof__(type), type.__sizeof__(str), type.__sizeof__(bytes),
      type.__sizeof__(tuple), type.__sizeof__(list), type.__sizeof__(dict))
class Sl: __slots__ = ('a', 'b')
class Sl2: __slots__ = ()
class Sub(Sl): __slots__ = ('c',)
print(type.__sizeof__(Sl), type.__sizeof__(Sl2), type.__sizeof__(Sub))
print(type.__sizeof__(int) == type.__sizeof__(type) == type.__sizeof__(Sl) - (type.__sizeof__(Sl) - type.__sizeof__(int)))
# A class with a dict: ht_cached_keys is orochi's documented departure,
# so only that orochi's size is C's without the keys is checked here.
class NoSl: pass
sz = type.__sizeof__(NoSl)
print(sz in (936, 1704), type.__sizeof__(Sl) <= sz <= type.__sizeof__(Sl) + 900)
`)
}
