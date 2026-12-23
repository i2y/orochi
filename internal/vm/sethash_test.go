package vm

import "testing"

// TestSetOfKeysWithNewHashSameAsCPython compares two sets that have the same key
// with two hashes, as its hash has changed in between. The new hashes have the
// first slot of the old one: a frozenset finds the same object there, and a set
// finds it only with the hash that it had.
func TestSetOfKeysWithNewHashSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
class K:
    def __init__(s, h): s.h = h
    def __hash__(s): return s.h
class F(frozenset): pass
class S(set): pass
for more in ((), (2, 3), (2, 3.5, -4)):
    for new in (1, 9, 17, 33, -7):
        for A in (set, frozenset, F, S):
            for B in (set, frozenset, F, S):
                k = K(1); a = A([k, *more]); k.h = new; b = B([k, *more])
                print(new, A.__name__, B.__name__, a == b, b == a, a != b, a <= b, a >= b, a < b, a < b | {5}, a.issubset(b), a.issuperset(b))
`)
}
