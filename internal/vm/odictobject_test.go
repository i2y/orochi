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
