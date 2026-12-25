package vm

import (
	"testing"
	"unsafe"
)

// TestDictSmallRoomSameAsCPython checks the dicts that are made with one to
// three items, whose table has room for these alone: they grow, change and
// show their size as in CPython, and an __eq__ that adds items is called as
// often as there.
func TestDictSmallRoomSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys, weakref, gc

def kw(**k): return k
class O: pass
def attrs():
    o = O(); o.a = 1; o.b = 2
    return o.__dict__
MAKE = [lambda: {'a': 1}, lambda: {'a': 1, 'b': 2}, lambda: {'a': 1, 'b': 2, 'c': 3}, lambda: {1: 1}, lambda: {1: 1, 'a': 2}, lambda: {'a': 1, 2: 2},
        lambda: {1: 1, 2: 2, 1.5: 3}, lambda: {(1, 2): 1, None: 2}, lambda: {'a': 1, 'a': 2}, lambda: {1: 1, 1.0: 2, True: 3}, lambda: kw(a=1), lambda: kw(a=1, b=2, c=3),
        lambda: {**{'a': 1}}, lambda: {'a': 1, 'b': 2}.copy(), lambda: {'a': 1}.copy().copy(), lambda: dict({'a': 1, 'b': 2, 'c': 3}), lambda: dict(a=1, b=2),
        lambda: {**{'a': 1}, 'b': 2}, lambda: {'a': 1} | {'b': 2}, lambda: {1: 1}.copy(), lambda: {1: 1, 2: 2, 3: 3}.copy()]
def show(d): return '%r %d' % (d, sys.getsizeof(d))
for i, make in enumerate(MAKE):
    print(i, show(make()))
    d = make(); out = []
    for k in ('x', 'y', 5, 'z', 6, 'w', 7, 'v'):
        d[k] = k; out.append(show(d))
    print(out)
    for k in 'xyz': # str keys alone
        d = make()
        for n in range(12): d[k * (n + 1)] = n; out.append(sys.getsizeof(d))
    print(out[8:])
    d = make(); out = []
    while d:
        out.append(d.popitem()); d['n'] = 1; d['m'] = 2; out.append(show(d)); d.popitem(); d.popitem(); out.append(show(d))
    print(out, show(d))
    d = make()
    for n in range(12): d[n % 3 + 100] = n; del d[n % 3 + 100]; print(show(d), end=' ')
    d = make(); it = iter(d); next(it); d[next(iter(d))] = 9; print(list(it), show(d))
    d = make(); it = iter(d.items())
    try: next(it); d['new'] = 1; next(it)
    except RuntimeError as e: print(e)
    d = make(); d.update(p=1, q=2); print(show(d), show(d.copy()), d == dict(d))
    d = make(); d.setdefault('s', 4); d.setdefault('t', 5); print(show(d)); d.clear(); print(show(d))

# the dict of an instance (C's has another size)
d = attrs()
for i in range(9): d[str(i)] = i; print(list(d.items()))

# dicts that pickle makes: the number of items is known
import pickle
for d in ({'a': 1}, {'a': 1, 'b': 2}, {'a': 1, 'b': 2, 'c': 3}, {'a': 1, 2: 2}, {1: 1, 'b': 2}, {'a': 1, None: 2, 2.5: 3}, dict.fromkeys('abcd'), dict.fromkeys('abcdef'), dict.fromkeys(map(str, range(1500)))):
    for protocol in range(6):
        e = pickle.loads(pickle.dumps(d, protocol))
        print(e == d, list(e) == list(d), sys.getsizeof(e), end=' ')
        for i in range(7): e['n%d' % i] = i; print(sys.getsizeof(e), end=' ')
        print(list(e)[-9:])
# keys that are made by loads and have no hash yet
for n in range(1, 8):
    e = pickle.loads(pickle.dumps({'key number %d' % i: i for i in range(n)}, 4))
    print([e.get('key number %d' % i) for i in range(n + 1)], 'key number ' + str(n - 1) in e, sys.getsizeof(e), end=' ')
    for i in range(9): e['key number %d' % i] = -i
    print(e)
# the same key twice, a dict that has items already, and one that fails
for p in (b'}(X\x01\x00\x00\x00aK\x01X\x01\x00\x00\x00aK\x02u.', b'}(X\x01\x00\x00\x00aK\x01u(X\x01\x00\x00\x00bK\x02X\x01\x00\x00\x00cK\x03u.', b'}(X\x01\x00\x00\x00aK\x01]K\x02u.', b'}(X\x01\x00\x00\x00aK\x01K\x02u.', b'}(u.'):
    try: e = pickle.loads(p); print(show(e)); e['x'] = 1; e['y'] = 2; e[5] = 3; print(show(e))
    except Exception as x: print(type(x).__name__, x)

# keys of several types in a display: the first one gives the kind of the table
class S(str): pass
one, a, b, sa, sb, f = 1, 'a', 'b', S('a'), S('b'), 1.0
for d in ({a: 0, b: 1, sa: 2}, {a: 0, sa: 1}, {a: 0, sb: 1}, {sa: 0, a: 1}, {sa: 0, b: 1}, {sa: 0, a: 1, b: 2}, {a: 0, sa: 1, b: 2}, {a: 0, sa: 1, one: 2}, {a: 0, one: 1}, {a: 0, b: 1, one: 2},
          {a: 0, one: 1, b: 2}, {one: 0, a: 1}, {one: 0, a: 1, b: 2}, {one: 0, f: 1, a: 2}, {one: 0, f: 1}, {a: 0, a: 1, sa: 2}, {sa: 0, sb: 1, a: 2}, {None: 0, a: 1}, {a: 0, None: 1}):
    print(show(d), [type(k).__name__ for k in d], end=' ')
    for i in range(6): d[str(i)] = i; print(sys.getsizeof(d), end=' ')
    print()

# __eq__ of a key of the same hash that adds items while the key is looked up
class K:
    def __init__(self, h, act): self.h, self.act = h, act
    def __hash__(self): return self.h
    def __eq__(self, other):
        global calls
        calls += 1
        if calls < 9: self.act()
        return False
    def __repr__(self): return 'K'
for items in (1, 2, 3):
    for h in (1, hash('a'), hash('b')):
        for change in (lambda d: d.update({7: 1}), lambda d: d.update({7: 1, 8: 1, 9: 1}), lambda d: d.update(q=1), lambda d: d.update(q=1, r=1, s=1, t=1, u=1),
                       lambda d: d.pop('a', None), lambda d: d.clear(), lambda d: None):
            for use in (lambda d, k: d.get(k), lambda d, k: k in d, lambda d, k: d.__setitem__(k, 1), lambda d, k: d.setdefault(k, 1), lambda d, k: d.pop(k, None)):
                for d in ({'a': 1, 'b': 2, 'c': 3}, {'a': 1, 1: 2, 'b': 3}, kw(b=1, a=1)):
                    while len(d) > items: d.popitem()
                    d = d.copy() if items == 2 else d
                    calls = 0
                    r = use(d, K(h, lambda: change(d)))
                    print(r, calls, show(d), end='; ')
    print()

# the small table that a dict has outgrown keeps nothing alive
class V: pass
def outgrown(d):
    r = [weakref.ref(v) for v in d.values()]
    for i in range(7): d[str(i)] = i
    for k in list(d)[:len(r)]: del d[k]
    gc.collect()
    return [x() for x in r]
print(outgrown({'a': V()}), outgrown({'a': V(), 'b': V(), 'c': V()}), outgrown(kw(a=V(), b=V())), outgrown({1: V(), 2: V()}), outgrown({'a': V()}.copy()))
`)
}

// TestDictSmallRoom checks that the table of a dict of one to three items is
// small, and that it gets all its room when an item comes, with the same
// indices.
func TestDictSmallRoom(t *testing.T) {
	ts := newTestThreadState(t)
	items := []Value{}
	for i, s := range []string{"a", "b", "c", "d", "e"} {
		items = append(items, PyUnicode_InternFromString(ts, s).value(), MakeInt(int64(i)))
	}
	for n := 1; n <= 5; n++ {
		d := asDict(mustOK(t, ts, dictFromPairs(ts, items[:2*n])))
		dk := d.maKeys
		want := 5
		if n <= dictSmallRoom {
			want = n
		}
		if int(dk.dkRoom) != want || int(dk.dkUsable) != 5-n || int(dk.dkNentries) != n || dk.dkLog2Size != 3 {
			t.Errorf("%d items: room for %d, want %d, usable %d", n, dk.dkRoom, want, dk.dkUsable)
		}
		version := d.maVersion
		if n == 5 {
			continue
		}
		if PyDict_SetItem(ts, d.value(), items[8], items[9]) != 0 {
			t.Fatal("PyDict_SetItem failed")
		}
		if d.maKeys.dkRoom != 5 || int(d.maKeys.dkUsable) != 4-n || int(d.maKeys.dkNentries) != n+1 || d.maVersion == version {
			t.Errorf("%d items and one more: room for %d, usable %d, version %d after %d", n, d.maKeys.dkRoom, d.maKeys.dkUsable, d.maVersion, version)
		}
		if n <= dictSmallRoom {
			if d.maKeys == dk || !dk.key(0).IsNULL() || !dk.slot(n-1).meValue.IsNULL() {
				t.Errorf("%d items and one more: the old table was not left empty", n)
			}
		}
		for i := 0; i < n; i++ {
			if v := PyDict_GetItem(ts, d.value(), items[2*i]); !Is(v, items[2*i+1]) {
				t.Errorf("%d items and one more: item %d is %v", n, i, v)
			}
		}
	}
	for _, x := range []struct {
		table      string
		size, most uintptr // the size class
	}{
		{"1 str", unsafe.Sizeof(dictKeysWith[[8]int8, [1]PyDictUnicodeEntry]{}), 64},
		{"2 strs", unsafe.Sizeof(dictKeysWith[[8]int8, [2]PyDictUnicodeEntry]{}), 96},
		{"3 strs", unsafe.Sizeof(dictKeysWith[[8]int8, [3]PyDictUnicodeEntry]{}), 112},
		{"5 strs", unsafe.Sizeof(dictKeysWith[[8]int8, [5]PyDictUnicodeEntry]{}), 160},
		{"10 strs", unsafe.Sizeof(dictKeysWith[[16]int8, [10]PyDictUnicodeEntry]{}), 288},
		{"21 strs", unsafe.Sizeof(dictKeysWith[[32]int8, [21]PyDictUnicodeEntry]{}), 576 - 8}, // and Go's header
		{"1 key", unsafe.Sizeof(dictKeysWith[[8]int8, [1]PyDictKeyEntry]{}), 80},
		{"5 keys", unsafe.Sizeof(dictKeysWith[[8]int8, [5]PyDictKeyEntry]{}), 208},
		{"21 keys", unsafe.Sizeof(dictKeysWith[[32]int8, [21]PyDictKeyEntry]{}), 768 - 8},
	} {
		if x.size > x.most {
			t.Errorf("a table for %s has %d bytes, want at most %d", x.table, x.size, x.most)
		}
	}
}
