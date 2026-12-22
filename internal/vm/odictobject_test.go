package vm

import (
	"os"
	"testing"
)

// TestODictSameAsCPython runs collections.OrderedDict (odictobject.go)
// through its methods, views, iterators, operators, pickling, subclasses
// and the errors of mutation during iteration.
func TestODictSameAsCPython(t *testing.T) {
	src, err := os.ReadFile("testdata/odict_cases.py")
	if err != nil {
		t.Fatal(err)
	}
	checkSameAsCPython(t, string(src))
}

// TestODictTypeSameAsCPython compares the OrderedDict types: sizes, offsets,
// docstrings, text signatures and the names in their dicts.
func TestODictTypeSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import collections, _collections
O = collections.OrderedDict
print(O is _collections.OrderedDict, O.__module__, O.__qualname__, O.__mro__)
od = O(a=1)
types = [O, type(iter(od)), type(od.keys()), type(od.values()), type(od.items())]
for tp in types:
    print(tp, tp.__name__, tp.__mro__, repr(tp.__doc__))
    print(tp.__basicsize__, tp.__itemsize__, tp.__weakrefoffset__, tp.__dictoffset__)
    print(sorted(k for k in tp.__dict__ if k not in ('__doc__', '__module__')))
for name in sorted(O.__dict__):
    m = O.__dict__[name]
    print(name, type(m).__name__, repr(getattr(m, '__doc__', None)), repr(getattr(m, '__text_signature__', '?')))
print(type(iter(od)) is type(reversed(od)), type(reversed(od.items())).__name__)
print(O.__hash__, O.__init__ is dict.__init__, O.__getitem__ is dict.__getitem__, O.get is dict.get)
print(type(iter(od)).__reduce__.__doc__)
print(bool(O.__flags__ & (1 << 29)), bool(O.__flags__ & (1 << 10)), bool(O.__flags__ & (1 << 14)))
`)
}

// TestODictReentrant runs operations of an OrderedDict whose keys change it
// or its iterators in their __eq__, and an OrderedDict that lost keys by a
// method of dict. CPython crashes in all of them.
func TestODictReentrant(t *testing.T) {
	checkChildProgram(t, `
from collections import OrderedDict
def t(f, *args):
    try: print(f(*args))
    except Exception as e: print(type(e).__name__, e)
class E:
    armed = None
    def __init__(self, v): self.v = v
    def __repr__(self): return 'E%d' % self.v
    def __hash__(self): return 1
    def __eq__(self, other):
        f, E.armed = E.armed, None
        if f: f()
        return self.v == other.v

# An __eq__ that ends the iterator in the lookup of its next key.
def end(it):
    od[5] = 5
    t(next, it)
for name in 'items', 'values', 'keys':
    od = OrderedDict((E(i), i) for i in range(4))
    it = iter(getattr(od, name)())
    print(next(it))
    E.armed = lambda: end(it)
    t(next, it)
    t(next, it)

# Keys that the list still has and the dict has not.
od = OrderedDict(a=1, b=2)
dict.clear(od)
t(od.popitem)
t(od.popitem, False)
t(od.pop, 'a')
t(od.pop, 'b', 3)
print(len(od))
od = OrderedDict((E(i), i) for i in range(3))
E.armed = lambda: dict.clear(od)
t(od.popitem)
`, `(E0, 0)
RuntimeError OrderedDict mutated during iteration
(E1, 1)
StopIteration 
0
RuntimeError OrderedDict mutated during iteration
1
StopIteration 
E0
RuntimeError OrderedDict mutated during iteration
E1
StopIteration 
KeyError 'b'
KeyError 'a'
KeyError 'a'
3
0
KeyError E2
`)
}
