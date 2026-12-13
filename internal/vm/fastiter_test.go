package vm

import "testing"

// TestForIterFastKindsSameAsCPython compares with CPython the for loops over
// the iterators whose next step evalFast takes inline (fastIterKind):
// their values, exhaustion, iterators used again after the end, the changes
// during the loop that make tp_iternext raise (which evalFast leaves to the
// driver), str characters past Latin-1, and the identity of the Latin-1
// characters.
func TestForIterFastKindsSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__, e)

def collect(it):
    out = []
    for x in it:
        out.append(x)
    return out

show("tuple", lambda: collect((1, "a", None)))
show("tuple-empty", lambda: collect(()))
t = iter((1, 2))
collect(t)
show("tuple-again", lambda: collect(t))

show("bytes", lambda: collect(b"\x00\x7f\x80\xff"))
b = iter(b"ab")
collect(b)
show("bytes-again", lambda: collect(b))
show("bytearray", lambda: collect(bytearray(b"ab")))
def bytearray_grow():
    b = bytearray(b"abc")
    out = []
    for x in b:
        out.append(x)
        if len(b) < 6:
            b.append(x)
    return out
show("bytearray-grow", bytearray_grow)
def bytearray_shrink():
    b = bytearray(b"abcdef")
    out = []
    for x in b:
        out.append(x)
        del b[-1]
    return out
show("bytearray-shrink", bytearray_shrink)

show("str-ascii", lambda: collect("abc"))
show("str-latin1", lambda: collect("a\xe9\xff"))
show("str-ucs2", lambda: collect("a\xe9€z"))
show("str-ucs4", lambda: collect("a\U0001f600b\xe9"))
show("str-identity", lambda: [c is chr(ord(c)) for c in "a\xe9\xff"])
s = iter("ab")
collect(s)
show("str-again", lambda: collect(s))

show("set", lambda: sorted(collect({3, 1, 2})))
show("frozenset", lambda: sorted(collect(frozenset("abc"))))
def set_grow():
    s = {1, 2, 3}
    for x in s:
        s.add(x + 10)
show("set-changed", set_grow)
def set_same_size():
    s = {1, 2, 3}
    out = []
    for x in s:
        out.append(x)
        if x == 1:
            s.discard(2)
            s.add(4)
    return out
show("set-same-size", set_same_size)
def set_holes():
    s = set(range(20))
    for x in range(0, 20, 3):
        s.discard(x)
    return collect(s)
show("set-holes", set_holes)

show("dict", lambda: collect({"a": 1, "b": 2}))
show("dict-keys", lambda: collect({"a": 1, "b": 2}.keys()))
show("dict-values", lambda: collect({"a": 1, "b": 2}.values()))
show("dict-int", lambda: collect({1: "x", 2: "y"}))
def dict_holes():
    d = dict.fromkeys(range(10))
    for k in range(0, 10, 2):
        del d[k]
    return collect(d), collect(d.values())
show("dict-holes", dict_holes)
def dict_grow():
    d = {1: 1}
    for k in d:
        d[k + 1] = 0
show("dict-changed", dict_grow)
def dict_values_grow():
    d = {1: 1}
    for v in d.values():
        d[v + 1] = 0
show("dict-values-changed", dict_values_grow)
def dict_keys_changed():
    d = {1: 1, 2: 2}
    seen = []
    for k in d:
        seen.append(k)
        del d[k]
        d[k + 10] = 0
    return seen
show("dict-keys-changed", dict_keys_changed)
d = iter({1: 2})
collect(d)
show("dict-again", lambda: collect(d))

show("reversed", lambda: collect(reversed([1, 2, 3])))
def reversed_shrink():
    L = [1, 2, 3, 4]
    out = []
    for x in reversed(L):
        out.append(x)
        if L:
            L.pop(0)
    return out
show("reversed-shrink", reversed_shrink)
r = reversed([1])
collect(r)
show("reversed-again", lambda: collect(r))
`)
}
