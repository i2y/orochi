package vm

import "testing"

// TestArrayValuesSameAsCPython stores values at the ends of every item type,
// values of wrong types, and objects whose conversion raises or changes the
// array, and compares the items and the errors.
func TestArrayValuesSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import array, fractions, decimal

class Index:
    def __init__(self, v, f=None): self.v, self.f = v, f
    def __index__(self):
        if self.f: self.f()
        return self.v
    def __repr__(self): return 'Index(%r)' % (self.v,)
class Float:
    def __init__(self, v, f=None): self.v, self.f = v, f
    def __float__(self):
        if self.f: self.f()
        return self.v
    def __repr__(self): return 'Float(%r)' % (self.v,)
class I(int): pass
class F(float): pass
def fail(): raise ValueError('no')

ints = sorted({s * 2 ** k + d for k in (0, 7, 8, 15, 16, 31, 32, 53, 62, 63, 64, 80, 1030) for s in (1, -1) for d in (-1, 0, 1)})
values = ints + [0.0, -0.0, 1.5, -1.0, 1e300, 1e-320, 3.4028235677973366e+38, 65519.9, 65520.0, float('inf'), float('nan'), True, False, None,
    'a', '', 'ab', '\u20ac', b'a', (), [1], 1j, -1 + 0j, I(5), I(-1), F(2.5), F(-1.0), fractions.Fraction(1, 3), decimal.Decimal('1.5'),
    Index(3), Index(-1), Index(2 ** 70), Index('x'), Index(1, fail), Float(3.5), Float(-1.0), Float('x'), Float(1.0, fail), len]

def attempt(f, *args):
    try:
        return f(*args)
    except Exception as e:
        return type(e).__name__ + ': ' + str(e)

codes = [c for c in array.typecodes if c not in 'uw']
for c in codes + ['w']:
    fill = 'x' if c == 'w' else 7
    for v in values:
        a = array.array(c, [fill] * 3)
        out = [attempt(a.__setitem__, 1, v), attempt(a.__setitem__, -4, v), attempt(a.append, v), attempt(a.insert, 1, v),
               attempt(array.array, c, [v, v]), attempt(a.extend, [v]), attempt(a.fromlist, [fill, v]), attempt(a.count, v), attempt(a.remove, v)]
        r = repr(v)
        if c == 'e' and str(out[2]).startswith('OverflowError'):
            # CPython keeps the new items, which nothing has written.
            print(c, r if len(r) < 60 else len(r), out[:7], a.tolist()[:3])
            continue
        print(c, r if len(r) < 60 else len(r), out, a.tolist(), a.tobytes().hex())
    if c == 'w': continue
    # The conversion changes the array before the item is stored.
    for make in (Index, Float):
        for change in (lambda: a.clear(), lambda: a.pop(), lambda: a.extend([1] * 50), fail):
            a = array.array(c, [7] * 3)
            v = make(2 if make is Index else 2.0, change)
            print(c, make.__name__, attempt(a.__setitem__, 2, v), a.tolist())
            a = array.array(c, [7] * 3)
            print(attempt(a.append, v), a.tolist(), attempt(a.insert, 0, v), a.tolist())
`)
}
