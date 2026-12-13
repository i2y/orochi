package vm

import "testing"

// Differential tests of evalFast's exact tuple, bytes, bytearray and str
// iterator forms of FOR_ITER. They cover mutation during iteration,
// exhaustion, iterator state methods, subclasses, __iter__ overrides and
// the non-ASCII characters that still need the generic allocating path.
func TestIteratorFastPathsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def show(label, f):
    try:
        print(label, f())
    except BaseException as e:
        print(label, type(e).__name__, str(e))

# Exact iterators, exhaustion and reuse.
for obj in [(1, 'x', None), b'abc', bytearray(b'abc'), 'abc', 'é€😀']:
    it = iter(obj)
    vals = []
    while True:
        try:
            vals.append(next(it))
        except StopIteration:
            break
    print('iter', type(obj).__name__, vals, list(it), it.__length_hint__())

# Length hints and setstate positions observe the same index and sequence
# fields the fast path updates.
for obj in [(1, 2, 3, 4, 5, 6), b'abcdef', bytearray(b'abcdef'), 'abcdef']:
    it = iter(obj)
    print('state0', type(obj).__name__, next(it), it.__length_hint__())
    it.__setstate__(4)
    print('state4', type(obj).__name__, list(it), it.__length_hint__())
    it.__setstate__(99)
    print('state99', type(obj).__name__, list(it), it.__length_hint__())
    it.__setstate__(-5)
    print('stateneg', type(obj).__name__, list(it), it.__length_hint__())

# bytearray iteration is live: writes are visible, appends extend it, and
# shrinking it ends iteration at the current size.
ba = bytearray(b'ab')
out = []
it = iter(ba)
try:
    for x in it:
        out.append(x)
        if x == ord('a'):
            ba[0] = ord('z')
        if x == ord('b'):
            ba.extend(b'cd')
        if x == ord('c'):
            del ba[:1]
        if len(out) > 8:
            break
except Exception as e:
    out.append(type(e).__name__)
print('ba-mutate', out, ba)

ba = bytearray(b'abcd')
out = []
it = iter(ba)
try:
    for x in it:
        out.append(x)
        if len(out) == 1:
            del ba[1:]
        if len(out) > 5:
            break
except Exception as e:
    out.append(type(e).__name__)
print('ba-shrink', out, ba)

# Iterators created before a resize failure remain valid; the resize error
# itself belongs to the bytearray operation, not to FOR_ITER.
ba = bytearray(b'abc')
view = memoryview(ba)
show('resize-exported', lambda: ba.append(1))
view.release()
print('after-release', list(ba))

# Subclasses use their inherited exact iterators. Overridden __iter__ is
# selected before FOR_ITER and keeps its own generic protocol.
class B(bytes): pass
class BA(bytearray): pass
class T(tuple): pass
class S(str): pass
for obj in [B(b'ab'), BA(b'ab'), T((1, 2)), S('ab')]:
    print('subclass', type(obj).__name__, list(obj))

class BO(bytes):
    def __iter__(self):
        yield 9
        yield 8
class SO(str):
    def __iter__(self):
        yield 'z'
print('override', list(BO(b'ab')), list(SO('ab')))

# Low code points in a non-ASCII iterator need no allocation; higher ones
# fall back individually without disturbing position or exhaustion.
s = 'aé€b😀c'
it = iter(s)
print('mixed', [next(it) for _ in range(len(s))], it.__length_hint__(), list(it))

# Reduction exposes position state in the same form.
for obj in [(1, 2, 3), b'abc', bytearray(b'abc'), 'abc']:
    it = iter(obj)
    next(it)
    r = it.__reduce__()
    print('reduce', type(obj).__name__, r[0].__name__, len(r[1]), r[1][-1] if len(r[1]) == 2 else 'exhausted-form')
`)
}
