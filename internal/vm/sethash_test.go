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

// TestInSetOfKeyWithNewHashSameAsCPython looks for keys whose class has lost its
// __hash__ since they were put into the sets, one in each: the search for the
// address of a key comes to the place of some of them, where a set wants the
// hash that it has stored.
func TestInSetOfKeyWithNewHashSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
class Q:
    def __init__(s, h): s.h = h
    def __hash__(s): return s.h
keys = [Q(i % 8) for i in range(400)]
sets = [{k} for k in keys]
full = set(keys)
def found():
    n = [0, 0, 0]
    for k, s in zip(keys, sets):
        if k in s: n[0] += 1
        if k not in s: n[1] += 1
        if k in full: n[2] += 1
    return n
print(found())
del Q.__hash__
print(found(), found())
for k, s in zip(keys, sets): s.add(k)
print(found(), {len(s) for s in sets})
`)
}
