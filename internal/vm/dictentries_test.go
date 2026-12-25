package vm

import (
	"testing"
)

// TestDictEntriesModel compares with CPython what dicts hold after random
// operations with keys of all kinds: a table of str keys has other entries than
// one of mixed keys, and a dict goes from one to the other in the middle of the
// operations. The keys that are objects have hashes of strs and ints in the dict,
// and some change the dict when they are compared.
func TestDictEntriesModel(t *testing.T) {
	checkSameAsCPython(t, dictModel+`
for seed in range(60): run(seed, ('str',), 400)
for seed in range(60, 120): run(seed, ('str', 'str', 'str', 'str', 'sub', 'int', 'float', 'tuple', 'same'), 400)
for seed in range(120, 180): run(seed, ('int', 'neg', 'float', 'big', 'tuple'), 400)
for seed in range(180, 260): run(seed, ('str', 'str', 'str', 'hostile'), 150)
for seed in range(260, 300): run(seed, ('str', 'int', 'hostile', 'same'), 150)
`)
}

const dictModel = `
from collections import OrderedDict, defaultdict
# LCG: random's import is not what this tests
class Rand:
    def __init__(self, seed): self.x = seed * 7919 + 1
    def __call__(self, n):
        self.x = (self.x * 6364136223846793005 + 1442695040888963407) & 0xffffffffffffffff
        return (self.x >> 33) % n
class Sub(str): pass
class Same:
    def __init__(self, h, n): self.h, self.n = h, n
    def __hash__(self): return self.h
    def __eq__(self, other): return isinstance(other, Same) and self.n == other.n
    def __repr__(self): return 'S%d' % self.n
class Hostile:
    def __init__(self, h, change): self.h, self.change = h, change
    def __hash__(self): return self.h
    def __eq__(self, other):
        change, self.change = self.change, None
        if change: change()
        return False
    def __repr__(self): return 'H'
def show(d):
    out = []
    for k, v in d.items(): out.append((type(k).__name__, k if type(k) is not str else k + '.', v))
    return out
def run(seed, kinds, steps):
    r = Rand(seed)
    size = (3, 5, 9, 20, 45, 90, 180, 400)[r(8)]
    # C's OrderedDict.pop does not survive a key that clears the dict.
    d = [{}, {}, {}, defaultdict(int), {} if 'hostile' in kinds else OrderedDict()][r(5)]
    def key():
        kind, i = kinds[r(len(kinds))], r(size)
        if kind == 'str': return 'k%d' % i
        if kind == 'sub': return Sub('k%d' % i)
        if kind == 'int': return i
        if kind == 'neg': return i - size // 2
        if kind == 'float': return i / 2
        if kind == 'big': return (1 << 70) + i
        if kind == 'tuple': return (i, 'k%d' % i)
        h = [i, hash('k%d' % i), hash((i, 'k%d' % i))][r(3)]
        if kind == 'same': return Same(h, i)
        what, n = r(8), r(size)
        def change():
            if what == 0: d.clear()
            elif what == 1: d['k%d' % n] = 'c'
            elif what == 2: d.pop('k%d' % i, None)
            elif what == 3: d[n] = 'c'
            elif what == 4: d.clear(); d[n] = 'c'; d['k%d' % n] = 'c'
            elif what == 5: d.update({'n%d' % j: j for j in range(n)})
            elif what == 6: d.clear(); d.update({'k%d' % j: 'n' for j in range(size)})
        return Hostile(h, change)
    log = 0
    def note(x):
        nonlocal log
        log = (log * 31 + sum(map(ord, repr(x)))) % (1 << 61)
    for step in range(steps):
        op = r(24)
        k = key()
        try:
            if op < 8: d[k] = step
            elif op < 11: note(d.pop(k, None))
            elif op == 11: note(d.setdefault(k, step))
            elif op == 12: note(d.get(k))
            elif op == 13: note(k in d)
            elif op == 14: del d[k]
            elif op == 15: note(d.popitem())
            elif op == 16:
                other = {key(): -step for i in range(r(6))}
                d.update(other); note(show(other))
            elif op == 17: note(show(d | {k: 0})); note(show({k: 0} | d))
            elif op == 18: d = d.copy(); note(show(d))
            elif op == 19: note((list(d), list(d.values()), list(reversed(d.items()))))
            elif op == 20: note((d == d.copy(), dict(d) == d, d == {**d, 'z': 1}))
            elif op == 21: note(show(dict.fromkeys(d, step))); note(d.__sizeof__())
            elif op == 22:
                e = {x: y for x, y in d.items()}; note(show(e)); note(e.__sizeof__())
                for x in d: note(d.get(x) if type(x) is not Hostile else 0)
            elif op == 23 and r(6) == 0: d.clear()
        except (KeyError, RuntimeError) as e:
            note(type(e).__name__)
        note(len(d))
    print(seed, len(d), log, show(d)[:3])
`

// TestDictTooManyEntries checks that a table that would have more entries than
// its counts can hold is refused, before anything is allocated for it.
func TestDictTooManyEntries(t *testing.T) {
	ts := newTestThreadState(t)
	if room := USABLE_FRACTION(1 << dictMaxLog2Size); room >= dictMaxEntries || 2*room < dictMaxEntries {
		t.Errorf("the largest table has %d entries", room)
	}
	for _, unicode := range []bool{false, true} {
		for _, log2 := range []uint8{dictMaxLog2Size + 1, 40, 63, 64, 255} {
			d := asDict(PyDict_New())
			if PyDict_SetItem(ts, d.value(), PyUnicode_FromString("a"), Py_None) != 0 {
				t.Fatal("PyDict_SetItem failed")
			}
			keys := d.maKeys
			if dictresize(ts, d, log2, unicode) != -1 || !PyErr_ExceptionMatches(ts, PyExc_MemoryError) {
				t.Errorf("a table of 2**%d slots: no MemoryError", log2)
			}
			PyErr_Clear(ts)
			if d.maKeys != keys || d.maUsed != 1 {
				t.Errorf("a table of 2**%d slots: the dict has changed", log2)
			}
		}
	}
}
