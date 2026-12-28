package gentest_test

import "testing"

// TestDeques checks the code for collections.deque (../testdata/gen/deques.py):
// it prints what the interpreter prints, also where the deque is empty, an item
// is of another type or the code changes the deque it loops over.
func TestDeques(t *testing.T) {
	_, c := kernelCompare(t, `
import deques
from collections import deque

def show(name, *args):
    try:
        r = getattr(deques, name)(*args)
    except Exception as e:
        r = f'{type(e).__name__}: {e}'
    print(name, args, r)

class Odd:
    def __eq__(self, other):
        print('eq')
        return True
    def __repr__(self):
        return 'Odd'

nan = float('nan')
# A block has 64 items.
sizes = [0, 1, 2, 3, 31, 32, 33, 63, 64, 65, 66, 127, 128, 129, 200, 1000]
lists = [list(range(n)) for n in sizes]
odd = [['a'], [1.5, 2], [1, 'a', 3], [None], [True, False], [2**70, 1], [1, 2**70], [Odd(), 1, Odd()], [1, Odd()], [nan, nan]]
for n in sizes:
    show('there_and_back', n)
    show('josephus', n, 3)
    show('queue', n)
    for most in 0, 1, 5, 64, 100, -1, 2**62:
        show('ring', n, most)
for v in lists + odd:
    for name in 'of', 'loops', 'changed', 'nested':
        show(name, v)
    for n in 0, 1, -1, 5, 64, 65, -200, 2**62:
        show('changes', v, n)
        show('bounded', v, n)
    for i in 0, 1, -1, 32, 64, -64, 65, 999, 2**62, -2**63:
        show('items', v, i, 5)
    show('of_floats', [float(x) if isinstance(x, int) else x for x in v], 70)
for t in (), (1, 2, 3), (1, 'a'):
    for n in 0, 2, -1:
        show('made', 'xyz', t, n)
show('bfs', 0, 0)
show('bfs', 12, 9)
for a in 1, 'a', None, 1.5, [1], Odd():
    for b in 2, 2.5, None:
        show('mixed', a, b)

class Sub(deque):
    def append(self, x):
        print('append', x)
    def pop(self):
        return 5

show('total', deque([1, 2, 3]))
show('total', deque([1, 'a', 3]))
show('total', Sub())
show('total', [4, 5])
show('loose', deque(), 1)
show('loose', deque([1, 2], 2), 3)
show('loose', Sub([1, 2]), 3)
show('loose', [1], 3)

# Another object under the name.
class Fake(list):
    def append(self, x):
        super().append(x + 1)
    def popleft(self):
        return self.pop(0)
    def copy(self):
        return Fake(self)
old, deques.deque = deques.deque, Fake
show('there_and_back', 5)
show('queue', 5)
deques.deque = old
show('there_and_back', 5)
show('queue', 5)
`)
	aotCheckRan(t, c, funcIndex("deques.there_and_back"), funcIndex("deques.ring"), funcIndex("deques.of"), funcIndex("deques.changes"),
		funcIndex("deques.loops"), funcIndex("deques.bfs"), funcIndex("deques.josephus"), funcIndex("deques.queue"), funcIndex("deques.items"))
}
