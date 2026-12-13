package vm

import "testing"

// TestTypeCacheSameAsCPython checks that the type attribute cache of
// _PyType_Lookup never serves a stale entry. The cases change class
// attributes seen through subclasses and instances, cache a missing name
// and then add it, shadow and unshadow it, assign __bases__, change a
// metaclass attribute, replace and delete dunder methods (which also update
// the slots), clear the cache with sys._clear_internal_caches(), modify one
// class past MAX_VERSIONS_PER_CLASS, and use more names than the cache has
// entries.
func TestTypeCacheSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys

class B:
    x = 1
class D(B):
    pass
d = D()
out = []
out.append((D.x, d.x))
B.x = 2
out.append((D.x, d.x))
out.append(hasattr(d, "z"))
B.z = 5
out.append((d.z, D.z))
D.z = 6
out.append((d.z, D.z))
del D.z
out.append((d.z, D.z))
del B.z
out.append(hasattr(D, "z"))
print(out)

class E:
    x = "E"
class F:
    x = "F"
class G(E):
    pass
g = G()
print(G.x, g.x)
G.__bases__ = (F,)
print(G.x, g.x, [c.__name__ for c in G.__mro__])

class M(type):
    foo = 1
class C(metaclass=M):
    pass
print(C.foo)
M.foo = 2
print(C.foo)
C.foo = 3
print(C.foo, M.foo)
del C.foo
print(C.foo)

class L:
    def __len__(self):
        return 1
    def __eq__(self, o):
        return "eq1"
    __hash__ = None
l = L()
print(len(l), l == 0)
L.__len__ = lambda self: 7
L.__eq__ = lambda self, o: "eq2"
print(len(l), l == 0)
del L.__len__
try:
    len(l)
except TypeError as e:
    print("TypeError", e)

class N:
    a = 1
for i in range(5):
    N.a = i
    print(N.a, end=" ")
print()
sys._clear_internal_caches()
print(N.a, D.x, len(l) if hasattr(L, "__len__") else "no len")

class Many:
    pass
for i in range(1100):
    setattr(Many, "v", i)
    assert Many.v == i
print("many", Many.v)

names = ["n%d" % i for i in range(5000)]
class Big:
    pass
for n in names:
    setattr(Big, n, n)
print(all(getattr(Big, n) == n for n in names))
for n in names[::2]:
    delattr(Big, n)
print(sum(hasattr(Big, n) for n in names))
`)
}

// TestTypeCacheEntries checks the cache itself: a lookup fills the entry
// that MCACHE_HASH_METHOD selects, missing names are cached too, a type
// modification gives the next lookups a new version, and the sweep before
// a collection empties the cache.
func TestTypeCacheEntries(t *testing.T) {
	ts := newInitializedThreadState(t)
	if PyRun_SimpleStringFlags(ts, []byte("class K:\n    x = 1\n"), nil) != 0 {
		t.Fatal("class K failed")
	}
	k := PyObject_GetAttrString(ts, PyImport_AddModule(ts, "__main__"), "K")
	if k.IsNULL() {
		t.Fatal("no K")
	}
	typ := asType(k)
	cache := &ts.interp.typeCache
	for _, tc := range []struct {
		name    string
		present bool
	}{{"x", true}, {"not_there", false}} {
		name := internedStr(ts, tc.name)
		// A lookup that gives the type its version tag fills the entry of
		// the old tag (0), as in C; the next one fills the entry of the tag.
		_PyType_LookupAndVersion(ts, typ, name)
		res, version := _PyType_LookupAndVersion(ts, typ, name)
		if res.IsNULL() == tc.present || version == 0 || version != typ.TpVersionTag {
			t.Fatalf("%s: lookup %v, version %d, type version %d", tc.name, res, version, typ.TpVersionTag)
		}
		entry := &cache.hashtable[MCACHE_HASH_METHOD(typ, name)]
		if entry.name != name || entry.version != version || !Is(entry.value, res) {
			t.Fatalf("%s: entry %+v after the lookup", tc.name, *entry)
		}
		if again, v := _PyType_LookupAndVersion(ts, typ, name); !Is(again, res) || v != version {
			t.Fatalf("%s: second lookup %v, %d", tc.name, again, v)
		}
	}
	old := typ.TpVersionTag
	if PyObject_SetAttrString(ts, k, "x", PyLong_FromLong(2)) < 0 {
		t.Fatal("setattr failed")
	}
	_PyType_LookupAndVersion(ts, typ, internedStr(ts, "x"))
	res, version := _PyType_LookupAndVersion(ts, typ, internedStr(ts, "x"))
	if version == old || PyLong_AsLong(ts, res) != 2 {
		t.Fatalf("after K.x = 2: %v, version %d (was %d)", res, version, old)
	}
	if !cache.used {
		t.Fatal("cache not marked used")
	}
	python_sweep_thread_frames(ts)
	if cache.used {
		t.Fatal("the sweep left the cache marked used")
	}
	for i := range cache.hashtable {
		if e := cache.hashtable[i]; e.name != nil || e.version != 0 || !e.value.IsNULL() {
			t.Fatalf("entry %d survived the sweep: %+v", i, e)
		}
	}
}
