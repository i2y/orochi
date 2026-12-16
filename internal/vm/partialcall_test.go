package vm

import "testing"

// Calls of a functools.partial, whose arguments partial_vectorcall puts in
// an array on its stack (C's small_stack) when they fit and on the heap when
// they do not: placeholders, keywords, a callee that keeps its arguments, a
// generator, methods, errors and recursion through a partial.

func TestPartialCallSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import gc
from functools import partial, Placeholder as _

def f3(a, b, c): return (a, b, c)
def fv(*a, **k): return (a, sorted(k.items()))
def gen(a, b, c):
    yield a; yield b; yield c

p = partial(f3, 1, 2)
print(p(3), [p(i) for i in range(3)])
print(partial(f3, 1)(2, 3), partial(f3)(1, 2, 3), partial(f3, 1, 2, 3)())
print(partial(fv, 1, 2, 3)(4, 5, 6, x=1), partial(fv, 1)(2, 3, 4, 5, 6, 7))
print(partial(fv, 1, 2)(3, 4, 5), partial(fv, 1, 2)(3, 4, 5, 6))
print(partial(f3, _, 2)(1, 3), partial(f3, _, _, 3)(1, 2), partial(fv, _, 2, _, 4)(1, 3, 5, 6, 7, z=0))
print(partial(max, 1, 2)(3), partial(sorted, [3, 1, 2])(reverse=True), partial(dict, a=1)(b=2))

saved = []
class Keep:
    def __init__(self, *a): saved.append(a)
for i in range(3):
    partial(Keep, i, i + 1)(i + 2)
    partial(Keep, i, i + 1, i + 2, i + 3)(i + 4, i + 5)
gc.collect()
print(saved)

print(list(partial(gen, 1, 2)(3)))
gens = [partial(gen, i, i)(i) for i in range(3)]
gc.collect()
print([list(g) for g in gens])

class M:
    def m(self, a, b, c): return (type(self).__name__, a, b, c)
o = M()
print(partial(o.m, 1)(2, 3), partial(M.m, o, 1, 2)(3))

for call in (lambda: partial(f3, 1, 2)(3, 4), lambda: partial(f3, _, 2)()):
    try:
        call()
    except TypeError as e:
        print('TypeError', e)

def down(n):
    return n if n == 0 else pdown(n - 1)
pdown = partial(down)
print(pdown(50))
def up(n): return pup(n + 1)
pup = partial(up)
try:
    pup(0)
except RecursionError:
    print('RecursionError')
print('end')
`)
}
