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

// TestForIterUnpackSameAsCPython compares with CPython the for loops whose
// items are unpacked into names (InstrFlagForIterUnpack) over dict items,
// enumerate and zip, which write the items without making the tuple:
// values, exhaustion, iterators used after a break, changes during the loop,
// exceptions and StopIteration from the inner iterators, enumerate past
// sys.maxsize, re-entrant calls, strict zips, subclasses, and unpackings of
// the wrong length, which take tp_iternext and raise.
func TestForIterUnpackSameAsCPython(t *testing.T) {
	checkSameAsCPython(t, `
import sys

def show(label, f):
    try:
        print(label, f())
    except Exception as e:
        print(label, type(e).__name__, e)

def items(d):
    out = []
    for k, v in d.items():
        out.append((k, v))
    return out
show("items", lambda: items({"a": 1, "b": 2}))
show("items-empty", lambda: items({}))
def items_holes():
    d = dict.fromkeys(range(8), "v")
    for k in range(0, 8, 3):
        del d[k]
    return items(d)
show("items-holes", items_holes)
def items_grow():
    d = {1: 1}
    for k, v in d.items():
        d[k + 1] = v
show("items-changed", items_grow)
def items_keys_changed():
    d = {1: 1, 2: 2}
    seen = []
    for k, v in d.items():
        seen.append((k, v))
        del d[k]
        d[k + 10] = v
    return seen
show("items-keys-changed", items_keys_changed)
def items_value_changed():
    d = {1: 2, 3: 4}
    out = []
    for k, v in d.items():
        d[3] = 99
        out.append((k, v))
    return out
show("items-value-changed", items_value_changed)
def items_three(d):
    for a, b, c in d.items():
        pass
show("items-three", lambda: items_three({1: 2}))
def items_one(d):
    for (a,) in d.items():
        pass
show("items-one", lambda: items_one({1: 2}))
def items_after_break():
    it = iter({1: 2, 3: 4, 5: 6}.items())
    for k, v in it:
        break
    rest = []
    for k, v in it:
        rest.append(k)
    for k, v in it:
        rest.append(k)
    return rest
show("items-after-break", items_after_break)

def enum(it, start=0):
    out = []
    for i, x in enumerate(it, start):
        out.append((i, x))
    return out
show("enumerate", lambda: enum("abc"))
show("enumerate-start", lambda: enum([7, 8], 5))
show("enumerate-negative", lambda: enum([7, 8], -1))
show("enumerate-max", lambda: enum("abcd", sys.maxsize - 2))
show("enumerate-big", lambda: enum("ab", 2**70))
def raising():
    yield 1
    raise KeyError("inner")
show("enumerate-raise", lambda: enum(raising()))
class Stop:
    def __iter__(self):
        return self
    def __next__(self):
        raise StopIteration
show("enumerate-stop", lambda: enum(Stop()))
class E(enumerate):
    def __next__(self):
        i, x = super().__next__()
        return i * 10, x
def enum_subclass():
    out = []
    for i, x in E("ab"):
        out.append((i, x))
    return out
show("enumerate-subclass", enum_subclass)
def enum_three():
    for a, b, c in enumerate("ab"):
        pass
show("enumerate-three", enum_three)
def enum_reentrant():
    def g():
        yield "a"
        yield next(e)
    e = enumerate(g())
    out = []
    for i, x in e:
        out.append((i, x))
    return out
show("enumerate-reentrant", enum_reentrant)
def enum_resume():
    e = enumerate("abc")
    for i, x in e:
        if i == 1:
            break
    return next(e)
show("enumerate-resume", enum_resume)

def zip2(a, b):
    out = []
    for x, y in zip(a, b):
        out.append((x, y))
    return out
show("zip", lambda: zip2([1, 2, 3], "ab"))
show("zip-empty", lambda: zip2([], "ab"))
def zip3():
    out = []
    for a, b, c in zip([1, 2], "xy", (True, False)):
        out.append((a, b, c))
    return out
show("zip3", zip3)
def zip_wrong_length():
    for a, b in zip([1], [2], [3]):
        pass
show("zip-wrong-length", zip_wrong_length)
def zip_strict(b):
    out = []
    for x, y in zip([1, 2], b, strict=True):
        out.append((x, y))
    return out
show("zip-strict", lambda: zip_strict([3]))
show("zip-strict-ok", lambda: zip_strict([3, 4]))
def zip_consumes():
    a = iter([1, 2, 3])
    out = zip2(a, "x")
    return out, list(a)
show("zip-consumes", zip_consumes)
show("zip-raise", lambda: zip2([1, 2], raising()))
show("zip-stop", lambda: zip2([1, 2], Stop()))
class Z(zip):
    def __next__(self):
        return tuple(reversed(super().__next__()))
def zip_subclass():
    out = []
    for a, b in Z("ab", "cd"):
        out.append((a, b))
    return out
show("zip-subclass", zip_subclass)
def zip_nine():
    out = []
    for a, b, c, d, e, f, g, h, i in zip(*(["ab"] * 9)):
        out.append(a + i)
    return out
show("zip-nine", zip_nine)
def zip_eight():
    out = []
    for a, b, c, d, e, f, g, h in zip(*([range(2)] * 8)):
        out.append(a + h)
    return out
show("zip-eight", zip_eight)
def nested():
    out = []
    for i, (k, v) in enumerate(zip("ab", "cd")):
        out.append((i, k, v))
    return out
show("nested", nested)

# A generator runs inline in the fused FOR_ITER; its yield resumes the loop
# at the unpacking, which unpacks the yielded tuple.
def pairs():
    yield 1, 2
    yield 3, 4
def gen_unpack():
    out = []
    for a, b in pairs():
        out.append(a + b)
    return out
show("gen-unpack", gen_unpack)
def bad_pairs():
    yield 1, 2
    yield (3,)
def gen_unpack_bad():
    out = []
    for a, b in bad_pairs():
        out.append(a + b)
    return out
show("gen-unpack-bad", gen_unpack_bad)
show("enumerate-gen", lambda: enum(pairs()))
show("zip-gen", lambda: zip2(pairs(), pairs()))
`)
}
