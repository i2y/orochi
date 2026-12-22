package vm

import "testing"

// TestEmptyDeque: a deque gets its first block with its first item, and
// everything else that can be done with an empty one works without it.
func TestEmptyDeque(t *testing.T) {
	checkSameAsCPython(t, `
import copy, gc, pickle, sys
from collections import deque
def run(name, f, *make):
    d = deque(*make)
    try: r = f(d)
    except Exception as e: r = (type(e).__name__, str(e))
    if hasattr(r, "__next__"): r = list(r)
    print(name, r, d, len(d), sys.getsizeof(d))
    try: d.append(1); d.appendleft(2); d.extend([3, 4]); d.extendleft([5]); print("  ", d, list(d), list(reversed(d)))
    except Exception as e: print("  ", type(e).__name__, e)
fs = dict(pop=lambda d: d.pop(), popleft=lambda d: d.popleft(), clear=lambda d: d.clear(), copy=lambda d: d.copy(), copy2=copy.copy, deepcopy=copy.deepcopy,
    count=lambda d: d.count(1), index=lambda d: d.index(1), index2=lambda d: d.index(1, 0, 200), index3=lambda d: d.index(1, -200, 200), remove=lambda d: d.remove(1), insert=lambda d: d.insert(5, "i"), insert0=lambda d: d.insert(0, "i"),
    rotate=lambda d: d.rotate(3), rotate2=lambda d: d.rotate(-3), reverse=lambda d: d.reverse(), iter=iter, reversed=reversed, contains=lambda d: 1 in d, bool=bool,
    get=lambda d: d[0], get1=lambda d: d[-1], set=lambda d: d.__setitem__(0, 1), delete=lambda d: d.__delitem__(0), eq=lambda d: d == deque(), lt=lambda d: d < deque([1]), add=lambda d: d + d,
    add2=lambda d: d + deque([1]), iadd=lambda d: d.__iadd__([]), iadd2=lambda d: d.__iadd__(d), mul=lambda d: d * 3, imul=lambda d: d.__imul__(3), imul0=lambda d: d.__imul__(0), extend=lambda d: d.extend([]), extendself=lambda d: d.extend(d),
    pickle=lambda d: pickle.loads(pickle.dumps(d)), reduce=lambda d: d.__reduce__()[:3], referents=lambda d: [x for x in gc.get_referents(d) if x is not deque], init=lambda d: d.__init__(), init2=lambda d: d.__init__([7]), repr=repr,
    cleared=lambda d: (d.append(1), d.clear(), d.copy(), list(d)), popped=lambda d: (d.append(1), d.pop(), d.popleft() if d else None), hint=lambda d: iter(d).__length_hint__(), match=lambda d: [1 for _ in [d] if not d])
for k, f in fs.items():
    run(k, f); run(k + " maxlen 0", f, [], 0); run(k + " maxlen 2", f, (), 2)
d = deque(); i, r = iter(d), reversed(d); d.append(1)
for x in i, r:
    try: print(next(x))
    except RuntimeError as e: print(e)
i = iter(deque()); print(list(i), list(i), pickle.loads(pickle.dumps(i)).__length_hint__())
class D(deque):
    def __init__(self): pass
x = D(); print(x, len(x), x.maxlen); x.append(1); print(x)
d = deque(range(200)); it = iter(d); next(it); d.clear()
try: next(it)
except RuntimeError as e: print(e)
for n in range(200): d.append(n); d.appendleft(-n)
print(sum(d), len(d)); d *= 0; print(d, d.copy()); d += "ab"; print(d)
`)
}
