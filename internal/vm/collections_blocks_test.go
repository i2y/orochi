package vm

import (
	"fmt"
	"strings"
	"testing"
)

// TestDequeBlocks compares what a deque does with all items of a block at once
// (collections_blocks.go): it gets the items of lists, tuples, ranges and other
// deques, is copied, and is compared with one whose items lie at other places
// of its blocks. Iterators see whether the deque changed.
func TestDequeBlocks(t *testing.T) {
	for seed := range 3 {
		src := fmt.Sprintf("seed = %d\n", seed) + dequeBlocksProgram
		checkSameAsCPython(t, src)
		if out, stderr, _ := runOrochi(src); !strings.HasSuffix(out, "end\n") {
			t.Errorf("seed %d: the program did not reach its end:\n%s", seed, stderr)
		}
	}
}

const dequeBlocksProgram = `
import random
from collections import deque
r = random.Random(seed)

class Eq:
    def __init__(self, x): self.x = x
    def __eq__(self, other):
        log.append(self.x)
        return NotImplemented if self.x > 5 else self.x % 2 == 0
    def __repr__(self): return f'Eq({self.x})'
class Int(int): pass

log = []
nan = float('nan')
SIZES = [0, 1, 2, 31, 32, 33, 63, 64, 65, 127, 128, 129, 300]
ODD = [1.0, -0.0, 0.0, nan, 'a', 'b\xe9', 2**70, 2**70 + 1, None, (1, 2), Eq(4), Eq(3), Eq(7), Int(3), True, b'x']

def source(n):
    k = r.randrange(7)
    a, step = r.randrange(-300, 300), r.choice([1, 1, 2, -3])
    x = range(a, a + n * step, step)
    if k == 0: return x
    if k == 1: return list(x)
    if k == 2: return tuple(x)
    if k == 3: return deque(x)
    if k == 4: return deque(x, n + 3)
    if k == 5: return iter(x)
    return range(2**63 - n // 2, 2**63 - n // 2 + n)

def moved(d):
    'an equal deque whose items lie at other places'
    e = deque(maxlen=d.maxlen)
    for _ in range(r.randrange(130)): e.append(0)
    e.rotate(r.randrange(-5, 5))
    for _ in range(r.randrange(20)):
        if e: e.popleft()
    n = len(e)
    e.extend(list(d) if r.random() < .5 else tuple(d))
    for _ in range(n):
        if len(e) > len(d): e.popleft()
    return e

def ask(f):
    log.clear()
    try: x = f()
    except Exception as e: x = (type(e).__name__, str(e))
    return x, log[:]

for turn in range(150):
    d = deque(source(r.choice(SIZES)), r.choice([None, None, None, 0, 3, 64, 100]))
    for _ in range(r.randrange(5)):
        k = r.randrange(8)
        it, back = iter(d), reversed(d)
        if k == 0: d.extend(source(r.choice(SIZES)))
        elif k == 1: d.extend(d)
        elif k == 2: d.extendleft(source(r.choice(SIZES)))
        elif k == 3: d += source(r.choice(SIZES))
        elif k == 4:
            for _ in range(r.randrange(200)):
                if d: d.pop()
        elif k == 5:
            for _ in range(r.randrange(200)):
                if d: d.popleft()
        elif k == 6:
            for _ in range(r.randrange(200)): d.append(d.popleft() if d else 5)
        else:
            for _ in range(r.randrange(200)): d.appendleft(d.pop() if d else 5)
        print(k, len(d), ask(lambda: sum(1 for _ in it)), ask(lambda: sum(1 for _ in back)))
    for _ in range(r.randrange(4)):
        if d: d[r.randrange(len(d))] = r.choice(ODD)
    c, m = d.copy(), moved(d)
    print(len(c), c.maxlen, ask(lambda: d == c), ask(lambda: d != c), ask(lambda: d == m), ask(lambda: m != d), ask(lambda: d < m), ask(lambda: d >= m))
    if m:
        m[r.randrange(len(m))] = r.choice(ODD + [77])
        print(ask(lambda: d == m), ask(lambda: m == d), ask(lambda: d != m))
    c.append(1)
    c.appendleft(2)
    print(ask(lambda: c == d), hash(tuple(map(str, list(c)))) == hash(tuple(map(str, c))), len(d), list(map(str, c)) == list(map(str, [c[i] for i in range(len(c))])))
    print(list(map(str, d))[:5], list(map(str, reversed(d)))[:5])
print('end')
`
