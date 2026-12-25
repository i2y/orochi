package vm

import (
	"strconv"
	"testing"
	"unsafe"
)

// TestDictCopySameAsCPython checks the copies of dicts that
// clone_combined_dict_keys makes (dict.copy(), dict(d), {**d}, d | {},
// copy.copy): what they hold, their order, their independence from the
// original, their __sizeof__ and their growth, for tables of every size
// that is allocated as one block, and after deletions, which a clone
// copies with its dummies.
func TestDictCopySameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import copy, sys

def show(tag, d):
    print(tag, len(d), list(d.items())[:12], sys.getsizeof(d))

# every size: 8, 16, 32 slots, and larger ones, with str, int and mixed keys
for n in (0, 1, 2, 5, 6, 10, 11, 21, 22, 40, 100):
    for kind in ("str", "int", "mixed"):
        if kind == "str":
            keys = ["k%d" % i for i in range(n)]
        elif kind == "int":
            keys = list(range(n))
        else:
            keys = [("k%d" % i) if i % 2 else i for i in range(n)]
        d = {k: i for i, k in enumerate(keys)}
        for name, c in (("copy", d.copy()), ("dict", dict(d)), ("star", {**d}), ("or", d | {}),
                        ("cp", copy.copy(d)), ("upd", {} ), ("fromkeys", dict.fromkeys(keys))):
            if name == "upd":
                c.update(d)
            ok = c == d and list(c) == list(d) and c is not d
            ok = ok and sys.getsizeof(c) == sys.getsizeof(d)
            # independence both ways, and growth after the copy
            c["new"] = 1
            c[keys[0] if keys else "z"] = "changed"
            ok = ok and ("new" not in d) and (not keys or d[keys[0]] == 0)
            d["other"] = 2
            ok = ok and ("other" not in c)
            del d["other"]
            for i in range(30):
                c["g%d" % i] = i
            ok = ok and len(c) >= 30
            if not ok:
                print("FAIL", kind, n, name)
        print(kind, n, sys.getsizeof(d), sys.getsizeof(d.copy()))

# deletions leave dummies: a copy of such a dict (clean or not) behaves the same
d = {i: i for i in range(5)}
del d[1]; del d[3]
c = d.copy()
show("del5", c); c[1] = "a"; c[3] = "b"; show("del5+", c)
d = {"k%d" % i: i for i in range(10)}
for i in range(0, 10, 3):
    del d[i if False else "k%d" % i]
c = d.copy(); show("del10", c)
for i in range(30):
    c["x%d" % i] = i
show("del10+", c)
d = {i: i for i in range(20)}
for i in range(15):
    del d[i]
c = d.copy(); show("del20", c); show("del20o", d)

# a copy of a subclass instance is an exact dict; the override of items/keys is not used
class D(dict):
    def keys(self): raise RuntimeError("keys")
    def __iter__(self): raise RuntimeError("iter")
class E(dict):
    pass
e = E(a=1, b=2)
print(type(e.copy()), type(dict(e)), type({**e}), e.copy())
try:
    dict(D(a=1))
except RuntimeError as exc:
    print("RuntimeError", exc)
try:
    print(D(a=1).copy())
except RuntimeError as exc:
    print("RuntimeError", exc)

# the copy is not affected by mutation of values (shallow) and keeps identities
v = [1]
d = {"a": v, "b": v}
c = d.copy()
v.append(2)
print(c["a"] is v, c["b"] is v, c)

# iteration while copying a dict that changes (keys with __eq__ / __hash__ side effects)
class K:
    def __init__(self, n): self.n = n
    def __hash__(self): return self.n
    def __eq__(self, o): return isinstance(o, K) and self.n == o.n
    def __repr__(self): return "K%d" % self.n
d = {K(i): i for i in range(7)}
c = d.copy()
print(c, K(3) in c, c[K(5)], sys.getsizeof(c))
`)
}

// TestCloneCombinedDictKeys checks the clone of a table at the Go level:
// equal contents, no shared storage, and for the tables of 8, 16 and 32
// slots one allocation that holds the header, the indices and the entries
// (as new_keys_object makes them), so that a copy costs one allocation.
func TestCloneCombinedDictKeys(t *testing.T) {
	ts := &ThreadState{}
	for k, n := range []int{1, 2, 3, 5, 6, 10, 11, 21, 22, 50, 85, 86, 200, 43690, 43691, 1, 2, 3, 5, 6, 10, 11, 21, 22, 50, 85, 86, 200, 43690, 43691} {
		strs := k >= 15
		d := PyDict_New()
		for i := 0; i < n; i++ {
			key := MakeInt(int64(i))
			if strs {
				key = PyUnicode_FromString(strconv.Itoa(i))
			}
			if PyDict_SetItem(ts, d, key, MakeInt(int64(i*2))) != 0 {
				t.Fatalf("SetItem failed")
			}
		}
		orig := asDict(d)
		keys := clone_combined_dict_keys(orig)
		ok := orig.maKeys
		if keys == ok || keys.dkLog2Size != ok.dkLog2Size || keys.dkKind != ok.dkKind ||
			keys.dkUsable != ok.dkUsable || keys.dkNentries != ok.dkNentries ||
			keys.dkLog2IndexBytes != ok.dkLog2IndexBytes {
			t.Errorf("n=%d: header differs: %+v vs %+v", n, keys, ok)
			continue
		}
		if DK_IS_UNICODE(ok) != strs {
			t.Fatalf("n=%d: kind %d", n, ok.dkKind)
		}
		// A copy of a small table has room for one more item, not for all.
		want := int(ok.dkRoom)
		if n < dictSmallRoom {
			want = n + 1
		}
		if int(keys.dkRoom) != want || keys.dkIndices == ok.dkIndices {
			t.Errorf("n=%d: table lengths differ", n)
			continue
		}
		for i := range min(want, int(ok.dkRoom)) {
			if !Is(keys.key(i), ok.key(i)) || !Is(keys.slot(i).meValue, ok.slot(i).meValue) {
				t.Errorf("n=%d: entry %d differs", n, i)
			}
			if !strs && DK_ENTRIES(keys)[i].meHash != DK_ENTRIES(ok)[i].meHash {
				t.Errorf("n=%d: hash %d differs", n, i)
			}
		}
		for i := range uint(1) << ok.dkLog2Size {
			if dictkeys_get_index(keys, i) != dictkeys_get_index(ok, i) {
				t.Errorf("n=%d: index %d differs", n, i)
			}
		}
		if keys.dkEntries == ok.dkEntries {
			t.Errorf("n=%d: entries shared", n)
		}
		keys.slot(0).meValue = MakeInt(-1)
		if ok.slot(0).meValue.smallInt() == -1 {
			t.Errorf("n=%d: a change of the clone reached the original", n)
		}
		// one allocation for the tables of 8, 16 and 32 slots
		small := ok.dkLog2Size <= 5
		start := uintptr(unsafe.Pointer(keys))
		inBlock := func(p unsafe.Pointer) bool {
			a := uintptr(p)
			return a >= start && a < start+4096
		}
		together := inBlock(keys.dkEntries) && inBlock(keys.dkIndices)
		if small && ok.dkKind != DICT_KEYS_SPLIT && !together {
			t.Errorf("n=%d: the clone is not one allocation", n)
		}
		// the original and the clone both still work as tables
		last := MakeInt(int64(n - 1))
		if strs {
			last = PyUnicode_FromString(strconv.Itoa(n - 1))
		}
		if got := PyDict_GetItem(ts, d, last); got.smallInt() != int64((n-1)*2) {
			t.Errorf("n=%d: original lookup gives %v", n, got)
		}
	}
}
