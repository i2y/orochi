package vm

import (
	"fmt"
	"strings"
	"testing"
)

// TestDequeListRandom compares lists made from deques of all shapes (rotated,
// bounded, with items taken from both ends, empty again) and lists extended by
// them, their size in memory included, the join of a deque, also of a subclass
// with its own iterator and with items that are no strs, and replace of one
// character with and without a match.
func TestDequeListRandom(t *testing.T) {
	for seed := range 3 {
		src := fmt.Sprintf("seed = %d\n", seed) + dequeListProgram
		checkSameAsCPython(t, src)
		if out, stderr, _ := runOrochi(src); !strings.HasSuffix(out, "end\n") {
			t.Errorf("seed %d: the program did not reach its end:\n%s", seed, stderr)
		}
	}
}

const dequeListProgram = `
import random, sys
from collections import deque
r = random.Random(seed)
log = []

class Sub(deque): pass
class Iter(deque):
    def __iter__(self):
        log.append('iter')
        return iter(['own', 'items'])
class Len(deque):
    def __len__(self):
        log.append('len')
        return 3
class Str(str): pass

WORDS = ['', 'a', 'bc', '\xe9', '\u65e5\u672c', 'x\U0001f600', 'a longer piece of text', Str('sub')]

def build():
    n = r.choice([0, 1, 2, 5, 63, 64, 65, 127, 128, 200])
    d = r.choice([deque, deque, deque, Sub, Iter, Len])((r.choice(WORDS) for _ in range(n)), r.choice([None, None, n, 7]))
    for _ in range(r.randrange(6)):
        x = r.randrange(6)
        if x == 0: d.rotate(r.randrange(-70, 70))
        elif x == 1: d.extendleft(r.choices(WORDS, k=r.randrange(70)))
        elif x == 2: d.extend(r.choices(WORDS, k=r.randrange(70)))
        elif x == 3:
            for _ in range(r.randrange(70)):
                if deque.__len__(d): d.popleft()
        elif x == 4:
            for _ in range(r.randrange(70)):
                if deque.__len__(d): d.pop()
        elif r.random() < .2: d.append(r.choice([1, None, b'x']))
    return d

def ask(f):
    log.clear()
    try: v = f()
    except Exception as e: v = type(e).__name__, str(e)
    print(ascii(v), log)

def extended(l, d):
    l.extend(d)
    a = sys.getsizeof(l)
    l.append(0)
    return l, a, sys.getsizeof(l)

def assigned(l, d):
    l[1:2] = d
    return l, sys.getsizeof(l)

for i in range(250):
    d = build()
    ask(lambda: (list(d), sys.getsizeof(list(d))))
    m = r.randrange(20)
    ask(lambda: extended([None] * m, d))
    ask(lambda: assigned([None] * m, d))
    ask(lambda: tuple(d))
    ask(lambda: r.choice(WORDS).join(d))
    ask(lambda: ''.join(iter(d)))
    ask(lambda: b''.join(d))
    ask(lambda: ', '.join(r.choice(WORDS)))
    l = list(d)
    d.append('later')
    print(len(l), l[-1:] == ['later'])

for i in range(3000):
    n = r.choice([0, 1, 2, 3, 7, 8, 9, 15, 16, 17, 30, 40])
    s = ''.join(r.choices(r.choice(['ab<', 'a<&', 'a\xe9<', 'ab\u65e5', 'abcdefgh']), k=n))
    if r.random() < .1: s = Str(s)
    old, new = r.choice(['<', '&', 'a', '\xe9', '\u65e5', '', 'ab', Str('<')]), r.choice(['', '&lt;', 'x', '\u65e5', '<'])
    v = s.replace(old, new, *r.choice([(), (), (0,), (1,), (-1,)]))
    print(ascii(v), v is s, type(v).__name__)
    try: s.replace(old, 1)
    except TypeError as e: print(e)
print('end')
`
