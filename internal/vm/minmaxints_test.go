package vm

import "testing"

// TestMinMaxOfInts compares min() and max() of one container, also of what is no int of
// a machine word among them.
func TestMinMaxOfInts(t *testing.T) {
	checkSameAsCPython(t, `
class L(list):
    def __iter__(self): return iter((7, 8))
class I(int):
    def __lt__(self, other): return True
    __gt__ = __lt__
    def __repr__(self): return "I%d" % int(self)
def show(f, *a, **k):
    try: r = f(*a, **k)
    except Exception as e: r = e
    return type(r).__name__, str(r)
big = 2**63
items = [[], [3], [3, 1, 2], [1, 2, 3], [-1, -5, 4], [2, 2], [True, 0], [0, True], [1, 1.0], [1.0, 1], [1, True], [2, 1.5], [1, "a"], ["a", 1], [None], [1, None],
    [big, 1], [1, big], [-big, 1], [-big, big - 1, 0], [-big - 1, 0], [1, I(5), 3], [I(5), 1], [0, float("nan"), 1], [(1, 2), (0, 5)], list(range(70000)), list(range(70000, 0, -1))]
for x in items:
    for kind in (list, tuple, L, set, frozenset, iter):
        try: c = kind(x)
        except TypeError: continue
        for f in (min, max):
            if kind is iter: print(show(f, iter(x)), show(f, iter(x), key=None), show(f, iter(x), default=9))
            else: print(show(f, c), show(f, c, key=None), show(f, c, key=lambda v: 0), show(f, c, default=9), show(f, *x[:5]))
for d in ({3: 1, 2: 5}, {3: 1, 2: 5}.values(), range(5, 9), b"cab", "cab"): print(show(min, d), show(max, d))
s = set(range(100))
for i in range(90): s.discard(i)
print(min(s), max(s), show(min), show(min, 5), show(max, [1], bad=2))
`)
}
